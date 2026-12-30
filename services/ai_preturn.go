package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

type AIPreTurnDecision string

const (
	AIPreTurnDecisionProceed        AIPreTurnDecision = "proceed"
	AIPreTurnDecisionNoop           AIPreTurnDecision = "noop"
	AIPreTurnDecisionSkipped        AIPreTurnDecision = "skipped_preturn"
	AIPreTurnDecisionHandoffHuman   AIPreTurnDecision = "handoff_human"
	AIPreTurnDecisionAskText        AIPreTurnDecision = "ask_text"
	AIPreTurnDecisionWaitAttachment AIPreTurnDecision = "wait_attachment"
)

const (
	PreTurnReasonStaleTrigger           = "stale_trigger_absorbed"
	PreTurnReasonConversationNotFound   = "conversation_not_found"
	PreTurnReasonTriggerMessageNotFound = "trigger_message_not_found"
	PreTurnReasonConversationNotOpen    = "conversation_not_open"
	PreTurnReasonAIPaused               = "ai_paused"
	PreTurnReasonIneligibleConfig       = "ineligible_config"
	PreTurnReasonMessagingWindowExpired = "messaging_window_expired"
	PreTurnReasonMediaHandoffHuman      = "media_policy_handoff_human"
	PreTurnReasonMediaAskText           = "media_policy_ask_text"
	PreTurnReasonMediaVisionUnsupported = "media_policy_vision_unsupported"
	PreTurnReasonMediaAttachmentFailed  = "attachment_failed_fallback"
	PreTurnReasonAwaitingAttachment     = "awaiting_attachment_readiness"
	PreTurnReasonEligible               = "eligible"

	defaultMediaHandoffSystemNote       = "AI paused and handed off to a human agent because inbound media requires human review."
	defaultVisionUnsupportedSystemNote  = "AI paused and handed off to a human agent because the configured AI model does not support vision."
	defaultAttachmentDownloadFailedNote = "AI paused and handed off to a human agent because the inbound media attachment failed to download."
)

// AIPreTurnInput carries the tenant-scoped identifiers and trigger metadata
// required to evaluate Tx1 Pre-Turn eligibility, coalescing, media policy, and
// snapshot construction.
type AIPreTurnInput struct {
	TenantID         int64
	TenantUUID       string
	ConversationID   int64
	ConversationUUID string
	TriggerMessageID int64
	TriggerCreatedAt *time.Time
	EnqueuedAt       time.Time
	RetryCount       int
}

// NewAIPreTurnInput builds an AIPreTurnInput from a dispatched AITurnJobPayload.
func NewAIPreTurnInput(payload AITurnJobPayload) AIPreTurnInput {
	return AIPreTurnInput{
		TenantID:         payload.TenantID,
		TenantUUID:       payload.TenantUUID,
		ConversationID:   payload.ConversationID,
		ConversationUUID: payload.ConversationUUID,
		TriggerMessageID: payload.TriggerMessageID,
		EnqueuedAt:       payload.EnqueuedAt,
	}
}

// AIProviderSnapshot holds an immutable copy of an active AIProvider loaded in Tx1.
type AIProviderSnapshot struct {
	ID              int64
	UUID            string
	Name            string
	Driver          string
	BaseURL         string
	EncryptedAPIKey *string
	ExtraHeaders    map[string]string
}

func (p *AIProviderSnapshot) hasAPIKey() bool {
	return p != nil && p.EncryptedAPIKey != nil && strings.TrimSpace(*p.EncryptedAPIKey) != ""
}

// LogValue redacts encrypted_api_key, extra_headers, and internal identifiers from slog output.
func (p *AIProviderSnapshot) LogValue() slog.Value {
	if p == nil {
		return slog.Value{}
	}

	return slog.GroupValue(
		slog.String("uuid", p.UUID),
		slog.String("name", p.Name),
		slog.String("driver", p.Driver),
		slog.String("base_url", p.BaseURL),
		slog.Bool("has_api_key", p.hasAPIKey()),
	)
}

// Format prevents fmt verbs from leaking encrypted_api_key or extra_headers into logs.
func (p *AIProviderSnapshot) Format(f fmt.State, _ rune) {
	if p == nil {
		_, _ = fmt.Fprint(f, "<nil>")
		return
	}

	_, _ = fmt.Fprintf(
		f,
		"AIProviderSnapshot{uuid:%q, name:%q, driver:%q, base_url:%q, has_api_key:%t}",
		p.UUID,
		p.Name,
		p.Driver,
		p.BaseURL,
		p.hasAPIKey(),
	)
}

// AIModelSnapshot holds an immutable copy of an active AIModel and its provider loaded in Tx1.
type AIModelSnapshot struct {
	ID                 int64
	UUID               string
	AIProviderID       int64
	Name               string
	ModelSlug          string
	SupportsVision     bool
	CreditTier         string
	DefaultTemperature *float64
	DefaultMaxTokens   *int
	TimeoutMS          *int
	Provider           AIProviderSnapshot
}

// LogValue redacts internal IDs and nested provider credentials from slog output.
func (m *AIModelSnapshot) LogValue() slog.Value {
	if m == nil {
		return slog.Value{}
	}

	return slog.GroupValue(
		slog.String("uuid", m.UUID),
		slog.String("name", m.Name),
		slog.String("model_slug", m.ModelSlug),
		slog.Bool("supports_vision", m.SupportsVision),
		slog.String("credit_tier", m.CreditTier),
		slog.Any("provider", &m.Provider),
	)
}

