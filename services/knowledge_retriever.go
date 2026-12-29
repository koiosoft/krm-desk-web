package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/llm"
	"app/models"
)

const (
	RetrievalModeNone            = models.AITurnLogRetrievalModeNone
	RetrievalModeAlwaysOnly      = models.AITurnLogRetrievalModeAlwaysOnly
	RetrievalModeHybrid          = models.AITurnLogRetrievalModeHybrid
	RetrievalModeLexicalFallback = models.AITurnLogRetrievalModeLexicalFallback

	RetrievalSourceAlwaysInclude = "always_include"
	RetrievalSourceHybrid        = "hybrid"
	RetrievalSourceVector        = "vector"
	RetrievalSourceLexical       = "lexical"

	DefaultMaxRetrievalQueryRunes = 4000

	defaultAlwaysIncludeMaxRunes = 2500
	defaultOnDemandMaxRunes      = 4000
	defaultEmbedTimeoutMS        = 8000
	defaultRRFRankConstant       = 60
	defaultMinCosineSimilarity   = 0.25
)

var (
	// ErrRetrievalInsideTransaction indicates knowledge retrieval was attempted while a database transaction was open.
	ErrRetrievalInsideTransaction = errors.New("knowledge retriever: retrieval must run outside database transactions")

	// ErrInvalidKnowledgeRetrievalInput indicates the retrieval input is missing required tenant or AI profile identifiers.
	ErrInvalidKnowledgeRetrievalInput = errors.New("knowledge retriever: invalid retrieval input")

	// ErrInvalidEmbeddingDimensions indicates an embedding vector does not match the expected dimensions.
	ErrInvalidEmbeddingDimensions = errors.New("knowledge retriever: invalid embedding vector dimensions")

	// ErrNonFiniteEmbeddingVector indicates an embedding vector contains NaN or Inf values.
	ErrNonFiniteEmbeddingVector = errors.New("knowledge retriever: embedding vector must contain only finite values")

	// ErrZeroNormEmbeddingVector indicates an embedding vector has zero Euclidean norm.
	ErrZeroNormEmbeddingVector = errors.New("knowledge retriever: embedding vector must have nonzero norm")

	// ErrInvalidRetrievalMode indicates a retrieval mode is outside none, always_only, hybrid, and lexical_fallback.
	ErrInvalidRetrievalMode = errors.New("knowledge retriever: invalid retrieval mode")
)

// KnowledgeRetrievalInput carries the tenant/profile scope, bounded query text
// (concatenation of coalesced inbound messages), and optional runtime
// dependencies for knowledge retrieval.
type KnowledgeRetrievalInput struct {
	TenantID      int64
	AIProfileID   int64
	Query         string
	EmbedRegistry *llm.Registry
	HTTPClient    *http.Client
}

// LogValue redacts raw inbound Query text from slog output.
func (in KnowledgeRetrievalInput) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Int64("tenant_id", in.TenantID),
		slog.Int64("ai_profile_id", in.AIProfileID),
		slog.Bool("has_query", strings.TrimSpace(in.Query) != ""),
		slog.Int("query_rune_len", utf8.RuneCountInString(in.Query)),
		slog.Bool("has_embed_registry", in.EmbedRegistry != nil),
		slog.Bool("has_http_client", in.HTTPClient != nil),
	)
}

// Format prevents fmt verbs from leaking raw inbound Query text into logs.
func (in KnowledgeRetrievalInput) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"KnowledgeRetrievalInput{tenant_id:%d, ai_profile_id:%d, has_query:%t, query_rune_len:%d}",
		in.TenantID,
		in.AIProfileID,
		strings.TrimSpace(in.Query) != "",
		utf8.RuneCountInString(in.Query),
	)
}

// KnowledgeRetriever resolves knowledge context for an AI profile turn.
type KnowledgeRetriever interface {
	Retrieve(ctx context.Context, input KnowledgeRetrievalInput) (KnowledgeRetrievalResult, error)
}

// ResolvedEmbeddingConfig carries a resolved active embedding model and provider
// configuration with safe redaction for credentials and headers.
type ResolvedEmbeddingConfig struct {
	ModelID             int64
	ModelUUID           string
	ModelName           string
	ModelSlug           string
	EmbeddingDimensions int
	TimeoutMS           *int
	ProviderID          int64
	ProviderUUID        string
	ProviderName        string
	Driver              string
	BaseURL             string
	EncryptedAPIKey     *string
	ExtraHeaders        map[string]string
}

// HasAPIKey reports whether a non-empty encrypted API key is present.
func (c ResolvedEmbeddingConfig) HasAPIKey() bool {
	return c.EncryptedAPIKey != nil && strings.TrimSpace(*c.EncryptedAPIKey) != ""
}

// Clone returns a deep copy of the resolved embedding configuration.
func (c ResolvedEmbeddingConfig) Clone() ResolvedEmbeddingConfig {
	cloned := c
	cloned.TimeoutMS = cloneIntPtr(c.TimeoutMS)
	cloned.EncryptedAPIKey = cloneStringPtr(c.EncryptedAPIKey)
	if len(c.ExtraHeaders) > 0 {
		cloned.ExtraHeaders = maps.Clone(c.ExtraHeaders)
	}

	return cloned
}

// LogValue redacts EncryptedAPIKey, ExtraHeaders, and internal IDs from slog output.
func (c ResolvedEmbeddingConfig) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.String("model_uuid", c.ModelUUID),
		slog.String("model_name", c.ModelName),
		slog.String("model_slug", c.ModelSlug),
		slog.Int("embedding_dimensions", c.EmbeddingDimensions),
		slog.String("provider_uuid", c.ProviderUUID),
		slog.String("provider_name", c.ProviderName),
		slog.String("driver", c.Driver),
		slog.String("base_url", c.BaseURL),
		slog.Bool("has_api_key", c.HasAPIKey()),
		slog.Int("extra_header_count", len(c.ExtraHeaders)),
	}
	if c.TimeoutMS != nil {
		attrs = append(attrs, slog.Int("timeout_ms", *c.TimeoutMS))
	}

	return slog.GroupValue(attrs...)
}

// Format prevents fmt verbs from leaking EncryptedAPIKey, ExtraHeaders, or internal IDs.
func (c ResolvedEmbeddingConfig) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"ResolvedEmbeddingConfig{model_uuid:%q, model_slug:%q, embedding_dimensions:%d, provider_uuid:%q, driver:%q, base_url:%q, has_api_key:%t, extra_header_count:%d}",
		c.ModelUUID,
		c.ModelSlug,
		c.EmbeddingDimensions,
		c.ProviderUUID,
		c.Driver,
		c.BaseURL,
		c.HasAPIKey(),
		len(c.ExtraHeaders),
	)
}

// RetrievedSnippet represents an always_include knowledge item returned for prompt injection.
type RetrievedSnippet struct {
	ItemUUID       string
	CollectionUUID string
	Title          string
	Content        string
	Priority       int
	Source         string
}

// LogValue logs snippet metadata without exposing content or title payloads.
func (s RetrievedSnippet) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("item_uuid", s.ItemUUID),
		slog.String("collection_uuid", s.CollectionUUID),
		slog.Int("priority", s.Priority),
		slog.String("source", s.Source),
		slog.Int("content_rune_len", utf8.RuneCountInString(s.Content)),
	)
}

