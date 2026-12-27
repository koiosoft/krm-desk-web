# REQUERIMIENTO SDD: CICLO A — HARDENING SPRINT 2B-1 + BLINDAJE COMPLETO DE FKS/RLS (KRM-DESK)

## 1. Objetivo y Corte de Alcance
Cerrar de forma definitiva todos los hallazgos reales confirmados por la auditoría en 3 pases sobre el cierre de **Sprint 2B-1** (`FEATURE-2026-12-26-163435`) y ejecutar el blindaje completo de integridad multi-tenant en PostgreSQL (`ADR PR-4` ampliado a todo el ERD) antes de pasar a Ciclo B (`Broadcaster` / cierre `PR-1`) y Sprint 2B-2 (`automation` + `E6` + reconciliador post-COMMIT + refactor `Conversations/Index.tsx`).

Alcance exacto de este ciclo (**estrictamente backend Go + migración PostgreSQL + seeder + tests; `run_ui: false`**):

1. **Integridad multi-tenant en PostgreSQL (Bloqueante legal):**
   - Migración única *forward-only* que asegura `UNIQUE (tenant_id, id)` en todas las tablas padre tenant-scoped y reemplaza las **13 FKs simples** restantes por FKs compuestas `(tenant_id, <col>)`.
   - Batería de tests negativos de FK **aislados por transacción** exigiendo `SQLSTATE 23503` (corrigiendo el falso positivo `25P02` de `ai_profile_agent_config_persistence_test.go` y cubriendo las 13 relaciones, incluidas `ai_turn_logs` e `inboxes.default_ai_agent_id`).
   - Verificación `R4` de planes de consulta `EXPLAIN (ANALYZE, BUFFERS)` bajo `SET LOCAL ROLE krm_app` en `conversations`, `messages`, `attachments` e `inboxes`.
2. **Seguridad y prevención de fugas:**
   - Endurecimiento de `models.SanitizeAITurnLogError` (`Cookie`/`Set-Cookie`, escáner de profundidad para HTML anidado/sin cerrar y corrección de `[REDACTED]]`).
   - Implementación de `LogValue()` y `Format()` en `AIProviderSnapshot`, `AIModelSnapshot` y `AIPreTurnSnapshot`.
   - Bloqueo de los 6 rangos RFC 6890 abiertos en `llm/ssrf.go`.
   - Techo superior seguro para `req.TimeoutMS` en `llm/openai_compatible.go`.
3. **Bugs de lógica, telemetría y seeder:**
   - Preservación de `TotalTokens` en `JEVSupervisionResult.ApplyToTurnLog` y rechazo de claves JSON duplicadas / variantes de mayúsculas en `ParseJEVVerdict`.
   - Desacoplamiento de `collectCurrentTurnAttachments` respecto a `history_limit` mediante consulta dedicada anclada a `triggerMsg`.
   - Eliminación total del campo muerto `RequestAIPause` en las 3 capas.
   - Corrección del enmascaramiento `25P02` en `lookupKoiosoftTenant` y enlace opcional de inbox WhatsApp en `koiosoft_ai_seeder.go`.
4. **Limpieza y cobertura de pruebas:**
   - Limpieza de `llm/driver.go` (`ErrDriverNotConfigured`, verificación `built.Driver() != driverName`, renombrado de test obsoleto) y `jobs/process_ai_turn_job.go` (`if fallback != nil` redundante).
   - Round-trip completo de `ResponseFormatJSONSchema` en `llm/openai_compatible_test.go`, deserialización cruda de `jobs.payload` en `jobs/process_ai_turn_job_test.go` y `t.Setenv("APP_ENV", "testing")` en los ~11 tests de allowlist `127.0.0.1`.

---

## 2. Guardrails e Invariantes de Arquitectura (`.sdd/core/`)

