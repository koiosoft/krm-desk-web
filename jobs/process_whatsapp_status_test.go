package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/broadcast"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/str"

	"app/conversation"
	"app/inbox"
	"app/jobs"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

func createWhatsAppMessageWithWamid(
	t *testing.T,
	ctx context.Context,
	fix outgoingJobFixture,
	direction string,
	deliveryStatus string,
	wamid string,
	metadata map[string]any,
) models.Message {
	t.Helper()

	if metadata == nil {
		metadata = map[string]any{}
	}

	senderType := models.MessageSenderTypeAgent
	senderAgentID := &fix.agent.ID
	if direction == models.MessageDirectionInbound {
		senderType = models.MessageSenderTypeContact
		senderAgentID = nil
	}

	var extID *string
	if wamid != "" {
		extID = &wamid
	}

	var msg models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		msg = models.Message{
			TenantID:          fix.tenantID,
			UUID:              str.UUID7(),
			ConversationID:    fix.conv.ID,
			Direction:         direction,
			SenderType:        senderType,
			SenderAgentID:     senderAgentID,
			Body:              "WhatsApp message",
			DeliveryStatus:    deliveryStatus,
			ExternalMessageID: extID,
			ChannelMetadata:   db.NewJSON(metadata),
		}
		return model.Create(txCtx, &msg)
	}); err != nil {
		t.Fatalf("create message: %v", err)
	}

	return msg
}

func reloadMessageForTenant(t *testing.T, ctx context.Context, tenantID, messageID int64) models.Message {
	t.Helper()

	var msg models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		msg, err = model.Query[models.Message]().
			WhereEq("tenant_id", tenantID).
			WhereEq("id", messageID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload message %d: %v", messageID, err)
	}

	return msg
}

