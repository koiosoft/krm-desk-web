package jobs_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/conversation"
	"app/inbox"
	"app/jobs"
	"app/models"
	"app/services"
	"app/tests"
	"app/ws"
)

type failMessageSentBroadcaster struct {
	*ws.RecordingBroadcaster
	failTenantUUID string
	failErr        error
}

func (b *failMessageSentBroadcaster) PublishMessageSent(ctx context.Context, ev conversation.MessageSent) error {
	if ev.TenantUUID == b.failTenantUUID {
		return b.failErr
	}
	return b.RecordingBroadcaster.PublishMessageSent(ctx, ev)
}

func revertStatusToProcessingOnly(t *testing.T, ctx context.Context, tenantID, msgID int64) {
	t.Helper()

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		_, err := db.Table("messages").
			WhereEq("tenant_id", tenantID).
			WhereEq("id", msgID).
			Update(txCtx, db.Values{
				"delivery_status": models.MessageDeliveryStatusProcessing,
			})
		return err
	}); err != nil {
		t.Fatalf("revert message %d status to processing: %v", msgID, err)
	}
}

func TestRecoverStuckOutboundMessagesJobEnumeratesActiveTenantsDispatchesAndBroadcastsPostCommit(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"OUTBOUND_PROCESSING_TIMEOUT_MINUTES": "5",
		"OUTBOUND_MAX_RECOVERY_ATTEMPTS":      "3",
	}))
	ctx := client.Context()

	now := time.Date(2026, 12, 29, 23, 0, 0, 0, time.UTC)
	client.TravelTo(now)
	expired := now.Add(-6 * time.Minute)
	fresh := now.Add(-2 * time.Minute)

	active1 := seedJobInactivityTenant(t, ctx, "outrec-active-1", true)
	active2 := seedJobInactivityTenant(t, ctx, "outrec-active-2", true)
	inactive := seedJobInactivityTenant(t, ctx, "outrec-inactive", false)

	// Set up conversations and outbound messages across all three tenants.
	var (
		c1Recoverable models.Message
		c1Exhausted   models.Message
		c1Fresh       models.Message
		c2Recoverable models.Message
		c3Stuck       models.Message
	)

	seedMsg := func(fix jobInactivityFixture, status string, attempts int64, body string, updatedAt time.Time) models.Message {
		conv := seedJobInactivityConversation(t, ctx, fix, &updatedAt, updatedAt)
		var msg models.Message
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			row, err := db.SelectOne[struct {
				ID int64 `db:"id"`
			}](txCtx, `
				INSERT INTO messages (
					tenant_id, uuid, conversation_id, direction, sender_type,
					sender_agent_id, body, delivery_status, channel_metadata,
					attempts, last_error, created_at, updated_at
				)
				VALUES (?, gen_random_uuid(), ?, 'outbound', 'system', NULL, ?, ?, '{}'::jsonb, ?, NULL, ?, ?)
				RETURNING id
			`, fix.tenantID, conv.ID, body, status, attempts, updatedAt.Add(-time.Minute), updatedAt)
			if err != nil {
				return err
			}
			msg, err = model.Query[models.Message]().WhereEq("id", row.ID).First(txCtx)
			return err
		}); err != nil {
			t.Fatalf("seed outbound msg: %v", err)
		}
		return msg
	}

	c1Recoverable = seedMsg(active1, models.MessageDeliveryStatusProcessing, 1, "c1-rec", expired)
	c1Exhausted = seedMsg(active1, models.MessageDeliveryStatusProcessing, 3, "c1-exh", expired)
	c1Fresh = seedMsg(active1, models.MessageDeliveryStatusProcessing, 1, "c1-fresh", fresh)
	c2Recoverable = seedMsg(active2, models.MessageDeliveryStatusProcessing, 2, "c2-rec", expired)
	c3Stuck = seedMsg(inactive, models.MessageDeliveryStatusProcessing, 1, "c3-inactive", expired)

	queued := queuetest.New(client)
	dispatched := eventtest.New(client)
	recorder := newOfflineJobRecorder(t)

	client.Attempt(jobs.RecoverStuckOutboundMessagesJob{}).AssertSucceeded()

	// Verify DB state across active and inactive tenants.
	for _, tc := range []struct {
		tenantID   int64
		msgID      int64
		wantStatus string
		wantErr    string
	}{
		{active1.tenantID, c1Recoverable.ID, models.MessageDeliveryStatusPending, ""},
		{active1.tenantID, c1Exhausted.ID, models.MessageDeliveryStatusFailed, services.OutboundProcessingTimeoutError},
		{active1.tenantID, c1Fresh.ID, models.MessageDeliveryStatusProcessing, ""},
		{active2.tenantID, c2Recoverable.ID, models.MessageDeliveryStatusPending, ""},
		{inactive.tenantID, c3Stuck.ID, models.MessageDeliveryStatusProcessing, ""},
	} {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tc.tenantID, func(txCtx context.Context) error {
			got, err := model.Query[models.Message]().WhereEq("id", tc.msgID).First(txCtx)
			if err != nil {
				return err
			}
			if got.DeliveryStatus != tc.wantStatus {
				t.Fatalf("tenant %d msg %d status = %s, want %s", tc.tenantID, tc.msgID, got.DeliveryStatus, tc.wantStatus)
			}
			if tc.wantErr == "" && got.LastError != nil {
				t.Fatalf("tenant %d msg %d last_error = %q, want nil", tc.tenantID, tc.msgID, *got.LastError)
			}
			if tc.wantErr != "" && (got.LastError == nil || *got.LastError != tc.wantErr) {
				t.Fatalf("tenant %d msg %d last_error = %v, want %q", tc.tenantID, tc.msgID, got.LastError, tc.wantErr)
			}
			return nil
		}); err != nil {
			t.Fatalf("verify tenant %d msg %d: %v", tc.tenantID, tc.msgID, err)
		}
	}

	// Recovered pending messages dispatched SendOutgoingMessageJob after commit.
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](2)
	queued.AssertPushed(func(pushed queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
		return pushed.Job.TenantID == active1.tenantID &&
			pushed.Job.TenantUUID == active1.tenantUUID &&
			pushed.Job.MessageID == c1Recoverable.ID
	})
	queued.AssertPushed(func(pushed queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
		return pushed.Job.TenantID == active2.tenantID &&
			pushed.Job.TenantUUID == active2.tenantUUID &&
			pushed.Job.MessageID == c2Recoverable.ID
	})

	// Exhausted message emitted conversation.MessageSent and .message.sent broadcast.
	dispatched.AssertDispatchedTimes[conversation.MessageSent](1)
	dispatched.AssertDispatched(func(ev conversation.MessageSent) bool {
		return ev.TenantUUID == active1.tenantUUID &&
			ev.MessageUUID == c1Exhausted.UUID &&
			ev.DeliveryStatus == models.MessageDeliveryStatusFailed
	})
	assertRecordedCount(t, recorder, ws.EventMessageSent, 1)
	sentBroadcast := decodeRecordedEvent[ws.MessageSent](t, recordedEventsNamed(recorder, ws.EventMessageSent)[0])
	if sentBroadcast.MessageUUID != c1Exhausted.UUID || sentBroadcast.DeliveryStatus != models.MessageDeliveryStatusFailed {
		t.Fatalf("unexpected broadcast payload: %+v", sentBroadcast)
	}
}

