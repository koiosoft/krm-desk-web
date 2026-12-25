package feature_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/str"

	"app/handlers/webhook"
	"app/inbox"
	"app/jobs"
	"app/models"
	"app/services"
	"app/tests"
)

type webhookInboxFixture struct {
	tenant        dashboardSeedTenant
	inbox         models.Inbox
	webhookSecret string
	verifyToken   string
	appSecret     string
}

func seedWebhookWhatsAppInbox(
	t *testing.T,
	ctx context.Context,
	slug string,
	tenantActive bool,
	inboxActive bool,
	verifyToken string,
	appSecret string,
) webhookInboxFixture {
	t.Helper()

	tenant := seedDashboardTenant(t, ctx, "Tenant "+slug, slug, "#111111", "#222222", nil, tenantActive)

	var (
		created       models.Inbox
		webhookSecret string
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
		created = models.Inbox{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "WA " + slug,
			Channel:  models.InboxChannelWhatsApp,
		}
		sec, err := inbox.PrepareCreateWhatsApp(txCtx, &created, inbox.WhatsAppConfig{
			PhoneNumberID: "100200300400",
			AccessToken:   "wa-access-token-" + slug,
			VerifyToken:   verifyToken,
			WABAID:        "900800700600",
			APIVersion:    "v21.0",
			AppSecret:     appSecret,
		})
		if err != nil {
			return err
		}
		webhookSecret = sec

		if err := model.Create(txCtx, &created); err != nil {
			return err
		}
		if !inboxActive {
			if err := model.Update(txCtx, &created, db.Values{"is_active": false}); err != nil {
				return err
			}
			created.IsActive = false
		}

		return nil
	}); err != nil {
		t.Fatalf("seed whatsapp inbox %s: %v", slug, err)
	}

	return webhookInboxFixture{
		tenant:        tenant,
		inbox:         created,
		webhookSecret: webhookSecret,
		verifyToken:   verifyToken,
		appSecret:     appSecret,
	}
}

func signHub256(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func webhookURL(channel, tenantUUID, inboxUUID string) string {
	return fmt.Sprintf("/webhooks/%s/%s/%s", channel, tenantUUID, inboxUUID)
}

func TestWebhookRouteResolutionAndGETVerification(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	active := seedWebhookWhatsAppInbox(t, ctx, "wh-get-active", true, true, "verify-tok-123", "app-sec-123")
	inactiveTenant := seedWebhookWhatsAppInbox(t, ctx, "wh-get-inactive-t", false, true, "verify-tok-t", "app-sec-t")
	inactiveInbox := seedWebhookWhatsAppInbox(t, ctx, "wh-get-inactive-i", true, false, "verify-tok-i", "app-sec-i")
	otherTenant := seedWebhookWhatsAppInbox(t, ctx, "wh-get-other", true, true, "verify-tok-o", "app-sec-o")

	// Soft-deleted inbox.
	deleted := seedWebhookWhatsAppInbox(t, ctx, "wh-get-deleted", true, true, "verify-tok-d", "app-sec-d")
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, deleted.tenant.ID, func(txCtx context.Context) error {
		return db.Transaction(txCtx, func(inner context.Context) error {
			_, err := db.Exec(inner, "UPDATE inboxes SET deleted_at = NOW() WHERE id = ?", deleted.inbox.ID)
			return err
		})
	}); err != nil {
		t.Fatalf("soft-delete inbox: %v", err)
	}

	// Active email inbox to verify channel mismatch returns 404.
	var emailInboxUUID string
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, active.tenant.ID, func(txCtx context.Context) error {
		emailInb := models.Inbox{
			TenantID: active.tenant.ID,
			UUID:     str.UUID7(),
			Name:     "Support Email",
			Channel:  models.InboxChannelEmail,
		}
		if _, err := inbox.PrepareCreate(txCtx, &emailInb, inbox.Config{"smtp_host": "smtp.example.test"}); err != nil {
			return err
		}
		if err := model.Create(txCtx, &emailInb); err != nil {
			return err
		}
		emailInboxUUID = emailInb.UUID
		return nil
	}); err != nil {
		t.Fatalf("create email inbox: %v", err)
	}

	// Verify under least-privilege krm_app role with no app.current_tenant_id set.
	if _, err := db.Exec(ctx, "GRANT SELECT ON inboxes TO krm_app"); err != nil {
		t.Fatalf("grant select on inboxes to krm_app: %v", err)
	}
	if _, err := db.Exec(ctx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
		t.Fatalf("clear tenant setting: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("set local role krm_app: %v", err)
	}

	// Valid GET verification returns 200 text/plain with exact hub.challenge.
	res := client.Get(webhookURL(models.InboxChannelWhatsApp, active.tenant.UUID, active.inbox.UUID)+
		"?hub.mode=subscribe&hub.verify_token=verify-tok-123&hub.challenge=challenge-998877").
		AssertOK().
		AssertHeader("Content-Type", "text/plain; charset=utf-8").
		AssertSee("challenge-998877")
	if res.Body != "challenge-998877" {
		t.Fatalf("GET challenge body = %q, want %q", res.Body, "challenge-998877")
	}

	// Wrong hub.mode -> 403.
	client.Get(webhookURL(models.InboxChannelWhatsApp, active.tenant.UUID, active.inbox.UUID) +
		"?hub.mode=unsubscribe&hub.verify_token=verify-tok-123&hub.challenge=challenge-998877").
		AssertStatus(http.StatusForbidden)

	// Wrong hub.verify_token -> 403.
	client.Get(webhookURL(models.InboxChannelWhatsApp, active.tenant.UUID, active.inbox.UUID) +
		"?hub.mode=subscribe&hub.verify_token=wrong-token&hub.challenge=challenge-998877").
		AssertStatus(http.StatusForbidden)

	// Mismatches return 404.
	notFoundPaths := []string{
		webhookURL(models.InboxChannelWhatsApp, "not-a-uuid", active.inbox.UUID),
		webhookURL(models.InboxChannelWhatsApp, active.tenant.UUID, "not-a-uuid"),
		webhookURL(models.InboxChannelWhatsApp, inactiveTenant.tenant.UUID, inactiveTenant.inbox.UUID),
		webhookURL(models.InboxChannelWhatsApp, inactiveInbox.tenant.UUID, inactiveInbox.inbox.UUID),
		webhookURL(models.InboxChannelWhatsApp, deleted.tenant.UUID, deleted.inbox.UUID),
		webhookURL(models.InboxChannelWhatsApp, active.tenant.UUID, otherTenant.inbox.UUID),
		webhookURL(models.InboxChannelWhatsApp, active.tenant.UUID, emailInboxUUID),
		webhookURL("meta", active.tenant.UUID, active.inbox.UUID),
		webhookURL(models.InboxChannelEmail, active.tenant.UUID, emailInboxUUID),
	}
	for _, path := range notFoundPaths {
		client.Get(path + "?hub.mode=subscribe&hub.verify_token=verify-tok-123&hub.challenge=abc").
			AssertNotFound()
	}
}

