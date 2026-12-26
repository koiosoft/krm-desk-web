# C3 — Diagrama de Componentes (Backend Go)

> **Fecha:** 2026-12-26 (pre-Sprint 2B) — **Alcance:** Componentes Go reales (`handlers/`, `services/`, `inbox/`, `jobs/`, `ws/`).  
> **Leyenda:** `[IMPLEMENTED]` · `[IN_PROGRESS]` · `[PLANNED]`

```mermaid
flowchart LR
    subgraph Handlers["handlers/ [IMPLEMENTED]"]
        h_auth["auth / tenant_switch"]
        h_conv["conversations"]
        h_inbox["inboxes"]
        h_att["attachment"]
        h_pres["presence"]
        h_wh["webhook"]
    end

    subgraph Core["Dominio / Servicios [IMPLEMENTED]"]
        s_tc["services.TenantContext"]
        s_si["services.session_index"]
        s_att["services.attachment_validation"]
        s_ms["services.local_media_storage"]
        s_cr["services.contact_resolver"]
        d_wa["inbox.whatsapp"]
        d_em["inbox.email"]
        c_ev["conversation/events.go"]
    end

    subgraph Async["jobs/ & ws/ [IMPLEMENTED]"]
        j_in["jobs.process_incoming_message"]
        j_out["jobs.send_outgoing_message"]
        j_ws["jobs.process_whatsapp_status"]
        j_dl["jobs.download_whatsapp_media"]
        j_off["jobs.check_agent_offline"]
        ws_auth["ws.authorization"]
        ws_b["ws.broadcast"]
    end

    h_auth --> s_tc
    h_auth --> s_si
    h_conv --> s_tc
    h_conv --> c_ev
    h_conv --> j_out
    h_inbox --> s_tc
    h_att --> s_tc
    h_att --> s_ms
    h_wh --> s_tc
    h_wh --> j_in
    h_wh --> j_ws
    j_in --> s_tc
    j_in --> s_cr
    j_in --> j_dl
    j_in --> c_ev
    j_in --> ws_b
    j_dl --> s_att
    j_dl --> s_ms
    j_out --> s_tc
    j_out --> d_wa
    j_out --> d_em
    j_out --> ws_b
    c_ev --> ws_b
    h_pres --> ws_b
    h_pres --> j_off
    ws_auth --> s_tc
```

[← Volver a ARCHITECTURE.md](../../../ARCHITECTURE.md)
