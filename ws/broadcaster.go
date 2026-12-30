package ws

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.laravel.com/broadcast"

	"app/conversation"
	"app/models"
)

// Broadcaster defines the typed port for publishing Reverb events.
type Broadcaster interface {
	PublishInboxUpdated(ctx context.Context, ev InboxUpdated) error
	PublishConversationCreated(ctx context.Context, ev conversation.ConversationCreated) error
	PublishConversationUpdated(ctx context.Context, ev conversation.ConversationUpdated) error
	PublishConversationAssigned(ctx context.Context, ev conversation.ConversationAssigned) error
	PublishMessageReceived(ctx context.Context, ev conversation.MessageReceived) error
	PublishMessageSent(ctx context.Context, ev conversation.MessageSent) error
	PublishInternalNote(ctx context.Context, ev InternalNote) error
	PublishTyping(ctx context.Context, ev Typing) error
	PublishAvailabilityUpdated(ctx context.Context, ev AvailabilityUpdated) error
	PublishAttachmentUpdated(ctx context.Context, ev conversation.AttachmentUpdated) error
}

// ReverbBroadcaster is the default Broadcaster implementation using Laravel's broadcast system.
type ReverbBroadcaster struct{}

// NewReverbBroadcaster returns a new ReverbBroadcaster instance.
func NewReverbBroadcaster() *ReverbBroadcaster {
	return &ReverbBroadcaster{}
}

var _ Broadcaster = (*ReverbBroadcaster)(nil)

