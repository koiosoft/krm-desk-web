package config

import (
	"context"
	"errors"
	"testing"
	"time"

	laravel "go.laravel.com"
	laravelconfig "go.laravel.com/config"
)

func TestLoadAutomationDefaultsFromEnvAndProcessEnv(t *testing.T) {
	cfg, err := LoadAutomation(laravelconfig.NewEnv(map[string]string{}))
	if err != nil {
		t.Fatalf("LoadAutomation defaults err = %v", err)
	}

	want := DefaultAutomation()
	if cfg != want {
		t.Fatalf("LoadAutomation defaults = %+v, want %+v", cfg, want)
	}
	if cfg.AbandonedAfterHours != 24 || cfg.AbandonedAfter() != 24*time.Hour {
		t.Fatalf("AbandonedAfter = (%d, %v), want (24, 24h)", cfg.AbandonedAfterHours, cfg.AbandonedAfter())
	}
	if cfg.OutboundProcessingTimeoutMinutes != 5 || cfg.OutboundProcessingTimeout() != 5*time.Minute {
		t.Fatalf("OutboundProcessingTimeout = (%d, %v), want (5, 5m)", cfg.OutboundProcessingTimeoutMinutes, cfg.OutboundProcessingTimeout())
	}
	if cfg.OutboundMaxRecoveryAttempts != 3 {
		t.Fatalf("OutboundMaxRecoveryAttempts = %d, want 3", cfg.OutboundMaxRecoveryAttempts)
	}
	if cfg.AIReconcileWindowMinutes != 15 || cfg.AIReconcileWindow() != 15*time.Minute {
		t.Fatalf("AIReconcileWindow = (%d, %v), want (15, 15m)", cfg.AIReconcileWindowMinutes, cfg.AIReconcileWindow())
	}
	if cfg.AIReconcileGraceSeconds != 120 || cfg.AIReconcileGrace() != 120*time.Second {
		t.Fatalf("AIReconcileGrace = (%d, %v), want (120, 120s)", cfg.AIReconcileGraceSeconds, cfg.AIReconcileGrace())
	}

	// Nil env reads process environment and falls back to defaults when blank or unset.
	t.Setenv("AUTOMATION_ABANDONED_AFTER_HOURS", "")
	t.Setenv("OUTBOUND_PROCESSING_TIMEOUT_MINUTES", "   ")
	t.Setenv("OUTBOUND_MAX_RECOVERY_ATTEMPTS", "")
	t.Setenv("AI_RECONCILE_WINDOW_MINUTES", "")
	t.Setenv("AI_RECONCILE_GRACE_SECONDS", "")

	procCfg, err := LoadAutomation(nil)
	if err != nil {
		t.Fatalf("LoadAutomation(nil) err = %v", err)
	}
	if procCfg != want {
		t.Fatalf("LoadAutomation(nil) = %+v, want %+v", procCfg, want)
	}
}

func TestLoadAutomationOverridesAndBoundaryValues(t *testing.T) {
	cfg, err := LoadAutomation(laravelconfig.NewEnv(map[string]string{
		"AUTOMATION_ABANDONED_AFTER_HOURS":    " 48 ",
		"OUTBOUND_PROCESSING_TIMEOUT_MINUTES": "10",
		"OUTBOUND_MAX_RECOVERY_ATTEMPTS":      "1",
		"AI_RECONCILE_WINDOW_MINUTES":         "30",
		"AI_RECONCILE_GRACE_SECONDS":          "90",
	}))
	if err != nil {
		t.Fatalf("LoadAutomation overrides err = %v", err)
	}

	if cfg.AbandonedAfterHours != 48 || cfg.AbandonedAfter() != 48*time.Hour {
		t.Fatalf("AbandonedAfter = (%d, %v), want (48, 48h)", cfg.AbandonedAfterHours, cfg.AbandonedAfter())
	}
	if cfg.OutboundProcessingTimeoutMinutes != 10 || cfg.OutboundProcessingTimeout() != 10*time.Minute {
		t.Fatalf("OutboundProcessingTimeout = (%d, %v), want (10, 10m)", cfg.OutboundProcessingTimeoutMinutes, cfg.OutboundProcessingTimeout())
	}
	if cfg.OutboundMaxRecoveryAttempts != 1 {
		t.Fatalf("OutboundMaxRecoveryAttempts = %d, want 1", cfg.OutboundMaxRecoveryAttempts)
	}
	if cfg.AIReconcileWindowMinutes != 30 || cfg.AIReconcileWindow() != 30*time.Minute {
		t.Fatalf("AIReconcileWindow = (%d, %v), want (30, 30m)", cfg.AIReconcileWindowMinutes, cfg.AIReconcileWindow())
	}
	if cfg.AIReconcileGraceSeconds != 90 || cfg.AIReconcileGrace() != 90*time.Second {
		t.Fatalf("AIReconcileGrace = (%d, %v), want (90, 90s)", cfg.AIReconcileGraceSeconds, cfg.AIReconcileGrace())
	}
}

