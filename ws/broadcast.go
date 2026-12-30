package ws

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/broadcast"
	"go.laravel.com/db"

	"app/conversation"
	"app/models"
)

const (
	EventInboxUpdated         = "inbox.updated"
	EventConversationCreated  = "conversation.created"
	EventConversationUpdated  = "conversation.updated"
	EventConversationAssigned = "conversation.assigned"
	EventMessageReceived      = "message.received"
	EventMessageSent          = "message.sent"
	EventInternalNoteCreated  = "internal_note.created"
	EventTyping               = "conversation.typing"
	EventAvailabilityUpdated  = "availability.updated"
	EventAttachmentUpdated    = "attachment.updated"
)

// ErrUncommittedTransaction is returned when a transactional broadcast helper
// is called before the enclosing database transaction has committed.
var ErrUncommittedTransaction = errors.New("ws: transactional broadcasts must be published after COMMIT")

// TenantInboxesChannel returns the private Reverb channel for a tenant's inbox
// and agent feed: private-tenant.{tenant_uuid}.inboxes.
func TenantInboxesChannel(tenantUUID string) (broadcast.Channel, error) {
	if err := validateChannelSegment("tenant_uuid", tenantUUID); err != nil {
		return broadcast.Channel{}, err
	}

	ch := broadcast.Private("tenant." + tenantUUID + ".inboxes")
	if err := ch.Validate(); err != nil {
		return broadcast.Channel{}, err
	}

	return ch, nil
}

// ConversationChannel returns the private Reverb channel for a single
// conversation: private-tenant.{tenant_uuid}.conversation.{conversation_uuid}.
func ConversationChannel(tenantUUID, conversationUUID string) (broadcast.Channel, error) {
	if err := validateChannelSegment("tenant_uuid", tenantUUID); err != nil {
		return broadcast.Channel{}, err
	}
	if err := validateChannelSegment("conversation_uuid", conversationUUID); err != nil {
		return broadcast.Channel{}, err
	}

	ch := broadcast.Private("tenant." + tenantUUID + ".conversation." + conversationUUID)
	if err := ch.Validate(); err != nil {
		return broadcast.Channel{}, err
	}

	return ch, nil
}