- **Clean Room / AGPLv3:** Reimplementación 100% propia. Prohibido leer, escanear o copiar de `.reversa/`, `_reversa_sdd/` o `_reversa_docs/`.
- **Framework Truth (`go.laravel.com v0.4.0`):** Verificar firmas reales contra `.agents/skills/` (`database-and-models`, `writing-laravel-go-apps`, `queues-and-workflows`, `testing-laravel-go-apps`). Usar exclusivamente `model.Builder[T]` / `model.Query[T]()` y `*db.Query` (`db.Table(...)`) en `WhereIn`/`WhereExists`. No introducir lógica de rollback destructivo innecesaria en migraciones.
- **PostgreSQL 16 / 18.3 + RLS:**
  - Las **15 tablas tenant-scoped** (`tenants`, `tenant_users`, `agents`, `contacts`, `visitors`, `contact_notes`, `inboxes`, `conversations`, `messages`, `attachments`, `ai_providers`, `ai_models`, `ai_profiles`, `agent_ai_configs`, `ai_turn_logs`) mantienen `ENABLE + FORCE ROW LEVEL SECURITY`.
  - **0 funciones `SECURITY DEFINER`** en `public` ni en schemas no-sistema.
  - `krm_app` conserva `NOSUPERUSER`, `NOCREATEDB`, `NOCREATEROLE`, `NOBYPASSRLS` y sin `CREATE` en `public`.
  - **Regla SQL crítica en FKs compuestas anulables (PG15+/PG18.3):** Toda FK compuesta `(tenant_id, <col>)` con borrado a nulo DEBE usar **`ON DELETE SET NULL (<col>)`** para anular únicamente `<col>` sin intentar poner `tenant_id = NULL`.
  - **Regla SQL crítica en cascadas de `tenants`:** Conservar **`ON DELETE NO ACTION`** (nunca `RESTRICT`) en `messages.sender_agent_id`, `conversations.inbox_id` y `conversations.contact_id` para no romper `DELETE FROM tenants` en cascada.
  - No modificar `agents_tenant_user_foreign`.
  - **Entorno de test vs. dev (`krm_desk_test_N`):** En `krm_desk` (`docker/postgres/init.sql`), `krm_app` ya posee privilegios completos en las 15/15 tablas. Como `laraveltest` crea bases efímeras sin ejecutar `init.sql`, los tests RLS / `EXPLAIN` bajo `SET LOCAL ROLE krm_app` deben asegurar grants temporales a `krm_app` dentro del propio test (siguiendo el patrón ya usado en `tests/feature/inboxes_test.go` y `pool_concurrency_test.go`), sin otorgar `BYPASSRLS` ni permisos DDL.
- **Frontend / Testing:**
  - **`run_ui: false`** en `.sdd/plans/FEATURE.md`. Cero modificaciones en `resources/js/**`. Prohibido Playwright.
  - Tests 100% offline (`httptest.Server`, drivers/colas fake). Prohibido `FlushDB` en Redis DB 0.
- **Planificación SDD:** Agrupar ediciones por archivo/paquete para evitar micro-tareas y sobrecarga de ciclos de revisión.

---

## 3. Bloque 1 — Integridad Multi-Tenant en PostgreSQL (`ADR PR-4` Completo)

### 3.1. Migración única *forward-only* de FKs compuestas (13 relaciones)
Crear una nueva migración *forward-only* (ej. `2024_01_01_000160_enforce_composite_tenant_foreign_keys.go`) y registrarla en `database/migrations/migrations.go`.

1. **Asegurar `UNIQUE (tenant_id, id)` en todas las tablas padre tenant-scoped que aún no lo tengan:**
   - Verificar/crear (idempotente vía catálogo o constraint nombrado) `UNIQUE (tenant_id, id)` en:
     - `inboxes` (`inboxes_tenant_id_id_unique`)
     - `contacts` (`contacts_tenant_id_id_unique`)
     - `conversations` (`conversations_tenant_id_id_unique`)
     - `messages` (`messages_tenant_id_id_unique`)
     - `agents` (ya creado en `000140`; verificar existencia sin fallar si ya existe)
2. **Reemplazar las 13 FKs simples por FKs compuestas `(tenant_id, <col>)` exactas:**

