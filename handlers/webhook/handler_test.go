package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/routing"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/database/migrations"
	"app/database/schema"
	"app/inbox"
	"app/jobs"
	"app/models"
	"app/services"
)

func noDBUnitEnv(appKey string) map[string]string {
	return map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_KEY":              appKey,
		"APP_CIPHER":           "AES-256-CBC",
		"DATABASE_URL":         "",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SESSION_DRIVER":       "memory",
	}
}

func newWebhookUnitClient(t *testing.T, appKey string) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, laravel.Options{
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Prefix("/webhooks").JSON().Group(func(route *routing.Router) {
					route.Get("/{channel}/{tenant_uuid}/{inbox_uuid}", Verify)
					route.Post("/{channel}/{tenant_uuid}/{inbox_uuid}", Receive).
						Limits(web.Limits{Body: MaxBodyBytes, Fields: web.NoLimit})
				})
			},
		},
		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,
		Schema:     schema.Dumps,
		Jobs:       jobs.All,
		Services:   laravel.BuildServices(services.New),
	},
		laraveltest.Env(map[string]string{
			"APP_ENV":              "testing",
			"APP_DEBUG":            "true",
			"APP_KEY":              appKey,
			"BCRYPT_ROUNDS":        "4",
			"BROADCAST_CONNECTION": "discard",
			"CACHE_STORE":          "memory",
			"FEATURE_STORE":        "memory",
			"INERTIA_SSR":          "false",
			"MAIL_MAILER":          "log",
			"OTEL_SDK_DISABLED":    "true",
			"QUEUE_CONNECTION":     "sync",
			"SEARCH_ENGINE":        "database",
			"SESSION_DRIVER":       "memory",
			"SMS_SENDER":           "log",
			"WORKFLOW_STORE":       "memory",
		}),
		laraveltest.RefreshDatabase,
	)
}

type unitWebhookInbox struct {
	tenantUUID    string
	inboxUUID     string
	verifyToken   string
	appSecret     string
	webhookSecret string
}

