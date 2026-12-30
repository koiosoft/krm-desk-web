package conversations_test

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/broadcasttest"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	appconfig "app/config"
	"app/conversation"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

func latestMessageMetadata(t *testing.T, ctx context.Context, tenantID, userID, convID int64) map[string]any {
	t.Helper()
	var row struct {
		ChannelMetadata db.JSON[map[string]any] `db:"channel_metadata"`
	}
	err := (services.TenantContext{}).WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		return db.SelectOneInto(txCtx, &row, `
			SELECT channel_metadata
			FROM messages
			WHERE tenant_id = ? AND conversation_id = ?
			ORDER BY id DESC
			LIMIT 1
		`, tenantID, convID)
	})
	if err != nil {
		t.Fatalf("read back created message metadata: %v", err)
	}
	return row.ChannelMetadata.V
}

func assertCreatedMessageResponseMetadata(t *testing.T, body string) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("unmarshal created message response: %v", err)
	}
	meta, ok := payload["channel_metadata"].(map[string]any)
	if !ok {
		t.Fatalf("created message response missing channel_metadata object: %s", body)
	}
	assertNoReservedMetadataKeys(t, meta)
	assertOrdinaryMetadataPreserved(t, meta)
	return meta
}

func TestStoreMessageStripsReservedChannelMetadata(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix := seedActionsFixture(t, client, "msg-unit-meta", "unit-msg-meta@example.test", true, true)
	grantActionPrivileges(t, ctx)

	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID})

	messagesPath := "/conversations/" + fix.conv.UUID + "/messages"

	t.Run("outbound_reply", func(t *testing.T) {
		res := authed.PostJSON(messagesPath, map[string]any{
			"direction":        models.MessageDirectionOutbound,
			"body":             "Reserved keys must not reach delivery state.",
			"channel_metadata": reservedMetadataTestPayload(),
		})
		res.AssertStatus(http.StatusCreated)

		assertCreatedMessageResponseMetadata(t, res.Body)

		meta := latestMessageMetadata(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID)
		assertNoReservedMetadataKeys(t, meta)
		assertOrdinaryMetadataPreserved(t, meta)

		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		queued.AssertPushed(func(job queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
			return job.Job.TenantID == fix.tenant.ID
		})
	})

	t.Run("internal_note", func(t *testing.T) {
		res := authed.PostJSON(messagesPath, map[string]any{
			"direction":        models.MessageDirectionInternalNote,
			"body":             "Internal note with reserved metadata attempt.",
			"channel_metadata": reservedMetadataTestPayload(),
		})
		res.AssertStatus(http.StatusCreated)

		assertCreatedMessageResponseMetadata(t, res.Body)

		meta := latestMessageMetadata(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID)
		assertNoReservedMetadataKeys(t, meta)
		assertOrdinaryMetadataPreserved(t, meta)

		dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
		broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
	})

	t.Run("only_reserved_keys_persists_empty_metadata", func(t *testing.T) {
		res := authed.PostJSON(messagesPath, map[string]any{
			"direction": models.MessageDirectionInternalNote,
			"body":      "Only reserved keys submitted.",
			"channel_metadata": map[string]any{
				"whatsapp_message_id": "wamid.CLIENT",
				"wa_phone_number":     "15550000004",
				"to":                  "15557777777",
				"wa_id":               "15550000005",
			},
		})
		res.AssertStatus(http.StatusCreated)

		meta := latestMessageMetadata(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID)
		assertNoReservedMetadataKeys(t, meta)
		if len(meta) != 0 {
			t.Errorf("expected empty metadata when only reserved keys submitted, got %v", meta)
		}
	})
}

// --- TASK009: inbox availability gate in StoreMessage ---
//
// The inbox lookup inside the StoreMessage transaction filters
// is_active = true AND deleted_at IS NULL (and stays tenant-scoped).
// An unavailable inbox must surface its not-found error via web.Fail,
// roll the transaction back, and dispatch nothing (dispatch is
// AfterCommit-only).

