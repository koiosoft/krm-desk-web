package ws_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/broadcast"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/db"

	"app/conversation"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

const (
	testTenantUUID       = "11111111-1111-4111-8111-111111111111"
	testInboxUUID        = "22222222-2222-4222-8222-222222222222"
	testConversationUUID = "33333333-3333-4333-8333-333333333333"
	testContactUUID      = "44444444-4444-4444-8444-444444444444"
	testMessageUUID      = "55555555-5555-4555-8555-555555555555"
	testAgentUUID        = "66666666-6666-4666-8666-666666666666"
)

func TestChannelNamesProducePrivateWireChannels(t *testing.T) {
	inboxesCh, err := ws.TenantInboxesChannel(testTenantUUID)
	if err != nil {
		t.Fatalf("TenantInboxesChannel() error = %v", err)
	}
	if got, want := inboxesCh.String(), "private-tenant."+testTenantUUID+".inboxes"; got != want {
		t.Fatalf("TenantInboxesChannel().String() = %q, want %q", got, want)
	}

	convCh, err := ws.ConversationChannel(testTenantUUID, testConversationUUID)
	if err != nil {
		t.Fatalf("ConversationChannel() error = %v", err)
	}
	if got, want := convCh.String(), "private-tenant."+testTenantUUID+".conversation."+testConversationUUID; got != want {
		t.Fatalf("ConversationChannel().String() = %q, want %q", got, want)
	}

	for _, bad := range []string{"", " ", "bad.segment", "bad/segment"} {
		if _, err := ws.TenantInboxesChannel(bad); err == nil {
			t.Fatalf("expected TenantInboxesChannel(%q) to fail", bad)
		}
		if _, err := ws.ConversationChannel(testTenantUUID, bad); err == nil {
			t.Fatalf("expected ConversationChannel(%q, %q) to fail", testTenantUUID, bad)
		}
	}
}