func TestRecoverStuckOutboundMessagesJobTracksTotalClaimsAcrossSendOutgoingAndRecovery(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"OUTBOUND_PROCESSING_TIMEOUT_MINUTES": "5",
		"OUTBOUND_MAX_RECOVERY_ATTEMPTS":      "2",
	}))
	ctx := client.Context()

	t0 := time.Date(2026, 12, 29, 23, 30, 0, 0, time.UTC)
	client.TravelTo(t0)

	fix, _ := seedOutgoingJobFixture(t, ctx, "total-claims", models.InboxChannelLivechat, nil)
	msg := createOutboundMessage(t, ctx, fix, models.MessageDeliveryStatusPending, models.MessageSenderTypeAgent, &fix.agent.ID, "hello")

	var driverCalls int
	reg := inbox.NewRegistry()
	if err := reg.Register(stubTestDriver{
		channel: models.InboxChannelLivechat,
		sendFn: func(callCtx context.Context, out inbox.OutboundMessage) (inbox.SendResult, error) {
			driverCalls++
			if out.Message.Attempts != int64(driverCalls) {
				t.Fatalf("in-flight Attempts = %d, want %d", out.Message.Attempts, driverCalls)
			}
			return inbox.SendResult{}, errors.New("simulated crash")
		},
	}); err != nil {
		t.Fatalf("register stub driver: %v", err)
	}
	t.Cleanup(jobs.WithChannelDriverRegistry(reg))

	// First claim: SendOutgoingMessageJob sets attempts=1, updated_at=t0.
	client.Attempt(jobs.SendOutgoingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		MessageID:  msg.ID,
	}).AssertFailed()
	// Simulate worker crash mid-Send: only revert delivery_status back to processing.
	revertStatusToProcessingOnly(t, ctx, fix.tenantID, msg.ID)

	// Advance past 5m timeout; 1 < 2 -> recovery sets pending (attempts stays 1) and dispatches SendOutgoingMessageJob.
	client.Travel(6 * time.Minute)
	queued := queuetest.New(client)
	recorder := newOfflineJobRecorder(t)

	client.Attempt(jobs.RecoverStuckOutboundMessagesJob{}).AssertSucceeded()
	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
	assertRecordedCount(t, recorder, ws.EventMessageSent, 0)

	// Second claim by SendOutgoingMessageJob increments attempts to 2 and sets updated_at to t0+6m.
	if err := (jobs.SendOutgoingMessageJob{
		TenantID:   fix.tenantID,
		TenantUUID: fix.tenantUUID,
		MessageID:  msg.ID,
	}).Handle(ctx); err == nil {
		t.Fatal("expected simulated driver failure on second attempt")
	}
	// Simulate second worker crash leaving attempts=2, updated_at=t0+6m, status=processing.
	revertStatusToProcessingOnly(t, ctx, fix.tenantID, msg.ID)

	// Advance another 6m; now attempts=2 >= 2 -> exhausted, marked failed, .message.sent published.
	client.Travel(6 * time.Minute)
	recoveryRecorder := newOfflineJobRecorder(t)
	client.Attempt(jobs.RecoverStuckOutboundMessagesJob{}).AssertSucceeded()

	queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1) // no new dispatch
	assertRecordedCount(t, recoveryRecorder, ws.EventMessageSent, 1)

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		got, err := model.Query[models.Message]().WhereEq("id", msg.ID).First(txCtx)
		if err != nil {
			return err
		}
		if got.DeliveryStatus != models.MessageDeliveryStatusFailed || got.Attempts != 2 {
			t.Fatalf("final msg = (status=%s, attempts=%d), want (failed, 2)", got.DeliveryStatus, got.Attempts)
		}
		if got.LastError == nil || *got.LastError != services.OutboundProcessingTimeoutError {
			t.Fatalf("final last_error = %v, want %q", got.LastError, services.OutboundProcessingTimeoutError)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify final msg: %v", err)
	}
}

