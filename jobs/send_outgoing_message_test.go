package jobs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/broadcast"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/bootstrap"
	"app/conversation"
	"app/inbox"
	"app/jobs"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

type outgoingJobFixture struct {
	tenantID   int64
	tenantUUID string
	inbox      models.Inbox
	contact    models.Contact
	agent      models.Agent
	conv       models.Conversation
}

type stubTestDriver struct {
	channel string
	sendFn  func(ctx context.Context, msg inbox.OutboundMessage) (inbox.SendResult, error)
}

func (d stubTestDriver) Channel() string { return d.channel }

func (d stubTestDriver) Send(ctx context.Context, msg inbox.OutboundMessage) (inbox.SendResult, error) {
	return d.sendFn(ctx, msg)
}

func seedOutgoingJobFixture(t *testing.T, ctx context.Context, slug, channel string, cfg inbox.Config) (outgoingJobFixture, string) {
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
		contact       models.Contact
		agent         models.Agent
		conv          models.Conversation
		webhookSecret string
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantRow.ID, func(txCtx context.Context) error {
		inb = models.Inbox{
			TenantID: tenantRow.ID,
			UUID:     fmt.Sprintf("40000000-0000-4000-8000-%012d", tenantRow.ID),
			Name:     "Support " + slug,
			Channel:  channel,
		}
		if cfg != nil {
			var err error
			webhookSecret, err = inbox.Create(txCtx, &inb, cfg)
			if err != nil {
				return err
			}
		} else {
			inb.EncryptedConfig = "enc"
			inb.WebhookSecret = "sec"
			if err := model.Create(txCtx, &inb); err != nil {
				return err
			}
		}

		contact = models.Contact{
			TenantID: tenantRow.ID,
			UUID:     fmt.Sprintf("50000000-0000-4000-8000-%012d", tenantRow.ID),
			Name:     "Customer " + slug,
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		agent = models.Agent{
			TenantID:    tenantRow.ID,
			UUID:        fmt.Sprintf("60000000-0000-4000-8000-%012d", tenantRow.ID),
			Kind:        models.AgentKindAI,
			DisplayName: "JEV",
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}

		var windowExpiresAt *time.Time
		if channel == models.InboxChannelWhatsApp {
			exp := date.Now(txCtx).Add(24 * time.Hour)
			windowExpiresAt = &exp
		}

		conv = models.Conversation{
			TenantID:                 tenantRow.ID,
			UUID:                     fmt.Sprintf("70000000-0000-4000-8000-%012d", tenantRow.ID),
			InboxID:                  inb.ID,
			ContactID:                contact.ID,
			Status:                   models.ConversationStatusOpen,
			MessagingWindowExpiresAt: windowExpiresAt,
		}
		return model.Create(txCtx, &conv)
	}); err != nil {
		t.Fatalf("seed outgoing fixture %s: %v", slug, err)
	}

	return outgoingJobFixture{
		tenantID:   tenantRow.ID,
		tenantUUID: tenantRow.UUID,
		inbox:      inb,
		contact:    contact,
		agent:      agent,
		conv:       conv,
	}, webhookSecret
}

func createOutboundMessage(t *testing.T, ctx context.Context, fix outgoingJobFixture, status string, senderType string, agentID *int64, body string) models.Message {
	t.Helper()

	var msg models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		msg = models.Message{
			TenantID:        fix.tenantID,
			UUID:            fmt.Sprintf("80000000-0000-4000-8000-%012d", time.Now().UnixNano()%1_000_000_000_000),
			ConversationID:  fix.conv.ID,
			Direction:       models.MessageDirectionOutbound,
			SenderType:      senderType,
			SenderAgentID:   agentID,
			Body:            body,
			DeliveryStatus:  status,
			ChannelMetadata: db.NewJSON(map[string]any{"origin": "composer"}),
		}
		return model.Create(txCtx, &msg)
	}); err != nil {
		t.Fatalf("create outbound message: %v", err)
	}

	return msg
}

