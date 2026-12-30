package conversations

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/routing"

	"app/models"
)

const (
	maxAITurnTracesPerConversation = 50
	maxAITurnTraceReasonRunes      = 240
	maxAITurnTraceSourceRunes      = 100
	maxAITurnTraceItemTitleRunes   = 160
	maxAITurnTraceItemLookupUUIDs  = 500
)

var (
	traceTenantPathPattern   = regexp.MustCompile(`(?i)\btenants/\d+/[^\s"']+`)
	traceStoragePathPattern  = regexp.MustCompile(`(?i)\bstorage/app/[^\s"',;)}\]]+`)
	traceUnixDiskPathPattern = regexp.MustCompile(`(^|[\s"'=:(])(/(?:app|var|tmp|etc|home|users|opt|srv|mnt|volumes|storage|private)/[^\s"',;)}\]]+)`)
	traceWinDiskPathPattern  = regexp.MustCompile(`(?i)\b[a-z]:\\[^\s"',;)}\]]+`)
	traceRawVectorPattern    = regexp.MustCompile(`\[(?:\s*-?\d+(?:\.\d+)?\s*,){3,}\s*-?\d+(?:\.\d+)?\s*\]`)
)

// AITurnTraceChunkProp represents a projected, sanitized knowledge chunk
// reference from ai_turn_logs.retrieved_chunks.
type AITurnTraceChunkProp struct {
	ItemUUID       string  `json:"item_uuid"`
	ItemTitle      string  `json:"item_title"`
	CollectionUUID string  `json:"collection_uuid"`
	ChunkIndex     int     `json:"chunk_index"`
	Source         string  `json:"source"`
	Score          float64 `json:"score"`
}

// AITurnTraceProp represents a sanitized AI turn trace attached to
// conversation detail responses without internal IDs, secrets, or raw errors.
type AITurnTraceProp struct {
	UUID                string                 `json:"uuid"`
	TriggerMessageUUID  *string                `json:"trigger_message_uuid"`
	ResponseMessageUUID *string                `json:"response_message_uuid"`
	AgentName           *string                `json:"agent_name"`
	Outcome             string                 `json:"outcome"`
	JEVVerdict          *string                `json:"jev_verdict"`
	Reason              *string                `json:"reason"`
	RetrievalMode       *string                `json:"retrieval_mode"`
	RetrievedChunks     []AITurnTraceChunkProp `json:"retrieved_chunks"`
	RetryCount          int                    `json:"retry_count"`
	TotalTokens         *int                   `json:"total_tokens"`
	TotalLatencyMS      *int                   `json:"total_latency_ms"`
	CreatedAt           time.Time              `json:"created_at"`
}

type aiTurnTraceRow struct {
	UUID                string                           `db:"uuid"`
	TriggerMessageUUID  *string                          `db:"trigger_message_uuid"`
	ResponseMessageUUID *string                          `db:"response_message_uuid"`
	AgentName           *string                          `db:"agent_name"`
	Outcome             string                           `db:"outcome"`
	JEVVerdict          *string                          `db:"jev_verdict"`
	Reason              *string                          `db:"reason"`
	RetrievalMode       *string                          `db:"retrieval_mode"`
	RetrievedChunks     *db.JSON[[]AITurnTraceChunkProp] `db:"retrieved_chunks"`
	RetryCount          int                              `db:"retry_count"`
	TotalTokens         *int                             `db:"total_tokens"`
	TotalLatencyMS      *int                             `db:"total_latency_ms"`
	CreatedAt           time.Time                        `db:"created_at"`
}

type knowledgeItemTitleRow struct {
	UUID  string `db:"uuid"`
	Title string `db:"title"`
}

