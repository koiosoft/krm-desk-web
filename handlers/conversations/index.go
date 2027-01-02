package conversations

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	laravelauth "go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	appconfig "app/config"
	"app/middleware"
	"app/models"
	"app/services"
)

const conversationsPerPage = 25

// UserProp represents the sanitized authenticated user exposed to Inertia pages.
type UserProp struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// TenantProp represents a tenant workspace exposed to Inertia pages.
type TenantProp struct {
	UUID          string  `json:"uuid"`
	Name          string  `json:"name"`
	Slug          string  `json:"slug"`
	BrandPrimary  string  `json:"brand_primary"`
	BrandAccent   string  `json:"brand_accent"`
	LogoURL       *string `json:"logo_url"`
	DefaultLocale string  `json:"default_locale"`
}

// MembershipProp represents the user's membership in the active tenant.
type MembershipProp struct {
	Role         string     `json:"role" db:"role"`
	Availability string     `json:"availability" db:"availability"`
	LastActiveAt *time.Time `json:"last_active_at" db:"last_active_at"`
}

// ConversationInboxProp represents sanitized inbox metadata for conversation
// history, including soft-deleted inboxes without exposing config or secrets.
type ConversationInboxProp struct {
	UUID      string     `json:"uuid"`
	Name      string     `json:"name"`
	Channel   string     `json:"channel"`
	Category  string     `json:"category"`
	IsActive  bool       `json:"is_active"`
	DeletedAt *time.Time `json:"deleted_at"`
	OpenCount int        `json:"open_count"`
}

// ContactProp represents the public contact summary serialized in conversations.
type ContactProp struct {
	UUID       string  `json:"uuid"`
	Name       string  `json:"name"`
	Email      *string `json:"email"`
	Phone      *string `json:"phone"`
	ExternalID *string `json:"external_id"`
}

// AgentProp represents a sanitized agent summary using UUID references without
// internal numeric agent_id or user_id values.
type AgentProp struct {
	UUID        string `json:"uuid"`
	Kind        string `json:"kind"`
	DisplayName string `json:"display_name"`
	IsActive    bool   `json:"is_active"`
}

// ConversationProp represents a sanitized conversation list item.
type ConversationProp struct {
	UUID                     string                `json:"uuid"`
	Status                   string                `json:"status"`
	InteractionType          string                `json:"interaction_type"`
	MessagingWindowExpiresAt *string               `json:"messaging_window_expires_at"`
	Subject                  *string               `json:"subject"`
	ExternalThreadID         *string               `json:"external_thread_id"`
	ChannelMetadata          map[string]any        `json:"channel_metadata"`
	LastMessageAt            *time.Time            `json:"last_message_at"`
	UnreadCount              int                   `json:"unread_count"`
	AIPaused                 bool                  `json:"ai_paused"`
	AIPauseReason            *string               `json:"ai_pause_reason"`
	AIControlState           string                `json:"ai_control_state"`
	CreatedAt                time.Time             `json:"created_at"`
	UpdatedAt                time.Time             `json:"updated_at"`
	Inbox                    ConversationInboxProp `json:"inbox"`
	Contact                  ContactProp           `json:"contact"`
	AssignedAgent            *AgentProp            `json:"assigned_agent"`
}

