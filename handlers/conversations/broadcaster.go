package conversations

import (
	"sync/atomic"

	"app/ws"
)

// The override lives behind an atomic pointer, so resolution is race-free and
// no publisher ever runs while a synchronization lock is held.
var broadcasterOverride atomic.Pointer[ws.Broadcaster]

// resolveBroadcaster returns the broadcaster used for conversation handler
// emissions. A nil override falls back to ws.DefaultBroadcaster(), whose safe
// fallback is ReverbBroadcaster.
func resolveBroadcaster() ws.Broadcaster {
	if override := broadcasterOverride.Load(); override != nil {
		return *override
	}

	return ws.DefaultBroadcaster()
}
