# Flujo — Webhook Entrante

> **Fecha:** 2026-12-26 (pre-Sprint 2B) — **Alcance:** Secuencia de webhook entrante, resolución pre-RLS, adjuntos y broadcast Reverb.  
> **Leyenda:** `[IMPLEMENTED]` · `[IN_PROGRESS]` · `[PLANNED]`

```mermaid
sequenceDiagram
    participant Ext as Proveedor Externo (WhatsApp)
    participant WH as handlers/webhook (POST)
    participant Idx as webhook_tenants / webhook_endpoints (sin RLS)
    participant DB as PostgreSQL (WithTenantOnlyTx / RLS)
    participant Q as Queue Worker (jobs/)
    participant FS as LocalMediaStorage
    participant WS as Reverb (ws/broadcast.go)
    participant UI as React / Echo

    Ext->>WH: POST /webhooks/{channel}/{tenant_uuid}/{inbox_uuid}
    WH->>Idx: Resuelve tenant_id e inbox_id (is_active, deleted_at IS NULL)
    Idx-->>WH: tenant_id, inbox_id, channel
    WH->>DB: WithTenantOnlyTx(tenant_id) valida inbox/secret
    WH->>Q: Encola process_incoming_message (o process_whatsapp_status)
    WH-->>Ext: 200 OK
    Q->>DB: WithTenantOnlyTx(tenant_id) upsert contact/conversation/message
    opt Tiene media
        Q->>DB: Crea fila attachments (status='pending')
        Q->>FS: download_whatsapp_media guarda archivo local
        Q->>DB: Actualiza attachments (status='ready')
        Q->>WS: Broadcast .attachment.updated
    end
    Q->>WS: Broadcast .message.received / .conversation.updated
    WS-->>UI: Evento en canal privado tenant.{uuid}.inboxes / conversation.{uuid}
```

[← Volver a ARCHITECTURE.md](../../../ARCHITECTURE.md)
