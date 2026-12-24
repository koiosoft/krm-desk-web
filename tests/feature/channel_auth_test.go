package feature_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

const (
	channelAuthTestReverbKey    = "krm-test-reverb-key"
	channelAuthTestReverbSecret = "krm-test-reverb-secret"
)

func newChannelAuthTestClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY":              crypt.GenerateKey(crypt.AES256CBC),
		"BROADCAST_CONNECTION": "reverb",
		"REVERB_APP_ID":        "krm-test-app",
		"REVERB_APP_KEY":       channelAuthTestReverbKey,
		"REVERB_APP_SECRET":    channelAuthTestReverbSecret,
		"REVERB_HOST":          "localhost",
		"REVERB_PORT":          "8080",
		"REVERB_SCHEME":        "http",
	}))
}

func assertValidReverbGrant(t *testing.T, body, socketID, wireChannel string) {
	t.Helper()

	var grant struct {
		Auth        string `json:"auth"`
		ChannelData string `json:"channel_data"`
	}
	if err := json.Unmarshal([]byte(body), &grant); err != nil {
		t.Fatalf("unmarshal grant body %q: %v", body, err)
	}

	mac := hmac.New(sha256.New, []byte(channelAuthTestReverbSecret))
	mac.Write([]byte(socketID + ":" + wireChannel))
	expected := channelAuthTestReverbKey + ":" + hex.EncodeToString(mac.Sum(nil))
	if grant.Auth != expected {
		t.Fatalf("grant auth = %q, want %q", grant.Auth, expected)
	}
	if grant.ChannelData != "" {
		t.Fatalf("private channel grant unexpectedly included channel_data %q", grant.ChannelData)
	}
}

func grantChannelAuthRuntimePrivileges(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT SELECT ON users, tenants, tenant_users, conversations TO krm_app",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute (%s): %v", stmt, err)
		}
	}
}

func TestPrivateChannelAuthAllowsActiveAndNonAgentMembersUnderRLS(t *testing.T) {
	client := newChannelAuthTestClient(t)
	ctx := client.Context()

	fixA := seedConversationMessageFixture(t, client, "chan-a-001", "chan-agent-a@example.test", true, true)
	nonAgentMember := seedDashboardUser(t, client, "Non-Agent Member", "chan-non-agent@example.test")
	seedDashboardMembership(t, ctx, fixA.tenant.ID, nonAgentMember.ID, "admin", "offline", nil)

	inactiveAgentMember := seedDashboardUser(t, client, "Inactive Agent Member", "chan-inactive-agent@example.test")
	seedDashboardMembership(t, ctx, fixA.tenant.ID, inactiveAgentMember.ID, "agent", "offline", nil)
	if err := (services.TenantContext{}).WithTenantTx(ctx, fixA.tenant.ID, inactiveAgentMember.ID, func(txCtx context.Context) error {
		return model.Create(txCtx, &models.Agent{
			TenantID:    fixA.tenant.ID,
			UUID:        "90000000-0000-4000-8000-000000000101",
			Kind:        models.AgentKindHuman,
			UserID:      &inactiveAgentMember.ID,
			DisplayName: inactiveAgentMember.Name,
			IsActive:    false,
		})
	}); err != nil {
		t.Fatalf("create inactive agent row: %v", err)
	}

	// Verify tenants RLS policies remained intact before switching to krm_app.
	var policyCount int64
	if err := db.SelectOneInto(ctx, &policyCount, `
		SELECT COUNT(*)
		FROM pg_policies
		WHERE schemaname = 'public'
		  AND tablename = 'tenants'
		  AND policyname = 'tenants_select_membership'
	`); err != nil {
		t.Fatalf("check tenants_select_membership policy: %v", err)
	}
	if policyCount != 1 {
		t.Fatalf("tenants_select_membership policy count = %d, want 1", policyCount)
	}

	grantChannelAuthRuntimePrivileges(t, ctx)

	inboxesWire := "private-tenant." + fixA.tenant.UUID + ".inboxes"
	convWire := "private-tenant." + fixA.tenant.UUID + ".conversation." + fixA.conv.UUID
	socketID := "1234.5678"

	for _, tc := range []struct {
		name string
		user models.User
	}{
		{name: "active agent member", user: fixA.user},
		{name: "non-agent tenant member", user: nonAgentMember},
		{name: "member with inactive agent row", user: inactiveAgentMember},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resInboxes := client.ActingAs(&tc.user).PostJSON("/broadcasting/auth", map[string]any{
				"socket_id":    socketID,
				"channel_name": inboxesWire,
			})
			resInboxes.AssertOK()
			assertValidReverbGrant(t, resInboxes.Body, socketID, inboxesWire)

			resConv := client.ActingAs(&tc.user).PostJSON("/broadcasting/auth", map[string]any{
				"socket_id":    socketID,
				"channel_name": convWire,
			})
			resConv.AssertOK()
			assertValidReverbGrant(t, resConv.Body, socketID, convWire)
		})
	}
}

