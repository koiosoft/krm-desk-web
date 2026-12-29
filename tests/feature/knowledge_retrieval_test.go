package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/llm"
	"app/models"
	"app/services"
)

type retrievalTenantFixture struct {
	tenantID    int64
	providerID  int64
	chatModelID int64
	embedModelA models.AIModel
	embedModelB models.AIModel
	profileID   int64
}

func seedRetrievalTenant(t *testing.T, ctx context.Context, name, slug, baseURL string) retrievalTenantFixture {
	t.Helper()

	if _, err := db.Exec(ctx, "ALTER TABLE tenants NO FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("relax tenants force rls: %v", err)
	}
	tenantID, err := db.SelectOne[int64](ctx, `
		INSERT INTO tenants (uuid, name, slug, brand_primary, brand_accent, is_active, created_at, updated_at)
		VALUES (gen_random_uuid(), ?, ?, '#111111', '#222222', TRUE, NOW(), NOW())
		RETURNING id
	`, name, slug)
	if err != nil {
		t.Fatalf("insert tenant %s: %v", slug, err)
	}
	if _, err := db.Exec(ctx, "ALTER TABLE tenants FORCE ROW LEVEL SECURITY"); err != nil {
		t.Fatalf("restore tenants force rls: %v", err)
	}

	encKey, err := crypt.EncryptString(ctx, "sk-or-v1-retrieval-secret-"+slug)
	if err != nil {
		t.Fatalf("encrypt api key: %v", err)
	}

	fix := retrievalTenantFixture{tenantID: tenantID}
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		prov := models.AIProvider{
			TenantID:        tenantID,
			Name:            "Retrieval Provider " + slug,
			Driver:          models.AIProviderDriverOpenAICompatible,
			BaseURL:         baseURL,
			EncryptedAPIKey: &encKey,
			IsActive:        true,
		}
		if err := model.Create(txCtx, &prov); err != nil {
			return err
		}
		fix.providerID = prov.ID

		chatModel := models.AIModel{
			TenantID:     tenantID,
			AIProviderID: prov.ID,
			Name:         "Chat " + slug,
			ModelSlug:    "openai/gpt-4o-mini",
			ModelKind:    models.AIModelKindChat,
			CreditTier:   models.AIModelCreditTier1x,
			IsActive:     true,
		}
		if err := model.Create(txCtx, &chatModel); err != nil {
			return err
		}
		fix.chatModelID = chatModel.ID

		dims := models.KnowledgeChunkEmbeddingDimensions
		timeoutA := 5000
		embedA := models.AIModel{
			TenantID:            tenantID,
			AIProviderID:        prov.ID,
			Name:                "Embed A " + slug,
			ModelSlug:           "openai/text-embedding-3-small",
			ModelKind:           models.AIModelKindEmbedding,
			EmbeddingDimensions: &dims,
			CreditTier:          models.AIModelCreditTier1x,
			TimeoutMS:           &timeoutA,
			IsActive:            true,
		}
		if err := model.Create(txCtx, &embedA); err != nil {
			return err
		}
		fix.embedModelA = embedA

		timeoutB := 5000
		embedB := models.AIModel{
			TenantID:            tenantID,
			AIProviderID:        prov.ID,
			Name:                "Embed B " + slug,
			ModelSlug:           "vendor/text-embedding-b",
			ModelKind:           models.AIModelKindEmbedding,
			EmbeddingDimensions: &dims,
			CreditTier:          models.AIModelCreditTier1x,
			TimeoutMS:           &timeoutB,
			IsActive:            true,
		}
		if err := model.Create(txCtx, &embedB); err != nil {
			return err
		}
		fix.embedModelB = embedB

		prof := models.AIProfile{
			TenantID:       tenantID,
			Name:           "Profile " + slug,
			PrimaryModelID: chatModel.ID,
			IsActive:       true,
		}
		if err := model.Create(txCtx, &prof); err != nil {
			return err
		}
		fix.profileID = prof.ID
		return nil
	}); err != nil {
		t.Fatalf("seed retrieval tenant %s: %v", slug, err)
	}

	return fix
}

func makeRetrievalUnitVec(axis int) db.Vector {
	vec := make(db.Vector, models.KnowledgeChunkEmbeddingDimensions)
	vec[axis] = 1.0
	return vec
}

func makeRetrievalCosineVec(cosine float64) db.Vector {
	vec := make(db.Vector, models.KnowledgeChunkEmbeddingDimensions)
	vec[0] = float32(cosine)
	vec[1] = float32(math.Sqrt(max(0, 1.0-cosine*cosine)))
	return vec
}

