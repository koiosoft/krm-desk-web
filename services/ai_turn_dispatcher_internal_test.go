package services

import (
	"encoding/json"
	"math"
	"testing"

	"app/models"
)

func TestResolveEffectiveOverrides(t *testing.T) {
	t.Run("coalesce_window_ms baseline clamping and valid overrides", func(t *testing.T) {
		if got := resolveEffectiveCoalesceWindowMS(-1, nil); got != models.AIProfileDefaultCoalesceWindowMS {
			t.Fatalf("negative baseline = %d, want %d", got, models.AIProfileDefaultCoalesceWindowMS)
		}
		if got := resolveEffectiveCoalesceWindowMS(30001, nil); got != models.AIProfileDefaultCoalesceWindowMS {
			t.Fatalf("above-max baseline = %d, want %d", got, models.AIProfileDefaultCoalesceWindowMS)
		}
		if got := resolveEffectiveCoalesceWindowMS(0, nil); got != 0 {
			t.Fatalf("zero baseline = %d, want 0", got)
		}
		if got := resolveEffectiveCoalesceWindowMS(30000, nil); got != 30000 {
			t.Fatalf("max baseline = %d, want 30000", got)
		}

		validCases := []struct {
			name string
			val  any
			want int
		}{
			{"int zero", int(0), 0},
			{"int mid", int(2500), 2500},
			{"int max", int(30000), 30000},
			{"int32", int32(1500), 1500},
			{"int64", int64(7500), 7500},
			{"float64 exact integer", float64(5000), 5000},
			{"float64 negative zero", math.Copysign(0, -1), 0},
			{"json.Number integer", json.Number("1200"), 1200},
		}
		for _, tc := range validCases {
			got := resolveEffectiveCoalesceWindowMS(6000, map[string]any{
				"coalesce_window_ms": tc.val,
				"unknown_key":        "ignored",
			})
			if got != tc.want {
				t.Fatalf("%s: got %d, want %d", tc.name, got, tc.want)
			}
		}

		invalidCases := []struct {
			name string
			val  any
		}{
			{"nil", nil},
			{"bool", true},
			{"string", "2500"},
			{"negative int", -1},
			{"above max int", 30001},
			{"negative int64", int64(-10)},
			{"above max int64", int64(30001)},
			{"fractional float64", 1234.5},
			{"NaN", math.NaN()},
			{"+Inf", math.Inf(1)},
			{"-Inf", math.Inf(-1)},
			{"huge float64", 1e20},
			{"fractional json.Number", json.Number("2500.5")},
			{"negative json.Number", json.Number("-1")},
			{"above max json.Number", json.Number("30001")},
			{"non-numeric json.Number", json.Number("abc")},
		}
		for _, tc := range invalidCases {
			got := resolveEffectiveCoalesceWindowMS(6500, map[string]any{
				"coalesce_window_ms": tc.val,
			})
			if got != 6500 {
				t.Fatalf("%s: got %d, want profile baseline 6500", tc.name, got)
			}
		}
	})

	t.Run("media_policy override validation", func(t *testing.T) {
		for _, policy := range []string{
			models.AIProfileMediaPolicyHandoffHuman,
			models.AIProfileMediaPolicyAskText,
			models.AIProfileMediaPolicyAnalyzeWithAI,
		} {
			got := resolveEffectiveMediaPolicy(models.AIProfileMediaPolicyHandoffHuman, map[string]any{
				"media_policy": policy,
				"extra":        42,
			})
			if got != policy {
				t.Fatalf("valid policy %q: got %q", policy, got)
			}
		}

		for _, invalid := range []any{nil, "", "ignore", " ask_text ", 123, true} {
			got := resolveEffectiveMediaPolicy(models.AIProfileMediaPolicyAskText, map[string]any{
				"media_policy": invalid,
			})
			if got != models.AIProfileMediaPolicyAskText {
				t.Fatalf("invalid policy %#v: got %q, want %q", invalid, got, models.AIProfileMediaPolicyAskText)
			}
		}
	})
}
