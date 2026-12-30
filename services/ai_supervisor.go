package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/llm"
	"app/models"
)

const (
	maxSupervisorReasonRunes = 240

	defaultJEVHandoffSystemNote           = "AI paused and handed off to a human agent by JEV supervisor."
	defaultJEVRetryLimitHandoffSystemNote = "AI paused and handed off to a human agent after JEV supervisor retry limit was reached."
	defaultJEVFallbackHandoffSystemNote   = "AI paused and handed off to a human agent after JEV supervisor fallback."
)

var (
	// ErrSupervisorInsideTransaction indicates a JEV supervisor call was attempted while a database transaction was open.
	ErrSupervisorInsideTransaction = errors.New("ai supervisor: decision model calls must run outside database transactions")

	// ErrInvalidSupervisorSnapshot indicates the immutable Pre-Turn snapshot lacks valid decision-model configuration.
	ErrInvalidSupervisorSnapshot = errors.New("ai supervisor: invalid pre-turn snapshot")

	// ErrDecisionCredentialsInvalid indicates the decision provider's encrypted API key could not be decrypted.
	ErrDecisionCredentialsInvalid = errors.New("ai supervisor: decision provider credentials could not be decrypted")

	// ErrDecisionProviderFailed indicates the upstream decision LLM provider call failed.
	ErrDecisionProviderFailed = errors.New("ai supervisor: decision provider request failed")

	// ErrInvalidSupervisorOutput indicates the decision model returned malformed or non-compliant verdict JSON.
	ErrInvalidSupervisorOutput = errors.New("ai supervisor: invalid supervisor verdict payload")
)

// JEVVerdict represents the strict set of decisions allowed from the JEV supervisor model.
type JEVVerdict string

const (
	JEVVerdictApprove      JEVVerdict = "APPROVE"
	JEVVerdictClarify      JEVVerdict = "CLARIFY"
	JEVVerdictRetry        JEVVerdict = "RETRY"
	JEVVerdictHandoffHuman JEVVerdict = "HANDOFF_HUMAN"
)

// SupervisorAction represents the normalized action the AI turn pipeline takes after supervision.
type SupervisorAction string

const (
	SupervisorActionSendGenerated SupervisorAction = "send_generated"
	SupervisorActionSendFused     SupervisorAction = "send_fused"
	SupervisorActionRegenerate    SupervisorAction = "regenerate"
	SupervisorActionHandoffHuman  SupervisorAction = "handoff_human"
)

// IsValidJEVVerdict reports whether verdict is one of APPROVE, CLARIFY, RETRY, or HANDOFF_HUMAN.
func IsValidJEVVerdict(verdict string) bool {
	switch JEVVerdict(verdict) {
	case JEVVerdictApprove, JEVVerdictClarify, JEVVerdictRetry, JEVVerdictHandoffHuman:
		return true
	default:
		return false
	}
}

// ParsedJEVVerdict holds a validated and sanitized JEV supervisor JSON response.
type ParsedJEVVerdict struct {
	Verdict       JEVVerdict
	Reason        string
	FusedMessage  string
	RetryFeedback string
}

type rawJEVVerdictPayload struct {
	Verdict       string  `json:"verdict"`
	Reason        string  `json:"reason"`
	FusedMessage  *string `json:"fused_message"`
	RetryFeedback *string `json:"retry_feedback"`
}

// ParseJEVVerdict strictly decodes and validates the JEV supervisor JSON contract.
func ParseJEVVerdict(raw string) (ParsedJEVVerdict, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ParsedJEVVerdict{}, fmt.Errorf("%w: empty payload", ErrInvalidSupervisorOutput)
	}

	payload, err := decodeStrictJEVPayload(trimmed)
	if err != nil {
		return ParsedJEVVerdict{}, err
	}

	if !IsValidJEVVerdict(payload.Verdict) {
		return ParsedJEVVerdict{}, fmt.Errorf("%w: unsupported verdict", ErrInvalidSupervisorOutput)
	}

	sanitizedReason := sanitizeSupervisorReason(payload.Reason)
	if sanitizedReason == nil {
		return ParsedJEVVerdict{}, fmt.Errorf("%w: reason is required", ErrInvalidSupervisorOutput)
	}

	verdict := JEVVerdict(payload.Verdict)
	parsed := ParsedJEVVerdict{
		Verdict: verdict,
		Reason:  *sanitizedReason,
	}

	switch verdict {
	case JEVVerdictClarify:
		if payload.FusedMessage == nil || strings.TrimSpace(*payload.FusedMessage) == "" {
			return ParsedJEVVerdict{}, fmt.Errorf("%w: fused_message is required for CLARIFY", ErrInvalidSupervisorOutput)
		}
		parsed.FusedMessage = strings.TrimSpace(*payload.FusedMessage)
	case JEVVerdictRetry:
		if payload.RetryFeedback == nil || strings.TrimSpace(*payload.RetryFeedback) == "" {
			return ParsedJEVVerdict{}, fmt.Errorf("%w: retry_feedback is required for RETRY", ErrInvalidSupervisorOutput)
		}
		parsed.RetryFeedback = strings.TrimSpace(*payload.RetryFeedback)
	}

	return parsed, nil
}

