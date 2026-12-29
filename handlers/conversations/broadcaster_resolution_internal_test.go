package conversations

import (
	"context"
	"sync"
	"testing"

	"app/conversation"
	"app/ws"
)

// TestResolveBroadcasterFallsBackToReverbBroadcaster guards that a nil
// override resolves to the safe ReverbBroadcaster default.
func TestResolveBroadcasterFallsBackToReverbBroadcaster(t *testing.T) {
	restore := WithBroadcaster(nil)
	defer restore()

	if _, ok := resolveBroadcaster().(*ws.ReverbBroadcaster); !ok {
		t.Fatalf("expected *ws.ReverbBroadcaster fallback, got %T", resolveBroadcaster())
	}
}

// TestResolveBroadcasterReturnsOverride guards that an injected broadcaster
// wins over the default.
func TestResolveBroadcasterReturnsOverride(t *testing.T) {
	recorder := ws.NewRecordingBroadcaster()

	restore := WithBroadcaster(recorder)
	defer restore()

	if resolveBroadcaster() != recorder {
		t.Fatalf("expected the injected broadcaster, got %T", resolveBroadcaster())
	}
}

// TestWithBroadcasterRestoresPreviousOverride guards the restore-closure
// contract the With* helpers expose.
func TestWithBroadcasterRestoresPreviousOverride(t *testing.T) {
	outer := ws.NewRecordingBroadcaster()
	inner := ws.NewRecordingBroadcaster()

	restoreOuter := WithBroadcaster(outer)
	defer restoreOuter()

	restoreInner := WithBroadcaster(inner)
	if resolveBroadcaster() != inner {
		t.Fatal("expected the inner broadcaster while nested")
	}
	restoreInner()

	if resolveBroadcaster() != outer {
		t.Fatal("expected the outer broadcaster after restore")
	}
}

// TestResolveBroadcasterIsRaceFreeUnderConcurrentSwaps guards that override
// reads and writes are synchronized: concurrent resolution and swapping must
// never race and must never publish while a lock is held.
func TestResolveBroadcasterIsRaceFreeUnderConcurrentSwaps(t *testing.T) {
	const workers = 8
	const iterations = 200

	var wg sync.WaitGroup

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iterations {
				b := resolveBroadcaster()
				if b == nil {
					t.Error("resolveBroadcaster returned nil")
					return
				}
				_ = b.PublishMessageSent(context.Background(), conversation.MessageSent{})
			}
		}()
	}

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iterations {
				restore := WithBroadcaster(ws.NewRecordingBroadcaster())
				restore()
			}
		}()
	}

	wg.Wait()
}
