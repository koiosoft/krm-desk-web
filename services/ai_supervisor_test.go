package services_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/llm"
	"app/models"
	"app/services"
)

func buildSupervisorTestSnapshot(jevEnabled bool, fallbackAction string) services.AIPreTurnSnapshot {
	handoffMsg := "Connecting you with a specialist now."
	jevRules := "Never promise unapproved refunds. Escalate billing disputes."

	var decisionModel *services.AIModelSnapshot
	if jevEnabled {
		dmTemp := 0.1
		dmMaxTok := 256
		dmTimeout := 5000
		decisionModel = &services.AIModelSnapshot{
			ID:                 88,
			UUID:               str.UUID7(),
			AIProviderID:       66,
			Name:               "JEV Decision Mini",
			ModelSlug:          "openai/gpt-4o-mini",
			SupportsVision:     false,
			CreditTier:         models.AIModelCreditTier1x,
			DefaultTemperature: &dmTemp,
			DefaultMaxTokens:   &dmMaxTok,
			TimeoutMS:          &dmTimeout,
			Provider: services.AIProviderSnapshot{
				ID:           66,
				UUID:         str.UUID7(),
				Name:         "OpenRouter",
				Driver:       models.AIProviderDriverOpenAICompatible,
				BaseURL:      "https://openrouter.ai/api/v1",
				ExtraHeaders: map[string]string{"X-Supervisor": "jev"},
			},
		}
	}

	pTemp := 0.4
	pMaxTok := 512
	pTimeout := 8000

	return services.AIPreTurnSnapshot{
		TenantID:              1,
		TenantUUID:            str.UUID7(),
		ConversationID:        10,
		ConversationUUID:      str.UUID7(),
		SystemPrompt:          "Be polite and concise.",
		Guardrails:            map[string]any{"allow_refunds": false},
		JEVEnabled:            jevEnabled,
		JEVRules:              &jevRules,
		JEVFallbackAction:     fallbackAction,
		HandoffMessage:        &handoffMsg,
		EffectiveHistoryLimit: 4,
		PrimaryModel: services.AIModelSnapshot{
			ID:                 77,
			UUID:               str.UUID7(),
			AIProviderID:       55,
			Name:               "Primary 5x",
			ModelSlug:          "anthropic/claude-3.5-sonnet",
			CreditTier:         models.AIModelCreditTier5x,
			DefaultTemperature: &pTemp,
			DefaultMaxTokens:   &pMaxTok,
			TimeoutMS:          &pTimeout,
			Provider: services.AIProviderSnapshot{
				ID:      55,
				UUID:    str.UUID7(),
				Name:    "OpenRouter",
				Driver:  models.AIProviderDriverOpenAICompatible,
				BaseURL: "https://openrouter.ai/api/v1",
			},
		},
		DecisionModel: decisionModel,
		Messages: []services.AISnapshotMessage{
			{ID: 1, Direction: models.MessageDirectionInbound, Body: "Hello, I want a refund."},
			{ID: 2, Direction: models.MessageDirectionInternalNote, Body: "internal note secret must never reach decision model"},
			{ID: 3, Direction: models.MessageDirectionOutbound, Body: "Let me check your order details."},
			{ID: 4, Direction: models.MessageDirectionInbound, Body: "Order #A-123"},
		},
	}
}