// setupMessageMediaStorage points media config at an isolated local disk so
// attachment uploads in these tests never touch shared storage.
func setupMessageMediaStorage(t *testing.T, ctx context.Context) string {
	t.Helper()
	mediaRoot := t.TempDir()
	localStore, err := services.NewLocalMediaStorage(mediaRoot)
	if err != nil {
		t.Fatalf("NewLocalMediaStorage: %v", err)
	}
	mediaCfg := appconfig.MediaFrom(ctx)
	mediaCfg.Disk = models.AttachmentStorageDiskLocal
	mediaCfg.LocalRootDir = mediaRoot
	mediaCfg.Storage = localStore
	mediaCfg.MaxAttachmentBytes = 4096
	return mediaRoot
}

// grantAttachmentWritePrivileges must run before grantActionPrivileges,
// which switches the session to the restricted krm_app role.
func grantAttachmentWritePrivileges(t *testing.T, ctx context.Context) {
	t.Helper()
	if _, err := db.Exec(ctx, "GRANT SELECT, INSERT ON attachments TO krm_app"); err != nil {
		t.Fatalf("grant attachments write: %v", err)
	}
}

func countConversationMessages(t *testing.T, ctx context.Context, tenantID, userID, convID int64) int64 {
	t.Helper()
	var count int64
	err := (services.TenantContext{}).WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		var err error
		count, err = db.SelectOne[int64](txCtx, `
			SELECT COUNT(*) FROM messages
			WHERE tenant_id = ? AND conversation_id = ?
		`, tenantID, convID)
		return err
	})
	if err != nil {
		t.Fatalf("count conversation messages: %v", err)
	}
	return count
}

func countConversationAttachments(t *testing.T, ctx context.Context, tenantID, userID, convID int64) int64 {
	t.Helper()
	var count int64
	err := (services.TenantContext{}).WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		var err error
		count, err = db.SelectOne[int64](txCtx, `
			SELECT COUNT(*) FROM attachments
			WHERE tenant_id = ? AND conversation_id = ?
		`, tenantID, convID)
		return err
	})
	if err != nil {
		t.Fatalf("count conversation attachments: %v", err)
	}
	return count
}

func conversationLastMessageAt(t *testing.T, ctx context.Context, tenantID, userID, convID int64) *time.Time {
	t.Helper()
	var row struct {
		LastMessageAt *time.Time `db:"last_message_at"`
	}
	err := (services.TenantContext{}).WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		return db.SelectOneInto(txCtx, &row, `
			SELECT last_message_at FROM conversations
			WHERE tenant_id = ? AND id = ?
		`, tenantID, convID)
	})
	if err != nil {
		t.Fatalf("read conversation last_message_at: %v", err)
	}
	return row.LastMessageAt
}

func countRegularFiles(t *testing.T, root string) int {
	t.Helper()
	count := 0
	err := filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			count++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk media root: %v", err)
	}
	return count
}

// TestStoreMessageActiveInboxCreatesMessagesAndDispatches verifies the happy
// path is unchanged by the availability filter: an active, non-deleted inbox
// still creates outbound replies (with AfterCommit job dispatch), attachments,
// and internal notes (with AfterCommit event + broadcast).
func TestStoreMessageActiveInboxCreatesMessagesAndDispatches(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	mediaRoot := setupMessageMediaStorage(t, ctx)

	fix := seedActionsFixture(t, client, "msg-unit-inbox-ok", "unit-msg-inbox-ok@example.test", true, true)
	grantAttachmentWritePrivileges(t, ctx)
	grantActionPrivileges(t, ctx)

	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json")

	messagesPath := "/conversations/" + fix.conv.UUID + "/messages"

	t.Run("outbound_reply", func(t *testing.T) {
		res := authed.PostJSON(messagesPath, map[string]any{
			"direction": models.MessageDirectionOutbound,
			"body":      "Active inbox must keep normal outbound creation.",
		})
		res.AssertStatus(http.StatusCreated)

		if got := countConversationMessages(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID); got != 1 {
			t.Errorf("committed messages = %d, want 1", got)
		}
		if last := conversationLastMessageAt(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID); last == nil {
			t.Errorf("expected last_message_at to be set after outbound creation")
		}
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		queued.AssertPushed(func(job queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
			return job.Job.TenantID == fix.tenant.ID
		})
	})

	t.Run("outbound_with_attachment", func(t *testing.T) {
		res := authed.Upload(messagesPath, url.Values{
			"direction": {models.MessageDirectionOutbound},
			"body":      {"Active inbox attachment."},
		}, webtest.FakeImage("attachment", "photo.png", 4, 4))
		res.AssertStatus(http.StatusCreated)

		if got := countConversationMessages(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID); got != 2 {
			t.Errorf("committed messages = %d, want 2", got)
		}
		if got := countConversationAttachments(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID); got != 1 {
			t.Errorf("committed attachments = %d, want 1", got)
		}
		if got := countRegularFiles(t, mediaRoot); got != 1 {
			t.Errorf("stored disk files = %d, want 1", got)
		}
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](2)
	})

	t.Run("internal_note", func(t *testing.T) {
		res := authed.PostJSON(messagesPath, map[string]any{
			"direction": models.MessageDirectionInternalNote,
			"body":      "Active inbox internal note.",
		})
		res.AssertStatus(http.StatusCreated)

		if got := countConversationMessages(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID); got != 3 {
			t.Errorf("committed messages = %d, want 3", got)
		}
		dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
		broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
	})
}

