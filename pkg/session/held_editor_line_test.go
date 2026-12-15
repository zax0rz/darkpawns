package session

import (
	"testing"

	"golang.org/x/time/rate"
)

// C takes a line from d->input only when --(wait) <= 0 (src/comm.c:597), for
// every descriptor state, string editors and OLC included (comm.c:614-627).
// A line typed at an editor while the character waits must be held, not run.
func TestTerminalLineHeldInTextEditorByWaitState(t *testing.T) {
	m := makeTestManagerWithVoidRooms(t)
	s := makeTestSession(t, m, "HeldEditor", 1001, true)
	s.terminalNamed = true
	s.limiter = rate.NewLimiter(rate.Inf, 1000)
	registerTestSession(t, m, s, "HeldEditor")
	s.textEdit = &textEditState{}
	_ = captureWire(s)

	s.player.SetWaitStatePulses(5)
	s.TerminalLine("first line of text")
	if got := captureWire(s); got != "" {
		t.Fatalf("held editor line wrote %q, want no bytes", got)
	}
	if got := s.queueLen(); got != 1 {
		t.Fatalf("queued lines = %d, want 1 (line must stay on d->input)", got)
	}

	// Once the wait decays, the drain hands the held line to the editor.
	s.player.SetWaitStatePulses(0)
	m.DrainInputQueues()
	if got := s.queueLen(); got != 0 {
		t.Fatalf("queued lines after drain = %d, want 0", got)
	}
}
