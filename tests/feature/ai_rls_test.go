package feature_test

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/tests"
)

var allAITables = []string{
	"ai_providers",
	"ai_models",
	"ai_profiles",
	"agent_ai_configs",
	"ai_turn_logs",
}

type aiRLSTenantData struct {
	tenantID        int64
	agentID         int64
	extraAgentID    int64
	inboxID         int64
	contactID       int64
	conversationID  int64
	triggerMsgID    int64
	responseMsgID   int64
	providerID      int64
	primaryModelID  int64
	decisionModelID int64
	profileID       int64
	agentConfigID   int64
	turnLogID       int64
}

type aiRLSFixture struct {
	t1 aiRLSTenantData
	t2 aiRLSTenantData
}

func seedAIRLSFixture(t *testing.T, ctx context.Context) aiRLSFixture {
	t.Helper()

	seedTenant := func(suffix string) aiRLSTenantData {
		if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
			t.Fatalf("relax tenants force rls: %v", err)
		}
		tenantID, err := db.SelectOne[int64](ctx, `
			INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
			VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
			RETURNING id
		`, "AI RLS Tenant "+suffix, "ai-rls-tenant-"+suffix)
		if err != nil {
			t.Fatalf("insert tenant %s: %v", suffix, err)
		}
		if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
			t.Fatalf("restore tenants force rls: %v", err)
		}

		data := aiRLSTenantData{tenantID: tenantID}

		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
				return err
			}

			data.agentID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
				VALUES (?, gen_random_uuid(), 'ai', NULL, ?, TRUE, NOW(), NOW())
				RETURNING id
			`, tenantID, "AI Agent "+suffix)
			if err != nil {
				return err
			}

			data.extraAgentID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO agents (tenant_id, uuid, kind, user_id, display_name, is_active, created_at, updated_at)
				VALUES (?, gen_random_uuid(), 'ai', NULL, ?, TRUE, NOW(), NOW())
				RETURNING id
			`, tenantID, "AI Extra Agent "+suffix)
			if err != nil {
				return err
			}

			data.inboxID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, 'whatsapp', 'enc', 'sec', NOW(), NOW())
				RETURNING id
			`, tenantID, "AI RLS Inbox "+suffix)
			if err != nil {
				return err
			}

			data.contactID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, NOW(), NOW())
				RETURNING id
			`, tenantID, "AI RLS Contact "+suffix)
			if err != nil {
				return err
			}

			data.conversationID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
				RETURNING id
			`, tenantID, data.inboxID, data.contactID)
			if err != nil {
				return err
			}

			data.triggerMsgID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', 'Hello AI', 'sent', NOW(), NOW())
				RETURNING id
			`, tenantID, data.conversationID)
			if err != nil {
				return err
			}

			data.responseMsgID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, sender_agent_id, body, delivery_status, created_at, updated_at)
				VALUES (?, gen_random_uuid(), ?, 'outbound', 'agent', ?, 'Hi there!', 'sent', NOW(), NOW())
				RETURNING id
			`, tenantID, data.conversationID, data.agentID)
			if err != nil {
				return err
			}

			data.providerID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO ai_providers (tenant_id, uuid, name, base_url, encrypted_api_key)
				VALUES (?, gen_random_uuid(), ?, 'https://openrouter.ai/api/v1', 'enc-key')
				RETURNING id
			`, tenantID, "Provider "+suffix)
			if err != nil {
				return err
			}

			data.primaryModelID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug, credit_tier)
				VALUES (?, gen_random_uuid(), ?, ?, 'openai/gpt-4o', '5x')
				RETURNING id
			`, tenantID, data.providerID, "Primary Model "+suffix)
			if err != nil {
				return err
			}

			data.decisionModelID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug, credit_tier)
				VALUES (?, gen_random_uuid(), ?, ?, 'openai/gpt-4o-mini', '1x')
				RETURNING id
			`, tenantID, data.providerID, "Decision Model "+suffix)
			if err != nil {
				return err
			}

			data.profileID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO ai_profiles (tenant_id, uuid, name, system_prompt, jev_enabled, primary_model_id, decision_model_id)
				VALUES (?, gen_random_uuid(), ?, 'Help users', TRUE, ?, ?)
				RETURNING id
			`, tenantID, "Profile "+suffix, data.primaryModelID, data.decisionModelID)
			if err != nil {
				return err
			}

			data.agentConfigID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO agent_ai_configs (tenant_id, uuid, agent_id, ai_profile_id, overrides)
				VALUES (?, gen_random_uuid(), ?, ?, '{"mode":"seed"}'::jsonb)
				RETURNING id
			`, tenantID, data.agentID, data.profileID)
			if err != nil {
				return err
			}

			data.turnLogID, err = db.SelectOne[int64](txCtx, `
				INSERT INTO ai_turn_logs (
					tenant_id, uuid, conversation_id, trigger_message_id, response_message_id,
					agent_id, ai_profile_id, primary_model_id, decision_model_id,
					outcome, reason
				)
				VALUES (?, gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, 'sent', ?)
				RETURNING id
			`, tenantID, data.conversationID, data.triggerMsgID, data.responseMsgID,
				data.agentID, data.profileID, data.primaryModelID, data.decisionModelID, "seed-"+suffix)
			return err
		}); err != nil {
			t.Fatalf("seed AI RLS fixture %s: %v", suffix, err)
		}

		return data
	}

	return aiRLSFixture{
		t1: seedTenant("one"),
		t2: seedTenant("two"),
	}
}

