---
description: Requerimientos de seguimiento consolidados (Bootstrap + Sprint 1A) — correcciones técnicas, limpieza de dependencias y mejoras de DX antes del Sprint 1B.
category: SDD
---

# FOLLOW_UP Consolidado (Post-Bootstrap y Post-Sprint 1A)

## 1. Objetivo
Cerrar los pendientes técnicos y de calidad detectados tras los ciclos `BOOTSTRAP` y `Sprint 1A` sin introducir nuevas funcionalidades de negocio, dejando el repositorio limpio y listo para el Sprint 1B.

## 2. Correcciones y Mejoras a Ejecutar

### 2.1. Frontend — White-Label en Portales Radix (`AppLayout.tsx` / `TenantSwitcher.tsx`)
- **Problema:** Los componentes basados en Radix (`DropdownMenu`, `Dialog`, `Select`, `Popover`) se renderizan mediante portales fuera del `div` raíz de `AppLayout`, por lo que actualmente heredan `--primary` de `:root` en lugar de los tokens dinámicos del tenant activo.
- **Acción:** Sincronizar de forma reactiva `--primary`, `--accent` y `--primary-foreground` (calculado por luminancia) en `document.documentElement.style` (`:root`) cuando cambie `active_tenant` (con limpieza al desmontar el layout), garantizando que tanto el layout como todos los portales de `shadcn/ui` reflejen el branding del tenant.

### 2.2. Frontend — Consolidación de Tipos TypeScript
- **Problema:** `resources/js/types/index.ts` duplica tipos ya definidos en `resources/js/types/tenant.ts`.
- **Acción:** Consolidar una única fuente de verdad (manteniendo las definiciones en `resources/js/types/tenant.ts` y re-exportándolas desde `resources/js/types/index.ts`, o viceversa) y actualizar los imports afectados manteniendo TypeScript estricto sin `any`.

### 2.3. Backend / Dependencias — Higiene de `go.mod`
- **Problema:** `github.com/alicebob/miniredis/v2` figura como `// indirect` en `go.mod` pese a usarse directamente en `services/session_index_test.go`.
- **Acción:** Ejecutar `go mod tidy` para promover la dependencia y dejar `go.mod` / `go.sum` limpios.

### 2.4. Makefile — `make seed` y espera de healthcheck en `make infra-up`
- **Acción 1 (`make infra-up`):** Cambiar `docker compose up -d` por `docker compose up -d --wait` para que el comando bloquee hasta que PostgreSQL y Redis reporten estado `healthy`.
- **Acción 2 (`make seed`):** Agregar el target `seed` (declarado en `.PHONY`) que cargue `.env` (`set -a; . ./.env; set +a;`), falle rápido si `DB_MIGRATE_URL` está vacío y ejecute `DATABASE_URL="$$DB_MIGRATE_URL" go run . db:seed koiosoft`.

### 2.5. Testing RLS — Verificación explícita de `USAGE` en secuencias como `krm_app`
- **Problema:** El smoke test base de Bootstrap validó DML como `krm_app`, pero quedó pendiente confirmar de forma explícita el uso de secuencias (`nextval` / IDs autoincrementales) bajo `krm_app`.
- **Acción:** Verificar en `tests/feature/rls_isolation_test.go` que existe al menos un `INSERT` sin `id` explícito ejecutado bajo `SET LOCAL ROLE krm_app` (ejerciendo `USAGE` sobre la secuencia). Si aún no existe, agregar el caso de prueba dentro de esa suite.

## 3. Criterios de Aceptación (DoD)
1. **Puerta automática en verde:**
   - `go vet ./...`
   - `make test`
   - `npm run types:check`
   - `npm run check`
   - `npm run build` y `npm run build:ssr`
2. **Validación de `Makefile`:** `make infra-up` espera healthchecks y `make seed` ejecuta el seeder de KOIOSOFT de forma idempotente sin errores.
3. **Handoff Local obligatorio en el resumen de cierre:** Indicar explícitamente si hubo cambios en `.env.example`, migraciones o comandos locales que el desarrollador deba ejecutar en su máquina.

## 4. Fuera de Alcance
- No modificar archivos históricos cerrados bajo `.sdd/logs/development-cycles/BOOTSTRAP-2026-12-22-125333/`.
- No agregar tablas, migraciones ni endpoints del Sprint 1B.