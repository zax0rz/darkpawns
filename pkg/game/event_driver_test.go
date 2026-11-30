package game

import (
	"os"
	"testing"
	"time"
)

// TestWorldEventQueueHasNoBackgroundDriver pins C's single event driver:
// heartbeat() calls event_process() once per pulse (src/comm.c:800-804), and
// nothing else advances the event clock. A World must not start its own
// real-time ticker, or the server's heartbeat and the ticker both advance the
// pulse and delayed events fire at half their C delay, off the game loop.
// DP_CLOCK stops any such ticker, so this test clears it to see live mode.
func TestWorldEventQueueHasNoBackgroundDriver(t *testing.T) {
	t.Setenv("DP_CLOCK", "")
	if err := os.Unsetenv("DP_CLOCK"); err != nil {
		t.Fatalf("unset DP_CLOCK: %v", err)
	}

	w, _ := newCombatTestWorld(t)
	time.Sleep(350 * time.Millisecond)
	if got := w.EventQueue.Pulse(); got != 0 {
		t.Fatalf("event pulse advanced to %d with no heartbeat; only heartbeat may drive the queue", got)
	}
}
