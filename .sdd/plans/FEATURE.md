---
description: Feature plan for Sprint 2A-Hardening — closing FOLLOW_UP.md security, robustness, data-contract, frontend, and E2E test items before Sprint 2B.
category: SDD
---

# Feature Plan — Sprint 2A-Hardening (Cierre de FOLLOW_UP)

## 0. Summary
This micro-cycle hardens the Sprint 2A delivery (`FEATURE-2026-12-24-191247`, commit `9a3cb07`) by closing the security, multi-tenant integrity, pipeline robustness, minor contract/UI fixes, and E2E test coverage findings from `.sdd/inputs/FOLLOW_UP.md`. It benefits multi-tenant KRM-Desk operators sharing a single Meta App by preventing cross-tenant webhook injection, client-controlled status tampering, SSRF/credential leaks, lost webhook dispatches, and media/status race conditions before Sprint 2B begins.

## 1. Scope
- **In scope:**
  - **Priority 1 (Security & integrity):**
    - `S1`: Validate `phone_number_id` (and `waba_id` when configured) against the resolved inbox in `handlers/webhook/handler.go`, discarding mismatched `entry`/`change` items.
    - `S2`: Reject or strip reserved keys (`whatsapp_*`, `wa_*`, `to`, `wa_id`) in `form.ChannelMetadata` on conversation and message creation handlers; `SendOutgoingMessageJob` must never trust client-provided metadata as recipient (`to` / `wa_id`).
    - `S3`: Harden `config/media.go` (`ValidateURL`, `normalizeAllowlistEntry`) to require port `443` for `https://` (allowing arbitrary ports only on loopback for tests) and reject private, link-local, and loopback IPs outside test mode.
    - `S4` *(with mandatory adjustment)*: Keep `Authorization: Bearer <accessToken>` on the initial GET to the validated Meta media host; ensure `mediaDownloadHTTPClient` clones the `*http.Client` struct (never mutating a shared client) and its `CheckRedirect` compares hostname + effective port to **never forward** `Authorization` on any redirect to a different host/subdomain while revalidating scheme, port, and allowlist on every hop.
  - **Priority 2 (Robustness & consistency):**
    - `E1`: Do not return `202 Accepted` if `queue.Dispatch` fails in `handlers/webhook/handler.go`; when `WithTenantOnlyTx` is read-only, dispatch jobs to Redis directly outside the transaction (after it closes), check the error directly, respond `500` so Meta retries, and return the real `queued` count.
    - `E2`: Use exclusively `detectedMIME` (magic bytes) in outbound media upload (`inbox/whatsapp.go`), removing the override with `att.MimeType`.
    - `E3`: Clean up the newly written file on disk when `affected == 0` in `jobs/download_whatsapp_media.go`.
    - `E4`: Handle `(tenant_id, external_media_id)` conflicts in `jobs/process_incoming_message.go` using `ON CONFLICT (tenant_id, external_media_id) WHERE external_media_id IS NOT NULL DO NOTHING` without aborting the inbound message transaction; verify whether the row was actually inserted (e.g. `RETURNING id` / `rowsAffected > 0`) before enqueueing `DownloadWhatsAppMediaJob` so duplicate downloads or `attachment_id = 0` are never dispatched.
    - `E7`: Derive and set `conv.InteractionType` from `inb.Channel` in `handlers/conversations/store.go` (`email -> email`, `livechat -> livechat`, others -> `direct_message`).
    - `E8`: Filter `deleted_at IS NULL` and `is_active = TRUE` on the inbox in `handlers/conversations/messages.go`.
    - `E10`: Filter `direction = 'outbound'` (and `inbox_id` when available) when looking up by `external_message_id` in `jobs/process_whatsapp_status.go`.
    - `E11`: In `shouldApplyWhatsAppStatus`, return `false` if `incomingStatus == "failed"` and `currentDeliveryStatus == models.MessageDeliveryStatusFailed`.
    - `E9`: Clamp `resolveInboundEventTime` to `[now - 24h, now]` in `jobs/process_incoming_message.go`.
    - `E5` *(documentation only)*: Document in the job comment/contract that deduplication guarantees idempotency only when `external_message_id` (`wamid`) is present.
  - **Priority 3 & 4 (surgical, no migrations):**
    - Strictly sanitize `last_error` in `MessageProp` (`handlers/conversations/index.go` and `handlers/conversations/messages.go`).
    - Treat empty `phone_number_id` in `MergeWhatsAppConfig` as a non-secret field (do not silently preserve it when explicitly sent empty).
    - Ensure `gapLink` sets `page: null` to match `PaginationLink.page: number | null`.
    - Add `key={conversation.uuid}` to `<MessageComposer />` in `resources/js/pages/Conversations/Index.tsx`.
  - **Priority 5 (Missing test coverage):**
    - `INT003`: Assert in `tests/feature/webhooks_test.go` that `GET`/`POST /webhooks/...` with `SESSION_DRIVER=redis` create zero Redis session keys.
    - `INT005` & `INT008`: Create `tests/feature/whatsapp_messaging_test.go` covering E2E inbound (signed webhook -> isolated Redis queue -> worker -> 2-step media download -> `ready` attachment on DB and disk) and E2E outbound/status (2-step text/media send against `httptest.Server`, `wamid` persistence, out-of-order `sent`/`delivered`/`read`/`failed`, expired 24h window block allowing `internal_note`).
    - `INT010`: Feature test verifying isolation of events, messages, attachments, and queues between seeded tenants `KOIOSOFT` and `DEMO Tenant`.
    - Defense in depth: review JOINs in `handlers/conversations/index.go` to include `tenant_id` in `ON` clauses where applicable.