func TestProcessWhatsAppStatusJobMonotonicProgressionAndDelayedEventIgnorance(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix, _ := seedOutgoingJobFixture(t, ctx, "wa-status-mono", models.InboxChannelWhatsApp, nil)

	priorErr := "temporary glitch"
	msg := createWhatsAppMessageWithWamid(t, ctx, fix, models.MessageDirectionOutbound, models.MessageDeliveryStatusPending, "wamid.mono.1", map[string]any{
		"provider": "whatsapp",
	})
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		_, err := db.Table("messages").WhereEq("tenant_id", fix.tenantID).WhereEq("id", msg.ID).Update(txCtx, db.Values{"last_error": priorErr})
		return err
	}); err != nil {
		t.Fatalf("seed prior last_error: %v", err)
	}

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	// 1. pending -> sent
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           fix.inbox.ID,
		InboxUUID:         fix.inbox.UUID,
		ExternalMessageID: "wamid.mono.1",
		Status:            "sent",
		RecipientID:       "15551230001",
		Timestamp:         "1700000001",
		ChannelMetadata:   map[string]any{"provider": "whatsapp", "whatsapp_status": "sent"},
	}).AssertSucceeded()

	updated := reloadMessageForTenant(t, ctx, fix.tenantID, msg.ID)
	if updated.DeliveryStatus != models.MessageDeliveryStatusSent {
		t.Fatalf("after sent: delivery_status = %q, want %q", updated.DeliveryStatus, models.MessageDeliveryStatusSent)
	}
	if updated.LastError != nil {
		t.Fatalf("after sent: expected last_error cleared, got %q", *updated.LastError)
	}
	if updated.ChannelMetadata.V["whatsapp_status"] != "sent" {
		t.Fatalf("after sent: whatsapp_status = %v, want sent", updated.ChannelMetadata.V["whatsapp_status"])
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 1)

	// 2. sent -> delivered (preserves delivery_status = "sent")
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           fix.inbox.ID,
		InboxUUID:         fix.inbox.UUID,
		ExternalMessageID: "wamid.mono.1",
		Status:            "delivered",
		RecipientID:       "15551230001",
		Timestamp:         "1700000002",
		ChannelMetadata:   map[string]any{"provider": "whatsapp", "whatsapp_status": "delivered"},
	}).AssertSucceeded()

	updated = reloadMessageForTenant(t, ctx, fix.tenantID, msg.ID)
	if updated.DeliveryStatus != models.MessageDeliveryStatusSent {
		t.Fatalf("after delivered: delivery_status = %q, want %q", updated.DeliveryStatus, models.MessageDeliveryStatusSent)
	}
	if updated.ChannelMetadata.V["whatsapp_status"] != "delivered" {
		t.Fatalf("after delivered: whatsapp_status = %v, want delivered", updated.ChannelMetadata.V["whatsapp_status"])
	}
	if updated.ChannelMetadata.V["whatsapp_status_timestamp"] != "1700000002" {
		t.Fatalf("after delivered: timestamp = %v, want 1700000002", updated.ChannelMetadata.V["whatsapp_status_timestamp"])
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](2)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 2)

	// 3. Delayed sent and duplicate delivered must be ignored without extra broadcasts.
	for _, delayed := range []struct {
		status string
		ts     string
	}{
		{status: "sent", ts: "1700000000"},
		{status: "delivered", ts: "1700000002"},
	} {
		client.Attempt(jobs.ProcessWhatsAppStatusJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			InboxUUID:         fix.inbox.UUID,
			ExternalMessageID: "wamid.mono.1",
			Status:            delayed.status,
			Timestamp:         delayed.ts,
			ChannelMetadata:   map[string]any{"provider": "whatsapp", "whatsapp_status": delayed.status},
		}).AssertSucceeded()
	}

	updated = reloadMessageForTenant(t, ctx, fix.tenantID, msg.ID)
	if updated.ChannelMetadata.V["whatsapp_status"] != "delivered" {
		t.Fatalf("after delayed events: whatsapp_status = %v, want delivered", updated.ChannelMetadata.V["whatsapp_status"])
	}
	if updated.ChannelMetadata.V["whatsapp_status_timestamp"] != "1700000002" {
		t.Fatalf("after delayed events: timestamp regressed to %v", updated.ChannelMetadata.V["whatsapp_status_timestamp"])
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](2)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 2)

	// 4. delivered -> read (preserves delivery_status = "sent")
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		ExternalMessageID: "wamid.mono.1",
		Status:            "read",
		Timestamp:         "1700000003",
		ChannelMetadata:   map[string]any{"provider": "whatsapp", "whatsapp_status": "read"},
	}).AssertSucceeded()

	updated = reloadMessageForTenant(t, ctx, fix.tenantID, msg.ID)
	if updated.DeliveryStatus != models.MessageDeliveryStatusSent {
		t.Fatalf("after read: delivery_status = %q, want %q", updated.DeliveryStatus, models.MessageDeliveryStatusSent)
	}
	if updated.ChannelMetadata.V["whatsapp_status"] != "read" {
		t.Fatalf("after read: whatsapp_status = %v, want read", updated.ChannelMetadata.V["whatsapp_status"])
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](3)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 3)

	// 5. Delayed delivered, sent, read, and failed after read must all be ignored.
	for _, delayed := range []string{"sent", "delivered", "read", "failed"} {
		errMsg := "late failure"
		client.Attempt(jobs.ProcessWhatsAppStatusJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			ExternalMessageID: "wamid.mono.1",
			Status:            delayed,
			Timestamp:         "1700000000",
			ErrorMessage:      &errMsg,
			ChannelMetadata:   map[string]any{"provider": "whatsapp", "whatsapp_status": delayed},
		}).AssertSucceeded()
	}

	updated = reloadMessageForTenant(t, ctx, fix.tenantID, msg.ID)
	if updated.DeliveryStatus != models.MessageDeliveryStatusSent {
		t.Fatalf("after post-read delayed events: delivery_status = %q, want %q", updated.DeliveryStatus, models.MessageDeliveryStatusSent)
	}
	if updated.ChannelMetadata.V["whatsapp_status"] != "read" {
		t.Fatalf("after post-read delayed events: whatsapp_status = %v, want read", updated.ChannelMetadata.V["whatsapp_status"])
	}
	if updated.ChannelMetadata.V["whatsapp_status_timestamp"] != "1700000003" {
		t.Fatalf("after post-read delayed events: timestamp = %v, want 1700000003", updated.ChannelMetadata.V["whatsapp_status_timestamp"])
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](3)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 3)

	// 6. Legacy wa_status key in existing metadata is also respected monotonically.
	legacyMsg := createWhatsAppMessageWithWamid(t, ctx, fix, models.MessageDirectionOutbound, models.MessageDeliveryStatusSent, "wamid.legacy.1", map[string]any{
		"wa_status": "delivered",
	})
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		ExternalMessageID: "wamid.legacy.1",
		Status:            "sent",
	}).AssertSucceeded()
	legacyUpdated := reloadMessageForTenant(t, ctx, fix.tenantID, legacyMsg.ID)
	if legacyUpdated.ChannelMetadata.V["whatsapp_status"] != nil {
		t.Fatalf("delayed sent mutated legacy wa_status message: %#v", legacyUpdated.ChannelMetadata.V)
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](3)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 3)
}

