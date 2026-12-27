package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
)

const (
	AITurnLogOutcomeSent            = "sent"
	AITurnLogOutcomeHandoffHuman    = "handoff_human"
	AITurnLogOutcomeAskText         = "ask_text"
	AITurnLogOutcomeSkippedPreturn  = "skipped_preturn"
	AITurnLogOutcomeDiscardedRace   = "discarded_race"
	AITurnLogOutcomeFallbackHandoff = "fallback_handoff"
	AITurnLogOutcomeError           = "error"

	AITurnLogRetryNone = 0
	AITurnLogRetryOnce = 1

	maxAITurnLogLastErrorRunes = 500
)

var (
	ErrAITurnLogImmutable         = errors.New("ai_turn_logs is append-only and cannot be modified or deleted")
	ErrInvalidAITurnLogOutcome    = errors.New("invalid ai turn log outcome")
	ErrInvalidAITurnLogRetryCount = errors.New("invalid ai turn log retry_count: must be 0 or 1")
)

var (
	turnLogURLUserInfoPattern    = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/@\s]+@)`)
	turnLogJSONSecretPattern     = regexp.MustCompile(`(?i)("(?:api[_-]?key|x[-_]api[-_]key|encrypted[_-]api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|verify[_-]?token|bot[_-]?token|client[_-]?secret|webhook[_-]?secret|encrypted[_-]?config|app[_-]?secret|signing[_-]?secret|smtp[_-]?pass(?:word)?|password|passwd|secret|token|credential|credentials|authorization|private[_-]?key)"\s*:\s*)"(?:\\.|[^"\\])*"`)
	turnLogJSONInternalIDPattern = regexp.MustCompile(`(?i)("(?:id|tenant_id|conversation_id|trigger_message_id|response_message_id|message_id|agent_id|assigned_agent_id|ai_profile_id|primary_model_id|decision_model_id|ai_provider_id|ai_model_id|inbox_id|contact_id|sender_agent_id|user_id|attachment_id|storage_path)"\s*:\s*)(?:"(?:\\.|[^"\\])*"|-?\d+)`)
	turnLogHTMLDocPattern        = regexp.MustCompile(`(?is)(?:<!doctype\s+html\b[^>]*>\s*)?<html(?:\s[^>]*)?>.*?(?:</html>|$)`)
	turnLogHTMLDoctypePattern    = regexp.MustCompile(`(?is)<!doctype\s+html\b.*$`)
	turnLogHTMLSectionPattern    = regexp.MustCompile(`(?is)<(?:head|body)(?:\s[^>]*)?>.*?(?:</(?:head|body)>|$)`)
	turnLogHTMLFragmentPattern   = regexp.MustCompile(`(?is)(?:<(?:title|h[1-6]|p|div|pre|script|style|center|section|main|article|table)(?:\s[^>]*)?>.*?</(?:title|h[1-6]|p|div|pre|script|style|center|section|main|article|table)>\s*)+`)
	turnLogAuthHeaderPattern     = regexp.MustCompile(`(?i)\b((?:authorization|x[-_]api[-_]key|api[-_]key)\s*[:=]\s*)(?:(?:bearer|basic|token)\s+)?(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,;)}\]]+)`)
	turnLogBearerBasicPattern    = regexp.MustCompile(`(?i)\b(bearer|basic)\s+([A-Za-z0-9._~+/=-]+)`)
	turnLogAPIKeyTokenPattern    = regexp.MustCompile(`\b(?:sk-(?:or-|ant-|proj-|live-|test-)?[A-Za-z0-9._-]{8,}|gsk_[A-Za-z0-9._-]{8,}|AIza[A-Za-z0-9._-]{12,}|whsec_[A-Za-z0-9._-]{8,})\b`)
	turnLogKVSecretPattern       = regexp.MustCompile(`(?i)\b((?:api[_-]?key|x[-_]api[-_]key|encrypted[_-]api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|verify[_-]?token|bot[_-]?token|client[_-]?secret|webhook[_-]?secret|encrypted[_-]?config|app[_-]?secret|signing[_-]?secret|smtp[_-]?pass(?:word)?|password|passwd|secret|token|credential|credentials|authorization|private[_-]?key)\s*[:=]\s*)("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,&;)}\]]+)`)
	turnLogKVInternalIDPattern   = regexp.MustCompile(`(?i)\b((?:id|tenant_id|conversation_id|trigger_message_id|response_message_id|message_id|agent_id|assigned_agent_id|ai_profile_id|primary_model_id|decision_model_id|ai_provider_id|ai_model_id|inbox_id|contact_id|sender_agent_id|user_id|attachment_id|storage_path)\s*[:=]\s*)("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,&;)}\]]+)`)
	turnLogStoragePathPattern    = regexp.MustCompile(`(?i)\btenants/\d+/conversations/\d+/[^\s"']+`)
)