// Format prevents fmt verbs from leaking snippet content or title payloads.
func (s RetrievedSnippet) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"RetrievedSnippet{item_uuid:%q, collection_uuid:%q, priority:%d, source:%q, content_rune_len:%d}",
		s.ItemUUID,
		s.CollectionUUID,
		s.Priority,
		s.Source,
		utf8.RuneCountInString(s.Content),
	)
}

// RetrievedChunk represents a ranked knowledge chunk returned by hybrid or
// lexical-fallback retrieval.
type RetrievedChunk struct {
	ChunkUUID      string
	ItemUUID       string
	CollectionUUID string
	ChunkIndex     int
	Title          string
	Content        string
	Priority       int
	Score          float64
	Source         string
}

// ToTurnLogChunk projects a RetrievedChunk into the compact ai_turn_logs representation.
func (c RetrievedChunk) ToTurnLogChunk() TurnLogRetrievedChunk {
	return TurnLogRetrievedChunk{
		ItemUUID:       c.ItemUUID,
		CollectionUUID: c.CollectionUUID,
		ChunkIndex:     c.ChunkIndex,
		Source:         c.Source,
		Score:          c.Score,
	}
}

// LogValue logs chunk metadata without exposing content payloads or raw vectors.
func (c RetrievedChunk) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("chunk_uuid", c.ChunkUUID),
		slog.String("item_uuid", c.ItemUUID),
		slog.String("collection_uuid", c.CollectionUUID),
		slog.Int("chunk_index", c.ChunkIndex),
		slog.Int("priority", c.Priority),
		slog.String("source", c.Source),
		slog.Float64("score", c.Score),
		slog.Int("content_rune_len", utf8.RuneCountInString(c.Content)),
	)
}

// Format prevents fmt verbs from leaking chunk content payloads or raw vectors.
func (c RetrievedChunk) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"RetrievedChunk{chunk_uuid:%q, item_uuid:%q, collection_uuid:%q, chunk_index:%d, priority:%d, source:%q, score:%.4f, content_rune_len:%d}",
		c.ChunkUUID,
		c.ItemUUID,
		c.CollectionUUID,
		c.ChunkIndex,
		c.Priority,
		c.Source,
		c.Score,
		utf8.RuneCountInString(c.Content),
	)
}

// TurnLogRetrievedChunk is a compact JSON-ready projection stored in
// ai_turn_logs.retrieved_chunks without text content, PII, internal IDs, or vectors.
type TurnLogRetrievedChunk struct {
	ItemUUID       string  `json:"item_uuid"`
	CollectionUUID string  `json:"collection_uuid"`
	ChunkIndex     int     `json:"chunk_index"`
	Source         string  `json:"source"`
	Score          float64 `json:"score"`
}

// ToModel converts TurnLogRetrievedChunk to models.AITurnLogRetrievedChunk.
func (c TurnLogRetrievedChunk) ToModel() models.AITurnLogRetrievedChunk {
	return models.AITurnLogRetrievedChunk{
		ItemUUID:       c.ItemUUID,
		CollectionUUID: c.CollectionUUID,
		ChunkIndex:     c.ChunkIndex,
		Source:         c.Source,
		Score:          c.Score,
	}
}

// LogValue logs compact turn-log chunk telemetry without raw text or vectors.
func (c TurnLogRetrievedChunk) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("item_uuid", c.ItemUUID),
		slog.String("collection_uuid", c.CollectionUUID),
		slog.Int("chunk_index", c.ChunkIndex),
		slog.String("source", c.Source),
		slog.Float64("score", c.Score),
	)
}

// Format formats compact turn-log chunk telemetry safely.
func (c TurnLogRetrievedChunk) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"TurnLogRetrievedChunk{item_uuid:%q, collection_uuid:%q, chunk_index:%d, source:%q, score:%.4f}",
		c.ItemUUID,
		c.CollectionUUID,
		c.ChunkIndex,
		c.Source,
		c.Score,
	)
}

// KnowledgeRetrievalResult captures retrieved snippets, chunks, compact turn-log
// projections, embedding/retrieval telemetry, and sanitized error details.
type KnowledgeRetrievalResult struct {
	RetrievalMode         string
	AlwaysInclude         []RetrievedSnippet
	OnDemand              []RetrievedChunk
	TurnLogChunks         []TurnLogRetrievedChunk
	EmbeddingPromptTokens int
	EmbeddingLatencyMS    int
	RetrievalLatencyMS    int
	StartedAt             time.Time
	CompletedAt           time.Time
	SanitizedError        *string
}

// ApplyToTurnLog populates retrieval telemetry and compact retrieved_chunks
// metadata on a models.AITurnLog entry without exposing raw errors or vectors.
func (r KnowledgeRetrievalResult) ApplyToTurnLog(entry *models.AITurnLog) {
	if entry == nil {
		return
	}

	if IsValidRetrievalMode(r.RetrievalMode) {
		mode := r.RetrievalMode
		entry.RetrievalMode = &mode
	}

	entry.EmbeddingPromptTokens = max(0, r.EmbeddingPromptTokens)
	entry.EmbeddingLatencyMS = max(0, r.EmbeddingLatencyMS)
	entry.RetrievalLatencyMS = max(0, r.RetrievalLatencyMS)

	projected := r.TurnLogChunks
	if len(projected) == 0 && len(r.OnDemand) > 0 {
		projected = BuildTurnLogChunks(r.OnDemand)
	}

	modelChunks := make([]models.AITurnLogRetrievedChunk, 0, len(projected))
	for _, chunk := range projected {
		modelChunks = append(modelChunks, chunk.ToModel())
	}
	entry.RetrievedChunks = db.NewJSON(modelChunks)

	if r.SanitizedError != nil && strings.TrimSpace(*r.SanitizedError) != "" {
		entry.LastError = models.SanitizeAITurnLogError(*r.SanitizedError)
	}
}

// LogValue redacts snippet/chunk content, raw errors, and vectors from slog output.
func (r KnowledgeRetrievalResult) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("retrieval_mode", r.RetrievalMode),
		slog.Int("snippet_count", len(r.AlwaysInclude)),
		slog.Int("chunk_count", len(r.OnDemand)),
		slog.Int("turn_log_chunk_count", len(r.TurnLogChunks)),
		slog.Int("embedding_prompt_tokens", r.EmbeddingPromptTokens),
		slog.Int("embedding_latency_ms", r.EmbeddingLatencyMS),
		slog.Int("retrieval_latency_ms", r.RetrievalLatencyMS),
		slog.Bool("has_error", r.SanitizedError != nil && strings.TrimSpace(*r.SanitizedError) != ""),
	)
}

// Format prevents fmt verbs from leaking snippet/chunk content, raw errors, or vectors.
func (r KnowledgeRetrievalResult) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"KnowledgeRetrievalResult{retrieval_mode:%q, snippet_count:%d, chunk_count:%d, turn_log_chunk_count:%d, embedding_prompt_tokens:%d, embedding_latency_ms:%d, retrieval_latency_ms:%d, has_error:%t}",
		r.RetrievalMode,
		len(r.AlwaysInclude),
		len(r.OnDemand),
		len(r.TurnLogChunks),
		r.EmbeddingPromptTokens,
		r.EmbeddingLatencyMS,
		r.RetrievalLatencyMS,
		r.SanitizedError != nil && strings.TrimSpace(*r.SanitizedError) != "",
	)
}

// PostgresHybridKnowledgeRetrieverOption configures a PostgresHybridKnowledgeRetriever.
type PostgresHybridKnowledgeRetrieverOption func(*PostgresHybridKnowledgeRetriever)

