package conversations_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/handlers/conversations"
	"app/models"
	"app/services"
	"app/tests"
)

type filterTestFixture struct {
	tenant models.Tenant
	user   models.User
}

func seedFilterTenantFixture(t *testing.T, client *laraveltest.Client, slug string) filterTestFixture {
	t.Helper()

	ctx := client.Context()
	hashed, err := hash.Make(ctx, "valid-password-123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	userID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, ?, NOW(), NOW())
		RETURNING id
	`, "Filter User "+slug, slug+"@example.test", hashed)
	if err != nil {
		t.Fatalf("insert user %s: %v", slug, err)
	}

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	var tenant models.Tenant
	err = db.SelectOneInto(ctx, &tenant, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id, uuid, name, slug, brand_primary, brand_accent, is_active
	`, "Filter Tenant "+slug, slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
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
		t.Fatalf("insert tenant membership %s: %v", slug, err)
	}

	return filterTestFixture{
		tenant: tenant,
		user: models.User{
			ID:    userID,
			Name:  "Filter User " + slug,
			Email: slug + "@example.test",
		},
	}
}

func seedFilterInbox(t *testing.T, txCtx context.Context, tenantID int64, name, channel, category string) models.Inbox {
	t.Helper()

	inb := models.Inbox{
		TenantID: tenantID,
		UUID:     str.UUID7(),
		Name:     name,
		Channel:  channel,
		Category: category,
		IsActive: true,
	}
	if err := model.Create(txCtx, &inb); err != nil {
		t.Fatalf("create inbox %s: %v", name, err)
	}
	return inb
}

func seedFilterContact(t *testing.T, txCtx context.Context, tenantID int64, name string, email, phone *string) models.Contact {
	t.Helper()

	contact := models.Contact{
		TenantID: tenantID,
		UUID:     str.UUID7(),
		Name:     name,
		Email:    email,
		Phone:    phone,
	}
	if err := model.Create(txCtx, &contact); err != nil {
		t.Fatalf("create contact %s: %v", name, err)
	}
	return contact
}

func seedFilterAgent(t *testing.T, txCtx context.Context, tenantID int64, kind string, userID *int64, displayName string, active bool) models.Agent {
	t.Helper()

	agent := models.Agent{
		TenantID:    tenantID,
		UUID:        str.UUID7(),
		Kind:        kind,
		UserID:      userID,
		DisplayName: displayName,
		IsActive:    true,
	}
	if err := model.Create(txCtx, &agent); err != nil {
		t.Fatalf("create agent %s: %v", displayName, err)
	}
	if !active {
		if err := model.Update(txCtx, &agent, db.Values{"is_active": false}); err != nil {
			t.Fatalf("deactivate agent %s: %v", displayName, err)
		}
		agent.IsActive = false
	}
	return agent
}

type filterConversationSpec struct {
	InboxID                  int64
	ContactID                int64
	AssignedAgentID          *int64
	Status                   string
	Subject                  *string
	MessagingWindowExpiresAt *time.Time
	AIPaused                 bool
}

func seedFilterConversation(t *testing.T, txCtx context.Context, tenantID int64, spec filterConversationSpec) models.Conversation {
	t.Helper()

	status := spec.Status
	if status == "" {
		status = models.ConversationStatusOpen
	}
	conv := models.Conversation{
		TenantID:                 tenantID,
		UUID:                     str.UUID7(),
		InboxID:                  spec.InboxID,
		ContactID:                spec.ContactID,
		AssignedAgentID:          spec.AssignedAgentID,
		Status:                   status,
		Subject:                  spec.Subject,
		MessagingWindowExpiresAt: spec.MessagingWindowExpiresAt,
		AIPaused:                 spec.AIPaused,
	}
	if err := model.Create(txCtx, &conv); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	return conv
}

func seedFilterMessage(t *testing.T, txCtx context.Context, tenantID, conversationID int64, body string) models.Message {
	t.Helper()

	msg := models.Message{
		TenantID:       tenantID,
		UUID:           str.UUID7(),
		ConversationID: conversationID,
		Direction:      models.MessageDirectionInbound,
		SenderType:     models.MessageSenderTypeContact,
		Body:           body,
		DeliveryStatus: models.MessageDeliveryStatusSent,
	}
	if err := model.Create(txCtx, &msg); err != nil {
		t.Fatalf("create message: %v", err)
	}
	return msg
}

func queryFilteredConversationUUIDs(
	t *testing.T,
	ctx context.Context,
	fix filterTestFixture,
	filters conversations.ConversationFilters,
	currentUserID int64,
) []string {
	t.Helper()

	var uuids []string
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		q := conversations.JoinConversationFilterTables(db.Table("conversations AS c")).
			Select("c.uuid").
			WhereEq("c.tenant_id", fix.tenant.ID)
		q = conversations.ApplyConversationFilters(txCtx, q, filters, currentUserID).
			OrderByRaw("c.id ASC")

		rows, err := q.Get[struct {
			UUID string `db:"uuid"`
		}](txCtx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			uuids = append(uuids, row.UUID)
		}
		return nil
	}); err != nil {
		t.Fatalf("query filtered conversations: %v", err)
	}

	return uuids
}

func assertFilterUUIDSetEqual(t *testing.T, label string, got, want []string) {
	t.Helper()

	gotSorted := slices.Clone(got)
	wantSorted := slices.Clone(want)
	slices.Sort(gotSorted)
	slices.Sort(wantSorted)
	if len(gotSorted) == 0 && len(wantSorted) == 0 {
		return
	}
	if !reflect.DeepEqual(gotSorted, wantSorted) {
		t.Errorf("%s = %v, want %v", label, gotSorted, wantSorted)
	}
}

func filterStrPtr(s string) *string { return &s }