func createCollectionLink(
	t *testing.T,
	ctx context.Context,
	tenantID, profileID int64,
	slug string,
	embedModelID *int64,
	isActive bool,
	linkPriority, maxChunks int,
) models.KnowledgeCollection {
	t.Helper()

	var col models.KnowledgeCollection
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		col = models.KnowledgeCollection{
			TenantID:         tenantID,
			Name:             slug,
			Slug:             slug,
			Kind:             models.KnowledgeCollectionKindBusinessSnippets,
			Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
			EmbeddingModelID: embedModelID,
			IsActive:         isActive,
		}
		if err := model.Create(txCtx, &col); err != nil {
			return err
		}
		if !isActive {
			if err := model.Update(txCtx, &col, db.Values{"is_active": false}); err != nil {
				return err
			}
		}
		link := models.AIProfileKnowledgeCollection{
			TenantID:     tenantID,
			AIProfileID:  profileID,
			CollectionID: col.ID,
			Priority:     linkPriority,
			MaxChunks:    maxChunks,
		}
		return model.Create(txCtx, &link)
	}); err != nil {
		t.Fatalf("create collection %s: %v", slug, err)
	}
	return col
}

func createKnowledgeItemWithChunk(
	t *testing.T,
	ctx context.Context,
	tenantID, collectionID int64,
	slug, title, content, injectionMode, indexStatus string,
	isActive bool,
	priority int,
	vec db.Vector,
	embedModelSlug string,
) (models.KnowledgeItem, models.KnowledgeChunk) {
	t.Helper()

	var item models.KnowledgeItem
	var chunk models.KnowledgeChunk
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		item = models.KnowledgeItem{
			TenantID:      tenantID,
			CollectionID:  collectionID,
			Slug:          slug,
			Title:         title,
			Content:       content,
			InjectionMode: injectionMode,
			Priority:      priority,
			ContentHash:   services.ComputeKnowledgeContentHash(title, content, injectionMode),
			IndexStatus:   indexStatus,
			IsActive:      isActive,
		}
		if err := model.Create(txCtx, &item); err != nil {
			return err
		}
		if !isActive {
			if err := model.Update(txCtx, &item, db.Values{"is_active": false}); err != nil {
				return err
			}
		}
		if vec == nil {
			return nil
		}
		var err error
		chunk, err = models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       tenantID,
			ItemID:         item.ID,
			ChunkIndex:     0,
			Content:        content,
			Embedding:      vec,
			EmbeddingModel: embedModelSlug,
		})
		return err
	}); err != nil {
		t.Fatalf("create knowledge item+chunk %s: %v", slug, err)
	}
	return item, chunk
}

func newOfflineRetrievalServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *llm.Registry) {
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

	return srv, reg
}

