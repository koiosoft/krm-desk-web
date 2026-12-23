package services

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/models"
)

func TestNormalizeEmail(t *testing.T) {
	t.Run("nil pointer skips normalization", func(t *testing.T) {
		if got := normalizeEmail(nil); got != nil {
			t.Fatalf("expected nil, got %q", *got)
		}
	})

	t.Run("mixed-case email is trimmed and lowercased", func(t *testing.T) {
		raw := "  Alice.Smith+Tag@Example.COM \t\n"
		got := normalizeEmail(&raw)
		if got == nil {
			t.Fatal("expected non-nil normalized email")
		}
		if *got != "alice.smith+tag@example.com" {
			t.Fatalf("expected alice.smith+tag@example.com, got %q", *got)
		}
		if got == &raw {
			t.Fatal("expected normalized email to return a new string pointer")
		}
		if raw != "  Alice.Smith+Tag@Example.COM \t\n" {
			t.Fatalf("expected caller string to remain unchanged, got %q", raw)
		}
	})

	t.Run("empty or whitespace-only email normalizes to nil", func(t *testing.T) {
		for _, input := range []string{"", "   ", "\t\n "} {
			val := input
			if got := normalizeEmail(&val); got != nil {
				t.Fatalf("for %q expected nil, got %q", input, *got)
			}
		}
	})
}

func TestNormalizePhone(t *testing.T) {
	t.Run("nil pointer skips normalization", func(t *testing.T) {
		if got := normalizePhone(nil); got != nil {
			t.Fatalf("expected nil, got %q", *got)
		}
	})

	t.Run("phone is trimmed without altering internal characters", func(t *testing.T) {
		raw := "  +1 (555) 010-9988 \t\n"
		got := normalizePhone(&raw)
		if got == nil {
			t.Fatal("expected non-nil normalized phone")
		}
		if *got != "+1 (555) 010-9988" {
			t.Fatalf("expected +1 (555) 010-9988, got %q", *got)
		}
		if got == &raw {
			t.Fatal("expected normalized phone to return a new string pointer")
		}
		if raw != "  +1 (555) 010-9988 \t\n" {
			t.Fatalf("expected caller string to remain unchanged, got %q", raw)
		}
	})

	t.Run("empty or whitespace-only phone normalizes to nil", func(t *testing.T) {
		for _, input := range []string{"", "   ", "\t\n "} {
			val := input
			if got := normalizePhone(&val); got != nil {
				t.Fatalf("for %q expected nil, got %q", input, *got)
			}
		}
	})
}

func TestContactResolverGuards(t *testing.T) {
	var resolver ContactResolver

	if _, err := resolver.ResolveOrCreate(t.Context(), 0, ContactInput{Name: "No Tenant"}); err == nil {
		t.Fatal("expected error for non-positive tenantID")
	}

	store := newFakeContactStore()
	conn := openFakeContactDB(t, store)
	if _, err := resolver.ResolveOrCreate(conn.Context(t.Context()), 1, ContactInput{Name: "Outside Tx"}); err == nil {
		t.Fatal("expected error when called outside an active transaction")
	}

	t.Run("active transaction with unset app.current_tenant_id returns error", func(t *testing.T) {
		store := newFakeContactStore()
		ctx := beginFakeTx(t, store)

		_, err := resolver.ResolveOrCreate(ctx, 42, ContactInput{
			Name:  "Unset Tenant",
			Email: new("unset@example.com"),
		})
		if err == nil {
			t.Fatal("expected error when app.current_tenant_id is unset/empty")
		}
		if !strings.Contains(err.Error(), "app.current_tenant_id") {
			t.Fatalf("expected error mentioning app.current_tenant_id, got %v", err)
		}
		if len(store.selects) != 0 || len(store.inserts) != 0 {
			t.Fatalf("expected no lookups or inserts before tenant guard fails, got selects=%d inserts=%d", len(store.selects), len(store.inserts))
		}
	})

	t.Run("active transaction with mismatched app.current_tenant_id returns error", func(t *testing.T) {
		store := newFakeContactStore()
		ctx := beginFakeTenantTx(t, store, 99)

		_, err := resolver.ResolveOrCreate(ctx, 42, ContactInput{
			Name:  "Mismatched Tenant",
			Email: new("mismatch@example.com"),
		})
		if err == nil {
			t.Fatal("expected error when app.current_tenant_id does not match tenantID")
		}
		if !strings.Contains(err.Error(), "app.current_tenant_id") {
			t.Fatalf("expected error mentioning app.current_tenant_id, got %v", err)
		}
		if len(store.selects) != 0 || len(store.inserts) != 0 {
			t.Fatalf("expected no lookups or inserts before tenant guard fails, got selects=%d inserts=%d", len(store.selects), len(store.inserts))
		}
	})
}