func TestParseConversationFiltersInboxUUIDs(t *testing.T) {
	uuid1 := "11111111-1111-4111-8111-111111111111"
	uuid2 := "22222222-2222-4222-8222-222222222222"
	uuid3 := "33333333-3333-4333-8333-333333333333"

	wantEmpty := conversations.ConversationFilters{
		InboxUUIDs: []string{},
		Channels:   []string{},
	}
	if got := conversations.ParseConversationFilters(nil); !reflect.DeepEqual(got, wantEmpty) {
		t.Errorf("ParseConversationFilters(nil) = %#v, want %#v", got, wantEmpty)
	}
	if got := conversations.ParseConversationFilters(&web.Request{Request: &http.Request{}}); !reflect.DeepEqual(got, wantEmpty) {
		t.Errorf("ParseConversationFilters(nil URL) = %#v, want %#v", got, wantEmpty)
	}

	t.Run("csv_and_request_wrapper", func(t *testing.T) {
		req := &web.Request{
			Request: httptest.NewRequest(
				http.MethodGet,
				"/conversations?inbox_uuids="+url.QueryEscape(" "+strings.ToUpper(uuid1)+" , not-a-uuid, "+uuid2+" , "+uuid1+" "),
				nil,
			),
		}
		got := conversations.ParseConversationFilters(req)
		want := []string{uuid1, uuid2}
		if !reflect.DeepEqual(got.InboxUUIDs, want) {
			t.Errorf("CSV InboxUUIDs = %#v, want %#v", got.InboxUUIDs, want)
		}

		roundTrip := conversations.ParseConversationFilterValues(got.QueryValues())
		if !reflect.DeepEqual(roundTrip.InboxUUIDs, want) {
			t.Errorf("QueryValues round-trip InboxUUIDs = %#v, want %#v", roundTrip.InboxUUIDs, want)
		}
	})

	t.Run("repeated_and_bracket_list_and_indexed_order", func(t *testing.T) {
		values := url.Values{
			"inbox_uuids":     {uuid1, uuid2 + "," + uuid1},
			"inbox_uuids[]":   {"invalid-uuid", strings.ToUpper(uuid3)},
			"inbox_uuids[10]": {uuid3},
			"inbox_uuids[2]":  {uuid2},
			"inbox_uuids[0]":  {uuid1},
			"inbox_uuids[-1]": {"44444444-4444-4444-8444-444444444444"},
			"inbox_uuids[ab]": {"55555555-5555-4555-8555-555555555555"},
			"inbox_uuids[":    {"66666666-6666-4666-8666-666666666666"},
		}
		got := conversations.ParseConversationFilterValues(values)
		want := []string{uuid1, uuid2, uuid3}
		if !reflect.DeepEqual(got.InboxUUIDs, want) {
			t.Errorf("mixed list InboxUUIDs = %#v, want %#v", got.InboxUUIDs, want)
		}

		indexedOnly := url.Values{
			"inbox_uuids[10]": {uuid3},
			"inbox_uuids[2]":  {uuid2},
			"inbox_uuids[0]":  {uuid1},
		}
		gotIndexed := conversations.ParseConversationFilterValues(indexedOnly)
		if !reflect.DeepEqual(gotIndexed.InboxUUIDs, []string{uuid1, uuid2, uuid3}) {
			t.Errorf("numeric indexed InboxUUIDs = %#v, want numeric order [0, 2, 10]", gotIndexed.InboxUUIDs)
		}
	})

	t.Run("all_invalid_discards_without_error", func(t *testing.T) {
		got := conversations.ParseConversationFilterValues(url.Values{
			"inbox_uuids": {"", "bad", "12345"},
		})
		if len(got.InboxUUIDs) != 0 {
			t.Errorf("expected empty InboxUUIDs for invalid values, got %#v", got.InboxUUIDs)
		}
	})
}

func TestParseConversationFiltersChannelsValidation(t *testing.T) {
	supported := models.SupportedInboxChannels()
	if len(supported) == 0 {
		t.Fatal("expected supported inbox channels to be non-empty")
	}

	gotAll := conversations.ParseConversationFilterValues(url.Values{
		"channels": {strings.Join(supported, ",")},
	})
	if !reflect.DeepEqual(gotAll.Channels, supported) {
		t.Errorf("all supported channels = %#v, want %#v", gotAll.Channels, supported)
	}

	gotMixed := conversations.ParseConversationFilterValues(url.Values{
		"channels":    {" WhatsApp , sms , EMAIL "},
		"channels[]":  {"telegram", "Meta", "whatsapp"},
		"channels[1]": {"mercadolibre"},
		"channels[0]": {"LIVECHAT,unknown"},
	})
	wantMixed := []string{
		models.InboxChannelWhatsApp,
		models.InboxChannelEmail,
		models.InboxChannelMeta,
		models.InboxChannelLivechat,
		models.InboxChannelMercadoLibre,
	}
	if !reflect.DeepEqual(gotMixed.Channels, wantMixed) {
		t.Errorf("normalized Channels = %#v, want %#v", gotMixed.Channels, wantMixed)
	}

	gotUnsupported := conversations.ParseConversationFilterValues(url.Values{
		"channels": {"sms,telegram,instagram,"},
	})
	if len(gotUnsupported.Channels) != 0 {
		t.Errorf("expected unsupported channels to be discarded, got %#v", gotUnsupported.Channels)
	}
}