func TestSendOutgoingMessageJobClaimsCallsDriverPersistsSentAndBroadcastsAfterCommit(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix, _ := seedOutgoingJobFixture(t, ctx, "outgoing-success", models.InboxChannelWhatsApp, nil)
	msg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "Your order shipped!")

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	reg := inbox.NewRegistry()
	var seenClaimedStatus string
	var seenAttempts int64
	var driverCalls int
	if err := reg.Register(stubTestDriver{
		channel: models.InboxChannelWhatsApp,
		sendFn: func(_ context.Context, outbound inbox.OutboundMessage) (inbox.SendResult, error) {
			driverCalls++
			seenClaimedStatus = outbound.Message.DeliveryStatus
			seenAttempts = outbound.Message.Attempts
			extID := "wamid.out.42"
			return inbox.SendResult{
				Channel:           models.InboxChannelWhatsApp,
				ExternalMessageID: &extID,
				ChannelMetadata:   map[string]any{"provider": "whatsapp", "accepted": true},
			}, nil
		},
	}); err != nil {
		t.Fatalf("register custom driver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		MessageID:  msg.ID,
	}).AssertSucceeded()

	if driverCalls != 1 {
		t.Fatalf("driverCalls = %d, want 1", driverCalls)
	}
	if seenClaimedStatus != models.MessageDeliveryStatusProcessing {
		t.Fatalf("driver saw delivery_status = %q, want %q", seenClaimedStatus, models.MessageDeliveryStatusProcessing)
	}
	if seenAttempts != 1 {
		t.Fatalf("driver saw attempts = %d, want 1", seenAttempts)
	}

	var updated models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		updated, err = model.Query[models.Message]().WhereEq("id", msg.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload message: %v", err)
	}

	if updated.DeliveryStatus != models.MessageDeliveryStatusSent {
		t.Fatalf("delivery_status = %q, want %q", updated.DeliveryStatus, models.MessageDeliveryStatusSent)
	}
	if updated.Attempts != 1 {
		t.Fatalf("attempts = %d, want 1", updated.Attempts)
	}
	if updated.LastError != nil {
		t.Fatalf("expected last_error nil, got %q", *updated.LastError)
	}
	if updated.ExternalMessageID == nil || *updated.ExternalMessageID != "wamid.out.42" {
		t.Fatalf("external_message_id = %v, want wamid.out.42", updated.ExternalMessageID)
	}
	if updated.ChannelMetadata.V["origin"] != "composer" || updated.ChannelMetadata.V["provider"] != "whatsapp" || updated.ChannelMetadata.V["accepted"] != true {
		t.Fatalf("unexpected merged channel_metadata: %#v", updated.ChannelMetadata.V)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	dispatched.AssertDispatched(func(ev conversation.MessageSent) bool {
		return ev.TenantUUID == fix.tenantUUID &&
			ev.ConversationUUID == fix.conv.UUID &&
			ev.InboxUUID == fix.inbox.UUID &&
			ev.ContactUUID == fix.contact.UUID &&
			ev.MessageUUID == msg.UUID &&
			ev.Channel == models.InboxChannelWhatsApp &&
			ev.Direction == models.MessageDirectionOutbound &&
			ev.SenderType == models.MessageSenderTypeAgent &&
			ev.AgentUUID == fix.agent.UUID &&
			ev.AgentKind == models.AgentKindAI &&
			ev.DeliveryStatus == models.MessageDeliveryStatusSent &&
			ev.Body == "Your order shipped!" &&
			ev.ExternalMessageID != nil && *ev.ExternalMessageID == "wamid.out.42"
	})

	assertRecordedCount(t, recorder, ws.EventMessageSent, 1)
	recorded := recordedEventsNamed(recorder, ws.EventMessageSent)[0]
	if len(recorded.Channels) != 2 ||
		recorded.Channels[0] != broadcast.Private("tenant."+fix.tenantUUID+".inboxes").String() ||
		recorded.Channels[1] != broadcast.Private("tenant."+fix.tenantUUID+".conversation."+fix.conv.UUID).String() {
		t.Fatalf("unexpected message.sent channels: %v", recorded.Channels)
	}
	sent := decodeRecordedEvent[ws.MessageSent](t, recorded)
	if sent.MessageUUID != msg.UUID ||
		sent.DeliveryStatus != models.MessageDeliveryStatusSent ||
		sent.AgentUUID != fix.agent.UUID ||
		sent.AgentKind != models.AgentKindAI {
		t.Fatalf("unexpected message.sent payload: %+v", sent)
	}
}

func TestSendOutgoingMessageJobDriverFailurePersistsSanitizedLastErrorWithoutSecrets(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	cfg := inbox.Config{
		"smtp_host":    "smtp.secret-relay.example",
		"smtp_pass":    "super-secret-smtp-password",
		"api_key":      "sk_live_very_secret_key_123",
		"access_token": "tok_live_bearer_xyz987",
	}
	fix, webhookSecret := seedOutgoingJobFixture(t, ctx, "outgoing-fail", models.InboxChannelEmail, cfg)
	msg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeSystem, nil, "System notification")

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	reg := inbox.NewRegistry()
	if err := reg.Register(stubTestDriver{
		channel: models.InboxChannelEmail,
		sendFn: func(_ context.Context, outbound inbox.OutboundMessage) (inbox.SendResult, error) {
			return inbox.SendResult{}, fmt.Errorf(
				"POST https://mailer:rawpass99@smtp.secret-relay.example/send?access_token=tok_live_bearer_xyz987 failed: "+
					"Authorization: Bearer tok_live_bearer_xyz987 smtp_pass=super-secret-smtp-password "+
					"api_key=sk_live_very_secret_key_123 webhook=%s enc=%s raw_secret=%s (550 rejected)",
				webhookSecret,
				outbound.Inbox.EncryptedConfig,
				outbound.Inbox.WebhookSecret,
			)
		},
	}); err != nil {
		t.Fatalf("register failing driver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		MessageID:  msg.ID,
	}).AssertFailed()

	var updated models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		updated, err = model.Query[models.Message]().WhereEq("id", msg.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload failed message: %v", err)
	}

	if updated.DeliveryStatus != models.MessageDeliveryStatusFailed {
		t.Fatalf("delivery_status = %q, want %q", updated.DeliveryStatus, models.MessageDeliveryStatusFailed)
	}
	if updated.Attempts != 1 {
		t.Fatalf("attempts = %d, want 1", updated.Attempts)
	}
	if updated.LastError == nil || *updated.LastError == "" {
		t.Fatal("expected sanitized last_error to be populated")
	}

	forbiddenSubstrings := []string{
		"smtp.secret-relay.example",
		"super-secret-smtp-password",
		"sk_live_very_secret_key_123",
		"tok_live_bearer_xyz987",
		"rawpass99",
		webhookSecret,
		fix.inbox.EncryptedConfig,
		fix.inbox.WebhookSecret,
	}
	for _, secret := range forbiddenSubstrings {
		if strings.Contains(*updated.LastError, secret) {
			t.Fatalf("last_error leaked sensitive value %q: %q", secret, *updated.LastError)
		}
	}
	if !strings.Contains(*updated.LastError, "550 rejected") {
		t.Fatalf("expected non-secret diagnostic context preserved in last_error, got %q", *updated.LastError)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	dispatched.AssertDispatched(func(ev conversation.MessageSent) bool {
		return ev.MessageUUID == msg.UUID &&
			ev.DeliveryStatus == models.MessageDeliveryStatusFailed &&
			ev.SenderType == models.MessageSenderTypeSystem &&
			ev.AgentUUID == "" &&
			ev.AgentKind == ""
	})

	assertRecordedCount(t, recorder, ws.EventMessageSent, 1)
	failed := decodeRecordedEvent[ws.MessageSent](t, recordedEventsNamed(recorder, ws.EventMessageSent)[0])
	if failed.MessageUUID != msg.UUID || failed.DeliveryStatus != models.MessageDeliveryStatusFailed {
		t.Fatalf("unexpected message.sent payload: %+v", failed)
	}
}