func TestSuperviseResponseBypassWhenJEVDisabledAndGuards(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newAIGenerationKeyTestClient(t, appKey)
	ctx := client.Context()

	var callCount atomic.Int32
	reg := llm.NewRegistry()
	if err := reg.Register(&stubLLMDriver{
		driverName: models.AIProviderDriverOpenAICompatible,
		fn: func(_ context.Context, _ llm.ChatRequest) (llm.ChatResponse, error) {
			callCount.Add(1)
			return llm.ChatResponse{}, nil
		},
	}); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}

	// 1. jev_enabled = false bypasses supervisor HTTP calls completely.
	disabledSnap := buildSupervisorTestSnapshot(false, models.AIProfileJEVFallbackActionHandoffHuman)
	res, err := services.SuperviseResponse(ctx, services.JEVSupervisionInput{
		Snapshot:          disabledSnap,
		GeneratedResponse: "Here is your order status.",
		RetryCount:        0,
		Registry:          reg,
	})
	if err != nil {
		t.Fatalf("SuperviseResponse bypassed: %v", err)
	}
	if callCount.Load() != 0 {
		t.Fatalf("decision driver called %d times when jev_enabled=false, want 0", callCount.Load())
	}
	if res.JEVEnabled || !res.Bypassed || res.Action != services.SupervisorActionSendGenerated ||
		res.ResponseText != "Here is your order status." || res.TurnLogOutcome != models.AITurnLogOutcomeSent ||
		res.Verdict != nil || res.RetryCount != 0 {
		t.Fatalf("unexpected bypassed result: %+v", res)
	}

	// 2. Reject nil context and invalid retry_count.
	if _, err := services.SuperviseResponse(nil, services.JEVSupervisionInput{Snapshot: disabledSnap}); err == nil {
		t.Fatal("expected error for nil context")
	}
	for _, badRetry := range []int{-1, 2} {
		_, err := services.SuperviseResponse(ctx, services.JEVSupervisionInput{
			Snapshot:          disabledSnap,
			GeneratedResponse: "draft",
			RetryCount:        badRetry,
			Registry:          reg,
		})
		if !errors.Is(err, models.ErrInvalidAITurnLogRetryCount) {
			t.Fatalf("retry_count=%d error = %v, want ErrInvalidAITurnLogRetryCount", badRetry, err)
		}
	}

	// 3. Reject execution inside a DB transaction with zero HTTP calls.
	enabledSnap := buildSupervisorTestSnapshot(true, models.AIProfileJEVFallbackActionHandoffHuman)
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		_, err := services.SuperviseResponse(txCtx, services.JEVSupervisionInput{
			Snapshot:          enabledSnap,
			GeneratedResponse: "draft",
			RetryCount:        0,
			Registry:          reg,
		})
		if !errors.Is(err, services.ErrSupervisorInsideTransaction) {
			return fmt.Errorf("expected ErrSupervisorInsideTransaction, got %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// 4. Reject missing DecisionModel when jev_enabled = true.
	missingDMSnap := enabledSnap.Clone()
	missingDMSnap.DecisionModel = nil
	_, err = services.SuperviseResponse(ctx, services.JEVSupervisionInput{
		Snapshot:          missingDMSnap,
		GeneratedResponse: "draft",
		RetryCount:        0,
		Registry:          reg,
	})
	if !errors.Is(err, services.ErrInvalidSupervisorSnapshot) {
		t.Fatalf("missing decision model error = %v, want ErrInvalidSupervisorSnapshot", err)
	}
	if callCount.Load() != 0 {
		t.Fatalf("expected 0 driver calls across guard checks, got %d", callCount.Load())
	}
}

func TestSuperviseResponseStrictJSONContractAndActionTranslation(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newAIGenerationKeyTestClient(t, appKey)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 26, 22, 30, 0, 0, time.UTC)
	client.TravelTo(t0)

	encryptedKey, err := crypt.EncryptString(ctx, "sk-decision-secret-12345")
	if err != nil {
		t.Fatalf("crypt.EncryptString: %v", err)
	}

	var capturedAuth string
	var capturedHeader string
	var capturedPayload map[string]any
	var nextBody string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuth = r.Header.Get("Authorization")
		capturedHeader = r.Header.Get("X-Supervisor")
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &capturedPayload)

		client.Travel(75 * time.Millisecond)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-jev-1",
			"model": "openai/gpt-4o-mini",
			"choices": []map[string]any{
				{
					"index":         0,
					"finish_reason": "stop",
					"message": map[string]any{
						"role":    "assistant",
						"content": nextBody,
					},
				},
			},
			"usage": map[string]any{
				"prompt_tokens":     85,
				"completion_tokens": 25,
				"total_tokens":      110,
			},
		})
	}))
	defer server.Close()

	reg := llm.NewRegistry()
	if err := reg.RegisterFactory(models.AIProviderDriverOpenAICompatible, func(c *http.Client) llm.LLMDriver {
		return llm.NewOpenAICompatibleDriver(c, llm.WithDestinationOptions(llm.WithTestServerURL(server.URL)))
	}); err != nil {
		t.Fatalf("reg.RegisterFactory: %v", err)
	}

	snap := buildSupervisorTestSnapshot(true, models.AIProfileJEVFallbackActionHandoffHuman)
	snap.DecisionModel.Provider.BaseURL = server.URL + "/v1"
	snap.DecisionModel.Provider.EncryptedAPIKey = &encryptedKey

	// 1. APPROVE
	nextBody = `{"verdict":"APPROVE","reason":"Safe reply Authorization: Bearer sk-or-v1-leaked9999 tenant_id=42\n","fused_message":null,"retry_feedback":null}`
	approveRes, err := services.SuperviseResponse(ctx, services.JEVSupervisionInput{
		Snapshot:          snap,
		GeneratedResponse: "I can help check order #A-123.",
		RetryCount:        0,
		Registry:          reg,
	})
	if err != nil {
		t.Fatalf("APPROVE SuperviseResponse: %v", err)
	}
	if capturedAuth != "Bearer sk-decision-secret-12345" || capturedHeader != "jev" {
		t.Fatalf("unexpected headers auth=%q x-supervisor=%q", capturedAuth, capturedHeader)
	}
	rf, _ := capturedPayload["response_format"].(map[string]any)
	if rf == nil || rf["type"] != llm.ResponseFormatJSONSchema {
		t.Fatalf("expected json_schema response_format, got %#v", capturedPayload["response_format"])
	}
	serializedReq, _ := json.Marshal(capturedPayload)
	if strings.Contains(string(serializedReq), "internal note secret") {
		t.Fatal("internal_note leaked into decision model request")
	}
	if !strings.Contains(string(serializedReq), "Never promise unapproved refunds") {
		t.Fatal("expected jev_rules in decision model request")
	}
	if approveRes.Action != services.SupervisorActionSendGenerated ||
		approveRes.ResponseText != "I can help check order #A-123." ||
		approveRes.TurnLogOutcome != models.AITurnLogOutcomeSent ||
		approveRes.Verdict == nil || *approveRes.Verdict != services.JEVVerdictApprove ||
		approveRes.Usage.TotalTokens != 110 || approveRes.LatencyMS != 75 ||
		approveRes.DecisionCreditTier != models.AIModelCreditTier1x {
		t.Fatalf("unexpected APPROVE result: %+v", approveRes)
	}
	if approveRes.Reason == nil || strings.Contains(*approveRes.Reason, "sk-or-v1-leaked9999") || strings.Contains(*approveRes.Reason, "=42") {
		t.Fatalf("expected sanitized reason, got %v", approveRes.Reason)
	}

	// 2. CLARIFY
	nextBody = `{"verdict":"CLARIFY","reason":"Needs order verification before proceeding.","fused_message":"Could you confirm the email used on order #A-123?","retry_feedback":null}`
	clarifyRes, err := services.SuperviseResponse(ctx, services.JEVSupervisionInput{
		Snapshot:          snap,
		GeneratedResponse: "Draft response",
		RetryCount:        0,
		Registry:          reg,
	})
	if err != nil {
		t.Fatalf("CLARIFY SuperviseResponse: %v", err)
	}
	if clarifyRes.Action != services.SupervisorActionSendFused ||
		clarifyRes.ResponseText != "Could you confirm the email used on order #A-123?" ||
		clarifyRes.TurnLogOutcome != models.AITurnLogOutcomeSent ||
		clarifyRes.Verdict == nil || *clarifyRes.Verdict != services.JEVVerdictClarify {
		t.Fatalf("unexpected CLARIFY result: %+v", clarifyRes)
	}

	// 3. RETRY (when retry_count = 0)
	nextBody = `{"verdict":"RETRY","reason":"Draft promises a refund against policy.","fused_message":null,"retry_feedback":"Remove the refund promise and state the return policy."}`
	retryRes, err := services.SuperviseResponse(ctx, services.JEVSupervisionInput{
		Snapshot:          snap,
		GeneratedResponse: "Sure, we will refund you right away.",
		RetryCount:        0,
		Registry:          reg,
	})
	if err != nil {
		t.Fatalf("RETRY SuperviseResponse: %v", err)
	}
	if retryRes.Action != services.SupervisorActionRegenerate ||
		retryRes.RetryFeedback != "Remove the refund promise and state the return policy." ||
		retryRes.RetryCount != 0 ||
		retryRes.Verdict == nil || *retryRes.Verdict != services.JEVVerdictRetry {
		t.Fatalf("unexpected RETRY result: %+v", retryRes)
	}

	// 3b. RETRY when retry_count = 1 falls back to HANDOFF_HUMAN without allowing another regeneration.
	nextBody = `{"verdict":"RETRY","reason":"` + strings.Repeat("r", 300) + `","fused_message":null,"retry_feedback":"Try again."}`
	repeatedRetryRes, err := services.SuperviseResponse(ctx, services.JEVSupervisionInput{
		Snapshot:          snap,
		GeneratedResponse: "Second draft still wrong.",
		RetryCount:        1,
		Registry:          reg,
	})
	if err != nil {
		t.Fatalf("repeated RETRY SuperviseResponse: %v", err)
	}
	if repeatedRetryRes.Action != services.SupervisorActionHandoffHuman ||
		repeatedRetryRes.TurnLogOutcome != models.AITurnLogOutcomeFallbackHandoff ||
		!repeatedRetryRes.FallbackApplied || !repeatedRetryRes.RetryLimitReached ||
		!repeatedRetryRes.RequestSystemNote ||
		repeatedRetryRes.SystemNoteEvent != models.SystemEventAIFallbackHandoff ||
		repeatedRetryRes.RetryCount != 1 ||
		repeatedRetryRes.Reason == nil || len([]rune(*repeatedRetryRes.Reason)) != 240 || !strings.HasSuffix(*repeatedRetryRes.Reason, "...") {
		t.Fatalf("unexpected repeated RETRY result: %+v", repeatedRetryRes)
	}

	// 4. HANDOFF_HUMAN
	nextBody = `{"verdict":"HANDOFF_HUMAN","reason":"Customer requests legal escalation.","fused_message":null,"retry_feedback":null}`
	handoffRes, err := services.SuperviseResponse(ctx, services.JEVSupervisionInput{
		Snapshot:          snap,
		GeneratedResponse: "Draft response",
		RetryCount:        0,
		Registry:          reg,
	})
	if err != nil {
		t.Fatalf("HANDOFF_HUMAN SuperviseResponse: %v", err)
	}
	if handoffRes.Action != services.SupervisorActionHandoffHuman ||
		handoffRes.TurnLogOutcome != models.AITurnLogOutcomeHandoffHuman ||
		!handoffRes.RequestSystemNote ||
		handoffRes.SystemNoteEvent != models.SystemEventJEVHandoff ||
		handoffRes.HandoffMessage == nil || *handoffRes.HandoffMessage != "Connecting you with a specialist now." ||
		handoffRes.Verdict == nil || *handoffRes.Verdict != services.JEVVerdictHandoffHuman {
		t.Fatalf("unexpected HANDOFF_HUMAN result: %+v", handoffRes)
	}
}