// WithMinCosineSimilarity sets the minimum cosine similarity threshold applied
// to vector candidates during hybrid retrieval.
func WithMinCosineSimilarity(minSimilarity float64) PostgresHybridKnowledgeRetrieverOption {
	return func(r *PostgresHybridKnowledgeRetriever) {
		r.MinCosineSimilarity = minSimilarity
		r.minCosineSimilaritySet = true
	}
}

// WithRetrieverEmbedRegistry sets the default *llm.Registry used for query embeddings.
func WithRetrieverEmbedRegistry(reg *llm.Registry) PostgresHybridKnowledgeRetrieverOption {
	return func(r *PostgresHybridKnowledgeRetriever) {
		r.EmbedRegistry = reg
	}
}

// WithRetrieverHTTPClient sets the default *http.Client used for query embeddings.
func WithRetrieverHTTPClient(client *http.Client) PostgresHybridKnowledgeRetrieverOption {
	return func(r *PostgresHybridKnowledgeRetriever) {
		r.HTTPClient = client
	}
}

// PostgresHybridKnowledgeRetriever executes tenant-scoped hybrid (pgvector
// cosine + Spanish full-text RRF) knowledge retrieval with graceful lexical
// degradation when embeddings fail or time out.
type PostgresHybridKnowledgeRetriever struct {
	EmbedRegistry          *llm.Registry
	HTTPClient             *http.Client
	MinCosineSimilarity    float64
	minCosineSimilaritySet bool
}

var _ KnowledgeRetriever = (*PostgresHybridKnowledgeRetriever)(nil)

// NewPostgresHybridKnowledgeRetriever constructs a PostgresHybridKnowledgeRetriever
// with defaultMinCosineSimilarity (0.25) and optional configuration overrides.
func NewPostgresHybridKnowledgeRetriever(opts ...PostgresHybridKnowledgeRetrieverOption) *PostgresHybridKnowledgeRetriever {
	r := &PostgresHybridKnowledgeRetriever{
		MinCosineSimilarity:    defaultMinCosineSimilarity,
		minCosineSimilaritySet: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}

	return r
}

// LogValue logs safe PostgresHybridKnowledgeRetriever configuration flags without internal pointers.
func (r PostgresHybridKnowledgeRetriever) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Bool("has_embed_registry", r.EmbedRegistry != nil),
		slog.Bool("has_http_client", r.HTTPClient != nil),
		slog.Float64("min_cosine_similarity", r.minCosineSimilarity()),
	)
}

// Format prevents fmt verbs from dumping internal pointer or registry details.
func (r PostgresHybridKnowledgeRetriever) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"PostgresHybridKnowledgeRetriever{has_embed_registry:%t, has_http_client:%t, min_cosine_similarity:%.4f}",
		r.EmbedRegistry != nil,
		r.HTTPClient != nil,
		r.minCosineSimilarity(),
	)
}

func (r PostgresHybridKnowledgeRetriever) minCosineSimilarity() float64 {
	if r.minCosineSimilaritySet {
		if math.IsNaN(r.MinCosineSimilarity) || math.IsInf(r.MinCosineSimilarity, 0) {
			return defaultMinCosineSimilarity
		}
		return r.MinCosineSimilarity
	}
	if r.MinCosineSimilarity > 0 && !math.IsNaN(r.MinCosineSimilarity) && !math.IsInf(r.MinCosineSimilarity, 0) {
		return r.MinCosineSimilarity
	}

	return defaultMinCosineSimilarity
}

func (r PostgresHybridKnowledgeRetriever) resolveDependencies(input KnowledgeRetrievalInput) (*llm.Registry, *http.Client) {
	reg := input.EmbedRegistry
	if reg == nil {
		reg = r.EmbedRegistry
	}
	client := input.HTTPClient
	if client == nil {
		client = r.HTTPClient
	}

	return reg, client
}

type linkedKnowledgeCollection struct {
	CollectionID     int64
	CollectionUUID   string
	BridgePriority   int
	MaxChunks        int
	EmbeddingModelID *int64
}

type embeddingModelGroup struct {
	ModelID       int64
	CollectionIDs []int64
	MaxChunksSum  int
}

type retrievalTx1Plan struct {
	HasActiveLinks        bool
	AlwaysIncludeSnippets []RetrievedSnippet
	EligibleCollections   []linkedKnowledgeCollection
	EligibleCollectionIDs []int64
	ModelGroups           []embeddingModelGroup
	NullModelCollections  []int64
	NullModelMaxChunksSum int
	ModelConfigs          map[int64]ResolvedEmbeddingConfig
	ModelConfigErr        error
}

type retrievedChunkRow struct {
	ChunkID        int64   `db:"chunk_id"`
	ChunkUUID      string  `db:"chunk_uuid"`
	ItemUUID       string  `db:"item_uuid"`
	CollectionID   int64   `db:"collection_id"`
	CollectionUUID string  `db:"collection_uuid"`
	ChunkIndex     int     `db:"chunk_index"`
	Title          string  `db:"title"`
	Content        string  `db:"content"`
	Priority       int     `db:"priority"`
	MaxChunks      int     `db:"max_chunks"`
	HasVec         bool    `db:"has_vec"`
	HasLex         bool    `db:"has_lex"`
	Score          float64 `db:"score"`
}

