package models_test

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/models"
)

func TestAITurnLogHelpersSanitizationAndSerialization(t *testing.T) {
	if (models.AITurnLog{}).TableName() != "ai_turn_logs" || (models.AITurnLog{}).RouteKeyName() != "uuid" {
		t.Fatal("unexpected AITurnLog TableName or RouteKeyName")
	}

	validOutcomes := []string{
		models.AITurnLogOutcomeSent,
		models.AITurnLogOutcomeHandoffHuman,
		models.AITurnLogOutcomeAskText,
		models.AITurnLogOutcomeSkippedPreturn,
		models.AITurnLogOutcomeDiscardedRace,
		models.AITurnLogOutcomeFallbackHandoff,
		models.AITurnLogOutcomeError,
	}
	for _, outcome := range validOutcomes {
		if !models.IsValidAITurnLogOutcome(outcome) {
			t.Fatalf("expected IsValidAITurnLogOutcome(%q)=true", outcome)
		}
	}
	for _, invalid := range []string{"", "approved", "unknown", "SENT"} {
		if models.IsValidAITurnLogOutcome(invalid) {
			t.Fatalf("expected IsValidAITurnLogOutcome(%q)=false", invalid)
		}
	}

	if !models.IsValidAITurnLogRetryCount(0) || !models.IsValidAITurnLogRetryCount(1) {
		t.Fatal("expected retry_count 0 and 1 to be valid")
	}
	for _, invalid := range []int{-1, 2, 3, 10} {
		if models.IsValidAITurnLogRetryCount(invalid) {
			t.Fatalf("expected IsValidAITurnLogRetryCount(%d)=false", invalid)
		}
	}

	for _, mode := range []string{
		models.AITurnLogRetrievalModeNone,
		models.AITurnLogRetrievalModeAlwaysOnly,
		models.AITurnLogRetrievalModeHybrid,
		models.AITurnLogRetrievalModeLexicalFallback,
	} {
		if !models.IsValidAITurnLogRetrievalMode(mode) {
			t.Fatalf("expected IsValidAITurnLogRetrievalMode(%q)=true", mode)
		}
	}
	for _, invalid := range []string{"", "vector_only", "HYBRID"} {
		if models.IsValidAITurnLogRetrievalMode(invalid) {
			t.Fatalf("expected IsValidAITurnLogRetrievalMode(%q)=false", invalid)
		}
	}

	if got := models.SanitizeAITurnLogError("  \n\t "); got != nil {
		t.Fatalf("expected nil sanitized error for blank string, got %q", *got)
	}

	rawErr := "openrouter 401 https://user:topsecret@openrouter.ai/api/v1 " +
		"Authorization: Bearer sk-or-v1-abc123def456789 " +
		"x-api-key: raw-header-secret " +
		`{"api_key":"json-secret-val","tenant_id":42,"conversation_id":77,"id":999} ` +
		"tenant_id=42 primary_model_id=18\ncontrol\tchars"
	sanitized := models.SanitizeAITurnLogError(rawErr)
	if sanitized == nil {
		t.Fatal("expected non-nil sanitized error")
	}
	for _, leaked := range []string{
		"user:topsecret",
		"sk-or-v1-abc123def456789",
		"raw-header-secret",
		"json-secret-val",
		":42",
		":77",
		":999",
		"=42",
		"=18",
		"\n",
		"\t",
	} {
		if strings.Contains(*sanitized, leaked) {
			t.Fatalf("SanitizeAITurnLogError leaked %q in %q", leaked, *sanitized)
		}
	}
	if !strings.Contains(*sanitized, "openrouter 401") || !strings.Contains(*sanitized, "[REDACTED]") {
		t.Fatalf("unexpected sanitized error format: %q", *sanitized)
	}
	if strings.Contains(*sanitized, "[REDACTED]]") {
		t.Fatalf("SanitizeAITurnLogError emitted double bracket in %q", *sanitized)
	}
	if !strings.Contains(*sanitized, "Authorization: [REDACTED] x-api-key: [REDACTED]") {
		t.Fatalf("expected clean Authorization and x-api-key redaction in %q", *sanitized)
	}

	longRaw := strings.Repeat("x", 700)
	sanitizedLong := models.SanitizeAITurnLogError(longRaw)
	if sanitizedLong == nil || len([]rune(*sanitizedLong)) != 500 || !strings.HasSuffix(*sanitizedLong, "...") {
		t.Fatalf("expected truncated 500-rune sanitized error, got %v", sanitizedLong)
	}

	rawPayloadsAndEdgeCases := []struct {
		name              string
		raw               string
		mustContain       []string
		mustNotContain    []string
		wantRedactedCount int
	}{
		{
			name: "raw provider JSON error payload retains summary only",
			raw:  `provider 400: {"error":{"message":"Customer prompt leaked here","type":"invalid_request_error"}}`,
			mustContain: []string{
				"provider 400:",
				"[REDACTED]",
			},
			mustNotContain: []string{
				"Customer prompt leaked here",
				"invalid_request_error",
				`"error"`,
			},
		},
		{
			name: "raw provider JSON choices payload",
			raw:  `decode provider response: {"id":"chatcmpl-123","choices":[{"index":0,"message":{"role":"assistant","content":"Private customer reply"}}]}`,
			mustContain: []string{
				"decode provider response:",
				"[REDACTED]",
			},
			mustNotContain: []string{
				"chatcmpl-123",
				"Private customer reply",
				`"choices"`,
			},
		},
		{
			name: "raw provider JSON array and truncated JSON payloads",
			raw:  `gemini 429: [{"error":{"code":429,"message":"Quota exceeded"}}] fallback: {"error":{"message":"truncated payload`,
			mustContain: []string{
				"gemini 429:",
				"fallback:",
				"[REDACTED]",
			},
			mustNotContain: []string{
				"Quota exceeded",
				"truncated payload",
				`"error"`,
			},
		},
		{
			name: "raw provider HTML error body",
			raw:  `openrouter 502 Bad Gateway: <!DOCTYPE html><html><head><title>502 Bad Gateway</title></head><body><h1>Cloudflare Ray ID: 999</h1></body></html>`,
			mustContain: []string{
				"openrouter 502 Bad Gateway:",
				"[REDACTED]",
			},
			mustNotContain: []string{
				"<!DOCTYPE",
				"<html",
				"Cloudflare Ray ID",
				"</body>",
			},
		},
		{
			name: "raw provider HTML fragment body",
			raw:  `provider 503: <h1>Service Unavailable</h1><p>Upstream overloaded</p>`,
			mustContain: []string{
				"provider 503:",
				"[REDACTED]",
			},
			mustNotContain: []string{
				"<h1>",
				"Service Unavailable",
				"Upstream overloaded",
			},
		},
		{
			name: "quoted Authorization and x-api-key headers do not leak trailing words",
			raw:  `upstream failed Authorization: "Bearer super secret" x-api-key: "two word secret" Authorization: 'Basic another secret'`,
			mustContain: []string{
				"upstream failed",
				"Authorization: [REDACTED]",
				"x-api-key: [REDACTED]",
			},
			mustNotContain: []string{
				"super",
				"secret",
				"two",
				"word",
				"another",
			},
		},
		{
			name: "escaped quotes in JSON secrets do not leak trailing fragments",
			raw:  `payload {"api_key":"abc\"def"} partial "api_key":"ghi\"jkl" done`,
			mustContain: []string{
				"payload",
				"[REDACTED]",
				"done",
			},
			mustNotContain: []string{
				"abc",
				`def"`,
				"def",
				"ghi",
				`jkl"`,
				"jkl",
			},
		},
		{
			name: "assigned_agent_id redacted in JSON and KV formats",
			raw:  `route error {"assigned_agent_id":88} assigned_agent_id=91 assigned_agent_id="92"`,
			mustContain: []string{
				"route error",
				"assigned_agent_id=[REDACTED]",
			},
			mustNotContain: []string{
				"88",
				"91",
				"92",
			},
		},
		{
			name: "Cookie and Set-Cookie headers and cookie= and bearer authorization redacted case-insensitively",
			raw: "upstream 401\nCookie: session_id=sec123; csrf=tok456\n" +
				"set-cookie: _cfuvid=abc999; Expires=Wed, 21 Oct 2026 07:28:00 GMT; Path=/; HttpOnly; SameSite=Lax\n" +
				"Set-Cookie: sid_mix=mix111; Path=/; Secure\n" +
				"SET-COOKIE: sid=xyz789; Secure cookie=val123 cOoKiE=mix222 COOKIE=\"quoted secret\" set_cookie=other999&keep=ok\n" +
				"authorization: bearer lower-bearer-tok AUTHORIZATION: BEARER UPPER-BEARER-TOK bearer mixedCaseTok",
			mustContain: []string{
				"upstream 401",
				"Cookie: [REDACTED]",
				"set-cookie: [REDACTED]",
				"Set-Cookie: [REDACTED]",
				"SET-COOKIE: [REDACTED]",
				"cookie=[REDACTED]",
				"cOoKiE=[REDACTED]",
				"COOKIE=[REDACTED]",
				"set_cookie=[REDACTED]&keep=ok",
				"authorization: [REDACTED]",
				"AUTHORIZATION: [REDACTED]",
				"bearer [REDACTED]",
			},
			mustNotContain: []string{
				"sec123",
				"tok456",
				"abc999",
				"mix111",
				"xyz789",
				"val123",
				"mix222",
				"quoted secret",
				"other999",
				"lower-bearer-tok",
				"UPPER-BEARER-TOK",
				"mixedCaseTok",
				"HttpOnly",
				"[REDACTED]]",
			},
		},
		{
			name: "nested HTML collapses to a single [REDACTED] without closing-tag residue",
			raw:  `provider 502: <div><div><p>Bad Gateway</p><div>Ray ID: 123</div></div></div> (retryable)`,
			mustContain: []string{
				"provider 502: [REDACTED] (retryable)",
			},
			mustNotContain: []string{
				"<div>",
				"</div>",
				"</p>",
				"Bad Gateway",
				"Ray ID",
				"[REDACTED]]",
			},
			wantRedactedCount: 1,
		},
		{
			name: "truncated and unclosed HTML collapses cleanly without leaking",
			raw:  `openrouter 503: <html><head><meta charset="utf-8"><title>503</title></head><body><div><div><h1>Upstream overloaded`,
			mustContain: []string{
				"openrouter 503: [REDACTED]",
			},
			mustNotContain: []string{
				"<html",
				"<div",
				"<h1",
				"Upstream overloaded",
				"[REDACTED]]",
			},
		},
		{
			name: "truncated HTML mid-tag and script/style tags collapse cleanly",
			raw:  `edge error: <div><script>if (a < b) { secret("x"); }</script><span class="err`,
			mustContain: []string{
				"edge error: [REDACTED]",
			},
			mustNotContain: []string{
				"<div",
				"<script",
				"<span",
				"secret",
				"[REDACTED]]",
			},
		},
		{
			name: "non-HTML angle brackets are preserved",
			raw:  `upstream decode failed: expected <nil> with count < 10 and rate > 5`,
			mustContain: []string{
				"upstream decode failed: expected <nil> with count < 10 and rate > 5",
			},
			mustNotContain: []string{
				"[REDACTED]",
			},
		},
		{
			name: "redaction markers never produce [REDACTED]] across headers, KV, URLs, and pre-redacted values",
			raw:  `Authorization: Bearer sk-or-v1-secret123456 password=sk-or-v1-secret654321 secret=https://user:pass@example.com/path token=[REDACTED] tenant_id=[REDACTED]`,
			mustContain: []string{
				"Authorization: [REDACTED]",
				"password=[REDACTED]",
				"secret=[REDACTED]",
				"token=[REDACTED]",
				"tenant_id=[REDACTED]",
			},
			mustNotContain: []string{
				"[REDACTED]]",
				"sk-or-v1-secret123456",
				"sk-or-v1-secret654321",
				"user:pass",
				"@example.com",
			},
		},
	}

	for _, tc := range rawPayloadsAndEdgeCases {
		t.Run(tc.name, func(t *testing.T) {
			got := models.SanitizeAITurnLogError(tc.raw)
			if got == nil {
				t.Fatalf("expected non-nil sanitized error for %q", tc.raw)
			}
			for _, want := range tc.mustContain {
				if !strings.Contains(*got, want) {
					t.Fatalf("expected sanitized error %q to contain %q", *got, want)
				}
			}
			for _, forbidden := range tc.mustNotContain {
				if strings.Contains(*got, forbidden) {
					t.Fatalf("sanitized error %q leaked %q", *got, forbidden)
				}
			}
			if tc.wantRedactedCount > 0 {
				if count := strings.Count(*got, "[REDACTED]"); count != tc.wantRedactedCount {
					t.Fatalf("sanitized error %q has %d [REDACTED] markers, want %d", *got, count, tc.wantRedactedCount)
				}
			}
		})
	}

	now := time.Date(2026, 12, 26, 20, 0, 0, 0, time.UTC)
	triggerID := int64(101)
	responseID := int64(102)
	agentID := int64(103)
	profileID := int64(104)
	primaryModelID := int64(105)
	decisionModelID := int64(106)
	userID := int64(107)
	providerSecret := "enc-super-secret-provider-key"
	rawMsgErr := "raw message secret sk-or-v1-msgsecret999"
	rawTurnErr := "raw provider failure Bearer sk-or-v1-turnsecret999 tenant_id=20"
	verdict := "approved"
	primaryTier := models.AIModelCreditTier5x
	decisionTier := models.AIModelCreditTier1x
	reason := "jev_approved"
	pPrompt, pComp, dPrompt, dComp, totalTok := 120, 45, 30, 10, 205
	pLat, dLat, totalLat := 410, 130, 540

	provider := models.AIProvider{
		ID:              108,
		TenantID:        20,
		UUID:            "019442a0-7f5b-7c10-9a2e-000000000108",
		Name:            "OpenRouter",
		Driver:          models.AIProviderDriverOpenAICompatible,
		BaseURL:         "https://openrouter.ai/api/v1",
		EncryptedAPIKey: &providerSecret,
		IsActive:        true,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	primaryModel := models.AIModel{
		ID:           primaryModelID,
		TenantID:     20,
		UUID:         "019442a0-7f5b-7c10-9a2e-000000000105",
		AIProviderID: provider.ID,
		Name:         "Primary",
		ModelSlug:    "openai/gpt-4o",
		CreditTier:   models.AIModelCreditTier5x,
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
		Provider:     &provider,
	}
	decisionModel := models.AIModel{
		ID:           decisionModelID,
		TenantID:     20,
		UUID:         "019442a0-7f5b-7c10-9a2e-000000000106",
		AIProviderID: provider.ID,
		Name:         "Decision",
		ModelSlug:    "openai/gpt-4o-mini",
		CreditTier:   models.AIModelCreditTier1x,
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
		Provider:     &provider,
	}
	profile := models.AIProfile{
		ID:              profileID,
		TenantID:        20,
		UUID:            "019442a0-7f5b-7c10-9a2e-000000000104",
		Name:            "Support AI",
		PrimaryModelID:  primaryModelID,
		DecisionModelID: &decisionModelID,
		IsActive:        true,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	agent := models.Agent{
		ID:          agentID,
		TenantID:    20,
		UUID:        "019442a0-7f5b-7c10-9a2e-000000000103",
		Kind:        models.AgentKindAI,
		UserID:      &userID,
		DisplayName: "Sofia AI",
		IsActive:    true,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	conv := models.Conversation{
		ID:              30,
		TenantID:        20,
		UUID:            "019442a0-7f5b-7c10-9a2e-000000000030",
		InboxID:         40,
		ContactID:       50,
		AssignedAgentID: &agentID,
		Status:          models.ConversationStatusOpen,
		InteractionType: models.ConversationInteractionTypeDirectMessage,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	triggerMsg := models.Message{
		ID:             triggerID,
		TenantID:       20,
		UUID:           "019442a0-7f5b-7c10-9a2e-000000000101",
		ConversationID: 30,
		Direction:      models.MessageDirectionInbound,
		SenderType:     models.MessageSenderTypeContact,
		Body:           "Hello",
		DeliveryStatus: models.MessageDeliveryStatusSent,
		LastError:      &rawMsgErr,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	responseMsg := models.Message{
		ID:             responseID,
		TenantID:       20,
		UUID:           "019442a0-7f5b-7c10-9a2e-000000000102",
		ConversationID: 30,
		Direction:      models.MessageDirectionOutbound,
		SenderType:     models.MessageSenderTypeAgent,
		SenderAgentID:  &agentID,
		Body:           "Hi!",
		DeliveryStatus: models.MessageDeliveryStatusSent,
		LastError:      &rawMsgErr,
		CreatedAt:      now,
		UpdatedAt:      now,
		SenderAgent:    &agent,
	}
	tenant := models.Tenant{
		ID:           20,
		UUID:         "019442a0-7f5b-7c10-9a2e-000000000020",
		Name:         "Acme",
		Slug:         "acme",
		BrandPrimary: "#111111",
		BrandAccent:  "#222222",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	turnLog := models.AITurnLog{
		ID:                       900,
		TenantID:                 20,
		UUID:                     "019442a0-7f5b-7c10-9a2e-000000000900",
		ConversationID:           30,
		TriggerMessageID:         &triggerID,
		ResponseMessageID:        &responseID,
		AgentID:                  &agentID,
		AIProfileID:              &profileID,
		PrimaryModelID:           &primaryModelID,
		DecisionModelID:          &decisionModelID,
		Outcome:                  models.AITurnLogOutcomeSent,
		JEVVerdict:               &verdict,
		RetryCount:               models.AITurnLogRetryOnce,
		PrimaryPromptTokens:      &pPrompt,
		PrimaryCompletionTokens:  &pComp,
		DecisionPromptTokens:     &dPrompt,
		DecisionCompletionTokens: &dComp,
		TotalTokens:              &totalTok,
		EmbeddingPromptTokens:    19,
		PrimaryLatencyMS:         &pLat,
		DecisionLatencyMS:        &dLat,
		TotalLatencyMS:           &totalLat,
		EmbeddingLatencyMS:       45,
		RetrievalLatencyMS:       62,
		PrimaryCreditTier:        &primaryTier,
		DecisionCreditTier:       &decisionTier,
		RetrievalMode:            ptrString(models.AITurnLogRetrievalModeHybrid),
		RetrievedChunks: db.NewJSON([]models.AITurnLogRetrievedChunk{
			{
				ItemUUID:       "019442a0-7f5b-7c10-9a2e-000000000701",
				CollectionUUID: "019442a0-7f5b-7c10-9a2e-000000000601",
				ChunkIndex:     2,
				Source:         "hybrid",
				Score:          0.934,
			},
		}),
		Reason:          &reason,
		LastError:       &rawTurnErr,
		CreatedAt:       now,
		Tenant:          &tenant,
		Conversation:    &conv,
		TriggerMessage:  &triggerMsg,
		ResponseMessage: &responseMsg,
		Agent:           &agent,
		AIProfile:       &profile,
		PrimaryModel:    &primaryModel,
		DecisionModel:   &decisionModel,
	}

	rawV1, err := json.Marshal(turnLog)
	if err != nil {
		t.Fatalf("json.Marshal(AITurnLog) error = %v", err)
	}
	rawV2, err := jsonv2.Marshal(turnLog)
	if err != nil {
		t.Fatalf("jsonv2.Marshal(AITurnLog) error = %v", err)
	}

	for name, raw := range map[string][]byte{"json": rawV1, "jsonv2": rawV2} {
		s := string(raw)
		for _, forbiddenVal := range []string{
			providerSecret,
			rawTurnErr,
			rawMsgErr,
			"sk-or-v1-turnsecret999",
			"sk-or-v1-msgsecret999",
			`"encrypted_api_key"`,
			`"last_error"`,
			`"tenant_id"`,
			`"conversation_id"`,
			`"trigger_message_id"`,
			`"response_message_id"`,
			`"agent_id"`,
			`"ai_profile_id"`,
			`"primary_model_id"`,
			`"decision_model_id"`,
			`"sender_agent_id"`,
			`"user_id"`,
			`"inbox_id"`,
			`"contact_id"`,
			`"assigned_agent_id"`,
			`"id"`,
		} {
			if strings.Contains(s, forbiddenVal) {
				t.Fatalf("%s serialization leaked %q: %s", name, forbiddenVal, s)
			}
		}

		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("json.Unmarshal(%s) error = %v", name, err)
		}
		for _, forbiddenTop := range []string{"updated_at", "last_error", "id", "tenant_id", "conversation_id"} {
			if _, exists := decoded[forbiddenTop]; exists {
				t.Fatalf("%s top-level JSON exposed %q: %s", name, forbiddenTop, s)
			}
		}
		for _, expectedKey := range []string{
			"uuid",
			"outcome",
			"jev_verdict",
			"retry_count",
			"primary_prompt_tokens",
			"primary_completion_tokens",
			"decision_prompt_tokens",
			"decision_completion_tokens",
			"total_tokens",
			"embedding_prompt_tokens",
			"primary_latency_ms",
			"decision_latency_ms",
			"total_latency_ms",
			"embedding_latency_ms",
			"retrieval_latency_ms",
			"primary_credit_tier",
			"decision_credit_tier",
			"retrieval_mode",
			"retrieved_chunks",
			"reason",
			"created_at",
		} {
			if _, ok := decoded[expectedKey]; !ok {
				t.Fatalf("%s serialization missing key %q: %s", name, expectedKey, s)
			}
		}

		chunks, ok := decoded["retrieved_chunks"].([]any)
		if !ok || len(chunks) != 1 {
			t.Fatalf("%s expected 1 retrieved_chunks entry, got %#v", name, decoded["retrieved_chunks"])
		}
		chunkMap, ok := chunks[0].(map[string]any)
		if !ok || len(chunkMap) != 5 {
			t.Fatalf("%s retrieved_chunks entry must contain exactly 5 keys, got %#v", name, chunks[0])
		}
		for _, expectedChunkKey := range []string{"item_uuid", "collection_uuid", "chunk_index", "source", "score"} {
			if _, exists := chunkMap[expectedChunkKey]; !exists {
				t.Fatalf("%s retrieved_chunks entry missing %q: %#v", name, expectedChunkKey, chunkMap)
			}
		}
	}

	emptyTurnLog := models.AITurnLog{
		UUID:      "019442a0-7f5b-7c10-9a2e-000000000901",
		Outcome:   models.AITurnLogOutcomeSkippedPreturn,
		CreatedAt: now,
	}
	emptyRaw, err := jsonv2.Marshal(emptyTurnLog)
	if err != nil {
		t.Fatalf("jsonv2.Marshal(emptyTurnLog) error = %v", err)
	}
	var decodedEmpty map[string]any
	if err := json.Unmarshal(emptyRaw, &decodedEmpty); err != nil {
		t.Fatalf("json.Unmarshal(emptyTurnLog) error = %v", err)
	}
	emptyChunks, ok := decodedEmpty["retrieved_chunks"].([]any)
	if !ok || len(emptyChunks) != 0 {
		t.Fatalf("expected empty retrieved_chunks array [], got %#v", decodedEmpty["retrieved_chunks"])
	}

	var textBuf, jsonBuf bytes.Buffer
	slog.New(slog.NewTextHandler(&textBuf, nil)).Info("ai turn", "turn_log", turnLog)
	slog.New(slog.NewJSONHandler(&jsonBuf, nil)).Info("ai turn", "turn_log", turnLog)
	formatted := fmt.Sprintf("%v | %+v | %#v", turnLog, turnLog, turnLog)

	for name, out := range map[string]string{
		"slog text": textBuf.String(),
		"slog json": jsonBuf.String(),
		"fmt":       formatted,
	} {
		for _, forbidden := range []string{
			providerSecret,
			rawTurnErr,
			"sk-or-v1-turnsecret999",
			"encrypted_api_key",
			"last_error",
			`"id":`,
			"id=900",
			"tenant_id",
			"conversation_id",
			"trigger_message_id",
			"response_message_id",
			"agent_id",
			"ai_profile_id",
			"primary_model_id",
			"decision_model_id",
		} {
			if strings.Contains(out, forbidden) {
				t.Fatalf("%s leaked %q: %s", name, forbidden, out)
			}
		}
	}
	if !strings.Contains(jsonBuf.String(), `"retrieval_mode":"hybrid"`) ||
		!strings.Contains(jsonBuf.String(), `"embedding_prompt_tokens":19`) ||
		!strings.Contains(jsonBuf.String(), `"retrieved_chunk_count":1`) {
		t.Fatalf("slog json missing RAG telemetry attributes: %s", jsonBuf.String())
	}
}

func TestAITurnLogImmutableHooksAndCreatingValidation(t *testing.T) {
	ctx := newAIModelsTestClient(t).Context()

	entry := models.AITurnLog{
		Outcome:               models.AITurnLogOutcomeSent,
		RetryCount:            models.AITurnLogRetryNone,
		EmbeddingPromptTokens: 10,
		EmbeddingLatencyMS:    20,
		RetrievalLatencyMS:    30,
		RetrievalMode:         ptrString(models.AITurnLogRetrievalModeHybrid),
	}
	if err := entry.Creating(ctx); err != nil {
		t.Fatalf("AITurnLog.Creating() error = %v", err)
	}
	if strings.TrimSpace(entry.UUID) == "" {
		t.Fatal("expected AITurnLog.Creating() to populate UUID")
	}
	if entry.CreatedAt.IsZero() {
		t.Fatal("expected AITurnLog.Creating() to populate CreatedAt")
	}

	if err := entry.Updating(ctx, db.Values{"outcome": models.AITurnLogOutcomeError}); !errors.Is(err, models.ErrAITurnLogImmutable) {
		t.Fatalf("AITurnLog.Updating() error = %v, want ErrAITurnLogImmutable", err)
	}
	if err := entry.Deleting(ctx); !errors.Is(err, models.ErrAITurnLogImmutable) {
		t.Fatalf("AITurnLog.Deleting() error = %v, want ErrAITurnLogImmutable", err)
	}

	badTelemetry := models.AITurnLog{
		Outcome:               models.AITurnLogOutcomeSent,
		EmbeddingPromptTokens: -1,
	}
	if err := badTelemetry.Creating(ctx); !errors.Is(err, models.ErrInvalidAITurnLogTelemetry) {
		t.Fatalf("negative embedding_prompt_tokens err = %v, want ErrInvalidAITurnLogTelemetry", err)
	}

	badMode := models.AITurnLog{
		Outcome:       models.AITurnLogOutcomeSent,
		RetrievalMode: ptrString("vector_only"),
	}
	if err := badMode.Creating(ctx); !errors.Is(err, models.ErrInvalidAITurnLogRetrievalMode) {
		t.Fatalf("invalid retrieval_mode err = %v, want ErrInvalidAITurnLogRetrievalMode", err)
	}
}

func ptrString(v string) *string {
	return &v
}