func TestBroadcastPayloadsNeverSerializeInternalIDsOrSecrets(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 19, 0, 0, 0, time.UTC)

	secretConfig := "super-secret-encrypted-config-value"
	webhookSecret := "whsec_do_not_leak"
	subject := "Account question"
	extMsgID := "ext-999"

	inboxModel := models.Inbox{
		ID:              901,
		TenantID:        101,
		UUID:            testInboxUUID,
		Name:            "Support Email",
		Channel:         models.InboxChannelEmail,
		Category:        models.InboxCategoryGeneral,
		EncryptedConfig: secretConfig,
		WebhookSecret:   webhookSecret,
		IsActive:        true,
	}

	agentModel := &models.Agent{
		ID:       801,
		TenantID: 101,
		UUID:     testAgentUUID,
		Kind:     models.AgentKindAI,
	}

	if err := ws.PublishInboxUpdated(ctx, ws.NewInboxUpdated(testTenantUUID, inboxModel, "updated", now)); err != nil {
		t.Fatalf("PublishInboxUpdated() error = %v", err)
	}
	if err := ws.PublishConversationCreated(ctx, conversation.ConversationCreated{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		ContactUUID:      testContactUUID,
		Channel:          models.InboxChannelEmail,
		Status:           models.ConversationStatusOpen,
		Subject:          &subject,
		AgentUUID:        testAgentUUID,
		AgentKind:        models.AgentKindHuman,
		CreatedAt:        now,
	}); err != nil {
		t.Fatalf("PublishConversationCreated() error = %v", err)
	}
	if err := ws.PublishConversationUpdated(ctx, conversation.ConversationUpdated{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		ContactUUID:      testContactUUID,
		Status:           models.ConversationStatusResolved,
		PreviousStatus:   models.ConversationStatusOpen,
		Subject:          &subject,
		AgentUUID:        testAgentUUID,
		AgentKind:        models.AgentKindAI,
		UpdatedFields:    []string{"status"},
		UpdatedAt:        now,
	}); err != nil {
		t.Fatalf("PublishConversationUpdated() error = %v", err)
	}
	if err := ws.PublishConversationAssigned(ctx, conversation.ConversationAssigned{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		AgentUUID:        testAgentUUID,
		AgentKind:        models.AgentKindAI,
		AssignedAt:       now,
	}); err != nil {
		t.Fatalf("PublishConversationAssigned() error = %v", err)
	}
	if err := ws.PublishMessageReceived(ctx, conversation.MessageReceived{
		TenantUUID:        testTenantUUID,
		InboxUUID:         testInboxUUID,
		ConversationUUID:  testConversationUUID,
		ContactUUID:       testContactUUID,
		MessageUUID:       testMessageUUID,
		Channel:           models.InboxChannelEmail,
		Direction:         models.MessageDirectionInbound,
		SenderType:        models.MessageSenderTypeContact,
		Body:              "Hello",
		ExternalMessageID: &extMsgID,
		CreatedAt:         now,
	}); err != nil {
		t.Fatalf("PublishMessageReceived() error = %v", err)
	}
	if err := ws.PublishMessageSent(ctx, conversation.MessageSent{
		TenantUUID:        testTenantUUID,
		InboxUUID:         testInboxUUID,
		ConversationUUID:  testConversationUUID,
		ContactUUID:       testContactUUID,
		MessageUUID:       testMessageUUID,
		Channel:           models.InboxChannelEmail,
		Direction:         models.MessageDirectionOutbound,
		SenderType:        models.MessageSenderTypeAgent,
		AgentUUID:         testAgentUUID,
		AgentKind:         models.AgentKindHuman,
		DeliveryStatus:    models.MessageDeliveryStatusSent,
		Body:              "Reply",
		ExternalMessageID: &extMsgID,
		CreatedAt:         now,
	}); err != nil {
		t.Fatalf("PublishMessageSent() error = %v", err)
	}
	if err := ws.PublishInternalNote(ctx, ws.NewInternalNote(testTenantUUID, testConversationUUID, testInboxUUID, models.Message{
		ID:             701,
		TenantID:       101,
		ConversationID: 601,
		UUID:           testMessageUUID,
		Direction:      models.MessageDirectionInternalNote,
		SenderType:     models.MessageSenderTypeAgent,
		Body:           "Private note for teammates",
		CreatedAt:      now,
	}, agentModel)); err != nil {
		t.Fatalf("PublishInternalNote() error = %v", err)
	}
	if err := ws.PublishTyping(ctx, ws.Typing{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		AgentUUID:        testAgentUUID,
		AgentKind:        models.AgentKindAI,
		IsTyping:         true,
		SentAt:           now,
	}); err != nil {
		t.Fatalf("PublishTyping() error = %v", err)
	}
	if err := ws.PublishAvailabilityUpdated(ctx, ws.NewAvailabilityUpdated(testTenantUUID, models.TenantUser{
		ID:           501,
		TenantID:     101,
		UserID:       401,
		Availability: "online",
	}, agentModel, now)); err != nil {
		t.Fatalf("PublishAvailabilityUpdated() error = %v", err)
	}

	recorded := broadcasts.Broadcasts()
	if len(recorded) != 9 {
		t.Fatalf("recorded %d broadcasts, want 9", len(recorded))
	}

	inboxesWire := "private-tenant." + testTenantUUID + ".inboxes"
	convWire := "private-tenant." + testTenantUUID + ".conversation." + testConversationUUID
	wantChannels := map[string][]string{
		ws.EventInboxUpdated:         {inboxesWire},
		ws.EventConversationCreated:  {inboxesWire, convWire},
		ws.EventConversationUpdated:  {inboxesWire, convWire},
		ws.EventConversationAssigned: {inboxesWire, convWire},
		ws.EventMessageReceived:      {inboxesWire, convWire},
		ws.EventMessageSent:          {inboxesWire, convWire},
		ws.EventInternalNoteCreated:  {convWire},
		ws.EventTyping:               {convWire},
		ws.EventAvailabilityUpdated:  {inboxesWire},
	}

	forbiddenKeys := []string{"id", "tenant_id", "inbox_id", "conversation_id", "contact_id", "sender_agent_id", "assigned_agent_id", "agent_id", "user_id", "encrypted_config", "webhook_secret"}
	forbiddenFields := []string{"ID", "TenantID", "InboxID", "ConversationID", "ContactID", "SenderAgentID", "AssignedAgentID", "AgentID", "UserID", "EncryptedConfig", "WebhookSecret"}

	for _, b := range recorded {
		typ := reflect.TypeOf(b.Event)
		for _, field := range forbiddenFields {
			if _, ok := typ.FieldByName(field); ok {
				t.Fatalf("%s must not expose struct field %s", typ.Name(), field)
			}
		}

		expectedChs := wantChannels[b.Name]
		gotChs := make([]string, len(b.Channels))
		for i, ch := range b.Channels {
			gotChs[i] = ch.String()
		}
		if !reflect.DeepEqual(gotChs, expectedChs) {
			t.Fatalf("%s channels = %v, want %v", b.Name, gotChs, expectedChs)
		}

		raw := string(b.Data)
		if strings.Contains(raw, secretConfig) || strings.Contains(raw, webhookSecret) {
			t.Fatalf("%s leaked inbox secret in payload: %s", typ.Name(), raw)
		}

		payload := b.Payload()
		for _, key := range forbiddenKeys {
			if _, exists := payload[key]; exists {
				t.Fatalf("%s payload must not contain key %q: %s", typ.Name(), key, raw)
			}
		}
		if payload["tenant_uuid"] != testTenantUUID {
			t.Fatalf("%s payload missing tenant_uuid=%q: %s", typ.Name(), testTenantUUID, raw)
		}
	}
}

