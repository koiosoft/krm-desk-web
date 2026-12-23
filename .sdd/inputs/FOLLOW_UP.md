---
description: Requerimientos de seguimiento post-ciclo (FEATURE-2026-12-23-123809 y ajustes adhoc) — pendientes técnicos, verificación manual y notas operativas antes de Sprint 1B.
category: SDD
---

# FOLLOW_UP (Post-Sprint 1A y Cierre de Limpieza)

## 1. Objetivo
Registrar los pendientes menores no bloqueantes detectados al cerrar `FEATURE-2026-12-23-123809` y las correcciones adhoc previas al Sprint 1B, sin reabrir los ítems ya completados y commiteados.

## 2. Pendientes Técnicos (Código / Tests / Makefile)

### 2.1. Flake en `TestSeedKoiosoftRejectsUnprivilegedRuntimeRole`
- **Problema:** La prueba falló 1 vez en la primera invocación tras `RefreshDatabase` (luego pasó 6/6 y 5/5 en clon limpio). La causa probable es la ejecución de `SET LOCAL ROLE krm_app` fuera de una transacción explícita, por lo que depende del estado transaccional que deja el harness de pruebas.
- **Acción:** Envolver la ejecución de `SET LOCAL ROLE krm_app` y sus aserciones dentro de una transacción explícita dentro del test para eliminar la dependencia del estado previo de la conexión.

### 2.2. Override de `APP_ENV` desde `make`
- **Problema:** En `Makefile`, `set -a; . ./.env; set +a` sobreescribe cualquier variable pasada inline en la invocación (por ejemplo, `APP_ENV=production make seed SEEDER=demo` termina tomando `APP_ENV=local` desde `.env`). Esto no es un defecto del guard `assertDevEnvironment` (que sí rechaza producción al ejecutarse con `go run . db:seed demo --force`), pero impide probar el guard directamente vía `make`.
- **Acción:** Evaluar una de estas dos opciones:
  1. Preservar `APP_ENV` si ya viene definido en el entorno antes de cargar `.env` dentro del target `seed` en `Makefile` (o usar `APP_ENV=${APP_ENV:-local}` si aplica en el flujo local).
  2. Mantener el comportamiento actual del `Makefile` y documentar explícitamente que las verificaciones del guard en CI deben invocar `go run . db:seed demo --force` directo (sin `make`).
- **Opcional:** Añadir un comentario `NOTE:` en `assertDevEnvironment` (`database/seeders/demo_tenant_seeder.go`) explicando este comportamiento del `Makefile`.

## 3. Verificación Manual y Operativa (Pre-Sprint 1B)

### 3.1. Validación visual en navegador de `TASK004` (portales Radix + tokens White-Label)
Ejecutar en local con `KOIOSOFT` y `DEMO Tenant` (`#dc2626` / `#f59e0b`) ya sembrados:
- **Prueba A (tokens en `:root`):** En `/dashboard` con `KOIOSOFT`, confirmar que `document.documentElement.style.getPropertyValue('--primary')` devuelve un valor hex (no `""`) y que el check activo dentro del dropdown de `TenantSwitcher` hereda ese color.
- **Prueba B (cambio sin recarga):** Cambiar a `DEMO Tenant` desde `TenantSwitcher` y verificar que los tokens en `:root`, botones, badges y portal del menú cambian sin recargar la página.
- **Prueba C (limpieza en Logout):** Cerrar sesión y confirmar que al volver a `/login` las tres propiedades (`--primary`, `--primary-foreground`, `--accent`) se limpian en `document.documentElement.style` (`""`).
- **Prueba D (sin flash al refrescar):** Recargar `/dashboard` con `DEMO Tenant` activo y comprobar que el `style` inline evita el parpadeo perceptible hacia los colores por defecto de `app.css`.

## 4. Documentación Opcional (Diferible)
- **Entrada `make seed` en `.sdd/core/specs/INFRA_DOCKER.md` §5:** Si se desea reflejar `seed` como entrypoint normativo del task runner, gestionarlo mediante `.sdd/inputs/SPEC_UPDATE.md` (separado del flujo de features).

## 5. Criterios de Cierre (cuando se ejecuten los ítems 2.1 y 2.2)
- `TestSeedKoiosoftRejectsUnprivilegedRuntimeRole` pasa de forma determinista en ejecuciones repetidas (`-count=5`).
- `go vet ./...`, `make test` y checks de frontend continúan en verde si se toca código.
- El comportamiento elegido para `APP_ENV` en `make seed` queda documentado y verificado.