func decodeStrictJEVPayload(trimmed string) (rawJEVVerdictPayload, error) {
	dec := json.NewDecoder(strings.NewReader(trimmed))

	openTok, err := dec.Token()
	if err != nil {
		return rawJEVVerdictPayload{}, fmt.Errorf("%w: malformed JSON", ErrInvalidSupervisorOutput)
	}
	if delim, ok := openTok.(json.Delim); !ok || delim != '{' {
		return rawJEVVerdictPayload{}, fmt.Errorf("%w: expected JSON object", ErrInvalidSupervisorOutput)
	}

	var payload rawJEVVerdictPayload
	seenKeys := make(map[string]struct{}, 4)

	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return rawJEVVerdictPayload{}, fmt.Errorf("%w: malformed JSON", ErrInvalidSupervisorOutput)
		}
		key, ok := keyTok.(string)
		if !ok {
			return rawJEVVerdictPayload{}, fmt.Errorf("%w: malformed JSON key", ErrInvalidSupervisorOutput)
		}

		if _, exists := seenKeys[key]; exists {
			return rawJEVVerdictPayload{}, fmt.Errorf("%w: duplicate JSON key", ErrInvalidSupervisorOutput)
		}
		seenKeys[key] = struct{}{}

		var decodeErr error
		switch key {
		case "verdict":
			decodeErr = dec.Decode(&payload.Verdict)
		case "reason":
			decodeErr = dec.Decode(&payload.Reason)
		case "fused_message":
			decodeErr = dec.Decode(&payload.FusedMessage)
		case "retry_feedback":
			decodeErr = dec.Decode(&payload.RetryFeedback)
		default:
			return rawJEVVerdictPayload{}, fmt.Errorf("%w: unexpected JSON key", ErrInvalidSupervisorOutput)
		}

		if decodeErr != nil {
			return rawJEVVerdictPayload{}, fmt.Errorf("%w: malformed JSON", ErrInvalidSupervisorOutput)
		}
	}

	closeTok, err := dec.Token()
	if err != nil {
		return rawJEVVerdictPayload{}, fmt.Errorf("%w: malformed JSON", ErrInvalidSupervisorOutput)
	}
	if delim, ok := closeTok.(json.Delim); !ok || delim != '}' {
		return rawJEVVerdictPayload{}, fmt.Errorf("%w: malformed JSON", ErrInvalidSupervisorOutput)
	}

	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return rawJEVVerdictPayload{}, fmt.Errorf("%w: trailing content after JSON object", ErrInvalidSupervisorOutput)
	}

	return payload, nil
}

// JEVSupervisionInput carries the immutable Tx1 Pre-Turn snapshot, the generated
// primary draft response, the current retry_count (0 or 1), and runtime
// dependencies for a single JEV supervision pass.
type JEVSupervisionInput struct {
	Snapshot          AIPreTurnSnapshot
	GeneratedResponse string
	RetryCount        int
	Registry          *llm.Registry
	HTTPClient        *http.Client
}

// LogValue redacts credentials, draft text, and message bodies from slog output.
func (in JEVSupervisionInput) LogValue() slog.Value {
	decisionModelUUID := ""
	if in.Snapshot.DecisionModel != nil {
		decisionModelUUID = in.Snapshot.DecisionModel.UUID
	}

	return slog.GroupValue(
		slog.String("tenant_uuid", in.Snapshot.TenantUUID),
		slog.String("conversation_uuid", in.Snapshot.ConversationUUID),
		slog.Bool("jev_enabled", in.Snapshot.JEVEnabled),
		slog.String("jev_fallback_action", in.Snapshot.JEVFallbackAction),
		slog.String("decision_model_uuid", decisionModelUUID),
		slog.Int("retry_count", in.RetryCount),
		slog.Int("draft_rune_len", utf8.RuneCountInString(in.GeneratedResponse)),
	)
}

// Format prevents fmt verbs from leaking sensitive snapshot data or draft text.
func (in JEVSupervisionInput) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"JEVSupervisionInput{conversation_uuid:%q, jev_enabled:%t, retry_count:%d}",
		in.Snapshot.ConversationUUID,
		in.Snapshot.JEVEnabled,
		in.RetryCount,
	)
}

// JEVSupervisionResult captures the translated action, optional fused/feedback/handoff
// messages, decision-model token usage, latency, credit tier, and sanitized telemetry.
type JEVSupervisionResult struct {
	JEVEnabled         bool
	Bypassed           bool
	Action             SupervisorAction
	TurnLogOutcome     string
	Verdict            *JEVVerdict
	ResponseText       string
	RetryFeedback      string
	HandoffMessage     *string
	RequestSystemNote  bool
	SystemNoteBody     string
	SystemNoteEvent    string
	DecisionModelID    int64
	DecisionModelUUID  string
	DecisionCreditTier string
	ProviderUUID       string
	Driver             string
	Model              string
	Usage              llm.TokenUsage
	LatencyMS          int
	StartedAt          time.Time
	CompletedAt        time.Time
	RetryCount         int
	FallbackApplied    bool
	FallbackAction     string
	RetryLimitReached  bool
	Reason             *string
	SanitizedError     *string
}

// ApplyToTurnLog populates JEV decision-model telemetry, verdict, reason, outcome,
// and combined totals on an models.AITurnLog entry without exposing raw failures.
func (r JEVSupervisionResult) ApplyToTurnLog(entry *models.AITurnLog) {
	if entry == nil {
		return
	}

	entry.RetryCount = r.RetryCount

	if r.TurnLogOutcome != "" {
		entry.Outcome = r.TurnLogOutcome
	}

	if r.Reason != nil && strings.TrimSpace(*r.Reason) != "" {
		entry.Reason = sanitizeSupervisorReason(*r.Reason)
	}

	if r.SanitizedError != nil && strings.TrimSpace(*r.SanitizedError) != "" {
		entry.LastError = models.SanitizeAITurnLogError(*r.SanitizedError)
	}

	if !r.JEVEnabled || r.Bypassed {
		return
	}

	if r.DecisionModelID > 0 {
		id := r.DecisionModelID
		entry.DecisionModelID = &id
	}
	if strings.TrimSpace(r.DecisionCreditTier) != "" {
		tier := r.DecisionCreditTier
		entry.DecisionCreditTier = &tier
	}
	if r.Verdict != nil {
		v := string(*r.Verdict)
		entry.JEVVerdict = &v
	} else {
		entry.JEVVerdict = nil
	}

	promptTokens := max(0, r.Usage.PromptTokens)
	completionTokens := max(0, r.Usage.CompletionTokens)
	decisionTotalTokens := max(0, r.Usage.TotalTokens)
	if decisionTotalTokens == 0 && (promptTokens > 0 || completionTokens > 0) {
		decisionTotalTokens = promptTokens + completionTokens
	}
	decisionLatencyMS := max(0, r.LatencyMS)

	entry.DecisionPromptTokens = &promptTokens
	entry.DecisionCompletionTokens = &completionTokens
	entry.DecisionLatencyMS = &decisionLatencyMS

	primaryPrompt := 0
	if entry.PrimaryPromptTokens != nil {
		primaryPrompt = max(0, *entry.PrimaryPromptTokens)
	}
	primaryCompletion := 0
	if entry.PrimaryCompletionTokens != nil {
		primaryCompletion = max(0, *entry.PrimaryCompletionTokens)
	}
	existingPrimaryTotal := 0
	if entry.TotalTokens != nil {
		existingPrimaryTotal = max(0, *entry.TotalTokens)
	}

	totalTokens := max(primaryPrompt+primaryCompletion, existingPrimaryTotal) + decisionTotalTokens
	entry.TotalTokens = &totalTokens

	totalLatencyMS := decisionLatencyMS
	if entry.PrimaryLatencyMS != nil {
		totalLatencyMS += max(0, *entry.PrimaryLatencyMS)
	}
	entry.TotalLatencyMS = &totalLatencyMS
}