func seedUnitWebhookInbox(
	t *testing.T,
	ctx context.Context,
	slug string,
	verifyToken string,
	appSecret string,
	withEncryptedConfig bool,
) unitWebhookInbox {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantRow, err := db.SelectOne[struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
	}](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id, uuid
	`, "Tenant "+slug, slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	var (
		inb           models.Inbox
		webhookSecret string
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantRow.ID, func(txCtx context.Context) error {
		inb = models.Inbox{
			TenantID: tenantRow.ID,
			UUID:     str.UUID7(),
			Name:     "WA " + slug,
			Channel:  models.InboxChannelWhatsApp,
		}
		if withEncryptedConfig && verifyToken != "" {
			sec, prepErr := inbox.PrepareCreateWhatsApp(txCtx, &inb, inbox.WhatsAppConfig{
				PhoneNumberID: "100200300400",
				AccessToken:   "wa-access-" + slug,
				VerifyToken:   verifyToken,
				WABAID:        "900800700600",
				APIVersion:    "v21.0",
				AppSecret:     appSecret,
			})
			if prepErr != nil {
				return prepErr
			}
			webhookSecret = sec
		} else {
			sec, prepErr := inbox.PrepareCreate(txCtx, &inb, nil)
			if prepErr != nil {
				return prepErr
			}
			webhookSecret = sec
			if withEncryptedConfig {
				encCfg, encErr := inbox.EncryptConfig(txCtx, inbox.Config{
					"phone_number_id": "100200300400",
					"access_token":    "wa-access-" + slug,
					"verify_token":    verifyToken,
					"waba_id":         "900800700600",
					"api_version":     "v21.0",
					"app_secret":      appSecret,
				})
				if encErr != nil {
					return encErr
				}
				inb.EncryptedConfig = encCfg
			} else {
				inb.EncryptedConfig = ""
			}
		}

		return model.Create(txCtx, &inb)
	}); err != nil {
		t.Fatalf("seed webhook inbox %s: %v", slug, err)
	}

	return unitWebhookInbox{
		tenantUUID:    tenantRow.UUID,
		inboxUUID:     inb.UUID,
		verifyToken:   verifyToken,
		appSecret:     appSecret,
		webhookSecret: webhookSecret,
	}
}

func signRawHub256(rawBody []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	return hubSignaturePrefix + hex.EncodeToString(mac.Sum(nil))
}

func unitWebhookPath(tenantUUID, inboxUUID string) string {
	return fmt.Sprintf("/webhooks/%s/%s/%s", models.InboxChannelWhatsApp, tenantUUID, inboxUUID)
}

type errReader struct {
	err error
}

func (r errReader) Read([]byte) (int, error) {
	return 0, r.err
}

type countingReader struct {
	remaining int64
	readBytes int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.remaining {
		n = r.remaining
	}
	for i := int64(0); i < n; i++ {
		p[i] = 'a'
	}
	r.remaining -= n
	r.readBytes += n
	return int(n), nil
}

func TestVerifyHubSignature256ConstantTimeAndRawBytes(t *testing.T) {
	secret := "meta-app-secret-xyz"
	compactJSON := []byte(`{"object":"whatsapp_business_account","entry":[]}`)
	compactSig := signRawHub256(compactJSON, secret)

	if !verifyHubSignature256(compactSig, compactJSON, secret) {
		t.Fatal("expected valid lowercase sha256 signature to pass")
	}

	upperSig := hubSignaturePrefix + strings.ToUpper(strings.TrimPrefix(compactSig, hubSignaturePrefix))
	if !verifyHubSignature256(upperSig, compactJSON, secret) {
		t.Fatal("expected valid uppercase sha256 hex digest to pass")
	}

	// Raw-byte verification: semantically identical JSON with whitespace/key-order
	// differences must fail against the compact body's signature.
	prettyJSON := []byte("{\n  \"object\": \"whatsapp_business_account\",\n  \"entry\": []\n}")
	reorderedJSON := []byte(`{"entry":[],"object":"whatsapp_business_account"}`)
	trailingNewline := append(append([]byte{}, compactJSON...), '\n')
	for name, variant := range map[string][]byte{
		"pretty":           prettyJSON,
		"reordered":        reorderedJSON,
		"trailing_newline": trailingNewline,
	} {
		if verifyHubSignature256(compactSig, variant, secret) {
			t.Fatalf("expected signature for compact bytes to fail for %s bytes", name)
		}
		if !verifyHubSignature256(signRawHub256(variant, secret), variant, secret) {
			t.Fatalf("expected signature computed over exact %s bytes to pass", name)
		}
	}

	// Empty and arbitrary binary raw payloads verify against exact bytes.
	if !verifyHubSignature256(signRawHub256(nil, secret), nil, secret) {
		t.Fatal("expected nil rawBody signed with secret to pass")
	}
	if !verifyHubSignature256(signRawHub256([]byte{}, secret), []byte{}, secret) {
		t.Fatal("expected empty slice rawBody signed with secret to pass")
	}
	if verifyHubSignature256(signRawHub256(nil, secret), compactJSON, secret) {
		t.Fatal("expected empty-body signature to fail for non-empty body")
	}
	binaryBody := []byte{0x00, 0xff, 0x10, 0x80, 0xfe, 0x01}
	if !verifyHubSignature256(signRawHub256(binaryBody, secret), binaryBody, secret) {
		t.Fatal("expected binary raw payload signature to pass")
	}

	// Single-bit flips in first, middle, and final MAC bytes must fail.
	macBytes, err := hex.DecodeString(strings.TrimPrefix(compactSig, hubSignaturePrefix))
	if err != nil {
		t.Fatalf("decode compactSig hex: %v", err)
	}
	for _, idx := range []int{0, len(macBytes) / 2, len(macBytes) - 1} {
		mutated := append([]byte{}, macBytes...)
		mutated[idx] ^= 0x01
		badHeader := hubSignaturePrefix + hex.EncodeToString(mutated)
		if verifyHubSignature256(badHeader, compactJSON, secret) {
			t.Fatalf("expected 1-bit flip at MAC byte %d to fail", idx)
		}
	}

	// Malformed, truncated, extended, wrong-prefix, and wrong-secret headers must fail.
	malformed := map[string]string{
		"empty":              "",
		"whitespace":         "   ",
		"missing_prefix":     strings.TrimPrefix(compactSig, hubSignaturePrefix),
		"sha1_prefix":        "sha1=" + strings.TrimPrefix(compactSig, hubSignaturePrefix),
		"uppercase_prefix":   "SHA256=" + strings.TrimPrefix(compactSig, hubSignaturePrefix),
		"empty_digest":       "sha256=",
		"non_hex":            "sha256=" + strings.Repeat("g", 64),
		"odd_length_hex":     "sha256=abc",
		"truncated_16_bytes": hubSignaturePrefix + hex.EncodeToString(macBytes[:16]),
		"truncated_31_bytes": hubSignaturePrefix + hex.EncodeToString(macBytes[:31]),
		"extended_33_bytes":  hubSignaturePrefix + hex.EncodeToString(append(append([]byte{}, macBytes...), 0xaa)),
		"wrong_secret":       signRawHub256(compactJSON, "wrong-secret"),
	}
	for name, header := range malformed {
		if verifyHubSignature256(header, compactJSON, secret) {
			t.Fatalf("expected malformed/invalid signature %q (%s) to fail", name, header)
		}
	}
}

func TestReadBoundedBodyEnforcesTwoMegabyteLimit(t *testing.T) {
	if MaxBodyBytes != 2<<20 {
		t.Fatalf("MaxBodyBytes = %d, want %d (2 MB)", MaxBodyBytes, 2<<20)
	}

	if got, err := readBoundedBody(nil, MaxBodyBytes); err != nil || got != nil {
		t.Fatalf("readBoundedBody(nil) = (%v, %v), want (nil, nil)", got, err)
	}
	if got, err := readBoundedBody(http.NoBody, MaxBodyBytes); err != nil || got != nil {
		t.Fatalf("readBoundedBody(http.NoBody) = (%v, %v), want (nil, nil)", got, err)
	}
	if got, err := readBoundedBody(bytes.NewReader(nil), MaxBodyBytes); err != nil || len(got) != 0 {
		t.Fatalf("readBoundedBody(empty) = (len=%d, %v), want (0, nil)", len(got), err)
	}

	exact := bytes.Repeat([]byte("a"), MaxBodyBytes)
	gotExact, err := readBoundedBody(bytes.NewReader(exact), MaxBodyBytes)
	if err != nil {
		t.Fatalf("readBoundedBody(exact 2MB) unexpected error: %v", err)
	}
	if len(gotExact) != MaxBodyBytes {
		t.Fatalf("readBoundedBody(exact 2MB) len = %d, want %d", len(gotExact), MaxBodyBytes)
	}

	tooLarge := &countingReader{remaining: MaxBodyBytes + 4096}
	gotOver, err := readBoundedBody(tooLarge, MaxBodyBytes)
	if !errors.Is(err, errBodyTooLarge) {
		t.Fatalf("readBoundedBody(>2MB) err = %v, want %v", err, errBodyTooLarge)
	}
	if gotOver != nil {
		t.Fatalf("readBoundedBody(>2MB) returned non-nil slice of len %d", len(gotOver))
	}
	if tooLarge.readBytes > MaxBodyBytes+1 {
		t.Fatalf("readBoundedBody read %d bytes, expected bounded read <= %d", tooLarge.readBytes, MaxBodyBytes+1)
	}

	exactPlusOne := bytes.Repeat([]byte("b"), MaxBodyBytes+1)
	if _, err := readBoundedBody(bytes.NewReader(exactPlusOne), MaxBodyBytes); !errors.Is(err, errBodyTooLarge) {
		t.Fatalf("readBoundedBody(2MB+1) err = %v, want %v", err, errBodyTooLarge)
	}

	boom := errors.New("read failed")
	if _, err := readBoundedBody(errReader{err: boom}, MaxBodyBytes); !errors.Is(err, boom) {
		t.Fatalf("readBoundedBody(errReader) err = %v, want %v", err, boom)
	}
}

func TestResolveWhatsAppSigningSecretPrecedenceAndFallback(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := laraveltest.New(t, laravel.Options{}, laraveltest.Env(noDBUnitEnv(appKey)))
	ctx := client.Context()

	// Both AppSecret and WebhookSecret configured: AppSecret takes precedence.
	withAppSecret := models.Inbox{Channel: models.InboxChannelWhatsApp}
	fallbackSec, err := inbox.PrepareCreateWhatsApp(ctx, &withAppSecret, inbox.WhatsAppConfig{
		PhoneNumberID: "100200300400",
		AccessToken:   "wa-token",
		VerifyToken:   "wa-verify",
		AppSecret:     "explicit-app-secret",
	})
	if err != nil {
		t.Fatalf("PrepareCreateWhatsApp(withAppSecret) err = %v", err)
	}
	got, err := resolveWhatsAppSigningSecret(ctx, withAppSecret)
	if err != nil {
		t.Fatalf("resolveWhatsAppSigningSecret(withAppSecret) err = %v", err)
	}
	if got != "explicit-app-secret" {
		t.Fatalf("signing secret = %q, want %q", got, "explicit-app-secret")
	}
	if got == fallbackSec {
		t.Fatalf("expected AppSecret to differ from generated WebhookSecret")
	}

	// Empty AppSecret falls back to decrypted WebhookSecret.
	withoutAppSecret := models.Inbox{Channel: models.InboxChannelWhatsApp}
	expectedFallback, err := inbox.PrepareCreateWhatsApp(ctx, &withoutAppSecret, inbox.WhatsAppConfig{
		PhoneNumberID: "100200300400",
		AccessToken:   "wa-token",
		VerifyToken:   "wa-verify",
		AppSecret:     "",
	})
	if err != nil {
		t.Fatalf("PrepareCreateWhatsApp(withoutAppSecret) err = %v", err)
	}
	got, err = resolveWhatsAppSigningSecret(ctx, withoutAppSecret)
	if err != nil {
		t.Fatalf("resolveWhatsAppSigningSecret(withoutAppSecret) err = %v", err)
	}
	if got != expectedFallback {
		t.Fatalf("signing secret = %q, want fallback %q", got, expectedFallback)
	}

	// Empty EncryptedConfig falls back to decrypted WebhookSecret.
	onlyWebhookSecret := withoutAppSecret
	onlyWebhookSecret.EncryptedConfig = ""
	got, err = resolveWhatsAppSigningSecret(ctx, onlyWebhookSecret)
	if err != nil {
		t.Fatalf("resolveWhatsAppSigningSecret(onlyWebhookSecret) err = %v", err)
	}
	if got != expectedFallback {
		t.Fatalf("signing secret = %q, want fallback %q", got, expectedFallback)
	}

	// Neither configured returns empty string.
	got, err = resolveWhatsAppSigningSecret(ctx, models.Inbox{})
	if err != nil {
		t.Fatalf("resolveWhatsAppSigningSecret(empty) err = %v", err)
	}
	if got != "" {
		t.Fatalf("signing secret = %q, want empty", got)
	}

	// Invalid ciphertext returns an error.
	if _, err := resolveWhatsAppSigningSecret(ctx, models.Inbox{EncryptedConfig: "corrupted-ciphertext"}); err == nil {
		t.Fatal("expected error for corrupted EncryptedConfig")
	}
}

func TestNormalizeWhatsAppPayloadSupportedMessagesAndStatuses(t *testing.T) {
	endpoint := resolvedEndpoint{
		InboxID:    42,
		TenantID:   7,
		TenantUUID: "01900000-0000-7000-8000-000000000007",
		InboxUUID:  "01900000-0000-7000-8000-000000000042",
		Channel:    models.InboxChannelWhatsApp,
	}

	payload := whatsAppWebhookPayload{
		Object: whatsAppWebhookObject,
		Entry: []whatsAppWebhookEntry{
			{
				ID: "waba-1",
				Changes: []whatsAppWebhookChange{
					{
						Field: "messages",
						Value: whatsAppWebhookValue{
							MessagingProduct: "whatsapp",
							Metadata: whatsAppWebhookMetadata{
								DisplayPhoneNumber: " 15550001111 ",
								PhoneNumberID:      " 100200300400 ",
							},
							Contacts: []whatsAppWebhookContact{
								{
									WAID: " 15551112222 ",
									Profile: struct {
										Name string `json:"name"`
									}{Name: " Alice Contact "},
								},
								{
									WAID: "15559990000",
									Profile: struct {
										Name string `json:"name"`
									}{Name: "   "},
								},
							},
							Messages: []whatsAppWebhookMessage{
								{
									From:      "15551112222",
									ID:        " wamid.text-1 ",
									Timestamp: "1700000001",
									Type:      " TEXT ",
									Text:      &whatsAppWebhookText{Body: "Hello support"},
								},
								{
									From:      "15551112222",
									ID:        "wamid.img-caption",
									Timestamp: "1700000002",
									Type:      "image",
									Image: &whatsAppWebhookMedia{
										ID:       "media-img-1",
										MimeType: "image/png",
										SHA256:   "sha-img-1",
										Caption:  " Screenshot ",
									},
								},
								{
									From:      "15559990000",
									ID:        "   ",
									Timestamp: "1700000003",
									Type:      "image",
									Image: &whatsAppWebhookMedia{
										ID: "media-img-2",
									},
								},
								{
									From:      "15551112222",
									ID:        "wamid.audio-voice",
									Timestamp: "1700000004",
									Type:      "audio",
									Audio: &whatsAppWebhookAudio{
										ID:       "media-aud-1",
										MimeType: "audio/ogg",
										SHA256:   "sha-aud-1",
										Voice:    true,
									},
								},
								{
									From:      "15551112222",
									ID:        "wamid.video-default",
									Timestamp: "1700000005",
									Type:      "video",
									Video: &whatsAppWebhookMedia{
										ID:       "media-vid-1",
										MimeType: "video/mp4",
									},
								},
								{
									From:      "15551112222",
									ID:        "wamid.doc-named",
									Timestamp: "1700000006",
									Type:      "document",
									Document: &whatsAppWebhookDocument{
										ID:       "media-doc-1",
										MimeType: "application/pdf",
										SHA256:   "sha-doc-1",
										Filename: "invoice.pdf",
									},
								},
								{
									From:      "15551112222",
									ID:        "wamid.doc-unnamed",
									Timestamp: "1700000007",
									Type:      "document",
									Document: &whatsAppWebhookDocument{
										ID: "media-doc-2",
									},
								},
								// Incomplete / blank fields must be skipped cleanly.
								{From: "   ", ID: "wamid.skip-no-from", Type: "text", Text: &whatsAppWebhookText{Body: "x"}},
								{From: "15551112222", ID: "wamid.skip-nil-text", Type: "text"},
								{From: "15551112222", ID: "wamid.skip-blank-text", Type: "text", Text: &whatsAppWebhookText{Body: "   "}},
								{From: "15551112222", ID: "wamid.skip-nil-image", Type: "image"},
								{From: "15551112222", ID: "wamid.skip-blank-image", Type: "image", Image: &whatsAppWebhookMedia{ID: " "}},
								{From: "15551112222", ID: "wamid.skip-nil-audio", Type: "audio"},
								{From: "15551112222", ID: "wamid.skip-nil-video", Type: "video"},
								{From: "15551112222", ID: "wamid.skip-nil-doc", Type: "document"},
							},
							Statuses: []whatsAppWebhookStatus{
								{ID: " wamid.st-1 ", Status: " SENT ", Timestamp: " 1700000010 ", RecipientID: " 15551112222 "},
								{ID: "wamid.st-2", Status: "delivered", Timestamp: "1700000011", RecipientID: "15551112222"},
								{ID: "wamid.st-3", Status: "read", Timestamp: "1700000012", RecipientID: "15551112222"},
								{
									ID:          "wamid.st-4",
									Status:      "failed",
									Timestamp:   "1700000013",
									RecipientID: "15551112222",
									Errors: []whatsAppWebhookError{
										{
											Code:    131026,
											Title:   "Message undeliverable",
											Message: "Recipient blocked",
											ErrorData: struct {
												Details string `json:"details"`
											}{Details: "Not on WhatsApp"},
										},
									},
								},
								// Blank status ID must be skipped.
								{ID: "   ", Status: "sent", RecipientID: "15551112222"},
							},
						},
					},
				},
			},
		},
	}

	incoming, statuses := normalizeWhatsAppPayload(endpoint, payload)
	if len(incoming) != 7 {
		t.Fatalf("len(incoming) = %d, want 7", len(incoming))
	}
	if len(statuses) != 4 {
		t.Fatalf("len(statuses) = %d, want 4", len(statuses))
	}

	// 1. Text message
	if incoming[0].TenantID != endpoint.TenantID || incoming[0].InboxID != endpoint.InboxID ||
		incoming[0].TenantUUID != endpoint.TenantUUID || incoming[0].InboxUUID != endpoint.InboxUUID {
		t.Fatalf("incoming[0] endpoint fields mismatch: %+v", incoming[0])
	}
	if incoming[0].Contact.Name != "Alice Contact" || incoming[0].Contact.Phone == nil || *incoming[0].Contact.Phone != "15551112222" {
		t.Fatalf("incoming[0] contact = %+v, want Alice Contact / 15551112222", incoming[0].Contact)
	}
	if incoming[0].ExternalMessageID == nil || *incoming[0].ExternalMessageID != "wamid.text-1" {
		t.Fatalf("incoming[0].ExternalMessageID = %v, want wamid.text-1", incoming[0].ExternalMessageID)
	}
	if incoming[0].Body != "Hello support" {
		t.Fatalf("incoming[0].Body = %q, want %q", incoming[0].Body, "Hello support")
	}
	if incoming[0].ChannelMetadata["message_type"] != "text" ||
		incoming[0].ChannelMetadata["phone_number_id"] != "100200300400" ||
		incoming[0].ChannelMetadata["display_phone_number"] != "15550001111" {
		t.Fatalf("incoming[0].ChannelMetadata = %+v", incoming[0].ChannelMetadata)
	}

	// 2. Image with caption
	if incoming[1].Body != "Screenshot" || incoming[1].ChannelMetadata["whatsapp_media_id"] != "media-img-1" ||
		incoming[1].ChannelMetadata["whatsapp_media_mime_type"] != "image/png" ||
		incoming[1].ChannelMetadata["whatsapp_media_sha256"] != "sha-img-1" {
		t.Fatalf("incoming[1] = %+v", incoming[1])
	}

	// 3. Image without caption, blank message ID, contact name falls back to phone
	if incoming[2].Contact.Name != "15559990000" || incoming[2].ExternalMessageID != nil || incoming[2].Body != "[image]" {
		t.Fatalf("incoming[2] = %+v", incoming[2])
	}

	// 4. Audio voice note
	if incoming[3].Body != "[audio]" || incoming[3].ChannelMetadata["voice"] != true ||
		incoming[3].ChannelMetadata["whatsapp_media_id"] != "media-aud-1" {
		t.Fatalf("incoming[3] = %+v", incoming[3])
	}

	// 5. Video without caption
	if incoming[4].Body != "[video]" || incoming[4].ChannelMetadata["whatsapp_media_id"] != "media-vid-1" {
		t.Fatalf("incoming[4] = %+v", incoming[4])
	}

	// 6. Named document without caption
	if incoming[5].Body != "[document: invoice.pdf]" || incoming[5].ChannelMetadata["whatsapp_media_filename"] != "invoice.pdf" {
		t.Fatalf("incoming[5] = %+v", incoming[5])
	}

	// 7. Unnamed document without caption
	if incoming[6].Body != "[document]" {
		t.Fatalf("incoming[6].Body = %q, want %q", incoming[6].Body, "[document]")
	}

	// Statuses: sent, delivered, read, failed
	wantStatuses := []string{"sent", "delivered", "read", "failed"}
	for i, want := range wantStatuses {
		if statuses[i].Status != want {
			t.Fatalf("statuses[%d].Status = %q, want %q", i, statuses[i].Status, want)
		}
		if statuses[i].ChannelMetadata["whatsapp_status"] != want {
			t.Fatalf("statuses[%d].ChannelMetadata[whatsapp_status] = %v, want %q", i, statuses[i].ChannelMetadata["whatsapp_status"], want)
		}
	}
	if statuses[0].ExternalMessageID != "wamid.st-1" || statuses[0].RecipientID != "15551112222" || statuses[0].Timestamp != "1700000010" {
		t.Fatalf("statuses[0] trimming mismatch: %+v", statuses[0])
	}
	if statuses[3].ErrorCode != 131026 || statuses[3].ErrorMessage == nil ||
		*statuses[3].ErrorMessage != "Message undeliverable: Recipient blocked: Not on WhatsApp (code 131026)" {
		t.Fatalf("statuses[3] error mismatch: code=%d msg=%v", statuses[3].ErrorCode, statuses[3].ErrorMessage)
	}

	// Verify formatWhatsAppStatusError edge cases.
	if got := formatWhatsAppStatusError(whatsAppWebhookError{}); got != nil {
		t.Fatalf("formatWhatsAppStatusError(empty) = %q, want nil", *got)
	}
	if got := formatWhatsAppStatusError(whatsAppWebhookError{Code: 131000}); got == nil || *got != "whatsapp error 131000" {
		t.Fatalf("formatWhatsAppStatusError(code only) = %v, want %q", got, "whatsapp error 131000")
	}
	if got := formatWhatsAppStatusError(whatsAppWebhookError{Code: 131026, Title: "Same", Message: "Same"}); got == nil || *got != "Same (code 131026)" {
		t.Fatalf("formatWhatsAppStatusError(dedup title/message) = %v, want %q", got, "Same (code 131026)")
	}
}

func TestNormalizeWhatsAppPayloadUnsupportedEventsNoOp(t *testing.T) {
	endpoint := resolvedEndpoint{
		InboxID:    1,
		TenantID:   1,
		TenantUUID: "01900000-0000-7000-8000-000000000001",
		InboxUUID:  "01900000-0000-7000-8000-000000000002",
		Channel:    models.InboxChannelWhatsApp,
	}

	cases := map[string]whatsAppWebhookPayload{
		"empty_payload": {},
		"unsupported_object": {
			Object: "page",
			Entry: []whatsAppWebhookEntry{{
				Changes: []whatsAppWebhookChange{{
					Field: "messages",
					Value: whatsAppWebhookValue{
						Messages: []whatsAppWebhookMessage{{
							From: "15551112222",
							ID:   "wamid.1",
							Type: "text",
							Text: &whatsAppWebhookText{Body: "ignored"},
						}},
					},
				}},
			}},
		},
		"unsupported_change_field": {
			Object: whatsAppWebhookObject,
			Entry: []whatsAppWebhookEntry{{
				Changes: []whatsAppWebhookChange{{
					Field: "message_template_status_update",
					Value: whatsAppWebhookValue{
						Messages: []whatsAppWebhookMessage{{
							From: "15551112222",
							ID:   "wamid.2",
							Type: "text",
							Text: &whatsAppWebhookText{Body: "ignored"},
						}},
					},
				}},
			}},
		},
		"unsupported_message_and_status_types": {
			Object: whatsAppWebhookObject,
			Entry: []whatsAppWebhookEntry{{
				Changes: []whatsAppWebhookChange{{
					Field: "messages",
					Value: whatsAppWebhookValue{
						Messages: []whatsAppWebhookMessage{
							{From: "15551112222", ID: "wamid.r", Type: "reaction"},
							{From: "15551112222", ID: "wamid.s", Type: "sticker"},
							{From: "15551112222", ID: "wamid.l", Type: "location"},
							{From: "15551112222", ID: "wamid.i", Type: "interactive"},
							{From: "15551112222", ID: "wamid.u", Type: "unknown"},
						},
						Statuses: []whatsAppWebhookStatus{
							{ID: "wamid.d", Status: "deleted"},
							{ID: "wamid.p", Status: "paused"},
						},
					},
				}},
			}},
		},
	}

	for name, payload := range cases {
		incoming, statuses := normalizeWhatsAppPayload(endpoint, payload)
		if len(incoming) != 0 || len(statuses) != 0 {
			t.Fatalf("%s: got %d incoming, %d statuses; want 0, 0", name, len(incoming), len(statuses))
		}
	}
}

func TestVerifyHandlerConstantTimeChallengeComparison(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newWebhookUnitClient(t, appKey)
	ctx := client.Context()

	configured := seedUnitWebhookInbox(t, ctx, "unit-verify-cfg", "verify-secret-token-123", "app-sec", true)
	emptyToken := seedUnitWebhookInbox(t, ctx, "unit-verify-empty-vt", "", "app-sec", true)
	noConfig := seedUnitWebhookInbox(t, ctx, "unit-verify-no-cfg", "", "", false)

	// Exact match succeeds and echoes hub.challenge verbatim.
	res := client.Get(unitWebhookPath(configured.tenantUUID, configured.inboxUUID)+
		"?hub.mode=subscribe&hub.verify_token=verify-secret-token-123&hub.challenge=challenge+abc_123").
		AssertOK().
		AssertHeader("Content-Type", "text/plain; charset=utf-8")
	if res.Body != "challenge abc_123" {
		t.Fatalf("Verify body = %q, want %q", res.Body, "challenge abc_123")
	}

	// Prefix, suffix, 1-char diff, case diff, empty token, and wrong mode all fail with 403.
	for _, query := range []string{
		"?hub.mode=subscribe&hub.verify_token=verify-secret-token-12&hub.challenge=c",
		"?hub.mode=subscribe&hub.verify_token=verify-secret-token-1234&hub.challenge=c",
		"?hub.mode=subscribe&hub.verify_token=verify-secret-token-124&hub.challenge=c",
		"?hub.mode=subscribe&hub.verify_token=VERIFY-SECRET-TOKEN-123&hub.challenge=c",
		"?hub.mode=subscribe&hub.verify_token=&hub.challenge=c",
		"?hub.mode=unsubscribe&hub.verify_token=verify-secret-token-123&hub.challenge=c",
	} {
		client.Get(unitWebhookPath(configured.tenantUUID, configured.inboxUUID) + query).
			AssertStatus(http.StatusForbidden)
	}

	// Empty configured verify token rejects even an empty query verify token.
	client.Get(unitWebhookPath(emptyToken.tenantUUID, emptyToken.inboxUUID) +
		"?hub.mode=subscribe&hub.verify_token=&hub.challenge=c").
		AssertStatus(http.StatusForbidden)

	// Missing encrypted config returns 403.
	client.Get(unitWebhookPath(noConfig.tenantUUID, noConfig.inboxUUID) +
		"?hub.mode=subscribe&hub.verify_token=anything&hub.challenge=c").
		AssertStatus(http.StatusForbidden)
}

func TestReceiveHandlerSignaturesBodyLimitAndNoOps(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newWebhookUnitClient(t, appKey)
	ctx := client.Context()

	withAppSecret := seedUnitWebhookInbox(t, ctx, "unit-recv-app", "vt-1", "unit-app-secret", true)
	fallbackOnly := seedUnitWebhookInbox(t, ctx, "unit-recv-fb", "vt-2", "", true)
	path := unitWebhookPath(withAppSecret.tenantUUID, withAppSecret.inboxUUID)
	fallbackPath := unitWebhookPath(fallbackOnly.tenantUUID, fallbackOnly.inboxUUID)

	queued := queuetest.New(client)

	compactPayload := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"waba-1","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","contacts":[{"profile":{"name":"Unit User"},"wa_id":"15551234567"}],"messages":[{"from":"15551234567","id":"wamid.u1","timestamp":"1700000000","type":"text","text":{"body":"Hi"}}]}}]}]}`)
	prettyPayload, err := json.MarshalIndent(json.RawMessage(compactPayload), "", "  ")
	if err != nil {
		t.Fatalf("MarshalIndent err = %v", err)
	}

	// Absent or whitespace-only signature -> 401 before JSON parsing.
	client.PostBody(path, "text/plain", []byte(`{invalid-json`)).
		AssertStatus(http.StatusUnauthorized)
	client.WithHeader("X-Hub-Signature-256", "   ").
		PostBody(path, "application/json", compactPayload).
		AssertStatus(http.StatusUnauthorized)
	queued.AssertNothingPushed()

	// Malformed / wrong-secret / whitespace-mismatched signature -> 403 before JSON parsing.
	for _, tc := range []struct {
		contentType string
		sig         string
		body        []byte
	}{
		{contentType: "application/json", sig: "bad-header", body: compactPayload},
		{contentType: "application/json", sig: "sha256=not-hex!", body: compactPayload},
		{contentType: "application/json", sig: "sha256=deadbeef", body: compactPayload},
		{contentType: "application/json", sig: signRawHub256(compactPayload, "wrong-secret"), body: compactPayload},
		{contentType: "application/json", sig: signRawHub256(compactPayload, withAppSecret.webhookSecret), body: compactPayload},
		{contentType: "application/json", sig: signRawHub256(compactPayload, withAppSecret.appSecret), body: prettyPayload},
		{contentType: "text/plain", sig: signRawHub256([]byte(`{invalid-json`), "wrong-secret"), body: []byte(`{invalid-json`)},
	} {
		client.WithHeader("X-Hub-Signature-256", tc.sig).
			PostBody(path, tc.contentType, tc.body).
			AssertStatus(http.StatusForbidden)
	}
	queued.AssertNothingPushed()

	// Exact 2 MB valid JSON payload succeeds and dispatches normalized job.
	prefix := `{"object":"whatsapp_business_account","entry":[{"id":"waba-1","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","messages":[{"from":"15551234567","id":"wamid.2mb","timestamp":"1700000000","type":"text","text":{"body":"`
	suffix := `"}}]}}]}]}`
	padLen := MaxBodyBytes - len(prefix) - len(suffix)
	if padLen <= 0 {
		t.Fatalf("invalid padLen %d", padLen)
	}
	exact2MB := []byte(prefix + strings.Repeat("a", padLen) + suffix)
	if len(exact2MB) != MaxBodyBytes {
		t.Fatalf("len(exact2MB) = %d, want %d", len(exact2MB), MaxBodyBytes)
	}
	client.WithHeader("X-Hub-Signature-256", signRawHub256(exact2MB, withAppSecret.appSecret)).
		PostBody(path, "application/json", exact2MB).
		AssertStatus(http.StatusAccepted).
		AssertJSONPath("queued", 1)
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](1)

	// 2 MB + 1 byte -> 413 Request Entity Too Large without enqueueing.
	over2MB := make([]byte, MaxBodyBytes+1)
	copy(over2MB, exact2MB)
	over2MB[len(over2MB)-1] = '\n'
	client.WithHeader("X-Hub-Signature-256", signRawHub256(over2MB, withAppSecret.appSecret)).
		PostBody(path, "application/json", over2MB).
		AssertStatus(http.StatusRequestEntityTooLarge)
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](1)

	// Empty AppSecret falls back to WebhookSecret.
	client.WithHeader("X-Hub-Signature-256", signRawHub256(compactPayload, fallbackOnly.webhookSecret)).
		PostBody(fallbackPath, "application/json", compactPayload).
		AssertStatus(http.StatusAccepted).
		AssertJSONPath("queued", 1)
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](2)

	// Signed unsupported events and empty/whitespace payloads return 200 OK with queued=0.
	noOpBodies := [][]byte{
		{},
		[]byte("   \n\t "),
		[]byte("{}"),
		[]byte(`{"object":"page","entry":[{"changes":[{"field":"messages","value":{"messages":[{"from":"15551234567","id":"wamid.p","type":"text","text":{"body":"hi"}}]}}]}]}`),
		[]byte(`{"object":"whatsapp_business_account","entry":[{"changes":[{"field":"account_update","value":{"messages":[{"from":"15551234567","id":"wamid.f","type":"text","text":{"body":"hi"}}]}}]}]}`),
		[]byte(`{"object":"whatsapp_business_account","entry":[{"changes":[{"field":"messages","value":{"messages":[{"from":"15551234567","id":"wamid.r","type":"reaction"},{"from":"15551234567","id":"wamid.s","type":"sticker"}],"statuses":[{"id":"wamid.d","status":"deleted"}]}}]}]}`),
	}
	for _, body := range noOpBodies {
		client.WithHeader("X-Hub-Signature-256", signRawHub256(body, withAppSecret.appSecret)).
			PostBody(path, "application/json", body).
			AssertOK().
			AssertJSONPath("status", "ok").
			AssertJSONPath("queued", 0)
	}
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](2)
	queued.AssertNotPushed[jobs.ProcessWhatsAppStatusJob]()
}