// Retrieve runs tenant-scoped two-transaction hybrid knowledge retrieval:
// Tx1 loads active linked collections, always_include snippets, eligible
// on_demand availability, and embedding configs; Embed executes outside any
// database transaction; Tx2 executes pgvector+Spanish FTS RRF or falls back
// to Spanish lexical-only retrieval on embedding failure or timeout.
func (r PostgresHybridKnowledgeRetriever) Retrieve(ctx context.Context, input KnowledgeRetrievalInput) (KnowledgeRetrievalResult, error) {
	if ctx == nil {
		return KnowledgeRetrievalResult{}, errors.New("knowledge retriever: context is required")
	}
	if db.InTransaction(ctx) {
		return KnowledgeRetrievalResult{}, ErrRetrievalInsideTransaction
	}
	if input.TenantID <= 0 {
		return KnowledgeRetrievalResult{}, fmt.Errorf("%w: tenant_id must be positive", ErrInvalidKnowledgeRetrievalInput)
	}
	if input.AIProfileID <= 0 {
		return KnowledgeRetrievalResult{}, fmt.Errorf("%w: ai_profile_id must be positive", ErrInvalidKnowledgeRetrievalInput)
	}

	startedAt := date.Now(ctx).UTC()
	query := NormalizeKnowledgeRetrievalQuery(input.Query, DefaultMaxRetrievalQueryRunes)
	embedReg, httpClient := r.resolveDependencies(input)

	plan, err := loadKnowledgeRetrievalPlan(ctx, input.TenantID, input.AIProfileID, query)
	if err != nil {
		return KnowledgeRetrievalResult{}, err
	}

	if !plan.HasActiveLinks {
		completedAt := date.Now(ctx).UTC()
		return KnowledgeRetrievalResult{
			RetrievalMode:      RetrievalModeNone,
			AlwaysInclude:      []RetrievedSnippet{},
			OnDemand:           []RetrievedChunk{},
			TurnLogChunks:      []TurnLogRetrievedChunk{},
			StartedAt:          startedAt,
			CompletedAt:        completedAt,
			RetrievalLatencyMS: elapsedMillis(startedAt, completedAt),
		}, nil
	}

	if len(plan.EligibleCollectionIDs) == 0 || query == "" {
		completedAt := date.Now(ctx).UTC()
		return KnowledgeRetrievalResult{
			RetrievalMode:      RetrievalModeAlwaysOnly,
			AlwaysInclude:      nonNilSnippets(plan.AlwaysIncludeSnippets),
			OnDemand:           []RetrievedChunk{},
			TurnLogChunks:      []TurnLogRetrievedChunk{},
			StartedAt:          startedAt,
			CompletedAt:        completedAt,
			RetrievalLatencyMS: elapsedMillis(startedAt, completedAt),
		}, nil
	}

	vecLiterals := make(map[int64]string, len(plan.ModelGroups))
	embeddingPromptTokens := 0
	embeddingLatencyMS := 0
	var embedErr error

	if len(plan.ModelGroups) > 0 {
		embedStartedAt := date.Now(ctx).UTC()
		if plan.ModelConfigErr != nil {
			embedErr = plan.ModelConfigErr
		} else {
			for _, group := range plan.ModelGroups {
				cfg := plan.ModelConfigs[group.ModelID]
				vecLit, tokens, callErr := embedQueryForModel(ctx, embedReg, httpClient, cfg, query)
				embeddingPromptTokens += tokens
				if callErr != nil {
					embedErr = callErr
					break
				}
				vecLiterals[group.ModelID] = vecLit
			}
		}
		embedCompletedAt := date.Now(ctx).UTC()
		embeddingLatencyMS = elapsedMillis(embedStartedAt, embedCompletedAt)
	}

	var chunks []RetrievedChunk
	retrievalMode := RetrievalModeHybrid
	var sanitizedErr *string

	if embedErr != nil || len(plan.ModelGroups) == 0 {
		retrievalMode = RetrievalModeLexicalFallback
		sanitizedErr = SanitizeKnowledgeRetrievalError(embedErr)
		chunks, err = executeLexicalOnlyRetrievalTx(ctx, input.TenantID, input.AIProfileID, plan, query)
		if err != nil {
			return KnowledgeRetrievalResult{}, err
		}
	} else {
		chunks, err = executeHybridRetrievalTx(ctx, input.TenantID, input.AIProfileID, plan, query, vecLiterals, r.minCosineSimilarity())
		if err != nil {
			return KnowledgeRetrievalResult{}, err
		}
	}

	completedAt := date.Now(ctx).UTC()
	return KnowledgeRetrievalResult{
		RetrievalMode:         retrievalMode,
		AlwaysInclude:         nonNilSnippets(plan.AlwaysIncludeSnippets),
		OnDemand:              nonNilChunks(chunks),
		TurnLogChunks:         BuildTurnLogChunks(chunks),
		EmbeddingPromptTokens: embeddingPromptTokens,
		EmbeddingLatencyMS:    embeddingLatencyMS,
		RetrievalLatencyMS:    elapsedMillis(startedAt, completedAt),
		StartedAt:             startedAt,
		CompletedAt:           completedAt,
		SanitizedError:        sanitizedErr,
	}, nil
}

func loadKnowledgeRetrievalPlan(ctx context.Context, tenantID, aiProfileID int64, query string) (retrievalTx1Plan, error) {
	var plan retrievalTx1Plan

	err := (TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		activeCollectionSub := models.KnowledgeCollectionsTable(tenantID).
			Select("id").
			WhereColumn("knowledge_collections.id", "=", "ai_profile_knowledge_collections.collection_id").
			WhereColumn("knowledge_collections.tenant_id", "=", "ai_profile_knowledge_collections.tenant_id").
			WhereEq("is_active", true).
			WhereEq("kind", models.KnowledgeCollectionKindBusinessSnippets)

		bridges, err := model.Query[models.AIProfileKnowledgeCollection]().
			Scope(models.AIProfileKnowledgeCollectionsForProfile(tenantID, aiProfileID)).
			WhereExists(activeCollectionSub).
			WithWhere("collection", func(cq *model.Builder[models.KnowledgeCollection]) *model.Builder[models.KnowledgeCollection] {
				return cq.WhereEq("tenant_id", tenantID).
					WhereEq("is_active", true).
					WhereEq("kind", models.KnowledgeCollectionKindBusinessSnippets)
			}).
			OrderBy("priority").
			OrderBy("id").
			Get(txCtx)
		if err != nil {
			return fmt.Errorf("knowledge retriever: load linked collections: %w", err)
		}

		linked := make([]linkedKnowledgeCollection, 0, len(bridges))
		linkedByID := make(map[int64]linkedKnowledgeCollection, len(bridges))
		collectionIDs := make([]int64, 0, len(bridges))

		for _, bridge := range bridges {
			if bridge.Collection == nil {
				continue
			}
			entry := linkedKnowledgeCollection{
				CollectionID:     bridge.CollectionID,
				CollectionUUID:   bridge.Collection.UUID,
				BridgePriority:   bridge.Priority,
				MaxChunks:        bridge.MaxChunks,
				EmbeddingModelID: cloneInt64Ptr(bridge.Collection.EmbeddingModelID),
			}
			linked = append(linked, entry)
			linkedByID[entry.CollectionID] = entry
			collectionIDs = append(collectionIDs, entry.CollectionID)
		}

		if len(linked) == 0 {
			return nil
		}
		plan.HasActiveLinks = true

		alwaysItems, err := model.Query[models.KnowledgeItem]().
			Scope(models.KnowledgeItemsForTenant(tenantID)).
			WhereIn("collection_id", collectionIDs).
			Scope(models.ActiveKnowledgeItems).
			Scope(models.KnowledgeItemsWithInjectionMode(models.KnowledgeItemInjectionModeAlwaysInclude)).
			OrderBy("priority").
			OrderBy("id").
			Get(txCtx)
		if err != nil {
			return fmt.Errorf("knowledge retriever: load always_include items: %w", err)
		}

		plan.AlwaysIncludeSnippets = buildAlwaysIncludeSnippets(alwaysItems, linkedByID, defaultAlwaysIncludeMaxRunes)

		eligibleColIDs, err := models.KnowledgeItemsTable(tenantID).
			Distinct().
			WhereIn("collection_id", collectionIDs).
			WhereEq("is_active", true).
			WhereEq("injection_mode", models.KnowledgeItemInjectionModeOnDemand).
			WhereEq("index_status", models.KnowledgeItemIndexStatusReady).
			Pluck[int64](txCtx, "collection_id")
		if err != nil {
			return fmt.Errorf("knowledge retriever: probe on_demand availability: %w", err)
		}
		if len(eligibleColIDs) == 0 || query == "" {
			return nil
		}

		eligibleSet := make(map[int64]struct{}, len(eligibleColIDs))
		for _, id := range eligibleColIDs {
			eligibleSet[id] = struct{}{}
		}

		groupIndex := make(map[int64]int)
		distinctModelIDs := make([]int64, 0, len(linked))

		for _, col := range linked {
			if _, ok := eligibleSet[col.CollectionID]; !ok {
				continue
			}

			plan.EligibleCollections = append(plan.EligibleCollections, col)
			plan.EligibleCollectionIDs = append(plan.EligibleCollectionIDs, col.CollectionID)

			if col.EmbeddingModelID == nil || *col.EmbeddingModelID <= 0 {
				plan.NullModelCollections = append(plan.NullModelCollections, col.CollectionID)
				plan.NullModelMaxChunksSum += col.MaxChunks
				continue
			}

			modelID := *col.EmbeddingModelID
			if idx, exists := groupIndex[modelID]; exists {
				plan.ModelGroups[idx].CollectionIDs = append(plan.ModelGroups[idx].CollectionIDs, col.CollectionID)
				plan.ModelGroups[idx].MaxChunksSum += col.MaxChunks
				continue
			}

			groupIndex[modelID] = len(plan.ModelGroups)
			distinctModelIDs = append(distinctModelIDs, modelID)
			plan.ModelGroups = append(plan.ModelGroups, embeddingModelGroup{
				ModelID:       modelID,
				CollectionIDs: []int64{col.CollectionID},
				MaxChunksSum:  col.MaxChunks,
			})
		}

		if len(distinctModelIDs) == 0 {
			return nil
		}

		aiModels, err := model.Query[models.AIModel]().
			Scope(models.AIModelsWithTenantProvider(tenantID)).
			WhereIn("id", distinctModelIDs).
			Get(txCtx)
		if err != nil {
			return fmt.Errorf("knowledge retriever: load embedding models: %w", err)
		}

		modelByID := make(map[int64]models.AIModel, len(aiModels))
		for _, m := range aiModels {
			modelByID[m.ID] = m
		}

		plan.ModelConfigs = make(map[int64]ResolvedEmbeddingConfig, len(distinctModelIDs))
		for _, modelID := range distinctModelIDs {
			m, ok := modelByID[modelID]
			if !ok {
				plan.ModelConfigErr = errors.New("knowledge retriever: embedding model not found")
				break
			}
			cfg, cfgErr := resolveValidatedEmbeddingConfig(m)
			if cfgErr != nil {
				plan.ModelConfigErr = cfgErr
				break
			}
			plan.ModelConfigs[modelID] = cfg
		}

		return nil
	})
	if err != nil {
		return retrievalTx1Plan{}, err
	}

	return plan, nil
}

