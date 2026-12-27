package services

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/models"
)

// DefaultWhatsAppMediaRejectionMessage is sent when an inbound WhatsApp media
// message arrives on an inbox configured with media_ingestion = 'reject'.
const DefaultWhatsAppMediaRejectionMessage = "Media attachments are not accepted in this inbox. Please send your message as text."

// WhatsAppMediaIngestionInput carries tenant-scoped identifiers and inbound
// media status for evaluating and applying Layer 1 inbox media ingestion.
type WhatsAppMediaIngestionInput struct {
	TenantID       int64
	InboxID        int64
	ConversationID int64
	HasAttachment  bool
	RejectionBody  string
}

// WhatsAppMediaIngestionDecision represents the Layer 1 inbox media ingestion
// decision evaluated strictly from inboxes.media_ingestion without consulting
// Layer 2 ai_profiles.media_policy.
type WhatsAppMediaIngestionDecision struct {
	Mode                  string
	Applied               bool
	ShouldStoreAttachment bool
	ShouldRejectWithReply bool
}

// WhatsAppMediaIngestionResult holds the Layer 1 ingestion decision along with
// any outbound system rejection message persisted for post-COMMIT delivery.
type WhatsAppMediaIngestionResult struct {
	Mode                  string
	Applied               bool
	ShouldStoreAttachment bool
	ShouldRejectWithReply bool
	RejectionMessage      *models.Message
}

// ResolveWhatsAppMediaIngestion evaluates Layer 1 media ingestion policy from
// inboxes.media_ingestion inside an active tenant-scoped transaction without
// mutating state or consulting ai_profiles.media_policy.
func ResolveWhatsAppMediaIngestion(ctx context.Context, tenantID, inboxID int64, hasAttachment bool) (WhatsAppMediaIngestionDecision, error) {
	if err := validateMediaIngestionTx(ctx, tenantID, inboxID); err != nil {
		return WhatsAppMediaIngestionDecision{}, err
	}

	inb, err := loadTenantInboxForIngestion(ctx, tenantID, inboxID)
	if err != nil {
		return WhatsAppMediaIngestionDecision{}, err
	}

	return evaluateWhatsAppMediaIngestion(inb, hasAttachment)
}

// ApplyWhatsAppMediaIngestion applies Layer 1 inboxes.media_ingestion before
// WhatsApp attachment ingestion inside an active tenant-scoped transaction.
//
// Only WhatsApp inboxes receiving an attachment trigger Layer 1 actions:
//   - 'store': allow pending attachment persistence and download dispatch
//   - 'ignore': skip attachment persistence without sending a reply
//   - 'reject': skip attachment persistence and create a pending outbound
//     system rejection message for post-COMMIT dispatch
func ApplyWhatsAppMediaIngestion(ctx context.Context, input WhatsAppMediaIngestionInput) (WhatsAppMediaIngestionResult, error) {
	if err := validateMediaIngestionTx(ctx, input.TenantID, input.InboxID); err != nil {
		return WhatsAppMediaIngestionResult{}, err
	}

	inb, err := loadTenantInboxForIngestion(ctx, input.TenantID, input.InboxID)
	if err != nil {
		return WhatsAppMediaIngestionResult{}, err
	}

	decision, err := evaluateWhatsAppMediaIngestion(inb, input.HasAttachment)
	if err != nil {
		return WhatsAppMediaIngestionResult{}, err
	}

	result := WhatsAppMediaIngestionResult{
		Mode:                  decision.Mode,
		Applied:               decision.Applied,
		ShouldStoreAttachment: decision.ShouldStoreAttachment,
		ShouldRejectWithReply: decision.ShouldRejectWithReply,
	}
	if !decision.ShouldRejectWithReply {
		return result, nil
	}

	if input.ConversationID <= 0 {
		return WhatsAppMediaIngestionResult{}, errors.New("ai media ingestion: conversationID must be positive for reject policy")
	}

	conv, err := model.Query[models.Conversation]().
		WhereEq("tenant_id", input.TenantID).
		WhereEq("id", input.ConversationID).
		WhereEq("inbox_id", inb.ID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return WhatsAppMediaIngestionResult{}, fmt.Errorf("ai media ingestion: conversation %d not found in tenant %d inbox %d", input.ConversationID, input.TenantID, inb.ID)
		}
		return WhatsAppMediaIngestionResult{}, fmt.Errorf("ai media ingestion: load conversation: %w", err)
	}

	rejectionBody := strings.TrimSpace(input.RejectionBody)
	if rejectionBody == "" {
		rejectionBody = DefaultWhatsAppMediaRejectionMessage
	}

	now := date.Now(ctx)
	rejectionMsg := models.Message{
		TenantID:       input.TenantID,
		UUID:           str.UUID7(),
		ConversationID: conv.ID,
		Direction:      models.MessageDirectionOutbound,
		SenderType:     models.MessageSenderTypeSystem,
		SenderAgentID:  nil,
		Body:           rejectionBody,
		DeliveryStatus: models.MessageDeliveryStatusPending,
		ChannelMetadata: db.NewJSON(map[string]any{
			"provider": models.InboxChannelWhatsApp,
			"reason":   "media_ingestion_rejected",
		}),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := model.Create(ctx, &rejectionMsg); err != nil {
		return WhatsAppMediaIngestionResult{}, fmt.Errorf("ai media ingestion: create rejection message: %w", err)
	}

	if err := model.Update(ctx, &conv, db.Values{
		"last_message_at": &now,
		"updated_at":      now,
	}); err != nil {
		return WhatsAppMediaIngestionResult{}, fmt.Errorf("ai media ingestion: update conversation: %w", err)
	}

	result.RejectionMessage = &rejectionMsg
	return result, nil
}

