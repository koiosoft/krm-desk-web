package feature_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/database/migrations"
	"app/database/seeders"
	"app/tests"
)

func TestWebhookRoutingIndexesSchemaConstraintsTriggersAndRLS(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	registered := false
	for _, m := range migrations.All {
		if m.Name == "2024_01_01_000130_create_webhook_routing_indexes" {
			registered = true
			break
		}
	}
	if !registered {
		t.Fatalf("migration 2024_01_01_000130_create_webhook_routing_indexes not registered in migrations.All")
	}

	type columnInfo struct {
		ColumnName string `db:"column_name"`
		DataType   string `db:"data_type"`
		IsNullable string `db:"is_nullable"`
	}

	assertExactColumns := func(table string, want []columnInfo) {
		t.Helper()
		cols, err := db.Select[columnInfo](ctx, `
			SELECT column_name, data_type, is_nullable
			FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = ?
			ORDER BY ordinal_position
		`, table)
		if err != nil {
			t.Fatalf("query %s columns: %v", table, err)
		}
		if len(cols) != len(want) {
			t.Fatalf("%s columns count = %d (%+v), want %d (%+v)", table, len(cols), cols, len(want), want)
		}
		for i := range want {
			if cols[i] != want[i] {
				t.Fatalf("%s column[%d] = %+v, want %+v", table, i, cols[i], want[i])
			}
		}
	}

	assertExactColumns("webhook_tenants", []columnInfo{
		{ColumnName: "tenant_id", DataType: "bigint", IsNullable: "NO"},
		{ColumnName: "tenant_uuid", DataType: "uuid", IsNullable: "NO"},
		{ColumnName: "is_active", DataType: "boolean", IsNullable: "NO"},
	})

	assertExactColumns("webhook_endpoints", []columnInfo{
		{ColumnName: "inbox_id", DataType: "bigint", IsNullable: "NO"},
		{ColumnName: "tenant_id", DataType: "bigint", IsNullable: "NO"},
		{ColumnName: "inbox_uuid", DataType: "uuid", IsNullable: "NO"},
		{ColumnName: "channel", DataType: "text", IsNullable: "NO"},
		{ColumnName: "is_active", DataType: "boolean", IsNullable: "NO"},
		{ColumnName: "deleted_at", DataType: "timestamp with time zone", IsNullable: "YES"},
	})

	// Verify primary keys and unique constraints.
	assertConstraints := func(table, wantPK, wantUnique string) {
		t.Helper()
		constraints, err := db.Select[struct {
			ConType string `db:"contype"`
			Cols    string `db:"cols"`
		}](ctx, `
			SELECT c.contype::text AS contype,
				string_agg(a.attname, ',' ORDER BY u.ord) AS cols
			FROM pg_constraint c
			JOIN unnest(c.conkey) WITH ORDINALITY AS u(attnum, ord) ON true
			JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = u.attnum
			WHERE c.conrelid = ('public.' || ?)::regclass
			  AND c.contype IN ('p', 'u')
			GROUP BY c.oid, c.contype
		`, table)
		if err != nil {
			t.Fatalf("query pk/unique constraints on %s: %v", table, err)
		}
		var gotPK, gotUnique string
		for _, con := range constraints {
			switch con.ConType {
			case "p":
				gotPK = con.Cols
			case "u":
				gotUnique = con.Cols
			}
		}
		if gotPK != wantPK {
			t.Fatalf("%s primary key = %q, want %q", table, gotPK, wantPK)
		}
		if gotUnique != wantUnique {
			t.Fatalf("%s unique constraint = %q, want %q", table, gotUnique, wantUnique)
		}
	}

	assertConstraints("webhook_tenants", "tenant_id", "tenant_uuid")
	assertConstraints("webhook_endpoints", "inbox_id", "inbox_uuid")

	// Verify cascading foreign keys.
	assertCascadingFKs := func(table string, wantTables []string) {
		t.Helper()
		fks, err := db.Select[struct {
			RefTable    string `db:"ref_table"`
			ConfDelType string `db:"confdeltype"`
		}](ctx, `
			SELECT confrelid::regclass::text AS ref_table, confdeltype::text AS confdeltype
			FROM pg_constraint
			WHERE conrelid = ('public.' || ?)::regclass AND contype = 'f'
		`, table)
		if err != nil {
			t.Fatalf("query foreign keys on %s: %v", table, err)
		}
		byTable := make(map[string]string, len(fks))
		for _, fk := range fks {
			byTable[fk.RefTable] = fk.ConfDelType
		}
		for _, ref := range wantTables {
			if byTable[ref] != "c" {
				t.Fatalf("%s expected ON DELETE CASCADE ('c') FK to %s, got %q (all=%+v)", table, ref, byTable[ref], fks)
			}
		}
	}

	assertCascadingFKs("webhook_tenants", []string{"tenants"})
	assertCascadingFKs("webhook_endpoints", []string{"inboxes", "tenants"})

	// Verify RLS is NOT enabled on either webhook routing index table.
	for _, table := range []string{"webhook_tenants", "webhook_endpoints"} {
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
		if rlsFlags.RelRowSecurity || rlsFlags.RelForceRowSecurity {
			t.Fatalf("expected RLS disabled on %s, got %+v", table, rlsFlags)
		}
	}

	// Verify krm_app retains rolbypassrls = false.
	bypassRLS, err := db.SelectOne[bool](ctx, "SELECT rolbypassrls FROM pg_roles WHERE rolname = 'krm_app'")
	if err != nil {
		t.Fatalf("query krm_app rolbypassrls: %v", err)
	}
	if bypassRLS {
		t.Fatalf("expected krm_app.rolbypassrls = false, got true")
	}

	// Verify AFTER INSERT OR UPDATE triggers exist on tenants and inboxes and do not query RLS tables.
	for _, tc := range []struct {
		table   string
		trigger string
	}{
		{table: "tenants", trigger: "tenants_sync_webhook_tenant"},
		{table: "inboxes", trigger: "inboxes_sync_webhook_endpoint"},
	} {
		def, err := db.SelectOne[string](ctx, `
			SELECT pg_get_triggerdef(t.oid)
			FROM pg_trigger t
			WHERE t.tgrelid = ('public.' || ?)::regclass
			  AND t.tgname = ?
			  AND NOT t.tgisinternal
		`, tc.table, tc.trigger)
		if err != nil {
			t.Fatalf("query trigger %s on %s: %v", tc.trigger, tc.table, err)
		}
		if !strings.Contains(def, "AFTER INSERT OR UPDATE") {
			t.Fatalf("trigger %s unexpected definition: %s", tc.trigger, def)
		}
	}

	// Verify idempotent seeders (Koiosoft twice, Demo twice) succeed with triggers active.
	t.Setenv("KRM_ADMIN_EMAIL", "admin@koiosoft.test")
	t.Setenv("KRM_ADMIN_PASSWORD", "valid-password-123")
	t.Setenv("KRM_ADMIN_NAME", "KOIOSOFT Admin")

	if err := seeders.SeedKoiosoft(ctx); err != nil {
		t.Fatalf("first SeedKoiosoft failed: %v", err)
	}
	if err := seeders.SeedKoiosoft(ctx); err != nil {
		t.Fatalf("second SeedKoiosoft failed: %v", err)
	}
	if err := seeders.SeedDemo(ctx); err != nil {
		t.Fatalf("first SeedDemo failed: %v", err)
	}
	if err := seeders.SeedDemo(ctx); err != nil {
		t.Fatalf("second SeedDemo failed: %v", err)
	}

	client.AssertDatabaseCount("webhook_tenants", 2)

	type seededTenant struct {
		ID       int64  `db:"id"`
		UUID     string `db:"uuid"`
		IsActive bool   `db:"is_active"`
	}
	var koioTenant, demoTenant seededTenant
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
			return err
		}
		var err error
		koioTenant, err = db.SelectOne[seededTenant](txCtx, "SELECT id, uuid::text AS uuid, is_active FROM tenants WHERE slug = 'koiosoft'")
		if err != nil {
			return err
		}
		demoTenant, err = db.SelectOne[seededTenant](txCtx, "SELECT id, uuid::text AS uuid, is_active FROM tenants WHERE slug = 'demo'")
		if err != nil {
			return err
		}
		_, err = db.Exec(txCtx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY")
		return err
	}); err != nil {
		t.Fatalf("read seeded tenants: %v", err)
	}

	for _, want := range []seededTenant{koioTenant, demoTenant} {
		got, err := db.SelectOne[struct {
			TenantID   int64  `db:"tenant_id"`
			TenantUUID string `db:"tenant_uuid"`
			IsActive   bool   `db:"is_active"`
		}](ctx, "SELECT tenant_id, tenant_uuid::text AS tenant_uuid, is_active FROM webhook_tenants WHERE tenant_id = ?", want.ID)
		if err != nil {
			t.Fatalf("query webhook_tenants for tenant %d: %v", want.ID, err)
		}
		if got.TenantUUID != want.UUID || got.IsActive != want.IsActive {
			t.Fatalf("webhook_tenants row %+v != expected %+v", got, want)
		}
	}

	// Verify tenant UPDATE syncs webhook_tenants.is_active.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "UPDATE tenants SET is_active = FALSE WHERE id = ?", demoTenant.ID); err != nil {
			return err
		}
		_, err := db.Exec(txCtx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY")
		return err
	}); err != nil {
		t.Fatalf("deactivate demo tenant: %v", err)
	}

	demoActive, err := db.SelectOne[bool](ctx, "SELECT is_active FROM webhook_tenants WHERE tenant_id = ?", demoTenant.ID)
	if err != nil {
		t.Fatalf("query deactivated webhook_tenants: %v", err)
	}
	if demoActive {
		t.Fatalf("expected webhook_tenants.is_active = false after tenant update")
	}

	// Drop to krm_app (without granting anything on webhook_tenants or webhook_endpoints in the test)
	// and verify unscoped SELECT on webhook indexes plus trigger sync on inbox INSERT/UPDATE under krm_app.
	var inboxID int64
	var inboxUUID string
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		for _, stmt := range []string{
			"GRANT USAGE ON SCHEMA public TO krm_app",
			"GRANT USAGE, SELECT ON SEQUENCE inboxes_id_seq TO krm_app",
			"GRANT SELECT, INSERT, UPDATE ON TABLE inboxes TO krm_app",
			"SELECT set_config('app.current_tenant_id', '', true)",
			"SELECT set_config('app.current_user_id', '', true)",
			"SET LOCAL ROLE krm_app",
		} {
			if _, err := db.Exec(txCtx, stmt); err != nil {
				return fmt.Errorf("setup krm_app (%s): %w", stmt, err)
			}
		}

		// Unscoped SELECT on webhook_tenants succeeds without app.current_tenant_id.
		wtCount, err := db.SelectOne[int64](txCtx, "SELECT count(*) FROM webhook_tenants WHERE tenant_uuid = ?", koioTenant.UUID)
		if err != nil {
			return fmt.Errorf("unscoped select webhook_tenants under krm_app: %w", err)
		}
		if wtCount != 1 {
			return fmt.Errorf("expected 1 webhook_tenants row, got %d", wtCount)
		}

		// Set tenant context for RLS on inboxes, then insert and update an inbox as krm_app.
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", koioTenant.ID)); err != nil {
			return err
		}
		inserted, err := db.SelectOne[struct {
			ID   int64  `db:"id"`
			UUID string `db:"uuid"`
		}](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, is_active, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'WA Inbox', 'whatsapp', 'super-secret-cfg', 'super-secret-hook', TRUE, NOW(), NOW())
			RETURNING id, uuid::text AS uuid
		`, koioTenant.ID)
		if err != nil {
			return fmt.Errorf("insert inbox under krm_app: %w", err)
		}
		inboxID = inserted.ID
		inboxUUID = inserted.UUID

		// Clear tenant context and look up webhook_endpoints without RLS.
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
			return err
		}
		ep, err := db.SelectOne[struct {
			InboxID   int64   `db:"inbox_id"`
			TenantID  int64   `db:"tenant_id"`
			InboxUUID string  `db:"inbox_uuid"`
			Channel   string  `db:"channel"`
			IsActive  bool    `db:"is_active"`
			DeletedAt *string `db:"deleted_at"`
		}](txCtx, "SELECT inbox_id, tenant_id, inbox_uuid::text AS inbox_uuid, channel, is_active, deleted_at::text AS deleted_at FROM webhook_endpoints WHERE inbox_uuid = ?", inboxUUID)
		if err != nil {
			return fmt.Errorf("unscoped select webhook_endpoints under krm_app: %w", err)
		}
		if ep.InboxID != inboxID || ep.TenantID != koioTenant.ID || ep.Channel != "whatsapp" || !ep.IsActive || ep.DeletedAt != nil {
			return fmt.Errorf("unexpected webhook_endpoints row after insert: %+v", ep)
		}

		// Update inbox (toggle is_active, soft delete, change channel) as krm_app.
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", koioTenant.ID)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			UPDATE inboxes
			SET channel = 'meta', is_active = FALSE, deleted_at = NOW()
			WHERE id = ?
		`, inboxID); err != nil {
			return fmt.Errorf("update inbox under krm_app: %w", err)
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
			return err
		}
		epUpdated, err := db.SelectOne[struct {
			Channel   string  `db:"channel"`
			IsActive  bool    `db:"is_active"`
			DeletedAt *string `db:"deleted_at"`
		}](txCtx, "SELECT channel, is_active, deleted_at::text AS deleted_at FROM webhook_endpoints WHERE inbox_id = ?", inboxID)
		if err != nil {
			return err
		}
		if epUpdated.Channel != "meta" || epUpdated.IsActive || epUpdated.DeletedAt == nil {
			return fmt.Errorf("unexpected webhook_endpoints row after update: %+v", epUpdated)
		}

		return nil
	}); err != nil {
		t.Fatalf("krm_app trigger and unscoped lookup checks failed: %v", err)
	}
	if _, err := db.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatalf("reset role after krm_app checks: %v", err)
	}

	// Verify cascading delete on inboxes and tenants.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", koioTenant.ID)); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "DELETE FROM inboxes WHERE id = ?", inboxID); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("delete inbox: %v", err)
	}
	client.AssertDatabaseCount("webhook_endpoints", 0)

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "DELETE FROM tenants WHERE id = ?", demoTenant.ID); err != nil {
			return err
		}
		_, err := db.Exec(txCtx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY")
		return err
	}); err != nil {
		t.Fatalf("delete demo tenant: %v", err)
	}
	client.AssertDatabaseCount("webhook_tenants", 1)
}

