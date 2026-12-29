package services_test

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/bootstrap"
	"app/llm"
	"app/models"
	"app/services"
)

var _ services.KnowledgeRetriever = services.NewPostgresHybridKnowledgeRetriever()

func TestKnowledgeRetrievalContractsAndModes(t *testing.T) {
	validModes := []string{
		services.RetrievalModeNone,
		services.RetrievalModeAlwaysOnly,
		services.RetrievalModeHybrid,
		services.RetrievalModeLexicalFallback,
	}
	for _, mode := range validModes {
		if !services.IsValidRetrievalMode(mode) {
			t.Fatalf("expected IsValidRetrievalMode(%q) = true", mode)
		}
	}
	for _, invalid := range []string{"", "vector_only", "all", "semantic", "HYBRID"} {
		if services.IsValidRetrievalMode(invalid) {
			t.Fatalf("expected IsValidRetrievalMode(%q) = false", invalid)
		}
	}

	// Verify exact JSON keys of TurnLogRetrievedChunk.
	tlChunk := services.TurnLogRetrievedChunk{
		ItemUUID:       "019442a0-7f5b-7c10-9a2e-000000000601",
		CollectionUUID: "019442a0-7f5b-7c10-9a2e-000000000401",
		ChunkIndex:     2,
		Source:         services.RetrievalSourceHybrid,
		Score:          0.875,
	}

	rawV1, err := json.Marshal(tlChunk)
	if err != nil {
		t.Fatalf("json.Marshal(TurnLogRetrievedChunk) error = %v", err)
	}
	rawV2, err := jsonv2.Marshal(tlChunk)
	if err != nil {
		t.Fatalf("jsonv2.Marshal(TurnLogRetrievedChunk) error = %v", err)
	}

	wantKeys := map[string]bool{
		"item_uuid":       true,
		"collection_uuid": true,
		"chunk_index":     true,
		"source":          true,
		"score":           true,
	}
	for name, raw := range map[string][]byte{"json": rawV1, "jsonv2": rawV2} {
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("%s unmarshal error = %v", name, err)
		}
		if len(decoded) != len(wantKeys) {
			t.Fatalf("%s key count = %d, want %d (%v)", name, len(decoded), len(wantKeys), decoded)
		}
		for k := range wantKeys {
			if _, ok := decoded[k]; !ok {
				t.Fatalf("%s missing key %q in %v", name, k, decoded)
			}
		}
	}

	// Verify PostgresHybridKnowledgeRetriever.Retrieve input guards.
	reg := llm.NewRegistry()
	httpClient := &http.Client{Timeout: 5 * time.Second}
	retriever := services.NewPostgresHybridKnowledgeRetriever(
		services.WithRetrieverEmbedRegistry(reg),
		services.WithRetrieverHTTPClient(httpClient),
	)

	if _, err := retriever.Retrieve(nil, services.KnowledgeRetrievalInput{
		TenantID:    1,
		AIProfileID: 1,
	}); err == nil {
		t.Fatal("expected error for nil context")
	}

	ctx := context.Background()
	if _, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
		TenantID:      0,
		AIProfileID:   1,
		Query:         "hello",
		EmbedRegistry: reg,
		HTTPClient:    httpClient,
	}); !errors.Is(err, services.ErrInvalidKnowledgeRetrievalInput) {
		t.Fatalf("expected ErrInvalidKnowledgeRetrievalInput for TenantID=0, got %v", err)
	}

	if _, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
		TenantID:    1,
		AIProfileID: 0,
		Query:       "hello",
	}); !errors.Is(err, services.ErrInvalidKnowledgeRetrievalInput) {
		t.Fatalf("expected ErrInvalidKnowledgeRetrievalInput for AIProfileID=0, got %v", err)
	}

	// Verify ApplyToTurnLog populates telemetry, mode, chunks, and sanitized error.
	rawErr := "embed 401 Authorization: Bearer sk-or-v1-secret123456 tenant_id=99"
	sanitized := services.SanitizeKnowledgeRetrievalError(errors.New(rawErr))
	chunk := services.RetrievedChunk{
		ChunkUUID:      "019442a0-7f5b-7c10-9a2e-000000000801",
		ItemUUID:       "019442a0-7f5b-7c10-9a2e-000000000601",
		CollectionUUID: "019442a0-7f5b-7c10-9a2e-000000000401",
		ChunkIndex:     1,
		Title:          "Shipping",
		Content:        "Ships in 2 business days.",
		Priority:       10,
		Score:          0.9125,
		Source:         services.RetrievalSourceHybrid,
	}
	fullRes := services.KnowledgeRetrievalResult{
		RetrievalMode:         services.RetrievalModeHybrid,
		AlwaysInclude:         []services.RetrievedSnippet{{ItemUUID: "item-1", CollectionUUID: "col-1", Title: "Hours", Content: "9-5", Priority: 1, Source: services.RetrievalSourceAlwaysInclude}},
		OnDemand:              []services.RetrievedChunk{chunk},
		TurnLogChunks:         services.BuildTurnLogChunks([]services.RetrievedChunk{chunk}),
		EmbeddingPromptTokens: 24,
		EmbeddingLatencyMS:    42,
		RetrievalLatencyMS:    67,
		SanitizedError:        sanitized,
	}

	var entry models.AITurnLog
	fullRes.ApplyToTurnLog(&entry)
	if entry.RetrievalMode == nil || *entry.RetrievalMode != services.RetrievalModeHybrid {
		t.Fatalf("entry.RetrievalMode = %v, want %q", entry.RetrievalMode, services.RetrievalModeHybrid)
	}
	if entry.EmbeddingPromptTokens != 24 || entry.EmbeddingLatencyMS != 42 || entry.RetrievalLatencyMS != 67 {
		t.Fatalf("unexpected telemetry on AITurnLog: %+v", entry)
	}
	if len(entry.RetrievedChunks.V) != 1 || entry.RetrievedChunks.V[0] != tlChunkFromRetrieved(chunk) {
		t.Fatalf("unexpected entry.RetrievedChunks: %+v", entry.RetrievedChunks.V)
	}
	if entry.LastError == nil || strings.Contains(*entry.LastError, "sk-or-v1-secret123456") || strings.Contains(*entry.LastError, "99") {
		t.Fatalf("expected sanitized entry.LastError, got %v", entry.LastError)
	}
}

func tlChunkFromRetrieved(c services.RetrievedChunk) models.AITurnLogRetrievedChunk {
	return models.AITurnLogRetrievedChunk{
		ItemUUID:       c.ItemUUID,
		CollectionUUID: c.CollectionUUID,
		ChunkIndex:     c.ChunkIndex,
		Source:         c.Source,
		Score:          c.Score,
	}
}

func TestCoalescedRetrievalQueryBounding(t *testing.T) {
	got := services.ConcatCoalescedRetrievalQuery([]string{
		"  Hola \x00 ",
		"",
		"   \t\n ",
		"Necesito ayuda con mi envío\r\npor favor",
	}, 0)
	want := "Hola\nNecesito ayuda con mi envío\npor favor"
	if got != want {
		t.Fatalf("ConcatCoalescedRetrievalQuery = %q, want %q", got, want)
	}

	// Verify UTF-8 safe truncation at rune limit.
	long := strings.Repeat("áéíóú", 50)
	bounded := services.ConcatCoalescedRetrievalQuery([]string{long}, 12)
	if len([]rune(bounded)) != 12 {
		t.Fatalf("bounded rune count = %d, want 12 (%q)", len([]rune(bounded)), bounded)
	}
	if bounded != "áéíóúáéíóúáé" {
		t.Fatalf("unexpected bounded query: %q", bounded)
	}
}

