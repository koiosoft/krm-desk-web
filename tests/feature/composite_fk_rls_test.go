package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/database/migrations"
)

const compositeFKMigrationName = "2024_01_01_000160_enforce_composite_tenant_foreign_keys"

var allTenantScopedTables = []string{
	"tenants",
	"tenant_users",
	"contacts",
	"visitors",
	"contact_notes",
	"agents",
	"inboxes",
	"conversations",
	"messages",
	"attachments",
	"ai_providers",
	"ai_models",
	"ai_profiles",
	"agent_ai_configs",
	"ai_turn_logs",
}

type expectedCompositeFKSpec struct {
	table        string
	name         string
	refTable     string
	delType      string // 'c' cascade, 'n' set null, 'a' no action
	matchType    string // 's' MATCH SIMPLE
	defSubstring string
}

var expected13CompositeFKs = []expectedCompositeFKSpec{
	{
		table:        "ai_turn_logs",
		name:         "ai_turn_logs_tenant_conversation_foreign",
		refTable:     "conversations",
		delType:      "c",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, conversation_id) REFERENCES conversations(tenant_id, id) ON DELETE CASCADE",
	},
	{
		table:        "ai_turn_logs",
		name:         "ai_turn_logs_tenant_trigger_message_foreign",
		refTable:     "messages",
		delType:      "n",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, trigger_message_id) REFERENCES messages(tenant_id, id) ON DELETE SET NULL (trigger_message_id)",
	},
	{
		table:        "ai_turn_logs",
		name:         "ai_turn_logs_tenant_response_message_foreign",
		refTable:     "messages",
		delType:      "n",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, response_message_id) REFERENCES messages(tenant_id, id) ON DELETE SET NULL (response_message_id)",
	},
	{
		table:        "inboxes",
		name:         "inboxes_tenant_default_ai_agent_foreign",
		refTable:     "agents",
		delType:      "n",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, default_ai_agent_id) REFERENCES agents(tenant_id, id) ON DELETE SET NULL (default_ai_agent_id)",
	},
	{
		table:        "attachments",
		name:         "attachments_tenant_conversation_foreign",
		refTable:     "conversations",
		delType:      "c",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, conversation_id) REFERENCES conversations(tenant_id, id) ON DELETE CASCADE",
	},
	{
		table:        "attachments",
		name:         "attachments_tenant_message_foreign",
		refTable:     "messages",
		delType:      "c",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, message_id) REFERENCES messages(tenant_id, id) ON DELETE CASCADE",
	},
	{
		table:        "conversations",
		name:         "conversations_tenant_assigned_agent_foreign",
		refTable:     "agents",
		delType:      "n",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, assigned_agent_id) REFERENCES agents(tenant_id, id) ON DELETE SET NULL (assigned_agent_id)",
	},
	{
		table:        "conversations",
		name:         "conversations_tenant_contact_foreign",
		refTable:     "contacts",
		delType:      "a",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, contact_id) REFERENCES contacts(tenant_id, id)",
	},
	{
		table:        "conversations",
		name:         "conversations_tenant_inbox_foreign",
		refTable:     "inboxes",
		delType:      "a",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, inbox_id) REFERENCES inboxes(tenant_id, id)",
	},
	{
		table:        "messages",
		name:         "messages_tenant_conversation_foreign",
		refTable:     "conversations",
		delType:      "c",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, conversation_id) REFERENCES conversations(tenant_id, id) ON DELETE CASCADE",
	},
	{
		table:        "messages",
		name:         "messages_tenant_sender_agent_foreign",
		refTable:     "agents",
		delType:      "a",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, sender_agent_id) REFERENCES agents(tenant_id, id)",
	},
	{
		table:        "contact_notes",
		name:         "contact_notes_tenant_contact_foreign",
		refTable:     "contacts",
		delType:      "c",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, contact_id) REFERENCES contacts(tenant_id, id) ON DELETE CASCADE",
	},
	{
		table:        "visitors",
		name:         "visitors_tenant_contact_foreign",
		refTable:     "contacts",
		delType:      "n",
		matchType:    "s",
		defSubstring: "FOREIGN KEY (tenant_id, contact_id) REFERENCES contacts(tenant_id, id) ON DELETE SET NULL (contact_id)",
	},
}

func resolveCompositeFKTestAdminURL(t *testing.T) string {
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

	t.Fatal("composite FK integration test requires DATABASE_URL or DB_TEST_URL")
	return ""
}

func createDisposableCompositeFKDB(t *testing.T, adminURL, label string) string {
	t.Helper()

	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("parse admin database URL: %v", err)
	}

	baseName := strings.TrimPrefix(u.Path, "/")
	if baseName == "" {
		baseName = "krm_desk"
	}
	dbName := fmt.Sprintf("%s_%s_%d", baseName, label, time.Now().UnixNano())
	u.Path = "/" + dbName
	disposableURL := u.String()

	if err := db.CreateDatabase(t.Context(), db.Config{URL: disposableURL}, postgres.Driver); err != nil {
		t.Fatalf("create disposable database %q: %v", dbName, err)
	}

	serverURL := *u
	serverURL.Path = "/postgres"

	t.Cleanup(func() {
		adminConn, err := db.Open(db.Config{URL: serverURL.String(), MaxConnections: 1}, postgres.Driver)
		if err != nil {
			t.Errorf("open admin connection for cleanup: %v", err)
			return
		}
		defer func() { _ = adminConn.Close() }()

		dropSQL := "DROP DATABASE IF EXISTS " + adminConn.Dialect().Quote(dbName) + " WITH (FORCE)"
		if _, err := adminConn.Exec(context.Background(), dropSQL); err != nil {
			t.Errorf("drop disposable database %q: %v", dbName, err)
		}
	})

	return disposableURL
}

func bootCompositeFKEphemeralApp(t *testing.T, dbURL string) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         dbURL,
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
}

// grantKrmAppRequiredDML grants only schema USAGE, sequence USAGE/SELECT, and
// table SELECT/INSERT/UPDATE/DELETE DML privileges inside the ephemeral DB.
// It never grants DDL or BYPASSRLS and does not rely on docker/postgres/init.sql.
func grantKrmAppRequiredDML(t *testing.T, ctx context.Context) {
	t.Helper()

	stmts := []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT ON users TO krm_app",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE " + strings.Join(allTenantScopedTables, ", ") + " TO krm_app",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE webhook_tenants, webhook_endpoints TO krm_app",
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("grant krm_app DML (%s): %v", stmt, err)
		}
	}
}

type compositeFKFixtureTenant struct {
	tenantID        int64
	userID          int64
	humanAgentID    int64
	aiAgentID       int64
	extraAgentID    int64
	inboxID         int64
	contactID       int64
	freeContactID   int64
	visitorID       int64
	contactNoteID   int64
	convID          int64
	triggerMsgID    int64
	responseMsgID   int64
	attachmentID    int64
	providerID      int64
	primaryModelID  int64
	decisionModelID int64
	profileID       int64
	agentConfigID   int64
	turnLogID       int64
}

