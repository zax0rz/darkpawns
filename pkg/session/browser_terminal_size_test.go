package session

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

func newBrowserSizeTestSession(t *testing.T, authenticated bool) (*game.World, *Session) {
	t.Helper()
	w, err := game.NewWorld(&parser.World{
		Zones: []parser.Zone{{Number: 80, Name: "Kir Drax'in", TopRoom: 8099}},
		Rooms: []parser.Room{
			{
				VNum: 8046,
				Name: "Market Square",
				Zone: 80,
				Description: "   This busy square lies in the heart of the city.  Travelers come from\n" +
					"miles around to drink from the magical fountain here and explore the\n" +
					"splendors of the surrounding streets.\n",
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(w.StopAITicker)
	m := newTestManager(t, w, nil)
	s := makeTestSession(t, m, "Vesper", 8046, authenticated)
	if authenticated {
		m.mu.Lock()
		m.sessions[strings.ToLower(s.player.Name)] = s
		m.mu.Unlock()
	}
	return w, s
}

func TestBrowserTerminalDefaultGreetingUnchangedWithoutSize(t *testing.T) {
	_, s := newBrowserSizeTestSession(t, false)

	if err := s.dispatchClientMessage(ClientMessage{Type: MsgTerminal}, false); err != nil {
		t.Fatalf("MsgTerminal failed: %v", err)
	}
	if s.TermCols() != 0 {
		t.Fatalf("expected TermCols == 0 when no size sent, got %d", s.TermCols())
	}

	raw := <-s.send
	frame, ok := renderForBrowserTerminalTracked(s, raw)
	if !ok {
		t.Fatalf("expected rendered frame")
	}
	var env struct {
		Type string      `json:"type"`
		Data terminalOut `json:"data"`
	}
	if err := json.Unmarshal(frame, &env); err != nil {
		t.Fatalf("unmarshal frame: %v", err)
	}
	if env.Type != MsgOut {
		t.Fatalf("expected MsgOut, got %q", env.Type)
	}
	if env.Data.Text != TerminalGreeting() {
		t.Fatalf("default greeting drifted from TerminalGreeting()")
	}
}

func TestBrowserTerminalCompactGreetingAtPhoneWidth(t *testing.T) {
	_, s := newBrowserSizeTestSession(t, false)

	data, _ := json.Marshal(SizeData{Cols: 46, Rows: 30})
	if err := s.dispatchClientMessage(ClientMessage{Type: MsgTerminal, Data: data}, false); err != nil {
		t.Fatalf("MsgTerminal with size failed: %v", err)
	}
	if s.TermCols() != 46 {
		t.Fatalf("expected TermCols == 46, got %d", s.TermCols())
	}

	raw := <-s.send
	frame, ok := renderForBrowserTerminalTracked(s, raw)
	if !ok {
		t.Fatalf("expected rendered frame")
	}
	var env struct {
		Type string      `json:"type"`
		Data terminalOut `json:"data"`
	}
	if err := json.Unmarshal(frame, &env); err != nil {
		t.Fatalf("unmarshal frame: %v", err)
	}
	if env.Data.Text != CompactTerminalGreeting() {
		t.Fatalf("expected CompactTerminalGreeting(), got %q", env.Data.Text)
	}
	for line := range strings.SplitSeq(env.Data.Text, "\r\n") {
		if len(line) > 46 {
			t.Errorf("compact greeting line exceeds 46 cols (%d): %q", len(line), line)
		}
	}
}

func TestBrowserTerminalSizeMessageWrapsRoomAndRestoresWide(t *testing.T) {
	w, s := newBrowserSizeTestSession(t, true)
	p := s.player

	if err := s.dispatchClientMessage(ClientMessage{Type: MsgTerminal}, false); err != nil {
		t.Fatalf("MsgTerminal: %v", err)
	}
	for len(s.send) > 0 {
		<-s.send
	}

	// Send narrow size via MsgSize.
	szData, _ := json.Marshal(SizeData{Cols: 46, Rows: 30})
	if err := s.dispatchClientMessage(ClientMessage{Type: MsgSize, Data: szData}, false); err != nil {
		t.Fatalf("MsgSize: %v", err)
	}
	if got := w.PlayerTermCols(p); got != 46 {
		t.Fatalf("PlayerTermCols = %d, want 46", got)
	}

	// Look output should wrap at 46 cols.
	res := w.DoLookRoom(p, true)
	var desc string
	for _, msg := range res.Messages {
		if strings.Contains(msg.Format, "busy square") {
			desc = msg.Format
		}
	}
	if desc == "" {
		t.Fatalf("expected room description")
	}
	for line := range strings.SplitSeq(strings.TrimRight(desc, "\r\n "), "\r\n") {
		if len(line) > 46 {
			t.Errorf("wrapped room line exceeds 46 cols (%d): %q", len(line), line)
		}
	}

	// Resizing back to 80 disables wrapping.
	wideData, _ := json.Marshal(SizeData{Cols: 80, Rows: 30})
	if err := s.dispatchClientMessage(ClientMessage{Type: MsgSize, Data: wideData}, false); err != nil {
		t.Fatalf("MsgSize wide: %v", err)
	}
	wideRes := w.DoLookRoom(p, true)
	var wideDesc string
	for _, msg := range wideRes.Messages {
		if strings.Contains(msg.Format, "busy square") {
			wideDesc = msg.Format
		}
	}
	if !strings.Contains(wideDesc, "This busy square lies in the heart of the city.  Travelers come from") {
		t.Fatalf("expected unwrapped 72-col prose at cols=80, got %q", wideDesc)
	}
}
