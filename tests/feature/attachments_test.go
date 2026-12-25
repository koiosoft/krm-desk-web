package feature_test

import (
	"context"
	"fmt"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/models"
	"app/services"
	"app/tests"
)

type attachmentsRLSTenantFixture struct {
	tenantID       int64
	conversationID int64
	messageID      int64
}

func seedAttachmentsRLSTenantFixture(t *testing.T, ctx context.Context, suffix string) attachmentsRLSTenantFixture {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, "Attachments RLS Tenant "+suffix, "attachments-rls-"+suffix)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", suffix, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	fix := attachmentsRLSTenantFixture{tenantID: tenantID}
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
		t.Fatalf("seed attachments RLS tenant fixture %s: %v", suffix, err)
	}

	return fix
}

func switchToKrmAppRole(t *testing.T, ctx context.Context) {
	t.Helper()

	bypassRLS, err := db.SelectOne[bool](ctx, "SELECT rolbypassrls FROM pg_roles WHERE rolname = 'krm_app'")
	if err != nil {
		t.Fatalf("query krm_app rolbypassrls: %v", err)
	}
	if bypassRLS {
		t.Fatalf("expected krm_app.rolbypassrls = false, got true")
	}

	if _, err := db.Exec(ctx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
		t.Fatalf("reset app.current_tenant_id: %v", err)
	}
	if _, err := db.Exec(ctx, "SET LOCAL ROLE krm_app"); err != nil {
		t.Fatalf("set local role krm_app: %v", err)
	}

	currentRole, err := db.SelectOne[string](ctx, "SELECT current_user")
	if err != nil {
		t.Fatalf("read current_user: %v", err)
	}
	if currentRole != "krm_app" {
		t.Fatalf("expected active role krm_app, got %q", currentRole)
	}
}

