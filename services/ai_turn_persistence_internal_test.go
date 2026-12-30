package services

import (
	"reflect"
	"strings"
	"testing"

	"app/models"
)

func TestBuildHandoffSystemNoteMetadata(t *testing.T) {
	t.Run("drops system_params entirely when reason sanitizes to empty", func(t *testing.T) {
		meta := buildHandoffSystemNoteMetadata("   \n\t  ", models.SystemEventJEVHandoff)

		if meta["ai_handoff"] != true {
			t.Fatalf("ai_handoff = %v, want true", meta["ai_handoff"])
		}
		if meta["reason"] != "   \n\t  " {
			t.Fatalf("legacy reason was unexpectedly altered: %q", meta["reason"])
		}
		if meta["system_event"] != models.SystemEventJEVHandoff {
			t.Fatalf("system_event = %v, want %q", meta["system_event"], models.SystemEventJEVHandoff)
		}
		if _, exists := meta["system_params"]; exists {
			t.Fatalf("expected system_params to be omitted when reason is empty, got %v", meta["system_params"])
		}

		code, params := models.ExtractSystemEvent(meta)
		if code == nil || *code != models.SystemEventJEVHandoff {
			t.Fatalf("ExtractSystemEvent code = %v, want %q", code, models.SystemEventJEVHandoff)
		}
		if len(params) != 0 {
			t.Fatalf("ExtractSystemEvent params = %v, want empty map", params)
		}
	})

	t.Run("preserves legacy keys and sanitizes system_params.reason", func(t *testing.T) {
		meta := buildHandoffSystemNoteMetadata(
			"  Escalation /var/app/secret.txt tenant_id=9  ",
			models.SystemEventJEVHandoff,
		)

		if meta["ai_handoff"] != true {
			t.Fatalf("ai_handoff = %v, want true", meta["ai_handoff"])
		}
		if meta["reason"] != "  Escalation /var/app/secret.txt tenant_id=9  " {
			t.Fatalf("legacy reason was double-sanitized: %q", meta["reason"])
		}

		code, params := models.ExtractSystemEvent(meta)
		if code == nil || *code != models.SystemEventJEVHandoff {
			t.Fatalf("ExtractSystemEvent code = %v, want %q", code, models.SystemEventJEVHandoff)
		}
		wantParams := map[string]string{
			models.SystemParamReason: "Escalation [REDACTED] tenant_id=[REDACTED]",
		}
		if !reflect.DeepEqual(params, wantParams) {
			t.Fatalf("ExtractSystemEvent params = %v, want %v", params, wantParams)
		}
	})

	t.Run("sanitizes fallback diagnostic reason and emits ai_fallback_handoff", func(t *testing.T) {
		rawReason := "jev_fallback_handoff_human: provider_timeout https://user:secret@llm.local/v1 Bearer sk-or-v1-secret999 /var/app/storage/key.pem external_message_id=wamid.999"
		meta := buildHandoffSystemNoteMetadata(rawReason, models.SystemEventAIFallbackHandoff)

		if meta["ai_handoff"] != true {
			t.Fatalf("ai_handoff = %v, want true", meta["ai_handoff"])
		}
		if meta["reason"] != rawReason {
			t.Fatalf("legacy reason = %v, want %q", meta["reason"], rawReason)
		}

		code, params := models.ExtractSystemEvent(meta)
		if code == nil || *code != models.SystemEventAIFallbackHandoff {
			t.Fatalf("ExtractSystemEvent code = %v, want %q", code, models.SystemEventAIFallbackHandoff)
		}
		paramReason := params[models.SystemParamReason]
		if paramReason == "" {
			t.Fatal("expected sanitized system_params.reason for fallback diagnostics")
		}
		for _, leaked := range []string{"user:secret", "sk-or-v1-secret999", "/var/app/storage", "wamid.999"} {
			if strings.Contains(paramReason, leaked) {
				t.Fatalf("system_params.reason leaked %q in %q", leaked, paramReason)
			}
		}
	})
}

