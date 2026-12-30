package conversations

// UNIT014: last_error sanitization on both response surfaces.
//
// Raw messages.last_error can carry upstream error bodies, stack traces,
// internal numeric identifiers (agent_id, user_id, message_id, tenant_id) and
// credentials (access_token, app_secret, webhook_secret). Clients must only
// ever receive null (no error) or the fixed client-safe delivery message.
//
// These are internal-package tests so they can exercise the unexported
// sanitizeLastError helper, buildCreatedMessageProp (messages.go surface) and
// loadSelectedConversation (index.go conversation-detail surface) directly.
// They intentionally avoid app/tests / app/bootstrap, which import this
// package and would create a test import cycle.

import (
	"context"
	"encoding/json"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/str"

	"app/database/migrations"
	"app/database/schema"
	"app/inbox"
	"app/jobs"
	"app/models"
	"app/services"
)

func lastErrorStringPtr(s string) *string { return &s }

// lastErrorSanitizeCase pairs a raw stored last_error value with the distinctive
// fragments that must never reach a serialized response prop.
type lastErrorSanitizeCase struct {
	name    string
	raw     *string
	secrets []string
}

func lastErrorSanitizeCases() []lastErrorSanitizeCase {
	return []lastErrorSanitizeCase{
		{
			name: "nil_error",
			raw:  nil,
		},
		{
			name: "empty_error",
			raw:  lastErrorStringPtr(""),
		},
		{
			name: "whitespace_only_error",
			raw:  lastErrorStringPtr(" \t\r\n  "),
		},
		{
			name: "stack_trace",
			raw: lastErrorStringPtr("goroutine 4217 [running]:\n" +
				"app/jobs.(*SendOutgoingMessageJob).Handle(0xc000412000, 0x146c8e0)\n" +
				"\t/app/jobs/send_outgoing_message.go:87 +0x1f4\n" +
				"panic: runtime error: invalid memory address or nil pointer dereference\n" +
				"[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x9b3d21]"),
			secrets: []string{
				"goroutine 4217",
				"SendOutgoingMessageJob",
				"send_outgoing_message.go:87",
				"0xc000412000",
				"SIGSEGV",
				"nil pointer dereference",
			},
		},
		{
			name: "internal_identifiers",
			raw: lastErrorStringPtr(`pq: duplicate key value violates unique constraint "messages_pkey" ` +
				`(agent_id=81234, user_id=99871, message_id=5551111111123456, tenant_id=777001)`),
			secrets: []string{
				"agent_id=81234",
				"user_id=99871",
				"5551111111123456",
				"tenant_id=777001",
				"messages_pkey",
			},
		},
		{
			name: "credentials",
			raw: lastErrorStringPtr("whatsapp api 401 Unauthorized: " +
				"access_token=EAABwzLixnjYBO9Zx7QmKp app_secret=sk_live_51H8xQ2eZv " +
				"webhook_secret=whsec_4f3e2d1c verify_token=vt_abc123"),
			secrets: []string{
				"EAABwzLixnjYBO9Zx7QmKp",
				"sk_live_51H8xQ2eZv",
				"whsec_4f3e2d1c",
				"vt_abc123",
				"access_token=",
				"app_secret=",
				"webhook_secret=",
			},
		},
		{
			name: "combined_upstream_body",
			raw: lastErrorStringPtr(`{"error":{"message":"(#100) Invalid parameter","type":"OAuthException",` +
				`"code":100,"fbtrace_id":"AbCdEf12345"},"access_token":"EAABwzLixnjYBO9Zx7QmKp",` +
				`"internal":{"agent_id":81234,"user_id":99871}}`),
			secrets: []string{
				"OAuthException",
				"fbtrace_id",
				"AbCdEf12345",
				"EAABwzLixnjYBO9Zx7QmKp",
				"agent_id",
				"user_id",
			},
		},
	}
}

// wantSanitizedLastError encodes the shared policy: nil or whitespace-only raw
// values become null; any non-empty raw error becomes the fixed safe message.
func wantSanitizedLastError(raw *string) *string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	safe := clientSafeDeliveryErrorMsg
	return &safe
}

func assertLastErrorEqual(t *testing.T, label string, got, want *string) {
	t.Helper()
	if got == nil || want == nil {
		if got != want {
			t.Errorf("%s: last_error = %v, want %v", label, got, want)
		}
		return
	}
	if *got != *want {
		t.Errorf("%s: last_error = %q, want %q", label, *got, *want)
	}
}

// assertNoSensitiveFragments fails if any sensitive fragment (or the JSON-escaped
// form of the raw error itself) appears anywhere in the serialized payload.
func assertNoSensitiveFragments(t *testing.T, label string, payload []byte, cases []lastErrorSanitizeCase) {
	t.Helper()
	body := string(payload)
	for _, tc := range cases {
		for _, fragment := range tc.secrets {
			if strings.Contains(body, fragment) {
				t.Errorf("%s: sensitive fragment %q leaked into serialized response (case %s)", label, fragment, tc.name)
			}
		}
		if tc.raw == nil {
			continue
		}
		escaped, err := json.Marshal(*tc.raw)
		if err != nil {
			t.Fatalf("%s: marshal raw error: %v", label, err)
		}
		rawFragment := strings.Trim(string(escaped), `"`)
		if rawFragment != "" && strings.Contains(body, rawFragment) {
			t.Errorf("%s: raw last_error value leaked into serialized response (case %s)", label, tc.name)
		}
	}
}

func TestSanitizeLastErrorPolicy(t *testing.T) {
	// Pin the exact client-facing wording so a policy change cannot silently
	// ship a different (potentially unsafe) message.
	if clientSafeDeliveryErrorMsg != "Message delivery failed. Please try again." {
		t.Fatalf("clientSafeDeliveryErrorMsg = %q, want the fixed client-safe wording", clientSafeDeliveryErrorMsg)
	}

	for _, tc := range lastErrorSanitizeCases() {
		t.Run(tc.name, func(t *testing.T) {
			var original string
			if tc.raw != nil {
				original = *tc.raw
			}

			got := sanitizeLastError(tc.raw)
			assertLastErrorEqual(t, "sanitizeLastError", got, wantSanitizedLastError(tc.raw))

			if tc.raw != nil && *tc.raw != original {
				t.Errorf("sanitizeLastError mutated its input: %q -> %q", original, *tc.raw)
			}
		})
	}
}