// InboxUpdated is the safe Reverb payload for tenant inbox updates.
type InboxUpdated struct {
	TenantUUID string    `json:"tenant_uuid"`
	InboxUUID  string    `json:"inbox_uuid"`
	Name       string    `json:"name,omitempty"`
	Channel    string    `json:"channel,omitempty"`
	Category   string    `json:"category,omitempty"`
	IsActive   *bool     `json:"is_active,omitempty"`
	Action     string    `json:"action,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (e InboxUpdated) BroadcastOn() []broadcast.Channel {
	return []broadcast.Channel{broadcast.Private("tenant." + e.TenantUUID + ".inboxes")}
}

func (e InboxUpdated) BroadcastAs() string {
	return EventInboxUpdated
}

// NewInboxUpdated constructs an InboxUpdated payload without exposing internal
// IDs, encrypted_config, or webhook_secret from models.Inbox.
func NewInboxUpdated(tenantUUID string, in models.Inbox, action string, updatedAt time.Time) InboxUpdated {
	active := in.IsActive

	return InboxUpdated{
		TenantUUID: tenantUUID,
		InboxUUID:  in.UUID,
		Name:       in.Name,
		Channel:    in.Channel,
		Category:   in.Category,
		IsActive:   &active,
		Action:     action,
		UpdatedAt:  updatedAt,
	}
}

// ConversationCreated is the safe Reverb payload for newly created
// conversations.
type ConversationCreated struct {
	TenantUUID               string     `json:"tenant_uuid"`
	InboxUUID                string     `json:"inbox_uuid"`
	ConversationUUID         string     `json:"conversation_uuid"`
	ContactUUID              string     `json:"contact_uuid,omitempty"`
	Channel                  string     `json:"channel"`
	Status                   string     `json:"status"`
	InteractionType          string     `json:"interaction_type,omitempty"`
	MessagingWindowExpiresAt *time.Time `json:"messaging_window_expires_at,omitempty"`
	Subject                  *string    `json:"subject,omitempty"`
	AgentUUID                string     `json:"agent_uuid,omitempty"`
	AgentKind                string     `json:"agent_kind,omitempty"`
	CreatedAt                time.Time  `json:"created_at"`
}

func (e ConversationCreated) BroadcastOn() []broadcast.Channel {
	return conversationAndInboxChannels(e.TenantUUID, e.ConversationUUID)
}

func (e ConversationCreated) BroadcastAs() string {
	return EventConversationCreated
}

// ConversationUpdated is the safe Reverb payload for conversation state or
// attribute changes.
type ConversationUpdated struct {
	TenantUUID               string     `json:"tenant_uuid"`
	InboxUUID                string     `json:"inbox_uuid"`
	ConversationUUID         string     `json:"conversation_uuid"`
	ContactUUID              string     `json:"contact_uuid,omitempty"`
	Status                   string     `json:"status"`
	PreviousStatus           string     `json:"previous_status,omitempty"`
	InteractionType          string     `json:"interaction_type,omitempty"`
	MessagingWindowExpiresAt *time.Time `json:"messaging_window_expires_at,omitempty"`
	Subject                  *string    `json:"subject,omitempty"`
	AgentUUID                string     `json:"agent_uuid,omitempty"`
	AgentKind                string     `json:"agent_kind,omitempty"`
	UnreadCount              int        `json:"unread_count"`
	UpdatedFields            []string   `json:"updated_fields,omitempty"`
	UpdatedAt                time.Time  `json:"updated_at"`
}

func (e ConversationUpdated) BroadcastOn() []broadcast.Channel {
	return conversationAndInboxChannels(e.TenantUUID, e.ConversationUUID)
}

func (e ConversationUpdated) BroadcastAs() string {
	return EventConversationUpdated
}

// ConversationAssigned is the safe Reverb payload for conversation agent
// assignments.
type ConversationAssigned struct {
	TenantUUID        string    `json:"tenant_uuid"`
	InboxUUID         string    `json:"inbox_uuid,omitempty"`
	ConversationUUID  string    `json:"conversation_uuid"`
	AgentUUID         string    `json:"agent_uuid,omitempty"`
	AgentKind         string    `json:"agent_kind,omitempty"`
	PreviousAgentUUID string    `json:"previous_agent_uuid,omitempty"`
	PreviousAgentKind string    `json:"previous_agent_kind,omitempty"`
	AssignedAt        time.Time `json:"assigned_at"`
}

func (e ConversationAssigned) BroadcastOn() []broadcast.Channel {
	return conversationAndInboxChannels(e.TenantUUID, e.ConversationUUID)
}

func (e ConversationAssigned) BroadcastAs() string {
	return EventConversationAssigned
}

// MessageReceived is the safe Reverb payload for inbound conversation messages.
type MessageReceived struct {
	TenantUUID               string                    `json:"tenant_uuid"`
	InboxUUID                string                    `json:"inbox_uuid"`
	ConversationUUID         string                    `json:"conversation_uuid"`
	ContactUUID              string                    `json:"contact_uuid,omitempty"`
	MessageUUID              string                    `json:"message_uuid"`
	Channel                  string                    `json:"channel"`
	Direction                string                    `json:"direction"`
	SenderType               string                    `json:"sender_type"`
	Body                     string                    `json:"body"`
	ExternalMessageID        *string                   `json:"external_message_id,omitempty"`
	InteractionType          string                    `json:"interaction_type,omitempty"`
	MessagingWindowExpiresAt *time.Time                `json:"messaging_window_expires_at,omitempty"`
	UnreadCount              int                       `json:"unread_count"`
	Attachments              []conversation.Attachment `json:"attachments,omitempty"`
	CreatedAt                time.Time                 `json:"created_at"`
}

func (e MessageReceived) BroadcastOn() []broadcast.Channel {
	return conversationAndInboxChannels(e.TenantUUID, e.ConversationUUID)
}

func (e MessageReceived) BroadcastAs() string {
	return EventMessageReceived
}

// MessageSent is the safe Reverb payload for outbound messages and internal
// notes. Internal notes route exclusively to the internal agent-facing
// conversation channel and never through ChannelDriver.Send.
type MessageSent struct {
	TenantUUID               string                    `json:"tenant_uuid"`
	InboxUUID                string                    `json:"inbox_uuid"`
	ConversationUUID         string                    `json:"conversation_uuid"`
	ContactUUID              string                    `json:"contact_uuid,omitempty"`
	MessageUUID              string                    `json:"message_uuid"`
	Channel                  string                    `json:"channel"`
	Direction                string                    `json:"direction"`
	SenderType               string                    `json:"sender_type"`
	AgentUUID                string                    `json:"agent_uuid,omitempty"`
	AgentKind                string                    `json:"agent_kind,omitempty"`
	DeliveryStatus           string                    `json:"delivery_status"`
	Body                     string                    `json:"body"`
	ExternalMessageID        *string                   `json:"external_message_id,omitempty"`
	InteractionType          string                    `json:"interaction_type,omitempty"`
	MessagingWindowExpiresAt *time.Time                `json:"messaging_window_expires_at,omitempty"`
	Attachments              []conversation.Attachment `json:"attachments,omitempty"`
	CreatedAt                time.Time                 `json:"created_at"`
}

func (e MessageSent) BroadcastOn() []broadcast.Channel {
	if e.Direction == models.MessageDirectionInternalNote {
		return []broadcast.Channel{broadcast.Private("tenant." + e.TenantUUID + ".conversation." + e.ConversationUUID)}
	}

	return conversationAndInboxChannels(e.TenantUUID, e.ConversationUUID)
}

func (e MessageSent) BroadcastAs() string {
	return EventMessageSent
}

// InternalNote is the safe Reverb payload for agent-only internal notes,
// published exclusively on the internal agent-facing conversation channel.
type InternalNote struct {
	TenantUUID       string                    `json:"tenant_uuid"`
	InboxUUID        string                    `json:"inbox_uuid,omitempty"`
	ConversationUUID string                    `json:"conversation_uuid"`
	MessageUUID      string                    `json:"message_uuid"`
	Direction        string                    `json:"direction"`
	SenderType       string                    `json:"sender_type"`
	AgentUUID        string                    `json:"agent_uuid,omitempty"`
	AgentKind        string                    `json:"agent_kind,omitempty"`
	Body             string                    `json:"body"`
	Attachments      []conversation.Attachment `json:"attachments,omitempty"`
	CreatedAt        time.Time                 `json:"created_at"`
}

func (e InternalNote) BroadcastOn() []broadcast.Channel {
	return []broadcast.Channel{broadcast.Private("tenant." + e.TenantUUID + ".conversation." + e.ConversationUUID)}
}

func (e InternalNote) BroadcastAs() string {
	return EventInternalNoteCreated
}

// NewInternalNote constructs an InternalNote payload from models without
// exposing internal IDs, storage paths, or raw last_error values.
func NewInternalNote(
	tenantUUID, conversationUUID, inboxUUID string,
	msg models.Message,
	agent *models.Agent,
	attachments ...models.Attachment,
) InternalNote {
	senderType := msg.SenderType
	if senderType == "" {
		senderType = models.MessageSenderTypeAgent
	}

	note := InternalNote{
		TenantUUID:       tenantUUID,
		InboxUUID:        inboxUUID,
		ConversationUUID: conversationUUID,
		MessageUUID:      msg.UUID,
		Direction:        models.MessageDirectionInternalNote,
		SenderType:       senderType,
		Body:             msg.Body,
		Attachments:      conversation.NewAttachments(attachments),
		CreatedAt:        msg.CreatedAt,
	}
	if agent != nil && agent.UUID != "" {
		note.AgentUUID = agent.UUID
		note.AgentKind = agent.Kind
	}

	return note
}

// Typing is the ephemeral Reverb payload for human or AI agent typing
// indicators on a conversation channel.
type Typing struct {
	TenantUUID       string    `json:"tenant_uuid"`
	InboxUUID        string    `json:"inbox_uuid,omitempty"`
	ConversationUUID string    `json:"conversation_uuid"`
	AgentUUID        string    `json:"agent_uuid"`
	AgentKind        string    `json:"agent_kind"`
	IsTyping         bool      `json:"is_typing"`
	SentAt           time.Time `json:"sent_at,omitzero"`
}

func (e Typing) BroadcastOn() []broadcast.Channel {
	return []broadcast.Channel{broadcast.Private("tenant." + e.TenantUUID + ".conversation." + e.ConversationUUID)}
}

func (e Typing) BroadcastAs() string {
	return EventTyping
}

func (e Typing) BroadcastNow() bool {
	return true
}

// AvailabilityUpdated is the safe Reverb payload for tenant member availability
// updates. AgentUUID is omitted when the member has no agents row.
type AvailabilityUpdated struct {
	TenantUUID   string     `json:"tenant_uuid"`
	AgentUUID    *string    `json:"agent_uuid,omitempty"`
	AgentKind    string     `json:"agent_kind,omitempty"`
	Availability string     `json:"availability"`
	LastActiveAt *time.Time `json:"last_active_at,omitempty"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func (e AvailabilityUpdated) BroadcastOn() []broadcast.Channel {
	return []broadcast.Channel{broadcast.Private("tenant." + e.TenantUUID + ".inboxes")}
}

func (e AvailabilityUpdated) BroadcastAs() string {
	return EventAvailabilityUpdated
}

// AttachmentUpdated is the safe Reverb payload for attachment readiness or
// failure updates. It omits internal IDs, storage paths, and raw last_error.
type AttachmentUpdated struct {
	TenantUUID       string    `json:"tenant_uuid"`
	InboxUUID        string    `json:"inbox_uuid"`
	ConversationUUID string    `json:"conversation_uuid"`
	MessageUUID      string    `json:"message_uuid"`
	AttachmentUUID   string    `json:"attachment_uuid"`
	OriginalFilename string    `json:"original_filename"`
	MimeType         string    `json:"mime_type"`
	SizeBytes        int64     `json:"size_bytes"`
	ExternalMediaID  *string   `json:"external_media_id,omitempty"`
	Status           string    `json:"status"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func (e AttachmentUpdated) BroadcastOn() []broadcast.Channel {
	return conversationAndInboxChannels(e.TenantUUID, e.ConversationUUID)
}

func (e AttachmentUpdated) BroadcastAs() string {
	return EventAttachmentUpdated
}

// NewAvailabilityUpdated constructs an AvailabilityUpdated payload from a
// tenant membership and optional agent row without exposing user_id or agent_id.
func NewAvailabilityUpdated(tenantUUID string, member models.TenantUser, agent *models.Agent, updatedAt time.Time) AvailabilityUpdated {
	ev := AvailabilityUpdated{
		TenantUUID:   tenantUUID,
		Availability: member.Availability,
		LastActiveAt: member.LastActiveAt,
		UpdatedAt:    updatedAt,
	}
	if agent != nil && agent.UUID != "" {
		agentUUID := agent.UUID
		ev.AgentUUID = &agentUUID
		ev.AgentKind = agent.Kind
	}

	return ev
}

// PublishInboxUpdated queues a tenant inbox update for Reverb delivery after COMMIT.
func PublishInboxUpdated(ctx context.Context, ev InboxUpdated) error {
	return NewReverbBroadcaster().PublishInboxUpdated(ctx, ev)
}

// PublishConversationCreated queues a conversation creation broadcast after COMMIT.
func PublishConversationCreated(ctx context.Context, ev conversation.ConversationCreated) error {
	return NewReverbBroadcaster().PublishConversationCreated(ctx, ev)
}

// PublishConversationUpdated queues a conversation update broadcast after COMMIT.
func PublishConversationUpdated(ctx context.Context, ev conversation.ConversationUpdated) error {
	return NewReverbBroadcaster().PublishConversationUpdated(ctx, ev)
}

// PublishConversationAssigned queues a conversation assignment broadcast after COMMIT.
func PublishConversationAssigned(ctx context.Context, ev conversation.ConversationAssigned) error {
	return NewReverbBroadcaster().PublishConversationAssigned(ctx, ev)
}

// PublishMessageReceived queues an inbound message broadcast after COMMIT.
func PublishMessageReceived(ctx context.Context, ev conversation.MessageReceived) error {
	return NewReverbBroadcaster().PublishMessageReceived(ctx, ev)
}

// PublishMessageSent queues an outbound message or internal note broadcast
// after COMMIT. Internal notes are published strictly to the internal
// agent-facing conversation channel.
func PublishMessageSent(ctx context.Context, ev conversation.MessageSent) error {
	return NewReverbBroadcaster().PublishMessageSent(ctx, ev)
}

// PublishInternalNote queues an agent-only internal-note update on the
// internal agent-facing conversation channel after COMMIT.
func PublishInternalNote(ctx context.Context, ev InternalNote) error {
	return NewReverbBroadcaster().PublishInternalNote(ctx, ev)
}

// PublishTyping immediately publishes an ephemeral typing indicator carrying
// agent_uuid and agent_kind to the conversation's private Reverb channel.
func PublishTyping(ctx context.Context, ev Typing) error {
	return NewReverbBroadcaster().PublishTyping(ctx, ev)
}

// PublishAvailabilityUpdated queues a tenant member availability update on the
// tenant inbox feed after COMMIT.
func PublishAvailabilityUpdated(ctx context.Context, ev AvailabilityUpdated) error {
	return NewReverbBroadcaster().PublishAvailabilityUpdated(ctx, ev)
}

// PublishAttachmentUpdated queues an attachment status update broadcast after COMMIT.
func PublishAttachmentUpdated(ctx context.Context, ev conversation.AttachmentUpdated) error {
	return NewReverbBroadcaster().PublishAttachmentUpdated(ctx, ev)
}

func validateOptionalInteractionType(interactionType string) error {
	if interactionType == "" {
		return nil
	}
	if !conversation.IsValidInteractionType(interactionType) {
		return fmt.Errorf("ws: invalid interaction_type %q", interactionType)
	}

	return nil
}

func sanitizeAndValidateAttachments(atts []conversation.Attachment) ([]conversation.Attachment, error) {
	if len(atts) == 0 {
		return nil, nil
	}

	out := make([]conversation.Attachment, 0, len(atts))
	for _, att := range atts {
		if err := validateChannelSegment("attachment_uuid", att.UUID); err != nil {
			return nil, err
		}
		if !conversation.IsValidAttachmentStatus(att.Status) {
			return nil, fmt.Errorf("ws: invalid attachment status %q", att.Status)
		}

		var extMediaID *string
		if att.ExternalMediaID != nil {
			val := *att.ExternalMediaID
			extMediaID = &val
		}

		out = append(out, conversation.Attachment{
			UUID:             att.UUID,
			OriginalFilename: att.OriginalFilename,
			MimeType:         att.MimeType,
			SizeBytes:        att.SizeBytes,
			ExternalMediaID:  extMediaID,
			Status:           att.Status,
			CreatedAt:        att.CreatedAt,
			UpdatedAt:        att.UpdatedAt,
		})
	}

	return out, nil
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cloned := *t
	return &cloned
}

func requireCommitted(ctx context.Context) error {
	if ctx == nil {
		return errors.New("ws: context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if db.InTransaction(ctx) {
		return ErrUncommittedTransaction
	}

	return nil
}

func conversationAndInboxChannels(tenantUUID, conversationUUID string) []broadcast.Channel {
	return []broadcast.Channel{
		broadcast.Private("tenant." + tenantUUID + ".inboxes"),
		broadcast.Private("tenant." + tenantUUID + ".conversation." + conversationUUID),
	}
}

func validateOptionalAgent(agentUUID, agentKind string) error {
	if agentUUID == "" && agentKind == "" {
		return nil
	}
	if agentUUID != "" {
		if err := validateChannelSegment("agent_uuid", agentUUID); err != nil {
			return err
		}
		if !conversation.IsValidAgentKind(agentKind) {
			return fmt.Errorf("ws: invalid agent_kind %q", agentKind)
		}
		return nil
	}
	if !conversation.IsValidAgentKind(agentKind) {
		return fmt.Errorf("ws: invalid agent_kind %q", agentKind)
	}

	return nil
}

func validateChannelSegment(field, value string) error {
	if value == "" || strings.TrimSpace(value) != value || strings.Contains(value, ".") {
		return fmt.Errorf("ws: invalid %s %q", field, value)
	}

	return nil
}
