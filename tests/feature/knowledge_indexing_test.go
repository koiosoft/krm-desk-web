package feature_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/jobs"
	"app/llm"
	"app/models"
	"app/services"
)

type knowledgeIndexingFixture struct {
	tenantID   int64
	tenantUUID string
	provider   models.AIProvider
	embedModel models.AIModel
	chatModel  models.AIModel
	collection models.KnowledgeCollection
	item       models.KnowledgeItem
}

func seedKnowledgeIndexingFixture(t *testing.T, ctx context.Context, slug, baseURL string) knowledgeIndexingFixture {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantRow, err := db.SelectOne[struct {
		ID   int64  `db:"id"`
		UUID string `db:"uuid"`
	}](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id, uuid
	`, "Knowledge Index Tenant "+slug, "ki-"+slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	encKey, err := crypt.EncryptString(ctx, "sk-or-v1-index-secret-"+slug)
	if err != nil {
		t.Fatalf("encrypt api key: %v", err)
	}

	fix := knowledgeIndexingFixture{
		tenantID:   tenantRow.ID,
		tenantUUID: tenantRow.UUID,
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantRow.ID, func(txCtx context.Context) error {
		provider := models.AIProvider{
			TenantID:        tenantRow.ID,
			Name:            "Embed Provider " + slug,
			Driver:          models.AIProviderDriverOpenAICompatible,
			BaseURL:         baseURL,
			EncryptedAPIKey: &encKey,
			ExtraHeaders:    db.NewJSON(map[string]string{"X-Knowledge-Scope": "indexing"}),
			IsActive:        true,
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return err
		}
		fix.provider = provider

		dims := models.KnowledgeChunkEmbeddingDimensions
		timeoutMS := 5000
		embedModel := models.AIModel{
			TenantID:            tenantRow.ID,
			AIProviderID:        provider.ID,
			Name:                "Embed Small " + slug,
			ModelSlug:           "openai/text-embedding-3-small",
			ModelKind:           models.AIModelKindEmbedding,
			EmbeddingDimensions: &dims,
			CreditTier:          models.AIModelCreditTier1x,
			TimeoutMS:           &timeoutMS,
			IsActive:            true,
		}
		if err := model.Create(txCtx, &embedModel); err != nil {
			return err
		}
		fix.embedModel = embedModel

		chatModel := models.AIModel{
			TenantID:     tenantRow.ID,
			AIProviderID: provider.ID,
			Name:         "Chat Model " + slug,
			ModelSlug:    "openai/gpt-4o-mini",
			ModelKind:    models.AIModelKindChat,
			CreditTier:   models.AIModelCreditTier1x,
			IsActive:     true,
		}
		if err := model.Create(txCtx, &chatModel); err != nil {
			return err
		}
		fix.chatModel = chatModel

		col := models.KnowledgeCollection{
			TenantID:         tenantRow.ID,
			Name:             "Knowledge Policies " + slug,
			Slug:             "knowledge-policies-" + slug,
			Kind:             models.KnowledgeCollectionKindBusinessSnippets,
			Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
			EmbeddingModelID: &embedModel.ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &col); err != nil {
			return err
		}
		fix.collection = col

		title := "Soporte y Envíos Internacionales"
		content := strings.Repeat("Nuestros envíos internacionales salen todos los días hábiles desde Bogotá con seguimiento completo. ", 18)
		hash := services.ComputeKnowledgeContentHash(title, content, models.KnowledgeItemInjectionModeOnDemand)

		item := models.KnowledgeItem{
			TenantID:      tenantRow.ID,
			CollectionID:  col.ID,
			Slug:          "envios-internacionales-" + slug,
			Title:         title,
			Content:       content,
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      10,
			ContentHash:   hash,
			IndexStatus:   models.KnowledgeItemIndexStatusPending,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &item); err != nil {
			return err
		}
		fix.item = item

		return nil
	}); err != nil {
		t.Fatalf("seed knowledge indexing fixture %s: %v", slug, err)
	}

	return fix
}

func installOfflineEmbeddingHTTPServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()

	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)

	reg := llm.NewRegistry()
	if err := reg.RegisterFactory(models.AIProviderDriverOpenAICompatible, func(c *http.Client) llm.LLMDriver {
		return llm.NewOpenAICompatibleDriver(c, llm.WithDestinationOptions(
			llm.WithTestServerURL(srv.URL),
		))
	}); err != nil {
		t.Fatalf("register OpenAI-compatible factory: %v", err)
	}

	prevReg := int005OverrideLLMRegistry
	prevClient := int006OverrideLLMClient
	int005OverrideLLMRegistry = reg
	int006OverrideLLMClient = srv.Client()
	t.Cleanup(func() {
		int005OverrideLLMRegistry = prevReg
		int006OverrideLLMClient = prevClient
	})

	return srv
}

func writeOpenAIEmbeddingsSuccess(w http.ResponseWriter, modelSlug string, inputs []string, promptTokens int) {
	type embObj struct {
		Object    string    `json:"object"`
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	}
	data := make([]embObj, len(inputs))
	for i := range inputs {
		vec := make([]float32, models.KnowledgeChunkEmbeddingDimensions)
		vec[i%models.KnowledgeChunkEmbeddingDimensions] = 1.0
		data[i] = embObj{
			Object:    "embedding",
			Index:     i,
			Embedding: vec,
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"object": "list",
		"model":  modelSlug,
		"data":   data,
		"usage": map[string]any{
			"prompt_tokens": promptTokens,
			"total_tokens":  promptTokens,
		},
	})
}

func queryObserverKnowledgeTxAndLocks(ctx context.Context, observerDB *db.DB) (int, int, error) {
	var openTxCount int
	if err := observerDB.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM pg_stat_activity
		WHERE datname = current_database()
		  AND pid <> pg_backend_pid()
		  AND state LIKE 'idle in transaction%'
	`).Scan(&openTxCount); err != nil {
		return 0, 0, err
	}

	var lockCount int
	if err := observerDB.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM pg_locks l
		JOIN pg_class c ON c.oid = l.relation
		WHERE c.relname IN ('knowledge_collections', 'knowledge_items', 'knowledge_chunks')
		  AND l.pid <> pg_backend_pid()
	`).Scan(&lockCount); err != nil {
		return 0, 0, err
	}

	return openTxCount, lockCount, nil
}

func reloadKnowledgeItemIntegration(t *testing.T, ctx context.Context, tenantID, itemID int64) models.KnowledgeItem {
	t.Helper()

	var item models.KnowledgeItem
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		var err error
		item, err = model.Query[models.KnowledgeItem]().
			WhereEq("tenant_id", tenantID).
			WhereEq("id", itemID).
			First(txCtx)
		return err
	}); err != nil {
		t.Fatalf("reload knowledge item %d: %v", itemID, err)
	}
	return item
}

func TestKnowledgeIndexingIntegration(t *testing.T) {
	t.Run("always_include marks ready at zero embedding tokens and zero HTTP calls", func(t *testing.T) {
		client, _ := newAIPipelineTestClient(t, nil)
		ctx := client.Context()

		var httpCalls atomic.Int32
		srv := installOfflineEmbeddingHTTPServer(t, func(w http.ResponseWriter, r *http.Request) {
			httpCalls.Add(1)
			http.Error(w, "unexpected embedding call", http.StatusInternalServerError)
		})

		fix := seedKnowledgeIndexingFixture(t, ctx, "always-include", srv.URL+"/v1")

		var alwaysItem models.KnowledgeItem
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			// Also remove embedding_model_id to prove always_include does not require an embedding model.
			if err := model.Update(txCtx, &fix.collection, db.Values{"embedding_model_id": nil}); err != nil {
				return err
			}
			title := "Identidad de Empresa"
			content := "KOIOSOFT es una firma de arquitectura de software."
			alwaysItem = models.KnowledgeItem{
				TenantID:      fix.tenantID,
				CollectionID:  fix.collection.ID,
				Slug:          "identidad-empresa",
				Title:         title,
				Content:       content,
				InjectionMode: models.KnowledgeItemInjectionModeAlwaysInclude,
				Priority:      5,
				ContentHash:   services.ComputeKnowledgeContentHash(title, content, models.KnowledgeItemInjectionModeAlwaysInclude),
				IndexStatus:   models.KnowledgeItemIndexStatusPending,
				IsActive:      true,
			}
			return model.Create(txCtx, &alwaysItem)
		}); err != nil {
			t.Fatalf("create always_include item: %v", err)
		}

		client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              alwaysItem.ID,
			ItemUUID:            alwaysItem.UUID,
			ExpectedContentHash: alwaysItem.ContentHash,
		}).AssertSucceeded()

		if httpCalls.Load() != 0 {
			t.Fatalf("expected 0 HTTP embedding calls, got %d", httpCalls.Load())
		}

		got := reloadKnowledgeItemIntegration(t, ctx, fix.tenantID, alwaysItem.ID)
		if got.IndexStatus != models.KnowledgeItemIndexStatusReady || got.LastError != nil {
			t.Fatalf("expected always_include item ready with nil error, got status=%q err=%v", got.IndexStatus, got.LastError)
		}
	})

	t.Run("no open transaction during HTTP, generated tsv, cast vector writes, and atomic chunk replacement", func(t *testing.T) {
		client, dbURL := newAIPipelineTestClient(t, nil)
		ctx := client.Context()
		observerDB := openAIPipelineObserverDB(t, dbURL)

		var (
			httpCalls      atomic.Int32
			seenAuthHeader string
			seenExtra      string
			seenModel      string
			seenInputs     []string
			openTxAtHTTP   int
			locksAtHTTP    int
			observerErr    error
		)
		srv := installOfflineEmbeddingHTTPServer(t, func(w http.ResponseWriter, r *http.Request) {
			httpCalls.Add(1)
			seenAuthHeader = r.Header.Get("Authorization")
			seenExtra = r.Header.Get("X-Knowledge-Scope")
			openTxAtHTTP, locksAtHTTP, observerErr = queryObserverKnowledgeTxAndLocks(context.Background(), observerDB)

			var body struct {
				Model string   `json:"model"`
				Input []string `json:"input"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			seenModel = body.Model
			seenInputs = body.Input
			writeOpenAIEmbeddingsSuccess(w, body.Model, body.Input, 37)
		})

		fix := seedKnowledgeIndexingFixture(t, ctx, "atomic-replace", srv.URL+"/v1")

		// Pre-seed stale chunk and failed status to verify atomic replacement.
		staleVec := make([]float32, models.KnowledgeChunkEmbeddingDimensions)
		staleVec[50] = 1.0
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
				TenantID:       fix.tenantID,
				ItemID:         fix.item.ID,
				ChunkIndex:     0,
				Content:        "Texto obsoleto de prueba",
				Embedding:      db.Vector(staleVec),
				EmbeddingModel: "old/model",
			}); err != nil {
				return err
			}
			return model.Update(txCtx, &fix.item, db.Values{
				"index_status": models.KnowledgeItemIndexStatusFailed,
				"last_error":   "previous outage",
			})
		}); err != nil {
			t.Fatalf("seed prior chunk: %v", err)
		}

		expectedChunks := services.ChunkKnowledgeText(fix.item.Title, fix.item.Content)
		if len(expectedChunks) < 2 {
			t.Fatalf("expected multi-chunk fixture, got %d", len(expectedChunks))
		}

		client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: fix.item.ContentHash,
		}).AssertSucceeded()

		if observerErr != nil {
			t.Fatalf("observer query error: %v", observerErr)
		}
		if httpCalls.Load() != 1 {
			t.Fatalf("expected 1 embedding HTTP call, got %d", httpCalls.Load())
		}
		if openTxAtHTTP != 0 || locksAtHTTP != 0 {
			t.Fatalf("held DB tx/locks during embedding HTTP: openTx=%d locks=%d", openTxAtHTTP, locksAtHTTP)
		}
		if seenAuthHeader != "Bearer sk-or-v1-index-secret-atomic-replace" {
			t.Fatalf("unexpected Authorization header: %q", seenAuthHeader)
		}
		if seenExtra != "indexing" {
			t.Fatalf("expected X-Knowledge-Scope=indexing, got %q", seenExtra)
		}
		if seenModel != fix.embedModel.ModelSlug || !reflect.DeepEqual(seenInputs, expectedChunks) {
			t.Fatalf("unexpected embed payload: model=%q inputs=%d want=%d", seenModel, len(seenInputs), len(expectedChunks))
		}

		gotItem := reloadKnowledgeItemIntegration(t, ctx, fix.tenantID, fix.item.ID)
		if gotItem.IndexStatus != models.KnowledgeItemIndexStatusReady || gotItem.LastError != nil {
			t.Fatalf("expected ready item with nil error, got status=%q err=%v", gotItem.IndexStatus, gotItem.LastError)
		}

		type chunkRow struct {
			ChunkIndex     int     `db:"chunk_index"`
			Content        string  `db:"content"`
			EmbeddingModel string  `db:"embedding_model"`
			Dims           int     `db:"dims"`
			TSVMatch       bool    `db:"tsv_match"`
			CosineSelf     float64 `db:"cosine_self"`
		}
		var rows []chunkRow
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			rows, err = db.Select[chunkRow](txCtx, `
				SELECT
					chunk_index,
					content,
					embedding_model,
					vector_dims(embedding) AS dims,
					(tsv @@ plainto_tsquery('spanish', 'envíos internacionales Bogotá')) AS tsv_match,
					(1.0 - (embedding <=> ?::vector))::double precision AS cosine_self
				FROM knowledge_chunks
				WHERE tenant_id = ? AND item_id = ?
				ORDER BY chunk_index ASC
			`, makeKnowledgeZeroVectorLiteral(), fix.tenantID, fix.item.ID)
			return err
		}); err != nil {
			t.Fatalf("query knowledge_chunks: %v", err)
		}

		if len(rows) != len(expectedChunks) {
			t.Fatalf("chunk count = %d, want %d", len(rows), len(expectedChunks))
		}
		for i, r := range rows {
			if r.ChunkIndex != i || r.Content != expectedChunks[i] || r.EmbeddingModel != fix.embedModel.ModelSlug || r.Dims != 1536 || !r.TSVMatch {
				t.Fatalf("unexpected chunk[%d]: %+v", i, r)
			}
		}
		if rows[0].CosineSelf < 0.999 {
			t.Fatalf("expected chunk 0 basis vector [1,0,...] cosine ~1.0, got %v", rows[0].CosineSelf)
		}
	})

	t.Run("invalid-model failure marks item failed permanently with zero HTTP calls", func(t *testing.T) {
		client, _ := newAIPipelineTestClient(t, nil)
		ctx := client.Context()

		var httpCalls atomic.Int32
		srv := installOfflineEmbeddingHTTPServer(t, func(w http.ResponseWriter, r *http.Request) {
			httpCalls.Add(1)
			http.Error(w, "unexpected", http.StatusInternalServerError)
		})

		fix := seedKnowledgeIndexingFixture(t, ctx, "invalid-model", srv.URL+"/v1")

		// Point collection at chat model instead of embedding model.
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.collection, db.Values{"embedding_model_id": fix.chatModel.ID})
		}); err != nil {
			t.Fatalf("update collection to chat model: %v", err)
		}

		res := client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: fix.item.ContentHash,
		})
		res.AssertFailed()
		if res.Retryable {
			t.Fatal("expected invalid-model config error to be non-retryable")
		}
		if httpCalls.Load() != 0 {
			t.Fatalf("expected 0 HTTP calls on invalid model, got %d", httpCalls.Load())
		}

		got := reloadKnowledgeItemIntegration(t, ctx, fix.tenantID, fix.item.ID)
		if got.IndexStatus != models.KnowledgeItemIndexStatusFailed || got.LastError == nil || !strings.Contains(*got.LastError, "not an embedding model") {
			t.Fatalf("unexpected failed item state: status=%q err=%v", got.IndexStatus, got.LastError)
		}
	})

	t.Run("retryable sanitized embedding failures on HTTP 429 and invalid vectors", func(t *testing.T) {
		client, _ := newAIPipelineTestClient(t, nil)
		ctx := client.Context()

		var mode atomic.Int32
		srv := installOfflineEmbeddingHTTPServer(t, func(w http.ResponseWriter, r *http.Request) {
			if mode.Load() == 0 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"message":"rate limit Authorization: Bearer sk-or-v1-should-never-persist"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","model":"openai/text-embedding-3-small","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}]}`))
		})

		fix := seedKnowledgeIndexingFixture(t, ctx, "retryable-fail", srv.URL+"/v1")

		// 1. HTTP 429 -> retryable + sanitized last_error.
		res429 := client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: fix.item.ContentHash,
		})
		res429.AssertFailed()
		if !res429.Retryable {
			t.Fatal("expected HTTP 429 failure to be retryable")
		}
		if res429.Err == nil || strings.Contains(res429.Err.Error(), "sk-or-v1-should-never-persist") {
			t.Fatalf("returned error leaked secret: %v", res429.Err)
		}
		got := reloadKnowledgeItemIntegration(t, ctx, fix.tenantID, fix.item.ID)
		if got.IndexStatus != models.KnowledgeItemIndexStatusFailed || got.LastError == nil ||
			strings.Contains(*got.LastError, "sk-or-v1-should-never-persist") {
			t.Fatalf("unexpected persisted failure state: status=%q err=%v", got.IndexStatus, got.LastError)
		}

		// 2. Invalid vector dimensions -> retryable + sanitized last_error.
		mode.Store(1)
		resVec := client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: fix.item.ContentHash,
		})
		resVec.AssertFailed()
		if !resVec.Retryable {
			t.Fatal("expected invalid vector response to be retryable")
		}
		got2 := reloadKnowledgeItemIntegration(t, ctx, fix.tenantID, fix.item.ID)
		if got2.IndexStatus != models.KnowledgeItemIndexStatusFailed || got2.LastError == nil || *got2.LastError == "" {
			t.Fatalf("expected failed status and sanitized last_error on invalid vector, got status=%q err=%v", got2.IndexStatus, got2.LastError)
		}
	})

	t.Run("stale hashes rejected before HTTP and after in-flight content change", func(t *testing.T) {
		client, _ := newAIPipelineTestClient(t, nil)
		ctx := client.Context()

		var httpCalls atomic.Int32
		var inflightUpdateDone atomic.Bool
		var fix knowledgeIndexingFixture

		newTitle := "Soporte Actualizado En Vuelo"
		newContent := "Nuevo contenido editado mientras se ejecutaban embeddings."
		newHash := services.ComputeKnowledgeContentHash(newTitle, newContent, models.KnowledgeItemInjectionModeOnDemand)

		srv := installOfflineEmbeddingHTTPServer(t, func(w http.ResponseWriter, r *http.Request) {
			httpCalls.Add(1)
			var body struct {
				Model string   `json:"model"`
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)

			if !inflightUpdateDone.Swap(true) {
				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					return model.Update(txCtx, &fix.item, db.Values{
						"title":        newTitle,
						"content":      newContent,
						"content_hash": newHash,
						"index_status": models.KnowledgeItemIndexStatusPending,
					})
				}); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
			}

			writeOpenAIEmbeddingsSuccess(w, body.Model, body.Input, 21)
		})

		fix = seedKnowledgeIndexingFixture(t, ctx, "stale-hashes", srv.URL+"/v1")

		// Seed existing preserved chunk.
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			_, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
				TenantID:       fix.tenantID,
				ItemID:         fix.item.ID,
				ChunkIndex:     0,
				Content:        "Chunk previo preservado",
				Embedding:      makeBasisVecForIntegration(3, 1.0),
				EmbeddingModel: fix.embedModel.ModelSlug,
			})
			return err
		}); err != nil {
			t.Fatalf("seed preserved chunk: %v", err)
		}

		// 1. Stale hash BEFORE HTTP -> exits cleanly with zero HTTP calls.
		client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: "stale-hash-before-http",
		}).AssertSucceeded()
		if httpCalls.Load() != 0 {
			t.Fatalf("expected 0 HTTP calls for pre-HTTP stale hash, got %d", httpCalls.Load())
		}

		// 2. Stale hash AFTER in-flight content change -> discards second tx write and preserves newHash/pending/prior chunk.
		client.Attempt(jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: fix.item.ContentHash,
		}).AssertSucceeded()

		if httpCalls.Load() != 1 {
			t.Fatalf("expected 1 HTTP call, got %d", httpCalls.Load())
		}

		got := reloadKnowledgeItemIntegration(t, ctx, fix.tenantID, fix.item.ID)
		if got.ContentHash != newHash || got.IndexStatus != models.KnowledgeItemIndexStatusPending {
			t.Fatalf("stale job overwrote in-flight edit: hash=%q status=%q", got.ContentHash, got.IndexStatus)
		}

		var chunkContents []string
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			var err error
			chunkContents, err = db.Select[string](txCtx, `
				SELECT content FROM knowledge_chunks WHERE tenant_id = ? AND item_id = ? ORDER BY chunk_index ASC
			`, fix.tenantID, fix.item.ID)
			return err
		}); err != nil {
			t.Fatalf("query preserved chunks: %v", err)
		}
		if !slices.Equal(chunkContents, []string{"Chunk previo preservado"}) {
			t.Fatalf("expected preserved chunk intact after stale write, got %v", chunkContents)
		}
	})
}

// INT010: Registered queue resolution and processing for IndexKnowledgeItemJob
// using the actual jobs.All registry and offline embeddings.
func TestIndexKnowledgeItemJobQueueResolutionAndRetries(t *testing.T) {
	registered := false
	for _, entry := range jobs.All {
		if reflect.TypeOf(entry) == reflect.TypeFor[jobs.IndexKnowledgeItemJob]() {
			registered = true
			break
		}
	}
	if !registered {
		t.Fatal("IndexKnowledgeItemJob is not registered in jobs.All")
	}

	t.Run("serialized payload resolves via jobs.All, retries failure preserving sanitized error, then succeeds", func(t *testing.T) {
		client, _ := newAIPipelineTestClient(t, nil, laraveltest.Queue("database"))
		t0 := time.Date(2026, 12, 27, 20, 0, 0, 0, time.UTC)
		client.TravelTo(t0)
		ctx := client.Context()

		var attempt atomic.Int32
		srv := installOfflineEmbeddingHTTPServer(t, func(w http.ResponseWriter, r *http.Request) {
			n := attempt.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":"upstream 503 key=sk-or-v1-queue-secret"}`))
				return
			}
			var body struct {
				Model string   `json:"model"`
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			writeOpenAIEmbeddingsSuccess(w, body.Model, body.Input, 29)
		})

		fix := seedKnowledgeIndexingFixture(t, ctx, "queue-retry-ok", srv.URL+"/v1")

		if _, err := queue.Dispatch(ctx, jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: fix.item.ContentHash,
		}); err != nil {
			t.Fatalf("queue.Dispatch IndexKnowledgeItemJob: %v", err)
		}

		rawPayload, err := db.SelectOne[string](ctx, `SELECT payload FROM jobs ORDER BY id DESC LIMIT 1`)
		if err != nil {
			t.Fatalf("read jobs.payload: %v", err)
		}
		var envelope struct {
			Job  string         `json:"job"`
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal([]byte(rawPayload), &envelope); err != nil {
			t.Fatalf("unmarshal jobs.payload: %v", err)
		}
		if !strings.Contains(envelope.Job, "IndexKnowledgeItemJob") {
			t.Fatalf("unexpected jobs.payload job name: %q", envelope.Job)
		}
		if envelope.Data["tenant_id"] != float64(fix.tenantID) ||
			envelope.Data["tenant_uuid"] != fix.tenantUUID ||
			envelope.Data["item_id"] != float64(fix.item.ID) ||
			envelope.Data["item_uuid"] != fix.item.UUID ||
			envelope.Data["expected_content_hash"] != fix.item.ContentHash {
			t.Fatalf("unexpected serialized job payload data: %#v", envelope.Data)
		}

		// Attempt 1 fails retryably, records sanitized last_error, and releases job for retry.
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 1)
		client.AssertDatabaseCount("failed_jobs", 0)

		afterAttempt1 := reloadKnowledgeItemIntegration(t, ctx, fix.tenantID, fix.item.ID)
		if afterAttempt1.IndexStatus != models.KnowledgeItemIndexStatusFailed || afterAttempt1.LastError == nil {
			t.Fatalf("expected failed status and sanitized last_error after attempt 1, got %+v", afterAttempt1)
		}
		if strings.Contains(*afterAttempt1.LastError, "sk-or-v1-queue-secret") {
			t.Fatalf("last_error leaked secret: %q", *afterAttempt1.LastError)
		}

		// Advance past 5s retry backoff and process retry attempt 2 -> succeeds and clears last_error.
		client.TravelTo(t0.Add(6 * time.Second))
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		client.AssertDatabaseCount("jobs", 0)
		client.AssertDatabaseCount("failed_jobs", 0)

		afterAttempt2 := reloadKnowledgeItemIntegration(t, ctx, fix.tenantID, fix.item.ID)
		if afterAttempt2.IndexStatus != models.KnowledgeItemIndexStatusReady || afterAttempt2.LastError != nil {
			t.Fatalf("expected ready item with nil last_error after retry, got status=%q err=%v", afterAttempt2.IndexStatus, afterAttempt2.LastError)
		}
	})

	t.Run("exhausted retries move job to failed_jobs and preserve sanitized failure state", func(t *testing.T) {
		client, _ := newAIPipelineTestClient(t, nil, laraveltest.Queue("database"))
		t0 := time.Date(2026, 12, 27, 20, 10, 0, 0, time.UTC)
		client.TravelTo(t0)
		ctx := client.Context()

		var attempts atomic.Int32
		srv := installOfflineEmbeddingHTTPServer(t, func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"429 secret=sk-or-v1-exhausted-leak"}`))
		})

		fix := seedKnowledgeIndexingFixture(t, ctx, "queue-exhausted", srv.URL+"/v1")

		if _, err := queue.Dispatch(ctx, jobs.IndexKnowledgeItemJob{
			TenantID:            fix.tenantID,
			TenantUUID:          fix.tenantUUID,
			ItemID:              fix.item.ID,
			ItemUUID:            fix.item.UUID,
			ExpectedContentHash: fix.item.ContentHash,
		}); err != nil {
			t.Fatalf("queue.Dispatch: %v", err)
		}

		// Try 1
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		// Try 2 (after 5s backoff)
		client.TravelTo(t0.Add(6 * time.Second))
		client.Command("queue:work --stop-when-empty").AssertSuccessful()
		// Try 3 (after 15s backoff)
		client.TravelTo(t0.Add(22 * time.Second))
		client.Command("queue:work --stop-when-empty").AssertSuccessful()

		if attempts.Load() != 3 {
			t.Fatalf("expected 3 attempts before exhaustion, got %d", attempts.Load())
		}
		client.AssertDatabaseCount("jobs", 0)
		client.AssertDatabaseCount("failed_jobs", 1)

		got := reloadKnowledgeItemIntegration(t, ctx, fix.tenantID, fix.item.ID)
		if got.IndexStatus != models.KnowledgeItemIndexStatusFailed || got.LastError == nil {
			t.Fatalf("expected failed item with sanitized last_error, got %+v", got)
		}
		if strings.Contains(*got.LastError, "sk-or-v1-exhausted-leak") {
			t.Fatalf("last_error leaked secret: %q", *got.LastError)
		}
	})
}

func makeBasisVecForIntegration(index int, value float32) db.Vector {
	vec := make(db.Vector, models.KnowledgeChunkEmbeddingDimensions)
	vec[index] = value
	return vec
}
