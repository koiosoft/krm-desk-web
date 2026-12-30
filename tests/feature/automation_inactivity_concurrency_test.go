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

func TestCloseAbandonedConversationsForTenantConcurrentSkipLockedNoDuplicates(t *testing.T) {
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

	now := time.Date(2026, 12, 29, 21, 0, 0, 0, time.UTC)
	client.TravelTo(now)
	staleTS := now.Add(-30 * time.Hour)

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantRow, err := db.SelectOne[struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
	}](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Concurrent Abandon Tenant', 'concurrent-abandon', '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id, uuid
	`)
	if err != nil {
		t.Fatalf("insert tenant: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	const totalStaleConversations = 12
	convIDs := make([]int64, 0, totalStaleConversations)

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantRow.ID, func(txCtx context.Context) error {
		inb := models.Inbox{
			TenantID: tenantRow.ID,
			UUID:     str.UUID7(),
			Name:     "Concurrent Inbox",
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
			Name:     "Concurrent Contact",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		for range totalStaleConversations {
			id, err := db.SelectOne[int64](txCtx, `
				INSERT INTO conversations (
					tenant_id, uuid, inbox_id, contact_id,
					status, interaction_type, last_message_at, unread_count,
					created_at, updated_at
				)
				VALUES (?, gen_random_uuid(), ?, ?, 'open', 'direct_message', ?, 1, ?, ?)
				RETURNING id
			`, tenantRow.ID, inb.ID, contact.ID, staleTS, staleTS, staleTS)
			if err != nil {
				return err
			}
			convIDs = append(convIDs, id)
		}
		return nil
	}); err != nil {
		t.Fatalf("seed concurrent conversations: %v", err)
	}

	const workerCount = 4
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	claimedUUIDs := make(map[string]int)
	var workerErrs []error

	for range workerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start

			res, runErr := services.CloseAbandonedConversationsForTenant(ctx, services.CloseAbandonedInput{
				TenantID:       tenantRow.ID,
				TenantUUID:     tenantRow.UUID,
				AbandonedAfter: 24 * time.Hour,
				BatchSize:      2,
			})
			mu.Lock()
			defer mu.Unlock()
			if runErr != nil {
				workerErrs = append(workerErrs, runErr)
			}
			for _, item := range res.Closed {
				claimedUUIDs[item.ConversationUUID]++
			}
		}()
	}

	close(start)
	wg.Wait()

	if len(workerErrs) > 0 {
		t.Fatalf("concurrent workers returned errors: %v", workerErrs)
	}
	if len(claimedUUIDs) != totalStaleConversations {
		t.Fatalf("claimed unique conversations = %d, want %d", len(claimedUUIDs), totalStaleConversations)
	}
	for uuid, count := range claimedUUIDs {
		if count != 1 {
			t.Fatalf("conversation %s claimed %d times, want 1", uuid, count)
		}
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantRow.ID, func(txCtx context.Context) error {
		for _, id := range convIDs {
			conv, err := model.Query[models.Conversation]().WhereEq("id", id).First(txCtx)
			if err != nil {
				return err
			}
			if conv.Status != models.ConversationStatusAbandoned {
				t.Fatalf("conversation %d status = %s, want abandoned", id, conv.Status)
			}
			notes, err := model.Query[models.Message]().
				WhereEq("conversation_id", id).
				WhereEq("direction", models.MessageDirectionInternalNote).
				Get(txCtx)
			if err != nil {
				return err
			}
			if len(notes) != 1 || notes[0].SenderType != models.MessageSenderTypeSystem {
				t.Fatalf("conversation %d system notes = %d, want 1", id, len(notes))
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("verify persisted concurrency results: %v", err)
	}
}
