package models_test

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/models"
)

func TestAIProfileAndAgentAIConfigHelpersAndSerialization(t *testing.T) {
	if (models.AIProfile{}).TableName() != "ai_profiles" || (models.AIProfile{}).RouteKeyName() != "uuid" {
		t.Fatal("unexpected AIProfile TableName or RouteKeyName")
	}
	if (models.AgentAIConfig{}).TableName() != "agent_ai_configs" || (models.AgentAIConfig{}).RouteKeyName() != "uuid" {
		t.Fatal("unexpected AgentAIConfig TableName or RouteKeyName")
	}
	if models.AIProfileDefaultCoalesceWindowMS != 4000 {
		t.Fatalf("AIProfileDefaultCoalesceWindowMS = %d, want 4000", models.AIProfileDefaultCoalesceWindowMS)
	}
	if models.AIProfileDefaultHistoryLimit != 20 {
		t.Fatalf("AIProfileDefaultHistoryLimit = %d, want 20", models.AIProfileDefaultHistoryLimit)
	}

	if !models.IsValidAIProfileJEVFallbackAction(models.AIProfileJEVFallbackActionHandoffHuman) ||
		!models.IsValidAIProfileJEVFallbackAction(models.AIProfileJEVFallbackActionApprove) ||
		models.IsValidAIProfileJEVFallbackAction("escalate") {
		t.Fatal("unexpected IsValidAIProfileJEVFallbackAction result")
	}
	if !models.IsValidAIProfileMediaPolicy(models.AIProfileMediaPolicyHandoffHuman) ||
		!models.IsValidAIProfileMediaPolicy(models.AIProfileMediaPolicyAskText) ||
		!models.IsValidAIProfileMediaPolicy(models.AIProfileMediaPolicyAnalyzeWithAI) ||
		models.IsValidAIProfileMediaPolicy("ignore") {
		t.Fatal("unexpected IsValidAIProfileMediaPolicy result")
	}

	now := time.Date(2026, 12, 26, 17, 0, 0, 0, time.UTC)
	userID := int64(88)
	profile := models.AIProfile{
		ID:                10,
		TenantID:          20,
		UUID:              "019442a0-7f5b-7c10-9a2e-111122334455",
		Name:              "Support Assistant",
		SystemPrompt:      "Be concise.",
		JEVFallbackAction: models.AIProfileJEVFallbackActionHandoffHuman,
		MediaPolicy:       models.AIProfileMediaPolicyHandoffHuman,
		CoalesceWindowMS:  models.AIProfileDefaultCoalesceWindowMS,
		HistoryLimit:      models.AIProfileDefaultHistoryLimit,
		PrimaryModelID:    30,
		IsActive:          true,
		CreatedAt:         now,
		UpdatedAt:         now,
	}

	profileJSON, err := jsonv2.Marshal(profile)
	if err != nil {
		t.Fatalf("jsonv2.Marshal(AIProfile) error = %v", err)
	}

	var decodedProfile map[string]any
	if err := json.Unmarshal(profileJSON, &decodedProfile); err != nil {
		t.Fatalf("json.Unmarshal(AIProfile) error = %v", err)
	}
	for _, forbidden := range []string{"id", "tenant_id", "primary_model_id", "decision_model_id"} {
		if _, exists := decodedProfile[forbidden]; exists {
			t.Fatalf("forbidden field %q exposed in AIProfile JSON: %s", forbidden, profileJSON)
		}
	}
	guardrails, ok := decodedProfile["guardrails"].(map[string]any)
	if !ok || len(guardrails) != 0 {
		t.Fatalf("expected empty guardrails object {}, got %#v", decodedProfile["guardrails"])
	}

	guardedProfile := profile
	guardedProfile.Guardrails = db.NewJSON(map[string]any{
		"max_discount_pct": 10,
		"allow_refunds":    false,
	})
	guardedProfileJSON, err := guardedProfile.MarshalJSON()
	if err != nil {
		t.Fatalf("guardedProfile.MarshalJSON() error = %v", err)
	}
	var decodedGuardedProfile map[string]any
	if err := json.Unmarshal(guardedProfileJSON, &decodedGuardedProfile); err != nil {
		t.Fatalf("json.Unmarshal(guardedProfile) error = %v", err)
	}
	nonEmptyGuardrails, ok := decodedGuardedProfile["guardrails"].(map[string]any)
	if !ok || len(nonEmptyGuardrails) != 2 ||
		nonEmptyGuardrails["max_discount_pct"] != float64(10) ||
		nonEmptyGuardrails["allow_refunds"] != false {
		t.Fatalf("expected non-empty guardrails preserved after MarshalJSON(), got %#v", decodedGuardedProfile["guardrails"])
	}

	agent := models.Agent{
		ID:          77,
		TenantID:    20,
		UUID:        "019442a0-7f5b-7c10-9a2e-666677778888",
		Kind:        models.AgentKindAI,
		UserID:      &userID,
		DisplayName: "Sofia AI",
		IsActive:    true,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	cfg := models.AgentAIConfig{
		ID:          55,
		TenantID:    20,
		UUID:        "019442a0-7f5b-7c10-9a2e-999900001111",
		AgentID:     77,
		AIProfileID: 10,
		Overrides:   db.NewJSON(map[string]any{"temperature": 0.1}),
		CreatedAt:   now,
		UpdatedAt:   now,
		Agent:       &agent,
		AIProfile:   &profile,
	}

	cfgJSON, err := jsonv2.Marshal(cfg)
	if err != nil {
		t.Fatalf("jsonv2.Marshal(AgentAIConfig) error = %v", err)
	}
	var decodedCfg map[string]any
	if err := json.Unmarshal(cfgJSON, &decodedCfg); err != nil {
		t.Fatalf("json.Unmarshal(AgentAIConfig) error = %v", err)
	}
	for _, forbidden := range []string{"id", "tenant_id", "agent_id", "ai_profile_id"} {
		if _, exists := decodedCfg[forbidden]; exists {
			t.Fatalf("forbidden field %q exposed in AgentAIConfig JSON: %s", forbidden, cfgJSON)
		}
	}
	overrides, ok := decodedCfg["overrides"].(map[string]any)
	if !ok || len(overrides) != 1 || overrides["temperature"] != 0.1 {
		t.Fatalf("expected overrides {\"temperature\": 0.1} after MarshalJSON(), got %#v", decodedCfg["overrides"])
	}
	agentMap, ok := decodedCfg["agent"].(map[string]any)
	if !ok {
		t.Fatalf("expected sanitized agent object in AgentAIConfig JSON: %s", cfgJSON)
	}
	for _, forbidden := range []string{"id", "tenant_id", "user_id"} {
		if _, exists := agentMap[forbidden]; exists {
			t.Fatalf("forbidden field %q exposed in nested Agent JSON: %s", forbidden, cfgJSON)
		}
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	logger.Info("ai config", "profile", profile, "config", cfg)
	logOut := logBuf.String()
	if strings.Contains(logOut, `"id":`) || strings.Contains(logOut, `"tenant_id":`) || strings.Contains(logOut, `"agent_id":`) {
		t.Fatalf("structured log leaked internal IDs: %s", logOut)
	}
}
