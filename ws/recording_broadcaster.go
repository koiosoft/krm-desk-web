package ws

import (
	"context"
	"encoding/json/v2"
	"sync"

	"go.laravel.com/broadcast"

	"app/conversation"
	"app/models"
)

// RecordedEvent captures a broadcast event for offline testing without requiring
// a laraveltest client or live Reverb connection.
type RecordedEvent struct {
	EventName string
	Channels  []string
	Payload   map[string]any
}

// RecordingBroadcaster is an offline test double that records all broadcast events
// with thread-safe state management and optional error injection for failure testing.
type RecordingBroadcaster struct {
	mu sync.Mutex

	events      []RecordedEvent
	globalError error
	callErrors  map[string]error
}

// NewRecordingBroadcaster returns a new RecordingBroadcaster instance.
func NewRecordingBroadcaster() *RecordingBroadcaster {
	return &RecordingBroadcaster{
		callErrors: make(map[string]error),
	}
}

var _ Broadcaster = (*RecordingBroadcaster)(nil)

// SetGlobalError injects an error that will be returned from all subsequent
// broadcast calls until cleared.
func (r *RecordingBroadcaster) SetGlobalError(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.globalError = err
}

// ClearGlobalError removes any injected global error.
func (r *RecordingBroadcaster) ClearGlobalError() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.globalError = nil
}

// SetCallError injects an error for a specific event name. The error will be
// returned when publishing that event type, allowing targeted failure testing.
// Passing a nil error clears any prior injection for that event name.
func (r *RecordingBroadcaster) SetCallError(eventName string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil {
		// Passing nil clears any prior injection, consistent with
		// SetGlobalError(nil). Storing a nil entry would make record()
		// swallow events without surfacing an error.
		delete(r.callErrors, eventName)
		return
	}
	if r.callErrors == nil {
		r.callErrors = make(map[string]error)
	}
	r.callErrors[eventName] = err
}

// ClearCallError removes an injected error for a specific event name.
func (r *RecordingBroadcaster) ClearCallError(eventName string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.callErrors, eventName)
}

// Events returns a snapshot of all recorded events. The returned slice is a copy
// and does not expose mutable internal recorder state.
func (r *RecordingBroadcaster) Events() []RecordedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := make([]RecordedEvent, len(r.events))
	for i, ev := range r.events {
		channels := make([]string, len(ev.Channels))
		copy(channels, ev.Channels)
		snapshot[i] = RecordedEvent{
			EventName: ev.EventName,
			Channels:  channels,
			Payload:   deepCopyPayload(ev.Payload),
		}
	}
	return snapshot
}

// deepCopyPayload returns a deep copy of a decoded-JSON payload map so callers
// mutating a snapshot cannot reach recorder-owned state (ACK008).
func deepCopyPayload(payload map[string]any) map[string]any {
	if payload == nil {
		return nil
	}
	out := make(map[string]any, len(payload))
	for k, v := range payload {
		out[k] = deepCopyJSONValue(v)
	}
	return out
}

// deepCopyJSONValue recursively copies decoded-JSON containers (nested objects
// such as updated_fields and arrays). Scalar values (strings, numbers, bools,
// nil) are immutable and can be shared safely.
func deepCopyJSONValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return deepCopyPayload(val)
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = deepCopyJSONValue(item)
		}
		return out
	default:
		return v
	}
}

// record stores an event if no error is injected for this call.
func (r *RecordingBroadcaster) record(eventType string, channels []broadcast.Channel, payload any) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.globalError != nil {
		return r.globalError
	}

	if err, ok := r.callErrors[eventType]; ok && err != nil {
		return err
	}

	channelStrings := make([]string, len(channels))
	for i, ch := range channels {
		channelStrings[i] = ch.String()
	}

	payloadMap := toPayloadMap(payload)

	r.events = append(r.events, RecordedEvent{
		EventName: eventType,
		Channels:  channelStrings,
		Payload:   payloadMap,
	})

	return nil
}

// PublishInboxUpdated records a tenant inbox update event.
func (r *RecordingBroadcaster) PublishInboxUpdated(ctx context.Context, ev InboxUpdated) error {
	return r.record(EventInboxUpdated, ev.BroadcastOn(), ev)
}

// PublishConversationCreated records a conversation creation event.
func (r *RecordingBroadcaster) PublishConversationCreated(ctx context.Context, ev conversation.ConversationCreated) error {
	channels := conversationAndInboxChannels(ev.TenantUUID, ev.ConversationUUID)
	return r.record(EventConversationCreated, channels, ev)
}

// PublishConversationUpdated records a conversation update event.
func (r *RecordingBroadcaster) PublishConversationUpdated(ctx context.Context, ev conversation.ConversationUpdated) error {
	channels := conversationAndInboxChannels(ev.TenantUUID, ev.ConversationUUID)
	return r.record(EventConversationUpdated, channels, ev)
}

// PublishConversationAssigned records a conversation assignment event.
func (r *RecordingBroadcaster) PublishConversationAssigned(ctx context.Context, ev conversation.ConversationAssigned) error {
	channels := conversationAndInboxChannels(ev.TenantUUID, ev.ConversationUUID)
	return r.record(EventConversationAssigned, channels, ev)
}

// PublishMessageReceived records an inbound message event.
func (r *RecordingBroadcaster) PublishMessageReceived(ctx context.Context, ev conversation.MessageReceived) error {
	channels := conversationAndInboxChannels(ev.TenantUUID, ev.ConversationUUID)
	return r.record(EventMessageReceived, channels, ev)
}

// PublishMessageSent records an outbound message or internal note event.
func (r *RecordingBroadcaster) PublishMessageSent(ctx context.Context, ev conversation.MessageSent) error {
	var channels []broadcast.Channel
	if ev.Direction == models.MessageDirectionInternalNote {
		channels = []broadcast.Channel{broadcast.Private("tenant." + ev.TenantUUID + ".conversation." + ev.ConversationUUID)}
	} else {
		channels = conversationAndInboxChannels(ev.TenantUUID, ev.ConversationUUID)
	}
	return r.record(EventMessageSent, channels, ev)
}

// PublishInternalNote records an agent-only internal note event.
func (r *RecordingBroadcaster) PublishInternalNote(ctx context.Context, ev InternalNote) error {
	return r.record(EventInternalNoteCreated, ev.BroadcastOn(), ev)
}

// PublishTyping records an ephemeral typing indicator event.
func (r *RecordingBroadcaster) PublishTyping(ctx context.Context, ev Typing) error {
	return r.record(EventTyping, ev.BroadcastOn(), ev)
}

// PublishAvailabilityUpdated records a tenant member availability update event.
func (r *RecordingBroadcaster) PublishAvailabilityUpdated(ctx context.Context, ev AvailabilityUpdated) error {
	return r.record(EventAvailabilityUpdated, ev.BroadcastOn(), ev)
}

// PublishAttachmentUpdated records an attachment status update event.
func (r *RecordingBroadcaster) PublishAttachmentUpdated(ctx context.Context, ev conversation.AttachmentUpdated) error {
	channels := conversationAndInboxChannels(ev.TenantUUID, ev.ConversationUUID)
	return r.record(EventAttachmentUpdated, channels, ev)
}

// toPayloadMap converts a broadcast payload to a map using JSON marshaling to ensure
// snake_case field names and proper serialization of nested structures.
func toPayloadMap(payload any) map[string]any {
	data, err := json.Marshal(payload)
	if err != nil {
		return map[string]any{"_marshal_error": err.Error()}
	}

	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		return map[string]any{"_unmarshal_error": err.Error()}
	}

	return result
}
