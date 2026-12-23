package feature_test

import (
	"context"
	"fmt"
	"strconv"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/services"
	"app/tests"
)

type rlsIsolationFixture struct {
	tenant1ID      int64
	tenant2ID      int64
	user1ID        int64
	user2ID        int64
	outsiderUserID int64
	tenantUser1ID  int64
	tenantUser2ID  int64
	contact1ID     int64
	contact2ID     int64
	visitor1ID     int64
	visitor2ID     int64
	note1ID        int64
	note2ID        int64
}

func seedRLSIsolationFixture(t *testing.T, ctx context.Context) rlsIsolationFixture {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}

	tenant1ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Tenant One', 'tenant-one', '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert tenant 1: %v", err)
	}

	tenant2ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Tenant Two', 'tenant-two', '#333333', '#444444', TRUE, NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert tenant 2: %v", err)
	}

	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	user1ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('Tenant One User', 'rls-user1@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user 1: %v", err)
	}

	user2ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('Tenant Two User', 'rls-user2@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user 2: %v", err)
	}

	outsiderUserID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('Outsider User', 'rls-outsider@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert outsider user: %v", err)
	}

	var fix rlsIsolationFixture
	fix.tenant1ID = tenant1ID
	fix.tenant2ID = tenant2ID
	fix.user1ID = user1ID
	fix.user2ID = user2ID
	fix.outsiderUserID = outsiderUserID

	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenant1ID, 10)); err != nil {
			return err
		}
		fix.tenantUser1ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'admin', 'online', NOW(), NOW())
			RETURNING id
		`, tenant1ID, user1ID)
		if err != nil {
			return err
		}
		fix.contact1ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'Tenant 1 Contact', NOW(), NOW())
			RETURNING id
		`, tenant1ID)
		if err != nil {
			return err
		}
		fix.visitor1ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO visitors (tenant_id, uuid, contact_id, last_seen_at, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, NOW(), NOW(), NOW())
			RETURNING id
		`, tenant1ID, fix.contact1ID)
		if err != nil {
			return err
		}
		fix.note1ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO contact_notes (tenant_id, contact_id, author_user_id, body, created_at, updated_at)
			VALUES (?, ?, ?, 'Secret Tenant 1 Note', NOW(), NOW())
			RETURNING id
		`, tenant1ID, fix.contact1ID, user1ID)
		if err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenant2ID, 10)); err != nil {
			return err
		}
		fix.tenantUser2ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
			VALUES (?, ?, 'agent', 'offline', NOW(), NOW())
			RETURNING id
		`, tenant2ID, user2ID)
		if err != nil {
			return err
		}
		fix.contact2ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'Tenant 2 Contact', NOW(), NOW())
			RETURNING id
		`, tenant2ID)
		if err != nil {
			return err
		}
		fix.visitor2ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO visitors (tenant_id, uuid, contact_id, last_seen_at, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, NOW(), NOW(), NOW())
			RETURNING id
		`, tenant2ID, fix.contact2ID)
		if err != nil {
			return err
		}
		fix.note2ID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO contact_notes (tenant_id, contact_id, author_user_id, body, created_at, updated_at)
			VALUES (?, ?, ?, 'Secret Tenant 2 Note', NOW(), NOW())
			RETURNING id
		`, tenant2ID, fix.contact2ID, user2ID)
		if err != nil {
			return err
		}

		return nil
	}); err != nil {
		t.Fatalf("seed RLS fixture rows: %v", err)
	}

	// RefreshDatabase creates an ephemeral test database without docker/postgres/init.sql,
	// so grant least-privilege schema, sequence, and DML privileges to krm_app here.
	grants := []string{
		"GRANT USAGE ON SCHEMA public TO krm_app",
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO krm_app",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON tenants, tenant_users, contacts, visitors, contact_notes TO krm_app",
	}
	for _, stmt := range grants {
		if _, err := db.Exec(ctx, stmt); err != nil {
			t.Fatalf("execute grant (%s): %v", stmt, err)
		}
	}

	if _, err := db.Exec(ctx, "SELECT set_config('app.current_tenant_id', '', true)"); err != nil {
		t.Fatalf("reset app.current_tenant_id: %v", err)
	}
	if _, err := db.Exec(ctx, "SELECT set_config('app.current_user_id', '', true)"); err != nil {
		t.Fatalf("reset app.current_user_id: %v", err)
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

	return fix
}