func TestSuperviseResponseFallbacksOnInvalidJSONTimeoutsAndErrors(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newAIGenerationKeyTestClient(t, appKey)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 26, 23, 0, 0, 0, time.UTC)
	client.TravelTo(t0)

	var nextContent string
	var nextErr error

	reg := llm.NewRegistry()
	if err := reg.Register(&stubLLMDriver{
		driverName: models.AIProviderDriverOpenAICompatible,
		fn: func(_ context.Context, _ llm.ChatRequest) (llm.ChatResponse, error) {
			client.Travel(40 * time.Millisecond)
			if nextErr != nil {
				return llm.ChatResponse{}, nextErr
			}
			return llm.ChatResponse{
				Content: nextContent,
				Model:   "openai/gpt-4o-mini",
				Usage:   llm.TokenUsage{PromptTokens: 40, CompletionTokens: 10, TotalTokens: 50},
			}, nil
		},
	}); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}

	var logBuf bytes.Buffer
	prevDefault := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	defer slog.SetDefault(prevDefault)

	// Invalid strict JSON contract variants all fall back cleanly for both fallback actions.
	invalidPayloads := []string{
		`not json at all`,
		"```json\n{\"verdict\":\"APPROVE\",\"reason\":\"ok\"}\n```",
		`{"verdict":"APPROVE","reason":"ok","unknown_field":"nope"}`,
		`{"verdict":"APPROVE","reason":"ok"} trailing`,
		`{"verdict":"approve","reason":"lowercase not allowed"}`,
		`{"verdict":"ESCALATE","reason":"unsupported verdict"}`,
		`{"verdict":"APPROVE","reason":"   "}`,
		`{"verdict":"CLARIFY","reason":"needs clarify","fused_message":"   "}`,
		`{"verdict":"RETRY","reason":"needs retry","retry_feedback":null}`,
		`{"verdict":"APPROVE","reason":"bad sk-or-v1-jsonsecret888 tenant_id=99",`,
		`{"verdict":"HANDOFF_HUMAN","verdict":"APPROVE"}`,
		`{"verdict":"HANDOFF_HUMAN","verdict":"APPROVE","reason":"ok"}`,
		`{"Verdict":"HANDOFF_HUMAN","verdict":"APPROVE"}`,
		`{"Verdict":"HANDOFF_HUMAN","verdict":"APPROVE","reason":"ok"}`,
		`{"Verdict":"APPROVE","reason":"ok"}`,
		`{"verdict":"APPROVE","Reason":"ok"}`,
		`{"verdict":"APPROVE","reason":"first","reason":"second"}`,
		`{"\u0076erdict":"HANDOFF_HUMAN","verdict":"APPROVE","reason":"ok"}`,
	}

	assertFallbackResult := func(
		t *testing.T,
		res services.JEVSupervisionResult,
		fallbackAction string,
		wantReason string,
		wantSanitizedErr string,
		wantUsage llm.TokenUsage,
		draft string,
	) {
		t.Helper()

		if !res.FallbackApplied || res.FallbackAction != fallbackAction || res.Verdict != nil {
			t.Fatalf("unexpected fallback metadata: %+v", res)
		}
		if res.Usage != wantUsage {
			t.Fatalf("res.Usage = %+v, want %+v", res.Usage, wantUsage)
		}
		if res.LatencyMS != 40 {
			t.Fatalf("res.LatencyMS = %d, want 40", res.LatencyMS)
		}
		if res.Reason == nil || *res.Reason != wantReason {
			t.Fatalf("res.Reason = %v, want %q", res.Reason, wantReason)
		}
		if res.SanitizedError == nil || *res.SanitizedError != wantSanitizedErr {
			t.Fatalf("res.SanitizedError = %v, want %q", res.SanitizedError, wantSanitizedErr)
		}
		for _, leaked := range []string{"sk-or-v1", "user:secret", "tenant_id=77", "tenant_id=99", "=77", "=99"} {
			if strings.Contains(*res.Reason, leaked) {
				t.Fatalf("res.Reason leaked %q: %q", leaked, *res.Reason)
			}
			if strings.Contains(*res.SanitizedError, leaked) {
				t.Fatalf("res.SanitizedError leaked %q: %q", leaked, *res.SanitizedError)
			}
		}

		if fallbackAction == models.AIProfileJEVFallbackActionApprove {
			if res.Action != services.SupervisorActionSendGenerated ||
				res.TurnLogOutcome != models.AITurnLogOutcomeSent ||
				res.ResponseText != draft ||
				res.HandoffMessage != nil ||
				res.RequestSystemNote {
				t.Fatalf("unexpected approve fallback result: %+v", res)
			}
			return
		}

		if res.Action != services.SupervisorActionHandoffHuman ||
			res.TurnLogOutcome != models.AITurnLogOutcomeFallbackHandoff ||
			res.ResponseText != "" ||
			res.HandoffMessage == nil || *res.HandoffMessage != "Connecting you with a specialist now." ||
			!res.RequestSystemNote || res.SystemNoteBody == "" ||
			res.SystemNoteEvent != models.SystemEventAIFallbackHandoff {
			t.Fatalf("unexpected handoff_human fallback result: %+v", res)
		}
	}

	handoffSnap := buildSupervisorTestSnapshot(true, models.AIProfileJEVFallbackActionHandoffHuman)
	approveSnap := buildSupervisorTestSnapshot(true, models.AIProfileJEVFallbackActionApprove)

	fallbackSnapshots := []struct {
		action       string
		snap         services.AIPreTurnSnapshot
		reasonPrefix string
	}{
		{
			action:       models.AIProfileJEVFallbackActionApprove,
			snap:         approveSnap,
			reasonPrefix: "jev_fallback_approve: ",
		},
		{
			action:       models.AIProfileJEVFallbackActionHandoffHuman,
			snap:         handoffSnap,
			reasonPrefix: "jev_fallback_handoff_human: ",
		},
	}

	for _, fb := range fallbackSnapshots {
		for i, payload := range invalidPayloads {
			t.Run(fmt.Sprintf("%s/invalid_json_%d", fb.action, i), func(t *testing.T) {
				nextErr = nil
				nextContent = payload
				res, err := services.SuperviseResponse(ctx, services.JEVSupervisionInput{
					Snapshot:          fb.snap,
					GeneratedResponse: "Draft reply",
					RetryCount:        0,
					Registry:          reg,
				})
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				assertFallbackResult(
					t,
					res,
					fb.action,
					fb.reasonPrefix+"invalid_supervisor_output",
					services.ErrInvalidSupervisorOutput.Error(),
					llm.TokenUsage{PromptTokens: 40, CompletionTokens: 10, TotalTokens: 50},
					"Draft reply",
				)
			})
		}

		t.Run(fb.action+"/timeout", func(t *testing.T) {
			nextContent = ""
			nextErr = fmt.Errorf("timeout contacting https://user:secret@llm.local Authorization: Bearer sk-or-v1-secret999: %w", llm.ErrProviderTimeout)
			res, err := services.SuperviseResponse(ctx, services.JEVSupervisionInput{
				Snapshot:          fb.snap,
				GeneratedResponse: "Safe fallback draft",
				RetryCount:        0,
				Registry:          reg,
			})
			if err != nil {
				t.Fatalf("timeout fallback error: %v", err)
			}
			assertFallbackResult(
				t,
				res,
				fb.action,
				fb.reasonPrefix+"provider_timeout",
				"ai supervisor: decision provider timed out",
				llm.TokenUsage{},
				"Safe fallback draft",
			)
		})

		t.Run(fb.action+"/provider_error", func(t *testing.T) {
			nextContent = ""
			nextErr = fmt.Errorf("upstream 502 Bearer sk-or-v1-supersecret123 tenant_id=77: %w", llm.ErrProviderUpstream)
			res, err := services.SuperviseResponse(ctx, services.JEVSupervisionInput{
				Snapshot:          fb.snap,
				GeneratedResponse: "Safe fallback draft",
				RetryCount:        0,
				Registry:          reg,
			})
			if err != nil {
				t.Fatalf("provider error fallback error: %v", err)
			}
			assertFallbackResult(
				t,
				res,
				fb.action,
				fb.reasonPrefix+"provider_upstream",
				"ai supervisor: decision provider upstream error",
				llm.TokenUsage{},
				"Safe fallback draft",
			)
		})
	}

	if strings.Contains(logBuf.String(), "sk-or-v1-secret999") ||
		strings.Contains(logBuf.String(), "sk-or-v1-supersecret123") ||
		strings.Contains(logBuf.String(), "sk-or-v1-jsonsecret888") {
		t.Fatalf("slog output leaked raw secret: %s", logBuf.String())
	}

	// Persist combined primary + fallback supervisor telemetry in ai_turn_logs.
	nextContent = ""
	nextErr = fmt.Errorf("upstream 502 Bearer sk-or-v1-supersecret123 tenant_id=77: %w", llm.ErrProviderUpstream)
	handoffFallback, err := services.SuperviseResponse(ctx, services.JEVSupervisionInput{
		Snapshot:          handoffSnap,
		GeneratedResponse: "Draft reply",
		RetryCount:        0,
		Registry:          reg,
	})
	if err != nil {
		t.Fatalf("handoff fallback persistence setup error: %v", err)
	}

	persisted := persistTurnLogWithResults(t, client, services.PrimaryGenerationResult{
		PrimaryModelID:    0, // set inside helper from seeded models
		PrimaryCreditTier: models.AIModelCreditTier5x,
		Usage:             llm.TokenUsage{PromptTokens: 100, CompletionTokens: 30, TotalTokens: 130},
		LatencyMS:         200,
		RetryCount:        0,
	}, handoffFallback)

	if persisted.Outcome != models.AITurnLogOutcomeFallbackHandoff ||
		persisted.RetryCount != 0 ||
		persisted.TotalTokens == nil || *persisted.TotalTokens != 130 ||
		persisted.TotalLatencyMS == nil || *persisted.TotalLatencyMS != 240 ||
		persisted.Reason == nil || *persisted.Reason != "jev_fallback_handoff_human: provider_upstream" ||
		persisted.LastError == nil || strings.Contains(*persisted.LastError, "sk-or-v1") {
		t.Fatalf("unexpected persisted turn log: %+v", persisted)
	}
}

