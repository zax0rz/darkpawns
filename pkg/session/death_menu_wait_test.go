package session

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestDeathMenuWaitHoldsInputUntilWaitExpires proves that menu input arriving
// after a character dies with wait > 0 is held on the descriptor's input queue
// and drained one line per pulse only after wait reaches 0 (src/comm.c:597).
func TestDeathMenuWaitHoldsInputUntilWaitExpires(t *testing.T) {
	for _, transport := range []string{"terminal", "json"} {
		t.Run(transport, func(t *testing.T) {
			m := makeTestManager(t)
			s := makeTestSession(t, m, "Plaacm", 1001, true)
			m.trackDescriptor(s)

			s.terminalNamed = true
			s.menuActive = true
			s.menuStage = "menu"
			s.player.SetWaitStatePulses(3)

			if transport == "terminal" {
				if ok := s.TerminalLine("commands"); !ok {
					t.Fatal("TerminalLine returned false while queuing menu input")
				}
			} else {
				payload, err := json.Marshal(CharInputData{Choice: "commands"})
				if err != nil {
					t.Fatalf("marshal CharInputData: %v", err)
				}
				if err := s.dispatchClientMessage(ClientMessage{Type: MsgCharInput, Data: payload}, true); err != nil {
					t.Fatalf("dispatchClientMessage: %v", err)
				}
			}

			if got := drainSendChannel(t, s); got != "" {
				t.Fatalf("menu input emitted bytes while wait > 0: %q", got)
			}
			if got := s.queueLen(); got != 1 {
				t.Fatalf("queue depth = %d, want 1", got)
			}

			// First two pulses decrement wait from 3 -> 2 -> 1: still held.
			for pulse := 1; pulse <= 2; pulse++ {
				m.DrainInputQueues()
				if got := drainSendChannel(t, s); got != "" {
					t.Fatalf("pulse %d emitted bytes before wait expired: %q", pulse, got)
				}
				if got := s.queueLen(); got != 1 {
					t.Fatalf("pulse %d drained early: queue depth = %d, want 1", pulse, got)
				}
			}

			// Third pulse decrements wait to 0 and drains the held menu line.
			m.DrainInputQueues()
			if got := s.queueLen(); got != 0 {
				t.Fatalf("queue depth after wait expiry = %d, want 0", got)
			}
			got := drainSendChannel(t, s)
			if !strings.Contains(got, "That's not a menu choice!") {
				t.Fatalf("drained menu output missing refusal: %q", got)
			}
			if !strings.Contains(got, "Welcome to Dark Pawns!") {
				t.Fatalf("drained menu output missing redrawn menu: %q", got)
			}
		})
	}
}

// TestPagerInputWaitHoldsUntilWaitExpires proves that pager navigation lines
// also wait out d->character->wait before advancing the pager (src/comm.c:597,616).
func TestPagerInputWaitHoldsUntilWaitExpires(t *testing.T) {
	for _, transport := range []string{"terminal", "json"} {
		t.Run(transport, func(t *testing.T) {
			m := makeTestManager(t)
			s := makeTestSession(t, m, "Reader", 1001, true)
			registerForDrain(t, m, s)

			// Build a two-page document (> 22 lines) so PageString leaves the pager active.
			var body strings.Builder
			for range 25 {
				body.WriteString("page line\r\n")
			}
			body.WriteString("SECOND_PAGE_MARKER\r\n")
			PageString(s, body.String())
			_ = drainSendChannel(t, s)
			if !s.IsPaging() {
				t.Fatal("expected pager to be active after first page")
			}

			s.terminalNamed = true
			s.player.SetWaitStatePulses(2)
			if transport == "terminal" {
				if ok := s.TerminalLine(""); !ok {
					t.Fatal("TerminalLine returned false while queuing pager input")
				}
			} else {
				payload, err := json.Marshal(CharInputData{Choice: ""})
				if err != nil {
					t.Fatalf("marshal CharInputData: %v", err)
				}
				if err := s.dispatchClientMessage(ClientMessage{Type: MsgPagerInput, Data: payload}, true); err != nil {
					t.Fatalf("dispatchClientMessage: %v", err)
				}
			}

			if got := drainSendChannel(t, s); got != "" {
				t.Fatalf("pager input emitted bytes while wait > 0: %q", got)
			}
			if got := s.queueLen(); got != 1 {
				t.Fatalf("queue depth = %d, want 1", got)
			}

			// Pulse 1: wait 2 -> 1, still held.
			m.DrainInputQueues()
			if got := drainSendChannel(t, s); got != "" {
				t.Fatalf("pulse 1 emitted pager output early: %q", got)
			}

			// Pulse 2: wait 1 -> 0, pager advances to second page and exits.
			m.DrainInputQueues()
			if got := s.queueLen(); got != 0 {
				t.Fatalf("queue depth after wait expiry = %d, want 0", got)
			}
			got := drainSendChannel(t, s)
			if !strings.Contains(got, "SECOND_PAGE_MARKER") {
				t.Fatalf("drained pager output missing second page: %q", got)
			}
			if s.IsPaging() {
				t.Fatal("expected pager to exit after final page")
			}
		})
	}
}

// TestNonPlayingQueueCapEnforcesDP1400 proves that queued non-playing lines
// obey the 128-command pending cap (DP-1400) and close the session on overflow.
func TestNonPlayingQueueCapEnforcesDP1400(t *testing.T) {
	m := makeTestManager(t)
	s := makeTestSession(t, m, "Flooder", 1001, true)
	m.trackDescriptor(s)

	closed := false
	s.SetCloseFunc(func() { closed = true })
	s.terminalNamed = true
	s.menuActive = true
	s.menuStage = "menu"
	s.player.SetWaitStatePulses(5)

	for i := range maxQueuedInput {
		if ok := s.TerminalLine("commands"); !ok || closed {
			t.Fatalf("closed early at queued menu line %d/%d", i+1, maxQueuedInput)
		}
	}
	if got := s.queueLen(); got != maxQueuedInput {
		t.Fatalf("queue depth = %d, want %d", got, maxQueuedInput)
	}

	s.TerminalLine("commands")
	if !closed {
		t.Fatal("expected 129th queued menu line to close session per DP-1400")
	}
}
