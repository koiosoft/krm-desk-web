package feature_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	_ "unsafe" // required for go:linkname hook into app/jobs.overrideKnowledgeRetr

	"go.laravel.com/broadcasttest"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/jobs"
	"app/llm"
	"app/models"
	"app/services"
	"app/ws"
)

//go:linkname int007OverrideKnowledgeRetr app/jobs.overrideKnowledgeRetr
var int007OverrideKnowledgeRetr services.KnowledgeRetriever

type spyKnowledgeRetriever struct {
	inner  services.KnowledgeRetriever
	mu     sync.Mutex
	calls  int
	inputs []services.KnowledgeRetrievalInput
}

func (s *spyKnowledgeRetriever) Retrieve(ctx context.Context, input services.KnowledgeRetrievalInput) (services.KnowledgeRetrievalResult, error) {
	s.mu.Lock()
	s.calls++
	s.inputs = append(s.inputs, input)
	s.mu.Unlock()
	return s.inner.Retrieve(ctx, input)
}

func (s *spyKnowledgeRetriever) snapshot() (int, []services.KnowledgeRetrievalInput) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]services.KnowledgeRetrievalInput, len(s.inputs))
	copy(cp, s.inputs)
	return s.calls, cp
}

func installKnowledgeRetrieverHook(t *testing.T, r services.KnowledgeRetriever) {
	t.Helper()
	prev := int007OverrideKnowledgeRetr
	int007OverrideKnowledgeRetr = r
	t.Cleanup(func() {
		int007OverrideKnowledgeRetr = prev
	})
}

func installUnifiedKnowledgePipelineServers(
	t *testing.T,
	primaryHandler http.HandlerFunc,
	decisionHandler http.HandlerFunc,
	embedHandler http.HandlerFunc,
) (primaryBaseURL, decisionBaseURL, embedBaseURL string, httpClient *http.Client) {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/primary/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if primaryHandler == nil {
			http.Error(w, "unexpected primary call", http.StatusInternalServerError)
			return
		}
		primaryHandler(w, r)
	})
	mux.HandleFunc("/embed/v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		if embedHandler == nil {
			http.Error(w, "unexpected embedding call", http.StatusInternalServerError)
			return
		}
		embedHandler(w, r)
	})

	tlsSrv := httptest.NewTLSServer(mux)
	t.Cleanup(tlsSrv.Close)

	if decisionHandler == nil {
		decisionHandler = func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "unexpected decision call", http.StatusInternalServerError)
		}
	}
	decisionSrv := httptest.NewServer(decisionHandler)
	t.Cleanup(decisionSrv.Close)

	reg := llm.NewRegistry()
	if err := reg.RegisterFactory(models.AIProviderDriverOpenAICompatible, func(c *http.Client) llm.LLMDriver {
		return llm.NewOpenAICompatibleDriver(c, llm.WithDestinationOptions(
			llm.WithTestServerURL(tlsSrv.URL),
			llm.WithTestServerURL(decisionSrv.URL),
		))
	}); err != nil {
		t.Fatalf("reg.RegisterFactory: %v", err)
	}

	prevReg := int005OverrideLLMRegistry
	prevClient := int006OverrideLLMClient
	int005OverrideLLMRegistry = reg
	int006OverrideLLMClient = tlsSrv.Client()
	t.Cleanup(func() {
		int005OverrideLLMRegistry = prevReg
		int006OverrideLLMClient = prevClient
	})

	return tlsSrv.URL + "/primary/v1", decisionSrv.URL + "/v1", tlsSrv.URL + "/embed/v1", tlsSrv.Client()
}