// LogValue redacts response content, retry feedback, and raw errors from slog output.
func (r JEVSupervisionResult) LogValue() slog.Value {
	verdict := ""
	if r.Verdict != nil {
		verdict = string(*r.Verdict)
	}

	return slog.GroupValue(
		slog.Bool("jev_enabled", r.JEVEnabled),
		slog.Bool("bypassed", r.Bypassed),
		slog.String("action", string(r.Action)),
		slog.String("turn_log_outcome", r.TurnLogOutcome),
		slog.String("jev_verdict", verdict),
		slog.String("decision_model_uuid", r.DecisionModelUUID),
		slog.String("decision_credit_tier", r.DecisionCreditTier),
		slog.Int("prompt_tokens", r.Usage.PromptTokens),
		slog.Int("completion_tokens", r.Usage.CompletionTokens),
		slog.Int("total_tokens", r.Usage.TotalTokens),
		slog.Int("latency_ms", r.LatencyMS),
		slog.Int("retry_count", r.RetryCount),
		slog.Bool("fallback_applied", r.FallbackApplied),
		slog.Bool("retry_limit_reached", r.RetryLimitReached),
		slog.Bool("has_error", r.SanitizedError != nil && strings.TrimSpace(*r.SanitizedError) != ""),
	)
}

// Format prevents fmt verbs from leaking response content or raw errors.
func (r JEVSupervisionResult) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"JEVSupervisionResult{action:%q, bypassed:%t, retry_count:%d, fallback_applied:%t, total_tokens:%d, latency_ms:%d}",
		r.Action,
		r.Bypassed,
		r.RetryCount,
		r.FallbackApplied,
		r.Usage.TotalTokens,
		r.LatencyMS,
	)
}

// SuperviseResponse audits a generated primary response using the profile's
// decision_model_id when jev_enabled is true, or bypasses supervisor HTTP calls
// when jev_enabled is false. It enforces retry_count in {0, 1}, translates the
// strict JSON verdict into an actionable decision, falls back to HANDOFF_HUMAN on
// repeated RETRY when retry_count == 1, and applies jev_fallback_action on
// decision-model failures, timeouts, and invalid supervisor output.
func SuperviseResponse(ctx context.Context, input JEVSupervisionInput) (JEVSupervisionResult, error) {
	if ctx == nil {
		return JEVSupervisionResult{}, errors.New("ai supervisor: context is required")
	}
	if db.InTransaction(ctx) {
		return JEVSupervisionResult{}, ErrSupervisorInsideTransaction
	}
	if !models.IsValidAITurnLogRetryCount(input.RetryCount) {
		return JEVSupervisionResult{}, fmt.Errorf("ai supervisor: %w", models.ErrInvalidAITurnLogRetryCount)
	}

	if !input.Snapshot.JEVEnabled {
		return JEVSupervisionResult{
			JEVEnabled:     false,
			Bypassed:       true,
			Action:         SupervisorActionSendGenerated,
			TurnLogOutcome: models.AITurnLogOutcomeSent,
			ResponseText:   input.GeneratedResponse,
			RetryCount:     input.RetryCount,
		}, nil
	}

	snapshot := input.Snapshot.Clone()
	if err := validateSupervisorSnapshot(snapshot); err != nil {
		return JEVSupervisionResult{}, err
	}

	dm := *snapshot.DecisionModel
	driverName := strings.TrimSpace(dm.Provider.Driver)
	result := JEVSupervisionResult{
		JEVEnabled:         true,
		DecisionModelID:    dm.ID,
		DecisionModelUUID:  dm.UUID,
		DecisionCreditTier: dm.CreditTier,
		ProviderUUID:       dm.Provider.UUID,
		Driver:             driverName,
		RetryCount:         input.RetryCount,
	}

	driver, err := resolvePrimaryDriver(input.Registry, driverName, input.HTTPClient)
	if err != nil {
		sanitizedErr := sanitizeSupervisorError(err)
		applyJEVFallback(&result, snapshot, input.GeneratedResponse, sanitizedErr)
		logSupervisorFailure(ctx, snapshot, driverName, input.RetryCount, 0, result.FallbackAction, sanitizedErr)
		return result, nil
	}

	chatReq, err := buildSupervisorChatRequestFromSnapshot(ctx, snapshot, input.GeneratedResponse, input.RetryCount)
	if err != nil {
		sanitizedErr := sanitizeSupervisorError(err)
		applyJEVFallback(&result, snapshot, input.GeneratedResponse, sanitizedErr)
		logSupervisorFailure(ctx, snapshot, driverName, input.RetryCount, 0, result.FallbackAction, sanitizedErr)
		return result, nil
	}

	startedAt := date.Now(ctx).UTC()
	resp, callErr := driver.ChatCompletion(ctx, chatReq)
	completedAt := date.Now(ctx).UTC()
	latencyMS := int(max(int64(0), completedAt.Sub(startedAt).Milliseconds()))

	result.StartedAt = startedAt
	result.CompletedAt = completedAt
	result.LatencyMS = latencyMS

	if callErr != nil {
		sanitizedErr := sanitizeSupervisorError(callErr)
		applyJEVFallback(&result, snapshot, input.GeneratedResponse, sanitizedErr)
		logSupervisorFailure(ctx, snapshot, driverName, input.RetryCount, latencyMS, result.FallbackAction, sanitizedErr)
		return result, nil
	}

	result.Model = strings.TrimSpace(resp.Model)
	if result.Model == "" {
		result.Model = chatReq.Model
	}
	result.Usage = normalizeTokenUsage(resp.Usage)

	parsed, parseErr := ParseJEVVerdict(resp.Content)
	if parseErr != nil {
		sanitizedErr := sanitizeSupervisorError(parseErr)
		applyJEVFallback(&result, snapshot, input.GeneratedResponse, sanitizedErr)
		logSupervisorFailure(ctx, snapshot, driverName, input.RetryCount, latencyMS, result.FallbackAction, sanitizedErr)
		return result, nil
	}

	verdict := parsed.Verdict
	result.Verdict = &verdict
	reasonCopy := parsed.Reason
	result.Reason = &reasonCopy

	switch parsed.Verdict {
	case JEVVerdictApprove:
		result.Action = SupervisorActionSendGenerated
		result.TurnLogOutcome = models.AITurnLogOutcomeSent
		result.ResponseText = input.GeneratedResponse
	case JEVVerdictClarify:
		result.Action = SupervisorActionSendFused
		result.TurnLogOutcome = models.AITurnLogOutcomeSent
		result.ResponseText = parsed.FusedMessage
	case JEVVerdictHandoffHuman:
		result.Action = SupervisorActionHandoffHuman
		result.TurnLogOutcome = models.AITurnLogOutcomeHandoffHuman
		result.HandoffMessage = cloneStringPtr(snapshot.HandoffMessage)
		result.RequestSystemNote = true
		result.SystemNoteBody = defaultJEVHandoffSystemNote
		result.SystemNoteEvent = models.SystemEventJEVHandoff
	case JEVVerdictRetry:
		if input.RetryCount >= models.AITurnLogRetryOnce {
			result.Action = SupervisorActionHandoffHuman
			result.TurnLogOutcome = models.AITurnLogOutcomeFallbackHandoff
			result.HandoffMessage = cloneStringPtr(snapshot.HandoffMessage)
			result.RequestSystemNote = true
			result.SystemNoteBody = defaultJEVRetryLimitHandoffSystemNote
			result.SystemNoteEvent = models.SystemEventAIFallbackHandoff
			result.FallbackApplied = true
			result.FallbackAction = models.AIProfileJEVFallbackActionHandoffHuman
			result.RetryLimitReached = true
			result.Reason = sanitizeSupervisorReason("retry limit reached: " + parsed.Reason)
			return result, nil
		}
		result.Action = SupervisorActionRegenerate
		result.RetryFeedback = parsed.RetryFeedback
	}

	return result, nil
}