func TestInternalNotesRouteOnlyToInternalAgentConversationChannel(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 19, 5, 0, 0, time.UTC)

	note := ws.NewInternalNote(testTenantUUID, testConversationUUID, testInboxUUID, models.Message{
		ID:         701,
		TenantID:   101,
		UUID:       testMessageUUID,
		Direction:  models.MessageDirectionInternalNote,
		SenderType: models.MessageSenderTypeAgent,
		Body:       "Escalate to billing team",
		CreatedAt:  now,
	}, &models.Agent{
		ID:   801,
		UUID: testAgentUUID,
		Kind: models.AgentKindHuman,
	})

	if err := ws.PublishInternalNote(ctx, note); err != nil {
		t.Fatalf("PublishInternalNote() error = %v", err)
	}

	if err := ws.PublishMessageSent(ctx, conversation.MessageSent{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		MessageUUID:      testMessageUUID,
		Channel:          models.InboxChannelWhatsApp,
		Direction:        models.MessageDirectionInternalNote,
		SenderType:       models.MessageSenderTypeAgent,
		AgentUUID:        testAgentUUID,
		AgentKind:        models.AgentKindHuman,
		DeliveryStatus:   models.MessageDeliveryStatusSent,
		Body:             "Another internal note",
		CreatedAt:        now,
	}); err != nil {
		t.Fatalf("PublishMessageSent(internal_note) error = %v", err)
	}

	badNote := note
	badNote.Direction = models.MessageDirectionOutbound
	if err := ws.PublishInternalNote(ctx, badNote); err == nil {
		t.Fatal("expected PublishInternalNote to reject non-internal-note direction")
	}
	if err := ws.PublishMessageSent(ctx, conversation.MessageSent{
		TenantUUID:       testTenantUUID,
		InboxUUID:        testInboxUUID,
		ConversationUUID: testConversationUUID,
		MessageUUID:      testMessageUUID,
		Channel:          models.InboxChannelWhatsApp,
		Direction:        models.MessageDirectionInbound,
		SenderType:       models.MessageSenderTypeContact,
		Body:             "Invalid direction",
		CreatedAt:        now,
	}); err == nil {
		t.Fatal("expected PublishMessageSent to reject inbound direction")
	}

	wantChannel := "private-tenant." + testTenantUUID + ".conversation." + testConversationUUID
	all := broadcasts.Broadcasts()
	if len(all) != 2 {
		t.Fatalf("got %d broadcasts, want 2", len(all))
	}
	for i, b := range all {
		if len(b.Channels) != 1 || b.Channels[0].String() != wantChannel {
			t.Fatalf("broadcast[%d] channels = %v, want [%s]", i, b.Channels, wantChannel)
		}
		if b.Payload()["direction"] != models.MessageDirectionInternalNote {
			t.Fatalf("broadcast[%d] direction = %v, want %q", i, b.Payload()["direction"], models.MessageDirectionInternalNote)
		}
	}
}