// mixedInboxFilterPayload mixes matching and mismatching WABA entries and
// phone-number changes for inbox-filtering tests:
//   - "900800700600" (configured WABA): one matching change (wamid.keep /
//     wamid.st-keep) and one mismatching-phone change (wamid.drop-phone /
//     wamid.st-drop-phone).
//   - "111222333444" (foreign WABA): matching-phone change (wamid.drop-waba /
//     wamid.st-drop-waba) that must still be discarded by the entry filter.
//   - "waba-1" (legacy placeholder): matching-phone change (wamid.placeholder /
//     wamid.st-placeholder) kept via the numeric-string backward-compat guard.
func mixedInboxFilterPayload() whatsAppWebhookPayload {
	change := func(phoneNumberID, msgID, statusID string) whatsAppWebhookChange {
		return whatsAppWebhookChange{
			Field: "messages",
			Value: whatsAppWebhookValue{
				MessagingProduct: "whatsapp",
				Metadata: whatsAppWebhookMetadata{
					PhoneNumberID:      phoneNumberID,
					DisplayPhoneNumber: "15550001111",
				},
				Messages: []whatsAppWebhookMessage{{
					From:      "15551112222",
					ID:        msgID,
					Timestamp: "1700000001",
					Type:      "text",
					Text:      &whatsAppWebhookText{Body: "hello"},
				}},
				Statuses: []whatsAppWebhookStatus{{
					ID:          statusID,
					Status:      "delivered",
					Timestamp:   "1700000010",
					RecipientID: "15551112222",
				}},
			},
		}
	}
	return whatsAppWebhookPayload{
		Object: whatsAppWebhookObject,
		Entry: []whatsAppWebhookEntry{
			{
				ID: "900800700600",
				Changes: []whatsAppWebhookChange{
					change("100200300400", "wamid.keep", "wamid.st-keep"),
					change("555666777888", "wamid.drop-phone", "wamid.st-drop-phone"),
				},
			},
			{
				ID:      "111222333444",
				Changes: []whatsAppWebhookChange{change("100200300400", "wamid.drop-waba", "wamid.st-drop-waba")},
			},
			{
				ID:      "waba-1",
				Changes: []whatsAppWebhookChange{change("100200300400", "wamid.placeholder", "wamid.st-placeholder")},
			},
		},
	}
}