// BuildSupervisorChatRequest converts an immutable Pre-Turn snapshot and a
// primary draft response into an llm.ChatRequest targeting decision_model_id with
// strict JSON schema response_format.
func BuildSupervisorChatRequest(ctx context.Context, input JEVSupervisionInput) (llm.ChatRequest, error) {
	if ctx == nil {
		return llm.ChatRequest{}, errors.New("ai supervisor: context is required")
	}
	if db.InTransaction(ctx) {
		return llm.ChatRequest{}, ErrSupervisorInsideTransaction
	}
	if !models.IsValidAITurnLogRetryCount(input.RetryCount) {
		return llm.ChatRequest{}, fmt.Errorf("ai supervisor: %w", models.ErrInvalidAITurnLogRetryCount)
	}
	if !input.Snapshot.JEVEnabled {
		return llm.ChatRequest{}, fmt.Errorf("%w: jev_enabled must be true", ErrInvalidSupervisorSnapshot)
	}

	snapshot := input.Snapshot.Clone()
	if err := validateSupervisorSnapshot(snapshot); err != nil {
		return llm.ChatRequest{}, err
	}

	return buildSupervisorChatRequestFromSnapshot(ctx, snapshot, input.GeneratedResponse, input.RetryCount)
}

// JEVTurnInput carries the Tx1 snapshot, initial primary generation result,
// optional retrieved knowledge context, and runtime dependencies to execute
// bounded JEV supervision (at most 1 primary regeneration and retry_count <= 1).
type JEVTurnInput struct {
	Snapshot          AIPreTurnSnapshot
	InitialGeneration PrimaryGenerationResult
	Knowledge         *KnowledgeRetrievalResult
	Registry          *llm.Registry
	HTTPClient        *http.Client
	MediaStorage      MediaStorage
	MaxMediaBytes     int64
}

// LogValue redacts credentials, knowledge payloads, and draft content from slog output.
func (in JEVTurnInput) LogValue() slog.Value {
	snippetCount := 0
	chunkCount := 0
	if in.Knowledge != nil {
		snippetCount = len(in.Knowledge.AlwaysInclude)
		chunkCount = len(in.Knowledge.OnDemand)
	}

	return slog.GroupValue(
		slog.String("tenant_uuid", in.Snapshot.TenantUUID),
		slog.String("conversation_uuid", in.Snapshot.ConversationUUID),
		slog.Bool("jev_enabled", in.Snapshot.JEVEnabled),
		slog.Int("initial_retry_count", in.InitialGeneration.RetryCount),
		slog.Int("regeneration_count", in.InitialGeneration.RetryCount),
		slog.Bool("has_knowledge", in.Knowledge != nil),
		slog.Int("knowledge_snippet_count", snippetCount),
		slog.Int("knowledge_chunk_count", chunkCount),
	)
}

// Format prevents fmt verbs from leaking sensitive snapshot, knowledge, or generation data.
func (in JEVTurnInput) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"JEVTurnInput{conversation_uuid:%q, jev_enabled:%t, initial_retry_count:%d, has_knowledge:%t}",
		in.Snapshot.ConversationUUID,
		in.Snapshot.JEVEnabled,
		in.InitialGeneration.RetryCount,
		in.Knowledge != nil,
	)
}

// JEVTurnResult captures the final supervised action, generation/supervision
// telemetry summed across up to one regeneration, and bounded retry_count (0 or 1).
type JEVTurnResult struct {
	FinalGeneration        PrimaryGenerationResult
	Supervision            JEVSupervisionResult
	RegenerationCount      int
	RetryCount             int
	Action                 SupervisorAction
	TurnLogOutcome         string
	ResponseText           string
	HandoffMessage         *string
	RequestSystemNote      bool
	SystemNoteBody         string
	SystemNoteEvent        string
	TotalPrimaryUsage      llm.TokenUsage
	TotalPrimaryLatencyMS  int
	TotalDecisionUsage     llm.TokenUsage
	TotalDecisionLatencyMS int
	Reason                 *string
	SanitizedError         *string
}

