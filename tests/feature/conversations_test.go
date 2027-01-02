package feature_test

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"go.laravel.com/broadcast"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/conversation"
	"app/inbox"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

type conversationsInertiaPayload struct {
	Component string         `json:"component"`
	Props     map[string]any `json:"props"`
}

func newConversationsTestClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": crypt.GenerateKey(crypt.AES256CBC),
	}))
}

func grantConversationRuntimePrivileges(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT ON users, tenants, tenant_users, inboxes, contacts, agents, conversations, messages TO krm_app",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute (%s): %v", stmt, err)
		}
	}
}

func assertNoForbiddenSerializationKeys(t *testing.T, value any, path string) {
	t.Helper()

	forbidden := map[string]bool{
		"id":                true,
		"tenant_id":         true,
		"inbox_id":          true,
		"contact_id":        true,
		"assigned_agent_id": true,
		"sender_agent_id":   true,
		"agent_id":          true,
		"user_id":           true,
		"encrypted_config":  true,
		"webhook_secret":    true,
	}

	switch typed := value.(type) {
	case map[string]any:
		for key, nested := range typed {
			if forbidden[key] {
				t.Fatalf("forbidden internal/secret key %q exposed at %s", key, path)
			}
			assertNoForbiddenSerializationKeys(t, nested, path+"."+key)
		}
	case []any:
		for idx, item := range typed {
			assertNoForbiddenSerializationKeys(t, item, fmt.Sprintf("%s[%d]", path, idx))
		}
	}
}

func TestConversationsRoutesRequireAuthAndActiveTenant(t *testing.T) {
	client := newConversationsTestClient(t)

	client.WithoutRedirects().Get("/conversations").AssertRedirect("/login")
	client.WithoutRedirects().Get("/conversations/00000000-0000-4000-8000-000000000001").AssertRedirect("/login")

	user := seedDashboardUser(t, client, "No Tenant Conv User", "no-tenant-conv@example.test")
	client.WithoutRedirects().ActingAs(&user).Get("/conversations").AssertRedirect("/login")
	client.WithoutRedirects().ActingAs(&user).Get("/conversations/00000000-0000-4000-8000-000000000001").AssertRedirect("/login")

	ctx := client.Context()
	otherUser := seedDashboardUser(t, client, "Other Conv User", "other-conv@example.test")
	inactiveTenant := seedDashboardTenant(t, ctx, "Inactive Conv", "inactive-conv-t", "#111111", "#222222", nil, false)
	otherTenant := seedDashboardTenant(t, ctx, "Other Conv", "other-conv-t", "#333333", "#444444", nil, true)
	seedDashboardMembership(t, ctx, inactiveTenant.ID, user.ID, "agent", "online", nil)
	seedDashboardMembership(t, ctx, otherTenant.ID, otherUser.ID, "agent", "online", nil)

	for _, forbiddenTenantID := range []int64{inactiveTenant.ID, otherTenant.ID} {
		client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: forbiddenTenantID}).
			Get("/conversations").
			AssertRedirect("/login")

		client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: forbiddenTenantID}).
			Get("/conversations/00000000-0000-4000-8000-000000000001").
			AssertRedirect("/login")
	}
}

func TestConversationsIndexListsHistoryIncludingSoftDeletedInboxesAndFilters(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Alice Agent", "conv-list-alice@example.test")
	otherUser := seedDashboardUser(t, client, "Bob Foreign", "conv-list-bob@example.test")

	tenant1 := seedDashboardTenant(t, ctx, "KOIOSOFT", "conv-t1", "#0f172a", "#38bdf8", nil, true)
	tenant2 := seedDashboardTenant(t, ctx, "Foreign Co", "conv-t2", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant1.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, tenant2.ID, otherUser.ID, "admin", "online", nil)

	var (
		humanAgentUUID string
		aiAgentUUID    string
		conv1UUID      string
		conv2UUID      string
		conv3UUID      string
		tc             services.TenantContext
	)

	now := time.Now().UTC().Truncate(time.Second)
	tOlder := now.Add(-2 * time.Hour)
	tNewer := now.Add(-1 * time.Hour)

	if err := tc.WithTenantTx(ctx, tenant1.ID, user.ID, func(txCtx context.Context) error {
		humanAgent := models.Agent{
			TenantID:    tenant1.ID,
			UUID:        "00000000-0000-4000-8000-000000000101",
			Kind:        models.AgentKindHuman,
			UserID:      &user.ID,
			DisplayName: user.Name,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &humanAgent); err != nil {
			return err
		}
		humanAgentUUID = humanAgent.UUID

		aiAgent := models.Agent{
			TenantID:    tenant1.ID,
			UUID:        "00000000-0000-4000-8000-000000000102",
			Kind:        models.AgentKindAI,
			DisplayName: "JEV Assistant",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return err
		}
		aiAgentUUID = aiAgent.UUID

		activeInbox := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000000201",
			Name:     "Support Email",
			Channel:  models.InboxChannelEmail,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &activeInbox, inbox.Config{"smtp_pass": "secret-active-pass"}); err != nil {
			return err
		}

		deletedInbox := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000000202",
			Name:     "Legacy Billing WhatsApp",
			Channel:  models.InboxChannelWhatsApp,
			Category: "billing",
		}
		if _, err := inbox.Create(txCtx, &deletedInbox, inbox.Config{"token": "secret-deleted-token"}); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "UPDATE inboxes SET deleted_at = NOW(), is_active = FALSE WHERE id = ?", deletedInbox.ID); err != nil {
			return err
		}

		email := "customer1@example.test"
		phone := "+5215550001111"
		extID := "ext-cust-1"
		contact1 := models.Contact{
			TenantID:   tenant1.ID,
			UUID:       "00000000-0000-4000-8000-000000000301",
			Name:       "Carla Customer",
			Email:      &email,
			Phone:      &phone,
			ExternalID: &extID,
		}
		if err := model.Create(txCtx, &contact1); err != nil {
			return err
		}

		contact2Email := "customer2@example.test"
		contact2 := models.Contact{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000000302",
			Name:     "Diego Billing",
			Email:    &contact2Email,
		}
		if err := model.Create(txCtx, &contact2); err != nil {
			return err
		}

		subj1 := "Need help with order"
		conv1 := models.Conversation{
			TenantID:        tenant1.ID,
			UUID:            "00000000-0000-4000-8000-000000000401",
			InboxID:         activeInbox.ID,
			ContactID:       contact1.ID,
			AssignedAgentID: &humanAgent.ID,
			Status:          models.ConversationStatusOpen,
			Subject:         &subj1,
			LastMessageAt:   &tNewer,
		}
		if err := model.Create(txCtx, &conv1); err != nil {
			return err
		}
		conv1UUID = conv1.UUID

		subj2 := "Old invoice question"
		conv2 := models.Conversation{
			TenantID:        tenant1.ID,
			UUID:            "00000000-0000-4000-8000-000000000402",
			InboxID:         deletedInbox.ID,
			ContactID:       contact2.ID,
			AssignedAgentID: &aiAgent.ID,
			Status:          models.ConversationStatusResolved,
			Subject:         &subj2,
			LastMessageAt:   &tOlder,
		}
		if err := model.Create(txCtx, &conv2); err != nil {
			return err
		}
		conv2UUID = conv2.UUID

		// Unassigned conversation with nil last_message_at.
		conv3 := models.Conversation{
			TenantID:  tenant1.ID,
			UUID:      "00000000-0000-4000-8000-000000000403",
			InboxID:   activeInbox.ID,
			ContactID: contact1.ID,
			Status:    models.ConversationStatusAbandoned,
		}
		if err := model.Create(txCtx, &conv3); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "UPDATE conversations SET created_at = ? WHERE id = ?", tOlder.Add(-time.Hour), conv3.ID); err != nil {
			return err
		}
		conv3UUID = conv3.UUID

		return nil
	}); err != nil {
		t.Fatalf("seed tenant1 conversations: %v", err)
	}

	if err := tc.WithTenantTx(ctx, tenant2.ID, otherUser.ID, func(txCtx context.Context) error {
		foreignInbox := models.Inbox{
			TenantID: tenant2.ID,
			UUID:     "00000000-0000-4000-8000-000000000901",
			Name:     "Foreign Inbox",
			Channel:  models.InboxChannelLivechat,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &foreignInbox, inbox.Config{"widget_secret": "secret-foreign-widget"}); err != nil {
			return err
		}
		foreignContact := models.Contact{
			TenantID: tenant2.ID,
			UUID:     "00000000-0000-4000-8000-000000000902",
			Name:     "Foreign Contact",
		}
		if err := model.Create(txCtx, &foreignContact); err != nil {
			return err
		}
		foreignConv := models.Conversation{
			TenantID:  tenant2.ID,
			UUID:      "00000000-0000-4000-8000-000000000903",
			InboxID:   foreignInbox.ID,
			ContactID: foreignContact.ID,
			Status:    models.ConversationStatusOpen,
		}
		return model.Create(txCtx, &foreignConv)
	}); err != nil {
		t.Fatalf("seed tenant2 conversation: %v", err)
	}

	grantConversationRuntimePrivileges(t, ctx)

	authed := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant1.ID})

	res := authed.Get("/conversations").
		AssertOK().
		AssertHeader("X-Inertia", "true").
		AssertJSONPath("component", "Conversations/Index")

	for _, secret := range []string{"secret-active-pass", "secret-deleted-token", "secret-foreign-widget", "Foreign Contact", "Foreign Inbox"} {
		if strings.Contains(res.Body, secret) {
			t.Fatalf("response leaked forbidden value %q: %s", secret, res.Body)
		}
	}

	var payload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}

	if payload.Props["selected_conversation"] != nil {
		t.Fatalf("expected selected_conversation = null on GET /conversations, got %#v", payload.Props["selected_conversation"])
	}

	filters, ok := payload.Props["filters"].(map[string]any)
	if !ok {
		t.Fatalf("expected filters object prop, got %T", payload.Props["filters"])
	}
	if filters["category"] != "" || filters["status"] != "" || filters["assigned_agent_uuid"] != nil {
		t.Fatalf("unexpected default filters: %#v", filters)
	}

	convsPage, ok := payload.Props["conversations"].(map[string]any)
	if !ok {
		t.Fatalf("expected conversations paginator map, got %T", payload.Props["conversations"])
	}
	items, ok := convsPage["data"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("expected 3 conversations (including soft-deleted inbox history), got %#v", convsPage["data"])
	}

	assertNoForbiddenSerializationKeys(t, convsPage["data"], "conversations.data")

	// Verify order: conv1 (tNewer), conv2 (tOlder, soft-deleted inbox), conv3 (nil last_message_at).
	first := items[0].(map[string]any)
	second := items[1].(map[string]any)
	third := items[2].(map[string]any)

	if first["uuid"] != conv1UUID || second["uuid"] != conv2UUID || third["uuid"] != conv3UUID {
		t.Fatalf("unexpected ordering: got [%v, %v, %v], want [%s, %s, %s]",
			first["uuid"], second["uuid"], third["uuid"], conv1UUID, conv2UUID, conv3UUID)
	}

	// Verify public contact & agent & soft-deleted inbox fields.
	firstContact := first["contact"].(map[string]any)
	if firstContact["name"] != "Carla Customer" || firstContact["email"] != "customer1@example.test" ||
		firstContact["phone"] != "+5215550001111" || firstContact["external_id"] != "ext-cust-1" {
		t.Fatalf("unexpected public contact serialization: %#v", firstContact)
	}
	firstAgent := first["assigned_agent"].(map[string]any)
	if firstAgent["uuid"] != humanAgentUUID || firstAgent["kind"] != models.AgentKindHuman {
		t.Fatalf("unexpected human assigned_agent: %#v", firstAgent)
	}

	secondInbox := second["inbox"].(map[string]any)
	if secondInbox["name"] != "Legacy Billing WhatsApp" || secondInbox["deleted_at"] == nil {
		t.Fatalf("expected soft-deleted inbox metadata on historical conversation, got %#v", secondInbox)
	}
	secondAgent := second["assigned_agent"].(map[string]any)
	if secondAgent["uuid"] != aiAgentUUID || secondAgent["kind"] != models.AgentKindAI {
		t.Fatalf("unexpected AI assigned_agent: %#v", secondAgent)
	}

	if third["assigned_agent"] != nil {
		t.Fatalf("expected unassigned conversation assigned_agent to be null, got %#v", third["assigned_agent"])
	}

	inboxesProp, ok := payload.Props["inboxes"].([]any)
	if !ok || len(inboxesProp) != 1 {
		t.Fatalf("expected 1 active inbox in inboxes prop, got %#v", payload.Props["inboxes"])
	}
	activeInboxProp := inboxesProp[0].(map[string]any)
	if openCount, exists := activeInboxProp["open_count"]; !exists || openCount != float64(1) {
		t.Fatalf("expected active inbox open_count = 1, got %#v (exists=%v)", openCount, exists)
	}

	// Filter by category=billing returns historical conversation from soft-deleted inbox.
	byCategory := authed.Get("/conversations?category=billing").AssertOK()
	var catPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(byCategory.Body), &catPayload); err != nil {
		t.Fatalf("unmarshal category payload: %v", err)
	}
	catData := catPayload.Props["conversations"].(map[string]any)["data"].([]any)
	if len(catData) != 1 || catData[0].(map[string]any)["uuid"] != conv2UUID {
		t.Fatalf("expected conv2 for category=billing, got %#v", catData)
	}
	if catPayload.Props["filters"].(map[string]any)["category"] != "billing" {
		t.Fatalf("expected filters.category='billing', got %#v", catPayload.Props["filters"])
	}

	// Filter by status=abandoned returns conv3.
	byStatus := authed.Get("/conversations?status=abandoned").AssertOK()
	var statusPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(byStatus.Body), &statusPayload); err != nil {
		t.Fatalf("unmarshal status payload: %v", err)
	}
	statusData := statusPayload.Props["conversations"].(map[string]any)["data"].([]any)
	if len(statusData) != 1 || statusData[0].(map[string]any)["uuid"] != conv3UUID {
		t.Fatalf("expected conv3 for status=abandoned, got %#v", statusData)
	}

	// Filter by optional assigned_agent_uuid returns conv1.
	byAgent := authed.Get("/conversations?assigned_agent_uuid=" + url.QueryEscape(humanAgentUUID)).AssertOK()
	var agentPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(byAgent.Body), &agentPayload); err != nil {
		t.Fatalf("unmarshal agent payload: %v", err)
	}
	agentData := agentPayload.Props["conversations"].(map[string]any)["data"].([]any)
	if len(agentData) != 1 || agentData[0].(map[string]any)["uuid"] != conv1UUID {
		t.Fatalf("expected conv1 for assigned_agent_uuid=%s, got %#v", humanAgentUUID, agentData)
	}
	if agentPayload.Props["filters"].(map[string]any)["assigned_agent_uuid"] != humanAgentUUID {
		t.Fatalf("expected filters.assigned_agent_uuid=%s, got %#v", humanAgentUUID, agentPayload.Props["filters"])
	}

	// Invalid optional query filters are leniently ignored without failing.
	invalidFilters := authed.Get("/conversations?status=bogus&assigned_agent_uuid=not-a-uuid").AssertOK()
	var invalidPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(invalidFilters.Body), &invalidPayload); err != nil {
		t.Fatalf("unmarshal invalid filter payload: %v", err)
	}
	invalidData := invalidPayload.Props["conversations"].(map[string]any)["data"].([]any)
	if len(invalidData) != 3 {
		t.Fatalf("expected all 3 conversations when invalid filters are ignored, got %d", len(invalidData))
	}
}

