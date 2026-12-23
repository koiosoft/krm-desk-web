---
description: Feature requirements — functional and non-functional needs, use cases, and business criteria for new functionality. Consumed by sdd-plan-feature to produce .sdd/plans/FEATURE.md.
category: SDD
---
# REQUERIMIENTO SDD: SPRINT 1A — TENANCY, RLS, AUTH, USER Y SHELL MÍNIMO (KRM-DESK)

## 1. Objetivo
Implementar la base Multi-Tenant de **KRM-Desk** sobre **Laravel for Go** (`https://laravel.com/go`) con aislamiento estricto por **Row-Level Security (RLS)** en PostgreSQL, autenticación local con sesiones en Redis, gestión de identidades y contactos, y un corte vertical mínimo de Frontend (**Inertia + React + TypeScript + Tailwind CSS v4 + shadcn/ui**) que permita iniciar sesión, renderizar la marca del tenant activo y cambiar de workspace (*Tenant Switcher*).

## 2. Guardrails y Verificación Previa Obligatoria
- **Contratos de Capa 0:** Cumplir estrictamente `.sdd/core/SPEC.md`, `.sdd/core/CONVENTIONS.md`, `.sdd/core/specs/DATABASE_RLS.md`, `.sdd/core/specs/ENVIRONMENT.md`, `.sdd/core/specs/FRONTEND_UI.md` y `.sdd/core/specs/INFRA_DOCKER.md`.
- **Framework Truth (Laravel for Go):** Antes de diseñar el plan o usar cualquier API del framework, consultar las skills locales en `.agents/skills/` (`writing-laravel-go-apps`, `database-and-models`, `validation-and-input`, `auth-and-authorization`, `testing-laravel-go-apps`, `inertia-frontend`) y `go.mod`. No asumir APIs de Laravel PHP ni de Goravel.
- **Puntos de API a verificar contra `.agents/skills/` antes de planificar:**
  1. Apertura de transacción por request y propagación de `context.Context` (`database-and-models`).
  2. Autenticación nativa y almacenamiento de atributos adicionales en sesión Redis (`auth-and-authorization`).
  3. Mecanismo exacto de verificación CSRF entre Inertia React y Laravel for Go (`inertia-frontend`, `auth-and-authorization`).
  4. Mecanismo nativo para seeders o comandos idempotentes (`database-and-models`).
  5. Setup de `laraveltest.RefreshDatabase` para otorgar permisos a `krm_app` en la base temporal antes de ejecutar `SET LOCAL ROLE krm_app` (`testing-laravel-go-apps`).
- **Implementación nativa:** Implementar tenancy y RLS de forma nativa en el proyecto, sin dependencias externas de tenancy.
- **Separación de privilegios:** Migraciones únicamente vía `make migrate` (`DB_MIGRATE_URL` / `krm_migrator`). El runtime corre estrictamente bajo `krm_app` (`NOBYPASSRLS`) y nunca utiliza `krm_migrator`.

---

## 3. Modelo de Datos y Políticas RLS (PostgreSQL)

Todas las tablas y columnas usan `snake_case`. Toda tabla con aislamiento por tenant debe habilitar `ENABLE ROW LEVEL SECURITY` y `FORCE ROW LEVEL SECURITY`.

### 3.1. Tablas y Esquema Mínimo
- **`tenants`** (tabla raíz de workspaces):
  - Columnas: `id` (`BIGINT` PK), `uuid` (`UUID` único), `name`, `slug` (único), `brand_primary`, `brand_accent`, `logo_url`, `is_active`, `created_at`, `updated_at`.
  - Convención de identificadores: `id` (`BIGINT`) se usa exclusivamente para llaves foráneas internas (`tenant_id`) y `app.current_tenant_id`; `uuid` (y `slug` en rutas amigables) es el único identificador expuesto en URLs y props de Inertia.
- **`users`** (identidad global):
  - Columnas: `id` (`BIGINT` PK), `email` (único), `password_hash`, `name`, `created_at`, `updated_at`.
