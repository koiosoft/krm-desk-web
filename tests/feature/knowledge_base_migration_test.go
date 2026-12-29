package feature_test

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/database/migrations"
	"app/tests"
)

type kbTenantFixture struct {
	tenantID         int64
	providerID       int64
	chatModelID      int64
	embeddingModelID int64
	profileID        int64
	inboxID          int64
	contactID        int64
	conversationID   int64
}

func seedKBFixture(t *testing.T, ctx context.Context, suffix string) kbTenantFixture {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, "KB Tenant "+suffix, "kb-tenant-"+suffix)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", suffix, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	fix := kbTenantFixture{tenantID: tenantID}
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(tenantID, 10)); err != nil {
			return err
		}

		fix.providerID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_providers (tenant_id, uuid, name, base_url)
			VALUES (?, gen_random_uuid(), ?, 'https://openrouter.ai/api/v1')
			RETURNING id
		`, tenantID, "KB Provider "+suffix)
		if err != nil {
			return err
		}

		fix.chatModelID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug)
			VALUES (?, gen_random_uuid(), ?, ?, ?)
			RETURNING id
		`, tenantID, fix.providerID, "Chat Model "+suffix, "openai/gpt-4o-mini-"+suffix)
		if err != nil {
			return err
		}

		fix.embeddingModelID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug, model_kind, embedding_dimensions)
			VALUES (?, gen_random_uuid(), ?, ?, ?, 'embedding', 1536)
			RETURNING id
		`, tenantID, fix.providerID, "Embed Model "+suffix, "openai/text-embedding-3-small-"+suffix)
		if err != nil {
			return err
		}

		fix.profileID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_profiles (tenant_id, uuid, name, primary_model_id)
			VALUES (?, gen_random_uuid(), ?, ?)
			RETURNING id
		`, tenantID, "KB Profile "+suffix, fix.chatModelID)
		if err != nil {
			return err
		}

		fix.inboxID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO inboxes (tenant_id, uuid, name, channel, encrypted_config, webhook_secret, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, 'whatsapp', 'enc', 'sec', NOW(), NOW())
			RETURNING id
		`, tenantID, "KB Inbox "+suffix)
		if err != nil {
			return err
		}

		fix.contactID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO contacts (tenant_id, uuid, name, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, NOW(), NOW())
			RETURNING id
		`, tenantID, "KB Contact "+suffix)
		if err != nil {
			return err
		}

		fix.conversationID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO conversations (tenant_id, uuid, inbox_id, contact_id, created_at, updated_at)
			VALUES (?, gen_random_uuid(), ?, ?, NOW(), NOW())
			RETURNING id
		`, tenantID, fix.inboxID, fix.contactID)
		return err
	}); err != nil {
		t.Fatalf("seed KB fixture %s: %v", suffix, err)
	}

	return fix
}

func kbZeroVectorLiteral() string {
	parts := make([]string, 1536)
	for i := range parts {
		parts[i] = "0"
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func kbExecExpectingError(t *testing.T, txCtx context.Context, desc, sqlState, substr, query string, args ...any) {
	t.Helper()
	err := db.Transaction(txCtx, func(spCtx context.Context) error {
		_, execErr := db.Exec(spCtx, query, args...)
		return execErr
	})
	if err == nil {
		t.Fatalf("%s: expected error (%s / %s), got nil", desc, sqlState, substr)
	}
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, strings.ToLower(sqlState)) && !strings.Contains(msg, strings.ToLower(substr)) {
		t.Fatalf("%s: expected %s / %q in error, got: %v", desc, sqlState, substr, err)
	}
}

func TestKnowledgeBaseMigrationSchemaConstraintsIndexesAndRLS(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()

	// 1. Verify registration order in migrations.All.
	prevIdx, currIdx := -1, -1
	for i, m := range migrations.All {
		if m.Name == "2024_01_01_000160_enforce_composite_tenant_foreign_keys" {
			prevIdx = i
		}
		if m.Name == "2024_01_01_000170_create_knowledge_base_and_rag_tables" {
			currIdx = i
		}
	}
	if prevIdx < 0 || currIdx != prevIdx+1 {
		t.Fatalf("expected 2024_01_01_000170_create_knowledge_base_and_rag_tables directly after 000160, got prev=%d curr=%d", prevIdx, currIdx)
	}

	// 2. Verify pgvector extension is installed.
	extCount, err := db.SelectOne[int64](ctx, "SELECT COUNT(*) FROM pg_extension WHERE extname = 'vector'")
	if err != nil || extCount != 1 {
		t.Fatalf("expected vector extension installed, count=%d err=%v", extCount, err)
	}

	// 3. Verify columns, types, identity, defaults, and generated tsvector.
	type colInfo struct {
		ColumnName    string  `db:"column_name"`
		DataType      string  `db:"data_type"`
		UdtName       string  `db:"udt_name"`
		IsNullable    string  `db:"is_nullable"`
		IsIdentity    string  `db:"is_identity"`
		IsGenerated   string  `db:"is_generated"`
		ColumnDefault *string `db:"column_default"`
	}
	loadCols := func(table string) map[string]colInfo {
		t.Helper()
		rows, qErr := db.Select[colInfo](ctx, `
			SELECT column_name, data_type, udt_name, is_nullable, is_identity, is_generated, column_default
			FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = ?
			ORDER BY ordinal_position
		`, table)
		if qErr != nil {
			t.Fatalf("query columns for %s: %v", table, qErr)
		}
		m := make(map[string]colInfo, len(rows))
		for _, r := range rows {
			m[r.ColumnName] = r
		}
		return m
	}
	type wantCol struct {
		dataType   string
		isNullable string
	}
	assertTable := func(table string, want map[string]wantCol, expectUpdatedAt bool) map[string]colInfo {
		t.Helper()
		cols := loadCols(table)
		id := cols["id"]
		if id.DataType != "bigint" || id.IsIdentity != "YES" || id.IsNullable != "NO" {
			t.Fatalf("%s.id unexpected: %+v", table, id)
		}
		if _, hasUpdatedAt := cols["updated_at"]; hasUpdatedAt != expectUpdatedAt {
			t.Fatalf("%s updated_at present=%v, want %v", table, hasUpdatedAt, expectUpdatedAt)
		}
		for name, spec := range want {
			got, ok := cols[name]
			if !ok {
				t.Fatalf("%s missing column %s", table, name)
			}
			if got.DataType != spec.dataType || got.IsNullable != spec.isNullable {
				t.Fatalf("%s.%s = (%s, nullable=%s), want (%s, nullable=%s)",
					table, name, got.DataType, got.IsNullable, spec.dataType, spec.isNullable)
			}
		}
		return cols
	}

	kcCols := assertTable("knowledge_collections", map[string]wantCol{
		"tenant_id":          {"bigint", "NO"},
		"uuid":               {"uuid", "NO"},
		"name":               {"text", "NO"},
		"slug":               {"text", "NO"},
		"kind":               {"text", "NO"},
		"visibility":         {"text", "NO"},
		"embedding_model_id": {"bigint", "YES"},
		"is_active":          {"boolean", "NO"},
		"created_at":         {"timestamp with time zone", "NO"},
		"updated_at":         {"timestamp with time zone", "NO"},
	}, true)
	if kcCols["kind"].ColumnDefault == nil || !strings.Contains(*kcCols["kind"].ColumnDefault, "business_snippets") {
		t.Fatalf("unexpected knowledge_collections.kind default: %v", kcCols["kind"].ColumnDefault)
	}
	if kcCols["visibility"].ColumnDefault == nil || !strings.Contains(*kcCols["visibility"].ColumnDefault, "ai_only") {
		t.Fatalf("unexpected knowledge_collections.visibility default: %v", kcCols["visibility"].ColumnDefault)
	}

	kiCols := assertTable("knowledge_items", map[string]wantCol{
		"tenant_id":      {"bigint", "NO"},
		"uuid":           {"uuid", "NO"},
		"collection_id":  {"bigint", "NO"},
		"slug":           {"text", "NO"},
		"title":          {"text", "NO"},
		"content":        {"text", "NO"},
		"injection_mode": {"text", "NO"},
		"priority":       {"integer", "NO"},
		"content_hash":   {"text", "NO"},
		"index_status":   {"text", "NO"},
		"last_error":     {"text", "YES"},
		"is_active":      {"boolean", "NO"},
		"metadata":       {"jsonb", "NO"},
		"created_at":     {"timestamp with time zone", "NO"},
		"updated_at":     {"timestamp with time zone", "NO"},
	}, true)
	if kiCols["injection_mode"].ColumnDefault == nil || !strings.Contains(*kiCols["injection_mode"].ColumnDefault, "on_demand") {
		t.Fatalf("unexpected knowledge_items.injection_mode default: %v", kiCols["injection_mode"].ColumnDefault)
	}
	if kiCols["priority"].ColumnDefault == nil || !strings.Contains(*kiCols["priority"].ColumnDefault, "100") {
		t.Fatalf("unexpected knowledge_items.priority default: %v", kiCols["priority"].ColumnDefault)
	}
	if kiCols["index_status"].ColumnDefault == nil || !strings.Contains(*kiCols["index_status"].ColumnDefault, "pending") {
		t.Fatalf("unexpected knowledge_items.index_status default: %v", kiCols["index_status"].ColumnDefault)
	}

	chunkCols := assertTable("knowledge_chunks", map[string]wantCol{
		"tenant_id":       {"bigint", "NO"},
		"uuid":            {"uuid", "NO"},
		"item_id":         {"bigint", "NO"},
		"chunk_index":     {"integer", "NO"},
		"content":         {"text", "NO"},
		"embedding":       {"USER-DEFINED", "NO"},
		"tsv":             {"tsvector", "YES"},
		"embedding_model": {"text", "NO"},
		"created_at":      {"timestamp with time zone", "NO"},
	}, false)
	if chunkCols["embedding"].UdtName != "vector" {
		t.Fatalf("expected knowledge_chunks.embedding udt vector, got %q", chunkCols["embedding"].UdtName)
	}
	if chunkCols["tsv"].IsGenerated != "ALWAYS" {
		t.Fatalf("expected knowledge_chunks.tsv to be generated ALWAYS, got %q", chunkCols["tsv"].IsGenerated)
	}
	embType, err := db.SelectOne[string](ctx, `
		SELECT format_type(a.atttypid, a.atttypmod)
		FROM pg_attribute a
		WHERE a.attrelid = 'public.knowledge_chunks'::regclass AND a.attname = 'embedding'
	`)
	if err != nil || embType != "vector(1536)" {
		t.Fatalf("expected knowledge_chunks.embedding type vector(1536), got %q err=%v", embType, err)
	}

	apkcCols := assertTable("ai_profile_knowledge_collections", map[string]wantCol{
		"tenant_id":     {"bigint", "NO"},
		"ai_profile_id": {"bigint", "NO"},
		"collection_id": {"bigint", "NO"},
		"priority":      {"integer", "NO"},
		"max_chunks":    {"integer", "NO"},
		"created_at":    {"timestamp with time zone", "NO"},
		"updated_at":    {"timestamp with time zone", "NO"},
	}, true)
	if apkcCols["max_chunks"].ColumnDefault == nil || !strings.Contains(*apkcCols["max_chunks"].ColumnDefault, "4") {
		t.Fatalf("unexpected ai_profile_knowledge_collections.max_chunks default: %v", apkcCols["max_chunks"].ColumnDefault)
	}

	modelCols := loadCols("ai_models")
	if modelCols["model_kind"].DataType != "text" || modelCols["model_kind"].IsNullable != "NO" ||
		modelCols["model_kind"].ColumnDefault == nil || !strings.Contains(*modelCols["model_kind"].ColumnDefault, "chat") {
		t.Fatalf("unexpected ai_models.model_kind: %+v", modelCols["model_kind"])
	}
	if modelCols["embedding_dimensions"].DataType != "integer" || modelCols["embedding_dimensions"].IsNullable != "YES" {
		t.Fatalf("unexpected ai_models.embedding_dimensions: %+v", modelCols["embedding_dimensions"])
	}

	turnLogCols := loadCols("ai_turn_logs")
	if _, hasUpdatedAt := turnLogCols["updated_at"]; hasUpdatedAt {
		t.Fatalf("ai_turn_logs must preserve append-only semantics without updated_at")
	}
	for _, col := range []string{"embedding_prompt_tokens", "embedding_latency_ms", "retrieval_latency_ms"} {
		if turnLogCols[col].DataType != "integer" || turnLogCols[col].IsNullable != "NO" ||
			turnLogCols[col].ColumnDefault == nil || !strings.Contains(*turnLogCols[col].ColumnDefault, "0") {
			t.Fatalf("unexpected ai_turn_logs.%s: %+v", col, turnLogCols[col])
		}
	}
	if turnLogCols["retrieval_mode"].DataType != "text" || turnLogCols["retrieval_mode"].IsNullable != "YES" {
		t.Fatalf("unexpected ai_turn_logs.retrieval_mode: %+v", turnLogCols["retrieval_mode"])
	}
	if turnLogCols["retrieved_chunks"].DataType != "jsonb" || turnLogCols["retrieved_chunks"].IsNullable != "NO" ||
		turnLogCols["retrieved_chunks"].ColumnDefault == nil || !strings.Contains(*turnLogCols["retrieved_chunks"].ColumnDefault, "[]") {
		t.Fatalf("unexpected ai_turn_logs.retrieved_chunks: %+v", turnLogCols["retrieved_chunks"])
	}

	// 4. Verify required indexes and absence of HNSW on knowledge_chunks.
	type idxRow struct {
		TableName string `db:"tablename"`
		IndexName string `db:"indexname"`
		IndexDef  string `db:"indexdef"`
	}
	idxRows, err := db.Select[idxRow](ctx, `
		SELECT tablename, indexname, indexdef
		FROM pg_indexes
		WHERE schemaname = 'public'
		  AND tablename IN ('knowledge_collections', 'knowledge_items', 'knowledge_chunks', 'ai_profile_knowledge_collections', 'ai_models')
	`)
	if err != nil {
		t.Fatalf("query indexes: %v", err)
	}
	idxByName := make(map[string]idxRow, len(idxRows))
	for _, r := range idxRows {
		idxByName[r.IndexName] = r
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
		row, ok := idxByName[name]
		if !ok {
			t.Fatalf("missing index %s", name)
		}
		if !strings.Contains(row.IndexDef, substr) {
			t.Fatalf("index %s definition %q missing %q", name, row.IndexDef, substr)
		}
	}

	// 5. Verify no RESTRICT foreign keys exist and all 5 new domain FKs are composite.
	type fkInfo struct {
		TableName string `db:"table_name"`
		ConName   string `db:"conname"`
		DelType   string `db:"confdeltype"`
		ConDef    string `db:"condef"`
	}
	fkRows, err := db.Select[fkInfo](ctx, `
		SELECT c.relname AS table_name, con.conname, con.confdeltype::text AS confdeltype, pg_get_constraintdef(con.oid) AS condef
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		WHERE con.contype = 'f'
		  AND c.relname IN ('knowledge_collections', 'knowledge_items', 'knowledge_chunks', 'ai_profile_knowledge_collections')
	`)
	if err != nil {
		t.Fatalf("query foreign keys: %v", err)
	}
	domainFKCount := 0
	for _, fk := range fkRows {
		if fk.DelType == "r" {
			t.Fatalf("foreign key %s.%s uses RESTRICT, which blocks tenant deletion", fk.TableName, fk.ConName)
		}
		if !strings.Contains(fk.ConDef, "REFERENCES tenants(") {
			domainFKCount++
			if !strings.Contains(fk.ConDef, "(tenant_id, ") {
				t.Fatalf("domain foreign key %s.%s is not composite tenant-scoped: %s", fk.TableName, fk.ConName, fk.ConDef)
			}
		}
	}
	if domainFKCount != 5 {
		t.Fatalf("expected 5 composite domain foreign keys across the 4 new tables, got %d", domainFKCount)
	}

	// 6. Verify RLS enabled + forced and 4 explicit policies on all 4 new tables.
	kbTables := []string{
		"knowledge_collections",
		"knowledge_items",
		"knowledge_chunks",
		"ai_profile_knowledge_collections",
	}
	for _, table := range kbTables {
		flags, err := db.SelectOne[struct {
			RelRowSecurity      bool `db:"relrowsecurity"`
			RelForceRowSecurity bool `db:"relforcerowsecurity"`
		}](ctx, `
			SELECT relrowsecurity, relforcerowsecurity
			FROM pg_class
			WHERE oid = ('public.' || ?)::regclass
		`, table)
		if err != nil || !flags.RelRowSecurity || !flags.RelForceRowSecurity {
			t.Fatalf("expected RLS enabled+forced on %s, got %+v err=%v", table, flags, err)
		}
		policies, err := db.Select[struct {
			PolicyName string `db:"policyname"`
			Cmd        string `db:"cmd"`
		}](ctx, `
			SELECT policyname, cmd
			FROM pg_policies
			WHERE schemaname = 'public' AND tablename = ?
		`, table)
		if err != nil {
			t.Fatalf("query policies for %s: %v", table, err)
		}
		wantPolicies := map[string]string{
			table + "_select_tenant": "SELECT",
			table + "_insert_tenant": "INSERT",
			table + "_update_tenant": "UPDATE",
			table + "_delete_tenant": "DELETE",
		}
		if len(policies) != 4 {
			t.Fatalf("expected 4 policies on %s, got %d (%+v)", table, len(policies), policies)
		}
		for _, p := range policies {
			if wantPolicies[p.PolicyName] != p.Cmd {
				t.Fatalf("unexpected policy on %s: %+v", table, p)
			}
		}
	}

	// 7. Verify krm_app role privileges (least privilege, no bypass RLS) and runtime behavior.
	roleAttrs, err := db.SelectOne[struct {
		Super      bool `db:"rolsuper"`
		CreateDB   bool `db:"rolcreatedb"`
		CreateRole bool `db:"rolcreaterole"`
		BypassRLS  bool `db:"rolbypassrls"`
	}](ctx, `
		SELECT rolsuper, rolcreatedb, rolcreaterole, rolbypassrls
		FROM pg_roles
		WHERE rolname = 'krm_app'
	`)
	if err != nil {
		t.Fatalf("query krm_app role: %v", err)
	}
	if roleAttrs.Super || roleAttrs.CreateDB || roleAttrs.CreateRole || roleAttrs.BypassRLS {
		t.Fatalf("krm_app role violates least privilege: %+v", roleAttrs)
	}

	t1 := seedKBFixture(t, ctx, "one")
	t2 := seedKBFixture(t, ctx, "two")
	zeroVec := kbZeroVectorLiteral()

	var t1ColID, t1ItemID, t1ChunkID, t1JoinID int64
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(t1.tenantID, 10)); err != nil {
			return err
		}

		// Verify extension guard behavior when vector already exists under non-superuser krm_app.
		if _, err := db.Exec(txCtx, `DO $$
		BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector') THEN
				IF current_setting('is_superuser') = 'on' THEN
					CREATE EXTENSION IF NOT EXISTS vector;
				ELSE
					RAISE EXCEPTION 'pgvector extension "vector" is not installed; run psql -U postgres';
				END IF;
			END IF;
		END
		$$;`); err != nil {
			return fmt.Errorf("extension guard failed for krm_app: %w", err)
		}

		t1ColID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO knowledge_collections (tenant_id, uuid, name, slug, embedding_model_id)
			VALUES (?, gen_random_uuid(), 'Preguntas Frecuentes', 'faq', ?)
			RETURNING id
		`, t1.tenantID, t1.embeddingModelID)
		if err != nil {
			return err
		}

		// Nullable embedding_model_id allowed.
		if _, err := db.Exec(txCtx, `
			INSERT INTO knowledge_collections (tenant_id, uuid, name, slug)
			VALUES (?, gen_random_uuid(), 'Sin Embedding', 'no-embed')
		`, t1.tenantID); err != nil {
			return err
		}

		t1ItemID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO knowledge_items (tenant_id, uuid, collection_id, slug, title, content, content_hash)
			VALUES (?, gen_random_uuid(), ?, 'horarios', 'Horarios de atención', 'Atendemos de lunes a viernes de 9 a 18 horas.', 'sha256:abc')
			RETURNING id
		`, t1.tenantID, t1ColID)
		if err != nil {
			return err
		}

		t1ChunkID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO knowledge_chunks (tenant_id, uuid, item_id, chunk_index, content, embedding, embedding_model)
			VALUES (?, gen_random_uuid(), ?, 0, 'Atendemos de lunes a viernes de 9 a 18 horas.', ?::vector(1536), 'openai/text-embedding-3-small')
			RETURNING id
		`, t1.tenantID, t1ItemID, zeroVec)
		if err != nil {
			return err
		}

		// Verify generated Spanish tsvector works.
		tsvMatches, err := db.SelectOne[int64](txCtx, `
			SELECT COUNT(*)
			FROM knowledge_chunks
			WHERE id = ? AND tsv @@ websearch_to_tsquery('spanish', 'atendiendo lunes')
		`, t1ChunkID)
		if err != nil || tsvMatches != 1 {
			t.Fatalf("expected Spanish tsvector match for chunk %d, got count=%d err=%v", t1ChunkID, tsvMatches, err)
		}

		t1JoinID, err = db.SelectOne[int64](txCtx, `
			INSERT INTO ai_profile_knowledge_collections (tenant_id, ai_profile_id, collection_id)
			VALUES (?, ?, ?)
			RETURNING id
		`, t1.tenantID, t1.profileID, t1ColID)
		if err != nil {
			return err
		}

		// Verify CHECK constraints via runtime failures.
		kbExecExpectingError(t, txCtx, "invalid collection kind", "23514", "knowledge_collections_kind_check",
			`INSERT INTO knowledge_collections (tenant_id, uuid, name, slug, kind) VALUES (?, gen_random_uuid(), 'Bad', 'bad-kind', 'docs')`, t1.tenantID)
		kbExecExpectingError(t, txCtx, "invalid collection visibility", "23514", "knowledge_collections_visibility_check",
			`INSERT INTO knowledge_collections (tenant_id, uuid, name, slug, visibility) VALUES (?, gen_random_uuid(), 'Bad', 'bad-vis', 'public')`, t1.tenantID)
		kbExecExpectingError(t, txCtx, "invalid item injection_mode", "23514", "knowledge_items_injection_mode_check",
			`INSERT INTO knowledge_items (tenant_id, uuid, collection_id, slug, title, content, content_hash, injection_mode) VALUES (?, gen_random_uuid(), ?, 'bad-mode', 'T', 'C', 'h', 'never')`, t1.tenantID, t1ColID)
		kbExecExpectingError(t, txCtx, "invalid item index_status", "23514", "knowledge_items_index_status_check",
			`INSERT INTO knowledge_items (tenant_id, uuid, collection_id, slug, title, content, content_hash, index_status) VALUES (?, gen_random_uuid(), ?, 'bad-status', 'T', 'C', 'h', 'indexing')`, t1.tenantID, t1ColID)
		kbExecExpectingError(t, txCtx, "negative chunk_index", "23514", "knowledge_chunks_chunk_index_check",
			`INSERT INTO knowledge_chunks (tenant_id, uuid, item_id, chunk_index, content, embedding, embedding_model) VALUES (?, gen_random_uuid(), ?, -1, 'C', ?::vector(1536), 'm')`, t1.tenantID, t1ItemID, zeroVec)
		kbExecExpectingError(t, txCtx, "max_chunks below 1", "23514", "ai_profile_knowledge_collections_max_chunks_check",
			`UPDATE ai_profile_knowledge_collections SET max_chunks = 0 WHERE id = ?`, t1JoinID)
		kbExecExpectingError(t, txCtx, "max_chunks above 20", "23514", "ai_profile_knowledge_collections_max_chunks_check",
			`UPDATE ai_profile_knowledge_collections SET max_chunks = 21 WHERE id = ?`, t1JoinID)
		kbExecExpectingError(t, txCtx, "chat model with embedding_dimensions", "23514", "ai_models_kind_dimensions_check",
			`INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug, model_kind, embedding_dimensions) VALUES (?, gen_random_uuid(), ?, 'Bad Chat', 'bad-chat', 'chat', 1536)`, t1.tenantID, t1.providerID)
		kbExecExpectingError(t, txCtx, "embedding model without dimensions", "23514", "ai_models_kind_dimensions_check",
			`INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug, model_kind, embedding_dimensions) VALUES (?, gen_random_uuid(), ?, 'Bad Embed', 'bad-embed', 'embedding', NULL)`, t1.tenantID, t1.providerID)
		kbExecExpectingError(t, txCtx, "embedding_dimensions > 4096", "23514", "ai_models_embedding_dimensions_check",
			`INSERT INTO ai_models (tenant_id, uuid, ai_provider_id, name, model_slug, model_kind, embedding_dimensions) VALUES (?, gen_random_uuid(), ?, 'Too Big', 'too-big', 'embedding', 4097)`, t1.tenantID, t1.providerID)
		kbExecExpectingError(t, txCtx, "negative embedding_prompt_tokens", "23514", "ai_turn_logs_embedding_prompt_tokens_check",
			`INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, outcome, embedding_prompt_tokens) VALUES (?, gen_random_uuid(), ?, 'sent', -1)`, t1.tenantID, t1.conversationID)
		kbExecExpectingError(t, txCtx, "invalid retrieval_mode", "23514", "ai_turn_logs_retrieval_mode_check",
			`INSERT INTO ai_turn_logs (tenant_id, uuid, conversation_id, outcome, retrieval_mode) VALUES (?, gen_random_uuid(), ?, 'sent', 'vector_only')`, t1.tenantID, t1.conversationID)

		// ON DELETE NO ACTION prevents deleting an embedding model referenced by knowledge_collections.
		kbExecExpectingError(t, txCtx, "delete referenced embedding model", "23503", "knowledge_collections_tenant_embedding_model_foreign",
			`DELETE FROM ai_models WHERE id = ?`, t1.embeddingModelID)

		if _, err := db.Exec(txCtx, "RESET ROLE"); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("t1 krm_app transaction failed: %v", err)
	}

	// 8. Verify cross-tenant RLS isolation and cross-tenant composite FK rejection under t2.
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		if _, err := db.Exec(txCtx, "SET LOCAL ROLE krm_app"); err != nil {
			return err
		}
		if _, err := db.Exec(txCtx, "SELECT set_config('app.current_tenant_id', ?, true)", strconv.FormatInt(t2.tenantID, 10)); err != nil {
			return err
		}

		for _, table := range kbTables {
			cnt, err := db.SelectOne[int64](txCtx, fmt.Sprintf("SELECT COUNT(*) FROM %s", table))
			if err != nil {
				return err
			}
			if cnt != 0 {
				t.Fatalf("expected 0 %s rows visible to tenant 2, got %d", table, cnt)
			}
		}

		// Cross-tenant INSERT blocked by RLS WITH CHECK.
		kbExecExpectingError(t, txCtx, "cross-tenant RLS insert knowledge_collections", "42501", "row-level security",
			`INSERT INTO knowledge_collections (tenant_id, uuid, name, slug) VALUES (?, gen_random_uuid(), 'Leak', 'leak')`, t1.tenantID)

		// Cross-tenant composite FKs rejected when inserting for t2 referencing t1 IDs.
		kbExecExpectingError(t, txCtx, "cross-tenant FK collection->embedding_model", "23503", "knowledge_collections_tenant_embedding_model_foreign",
			`INSERT INTO knowledge_collections (tenant_id, uuid, name, slug, embedding_model_id) VALUES (?, gen_random_uuid(), 'Cross', 'cross', ?)`, t2.tenantID, t1.embeddingModelID)
		kbExecExpectingError(t, txCtx, "cross-tenant FK item->collection", "23503", "knowledge_items_tenant_collection_foreign",
			`INSERT INTO knowledge_items (tenant_id, uuid, collection_id, slug, title, content, content_hash) VALUES (?, gen_random_uuid(), ?, 'cross', 'T', 'C', 'h')`, t2.tenantID, t1ColID)
		kbExecExpectingError(t, txCtx, "cross-tenant FK chunk->item", "23503", "knowledge_chunks_tenant_item_foreign",
			`INSERT INTO knowledge_chunks (tenant_id, uuid, item_id, chunk_index, content, embedding, embedding_model) VALUES (?, gen_random_uuid(), ?, 0, 'C', ?::vector(1536), 'm')`, t2.tenantID, t1ItemID, zeroVec)
		kbExecExpectingError(t, txCtx, "cross-tenant FK profile_collection->profile", "23503", "ai_profile_knowledge_collections_tenant_profile_foreign",
			`INSERT INTO ai_profile_knowledge_collections (tenant_id, ai_profile_id, collection_id) VALUES (?, ?, ?)`, t2.tenantID, t1.profileID, t1ColID)

		// Create t2 collection to test cross-tenant collection FK on join table.
		t2ColID, err := db.SelectOne[int64](txCtx, `
			INSERT INTO knowledge_collections (tenant_id, uuid, name, slug)
			VALUES (?, gen_random_uuid(), 'T2 Col', 't2-col')
			RETURNING id
		`, t2.tenantID)
		if err != nil {
			return err
		}
		kbExecExpectingError(t, txCtx, "cross-tenant FK profile_collection->collection", "23503", "ai_profile_knowledge_collections_tenant_collection_foreign",
			`INSERT INTO ai_profile_knowledge_collections (tenant_id, ai_profile_id, collection_id) VALUES (?, ?, ?)`, t2.tenantID, t2.profileID, t1ColID)

		// Valid join for t2 so we verify tenant cascade deletion cleanly below.
		if _, err := db.Exec(txCtx, `
			INSERT INTO ai_profile_knowledge_collections (tenant_id, ai_profile_id, collection_id)
			VALUES (?, ?, ?)
		`, t2.tenantID, t2.profileID, t2ColID); err != nil {
			return err
		}

		if _, err := db.Exec(txCtx, "RESET ROLE"); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("t2 krm_app transaction failed: %v", err)
	}

	// 9. Verify tenant deletion succeeds without RESTRICT clauses blocking cascade.
	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	res, err := db.Exec(ctx, "DELETE FROM tenants WHERE id = ?", t1.tenantID)
	if err != nil {
		t.Fatalf("expected DELETE FROM tenants to cascade without RESTRICT errors, got: %v", err)
	}
	if affected, aErr := res.RowsAffected(); aErr != nil || affected != 1 {
		t.Fatalf("expected 1 deleted tenant row, got affected=%d err=%v", affected, aErr)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}
}