func TestKnowledgeRetrievalHybridRRFAndTenantIsolation(t *testing.T) {
	t.Run("KOIOSOFT and DEMO Tenant RRF, proper nouns, 0.25 floor, ties, ready/active filtering, and strict isolation", func(t *testing.T) {
		client, _ := newAIPipelineTestClient(t, nil)
		ctx := client.Context()

		srv, reg := newOfflineRetrievalServer(t, func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Model string   `json:"model"`
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			writeOpenAIEmbeddingsSuccess(w, body.Model, body.Input, 15)
		})

		koiosoft := seedRetrievalTenant(t, ctx, "KOIOSOFT", "koiosoft", srv.URL+"/v1")
		demo := seedRetrievalTenant(t, ctx, "DEMO Tenant", "demo", srv.URL+"/v1")

		kCol := createCollectionLink(t, ctx, koiosoft.tenantID, koiosoft.profileID, "koiosoft-snips", &koiosoft.embedModelA.ID, true, 10, 6)
		kInactiveCol := createCollectionLink(t, ctx, koiosoft.tenantID, koiosoft.profileID, "koiosoft-inactive", &koiosoft.embedModelA.ID, false, 20, 6)
		dCol := createCollectionLink(t, ctx, demo.tenantID, demo.profileID, "demo-snips", &demo.embedModelA.ID, true, 10, 6)

		// KOIOSOFT always_include snippet.
		kAlways, _ := createKnowledgeItemWithChunk(t, ctx, koiosoft.tenantID, kCol.ID,
			"koiosoft-identidad", "Identidad", "KOIOSOFT es liderada por Roger Zavala.",
			models.KnowledgeItemInjectionModeAlwaysInclude, models.KnowledgeItemIndexStatusReady, true, 10, nil, "")

		// 1. Both cosine (0.80) AND Spanish lexical match for Farma24 -> must outrank vector-only (0.99) via RRF!
		kBoth, _ := createKnowledgeItemWithChunk(t, ctx, koiosoft.tenantID, kCol.ID,
			"k-both", "Casos de Éxito Farma24", "Farma24 es una plataforma B2B drogueril construida con Go y PostgreSQL.",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 50,
			makeRetrievalCosineVec(0.80), koiosoft.embedModelA.ModelSlug)

		// 2. Vector-only (0.99) without lexical overlap for Farma24/SoliPlus/arquitectura.
		kVecHigh, _ := createKnowledgeItemWithChunk(t, ctx, koiosoft.tenantID, kCol.ID,
			"k-vec-high", "Horarios", "Atendemos de lunes a viernes por canal digital.",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 10,
			makeRetrievalCosineVec(0.99), koiosoft.embedModelA.ModelSlug)

		// 3. Above 0.25 floor (0.26), vector-only -> included.
		kFloorAbove, _ := createKnowledgeItemWithChunk(t, ctx, koiosoft.tenantID, kCol.ID,
			"k-above-floor", "Soporte", "Mesa de ayuda empresarial disponible.",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 30,
			makeRetrievalCosineVec(0.26), koiosoft.embedModelA.ModelSlug)

		// 4. Below 0.25 floor (0.24), no lexical match -> excluded.
		kFloorBelow, _ := createKnowledgeItemWithChunk(t, ctx, koiosoft.tenantID, kCol.ID,
			"k-below-floor", "Irrelevante", "Contenido fuera de umbral semántico.",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 5,
			makeRetrievalCosineVec(0.24), koiosoft.embedModelA.ModelSlug)

		// 5. Pure lexical proper-noun hit (orthogonal vector cosine=0.0, below 0.25 floor).
		kLexOnly, _ := createKnowledgeItemWithChunk(t, ctx, koiosoft.tenantID, kCol.ID,
			"k-soliplus", "SoliPlus FinTech", "SoliPlus opera cobranza geoespacial móvil para rutas.",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 40,
			makeRetrievalUnitVec(5), koiosoft.embedModelA.ModelSlug)

		// 6. Pending / Failed / Inactive item / Inactive collection -> all excluded!
		_, _ = createKnowledgeItemWithChunk(t, ctx, koiosoft.tenantID, kCol.ID,
			"k-pending", "Pendiente", "Farma24 pendiente de indexación.",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusPending, true, 1,
			makeRetrievalCosineVec(0.99), koiosoft.embedModelA.ModelSlug)
		_, _ = createKnowledgeItemWithChunk(t, ctx, koiosoft.tenantID, kCol.ID,
			"k-failed", "Fallido", "Farma24 fallido.",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusFailed, true, 1,
			makeRetrievalCosineVec(0.99), koiosoft.embedModelA.ModelSlug)
		_, _ = createKnowledgeItemWithChunk(t, ctx, koiosoft.tenantID, kCol.ID,
			"k-inactive-item", "Inactivo", "Farma24 inactivo.",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, false, 1,
			makeRetrievalCosineVec(0.99), koiosoft.embedModelA.ModelSlug)
		_, _ = createKnowledgeItemWithChunk(t, ctx, koiosoft.tenantID, kInactiveCol.ID,
			"k-inactive-col", "Col Inactiva", "Farma24 en colección inactiva.",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 1,
			makeRetrievalCosineVec(0.99), koiosoft.embedModelA.ModelSlug)

		// DEMO Tenant isolated data (must never leak into KOIOSOFT, and vice versa).
		dAlways, _ := createKnowledgeItemWithChunk(t, ctx, demo.tenantID, dCol.ID,
			"demo-identidad", "Demo", "DEMO Tenant vende suministros médicos.",
			models.KnowledgeItemInjectionModeAlwaysInclude, models.KnowledgeItemIndexStatusReady, true, 10, nil, "")
		dItem, _ := createKnowledgeItemWithChunk(t, ctx, demo.tenantID, dCol.ID,
			"demo-farma", "Demo Farma24", "DEMO Tenant también menciona Farma24 y SoliPlus.",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 1,
			makeRetrievalCosineVec(0.99), demo.embedModelA.ModelSlug)

		retriever := services.NewPostgresHybridKnowledgeRetriever(
			services.WithRetrieverEmbedRegistry(reg),
			services.WithRetrieverHTTPClient(srv.Client()),
		)

		res, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
			TenantID:    koiosoft.tenantID,
			AIProfileID: koiosoft.profileID,
			Query:       "Farma24",
		})
		if err != nil {
			t.Fatalf("KOIOSOFT Retrieve error: %v", err)
		}
		if res.RetrievalMode != services.RetrievalModeHybrid {
			t.Fatalf("RetrievalMode = %q, want hybrid", res.RetrievalMode)
		}
		if len(res.AlwaysInclude) != 1 || res.AlwaysInclude[0].ItemUUID != kAlways.UUID {
			t.Fatalf("unexpected KOIOSOFT snippets: %+v", res.AlwaysInclude)
		}

		// Verify ranking: kBoth (hybrid RRF) is #1 ahead of kVecHigh (vector-only 0.99),
		// kFloorAbove (0.26) is present, while kFloorBelow (0.24), pending/failed/inactive, and DEMO rows are ALL absent.
		if len(res.OnDemand) != 3 {
			t.Fatalf("expected 3 KOIOSOFT chunks for Farma24, got %d (%+v)", len(res.OnDemand), res.OnDemand)
		}
		if res.OnDemand[0].ItemUUID != kBoth.UUID || res.OnDemand[0].Source != services.RetrievalSourceHybrid {
			t.Fatalf("expected kBoth first as hybrid, got %+v", res.OnDemand[0])
		}
		seen := make(map[string]services.RetrievedChunk, len(res.OnDemand))
		for _, c := range res.OnDemand {
			seen[c.ItemUUID] = c
		}
		if _, ok := seen[kFloorBelow.UUID]; ok {
			t.Fatalf("chunk below 0.25 cosine floor should have been excluded")
		}
		if _, ok := seen[dItem.UUID]; ok {
			t.Fatalf("DEMO Tenant chunk leaked into KOIOSOFT retrieval")
		}
		if vecHit, ok := seen[kVecHigh.UUID]; !ok || vecHit.Source != services.RetrievalSourceVector {
			t.Fatalf("expected kVecHigh as vector hit, got %+v", seen[kVecHigh.UUID])
		}
		if _, ok := seen[kFloorAbove.UUID]; !ok {
			t.Fatalf("expected chunk above 0.25 floor (0.26) to be included")
		}

		// Query pure lexical proper-noun hit "SoliPlus" (orthogonal vector cosine=0.0 < 0.25 floor).
		soliRes, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
			TenantID:    koiosoft.tenantID,
			AIProfileID: koiosoft.profileID,
			Query:       "SoliPlus",
		})
		if err != nil {
			t.Fatalf("KOIOSOFT SoliPlus Retrieve error: %v", err)
		}
		var foundSoli *services.RetrievedChunk
		for i := range soliRes.OnDemand {
			if soliRes.OnDemand[i].ItemUUID == kLexOnly.UUID {
				foundSoli = &soliRes.OnDemand[i]
				break
			}
		}
		if foundSoli == nil || foundSoli.Source != services.RetrievalSourceLexical {
			t.Fatalf("expected pure lexical SoliPlus hit, got chunks=%+v", soliRes.OnDemand)
		}

		// Query DEMO Tenant -> sees ONLY DEMO snippets/chunks, never KOIOSOFT.
		demoRes, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
			TenantID:    demo.tenantID,
			AIProfileID: demo.profileID,
			Query:       "Farma24 y SoliPlus",
		})
		if err != nil {
			t.Fatalf("DEMO Retrieve error: %v", err)
		}
		if len(demoRes.AlwaysInclude) != 1 || demoRes.AlwaysInclude[0].ItemUUID != dAlways.UUID {
			t.Fatalf("unexpected DEMO snippets: %+v", demoRes.AlwaysInclude)
		}
		if len(demoRes.OnDemand) != 1 || demoRes.OnDemand[0].ItemUUID != dItem.UUID {
			t.Fatalf("unexpected DEMO chunks (must not see KOIOSOFT): %+v", demoRes.OnDemand)
		}
	})

	t.Run("deterministic ties, collection max_chunks, and character budgets", func(t *testing.T) {
		client, _ := newAIPipelineTestClient(t, nil)
		ctx := client.Context()

		srv, reg := newOfflineRetrievalServer(t, func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Model string   `json:"model"`
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			writeOpenAIEmbeddingsSuccess(w, body.Model, body.Input, 10)
		})

		ft := seedRetrievalTenant(t, ctx, "Budget Tie Tenant", "budget-tie", srv.URL+"/v1")
		colCap := createCollectionLink(t, ctx, ft.tenantID, ft.profileID, "col-cap", &ft.embedModelA.ID, true, 10, 2)
		colBudget := createCollectionLink(t, ctx, ft.tenantID, ft.profileID, "col-budget", &ft.embedModelA.ID, true, 20, 5)

		// always_include 2500-rune budget: two 1400-rune snippets -> only priority 10 fits.
		always1, _ := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, colCap.ID,
			"always-1", "A1", strings.Repeat("a", 1400),
			models.KnowledgeItemInjectionModeAlwaysInclude, models.KnowledgeItemIndexStatusReady, true, 10, nil, "")
		_, _ = createKnowledgeItemWithChunk(t, ctx, ft.tenantID, colCap.ID,
			"always-2", "A2", strings.Repeat("b", 1400),
			models.KnowledgeItemInjectionModeAlwaysInclude, models.KnowledgeItemIndexStatusReady, true, 20, nil, "")

		// Ties in colCap (max_chunks=2): identical cosine (1.0) and zero lexical match.
		// Priority order: p=50 (chunkB), p=50 (chunkC, higher chunk_id), p=10 (chunkA) -> chunkA then chunkB selected!
		tieA, cA := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, colCap.ID,
			"tie-a", "Tie A", strings.Repeat("x", 600),
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 50,
			makeRetrievalUnitVec(0), ft.embedModelA.ModelSlug)
		tieB, cB := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, colCap.ID,
			"tie-b", "Tie B", strings.Repeat("y", 600),
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 50,
			makeRetrievalUnitVec(0), ft.embedModelA.ModelSlug)
		tiePrio, _ := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, colCap.ID,
			"tie-prio", "Tie Prio", strings.Repeat("z", 600),
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 10,
			makeRetrievalUnitVec(0), ft.embedModelA.ModelSlug)
		if cA.ID >= cB.ID {
			t.Fatalf("expected cA.ID < cB.ID, got %d vs %d", cA.ID, cB.ID)
		}

		// colBudget: large chunks (1600 runes each) with priority 60 & 70 so 4000-rune budget caps total on-demand chunks.
		// Already used by tiePrio (600) + tieA (600) = 1200 runes. Remaining = 2800 -> fits 1600 (total 2800), stops before second 1600 (4400 > 4000).
		b1, _ := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, colBudget.ID,
			"b-1", "Budget 1", strings.Repeat("m", 1600),
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 60,
			makeRetrievalUnitVec(0), ft.embedModelA.ModelSlug)
		b2, _ := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, colBudget.ID,
			"b-2", "Budget 2", strings.Repeat("n", 1600),
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 70,
			makeRetrievalUnitVec(0), ft.embedModelA.ModelSlug)

		retriever := services.NewPostgresHybridKnowledgeRetriever(
			services.WithRetrieverEmbedRegistry(reg),
			services.WithRetrieverHTTPClient(srv.Client()),
		)
		res, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
			TenantID:    ft.tenantID,
			AIProfileID: ft.profileID,
			Query:       "consulta general",
		})
		if err != nil {
			t.Fatalf("Retrieve error: %v", err)
		}

		if len(res.AlwaysInclude) != 1 || res.AlwaysInclude[0].ItemUUID != always1.UUID {
			t.Fatalf("expected always_include 2500-rune budget to select only always-1, got %+v", res.AlwaysInclude)
		}

		gotUUIDs := make([]string, len(res.OnDemand))
		for i, c := range res.OnDemand {
			gotUUIDs[i] = c.ItemUUID
		}
		// colCap selected tiePrio (prio 10) and tieA (prio 50, lower chunk_id) and dropped tieB (max_chunks=2).
		// colBudget selected b1 (total 2800 runes) and stopped before b2 (would exceed 4000 runes).
		wantUUIDs := []string{tiePrio.UUID, tieA.UUID, b1.UUID}
		if !slices.Equal(gotUUIDs, wantUUIDs) {
			t.Fatalf("selected chunks = %v, want %v (tieB=%s, b2=%s)", gotUUIDs, wantUUIDs, tieB.UUID, b2.UUID)
		}
	})
}