func loadAITurnTraces(ctx context.Context, tenantID, conversationID int64) ([]AITurnTraceProp, error) {
	rows, err := db.Table("ai_turn_logs AS tl").
		LeftJoinOn("messages AS tm", func(q *db.Query) *db.Query {
			return q.WhereColumn("tm.id", "=", "tl.trigger_message_id").
				WhereColumn("tm.tenant_id", "=", "tl.tenant_id")
		}).
		LeftJoinOn("messages AS rm", func(q *db.Query) *db.Query {
			return q.WhereColumn("rm.id", "=", "tl.response_message_id").
				WhereColumn("rm.tenant_id", "=", "tl.tenant_id")
		}).
		LeftJoinOn("agents AS ag", func(q *db.Query) *db.Query {
			return q.WhereColumn("ag.id", "=", "tl.agent_id").
				WhereColumn("ag.tenant_id", "=", "tl.tenant_id")
		}).
		Select(
			"tl.uuid",
			"tm.uuid AS trigger_message_uuid",
			"rm.uuid AS response_message_uuid",
			"ag.display_name AS agent_name",
			"tl.outcome",
			"tl.jev_verdict",
			"tl.reason",
			"tl.retrieval_mode",
			"tl.retrieved_chunks",
			"tl.retry_count",
			"tl.total_tokens",
			"tl.total_latency_ms",
			"tl.created_at",
		).
		WhereEq("tl.tenant_id", tenantID).
		WhereEq("tl.conversation_id", conversationID).
		OrderByDesc("tl.created_at").
		OrderByDesc("tl.id").
		Limit(maxAITurnTracesPerConversation).
		Get[aiTurnTraceRow](ctx)
	if err != nil {
		return nil, err
	}

	traces := make([]AITurnTraceProp, 0, len(rows))
	for _, row := range rows {
		traces = append(traces, projectAITurnTraceRow(row))
	}

	if err := enrichAITurnTraceChunkTitles(ctx, tenantID, traces); err != nil {
		return nil, err
	}

	return traces, nil
}

func projectAITurnTraceRow(row aiTurnTraceRow) AITurnTraceProp {
	return AITurnTraceProp{
		UUID:                strings.TrimSpace(row.UUID),
		TriggerMessageUUID:  normalizeOptionalUUID(row.TriggerMessageUUID),
		ResponseMessageUUID: normalizeOptionalUUID(row.ResponseMessageUUID),
		AgentName:           sanitizeTraceText(row.AgentName, maxAITurnTraceSourceRunes),
		Outcome:             row.Outcome,
		JEVVerdict:          sanitizeTraceText(row.JEVVerdict, maxAITurnTraceSourceRunes),
		Reason:              sanitizeTraceText(row.Reason, maxAITurnTraceReasonRunes),
		RetrievalMode:       sanitizeTraceText(row.RetrievalMode, maxAITurnTraceSourceRunes),
		RetrievedChunks:     projectRetrievedChunks(row.RetrievedChunks),
		RetryCount:          row.RetryCount,
		TotalTokens:         row.TotalTokens,
		TotalLatencyMS:      row.TotalLatencyMS,
		CreatedAt:           row.CreatedAt,
	}
}

func projectRetrievedChunks(raw *db.JSON[[]AITurnTraceChunkProp]) []AITurnTraceChunkProp {
	if raw == nil || len(raw.V) == 0 {
		return []AITurnTraceChunkProp{}
	}

	projected := make([]AITurnTraceChunkProp, 0, len(raw.V))
	for _, chunk := range raw.V {
		source := ""
		if clean := sanitizeTraceText(&chunk.Source, maxAITurnTraceSourceRunes); clean != nil {
			source = *clean
		}

		score := chunk.Score
		if math.IsNaN(score) || math.IsInf(score, 0) {
			score = 0
		}

		projected = append(projected, AITurnTraceChunkProp{
			ItemUUID:       sanitizeChunkUUID(chunk.ItemUUID),
			ItemTitle:      chunkTitleFallback(chunk.ChunkIndex),
			CollectionUUID: sanitizeChunkUUID(chunk.CollectionUUID),
			ChunkIndex:     chunk.ChunkIndex,
			Source:         source,
			Score:          score,
		})
	}

	return projected
}

