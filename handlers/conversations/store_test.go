package conversations_test

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/broadcasttest"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/str"

	"app/conversation"
	"app/inbox"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

// reservedMetadataTestPayload mixes client-supplied reserved keys (whatsapp_*,
// wa_*, exact to and wa_id, including case and whitespace variants) with
// ordinary metadata that must survive both creation boundaries.
func reservedMetadataTestPayload() map[string]any {
	return map[string]any{
		// Reserved: must be stripped.
		"whatsapp_message_id": "wamid.CLIENT",
		"whatsapp_status":     "delivered",
		"wa_id":               "15550000001",
		"wa_phone_number":     "15550000002",
		"to":                  "15559999999",
		"WhatsApp_Mixed":      "mixed-case-prefix",
		"WA_ID":               "upper-exact",
		"TO":                  "upper-exact",
		" to ":                "padded-exact",
		"  Whatsapp_Padded  ": "padded-prefix",
		// Ordinary: must be preserved intact.
		"source":    "web-form",
		"campaign":  "holiday-2026",
		"whatsapp":  "bare-word-without-underscore-kept",
		"wa":        "bare-word-without-underscore-kept",
		"notify_to": "suffix-is-not-exact-to",
		"nested":    map[string]any{"label": "ok"},
	}
}

// ordinaryMetadataExpectations lists exactly the keys (and values) that must
// remain after reserved-key stripping.
func ordinaryMetadataExpectations() map[string]any {
	return map[string]any{
		"source":    "web-form",
		"campaign":  "holiday-2026",
		"whatsapp":  "bare-word-without-underscore-kept",
		"wa":        "bare-word-without-underscore-kept",
		"notify_to": "suffix-is-not-exact-to",
		"nested":    map[string]any{"label": "ok"},
	}
}

func assertNoReservedMetadataKeys(t *testing.T, meta map[string]any) {
	t.Helper()
	for key := range meta {
		lower := strings.ToLower(strings.TrimSpace(key))
		if lower == "to" || lower == "wa_id" ||
			strings.HasPrefix(lower, "whatsapp_") || strings.HasPrefix(lower, "wa_") {
			t.Errorf("reserved metadata key %q was persisted", key)
		}
	}
}

func assertOrdinaryMetadataPreserved(t *testing.T, meta map[string]any) {
	t.Helper()
	want := ordinaryMetadataExpectations()
	if len(meta) != len(want) {
		t.Errorf("metadata key count = %d, want %d (got %v)", len(meta), len(want), meta)
	}
	for key, wantValue := range want {
		got, ok := meta[key]
		if !ok {
			t.Errorf("ordinary metadata key %q was stripped", key)
			continue
		}
		if !reflect.DeepEqual(got, wantValue) {
			t.Errorf("metadata[%q] = %#v, want %#v", key, got, wantValue)
		}
	}
}

func latestConversationMetadata(t *testing.T, ctx context.Context, tenantID, userID, inboxID int64) map[string]any {
	t.Helper()
	var row struct {
		ChannelMetadata db.JSON[map[string]any] `db:"channel_metadata"`
	}
	err := (services.TenantContext{}).WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		return db.SelectOneInto(txCtx, &row, `
			SELECT channel_metadata
			FROM conversations
			WHERE tenant_id = ? AND inbox_id = ?
			ORDER BY id DESC
			LIMIT 1
		`, tenantID, inboxID)
	})
	if err != nil {
		t.Fatalf("read back created conversation metadata: %v", err)
	}
	return row.ChannelMetadata.V
}

func TestStoreStripsReservedChannelMetadata(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix := seedActionsFixture(t, client, "store-unit-meta", "unit-store-meta@example.test", true, true)
	if _, err := db.Exec(ctx, "GRANT INSERT ON conversations TO krm_app"); err != nil {
		t.Fatalf("grant conversations insert: %v", err)
	}
	grantActionPrivileges(t, ctx)

	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

	t.Run("mixed_reserved_and_ordinary", func(t *testing.T) {
		res := authed.PostJSON("/conversations", map[string]any{
			"inbox_uuid":       fix.inbox.UUID,
			"contact_uuid":     fix.contact.UUID,
			"channel_metadata": reservedMetadataTestPayload(),
		})
		res.AssertStatus(http.StatusSeeOther)

		meta := latestConversationMetadata(t, ctx, fix.tenant.ID, fix.user.ID, fix.inbox.ID)
		assertNoReservedMetadataKeys(t, meta)
		assertOrdinaryMetadataPreserved(t, meta)

		dispatched.AssertDispatchedTimes[conversation.ConversationCreated](1)
		broadcasts.AssertBroadcastedTimes[ws.ConversationCreated](1)
	})

	t.Run("only_reserved_keys_persists_empty_metadata", func(t *testing.T) {
		res := authed.PostJSON("/conversations", map[string]any{
			"inbox_uuid":   fix.inbox.UUID,
			"contact_uuid": fix.contact.UUID,
			"channel_metadata": map[string]any{
				"whatsapp_status": "read",
				"wa_id":           "15550000003",
				"to":              "15558888888",
			},
		})
		res.AssertStatus(http.StatusSeeOther)

		meta := latestConversationMetadata(t, ctx, fix.tenant.ID, fix.user.ID, fix.inbox.ID)
		assertNoReservedMetadataKeys(t, meta)
		if len(meta) != 0 {
			t.Errorf("expected empty metadata when only reserved keys submitted, got %v", meta)
		}
	})

	t.Run("missing_metadata_persists_empty_object", func(t *testing.T) {
		res := authed.PostJSON("/conversations", map[string]any{
			"inbox_uuid":   fix.inbox.UUID,
			"contact_uuid": fix.contact.UUID,
		})
		res.AssertStatus(http.StatusSeeOther)

		meta := latestConversationMetadata(t, ctx, fix.tenant.ID, fix.user.ID, fix.inbox.ID)
		if meta == nil || len(meta) != 0 {
			t.Errorf("expected empty metadata object when none submitted, got %#v", meta)
		}
	})
}