func TestProcessWhatsAppStatusJobOutOfOrderCombinations(t *testing.T) {
	cases := []struct {
		name               string
		initialDelivery    string
		initialMeta        map[string]any
		sequence           []string
		wantDeliveryStatus string
		wantWAStatus       string
		wantBroadcasts     int
	}{
		{
			name:               "duplicate sent is ignored",
			initialDelivery:    models.MessageDeliveryStatusPending,
			sequence:           []string{"sent", "sent"},
			wantDeliveryStatus: models.MessageDeliveryStatusSent,
			wantWAStatus:       "sent",
			wantBroadcasts:     1,
		},
		{
			name:               "delivered before sent promotes processing to sent and ignores late sent",
			initialDelivery:    models.MessageDeliveryStatusProcessing,
			sequence:           []string{"delivered", "sent"},
			wantDeliveryStatus: models.MessageDeliveryStatusSent,
			wantWAStatus:       "delivered",
			wantBroadcasts:     1,
		},
		{
			name:               "read before delivered and sent ignores both late events",
			initialDelivery:    models.MessageDeliveryStatusProcessing,
			sequence:           []string{"read", "delivered", "sent"},
			wantDeliveryStatus: models.MessageDeliveryStatusSent,
			wantWAStatus:       "read",
			wantBroadcasts:     1,
		},
		{
			name:               "sent then read skips delivered and ignores late delivered",
			initialDelivery:    models.MessageDeliveryStatusPending,
			sequence:           []string{"sent", "read", "delivered"},
			wantDeliveryStatus: models.MessageDeliveryStatusSent,
			wantWAStatus:       "read",
			wantBroadcasts:     2,
		},
		{
			name:               "delivered ignores late failed",
			initialDelivery:    models.MessageDeliveryStatusSent,
			initialMeta:        map[string]any{"whatsapp_status": "delivered"},
			sequence:           []string{"failed"},
			wantDeliveryStatus: models.MessageDeliveryStatusSent,
			wantWAStatus:       "delivered",
			wantBroadcasts:     0,
		},
		{
			name:               "failed delivery_status without whatsapp_status ignores sent delivered read",
			initialDelivery:    models.MessageDeliveryStatusFailed,
			sequence:           []string{"sent", "delivered", "read"},
			wantDeliveryStatus: models.MessageDeliveryStatusFailed,
			wantWAStatus:       "",
			wantBroadcasts:     0,
		},
		{
			name:               "repeated failed on already failed delivery without whatsapp_status is ignored",
			initialDelivery:    models.MessageDeliveryStatusFailed,
			sequence:           []string{"failed", "failed"},
			wantDeliveryStatus: models.MessageDeliveryStatusFailed,
			wantWAStatus:       "",
			wantBroadcasts:     0,
		},
		{
			name:               "failed delivery with sent whatsapp_status ignores incoming failed",
			initialDelivery:    models.MessageDeliveryStatusFailed,
			initialMeta:        map[string]any{"whatsapp_status": "sent"},
			sequence:           []string{"failed"},
			wantDeliveryStatus: models.MessageDeliveryStatusFailed,
			wantWAStatus:       "sent",
			wantBroadcasts:     0,
		},
		{
			name:               "first failed applies then repeated failed is ignored",
			initialDelivery:    models.MessageDeliveryStatusSent,
			initialMeta:        map[string]any{"whatsapp_status": "sent"},
			sequence:           []string{"failed", "failed"},
			wantDeliveryStatus: models.MessageDeliveryStatusFailed,
			wantWAStatus:       "failed",
			wantBroadcasts:     1,
		},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := tests.New(t)
			ctx := client.Context()
			fix, _ := seedOutgoingJobFixture(t, ctx, fmt.Sprintf("wa-status-ooo-%d", i), models.InboxChannelWhatsApp, nil)

			wamid := fmt.Sprintf("wamid.ooo.%d", i)
			msg := createWhatsAppMessageWithWamid(t, ctx, fix, models.MessageDirectionOutbound, tc.initialDelivery, wamid, tc.initialMeta)

			dispatched := eventtest.New(client)
			recorder := newOfflineJobRecorder(t)

			for stepIdx, st := range tc.sequence {
				var errMsg *string
				if st == "failed" {
					s := "late webhook failure"
					errMsg = &s
				}
				client.Attempt(jobs.ProcessWhatsAppStatusJob{
					TenantID:          fix.tenantID,
					TenantUUID:        fix.tenantUUID,
					InboxID:           fix.inbox.ID,
					InboxUUID:         fix.inbox.UUID,
					ExternalMessageID: wamid,
					Status:            st,
					Timestamp:         fmt.Sprintf("17000010%02d", stepIdx),
					ErrorMessage:      errMsg,
				}).AssertSucceeded()
			}

			updated := reloadMessageForTenant(t, ctx, fix.tenantID, msg.ID)
			if updated.DeliveryStatus != tc.wantDeliveryStatus {
				t.Fatalf("delivery_status = %q, want %q", updated.DeliveryStatus, tc.wantDeliveryStatus)
			}
			if updated.DeliveryStatus != models.MessageDeliveryStatusPending &&
				updated.DeliveryStatus != models.MessageDeliveryStatusProcessing &&
				updated.DeliveryStatus != models.MessageDeliveryStatusSent &&
				updated.DeliveryStatus != models.MessageDeliveryStatusFailed {
				t.Fatalf("invalid delivery_status %q", updated.DeliveryStatus)
			}
			gotWAStatus, _ := updated.ChannelMetadata.V["whatsapp_status"].(string)
			if gotWAStatus != tc.wantWAStatus {
				t.Fatalf("whatsapp_status = %q, want %q", gotWAStatus, tc.wantWAStatus)
			}
			dispatched.AssertDispatchedTimes[conversation.MessageSent](tc.wantBroadcasts)
			assertRecordedCount(t, recorder, ws.EventMessageSent, tc.wantBroadcasts)
		})
	}
}