func TestNormalizeWhatsAppPayloadInboxFiltering(t *testing.T) {
	base := resolvedEndpoint{
		InboxID:    42,
		TenantID:   7,
		TenantUUID: "01900000-0000-7000-8000-000000000007",
		InboxUUID:  "01900000-0000-7000-8000-000000000042",
		Channel:    models.InboxChannelWhatsApp,
	}

	cases := []struct {
		name          string
		wabaID        string
		phoneNumberID string
		wantIncoming  []string
		wantStatuses  []string
	}{
		{
			// Padded configured values also prove trimming on both filters.
			name:          "both_configured_discards_foreign_waba_and_phone",
			wabaID:        " 900800700600 ",
			phoneNumberID: " 100200300400 ",
			wantIncoming:  []string{"wamid.keep", "wamid.placeholder"},
			wantStatuses:  []string{"wamid.st-keep", "wamid.st-placeholder"},
		},
		{
			name:          "waba_unconfigured_keeps_all_entries_phone_filter_still_applies",
			phoneNumberID: "100200300400",
			wantIncoming:  []string{"wamid.keep", "wamid.drop-waba", "wamid.placeholder"},
			wantStatuses:  []string{"wamid.st-keep", "wamid.st-drop-waba", "wamid.st-placeholder"},
		},
		{
			name:         "phone_unconfigured_keeps_all_changes_waba_filter_still_applies",
			wabaID:       "900800700600",
			wantIncoming: []string{"wamid.keep", "wamid.drop-phone", "wamid.placeholder"},
			wantStatuses: []string{"wamid.st-keep", "wamid.st-drop-phone", "wamid.st-placeholder"},
		},
		{
			name:         "nothing_configured_keeps_everything",
			wantIncoming: []string{"wamid.keep", "wamid.drop-phone", "wamid.drop-waba", "wamid.placeholder"},
			wantStatuses: []string{"wamid.st-keep", "wamid.st-drop-phone", "wamid.st-drop-waba", "wamid.st-placeholder"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			endpoint := base
			endpoint.WABAID = tc.wabaID
			endpoint.PhoneNumberID = tc.phoneNumberID

			incoming, statuses := normalizeWhatsAppPayload(endpoint, mixedInboxFilterPayload())

			if len(incoming) != len(tc.wantIncoming) {
				t.Fatalf("len(incoming) = %d, want %d", len(incoming), len(tc.wantIncoming))
			}
			for i, want := range tc.wantIncoming {
				job := incoming[i]
				if job.ExternalMessageID == nil || *job.ExternalMessageID != want {
					t.Fatalf("incoming[%d].ExternalMessageID = %v, want %q", i, job.ExternalMessageID, want)
				}
				if job.TenantID != endpoint.TenantID || job.InboxID != endpoint.InboxID ||
					job.TenantUUID != endpoint.TenantUUID || job.InboxUUID != endpoint.InboxUUID {
					t.Fatalf("incoming[%d] endpoint fields mismatch: %+v", i, job)
				}
				if tc.phoneNumberID != "" {
					if got := job.ChannelMetadata["phone_number_id"]; got != strings.TrimSpace(tc.phoneNumberID) {
						t.Fatalf("incoming[%d].ChannelMetadata[phone_number_id] = %v, want %q", i, got, strings.TrimSpace(tc.phoneNumberID))
					}
				}
			}

			if len(statuses) != len(tc.wantStatuses) {
				t.Fatalf("len(statuses) = %d, want %d", len(statuses), len(tc.wantStatuses))
			}
			for i, want := range tc.wantStatuses {
				if statuses[i].ExternalMessageID != want {
					t.Fatalf("statuses[%d].ExternalMessageID = %q, want %q", i, statuses[i].ExternalMessageID, want)
				}
				if statuses[i].InboxID != endpoint.InboxID || statuses[i].TenantID != endpoint.TenantID {
					t.Fatalf("statuses[%d] endpoint fields mismatch: %+v", i, statuses[i])
				}
			}
		})
	}
}

