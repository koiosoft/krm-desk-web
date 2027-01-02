package conversations

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/models"
)

const (
	// ConversationWindowExpiringThreshold defines the remaining time at or below
	// which an active messaging window is classified as expiring.
	ConversationWindowExpiringThreshold = 4 * time.Hour

	ConversationTabOpen       = "open"
	ConversationTabUnassigned = "unassigned"
	ConversationTabMine       = "mine"
	ConversationTabClosed     = "closed"

	AIControlStateHuman    = "human"
	AIControlStateAIPaused = "ai_paused"
	AIControlStateAIActive = "ai_active"

	ConversationWindowExpiring = "expiring"
	ConversationWindowExpired  = "expired"
)

const (
	effectiveAgentKindSQL = "COALESCE(CASE WHEN a.is_active IS TRUE THEN a.kind ELSE '' END, '')"
	tabOpenWhereSQL       = "c.status = ?"
	tabUnassignedWhereSQL = "c.status = ? AND (c.assigned_agent_id IS NULL OR (c.ai_paused = TRUE AND " + effectiveAgentKindSQL + " <> ?))"
	tabMineWhereSQL       = "c.status = ? AND a.is_active IS TRUE AND a.kind = ? AND a.user_id = ?"
	tabClosedWhereSQL     = "c.status IN (?, ?)"
)