func TestResolveHandoffSystemEvent(t *testing.T) {
	cases := []struct {
		name        string
		input       AITurnPersistenceInput
		outcome     string
		pauseReason string
		want        string
	}{
		{
			name: "JEV handoff outcome with JEVTurn",
			input: AITurnPersistenceInput{
				JEVTurn: &JEVTurnResult{
					TurnLogOutcome:  models.AITurnLogOutcomeHandoffHuman,
					SystemNoteEvent: models.SystemEventJEVHandoff,
				},
			},
			outcome:     models.AITurnLogOutcomeHandoffHuman,
			pauseReason: "Customer requested escalation",
			want:        models.SystemEventJEVHandoff,
		},
		{
			name: "JEV handoff outcome with JEVTurn missing explicit SystemNoteEvent falls back to jev_handoff",
			input: AITurnPersistenceInput{
				JEVTurn: &JEVTurnResult{
					TurnLogOutcome: models.AITurnLogOutcomeHandoffHuman,
				},
			},
			outcome:     models.AITurnLogOutcomeHandoffHuman,
			pauseReason: "Customer requested escalation",
			want:        models.SystemEventJEVHandoff,
		},
		{
			name: "JEV fallback handoff maps to ai_fallback_handoff",
			input: AITurnPersistenceInput{
				JEVTurn: &JEVTurnResult{
					TurnLogOutcome:  models.AITurnLogOutcomeFallbackHandoff,
					SystemNoteEvent: models.SystemEventAIFallbackHandoff,
				},
			},
			outcome:     models.AITurnLogOutcomeFallbackHandoff,
			pauseReason: "jev_fallback_handoff_human: provider_timeout",
			want:        models.SystemEventAIFallbackHandoff,
		},
		{
			name: "fallback handoff outcome overrides mismatched jev_handoff SystemNoteEvent",
			input: AITurnPersistenceInput{
				JEVTurn: &JEVTurnResult{
					TurnLogOutcome:  models.AITurnLogOutcomeFallbackHandoff,
					SystemNoteEvent: models.SystemEventJEVHandoff,
				},
			},
			outcome:     models.AITurnLogOutcomeFallbackHandoff,
			pauseReason: "jev_fallback_handoff_human: provider_timeout",
			want:        models.SystemEventAIFallbackHandoff,
		},
		{
			name:        "fallback handoff outcome without JEVTurn maps to ai_fallback_handoff",
			input:       AITurnPersistenceInput{},
			outcome:     models.AITurnLogOutcomeFallbackHandoff,
			pauseReason: "fallback_handoff",
			want:        models.SystemEventAIFallbackHandoff,
		},
		{
			name: "fallback note body without JEVTurn maps to ai_fallback_handoff",
			input: AITurnPersistenceInput{
				SystemNoteBody: defaultJEVFallbackHandoffSystemNote,
			},
			outcome:     models.AITurnLogOutcomeHandoffHuman,
			pauseReason: "jev_fallback_handoff_human: provider_timeout",
			want:        models.SystemEventAIFallbackHandoff,
		},
		{
			name: "media-policy handoff from pre-turn with explicit SystemNoteEvent maps to media_policy_handoff",
			input: AITurnPersistenceInput{
				PreTurn: &AIPreTurnResult{
					Decision:        AIPreTurnDecisionHandoffHuman,
					SystemNoteEvent: models.SystemEventMediaPolicyHandoff,
				},
			},
			outcome:     models.AITurnLogOutcomeHandoffHuman,
			pauseReason: PreTurnReasonMediaHandoffHuman,
			want:        models.SystemEventMediaPolicyHandoff,
		},
		{
			name: "media-policy handoff from pre-turn without explicit SystemNoteEvent maps to media_policy_handoff",
			input: AITurnPersistenceInput{
				PreTurn: &AIPreTurnResult{
					Decision: AIPreTurnDecisionHandoffHuman,
				},
			},
			outcome:     models.AITurnLogOutcomeHandoffHuman,
			pauseReason: PreTurnReasonMediaHandoffHuman,
			want:        models.SystemEventMediaPolicyHandoff,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveHandoffSystemEvent(tc.input, tc.outcome, tc.pauseReason)
			if got != tc.want {
				t.Fatalf("resolveHandoffSystemEvent() = %q, want %q", got, tc.want)
			}
		})
	}
}
