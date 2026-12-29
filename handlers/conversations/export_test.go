package conversations

import (
	"sync"

	"app/ws"
)

var broadcasterOverrideMu sync.Mutex

// WithBroadcaster swaps the conversation handler broadcaster for the duration
// of a test and returns a closure that restores the previous override. Passing
// nil restores the ws.DefaultBroadcaster fallback.
func WithBroadcaster(b ws.Broadcaster) func() {
	broadcasterOverrideMu.Lock()
	defer broadcasterOverrideMu.Unlock()

	prev := broadcasterOverride.Load()
	if b == nil {
		broadcasterOverride.Store(nil)
	} else {
		broadcasterOverride.Store(&b)
	}

	return func() {
		broadcasterOverrideMu.Lock()
		defer broadcasterOverrideMu.Unlock()

		broadcasterOverride.Store(prev)
	}
}

// ResolveBroadcasterForTest exposes resolveBroadcaster to the external
// conversations_test package so the fallback and override behavior can be
// asserted directly.
func ResolveBroadcasterForTest() ws.Broadcaster {
	return resolveBroadcaster()
}