// assertUnavailableInboxRejectsEveryDirection drives outbound JSON, internal
// note JSON, and a valid multipart attachment upload against a conversation
// whose inbox is unavailable, then proves the transaction rolled back: no
// message, attachment, disk file, conversation touch, job, event, or broadcast.
func assertUnavailableInboxRejectsEveryDirection(t *testing.T, client *laraveltest.Client, fix actionsFixture, mediaRoot string) {
	t.Helper()
	ctx := client.Context()

	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json")

	messagesPath := "/conversations/" + fix.conv.UUID + "/messages"

	t.Run("outbound_reply_rejected", func(t *testing.T) {
		res := authed.PostJSON(messagesPath, map[string]any{
			"direction": models.MessageDirectionOutbound,
			"body":      "Unavailable inbox must not create outbound messages.",
		})
		res.AssertStatus(http.StatusNotFound)
	})

	t.Run("internal_note_rejected", func(t *testing.T) {
		res := authed.PostJSON(messagesPath, map[string]any{
			"direction": models.MessageDirectionInternalNote,
			"body":      "Unavailable inbox must not create internal notes.",
		})
		res.AssertStatus(http.StatusNotFound)
	})

	t.Run("attachment_upload_rejected", func(t *testing.T) {
		res := authed.Upload(messagesPath, url.Values{
			"direction": {models.MessageDirectionOutbound},
			"body":      {"Unavailable inbox must not store attachments."},
		}, webtest.FakeImage("attachment", "photo.png", 4, 4))
		res.AssertStatus(http.StatusNotFound)
	})

	if got := countConversationMessages(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID); got != 0 {
		t.Errorf("rolled-back transaction still committed %d messages, want 0", got)
	}
	if got := countConversationAttachments(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID); got != 0 {
		t.Errorf("rolled-back transaction still committed %d attachments, want 0", got)
	}
	if got := countRegularFiles(t, mediaRoot); got != 0 {
		t.Errorf("rejected uploads left %d disk files, want 0", got)
	}
	if last := conversationLastMessageAt(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID); last != nil {
		t.Errorf("rejected request touched conversation last_message_at = %v, want nil", last)
	}
	queued.AssertNothingPushed()
	dispatched.AssertNothingDispatched()
	broadcasts.AssertNothingBroadcasted()
}

// TestStoreMessageInactiveInboxBlocksCreationAndDispatch verifies an inbox
// with is_active = false cannot create or enqueue messages in any direction.
func TestStoreMessageInactiveInboxBlocksCreationAndDispatch(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	mediaRoot := setupMessageMediaStorage(t, ctx)

	fix := seedActionsFixture(t, client, "msg-unit-inbox-off", "unit-msg-inbox-off@example.test", true, true)
	err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.inbox, db.Values{"is_active": false})
	})
	if err != nil {
		t.Fatalf("deactivate inbox: %v", err)
	}

	grantAttachmentWritePrivileges(t, ctx)
	grantActionPrivileges(t, ctx)

	assertUnavailableInboxRejectsEveryDirection(t, client, fix, mediaRoot)
}