- **Out of scope (deferred to Sprint 2B):**
  - New database migrations (e.g., `CHECK (status <> 'ready' OR storage_path <> '')` on `attachments`).
  - `E6`: Periodic recovery of messages stuck in `processing` (paired with `automation` scheduler in Sprint 2B).
  - Remaining Priority 3 items (`webhook_url` omission on non-webhook channels, cosmetic revalidation/event changes).
  - Remaining Priority 4 frontend items (`nowMs` tick, `activeEditingInbox`, self-typing filter, `handleCopy` cleanup, banner/placeholder copy, `ws.PublishInboxUpdated`).
- **Assumptions and dependencies:**
  - `krm_app` retains `rolbypassrls = false`.
  - All tests run 100% offline using `httptest.Server` and `t.TempDir()`, with no `FlushDB` on Redis DB 0.
  - `run_ui: true` (automated UI verification allowed with Playwright, vitest, or jsdom).

## 2. Data model
No schema or migration changes are introduced in this cycle.

| Entity | Fields | Relationships | Migration |
|---|---|---|---|
| *(None — existing tables only)* | Existing `attachments(tenant_id, external_media_id)` unique partial index is leveraged with `ON CONFLICT ... DO NOTHING` in `jobs/process_incoming_message.go`. | Existing tenant-scoped `inboxes`, `conversations`, `messages`, `attachments`. | None (explicitly out of scope). |

## 3. Contracts
- **API/endpoints:**
  - `GET/POST /webhooks/{channel}/{tenant_uuid}/{inbox_uuid}`:
    - Discards `entry`/`change` items whose `phone_number_id` (or `waba_id` when configured on the inbox) does not match the resolved inbox.
    - Returns `202 Accepted` with the **real** `queued` count only after `queue.Dispatch` succeeds; returns `500 Internal Server Error` if dispatching any job fails so Meta retries safely.
    - Creates zero Redis session keys on `GET` and `POST`.
  - `POST /conversations`: derives `interaction_type` from `inb.Channel` (`email`, `livechat`, or `direct_message`); rejects/strips reserved `whatsapp_*`, `wa_*`, `to`, and `wa_id` keys in `channel_metadata`.
  - `POST /conversations/{uuid}/messages`: rejects/strips reserved `whatsapp_*`, `wa_*`, `to`, and `wa_id` keys in `channel_metadata`; `SendOutgoingMessageJob` never trusts client-provided metadata as recipient (`to` / `wa_id`); requires inbox `deleted_at IS NULL` and `is_active = TRUE`.
  - `MessageProp.last_error`: strictly sanitized, never exposing internal errors, stack traces, IDs, or secrets.
  - `PaginationLink.page`: explicitly `null` on `gapLink`.
