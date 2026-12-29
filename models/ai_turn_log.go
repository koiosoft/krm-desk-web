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

	AITurnLogRetrievalModeNone            = "none"
	AITurnLogRetrievalModeAlwaysOnly      = "always_only"
	AITurnLogRetrievalModeHybrid          = "hybrid"
	AITurnLogRetrievalModeLexicalFallback = "lexical_fallback"

	maxAITurnLogLastErrorRunes = 500
)

var (
	ErrAITurnLogImmutable            = errors.New("ai_turn_logs is append-only and cannot be modified or deleted")
	ErrInvalidAITurnLogOutcome       = errors.New("invalid ai turn log outcome")
	ErrInvalidAITurnLogRetryCount    = errors.New("invalid ai turn log retry_count: must be 0 or 1")
	ErrInvalidAITurnLogRetrievalMode = errors.New("invalid ai turn log retrieval_mode")
	ErrInvalidAITurnLogTelemetry     = errors.New("invalid ai turn log telemetry: token and latency values must be >= 0")
)

var (
	turnLogURLUserInfoPattern    = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/@\s]+@)`)
	turnLogJSONSecretPattern     = regexp.MustCompile(`(?i)("(?:api[_-]?key|x[-_]api[-_]key|encrypted[_-]api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|verify[_-]?token|bot[_-]?token|client[_-]?secret|webhook[_-]?secret|encrypted[_-]?config|app[_-]?secret|signing[_-]?secret|smtp[_-]?pass(?:word)?|password|passwd|secret|token|credential|credentials|authorization|private[_-]?key|(?:set[-_]?)?cookie)"\s*:\s*)"(?:\\.|[^"\\])*"`)
	turnLogJSONInternalIDPattern = regexp.MustCompile(`(?i)("(?:id|tenant_id|conversation_id|trigger_message_id|response_message_id|message_id|agent_id|assigned_agent_id|ai_profile_id|primary_model_id|decision_model_id|ai_provider_id|ai_model_id|embedding_model_id|collection_id|item_id|inbox_id|contact_id|sender_agent_id|user_id|attachment_id|storage_path)"\s*:\s*)(?:"(?:\\.|[^"\\])*"|-?\d+)`)
	turnLogAuthHeaderPattern     = regexp.MustCompile(`(?i)\b((?:authorization|x[-_]api[-_]key|api[-_]key)\s*[:=]\s*)(?:(?:bearer|basic|token)\s+)?(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|(?:\[REDACTED\]|[^\s,;)}\]])+)`)
	turnLogCookieHeaderPattern   = regexp.MustCompile(`(?i)\b((?:set[-_]?)?cookie\s*:\s*)(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|(?:\[REDACTED\]|[^\s,;)}\]])+(?:\s*;\s*(?:expires=(?:[A-Za-z]+,\s+\d{1,2}[\s-][A-Za-z]{3}[\s-]\d{2,4}\s+\d{2}:\d{2}:\d{2}\s+(?:GMT|UTC|[+-]\d{4})|(?:\[REDACTED\]|[^\s;)}\]])+)|(?:\[REDACTED\]|[^\s;)}\]])+))*(?:\s*,\s*(?:\[REDACTED\]|[A-Za-z0-9_.!#$%&'*+^` + "`" + `|~-]+=(?:\[REDACTED\]|[^\s,;)}\]])*)(?:\s*;\s*(?:expires=(?:[A-Za-z]+,\s+\d{1,2}[\s-][A-Za-z]{3}[\s-]\d{2,4}\s+\d{2}:\d{2}:\d{2}\s+(?:GMT|UTC|[+-]\d{4})|(?:\[REDACTED\]|[^\s;)}\]])+)|(?:\[REDACTED\]|[^\s;)}\]])+))*)*)`)
	turnLogBearerBasicPattern    = regexp.MustCompile(`(?i)\b(bearer|basic)\s+([A-Za-z0-9._~+/=-]+)`)
	turnLogAPIKeyTokenPattern    = regexp.MustCompile(`\b(?:sk-(?:or-|ant-|proj-|live-|test-)?[A-Za-z0-9._-]{8,}|gsk_[A-Za-z0-9._-]{8,}|AIza[A-Za-z0-9._-]{12,}|whsec_[A-Za-z0-9._-]{8,})\b`)
	turnLogKVSecretPattern       = regexp.MustCompile(`(?i)\b((?:api[_-]?key|x[-_]api[-_]key|encrypted[_-]api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|verify[_-]?token|bot[_-]?token|client[_-]?secret|webhook[_-]?secret|encrypted[_-]?config|app[_-]?secret|signing[_-]?secret|smtp[_-]?pass(?:word)?|password|passwd|secret|token|credential|credentials|authorization|private[_-]?key|(?:set[-_]?)?cookie)\s*[:=]\s*)("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|(?:\[REDACTED\]|[^\s,&;)}\]])+)`)
	turnLogKVInternalIDPattern   = regexp.MustCompile(`(?i)\b((?:id|tenant_id|conversation_id|trigger_message_id|response_message_id|message_id|agent_id|assigned_agent_id|ai_profile_id|primary_model_id|decision_model_id|ai_provider_id|ai_model_id|embedding_model_id|collection_id|item_id|inbox_id|contact_id|sender_agent_id|user_id|attachment_id|storage_path)\s*[:=]\s*)("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|(?:\[REDACTED\]|[^\s,&;)}\]])+)`)
	turnLogStoragePathPattern    = regexp.MustCompile(`(?i)\btenants/\d+/conversations/\d+/[^\s"']+`)
)