func TestEntryMatchesInboxConditionalOnConfiguration(t *testing.T) {
	cases := []struct {
		name       string
		configured string
		entryID    string
		want       bool
	}{
		{"unconfigured_accepts_foreign_numeric_id", "", "111222333444", true},
		{"unconfigured_accepts_placeholder", "", "waba-1", true},
		{"matching_numeric_id", "900800700600", "900800700600", true},
		{"mismatching_numeric_id", "900800700600", "111222333444", false},
		{"configured_whitespace_trimmed", " 900800700600 ", "900800700600", true},
		{"entry_whitespace_trimmed", "900800700600", " 900800700600 ", true},
		{"legacy_placeholder_id_bypasses_check", "900800700600", "waba-1", true},
		{"empty_entry_id_bypasses_check", "900800700600", "", true},
		{"short_numeric_id_bypasses_check", "900800700600", "123456789", true},
		{"ten_digit_numeric_id_is_checked", "900800700600", "1234567890", false},
		{"non_numeric_id_bypasses_check", "900800700600", "900800700600x", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			endpoint := resolvedEndpoint{WABAID: tc.configured}
			entry := whatsAppWebhookEntry{ID: tc.entryID}
			if got := entryMatchesInbox(entry, endpoint); got != tc.want {
				t.Fatalf("entryMatchesInbox(entryID=%q, configured=%q) = %v, want %v", tc.entryID, tc.configured, got, tc.want)
			}
		})
	}
}

