# FOLLOW_UP — Sprint 2B

**Origen:** Cierre del ciclo `FEATURE-2026-12-25-134150` y limpieza post-cierre.
**Estado:** Todos los ítems accionables sin dependencia de Sprint 2B quedaron resueltos. Solo permanece abierto **`E6`**, diferido explícitamente al scheduler de `automation`.

---

## Pendiente (depende de Sprint 2B)

### `E6` — Recuperación de mensajes atascados en `processing`
- **Alcance:** job/tarea periódica que detecte y recupere mensajes salientes que queden bloqueados en estado `processing` (p. ej., tras crash o reinicio del worker).
- **Dependencia:** se diseñará junto al scheduler de `automation` en Sprint 2B (frecuencia, timeout y política de reintentos).