func TestProcessWhatsAppStatusJobUnknownWamidAndCrossTenantIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix1, _ := seedOutgoingJobFixture(t, ctx, "wa-status-t1", models.InboxChannelWhatsApp, nil)
	fix2, _ := seedOutgoingJobFixture(t, ctx, "wa-status-t2", models.InboxChannelWhatsApp, nil)

	msg1 := createWhatsAppMessageWithWamid(t, ctx, fix1, models.MessageDirectionOutbound, models.MessageDeliveryStatusSent, "wamid.shared.isolation", map[string]any{
		"provider": "whatsapp",
	})
	inbound := createWhatsAppMessageWithWamid(t, ctx, fix1, models.MessageDirectionInbound, models.MessageDeliveryStatusSent, "wamid.inbound.only", map[string]any{
		"provider": "whatsapp",
	})

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	// Unknown wamid acknowledges cleanly without fatal failure or broadcasts.
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix1.tenantID,
		TenantUUID:        fix1.tenantUUID,
		InboxID:           fix1.inbox.ID,
		InboxUUID:         fix1.inbox.UUID,
		ExternalMessageID: "wamid.does-not-exist",
		Status:            "delivered",
	}).AssertSucceeded()

	// Tenant 2 cannot update Tenant 1's wamid.
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix2.tenantID,
		TenantUUID:        fix2.tenantUUID,
		InboxID:           fix2.inbox.ID,
		InboxUUID:         fix2.inbox.UUID,
		ExternalMessageID: "wamid.shared.isolation",
		Status:            "read",
	}).AssertSucceeded()

	// Inbound message wamid is ignored safely.
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix1.tenantID,
		TenantUUID:        fix1.tenantUUID,
		ExternalMessageID: "wamid.inbound.only",
		Status:            "delivered",
	}).AssertSucceeded()

	reloaded1 := reloadMessageForTenant(t, ctx, fix1.tenantID, msg1.ID)
	if reloaded1.ChannelMetadata.V["whatsapp_status"] != nil {
		t.Fatalf("cross-tenant status mutated tenant 1 message: %#v", reloaded1.ChannelMetadata.V)
	}
	reloadedInbound := reloadMessageForTenant(t, ctx, fix1.tenantID, inbound.ID)
	if reloadedInbound.ChannelMetadata.V["whatsapp_status"] != nil {
		t.Fatalf("status mutated inbound message: %#v", reloadedInbound.ChannelMetadata.V)
	}

	dispatched.AssertNothingDispatched()
	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("expected no broadcasts, got %d: %+v", got, recorder.Events())
	}

	// When both tenants have the same wamid, updating tenant 2 only mutates tenant 2's message.
	shared1 := createWhatsAppMessageWithWamid(t, ctx, fix1, models.MessageDirectionOutbound, models.MessageDeliveryStatusPending, "wamid.both-tenants.1", nil)
	shared2 := createWhatsAppMessageWithWamid(t, ctx, fix2, models.MessageDirectionOutbound, models.MessageDeliveryStatusPending, "wamid.both-tenants.1", nil)

	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix2.tenantID,
		TenantUUID:        fix2.tenantUUID,
		InboxID:           fix2.inbox.ID,
		InboxUUID:         fix2.inbox.UUID,
		ExternalMessageID: "wamid.both-tenants.1",
		Status:            "delivered",
	}).AssertSucceeded()

	reloadedShared1 := reloadMessageForTenant(t, ctx, fix1.tenantID, shared1.ID)
	if reloadedShared1.DeliveryStatus != models.MessageDeliveryStatusPending || reloadedShared1.ChannelMetadata.V["whatsapp_status"] != nil {
		t.Fatalf("tenant 2 update leaked to tenant 1 message: delivery=%q meta=%#v", reloadedShared1.DeliveryStatus, reloadedShared1.ChannelMetadata.V)
	}
	reloadedShared2 := reloadMessageForTenant(t, ctx, fix2.tenantID, shared2.ID)
	if reloadedShared2.DeliveryStatus != models.MessageDeliveryStatusSent || reloadedShared2.ChannelMetadata.V["whatsapp_status"] != "delivered" {
		t.Fatalf("tenant 2 message not updated: delivery=%q meta=%#v", reloadedShared2.DeliveryStatus, reloadedShared2.ChannelMetadata.V)
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 1)

	// Inbox mismatch within the same tenant is also a no-op.
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix1.tenantID,
		TenantUUID:        fix1.tenantUUID,
		InboxID:           fix1.inbox.ID + 9999,
		ExternalMessageID: "wamid.shared.isolation",
		Status:            "read",
	}).AssertSucceeded()
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix1.tenantID,
		TenantUUID:        fix1.tenantUUID,
		InboxUUID:         str.UUID7(),
		ExternalMessageID: "wamid.shared.isolation",
		Status:            "read",
	}).AssertSucceeded()
	if afterMismatch := reloadMessageForTenant(t, ctx, fix1.tenantID, msg1.ID); afterMismatch.ChannelMetadata.V["whatsapp_status"] != nil {
		t.Fatalf("inbox mismatch mutated message: %#v", afterMismatch.ChannelMetadata.V)
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 1)
}