// ApplyToTurnLog populates combined primary and JEV decision telemetry,
// verdict, bounded retry_count, reason, outcome, and sanitized last_error on
// an models.AITurnLog entry.
func (r JEVTurnResult) ApplyToTurnLog(entry *models.AITurnLog) {
	if entry == nil {
		return
	}

	primaryForLog := r.FinalGeneration
	primaryForLog.Usage = r.TotalPrimaryUsage
	primaryForLog.LatencyMS = r.TotalPrimaryLatencyMS
	primaryForLog.RetryCount = r.RetryCount
	primaryForLog.SanitizedError = r.SanitizedError
	primaryForLog.ApplyToTurnLog(entry)

	if r.Supervision.JEVEnabled && !r.Supervision.Bypassed {
		supervisionForLog := r.Supervision
		supervisionForLog.Usage = r.TotalDecisionUsage
		supervisionForLog.LatencyMS = r.TotalDecisionLatencyMS
		supervisionForLog.RetryCount = r.RetryCount
		supervisionForLog.Reason = r.Reason
		supervisionForLog.SanitizedError = r.SanitizedError
		supervisionForLog.TurnLogOutcome = r.TurnLogOutcome
		supervisionForLog.ApplyToTurnLog(entry)
		return
	}

	entry.RetryCount = r.RetryCount
	if r.TurnLogOutcome != "" {
		entry.Outcome = r.TurnLogOutcome
	}
	if r.Reason != nil && strings.TrimSpace(*r.Reason) != "" {
		entry.Reason = sanitizeSupervisorReason(*r.Reason)
	}
	if r.SanitizedError != nil && strings.TrimSpace(*r.SanitizedError) != "" {
		entry.LastError = models.SanitizeAITurnLogError(*r.SanitizedError)
	} else {
		entry.LastError = nil
	}
}

// LogValue redacts response content and raw errors from slog output.
func (r JEVTurnResult) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("action", string(r.Action)),
		slog.String("turn_log_outcome", r.TurnLogOutcome),
		slog.Int("retry_count", r.RetryCount),
		slog.Int("regeneration_count", r.RegenerationCount),
		slog.Int("primary_total_tokens", r.TotalPrimaryUsage.TotalTokens),
		slog.Int("decision_total_tokens", r.TotalDecisionUsage.TotalTokens),
		slog.Int("primary_latency_ms", r.TotalPrimaryLatencyMS),
		slog.Int("decision_latency_ms", r.TotalDecisionLatencyMS),
		slog.Bool("has_error", r.SanitizedError != nil && strings.TrimSpace(*r.SanitizedError) != ""),
	)
}

// Format prevents fmt verbs from leaking response content or raw errors.
func (r JEVTurnResult) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"JEVTurnResult{action:%q, outcome:%q, retry_count:%d, regeneration_count:%d}",
		r.Action,
		r.TurnLogOutcome,
		r.RetryCount,
		r.RegenerationCount,
	)
}

// SuperviseTurn runs JEV supervision over an initial primary generation and
// allows at most one primary regeneration when the first supervisor verdict is
// RETRY. Repeated RETRY after regeneration, errors, or timeouts fall back to
// HANDOFF_HUMAN (or approve on supervisor failure when configured), keeping
// retry_count within 0 or 1.
func SuperviseTurn(ctx context.Context, input JEVTurnInput) (JEVTurnResult, error) {
	if ctx == nil {
		return JEVTurnResult{}, errors.New("ai supervisor: context is required")
	}
	if db.InTransaction(ctx) {
		return JEVTurnResult{}, ErrSupervisorInsideTransaction
	}
	if !models.IsValidAITurnLogRetryCount(input.InitialGeneration.RetryCount) {
		return JEVTurnResult{}, fmt.Errorf("ai supervisor: %w", models.ErrInvalidAITurnLogRetryCount)
	}
	if input.InitialGeneration.SanitizedError != nil && strings.TrimSpace(*input.InitialGeneration.SanitizedError) != "" {
		return JEVTurnResult{}, errors.New("ai supervisor: cannot supervise a failed primary generation")
	}

	pass1, err := SuperviseResponse(ctx, JEVSupervisionInput{
		Snapshot:          input.Snapshot,
		GeneratedResponse: input.InitialGeneration.Content,
		RetryCount:        input.InitialGeneration.RetryCount,
		Registry:          input.Registry,
		HTTPClient:        input.HTTPClient,
	})
	if err != nil {
		return JEVTurnResult{}, err
	}

	if pass1.Action != SupervisorActionRegenerate {
		return buildCompletedJEVTurnResult(
			input.InitialGeneration,
			pass1,
			0,
			input.InitialGeneration.Usage,
			max(0, input.InitialGeneration.LatencyMS),
			pass1.Usage,
			max(0, pass1.LatencyMS),
		), nil
	}

	regenResult, regenErr := GeneratePrimaryResponse(ctx, PrimaryGenerationInput{
		Snapshot:        input.Snapshot,
		Knowledge:       input.Knowledge,
		RetryFeedback:   pass1.RetryFeedback,
		PriorRetryCount: input.InitialGeneration.RetryCount,
		Registry:        input.Registry,
		HTTPClient:      input.HTTPClient,
		MediaStorage:    input.MediaStorage,
		MaxMediaBytes:   input.MaxMediaBytes,
	})

	totalPrimaryUsage := addTokenUsage(input.InitialGeneration.Usage, regenResult.Usage)
	totalPrimaryLatencyMS := max(0, input.InitialGeneration.LatencyMS) + max(0, regenResult.LatencyMS)

	if regenErr != nil {
		errMsg := regenErr.Error()
		if regenResult.SanitizedError != nil && strings.TrimSpace(*regenResult.SanitizedError) != "" {
			errMsg = *regenResult.SanitizedError
		}
		sanitizedErr := models.SanitizeAITurnLogError(errMsg)

		return JEVTurnResult{
			FinalGeneration:        regenResult,
			Supervision:            pass1,
			RegenerationCount:      1,
			RetryCount:             models.AITurnLogRetryOnce,
			TurnLogOutcome:         models.AITurnLogOutcomeError,
			TotalPrimaryUsage:      totalPrimaryUsage,
			TotalPrimaryLatencyMS:  totalPrimaryLatencyMS,
			TotalDecisionUsage:     pass1.Usage,
			TotalDecisionLatencyMS: max(0, pass1.LatencyMS),
			Reason:                 pass1.Reason,
			SanitizedError:         sanitizedErr,
		}, regenErr
	}

	pass2, err := SuperviseResponse(ctx, JEVSupervisionInput{
		Snapshot:          input.Snapshot,
		GeneratedResponse: regenResult.Content,
		RetryCount:        regenResult.RetryCount,
		Registry:          input.Registry,
		HTTPClient:        input.HTTPClient,
	})
	if err != nil {
		return JEVTurnResult{}, err
	}

	totalDecisionUsage := addTokenUsage(pass1.Usage, pass2.Usage)
	totalDecisionLatencyMS := max(0, pass1.LatencyMS) + max(0, pass2.LatencyMS)

	return buildCompletedJEVTurnResult(
		regenResult,
		pass2,
		1,
		totalPrimaryUsage,
		totalPrimaryLatencyMS,
		totalDecisionUsage,
		totalDecisionLatencyMS,
	), nil
}

