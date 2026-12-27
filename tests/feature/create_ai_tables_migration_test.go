package feature_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/database/migrations"
	"app/tests"
)

type aiTestTenantFixtures struct {
	tenantID       int64
	agentID        int64
	inboxID        int64
	contactID      int64
	conversationID int64
	triggerMsgID   int64
	responseMsgID  int64
}

func seedAITestTenantFixtures(t *testing.T, ctx context.Context, suffix string) aiTestTenantFixtures {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, "AI Tenant "+suffix, "ai-tenant-"+suffix)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", suffix, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	var fix aiTestTenantFixtures
	fix.tenantID = tenantID

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
			return err
		}
		fix.agentID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'ai', NULL, ?, TRUE, NOW(), NOW())
			RETURNING id
		`, tenantID, "AI Agent "+suffix)
		if err != nil {
			return err
		}
		fix.inboxID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'whatsapp', 'enc', 'sec', NOW(), NOW())
			RETURNING id
		`, tenantID, "AI Inbox "+suffix)
		if err != nil {
			return err
		}
		fix.contactID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, NOW(), NOW())
			RETURNING id
		`, tenantID, "AI Contact "+suffix)
		if err != nil {
			return err
		}
		fix.conversationID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
			RETURNING id
		`, tenantID, fix.inboxID, fix.contactID)
		if err != nil {
			return err
		}
		fix.triggerMsgID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', 'Hello AI', 'sent', NOW(), NOW())
			RETURNING id
		`, tenantID, fix.conversationID)
		if err != nil {
			return err
		}
		fix.responseMsgID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, sender_agent_id, body, delivery_status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'outbound', 'agent', ?, 'Hi there!', 'sent', NOW(), NOW())
			RETURNING id
		`, tenantID, fix.conversationID, fix.agentID)
		return err
	}); err != nil {
		t.Fatalf("seed AI parent fixtures %s: %v", suffix, err)
	}

	return fix
}

