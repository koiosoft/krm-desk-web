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
