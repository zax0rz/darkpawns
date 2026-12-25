package session

import (
	"strings"
	"testing"

	"golang.org/x/time/rate"
)

// A line typed while the character is in WAIT_STATE stays on d->input
// (src/comm.c:597). has_prompt is cleared only when a line is taken
// (comm.c:613), so the prompt pass writes nothing for it (comm.c:646-648).
// Go used to answer each held line with a bare prompt.
func TestTerminalLineHeldByWaitStateWritesNoPrompt(t *testing.T) {
	m := makeTestManagerWithVoidRooms(t)
	s := makeTestSession(t, m, "HeldPrompt", 1001, true)
	s.terminalNamed = true
	s.limiter = rate.NewLimiter(rate.Inf, 1000)
	registerTestSession(t, m, s, "HeldPrompt")
	_ = captureWire(s) // discard the entry state

	s.player.SetWaitStatePulses(5)
	for _, line := range []string{"look", "inventory", ""} {
		s.TerminalLine(line)
		if got := captureWire(s); got != "" {
			t.Fatalf("held line %q wrote %q, want no bytes (comm.c:646-648)", line, got)
		}
	}
	if got := s.queueLen(); got != 3 {
		t.Fatalf("queued lines = %d, want 3", got)
	}

	// A line that is not held still earns its prompt.
	s.inputMu.Lock()
	s.inputQueue = nil
	s.inputMu.Unlock()
	s.player.SetWaitStatePulses(0)
	s.TerminalLine("look")
	if got := captureWire(s); !strings.Contains(got, "> ") {
		t.Fatalf("unheld line wrote %q, want a prompt", got)
	}
}