func TestConversationsShowLoadsSelectedConversationMessagesAndReturns404ForForeignOrMissing(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Detail Agent", "conv-detail-agent@example.test")
	otherUser := seedDashboardUser(t, client, "Detail Foreign", "conv-detail-foreign@example.test")

	tenant1 := seedDashboardTenant(t, ctx, "KOIOSOFT Detail", "conv-detail-t1", "#0f172a", "#38bdf8", nil, true)
	tenant2 := seedDashboardTenant(t, ctx, "Foreign Detail", "conv-detail-t2", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant1.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, tenant2.ID, otherUser.ID, "admin", "online", nil)

	var (
		humanAgentUUID string
		convUUID       string
		softDelConv    string
		foreignConv    string
		msg1UUID       string
		msg2UUID       string
		msg3UUID       string
		tc             services.TenantContext
	)

	baseTime := time.Now().UTC().Truncate(time.Second).Add(-10 * time.Minute)

	if err := tc.WithTenantTx(ctx, tenant1.ID, user.ID, func(txCtx context.Context) error {
		humanAgent := models.Agent{
			TenantID:    tenant1.ID,
			UUID:        "00000000-0000-4000-8000-000000000500",
			Kind:        models.AgentKindHuman,
			UserID:      &user.ID,
			DisplayName: user.Name,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &humanAgent); err != nil {
			return err
		}
		humanAgentUUID = humanAgent.UUID

		liveInbox := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000000501",
			Name:     "Main Livechat",
			Channel:  models.InboxChannelLivechat,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &liveInbox, inbox.Config{"widget_key": "live-secret"}); err != nil {
			return err
		}

		deletedInbox := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000000502",
			Name:     "Archived Email",
			Channel:  models.InboxChannelEmail,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &deletedInbox, inbox.Config{"smtp_pass": "archived-secret"}); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "UPDATE inboxes SET deleted_at = NOW(), is_active = FALSE WHERE id = ?", deletedInbox.ID); err != nil {
			return err
		}

		contact := models.Contact{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000000503",
			Name:     "Elena Contact",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		conv := models.Conversation{
			TenantID:        tenant1.ID,
			UUID:            "00000000-0000-4000-8000-000000000504",
			InboxID:         liveInbox.ID,
			ContactID:       contact.ID,
			AssignedAgentID: &humanAgent.ID,
			Status:          models.ConversationStatusOpen,
			LastMessageAt:   &baseTime,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}
		convUUID = conv.UUID

		msg1 := models.Message{
			TenantID:       tenant1.ID,
			UUID:           "00000000-0000-4000-8000-000000000601",
			ConversationID: conv.ID,
			Direction:      models.MessageDirectionInbound,
			SenderType:     models.MessageSenderTypeContact,
			Body:           "Hello from customer",
			DeliveryStatus: models.MessageDeliveryStatusSent,
		}
		if err := model.Create(txCtx, &msg1); err != nil {
			return err
		}
		msg1UUID = msg1.UUID

		msg2 := models.Message{
			TenantID:       tenant1.ID,
			UUID:           "00000000-0000-4000-8000-000000000602",
			ConversationID: conv.ID,
			Direction:      models.MessageDirectionInternalNote,
			SenderType:     models.MessageSenderTypeAgent,
			SenderAgentID:  &humanAgent.ID,
			Body:           "Checking order details internally",
			DeliveryStatus: models.MessageDeliveryStatusSent,
		}
		if err := model.Create(txCtx, &msg2); err != nil {
			return err
		}
		msg2UUID = msg2.UUID

		msg3 := models.Message{
			TenantID:       tenant1.ID,
			UUID:           "00000000-0000-4000-8000-000000000603",
			ConversationID: conv.ID,
			Direction:      models.MessageDirectionOutbound,
			SenderType:     models.MessageSenderTypeAgent,
			SenderAgentID:  &humanAgent.ID,
			Body:           "Here is your update!",
			DeliveryStatus: models.MessageDeliveryStatusSent,
		}
		if err := model.Create(txCtx, &msg3); err != nil {
			return err
		}
		msg3UUID = msg3.UUID

		// Enforce deterministic chronological timestamps across messages.
		for idx, id := range []int64{msg1.ID, msg2.ID, msg3.ID} {
			ts := baseTime.Add(time.Duration(idx) * time.Minute)
			if _, err := db.Exec(txCtx, "UPDATE messages SET created_at = ? WHERE id = ?", ts, id); err != nil {
				return err
			}
		}

		histConv := models.Conversation{
			TenantID:  tenant1.ID,
			UUID:      "00000000-0000-4000-8000-000000000505",
			InboxID:   deletedInbox.ID,
			ContactID: contact.ID,
			Status:    models.ConversationStatusResolved,
		}
		if err := model.Create(txCtx, &histConv); err != nil {
			return err
		}
		softDelConv = histConv.UUID

		histMsg := models.Message{
			TenantID:       tenant1.ID,
			UUID:           "00000000-0000-4000-8000-000000000604",
			ConversationID: histConv.ID,
			Direction:      models.MessageDirectionInbound,
			SenderType:     models.MessageSenderTypeContact,
			Body:           "Archived inbox message",
			DeliveryStatus: models.MessageDeliveryStatusSent,
		}
		return model.Create(txCtx, &histMsg)
	}); err != nil {
		t.Fatalf("seed tenant1 detail conversation: %v", err)
	}

	if err := tc.WithTenantTx(ctx, tenant2.ID, otherUser.ID, func(txCtx context.Context) error {
		fInbox := models.Inbox{
			TenantID: tenant2.ID,
			UUID:     "00000000-0000-4000-8000-000000000951",
			Name:     "Foreign Detail Inbox",
			Channel:  models.InboxChannelMeta,
		}
		if _, err := inbox.Create(txCtx, &fInbox, inbox.Config{"app_secret": "foreign-meta-secret"}); err != nil {
			return err
		}
		fContact := models.Contact{
			TenantID: tenant2.ID,
			UUID:     "00000000-0000-4000-8000-000000000952",
			Name:     "Foreign Detail Contact",
		}
		if err := model.Create(txCtx, &fContact); err != nil {
			return err
		}
		fConv := models.Conversation{
			TenantID:  tenant2.ID,
			UUID:      "00000000-0000-4000-8000-000000000953",
			InboxID:   fInbox.ID,
			ContactID: fContact.ID,
			Status:    models.ConversationStatusOpen,
		}
		if err := model.Create(txCtx, &fConv); err != nil {
			return err
		}
		foreignConv = fConv.UUID
		return nil
	}); err != nil {
		t.Fatalf("seed tenant2 foreign detail conversation: %v", err)
	}

	grantConversationRuntimePrivileges(t, ctx)

	authed := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant1.ID})

	res := authed.Get("/conversations/"+convUUID).
		AssertOK().
		AssertHeader("X-Inertia", "true").
		AssertJSONPath("component", "Conversations/Index")

	for _, secret := range []string{"live-secret", "archived-secret", "foreign-meta-secret"} {
		if strings.Contains(res.Body, secret) {
			t.Fatalf("detail response leaked inbox secret %q", secret)
		}
	}

	var payload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
		t.Fatalf("unmarshal detail payload: %v", err)
	}

	selected, ok := payload.Props["selected_conversation"].(map[string]any)
	if !ok || selected == nil {
		t.Fatalf("expected non-null selected_conversation, got %#v", payload.Props["selected_conversation"])
	}
	assertNoForbiddenSerializationKeys(t, selected, "selected_conversation")

	if selected["uuid"] != convUUID {
		t.Fatalf("selected_conversation.uuid = %v, want %s", selected["uuid"], convUUID)
	}

	msgs, ok := selected["messages"].([]any)
	if !ok || len(msgs) != 3 {
		t.Fatalf("expected 3 messages on selected_conversation, got %#v", selected["messages"])
	}
	assertNoForbiddenSerializationKeys(t, msgs, "selected_conversation.messages")

	m1 := msgs[0].(map[string]any)
	m2 := msgs[1].(map[string]any)
	m3 := msgs[2].(map[string]any)

	if m1["uuid"] != msg1UUID || m2["uuid"] != msg2UUID || m3["uuid"] != msg3UUID {
		t.Fatalf("unexpected message order: [%v, %v, %v]", m1["uuid"], m2["uuid"], m3["uuid"])
	}
	if m1["sender_agent"] != nil {
		t.Fatalf("expected contact message sender_agent = null, got %#v", m1["sender_agent"])
	}
	if m2["direction"] != models.MessageDirectionInternalNote {
		t.Fatalf("expected second message direction internal_note, got %v", m2["direction"])
	}
	if m2["sender_agent"].(map[string]any)["uuid"] != humanAgentUUID {
		t.Fatalf("expected second message sender_agent.uuid = %s, got %#v", humanAgentUUID, m2["sender_agent"])
	}
	if m3["sender_agent"].(map[string]any)["uuid"] != humanAgentUUID {
		t.Fatalf("expected third message sender_agent.uuid = %s, got %#v", humanAgentUUID, m3["sender_agent"])
	}

	// Historical conversation on soft-deleted inbox loads cleanly with its messages.
	histRes := authed.Get("/conversations/" + softDelConv).AssertOK()
	var histPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(histRes.Body), &histPayload); err != nil {
		t.Fatalf("unmarshal soft-deleted inbox detail payload: %v", err)
	}
	histSelected := histPayload.Props["selected_conversation"].(map[string]any)
	if histSelected["uuid"] != softDelConv {
		t.Fatalf("expected soft-deleted inbox conversation %s, got %v", softDelConv, histSelected["uuid"])
	}
	if histSelected["inbox"].(map[string]any)["deleted_at"] == nil {
		t.Fatalf("expected inbox.deleted_at on historical conversation detail")
	}
	if len(histSelected["messages"].([]any)) != 1 {
		t.Fatalf("expected 1 message on historical conversation, got %#v", histSelected["messages"])
	}

	// Foreign, nonexistent, and malformed UUIDs return 404.
	authed.Get("/conversations/" + foreignConv).AssertStatus(http.StatusNotFound)
	authed.Get("/conversations/00000000-0000-4000-8000-000000000999").AssertStatus(http.StatusNotFound)
	authed.Get("/conversations/not-a-uuid").AssertStatus(http.StatusNotFound)
}

func TestConversationsPaginationPreservesFiltersAcrossPages(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Paginator User", "conv-page@example.test")
	tenant := seedDashboardTenant(t, ctx, "Paged Tenant", "paged-t", "#0f172a", "#38bdf8", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)

	var tc services.TenantContext
	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		inb := models.Inbox{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000000701",
			Name:     "Paged Inbox",
			Channel:  models.InboxChannelLivechat,
			Category: "sales",
		}
		if _, err := inbox.Create(txCtx, &inb, inbox.Config{}); err != nil {
			return err
		}
		contact := models.Contact{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000000702",
			Name:     "Paged Contact",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		for i := 0; i < 26; i++ {
			ts := time.Now().UTC().Add(time.Duration(i) * time.Minute)
			c := models.Conversation{
				TenantID:      tenant.ID,
				UUID:          fmt.Sprintf("00000000-0000-4000-8000-%012d", 1000+i),
				InboxID:       inb.ID,
				ContactID:     contact.ID,
				Status:        models.ConversationStatusOpen,
				LastMessageAt: &ts,
			}
			if err := model.Create(txCtx, &c); err != nil {
				return err
			}
		}

		closed := models.Conversation{
			TenantID:  tenant.ID,
			UUID:      "00000000-0000-4000-8000-000000002000",
			InboxID:   inb.ID,
			ContactID: contact.ID,
			Status:    models.ConversationStatusResolved,
		}
		return model.Create(txCtx, &closed)
	}); err != nil {
		t.Fatalf("seed paged conversations: %v", err)
	}

	grantConversationRuntimePrivileges(t, ctx)

	authed := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	page1 := authed.Get("/conversations?status=open&category=sales").AssertOK()
	var p1 conversationsInertiaPayload
	if err := json.Unmarshal([]byte(page1.Body), &p1); err != nil {
		t.Fatalf("unmarshal page1: %v", err)
	}
	convs1 := p1.Props["conversations"].(map[string]any)
	if len(convs1["data"].([]any)) != 25 {
		t.Fatalf("expected 25 items on page 1, got %d", len(convs1["data"].([]any)))
	}
	if convs1["total"] != float64(26) || convs1["last_page"] != float64(2) {
		t.Fatalf("unexpected pagination totals: total=%v last_page=%v", convs1["total"], convs1["last_page"])
	}
	nextURL, _ := convs1["next_page_url"].(string)
	if !strings.Contains(nextURL, "status=open") || !strings.Contains(nextURL, "category=sales") || !strings.Contains(nextURL, "page=2") {
		t.Fatalf("expected next_page_url to preserve filters, got %q", nextURL)
	}

	page2 := authed.Get("/conversations?status=open&category=sales&page=2").AssertOK()
	var p2 conversationsInertiaPayload
	if err := json.Unmarshal([]byte(page2.Body), &p2); err != nil {
		t.Fatalf("unmarshal page2: %v", err)
	}
	convs2 := p2.Props["conversations"].(map[string]any)
	if len(convs2["data"].([]any)) != 1 {
		t.Fatalf("expected 1 item on page 2, got %d", len(convs2["data"].([]any)))
	}
}

