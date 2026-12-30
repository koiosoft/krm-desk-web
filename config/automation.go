package config

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"
	laravelconfig "go.laravel.com/config"
)

const (
	// DefaultAutomationAbandonedAfterHours is the default inactivity threshold in
	// hours after which stale conversations are treated as abandoned.
	DefaultAutomationAbandonedAfterHours = 24

	// DefaultOutboundProcessingTimeoutMinutes is the default timeout in minutes
	// before an outbound message stuck in processing is eligible for recovery.
	DefaultOutboundProcessingTimeoutMinutes = 5

	// DefaultOutboundMaxRecoveryAttempts is the default cap on total
	// SendOutgoingMessageJob claims (initial delivery attempt plus recovery
	// retries), not merely recovery cycles.
	DefaultOutboundMaxRecoveryAttempts = 3

	// DefaultAIReconcileWindowMinutes is the default lookback window in minutes
	// for AI turn reconciliation scans.
	DefaultAIReconcileWindowMinutes = 15

	// DefaultAIReconcileGraceSeconds is the default grace period in seconds before
	// reconciling an eligible turn, aligned with aiAttachmentWaitRetryFor = 2 * time.Minute
	// and existing turn coalescing behavior.
	DefaultAIReconcileGraceSeconds = 120
)

var (
	// ErrInvalidAutomationAbandonedAfterHours indicates AUTOMATION_ABANDONED_AFTER_HOURS is invalid or non-positive.
	ErrInvalidAutomationAbandonedAfterHours = errors.New("config: invalid AUTOMATION_ABANDONED_AFTER_HOURS")

	// ErrInvalidOutboundProcessingTimeoutMinutes indicates OUTBOUND_PROCESSING_TIMEOUT_MINUTES is invalid or non-positive.
	ErrInvalidOutboundProcessingTimeoutMinutes = errors.New("config: invalid OUTBOUND_PROCESSING_TIMEOUT_MINUTES")

	// ErrInvalidOutboundMaxRecoveryAttempts indicates OUTBOUND_MAX_RECOVERY_ATTEMPTS is invalid or less than 1.
	ErrInvalidOutboundMaxRecoveryAttempts = errors.New("config: invalid OUTBOUND_MAX_RECOVERY_ATTEMPTS")

	// ErrInvalidAIReconcileWindowMinutes indicates AI_RECONCILE_WINDOW_MINUTES is invalid or non-positive.
	ErrInvalidAIReconcileWindowMinutes = errors.New("config: invalid AI_RECONCILE_WINDOW_MINUTES")

	// ErrInvalidAIReconcileGraceSeconds indicates AI_RECONCILE_GRACE_SECONDS is invalid or non-positive.
	ErrInvalidAIReconcileGraceSeconds = errors.New("config: invalid AI_RECONCILE_GRACE_SECONDS")
)

// Automation holds validated background automation, outbound recovery, and AI
// turn reconciliation settings.
type Automation struct {
	// AbandonedAfterHours is the strictly positive inactivity threshold in hours.
	AbandonedAfterHours int

	// OutboundProcessingTimeoutMinutes is the strictly positive processing timeout in minutes.
	OutboundProcessingTimeoutMinutes int

	// OutboundMaxRecoveryAttempts caps total SendOutgoingMessageJob claims
	// across initial delivery and recovery retries (must be >= 1), not merely
	// recovery cycles.
	OutboundMaxRecoveryAttempts int

	// AIReconcileWindowMinutes is the strictly positive reconciliation lookback window in minutes.
	AIReconcileWindowMinutes int

	// AIReconcileGraceSeconds is the strictly positive grace period in seconds
	// before reconciliation runs, defaulting to 120s to align with
	// aiAttachmentWaitRetryFor = 2 * time.Minute and existing coalescing behavior.
	AIReconcileGraceSeconds int
}

// DefaultAutomation returns an Automation configuration populated with the default values.
func DefaultAutomation() Automation {
	return Automation{
		AbandonedAfterHours:              DefaultAutomationAbandonedAfterHours,
		OutboundProcessingTimeoutMinutes: DefaultOutboundProcessingTimeoutMinutes,
		OutboundMaxRecoveryAttempts:      DefaultOutboundMaxRecoveryAttempts,
		AIReconcileWindowMinutes:         DefaultAIReconcileWindowMinutes,
		AIReconcileGraceSeconds:          DefaultAIReconcileGraceSeconds,
	}
}