func enrichAITurnTraceChunkTitles(ctx context.Context, tenantID int64, traces []AITurnTraceProp) error {
	itemUUIDs := collectAITurnTraceItemUUIDs(traces, maxAITurnTraceItemLookupUUIDs)
	if len(itemUUIDs) == 0 {
		return nil
	}

	rows, err := models.KnowledgeItemsTable(tenantID).
		Select("uuid", "title").
		WhereIn("uuid", itemUUIDs).
		Get[knowledgeItemTitleRow](ctx)
	if err != nil {
		return err
	}

	titlesByUUID := make(map[string]string, len(rows))
	for _, row := range rows {
		uuid := strings.ToLower(strings.TrimSpace(row.UUID))
		if uuid == "" {
			continue
		}
		if clean := sanitizeTraceText(&row.Title, maxAITurnTraceItemTitleRunes); clean != nil {
			titlesByUUID[uuid] = *clean
		}
	}

	applyAITurnTraceItemTitles(traces, titlesByUUID)
	return nil
}

func collectAITurnTraceItemUUIDs(traces []AITurnTraceProp, limit int) []string {
	if limit <= 0 || len(traces) == 0 {
		return nil
	}

	seen := make(map[string]struct{})
	uuids := make([]string, 0)

	for _, trace := range traces {
		for _, chunk := range trace.RetrievedChunks {
			candidate := strings.ToLower(strings.TrimSpace(chunk.ItemUUID))
			if candidate == "" || !routing.UUID(candidate) {
				continue
			}
			if _, exists := seen[candidate]; exists {
				continue
			}
			seen[candidate] = struct{}{}
			uuids = append(uuids, candidate)
			if len(uuids) >= limit {
				return uuids
			}
		}
	}

	return uuids
}

func applyAITurnTraceItemTitles(traces []AITurnTraceProp, titlesByUUID map[string]string) {
	for i := range traces {
		for j := range traces[i].RetrievedChunks {
			chunk := &traces[i].RetrievedChunks[j]
			key := strings.ToLower(strings.TrimSpace(chunk.ItemUUID))
			if key != "" && routing.UUID(key) {
				if title, ok := titlesByUUID[key]; ok && title != "" {
					chunk.ItemTitle = title
					continue
				}
			}
			chunk.ItemTitle = chunkTitleFallback(chunk.ChunkIndex)
		}
	}
}

func chunkTitleFallback(chunkIndex int) string {
	if chunkIndex < 0 {
		return "Snippet"
	}
	return fmt.Sprintf("Snippet #%d", chunkIndex+1)
}

func sanitizeChunkUUID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || routing.UUID(trimmed) {
		return trimmed
	}
	if clean := sanitizeTraceText(&trimmed, maxAITurnTraceSourceRunes); clean != nil {
		return *clean
	}
	return ""
}

func normalizeOptionalUUID(raw *string) *string {
	if raw == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func sanitizeTraceText(raw *string, maxRunes int) *string {
	if raw == nil {
		return nil
	}

	preRedacted := traceRawVectorPattern.ReplaceAllString(*raw, "[REDACTED]")
	sanitized := models.SanitizeAITurnLogError(preRedacted)
	if sanitized == nil {
		return nil
	}

	msg := *sanitized
	msg = traceTenantPathPattern.ReplaceAllString(msg, "[REDACTED]")
	msg = traceStoragePathPattern.ReplaceAllString(msg, "[REDACTED]")
	msg = traceUnixDiskPathPattern.ReplaceAllString(msg, "${1}[REDACTED]")
	msg = traceWinDiskPathPattern.ReplaceAllString(msg, "[REDACTED]")
	msg = traceRawVectorPattern.ReplaceAllString(msg, "[REDACTED]")
	msg = strings.Join(strings.Fields(msg), " ")
	if msg == "" {
		return nil
	}

	if maxRunes > 0 && utf8.RuneCountInString(msg) > maxRunes {
		runes := []rune(msg)
		if maxRunes > 3 {
			msg = string(runes[:maxRunes-3]) + "..."
		} else {
			msg = string(runes[:maxRunes])
		}
	}

	return &msg
}