// latestConversationInteractionType reads back the interaction_type persisted
// on the most recently created conversation for an inbox within the tenant.
func latestConversationInteractionType(t *testing.T, ctx context.Context, tenantID, userID, inboxID int64) string {
	t.Helper()
	var row struct {
		InteractionType string `db:"interaction_type"`
	}
	err := (services.TenantContext{}).WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		return db.SelectOneInto(txCtx, &row, `
			SELECT interaction_type
			FROM conversations
			WHERE tenant_id = ? AND inbox_id = ?
			ORDER BY id DESC
			LIMIT 1
		`, tenantID, inboxID)
	})
	if err != nil {
		t.Fatalf("read back created conversation interaction_type: %v", err)
	}
	return row.InteractionType
}

// TestStoreDerivesInteractionTypeFromInboxChannel verifies that POST
// /conversations derives interaction_type from the inbox channel (email ->
// email, livechat -> livechat, every other channel -> direct_message) for both
// the persisted row and the ConversationCreated event, regardless of any
// conflicting interaction_type supplied in the request payload.
func TestStoreDerivesInteractionTypeFromInboxChannel(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix := seedActionsFixture(t, client, "store-unit-itype", "unit-store-itype@example.test", true, true)

	// The fixture seeds a WhatsApp inbox; add email, livechat, and meta inboxes
	// so the default branch is covered by more than one non-email/livechat channel.
	channelInboxes := map[string]models.Inbox{
		models.InboxChannelWhatsApp: fix.inbox,
	}
	err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		for _, channel := range []string{models.InboxChannelEmail, models.InboxChannelLivechat, models.InboxChannelMeta} {
			inb := models.Inbox{
				TenantID: fix.tenant.ID,
				UUID:     str.UUID7(),
				Name:     "Inbox itype " + channel,
				Channel:  channel,
				Category: "support",
			}
			if _, err := inbox.Create(txCtx, &inb, inbox.Config{}); err != nil {
				return err
			}
			channelInboxes[channel] = inb
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed channel inboxes: %v", err)
	}

	if _, err := db.Exec(ctx, "GRANT INSERT ON conversations TO krm_app"); err != nil {
		t.Fatalf("grant conversations insert: %v", err)
	}
	grantActionPrivileges(t, ctx)

	dispatched := eventtest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

	cases := []struct {
		name        string
		channel     string
		want        string
		conflicting string
	}{
		{
			name:        "email_inbox_persists_email",
			channel:     models.InboxChannelEmail,
			want:        models.ConversationInteractionTypeEmail,
			conflicting: models.ConversationInteractionTypeDirectMessage,
		},
		{
			name:        "livechat_inbox_persists_livechat",
			channel:     models.InboxChannelLivechat,
			want:        models.ConversationInteractionTypeLivechat,
			conflicting: models.ConversationInteractionTypeEmail,
		},
		{
			name:        "whatsapp_inbox_persists_direct_message",
			channel:     models.InboxChannelWhatsApp,
			want:        models.ConversationInteractionTypeDirectMessage,
			conflicting: models.ConversationInteractionTypeLivechat,
		},
		{
			name:        "meta_inbox_persists_direct_message",
			channel:     models.InboxChannelMeta,
			want:        models.ConversationInteractionTypeDirectMessage,
			conflicting: models.ConversationInteractionTypeEmail,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inb := channelInboxes[tc.channel]
			res := authed.PostJSON("/conversations", map[string]any{
				"inbox_uuid":   inb.UUID,
				"contact_uuid": fix.contact.UUID,
				// Conflicting client-supplied interaction type must be ignored:
				// the channel alone decides the persisted value.
				"interaction_type": tc.conflicting,
			})
			res.AssertStatus(http.StatusSeeOther)

			got := latestConversationInteractionType(t, ctx, fix.tenant.ID, fix.user.ID, inb.ID)
			if got != tc.want {
				t.Errorf("persisted interaction_type for channel %q = %q, want %q (request supplied %q)",
					tc.channel, got, tc.want, tc.conflicting)
			}

			dispatched.AssertDispatched(func(ev conversation.ConversationCreated) bool {
				return ev.InboxUUID == inb.UUID &&
					ev.Channel == tc.channel &&
					ev.InteractionType == tc.want
			})
		})
	}
}