type AITurnLog struct {
	model.Model

	ID                       int64     `json:"-" db:"id"`
	TenantID                 int64     `json:"-" db:"tenant_id"`
	UUID                     string    `json:"uuid" db:"uuid"`
	ConversationID           int64     `json:"-" db:"conversation_id"`
	TriggerMessageID         *int64    `json:"-" db:"trigger_message_id"`
	ResponseMessageID        *int64    `json:"-" db:"response_message_id"`
	AgentID                  *int64    `json:"-" db:"agent_id"`
	AIProfileID              *int64    `json:"-" db:"ai_profile_id"`
	PrimaryModelID           *int64    `json:"-" db:"primary_model_id"`
	DecisionModelID          *int64    `json:"-" db:"decision_model_id"`
	Outcome                  string    `json:"outcome" db:"outcome"`
	JEVVerdict               *string   `json:"jev_verdict" db:"jev_verdict"`
	RetryCount               int       `json:"retry_count" db:"retry_count,default"`
	PrimaryPromptTokens      *int      `json:"primary_prompt_tokens" db:"primary_prompt_tokens"`
	PrimaryCompletionTokens  *int      `json:"primary_completion_tokens" db:"primary_completion_tokens"`
	DecisionPromptTokens     *int      `json:"decision_prompt_tokens" db:"decision_prompt_tokens"`
	DecisionCompletionTokens *int      `json:"decision_completion_tokens" db:"decision_completion_tokens"`
	TotalTokens              *int      `json:"total_tokens" db:"total_tokens"`
	PrimaryLatencyMS         *int      `json:"primary_latency_ms" db:"primary_latency_ms"`
	DecisionLatencyMS        *int      `json:"decision_latency_ms" db:"decision_latency_ms"`
	TotalLatencyMS           *int      `json:"total_latency_ms" db:"total_latency_ms"`
	PrimaryCreditTier        *string   `json:"primary_credit_tier" db:"primary_credit_tier"`
	DecisionCreditTier       *string   `json:"decision_credit_tier" db:"decision_credit_tier"`
	Reason                   *string   `json:"reason" db:"reason"`
	LastError                *string   `json:"-" db:"last_error"`
	CreatedAt                time.Time `json:"created_at" db:"created_at"`

	Tenant          *Tenant       `json:"tenant,omitzero" model:"belongs_to"`
	Conversation    *Conversation `json:"conversation,omitzero" model:"belongs_to"`
	TriggerMessage  *Message      `json:"trigger_message,omitzero" model:"belongs_to,foreign_key=trigger_message_id"`
	ResponseMessage *Message      `json:"response_message,omitzero" model:"belongs_to,foreign_key=response_message_id"`
	Agent           *Agent        `json:"agent,omitzero" model:"belongs_to"`
	AIProfile       *AIProfile    `json:"ai_profile,omitzero" model:"belongs_to,foreign_key=ai_profile_id"`
	PrimaryModel    *AIModel      `json:"primary_model,omitzero" model:"belongs_to,foreign_key=primary_model_id"`
	DecisionModel   *AIModel      `json:"decision_model,omitzero" model:"belongs_to,foreign_key=decision_model_id"`
}

func (AITurnLog) TableName() string {
	return "ai_turn_logs"
}

func (AITurnLog) RouteKeyName() string {
	return "uuid"
}

// Creating validates append-only invariants, sanitizes last_error for internal
// telemetry, and populates uuid and created_at via date.Now(ctx) before insert.
func (l *AITurnLog) Creating(ctx context.Context) error {
	if !IsValidAITurnLogOutcome(l.Outcome) {
		return fmt.Errorf("%w: %q", ErrInvalidAITurnLogOutcome, l.Outcome)
	}
	if !IsValidAITurnLogRetryCount(l.RetryCount) {
		return fmt.Errorf("%w: %d", ErrInvalidAITurnLogRetryCount, l.RetryCount)
	}

	if l.LastError != nil {
		l.LastError = SanitizeAITurnLogError(*l.LastError)
	}

	if strings.TrimSpace(l.UUID) == "" {
		l.UUID = str.UUID7()
	}

	if l.CreatedAt.IsZero() {
		l.CreatedAt = date.Now(ctx).UTC()
	}

	return nil
}