func TestSendOutgoingMessageJobDoesNotClaimNonPendingNonOutboundOrCrossTenant(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fixA, _ := seedOutgoingJobFixture(t, ctx, "outgoing-guard-a", models.InboxChannelLivechat, nil)
	fixB, _ := seedOutgoingJobFixture(t, ctx, "outgoing-guard-b", models.InboxChannelLivechat, nil)

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	reg := inbox.NewRegistry()
	var driverCalls int
	if err := reg.Register(stubTestDriver{
		channel: models.InboxChannelLivechat,
		sendFn: func(_ context.Context, _ inbox.OutboundMessage) (inbox.SendResult, error) {
			driverCalls++
			return inbox.SendResult{Channel: models.InboxChannelLivechat, Stub: true}, nil
		},
	}); err != nil {
		t.Fatalf("register driver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	// Already processing / sent / failed messages must not increment attempts or call ChannelDriver.Send.
	for _, status := range []string{
		models.MessageDeliveryStatusProcessing,
		models.MessageDeliveryStatusSent,
		models.MessageDeliveryStatusFailed,
	} {
		msg := createOutboundMessage(t, ctx, fixA, status, models.MessageSenderTypeAgent, &fixA.agent.ID, "status "+status)
		client.Attempt(jobs.SendOutgoingMessageJob{
			TenantID:   fixA.tenantID,
			TenantUUID: fixA.tenantUUID,
			MessageID:  msg.ID,
		}).AssertSucceeded()

		var reloaded models.Message
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fixA.tenantID, func(txCtx context.Context) error {
			var err error
			reloaded, err = model.Query[models.Message]().WhereEq("id", msg.ID).First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("reload %s message: %v", status, err)
		}
		if reloaded.Attempts != 0 || reloaded.DeliveryStatus != status {
			t.Fatalf("non-pending message (%s) mutated: attempts=%d status=%q", status, reloaded.Attempts, reloaded.DeliveryStatus)
		}
	}

	// Internal notes must never be claimed or passed to ChannelDriver.Send.
	var note models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fixA.tenantID, func(txCtx context.Context) error {
		note = models.Message{
			TenantID:       fixA.tenantID,
			UUID:           "90000000-0000-4000-8000-000000000001",
			ConversationID: fixA.conv.ID,
			Direction:      models.MessageDirectionInternalNote,
			SenderType:     models.MessageSenderTypeAgent,
			SenderAgentID:  &fixA.agent.ID,
			Body:           "Private internal note",
			DeliveryStatus: models.MessageDeliveryStatusPending,
		}
		return model.Create(txCtx, &note)
	}); err != nil {
		t.Fatalf("create internal note: %v", err)
	}
	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fixA.tenantID,
		TenantUUID: fixA.tenantUUID,
		MessageID:  note.ID,
	}).AssertFailed()

	// Cross-tenant message_id must fail without calling ChannelDriver.Send or mutating tenant B's row.
	tenantBMsg := createOutboundMessage(t, ctx, fixB, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fixB.agent.ID, "Tenant B msg")
	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fixA.tenantID,
		TenantUUID: fixA.tenantUUID,
		MessageID:  tenantBMsg.ID,
	}).AssertFailed()

	var reloadedB models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fixB.tenantID, func(txCtx context.Context) error {
		var err error
		reloadedB, err = model.Query[models.Message]().WhereEq("id", tenantBMsg.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload tenant B message: %v", err)
	}
	if reloadedB.DeliveryStatus != models.MessageDeliveryStatusPending || reloadedB.Attempts != 0 {
		t.Fatalf("cross-tenant attempt mutated tenant B message: %+v", reloadedB)
	}

	if driverCalls != 0 {
		t.Fatalf("expected 0 driver calls for non-claimable messages, got %d", driverCalls)
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](0)
	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("expected no broadcasts, got %d: %+v", got, recorder.Events())
	}

	// Invalid queue payloads fail immediately without touching drivers or broadcasts.
	for _, bad := range []jobs.SendOutgoingMessageJob{
		{TenantID: 0, TenantUUID: fixA.tenantUUID, MessageID: 1},
		{TenantID: fixA.tenantID, TenantUUID: "   ", MessageID: 1},
		{TenantID: fixA.tenantID, TenantUUID: fixA.tenantUUID, MessageID: 0},
	} {
		client.Attempt(bad).AssertFailed()
	}
	if driverCalls != 0 {
		t.Fatalf("expected 0 driver calls for invalid payloads, got %d", driverCalls)
	}
}