func resolveValidatedEmbeddingConfig(m models.AIModel) (ResolvedEmbeddingConfig, error) {
	if !m.IsActive {
		return ResolvedEmbeddingConfig{}, errors.New("knowledge retriever: embedding model is inactive")
	}
	if m.ModelKind != models.AIModelKindEmbedding {
		return ResolvedEmbeddingConfig{}, errors.New("knowledge retriever: model is not an embedding model")
	}
	if m.EmbeddingDimensions == nil || !models.IsValidAIModelEmbeddingDimensions(*m.EmbeddingDimensions) {
		return ResolvedEmbeddingConfig{}, ErrInvalidEmbeddingDimensions
	}
	if strings.TrimSpace(m.ModelSlug) == "" {
		return ResolvedEmbeddingConfig{}, errors.New("knowledge retriever: embedding model slug is required")
	}
	if m.Provider == nil || !m.Provider.IsActive {
		return ResolvedEmbeddingConfig{}, errors.New("knowledge retriever: embedding provider is inactive")
	}
	if strings.TrimSpace(m.Provider.BaseURL) == "" {
		return ResolvedEmbeddingConfig{}, errors.New("knowledge retriever: embedding provider base_url is required")
	}

	var extraHeaders map[string]string
	if len(m.Provider.ExtraHeaders.V) > 0 {
		extraHeaders = maps.Clone(m.Provider.ExtraHeaders.V)
	}

	return ResolvedEmbeddingConfig{
		ModelID:             m.ID,
		ModelUUID:           m.UUID,
		ModelName:           m.Name,
		ModelSlug:           strings.TrimSpace(m.ModelSlug),
		EmbeddingDimensions: *m.EmbeddingDimensions,
		TimeoutMS:           cloneIntPtr(m.TimeoutMS),
		ProviderID:          m.Provider.ID,
		ProviderUUID:        m.Provider.UUID,
		ProviderName:        m.Provider.Name,
		Driver:              strings.TrimSpace(m.Provider.Driver),
		BaseURL:             strings.TrimSpace(m.Provider.BaseURL),
		EncryptedAPIKey:     cloneStringPtr(m.Provider.EncryptedAPIKey),
		ExtraHeaders:        extraHeaders,
	}, nil
}