func TestPrivateChannelAuthRejectsGuestsForeignTenantsInactiveTenantsAndCrossTenantConversations(t *testing.T) {
	client := newChannelAuthTestClient(t)
	ctx := client.Context()

	fixA := seedConversationMessageFixture(t, client, "chan-a-002", "chan-a2@example.test", true, true)
	fixB := seedConversationMessageFixture(t, client, "chan-b-003", "chan-b3@example.test", true, true)

	// Make fixA.user also a member of tenant B so cross-tenant conversation isolation is tested directly.
	seedDashboardMembership(t, ctx, fixB.tenant.ID, fixA.user.ID, "agent", "online", nil)

	// Inactive tenant where fixA.user is a member and a conversation exists.
	inactiveTenant := seedDashboardTenant(t, ctx, "Inactive Tenant", "chan-inactive-002", "#111111", "#222222", nil, false)
	seedDashboardMembership(t, ctx, inactiveTenant.ID, fixA.user.ID, "admin", "offline", nil)
	var inactiveConv models.Conversation
	if err := (services.TenantContext{}).WithTenantTx(ctx, inactiveTenant.ID, fixA.user.ID, func(txCtx context.Context) error {
		in := models.Inbox{
			TenantID: inactiveTenant.ID,
			UUID:     "20000000-0000-4000-8000-000000000902",
			Name:     "Inactive Inbox",
			Channel:  models.InboxChannelEmail,
			Category: "general",
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, category, encrypted_config, webhook_secret, is_active, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 'enc', 'whsec', TRUE, NOW(), NOW())
		`, inactiveTenant.ID, in.UUID, in.Name, in.Channel, in.Category); err != nil {
			return err
		}
		inboxID, err := db.SelectOne[int64](txCtx, `SELECT id FROM inboxes WHERE uuid = ?`, in.UUID)
		if err != nil {
			return err
		}
		contact := models.Contact{
			TenantID: inactiveTenant.ID,
			UUID:     "30000000-0000-4000-8000-000000000902",
			Name:     "Inactive Contact",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}
		inactiveConv = models.Conversation{
			TenantID:  inactiveTenant.ID,
			UUID:      "40000000-0000-4000-8000-000000000902",
			InboxID:   inboxID,
			ContactID: contact.ID,
			Status:    models.ConversationStatusOpen,
		}
		return model.Create(txCtx, &inactiveConv)
	}); err != nil {
		t.Fatalf("seed inactive tenant conversation: %v", err)
	}

	outsider := seedDashboardUser(t, client, "Outsider", "chan-outsider@example.test")

	grantChannelAuthRuntimePrivileges(t, ctx)

	socketID := "9876.5432"
	inboxesChA, err := ws.TenantInboxesChannel(fixA.tenant.UUID)
	if err != nil {
		t.Fatalf("TenantInboxesChannel() error = %v", err)
	}
	convChA, err := ws.ConversationChannel(fixA.tenant.UUID, fixA.conv.UUID)
	if err != nil {
		t.Fatalf("ConversationChannel() error = %v", err)
	}

	// Guest requests must be rejected with 403.
	for _, wireChannel := range []string{inboxesChA.String(), convChA.String()} {
		client.PostJSON("/broadcasting/auth", map[string]any{
			"socket_id":    socketID,
			"channel_name": wireChannel,
		}).AssertStatus(http.StatusForbidden)
	}

	// Cross-site POST requests must be rejected by CSRF protection.
	client.ActingAs(&fixA.user).
		WithHeader("Sec-Fetch-Site", "cross-site").
		PostJSON("/broadcasting/auth", map[string]any{
			"socket_id":    socketID,
			"channel_name": inboxesChA.String(),
		}).
		AssertStatus(http.StatusForbidden)

	// Unregistered or unprefixed channels must be rejected with 403.
	for _, badChannel := range []string{
		"private-example-channel",
		"tenant." + fixA.tenant.UUID + ".inboxes",
		"private-tenant." + fixA.tenant.UUID + ".unknown",
	} {
		client.ActingAs(&fixA.user).PostJSON("/broadcasting/auth", map[string]any{
			"socket_id":    socketID,
			"channel_name": badChannel,
		}).AssertStatus(http.StatusForbidden)
	}

	// Foreign user (non-member of tenant A) must be rejected on both channels.
	for _, wireChannel := range []string{inboxesChA.String(), convChA.String()} {
		client.ActingAs(&outsider).PostJSON("/broadcasting/auth", map[string]any{
			"socket_id":    socketID,
			"channel_name": wireChannel,
		}).AssertStatus(http.StatusForbidden)
	}

	// Inactive tenant must be rejected on both channels even for a member.
	for _, wireChannel := range []string{
		"private-tenant." + inactiveTenant.UUID + ".inboxes",
		"private-tenant." + inactiveTenant.UUID + ".conversation." + inactiveConv.UUID,
	} {
		client.ActingAs(&fixA.user).PostJSON("/broadcasting/auth", map[string]any{
			"socket_id":    socketID,
			"channel_name": wireChannel,
		}).AssertStatus(http.StatusForbidden)
	}

	// Nonexistent tenant, malformed UUIDs, nonexistent conversation, and cross-tenant conversation must be rejected with 403.
	for _, rejectedChannel := range []string{
		"private-tenant.aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa.inboxes",
		"private-tenant.not-a-uuid.inboxes",
		"private-tenant." + fixA.tenant.UUID + ".conversation.bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
		"private-tenant." + fixA.tenant.UUID + ".conversation.not-a-uuid",
		// Conversation exists in tenant B, user is member of both A and B, but tenant A channel must reject tenant B conversation.
		"private-tenant." + fixA.tenant.UUID + ".conversation." + fixB.conv.UUID,
	} {
		client.ActingAs(&fixA.user).PostJSON("/broadcasting/auth", map[string]any{
			"socket_id":    socketID,
			"channel_name": rejectedChannel,
		}).AssertStatus(http.StatusForbidden)
	}

	// Sanity check: valid conversation in tenant B is still accessible under tenant B's channel for fixA.user.
	resB := client.ActingAs(&fixA.user).PostJSON("/broadcasting/auth", map[string]any{
		"socket_id":    socketID,
		"channel_name": "private-tenant." + fixB.tenant.UUID + ".conversation." + fixB.conv.UUID,
	})
	resB.AssertOK()
	assertValidReverbGrant(t, resB.Body, socketID, "private-tenant."+fixB.tenant.UUID+".conversation."+fixB.conv.UUID)

	// Guard against accidentally testing an empty error message on context checks.
	if ok, err := ws.CanSubscribeTenantInboxes(ctx, fixA.user.ID, fixA.tenant.UUID); err != nil || !ok {
		t.Fatalf("CanSubscribeTenantInboxes() = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := ws.CanSubscribeConversation(ctx, fixA.user.ID, fixA.tenant.UUID, fixB.conv.UUID); err != nil || ok {
		t.Fatalf("cross-tenant CanSubscribeConversation() = (%v, %v), want (false, nil)", ok, err)
	}
	if _, err := ws.CanSubscribeTenantInboxes(nil, fixA.user.ID, fixA.tenant.UUID); err == nil || !strings.Contains(err.Error(), "context") {
		t.Fatalf("expected context error for nil ctx, got %v", err)
	}
}