func TestSendOutgoingMessageJobRollsBackEventsWhenOuterTransactionAborts(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix, _ := seedOutgoingJobFixture(t, ctx, "outgoing-rollback", models.InboxChannelMeta, nil)
	msg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "Rolled back outbound")

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	err := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := (jobs.SendOutgoingMessageJob{
			TenantID:   fix.tenantID,
			TenantUUID: fix.tenantUUID,
			MessageID:  msg.ID,
		}).Handle(txCtx); err != nil {
			return err
		}

		return errors.New("abort outer transaction")
	})
	if err == nil {
		t.Fatal("expected outer transaction abort error")
	}

	dispatched.AssertNothingDispatched()
	if got := len(recorder.Events()); got != 0 {
		t.Fatalf("expected no broadcasts, got %d: %+v", got, recorder.Events())
	}
}

func TestSendOutgoingMessageJobQueueSerializationRoundTrip(t *testing.T) {
	client := tests.New(t, laraveltest.Queue("database"))
	ctx := client.Context()
	fix, _ := seedOutgoingJobFixture(t, ctx, "outgoing-queue", models.InboxChannelMercadoLibre, nil)
	msg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "Queued reply")

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	if _, err := queue.Dispatch(ctx, jobs.SendOutgoingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		MessageID:  msg.ID,
	}); err != nil {
		t.Fatalf("dispatch SendOutgoingMessageJob: %v", err)
	}

	client.Command("queue:work --stop-when-empty").AssertSuccessful()
	client.AssertDatabaseCount("jobs", 0)

	var updated models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		updated, err = model.Query[models.Message]().WhereEq("id", msg.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload queued message: %v", err)
	}
	if updated.DeliveryStatus != models.MessageDeliveryStatusSent || updated.Attempts != 1 {
		t.Fatalf("unexpected queued message state: status=%q attempts=%d", updated.DeliveryStatus, updated.Attempts)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 1)
}

func TestSendOutgoingMessageJobConcurrentClaimAllowsSingleWinner(t *testing.T) {
	adminURL := resolveJobsPoolAdminURL(t)
	isolatedURL := createJobsIsolatedDatabase(t, adminURL)

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         isolatedURL,
		"DB_MAX_CONNECTIONS":   "8",
		"DB_READ_HOSTS":        "",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SEARCH_ENGINE":        "database",
		"SESSION_DRIVER":       "memory",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))
	ctx := client.Context()

	allMigrations, err := laravel.Migrations(bootstrap.Options())
	if err != nil {
		t.Fatalf("collect migrations: %v", err)
	}
	if _, err := (db.Migrator{DB: db.From(ctx), Migrations: allMigrations}).Migrate(ctx); err != nil {
		t.Fatalf("migrate isolated database: %v", err)
	}

	fix, _ := seedOutgoingJobFixture(t, ctx, "outgoing-race", models.InboxChannelWhatsApp, nil)
	msg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "Race test")

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	reg := inbox.NewRegistry()
	var driverCalls atomic.Int32
	if err := reg.Register(stubTestDriver{
		channel: models.InboxChannelWhatsApp,
		sendFn: func(_ context.Context, _ inbox.OutboundMessage) (inbox.SendResult, error) {
			driverCalls.Add(1)
			time.Sleep(10 * time.Millisecond)
			return inbox.SendResult{Channel: models.InboxChannelWhatsApp, Stub: true}, nil
		},
	}); err != nil {
		t.Fatalf("register race driver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	const workers = 6
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, workers)

	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			errs[idx] = (jobs.SendOutgoingMessageJob{
				TenantID:   fix.tenantID,
				TenantUUID: fix.tenantUUID,
				MessageID:  msg.ID,
			}).Handle(ctx)
		}(i)
	}

	close(start)
	wg.Wait()

	for i, workerErr := range errs {
		if workerErr != nil {
			t.Fatalf("worker %d returned error: %v", i, workerErr)
		}
	}

	if got := driverCalls.Load(); got != 1 {
		t.Fatalf("ChannelDriver.Send called %d times across %d concurrent claimants, want 1", got, workers)
	}

	var updated models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		updated, err = model.Query[models.Message]().WhereEq("id", msg.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload raced message: %v", err)
	}
	if updated.DeliveryStatus != models.MessageDeliveryStatusSent || updated.Attempts != 1 {
		t.Fatalf("unexpected raced message state: status=%q attempts=%d", updated.DeliveryStatus, updated.Attempts)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 1)
}

func resolveJobsPoolAdminURL(t *testing.T) string {
	t.Helper()

	if u := strings.TrimSpace(os.Getenv("DATABASE_URL")); u != "" {
		return u
	}

	env := config.ReadTestingEnv(config.Root())
	if u := strings.TrimSpace(env.String("DB_TEST_URL", "")); u != "" {
		return u
	}
	if u := strings.TrimSpace(env.String("DATABASE_URL", "")); u != "" {
		return u
	}

	t.Fatal("concurrent claim test requires DATABASE_URL or DB_TEST_URL")
	return ""
}

