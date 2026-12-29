package feature_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"slices"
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
	"app/models"
)

const (
	aiExtendMigrationName             = "2024_01_01_000140_extend_agents_inboxes_conversations_for_ai"
	aiTablesMigrationName             = "2024_01_01_000150_create_ai_tables"
	knowledgeBaseMigrationName        = "2024_01_01_000170_create_knowledge_base_and_rag_tables"
	compositeFKHeadMigrationName      = "2024_01_01_000160_enforce_composite_tenant_foreign_keys"
	aiModelsTimeoutCheckMigrationName = "2024_01_01_000180_add_ai_models_timeout_ms_check"
)

func resolveAIMigrationsTestAdminURL(t *testing.T) string {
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

	t.Fatal("AI migrations integration test requires DATABASE_URL or DB_TEST_URL")
	return ""
}

func createDisposableAIMigrationsDB(t *testing.T, adminURL string) string {
	t.Helper()

	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("parse admin database URL: %v", err)
	}

	baseName := strings.TrimPrefix(u.Path, "/")
	if baseName == "" {
		baseName = "krm_desk"
	}
	dbName := fmt.Sprintf("%s_ai_mig_%d", baseName, time.Now().UnixNano())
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

func assertAIRLSForced(ctx context.Context, tables ...string) error {
	for _, table := range tables {
		rls, err := db.SelectOne[struct {
			RelRowSecurity      bool `db:"relrowsecurity"`
			RelForceRowSecurity bool `db:"relforcerowsecurity"`
		}](ctx, `
			SELECT relrowsecurity, relforcerowsecurity
			FROM pg_class
			WHERE oid = ('public.' || ?)::regclass
		`, table)
		if err != nil {
			return fmt.Errorf("query pg_class for %s: %w", table, err)
		}
		if !rls.RelRowSecurity || !rls.RelForceRowSecurity {
			return fmt.Errorf("expected RLS enabled and forced on %s, got %+v", table, rls)
		}
	}
	return nil
}