func buildAlwaysIncludeSnippets(
	items []models.KnowledgeItem,
	collectionsByID map[int64]linkedKnowledgeCollection,
	maxRunes int,
) []RetrievedSnippet {
	if len(items) == 0 {
		return []RetrievedSnippet{}
	}

	ordered := slices.Clone(items)
	slices.SortStableFunc(ordered, func(a, b models.KnowledgeItem) int {
		if a.Priority != b.Priority {
			return a.Priority - b.Priority
		}
		aBridge := collectionsByID[a.CollectionID].BridgePriority
		bBridge := collectionsByID[b.CollectionID].BridgePriority
		if aBridge != bBridge {
			return aBridge - bBridge
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})

	snippets := make([]RetrievedSnippet, 0, len(ordered))
	usedRunes := 0
	for _, item := range ordered {
		col, ok := collectionsByID[item.CollectionID]
		if !ok {
			continue
		}

		content := item.Content
		contentRunes := utf8.RuneCountInString(content)
		if usedRunes+contentRunes > maxRunes {
			if len(snippets) == 0 && maxRunes > 0 {
				content = truncateKnowledgeRunes(content, maxRunes)
				contentRunes = utf8.RuneCountInString(content)
			} else {
				break
			}
		}

		usedRunes += contentRunes
		snippets = append(snippets, RetrievedSnippet{
			ItemUUID:       item.UUID,
			CollectionUUID: col.CollectionUUID,
			Title:          item.Title,
			Content:        content,
			Priority:       item.Priority,
			Source:         RetrievalSourceAlwaysInclude,
		})
	}

	return snippets
}

func embedQueryForModel(
	ctx context.Context,
	embedReg *llm.Registry,
	httpClient *http.Client,
	cfg ResolvedEmbeddingConfig,
	query string,
) (string, int, error) {
	apiKey, err := decryptPrimaryProviderAPIKey(ctx, cfg.EncryptedAPIKey)
	if err != nil {
		return "", 0, err
	}

	driver, err := resolvePrimaryDriver(embedReg, cfg.Driver, httpClient)
	if err != nil {
		return "", 0, err
	}

	effectiveTimeoutMS := defaultEmbedTimeoutMS
	if cfg.TimeoutMS != nil && *cfg.TimeoutMS > 0 && *cfg.TimeoutMS < effectiveTimeoutMS {
		effectiveTimeoutMS = *cfg.TimeoutMS
	}

	embedCtx, cancel := context.WithTimeout(ctx, time.Duration(effectiveTimeoutMS)*time.Millisecond)
	resp, callErr := driver.Embed(embedCtx, llm.EmbedRequest{
		BaseURL:            cfg.BaseURL,
		APIKey:             apiKey,
		ExtraHeaders:       maps.Clone(cfg.ExtraHeaders),
		Model:              cfg.ModelSlug,
		Inputs:             []string{query},
		ExpectedDimensions: cfg.EmbeddingDimensions,
		TimeoutMS:          &effectiveTimeoutMS,
	})
	cancel()

	tokens := embeddingUsagePromptTokens(resp.Usage)
	if callErr != nil {
		if ctx.Err() == nil && errors.Is(callErr, context.DeadlineExceeded) {
			return "", tokens, llm.ErrProviderTimeout
		}
		return "", tokens, callErr
	}

	if len(resp.Vectors) != 1 {
		return "", tokens, fmt.Errorf("%w: expected 1 embedding vector, got %d", llm.ErrProviderInvalidResponse, len(resp.Vectors))
	}

	vecLit, err := FormatPgVectorLiteral(resp.Vectors[0], cfg.EmbeddingDimensions)
	if err != nil {
		return "", tokens, err
	}

	return vecLit, tokens, nil
}

func embeddingUsagePromptTokens(usage llm.TokenUsage) int {
	if usage.PromptTokens > 0 {
		return usage.PromptTokens
	}
	if usage.TotalTokens > 0 {
		return usage.TotalTokens
	}
	return 0
}

func executeHybridRetrievalTx(
	ctx context.Context,
	tenantID, aiProfileID int64,
	plan retrievalTx1Plan,
	query string,
	vecLiterals map[int64]string,
	minCosineSimilarity float64,
) ([]RetrievedChunk, error) {
	var candidates []retrievedChunkRow

	err := (TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		for _, group := range plan.ModelGroups {
			cfg := plan.ModelConfigs[group.ModelID]
			vecLit := vecLiterals[group.ModelID]
			candidateLimit := max(100, group.MaxChunksSum*4)

			rows, err := queryHybridGroupCandidates(
				txCtx,
				tenantID,
				aiProfileID,
				group.CollectionIDs,
				group.ModelID,
				cfg.ModelSlug,
				query,
				vecLit,
				minCosineSimilarity,
				candidateLimit,
			)
			if err != nil {
				return err
			}
			candidates = append(candidates, rows...)
		}

		if len(plan.NullModelCollections) > 0 {
			candidateLimit := max(100, plan.NullModelMaxChunksSum*4)
			rows, err := queryRRFLexicalCandidates(
				txCtx,
				tenantID,
				aiProfileID,
				plan.NullModelCollections,
				query,
				candidateLimit,
			)
			if err != nil {
				return err
			}
			candidates = append(candidates, rows...)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return selectBoundedChunks(candidates, defaultOnDemandMaxRunes), nil
}

func executeLexicalOnlyRetrievalTx(
	ctx context.Context,
	tenantID, aiProfileID int64,
	plan retrievalTx1Plan,
	query string,
) ([]RetrievedChunk, error) {
	var candidates []retrievedChunkRow

	totalMaxChunks := plan.NullModelMaxChunksSum
	for _, g := range plan.ModelGroups {
		totalMaxChunks += g.MaxChunksSum
	}
	candidateLimit := max(100, totalMaxChunks*4)

	err := (TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		rows, err := db.Table("knowledge_chunks AS kc").
			Select(
				"kc.id as chunk_id",
				"kc.uuid as chunk_uuid",
				"i.uuid as item_uuid",
				"c.id as collection_id",
				"c.uuid as collection_uuid",
				"kc.chunk_index",
				"i.title",
				"kc.content",
				"i.priority",
				"pkc.max_chunks",
			).
			SelectRaw("FALSE as has_vec").
			SelectRaw("TRUE as has_lex").
			SelectRaw("ts_rank_cd(kc.tsv, plainto_tsquery('spanish', ?))::double precision as score", query).
			JoinOn("knowledge_items AS i", func(q *db.Query) *db.Query {
				return q.WhereColumn("i.id", "=", "kc.item_id").
					WhereColumn("i.tenant_id", "=", "kc.tenant_id")
			}).
			JoinOn("knowledge_collections AS c", func(q *db.Query) *db.Query {
				return q.WhereColumn("c.id", "=", "i.collection_id").
					WhereColumn("c.tenant_id", "=", "i.tenant_id")
			}).
			JoinOn("ai_profile_knowledge_collections AS pkc", func(q *db.Query) *db.Query {
				return q.WhereColumn("pkc.collection_id", "=", "c.id").
					WhereColumn("pkc.tenant_id", "=", "c.tenant_id")
			}).
			WhereEq("kc.tenant_id", tenantID).
			WhereEq("pkc.ai_profile_id", aiProfileID).
			WhereIn("c.id", plan.EligibleCollectionIDs).
			WhereEq("c.is_active", true).
			WhereEq("c.kind", models.KnowledgeCollectionKindBusinessSnippets).
			WhereEq("i.is_active", true).
			WhereEq("i.injection_mode", models.KnowledgeItemInjectionModeOnDemand).
			WhereEq("i.index_status", models.KnowledgeItemIndexStatusReady).
			WhereRaw("kc.tsv @@ plainto_tsquery('spanish', ?)", query).
			OrderByRaw("score DESC, i.priority ASC, kc.id ASC").
			Limit(candidateLimit).
			Get[retrievedChunkRow](txCtx)
		if err != nil {
			return fmt.Errorf("knowledge retriever: lexical fallback query: %w", err)
		}
		candidates = rows
		return nil
	})
	if err != nil {
		return nil, err
	}

	return selectBoundedChunks(candidates, defaultOnDemandMaxRunes), nil
}

func queryHybridGroupCandidates(
	ctx context.Context,
	tenantID, aiProfileID int64,
	collectionIDs []int64,
	embeddingModelID int64,
	embeddingModelSlug string,
	query string,
	vecLiteral string,
	minCosineSimilarity float64,
	candidateLimit int,
) ([]retrievedChunkRow, error) {
	const hybridSQL = `
		WITH vec_candidates AS (
			SELECT
				kc.id AS chunk_id,
				kc.uuid AS chunk_uuid,
				kc.chunk_index,
				kc.content,
				i.uuid AS item_uuid,
				i.title AS title,
				i.priority AS priority,
				c.id AS collection_id,
				c.uuid AS collection_uuid,
				pkc.max_chunks,
				ROW_NUMBER() OVER (
					ORDER BY (kc.embedding <=> ?::vector) ASC, i.priority ASC, kc.id ASC
				) AS rank_vec
			FROM knowledge_chunks kc
			INNER JOIN knowledge_items i
				ON i.id = kc.item_id
				AND i.tenant_id = kc.tenant_id
			INNER JOIN knowledge_collections c
				ON c.id = i.collection_id
				AND c.tenant_id = i.tenant_id
			INNER JOIN ai_profile_knowledge_collections pkc
				ON pkc.collection_id = c.id
				AND pkc.tenant_id = c.tenant_id
			WHERE kc.tenant_id = ?
				AND pkc.ai_profile_id = ?
				AND c.id IN (?)
				AND c.is_active = TRUE
				AND c.kind = ?
				AND c.embedding_model_id = ?
				AND kc.embedding_model = ?
				AND i.is_active = TRUE
				AND i.injection_mode = ?
				AND i.index_status = ?
				AND (1.0 - (kc.embedding <=> ?::vector)) >= ?
			ORDER BY (kc.embedding <=> ?::vector) ASC, i.priority ASC, kc.id ASC
			LIMIT ?
		),
		lex_candidates AS (
			SELECT
				kc.id AS chunk_id,
				kc.uuid AS chunk_uuid,
				kc.chunk_index,
				kc.content,
				i.uuid AS item_uuid,
				i.title AS title,
				i.priority AS priority,
				c.id AS collection_id,
				c.uuid AS collection_uuid,
				pkc.max_chunks,
				ROW_NUMBER() OVER (
					ORDER BY ts_rank_cd(kc.tsv, plainto_tsquery('spanish', ?)) DESC, i.priority ASC, kc.id ASC
				) AS rank_lex
			FROM knowledge_chunks kc
			INNER JOIN knowledge_items i
				ON i.id = kc.item_id
				AND i.tenant_id = kc.tenant_id
			INNER JOIN knowledge_collections c
				ON c.id = i.collection_id
				AND c.tenant_id = i.tenant_id
			INNER JOIN ai_profile_knowledge_collections pkc
				ON pkc.collection_id = c.id
				AND pkc.tenant_id = c.tenant_id
			WHERE kc.tenant_id = ?
				AND pkc.ai_profile_id = ?
				AND c.id IN (?)
				AND c.is_active = TRUE
				AND c.kind = ?
				AND i.is_active = TRUE
				AND i.injection_mode = ?
				AND i.index_status = ?
				AND kc.tsv @@ plainto_tsquery('spanish', ?)
			ORDER BY ts_rank_cd(kc.tsv, plainto_tsquery('spanish', ?)) DESC, i.priority ASC, kc.id ASC
			LIMIT ?
		),
		fused AS (
			SELECT
				COALESCE(v.chunk_id, l.chunk_id) AS chunk_id,
				COALESCE(v.chunk_uuid, l.chunk_uuid) AS chunk_uuid,
				COALESCE(v.item_uuid, l.item_uuid) AS item_uuid,
				COALESCE(v.collection_id, l.collection_id) AS collection_id,
				COALESCE(v.collection_uuid, l.collection_uuid) AS collection_uuid,
				COALESCE(v.chunk_index, l.chunk_index) AS chunk_index,
				COALESCE(v.title, l.title) AS title,
				COALESCE(v.content, l.content) AS content,
				COALESCE(v.priority, l.priority) AS priority,
				COALESCE(v.max_chunks, l.max_chunks) AS max_chunks,
				(v.chunk_id IS NOT NULL) AS has_vec,
				(l.chunk_id IS NOT NULL) AS has_lex,
				(COALESCE(1.0 / (? + v.rank_vec), 0) + COALESCE(1.0 / (? + l.rank_lex), 0))::double precision AS score
			FROM vec_candidates v
			FULL OUTER JOIN lex_candidates l
				ON v.chunk_id = l.chunk_id
		)
		SELECT
			chunk_id,
			chunk_uuid,
			item_uuid,
			collection_id,
			collection_uuid,
			chunk_index,
			title,
			content,
			priority,
			max_chunks,
			has_vec,
			has_lex,
			score
		FROM fused
		ORDER BY score DESC, priority ASC, chunk_id ASC
	`

	rows, err := db.Select[retrievedChunkRow](
		ctx,
		hybridSQL,
		// vec_candidates
		vecLiteral,
		tenantID,
		aiProfileID,
		db.In(collectionIDs),
		models.KnowledgeCollectionKindBusinessSnippets,
		embeddingModelID,
		embeddingModelSlug,
		models.KnowledgeItemInjectionModeOnDemand,
		models.KnowledgeItemIndexStatusReady,
		vecLiteral,
		minCosineSimilarity,
		vecLiteral,
		candidateLimit,
		// lex_candidates
		query,
		tenantID,
		aiProfileID,
		db.In(collectionIDs),
		models.KnowledgeCollectionKindBusinessSnippets,
		models.KnowledgeItemInjectionModeOnDemand,
		models.KnowledgeItemIndexStatusReady,
		query,
		query,
		candidateLimit,
		// fused
		defaultRRFRankConstant,
		defaultRRFRankConstant,
	)
	if err != nil {
		return nil, fmt.Errorf("knowledge retriever: hybrid query: %w", err)
	}

	return rows, nil
}

func queryRRFLexicalCandidates(
	ctx context.Context,
	tenantID, aiProfileID int64,
	collectionIDs []int64,
	query string,
	candidateLimit int,
) ([]retrievedChunkRow, error) {
	const rrfLexSQL = `
		WITH lex_candidates AS (
			SELECT
				kc.id AS chunk_id,
				kc.uuid AS chunk_uuid,
				kc.chunk_index,
				kc.content,
				i.uuid AS item_uuid,
				i.title AS title,
				i.priority AS priority,
				c.id AS collection_id,
				c.uuid AS collection_uuid,
				pkc.max_chunks,
				ROW_NUMBER() OVER (
					ORDER BY ts_rank_cd(kc.tsv, plainto_tsquery('spanish', ?)) DESC, i.priority ASC, kc.id ASC
				) AS rank_lex
			FROM knowledge_chunks kc
			INNER JOIN knowledge_items i
				ON i.id = kc.item_id
				AND i.tenant_id = kc.tenant_id
			INNER JOIN knowledge_collections c
				ON c.id = i.collection_id
				AND c.tenant_id = i.tenant_id
			INNER JOIN ai_profile_knowledge_collections pkc
				ON pkc.collection_id = c.id
				AND pkc.tenant_id = c.tenant_id
			WHERE kc.tenant_id = ?
				AND pkc.ai_profile_id = ?
				AND c.id IN (?)
				AND c.is_active = TRUE
				AND c.kind = ?
				AND i.is_active = TRUE
				AND i.injection_mode = ?
				AND i.index_status = ?
				AND kc.tsv @@ plainto_tsquery('spanish', ?)
			ORDER BY ts_rank_cd(kc.tsv, plainto_tsquery('spanish', ?)) DESC, i.priority ASC, kc.id ASC
			LIMIT ?
		)
		SELECT
			chunk_id,
			chunk_uuid,
			item_uuid,
			collection_id,
			collection_uuid,
			chunk_index,
			title,
			content,
			priority,
			max_chunks,
			FALSE AS has_vec,
			TRUE AS has_lex,
			(1.0 / (? + rank_lex))::double precision AS score
		FROM lex_candidates
		ORDER BY score DESC, priority ASC, chunk_id ASC
	`

	rows, err := db.Select[retrievedChunkRow](
		ctx,
		rrfLexSQL,
		query,
		tenantID,
		aiProfileID,
		db.In(collectionIDs),
		models.KnowledgeCollectionKindBusinessSnippets,
		models.KnowledgeItemInjectionModeOnDemand,
		models.KnowledgeItemIndexStatusReady,
		query,
		query,
		candidateLimit,
		defaultRRFRankConstant,
	)
	if err != nil {
		return nil, fmt.Errorf("knowledge retriever: lexical RRF query: %w", err)
	}

	return rows, nil
}

func selectBoundedChunks(candidates []retrievedChunkRow, maxRunes int) []RetrievedChunk {
	if len(candidates) == 0 {
		return []RetrievedChunk{}
	}

	ordered := slices.Clone(candidates)
	slices.SortStableFunc(ordered, func(a, b retrievedChunkRow) int {
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		if a.Priority != b.Priority {
			return a.Priority - b.Priority
		}
		if a.ChunkID < b.ChunkID {
			return -1
		}
		if a.ChunkID > b.ChunkID {
			return 1
		}
		return 0
	})

	selected := make([]RetrievedChunk, 0, len(ordered))
	perCollectionCount := make(map[int64]int)
	usedRunes := 0

	for _, row := range ordered {
		if row.MaxChunks > 0 && perCollectionCount[row.CollectionID] >= row.MaxChunks {
			continue
		}

		content := row.Content
		contentRunes := utf8.RuneCountInString(content)
		if usedRunes+contentRunes > maxRunes {
			if len(selected) == 0 && maxRunes > 0 {
				content = truncateKnowledgeRunes(content, maxRunes)
				contentRunes = utf8.RuneCountInString(content)
			} else {
				break
			}
		}

		source := RetrievalSourceLexical
		switch {
		case row.HasVec && row.HasLex:
			source = RetrievalSourceHybrid
		case row.HasVec:
			source = RetrievalSourceVector
		}

		perCollectionCount[row.CollectionID]++
		usedRunes += contentRunes
		selected = append(selected, RetrievedChunk{
			ChunkUUID:      row.ChunkUUID,
			ItemUUID:       row.ItemUUID,
			CollectionUUID: row.CollectionUUID,
			ChunkIndex:     row.ChunkIndex,
			Title:          row.Title,
			Content:        content,
			Priority:       row.Priority,
			Score:          row.Score,
			Source:         source,
		})
	}

	return selected
}

func truncateKnowledgeRunes(raw string, maxRunes int) string {
	if maxRunes <= 0 || raw == "" {
		return ""
	}
	if utf8.RuneCountInString(raw) <= maxRunes {
		return raw
	}
	runes := []rune(raw)
	return strings.TrimSpace(string(runes[:maxRunes]))
}

func elapsedMillis(startedAt, completedAt time.Time) int {
	return int(max(int64(0), completedAt.Sub(startedAt).Milliseconds()))
}

func nonNilSnippets(snippets []RetrievedSnippet) []RetrievedSnippet {
	if snippets == nil {
		return []RetrievedSnippet{}
	}
	return snippets
}

func nonNilChunks(chunks []RetrievedChunk) []RetrievedChunk {
	if chunks == nil {
		return []RetrievedChunk{}
	}
	return chunks
}

// IsValidRetrievalMode reports whether mode is one of none, always_only,
// hybrid, or lexical_fallback.
func IsValidRetrievalMode(mode string) bool {
	return models.IsValidAITurnLogRetrievalMode(mode)
}

// BuildTurnLogChunks projects RetrievedChunk slices into compact TurnLogRetrievedChunk entries.
func BuildTurnLogChunks(chunks []RetrievedChunk) []TurnLogRetrievedChunk {
	out := make([]TurnLogRetrievedChunk, 0, len(chunks))
	for _, chunk := range chunks {
		out = append(out, chunk.ToTurnLogChunk())
	}

	return out
}

// ConcatCoalescedRetrievalQuery joins non-empty coalesced inbound messages and
// bounds the resulting query to maxRunes (defaulting to DefaultMaxRetrievalQueryRunes).
func ConcatCoalescedRetrievalQuery(messages []string, maxRunes int) string {
	parts := make([]string, 0, len(messages))
	for _, msg := range messages {
		if trimmed := normalizeKnowledgeRetrievalWhitespace(msg); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	if len(parts) == 0 {
		return ""
	}

	return NormalizeKnowledgeRetrievalQuery(strings.Join(parts, "\n"), maxRunes)
}

// NormalizeKnowledgeRetrievalQuery strips control noise, trims surrounding
// whitespace, and truncates safely to maxRunes on UTF-8 rune boundaries.
func NormalizeKnowledgeRetrievalQuery(query string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = DefaultMaxRetrievalQueryRunes
	}

	normalized := normalizeKnowledgeRetrievalWhitespace(query)
	if normalized == "" {
		return ""
	}

	if utf8.RuneCountInString(normalized) <= maxRunes {
		return normalized
	}

	runes := []rune(normalized)
	return strings.TrimSpace(string(runes[:maxRunes]))
}

func normalizeKnowledgeRetrievalWhitespace(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")

	return strings.TrimSpace(cleaned)
}

// ValidateEmbeddingVector checks expectedDimensions, element finiteness, and
// nonzero Euclidean norm for an embedding vector.
func ValidateEmbeddingVector(vec []float32, expectedDimensions int) error {
	if expectedDimensions < models.AIModelMinEmbeddingDimensions || expectedDimensions > models.AIModelMaxEmbeddingDimensions {
		return fmt.Errorf(
			"%w: expected dimensions %d out of range [%d, %d]",
			ErrInvalidEmbeddingDimensions,
			expectedDimensions,
			models.AIModelMinEmbeddingDimensions,
			models.AIModelMaxEmbeddingDimensions,
		)
	}
	if len(vec) != expectedDimensions {
		return fmt.Errorf("%w: got %d, want %d", ErrInvalidEmbeddingDimensions, len(vec), expectedDimensions)
	}

	var normSq float64
	for i, component := range vec {
		f := float64(component)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("%w: index %d", ErrNonFiniteEmbeddingVector, i)
		}
		normSq += f * f
	}
	if normSq <= 0 || math.IsNaN(normSq) || math.IsInf(normSq, 0) {
		return ErrZeroNormEmbeddingVector
	}

	return nil
}

// FormatPgVectorLiteral validates dimensions, finiteness, and nonzero norm for
// vec before producing a pgvector text literal ("[v0,v1,...]") suitable for
// bound SQL ?::vector parameters rather than SQL string interpolation.
func FormatPgVectorLiteral(vec []float32, expectedDimensions int) (string, error) {
	if err := ValidateEmbeddingVector(vec, expectedDimensions); err != nil {
		return "", err
	}

	var b strings.Builder
	b.Grow(len(vec)*10 + 2)
	b.WriteByte('[')
	for i, component := range vec {
		if i > 0 {
			b.WriteByte(',')
		}
		if component == 0 {
			component = 0
		}
		b.WriteString(strconv.FormatFloat(float64(component), 'g', -1, 32))
	}
	b.WriteByte(']')

	return b.String(), nil
}

// SanitizeKnowledgeRetrievalError converts raw embedding/retrieval failures
// into a redacted, bounded diagnostic string safe for internal turn telemetry.
func SanitizeKnowledgeRetrievalError(err error) *string {
	if err == nil {
		return nil
	}

	var msg string
	switch {
	case errors.Is(err, crypt.ErrMissingKey):
		msg = "knowledge retriever: application encryption key is missing"
	case errors.Is(err, crypt.ErrInvalidMAC):
		msg = "knowledge retriever: embedding provider credentials failed MAC verification"
	case errors.Is(err, crypt.ErrInvalidPayload):
		msg = "knowledge retriever: embedding provider credentials payload is invalid"
	case errors.Is(err, crypt.ErrDecrypt):
		msg = "knowledge retriever: embedding provider credentials could not be decrypted"
	case errors.Is(err, llm.ErrUnknownDriver):
		msg = "knowledge retriever: unsupported embedding provider driver"
	case errors.Is(err, llm.ErrDisallowedDestination):
		msg = "knowledge retriever: embedding provider destination disallowed"
	case errors.Is(err, llm.ErrInvalidRequest):
		msg = "knowledge retriever: invalid embedding request"
	case errors.Is(err, llm.ErrProviderTimeout), errors.Is(err, context.DeadlineExceeded):
		msg = "knowledge retriever: embedding provider timed out"
	case errors.Is(err, llm.ErrProviderAuth):
		msg = "knowledge retriever: embedding provider authentication failed"
	case errors.Is(err, llm.ErrProviderRateLimited):
		msg = "knowledge retriever: embedding provider rate limit exceeded"
	case errors.Is(err, llm.ErrProviderUpstream):
		msg = "knowledge retriever: embedding provider upstream error"
	case errors.Is(err, llm.ErrProviderRejected):
		msg = "knowledge retriever: embedding provider rejected request"
	case errors.Is(err, llm.ErrProviderInvalidJSON):
		msg = "knowledge retriever: embedding provider returned invalid JSON"
	case errors.Is(err, llm.ErrProviderInvalidResponse):
		msg = "knowledge retriever: embedding provider returned invalid response"
	case errors.Is(err, llm.ErrProviderResponseTooLarge):
		msg = "knowledge retriever: embedding provider response exceeded size limit"
	case errors.Is(err, llm.ErrProviderTransport):
		msg = "knowledge retriever: embedding provider transport failed"
	case errors.Is(err, context.Canceled):
		msg = "knowledge retriever: request canceled"
	default:
		msg = err.Error()
	}

	return models.SanitizeAITurnLogError(msg)
}