// Updating rejects all single-model updates to preserve append-only semantics.
func (l *AITurnLog) Updating(_ context.Context, _ db.Values) error {
	return ErrAITurnLogImmutable
}

// Deleting rejects all single-model deletes to preserve append-only semantics.
func (l *AITurnLog) Deleting(_ context.Context) error {
	return ErrAITurnLogImmutable
}

// IsValidAITurnLogOutcome reports whether outcome is one of the allowed persisted values.
func IsValidAITurnLogOutcome(outcome string) bool {
	switch outcome {
	case AITurnLogOutcomeSent,
		AITurnLogOutcomeHandoffHuman,
		AITurnLogOutcomeAskText,
		AITurnLogOutcomeSkippedPreturn,
		AITurnLogOutcomeDiscardedRace,
		AITurnLogOutcomeFallbackHandoff,
		AITurnLogOutcomeError:
		return true
	default:
		return false
	}
}

// IsValidAITurnLogRetryCount reports whether retryCount is 0 or 1.
func IsValidAITurnLogRetryCount(retryCount int) bool {
	return retryCount == AITurnLogRetryNone || retryCount == AITurnLogRetryOnce
}

// SanitizeAITurnLogError redacts credentials, auth headers, API key tokens,
// storage paths, and internal database identifiers for internal telemetry.
func SanitizeAITurnLogError(raw string) *string {
	msg := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)

	msg = turnLogURLUserInfoPattern.ReplaceAllString(msg, "${1}[REDACTED]@")
	msg = turnLogJSONSecretPattern.ReplaceAllString(msg, `${1}"[REDACTED]"`)
	msg = turnLogJSONInternalIDPattern.ReplaceAllString(msg, `${1}"[REDACTED]"`)
	msg = turnLogHTMLDocPattern.ReplaceAllString(msg, "[REDACTED]")
	msg = turnLogHTMLDoctypePattern.ReplaceAllString(msg, "[REDACTED]")
	msg = turnLogHTMLSectionPattern.ReplaceAllString(msg, "[REDACTED]")
	msg = turnLogHTMLFragmentPattern.ReplaceAllString(msg, "[REDACTED]")
	msg = redactAITurnLogJSONPayloads(msg)
	msg = turnLogAuthHeaderPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = turnLogBearerBasicPattern.ReplaceAllString(msg, "${1} [REDACTED]")
	msg = turnLogAPIKeyTokenPattern.ReplaceAllString(msg, "[REDACTED]")
	msg = turnLogKVSecretPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = turnLogKVInternalIDPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = turnLogStoragePathPattern.ReplaceAllString(msg, "[REDACTED]")

	msg = strings.Join(strings.Fields(msg), " ")
	if msg == "" {
		return nil
	}

	if utf8.RuneCountInString(msg) > maxAITurnLogLastErrorRunes {
		runes := []rune(msg)
		msg = string(runes[:maxAITurnLogLastErrorRunes-3]) + "..."
	}

	return &msg
}

func redactAITurnLogJSONPayloads(s string) string {
	if !strings.ContainsAny(s, "{[") {
		return s
	}

	var out strings.Builder
	out.Grow(len(s))

	for i := 0; i < len(s); {
		if !looksLikeJSONPayloadStart(s, i) {
			out.WriteByte(s[i])
			i++
			continue
		}

		depth := 0
		inString := false
		escaped := false
		end := len(s)

		for k := i; k < len(s); k++ {
			ch := s[k]
			if inString {
				if escaped {
					escaped = false
					continue
				}
				if ch == '\\' {
					escaped = true
					continue
				}
				if ch == '"' {
					inString = false
				}
				continue
			}

			switch ch {
			case '"':
				inString = true
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					end = k + 1
					goto done
				}
			}
		}

	done:
		out.WriteString("[REDACTED]")
		i = end
	}

	return out.String()
}