func TestWebhookRoutingIndexesBackfillAndForceRLSRestoration(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	var runMigration func(context.Context) error
	for _, m := range migrations.All {
		if m.Name == "2024_01_01_000130_create_webhook_routing_indexes" {
			runMigration = m.Run
			break
		}
	}
	if runMigration == nil {
		t.Fatalf("migration 2024_01_01_000130_create_webhook_routing_indexes not found")
	}

	errSentinel := errors.New("rollback replay")
	replayErr := db.Transaction(ctx, func(txCtx context.Context) error {
		for _, stmt := range []string{
			"DROP TRIGGER tenants_sync_webhook_tenant ON tenants;",
			"DROP TRIGGER inboxes_sync_webhook_endpoint ON inboxes;",
			"DROP FUNCTION sync_webhook_tenant();",
			"DROP FUNCTION sync_webhook_endpoint();",
			"DROP TABLE webhook_endpoints;",
			"DROP TABLE webhook_tenants;",
		} {
			if _, err := db.Exec(txCtx, stmt); err != nil {
				return fmt.Errorf("reset schema (%s): %w", stmt, err)
			}
		}

		// Seed multi-tenant rows before running the migration backfill.
		if _, err := db.Exec(txCtx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
			return err
		}
		t1ID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
			VALUES (gen_random_uuid(), 'Backfill T1', 'bf-t1', '#111111', '#222222', TRUE, NOW(), NOW())
			RETURNING id
		`)
		if err != nil {
			return err
		}
		t2ID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
			VALUES (gen_random_uuid(), 'Backfill T2', 'bf-t2', '#333333', '#444444', FALSE, NOW(), NOW())
			RETURNING id
		`)
		if err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t1ID)); err != nil {
			return err
		}
		i1ID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, is_active, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'BF Inbox 1', 'whatsapp', 'enc1', 'sec1', TRUE, NOW(), NOW())
			RETURNING id
		`, t1ID)
		if err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t2ID)); err != nil {
			return err
		}
		i2ID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, is_active, deleted_at, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'BF Inbox 2', 'email', 'enc2', 'sec2', FALSE, NOW(), NOW(), NOW())
			RETURNING id
		`, t2ID)
		if err != nil {
			return err
		}

		// Clear tenant/user context before running migration to prove transactional NO FORCE RLS backfill works.
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_user_id', '', true)"); err != nil {
			return err
		}

		if err := runMigration(txCtx); err != nil {
			return fmt.Errorf("run webhook routing indexes migration: %w", err)
		}

		// Verify FORCE ROW LEVEL SECURITY is restored on both tenants and inboxes.
		for _, table := range []string{"tenants", "inboxes"} {
			rls, err := db.SelectOne[struct {
				RelRowSecurity      bool `db:"relrowsecurity"`
				RelForceRowSecurity bool `db:"relforcerowsecurity"`
			}](txCtx, `
				SELECT relrowsecurity, relforcerowsecurity
				FROM pg_class
				WHERE oid = ('public.' || ?)::regclass
			`, table)
			if err != nil {
				return fmt.Errorf("query pg_class for %s: %w", table, err)
			}
			if !rls.RelRowSecurity || !rls.RelForceRowSecurity {
				return fmt.Errorf("expected RLS enabled and forced on %s after migration, got %+v", table, rls)
			}
		}

		// Verify both tenants and both inboxes were backfilled.
		wtCount, err := db.SelectOne[int64](txCtx, "SELECT count(*) FROM webhook_tenants WHERE tenant_id IN (?, ?)", t1ID, t2ID)
		if err != nil {
			return err
		}
		if wtCount != 2 {
			return fmt.Errorf("expected 2 backfilled webhook_tenants rows, got %d", wtCount)
		}

		t2Active, err := db.SelectOne[bool](txCtx, "SELECT is_active FROM webhook_tenants WHERE tenant_id = ?", t2ID)
		if err != nil {
			return err
		}
		if t2Active {
			return fmt.Errorf("expected backfilled tenant %d is_active = false", t2ID)
		}

		weCount, err := db.SelectOne[int64](txCtx, "SELECT count(*) FROM webhook_endpoints WHERE inbox_id IN (?, ?)", i1ID, i2ID)
		if err != nil {
			return err
		}
		if weCount != 2 {
			return fmt.Errorf("expected 2 backfilled webhook_endpoints rows, got %d", weCount)
		}

		ep2, err := db.SelectOne[struct {
			TenantID  int64   `db:"tenant_id"`
			Channel   string  `db:"channel"`
			IsActive  bool    `db:"is_active"`
			DeletedAt *string `db:"deleted_at"`
		}](txCtx, "SELECT tenant_id, channel, is_active, deleted_at::text AS deleted_at FROM webhook_endpoints WHERE inbox_id = ?", i2ID)
		if err != nil {
			return err
		}
		if ep2.TenantID != t2ID || ep2.Channel != "email" || ep2.IsActive || ep2.DeletedAt == nil {
			return fmt.Errorf("unexpected backfilled webhook_endpoints row for inbox %d: %+v", i2ID, ep2)
		}

		return errSentinel
	})
	if !errors.Is(replayErr, errSentinel) {
		t.Fatalf("migration replay failed: %v", replayErr)
	}
}