func withKrmAppTx(t *testing.T, ctx context.Context, setupTenant func(txCtx context.Context) error, fn func(txCtx context.Context) error) {
	t.Helper()

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return fmt.Errorf("set local role krm_app: %w", err)
		}

		currentRole, err := db.SelectOne[string](txCtx, "SELECT current_user")
		if err != nil {
			return fmt.Errorf("read current_user: %w", err)
		}
		if currentRole != "krm_app" {
			return fmt.Errorf("expected active role krm_app, got %q", currentRole)
		}

		if setupTenant != nil {
			if err := setupTenant(txCtx); err != nil {
				return err
			}
		}

		return fn(txCtx)
	}); err != nil {
		t.Fatalf("krm_app transaction failed: %v", err)
	}
}

func setLocalTenantContext(tenantID int64) func(context.Context) error {
	return func(txCtx context.Context) error {
		_, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10))
		return err
	}
}

func execExpectingSQLState(t *testing.T, txCtx context.Context, desc, expectedSQLState, expectedSubstr, sql string, args ...any) {
	t.Helper()

	err := db.Transaction(txCtx, func(spCtx context.Context) error {
		_, execErr := db.Exec(spCtx, sql, args...)
		return execErr
	})
	if err == nil {
		t.Fatalf("%s: expected error (SQLSTATE %s), got nil", desc, expectedSQLState)
	}
	errMsg := err.Error()
	if !strings.Contains(errMsg, expectedSQLState) && !strings.Contains(strings.ToLower(errMsg), strings.ToLower(expectedSubstr)) {
		t.Fatalf("%s: expected SQLSTATE %s / %q in error, got: %v", desc, expectedSQLState, expectedSubstr, err)
	}
}