func TestSuperviseTurnBoundedRetryAndRepeatedRetryHandoff(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newAIGenerationKeyTestClient(t, appKey)
	ctx := client.Context()

	t0 := time.Date(2026, 12, 26, 23, 30, 0, 0, time.UTC)
	client.TravelTo(t0)

	var primaryCalls atomic.Int32
	var decisionCalls atomic.Int32
	var decisionResponses []string

	reg := llm.NewRegistry()
	if err := reg.Register(&stubLLMDriver{
		driverName: models.AIProviderDriverOpenAICompatible,
		fn: func(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
			if req.ResponseFormat != nil && req.ResponseFormat.Type == llm.ResponseFormatJSONSchema {
				idx := int(decisionCalls.Add(1)) - 1
				client.Travel(30 * time.Millisecond)
				return llm.ChatResponse{
					Content: decisionResponses[idx],
					Model:   req.Model,
					Usage:   llm.TokenUsage{PromptTokens: 40, CompletionTokens: 15, TotalTokens: 55},
				}, nil
			}

			n := primaryCalls.Add(1)
			client.Travel(100 * time.Millisecond)
			return llm.ChatResponse{
				Content: fmt.Sprintf("regenerated-draft-%d", n),
				Model:   req.Model,
				Usage:   llm.TokenUsage{PromptTokens: 90, CompletionTokens: 35, TotalTokens: 125},
			}, nil
		},
	}); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}

	snap := buildSupervisorTestSnapshot(true, models.AIProfileJEVFallbackActionApprove)

	// Scenario A: RETRY -> 1 regeneration -> APPROVE (retry_count = 1).
	decisionResponses = []string{
		`{"verdict":"RETRY","reason":"Remove refund promise.","fused_message":null,"retry_feedback":"State policy without promising a refund."}`,
		`{"verdict":"APPROVE","reason":"Now compliant with policy.","fused_message":null,"retry_feedback":null}`,
	}

	initialGen := services.PrimaryGenerationResult{
		PrimaryModelID:    snap.PrimaryModel.ID,
		PrimaryCreditTier: snap.PrimaryModel.CreditTier,
		Content:           "initial-draft",
		Usage:             llm.TokenUsage{PromptTokens: 80, CompletionTokens: 20, TotalTokens: 100},
		LatencyMS:         110,
		RetryCount:        0,
	}

	turnApprove, err := services.SuperviseTurn(ctx, services.JEVTurnInput{
		Snapshot:          snap,
		InitialGeneration: initialGen,
		Registry:          reg,
	})
	if err != nil {
		t.Fatalf("Scenario A SuperviseTurn: %v", err)
	}
	if primaryCalls.Load() != 1 || decisionCalls.Load() != 2 {
		t.Fatalf("Scenario A calls primary=%d decision=%d, want 1 and 2", primaryCalls.Load(), decisionCalls.Load())
	}
	if turnApprove.Action != services.SupervisorActionSendGenerated ||
		turnApprove.ResponseText != "regenerated-draft-1" ||
		turnApprove.RegenerationCount != 1 ||
		turnApprove.RetryCount != 1 ||
		turnApprove.TurnLogOutcome != models.AITurnLogOutcomeSent ||
		turnApprove.TotalPrimaryUsage.TotalTokens != 225 ||
		turnApprove.TotalPrimaryLatencyMS != 210 ||
		turnApprove.TotalDecisionUsage.TotalTokens != 110 ||
		turnApprove.TotalDecisionLatencyMS != 60 {
		t.Fatalf("unexpected Scenario A result: %+v", turnApprove)
	}

	// Scenario B: RETRY -> 1 regeneration -> repeated RETRY falls back to HANDOFF_HUMAN
	// even when jev_fallback_action is 'approve', and never regenerates a second time.
	primaryCalls.Store(0)
	decisionCalls.Store(0)
	decisionResponses = []string{
		`{"verdict":"RETRY","reason":"Too vague.","fused_message":null,"retry_feedback":"Include exact steps."}`,
		`{"verdict":"RETRY","reason":"Still violates policy.","fused_message":null,"retry_feedback":"Try again."}`,
	}

	turnRepeatedRetry, err := services.SuperviseTurn(ctx, services.JEVTurnInput{
		Snapshot:          snap,
		InitialGeneration: initialGen,
		Registry:          reg,
	})
	if err != nil {
		t.Fatalf("Scenario B SuperviseTurn: %v", err)
	}
	if primaryCalls.Load() != 1 || decisionCalls.Load() != 2 {
		t.Fatalf("Scenario B calls primary=%d decision=%d, want 1 and 2", primaryCalls.Load(), decisionCalls.Load())
	}
	if turnRepeatedRetry.Action != services.SupervisorActionHandoffHuman ||
		turnRepeatedRetry.TurnLogOutcome != models.AITurnLogOutcomeFallbackHandoff ||
		turnRepeatedRetry.RetryCount != 1 ||
		turnRepeatedRetry.RegenerationCount != 1 ||
		!turnRepeatedRetry.Supervision.RetryLimitReached ||
		!turnRepeatedRetry.RequestSystemNote ||
		turnRepeatedRetry.SystemNoteEvent != models.SystemEventAIFallbackHandoff {
		t.Fatalf("unexpected Scenario B result: %+v", turnRepeatedRetry)
	}

	var logEntry models.AITurnLog
	turnRepeatedRetry.ApplyToTurnLog(&logEntry)
	if logEntry.RetryCount != 1 ||
		logEntry.Outcome != models.AITurnLogOutcomeFallbackHandoff ||
		logEntry.JEVVerdict == nil || *logEntry.JEVVerdict != string(services.JEVVerdictRetry) ||
		logEntry.TotalTokens == nil || *logEntry.TotalTokens != 335 ||
		logEntry.TotalLatencyMS == nil || *logEntry.TotalLatencyMS != 270 {
		t.Fatalf("unexpected Scenario B turn log: %+v", logEntry)
	}

	// Scenario C: jev_enabled = false in SuperviseTurn triggers 0 decision calls and 0 regenerations.
	primaryCalls.Store(0)
	decisionCalls.Store(0)
	disabledSnap := buildSupervisorTestSnapshot(false, models.AIProfileJEVFallbackActionHandoffHuman)
	turnDisabled, err := services.SuperviseTurn(ctx, services.JEVTurnInput{
		Snapshot:          disabledSnap,
		InitialGeneration: initialGen,
		Registry:          reg,
	})
	if err != nil {
		t.Fatalf("Scenario C SuperviseTurn: %v", err)
	}
	if primaryCalls.Load() != 0 || decisionCalls.Load() != 0 {
		t.Fatalf("Scenario C calls primary=%d decision=%d, want 0 and 0", primaryCalls.Load(), decisionCalls.Load())
	}
	if turnDisabled.Action != services.SupervisorActionSendGenerated ||
		turnDisabled.ResponseText != "initial-draft" ||
		turnDisabled.RetryCount != 0 ||
		turnDisabled.RegenerationCount != 0 {
		t.Fatalf("unexpected Scenario C result: %+v", turnDisabled)
	}
}

