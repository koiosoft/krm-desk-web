# C1 — Diagrama de Contexto

> **Fecha:** 2026-12-26 (pre-Sprint 2B) — **Alcance:** Contexto de sistema y canales externos de KRM-Desk.  
> **Leyenda:** `[IN_PROGRESS]` marca un área en transición.

```mermaid
flowchart LR
    agent["Agente Humano / Admin"]
    contact["Contacto Externo"]
    krm["KRM-Desk SaaS<br/>(Laravel for Go + Inertia/React)"]
    wa["WhatsApp Cloud API"]
    email["Proveedor Email"]
    livechat["Livechat Widget<br/>[IN_PROGRESS]"]

    agent -->|"HTTPS / Inertia / WebSocket"| krm
    contact -->|"Mensajes"| wa
    contact -->|"Email"| email
    wa <-->|"Webhooks / Graph API"| krm
    email <-->|"Inbound/Outbound"| krm
    livechat -.-> krm
```

[← Volver a ARCHITECTURE.md](../../../ARCHITECTURE.md)