// PublishInboxUpdated queues a tenant inbox update for Reverb delivery after COMMIT.
func (b *ReverbBroadcaster) PublishInboxUpdated(ctx context.Context, ev InboxUpdated) error {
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
func (b *ReverbBroadcaster) PublishConversationCreated(ctx context.Context, ev conversation.ConversationCreated) error {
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
	if err := validateOptionalInteractionType(ev.InteractionType); err != nil {
		return err
	}

	return broadcast.From(ctx).Event(ctx, ConversationCreated{
		TenantUUID:               ev.TenantUUID,
		InboxUUID:                ev.InboxUUID,
		ConversationUUID:         ev.ConversationUUID,
		ContactUUID:              ev.ContactUUID,
		Channel:                  ev.Channel,
		Status:                   ev.Status,
		InteractionType:          ev.InteractionType,
		MessagingWindowExpiresAt: cloneTimePtr(ev.MessagingWindowExpiresAt),
		Subject:                  ev.Subject,
		AgentUUID:                ev.AgentUUID,
		AgentKind:                ev.AgentKind,
		CreatedAt:                ev.CreatedAt,
	})
}

// PublishConversationUpdated queues a conversation update broadcast after COMMIT.
func (b *ReverbBroadcaster) PublishConversationUpdated(ctx context.Context, ev conversation.ConversationUpdated) error {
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
	if err := validateOptionalInteractionType(ev.InteractionType); err != nil {
		return err
	}

	return broadcast.From(ctx).Event(ctx, ConversationUpdated{
		TenantUUID:               ev.TenantUUID,
		InboxUUID:                ev.InboxUUID,
		ConversationUUID:         ev.ConversationUUID,
		ContactUUID:              ev.ContactUUID,
		Status:                   ev.Status,
		PreviousStatus:           ev.PreviousStatus,
		InteractionType:          ev.InteractionType,
		MessagingWindowExpiresAt: cloneTimePtr(ev.MessagingWindowExpiresAt),
		Subject:                  ev.Subject,
		AgentUUID:                ev.AgentUUID,
		AgentKind:                ev.AgentKind,
		UnreadCount:              ev.UnreadCount,
		UpdatedFields:            ev.UpdatedFields,
		UpdatedAt:                ev.UpdatedAt,
	})
}

// PublishConversationAssigned queues a conversation assignment broadcast after COMMIT.
func (b *ReverbBroadcaster) PublishConversationAssigned(ctx context.Context, ev conversation.ConversationAssigned) error {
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
func (b *ReverbBroadcaster) PublishMessageReceived(ctx context.Context, ev conversation.MessageReceived) error {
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
	if err := validateOptionalInteractionType(ev.InteractionType); err != nil {
		return err
	}
	attachments, err := sanitizeAndValidateAttachments(ev.Attachments)
	if err != nil {
		return err
	}

	return broadcast.From(ctx).Event(ctx, MessageReceived{
		TenantUUID:               ev.TenantUUID,
		InboxUUID:                ev.InboxUUID,
		ConversationUUID:         ev.ConversationUUID,
		ContactUUID:              ev.ContactUUID,
		MessageUUID:              ev.MessageUUID,
		Channel:                  ev.Channel,
		Direction:                ev.Direction,
		SenderType:               ev.SenderType,
		Body:                     ev.Body,
		ExternalMessageID:        ev.ExternalMessageID,
		InteractionType:          ev.InteractionType,
		MessagingWindowExpiresAt: cloneTimePtr(ev.MessagingWindowExpiresAt),
		UnreadCount:              ev.UnreadCount,
		Attachments:              attachments,
		CreatedAt:                ev.CreatedAt,
	})
}

// PublishMessageSent queues an outbound message or internal note broadcast
// after COMMIT. Internal notes are published strictly to the internal
// agent-facing conversation channel.
func (b *ReverbBroadcaster) PublishMessageSent(ctx context.Context, ev conversation.MessageSent) error {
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
	if err := validateOptionalInteractionType(ev.InteractionType); err != nil {
		return err
	}
	attachments, err := sanitizeAndValidateAttachments(ev.Attachments)
	if err != nil {
		return err
	}

	return broadcast.From(ctx).Event(ctx, MessageSent{
		TenantUUID:               ev.TenantUUID,
		InboxUUID:                ev.InboxUUID,
		ConversationUUID:         ev.ConversationUUID,
		ContactUUID:              ev.ContactUUID,
		MessageUUID:              ev.MessageUUID,
		Channel:                  ev.Channel,
		Direction:                ev.Direction,
		SenderType:               ev.SenderType,
		AgentUUID:                ev.AgentUUID,
		AgentKind:                ev.AgentKind,
		DeliveryStatus:           ev.DeliveryStatus,
		Body:                     ev.Body,
		ExternalMessageID:        ev.ExternalMessageID,
		InteractionType:          ev.InteractionType,
		MessagingWindowExpiresAt: cloneTimePtr(ev.MessagingWindowExpiresAt),
		Attachments:              attachments,
		CreatedAt:                ev.CreatedAt,
	})
}

// PublishInternalNote queues an agent-only internal-note update on the
// internal agent-facing conversation channel after COMMIT.
func (b *ReverbBroadcaster) PublishInternalNote(ctx context.Context, ev InternalNote) error {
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
	attachments, err := sanitizeAndValidateAttachments(ev.Attachments)
	if err != nil {
		return err
	}
	ev.Attachments = attachments

	return broadcast.From(ctx).Event(ctx, ev)
}

// PublishTyping immediately publishes an ephemeral typing indicator carrying
// agent_uuid and agent_kind to the conversation's private Reverb channel.
func (b *ReverbBroadcaster) PublishTyping(ctx context.Context, ev Typing) error {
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
func (b *ReverbBroadcaster) PublishAvailabilityUpdated(ctx context.Context, ev AvailabilityUpdated) error {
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

// PublishAttachmentUpdated queues an attachment status update broadcast after COMMIT.
func (b *ReverbBroadcaster) PublishAttachmentUpdated(ctx context.Context, ev conversation.AttachmentUpdated) error {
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
	if err := validateChannelSegment("attachment_uuid", ev.AttachmentUUID); err != nil {
		return err
	}
	if !conversation.IsValidAttachmentStatus(ev.Status) {
		return fmt.Errorf("ws: invalid attachment.updated status %q", ev.Status)
	}

	return broadcast.From(ctx).Event(ctx, AttachmentUpdated{
		TenantUUID:       ev.TenantUUID,
		InboxUUID:        ev.InboxUUID,
		ConversationUUID: ev.ConversationUUID,
		MessageUUID:      ev.MessageUUID,
		AttachmentUUID:   ev.AttachmentUUID,
		OriginalFilename: ev.OriginalFilename,
		MimeType:         ev.MimeType,
		SizeBytes:        ev.SizeBytes,
		ExternalMediaID:  ev.ExternalMediaID,
		Status:           ev.Status,
		UpdatedAt:        ev.UpdatedAt,
	})
}

// DefaultBroadcaster returns the race-free default broadcaster provider.
// The safe fallback is ReverbBroadcaster.
func DefaultBroadcaster() Broadcaster {
	return NewReverbBroadcaster()
}