func createJobsIsolatedDatabase(t *testing.T, adminURL string) string {
	t.Helper()

	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("parse admin database URL: %v", err)
	}

	baseName := strings.TrimPrefix(u.Path, "/")
	if baseName == "" {
		baseName = "krm_desk"
	}
	dbName := fmt.Sprintf("%s_jobs_%d", baseName, time.Now().UnixNano())
	u.Path = "/" + dbName
	isolatedURL := u.String()

	if err := db.CreateDatabase(t.Context(), db.Config{URL: isolatedURL}, postgres.Driver); err != nil {
		t.Fatalf("create isolated jobs test database %q: %v", dbName, err)
	}

	t.Cleanup(func() {
		adminConn, err := db.Open(db.Config{URL: adminURL}, postgres.Driver)
		if err != nil {
			t.Errorf("open admin connection for cleanup: %v", err)
			return
		}
		defer func() { _ = adminConn.Close() }()

		dropSQL := "DROP DATABASE IF EXISTS " + adminConn.Dialect().Quote(dbName) + " WITH (FORCE)"
		if _, err := adminConn.Exec(context.Background(), dropSQL); err != nil {
			t.Errorf("drop isolated jobs test database %q: %v", dbName, err)
		}
	})

	return isolatedURL
}

func TestSendOutgoingMessageJobWithRealWhatsAppDriverSendsTextAndSingleAttachment(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	cfg := inbox.Config{
		"phone_number_id": "44556677",
		"access_token":    "EAA-job-access-token-123",
		"verify_token":    "job-verify-token-456",
		"api_version":     "v21.0",
		"app_secret":      "job-app-secret-789",
	}
	fix, _ := seedOutgoingJobFixture(t, ctx, "wa-job-ok", models.InboxChannelWhatsApp, cfg)
	phone := "5215551112233"
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.contact, db.Values{"phone": phone})
	}); err != nil {
		t.Fatalf("update contact phone: %v", err)
	}

	storage, err := services.NewLocalMediaStorage(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalMediaStorage error = %v", err)
	}
	pngBytes := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0x33}, 48)...)
	attUUID := "91000000-0000-4000-8000-000000000001"
	storagePath := fmt.Sprintf("tenants/%d/conversations/%d/%s.png", fix.tenantID, fix.conv.ID, attUUID)
	if err := storage.Save(ctx, storagePath, bytes.NewReader(pngBytes)); err != nil {
		t.Fatalf("storage.Save error = %v", err)
	}

	var calls []string
	var seq atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v21.0/44556677/media":
			_, _ = w.Write([]byte(`{"id":"wa-uploaded-media-888"}`))
		case "/v21.0/44556677/messages":
			idx := seq.Add(1)
			_, _ = fmt.Fprintf(w, `{"messaging_product":"whatsapp","messages":[{"id":"wamid.real.%d"}]}`, idx)
		default:
			t.Fatalf("unexpected WhatsApp request: %s", r.URL.Path)
		}
	}))
	defer server.Close()

	reg := inbox.NewRegistry()
	if err := reg.Register(inbox.NewWhatsAppDriver(
		inbox.WithWhatsAppHTTPClient(server.Client()),
		inbox.WithWhatsAppBaseURL(server.URL),
		inbox.WithWhatsAppMediaStorage(storage),
	)); err != nil {
		t.Fatalf("register WhatsAppDriver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	textMsg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "Hello via WhatsApp")
	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		MessageID:  textMsg.ID,
	}).AssertSucceeded()

	attMsg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "Receipt photo")
	var attRow models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		attRow = models.Attachment{
			TenantID:         fix.tenantID,
			UUID:             attUUID,
			ConversationID:   fix.conv.ID,
			MessageID:        attMsg.ID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      storagePath,
			OriginalFilename: "receipt.png",
			MimeType:         "image/png",
			SizeBytes:        int64(len(pngBytes)),
			Status:           models.AttachmentStatusReady,
		}
		return model.Create(txCtx, &attRow)
	}); err != nil {
		t.Fatalf("create attachment row: %v", err)
	}

	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		MessageID:  attMsg.ID,
	}).AssertSucceeded()

	wantCalls := []string{
		"POST /v21.0/44556677/messages",
		"POST /v21.0/44556677/media",
		"POST /v21.0/44556677/messages",
	}
	if strings.Join(calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("calls = %v, want %v", calls, wantCalls)
	}

	var updatedText, updatedAttMsg models.Message
	var updatedAtt models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		updatedText, err = model.Query[models.Message]().WhereEq("id", textMsg.ID).First(txCtx)
		if err != nil {
			return err
		}
		updatedAttMsg, err = model.Query[models.Message]().WhereEq("id", attMsg.ID).First(txCtx)
		if err != nil {
			return err
		}
		updatedAtt, err = model.Query[models.Attachment]().WhereEq("id", attRow.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload persisted rows: %v", err)
	}

	if updatedText.DeliveryStatus != models.MessageDeliveryStatusSent || updatedText.ExternalMessageID == nil || *updatedText.ExternalMessageID != "wamid.real.1" {
		t.Fatalf("unexpected text message result: status=%q wamid=%v", updatedText.DeliveryStatus, updatedText.ExternalMessageID)
	}
	if updatedAttMsg.DeliveryStatus != models.MessageDeliveryStatusSent || updatedAttMsg.ExternalMessageID == nil || *updatedAttMsg.ExternalMessageID != "wamid.real.2" {
		t.Fatalf("unexpected attachment message result: status=%q wamid=%v", updatedAttMsg.DeliveryStatus, updatedAttMsg.ExternalMessageID)
	}
	if updatedAtt.ExternalMediaID == nil || *updatedAtt.ExternalMediaID != "wa-uploaded-media-888" {
		t.Fatalf("attachment external_media_id = %v, want wa-uploaded-media-888", updatedAtt.ExternalMediaID)
	}

	dispatched.AssertDispatchedTimes[conversation.MessageSent](2)
	dispatched.AssertDispatched(func(ev conversation.MessageSent) bool {
		return ev.MessageUUID == attMsg.UUID &&
			ev.InteractionType == fix.conv.InteractionType &&
			ev.MessagingWindowExpiresAt != nil &&
			len(ev.Attachments) == 1 &&
			ev.Attachments[0].UUID == attUUID &&
			ev.Attachments[0].OriginalFilename == "receipt.png" &&
			ev.Attachments[0].MimeType == "image/png" &&
			ev.Attachments[0].ExternalMediaID != nil &&
			*ev.Attachments[0].ExternalMediaID == "wa-uploaded-media-888" &&
			ev.Attachments[0].Status == models.AttachmentStatusReady
	})

	assertRecordedCount(t, recorder, ws.EventMessageSent, 2)
	var attachmentBroadcast *ws.RecordedEvent
	for _, recorded := range recordedEventsNamed(recorder, ws.EventMessageSent) {
		ev := decodeRecordedEvent[ws.MessageSent](t, recorded)
		if ev.MessageUUID == attMsg.UUID {
			attachmentBroadcast = &recorded
			break
		}
	}
	if attachmentBroadcast == nil {
		t.Fatalf("no message.sent broadcast for attachment message %s: %+v", attMsg.UUID, recorder.Events())
	}
	raw, err := json.Marshal(attachmentBroadcast.Payload)
	if err != nil {
		t.Fatalf("marshal recorded message.sent payload: %v", err)
	}
	if strings.Contains(string(raw), storagePath) {
		t.Fatalf("ws.MessageSent leaked storage_path: %s", raw)
	}
	ev := decodeRecordedEvent[ws.MessageSent](t, *attachmentBroadcast)
	if ev.InteractionType != fix.conv.InteractionType ||
		ev.MessagingWindowExpiresAt == nil ||
		len(ev.Attachments) != 1 ||
		ev.Attachments[0].UUID != attUUID ||
		ev.Attachments[0].ExternalMediaID == nil ||
		*ev.Attachments[0].ExternalMediaID != "wa-uploaded-media-888" {
		t.Fatalf("unexpected attachment message.sent payload: %+v", ev)
	}
}

