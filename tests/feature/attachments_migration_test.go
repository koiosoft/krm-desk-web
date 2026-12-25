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

type attachmentTestTenantFixtures struct {
	tenantID       int64
	conversationID int64
	messageID      int64
}

func seedAttachmentTestParents(t *testing.T, ctx context.Context, suffix string) attachmentTestTenantFixtures {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, "Attachment Tenant "+suffix, "att-tenant-"+suffix)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", suffix, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	var fix attachmentTestTenantFixtures
	fix.tenantID = tenantID

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", tenantID)); err != nil {
			return err
		}
		inboxID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'whatsapp', 'enc', 'sec', NOW(), NOW())
			RETURNING id
		`, tenantID, "Inbox "+suffix)
		if err != nil {
			return err
		}
		contactID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, NOW(), NOW())
			RETURNING id
		`, tenantID, "Contact "+suffix)
		if err != nil {
			return err
		}
		fix.conversationID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
			RETURNING id
		`, tenantID, inboxID, contactID)
		if err != nil {
			return err
		}
		fix.messageID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO messages (tenant_id, uuid, conversation_id, direction, sender_type, body, delivery_status, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'inbound', 'contact', 'Hello', 'sent', NOW(), NOW())
			RETURNING id
		`, tenantID, fix.conversationID)
		return err
	}); err != nil {
		t.Fatalf("seed attachment parent fixtures %s: %v", suffix, err)
	}

	return fix
}