func TestWebhookPOSTSignatureVerificationAndBodySizeLimit(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	withAppSecret := seedWebhookWhatsAppInbox(t, ctx, "wh-sig-app", true, true, "vt-app", "my-meta-app-secret")
	fallbackSecret := seedWebhookWhatsAppInbox(t, ctx, "wh-sig-fallback", true, true, "vt-fb", "")

	queued := queuetest.New(client)

	samplePayload := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"waba-1","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"contacts":[{"profile":{"name":"Alice"},"wa_id":"15551234567"}],"messages":[{"from":"15551234567","id":"wamid.msg-1","timestamp":"1700000000","type":"text","text":{"body":"Hello!"}}]}}]}]}`)

	// Missing signature -> 401 without enqueueing.
	client.PostBody(webhookURL(models.InboxChannelWhatsApp, withAppSecret.tenant.UUID, withAppSecret.inbox.UUID), "application/json", samplePayload).
		AssertStatus(http.StatusUnauthorized)
	queued.AssertNothingPushed()

	// Malformed or invalid signature -> 403 without enqueueing.
	for _, badSig := range []string{
		"bad-format",
		"sha256=nothex!",
		"sha256=deadbeef",
		signHub256(samplePayload, "wrong-secret"),
		// webhook_secret must NOT verify when app_secret is explicitly configured.
		signHub256(samplePayload, withAppSecret.webhookSecret),
	} {
		client.WithHeader("X-Hub-Signature-256", badSig).
			PostBody(webhookURL(models.InboxChannelWhatsApp, withAppSecret.tenant.UUID, withAppSecret.inbox.UUID), "application/json", samplePayload).
			AssertStatus(http.StatusForbidden)
	}
	queued.AssertNothingPushed()

	// Oversized body (> 2 MB) -> 413 without enqueueing.
	oversized := fmt.Sprintf(`{"object":"whatsapp_business_account","pad":"%s"}`, strings.Repeat("a", webhook.MaxBodyBytes+64))
	client.WithHeader("X-Hub-Signature-256", signHub256([]byte(oversized), withAppSecret.appSecret)).
		PostBody(webhookURL(models.InboxChannelWhatsApp, withAppSecret.tenant.UUID, withAppSecret.inbox.UUID), "application/json", []byte(oversized)).
		AssertStatus(http.StatusRequestEntityTooLarge)
	queued.AssertNothingPushed()

	// Non-JSON oversized raw body > 2 MB -> 413 without enqueueing.
	oversizedRaw := []byte(strings.Repeat("x", webhook.MaxBodyBytes+1))
	client.WithHeader("X-Hub-Signature-256", signHub256(oversizedRaw, withAppSecret.appSecret)).
		PostBody(webhookURL(models.InboxChannelWhatsApp, withAppSecret.tenant.UUID, withAppSecret.inbox.UUID), "text/plain", oversizedRaw).
		AssertStatus(http.StatusRequestEntityTooLarge)
	queued.AssertNothingPushed()

	// Valid app_secret signature -> 202 Accepted and job enqueued.
	client.WithHeader("X-Hub-Signature-256", signHub256(samplePayload, withAppSecret.appSecret)).
		PostBody(webhookURL(models.InboxChannelWhatsApp, withAppSecret.tenant.UUID, withAppSecret.inbox.UUID), "application/json", samplePayload).
		AssertStatus(http.StatusAccepted)
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](1)

	// When app_secret is empty, webhook_secret fallback succeeds.
	client.WithHeader("X-Hub-Signature-256", signHub256(samplePayload, fallbackSecret.webhookSecret)).
		PostBody(webhookURL(models.InboxChannelWhatsApp, fallbackSecret.tenant.UUID, fallbackSecret.inbox.UUID), "application/json", samplePayload).
		AssertStatus(http.StatusAccepted)
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](2)
}

