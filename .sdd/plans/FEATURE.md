---
description: Plan de resolución de pendientes del ciclo FEATURE-2026-12-23-182837. Scope, contratos, arquitectura, impacto y criterios de aceptación.
category: SDD
---

# Plan de FEATURE: Resolución de pendientes — FEATURE-2026-12-23-182837

## 1. Alcance y objetivo

Cerrar los pendientes de producto del ciclo `FEATURE-2026-12-23-182837` (agentes aislados por tenant,
inboxes cifradas, conversaciones/mensajes en cola, autorización y presencia de Reverb, y UI de
mensajería en Inertia React).

Objetivos concretos, ordenados por bloqueo:

1. **`make test` determinista en verde**: el fallo de
   `TestTenantSwitchBulkSessionRevocationRedirectsAllSessionsToLogin` es **intermitente** y de causa
   **test/entorno** (clave de índice Redis global sin prefijo + limpieza fuera de tiempo), no de
   código de producto.
2. **Props de servidor para `Conversations/Index`**: emitir `inboxes`, `agents`, `contacts`,
   `can_simulate_inbound` (y `app_env` solo si el TSX lo lee) desde el handler, tenant-scoped.
3. **Consolidar tipos realtime**: mover `InboxUpdatedEvent` y `AvailabilityUpdatedEvent` a
   `resources/js/types/` y re-exportarlos desde el barrel.
4. **Handoff Local (`INT015`)**: confirmar `.env.example` y dejar documentado el bloque de handoff
   (claves y comandos) en el resumen de cierre.

**Fuera de alcance de este ciclo:**
- `INT015` como prueba automática del agente: la verificación manual la ejecuta el usuario en su
  entorno (ver §3.2 Handoff Local).
- Deuda documental del harness: **no** se editan los archivos históricos de
  `.sdd/logs/development-cycles/FEATURE-2026-12-23-182837/**`, no se reconcilian los nombres INT ni
  se rellenan las 60 justificaciones vacías.
- Funcionalidad nueva de mensajería; cambios de esquema/migraciones.

---

## 0. Estado verificado en la validación (punto de partida)

### 0.1. Fallo de test (ítem 1) — clasificación real

- Test: `tests/feature/tenant_switch_test.go:370`.
- Aserción que falla: `tenant_switch_test.go:430-432`
  (`if len(sessionIDs) != 2 { t.Fatalf("expected 2 tracked sessions in %s, got %v", ...) }`).
- Clave afectada: `user_sessions:<user_id>`.
- Origen de la clave: `services/session_index.go:14` (`userSessionsKeyPrefix = "user_sessions:"`),
  construida en `:104` (`userSessionsKey`) **sin prefijo de caché/entorno/test**; se escribe con
  `SAdd` en `services/session_index.go:30` (`Track`), invocada desde `handlers/auth/login.go:97-104`.
- Limpieza defectuosa:
  - `tenant_switch_test.go:81-85` limpia `prefix+"*"`, que **no** alcanza `user_sessions:*` (la
    clave no lleva `prefix`).
  - `tenant_switch_test.go:384-389` borra `user_sessions:<user.ID>`/`otherUser.ID` **solo al final**
    (`t.Cleanup`), no antes de la aserción.
- `tests/tests.go:11-33` no toca Redis (no hay reset central).
- Evidencia empírica:
  - Redis DB 10 limpio (`FLUSHDB`) → `go test ./... -count=1` = **163 PASS / 0 FAIL**; el test
    aislado pasa 3× seguidas; la suite completa pasa 2× seguidas.
  - Redis DB 10 con claves obsoletas cuyo ID colisiona → falla la aserción (`got N`, N>2).
  - El estado sucio provino de una corrida abortada (p.ej. la registrada en
    `baseline_failures.txt` con `must be owner of table`), cuya limpieza nunca corrió.
- **Conclusión de clasificación**: defecto de **test/entorno**. El código de producto
  (`services.SessionIndex.Track/RevokeOne/RevokeAll`, `services/session_index.go:21-94`) es correcto.