// AITurnLogRetrievedChunk summarizes a retrieved knowledge chunk stored in
// ai_turn_logs.retrieved_chunks without internal BIGINT IDs, PII, raw vectors,
// or unbounded chunk text.
type AITurnLogRetrievedChunk struct {
	ItemUUID       string  `json:"item_uuid"`
	CollectionUUID string  `json:"collection_uuid"`
	ChunkIndex     int     `json:"chunk_index"`
	Source         string  `json:"source"`
	Score          float64 `json:"score"`
}

type AITurnLog struct {
	model.Model

	ID                       int64                              `json:"-" db:"id"`
	TenantID                 int64                              `json:"-" db:"tenant_id"`
	UUID                     string                             `json:"uuid" db:"uuid"`
	ConversationID           int64                              `json:"-" db:"conversation_id"`
	TriggerMessageID         *int64                             `json:"-" db:"trigger_message_id"`
	ResponseMessageID        *int64                             `json:"-" db:"response_message_id"`
	AgentID                  *int64                             `json:"-" db:"agent_id"`
	AIProfileID              *int64                             `json:"-" db:"ai_profile_id"`
	PrimaryModelID           *int64                             `json:"-" db:"primary_model_id"`
	DecisionModelID          *int64                             `json:"-" db:"decision_model_id"`
	Outcome                  string                             `json:"outcome" db:"outcome"`
	JEVVerdict               *string                            `json:"jev_verdict" db:"jev_verdict"`
	RetryCount               int                                `json:"retry_count" db:"retry_count,default"`
	PrimaryPromptTokens      *int                               `json:"primary_prompt_tokens" db:"primary_prompt_tokens"`
	PrimaryCompletionTokens  *int                               `json:"primary_completion_tokens" db:"primary_completion_tokens"`
	DecisionPromptTokens     *int                               `json:"decision_prompt_tokens" db:"decision_prompt_tokens"`
	DecisionCompletionTokens *int                               `json:"decision_completion_tokens" db:"decision_completion_tokens"`
	TotalTokens              *int                               `json:"total_tokens" db:"total_tokens"`
	EmbeddingPromptTokens    int                                `json:"embedding_prompt_tokens" db:"embedding_prompt_tokens,default"`
	PrimaryLatencyMS         *int                               `json:"primary_latency_ms" db:"primary_latency_ms"`
	DecisionLatencyMS        *int                               `json:"decision_latency_ms" db:"decision_latency_ms"`
	TotalLatencyMS           *int                               `json:"total_latency_ms" db:"total_latency_ms"`
	EmbeddingLatencyMS       int                                `json:"embedding_latency_ms" db:"embedding_latency_ms,default"`
	RetrievalLatencyMS       int                                `json:"retrieval_latency_ms" db:"retrieval_latency_ms,default"`
	PrimaryCreditTier        *string                            `json:"primary_credit_tier" db:"primary_credit_tier"`
	DecisionCreditTier       *string                            `json:"decision_credit_tier" db:"decision_credit_tier"`
	RetrievalMode            *string                            `json:"retrieval_mode" db:"retrieval_mode"`
	RetrievedChunks          db.JSON[[]AITurnLogRetrievedChunk] `json:"retrieved_chunks" db:"retrieved_chunks,default"`
	Reason                   *string                            `json:"reason" db:"reason"`
	LastError                *string                            `json:"-" db:"last_error"`
	CreatedAt                time.Time                          `json:"created_at" db:"created_at"`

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
	if l.EmbeddingPromptTokens < 0 || l.EmbeddingLatencyMS < 0 || l.RetrievalLatencyMS < 0 {
		return ErrInvalidAITurnLogTelemetry
	}
	if l.RetrievalMode != nil && !IsValidAITurnLogRetrievalMode(*l.RetrievalMode) {
		return fmt.Errorf("%w: %q", ErrInvalidAITurnLogRetrievalMode, *l.RetrievalMode)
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

// IsValidAITurnLogRetrievalMode reports whether mode is one of the allowed persisted retrieval_mode values.
func IsValidAITurnLogRetrievalMode(mode string) bool {
	switch mode {
	case AITurnLogRetrievalModeNone,
		AITurnLogRetrievalModeAlwaysOnly,
		AITurnLogRetrievalModeHybrid,
		AITurnLogRetrievalModeLexicalFallback:
		return true
	default:
		return false
	}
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
	msg = redactAITurnLogJSONPayloads(msg)
	msg = redactAITurnLogHTMLPayloads(msg)
	msg = turnLogAuthHeaderPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = turnLogCookieHeaderPattern.ReplaceAllString(msg, "${1}[REDACTED]")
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

var (
	htmlStartTags = map[string]struct{}{
		"a": {}, "article": {}, "aside": {},
		"base": {}, "blockquote": {}, "body": {}, "br": {}, "button": {},
		"center": {}, "code": {},
		"details": {}, "dialog": {}, "div": {},
		"footer": {}, "form": {},
		"h1": {}, "h2": {}, "h3": {}, "h4": {}, "h5": {}, "h6": {}, "head": {}, "header": {}, "hr": {}, "html": {},
		"iframe": {}, "img": {}, "input": {},
		"li": {}, "link": {},
		"main": {}, "meta": {},
		"nav": {}, "noscript": {},
		"ol": {},
		"p":  {}, "pre": {},
		"script": {}, "section": {}, "span": {}, "strong": {}, "style": {}, "svg": {},
		"table": {}, "tbody": {}, "td": {}, "textarea": {}, "tfoot": {}, "th": {}, "thead": {}, "title": {}, "tr": {},
		"ul": {},
	}
	htmlVoidTags = map[string]struct{}{
		"area": {}, "base": {}, "br": {}, "col": {}, "embed": {}, "hr": {},
		"img": {}, "input": {}, "link": {}, "meta": {}, "param": {}, "source": {},
		"track": {}, "wbr": {},
	}
)

func redactAITurnLogHTMLPayloads(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}

	var out strings.Builder
	out.Grow(len(s))

	for i := 0; i < len(s); {
		if s[i] != '<' || !looksLikeHTMLPayloadStart(s, i) {
			out.WriteByte(s[i])
			i++
			continue
		}

		end := scanHTMLPayloadEnd(s, i)
		out.WriteString("[REDACTED]")
		i = end
	}

	return out.String()
}

func looksLikeHTMLPayloadStart(s string, i int) bool {
	if strings.HasPrefix(s[i:], "<!--") {
		return true
	}
	if isHTMLDoctypeStart(s, i) {
		return true
	}

	tag, _, closed, _, hasAttrs, ok := parseOpeningHTMLTag(s, i)
	if !ok {
		return false
	}
	if _, known := htmlStartTags[tag]; !known {
		return false
	}
	if tag == "a" && !closed && !hasAttrs {
		return false
	}

	return closed || hasAttrs || tag != "p"
}

func scanHTMLPayloadEnd(s string, start int) int {
	var stack []string
	i := start

	for i < len(s) {
		if len(stack) == 0 {
			j := i
			for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
				j++
			}
			if j >= len(s) || s[j] != '<' {
				break
			}
			if j > start {
				if tag, tagEnd, closed, ok := parseClosingHTMLTag(s, j); ok {
					if _, known := htmlStartTags[tag]; known {
						if !closed {
							return len(s)
						}
						i = tagEnd
						continue
					}
				}
				if !looksLikeHTMLPayloadStart(s, j) {
					break
				}
			}
			i = j
		}

		if s[i] != '<' {
			i++
			continue
		}

		if strings.HasPrefix(s[i:], "<!--") {
			if end := strings.Index(s[i+4:], "-->"); end >= 0 {
				i = i + 4 + end + 3
				continue
			}
			return len(s)
		}

		if isHTMLDoctypeStart(s, i) {
			end, closed := scanHTMLAngleEnd(s, i)
			if !closed {
				return len(s)
			}
			i = end
			continue
		}

		if tag, tagEnd, closed, ok := parseClosingHTMLTag(s, i); ok {
			if !closed {
				return len(s)
			}
			for idx := len(stack) - 1; idx >= 0; idx-- {
				if stack[idx] == tag {
					stack = stack[:idx]
					break
				}
			}
			i = tagEnd
			continue
		}

		if tag, tagEnd, closed, selfClosing, _, ok := parseOpeningHTMLTag(s, i); ok {
			if !closed {
				return len(s)
			}
			if tag == "script" || tag == "style" {
				closeEnd := findClosingRawHTMLTag(s, tagEnd, tag)
				if closeEnd < 0 {
					return len(s)
				}
				i = closeEnd
				continue
			}
			if _, isVoid := htmlVoidTags[tag]; !selfClosing && !isVoid {
				stack = append(stack, tag)
			}
			i = tagEnd
			continue
		}

		i++
	}

	return i
}

func isHTMLDoctypeStart(s string, i int) bool {
	const prefix = "<!doctype"
	if i+len(prefix) > len(s) || !strings.EqualFold(s[i:i+len(prefix)], prefix) {
		return false
	}
	if i+len(prefix) == len(s) {
		return true
	}
	next := s[i+len(prefix)]
	if next != ' ' && next != '\t' && next != '>' {
		return false
	}
	k := i + len(prefix)
	for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
		k++
	}
	if k == len(s) || s[k] == '>' {
		return true
	}
	if len(s)-k >= 4 && strings.EqualFold(s[k:k+4], "html") {
		return k+4 == len(s) || s[k+4] == ' ' || s[k+4] == '\t' || s[k+4] == '>'
	}
	return strings.HasPrefix("html", strings.ToLower(s[k:]))
}