func TestContactResolverResolveOrCreateNormalizationAndPaths(t *testing.T) {
	t.Run("insert path normalizes mixed-case email and padded phone", func(t *testing.T) {
		store := newFakeContactStore()
		ctx := beginFakeTenantTx(t, store, 42)

		var resolver ContactResolver
		contact, err := resolver.ResolveOrCreate(ctx, 42, ContactInput{
			Name:  "Alice",
			Email: new("  Alice.Example+Test@Example.COM \t"),
			Phone: new("  +1-555-0101 \n"),
		})
		if err != nil {
			t.Fatalf("ResolveOrCreate failed: %v", err)
		}

		if contact.ID <= 0 || contact.UUID == "" || contact.TenantID != 42 {
			t.Fatalf("unexpected persisted contact metadata: %+v", contact)
		}
		if contact.Email == nil || *contact.Email != "alice.example+test@example.com" {
			t.Fatalf("expected normalized email, got %v", contact.Email)
		}
		if contact.Phone == nil || *contact.Phone != "+1-555-0101" {
			t.Fatalf("expected normalized phone, got %v", contact.Phone)
		}

		if len(store.selects) != 2 {
			t.Fatalf("expected 2 lookup queries (email then phone), got %d: %+v", len(store.selects), store.selects)
		}
		if store.selects[0].column != "email" || store.selects[0].value != "alice.example+test@example.com" {
			t.Fatalf("unexpected email lookup query: %+v", store.selects[0])
		}
		if store.selects[1].column != "phone" || store.selects[1].value != "+1-555-0101" {
			t.Fatalf("unexpected phone lookup query: %+v", store.selects[1])
		}
		if len(store.inserts) != 1 {
			t.Fatalf("expected 1 insert query, got %d", len(store.inserts))
		}
		if got := store.inserts[0]["email"]; got != "alice.example+test@example.com" {
			t.Fatalf("expected inserted email to be normalized, got %v", got)
		}
		if got := store.inserts[0]["phone"]; got != "+1-555-0101" {
			t.Fatalf("expected inserted phone to be normalized, got %v", got)
		}
	})

	t.Run("email lookup hit skips phone lookup and insert", func(t *testing.T) {
		store := newFakeContactStore()
		existing := store.seed(models.Contact{
			TenantID: 42,
			UUID:     "existing-email-uuid",
			Name:     "Existing Alice",
			Email:    new("alice@example.com"),
			Phone:    new("+1-555-0101"),
		})
		ctx := beginFakeTenantTx(t, store, 42)

		var resolver ContactResolver
		resolved, err := resolver.ResolveOrCreate(ctx, 42, ContactInput{
			Name:  "Alice Duplicate",
			Email: new("  ALICE@Example.COM "),
			Phone: new("  +1-555-9999 "),
		})
		if err != nil {
			t.Fatalf("ResolveOrCreate failed: %v", err)
		}
		if resolved.ID != existing.ID || resolved.UUID != existing.UUID {
			t.Fatalf("expected existing contact %+v, got %+v", existing, resolved)
		}
		if len(store.selects) != 1 || store.selects[0].column != "email" || store.selects[0].value != "alice@example.com" {
			t.Fatalf("expected single email lookup with normalized value, got %+v", store.selects)
		}
		if len(store.inserts) != 0 {
			t.Fatalf("expected no insert on email lookup hit, got %d", len(store.inserts))
		}
	})

	t.Run("phone lookup hit with nil email skips email lookup and insert", func(t *testing.T) {
		store := newFakeContactStore()
		existing := store.seed(models.Contact{
			TenantID: 42,
			UUID:     "existing-phone-uuid",
			Name:     "Existing Bob",
			Phone:    new("+1-555-0202"),
		})
		ctx := beginFakeTenantTx(t, store, 42)

		var resolver ContactResolver
		resolved, err := resolver.ResolveOrCreate(ctx, 42, ContactInput{
			Name:  "Bob Duplicate",
			Email: nil,
			Phone: new("  +1-555-0202 \t"),
		})
		if err != nil {
			t.Fatalf("ResolveOrCreate failed: %v", err)
		}
		if resolved.ID != existing.ID || resolved.UUID != existing.UUID {
			t.Fatalf("expected existing contact %+v, got %+v", existing, resolved)
		}
		if len(store.selects) != 1 || store.selects[0].column != "phone" || store.selects[0].value != "+1-555-0202" {
			t.Fatalf("expected single phone lookup with trimmed value, got %+v", store.selects)
		}
		if len(store.inserts) != 0 {
			t.Fatalf("expected no insert on phone lookup hit, got %d", len(store.inserts))
		}
	})

	t.Run("phone lookup hit after email miss skips insert", func(t *testing.T) {
		store := newFakeContactStore()
		existing := store.seed(models.Contact{
			TenantID: 42,
			UUID:     "phone-fallback-uuid",
			Name:     "Existing Carol",
			Email:    new("carol@example.com"),
			Phone:    new("+1-555-0303"),
		})
		ctx := beginFakeTenantTx(t, store, 42)

		var resolver ContactResolver
		resolved, err := resolver.ResolveOrCreate(ctx, 42, ContactInput{
			Name:  "Carol New Email",
			Email: new("  Carol.New@Example.COM "),
			Phone: new(" +1-555-0303 "),
		})
		if err != nil {
			t.Fatalf("ResolveOrCreate failed: %v", err)
		}
		if resolved.ID != existing.ID || resolved.UUID != existing.UUID {
			t.Fatalf("expected existing contact %+v, got %+v", existing, resolved)
		}
		if len(store.selects) != 2 {
			t.Fatalf("expected email then phone lookup, got %+v", store.selects)
		}
		if store.selects[0].column != "email" || store.selects[0].value != "carol.new@example.com" {
			t.Fatalf("unexpected first lookup: %+v", store.selects[0])
		}
		if store.selects[1].column != "phone" || store.selects[1].value != "+1-555-0303" {
			t.Fatalf("unexpected second lookup: %+v", store.selects[1])
		}
		if len(store.inserts) != 0 {
			t.Fatalf("expected no insert on phone lookup hit, got %d", len(store.inserts))
		}
	})

	t.Run("nil and whitespace-only pointers skip lookups and insert nil identifiers", func(t *testing.T) {
		cases := []struct {
			name  string
			email *string
			phone *string
		}{
			{name: "both nil", email: nil, phone: nil},
			{name: "both whitespace", email: new("  \t "), phone: new("")},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				store := newFakeContactStore()
				ctx := beginFakeTenantTx(t, store, 42)

				var resolver ContactResolver
				created, err := resolver.ResolveOrCreate(ctx, 42, ContactInput{
					Name:  "Anonymous",
					Email: tc.email,
					Phone: tc.phone,
				})
				if err != nil {
					t.Fatalf("ResolveOrCreate failed: %v", err)
				}
				if created.Email != nil || created.Phone != nil {
					t.Fatalf("expected nil email and phone, got email=%v phone=%v", created.Email, created.Phone)
				}
				if len(store.selects) != 0 {
					t.Fatalf("expected 0 lookup queries when email and phone are nil, got %+v", store.selects)
				}
				if len(store.inserts) != 1 {
					t.Fatalf("expected 1 insert query, got %d", len(store.inserts))
				}
				if store.inserts[0]["email"] != nil || store.inserts[0]["phone"] != nil {
					t.Fatalf("expected nil inserted email and phone, got %+v", store.inserts[0])
				}
			})
		}
	})

	t.Run("unique violation on insert falls back to normalized lookup", func(t *testing.T) {
		store := newFakeContactStore()
		raced := models.Contact{
			TenantID: 42,
			UUID:     "raced-uuid",
			Name:     "Raced Contact",
			Email:    new("race@example.com"),
		}
		store.injectUniqueOnce = true
		store.onUniqueInject = &raced
		ctx := beginFakeTenantTx(t, store, 42)

		var resolver ContactResolver
		resolved, err := resolver.ResolveOrCreate(ctx, 42, ContactInput{
			Name:  "Raced Contact",
			Email: new("  RACE@Example.COM "),
		})
		if err != nil {
			t.Fatalf("ResolveOrCreate failed: %v", err)
		}
		if resolved.UUID != raced.UUID || resolved.Email == nil || *resolved.Email != "race@example.com" {
			t.Fatalf("expected raced contact %+v, got %+v", raced, resolved)
		}
		if len(store.selects) != 2 {
			t.Fatalf("expected initial lookup + post-conflict lookup, got %+v", store.selects)
		}
		if store.selects[1].column != "email" || store.selects[1].value != "race@example.com" {
			t.Fatalf("expected post-conflict lookup by normalized email, got %+v", store.selects[1])
		}
	})
}