// TestStoreMessageSoftDeletedInboxBlocksCreationAndDispatch verifies an inbox
// with deleted_at set cannot create or enqueue messages in any direction.
func TestStoreMessageSoftDeletedInboxBlocksCreationAndDispatch(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	mediaRoot := setupMessageMediaStorage(t, ctx)

	fix := seedActionsFixture(t, client, "msg-unit-inbox-del", "unit-msg-inbox-del@example.test", true, true)
	err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.inbox, db.Values{"deleted_at": time.Now()})
	})
	if err != nil {
		t.Fatalf("soft-delete inbox: %v", err)
	}

	grantAttachmentWritePrivileges(t, ctx)
	grantActionPrivileges(t, ctx)

	assertUnavailableInboxRejectsEveryDirection(t, client, fix, mediaRoot)
}

// TestStoreMessageInboxLookupRemainsTenantScoped verifies that cross-tenant
// inbox references are rejected both at the database composite FK boundary and
// by StoreMessage's tenant-scoped lookup, while that same inbox keeps working
// inside its own tenant (proving the rejection comes from tenant scoping, not state).
func TestStoreMessageInboxLookupRemainsTenantScoped(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fixHome := seedActionsFixture(t, client, "msg-unit-inbox-home", "unit-msg-inbox-home@example.test", true, true)
	fixForeign := seedActionsFixture(t, client, "msg-unit-inbox-foreign", "unit-msg-inbox-foreign@example.test", true, true)

	// Composite tenant FK forbids repointing home conversation to foreign tenant's active inbox.
	err := (services.TenantContext{}).WithTenantTx(ctx, fixHome.tenant.ID, fixHome.user.ID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fixHome.conv, db.Values{"inbox_id": fixForeign.inbox.ID})
	})
	if err == nil {
		t.Fatalf("expected composite FK error repointing conversation to cross-tenant inbox, got nil")
	}
	if !strings.Contains(err.Error(), "SQLSTATE 23503") || !strings.Contains(err.Error(), "conversations_tenant_inbox_foreign") {
		t.Fatalf("expected SQLSTATE 23503 on conversations_tenant_inbox_foreign, got: %v", err)
	}

	grantActionPrivileges(t, ctx)
	queued := queuetest.New(client)

	authedHome := client.WithoutRedirects().
		ActingAs(&fixHome.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixHome.tenant.ID}).
		WithHeader("Accept", "application/json")

	res := authedHome.PostJSON("/conversations/"+fixForeign.conv.UUID+"/messages", map[string]any{
		"direction": models.MessageDirectionOutbound,
		"body":      "Cross-tenant inbox must not be usable.",
	})
	res.AssertStatus(http.StatusNotFound)

	if got := countConversationMessages(t, ctx, fixHome.tenant.ID, fixHome.user.ID, fixHome.conv.ID); got != 0 {
		t.Errorf("cross-tenant request committed %d messages in home conversation, want 0", got)
	}
	if got := countConversationMessages(t, ctx, fixForeign.tenant.ID, fixForeign.user.ID, fixForeign.conv.ID); got != 0 {
		t.Errorf("cross-tenant request committed %d messages in foreign conversation, want 0", got)
	}
	if last := conversationLastMessageAt(t, ctx, fixHome.tenant.ID, fixHome.user.ID, fixHome.conv.ID); last != nil {
		t.Errorf("cross-tenant request touched home last_message_at = %v, want nil", last)
	}
	if last := conversationLastMessageAt(t, ctx, fixForeign.tenant.ID, fixForeign.user.ID, fixForeign.conv.ID); last != nil {
		t.Errorf("cross-tenant request touched foreign last_message_at = %v, want nil", last)
	}
	queued.AssertNothingPushed()

	// Control: the foreign inbox is active and usable within its own tenant,
	// so the rejection above is attributable to tenant scoping alone.
	authedForeign := client.WithoutRedirects().
		ActingAs(&fixForeign.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixForeign.tenant.ID}).
		WithHeader("Accept", "application/json")

	controlRes := authedForeign.PostJSON("/conversations/"+fixForeign.conv.UUID+"/messages", map[string]any{
		"direction": models.MessageDirectionOutbound,
		"body":      "Own-tenant inbox keeps working.",
	})
	controlRes.AssertStatus(http.StatusCreated)
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
}