func TestAIMigrations(t *testing.T) {
	adminURL := resolveAIMigrationsTestAdminURL(t)
	disposableURL := createDisposableAIMigrationsDB(t, adminURL)

	// Boot an isolated app against the disposable database without RefreshDatabase
	// so we control exact forward-only migration boundaries.
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         disposableURL,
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
		t.Fatalf("collect registered migrations: %v", err)
	}

	var preAIMigrations []db.Migration
	var upToAIMigrations []db.Migration
	var sawExtend, sawCreateAI bool
	for _, m := range allMigrations {
		switch m.Name {
		case aiExtendMigrationName:
			sawExtend = true
			upToAIMigrations = append(upToAIMigrations, m)
		case aiTablesMigrationName:
			sawCreateAI = true
			upToAIMigrations = append(upToAIMigrations, m)
		default:
			if m.Name < aiExtendMigrationName {
				preAIMigrations = append(preAIMigrations, m)
				upToAIMigrations = append(upToAIMigrations, m)
			}
		}
	}
	if !sawExtend || !sawCreateAI {
		t.Fatalf("expected both %q and %q to be registered (extend=%v, create=%v)",
			aiExtendMigrationName, aiTablesMigrationName, sawExtend, sawCreateAI)
	}

	// Step 1: Apply all migrations prior to 000140 to the disposable database.
	if _, err := (db.Migrator{DB: db.From(ctx), Migrations: preAIMigrations}).Migrate(ctx); err != nil {
		t.Fatalf("apply pre-AI migrations: %v", err)
	}

	// Verify we are genuinely at pre-AI schema state before seeding preexisting records.
	preInboxCols, err := db.Select[string](ctx, `
		SELECT column_name
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'inboxes'
		  AND column_name IN ('media_ingestion', 'default_ai_agent_id')
	`)
	if err != nil {
		t.Fatalf("query pre-AI inboxes columns: %v", err)
	}
	if len(preInboxCols) != 0 {
		t.Fatalf("expected no AI columns on inboxes before 000140, got %v", preInboxCols)
	}

	preAgentsTenantUserFK, err := db.SelectOne[string](ctx, `
		SELECT pg_get_constraintdef(oid)
		FROM pg_constraint
		WHERE conrelid = 'public.agents'::regclass
		  AND conname = 'agents_tenant_user_foreign'
	`)
	if err != nil {
		t.Fatalf("query pre-AI agents_tenant_user_foreign: %v", err)
	}

	// Step 2: Seed preexisting multi-tenant channel records before running the two AI migrations.
	type preexistingTenant struct {
		tenantID       int64
		userID         int64
		humanAgentID   int64
		contactID      int64
		conversationID int64
		triggerMsgID   int64
	}
	type preexistingInboxCase struct {
		tenantID      int64
		channel       string
		wantIngestion string
		inboxID       int64
	}

	seedPreexistingTenant := func(suffix string) preexistingTenant {
		t.Helper()
		if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
			t.Fatalf("relax tenants force rls: %v", err)
		}
		tenantID, err := db.SelectOne[int64](ctx, `
			INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
			VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
			RETURNING id
		`, "Preexisting Tenant "+suffix, "preexisting-tenant-"+suffix)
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
		`, "Human "+suffix, "human-"+suffix+"@example.com")
		if err != nil {
			t.Fatalf("insert user %s: %v", suffix, err)
		}

		var res preexistingTenant
		res.tenantID = tenantID
		res.userID = userID

		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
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
			`, tenantID, userID, "Human Agent "+suffix)
			return err
		}); err != nil {
			t.Fatalf("seed tenant_users and human agent %s: %v", suffix, err)
		}

		return res
	}

	t1 := seedPreexistingTenant("one")
	t2 := seedPreexistingTenant("two")

	inboxCases := []preexistingInboxCase{
		{tenantID: t1.tenantID, channel: models.InboxChannelMeta, wantIngestion: models.InboxMediaIngestionIgnore},
		{tenantID: t1.tenantID, channel: models.InboxChannelLivechat, wantIngestion: models.InboxMediaIngestionReject},
		{tenantID: t1.tenantID, channel: models.InboxChannelEmail, wantIngestion: models.InboxMediaIngestionStore},
		{tenantID: t2.tenantID, channel: models.InboxChannelWhatsApp, wantIngestion: models.InboxMediaIngestionStore},
		{tenantID: t2.tenantID, channel: models.InboxChannelMercadoLibre, wantIngestion: models.InboxMediaIngestionStore},
	}

	for i := range inboxCases {
		c := &inboxCases[i]
		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", c.tenantID)); err != nil {
				return err
			}
			var err error
			c.inboxID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, ?, 'enc', 'sec', NOW(), NOW())
				RETURNING id
			`, c.tenantID, "Preexisting "+c.channel, c.channel)
			return err
		}); err != nil {
			t.Fatalf("insert preexisting inbox %s: %v", c.channel, err)
		}
	}

	// Seed preexisting contact, conversation, and message on each tenant using preexisting inboxes.
	seedConversation := func(pt *preexistingTenant, inboxID int64, suffix string) {
		t.Helper()
		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", pt.tenantID)); err != nil {
				return err
			}
			var err error
			pt.contactID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, NOW(), NOW())
				RETURNING id
			`, pt.tenantID, "Preexisting Contact "+suffix)
			if err != nil {
				return err
			}
			pt.conversationID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
				RETURNING id
			`, pt.tenantID, inboxID, pt.contactID)
			if err != nil {
				return err
			}
			pt.triggerMsgID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', 'Preexisting message', 'sent', NOW(), NOW())
				RETURNING id
			`, pt.tenantID, pt.conversationID)
			return err
		}); err != nil {
			t.Fatalf("seed preexisting conversation %s: %v", suffix, err)
		}
	}
	seedConversation(&t1, inboxCases[0].inboxID, "one")
	seedConversation(&t2, inboxCases[3].inboxID, "two")

	// Clear any tenant session setting before running migrations to verify cross-tenant backfill.
	if _, err := db.Exec(ctx, "SELECT set_config('app.current_tenant_id', '', false)"); err != nil {
		t.Fatalf("clear app.current_tenant_id: %v", err)
	}

	// Step 3: Apply both registered AI migrations forward-only (stopping at 000150; 000160 is verified separately).
	var applied []string
	ran, err := (db.Migrator{
		DB:         db.From(ctx),
		Migrations: upToAIMigrations,
		Starting: func(name string) {
			applied = append(applied, name)
		},
	}).Migrate(ctx)
	if err != nil {
		t.Fatalf("apply forward-only AI migrations: %v", err)
	}
	wantApplied := []string{aiExtendMigrationName, aiTablesMigrationName}
	if ran != 2 || !slices.Equal(applied, wantApplied) {
		t.Fatalf("applied migrations = (ran=%d, names=%v), want (ran=2, names=%v)", ran, applied, wantApplied)
	}

	// Re-running Migrate must be a no-op.
	ranAgain, err := (db.Migrator{DB: db.From(ctx), Migrations: upToAIMigrations}).Migrate(ctx)
	if err != nil {
		t.Fatalf("re-run Migrate: %v", err)
	}
	if ranAgain != 0 {
		t.Fatalf("expected 0 pending migrations after forward-only apply, got %d", ranAgain)
	}

	// Step 4: Verify preexisting inbox media_ingestion backfill across tenants.
	for _, c := range inboxCases {
		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", c.tenantID)); err != nil {
				return err
			}
			got, err := db.SelectOne[string](txCtx, "SELECT media_ingestion FROM inboxes WHERE id = ?", c.inboxID)
			if err != nil {
				return err
			}
			if got != c.wantIngestion {
				return fmt.Errorf("channel %q backfilled media_ingestion=%q, want %q", c.channel, got, c.wantIngestion)
			}
			return nil
		}); err != nil {
			t.Fatalf("verify backfilled media_ingestion for %s: %v", c.channel, err)
		}
	}

	// Step 5: Verify FORCE RLS is restored on agents, inboxes, conversations, and all 5 new AI tables.
	aiTables := []string{"ai_providers", "ai_models", "ai_profiles", "agent_ai_configs", "ai_turn_logs"}
	allRLSTables := append([]string{"agents", "inboxes", "conversations"}, aiTables...)
	if err := assertAIRLSForced(ctx, allRLSTables...); err != nil {
		t.Fatalf("FORCE RLS check failed: %v", err)
	}

	for _, table := range aiTables {
		policies, err := db.Select[struct {
			Cmd       string  `db:"cmd"`
			Qual      *string `db:"qual"`
			WithCheck *string `db:"with_check"`
		}](ctx, `
			SELECT cmd, qual, with_check
			FROM pg_policies
			WHERE schemaname = 'public' AND tablename = ?
		`, table)
		if err != nil {
			t.Fatalf("query pg_policies for %s: %v", table, err)
		}
		byCmd := make(map[string]struct{ qual, withCheck *string }, len(policies))
		for _, p := range policies {
			byCmd[p.Cmd] = struct{ qual, withCheck *string }{p.Qual, p.WithCheck}
		}
		for _, cmd := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
			p, ok := byCmd[cmd]
			if !ok {
				t.Fatalf("missing %s policy on %s", cmd, table)
			}
			switch cmd {
			case "SELECT", "DELETE":
				if p.qual == nil || !strings.Contains(*p.qual, "app.current_tenant_id") {
					t.Fatalf("%s.%s policy missing tenant USING expr: %+v", table, cmd, p.qual)
				}
			case "INSERT":
				if p.withCheck == nil || !strings.Contains(*p.withCheck, "app.current_tenant_id") {
					t.Fatalf("%s.%s policy missing tenant WITH CHECK expr: %+v", table, cmd, p.withCheck)
				}
			case "UPDATE":
				if p.qual == nil || !strings.Contains(*p.qual, "app.current_tenant_id") ||
					p.withCheck == nil || !strings.Contains(*p.withCheck, "app.current_tenant_id") {
					t.Fatalf("%s.UPDATE policy missing tenant USING/WITH CHECK expr: %+v", table, p)
				}
			}
		}
	}

	// Step 6: Verify unchanged agents_tenant_user_foreign and new agents UNIQUE (tenant_id, id).
	postAgentsTenantUserFK, err := db.SelectOne[string](ctx, `
		SELECT pg_get_constraintdef(oid)
		FROM pg_constraint
		WHERE conrelid = 'public.agents'::regclass
		  AND conname = 'agents_tenant_user_foreign'
	`)
	if err != nil {
		t.Fatalf("query post-AI agents_tenant_user_foreign: %v", err)
	}
	if postAgentsTenantUserFK != preAgentsTenantUserFK ||
		!strings.Contains(postAgentsTenantUserFK, "FOREIGN KEY (tenant_id, user_id) REFERENCES tenant_users(tenant_id, user_id) ON DELETE CASCADE") {
		t.Fatalf("agents_tenant_user_foreign changed: before=%q after=%q", preAgentsTenantUserFK, postAgentsTenantUserFK)
	}

	agentsUniqueDef, err := db.SelectOne[string](ctx, `
		SELECT pg_get_constraintdef(oid)
		FROM pg_constraint
		WHERE conrelid = 'public.agents'::regclass
		  AND contype = 'u'
		  AND pg_get_constraintdef(oid) = 'UNIQUE (tenant_id, id)'
	`)
	if err != nil {
		t.Fatalf("query agents UNIQUE (tenant_id, id): %v", err)
	}
	if agentsUniqueDef != "UNIQUE (tenant_id, id)" {
		t.Fatalf("unexpected agents unique constraint: %q", agentsUniqueDef)
	}

	// Step 7: Verify defaults in information_schema and via runtime inserts omitting defaulted columns.
	type colDefault struct {
		TableName     string  `db:"table_name"`
		ColumnName    string  `db:"column_name"`
		IsNullable    string  `db:"is_nullable"`
		ColumnDefault *string `db:"column_default"`
	}
	defaultRows, err := db.Select[colDefault](ctx, `
		SELECT table_name, column_name, is_nullable, column_default
		FROM information_schema.columns
		WHERE table_schema = 'public'
		  AND table_name IN ('inboxes', 'conversations', 'ai_providers', 'ai_models', 'ai_profiles', 'agent_ai_configs', 'ai_turn_logs')
		ORDER BY table_name, ordinal_position
	`)
	if err != nil {
		t.Fatalf("query column defaults: %v", err)
	}
	defaultsMap := make(map[string]colDefault, len(defaultRows))
	for _, r := range defaultRows {
		defaultsMap[r.TableName+"."+r.ColumnName] = r
	}
	if _, hasUpdatedAt := defaultsMap["ai_turn_logs.updated_at"]; hasUpdatedAt {
		t.Fatalf("expected ai_turn_logs to omit updated_at")
	}

	expectedDefaults := []struct {
		key      string
		contains string
	}{
		{"inboxes.media_ingestion", "store"},
		{"conversations.ai_paused", "false"},
		{"ai_providers.driver", "openai_compatible"},
		{"ai_providers.extra_headers", "{}"},
		{"ai_providers.is_active", "true"},
		{"ai_models.supports_vision", "false"},
		{"ai_models.credit_tier", "1x"},
		{"ai_models.is_active", "true"},
		{"ai_profiles.system_prompt", "''"},
		{"ai_profiles.guardrails", "{}"},
		{"ai_profiles.jev_enabled", "false"},
		{"ai_profiles.jev_fallback_action", "handoff_human"},
		{"ai_profiles.media_policy", "handoff_human"},
		{"ai_profiles.coalesce_window_ms", "4000"},
		{"ai_profiles.history_limit", "20"},
		{"ai_profiles.is_active", "true"},
		{"agent_ai_configs.overrides", "{}"},
		{"ai_turn_logs.retry_count", "0"},
	}
	for _, want := range expectedDefaults {
		col, ok := defaultsMap[want.key]
		if !ok {
			t.Fatalf("missing column %s", want.key)
		}
		if col.IsNullable != "NO" || col.ColumnDefault == nil || !strings.Contains(*col.ColumnDefault, want.contains) {
			t.Fatalf("unexpected default for %s: nullable=%s default=%v (want substring %q)",
				want.key, col.IsNullable, col.ColumnDefault, want.contains)
		}
	}

	// Step 8: Verify check constraints, indexes, unique constraints, and foreign-key actions in pg_catalog.
	expectedChecks := map[string][]string{
		"inboxes.inboxes_media_ingestion_check":             {"store", "ignore", "reject"},
		"ai_providers.ai_providers_driver_check":            {"openai_compatible"},
		"ai_models.ai_models_credit_tier_check":             {"1x", "5x"},
		"ai_profiles.ai_profiles_jev_fallback_action_check": {"handoff_human", "approve"},
		"ai_profiles.ai_profiles_media_policy_check":        {"handoff_human", "ask_text", "analyze_with_ai"},
		"ai_profiles.ai_profiles_jev_decision_model_check":  {"jev_enabled", "decision_model_id IS NOT NULL"},
		"ai_turn_logs.ai_turn_logs_outcome_check":           {"sent", "handoff_human", "ask_text", "skipped_preturn", "discarded_race", "fallback_handoff", "error"},
		"ai_turn_logs.ai_turn_logs_retry_count_check":       {"0", "1"},
	}
	checkRows, err := db.Select[struct {
		TableName string `db:"table_name"`
		ConName   string `db:"conname"`
		ConDef    string `db:"condef"`
	}](ctx, `
		SELECT c.relname AS table_name, con.conname, pg_get_constraintdef(con.oid) AS condef
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		WHERE con.contype = 'c'
		  AND con.conrelid IN (
			'public.inboxes'::regclass,
			'public.ai_providers'::regclass,
			'public.ai_models'::regclass,
			'public.ai_profiles'::regclass,
			'public.ai_turn_logs'::regclass
		  )
	`)
	if err != nil {
		t.Fatalf("query check constraints: %v", err)
	}
	checkDefs := make(map[string]string, len(checkRows))
	for _, r := range checkRows {
		checkDefs[r.TableName+"."+r.ConName] = r.ConDef
	}
	for key, tokens := range expectedChecks {
		def, ok := checkDefs[key]
		if !ok {
			t.Fatalf("missing check constraint %s (found: %v)", key, checkDefs)
		}
		for _, tok := range tokens {
			if !strings.Contains(def, tok) {
				t.Fatalf("check constraint %s missing %q: %s", key, tok, def)
			}
		}
	}

	// Verify indexes.
	indexRows, err := db.Select[struct {
		IndexName string `db:"indexname"`
		IndexDef  string `db:"indexdef"`
	}](ctx, `
		SELECT indexname, indexdef
		FROM pg_indexes
		WHERE schemaname = 'public'
		  AND tablename IN ('inboxes', 'ai_providers', 'ai_models', 'ai_profiles', 'agent_ai_configs', 'ai_turn_logs')
	`)
	if err != nil {
		t.Fatalf("query indexes: %v", err)
	}
	idxDefs := make(map[string]string, len(indexRows))
	for _, idx := range indexRows {
		idxDefs[idx.IndexName] = idx.IndexDef
	}
	if def := idxDefs["inboxes_tenant_id_default_ai_agent_id_index"]; strings.Contains(def, "UNIQUE") ||
		!strings.Contains(def, "(tenant_id, default_ai_agent_id)") ||
		!strings.Contains(def, "WHERE (default_ai_agent_id IS NOT NULL)") {
		t.Fatalf("unexpected inboxes partial index: %q", def)
	}
	if def := idxDefs["ai_turn_logs_tenant_id_conversation_id_created_at_index"]; !strings.Contains(def, "(tenant_id, conversation_id, created_at DESC)") {
		t.Fatalf("unexpected ai_turn_logs conversation index: %q", def)
	}
	if def := idxDefs["ai_turn_logs_tenant_id_created_at_index"]; !strings.Contains(def, "(tenant_id, created_at DESC)") {
		t.Fatalf("unexpected ai_turn_logs created_at index: %q", def)
	}
	for _, uniqueIdx := range []string{
		"ai_providers_uuid_unique",
		"ai_providers_tenant_id_id_unique",
		"ai_providers_tenant_id_name_unique",
		"ai_models_uuid_unique",
		"ai_models_tenant_id_id_unique",
		"ai_models_tenant_id_ai_provider_id_model_slug_unique",
		"ai_profiles_uuid_unique",
		"ai_profiles_tenant_id_id_unique",
		"ai_profiles_tenant_id_name_unique",
		"agent_ai_configs_uuid_unique",
		"agent_ai_configs_agent_id_unique",
		"agent_ai_configs_tenant_id_agent_id_unique",
		"ai_turn_logs_uuid_unique",
	} {
		if def, ok := idxDefs[uniqueIdx]; !ok || !strings.Contains(def, "UNIQUE") {
			t.Fatalf("expected unique index %s, got %q", uniqueIdx, def)
		}
	}

	// Verify foreign-key definitions and actions in pg_constraint.
	fkRows, err := db.Select[struct {
		TableName   string `db:"table_name"`
		ConName     string `db:"conname"`
		ConfDelType string `db:"confdeltype"`
		ConDef      string `db:"condef"`
	}](ctx, `
		SELECT c.relname AS table_name, con.conname, con.confdeltype::text AS confdeltype, pg_get_constraintdef(con.oid) AS condef
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		WHERE con.contype = 'f'
		  AND con.conrelid IN (
			'public.inboxes'::regclass,
			'public.ai_providers'::regclass,
			'public.ai_models'::regclass,
			'public.ai_profiles'::regclass,
			'public.agent_ai_configs'::regclass,
			'public.ai_turn_logs'::regclass
		  )
	`)
	if err != nil {
		t.Fatalf("query foreign keys: %v", err)
	}
	fkByName := make(map[string]struct {
		delType string
		def     string
	}, len(fkRows))
	for _, r := range fkRows {
		fkByName[r.TableName+"."+r.ConName] = struct {
			delType string
			def     string
		}{delType: r.ConfDelType, def: r.ConDef}
	}

	expectedFKs := []struct {
		key         string
		wantDelType string // 'c' cascade, 'n' set null, 'a' no action
		wantSubstr  string
	}{
		{"inboxes.inboxes_default_ai_agent_id_foreign", "n", "FOREIGN KEY (default_ai_agent_id) REFERENCES agents(id) ON DELETE SET NULL"},
		{"ai_providers.ai_providers_tenant_id_foreign", "c", "FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE"},
		{"ai_models.ai_models_tenant_id_foreign", "c", "FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE"},
		{"ai_models.ai_models_tenant_provider_foreign", "c", "FOREIGN KEY (tenant_id, ai_provider_id) REFERENCES ai_providers(tenant_id, id) ON DELETE CASCADE"},
		{"ai_profiles.ai_profiles_tenant_id_foreign", "c", "FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE"},
		{"ai_profiles.ai_profiles_tenant_primary_model_foreign", "a", "FOREIGN KEY (tenant_id, primary_model_id) REFERENCES ai_models(tenant_id, id)"},
		{"ai_profiles.ai_profiles_tenant_decision_model_foreign", "a", "FOREIGN KEY (tenant_id, decision_model_id) REFERENCES ai_models(tenant_id, id)"},
		{"agent_ai_configs.agent_ai_configs_tenant_id_foreign", "c", "FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE"},
		{"agent_ai_configs.agent_ai_configs_tenant_agent_foreign", "c", "FOREIGN KEY (tenant_id, agent_id) REFERENCES agents(tenant_id, id) ON DELETE CASCADE"},
		{"agent_ai_configs.agent_ai_configs_tenant_profile_foreign", "a", "FOREIGN KEY (tenant_id, ai_profile_id) REFERENCES ai_profiles(tenant_id, id)"},
		{"ai_turn_logs.ai_turn_logs_tenant_id_foreign", "c", "FOREIGN KEY (tenant_id) REFERENCES tenants(id) ON DELETE CASCADE"},
		{"ai_turn_logs.ai_turn_logs_conversation_id_foreign", "c", "FOREIGN KEY (conversation_id) REFERENCES conversations(id) ON DELETE CASCADE"},
		{"ai_turn_logs.ai_turn_logs_trigger_message_id_foreign", "n", "FOREIGN KEY (trigger_message_id) REFERENCES messages(id) ON DELETE SET NULL"},
		{"ai_turn_logs.ai_turn_logs_response_message_id_foreign", "n", "FOREIGN KEY (response_message_id) REFERENCES messages(id) ON DELETE SET NULL"},
		{"ai_turn_logs.ai_turn_logs_tenant_agent_foreign", "n", "ON DELETE SET NULL (agent_id)"},
		{"ai_turn_logs.ai_turn_logs_tenant_profile_foreign", "n", "ON DELETE SET NULL (ai_profile_id)"},
		{"ai_turn_logs.ai_turn_logs_tenant_primary_model_foreign", "n", "ON DELETE SET NULL (primary_model_id)"},
		{"ai_turn_logs.ai_turn_logs_tenant_decision_model_foreign", "n", "ON DELETE SET NULL (decision_model_id)"},
	}
	for _, want := range expectedFKs {
		got, ok := fkByName[want.key]
		if !ok {
			t.Fatalf("missing foreign key %s", want.key)
		}
		if got.delType != want.wantDelType || !strings.Contains(got.def, want.wantSubstr) {
			t.Fatalf("foreign key %s = (delType=%q, def=%q), want (delType=%q, contains=%q)",
				want.key, got.delType, got.def, want.wantDelType, want.wantSubstr)
		}
	}

	// Step 9: Exercise runtime defaults, CHECK constraints, RLS isolation, and FK actions under krm_app.
	// Grant on pre-existing parent tables/sequences only (never on the 5 new AI tables/sequences)
	// so migration 000150's own krm_app grants are verified directly.
	if _, err := db.Exec(ctx, "GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE inboxes, agents, conversations, messages TO krm_app"); err != nil {
		t.Fatalf("grant parent table permissions to krm_app for FK action tests: %v", err)
	}
	if _, err := db.Exec(ctx, "GRANT USAGE ON SEQUENCE inboxes_id_seq, agents_id_seq, conversations_id_seq, messages_id_seq TO krm_app"); err != nil {
		t.Fatalf("grant parent sequence permissions to krm_app for FK action tests: %v", err)
	}

	var t1AIAgentID, t1ResponseMsgID int64
	var t1ProviderID, t1PrimaryModelID, t1DecisionModelID, t1ProfileID, t1TurnLogID int64
	var t2AIAgentID, t2ProviderID, t2ModelID int64

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t1.tenantID)); err != nil {
			return err
		}

		var err error
		t1AIAgentID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'ai', NULL, 'T1 AI Agent', TRUE, NOW(), NOW())
			RETURNING id
		`, t1.tenantID)
		if err != nil {
			return fmt.Errorf("insert t1 AI agent: %w", err)
		}

		// Verify inboxes default media_ingestion='store' and default_ai_agent_id FK.
		defaultInbox, err := db.SelectOne[struct {
			ID             int64  `db:"id"`
			MediaIngestion string `db:"media_ingestion"`
			DefaultAgentID *int64 `db:"default_ai_agent_id"`
		}](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, default_ai_agent_id, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'Default Media Inbox', 'email', 'enc', 'sec', ?, NOW(), NOW())
			RETURNING id, media_ingestion, default_ai_agent_id
		`, t1.tenantID, t1AIAgentID)
		if err != nil {
			return fmt.Errorf("insert default media inbox: %w", err)
		}
		if defaultInbox.MediaIngestion != models.InboxMediaIngestionStore || defaultInbox.DefaultAgentID == nil || *defaultInbox.DefaultAgentID != t1AIAgentID {
			return fmt.Errorf("unexpected default inbox values: %+v", defaultInbox)
		}

		// Verify conversations default ai_paused=false.
		step9ConvID, defaultConvPaused, err := func() (int64, bool, error) {
			row, err := db.SelectOne[struct {
				ID       int64 `db:"id"`
				AIPaused bool  `db:"ai_paused"`
			}](txCtx, `
				INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
				RETURNING id, ai_paused
			`, t1.tenantID, defaultInbox.ID, t1.contactID)
			return row.ID, row.AIPaused, err
		}()
		if err != nil {
			return fmt.Errorf("insert default conversation: %w", err)
		}
		if defaultConvPaused {
			return fmt.Errorf("expected conversations.ai_paused default false, got true")
		}

		// Verify ai_providers defaults.
		prov, err := db.SelectOne[struct {
			ID           int64  `db:"id"`
			Driver       string `db:"driver"`
			ExtraHeaders string `db:"extra_headers"`
			IsActive     bool   `db:"is_active"`
		}](txCtx, `
			INSERT INTO ai_providers (tenant_id, uuid, name, base_url)
			VALUES (?, gen_random_uuid(), 'OpenRouter', 'https://openrouter.ai/api/v1')
			RETURNING id, driver, extra_headers::text AS extra_headers, is_active
		`, t1.tenantID)
		if err != nil {
			return fmt.Errorf("insert t1 ai_provider: %w", err)
		}
		if prov.Driver != "openai_compatible" || prov.ExtraHeaders != "{}" || !prov.IsActive {
			return fmt.Errorf("unexpected ai_providers defaults: %+v", prov)
		}
		t1ProviderID = prov.ID

		// Verify ai_models defaults.
		prim, err := db.SelectOne[struct {
			ID             int64  `db:"id"`
			SupportsVision bool   `db:"supports_vision"`
			CreditTier     string `db:"credit_tier"`
			IsActive       bool   `db:"is_active"`
		}](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug)
			VALUES (?, gen_random_uuid(), ?, 'Primary Model', 'openai/gpt-4o')
			RETURNING id, supports_vision, credit_tier, is_active
		`, t1.tenantID, t1ProviderID)
		if err != nil {
			return fmt.Errorf("insert t1 primary model: %w", err)
		}
		if prim.SupportsVision || prim.CreditTier != "1x" || !prim.IsActive {
			return fmt.Errorf("unexpected ai_models defaults: %+v", prim)
		}
		t1PrimaryModelID = prim.ID

		t1DecisionModelID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug, credit_tier)
			VALUES (?, gen_random_uuid(), ?, 'Decision Model', 'openai/gpt-4o-mini', '5x')
			RETURNING id
		`, t1.tenantID, t1ProviderID)
		if err != nil {
			return fmt.Errorf("insert t1 decision model: %w", err)
		}

		// Verify ai_profiles defaults.
		prof, err := db.SelectOne[struct {
			ID                int64  `db:"id"`
			SystemPrompt      string `db:"system_prompt"`
			Guardrails        string `db:"guardrails"`
			JEVEnabled        bool   `db:"jev_enabled"`
			JEVFallbackAction string `db:"jev_fallback_action"`
			MediaPolicy       string `db:"media_policy"`
			CoalesceWindowMS  int    `db:"coalesce_window_ms"`
			HistoryLimit      int    `db:"history_limit"`
			IsActive          bool   `db:"is_active"`
		}](txCtx, `
			INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id)
			VALUES (?, gen_random_uuid(), 'Default Profile', ?)
			RETURNING id, system_prompt, guardrails::text AS guardrails, jev_enabled, jev_fallback_action, media_policy, coalesce_window_ms, history_limit, is_active
		`, t1.tenantID, t1PrimaryModelID)
		if err != nil {
			return fmt.Errorf("insert t1 default ai_profile: %w", err)
		}
		if prof.SystemPrompt != "" ||
			prof.Guardrails != "{}" ||
			prof.JEVEnabled ||
			prof.JEVFallbackAction != "handoff_human" ||
			prof.MediaPolicy != "handoff_human" ||
			prof.CoalesceWindowMS != 4000 ||
			prof.HistoryLimit != 20 ||
			!prof.IsActive {
			return fmt.Errorf("unexpected ai_profiles defaults: %+v", prof)
		}

		t1ProfileID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_profiles (tenant_id, uuid, name, system_prompt, jev_enabled, primary_model_id, decision_model_id)
			VALUES (?, gen_random_uuid(), 'JEV Profile', 'Be helpful', TRUE, ?, ?)
			RETURNING id
		`, t1.tenantID, t1PrimaryModelID, t1DecisionModelID)
		if err != nil {
			return fmt.Errorf("insert t1 JEV ai_profile: %w", err)
		}

		// Verify agent_ai_configs defaults.
		overrides, err := db.SelectOne[string](txCtx, `
			INSERT INTO agent_ai_configs (tenant_id, uuid, agent_id, ai_profile_id)
			VALUES (?, gen_random_uuid(), ?, ?)
			RETURNING overrides::text
		`, t1.tenantID, t1AIAgentID, t1ProfileID)
		if err != nil {
			return fmt.Errorf("insert t1 agent_ai_config: %w", err)
		}
		if overrides != "{}" {
			return fmt.Errorf("unexpected agent_ai_configs.overrides default: %q", overrides)
		}

		step9TriggerMsgID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', 'Step 9 trigger', 'sent', NOW(), NOW())
			RETURNING id
		`, t1.tenantID, step9ConvID)
		if err != nil {
			return fmt.Errorf("insert t1 trigger message: %w", err)
		}
		t1ResponseMsgID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, sender_agent_id, body, delivery_status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'outbound', 'agent', ?, 'AI reply', 'sent', NOW(), NOW())
			RETURNING id
		`, t1.tenantID, step9ConvID, t1AIAgentID)
		if err != nil {
			return fmt.Errorf("insert t1 response message: %w", err)
		}

		// Verify ai_turn_logs default retry_count=0.
		turnLog, err := db.SelectOne[struct {
			ID         int64 `db:"id"`
			RetryCount int   `db:"retry_count"`
		}](txCtx, `
			INSERT INTO ai_turn_logs (
				tenant_id, uuid, conversation_id, trigger_message_id, response_message_id,
				agent_id, ai_profile_id, primary_model_id, decision_model_id, outcome
			)
			VALUES (?, gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, 'sent')
			RETURNING id, retry_count
		`, t1.tenantID, step9ConvID, step9TriggerMsgID, t1ResponseMsgID, t1AIAgentID, t1ProfileID, t1PrimaryModelID, t1DecisionModelID)
		if err != nil {
			return fmt.Errorf("insert t1 ai_turn_log: %w", err)
		}
		if turnLog.RetryCount != 0 {
			return fmt.Errorf("unexpected ai_turn_logs.retry_count default: %d", turnLog.RetryCount)
		}
		t1TurnLogID = turnLog.ID

		// Verify ON DELETE NO ACTION blocks deleting referenced models/profile until dependents are removed.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, "DELETE FROM ai_profiles WHERE id = ?", t1ProfileID)
			return err
		}); err == nil {
			return fmt.Errorf("expected ON DELETE NO ACTION to block deleting ai_profile referenced by agent_ai_configs")
		}
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, "DELETE FROM ai_models WHERE id = ?", t1PrimaryModelID)
			return err
		}); err == nil {
			return fmt.Errorf("expected ON DELETE NO ACTION to block deleting primary ai_model referenced by ai_profiles")
		}
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, "DELETE FROM ai_models WHERE id = ?", t1DecisionModelID)
			return err
		}); err == nil {
			return fmt.Errorf("expected ON DELETE NO ACTION to block deleting decision ai_model referenced by ai_profiles")
		}

		// Delete messages first (releases messages.sender_agent_id FK) -> ai_turn_logs message FKs SET NULL.
		if _, err := db.Exec(txCtx, "DELETE FROM messages WHERE id IN (?, ?)", step9TriggerMsgID, t1ResponseMsgID); err != nil {
			return fmt.Errorf("delete messages: %w", err)
		}
		// Delete t1AIAgentID -> verifies:
		// 1) inboxes.default_ai_agent_id ON DELETE SET NULL
		// 2) agent_ai_configs ON DELETE CASCADE
		// 3) ai_turn_logs.(tenant_id, agent_id) ON DELETE SET NULL (agent_id) preserving tenant_id
		if _, err := db.Exec(txCtx, "DELETE FROM agents WHERE id = ?", t1AIAgentID); err != nil {
			return fmt.Errorf("delete t1 AI agent: %w", err)
		}
		gotDefaultAgentID, err := db.SelectOne[*int64](txCtx, "SELECT default_ai_agent_id FROM inboxes WHERE id = ?", defaultInbox.ID)
		if err != nil {
			return err
		}
		if gotDefaultAgentID != nil {
			return fmt.Errorf("expected inboxes.default_ai_agent_id=NULL after agent delete, got %d", *gotDefaultAgentID)
		}
		cfgCount, err := db.SelectOne[int64](txCtx, "SELECT COUNT(*) FROM agent_ai_configs WHERE agent_id = ?", t1AIAgentID)
		if err != nil {
			return err
		}
		if cfgCount != 0 {
			return fmt.Errorf("expected agent_ai_configs to cascade on agent delete, got %d", cfgCount)
		}
		// Now that agent_ai_configs cascaded, deleting ai_profiles succeeds and sets ai_turn_logs.ai_profile_id=NULL.
		if _, err := db.Exec(txCtx, "DELETE FROM ai_profiles WHERE id IN (?, ?)", prof.ID, t1ProfileID); err != nil {
			return fmt.Errorf("delete ai_profiles: %w", err)
		}
		// Now deleting ai_models succeeds and sets ai_turn_logs primary/decision model IDs to NULL.
		if _, err := db.Exec(txCtx, "DELETE FROM ai_models WHERE id IN (?, ?)", t1PrimaryModelID, t1DecisionModelID); err != nil {
			return fmt.Errorf("delete ai_models: %w", err)
		}

		logRow, err := db.SelectOne[struct {
			TenantID          int64  `db:"tenant_id"`
			TriggerMessageID  *int64 `db:"trigger_message_id"`
			ResponseMessageID *int64 `db:"response_message_id"`
			AgentID           *int64 `db:"agent_id"`
			AIProfileID       *int64 `db:"ai_profile_id"`
			PrimaryModelID    *int64 `db:"primary_model_id"`
			DecisionModelID   *int64 `db:"decision_model_id"`
		}](txCtx, `
			SELECT tenant_id, trigger_message_id, response_message_id, agent_id, ai_profile_id, primary_model_id, decision_model_id
			FROM ai_turn_logs
			WHERE id = ?
		`, t1TurnLogID)
		if err != nil {
			return fmt.Errorf("query ai_turn_logs after parent deletes: %w", err)
		}
		if logRow.TenantID != t1.tenantID ||
			logRow.TriggerMessageID != nil ||
			logRow.ResponseMessageID != nil ||
			logRow.AgentID != nil ||
			logRow.AIProfileID != nil ||
			logRow.PrimaryModelID != nil ||
			logRow.DecisionModelID != nil {
			return fmt.Errorf("unexpected ai_turn_log row after SET NULL deletes: %+v", logRow)
		}

		// Delete conversation -> ai_turn_logs ON DELETE CASCADE.
		if _, err := db.Exec(txCtx, "DELETE FROM conversations WHERE id = ?", step9ConvID); err != nil {
			return fmt.Errorf("delete conversation: %w", err)
		}
		logCount, err := db.SelectOne[int64](txCtx, "SELECT COUNT(*) FROM ai_turn_logs WHERE id = ?", t1TurnLogID)
		if err != nil {
			return err
		}
		if logCount != 0 {
			return fmt.Errorf("expected ai_turn_logs to cascade on conversation delete, got %d", logCount)
		}

		return nil
	}); err != nil {
		t.Fatalf("runtime defaults and FK actions check under krm_app failed: %v", err)
	}

	// Seed clean t1 & t2 records to test invalid CHECK constraints, cross-tenant composite FKs, and RLS isolation.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t1.tenantID)); err != nil {
			return err
		}
		var err error
		t1ProviderID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_providers (tenant_id, uuid, name, base_url)
			VALUES (?, gen_random_uuid(), 'T1 Provider', 'https://openrouter.ai/api/v1')
			RETURNING id
		`, t1.tenantID)
		if err != nil {
			return err
		}
		t1PrimaryModelID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug)
			VALUES (?, gen_random_uuid(), ?, 'T1 Model', 'openai/gpt-4o')
			RETURNING id
		`, t1.tenantID, t1ProviderID)
		if err != nil {
			return err
		}
		t1ProfileID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id)
			VALUES (?, gen_random_uuid(), 'T1 Profile', ?)
			RETURNING id
		`, t1.tenantID, t1PrimaryModelID)
		if err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t2.tenantID)); err != nil {
			return err
		}
		t2AIAgentID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'ai', NULL, 'T2 AI Agent', TRUE, NOW(), NOW())
			RETURNING id
		`, t2.tenantID)
		if err != nil {
			return err
		}
		t2ProviderID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_providers (tenant_id, uuid, name, base_url)
			VALUES (?, gen_random_uuid(), 'T2 Provider', 'https://openrouter.ai/api/v1')
			RETURNING id
		`, t2.tenantID)
		if err != nil {
			return err
		}
		t2ModelID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug)
			VALUES (?, gen_random_uuid(), ?, 'T2 Model', 'openai/gpt-4o')
			RETURNING id
		`, t2.tenantID, t2ProviderID)
		return err
	}); err != nil {
		t.Fatalf("seed records for constraint and RLS checks: %v", err)
	}

	invalidCases := []struct {
		name           string
		wantConstraint string
		query          string
		args           []any
	}{
		{
			name:           "inboxes invalid media_ingestion",
			wantConstraint: "inboxes_media_ingestion_check",
			query:          `INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, media_ingestion, created_at, updated_at) VALUES (?, gen_random_uuid(), 'Bad Media', 'email', 'enc', 'sec', 'archive', NOW(), NOW())`,
			args:           []any{t1.tenantID},
		},
		{
			name:           "ai_providers invalid driver",
			wantConstraint: "ai_providers_driver_check",
			query:          `INSERT INTO ai_providers (tenant_id, uuid, name, driver, base_url) VALUES (?, gen_random_uuid(), 'Bad', 'anthropic', 'https://example.com')`,
			args:           []any{t1.tenantID},
		},
		{
			name:           "ai_models invalid credit_tier",
			wantConstraint: "ai_models_credit_tier_check",
			query:          `INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug, credit_tier) VALUES (?, gen_random_uuid(), ?, 'Bad', 'bad/model', '10x')`,
			args:           []any{t1.tenantID, t1ProviderID},
		},
		{
			name:           "ai_profiles jev_enabled true with null decision_model_id",
			wantConstraint: "ai_profiles_jev_decision_model_check",
			query:          `INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id, decision_model_id, jev_enabled) VALUES (?, gen_random_uuid(), 'Bad JEV', ?, NULL, TRUE)`,
			args:           []any{t1.tenantID, t1PrimaryModelID},
		},
		{
			name:           "ai_profiles invalid jev_fallback_action",
			wantConstraint: "ai_profiles_jev_fallback_action_check",
			query:          `INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id, jev_fallback_action) VALUES (?, gen_random_uuid(), 'Bad Fallback', ?, 'reject')`,
			args:           []any{t1.tenantID, t1PrimaryModelID},
		},
		{
			name:           "ai_profiles invalid media_policy",
			wantConstraint: "ai_profiles_media_policy_check",
			query:          `INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id, media_policy) VALUES (?, gen_random_uuid(), 'Bad Media Policy', ?, 'drop')`,
			args:           []any{t1.tenantID, t1PrimaryModelID},
		},
		{
			name:           "ai_turn_logs invalid outcome",
			wantConstraint: "ai_turn_logs_outcome_check",
			query:          `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, outcome) VALUES (?, gen_random_uuid(), ?, 'unknown')`,
			args:           []any{t1.tenantID, t1.conversationID},
		},
		{
			name:           "ai_turn_logs invalid retry_count",
			wantConstraint: "ai_turn_logs_retry_count_check",
			query:          `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, outcome, retry_count) VALUES (?, gen_random_uuid(), ?, 'sent', 2)`,
			args:           []any{t1.tenantID, t1.conversationID},
		},
		{
			name:           "cross-tenant ai_models -> ai_providers FK rejected",
			wantConstraint: "ai_models_tenant_provider_foreign",
			query:          `INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug) VALUES (?, gen_random_uuid(), ?, 'Cross', 'cross/model')`,
			args:           []any{t1.tenantID, t2ProviderID},
		},
		{
			name:           "cross-tenant ai_profiles -> ai_models FK rejected",
			wantConstraint: "ai_profiles_tenant_primary_model_foreign",
			query:          `INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id) VALUES (?, gen_random_uuid(), 'Cross Profile', ?)`,
			args:           []any{t1.tenantID, t2ModelID},
		},
		{
			name:           "cross-tenant agent_ai_configs -> agents FK rejected",
			wantConstraint: "agent_ai_configs_tenant_agent_foreign",
			query:          `INSERT INTO agent_ai_configs (tenant_id, uuid, agent_id, ai_profile_id) VALUES (?, gen_random_uuid(), ?, ?)`,
			args:           []any{t1.tenantID, t2AIAgentID, t1ProfileID},
		},
	}

	for _, tc := range invalidCases {
		err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
				return err
			}
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t1.tenantID)); err != nil {
				return err
			}
			_, err := db.Exec(txCtx, tc.query, tc.args...)
			return err
		})
		if err == nil {
			t.Fatalf("%s: expected constraint %q error, got nil", tc.name, tc.wantConstraint)
		}
		if !strings.Contains(err.Error(), tc.wantConstraint) {
			t.Fatalf("%s: expected constraint %q in error, got: %v", tc.name, tc.wantConstraint, err)
		}
	}

	// Verify RLS isolation on the 5 AI tables under krm_app: tenant 2 sees zero tenant 1 rows.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t2.tenantID)); err != nil {
			return err
		}
		for _, table := range aiTables {
			cnt, err := db.SelectOne[int64](txCtx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE tenant_id = ?", table), t1.tenantID)
			if err != nil {
				return fmt.Errorf("select %s under t2: %w", table, err)
			}
			if cnt != 0 {
				return fmt.Errorf("expected 0 t1 rows visible in %s under t2, got %d", table, cnt)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("RLS cross-tenant read check failed: %v", err)
	}

	// Verify ai_models -> ai_providers ON DELETE CASCADE under krm_app.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t2.tenantID)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "DELETE FROM ai_providers WHERE id = ?", t2ProviderID); err != nil {
			return err
		}
		cnt, err := db.SelectOne[int64](txCtx, "SELECT COUNT(*) FROM ai_models WHERE id = ?", t2ModelID)
		if err != nil {
			return err
		}
		if cnt != 0 {
			return fmt.Errorf("expected ai_models to cascade on ai_provider delete, got %d", cnt)
		}
		return nil
	}); err != nil {
		t.Fatalf("ai_providers -> ai_models cascade check failed: %v", err)
	}
}

func bootKnowledgeMigrationEphemeralApp(t *testing.T, dbURL string) *laraveltest.Client {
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

func assertKnowledgeBaseSchemaAndExtensionInheritance(t *testing.T, ctx context.Context) {
	t.Helper()

	extRow, err := db.SelectOne[struct {
		ExtName   string `db:"extname"`
		Namespace string `db:"nspname"`
	}](ctx, `
		SELECT e.extname, n.nspname
		FROM pg_extension e
		JOIN pg_namespace n ON n.oid = e.extnamespace
		WHERE e.extname = 'vector'
	`)
	if err != nil {
		t.Fatalf("query pgvector extension: %v", err)
	}
	if extRow.ExtName != "vector" || extRow.Namespace != "public" {
		t.Fatalf("unexpected pgvector extension metadata: %+v", extRow)
	}

	type colMeta struct {
		TableName     string  `db:"table_name"`
		ColumnName    string  `db:"column_name"`
		DataType      string  `db:"data_type"`
		UdtName       string  `db:"udt_name"`
		IsNullable    string  `db:"is_nullable"`
		IsIdentity    string  `db:"is_identity"`
		IsGenerated   string  `db:"is_generated"`
		ColumnDefault *string `db:"column_default"`
	}
	rows, err := db.Select[colMeta](ctx, `
		SELECT table_name, column_name, data_type, udt_name, is_nullable, is_identity, is_generated, column_default
		FROM information_schema.columns
		WHERE table_schema = 'public'
		  AND table_name IN (
			'knowledge_collections',
			'knowledge_items',
			'knowledge_chunks',
			'ai_profile_knowledge_collections',
			'ai_models',
			'ai_turn_logs'
		  )
		ORDER BY table_name, ordinal_position
	`)
	if err != nil {
		t.Fatalf("query knowledge migration columns: %v", err)
	}
	cols := make(map[string]colMeta, len(rows))
	for _, r := range rows {
		cols[r.TableName+"."+r.ColumnName] = r
	}

	if _, hasUpdatedAt := cols["knowledge_chunks.updated_at"]; hasUpdatedAt {
		t.Fatal("knowledge_chunks must omit updated_at")
	}
	if _, hasUpdatedAt := cols["ai_turn_logs.updated_at"]; hasUpdatedAt {
		t.Fatal("ai_turn_logs must omit updated_at")
	}

	expectedCols := []struct {
		key             string
		dataType        string
		isNullable      string
		isIdentity      string
		isGenerated     string
		defaultContains string
	}{
		{"knowledge_collections.id", "bigint", "NO", "YES", "NEVER", ""},
		{"knowledge_collections.tenant_id", "bigint", "NO", "NO", "NEVER", ""},
		{"knowledge_collections.uuid", "uuid", "NO", "NO", "NEVER", ""},
		{"knowledge_collections.name", "text", "NO", "NO", "NEVER", ""},
		{"knowledge_collections.slug", "text", "NO", "NO", "NEVER", ""},
		{"knowledge_collections.kind", "text", "NO", "NO", "NEVER", "business_snippets"},
		{"knowledge_collections.visibility", "text", "NO", "NO", "NEVER", "ai_only"},
		{"knowledge_collections.embedding_model_id", "bigint", "YES", "NO", "NEVER", ""},
		{"knowledge_collections.is_active", "boolean", "NO", "NO", "NEVER", "true"},
		{"knowledge_items.id", "bigint", "NO", "YES", "NEVER", ""},
		{"knowledge_items.tenant_id", "bigint", "NO", "NO", "NEVER", ""},
		{"knowledge_items.uuid", "uuid", "NO", "NO", "NEVER", ""},
		{"knowledge_items.collection_id", "bigint", "NO", "NO", "NEVER", ""},
		{"knowledge_items.slug", "text", "NO", "NO", "NEVER", ""},
		{"knowledge_items.title", "text", "NO", "NO", "NEVER", ""},
		{"knowledge_items.content", "text", "NO", "NO", "NEVER", ""},
		{"knowledge_items.injection_mode", "text", "NO", "NO", "NEVER", "on_demand"},
		{"knowledge_items.priority", "integer", "NO", "NO", "NEVER", "100"},
		{"knowledge_items.content_hash", "text", "NO", "NO", "NEVER", ""},
		{"knowledge_items.index_status", "text", "NO", "NO", "NEVER", "pending"},
		{"knowledge_items.last_error", "text", "YES", "NO", "NEVER", ""},
		{"knowledge_items.is_active", "boolean", "NO", "NO", "NEVER", "true"},
		{"knowledge_items.metadata", "jsonb", "NO", "NO", "NEVER", "{}"},
		{"knowledge_chunks.id", "bigint", "NO", "YES", "NEVER", ""},
		{"knowledge_chunks.tenant_id", "bigint", "NO", "NO", "NEVER", ""},
		{"knowledge_chunks.uuid", "uuid", "NO", "NO", "NEVER", ""},
		{"knowledge_chunks.item_id", "bigint", "NO", "NO", "NEVER", ""},
		{"knowledge_chunks.chunk_index", "integer", "NO", "NO", "NEVER", ""},
		{"knowledge_chunks.content", "text", "NO", "NO", "NEVER", ""},
		{"knowledge_chunks.embedding", "USER-DEFINED", "NO", "NO", "NEVER", ""},
		{"knowledge_chunks.tsv", "tsvector", "YES", "NO", "ALWAYS", ""},
		{"knowledge_chunks.embedding_model", "text", "NO", "NO", "NEVER", ""},
		{"ai_profile_knowledge_collections.id", "bigint", "NO", "YES", "NEVER", ""},
		{"ai_profile_knowledge_collections.tenant_id", "bigint", "NO", "NO", "NEVER", ""},
		{"ai_profile_knowledge_collections.ai_profile_id", "bigint", "NO", "NO", "NEVER", ""},
		{"ai_profile_knowledge_collections.collection_id", "bigint", "NO", "NO", "NEVER", ""},
		{"ai_profile_knowledge_collections.priority", "integer", "NO", "NO", "NEVER", "100"},
		{"ai_profile_knowledge_collections.max_chunks", "integer", "NO", "NO", "NEVER", "4"},
		{"ai_models.model_kind", "text", "NO", "NO", "NEVER", "chat"},
		{"ai_models.embedding_dimensions", "integer", "YES", "NO", "NEVER", ""},
		{"ai_turn_logs.embedding_prompt_tokens", "integer", "NO", "NO", "NEVER", "0"},
		{"ai_turn_logs.embedding_latency_ms", "integer", "NO", "NO", "NEVER", "0"},
		{"ai_turn_logs.retrieval_latency_ms", "integer", "NO", "NO", "NEVER", "0"},
		{"ai_turn_logs.retrieval_mode", "text", "YES", "NO", "NEVER", ""},
		{"ai_turn_logs.retrieved_chunks", "jsonb", "NO", "NO", "NEVER", "[]"},
	}

	for _, want := range expectedCols {
		got, ok := cols[want.key]
		if !ok {
			t.Fatalf("missing column %s", want.key)
		}
		if got.DataType != want.dataType || got.IsNullable != want.isNullable ||
			got.IsIdentity != want.isIdentity || got.IsGenerated != want.isGenerated {
			t.Fatalf("column %s = %+v, want type=%s nullable=%s identity=%s generated=%s",
				want.key, got, want.dataType, want.isNullable, want.isIdentity, want.isGenerated)
		}
		if want.defaultContains != "" {
			if got.ColumnDefault == nil || !strings.Contains(*got.ColumnDefault, want.defaultContains) {
				t.Fatalf("column %s default = %v, want substring %q", want.key, got.ColumnDefault, want.defaultContains)
			}
		}
	}

	embType, err := db.SelectOne[string](ctx, `
		SELECT format_type(a.atttypid, a.atttypmod)
		FROM pg_attribute a
		WHERE a.attrelid = 'public.knowledge_chunks'::regclass AND a.attname = 'embedding'
	`)
	if err != nil || embType != "vector(1536)" {
		t.Fatalf("knowledge_chunks.embedding type = %q (err=%v), want vector(1536)", embType, err)
	}

	genExpr, err := db.SelectOne[string](ctx, `
		SELECT pg_get_expr(d.adbin, d.adrelid)
		FROM pg_attrdef d
		JOIN pg_attribute a ON a.attrelid = d.adrelid AND a.attnum = d.adnum
		WHERE d.adrelid = 'public.knowledge_chunks'::regclass AND a.attname = 'tsv'
	`)
	if err != nil || !strings.Contains(genExpr, "to_tsvector('spanish'::regconfig, content)") {
		t.Fatalf("knowledge_chunks.tsv generation expr = %q (err=%v)", genExpr, err)
	}

	checkRows, err := db.Select[struct {
		TableName string `db:"table_name"`
		ConName   string `db:"conname"`
		ConDef    string `db:"condef"`
	}](ctx, `
		SELECT c.relname AS table_name, con.conname, pg_get_constraintdef(con.oid) AS condef
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		WHERE con.contype = 'c'
		  AND c.relname IN (
			'knowledge_collections',
			'knowledge_items',
			'knowledge_chunks',
			'ai_profile_knowledge_collections',
			'ai_models',
			'ai_turn_logs'
		  )
	`)
	if err != nil {
		t.Fatalf("query knowledge check constraints: %v", err)
	}
	checks := make(map[string]string, len(checkRows))
	for _, r := range checkRows {
		checks[r.TableName+"."+r.ConName] = r.ConDef
	}
	expectedChecks := map[string][]string{
		"knowledge_collections.knowledge_collections_kind_check":                             {"business_snippets"},
		"knowledge_collections.knowledge_collections_visibility_check":                       {"ai_only"},
		"knowledge_items.knowledge_items_injection_mode_check":                               {"always_include", "on_demand"},
		"knowledge_items.knowledge_items_index_status_check":                                 {"pending", "ready", "failed"},
		"knowledge_chunks.knowledge_chunks_chunk_index_check":                                {"chunk_index >= 0"},
		"ai_profile_knowledge_collections.ai_profile_knowledge_collections_max_chunks_check": {"max_chunks >= 1", "max_chunks <= 20"},
		"ai_models.ai_models_model_kind_check":                                               {"chat", "embedding"},
		"ai_models.ai_models_embedding_dimensions_check":                                     {"4096"},
		"ai_models.ai_models_kind_dimensions_check":                                          {"model_kind", "embedding_dimensions"},
		"ai_turn_logs.ai_turn_logs_embedding_prompt_tokens_check":                            {"embedding_prompt_tokens >= 0"},
		"ai_turn_logs.ai_turn_logs_embedding_latency_ms_check":                               {"embedding_latency_ms >= 0"},
		"ai_turn_logs.ai_turn_logs_retrieval_latency_ms_check":                               {"retrieval_latency_ms >= 0"},
		"ai_turn_logs.ai_turn_logs_retrieval_mode_check":                                     {"none", "always_only", "hybrid", "lexical_fallback"},
	}
	for key, tokens := range expectedChecks {
		def, ok := checks[key]
		if !ok {
			t.Fatalf("missing check constraint %s (have: %v)", key, checks)
		}
		for _, tok := range tokens {
			if !strings.Contains(def, tok) {
				t.Fatalf("check constraint %s missing %q: %s", key, tok, def)
			}
		}
	}

	idxRows, err := db.Select[struct {
		TableName string `db:"tablename"`
		IndexName string `db:"indexname"`
		IndexDef  string `db:"indexdef"`
	}](ctx, `
		SELECT tablename, indexname, indexdef
		FROM pg_indexes
		WHERE schemaname = 'public'
		  AND tablename IN (
			'knowledge_collections',
			'knowledge_items',
			'knowledge_chunks',
			'ai_profile_knowledge_collections',
			'ai_models'
		  )
	`)
	if err != nil {
		t.Fatalf("query knowledge indexes: %v", err)
	}
	idxByName := make(map[string]string, len(idxRows))
	for _, r := range idxRows {
		idxByName[r.IndexName] = r.IndexDef
		if r.TableName == "knowledge_chunks" && strings.Contains(strings.ToLower(r.IndexDef), "hnsw") {
			t.Fatalf("unexpected HNSW index on knowledge_chunks: %s (%s)", r.IndexName, r.IndexDef)
		}
	}
	expectedIndexes := map[string]string{
		"knowledge_collections_tenant_id_is_active_kind_index":           "(tenant_id, is_active, kind)",
		"knowledge_items_tenant_collection_retrieval_index":              "(tenant_id, collection_id, is_active, injection_mode, index_status, priority)",
		"knowledge_chunks_tenant_id_item_id_index":                       "(tenant_id, item_id)",
		"knowledge_chunks_tsv_gin_index":                                 "USING gin (tsv)",
		"ai_profile_knowledge_collections_tenant_profile_priority_index": "(tenant_id, ai_profile_id, priority)",
		"ai_models_tenant_id_model_kind_is_active_index":                 "(tenant_id, model_kind, is_active)",
	}
	for name, substr := range expectedIndexes {
		def, ok := idxByName[name]
		if !ok {
			t.Fatalf("missing index %s", name)
		}
		if !strings.Contains(def, substr) {
			t.Fatalf("index %s definition %q missing %q", name, def, substr)
		}
	}

	if err := assertAIRLSForced(ctx,
		"knowledge_collections",
		"knowledge_items",
		"knowledge_chunks",
		"ai_profile_knowledge_collections",
	); err != nil {
		t.Fatalf("knowledge FORCE RLS check failed: %v", err)
	}

	// Verify krm_app inherits pgvector types/operators and generated Spanish tsvector functions.
	vecLit := makeKnowledgeZeroVectorLiteral()
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return fmt.Errorf("set local role krm_app: %w", err)
		}
		dist, err := db.SelectOne[float64](txCtx, "SELECT (?::vector(1536) <=> ?::vector(1536))::double precision", vecLit, vecLit)
		if err != nil {
			return fmt.Errorf("krm_app pgvector operator failed: %w", err)
		}
		if dist != 0 {
			return fmt.Errorf("expected zero cosine distance, got %v", dist)
		}
		tsvMatch, err := db.SelectOne[bool](txCtx, "SELECT to_tsvector('spanish', 'Atendiendo envíos internacionales') @@ plainto_tsquery('spanish', 'atender envío')")
		if err != nil || !tsvMatch {
			return fmt.Errorf("krm_app spanish tsvector check failed (match=%t, err=%v)", tsvMatch, err)
		}
		return nil
	}); err != nil {
		t.Fatalf("extension inheritance check under krm_app failed: %v", err)
	}
}

func makeKnowledgeZeroVectorLiteral() string {
	parts := make([]string, models.KnowledgeChunkEmbeddingDimensions)
	for i := range parts {
		parts[i] = "0"
	}
	parts[0] = "1"
	return "[" + strings.Join(parts, ",") + "]"
}

func TestKnowledgeBaseMigrationFreshHeadAndExtensionGuards(t *testing.T) {
	adminURL := resolveAIMigrationsTestAdminURL(t)

	allMigrations, err := laravel.Migrations(bootstrap.Options())
	if err != nil {
		t.Fatalf("collect registered migrations: %v", err)
	}

	var knowledgeMigrationRun func(context.Context) error
	for _, m := range migrations.All {
		if m.Name == knowledgeBaseMigrationName {
			knowledgeMigrationRun = m.Run
			break
		}
	}
	if knowledgeMigrationRun == nil {
		t.Fatalf("migration %q not registered in migrations.All", knowledgeBaseMigrationName)
	}

	t.Run("fresh PostgreSQL database applies full migration head cleanly", func(t *testing.T) {
		freshURL := createDisposableAIMigrationsDB(t, adminURL)
		client := bootKnowledgeMigrationEphemeralApp(t, freshURL)
		ctx := client.Context()

		ran, err := (db.Migrator{DB: db.From(ctx), Migrations: allMigrations}).Migrate(ctx)
		if err != nil {
			t.Fatalf("migrate fresh DB: %v", err)
		}
		if ran == 0 {
			t.Fatal("expected migrations to apply on fresh DB")
		}

		ranAgain, err := (db.Migrator{DB: db.From(ctx), Migrations: allMigrations}).Migrate(ctx)
		if err != nil || ranAgain != 0 {
			t.Fatalf("expected 0 pending migrations on re-run, got ran=%d err=%v", ranAgain, err)
		}

		assertKnowledgeBaseSchemaAndExtensionInheritance(t, ctx)
	})

	t.Run("existing 000160 head upgrades to 000170 and backfills existing AI rows", func(t *testing.T) {
		headURL := createDisposableAIMigrationsDB(t, adminURL)
		client := bootKnowledgeMigrationEphemeralApp(t, headURL)
		ctx := client.Context()

		var upToHead []db.Migration
		var upToKnowledge []db.Migration
		for _, m := range allMigrations {
			if m.Name <= compositeFKHeadMigrationName {
				upToHead = append(upToHead, m)
			}
			if m.Name <= knowledgeBaseMigrationName {
				upToKnowledge = append(upToKnowledge, m)
			}
		}

		if _, err := (db.Migrator{DB: db.From(ctx), Migrations: upToHead}).Migrate(ctx); err != nil {
			t.Fatalf("migrate up to 000160 head: %v", err)
		}

		// Seed existing AI rows at 000160 before applying 000170.
		if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
			t.Fatalf("relax tenants force rls: %v", err)
		}
		tenantID, err := db.SelectOne[int64](ctx, `
			INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
			VALUES (gen_random_uuid(), 'Head Upgrade Tenant', 'head-upgrade-tenant', '#111111', '#222222', TRUE, NOW(), NOW())
			RETURNING id
		`)
		if err != nil {
			t.Fatalf("insert head tenant: %v", err)
		}
		if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
			t.Fatalf("restore tenants force rls: %v", err)
		}

		var existingModelID, existingTurnLogID int64
		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
				return err
			}
			provID, err := db.SelectOne[int64](txCtx, `
				INSERT INTO ai_providers (tenant_id, uuid, name, base_url)
				VALUES (?, gen_random_uuid(), 'Head Provider', 'https://openrouter.ai/api/v1')
				RETURNING id
			`, tenantID)
			if err != nil {
				return err
			}
			existingModelID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug)
				VALUES (?, gen_random_uuid(), ?, 'Head Chat Model', 'openai/gpt-4o-mini')
				RETURNING id
			`, tenantID, provID)
			if err != nil {
				return err
			}
			inboxID, err := db.SelectOne[int64](txCtx, `
				INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
				VALUES (?, gen_random_uuid(), 'Head Inbox', 'whatsapp', 'enc', 'sec', NOW(), NOW())
				RETURNING id
			`, tenantID)
			if err != nil {
				return err
			}
			contactID, err := db.SelectOne[int64](txCtx, `
				INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
				VALUES (?, gen_random_uuid(), 'Head Contact', NOW(), NOW())
				RETURNING id
			`, tenantID)
			if err != nil {
				return err
			}
			convID, err := db.SelectOne[int64](txCtx, `
				INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
				RETURNING id
			`, tenantID, inboxID, contactID)
			if err != nil {
				return err
			}
			existingTurnLogID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, outcome)
				VALUES (?, gen_random_uuid(), ?, 'sent')
				RETURNING id
			`, tenantID, convID)
			return err
		}); err != nil {
			t.Fatalf("seed pre-000170 AI rows: %v", err)
		}

		var applied []string
		ran, err := (db.Migrator{
			DB:         db.From(ctx),
			Migrations: upToKnowledge,
			Starting:   func(name string) { applied = append(applied, name) },
		}).Migrate(ctx)
		if err != nil {
			t.Fatalf("apply 000170 on top of 000160: %v", err)
		}
		if ran != 1 || !slices.Equal(applied, []string{knowledgeBaseMigrationName}) {
			t.Fatalf("applied = (ran=%d, names=%v), want (1, [%s])", ran, applied, knowledgeBaseMigrationName)
		}

		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
				return err
			}
			modelRow, err := db.SelectOne[struct {
				ModelKind           string `db:"model_kind"`
				EmbeddingDimensions *int   `db:"embedding_dimensions"`
			}](txCtx, "SELECT model_kind, embedding_dimensions FROM ai_models WHERE id = ?", existingModelID)
			if err != nil {
				return err
			}
			if modelRow.ModelKind != "chat" || modelRow.EmbeddingDimensions != nil {
				return fmt.Errorf("unexpected backfilled ai_model row: %+v", modelRow)
			}

			logRow, err := db.SelectOne[struct {
				EmbeddingPromptTokens int     `db:"embedding_prompt_tokens"`
				EmbeddingLatencyMS    int     `db:"embedding_latency_ms"`
				RetrievalLatencyMS    int     `db:"retrieval_latency_ms"`
				RetrievalMode         *string `db:"retrieval_mode"`
				RetrievedChunks       string  `db:"retrieved_chunks"`
			}](txCtx, `
				SELECT embedding_prompt_tokens, embedding_latency_ms, retrieval_latency_ms, retrieval_mode, retrieved_chunks::text AS retrieved_chunks
				FROM ai_turn_logs
				WHERE id = ?
			`, existingTurnLogID)
			if err != nil {
				return err
			}
			if logRow.EmbeddingPromptTokens != 0 || logRow.EmbeddingLatencyMS != 0 ||
				logRow.RetrievalLatencyMS != 0 || logRow.RetrievalMode != nil ||
				logRow.RetrievedChunks != "[]" {
				return fmt.Errorf("unexpected backfilled ai_turn_logs row: %+v", logRow)
			}
			return nil
		}); err != nil {
			t.Fatalf("verify backfilled 000160 rows: %v", err)
		}

		assertKnowledgeBaseSchemaAndExtensionInheritance(t, ctx)
	})

	t.Run("extension-guard paths: privileged, preinstalled, and unprivileged missing", func(t *testing.T) {
		guardURL := createDisposableAIMigrationsDB(t, adminURL)
		client := bootKnowledgeMigrationEphemeralApp(t, guardURL)
		ctx := client.Context()

		var upToHead []db.Migration
		var upToKnowledge []db.Migration
		for _, m := range allMigrations {
			if m.Name <= compositeFKHeadMigrationName {
				upToHead = append(upToHead, m)
			}
			if m.Name <= knowledgeBaseMigrationName {
				upToKnowledge = append(upToKnowledge, m)
			}
		}
		if _, err := (db.Migrator{DB: db.From(ctx), Migrations: upToHead}).Migrate(ctx); err != nil {
			t.Fatalf("migrate up to 000160: %v", err)
		}

		// Drop vector extension so the unprivileged and privileged guard branches execute from a clean state.
		if _, err := db.Exec(ctx, "DROP EXTENSION IF EXISTS vector CASCADE"); err != nil {
			t.Fatalf("drop vector extension: %v", err)
		}

		// 1. Unprivileged path without preinstalled vector extension must fail clearly at statement 0.
		unprivErr := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
				return err
			}
			return knowledgeMigrationRun(txCtx)
		})
		if unprivErr == nil {
			t.Fatal("expected unprivileged migration run without pgvector extension to fail")
		}
		if !strings.Contains(unprivErr.Error(), `pgvector extension "vector" is not installed`) {
			t.Fatalf("expected explicit pgvector guard error for unprivileged role, got: %v", unprivErr)
		}

		// 2. Privileged path installs vector extension and completes 000170 cleanly.
		ran, err := (db.Migrator{DB: db.From(ctx), Migrations: upToKnowledge}).Migrate(ctx)
		if err != nil {
			t.Fatalf("privileged migration run failed: %v", err)
		}
		if ran != 1 {
			t.Fatalf("expected 1 migration applied on privileged path, got %d", ran)
		}
		assertKnowledgeBaseSchemaAndExtensionInheritance(t, ctx)

		// 3. Preinstalled path: under unprivileged role krm_app, the extension guard DO block passes without error.
		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
				return err
			}
			_, err := db.Exec(txCtx, `DO $$
			BEGIN
				IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector') THEN
					IF current_setting('is_superuser') = 'on' THEN
						CREATE EXTENSION IF NOT EXISTS vector;
					ELSE
						RAISE EXCEPTION 'pgvector extension "vector" is not installed';
					END IF;
				END IF;
			END
			$$;`)
			return err
		}); err != nil {
			t.Fatalf("preinstalled extension guard under unprivileged krm_app failed: %v", err)
		}
	})
}

func TestAIModelsTimeoutMSCheckMigrationAndIdempotence(t *testing.T) {
	adminURL := resolveAIMigrationsTestAdminURL(t)
	dbURL := createDisposableAIMigrationsDB(t, adminURL)
	client := bootKnowledgeMigrationEphemeralApp(t, dbURL)
	ctx := client.Context()

	allMigrations, err := laravel.Migrations(bootstrap.Options())
	if err != nil {
		t.Fatalf("collect registered migrations: %v", err)
	}

	var timeoutMSCheckRun func(context.Context) error
	for _, m := range migrations.All {
		if m.Name == aiModelsTimeoutCheckMigrationName {
			timeoutMSCheckRun = m.Run
			break
		}
	}
	if timeoutMSCheckRun == nil {
		t.Fatalf("migration %q not registered in migrations.All", aiModelsTimeoutCheckMigrationName)
	}

	var upTo000180 []db.Migration
	var saw000180 bool
	for _, m := range allMigrations {
		if m.Name <= aiModelsTimeoutCheckMigrationName {
			upTo000180 = append(upTo000180, m)
		}
		if m.Name == aiModelsTimeoutCheckMigrationName {
			saw000180 = true
		}
	}
	if !saw000180 {
		t.Fatalf("migration %q not returned by laravel.Migrations", aiModelsTimeoutCheckMigrationName)
	}

	if _, err := (db.Migrator{DB: db.From(ctx), Migrations: upTo000180}).Migrate(ctx); err != nil {
		t.Fatalf("migrate up to %s: %v", aiModelsTimeoutCheckMigrationName, err)
	}

	assertSingleTimeoutMSConstraint := func(stage string) {
		t.Helper()

		rows, err := db.Select[struct {
			ConName string `db:"conname"`
			ConType string `db:"contype"`
			Def     string `db:"def"`
		}](ctx, `
			SELECT conname, contype::text AS contype, pg_get_constraintdef(oid) AS def
			FROM pg_constraint
			WHERE conrelid = 'public.ai_models'::regclass
			  AND conname = 'ai_models_timeout_ms_positive_check'
		`)
		if err != nil {
			t.Fatalf("%s: query pg_constraint on ai_models: %v", stage, err)
		}
		if len(rows) != 1 {
			t.Fatalf("%s: expected 1 ai_models_timeout_ms_positive_check constraint, got %d (%+v)", stage, len(rows), rows)
		}
		if rows[0].ConType != "c" {
			t.Fatalf("%s: expected check constraint (contype='c'), got %q", stage, rows[0].ConType)
		}
		if !strings.Contains(rows[0].Def, "timeout_ms IS NULL") || !strings.Contains(rows[0].Def, "timeout_ms > 0") {
			t.Fatalf("%s: unexpected constraint definition %q", stage, rows[0].Def)
		}
	}

	assertSingleTimeoutMSConstraint("after initial migration")

	// Seed a tenant, provider, and ai_model row to verify valid and invalid timeout_ms updates.
	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Timeout Check Tenant', 'timeout-check-tenant', '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert tenant: %v", err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	var modelID int64
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
			return err
		}
		providerID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO ai_providers (tenant_id, uuid, name, base_url)
			VALUES (?, gen_random_uuid(), 'Timeout Provider', 'https://openrouter.ai/api/v1')
			RETURNING id
		`, tenantID)
		if err != nil {
			return err
		}
		modelID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug)
			VALUES (?, gen_random_uuid(), ?, 'Timeout Model', 'openai/gpt-4o-mini')
			RETURNING id
		`, tenantID, providerID)
		return err
	}); err != nil {
		t.Fatalf("seed ai_provider and ai_model: %v", err)
	}

	updateTimeoutMS := func(val *int) error {
		return db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
				return err
			}
			_, err := db.Exec(txCtx, "UPDATE ai_models SET timeout_ms = ? WHERE id = ?", val, modelID)
			return err
		})
	}

	// Valid values: NULL and positive integer (e.g. 5000) succeed.
	if err := updateTimeoutMS(nil); err != nil {
		t.Fatalf("expected UPDATE ai_models SET timeout_ms = NULL to succeed, got: %v", err)
	}
	validTimeout := 5000
	if err := updateTimeoutMS(&validTimeout); err != nil {
		t.Fatalf("expected UPDATE ai_models SET timeout_ms = 5000 to succeed, got: %v", err)
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
			return err
		}
		got, err := db.SelectOne[*int](txCtx, "SELECT timeout_ms FROM ai_models WHERE id = ?", modelID)
		if err != nil {
			return err
		}
		if got == nil || *got != validTimeout {
			return fmt.Errorf("expected persisted timeout_ms = %d, got %v", validTimeout, got)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify persisted valid timeout_ms: %v", err)
	}

	// Invalid values: 0 and -1 must fail with SQLSTATE 23514 on ai_models_timeout_ms_positive_check.
	for _, invalid := range []int{0, -1} {
		v := invalid
		err := updateTimeoutMS(&v)
		if err == nil {
			t.Fatalf("expected UPDATE ai_models SET timeout_ms = %d to fail with SQLSTATE 23514, got nil", invalid)
		}
		msg := err.Error()
		if strings.Contains(msg, "SQLSTATE 25P02") {
			t.Fatalf("unexpected SQLSTATE 25P02 for timeout_ms = %d: %v", invalid, err)
		}
		if !strings.Contains(msg, "SQLSTATE 23514") || !strings.Contains(msg, "ai_models_timeout_ms_positive_check") {
			t.Fatalf("expected SQLSTATE 23514 on ai_models_timeout_ms_positive_check for timeout_ms = %d, got: %v", invalid, err)
		}
	}

	// Running the 000180 migration function a second time must be idempotent and keep the single constraint.
	if err := timeoutMSCheckRun(ctx); err != nil {
		t.Fatalf("re-run %s migration function: %v", aiModelsTimeoutCheckMigrationName, err)
	}
	assertSingleTimeoutMSConstraint("after idempotent re-run")
}
