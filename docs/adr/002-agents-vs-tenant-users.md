# ADR-002: Separación de `agents` vs `tenant_users`

- **Estado:** Aceptado / Implementado
- **Contexto:** Las conversaciones y mensajes pueden ser atendidos tanto por personas (`users` con membresía en `tenant_users`) como por agentes de IA sin cuenta de usuario.
- **Decisión:**
  - Mantener `tenant_users` para membresía/autenticación/rol (`admin`|`agent`) y disponibilidad (`online`|`away`|`offline`).
  - Crear `agents` con `kind IN ('human', 'ai')` y CHECK `agents_kind_user_check`: `(kind = 'human' AND user_id IS NOT NULL) OR (kind = 'ai' AND user_id IS NULL)`.
  - Vincular agentes humanos con FK compuesta `(tenant_id, user_id) -> tenant_users(tenant_id, user_id)` (`agents_tenant_user_foreign`) e índice único parcial `WHERE user_id IS NOT NULL`.
  - **Discrepancia documentada:** en la migración real `2024_01_01_000070_create_agents_table.go`, la FK compuesta usa `ON DELETE CASCADE` (no `ON DELETE NO ACTION`). `ON DELETE NO ACTION` se usa en `conversations.inbox_id`, `conversations.contact_id` y `messages.sender_agent_id` para proteger el historial. **Efecto combinado actual:** borrar un registro en `tenant_users` sin mensajes elimina su fila en `agents` (`ON DELETE CASCADE`), mientras que si existen mensajes asociados el `ON DELETE NO ACTION` en `messages.sender_agent_id` frena el borrado. La baja de un `tenant_users` con mensajes asociados queda bloqueada por esa FK: no está definido si el borrado debe resolverse por desactivación lógica o por migración a `ON DELETE NO ACTION`.
- **Consecuencias:** Los agentes IA participan en asignaciones y mensajes sin requerir fila en `users`. Los payloads de frontend/tiempo real exponen `agent_uuid` y `agent_kind` sin filtrar IDs numéricos ni `user_id`.