func TestSendOutgoingMessageJobWithRealWhatsAppDriverSanitizesCredentialsInLastError(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	const (
		accessToken = "EAA-job-leak-access-token-111"
		verifyToken = "job-leak-verify-token-222"
		appSecret   = "job-leak-app-secret-333"
	)

	cfg := inbox.Config{
		"phone_number_id": "11223344",
		"access_token":    accessToken,
		"verify_token":    verifyToken,
		"app_secret":      appSecret,
	}
	fix, webhookSecret := seedOutgoingJobFixture(t, ctx, "wa-job-fail", models.InboxChannelWhatsApp, cfg)
	phone := "5215553334444"
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.contact, db.Values{"phone": phone})
	}); err != nil {
		t.Fatalf("update contact phone: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"message": "Auth failed access_token=" + accessToken + " app_secret=" + appSecret + " webhook_secret=" + webhookSecret,
				"type":    "OAuthException",
				"code":    190,
			},
		})
	}))
	defer server.Close()

	reg := inbox.NewRegistry()
	if err := reg.Register(inbox.NewWhatsAppDriver(
		inbox.WithWhatsAppHTTPClient(server.Client()),
		inbox.WithWhatsAppBaseURL(server.URL),
	)); err != nil {
		t.Fatalf("register WhatsAppDriver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	msg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "Should fail safely")
	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		MessageID:  msg.ID,
	}).AssertFailed()

	var updated models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		updated, err = model.Query[models.Message]().WhereEq("id", msg.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload failed message: %v", err)
	}

	if updated.DeliveryStatus != models.MessageDeliveryStatusFailed {
		t.Fatalf("delivery_status = %q, want failed", updated.DeliveryStatus)
	}
	if updated.ExternalMessageID != nil {
		t.Fatalf("external_message_id = %v, want nil", *updated.ExternalMessageID)
	}
	if updated.LastError == nil || *updated.LastError == "" {
		t.Fatal("expected sanitized last_error to be populated")
	}

	for _, secret := range []string{
		accessToken,
		verifyToken,
		appSecret,
		webhookSecret,
		fix.inbox.EncryptedConfig,
		fix.inbox.WebhookSecret,
	} {
		if strings.Contains(*updated.LastError, secret) {
			t.Fatalf("last_error leaked secret %q: %q", secret, *updated.LastError)
		}
	}
	if !strings.Contains(*updated.LastError, "OAuthException") {
		t.Fatalf("expected non-secret diagnostic details preserved in last_error, got %q", *updated.LastError)
	}
}

