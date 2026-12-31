package session

import (
	"encoding/json"
	"strings"
	"testing"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/screen"
)

// A combat narration follows the production path end to end: the game's
// report, the observer's session match, the styled capture's gates and its
// palette check, then the hub. The broadcaster's own lines reach its own
// stream, each in the game's colour for the copy it is; another player's
// line, an unknown kind and an injected escape sequence never do.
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
		fight  = "A recruit hits you very hard."
		marker = "FINAL COMBAT MARKER"
	)
	// The victim's own copy, as the game brackets it in red: the injected
	// title sequence must not survive the styling.
	o.CombatLine(own, game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatToneIncoming, Text: "\x1b]0;pwn\x07" + fight + "\r\n"})
	// The attacker's own copy, in the game's yellow, with an injected
	// background colour and reset of its own.
	o.CombatLine(own, game.CombatNarration{Kind: game.CombatNarrationMiss, Tone: combat.CombatToneOutgoing, Text: "\x1b[44mYou miss the recruit.\x1b[0m\r\n"})
	// A room copy and a death line: the game sends both without colour.
	o.CombatLine(own, game.CombatNarration{Kind: game.CombatNarrationDeath, Text: "A recruit is dead!  R.I.P.\r\n"})
	// Another player's line belongs to that player's session, which streams nothing.
	o.CombatLine(h.player, game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatToneIncoming, Text: "SECRET-OTHER\r\n"})
	// A kind outside the combat set fails closed, whatever the text and tone.
	o.CombatLine(own, game.CombatNarration{Kind: MUDcastEventSayOther, Tone: combat.CombatToneOutgoing, Text: "SECRET-KIND\r\n"})
	o.CombatLine(own, game.CombatNarration{Kind: "", Tone: combat.CombatToneOutgoing, Text: "SECRET-EMPTY-KIND\r\n"})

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

	want := map[string]string{
		screen.KRED + fight + screen.KNRM + "\r\n":                   "the victim's copy in the game's red",
		screen.KYEL + "You miss the recruit." + screen.KNRM + "\r\n": "the attacker's copy in the game's yellow",
		"A recruit is dead!  R.I.P.\r\n":                             "a room copy, unpainted",
		marker + "\r\n":                                              "the marker, unpainted",
	}
	outputs := 0
	for _, f := range hub.framesSnapshot() {
		// A text frame's data is a JSON string; judge the text a viewer decodes.
		var data string
		if len(f.Data) == 0 || f.Data[0] != '"' {
			continue
		}
		if err := json.Unmarshal(f.Data, &data); err != nil {
			t.Fatalf("decode frame %d data %q: %v", f.Seq, f.Data, err)
		}
		if f.Code != mudcast.CodeOutput {
			continue
		}
		outputs++
		for _, forbidden := range []string{"SECRET-OTHER", "SECRET-KIND", "SECRET-EMPTY-KIND", "\x1b]0;pwn", "\x07", "\x1b[44m"} {
			if strings.Contains(data, forbidden) {
				t.Fatalf("forbidden %q reached the stream: %q", forbidden, data)
			}
		}
		if label, ok := want[data]; !ok {
			t.Fatalf("a combat frame that is none of the game's copies reached the stream: %q", data)
		} else {
			delete(want, data)
			_ = label
		}
	}
	if len(want) != 0 {
		t.Fatalf("combat frames that never reached the stream: %q", want)
	}
	if outputs != 4 {
		t.Fatalf("stream carried %d output frames, want the 4 combat lines", outputs)
	}
}