// AttachmentProp represents a sanitized message attachment summary without
// internal IDs, storage paths, or unsafe last_error values.
type AttachmentProp struct {
	UUID             string    `json:"uuid"`
	OriginalFilename string    `json:"original_filename"`
	MimeType         string    `json:"mime_type"`
	SizeBytes        int64     `json:"size_bytes"`
	ExternalMediaID  *string   `json:"external_media_id"`
	Status           string    `json:"status"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// MessageProp represents a sanitized message within a selected conversation.
type MessageProp struct {
	UUID              string            `json:"uuid"`
	Direction         string            `json:"direction"`
	SenderType        string            `json:"sender_type"`
	SenderAgent       *AgentProp        `json:"sender_agent"`
	Body              string            `json:"body"`
	DeliveryStatus    string            `json:"delivery_status"`
	ExternalMessageID *string           `json:"external_message_id"`
	ChannelMetadata   map[string]any    `json:"channel_metadata"`
	SystemEvent       *string           `json:"system_event,omitempty"`
	SystemParams      map[string]string `json:"system_params,omitempty"`
	Attempts          int64             `json:"attempts"`
	LastError         *string           `json:"last_error"`
	Attachments       []AttachmentProp  `json:"attachments"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`
}

// ConversationDetailProp represents the selected conversation and its ordered messages.
type ConversationDetailProp struct {
	ConversationProp
	Messages []MessageProp `json:"messages"`
}

type tenantRow struct {
	ID            int64   `db:"id"`
	UUID          string  `db:"uuid"`
	Name          string  `db:"name"`
	Slug          string  `db:"slug"`
	BrandPrimary  string  `db:"brand_primary"`
	BrandAccent   string  `db:"brand_accent"`
	LogoURL       *string `db:"logo_url"`
	DefaultLocale string  `db:"default_locale"`
}

type conversationRow struct {
	ID                       int64                   `db:"id"`
	UUID                     string                  `db:"uuid"`
	Status                   string                  `db:"status"`
	InteractionType          string                  `db:"interaction_type"`
	MessagingWindowExpiresAt *time.Time              `db:"messaging_window_expires_at"`
	Subject                  *string                 `db:"subject"`
	ExternalThreadID         *string                 `db:"external_thread_id"`
	ChannelMetadata          db.JSON[map[string]any] `db:"channel_metadata"`
	LastMessageAt            *time.Time              `db:"last_message_at"`
	UnreadCount              int                     `db:"unread_count"`
	AIPaused                 bool                    `db:"ai_paused"`
	AIPauseReason            *string                 `db:"ai_pause_reason"`
	CreatedAt                time.Time               `db:"created_at"`
	UpdatedAt                time.Time               `db:"updated_at"`
	InboxUUID                string                  `db:"inbox_uuid"`
	InboxName                string                  `db:"inbox_name"`
	InboxChannel             string                  `db:"inbox_channel"`
	InboxCategory            string                  `db:"inbox_category"`
	InboxIsActive            bool                    `db:"inbox_is_active"`
	InboxDeletedAt           *time.Time              `db:"inbox_deleted_at"`
	ContactUUID              string                  `db:"contact_uuid"`
	ContactName              string                  `db:"contact_name"`
	ContactEmail             *string                 `db:"contact_email"`
	ContactPhone             *string                 `db:"contact_phone"`
	ContactExternalID        *string                 `db:"contact_external_id"`
	AgentUUID                *string                 `db:"agent_uuid"`
	AgentKind                *string                 `db:"agent_kind"`
	AgentDisplayName         *string                 `db:"agent_display_name"`
	AgentIsActive            *bool                   `db:"agent_is_active"`
}

type inboxRow struct {
	ID        int64      `db:"id"`
	UUID      string     `db:"uuid"`
	Name      string     `db:"name"`
	Channel   string     `db:"channel"`
	Category  string     `db:"category"`
	IsActive  bool       `db:"is_active"`
	DeletedAt *time.Time `db:"deleted_at"`
}

type inboxOpenCountRow struct {
	InboxID int64 `db:"inbox_id"`
	Count   int   `db:"count"`
}

type agentRow struct {
	UUID        string `db:"uuid"`
	Kind        string `db:"kind"`
	DisplayName string `db:"display_name"`
	IsActive    bool   `db:"is_active"`
}

type contactRow struct {
	UUID       string  `db:"uuid"`
	Name       string  `db:"name"`
	Email      *string `db:"email"`
	Phone      *string `db:"phone"`
	ExternalID *string `db:"external_id"`
}

type messageRow struct {
	ID                int64                   `db:"id"`
	UUID              string                  `db:"uuid"`
	Direction         string                  `db:"direction"`
	SenderType        string                  `db:"sender_type"`
	Body              string                  `db:"body"`
	DeliveryStatus    string                  `db:"delivery_status"`
	ExternalMessageID *string                 `db:"external_message_id"`
	ChannelMetadata   db.JSON[map[string]any] `db:"channel_metadata"`
	Attempts          int64                   `db:"attempts"`
	LastError         *string                 `db:"last_error"`
	CreatedAt         time.Time               `db:"created_at"`
	UpdatedAt         time.Time               `db:"updated_at"`
	AgentUUID         *string                 `db:"agent_uuid"`
	AgentKind         *string                 `db:"agent_kind"`
	AgentDisplayName  *string                 `db:"agent_display_name"`
	AgentIsActive     *bool                   `db:"agent_is_active"`
}

type attachmentRow struct {
	MessageID        int64     `db:"message_id"`
	UUID             string    `db:"uuid"`
	OriginalFilename string    `db:"original_filename"`
	MimeType         string    `db:"mime_type"`
	SizeBytes        int64     `db:"size_bytes"`
	ExternalMediaID  *string   `db:"external_media_id"`
	Status           string    `db:"status"`
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

// Index handles GET /conversations and renders Conversations/Index with
// selected_conversation = null, paginated conversations, and active filters.
func Index(r *web.Request) *web.Response {
	return renderIndex(r, "")
}

// Show handles GET /conversations/{uuid} and renders Conversations/Index with
// selected_conversation and its messages loaded alongside the conversation list.
func Show(r *web.Request) *web.Response {
	convUUID := r.PathValue("uuid")
	if !routing.UUID(convUUID) {
		return web.Abort(http.StatusNotFound)
	}

	return renderIndex(r, convUUID)
}

func renderIndex(r *web.Request, selectedUUID string) *web.Response {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return web.Abort(http.StatusMethodNotAllowed)
	}

	user := models.CurrentUser(r)
	if user == nil || user.ID <= 0 || !r.HasSession() {
		return web.Redirect("/login")
	}

	activeTenantID, ok := r.Session().Value[int64](middleware.ActiveTenantSessionKey)
	if !ok || activeTenantID <= 0 {
		return web.Redirect("/login")
	}

	filters := ParseConversationFilters(r)

	var (
		tenants              []TenantProp
		activeTenant         TenantProp
		membership           MembershipProp
		conversations        *pagination.Paginator[ConversationProp]
		tabCounts            ConversationTabCountsProp
		statusCounts         ConversationStatusCountsProp
		selectedConversation *ConversationDetailProp
		aiTurnTraces         []AITurnTraceProp
		unauthorized         bool
		notFound             bool
		inboxes              []ConversationInboxProp
		agents               []AgentProp
		contacts             []ContactProp
	)

	err := (services.TenantContext{}).WithTenantTx(r, activeTenantID, user.ID, func(txCtx context.Context) error {
		var found bool
		var loadErr error
		tenants, activeTenant, found, loadErr = loadActiveTenants(txCtx, user.ID, activeTenantID)
		if loadErr != nil {
			return loadErr
		}
		if !found {
			unauthorized = true
			return nil
		}

		membership, loadErr = loadMembership(txCtx, activeTenantID, user.ID)
		if loadErr != nil {
			if db.IsNotFound(loadErr) {
				unauthorized = true
				return nil
			}
			return loadErr
		}

		if selectedUUID != "" {
			detail, conversationID, detailErr := loadSelectedConversationWithID(txCtx, activeTenantID, selectedUUID)
			if detailErr != nil {
				if db.IsNotFound(detailErr) {
					notFound = true
					return nil
				}
				return detailErr
			}
			selectedConversation = &detail

			aiTurnTraces, loadErr = loadAITurnTraces(txCtx, activeTenantID, conversationID)
			if loadErr != nil {
				return loadErr
			}
		}

		conversations, loadErr = loadConversations(txCtx, activeTenantID, user.ID, filters, r.Page(conversationsPerPage))
		if loadErr != nil {
			return loadErr
		}

		tabCounts, loadErr = LoadConversationTabCounts(txCtx, activeTenantID, user.ID, filters)
		if loadErr != nil {
			return loadErr
		}

		statusCounts, loadErr = LoadConversationStatusCounts(txCtx, activeTenantID, filters)
		if loadErr != nil {
			return loadErr
		}

		inboxes, loadErr = loadInboxes(txCtx, activeTenantID)
		if loadErr != nil {
			return loadErr
		}

		agents, loadErr = loadAgents(txCtx, activeTenantID)
		if loadErr != nil {
			return loadErr
		}

		contacts, loadErr = loadContacts(txCtx, activeTenantID)
		return loadErr
	})
	if err != nil {
		return web.Fail(err)
	}
	if unauthorized {
		return invalidateAndRedirect(r, user.ID)
	}
	if notFound {
		return web.Abort(http.StatusNotFound)
	}
	env := config.From(r).App.Env
	canSimulateInbound := env == config.Local || env == config.Testing

	paginationProp, err := conversationPaginationProp(conversations)
	if err != nil {
		return web.Fail(err)
	}

	appDefault := ""
	if localeCfg := appconfig.LocaleFrom(r); localeCfg != nil {
		appDefault = localeCfg.Default
	}
	tenantDefault := activeTenant.DefaultLocale

	props := inertia.Props{
		"auth.user": UserProp{
			Name:  user.Name,
			Email: user.Email,
		},
		"active_tenant":         activeTenant,
		"tenants":               tenants,
		"membership":            membership,
		"conversations":         paginationProp,
		"selected_conversation": selectedConversation,
		"filters":               filters,
		"tab_counts":            tabCounts,
		"status_counts":         statusCounts,
		"filtered_total":        conversations.Total(),
		"inboxes":               inboxes,
		"agents":                agents,
		"contacts":              contacts,
		"can_simulate_inbound":  canSimulateInbound,
		"locale":                models.ResolveLocale(user.Locale, &tenantDefault, appDefault),
	}
	if selectedUUID != "" {
		props["ai_turn_traces"] = aiTurnTraces
	}

	return inertia.Render("Conversations/Index", props)
}

func loadActiveTenants(ctx context.Context, userID, activeTenantID int64) ([]TenantProp, TenantProp, bool, error) {
	rows, err := db.Select[tenantRow](ctx, `
		SELECT t.id, t.uuid, t.name, t.slug, t.brand_primary, t.brand_accent, t.logo_url, t.default_locale
		FROM tenants t
		INNER JOIN tenant_users tu ON tu.tenant_id = t.id
		WHERE tu.user_id = ?
		  AND t.is_active = TRUE
		ORDER BY t.id ASC
	`, userID)
	if err != nil {
		return nil, TenantProp{}, false, err
	}

	tenants := make([]TenantProp, 0, len(rows))
	var activeTenant TenantProp
	found := false

	for _, row := range rows {
		prop := TenantProp{
			UUID:          row.UUID,
			Name:          row.Name,
			Slug:          row.Slug,
			BrandPrimary:  row.BrandPrimary,
			BrandAccent:   row.BrandAccent,
			LogoURL:       row.LogoURL,
			DefaultLocale: row.DefaultLocale,
		}
		tenants = append(tenants, prop)
		if row.ID == activeTenantID {
			activeTenant = prop
			found = true
		}
	}

	return tenants, activeTenant, found, nil
}

func loadMembership(ctx context.Context, tenantID, userID int64) (MembershipProp, error) {
	return db.SelectOne[MembershipProp](ctx, `
		SELECT tu.role, tu.availability, tu.last_active_at
		FROM tenant_users tu
		INNER JOIN tenants t ON t.id = tu.tenant_id
		WHERE tu.tenant_id = ?
		  AND tu.user_id = ?
		  AND t.is_active = TRUE
		LIMIT 1
	`, tenantID, userID)
}

func baseConversationQuery(tenantID int64) *db.Query {
	// Join inboxes without filtering deleted_at so historical conversations from
	// soft-deleted inboxes remain accessible in conversation history.
	return db.Table("conversations AS c").
		JoinOn("inboxes AS i", func(q *db.Query) *db.Query {
			return q.WhereColumn("i.id", "=", "c.inbox_id").
				WhereColumn("i.tenant_id", "=", "c.tenant_id")
		}).
		JoinOn("contacts AS ct", func(q *db.Query) *db.Query {
			return q.WhereColumn("ct.id", "=", "c.contact_id").
				WhereColumn("ct.tenant_id", "=", "c.tenant_id")
		}).
		LeftJoinOn("agents AS a", func(q *db.Query) *db.Query {
			return q.WhereColumn("a.id", "=", "c.assigned_agent_id").
				WhereColumn("a.tenant_id", "=", "c.tenant_id")
		}).
		Select(
			"c.id",
			"c.uuid",
			"c.status",
			"c.interaction_type",
			"c.messaging_window_expires_at",
			"c.subject",
			"c.external_thread_id",
			"c.channel_metadata",
			"c.last_message_at",
			"c.unread_count",
			"c.ai_paused",
			"c.ai_pause_reason",
			"c.created_at",
			"c.updated_at",
			"i.uuid AS inbox_uuid",
			"i.name AS inbox_name",
			"i.channel AS inbox_channel",
			"i.category AS inbox_category",
			"i.is_active AS inbox_is_active",
			"i.deleted_at AS inbox_deleted_at",
			"ct.uuid AS contact_uuid",
			"ct.name AS contact_name",
			"ct.email AS contact_email",
			"ct.phone AS contact_phone",
			"ct.external_id AS contact_external_id",
			"a.uuid AS agent_uuid",
			"a.kind AS agent_kind",
			"a.display_name AS agent_display_name",
			"a.is_active AS agent_is_active",
		).
		WhereEq("c.tenant_id", tenantID)
}

func loadConversations(
	ctx context.Context,
	tenantID int64,
	currentUserID int64,
	filters ConversationFilters,
	page pagination.Page,
) (*pagination.Paginator[ConversationProp], error) {
	query := ApplyConversationFilters(ctx, baseConversationQuery(tenantID), filters, currentUserID)

	paged, err := query.
		OrderByRaw("COALESCE(c.last_message_at, c.created_at) DESC, c.id DESC").
		Paginate[conversationRow](ctx, page)
	if err != nil {
		return nil, err
	}

	return paged.Map(mapConversationRow).Appends(filters.QueryValues()), nil
}

func conversationPaginationProp(p *pagination.Paginator[ConversationProp]) (map[string]any, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}

	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}

	links := p.Links()
	entries, ok := payload["links"].([]any)
	if !ok {
		return payload, nil
	}
	for i, entry := range entries {
		if i >= len(links) {
			break
		}
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if links[i].URL == "" && strings.HasPrefix(links[i].Label, "...") {
			item["page"] = nil
			continue
		}
		if _, hasPage := item["page"]; !hasPage {
			item["page"] = nil
		}
	}

	return payload, nil
}

func loadInboxes(ctx context.Context, tenantID int64) ([]ConversationInboxProp, error) {
	rows, err := db.Table("inboxes").
		Select(
			"id",
			"uuid",
			"name",
			"channel",
			"category",
			"is_active",
			"deleted_at",
		).
		WhereEq("tenant_id", tenantID).
		WhereNull("deleted_at").
		OrderBy("id").
		Get[inboxRow](ctx)
	if err != nil {
		return nil, err
	}

	inboxes := make([]ConversationInboxProp, 0, len(rows))
	inboxIDs := make([]int64, 0, len(rows))
	for _, row := range rows {
		inboxIDs = append(inboxIDs, row.ID)
		inboxes = append(inboxes, ConversationInboxProp{
			UUID:      row.UUID,
			Name:      row.Name,
			Channel:   row.Channel,
			Category:  row.Category,
			IsActive:  row.IsActive,
			DeletedAt: row.DeletedAt,
		})
	}

	counts, err := loadInboxOpenCounts(ctx, tenantID, inboxIDs)
	if err != nil {
		return nil, err
	}

	for i, row := range rows {
		inboxes[i].OpenCount = counts[row.ID]
	}

	return inboxes, nil
}

func loadInboxOpenCounts(ctx context.Context, tenantID int64, inboxIDs []int64) (map[int64]int, error) {
	if len(inboxIDs) == 0 {
		return map[int64]int{}, nil
	}

	rows, err := db.Table("conversations").
		Select("inbox_id").
		SelectRaw("COUNT(*) AS count").
		WhereEq("tenant_id", tenantID).
		WhereEq("status", models.ConversationStatusOpen).
		WhereIn("inbox_id", inboxIDs).
		GroupBy("inbox_id").
		Get[inboxOpenCountRow](ctx)
	if err != nil {
		return nil, err
	}

	counts := make(map[int64]int, len(rows))
	for _, row := range rows {
		counts[row.InboxID] = row.Count
	}

	return counts, nil
}

func loadAgents(ctx context.Context, tenantID int64) ([]AgentProp, error) {
	rows, err := db.Table("agents").
		Select(
			"uuid",
			"kind",
			"display_name",
			"is_active",
		).
		WhereEq("tenant_id", tenantID).
		OrderBy("id").
		Get[agentRow](ctx)
	if err != nil {
		return nil, err
	}

	agents := make([]AgentProp, 0, len(rows))
	for _, row := range rows {
		agents = append(agents, AgentProp{
			UUID:        row.UUID,
			Kind:        row.Kind,
			DisplayName: row.DisplayName,
			IsActive:    row.IsActive,
		})
	}

	return agents, nil
}

func loadContacts(ctx context.Context, tenantID int64) ([]ContactProp, error) {
	rows, err := db.Table("contacts").
		Select(
			"uuid",
			"name",
			"email",
			"phone",
			"external_id",
		).
		WhereEq("tenant_id", tenantID).
		OrderBy("id").
		Get[contactRow](ctx)
	if err != nil {
		return nil, err
	}

	contacts := make([]ContactProp, 0, len(rows))
	for _, row := range rows {
		contacts = append(contacts, ContactProp{
			UUID:       row.UUID,
			Name:       row.Name,
			Email:      row.Email,
			Phone:      row.Phone,
			ExternalID: row.ExternalID,
		})
	}

	return contacts, nil
}

func loadSelectedConversation(ctx context.Context, tenantID int64, convUUID string) (ConversationDetailProp, error) {
	detail, _, err := loadSelectedConversationWithID(ctx, tenantID, convUUID)
	return detail, err
}

const maxConversationMessages = 200

func loadSelectedConversationWithID(ctx context.Context, tenantID int64, convUUID string) (ConversationDetailProp, int64, error) {
	row, err := baseConversationQuery(tenantID).
		WhereEq("c.uuid", convUUID).
		First[conversationRow](ctx)
	if err != nil {
		return ConversationDetailProp{}, 0, err
	}

	msgRows, err := db.Table("messages AS m").
		LeftJoinOn("agents AS sa", func(q *db.Query) *db.Query {
			return q.WhereColumn("sa.id", "=", "m.sender_agent_id").
				WhereColumn("sa.tenant_id", "=", "m.tenant_id")
		}).
		Select(
			"m.id",
			"m.uuid",
			"m.direction",
			"m.sender_type",
			"m.body",
			"m.delivery_status",
			"m.external_message_id",
			"m.channel_metadata",
			"m.attempts",
			"m.last_error",
			"m.created_at",
			"m.updated_at",
			"sa.uuid AS agent_uuid",
			"sa.kind AS agent_kind",
			"sa.display_name AS agent_display_name",
			"sa.is_active AS agent_is_active",
		).
		WhereEq("m.tenant_id", tenantID).
		WhereEq("m.conversation_id", row.ID).
		OrderByDesc("m.created_at").
		OrderByDesc("m.id").
		Limit(maxConversationMessages).
		Get[messageRow](ctx)
	if err != nil {
		return ConversationDetailProp{}, 0, err
	}
	for i, j := 0, len(msgRows)-1; i < j; i, j = i+1, j-1 {
		msgRows[i], msgRows[j] = msgRows[j], msgRows[i]
	}

	msgIDs := make([]int64, 0, len(msgRows))
	for _, msg := range msgRows {
		msgIDs = append(msgIDs, msg.ID)
	}

	attachmentsByMessageID := make(map[int64][]AttachmentProp, len(msgIDs))
	if len(msgIDs) > 0 {
		attRows, attErr := db.Table("attachments").
			Select(
				"message_id",
				"uuid",
				"original_filename",
				"mime_type",
				"size_bytes",
				"external_media_id",
				"status",
				"created_at",
				"updated_at",
			).
			WhereEq("tenant_id", tenantID).
			WhereIn("message_id", msgIDs).
			OrderBy("id").
			Get[attachmentRow](ctx)
		if attErr != nil {
			return ConversationDetailProp{}, 0, attErr
		}

		for _, att := range attRows {
			attachmentsByMessageID[att.MessageID] = append(attachmentsByMessageID[att.MessageID], AttachmentProp{
				UUID:             att.UUID,
				OriginalFilename: att.OriginalFilename,
				MimeType:         att.MimeType,
				SizeBytes:        att.SizeBytes,
				ExternalMediaID:  att.ExternalMediaID,
				Status:           att.Status,
				CreatedAt:        att.CreatedAt,
				UpdatedAt:        att.UpdatedAt,
			})
		}
	}

	messages := make([]MessageProp, 0, len(msgRows))
	for _, msg := range msgRows {
		attachments := attachmentsByMessageID[msg.ID]
		if attachments == nil {
			attachments = []AttachmentProp{}
		}

		systemEvent, systemParams := projectSystemNote(msg.Direction, msg.SenderType, msg.ChannelMetadata.V)

		messages = append(messages, MessageProp{
			UUID:              msg.UUID,
			Direction:         msg.Direction,
			SenderType:        msg.SenderType,
			SenderAgent:       mapAgentProp(msg.AgentUUID, msg.AgentKind, msg.AgentDisplayName, msg.AgentIsActive),
			Body:              msg.Body,
			DeliveryStatus:    msg.DeliveryStatus,
			ExternalMessageID: msg.ExternalMessageID,
			ChannelMetadata:   normalizeMetadata(msg.ChannelMetadata.V),
			SystemEvent:       systemEvent,
			SystemParams:      systemParams,
			Attempts:          msg.Attempts,
			LastError:         sanitizeLastError(msg.LastError),
			Attachments:       attachments,
			CreatedAt:         msg.CreatedAt,
			UpdatedAt:         msg.UpdatedAt,
		})
	}

	return ConversationDetailProp{
		ConversationProp: mapConversationRow(row),
		Messages:         messages,
	}, row.ID, nil
}

func mapConversationRow(row conversationRow) ConversationProp {
	var messagingWindowExpiresAt *string
	if row.MessagingWindowExpiresAt != nil {
		formatted := row.MessagingWindowExpiresAt.UTC().Format(time.RFC3339)
		messagingWindowExpiresAt = &formatted
	}
	assignedAgent := mapAgentProp(row.AgentUUID, row.AgentKind, row.AgentDisplayName, row.AgentIsActive)

	return ConversationProp{
		UUID:                     row.UUID,
		Status:                   row.Status,
		InteractionType:          row.InteractionType,
		MessagingWindowExpiresAt: messagingWindowExpiresAt,
		Subject:                  row.Subject,
		ExternalThreadID:         row.ExternalThreadID,
		ChannelMetadata:          normalizeMetadata(row.ChannelMetadata.V),
		LastMessageAt:            row.LastMessageAt,
		UnreadCount:              row.UnreadCount,
		AIPaused:                 row.AIPaused,
		AIPauseReason:            row.AIPauseReason,
		AIControlState:           ClassifyAIControlState(assignedAgent, row.AIPaused),
		CreatedAt:                row.CreatedAt,
		UpdatedAt:                row.UpdatedAt,
		Inbox: ConversationInboxProp{
			UUID:      row.InboxUUID,
			Name:      row.InboxName,
			Channel:   row.InboxChannel,
			Category:  row.InboxCategory,
			IsActive:  row.InboxIsActive,
			DeletedAt: row.InboxDeletedAt,
		},
		Contact: ContactProp{
			UUID:       row.ContactUUID,
			Name:       row.ContactName,
			Email:      row.ContactEmail,
			Phone:      row.ContactPhone,
			ExternalID: row.ContactExternalID,
		},
		AssignedAgent: assignedAgent,
	}
}

func mapAgentProp(uuid, kind, displayName *string, isActive *bool) *AgentProp {
	if uuid == nil || *uuid == "" {
		return nil
	}

	prop := &AgentProp{
		UUID: *uuid,
	}
	if kind != nil {
		prop.Kind = *kind
	}
	if displayName != nil {
		prop.DisplayName = *displayName
	}
	if isActive != nil {
		prop.IsActive = *isActive
	}

	return prop
}

func normalizeMetadata(meta map[string]any) map[string]any {
	if meta == nil {
		return map[string]any{}
	}

	return meta
}

func projectSystemNote(direction, senderType string, metadata map[string]any) (*string, map[string]string) {
	if direction != models.MessageDirectionInternalNote || senderType != models.MessageSenderTypeSystem {
		return nil, nil
	}

	systemEvent, systemParams := models.ExtractSystemEvent(metadata)
	if systemEvent == nil {
		return nil, nil
	}
	if len(systemParams) == 0 {
		systemParams = nil
	}

	return systemEvent, systemParams
}

// Raw last_error can carry upstream error bodies, stack traces, internal IDs, and credentials, so clients only ever receive a fixed safe message...
const clientSafeDeliveryErrorMsg = "Message delivery failed. Please try again."

func sanitizeLastError(raw *string) *string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}

	msg := clientSafeDeliveryErrorMsg
	return &msg
}

// stripReservedMetadata removes client-controlled keys that must not be set via
// form input: whatsapp_*, wa_*, to, and wa_id. These are reserved for webhook
// processing and internal state management. Nonreserved metadata is preserved.
func stripReservedMetadata(meta map[string]any) map[string]any {
	if len(meta) == 0 {
		return nil
	}

	result := make(map[string]any, len(meta))
	for key, value := range meta {
		lowerKey := strings.ToLower(strings.TrimSpace(key))
		if lowerKey == "to" || lowerKey == "wa_id" {
			continue
		}
		if strings.HasPrefix(lowerKey, "whatsapp_") || strings.HasPrefix(lowerKey, "wa_") {
			continue
		}
		result[key] = value
	}

	return result
}

func invalidateAndRedirect(r *web.Request, userID int64) *web.Response {
	if config.From(r).Session.Driver == "redis" && r.HasSession() {
		if sessionID := r.Session().ID(); sessionID != "" {
			if err := (services.SessionIndex{}).RevokeOne(r, userID, sessionID); err != nil {
				return web.Fail(err)
			}
		}
	}

	if err := laravelauth.Logout(r); err != nil {
		return web.Fail(err)
	}

	inertia.ClearHistory(r)

	return web.Redirect("/login")
}
