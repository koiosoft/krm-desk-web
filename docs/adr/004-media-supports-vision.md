# ADR-004: Regulación de media por `supports_vision` e inbox

- **Estado:** Parcial — la validación de adjuntos por canal está implementada; el flag literal `supports_vision` no existe.
- **Contexto:** Los adjuntos entrantes y salientes varían por canal (WhatsApp, Email, Livechat, etc.) y en el futuro podrán ser consumidos por modelos o agentes IA con o sin capacidad de visión.
- **Decisión:**
  - **Implementado hoy:** centralizar la validación de adjuntos en `services/attachment_validation.go` (MIME type, tamaño, estado `pending`|`ready`|`failed` y `storage_disk`) y en `inbox/channel_driver.go`. Persistir metadata sanitizada en `attachments` (sin exponer `storage_path` ni IDs internos en Inertia/Reverb).
  - **Sin implementar:** el flag literal `supports_vision` no existe en `models/` ni en `database/migrations/`.
- **Consecuencias:** Hoy los errores de entrega y fugas de rutas locales ya están mitigados en `services/attachment_validation.go`; la regulación por capacidad de visión queda pendiente del runtime de agentes IA.