func TestRecoverStuckOutboundMessagesJobContinuesAfterTenantAndPostCommitErrors(t *testing.T) {
	t.Run("continues after tenant recovery error", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		now := time.Date(2026, 12, 29, 23, 45, 0, 0, time.UTC)
		client.TravelTo(now)
		expired := now.Add(-10 * time.Minute)

		t1 := seedJobInactivityTenant(t, ctx, "outrec-err-1", true)
		t2 := seedJobInactivityTenant(t, ctx, "outrec-err-2", true)

		conv2 := seedJobInactivityConversation(t, ctx, t2, &expired, expired)
		var msg2ID int64
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, t2.tenantID, func(txCtx context.Context) error {
			id, err := db.SelectOne[int64](txCtx, `
				INSERT INTO messages (
					tenant_id, uuid, conversation_id, direction, sender_type,
					sender_agent_id, body, delivery_status, channel_metadata,
					attempts, last_error, created_at, updated_at
				)
				VALUES (?, gen_random_uuid(), ?, 'outbound', 'system', NULL, 't2-stuck', 'processing', '{}'::jsonb, 1, NULL, ?, ?)
				RETURNING id
			`, t2.tenantID, conv2.ID, expired, expired)
			msg2ID = id
			return err
		}); err != nil {
			t.Fatalf("seed t2 msg: %v", err)
		}

		queued := queuetest.New(client)
		boom := errors.New("tenant 1 recovery failure")
		restore := jobs.WithRecoverStuckOutboundForTenant(func(callCtx context.Context, input services.RecoverOutboundInput) (services.RecoverOutboundResult, error) {
			if input.TenantID == t1.tenantID {
				return services.RecoverOutboundResult{}, boom
			}
			return services.RecoverStuckOutboundMessagesForTenant(callCtx, input)
		})
		defer restore()

		err := (jobs.RecoverStuckOutboundMessagesJob{}).Handle(ctx)
		if !errors.Is(err, boom) {
			t.Fatalf("Handle err = %v, want %v", err, boom)
		}

		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		queued.AssertPushed(func(pushed queuetest.Job[jobs.SendOutgoingMessageJob]) bool {
			return pushed.Job.TenantID == t2.tenantID && pushed.Job.MessageID == msg2ID
		})
	})

	t.Run("continues after dispatch and broadcast errors", func(t *testing.T) {
		client := tests.New(t)
		ctx := client.Context()

		now := time.Date(2026, 12, 29, 23, 50, 0, 0, time.UTC)
		client.TravelTo(now)
		expired := now.Add(-10 * time.Minute)

		t1 := seedJobInactivityTenant(t, ctx, "outrec-post-1", true)
		t2 := seedJobInactivityTenant(t, ctx, "outrec-post-2", true)

		seedStuck := func(fix jobInactivityFixture, attempts int64, body string) int64 {
			conv := seedJobInactivityConversation(t, ctx, fix, &expired, expired)
			var id int64
			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				var err error
				id, err = db.SelectOne[int64](txCtx, `
					INSERT INTO messages (
						tenant_id, uuid, conversation_id, direction, sender_type,
						sender_agent_id, body, delivery_status, channel_metadata,
						attempts, last_error, created_at, updated_at
					)
					VALUES (?, gen_random_uuid(), ?, 'outbound', 'system', NULL, ?, 'processing', '{}'::jsonb, ?, NULL, ?, ?)
					RETURNING id
				`, fix.tenantID, conv.ID, body, attempts, expired, expired)
				return err
			}); err != nil {
				t.Fatalf("seed stuck msg: %v", err)
			}
			return id
		}

		t1Rec := seedStuck(t1, 1, "t1-rec")
		_ = seedStuck(t1, 3, "t1-exh")
		t2Rec := seedStuck(t2, 1, "t2-rec")
		_ = seedStuck(t2, 3, "t2-exh")

		dispatchErr := errors.New("dispatch failed for t1")
		var dispatchedIDs []int64
		restoreDispatch := jobs.WithDispatchOutboundMessage(func(_ context.Context, job jobs.SendOutgoingMessageJob) error {
			if job.MessageID == t1Rec {
				return dispatchErr
			}
			dispatchedIDs = append(dispatchedIDs, job.MessageID)
			return nil
		})
		defer restoreDispatch()

		pubErr := errors.New("broadcast failed for t1")
		baseRecorder := ws.NewRecordingBroadcaster()
		restoreBroadcaster := jobs.WithBroadcaster(&failMessageSentBroadcaster{
			RecordingBroadcaster: baseRecorder,
			failTenantUUID:       t1.tenantUUID,
			failErr:              pubErr,
		})
		defer restoreBroadcaster()

		err := (jobs.RecoverStuckOutboundMessagesJob{}).Handle(ctx)
		if !errors.Is(err, dispatchErr) {
			t.Fatalf("Handle err = %v, want dispatchErr", err)
		}
		if !errors.Is(err, pubErr) {
			t.Fatalf("Handle err = %v, want pubErr", err)
		}

		if len(dispatchedIDs) != 1 || dispatchedIDs[0] != t2Rec {
			t.Fatalf("dispatchedIDs = %v, want [%d]", dispatchedIDs, t2Rec)
		}
		assertRecordedCount(t, baseRecorder, ws.EventMessageSent, 1)
		ev := decodeRecordedEvent[ws.MessageSent](t, recordedEventsNamed(baseRecorder, ws.EventMessageSent)[0])
		if ev.TenantUUID != t2.tenantUUID {
			t.Fatalf("broadcast TenantUUID = %s, want %s", ev.TenantUUID, t2.tenantUUID)
		}
	})
}

func TestRecoverStuckOutboundMessagesJobGuards(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	if err := (jobs.RecoverStuckOutboundMessagesJob{}).Handle(nil); err == nil {
		t.Fatal("expected error for nil context, got nil")
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if err := (jobs.RecoverStuckOutboundMessagesJob{}).Handle(txCtx); err == nil {
			t.Fatal("expected error inside active transaction, got nil")
		}
		return nil
	}); err != nil {
		t.Fatalf("transaction guard test err = %v", err)
	}
}