- **Events/signatures:**
  - `config.MediaHostAllowlist.ValidateURL(rawURL string)`: requires port `443` (or empty implicit port) for `https://`; permits arbitrary ports only on loopback hosts when allowed in tests; rejects private, link-local, and loopback IPs outside test mode.
  - `jobs/process_incoming_message.go`: document contract that idempotency is guaranteed when `external_message_id` (`wamid`) is present.
- **Errors:**
  - Dispatch failures in webhook ingestion return `500` instead of silently returning `202`.
  - Cross-host redirects in `inbox/whatsapp.go` strip the `Authorization` header and revalidate scheme, port, and allowlist on every hop.

## 4. Solution architecture
```mermaid
flowchart LR
  Meta["Meta Webhook (HMAC)"] --> WH["handlers/webhook/handler.go"]
  WH -->|"S1: match phone_number_id / waba_id"| Norm["normalizeWhatsAppPayload"]
  Norm -->|"E1: dispatch outside swallowed AfterCommit"| Q["Redis Queue (isolated)"]
  Q --> InJob["jobs/process_incoming_message.go (E4, E5, E9)"]
  Q --> StJob["jobs/process_whatsapp_status.go (E10, E11)"]
  InJob --> DLJob["jobs/download_whatsapp_media.go (E3)"]
  DLJob --> WA["inbox/whatsapp.go (S3, S4, E2)"]
```

- **Decisions:**
  - **S4 adjustment:** Keep `Authorization: Bearer <accessToken>` on the initial GET to the validated Meta media host; clone the `*http.Client` struct in `mediaDownloadHTTPClient` (without mutating any shared client) and strip `Authorization` in `CheckRedirect` whenever hostname or effective port differs from the initial URL.
  - **E1 dispatch:** In `handlers/webhook/handler.go`, since `WithTenantOnlyTx` is read-only, dispatch jobs to Redis directly outside the transaction (after it closes), check the returned error, return `500` on failure, and report the real `queued` count.
  - **E4 conflict handling:** Use `INSERT ... ON CONFLICT (tenant_id, external_media_id) WHERE external_media_id IS NOT NULL DO NOTHING` and check whether a row was actually inserted (e.g. `RETURNING id` / `rowsAffected > 0`) before enqueueing `DownloadWhatsAppMediaJob`, avoiding duplicate downloads or `attachment_id = 0`.
  - **S2 metadata defense:** Strip or reject `whatsapp_*`, `wa_*`, `to`, and `wa_id` keys at the HTTP handler boundary before persistence, and ensure `SendOutgoingMessageJob` never uses client-provided metadata as recipient.
- **Code patterns to follow:**
  - Match existing Laravel for Go handler/job conventions in `handlers/`, `jobs/`, `inbox/`, and `config/`.
  - Keep changes minimal and scoped; no speculative abstractions or unrelated refactors.
  - Do not leak `id`, `agent_id`, `user_id`, `access_token`, `app_secret`, or `webhook_secret` in responses, logs, broadcasts, or `last_error`.

## 5. Code example
Illustrative `CheckRedirect` hardening in `inbox/whatsapp.go` (`S4`):