func grantConversationWritePrivileges(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT ON users, tenants, tenant_users, inboxes, agents, messages TO krm_app",
		"GRANT SELECT, INSERT ON contacts, conversations TO krm_app",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute (%s): %v", stmt, err)
		}
	}
}

func TestConversationsStoreRequiresAuthActiveTenantAndCSRF(t *testing.T) {
	client := newConversationsTestClient(t)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	client.WithoutRedirects().Post("/conversations", nil).AssertRedirect("/login")

	user := seedDashboardUser(t, client, "No Tenant Store User", "no-tenant-conv-store@example.test")
	client.WithoutRedirects().ActingAs(&user).Post("/conversations", nil).AssertRedirect("/login")

	client.WithHeader("Sec-Fetch-Site", "cross-site").
		Post("/conversations", nil).
		AssertStatus(http.StatusForbidden)

	ctx := client.Context()
	otherUser := seedDashboardUser(t, client, "Other Store User", "other-conv-store@example.test")
	inactiveTenant := seedDashboardTenant(t, ctx, "Inactive Store", "inactive-conv-store-t", "#111111", "#222222", nil, false)
	otherTenant := seedDashboardTenant(t, ctx, "Other Store", "other-conv-store-t", "#333333", "#444444", nil, true)
	seedDashboardMembership(t, ctx, inactiveTenant.ID, user.ID, "agent", "online", nil)
	seedDashboardMembership(t, ctx, otherTenant.ID, otherUser.ID, "agent", "online", nil)

	for _, forbiddenTenantID := range []int64{inactiveTenant.ID, otherTenant.ID} {
		client.WithoutRedirects().
			ActingAs(&user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: forbiddenTenantID}).
			PostJSON("/conversations", map[string]any{
				"inbox_uuid": "00000000-0000-4000-8000-000000000001",
				"contact":    map[string]any{"name": "Blocked"},
			}).
			AssertRedirect("/login")
	}

	dispatched.AssertNotDispatched[conversation.ConversationCreated]()
	broadcasts.AssertNothingBroadcasted()
}

func TestConversationsStoreCreatesConversationResolvesContactAndBroadcastsAfterCommit(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Alice Agent", "conv-store-alice@example.test")
	tenant := seedDashboardTenant(t, ctx, "KOIOSOFT", "conv-store-t1", "#0f172a", "#38bdf8", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)

	var (
		inboxUUID string
		agentUUID string
		tc        services.TenantContext
	)
	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		inb := models.Inbox{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000000801",
			Name:     "Live Support",
			Channel:  models.InboxChannelWhatsApp,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &inb, inbox.Config{"token": "wa-secret"}); err != nil {
			return err
		}
		inboxUUID = inb.UUID

		agent := models.Agent{
			TenantID:    tenant.ID,
			UUID:        "00000000-0000-4000-8000-000000000802",
			Kind:        models.AgentKindHuman,
			UserID:      &user.ID,
			DisplayName: user.Name,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}
		agentUUID = agent.UUID

		return nil
	}); err != nil {
		t.Fatalf("seed conversation store fixtures: %v", err)
	}

	grantConversationWritePrivileges(t, ctx)

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	// 1. First creation resolves/creates normalized contact, creates conversation,
	// redirects 303 to /conversations/{uuid}, and emits ConversationCreated + Reverb broadcast after COMMIT.
	res1 := authed.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		PostJSON("/conversations", map[string]any{
			"inbox_uuid": inboxUUID,
			"contact": map[string]any{
				"name":  "  Carla Customer  ",
				"email": "  CARLA@Example.COM  ",
				"phone": "  +5215550001111  ",
			},
			"assigned_agent_uuid": agentUUID,
			"subject":             "  Manual test ticket  ",
		})
	res1.AssertStatus(http.StatusSeeOther)

	loc1 := res1.Header.Get("Location")
	if !strings.Contains(loc1, "/conversations/") {
		t.Fatalf("expected 303 Location to /conversations/{uuid}, got %q", loc1)
	}
	conv1UUID := loc1[strings.LastIndex(loc1, "/")+1:]

	var (
		contacts []models.Contact
		convs    []models.Conversation
	)
	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		var err error
		contacts, err = model.Query[models.Contact]().OrderBy("id").Get(txCtx)
		if err != nil {
			return err
		}
		convs, err = model.Query[models.Conversation]().OrderBy("id").Get(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect created conversation: %v", err)
	}

	if len(contacts) != 1 {
		t.Fatalf("expected 1 contact, got %d", len(contacts))
	}
	contact := contacts[0]
	if contact.Name != "Carla Customer" {
		t.Fatalf("contact.Name = %q, want %q", contact.Name, "Carla Customer")
	}
	if contact.Email == nil || *contact.Email != "carla@example.com" {
		t.Fatalf("contact.Email = %v, want carla@example.com", contact.Email)
	}
	if contact.Phone == nil || *contact.Phone != "+5215550001111" {
		t.Fatalf("contact.Phone = %v, want +5215550001111", contact.Phone)
	}

	if len(convs) != 1 {
		t.Fatalf("expected 1 conversation, got %d", len(convs))
	}
	conv1 := convs[0]
	if conv1.UUID != conv1UUID {
		t.Fatalf("Location uuid = %q, persisted uuid = %q", conv1UUID, conv1.UUID)
	}
	if conv1.Status != models.ConversationStatusOpen {
		t.Fatalf("conv1.Status = %q, want %q", conv1.Status, models.ConversationStatusOpen)
	}
	if conv1.Subject == nil || *conv1.Subject != "Manual test ticket" {
		t.Fatalf("conv1.Subject = %v, want 'Manual test ticket'", conv1.Subject)
	}
	if conv1.AssignedAgentID == nil {
		t.Fatalf("expected conv1.AssignedAgentID to be set")
	}

	dispatched.AssertDispatchedTimes[conversation.ConversationCreated](1)
	dispatched.AssertDispatched(func(ev conversation.ConversationCreated) bool {
		return ev.TenantUUID == tenant.UUID &&
			ev.ConversationUUID == conv1.UUID &&
			ev.InboxUUID == inboxUUID &&
			ev.ContactUUID == contact.UUID &&
			ev.Channel == models.InboxChannelWhatsApp &&
			ev.Status == models.ConversationStatusOpen &&
			ev.Subject != nil && *ev.Subject == "Manual test ticket" &&
			ev.AgentUUID == agentUUID &&
			ev.AgentKind == models.AgentKindHuman
	})

	broadcasts.AssertBroadcastedTimes[ws.ConversationCreated](1)
	broadcasts.AssertBroadcasted(func(ev ws.ConversationCreated, b broadcasttest.Broadcast) bool {
		return b.Queued &&
			len(b.Channels) == 2 &&
			b.Channels[0] == broadcast.Private("tenant."+tenant.UUID+".inboxes") &&
			b.Channels[1] == broadcast.Private("tenant."+tenant.UUID+".conversation."+conv1.UUID) &&
			ev.TenantUUID == tenant.UUID &&
			ev.ConversationUUID == conv1.UUID &&
			ev.InboxUUID == inboxUUID &&
			ev.ContactUUID == contact.UUID &&
			ev.AgentUUID == agentUUID &&
			ev.AgentKind == models.AgentKindHuman
	})

	// 2. Second creation with same normalized email reuses existing contact idempotently.
	res2 := authed.PostJSON("/conversations", map[string]any{
		"inbox_uuid": inboxUUID,
		"contact": map[string]any{
			"name":  "Carla Duplicate",
			"email": "carla@example.com",
		},
	})
	res2.AssertStatus(http.StatusSeeOther)

	// 3. Third creation using contact_uuid directly resolves existing contact by UUID.
	res3 := authed.PostJSON("/conversations", map[string]any{
		"inbox_uuid":   inboxUUID,
		"contact_uuid": contact.UUID,
		"subject":      "Follow up",
	})
	res3.AssertStatus(http.StatusSeeOther)

	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		var err error
		contacts, err = model.Query[models.Contact]().OrderBy("id").Get(txCtx)
		if err != nil {
			return err
		}
		convs, err = model.Query[models.Conversation]().OrderBy("id").Get(txCtx)
		return err
	}); err != nil {
		t.Fatalf("inspect after 3 creations: %v", err)
	}
	if len(contacts) != 1 {
		t.Fatalf("expected idempotent contact reuse (1 contact), got %d", len(contacts))
	}
	if len(convs) != 3 {
		t.Fatalf("expected 3 conversations, got %d", len(convs))
	}
	if convs[1].ContactID != contact.ID || convs[2].ContactID != contact.ID {
		t.Fatalf("expected all conversations to reference contact %d", contact.ID)
	}
	if convs[1].AssignedAgentID != nil || convs[2].AssignedAgentID != nil {
		t.Fatalf("expected unassigned conversations when assigned_agent_uuid omitted")
	}

	dispatched.AssertDispatchedTimes[conversation.ConversationCreated](3)
	broadcasts.AssertBroadcastedTimes[ws.ConversationCreated](3)
}

func TestConversationsStoreRejectsSoftDeletedInactiveForeignInboxesAndInvalidInputs(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Validator Agent", "conv-store-val@example.test")
	otherUser := seedDashboardUser(t, client, "Foreign Agent", "conv-store-foreign@example.test")

	tenant1 := seedDashboardTenant(t, ctx, "Tenant One", "conv-val-t1", "#0f172a", "#38bdf8", nil, true)
	tenant2 := seedDashboardTenant(t, ctx, "Tenant Two", "conv-val-t2", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant1.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, tenant2.ID, otherUser.ID, "admin", "online", nil)

	var (
		activeInboxUUID    string
		inactiveInboxUUID  string
		deletedInboxUUID   string
		foreignInboxUUID   string
		inactiveAgentUUID  string
		foreignAgentUUID   string
		foreignContactUUID string
		tc                 services.TenantContext
	)

	if err := tc.WithTenantTx(ctx, tenant1.ID, user.ID, func(txCtx context.Context) error {
		active := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000000811",
			Name:     "Active Inbox",
			Channel:  models.InboxChannelEmail,
		}
		if _, err := inbox.Create(txCtx, &active, inbox.Config{}); err != nil {
			return err
		}
		activeInboxUUID = active.UUID

		inactive := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000000812",
			Name:     "Inactive Inbox",
			Channel:  models.InboxChannelEmail,
		}
		if _, err := inbox.Create(txCtx, &inactive, inbox.Config{}); err != nil {
			return err
		}
		if err := model.Update(txCtx, &inactive, db.Values{"is_active": false}); err != nil {
			return err
		}
		inactiveInboxUUID = inactive.UUID

		deleted := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000000813",
			Name:     "Deleted Inbox",
			Channel:  models.InboxChannelWhatsApp,
		}
		if _, err := inbox.Create(txCtx, &deleted, inbox.Config{}); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "UPDATE inboxes SET deleted_at = NOW() WHERE id = ?", deleted.ID); err != nil {
			return err
		}
		deletedInboxUUID = deleted.UUID

		inactiveAgent := models.Agent{
			TenantID:    tenant1.ID,
			UUID:        "00000000-0000-4000-8000-000000000814",
			Kind:        models.AgentKindAI,
			DisplayName: "Disabled AI",
		}
		if err := model.Create(txCtx, &inactiveAgent); err != nil {
			return err
		}
		if err := model.Update(txCtx, &inactiveAgent, db.Values{"is_active": false}); err != nil {
			return err
		}
		inactiveAgentUUID = inactiveAgent.UUID

		return nil
	}); err != nil {
		t.Fatalf("seed tenant1 validation fixtures: %v", err)
	}

	if err := tc.WithTenantTx(ctx, tenant2.ID, otherUser.ID, func(txCtx context.Context) error {
		fInbox := models.Inbox{
			TenantID: tenant2.ID,
			UUID:     "00000000-0000-4000-8000-000000000821",
			Name:     "Foreign Active Inbox",
			Channel:  models.InboxChannelLivechat,
		}
		if _, err := inbox.Create(txCtx, &fInbox, inbox.Config{}); err != nil {
			return err
		}
		foreignInboxUUID = fInbox.UUID

		fAgent := models.Agent{
			TenantID:    tenant2.ID,
			UUID:        "00000000-0000-4000-8000-000000000822",
			Kind:        models.AgentKindAI,
			DisplayName: "Foreign AI",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &fAgent); err != nil {
			return err
		}
		foreignAgentUUID = fAgent.UUID

		fContact := models.Contact{
			TenantID: tenant2.ID,
			UUID:     "00000000-0000-4000-8000-000000000823",
			Name:     "Foreign Contact",
		}
		if err := model.Create(txCtx, &fContact); err != nil {
			return err
		}
		foreignContactUUID = fContact.UUID

		return nil
	}); err != nil {
		t.Fatalf("seed tenant2 validation fixtures: %v", err)
	}

	grantConversationWritePrivileges(t, ctx)

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant1.ID})

	cases := []struct {
		name      string
		payload   map[string]any
		wantField string
	}{
		{
			name: "missing inbox_uuid",
			payload: map[string]any{
				"contact": map[string]any{"name": "Alice"},
			},
			wantField: "inbox_uuid",
		},
		{
			name: "malformed inbox_uuid",
			payload: map[string]any{
				"inbox_uuid": "not-a-uuid",
				"contact":    map[string]any{"name": "Alice"},
			},
			wantField: "inbox_uuid",
		},
		{
			name: "nonexistent inbox_uuid",
			payload: map[string]any{
				"inbox_uuid": "00000000-0000-4000-8000-000000000999",
				"contact":    map[string]any{"name": "Alice"},
			},
			wantField: "inbox_uuid",
		},
		{
			name: "inactive inbox_uuid rejected",
			payload: map[string]any{
				"inbox_uuid": inactiveInboxUUID,
				"contact":    map[string]any{"name": "Alice"},
			},
			wantField: "inbox_uuid",
		},
		{
			name: "soft-deleted inbox_uuid rejected",
			payload: map[string]any{
				"inbox_uuid": deletedInboxUUID,
				"contact":    map[string]any{"name": "Alice"},
			},
			wantField: "inbox_uuid",
		},
		{
			name: "foreign-tenant inbox_uuid rejected",
			payload: map[string]any{
				"inbox_uuid": foreignInboxUUID,
				"contact":    map[string]any{"name": "Alice"},
			},
			wantField: "inbox_uuid",
		},
		{
			name: "blank contact.name rejected",
			payload: map[string]any{
				"inbox_uuid": activeInboxUUID,
				"contact":    map[string]any{"name": "   "},
			},
			wantField: "contact.name",
		},
		{
			name: "invalid contact.email rejected",
			payload: map[string]any{
				"inbox_uuid": activeInboxUUID,
				"contact":    map[string]any{"name": "Alice", "email": "not-an-email"},
			},
			wantField: "contact.email",
		},
		{
			name: "foreign contact_uuid rejected",
			payload: map[string]any{
				"inbox_uuid":   activeInboxUUID,
				"contact_uuid": foreignContactUUID,
			},
			wantField: "contact_uuid",
		},
		{
			name: "inactive assigned_agent_uuid rejected",
			payload: map[string]any{
				"inbox_uuid":          activeInboxUUID,
				"contact":             map[string]any{"name": "Alice"},
				"assigned_agent_uuid": inactiveAgentUUID,
			},
			wantField: "assigned_agent_uuid",
		},
		{
			name: "internal numeric ids cannot bypass inbox_uuid",
			payload: map[string]any{
				"inbox_id":   1,
				"contact_id": 1,
				"tenant_id":  tenant1.ID,
				"contact":    map[string]any{"name": "Alice"},
			},
			wantField: "inbox_uuid",
		},
		{
			name: "foreign assigned_agent_uuid rejected",
			payload: map[string]any{
				"inbox_uuid":          activeInboxUUID,
				"contact":             map[string]any{"name": "Alice"},
				"assigned_agent_uuid": foreignAgentUUID,
			},
			wantField: "assigned_agent_uuid",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			authed.PostJSON("/conversations", testCase.payload).
				AssertStatus(http.StatusUnprocessableEntity).
				AssertInvalid(testCase.wantField)
		})
	}

	if err := tc.WithTenantTx(ctx, tenant1.ID, user.ID, func(txCtx context.Context) error {
		convs, err := model.Query[models.Conversation]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(convs) != 0 {
			return fmt.Errorf("expected 0 conversations after validation failures, got %d", len(convs))
		}
		contacts, err := model.Query[models.Contact]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(contacts) != 0 {
			return fmt.Errorf("expected 0 contacts after validation failures, got %d", len(contacts))
		}
		return nil
	}); err != nil {
		t.Fatalf("verify zero rows created on failure: %v", err)
	}

	dispatched.AssertNotDispatched[conversation.ConversationCreated]()
	broadcasts.AssertNothingBroadcasted()
}