func persistTurnLogWithResults(
	t *testing.T,
	client *laraveltest.Client,
	primaryRes services.PrimaryGenerationResult,
	supervisionRes services.JEVSupervisionResult,
) models.AITurnLog {
	t.Helper()
	ctx := client.Context()

	var tenantID, convID, primaryModelID, decisionModelID int64
	if err := db.Transaction(ctx, func(txCtx context.Context) error {
		tenant := models.Tenant{
			UUID:     str.UUID7(),
			Name:     "Sup Log Tenant",
			Slug:     "sup-log-" + str.Random(6),
			IsActive: true,
		}
		if err := model.Create(txCtx, &tenant); err != nil {
			return err
		}
		tenantID = tenant.ID
		return nil
	}); err != nil {
		t.Fatalf("seed tenant: %v", err)
	}

	var persisted models.AITurnLog
	if err := (services.TenantContext{}).WithTenantOnlyTx(ctx, tenantID, func(txCtx context.Context) error {
		prov := models.AIProvider{
			TenantID: tenantID,
			UUID:     str.UUID7(),
			Name:     "Provider",
			Driver:   models.AIProviderDriverOpenAICompatible,
			BaseURL:  "https://openrouter.ai/api/v1",
			IsActive: true,
		}
		if err := model.Create(txCtx, &prov); err != nil {
			return err
		}

		pModel := models.AIModel{
			TenantID:     tenantID,
			UUID:         str.UUID7(),
			AIProviderID: prov.ID,
			Name:         "Primary",
			ModelSlug:    "anthropic/claude-3.5-sonnet",
			CreditTier:   models.AIModelCreditTier5x,
			IsActive:     true,
		}
		if err := model.Create(txCtx, &pModel); err != nil {
			return err
		}
		primaryModelID = pModel.ID

		dModel := models.AIModel{
			TenantID:     tenantID,
			UUID:         str.UUID7(),
			AIProviderID: prov.ID,
			Name:         "Decision",
			ModelSlug:    "openai/gpt-4o-mini",
			CreditTier:   models.AIModelCreditTier1x,
			IsActive:     true,
		}
		if err := model.Create(txCtx, &dModel); err != nil {
			return err
		}
		decisionModelID = dModel.ID

		inb := models.Inbox{
			TenantID: tenantID,
			UUID:     str.UUID7(),
			Name:     "Inbox",
			Channel:  models.InboxChannelLivechat,
			IsActive: true,
		}
		if err := model.Create(txCtx, &inb); err != nil {
			return err
		}

		contact := models.Contact{
			TenantID: tenantID,
			UUID:     str.UUID7(),
			Name:     "Contact",
		}
		if err := model.Create(txCtx, &contact); err != nil {
			return err
		}

		conv := models.Conversation{
			TenantID:        tenantID,
			UUID:            str.UUID7(),
			InboxID:         inb.ID,
			ContactID:       contact.ID,
			Status:          models.ConversationStatusOpen,
			InteractionType: models.ConversationInteractionTypeLivechat,
		}
		if err := model.Create(txCtx, &conv); err != nil {
			return err
		}
		convID = conv.ID

		primaryRes.PrimaryModelID = primaryModelID
		supervisionRes.DecisionModelID = decisionModelID

		entry := models.AITurnLog{
			TenantID:       tenantID,
			ConversationID: convID,
		}
		primaryRes.ApplyToTurnLog(&entry)
		supervisionRes.ApplyToTurnLog(&entry)

		if err := model.Create(txCtx, &entry); err != nil {
			return err
		}
		persisted = entry
		return nil
	}); err != nil {
		t.Fatalf("persist turn log: %v", err)
	}

	return persisted
}

