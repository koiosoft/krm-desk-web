package feature_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/services"
)

type poolConcurrencyFixture struct {
	tenant1ID     int64
	tenant2ID     int64
	user1ID       int64
	user2ID       int64
	tenantUser1ID int64
	tenantUser2ID int64
	contact1ID    int64
	contact2ID    int64
	visitor1ID    int64
	visitor2ID    int64
	note1ID       int64
	note2ID       int64
}

func resolvePoolTestAdminURL(t *testing.T) string {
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

	t.Fatal("pool concurrency test requires DATABASE_URL or DB_TEST_URL")
	return ""
}

func createIsolatedPoolTestDatabase(t *testing.T, adminURL string) string {
	t.Helper()

	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("parse admin database URL: %v", err)
	}

	baseName := strings.TrimPrefix(u.Path, "/")
	if baseName == "" {
		baseName = "krm_desk"
	}
	dbName := fmt.Sprintf("%s_pool_%d", baseName, time.Now().UnixNano())
	u.Path = "/" + dbName
	isolatedURL := u.String()

	if err := db.CreateDatabase(t.Context(), db.Config{URL: isolatedURL}, postgres.Driver); err != nil {
		t.Fatalf("create isolated pool test database %q: %v", dbName, err)
	}

	t.Cleanup(func() {
		adminConn, err := db.Open(db.Config{URL: adminURL}, postgres.Driver)
		if err != nil {
			t.Errorf("open admin connection for cleanup: %v", err)
			return
		}
		defer func() { _ = adminConn.Close() }()

		dropSQL := "DROP DATABASE IF EXISTS " + adminConn.Dialect().Quote(dbName) + " WITH (FORCE)"
		if _, err := adminConn.Exec(context.Background(), dropSQL); err != nil {
			t.Errorf("drop isolated pool test database %q: %v", dbName, err)
		}
	})

	return isolatedURL
}

