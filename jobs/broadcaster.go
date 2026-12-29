package jobs

import (
	"context"
	"sync/atomic"

	"go.laravel.com/event"

	"app/conversation"
	"app/ws"
)

// The override lives behind an atomic pointer, so resolution is race-free and
// no publisher ever runs while a synchronization lock is held.
var broadcasterOverride atomic.Pointer[ws.Broadcaster]

// resolveBroadcaster returns the broadcaster used for job post-COMMIT
// publishes. A nil override falls back to ws.DefaultBroadcaster(), whose safe
// fallback is ReverbBroadcaster.
func resolveBroadcaster() ws.Broadcaster {
	if override := broadcasterOverride.Load(); override != nil {
		return *override
	}

	return ws.DefaultBroadcaster()
}

func publishMessageSent(ctx context.Context, sent conversation.MessageSent) error {
	if err := event.Dispatch(ctx, sent); err != nil {
		return err
	}

	return resolveBroadcaster().PublishMessageSent(ctx, sent)
}

func publishMessageReceived(ctx context.Context, received conversation.MessageReceived) error {
	if err := event.Dispatch(ctx, received); err != nil {
		return err
	}

	return resolveBroadcaster().PublishMessageReceived(ctx, received)
}

func publishAttachmentUpdated(ctx context.Context, updated conversation.AttachmentUpdated) error {
	if err := event.Dispatch(ctx, updated); err != nil {
		return err
	}

	return resolveBroadcaster().PublishAttachmentUpdated(ctx, updated)
}

func publishAvailabilityUpdated(ctx context.Context, ev ws.AvailabilityUpdated) error {
	return resolveBroadcaster().PublishAvailabilityUpdated(ctx, ev)
}