| # | Tabla hija | Constraint anterior a eliminar | Nueva FK compuesta | Acción `ON DELETE` obligatoria |
| --- | --- | --- | --- | --- |
| 1 | `ai_turn_logs` | `ai_turn_logs_conversation_id_foreign` | `(tenant_id, conversation_id) REFERENCES conversations (tenant_id, id)` | `ON DELETE CASCADE` |
| 2 | `ai_turn_logs` | `ai_turn_logs_trigger_message_id_foreign` | `(tenant_id, trigger_message_id) REFERENCES messages (tenant_id, id)` | `ON DELETE SET NULL (trigger_message_id)` |
| 3 | `ai_turn_logs` | `ai_turn_logs_response_message_id_foreign` | `(tenant_id, response_message_id) REFERENCES messages (tenant_id, id)` | `ON DELETE SET NULL (response_message_id)` |
| 4 | `inboxes` | `inboxes_default_ai_agent_id_foreign` | `(tenant_id, default_ai_agent_id) REFERENCES agents (tenant_id, id)` | `ON DELETE SET NULL (default_ai_agent_id)` |
| 5 | `attachments` | `attachments_conversation_id_foreign` | `(tenant_id, conversation_id) REFERENCES conversations (tenant_id, id)` | `ON DELETE CASCADE` |
| 6 | `attachments` | `attachments_message_id_foreign` | `(tenant_id, message_id) REFERENCES messages (tenant_id, id)` | `ON DELETE CASCADE` |
| 7 | `conversations` | `conversations_assigned_agent_id_foreign` | `(tenant_id, assigned_agent_id) REFERENCES agents (tenant_id, id)` | `ON DELETE SET NULL (assigned_agent_id)` |
| 8 | `conversations` | `conversations_contact_id_foreign` | `(tenant_id, contact_id) REFERENCES contacts (tenant_id, id)` | `ON DELETE NO ACTION` |
| 9 | `conversations` | `conversations_inbox_id_foreign` | `(tenant_id, inbox_id) REFERENCES inboxes (tenant_id, id)` | `ON DELETE NO ACTION` |
| 10 | `messages` | `messages_conversation_id_foreign` | `(tenant_id, conversation_id) REFERENCES conversations (tenant_id, id)` | `ON DELETE CASCADE` |
| 11 | `messages` | `messages_sender_agent_id_foreign` | `(tenant_id, sender_agent_id) REFERENCES agents (tenant_id, id)` | `ON DELETE NO ACTION` |
| 12 | `contact_notes` | `contact_notes_contact_id_foreign` | `(tenant_id, contact_id) REFERENCES contacts (tenant_id, id)` | `ON DELETE CASCADE` |
| 13 | `visitors` | `visitors_contact_id_foreign` | `(tenant_id, contact_id) REFERENCES contacts (tenant_id, id)` | `ON DELETE SET NULL (contact_id)` |

3. **Invariante de catálogo post-migración:**
   - Al concluir la migración deben quedar **0 FKs de una sola columna** entre tablas tenant-scoped (excluyendo únicamente las FKs `tenant_id -> tenants(id)` y la FK hacia tabla global `contact_notes.author_user_id -> users(id)`).
   - Todas las tablas involucradas deben conservar `relrowsecurity = true` y `relforcerowsecurity = true`.

### 3.2. Tests negativos de FK aislados con `SQLSTATE 23503` y verificación de borrados
1. **Corregir `tests/feature/ai_profile_agent_config_persistence_test.go:386-403`:**
   - Separar cada `model.Create` negativo en su propia transacción independiente (nunca compartir transacción tras un error de BD) y verificar explícitamente **`SQLSTATE 23503`** (`foreign_key_violation`), asegurando que un error `25P02` haga fallar el test.
2. **Batería de aislamiento cross-tenant sobre las 13 FKs compuestas:**
   - Crear un test de integración dedicado (en `tests/feature/composite_fk_rls_test.go` o ampliando `tests/feature/ai_migrations_test.go` / `ai_rls_test.go`) que ejecute **cada una de las 13 inserciones cross-tenant** (Tenant B intentando referenciar un ID válido perteneciente a Tenant A) bajo `SET LOCAL ROLE krm_app` + `SET LOCAL app.current_tenant_id = '<tenant_b>'`, cada una en una transacción independiente, verificando **`SQLSTATE 23503`** (reproduciendo y bloqueando explícitamente el PoC original en `ai_turn_logs`).
   - Verificar mediante query a `pg_constraint` que no resta ninguna FK simple entre tablas tenant-scoped.
   - Verificar comportamiento `ON DELETE SET NULL (<col>)` en las 5 FKs anulables: borrar el registro padre (agente, mensaje, contacto) debe poner únicamente `<col> = NULL` manteniendo la fila hija y su `tenant_id` intactos.
   - Verificar que `DELETE FROM tenants WHERE id = $1` sigue haciendo cascada limpia sin fallar por `ON DELETE NO ACTION` cuando existen conversaciones, mensajes, adjuntos y `ai_turn_logs`.