func seedCompositeFKTenant(t *testing.T, ctx context.Context, suffix string) compositeFKFixtureTenant {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, "Composite FK Tenant "+suffix, "cfk-tenant-"+suffix)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", suffix, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	userID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES (?, ?, 'hashed', NOW(), NOW())
		RETURNING id
	`, "CFK User "+suffix, "cfk-"+suffix+"@example.test")
	if err != nil {
		t.Fatalf("insert user %s: %v", suffix, err)
	}

	res := compositeFKFixtureTenant{
		tenantID: tenantID,
		userID:   userID,
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, created_at, updated_at)
			VALUES (?, ?, 'admin', NOW(), NOW())
		`, tenantID, userID); err != nil {
			return err
		}
		res.humanAgentID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'human', ?, ?, TRUE, NOW(), NOW())
			RETURNING id
		`, tenantID, userID, "Human "+suffix)
		if err != nil {
			return err
		}
		res.aiAgentID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'ai', NULL, ?, TRUE, NOW(), NOW())
			RETURNING id
		`, tenantID, "AI "+suffix)
		if err != nil {
			return err
		}
		res.extraAgentID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'ai', NULL, ?, TRUE, NOW(), NOW())
			RETURNING id
		`, tenantID, "Extra AI "+suffix)
		if err != nil {
			return err
		}
		res.inboxID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, default_ai_agent_id, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'whatsapp', 'enc', 'sec', ?, NOW(), NOW())
			RETURNING id
		`, tenantID, "WA "+suffix, res.aiAgentID)
		if err != nil {
			return err
		}
		res.contactID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, NOW(), NOW())
			RETURNING id
		`, tenantID, "Contact "+suffix)
		if err != nil {
			return err
		}
		res.freeContactID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, NOW(), NOW())
			RETURNING id
		`, tenantID, "Visitor Contact "+suffix)
		if err != nil {
			return err
		}
		res.visitorID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO visitors (tenant_id, uuid, contact_id, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, NOW(), NOW())
			RETURNING id
		`, tenantID, res.freeContactID)
		if err != nil {
			return err
		}
		res.contactNoteID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO contact_notes (tenant_id, contact_id, author_user_id, body, created_at, updated_at)
			VALUES (?, ?, ?, ?, NOW(), NOW())
			RETURNING id
		`, tenantID, res.contactID, userID, "Note "+suffix)
		if err != nil {
			return err
		}
		res.convID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, assigned_agent_id, status, last_message_at, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, ?, ?, 'open', NOW(), NOW(), NOW())
			RETURNING id
		`, tenantID, res.inboxID, res.contactID, res.extraAgentID)
		if err != nil {
			return err
		}
		res.triggerMsgID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', 'Trigger', 'sent', NOW(), NOW())
			RETURNING id
		`, tenantID, res.convID)
		if err != nil {
			return err
		}
		res.responseMsgID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, sender_agent_id, body, delivery_status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'outbound', 'agent', ?, 'Response', 'sent', NOW(), NOW())
			RETURNING id
		`, tenantID, res.convID, res.humanAgentID)
		if err != nil {
			return err
		}
		res.attachmentID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_disk, storage_path, original_filename, mime_type, size_bytes, status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, ?, 'local', ?, 'photo.png', 'image/png', 42, 'ready', NOW(), NOW())
			RETURNING id
		`, tenantID, res.convID, res.triggerMsgID, fmt.Sprintf("tenants/%d/conversations/%d/photo.png", tenantID, res.convID))
		if err != nil {
			return err
		}
		res.providerID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_providers (tenant_id, uuid, name, base_url)
			VALUES (?, gen_random_uuid(), ?, 'https://ai.example.test/v1')
			RETURNING id
		`, tenantID, "Provider "+suffix)
		if err != nil {
			return err
		}
		res.primaryModelID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug)
			VALUES (?, gen_random_uuid(), ?, 'Primary', 'vendor/primary')
			RETURNING id
		`, tenantID, res.providerID)
		if err != nil {
			return err
		}
		res.decisionModelID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug)
			VALUES (?, gen_random_uuid(), ?, 'Decision', 'vendor/decision')
			RETURNING id
		`, tenantID, res.providerID)
		if err != nil {
			return err
		}
		res.profileID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id, decision_model_id, jev_enabled)
			VALUES (?, gen_random_uuid(), ?, ?, ?, TRUE)
			RETURNING id
		`, tenantID, "Profile "+suffix, res.primaryModelID, res.decisionModelID)
		if err != nil {
			return err
		}
		res.agentConfigID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO agent_ai_configs (tenant_id, uuid, agent_id, ai_profile_id)
			VALUES (?, gen_random_uuid(), ?, ?)
			RETURNING id
		`, tenantID, res.aiAgentID, res.profileID)
		if err != nil {
			return err
		}
		res.turnLogID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_turn_logs (
				tenant_id, uuid, conversation_id, trigger_message_id, response_message_id,
				agent_id, ai_profile_id, primary_model_id, decision_model_id, outcome
			)
			VALUES (?, gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, 'sent')
			RETURNING id
		`, tenantID, res.convID, res.triggerMsgID, res.responseMsgID,
			res.aiAgentID, res.profileID, res.primaryModelID, res.decisionModelID)
		return err
	}); err != nil {
		t.Fatalf("seed composite FK fixture %s: %v", suffix, err)
	}

	return res
}

func assert13CompositeFKDefinitions(t *testing.T, ctx context.Context) {
	t.Helper()

	type fkCatalogRow struct {
		TableName   string `db:"table_name"`
		ConName     string `db:"conname"`
		RefTable    string `db:"ref_table"`
		ConfDelType string `db:"confdeltype"`
		MatchType   string `db:"confmatchtype"`
		ConDef      string `db:"condef"`
	}
	rows, err := db.Select[fkCatalogRow](ctx, `
		SELECT
			c.relname AS table_name,
			con.conname,
			rc.relname AS ref_table,
			con.confdeltype::text AS confdeltype,
			con.confmatchtype::text AS confmatchtype,
			pg_get_constraintdef(con.oid) AS condef
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		JOIN pg_class rc ON rc.oid = con.confrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public'
		  AND con.contype = 'f'
	`)
	if err != nil {
		t.Fatalf("query pg_constraint FKs: %v", err)
	}

	byKey := make(map[string]fkCatalogRow, len(rows))
	for _, r := range rows {
		byKey[r.TableName+"."+r.ConName] = r
	}

	for _, want := range expected13CompositeFKs {
		got, ok := byKey[want.table+"."+want.name]
		if !ok {
			t.Fatalf("missing composite FK %s.%s", want.table, want.name)
		}
		if got.RefTable != want.refTable || got.ConfDelType != want.delType || got.MatchType != want.matchType {
			t.Fatalf("composite FK %s.%s = (ref=%s del=%s match=%s), want (ref=%s del=%s match=%s)",
				want.table, want.name, got.RefTable, got.ConfDelType, got.MatchType,
				want.refTable, want.delType, want.matchType)
		}
		if !strings.Contains(got.ConDef, want.defSubstring) {
			t.Fatalf("composite FK %s.%s def = %q, want substring %q",
				want.table, want.name, got.ConDef, want.defSubstring)
		}
	}

	legacyFKs := []string{
		"ai_turn_logs.ai_turn_logs_conversation_id_foreign",
		"ai_turn_logs.ai_turn_logs_trigger_message_id_foreign",
		"ai_turn_logs.ai_turn_logs_response_message_id_foreign",
		"inboxes.inboxes_default_ai_agent_id_foreign",
		"attachments.attachments_conversation_id_foreign",
		"attachments.attachments_message_id_foreign",
		"conversations.conversations_assigned_agent_id_foreign",
		"conversations.conversations_contact_id_foreign",
		"conversations.conversations_inbox_id_foreign",
		"messages.messages_conversation_id_foreign",
		"messages.messages_sender_agent_id_foreign",
		"contact_notes.contact_notes_contact_id_foreign",
		"visitors.visitors_contact_id_foreign",
	}
	for _, legacy := range legacyFKs {
		if _, exists := byKey[legacy]; exists {
			t.Fatalf("legacy single-column FK %s must have been dropped", legacy)
		}
	}
}

