package session

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/internal/dpclock"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

func newClockControlSession(t *testing.T) (*Session, *int) {
	t.Helper()
	world, err := game.NewWorld(&parser.World{})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	manager := NewManager(world, nil)
	t.Cleanup(manager.Stop)
	pumped := new(int)
	manager.SetPulsePump(func(n int) error {
		*pumped += n
		return nil
	})
	return &Session{manager: manager}, pumped
}

func TestHandleClockControlIsDPClockOnlyAndDrawNeutral(t *testing.T) {
	s, pumped := newClockControlSession(t)
	s.send = make(chan []byte, 1)

	if s.HandleClockControl("~dpclock pulse 40") {
		t.Fatal("control intercepted with DP_CLOCK unset")
	}
	if *pumped != 0 {
		t.Fatalf("pumped %d pulses with DP_CLOCK unset", *pumped)
	}

	t.Setenv("DP_CLOCK", "1")
	if !s.HandleClockControl("~dpclock pulse 40") {
		t.Fatal("valid control was not intercepted")
	}
	if *pumped != 40 {
		t.Fatalf("pumped %d pulses, want 40", *pumped)
	}
	frame := <-s.send
	if !strings.Contains(string(frame), dpclock.PulseStateOther) || !strings.Contains(string(frame), dpclock.PulseStateAck) {
		t.Fatalf("pulse boundary response = %q, want non-menu marker and ack", string(frame))
	}
	s.promptShown.Store(true)
	tf, ok := s.RenderTerminalFrame(frame)
	if !ok || tf.Kind != FrameOutOfBand {
		t.Fatalf("RenderTerminalFrame = (%+v, %v), want FrameOutOfBand", tf, ok)
	}
	tracked := s.TrackPrompt(tf)
	if tracked.Text != "\r\n"+dpclock.PulseStateOther+"\r\n"+dpclock.PulseStateAck+"\r\n" {
		t.Fatalf("TrackPrompt mutated out-of-band text: got %q", tracked.Text)
	}
	if !s.promptShown.Load() {
		t.Fatal("TrackPrompt cleared promptShown on FrameOutOfBand")
	}
	if s.HandleClockControl("~dpclock pulse 0") {
		t.Fatal("invalid pulse count was intercepted")
	}
}

func TestClockPulseAckReportsStateAfterPump(t *testing.T) {
	s, _ := newClockControlSession(t)
	s.send = make(chan []byte, 1)
	s.manager.SetPulsePump(func(int) error {
		s.menuActive = true
		return nil
	})
	t.Setenv("DP_CLOCK", "1")

	if !s.HandleClockControl("~dpclock pulse 20") {
		t.Fatal("valid pulse control was not intercepted")
	}
	frame := string(<-s.send)
	if !strings.Contains(frame, dpclock.PulseStateMenu) || !strings.Contains(frame, dpclock.PulseStateAck) {
		t.Fatalf("pulse boundary response = %q, want post-pump menu marker and ack", frame)
	}
}

// The browser client sends every typed line as a command message with no raw
// line, before and after login alike; the control must still reach the pump.
func TestClockControlArrivesAsWebSocketCommand(t *testing.T) {
	s, pumped := newClockControlSession(t)
	s.send = make(chan []byte, 1)
	t.Setenv("DP_CLOCK", "1")

	data, err := json.Marshal(CommandData{Command: "~dpclock pulse 7"})
	if err != nil {
		t.Fatal(err)
	}
	frame, err := json.Marshal(ClientMessage{Type: MsgCommand, Data: data})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.handleMessage(frame); err != nil {
		t.Fatalf("handleMessage: %v", err)
	}
	if *pumped != 7 {
		t.Fatalf("pumped %d pulses, want 7", *pumped)
	}
	response := string(<-s.send)
	if !strings.Contains(response, dpclock.PulseStateOther) || !strings.Contains(response, dpclock.PulseStateAck) {
		t.Fatalf("WebSocket pulse response = %q, want non-menu marker and ack", response)
	}
}
