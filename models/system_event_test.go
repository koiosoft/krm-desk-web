package models_test

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"app/models"
)

func TestSystemEventCatalogueAndValidation(t *testing.T) {
	want := []string{
		models.SystemEventInactivityAbandoned,
		models.SystemEventReopenHumanToBot,
		models.SystemEventHumanTakeover,
		models.SystemEventReturnToAI,
		models.SystemEventAgentAssigned,
		models.SystemEventJEVHandoff,
		models.SystemEventMediaPolicyHandoff,
		models.SystemEventAIFallbackHandoff,
	}
	wantValues := []string{
		"inactivity_abandoned",
		"reopen_human_to_bot",
		"human_takeover",
		"return_to_ai",
		"agent_assigned",
		"jev_handoff",
		"media_policy_handoff",
		"ai_fallback_handoff",
	}

	if !reflect.DeepEqual(want, wantValues) {
		t.Fatalf("unexpected constant values: got %v, want %v", want, wantValues)
	}

	got := models.SupportedSystemEventCodes()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SupportedSystemEventCodes() = %v, want %v", got, want)
	}

	// Mutating returned slice must not affect subsequent calls.
	got[0] = "tampered"
	if again := models.SupportedSystemEventCodes(); !reflect.DeepEqual(again, want) {
		t.Fatalf("SupportedSystemEventCodes() leaked mutation: got %v, want %v", again, want)
	}

	for _, code := range want {
		if !models.IsValidSystemEventCode(code) {
			t.Errorf("IsValidSystemEventCode(%q) = false, want true", code)
		}

		sanitized, ok := models.SanitizeSystemEventCode("  " + code + "\n")
		if !ok || sanitized != code {
			t.Errorf("SanitizeSystemEventCode(%q) = (%q, %v), want (%q, true)", code, sanitized, ok, code)
		}
	}

	for _, invalid := range []string{
		"",
		"   \t\n",
		"HUMAN_TAKEOVER",
		"reopen_bounce",
		"unknown_event",
		"human_takeover_extra",
	} {
		if models.IsValidSystemEventCode(invalid) {
			t.Errorf("IsValidSystemEventCode(%q) = true, want false", invalid)
		}
		if sanitized, ok := models.SanitizeSystemEventCode(invalid); ok || sanitized != "" {
			t.Errorf("SanitizeSystemEventCode(%q) = (%q, %v), want (\"\", false)", invalid, sanitized, ok)
		}
	}
}