func assertAuditedIndexesMatch(t *testing.T, ctx context.Context, preIndexes map[string][]string) {
	t.Helper()

	const newMessagesIdx = "messages_tenant_id_conversation_id_created_at_id_index"
	idxDef, err := db.SelectOne[string](ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE schemaname = 'public'
		  AND tablename = 'messages'
		  AND indexname = ?
	`, newMessagesIdx)
	if err != nil {
		t.Fatalf("query new messages covering index: %v", err)
	}
	if strings.Contains(idxDef, "UNIQUE") ||
		!strings.Contains(idxDef, "(tenant_id, conversation_id, created_at DESC, id DESC)") {
		t.Fatalf("unexpected index definition for %s: %s", newMessagesIdx, idxDef)
	}

	if preIndexes == nil {
		return
	}
	expectedUniqueBacking := map[string]string{
		"inboxes":       "inboxes_tenant_id_id_unique",
		"conversations": "conversations_tenant_id_id_unique",
		"messages":      "messages_tenant_id_id_unique",
	}
	for _, tbl := range []string{"conversations", "inboxes", "attachments", "messages"} {
		after, err := db.Select[string](ctx, `
			SELECT indexname
			FROM pg_indexes
			WHERE schemaname = 'public' AND tablename = ?
			ORDER BY indexname
		`, tbl)
		if err != nil {
			t.Fatalf("list indexes for %s: %v", tbl, err)
		}
		want := slices.Clone(preIndexes[tbl])
		if uniqName, ok := expectedUniqueBacking[tbl]; ok {
			want = append(want, uniqName)
		}
		if tbl == "messages" {
			want = append(want, newMessagesIdx)
		}
		slices.Sort(want)
		if !slices.Equal(after, want) {
			t.Fatalf("indexes on %s changed unexpectedly: got=%v want=%v", tbl, after, want)
		}
	}
}

// INT001: Fresh DB + on top of 000150_create_ai_tables + direct idempotent re-execution.
func TestCompositeFKMigrationFreshTopOfAIAndIdempotence(t *testing.T) {
	adminURL := resolveCompositeFKTestAdminURL(t)

	allMigrations, err := laravel.Migrations(bootstrap.Options())
	if err != nil {
		t.Fatalf("collect registered migrations: %v", err)
	}
	var targetRun func(context.Context) error
	for _, m := range migrations.All {
		if m.Name == compositeFKMigrationName {
			targetRun = m.Run
			break
		}
	}
	if targetRun == nil {
		t.Fatalf("migration %s not registered in migrations.All", compositeFKMigrationName)
	}

	t.Run("fresh database plus direct idempotent re-execution", func(t *testing.T) {
		freshURL := createDisposableCompositeFKDB(t, adminURL, "cfk_fresh")
		client := bootCompositeFKEphemeralApp(t, freshURL)
		ctx := client.Context()

		ran, err := (db.Migrator{DB: db.From(ctx), Migrations: allMigrations}).Migrate(ctx)
		if err != nil {
			t.Fatalf("apply all migrations on fresh DB: %v", err)
		}
		if ran == 0 {
			t.Fatalf("expected fresh DB to run migrations, got 0")
		}

		// Direct re-execution of guarded implementation must be idempotent.
		if err := targetRun(ctx); err != nil {
			t.Fatalf("idempotent re-execution on fresh DB failed: %v", err)
		}

		assert13CompositeFKDefinitions(t, ctx)
		assertAuditedIndexesMatch(t, ctx, nil)
	})

	t.Run("on top of AI-table migration plus direct idempotent re-execution", func(t *testing.T) {
		aiURL := createDisposableCompositeFKDB(t, adminURL, "cfk_top_ai")
		client := bootCompositeFKEphemeralApp(t, aiURL)
		ctx := client.Context()

		var upToAIMigrations []db.Migration
		for _, m := range allMigrations {
			if m.Name <= aiTablesMigrationName {
				upToAIMigrations = append(upToAIMigrations, m)
			}
		}

		if _, err := (db.Migrator{DB: db.From(ctx), Migrations: upToAIMigrations}).Migrate(ctx); err != nil {
			t.Fatalf("apply migrations up to %s: %v", aiTablesMigrationName, err)
		}

		// Snapshot audited table indexes before 000160 so we prove only the single messages covering index is added.
		preIndexes := make(map[string][]string, 4)
		for _, tbl := range []string{"conversations", "inboxes", "attachments", "messages"} {
			names, err := db.Select[string](ctx, `
				SELECT indexname
				FROM pg_indexes
				WHERE schemaname = 'public' AND tablename = ?
				ORDER BY indexname
			`, tbl)
			if err != nil {
				t.Fatalf("snapshot pre-000160 indexes for %s: %v", tbl, err)
			}
			preIndexes[tbl] = names
		}

		// Seed valid multi-tenant rows before applying 000160.
		_ = seedCompositeFKTenant(t, ctx, "pre160-one")
		_ = seedCompositeFKTenant(t, ctx, "pre160-two")

		var upToCompositeFKMigrations []db.Migration
		for _, m := range allMigrations {
			if m.Name <= compositeFKMigrationName {
				upToCompositeFKMigrations = append(upToCompositeFKMigrations, m)
			}
		}

		var applied []string
		ran, err := (db.Migrator{
			DB:         db.From(ctx),
			Migrations: upToCompositeFKMigrations,
			Starting: func(name string) {
				applied = append(applied, name)
			},
		}).Migrate(ctx)
		if err != nil {
			t.Fatalf("apply 000160 on top of 000150: %v", err)
		}
		if ran != 1 || !slices.Equal(applied, []string{compositeFKMigrationName}) {
			t.Fatalf("applied = (ran=%d, names=%v), want (1, [%s])", ran, applied, compositeFKMigrationName)
		}

		// Direct re-execution of guarded implementation must succeed idempotently.
		if err := targetRun(ctx); err != nil {
			t.Fatalf("idempotent re-execution after 000150->000160 failed: %v", err)
		}

		assert13CompositeFKDefinitions(t, ctx)
		assertAuditedIndexesMatch(t, ctx, preIndexes)
	})
}

// INT003–INT009: Cross-tenant FK enforcement across all 13 relations under krm_app,
// minimal DML grants, nullable SET NULL deletes, tenant cascade cleanup, catalog/RLS/role checks,
// and EXPLAIN (ANALYZE, BUFFERS) hot-query plan verification.
func TestCompositeFKRlsCatalogCascadeAndHotQueryPlans(t *testing.T) {
	adminURL := resolveCompositeFKTestAdminURL(t)
	dbURL := createDisposableCompositeFKDB(t, adminURL, "cfk_rls")
	client := bootCompositeFKEphemeralApp(t, dbURL)
	ctx := client.Context()

	allMigrations, err := laravel.Migrations(bootstrap.Options())
	if err != nil {
		t.Fatalf("collect migrations: %v", err)
	}
	if _, err := (db.Migrator{DB: db.From(ctx), Migrations: allMigrations}).Migrate(ctx); err != nil {
		t.Fatalf("migrate ephemeral DB: %v", err)
	}

	// INT004: Grant only required DML privileges to krm_app inside the ephemeral DB.
	grantKrmAppRequiredDML(t, ctx)

	t1 := seedCompositeFKTenant(t, ctx, "one")
	t2 := seedCompositeFKTenant(t, ctx, "two")

	// INT003: Cross-tenant reference checks for all 13 relations, each in its own transaction
	// under SET LOCAL ROLE krm_app with tenant 1 context, requiring SQLSTATE 23503.
	t.Run("INT003_cross_tenant_fk_rejected_for_all_13_relations", func(t *testing.T) {
		cases := []struct {
			name           string
			wantConstraint string
			sql            string
			args           []any
		}{
			{
				name:           "1_ai_turn_logs_conversation_id",
				wantConstraint: "ai_turn_logs_tenant_conversation_foreign",
				sql:            `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, outcome) VALUES (?, gen_random_uuid(), ?, 'sent')`,
				args:           []any{t1.tenantID, t2.convID},
			},
			{
				name:           "2_ai_turn_logs_trigger_message_id",
				wantConstraint: "ai_turn_logs_tenant_trigger_message_foreign",
				sql:            `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, trigger_message_id, outcome) VALUES (?, gen_random_uuid(), ?, ?, 'sent')`,
				args:           []any{t1.tenantID, t1.convID, t2.triggerMsgID},
			},
			{
				name:           "3_ai_turn_logs_response_message_id",
				wantConstraint: "ai_turn_logs_tenant_response_message_foreign",
				sql:            `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, response_message_id, outcome) VALUES (?, gen_random_uuid(), ?, ?, 'sent')`,
				args:           []any{t1.tenantID, t1.convID, t2.responseMsgID},
			},
			{
				name:           "4_inboxes_default_ai_agent_id",
				wantConstraint: "inboxes_tenant_default_ai_agent_foreign",
				sql:            `INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, default_ai_agent_id, created_at, updated_at) VALUES (?, gen_random_uuid(), 'Cross Agent Inbox', 'whatsapp', 'enc', 'sec', ?, NOW(), NOW())`,
				args:           []any{t1.tenantID, t2.aiAgentID},
			},
			{
				name:           "5_attachments_conversation_id",
				wantConstraint: "attachments_tenant_conversation_foreign",
				sql:            `INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_disk, storage_path, original_filename, mime_type, size_bytes, status, created_at, updated_at) VALUES (?, gen_random_uuid(), ?, ?, 'local', 'tenants/1/x.png', 'x.png', 'image/png', 10, 'ready', NOW(), NOW())`,
				args:           []any{t1.tenantID, t2.convID, t1.triggerMsgID},
			},
			{
				name:           "6_attachments_message_id",
				wantConstraint: "attachments_tenant_message_foreign",
				sql:            `INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_disk, storage_path, original_filename, mime_type, size_bytes, status, created_at, updated_at) VALUES (?, gen_random_uuid(), ?, ?, 'local', 'tenants/1/y.png', 'y.png', 'image/png', 10, 'ready', NOW(), NOW())`,
				args:           []any{t1.tenantID, t1.convID, t2.triggerMsgID},
			},
			{
				name:           "7_conversations_assigned_agent_id",
				wantConstraint: "conversations_tenant_assigned_agent_foreign",
				sql:            `INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, assigned_agent_id, created_at, updated_at) VALUES (?, gen_random_uuid(), ?, ?, ?, NOW(), NOW())`,
				args:           []any{t1.tenantID, t1.inboxID, t1.contactID, t2.aiAgentID},
			},
			{
				name:           "8_conversations_contact_id",
				wantConstraint: "conversations_tenant_contact_foreign",
				sql:            `INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at) VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())`,
				args:           []any{t1.tenantID, t1.inboxID, t2.contactID},
			},
			{
				name:           "9_conversations_inbox_id",
				wantConstraint: "conversations_tenant_inbox_foreign",
				sql:            `INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at) VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())`,
				args:           []any{t1.tenantID, t2.inboxID, t1.contactID},
			},
			{
				name:           "10_messages_conversation_id",
				wantConstraint: "messages_tenant_conversation_foreign",
				sql:            `INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at) VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', 'Cross', 'sent', NOW(), NOW())`,
				args:           []any{t1.tenantID, t2.convID},
			},
			{
				name:           "11_messages_sender_agent_id",
				wantConstraint: "messages_tenant_sender_agent_foreign",
				sql:            `INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, sender_agent_id, body, delivery_status, created_at, updated_at) VALUES (?, gen_random_uuid(), ?, 'outbound', 'agent', ?, 'Cross', 'sent', NOW(), NOW())`,
				args:           []any{t1.tenantID, t1.convID, t2.aiAgentID},
			},
			{
				name:           "12_contact_notes_contact_id",
				wantConstraint: "contact_notes_tenant_contact_foreign",
				sql:            `INSERT INTO contact_notes (tenant_id, contact_id, author_user_id, body, created_at, updated_at) VALUES (?, ?, ?, 'Cross note', NOW(), NOW())`,
				args:           []any{t1.tenantID, t2.contactID, t1.userID},
			},
			{
				name:           "13_visitors_contact_id",
				wantConstraint: "visitors_tenant_contact_foreign",
				sql:            `INSERT INTO visitors (tenant_id, uuid, contact_id, created_at, updated_at) VALUES (?, gen_random_uuid(), ?, NOW(), NOW())`,
				args:           []any{t1.tenantID, t2.contactID},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := db.Transaction(ctx, func(txCtx context.Context) error {
					if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
						return err
					}
					if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(t1.tenantID, 10)); err != nil {
						return err
					}
					_, err := db.Exec(txCtx, tc.sql, tc.args...)
					return err
				})
				if err == nil {
					t.Fatalf("expected SQLSTATE 23503 (%s), got nil", tc.wantConstraint)
				}
				msg := err.Error()
				if strings.Contains(msg, "SQLSTATE 25P02") {
					t.Fatalf("unexpected SQLSTATE 25P02 masking FK check: %v", err)
				}
				if !strings.Contains(msg, "SQLSTATE 23503") || !strings.Contains(msg, tc.wantConstraint) {
					t.Fatalf("expected SQLSTATE 23503 on %s, got: %v", tc.wantConstraint, err)
				}
			})
		}
	})

	// INT005: Parent delete for the 5 nullable composite relations nulls only the FK column
	// and preserves each child row and its tenant_id.
	t.Run("INT005_nullable_composite_fks_set_null_only_nullable_column", func(t *testing.T) {
		f := seedCompositeFKTenant(t, ctx, "setnull")

		withKrmAppTx(t, ctx, setLocalTenantContext(f.tenantID), func(txCtx context.Context) error {
			// 1 & 2: Delete trigger_message and response_message -> ai_turn_logs.{trigger_message_id,response_message_id} become NULL.
			if _, err := db.Exec(txCtx, "DELETE FROM messages WHERE id = ?", f.triggerMsgID); err != nil {
				return fmt.Errorf("delete trigger message: %w", err)
			}
			if _, err := db.Exec(txCtx, "DELETE FROM messages WHERE id = ?", f.responseMsgID); err != nil {
				return fmt.Errorf("delete response message: %w", err)
			}
			turnRow, err := db.SelectOne[struct {
				ID                int64  `db:"id"`
				TenantID          int64  `db:"tenant_id"`
				TriggerMessageID  *int64 `db:"trigger_message_id"`
				ResponseMessageID *int64 `db:"response_message_id"`
			}](txCtx, `
				SELECT id, tenant_id, trigger_message_id, response_message_id
				FROM ai_turn_logs
				WHERE id = ?
			`, f.turnLogID)
			if err != nil {
				return fmt.Errorf("reload ai_turn_log: %w", err)
			}
			if turnRow.TenantID != f.tenantID || turnRow.TriggerMessageID != nil || turnRow.ResponseMessageID != nil {
				return fmt.Errorf("unexpected ai_turn_log after message deletes: %+v", turnRow)
			}

			// 3: Delete aiAgentID -> inboxes.default_ai_agent_id becomes NULL.
			if _, err := db.Exec(txCtx, "DELETE FROM agents WHERE id = ?", f.aiAgentID); err != nil {
				return fmt.Errorf("delete default_ai_agent: %w", err)
			}
			inboxRow, err := db.SelectOne[struct {
				ID               int64  `db:"id"`
				TenantID         int64  `db:"tenant_id"`
				DefaultAIAgentID *int64 `db:"default_ai_agent_id"`
			}](txCtx, `
				SELECT id, tenant_id, default_ai_agent_id
				FROM inboxes
				WHERE id = ?
			`, f.inboxID)
			if err != nil {
				return fmt.Errorf("reload inbox: %w", err)
			}
			if inboxRow.TenantID != f.tenantID || inboxRow.DefaultAIAgentID != nil {
				return fmt.Errorf("unexpected inbox after agent delete: %+v", inboxRow)
			}

			// 4: Delete extraAgentID -> conversations.assigned_agent_id becomes NULL.
			if _, err := db.Exec(txCtx, "DELETE FROM agents WHERE id = ?", f.extraAgentID); err != nil {
				return fmt.Errorf("delete assigned agent: %w", err)
			}
			convRow, err := db.SelectOne[struct {
				ID              int64  `db:"id"`
				TenantID        int64  `db:"tenant_id"`
				AssignedAgentID *int64 `db:"assigned_agent_id"`
			}](txCtx, `
				SELECT id, tenant_id, assigned_agent_id
				FROM conversations
				WHERE id = ?
			`, f.convID)
			if err != nil {
				return fmt.Errorf("reload conversation: %w", err)
			}
			if convRow.TenantID != f.tenantID || convRow.AssignedAgentID != nil {
				return fmt.Errorf("unexpected conversation after agent delete: %+v", convRow)
			}

			// 5: Delete freeContactID -> visitors.contact_id becomes NULL.
			if _, err := db.Exec(txCtx, "DELETE FROM contacts WHERE id = ?", f.freeContactID); err != nil {
				return fmt.Errorf("delete visitor contact: %w", err)
			}
			visitorRow, err := db.SelectOne[struct {
				ID        int64  `db:"id"`
				TenantID  int64  `db:"tenant_id"`
				ContactID *int64 `db:"contact_id"`
			}](txCtx, `
				SELECT id, tenant_id, contact_id
				FROM visitors
				WHERE id = ?
			`, f.visitorID)
			if err != nil {
				return fmt.Errorf("reload visitor: %w", err)
			}
			if visitorRow.TenantID != f.tenantID || visitorRow.ContactID != nil {
				return fmt.Errorf("unexpected visitor after contact delete: %+v", visitorRow)
			}

			return nil
		})
	})

	// INT006: Deleting a populated tenant cascades cleanly with zero NO ACTION failures.
	t.Run("INT006_populated_tenant_delete_cascades_cleanly", func(t *testing.T) {
		doomed := seedCompositeFKTenant(t, ctx, "cascade-doomed")

		if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
			t.Fatalf("relax tenants force rls: %v", err)
		}
		if _, err := db.Exec(ctx, "DELETE FROM tenants WHERE id = ?", doomed.tenantID); err != nil {
			t.Fatalf("delete populated tenant %d failed: %v", doomed.tenantID, err)
		}
		if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
			t.Fatalf("restore tenants force rls: %v", err)
		}

		// Verify complete cleanup across every tenant-scoped child table while t2 remains intact.
		for _, tbl := range allTenantScopedTables {
			if tbl == "tenants" {
				continue
			}
			if _, err := db.Exec(ctx, fmt.Sprintf("ALTER TABLE %s NO FORCE ROW LEVEL SECURITY", tbl)); err != nil {
				t.Fatalf("relax %s force rls: %v", tbl, err)
			}
			doomedCnt, err := db.SelectOne[int64](ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE tenant_id = ?", tbl), doomed.tenantID)
			if err != nil {
				t.Fatalf("count doomed rows in %s: %v", tbl, err)
			}
			t2Cnt, err := db.SelectOne[int64](ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE tenant_id = ?", tbl), t2.tenantID)
			if err != nil {
				t.Fatalf("count t2 rows in %s: %v", tbl, err)
			}
			if _, err := db.Exec(ctx, fmt.Sprintf("ALTER TABLE %s FORCE ROW LEVEL SECURITY", tbl)); err != nil {
				t.Fatalf("restore %s force rls: %v", tbl, err)
			}
			if doomedCnt != 0 {
				t.Fatalf("expected 0 remaining rows in %s for deleted tenant %d, got %d", tbl, doomed.tenantID, doomedCnt)
			}
			if t2Cnt == 0 {
				t.Fatalf("expected surviving tenant %d rows in %s, got 0", t2.tenantID, tbl)
			}
		}
	})

	// INT007 & INT008: Catalog invariants, RLS, SECURITY DEFINER, and krm_app role privileges.
	t.Run("INT007_INT008_catalog_rls_security_definer_and_role_invariants", func(t *testing.T) {
		// 1. Zero single-column FKs between tenant-scoped tables except tenant_id -> tenants
		//    (and global-user FKs tenant_users.user_id -> users, contact_notes.author_user_id -> users).
		singleColFKs, err := db.Select[struct {
			TableName string `db:"table_name"`
			ConName   string `db:"conname"`
			ColName   string `db:"col_name"`
			RefTable  string `db:"ref_table"`
		}](ctx, `
			SELECT
				c.relname AS table_name,
				con.conname,
				att.attname AS col_name,
				rc.relname AS ref_table
			FROM pg_constraint con
			JOIN pg_class c ON c.oid = con.conrelid
			JOIN pg_class rc ON rc.oid = con.confrelid
			JOIN pg_namespace n ON n.oid = c.relnamespace
			JOIN pg_attribute att ON att.attrelid = c.oid AND att.attnum = con.conkey[1]
			WHERE n.nspname = 'public'
			  AND con.contype = 'f'
			  AND array_length(con.conkey, 1) = 1
			  AND c.relname = ANY(?)
		`, allTenantScopedTables)
		if err != nil {
			t.Fatalf("query single-column FKs: %v", err)
		}
		for _, fk := range singleColFKs {
			allowedTenantRef := fk.ColName == "tenant_id" && fk.RefTable == "tenants"
			allowedUserRef := fk.RefTable == "users" &&
				((fk.TableName == "contact_notes" && fk.ColName == "author_user_id") ||
					(fk.TableName == "tenant_users" && fk.ColName == "user_id"))
			if !allowedTenantRef && !allowedUserRef {
				t.Fatalf("unexpected single-column FK on tenant-scoped table: %+v", fk)
			}
		}

		// 2. agents_tenant_user_foreign unchanged.
		agentsUserFK, err := db.SelectOne[struct {
			DelType   string `db:"confdeltype"`
			MatchType string `db:"confmatchtype"`
			ConDef    string `db:"condef"`
		}](ctx, `
			SELECT confdeltype::text AS confdeltype, confmatchtype::text AS confmatchtype, pg_get_constraintdef(oid) AS condef
			FROM pg_constraint
			WHERE conrelid = 'public.agents'::regclass
			  AND conname = 'agents_tenant_user_foreign'
		`)
		if err != nil {
			t.Fatalf("query agents_tenant_user_foreign: %v", err)
		}
		if agentsUserFK.DelType != "c" || agentsUserFK.MatchType != "s" ||
			!strings.Contains(agentsUserFK.ConDef, "FOREIGN KEY (tenant_id, user_id) REFERENCES tenant_users(tenant_id, user_id) ON DELETE CASCADE") {
			t.Fatalf("agents_tenant_user_foreign modified: %+v", agentsUserFK)
		}

		// 3. All 15 scoped tables enable and force RLS.
		for _, tbl := range allTenantScopedTables {
			rls, err := db.SelectOne[struct {
				RelRowSecurity      bool `db:"relrowsecurity"`
				RelForceRowSecurity bool `db:"relforcerowsecurity"`
			}](ctx, `
				SELECT relrowsecurity, relforcerowsecurity
				FROM pg_class
				WHERE oid = ('public.' || ?)::regclass
			`, tbl)
			if err != nil {
				t.Fatalf("query RLS flags on %s: %v", tbl, err)
			}
			if !rls.RelRowSecurity || !rls.RelForceRowSecurity {
				t.Fatalf("table %s missing ENABLE/FORCE RLS: %+v", tbl, rls)
			}
		}

		// 4. Zero SECURITY DEFINER functions in non-system schemas.
		secDefFuncs, err := db.Select[string](ctx, `
			SELECT n.nspname || '.' || p.proname
			FROM pg_proc p
			JOIN pg_namespace n ON n.oid = p.pronamespace
			WHERE p.prosecdef = TRUE
			  AND n.nspname NOT IN ('pg_catalog', 'information_schema')
			  AND n.nspname NOT LIKE 'pg_%'
		`)
		if err != nil {
			t.Fatalf("query SECURITY DEFINER functions: %v", err)
		}
		if len(secDefFuncs) != 0 {
			t.Fatalf("expected 0 SECURITY DEFINER functions in non-system schemas, got %v", secDefFuncs)
		}

		// 5. krm_app remains NOSUPERUSER, NOCREATEDB, NOCREATEROLE, NOBYPASSRLS, with no CREATE in public.
		roleFlags, err := db.SelectOne[struct {
			RolSuper      bool `db:"rolsuper"`
			RolCreateDB   bool `db:"rolcreatedb"`
			RolCreateRole bool `db:"rolcreaterole"`
			RolBypassRLS  bool `db:"rolbypassrls"`
			CanCreatePub  bool `db:"can_create_public"`
		}](ctx, `
			SELECT
				rolsuper,
				rolcreatedb,
				rolcreaterole,
				rolbypassrls,
				has_schema_privilege('krm_app', 'public', 'CREATE') AS can_create_public
			FROM pg_roles
			WHERE rolname = 'krm_app'
		`)
		if err != nil {
			t.Fatalf("query krm_app role privileges: %v", err)
		}
		if roleFlags.RolSuper || roleFlags.RolCreateDB || roleFlags.RolCreateRole || roleFlags.RolBypassRLS || roleFlags.CanCreatePub {
			t.Fatalf("krm_app gained forbidden privileges: %+v", roleFlags)
		}
	})

	// INT009: Populate representative rows across 3 tenants, ANALYZE, and assert EXPLAIN (ANALYZE, BUFFERS)
	// under SET LOCAL ROLE krm_app uses Index Scan / Index Only Scan / Bitmap Index Scan (never Seq Scan).
	t.Run("INT009_hot_queries_use_index_plans_under_krm_app", func(t *testing.T) {
		tenants := []compositeFKFixtureTenant{
			t1,
			t2,
			seedCompositeFKTenant(t, ctx, "three"),
		}

		var targetTenantID, targetConvID, targetMsgID int64
		now := time.Now().UTC()

		for tIdx, ft := range tenants {
			if err := db.Transaction(ctx, func(txCtx context.Context) error {
				if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(ft.tenantID, 10)); err != nil {
					return err
				}

				if _, err := db.Exec(txCtx, `
					INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, is_active, created_at, updated_at)
					SELECT
						?,
						gen_random_uuid(),
						'Plan Inbox ' || g,
						CASE WHEN g % 10 = 0 THEN 'whatsapp' ELSE 'email' END,
						'enc-' || repeat('x', 80),
						'sec-' || repeat('y', 40),
						TRUE,
						NOW(),
						NOW()
					FROM generate_series(1, 500) AS g
				`, ft.tenantID); err != nil {
					return fmt.Errorf("bulk insert inboxes: %w", err)
				}

				localInboxID, err := db.SelectOne[int64](txCtx, `
					SELECT id FROM inboxes WHERE tenant_id = ? AND channel = 'whatsapp' AND deleted_at IS NULL ORDER BY id LIMIT 1
				`, ft.tenantID)
				if err != nil {
					return err
				}

				if _, err := db.Exec(txCtx, `
					INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, status, subject, last_message_at, created_at, updated_at)
					SELECT
						?,
						gen_random_uuid(),
						?,
						?,
						CASE WHEN g % 10 = 0 THEN 'open' ELSE 'resolved' END,
						'Subject ' || repeat('s', 80),
						?::timestamptz - (g || ' minutes')::interval,
						NOW(),
						NOW()
					FROM generate_series(1, 500) AS g
				`, ft.tenantID, localInboxID, ft.contactID, now); err != nil {
					return fmt.Errorf("bulk insert conversations: %w", err)
				}

				convID, err := db.SelectOne[int64](txCtx, `
					SELECT id FROM conversations WHERE tenant_id = ? AND status = 'open' ORDER BY last_message_at DESC LIMIT 1
				`, ft.tenantID)
				if err != nil {
					return err
				}
				if tIdx == 0 {
					targetTenantID = ft.tenantID
					targetConvID = convID
				}

				if _, err := db.Exec(txCtx, `
					INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at)
					SELECT
						?,
						gen_random_uuid(),
						CASE WHEN g <= 25 THEN ? ELSE c.id END,
						'inbound',
						'contact',
						'Message body ' || g || ' ' || repeat('m', 80),
						'sent',
						?::timestamptz - (g || ' seconds')::interval,
						?::timestamptz - (g || ' seconds')::interval
					FROM generate_series(1, 600) AS g
					CROSS JOIN LATERAL (
						SELECT id FROM conversations WHERE tenant_id = ? ORDER BY id OFFSET (g % 50) LIMIT 1
					) c
				`, ft.tenantID, convID, now, now, ft.tenantID); err != nil {
					return fmt.Errorf("bulk insert messages: %w", err)
				}

				msgID, err := db.SelectOne[int64](txCtx, `
					SELECT id FROM messages WHERE tenant_id = ? AND conversation_id = ? ORDER BY created_at DESC, id DESC LIMIT 1
				`, ft.tenantID, convID)
				if err != nil {
					return err
				}
				if tIdx == 0 {
					targetMsgID = msgID
				}

				if _, err := db.Exec(txCtx, `
					INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_disk, storage_path, original_filename, mime_type, size_bytes, status, created_at, updated_at)
					SELECT
						?,
						gen_random_uuid(),
						m.conversation_id,
						m.id,
						'local',
						'tenants/' || ? || '/conversations/' || m.conversation_id || '/' || m.id || '.png',
						'file.png',
						'image/png',
						128,
						'ready',
						m.created_at,
						m.created_at
					FROM (
						SELECT id, conversation_id, created_at
						FROM messages
						WHERE tenant_id = ?
						ORDER BY id DESC
						LIMIT 300
					) m
				`, ft.tenantID, strconv.FormatInt(ft.tenantID, 10), ft.tenantID); err != nil {
					return fmt.Errorf("bulk insert attachments: %w", err)
				}

				return nil
			}); err != nil {
				t.Fatalf("populate plan rows for tenant %d: %v", ft.tenantID, err)
			}
		}

		if _, err := db.Exec(ctx, "ANALYZE inboxes, conversations, messages, attachments"); err != nil {
			t.Fatalf("ANALYZE hot tables: %v", err)
		}

		hotQueries := []struct {
			name        string
			targetTable string
			sql         string
			args        []any
		}{
			{
				name:        "conversations_by_tenant_status_last_message_at_desc",
				targetTable: "conversations",
				sql:         `SELECT id, uuid, status, last_message_at FROM conversations WHERE tenant_id = ? AND status = 'open' ORDER BY last_message_at DESC LIMIT 20`,
				args:        []any{targetTenantID},
			},
			{
				name:        "messages_by_tenant_conversation_created_at_id_desc",
				targetTable: "messages",
				sql:         `SELECT id, uuid, body, created_at FROM messages WHERE tenant_id = ? AND conversation_id = ? ORDER BY created_at DESC, id DESC LIMIT 50`,
				args:        []any{targetTenantID, targetConvID},
			},
			{
				name:        "attachments_by_tenant_message",
				targetTable: "attachments",
				sql:         `SELECT id, uuid, storage_path FROM attachments WHERE tenant_id = ? AND message_id = ?`,
				args:        []any{targetTenantID, targetMsgID},
			},
			{
				name:        "attachments_by_tenant_conversation",
				targetTable: "attachments",
				sql:         `SELECT id, uuid, storage_path, created_at FROM attachments WHERE tenant_id = ? AND conversation_id = ? ORDER BY created_at ASC`,
				args:        []any{targetTenantID, targetConvID},
			},
			{
				name:        "active_inboxes_by_tenant_channel",
				targetTable: "inboxes",
				sql:         `SELECT id, uuid, name FROM inboxes WHERE tenant_id = ? AND channel = 'whatsapp' AND deleted_at IS NULL AND is_active = TRUE`,
				args:        []any{targetTenantID},
			},
		}

		for _, hq := range hotQueries {
			t.Run(hq.name, func(t *testing.T) {
				withKrmAppTx(t, ctx, setLocalTenantContext(targetTenantID), func(txCtx context.Context) error {
					planJSON, err := db.SelectOne[string](txCtx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+hq.sql, hq.args...)
					if err != nil {
						return fmt.Errorf("explain %s: %w", hq.name, err)
					}

					var top []struct {
						Plan explainNode `json:"Plan"`
					}
					if err := json.Unmarshal([]byte(planJSON), &top); err != nil {
						return fmt.Errorf("unmarshal explain JSON: %w", err)
					}
					if len(top) != 1 {
						return fmt.Errorf("expected 1 top-level plan, got %d", len(top))
					}

					var nodeTypes []string
					var hasSeqScan, hasAcceptedIndexScan, hasBitmapHeapOnTarget, hasBitmapIndexScan bool
					walkExplainPlan(top[0].Plan, func(n explainNode) {
						nodeTypes = append(nodeTypes, fmt.Sprintf("%s(%s)", n.NodeType, n.RelationName))
						if n.NodeType == "Bitmap Index Scan" {
							hasBitmapIndexScan = true
						}
						if n.RelationName == hq.targetTable {
							switch n.NodeType {
							case "Seq Scan":
								hasSeqScan = true
							case "Index Scan", "Index Only Scan":
								hasAcceptedIndexScan = true
							case "Bitmap Heap Scan":
								hasBitmapHeapOnTarget = true
							}
						}
					})
					if hasBitmapHeapOnTarget && hasBitmapIndexScan {
						hasAcceptedIndexScan = true
					}

					if hasSeqScan {
						return fmt.Errorf("%s used Seq Scan on %s; plan nodes=%v\nraw=%s",
							hq.name, hq.targetTable, nodeTypes, planJSON)
					}
					if !hasAcceptedIndexScan {
						return fmt.Errorf("%s did not use Index/IndexOnly/BitmapIndex Scan on %s; plan nodes=%v\nraw=%s",
							hq.name, hq.targetTable, nodeTypes, planJSON)
					}
					return nil
				})
			})
		}
	})
}