func TestProcessWhatsAppStatusJobFailedEventSanitizesLastErrorAndBroadcastsSafely(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	accessToken := "EAA-status-secret-access-token"
	appSecret := "status-secret-app-key"
	verifyToken := "status-verify-token"
	cfg := inbox.Config{
		"phone_number_id": "100200300400",
		"access_token":    accessToken,
		"verify_token":    verifyToken,
		"api_version":     "v21.0",
		"app_secret":      appSecret,
	}
	fix, webhookSecret := seedOutgoingJobFixture(t, ctx, "wa-status-fail", models.InboxChannelWhatsApp, cfg)
	msg := createWhatsAppMessageWithWamid(t, ctx, fix, models.MessageDirectionOutbound, models.MessageDeliveryStatusSent, "wamid.fail.1", map[string]any{
		"provider":        "whatsapp",
		"whatsapp_status": "sent",
	})

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	rawErrMsg := fmt.Sprintf(
		"POST https://user:topsecret@graph.facebook.com/v21.0/messages failed with Authorization: Bearer %s token=%s webhook=%s {\"api_key\":\"json-secret-value\"}",
		accessToken,
		appSecret,
		webhookSecret,
	)

	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           fix.inbox.ID,
		InboxUUID:         fix.inbox.UUID,
		ExternalMessageID: "wamid.fail.1",
		Status:            "failed",
		RecipientID:       "15557654321",
		Timestamp:         "1700000010",
		ErrorCode:         131026,
		ErrorMessage:      &rawErrMsg,
		ChannelMetadata:   map[string]any{"provider": "whatsapp", "whatsapp_status": "failed"},
	}).AssertSucceeded()

	updated := reloadMessageForTenant(t, ctx, fix.tenantID, msg.ID)
	if updated.DeliveryStatus != models.MessageDeliveryStatusFailed {
		t.Fatalf("delivery_status = %q, want %q", updated.DeliveryStatus, models.MessageDeliveryStatusFailed)
	}
	if updated.ChannelMetadata.V["whatsapp_status"] != "failed" {
		t.Fatalf("whatsapp_status = %v, want failed", updated.ChannelMetadata.V["whatsapp_status"])
	}
	if updated.LastError == nil {
		t.Fatal("expected sanitized last_error to be populated")
	}
	for _, secret := range []string{accessToken, appSecret, verifyToken, webhookSecret, "topsecret", "json-secret-value", fix.inbox.EncryptedConfig, fix.inbox.WebhookSecret} {
		if strings.Contains(*updated.LastError, secret) {
			t.Fatalf("last_error leaked secret %q: %q", secret, *updated.LastError)
		}
	}
	if !strings.Contains(*updated.LastError, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in sanitized last_error, got %q", *updated.LastError)
	}
	if !strings.Contains(*updated.LastError, "131026") {
		t.Fatalf("expected error code 131026 in last_error, got %q", *updated.LastError)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	dispatched.AssertDispatched(func(ev conversation.MessageSent) bool {
		return ev.TenantUUID == fix.tenantUUID &&
			ev.ConversationUUID == fix.conv.UUID &&
			ev.InboxUUID == fix.inbox.UUID &&
			ev.MessageUUID == msg.UUID &&
			ev.DeliveryStatus == models.MessageDeliveryStatusFailed &&
			ev.AgentUUID == fix.agent.UUID &&
			ev.AgentKind == fix.agent.Kind
	})

	assertRecordedCount(t, recorder, ws.EventMessageSent, 1)
	sentEvents := recordedEventsNamed(recorder, ws.EventMessageSent)
	if len(sentEvents) != 1 {
		t.Fatalf("message.sent broadcasts = %d, want 1: %+v", len(sentEvents), recorder.Events())
	}
	recorded := sentEvents[0]
	decoded := recorded.Payload
	for _, forbiddenKey := range []string{"last_error", "tenant_id", "message_id", "inbox_id", "agent_id", "id"} {
		if _, exists := decoded[forbiddenKey]; exists {
			t.Fatalf("broadcast payload exposed forbidden key %q: %+v", forbiddenKey, decoded)
		}
	}
	payload := fmt.Sprintf("%v", decoded)
	for _, forbidden := range []string{accessToken, appSecret, webhookSecret, "[REDACTED]"} {
		if strings.Contains(payload, forbidden) {
			t.Fatalf("broadcast payload leaked %q: %s", forbidden, payload)
		}
	}

	if len(recorded.Channels) != 2 ||
		recorded.Channels[0] != broadcast.Private("tenant."+fix.tenantUUID+".inboxes").String() ||
		recorded.Channels[1] != broadcast.Private("tenant."+fix.tenantUUID+".conversation."+fix.conv.UUID).String() {
		t.Fatalf("message.sent channels = %v", recorded.Channels)
	}
	ev := decodeRecordedEvent[ws.MessageSent](t, recorded)
	if ev.DeliveryStatus != models.MessageDeliveryStatusFailed || ev.MessageUUID != msg.UUID {
		t.Fatalf("message.sent payload = %+v", ev)
	}

	// Delayed sent/delivered/read or duplicate failed must not overwrite failed state.
	for _, delayed := range []string{"sent", "delivered", "read", "failed"} {
		client.Attempt(jobs.ProcessWhatsAppStatusJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			ExternalMessageID: "wamid.fail.1",
			Status:            delayed,
		}).AssertSucceeded()
	}

	afterDelayed := reloadMessageForTenant(t, ctx, fix.tenantID, msg.ID)
	if afterDelayed.DeliveryStatus != models.MessageDeliveryStatusFailed || afterDelayed.ChannelMetadata.V["whatsapp_status"] != "failed" {
		t.Fatalf("failed message regressed after delayed events: delivery=%q meta=%#v", afterDelayed.DeliveryStatus, afterDelayed.ChannelMetadata.V)
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 1)

	// Failed event with nil ErrorMessage and zero ErrorCode uses safe fallback.
	fallbackMsg := createWhatsAppMessageWithWamid(t, ctx, fix, models.MessageDirectionOutbound, models.MessageDeliveryStatusSent, "wamid.fail.fallback", nil)
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		ExternalMessageID: "wamid.fail.fallback",
		Status:            "failed",
	}).AssertSucceeded()
	reloadedFallback := reloadMessageForTenant(t, ctx, fix.tenantID, fallbackMsg.ID)
	if reloadedFallback.LastError == nil || *reloadedFallback.LastError != "channel delivery failed" {
		t.Fatalf("fallback last_error = %v, want %q", reloadedFallback.LastError, "channel delivery failed")
	}

	// Failed event with ErrorCode only uses "whatsapp error <code>".
	codeOnlyMsg := createWhatsAppMessageWithWamid(t, ctx, fix, models.MessageDirectionOutbound, models.MessageDeliveryStatusSent, "wamid.fail.codeonly", nil)
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		ExternalMessageID: "wamid.fail.codeonly",
		Status:            "failed",
		ErrorCode:         131047,
	}).AssertSucceeded()
	reloadedCodeOnly := reloadMessageForTenant(t, ctx, fix.tenantID, codeOnlyMsg.ID)
	if reloadedCodeOnly.LastError == nil || *reloadedCodeOnly.LastError != "whatsapp error 131047" {
		t.Fatalf("code-only last_error = %v, want %q", reloadedCodeOnly.LastError, "whatsapp error 131047")
	}
}