func TestSendOutgoingMessageJobWhatsApp24HourWindowValidation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	fixWA, _ := seedOutgoingJobFixture(t, ctx, "wa-window", models.InboxChannelWhatsApp, nil)
	fixEmail, _ := seedOutgoingJobFixture(t, ctx, "email-window", models.InboxChannelEmail, nil)

	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	reg := inbox.NewRegistry()
	var driverCalls int
	for _, ch := range []string{models.InboxChannelWhatsApp, models.InboxChannelEmail} {
		channel := ch
		if err := reg.Register(stubTestDriver{
			channel: channel,
			sendFn: func(_ context.Context, _ inbox.OutboundMessage) (inbox.SendResult, error) {
				driverCalls++
				extID := "ext-" + channel
				return inbox.SendResult{Channel: channel, ExternalMessageID: &extID}, nil
			},
		}); err != nil {
			t.Fatalf("register driver %s: %v", channel, err)
		}
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	setWindow := func(tenantID, convID int64, expiresAt *time.Time) {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
			_, err := db.Table("conversations").
				WhereEq("tenant_id", tenantID).
				WhereEq("id", convID).
				Update(txCtx, db.Values{"messaging_window_expires_at": expiresAt})
			return err
		}); err != nil {
			t.Fatalf("update messaging_window_expires_at: %v", err)
		}
	}

	now := date.Now(ctx)
	past := now.Add(-time.Minute)
	exact := now
	future := now.Add(time.Minute)

	for _, tc := range []struct {
		name      string
		expiresAt *time.Time
	}{
		{name: "past", expiresAt: &past},
		{name: "exact_boundary", expiresAt: &exact},
		{name: "missing_nil", expiresAt: nil},
	} {
		setWindow(fixWA.tenantID, fixWA.conv.ID, tc.expiresAt)
		msg := createOutboundMessage(t, ctx, fixWA, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fixWA.agent.ID, "Blocked "+tc.name)

		client.Attempt(jobs.SendOutgoingMessageJob{
			TenantID:   fixWA.tenantID,
			TenantUUID: fixWA.tenantUUID,
			MessageID:  msg.ID,
		}).AssertFailed()

		var updated models.Message
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fixWA.tenantID, func(txCtx context.Context) error {
			var err error
			updated, err = model.Query[models.Message]().WhereEq("id", msg.ID).First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("%s: reload message: %v", tc.name, err)
		}

		if updated.DeliveryStatus != models.MessageDeliveryStatusFailed {
			t.Fatalf("%s: delivery_status = %q, want failed", tc.name, updated.DeliveryStatus)
		}
		if updated.Attempts != 1 {
			t.Fatalf("%s: attempts = %d, want 1", tc.name, updated.Attempts)
		}
		if updated.LastError == nil || *updated.LastError != "WhatsApp 24-hour messaging window has expired" {
			t.Fatalf("%s: last_error = %v, want %q", tc.name, updated.LastError, "WhatsApp 24-hour messaging window has expired")
		}
	}

	if driverCalls != 0 {
		t.Fatalf("expected 0 driver calls when WhatsApp window expired, got %d", driverCalls)
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](3)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 3)

	// Internal notes are allowed on a WhatsApp conversation with an expired window and
	// are never mutated or failed by SendOutgoingMessageJob.
	setWindow(fixWA.tenantID, fixWA.conv.ID, &past)
	var note models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fixWA.tenantID, func(txCtx context.Context) error {
		note = models.Message{
			TenantID:       fixWA.tenantID,
			UUID:           "92000000-0000-4000-8000-000000000001",
			ConversationID: fixWA.conv.ID,
			Direction:      models.MessageDirectionInternalNote,
			SenderType:     models.MessageSenderTypeAgent,
			SenderAgentID:  &fixWA.agent.ID,
			Body:           "Note during expired window",
			DeliveryStatus: models.MessageDeliveryStatusSent,
		}
		return model.Create(txCtx, &note)
	}); err != nil {
		t.Fatalf("create internal note: %v", err)
	}
	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fixWA.tenantID,
		TenantUUID: fixWA.tenantUUID,
		MessageID:  note.ID,
	}).AssertFailed()
	var reloadedNote models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fixWA.tenantID, func(txCtx context.Context) error {
		var err error
		reloadedNote, err = model.Query[models.Message]().WhereEq("id", note.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload internal note: %v", err)
	}
	if reloadedNote.DeliveryStatus != models.MessageDeliveryStatusSent || reloadedNote.LastError != nil {
		t.Fatalf("internal_note unexpectedly mutated: status=%q last_error=%v", reloadedNote.DeliveryStatus, reloadedNote.LastError)
	}

	// Non-WhatsApp channels are unaffected by WhatsApp 24-hour window validation.
	setWindow(fixEmail.tenantID, fixEmail.conv.ID, &past)
	emailMsg := createOutboundMessage(t, ctx, fixEmail, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fixEmail.agent.ID, "Email reply")
	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fixEmail.tenantID,
		TenantUUID: fixEmail.tenantUUID,
		MessageID:  emailMsg.ID,
	}).AssertSucceeded()
	if driverCalls != 1 {
		t.Fatalf("expected email driver call = 1, got %d", driverCalls)
	}

	// Active WhatsApp window succeeds.
	setWindow(fixWA.tenantID, fixWA.conv.ID, &future)
	openMsg := createOutboundMessage(t, ctx, fixWA, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fixWA.agent.ID, "Within window")
	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fixWA.tenantID,
		TenantUUID: fixWA.tenantUUID,
		MessageID:  openMsg.ID,
	}).AssertSucceeded()
	if driverCalls != 2 {
		t.Fatalf("expected WhatsApp driver call = 2, got %d", driverCalls)
	}

	// Outer transaction rollback suppresses AfterCommit events on expired window failures.
	setWindow(fixWA.tenantID, fixWA.conv.ID, &past)
	rollbackMsg := createOutboundMessage(t, ctx, fixWA, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fixWA.agent.ID, "Rollback expired")
	err := db.Transaction(ctx, func(txCtx context.Context) error {
		_ = (jobs.SendOutgoingMessageJob{
			TenantID:   fixWA.tenantID,
			TenantUUID: fixWA.tenantUUID,
			MessageID:  rollbackMsg.ID,
		}).Handle(txCtx)
		return errors.New("abort outer tx")
	})
	if err == nil {
		t.Fatal("expected outer transaction abort error")
	}
	dispatched.AssertDispatchedTimes[conversation.MessageSent](5)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 5)
}