- **`tenant_users`** (membresía de usuarios por tenant — con RLS):
  - Columnas: `id`, `tenant_id` (FK → `tenants.id`), `user_id` (FK → `users.id`), `role`, `availability` (constraint `CHECK` con valores `online | away | offline`, default `offline`), `last_active_at`, `created_at`, `updated_at`.
  - Índice único compuesto: `(tenant_id, user_id)`.
- **`contacts`** (con RLS):
  - Columnas: `id`, `tenant_id`, `uuid`, `name`, `email`, `phone`, `external_id`, `created_at`, `updated_at`.
- **`visitors`** (con RLS):
  - Columnas: `id`, `tenant_id`, `uuid`, `contact_id` (nullable, FK → `contacts.id`), `last_seen_at`, `created_at`, `updated_at`.
- **`contact_notes`** (con RLS):
  - Columnas: `id`, `tenant_id`, `contact_id` (FK → `contacts.id`), `author_user_id` (FK → `users.id`), `body`, `created_at`, `updated_at`.

### 3.2. Políticas RLS
- **Tablas de dominio (`contacts`, `visitors`, `contact_notes`):** Aislamiento estricto por `tenant_id = current_setting('app.current_tenant_id', true)::bigint` para lectura y escritura.
- **`tenant_users` (política dual):**
  - `FOR SELECT`: permite leer filas donde `tenant_id = current_setting('app.current_tenant_id', true)::bigint OR user_id = current_setting('app.current_user_id', true)::bigint`.
  - Escrituras (`INSERT`, `UPDATE`, `DELETE`): restringidas estrictamente a `tenant_id = current_setting('app.current_tenant_id', true)::bigint`.
- **`tenants`:**
  - `FOR SELECT`: filtrado estrictamente por membresía del usuario autenticado (`EXISTS` en `tenant_users` donde `tenant_users.tenant_id = tenants.id AND tenant_users.user_id = current_setting('app.current_user_id', true)::bigint`), sin exponer nunca el catálogo global.