func seedKnowledgeForPipelineFixture(
	t *testing.T,
	ctx context.Context,
	fix aiPipelineFixture,
	embedBaseURL string,
	embedTimeoutMS int,
) (embedModel models.AIModel, alwaysItem models.KnowledgeItem, onDemandItem models.KnowledgeItem, col models.KnowledgeCollection) {
	t.Helper()

	encEmbedKey, err := crypt.EncryptString(ctx, "sk-embed-pipeline-secret")
	if err != nil {
		t.Fatalf("encrypt embed key: %v", err)
	}

	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
		embedProv := models.AIProvider{
			TenantID:        fix.tenantID,
			Name:            "Embed Provider",
			Driver:          models.AIProviderDriverOpenAICompatible,
			BaseURL:         embedBaseURL,
			EncryptedAPIKey: &encEmbedKey,
			IsActive:        true,
		}
		if err := model.Create(txCtx, &embedProv); err != nil {
			return err
		}

		dims := models.KnowledgeChunkEmbeddingDimensions
		embedModel = models.AIModel{
			TenantID:            fix.tenantID,
			AIProviderID:        embedProv.ID,
			Name:                "Embed 3 Small",
			ModelSlug:           "openai/text-embedding-3-small",
			ModelKind:           models.AIModelKindEmbedding,
			EmbeddingDimensions: &dims,
			CreditTier:          models.AIModelCreditTier1x,
			TimeoutMS:           &embedTimeoutMS,
			IsActive:            true,
		}
		if err := model.Create(txCtx, &embedModel); err != nil {
			return err
		}

		col = models.KnowledgeCollection{
			TenantID:         fix.tenantID,
			Name:             "KOIOSOFT Facts",
			Slug:             "koiosoft-facts",
			Kind:             models.KnowledgeCollectionKindBusinessSnippets,
			Visibility:       models.KnowledgeCollectionVisibilityAIOnly,
			EmbeddingModelID: &embedModel.ID,
			IsActive:         true,
		}
		if err := model.Create(txCtx, &col); err != nil {
			return err
		}

		if err := model.Create(txCtx, &models.AIProfileKnowledgeCollection{
			TenantID:     fix.tenantID,
			AIProfileID:  fix.profile.ID,
			CollectionID: col.ID,
			Priority:     10,
			MaxChunks:    4,
		}); err != nil {
			return err
		}

		alwaysTitle := "Identidad KOIOSOFT"
		alwaysContent := "KOIOSOFT ofrece diagnóstico técnico gratuito de 15 minutos."
		alwaysItem = models.KnowledgeItem{
			TenantID:      fix.tenantID,
			CollectionID:  col.ID,
			Slug:          "identidad-koiosoft",
			Title:         alwaysTitle,
			Content:       alwaysContent,
			InjectionMode: models.KnowledgeItemInjectionModeAlwaysInclude,
			Priority:      10,
			ContentHash:   services.ComputeKnowledgeContentHash(alwaysTitle, alwaysContent, models.KnowledgeItemInjectionModeAlwaysInclude),
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &alwaysItem); err != nil {
			return err
		}

		odTitle := "Caso de Éxito Farma24"
		odContent := "Farma24 es una plataforma B2B de distribución drogueril desarrollada con NestJS, Supabase y Angular."
		onDemandItem = models.KnowledgeItem{
			TenantID:      fix.tenantID,
			CollectionID:  col.ID,
			Slug:          "caso-farma24",
			Title:         odTitle,
			Content:       odContent,
			InjectionMode: models.KnowledgeItemInjectionModeOnDemand,
			Priority:      20,
			ContentHash:   services.ComputeKnowledgeContentHash(odTitle, odContent, models.KnowledgeItemInjectionModeOnDemand),
			IndexStatus:   models.KnowledgeItemIndexStatusReady,
			IsActive:      true,
		}
		if err := model.Create(txCtx, &onDemandItem); err != nil {
			return err
		}

		if _, err := models.IndexKnowledgeChunk(txCtx, models.KnowledgeChunkIndexInput{
			TenantID:       fix.tenantID,
			ItemID:         onDemandItem.ID,
			ChunkIndex:     0,
			Content:        odContent,
			Embedding:      makeRetrievalUnitVec(0),
			EmbeddingModel: embedModel.ModelSlug,
		}); err != nil {
			return err
		}

		return nil
	}); err != nil {
		t.Fatalf("seed knowledge for pipeline fixture: %v", err)
	}

	return embedModel, alwaysItem, onDemandItem, col
}