var errFakeUnique = errors.New("fake: duplicate key value violates unique constraint")

type recordedLookup struct {
	tenantID int64
	column   string
	value    string
}

type fakeContactStore struct {
	nextID           int64
	currentTenantID  string
	contacts         []models.Contact
	selects          []recordedLookup
	inserts          []map[string]any
	injectUniqueOnce bool
	onUniqueInject   *models.Contact
}

func newFakeContactStore() *fakeContactStore {
	return &fakeContactStore{nextID: 1}
}

func (s *fakeContactStore) seed(c models.Contact) models.Contact {
	if c.ID == 0 {
		c.ID = s.nextID
		s.nextID++
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if c.CreatedAt.IsZero() {
		c.CreatedAt = now
	}
	if c.UpdatedAt.IsZero() {
		c.UpdatedAt = now
	}
	s.contacts = append(s.contacts, c)
	return c
}

func beginFakeTenantTx(t *testing.T, store *fakeContactStore, tenantID int64) context.Context {
	t.Helper()
	store.currentTenantID = strconv.FormatInt(tenantID, 10)
	return beginFakeTx(t, store)
}

func beginFakeTx(t *testing.T, store *fakeContactStore) context.Context {
	t.Helper()
	conn := openFakeContactDB(t, store)
	tx, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin fake transaction: %v", err)
	}
	t.Cleanup(func() {
		_ = tx.Rollback(context.Background())
	})
	return tx.Context(t.Context())
}