func execExpectingZeroRows(t *testing.T, txCtx context.Context, desc, sql string, args ...any) {
	t.Helper()

	res, err := db.Exec(txCtx, sql, args...)
	if err != nil {
		t.Fatalf("%s: unexpected error: %v", desc, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		t.Fatalf("%s: rows affected: %v", desc, err)
	}
	if affected != 0 {
		t.Fatalf("%s: expected 0 rows affected, got %d", desc, affected)
	}
}

func execExpectingOneRow(t *testing.T, txCtx context.Context, desc, sql string, args ...any) {
	t.Helper()

	res, err := db.Exec(txCtx, sql, args...)
	if err != nil {
		t.Fatalf("%s: unexpected error: %v", desc, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		t.Fatalf("%s: rows affected: %v", desc, err)
	}
	if affected != 1 {
		t.Fatalf("%s: expected 1 row affected, got %d", desc, affected)
	}
}

func TestAIRLSSelectInsertUpdateDeleteIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedAIRLSFixture(t, ctx)

	// 1. SELECT isolation under tenant 1 and tenant 2.
	assertSelectIsolated := func(active, other aiRLSTenantData, expectedModels int64) {
		withKrmAppTx(t, ctx, setLocalTenantContext(active.tenantID), func(txCtx context.Context) error {
			for _, table := range allAITables {
				otherCount, err := db.SelectOne[int64](txCtx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE tenant_id = ?", table), other.tenantID)
				if err != nil {
					return fmt.Errorf("select %s other tenant count: %w", table, err)
				}
				if otherCount != 0 {
					t.Fatalf("expected 0 %s rows visible for other tenant %d, got %d", table, other.tenantID, otherCount)
				}

				ownCount, err := db.SelectOne[int64](txCtx, fmt.Sprintf("SELECT COUNT(*) FROM %s", table))
				if err != nil {
					return fmt.Errorf("select %s own count: %w", table, err)
				}
				want := int64(1)
				if table == "ai_models" {
					want = expectedModels
				}
				if ownCount != want {
					t.Fatalf("expected %d visible %s rows for tenant %d, got %d", want, table, active.tenantID, ownCount)
				}
			}

			checks := []struct {
				table string
				id    int64
			}{
				{"ai_providers", other.providerID},
				{"ai_models", other.primaryModelID},
				{"ai_profiles", other.profileID},
				{"agent_ai_configs", other.agentConfigID},
				{"ai_turn_logs", other.turnLogID},
			}
			for _, c := range checks {
				cnt, err := db.SelectOne[int64](txCtx, fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE id = ?", c.table), c.id)
				if err != nil {
					return fmt.Errorf("select %s by other id: %w", c.table, err)
				}
				if cnt != 0 {
					t.Fatalf("expected 0 rows for cross-tenant %s id=%d, got %d", c.table, c.id, cnt)
				}
			}
			return nil
		})
	}

	assertSelectIsolated(fix.t1, fix.t2, 2)
	assertSelectIsolated(fix.t2, fix.t1, 2)

	// 2. INSERT (omitting explicit id), UPDATE, and DELETE isolation under tenant 1.
	withKrmAppTx(t, ctx, setLocalTenantContext(fix.t1.tenantID), func(txCtx context.Context) error {
		// Same-tenant INSERT without explicit id across all 5 AI tables.
		newProviderID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO ai_providers (tenant_id, uuid, name, base_url)
			VALUES (?, gen_random_uuid(), 'T1 Dynamic Provider', 'https://api.example.com/v1')
			RETURNING id
		`, fix.t1.tenantID)
		if err != nil || newProviderID <= 0 {
			t.Fatalf("same-tenant ai_providers insert failed: id=%d err=%v", newProviderID, err)
		}

		newModelID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug)
			VALUES (?, gen_random_uuid(), ?, 'T1 Dynamic Model', 'openai/gpt-4.1')
			RETURNING id
		`, fix.t1.tenantID, newProviderID)
		if err != nil || newModelID <= 0 {
			t.Fatalf("same-tenant ai_models insert failed: id=%d err=%v", newModelID, err)
		}

		newProfileID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id)
			VALUES (?, gen_random_uuid(), 'T1 Dynamic Profile', ?)
			RETURNING id
		`, fix.t1.tenantID, newModelID)
		if err != nil || newProfileID <= 0 {
			t.Fatalf("same-tenant ai_profiles insert failed: id=%d err=%v", newProfileID, err)
		}

		newAgentConfigID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO agent_ai_configs (tenant_id, uuid, agent_id, ai_profile_id)
			VALUES (?, gen_random_uuid(), ?, ?)
			RETURNING id
		`, fix.t1.tenantID, fix.t1.extraAgentID, newProfileID)
		if err != nil || newAgentConfigID <= 0 {
			t.Fatalf("same-tenant agent_ai_configs insert failed: id=%d err=%v", newAgentConfigID, err)
		}

		newTurnLogID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, agent_id, ai_profile_id, primary_model_id, outcome, reason)
			VALUES (?, gen_random_uuid(), ?, ?, ?, ?, 'sent', 'dynamic-insert')
			RETURNING id
		`, fix.t1.tenantID, fix.t1.conversationID, fix.t1.extraAgentID, newProfileID, newModelID)
		if err != nil || newTurnLogID <= 0 {
			t.Fatalf("same-tenant ai_turn_logs insert failed: id=%d err=%v", newTurnLogID, err)
		}

		// Cross-tenant INSERT without explicit id (using valid t2 FKs so RLS WITH CHECK is isolated).
		crossInserts := []struct {
			table string
			sql   string
			args  []any
		}{
			{
				table: "ai_providers",
				sql:   `INSERT INTO ai_providers (tenant_id, uuid, name, base_url) VALUES (?, gen_random_uuid(), 'Cross Provider', 'https://cross.example.com')`,
				args:  []any{fix.t2.tenantID},
			},
			{
				table: "ai_models",
				sql:   `INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug) VALUES (?, gen_random_uuid(), ?, 'Cross Model', 'cross/model')`,
				args:  []any{fix.t2.tenantID, fix.t2.providerID},
			},
			{
				table: "ai_profiles",
				sql:   `INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id) VALUES (?, gen_random_uuid(), 'Cross Profile', ?)`,
				args:  []any{fix.t2.tenantID, fix.t2.primaryModelID},
			},
			{
				table: "agent_ai_configs",
				sql:   `INSERT INTO agent_ai_configs (tenant_id, uuid, agent_id, ai_profile_id) VALUES (?, gen_random_uuid(), ?, ?)`,
				args:  []any{fix.t2.tenantID, fix.t2.extraAgentID, fix.t2.profileID},
			},
			{
				table: "ai_turn_logs",
				sql:   `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, agent_id, ai_profile_id, primary_model_id, outcome) VALUES (?, gen_random_uuid(), ?, ?, ?, ?, 'sent')`,
				args:  []any{fix.t2.tenantID, fix.t2.conversationID, fix.t2.agentID, fix.t2.profileID, fix.t2.primaryModelID},
			},
		}
		for _, ci := range crossInserts {
			execExpectingSQLState(t, txCtx, "cross-tenant INSERT into "+ci.table, "42501", "row-level security", ci.sql, ci.args...)
		}

		// Cross-tenant UPDATE targeting t2 rows must affect 0 rows across all 5 tables.
		crossUpdates := []struct {
			table string
			sql   string
			args  []any
		}{
			{"ai_providers", "UPDATE ai_providers SET name = 'Hijacked' WHERE id = ?", []any{fix.t2.providerID}},
			{"ai_models", "UPDATE ai_models SET name = 'Hijacked' WHERE id = ?", []any{fix.t2.primaryModelID}},
			{"ai_profiles", "UPDATE ai_profiles SET name = 'Hijacked' WHERE id = ?", []any{fix.t2.profileID}},
			{"agent_ai_configs", "UPDATE agent_ai_configs SET overrides = '{\"hijacked\":true}'::jsonb WHERE id = ?", []any{fix.t2.agentConfigID}},
			{"ai_turn_logs", "UPDATE ai_turn_logs SET reason = 'hijacked' WHERE id = ?", []any{fix.t2.turnLogID}},
		}
		for _, cu := range crossUpdates {
			execExpectingZeroRows(t, txCtx, "cross-tenant UPDATE "+cu.table, cu.sql, cu.args...)
		}

		// Reassigning tenant_id on own rows to t2 must be rejected by RLS WITH CHECK.
		tenantReassigns := []struct {
			table string
			sql   string
			args  []any
		}{
			{"ai_providers", "UPDATE ai_providers SET tenant_id = ? WHERE id = ?", []any{fix.t2.tenantID, newProviderID}},
			{"ai_models", "UPDATE ai_models SET tenant_id = ? WHERE id = ?", []any{fix.t2.tenantID, newModelID}},
			{"ai_profiles", "UPDATE ai_profiles SET tenant_id = ? WHERE id = ?", []any{fix.t2.tenantID, newProfileID}},
			{"agent_ai_configs", "UPDATE agent_ai_configs SET tenant_id = ? WHERE id = ?", []any{fix.t2.tenantID, newAgentConfigID}},
			{"ai_turn_logs", "UPDATE ai_turn_logs SET tenant_id = ? WHERE id = ?", []any{fix.t2.tenantID, newTurnLogID}},
		}
		for _, tr := range tenantReassigns {
			execExpectingSQLState(t, txCtx, "tenant_id reassignment UPDATE "+tr.table, "42501", "row-level security", tr.sql, tr.args...)
		}

		// Same-tenant UPDATE succeeds on all 5 tables.
		sameUpdates := []struct {
			table string
			sql   string
			args  []any
		}{
			{"ai_providers", "UPDATE ai_providers SET name = 'T1 Updated Provider' WHERE id = ?", []any{newProviderID}},
			{"ai_models", "UPDATE ai_models SET name = 'T1 Updated Model' WHERE id = ?", []any{newModelID}},
			{"ai_profiles", "UPDATE ai_profiles SET name = 'T1 Updated Profile' WHERE id = ?", []any{newProfileID}},
			{"agent_ai_configs", "UPDATE agent_ai_configs SET overrides = '{\"updated\":true}'::jsonb WHERE id = ?", []any{newAgentConfigID}},
			{"ai_turn_logs", "UPDATE ai_turn_logs SET reason = 'updated-reason' WHERE id = ?", []any{newTurnLogID}},
		}
		for _, su := range sameUpdates {
			execExpectingOneRow(t, txCtx, "same-tenant UPDATE "+su.table, su.sql, su.args...)
		}

		// Cross-tenant DELETE targeting t2 rows must affect 0 rows across all 5 tables.
		crossDeletes := []struct {
			table string
			sql   string
			args  []any
		}{
			{"ai_turn_logs", "DELETE FROM ai_turn_logs WHERE id = ?", []any{fix.t2.turnLogID}},
			{"agent_ai_configs", "DELETE FROM agent_ai_configs WHERE id = ?", []any{fix.t2.agentConfigID}},
			{"ai_profiles", "DELETE FROM ai_profiles WHERE id = ?", []any{fix.t2.profileID}},
			{"ai_models", "DELETE FROM ai_models WHERE id = ?", []any{fix.t2.primaryModelID}},
			{"ai_providers", "DELETE FROM ai_providers WHERE id = ?", []any{fix.t2.providerID}},
		}
		for _, cd := range crossDeletes {
			execExpectingZeroRows(t, txCtx, "cross-tenant DELETE "+cd.table, cd.sql, cd.args...)
		}

		// Same-tenant DELETE succeeds on own newly created rows (child-to-parent FK order).
		sameDeletes := []struct {
			table string
			sql   string
			args  []any
		}{
			{"ai_turn_logs", "DELETE FROM ai_turn_logs WHERE id = ?", []any{newTurnLogID}},
			{"agent_ai_configs", "DELETE FROM agent_ai_configs WHERE id = ?", []any{newAgentConfigID}},
			{"ai_profiles", "DELETE FROM ai_profiles WHERE id = ?", []any{newProfileID}},
			{"ai_models", "DELETE FROM ai_models WHERE id = ?", []any{newModelID}},
			{"ai_providers", "DELETE FROM ai_providers WHERE id = ?", []any{newProviderID}},
		}
		for _, sd := range sameDeletes {
			execExpectingOneRow(t, txCtx, "same-tenant DELETE "+sd.table, sd.sql, sd.args...)
		}

		return nil
	})

	// 3. Verify tenant 2's rows remained completely intact and unmodified.
	withKrmAppTx(t, ctx, setLocalTenantContext(fix.t2.tenantID), func(txCtx context.Context) error {
		providerName, err := db.SelectOne[string](txCtx, "SELECT name FROM ai_providers WHERE id = ?", fix.t2.providerID)
		if err != nil || providerName != "Provider two" {
			t.Fatalf("expected t2 provider intact, got name=%q err=%v", providerName, err)
		}
		modelName, err := db.SelectOne[string](txCtx, "SELECT name FROM ai_models WHERE id = ?", fix.t2.primaryModelID)
		if err != nil || modelName != "Primary Model two" {
			t.Fatalf("expected t2 model intact, got name=%q err=%v", modelName, err)
		}
		profileName, err := db.SelectOne[string](txCtx, "SELECT name FROM ai_profiles WHERE id = ?", fix.t2.profileID)
		if err != nil || profileName != "Profile two" {
			t.Fatalf("expected t2 profile intact, got name=%q err=%v", profileName, err)
		}
		overrides, err := db.SelectOne[string](txCtx, "SELECT overrides::text FROM agent_ai_configs WHERE id = ?", fix.t2.agentConfigID)
		if err != nil || !strings.Contains(overrides, `"seed"`) {
			t.Fatalf("expected t2 agent_ai_config intact, got overrides=%q err=%v", overrides, err)
		}
		reason, err := db.SelectOne[string](txCtx, "SELECT reason FROM ai_turn_logs WHERE id = ?", fix.t2.turnLogID)
		if err != nil || reason != "seed-two" {
			t.Fatalf("expected t2 ai_turn_log intact, got reason=%q err=%v", reason, err)
		}
		return nil
	})
}

func TestAIRLSAbsentAndEmptyTenantContext(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedAIRLSFixture(t, ctx)

	modes := []struct {
		name  string
		setup func(txCtx context.Context) error
	}{
		{
			name: "RESET app.current_tenant_id",
			setup: func(txCtx context.Context) error {
				// First set a tenant id, then RESET it to ensure prior state is cleared.
				if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(fix.t1.tenantID, 10)); err != nil {
					return err
				}
				_, err := db.Exec(txCtx, "RESET app.current_tenant_id")
				return err
			},
		},
		{
			name: "empty string app.current_tenant_id",
			setup: func(txCtx context.Context) error {
				_, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', '', true)")
				return err
			},
		},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			withKrmAppTx(t, ctx, mode.setup, func(txCtx context.Context) error {
				// SELECT must return 0 rows across all 5 AI tables.
				for _, table := range allAITables {
					cnt, err := db.SelectOne[int64](txCtx, fmt.Sprintf("SELECT COUNT(*) FROM %s", table))
					if err != nil {
						return fmt.Errorf("%s select %s: %w", mode.name, table, err)
					}
					if cnt != 0 {
						t.Fatalf("%s: expected 0 %s rows visible, got %d", mode.name, table, cnt)
					}
				}

				// INSERT without explicit id must fail RLS WITH CHECK across all 5 AI tables.
				inserts := []struct {
					table string
					sql   string
					args  []any
				}{
					{
						table: "ai_providers",
						sql:   `INSERT INTO ai_providers (tenant_id, uuid, name, base_url) VALUES (?, gen_random_uuid(), 'NoCtx Provider', 'https://noctx.example.com')`,
						args:  []any{fix.t1.tenantID},
					},
					{
						table: "ai_models",
						sql:   `INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug) VALUES (?, gen_random_uuid(), ?, 'NoCtx Model', 'noctx/model')`,
						args:  []any{fix.t1.tenantID, fix.t1.providerID},
					},
					{
						table: "ai_profiles",
						sql:   `INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id) VALUES (?, gen_random_uuid(), 'NoCtx Profile', ?)`,
						args:  []any{fix.t1.tenantID, fix.t1.primaryModelID},
					},
					{
						table: "agent_ai_configs",
						sql:   `INSERT INTO agent_ai_configs (tenant_id, uuid, agent_id, ai_profile_id) VALUES (?, gen_random_uuid(), ?, ?)`,
						args:  []any{fix.t1.tenantID, fix.t1.extraAgentID, fix.t1.profileID},
					},
					{
						table: "ai_turn_logs",
						sql:   `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, agent_id, ai_profile_id, primary_model_id, outcome) VALUES (?, gen_random_uuid(), ?, ?, ?, ?, 'sent')`,
						args:  []any{fix.t1.tenantID, fix.t1.conversationID, fix.t1.agentID, fix.t1.profileID, fix.t1.primaryModelID},
					},
				}
				for _, ins := range inserts {
					execExpectingSQLState(t, txCtx, mode.name+" INSERT "+ins.table, "42501", "row-level security", ins.sql, ins.args...)
				}

				// UPDATE and DELETE targeting existing t1 rows must affect 0 rows across all 5 AI tables.
				mutations := []struct {
					desc string
					sql  string
					args []any
				}{
					{"UPDATE ai_providers", "UPDATE ai_providers SET name = 'Mutated' WHERE id = ?", []any{fix.t1.providerID}},
					{"UPDATE ai_models", "UPDATE ai_models SET name = 'Mutated' WHERE id = ?", []any{fix.t1.primaryModelID}},
					{"UPDATE ai_profiles", "UPDATE ai_profiles SET name = 'Mutated' WHERE id = ?", []any{fix.t1.profileID}},
					{"UPDATE agent_ai_configs", "UPDATE agent_ai_configs SET overrides = '{\"mutated\":true}'::jsonb WHERE id = ?", []any{fix.t1.agentConfigID}},
					{"UPDATE ai_turn_logs", "UPDATE ai_turn_logs SET reason = 'mutated' WHERE id = ?", []any{fix.t1.turnLogID}},
					{"DELETE ai_turn_logs", "DELETE FROM ai_turn_logs WHERE id = ?", []any{fix.t1.turnLogID}},
					{"DELETE agent_ai_configs", "DELETE FROM agent_ai_configs WHERE id = ?", []any{fix.t1.agentConfigID}},
					{"DELETE ai_profiles", "DELETE FROM ai_profiles WHERE id = ?", []any{fix.t1.profileID}},
					{"DELETE ai_models", "DELETE FROM ai_models WHERE id = ?", []any{fix.t1.primaryModelID}},
					{"DELETE ai_providers", "DELETE FROM ai_providers WHERE id = ?", []any{fix.t1.providerID}},
				}
				for _, m := range mutations {
					execExpectingZeroRows(t, txCtx, mode.name+" "+m.desc, m.sql, m.args...)
				}

				return nil
			})
		})
	}

	// Confirm t1 rows remain intact after absent/empty context checks.
	withKrmAppTx(t, ctx, setLocalTenantContext(fix.t1.tenantID), func(txCtx context.Context) error {
		for _, table := range allAITables {
			cnt, err := db.SelectOne[int64](txCtx, fmt.Sprintf("SELECT COUNT(*) FROM %s", table))
			if err != nil {
				return err
			}
			want := int64(1)
			if table == "ai_models" {
				want = 2
			}
			if cnt != want {
				t.Fatalf("expected %d %s rows intact for t1, got %d", want, table, cnt)
			}
		}
		return nil
	})
}

func TestAIRLSCrossTenantCompositeForeignKeys(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedAIRLSFixture(t, ctx)

	withKrmAppTx(t, ctx, setLocalTenantContext(fix.t1.tenantID), func(txCtx context.Context) error {
		cases := []struct {
			desc string
			sql  string
			args []any
		}{
			// ai_models (tenant_id, ai_provider_id) -> ai_providers(tenant_id, id)
			{
				desc: "INSERT ai_models with cross-tenant ai_provider_id",
				sql:  `INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug) VALUES (?, gen_random_uuid(), ?, 'Cross FK Model', 'cross/fk-model')`,
				args: []any{fix.t1.tenantID, fix.t2.providerID},
			},
			{
				desc: "UPDATE ai_models with cross-tenant ai_provider_id",
				sql:  `UPDATE ai_models SET ai_provider_id = ? WHERE id = ?`,
				args: []any{fix.t2.providerID, fix.t1.primaryModelID},
			},

			// ai_profiles (tenant_id, primary_model_id) and (tenant_id, decision_model_id) -> ai_models(tenant_id, id)
			{
				desc: "INSERT ai_profiles with cross-tenant primary_model_id",
				sql:  `INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id) VALUES (?, gen_random_uuid(), 'Cross Primary Profile', ?)`,
				args: []any{fix.t1.tenantID, fix.t2.primaryModelID},
			},
			{
				desc: "UPDATE ai_profiles with cross-tenant primary_model_id",
				sql:  `UPDATE ai_profiles SET primary_model_id = ? WHERE id = ?`,
				args: []any{fix.t2.primaryModelID, fix.t1.profileID},
			},
			{
				desc: "INSERT ai_profiles with cross-tenant decision_model_id",
				sql:  `INSERT INTO ai_profiles (tenant_id, uuid, name, jev_enabled, primary_model_id, decision_model_id) VALUES (?, gen_random_uuid(), 'Cross Decision Profile', TRUE, ?, ?)`,
				args: []any{fix.t1.tenantID, fix.t1.primaryModelID, fix.t2.decisionModelID},
			},
			{
				desc: "UPDATE ai_profiles with cross-tenant decision_model_id",
				sql:  `UPDATE ai_profiles SET decision_model_id = ? WHERE id = ?`,
				args: []any{fix.t2.decisionModelID, fix.t1.profileID},
			},

			// agent_ai_configs (tenant_id, agent_id) -> agents(tenant_id, id) and (tenant_id, ai_profile_id) -> ai_profiles(tenant_id, id)
			{
				desc: "INSERT agent_ai_configs with cross-tenant agent_id",
				sql:  `INSERT INTO agent_ai_configs (tenant_id, uuid, agent_id, ai_profile_id) VALUES (?, gen_random_uuid(), ?, ?)`,
				args: []any{fix.t1.tenantID, fix.t2.extraAgentID, fix.t1.profileID},
			},
			{
				desc: "UPDATE agent_ai_configs with cross-tenant agent_id",
				sql:  `UPDATE agent_ai_configs SET agent_id = ? WHERE id = ?`,
				args: []any{fix.t2.extraAgentID, fix.t1.agentConfigID},
			},
			{
				desc: "INSERT agent_ai_configs with cross-tenant ai_profile_id",
				sql:  `INSERT INTO agent_ai_configs (tenant_id, uuid, agent_id, ai_profile_id) VALUES (?, gen_random_uuid(), ?, ?)`,
				args: []any{fix.t1.tenantID, fix.t1.extraAgentID, fix.t2.profileID},
			},
			{
				desc: "UPDATE agent_ai_configs with cross-tenant ai_profile_id",
				sql:  `UPDATE agent_ai_configs SET ai_profile_id = ? WHERE id = ?`,
				args: []any{fix.t2.profileID, fix.t1.agentConfigID},
			},

			// ai_turn_logs composite FKs: (tenant_id, agent_id), (tenant_id, ai_profile_id), (tenant_id, primary_model_id), (tenant_id, decision_model_id)
			{
				desc: "INSERT ai_turn_logs with cross-tenant agent_id",
				sql:  `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, agent_id, outcome) VALUES (?, gen_random_uuid(), ?, ?, 'sent')`,
				args: []any{fix.t1.tenantID, fix.t1.conversationID, fix.t2.agentID},
			},
			{
				desc: "UPDATE ai_turn_logs with cross-tenant agent_id",
				sql:  `UPDATE ai_turn_logs SET agent_id = ? WHERE id = ?`,
				args: []any{fix.t2.agentID, fix.t1.turnLogID},
			},
			{
				desc: "INSERT ai_turn_logs with cross-tenant ai_profile_id",
				sql:  `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, ai_profile_id, outcome) VALUES (?, gen_random_uuid(), ?, ?, 'sent')`,
				args: []any{fix.t1.tenantID, fix.t1.conversationID, fix.t2.profileID},
			},
			{
				desc: "UPDATE ai_turn_logs with cross-tenant ai_profile_id",
				sql:  `UPDATE ai_turn_logs SET ai_profile_id = ? WHERE id = ?`,
				args: []any{fix.t2.profileID, fix.t1.turnLogID},
			},
			{
				desc: "INSERT ai_turn_logs with cross-tenant primary_model_id",
				sql:  `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, primary_model_id, outcome) VALUES (?, gen_random_uuid(), ?, ?, 'sent')`,
				args: []any{fix.t1.tenantID, fix.t1.conversationID, fix.t2.primaryModelID},
			},
			{
				desc: "UPDATE ai_turn_logs with cross-tenant primary_model_id",
				sql:  `UPDATE ai_turn_logs SET primary_model_id = ? WHERE id = ?`,
				args: []any{fix.t2.primaryModelID, fix.t1.turnLogID},
			},
			{
				desc: "INSERT ai_turn_logs with cross-tenant decision_model_id",
				sql:  `INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, decision_model_id, outcome) VALUES (?, gen_random_uuid(), ?, ?, 'sent')`,
				args: []any{fix.t1.tenantID, fix.t1.conversationID, fix.t2.decisionModelID},
			},
			{
				desc: "UPDATE ai_turn_logs with cross-tenant decision_model_id",
				sql:  `UPDATE ai_turn_logs SET decision_model_id = ? WHERE id = ?`,
				args: []any{fix.t2.decisionModelID, fix.t1.turnLogID},
			},
		}

		for _, tc := range cases {
			execExpectingSQLState(t, txCtx, tc.desc, "23503", "foreign key constraint", tc.sql, tc.args...)
		}

		return nil
	})
}

func TestKnowledgeAndTenantCatalogRLSInvariants(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	// 1. Discover all tenant-scoped base tables dynamically from the PostgreSQL
	// catalog (either named "tenants" or having a "tenant_id" column in public,
	// excluding the intentionally unscoped webhook_tenants/webhook_endpoints
	// routing index tables) and assert every discovered table has ENABLE and FORCE RLS.
	tenantTables, err := db.Select[struct {
		RelName             string `db:"relname"`
		RelRowSecurity      bool   `db:"relrowsecurity"`
		RelForceRowSecurity bool   `db:"relforcerowsecurity"`
	}](ctx, `
		SELECT c.relname, c.relrowsecurity, c.relforcerowsecurity
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public'
		  AND c.relkind IN ('r', 'p')
		  AND c.relname NOT IN ('webhook_tenants', 'webhook_endpoints')
		  AND (
			c.relname = 'tenants'
			OR EXISTS (
				SELECT 1
				FROM pg_attribute a
				WHERE a.attrelid = c.oid
				  AND a.attname = 'tenant_id'
				  AND a.attnum > 0
				  AND NOT a.attisdropped
			)
		  )
		ORDER BY c.relname
	`)
	if err != nil {
		t.Fatalf("query tenant tables from pg_class: %v", err)
	}
	if len(tenantTables) < 19 {
		t.Fatalf("expected at least 19 tenant tables, got %d (%+v)", len(tenantTables), tenantTables)
	}

	for _, table := range tenantTables {
		if !table.RelRowSecurity || !table.RelForceRowSecurity {
			t.Fatalf("table %s missing ENABLE/FORCE RLS: %+v", table.RelName, table)
		}
	}

	// 2. Assert four explicit RLS policies exist on every new knowledge table.
	newKnowledgeTables := []string{
		"knowledge_collections",
		"knowledge_items",
		"knowledge_chunks",
		"ai_profile_knowledge_collections",
	}
	for _, table := range newKnowledgeTables {
		policies, err := db.Select[struct {
			PolicyName string  `db:"policyname"`
			Cmd        string  `db:"cmd"`
			Qual       *string `db:"qual"`
			WithCheck  *string `db:"with_check"`
		}](ctx, `
			SELECT policyname, cmd, qual, with_check
			FROM pg_policies
			WHERE schemaname = 'public' AND tablename = ?
		`, table)
		if err != nil {
			t.Fatalf("query pg_policies for %s: %v", table, err)
		}
		if len(policies) != 4 {
			t.Fatalf("expected 4 explicit policies on %s, got %d (%+v)", table, len(policies), policies)
		}

		byCmd := make(map[string]struct {
			name      string
			qual      *string
			withCheck *string
		}, 4)
		for _, p := range policies {
			byCmd[p.Cmd] = struct {
				name      string
				qual      *string
				withCheck *string
			}{p.PolicyName, p.Qual, p.WithCheck}
		}

		expectedNames := map[string]string{
			"SELECT": table + "_select_tenant",
			"INSERT": table + "_insert_tenant",
			"UPDATE": table + "_update_tenant",
			"DELETE": table + "_delete_tenant",
		}
		for cmd, wantName := range expectedNames {
			got, ok := byCmd[cmd]
			if !ok {
				t.Fatalf("%s missing %s policy", table, cmd)
			}
			if got.name != wantName {
				t.Fatalf("%s %s policy name = %q, want %q", table, cmd, got.name, wantName)
			}
			switch cmd {
			case "SELECT", "DELETE":
				if got.qual == nil || !strings.Contains(*got.qual, "app.current_tenant_id") {
					t.Fatalf("%s.%s missing app.current_tenant_id USING expr: %+v", table, cmd, got.qual)
				}
			case "INSERT":
				if got.withCheck == nil || !strings.Contains(*got.withCheck, "app.current_tenant_id") {
					t.Fatalf("%s.%s missing app.current_tenant_id WITH CHECK expr: %+v", table, cmd, got.withCheck)
				}
			case "UPDATE":
				if got.qual == nil || !strings.Contains(*got.qual, "app.current_tenant_id") ||
					got.withCheck == nil || !strings.Contains(*got.withCheck, "app.current_tenant_id") {
					t.Fatalf("%s.UPDATE missing app.current_tenant_id USING/WITH CHECK: %+v", table, got)
				}
			}
		}
	}

	// 3. Assert krm_app retains all four false privilege flags and has no CREATE in public.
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
		t.Fatalf("krm_app violates least-privilege invariants: %+v", roleFlags)
	}

	// 4. Assert public contains no SECURITY DEFINER functions.
	secDefFuncs, err := db.Select[string](ctx, `
		SELECT p.proname
		FROM pg_proc p
		JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = 'public'
		  AND p.prosecdef = TRUE
	`)
	if err != nil {
		t.Fatalf("query public SECURITY DEFINER functions: %v", err)
	}
	if len(secDefFuncs) != 0 {
		t.Fatalf("expected 0 SECURITY DEFINER functions in public, got %v", secDefFuncs)
	}
}