- Compartido por 5 archivos de test que usan Redis DB 10 y la misma clave sin prefijo:
  `tenant_switch_test.go:60`, `auth_test.go:29/58`, `session_index_test.go:22/38`,
  `auth_handlers_test.go:50`, `agent_cache_test.go:205`.

### 0.2. Contexto en `Conversations/Index` y tipos realtime

- Handler: `handlers/conversations/index.go:285-296` no emite `inboxes`, `agents`, `contacts`,
  `app_env`, `can_simulate_inbound`.
- Página: `resources/js/pages/Conversations/Index.tsx:77-83` los declara opcionales; gate
  `import.meta.env.DEV` en `:188`; fallbacks en `:534-617`.
- Tipos realtime: `InboxUpdatedEvent` (`resources/js/lib/realtime.ts:36-45`),
  `AvailabilityUpdatedEvent` (`:47-54`); no re-exportados desde `resources/js/types/index.ts`.

---

## 2. Modelo de datos y contratos

No hay cambios de esquema de base de datos ni migraciones nuevas. Se ajustan contratos existentes:

### 2.1. Estado de sesiones Redis (ítem 1)

- El índice `user_sessions:<user_id>` debe quedar **determinista** en el test: 2 miembros tras los
  dos logins, antes de `RevokeAll`.
- **No se cambia `services/session_index.go`** (ni `RevokeAll`, ni el formato de la clave).
- Estrategia fijada: **Opción (a) + (c)**.
  - **(a)** En `tests/feature/tenant_switch_test.go`, eliminar `user_sessions:<user.ID>` y
    `user_sessions:<otherUser.ID>` **antes** de `loginBrowser` (además del `t.Cleanup` existente).
  - **(c)** En `tests/tests.go`, limpieza de Redis DB 10 **una sola vez en `TestMain`** (no dentro
    de tests paralelos).
- Descartada la Opción (b) (prefijar `userSessionsKey`).

### 2.2. Props de `Conversations/Index` (ítem 3)

El handler `handlers/conversations/index.go:285-296` ya serializa `ConversationProp`,
`ConversationInboxProp` (`:72-79`), `ContactProp` (`:82-88`) y `AgentProp` (`:92-98`). Se deben
emitir props opcionales, tenant-scoped y sin secretos/config:

| Prop Inertia | Tipo Go (reutilizar) | Forma TS esperada | Regla |
|---|---|---|---|
| `inboxes` | `[]ConversationInboxProp` | `Array<ConversationInbox \| Inbox>` (`conversation.ts:25`) | tenant-scoped, **`deleted_at IS NULL`** |
| `agents` | `[]AgentProp` | `Agent[]` (`agent.ts:3-8`; `kind: 'human'\|'ai'`) | tenant-scoped |
| `contacts` | `[]ContactProp` | `Contact[]` (`conversation.ts:37-43`) | tenant-scoped |
| `can_simulate_inbound` | `bool` | `boolean` | `env == config.Local \|\| env == config.Testing` (`actions.go:183-185`) |
| `app_env` | `string` (`config.From(r).App.Env`) | `string` | **solo si el TSX realmente lo lee** |

- `app_env` se incluye únicamente si tras el cambio en el TSX sigue siendo leído; si se retira el
  gate `import.meta.env.DEV` y ya no se usa, no se emite y se elimina de la interfaz TS.
- No exponer `config` ni `revealed_webhook_secret` en las props (reutilizar los structs públicos).

### 2.3. Tipos realtime (ítem 4)

- `InboxUpdatedEvent` (hoy `resources/js/lib/realtime.ts:36-45`) → `resources/js/types/inbox.ts`.
- `AvailabilityUpdatedEvent` (hoy `resources/js/lib/realtime.ts:47-54`) → `resources/js/types/agent.ts`.
- Re-exportar ambos desde `resources/js/types/index.ts` (hoy `:1-32`, sin ellos).
- `resources/js/lib/realtime.ts` importa esos tipos desde `@/types` en lugar de definirlos
  (ya importa otros eventos en `realtime.ts:4-14`).