func TestKnowledgeRetrievalRedactionLogValueAndFormat(t *testing.T) {
	secretAPIKey := "enc-super-secret-api-key-value"
	secretHeaderVal := "Bearer secret-header-token-value"
	secretHeaderKey := "X-Custom-Secret-Auth"
	rawInboundQuery := "Mi correo es cliente@ejemplo.com y mi tarjeta 4111-secret"
	snippetTitle := "Secret Internal Playbook Title"
	snippetContent := "CONFIDENTIAL_SNIPPET_BODY_DO_NOT_LOG"
	chunkTitle := "Secret Chunk Item Title"
	chunkContent := "CONFIDENTIAL_CHUNK_BODY_DO_NOT_LOG"
	rawErrText := "upstream 401 Authorization: Bearer sk-or-v1-leakedtoken123456 tenant_id=77"

	embedCfg := services.ResolvedEmbeddingConfig{
		ModelID:             9001,
		ModelUUID:           "019442a0-7f5b-7c10-9a2e-000000000501",
		ModelName:           "text-embedding-3-small",
		ModelSlug:           "openai/text-embedding-3-small",
		EmbeddingDimensions: models.KnowledgeChunkEmbeddingDimensions,
		ProviderID:          8001,
		ProviderUUID:        "019442a0-7f5b-7c10-9a2e-000000000030",
		ProviderName:        "OpenRouter",
		Driver:              models.AIProviderDriverOpenAICompatible,
		BaseURL:             "https://openrouter.ai/api/v1",
		EncryptedAPIKey:     &secretAPIKey,
		ExtraHeaders: map[string]string{
			secretHeaderKey: secretHeaderVal,
		},
	}

	input := services.KnowledgeRetrievalInput{
		TenantID:    42,
		AIProfileID: 84,
		Query:       rawInboundQuery,
	}

	snippet := services.RetrievedSnippet{
		ItemUUID:       "019442a0-7f5b-7c10-9a2e-000000000601",
		CollectionUUID: "019442a0-7f5b-7c10-9a2e-000000000401",
		Title:          snippetTitle,
		Content:        snippetContent,
		Priority:       10,
		Source:         services.RetrievalSourceAlwaysInclude,
	}

	chunk := services.RetrievedChunk{
		ChunkUUID:      "019442a0-7f5b-7c10-9a2e-000000000801",
		ItemUUID:       "019442a0-7f5b-7c10-9a2e-000000000602",
		CollectionUUID: "019442a0-7f5b-7c10-9a2e-000000000401",
		ChunkIndex:     3,
		Title:          chunkTitle,
		Content:        chunkContent,
		Priority:       20,
		Score:          0.9512,
		Source:         services.RetrievalSourceHybrid,
	}

	tlChunk := chunk.ToTurnLogChunk()
	sanitizedErr := services.SanitizeKnowledgeRetrievalError(errors.New(rawErrText))

	result := services.KnowledgeRetrievalResult{
		RetrievalMode:         services.RetrievalModeHybrid,
		AlwaysInclude:         []services.RetrievedSnippet{snippet},
		OnDemand:              []services.RetrievedChunk{chunk},
		TurnLogChunks:         []services.TurnLogRetrievedChunk{tlChunk},
		EmbeddingPromptTokens: 17,
		EmbeddingLatencyMS:    35,
		RetrievalLatencyMS:    55,
		SanitizedError:        sanitizedErr,
	}

	var textBuf, jsonBuf bytes.Buffer
	slog.New(slog.NewTextHandler(&textBuf, nil)).Info(
		"retrieval",
		"input", input,
		"embed_cfg", embedCfg,
		"embed_cfg_ptr", &embedCfg,
		"snippet", snippet,
		"chunk", chunk,
		"tl_chunk", tlChunk,
		"result", result,
		"result_ptr", &result,
	)
	slog.New(slog.NewJSONHandler(&jsonBuf, nil)).Info(
		"retrieval",
		"input", input,
		"embed_cfg", embedCfg,
		"embed_cfg_ptr", &embedCfg,
		"snippet", snippet,
		"chunk", chunk,
		"tl_chunk", tlChunk,
		"result", result,
		"result_ptr", &result,
	)

	formatted := fmt.Sprintf(
		"%v | %+v | %#v | %v | %+v | %v | %v | %v | %v | %v",
		input,
		embedCfg,
		&embedCfg,
		snippet,
		chunk,
		tlChunk,
		result,
		&result,
		(*services.ResolvedEmbeddingConfig)(nil),
		(*services.KnowledgeRetrievalResult)(nil),
	)

	for name, output := range map[string]string{
		"slog text": textBuf.String(),
		"slog json": jsonBuf.String(),
		"fmt":       formatted,
	} {
		for _, forbidden := range []string{
			secretAPIKey,
			secretHeaderVal,
			secretHeaderKey,
			rawInboundQuery,
			snippetTitle,
			snippetContent,
			chunkTitle,
			chunkContent,
			"sk-or-v1-leakedtoken123456",
			"9001",
			"8001",
		} {
			if strings.Contains(output, forbidden) {
				t.Fatalf("%s leaked %q: %s", name, forbidden, output)
			}
		}
	}

	// Verify no vector-like float slices exist on KnowledgeRetrievalResult or its subtypes.
	for _, typ := range []reflect.Type{
		reflect.TypeFor[services.KnowledgeRetrievalResult](),
		reflect.TypeFor[services.RetrievedSnippet](),
		reflect.TypeFor[services.RetrievedChunk](),
		reflect.TypeFor[services.TurnLogRetrievedChunk](),
	} {
		for i := range typ.NumField() {
			field := typ.Field(i)
			if field.Type.Kind() == reflect.Slice && field.Type.Elem().Kind() == reflect.Float32 {
				t.Fatalf("%s unexpectedly carries raw float32 vector field %s", typ.Name(), field.Name)
			}
		}
	}
}