func TestSanitizeSystemParamsWhitelistTrimCapAndRedaction(t *testing.T) {
	if got := models.SanitizeSystemParams(nil); len(got) != 0 {
		t.Fatalf("expected empty map for nil input, got %v", got)
	}

	raw := map[string]any{
		"agent_name":          "  Primary\tSupport\nTeam  ",
		"agent_id":            42,
		"user_id":             99,
		"tenant_id":           1,
		"conversation_id":     77,
		"ai_profile_id":       5,
		"encrypted_config":    "secret-cipher",
		"encrypted_api_key":   "secret-api-cipher",
		"webhook_secret":      "whsec_topsecret",
		"storage_path":        "tenants/1/conversations/2/a.png",
		"body":                "must not leak into params",
		"control_event":       "must not leak into params",
		"ai_pause_reason":     "must not leak into params",
		"unknown_extra_param": "ignored",
	}

	got := models.SanitizeSystemParams(raw)
	if len(got) != 1 {
		t.Fatalf("expected exactly 1 whitelisted key, got %v", got)
	}
	if got["agent_name"] != "Primary Support Team" {
		t.Fatalf("unexpected sanitized agent_name: %q", got["agent_name"])
	}

	reasonCases := []struct {
		name   string
		input  string
		leaked string
	}{
		{"url_credentials", "Upstream failed https://user:topsecret@api.example.com", "user:topsecret"},
		{"bearer_token", "Authorization: Bearer sk-or-v1-secret123456", "sk-or-v1-secret123456"},
		{"webhook_secret", "webhook_secret=whsec_supersecret99", "whsec_supersecret99"},
		{"encrypted_config", "encrypted_config=enc_blob_123", "enc_blob_123"},
		{"encrypted_api_key", "encrypted_api_key=enc_key_456", "enc_key_456"},
		{"encrypted_escaped_quote", `encrypted_blob="foo\"secret"`, "secret"},
		{"encrypted_redacted_vector_suffix", "encrypted_blob=[0.1,0.2,0.3,0.4]secret", "secret"},
		{"external_message_id_url", "external_message_id=https://user:pass@host/id123", "id123"},
		{"tenant_id", "tenant_id=42", "=42"},
		{"agent_id", "agent_id=7", "=7"},
		{"user_id", "user_id=9", "=9"},
		{"ai_profile_id", "ai_profile_id=3", "=3"},
		{"external_message_id", "external_message_id=wamid.123", "wamid.123"},
		{"external_message_id_escaped_quote", `external_message_id="wamid.\"123"`, "123"},
		{"unix_disk_path", "/var/app/secret.pem", "/var/app/secret.pem"},
		{"storage_path", "storage/app/private/doc.pdf", "storage/app/private/doc.pdf"},
		{"tenant_path", "tenants/12/conversations/34/file.png", "tenants/12/conversations/34/file.png"},
		{"windows_disk_path", `C:\secrets\key.txt`, `C:\secrets\key.txt`},
		{"raw_vector", "[0.1234,-0.5678,0.9101,-0.1112]", "0.1234,-0.5678"},
	}

	for _, tc := range reasonCases {
		t.Run("reason/"+tc.name, func(t *testing.T) {
			if utf8.RuneCountInString(tc.input) >= models.MaxSystemParamRunes {
				t.Fatalf("test input for %s must be under %d runes", tc.name, models.MaxSystemParamRunes)
			}
			sanitized := models.SanitizeSystemParams(map[string]any{"reason": tc.input})
			reason := sanitized["reason"]
			if utf8.RuneCountInString(reason) > models.MaxSystemParamRunes {
				t.Fatalf("reason exceeds %d runes: %d (%q)", models.MaxSystemParamRunes, utf8.RuneCountInString(reason), reason)
			}
			if strings.Contains(reason, tc.leaked) {
				t.Fatalf("reason leaked sensitive token %q in %q", tc.leaked, reason)
			}
			if !strings.Contains(reason, "[REDACTED]") {
				t.Fatalf("expected [REDACTED] marker in sanitized reason %q", reason)
			}
		})
	}

	// Non-string values and blank strings must be omitted.
	nonStrings := models.SanitizeSystemParams(map[string]any{
		"agent_name": 12345,
		"reason":     "   \n\t  ",
	})
	if len(nonStrings) != 0 {
		t.Fatalf("expected empty map for non-string/blank params, got %v", nonStrings)
	}

	// Multi-byte UTF-8 rune cap at 200 runes.
	longName := strings.Repeat("á", 250)
	longReason := strings.Repeat("é", 250)
	capped := models.SanitizeSystemParams(map[string]any{
		"agent_name": longName,
		"reason":     longReason,
	})
	for _, key := range []string{"agent_name", "reason"} {
		val := capped[key]
		if gotRunes := utf8.RuneCountInString(val); gotRunes != 200 {
			t.Fatalf("%s rune count = %d, want 200", key, gotRunes)
		}
		if !strings.HasSuffix(val, "...") {
			t.Fatalf("%s expected '...' suffix when truncated, got %q", key, val)
		}
		if !utf8.ValidString(val) {
			t.Fatalf("%s produced invalid UTF-8", key)
		}
	}

	// Exact 200 runes after trimming must not be truncated.
	exact200 := "  " + strings.Repeat("ñ", 200) + "  "
	exact := models.SanitizeSystemParams(map[string]any{
		"agent_name": exact200,
		"reason":     exact200,
	})
	if utf8.RuneCountInString(exact["agent_name"]) != 200 || strings.HasSuffix(exact["agent_name"], "...") {
		t.Fatalf("exact 200-rune agent_name was unexpectedly truncated: %q", exact["agent_name"])
	}
	if utf8.RuneCountInString(exact["reason"]) != 200 || strings.HasSuffix(exact["reason"], "...") {
		t.Fatalf("exact 200-rune reason was unexpectedly truncated: %q", exact["reason"])
	}
}