func looksLikeJSONPayloadStart(s string, i int) bool {
	skipSpaces := func(idx int) int {
		for idx < len(s) && (s[idx] == ' ' || s[idx] == '\t') {
			idx++
		}
		return idx
	}

	switch s[i] {
	case '{':
		next := skipSpaces(i + 1)
		return next < len(s) && (s[next] == '"' || s[next] == '}')
	case '[':
		next := skipSpaces(i + 1)
		if next >= len(s) || s[next] != '{' {
			return false
		}
		inner := skipSpaces(next + 1)
		return inner < len(s) && (s[inner] == '"' || s[inner] == '}')
	default:
		return false
	}
}

// HasError reports whether a non-empty last_error is recorded on the turn log.
func (l AITurnLog) HasError() bool {
	return l.LastError != nil && strings.TrimSpace(*l.LastError) != ""
}

// ConversationQuery returns a tenant-scoped model query for this turn's conversation.
func (l AITurnLog) ConversationQuery() *model.Builder[Conversation] {
	return model.Query[Conversation]().
		WhereEq("tenant_id", l.TenantID).
		WhereEq("id", l.ConversationID)
}

// TriggerMessageQuery returns a tenant-scoped model query for this turn's trigger message.
func (l AITurnLog) TriggerMessageQuery() *model.Builder[Message] {
	q := model.Query[Message]().WhereEq("tenant_id", l.TenantID)
	if l.TriggerMessageID == nil {
		return q.WhereNull("id")
	}

	return q.WhereEq("id", *l.TriggerMessageID)
}

// ResponseMessageQuery returns a tenant-scoped model query for this turn's response message.
func (l AITurnLog) ResponseMessageQuery() *model.Builder[Message] {
	q := model.Query[Message]().WhereEq("tenant_id", l.TenantID)
	if l.ResponseMessageID == nil {
		return q.WhereNull("id")
	}

	return q.WhereEq("id", *l.ResponseMessageID)
}

// AgentQuery returns a tenant-scoped model query for this turn's AI agent.
func (l AITurnLog) AgentQuery() *model.Builder[Agent] {
	q := model.Query[Agent]().WhereEq("tenant_id", l.TenantID)
	if l.AgentID == nil {
		return q.WhereNull("id")
	}

	return q.WhereEq("id", *l.AgentID)
}

// AIProfileQuery returns a tenant-scoped model query for this turn's AI profile.
func (l AITurnLog) AIProfileQuery() *model.Builder[AIProfile] {
	q := model.Query[AIProfile]().WhereEq("tenant_id", l.TenantID)
	if l.AIProfileID == nil {
		return q.WhereNull("id")
	}

	return q.WhereEq("id", *l.AIProfileID)
}

// PrimaryModelQuery returns a tenant-scoped model query for this turn's primary AIModel.
func (l AITurnLog) PrimaryModelQuery() *model.Builder[AIModel] {
	q := model.Query[AIModel]().WhereEq("tenant_id", l.TenantID)
	if l.PrimaryModelID == nil {
		return q.WhereNull("id")
	}

	return q.WhereEq("id", *l.PrimaryModelID)
}

// DecisionModelQuery returns a tenant-scoped model query for this turn's optional decision AIModel.
func (l AITurnLog) DecisionModelQuery() *model.Builder[AIModel] {
	q := model.Query[AIModel]().WhereEq("tenant_id", l.TenantID)
	if l.DecisionModelID == nil {
		return q.WhereNull("id")
	}

	return q.WhereEq("id", *l.DecisionModelID)
}

// AITurnLogsForTenant scopes a model query to turn logs owned by tenantID.
func AITurnLogsForTenant(tenantID int64) func(*model.Builder[AITurnLog]) *model.Builder[AITurnLog] {
	return func(q *model.Builder[AITurnLog]) *model.Builder[AITurnLog] {
		return q.WhereEq("tenant_id", tenantID)
	}
}

// AITurnLogsForConversation scopes a model query to turn logs for conversationID within tenantID.
func AITurnLogsForConversation(tenantID, conversationID int64) func(*model.Builder[AITurnLog]) *model.Builder[AITurnLog] {
	return func(q *model.Builder[AITurnLog]) *model.Builder[AITurnLog] {
		return q.WhereEq("tenant_id", tenantID).WhereEq("conversation_id", conversationID)
	}
}