### 3.3. Seeder Idempotente
- Sembrado inicial idempotente de **KOIOSOFT (Tenant #1)** y su usuario administrador base.
- Claves de idempotencia (upsert): `tenants.slug = 'koiosoft'` y `users.email`.
- La contraseña inicial del administrador se lee desde variable de entorno (sin secretos hardcodeados en código).

---

## 4. Backend: Contexto RLS, Auth, Sesiones y Lógica de Dominio

### 4.1. Middleware de Contexto y Transacción por Request
- En cada request autenticado, el middleware de contexto abre una transacción de base de datos, ejecuta `set_config('app.current_tenant_id', ..., true)` y `set_config('app.current_user_id', ..., true)` (ámbito local a la transacción) y propaga ese `context.Context` al handler y servicios.
- Queda prohibido ejecutar consultas de dominio usando conexiones fuera del contexto de la transacción activa (p. ej., `context.Background()`).

### 4.2. Autenticación, Sesiones en Redis y CSRF
- **Autenticación local:** Usar el sistema nativo de autenticación y sesión en Redis de Laravel for Go, almacenando `active_tenant_id` dentro de la sesión.
- **Revocación masiva:** Mantener un índice ligero en Redis (`user_sessions:<userID>`) que permita revocar todas las sesiones activas de un usuario (al cambiar contraseña o desactivar cuenta), además del cierre de sesión individual.
- **Flujo de Login:**
  1. Validar credenciales contra la tabla global `users`.
  2. Abrir transacción seteando `app.current_user_id` para consultar las membresías en `tenant_users` y los tenants habilitados en `tenants`.
  3. Establecer `active_tenant_id` en la sesión Redis.
- **Tenant Switcher (`POST /tenant/switch`):**
  1. Dentro de la transacción con `app.current_user_id` seteado, revalidar contra `tenant_users` que el usuario mantiene membresía activa en el tenant destino (identificado por `uuid` en la petición).
  2. Actualizar `active_tenant_id` en la sesión si es válido; rechazar con error de autorización si no tiene acceso.
  3. Emitir un **log estructurado** con `user_id`, `from_tenant_id`, `to_tenant_id`, `ip` y `timestamp`.
- **Protección CSRF:** Todas las mutaciones (`POST /login`, `POST /logout`, `POST /tenant/switch`) requieren verificación CSRF activa mediante el middleware nativo del framework.

### 4.3. Reglas de Identidad, Contactos y Caché
- **Política de contraseñas:** Longitud de **12 a 72 bytes** con hashing `bcrypt`, sin composición forzada de caracteres (alineado a NIST SP 800-63B).
- **Resolución idempotente de contactos:** Crear o resolver contactos por `(tenant_id, email)` o `(tenant_id, phone)` operando estrictamente bajo el RLS del tenant activo.
- **Caché y actividad scoped por tenant en Redis:**
  - Caché de agentes: clave `tenant:{id}:agent:{user_id}` con TTL de 10 minutos.
  - Debounce de `last_active_at`: clave `tenant:{id}:agent:{user_id}:last_active_debounce` con ventana de 30 segundos.
  - Prohibido usar mapas globales en memoria indexados solo por `user_id`.
- **Validación de `logo_url`:** Permitir únicamente rutas relativas bajo `/storage/...` o URLs `https://` válidas; rechazar `data:` y `javascript:`.

---

## 5. Frontend: Corte Vertical Mínimo (Inertia + React + TypeScript + shadcn/ui)

- **Payloads y tipado:** Props de Inertia en `snake_case`; variables, hooks y utilidades en `camelCase`; componentes en `PascalCase`; TypeScript estricto sin `any`.
- **Página `Login`:** Formulario construido con primitivos de `shadcn/ui` (`Card`, `Input`, `Label`, `Button`), manejo de errores de validación vía Inertia y envío de token CSRF.
- **Shell Autenticado (`AppLayout`):**
  - Mapeo dinámico de los colores del tenant activo hacia tokens CSS semánticos (`brand_primary` → `--primary`, `brand_accent` → `--accent`), calculando automáticamente `--primary-foreground` por luminancia para garantizar contraste legible.
  - Cabecera/barra lateral responsiva mostrando Logo + Nombre del Tenant activo, **Tenant Switcher** funcional (enviando el `uuid` del tenant destino) y botón de Logout (`POST /logout` con CSRF).
- **Página `Dashboard`:** Vista autenticada mínima mostrando el tenant activo (`name`, `uuid`, `slug`), el rol/disponibilidad del usuario y sus datos básicos para validar de punta a punta la sesión, el branding y el cambio de workspace.

---

## 6. Criterios de Aceptación (Definition of Done)

1. **Aislamiento RLS real en `make test`:**
   - Un helper de setup en los tests RLS garantiza los permisos necesarios (`USAGE` en esquema/secuencias y DML sobre tablas) para `krm_app` en la base temporal creada por `RefreshDatabase` antes de ejecutar `SET LOCAL ROLE krm_app`.
   - Feature tests crean Tenant #1 y Tenant #2 y demuestran que bajo `SET LOCAL ROLE krm_app` las consultas y escrituras en contexto de Tenant #2 devuelven `0` filas o son bloqueadas sobre `tenant_users`, `contacts`, `visitors` y `contact_notes` de Tenant #1, y que `tenants` solo expone los workspaces con membresía del usuario.
2. **Test de concurrencia del pool:**
   - Test concurrente dentro de `make test` que lanza goroutines paralelas contra el mismo pool de conexiones (una bajo Tenant #1 y otra bajo Tenant #2, ejecutando bajo `SET LOCAL ROLE krm_app`) verificando cero fugas de `app.current_tenant_id`.
3. **Auth, Sesiones y Seguridad probadas:**
   - Tests cubren login válido/inválido, validación de contraseña (12–72 bytes), protección CSRF en login/logout/switch, revocación masiva de sesiones (`user_sessions:<userID>`), revalidación de membresía en Tenant Switcher (incluyendo revocación de acceso) y validación de `logo_url`.
4. **Flujo E2E en navegador:**
   - Login con el admin de KOIOSOFT → renderizado de `Dashboard` con branding del tenant y contraste legible → cambio de workspace vía *Tenant Switcher* actualizando contexto y tokens CSS → Logout limpiando la sesión en Redis.
5. **Puerta de calidad en verde:**
   - `go vet ./...`
   - `make test`
   - `npm run types:check`
   - `npm run check`
   - `npm run build`