func seedPoolConcurrencyFixture(t *testing.T, ctx context.Context) poolConcurrencyFixture {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}

	tenant1ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Pool Tenant One', 'pool-tenant-one', '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert tenant 1: %v", err)
	}

	tenant2ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), 'Pool Tenant Two', 'pool-tenant-two', '#333333', '#444444', TRUE, NOW(), NOW())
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
		VALUES ('Pool User One', 'pool-user1@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user 1: %v", err)
	}

	user2ID, err := db.SelectOne[int64](ctx, `
		INSERT INTO users (name, email, password, created_at, updated_at)
		VALUES ('Pool User Two', 'pool-user2@example.test', 'hash', NOW(), NOW())
		RETURNING id
	`)
	if err != nil {
		t.Fatalf("insert user 2: %v", err)
	}

	fix := poolConcurrencyFixture{
		tenant1ID: tenant1ID,
		tenant2ID: tenant2ID,
		user1ID:   user1ID,
		user2ID:   user2ID,
	}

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
			VALUES (?, gen_random_uuid(), 'Pool Tenant 1 Contact', NOW(), NOW())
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
			VALUES (?, ?, ?, 'Pool Secret Tenant 1 Note', NOW(), NOW())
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
			VALUES (?, gen_random_uuid(), 'Pool Tenant 2 Contact', NOW(), NOW())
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
			VALUES (?, ?, ?, 'Pool Secret Tenant 2 Note', NOW(), NOW())
			RETURNING id
		`, tenant2ID, fix.contact2ID, user2ID)
		if err != nil {
			return err
		}

		return nil
	}); err != nil {
		t.Fatalf("seed pool concurrency fixture: %v", err)
	}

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

	return fix
}

func TestConnectionPoolConcurrencyZeroTenantLeakage(t *testing.T) {
	adminURL := resolvePoolTestAdminURL(t)
	isolatedURL := createIsolatedPoolTestDatabase(t, adminURL)

	// Boot an isolated app without RefreshDatabase so concurrent goroutines
	// acquire and reuse real connections from the app's pgx connection pool.
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         isolatedURL,
		"DB_MAX_CONNECTIONS":   "4",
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
		t.Fatalf("migrate isolated pool test database: %v", err)
	}

	fix := seedPoolConcurrencyFixture(t, ctx)

	type tenantExpectation struct {
		label        string
		tenantID     int64
		userID       int64
		tenantUserID int64
		contactID    int64
		otherContact int64
		visitorID    int64
		noteID       int64
		otherNoteID  int64
	}

	specs := []tenantExpectation{
		{
			label:        "tenant-1",
			tenantID:     fix.tenant1ID,
			userID:       fix.user1ID,
			tenantUserID: fix.tenantUser1ID,
			contactID:    fix.contact1ID,
			otherContact: fix.contact2ID,
			visitorID:    fix.visitor1ID,
			noteID:       fix.note1ID,
			otherNoteID:  fix.note2ID,
		},
		{
			label:        "tenant-2",
			tenantID:     fix.tenant2ID,
			userID:       fix.user2ID,
			tenantUserID: fix.tenantUser2ID,
			contactID:    fix.contact2ID,
			otherContact: fix.contact1ID,
			visitorID:    fix.visitor2ID,
			noteID:       fix.note2ID,
			otherNoteID:  fix.note1ID,
		},
	}

	const (
		workersPerTenant    = 12
		iterationsPerWorker = 10
	)

	var (
		tc          services.TenantContext
		errAbort    = errors.New("intentional rollback check")
		start       = make(chan struct{})
		wg          sync.WaitGroup
		mu          sync.Mutex
		workerErrs  []error
		backendPIDs = make(map[int]struct{})
	)

	recordErr := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		workerErrs = append(workerErrs, err)
	}

	for _, spec := range specs {
		for worker := range workersPerTenant {
			wg.Add(1)
			go func(spec tenantExpectation, worker int) {
				defer wg.Done()
				<-start

				for iter := range iterationsPerWorker {
					shouldRollback := iter%3 == 0

					err := tc.WithTenantTx(ctx, spec.tenantID, spec.userID, func(txCtx context.Context) error {
						if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
							return fmt.Errorf("%s worker %d iter %d: set local role krm_app: %w", spec.label, worker, iter, err)
						}

						role, err := db.SelectOne[string](txCtx, "SELECT current_user")
						if err != nil {
							return fmt.Errorf("%s worker %d iter %d: read current_user: %w", spec.label, worker, iter, err)
						}
						if role != "krm_app" {
							return fmt.Errorf("%s worker %d iter %d: expected role krm_app, got %q", spec.label, worker, iter, role)
						}

						pid, err := db.SelectOne[int](txCtx, "SELECT pg_backend_pid()")
						if err != nil {
							return fmt.Errorf("%s worker %d iter %d: read pg_backend_pid: %w", spec.label, worker, iter, err)
						}
						mu.Lock()
						backendPIDs[pid] = struct{}{}
						mu.Unlock()

						tenantSetting, err := db.SelectOne[string](txCtx, "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
						if err != nil {
							return fmt.Errorf("%s worker %d iter %d: read app.current_tenant_id: %w", spec.label, worker, iter, err)
						}
						if want := strconv.FormatInt(spec.tenantID, 10); tenantSetting != want {
							return fmt.Errorf("%s worker %d iter %d: app.current_tenant_id=%q, want %q", spec.label, worker, iter, tenantSetting, want)
						}

						userSetting, err := db.SelectOne[string](txCtx, "SELECT COALESCE(current_setting('app.current_user_id', true), '')")
						if err != nil {
							return fmt.Errorf("%s worker %d iter %d: read app.current_user_id: %w", spec.label, worker, iter, err)
						}
						if want := strconv.FormatInt(spec.userID, 10); userSetting != want {
							return fmt.Errorf("%s worker %d iter %d: app.current_user_id=%q, want %q", spec.label, worker, iter, userSetting, want)
						}

						// Hold the connection briefly on alternating iterations to force pool overlap across tenants.
						if iter%2 == 0 {
							time.Sleep(time.Millisecond)
						}

						tenants, err := model.Query[models.Tenant]().Get(txCtx)
						if err != nil {
							return fmt.Errorf("%s worker %d iter %d: query tenants: %w", spec.label, worker, iter, err)
						}
						if len(tenants) != 1 || tenants[0].ID != spec.tenantID {
							return fmt.Errorf("%s worker %d iter %d: expected only tenant %d, got %+v", spec.label, worker, iter, spec.tenantID, tenants)
						}

						tenantUsers, err := model.Query[models.TenantUser]().Get(txCtx)
						if err != nil {
							return fmt.Errorf("%s worker %d iter %d: query tenant_users: %w", spec.label, worker, iter, err)
						}
						if len(tenantUsers) != 1 || tenantUsers[0].ID != spec.tenantUserID || tenantUsers[0].TenantID != spec.tenantID {
							return fmt.Errorf("%s worker %d iter %d: expected only tenant_user %d, got %+v", spec.label, worker, iter, spec.tenantUserID, tenantUsers)
						}

						contacts, err := model.Query[models.Contact]().Get(txCtx)
						if err != nil {
							return fmt.Errorf("%s worker %d iter %d: query contacts: %w", spec.label, worker, iter, err)
						}
						if len(contacts) != 1 || contacts[0].ID != spec.contactID || contacts[0].TenantID != spec.tenantID {
							return fmt.Errorf("%s worker %d iter %d: expected only contact %d, got %+v", spec.label, worker, iter, spec.contactID, contacts)
						}

						leakedContacts, err := model.Query[models.Contact]().WhereEq("id", spec.otherContact).Get(txCtx)
						if err != nil {
							return fmt.Errorf("%s worker %d iter %d: query cross-tenant contact: %w", spec.label, worker, iter, err)
						}
						if len(leakedContacts) != 0 {
							return fmt.Errorf("%s worker %d iter %d: leaked cross-tenant contact %+v", spec.label, worker, iter, leakedContacts)
						}

						visitors, err := model.Query[models.Visitor]().Get(txCtx)
						if err != nil {
							return fmt.Errorf("%s worker %d iter %d: query visitors: %w", spec.label, worker, iter, err)
						}
						if len(visitors) != 1 || visitors[0].ID != spec.visitorID || visitors[0].TenantID != spec.tenantID {
							return fmt.Errorf("%s worker %d iter %d: expected only visitor %d, got %+v", spec.label, worker, iter, spec.visitorID, visitors)
						}

						notes, err := model.Query[models.ContactNote]().Get(txCtx)
						if err != nil {
							return fmt.Errorf("%s worker %d iter %d: query contact_notes: %w", spec.label, worker, iter, err)
						}
						if len(notes) != 1 || notes[0].ID != spec.noteID || notes[0].TenantID != spec.tenantID {
							return fmt.Errorf("%s worker %d iter %d: expected only contact_note %d, got %+v", spec.label, worker, iter, spec.noteID, notes)
						}

						leakedNotes, err := model.Query[models.ContactNote]().WhereEq("id", spec.otherNoteID).Get(txCtx)
						if err != nil {
							return fmt.Errorf("%s worker %d iter %d: query cross-tenant note: %w", spec.label, worker, iter, err)
						}
						if len(leakedNotes) != 0 {
							return fmt.Errorf("%s worker %d iter %d: leaked cross-tenant note %+v", spec.label, worker, iter, leakedNotes)
						}

						if shouldRollback {
							return errAbort
						}

						return nil
					})

					if shouldRollback {
						if !errors.Is(err, errAbort) {
							recordErr(fmt.Errorf("%s worker %d iter %d: expected simulated rollback error, got %v", spec.label, worker, iter, err))
							return
						}
						continue
					}
					if err != nil {
						recordErr(err)
						return
					}
				}
			}(spec, worker)
		}
	}

	close(start)
	wg.Wait()

	for _, wErr := range workerErrs {
		t.Error(wErr)
	}
	if t.Failed() {
		return
	}

	if len(backendPIDs) < 2 {
		t.Fatalf("expected concurrent transactions to use multiple pooled pgx connections, saw %d backend PID(s)", len(backendPIDs))
	}

	// Verify pooled connections retain zero transaction-local tenant/user settings after reuse.
	for i := range 8 {
		if err := db.Transaction(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
				return err
			}

			tenantSetting, err := db.SelectOne[string](txCtx, "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
			if err != nil {
				return err
			}
			if tenantSetting != "" {
				return fmt.Errorf("sweep %d: leaked app.current_tenant_id=%q on pooled connection", i, tenantSetting)
			}

			userSetting, err := db.SelectOne[string](txCtx, "SELECT COALESCE(current_setting('app.current_user_id', true), '')")
			if err != nil {
				return err
			}
			if userSetting != "" {
				return fmt.Errorf("sweep %d: leaked app.current_user_id=%q on pooled connection", i, userSetting)
			}

			contacts, err := model.Query[models.Contact]().Get(txCtx)
			if err != nil {
				return err
			}
			if len(contacts) != 0 {
				return fmt.Errorf("sweep %d: expected 0 contacts without tenant context, got %+v", i, contacts)
			}

			return nil
		}); err != nil {
			t.Fatalf("post-concurrency pool sweep failed: %v", err)
		}
	}
}