### 3.3. Verificación de planes de consulta (`R4`) bajo `krm_app`
- Verificar mediante test automatizado de integración bajo `SET LOCAL ROLE krm_app` y `SET LOCAL app.current_tenant_id`:
  - Asegurar grants DML temporales para `krm_app` dentro de la BD efímera de test (sin `BYPASSRLS` ni permisos DDL).
  - Poblar filas distribuidas entre **al menos 2–3 tenants** (suficientes para superar 1 página de heap y dar selectividad realista a `tenant_id`) y ejecutar `ANALYZE` sobre las 4 tablas antes de correr `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON)`.
  - Evaluar las consultas calientes de:
    1. `conversations` (filtro por `tenant_id` + `status` ordenado por `last_message_at DESC`).
    2. `messages` (filtro por `tenant_id` + `conversation_id` ordenado por `created_at DESC, id DESC`).
    3. `attachments` (filtro por `tenant_id` + `message_id` y por `tenant_id` + `conversation_id`).
    4. `inboxes` (filtro por `tenant_id` + `deleted_at IS NULL` / `channel`).
  - La aserción debe aceptar **`Index Scan`, `Index Only Scan` o `Bitmap Index Scan`** (usando índices encabezados por `tenant_id`) y fallar ante `Seq Scan`. Si alguna consulta caliente cae en `Seq Scan` por falta de índice, agregar el índice correspondiente en la migración `000160`.

---

## 4. Bloque 2 — Seguridad y Prevención de Fugas

### 4.1. `models/ai_turn_log.go` (`SanitizeAITurnLogError`)
1. Añadir `cookie|set[-_]?cookie` (insensible a mayúsculas) a `turnLogAuthHeaderPattern` y `turnLogKVSecretPattern` para redactar completamente cualquier header o par clave/valor de cookie (`Set-Cookie: session=...; HttpOnly; Path=/`, `cookie=sessionid=...`, etc.) sin dejar escapar valores de sesión ni atributos siguientes del header.
2. Reemplazar `turnLogHTMLFragmentPattern` por un escáner estructural de profundidad (análogo a `redactAITurnLogJSONPayloads`) que:
   - Redacte HTML anidado en un solo `[REDACTED]` sin dejar etiquetas de cierre residuales (ej. `<div><div><p>secret</p></div></div>` → `[REDACTED]`, nunca `[REDACTED]</div></div>`).
   - Redacte fragmentos HTML truncados o sin cerrar (ej. `<div><p>unclosed secret text here` → `[REDACTED]`).
3. Eliminar el artefacto de doble corchete `[REDACTED]]` causado por solapamiento entre patrones (ej. `Authorization: Bearer sk-abcdefghijklmnop` debe sanitizarse a `Authorization: [REDACTED]`, nunca `[REDACTED]]`).
4. Cubrir todos estos casos con tests unitarios en `models/ai_turn_log_test.go`.

### 4.2. `services/ai_preturn.go` (Redacción de `*Snapshot`)
1. Implementar `LogValue() slog.Value` y `Format(f fmt.State, verb rune)` en:
   - `AIProviderSnapshot`
   - `AIModelSnapshot`
   - `AIPreTurnSnapshot`
2. Seguir exactamente la convención de `models.AIProvider`: redactar `EncryptedAPIKey` y cualquier valor de `ExtraHeaders` (manteniendo identificadores no sensibles útiles para depuración como `UUID`, `Name`, `Driver`).
3. Añadir tests unitarios en `services/ai_preturn_test.go` verificando que `fmt.Sprintf("%v / %+v / %#v", snap)` y `slog.NewTextHandler`/`slog.NewJSONHandler` con `slog.Any("snapshot", snap)` nunca contengan el valor de `EncryptedAPIKey` ni de `ExtraHeaders`.

### 4.3. `llm/ssrf.go` (Rangos RFC 6890)
1. Bloquear en `isPublicDestinationAddr` los 6 rangos RFC 6890 actualmente abiertos:
   - `192.0.2.0/24` (TEST-NET-1)
   - `198.18.0.0/15` (Benchmarking)
   - `198.51.100.0/24` (TEST-NET-2)
   - `203.0.113.0/24` (TEST-NET-3)
   - `240.0.0.0/4` (Reserved)
   - `192.88.99.0/24` (6to4 relay anycast)
2. Añadir tests unitarios en `llm/ssrf_test.go` verificando rechazo de los 6 rangos (IP literal y resolución DNS) y aceptación de IPs públicas legítimas (ej. `8.8.8.8`).
3. *(Cerrado como N/A — sin cambios)*: el follow-up de `Location` en errores de redirect quedó descartado en auditoría al confirmarse que `validateURL` ya no expone la URL cruda.