func TestProcessWhatsAppStatusJobRollbackValidationAndQueueRoundTrip(t *testing.T) {
	t.Run("rolls back broadcast when outer transaction aborts", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()
		fix, _ := seedOutgoingJobFixture(t, ctx, "wa-status-rb", models.InboxChannelWhatsApp, nil)
		msg := createWhatsAppMessageWithWamid(t, ctx, fix, models.MessageDirectionOutbound, models.MessageDeliveryStatusSent, "wamid.rb.1", nil)

		dispatched := eventtest.New(client)
		recorder := newOfflineJobRecorder(t)

		err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if err := (jobs.ProcessWhatsAppStatusJob{
				TenantID:          fix.tenantID,
				TenantUUID:        fix.tenantUUID,
				ExternalMessageID: "wamid.rb.1",
				Status:            "delivered",
			}).Handle(txCtx); err != nil {
				return err
			}

			return errors.New("abort outer transaction")
		})
		if err == nil {
			t.Fatal("expected outer transaction abort error")
		}

		reloaded := reloadMessageForTenant(t, ctx, fix.tenantID, msg.ID)
		if reloaded.ChannelMetadata.V["whatsapp_status"] != nil {
			t.Fatalf("expected rolled-back status, got %#v", reloaded.ChannelMetadata.V)
		}
		dispatched.AssertNothingDispatched()
		if got := len(recorder.Events()); got != 0 {
			t.Fatalf("expected no broadcasts, got %d: %+v", got, recorder.Events())
		}
	})

	t.Run("validates required fields and unsupported statuses", func(t *testing.T) {
		client := tests.New(t)
		invalidJobs := []jobs.ProcessWhatsAppStatusJob{
			{TenantID: 0, TenantUUID: "11111111-1111-4111-8111-111111111111", ExternalMessageID: "wamid.1", Status: "sent"},
			{TenantID: 1, TenantUUID: "", ExternalMessageID: "wamid.1", Status: "sent"},
			{TenantID: 1, TenantUUID: "11111111-1111-4111-8111-111111111111", ExternalMessageID: "", Status: "sent"},
			{TenantID: 1, TenantUUID: "11111111-1111-4111-8111-111111111111", ExternalMessageID: "wamid.1", Status: ""},
			{TenantID: 1, TenantUUID: "11111111-1111-4111-8111-111111111111", ExternalMessageID: "wamid.1", Status: "bogus"},
		}
		for _, job := range invalidJobs {
			client.Attempt(job).AssertFailed()
		}
	})

	t.Run("registered in jobs.All and round-trips through database queue", func(t *testing.T) {
		registered := false
		wantType := reflect.TypeOf(jobs.ProcessWhatsAppStatusJob{})
		for _, entry := range jobs.All {
			if reflect.TypeOf(entry) == wantType {
				registered = true
				break
			}
		}
		if !registered {
			t.Fatal("ProcessWhatsAppStatusJob is not registered in jobs.All")
		}

		client := tests.New(t, laraveltest.Queue("database"))
		ctx := client.Context()
		fix, _ := seedOutgoingJobFixture(t, ctx, "wa-status-queue", models.InboxChannelWhatsApp, nil)
		msg := createWhatsAppMessageWithWamid(t, ctx, fix, models.MessageDirectionOutbound, models.MessageDeliveryStatusSent, "wamid.queue.1", nil)

		dispatched := eventtest.New(client)
		recorder := newOfflineJobRecorder(t)

		if _, err := queue.Dispatch(ctx, jobs.ProcessWhatsAppStatusJob{
			TenantID:          fix.tenantID,
			TenantUUID:        fix.tenantUUID,
			InboxID:           fix.inbox.ID,
			InboxUUID:         fix.inbox.UUID,
			ExternalMessageID: "wamid.queue.1",
			Status:            "read",
			Timestamp:         fmt.Sprintf("%d", time.Now().Unix()),
			ChannelMetadata:   map[string]any{"provider": "whatsapp", "whatsapp_status": "read"},
		}); err != nil {
			t.Fatalf("dispatch ProcessWhatsAppStatusJob: %v", err)
		}

		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 0)

		updated := reloadMessageForTenant(t, ctx, fix.tenantID, msg.ID)
		if updated.DeliveryStatus != models.MessageDeliveryStatusSent {
			t.Fatalf("delivery_status = %q, want %q", updated.DeliveryStatus, models.MessageDeliveryStatusSent)
		}
		if updated.ChannelMetadata.V["whatsapp_status"] != "read" {
			t.Fatalf("whatsapp_status = %v, want read", updated.ChannelMetadata.V["whatsapp_status"])
		}
		dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
		assertRecordedCount(t, recorder, ws.EventMessageSent, 1)
	})
}