// Format prevents fmt verbs from leaking nested provider credentials into logs.
func (m *AIModelSnapshot) Format(f fmt.State, _ rune) {
	if m == nil {
		_, _ = fmt.Fprint(f, "<nil>")
		return
	}

	_, _ = fmt.Fprintf(
		f,
		"AIModelSnapshot{uuid:%q, name:%q, model_slug:%q, supports_vision:%t, credit_tier:%q, provider:%v}",
		m.UUID,
		m.Name,
		m.ModelSlug,
		m.SupportsVision,
		m.CreditTier,
		&m.Provider,
	)
}

// AISnapshotAttachment holds an immutable copy of an attachment row loaded in Tx1.
type AISnapshotAttachment struct {
	ID               int64
	UUID             string
	MessageID        int64
	OriginalFilename string
	MimeType         string
	SizeBytes        int64
	StorageDisk      string
	StoragePath      string
	ExternalMediaID  *string
	Status           string
	CreatedAt        time.Time
}

// AISnapshotMessage holds an immutable copy of a conversation history message loaded in Tx1.
type AISnapshotMessage struct {
	ID              int64
	UUID            string
	Direction       string
	SenderType      string
	SenderAgentID   *int64
	Body            string
	DeliveryStatus  string
	ChannelMetadata map[string]any
	Attachments     []AISnapshotAttachment
	CreatedAt       time.Time
}

// AIPreTurnSnapshot holds the immutable configuration, conversation state,
// coalescence metrics, and chronological message history captured in Tx1.
// Tx1 is always closed before EvaluateAIPreTurn returns this snapshot.
type AIPreTurnSnapshot struct {
	TenantID                  int64
	TenantUUID                string
	ConversationID            int64
	ConversationUUID          string
	InboxID                   int64
	InboxUUID                 string
	InboxChannel              string
	ContactID                 int64
	ContactUUID               string
	ContactName               string
	ConversationStatus        string
	InteractionType           string
	MessagingWindowExpiresAt  *time.Time
	AIPaused                  bool
	TriggerMessageID          int64
	TriggerMessageUUID        string
	TriggerTimestamp          time.Time
	EnqueuedAt                time.Time
	EvaluatedAt               time.Time
	CoalesceWindowMS          int
	CoalesceElapsedMS         int64
	CoalesceRemainingMS       int64
	AgentID                   int64
	AgentUUID                 string
	AgentDisplayName          string
	AIProfileID               int64
	AIProfileUUID             string
	AIProfileName             string
	SystemPrompt              string
	Guardrails                map[string]any
	Overrides                 map[string]any
	JEVEnabled                bool
	JEVRules                  *string
	JEVFallbackAction         string
	EffectiveMediaPolicy      string
	EffectiveCoalesceWindowMS int
	EffectiveHistoryLimit     int
	MediaHandoffMessage       *string
	MediaAskTextMessage       *string
	HandoffMessage            *string
	PrimaryModel              AIModelSnapshot
	DecisionModel             *AIModelSnapshot
	Messages                  []AISnapshotMessage
	CurrentTurnAttachments    []AISnapshotAttachment
}

// Clone returns a deep copy of the snapshot so callers cannot alias internal
// maps, slices, or pointer fields.
func (s AIPreTurnSnapshot) Clone() AIPreTurnSnapshot {
	cloned := s
	cloned.MessagingWindowExpiresAt = cloneTimePtr(s.MessagingWindowExpiresAt)
	cloned.Guardrails = cloneMapAny(s.Guardrails)
	cloned.Overrides = cloneMapAny(s.Overrides)
	cloned.JEVRules = cloneStringPtr(s.JEVRules)
	cloned.MediaHandoffMessage = cloneStringPtr(s.MediaHandoffMessage)
	cloned.MediaAskTextMessage = cloneStringPtr(s.MediaAskTextMessage)
	cloned.HandoffMessage = cloneStringPtr(s.HandoffMessage)
	cloned.PrimaryModel = cloneAIModelSnapshot(s.PrimaryModel)
	if s.DecisionModel != nil {
		dm := cloneAIModelSnapshot(*s.DecisionModel)
		cloned.DecisionModel = &dm
	}
	if len(s.Messages) > 0 {
		cloned.Messages = make([]AISnapshotMessage, len(s.Messages))
		for i, msg := range s.Messages {
			cloned.Messages[i] = cloneSnapshotMessage(msg)
		}
	}
	cloned.CurrentTurnAttachments = cloneSnapshotAttachments(s.CurrentTurnAttachments)

	return cloned
}