func scanHTMLAngleEnd(s string, start int) (int, bool) {
	var quote byte
	for k := start + 1; k < len(s); k++ {
		ch := s[k]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '>':
			return k + 1, true
		}
	}
	return len(s), false
}

func parseClosingHTMLTag(s string, start int) (tag string, end int, closed bool, ok bool) {
	if start+2 >= len(s) || s[start] != '<' || s[start+1] != '/' || !isASCIILetter(s[start+2]) {
		return "", start, false, false
	}

	j := start + 3
	for j < len(s) && isHTMLTagNameChar(s[j]) {
		j++
	}
	tag = strings.ToLower(s[start+2 : j])

	for k := j; k < len(s); k++ {
		switch s[k] {
		case ' ', '\t':
		case '>':
			return tag, k + 1, true, true
		default:
			return "", start, false, false
		}
	}

	return tag, len(s), false, true
}

func parseOpeningHTMLTag(s string, start int) (tag string, end int, closed bool, selfClosing bool, hasAttrs bool, ok bool) {
	if start+1 >= len(s) || s[start] != '<' || !isASCIILetter(s[start+1]) {
		return "", start, false, false, false, false
	}

	j := start + 2
	for j < len(s) && isHTMLTagNameChar(s[j]) {
		j++
	}
	tag = strings.ToLower(s[start+1 : j])

	if j == len(s) {
		return tag, len(s), false, false, false, true
	}

	switch s[j] {
	case ' ', '\t':
		hasAttrs = true
	case '>':
		return tag, j + 1, true, false, false, true
	case '/':
		if j+1 < len(s) && s[j+1] == '>' {
			return tag, j + 2, true, true, false, true
		}
		if j+1 == len(s) {
			return tag, len(s), false, true, false, true
		}
		return "", start, false, false, false, false
	default:
		return "", start, false, false, false, false
	}

	var quote byte
	var lastNonSpace byte
	for k := j; k < len(s); k++ {
		ch := s[k]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
			lastNonSpace = ch
		case '<':
			return "", start, false, false, false, false
		case '>':
			return tag, k + 1, true, lastNonSpace == '/', hasAttrs, true
		case ' ', '\t':
		default:
			lastNonSpace = ch
		}
	}

	return tag, len(s), false, false, hasAttrs, true
}