// AITurnLogsWithTenantRelations scopes an AITurnLog query to tenantID and eager-loads
// its relationships constrained to the same tenant.
func AITurnLogsWithTenantRelations(tenantID int64) func(*model.Builder[AITurnLog]) *model.Builder[AITurnLog] {
	return func(q *model.Builder[AITurnLog]) *model.Builder[AITurnLog] {
		return q.WhereEq("tenant_id", tenantID).
			WithWhere("conversation", func(cq *model.Builder[Conversation]) *model.Builder[Conversation] {
				return cq.WhereEq("tenant_id", tenantID)
			}).
			WithWhere("trigger_message", func(mq *model.Builder[Message]) *model.Builder[Message] {
				return mq.WhereEq("tenant_id", tenantID)
			}).
			WithWhere("response_message", func(mq *model.Builder[Message]) *model.Builder[Message] {
				return mq.WhereEq("tenant_id", tenantID)
			}).
			WithWhere("agent", func(aq *model.Builder[Agent]) *model.Builder[Agent] {
				return aq.WhereEq("tenant_id", tenantID)
			}).
			WithWhere("ai_profile", func(pq *model.Builder[AIProfile]) *model.Builder[AIProfile] {
				return pq.WhereEq("tenant_id", tenantID)
			}).
			WithWhere("primary_model", func(mq *model.Builder[AIModel]) *model.Builder[AIModel] {
				return mq.WhereEq("tenant_id", tenantID)
			}).
			WithWhere("decision_model", func(mq *model.Builder[AIModel]) *model.Builder[AIModel] {
				return mq.WhereEq("tenant_id", tenantID)
			})
	}
}

// AITurnLogsTable returns a tenant-scoped *db.Query over ai_turn_logs.
func AITurnLogsTable(tenantID int64) *db.Query {
	return db.Table(AITurnLog{}.TableName()).WhereEq("tenant_id", tenantID)
}

// AITurnLogsForConversationTable returns a tenant-scoped *db.Query over ai_turn_logs
// filtered to conversationID and ordered newest-first to match the composite index.
func AITurnLogsForConversationTable(tenantID, conversationID int64) *db.Query {
	return AITurnLogsTable(tenantID).
		WhereEq("conversation_id", conversationID).
		OrderByDesc("created_at").
		OrderByDesc("id")
}

// MarshalJSON serializes only public snake_case AITurnLog fields and sanitized
// relationships without internal IDs, credentials, or raw/internal last_error values.
func (l AITurnLog) MarshalJSON() ([]byte, error) {
	payload := safeAITurnLogResponse{
		UUID:                     l.UUID,
		Outcome:                  l.Outcome,
		JEVVerdict:               l.JEVVerdict,
		RetryCount:               l.RetryCount,
		PrimaryPromptTokens:      l.PrimaryPromptTokens,
		PrimaryCompletionTokens:  l.PrimaryCompletionTokens,
		DecisionPromptTokens:     l.DecisionPromptTokens,
		DecisionCompletionTokens: l.DecisionCompletionTokens,
		TotalTokens:              l.TotalTokens,
		PrimaryLatencyMS:         l.PrimaryLatencyMS,
		DecisionLatencyMS:        l.DecisionLatencyMS,
		TotalLatencyMS:           l.TotalLatencyMS,
		PrimaryCreditTier:        l.PrimaryCreditTier,
		DecisionCreditTier:       l.DecisionCreditTier,
		Reason:                   l.Reason,
		CreatedAt:                l.CreatedAt,
		Tenant:                   safeRelation(l.Tenant, l.RelationLoaded("tenant"), mapSafeTenant),
		Conversation:             safeRelation(l.Conversation, l.RelationLoaded("conversation"), identityConversation),
		TriggerMessage:           safeRelation(l.TriggerMessage, l.RelationLoaded("trigger_message"), mapSafeAttachmentMessage),
		ResponseMessage:          safeRelation(l.ResponseMessage, l.RelationLoaded("response_message"), mapSafeAttachmentMessage),
		Agent:                    safeRelation(l.Agent, l.RelationLoaded("agent"), mapSafeAgent),
		AIProfile:                safeRelation(l.AIProfile, l.RelationLoaded("ai_profile"), identityAIProfile),
		PrimaryModel:             safeRelation(l.PrimaryModel, l.RelationLoaded("primary_model"), identityAIModel),
		DecisionModel:            safeRelation(l.DecisionModel, l.RelationLoaded("decision_model"), identityAIModel),
	}

	return json.Marshal(payload)
}