// LogValue redacts provider secrets, internal IDs, prompts, and message content from slog output.
func (s *AIPreTurnSnapshot) LogValue() slog.Value {
	if s == nil {
		return slog.Value{}
	}

	attrs := []slog.Attr{
		slog.String("tenant_uuid", s.TenantUUID),
		slog.String("conversation_uuid", s.ConversationUUID),
		slog.String("inbox_uuid", s.InboxUUID),
		slog.String("inbox_channel", s.InboxChannel),
		slog.String("conversation_status", s.ConversationStatus),
		slog.String("interaction_type", s.InteractionType),
		slog.Bool("ai_paused", s.AIPaused),
		slog.String("trigger_message_uuid", s.TriggerMessageUUID),
		slog.String("agent_uuid", s.AgentUUID),
		slog.String("ai_profile_uuid", s.AIProfileUUID),
		slog.Bool("jev_enabled", s.JEVEnabled),
		slog.String("jev_fallback_action", s.JEVFallbackAction),
		slog.String("effective_media_policy", s.EffectiveMediaPolicy),
		slog.Int("effective_coalesce_window_ms", s.EffectiveCoalesceWindowMS),
		slog.Int("effective_history_limit", s.EffectiveHistoryLimit),
		slog.Int("message_count", len(s.Messages)),
		slog.Int("current_turn_attachment_count", len(s.CurrentTurnAttachments)),
		slog.Any("primary_model", &s.PrimaryModel),
	}
	if s.DecisionModel != nil {
		attrs = append(attrs, slog.Any("decision_model", s.DecisionModel))
	}

	return slog.GroupValue(attrs...)
}

// Format prevents fmt verbs from leaking provider secrets, prompts, or message content into logs.
func (s *AIPreTurnSnapshot) Format(f fmt.State, _ rune) {
	if s == nil {
		_, _ = fmt.Fprint(f, "<nil>")
		return
	}

	_, _ = fmt.Fprintf(
		f,
		"AIPreTurnSnapshot{tenant_uuid:%q, conversation_uuid:%q, inbox_channel:%q, conversation_status:%q, trigger_message_uuid:%q, ai_profile_uuid:%q, jev_enabled:%t, effective_media_policy:%q, message_count:%d, primary_model:%v, decision_model:%v}",
		s.TenantUUID,
		s.ConversationUUID,
		s.InboxChannel,
		s.ConversationStatus,
		s.TriggerMessageUUID,
		s.AIProfileUUID,
		s.JEVEnabled,
		s.EffectiveMediaPolicy,
		len(s.Messages),
		&s.PrimaryModel,
		s.DecisionModel,
	)
}

// AIPreTurnResult describes the Tx1 Pre-Turn outcome and any zero-token
// action requests (skip log, stale no-op, media handoff/ask-text, or
// attachment readiness wait) alongside the closed-Tx1 immutable snapshot.
type AIPreTurnResult struct {
	Decision             AIPreTurnDecision
	Outcome              string
	Reason               string
	ShouldCallLLM        bool
	AbsorbedStale        bool
	ShouldWaitAttachment bool
	TokensUsed           int
	AIPauseReason        string
	RequestSystemNote    bool
	SystemNoteBody       string
	SystemNoteEvent      string
	OptionalMessage      *string
	PendingAttachmentIDs []int64
	TurnLog              *models.AITurnLog
	Snapshot             *AIPreTurnSnapshot
}

