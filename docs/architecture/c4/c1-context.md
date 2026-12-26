# C1 — Diagrama de Contexto

> **Fecha:** 2026-12-26 (pre-Sprint 2B) — **Alcance:** Contexto de sistema y canales externos de KRM-Desk.  
> **Leyenda:** `[IMPLEMENTED]` · `[IN_PROGRESS]` · `[PLANNED]`

```mermaid
flowchart LR
    agent["Agente Humano / Admin<br/>[IMPLEMENTED]"]
    contact["Contacto Externo<br/>[IMPLEMENTED]"]
    krm["KRM-Desk SaaS<br/>(Laravel for Go + Inertia/React)<br/>[IMPLEMENTED]"]
    wa["WhatsApp Cloud API<br/>[IMPLEMENTED]"]
    email["Proveedor Email<br/>[IMPLEMENTED]"]
    livechat["Livechat Widget<br/>[IN_PROGRESS]"]
    meta["Meta (IG/FB)<br/>[PLANNED]"]
    meli["MercadoLibre<br/>[PLANNED]"]

    agent -->|"HTTPS / Inertia / WebSocket"| krm
    contact -->|"Mensajes"| wa
    contact -->|"Email"| email
    wa <-->|"Webhooks / Graph API"| krm
    email <-->|"Inbound/Outbound"| krm
    livechat -.-> krm
    meta -.-> krm
    meli -.-> krm
```

[← Volver a ARCHITECTURE.md](../../../ARCHITECTURE.md)
