# ADR-004: Regulación de media por `supports_vision` e inbox

- **Estado:** Aceptado / Parcialmente documentado en código (`services/attachment_validation.go`)
- **Contexto:** Los adjuntos entrantes y salientes varían por canal (WhatsApp, Email, Livechat, etc.) y pueden ser consumidos por modelos o agentes con o sin capacidad de visión.
- **Decisión:**
  - Centralizar la validación de adjuntos en `services/attachment_validation.go` (MIME type, tamaño, estado `pending`|`ready`|`failed` y `storage_disk`).
  - Persistir metadata sanitizada en `attachments` (sin exponer `storage_path` ni IDs internos en Inertia/Reverb).
  - En el envío y procesamiento de media hacia canales/IA, regular el contenido adjunto según las capacidades del inbox y `supports_vision` del consumidor (cuando se integre la capa de agentes IA).
- **Consecuencias:** Reduce errores de entrega en canales externos y previene fugas de rutas locales de almacenamiento.
- **Nota de verificación:** el flag literal `supports_vision` no apareció en los archivos inspeccionados de `models/` ni `migrations/`; la validación actual se apoya en `services/attachment_validation.go` y `inbox/channel_driver.go`.