func openFakeContactDB(t *testing.T, store *fakeContactStore) *db.DB {
	t.Helper()
	conn, err := db.Open(db.Config{URL: "fake://contacts"}, fakeDriver{store: store})
	if err != nil {
		t.Fatalf("open fake db: %v", err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
	})
	return conn
}

type fakeDriver struct {
	store *fakeContactStore
}

func (fakeDriver) Schemes() []string { return []string{"fake"} }

func (d fakeDriver) Open(cfg db.Config) (*sql.DB, db.Dialect, error) {
	pool := sql.OpenDB(fakeConnector{store: d.store})
	cfg.Apply(pool)
	return pool, db.Postgres, nil
}

func (fakeDriver) Failure(err error) db.Failure {
	if errors.Is(err, errFakeUnique) {
		return db.UniqueViolation
	}
	return db.OtherFailure
}

func (fakeDriver) Code(err error) string {
	if errors.Is(err, errFakeUnique) {
		return "23505"
	}
	return ""
}

type fakeConnector struct {
	store *fakeContactStore
}

func (c fakeConnector) Connect(context.Context) (driver.Conn, error) {
	return &fakeConn{store: c.store}, nil
}

func (c fakeConnector) Driver() driver.Driver { return nil }

type fakeConn struct {
	store *fakeContactStore
}