```go
func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	if strings.EqualFold(u.Scheme, "http") {
		return "80"
	}
	return ""
}

func (d *WhatsAppDriver) mediaDownloadHTTPClient(allowlist appconfig.MediaHostAllowlist) *http.Client {
	client := d.baseHTTPClient() // value copy: does not mutate shared *http.Client
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("whatsapp: too many redirects during media download")
		}
		if _, err := allowlist.ValidateURL(req.URL.String()); err != nil {
			return fmt.Errorf("whatsapp: media download redirect rejected: %w", err)
		}
		if len(via) > 0 {
			sameHost := strings.EqualFold(req.URL.Hostname(), via[0].URL.Hostname())
			samePort := effectivePort(req.URL) == effectivePort(via[0].URL)
			if !sameHost || !samePort {
				req.Header.Del("Authorization")
			}
		}
		return nil
	}
	return &client
}
```

## 6. Impact on existing specs
| Spec | Impact | Action |
|---|---|---|
| `.sdd/core/SPEC.md` | None (Layer 0 invariants remain unchanged). | No update required. |
| `.sdd/core/CONVENTIONS.md` | Followed (explicit error handling, tenant scoping, minimal diffs). | No update required. |
| `.sdd/core/specs/DATABASE_RLS.md` | Preserved (`krm_app` keeps `rolbypassrls = false`, no migrations). | No update required. |
| `.sdd/inputs/FOLLOW_UP.md` | Resolved items must be removed at cycle close. | Update at closure to retain only Sprint 2B deferred items. |

## 7. Acceptance criteria
- [ ] All Priority 1 items (`S1`, `S2`, `S3`, and `S4` keeping initial `Bearer` and stripping `Authorization` on cross-host redirects) are implemented with unit/integration tests.
- [ ] All Priority 2 items (`E1`, `E2`, `E3`, `E4`, `E7`, `E8`, `E9`, `E10`, `E11`, and `E5` comment/doc) are implemented with tests.
- [ ] Scoped Priority 3 & 4 items (`last_error` sanitization, empty `phone_number_id` in `MergeWhatsAppConfig`, `gapLink` `page: null`, `key={conversation.uuid}` on `<MessageComposer />`) are implemented.
- [ ] `tests/feature/webhooks_test.go` verifies zero Redis session keys created for `GET`/`POST /webhooks/...` (`INT003`).
- [ ] `tests/feature/whatsapp_messaging_test.go` covers E2E inbound, outbound/status, expired 24h window (`INT005`, `INT008`), and `KOIOSOFT` ↔ `DEMO Tenant` isolation (`INT010`).
- [ ] No new database migrations and no out-of-scope Sprint 2B edits were introduced.
- [ ] `go build ./...`, `go vet ./...`, `make test`, `npm run types:check`, `npm run check`, `npm run build`, and `npm run build:ssr` all exit `0`.
- [ ] `.sdd/inputs/FOLLOW_UP.md` is updated to contain only the deferred Sprint 2B items.

## 8. Implementation notes
Suggested execution order:
1. Security & config hardening: `config/media.go` (`S3`), `inbox/whatsapp.go` (`S4`, `E2`).
2. Webhook & handlers: `handlers/webhook/handler.go` (`S1`, `E1`), `handlers/conversations/store.go` (`E7`), `handlers/conversations/messages.go` (`S2`, `E8`, `last_error`), `handlers/conversations/index.go` (`last_error`, `tenant_id` JOINs, `gapLink`), `MergeWhatsAppConfig` (`phone_number_id`).
3. Jobs: `jobs/download_whatsapp_media.go` (`E3`), `jobs/process_incoming_message.go` (`E4`, `E9`, `E5`), `jobs/process_whatsapp_status.go` (`E10`, `E11`).
4. Frontend: `key={conversation.uuid}` on `<MessageComposer />` in `resources/js/pages/Conversations/Index.tsx`.
5. Tests & cleanup: `INT003`, `tests/feature/whatsapp_messaging_test.go` (`INT005`, `INT008`, `INT010`), full build/test verification, and updating `.sdd/inputs/FOLLOW_UP.md`.