func TestConversationsIndexScopesInboxesAgentsAndContactsToActiveTenant(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Scope User", "scope-user@example.test")
	otherUser := seedDashboardUser(t, client, "Foreign Scope User", "foreign-scope-user@example.test")

	tenant1 := seedDashboardTenant(t, ctx, "Scope T1", "scope-t1", "#0f172a", "#38bdf8", nil, true)
	tenant2 := seedDashboardTenant(t, ctx, "Scope T2", "scope-t2", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant1.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, tenant2.ID, otherUser.ID, "admin", "online", nil)

	var tc services.TenantContext

	if err := tc.WithTenantTx(ctx, tenant1.ID, user.ID, func(txCtx context.Context) error {
		activeInbox := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000002101",
			Name:     "Scope Inbox T1",
			Channel:  models.InboxChannelEmail,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &activeInbox, inbox.Config{"smtp_pass": "secret-scope-t1"}); err != nil {
			return err
		}

		agent := models.Agent{
			TenantID:    tenant1.ID,
			UUID:        "00000000-0000-4000-8000-000000002102",
			Kind:        models.AgentKindHuman,
			UserID:      &user.ID,
			DisplayName: "Scope Agent T1",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}

		email := "scope-contact-t1@example.test"
		contact := models.Contact{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000002103",
			Name:     "Scope Contact T1",
			Email:    &email,
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		deletedInbox := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000002104",
			Name:     "Deleted Scope Inbox T1",
			Channel:  models.InboxChannelWhatsApp,
			Category: "billing",
		}
		if _, err := inbox.Create(txCtx, &deletedInbox, inbox.Config{"token": "secret-deleted-scope"}); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "UPDATE inboxes SET deleted_at = NOW(), is_active = FALSE WHERE id = ?", deletedInbox.ID); err != nil {
			return err
		}

		return nil
	}); err != nil {
		t.Fatalf("seed tenant1 scope data: %v", err)
	}

	if err := tc.WithTenantTx(ctx, tenant2.ID, otherUser.ID, func(txCtx context.Context) error {
		foreignInbox := models.Inbox{
			TenantID: tenant2.ID,
			UUID:     "00000000-0000-4000-8000-000000002201",
			Name:     "Foreign Scope Inbox T2",
			Channel:  models.InboxChannelLivechat,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &foreignInbox, inbox.Config{"widget_secret": "secret-foreign-scope"}); err != nil {
			return err
		}

		foreignAgent := models.Agent{
			TenantID:    tenant2.ID,
			UUID:        "00000000-0000-4000-8000-000000002202",
			Kind:        models.AgentKindAI,
			DisplayName: "Foreign Scope Agent T2",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &foreignAgent); err != nil {
			return err
		}

		foreignContact := models.Contact{
			TenantID: tenant2.ID,
			UUID:     "00000000-0000-4000-8000-000000002203",
			Name:     "Foreign Scope Contact T2",
		}
		if err := model.Create(txCtx, &foreignContact); err != nil {
			return err
		}

		return nil
	}); err != nil {
		t.Fatalf("seed tenant2 scope data: %v", err)
	}

	grantConversationRuntimePrivileges(t, ctx)

	authed := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant1.ID})

	res := authed.Get("/conversations").
		AssertOK().
		AssertJSONPath("component", "Conversations/Index")

	for _, forbidden := range []string{
		"Foreign Scope Inbox T2", "Foreign Scope Agent T2", "Foreign Scope Contact T2",
		"00000000-0000-4000-8000-000000002201", "00000000-0000-4000-8000-000000002202", "00000000-0000-4000-8000-000000002203",
		"secret-scope-t1", "secret-deleted-scope", "secret-foreign-scope",
	} {
		if strings.Contains(res.Body, forbidden) {
			t.Fatalf("response leaked forbidden value %q: %s", forbidden, res.Body)
		}
	}

	var payload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}

	inboxes, ok := payload.Props["inboxes"].([]any)
	if !ok || len(inboxes) != 1 {
		t.Fatalf("expected exactly 1 inbox for active tenant, got %T with length %d", payload.Props["inboxes"], len(inboxes))
	}
	agents, ok := payload.Props["agents"].([]any)
	if !ok || len(agents) != 1 {
		t.Fatalf("expected exactly 1 agent for active tenant, got %T with length %d", payload.Props["agents"], len(agents))
	}
	contacts, ok := payload.Props["contacts"].([]any)
	if !ok || len(contacts) != 1 {
		t.Fatalf("expected exactly 1 contact for active tenant, got %T with length %d", payload.Props["contacts"], len(contacts))
	}

	for _, item := range inboxes {
		if m, ok := item.(map[string]any); ok {
			if uuid, ok := m["uuid"].(string); ok && strings.Contains(uuid, "2104") {
				t.Fatalf("soft-deleted inbox uuid leaked: %s", uuid)
			}
			if name, ok := m["name"].(string); ok && strings.Contains(name, "Deleted Scope Inbox") {
				t.Fatalf("soft-deleted inbox name leaked: %s", name)
			}
			if openCount, exists := m["open_count"]; !exists || openCount != float64(0) {
				t.Fatalf("expected active inbox open_count = 0, got %#v (exists=%v)", openCount, exists)
			}
		}
	}

	assertNoForbiddenSerializationKeys(t, payload.Props["inboxes"], "inboxes")
	assertNoForbiddenSerializationKeys(t, payload.Props["agents"], "agents")
	assertNoForbiddenSerializationKeys(t, payload.Props["contacts"], "contacts")

	res.AssertPropMissing("revealed_webhook_secret")
	res.AssertPropMissing("app_env")

	if payload.Props["can_simulate_inbound"] == nil {
		t.Fatalf("expected can_simulate_inbound prop to be present")
	}
}

func TestConversationsIndexCanSimulateInboundByEnvironment(t *testing.T) {
	for _, envName := range []string{"local", "testing", "production"} {
		t.Run("env_"+envName, func(t *testing.T) {
			client := tests.New(t, laraveltest.Env(map[string]string{
				"APP_ENV": envName,
				"APP_URL": "http://example.com",
			}))
			ctx := client.Context()

			user := seedDashboardUser(t, client, "Env User "+envName, "env-user-"+envName+"@example.test")
			tenant := seedDashboardTenant(t, ctx, "Env Tenant "+envName, "env-t-"+envName, "#0f172a", "#38bdf8", nil, true)
			seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)

			var tc services.TenantContext
			if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
				activeInbox := models.Inbox{
					TenantID: tenant.ID,
					UUID:     "00000000-0000-4000-8000-000000003001",
					Name:     "Env Inbox " + envName,
					Channel:  models.InboxChannelEmail,
					Category: "support",
				}
				if _, err := inbox.Create(txCtx, &activeInbox, inbox.Config{"smtp_pass": "secret-env-" + envName}); err != nil {
					return err
				}

				agent := models.Agent{
					TenantID:    tenant.ID,
					UUID:        "00000000-0000-4000-8000-000000003002",
					Kind:        models.AgentKindHuman,
					UserID:      &user.ID,
					DisplayName: "Env Agent " + envName,
					IsActive:    true,
				}
				if err := model.Create(txCtx, &agent); err != nil {
					return err
				}

				email := "env-contact-" + envName + "@example.test"
				contact := models.Contact{
					TenantID: tenant.ID,
					UUID:     "00000000-0000-4000-8000-000000003003",
					Name:     "Env Contact " + envName,
					Email:    &email,
				}
				return model.Create(txCtx, &contact)
			}); err != nil {
				t.Fatalf("seed env %s data: %v", envName, err)
			}

			grantConversationRuntimePrivileges(t, ctx)

			authed := client.WithHeader("X-Inertia", "true").
				WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
				ActingAs(&user).
				WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

			res := authed.Get("/conversations").
				AssertOK().
				AssertJSONPath("component", "Conversations/Index")

			var payload conversationsInertiaPayload
			if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
				t.Fatalf("unmarshal payload: %v", err)
			}

			val, ok := payload.Props["can_simulate_inbound"]
			if !ok {
				t.Fatalf("expected can_simulate_inbound prop to be present in env %s", envName)
			}

			wantTrue := envName == "local" || envName == "testing"
			gotBool, ok := val.(bool)
			if !ok {
				t.Fatalf("can_simulate_inbound is not a bool in env %s: got %T", envName, val)
			}
			if gotBool != wantTrue {
				t.Fatalf("can_simulate_inbound = %v in env %s, want %v", gotBool, envName, wantTrue)
			}
		})
	}
}