// EvaluateAIPreTurn runs Tx1 inside a tenant-scoped transaction to evaluate
// deterministic coalescing, conversation/config eligibility, applicable
// messaging windows, media policy, attachment readiness, and history
// snapshotting. Tx1 is committed and closed before returning so callers never
// hold a database transaction across LLM HTTP requests.
func EvaluateAIPreTurn(ctx context.Context, input AIPreTurnInput) (AIPreTurnResult, error) {
	if err := validateAIPreTurnInput(ctx, input); err != nil {
		return AIPreTurnResult{}, err
	}

	var result AIPreTurnResult
	err := (TenantContext{}).WithTenantOnlyTx(ctx, input.TenantID, func(txCtx context.Context) error {
		now := date.Now(txCtx).UTC()

		conv, err := model.Query[models.Conversation]().
			WhereEq("tenant_id", input.TenantID).
			WhereEq("id", input.ConversationID).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				result = AIPreTurnResult{
					Decision: AIPreTurnDecisionNoop,
					Reason:   PreTurnReasonConversationNotFound,
				}
				return nil
			}
			return fmt.Errorf("ai preturn: load conversation: %w", err)
		}

		triggerMsg, err := model.Query[models.Message]().
			WhereEq("tenant_id", input.TenantID).
			WhereEq("conversation_id", conv.ID).
			WhereEq("id", input.TriggerMessageID).
			WhereEq("direction", models.MessageDirectionInbound).
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				result = AIPreTurnResult{
					Decision: AIPreTurnDecisionNoop,
					Reason:   PreTurnReasonTriggerMessageNotFound,
				}
				return nil
			}
			return fmt.Errorf("ai preturn: load trigger message: %w", err)
		}

		triggerTimestamp := resolveTriggerTimestamp(triggerMsg.CreatedAt, input.TriggerCreatedAt)
		stale, err := hasNewerInboundMessage(txCtx, input.TenantID, conv.ID, triggerMsg.ID, triggerTimestamp)
		if err != nil {
			return err
		}
		if stale {
			result = AIPreTurnResult{
				Decision:      AIPreTurnDecisionNoop,
				Reason:        PreTurnReasonStaleTrigger,
				AbsorbedStale: true,
			}
			return nil
		}

		if conv.Status != models.ConversationStatusOpen {
			logEntry, logErr := createSkippedPreTurnLog(txCtx, input, conv.ID, triggerMsg.ID, nil, PreTurnReasonConversationNotOpen, now)
			if logErr != nil {
				return logErr
			}
			result = skippedPreTurnResult(PreTurnReasonConversationNotOpen, logEntry)
			return nil
		}

		if conv.AIPaused {
			logEntry, logErr := createSkippedPreTurnLog(txCtx, input, conv.ID, triggerMsg.ID, nil, PreTurnReasonAIPaused, now)
			if logErr != nil {
				return logErr
			}
			result = skippedPreTurnResult(PreTurnReasonAIPaused, logEntry)
			return nil
		}

		cfg, eligible, err := ResolveEligibleAITurnConfig(txCtx, input.TenantID, conv.ID)
		if err != nil {
			return err
		}
		if !eligible {
			logEntry, logErr := createSkippedPreTurnLog(txCtx, input, conv.ID, triggerMsg.ID, nil, PreTurnReasonIneligibleConfig, now)
			if logErr != nil {
				return logErr
			}
			result = skippedPreTurnResult(PreTurnReasonIneligibleConfig, logEntry)
			return nil
		}

		inb, err := model.Query[models.Inbox]().
			WhereEq("tenant_id", input.TenantID).
			WhereEq("id", conv.InboxID).
			WhereNull("deleted_at").
			First(txCtx)
		if err != nil {
			if db.IsNotFound(err) {
				logEntry, logErr := createSkippedPreTurnLog(txCtx, input, conv.ID, triggerMsg.ID, nil, PreTurnReasonIneligibleConfig, now)
				if logErr != nil {
					return logErr
				}
				result = skippedPreTurnResult(PreTurnReasonIneligibleConfig, logEntry)
				return nil
			}
			return fmt.Errorf("ai preturn: load inbox: %w", err)
		}

		if isMessagingWindowExpired(inb, conv, now) {
			logEntry, logErr := createSkippedPreTurnLog(txCtx, input, conv.ID, triggerMsg.ID, &cfg, PreTurnReasonMessagingWindowExpired, now)
			if logErr != nil {
				return logErr
			}
			result = skippedPreTurnResult(PreTurnReasonMessagingWindowExpired, logEntry)
			return nil
		}

		contact, err := model.Query[models.Contact]().
			WhereEq("tenant_id", input.TenantID).
			WhereEq("id", conv.ContactID).
			First(txCtx)
		if err != nil {
			if !db.IsNotFound(err) {
				return fmt.Errorf("ai preturn: load contact: %w", err)
			}
		}

		snapshot, err := buildAIPreTurnSnapshot(txCtx, input, conv, inb, contact, triggerMsg, triggerTimestamp, now, cfg)
		if err != nil {
			return err
		}

		result = evaluateMediaAndBuildResult(snapshot)
		return nil
	})
	if err != nil {
		return AIPreTurnResult{}, err
	}

	return result, nil
}

func validateAIPreTurnInput(ctx context.Context, input AIPreTurnInput) error {
	if ctx == nil {
		return errors.New("ai preturn: context is required")
	}
	if input.TenantID <= 0 {
		return errors.New("ai preturn: tenant_id must be positive")
	}
	if input.ConversationID <= 0 {
		return errors.New("ai preturn: conversation_id must be positive")
	}
	if input.TriggerMessageID <= 0 {
		return errors.New("ai preturn: trigger_message_id must be positive")
	}
	if !models.IsValidAITurnLogRetryCount(input.RetryCount) {
		return fmt.Errorf("ai preturn: %w", models.ErrInvalidAITurnLogRetryCount)
	}

	return nil
}

func resolveTriggerTimestamp(msgCreatedAt time.Time, override *time.Time) time.Time {
	if override != nil && !override.IsZero() {
		return override.UTC()
	}

	return msgCreatedAt.UTC()
}