// --- UNIT014: created-message response last_error policy ---
//
// StoreMessage serializes buildCreatedMessageProp, whose last_error goes
// through sanitizeLastError. Freshly created messages carry no delivery error,
// so the created response must expose last_error = null (never a raw internal
// string), and nothing sensitive from the surrounding fixture (e.g. the inbox
// config token) may leak into the response body. Sensitive non-empty raw
// values on this same surface are covered by the internal-package test
// TestBuildCreatedMessagePropSanitizesLastError in index_test.go.
func TestStoreMessageCreatedResponseLastErrorPolicy(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fix := seedActionsFixture(t, client, "msg-unit-lasterr", "unit-msg-lasterr@example.test", true, true)
	grantActionPrivileges(t, ctx)

	// Fake queue/event/broadcast drivers keep dispatch offline.
	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	broadcasts := broadcasttest.New(client)

	authed := client.WithoutRedirects().
		ActingAs(&fix.user).
		WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
		WithHeader("Accept", "application/json")

	messagesPath := "/conversations/" + fix.conv.UUID + "/messages"

	for _, direction := range []string{
		models.MessageDirectionOutbound,
		models.MessageDirectionInternalNote,
	} {
		t.Run(direction, func(t *testing.T) {
			res := authed.PostJSON(messagesPath, map[string]any{
				"direction": direction,
				"body":      "UNIT014 last_error policy probe",
			})
			res.AssertStatus(http.StatusCreated)

			var payload map[string]any
			if err := json.Unmarshal([]byte(res.Body), &payload); err != nil {
				t.Fatalf("unmarshal created message response: %v", err)
			}
			lastError, present := payload["last_error"]
			if !present {
				t.Fatalf("created message response missing last_error key: %s", res.Body)
			}
			if lastError != nil {
				t.Errorf("created message last_error = %v, want null (fresh message has no delivery error)", lastError)
			}

			// No internal or sensitive material may appear anywhere in the body.
			for _, fragment := range []string{
				"secret-msg-unit-lasterr", // inbox config token seeded by the fixture
				"access_token",
				"app_secret",
				"webhook_secret",
				"goroutine",
				"panic:",
			} {
				if strings.Contains(res.Body, fragment) {
					t.Errorf("sensitive fragment %q leaked into created message response", fragment)
				}
			}
			if strings.Contains(res.Body, "Message delivery failed. Please try again.") {
				t.Errorf("safe delivery error message must not appear when there is no error")
			}
		})
	}

	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
}