### 4.4. `llm/openai_compatible.go` (Guard superior en `TimeoutMS`)
1. Definir una constante de techo superior seguro en el paquete `llm` (ej. `maxTimeoutMS = 600_000`, equivalente a 10 minutos; mayor que el máximo operativo de `ai_models.timeout_ms` y muy por debajo del límite de overflow de `time.Duration`).
2. Validar `*req.TimeoutMS > maxTimeoutMS` antes de calcular `time.Duration(*req.TimeoutMS) * time.Millisecond`, retornando `invalidRequestErr` sanitizado.
3. Añadir tests unitarios en `llm/openai_compatible_test.go` verificando que `maxTimeoutMS + 1` y valores de overflow (`4611686018427387903`) retornan error de validación sin generar deadlines negativos ni iniciar llamada HTTP.

---

## 5. Bloque 3 — Bugs de Lógica, Telemetría y Seeder

### 5.1. `services/ai_supervisor.go` (`ApplyToTurnLog` y `ParseJEVVerdict`)
1. **Corregir `JEVSupervisionResult.ApplyToTurnLog` (`:269-276`):**
   - No sobrescribir ni perder el `TotalTokens` del modelo primario cuando el proveedor primario reportó `usage.total_tokens > 0` omitiendo `prompt_tokens` y `completion_tokens` (`0/0`).
   - Calcular el componente primario como `max(primaryPrompt + primaryCompletion, existingPrimaryTotal)` antes de sumar `decisionTotalTokens`, preservando consistencia tanto cuando el proveedor devuelve breakdown como cuando devuelve solo el total agregado.
2. **Endurecer `ParseJEVVerdict`:**
   - Rechazar payloads JSON con claves duplicadas (exactas o insensibles a mayúsculas, p. ej. `{"verdict":"HANDOFF_HUMAN","verdict":"APPROVE"}` o `{"Verdict":"HANDOFF_HUMAN","verdict":"APPROVE"}`) o claves de objeto con casing inesperado para los campos del contrato JEV, enrutando estos casos al fallo de parseo / fallback seguro (`jev_fallback_action`).
3. Añadir tests unitarios en `services/ai_supervisor_test.go` cubriendo:
   - Primary `total_tokens=900` (`0/0`) + Decision `total_tokens=100` → `entry.TotalTokens == 1000`.
   - Primary con breakdown normal (`400 + 200 = 600`) + Decision (`80 + 20 = 100`) → `entry.TotalTokens == 700`.
   - Claves duplicadas exactas y variantes de mayúsculas en `ParseJEVVerdict` rechazadas limpiamente.

### 5.2. `services/ai_preturn.go` (`collectCurrentTurnAttachments`)
1. Desacoplar la recolección de adjuntos (y marcas `media_ignored` en `channel_metadata`) del turno actual respecto a `history_limit`:
   - Ejecutar una consulta dedicada dentro de la transacción de Pre-Turno (bajo RLS del tenant) anclada al `triggerMsg`:
     1. Determinar el límite inferior buscando el último mensaje `direction = 'outbound'` de la conversación estrictamente anterior a `(triggerMsg.CreatedAt, triggerMsg.ID)` (si no existe, tomar desde el inicio de la conversación).
     2. Obtener todos los mensajes `direction = 'inbound'` de la conversación posteriores a ese último `outbound` y hasta `(triggerMsg.CreatedAt, triggerMsg.ID)` inclusive, junto con sus adjuntos y señales de media ignorada.
   - Mantener `history_limit` únicamente para acotar el historial conversacional enviado al prompt del LLM.
2. Añadir tests (unitario en `services/ai_preturn_test.go` y/o integración en `tests/feature/ai_turn_pipeline_test.go`) reproduciendo una ráfaga de 3 mensajes entrantes con `overrides: {"history_limit": 1}` donde el primer mensaje de la ráfaga trae un adjunto (o `media_ignored: true`) y el último es texto, verificando que `media_policy` (`handoff_human` / `ask_text`) se ejecuta igualmente a 0 tokens.

### 5.3. Eliminación del campo muerto `RequestAIPause`
1. Eliminar `RequestAIPause` de:
   - `AITurnPersistenceInput` (`services/ai_turn_persistence.go`)
   - `AIPreTurnResult` (`services/ai_preturn.go`)
   - `JEVSupervisionResult` (`services/ai_supervisor.go`)
   - Todas sus asignaciones y menciones en producción y tests.