func TestFormatPgVectorLiteralValidation(t *testing.T) {
	t.Run("rejects invalid expected dimensions and mismatched vector lengths", func(t *testing.T) {
		if _, err := services.FormatPgVectorLiteral([]float32{1}, 0); !errors.Is(err, services.ErrInvalidEmbeddingDimensions) {
			t.Fatalf("expected ErrInvalidEmbeddingDimensions for expected=0, got %v", err)
		}
		if _, err := services.FormatPgVectorLiteral([]float32{1}, models.AIModelMaxEmbeddingDimensions+1); !errors.Is(err, services.ErrInvalidEmbeddingDimensions) {
			t.Fatalf("expected ErrInvalidEmbeddingDimensions for expected>max, got %v", err)
		}
		if _, err := services.FormatPgVectorLiteral(nil, 3); !errors.Is(err, services.ErrInvalidEmbeddingDimensions) {
			t.Fatalf("expected ErrInvalidEmbeddingDimensions for nil vector, got %v", err)
		}
		if _, err := services.FormatPgVectorLiteral([]float32{0.1, 0.2}, 3); !errors.Is(err, services.ErrInvalidEmbeddingDimensions) {
			t.Fatalf("expected ErrInvalidEmbeddingDimensions for short vector, got %v", err)
		}
	})

	t.Run("rejects NaN and Inf components", func(t *testing.T) {
		for name, vec := range map[string][]float32{
			"NaN":  {0.1, float32(math.NaN()), 0.3},
			"+Inf": {0.1, float32(math.Inf(1)), 0.3},
			"-Inf": {0.1, float32(math.Inf(-1)), 0.3},
		} {
			if _, err := services.FormatPgVectorLiteral(vec, 3); !errors.Is(err, services.ErrNonFiniteEmbeddingVector) {
				t.Fatalf("%s: expected ErrNonFiniteEmbeddingVector, got %v", name, err)
			}
		}
	})

	t.Run("rejects zero-norm vectors", func(t *testing.T) {
		zeroVec := make([]float32, models.KnowledgeChunkEmbeddingDimensions)
		if _, err := services.FormatPgVectorLiteral(zeroVec, models.KnowledgeChunkEmbeddingDimensions); !errors.Is(err, services.ErrZeroNormEmbeddingVector) {
			t.Fatalf("expected ErrZeroNormEmbeddingVector, got %v", err)
		}

		negZeroVec := []float32{float32(math.Copysign(0, -1)), 0, 0}
		if _, err := services.FormatPgVectorLiteral(negZeroVec, 3); !errors.Is(err, services.ErrZeroNormEmbeddingVector) {
			t.Fatalf("expected ErrZeroNormEmbeddingVector for -0.0 vector, got %v", err)
		}
	})

	t.Run("accepts finite nonzero vectors including tiny norms and normalizes -0.0", func(t *testing.T) {
		negZero := float32(math.Copysign(0, -1))
		lit, err := services.FormatPgVectorLiteral([]float32{negZero, 0.25, -0.5}, 3)
		if err != nil {
			t.Fatalf("FormatPgVectorLiteral unexpected error = %v", err)
		}
		if lit != "[0,0.25,-0.5]" {
			t.Fatalf("FormatPgVectorLiteral = %q, want %q", lit, "[0,0.25,-0.5]")
		}

		tiny := make([]float32, models.KnowledgeChunkEmbeddingDimensions)
		tiny[0] = 1e-25
		lit1536, err := services.FormatPgVectorLiteral(tiny, models.KnowledgeChunkEmbeddingDimensions)
		if err != nil {
			t.Fatalf("FormatPgVectorLiteral(tiny 1536) error = %v", err)
		}
		if !strings.HasPrefix(lit1536, "[1e-25,0,") || !strings.HasSuffix(lit1536, ",0]") {
			t.Fatalf("unexpected 1536-dim literal: %.64s...", lit1536)
		}
	})
}

func TestKnowledgeRetrieverTransactionGuardAndBoundPgVectorSQL(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_KEY":              appKey,
		"APP_CIPHER":           "AES-256-CBC",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SEARCH_ENGINE":        "database",
		"SESSION_DRIVER":       "memory",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}), laraveltest.RefreshDatabase)
	ctx := client.Context()

	// Retrieve must reject execution inside an open database transaction.
	err := db.Transaction(ctx, func(txCtx context.Context) error {
		_, retrieveErr := (services.PostgresHybridKnowledgeRetriever{}).Retrieve(txCtx, services.KnowledgeRetrievalInput{
			TenantID:    1,
			AIProfileID: 1,
			Query:       "test query",
		})
		return retrieveErr
	})
	if !errors.Is(err, services.ErrRetrievalInsideTransaction) {
		t.Fatalf("expected ErrRetrievalInsideTransaction, got %v", err)
	}

	// Verify bound ?::vector SQL parameter casting works directly against PostgreSQL pgvector.
	vec := make([]float32, models.KnowledgeChunkEmbeddingDimensions)
	vec[0] = 0.5
	vec[1] = 0.5
	vec[2] = -0.25

	boundLiteral, err := services.FormatPgVectorLiteral(vec, models.KnowledgeChunkEmbeddingDimensions)
	if err != nil {
		t.Fatalf("FormatPgVectorLiteral error = %v", err)
	}

	dims, err := db.SelectOne[int](ctx, "SELECT vector_dims(?::vector)", boundLiteral)
	if err != nil {
		t.Fatalf("SELECT vector_dims(?::vector) error = %v", err)
	}
	if dims != models.KnowledgeChunkEmbeddingDimensions {
		t.Fatalf("vector_dims(?::vector) = %d, want %d", dims, models.KnowledgeChunkEmbeddingDimensions)
	}
}

type stubEmbedDriver struct {
	fn func(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error)
}

func (s *stubEmbedDriver) Driver() string {
	return models.AIProviderDriverOpenAICompatible
}

func (s *stubEmbedDriver) ChatCompletion(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
	return llm.ChatResponse{}, errors.New("unexpected ChatCompletion call")
}

func (s *stubEmbedDriver) Embed(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) {
	return s.fn(ctx, req)
}

type retrieverSeed struct {
	tenantID  int64
	profileID int64
	model1ID  int64
	model2ID  int64
}

func newRetrieverTestClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	appKey := crypt.GenerateKey(crypt.AES256CBC)
	return laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_KEY":              appKey,
		"APP_CIPHER":           "AES-256-CBC",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SEARCH_ENGINE":        "database",
		"SESSION_DRIVER":       "memory",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}), laraveltest.RefreshDatabase)
}

func unitBasisVector(idx int, val float32) []float32 {
	vec := make([]float32, models.KnowledgeChunkEmbeddingDimensions)
	vec[idx] = val
	return vec
}

func seedRetrieverTenantFixture(t *testing.T, ctx context.Context, suffix string) retrieverSeed {
	t.Helper()

	tenant := models.Tenant{
		UUID:     str.UUID7(),
		Name:     "Tenant " + suffix,
		Slug:     "tenant-" + suffix,
		IsActive: true,
	}
	if err := model.Create(ctx, &tenant); err != nil {
		t.Fatalf("create tenant: %v", err)
	}

	var out retrieverSeed
	out.tenantID = tenant.ID

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenant.ID, func(txCtx context.Context) error {
		encKey, err := crypt.EncryptString(txCtx, "sk-embed-secret-"+suffix)
		if err != nil {
			return err
		}

		provider := models.AIProvider{
			TenantID:        tenant.ID,
			Name:            "OpenRouter " + suffix,
			Driver:          models.AIProviderDriverOpenAICompatible,
			BaseURL:         "https://openrouter.ai/api/v1",
			EncryptedAPIKey: &encKey,
			ExtraHeaders:    db.NewJSON(map[string]string{"X-Title": "KRM"}),
			IsActive:        true,
		}
		if err := model.Create(txCtx, &provider); err != nil {
			return err
		}

		dims := models.KnowledgeChunkEmbeddingDimensions
		chatModel := models.AIModel{
			TenantID:     tenant.ID,
			AIProviderID: provider.ID,
			Name:         "Primary Chat",
			ModelSlug:    "openai/gpt-4o-mini",
			ModelKind:    models.AIModelKindChat,
			CreditTier:   models.AIModelCreditTier1x,
			IsActive:     true,
		}
		if err := model.Create(txCtx, &chatModel); err != nil {
			return err
		}

		timeoutHigh := 15000
		embed1 := models.AIModel{
			TenantID:            tenant.ID,
			AIProviderID:        provider.ID,
			Name:                "Embed Small",
			ModelSlug:           "openai/text-embedding-3-small",
			ModelKind:           models.AIModelKindEmbedding,
			EmbeddingDimensions: &dims,
			TimeoutMS:           &timeoutHigh,
			CreditTier:          models.AIModelCreditTier1x,
			IsActive:            true,
		}
		if err := model.Create(txCtx, &embed1); err != nil {
			return err
		}

		timeoutLow := 1200
		embed2 := models.AIModel{
			TenantID:            tenant.ID,
			AIProviderID:        provider.ID,
			Name:                "Embed Large",
			ModelSlug:           "openai/text-embedding-3-large",
			ModelKind:           models.AIModelKindEmbedding,
			EmbeddingDimensions: &dims,
			TimeoutMS:           &timeoutLow,
			CreditTier:          models.AIModelCreditTier1x,
			IsActive:            true,
		}
		if err := model.Create(txCtx, &embed2); err != nil {
			return err
		}

		profile := models.AIProfile{
			TenantID:       tenant.ID,
			Name:           "Support Profile " + suffix,
			SystemPrompt:   "Help customers.",
			PrimaryModelID: chatModel.ID,
			IsActive:       true,
		}
		if err := model.Create(txCtx, &profile); err != nil {
			return err
		}

		out.profileID = profile.ID
		out.model1ID = embed1.ID
		out.model2ID = embed2.ID
		return nil
	}); err != nil {
		t.Fatalf("seedRetrieverTenantFixture(%s): %v", suffix, err)
	}

	return out
}