func TestKnowledgeRetrievalModelsTimeoutsAndLexicalFallback(t *testing.T) {
	t.Run("one request per distinct model, shared model batches, no cross-model comparison, and safe NULL model", func(t *testing.T) {
		client, _ := newAIPipelineTestClient(t, nil)
		ctx := client.Context()

		var (
			mu         sync.Mutex
			seenModels []string
		)
		srv, reg := newOfflineRetrievalServer(t, func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Model string   `json:"model"`
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			seenModels = append(seenModels, body.Model)
			mu.Unlock()

			vec := make([]float32, models.KnowledgeChunkEmbeddingDimensions)
			if body.Model == "openai/text-embedding-3-small" {
				vec[0] = 1.0 // axis 0
			} else {
				vec[1] = 1.0 // axis 1
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"object": "list",
				"model":  body.Model,
				"data": []map[string]any{
					{"object": "embedding", "index": 0, "embedding": vec},
				},
				"usage": map[string]any{"prompt_tokens": 11, "total_tokens": 11},
			})
		})

		ft := seedRetrievalTenant(t, ctx, "Multi Model", "multi-model", srv.URL+"/v1")
		colA1 := createCollectionLink(t, ctx, ft.tenantID, ft.profileID, "col-a1", &ft.embedModelA.ID, true, 10, 4)
		colA2 := createCollectionLink(t, ctx, ft.tenantID, ft.profileID, "col-a2", &ft.embedModelA.ID, true, 20, 4)
		colB := createCollectionLink(t, ctx, ft.tenantID, ft.profileID, "col-b", &ft.embedModelB.ID, true, 30, 4)
		colNull := createCollectionLink(t, ctx, ft.tenantID, ft.profileID, "col-null", nil, true, 40, 4)

		itemA1, _ := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, colA1.ID,
			"a1", "A1", "Contenido alpha uno",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 10,
			makeRetrievalUnitVec(0), ft.embedModelA.ModelSlug)
		itemA2, _ := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, colA2.ID,
			"a2", "A2", "Contenido alpha dos",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 20,
			makeRetrievalUnitVec(0), ft.embedModelA.ModelSlug)
		// colB chunk with axis 0 vector must NOT match Model A's query vector (cross-model blocked);
		// colB chunk with axis 1 vector matches Model B's query vector.
		itemBCross, _ := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, colB.ID,
			"b-cross", "B Cross", "Texto irrelevante",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 5,
			makeRetrievalUnitVec(0), ft.embedModelA.ModelSlug)
		itemBMatch, _ := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, colB.ID,
			"b-match", "B Match", "Contenido beta válido",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 30,
			makeRetrievalUnitVec(1), ft.embedModelB.ModelSlug)
		itemNull, _ := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, colNull.ID,
			"null-lex", "Null Lex", "Farma24 en colección sin modelo embedding.",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 40,
			makeRetrievalUnitVec(9), "legacy/model")

		retriever := services.NewPostgresHybridKnowledgeRetriever(
			services.WithRetrieverEmbedRegistry(reg),
			services.WithRetrieverHTTPClient(srv.Client()),
		)
		res, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
			TenantID:    ft.tenantID,
			AIProfileID: ft.profileID,
			Query:       "Farma24",
		})
		if err != nil {
			t.Fatalf("Retrieve error: %v", err)
		}

		// Exactly 2 requests: 1 shared for Model A (colA1+colA2) + 1 for Model B (colB) + 0 for colNull.
		if len(seenModels) != 2 || seenModels[0] != ft.embedModelA.ModelSlug || seenModels[1] != ft.embedModelB.ModelSlug {
			t.Fatalf("expected 2 requests [%s, %s], got %v", ft.embedModelA.ModelSlug, ft.embedModelB.ModelSlug, seenModels)
		}
		if res.EmbeddingPromptTokens != 22 {
			t.Fatalf("EmbeddingPromptTokens = %d, want 22", res.EmbeddingPromptTokens)
		}

		got := make(map[string]bool, len(res.OnDemand))
		for _, c := range res.OnDemand {
			got[c.ItemUUID] = true
		}
		if !got[itemA1.UUID] || !got[itemA2.UUID] || !got[itemBMatch.UUID] || !got[itemNull.UUID] {
			t.Fatalf("missing expected hits across shared/distinct/null collections: %+v", got)
		}
		if got[itemBCross.UUID] {
			t.Fatalf("cross-model vector comparison matched itemBCross unexpectedly")
		}

		// Pure NULL-model profile -> 0 HTTP requests, 0 tokens, lexical_fallback mode.
		var nullOnlyProfile models.AIProfile
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, ft.tenantID, func(txCtx context.Context) error {
			nullOnlyProfile = models.AIProfile{
				TenantID:       ft.tenantID,
				Name:           "Null Only Profile",
				PrimaryModelID: ft.chatModelID,
				IsActive:       true,
			}
			if err := model.Create(txCtx, &nullOnlyProfile); err != nil {
				return err
			}
			return model.Create(txCtx, &models.AIProfileKnowledgeCollection{
				TenantID:     ft.tenantID,
				AIProfileID:  nullOnlyProfile.ID,
				CollectionID: colNull.ID,
				Priority:     10,
				MaxChunks:    4,
			})
		}); err != nil {
			t.Fatalf("create null-only profile: %v", err)
		}

		seenModels = nil
		nullRes, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
			TenantID:    ft.tenantID,
			AIProfileID: nullOnlyProfile.ID,
			Query:       "Farma24",
		})
		if err != nil {
			t.Fatalf("null-only Retrieve error: %v", err)
		}
		if len(seenModels) != 0 || nullRes.EmbeddingPromptTokens != 0 || nullRes.RetrievalMode != services.RetrievalModeLexicalFallback {
			t.Fatalf("unexpected null-only retrieval result: models=%v res=%+v", seenModels, nullRes)
		}
		if len(nullRes.OnDemand) != 1 || nullRes.OnDemand[0].ItemUUID != itemNull.UUID {
			t.Fatalf("expected itemNull lexical hit, got %+v", nullRes.OnDemand)
		}
	})

	t.Run("zero-token none and always_only paths", func(t *testing.T) {
		client, _ := newAIPipelineTestClient(t, nil)
		ctx := client.Context()

		var httpCalls atomic.Int32
		srv, reg := newOfflineRetrievalServer(t, func(w http.ResponseWriter, r *http.Request) {
			httpCalls.Add(1)
			http.Error(w, "unexpected", http.StatusInternalServerError)
		})

		ft := seedRetrievalTenant(t, ctx, "Zero Token", "zero-token", srv.URL+"/v1")
		retriever := services.NewPostgresHybridKnowledgeRetriever(
			services.WithRetrieverEmbedRegistry(reg),
			services.WithRetrieverHTTPClient(srv.Client()),
		)

		// 1. No active linked collections -> RetrievalModeNone, 0 tokens.
		noneRes, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
			TenantID:    ft.tenantID,
			AIProfileID: ft.profileID,
			Query:       "Hola",
		})
		if err != nil {
			t.Fatalf("none Retrieve error: %v", err)
		}
		if noneRes.RetrievalMode != services.RetrievalModeNone || noneRes.EmbeddingPromptTokens != 0 || httpCalls.Load() != 0 {
			t.Fatalf("unexpected none result: %+v calls=%d", noneRes, httpCalls.Load())
		}

		// 2. Always-include + pending on-demand -> RetrievalModeAlwaysOnly, 0 tokens.
		col := createCollectionLink(t, ctx, ft.tenantID, ft.profileID, "always-col", &ft.embedModelA.ID, true, 10, 4)
		alwaysItem, _ := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, col.ID,
			"always-item", "Always", "Horario 9 a 18",
			models.KnowledgeItemInjectionModeAlwaysInclude, models.KnowledgeItemIndexStatusReady, true, 10, nil, "")
		_, _ = createKnowledgeItemWithChunk(t, ctx, ft.tenantID, col.ID,
			"pending-item", "Pending", "No indexado todavía",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusPending, true, 20, nil, "")

		alwaysRes, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
			TenantID:    ft.tenantID,
			AIProfileID: ft.profileID,
			Query:       "horario",
		})
		if err != nil {
			t.Fatalf("always_only Retrieve error: %v", err)
		}
		if alwaysRes.RetrievalMode != services.RetrievalModeAlwaysOnly || alwaysRes.EmbeddingPromptTokens != 0 || httpCalls.Load() != 0 {
			t.Fatalf("unexpected always_only result: %+v calls=%d", alwaysRes, httpCalls.Load())
		}
		if len(alwaysRes.AlwaysInclude) != 1 || alwaysRes.AlwaysInclude[0].ItemUUID != alwaysItem.UUID {
			t.Fatalf("unexpected always_only snippets: %+v", alwaysRes.AlwaysInclude)
		}
	})

	t.Run("8000 ms timeout ceiling enforced even when model timeout_ms is larger", func(t *testing.T) {
		client, _ := newAIPipelineTestClient(t, nil)
		ctx := client.Context()

		ft := seedRetrievalTenant(t, ctx, "Timeout Ceiling", "timeout-ceiling", "https://ceiling.example.test/v1")
		largeTimeout := 25000
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, ft.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &ft.embedModelA, db.Values{"timeout_ms": largeTimeout})
		}); err != nil {
			t.Fatalf("update timeout_ms: %v", err)
		}

		col := createCollectionLink(t, ctx, ft.tenantID, ft.profileID, "ceil-col", &ft.embedModelA.ID, true, 10, 4)
		_, _ = createKnowledgeItemWithChunk(t, ctx, ft.tenantID, col.ID,
			"ceil-item", "Ceil", "Soporte técnico avanzado",
			models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 10,
			makeRetrievalUnitVec(0), ft.embedModelA.ModelSlug)

		var (
			capturedTimeoutMS *int
			deadlineRemaining time.Duration
		)
		reg := llm.NewRegistry()
		if err := reg.Register(&ceilingSpyEmbedDriver{
			fn: func(callCtx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) {
				capturedTimeoutMS = req.TimeoutMS
				if dl, ok := callCtx.Deadline(); ok {
					deadlineRemaining = time.Until(dl)
				}
				return llm.EmbedResponse{
					Vectors: [][]float32{makeRetrievalUnitVec(0)},
					Usage:   llm.TokenUsage{PromptTokens: 7},
				}, nil
			},
		}); err != nil {
			t.Fatalf("register spy driver: %v", err)
		}

		retriever := services.NewPostgresHybridKnowledgeRetriever(services.WithRetrieverEmbedRegistry(reg))
		res, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
			TenantID:    ft.tenantID,
			AIProfileID: ft.profileID,
			Query:       "soporte",
		})
		if err != nil {
			t.Fatalf("Retrieve error: %v", err)
		}
		if res.RetrievalMode != services.RetrievalModeHybrid {
			t.Fatalf("RetrievalMode = %q, want hybrid", res.RetrievalMode)
		}
		if capturedTimeoutMS == nil || *capturedTimeoutMS != 8000 {
			t.Fatalf("expected effective timeout capped at 8000 ms, got %v", capturedTimeoutMS)
		}
		if deadlineRemaining <= 0 || deadlineRemaining > 8100*time.Millisecond {
			t.Fatalf("expected context deadline <= 8000ms, got %v", deadlineRemaining)
		}
	})

	t.Run("lexical fallback on HTTP failure, timeout, and invalid vectors without tx during HTTP", func(t *testing.T) {
		cases := []struct {
			name      string
			timeoutMS int
			handler   func(w http.ResponseWriter, r *http.Request)
		}{
			{
				name:      "HTTP 500 failure",
				timeoutMS: 5000,
				handler: func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"error":"upstream 500 sk-or-v1-fallback-leak"}`))
				},
			},
			{
				name:      "HTTP timeout",
				timeoutMS: 80,
				handler: func(w http.ResponseWriter, r *http.Request) {
					time.Sleep(250 * time.Millisecond)
					writeOpenAIEmbeddingsSuccess(w, "openai/text-embedding-3-small", []string{"q"}, 5)
				},
			},
			{
				name:      "invalid vector dimensions",
				timeoutMS: 5000,
				handler: func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"object":"list","model":"openai/text-embedding-3-small","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}]}`))
				},
			},
		}

		for idx, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				client, dbURL := newAIPipelineTestClient(t, nil)
				ctx := client.Context()
				observerDB := openAIPipelineObserverDB(t, dbURL)

				var openTxAtHTTP, locksAtHTTP int
				var obsErr error
				srv, reg := newOfflineRetrievalServer(t, func(w http.ResponseWriter, r *http.Request) {
					openTxAtHTTP, locksAtHTTP, obsErr = queryObserverKnowledgeTxAndLocks(context.Background(), observerDB)
					tc.handler(w, r)
				})

				ft := seedRetrievalTenant(t, ctx, fmt.Sprintf("Fallback %d", idx), fmt.Sprintf("fallback-%d", idx), srv.URL+"/v1")
				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, ft.tenantID, func(txCtx context.Context) error {
					return model.Update(txCtx, &ft.embedModelA, db.Values{"timeout_ms": tc.timeoutMS})
				}); err != nil {
					t.Fatalf("update timeout_ms: %v", err)
				}

				col := createCollectionLink(t, ctx, ft.tenantID, ft.profileID, "fb-col", &ft.embedModelA.ID, true, 10, 4)
				alwaysItem, _ := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, col.ID,
					"fb-always", "Identidad", "KOIOSOFT siempre disponible.",
					models.KnowledgeItemInjectionModeAlwaysInclude, models.KnowledgeItemIndexStatusReady, true, 10, nil, "")
				lexItem, _ := createKnowledgeItemWithChunk(t, ctx, ft.tenantID, col.ID,
					"fb-lex", "Farma24", "Farma24 es una plataforma B2B desarrollada por KOIOSOFT.",
					models.KnowledgeItemInjectionModeOnDemand, models.KnowledgeItemIndexStatusReady, true, 20,
					makeRetrievalUnitVec(0), ft.embedModelA.ModelSlug)

				retriever := services.NewPostgresHybridKnowledgeRetriever(
					services.WithRetrieverEmbedRegistry(reg),
					services.WithRetrieverHTTPClient(srv.Client()),
				)
				res, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
					TenantID:    ft.tenantID,
					AIProfileID: ft.profileID,
					Query:       "Farma24",
				})
				if err != nil {
					t.Fatalf("expected graceful fallback without error, got: %v", err)
				}
				if obsErr != nil {
					t.Fatalf("observer DB error: %v", obsErr)
				}
				if openTxAtHTTP != 0 || locksAtHTTP != 0 {
					t.Fatalf("held DB tx/locks during embedding HTTP: openTx=%d locks=%d", openTxAtHTTP, locksAtHTTP)
				}
				if res.RetrievalMode != services.RetrievalModeLexicalFallback {
					t.Fatalf("RetrievalMode = %q, want lexical_fallback", res.RetrievalMode)
				}
				if res.SanitizedError == nil || strings.TrimSpace(*res.SanitizedError) == "" {
					t.Fatal("expected SanitizedError to be populated")
				}
				if strings.Contains(*res.SanitizedError, "sk-or-v1-fallback-leak") {
					t.Fatalf("SanitizedError leaked secret: %q", *res.SanitizedError)
				}
				if len(res.AlwaysInclude) != 1 || res.AlwaysInclude[0].ItemUUID != alwaysItem.UUID {
					t.Fatalf("expected always_include snippet preserved on fallback, got %+v", res.AlwaysInclude)
				}
				if len(res.OnDemand) != 1 || res.OnDemand[0].ItemUUID != lexItem.UUID || res.OnDemand[0].Source != services.RetrievalSourceLexical {
					t.Fatalf("expected lexical hit preserved on fallback, got %+v", res.OnDemand)
				}
			})
		}
	})
}

type ceilingSpyEmbedDriver struct {
	fn func(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error)
}

func (d *ceilingSpyEmbedDriver) Driver() string {
	return models.AIProviderDriverOpenAICompatible
}

func (d *ceilingSpyEmbedDriver) ChatCompletion(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
	return llm.ChatResponse{}, fmt.Errorf("not implemented")
}

func (d *ceilingSpyEmbedDriver) Embed(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) {
	return d.fn(ctx, req)
}