2. Confirmar que la pausa de IA sigue gobernada exclusivamente por `outcome` (`handoff_human`, `fallback_handoff`) sin regresiones en los tests existentes.

### 5.4. `database/seeders/koiosoft_ai_seeder.go`
1. **Evitar enmascaramiento `25P02` en `lookupKoiosoftTenant`:**
   - Comprobar explícitamente `if lookupErr != nil` **antes** de ejecutar `ALTER TABLE tenants FORCE ROW LEVEL SECURITY`:
     - Si `errors.Is(lookupErr, sql.ErrNoRows)`, retornar el error descriptivo habitual (`koiosoft tenant not found`); para cualquier otro error SQL, retornar directamente el error real envuelto (`fmt.Errorf("koiosoft ai seeder: lookup koiosoft tenant: %w", lookupErr)`).
     - En ambos casos de error, dejar que el `ROLLBACK` de `db.Transaction` revierta atómicamente `ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY` (DDL transaccional de PostgreSQL), evitando `25P02` sobre una transacción abortada.
   - Mantener la ejecución inmediata de `ALTER TABLE tenants FORCE ROW LEVEL SECURITY` en el camino exitoso (`lookupErr == nil`), antes de continuar con el resto de los `UPSERT` del seeder para que corran bajo `FORCE RLS`.
2. **Hacer opcional el enlace con inbox WhatsApp:**
   - Si no existe ninguna inbox activa de canal `whatsapp` (`channel = 'whatsapp'`, `is_active = true`, `deleted_at IS NULL`) para el tenant `koiosoft`, **no abortar el seeder**: completar el UPSERT idempotente de `ai_providers`, `ai_models`, `ai_profiles`, agente IA `Sofía` y `agent_ai_configs`, y emitir un aviso estructurado (`slog.Warn`) indicando que no había inbox WhatsApp activa para enlazar.
   - Si existe una inbox WhatsApp activa sin `default_ai_agent_id`, enlazarla al agente `Sofía` de forma idempotente (comportamiento actual).
3. Actualizar y ampliar `tests/feature/koiosoft_ai_seeder_test.go` verificando:
   - Ejecución exitosa e idempotente con **0 inboxes WhatsApp**.
   - Ejecución exitosa e idempotente enlazando una inbox WhatsApp activa existente.
   - Preservación del error SQL original (sin `25P02`) y verificación de `tenants.relforcerowsecurity = true` tras error.

---

## 6. Bloque 4 — Limpieza Rápida y Cobertura de Pruebas

### 6.1. `llm/driver.go` y `llm/driver_test.go`
1. Eliminar la variable muerta `ErrDriverNotConfigured` en `llm/driver.go`.
2. En `DriverWithClient`, validar tras invocar el factory que `built.Driver() == driverName`; si difiere, retornar error tipado/descriptivo en lugar de devolver un driver inconsistente.
3. Renombrar `TestDefaultDriverContextAndNotConfiguredGuard` en `llm/driver_test.go` a un nombre fiel a lo que valida (ej. `TestDefaultDriverContextAndDestinationGuard`) y añadir test unitario verificando el rechazo cuando `built.Driver() != driverName`.

### 6.2. `jobs/process_ai_turn_job.go`
- Colapsar el bloque redundante `if fallback != nil` en `sanitizedQueueError` (`:349-358`) a un retorno único `errors.New("process ai turn: failed")`.

### 6.3. Cobertura faltante e higiene de tests
1. **`llm/openai_compatible_test.go`:** añadir test explícito de round-trip completo de `ResponseFormatJSONSchema` validando en el JSON recibido por `httptest.Server` que `response_format.type == "json_schema"`, `response_format.json_schema.name`, `response_format.json_schema.strict` y `response_format.json_schema.schema` se serializan intactos.
2. **`jobs/process_ai_turn_job_test.go`:** añadir aserción que deserialice el JSON crudo del payload encolado (`jobs.payload` / bytes serializados del job) verificando exactitud de las claves JSON `tenant_uuid`, `conversation_uuid` y `enqueued_at`.
3. **Higiene `APP_ENV` en tests de `WHATSAPP_MEDIA_ALLOWED_HOSTS`:** localizar los ~11 tests en `config/media_test.go`, `inbox/whatsapp_test.go`, `jobs/download_whatsapp_media_test.go`, `jobs/process_incoming_message_test.go` y `tests/feature/` que inyectan `127.0.0.1` en el allowlist sin fijar `APP_ENV`, y añadir `t.Setenv("APP_ENV", "testing")` en cada uno para que `DATABASE_URL=$DB_TEST_URL go test ./...` pase limpio incluso sin haber hecho `source .env` previamente.