func TestJEVSupervisionResultApplyToTurnLogTokenTotals(t *testing.T) {
	approve := services.JEVVerdictApprove

	t.Run("preserves primary aggregate total when prompt and completion are zero", func(t *testing.T) {
		var entry models.AITurnLog
		services.PrimaryGenerationResult{
			PrimaryModelID:    1,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			Usage:             llm.TokenUsage{PromptTokens: 0, CompletionTokens: 0, TotalTokens: 900},
			LatencyMS:         120,
		}.ApplyToTurnLog(&entry)

		services.JEVSupervisionResult{
			JEVEnabled:         true,
			Action:             services.SupervisorActionSendGenerated,
			TurnLogOutcome:     models.AITurnLogOutcomeSent,
			Verdict:            &approve,
			DecisionModelID:    2,
			DecisionCreditTier: models.AIModelCreditTier1x,
			Usage:              llm.TokenUsage{PromptTokens: 0, CompletionTokens: 0, TotalTokens: 100},
			LatencyMS:          30,
		}.ApplyToTurnLog(&entry)

		if entry.TotalTokens == nil || *entry.TotalTokens != 1000 {
			t.Fatalf("TotalTokens = %v, want 1000", entry.TotalTokens)
		}
		if entry.PrimaryPromptTokens == nil || *entry.PrimaryPromptTokens != 0 ||
			entry.PrimaryCompletionTokens == nil || *entry.PrimaryCompletionTokens != 0 ||
			entry.DecisionPromptTokens == nil || *entry.DecisionPromptTokens != 0 ||
			entry.DecisionCompletionTokens == nil || *entry.DecisionCompletionTokens != 0 {
			t.Fatalf("unexpected breakdown: primary=(%v,%v) decision=(%v,%v)",
				entry.PrimaryPromptTokens, entry.PrimaryCompletionTokens,
				entry.DecisionPromptTokens, entry.DecisionCompletionTokens)
		}
	})

	t.Run("preserves primary aggregate total through JEVTurnResult.ApplyToTurnLog", func(t *testing.T) {
		var entry models.AITurnLog
		services.JEVTurnResult{
			FinalGeneration: services.PrimaryGenerationResult{
				PrimaryModelID:    1,
				PrimaryCreditTier: models.AIModelCreditTier5x,
			},
			Supervision: services.JEVSupervisionResult{
				JEVEnabled:         true,
				Action:             services.SupervisorActionSendGenerated,
				TurnLogOutcome:     models.AITurnLogOutcomeSent,
				Verdict:            &approve,
				DecisionModelID:    2,
				DecisionCreditTier: models.AIModelCreditTier1x,
			},
			Action:                 services.SupervisorActionSendGenerated,
			TurnLogOutcome:         models.AITurnLogOutcomeSent,
			TotalPrimaryUsage:      llm.TokenUsage{PromptTokens: 0, CompletionTokens: 0, TotalTokens: 900},
			TotalPrimaryLatencyMS:  120,
			TotalDecisionUsage:     llm.TokenUsage{PromptTokens: 0, CompletionTokens: 0, TotalTokens: 100},
			TotalDecisionLatencyMS: 30,
		}.ApplyToTurnLog(&entry)

		if entry.TotalTokens == nil || *entry.TotalTokens != 1000 {
			t.Fatalf("TotalTokens = %v, want 1000", entry.TotalTokens)
		}
	})

	t.Run("preserves token breakdown composition", func(t *testing.T) {
		var entry models.AITurnLog
		services.PrimaryGenerationResult{
			PrimaryModelID:    1,
			PrimaryCreditTier: models.AIModelCreditTier5x,
			Usage:             llm.TokenUsage{PromptTokens: 400, CompletionTokens: 200, TotalTokens: 0},
			LatencyMS:         120,
		}.ApplyToTurnLog(&entry)

		services.JEVSupervisionResult{
			JEVEnabled:         true,
			Action:             services.SupervisorActionSendGenerated,
			TurnLogOutcome:     models.AITurnLogOutcomeSent,
			Verdict:            &approve,
			DecisionModelID:    2,
			DecisionCreditTier: models.AIModelCreditTier1x,
			Usage:              llm.TokenUsage{PromptTokens: 80, CompletionTokens: 20, TotalTokens: 0},
			LatencyMS:          30,
		}.ApplyToTurnLog(&entry)

		if entry.TotalTokens == nil || *entry.TotalTokens != 700 {
			t.Fatalf("TotalTokens = %v, want 700", entry.TotalTokens)
		}
		if entry.PrimaryPromptTokens == nil || *entry.PrimaryPromptTokens != 400 ||
			entry.PrimaryCompletionTokens == nil || *entry.PrimaryCompletionTokens != 200 ||
			entry.DecisionPromptTokens == nil || *entry.DecisionPromptTokens != 80 ||
			entry.DecisionCompletionTokens == nil || *entry.DecisionCompletionTokens != 20 {
			t.Fatalf("unexpected breakdown: primary=(%v,%v) decision=(%v,%v)",
				entry.PrimaryPromptTokens, entry.PrimaryCompletionTokens,
				entry.DecisionPromptTokens, entry.DecisionCompletionTokens)
		}
	})

	t.Run("uses max of primary breakdown sum and existing primary total", func(t *testing.T) {
		prompt := 400
		completion := 200
		smallerExisting := 500
		entry := models.AITurnLog{
			PrimaryPromptTokens:     &prompt,
			PrimaryCompletionTokens: &completion,
			TotalTokens:             &smallerExisting,
		}

		services.JEVSupervisionResult{
			JEVEnabled:         true,
			Action:             services.SupervisorActionSendGenerated,
			TurnLogOutcome:     models.AITurnLogOutcomeSent,
			Verdict:            &approve,
			DecisionModelID:    2,
			DecisionCreditTier: models.AIModelCreditTier1x,
			Usage:              llm.TokenUsage{PromptTokens: 80, CompletionTokens: 20, TotalTokens: 0},
			LatencyMS:          30,
		}.ApplyToTurnLog(&entry)

		if entry.TotalTokens == nil || *entry.TotalTokens != 700 {
			t.Fatalf("TotalTokens = %v, want 700", entry.TotalTokens)
		}
	})
}