// LoadAutomation reads automation settings from env (or the process environment
// when env is nil), applies defaults when absent or blank, and fails fast on
// invalid or out-of-range values.
func LoadAutomation(env *laravelconfig.Env) (Automation, error) {
	abandonedAfterHours, err := parseIntMin(
		env,
		"AUTOMATION_ABANDONED_AFTER_HOURS",
		DefaultAutomationAbandonedAfterHours,
		1,
		time.Hour,
		ErrInvalidAutomationAbandonedAfterHours,
	)
	if err != nil {
		return Automation{}, err
	}

	processingTimeoutMinutes, err := parseIntMin(
		env,
		"OUTBOUND_PROCESSING_TIMEOUT_MINUTES",
		DefaultOutboundProcessingTimeoutMinutes,
		1,
		time.Minute,
		ErrInvalidOutboundProcessingTimeoutMinutes,
	)
	if err != nil {
		return Automation{}, err
	}

	maxRecoveryAttempts, err := parseIntMin(
		env,
		"OUTBOUND_MAX_RECOVERY_ATTEMPTS",
		DefaultOutboundMaxRecoveryAttempts,
		1,
		0,
		ErrInvalidOutboundMaxRecoveryAttempts,
	)
	if err != nil {
		return Automation{}, err
	}

	reconcileWindowMinutes, err := parseIntMin(
		env,
		"AI_RECONCILE_WINDOW_MINUTES",
		DefaultAIReconcileWindowMinutes,
		1,
		time.Minute,
		ErrInvalidAIReconcileWindowMinutes,
	)
	if err != nil {
		return Automation{}, err
	}

	reconcileGraceSeconds, err := parseIntMin(
		env,
		"AI_RECONCILE_GRACE_SECONDS",
		DefaultAIReconcileGraceSeconds,
		1,
		time.Second,
		ErrInvalidAIReconcileGraceSeconds,
	)
	if err != nil {
		return Automation{}, err
	}

	cfg := Automation{
		AbandonedAfterHours:              abandonedAfterHours,
		OutboundProcessingTimeoutMinutes: processingTimeoutMinutes,
		OutboundMaxRecoveryAttempts:      maxRecoveryAttempts,
		AIReconcileWindowMinutes:         reconcileWindowMinutes,
		AIReconcileGraceSeconds:          reconcileGraceSeconds,
	}
	if err := cfg.Validate(); err != nil {
		return Automation{}, err
	}

	return cfg, nil
}

// RegisterAutomation loads automation configuration from app.Env(), failing
// fast on invalid values, and registers *Automation as an application service
// accessible via AutomationFrom(ctx).
func RegisterAutomation(app *laravel.Registrar) error {
	if app == nil {
		return errors.New("config: registrar is required")
	}

	cfg, err := LoadAutomation(app.Env())
	if err != nil {
		return err
	}

	app.Services(&cfg)
	return nil
}

// AutomationFrom returns the registered *Automation configuration from ctx's application.
func AutomationFrom(ctx context.Context) *Automation {
	return laravel.ServicesOf[*Automation](ctx)
}

// Validate checks that all Automation thresholds satisfy their domain bounds
// and duration conversions do not overflow time.Duration.
func (a Automation) Validate() error {
	if err := validateIntBound(a.AbandonedAfterHours, 1, time.Hour, ErrInvalidAutomationAbandonedAfterHours); err != nil {
		return err
	}
	if err := validateIntBound(a.OutboundProcessingTimeoutMinutes, 1, time.Minute, ErrInvalidOutboundProcessingTimeoutMinutes); err != nil {
		return err
	}
	if err := validateIntBound(a.OutboundMaxRecoveryAttempts, 1, 0, ErrInvalidOutboundMaxRecoveryAttempts); err != nil {
		return err
	}
	if err := validateIntBound(a.AIReconcileWindowMinutes, 1, time.Minute, ErrInvalidAIReconcileWindowMinutes); err != nil {
		return err
	}
	if err := validateIntBound(a.AIReconcileGraceSeconds, 1, time.Second, ErrInvalidAIReconcileGraceSeconds); err != nil {
		return err
	}

	return nil
}

// AbandonedAfter returns the conversation abandonment inactivity duration.
func (a Automation) AbandonedAfter() time.Duration {
	return time.Duration(a.AbandonedAfterHours) * time.Hour
}

// OutboundProcessingTimeout returns the timeout duration for stuck outbound processing claims.
func (a Automation) OutboundProcessingTimeout() time.Duration {
	return time.Duration(a.OutboundProcessingTimeoutMinutes) * time.Minute
}

// AIReconcileWindow returns the lookback window duration for AI turn reconciliation.
func (a Automation) AIReconcileWindow() time.Duration {
	return time.Duration(a.AIReconcileWindowMinutes) * time.Minute
}

// AIReconcileGrace returns the grace period duration before reconciling AI turns.
func (a Automation) AIReconcileGrace() time.Duration {
	return time.Duration(a.AIReconcileGraceSeconds) * time.Second
}

func parseIntMin(env *laravelconfig.Env, key string, defaultVal int, minVal int, unit time.Duration, sentinel error) (int, error) {
	raw, ok := lookupEnv(env, key)
	if !ok {
		return defaultVal, nil
	}

	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultVal, nil
	}

	parsed, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0, fmt.Errorf("%w: %q", sentinel, raw)
	}
	if err := validateIntBound(parsed, minVal, unit, sentinel); err != nil {
		return 0, fmt.Errorf("%w: %q", sentinel, raw)
	}

	return parsed, nil
}

func validateIntBound(value int, minVal int, unit time.Duration, sentinel error) error {
	if value < minVal {
		return fmt.Errorf("%w: must be >= %d", sentinel, minVal)
	}
	if unit > 0 && int64(value) > math.MaxInt64/int64(unit) {
		return fmt.Errorf("%w: duration overflow", sentinel)
	}

	return nil
}