func TestBuildCreatedMessagePropSanitizesLastError(t *testing.T) {
	for _, tc := range lastErrorSanitizeCases() {
		t.Run(tc.name, func(t *testing.T) {
			msg := models.Message{
				UUID:            str.UUID7(),
				Direction:       models.MessageDirectionOutbound,
				SenderType:      models.MessageSenderTypeAgent,
				Body:            "created message body",
				DeliveryStatus:  models.MessageDeliveryStatusFailed,
				LastError:       tc.raw,
				ChannelMetadata: db.NewJSON(map[string]any{}),
			}
			agent := models.Agent{
				UUID:        str.UUID7(),
				Kind:        models.AgentKindHuman,
				DisplayName: "Unit Agent",
				IsActive:    true,
			}

			prop := buildCreatedMessageProp(msg, agent, nil)

			// The created-message surface must apply exactly the shared policy.
			assertLastErrorEqual(t, "buildCreatedMessageProp", prop.LastError, wantSanitizedLastError(tc.raw))
			assertLastErrorEqual(t, "consistency with sanitizeLastError", prop.LastError, sanitizeLastError(tc.raw))

			payload, err := json.Marshal(prop)
			if err != nil {
				t.Fatalf("marshal created message prop: %v", err)
			}
			assertNoSensitiveFragments(t, "created message prop", payload, lastErrorSanitizeCases())

			var decoded map[string]any
			if err := json.Unmarshal(payload, &decoded); err != nil {
				t.Fatalf("unmarshal created message prop: %v", err)
			}
			lastError, present := decoded["last_error"]
			if !present {
				t.Fatalf("created message prop missing last_error key: %s", payload)
			}
			if tc.raw == nil || strings.TrimSpace(*tc.raw) == "" {
				if lastError != nil {
					t.Errorf("last_error = %v, want null for nil/whitespace raw error", lastError)
				}
			} else if lastError != clientSafeDeliveryErrorMsg {
				t.Errorf("last_error = %v, want %q", lastError, clientSafeDeliveryErrorMsg)
			}
		})
	}
}