func TestPostgresHybridKnowledgeRetrieverGuardsAndModes(t *testing.T) {
	client := newRetrieverTestClient(t)
	ctx := client.Context()

	embedCalls := 0
	reg := llm.NewRegistry()
	if err := reg.Register(&stubEmbedDriver{
		fn: func(context.Context, llm.EmbedRequest) (llm.EmbedResponse, error) {
			embedCalls++
			return llm.EmbedResponse{}, errors.New("should not call Embed")
		},
	}); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}

	retriever := services.NewPostgresHybridKnowledgeRetriever(services.WithRetrieverEmbedRegistry(reg))

	if _, err := retriever.Retrieve(nil, services.KnowledgeRetrievalInput{TenantID: 1, AIProfileID: 1}); err == nil {
		t.Fatal("expected error for nil context")
	}
	if _, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{TenantID: 0, AIProfileID: 1}); !errors.Is(err, services.ErrInvalidKnowledgeRetrievalInput) {
		t.Fatalf("expected ErrInvalidKnowledgeRetrievalInput for TenantID=0, got %v", err)
	}
	if _, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{TenantID: 1, AIProfileID: 0}); !errors.Is(err, services.ErrInvalidKnowledgeRetrievalInput) {
		t.Fatalf("expected ErrInvalidKnowledgeRetrievalInput for AIProfileID=0, got %v", err)
	}
	txErr := db.Transaction(ctx, func(txCtx context.Context) error {
		_, err := retriever.Retrieve(txCtx, services.KnowledgeRetrievalInput{TenantID: 1, AIProfileID: 1, Query: "hola"})
		return err
	})
	if !errors.Is(txErr, services.ErrRetrievalInsideTransaction) {
		t.Fatalf("expected ErrRetrievalInsideTransaction, got %v", txErr)
	}

	fix := seedRetrieverTenantFixture(t, ctx, "modes")

	// 1. No active linked collections -> none, 0 tokens, 0 Embed calls.
	noneRes, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
		TenantID:    fix.tenantID,
		AIProfileID: fix.profileID,
		Query:       "envios gratis",
	})
	if err != nil {
		t.Fatalf("Retrieve(none): %v", err)
	}
	if noneRes.RetrievalMode != services.RetrievalModeNone || noneRes.EmbeddingPromptTokens != 0 || len(noneRes.AlwaysInclude) != 0 || len(noneRes.OnDemand) != 0 {
		t.Fatalf("unexpected none result: %+v", noneRes)
	}

	// Seed an active linked collection with always_include items (exceeding ~2500 budget)
	// and only pending/inactive on_demand items -> always_only.
	var colID int64
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		col := models.KnowledgeCollection{
			TenantID:         fix.tenantID,
			Name:             "Business Snippets",
			Slug:             "business-snippets",
			Kind:             models.KnowledgeCollectionKindBusinessSnippets,
			Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
			EmbeddingModelID: &fix.model1ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &col); err != nil {
			return err
		}
		colID = col.ID

		bridge := models.AIProfileKnowledgeCollection{
			TenantID:     fix.tenantID,
			AIProfileID:  fix.profileID,
			CollectionID: col.ID,
			Priority:     10,
			MaxChunks:    4,
		}
		if err := model.Create(txCtx, &bridge); err != nil {
			return err
		}

		// Three 1000-rune always_include items; only top 2 by priority fit in 2500-rune budget.
		for _, spec := range []struct {
			slug     string
			title    string
			priority int
			char     string
		}{
			{"always-2", "Second", 20, "b"},
			{"always-1", "First", 10, "a"},
			{"always-3", "Third", 30, "c"},
		} {
			item := models.KnowledgeItem{
				TenantID:      fix.tenantID,
				CollectionID:  col.ID,
				Slug:          spec.slug,
				Title:         spec.title,
				Content:       strings.Repeat(spec.char, 1000),
				InjectionMode: models.KnowledgeItemInjectionModeAlwaysInclude,
				Priority:      spec.priority,
				ContentHash:   "hash-" + spec.slug,
				IndexStatus:   models.KnowledgeItemIndexStatusPending,
				IsActive:      true,
			}
			if err := model.Create(txCtx, &item); err != nil {
				return err
			}
		}

		pendingOnDemand := models.KnowledgeItem{
			TenantID:      fix.tenantID,
			CollectionID:  col.ID,
			Slug:          "pending-od",
			Title:         "Pending",
			Content:       "Politica de devoluciones en 30 dias.",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      10,
			ContentHash:   "hash-pending-od",
			IndexStatus:   models.KnowledgeItemIndexStatusPending,
			IsActive:      true,
		}
		return model.Create(txCtx, &pendingOnDemand)
	}); err != nil {
		t.Fatalf("seed always_only: %v", err)
	}

	alwaysRes, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
		TenantID:    fix.tenantID,
		AIProfileID: fix.profileID,
		Query:       "devoluciones",
	})
	if err != nil {
		t.Fatalf("Retrieve(always_only no ready): %v", err)
	}
	if alwaysRes.RetrievalMode != services.RetrievalModeAlwaysOnly || alwaysRes.EmbeddingPromptTokens != 0 {
		t.Fatalf("unexpected always_only result: %+v", alwaysRes)
	}
	if len(alwaysRes.AlwaysInclude) != 2 || alwaysRes.AlwaysInclude[0].Title != "First" || alwaysRes.AlwaysInclude[1].Title != "Second" {
		t.Fatalf("unexpected ordered/budgeted snippets: %+v", alwaysRes.AlwaysInclude)
	}
	if alwaysRes.AlwaysInclude[0].Source != services.RetrievalSourceAlwaysInclude {
		t.Fatalf("expected always_include source, got %q", alwaysRes.AlwaysInclude[0].Source)
	}

	// Add a ready active on_demand item, then query with empty string -> still always_only.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		readyItem := models.KnowledgeItem{
			TenantID:      fix.tenantID,
			CollectionID:  colID,
			Slug:          "ready-od",
			Title:         "Ready",
			Content:       "Garantia extendida disponible.",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      10,
			ContentHash:   "hash-ready-od",
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		return model.Create(txCtx, &readyItem)
	}); err != nil {
		t.Fatalf("seed ready on_demand: %v", err)
	}

	emptyQueryRes, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
		TenantID:    fix.tenantID,
		AIProfileID: fix.profileID,
		Query:       "   \n\t ",
	})
	if err != nil {
		t.Fatalf("Retrieve(empty query): %v", err)
	}
	if emptyQueryRes.RetrievalMode != services.RetrievalModeAlwaysOnly || emptyQueryRes.EmbeddingPromptTokens != 0 || len(emptyQueryRes.AlwaysInclude) != 2 {
		t.Fatalf("unexpected empty-query always_only result: %+v", emptyQueryRes)
	}
	if embedCalls != 0 {
		t.Fatalf("expected 0 Embed calls for none/always_only, got %d", embedCalls)
	}
}