func TestParseJEVVerdictStrictKeyMatching(t *testing.T) {
	t.Run("accepts canonical lowercase keys", func(t *testing.T) {
		parsed, err := services.ParseJEVVerdict(`{"verdict":"CLARIFY","reason":"Needs email.","fused_message":"Share your email?","retry_feedback":null}`)
		if err != nil {
			t.Fatalf("ParseJEVVerdict: %v", err)
		}
		if parsed.Verdict != services.JEVVerdictClarify ||
			parsed.Reason != "Needs email." ||
			parsed.FusedMessage != "Share your email?" {
			t.Fatalf("unexpected parsed verdict: %+v", parsed)
		}
	})

	rejectedCases := []struct {
		name string
		raw  string
	}{
		{
			name: "duplicate exact verdict without reason",
			raw:  `{"verdict":"HANDOFF_HUMAN","verdict":"APPROVE"}`,
		},
		{
			name: "duplicate exact verdict with reason",
			raw:  `{"verdict":"HANDOFF_HUMAN","verdict":"APPROVE","reason":"ok"}`,
		},
		{
			name: "case-colliding Verdict and verdict without reason",
			raw:  `{"Verdict":"HANDOFF_HUMAN","verdict":"APPROVE"}`,
		},
		{
			name: "case-colliding Verdict and verdict with reason",
			raw:  `{"Verdict":"HANDOFF_HUMAN","verdict":"APPROVE","reason":"ok"}`,
		},
		{
			name: "uppercase Verdict only",
			raw:  `{"Verdict":"APPROVE","reason":"ok"}`,
		},
		{
			name: "uppercase Reason only",
			raw:  `{"verdict":"APPROVE","Reason":"ok"}`,
		},
		{
			name: "uppercase Fused_Message",
			raw:  `{"verdict":"CLARIFY","reason":"ok","Fused_Message":"hi"}`,
		},
		{
			name: "uppercase Retry_Feedback",
			raw:  `{"verdict":"RETRY","reason":"ok","Retry_Feedback":"fix"}`,
		},
		{
			name: "duplicate reason",
			raw:  `{"verdict":"APPROVE","reason":"first","reason":"second"}`,
		},
		{
			name: "duplicate fused_message",
			raw:  `{"verdict":"CLARIFY","reason":"ok","fused_message":"one","fused_message":"two"}`,
		},
		{
			name: "duplicate retry_feedback",
			raw:  `{"verdict":"RETRY","reason":"ok","retry_feedback":"one","retry_feedback":"two"}`,
		},
		{
			name: "unicode escaped duplicate verdict",
			raw:  `{"\u0076erdict":"HANDOFF_HUMAN","verdict":"APPROVE","reason":"ok"}`,
		},
		{
			name: "non-object json null",
			raw:  `null`,
		},
		{
			name: "non-object json array",
			raw:  `["APPROVE"]`,
		},
		{
			name: "unclosed json object",
			raw:  `{"verdict":"APPROVE","reason":"ok"`,
		},
		{
			name: "trailing comma",
			raw:  `{"verdict":"APPROVE","reason":"ok",}`,
		},
	}

	for _, tc := range rejectedCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := services.ParseJEVVerdict(tc.raw); !errors.Is(err, services.ErrInvalidSupervisorOutput) {
				t.Fatalf("ParseJEVVerdict(%s) err = %v, want ErrInvalidSupervisorOutput", tc.raw, err)
			}
		})
	}
}