func TestAttachmentsMigrationSchemaConstraintsIndexesAndRLS(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	registered := false
	for _, m := range migrations.All {
		if m.Name == "2024_01_01_000120_create_attachments_table" {
			registered = true
			break
		}
	}
	if !registered {
		t.Fatalf("migration 2024_01_01_000120_create_attachments_table not registered in migrations.All")
	}

	type columnInfo struct {
		ColumnName    string  `db:"column_name"`
		DataType      string  `db:"data_type"`
		IsNullable    string  `db:"is_nullable"`
		IsIdentity    string  `db:"is_identity"`
		ColumnDefault *string `db:"column_default"`
	}
	cols, err := db.Select[columnInfo](ctx, `
		SELECT column_name, data_type, is_nullable, is_identity, column_default
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'attachments'
		ORDER BY ordinal_position
	`)
	if err != nil {
		t.Fatalf("query attachments columns: %v", err)
	}

	colMap := make(map[string]columnInfo, len(cols))
	for _, c := range cols {
		colMap[c.ColumnName] = c
	}

	idCol, ok := colMap["id"]
	if !ok || idCol.DataType != "bigint" || idCol.IsIdentity != "YES" || idCol.IsNullable != "NO" {
		t.Fatalf("unexpected id column definition: %+v", idCol)
	}

	expectedTypes := map[string]struct {
		dataType   string
		isNullable string
	}{
		"tenant_id":         {"bigint", "NO"},
		"uuid":              {"uuid", "NO"},
		"conversation_id":   {"bigint", "NO"},
		"message_id":        {"bigint", "NO"},
		"storage_disk":      {"text", "NO"},
		"storage_path":      {"text", "NO"},
		"original_filename": {"text", "NO"},
		"mime_type":         {"text", "NO"},
		"size_bytes":        {"bigint", "NO"},
		"external_media_id": {"text", "YES"},
		"status":            {"text", "NO"},
		"last_error":        {"text", "YES"},
		"created_at":        {"timestamp with time zone", "NO"},
		"updated_at":        {"timestamp with time zone", "NO"},
	}
	for name, want := range expectedTypes {
		got, exists := colMap[name]
		if !exists {
			t.Fatalf("missing column %q on attachments", name)
		}
		if got.DataType != want.dataType || got.IsNullable != want.isNullable {
			t.Fatalf("column %q = (%s, nullable=%s), want (%s, nullable=%s)",
				name, got.DataType, got.IsNullable, want.dataType, want.isNullable)
		}
	}

	if colMap["storage_disk"].ColumnDefault == nil || !strings.Contains(*colMap["storage_disk"].ColumnDefault, "local") {
		t.Fatalf("unexpected storage_disk default: %+v", colMap["storage_disk"].ColumnDefault)
	}
	if colMap["status"].ColumnDefault == nil || !strings.Contains(*colMap["status"].ColumnDefault, "ready") {
		t.Fatalf("unexpected status default: %+v", colMap["status"].ColumnDefault)
	}

	// Verify cascading foreign keys to tenants, conversations, and messages.
	fks, err := db.Select[struct {
		RefTable    string `db:"ref_table"`
		ConfDelType string `db:"confdeltype"`
	}](ctx, `
		SELECT confrelid::regclass::text AS ref_table, confdeltype::text AS confdeltype
		FROM pg_constraint
		WHERE conrelid = 'public.attachments'::regclass AND contype = 'f'
	`)
	if err != nil {
		t.Fatalf("query foreign keys on attachments: %v", err)
	}
	fkByTable := make(map[string]string, len(fks))
	for _, fk := range fks {
		fkByTable[fk.RefTable] = fk.ConfDelType
	}
	for _, refTable := range []string{"tenants", "conversations", "messages"} {
		if fkByTable[refTable] != "c" {
			t.Fatalf("expected ON DELETE CASCADE ('c') FK to %s, got %q (all=%+v)", refTable, fkByTable[refTable], fks)
		}
	}

	// Verify indexes.
	indexes, err := db.Select[struct {
		IndexName string `db:"indexname"`
		IndexDef  string `db:"indexdef"`
	}](ctx, `
		SELECT indexname, indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'attachments'
	`)
	if err != nil {
		t.Fatalf("query pg_indexes on attachments: %v", err)
	}
	idxDefs := make(map[string]string, len(indexes))
	for _, idx := range indexes {
		idxDefs[idx.IndexName] = idx.IndexDef
	}
	if def := idxDefs["attachments_tenant_id_message_id_index"]; !strings.Contains(def, "(tenant_id, message_id)") {
		t.Fatalf("unexpected (tenant_id, message_id) index: %q", def)
	}
	if def := idxDefs["attachments_tenant_id_conversation_id_created_at_index"]; !strings.Contains(def, "(tenant_id, conversation_id, created_at)") {
		t.Fatalf("unexpected (tenant_id, conversation_id, created_at) index: %q", def)
	}
	if def := idxDefs["attachments_tenant_id_external_media_id_unique"]; !strings.Contains(def, "CREATE UNIQUE INDEX") ||
		!strings.Contains(def, "(tenant_id, external_media_id)") ||
		!strings.Contains(def, "WHERE (external_media_id IS NOT NULL)") {
		t.Fatalf("unexpected partial unique external_media_id index: %q", def)
	}

	// Verify RLS enabled + forced and 4 explicit policies.
	rlsFlags, err := db.SelectOne[struct {
		RelRowSecurity      bool `db:"relrowsecurity"`
		RelForceRowSecurity bool `db:"relforcerowsecurity"`
	}](ctx, `
		SELECT relrowsecurity, relforcerowsecurity
		FROM pg_class
		WHERE oid = 'public.attachments'::regclass
	`)
	if err != nil {
		t.Fatalf("query pg_class for attachments: %v", err)
	}
	if !rlsFlags.RelRowSecurity || !rlsFlags.RelForceRowSecurity {
		t.Fatalf("expected RLS enabled and forced on attachments, got %+v", rlsFlags)
	}

	policies, err := db.Select[struct {
		PolicyName string  `db:"policyname"`
		Cmd        string  `db:"cmd"`
		Qual       *string `db:"qual"`
		WithCheck  *string `db:"with_check"`
	}](ctx, `
		SELECT policyname, cmd, qual, with_check
		FROM pg_policies
		WHERE schemaname = 'public' AND tablename = 'attachments'
	`)
	if err != nil {
		t.Fatalf("query pg_policies for attachments: %v", err)
	}
	policyByCmd := make(map[string]struct {
		qual      *string
		withCheck *string
	}, len(policies))
	for _, p := range policies {
		policyByCmd[p.Cmd] = struct {
			qual      *string
			withCheck *string
		}{p.Qual, p.WithCheck}
	}
	for _, cmd := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
		p, exists := policyByCmd[cmd]
		if !exists {
			t.Fatalf("missing %s policy on attachments: %+v", cmd, policies)
		}
		switch cmd {
		case "SELECT", "DELETE":
			if p.qual == nil || !strings.Contains(*p.qual, "app.current_tenant_id") {
				t.Fatalf("%s policy missing tenant USING expression: %+v", cmd, p.qual)
			}
		case "INSERT":
			if p.withCheck == nil || !strings.Contains(*p.withCheck, "app.current_tenant_id") {
				t.Fatalf("INSERT policy missing tenant WITH CHECK expression: %+v", p.withCheck)
			}
		case "UPDATE":
			if p.qual == nil || !strings.Contains(*p.qual, "app.current_tenant_id") ||
				p.withCheck == nil || !strings.Contains(*p.withCheck, "app.current_tenant_id") {
				t.Fatalf("UPDATE policy missing tenant USING/WITH CHECK expression: %+v", p)
			}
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

	// Seed parent fixtures for two tenants before dropping privileges to krm_app.
	t1 := seedAttachmentTestParents(t, ctx, "one")
	t2 := seedAttachmentTestParents(t, ctx, "two")

	// Drop to krm_app WITHOUT granting anything on attachments/attachments_id_seq in the test
	// to prove the migration itself granted the required table & identity sequence privileges.
	if _, err := db.Exec(ctx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
		t.Fatalf("reset app.current_tenant_id: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("set local role krm_app: %v", err)
	}

	// Unscoped insert under krm_app must fail RLS.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		_, err := db.Exec(txCtx, `
			INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_path, original_filename, mime_type, size_bytes)
			VALUES (?, gen_random_uuid(), ?, ?, 't1/unscoped.png', 'unscoped.png', 'image/png', 100)
		`, t1.tenantID, t1.conversationID, t1.messageID)
		return err
	}); err == nil {
		t.Fatalf("expected unscoped insert into attachments under krm_app to fail RLS")
	}

	// Tenant 1 insert without explicit id must succeed and allocate id via identity sequence.
	var t1AttID int64
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t1.tenantID)); err != nil {
			return err
		}
		var err error
		t1AttID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_path, original_filename, mime_type, size_bytes)
			VALUES (?, gen_random_uuid(), ?, ?, 't1/file1.png', 'file1.png', 'image/png', 0)
			RETURNING id
		`, t1.tenantID, t1.conversationID, t1.messageID)
		if err != nil {
			return fmt.Errorf("insert attachment under krm_app without explicit id: %w", err)
		}
		if t1AttID <= 0 {
			return fmt.Errorf("expected positive generated id, got %d", t1AttID)
		}

		// Verify defaults applied.
		row, err := db.SelectOne[struct {
			StorageDisk string `db:"storage_disk"`
			Status      string `db:"status"`
		}](txCtx, "SELECT storage_disk, status FROM attachments WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if row.StorageDisk != "local" || row.Status != "ready" {
			return fmt.Errorf("unexpected defaults: %+v", row)
		}

		// Multiple NULL external_media_id rows are allowed.
		if _, err := db.Exec(txCtx, `
			INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_disk, storage_path, original_filename, mime_type, size_bytes, status)
			VALUES (?, gen_random_uuid(), ?, ?, 's3', 't1/file2.pdf', 'file2.pdf', 'application/pdf', 2048, 'pending')
		`, t1.tenantID, t1.conversationID, t1.messageID); err != nil {
			return err
		}

		// Non-null external_media_id uniqueness within tenant.
		if _, err := db.Exec(txCtx, `
			INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_path, original_filename, mime_type, size_bytes, external_media_id)
			VALUES (?, gen_random_uuid(), ?, ?, 't1/ext1.jpg', 'ext1.jpg', 'image/jpeg', 512, 'media-123')
		`, t1.tenantID, t1.conversationID, t1.messageID); err != nil {
			return err
		}
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, `
				INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_path, original_filename, mime_type, size_bytes, external_media_id)
				VALUES (?, gen_random_uuid(), ?, ?, 't1/ext2.jpg', 'ext2.jpg', 'image/jpeg', 512, 'media-123')
			`, t1.tenantID, t1.conversationID, t1.messageID)
			return err
		}); err == nil {
			return fmt.Errorf("expected duplicate (tenant_id, external_media_id) to fail")
		}

		// Check constraint enforcement (invalid storage_disk, negative size_bytes, invalid status).
		invalidInserts := []struct {
			name string
			sql  string
			args []any
		}{
			{
				name: "storage_disk",
				sql:  `INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_disk, storage_path, original_filename, mime_type, size_bytes) VALUES (?, gen_random_uuid(), ?, ?, 'gcs', 'p', 'f', 'text/plain', 1)`,
				args: []any{t1.tenantID, t1.conversationID, t1.messageID},
			},
			{
				name: "size_bytes",
				sql:  `INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_path, original_filename, mime_type, size_bytes) VALUES (?, gen_random_uuid(), ?, ?, 'p', 'f', 'text/plain', -1)`,
				args: []any{t1.tenantID, t1.conversationID, t1.messageID},
			},
			{
				name: "status",
				sql:  `INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_path, original_filename, mime_type, size_bytes, status) VALUES (?, gen_random_uuid(), ?, ?, 'p', 'f', 'text/plain', 1, 'deleted')`,
				args: []any{t1.tenantID, t1.conversationID, t1.messageID},
			},
		}
		for _, tc := range invalidInserts {
			if err := db.Transaction(txCtx, func(subCtx context.Context) error {
				_, err := db.Exec(subCtx, tc.sql, tc.args...)
				return err
			}); err == nil {
				return fmt.Errorf("expected check constraint %s violation", tc.name)
			}
		}

		// Cross-tenant INSERT must fail RLS WITH CHECK.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, `
				INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_path, original_filename, mime_type, size_bytes)
				VALUES (?, gen_random_uuid(), ?, ?, 't2/cross.png', 'cross.png', 'image/png', 10)
			`, t2.tenantID, t2.conversationID, t2.messageID)
			return err
		}); err == nil {
			return fmt.Errorf("expected cross-tenant insert to fail RLS")
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 1 attachment checks failed: %v", err)
	}

	// Tenant 2 cannot see, update, or delete Tenant 1's attachment, and can reuse external_media_id 'media-123'.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t2.tenantID)); err != nil {
			return err
		}

		count, err := db.SelectOne[int64](txCtx, "SELECT count(*) FROM attachments WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("expected tenant 2 to see 0 rows for tenant 1 attachment, got %d", count)
		}

		upd, err := db.Exec(txCtx, "UPDATE attachments SET status = 'failed' WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if rows, _ := upd.RowsAffected(); rows != 0 {
			return fmt.Errorf("expected 0 rows updated cross-tenant, got %d", rows)
		}

		del, err := db.Exec(txCtx, "DELETE FROM attachments WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if rows, _ := del.RowsAffected(); rows != 0 {
			return fmt.Errorf("expected 0 rows deleted cross-tenant, got %d", rows)
		}

		// Same external_media_id in a different tenant must be allowed.
		if _, err := db.Exec(txCtx, `
			INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_path, original_filename, mime_type, size_bytes, external_media_id)
			VALUES (?, gen_random_uuid(), ?, ?, 't2/ext1.jpg', 'ext1.jpg', 'image/jpeg', 512, 'media-123')
		`, t2.tenantID, t2.conversationID, t2.messageID); err != nil {
			return fmt.Errorf("expected external_media_id in tenant 2 to succeed: %w", err)
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 2 isolation checks failed: %v", err)
	}
}