func TestPostgresHybridKnowledgeRetrieverHybridRRFGroupingBudgetsAndIsolation(t *testing.T) {
	client := newRetrieverTestClient(t)
	ctx := client.Context()

	fix1 := seedRetrieverTenantFixture(t, ctx, "hybrid-t1")
	fix2 := seedRetrieverTenantFixture(t, ctx, "hybrid-t2")

	var col1UUID, col2UUID, col3UUID string
	var hybridItemUUID, vecOnlyItemUUID, lexOnlyItemUUID, col2ItemUUID, colNullItemUUID string

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix1.tenantID, func(txCtx context.Context) error {
		// Collection 1 & Collection 2 share model1ID -> must trigger only 1 Embed call for model1ID.
		col1 := models.KnowledgeCollection{
			TenantID:         fix1.tenantID,
			Name:             "Col1 Shipping",
			Slug:             "col1-shipping",
			Kind:             models.KnowledgeCollectionKindBusinessSnippets,
			Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
			EmbeddingModelID: &fix1.model1ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &col1); err != nil {
			return err
		}
		col1UUID = col1.UUID

		col2 := models.KnowledgeCollection{
			TenantID:         fix1.tenantID,
			Name:             "Col2 Warranty",
			Slug:             "col2-warranty",
			Kind:             models.KnowledgeCollectionKindBusinessSnippets,
			Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
			EmbeddingModelID: &fix1.model1ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &col2); err != nil {
			return err
		}
		col2UUID = col2.UUID

		// Collection 3 uses model2ID (different model, max_chunks = 1).
		col3 := models.KnowledgeCollection{
			TenantID:         fix1.tenantID,
			Name:             "Col3 Billing",
			Slug:             "col3-billing",
			Kind:             models.KnowledgeCollectionKindBusinessSnippets,
			Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
			EmbeddingModelID: &fix1.model2ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &col3); err != nil {
			return err
		}
		col3UUID = col3.UUID

		// Collection 4 has NULL embedding_model_id -> skips vector search, still lexical hits.
		colNull := models.KnowledgeCollection{
			TenantID:         fix1.tenantID,
			Name:             "Col4 LexicalOnly",
			Slug:             "col4-lex",
			Kind:             models.KnowledgeCollectionKindBusinessSnippets,
			Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
			EmbeddingModelID: nil,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &colNull); err != nil {
			return err
		}

		for _, b := range []models.AIProfileKnowledgeCollection{
			{TenantID: fix1.tenantID, AIProfileID: fix1.profileID, CollectionID: col1.ID, Priority: 10, MaxChunks: 3},
			{TenantID: fix1.tenantID, AIProfileID: fix1.profileID, CollectionID: col2.ID, Priority: 20, MaxChunks: 1},
			{TenantID: fix1.tenantID, AIProfileID: fix1.profileID, CollectionID: col3.ID, Priority: 30, MaxChunks: 1},
			{TenantID: fix1.tenantID, AIProfileID: fix1.profileID, CollectionID: colNull.ID, Priority: 40, MaxChunks: 1},
		} {
			if err := model.Create(txCtx, &b); err != nil {
				return err
			}
		}

		// Item A (col1): matches BOTH vector (similarity 1.0) and Spanish lexical ("envios").
		itemHybrid := models.KnowledgeItem{
			TenantID:      fix1.tenantID,
			CollectionID:  col1.ID,
			Slug:          "hybrid-item",
			Title:         "Envios Express",
			Content:       "Nuestros envios llegan en 24 horas.",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      10,
			ContentHash:   "h1",
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &itemHybrid); err != nil {
			return err
		}
		hybridItemUUID = itemHybrid.UUID
		if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix1.tenantID,
			ItemID:         itemHybrid.ID,
			ChunkIndex:     0,
			Content:        "Nuestros envios llegan en 24 horas a todo el pais.",
			Embedding:      unitBasisVector(0, 1.0),
			EmbeddingModel: "openai/text-embedding-3-small",
		}); err != nil {
			return err
		}

		// Item B (col1): high vector similarity (~0.8) but NO lexical match.
		itemVec := models.KnowledgeItem{
			TenantID:      fix1.tenantID,
			CollectionID:  col1.ID,
			Slug:          "vec-item",
			Title:         "Despacho",
			Content:       "Logistica nacional puerta a puerta.",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      20,
			ContentHash:   "h2",
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &itemVec); err != nil {
			return err
		}
		vecOnlyItemUUID = itemVec.UUID
		vecB := unitBasisVector(0, 0.8)
		vecB[1] = 0.6
		if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix1.tenantID,
			ItemID:         itemVec.ID,
			ChunkIndex:     0,
			Content:        "Logistica nacional puerta a puerta.",
			Embedding:      vecB,
			EmbeddingModel: "openai/text-embedding-3-small",
		}); err != nil {
			return err
		}

		// Item C (col1): orthogonal vector (similarity 0.0 < 0.25) but strong Spanish lexical hit ("envios").
		itemLex := models.KnowledgeItem{
			TenantID:      fix1.tenantID,
			CollectionID:  col1.ID,
			Slug:          "lex-item",
			Title:         "Tarifa Envios",
			Content:       "Los envios internacionales tienen tarifa especial para envios urgentes.",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      30,
			ContentHash:   "h3",
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &itemLex); err != nil {
			return err
		}
		lexOnlyItemUUID = itemLex.UUID
		if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix1.tenantID,
			ItemID:         itemLex.ID,
			ChunkIndex:     0,
			Content:        "Los envios internacionales tienen tarifa especial para envios urgentes.",
			Embedding:      unitBasisVector(2, 1.0),
			EmbeddingModel: "openai/text-embedding-3-small",
		}); err != nil {
			return err
		}

		// Item D (col1): below cosine threshold (0.1 < 0.25) and no lexical match -> must be excluded.
		itemLow := models.KnowledgeItem{
			TenantID:      fix1.tenantID,
			CollectionID:  col1.ID,
			Slug:          "low-sim",
			Title:         "Irrelevante",
			Content:       "Horario de cafeteria.",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      5,
			ContentHash:   "h4",
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &itemLow); err != nil {
			return err
		}
		vecLow := unitBasisVector(0, 0.1)
		vecLow[3] = 0.995
		if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix1.tenantID,
			ItemID:         itemLow.ID,
			ChunkIndex:     0,
			Content:        "Horario de cafeteria.",
			Embedding:      vecLow,
			EmbeddingModel: "openai/text-embedding-3-small",
		}); err != nil {
			return err
		}

		// Item E (col1): mismatched embedding_model string -> never compared in vector search.
		itemMismatchedModel := models.KnowledgeItem{
			TenantID:      fix1.tenantID,
			CollectionID:  col1.ID,
			Slug:          "stale-model",
			Title:         "Modelo viejo",
			Content:       "Contenido indexado con modelo previo.",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      1,
			ContentHash:   "h5",
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &itemMismatchedModel); err != nil {
			return err
		}
		if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix1.tenantID,
			ItemID:         itemMismatchedModel.ID,
			ChunkIndex:     0,
			Content:        "Contenido indexado con modelo previo.",
			Embedding:      unitBasisVector(0, 1.0),
			EmbeddingModel: "some-different-model",
		}); err != nil {
			return err
		}

		// Collection 2 (max_chunks=1): two matching chunks, only 1 allowed.
		itemCol2 := models.KnowledgeItem{
			TenantID:      fix1.tenantID,
			CollectionID:  col2.ID,
			Slug:          "col2-item",
			Title:         "Cobertura",
			Content:       "Cobertura completa.",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      15,
			ContentHash:   "h6",
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &itemCol2); err != nil {
			return err
		}
		col2ItemUUID = itemCol2.UUID
		for idx, sim := range []float32{0.9, 0.7} {
			v := unitBasisVector(0, sim)
			v[4] = float32(math.Sqrt(float64(1 - sim*sim)))
			if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
				TenantID:       fix1.tenantID,
				ItemID:         itemCol2.ID,
				ChunkIndex:     idx,
				Content:        fmt.Sprintf("Garantia chunk %d.", idx),
				Embedding:      v,
				EmbeddingModel: "openai/text-embedding-3-small",
			}); err != nil {
				return err
			}
		}

		// Collection 3 (model2ID, max_chunks=1): vector on basis 5 so only model2 query vector matches.
		itemCol3 := models.KnowledgeItem{
			TenantID:      fix1.tenantID,
			CollectionID:  col3.ID,
			Slug:          "col3-item",
			Title:         "Facturacion",
			Content:       "Facturas CFDI.",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      12,
			ContentHash:   "h7",
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &itemCol3); err != nil {
			return err
		}
		if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix1.tenantID,
			ItemID:         itemCol3.ID,
			ChunkIndex:     0,
			Content:        "Facturas CFDI automaticas.",
			Embedding:      unitBasisVector(5, 1.0),
			EmbeddingModel: "openai/text-embedding-3-large",
		}); err != nil {
			return err
		}

		// Collection 4 (NULL embedding_model_id): lexical match only.
		itemNull := models.KnowledgeItem{
			TenantID:      fix1.tenantID,
			CollectionID:  colNull.ID,
			Slug:          "col4-item",
			Title:         "Nota Envios",
			Content:       "Envios sabatinos disponibles.",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      25,
			ContentHash:   "h8",
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &itemNull); err != nil {
			return err
		}
		colNullItemUUID = itemNull.UUID
		_, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix1.tenantID,
			ItemID:         itemNull.ID,
			ChunkIndex:     0,
			Content:        "Envios sabatinos disponibles.",
			Embedding:      unitBasisVector(6, 1.0),
			EmbeddingModel: "legacy-model",
		})
		return err
	}); err != nil {
		t.Fatalf("seed hybrid tenant 1: %v", err)
	}

	// Seed Tenant 2 with an identical text/vector chunk to verify RLS + tenant isolation.
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix2.tenantID, func(txCtx context.Context) error {
		colT2 := models.KnowledgeCollection{
			TenantID:         fix2.tenantID,
			Name:             "T2 Secret",
			Slug:             "t2-secret",
			Kind:             models.KnowledgeCollectionKindBusinessSnippets,
			Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
			EmbeddingModelID: &fix2.model1ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &colT2); err != nil {
			return err
		}
		if err := model.Create(txCtx, &models.AIProfileKnowledgeCollection{
			TenantID:     fix2.tenantID,
			AIProfileID:  fix2.profileID,
			CollectionID: colT2.ID,
			Priority:     1,
			MaxChunks:    4,
		}); err != nil {
			return err
		}
		itemT2 := models.KnowledgeItem{
			TenantID:      fix2.tenantID,
			CollectionID:  colT2.ID,
			Slug:          "t2-secret-item",
			Title:         "T2 Secret",
			Content:       "TENANT_TWO_SECRET_ENVIO",
			InjectionMode: models.KnowledgeItemInjectionModeAlwaysInclude,
			Priority:      1,
			ContentHash:   "ht2",
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &itemT2); err != nil {
			return err
		}
		itemT2OD := models.KnowledgeItem{
			TenantID:      fix2.tenantID,
			CollectionID:  colT2.ID,
			Slug:          "t2-secret-od",
			Title:         "T2 Secret OD",
			Content:       "Envios secretos tenant 2.",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      1,
			ContentHash:   "ht2-od",
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &itemT2OD); err != nil {
			return err
		}
		_, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix2.tenantID,
			ItemID:         itemT2OD.ID,
			ChunkIndex:     0,
			Content:        "TENANT_TWO_SECRET_CHUNK envios.",
			Embedding:      unitBasisVector(0, 1.0),
			EmbeddingModel: "openai/text-embedding-3-small",
		})
		return err
	}); err != nil {
		t.Fatalf("seed hybrid tenant 2: %v", err)
	}

	var calls []llm.EmbedRequest
	reg := llm.NewRegistry()
	if err := reg.Register(&stubEmbedDriver{
		fn: func(callCtx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) {
			if db.InTransaction(callCtx) {
				t.Fatal("Embed called inside an open database transaction")
			}
			calls = append(calls, req)
			switch req.Model {
			case "openai/text-embedding-3-small":
				// PromptTokens=0 -> must fall back to TotalTokens=15.
				return llm.EmbedResponse{
					Vectors: [][]float32{unitBasisVector(0, 1.0)},
					Usage:   llm.TokenUsage{PromptTokens: 0, TotalTokens: 15},
				}, nil
			case "openai/text-embedding-3-large":
				return llm.EmbedResponse{
					Vectors: [][]float32{unitBasisVector(5, 1.0)},
					Usage:   llm.TokenUsage{PromptTokens: 9, TotalTokens: 11},
				}, nil
			default:
				return llm.EmbedResponse{}, fmt.Errorf("unexpected model %q", req.Model)
			}
		},
	}); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}

	retriever := services.NewPostgresHybridKnowledgeRetriever(services.WithRetrieverEmbedRegistry(reg))
	res, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
		TenantID:    fix1.tenantID,
		AIProfileID: fix1.profileID,
		Query:       "envios",
	})
	if err != nil {
		t.Fatalf("Retrieve(hybrid): %v", err)
	}

	if res.RetrievalMode != services.RetrievalModeHybrid {
		t.Fatalf("RetrievalMode = %q, want %q", res.RetrievalMode, services.RetrievalModeHybrid)
	}
	if res.SanitizedError != nil {
		t.Fatalf("expected nil SanitizedError in hybrid mode, got %v", *res.SanitizedError)
	}
	// Two distinct non-null embedding models across 4 collections -> exactly 2 Embed calls.
	if len(calls) != 2 {
		t.Fatalf("Embed call count = %d, want 2: %+v", len(calls), calls)
	}
	// Model1 timeout_ms=15000 must be capped at 8000ms; Model2 timeout_ms=1200 honored.
	timeoutsByModel := map[string]int{}
	for _, c := range calls {
		if c.TimeoutMS == nil {
			t.Fatalf("expected non-nil TimeoutMS on %+v", c)
		}
		timeoutsByModel[c.Model] = *c.TimeoutMS
		if c.APIKey != "sk-embed-secret-hybrid-t1" {
			t.Fatalf("expected decrypted API key, got %q", c.APIKey)
		}
	}
	if timeoutsByModel["openai/text-embedding-3-small"] != 8000 {
		t.Fatalf("model1 TimeoutMS = %d, want 8000", timeoutsByModel["openai/text-embedding-3-small"])
	}
	if timeoutsByModel["openai/text-embedding-3-large"] != 1200 {
		t.Fatalf("model2 TimeoutMS = %d, want 1200", timeoutsByModel["openai/text-embedding-3-large"])
	}
	// Accumulated tokens: 15 (TotalTokens fallback) + 9 (PromptTokens) = 24.
	if res.EmbeddingPromptTokens != 24 {
		t.Fatalf("EmbeddingPromptTokens = %d, want 24", res.EmbeddingPromptTokens)
	}

	if len(res.OnDemand) == 0 {
		t.Fatal("expected hybrid chunks, got 0")
	}

	// Verify tenant 2 data never leaked.
	for _, s := range res.AlwaysInclude {
		if strings.Contains(s.Content, "TENANT_TWO") {
			t.Fatalf("cross-tenant snippet leak: %+v", s)
		}
	}
	for _, c := range res.OnDemand {
		if strings.Contains(c.Content, "TENANT_TWO") {
			t.Fatalf("cross-tenant chunk leak: %+v", c)
		}
		if c.Title == "Irrelevante" || c.Title == "Modelo viejo" {
			t.Fatalf("excluded chunk %q unexpectedly returned", c.Title)
		}
	}

	// Verify hybrid hit ranks first, pure lexical hit and vector-only hit are both present,
	// and col2/col3 max_chunks=1 is respected.
	if res.OnDemand[0].ItemUUID != hybridItemUUID || res.OnDemand[0].Source != services.RetrievalSourceHybrid {
		t.Fatalf("expected hybrid chunk first, got %+v", res.OnDemand[0])
	}
	seenItems := map[string]string{}
	colCounts := map[string]int{}
	for _, c := range res.OnDemand {
		seenItems[c.ItemUUID] = c.Source
		colCounts[c.CollectionUUID]++
	}
	if seenItems[vecOnlyItemUUID] != services.RetrievalSourceVector {
		t.Fatalf("expected vecOnlyItem source=vector, got %q (seen=%v)", seenItems[vecOnlyItemUUID], seenItems)
	}
	if seenItems[lexOnlyItemUUID] != services.RetrievalSourceLexical {
		t.Fatalf("expected lexOnlyItem source=lexical, got %q (seen=%v)", seenItems[lexOnlyItemUUID], seenItems)
	}
	if seenItems[colNullItemUUID] != services.RetrievalSourceLexical {
		t.Fatalf("expected colNullItem source=lexical, got %q (seen=%v)", seenItems[colNullItemUUID], seenItems)
	}
	if colCounts[col1UUID] != 3 {
		t.Fatalf("col1 count = %d, want 3", colCounts[col1UUID])
	}
	if colCounts[col2UUID] != 1 || seenItems[col2ItemUUID] == "" {
		t.Fatalf("col2 count = %d, want 1 (max_chunks=1)", colCounts[col2UUID])
	}
	if colCounts[col3UUID] != 1 {
		t.Fatalf("col3 count = %d, want 1 (max_chunks=1)", colCounts[col3UUID])
	}
	if len(res.TurnLogChunks) != len(res.OnDemand) {
		t.Fatalf("TurnLogChunks len = %d, want %d", len(res.TurnLogChunks), len(res.OnDemand))
	}

	// Tunable MinCosineSimilarity: raising floor to 0.95 drops vecOnlyItem (~0.8) while keeping hybrid and pure lexical.
	strictRetriever := services.NewPostgresHybridKnowledgeRetriever(
		services.WithRetrieverEmbedRegistry(reg),
		services.WithMinCosineSimilarity(0.95),
	)
	strictRes, err := strictRetriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
		TenantID:    fix1.tenantID,
		AIProfileID: fix1.profileID,
		Query:       "envios",
	})
	if err != nil {
		t.Fatalf("Retrieve(strict): %v", err)
	}
	for _, c := range strictRes.OnDemand {
		if c.ItemUUID == vecOnlyItemUUID {
			t.Fatalf("expected vecOnlyItem (sim ~0.8) excluded when MinCosineSimilarity=0.95")
		}
	}
}