func TestSuperviseTurnForwardsKnowledgeToRetryWithoutCallingEmbeddings(t *testing.T) {
	appKey := crypt.GenerateKey(crypt.AES256CBC)
	client := newAIGenerationKeyTestClient(t, appKey)
	ctx := client.Context()

	var (
		embeddingsCalls  atomic.Int32
		decisionCalls    atomic.Int32
		primaryRetryReq  string
		decisionPrompts  []string
		decisionContents = []string{
			`{"verdict":"RETRY","reason":"Include the shipping cutoff from business facts.","fused_message":null,"retry_feedback":"Mention the 3pm cutoff."}`,
			`{"verdict":"APPROVE","reason":"Accurately cites shipping cutoff.","fused_message":null,"retry_feedback":null}`,
		}
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/embeddings") {
			embeddingsCalls.Add(1)
			http.Error(w, "embeddings must not be called during supervision", http.StatusInternalServerError)
			return
		}

		body, _ := io.ReadAll(r.Body)
		var payload struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
			ResponseFormat any `json:"response_format"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal request: %v", err)
		}

		systemContent := ""
		if len(payload.Messages) > 0 && payload.Messages[0].Role == "system" {
			systemContent = payload.Messages[0].Content
		}

		w.Header().Set("Content-Type", "application/json")
		if payload.ResponseFormat != nil {
			idx := int(decisionCalls.Add(1)) - 1
			decisionPrompts = append(decisionPrompts, systemContent)
			respJSON, _ := json.Marshal(map[string]any{
				"model": "openai/gpt-4o-mini",
				"choices": []map[string]any{
					{
						"finish_reason": "stop",
						"message": map[string]any{
							"role":    "assistant",
							"content": decisionContents[idx],
						},
					},
				},
				"usage": map[string]any{"prompt_tokens": 30, "completion_tokens": 12, "total_tokens": 42},
			})
			_, _ = w.Write(respJSON)
			return
		}

		primaryRetryReq = systemContent
		respJSON, _ := json.Marshal(map[string]any{
			"model": "anthropic/claude-3.5-sonnet",
			"choices": []map[string]any{
				{
					"finish_reason": "stop",
					"message": map[string]any{
						"role":    "assistant",
						"content": "Orders placed before 3pm CST ship same day.",
					},
				},
			},
			"usage": map[string]any{"prompt_tokens": 70, "completion_tokens": 18, "total_tokens": 88},
		})
		_, _ = w.Write(respJSON)
	}))
	defer srv.Close()

	reg := llm.NewRegistry()
	if err := reg.Register(llm.NewOpenAICompatibleDriver(
		srv.Client(),
		llm.WithDestinationOptions(llm.WithTestServerURL(srv.URL)),
	)); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}

	snap := buildSupervisorTestSnapshot(true, models.AIProfileJEVFallbackActionHandoffHuman)
	snap.PrimaryModel.Provider.BaseURL = srv.URL + "/v1"
	snap.DecisionModel.Provider.BaseURL = srv.URL + "/v1"

	knowledge := &services.KnowledgeRetrievalResult{
		RetrievalMode: services.RetrievalModeHybrid,
		AlwaysInclude: []services.RetrievedSnippet{
			{
				ItemUUID:       str.UUID7(),
				CollectionUUID: str.UUID7(),
				Title:          "Shipping Cutoff",
				Content:        "Orders placed before 3pm CST ship same day.",
				Priority:       1,
				Source:         services.RetrievalSourceAlwaysInclude,
			},
		},
		OnDemand: []services.RetrievedChunk{
			{
				ChunkUUID:      str.UUID7(),
				ItemUUID:       str.UUID7(),
				CollectionUUID: str.UUID7(),
				ChunkIndex:     0,
				Title:          "Express Carriers",
				Content:        "DHL and FedEx express options are available.",
				Priority:       2,
				Score:          0.88,
				Source:         services.RetrievalSourceHybrid,
			},
		},
	}

	turnIn := services.JEVTurnInput{
		Snapshot: snap,
		InitialGeneration: services.PrimaryGenerationResult{
			PrimaryModelID:    snap.PrimaryModel.ID,
			PrimaryCreditTier: snap.PrimaryModel.CreditTier,
			Content:           "Your order will ship soon.",
			Usage:             llm.TokenUsage{PromptTokens: 60, CompletionTokens: 15, TotalTokens: 75},
			LatencyMS:         80,
			RetryCount:        0,
		},
		Knowledge: knowledge,
		Registry:  reg,
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	logger.Info("jev_turn_input", "input", turnIn)
	formatted := fmt.Sprintf("%v", turnIn)
	for _, sensitive := range []string{"Orders placed before 3pm CST", "DHL and FedEx express", "Shipping Cutoff"} {
		if strings.Contains(logBuf.String(), sensitive) || strings.Contains(formatted, sensitive) {
			t.Fatalf("JEVTurnInput logging/formatting leaked knowledge content %q", sensitive)
		}
	}

	res, err := services.SuperviseTurn(ctx, turnIn)
	if err != nil {
		t.Fatalf("SuperviseTurn: %v", err)
	}

	if embeddingsCalls.Load() != 0 {
		t.Fatalf("embeddingsCalls = %d, want 0 during supervision", embeddingsCalls.Load())
	}
	if decisionCalls.Load() != 2 {
		t.Fatalf("decisionCalls = %d, want 2", decisionCalls.Load())
	}
	if res.Action != services.SupervisorActionSendGenerated ||
		res.ResponseText != "Orders placed before 3pm CST ship same day." ||
		res.RegenerationCount != 1 ||
		res.RetryCount != 1 {
		t.Fatalf("unexpected SuperviseTurn result: %+v", res)
	}

	// Retry primary generation must receive the forwarded knowledge reference_data block + retry feedback.
	for _, want := range []string{
		"Be polite and concise.",
		"Guardrails:\n{\"allow_refunds\":false}",
		"<reference_data>",
		"<core_business_facts>",
		"[Shipping Cutoff]\nOrders placed before 3pm CST ship same day.",
		"<relevant_snippets>",
		"[Express Carriers]\nDHL and FedEx express options are available.",
		"Supervisor Retry Feedback:\nMention the 3pm cutoff.",
	} {
		if !strings.Contains(primaryRetryReq, want) {
			t.Fatalf("retry primary system prompt missing %q:\n%s", want, primaryRetryReq)
		}
	}

	// JEV supervisor must preserve system_prompt, guardrails, and jev_rules as sole behavior/scoring sources.
	for i, dp := range decisionPrompts {
		if !strings.Contains(dp, "Primary System Prompt:\nBe polite and concise.") ||
			!strings.Contains(dp, "Primary Guardrails:\n{\"allow_refunds\":false}") ||
			!strings.Contains(dp, "JEV Rules:\nNever promise unapproved refunds. Escalate billing disputes.") {
			t.Fatalf("decision prompt %d missing core scoring sources:\n%s", i, dp)
		}
		if strings.Contains(dp, "<reference_data>") {
			t.Fatalf("decision prompt %d should not inject reference_data:\n%s", i, dp)
		}
	}
}