func buildCompletedJEVTurnResult(
	finalGen PrimaryGenerationResult,
	supervision JEVSupervisionResult,
	regenerationCount int,
	totalPrimaryUsage llm.TokenUsage,
	totalPrimaryLatencyMS int,
	totalDecisionUsage llm.TokenUsage,
	totalDecisionLatencyMS int,
) JEVTurnResult {
	return JEVTurnResult{
		FinalGeneration:        finalGen,
		Supervision:            supervision,
		RegenerationCount:      regenerationCount,
		RetryCount:             supervision.RetryCount,
		Action:                 supervision.Action,
		TurnLogOutcome:         supervision.TurnLogOutcome,
		ResponseText:           supervision.ResponseText,
		HandoffMessage:         cloneStringPtr(supervision.HandoffMessage),
		RequestSystemNote:      supervision.RequestSystemNote,
		SystemNoteBody:         supervision.SystemNoteBody,
		SystemNoteEvent:        supervision.SystemNoteEvent,
		TotalPrimaryUsage:      totalPrimaryUsage,
		TotalPrimaryLatencyMS:  totalPrimaryLatencyMS,
		TotalDecisionUsage:     totalDecisionUsage,
		TotalDecisionLatencyMS: totalDecisionLatencyMS,
		Reason:                 cloneStringPtr(supervision.Reason),
		SanitizedError:         cloneStringPtr(supervision.SanitizedError),
	}
}

func validateSupervisorSnapshot(snapshot AIPreTurnSnapshot) error {
	if snapshot.DecisionModel == nil {
		return fmt.Errorf("%w: decision_model is required when jev_enabled is true", ErrInvalidSupervisorSnapshot)
	}
	dm := *snapshot.DecisionModel
	if dm.ID <= 0 {
		return fmt.Errorf("%w: decision_model_id must be positive", ErrInvalidSupervisorSnapshot)
	}
	if strings.TrimSpace(dm.ModelSlug) == "" {
		return fmt.Errorf("%w: decision model_slug is required", ErrInvalidSupervisorSnapshot)
	}
	if dm.AIProviderID > 0 && dm.Provider.ID > 0 && dm.AIProviderID != dm.Provider.ID {
		return fmt.Errorf("%w: decision model provider mismatch", ErrInvalidSupervisorSnapshot)
	}
	if strings.TrimSpace(dm.Provider.BaseURL) == "" {
		return fmt.Errorf("%w: decision provider base_url is required", ErrInvalidSupervisorSnapshot)
	}

	return nil
}

func buildSupervisorChatRequestFromSnapshot(
	ctx context.Context,
	snapshot AIPreTurnSnapshot,
	generatedResponse string,
	retryCount int,
) (llm.ChatRequest, error) {
	dm := *snapshot.DecisionModel
	apiKey, err := decryptDecisionProviderAPIKey(ctx, dm.Provider.EncryptedAPIKey)
	if err != nil {
		return llm.ChatRequest{}, err
	}

	systemPrompt, err := buildSupervisorSystemPrompt(snapshot, retryCount)
	if err != nil {
		return llm.ChatRequest{}, err
	}

	messages, err := buildSupervisorMessages(snapshot, generatedResponse, retryCount)
	if err != nil {
		return llm.ChatRequest{}, err
	}

	var extraHeaders map[string]string
	if len(dm.Provider.ExtraHeaders) > 0 {
		extraHeaders = maps.Clone(dm.Provider.ExtraHeaders)
	}

	return llm.ChatRequest{
		BaseURL:      strings.TrimSpace(dm.Provider.BaseURL),
		APIKey:       apiKey,
		ExtraHeaders: extraHeaders,
		Model:        strings.TrimSpace(dm.ModelSlug),
		SystemPrompt: systemPrompt,
		Messages:     messages,
		Temperature:  cloneFloat64Ptr(dm.DefaultTemperature),
		MaxTokens:    cloneIntPtr(dm.DefaultMaxTokens),
		TimeoutMS:    cloneIntPtr(dm.TimeoutMS),
		ResponseFormat: &llm.ResponseFormat{
			Type:       llm.ResponseFormatJSONSchema,
			JSONSchema: jevVerdictJSONSchema(),
		},
	}, nil
}