func TestConversationsShowIncludesMessagingWindowInteractionTypeAndMessageAttachments(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Window Agent", "conv-window-agent@example.test")
	tenant := seedDashboardTenant(t, ctx, "KOIOSOFT Window", "conv-window-t1", "#0f172a", "#38bdf8", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)

	windowExpiresAt := time.Date(2026, 12, 26, 15, 4, 5, 0, time.UTC)
	baseTime := time.Date(2026, 12, 25, 15, 4, 5, 0, time.UTC)

	var (
		waConvUUID       string
		liveConvUUID     string
		msgWithAttsUUID  string
		msgEmptyAttsUUID string
		att1UUID         string
		att2UUID         string
		extMediaID       = "wa-media-123"
		attLastError     = "secret-internal-download-error-stack"
		tc               services.TenantContext
	)

	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		waInbox := models.Inbox{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000004001",
			Name:     "WhatsApp Support",
			Channel:  models.InboxChannelWhatsApp,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &waInbox, inbox.Config{"access_token": "wa-secret-token"}); err != nil {
			return err
		}

		liveInbox := models.Inbox{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000004002",
			Name:     "Livechat Support",
			Channel:  models.InboxChannelLivechat,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &liveInbox, inbox.Config{"widget_key": "live-secret-key"}); err != nil {
			return err
		}

		contact := models.Contact{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000004003",
			Name:     "WA Customer",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		waConv := models.Conversation{
			TenantID:                 tenant.ID,
			UUID:                     "00000000-0000-4000-8000-000000004004",
			InboxID:                  waInbox.ID,
			ContactID:                contact.ID,
			Status:                   models.ConversationStatusOpen,
			InteractionType:          models.ConversationInteractionTypeDirectMessage,
			MessagingWindowExpiresAt: &windowExpiresAt,
			LastMessageAt:            &baseTime,
		}
		if err := model.Create(txCtx, &waConv); err != nil {
			return err
		}
		waConvUUID = waConv.UUID

		earlier := baseTime.Add(-5 * time.Minute)
		liveConv := models.Conversation{
			TenantID:        tenant.ID,
			UUID:            "00000000-0000-4000-8000-000000004005",
			InboxID:         liveInbox.ID,
			ContactID:       contact.ID,
			Status:          models.ConversationStatusOpen,
			InteractionType: models.ConversationInteractionTypeLivechat,
			LastMessageAt:   &earlier,
		}
		if err := model.Create(txCtx, &liveConv); err != nil {
			return err
		}
		liveConvUUID = liveConv.UUID

		msgWithAtts := models.Message{
			TenantID:       tenant.ID,
			UUID:           "00000000-0000-4000-8000-000000004006",
			ConversationID: waConv.ID,
			Direction:      models.MessageDirectionInbound,
			SenderType:     models.MessageSenderTypeContact,
			Body:           "See attached files",
			DeliveryStatus: models.MessageDeliveryStatusSent,
		}
		if err := model.Create(txCtx, &msgWithAtts); err != nil {
			return err
		}
		msgWithAttsUUID = msgWithAtts.UUID

		msgEmptyAtts := models.Message{
			TenantID:       tenant.ID,
			UUID:           "00000000-0000-4000-8000-000000004007",
			ConversationID: waConv.ID,
			Direction:      models.MessageDirectionInbound,
			SenderType:     models.MessageSenderTypeContact,
			Body:           "No attachments here",
			DeliveryStatus: models.MessageDeliveryStatusSent,
		}
		if err := model.Create(txCtx, &msgEmptyAtts); err != nil {
			return err
		}
		msgEmptyAttsUUID = msgEmptyAtts.UUID

		if _, err := db.Exec(txCtx, "UPDATE messages SET created_at = ? WHERE id = ?", baseTime, msgWithAtts.ID); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "UPDATE messages SET created_at = ? WHERE id = ?", baseTime.Add(time.Minute), msgEmptyAtts.ID); err != nil {
			return err
		}

		att1 := models.Attachment{
			TenantID:         tenant.ID,
			UUID:             "00000000-0000-4000-8000-000000004008",
			ConversationID:   waConv.ID,
			MessageID:        msgWithAtts.ID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      "tenants/1/secret-private-path/first.png",
			OriginalFilename: "first.png",
			MimeType:         "image/png",
			SizeBytes:        1024,
			ExternalMediaID:  &extMediaID,
			Status:           models.AttachmentStatusReady,
		}
		if err := model.Create(txCtx, &att1); err != nil {
			return err
		}
		att1UUID = att1.UUID

		att2 := models.Attachment{
			TenantID:         tenant.ID,
			UUID:             "00000000-0000-4000-8000-000000004009",
			ConversationID:   waConv.ID,
			MessageID:        msgWithAtts.ID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      "tenants/1/secret-private-path/second.pdf",
			OriginalFilename: "second.pdf",
			MimeType:         "application/pdf",
			SizeBytes:        2048,
			Status:           models.AttachmentStatusFailed,
			LastError:        &attLastError,
		}
		if err := model.Create(txCtx, &att2); err != nil {
			return err
		}
		att2UUID = att2.UUID
		return nil
	}); err != nil {
		t.Fatalf("seed window/attachment conversation: %v", err)
	}

	grantConversationRuntimePrivileges(t, ctx)

	authed := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	res := authed.Get("/conversations/"+waConvUUID).
		AssertOK().
		AssertHeader("X-Inertia", "true").
		AssertJSONPath("component", "Conversations/Index")

	for _, leaked := range []string{"secret-private-path", attLastError, "wa-secret-token", "live-secret-key"} {
		if strings.Contains(res.Body, leaked) {
			t.Fatalf("response leaked sensitive value %q", leaked)
		}
	}

	var payload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}

	convsProp := payload.Props["conversations"].(map[string]any)
	convRows := convsProp["data"].([]any)
	if len(convRows) != 2 {
		t.Fatalf("expected 2 conversations, got %d", len(convRows))
	}

	wantWindow := windowExpiresAt.UTC().Format(time.RFC3339)
	waListItem := convRows[0].(map[string]any)
	liveListItem := convRows[1].(map[string]any)
	if waListItem["uuid"] != waConvUUID || liveListItem["uuid"] != liveConvUUID {
		t.Fatalf("unexpected conversation list order: %v, %v", waListItem["uuid"], liveListItem["uuid"])
	}
	if waListItem["interaction_type"] != models.ConversationInteractionTypeDirectMessage {
		t.Fatalf("waListItem.interaction_type = %v, want %q", waListItem["interaction_type"], models.ConversationInteractionTypeDirectMessage)
	}
	if waListItem["messaging_window_expires_at"] != wantWindow {
		t.Fatalf("waListItem.messaging_window_expires_at = %v, want %q", waListItem["messaging_window_expires_at"], wantWindow)
	}
	if liveListItem["interaction_type"] != models.ConversationInteractionTypeLivechat {
		t.Fatalf("liveListItem.interaction_type = %v, want %q", liveListItem["interaction_type"], models.ConversationInteractionTypeLivechat)
	}
	if liveListItem["messaging_window_expires_at"] != nil {
		t.Fatalf("liveListItem.messaging_window_expires_at = %v, want nil", liveListItem["messaging_window_expires_at"])
	}

	selected := payload.Props["selected_conversation"].(map[string]any)
	assertNoForbiddenSerializationKeys(t, selected, "selected_conversation")
	if selected["interaction_type"] != models.ConversationInteractionTypeDirectMessage {
		t.Fatalf("selected.interaction_type = %v, want %q", selected["interaction_type"], models.ConversationInteractionTypeDirectMessage)
	}
	if selected["messaging_window_expires_at"] != wantWindow {
		t.Fatalf("selected.messaging_window_expires_at = %v, want %q", selected["messaging_window_expires_at"], wantWindow)
	}

	msgs := selected["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgs))
	}

	msg1 := msgs[0].(map[string]any)
	msg2 := msgs[1].(map[string]any)
	if msg1["uuid"] != msgWithAttsUUID || msg2["uuid"] != msgEmptyAttsUUID {
		t.Fatalf("unexpected message order: %v, %v", msg1["uuid"], msg2["uuid"])
	}

	atts1, ok := msg1["attachments"].([]any)
	if !ok || len(atts1) != 2 {
		t.Fatalf("expected 2 attachments on first message, got %#v", msg1["attachments"])
	}
	firstAtt := atts1[0].(map[string]any)
	secondAtt := atts1[1].(map[string]any)
	if firstAtt["uuid"] != att1UUID || secondAtt["uuid"] != att2UUID {
		t.Fatalf("unexpected attachment order: %v, %v", firstAtt["uuid"], secondAtt["uuid"])
	}
	if firstAtt["original_filename"] != "first.png" || firstAtt["mime_type"] != "image/png" || firstAtt["external_media_id"] != extMediaID || firstAtt["status"] != models.AttachmentStatusReady {
		t.Fatalf("unexpected first attachment fields: %#v", firstAtt)
	}
	if secondAtt["original_filename"] != "second.pdf" || secondAtt["status"] != models.AttachmentStatusFailed {
		t.Fatalf("unexpected second attachment fields: %#v", secondAtt)
	}
	for _, attObj := range []map[string]any{firstAtt, secondAtt} {
		for _, forbiddenKey := range []string{"id", "tenant_id", "conversation_id", "message_id", "storage_disk", "storage_path", "last_error"} {
			if _, exists := attObj[forbiddenKey]; exists {
				t.Fatalf("attachment exposed forbidden key %q: %#v", forbiddenKey, attObj)
			}
		}
	}

	atts2, ok := msg2["attachments"].([]any)
	if !ok || len(atts2) != 0 {
		t.Fatalf("expected empty non-null attachments array on second message, got %#v", msg2["attachments"])
	}
}

func TestConversationsIndexAndShowExposeAdditiveAIAndUnreadProps(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Control State Agent", "conv-ai-state@example.test")
	inactiveUser := seedDashboardUser(t, client, "Inactive Control Agent", "conv-ai-state-inactive@example.test")
	tenant := seedDashboardTenant(t, ctx, "KOIOSOFT AI Props", "conv-ai-props", "#0f172a", "#38bdf8", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, tenant.ID, inactiveUser.ID, "agent", "offline", nil)

	baseTime := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	pauseTakeover := "human_takeover"
	pauseEscalated := "low_confidence"

	var (
		convHumanUUID         string
		convInactiveHumanUUID string
		convAIPausedUUID      string
		convAIActiveUUID      string
		convUnassignedUUID    string
		tc                    services.TenantContext
	)

	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		humanActive := models.Agent{
			TenantID:    tenant.ID,
			UUID:        "00000000-0000-4000-8000-000000005101",
			Kind:        models.AgentKindHuman,
			UserID:      &user.ID,
			DisplayName: "Active Human",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &humanActive); err != nil {
			return err
		}

		humanInactive := models.Agent{
			TenantID:    tenant.ID,
			UUID:        "00000000-0000-4000-8000-000000005102",
			Kind:        models.AgentKindHuman,
			UserID:      &inactiveUser.ID,
			DisplayName: "Inactive Human",
		}
		if err := model.Create(txCtx, &humanInactive); err != nil {
			return err
		}
		if err := model.Update(txCtx, &humanInactive, db.Values{"is_active": false}); err != nil {
			return err
		}

		aiAgent := models.Agent{
			TenantID:    tenant.ID,
			UUID:        "00000000-0000-4000-8000-000000005103",
			Kind:        models.AgentKindAI,
			DisplayName: "JEV AI",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return err
		}

		inb := models.Inbox{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000005201",
			Name:     "Support Chat",
			Channel:  models.InboxChannelLivechat,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &inb, inbox.Config{"widget_secret": "secret-ai-props-widget"}); err != nil {
			return err
		}

		contact := models.Contact{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000005301",
			Name:     "Ada Contact",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		seedConv := func(uuid string, agentID *int64, unread int, aiPaused bool, reason *string, offset time.Duration) error {
			lastMsg := baseTime.Add(offset)
			conv := models.Conversation{
				TenantID:        tenant.ID,
				UUID:            uuid,
				InboxID:         inb.ID,
				ContactID:       contact.ID,
				AssignedAgentID: agentID,
				Status:          models.ConversationStatusOpen,
				LastMessageAt:   &lastMsg,
				UnreadCount:     unread,
				AIPaused:        aiPaused,
				AIPauseReason:   reason,
			}
			return model.Create(txCtx, &conv)
		}

		convHumanUUID = "00000000-0000-4000-8000-000000005401"
		if err := seedConv(convHumanUUID, &humanActive.ID, 4, true, &pauseTakeover, 5*time.Minute); err != nil {
			return err
		}

		convInactiveHumanUUID = "00000000-0000-4000-8000-000000005402"
		if err := seedConv(convInactiveHumanUUID, &humanInactive.ID, 2, true, &pauseEscalated, 4*time.Minute); err != nil {
			return err
		}

		convAIPausedUUID = "00000000-0000-4000-8000-000000005403"
		if err := seedConv(convAIPausedUUID, &aiAgent.ID, 1, true, &pauseEscalated, 3*time.Minute); err != nil {
			return err
		}

		convAIActiveUUID = "00000000-0000-4000-8000-000000005404"
		if err := seedConv(convAIActiveUUID, &aiAgent.ID, 0, false, nil, 2*time.Minute); err != nil {
			return err
		}

		convUnassignedUUID = "00000000-0000-4000-8000-000000005405"
		return seedConv(convUnassignedUUID, nil, 7, false, nil, 1*time.Minute)
	}); err != nil {
		t.Fatalf("seed additive props fixtures: %v", err)
	}

	grantConversationRuntimePrivileges(t, ctx)

	authed := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	assertAdditiveFields := func(t *testing.T, item map[string]any, wantUnread int, wantPaused bool, wantReason any, wantState string) {
		t.Helper()
		if got, ok := item["unread_count"].(float64); !ok || int(got) != wantUnread {
			t.Fatalf("uuid=%v unread_count = %v, want %d", item["uuid"], item["unread_count"], wantUnread)
		}
		if got, ok := item["ai_paused"].(bool); !ok || got != wantPaused {
			t.Fatalf("uuid=%v ai_paused = %v, want %v", item["uuid"], item["ai_paused"], wantPaused)
		}
		if item["ai_pause_reason"] != wantReason {
			t.Fatalf("uuid=%v ai_pause_reason = %v, want %v", item["uuid"], item["ai_pause_reason"], wantReason)
		}
		if item["ai_control_state"] != wantState {
			t.Fatalf("uuid=%v ai_control_state = %v, want %q", item["uuid"], item["ai_control_state"], wantState)
		}
	}

	indexRes := authed.Get("/conversations").AssertOK()
	if strings.Contains(indexRes.Body, "secret-ai-props-widget") {
		t.Fatalf("response leaked inbox secret")
	}

	var indexPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(indexRes.Body), &indexPayload); err != nil {
		t.Fatalf("unmarshal index payload: %v", err)
	}

	convs := indexPayload.Props["conversations"].(map[string]any)
	rows := convs["data"].([]any)
	if len(rows) != 5 {
		t.Fatalf("expected 5 conversations, got %d", len(rows))
	}
	assertNoForbiddenSerializationKeys(t, rows, "conversations.data")

	byUUID := make(map[string]map[string]any, len(rows))
	for _, rawRow := range rows {
		row := rawRow.(map[string]any)
		byUUID[row["uuid"].(string)] = row
	}

	assertAdditiveFields(t, byUUID[convHumanUUID], 4, true, pauseTakeover, "human")
	assertAdditiveFields(t, byUUID[convInactiveHumanUUID], 2, true, pauseEscalated, "ai_paused")
	assertAdditiveFields(t, byUUID[convAIPausedUUID], 1, true, pauseEscalated, "ai_paused")
	assertAdditiveFields(t, byUUID[convAIActiveUUID], 0, false, nil, "ai_active")
	assertAdditiveFields(t, byUUID[convUnassignedUUID], 7, false, nil, "ai_active")

	// Verify Show also exposes the same additive fields on selected_conversation.
	showRes := authed.Get("/conversations/" + convAIPausedUUID).AssertOK()
	var showPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(showRes.Body), &showPayload); err != nil {
		t.Fatalf("unmarshal show payload: %v", err)
	}
	selected := showPayload.Props["selected_conversation"].(map[string]any)
	assertNoForbiddenSerializationKeys(t, selected, "selected_conversation")
	assertAdditiveFields(t, selected, 1, true, pauseEscalated, "ai_paused")
}