func TestEphemeralTypingEventsPublishImmediatelyWithAgentIdentity(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 19, 10, 0, 0, time.UTC)

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		return ws.PublishTyping(broadcast.ExceptSocket(txCtx, "123.456"), ws.Typing{
			TenantUUID:       testTenantUUID,
			ConversationUUID: testConversationUUID,
			AgentUUID:        testAgentUUID,
			AgentKind:        models.AgentKindAI,
			IsTyping:         true,
			SentAt:           now,
		})
	})
	if err != nil {
		t.Fatalf("PublishTyping() inside tx error = %v", err)
	}

	broadcasts.AssertBroadcasted(func(ev ws.Typing, b broadcasttest.Broadcast) bool {
		payload := b.Payload()
		return !b.Queued &&
			b.Socket == "123.456" &&
			b.Name == ws.EventTyping &&
			len(b.Channels) == 1 &&
			b.Channels[0].String() == "private-tenant."+testTenantUUID+".conversation."+testConversationUUID &&
			payload["agent_uuid"] == testAgentUUID &&
			payload["agent_kind"] == models.AgentKindAI &&
			payload["is_typing"] == true
	})

	if err := ws.PublishTyping(ctx, ws.Typing{
		TenantUUID:       testTenantUUID,
		ConversationUUID: testConversationUUID,
		AgentUUID:        "",
		AgentKind:        models.AgentKindHuman,
		IsTyping:         true,
	}); err == nil {
		t.Fatal("expected PublishTyping without agent_uuid to fail")
	}
	if err := ws.PublishTyping(ctx, ws.Typing{
		TenantUUID:       testTenantUUID,
		ConversationUUID: testConversationUUID,
		AgentUUID:        testAgentUUID,
		AgentKind:        "bot",
		IsTyping:         true,
	}); err == nil {
		t.Fatal("expected PublishTyping with invalid agent_kind to fail")
	}
}

func TestAvailabilityEventsAllowMissingAgentRow(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 19, 15, 0, 0, time.UTC)

	memberOnly := models.TenantUser{
		ID:           10,
		TenantID:     1,
		UserID:       99,
		Role:         "admin",
		Availability: "away",
	}

	if err := ws.PublishAvailabilityUpdated(ctx, ws.NewAvailabilityUpdated(testTenantUUID, memberOnly, nil, now)); err != nil {
		t.Fatalf("PublishAvailabilityUpdated(memberOnly) error = %v", err)
	}

	emptyAgentUUID := ""
	if err := ws.PublishAvailabilityUpdated(ctx, ws.AvailabilityUpdated{
		TenantUUID:   testTenantUUID,
		AgentUUID:    &emptyAgentUUID,
		Availability: "offline",
		UpdatedAt:    now,
	}); err != nil {
		t.Fatalf("PublishAvailabilityUpdated(emptyAgentUUID) error = %v", err)
	}

	recorded := broadcasts.Named(ws.EventAvailabilityUpdated)
	if len(recorded) != 2 {
		t.Fatalf("got %d availability broadcasts, want 2", len(recorded))
	}

	for i, b := range recorded {
		if len(b.Channels) != 1 || b.Channels[0].String() != "private-tenant."+testTenantUUID+".inboxes" {
			t.Fatalf("availability[%d] channels = %v, want private-tenant.%s.inboxes", i, b.Channels, testTenantUUID)
		}
		var decoded map[string]any
		if err := json.Unmarshal(b.Data, &decoded); err != nil {
			t.Fatalf("unmarshal availability[%d]: %v", i, err)
		}
		if val, exists := decoded["agent_uuid"]; exists && val != nil {
			t.Fatalf("availability[%d] expected agent_uuid absent or null, got %v", i, val)
		}
		if _, hasUserID := decoded["user_id"]; hasUserID {
			t.Fatalf("availability[%d] must not expose user_id", i)
		}
		if _, hasAgentID := decoded["agent_id"]; hasAgentID {
			t.Fatalf("availability[%d] must not expose agent_id", i)
		}
	}
}