func buildSupervisorSystemPrompt(snapshot AIPreTurnSnapshot, retryCount int) (string, error) {
	sections := []string{
		"You are the JEV (Judge-Evaluate-Verify) AI supervisor. Audit the primary assistant's draft response against the conversation, system prompt, guardrails, and JEV rules. Respond ONLY with a strict JSON object matching the schema: {\"verdict\":\"APPROVE|CLARIFY|RETRY|HANDOFF_HUMAN\",\"reason\":\"short sanitized explanation\",\"fused_message\":string|null,\"retry_feedback\":string|null}. Set fused_message when verdict is CLARIFY and retry_feedback when verdict is RETRY.",
	}

	if prompt := strings.TrimSpace(snapshot.SystemPrompt); prompt != "" {
		sections = append(sections, "Primary System Prompt:\n"+prompt)
	}

	if len(snapshot.Guardrails) > 0 {
		encoded, err := json.Marshal(snapshot.Guardrails)
		if err != nil {
			return "", fmt.Errorf("%w: invalid guardrails payload", ErrInvalidSupervisorSnapshot)
		}
		sections = append(sections, "Primary Guardrails:\n"+string(encoded))
	}

	if snapshot.JEVRules != nil {
		if rules := strings.TrimSpace(*snapshot.JEVRules); rules != "" {
			sections = append(sections, "JEV Rules:\n"+rules)
		}
	}

	if retryCount >= models.AITurnLogRetryOnce {
		sections = append(sections, "Retry State: This draft was already regenerated once after a previous RETRY verdict. Use RETRY only if you would escalate to human handoff because no further regeneration is allowed.")
	}

	return strings.Join(sections, "\n\n"), nil
}

func buildSupervisorMessages(snapshot AIPreTurnSnapshot, generatedResponse string, retryCount int) ([]llm.ChatMessage, error) {
	eligible := make([]AISnapshotMessage, 0, len(snapshot.Messages))
	for _, msg := range snapshot.Messages {
		if msg.Direction != models.MessageDirectionInbound && msg.Direction != models.MessageDirectionOutbound {
			continue
		}
		eligible = append(eligible, msg)
	}

	limit := normalizeHistoryLimit(snapshot.EffectiveHistoryLimit)
	if len(eligible) > limit {
		eligible = eligible[len(eligible)-limit:]
	}

	history := make([]map[string]string, 0, len(eligible))
	for _, msg := range eligible {
		role := llm.RoleUser
		if msg.Direction == models.MessageDirectionOutbound {
			role = llm.RoleAssistant
		}
		history = append(history, map[string]string{
			"role":    role,
			"content": msg.Body,
		})
	}

	auditPayload, err := json.Marshal(struct {
		RetryCount        int                 `json:"retry_count"`
		ConversationTurns []map[string]string `json:"conversation_turns"`
		DraftResponse     string              `json:"draft_response"`
	}{
		RetryCount:        retryCount,
		ConversationTurns: history,
		DraftResponse:     generatedResponse,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: encode audit payload", ErrInvalidSupervisorSnapshot)
	}

	return []llm.ChatMessage{
		{
			Role:    llm.RoleUser,
			Content: string(auditPayload),
		},
	}, nil
}

func jevVerdictJSONSchema() map[string]any {
	return map[string]any{
		"name":   "jev_verdict",
		"strict": true,
		"schema": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"verdict": map[string]any{
					"type": "string",
					"enum": []string{
						string(JEVVerdictApprove),
						string(JEVVerdictClarify),
						string(JEVVerdictRetry),
						string(JEVVerdictHandoffHuman),
					},
				},
				"reason": map[string]any{
					"type": "string",
				},
				"fused_message": map[string]any{
					"type": []string{"string", "null"},
				},
				"retry_feedback": map[string]any{
					"type": []string{"string", "null"},
				},
			},
			"required": []string{"verdict", "reason", "fused_message", "retry_feedback"},
		},
	}
}

func applyJEVFallback(
	result *JEVSupervisionResult,
	snapshot AIPreTurnSnapshot,
	generatedResponse string,
	sanitizedErr error,
) {
	result.FallbackApplied = true
	result.Verdict = nil

	errMsg := sanitizedErr.Error()
	result.SanitizedError = models.SanitizeAITurnLogError(errMsg)

	fallbackAction := models.AIProfileJEVFallbackActionHandoffHuman
	if strings.TrimSpace(snapshot.JEVFallbackAction) == models.AIProfileJEVFallbackActionApprove {
		fallbackAction = models.AIProfileJEVFallbackActionApprove
	}
	result.FallbackAction = fallbackAction

	reasonSummary := fallbackReasonTag(sanitizedErr)
	if fallbackAction == models.AIProfileJEVFallbackActionApprove {
		result.Action = SupervisorActionSendGenerated
		result.TurnLogOutcome = models.AITurnLogOutcomeSent
		result.ResponseText = generatedResponse
		result.Reason = sanitizeSupervisorReason("jev_fallback_approve: " + reasonSummary)
		return
	}

	result.Action = SupervisorActionHandoffHuman
	result.TurnLogOutcome = models.AITurnLogOutcomeFallbackHandoff
	result.HandoffMessage = cloneStringPtr(snapshot.HandoffMessage)
	result.RequestSystemNote = true
	result.SystemNoteBody = defaultJEVFallbackHandoffSystemNote
	result.SystemNoteEvent = models.SystemEventAIFallbackHandoff
	result.Reason = sanitizeSupervisorReason("jev_fallback_handoff_human: " + reasonSummary)
}

func fallbackReasonTag(sanitizedErr error) string {
	var sgErr sanitizedSupervisorError
	if errors.As(sanitizedErr, &sgErr) && sgErr.errorCode != "" {
		return sgErr.errorCode
	}
	if errors.Is(sanitizedErr, ErrInvalidSupervisorOutput) {
		return "invalid_supervisor_output"
	}
	if errors.Is(sanitizedErr, ErrDecisionCredentialsInvalid) {
		return "decision_credentials_invalid"
	}

	return "decision_provider_failed"
}

func decryptDecisionProviderAPIKey(ctx context.Context, encryptedAPIKey *string) (string, error) {
	if encryptedAPIKey == nil {
		return "", nil
	}

	ciphertext := strings.TrimSpace(*encryptedAPIKey)
	if ciphertext == "" {
		return "", nil
	}

	plaintext, err := crypt.DecryptString(ctx, ciphertext)
	if err != nil {
		return "", sanitizeSupervisorCredentialError(err)
	}

	return plaintext, nil
}

func sanitizeSupervisorReason(raw string) *string {
	sanitized := models.SanitizeAITurnLogError(raw)
	if sanitized == nil {
		return nil
	}

	msg := *sanitized
	if utf8.RuneCountInString(msg) > maxSupervisorReasonRunes {
		runes := []rune(msg)
		msg = string(runes[:maxSupervisorReasonRunes-3]) + "..."
	}

	return &msg
}