func TestConversationsIndexAndShowCombinedFiltersTabCountsAndFilteredTotal(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Filter User", "conv-filters-main@example.test")
	colleague := seedDashboardUser(t, client, "Colleague User", "conv-filters-colleague@example.test")
	inactiveUser := seedDashboardUser(t, client, "Inactive Filter User", "conv-filters-inactive@example.test")
	tenant := seedDashboardTenant(t, ctx, "KOIOSOFT Filters", "conv-filters-t1", "#0f172a", "#38bdf8", nil, true)
	seedDashboardMembership(t, ctx, tenant.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, tenant.ID, colleague.ID, "agent", "online", nil)
	seedDashboardMembership(t, ctx, tenant.ID, inactiveUser.ID, "agent", "offline", nil)

	now := time.Now().UTC().Truncate(time.Second)
	client.TravelTo(now)

	var (
		inboxWASupportUUID     string
		inboxEmailBillingUUID  string
		inboxLiveSupportUUID   string
		inactiveHumanAgentUUID string
		convMineOpenUUID       string
		convColleagueOpenUUID  string
		convUnassignedUUID     string
		convInactivePauseUUID  string
		convAIActiveUUID       string
		convClosedUUID         string
		tc                     services.TenantContext
	)

	if err := tc.WithTenantTx(ctx, tenant.ID, user.ID, func(txCtx context.Context) error {
		myHuman := models.Agent{
			TenantID:    tenant.ID,
			UUID:        "00000000-0000-4000-8000-000000006101",
			Kind:        models.AgentKindHuman,
			UserID:      &user.ID,
			DisplayName: "Me",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &myHuman); err != nil {
			return err
		}

		colleagueHuman := models.Agent{
			TenantID:    tenant.ID,
			UUID:        "00000000-0000-4000-8000-000000006102",
			Kind:        models.AgentKindHuman,
			UserID:      &colleague.ID,
			DisplayName: "Colleague",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &colleagueHuman); err != nil {
			return err
		}

		inactiveHuman := models.Agent{
			TenantID:    tenant.ID,
			UUID:        "00000000-0000-4000-8000-000000006103",
			Kind:        models.AgentKindHuman,
			UserID:      &inactiveUser.ID,
			DisplayName: "Old Inactive Me",
		}
		if err := model.Create(txCtx, &inactiveHuman); err != nil {
			return err
		}
		if err := model.Update(txCtx, &inactiveHuman, db.Values{"is_active": false}); err != nil {
			return err
		}
		inactiveHumanAgentUUID = inactiveHuman.UUID

		aiAgent := models.Agent{
			TenantID:    tenant.ID,
			UUID:        "00000000-0000-4000-8000-000000006104",
			Kind:        models.AgentKindAI,
			DisplayName: "JEV",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return err
		}

		waInbox := models.Inbox{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000006201",
			Name:     "WA Support",
			Channel:  models.InboxChannelWhatsApp,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &waInbox, inbox.Config{}); err != nil {
			return err
		}
		inboxWASupportUUID = waInbox.UUID

		emailInbox := models.Inbox{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000006202",
			Name:     "Email Billing",
			Channel:  models.InboxChannelEmail,
			Category: "billing",
		}
		if _, err := inbox.Create(txCtx, &emailInbox, inbox.Config{}); err != nil {
			return err
		}
		inboxEmailBillingUUID = emailInbox.UUID

		liveInbox := models.Inbox{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000006203",
			Name:     "Live Support",
			Channel:  models.InboxChannelLivechat,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &liveInbox, inbox.Config{}); err != nil {
			return err
		}
		inboxLiveSupportUUID = liveInbox.UUID

		c1Email := "100%_real@example.test"
		c1Phone := "+5215551112222"
		c1 := models.Contact{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000006301",
			Name:     "VIP_Customer 50%",
			Email:    &c1Email,
			Phone:    &c1Phone,
		}
		if err := model.Create(txCtx, &c1); err != nil {
			return err
		}

		c2Email := "other@example.test"
		c2 := models.Contact{
			TenantID: tenant.ID,
			UUID:     "00000000-0000-4000-8000-000000006302",
			Name:     "Regular Customer",
			Email:    &c2Email,
		}
		if err := model.Create(txCtx, &c2); err != nil {
			return err
		}

		expiringWindow := now.Add(2 * time.Hour)
		expiredWindow := now.Add(-1 * time.Hour)
		healthyWindow := now.Add(10 * time.Hour)

		// 1. Mine + open + WA support + human + expiring window + literal % in subject/contact
		subj1 := "Refund 50% request"
		t1 := now.Add(-1 * time.Minute)
		conv1 := models.Conversation{
			TenantID:                 tenant.ID,
			UUID:                     "00000000-0000-4000-8000-000000006401",
			InboxID:                  waInbox.ID,
			ContactID:                c1.ID,
			AssignedAgentID:          &myHuman.ID,
			Status:                   models.ConversationStatusOpen,
			Subject:                  &subj1,
			MessagingWindowExpiresAt: &expiringWindow,
			LastMessageAt:            &t1,
		}
		if err := model.Create(txCtx, &conv1); err != nil {
			return err
		}
		convMineOpenUUID = conv1.UUID

		// 2. Open assigned to colleague (open, NOT mine, NOT unassigned) + WA support + healthy window
		subj2 := "Colleague ticket"
		t2 := now.Add(-2 * time.Minute)
		conv2 := models.Conversation{
			TenantID:                 tenant.ID,
			UUID:                     "00000000-0000-4000-8000-000000006402",
			InboxID:                  waInbox.ID,
			ContactID:                c2.ID,
			AssignedAgentID:          &colleagueHuman.ID,
			Status:                   models.ConversationStatusOpen,
			Subject:                  &subj2,
			MessagingWindowExpiresAt: &healthyWindow,
			LastMessageAt:            &t2,
		}
		if err := model.Create(txCtx, &conv2); err != nil {
			return err
		}
		convColleagueOpenUUID = conv2.UUID

		// 3. Unassigned (null agent) + open + Livechat support + expired window
		subj3 := "Expired chat"
		t3 := now.Add(-3 * time.Minute)
		conv3 := models.Conversation{
			TenantID:                 tenant.ID,
			UUID:                     "00000000-0000-4000-8000-000000006403",
			InboxID:                  liveInbox.ID,
			ContactID:                c2.ID,
			Status:                   models.ConversationStatusOpen,
			Subject:                  &subj3,
			MessagingWindowExpiresAt: &expiredWindow,
			LastMessageAt:            &t3,
		}
		if err := model.Create(txCtx, &conv3); err != nil {
			return err
		}
		convUnassignedUUID = conv3.UUID

		// 4. Unassigned via inactive human agent + ai_paused=true + WA support
		subj4 := "Handoff from inactive agent"
		t4 := now.Add(-4 * time.Minute)
		pauseReason := "handoff"
		conv4 := models.Conversation{
			TenantID:        tenant.ID,
			UUID:            "00000000-0000-4000-8000-000000006404",
			InboxID:         waInbox.ID,
			ContactID:       c2.ID,
			AssignedAgentID: &inactiveHuman.ID,
			Status:          models.ConversationStatusOpen,
			Subject:         &subj4,
			AIPaused:        true,
			AIPauseReason:   &pauseReason,
			LastMessageAt:   &t4,
		}
		if err := model.Create(txCtx, &conv4); err != nil {
			return err
		}
		convInactivePauseUUID = conv4.UUID

		// 5. Open AI active (NOT mine, NOT unassigned) + Email billing
		subj5 := "Invoice check"
		t5 := now.Add(-5 * time.Minute)
		conv5 := models.Conversation{
			TenantID:        tenant.ID,
			UUID:            "00000000-0000-4000-8000-000000006405",
			InboxID:         emailInbox.ID,
			ContactID:       c2.ID,
			AssignedAgentID: &aiAgent.ID,
			Status:          models.ConversationStatusOpen,
			Subject:         &subj5,
			LastMessageAt:   &t5,
		}
		if err := model.Create(txCtx, &conv5); err != nil {
			return err
		}
		convAIActiveUUID = conv5.UUID

		// 6. Closed (resolved) + Email billing + body contains secret search term
		subj6 := "Resolved billing"
		t6 := now.Add(-6 * time.Minute)
		conv6 := models.Conversation{
			TenantID:      tenant.ID,
			UUID:          "00000000-0000-4000-8000-000000006406",
			InboxID:       emailInbox.ID,
			ContactID:     c2.ID,
			Status:        models.ConversationStatusResolved,
			Subject:       &subj6,
			LastMessageAt: &t6,
		}
		if err := model.Create(txCtx, &conv6); err != nil {
			return err
		}
		convClosedUUID = conv6.UUID

		// Message body is matched by q search.
		bodyOnlyMsg := models.Message{
			TenantID:       tenant.ID,
			UUID:           "00000000-0000-4000-8000-000000006501",
			ConversationID: conv6.ID,
			Direction:      models.MessageDirectionInbound,
			SenderType:     models.MessageSenderTypeContact,
			Body:           "bodyonlytoken50%",
			DeliveryStatus: models.MessageDeliveryStatusSent,
		}
		return model.Create(txCtx, &bodyOnlyMsg)
	}); err != nil {
		t.Fatalf("seed filter fixtures: %v", err)
	}

	grantConversationRuntimePrivileges(t, ctx)

	authed := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant.ID})

	assertTabCounts := func(t *testing.T, payload conversationsInertiaPayload, wantOpen, wantUnassigned, wantMine, wantClosed int) {
		t.Helper()
		tcMap, ok := payload.Props["tab_counts"].(map[string]any)
		if !ok {
			t.Fatalf("expected tab_counts map, got %T", payload.Props["tab_counts"])
		}
		if len(tcMap) != 4 {
			t.Fatalf("expected exactly 4 keys in tab_counts, got %#v", tcMap)
		}
		checks := map[string]int{
			"open":       wantOpen,
			"unassigned": wantUnassigned,
			"mine":       wantMine,
			"closed":     wantClosed,
		}
		for k, want := range checks {
			got, ok := tcMap[k].(float64)
			if !ok || int(got) != want {
				t.Fatalf("tab_counts[%q] = %v, want %d (full: %#v)", k, tcMap[k], want, tcMap)
			}
		}
	}

	// assertStatusCounts verifies the additive status_counts prop is emitted on
	// every Conversations/Index response with the exact open/abandoned/resolved keys.
	assertStatusCounts := func(t *testing.T, payload conversationsInertiaPayload) map[string]any {
		t.Helper()
		scMap, ok := payload.Props["status_counts"].(map[string]any)
		if !ok {
			t.Fatalf("expected status_counts map, got %T", payload.Props["status_counts"])
		}
		if len(scMap) != 3 {
			t.Fatalf("expected exactly 3 keys in status_counts, got %#v", scMap)
		}
		for _, key := range []string{"open", "abandoned", "resolved"} {
			if _, ok := scMap[key].(float64); !ok {
				t.Fatalf("status_counts[%q] missing or non-numeric (full: %#v)", key, scMap)
			}
		}
		return scMap
	}

	assertFilteredTotalMatchesPagination := func(t *testing.T, payload conversationsInertiaPayload, want int) []string {
		t.Helper()
		convs := payload.Props["conversations"].(map[string]any)
		pagTotal := int(convs["total"].(float64))
		filteredTotal := int(payload.Props["filtered_total"].(float64))
		if pagTotal != want || filteredTotal != want {
			t.Fatalf("filtered_total=%d pagination.total=%d, want both %d", filteredTotal, pagTotal, want)
		}
		rawItems := convs["data"].([]any)
		uuids := make([]string, 0, len(rawItems))
		for _, item := range rawItems {
			uuids = append(uuids, item.(map[string]any)["uuid"].(string))
		}
		return uuids
	}

	// 1. Default unfiltered request: tab_counts covers all 6 tenant conversations.
	// open=5 (conv1..5), unassigned=2 (conv3, conv4), mine=1 (conv1), closed=1 (conv6)
	resAll := authed.Get("/conversations").AssertOK()
	var pAll conversationsInertiaPayload
	if err := json.Unmarshal([]byte(resAll.Body), &pAll); err != nil {
		t.Fatalf("unmarshal pAll: %v", err)
	}
	assertTabCounts(t, pAll, 5, 2, 1, 1)
	scAll := assertStatusCounts(t, pAll)
	if int(scAll["open"].(float64)) != 5 {
		t.Fatalf("status_counts[open] = %v, want 5 (full: %#v)", scAll["open"], scAll)
	}
	assertFilteredTotalMatchesPagination(t, pAll, 6)

	// 2. Switching tab keeps tab_counts invariant over the same base scope, while updating list and filtered_total.
	baseQuery := "/conversations?category=support&channels=" + url.QueryEscape("whatsapp,livechat")
	resTabUnassigned := authed.Get(baseQuery + "&tab=unassigned").AssertOK()
	var pTabUnassigned conversationsInertiaPayload
	if err := json.Unmarshal([]byte(resTabUnassigned.Body), &pTabUnassigned); err != nil {
		t.Fatalf("unmarshal pTabUnassigned: %v", err)
	}
	// Base scope (category=support AND channels in whatsapp,livechat): conv1, conv2, conv3, conv4
	// open=4, unassigned=2 (conv3, conv4), mine=1 (conv1), closed=0
	assertTabCounts(t, pTabUnassigned, 4, 2, 1, 0)
	gotUnassigned := assertFilteredTotalMatchesPagination(t, pTabUnassigned, 2)
	if gotUnassigned[0] != convUnassignedUUID || gotUnassigned[1] != convInactivePauseUUID {
		t.Fatalf("tab=unassigned returned %v, want [%s, %s]", gotUnassigned, convUnassignedUUID, convInactivePauseUUID)
	}

	resTabMine := authed.Get(baseQuery + "&tab=mine").AssertOK()
	var pTabMine conversationsInertiaPayload
	if err := json.Unmarshal([]byte(resTabMine.Body), &pTabMine); err != nil {
		t.Fatalf("unmarshal pTabMine: %v", err)
	}
	assertTabCounts(t, pTabMine, 4, 2, 1, 0)
	gotMine := assertFilteredTotalMatchesPagination(t, pTabMine, 1)
	if gotMine[0] != convMineOpenUUID {
		t.Fatalf("tab=mine returned %v, want [%s]", gotMine, convMineOpenUUID)
	}

	// 3. Show (/conversations/{uuid}) uses the same shared combined-filter contract, tab_counts, and filtered_total.
	showRes := authed.Get("/conversations/" + convClosedUUID + "?inbox_uuids=" + url.QueryEscape(inboxWASupportUUID+","+inboxEmailBillingUUID) + "&tab=open").AssertOK()
	var pShow conversationsInertiaPayload
	if err := json.Unmarshal([]byte(showRes.Body), &pShow); err != nil {
		t.Fatalf("unmarshal pShow: %v", err)
	}
	// Base scope (WA + Email): conv1, conv2, conv4, conv5 (open), conv6 (closed) -> open=4, unassigned=1 (conv4), mine=1 (conv1), closed=1 (conv6)
	assertTabCounts(t, pShow, 4, 1, 1, 1)
	assertFilteredTotalMatchesPagination(t, pShow, 4)
	if pShow.Props["selected_conversation"].(map[string]any)["uuid"] != convClosedUUID {
		t.Fatalf("expected selected_conversation=%s", convClosedUUID)
	}

	// 4. ai_state and window filters combine with tab_counts and filtered_total.
	expRes := authed.Get("/conversations?window=expiring&ai_state=human").AssertOK()
	var pExp conversationsInertiaPayload
	if err := json.Unmarshal([]byte(expRes.Body), &pExp); err != nil {
		t.Fatalf("unmarshal pExp: %v", err)
	}
	assertTabCounts(t, pExp, 1, 0, 1, 0)
	gotExp := assertFilteredTotalMatchesPagination(t, pExp, 1)
	if gotExp[0] != convMineOpenUUID {
		t.Fatalf("window=expiring&ai_state=human returned %v, want [%s]", gotExp, convMineOpenUUID)
	}

	// 5. q escapes literal % and _ and matches messages.body.
	qLiteralRes := authed.Get("/conversations?q=" + url.QueryEscape("VIP_Customer 50%")).AssertOK()
	var pQLiteral conversationsInertiaPayload
	if err := json.Unmarshal([]byte(qLiteralRes.Body), &pQLiteral); err != nil {
		t.Fatalf("unmarshal pQLiteral: %v", err)
	}
	gotQLit := assertFilteredTotalMatchesPagination(t, pQLiteral, 1)
	if gotQLit[0] != convMineOpenUUID {
		t.Fatalf("literal q returned %v, want [%s]", gotQLit, convMineOpenUUID)
	}

	qBodyRes := authed.Get("/conversations?q=bodyonlytoken50%25").AssertOK()
	var pQBody conversationsInertiaPayload
	if err := json.Unmarshal([]byte(qBodyRes.Body), &pQBody); err != nil {
		t.Fatalf("unmarshal pQBody: %v", err)
	}
	assertTabCounts(t, pQBody, 0, 0, 0, 1)
	gotQBody := assertFilteredTotalMatchesPagination(t, pQBody, 1)
	if gotQBody[0] != convClosedUUID {
		t.Fatalf("body q returned %v, want [%s]", gotQBody, convClosedUUID)
	}

	// 6. assigned_agent_uuid for an inactive agent produces consistent tab_counts and filtered_total / pagination.total.
	inactiveAgentRes := authed.Get("/conversations?assigned_agent_uuid=" + url.QueryEscape(inactiveHumanAgentUUID)).AssertOK()
	var pInactiveAgent conversationsInertiaPayload
	if err := json.Unmarshal([]byte(inactiveAgentRes.Body), &pInactiveAgent); err != nil {
		t.Fatalf("unmarshal pInactiveAgent: %v", err)
	}
	assertTabCounts(t, pInactiveAgent, 1, 1, 0, 0)
	gotInactiveAgent := assertFilteredTotalMatchesPagination(t, pInactiveAgent, 1)
	if gotInactiveAgent[0] != convInactivePauseUUID {
		t.Fatalf("assigned_agent_uuid=%s returned %v, want [%s]", inactiveHumanAgentUUID, gotInactiveAgent, convInactivePauseUUID)
	}

	inactiveAgentUnassignedRes := authed.Get("/conversations?assigned_agent_uuid=" + url.QueryEscape(inactiveHumanAgentUUID) + "&tab=unassigned").AssertOK()
	var pInactiveAgentUnassigned conversationsInertiaPayload
	if err := json.Unmarshal([]byte(inactiveAgentUnassignedRes.Body), &pInactiveAgentUnassigned); err != nil {
		t.Fatalf("unmarshal pInactiveAgentUnassigned: %v", err)
	}
	assertTabCounts(t, pInactiveAgentUnassigned, 1, 1, 0, 0)
	gotInactiveAgentUnassigned := assertFilteredTotalMatchesPagination(t, pInactiveAgentUnassigned, 1)
	if gotInactiveAgentUnassigned[0] != convInactivePauseUUID {
		t.Fatalf("assigned_agent_uuid=%s&tab=unassigned returned %v, want [%s]", inactiveHumanAgentUUID, gotInactiveAgentUnassigned, convInactivePauseUUID)
	}

	// Unused locals check: verify inboxLiveSupportUUID, convColleagueOpenUUID, convAIActiveUUID are part of expected counts.
	_ = inboxLiveSupportUUID
	_ = convColleagueOpenUUID
	_ = convAIActiveUUID
}

