# C2 — Diagrama de Contenedores

> **Fecha:** 2026-12-26 (pre-Sprint 2B) — **Alcance:** Contenedores principales de runtime y persistencia de KRM-Desk.  
> **Leyenda:** `[IMPLEMENTED]` · `[IN_PROGRESS]` · `[PLANNED]`

```mermaid
flowchart TB
    subgraph Client["Navegador"]
        spa["SPA Inertia + React + TS<br/>(resources/js)<br/>[IMPLEMENTED]"]
    end

    subgraph App["Backend Go (go.laravel.com)"]
        web["Web / Inertia / Webhook Router<br/>(routes/web.go, routes/webhooks.go)<br/>[IMPLEMENTED]"]
        worker["Queue Worker<br/>(jobs/*)<br/>[IMPLEMENTED]"]
        reverb["Reverb WebSocket Server<br/>(routes/channels.go, ws/*)<br/>[IMPLEMENTED]"]
        sched["Scheduler automation (E6)<br/>[PLANNED]"]
    end

    subgraph Data["Persistencia y Broker"]
        pg[("PostgreSQL + RLS<br/>(21 tablas)<br/>[IMPLEMENTED]")]
        redis[("Redis 7 (redis:7-alpine)<br/>127.0.0.1:6379<br/>[IMPLEMENTED]")]
        disk[("Local Media Storage<br/>(services/local_media_storage.go)<br/>[IMPLEMENTED]")]
        s3[("Object Storage S3<br/>[PLANNED]")]
    end

    spa -->|"HTTPS (Inertia / JSON)"| web
    spa <-->|"WS (Echo / Pusher)"| reverb
    web -->|"WithUserTx / WithTenantTx / WithTenantOnlyTx"| pg
    web -->|"SESSION_DRIVER / CACHE_STORE / Encola jobs"| redis
    web -->|"Adjuntos locales"| disk
    worker -->|"WithTenantOnlyTx"| pg
    worker -->|"Consume jobs (QUEUE_CONNECTION=redis)"| redis
    worker --> disk
    worker -.-> s3
    worker -->|"Broadcast"| reverb
    web -->|"Broadcast"| reverb
    reverb -->|"Auth (ws/authorization.go)"| pg
    sched -.-> pg
```

> **Nota:** las tablas `sessions`, `cache`, `cache_locks`, `jobs`, `job_batches`, `job_batch_jobs` y `failed_jobs` existen en PostgreSQL por el esquema base de Laravel for Go, pero el runtime por defecto (`.env.example`) usa **Redis** (`SESSION_DRIVER=redis`, `CACHE_STORE=redis`, `QUEUE_CONNECTION=redis`). `reverb` no tiene scaling/pub-sub en Redis configurado en `.env.example` ni `compose.yaml`.

[← Volver a ARCHITECTURE.md](../../../ARCHITECTURE.md)