---

## 7. Criterios de Aceptación Binarios (Definition of Done)

### 7.1. Gate Automático (Pasa / Falla)
1. **Migración y 13 FKs compuestas:**
   - [ ] `make migrate` aplica la migración `000160` limpiamente sobre el esquema actual (`000150`) y sobre una BD nueva.
   - [ ] Consulta a `pg_constraint` confirma **0 FKs de una sola columna** entre tablas tenant-scoped (excluyendo `tenant_id -> tenants(id)` y `contact_notes.author_user_id -> users(id)`).
   - [ ] Las 5 FKs compuestas anulables usan `ON DELETE SET NULL (<col>)` y las 3 FKs históricas (`conversations.inbox_id`, `conversations.contact_id`, `messages.sender_agent_id`) conservan `ON DELETE NO ACTION` (0 `RESTRICT`).
   - [ ] Las 15/15 tablas tenant-scoped mantienen `relrowsecurity = true` y `relforcerowsecurity = true`; `pg_proc` confirma **0 funciones `SECURITY DEFINER`** en `public` y schemas no-sistema.
2. **Tests negativos `SQLSTATE 23503` y `R4` (`EXPLAIN ANALYZE`):**
   - [ ] `tests/feature/ai_profile_agent_config_persistence_test.go` aísla cada inserción negativa en su propia transacción y exige `SQLSTATE 23503`.
   - [ ] Tests automatizados bajo `SET LOCAL ROLE krm_app` confirman `SQLSTATE 23503` en transacciones independientes para las **13 FKs compuestas** (incluyendo el PoC de `ai_turn_logs` e `inboxes.default_ai_agent_id`).
   - [ ] Tests verifican borrado de padres en las 5 FKs `ON DELETE SET NULL (<col>)` (preservando `tenant_id`) y cascada limpia de `DELETE FROM tenants`.
   - [ ] Test automatizado `R4` bajo `SET LOCAL ROLE krm_app` (con filas distribuidas entre al menos 2–3 tenants y `ANALYZE` previo) confirma `Index Scan`, `Index Only Scan` o `Bitmap Index Scan` (sin `Seq Scan`) en las consultas calientes de `conversations`, `messages`, `attachments` e `inboxes`.
3. **Seguridad y redacción:**
   - [ ] `SanitizeAITurnLogError` redacta `Set-Cookie:`, `cookie=`, HTML anidado (sin residuos `</div></div>`) y HTML truncado/sin cerrar, y produce `[REDACTED]` sin corchete duplicado `[REDACTED]]`.
   - [ ] `AIProviderSnapshot`, `AIModelSnapshot` y `AIPreTurnSnapshot` implementan `LogValue()` y `Format()` sin exponer `EncryptedAPIKey` ni `ExtraHeaders`.
   - [ ] `llm/ssrf.go` bloquea los 6 rangos RFC 6890 (`192.0.2.0/24`, `198.18.0.0/15`, `198.51.100.0/24`, `203.0.113.0/24`, `240.0.0.0/4`, `192.88.99.0/24`).
   - [ ] `llm/openai_compatible.go` rechaza `*req.TimeoutMS > maxTimeoutMS` y valores de overflow sin deadline negativo.
4. **Lógica, telemetría y seeder:**
   - [ ] `ApplyToTurnLog` preserva `TotalTokens` del modelo primario cuando el proveedor omite `prompt_tokens`/`completion_tokens`.
   - [ ] `ParseJEVVerdict` rechaza claves JSON duplicadas y colisiones insensibles a mayúsculas.
   - [ ] `collectCurrentTurnAttachments` aplica `media_policy` en una ráfaga mayor que `history_limit` (ej. `history_limit = 1`, 3 mensajes inbound con media en el primero).
   - [ ] Búsqueda en el repo devuelve **0 ocurrencias** de `RequestAIPause`.
   - [ ] `koiosoft_ai_seeder.go` comprueba `lookupErr != nil` antes de restaurar `FORCE RLS` (evitando enmascaramiento `25P02`), restaura `FORCE RLS` inmediatamente en el camino exitoso (`lookupErr == nil`), mantiene `tenants.relforcerowsecurity = true`, y siembra correctamente incluso con 0 inboxes WhatsApp (enlazando idempotente si existe una).