func TestTransactionalBroadcastsRequireCommit(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	broadcasts := broadcasttest.New(client)
	now := time.Date(2026, 12, 23, 19, 20, 0, 0, time.UTC)

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		inboxErr := ws.PublishInboxUpdated(txCtx, ws.InboxUpdated{
			TenantUUID: testTenantUUID,
			InboxUUID:  testInboxUUID,
			Action:     "updated",
			UpdatedAt:  now,
		})
		if !errors.Is(inboxErr, ws.ErrUncommittedTransaction) {
			t.Fatalf("PublishInboxUpdated inside tx error = %v, want ErrUncommittedTransaction", inboxErr)
		}

		availErr := ws.PublishAvailabilityUpdated(txCtx, ws.AvailabilityUpdated{
			TenantUUID:   testTenantUUID,
			Availability: "online",
			UpdatedAt:    now,
		})
		if !errors.Is(availErr, ws.ErrUncommittedTransaction) {
			t.Fatalf("PublishAvailabilityUpdated inside tx error = %v, want ErrUncommittedTransaction", availErr)
		}

		noteErr := ws.PublishInternalNote(txCtx, ws.InternalNote{
			TenantUUID:       testTenantUUID,
			ConversationUUID: testConversationUUID,
			MessageUUID:      testMessageUUID,
			Body:             "Uncommitted note",
			CreatedAt:        now,
		})
		if !errors.Is(noteErr, ws.ErrUncommittedTransaction) {
			t.Fatalf("PublishInternalNote inside tx error = %v, want ErrUncommittedTransaction", noteErr)
		}

		for name, txErr := range map[string]error{
			"PublishConversationCreated": ws.PublishConversationCreated(txCtx, conversation.ConversationCreated{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				Channel:          models.InboxChannelEmail,
				Status:           models.ConversationStatusOpen,
				CreatedAt:        now,
			}),
			"PublishConversationUpdated": ws.PublishConversationUpdated(txCtx, conversation.ConversationUpdated{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				Status:           models.ConversationStatusOpen,
				UpdatedAt:        now,
			}),
			"PublishConversationAssigned": ws.PublishConversationAssigned(txCtx, conversation.ConversationAssigned{
				TenantUUID:       testTenantUUID,
				ConversationUUID: testConversationUUID,
				AssignedAt:       now,
			}),
			"PublishMessageReceived": ws.PublishMessageReceived(txCtx, conversation.MessageReceived{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				MessageUUID:      testMessageUUID,
				Channel:          models.InboxChannelEmail,
				Direction:        models.MessageDirectionInbound,
				SenderType:       models.MessageSenderTypeContact,
				Body:             "Hi",
				CreatedAt:        now,
			}),
			"PublishMessageSent": ws.PublishMessageSent(txCtx, conversation.MessageSent{
				TenantUUID:       testTenantUUID,
				InboxUUID:        testInboxUUID,
				ConversationUUID: testConversationUUID,
				MessageUUID:      testMessageUUID,
				Channel:          models.InboxChannelEmail,
				Direction:        models.MessageDirectionOutbound,
				SenderType:       models.MessageSenderTypeAgent,
				DeliveryStatus:   models.MessageDeliveryStatusSent,
				Body:             "Hello",
				CreatedAt:        now,
			}),
		} {
			if !errors.Is(txErr, ws.ErrUncommittedTransaction) {
				t.Fatalf("%s inside tx error = %v, want ErrUncommittedTransaction", name, txErr)
			}
		}

		return errors.New("rollback")
	})
	if err == nil {
		t.Fatal("expected rollback error")
	}
	broadcasts.AssertNothingBroadcasted()

	// Rolled-back AfterCommit callbacks must not publish.
	_ = db.Transaction(ctx, func(txCtx context.Context) error {
		if err := services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return ws.PublishInboxUpdated(afterCtx, ws.InboxUpdated{
				TenantUUID: testTenantUUID,
				InboxUUID:  testInboxUUID,
				Action:     "created",
				UpdatedAt:  now,
			})
		}); err != nil {
			return err
		}

		return errors.New("force rollback")
	})
	broadcasts.AssertNothingBroadcasted()

	// Committed AfterCommit callbacks publish with Queued=true.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		return services.AfterCommit(txCtx, func(afterCtx context.Context) error {
			return ws.PublishInboxUpdated(afterCtx, ws.InboxUpdated{
				TenantUUID: testTenantUUID,
				InboxUUID:  testInboxUUID,
				Action:     "created",
				UpdatedAt:  now,
			})
		})
	}); err != nil {
		t.Fatalf("committed transaction failed: %v", err)
	}

	broadcasts.AssertBroadcasted(func(ev ws.InboxUpdated, b broadcasttest.Broadcast) bool {
		return b.Queued &&
			ev.TenantUUID == testTenantUUID &&
			ev.InboxUUID == testInboxUUID &&
			ev.Action == "created"
	})
}
