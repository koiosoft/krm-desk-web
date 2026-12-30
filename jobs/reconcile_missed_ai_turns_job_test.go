package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/str"

	appconfig "app/config"
	"app/jobs"
	"app/models"
	"app/services"
	"app/tests"
)

func seedReconcileJobTenant(t *testing.T, ctx context.Context, slug string, isActive bool) (aiTurnJobFixture, models.AIProfile, models.Agent) {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantRow, err := db.SelectOne[struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
	}](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', ?, NOW(), NOW())
		RETURNING id, uuid
	`, "Reconcile Job Tenant "+slug, slug, isActive)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	var (
		fix     aiTurnJobFixture
		profile models.AIProfile
		agent   models.Agent
	)
	fix.tenantID = tenantRow.ID
	fix.tenantUUID = tenantRow.UUID

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		contact := models.Contact{
			TenantID: fix.tenantID,
			UUID:     str.UUID7(),
			Name:     "Contact " + slug,
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}
		fix.contact = contact

		agent = models.Agent{
			TenantID:    fix.tenantID,
			UUID:        str.UUID7(),
			Kind:        models.AgentKindAI,
			DisplayName: "AI Agent " + slug,
			IsActive:    true,
		}
		if err := model.Create(txCtx, &agent); err != nil {
			return err
		}

		provider := models.AIProvider{
			TenantID: fix.tenantID,
			Name:     "Provider " + slug,
			BaseURL:  "https://api.example.com/v1",
			IsActive: true,
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return err
		}

		aiModel := models.AIModel{
			TenantID:       fix.tenantID,
			AIProviderID:   provider.ID,
			Name:           "Model",
			ModelSlug:      "openai/gpt-4o-mini",
			SupportsVision: true,
			IsActive:       true,
		}
		if err := model.Create(txCtx, &aiModel); err != nil {
			return err
		}

		profile = models.AIProfile{
			TenantID:         fix.tenantID,
			Name:             "Profile " + slug,
			PrimaryModelID:   aiModel.ID,
			CoalesceWindowMS: 4000,
			MediaPolicy:      models.AIProfileMediaPolicyAnalyzeWithAI,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &profile); err != nil {
			return err
		}

		if err := model.Create(txCtx, &models.AgentAIConfig{
			TenantID:    fix.tenantID,
			AgentID:     agent.ID,
			AIProfileID: profile.ID,
		}); err != nil {
			return err
		}

		inbox := models.Inbox{
			TenantID:         fix.tenantID,
			UUID:             str.UUID7(),
			Name:             "Inbox " + slug,
			Channel:          models.InboxChannelWhatsApp,
			Category:         models.InboxCategoryGeneral,
			DefaultAIAgentID: &agent.ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &inbox); err != nil {
			return err
		}
		fix.inbox = inbox

		return nil
	}); err != nil {
		t.Fatalf("seed reconcile job tenant %s: %v", slug, err)
	}

	return fix, profile, agent
}

func seedReconcileJobConversationAndInbound(
	t *testing.T,
	ctx context.Context,
	fix aiTurnJobFixture,
	body string,
	createdAt time.Time,
) (models.Conversation, models.Message) {
	t.Helper()

	var (
		conv models.Conversation
		msg  models.Message
	)
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		exp := createdAt.Add(24 * time.Hour)
		conv = models.Conversation{
			TenantID:                 fix.tenantID,
			UUID:                     str.UUID7(),
			InboxID:                  fix.inbox.ID,
			ContactID:                fix.contact.ID,
			Status:                   models.ConversationStatusOpen,
			InteractionType:          models.ConversationInteractionTypeDirectMessage,
			MessagingWindowExpiresAt: &exp,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}

		row, err := db.SelectOne[struct {
			ID int64 `db:"id"`
		}](txCtx, `
			INSERT INTO messages (
				tenant_id, uuid, conversation_id, direction, sender_type,
				body, delivery_status, channel_metadata, created_at, updated_at
			)
			VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', ?, 'sent', '{}'::jsonb, ?, ?)
			RETURNING id
		`, fix.tenantID, conv.ID, body, createdAt, createdAt)
		if err != nil {
			return err
		}
		msg, err = model.Query[models.Message]().WhereEq("id", row.ID).First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("seed conversation + inbound %q: %v", body, err)
	}

	return conv, msg
}

func TestProcessAITurnJobUniqueContract(t *testing.T) {
	job := jobs.ProcessAITurnJob{
		TenantID:         42,
		TriggerMessageID: 9001,
	}

	if got, want := job.UniqueID(), "42:9001"; got != want {
		t.Fatalf("UniqueID() = %q, want %q", got, want)
	}

	mediaJob := jobs.ProcessAITurnJob{
		TenantID:          42,
		TriggerMessageID:  9001,
		MediaAttachmentID: 77,
	}
	if got, want := mediaJob.UniqueID(), "42:9001:media:77"; got != want {
		t.Fatalf("media re-enqueue UniqueID() = %q, want %q", got, want)
	}

	opts := job.JobOptions()
	minUniqueFor := time.Duration(appconfig.DefaultAIReconcileGraceSeconds)*time.Second + opts.RetryFor
	if opts.UniqueFor <= minUniqueFor {
		t.Fatalf("UniqueFor = %s, want > %s (AI_RECONCILE_GRACE_SECONDS + RetryFor)", opts.UniqueFor, minUniqueFor)
	}
}

func TestReconcileMissedAITurnsJobEnumeratesActiveTenantsAndDeduplicatesScans(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"AI_RECONCILE_WINDOW_MINUTES": "15",
		"AI_RECONCILE_GRACE_SECONDS":  "120",
	}))
	ctx := client.Context()

	now := time.Date(2026, 12, 30, 2, 0, 0, 0, time.UTC)
	client.TravelTo(now)

	active1, _, _ := seedReconcileJobTenant(t, ctx, "rec-active-1", true)
	active2, _, _ := seedReconcileJobTenant(t, ctx, "rec-active-2", true)
	inactive, _, _ := seedReconcileJobTenant(t, ctx, "rec-inactive", false)

	// Active 1: orphaned eligible, inside grace, outside window, error-witnessed, analyze_with_ai + pending attachment.
	convOrphan1, msgOrphan1 := seedReconcileJobConversationAndInbound(t, ctx, active1, "orphan-1", now.Add(-3*time.Minute))
	_, msgTooFresh := seedReconcileJobConversationAndInbound(t, ctx, active1, "too-fresh", now.Add(-30*time.Second))
	seedReconcileJobConversationAndInbound(t, ctx, active1, "too-old", now.Add(-16*time.Minute))

	convErr, msgErr := seedReconcileJobConversationAndInbound(t, ctx, active1, "logged-error", now.Add(-4*time.Minute))
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, active1.tenantID, func(txCtx context.Context) error {
		return model.Create(txCtx, &models.AITurnLog{
			TenantID:         active1.tenantID,
			ConversationID:   convErr.ID,
			TriggerMessageID: &msgErr.ID,
			Outcome:          models.AITurnLogOutcomeError,
			RetryCount:       models.AITurnLogRetryNone,
		})
	}); err != nil {
		t.Fatalf("seed error turn log: %v", err)
	}

	convPending, msgPending := seedReconcileJobConversationAndInbound(t, ctx, active1, "pending-att", now.Add(-4*time.Minute))
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, active1.tenantID, func(txCtx context.Context) error {
		return model.Create(txCtx, &models.Attachment{
			TenantID:         active1.tenantID,
			UUID:             str.UUID7(),
			ConversationID:   convPending.ID,
			MessageID:        msgPending.ID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      "",
			OriginalFilename: "img.jpg",
			MimeType:         "image/jpeg",
			SizeBytes:        512,
			Status:           models.AttachmentStatusPending,
		})
	}); err != nil {
		t.Fatalf("seed pending attachment: %v", err)
	}

	// Active 2: orphaned eligible.
	convOrphan2, msgOrphan2 := seedReconcileJobConversationAndInbound(t, ctx, active2, "orphan-2", now.Add(-4*time.Minute))

	// Inactive tenant: orphaned eligible -> ignored.
	seedReconcileJobConversationAndInbound(t, ctx, inactive, "inactive-orphan", now.Add(-4*time.Minute))

	queued := queuetest.New(client)

	client.Attempt(jobs.ReconcileMissedAITurnsJob{}).AssertSucceeded()

	queued.AssertPushedTimes[jobs.ProcessAITurnJob](2)
	queued.AssertPushed(func(pushed queuetest.Job[jobs.ProcessAITurnJob]) bool {
		return pushed.Job.TenantID == active1.tenantID &&
			pushed.Job.TenantUUID == active1.tenantUUID &&
			pushed.Job.ConversationID == convOrphan1.ID &&
			pushed.Job.ConversationUUID == convOrphan1.UUID &&
			pushed.Job.TriggerMessageID == msgOrphan1.ID &&
			pushed.Job.EnqueuedAt.Equal(now) &&
			pushed.Delay == 4*time.Second
	})
	queued.AssertPushed(func(pushed queuetest.Job[jobs.ProcessAITurnJob]) bool {
		return pushed.Job.TenantID == active2.tenantID &&
			pushed.Job.TenantUUID == active2.tenantUUID &&
			pushed.Job.ConversationID == convOrphan2.ID &&
			pushed.Job.ConversationUUID == convOrphan2.UUID &&
			pushed.Job.TriggerMessageID == msgOrphan2.ID &&
			pushed.Job.EnqueuedAt.Equal(now) &&
			pushed.Delay == 4*time.Second
	})

	// Repeated scan 1 minute later BEFORE ai_turn_logs is written: UniqueFor + UniqueID() deduplicate.
	client.Travel(1 * time.Minute)
	client.Attempt(jobs.ReconcileMissedAITurnsJob{}).AssertSucceeded()
	queued.AssertPushedTimes[jobs.ProcessAITurnJob](2)

	// Witness both turns in ai_turn_logs (sent + error) and advance past UniqueFor (still inside 15m window).
	for _, item := range []struct {
		tenantID int64
		convID   int64
		msgID    int64
		outcome  string
	}{
		{active1.tenantID, convOrphan1.ID, msgOrphan1.ID, models.AITurnLogOutcomeSent},
		{active2.tenantID, convOrphan2.ID, msgOrphan2.ID, models.AITurnLogOutcomeError},
	} {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, item.tenantID, func(txCtx context.Context) error {
			return model.Create(txCtx, &models.AITurnLog{
				TenantID:         item.tenantID,
				ConversationID:   item.convID,
				TriggerMessageID: &item.msgID,
				Outcome:          item.outcome,
				RetryCount:       models.AITurnLogRetryNone,
			})
		}); err != nil {
			t.Fatalf("seed witness log: %v", err)
		}
	}

	// Advancing +6m (past UniqueFor) keeps orphan-1 and orphan-2 excluded by ai_turn_logs,
	// while msgTooFresh has now crossed the 120s grace period and is reconciled once.
	client.Travel(6 * time.Minute)
	client.Attempt(jobs.ReconcileMissedAITurnsJob{}).AssertSucceeded()
	queued.AssertPushedTimes[jobs.ProcessAITurnJob](3)
	queued.AssertPushed(func(pushed queuetest.Job[jobs.ProcessAITurnJob]) bool {
		return pushed.Job.TenantID == active1.tenantID &&
			pushed.Job.TriggerMessageID == msgTooFresh.ID
	})
}

func TestReconcileMissedAITurnsJobDeduplicatesOnDatabaseQueueBeforeAITurnLog(t *testing.T) {
	client := tests.New(t, laraveltest.Queue("database"), laraveltest.Env(map[string]string{
		"AI_RECONCILE_WINDOW_MINUTES": "15",
		"AI_RECONCILE_GRACE_SECONDS":  "120",
	}))
	ctx := client.Context()

	now := time.Date(2026, 12, 30, 2, 30, 0, 0, time.UTC)
	client.TravelTo(now)

	fix, _, _ := seedReconcileJobTenant(t, ctx, "rec-db-unique", true)
	conv, msg := seedReconcileJobConversationAndInbound(t, ctx, fix, "db-orphan", now.Add(-3*time.Minute))

	// Run two scans back-to-back before ProcessAITurnJob runs or writes ai_turn_logs.
	client.Attempt(jobs.ReconcileMissedAITurnsJob{}).AssertSucceeded()
	client.Attempt(jobs.ReconcileMissedAITurnsJob{}).AssertSucceeded()

	client.AssertDatabaseCount("jobs", 1)

	rawPayload, err := db.SelectOne[string](ctx, `SELECT payload FROM jobs ORDER BY id DESC LIMIT 1`)
	if err != nil {
		t.Fatalf("read queued job payload: %v", err)
	}
	if !strings.Contains(rawPayload, "ProcessAITurnJob") {
		t.Fatalf("unexpected job payload: %s", rawPayload)
	}

	// Pause AI so worker deterministically settles ProcessAITurnJob with skipped_preturn
	// (no external LLM calls) and releases the unique lock while writing ai_turn_logs.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		return model.Update(txCtx, &conv, db.Values{"ai_paused": true})
	}); err != nil {
		t.Fatalf("pause ai: %v", err)
	}

	client.Travel(5 * time.Second)
	client.Command("queue:work --stop-when-empty").AssertSuccessful()
	client.AssertDatabaseCount("jobs", 0)

	var logCount int
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		var countErr error
		logCount, countErr = model.Query[models.AITurnLog]().
			WhereEq("tenant_id", fix.tenantID).
			WhereEq("trigger_message_id", msg.ID).
			Count(txCtx)
		return countErr
	}); err != nil {
		t.Fatalf("count ai_turn_logs: %v", err)
	}
	if logCount != 1 {
		t.Fatalf("ai_turn_logs count = %d, want 1", logCount)
	}
}

func TestReconcileMissedAITurnsJobDeduplicatesConcurrentScansBeforeAITurnLog(t *testing.T) {
	client := tests.New(t, laraveltest.Queue("database"), laraveltest.Env(map[string]string{
		"AI_RECONCILE_WINDOW_MINUTES": "15",
		"AI_RECONCILE_GRACE_SECONDS":  "120",
	}))
	ctx := client.Context()

	now := time.Date(2026, 12, 30, 2, 45, 0, 0, time.UTC)
	client.TravelTo(now)

	fix, _, _ := seedReconcileJobTenant(t, ctx, "rec-concurrent-unique", true)
	conv, msg := seedReconcileJobConversationAndInbound(t, ctx, fix, "concurrent-orphan", now.Add(-3*time.Minute))

	const workers = 8
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			<-start
			errs <- (jobs.ReconcileMissedAITurnsJob{}).Handle(db.Concurrent(ctx))
		}()
	}

	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Handle() error: %v", err)
		}
	}

	client.AssertDatabaseCount("jobs", 1)

	rawPayload, err := db.SelectOne[string](ctx, `SELECT payload FROM jobs ORDER BY id DESC LIMIT 1`)
	if err != nil {
		t.Fatalf("read queued job payload: %v", err)
	}
	if !strings.Contains(rawPayload, "ProcessAITurnJob") ||
		!strings.Contains(rawPayload, conv.UUID) ||
		!strings.Contains(rawPayload, fmt.Sprintf(`"trigger_message_id":%d`, msg.ID)) {
		t.Fatalf("unexpected queued job payload: %s", rawPayload)
	}
}

func TestReconcileMissedAITurnsJobPropagatesErrorsAndDispatchesStrictlyPostCommit(t *testing.T) {
	t.Run("continues after tenant reconciliation error", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		active1, _, _ := seedReconcileJobTenant(t, ctx, "rec-err-1", true)
		active2, _, _ := seedReconcileJobTenant(t, ctx, "rec-err-2", true)

		wantTenantErr := errors.New("simulated tenant reconcile failure")
		t.Cleanup(jobs.WithReconcileMissedAITurnsForTenant(func(callCtx context.Context, input services.ReconcileMissedAITurnsInput) (services.ReconcileMissedAITurnsResult, error) {
			if input.TenantID == active1.tenantID {
				return services.ReconcileMissedAITurnsResult{}, wantTenantErr
			}
			return services.ReconcileMissedAITurnsResult{
				DispatchIntents: []services.MissedAITurnDispatchIntent{
					{
						Input: services.AITurnDispatchInput{
							TenantID:         active2.tenantID,
							TenantUUID:       active2.tenantUUID,
							ConversationID:   102,
							ConversationUUID: str.UUID7(),
							TriggerMessageID: 202,
						},
					},
				},
			}, nil
		}))

		var dispatchedTenantIDs []int64
		t.Cleanup(jobs.WithDispatchMissedAITurn(func(callCtx context.Context, input services.AITurnDispatchInput, cfg services.EligibleAITurnConfig, buildJob services.AITurnJobBuilder) (queue.JobID, error) {
			if db.InTransaction(callCtx) {
				t.Fatal("DispatchAITurn must run outside any database transaction")
			}
			dispatchedTenantIDs = append(dispatchedTenantIDs, input.TenantID)
			return queue.JobID(str.UUID7()), nil
		}))

		err := (jobs.ReconcileMissedAITurnsJob{}).Handle(ctx)
		if !errors.Is(err, wantTenantErr) {
			t.Fatalf("Handle() error = %v, want %v", err, wantTenantErr)
		}
		if len(dispatchedTenantIDs) != 1 || dispatchedTenantIDs[0] != active2.tenantID {
			t.Fatalf("dispatchedTenantIDs = %v, want [%d]", dispatchedTenantIDs, active2.tenantID)
		}
	})

	t.Run("propagates post-commit DispatchAITurn failure while continuing other tenants", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		active1, _, _ := seedReconcileJobTenant(t, ctx, "rec-dispatch-err-1", true)
		active2, _, _ := seedReconcileJobTenant(t, ctx, "rec-dispatch-err-2", true)

		t.Cleanup(jobs.WithReconcileMissedAITurnsForTenant(func(callCtx context.Context, input services.ReconcileMissedAITurnsInput) (services.ReconcileMissedAITurnsResult, error) {
			return services.ReconcileMissedAITurnsResult{
				DispatchIntents: []services.MissedAITurnDispatchIntent{
					{
						Input: services.AITurnDispatchInput{
							TenantID:         input.TenantID,
							TenantUUID:       input.TenantUUID,
							ConversationID:   input.TenantID + 100,
							ConversationUUID: str.UUID7(),
							TriggerMessageID: input.TenantID + 200,
						},
					},
				},
			}, nil
		}))

		wantDispatchErr := errors.New("simulated redis push failure")
		var dispatchedTenantIDs []int64
		t.Cleanup(jobs.WithDispatchMissedAITurn(func(callCtx context.Context, input services.AITurnDispatchInput, cfg services.EligibleAITurnConfig, buildJob services.AITurnJobBuilder) (queue.JobID, error) {
			if db.InTransaction(callCtx) {
				t.Fatal("DispatchAITurn must run outside any database transaction")
			}
			dispatchedTenantIDs = append(dispatchedTenantIDs, input.TenantID)
			if input.TenantID == active1.tenantID {
				return "", wantDispatchErr
			}
			return queue.JobID(str.UUID7()), nil
		}))

		err := (jobs.ReconcileMissedAITurnsJob{}).Handle(ctx)
		if !errors.Is(err, wantDispatchErr) {
			t.Fatalf("Handle() error = %v, want %v", err, wantDispatchErr)
		}
		if len(dispatchedTenantIDs) != 2 || dispatchedTenantIDs[0] != active1.tenantID || dispatchedTenantIDs[1] != active2.tenantID {
			t.Fatalf("dispatchedTenantIDs = %v, want [%d, %d]", dispatchedTenantIDs, active1.tenantID, active2.tenantID)
		}
	})

	t.Run("rejects nil context or active transaction", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		if err := (jobs.ReconcileMissedAITurnsJob{}).Handle(nil); err == nil {
			t.Fatal("expected error for nil context")
		}

		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if err := (jobs.ReconcileMissedAITurnsJob{}).Handle(txCtx); err == nil {
				t.Fatal("expected error when Handle is called inside a transaction")
			}
			return nil
		}); err != nil {
			t.Fatalf("transaction guard check: %v", err)
		}
	})
}
