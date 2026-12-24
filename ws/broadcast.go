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
	TenantUUID       string    `json:"tenant_uuid"`
	InboxUUID        string    `json:"inbox_uuid"`
	ConversationUUID string    `json:"conversation_uuid"`
	ContactUUID      string    `json:"contact_uuid,omitempty"`
	Channel          string    `json:"channel"`
	Status           string    `json:"status"`
	Subject          *string   `json:"subject,omitempty"`
	AgentUUID        string    `json:"agent_uuid,omitempty"`
	AgentKind        string    `json:"agent_kind,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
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
	TenantUUID       string    `json:"tenant_uuid"`
	InboxUUID        string    `json:"inbox_uuid"`
	ConversationUUID string    `json:"conversation_uuid"`
	ContactUUID      string    `json:"contact_uuid,omitempty"`
	Status           string    `json:"status"`
	PreviousStatus   string    `json:"previous_status,omitempty"`
	Subject          *string   `json:"subject,omitempty"`
	AgentUUID        string    `json:"agent_uuid,omitempty"`
	AgentKind        string    `json:"agent_kind,omitempty"`
	UpdatedFields    []string  `json:"updated_fields,omitempty"`
	UpdatedAt        time.Time `json:"updated_at"`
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
	TenantUUID        string    `json:"tenant_uuid"`
	InboxUUID         string    `json:"inbox_uuid"`
	ConversationUUID  string    `json:"conversation_uuid"`
	ContactUUID       string    `json:"contact_uuid,omitempty"`
	MessageUUID       string    `json:"message_uuid"`
	Channel           string    `json:"channel"`
	Direction         string    `json:"direction"`
	SenderType        string    `json:"sender_type"`
	Body              string    `json:"body"`
	ExternalMessageID *string   `json:"external_message_id,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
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
	TenantUUID        string    `json:"tenant_uuid"`
	InboxUUID         string    `json:"inbox_uuid"`
	ConversationUUID  string    `json:"conversation_uuid"`
	ContactUUID       string    `json:"contact_uuid,omitempty"`
	MessageUUID       string    `json:"message_uuid"`
	Channel           string    `json:"channel"`
	Direction         string    `json:"direction"`
	SenderType        string    `json:"sender_type"`
	AgentUUID         string    `json:"agent_uuid,omitempty"`
	AgentKind         string    `json:"agent_kind,omitempty"`
	DeliveryStatus    string    `json:"delivery_status"`
	Body              string    `json:"body"`
	ExternalMessageID *string   `json:"external_message_id,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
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
	TenantUUID       string    `json:"tenant_uuid"`
	InboxUUID        string    `json:"inbox_uuid,omitempty"`
	ConversationUUID string    `json:"conversation_uuid"`
	MessageUUID      string    `json:"message_uuid"`
	Direction        string    `json:"direction"`
	SenderType       string    `json:"sender_type"`
	AgentUUID        string    `json:"agent_uuid,omitempty"`
	AgentKind        string    `json:"agent_kind,omitempty"`
	Body             string    `json:"body"`
	CreatedAt        time.Time `json:"created_at"`
}

func (e InternalNote) BroadcastOn() []broadcast.Channel {
	return []broadcast.Channel{broadcast.Private("tenant." + e.TenantUUID + ".conversation." + e.ConversationUUID)}
}

func (e InternalNote) BroadcastAs() string {
	return EventInternalNoteCreated
}

// NewInternalNote constructs an InternalNote payload from models without
// exposing internal IDs.
func NewInternalNote(tenantUUID, conversationUUID, inboxUUID string, msg models.Message, agent *models.Agent) InternalNote {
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
	if err := requireCommitted(ctx); err != nil {
		return err
	}
	if _, err := TenantInboxesChannel(ev.TenantUUID); err != nil {
		return err
	}
	if err := validateChannelSegment("inbox_uuid", ev.InboxUUID); err != nil {
		return err
	}

	return broadcast.From(ctx).Event(ctx, ev)
}

// PublishConversationCreated queues a conversation creation broadcast after COMMIT.
func PublishConversationCreated(ctx context.Context, ev conversation.ConversationCreated) error {
	if err := requireCommitted(ctx); err != nil {
		return err
	}
	if _, err := ConversationChannel(ev.TenantUUID, ev.ConversationUUID); err != nil {
		return err
	}
	if err := validateChannelSegment("inbox_uuid", ev.InboxUUID); err != nil {
		return err
	}
	if err := validateOptionalAgent(ev.AgentUUID, ev.AgentKind); err != nil {
		return err
	}

	return broadcast.From(ctx).Event(ctx, ConversationCreated{
		TenantUUID:       ev.TenantUUID,
		InboxUUID:        ev.InboxUUID,
		ConversationUUID: ev.ConversationUUID,
		ContactUUID:      ev.ContactUUID,
		Channel:          ev.Channel,
		Status:           ev.Status,
		Subject:          ev.Subject,
		AgentUUID:        ev.AgentUUID,
		AgentKind:        ev.AgentKind,
		CreatedAt:        ev.CreatedAt,
	})
}

// PublishConversationUpdated queues a conversation update broadcast after COMMIT.
func PublishConversationUpdated(ctx context.Context, ev conversation.ConversationUpdated) error {
	if err := requireCommitted(ctx); err != nil {
		return err
	}
	if _, err := ConversationChannel(ev.TenantUUID, ev.ConversationUUID); err != nil {
		return err
	}
	if err := validateChannelSegment("inbox_uuid", ev.InboxUUID); err != nil {
		return err
	}
	if err := validateOptionalAgent(ev.AgentUUID, ev.AgentKind); err != nil {
		return err
	}

	return broadcast.From(ctx).Event(ctx, ConversationUpdated{
		TenantUUID:       ev.TenantUUID,
		InboxUUID:        ev.InboxUUID,
		ConversationUUID: ev.ConversationUUID,
		ContactUUID:      ev.ContactUUID,
		Status:           ev.Status,
		PreviousStatus:   ev.PreviousStatus,
		Subject:          ev.Subject,
		AgentUUID:        ev.AgentUUID,
		AgentKind:        ev.AgentKind,
		UpdatedFields:    ev.UpdatedFields,
		UpdatedAt:        ev.UpdatedAt,
	})
}

// PublishConversationAssigned queues a conversation assignment broadcast after COMMIT.
func PublishConversationAssigned(ctx context.Context, ev conversation.ConversationAssigned) error {
	if err := requireCommitted(ctx); err != nil {
		return err
	}
	if _, err := ConversationChannel(ev.TenantUUID, ev.ConversationUUID); err != nil {
		return err
	}
	if ev.InboxUUID != "" {
		if err := validateChannelSegment("inbox_uuid", ev.InboxUUID); err != nil {
			return err
		}
	}
	if err := validateOptionalAgent(ev.AgentUUID, ev.AgentKind); err != nil {
		return err
	}
	if err := validateOptionalAgent(ev.PreviousAgentUUID, ev.PreviousAgentKind); err != nil {
		return err
	}

	return broadcast.From(ctx).Event(ctx, ConversationAssigned{
		TenantUUID:        ev.TenantUUID,
		InboxUUID:         ev.InboxUUID,
		ConversationUUID:  ev.ConversationUUID,
		AgentUUID:         ev.AgentUUID,
		AgentKind:         ev.AgentKind,
		PreviousAgentUUID: ev.PreviousAgentUUID,
		PreviousAgentKind: ev.PreviousAgentKind,
		AssignedAt:        ev.AssignedAt,
	})
}

// PublishMessageReceived queues an inbound message broadcast after COMMIT.
func PublishMessageReceived(ctx context.Context, ev conversation.MessageReceived) error {
	if err := requireCommitted(ctx); err != nil {
		return err
	}
	if _, err := ConversationChannel(ev.TenantUUID, ev.ConversationUUID); err != nil {
		return err
	}
	if err := validateChannelSegment("inbox_uuid", ev.InboxUUID); err != nil {
		return err
	}
	if err := validateChannelSegment("message_uuid", ev.MessageUUID); err != nil {
		return err
	}
	if ev.Direction == models.MessageDirectionInternalNote {
		return errors.New("ws: internal notes cannot be published as message.received")
	}

	return broadcast.From(ctx).Event(ctx, MessageReceived{
		TenantUUID:        ev.TenantUUID,
		InboxUUID:         ev.InboxUUID,
		ConversationUUID:  ev.ConversationUUID,
		ContactUUID:       ev.ContactUUID,
		MessageUUID:       ev.MessageUUID,
		Channel:           ev.Channel,
		Direction:         ev.Direction,
		SenderType:        ev.SenderType,
		Body:              ev.Body,
		ExternalMessageID: ev.ExternalMessageID,
		CreatedAt:         ev.CreatedAt,
	})
}

// PublishMessageSent queues an outbound message or internal note broadcast
// after COMMIT. Internal notes are published strictly to the internal
// agent-facing conversation channel.
func PublishMessageSent(ctx context.Context, ev conversation.MessageSent) error {
	if err := requireCommitted(ctx); err != nil {
		return err
	}
	if _, err := ConversationChannel(ev.TenantUUID, ev.ConversationUUID); err != nil {
		return err
	}
	if err := validateChannelSegment("inbox_uuid", ev.InboxUUID); err != nil {
		return err
	}
	if err := validateChannelSegment("message_uuid", ev.MessageUUID); err != nil {
		return err
	}
	if ev.Direction != models.MessageDirectionOutbound && ev.Direction != models.MessageDirectionInternalNote {
		return fmt.Errorf("ws: invalid message.sent direction %q", ev.Direction)
	}
	if err := validateOptionalAgent(ev.AgentUUID, ev.AgentKind); err != nil {
		return err
	}

	return broadcast.From(ctx).Event(ctx, MessageSent{
		TenantUUID:        ev.TenantUUID,
		InboxUUID:         ev.InboxUUID,
		ConversationUUID:  ev.ConversationUUID,
		ContactUUID:       ev.ContactUUID,
		MessageUUID:       ev.MessageUUID,
		Channel:           ev.Channel,
		Direction:         ev.Direction,
		SenderType:        ev.SenderType,
		AgentUUID:         ev.AgentUUID,
		AgentKind:         ev.AgentKind,
		DeliveryStatus:    ev.DeliveryStatus,
		Body:              ev.Body,
		ExternalMessageID: ev.ExternalMessageID,
		CreatedAt:         ev.CreatedAt,
	})
}

// PublishInternalNote queues an agent-only internal-note update on the
// internal agent-facing conversation channel after COMMIT.
func PublishInternalNote(ctx context.Context, ev InternalNote) error {
	if err := requireCommitted(ctx); err != nil {
		return err
	}
	if _, err := ConversationChannel(ev.TenantUUID, ev.ConversationUUID); err != nil {
		return err
	}
	if ev.InboxUUID != "" {
		if err := validateChannelSegment("inbox_uuid", ev.InboxUUID); err != nil {
			return err
		}
	}
	if err := validateChannelSegment("message_uuid", ev.MessageUUID); err != nil {
		return err
	}
	if ev.Direction == "" {
		ev.Direction = models.MessageDirectionInternalNote
	} else if ev.Direction != models.MessageDirectionInternalNote {
		return fmt.Errorf("ws: internal note direction must be %q, got %q", models.MessageDirectionInternalNote, ev.Direction)
	}
	if ev.SenderType == "" {
		ev.SenderType = models.MessageSenderTypeAgent
	}
	if err := validateOptionalAgent(ev.AgentUUID, ev.AgentKind); err != nil {
		return err
	}

	return broadcast.From(ctx).Event(ctx, ev)
}

// PublishTyping immediately publishes an ephemeral typing indicator carrying
// agent_uuid and agent_kind to the conversation's private Reverb channel.
func PublishTyping(ctx context.Context, ev Typing) error {
	if ctx == nil {
		return errors.New("ws: context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := ConversationChannel(ev.TenantUUID, ev.ConversationUUID); err != nil {
		return err
	}
	if ev.InboxUUID != "" {
		if err := validateChannelSegment("inbox_uuid", ev.InboxUUID); err != nil {
			return err
		}
	}
	if err := validateChannelSegment("agent_uuid", ev.AgentUUID); err != nil {
		return err
	}
	if !conversation.IsValidAgentKind(ev.AgentKind) {
		return fmt.Errorf("ws: invalid agent_kind %q", ev.AgentKind)
	}

	return broadcast.From(ctx).Event(ctx, ev)
}

// PublishAvailabilityUpdated queues a tenant member availability update on the
// tenant inbox feed after COMMIT.
func PublishAvailabilityUpdated(ctx context.Context, ev AvailabilityUpdated) error {
	if err := requireCommitted(ctx); err != nil {
		return err
	}
	if _, err := TenantInboxesChannel(ev.TenantUUID); err != nil {
		return err
	}
	if strings.TrimSpace(ev.Availability) == "" {
		return errors.New("ws: availability is required")
	}
	if ev.AgentUUID != nil && *ev.AgentUUID == "" {
		ev.AgentUUID = nil
	}
	if ev.AgentUUID != nil {
		if err := validateChannelSegment("agent_uuid", *ev.AgentUUID); err != nil {
			return err
		}
		if !conversation.IsValidAgentKind(ev.AgentKind) {
			return fmt.Errorf("ws: invalid agent_kind %q", ev.AgentKind)
		}
	} else if ev.AgentKind != "" && !conversation.IsValidAgentKind(ev.AgentKind) {
		return fmt.Errorf("ws: invalid agent_kind %q", ev.AgentKind)
	}

	return broadcast.From(ctx).Event(ctx, ev)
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