func hasNewerInboundMessage(ctx context.Context, tenantID, conversationID, triggerMessageID int64, triggerTimestamp time.Time) (bool, error) {
	exists, err := db.SelectOne[bool](ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM messages
			WHERE tenant_id = ?
			  AND conversation_id = ?
			  AND direction = ?
			  AND (id > ? OR created_at > ?)
		)
	`, tenantID, conversationID, models.MessageDirectionInbound, triggerMessageID, triggerTimestamp)
	if err != nil {
		return false, fmt.Errorf("ai preturn: check newer inbound messages: %w", err)
	}

	return exists, nil
}

func isMessagingWindowExpired(inb models.Inbox, conv models.Conversation, now time.Time) bool {
	if inb.Channel == models.InboxChannelWhatsApp {
		return conv.MessagingWindowExpiresAt == nil || !conv.MessagingWindowExpiresAt.After(now)
	}
	if conv.MessagingWindowExpiresAt != nil {
		return !conv.MessagingWindowExpiresAt.After(now)
	}

	return false
}

func createSkippedPreTurnLog(
	ctx context.Context,
	input AIPreTurnInput,
	conversationID int64,
	triggerMessageID int64,
	cfg *EligibleAITurnConfig,
	reason string,
	now time.Time,
) (models.AITurnLog, error) {
	zero := 0
	reasonCopy := reason
	entry := models.AITurnLog{
		TenantID:                input.TenantID,
		ConversationID:          conversationID,
		TriggerMessageID:        &triggerMessageID,
		Outcome:                 models.AITurnLogOutcomeSkippedPreturn,
		RetryCount:              input.RetryCount,
		PrimaryPromptTokens:     &zero,
		PrimaryCompletionTokens: &zero,
		TotalTokens:             &zero,
		PrimaryLatencyMS:        &zero,
		TotalLatencyMS:          &zero,
		Reason:                  &reasonCopy,
		CreatedAt:               now,
	}

	if cfg != nil {
		agentID := cfg.Agent.ID
		profileID := cfg.Profile.ID
		primaryModelID := cfg.PrimaryModel.ID
		primaryTier := cfg.PrimaryModel.CreditTier
		entry.AgentID = &agentID
		entry.AIProfileID = &profileID
		entry.PrimaryModelID = &primaryModelID
		entry.PrimaryCreditTier = &primaryTier

		if cfg.DecisionModel != nil {
			decisionModelID := cfg.DecisionModel.ID
			decisionTier := cfg.DecisionModel.CreditTier
			entry.DecisionModelID = &decisionModelID
			entry.DecisionPromptTokens = &zero
			entry.DecisionCompletionTokens = &zero
			entry.DecisionLatencyMS = &zero
			entry.DecisionCreditTier = &decisionTier
		}
	}

	if err := model.Create(ctx, &entry); err != nil {
		return models.AITurnLog{}, fmt.Errorf("ai preturn: create skipped_preturn log: %w", err)
	}

	return entry, nil
}

func skippedPreTurnResult(reason string, logEntry models.AITurnLog) AIPreTurnResult {
	return AIPreTurnResult{
		Decision:   AIPreTurnDecisionSkipped,
		Outcome:    models.AITurnLogOutcomeSkippedPreturn,
		Reason:     reason,
		TokensUsed: 0,
		TurnLog:    &logEntry,
	}
}

func buildAIPreTurnSnapshot(
	ctx context.Context,
	input AIPreTurnInput,
	conv models.Conversation,
	inb models.Inbox,
	contact models.Contact,
	triggerMsg models.Message,
	triggerTimestamp time.Time,
	now time.Time,
	cfg EligibleAITurnConfig,
) (AIPreTurnSnapshot, error) {
	historyLimit := resolveEffectiveHistoryLimit(cfg.Profile.HistoryLimit, cfg.AgentAIConfig.Overrides.V)

	rawMessages, err := model.Query[models.Message]().
		WhereEq("tenant_id", input.TenantID).
		WhereEq("conversation_id", conv.ID).
		WhereIn("direction", []string{models.MessageDirectionInbound, models.MessageDirectionOutbound}).
		OrderByDesc("created_at").
		OrderByDesc("id").
		Limit(historyLimit).
		Get(ctx)
	if err != nil {
		return AIPreTurnSnapshot{}, fmt.Errorf("ai preturn: load history messages: %w", err)
	}

	slices.Reverse(rawMessages)

	msgIDs := make([]int64, 0, len(rawMessages))
	for _, m := range rawMessages {
		msgIDs = append(msgIDs, m.ID)
	}
	attachmentsByMsgID, err := loadAttachmentsByMessageID(ctx, input.TenantID, conv.ID, msgIDs)
	if err != nil {
		return AIPreTurnSnapshot{}, fmt.Errorf("ai preturn: load history attachments: %w", err)
	}

	currentTurnAttachments, err := collectCurrentTurnAttachments(ctx, input.TenantID, conv.ID, triggerMsg)
	if err != nil {
		return AIPreTurnSnapshot{}, err
	}

	snapshotMessages := make([]AISnapshotMessage, 0, len(rawMessages))
	for _, m := range rawMessages {
		snapshotMessages = append(snapshotMessages, AISnapshotMessage{
			ID:              m.ID,
			UUID:            m.UUID,
			Direction:       m.Direction,
			SenderType:      m.SenderType,
			SenderAgentID:   cloneInt64Ptr(m.SenderAgentID),
			Body:            m.Body,
			DeliveryStatus:  m.DeliveryStatus,
			ChannelMetadata: cloneMapAny(m.ChannelMetadata.V),
			Attachments:     cloneSnapshotAttachments(attachmentsByMsgID[m.ID]),
			CreatedAt:       m.CreatedAt,
		})
	}

	effectivePolicy := cfg.EffectiveMediaPolicy
	if !models.IsValidAIProfileMediaPolicy(effectivePolicy) {
		effectivePolicy = models.AIProfileMediaPolicyHandoffHuman
	}

	coalesceWindowMS := normalizeCoalesceWindowMS(cfg.EffectiveCoalesceWindowMS)
	coalesceOrigin := triggerTimestamp
	if !input.EnqueuedAt.IsZero() {
		coalesceOrigin = input.EnqueuedAt.UTC()
	}
	coalesceElapsedMS := max(int64(0), now.Sub(coalesceOrigin).Milliseconds())
	coalesceRemainingMS := max(int64(0), int64(coalesceWindowMS)-coalesceElapsedMS)

	var decisionModelSnap *AIModelSnapshot
	if cfg.DecisionModel != nil && cfg.DecisionProvider != nil {
		dm := buildAIModelSnapshot(*cfg.DecisionModel, *cfg.DecisionProvider)
		decisionModelSnap = &dm
	}

	mediaHandoffMsg := resolveOptionalProfileMessage(cfg.Profile.MediaHandoffMessage, cfg.AgentAIConfig.Overrides.V, "media_handoff_message")
	mediaAskTextMsg := resolveOptionalProfileMessage(cfg.Profile.MediaAskTextMessage, cfg.AgentAIConfig.Overrides.V, "media_ask_text_message")
	handoffMsg := resolveOptionalProfileMessage(cfg.Profile.HandoffMessage, cfg.AgentAIConfig.Overrides.V, "handoff_message")

	return AIPreTurnSnapshot{
		TenantID:                  input.TenantID,
		TenantUUID:                strings.TrimSpace(input.TenantUUID),
		ConversationID:            conv.ID,
		ConversationUUID:          conv.UUID,
		InboxID:                   inb.ID,
		InboxUUID:                 inb.UUID,
		InboxChannel:              inb.Channel,
		ContactID:                 contact.ID,
		ContactUUID:               contact.UUID,
		ContactName:               contact.Name,
		ConversationStatus:        conv.Status,
		InteractionType:           conv.InteractionType,
		MessagingWindowExpiresAt:  cloneTimePtr(conv.MessagingWindowExpiresAt),
		AIPaused:                  conv.AIPaused,
		TriggerMessageID:          triggerMsg.ID,
		TriggerMessageUUID:        triggerMsg.UUID,
		TriggerTimestamp:          triggerTimestamp,
		EnqueuedAt:                input.EnqueuedAt.UTC(),
		EvaluatedAt:               now,
		CoalesceWindowMS:          coalesceWindowMS,
		CoalesceElapsedMS:         coalesceElapsedMS,
		CoalesceRemainingMS:       coalesceRemainingMS,
		AgentID:                   cfg.Agent.ID,
		AgentUUID:                 cfg.Agent.UUID,
		AgentDisplayName:          cfg.Agent.DisplayName,
		AIProfileID:               cfg.Profile.ID,
		AIProfileUUID:             cfg.Profile.UUID,
		AIProfileName:             cfg.Profile.Name,
		SystemPrompt:              cfg.Profile.SystemPrompt,
		Guardrails:                cloneMapAny(cfg.Profile.Guardrails.V),
		Overrides:                 cloneMapAny(cfg.AgentAIConfig.Overrides.V),
		JEVEnabled:                cfg.Profile.JEVEnabled,
		JEVRules:                  cloneStringPtr(cfg.Profile.JEVRules),
		JEVFallbackAction:         cfg.Profile.JEVFallbackAction,
		EffectiveMediaPolicy:      effectivePolicy,
		EffectiveCoalesceWindowMS: coalesceWindowMS,
		EffectiveHistoryLimit:     historyLimit,
		MediaHandoffMessage:       mediaHandoffMsg,
		MediaAskTextMessage:       mediaAskTextMsg,
		HandoffMessage:            handoffMsg,
		PrimaryModel:              buildAIModelSnapshot(cfg.PrimaryModel, cfg.PrimaryProvider),
		DecisionModel:             decisionModelSnap,
		Messages:                  snapshotMessages,
		CurrentTurnAttachments:    currentTurnAttachments,
	}, nil
}

func evaluateMediaAndBuildResult(snapshot AIPreTurnSnapshot) AIPreTurnResult {
	snapCopy := snapshot.Clone()

	if len(snapCopy.CurrentTurnAttachments) == 0 {
		return AIPreTurnResult{
			Decision:      AIPreTurnDecisionProceed,
			Reason:        PreTurnReasonEligible,
			ShouldCallLLM: true,
			TokensUsed:    0,
			Snapshot:      &snapCopy,
		}
	}

	// Apply ai_profiles.media_policy before attachment readiness so
	// handoff_human and ask_text resolve immediately without waiting for downloads.
	switch snapCopy.EffectiveMediaPolicy {
	case models.AIProfileMediaPolicyAskText:
		return AIPreTurnResult{
			Decision:        AIPreTurnDecisionAskText,
			Outcome:         models.AITurnLogOutcomeAskText,
			Reason:          PreTurnReasonMediaAskText,
			TokensUsed:      0,
			OptionalMessage: cloneStringPtr(snapCopy.MediaAskTextMessage),
			Snapshot:        &snapCopy,
		}

	case models.AIProfileMediaPolicyAnalyzeWithAI:
		if !snapCopy.PrimaryModel.SupportsVision {
			return handoffHumanMediaResult(
				PreTurnReasonMediaVisionUnsupported,
				defaultVisionUnsupportedSystemNote,
				&snapCopy,
			)
		}

		var pendingIDs []int64
		var hasFailed bool
		for _, att := range snapCopy.CurrentTurnAttachments {
			switch att.Status {
			case models.AttachmentStatusPending:
				pendingIDs = append(pendingIDs, att.ID)
			case models.AttachmentStatusReady:
			default:
				hasFailed = true
			}
		}

		if len(pendingIDs) > 0 {
			return AIPreTurnResult{
				Decision:             AIPreTurnDecisionWaitAttachment,
				Reason:               PreTurnReasonAwaitingAttachment,
				ShouldWaitAttachment: true,
				TokensUsed:           0,
				PendingAttachmentIDs: pendingIDs,
				Snapshot:             &snapCopy,
			}
		}

		if hasFailed {
			return handoffHumanMediaResult(
				PreTurnReasonMediaAttachmentFailed,
				defaultAttachmentDownloadFailedNote,
				&snapCopy,
			)
		}

		return AIPreTurnResult{
			Decision:      AIPreTurnDecisionProceed,
			Reason:        PreTurnReasonEligible,
			ShouldCallLLM: true,
			TokensUsed:    0,
			Snapshot:      &snapCopy,
		}

	default:
		return handoffHumanMediaResult(
			PreTurnReasonMediaHandoffHuman,
			defaultMediaHandoffSystemNote,
			&snapCopy,
		)
	}
}

func handoffHumanMediaResult(reason, systemNote string, snapshot *AIPreTurnSnapshot) AIPreTurnResult {
	optionalMsg := cloneStringPtr(snapshot.MediaHandoffMessage)
	if optionalMsg == nil {
		optionalMsg = cloneStringPtr(snapshot.HandoffMessage)
	}

	return AIPreTurnResult{
		Decision:          AIPreTurnDecisionHandoffHuman,
		Outcome:           models.AITurnLogOutcomeHandoffHuman,
		Reason:            reason,
		TokensUsed:        0,
		AIPauseReason:     reason,
		RequestSystemNote: true,
		SystemNoteBody:    systemNote,
		SystemNoteEvent:   models.SystemEventMediaPolicyHandoff,
		OptionalMessage:   optionalMsg,
		Snapshot:          snapshot,
	}
}

func loadAttachmentsByMessageID(
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	msgIDs []int64,
) (map[int64][]AISnapshotAttachment, error) {
	byMsgID := map[int64][]AISnapshotAttachment{}
	if len(msgIDs) == 0 {
		return byMsgID, nil
	}

	rawAttachments, err := model.Query[models.Attachment]().
		WhereEq("tenant_id", tenantID).
		WhereEq("conversation_id", conversationID).
		WhereIn("message_id", msgIDs).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, err
	}

	for _, att := range rawAttachments {
		byMsgID[att.MessageID] = append(byMsgID[att.MessageID], AISnapshotAttachment{
			ID:               att.ID,
			UUID:             att.UUID,
			MessageID:        att.MessageID,
			OriginalFilename: att.OriginalFilename,
			MimeType:         att.MimeType,
			SizeBytes:        att.SizeBytes,
			StorageDisk:      att.StorageDisk,
			StoragePath:      att.StoragePath,
			ExternalMediaID:  cloneStringPtr(att.ExternalMediaID),
			Status:           att.Status,
			CreatedAt:        att.CreatedAt,
		})
	}

	return byMsgID, nil
}

func whereMessageTupleOrder(
	q *model.Builder[models.Message],
	boundary models.Message,
	strictOp string,
	tieOp string,
) *model.Builder[models.Message] {
	return q.WhereGroup(func(outer *model.Builder[models.Message]) *model.Builder[models.Message] {
		return outer.Where("created_at", strictOp, boundary.CreatedAt).
			OrWhereGroup(func(tie *model.Builder[models.Message]) *model.Builder[models.Message] {
				return tie.WhereEq("created_at", boundary.CreatedAt).
					Where("id", tieOp, boundary.ID)
			})
	})
}

func collectCurrentTurnAttachments(
	ctx context.Context,
	tenantID int64,
	conversationID int64,
	triggerMsg models.Message,
) ([]AISnapshotAttachment, error) {
	outboundQuery := model.Query[models.Message]().
		WhereEq("tenant_id", tenantID).
		WhereEq("conversation_id", conversationID).
		WhereEq("direction", models.MessageDirectionOutbound)
	outboundQuery = whereMessageTupleOrder(outboundQuery, triggerMsg, "<", "<")

	var hasOutboundBoundary bool
	lastOutbound, err := outboundQuery.
		OrderByDesc("created_at").
		OrderByDesc("id").
		First(ctx)
	if err != nil {
		if !db.IsNotFound(err) {
			return nil, fmt.Errorf("ai preturn: load last outbound boundary: %w", err)
		}
	} else {
		hasOutboundBoundary = true
	}

	inboundQuery := model.Query[models.Message]().
		WhereEq("tenant_id", tenantID).
		WhereEq("conversation_id", conversationID).
		WhereEq("direction", models.MessageDirectionInbound)
	inboundQuery = whereMessageTupleOrder(inboundQuery, triggerMsg, "<", "<=")
	if hasOutboundBoundary {
		inboundQuery = whereMessageTupleOrder(inboundQuery, lastOutbound, ">", ">")
	}

	turnMessages, err := inboundQuery.
		OrderBy("created_at").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("ai preturn: load current turn inbound messages: %w", err)
	}
	if len(turnMessages) == 0 {
		return nil, nil
	}

	msgIDs := make([]int64, 0, len(turnMessages))
	for _, m := range turnMessages {
		msgIDs = append(msgIDs, m.ID)
	}

	attachmentsByMsgID, err := loadAttachmentsByMessageID(ctx, tenantID, conversationID, msgIDs)
	if err != nil {
		return nil, fmt.Errorf("ai preturn: load current turn attachments: %w", err)
	}

	var out []AISnapshotAttachment
	for _, m := range turnMessages {
		if len(attachmentsByMsgID[m.ID]) == 0 {
			continue
		}
		out = append(out, cloneSnapshotAttachments(attachmentsByMsgID[m.ID])...)
	}

	return out, nil
}

func normalizeHistoryLimit(limit int) int {
	if limit <= 0 {
		return models.AIProfileDefaultHistoryLimit
	}

	return limit
}

func resolveEffectiveHistoryLimit(profileLimit int, overrides map[string]any) int {
	baseline := normalizeHistoryLimit(profileLimit)
	if len(overrides) == 0 {
		return baseline
	}

	raw, ok := overrides["history_limit"]
	if !ok || raw == nil {
		return baseline
	}

	if parsed, ok := parsePositiveIntOverride(raw); ok {
		return parsed
	}

	return baseline
}

func parsePositiveIntOverride(raw any) (int, bool) {
	maxInt := int64(^uint(0) >> 1)

	switch v := raw.(type) {
	case int:
		if v > 0 {
			return v, true
		}
	case int32:
		if v > 0 {
			return int(v), true
		}
	case int64:
		if v > 0 && v <= maxInt {
			return int(v), true
		}
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return 0, false
		}
		if v >= 1 && v <= float64(maxInt) {
			return int(v), true
		}
	case json.Number:
		n, err := strconv.ParseInt(v.String(), 10, 64)
		if err == nil && n > 0 && n <= maxInt {
			return int(n), true
		}
	}

	return 0, false
}

func resolveOptionalProfileMessage(profileMsg *string, overrides map[string]any, overrideKey string) *string {
	if len(overrides) > 0 && overrideKey != "" {
		if raw, ok := overrides[overrideKey]; ok {
			if s, ok := raw.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					return &trimmed
				}
			}
		}
	}

	if profileMsg != nil {
		if trimmed := strings.TrimSpace(*profileMsg); trimmed != "" {
			return &trimmed
		}
	}

	return nil
}

func buildAIModelSnapshot(m models.AIModel, p models.AIProvider) AIModelSnapshot {
	return AIModelSnapshot{
		ID:                 m.ID,
		UUID:               m.UUID,
		AIProviderID:       m.AIProviderID,
		Name:               m.Name,
		ModelSlug:          m.ModelSlug,
		SupportsVision:     m.SupportsVision,
		CreditTier:         m.CreditTier,
		DefaultTemperature: cloneFloat64Ptr(m.DefaultTemperature),
		DefaultMaxTokens:   cloneIntPtr(m.DefaultMaxTokens),
		TimeoutMS:          cloneIntPtr(m.TimeoutMS),
		Provider: AIProviderSnapshot{
			ID:              p.ID,
			UUID:            p.UUID,
			Name:            p.Name,
			Driver:          p.Driver,
			BaseURL:         p.BaseURL,
			EncryptedAPIKey: cloneStringPtr(p.EncryptedAPIKey),
			ExtraHeaders:    cloneStringMap(p.ExtraHeaders.V),
		},
	}
}

func cloneAIModelSnapshot(m AIModelSnapshot) AIModelSnapshot {
	m.DefaultTemperature = cloneFloat64Ptr(m.DefaultTemperature)
	m.DefaultMaxTokens = cloneIntPtr(m.DefaultMaxTokens)
	m.TimeoutMS = cloneIntPtr(m.TimeoutMS)
	m.Provider.EncryptedAPIKey = cloneStringPtr(m.Provider.EncryptedAPIKey)
	m.Provider.ExtraHeaders = cloneStringMap(m.Provider.ExtraHeaders)
	return m
}

func cloneSnapshotMessage(m AISnapshotMessage) AISnapshotMessage {
	m.SenderAgentID = cloneInt64Ptr(m.SenderAgentID)
	m.ChannelMetadata = cloneMapAny(m.ChannelMetadata)
	m.Attachments = cloneSnapshotAttachments(m.Attachments)
	return m
}

func cloneSnapshotAttachments(src []AISnapshotAttachment) []AISnapshotAttachment {
	if len(src) == 0 {
		return nil
	}

	out := make([]AISnapshotAttachment, len(src))
	for i, att := range src {
		att.ExternalMediaID = cloneStringPtr(att.ExternalMediaID)
		out[i] = att
	}

	return out
}

func cloneStringPtr(src *string) *string {
	if src == nil {
		return nil
	}
	v := *src
	return &v
}

func cloneIntPtr(src *int) *int {
	if src == nil {
		return nil
	}
	v := *src
	return &v
}

func cloneInt64Ptr(src *int64) *int64 {
	if src == nil {
		return nil
	}
	v := *src
	return &v
}

func cloneFloat64Ptr(src *float64) *float64 {
	if src == nil {
		return nil
	}
	v := *src
	return &v
}

func cloneTimePtr(src *time.Time) *time.Time {
	if src == nil {
		return nil
	}
	v := src.UTC()
	return &v
}

func cloneStringMap(src map[string]string) map[string]string {
	if src == nil {
		return map[string]string{}
	}
	return maps.Clone(src)
}

func cloneMapAny(src map[string]any) map[string]any {
	if src == nil {
		return map[string]any{}
	}

	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = cloneAnyValue(v)
	}

	return out
}

func cloneAnyValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		return cloneMapAny(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = cloneAnyValue(item)
		}
		return out
	default:
		return v
	}
}