func (c *fakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("fakeConn: Prepare not implemented")
}

func (c *fakeConn) Close() error { return nil }

func (c *fakeConn) Begin() (driver.Tx, error) { return fakeTx{}, nil }

func (c *fakeConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return fakeTx{}, nil
}

func (c *fakeConn) Ping(context.Context) error { return nil }

func (c *fakeConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	lower := strings.ToLower(strings.TrimSpace(query))
	if strings.HasPrefix(lower, "savepoint ") ||
		strings.HasPrefix(lower, "release savepoint ") ||
		strings.HasPrefix(lower, "rollback to savepoint ") {
		return driver.RowsAffected(0), nil
	}
	return driver.RowsAffected(1), nil
}

func (c *fakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	lower := strings.ToLower(strings.TrimSpace(query))
	if strings.HasPrefix(lower, "select ") {
		return c.handleSelect(query, args)
	}
	if strings.HasPrefix(lower, "insert ") {
		return c.handleInsert(query, args)
	}
	return nil, errors.New("fakeConn: unexpected query: " + query)
}

func (c *fakeConn) handleSelect(query string, args []driver.NamedValue) (driver.Rows, error) {
	lower := strings.ToLower(strings.TrimSpace(query))
	if strings.Contains(lower, "current_setting('app.current_tenant_id'") {
		if len(args) != 0 {
			return nil, errors.New("fakeConn: expected 0 args in current_setting lookup")
		}
		return &fakeRows{
			columns: []string{"coalesce"},
			rows:    [][]driver.Value{{c.store.currentTenantID}},
		}, nil
	}

	cols := parseSelectColumns(query)
	if len(args) != 2 {
		return nil, errors.New("fakeConn: expected 2 args in contact lookup")
	}
	tenantID, _ := args[0].Value.(int64)
	val, _ := args[1].Value.(string)

	whereIdx := strings.Index(lower, " where ")
	if whereIdx < 0 {
		return nil, errors.New("fakeConn: missing where clause in query: " + query)
	}
	whereClause := lower[whereIdx:]

	var col string
	switch {
	case strings.Contains(whereClause, `"email"`):
		col = "email"
	case strings.Contains(whereClause, `"phone"`):
		col = "phone"
	default:
		return nil, errors.New("fakeConn: unsupported lookup predicate in query: " + query)
	}

	c.store.selects = append(c.store.selects, recordedLookup{
		tenantID: tenantID,
		column:   col,
		value:    val,
	})

	for _, contact := range c.store.contacts {
		if contact.TenantID != tenantID {
			continue
		}
		if col == "email" && contact.Email != nil && *contact.Email == val {
			return newContactRows(cols, contact), nil
		}
		if col == "phone" && contact.Phone != nil && *contact.Phone == val {
			return newContactRows(cols, contact), nil
		}
	}

	return &fakeRows{columns: cols}, nil
}