func TestConversationsShowIncludesSanitizedAITurnTracesAndIndexOmitsKey(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Trace Agent", "conv-trace-alice@example.test")
	otherUser := seedDashboardUser(t, client, "Trace Foreign", "conv-trace-bob@example.test")

	tenant1 := seedDashboardTenant(t, ctx, "Trace Tenant", "conv-trace-t1", "#0f172a", "#38bdf8", nil, true)
	tenant2 := seedDashboardTenant(t, ctx, "Foreign Trace Tenant", "conv-trace-t2", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant1.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, tenant2.ID, otherUser.ID, "admin", "online", nil)

	var (
		convWithTracesUUID  string
		convEmptyTracesUUID string
		foreignConvUUID     string
		triggerMsgUUID      string
		responseMsgUUID     string
		newestTurnUUID      string
		oldestTurnUUID      string
		tc                  services.TenantContext
	)

	baseTime := time.Date(2026, time.December, 29, 12, 0, 0, 0, time.UTC)

	if err := tc.WithTenantTx(ctx, tenant1.ID, user.ID, func(txCtx context.Context) error {
		aiAgent := models.Agent{
			TenantID:    tenant1.ID,
			UUID:        "00000000-0000-4000-8000-000000001101",
			Kind:        models.AgentKindAI,
			DisplayName: "Sofía",
			IsActive:    true,
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return err
		}

		inb := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000001201",
			Name:     "Trace Inbox",
			Channel:  models.InboxChannelWhatsApp,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &inb, inbox.Config{"access_token": "trace-inbox-secret"}); err != nil {
			return err
		}

		contact := models.Contact{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000001301",
			Name:     "Trace Contact",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		conv1 := models.Conversation{
			TenantID:        tenant1.ID,
			UUID:            "00000000-0000-4000-8000-000000001401",
			InboxID:         inb.ID,
			ContactID:       contact.ID,
			AssignedAgentID: &aiAgent.ID,
			Status:          models.ConversationStatusOpen,
		}
		if err := model.Create(txCtx, &conv1); err != nil {
			return err
		}
		convWithTracesUUID = conv1.UUID

		conv2 := models.Conversation{
			TenantID:        tenant1.ID,
			UUID:            "00000000-0000-4000-8000-000000001402",
			InboxID:         inb.ID,
			ContactID:       contact.ID,
			AssignedAgentID: &aiAgent.ID,
			Status:          models.ConversationStatusOpen,
		}
		if err := model.Create(txCtx, &conv2); err != nil {
			return err
		}
		convEmptyTracesUUID = conv2.UUID

		trig := models.Message{
			TenantID:        tenant1.ID,
			UUID:            "00000000-0000-4000-8000-000000001501",
			ConversationID:  conv1.ID,
			Direction:       models.MessageDirectionInbound,
			SenderType:      models.MessageSenderTypeContact,
			Body:            "Hello AI",
			DeliveryStatus:  models.MessageDeliveryStatusSent,
			ChannelMetadata: db.NewJSON(map[string]any{}),
		}
		if err := model.Create(txCtx, &trig); err != nil {
			return err
		}
		triggerMsgUUID = trig.UUID

		respMsg := models.Message{
			TenantID:        tenant1.ID,
			UUID:            "00000000-0000-4000-8000-000000001502",
			ConversationID:  conv1.ID,
			Direction:       models.MessageDirectionOutbound,
			SenderType:      models.MessageSenderTypeAgent,
			SenderAgentID:   &aiAgent.ID,
			Body:            "Hi there!",
			DeliveryStatus:  models.MessageDeliveryStatusSent,
			ChannelMetadata: db.NewJSON(map[string]any{}),
		}
		if err := model.Create(txCtx, &respMsg); err != nil {
			return err
		}
		responseMsgUUID = respMsg.UUID

		// Insert 55 turns (turns 0..54); newest 50 (54 down to 5) must be returned.
		for i := range 55 {
			turnUUID := fmt.Sprintf("00000000-0000-4000-8000-%012d", 2000+i)
			createdAt := baseTime.Add(time.Duration(i) * time.Minute)
			if i == 0 {
				oldestTurnUUID = turnUUID
			}
			if i == 54 {
				newestTurnUUID = turnUUID
			}

			var trigID, respID, agentID *int64
			outcome := models.AITurnLogOutcomeSent
			var jevVerdict *string
			var reason *string
			var retrievalMode *string
			var lastErr *string
			chunksJSON := "[]"

			if i == 54 {
				trigID = &trig.ID
				respID = &respMsg.ID
				agentID = &aiAgent.ID
				outcome = models.AITurnLogOutcomeHandoffHuman
				v := "handoff_human"
				jevVerdict = &v
				r := "Escalated tenant_id=999 agent_id=888 /var/app/secret.key Authorization: Bearer sk-or-v1-trace-secret-token"
				reason = &r
				rm := models.AITurnLogRetrievalModeHybrid
				retrievalMode = &rm
				le := "raw-provider-error-must-never-appear-sk-or-v1-fatal"
				lastErr = &le
				chunksJSON = `[{
					"item_uuid": "00000000-0000-4000-8000-000000003001",
					"collection_uuid": "00000000-0000-4000-8000-000000003002",
					"chunk_index": 2,
					"source": "tenants/1/knowledge/12/manual.pdf",
					"score": 0.875,
					"item_id": 777,
					"collection_id": 888,
					"embedding": [0.111, 0.222, 0.333],
					"storage_path": "/srv/storage/private.pdf",
					"api_key": "sk-proj-chunk-secret"
				}]`
			}

			if _, err := db.Exec(txCtx, `
				INSERT INTO ai_turn_logs (
					tenant_id, uuid, conversation_id, trigger_message_id, response_message_id,
					agent_id, outcome, jev_verdict, retry_count, total_tokens, total_latency_ms,
					retrieval_mode, retrieved_chunks, reason, last_error, created_at
				)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?, ?, ?)
			`,
				tenant1.ID, turnUUID, conv1.ID, trigID, respID,
				agentID, outcome, jevVerdict, 1, 350, 640,
				retrievalMode, chunksJSON, reason, lastErr, createdAt,
			); err != nil {
				return err
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("seed tenant1 trace fixture: %v", err)
	}

	if err := tc.WithTenantTx(ctx, tenant2.ID, otherUser.ID, func(txCtx context.Context) error {
		fInbox := models.Inbox{
			TenantID: tenant2.ID,
			UUID:     "00000000-0000-4000-8000-000000009201",
			Name:     "Foreign Trace Inbox",
			Channel:  models.InboxChannelWhatsApp,
		}
		if _, err := inbox.Create(txCtx, &fInbox, inbox.Config{"access_token": "foreign-trace-secret"}); err != nil {
			return err
		}
		fContact := models.Contact{
			TenantID: tenant2.ID,
			UUID:     "00000000-0000-4000-8000-000000009301",
			Name:     "Foreign Trace Contact",
		}
		if err := model.Create(txCtx, &fContact); err != nil {
			return err
		}
		fConv := models.Conversation{
			TenantID:  tenant2.ID,
			UUID:      "00000000-0000-4000-8000-000000009401",
			InboxID:   fInbox.ID,
			ContactID: fContact.ID,
			Status:    models.ConversationStatusOpen,
		}
		if err := model.Create(txCtx, &fConv); err != nil {
			return err
		}
		foreignConvUUID = fConv.UUID

		foreignTurn := models.AITurnLog{
			TenantID:       tenant2.ID,
			UUID:           "00000000-0000-4000-8000-000000009999",
			ConversationID: fConv.ID,
			Outcome:        models.AITurnLogOutcomeSent,
		}
		return model.Create(txCtx, &foreignTurn)
	}); err != nil {
		t.Fatalf("seed tenant2 foreign trace fixture: %v", err)
	}

	authed := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant1.ID})

	// 1. Index (/conversations) omits ai_turn_traces key entirely.
	indexRes := authed.Get("/conversations").AssertOK()
	var indexPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(indexRes.Body), &indexPayload); err != nil {
		t.Fatalf("unmarshal index payload: %v", err)
	}
	if _, exists := indexPayload.Props["ai_turn_traces"]; exists {
		t.Fatalf("GET /conversations must omit ai_turn_traces key completely, got %#v", indexPayload.Props["ai_turn_traces"])
	}

	// 2. Show (/conversations/{uuid}) includes latest 50 sanitized traces newest-first.
	showRes := authed.Get("/conversations/" + convWithTracesUUID).AssertOK()
	for _, secret := range []string{
		"raw-provider-error-must-never-appear-sk-or-v1-fatal",
		"sk-or-v1-trace-secret-token",
		"/var/app/secret.key",
		"tenant_id=999",
		"agent_id=888",
		"tenants/1/knowledge/12/manual.pdf",
		"0.111",
		"sk-proj-chunk-secret",
		"/srv/storage/private.pdf",
		"00000000-0000-4000-8000-000000009999",
		oldestTurnUUID,
	} {
		if strings.Contains(showRes.Body, secret) {
			t.Fatalf("GET /conversations/{uuid} leaked %q", secret)
		}
	}

	var showPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(showRes.Body), &showPayload); err != nil {
		t.Fatalf("unmarshal show payload: %v", err)
	}
	traces, ok := showPayload.Props["ai_turn_traces"].([]any)
	if !ok {
		t.Fatalf("expected props.ai_turn_traces array, got %#v", showPayload.Props["ai_turn_traces"])
	}
	if len(traces) != 50 {
		t.Fatalf("len(ai_turn_traces) = %d, want 50", len(traces))
	}

	allowedTraceKeys := map[string]bool{
		"uuid":                  true,
		"trigger_message_uuid":  true,
		"response_message_uuid": true,
		"agent_name":            true,
		"outcome":               true,
		"jev_verdict":           true,
		"reason":                true,
		"retrieval_mode":        true,
		"retrieved_chunks":      true,
		"retry_count":           true,
		"total_tokens":          true,
		"total_latency_ms":      true,
		"created_at":            true,
	}
	allowedChunkKeys := map[string]bool{
		"item_uuid":       true,
		"item_title":      true,
		"collection_uuid": true,
		"chunk_index":     true,
		"source":          true,
		"score":           true,
	}

	for i, rawTrace := range traces {
		traceMap := rawTrace.(map[string]any)
		if len(traceMap) != len(allowedTraceKeys) {
			t.Fatalf("trace[%d] key count = %d, want %d: %#v", i, len(traceMap), len(allowedTraceKeys), traceMap)
		}
		for k := range traceMap {
			if !allowedTraceKeys[k] {
				t.Fatalf("trace[%d] exposed unexpected key %q", i, k)
			}
		}
	}

	firstTrace := traces[0].(map[string]any)
	if firstTrace["uuid"] != newestTurnUUID {
		t.Fatalf("traces[0].uuid = %v, want newest %s", firstTrace["uuid"], newestTurnUUID)
	}
	if firstTrace["trigger_message_uuid"] != triggerMsgUUID || firstTrace["response_message_uuid"] != responseMsgUUID {
		t.Fatalf("unexpected message UUIDs on traces[0]: %#v", firstTrace)
	}
	if firstTrace["agent_name"] != "Sofía" {
		t.Fatalf("traces[0].agent_name = %v, want Sofía", firstTrace["agent_name"])
	}
	if firstTrace["outcome"] != models.AITurnLogOutcomeHandoffHuman || firstTrace["jev_verdict"] != "handoff_human" {
		t.Fatalf("unexpected outcome/verdict on traces[0]: %#v", firstTrace)
	}
	if firstTrace["retrieval_mode"] != models.AITurnLogRetrievalModeHybrid {
		t.Fatalf("traces[0].retrieval_mode = %v, want hybrid", firstTrace["retrieval_mode"])
	}

	chunks := firstTrace["retrieved_chunks"].([]any)
	if len(chunks) != 1 {
		t.Fatalf("traces[0].retrieved_chunks len = %d, want 1", len(chunks))
	}
	chunk0 := chunks[0].(map[string]any)
	if len(chunk0) != len(allowedChunkKeys) {
		t.Fatalf("chunk0 key count = %d, want %d: %#v", len(chunk0), len(allowedChunkKeys), chunk0)
	}
	for k := range chunk0 {
		if !allowedChunkKeys[k] {
			t.Fatalf("chunk0 exposed unexpected key %q", k)
		}
	}
	if chunk0["item_uuid"] != "00000000-0000-4000-8000-000000003001" ||
		chunk0["item_title"] != "Snippet #3" ||
		chunk0["collection_uuid"] != "00000000-0000-4000-8000-000000003002" ||
		chunk0["source"] != "[REDACTED]" {
		t.Fatalf("unexpected projected chunk0: %#v", chunk0)
	}

	// Second trace (index 1, turn 53) has NULL joins -> trigger_message_uuid, response_message_uuid, agent_name are null.
	secondTrace := traces[1].(map[string]any)
	if secondTrace["trigger_message_uuid"] != nil || secondTrace["response_message_uuid"] != nil || secondTrace["agent_name"] != nil {
		t.Fatalf("expected null join fields on traces[1], got %#v", secondTrace)
	}

	// 3. Conversation with 0 turn logs returns empty array [] (not null).
	emptyRes := authed.Get("/conversations/" + convEmptyTracesUUID).AssertOK()
	var emptyPayload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(emptyRes.Body), &emptyPayload); err != nil {
		t.Fatalf("unmarshal empty show payload: %v", err)
	}
	emptyTraces, ok := emptyPayload.Props["ai_turn_traces"].([]any)
	if !ok || len(emptyTraces) != 0 {
		t.Fatalf("expected empty [] ai_turn_traces array, got %#v", emptyPayload.Props["ai_turn_traces"])
	}

	// 4. Foreign conversation returns 404.
	authed.Get("/conversations/" + foreignConvUUID).AssertStatus(http.StatusNotFound)
}