// LogValue logs safe AITurnLog telemetry without internal IDs, credentials, or last_error text.
func (l AITurnLog) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.String("uuid", l.UUID),
		slog.String("outcome", l.Outcome),
		slog.Int("retry_count", l.RetryCount),
		slog.Bool("has_error", l.HasError()),
	}
	if l.JEVVerdict != nil {
		attrs = append(attrs, slog.String("jev_verdict", *l.JEVVerdict))
	}
	if l.TotalTokens != nil {
		attrs = append(attrs, slog.Int("total_tokens", *l.TotalTokens))
	}
	if l.TotalLatencyMS != nil {
		attrs = append(attrs, slog.Int("total_latency_ms", *l.TotalLatencyMS))
	}
	if l.PrimaryCreditTier != nil {
		attrs = append(attrs, slog.String("primary_credit_tier", *l.PrimaryCreditTier))
	}
	if l.DecisionCreditTier != nil {
		attrs = append(attrs, slog.String("decision_credit_tier", *l.DecisionCreditTier))
	}
	if !l.CreatedAt.IsZero() {
		attrs = append(attrs, slog.Time("created_at", l.CreatedAt))
	}
	if l.Tenant != nil {
		attrs = append(attrs, slog.String("tenant_uuid", l.Tenant.UUID))
	}
	if l.Conversation != nil {
		attrs = append(attrs, slog.String("conversation_uuid", l.Conversation.UUID))
	}
	if l.TriggerMessage != nil {
		attrs = append(attrs, slog.String("trigger_message_uuid", l.TriggerMessage.UUID))
	}
	if l.ResponseMessage != nil {
		attrs = append(attrs, slog.String("response_message_uuid", l.ResponseMessage.UUID))
	}
	if l.Agent != nil {
		attrs = append(attrs, slog.String("agent_uuid", l.Agent.UUID))
	}
	if l.AIProfile != nil {
		attrs = append(attrs, slog.Any("ai_profile", *l.AIProfile))
	}
	if l.PrimaryModel != nil {
		attrs = append(attrs, slog.Any("primary_model", *l.PrimaryModel))
	}
	if l.DecisionModel != nil {
		attrs = append(attrs, slog.Any("decision_model", *l.DecisionModel))
	}

	return slog.GroupValue(attrs...)
}

// Format prevents fmt formatting verbs from leaking internal IDs or last_error text.
func (l AITurnLog) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(
		f,
		"AITurnLog{uuid:%q, outcome:%q, retry_count:%d, has_error:%t}",
		l.UUID,
		l.Outcome,
		l.RetryCount,
		l.HasError(),
	)
}

type safeAITurnLogResponse struct {
	UUID                     string              `json:"uuid"`
	Outcome                  string              `json:"outcome"`
	JEVVerdict               *string             `json:"jev_verdict"`
	RetryCount               int                 `json:"retry_count"`
	PrimaryPromptTokens      *int                `json:"primary_prompt_tokens"`
	PrimaryCompletionTokens  *int                `json:"primary_completion_tokens"`
	DecisionPromptTokens     *int                `json:"decision_prompt_tokens"`
	DecisionCompletionTokens *int                `json:"decision_completion_tokens"`
	TotalTokens              *int                `json:"total_tokens"`
	PrimaryLatencyMS         *int                `json:"primary_latency_ms"`
	DecisionLatencyMS        *int                `json:"decision_latency_ms"`
	TotalLatencyMS           *int                `json:"total_latency_ms"`
	PrimaryCreditTier        *string             `json:"primary_credit_tier"`
	DecisionCreditTier       *string             `json:"decision_credit_tier"`
	Reason                   *string             `json:"reason"`
	CreatedAt                time.Time           `json:"created_at"`
	Tenant                   **safeTenant        `json:"tenant,omitzero"`
	Conversation             **Conversation      `json:"conversation,omitzero"`
	TriggerMessage           **safeAttachmentMsg `json:"trigger_message,omitzero"`
	ResponseMessage          **safeAttachmentMsg `json:"response_message,omitzero"`
	Agent                    **safeAgent         `json:"agent,omitzero"`
	AIProfile                **AIProfile         `json:"ai_profile,omitzero"`
	PrimaryModel             **AIModel           `json:"primary_model,omitzero"`
	DecisionModel            **AIModel           `json:"decision_model,omitzero"`
}