func TestSendOutgoingMessageJobSanitizesInternalIdentifiersAndRejectsUnreadyAttachment(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := tests.New(t, laraveltest.Env(map[string]string{
		"APP_KEY": appKey,
	}))
	ctx := client.Context()

	const (
		accessToken = "EAA-internal-leak-token-555"
		appSecret   = "app-secret-internal-666"
	)
	cfg := inbox.Config{
		"phone_number_id": "99887766",
		"access_token":    accessToken,
		"app_secret":      appSecret,
	}
	fix, webhookSecret := seedOutgoingJobFixture(t, ctx, "wa-internal-id", models.InboxChannelWhatsApp, cfg)
	phone := "5215557778899"
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		return model.Update(txCtx, &fix.contact, db.Values{"phone": phone})
	}); err != nil {
		t.Fatalf("update contact phone: %v", err)
	}

	// Non-ready attachment fails cleanly without hitting WhatsApp Cloud API endpoints.
	var httpCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpCalls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	reg := inbox.NewRegistry()
	if err := reg.Register(inbox.NewWhatsAppDriver(
		inbox.WithWhatsAppHTTPClient(server.Client()),
		inbox.WithWhatsAppBaseURL(server.URL),
	)); err != nil {
		t.Fatalf("register WhatsAppDriver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	pendingAttMsg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "Unready media")
	storagePath := fmt.Sprintf("tenants/%d/conversations/%d/93000000-0000-4000-8000-000000000001.png", fix.tenantID, fix.conv.ID)
	var attRow models.Attachment
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		attRow = models.Attachment{
			TenantID:         fix.tenantID,
			UUID:             "93000000-0000-4000-8000-000000000001",
			ConversationID:   fix.conv.ID,
			MessageID:        pendingAttMsg.ID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      storagePath,
			OriginalFilename: "pending.png",
			MimeType:         "image/png",
			SizeBytes:        128,
			Status:           models.AttachmentStatusPending,
		}
		return model.Create(txCtx, &attRow)
	}); err != nil {
		t.Fatalf("create pending attachment: %v", err)
	}

	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		MessageID:  pendingAttMsg.ID,
	}).AssertFailed()
	if httpCalls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls for non-ready attachment, got %d", httpCalls.Load())
	}

	// Internal identifiers and storage paths in driver errors must be redacted.
	stubReg := inbox.NewRegistry()
	if err := stubReg.Register(stubTestDriver{
		channel: models.InboxChannelWhatsApp,
		sendFn: func(_ context.Context, _ inbox.OutboundMessage) (inbox.SendResult, error) {
			return inbox.SendResult{}, fmt.Errorf(
				"delivery error tenant_id=%d inbox_id=%d conversation_id=%d message_id=%d contact_id=%d attachment_id=%d custom_path=custom/private/path/secret-file.png "+
					`{"tenant_id":%d,"storage_path":%q,"access_token":%q,"app_secret":%q,"webhook_secret":%q,"encrypted_config":%q}`,
				fix.tenantID, fix.inbox.ID, fix.conv.ID, pendingAttMsg.ID, fix.contact.ID, attRow.ID,
				fix.tenantID, storagePath, accessToken, appSecret, webhookSecret, fix.inbox.EncryptedConfig,
			)
		},
	}); err != nil {
		t.Fatalf("register stub driver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(stubReg))

	leakMsg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "Check redaction")
	leakStoragePath := "custom/private/path/secret-file.png"
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		leakAtt := models.Attachment{
			TenantID:         fix.tenantID,
			UUID:             "93000000-0000-4000-8000-000000000002",
			ConversationID:   fix.conv.ID,
			MessageID:        leakMsg.ID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      leakStoragePath,
			OriginalFilename: "leak.png",
			MimeType:         "image/png",
			SizeBytes:        64,
			Status:           models.AttachmentStatusReady,
		}
		return model.Create(txCtx, &leakAtt)
	}); err != nil {
		t.Fatalf("create leak attachment: %v", err)
	}
	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		MessageID:  leakMsg.ID,
	}).AssertFailed()

	var updated models.Message
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var err error
		updated, err = model.Query[models.Message]().WhereEq("id", leakMsg.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload failed message: %v", err)
	}
	if updated.LastError == nil || *updated.LastError == "" {
		t.Fatal("expected sanitized last_error")
	}

	for _, forbidden := range []string{
		accessToken,
		appSecret,
		webhookSecret,
		fix.inbox.EncryptedConfig,
		storagePath,
		leakStoragePath,
		fmt.Sprintf("tenant_id=%d", fix.tenantID),
		fmt.Sprintf("inbox_id=%d", fix.inbox.ID),
		fmt.Sprintf("conversation_id=%d", fix.conv.ID),
		fmt.Sprintf("message_id=%d", pendingAttMsg.ID),
		fmt.Sprintf("contact_id=%d", fix.contact.ID),
		fmt.Sprintf("attachment_id=%d", attRow.ID),
		fmt.Sprintf(`"tenant_id":%d`, fix.tenantID),
	} {
		if strings.Contains(*updated.LastError, forbidden) {
			t.Fatalf("last_error leaked %q: %q", forbidden, *updated.LastError)
		}
	}
}