func loadStoredConversationForTest(t *testing.T, ctx context.Context, tenantID, userID, convID int64) models.Conversation {
	t.Helper()

	var stored models.Conversation
	if err := (services.TenantContext{}).WithTenantTx(ctx, tenantID, userID, func(txCtx context.Context) error {
		var err error
		stored, err = model.Query[models.Conversation]().WhereEq("id", convID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("load stored conversation: %v", err)
	}
	return stored
}

func TestStoreMessageOutboundHumanTakeoverAndUnreadReset(t *testing.T) {
	t.Run("ai_assigned_triggers_takeover_and_publishes_after_commit", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "msg-take-ai", "msg-take-ai@example.test", true, true)
		aiAgent := seedSimulateInboundAIRuntime(t, ctx, fix, 1000, true, true)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{"unread_count": 4})
		}); err != nil {
			t.Fatalf("seed unread_count: %v", err)
		}
		grantActionPrivileges(t, ctx)

		frozen := time.Date(2026, 12, 29, 18, 0, 0, 0, time.UTC)
		client.TravelTo(frozen)

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		probe := useCommitProbe(t)

		res := client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			WithHeader("Accept", "application/json").
			PostJSON("/conversations/"+fix.conv.UUID+"/messages", map[string]any{
				"direction": models.MessageDirectionOutbound,
				"body":      "Human taking over from AI.",
			})
		res.AssertStatus(http.StatusCreated)

		stored := loadStoredConversationForTest(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID)
		if stored.AssignedAgentID == nil || *stored.AssignedAgentID != fix.humanAgent.ID {
			t.Fatalf("assigned_agent_id = %v, want %d", stored.AssignedAgentID, fix.humanAgent.ID)
		}
		if !stored.AIPaused || stored.AIPausedAt == nil || !stored.AIPausedAt.Equal(frozen) {
			t.Fatalf("ai_paused=%v ai_paused_at=%v, want true @ %v", stored.AIPaused, stored.AIPausedAt, frozen)
		}
		if stored.AIPauseReason == nil || *stored.AIPauseReason != "human_takeover" {
			t.Fatalf("ai_pause_reason = %v, want human_takeover", stored.AIPauseReason)
		}
		if stored.UnreadCount != 0 {
			t.Fatalf("unread_count = %d, want 0", stored.UnreadCount)
		}
		if stored.LastMessageAt == nil || !stored.LastMessageAt.Equal(frozen) {
			t.Fatalf("last_message_at = %v, want %v", stored.LastMessageAt, frozen)
		}

		inTx := probe.InTx()
		if len(inTx) != 2 {
			t.Fatalf("probe recorded %d publishes, want 2", len(inTx))
		}
		for i, txActive := range inTx {
			if txActive {
				t.Fatalf("publish %d observed an active transaction", i)
			}
		}

		events := probe.Events()
		if len(events) != 2 {
			t.Fatalf("recorded %d events, want 2: %+v", len(events), events)
		}
		if events[0].EventName != ws.EventConversationAssigned || events[1].EventName != ws.EventConversationUpdated {
			t.Fatalf("unexpected event order: %+v", events)
		}
		if events[0].Payload["agent_uuid"] != fix.humanAgent.UUID ||
			events[0].Payload["agent_kind"] != models.AgentKindHuman ||
			events[0].Payload["previous_agent_uuid"] != aiAgent.UUID ||
			events[0].Payload["previous_agent_kind"] != models.AgentKindAI {
			t.Fatalf("unexpected conversation.assigned payload: %v", events[0].Payload)
		}
		wantFields := []any{
			"ai_paused",
			"ai_paused_at",
			"ai_pause_reason",
			"assigned_agent_id",
			"unread_count",
			"last_message_at",
		}
		if !reflect.DeepEqual(events[1].Payload["updated_fields"], wantFields) {
			t.Fatalf("updated_fields = %v, want %v", events[1].Payload["updated_fields"], wantFields)
		}
		if events[1].Payload["agent_uuid"] != fix.humanAgent.UUID ||
			events[1].Payload["agent_kind"] != models.AgentKindHuman ||
			events[1].Payload["unread_count"] != float64(0) {
			t.Fatalf("unexpected conversation.updated payload: %v", events[1].Payload)
		}

		dispatched.AssertDispatchedTimes[conversation.ConversationAssigned](1)
		dispatched.AssertDispatchedTimes[conversation.ConversationUpdated](1)
		dispatched.AssertDispatched(func(ev conversation.ConversationUpdated) bool {
			return ev.UnreadCount == 0 && reflect.DeepEqual(ev.UpdatedFields, []string{
				"ai_paused",
				"ai_paused_at",
				"ai_pause_reason",
				"assigned_agent_id",
				"unread_count",
				"last_message_at",
			})
		})
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	})

	t.Run("unassigned_triggers_takeover", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "msg-take-un", "msg-take-un@example.test", true, true)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{"unread_count": 3})
		}); err != nil {
			t.Fatalf("seed unread_count: %v", err)
		}
		grantActionPrivileges(t, ctx)

		queued := queuetest.New(client)
		probe := useCommitProbe(t)

		client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			WithHeader("Accept", "application/json").
			PostJSON("/conversations/"+fix.conv.UUID+"/messages", map[string]any{
				"direction": models.MessageDirectionOutbound,
				"body":      "Claiming unassigned conversation.",
			}).
			AssertStatus(http.StatusCreated)

		stored := loadStoredConversationForTest(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID)
		if stored.AssignedAgentID == nil || *stored.AssignedAgentID != fix.humanAgent.ID {
			t.Fatalf("assigned_agent_id = %v, want %d", stored.AssignedAgentID, fix.humanAgent.ID)
		}
		if !stored.AIPaused || stored.AIPausedAt == nil {
			t.Fatalf("expected ai_paused=true and ai_paused_at set, got %v / %v", stored.AIPaused, stored.AIPausedAt)
		}
		if stored.AIPauseReason == nil || *stored.AIPauseReason != "human_takeover" {
			t.Fatalf("ai_pause_reason = %v, want human_takeover", stored.AIPauseReason)
		}
		if stored.UnreadCount != 0 {
			t.Fatalf("unread_count = %d, want 0", stored.UnreadCount)
		}

		events := probe.Events()
		if len(events) != 2 {
			t.Fatalf("recorded %d events, want 2: %+v", len(events), events)
		}
		if _, hasPrev := events[0].Payload["previous_agent_uuid"]; hasPrev {
			t.Fatalf("unassigned takeover should omit previous_agent_uuid: %v", events[0].Payload)
		}
		if events[1].Payload["unread_count"] != float64(0) {
			t.Fatalf("conversation.updated unread_count = %v, want 0", events[1].Payload["unread_count"])
		}
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	})

	t.Run("paused_without_human_assignment_preserves_existing_reason_and_takes_over", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "msg-take-paused", "msg-take-paused@example.test", true, true)
		earlierPausedAt := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		existingReason := "handoff_human"
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{
				"ai_paused":       true,
				"ai_paused_at":    &earlierPausedAt,
				"ai_pause_reason": &existingReason,
				"unread_count":    2,
			})
		}); err != nil {
			t.Fatalf("seed paused conversation: %v", err)
		}
		grantActionPrivileges(t, ctx)

		queued := queuetest.New(client)
		probe := useCommitProbe(t)

		client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			WithHeader("Accept", "application/json").
			PostJSON("/conversations/"+fix.conv.UUID+"/messages", map[string]any{
				"direction": models.MessageDirectionOutbound,
				"body":      "Picking up handoff conversation.",
			}).
			AssertStatus(http.StatusCreated)

		stored := loadStoredConversationForTest(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID)
		if stored.AssignedAgentID == nil || *stored.AssignedAgentID != fix.humanAgent.ID {
			t.Fatalf("assigned_agent_id = %v, want %d", stored.AssignedAgentID, fix.humanAgent.ID)
		}
		if !stored.AIPaused || stored.AIPausedAt == nil || !stored.AIPausedAt.Equal(earlierPausedAt) {
			t.Fatalf("ai_paused=%v ai_paused_at=%v, want true @ %v", stored.AIPaused, stored.AIPausedAt, earlierPausedAt)
		}
		if stored.AIPauseReason == nil || *stored.AIPauseReason != existingReason {
			t.Fatalf("ai_pause_reason = %v, want preserved %q", stored.AIPauseReason, existingReason)
		}
		if stored.UnreadCount != 0 {
			t.Fatalf("unread_count = %d, want 0", stored.UnreadCount)
		}

		events := probe.Events()
		if len(events) != 2 ||
			events[0].EventName != ws.EventConversationAssigned ||
			events[1].EventName != ws.EventConversationUpdated {
			t.Fatalf("expected takeover assigned + updated events, got %+v", events)
		}
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	})

	t.Run("already_human_assigned_resets_unread_without_takeover", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "msg-take-human", "msg-take-human@example.test", true, true)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{
				"assigned_agent_id": fix.humanAgent.ID,
				"ai_paused":         false,
				"unread_count":      5,
			})
		}); err != nil {
			t.Fatalf("seed human-assigned conversation: %v", err)
		}
		grantActionPrivileges(t, ctx)

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		recorder := useRecordingBroadcaster(t)

		client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			WithHeader("Accept", "application/json").
			PostJSON("/conversations/"+fix.conv.UUID+"/messages", map[string]any{
				"direction": models.MessageDirectionOutbound,
				"body":      "Follow-up human reply.",
			}).
			AssertStatus(http.StatusCreated)

		stored := loadStoredConversationForTest(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID)
		if stored.UnreadCount != 0 {
			t.Fatalf("unread_count = %d, want 0", stored.UnreadCount)
		}
		if stored.AIPaused {
			t.Fatalf("ai_paused = true, want false when already human-assigned")
		}
		if stored.AssignedAgentID == nil || *stored.AssignedAgentID != fix.humanAgent.ID {
			t.Fatalf("assigned_agent_id = %v, want %d", stored.AssignedAgentID, fix.humanAgent.ID)
		}

		assertNothingRecorded(t, recorder)
		dispatched.AssertNotDispatched[conversation.ConversationAssigned]()
		dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	})

	t.Run("internal_note_leaves_unread_and_assignment_unchanged", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fix := seedActionsFixture(t, client, "msg-take-note", "msg-take-note@example.test", true, true)
		aiAgent := seedSimulateInboundAIRuntime(t, ctx, fix, 1000, true, true)
		if err := (services.TenantContext{}).WithTenantTx(ctx, fix.tenant.ID, fix.user.ID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.conv, db.Values{"unread_count": 5})
		}); err != nil {
			t.Fatalf("seed unread_count: %v", err)
		}
		grantActionPrivileges(t, ctx)

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		recorder := useRecordingBroadcaster(t)

		client.WithoutRedirects().
			ActingAs(&fix.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fix.tenant.ID}).
			WithHeader("Accept", "application/json").
			PostJSON("/conversations/"+fix.conv.UUID+"/messages", map[string]any{
				"direction": models.MessageDirectionInternalNote,
				"body":      "Internal observation only.",
			}).
			AssertStatus(http.StatusCreated)

		stored := loadStoredConversationForTest(t, ctx, fix.tenant.ID, fix.user.ID, fix.conv.ID)
		if stored.UnreadCount != 5 {
			t.Fatalf("unread_count = %d, want 5 unchanged", stored.UnreadCount)
		}
		if stored.AssignedAgentID == nil || *stored.AssignedAgentID != aiAgent.ID {
			t.Fatalf("assigned_agent_id = %v, want AI agent %d unchanged", stored.AssignedAgentID, aiAgent.ID)
		}
		if stored.AIPaused || stored.AIPausedAt != nil || stored.AIPauseReason != nil {
			t.Fatalf("expected AI pause fields unchanged, got paused=%v at=%v reason=%v", stored.AIPaused, stored.AIPausedAt, stored.AIPauseReason)
		}
		if stored.LastMessageAt != nil {
			t.Fatalf("last_message_at = %v, want nil unchanged", stored.LastMessageAt)
		}

		singleEvent(t, recorder, ws.EventInternalNoteCreated)
		dispatched.AssertNotDispatched[conversation.ConversationAssigned]()
		dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
		queued.AssertNothingPushed()
	})

	t.Run("validation_and_authorization_errors_emit_no_takeover", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		fixValid := seedActionsFixture(t, client, "msg-take-err-ok", "msg-take-err-ok@example.test", true, true)
		fixNoAgent := seedActionsFixture(t, client, "msg-take-err-no", "msg-take-err-no@example.test", false, false)
		for _, f := range []actionsFixture{fixValid, fixNoAgent} {
			if err := (services.TenantContext{}).WithTenantTx(ctx, f.tenant.ID, f.user.ID, func(txCtx context.Context) error {
				return model.Update(txCtx, &f.conv, db.Values{"unread_count": 3})
			}); err != nil {
				t.Fatalf("seed unread_count: %v", err)
			}
		}
		grantActionPrivileges(t, ctx)

		queued := queuetest.New(client)
		dispatched := eventtest.New(client)
		recorder := useRecordingBroadcaster(t)

		client.WithoutRedirects().
			ActingAs(&fixValid.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixValid.tenant.ID}).
			WithHeader("Accept", "application/json").
			PostJSON("/conversations/"+fixValid.conv.UUID+"/messages", map[string]any{
				"direction": models.MessageDirectionOutbound,
				"body":      "   ",
			}).
			AssertStatus(http.StatusUnprocessableEntity)

		client.WithoutRedirects().
			ActingAs(&fixNoAgent.user).
			WithSession(map[string]any{middleware.ActiveTenantSessionKey: fixNoAgent.tenant.ID}).
			WithHeader("Accept", "application/json").
			PostJSON("/conversations/"+fixNoAgent.conv.UUID+"/messages", map[string]any{
				"direction": models.MessageDirectionOutbound,
				"body":      "Unauthorized actor.",
			}).
			AssertStatus(http.StatusForbidden)

		for _, f := range []actionsFixture{fixValid, fixNoAgent} {
			stored := loadStoredConversationForTest(t, ctx, f.tenant.ID, f.user.ID, f.conv.ID)
			if stored.UnreadCount != 3 || stored.AIPaused || stored.AssignedAgentID != nil {
				t.Fatalf("expected conversation %s unchanged, got %+v", f.conv.UUID, stored)
			}
		}

		assertNothingRecorded(t, recorder)
		dispatched.AssertNotDispatched[conversation.ConversationAssigned]()
		dispatched.AssertNotDispatched[conversation.ConversationUpdated]()
		queued.AssertNothingPushed()
	})
}