- Consumidores a actualizar: `resources/js/pages/Conversations/Index.tsx:42-52` (importa desde
  `@/lib/realtime`), sitios `:664` y `:784`.

---

## 3. Arquitectura de la solución

### 3.1. Ítem 1 — Test de revocación de sesiones Redis (bloqueante)

- **No modificar `services/session_index.go`.**
- **Opción (a)**: en `tests/feature/tenant_switch_test.go`, borrar `user_sessions:<user.ID>` y
  `user_sessions:<otherUser.ID>` **antes** de `loginBrowser` (`:407`) y antes de la aserción
  `:430-432`, además del `t.Cleanup` ya presente (`:384-389`).
- **Opción (c)**: en `tests/tests.go`, añadir limpieza de Redis DB 10 una sola vez en `TestMain`
  (sin tocar entradas dentro de tests paralelos) para eliminar residuos entre corridas.
- **Entorno local**: asegurar que la DB de test prepare/dropee tablas sin `must be owner`
  (ownership de `public.*` alineado con `DB_TEST_URL`).

### 3.2. Handoff Local (`INT015`) — ejecución manual del usuario

Este ítem no se valida de forma automática por el agente. El agente solo debe:
- **Confirmar** que `.env.example` tiene las claves correctas (`BROADCAST_CONNECTION=reverb`,
  `REVERB_*`, `VITE_REVERB_*`, `QUEUE_CONNECTION=redis`, `REDIS_QUEUE_CONNECTION=default`,
  `REDIS_QUEUE=default`).
- **No editar** el `.env` local del usuario.
- **Dejar en el resumen de cierre** el siguiente bloque de Handoff Local para que el usuario ejecute:

```
# 1) Copiar a .env local (4 claves)
BROADCAST_CONNECTION=reverb
REVERB_APP_ID=<krm-desk>
REVERB_APP_KEY=<krm-desk-local-key>
REVERB_APP_SECRET=<krm-desk-local-secret>

# 2) Comandos
make migrate
make seed
make seed SEEDER=demo
go run . queue:work
go run . reverb:start

# 3) Verificación manual (usuario)
1. Crear inbox cifrada + conversación en KOIOSOFT.
2. Cambiar a DEMO Tenant vía TenantSwitcher y confirmar aislamiento.
3. Procesar un mensaje saliente por queue:work.
4. Verificar badges human/ai y actualizaciones en vivo (mensajes, delivery,
   notas internas, typing, availability).
```

### 3.3. Ítem 3 — Props de servidor para `Conversations/Index`

- **Handler** (`handlers/conversations/index.go:285-296`): añadir al `inertia.Props`:
  - `inboxes`: tenant-scoped, **filtrando `deleted_at IS NULL`**, sin config ni secretos.
  - `agents`, `contacts`: tenant-scoped, reutilizando `AgentProp`/`ContactProp`.
  - `can_simulate_inbound`: `env == config.Local || env == config.Testing` (`actions.go:183-185`).
  - `app_env`: solo si el TSX lo sigue leyendo.
- **Página** (`resources/js/pages/Conversations/Index.tsx`): consumir las props; **retirar el
  fallback `import.meta.env.DEV` para `can_simulate_inbound`** (default `false` si no viene prop).
- Asegurar que las props no exponen config ni secretos.
- **Feature test obligatorio**: verificar aislamiento por tenant de `inboxes`/`agents`/`contacts` y
  que `can_simulate_inbound` es `true` en `local`/`testing` y `false` en `production`.

### 3.4. Ítem 4 — Consolidar tipos realtime

- Mover `InboxUpdatedEvent` a `resources/js/types/inbox.ts`.
- Mover `AvailabilityUpdatedEvent` a `resources/js/types/agent.ts`.
- Re-exportar ambos desde `resources/js/types/index.ts`.
- Actualizar imports en `resources/js/lib/realtime.ts` y en `Conversations/Index.tsx:42-52`.