func TestChangeMatchesInboxConditionalOnConfiguration(t *testing.T) {
	cases := []struct {
		name       string
		configured string
		payloadID  string
		want       bool
	}{
		{"unconfigured_accepts_any_phone", "", "555666777888", true},
		{"empty_payload_phone_accepted", "100200300400", "", true},
		{"both_empty_accepted", "", "", true},
		{"matching_phone", "100200300400", "100200300400", true},
		{"mismatching_phone", "100200300400", "555666777888", false},
		{"configured_whitespace_trimmed", " 100200300400 ", "100200300400", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			endpoint := resolvedEndpoint{PhoneNumberID: tc.configured}
			if got := changeMatchesInbox(tc.payloadID, endpoint); got != tc.want {
				t.Fatalf("changeMatchesInbox(payloadID=%q, configured=%q) = %v, want %v", tc.payloadID, tc.configured, got, tc.want)
			}
		})
	}
}

func TestReceiveHandlerDiscardsForeignAccountEvents(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newWebhookUnitClient(t, appKey)
	ctx := client.Context()

	// seedUnitWebhookInbox configures PhoneNumberID 100200300400 / WABAID 900800700600.
	configured := seedUnitWebhookInbox(t, ctx, "unit-recv-filter", "vt-filter", "unit-filter-secret", true)
	path := unitWebhookPath(configured.tenantUUID, configured.inboxUUID)
	queued := queuetest.New(client)

	// Valid signature, but every item belongs to another WABA and phone number:
	// signature validity alone must not queue another inbox's events.
	foreignBody := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"111222333444","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"555666777888","display_phone_number":"15559999999"},"messages":[{"from":"15551234567","id":"wamid.foreign","timestamp":"1700000000","type":"text","text":{"body":"other inbox"}}],"statuses":[{"id":"wamid.foreign-st","status":"delivered","timestamp":"1700000001","recipient_id":"15551234567"}]}}]}]}`)
	client.WithHeader("X-Hub-Signature-256", signRawHub256(foreignBody, configured.appSecret)).
		PostBody(path, "application/json", foreignBody).
		AssertOK().
		AssertJSONPath("status", "ok").
		AssertJSONPath("queued", 0)
	queued.AssertNothingPushed()

	// Mixed payload: the matching entry/change and the legacy placeholder entry
	// survive; the foreign WABA entry and foreign phone-number change are
	// discarded before any job is created.
	mixedBody := []byte(`{"object":"whatsapp_business_account","entry":[` +
		`{"id":"900800700600","changes":[` +
		`{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400","display_phone_number":"15550001111"},"messages":[{"from":"15551234567","id":"wamid.mine","timestamp":"1700000000","type":"text","text":{"body":"mine"}}],"statuses":[{"id":"wamid.mine-st","status":"delivered","timestamp":"1700000001","recipient_id":"15551234567"}]}},` +
		`{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"555666777888"},"messages":[{"from":"15551234567","id":"wamid.other-phone","timestamp":"1700000000","type":"text","text":{"body":"other phone"}}]}}]},` +
		`{"id":"111222333444","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"messages":[{"from":"15551234567","id":"wamid.other-waba","timestamp":"1700000000","type":"text","text":{"body":"other waba"}}]}}]},` +
		`{"id":"waba-1","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"100200300400"},"messages":[{"from":"15551234567","id":"wamid.legacy","timestamp":"1700000000","type":"text","text":{"body":"legacy placeholder"}}]}}]}]}`)
	client.WithHeader("X-Hub-Signature-256", signRawHub256(mixedBody, configured.appSecret)).
		PostBody(path, "application/json", mixedBody).
		AssertStatus(http.StatusAccepted).
		AssertJSONPath("queued", 3)
	queued.AssertPushedTimes[jobs.ProcessIncomingMessageJob](2)
	queued.AssertPushedTimes[jobs.ProcessWhatsAppStatusJob](1)
}