func TestAIKnowledgePipelineProceedPreTurnExitsAndJEVRetry(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 21, 0, 0, 0, time.UTC)

	t.Run("every specified Pre-Turn exit incurs zero retrieval calls and zero embedding tokens", func(t *testing.T) {
		runPreTurnExitCase := func(t *testing.T, name string, configure func(t *testing.T, ctx context.Context, fix *aiPipelineFixture), wantErrSubstr string, expectLog bool, wantOutcome string) {
			t.Helper()

			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			var embedCalls atomic.Int32
			primaryURL, decisionURL, embedURL, _ := installUnifiedKnowledgePipelineServers(
				t,
				nil,
				nil,
				func(w http.ResponseWriter, r *http.Request) {
					embedCalls.Add(1)
					http.Error(w, "unexpected", http.StatusInternalServerError)
				},
			)

			spy := &spyKnowledgeRetriever{
				inner: services.NewPostgresHybridKnowledgeRetriever(),
			}
			installKnowledgeRetrieverHook(t, spy)

			opts := aiPipelineFixtureOpts{
				slug:            "preturn-" + name,
				primaryBaseURL:  primaryURL,
				decisionBaseURL: decisionURL,
			}
			if name == "handoff_human" || name == "ask_text" || name == "wait_attachment" {
				opts.withAttachment = true
			}
			if name == "handoff_human" {
				opts.mediaPolicy = models.AIProfileMediaPolicyHandoffHuman
			} else if name == "ask_text" {
				opts.mediaPolicy = models.AIProfileMediaPolicyAskText
			} else if name == "wait_attachment" {
				opts.mediaPolicy = models.AIProfileMediaPolicyAnalyzeWithAI
				opts.supportsVision = true
			}

			fix := seedAIPipelineFixture(t, ctx, t0, opts)
			seedKnowledgeForPipelineFixture(t, ctx, fix, embedURL, 5000)

			if configure != nil {
				configure(t, ctx, &fix)
			}

			_ = queuetest.New(client)
			_ = broadcasttest.New(client)

			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)

			if wantErrSubstr != "" {
				if err == nil || !strings.Contains(err.Error(), wantErrSubstr) {
					t.Fatalf("%s: expected error containing %q, got %v", name, wantErrSubstr, err)
				}
			} else if err != nil {
				t.Fatalf("%s: unexpected Handle error: %v", name, err)
			}

			calls, _ := spy.snapshot()
			if calls != 0 || embedCalls.Load() != 0 {
				t.Fatalf("%s: expected 0 retrieval calls and 0 embed HTTP calls, got retriever=%d embed=%d",
					name, calls, embedCalls.Load())
			}

			_, _, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if !expectLog {
				if len(logs) != 0 {
					t.Fatalf("%s: expected 0 turn logs, got %d", name, len(logs))
				}
				return
			}

			if len(logs) != 1 {
				t.Fatalf("%s: expected 1 turn log, got %d", name, len(logs))
			}
			entry := logs[0]
			if entry.Outcome != wantOutcome {
				t.Fatalf("%s: turn log outcome = %q, want %q", name, entry.Outcome, wantOutcome)
			}
			if entry.EmbeddingPromptTokens != 0 || entry.EmbeddingLatencyMS != 0 || entry.RetrievalLatencyMS != 0 || entry.RetrievalMode != nil {
				t.Fatalf("%s: expected zero embedding/retrieval telemetry, got %+v", name, entry)
			}
		}

		t.Run("DecisionNoop stale trigger absorbed", func(t *testing.T) {
			runPreTurnExitCase(t, "noop", func(t *testing.T, ctx context.Context, fix *aiPipelineFixture) {
				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					newer := models.Message{
						TenantID:       fix.tenantID,
						UUID:           fix.triggerMessage.UUID[:len(fix.triggerMessage.UUID)-1] + "f",
						ConversationID: fix.conversation.ID,
						Direction:      models.MessageDirectionInbound,
						SenderType:     models.MessageSenderTypeContact,
						Body:           "Newer message",
						DeliveryStatus: models.MessageDeliveryStatusSent,
						CreatedAt:      t0.Add(time.Second),
						UpdatedAt:      t0.Add(time.Second),
					}
					return model.Create(txCtx, &newer)
				}); err != nil {
					t.Fatalf("insert newer inbound msg: %v", err)
				}
			}, "", false, "")
		})

		t.Run("DecisionSkipped ai_paused", func(t *testing.T) {
			runPreTurnExitCase(t, "skipped", func(t *testing.T, ctx context.Context, fix *aiPipelineFixture) {
				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					return model.Update(txCtx, &fix.conversation, db.Values{"ai_paused": true})
				}); err != nil {
					t.Fatalf("pause ai: %v", err)
				}
			}, "", true, models.AITurnLogOutcomeSkippedPreturn)
		})

		t.Run("DecisionWaitAttachment releases without embeddings", func(t *testing.T) {
			runPreTurnExitCase(t, "wait_attachment", func(t *testing.T, ctx context.Context, fix *aiPipelineFixture) {
				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					return model.Update(txCtx, fix.attachment, db.Values{"status": models.AttachmentStatusPending})
				}); err != nil {
					t.Fatalf("set attachment pending: %v", err)
				}
			}, "released", false, "")
		})

		t.Run("DecisionHandoffHuman zero embeddings", func(t *testing.T) {
			runPreTurnExitCase(t, "handoff_human", nil, "", true, models.AITurnLogOutcomeHandoffHuman)
		})

		t.Run("DecisionAskText zero embeddings", func(t *testing.T) {
			runPreTurnExitCase(t, "ask_text", nil, "", true, models.AITurnLogOutcomeAskText)
		})
	})

	t.Run("DecisionProceed retrieves once, forwards reference data to generation, JEV RETRY skips repeat embeddings, and logs exact telemetry", func(t *testing.T) {
		client, _ := newAIPipelineTestClient(t, nil)
		client.TravelTo(t0)
		ctx := client.Context()

		var (
			mu            sync.Mutex
			primaryBodies []string
			primaryCalls  atomic.Int32
			decisionCalls atomic.Int32
			embedCalls    atomic.Int32
		)

		primaryURL, decisionURL, embedURL, _ := installUnifiedKnowledgePipelineServers(
			t,
			func(w http.ResponseWriter, r *http.Request) {
				n := primaryCalls.Add(1)
				raw, _ := io.ReadAll(r.Body)
				mu.Lock()
				primaryBodies = append(primaryBodies, string(raw))
				mu.Unlock()
				if n == 1 {
					writeOpenAIChatSuccess(w, "openai/gpt-4o", "Respuesta inicial incompleta.", 100, 40)
					return
				}
				writeOpenAIChatSuccess(w, "openai/gpt-4o", "Farma24 es una plataforma B2B desarrollada por KOIOSOFT. Ofrecemos diagnóstico técnico gratuito de 15 minutos.", 120, 50)
			},
			func(w http.ResponseWriter, r *http.Request) {
				n := decisionCalls.Add(1)
				if n == 1 {
					writeOpenAIChatSuccess(w, "openai/gpt-4o-mini", `{"verdict":"RETRY","reason":"Falta detalle","retry_feedback":"Menciona Farma24 y el diagnóstico gratuito."}`, 30, 10)
					return
				}
				writeOpenAIChatSuccess(w, "openai/gpt-4o-mini", `{"verdict":"APPROVE","reason":"Exacto y verificado"}`, 35, 12)
			},
			func(w http.ResponseWriter, r *http.Request) {
				embedCalls.Add(1)
				var body struct {
					Model string   `json:"model"`
					Input []string `json:"input"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				writeOpenAIEmbeddingsSuccess(w, body.Model, body.Input, 19)
			},
		)

		spy := &spyKnowledgeRetriever{
			inner: services.NewPostgresHybridKnowledgeRetriever(),
		}
		installKnowledgeRetrieverHook(t, spy)

		fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
			slug:            "proceed-jev-retry",
			jevEnabled:      true,
			primaryBaseURL:  primaryURL,
			decisionBaseURL: decisionURL,
		})
		_, alwaysItem, onDemandItem, col := seedKnowledgeForPipelineFixture(t, ctx, fix, embedURL, 5000)

		// Replace default trigger body with Farma24 query matching both vector and Spanish FTS.
		if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
			return model.Update(txCtx, &fix.triggerMessage, db.Values{"body": "¿Farma24 es una plataforma B2B?"})
		}); err != nil {
			t.Fatalf("update trigger body: %v", err)
		}

		queued := queuetest.New(client)
		broadcasts := broadcasttest.New(client)

		if err := (jobs.ProcessAITurnJob{
			TenantID:         fix.tenantID,
			TenantUUID:       fix.tenantUUID,
			ConversationID:   fix.conversation.ID,
			ConversationUUID: fix.conversation.UUID,
			TriggerMessageID: fix.triggerMessage.ID,
			EnqueuedAt:       t0,
		}).Handle(ctx); err != nil {
			t.Fatalf("Handle DecisionProceed + JEV RETRY: %v", err)
		}

		retCalls, retInputs := spy.snapshot()
		if retCalls != 1 {
			t.Fatalf("expected exactly 1 retrieval call across initial + JEV retry, got %d", retCalls)
		}
		if retInputs[0].Query != "¿Farma24 es una plataforma B2B?" {
			t.Fatalf("unexpected retrieval query: %q", retInputs[0].Query)
		}
		if embedCalls.Load() != 1 {
			t.Fatalf("expected 1 embedding HTTP call (JEV RETRY must not repeat embeddings), got %d", embedCalls.Load())
		}
		if primaryCalls.Load() != 2 || decisionCalls.Load() != 2 {
			t.Fatalf("expected 2 primary and 2 decision calls, got primary=%d decision=%d", primaryCalls.Load(), decisionCalls.Load())
		}

		// Verify reference data reached BOTH initial and retry Primary generation calls.
		for i, reqBody := range primaryBodies {
			var decoded struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			if err := json.Unmarshal([]byte(reqBody), &decoded); err != nil {
				t.Fatalf("unmarshal primary body %d: %v", i+1, err)
			}
			var combined strings.Builder
			for _, m := range decoded.Messages {
				combined.WriteString(m.Content)
				combined.WriteByte('\n')
			}
			promptText := combined.String()
			if !strings.Contains(promptText, "<reference_data>") ||
				!strings.Contains(promptText, "<core_business_facts>") ||
				!strings.Contains(promptText, "<relevant_snippets>") ||
				!strings.Contains(promptText, alwaysItem.Content) ||
				!strings.Contains(promptText, onDemandItem.Content) {
				t.Fatalf("primary call %d missing reference data: %s", i+1, promptText)
			}
		}

		conv, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
		if conv.AIPaused {
			t.Fatal("expected conversation not paused on sent outcome")
		}
		if len(msgs) != 2 || msgs[1].Direction != models.MessageDirectionOutbound {
			t.Fatalf("expected inbound + outbound message, got %+v", msgs)
		}
		if len(logs) != 1 {
			t.Fatalf("expected 1 turn log, got %d", len(logs))
		}

		entry := logs[0]
		if entry.Outcome != models.AITurnLogOutcomeSent || entry.RetryCount != 1 {
			t.Fatalf("unexpected outcome/retry_count: %+v", entry)
		}
		if entry.RetrievalMode == nil || *entry.RetrievalMode != services.RetrievalModeHybrid {
			t.Fatalf("retrieval_mode = %v, want hybrid", entry.RetrievalMode)
		}
		if entry.EmbeddingPromptTokens != 19 {
			t.Fatalf("embedding_prompt_tokens = %d, want 19", entry.EmbeddingPromptTokens)
		}
		wantTotalTokens := *entry.PrimaryPromptTokens + *entry.PrimaryCompletionTokens +
			*entry.DecisionPromptTokens + *entry.DecisionCompletionTokens + entry.EmbeddingPromptTokens
		if entry.TotalTokens == nil || *entry.TotalTokens != wantTotalTokens {
			t.Fatalf("total_tokens = %v, want %d", entry.TotalTokens, wantTotalTokens)
		}
		wantTotalLatency := *entry.PrimaryLatencyMS + *entry.DecisionLatencyMS + entry.EmbeddingLatencyMS + entry.RetrievalLatencyMS
		if entry.TotalLatencyMS == nil || *entry.TotalLatencyMS != wantTotalLatency {
			t.Fatalf("total_latency_ms = %v, want %d", entry.TotalLatencyMS, wantTotalLatency)
		}
		if len(entry.RetrievedChunks.V) != 1 {
			t.Fatalf("expected 1 retrieved_chunks projection, got %+v", entry.RetrievedChunks.V)
		}
		rc := entry.RetrievedChunks.V[0]
		if rc.ItemUUID != onDemandItem.UUID || rc.CollectionUUID != col.UUID || rc.ChunkIndex != 0 || rc.Source != services.RetrievalSourceHybrid || rc.Score <= 0 {
			t.Fatalf("unexpected retrieved_chunks[0]: %+v", rc)
		}
		assertTurnLogAppendOnly(t, ctx, fix.tenantID, entry)

		queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
		broadcasts.AssertBroadcastedTimes[ws.MessageSent](0) // SendOutgoingMessageJob broadcasts when sent
	})
}

func TestAIKnowledgePipelineOutageTimeoutFallbackAndFatalDiagnostics(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 21, 30, 0, 0, time.UTC)

	t.Run("embedding outage and timeout preserve always_include + lexical hits and send without forced handoff", func(t *testing.T) {
		cases := []struct {
			name           string
			embedTimeoutMS int
			embedHandler   http.HandlerFunc
			wantErrSubstr  string
		}{
			{
				name:           "embedding HTTP 500 outage",
				embedTimeoutMS: 5000,
				embedHandler: func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"error":"upstream fail sk-or-v1-embed-outage-secret"}`))
				},
				wantErrSubstr: "upstream error",
			},
			{
				name:           "embedding HTTP timeout",
				embedTimeoutMS: 70,
				embedHandler: func(w http.ResponseWriter, r *http.Request) {
					time.Sleep(240 * time.Millisecond)
					writeOpenAIEmbeddingsSuccess(w, "openai/text-embedding-3-small", []string{"q"}, 9)
				},
				wantErrSubstr: "timed out",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				client, _ := newAIPipelineTestClient(t, nil)
				client.TravelTo(t0)
				ctx := client.Context()

				var primaryReqBody string
				primaryURL, decisionURL, embedURL, _ := installUnifiedKnowledgePipelineServers(
					t,
					func(w http.ResponseWriter, r *http.Request) {
						raw, _ := io.ReadAll(r.Body)
						primaryReqBody = string(raw)
						writeOpenAIChatSuccess(w, "openai/gpt-4o", "Claro, en Farma24 implementamos NestJS, Supabase y Angular.", 80, 25)
					},
					nil,
					tc.embedHandler,
				)
				installKnowledgeRetrieverHook(t, nil) // use real PostgresHybridKnowledgeRetriever

				fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
					slug:            strings.ReplaceAll(tc.name, " ", "-"),
					jevEnabled:      false,
					primaryBaseURL:  primaryURL,
					decisionBaseURL: decisionURL,
				})
				_, alwaysItem, onDemandItem, _ := seedKnowledgeForPipelineFixture(t, ctx, fix, embedURL, tc.embedTimeoutMS)

				if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
					return model.Update(txCtx, &fix.triggerMessage, db.Values{"body": "Farma24 plataforma B2B"})
				}); err != nil {
					t.Fatalf("update trigger body: %v", err)
				}

				queued := queuetest.New(client)
				broadcasts := broadcasttest.New(client)

				if err := (jobs.ProcessAITurnJob{
					TenantID:         fix.tenantID,
					TenantUUID:       fix.tenantUUID,
					ConversationID:   fix.conversation.ID,
					ConversationUUID: fix.conversation.UUID,
					TriggerMessageID: fix.triggerMessage.ID,
					EnqueuedAt:       t0,
				}).Handle(ctx); err != nil {
					t.Fatalf("Handle %s: %v", tc.name, err)
				}

				// Both always_include AND lexical hit reached Primary generation.
				if !strings.Contains(primaryReqBody, alwaysItem.Content) || !strings.Contains(primaryReqBody, onDemandItem.Content) {
					t.Fatalf("primary prompt missing always_include or lexical fallback hit: %s", primaryReqBody)
				}

				conv, msgs, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
				if conv.AIPaused {
					t.Fatalf("%s: expected no forced handoff (ai_paused=false)", tc.name)
				}
				if len(msgs) != 2 || msgs[1].Direction != models.MessageDirectionOutbound {
					t.Fatalf("%s: expected outbound response created, got %+v", tc.name, msgs)
				}
				if len(logs) != 1 {
					t.Fatalf("%s: expected 1 turn log, got %d", tc.name, len(logs))
				}

				entry := logs[0]
				if entry.Outcome != models.AITurnLogOutcomeSent {
					t.Fatalf("%s: outcome = %q, want sent", tc.name, entry.Outcome)
				}
				if entry.RetrievalMode == nil || *entry.RetrievalMode != services.RetrievalModeLexicalFallback {
					t.Fatalf("%s: retrieval_mode = %v, want lexical_fallback", tc.name, entry.RetrievalMode)
				}
				if entry.LastError == nil || !strings.Contains(*entry.LastError, tc.wantErrSubstr) {
					t.Fatalf("%s: expected sanitized last_error containing %q, got %v", tc.name, tc.wantErrSubstr, entry.LastError)
				}
				if strings.Contains(*entry.LastError, "sk-or-v1-embed-outage-secret") {
					t.Fatalf("%s: last_error leaked secret: %q", tc.name, *entry.LastError)
				}
				if len(entry.RetrievedChunks.V) != 1 || entry.RetrievedChunks.V[0].Source != services.RetrievalSourceLexical {
					t.Fatalf("%s: expected lexical chunk projection, got %+v", tc.name, entry.RetrievedChunks.V)
				}

				queued.AssertPushedTimes[jobs.SendOutgoingMessageJob](1)
				broadcasts.AssertNothingBroadcasted()
			})
		}
	})

	t.Run("retains fatal primary and JEV diagnostics when generation also fails after lexical fallback", func(t *testing.T) {
		t.Run("primary fatal error retained alongside lexical fallback", func(t *testing.T) {
			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			primaryURL, decisionURL, embedURL, _ := installUnifiedKnowledgePipelineServers(
				t,
				func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"error":"invalid key sk-primary-secret-token"}`))
				},
				nil,
				func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`{"error":"embed unavailable"}`))
				},
			)
			installKnowledgeRetrieverHook(t, nil)

			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "fatal-primary-plus-fb",
				jevEnabled:      false,
				primaryBaseURL:  primaryURL,
				decisionBaseURL: decisionURL,
			})
			seedKnowledgeForPipelineFixture(t, ctx, fix, embedURL, 5000)

			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				return model.Update(txCtx, &fix.triggerMessage, db.Values{"body": "Farma24"})
			}); err != nil {
				t.Fatalf("update trigger body: %v", err)
			}

			queued := queuetest.New(client)

			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err == nil {
				t.Fatal("expected error from fatal primary failure")
			}
			if strings.Contains(err.Error(), "sk-primary-secret-token") {
				t.Fatalf("unexpected error leak: %v", err)
			}

			_, _, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if len(logs) != 1 {
				t.Fatalf("expected 1 turn log, got %d", len(logs))
			}
			entry := logs[0]
			if entry.Outcome != models.AITurnLogOutcomeError {
				t.Fatalf("outcome = %q, want error", entry.Outcome)
			}
			if entry.RetrievalMode == nil || *entry.RetrievalMode != services.RetrievalModeLexicalFallback {
				t.Fatalf("retrieval_mode = %v, want lexical_fallback", entry.RetrievalMode)
			}
			if entry.LastError == nil || !strings.Contains(*entry.LastError, "authentication failed") {
				t.Fatalf("expected fatal primary diagnostic preserved in last_error, got %v", entry.LastError)
			}
			if !strings.Contains(*entry.LastError, "upstream error") {
				t.Fatalf("expected fallback diagnostic merged alongside fatal primary error, got %q", *entry.LastError)
			}
			if strings.Contains(*entry.LastError, "sk-primary-secret-token") {
				t.Fatalf("last_error leaked primary secret: %q", *entry.LastError)
			}

			queued.AssertNothingPushed()
		})

		t.Run("JEV decision provider auth failure retains fatal diagnostic on fallback_handoff alongside lexical fallback", func(t *testing.T) {
			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			primaryURL, decisionURL, embedURL, _ := installUnifiedKnowledgePipelineServers(
				t,
				func(w http.ResponseWriter, r *http.Request) {
					writeOpenAIChatSuccess(w, "openai/gpt-4o", "Respuesta sobre Farma24.", 70, 20)
				},
				func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"error":"bad decision key sk-decision-secret-token"}`))
				},
				func(w http.ResponseWriter, r *http.Request) {
					time.Sleep(220 * time.Millisecond)
					writeOpenAIEmbeddingsSuccess(w, "openai/text-embedding-3-small", []string{"q"}, 5)
				},
			)
			installKnowledgeRetrieverHook(t, nil)

			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "fatal-jev-plus-fb",
				jevEnabled:      true,
				primaryBaseURL:  primaryURL,
				decisionBaseURL: decisionURL,
			})
			seedKnowledgeForPipelineFixture(t, ctx, fix, embedURL, 60)

			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				return model.Update(txCtx, &fix.triggerMessage, db.Values{"body": "Farma24"})
			}); err != nil {
				t.Fatalf("update trigger body: %v", err)
			}

			queued := queuetest.New(client)
			broadcasts := broadcasttest.New(client)

			if err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx); err != nil {
				t.Fatalf("Handle JEV fallback_handoff: %v", err)
			}

			_, _, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if len(logs) != 1 {
				t.Fatalf("expected 1 turn log, got %d", len(logs))
			}
			entry := logs[0]
			if entry.Outcome != models.AITurnLogOutcomeFallbackHandoff {
				t.Fatalf("outcome = %q, want fallback_handoff", entry.Outcome)
			}
			if entry.RetrievalMode == nil || *entry.RetrievalMode != services.RetrievalModeLexicalFallback {
				t.Fatalf("retrieval_mode = %v, want lexical_fallback", entry.RetrievalMode)
			}
			if entry.LastError == nil || !strings.Contains(*entry.LastError, "authentication failed") {
				t.Fatalf("expected fatal JEV diagnostic preserved in last_error, got %v", entry.LastError)
			}
			if !strings.Contains(*entry.LastError, "timed out") {
				t.Fatalf("expected embedding timeout diagnostic merged alongside fatal JEV error, got %q", *entry.LastError)
			}
			if strings.Contains(*entry.LastError, "sk-decision-secret-token") {
				t.Fatalf("last_error leaked decision secret: %q", *entry.LastError)
			}

			queued.AssertNothingPushed()
			broadcasts.AssertBroadcastedTimes[ws.InternalNote](1)
		})

		t.Run("JEV retry regeneration fatal error retained alongside lexical fallback", func(t *testing.T) {
			client, _ := newAIPipelineTestClient(t, nil)
			client.TravelTo(t0)
			ctx := client.Context()

			var primaryCalls atomic.Int32
			primaryURL, decisionURL, embedURL, _ := installUnifiedKnowledgePipelineServers(
				t,
				func(w http.ResponseWriter, r *http.Request) {
					if primaryCalls.Add(1) == 1 {
						writeOpenAIChatSuccess(w, "openai/gpt-4o", "Borrador inicial.", 60, 15)
						return
					}
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"error":"bad regen key sk-regen-secret-token"}`))
				},
				func(w http.ResponseWriter, r *http.Request) {
					writeOpenAIChatSuccess(w, "openai/gpt-4o-mini", `{"verdict":"RETRY","reason":"Incompleto","retry_feedback":"Agrega detalles"}`, 25, 10)
				},
				func(w http.ResponseWriter, r *http.Request) {
					time.Sleep(220 * time.Millisecond)
					writeOpenAIEmbeddingsSuccess(w, "openai/text-embedding-3-small", []string{"q"}, 5)
				},
			)
			installKnowledgeRetrieverHook(t, nil)

			fix := seedAIPipelineFixture(t, ctx, t0, aiPipelineFixtureOpts{
				slug:            "fatal-jev-regen-plus-fb",
				jevEnabled:      true,
				primaryBaseURL:  primaryURL,
				decisionBaseURL: decisionURL,
			})
			seedKnowledgeForPipelineFixture(t, ctx, fix, embedURL, 60)

			if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, fix.tenantID, func(txCtx context.Context) error {
				return model.Update(txCtx, &fix.triggerMessage, db.Values{"body": "Farma24"})
			}); err != nil {
				t.Fatalf("update trigger body: %v", err)
			}

			queued := queuetest.New(client)

			err := (jobs.ProcessAITurnJob{
				TenantID:         fix.tenantID,
				TenantUUID:       fix.tenantUUID,
				ConversationID:   fix.conversation.ID,
				ConversationUUID: fix.conversation.UUID,
				TriggerMessageID: fix.triggerMessage.ID,
				EnqueuedAt:       t0,
			}).Handle(ctx)
			if err == nil {
				t.Fatal("expected error from fatal JEV retry regeneration failure")
			}

			_, _, logs := loadPipelineState(t, ctx, fix.tenantID, fix.conversation.ID)
			if len(logs) != 1 {
				t.Fatalf("expected 1 turn log, got %d", len(logs))
			}
			entry := logs[0]
			if entry.Outcome != models.AITurnLogOutcomeError || entry.RetryCount != 1 {
				t.Fatalf("outcome=%q retry_count=%d, want error and 1", entry.Outcome, entry.RetryCount)
			}
			if entry.RetrievalMode == nil || *entry.RetrievalMode != services.RetrievalModeLexicalFallback {
				t.Fatalf("retrieval_mode = %v, want lexical_fallback", entry.RetrievalMode)
			}
			if entry.LastError == nil || !strings.Contains(*entry.LastError, "authentication failed") {
				t.Fatalf("expected fatal JEV regen diagnostic preserved in last_error, got %v", entry.LastError)
			}
			if !strings.Contains(*entry.LastError, "timed out") {
				t.Fatalf("expected embedding timeout diagnostic merged alongside fatal JEV regen error, got %q", *entry.LastError)
			}
			if strings.Contains(*entry.LastError, "sk-regen-secret-token") {
				t.Fatalf("last_error leaked regen secret: %q", *entry.LastError)
			}

			queued.AssertNothingPushed()
		})
	})
}