type explainNode struct {
	NodeType     string        `json:"Node Type"`
	RelationName string        `json:"Relation Name"`
	Plans        []explainNode `json:"Plans"`
}

func walkExplainPlan(node explainNode, visit func(explainNode)) {
	visit(node)
	for _, child := range node.Plans {
		walkExplainPlan(child, visit)
	}
}

func TestKnowledgeCompositeFKsAndRLSUnderKrmApp(t *testing.T) {
	adminURL := resolveCompositeFKTestAdminURL(t)
	dbURL := createDisposableCompositeFKDB(t, adminURL, "cfk_kb_rls")
	client := bootCompositeFKEphemeralApp(t, dbURL)
	ctx := client.Context()

	allMigrations, err := laravel.Migrations(bootstrap.Options())
	if err != nil {
		t.Fatalf("collect migrations: %v", err)
	}
	if _, err := (db.Migrator{DB: db.From(ctx), Migrations: allMigrations}).Migrate(ctx); err != nil {
		t.Fatalf("migrate ephemeral DB: %v", err)
	}

	// Grant baseline DML for pre-000170 tables; the 4 knowledge tables rely on 000170's own krm_app grants.
	grantKrmAppRequiredDML(t, ctx)

	t1 := seedCompositeFKTenant(t, ctx, "kb-one")
	t2 := seedCompositeFKTenant(t, ctx, "kb-two")

	// Seed active embedding models on t1 and t2 as superuser/owner setup.
	seedEmbedModel := func(tenantID, providerID int64, slug string) int64 {
		var modelID int64
		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
				return err
			}
			var qErr error
			modelID, qErr = db.SelectOne[int64](txCtx, `
				INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug, model_kind, embedding_dimensions)
				VALUES (?, gen_random_uuid(), ?, 'Embed Model', ?, 'embedding', 1536)
				RETURNING id
			`, tenantID, providerID, slug)
			return qErr
		}); err != nil {
			t.Fatalf("seed embedding model for tenant %d: %v", tenantID, err)
		}
		return modelID
	}
	t1EmbedModelID := seedEmbedModel(t1.tenantID, t1.providerID, "openai/text-embedding-3-small")
	t2EmbedModelID := seedEmbedModel(t2.tenantID, t2.providerID, "openai/text-embedding-3-small")

	vecParts := make([]string, 1536)
	for i := range vecParts {
		vecParts[i] = "0"
	}
	vecParts[0] = "1"
	unitVec := "[" + strings.Join(vecParts, ",") + "]"

	type kbSeededIDs struct {
		collectionID int64
		itemID       int64
		chunkID      int64
		bridgeID     int64
	}

	insertKBAsKrmApp := func(ft compositeFKFixtureTenant, embedModelID int64, suffix string) kbSeededIDs {
		var ids kbSeededIDs
		withKrmAppTx(t, ctx, setLocalTenantContext(ft.tenantID), func(txCtx context.Context) error {
			var err error
			ids.collectionID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO knowledge_collections (tenant_id, uuid, name, slug, embedding_model_id)
				VALUES (?, gen_random_uuid(), ?, ?, ?)
				RETURNING id
			`, ft.tenantID, "Col "+suffix, "col-"+suffix, embedModelID)
			if err != nil {
				return fmt.Errorf("identity insert knowledge_collections: %w", err)
			}

			ids.itemID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO knowledge_items (tenant_id, uuid, collection_id, slug, title, content, content_hash)
				VALUES (?, gen_random_uuid(), ?, ?, ?, ?, ?)
				RETURNING id
			`, ft.tenantID, ids.collectionID, "item-"+suffix, "Title "+suffix, "Contenido español "+suffix, "hash-"+suffix)
			if err != nil {
				return fmt.Errorf("identity insert knowledge_items: %w", err)
			}

			ids.chunkID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO knowledge_chunks (tenant_id, uuid, item_id, chunk_index, content, embedding, embedding_model)
				VALUES (?, gen_random_uuid(), ?, 0, ?, ?::vector(1536), 'openai/text-embedding-3-small')
				RETURNING id
			`, ft.tenantID, ids.itemID, "Contenido español "+suffix, unitVec)
			if err != nil {
				return fmt.Errorf("identity insert knowledge_chunks: %w", err)
			}

			ids.bridgeID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO ai_profile_knowledge_collections (tenant_id, ai_profile_id, collection_id)
				VALUES (?, ?, ?)
				RETURNING id
			`, ft.tenantID, ft.profileID, ids.collectionID)
			if err != nil {
				return fmt.Errorf("identity insert ai_profile_knowledge_collections: %w", err)
			}

			return nil
		})
		return ids
	}

	// 1. Identity inserts without explicit IDs on all 4 knowledge tables under SET LOCAL ROLE krm_app.
	kb1 := insertKBAsKrmApp(t1, t1EmbedModelID, "t1")
	kb2 := insertKBAsKrmApp(t2, t2EmbedModelID, "t2")
	if kb1.collectionID <= 0 || kb1.itemID <= 0 || kb1.chunkID <= 0 || kb1.bridgeID <= 0 ||
		kb2.collectionID <= 0 || kb2.itemID <= 0 || kb2.chunkID <= 0 || kb2.bridgeID <= 0 {
		t.Fatalf("expected positive identity IDs, got kb1=%+v kb2=%+v", kb1, kb2)
	}

	knowledgeTables := []string{
		"knowledge_collections",
		"knowledge_items",
		"knowledge_chunks",
		"ai_profile_knowledge_collections",
	}

	// 2. Tenant visibility and mutation isolation under SET LOCAL ROLE krm_app.
	withKrmAppTx(t, ctx, setLocalTenantContext(t2.tenantID), func(txCtx context.Context) error {
		for _, tbl := range knowledgeTables {
			crossCnt, err := db.SelectOne[int64](txCtx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE tenant_id = ?", tbl), t1.tenantID)
			if err != nil {
				return err
			}
			if crossCnt != 0 {
				t.Fatalf("expected 0 %s rows of t1 visible under t2, got %d", tbl, crossCnt)
			}
		}

		// Cross-tenant UPDATE/DELETE affect 0 rows under krm_app.
		execExpectingZeroRows(t, txCtx, "cross-tenant UPDATE knowledge_collections",
			`UPDATE knowledge_collections SET name = 'Hijacked' WHERE id = ?`, kb1.collectionID)
		execExpectingZeroRows(t, txCtx, "cross-tenant UPDATE knowledge_items",
			`UPDATE knowledge_items SET title = 'Hijacked' WHERE id = ?`, kb1.itemID)
		execExpectingZeroRows(t, txCtx, "cross-tenant UPDATE knowledge_chunks",
			`UPDATE knowledge_chunks SET content = 'Hijacked' WHERE id = ?`, kb1.chunkID)
		execExpectingZeroRows(t, txCtx, "cross-tenant UPDATE ai_profile_knowledge_collections",
			`UPDATE ai_profile_knowledge_collections SET max_chunks = 1 WHERE id = ?`, kb1.bridgeID)
		execExpectingZeroRows(t, txCtx, "cross-tenant DELETE knowledge_items",
			`DELETE FROM knowledge_items WHERE id = ?`, kb1.itemID)

		// Cross-tenant INSERT blocked by RLS WITH CHECK (SQLSTATE 42501).
		execExpectingSQLState(t, txCtx, "cross-tenant INSERT knowledge_collections", "42501", "row-level security",
			`INSERT INTO knowledge_collections (tenant_id, uuid, name, slug) VALUES (?, gen_random_uuid(), 'Leak', 'leak')`, t1.tenantID)
		execExpectingSQLState(t, txCtx, "cross-tenant INSERT knowledge_items", "42501", "row-level security",
			`INSERT INTO knowledge_items (tenant_id, uuid, collection_id, slug, title, content, content_hash) VALUES (?, gen_random_uuid(), ?, 'leak', 'L', 'L', 'h')`, t1.tenantID, kb1.collectionID)
		execExpectingSQLState(t, txCtx, "cross-tenant INSERT knowledge_chunks", "42501", "row-level security",
			`INSERT INTO knowledge_chunks (tenant_id, uuid, item_id, chunk_index, content, embedding, embedding_model) VALUES (?, gen_random_uuid(), ?, 1, 'L', ?::vector(1536), 'm')`, t1.tenantID, kb1.itemID, unitVec)
		execExpectingSQLState(t, txCtx, "cross-tenant INSERT ai_profile_knowledge_collections", "42501", "row-level security",
			`INSERT INTO ai_profile_knowledge_collections (tenant_id, ai_profile_id, collection_id) VALUES (?, ?, ?)`, t1.tenantID, t1.profileID, kb1.collectionID)

		return nil
	})

	// 3. Independent transactions producing SQLSTATE 23503 for every cross-tenant domain reference across all 5 composite knowledge FKs.
	crossFKCases := []struct {
		name           string
		wantConstraint string
		sql            string
		args           []any
	}{
		{
			name:           "1_insert_knowledge_collections_cross_embedding_model",
			wantConstraint: "knowledge_collections_tenant_embedding_model_foreign",
			sql:            `INSERT INTO knowledge_collections (tenant_id, uuid, name, slug, embedding_model_id) VALUES (?, gen_random_uuid(), 'Cross Col', 'cross-col', ?)`,
			args:           []any{t1.tenantID, t2EmbedModelID},
		},
		{
			name:           "1_update_knowledge_collections_cross_embedding_model",
			wantConstraint: "knowledge_collections_tenant_embedding_model_foreign",
			sql:            `UPDATE knowledge_collections SET embedding_model_id = ? WHERE id = ?`,
			args:           []any{t2EmbedModelID, kb1.collectionID},
		},
		{
			name:           "2_insert_knowledge_items_cross_collection",
			wantConstraint: "knowledge_items_tenant_collection_foreign",
			sql:            `INSERT INTO knowledge_items (tenant_id, uuid, collection_id, slug, title, content, content_hash) VALUES (?, gen_random_uuid(), ?, 'cross-item', 'T', 'C', 'h')`,
			args:           []any{t1.tenantID, kb2.collectionID},
		},
		{
			name:           "2_update_knowledge_items_cross_collection",
			wantConstraint: "knowledge_items_tenant_collection_foreign",
			sql:            `UPDATE knowledge_items SET collection_id = ? WHERE id = ?`,
			args:           []any{kb2.collectionID, kb1.itemID},
		},
		{
			name:           "3_insert_knowledge_chunks_cross_item",
			wantConstraint: "knowledge_chunks_tenant_item_foreign",
			sql:            `INSERT INTO knowledge_chunks (tenant_id, uuid, item_id, chunk_index, content, embedding, embedding_model) VALUES (?, gen_random_uuid(), ?, 0, 'Cross', ?::vector(1536), 'm')`,
			args:           []any{t1.tenantID, kb2.itemID, unitVec},
		},
		{
			name:           "3_update_knowledge_chunks_cross_item",
			wantConstraint: "knowledge_chunks_tenant_item_foreign",
			sql:            `UPDATE knowledge_chunks SET item_id = ? WHERE id = ?`,
			args:           []any{kb2.itemID, kb1.chunkID},
		},
		{
			name:           "4_insert_bridge_cross_ai_profile",
			wantConstraint: "ai_profile_knowledge_collections_tenant_profile_foreign",
			sql:            `INSERT INTO ai_profile_knowledge_collections (tenant_id, ai_profile_id, collection_id) VALUES (?, ?, ?)`,
			args:           []any{t1.tenantID, t2.profileID, kb1.collectionID},
		},
		{
			name:           "4_update_bridge_cross_ai_profile",
			wantConstraint: "ai_profile_knowledge_collections_tenant_profile_foreign",
			sql:            `UPDATE ai_profile_knowledge_collections SET ai_profile_id = ? WHERE id = ?`,
			args:           []any{t2.profileID, kb1.bridgeID},
		},
		{
			name:           "5_insert_bridge_cross_collection",
			wantConstraint: "ai_profile_knowledge_collections_tenant_collection_foreign",
			sql:            `INSERT INTO ai_profile_knowledge_collections (tenant_id, ai_profile_id, collection_id) VALUES (?, ?, ?)`,
			args:           []any{t1.tenantID, t1.profileID, kb2.collectionID},
		},
		{
			name:           "5_update_bridge_cross_collection",
			wantConstraint: "ai_profile_knowledge_collections_tenant_collection_foreign",
			sql:            `UPDATE ai_profile_knowledge_collections SET collection_id = ? WHERE id = ?`,
			args:           []any{kb2.collectionID, kb1.bridgeID},
		},
	}

	for _, tc := range crossFKCases {
		t.Run(tc.name, func(t *testing.T) {
			err := db.Transaction(ctx, func(txCtx context.Context) error {
				if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
					return err
				}
				if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(t1.tenantID, 10)); err != nil {
					return err
				}
				_, err := db.Exec(txCtx, tc.sql, tc.args...)
				return err
			})
			if err == nil {
				t.Fatalf("%s: expected SQLSTATE 23503 (%s), got nil", tc.name, tc.wantConstraint)
			}
			msg := err.Error()
			if strings.Contains(msg, "SQLSTATE 25P02") {
				t.Fatalf("%s: unexpected SQLSTATE 25P02 masking FK check: %v", tc.name, err)
			}
			if !strings.Contains(msg, "SQLSTATE 23503") || !strings.Contains(msg, tc.wantConstraint) {
				t.Fatalf("%s: expected SQLSTATE 23503 on %s, got: %v", tc.name, tc.wantConstraint, err)
			}
		})
	}

	// 4. Verify all 5 composite knowledge FKs and zero improper single-column domain FKs across all 19 tenant tables.
	expectedKnowledgeFKs := []expectedCompositeFKSpec{
		{
			table:        "knowledge_collections",
			name:         "knowledge_collections_tenant_embedding_model_foreign",
			refTable:     "ai_models",
			delType:      "a",
			matchType:    "s",
			defSubstring: "FOREIGN KEY (tenant_id, embedding_model_id) REFERENCES ai_models(tenant_id, id)",
		},
		{
			table:        "knowledge_items",
			name:         "knowledge_items_tenant_collection_foreign",
			refTable:     "knowledge_collections",
			delType:      "c",
			matchType:    "s",
			defSubstring: "FOREIGN KEY (tenant_id, collection_id) REFERENCES knowledge_collections(tenant_id, id) ON DELETE CASCADE",
		},
		{
			table:        "knowledge_chunks",
			name:         "knowledge_chunks_tenant_item_foreign",
			refTable:     "knowledge_items",
			delType:      "c",
			matchType:    "s",
			defSubstring: "FOREIGN KEY (tenant_id, item_id) REFERENCES knowledge_items(tenant_id, id) ON DELETE CASCADE",
		},
		{
			table:        "ai_profile_knowledge_collections",
			name:         "ai_profile_knowledge_collections_tenant_profile_foreign",
			refTable:     "ai_profiles",
			delType:      "c",
			matchType:    "s",
			defSubstring: "FOREIGN KEY (tenant_id, ai_profile_id) REFERENCES ai_profiles(tenant_id, id) ON DELETE CASCADE",
		},
		{
			table:        "ai_profile_knowledge_collections",
			name:         "ai_profile_knowledge_collections_tenant_collection_foreign",
			refTable:     "knowledge_collections",
			delType:      "c",
			matchType:    "s",
			defSubstring: "FOREIGN KEY (tenant_id, collection_id) REFERENCES knowledge_collections(tenant_id, id) ON DELETE CASCADE",
		},
	}

	type kbFKCatalogRow struct {
		TableName   string `db:"table_name"`
		ConName     string `db:"conname"`
		RefTable    string `db:"ref_table"`
		ConfDelType string `db:"confdeltype"`
		MatchType   string `db:"confmatchtype"`
		ConDef      string `db:"condef"`
	}
	kbFKRows, err := db.Select[kbFKCatalogRow](ctx, `
		SELECT
			c.relname AS table_name,
			con.conname,
			rc.relname AS ref_table,
			con.confdeltype::text AS confdeltype,
			con.confmatchtype::text AS confmatchtype,
			pg_get_constraintdef(con.oid) AS condef
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		JOIN pg_class rc ON rc.oid = con.confrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public'
		  AND con.contype = 'f'
		  AND c.relname = ANY(?)
	`, knowledgeTables)
	if err != nil {
		t.Fatalf("query knowledge FK catalog: %v", err)
	}
	kbFKByKey := make(map[string]kbFKCatalogRow, len(kbFKRows))
	for _, r := range kbFKRows {
		kbFKByKey[r.TableName+"."+r.ConName] = r
	}
	for _, want := range expectedKnowledgeFKs {
		got, ok := kbFKByKey[want.table+"."+want.name]
		if !ok {
			t.Fatalf("missing composite knowledge FK %s.%s", want.table, want.name)
		}
		if got.RefTable != want.refTable || got.ConfDelType != want.delType || got.MatchType != want.matchType || !strings.Contains(got.ConDef, want.defSubstring) {
			t.Fatalf("composite knowledge FK %s.%s mismatch: got %+v, want %+v", want.table, want.name, got, want)
		}
	}

	all19Tables := append(slices.Clone(allTenantScopedTables), knowledgeTables...)
	singleColFKs, err := db.Select[struct {
		TableName string `db:"table_name"`
		ConName   string `db:"conname"`
		ColName   string `db:"col_name"`
		RefTable  string `db:"ref_table"`
	}](ctx, `
		SELECT
			c.relname AS table_name,
			con.conname,
			att.attname AS col_name,
			rc.relname AS ref_table
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		JOIN pg_class rc ON rc.oid = con.confrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute att ON att.attrelid = c.oid AND att.attnum = con.conkey[1]
		WHERE n.nspname = 'public'
		  AND con.contype = 'f'
		  AND array_length(con.conkey, 1) = 1
		  AND c.relname = ANY(?)
	`, all19Tables)
	if err != nil {
		t.Fatalf("query single-column FKs across 19 tables: %v", err)
	}
	for _, fk := range singleColFKs {
		allowedTenantRef := fk.ColName == "tenant_id" && fk.RefTable == "tenants"
		allowedUserRef := fk.RefTable == "users" &&
			((fk.TableName == "contact_notes" && fk.ColName == "author_user_id") ||
				(fk.TableName == "tenant_users" && fk.ColName == "user_id"))
		if !allowedTenantRef && !allowedUserRef {
			t.Fatalf("unexpected single-column domain FK on tenant-scoped table: %+v", fk)
		}
	}

	// 5. Complete tenant deletion cascade across all 19 tables (including all 4 knowledge tables).
	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	if _, err := db.Exec(ctx, "DELETE FROM tenants WHERE id = ?", t1.tenantID); err != nil {
		t.Fatalf("delete populated tenant %d failed: %v", t1.tenantID, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	for _, tbl := range all19Tables {
		if tbl == "tenants" {
			continue
		}
		if _, err := db.Exec(ctx, fmt.Sprintf("ALTER TABLE %s NO FORCE ROW LEVEL SECURITY", tbl)); err != nil {
			t.Fatalf("relax %s force rls: %v", tbl, err)
		}
		t1Cnt, err := db.SelectOne[int64](ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE tenant_id = ?", tbl), t1.tenantID)
		if err != nil {
			t.Fatalf("count t1 rows in %s: %v", tbl, err)
		}
		t2Cnt, err := db.SelectOne[int64](ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE tenant_id = ?", tbl), t2.tenantID)
		if err != nil {
			t.Fatalf("count t2 rows in %s: %v", tbl, err)
		}
		if _, err := db.Exec(ctx, fmt.Sprintf("ALTER TABLE %s FORCE ROW LEVEL SECURITY", tbl)); err != nil {
			t.Fatalf("restore %s force rls: %v", tbl, err)
		}
		if t1Cnt != 0 {
			t.Fatalf("expected 0 remaining rows in %s for deleted tenant %d, got %d", tbl, t1.tenantID, t1Cnt)
		}
		if t2Cnt == 0 {
			t.Fatalf("expected surviving tenant %d rows in %s, got 0", t2.tenantID, tbl)
		}
	}
}