func (c *fakeConn) handleInsert(query string, args []driver.NamedValue) (driver.Rows, error) {
	insertCols := parseInsertColumns(query)
	returningCols := parseReturningColumns(query)

	if c.store.injectUniqueOnce {
		c.store.injectUniqueOnce = false
		if c.store.onUniqueInject != nil {
			c.store.seed(*c.store.onUniqueInject)
			c.store.onUniqueInject = nil
		}
		return nil, errFakeUnique
	}

	rowMap := make(map[string]any, len(insertCols))
	for i, col := range insertCols {
		if i < len(args) {
			rowMap[col] = args[i].Value
		}
	}
	c.store.inserts = append(c.store.inserts, rowMap)

	contact := models.Contact{
		ID:       c.store.nextID,
		TenantID: asInt64(rowMap["tenant_id"]),
		UUID:     asString(rowMap["uuid"]),
		Name:     asString(rowMap["name"]),
		Email:    asStringPtr(rowMap["email"]),
		Phone:    asStringPtr(rowMap["phone"]),
	}
	if ts, ok := rowMap["created_at"].(time.Time); ok {
		contact.CreatedAt = ts
	}
	if ts, ok := rowMap["updated_at"].(time.Time); ok {
		contact.UpdatedAt = ts
	}
	c.store.nextID++
	c.store.contacts = append(c.store.contacts, contact)

	return newContactRows(returningCols, contact), nil
}

type fakeTx struct{}

func (fakeTx) Commit() error   { return nil }
func (fakeTx) Rollback() error { return nil }

type fakeRows struct {
	columns []string
	rows    [][]driver.Value
	index   int
}

func newContactRows(columns []string, c models.Contact) *fakeRows {
	row := make([]driver.Value, len(columns))
	for i, col := range columns {
		switch col {
		case "id":
			row[i] = c.ID
		case "tenant_id":
			row[i] = c.TenantID
		case "uuid":
			row[i] = c.UUID
		case "name":
			row[i] = c.Name
		case "email":
			if c.Email != nil {
				row[i] = *c.Email
			}
		case "phone":
			if c.Phone != nil {
				row[i] = *c.Phone
			}
		case "external_id":
			if c.ExternalID != nil {
				row[i] = *c.ExternalID
			}
		case "created_at":
			row[i] = c.CreatedAt
		case "updated_at":
			row[i] = c.UpdatedAt
		}
	}
	return &fakeRows{columns: columns, rows: [][]driver.Value{row}}
}

func (r *fakeRows) Columns() []string { return r.columns }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.index >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.index])
	r.index++
	return nil
}

func parseSelectColumns(query string) []string {
	lower := strings.ToLower(query)
	start := strings.Index(lower, "select ")
	end := strings.Index(lower, " from ")
	if start < 0 || end < 0 || end <= start+7 {
		return nil
	}
	return splitColumnList(query[start+7 : end])
}

func parseInsertColumns(query string) []string {
	openIdx := strings.IndexByte(query, '(')
	closeIdx := strings.IndexByte(query, ')')
	if openIdx < 0 || closeIdx <= openIdx {
		return nil
	}
	return splitColumnList(query[openIdx+1 : closeIdx])
}

func parseReturningColumns(query string) []string {
	lower := strings.ToLower(query)
	idx := strings.Index(lower, " returning ")
	if idx < 0 {
		return nil
	}
	return splitColumnList(query[idx+len(" returning "):])
}

func splitColumnList(raw string) []string {
	parts := strings.Split(raw, ",")
	cols := make([]string, 0, len(parts))
	for _, p := range parts {
		col := strings.TrimSpace(p)
		if dot := strings.LastIndexByte(col, '.'); dot >= 0 {
			col = col[dot+1:]
		}
		col = strings.Trim(col, `"`)
		if col != "" {
			cols = append(cols, col)
		}
	}
	return slices.Clip(cols)
}

func asInt64(v any) int64 {
	n, _ := v.(int64)
	return n
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func asStringPtr(v any) *string {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	return &s
}