func findClosingRawHTMLTag(s string, from int, tag string) int {
	for i := from; i < len(s); i++ {
		if s[i] != '<' {
			continue
		}
		if closedTag, end, closed, ok := parseClosingHTMLTag(s, i); ok && closedTag == tag {
			if !closed {
				return len(s)
			}
			return end
		}
	}
	return -1
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isHTMLTagNameChar(b byte) bool {
	return isASCIILetter(b) || (b >= '0' && b <= '9') || b == '-' || b == ':'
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
	retrievedChunks := l.RetrievedChunks.V
	if retrievedChunks == nil {
		retrievedChunks = []AITurnLogRetrievedChunk{}
	}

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
		EmbeddingPromptTokens:    l.EmbeddingPromptTokens,
		PrimaryLatencyMS:         l.PrimaryLatencyMS,
		DecisionLatencyMS:        l.DecisionLatencyMS,
		TotalLatencyMS:           l.TotalLatencyMS,
		EmbeddingLatencyMS:       l.EmbeddingLatencyMS,
		RetrievalLatencyMS:       l.RetrievalLatencyMS,
		PrimaryCreditTier:        l.PrimaryCreditTier,
		DecisionCreditTier:       l.DecisionCreditTier,
		RetrievalMode:            l.RetrievalMode,
		RetrievedChunks:          retrievedChunks,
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
	if l.EmbeddingPromptTokens > 0 {
		attrs = append(attrs, slog.Int("embedding_prompt_tokens", l.EmbeddingPromptTokens))
	}
	if l.TotalLatencyMS != nil {
		attrs = append(attrs, slog.Int("total_latency_ms", *l.TotalLatencyMS))
	}
	if l.EmbeddingLatencyMS > 0 {
		attrs = append(attrs, slog.Int("embedding_latency_ms", l.EmbeddingLatencyMS))
	}
	if l.RetrievalLatencyMS > 0 {
		attrs = append(attrs, slog.Int("retrieval_latency_ms", l.RetrievalLatencyMS))
	}
	if l.PrimaryCreditTier != nil {
		attrs = append(attrs, slog.String("primary_credit_tier", *l.PrimaryCreditTier))
	}
	if l.DecisionCreditTier != nil {
		attrs = append(attrs, slog.String("decision_credit_tier", *l.DecisionCreditTier))
	}
	if l.RetrievalMode != nil {
		attrs = append(attrs, slog.String("retrieval_mode", *l.RetrievalMode))
	}
	if len(l.RetrievedChunks.V) > 0 {
		attrs = append(attrs, slog.Int("retrieved_chunk_count", len(l.RetrievedChunks.V)))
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
	UUID                     string                    `json:"uuid"`
	Outcome                  string                    `json:"outcome"`
	JEVVerdict               *string                   `json:"jev_verdict"`
	RetryCount               int                       `json:"retry_count"`
	PrimaryPromptTokens      *int                      `json:"primary_prompt_tokens"`
	PrimaryCompletionTokens  *int                      `json:"primary_completion_tokens"`
	DecisionPromptTokens     *int                      `json:"decision_prompt_tokens"`
	DecisionCompletionTokens *int                      `json:"decision_completion_tokens"`
	TotalTokens              *int                      `json:"total_tokens"`
	EmbeddingPromptTokens    int                       `json:"embedding_prompt_tokens"`
	PrimaryLatencyMS         *int                      `json:"primary_latency_ms"`
	DecisionLatencyMS        *int                      `json:"decision_latency_ms"`
	TotalLatencyMS           *int                      `json:"total_latency_ms"`
	EmbeddingLatencyMS       int                       `json:"embedding_latency_ms"`
	RetrievalLatencyMS       int                       `json:"retrieval_latency_ms"`
	PrimaryCreditTier        *string                   `json:"primary_credit_tier"`
	DecisionCreditTier       *string                   `json:"decision_credit_tier"`
	RetrievalMode            *string                   `json:"retrieval_mode"`
	RetrievedChunks          []AITurnLogRetrievedChunk `json:"retrieved_chunks"`
	Reason                   *string                   `json:"reason"`
	CreatedAt                time.Time                 `json:"created_at"`
	Tenant                   **safeTenant              `json:"tenant,omitzero"`
	Conversation             **Conversation            `json:"conversation,omitzero"`
	TriggerMessage           **safeAttachmentMsg       `json:"trigger_message,omitzero"`
	ResponseMessage          **safeAttachmentMsg       `json:"response_message,omitzero"`
	Agent                    **safeAgent               `json:"agent,omitzero"`
	AIProfile                **AIProfile               `json:"ai_profile,omitzero"`
	PrimaryModel             **AIModel                 `json:"primary_model,omitzero"`
	DecisionModel            **AIModel                 `json:"decision_model,omitzero"`
}