func addTokenUsage(a, b llm.TokenUsage) llm.TokenUsage {
	na := normalizeTokenUsage(a)
	nb := normalizeTokenUsage(b)

	return llm.TokenUsage{
		PromptTokens:     na.PromptTokens + nb.PromptTokens,
		CompletionTokens: na.CompletionTokens + nb.CompletionTokens,
		TotalTokens:      na.TotalTokens + nb.TotalTokens,
	}
}

type sanitizedSupervisorError struct {
	publicMsg string
	errorCode string
	sentinel  error
}

func (e sanitizedSupervisorError) Error() string { return e.publicMsg }
func (e sanitizedSupervisorError) Unwrap() error { return e.sentinel }
func (e sanitizedSupervisorError) Is(target error) bool {
	return (e.sentinel != nil && errors.Is(e.sentinel, target)) || target == ErrDecisionProviderFailed
}

var supervisorProviderErrorMappings = []struct {
	target    error
	publicMsg string
	errorCode string
}{
	{llm.ErrUnknownDriver, "ai supervisor: unsupported decision provider driver", "unknown_driver"},
	{llm.ErrDisallowedDestination, "ai supervisor: decision provider destination disallowed", "disallowed_destination"},
	{llm.ErrInvalidRequest, "ai supervisor: invalid decision chat request", "invalid_request"},
	{llm.ErrProviderTimeout, "ai supervisor: decision provider timed out", "provider_timeout"},
	{llm.ErrProviderAuth, "ai supervisor: decision provider authentication failed", "provider_auth"},
	{llm.ErrProviderRateLimited, "ai supervisor: decision provider rate limit exceeded", "provider_rate_limited"},
	{llm.ErrProviderUpstream, "ai supervisor: decision provider upstream error", "provider_upstream"},
	{llm.ErrProviderRejected, "ai supervisor: decision provider rejected request", "provider_rejected"},
	{llm.ErrProviderInvalidJSON, "ai supervisor: decision provider returned invalid JSON", "provider_invalid_json"},
	{llm.ErrProviderInvalidResponse, "ai supervisor: decision provider returned invalid response", "provider_invalid_response"},
	{llm.ErrProviderResponseTooLarge, "ai supervisor: decision provider response exceeded size limit", "provider_response_too_large"},
	{llm.ErrProviderTransport, "ai supervisor: decision provider transport failed", "provider_transport"},
	{context.DeadlineExceeded, "ai supervisor: decision provider timed out", "provider_timeout"},
	{context.Canceled, "ai supervisor: decision provider request canceled", "context_canceled"},
}

func sanitizeSupervisorCredentialError(err error) error {
	switch {
	case errors.Is(err, crypt.ErrMissingKey):
		return sanitizedSupervisorError{
			publicMsg: "ai supervisor: application encryption key is missing",
			errorCode: "missing_encryption_key",
			sentinel:  ErrDecisionCredentialsInvalid,
		}
	case errors.Is(err, crypt.ErrInvalidMAC):
		return sanitizedSupervisorError{
			publicMsg: "ai supervisor: decision provider credentials failed MAC verification",
			errorCode: "invalid_credentials_mac",
			sentinel:  ErrDecisionCredentialsInvalid,
		}
	case errors.Is(err, crypt.ErrInvalidPayload):
		return sanitizedSupervisorError{
			publicMsg: "ai supervisor: decision provider credentials payload is invalid",
			errorCode: "invalid_credentials_payload",
			sentinel:  ErrDecisionCredentialsInvalid,
		}
	default:
		return sanitizedSupervisorError{
			publicMsg: ErrDecisionCredentialsInvalid.Error(),
			errorCode: "decision_credentials_invalid",
			sentinel:  ErrDecisionCredentialsInvalid,
		}
	}
}

func sanitizeSupervisorError(err error) error {
	var sgErr sanitizedSupervisorError
	if errors.As(err, &sgErr) {
		return sgErr
	}
	if errors.Is(err, ErrInvalidSupervisorOutput) {
		return sanitizedSupervisorError{
			publicMsg: ErrInvalidSupervisorOutput.Error(),
			errorCode: "invalid_supervisor_output",
			sentinel:  ErrInvalidSupervisorOutput,
		}
	}
	if errors.Is(err, ErrDecisionCredentialsInvalid) {
		return sanitizedSupervisorError{
			publicMsg: ErrDecisionCredentialsInvalid.Error(),
			errorCode: "decision_credentials_invalid",
			sentinel:  ErrDecisionCredentialsInvalid,
		}
	}

	for _, m := range supervisorProviderErrorMappings {
		if errors.Is(err, m.target) {
			return sanitizedSupervisorError{
				publicMsg: m.publicMsg,
				errorCode: m.errorCode,
				sentinel:  m.target,
			}
		}
	}

	return sanitizedSupervisorError{
		publicMsg: ErrDecisionProviderFailed.Error(),
		errorCode: "decision_provider_failed",
		sentinel:  ErrDecisionProviderFailed,
	}
}

func logSupervisorFailure(
	ctx context.Context,
	snapshot AIPreTurnSnapshot,
	driverName string,
	retryCount int,
	latencyMS int,
	fallbackAction string,
	sanitizedErr error,
) {
	decisionModelUUID := ""
	providerUUID := ""
	if snapshot.DecisionModel != nil {
		decisionModelUUID = snapshot.DecisionModel.UUID
		providerUUID = snapshot.DecisionModel.Provider.UUID
	}

	slog.WarnContext(
		ctx,
		"ai supervisor: applying JEV fallback after supervision failure",
		slog.String("tenant_uuid", snapshot.TenantUUID),
		slog.String("conversation_uuid", snapshot.ConversationUUID),
		slog.String("decision_model_uuid", decisionModelUUID),
		slog.String("provider_uuid", providerUUID),
		slog.String("driver", driverName),
		slog.Int("retry_count", retryCount),
		slog.Int("latency_ms", latencyMS),
		slog.String("fallback_action", fallbackAction),
		slog.String("error_code", fallbackReasonTag(sanitizedErr)),
		slog.String("error", sanitizedErr.Error()),
	)
}