func TestPostgresHybridKnowledgeRetrieverLexicalFallbackAndOnDemandBudget(t *testing.T) {
	client := newRetrieverTestClient(t)
	ctx := client.Context()

	fix := seedRetrieverTenantFixture(t, ctx, "fallback")

	var alwaysItemUUID string
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		col := models.KnowledgeCollection{
			TenantID:         fix.tenantID,
			Name:             "Fallback Col",
			Slug:             "fallback-col",
			Kind:             models.KnowledgeCollectionKindBusinessSnippets,
			Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
			EmbeddingModelID: &fix.model1ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &col); err != nil {
			return err
		}
		if err := model.Create(txCtx, &models.AIProfileKnowledgeCollection{
			TenantID:     fix.tenantID,
			AIProfileID:  fix.profileID,
			CollectionID: col.ID,
			Priority:     1,
			MaxChunks:    10,
		}); err != nil {
			return err
		}

		always := models.KnowledgeItem{
			TenantID:      fix.tenantID,
			CollectionID:  col.ID,
			Slug:          "always-hours",
			Title:         "Horarios",
			Content:       "Atencion de lunes a viernes.",
			InjectionMode: models.KnowledgeItemInjectionModeAlwaysInclude,
			Priority:      1,
			ContentHash:   "ha",
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &always); err != nil {
			return err
		}
		alwaysItemUUID = always.UUID

		// Multiple Spanish lexical items exceeding the ~4000-character on_demand budget.
		for i := range 4 {
			item := models.KnowledgeItem{
				TenantID:      fix.tenantID,
				CollectionID:  col.ID,
				Slug:          fmt.Sprintf("od-lex-%d", i),
				Title:         fmt.Sprintf("Politica %d", i),
				Content:       "Envios",
				InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
				Priority:      10 + i,
				ContentHash:   fmt.Sprintf("hod-%d", i),
				IndexStatus:   models.KnowledgeItemIndexStatusReady,
				IsActive:      true,
			}
			if err := model.Create(txCtx, &item); err != nil {
				return err
			}
			var content string
			if i == 0 {
				content = "Envios nacionales envios rapidos envios asegurados " + strings.Repeat("x", 1450)
			} else {
				content = "Envios " + strings.Repeat("y", 1490)
			}
			if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
				TenantID:       fix.tenantID,
				ItemID:         item.ID,
				ChunkIndex:     0,
				Content:        content,
				Embedding:      unitBasisVector(0, 1.0),
				EmbeddingModel: "openai/text-embedding-3-small",
			}); err != nil {
				return err
			}
		}

		// Inactive / pending items must NOT be returned in lexical fallback.
		pending := models.KnowledgeItem{
			TenantID:      fix.tenantID,
			CollectionID:  col.ID,
			Slug:          "pending-lex",
			Title:         "No listo",
			Content:       "Envios secretos pendientes",
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      1,
			ContentHash:   "hpend",
			IndexStatus:   models.KnowledgeItemIndexStatusPending,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &pending); err != nil {
			return err
		}
		_, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix.tenantID,
			ItemID:         pending.ID,
			ChunkIndex:     0,
			Content:        "Envios secretos pendientes",
			Embedding:      unitBasisVector(0, 1.0),
			EmbeddingModel: "openai/text-embedding-3-small",
		})
		return err
	}); err != nil {
		t.Fatalf("seed fallback fixture: %v", err)
	}

	for name, embedErr := range map[string]error{
		"auth failure": llm.ErrProviderAuth,
		"timeout":      llm.ErrProviderTimeout,
	} {
		t.Run(name, func(t *testing.T) {
			reg := llm.NewRegistry()
			if err := reg.Register(&stubEmbedDriver{
				fn: func(context.Context, llm.EmbedRequest) (llm.EmbedResponse, error) {
					return llm.EmbedResponse{}, embedErr
				},
			}); err != nil {
				t.Fatalf("reg.Register: %v", err)
			}

			retriever := services.NewPostgresHybridKnowledgeRetriever(services.WithRetrieverEmbedRegistry(reg))
			res, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
				TenantID:    fix.tenantID,
				AIProfileID: fix.profileID,
				Query:       "envios",
			})
			if err != nil {
				t.Fatalf("expected nil error on lexical fallback (%s), got %v", name, err)
			}
			if res.RetrievalMode != services.RetrievalModeLexicalFallback {
				t.Fatalf("RetrievalMode = %q, want %q", res.RetrievalMode, services.RetrievalModeLexicalFallback)
			}
			if res.SanitizedError == nil || strings.TrimSpace(*res.SanitizedError) == "" {
				t.Fatalf("expected sanitized error telemetry on lexical fallback")
			}
			if len(res.AlwaysInclude) != 1 || res.AlwaysInclude[0].ItemUUID != alwaysItemUUID {
				t.Fatalf("expected always_include snippet on fallback, got %+v", res.AlwaysInclude)
			}
			// 4 matching chunks of ~1500 runes each; 4000-rune budget admits 2 chunks (3000 runes <= 4000).
			if len(res.OnDemand) != 2 {
				t.Fatalf("expected 2 chunks within 4000-char budget, got %d", len(res.OnDemand))
			}
			if res.OnDemand[0].Title != "Politica 0" {
				t.Fatalf("expected highest ts_rank_cd chunk (Politica 0) first, got %+v", res.OnDemand[0])
			}
			if res.OnDemand[0].Source != services.RetrievalSourceLexical {
				t.Fatalf("expected lexical source, got %q", res.OnDemand[0].Source)
			}
			totalRunes := 0
			for _, c := range res.OnDemand {
				totalRunes += len([]rune(c.Content))
				if c.Title == "No listo" {
					t.Fatalf("pending item leaked into lexical fallback")
				}
			}
			if totalRunes > 4000 {
				t.Fatalf("on_demand budget exceeded: %d > 4000", totalRunes)
			}
		})
	}

	t.Run("honors model timeout_ms via embedCtx deadline and degrades cleanly", func(t *testing.T) {
		shortTimeoutMS := 40
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			_, err := models.AIModelsTable(fix.tenantID).
				WhereEq("id", fix.model1ID).
				Update(txCtx, db.Values{"timeout_ms": shortTimeoutMS})
			return err
		}); err != nil {
			t.Fatalf("update timeout_ms: %v", err)
		}

		reg := llm.NewRegistry()
		if err := reg.Register(&stubEmbedDriver{
			fn: func(callCtx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) {
				if req.TimeoutMS == nil || *req.TimeoutMS != shortTimeoutMS {
					t.Fatalf("expected TimeoutMS=%d, got %v", shortTimeoutMS, req.TimeoutMS)
				}
				<-callCtx.Done()
				return llm.EmbedResponse{}, callCtx.Err()
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}

		retriever := services.NewPostgresHybridKnowledgeRetriever(services.WithRetrieverEmbedRegistry(reg))
		res, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
			TenantID:    fix.tenantID,
			AIProfileID: fix.profileID,
			Query:       "envios",
		})
		if err != nil {
			t.Fatalf("expected nil error on deadline fallback, got %v", err)
		}
		if res.RetrievalMode != services.RetrievalModeLexicalFallback {
			t.Fatalf("RetrievalMode = %q, want %q", res.RetrievalMode, services.RetrievalModeLexicalFallback)
		}
		if res.SanitizedError == nil || !strings.Contains(*res.SanitizedError, "timed out") {
			t.Fatalf("expected timeout sanitized error, got %v", res.SanitizedError)
		}
		if len(res.OnDemand) != 2 {
			t.Fatalf("expected 2 lexical fallback chunks, got %d", len(res.OnDemand))
		}
	})

	t.Run("all NULL embedding_model_id collections skip Embed and return lexical hits without error", func(t *testing.T) {
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			_, err := models.KnowledgeCollectionsTable(fix.tenantID).
				Update(txCtx, db.Values{"embedding_model_id": nil})
			return err
		}); err != nil {
			t.Fatalf("clear embedding_model_id: %v", err)
		}

		embedCalled := false
		reg := llm.NewRegistry()
		if err := reg.Register(&stubEmbedDriver{
			fn: func(context.Context, llm.EmbedRequest) (llm.EmbedResponse, error) {
				embedCalled = true
				return llm.EmbedResponse{}, errors.New("should not call Embed for NULL embedding_model_id")
			},
		}); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}

		retriever := services.NewPostgresHybridKnowledgeRetriever(services.WithRetrieverEmbedRegistry(reg))
		res, err := retriever.Retrieve(ctx, services.KnowledgeRetrievalInput{
			TenantID:    fix.tenantID,
			AIProfileID: fix.profileID,
			Query:       "envios",
		})
		if err != nil {
			t.Fatalf("expected nil error for NULL embedding_model_id, got %v", err)
		}
		if embedCalled {
			t.Fatal("expected 0 Embed calls when all eligible collections have NULL embedding_model_id")
		}
		if res.RetrievalMode != services.RetrievalModeLexicalFallback {
			t.Fatalf("RetrievalMode = %q, want %q", res.RetrievalMode, services.RetrievalModeLexicalFallback)
		}
		if res.SanitizedError != nil {
			t.Fatalf("expected nil SanitizedError when no embedding error occurred, got %v", *res.SanitizedError)
		}
		if res.EmbeddingPromptTokens != 0 || len(res.OnDemand) != 2 || len(res.AlwaysInclude) != 1 {
			t.Fatalf("unexpected NULL-model result: %+v", res)
		}
	})
}
