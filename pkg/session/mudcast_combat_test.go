package session

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/screen"
)

// A combat narration follows the production path end to end: the game's
// report, the observer's session match, captureMUDcastEvent's gates and its
// sanitizer, then the hub. One line reaches the broadcaster's own stream;
// another player's line, an unknown kind and an injected escape sequence
// never do.
func TestMUDcastCombatNarrationReachesOnlyItsOwnStream(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL})
	m, s, h := switchGateFixture(t)
	s.send = make(chan []byte, 10000)
	h.send = make(chan []byte, 10000)
	t.Cleanup(s.closeMUDcast)
	own := s.player
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("MUDcast.Pair", `{"sharing":{"combat":true}}`)
	waitForGMCP(t, s, "MUDcast.PairCode")
	waitForGMCP(t, s, "MUDcast.Status")

	o := gmcpObserver{m: m}
	const (
		fight  = "A recruit hits you very hard.\r\n"
		marker = "FINAL COMBAT MARKER"
	)
	o.CombatLine(own, game.CombatNarration{Kind: game.CombatNarrationDamage, Text: "\x1b]0;pwn\x07" + fight})
	// Another player's line belongs to that player's session, which streams nothing.
	o.CombatLine(h.player, game.CombatNarration{Kind: game.CombatNarrationDamage, Text: "SECRET-OTHER\r\n"})
	// A kind outside the combat set fails closed, whatever the text.
	o.CombatLine(own, game.CombatNarration{Kind: MUDcastEventSayOther, Text: "SECRET-KIND\r\n"})
	o.CombatLine(own, game.CombatNarration{Kind: "", Text: "SECRET-EMPTY-KIND\r\n"})

	// The marker is queued last, so every earlier frame has reached the hub
	// when it arrives.
	waitUntilMUDcast(t, "combat narration frame", func() bool {
		o.CombatLine(own, game.CombatNarration{Kind: game.CombatNarrationMiss, Text: marker + "\r\n"})
		for _, f := range hub.framesSnapshot() {
			if strings.Contains(string(f.Data), marker) {
				return true
			}
		}
		return false
	})

	sawFight := false
	for _, f := range hub.framesSnapshot() {
		// A text frame's data is a JSON string; judge the text a viewer decodes.
		var data string
		if len(f.Data) == 0 || f.Data[0] != '"' {
			continue
		}
		if err := json.Unmarshal(f.Data, &data); err != nil {
			t.Fatalf("decode frame %d data %q: %v", f.Seq, f.Data, err)
		}
		for _, forbidden := range []string{"SECRET-OTHER", "SECRET-KIND", "SECRET-EMPTY-KIND", "\x1b]0;pwn", "\x07"} {
			if strings.Contains(data, forbidden) {
				t.Fatalf("forbidden %q reached the stream: %q", forbidden, data)
			}
		}
		if strings.Contains(data, strings.TrimRight(fight, "\r\n")) {
			sawFight = true
			// The game's own colour for harm, and only that: the line is painted
			// and closed, and carries no escape of its own.
			if data != screen.KRED+"A recruit hits you very hard."+screen.KNRM+"\r\n" {
				t.Fatalf("the combat line is not the sanitized line in the game's red: %q", data)
			}
		}
	}
	if !sawFight {
		t.Fatal("the broadcaster's own combat line never reached the stream")
	}
}