func TestCreateAITablesMigrationSchemaConstraintsAndRLS(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	registered := false
	for _, m := range migrations.All {
		if m.Name == "2024_01_01_000150_create_ai_tables" {
			registered = true
			break
		}
	}
	if !registered {
		t.Fatalf("migration 2024_01_01_000150_create_ai_tables not registered in migrations.All")
	}

	type columnInfo struct {
		ColumnName    string  `db:"column_name"`
		DataType      string  `db:"data_type"`
		IsNullable    string  `db:"is_nullable"`
		IsIdentity    string  `db:"is_identity"`
		ColumnDefault *string `db:"column_default"`
	}

	loadColumns := func(table string) map[string]columnInfo {
		t.Helper()
		cols, err := db.Select[columnInfo](ctx, `
			SELECT column_name, data_type, is_nullable, is_identity, column_default
			FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = ?
			ORDER BY ordinal_position
		`, table)
		if err != nil {
			t.Fatalf("query columns for %s: %v", table, err)
		}
		m := make(map[string]columnInfo, len(cols))
		for _, c := range cols {
			m[c.ColumnName] = c
		}
		return m
	}

	type colSpec struct {
		dataType   string
		isNullable string
	}

	verifyTableCols := func(table string, want map[string]colSpec, expectUpdatedAt bool) map[string]columnInfo {
		t.Helper()
		got := loadColumns(table)
		idCol, ok := got["id"]
		if !ok || idCol.DataType != "bigint" || idCol.IsIdentity != "YES" || idCol.IsNullable != "NO" {
			t.Fatalf("%s.id unexpected: %+v", table, idCol)
		}
		if _, hasUpdatedAt := got["updated_at"]; hasUpdatedAt != expectUpdatedAt {
			t.Fatalf("%s updated_at presence=%v, want %v", table, hasUpdatedAt, expectUpdatedAt)
		}
		for name, spec := range want {
			c, exists := got[name]
			if !exists {
				t.Fatalf("%s missing column %q", table, name)
			}
			if c.DataType != spec.dataType || c.IsNullable != spec.isNullable {
				t.Fatalf("%s.%s = (%s, nullable=%s), want (%s, nullable=%s)",
					table, name, c.DataType, c.IsNullable, spec.dataType, spec.isNullable)
			}
		}
		return got
	}

	verifyTableCols("ai_providers", map[string]colSpec{
		"tenant_id":         {"bigint", "NO"},
		"uuid":              {"uuid", "NO"},
		"name":              {"text", "NO"},
		"driver":            {"text", "NO"},
		"base_url":          {"text", "NO"},
		"encrypted_api_key": {"text", "YES"},
		"extra_headers":     {"jsonb", "NO"},
		"is_active":         {"boolean", "NO"},
		"created_at":        {"timestamp with time zone", "NO"},
		"updated_at":        {"timestamp with time zone", "NO"},
	}, true)

	modelsCols := verifyTableCols("ai_models", map[string]colSpec{
		"tenant_id":           {"bigint", "NO"},
		"uuid":                {"uuid", "NO"},
		"ai_provider_id":      {"bigint", "NO"},
		"name":                {"text", "NO"},
		"model_slug":          {"text", "NO"},
		"supports_vision":     {"boolean", "NO"},
		"credit_tier":         {"text", "NO"},
		"default_temperature": {"double precision", "YES"},
		"default_max_tokens":  {"integer", "YES"},
		"timeout_ms":          {"integer", "YES"},
		"is_active":           {"boolean", "NO"},
		"created_at":          {"timestamp with time zone", "NO"},
		"updated_at":          {"timestamp with time zone", "NO"},
	}, true)
	if modelsCols["supports_vision"].ColumnDefault == nil || !strings.Contains(*modelsCols["supports_vision"].ColumnDefault, "false") {
		t.Fatalf("expected ai_models.supports_vision default false, got %+v", modelsCols["supports_vision"].ColumnDefault)
	}

	profilesCols := verifyTableCols("ai_profiles", map[string]colSpec{
		"tenant_id":              {"bigint", "NO"},
		"uuid":                   {"uuid", "NO"},
		"name":                   {"text", "NO"},
		"system_prompt":          {"text", "NO"},
		"guardrails":             {"jsonb", "NO"},
		"jev_enabled":            {"boolean", "NO"},
		"jev_rules":              {"text", "YES"},
		"jev_fallback_action":    {"text", "NO"},
		"media_policy":           {"text", "NO"},
		"media_handoff_message":  {"text", "YES"},
		"media_ask_text_message": {"text", "YES"},
		"handoff_message":        {"text", "YES"},
		"coalesce_window_ms":     {"integer", "NO"},
		"history_limit":          {"integer", "NO"},
		"primary_model_id":       {"bigint", "NO"},
		"decision_model_id":      {"bigint", "YES"},
		"is_active":              {"boolean", "NO"},
		"created_at":             {"timestamp with time zone", "NO"},
		"updated_at":             {"timestamp with time zone", "NO"},
	}, true)
	if profilesCols["coalesce_window_ms"].ColumnDefault == nil || !strings.Contains(*profilesCols["coalesce_window_ms"].ColumnDefault, "4000") {
		t.Fatalf("expected ai_profiles.coalesce_window_ms default 4000, got %+v", profilesCols["coalesce_window_ms"].ColumnDefault)
	}
	if profilesCols["history_limit"].ColumnDefault == nil || !strings.Contains(*profilesCols["history_limit"].ColumnDefault, "20") {
		t.Fatalf("expected ai_profiles.history_limit default 20, got %+v", profilesCols["history_limit"].ColumnDefault)
	}

	verifyTableCols("agent_ai_configs", map[string]colSpec{
		"tenant_id":     {"bigint", "NO"},
		"uuid":          {"uuid", "NO"},
		"agent_id":      {"bigint", "NO"},
		"ai_profile_id": {"bigint", "NO"},
		"overrides":     {"jsonb", "NO"},
		"created_at":    {"timestamp with time zone", "NO"},
		"updated_at":    {"timestamp with time zone", "NO"},
	}, true)

	verifyTableCols("ai_turn_logs", map[string]colSpec{
		"tenant_id":                  {"bigint", "NO"},
		"uuid":                       {"uuid", "NO"},
		"conversation_id":            {"bigint", "NO"},
		"trigger_message_id":         {"bigint", "YES"},
		"response_message_id":        {"bigint", "YES"},
		"agent_id":                   {"bigint", "YES"},
		"ai_profile_id":              {"bigint", "YES"},
		"primary_model_id":           {"bigint", "YES"},
		"decision_model_id":          {"bigint", "YES"},
		"outcome":                    {"text", "NO"},
		"jev_verdict":                {"text", "YES"},
		"retry_count":                {"integer", "NO"},
		"primary_prompt_tokens":      {"integer", "YES"},
		"primary_completion_tokens":  {"integer", "YES"},
		"decision_prompt_tokens":     {"integer", "YES"},
		"decision_completion_tokens": {"integer", "YES"},
		"total_tokens":               {"integer", "YES"},
		"primary_latency_ms":         {"integer", "YES"},
		"decision_latency_ms":        {"integer", "YES"},
		"total_latency_ms":           {"integer", "YES"},
		"primary_credit_tier":        {"text", "YES"},
		"decision_credit_tier":       {"text", "YES"},
		"reason":                     {"text", "YES"},
		"last_error":                 {"text", "YES"},
		"created_at":                 {"timestamp with time zone", "NO"},
	}, false)

	// Verify ai_turn_logs descending indexes.
	turnLogIndexes, err := db.Select[struct {
		IndexName string `db:"indexname"`
		IndexDef  string `db:"indexdef"`
	}](ctx, `
		SELECT indexname, indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'ai_turn_logs'
	`)
	if err != nil {
		t.Fatalf("query ai_turn_logs indexes: %v", err)
	}
	idxMap := make(map[string]string, len(turnLogIndexes))
	for _, idx := range turnLogIndexes {
		idxMap[idx.IndexName] = idx.IndexDef
	}
	if def := idxMap["ai_turn_logs_tenant_id_conversation_id_created_at_index"]; !strings.Contains(def, "(tenant_id, conversation_id, created_at DESC)") {
		t.Fatalf("unexpected ai_turn_logs conversation index: %q", def)
	}
	if def := idxMap["ai_turn_logs_tenant_id_created_at_index"]; !strings.Contains(def, "(tenant_id, created_at DESC)") {
		t.Fatalf("unexpected ai_turn_logs created_at index: %q", def)
	}

	// Verify RLS enabled + forced and 4 explicit policies on every AI table.
	aiTables := []string{"ai_providers", "ai_models", "ai_profiles", "agent_ai_configs", "ai_turn_logs"}
	for _, table := range aiTables {
		rlsFlags, err := db.SelectOne[struct {
			RelRowSecurity      bool `db:"relrowsecurity"`
			RelForceRowSecurity bool `db:"relforcerowsecurity"`
		}](ctx, `
			SELECT relrowsecurity, relforcerowsecurity
			FROM pg_class
			WHERE oid = ('public.' || ?)::regclass
		`, table)
		if err != nil {
			t.Fatalf("query pg_class for %s: %v", table, err)
		}
		if !rlsFlags.RelRowSecurity || !rlsFlags.RelForceRowSecurity {
			t.Fatalf("expected RLS enabled and forced on %s, got %+v", table, rlsFlags)
		}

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
			p, exists := byCmd[cmd]
			if !exists {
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

	t1 := seedAITestTenantFixtures(t, ctx, "one")
	t2 := seedAITestTenantFixtures(t, ctx, "two")

	// Grant delete on pre-existing parent tables (not on the 5 new AI tables) so krm_app can test FK delete cascades.
	if _, err := db.Exec(ctx, "GRANT SELECT, DELETE ON TABLE messages, agents, conversations TO krm_app"); err != nil {
		t.Fatalf("grant delete on parent tables to krm_app: %v", err)
	}

	// Drop to krm_app without granting anything in the test to verify migration grants.
	if _, err := db.Exec(ctx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
		t.Fatalf("reset app.current_tenant_id: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("set local role krm_app: %v", err)
	}

	var t1ProviderID, t1PrimaryModelID, t1DecisionModelID, t1ProfileID, t1TurnLogID int64
	var t2ProviderID, t2ModelID int64

	// Seed tenant 1 and tenant 2 AI records under krm_app with tenant scoping.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t1.tenantID)); err != nil {
			return err
		}
		var err error
		t1ProviderID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_providers (tenant_id, uuid, name, base_url, encrypted_api_key)
			VALUES (?, gen_random_uuid(), 'OpenRouter', 'https://openrouter.ai/api/v1', 'enc-key')
			RETURNING id
		`, t1.tenantID)
		if err != nil {
			return fmt.Errorf("insert t1 provider: %w", err)
		}
		t1PrimaryModelID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug, credit_tier)
			VALUES (?, gen_random_uuid(), ?, 'GPT-4o', 'openai/gpt-4o', '5x')
			RETURNING id
		`, t1.tenantID, t1ProviderID)
		if err != nil {
			return fmt.Errorf("insert t1 primary model: %w", err)
		}
		t1DecisionModelID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug, credit_tier)
			VALUES (?, gen_random_uuid(), ?, 'GPT-4o Mini', 'openai/gpt-4o-mini', '1x')
			RETURNING id
		`, t1.tenantID, t1ProviderID)
		if err != nil {
			return fmt.Errorf("insert t1 decision model: %w", err)
		}
		t1ProfileID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_profiles (tenant_id, uuid, name, system_prompt, jev_enabled, primary_model_id, decision_model_id)
			VALUES (?, gen_random_uuid(), 'Support Bot', 'Help users', TRUE, ?, ?)
			RETURNING id
		`, t1.tenantID, t1PrimaryModelID, t1DecisionModelID)
		if err != nil {
			return fmt.Errorf("insert t1 profile: %w", err)
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO agent_ai_configs (tenant_id, uuid, agent_id, ai_profile_id)
			VALUES (?, gen_random_uuid(), ?, ?)
		`, t1.tenantID, t1.agentID, t1ProfileID); err != nil {
			return fmt.Errorf("insert t1 agent_ai_config: %w", err)
		}
		t1TurnLogID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_turn_logs (
				tenant_id, uuid, conversation_id, trigger_message_id, response_message_id,
				agent_id, ai_profile_id, primary_model_id, decision_model_id,
				outcome, jev_verdict, retry_count,
				primary_prompt_tokens, primary_completion_tokens,
				decision_prompt_tokens, decision_completion_tokens, total_tokens,
				primary_latency_ms, decision_latency_ms, total_latency_ms,
				primary_credit_tier, decision_credit_tier
			)
			VALUES (?, gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, 'sent', 'approved', 0, 100, 40, 20, 5, 165, 450, 120, 570, '5x', '1x')
			RETURNING id
		`, t1.tenantID, t1.conversationID, t1.triggerMsgID, t1.responseMsgID, t1.agentID, t1ProfileID, t1PrimaryModelID, t1DecisionModelID)
		return err
	}); err != nil {
		t.Fatalf("seed t1 AI records under krm_app: %v", err)
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t2.tenantID)); err != nil {
			return err
		}
		var err error
		t2ProviderID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_providers (tenant_id, uuid, name, base_url)
			VALUES (?, gen_random_uuid(), 'OpenRouter', 'https://openrouter.ai/api/v1')
			RETURNING id
		`, t2.tenantID)
		if err != nil {
			return fmt.Errorf("insert t2 provider: %w", err)
		}
		t2ModelID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug)
			VALUES (?, gen_random_uuid(), ?, 'GPT-4o', 'openai/gpt-4o')
			RETURNING id
		`, t2.tenantID, t2ProviderID)
		if err != nil {
			return fmt.Errorf("insert t2 model: %w", err)
		}
		// jev_enabled = false permits NULL decision_model_id.
		if _, err := db.Exec(txCtx, `
			INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id, decision_model_id, jev_enabled)
			VALUES (?, gen_random_uuid(), 'No-JEV Profile', ?, NULL, FALSE)
		`, t2.tenantID, t2ModelID); err != nil {
			return fmt.Errorf("insert t2 non-JEV profile: %w", err)
		}
		return nil
	}); err != nil {
		t.Fatalf("seed t2 AI records under krm_app: %v", err)
	}

	// Verify CHECK constraints fail on invalid values.
	invalidCases := []struct {
		name  string
		query string
		args  []any
	}{
		{
			name:  "ai_providers invalid driver",
			query: `INSERT INTO ai_providers (tenant_id, uuid, name, driver, base_url) VALUES (?, gen_random_uuid(), 'Bad', 'anthropic', 'https://example.com')`,
			args:  []any{t1.tenantID},
		},
		{
			name:  "ai_models invalid credit_tier",
			query: `INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug, credit_tier) VALUES (?, gen_random_uuid(), ?, 'Bad', 'bad/model', '10x')`,
			args:  []any{t1.tenantID, t1ProviderID},
		},
		{
			name:  "ai_profiles jev_enabled true with null decision_model_id",
			query: `INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id, decision_model_id, jev_enabled) VALUES (?, gen_random_uuid(), 'Invalid JEV', ?, NULL, TRUE)`,
			args:  []any{t1.tenantID, t1PrimaryModelID},
		},
		{
			name:  "ai_profiles invalid jev_fallback_action",
			query: `INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id, jev_fallback_action) VALUES (?, gen_random_uuid(), 'Invalid Fallback', ?, 'reject')`,
			args:  []any{t1.tenantID, t1PrimaryModelID},
		},
		{
			name:  "ai_profiles invalid media_policy",
			query: `INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id, media_policy) VALUES (?, gen_random_uuid(), 'Invalid Media', ?, 'drop')`,
			args:  []any{t1.tenantID, t1PrimaryModelID},
		},
		{
			name:  "ai_turn_logs invalid outcome",
			query: `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, outcome) VALUES (?, gen_random_uuid(), ?, 'unknown')`,
			args:  []any{t1.tenantID, t1.conversationID},
		},
		{
			name:  "ai_turn_logs invalid retry_count",
			query: `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, outcome, retry_count) VALUES (?, gen_random_uuid(), ?, 'sent', 2)`,
			args:  []any{t1.tenantID, t1.conversationID},
		},
		{
			name:  "cross-tenant ai_models -> ai_providers FK rejected",
			query: `INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug) VALUES (?, gen_random_uuid(), ?, 'Cross', 'cross/model')`,
			args:  []any{t1.tenantID, t2ProviderID},
		},
		{
			name:  "cross-tenant ai_profiles -> ai_models FK rejected",
			query: `INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id) VALUES (?, gen_random_uuid(), 'Cross Profile', ?)`,
			args:  []any{t1.tenantID, t2ModelID},
		},
		{
			name:  "cross-tenant agent_ai_configs -> agents FK rejected",
			query: `INSERT INTO agent_ai_configs (tenant_id, uuid, agent_id, ai_profile_id) VALUES (?, gen_random_uuid(), ?, ?)`,
			args:  []any{t1.tenantID, t2.agentID, t1ProfileID},
		},
	}

	for _, tc := range invalidCases {
		err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t1.tenantID)); err != nil {
				return err
			}
			_, err := db.Exec(txCtx, tc.query, tc.args...)
			return err
		})
		if err == nil {
			t.Fatalf("%s: expected error, got nil", tc.name)
		}
	}

	// Verify RLS isolation: tenant 2 cannot see tenant 1 rows.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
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

	// Verify PG15+ ON DELETE SET NULL (<col>) on composite FKs and ON DELETE CASCADE.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t1.tenantID)); err != nil {
			return err
		}

		// Delete trigger & response messages -> ai_turn_logs message columns become NULL.
		if _, err := db.Exec(txCtx, "DELETE FROM messages WHERE id IN (?, ?)", t1.triggerMsgID, t1.responseMsgID); err != nil {
			return fmt.Errorf("delete messages: %w", err)
		}
		// Delete agent -> agent_ai_configs cascades and ai_turn_logs.agent_id becomes NULL (tenant_id preserved).
		if _, err := db.Exec(txCtx, "DELETE FROM agents WHERE id = ?", t1.agentID); err != nil {
			return fmt.Errorf("delete agent: %w", err)
		}
		cfgCount, err := db.SelectOne[int64](txCtx, "SELECT COUNT(*) FROM agent_ai_configs WHERE agent_id = ?", t1.agentID)
		if err != nil {
			return err
		}
		if cfgCount != 0 {
			return fmt.Errorf("expected agent_ai_configs to cascade on agent delete, got %d", cfgCount)
		}
		// Delete ai_profile -> ai_turn_logs.ai_profile_id becomes NULL.
		if _, err := db.Exec(txCtx, "DELETE FROM ai_profiles WHERE id = ?", t1ProfileID); err != nil {
			return fmt.Errorf("delete ai_profile: %w", err)
		}
		// Delete primary and decision models -> ai_turn_logs model IDs become NULL.
		if _, err := db.Exec(txCtx, "DELETE FROM ai_models WHERE id IN (?, ?)", t1PrimaryModelID, t1DecisionModelID); err != nil {
			return fmt.Errorf("delete ai_models: %w", err)
		}

		row, err := db.SelectOne[struct {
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
			return fmt.Errorf("select ai_turn_log after parent deletes: %w", err)
		}
		if row.TenantID != t1.tenantID ||
			row.TriggerMessageID != nil ||
			row.ResponseMessageID != nil ||
			row.AgentID != nil ||
			row.AIProfileID != nil ||
			row.PrimaryModelID != nil ||
			row.DecisionModelID != nil {
			return fmt.Errorf("unexpected ai_turn_log state after ON DELETE SET NULL: %+v", row)
		}

		// Delete conversation -> ai_turn_logs cascades.
		if _, err := db.Exec(txCtx, "DELETE FROM conversations WHERE id = ?", t1.conversationID); err != nil {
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
		t.Fatalf("ON DELETE SET NULL / CASCADE verification failed: %v", err)
	}

	if _, err := db.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatalf("reset role: %v", err)
	}
}