func TestRLSIsolatesTenantScopedTablesBetweenTenants(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedRLSIsolationFixture(t, ctx)

	var tc services.TenantContext

	// Tenant #1 must see only Tenant #1 rows across all tenant-scoped tables.
	if err := tc.WithTenantTx(ctx, fix.tenant1ID, fix.user1ID, func(txCtx context.Context) error {
		tenantUsers, err := model.Query[models.TenantUser]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(tenantUsers) != 1 || tenantUsers[0].ID != fix.tenantUser1ID || tenantUsers[0].TenantID != fix.tenant1ID {
			t.Fatalf("tenant 1 expected only tenant_user %d, got %+v", fix.tenantUser1ID, tenantUsers)
		}

		contacts, err := model.Query[models.Contact]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(contacts) != 1 || contacts[0].ID != fix.contact1ID || contacts[0].TenantID != fix.tenant1ID {
			t.Fatalf("tenant 1 expected only contact %d, got %+v", fix.contact1ID, contacts)
		}

		visitors, err := model.Query[models.Visitor]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(visitors) != 1 || visitors[0].ID != fix.visitor1ID || visitors[0].TenantID != fix.tenant1ID {
			t.Fatalf("tenant 1 expected only visitor %d, got %+v", fix.visitor1ID, visitors)
		}

		notes, err := model.Query[models.ContactNote]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(notes) != 1 || notes[0].ID != fix.note1ID || notes[0].TenantID != fix.tenant1ID {
			t.Fatalf("tenant 1 expected only contact_note %d, got %+v", fix.note1ID, notes)
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 1 isolation check failed: %v", err)
	}

	// Tenant #2 must see only Tenant #2 rows across all tenant-scoped tables.
	if err := tc.WithTenantTx(ctx, fix.tenant2ID, fix.user2ID, func(txCtx context.Context) error {
		tenantUsers, err := model.Query[models.TenantUser]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(tenantUsers) != 1 || tenantUsers[0].ID != fix.tenantUser2ID || tenantUsers[0].TenantID != fix.tenant2ID {
			t.Fatalf("tenant 2 expected only tenant_user %d, got %+v", fix.tenantUser2ID, tenantUsers)
		}

		contacts, err := model.Query[models.Contact]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(contacts) != 1 || contacts[0].ID != fix.contact2ID || contacts[0].TenantID != fix.tenant2ID {
			t.Fatalf("tenant 2 expected only contact %d, got %+v", fix.contact2ID, contacts)
		}

		visitors, err := model.Query[models.Visitor]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(visitors) != 1 || visitors[0].ID != fix.visitor2ID || visitors[0].TenantID != fix.tenant2ID {
			t.Fatalf("tenant 2 expected only visitor %d, got %+v", fix.visitor2ID, visitors)
		}

		notes, err := model.Query[models.ContactNote]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(notes) != 1 || notes[0].ID != fix.note2ID || notes[0].TenantID != fix.tenant2ID {
			t.Fatalf("tenant 2 expected only contact_note %d, got %+v", fix.note2ID, notes)
		}

		return nil
	}); err != nil {
		t.Fatalf("tenant 2 isolation check failed: %v", err)
	}
}

func TestRLSEnforcesMembershipOnlySelectOnTenants(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedRLSIsolationFixture(t, ctx)

	var tc services.TenantContext

	if err := tc.WithUserTx(ctx, fix.user1ID, func(txCtx context.Context) error {
		tenants, err := model.Query[models.Tenant]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(tenants) != 1 || tenants[0].ID != fix.tenant1ID {
			t.Fatalf("user 1 expected only tenant %d, got %+v", fix.tenant1ID, tenants)
		}
		return nil
	}); err != nil {
		t.Fatalf("user 1 tenant membership check failed: %v", err)
	}

	if err := tc.WithUserTx(ctx, fix.user2ID, func(txCtx context.Context) error {
		tenants, err := model.Query[models.Tenant]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(tenants) != 1 || tenants[0].ID != fix.tenant2ID {
			t.Fatalf("user 2 expected only tenant %d, got %+v", fix.tenant2ID, tenants)
		}
		return nil
	}); err != nil {
		t.Fatalf("user 2 tenant membership check failed: %v", err)
	}

	// A user without any tenant_users row sees zero tenants in WithUserTx.
	if err := tc.WithUserTx(ctx, fix.outsiderUserID, func(txCtx context.Context) error {
		tenants, err := model.Query[models.Tenant]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(tenants) != 0 {
			t.Fatalf("expected 0 tenants for user with no membership, got %+v", tenants)
		}
		return nil
	}); err != nil {
		t.Fatalf("outsider WithUserTx check failed: %v", err)
	}

	// Even when app.current_tenant_id is set, tenants SELECT stays gated by membership.
	if err := tc.WithTenantTx(ctx, fix.tenant1ID, fix.outsiderUserID, func(txCtx context.Context) error {
		tenants, err := model.Query[models.Tenant]().Get(txCtx)
		if err != nil {
			return err
		}
		if len(tenants) != 0 {
			t.Fatalf("expected 0 tenants for non-member despite tenant setting, got %+v", tenants)
		}
		return nil
	}); err != nil {
		t.Fatalf("outsider WithTenantTx check failed: %v", err)
	}
}

func TestRLSEnforcesCrossTenantWriteIsolation(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedRLSIsolationFixture(t, ctx)

	var tc services.TenantContext

	if err := tc.WithTenantTx(ctx, fix.tenant1ID, fix.user1ID, func(txCtx context.Context) error {
		// Same-tenant inserts must succeed under krm_app with granted sequence and DML privileges.
		newContactID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), 'Same Tenant Contact', NOW(), NOW())
			RETURNING id
		`, fix.tenant1ID)
		if err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO visitors (tenant_id, uuid, contact_id, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, NOW(), NOW())
		`, fix.tenant1ID, newContactID); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, `
			INSERT INTO contact_notes (tenant_id, contact_id, author_user_id, body, created_at, updated_at)
			VALUES (?, ?, ?, 'Same tenant note', NOW(), NOW())
		`, fix.tenant1ID, newContactID, fix.user1ID); err != nil {
			return err
		}

		// Cross-tenant INSERTs with tenant2ID must be rejected by WITH CHECK policies.
		crossInserts := []struct {
			name string
			sql  string
			args []any
		}{
			{
				name: "tenant_users",
				sql:  "INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at) VALUES (?, ?, 'agent', 'offline', NOW(), NOW())",
				args: []any{fix.tenant2ID, fix.outsiderUserID},
			},
			{
				name: "contacts",
				sql:  "INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at) VALUES (?, gen_random_uuid(), 'Cross Contact', NOW(), NOW())",
				args: []any{fix.tenant2ID},
			},
			{
				name: "visitors",
				sql:  "INSERT INTO visitors (tenant_id, uuid, created_at, updated_at) VALUES (?, gen_random_uuid(), NOW(), NOW())",
				args: []any{fix.tenant2ID},
			},
			{
				name: "contact_notes",
				sql:  "INSERT INTO contact_notes (tenant_id, contact_id, author_user_id, body, created_at, updated_at) VALUES (?, ?, ?, 'Cross note', NOW(), NOW())",
				args: []any{fix.tenant2ID, fix.contact2ID, fix.user1ID},
			},
		}

		for _, tcInsert := range crossInserts {
			err := db.Transaction(txCtx, func(spCtx context.Context) error {
				_, execErr := db.Exec(spCtx, tcInsert.sql, tcInsert.args...)
				return execErr
			})
			if err == nil {
				t.Fatalf("expected RLS error on cross-tenant %s INSERT", tcInsert.name)
			}
		}

		// Cross-tenant UPDATE and DELETE targeting Tenant #2 IDs must affect 0 rows.
		crossMutates := []struct {
			name string
			sql  string
			args []any
		}{
			{
				name: "update tenant_users",
				sql:  "UPDATE tenant_users SET role = 'admin' WHERE id = ?",
				args: []any{fix.tenantUser2ID},
			},
			{
				name: "delete tenant_users",
				sql:  "DELETE FROM tenant_users WHERE id = ?",
				args: []any{fix.tenantUser2ID},
			},
			{
				name: "update contacts",
				sql:  "UPDATE contacts SET name = 'Hijacked' WHERE id = ?",
				args: []any{fix.contact2ID},
			},
			{
				name: "delete contacts",
				sql:  "DELETE FROM contacts WHERE id = ?",
				args: []any{fix.contact2ID},
			},
			{
				name: "update visitors",
				sql:  "UPDATE visitors SET last_seen_at = NOW() WHERE id = ?",
				args: []any{fix.visitor2ID},
			},
			{
				name: "delete visitors",
				sql:  "DELETE FROM visitors WHERE id = ?",
				args: []any{fix.visitor2ID},
			},
			{
				name: "update contact_notes",
				sql:  "UPDATE contact_notes SET body = 'Tampered' WHERE id = ?",
				args: []any{fix.note2ID},
			},
			{
				name: "delete contact_notes",
				sql:  "DELETE FROM contact_notes WHERE id = ?",
				args: []any{fix.note2ID},
			},
		}

		for _, tcMut := range crossMutates {
			res, err := db.Exec(txCtx, tcMut.sql, tcMut.args...)
			if err != nil {
				return err
			}
			affected, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if affected != 0 {
				t.Fatalf("expected 0 rows affected for cross-tenant %s, got %d", tcMut.name, affected)
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("cross-tenant write isolation check failed: %v", err)
	}

	// Verify Tenant #2's records remain completely intact.
	if err := tc.WithTenantTx(ctx, fix.tenant2ID, fix.user2ID, func(txCtx context.Context) error {
		contact, err := model.Find[models.Contact](txCtx, fix.contact2ID)
		if err != nil {
			return err
		}
		if contact.Name != "Tenant 2 Contact" {
			t.Fatalf("expected Tenant 2 Contact unmodified, got %q", contact.Name)
		}

		note, err := model.Find[models.ContactNote](txCtx, fix.note2ID)
		if err != nil {
			return err
		}
		if note.Body != "Secret Tenant 2 Note" {
			t.Fatalf("expected Tenant 2 Note unmodified, got %q", note.Body)
		}
		return nil
	}); err != nil {
		t.Fatalf("verify tenant 2 integrity failed: %v", err)
	}
}

func TestRLSBlocksReadsWithoutTenantOrUserContext(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	_ = seedRLSIsolationFixture(t, ctx)

	tenants, err := model.Query[models.Tenant]().Get(ctx)
	if err != nil {
		t.Fatalf("query tenants without context: %v", err)
	}
	if len(tenants) != 0 {
		t.Fatalf("expected 0 tenants without context, got %+v", tenants)
	}

	tenantUsers, err := model.Query[models.TenantUser]().Get(ctx)
	if err != nil {
		t.Fatalf("query tenant_users without context: %v", err)
	}
	if len(tenantUsers) != 0 {
		t.Fatalf("expected 0 tenant_users without context, got %+v", tenantUsers)
	}

	contacts, err := model.Query[models.Contact]().Get(ctx)
	if err != nil {
		t.Fatalf("query contacts without context: %v", err)
	}
	if len(contacts) != 0 {
		t.Fatalf("expected 0 contacts without context, got %+v", contacts)
	}

	visitors, err := model.Query[models.Visitor]().Get(ctx)
	if err != nil {
		t.Fatalf("query visitors without context: %v", err)
	}
	if len(visitors) != 0 {
		t.Fatalf("expected 0 visitors without context, got %+v", visitors)
	}

	notes, err := model.Query[models.ContactNote]().Get(ctx)
	if err != nil {
		t.Fatalf("query contact_notes without context: %v", err)
	}
	if len(notes) != 0 {
		t.Fatalf("expected 0 contact_notes without context, got %+v", notes)
	}
}
func TestRLSAllowsSequenceUsageForRuntimeRole(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	fix := seedRLSIsolationFixture(t, ctx)

	var tc services.TenantContext

	// Inside a WithTenantTx transaction (which runs as krm_app after the fixture's
	// SET LOCAL ROLE), insert into each sequence-backed tenant-scoped table while
	// omitting the explicit id column so PostgreSQL allocates it from the table's
	// backing identity/sequence default. A successful insert returning a non-zero
	// generated id proves USAGE on the postgres sequence for the krm_app runtime
	// role (docker/postgres/init.sql GRANT USAGE ON ALL SEQUENCES + ALTER DEFAULT
	// PRIVILEGES FOR ROLE krm_migrator; DATABASE_RLS.md §5 verification invariants).
	err := tc.WithTenantTx(ctx, fix.tenant1ID, fix.user1ID, func(txCtx context.Context) error {
		type seqInsert struct {
			name string
			sql  string
			args []any
		}

		seqInserts := []seqInsert{
			{
				name: "tenant_users",
				sql: `INSERT INTO tenant_users (tenant_id, user_id, role, availability, created_at, updated_at)
					VALUES (?, ?, 'agent', 'offline', NOW(), NOW())
					RETURNING id`,
				args: []any{fix.tenant1ID, fix.outsiderUserID},
			},
			{
				name: "contacts",
				sql: `INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
					VALUES (?, gen_random_uuid(), 'Sequence Usage Contact', NOW(), NOW())
					RETURNING id`,
				args: []any{fix.tenant1ID},
			},
			{
				name: "visitors",
				sql: `INSERT INTO visitors (tenant_id, uuid, contact_id, last_seen_at, created_at, updated_at)
					VALUES (?, gen_random_uuid(), ?, NOW(), NOW(), NOW())
					RETURNING id`,
				args: []any{fix.tenant1ID, fix.contact1ID},
			},
			{
				name: "contact_notes",
				sql: `INSERT INTO contact_notes (tenant_id, contact_id, author_user_id, body, created_at, updated_at)
					VALUES (?, ?, ?, 'Sequence usage note', NOW(), NOW())
					RETURNING id`,
				args: []any{fix.tenant1ID, fix.contact1ID, fix.user1ID},
			},
		}

		for _, si := range seqInserts {
			generatedID, err := db.SelectOne[int64](txCtx, si.sql, si.args...)
			if err != nil {
				return fmt.Errorf("sequence-backed %s INSERT under krm_app: %w", si.name, err)
			}
			if generatedID == 0 {
				return fmt.Errorf("expected non-zero generated id for %s, got %d", si.name, generatedID)
			}
		}

		return nil
	})
	if err != nil {
		t.Fatalf("sequence usage check failed: %v", err)
	}
}