func TestConversationFiltersNormalizationAndQueryValues(t *testing.T) {
	agentUUID := "AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA"
	values := url.Values{
		"tab":                 {"open", " MINE "},
		"ai_state":            {" AI_PAUSED "},
		"window":              {" EXPIRING "},
		"category":            {"  billing  "},
		"q":                   {"  100%_vip\\  "},
		"status":              {" RESOLVED "},
		"assigned_agent_uuid": {"bad", " " + agentUUID + " "},
	}

	got := conversations.ParseConversationFilterValues(values)
	if got.Tab != conversations.ConversationTabMine {
		t.Errorf("Tab = %q, want %q", got.Tab, conversations.ConversationTabMine)
	}
	if got.AIState != conversations.AIControlStateAIPaused {
		t.Errorf("AIState = %q, want %q", got.AIState, conversations.AIControlStateAIPaused)
	}
	if got.Window != conversations.ConversationWindowExpiring {
		t.Errorf("Window = %q, want %q", got.Window, conversations.ConversationWindowExpiring)
	}
	if got.Category != "billing" {
		t.Errorf("Category = %q, want %q", got.Category, "billing")
	}
	if got.Q != `100%_vip\` {
		t.Errorf("Q = %q, want %q", got.Q, `100%_vip\`)
	}
	if got.Status != models.ConversationStatusResolved {
		t.Errorf("Status = %q, want %q", got.Status, models.ConversationStatusResolved)
	}
	if got.AssignedAgentUUID == nil || *got.AssignedAgentUUID != strings.ToLower(agentUUID) {
		t.Errorf("AssignedAgentUUID = %v, want %q", got.AssignedAgentUUID, strings.ToLower(agentUUID))
	}

	roundTrip := conversations.ParseConversationFilterValues(got.QueryValues())
	if !reflect.DeepEqual(roundTrip, got) {
		t.Errorf("round-trip filters = %#v, want %#v", roundTrip, got)
	}

	invalid := conversations.NormalizeConversationFilters(conversations.ConversationFilters{
		Tab:               "bogus",
		AIState:           "bogus",
		Window:            "bogus",
		Status:            "bogus",
		Category:          strings.Repeat("x", 101),
		AssignedAgentUUID: filterStrPtr("not-a-uuid"),
	})
	if invalid.Tab != "" || invalid.AIState != "" || invalid.Window != "" || invalid.Status != "" || invalid.Category != "" || invalid.AssignedAgentUUID != nil {
		t.Errorf("expected invalid optional values to normalize to zero, got %#v", invalid)
	}
}

func TestConversationFiltersAIControlPrecedence(t *testing.T) {
	t.Run("classify_precedence_human_over_ai_paused_over_ai_active", func(t *testing.T) {
		cases := []struct {
			name     string
			agent    *conversations.AgentProp
			aiPaused bool
			want     string
		}{
			{
				name:     "active_human_unpaused",
				agent:    &conversations.AgentProp{Kind: models.AgentKindHuman, IsActive: true},
				aiPaused: false,
				want:     conversations.AIControlStateHuman,
			},
			{
				name:     "active_human_beats_ai_paused",
				agent:    &conversations.AgentProp{Kind: models.AgentKindHuman, IsActive: true},
				aiPaused: true,
				want:     conversations.AIControlStateHuman,
			},
			{
				name:     "inactive_human_falls_back_to_ai_paused",
				agent:    &conversations.AgentProp{Kind: models.AgentKindHuman, IsActive: false},
				aiPaused: true,
				want:     conversations.AIControlStateAIPaused,
			},
			{
				name:     "inactive_human_falls_back_to_ai_active",
				agent:    &conversations.AgentProp{Kind: models.AgentKindHuman, IsActive: false},
				aiPaused: false,
				want:     conversations.AIControlStateAIActive,
			},
			{
				name:     "active_ai_with_paused",
				agent:    &conversations.AgentProp{Kind: models.AgentKindAI, IsActive: true},
				aiPaused: true,
				want:     conversations.AIControlStateAIPaused,
			},
			{
				name:     "active_ai_unpaused",
				agent:    &conversations.AgentProp{Kind: models.AgentKindAI, IsActive: true},
				aiPaused: false,
				want:     conversations.AIControlStateAIActive,
			},
			{
				name:     "unassigned_with_paused",
				agent:    nil,
				aiPaused: true,
				want:     conversations.AIControlStateAIPaused,
			},
			{
				name:     "unassigned_unpaused",
				agent:    nil,
				aiPaused: false,
				want:     conversations.AIControlStateAIActive,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := conversations.ClassifyAIControlState(tc.agent, tc.aiPaused); got != tc.want {
					t.Errorf("ClassifyAIControlState(%+v, %t) = %q, want %q", tc.agent, tc.aiPaused, got, tc.want)
				}
			})
		}
	})

	t.Run("sql_filter_matches_precedence_and_inactive_agents", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()
		fix := seedFilterTenantFixture(t, client, "ai-precedence")

		hashed, err := hash.Make(ctx, "valid-password-123")
		if err != nil {
			t.Fatalf("hash second user password: %v", err)
		}
		secondUserID, err := db.SelectOne[int64](ctx, `
			INSERT INTO users (name, email, password, created_at, updated_at)
			VALUES (?, ?, ?, NOW(), NOW())
			RETURNING id
		`, "Filter Inactive User", "ai-precedence-inactive@example.test", hashed)
		if err != nil {
			t.Fatalf("insert second user: %v", err)
		}
		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(fix.tenant.ID, 10)); err != nil {
				return err
			}
			_, err := db.Exec(txCtx, `
				INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
				VALUES (?, ?, 'agent', 'offline', NOW(), NOW())
			`, fix.tenant.ID, secondUserID)
			return err
		}); err != nil {
			t.Fatalf("insert second tenant membership: %v", err)
		}

		var (
			convHumanUnpaused    string
			convHumanAndPaused   string
			convInactiveHumPause string
			convInactiveHumActiv string
			convAIPaused         string
			convAIActive         string
			convNilPaused        string
			convNilActive        string
		)

		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			inb := seedFilterInbox(t, txCtx, fix.tenant.ID, "Main", models.InboxChannelLivechat, models.InboxCategoryGeneral)
			contact := seedFilterContact(t, txCtx, fix.tenant.ID, "Customer", nil, nil)
			activeHuman := seedFilterAgent(t, txCtx, fix.tenant.ID, models.AgentKindHuman, &fix.user.ID, "Active Human", true)
			inactiveHuman := seedFilterAgent(t, txCtx, fix.tenant.ID, models.AgentKindHuman, &secondUserID, "Inactive Human", false)
			activeAI := seedFilterAgent(t, txCtx, fix.tenant.ID, models.AgentKindAI, nil, "Active AI", true)

			convHumanUnpaused = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
				InboxID: inb.ID, ContactID: contact.ID, AssignedAgentID: &activeHuman.ID, AIPaused: false,
			}).UUID
			convHumanAndPaused = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
				InboxID: inb.ID, ContactID: contact.ID, AssignedAgentID: &activeHuman.ID, AIPaused: true,
			}).UUID
			convInactiveHumPause = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
				InboxID: inb.ID, ContactID: contact.ID, AssignedAgentID: &inactiveHuman.ID, AIPaused: true,
			}).UUID
			convInactiveHumActiv = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
				InboxID: inb.ID, ContactID: contact.ID, AssignedAgentID: &inactiveHuman.ID, AIPaused: false,
			}).UUID
			convAIPaused = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
				InboxID: inb.ID, ContactID: contact.ID, AssignedAgentID: &activeAI.ID, AIPaused: true,
			}).UUID
			convAIActive = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
				InboxID: inb.ID, ContactID: contact.ID, AssignedAgentID: &activeAI.ID, AIPaused: false,
			}).UUID
			convNilPaused = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
				InboxID: inb.ID, ContactID: contact.ID, AssignedAgentID: nil, AIPaused: true,
			}).UUID
			convNilActive = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
				InboxID: inb.ID, ContactID: contact.ID, AssignedAgentID: nil, AIPaused: false,
			}).UUID
			return nil
		}); err != nil {
			t.Fatalf("seed ai precedence fixture: %v", err)
		}

		gotHuman := queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{
			AIState: conversations.AIControlStateHuman,
		}, fix.user.ID)
		assertFilterUUIDSetEqual(t, "ai_state=human", gotHuman, []string{
			convHumanUnpaused,
			convHumanAndPaused,
		})

		gotPaused := queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{
			AIState: conversations.AIControlStateAIPaused,
		}, fix.user.ID)
		assertFilterUUIDSetEqual(t, "ai_state=ai_paused", gotPaused, []string{
			convInactiveHumPause,
			convAIPaused,
			convNilPaused,
		})

		gotActive := queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{
			AIState: conversations.AIControlStateAIActive,
		}, fix.user.ID)
		assertFilterUUIDSetEqual(t, "ai_state=ai_active", gotActive, []string{
			convInactiveHumActiv,
			convAIActive,
			convNilActive,
		})

		gotUnassigned := queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{
			Tab: conversations.ConversationTabUnassigned,
		}, fix.user.ID)
		assertFilterUUIDSetEqual(t, "tab=unassigned", gotUnassigned, []string{
			convInactiveHumPause,
			convAIPaused,
			convNilPaused,
			convNilActive,
		})
	})
}

func TestConversationFiltersQSearchEscapesWildcards(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedFilterTenantFixture(t, client, "q-escape")

	var (
		inbPrimaryUUID     string
		convPercentSubject string
		convPercentDecoy   string
		convUnderName      string
		convUnderDecoy     string
		convEmailEscaped   string
		convEmailDecoy     string
		convPhoneEscaped   string
		convPhoneDecoy     string
		convSlashSubject   string
		convSlashDecoy     string
		convOtherInboxHit  string
	)

	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		inbPrimary := seedFilterInbox(t, txCtx, fix.tenant.ID, "Primary", models.InboxChannelEmail, "support")
		inbSecondary := seedFilterInbox(t, txCtx, fix.tenant.ID, "Secondary", models.InboxChannelWhatsApp, "sales")
		inbPrimaryUUID = inbPrimary.UUID

		cPlain := seedFilterContact(t, txCtx, fix.tenant.ID, "Plain Contact", nil, nil)
		cUnder := seedFilterContact(t, txCtx, fix.tenant.ID, "vip_tier customer", nil, nil)
		cUnderDecoy := seedFilterContact(t, txCtx, fix.tenant.ID, "vipXtier customer", nil, nil)
		cEmail := seedFilterContact(t, txCtx, fix.tenant.ID, "Email Hit", filterStrPtr("ops_team%2026@example.test"), nil)
		cEmailDecoy := seedFilterContact(t, txCtx, fix.tenant.ID, "Email Decoy", filterStrPtr("opsXteam999@example.test"), nil)
		cPhone := seedFilterContact(t, txCtx, fix.tenant.ID, "Phone Hit", nil, filterStrPtr("+1_555%0100"))
		cPhoneDecoy := seedFilterContact(t, txCtx, fix.tenant.ID, "Phone Decoy", nil, filterStrPtr("+1X555990100"))

		convPercentSubject = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: cPlain.ID, Subject: filterStrPtr("100% refund request"),
		}).UUID
		convPercentDecoy = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: cPlain.ID, Subject: filterStrPtr("1000 refund request"),
		}).UUID
		convUnderName = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: cUnder.ID, Subject: filterStrPtr("General inquiry"),
		}).UUID
		convUnderDecoy = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: cUnderDecoy.ID, Subject: filterStrPtr("General inquiry"),
		}).UUID
		convEmailEscaped = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: cEmail.ID,
		}).UUID
		convEmailDecoy = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: cEmailDecoy.ID,
		}).UUID
		convPhoneEscaped = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: cPhone.ID,
		}).UUID
		convPhoneDecoy = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: cPhoneDecoy.ID,
		}).UUID
		convSlashSubject = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: cPlain.ID, Subject: filterStrPtr(`path\to\invoice`),
		}).UUID
		convSlashDecoy = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: cPlain.ID, Subject: filterStrPtr("pathtoinvoice"),
		}).UUID
		convOtherInboxHit = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbSecondary.ID, ContactID: cPlain.ID, Subject: filterStrPtr("100% refund other inbox"),
		}).UUID
		return nil
	}); err != nil {
		t.Fatalf("seed q escape fixture: %v", err)
	}

	_ = convPercentDecoy
	_ = convUnderDecoy
	_ = convEmailDecoy
	_ = convPhoneDecoy
	_ = convSlashDecoy

	assertFilterUUIDSetEqual(t, "literal % across inboxes",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Q: "100%"}, fix.user.ID),
		[]string{convPercentSubject, convOtherInboxHit},
	)
	assertFilterUUIDSetEqual(t, "literal % scoped to inbox_uuids (OR group integrity)",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{
			InboxUUIDs: []string{inbPrimaryUUID},
			Q:          "100%",
		}, fix.user.ID),
		[]string{convPercentSubject},
	)
	assertFilterUUIDSetEqual(t, "literal _ on contact name",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Q: "vip_tier"}, fix.user.ID),
		[]string{convUnderName},
	)
	assertFilterUUIDSetEqual(t, "case-insensitive literal _ and % on contact email",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Q: "OPS_TEAM%2026"}, fix.user.ID),
		[]string{convEmailEscaped},
	)
	assertFilterUUIDSetEqual(t, "literal _ and % on contact phone",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Q: "_555%"}, fix.user.ID),
		[]string{convPhoneEscaped},
	)
	assertFilterUUIDSetEqual(t, "literal backslash on subject",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Q: `path\to`}, fix.user.ID),
		[]string{convSlashSubject},
	)
}

func TestConversationFiltersQSearchMatchesMessageBody(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedFilterTenantFixture(t, client, "q-msg-body")
	otherTenant := seedFilterTenantFixture(t, client, "q-msg-body-other")

	var (
		inbPrimaryUUID     string
		convBodyPercent    string
		convBodyUnder      string
		convBodySlash      string
		convBodyOtherInbox string
		convBodyMultiHit   string
		otherConvUUID      string
	)

	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		inbPrimary := seedFilterInbox(t, txCtx, fix.tenant.ID, "Primary", models.InboxChannelEmail, "support")
		inbSecondary := seedFilterInbox(t, txCtx, fix.tenant.ID, "Secondary", models.InboxChannelWhatsApp, "sales")
		inbPrimaryUUID = inbPrimary.UUID

		contact := seedFilterContact(t, txCtx, fix.tenant.ID, "Plain Contact", filterStrPtr("plain@example.test"), filterStrPtr("+15550000000"))

		cPercent := seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: contact.ID, Subject: filterStrPtr("Unrelated subject A"),
		})
		convBodyPercent = cPercent.UUID
		seedFilterMessage(t, txCtx, fix.tenant.ID, cPercent.ID, "discount 100% applied")

		cPercentDecoy := seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: contact.ID, Subject: filterStrPtr("Unrelated subject B"),
		})
		seedFilterMessage(t, txCtx, fix.tenant.ID, cPercentDecoy.ID, "discount 1000 applied")

		cUnder := seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: contact.ID, Subject: filterStrPtr("Unrelated subject C"),
		})
		convBodyUnder = cUnder.UUID
		seedFilterMessage(t, txCtx, fix.tenant.ID, cUnder.ID, "tier vip_gold active")

		cUnderDecoy := seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: contact.ID, Subject: filterStrPtr("Unrelated subject D"),
		})
		seedFilterMessage(t, txCtx, fix.tenant.ID, cUnderDecoy.ID, "tier vipXgold active")

		cSlash := seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: contact.ID, Subject: filterStrPtr("Unrelated subject E"),
		})
		convBodySlash = cSlash.UUID
		seedFilterMessage(t, txCtx, fix.tenant.ID, cSlash.ID, `see folder C:\invoices\2026`)

		cSlashDecoy := seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: contact.ID, Subject: filterStrPtr("Unrelated subject F"),
		})
		seedFilterMessage(t, txCtx, fix.tenant.ID, cSlashDecoy.ID, "see folder C:invoices2026")

		cOtherInbox := seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbSecondary.ID, ContactID: contact.ID, Subject: filterStrPtr("Unrelated subject G"),
		})
		convBodyOtherInbox = cOtherInbox.UUID
		seedFilterMessage(t, txCtx, fix.tenant.ID, cOtherInbox.ID, "discount 100% other inbox")

		cMulti := seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inbPrimary.ID, ContactID: contact.ID, Subject: filterStrPtr("Unrelated subject H"),
		})
		convBodyMultiHit = cMulti.UUID
		seedFilterMessage(t, txCtx, fix.tenant.ID, cMulti.ID, "first multi_hit_token message")
		seedFilterMessage(t, txCtx, fix.tenant.ID, cMulti.ID, "second multi_hit_token message")

		return nil
	}); err != nil {
		t.Fatalf("seed message body fixture: %v", err)
	}

	if err := (services.TenantContext{}).WithTenantTx(ctx, otherTenant.tenant.ID, otherTenant.user.ID, func(txCtx context.Context) error {
		inb := seedFilterInbox(t, txCtx, otherTenant.tenant.ID, "Other Inbox", models.InboxChannelEmail, "support")
		contact := seedFilterContact(t, txCtx, otherTenant.tenant.ID, "Other Contact", nil, nil)
		conv := seedFilterConversation(t, txCtx, otherTenant.tenant.ID, filterConversationSpec{
			InboxID: inb.ID, ContactID: contact.ID, Subject: filterStrPtr("Other tenant subject"),
		})
		otherConvUUID = conv.UUID
		seedFilterMessage(t, txCtx, otherTenant.tenant.ID, conv.ID, "discount 100% and unique_cross_tenant_token")
		return nil
	}); err != nil {
		t.Fatalf("seed other tenant message body fixture: %v", err)
	}

	assertFilterUUIDSetEqual(t, "message body literal % across inboxes (tenant isolated)",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Q: "100%"}, fix.user.ID),
		[]string{convBodyPercent, convBodyOtherInbox},
	)
	assertFilterUUIDSetEqual(t, "message body literal % scoped to inbox_uuids",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{
			InboxUUIDs: []string{inbPrimaryUUID},
			Q:          "100%",
		}, fix.user.ID),
		[]string{convBodyPercent},
	)
	assertFilterUUIDSetEqual(t, "message body case-insensitive literal _",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Q: "VIP_GOLD"}, fix.user.ID),
		[]string{convBodyUnder},
	)
	assertFilterUUIDSetEqual(t, "message body literal backslash",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Q: `C:\invoices`}, fix.user.ID),
		[]string{convBodySlash},
	)
	assertFilterUUIDSetEqual(t, "cross-tenant message body not visible to primary tenant",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Q: "unique_cross_tenant_token"}, fix.user.ID),
		nil,
	)
	assertFilterUUIDSetEqual(t, "cross-tenant message body visible only to owning tenant",
		queryFilteredConversationUUIDs(t, ctx, otherTenant, conversations.ConversationFilters{Q: "unique_cross_tenant_token"}, otherTenant.user.ID),
		[]string{otherConvUUID},
	)
	assertFilterUUIDSetEqual(t, "multiple matching messages do not duplicate conversation",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Q: "multi_hit_token"}, fix.user.ID),
		[]string{convBodyMultiHit},
	)

	var multiCounts conversations.ConversationTabCountsProp
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		multiCounts, err = conversations.LoadConversationTabCounts(txCtx, fix.tenant.ID, fix.user.ID, conversations.ConversationFilters{Q: "multi_hit_token"})
		return err
	}); err != nil {
		t.Fatalf("LoadConversationTabCounts for multi_hit_token: %v", err)
	}
	wantMultiCounts := conversations.ConversationTabCountsProp{
		Open:       1,
		Unassigned: 1,
		Mine:       0,
		Closed:     0,
	}
	if multiCounts != wantMultiCounts {
		t.Errorf("multi_hit_token tab counts = %+v, want %+v", multiCounts, wantMultiCounts)
	}
}

func TestConversationFiltersWindowBoundaries(t *testing.T) {
	client := tests.New(t)
	baseNow := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	client.TravelTo(baseNow)

	ctx := client.Context()
	if gotNow := date.Now(ctx).UTC(); !gotNow.Equal(baseNow) {
		t.Fatalf("date.Now(ctx) = %s, want %s", gotNow, baseNow)
	}

	fix := seedFilterTenantFixture(t, client, "window-boundaries")

	var (
		convNull           string
		convPast           string
		convExactNow       string
		convJustInside     string
		convExactFourHours string
		convJustOutside    string
	)

	pastAt := baseNow.Add(-1 * time.Second)
	exactNowAt := baseNow
	justInsideAt := baseNow.Add(1 * time.Second)
	exactFourHoursAt := baseNow.Add(conversations.ConversationWindowExpiringThreshold)
	justOutsideAt := baseNow.Add(conversations.ConversationWindowExpiringThreshold + time.Second)

	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		inb := seedFilterInbox(t, txCtx, fix.tenant.ID, "WA", models.InboxChannelWhatsApp, "support")
		contact := seedFilterContact(t, txCtx, fix.tenant.ID, "Window Contact", nil, nil)

		convNull = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inb.ID, ContactID: contact.ID, MessagingWindowExpiresAt: nil,
		}).UUID
		convPast = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inb.ID, ContactID: contact.ID, MessagingWindowExpiresAt: &pastAt,
		}).UUID
		convExactNow = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inb.ID, ContactID: contact.ID, MessagingWindowExpiresAt: &exactNowAt,
		}).UUID
		convJustInside = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inb.ID, ContactID: contact.ID, MessagingWindowExpiresAt: &justInsideAt,
		}).UUID
		convExactFourHours = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inb.ID, ContactID: contact.ID, MessagingWindowExpiresAt: &exactFourHoursAt,
		}).UUID
		convJustOutside = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID: inb.ID, ContactID: contact.ID, MessagingWindowExpiresAt: &justOutsideAt,
		}).UUID
		return nil
	}); err != nil {
		t.Fatalf("seed window boundary fixture: %v", err)
	}

	_ = convNull

	// At baseNow: expiring is (baseNow, baseNow+4h], expired is <= baseNow.
	assertFilterUUIDSetEqual(t, "t0 expiring",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Window: conversations.ConversationWindowExpiring}, fix.user.ID),
		[]string{convJustInside, convExactFourHours},
	)
	assertFilterUUIDSetEqual(t, "t0 expired",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Window: conversations.ConversationWindowExpired}, fix.user.ID),
		[]string{convPast, convExactNow},
	)

	// Travel +1s via fake clock: convJustInside hits <= now (expired),
	// while convJustOutside enters <= now+4h (expiring).
	client.Travel(1 * time.Second)
	assertFilterUUIDSetEqual(t, "t0+1s expiring",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Window: conversations.ConversationWindowExpiring}, fix.user.ID),
		[]string{convExactFourHours, convJustOutside},
	)
	assertFilterUUIDSetEqual(t, "t0+1s expired",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Window: conversations.ConversationWindowExpired}, fix.user.ID),
		[]string{convPast, convExactNow, convJustInside},
	)

	// Travel +4h via fake clock: all 5 timestamped conversations are now expired.
	client.Travel(conversations.ConversationWindowExpiringThreshold)
	assertFilterUUIDSetEqual(t, "t0+4h1s expiring",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Window: conversations.ConversationWindowExpiring}, fix.user.ID),
		nil,
	)
	assertFilterUUIDSetEqual(t, "t0+4h1s expired",
		queryFilteredConversationUUIDs(t, ctx, fix, conversations.ConversationFilters{Window: conversations.ConversationWindowExpired}, fix.user.ID),
		[]string{convPast, convExactNow, convJustInside, convExactFourHours, convJustOutside},
	)
}

func TestConversationFiltersCombinedPredicatesAndTabCounts(t *testing.T) {
	client := tests.New(t)
	frozenNow := time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC)
	client.TravelTo(frozenNow)

	ctx := client.Context()
	fix := seedFilterTenantFixture(t, client, "combined")
	otherTenant := seedFilterTenantFixture(t, client, "combined-other")

	var (
		inbWASupportUUID  string
		inbEmailSupportID string
		humanAgentUUID    string

		convTargetOpenMine string
		convTargetPaused   string
		convTargetClosed   string
	)

	expiringAt := frozenNow.Add(2 * time.Hour)
	expiredAt := frozenNow.Add(-15 * time.Minute)

	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		inbWASupport := seedFilterInbox(t, txCtx, fix.tenant.ID, "WA Support", models.InboxChannelWhatsApp, "support")
		inbEmailSupport := seedFilterInbox(t, txCtx, fix.tenant.ID, "Email Support", models.InboxChannelEmail, "support")
		inbWASales := seedFilterInbox(t, txCtx, fix.tenant.ID, "WA Sales", models.InboxChannelWhatsApp, "sales")
		inbWASupportUUID = inbWASupport.UUID
		inbEmailSupportID = inbEmailSupport.UUID

		humanAgent := seedFilterAgent(t, txCtx, fix.tenant.ID, models.AgentKindHuman, &fix.user.ID, "Human Agent", true)
		aiAgent := seedFilterAgent(t, txCtx, fix.tenant.ID, models.AgentKindAI, nil, "AI Agent", true)
		humanAgentUUID = humanAgent.UUID

		matchContact := seedFilterContact(t, txCtx, fix.tenant.ID, "VIP_100% Buyer", filterStrPtr("vip_100%@example.test"), nil)
		otherContact := seedFilterContact(t, txCtx, fix.tenant.ID, "Regular Buyer", filterStrPtr("regular@example.test"), nil)

		// Matches base scope: WA or Email + category=support + q=VIP_100% + expiring window.
		convTargetOpenMine = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID:                  inbWASupport.ID,
			ContactID:                matchContact.ID,
			AssignedAgentID:          &humanAgent.ID,
			Status:                   models.ConversationStatusOpen,
			Subject:                  filterStrPtr("Order VIP_100%"),
			MessagingWindowExpiresAt: &expiringAt,
			AIPaused:                 true, // human agent wins over ai_paused
		}).UUID

		// Same base scope, unassigned + ai_paused.
		convTargetPaused = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID:                  inbEmailSupport.ID,
			ContactID:                matchContact.ID,
			AssignedAgentID:          &aiAgent.ID,
			Status:                   models.ConversationStatusOpen,
			Subject:                  filterStrPtr("Billing VIP_100%"),
			MessagingWindowExpiresAt: &expiringAt,
			AIPaused:                 true,
		}).UUID

		// Same base scope, resolved (counts under closed tab).
		convTargetClosed = seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID:                  inbWASupport.ID,
			ContactID:                matchContact.ID,
			AssignedAgentID:          &humanAgent.ID,
			Status:                   models.ConversationStatusResolved,
			Subject:                  filterStrPtr("Resolved VIP_100%"),
			MessagingWindowExpiresAt: &expiringAt,
		}).UUID

		// Excluded by category=sales.
		seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID:                  inbWASales.ID,
			ContactID:                matchContact.ID,
			AssignedAgentID:          &humanAgent.ID,
			Status:                   models.ConversationStatusOpen,
			MessagingWindowExpiresAt: &expiringAt,
		})

		// Excluded by window (expired, not expiring).
		seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID:                  inbWASupport.ID,
			ContactID:                matchContact.ID,
			AssignedAgentID:          &humanAgent.ID,
			Status:                   models.ConversationStatusOpen,
			MessagingWindowExpiresAt: &expiredAt,
		})

		// Excluded by q.
		seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID:                  inbWASupport.ID,
			ContactID:                otherContact.ID,
			AssignedAgentID:          &humanAgent.ID,
			Status:                   models.ConversationStatusOpen,
			Subject:                  filterStrPtr("VIPX1000"),
			MessagingWindowExpiresAt: &expiringAt,
		})

		return nil
	}); err != nil {
		t.Fatalf("seed combined fixture: %v", err)
	}

	// Seed an identical conversation in another tenant to verify isolation.
	if err := (services.TenantContext{}).WithTenantTx(ctx, otherTenant.tenant.ID, otherTenant.user.ID, func(txCtx context.Context) error {
		inb := seedFilterInbox(t, txCtx, otherTenant.tenant.ID, "Other WA", models.InboxChannelWhatsApp, "support")
		contact := seedFilterContact(t, txCtx, otherTenant.tenant.ID, "VIP_100% Other", nil, nil)
		seedFilterConversation(t, txCtx, otherTenant.tenant.ID, filterConversationSpec{
			InboxID:                  inb.ID,
			ContactID:                contact.ID,
			Status:                   models.ConversationStatusOpen,
			Subject:                  filterStrPtr("VIP_100%"),
			MessagingWindowExpiresAt: &expiringAt,
		})
		return nil
	}); err != nil {
		t.Fatalf("seed other tenant fixture: %v", err)
	}

	baseFilters := conversations.ConversationFilters{
		InboxUUIDs: []string{inbWASupportUUID, inbEmailSupportID},
		Channels:   []string{models.InboxChannelWhatsApp, models.InboxChannelEmail},
		Category:   "support",
		Window:     conversations.ConversationWindowExpiring,
		Q:          "VIP_100%",
		Tab:        conversations.ConversationTabMine,
	}

	// LoadConversationTabCounts computes counts across all tabs over the base
	// filtered scope, ignoring filters.Tab.
	var counts conversations.ConversationTabCountsProp
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		counts, err = conversations.LoadConversationTabCounts(txCtx, fix.tenant.ID, fix.user.ID, baseFilters)
		return err
	}); err != nil {
		t.Fatalf("LoadConversationTabCounts: %v", err)
	}

	wantCounts := conversations.ConversationTabCountsProp{
		Open:       2,
		Unassigned: 1,
		Mine:       1,
		Closed:     1,
	}
	if counts != wantCounts {
		t.Errorf("tab counts = %+v, want %+v", counts, wantCounts)
	}

	// ApplyConversationFilters additionally applies filters.Tab=mine.
	gotMine := queryFilteredConversationUUIDs(t, ctx, fix, baseFilters, fix.user.ID)
	assertFilterUUIDSetEqual(t, "combined mine", gotMine, []string{convTargetOpenMine})

	// Combine with ai_state=human and assigned_agent_uuid and tab=closed.
	closedHumanFilters := baseFilters
	closedHumanFilters.Tab = conversations.ConversationTabClosed
	closedHumanFilters.AIState = conversations.AIControlStateHuman
	closedHumanFilters.AssignedAgentUUID = &humanAgentUUID
	closedHumanFilters.Status = models.ConversationStatusResolved
	gotClosedHuman := queryFilteredConversationUUIDs(t, ctx, fix, closedHumanFilters, fix.user.ID)
	assertFilterUUIDSetEqual(t, "combined closed human", gotClosedHuman, []string{convTargetClosed})

	// Combine with ai_state=ai_paused and tab=unassigned.
	pausedUnassignedFilters := baseFilters
	pausedUnassignedFilters.Tab = conversations.ConversationTabUnassigned
	pausedUnassignedFilters.AIState = conversations.AIControlStateAIPaused
	gotPausedUnassigned := queryFilteredConversationUUIDs(t, ctx, fix, pausedUnassignedFilters, fix.user.ID)
	assertFilterUUIDSetEqual(t, "combined unassigned ai_paused", gotPausedUnassigned, []string{convTargetPaused})

	// Zero currentUserID suppresses mine results and mine_count.
	gotNoUserMine := queryFilteredConversationUUIDs(t, ctx, fix, baseFilters, 0)
	assertFilterUUIDSetEqual(t, "mine with zero currentUserID", gotNoUserMine, nil)

	var noUserCounts conversations.ConversationTabCountsProp
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		noUserCounts, err = conversations.LoadConversationTabCounts(txCtx, fix.tenant.ID, 0, baseFilters)
		return err
	}); err != nil {
		t.Fatalf("LoadConversationTabCounts(currentUserID=0): %v", err)
	}
	if noUserCounts.Mine != 0 {
		t.Errorf("Mine count for currentUserID=0 = %d, want 0", noUserCounts.Mine)
	}
}

func loadStatusCountsForTest(
	t *testing.T,
	ctx context.Context,
	fix filterTestFixture,
	filters conversations.ConversationFilters,
) conversations.ConversationStatusCountsProp {
	t.Helper()

	var counts conversations.ConversationStatusCountsProp
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		counts, err = conversations.LoadConversationStatusCounts(txCtx, fix.tenant.ID, filters)
		return err
	}); err != nil {
		t.Fatalf("LoadConversationStatusCounts: %v", err)
	}
	return counts
}

func loadTabCountsForTest(
	t *testing.T,
	ctx context.Context,
	fix filterTestFixture,
	filters conversations.ConversationFilters,
) conversations.ConversationTabCountsProp {
	t.Helper()

	var counts conversations.ConversationTabCountsProp
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		var err error
		counts, err = conversations.LoadConversationTabCounts(txCtx, fix.tenant.ID, fix.user.ID, filters)
		return err
	}); err != nil {
		t.Fatalf("LoadConversationTabCounts: %v", err)
	}
	return counts
}

func TestLoadConversationStatusCountsMixedStatuses(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedFilterTenantFixture(t, client, "status-counts-mixed")

	var inbox models.Inbox
	var contact models.Contact
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		inbox = seedFilterInbox(t, txCtx, fix.tenant.ID, "WhatsApp Mixed", models.InboxChannelWhatsApp, "sales")
		contact = seedFilterContact(t, txCtx, fix.tenant.ID, "Mixed Contact", nil, nil)
		for _, status := range []string{
			models.ConversationStatusOpen,
			models.ConversationStatusOpen,
			models.ConversationStatusOpen,
			models.ConversationStatusAbandoned,
			models.ConversationStatusAbandoned,
			models.ConversationStatusResolved,
		} {
			seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
				InboxID:   inbox.ID,
				ContactID: contact.ID,
				Status:    status,
			})
		}
		return nil
	}); err != nil {
		t.Fatalf("seed status counts fixture: %v", err)
	}

	counts := loadStatusCountsForTest(t, ctx, fix, conversations.ConversationFilters{})

	if counts.Open != 3 {
		t.Errorf("Open = %d, want 3", counts.Open)
	}
	if counts.Abandoned != 2 {
		t.Errorf("Abandoned = %d, want 2", counts.Abandoned)
	}
	if counts.Resolved != 1 {
		t.Errorf("Resolved = %d, want 1", counts.Resolved)
	}
}

func TestLoadConversationStatusCountsAppliesBaseFiltersAndExcludesTab(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedFilterTenantFixture(t, client, "status-counts-base")

	var inbox models.Inbox
	var otherInbox models.Inbox
	var contact models.Contact
	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		inbox = seedFilterInbox(t, txCtx, fix.tenant.ID, "WhatsApp Base", models.InboxChannelWhatsApp, "sales")
		otherInbox = seedFilterInbox(t, txCtx, fix.tenant.ID, "Instagram Base", models.InboxChannelMeta, "support")
		contact = seedFilterContact(t, txCtx, fix.tenant.ID, "Base Contact", nil, nil)
		for _, status := range []string{
			models.ConversationStatusOpen,
			models.ConversationStatusOpen,
			models.ConversationStatusAbandoned,
		} {
			seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
				InboxID:   inbox.ID,
				ContactID: contact.ID,
				Status:    status,
			})
		}
		seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
			InboxID:   otherInbox.ID,
			ContactID: contact.ID,
			Status:    models.ConversationStatusResolved,
		})
		return nil
	}); err != nil {
		t.Fatalf("seed status counts base fixture: %v", err)
	}

	baseFilters := conversations.ConversationFilters{InboxUUIDs: []string{inbox.UUID}}
	counts := loadStatusCountsForTest(t, ctx, fix, baseFilters)
	if counts.Open != 2 || counts.Abandoned != 1 || counts.Resolved != 0 {
		t.Errorf("base-scoped counts = %+v, want open=2 abandoned=1 resolved=0", counts)
	}

	// Adding a tab must not change the status counts: tab is excluded from the base scope.
	tabbedFilters := baseFilters
	tabbedFilters.Tab = conversations.ConversationTabClosed
	tabbedCounts := loadStatusCountsForTest(t, ctx, fix, tabbedFilters)
	if tabbedCounts != counts {
		t.Errorf("counts with tab=closed = %+v, want %+v (tab must not affect status counts)", tabbedCounts, counts)
	}
}

func TestLoadConversationStatusCountsIsTenantIsolatedUnderRLS(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fixA := seedFilterTenantFixture(t, client, "status-counts-tenant-a")
	fixB := seedFilterTenantFixture(t, client, "status-counts-tenant-b")

	if err := (services.TenantContext{}).WithTenantTx(ctx, fixA.tenant.ID, fixA.user.ID, func(txCtx context.Context) error {
		inbox := seedFilterInbox(t, txCtx, fixA.tenant.ID, "Tenant A Inbox", models.InboxChannelWhatsApp, "sales")
		contact := seedFilterContact(t, txCtx, fixA.tenant.ID, "Tenant A Contact", nil, nil)
		seedFilterConversation(t, txCtx, fixA.tenant.ID, filterConversationSpec{
			InboxID:   inbox.ID,
			ContactID: contact.ID,
			Status:    models.ConversationStatusOpen,
		})
		return nil
	}); err != nil {
		t.Fatalf("seed tenant A conversations: %v", err)
	}

	if err := (services.TenantContext{}).WithTenantTx(ctx, fixB.tenant.ID, fixB.user.ID, func(txCtx context.Context) error {
		inbox := seedFilterInbox(t, txCtx, fixB.tenant.ID, "Tenant B Inbox", models.InboxChannelWhatsApp, "sales")
		contact := seedFilterContact(t, txCtx, fixB.tenant.ID, "Tenant B Contact", nil, nil)
		for _, status := range []string{
			models.ConversationStatusAbandoned,
			models.ConversationStatusResolved,
			models.ConversationStatusResolved,
		} {
			seedFilterConversation(t, txCtx, fixB.tenant.ID, filterConversationSpec{
				InboxID:   inbox.ID,
				ContactID: contact.ID,
				Status:    status,
			})
		}
		return nil
	}); err != nil {
		t.Fatalf("seed tenant B conversations: %v", err)
	}

	countsA := loadStatusCountsForTest(t, ctx, fixA, conversations.ConversationFilters{})
	if countsA.Open != 1 || countsA.Abandoned != 0 || countsA.Resolved != 0 {
		t.Errorf("tenant A counts = %+v, want open=1 abandoned=0 resolved=0 (must not see tenant B)", countsA)
	}

	countsB := loadStatusCountsForTest(t, ctx, fixB, conversations.ConversationFilters{})
	if countsB.Open != 0 || countsB.Abandoned != 1 || countsB.Resolved != 2 {
		t.Errorf("tenant B counts = %+v, want open=0 abandoned=1 resolved=2", countsB)
	}
}

func TestLoadConversationStatusCountsReturnsZerosForEmptyTenant(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedFilterTenantFixture(t, client, "status-counts-empty")

	counts := loadStatusCountsForTest(t, ctx, fix, conversations.ConversationFilters{})
	want := conversations.ConversationStatusCountsProp{Open: 0, Abandoned: 0, Resolved: 0}
	if counts != want {
		t.Errorf("empty tenant counts = %+v, want %+v", counts, want)
	}
}

func TestLoadConversationStatusCountsOpenMatchesTabCounts(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedFilterTenantFixture(t, client, "status-counts-coherence")

	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		inbox := seedFilterInbox(t, txCtx, fix.tenant.ID, "Coherence Inbox", models.InboxChannelWhatsApp, "sales")
		contact := seedFilterContact(t, txCtx, fix.tenant.ID, "Coherence Contact", nil, nil)
		for _, status := range []string{
			models.ConversationStatusOpen,
			models.ConversationStatusOpen,
			models.ConversationStatusAbandoned,
			models.ConversationStatusResolved,
		} {
			seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
				InboxID:   inbox.ID,
				ContactID: contact.ID,
				Status:    status,
			})
		}
		return nil
	}); err != nil {
		t.Fatalf("seed coherence fixture: %v", err)
	}

	statusCounts := loadStatusCountsForTest(t, ctx, fix, conversations.ConversationFilters{})
	tabCounts := loadTabCountsForTest(t, ctx, fix, conversations.ConversationFilters{})

	if statusCounts.Open != tabCounts.Open {
		t.Errorf("status_counts.open = %d, tab_counts.open = %d, want equal", statusCounts.Open, tabCounts.Open)
	}
	if statusCounts.Abandoned+statusCounts.Resolved != tabCounts.Closed {
		t.Errorf(
			"status_counts.abandoned+resolved = %d, tab_counts.closed = %d, want equal",
			statusCounts.Abandoned+statusCounts.Resolved,
			tabCounts.Closed,
		)
	}
}

func TestLoadConversationStatusCountsHonorStatusFilterCoherence(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedFilterTenantFixture(t, client, "status-counts-status-filter")

	if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		inbox := seedFilterInbox(t, txCtx, fix.tenant.ID, "Status Filter Inbox", models.InboxChannelWhatsApp, "sales")
		contact := seedFilterContact(t, txCtx, fix.tenant.ID, "Status Filter Contact", nil, nil)
		for _, status := range []string{
			models.ConversationStatusOpen,
			models.ConversationStatusAbandoned,
			models.ConversationStatusAbandoned,
		} {
			seedFilterConversation(t, txCtx, fix.tenant.ID, filterConversationSpec{
				InboxID:   inbox.ID,
				ContactID: contact.ID,
				Status:    status,
			})
		}
		return nil
	}); err != nil {
		t.Fatalf("seed status filter fixture: %v", err)
	}

	// filters.Status is part of the shared base scope, so an abandoned status
	// filter collapses both open counters to zero while abandoned stays positive.
	filters := conversations.ConversationFilters{Status: models.ConversationStatusAbandoned}
	statusCounts := loadStatusCountsForTest(t, ctx, fix, filters)
	tabCounts := loadTabCountsForTest(t, ctx, fix, filters)

	if statusCounts.Open != 0 || tabCounts.Open != 0 {
		t.Errorf(
			"with status=abandoned: status_counts.open = %d, tab_counts.open = %d, want both 0",
			statusCounts.Open,
			tabCounts.Open,
		)
	}
	if statusCounts.Open != tabCounts.Open {
		t.Errorf("status_counts.open = %d, tab_counts.open = %d, want equal", statusCounts.Open, tabCounts.Open)
	}
	if statusCounts.Abandoned <= 0 {
		t.Errorf("status_counts.abandoned = %d, want > 0", statusCounts.Abandoned)
	}
}