var ilikeEscaper = strings.NewReplacer(
	`\`, `\\`,
	`%`, `\%`,
	`_`, `\_`,
)

// ConversationFilters carries normalized, leniently parsed query filters for
// listing conversations and computing tab counts.
type ConversationFilters struct {
	InboxUUIDs        []string `json:"inbox_uuids"`
	Channels          []string `json:"channels"`
	Tab               string   `json:"tab"`
	AIState           string   `json:"ai_state"`
	Window            string   `json:"window"`
	Category          string   `json:"category"`
	Q                 string   `json:"q"`
	Status            string   `json:"status"`
	AssignedAgentUUID *string  `json:"assigned_agent_uuid"`
}

// ConversationTabCountsProp holds per-tab conversation counts over the base
// filtered scope excluding the active tab filter.
type ConversationTabCountsProp struct {
	Open       int `json:"open" db:"open_count"`
	Unassigned int `json:"unassigned" db:"unassigned_count"`
	Mine       int `json:"mine" db:"mine_count"`
	Closed     int `json:"closed" db:"closed_count"`
}

// ConversationStatusCountsProp holds per-status conversation counts over the
// base filtered scope, using the same predicates as the tab counts so that
// status_counts.open always matches tab_counts.open.
type ConversationStatusCountsProp struct {
	Open      int `json:"open" db:"open_count"`
	Abandoned int `json:"abandoned" db:"abandoned_count"`
	Resolved  int `json:"resolved" db:"resolved_count"`
}

// ParseConversationFilters parses and normalizes conversation list filters from
// the request query string, leniently ignoring invalid optional values.
func ParseConversationFilters(r *web.Request) ConversationFilters {
	if r == nil || r.URL == nil {
		return NormalizeConversationFilters(ConversationFilters{})
	}

	return ParseConversationFilterValues(r.URL.Query())
}

// ParseConversationFilterValues parses and normalizes conversation list filters
// from raw URL query values, supporting both list and CSV formats for
// inbox_uuids and channels.
func ParseConversationFilterValues(values url.Values) ConversationFilters {
	if len(values) == 0 {
		return NormalizeConversationFilters(ConversationFilters{})
	}

	var assignedAgentUUID *string
	if raw := lastQueryValue(values, "assigned_agent_uuid"); raw != "" {
		assignedAgentUUID = &raw
	}

	return NormalizeConversationFilters(ConversationFilters{
		InboxUUIDs:        extractListQueryValues(values, "inbox_uuids"),
		Channels:          extractListQueryValues(values, "channels"),
		Tab:               lastQueryValue(values, "tab"),
		AIState:           lastQueryValue(values, "ai_state"),
		Window:            lastQueryValue(values, "window"),
		Category:          lastQueryValue(values, "category"),
		Q:                 lastQueryValue(values, "q"),
		Status:            lastQueryValue(values, "status"),
		AssignedAgentUUID: assignedAgentUUID,
	})
}

// NormalizeConversationFilters trims, validates, and deduplicates filter values,
// discarding invalid optional entries without failing.
func NormalizeConversationFilters(filters ConversationFilters) ConversationFilters {
	filters.InboxUUIDs = normalizeTokenList(filters.InboxUUIDs, routing.UUID)
	filters.Channels = normalizeTokenList(filters.Channels, models.IsSupportedInboxChannel)
	filters.Tab = normalizeEnum(filters.Tab, ConversationTabOpen, ConversationTabUnassigned, ConversationTabMine, ConversationTabClosed)
	filters.AIState = normalizeEnum(filters.AIState, AIControlStateHuman, AIControlStateAIPaused, AIControlStateAIActive)
	filters.Window = normalizeEnum(filters.Window, ConversationWindowExpiring, ConversationWindowExpired)
	filters.Category = strings.TrimSpace(filters.Category)
	if len(filters.Category) > 100 {
		filters.Category = ""
	}
	filters.Q = strings.TrimSpace(filters.Q)
	filters.Status = normalizeEnum(filters.Status, models.ConversationStatusOpen, models.ConversationStatusAbandoned, models.ConversationStatusResolved)

	if filters.AssignedAgentUUID != nil {
		trimmed := strings.ToLower(strings.TrimSpace(*filters.AssignedAgentUUID))
		if trimmed == "" || !routing.UUID(trimmed) {
			filters.AssignedAgentUUID = nil
		} else {
			filters.AssignedAgentUUID = &trimmed
		}
	}

	return filters
}

// QueryValues serializes active normalized filters as query string values for
// pagination links.
func (f ConversationFilters) QueryValues() url.Values {
	values := url.Values{}
	if len(f.InboxUUIDs) > 0 {
		values.Set("inbox_uuids", strings.Join(f.InboxUUIDs, ","))
	}
	if len(f.Channels) > 0 {
		values.Set("channels", strings.Join(f.Channels, ","))
	}
	if f.Tab != "" {
		values.Set("tab", f.Tab)
	}
	if f.AIState != "" {
		values.Set("ai_state", f.AIState)
	}
	if f.Window != "" {
		values.Set("window", f.Window)
	}
	if f.Category != "" {
		values.Set("category", f.Category)
	}
	if f.Q != "" {
		values.Set("q", f.Q)
	}
	if f.Status != "" {
		values.Set("status", f.Status)
	}
	if f.AssignedAgentUUID != nil && *f.AssignedAgentUUID != "" {
		values.Set("assigned_agent_uuid", *f.AssignedAgentUUID)
	}

	return values
}

// ClassifyAIControlState determines the conversation's AI control state using
// precedence: active human agent -> ai_paused -> ai_active.
func ClassifyAIControlState(assignedAgent *AgentProp, aiPaused bool) string {
	if assignedAgent != nil && assignedAgent.IsActive && assignedAgent.Kind == models.AgentKindHuman {
		return AIControlStateHuman
	}
	if aiPaused {
		return AIControlStateAIPaused
	}

	return AIControlStateAIActive
}

// LeftJoinEffectiveAgent joins only active tenant-scoped assigned agents so
// inactive or deleted human agents are treated as non-human.
func LeftJoinEffectiveAgent(q *db.Query) *db.Query {
	return q.LeftJoinOn("agents AS a", func(j *db.Query) *db.Query {
		return j.WhereColumn("a.id", "=", "c.assigned_agent_id").
			WhereColumn("a.tenant_id", "=", "c.tenant_id").
			WhereEq("a.is_active", true)
	})
}

func joinConversationBaseTables(q *db.Query) *db.Query {
	return q.
		JoinOn("inboxes AS i", func(j *db.Query) *db.Query {
			return j.WhereColumn("i.id", "=", "c.inbox_id").
				WhereColumn("i.tenant_id", "=", "c.tenant_id")
		}).
		JoinOn("contacts AS ct", func(j *db.Query) *db.Query {
			return j.WhereColumn("ct.id", "=", "c.contact_id").
				WhereColumn("ct.tenant_id", "=", "c.tenant_id")
		})
}

// JoinConversationFilterTables joins inboxes, contacts, and effective assigned
// agents onto a conversations AS c query.
func JoinConversationFilterTables(q *db.Query) *db.Query {
	return LeftJoinEffectiveAgent(joinConversationBaseTables(q))
}

// ApplyConversationFilters applies all combined base filters and the active tab
// predicate to a conversation query joined with i, ct, and a.
func ApplyConversationFilters(ctx context.Context, q *db.Query, filters ConversationFilters, currentUserID int64) *db.Query {
	filtered := ApplyBaseConversationFilters(ctx, q, filters)

	return ApplyConversationTabFilter(filtered, filters.Tab, currentUserID)
}

// ApplyBaseConversationFilters applies tenant-independent base scope filters
// (inbox_uuids, channels, category, status, assigned_agent_uuid, ai_state,
// window, and q), excluding tab.
func ApplyBaseConversationFilters(ctx context.Context, q *db.Query, filters ConversationFilters) *db.Query {
	filters = NormalizeConversationFilters(filters)

	if len(filters.InboxUUIDs) > 0 {
		q = q.WhereIn("i.uuid", filters.InboxUUIDs)
	}
	if len(filters.Channels) > 0 {
		q = q.WhereIn("i.channel", filters.Channels)
	}
	if filters.Category != "" {
		q = q.WhereEq("i.category", filters.Category)
	}
	if filters.Status != "" {
		q = q.WhereEq("c.status", filters.Status)
	}
	if filters.AssignedAgentUUID != nil {
		q = q.WhereEq("a.uuid", *filters.AssignedAgentUUID)
	}

	switch filters.AIState {
	case AIControlStateHuman:
		q = q.WhereRaw(effectiveAgentKindSQL+" = ?", models.AgentKindHuman)
	case AIControlStateAIPaused:
		q = q.WhereRaw(effectiveAgentKindSQL+" <> ? AND c.ai_paused = TRUE", models.AgentKindHuman)
	case AIControlStateAIActive:
		q = q.WhereRaw(effectiveAgentKindSQL+" <> ? AND c.ai_paused = FALSE", models.AgentKindHuman)
	}

	switch filters.Window {
	case ConversationWindowExpiring:
		now := date.Now(ctx).UTC()
		threshold := now.Add(ConversationWindowExpiringThreshold)
		q = q.WhereNotNull("c.messaging_window_expires_at").
			WhereGt("c.messaging_window_expires_at", now).
			WhereLe("c.messaging_window_expires_at", threshold)
	case ConversationWindowExpired:
		now := date.Now(ctx).UTC()
		q = q.WhereNotNull("c.messaging_window_expires_at").
			WhereLe("c.messaging_window_expires_at", now)
	}

	if filters.Q != "" {
		pattern := "%" + escapeILIKEPattern(filters.Q) + "%"
		q = q.WhereGroup(func(g *db.Query) *db.Query {
			return g.WhereRaw("ct.name ILIKE ? ESCAPE ?", pattern, `\`).
				OrWhereRaw("ct.email ILIKE ? ESCAPE ?", pattern, `\`).
				OrWhereRaw("ct.phone ILIKE ? ESCAPE ?", pattern, `\`).
				OrWhereRaw("c.subject ILIKE ? ESCAPE ?", pattern, `\`).
				OrWhereRaw("EXISTS (SELECT 1 FROM messages AS m WHERE m.tenant_id = c.tenant_id AND m.conversation_id = c.id AND m.body ILIKE ? ESCAPE ?)", pattern, `\`)
		})
	}

	return q
}

// ApplyConversationTabFilter applies the selected tab predicate to a joined
// conversation query.
func ApplyConversationTabFilter(q *db.Query, tab string, currentUserID int64) *db.Query {
	switch normalizeEnum(tab, ConversationTabOpen, ConversationTabUnassigned, ConversationTabMine, ConversationTabClosed) {
	case ConversationTabOpen:
		return q.WhereRaw(tabOpenWhereSQL, models.ConversationStatusOpen)
	case ConversationTabUnassigned:
		return q.WhereRaw(tabUnassignedWhereSQL, models.ConversationStatusOpen, models.AgentKindHuman)
	case ConversationTabMine:
		if currentUserID <= 0 {
			return q.WhereRaw("0 = 1")
		}
		return q.WhereRaw(tabMineWhereSQL, models.ConversationStatusOpen, models.AgentKindHuman, currentUserID)
	case ConversationTabClosed:
		return q.WhereRaw(tabClosedWhereSQL, models.ConversationStatusAbandoned, models.ConversationStatusResolved)
	default:
		return q
	}
}

// LoadConversationTabCounts computes open, unassigned, mine, and closed tab
// counts in a single COUNT(*) FILTER (WHERE ...) query over the base filtered
// scope (excluding filters.Tab).
func LoadConversationTabCounts(
	ctx context.Context,
	tenantID, currentUserID int64,
	filters ConversationFilters,
) (ConversationTabCountsProp, error) {
	// Join agents without filtering is_active so assigned_agent_uuid matches
	// inactive agents consistently with baseConversationQuery; effectiveAgentKindSQL
	// and tabMineWhereSQL enforce a.is_active IS TRUE where required.
	base := joinConversationBaseTables(db.Table("conversations AS c")).
		LeftJoinOn("agents AS a", func(j *db.Query) *db.Query {
			return j.WhereColumn("a.id", "=", "c.assigned_agent_id").
				WhereColumn("a.tenant_id", "=", "c.tenant_id")
		}).
		WhereEq("c.tenant_id", tenantID)
	base = ApplyBaseConversationFilters(ctx, base, filters)

	query := base.
		SelectRaw("COUNT(*) FILTER (WHERE "+tabOpenWhereSQL+") AS open_count", models.ConversationStatusOpen).
		SelectRaw("COUNT(*) FILTER (WHERE "+tabUnassignedWhereSQL+") AS unassigned_count", models.ConversationStatusOpen, models.AgentKindHuman)

	if currentUserID <= 0 {
		query = query.SelectRaw("0 AS mine_count")
	} else {
		query = query.SelectRaw("COUNT(*) FILTER (WHERE "+tabMineWhereSQL+") AS mine_count", models.ConversationStatusOpen, models.AgentKindHuman, currentUserID)
	}

	query = query.SelectRaw("COUNT(*) FILTER (WHERE "+tabClosedWhereSQL+") AS closed_count", models.ConversationStatusAbandoned, models.ConversationStatusResolved)

	return query.First[ConversationTabCountsProp](ctx)
}

// LoadConversationStatusCounts computes open, abandoned, and resolved
// conversation counts in a single COUNT(*) FILTER (WHERE ...) query over the
// same base filtered scope used by LoadConversationTabCounts (excluding
// filters.Tab). The open predicate reuses tabOpenWhereSQL so that
// status_counts.open always equals tab_counts.open.
func LoadConversationStatusCounts(
	ctx context.Context,
	tenantID int64,
	filters ConversationFilters,
) (ConversationStatusCountsProp, error) {
	// Join agents without filtering is_active so assigned_agent_uuid matches
	// inactive agents consistently with baseConversationQuery and with
	// LoadConversationTabCounts.
	base := joinConversationBaseTables(db.Table("conversations AS c")).
		LeftJoinOn("agents AS a", func(j *db.Query) *db.Query {
			return j.WhereColumn("a.id", "=", "c.assigned_agent_id").
				WhereColumn("a.tenant_id", "=", "c.tenant_id")
		}).
		WhereEq("c.tenant_id", tenantID)
	base = ApplyBaseConversationFilters(ctx, base, filters)

	return base.
		SelectRaw("COUNT(*) FILTER (WHERE "+tabOpenWhereSQL+") AS open_count", models.ConversationStatusOpen).
		SelectRaw("COUNT(*) FILTER (WHERE c.status = ?) AS abandoned_count", models.ConversationStatusAbandoned).
		SelectRaw("COUNT(*) FILTER (WHERE c.status = ?) AS resolved_count", models.ConversationStatusResolved).
		First[ConversationStatusCountsProp](ctx)
}

func escapeILIKEPattern(text string) string {
	return ilikeEscaper.Replace(text)
}

func extractListQueryValues(values url.Values, key string) []string {
	var out []string
	appendTokens := func(rawVals []string) {
		for _, raw := range rawVals {
			for part := range strings.SplitSeq(raw, ",") {
				trimmed := strings.TrimSpace(part)
				if trimmed != "" {
					out = append(out, trimmed)
				}
			}
		}
	}

	appendTokens(values[key])
	appendTokens(values[key+"[]"])

	type indexedVals struct {
		index int
		vals  []string
	}
	prefix := key + "["
	var indexed []indexedVals
	for k, vals := range values {
		if !strings.HasPrefix(k, prefix) || !strings.HasSuffix(k, "]") {
			continue
		}
		inner := k[len(prefix) : len(k)-1]
		if inner == "" {
			continue
		}
		idx, err := strconv.Atoi(inner)
		if err != nil || idx < 0 {
			continue
		}
		indexed = append(indexed, indexedVals{index: idx, vals: vals})
	}
	slices.SortFunc(indexed, func(a, b indexedVals) int {
		return a.index - b.index
	})
	for _, entry := range indexed {
		appendTokens(entry.vals)
	}

	return out
}

func lastQueryValue(values url.Values, key string) string {
	vals := values[key]
	if len(vals) == 0 {
		return ""
	}

	return strings.TrimSpace(vals[len(vals)-1])
}

func normalizeTokenList(raw []string, valid func(string) bool) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		for part := range strings.SplitSeq(item, ",") {
			trimmed := strings.ToLower(strings.TrimSpace(part))
			if trimmed == "" || !valid(trimmed) {
				continue
			}
			if _, exists := seen[trimmed]; exists {
				continue
			}
			seen[trimmed] = struct{}{}
			out = append(out, trimmed)
		}
	}

	return out
}

func normalizeEnum(raw string, allowed ...string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if slices.Contains(allowed, trimmed) {
		return trimmed
	}

	return ""
}