func TestProcessWhatsAppStatusJobInboxScopedLookupAndDirectionFilter(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix, _ := seedOutgoingJobFixture(t, ctx, "wa-status-scope", models.InboxChannelWhatsApp, nil)

	// Second inbox + conversation in the SAME tenant so a shared external
	// message id can collide across inboxes.
	var inboxB models.Inbox
	var convB models.Conversation
	var convC models.Conversation
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		inboxB = models.Inbox{
			TenantID:        fix.tenantID,
			UUID:            str.UUID7(),
			Name:            "Second WhatsApp inbox",
			Channel:         models.InboxChannelWhatsApp,
			EncryptedConfig: "enc",
			WebhookSecret:   "sec",
		}
		if err := model.Create(txCtx, &inboxB); err != nil {
			return err
		}
		convB = models.Conversation{
			TenantID:  fix.tenantID,
			UUID:      str.UUID7(),
			InboxID:   inboxB.ID,
			ContactID: fix.contact.ID,
			Status:    models.ConversationStatusOpen,
		}
		if err := model.Create(txCtx, &convB); err != nil {
			return err
		}
		// Third conversation in inbox B hosts the inbound decoy: the unique
		// (tenant_id, conversation_id, external_message_id) constraint forbids
		// reusing the wamid inside convB itself.
		convC = models.Conversation{
			TenantID:  fix.tenantID,
			UUID:      str.UUID7(),
			InboxID:   inboxB.ID,
			ContactID: fix.contact.ID,
			Status:    models.ConversationStatusOpen,
		}
		return model.Create(txCtx, &convC)
	}); err != nil {
		t.Fatalf("seed second inbox: %v", err)
	}
	fixB := fix
	fixB.inbox = inboxB
	fixB.conv = convB
	fixC := fix
	fixC.inbox = inboxB
	fixC.conv = convC

	// Same wamid in both inboxes; inbox A's outbound is NEWER (higher id) and
	// an inbound message in inbox B is newest of all. The lookup must still
	// resolve inbox B's outbound message: direction filter excludes the
	// inbound row and the inbox constraint excludes inbox A's newer row.
	shared := "wamid.scope.shared"
	msgB := createWhatsAppMessageWithWamid(t, ctx, fixB, models.MessageDirectionOutbound, models.MessageDeliveryStatusPending, shared, nil)
	msgA := createWhatsAppMessageWithWamid(t, ctx, fix, models.MessageDirectionOutbound, models.MessageDeliveryStatusPending, shared, nil)
	inboundC := createWhatsAppMessageWithWamid(t, ctx, fixC, models.MessageDirectionInbound, models.MessageDeliveryStatusSent, shared, nil)
	if msgA.ID <= msgB.ID || inboundC.ID <= msgA.ID {
		t.Fatalf("expected ascending ids msgB < msgA < inboundC, got %d, %d, %d", msgB.ID, msgA.ID, inboundC.ID)
	}

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           inboxB.ID,
		InboxUUID:         inboxB.UUID,
		ExternalMessageID: shared,
		Status:            "delivered",
	}).AssertSucceeded()

	updatedB := reloadMessageForTenant(t, ctx, fix.tenantID, msgB.ID)
	if updatedB.DeliveryStatus != models.MessageDeliveryStatusSent || updatedB.ChannelMetadata.V["whatsapp_status"] != "delivered" {
		t.Fatalf("inbox B outbound not updated: delivery=%q meta=%#v", updatedB.DeliveryStatus, updatedB.ChannelMetadata.V)
	}
	updatedA := reloadMessageForTenant(t, ctx, fix.tenantID, msgA.ID)
	if updatedA.DeliveryStatus != models.MessageDeliveryStatusPending || updatedA.ChannelMetadata.V["whatsapp_status"] != nil {
		t.Fatalf("inbox A outbound leaked update: delivery=%q meta=%#v", updatedA.DeliveryStatus, updatedA.ChannelMetadata.V)
	}
	reloadedInbound := reloadMessageForTenant(t, ctx, fix.tenantID, inboundC.ID)
	if reloadedInbound.DeliveryStatus != models.MessageDeliveryStatusSent || reloadedInbound.ChannelMetadata.V["whatsapp_status"] != nil {
		t.Fatalf("inbound message mutated: delivery=%q meta=%#v", reloadedInbound.DeliveryStatus, reloadedInbound.ChannelMetadata.V)
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 1)
	dispatched.AssertDispatched(func(ev conversation.MessageSent) bool {
		return ev.ConversationUUID == convB.UUID && ev.InboxUUID == inboxB.UUID && ev.MessageUUID == msgB.UUID
	})

	// Inbox A's own job still resolves its message independently.
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxID:           fix.inbox.ID,
		InboxUUID:         fix.inbox.UUID,
		ExternalMessageID: shared,
		Status:            "read",
	}).AssertSucceeded()
	updatedA = reloadMessageForTenant(t, ctx, fix.tenantID, msgA.ID)
	if updatedA.DeliveryStatus != models.MessageDeliveryStatusSent || updatedA.ChannelMetadata.V["whatsapp_status"] != "read" {
		t.Fatalf("inbox A outbound not updated by its own job: delivery=%q meta=%#v", updatedA.DeliveryStatus, updatedA.ChannelMetadata.V)
	}
	updatedB = reloadMessageForTenant(t, ctx, fix.tenantID, msgB.ID)
	if updatedB.ChannelMetadata.V["whatsapp_status"] != "delivered" {
		t.Fatalf("inbox A job leaked into inbox B message: meta=%#v", updatedB.ChannelMetadata.V)
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](2)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 2)

	// InboxUUID-only job (InboxID == 0) still resolves and applies when the
	// UUID matches, and is a no-op when it does not.
	uuidOnlyMsg := createWhatsAppMessageWithWamid(t, ctx, fixB, models.MessageDirectionOutbound, models.MessageDeliveryStatusPending, "wamid.scope.uuid-only", nil)
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxUUID:         inboxB.UUID,
		ExternalMessageID: "wamid.scope.uuid-only",
		Status:            "delivered",
	}).AssertSucceeded()
	uuidOnlyUpdated := reloadMessageForTenant(t, ctx, fix.tenantID, uuidOnlyMsg.ID)
	if uuidOnlyUpdated.DeliveryStatus != models.MessageDeliveryStatusSent || uuidOnlyUpdated.ChannelMetadata.V["whatsapp_status"] != "delivered" {
		t.Fatalf("inbox-uuid-only job did not apply: delivery=%q meta=%#v", uuidOnlyUpdated.DeliveryStatus, uuidOnlyUpdated.ChannelMetadata.V)
	}
	client.Attempt(jobs.ProcessWhatsAppStatusJob{
		TenantID:          fix.tenantID,
		TenantUUID:        fix.tenantUUID,
		InboxUUID:         str.UUID7(),
		ExternalMessageID: "wamid.scope.uuid-only",
		Status:            "read",
	}).AssertSucceeded()
	uuidOnlyAfterMismatch := reloadMessageForTenant(t, ctx, fix.tenantID, uuidOnlyMsg.ID)
	if uuidOnlyAfterMismatch.ChannelMetadata.V["whatsapp_status"] != "delivered" {
		t.Fatalf("mismatched inbox uuid mutated message: meta=%#v", uuidOnlyAfterMismatch.ChannelMetadata.V)
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](3)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 3)
}