func TestLoadAutomationFailsFastOnInvalidValues(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		wantErr error
	}{
		{
			name:    "abandoned hours zero",
			env:     map[string]string{"AUTOMATION_ABANDONED_AFTER_HOURS": "0"},
			wantErr: ErrInvalidAutomationAbandonedAfterHours,
		},
		{
			name:    "abandoned hours negative",
			env:     map[string]string{"AUTOMATION_ABANDONED_AFTER_HOURS": "-2"},
			wantErr: ErrInvalidAutomationAbandonedAfterHours,
		},
		{
			name:    "abandoned hours non-numeric",
			env:     map[string]string{"AUTOMATION_ABANDONED_AFTER_HOURS": "24h"},
			wantErr: ErrInvalidAutomationAbandonedAfterHours,
		},
		{
			name:    "abandoned hours overflow",
			env:     map[string]string{"AUTOMATION_ABANDONED_AFTER_HOURS": "999999999"},
			wantErr: ErrInvalidAutomationAbandonedAfterHours,
		},
		{
			name:    "outbound timeout zero",
			env:     map[string]string{"OUTBOUND_PROCESSING_TIMEOUT_MINUTES": "0"},
			wantErr: ErrInvalidOutboundProcessingTimeoutMinutes,
		},
		{
			name:    "outbound timeout negative",
			env:     map[string]string{"OUTBOUND_PROCESSING_TIMEOUT_MINUTES": "-1"},
			wantErr: ErrInvalidOutboundProcessingTimeoutMinutes,
		},
		{
			name:    "outbound timeout float",
			env:     map[string]string{"OUTBOUND_PROCESSING_TIMEOUT_MINUTES": "1.5"},
			wantErr: ErrInvalidOutboundProcessingTimeoutMinutes,
		},
		{
			name:    "outbound max recovery attempts zero",
			env:     map[string]string{"OUTBOUND_MAX_RECOVERY_ATTEMPTS": "0"},
			wantErr: ErrInvalidOutboundMaxRecoveryAttempts,
		},
		{
			name:    "outbound max recovery attempts negative",
			env:     map[string]string{"OUTBOUND_MAX_RECOVERY_ATTEMPTS": "-3"},
			wantErr: ErrInvalidOutboundMaxRecoveryAttempts,
		},
		{
			name:    "outbound max recovery attempts non-numeric",
			env:     map[string]string{"OUTBOUND_MAX_RECOVERY_ATTEMPTS": "three"},
			wantErr: ErrInvalidOutboundMaxRecoveryAttempts,
		},
		{
			name:    "reconcile window zero",
			env:     map[string]string{"AI_RECONCILE_WINDOW_MINUTES": "0"},
			wantErr: ErrInvalidAIReconcileWindowMinutes,
		},
		{
			name:    "reconcile window negative",
			env:     map[string]string{"AI_RECONCILE_WINDOW_MINUTES": "-15"},
			wantErr: ErrInvalidAIReconcileWindowMinutes,
		},
		{
			name:    "reconcile grace zero",
			env:     map[string]string{"AI_RECONCILE_GRACE_SECONDS": "0"},
			wantErr: ErrInvalidAIReconcileGraceSeconds,
		},
		{
			name:    "reconcile grace negative",
			env:     map[string]string{"AI_RECONCILE_GRACE_SECONDS": "-10"},
			wantErr: ErrInvalidAIReconcileGraceSeconds,
		},
		{
			name:    "reconcile grace non-numeric",
			env:     map[string]string{"AI_RECONCILE_GRACE_SECONDS": "2m"},
			wantErr: ErrInvalidAIReconcileGraceSeconds,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadAutomation(laravelconfig.NewEnv(tc.env)); !errors.Is(err, tc.wantErr) {
				t.Fatalf("LoadAutomation(%v) err = %v, want %v", tc.env, err, tc.wantErr)
			}
		})
	}
}

func TestRegisterAutomationWiresServiceAndFailsFast(t *testing.T) {
	baseEnv := map[string]string{
		"APP_ENV":                        "testing",
		"CACHE_STORE":                    "memory",
		"SESSION_DRIVER":                 "memory",
		"QUEUE_CONNECTION":               "sync",
		"AI_RECONCILE_WINDOW_MINUTES":    "20",
		"AI_RECONCILE_GRACE_SECONDS":     "150",
		"OUTBOUND_MAX_RECOVERY_ATTEMPTS": "4",
	}

	app, err := laravel.New(laravel.Options{
		Env:      laravelconfig.NewEnv(baseEnv),
		Register: RegisterAutomation,
	})
	if err != nil {
		t.Fatalf("laravel.New with automation config err = %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	cfg := AutomationFrom(app.Context(context.Background()))
	if cfg.AbandonedAfterHours != 24 || cfg.OutboundProcessingTimeoutMinutes != 5 || cfg.OutboundMaxRecoveryAttempts != 4 || cfg.AIReconcileWindowMinutes != 20 || cfg.AIReconcileGraceSeconds != 150 {
		t.Fatalf("unexpected registered automation config: %+v", cfg)
	}

	badEnv := map[string]string{
		"APP_ENV":                        "testing",
		"CACHE_STORE":                    "memory",
		"SESSION_DRIVER":                 "memory",
		"QUEUE_CONNECTION":               "sync",
		"OUTBOUND_MAX_RECOVERY_ATTEMPTS": "0",
	}
	if _, err := laravel.New(laravel.Options{
		Env:      laravelconfig.NewEnv(badEnv),
		Register: RegisterAutomation,
	}); !errors.Is(err, ErrInvalidOutboundMaxRecoveryAttempts) {
		t.Fatalf("laravel.New with invalid automation config err = %v, want ErrInvalidOutboundMaxRecoveryAttempts", err)
	}

	if err := RegisterAutomation(nil); err == nil {
		t.Fatal("RegisterAutomation(nil) expected error, got nil")
	}
}