func validateMediaIngestionTx(ctx context.Context, tenantID, inboxID int64) error {
	if ctx == nil {
		return errors.New("ai media ingestion: context is required")
	}
	if tenantID <= 0 {
		return errors.New("ai media ingestion: tenantID must be positive")
	}
	if inboxID <= 0 {
		return errors.New("ai media ingestion: inboxID must be positive")
	}
	if !db.InTransaction(ctx) {
		return errors.New("ai media ingestion: active transaction is required")
	}

	currentTenantID, err := db.SelectOne[string](ctx, "SELECT COALESCE(current_setting('app.current_tenant_id', true), '')")
	if err != nil {
		return fmt.Errorf("ai media ingestion: read app.current_tenant_id: %w", err)
	}
	if currentTenantID == "" {
		return errors.New("ai media ingestion: app.current_tenant_id is not set")
	}
	if currentTenantID != strconv.FormatInt(tenantID, 10) {
		return fmt.Errorf("ai media ingestion: app.current_tenant_id %q does not match tenantID %d", currentTenantID, tenantID)
	}

	return nil
}

func loadTenantInboxForIngestion(ctx context.Context, tenantID, inboxID int64) (models.Inbox, error) {
	inb, err := model.Query[models.Inbox]().
		WhereEq("tenant_id", tenantID).
		WhereEq("id", inboxID).
		WhereNull("deleted_at").
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return models.Inbox{}, fmt.Errorf("ai media ingestion: inbox %d not found in tenant %d", inboxID, tenantID)
		}
		return models.Inbox{}, fmt.Errorf("ai media ingestion: load inbox: %w", err)
	}

	return inb, nil
}

func evaluateWhatsAppMediaIngestion(inb models.Inbox, hasAttachment bool) (WhatsAppMediaIngestionDecision, error) {
	mode := strings.TrimSpace(inb.MediaIngestion)
	if mode == "" {
		mode = models.InboxMediaIngestionStore
	}
	if !models.IsValidInboxMediaIngestion(mode) {
		return WhatsAppMediaIngestionDecision{}, fmt.Errorf("ai media ingestion: unsupported media_ingestion mode %q", mode)
	}

	if inb.Channel != models.InboxChannelWhatsApp || !hasAttachment {
		return WhatsAppMediaIngestionDecision{
			Mode:    mode,
			Applied: false,
		}, nil
	}

	switch mode {
	case models.InboxMediaIngestionStore:
		return WhatsAppMediaIngestionDecision{
			Mode:                  mode,
			Applied:               true,
			ShouldStoreAttachment: true,
		}, nil
	case models.InboxMediaIngestionIgnore:
		return WhatsAppMediaIngestionDecision{
			Mode:    mode,
			Applied: true,
		}, nil
	case models.InboxMediaIngestionReject:
		return WhatsAppMediaIngestionDecision{
			Mode:                  mode,
			Applied:               true,
			ShouldRejectWithReply: true,
		}, nil
	default:
		return WhatsAppMediaIngestionDecision{}, fmt.Errorf("ai media ingestion: unsupported media_ingestion mode %q", mode)
	}
}
