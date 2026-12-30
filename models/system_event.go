package models

import (
	"maps"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	SystemEventInactivityAbandoned = "inactivity_abandoned"
	SystemEventReopenHumanToBot    = "reopen_human_to_bot"
	SystemEventHumanTakeover       = "human_takeover"
	SystemEventReturnToAI          = "return_to_ai"
	SystemEventAgentAssigned       = "agent_assigned"
	SystemEventJEVHandoff          = "jev_handoff"
	SystemEventMediaPolicyHandoff  = "media_policy_handoff"
	SystemEventAIFallbackHandoff   = "ai_fallback_handoff"

	SystemParamAgentName = "agent_name"
	SystemParamReason    = "reason"

	MaxSystemParamRunes = 200
)

var supportedSystemEventCodes = []string{
	SystemEventInactivityAbandoned,
	SystemEventReopenHumanToBot,
	SystemEventHumanTakeover,
	SystemEventReturnToAI,
	SystemEventAgentAssigned,
	SystemEventJEVHandoff,
	SystemEventMediaPolicyHandoff,
	SystemEventAIFallbackHandoff,
}

var (
	systemEventTenantPathPattern   = regexp.MustCompile(`(?i)\btenants/\d+/[^\s"']+`)
	systemEventStoragePathPattern  = regexp.MustCompile(`(?i)\bstorage/app/[^\s"',;)}\]]+`)
	systemEventUnixDiskPathPattern = regexp.MustCompile(`(?i)(^|[\s"'=:(])(/(?:app|var|tmp|etc|home|users|opt|srv|mnt|volumes|storage|private)/[^\s"',;)}\]]+)`)
	systemEventWinDiskPathPattern  = regexp.MustCompile(`(?i)\b[a-z]:\\[^\s"',;)}\]]+`)
	systemEventRawVectorPattern    = regexp.MustCompile(`\[(?:\s*-?\d+(?:\.\d+)?\s*,){3,}\s*-?\d+(?:\.\d+)?\s*\]`)
	systemEventEncryptedKVPattern  = regexp.MustCompile(`(?i)\b(encrypted_[a-z0-9_]+\s*[:=]\s*)("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|(?:\[REDACTED\]|[^\s,&;)}\]])+)`)
	systemEventExtraIDKVPattern    = regexp.MustCompile(`(?i)\b((?:external_message_id|external_thread_id|visitor_id|webhook_id|whatsapp_id|wa_id|phone_number_id)\s*[:=]\s*)("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|(?:\[REDACTED\]|[^\s,&;)}\]])+)`)
	systemEventExtraJSONPattern    = regexp.MustCompile(`(?i)("(?:encrypted_[a-z0-9_]+|external_message_id|external_thread_id|visitor_id|webhook_id|whatsapp_id|wa_id|phone_number_id)"\s*:\s*)(?:"(?:\\.|[^"\\])*"|-?\d+)`)
)

// SupportedSystemEventCodes returns a fresh copy of the closed system_event catalogue.
func SupportedSystemEventCodes() []string {
	codes := make([]string, len(supportedSystemEventCodes))
	copy(codes, supportedSystemEventCodes)

	return codes
}

// IsValidSystemEventCode reports whether code matches a canonical system_event code.
func IsValidSystemEventCode(code string) bool {
	for _, supported := range supportedSystemEventCodes {
		if code == supported {
			return true
		}
	}

	return false
}

// SanitizeSystemEventCode trims whitespace and returns the canonical system_event
// code when it belongs to the closed catalogue, or ("", false) otherwise.
func SanitizeSystemEventCode(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if !IsValidSystemEventCode(trimmed) {
		return "", false
	}

	return trimmed, true
}

