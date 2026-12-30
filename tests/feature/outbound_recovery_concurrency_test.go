package feature_test

import (
	"context"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/bootstrap"
	"app/models"
	"app/services"
)

func TestRecoverStuckOutboundMessagesForTenantConcurrentSkipLockedNoDuplicates(t *testing.T) {
	adminURL := resolvePoolTestAdminURL(t)
	isolatedURL := createIsolatedPoolTestDatabase(t, adminURL)

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         isolatedURL,
		"DB_MAX_CONNECTIONS":   "6",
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

	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	client.TravelTo(now)
	expiredTS := now.Add(-10 * time.Minute)

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantRow, err := db.SelectOne[struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
	}](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Concurrent Outbound Recovery Tenant', 'concurrent-outbound-recovery', '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id, uuid
	`)
	if err != nil {
		t.Fatalf("insert tenant: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	const totalMessages = 12
	recoverableIDs := make([]int64, 0, 8)
	exhaustedIDs := make([]int64, 0, 4)

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantRow.ID, func(txCtx context.Context) error {
		inb := models.Inbox{
			TenantID: tenantRow.ID,
			UUID:     str.UUID7(),
			Name:     "Concurrent Recovery Inbox",
			Channel:  models.InboxChannelWhatsApp,
			Category: models.InboxCategoryGeneral,
			IsActive: true,
		}
		if err := model.Create(txCtx, &inb); err != nil {
			return err
		}

		contact := models.Contact{
			TenantID: tenantRow.ID,
			UUID:     str.UUID7(),
			Name:     "Concurrent Recovery Contact",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		conv := models.Conversation{
			TenantID:        tenantRow.ID,
			UUID:            str.UUID7(),
			InboxID:         inb.ID,
			ContactID:       contact.ID,
			Status:          models.ConversationStatusOpen,
			InteractionType: models.ConversationInteractionTypeDirectMessage,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}

		for i := range totalMessages {
			attempts := int64(1)
			if i%3 == 0 {
				attempts = 3
			}
			id, err := db.SelectOne[int64](txCtx, `
				INSERT INTO messages (
					tenant_id, uuid, conversation_id, direction, sender_type,
					sender_agent_id, body, delivery_status, channel_metadata,
					attempts, last_error, created_at, updated_at
				)
				VALUES (?, gen_random_uuid(), ?, 'outbound', 'system', NULL, 'stuck', 'processing', '{}'::jsonb, ?, NULL, ?, ?)
				RETURNING id
			`, tenantRow.ID, conv.ID, attempts, expiredTS, expiredTS)
			if err != nil {
				return err
			}
			if attempts < 3 {
				recoverableIDs = append(recoverableIDs, id)
			} else {
				exhaustedIDs = append(exhaustedIDs, id)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed concurrent stuck outbound messages: %v", err)
	}

	const workerCount = 4
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	dispatchedCounts := make(map[int64]int)
	exhaustedCounts := make(map[int64]int)
	var workerErrs []error

	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start

			res, runErr := services.RecoverStuckOutboundMessagesForTenant(ctx, services.RecoverOutboundInput{
				TenantID:            tenantRow.ID,
				TenantUUID:          tenantRow.UUID,
				ProcessingTimeout:   5 * time.Minute,
				MaxRecoveryAttempts: 3,
				BatchSize:           2,
			})
			mu.Lock()
			defer mu.Unlock()
			if runErr != nil {
				workerErrs = append(workerErrs, runErr)
			}
			for _, intent := range res.DispatchIntents {
				dispatchedCounts[intent.MessageID]++
			}
			for _, item := range res.Exhausted {
				exhaustedCounts[item.MessageID]++
			}
		}()
	}

	close(start)
	wg.Wait()

	if len(workerErrs) > 0 {
		t.Fatalf("concurrent workers returned errors: %v", workerErrs)
	}
	if len(dispatchedCounts) != len(recoverableIDs) {
		t.Fatalf("dispatched unique = %d, want %d", len(dispatchedCounts), len(recoverableIDs))
	}
	for _, id := range recoverableIDs {
		if dispatchedCounts[id] != 1 {
			t.Fatalf("recoverable msg %d claimed %d times, want 1", id, dispatchedCounts[id])
		}
	}
	if len(exhaustedCounts) != len(exhaustedIDs) {
		t.Fatalf("exhausted unique = %d, want %d", len(exhaustedCounts), len(exhaustedIDs))
	}
	for _, id := range exhaustedIDs {
		if exhaustedCounts[id] != 1 {
			t.Fatalf("exhausted msg %d claimed %d times, want 1", id, exhaustedCounts[id])
		}
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantRow.ID, func(txCtx context.Context) error {
		for _, id := range recoverableIDs {
			got, err := model.Query[models.Message]().WhereEq("id", id).First(txCtx)
			if err != nil {
				return err
			}
			if got.DeliveryStatus != models.MessageDeliveryStatusPending {
				t.Fatalf("recoverable msg %d status = %s, want pending", id, got.DeliveryStatus)
			}
		}
		for _, id := range exhaustedIDs {
			got, err := model.Query[models.Message]().WhereEq("id", id).First(txCtx)
			if err != nil {
				return err
			}
			if got.DeliveryStatus != models.MessageDeliveryStatusFailed {
				t.Fatalf("exhausted msg %d status = %s, want failed", id, got.DeliveryStatus)
			}
			if got.LastError == nil || *got.LastError != services.OutboundProcessingTimeoutError {
				t.Fatalf("exhausted msg %d last_error = %v, want %q", id, got.LastError, services.OutboundProcessingTimeoutError)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("verify persisted concurrency results: %v", err)
	}
}