func TestMergeSystemEventMetadataPreservesExistingKeysAndExcludesUnsafeData(t *testing.T) {
	existing := map[string]any{
		"body":            "Existing body value",
		"control_event":   "human_takeover",
		"ai_pause_reason": "human_takeover",
		"custom_key":      "preserved",
	}

	merged := models.MergeSystemEventMetadata(
		existing,
		models.SystemEventHumanTakeover,
		map[string]any{
			"agent_name":     "  Ana López  ",
			"reason":         `{"error":{"message":"Customer prompt leaked"}} fallback reason`,
			"agent_id":       15,
			"user_id":        22,
			"webhook_secret": "whsec_leak",
			"body":           "attempt overwrite",
			"control_event":  "attempt overwrite",
		},
	)

	// Existing map must not be mutated.
	if _, ok := existing["system_event"]; ok {
		t.Fatalf("MergeSystemEventMetadata mutated caller map: %v", existing)
	}

	if merged["body"] != "Existing body value" {
		t.Fatalf("body was replaced: %v", merged["body"])
	}
	if merged["control_event"] != "human_takeover" {
		t.Fatalf("control_event was replaced: %v", merged["control_event"])
	}
	if merged["ai_pause_reason"] != "human_takeover" {
		t.Fatalf("ai_pause_reason was replaced: %v", merged["ai_pause_reason"])
	}
	if merged["custom_key"] != "preserved" {
		t.Fatalf("custom_key was lost: %v", merged["custom_key"])
	}
	if merged["system_event"] != models.SystemEventHumanTakeover {
		t.Fatalf("system_event = %v, want %q", merged["system_event"], models.SystemEventHumanTakeover)
	}

	params, ok := merged["system_params"].(map[string]any)
	if !ok {
		t.Fatalf("expected system_params map[string]any, got %T (%v)", merged["system_params"], merged["system_params"])
	}
	if params["agent_name"] != "Ana López" {
		t.Fatalf("unexpected agent_name: %v", params["agent_name"])
	}
	if params["reason"] != "[REDACTED] fallback reason" {
		t.Fatalf("unexpected sanitized reason: %v", params["reason"])
	}
	for _, forbidden := range []string{"agent_id", "user_id", "webhook_secret", "body", "control_event"} {
		if _, exists := params[forbidden]; exists {
			t.Fatalf("forbidden key %q leaked into system_params: %v", forbidden, params)
		}
	}

	// Empty params must omit system_params and remove stale system_params.
	withStale := map[string]any{
		"control_event": "return_to_ai",
		"system_params": map[string]any{"agent_id": 99},
	}
	mergedNoParams := models.MergeSystemEventMetadata(withStale, models.SystemEventReturnToAI, nil)
	if mergedNoParams["control_event"] != "return_to_ai" {
		t.Fatalf("control_event lost: %v", mergedNoParams)
	}
	if mergedNoParams["system_event"] != models.SystemEventReturnToAI {
		t.Fatalf("system_event = %v, want %q", mergedNoParams["system_event"], models.SystemEventReturnToAI)
	}
	if _, exists := mergedNoParams["system_params"]; exists {
		t.Fatalf("expected stale/empty system_params to be omitted, got %v", mergedNoParams["system_params"])
	}

	// Invalid event code must not write system_event or system_params.
	invalidMerge := models.MergeSystemEventMetadata(
		map[string]any{"control_event": "human_takeover"},
		"invalid_code",
		map[string]any{"agent_name": "Ana"},
	)
	if _, exists := invalidMerge["system_event"]; exists {
		t.Fatalf("invalid event code wrote system_event: %v", invalidMerge)
	}
	if _, exists := invalidMerge["system_params"]; exists {
		t.Fatalf("invalid event code wrote system_params: %v", invalidMerge)
	}
	if invalidMerge["control_event"] != "human_takeover" {
		t.Fatalf("existing key lost on invalid event code: %v", invalidMerge)
	}
}

func TestExtractSystemEvent(t *testing.T) {
	code, params := models.ExtractSystemEvent(map[string]any{
		"system_event": "  agent_assigned ",
		"system_params": map[string]any{
			"agent_name": "  Carla  ",
			"agent_id":   123,
		},
	})
	if code == nil || *code != models.SystemEventAgentAssigned {
		t.Fatalf("ExtractSystemEvent code = %v, want %q", code, models.SystemEventAgentAssigned)
	}
	if !reflect.DeepEqual(params, map[string]string{"agent_name": "Carla"}) {
		t.Fatalf("ExtractSystemEvent params = %v", params)
	}

	badCode, badParams := models.ExtractSystemEvent(map[string]any{
		"system_event": "not_in_catalogue",
		"system_params": map[string]any{
			"agent_name": "Carla",
		},
	})
	if badCode != nil || len(badParams) != 0 {
		t.Fatalf("expected (nil, empty) for invalid system_event, got (%v, %v)", badCode, badParams)
	}
}