---

## 4. Impacto en SPEC

| Archivo | Cambio |
|---|---|
| `tests/feature/tenant_switch_test.go` | Limpieza previa de `user_sessions:<id>` antes de `loginBrowser` (Opción a) |
| `tests/tests.go` | Limpieza de Redis DB 10 en `TestMain` (Opción c) |
| `handlers/conversations/index.go` | Props `inboxes` (con `deleted_at IS NULL`), `agents`, `contacts`, `can_simulate_inbound` (y `app_env` solo si se lee); sin secretos/config |
| `resources/js/pages/Conversations/Index.tsx` | Consumir props; retirar fallback `import.meta.env.DEV` para `can_simulate_inbound` |
| `tests/feature/...` (conversations) | Feature test obligatorio: aislamiento por tenant + `can_simulate_inbound` (`local`/`testing` vs `production`) |
| `resources/js/lib/realtime.ts` | Importar tipos desde `types/`, no definirlos |
| `resources/js/types/inbox.ts` | Añadir `InboxUpdatedEvent` |
| `resources/js/types/agent.ts` | Añadir `AvailabilityUpdatedEvent` |
| `resources/js/types/index.ts` | Re-exportar ambos eventos |

---

## 5. Criterios de aceptación

1. La base de test prepara/droppea tablas sin `must be owner` (ownership alineado con `DB_TEST_URL`).
2. `TestTenantSwitchBulkSessionRevocationRedirectsAllSessionsToLogin` pasa de forma **determinista**
   (en `make test` y en aislamiento) desde cualquier estado de Redis DB 10.
3. `make test` termina en verde (163 PASS / 0 FAIL) de forma reproducible.
4. `Conversations/Index` recibe `inboxes` (solo no borradas), `agents`, `contacts`,
   `can_simulate_inbound` desde `handlers/conversations/index.go`, tenant-scoped y sin config/secretos;
   el feature test de aislamiento + `can_simulate_inbound` pasa.
5. `InboxUpdatedEvent` y `AvailabilityUpdatedEvent` viven en `resources/js/types/` y se re-exportan
   desde `resources/js/types/index.ts`; `lib/realtime.ts` ya no los define.
6. `npm run types:check`, `npm run check`, `npm run build` y `npm run build:ssr` en éxito.
7. `can_simulate_inbound` ya no depende de `import.meta.env.DEV` en `Conversations/Index.tsx`
   (default `false` sin prop); `.env.example` confirmado con las claves correctas y bloque de
   Handoff Local en el resumen de cierre.

---

## 6. Plan de verificación y pruebas

### 6.1. Regresión existente

- `make test` completo (objetivo: 0 fallos; 163 PASS).
- `npm run types:check`, `npm run check`, `npm run build`, `npm run build:ssr`.

### 6.2. Pruebas nuevas / ajustes

- Test de revocación determinista (ítem 1): limpieza previa del índice y aserción reproducible.
- Feature test obligatorio de `Conversations/Index`: aislamiento por tenant de `inboxes`/`agents`/
  `contacts` y `can_simulate_inbound` (`local`/`testing` vs `production`).
- Verificación estática de imports tras mover los tipos realtime (ítem 4) vía `types:check`.

### 6.3. Orden de ejecución

1. **Ítem 1** (bloqueante): limpieza previa en `tenant_switch_test.go` (a) + `TestMain` en
   `tests/tests.go` (c) → `make test` verde y determinista.
2. **Ítem 4**: consolidar tipos realtime → `types:check`.
3. **Ítem 3**: props de servidor en `Conversations/Index` + retiro de `import.meta.env.DEV` + feature
   test obligatorio.
4. **Handoff Local** (§3.2): confirmar `.env.example` y documentar bloque en el resumen de cierre.
5. **Re-ejecutar todos los quality gates** y registrar la salida real.
