# Flujo — Respuesta de Agente

> **Fecha:** 2026-12-26 (pre-Sprint 2B) — **Alcance:** Secuencia de respuesta de agente, validación, envío saliente y broadcast Reverb.  
> **Leyenda:** `[IMPLEMENTED]` · `[IN_PROGRESS]` · `[PLANNED]`

```mermaid
sequenceDiagram
    participant UI as React (MessageComposer.tsx)
    participant H as handlers/conversations.StoreMessage
    participant MW as middleware.TenantContextTx
    participant Val as services/attachment_validation
    participant DB as PostgreSQL (RLS)
    participant Q as jobs/send_outgoing_message
    participant Drv as inbox/{whatsapp,email}
    participant WS as Reverb (ws/broadcast.go)

    UI->>H: POST /conversations/{uuid}/messages
    H->>MW: WithTenantTx(tenant_id, user_id)
    opt Adjunto o media
        H->>Val: Valida MIME, tamaño y compatibilidad con inbox (supports_vision [PLANNED])
        Val-->>H: OK o error de validación
    end
    H->>DB: Inserta message (sender_type='agent', sender_agent_id, status='pending')
    H->>Q: Encola send_outgoing_message (after commit)
    H->>WS: Broadcast .message.sent (o .internal_note.created)
    H-->>UI: 302/200 Inertia response
    Q->>DB: WithTenantOnlyTx(tenant_id) marca delivery_status='processing'
    Q->>Drv: Envía mensaje por driver del canal
    alt Éxito
        Q->>DB: delivery_status='sent', external_message_id
    else Fallo
        Q->>DB: delivery_status='failed', attempts++, last_error
    end
    Q->>WS: Broadcast .message.sent (actualiza delivery_status)
    WS-->>UI: Actualiza hilo en tiempo real
```

[← Volver a ARCHITECTURE.md](../../../ARCHITECTURE.md)