5. **Limpieza y cobertura:**
   - [ ] Búsqueda en el repo devuelve **0 ocurrencias** de `ErrDriverNotConfigured`; `DriverWithClient` rechaza `built.Driver() != driverName`; `TestDefaultDriverContextAndNotConfiguredGuard` fue renombrado; `sanitizedQueueError` no tiene ramas duplicadas.
   - [ ] `llm/openai_compatible_test.go` prueba el round-trip completo de `ResponseFormatJSONSchema` (`name`, `strict`, `schema`).
   - [ ] `jobs/process_ai_turn_job_test.go` valida deserialización cruda de `jobs.payload` (`tenant_uuid`, `conversation_uuid`, `enqueued_at`).
   - [ ] Correr `DATABASE_URL=$DB_TEST_URL go test ./...` **sin** haber sourceado `.env` pasa sin los 11 fallos de `WHATSAPP_MEDIA_ALLOWED_HOSTS` (`127.0.0.1`).
6. **Suites completas en verde y frontera frontend:**
   - [ ] `git diff --name-only` confirma 0 cambios en `resources/js/**`.
   - [ ] `go build ./...`, `go vet ./...`, `make test` → exit 0, 0 FAIL, 0 skipped inesperados.
   - [ ] `npm run types:check`, `npm run check` (0 errores), `npm run build`, `npm run build:ssr`, `npx vitest run` → exit 0 (sin regresiones).

### 7.2. Handoff Local Obligatorio al Cierre
Al cerrar el ciclo, el reporte final debe entregar y/o validar los pasos ejecutables para el entorno local (`krm_desk`):
1. **Migración y Seeder en `krm_desk`:**
   - `make migrate` (confirmando aplicación de `000160`).
   - Variables `AI_*` a poblar en `.env` local (referenciadas en `.env.example`) y verificación de `make seed SEEDER=koiosoft-ai` funcionando incluso con 0 inboxes WhatsApp en `krm_desk`.
2. **Chequeo de humo SQL en `krm_desk` (`psql`):**
   - Query sobre `pg_constraint` confirmando 0 FKs simples restantes entre tablas tenant-scoped.
   - Query sobre `pg_class` confirmando 15/15 tablas con `relrowsecurity = t` y `relforcerowsecurity = t`, y `has_table_privilege('krm_app', ...)` en verde.
   - Salida `EXPLAIN (ANALYZE, BUFFERS)` bajo `SET LOCAL ROLE krm_app` aceptando `Index Scan`, `Index Only Scan` o `Bitmap Index Scan` en `conversations`, `messages`, `attachments` e `inboxes` (nota: el gate autoritativo con datos multi-tenant y `ANALYZE` es el test automatizado de `3.3`, ya que en una BD local con 0 o muy pocas filas PostgreSQL elegirá `Seq Scan` por costo de 1 página de heap).
3. **Suite de verificación:**
   - `go build ./... && go vet ./... && make test`
   - `npm run types:check && npm run check && npx vitest run`

---

## 8. Fuera de Alcance (NO implementar en Ciclo A)
- **Ciclo B:** Interfaz `Broadcaster` sobre `ws/broadcast.go` (`ADR PR-3`), limpieza residual de comparaciones de canal en `models/inbox.go` (`PR-1`), y evaluación de `application/ProcessInboundMessage` (`PR-2`).
- **Sprint 2B-2:** Motor `automation` core, recuperación `E6`, reconciliador periódico post-COMMIT para fallos de `DispatchAITurn` (usando `ai_turn_logs` como testigo append-only con `WithTenantOnlyTx` por tenant y ventana ~15 min — sin `outbox_events`), y `PR-7` (refactor modular de `Conversations/Index.tsx` + 8 warnings `vp check` en `Index.pagination-errors.test.tsx`).
- **Sprint 3+:** `PR-8` (`Inboxes/Index.tsx` + `lib/realtime.ts`), canales Meta/MercadoLibre, Widget propio, RBAC, UI CRUD de IA y driver S3.
- **Descartados definitivamente:** Reescritura hexagonal completa, `PR-5` (`contact_resolver` sin ORM), `PR-6` (mover `TenantContext`/`local_media_storage` a `infra/`) y follow-up de `Location` en errores de redirect de `llm/ssrf.go` (verificado como N/A).