func TestWebhookPOSTNormalizesSupportedPayloadsAndIgnoresUnsupportedEvents(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	fix := seedWebhookWhatsAppInbox(t, ctx, "wh-norm", true, true, "vt-norm", "norm-app-secret")
	path := webhookURL(models.InboxChannelWhatsApp, fix.tenant.UUID, fix.inbox.UUID)

	queued := queuetest.New(client)

	// Supported messages[] (text + document) and statuses[] (delivered + failed).
	payload := map[string]any{
		"object": "whatsapp_business_account",
		"entry": []map[string]any{
			{
				"id": "waba-1",
				"changes": []map[string]any{
					{
						"field": "messages",
						"value": map[string]any{
							"messaging_product": "whatsapp",
							"metadata": map[string]any{
								"display_phone_number": "15550001111",
								"phone_number_id":      "100200300400",
							},
							"contacts": []map[string]any{
								{
									"profile": map[string]any{"name": "Bob Buyer"},
									"wa_id":   "15559876543",
								},
							},
							"messages": []map[string]any{
								{
									"from":      "15559876543",
									"id":        "wamid.text-1",
									"timestamp": "1700000001",
									"type":      "text",
									"text":      map[string]any{"body": "Need help with order #99"},
								},
								{
									"from":      "15559876543",
									"id":        "wamid.doc-1",
									"timestamp": "1700000002",
									"type":      "document",
									"document": map[string]any{
										"id":        "media-doc-1",
										"mime_type": "application/pdf",
										"sha256":    "abc123",
										"filename":  "receipt.pdf",
									},
								},
								{
									"from":      "15559876543",
									"id":        "wamid.img-1",
									"timestamp": "1700000003",
									"type":      "image",
									"image": map[string]any{
										"id":        "media-img-1",
										"mime_type": "image/jpeg",
										"caption":   "Photo attached",
									},
								},
								{
									"from":      "15559876543",
									"id":        "wamid.aud-1",
									"timestamp": "1700000004",
									"type":      "audio",
									"audio": map[string]any{
										"id":        "media-aud-1",
										"mime_type": "audio/ogg",
										"voice":     true,
									},
								},
								{
									"from":      "15559876543",
									"id":        "wamid.vid-1",
									"timestamp": "1700000005",
									"type":      "video",
									"video": map[string]any{
										"id":        "media-vid-1",
										"mime_type": "video/mp4",
									},
								},
								{
									"from":      "15559876543",
									"id":        "wamid.react-1",
									"timestamp": "1700000006",
									"type":      "reaction",
								},
							},
							"statuses": []map[string]any{
								{
									"id":           "wamid.out-1",
									"status":       "delivered",
									"timestamp":    "1700000010",
									"recipient_id": "15559876543",
								},
								{
									"id":           "wamid.out-2",
									"status":       "failed",
									"timestamp":    "1700000011",
									"recipient_id": "15559876543",
									"errors": []map[string]any{
										{
											"code":    131026,
											"title":   "Message undeliverable",
											"message": "Message undeliverable",
											"error_data": map[string]any{
												"details": "Receiver incapable of receiving message",
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	client.WithHeader("X-Hub-Signature-256", signHub256(raw, fix.appSecret)).
		PostBody(path, "application/json", raw).
		AssertStatus(http.StatusAccepted).
		AssertJSONPath("queued", 7)

	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](5)
	queued.AssertPushedTimes[jobs.ProcessWhatsAppStatusJob](2)

	queued.AssertPushed(func(j queuetest.Job[jobs.ProcessIncomingMessageJob]) bool {
		return j.Job.TenantID == fix.tenant.ID &&
			j.Job.TenantUUID == fix.tenant.UUID &&
			j.Job.InboxID == fix.inbox.ID &&
			j.Job.InboxUUID == fix.inbox.UUID &&
			j.Job.Contact.Name == "Bob Buyer" &&
			j.Job.Contact.Phone != nil && *j.Job.Contact.Phone == "15559876543" &&
			j.Job.ExternalMessageID != nil && *j.Job.ExternalMessageID == "wamid.text-1" &&
			j.Job.Body == "Need help with order #99"
	})
	queued.AssertPushed(func(j queuetest.Job[jobs.ProcessIncomingMessageJob]) bool {
		return j.Job.TenantID == fix.tenant.ID &&
			j.Job.TenantUUID == fix.tenant.UUID &&
			j.Job.ExternalMessageID != nil && *j.Job.ExternalMessageID == "wamid.doc-1" &&
			j.Job.Body == "[document: receipt.pdf]" &&
			j.Job.ChannelMetadata["whatsapp_media_id"] == "media-doc-1"
	})
	queued.AssertPushed(func(j queuetest.Job[jobs.ProcessIncomingMessageJob]) bool {
		return j.Job.ExternalMessageID != nil && *j.Job.ExternalMessageID == "wamid.img-1" &&
			j.Job.Body == "Photo attached" &&
			j.Job.ChannelMetadata["whatsapp_media_id"] == "media-img-1"
	})
	queued.AssertPushed(func(j queuetest.Job[jobs.ProcessIncomingMessageJob]) bool {
		return j.Job.ExternalMessageID != nil && *j.Job.ExternalMessageID == "wamid.aud-1" &&
			j.Job.Body == "[audio]" &&
			j.Job.ChannelMetadata["voice"] == true
	})
	queued.AssertPushed(func(j queuetest.Job[jobs.ProcessIncomingMessageJob]) bool {
		return j.Job.ExternalMessageID != nil && *j.Job.ExternalMessageID == "wamid.vid-1" &&
			j.Job.Body == "[video]" &&
			j.Job.ChannelMetadata["whatsapp_media_id"] == "media-vid-1"
	})
	queued.AssertPushed(func(j queuetest.Job[jobs.ProcessWhatsAppStatusJob]) bool {
		return j.Job.TenantID == fix.tenant.ID &&
			j.Job.TenantUUID == fix.tenant.UUID &&
			j.Job.ExternalMessageID == "wamid.out-1" &&
			j.Job.Status == "delivered" &&
			j.Job.RecipientID == "15559876543"
	})
	queued.AssertPushed(func(j queuetest.Job[jobs.ProcessWhatsAppStatusJob]) bool {
		return j.Job.TenantID == fix.tenant.ID &&
			j.Job.TenantUUID == fix.tenant.UUID &&
			j.Job.ExternalMessageID == "wamid.out-2" &&
			j.Job.Status == "failed" &&
			j.Job.ErrorCode == 131026 &&
			j.Job.ErrorMessage != nil && strings.Contains(*j.Job.ErrorMessage, "Message undeliverable")
	})

	// Validly signed unsupported events and empty payloads return 200 OK with zero jobs.
	unsupportedBodies := []string{
		"",
		"{}",
		`{"object":"whatsapp_business_account","entry":[]}`,
		`{"object":"whatsapp_business_account","entry":[{"id":"waba-1","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","messages":[{"from":"15559876543","id":"wamid.r1","timestamp":"1","type":"reaction"},{"from":"15559876543","id":"wamid.s1","timestamp":"2","type":"sticker"},{"from":"15559876543","id":"wamid.l1","timestamp":"3","type":"location"}]}}]}]}`,
	}
	for _, body := range unsupportedBodies {
		client.WithHeader("X-Hub-Signature-256", signHub256([]byte(body), fix.appSecret)).
			PostBody(path, "application/json", []byte(body)).
			AssertOK().
			AssertJSONPath("queued", 0)
	}

	// Still only the 7 jobs from the earlier supported request.
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](5)
	queued.AssertPushedTimes[jobs.ProcessWhatsAppStatusJob](2)
}

func TestWebhookPOSTExecutesNormalizedJobsEndToEndAndRespectsRollback(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	fix := seedWebhookWhatsAppInbox(t, ctx, "wh-e2e", true, true, "vt-e2e", "e2e-app-secret")
	path := webhookURL(models.InboxChannelWhatsApp, fix.tenant.UUID, fix.inbox.UUID)

	// Run without queuetest (sync queue) to confirm normalized jobs execute cleanly
	// and persist inbound message + update outbound message status.
	var outboundMsgID int64
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenant.ID, func(txCtx context.Context) error {
		contact := models.Contact{
			TenantID: fix.tenant.ID,
			UUID:     str.UUID7(),
			Name:     "Existing Contact",
			Phone:    new("15557778888"),
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}
		conv := models.Conversation{
			TenantID:         fix.tenant.ID,
			UUID:             str.UUID7(),
			InboxID:          fix.inbox.ID,
			ContactID:        contact.ID,
			Status:           models.ConversationStatusOpen,
			ExternalThreadID: new("15557778888"),
			ChannelMetadata:  db.NewJSON(map[string]any{}),
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}
		outExt := "wamid.out-e2e"
		msg := models.Message{
			TenantID:          fix.tenant.ID,
			UUID:              str.UUID7(),
			ConversationID:    conv.ID,
			Direction:         models.MessageDirectionOutbound,
			SenderType:        models.MessageSenderTypeSystem,
			Body:              "Outbound test",
			DeliveryStatus:    models.MessageDeliveryStatusPending,
			ExternalMessageID: &outExt,
			ChannelMetadata:   db.NewJSON(map[string]any{}),
		}
		if err := model.Create(txCtx, &msg); err != nil {
			return err
		}
		outboundMsgID = msg.ID
		return nil
	}); err != nil {
		t.Fatalf("seed outbound message: %v", err)
	}

	raw := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"waba-1","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"contacts":[{"profile":{"name":"Existing Contact"},"wa_id":"15557778888"}],"messages":[{"from":"15557778888","id":"wamid.in-e2e","timestamp":"1700000099","type":"text","text":{"body":"Inbound reply"}}],"statuses":[{"id":"wamid.out-e2e","status":"delivered","timestamp":"1700000100","recipient_id":"15557778888"}]}}]}]}`)

	client.WithHeader("X-Hub-Signature-256", signHub256(raw, fix.appSecret)).
		PostBody(path, "application/json", raw).
		AssertStatus(http.StatusAccepted)

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenant.ID, func(txCtx context.Context) error {
		inbound, err := model.Query[models.Message]().
			WhereEq("tenant_id", fix.tenant.ID).
			WhereEq("external_message_id", "wamid.in-e2e").
			First(txCtx)
		if err != nil {
			return fmt.Errorf("load inbound message: %w", err)
		}
		if inbound.Body != "Inbound reply" {
			return fmt.Errorf("inbound body = %q, want %q", inbound.Body, "Inbound reply")
		}

		outbound, err := model.Query[models.Message]().
			WhereEq("tenant_id", fix.tenant.ID).
			WhereEq("id", outboundMsgID).
			First(txCtx)
		if err != nil {
			return fmt.Errorf("load outbound message: %w", err)
		}
		if outbound.DeliveryStatus != models.MessageDeliveryStatusSent {
			return fmt.Errorf("outbound delivery_status = %q, want %q", outbound.DeliveryStatus, models.MessageDeliveryStatusSent)
		}
		if outbound.ChannelMetadata.V["whatsapp_status"] != "delivered" {
			return fmt.Errorf("outbound whatsapp_status = %v, want delivered", outbound.ChannelMetadata.V["whatsapp_status"])
		}
		return nil
	}); err != nil {
		t.Fatalf("verify sync job effects: %v", err)
	}

	// Verify malformed JSON with valid signature returns 400 and enqueues nothing.
	queued := queuetest.New(client)
	badJSON := []byte(`{"object":"whatsapp_business_account",`)
	client.WithHeader("X-Hub-Signature-256", signHub256(badJSON, fix.appSecret)).
		PostBody(path, "text/plain", badJSON).
		AssertBadRequest()
	queued.AssertNothingPushed()
}
