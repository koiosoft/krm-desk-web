package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/services"
	"app/tests"
)

func insertInboxTestTenant(t *testing.T, ctx context.Context, slug string) int64 {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, "Tenant "+slug, slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	return tenantID
}

func TestInboxesSchemaConstraintsAndModelPersistence(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	rlsFlags, err := db.SelectOne[struct {
		RelRowSecurity      bool `db:"relrowsecurity"`
		RelForceRowSecurity bool `db:"relforcerowsecurity"`
	}](ctx, `
		SELECT relrowsecurity, relforcerowsecurity
		FROM pg_class
		WHERE oid = 'public.inboxes'::regclass
	`)
	if err != nil {
		t.Fatalf("query pg_class for inboxes: %v", err)
	}
	if !rlsFlags.RelRowSecurity || !rlsFlags.RelForceRowSecurity {
		t.Fatalf("expected RLS enabled and forced on inboxes, got %+v", rlsFlags)
	}

	categoryIdx, err := db.SelectOne[string](ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'inboxes' AND indexname = 'inboxes_tenant_id_category_index'
	`)
	if err != nil {
		t.Fatalf("query category partial index: %v", err)
	}
	if !strings.Contains(categoryIdx, "(tenant_id, category)") || !strings.Contains(categoryIdx, "WHERE (deleted_at IS NULL)") {
		t.Fatalf("unexpected category index definition: %s", categoryIdx)
	}

	channelIdx, err := db.SelectOne[string](ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'inboxes' AND indexname = 'inboxes_tenant_id_channel_index'
	`)
	if err != nil {
		t.Fatalf("query channel partial index: %v", err)
	}
	if !strings.Contains(channelIdx, "(tenant_id, channel)") || !strings.Contains(channelIdx, "WHERE (deleted_at IS NULL)") {
		t.Fatalf("unexpected channel index definition: %s", channelIdx)
	}

	tenantID := insertInboxTestTenant(t, ctx, "inbox-schema")

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
			return err
		}

		channels := []string{
			models.InboxChannelEmail,
			models.InboxChannelLivechat,
			models.InboxChannelWhatsApp,
			models.InboxChannelMeta,
			models.InboxChannelMercadoLibre,
		}
		for i, ch := range channels {
			inbox := models.Inbox{
				TenantID:        tenantID,
				UUID:            fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1),
				Name:            "Inbox " + ch,
				Channel:         ch,
				EncryptedConfig: "enc-" + ch,
				WebhookSecret:   "sec-" + ch,
			}
			if err := model.Create(txCtx, &inbox); err != nil {
				return fmt.Errorf("create inbox (%s): %w", ch, err)
			}
			if inbox.Category != models.InboxCategoryGeneral {
				return fmt.Errorf("expected default category %q, got %q", models.InboxCategoryGeneral, inbox.Category)
			}
			if inbox.MediaIngestion != models.InboxMediaIngestionStore {
				return fmt.Errorf("expected default media_ingestion %q, got %q", models.InboxMediaIngestionStore, inbox.MediaIngestion)
			}
			if !inbox.IsActive {
				return fmt.Errorf("expected default is_active true for %s", ch)
			}
			if inbox.DeletedAt != nil || inbox.FromAddress != nil || inbox.FromNameTemplate != nil || inbox.ReplyToAddress != nil || inbox.DefaultAIAgentID != nil {
				return fmt.Errorf("expected nullable fields nil for %s, got %+v", ch, inbox)
			}
		}

		// Verify explicit media_ingestion modes and nullable default_ai_agent_id round-trip.
		aiAgent := models.Agent{
			TenantID:    tenantID,
			UUID:        "00000000-0000-4000-8000-000000000701",
			Kind:        models.AgentKindAI,
			DisplayName: "Inbox Default AI",
		}
		if err := model.Create(txCtx, &aiAgent); err != nil {
			return fmt.Errorf("create default AI agent: %w", err)
		}

		for idx, mode := range []string{
			models.InboxMediaIngestionStore,
			models.InboxMediaIngestionIgnore,
			models.InboxMediaIngestionReject,
		} {
			inb := models.Inbox{
				TenantID:         tenantID,
				UUID:             fmt.Sprintf("00000000-0000-4000-8000-0000000008%02d", idx+1),
				Name:             "AI Mode " + mode,
				Channel:          models.InboxChannelWhatsApp,
				EncryptedConfig:  "enc-ai-" + mode,
				WebhookSecret:    "sec-ai-" + mode,
				MediaIngestion:   mode,
				DefaultAIAgentID: &aiAgent.ID,
			}
			if err := model.Create(txCtx, &inb); err != nil {
				return fmt.Errorf("create inbox with media_ingestion %q: %w", mode, err)
			}

			loaded, err := model.Query[models.Inbox]().
				With("default_ai_agent").
				WhereEq("id", inb.ID).
				First(txCtx)
			if err != nil {
				return fmt.Errorf("load inbox with default_ai_agent (%s): %w", mode, err)
			}
			if loaded.MediaIngestion != mode {
				return fmt.Errorf("loaded MediaIngestion = %q, want %q", loaded.MediaIngestion, mode)
			}
			if loaded.DefaultAIAgentID == nil || *loaded.DefaultAIAgentID != aiAgent.ID {
				return fmt.Errorf("loaded DefaultAIAgentID = %v, want %d", loaded.DefaultAIAgentID, aiAgent.ID)
			}
			if loaded.DefaultAIAgent == nil || loaded.DefaultAIAgent.ID != aiAgent.ID {
				return fmt.Errorf("loaded DefaultAIAgent = %+v, want agent %d", loaded.DefaultAIAgent, aiAgent.ID)
			}

			queriedAgent, err := loaded.DefaultAIAgentQuery().First(txCtx)
			if err != nil {
				return fmt.Errorf("DefaultAIAgentQuery (%s): %w", mode, err)
			}
			if queriedAgent.ID != aiAgent.ID {
				return fmt.Errorf("DefaultAIAgentQuery ID = %d, want %d", queriedAgent.ID, aiAgent.ID)
			}
		}

		raw, err := json.Marshal(models.Inbox{
			ID:              1,
			TenantID:        tenantID,
			UUID:            "00000000-0000-4000-8000-000000000099",
			Name:            "Redacted",
			Channel:         models.InboxChannelEmail,
			Category:        models.InboxCategoryGeneral,
			EncryptedConfig: "super-secret-config",
			WebhookSecret:   "super-secret-webhook",
			IsActive:        true,
		})
		if err != nil {
			return err
		}
		if strings.Contains(string(raw), "super-secret") {
			return fmt.Errorf("expected sensitive fields omitted from JSON, got %s", raw)
		}

		// Invalid channel must be rejected by inboxes_channel_check.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			invalid := models.Inbox{
				TenantID:        tenantID,
				UUID:            "00000000-0000-4000-8000-000000000999",
				Name:            "Invalid",
				Channel:         "sms",
				EncryptedConfig: "enc",
				WebhookSecret:   "sec",
			}
			return model.Create(subCtx, &invalid)
		}); err == nil {
			return fmt.Errorf("expected channel check constraint failure for 'sms'")
		}

		return nil
	}); err != nil {
		t.Fatalf("inboxes persistence check failed: %v", err)
	}

	// Deleting the tenant cascades to inboxes.
	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	if _, err := db.Exec(ctx, "DELETE FROM tenants WHERE id = ?", tenantID); err != nil {
		t.Fatalf("delete tenant: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	if _, err := db.Exec(ctx, "ALTER TABLE inboxes NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax inboxes force rls: %v", err)
	}
	remaining, err := db.SelectOne[int64](ctx, "SELECT COUNT(*) FROM inboxes WHERE tenant_id = ?", tenantID)
	if err != nil {
		t.Fatalf("count remaining inboxes: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE inboxes FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore inboxes force rls: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("expected 0 inboxes after tenant cascade delete, got %d", remaining)
	}
}

func TestInboxesRLSIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	tenant1ID := insertInboxTestTenant(t, ctx, "inbox-rls-1")
	tenant2ID := insertInboxTestTenant(t, ctx, "inbox-rls-2")

	user1ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('Inbox RLS User 1', 'inbox-rls-1@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user 1: %v", err)
	}
	user2ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('Inbox RLS User 2', 'inbox-rls-2@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user 2: %v", err)
	}

	var inbox1ID, inbox2ID int64
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenant1ID)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'admin', 'online', NOW(), NOW())
		`, tenant1ID, user1ID); err != nil {
			return err
		}
		inbox1ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'T1 Inbox', 'email', 'enc1', 'sec1', NOW(), NOW())
			RETURNING id
		`, tenant1ID)
		if err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenant2ID)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'admin', 'online', NOW(), NOW())
		`, tenant2ID, user2ID); err != nil {
			return err
		}
		inbox2ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'T2 Inbox', 'whatsapp', 'enc2', 'sec2', NOW(), NOW())
			RETURNING id
		`, tenant2ID)
		return err
	}); err != nil {
		t.Fatalf("seed inbox RLS fixtures: %v", err)
	}

	for _, stmt := range []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON tenants, tenant_users, inboxes TO krm_app",
		"SELECT set_config('app.current_tenant_id', '', true)",
		"SELECT set_config('app.current_user_id', '', true)",
		"SET LOCAL ROLE krm_app",
	} {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute (%s): %v", stmt, err)
		}
	}

	// Without tenant context, SELECT returns zero rows and INSERT fails RLS.
	unscoped, err := model.Query[models.Inbox]().Get(ctx)
	if err != nil {
		t.Fatalf("unscoped select: %v", err)
	}
	if len(unscoped) != 0 {
		t.Fatalf("expected 0 inboxes without tenant setting, got %+v", unscoped)
	}
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		_, err := db.Exec(txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'Unscoped', 'email', 'enc', 'sec', NOW(), NOW())
		`, tenant1ID)
		return err
	}); err == nil {
		t.Fatalf("expected unscoped insert into inboxes to fail RLS")
	}

	var tc services.TenantContext
	if err := tc.WithTenantTx(ctx, tenant1ID, user1ID, func(txCtx context.Context) error {
		inboxes, err := model.Query[models.Inbox]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(inboxes) != 1 || inboxes[0].ID != inbox1ID {
			return fmt.Errorf("tenant 1 expected only inbox %d, got %+v", inbox1ID, inboxes)
		}

		// Cross-tenant INSERT must fail RLS WITH CHECK.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, `
				INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
				VALUES (?, gen_random_uuid(), 'Forged', 'email', 'enc', 'sec', NOW(), NOW())
			`, tenant2ID)
			return err
		}); err == nil {
			return fmt.Errorf("expected cross-tenant insert to fail RLS")
		}

		// Cross-tenant UPDATE and DELETE affect 0 rows under RLS USING.
		updated, err := db.Exec(txCtx, "UPDATE inboxes SET name = 'Tampered' WHERE id = ?", inbox2ID)
		if err != nil {
			return err
		}
		if rows, _ := updated.RowsAffected(); rows != 0 {
			return fmt.Errorf("expected 0 rows updated for cross-tenant inbox, got %d", rows)
		}

		deleted, err := db.Exec(txCtx, "DELETE FROM inboxes WHERE id = ?", inbox2ID)
		if err != nil {
			return err
		}
		if rows, _ := deleted.RowsAffected(); rows != 0 {
			return fmt.Errorf("expected 0 rows deleted for cross-tenant inbox, got %d", rows)
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 1 RLS check failed: %v", err)
	}

	if err := tc.WithTenantTx(ctx, tenant2ID, user2ID, func(txCtx context.Context) error {
		inboxes, err := model.Query[models.Inbox]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(inboxes) != 1 || inboxes[0].ID != inbox2ID || inboxes[0].Name != "T2 Inbox" {
			return fmt.Errorf("tenant 2 expected unmodified inbox %d, got %+v", inbox2ID, inboxes)
		}
		return nil
	}); err != nil {
		t.Fatalf("tenant 2 RLS check failed: %v", err)
	}
}