func TestConversationsShowEnrichesAITurnTraceChunkTitlesWithTenantIsolation(t *testing.T) {
	client := newConversationsTestClient(t)
	ctx := client.Context()

	user := seedDashboardUser(t, client, "Trace Title Agent", "conv-trace-title-alice@example.test")
	otherUser := seedDashboardUser(t, client, "Trace Title Foreign", "conv-trace-title-bob@example.test")

	tenant1 := seedDashboardTenant(t, ctx, "KOIOSOFT", "koiosoft-trace-title", "#0f172a", "#38bdf8", nil, true)
	tenant2 := seedDashboardTenant(t, ctx, "DEMO Tenant", "demo-trace-title", "#111111", "#222222", nil, true)
	seedDashboardMembership(t, ctx, tenant1.ID, user.ID, "admin", "online", nil)
	seedDashboardMembership(t, ctx, tenant2.ID, otherUser.ID, "admin", "online", nil)

	const (
		validItemUUID     = "00000000-0000-4000-8000-000000006001"
		longDirtyItemUUID = "00000000-0000-4000-8000-000000006002"
		blankItemUUID     = "00000000-0000-4000-8000-000000006003"
		missingItemUUID   = "00000000-0000-4000-8000-000000006004"
		foreignItemUUID   = "00000000-0000-4000-8000-000000006005"
		collectionUUID    = "00000000-0000-4000-8000-000000006101"
	)

	var (
		convUUID string
		turnUUID string
		tc       services.TenantContext
	)

	longDirtyTitle := "Guía /var/app/secret.txt sk-or-v1-secretkey12345 " + strings.Repeat("á", 170)

	if err := tc.WithTenantTx(ctx, tenant1.ID, user.ID, func(txCtx context.Context) error {
		inb := models.Inbox{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000006201",
			Name:     "Title Trace Inbox",
			Channel:  models.InboxChannelWhatsApp,
			Category: "support",
		}
		if _, err := inbox.Create(txCtx, &inb, inbox.Config{"access_token": "title-trace-secret"}); err != nil {
			return err
		}

		contact := models.Contact{
			TenantID: tenant1.ID,
			UUID:     "00000000-0000-4000-8000-000000006301",
			Name:     "Title Trace Contact",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		conv := models.Conversation{
			TenantID:  tenant1.ID,
			UUID:      "00000000-0000-4000-8000-000000006401",
			InboxID:   inb.ID,
			ContactID: contact.ID,
			Status:    models.ConversationStatusOpen,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}
		convUUID = conv.UUID

		col := models.KnowledgeCollection{
			TenantID:   tenant1.ID,
			UUID:       collectionUUID,
			Name:       "Business Snippets",
			Slug:       "business-snippets-t1",
			Kind:       models.KnowledgeCollectionKindBusinessSnippets,
			Visibility: models.KnowledgeCollectionVisibilityAIOnly,
			IsActive:   true,
		}
		if err := model.Create(txCtx, &col); err != nil {
			return err
		}

		items := []models.KnowledgeItem{
			{
				TenantID:      tenant1.ID,
				UUID:          validItemUUID,
				CollectionID:  col.ID,
				Slug:          "returns-policy",
				Title:         "Política de Devoluciones",
				Content:       "Returns within 30 days.",
				InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
				ContentHash:   services.ComputeKnowledgeContentHash("Política de Devoluciones", "Returns within 30 days.", models.KnowledgeItemInjectionModeOnDemand),
				IndexStatus:   models.KnowledgeItemIndexStatusReady,
			},
			{
				TenantID:      tenant1.ID,
				UUID:          longDirtyItemUUID,
				CollectionID:  col.ID,
				Slug:          "long-dirty",
				Title:         longDirtyTitle,
				Content:       "Long dirty item content.",
				InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
				ContentHash:   services.ComputeKnowledgeContentHash(longDirtyTitle, "Long dirty item content.", models.KnowledgeItemInjectionModeOnDemand),
				IndexStatus:   models.KnowledgeItemIndexStatusReady,
			},
			{
				TenantID:      tenant1.ID,
				UUID:          blankItemUUID,
				CollectionID:  col.ID,
				Slug:          "blank-title",
				Title:         "   \n\t  ",
				Content:       "Blank title item content.",
				InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
				ContentHash:   services.ComputeKnowledgeContentHash("   \n\t  ", "Blank title item content.", models.KnowledgeItemInjectionModeOnDemand),
				IndexStatus:   models.KnowledgeItemIndexStatusReady,
			},
		}
		for i := range items {
			if err := model.Create(txCtx, &items[i]); err != nil {
				return err
			}
		}

		turnUUID = "00000000-0000-4000-8000-000000006501"
		chunksJSON := fmt.Sprintf(`[
			{"item_uuid": %q, "collection_uuid": %q, "chunk_index": 0, "source": "hybrid", "score": 0.91},
			{"item_uuid": %q, "collection_uuid": %q, "chunk_index": 1, "source": "hybrid", "score": 0.85},
			{"item_uuid": %q, "collection_uuid": %q, "chunk_index": 2, "source": "hybrid", "score": 0.72},
			{"item_uuid": %q, "collection_uuid": %q, "chunk_index": 3, "source": "hybrid", "score": 0.61},
			{"item_uuid": %q, "collection_uuid": %q, "chunk_index": 4, "source": "hybrid", "score": 0.55},
			{"item_uuid": "not-a-valid-uuid", "collection_uuid": %q, "chunk_index": 5, "source": "hybrid", "score": 0.44},
			{"item_uuid": "bad-uuid-neg", "collection_uuid": %q, "chunk_index": -1, "source": "hybrid", "score": 0.33}
		]`, strings.ToUpper(validItemUUID), collectionUUID, longDirtyItemUUID, collectionUUID, blankItemUUID, collectionUUID, missingItemUUID, collectionUUID, foreignItemUUID, collectionUUID, collectionUUID, collectionUUID)

		_, err := db.Exec(txCtx, `
			INSERT INTO ai_turn_logs (
				tenant_id, uuid, conversation_id, outcome, retrieval_mode, retrieved_chunks
			)
			VALUES (?, ?, ?, ?, ?, ?::jsonb)
		`, tenant1.ID, turnUUID, conv.ID, models.AITurnLogOutcomeSent, models.AITurnLogRetrievalModeHybrid, chunksJSON)
		return err
	}); err != nil {
		t.Fatalf("seed tenant1 title enrichment fixture: %v", err)
	}

	if err := tc.WithTenantTx(ctx, tenant2.ID, otherUser.ID, func(txCtx context.Context) error {
		fCol := models.KnowledgeCollection{
			TenantID:   tenant2.ID,
			UUID:       "00000000-0000-4000-8000-000000006901",
			Name:       "Foreign Snippets",
			Slug:       "foreign-snippets-t2",
			Kind:       models.KnowledgeCollectionKindBusinessSnippets,
			Visibility: models.KnowledgeCollectionVisibilityAIOnly,
			IsActive:   true,
		}
		if err := model.Create(txCtx, &fCol); err != nil {
			return err
		}
		fItem := models.KnowledgeItem{
			TenantID:      tenant2.ID,
			UUID:          foreignItemUUID,
			CollectionID:  fCol.ID,
			Slug:          "foreign-pricing",
			Title:         "Secret Foreign Pricing",
			Content:       "Foreign confidential pricing.",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			ContentHash:   services.ComputeKnowledgeContentHash("Secret Foreign Pricing", "Foreign confidential pricing.", models.KnowledgeItemInjectionModeOnDemand),
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
		}
		return model.Create(txCtx, &fItem)
	}); err != nil {
		t.Fatalf("seed tenant2 foreign item fixture: %v", err)
	}

	authed := client.WithHeader("X-Inertia", "true").
		WithHeader("X-Inertia-Version", inertiaVersion(t, client)).
		ActingAs(&user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: tenant1.ID})

	res := authed.Get("/conversations/" + convUUID).AssertOK()
	for _, forbidden := range []string{
		"Secret Foreign Pricing",
		"/var/app/secret.txt",
		"sk-or-v1-secretkey12345",
	} {
		if strings.Contains(res.Body, forbidden) {
			t.Fatalf("GET /conversations/{uuid} leaked %q", forbidden)
		}
	}

	var payload conversationsInertiaPayload
	if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
		t.Fatalf("unmarshal show payload: %v", err)
	}
	traces, ok := payload.Props["ai_turn_traces"].([]any)
	if !ok || len(traces) != 1 {
		t.Fatalf("expected 1 trace, got %#v", payload.Props["ai_turn_traces"])
	}
	chunks := traces[0].(map[string]any)["retrieved_chunks"].([]any)
	if len(chunks) != 7 {
		t.Fatalf("expected 7 chunks, got %d", len(chunks))
	}

	gotTitle := func(idx int) string {
		v, _ := chunks[idx].(map[string]any)["item_title"].(string)
		return v
	}

	if gotTitle(0) != "Política de Devoluciones" {
		t.Fatalf("chunk[0].item_title = %q, want Política de Devoluciones", gotTitle(0))
	}
	dirtyGot := gotTitle(1)
	if utf8.RuneCountInString(dirtyGot) != 160 || !strings.HasSuffix(dirtyGot, "...") || !strings.HasPrefix(dirtyGot, "Guía [REDACTED] [REDACTED]") {
		t.Fatalf("chunk[1].item_title = %q (runes=%d), want sanitized 160-rune prefix", dirtyGot, utf8.RuneCountInString(dirtyGot))
	}
	if gotTitle(2) != "Snippet #3" {
		t.Fatalf("chunk[2].item_title = %q, want Snippet #3 for unusable whitespace title", gotTitle(2))
	}
	if gotTitle(3) != "Snippet #4" {
		t.Fatalf("chunk[3].item_title = %q, want Snippet #4 for missing item", gotTitle(3))
	}
	if gotTitle(4) != "Snippet #5" {
		t.Fatalf("chunk[4].item_title = %q, want Snippet #5 for cross-tenant RLS-isolated item", gotTitle(4))
	}
	if gotTitle(5) != "Snippet #6" {
		t.Fatalf("chunk[5].item_title = %q, want Snippet #6 for non-UUID item_uuid", gotTitle(5))
	}
	if gotTitle(6) != "Snippet" {
		t.Fatalf("chunk[6].item_title = %q, want Snippet for ChunkIndex < 0", gotTitle(6))
	}

	// Verify stored ai_turn_logs.retrieved_chunks in DB remains un-enriched (no item_title persisted).
	var storedRaw string
	if err := tc.WithTenantTx(ctx, tenant1.ID, user.ID, func(txCtx context.Context) error {
		row, err := db.Table("ai_turn_logs").
			Select("retrieved_chunks").
			WhereEq("tenant_id", tenant1.ID).
			WhereEq("uuid", turnUUID).
			First[struct {
			RetrievedChunks string `db:"retrieved_chunks"`
		}](txCtx)
		if err != nil {
			return err
		}
		storedRaw = row.RetrievedChunks
		return nil
	}); err != nil {
		t.Fatalf("read stored retrieved_chunks: %v", err)
	}
	if strings.Contains(storedRaw, "item_title") || strings.Contains(storedRaw, "Política de Devoluciones") {
		t.Fatalf("stored ai_turn_logs.retrieved_chunks must not gain resolved item_title, got %s", storedRaw)
	}
}