// newLastErrorUnitClient boots a test app without app/bootstrap (which imports
// this package) using the same drivers/migrations/schema the webhook internal
// tests use.
func newLastErrorUnitClient(t *testing.T) *laraveltest.Client {
	t.Helper()
	return laraveltest.New(t, laravel.Options{
		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,
		Schema:     schema.Dumps,
		Jobs:       jobs.All,
		Services:   laravel.BuildServices(services.New),
	},
		laraveltest.Env(map[string]string{
			"APP_ENV":              "testing",
			"APP_DEBUG":            "true",
			"APP_KEY":              crypt.GenerateKey(crypt.AES256CBC),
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

func TestLoadSelectedConversationSanitizesLastError(t *testing.T) {
	client := newLastErrorUnitClient(t)
	ctx := client.Context()
	cases := lastErrorSanitizeCases()

	hashed, err := hash.Make(ctx, "valid-password-123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	userID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, ?, NOW(), NOW())
		RETURNING id
	`, "Agent unit014-lasterr", "unit014-lasterr@example.test", hashed)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	var tenant models.Tenant
	err = db.SelectOneInto(ctx, &tenant, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id, uuid, name, slug, brand_primary, brand_accent, is_active
	`, "Tenant unit014-lasterr", "unit014-lasterr")
	if err != nil {
		t.Fatalf("insert tenant: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenant.ID, 10)); err != nil {
			return err
		}
		_, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'online', NOW(), NOW())
		`, tenant.ID, userID)
		return err
	}); err != nil {
		t.Fatalf("insert tenant membership: %v", err)
	}

	var conv models.Conversation
	messageUUIDs := make([]string, 0, len(cases))
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant.ID, userID, func(txCtx context.Context) error {
		inb := models.Inbox{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "Inbox unit014-lasterr",
			Channel:  models.InboxChannelWhatsApp,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &inb, inbox.Config{"token": "secret-unit014-inbox"}); err != nil {
			return err
		}
		contact := models.Contact{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "Contact unit014-lasterr",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}
		conv = models.Conversation{
			TenantID:  tenant.ID,
			UUID:      str.UUID7(),
			InboxID:   inb.ID,
			ContactID: contact.ID,
			Status:    models.ConversationStatusOpen,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}
		for _, tc := range cases {
			msg := models.Message{
				TenantID:        tenant.ID,
				UUID:            str.UUID7(),
				ConversationID:  conv.ID,
				Direction:       models.MessageDirectionInbound,
				SenderType:      models.MessageSenderTypeContact,
				Body:            "message " + tc.name,
				DeliveryStatus:  models.MessageDeliveryStatusFailed,
				LastError:       tc.raw,
				ChannelMetadata: db.NewJSON(map[string]any{}),
			}
			if err := model.Create(txCtx, &msg); err != nil {
				return err
			}
			messageUUIDs = append(messageUUIDs, msg.UUID)
		}
		return nil
	}); err != nil {
		t.Fatalf("seed conversation fixture: %v", err)
	}

	var detail ConversationDetailProp
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant.ID, userID, func(txCtx context.Context) error {
		var loadErr error
		detail, loadErr = loadSelectedConversation(txCtx, tenant.ID, conv.UUID)
		return loadErr
	}); err != nil {
		t.Fatalf("loadSelectedConversation: %v", err)
	}

	if len(detail.Messages) != len(cases) {
		t.Fatalf("loaded %d messages, want %d", len(detail.Messages), len(cases))
	}
	byUUID := make(map[string]MessageProp, len(detail.Messages))
	for _, prop := range detail.Messages {
		byUUID[prop.UUID] = prop
	}

	safeCount := 0
	for i, tc := range cases {
		prop, ok := byUUID[messageUUIDs[i]]
		if !ok {
			t.Fatalf("message %s (case %s) missing from conversation detail", messageUUIDs[i], tc.name)
		}
		want := wantSanitizedLastError(tc.raw)
		assertLastErrorEqual(t, "detail case "+tc.name, prop.LastError, want)

		// Cross-surface consistency: the detail mapping and the created-message
		// builder must produce identical last_error values for the same raw input.
		created := buildCreatedMessageProp(models.Message{LastError: tc.raw}, models.Agent{}, nil)
		assertLastErrorEqual(t, "cross-surface case "+tc.name, prop.LastError, created.LastError)

		if want != nil {
			safeCount++
		}
	}

	payload, err := json.Marshal(detail)
	if err != nil {
		t.Fatalf("marshal conversation detail: %v", err)
	}
	assertNoSensitiveFragments(t, "conversation detail", payload, cases)
	if strings.Contains(string(payload), "secret-unit014-inbox") {
		t.Errorf("inbox config token leaked into conversation detail")
	}
	if got := strings.Count(string(payload), clientSafeDeliveryErrorMsg); got != safeCount {
		t.Errorf("safe delivery message appears %d times in detail payload, want %d", got, safeCount)
	}
}

// ---------------------------------------------------------------------------
// UNIT016: conversation-list pagination links must satisfy the frontend
// PaginationLink contract (resources/js/types/conversation.ts): `page` is
// `number | null` and NON-optional. The framework paginator omits the `page`
// key entirely for gap ("...") links and for disabled Previous/Next links; the
// app-side conversationPaginationProp wrapper must re-emit those entries with
// an explicit null page while leaving numeric page links untouched.
//
// These tests build paginators directly with pagination.New (no DB, no HTTP),
// mirroring the shape loadConversations produces via Paginate + Map + Appends.
// They are internal-package tests so they can call the unexported
// conversationPaginationProp helper directly, and they avoid app/bootstrap for
// the same import-cycle reason documented for UNIT014 above.
// ---------------------------------------------------------------------------

// unit016LinkEntries runs the wrapper and round-trips its result through
// encoding/json so assertions inspect exactly what the Inertia response would
// serialize (numeric pages arrive as float64, nulls as nil).
func unit016LinkEntries(t *testing.T, p *pagination.Paginator[ConversationProp]) ([]map[string]any, []byte) {
	t.Helper()
	prop, err := conversationPaginationProp(p)
	if err != nil {
		t.Fatalf("conversationPaginationProp: %v", err)
	}
	raw, err := json.Marshal(prop)
	if err != nil {
		t.Fatalf("marshal pagination prop: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal pagination prop: %v", err)
	}
	rawLinks, ok := decoded["links"].([]any)
	if !ok {
		t.Fatalf("pagination prop links is not an array: %s", raw)
	}
	entries := make([]map[string]any, len(rawLinks))
	for i, item := range rawLinks {
		entry, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("link %d is not an object: %s", i, raw)
		}
		entries[i] = entry
	}
	return entries, raw
}

// assertUnit016LinkContract checks every serialized link against the framework
// link it came from: the page key must always be present; gap/disabled links
// (empty URL) must carry an explicit null page and null url; numeric links must
// keep their exact page number, url and active flag.
func assertUnit016LinkContract(t *testing.T, p *pagination.Paginator[ConversationProp], entries []map[string]any) {
	t.Helper()
	framework := p.Links()
	if len(entries) != len(framework) {
		t.Fatalf("serialized %d links, framework produced %d", len(entries), len(framework))
	}
	for i, link := range framework {
		entry := entries[i]
		page, present := entry["page"]
		if !present {
			t.Errorf("link %d (label %q): page key missing; frontend PaginationLink.page is non-optional", i, link.Label)
			continue
		}
		if link.URL == "" {
			// Gap ("...") or disabled Previous/Next: explicit null page + null url.
			if page != nil {
				t.Errorf("link %d (label %q): page = %v, want explicit null for gap/disabled link", i, link.Label, page)
			}
			if urlValue, ok := entry["url"]; !ok || urlValue != nil {
				t.Errorf("link %d (label %q): url = %v (present=%v), want null", i, link.Label, urlValue, ok)
			}
			continue
		}
		if got, want := page, float64(link.Page); got != want {
			t.Errorf("link %d (label %q): page = %v, want numeric %d preserved", i, link.Label, got, link.Page)
		}
		if entry["url"] != link.URL {
			t.Errorf("link %d (label %q): url = %v, want %q", i, link.Label, entry["url"], link.URL)
		}
		if entry["active"] != link.Active {
			t.Errorf("link %d (label %q): active = %v, want %v", i, link.Label, entry["active"], link.Active)
		}
	}
}

func TestConversationPaginationPropGapLinksSerializeNullPage(t *testing.T) {
	cases := []struct {
		name         string
		total        int
		current      int
		wantGaps     int
		wantDisabled int
	}{
		// last_page=20 >= 14 so the window builder emits ellipsis gaps.
		{"middle_page_two_gaps", conversationsPerPage * 20, 10, 2, 0},
		{"first_page_gap_disabled_prev", conversationsPerPage * 20, 1, 1, 1},
		{"last_page_gap_disabled_next", conversationsPerPage * 20, 20, 1, 1},
		// Single page: no gaps, but both Previous and Next are disabled.
		{"single_page_disabled_both", 3, 1, 0, 2},
		// Few pages: one contiguous window, no gaps, prev/next enabled.
		{"few_pages_no_gaps", conversationsPerPage * 5, 3, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := make([]ConversationProp, min(tc.total, conversationsPerPage))
			p := pagination.New(items, tc.total, pagination.Page{Number: tc.current, Size: conversationsPerPage})

			entries, raw := unit016LinkEntries(t, p)
			assertUnit016LinkContract(t, p, entries)

			gaps, disabled := 0, 0
			for _, entry := range entries {
				label, _ := entry["label"].(string)
				if strings.HasPrefix(label, "...") {
					gaps++
					if entry["page"] != nil {
						t.Errorf("gap link page = %v, want null", entry["page"])
					}
				} else if entry["url"] == nil {
					disabled++
					if entry["page"] != nil {
						t.Errorf("disabled link %q page = %v, want null", label, entry["page"])
					}
				}
			}
			if gaps != tc.wantGaps {
				t.Errorf("gap links = %d, want %d (test would be vacuous otherwise)", gaps, tc.wantGaps)
			}
			if disabled != tc.wantDisabled {
				t.Errorf("disabled links = %d, want %d", disabled, tc.wantDisabled)
			}
			// Direct pin on the serialized bytes: an explicit null page must be
			// present whenever a gap/disabled link exists (not an omitted key).
			if tc.wantGaps+tc.wantDisabled > 0 && !strings.Contains(string(raw), `"page":null`) {
				t.Errorf("serialized pagination prop lacks explicit \"page\":null: %s", raw)
			}
		})
	}
}

func TestConversationPaginationPropPreservesFiltersAndNumericPages(t *testing.T) {
	// Mirror loadConversations' composition: Map + Appends (and a custom path).
	items := make([]ConversationProp, conversationsPerPage)
	p := pagination.New(items, conversationsPerPage*20, pagination.Page{Number: 10, Size: conversationsPerPage}).
		WithPath("/conversations").
		Appends(url.Values{"category": {"support"}, "status": {"open"}})

	entries, _ := unit016LinkEntries(t, p)
	assertUnit016LinkContract(t, p, entries)

	numeric := 0
	for i, entry := range entries {
		if entry["url"] == nil {
			continue
		}
		numeric++
		urlValue, _ := entry["url"].(string)
		if !strings.Contains(urlValue, "category=support") || !strings.Contains(urlValue, "status=open") {
			t.Errorf("link %d url %q dropped appended filters", i, urlValue)
		}
		if _, ok := entry["page"].(float64); !ok {
			t.Errorf("link %d page = %v (%T), want a numeric value preserved", i, entry["page"], entry["page"])
		}
	}
	if numeric == 0 {
		t.Fatalf("expected numeric page links, found none")
	}
}

func TestConversationPaginationPropIsTheOnlyShapeChange(t *testing.T) {
	items := make([]ConversationProp, conversationsPerPage)
	p := pagination.New(items, conversationsPerPage*20, pagination.Page{Number: 10, Size: conversationsPerPage})

	// The framework's own serialization must STILL omit the page key for gaps;
	// the wrapper is the only place the shape changes. If this ever fails, the
	// framework changed and the app wrapper's premise needs re-review.
	rawFramework, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal framework paginator: %v", err)
	}
	var frameworkPayload map[string]any
	if err := json.Unmarshal(rawFramework, &frameworkPayload); err != nil {
		t.Fatalf("unmarshal framework paginator: %v", err)
	}
	frameworkLinks, ok := frameworkPayload["links"].([]any)
	if !ok {
		t.Fatalf("framework links is not an array: %s", rawFramework)
	}
	sawGap := false
	for i, item := range frameworkLinks {
		entry, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("framework link %d is not an object", i)
		}
		if label, _ := entry["label"].(string); strings.HasPrefix(label, "...") {
			sawGap = true
			if _, present := entry["page"]; present {
				t.Errorf("framework gap link %d unexpectedly has a page key; wrapper premise changed", i)
			}
		}
	}
	if !sawGap {
		t.Fatalf("expected at least one framework gap link to pin the gapless shape")
	}

	// The wrapper must not mutate the paginator and must be idempotent.
	first, err := conversationPaginationProp(p)
	if err != nil {
		t.Fatalf("first wrapper call: %v", err)
	}
	second, err := conversationPaginationProp(p)
	if err != nil {
		t.Fatalf("second wrapper call: %v", err)
	}
	firstRaw, _ := json.Marshal(first)
	secondRaw, _ := json.Marshal(second)
	if string(firstRaw) != string(secondRaw) {
		t.Errorf("wrapper not idempotent:\nfirst:  %s\nsecond: %s", firstRaw, secondRaw)
	}
	// Framework shape unchanged after wrapper calls.
	afterRaw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("re-marshal framework paginator: %v", err)
	}
	if string(afterRaw) != string(rawFramework) {
		t.Errorf("wrapper mutated the framework paginator's serialization")
	}
}

// ---------------------------------------------------------------------------
// TASK017: Safe structured system-note projection on MessageProp.
// ---------------------------------------------------------------------------

func TestProjectSystemNoteCatalogueSanitizationAndOmission(t *testing.T) {
	t.Run("accepts every code in closed catalogue and trims whitespace", func(t *testing.T) {
		for _, code := range models.SupportedSystemEventCodes() {
			gotEvent, gotParams := projectSystemNote(
				models.MessageDirectionInternalNote,
				models.MessageSenderTypeSystem,
				map[string]any{"system_event": " \t" + code + "\n "},
			)
			if gotEvent == nil || *gotEvent != code {
				t.Fatalf("projectSystemNote(%q) event = %v, want %q", code, gotEvent, code)
			}
			if gotParams != nil {
				t.Fatalf("projectSystemNote(%q) params = %#v, want nil when absent", code, gotParams)
			}
		}
	})

	t.Run("whitelists only string agent_name/reason, sanitizes sensitive text, and caps at 200 runes", func(t *testing.T) {
		raw := map[string]any{
			"system_event": "  jev_handoff  ",
			"system_params": map[string]any{
				"agent_name":          "  Ana\tMaría\nLópez  ",
				"reason":              "  Upstream failed https://user:topsecret@api.example.com Bearer sk-or-v1-secret123456 webhook_secret=whsec_supersecret99 tenant_id=42 agent_id=7 user_id=9 /var/app/secret.pem storage/app/private/doc.pdf tenants/12/conversations/34/file.png  ",
				"agent_id":            42,
				"user_id":             99,
				"tenant_id":           1,
				"encrypted_config":    "enc_secret",
				"unknown_extra_param": "ignored",
			},
		}

		gotEvent, gotParams := projectSystemNote(
			models.MessageDirectionInternalNote,
			models.MessageSenderTypeSystem,
			raw,
		)
		if gotEvent == nil || *gotEvent != models.SystemEventJEVHandoff {
			t.Fatalf("event = %v, want %q", gotEvent, models.SystemEventJEVHandoff)
		}
		if len(gotParams) != 2 {
			t.Fatalf("params = %#v, want only agent_name and reason", gotParams)
		}
		if gotParams["agent_name"] != "Ana María López" {
			t.Fatalf("agent_name = %q, want trimmed single-spaced name", gotParams["agent_name"])
		}
		reason := gotParams["reason"]
		if utf8.RuneCountInString(reason) > models.MaxSystemParamRunes {
			t.Fatalf("reason rune count = %d, want <= %d", utf8.RuneCountInString(reason), models.MaxSystemParamRunes)
		}
		for _, leaked := range []string{
			"user:topsecret",
			"sk-or-v1-secret123456",
			"whsec_supersecret99",
			"tenant_id=42",
			"agent_id=7",
			"user_id=9",
			"/var/app/secret.pem",
			"storage/app/private/doc.pdf",
			"tenants/12/conversations/34/file.png",
		} {
			if strings.Contains(reason, leaked) {
				t.Fatalf("sanitized reason leaked %q in %q", leaked, reason)
			}
		}

		// Non-string parameter values and blank values are omitted.
		gotEvent, gotParams = projectSystemNote(
			models.MessageDirectionInternalNote,
			models.MessageSenderTypeSystem,
			map[string]any{
				"system_event": models.SystemEventHumanTakeover,
				"system_params": map[string]any{
					"agent_name": 12345,
					"reason":     "   \n\t ",
					"extra":      "ignored",
				},
			},
		)
		if gotEvent == nil || *gotEvent != models.SystemEventHumanTakeover {
			t.Fatalf("event = %v, want %q", gotEvent, models.SystemEventHumanTakeover)
		}
		if gotParams != nil {
			t.Fatalf("params = %#v, want nil when all params filtered out", gotParams)
		}

		// Sensitive text in agent_name is redacted before the 200-rune cap.
		_, redactedAgentParams := projectSystemNote(
			models.MessageDirectionInternalNote,
			models.MessageSenderTypeSystem,
			map[string]any{
				"system_event": models.SystemEventAgentAssigned,
				"system_params": map[string]any{
					"agent_name": "  Ana Bearer sk-or-v1-secret123456 webhook_secret=whsec_supersecret99 tenant_id=42 /var/app/secret.pem storage/app/private/doc.pdf tenants/12/conversations/34/file.png " + strings.Repeat("á", 240) + "  ",
				},
			},
		)
		agentName := redactedAgentParams["agent_name"]
		if utf8.RuneCountInString(agentName) > models.MaxSystemParamRunes {
			t.Fatalf("agent_name rune count = %d, want <= %d", utf8.RuneCountInString(agentName), models.MaxSystemParamRunes)
		}
		if !strings.HasSuffix(agentName, "...") || !utf8.ValidString(agentName) {
			t.Fatalf("agent_name expected valid UTF-8 ellipsis truncation, got %q", agentName)
		}
		for _, leaked := range []string{
			"sk-or-v1-secret123456",
			"whsec_supersecret99",
			"tenant_id=42",
			"/var/app/secret.pem",
			"storage/app/private/doc.pdf",
			"tenants/12/conversations/34/file.png",
		} {
			if strings.Contains(agentName, leaked) {
				t.Fatalf("sanitized agent_name leaked %q in %q", leaked, agentName)
			}
		}

		// 200-rune UTF-8 cap.
		_, cappedParams := projectSystemNote(
			models.MessageDirectionInternalNote,
			models.MessageSenderTypeSystem,
			map[string]any{
				"system_event": models.SystemEventAIFallbackHandoff,
				"system_params": map[string]any{
					"agent_name": strings.Repeat("á", 240),
					"reason":     strings.Repeat("é", 240),
				},
			},
		)
		for _, key := range []string{"agent_name", "reason"} {
			val := cappedParams[key]
			if utf8.RuneCountInString(val) != models.MaxSystemParamRunes {
				t.Fatalf("%s rune count = %d, want %d", key, utf8.RuneCountInString(val), models.MaxSystemParamRunes)
			}
			if !strings.HasSuffix(val, "...") || !utf8.ValidString(val) {
				t.Fatalf("%s expected valid UTF-8 ellipsis truncation, got %q", key, val)
			}
		}
	})

	t.Run("omits projection for historical, invalid, non-string, or non-system messages", func(t *testing.T) {
		cases := []struct {
			name       string
			direction  string
			senderType string
			meta       map[string]any
		}{
			{
				name:       "historical_without_system_event",
				direction:  models.MessageDirectionInternalNote,
				senderType: models.MessageSenderTypeSystem,
				meta: map[string]any{
					"control_event":   "human_takeover",
					"ai_pause_reason": "human_takeover",
				},
			},
			{
				name:       "invalid_event_code",
				direction:  models.MessageDirectionInternalNote,
				senderType: models.MessageSenderTypeSystem,
				meta: map[string]any{
					"system_event":  "unknown_event",
					"system_params": map[string]any{"agent_name": "Ana", "reason": "test"},
				},
			},
			{
				name:       "non_string_event_code",
				direction:  models.MessageDirectionInternalNote,
				senderType: models.MessageSenderTypeSystem,
				meta: map[string]any{
					"system_event":  42,
					"system_params": map[string]any{"agent_name": "Ana"},
				},
			},
			{
				name:       "agent_internal_note_spoofing_system_event",
				direction:  models.MessageDirectionInternalNote,
				senderType: models.MessageSenderTypeAgent,
				meta: map[string]any{
					"system_event":  models.SystemEventHumanTakeover,
					"system_params": map[string]any{"agent_name": "Spoofed"},
				},
			},
			{
				name:       "outbound_system_message_ignored",
				direction:  models.MessageDirectionOutbound,
				senderType: models.MessageSenderTypeSystem,
				meta: map[string]any{
					"system_event":  models.SystemEventHumanTakeover,
					"system_params": map[string]any{"agent_name": "Spoofed"},
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				gotEvent, gotParams := projectSystemNote(tc.direction, tc.senderType, tc.meta)
				if gotEvent != nil || gotParams != nil {
					t.Fatalf("expected (nil, nil), got (%v, %v)", gotEvent, gotParams)
				}
			})
		}
	})
}

func TestLoadSelectedConversationProjectsSystemNotes(t *testing.T) {
	client := newLastErrorUnitClient(t)
	ctx := client.Context()

	hashed, err := hash.Make(ctx, "valid-password-123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	userID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, ?, NOW(), NOW())
		RETURNING id
	`, "Agent task017", "task017-proj@example.test", hashed)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	var tenant models.Tenant
	err = db.SelectOneInto(ctx, &tenant, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id, uuid, name, slug, brand_primary, brand_accent, is_active
	`, "Tenant task017", "tenant-task017")
	if err != nil {
		t.Fatalf("insert tenant: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenant.ID, 10)); err != nil {
			return err
		}
		_, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'online', NOW(), NOW())
		`, tenant.ID, userID)
		return err
	}); err != nil {
		t.Fatalf("insert tenant membership: %v", err)
	}

	type seededNote struct {
		uuid          string
		direction     string
		senderType    string
		senderAgentID *int64
		body          string
		meta          map[string]any
	}
	notes := []seededNote{
		{
			uuid:       str.UUID7(),
			direction:  models.MessageDirectionInternalNote,
			senderType: models.MessageSenderTypeSystem,
			body:       "AI handed off to a human agent.",
			meta: map[string]any{
				"ai_handoff":   true,
				"reason":       "legacy reason preserved",
				"system_event": "  jev_handoff  ",
				"system_params": map[string]any{
					"agent_name": "  Sofía\tSupport  ",
					"reason":     "  Escalated Bearer sk-secret-token tenant_id=99 /var/app/key.pem " + strings.Repeat("z", 220),
					"agent_id":   42,
					"extra_key":  "dropped",
				},
			},
		},
		{
			uuid:       str.UUID7(),
			direction:  models.MessageDirectionInternalNote,
			senderType: models.MessageSenderTypeSystem,
			body:       "Conversation closed due to inactivity.",
			meta: map[string]any{
				"automation_event": "inactivity_abandoned",
				"previous_status":  models.ConversationStatusOpen,
				"system_event":     models.SystemEventInactivityAbandoned,
			},
		},
		{
			uuid:       str.UUID7(),
			direction:  models.MessageDirectionInternalNote,
			senderType: models.MessageSenderTypeSystem,
			body:       "Human agent took control of the conversation.",
			meta: map[string]any{
				"control_event":   "human_takeover",
				"ai_pause_reason": "human_takeover",
			},
		},
		{
			uuid:       str.UUID7(),
			direction:  models.MessageDirectionInternalNote,
			senderType: models.MessageSenderTypeSystem,
			body:       "Legacy custom note body.",
			meta: map[string]any{
				"system_event":  "not_in_catalogue",
				"system_params": map[string]any{"agent_name": "Ignored"},
			},
		},
		{
			uuid:       str.UUID7(),
			direction:  models.MessageDirectionInternalNote,
			senderType: models.MessageSenderTypeAgent,
			body:       "Regular agent internal note.",
			meta: map[string]any{
				"composer":      "web",
				"system_event":  models.SystemEventHumanTakeover,
				"system_params": map[string]any{"agent_name": "Spoofed"},
			},
		},
	}

	var conv models.Conversation
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant.ID, userID, func(txCtx context.Context) error {
		inb := models.Inbox{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "Inbox task017",
			Channel:  models.InboxChannelWhatsApp,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &inb, inbox.Config{"token": "secret-task017"}); err != nil {
			return err
		}
		agent := models.Agent{
			TenantID:    tenant.ID,
			UUID:        str.UUID7(),
			UserID:      &userID,
			Kind:        models.AgentKindHuman,
			DisplayName: "Agent task017",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}
		contact := models.Contact{
			TenantID: tenant.ID,
			UUID:     str.UUID7(),
			Name:     "Contact task017",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}
		conv = models.Conversation{
			TenantID:  tenant.ID,
			UUID:      str.UUID7(),
			InboxID:   inb.ID,
			ContactID: contact.ID,
			Status:    models.ConversationStatusOpen,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}
		for i := range notes {
			n := &notes[i]
			if n.senderType == models.MessageSenderTypeAgent {
				n.senderAgentID = &agent.ID
			}
			msg := models.Message{
				TenantID:        tenant.ID,
				UUID:            n.uuid,
				ConversationID:  conv.ID,
				Direction:       n.direction,
				SenderType:      n.senderType,
				SenderAgentID:   n.senderAgentID,
				Body:            n.body,
				DeliveryStatus:  models.MessageDeliveryStatusSent,
				ChannelMetadata: db.NewJSON(n.meta),
			}
			if err := model.Create(txCtx, &msg); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed conversation fixture: %v", err)
	}

	var detail ConversationDetailProp
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant.ID, userID, func(txCtx context.Context) error {
		var loadErr error
		detail, loadErr = loadSelectedConversation(txCtx, tenant.ID, conv.UUID)
		return loadErr
	}); err != nil {
		t.Fatalf("loadSelectedConversation: %v", err)
	}

	rawDetail, err := json.Marshal(detail)
	if err != nil {
		t.Fatalf("marshal detail: %v", err)
	}
	var decodedDetail map[string]any
	if err := json.Unmarshal(rawDetail, &decodedDetail); err != nil {
		t.Fatalf("unmarshal detail: %v", err)
	}
	rawMsgs, ok := decodedDetail["messages"].([]any)
	if !ok || len(rawMsgs) != len(notes) {
		t.Fatalf("decoded messages = %d, want %d", len(rawMsgs), len(notes))
	}

	byUUID := make(map[string]map[string]any, len(rawMsgs))
	for _, item := range rawMsgs {
		m := item.(map[string]any)
		byUUID[m["uuid"].(string)] = m
	}

	// 1. Valid system_event with sanitized whitelisted params and unchanged channel_metadata.
	m0 := byUUID[notes[0].uuid]
	if m0["system_event"] != models.SystemEventJEVHandoff {
		t.Fatalf("m0 system_event = %v, want %q", m0["system_event"], models.SystemEventJEVHandoff)
	}
	p0, ok := m0["system_params"].(map[string]any)
	if !ok {
		t.Fatalf("m0 system_params missing or wrong type: %#v", m0["system_params"])
	}
	if len(p0) != 2 || p0["agent_name"] != "Sofía Support" {
		t.Fatalf("m0 system_params = %#v", p0)
	}
	reason0, _ := p0["reason"].(string)
	if utf8.RuneCountInString(reason0) != models.MaxSystemParamRunes {
		t.Fatalf("m0 reason rune count = %d, want %d", utf8.RuneCountInString(reason0), models.MaxSystemParamRunes)
	}
	for _, leaked := range []string{"sk-secret-token", "tenant_id=99", "/var/app/key.pem"} {
		if strings.Contains(reason0, leaked) {
			t.Fatalf("m0 system_params.reason leaked %q in %q", leaked, reason0)
		}
	}
	cm0, _ := m0["channel_metadata"].(map[string]any)
	if cm0["ai_handoff"] != true || cm0["reason"] != "legacy reason preserved" {
		t.Fatalf("m0 channel_metadata contract altered: %#v", cm0)
	}

	// 2. Valid system_event without params omits system_params while keeping channel_metadata.
	m1 := byUUID[notes[1].uuid]
	if m1["system_event"] != models.SystemEventInactivityAbandoned {
		t.Fatalf("m1 system_event = %v, want %q", m1["system_event"], models.SystemEventInactivityAbandoned)
	}
	if _, exists := m1["system_params"]; exists {
		t.Fatalf("m1 unexpectedly serialized system_params: %#v", m1["system_params"])
	}
	cm1, _ := m1["channel_metadata"].(map[string]any)
	if cm1["automation_event"] != "inactivity_abandoned" || cm1["previous_status"] != models.ConversationStatusOpen {
		t.Fatalf("m1 channel_metadata contract altered: %#v", cm1)
	}

	// 3, 4, 5. Historical, invalid catalogue, and non-system notes omit both fields and keep body/channel_metadata.
	for _, idx := range []int{2, 3, 4} {
		m := byUUID[notes[idx].uuid]
		if _, exists := m["system_event"]; exists {
			t.Fatalf("note[%d] unexpectedly serialized system_event: %#v", idx, m["system_event"])
		}
		if _, exists := m["system_params"]; exists {
			t.Fatalf("note[%d] unexpectedly serialized system_params: %#v", idx, m["system_params"])
		}
		if m["body"] != notes[idx].body {
			t.Fatalf("note[%d] body = %v, want %q", idx, m["body"], notes[idx].body)
		}
		cm, _ := m["channel_metadata"].(map[string]any)
		if !reflect.DeepEqual(cm, notes[idx].meta) {
			t.Fatalf("note[%d] channel_metadata = %#v, want %#v", idx, cm, notes[idx].meta)
		}
	}
}

func TestLoadInboxesProjectsOpenCounts(t *testing.T) {
	client := newLastErrorUnitClient(t)
	ctx := client.Context()

	emptyCounts, err := loadInboxOpenCounts(ctx, 1, nil)
	if err != nil {
		t.Fatalf("loadInboxOpenCounts(empty): %v", err)
	}
	if len(emptyCounts) != 0 {
		t.Fatalf("loadInboxOpenCounts(empty) = %#v, want empty map", emptyCounts)
	}

	hashed, err := hash.Make(ctx, "valid-password-123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	insertUser := func(name, email string) int64 {
		id, err := db.SelectOne[int64](ctx, `
			INSERT INTO users (name, email, password, created_at, updated_at)
			VALUES (?, ?, ?, NOW(), NOW())
			RETURNING id
		`, name, email, hashed)
		if err != nil {
			t.Fatalf("insert user %s: %v", email, err)
		}
		return id
	}
	user1ID := insertUser("Agent task019-1", "task019-1@example.test")
	user2ID := insertUser("Agent task019-2", "task019-2@example.test")
	user3ID := insertUser("Agent task019-3", "task019-3@example.test")

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	insertTenant := func(name, slug string) models.Tenant {
		var tenant models.Tenant
		err := db.SelectOneInto(ctx, &tenant, `
			INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
			VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
			RETURNING id, uuid, name, slug, brand_primary, brand_accent, is_active
		`, name, slug)
		if err != nil {
			t.Fatalf("insert tenant %s: %v", slug, err)
		}
		return tenant
	}
	tenant1 := insertTenant("Tenant task019-1", "tenant-task019-1")
	tenant2 := insertTenant("Tenant task019-2", "tenant-task019-2")
	tenant3 := insertTenant("Tenant task019-3", "tenant-task019-3")
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	insertMembership := func(tenantID, userID int64) {
		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
				return err
			}
			_, err := db.Exec(txCtx, `
				INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
				VALUES (?, ?, 'agent', 'online', NOW(), NOW())
			`, tenantID, userID)
			return err
		}); err != nil {
			t.Fatalf("insert membership: %v", err)
		}
	}
	insertMembership(tenant1.ID, user1ID)
	insertMembership(tenant2.ID, user2ID)
	insertMembership(tenant3.ID, user3ID)

	var inboxOpenTwoUUID, inboxZeroWithClosedUUID, inboxZeroEmptyUUID string
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant1.ID, user1ID, func(txCtx context.Context) error {
		createInbox := func(name string) models.Inbox {
			inb := models.Inbox{
				TenantID: tenant1.ID,
				UUID:     str.UUID7(),
				Name:     name,
				Channel:  models.InboxChannelWhatsApp,
				Category: "support",
			}
			if _, err := inbox.Create(txCtx, &inb, inbox.Config{"token": "secret-" + name}); err != nil {
				t.Fatalf("create inbox %s: %v", name, err)
			}
			return inb
		}
		inboxOpenTwo := createInbox("Active Two Open")
		inboxZeroWithClosed := createInbox("Active Closed Only")
		inboxZeroEmpty := createInbox("Active Empty")
		inboxDeleted := createInbox("Soft Deleted With Open")
		if _, err := db.Exec(txCtx, "UPDATE inboxes SET deleted_at = NOW(), is_active = FALSE WHERE id = ?", inboxDeleted.ID); err != nil {
			return err
		}

		inboxOpenTwoUUID = inboxOpenTwo.UUID
		inboxZeroWithClosedUUID = inboxZeroWithClosed.UUID
		inboxZeroEmptyUUID = inboxZeroEmpty.UUID

		contact := models.Contact{
			TenantID: tenant1.ID,
			UUID:     str.UUID7(),
			Name:     "Contact task019",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		createConv := func(inboxID int64, status string) {
			conv := models.Conversation{
				TenantID:  tenant1.ID,
				UUID:      str.UUID7(),
				InboxID:   inboxID,
				ContactID: contact.ID,
				Status:    status,
			}
			if err := model.Create(txCtx, &conv); err != nil {
				t.Fatalf("create conversation: %v", err)
			}
		}

		createConv(inboxOpenTwo.ID, models.ConversationStatusOpen)
		createConv(inboxOpenTwo.ID, models.ConversationStatusOpen)
		createConv(inboxOpenTwo.ID, models.ConversationStatusResolved)
		createConv(inboxOpenTwo.ID, models.ConversationStatusAbandoned)

		createConv(inboxZeroWithClosed.ID, models.ConversationStatusResolved)
		createConv(inboxZeroWithClosed.ID, models.ConversationStatusAbandoned)

		createConv(inboxDeleted.ID, models.ConversationStatusOpen)
		createConv(inboxDeleted.ID, models.ConversationStatusOpen)
		return nil
	}); err != nil {
		t.Fatalf("seed tenant1: %v", err)
	}

	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant2.ID, user2ID, func(txCtx context.Context) error {
		foreignInbox := models.Inbox{
			TenantID: tenant2.ID,
			UUID:     str.UUID7(),
			Name:     "Foreign Inbox",
			Channel:  models.InboxChannelLivechat,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &foreignInbox, inbox.Config{"widget_secret": "secret-foreign"}); err != nil {
			return err
		}
		foreignContact := models.Contact{
			TenantID: tenant2.ID,
			UUID:     str.UUID7(),
			Name:     "Foreign Contact",
		}
		if err := model.Create(txCtx, &foreignContact); err != nil {
			return err
		}
		for range 3 {
			conv := models.Conversation{
				TenantID:  tenant2.ID,
				UUID:      str.UUID7(),
				InboxID:   foreignInbox.ID,
				ContactID: foreignContact.ID,
				Status:    models.ConversationStatusOpen,
			}
			if err := model.Create(txCtx, &conv); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed tenant2: %v", err)
	}

	var projected []ConversationInboxProp
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant1.ID, user1ID, func(txCtx context.Context) error {
		var loadErr error
		projected, loadErr = loadInboxes(txCtx, tenant1.ID)
		return loadErr
	}); err != nil {
		t.Fatalf("loadInboxes(tenant1): %v", err)
	}

	if len(projected) != 3 {
		t.Fatalf("len(projected) = %d, want 3 (active only)", len(projected))
	}

	raw, err := json.Marshal(projected)
	if err != nil {
		t.Fatalf("marshal projected inboxes: %v", err)
	}
	var decoded []map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal projected inboxes: %v", err)
	}

	byUUID := make(map[string]map[string]any, len(decoded))
	for _, item := range decoded {
		uuid, _ := item["uuid"].(string)
		byUUID[uuid] = item
	}

	wantCounts := map[string]float64{
		inboxOpenTwoUUID:        2,
		inboxZeroWithClosedUUID: 0,
		inboxZeroEmptyUUID:      0,
	}
	for uuid, want := range wantCounts {
		item, ok := byUUID[uuid]
		if !ok {
			t.Fatalf("missing active inbox %s in %#v", uuid, decoded)
		}
		val, exists := item["open_count"]
		if !exists {
			t.Fatalf("inbox %s omitted open_count key: %#v", uuid, item)
		}
		got, ok := val.(float64)
		if !ok || got != want {
			t.Fatalf("inbox %s open_count = %#v, want %v", uuid, val, want)
		}
	}

	var emptyProjected []ConversationInboxProp
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenant3.ID, user3ID, func(txCtx context.Context) error {
		var loadErr error
		emptyProjected, loadErr = loadInboxes(txCtx, tenant3.ID)
		return loadErr
	}); err != nil {
		t.Fatalf("loadInboxes(tenant3): %v", err)
	}
	if len(emptyProjected) != 0 {
		t.Fatalf("tenant3 len(emptyProjected) = %d, want 0", len(emptyProjected))
	}
}
