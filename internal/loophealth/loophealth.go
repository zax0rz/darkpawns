// Package loophealth decides whether the game loop is still making progress.
//
// The HTTP server runs on its own goroutines, so it keeps answering after the
// game loop has deadlocked. Production spent 2026-12-23 to 2026-12-25 in that
// state with /health and `darkpawns doctor` both reporting OK. The outbound
// Healthchecks heartbeat and /health share the rule here so they cannot
// disagree about what a stall is.
package loophealth

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/zax0rz/darkpawns/internal/dpclock"
)

// StallAfter is how long the loop may go without completing a pulse. Pulses
// are due every 100ms, so this is far beyond any slow world update.
const StallAfter = 30 * time.Second

// Progressing reports whether a pulse completed at last is recent enough, as
// of now, for the loop to count as running. A zero last means no pulse yet.
func Progressing(last, now time.Time) bool {
	return !last.IsZero() && !last.After(now) && now.Sub(last) < StallAfter
}

// Tracker records completed pulses. Times keep their monotonic reading, so a
// clock step or a suspended laptop does not look like a stall.
type Tracker struct {
	started time.Time
	last    atomic.Pointer[time.Time]
}

// NewTracker returns a Tracker for a loop that is starting now.
func NewTracker() *Tracker {
	return &Tracker{started: time.Now()}
}

// PulseCompleted records that the loop finished a pulse. Call it only from the
// end of a pulse: a call from anywhere else would hide a stall.
func (t *Tracker) PulseCompleted() {
	now := time.Now()
	t.last.Store(&now)
}

// LastCompleted returns when the last pulse finished, or zero before the first.
func (t *Tracker) LastCompleted() time.Time {
	if last := t.last.Load(); last != nil {
		return *last
	}
	return time.Time{}
}

// Check returns an error when the loop has stopped progressing.
//
// Before the first pulse the loop is measured from its start, so a booting
// server is healthy but one whose first pulse never finishes is still caught.
// Under DP_CLOCK pulses advance only on request, so silence means nothing.
func (t *Tracker) Check() error {
	if dpclock.Frozen() {
		return nil
	}
	last := t.LastCompleted()
	if last.IsZero() {
		last = t.started
	}
	// Read the clock after the pulse time: a pulse finishing in between must
	// not appear to be in the future.
	if Progressing(last, time.Now()) {
		return nil
	}
	return fmt.Errorf("game loop stalled: no pulse completed in the last %d seconds", int(StallAfter.Seconds()))
}