func TestAttachmentsRLSIsolationAndIdentityInsertUnderKrmApp(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t1 := seedAttachmentsRLSTenantFixture(t, ctx, "t1")
	t2 := seedAttachmentsRLSTenantFixture(t, ctx, "t2")

	switchToKrmAppRole(t, ctx)

	// Identity insertion without an explicit id succeeds for each tenant under krm_app.
	var t1AttID, t2AttID int64
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t1.tenantID)); err != nil {
			return err
		}
		var err error
		t1AttID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_path, original_filename, mime_type, size_bytes)
			VALUES (?, gen_random_uuid(), ?, ?, 't1/doc.pdf', 'doc.pdf', 'application/pdf', 1024)
			RETURNING id
		`, t1.tenantID, t1.conversationID, t1.messageID)
		return err
	}); err != nil {
		t.Fatalf("tenant 1 identity insert under krm_app failed: %v", err)
	}
	if t1AttID <= 0 {
		t.Fatalf("expected positive generated id for tenant 1 attachment, got %d", t1AttID)
	}

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t2.tenantID)); err != nil {
			return err
		}
		var err error
		t2AttID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_path, original_filename, mime_type, size_bytes)
			VALUES (?, gen_random_uuid(), ?, ?, 't2/pic.png', 'pic.png', 'image/png', 2048)
			RETURNING id
		`, t2.tenantID, t2.conversationID, t2.messageID)
		return err
	}); err != nil {
		t.Fatalf("tenant 2 identity insert under krm_app failed: %v", err)
	}
	if t2AttID <= 0 || t2AttID == t1AttID {
		t.Fatalf("expected distinct positive generated id for tenant 2 attachment, got %d (t1=%d)", t2AttID, t1AttID)
	}

	// Unscoped operations (no app.current_tenant_id) cannot read, insert, update, or delete.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
			return err
		}

		visibleCount, err := db.SelectOne[int64](txCtx, "SELECT count(*) FROM attachments WHERE id IN (?, ?)", t1AttID, t2AttID)
		if err != nil {
			return err
		}
		if visibleCount != 0 {
			return fmt.Errorf("expected 0 visible attachments without tenant context, got %d", visibleCount)
		}

		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, `
				INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_path, original_filename, mime_type, size_bytes)
				VALUES (?, gen_random_uuid(), ?, ?, 'unscoped.png', 'unscoped.png', 'image/png', 10)
			`, t1.tenantID, t1.conversationID, t1.messageID)
			return err
		}); err == nil {
			return fmt.Errorf("expected unscoped INSERT to fail RLS")
		}

		upd, err := db.Exec(txCtx, "UPDATE attachments SET original_filename = 'hijacked.pdf' WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if rows, _ := upd.RowsAffected(); rows != 0 {
			return fmt.Errorf("expected 0 rows affected on unscoped UPDATE, got %d", rows)
		}

		del, err := db.Exec(txCtx, "DELETE FROM attachments WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if rows, _ := del.RowsAffected(); rows != 0 {
			return fmt.Errorf("expected 0 rows affected on unscoped DELETE, got %d", rows)
		}

		return nil
	}); err != nil {
		t.Fatalf("unscoped isolation checks failed: %v", err)
	}

	// Cross-tenant SELECT, INSERT, UPDATE, and DELETE isolation under tenant 2 context.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t2.tenantID)); err != nil {
			return err
		}

		// SELECT isolation: tenant 2 sees only its own attachment.
		t1Visible, err := db.SelectOne[int64](txCtx, "SELECT count(*) FROM attachments WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if t1Visible != 0 {
			return fmt.Errorf("expected tenant 2 to see 0 rows for tenant 1 attachment, got %d", t1Visible)
		}
		t2Visible, err := db.SelectOne[int64](txCtx, "SELECT count(*) FROM attachments WHERE id = ?", t2AttID)
		if err != nil {
			return err
		}
		if t2Visible != 1 {
			return fmt.Errorf("expected tenant 2 to see its own attachment, got %d", t2Visible)
		}

		// Cross-tenant INSERT must fail RLS WITH CHECK.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, `
				INSERT INTO attachments (tenant_id, uuid, conversation_id, message_id, storage_path, original_filename, mime_type, size_bytes)
				VALUES (?, gen_random_uuid(), ?, ?, 't1/cross.png', 'cross.png', 'image/png', 10)
			`, t1.tenantID, t1.conversationID, t1.messageID)
			return err
		}); err == nil {
			return fmt.Errorf("expected cross-tenant INSERT to fail RLS WITH CHECK")
		}

		// Cross-tenant UPDATE targeting tenant 1's row affects 0 rows (USING).
		upd, err := db.Exec(txCtx, "UPDATE attachments SET original_filename = 'cross-updated.pdf', status = 'failed' WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if rows, _ := upd.RowsAffected(); rows != 0 {
			return fmt.Errorf("expected 0 rows affected on cross-tenant UPDATE, got %d", rows)
		}

		// Cross-tenant UPDATE attempting to reassign tenant_id on tenant 2's own row fails RLS WITH CHECK.
		if err := db.Transaction(txCtx, func(subCtx context.Context) error {
			_, err := db.Exec(subCtx, "UPDATE attachments SET tenant_id = ? WHERE id = ?", t1.tenantID, t2AttID)
			return err
		}); err == nil {
			return fmt.Errorf("expected cross-tenant tenant_id reassignment UPDATE to fail RLS WITH CHECK")
		}

		// Cross-tenant DELETE targeting tenant 1's row affects 0 rows (USING).
		del, err := db.Exec(txCtx, "DELETE FROM attachments WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if rows, _ := del.RowsAffected(); rows != 0 {
			return fmt.Errorf("expected 0 rows affected on cross-tenant DELETE, got %d", rows)
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 2 cross-tenant isolation checks failed: %v", err)
	}

	// Same-tenant SELECT, UPDATE, and DELETE succeed under tenant 1 context, and tenant 1's row was untouched.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", fmt.Sprintf("%d", t1.tenantID)); err != nil {
			return err
		}

		row, err := db.SelectOne[struct {
			OriginalFilename string `db:"original_filename"`
			Status           string `db:"status"`
			TenantID         int64  `db:"tenant_id"`
		}](txCtx, "SELECT original_filename, status, tenant_id FROM attachments WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if row.OriginalFilename != "doc.pdf" || row.Status != "ready" || row.TenantID != t1.tenantID {
			return fmt.Errorf("expected tenant 1 attachment intact, got %+v", row)
		}

		// Same-tenant UPDATE succeeds.
		upd, err := db.Exec(txCtx, "UPDATE attachments SET original_filename = 'renamed.pdf', status = 'pending' WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if rows, _ := upd.RowsAffected(); rows != 1 {
			return fmt.Errorf("expected 1 row affected on same-tenant UPDATE, got %d", rows)
		}

		updatedName, err := db.SelectOne[string](txCtx, "SELECT original_filename FROM attachments WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if updatedName != "renamed.pdf" {
			return fmt.Errorf("expected updated filename 'renamed.pdf', got %q", updatedName)
		}

		// Same-tenant DELETE succeeds.
		del, err := db.Exec(txCtx, "DELETE FROM attachments WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if rows, _ := del.RowsAffected(); rows != 1 {
			return fmt.Errorf("expected 1 row affected on same-tenant DELETE, got %d", rows)
		}

		remaining, err := db.SelectOne[int64](txCtx, "SELECT count(*) FROM attachments WHERE id = ?", t1AttID)
		if err != nil {
			return err
		}
		if remaining != 0 {
			return fmt.Errorf("expected 0 rows after same-tenant DELETE, got %d", remaining)
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 1 same-tenant CRUD checks failed: %v", err)
	}
}

func TestAttachmentsModelIdentityInsertAndTenantTxIsolationUnderKrmApp(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	t1 := seedAttachmentsRLSTenantFixture(t, ctx, "model-t1")
	t2 := seedAttachmentsRLSTenantFixture(t, ctx, "model-t2")

	switchToKrmAppRole(t, ctx)

	var tc services.TenantContext
	var att models.Attachment

	if err := tc.WithTenantOnlyTx(ctx, t1.tenantID, func(txCtx context.Context) error {
		att = models.Attachment{
			TenantID:         t1.tenantID,
			UUID:             str.UUID7(),
			ConversationID:   t1.conversationID,
			MessageID:        t1.messageID,
			StorageDisk:      models.AttachmentStorageDiskLocal,
			StoragePath:      "t1/model-file.txt",
			OriginalFilename: "model-file.txt",
			MimeType:         "text/plain",
			SizeBytes:        42,
			Status:           models.AttachmentStatusReady,
		}
		return model.Create(txCtx, &att)
	}); err != nil {
		t.Fatalf("model.Create attachment under krm_app failed: %v", err)
	}
	if att.ID <= 0 {
		t.Fatalf("expected positive generated ID from model.Create, got %d", att.ID)
	}

	if err := tc.WithTenantOnlyTx(ctx, t2.tenantID, func(txCtx context.Context) error {
		rows, err := model.Query[models.Attachment]().WhereEq("id", att.ID).Get(txCtx)
		if err != nil {
			return err
		}
		if len(rows) != 0 {
			return fmt.Errorf("expected tenant 2 model query to see 0 rows, got %d", len(rows))
		}
		return nil
	}); err != nil {
		t.Fatalf("tenant 2 model isolation check failed: %v", err)
	}
}