// SanitizeSystemParams filters raw parameters to the explicit whitelist
// (agent_name and reason), trims and caps each value at 200 runes, and applies
// trace/error-style sensitive-text redaction to reason.
func SanitizeSystemParams(raw map[string]any) map[string]string {
	sanitized := map[string]string{}
	if len(raw) == 0 {
		return sanitized
	}

	if rawName, ok := stringValue(raw[SystemParamAgentName]); ok {
		if name := sanitizeSystemAgentName(rawName); name != "" {
			sanitized[SystemParamAgentName] = name
		}
	}

	if rawReason, ok := stringValue(raw[SystemParamReason]); ok {
		if reason := sanitizeSystemReason(rawReason); reason != "" {
			sanitized[SystemParamReason] = reason
		}
	}

	return sanitized
}

// MergeSystemEventMetadata additively merges a validated system_event and
// sanitized system_params into a shallow copy of existing metadata without
// replacing body, control_event, ai_pause_reason, or other existing keys.
func MergeSystemEventMetadata(existing map[string]any, eventCode string, params map[string]any) map[string]any {
	merged := make(map[string]any, len(existing)+2)
	maps.Copy(merged, existing)

	code, ok := SanitizeSystemEventCode(eventCode)
	if !ok {
		return merged
	}

	merged["system_event"] = code
	if sanitized := SanitizeSystemParams(params); len(sanitized) > 0 {
		paramMap := make(map[string]any, len(sanitized))
		for k, v := range sanitized {
			paramMap[k] = v
		}
		merged["system_params"] = paramMap
	} else {
		delete(merged, "system_params")
	}

	return merged
}

// ExtractSystemEvent reads and sanitizes system_event and system_params from
// channel metadata, returning (nil, empty map) when no valid system event exists.
func ExtractSystemEvent(metadata map[string]any) (*string, map[string]string) {
	if len(metadata) == 0 {
		return nil, map[string]string{}
	}

	rawEvent, ok := stringValue(metadata["system_event"])
	if !ok {
		return nil, map[string]string{}
	}

	code, valid := SanitizeSystemEventCode(rawEvent)
	if !valid {
		return nil, map[string]string{}
	}

	var params map[string]string
	switch typed := metadata["system_params"].(type) {
	case map[string]any:
		params = SanitizeSystemParams(typed)
	case map[string]string:
		asAny := make(map[string]any, len(typed))
		for k, v := range typed {
			asAny[k] = v
		}
		params = SanitizeSystemParams(asAny)
	default:
		params = map[string]string{}
	}

	return &code, params
}

func stringValue(raw any) (string, bool) {
	switch v := raw.(type) {
	case string:
		return v, true
	case *string:
		if v == nil {
			return "", false
		}
		return *v, true
	default:
		return "", false
	}
}

func sanitizeSystemAgentName(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)

	return sanitizeSystemText(cleaned)
}

func sanitizeSystemReason(raw string) string {
	return sanitizeSystemText(raw)
}

func sanitizeSystemText(raw string) string {
	preRedacted := systemEventRawVectorPattern.ReplaceAllString(raw, "[REDACTED]")
	sanitized := SanitizeAITurnLogError(preRedacted)
	if sanitized == nil {
		return ""
	}

	msg := *sanitized
	msg = systemEventTenantPathPattern.ReplaceAllString(msg, "[REDACTED]")
	msg = systemEventStoragePathPattern.ReplaceAllString(msg, "[REDACTED]")
	msg = systemEventUnixDiskPathPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = systemEventWinDiskPathPattern.ReplaceAllString(msg, "[REDACTED]")
	msg = systemEventExtraJSONPattern.ReplaceAllString(msg, `${1}"[REDACTED]"`)
	msg = systemEventEncryptedKVPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = systemEventExtraIDKVPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = systemEventRawVectorPattern.ReplaceAllString(msg, "[REDACTED]")
	msg = strings.Join(strings.Fields(msg), " ")
	if msg == "" {
		return ""
	}

	return capSystemParamRunes(msg, MaxSystemParamRunes)
}

func capSystemParamRunes(val string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(val) <= maxRunes {
		return val
	}

	runes := []rune(val)
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}

	return string(runes[:maxRunes-3]) + "..."
}
