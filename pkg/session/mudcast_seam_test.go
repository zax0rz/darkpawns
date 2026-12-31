package session

import (
	"encoding/json"
	"fmt"
	"math/bits"
	"regexp"
	"strings"
	"testing"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/screen"
)

// The rendering seam, end to end: the typed tone from the engine's delivery
// site, the presentation helpers, the one capture gate, and the bytes a
// viewer receives against the bytes the player's terminal receives. Every
// fixture here is invented.

// seamOutput is the next output frame's text from hub.
func seamOutput(t *testing.T, hub *mockMUDcastHub) string {
	t.Helper()
	var text string
	if err := json.Unmarshal(hub.waitFrameCode(t, mudcast.CodeOutput).Data, &text); err != nil {
		t.Fatalf("decode output frame: %v", err)
	}
	return text
}

// TestMUDcastRoundOnTheStreamMatchesTheWire: a round of the game's own
// combat, over the production path (engine report, the manager's observer,
// the session match, the gates, the styled capture, the hub), reads on the
// stream as it reads on a full-colour telnet player's screen — attacker,
// victim and watcher alike — and the player's bytes are the same with a
// live stream as without. With the prompt shared, the stream prompt is the
// game's, blank line included; with it withheld, the stream has the round's
// lines and the game's blank line, and not one vital. A compact player's
// stream has no blank line, as the player's screen has none.
func TestMUDcastRoundOnTheStreamMatchesTheWire(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	for _, tc := range []struct {
		name        string
		compact     bool
		sharePrompt bool
	}{
		{"framed flush, prompt shared", false, true},
		{"compact player, prompt shared", true, true},
		{"framed flush, prompt withheld", false, false},
		{"compact player, prompt withheld", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			labels := []string{"attacker", "victim", "watcher"}
			_, seats := presentFightSeats(t)
			attacker, victim := seats[0], seats[1]
			seats = seats[:3]
			if tc.compact {
				for _, s := range seats {
					s.player.SetPlrFlag(game.PrfCompact, true)
				}
			}
			// The manager's own observer, as NewManager installs it.
			seats[0].manager.world.OutOfBand = gmcpObserver{m: seats[0].manager}

			// One round of the game's combat, then each player's own prompt
			// pass, as the bytes a terminal receives.
			round := func() map[string]string {
				t.Helper()
				combat.DamMessage(12, attacker.player, victim.player, 0)
				wire := map[string]string{}
				for i, s := range seats {
					s.sendPromptNow()
					wire[labels[i]] = captureWire(s)
				}
				return wire
			}
			// Two rounds with no stream anywhere. The second follows a
			// prompt on screen, so it opens with the CRLF the game sends
			// when output interrupts a prompt; the streamed round below
			// follows one too.
			round()
			plain := round()

			hubs := map[string]*mockMUDcastHub{}
			for i, s := range seats {
				hub := newMockMUDcastHub(t, 0)
				hubs[labels[i]] = hub
				t.Cleanup(s.closeMUDcast)
				pairMUDcastSession(t, hub, s, fmt.Sprintf(`{"sharing":{"combat":true,"prompt":%t}}`, tc.sharePrompt))
			}
			wire := round()
			for i, s := range seats {
				label, hub := labels[i], hubs[labels[i]]
				if got := wire[label]; got != plain[label] {
					t.Fatalf("%s: the player's bytes changed under a live stream\n--- with stream ---\n%q\n--- without ---\n%q", label, got, plain[label])
				}
				stream := seamOutput(t, hub)
				if tc.sharePrompt || !tc.compact {
					stream += seamOutput(t, hub)
				}
				// The wire opens with the CRLF that ended the prompt the
				// previous round left on screen; the stream closed that
				// prompt's line itself, one frame ago.
				if !strings.HasPrefix(wire[label], "\r\n") || !strings.HasSuffix(stream, "\r\n") {
					t.Fatalf("%s: unexpected shapes\nwire   %q\nstream %q", label, wire[label], stream)
				}
				wire[label] = strings.TrimPrefix(wire[label], "\r\n")
				if tc.sharePrompt {
					// The stream prompt closes its own line with the CRLF
					// the game's next output would send.
					assertSamePresentation(t, label, stream, wire[label]+"\r\n")
					if got := strings.Contains(mudcastSanitize(stream), "\r\n\r\n"); got == tc.compact {
						t.Fatalf("%s compact=%t: blank line on the stream = %t: %q", label, tc.compact, got, stream)
					}
				} else {
					// No vital leaves: the stream is the round's line, then
					// the blank line the game framed it with, if it did, and
					// it presents that line as the wire does, colour and
					// line breaks alike, up to the prompt the wire ends with.
					prompt := s.promptText()
					if prompt == "" || !strings.HasSuffix(wire[label], prompt) {
						t.Fatalf("%s: fixture: the player's flush does not end with the game's prompt\nwire   %q\nprompt %q", label, wire[label], prompt)
					}
					round := strings.TrimSuffix(wire[label], prompt)
					assertSamePresentation(t, label, stream, round)
					if plain, vitals := mudcastSanitize(stream), mudcastSanitize(prompt); strings.Contains(plain, vitals) || strings.Contains(plain, ">") {
						t.Fatalf("%s: a prompt reached a stream that was not granted it: %q", label, plain)
					}
					if tc.compact {
						// One line, one CRLF, and then silence.
						if strings.Count(stream, "\r\n") != 1 {
							t.Fatalf("%s: want the round's line alone: %q", label, stream)
						}
					} else if !strings.HasSuffix(stream, "\r\n\r\n") || strings.Count(stream, "\r\n") != 2 {
						t.Fatalf("%s: want the round's line and the game's blank line alone: %q", label, stream)
					}
				}
				assertNoMUDcastOutput(t, hub, label+" after its round")
			}
		})
	}
}

// TestMUDcastStyledLanesRideEveryGate: the styled lanes (combat as the
// game's observer delivers it, the prompt as the prompt pass offers it, the
// equipment) have no path of their own. A stream that never asked for an
// event, a category the scope withheld, another body, a switched session, a
// private room, the map and blackout masks and a panic each withhold them,
// and the same offers reach the stream from the same session on either side
// of each.
func TestMUDcastStyledLanesRideEveryGate(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	baseLive, _ := MUDcastCounts()
	hub := newMockMUDcastHub(t, 0)
	s, _ := pairMUDcastLive(t, hub, 0, policyTestSharing)
	o := gmcpObserver{m: s.manager}
	const promptMarker = "V >"
	// offer is one flush's worth of every styled lane, tagged.
	offer := func(tag string) {
		t.Helper()
		o.CombatLine(s.player, game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatToneOutgoing, Text: "You hit the " + tag + " recruit.\r\n"})
		s.captureMUDcastStatsEquipment(s.player)
		s.notePlayerOutput()
		s.sendPromptNow()
		drainQueued(t, s)
	}
	markers := func(tag string) []string {
		return []string{tag + " recruit", "You are using:", promptMarker}
	}

	// Control: granted, own body, public room, no mask.
	frames := mudcastFramesBeforeFence(t, s, hub, func() { offer("CONTROL") })
	for _, marker := range markers("CONTROL") {
		if !framesContain(frames, marker) {
			t.Fatalf("control: %q did not reach the stream: %q", marker, framesText(frames))
		}
	}
	if !framesContain(frames, screen.KYEL+"You hit the CONTROL recruit.") {
		t.Fatalf("control: the combat line did not arrive in its own tone's colour: %q", framesText(frames))
	}
	// The fence leaves the hub's channel holding everything up to it.
	discardMUDcastFrames(hub)

	// A category the scope withholds is withheld alone: combat off leaves
	// the equipment and the prompt flowing.
	s.mudcast.mu.Lock()
	s.mudcast.sharing.Combat = false
	s.mudcast.mu.Unlock()
	frames = mudcastFramesBeforeFence(t, s, hub, func() { offer("NOCOMBAT") })
	assertFramesWithheld(t, frames, "NOCOMBAT recruit")
	for _, marker := range []string{"You are using:", promptMarker} {
		if !framesContain(frames, marker) {
			t.Errorf("with combat withheld: %q did not reach the stream: %q", marker, framesText(frames))
		}
	}
	discardMUDcastFrames(hub)
	s.mudcast.mu.Lock()
	s.mudcast.sharing.Combat = true
	s.mudcast.mu.Unlock()

	// A legacy pairing: no sharing object, the room-only scope. No event of
	// any category reaches it, styled or not, and not the stream's own blank
	// line either: an old client's stream is what it was.
	s.mudcast.mu.Lock()
	scope := s.mudcast.sharing
	s.mudcast.sharing = MUDcastSharing{}
	s.mudcast.mu.Unlock()
	frames = mudcastFramesBeforeFence(t, s, hub, func() { offer("LEGACY") })
	assertFramesWithheld(t, frames, markers("LEGACY")...)
	if len(frames) != 0 {
		t.Fatalf("a legacy pairing received %d frames, want none: %q", len(frames), framesText(frames))
	}
	discardMUDcastFrames(hub)
	s.mudcast.mu.Lock()
	s.mudcast.sharing = scope
	s.mudcast.mu.Unlock()

	// Another body: a foreign player's lines are never this stream's,
	// however they were coloured, and neither are nobody's.
	foreign := game.NewPlayer(2, "Foreign", 1001)
	o.CombatLine(foreign, game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatToneOutgoing, Text: "FOREIGN recruit\r\n"})
	s.captureMUDcastStatsEquipment(foreign)
	s.captureMUDcastStatsPrompt(foreign, true)
	s.captureMUDcastStatsPrompt(nil, true)
	o.CombatLine(nil, game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatToneOutgoing, Text: "NOBODY recruit\r\n"})
	assertNoMUDcastOutput(t, hub, "foreign body")

	// Switched into a mobile: the session's own character is not what it
	// plays. (No fence here: a switched session forwards no GMCP either.)
	discardMUDcastFrames(hub)
	s.manager.mu.Lock()
	s.isSwitched, s.switchedOriginal = true, s.player
	s.manager.mu.Unlock()
	offer("SWITCHED")
	assertNoMUDcastOutput(t, hub, "switched session")
	s.manager.mu.Lock()
	s.isSwitched, s.switchedOriginal = false, nil
	s.manager.mu.Unlock()
	frames = mudcastFramesBeforeFence(t, s, hub, func() { offer("BACK") })
	for _, marker := range markers("BACK") {
		if !framesContain(frames, marker) {
			t.Fatalf("after switching back: %q did not reach the stream: %q", marker, framesText(frames))
		}
	}

	// A private room: withheld there, and only there.
	if !s.manager.world.SetRoomFlagBit(1002, bits.TrailingZeros64(game.RoomPrivate)) {
		t.Fatal("setup: room 1002 could not be flagged private")
	}
	s.player.SetRoom(1002)
	frames = mudcastFramesBeforeFence(t, s, hub, func() { offer("PRIVATE") })
	assertFramesWithheld(t, frames, markers("PRIVATE")...)
	discardMUDcastFrames(hub)
	s.player.SetRoom(1001)
	frames = mudcastFramesBeforeFence(t, s, hub, func() { offer("PUBLIC") })
	for _, marker := range markers("PUBLIC") {
		if !framesContain(frames, marker) {
			t.Fatalf("after leaving the private room: %q did not reach the stream: %q", marker, framesText(frames))
		}
	}
	discardMUDcastFrames(hub)

	// The masks, then a panic. Under map the hub's ack clears the local
	// suppress gate; under blackout it stays engaged.
	s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
	waitUntilMUDcast(t, "map mask confirmed", func() bool { return s.mudcastMask() == mudcast.MaskMap && !s.mudcast.suppress.Load() })
	offer("MAP")
	assertNoMUDcastOutput(t, hub, "under the map mask")
	s.HandleGMCP("MUDcast.Mask", `{"mode":"blackout"}`)
	waitUntilMUDcast(t, "blackout confirmed", func() bool { return s.mudcastMask() == mudcast.MaskBlackout })
	offer("BLACKOUT")
	assertNoMUDcastOutput(t, hub, "under blackout")
	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	waitUntilMUDcast(t, "no mask confirmed", func() bool { return s.mudcastMask() == mudcast.MaskNone && !s.mudcast.suppress.Load() })
	frames = mudcastFramesBeforeFence(t, s, hub, func() { offer("UNMASKED") })
	for _, marker := range markers("UNMASKED") {
		if !framesContain(frames, marker) {
			t.Fatalf("after the masks: %q did not reach the stream: %q", marker, framesText(frames))
		}
	}
	discardMUDcastFrames(hub)
	s.HandleGMCP("MUDcast.Panic", `{}`)
	offer("PANIC")
	assertNoMUDcastOutput(t, hub, "after panic")

	// With only combat shared, the blank line of the prompt pass is under
	// the same gates: a private room withholds it with the rest.
	s.handleMUDcastStop()
	waitUntilMUDcast(t, "stream stopped", func() bool { live, _ := MUDcastCounts(); return live == baseLive })
	combatOnly, _ := pairMUDcastLive(t, hub, 0, `{"sharing":{"combat":true}}`)
	o = gmcpObserver{m: combatOnly.manager}
	hit := func() {
		o.CombatLine(combatOnly.player, game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatToneOutgoing, Text: "You hit the gate rat.\r\n"})
		combatOnly.notePlayerOutput()
		combatOnly.sendPromptNow()
		drainQueued(t, combatOnly)
	}
	hit()
	if got := waitMUDcastOutput(t, hub); got != screen.KYEL+"You hit the gate rat."+screen.KNRM+"\r\n" {
		t.Fatalf("combat-only: combat line = %q", got)
	}
	if got := waitMUDcastOutput(t, hub); got != mudcastRoundBreak {
		t.Fatalf("combat-only: frame after the round = %q, want the blank line", got)
	}
	// This stream has its own world, so the private flag set on the first
	// session's room 1002 is not what it stands in: flag its own.
	if !combatOnly.manager.world.SetRoomFlagBit(1002, bits.TrailingZeros64(game.RoomPrivate)) {
		t.Fatal("setup: the combat-only stream's room 1002 could not be flagged private")
	}
	combatOnly.player.SetRoom(1002)
	hit()
	assertNoMUDcastOutput(t, hub, "combat-only stream in a private room")
	// Control: back in public, the same round and the same blank line flow,
	// so the silence above was the room and not a spent stream.
	combatOnly.player.SetRoom(1001)
	hit()
	if got := waitMUDcastOutput(t, hub); got != screen.KYEL+"You hit the gate rat."+screen.KNRM+"\r\n" {
		t.Fatalf("combat-only, back in public: combat line = %q", got)
	}
	if got := waitMUDcastOutput(t, hub); got != mudcastRoundBreak {
		t.Fatalf("combat-only, back in public: frame after the round = %q, want the blank line", got)
	}
}

// TestMUDcastRoundBreakWhenPromptIsWithheld: a stream that shares combat but
// not the prompt gets the blank line the game puts between a round's text
// and its prompt, once per flush that carried a combat line, and nothing
// else: not for a flush of private text alone, not twice, not for a compact
// player, and not when the prompt itself is shared.
func TestMUDcastRoundBreakWhenPromptIsWithheld(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	hub := newMockMUDcastHub(t, 0)
	s, _ := pairMUDcastLive(t, hub, 0, `{"sharing":{"combat":true}}`)
	o := gmcpObserver{m: s.manager}
	hit := func() {
		t.Helper()
		o.CombatLine(s.player, game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatToneOutgoing, Text: "You hit the rat.\r\n"})
		if got, want := waitMUDcastOutput(t, hub), screen.KYEL+"You hit the rat."+screen.KNRM+"\r\n"; got != want {
			t.Fatalf("combat line = %q, want %q", got, want)
		}
	}
	flush := func() {
		t.Helper()
		s.notePlayerOutput()
		s.sendPromptNow()
		drainQueued(t, s)
	}

	hit()
	flush()
	if got := waitMUDcastOutput(t, hub); got != mudcastRoundBreak {
		t.Fatalf("after a combat round: frame = %q, want the game's blank line alone", got)
	}
	// The player's own pass for the same flush: the blank line is the one
	// the game put before the player's prompt.
	s.notePlayerOutput()
	if wire := captureWireAfterFlush(t, s); !strings.HasPrefix(wire, "\r\n") {
		t.Fatalf("fixture: the player's own prompt pass was not framed with a blank line: %q", wire)
	}

	// A flush of private text alone carries nothing the stream published:
	// no second blank line, and the blank line armed no prompt of its own.
	s.Send("Someone tells you, 'secret'\r\n")
	flush()
	flush()
	assertNoMUDcastOutput(t, hub, "private text after a round")

	// A compact player's flush has no blank line, on screen or on the stream.
	s.player.SetPlrFlag(game.PrfCompact, true)
	hit()
	s.notePlayerOutput()
	if wire := captureWireAfterFlush(t, s); strings.HasPrefix(wire, "\r\n") {
		t.Fatalf("fixture: a compact player's prompt pass was framed: %q", wire)
	}
	assertNoMUDcastOutput(t, hub, "compact player")
	s.player.SetPlrFlag(game.PrfCompact, false)

	// The prompt granted: one frame, the prompt with its own blank line, and
	// no separate blank line beside it.
	s.mudcast.mu.Lock()
	s.mudcast.sharing.Prompt = true
	s.mudcast.mu.Unlock()
	hit()
	flush()
	if got, want := waitMUDcastOutput(t, hub), mudcastStatsPromptStyled(s.player, true).text; got != want {
		t.Fatalf("prompt frame = %q, want %q", got, want)
	}
	assertNoMUDcastOutput(t, hub, "no second blank line beside a shared prompt")

	// A scoped stream that withholds the prompt frames a look the same way:
	// the room view, then the game's blank line, once.
	scoped, _ := pairMUDcastLive(t, hub, 0, `{"sharing":{"combat":true}}`)
	if !scoped.mudcastScoped() {
		t.Fatal("fixture: a pairing with a sharing object is not scoped")
	}
	scoped.captureMUDcastRoomView(scoped.player, syntheticRoomView())
	if got := waitMUDcastOutput(t, hub); got != syntheticRoomText {
		t.Fatalf("scoped room text = %q, want %q", got, syntheticRoomText)
	}
	scoped.notePlayerOutput()
	if wire := captureWireAfterFlush(t, scoped); !strings.HasPrefix(wire, "\r\n") {
		t.Fatalf("fixture: the player's own prompt pass was not framed with a blank line: %q", wire)
	}
	drainQueued(t, scoped)
	if got := waitMUDcastOutput(t, hub); got != mudcastRoundBreak {
		t.Fatalf("after a look on a scoped stream: frame = %q, want the game's blank line alone", got)
	}
	assertNoMUDcastOutput(t, hub, "one blank line per look")
}

// TestMUDcastRoundBreakOnlyForAScopedStream: the stream's own blank line
// follows the scope. A stream paired with a sharing object that withheld the
// prompt gets it after a flush that published stream text; a legacy room-only
// pairing, which has no scope, gets nothing it did not get before, although
// the player's own screen is framed the same way for both.
func TestMUDcastRoundBreakOnlyForAScopedStream(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	if (*Session)(nil).mudcastScoped() {
		t.Fatal("a nil session is scoped")
	}
	hub := newMockMUDcastHub(t, 0)
	legacy, _ := pairMUDcastLive(t, hub, 0, `{}`)
	if legacy.mudcastScoped() {
		t.Fatal("a pairing without a sharing object is scoped")
	}
	legacy.captureMUDcastRoomView(legacy.player, syntheticRoomView())
	if got := waitMUDcastOutput(t, hub); got != syntheticRoomText {
		t.Fatalf("legacy room text = %q, want %q", got, syntheticRoomText)
	}
	legacy.notePlayerOutput()
	if wire := captureWireAfterFlush(t, legacy); !strings.HasPrefix(wire, "\r\n") {
		t.Fatalf("fixture: the legacy player's own prompt pass was not framed: %q", wire)
	}
	// Asked directly too: the helper itself is not what keeps the line from
	// a legacy stream, its caller is.
	legacy.captureMUDcastPromptFlush(legacy.player, true)
	drainQueued(t, legacy)
	assertNoMUDcastOutput(t, hub, "a legacy pairing's framed flush")

	// Control, same hub, same look: a scoped stream is framed.
	scoped, _ := pairMUDcastLive(t, hub, 0, `{"sharing":{"socials":true}}`)
	scoped.captureMUDcastRoomView(scoped.player, syntheticRoomView())
	if got := waitMUDcastOutput(t, hub); got != syntheticRoomText {
		t.Fatalf("scoped room text = %q, want %q", got, syntheticRoomText)
	}
	scoped.captureMUDcastPromptFlush(scoped.player, true)
	if got := waitMUDcastOutput(t, hub); got != mudcastRoundBreak {
		t.Fatalf("a scoped stream's framed flush: frame = %q, want the game's blank line alone", got)
	}
}

// captureWireAfterFlush drains the player's queued bytes without rendering
// them, then runs one flushing prompt pass and returns the bytes a terminal
// receives for it.
func captureWireAfterFlush(t *testing.T, s *Session) string {
	t.Helper()
	captureWire(s)
	s.sendPromptNow()
	return captureWire(s)
}

// TestCaptureMUDcastStyledRefusesWhatIsNotThePalettes: a presentation
// helper's text is published as it stands only while every escape in it is
// the palette's own. Anything else — a colour of its own, an intensity, a
// background, a cursor or title sequence, a truncated or unterminated
// sequence, the C1 range, a bell, a NUL — withholds the whole frame, on
// either side of a control that flows, and a frame too large for one
// publication is dropped whole rather than cut.
func TestCaptureMUDcastStyledRefusesWhatIsNotThePalettes(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	hub := newMockMUDcastHub(t, 0)
	s, _ := pairMUDcastLive(t, hub, 0, policyTestSharing)

	control := func(step string) {
		t.Helper()
		want := screen.KYEL + "CONTROL " + step + screen.KNRM + "\r\n"
		s.captureMUDcastStyled(s.player, MUDcastEventCombat, mudcastStyledText{want})
		if got := waitMUDcastOutput(t, hub); got != want {
			t.Fatalf("control %s: frame = %q, want %q", step, got, want)
		}
	}
	control("before")

	// A palette token inside a line is the stream's own shape (the prompt
	// colours each vital that way) and is published as it stands.
	inside := "a" + screen.KRED + "b" + screen.KNRM + "\r\n"
	s.captureMUDcastStyled(s.player, MUDcastEventCombat, mudcastStyledText{inside})
	if got := waitMUDcastOutput(t, hub); got != inside {
		t.Fatalf("palette tokens inside a line: frame = %q, want %q", got, inside)
	}

	for name, text := range map[string]string{
		"a game colour the palette lacks":   "a\x1b[35mb",
		"a dim colour":                      "\x1b[2;31mx\x1b[0m",
		"a black foreground":                "\x1b[30mx",
		"a bright foreground":               "\x1b[97mx\x1b[0m",
		"intensity":                         "\x1b[1;31mx\x1b[0m",
		"bold alone":                        "\x1b[1mx\x1b[0m",
		"a background":                      "\x1b[44mx\x1b[0m",
		"truecolour":                        "\x1b[38;2;1;2;3mx\x1b[0m",
		"the palette's open, another close": screen.KYEL + "x\x1b[m",
		"a cursor move":                     "\x1b[2Jx",
		"a truncated CSI":                   "x\x1b[31",
		"a CSI cut before its byte":         "x\x1b[",
		"a lone ESC":                        "x\x1b",
		"a title sequence":                  "\x1b]0;pwn\x07x",
		"a title sequence, unterminated":    "\x1b]0;open",
		"a C1 CSI":                          "x\x9b31m",
		"a bell":                            "x\x07",
		"a NUL":                             "x\x00",
		"a DEL":                             "x\x7f",
		"an escape inside a line, after a trusted token": screen.KRED + "x" + screen.KNRM + "\x1b[32;1my\r\n",
	} {
		for _, category := range []string{MUDcastEventCombat, MUDcastEventPrompt, MUDcastEventEquipment} {
			s.captureMUDcastStyled(s.player, category, mudcastStyledText{text + "\r\n"})
		}
		if got, want := mudcastTrustedStreamText(text+"\r\n"), false; got != want {
			t.Errorf("%s: mudcastTrustedStreamText = %v, want false", name, got)
		}
	}
	assertNoMUDcastOutput(t, hub, "styled text outside the palette")
	control("after")

	// Too large for one frame: dropped whole, not cut.
	line := screen.KYEL + strings.Repeat("x", mudcastEventMaxBytes) + screen.KNRM + "\r\n"
	s.captureMUDcastStyled(s.player, MUDcastEventCombat, mudcastStyledText{line})
	assertNoMUDcastOutput(t, hub, "oversized styled text")

	// The plain funnel's own output is always the palette's: the same
	// hostile bytes through captureMUDcastEvent come out sanitized.
	s.captureMUDcastEvent(s.player, MUDcastEventCombat, "\x1b]52;c;ZXhmaWxl\x07\x1b[44mBob\x1b[0m\x07\x9b says hi")
	if got, want := waitMUDcastOutput(t, hub), "Bob says hi\r\n"; got != want {
		t.Fatalf("plain funnel: frame = %q, want %q", got, want)
	}
}

// TestMUDcastTrustedStreamText: the check itself, on the palette's tokens
// and on every sequence the injection suite carries.
func TestMUDcastTrustedStreamText(t *testing.T) {
	for _, token := range []string{"", "plain text", "caf\xe9\ttabbed\r\nnext\nline\r", screen.KNRM, screen.KRED, screen.KGRN, screen.KYEL, screen.KCYN} {
		if !mudcastTrustedStreamText(token) {
			t.Errorf("%q is not trusted stream text", token)
		}
	}
	for _, p := range styleInjectPayloads {
		// The palette's own red and reset are the two payloads that are
		// tokens; everything else in the suite is not.
		trusted := p.in == screen.KRED || p.in == screen.KNRM
		if got := mudcastTrustedStreamText("Before" + p.in + "After\r\n"); got != trusted {
			t.Errorf("%s: styled text carrying %q: trusted = %t, want %t", p.name, p.in, got, trusted)
		}
	}
}

// TestMUDcastLanesPaintWithThePaletteOnly: every token a stream lane can
// paint with is in the palette, and is a reset or a basic foreground colour
// and nothing else, so the check at the capture lane cannot drop a frame a
// lane of this package made, and no lane can reach a viewer with an SGR the
// game's own palette lacks.
func TestMUDcastLanesPaintWithThePaletteOnly(t *testing.T) {
	safe := regexp.MustCompile(`^\x1b\[([0-9;]*)m$`)
	tokens := []string{mudcastInkReset}
	for ink, sgr := range mudcastInkSGR {
		if ink == 0 {
			continue // the array's unused zero slot
		}
		tokens = append(tokens, sgr)
	}
	// The equipment listing's glow words (game.ObjectGlowAnnotationsStyled).
	tokens = append(tokens, screen.KBLU, screen.KYEL, screen.KWHT)
	for _, sgr := range mudcastToneSGR {
		if sgr != "" {
			tokens = append(tokens, sgr)
		}
	}
	if len(tokens) < 10 {
		t.Fatalf("fixture: only %d lane tokens found", len(tokens))
	}
	for _, token := range tokens {
		if !mudcastPalette[token] {
			t.Errorf("a lane paints with %q, which is not in the palette", token)
		}
	}
	for token := range mudcastPalette {
		m := safe.FindStringSubmatch(token)
		if m == nil {
			t.Errorf("palette token %q is not a plain SGR sequence", token)
			continue
		}
		for p := range strings.SplitSeq(m[1], ";") {
			if p != "0" && (len(p) != 2 || p[0] != '3' || p[1] < '0' || p[1] > '7') {
				t.Errorf("palette token %q carries parameter %q: not a reset or basic foreground colour", token, p)
			}
		}
	}

	// What the renderers make of a round with every colour in it.
	rec, seats := presentFightSeats(t)
	attacker, victim := seats[0], seats[1]
	victim.player.SetHP(20)
	combat.DamMessage(24, attacker.player, victim.player, 0)
	combat.ApplySurvivingVictimDefaultArm(attacker.player, victim.player, 1, combat.PosFighting)
	sword := game.NewObjectInstance(&parser.Obj{VNum: 99001, Keywords: "sword", ShortDesc: "a crude sword", ExtraFlags: [4]int{1 << detailFlagGlow}}, -1)
	if err := attacker.player.Equipment.SetSlot(game.SlotWield, sword); err != nil {
		t.Fatal(err)
	}
	for _, s := range seats {
		for _, text := range []string{presentRound(rec, s), mudcastStatsEquipmentStyled(s.player).text} {
			if !mudcastTrustedStreamText(text) {
				t.Errorf("%s: a renderer made text outside the palette: %q", s.playerName, text)
			}
		}
	}
}

// TestMUDcastEquipmentStreamsOnlyPrototypeNames: a worn item is named by its
// prototype, as the carried-items lane names a carried one, and never by a
// name the game rewrote on the instance. Each hazard is made by the game's
// own code and shown on the player's own equipment screen first: the mold
// skill's player-authored name, the name an item takes from its wearer
// (another player's, once looted), the builder's string command, a control
// byte in a prototype, and an item the player cannot see. The equipment
// command is what feeds the lane, and it prints the player the same bytes
// with a live stream as without.
func TestMUDcastEquipmentStreamsOnlyPrototypeNames(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	inventoryPolicyOn(t)
	hub := newMockMUDcastHub(t, 0)
	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	registerInWorld(t, s)
	litInventoryRoom(t, s)
	p := s.player
	world := func(vnum int, short, keywords string, extra int) *game.ObjectInstance {
		return game.NewObjectInstance(&parser.Obj{VNum: vnum, Keywords: keywords, ShortDesc: short, Weight: 1, ExtraFlags: [4]int{extra}}, -1)
	}
	wear := func(slot game.EquipmentSlot, item *game.ObjectInstance, what string) {
		t.Helper()
		if err := p.Equipment.SetSlot(slot, item); err != nil {
			t.Fatalf("wear %s: %v", what, err)
		}
	}

	// The mold skill: another player's own words become the halo's name.
	molder := game.NewPlayer(2, "Molder", 1001)
	molder.Inventory.SetCapacity(18, 0, 18, 10)
	halo := world(2201, "a golden halo", "golden halo", 0)
	if err := molder.Inventory.AddItem(halo); err != nil {
		t.Fatal(err)
	}
	if res := game.DoMold(molder, "halo", "dragon", "MARKER-MOLD a tiny dragon"); !res.Success {
		t.Fatalf("mold: %s", res.MessageToCh)
	}
	wear(game.SlotHead, halo, "halo")
	// The name an item takes from the first player who wore it.
	longsword := world(2202, "a longsword", "longsword", inventoryFixtureTakeName)
	game.NameEquippedObject(game.NewPlayer(3, "MARKER-WEARER", 1001), longsword)
	wear(game.SlotWield, longsword, "longsword")
	// The builder's string command on the live instance.
	club := world(2203, "a wooden club", "club", 0)
	club.SetLiveShortDesc("MARKER-STAFF club")
	wear(game.SlotHold, club, "club")
	// A prototype name with an escape in it.
	ring := world(2204, "a MARKER-ESC\x1b[31m ring", "ring", 0)
	wear(game.SlotFingerR, ring, "ring")
	// An honest item, and one the player cannot see. The boots glow too, on
	// purpose: the stream's one glow is then the seen shield's, and a glow
	// that followed the hidden boots would show as a second one (the glow
	// lane's rule, mudcast_equipment_detail_test.go: glow only after a name
	// the player reads).
	shield := world(2205, "a round shield", "shield", inventoryFixtureGlow)
	wear(game.SlotShield, shield, "shield")
	boots := world(2206, "a MARKER-HIDDEN pair of boots", "boots", inventoryFixtureInvisible|inventoryFixtureGlow)
	wear(game.SlotFeet, boots, "boots")
	// The carried hazards beside the worn ones.
	carryInventoryFixture(t, s.manager.world, p)

	// Reach: the player's own two screens show every hazard the stream must
	// withhold, so a withheld marker below proves something.
	if err := ExecuteCommand(s, "equipment", nil); err != nil {
		t.Fatal(err)
	}
	equipText := playerText(t, s)
	for _, want := range []string{"MARKER-MOLD a tiny dragon", "MARKER-WEARER's longsword", "MARKER-STAFF club", "a round shield", "Something."} {
		if !strings.Contains(equipText, want) {
			t.Fatalf("fixture does not reach the player's equipment screen: %q is missing from\n%s", want, equipText)
		}
	}
	if game.ChCanSeeObj(p, boots) || !strings.Contains(ring.Prototype.ShortDesc, "MARKER-ESC") {
		t.Fatal("fixture: the hidden boots are visible or the ring's prototype lost its marker")
	}
	// The player's own screen shows the shield's glow and, for the boots the
	// player cannot see, the game's bare "Something.".
	for _, want := range []string{"<worn as shield>     a round shield", "<worn on feet>       Something.\r\n"} {
		if !strings.Contains(equipText, want) {
			t.Fatalf("fixture does not reach the player's equipment screen: %q is missing from\n%s", want, equipText)
		}
	}
	if err := ExecuteCommand(s, "inventory", nil); err != nil {
		t.Fatal(err)
	}
	inventoryText := playerText(t, s)
	assertInventoryFixtureReachesPlayer(t, p, inventoryText)

	if status := pairMUDcastSession(t, hub, s, inventoryTestSharing); !strings.Contains(status, `"equipment":true`) {
		t.Fatalf("stream not granted equipment: %s", status)
	}
	discardMUDcastFrames(hub)
	if err := ExecuteCommand(s, "equipment", nil); err != nil {
		t.Fatal(err)
	}
	if after := playerText(t, s); after != equipText {
		t.Fatalf("the player's equipment bytes changed under a live stream\n--- with stream ---\n%s\n--- without ---\n%s", after, equipText)
	}
	// C's WEAR_ order, each label at do_equipment's width. The one glow is
	// the shield's: a seen item keeps the glow show_obj_to_char appends to
	// it, and no other worn item here is both seen and named.
	const listing = "You are using:\r\n" +
		"<worn on finger>     Something.\r\n" +
		"<worn on head>       Something.\r\n" +
		"<worn on feet>       Something.\r\n" +
		"<worn as shield>     a round shield (glowing)\r\n" +
		"<wielded>            Something.\r\n" +
		"<held>               Something.\r\n"
	got, want := waitMUDcastOutput(t, hub), equipmentFrame(listing)
	if got != want {
		t.Fatalf("stream equipment = %q, want %q", got, want)
	}
	assertStreamCarriesNoFixtureMarker(t, got, "equipment")
	for _, marker := range []string{"MARKER-STAFF", "MARKER-ESC", "MARKER-HIDDEN", "invisible)"} {
		if strings.Contains(mudcastSanitize(got), marker) {
			t.Fatalf("the stream's equipment carries %q", marker)
		}
	}
	// A glow describes an item, so it never follows an unnamed one: exactly
	// one reaches the stream here, the seen shield's, and none the hidden
	// glowing boots'.
	if n := strings.Count(mudcastSanitize(got), "(glowing)"); n != 1 {
		t.Fatalf("%d glows on the stream, want the seen shield's alone:\n%s", n, mudcastSanitize(got))
	}

	// The same character's inventory, through its own command, in the same
	// stream: the same rule for a carried item.
	if err := ExecuteCommand(s, "inventory", nil); err != nil {
		t.Fatal(err)
	}
	if after := playerText(t, s); after != inventoryText {
		t.Fatalf("the player's inventory bytes changed under a live stream\n--- with stream ---\n%s\n--- without ---\n%s", after, inventoryText)
	}
	if got := waitMUDcastOutput(t, hub); got != inventoryFixtureFrame {
		t.Fatalf("stream inventory = %q, want %q", got, inventoryFixtureFrame)
	}
	assertNoMUDcastOutput(t, hub, "two commands are two frames")
}

// TestMUDcastEventGate: the gate every event and the stream's own blank line
// ride, asked directly, clause by clause. The funnel holds the mask a second
// time (enqueueMUDcast drops text under map and blackout whatever captured
// it), so an end-to-end offer cannot tell the first check from the second;
// here each clause withholds on its own, with the same session passing
// before, between and after.
func TestMUDcastEventGate(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	hub := newMockMUDcastHub(t, 0)
	s, _ := pairMUDcastLive(t, hub, 0, policyTestSharing)
	closed := func(what string) {
		t.Helper()
		if s.mudcastEventGate(s.player) {
			t.Fatalf("%s: the event gate is open", what)
		}
	}
	open := func(what string) {
		t.Helper()
		if !s.mudcastEventGate(s.player) {
			t.Fatalf("%s: the event gate is closed", what)
		}
	}
	// Nobody's: no session, no player.
	(*Session)(nil).mudcastEventGate(nil)
	if (*Session)(nil).mudcastEventGate(s.player) {
		t.Fatal("a nil session's event gate is open")
	}
	if s.mudcastEventGate(nil) {
		t.Fatal("a nil player's event gate is open")
	}
	// Another body's.
	if s.mudcastEventGate(game.NewPlayer(2, "Foreign", 1001)) {
		t.Fatal("a foreign player's event gate is open")
	}
	// No stream: the same character, on a session that is not broadcasting.
	quiet := newGMCPSession(t)
	t.Cleanup(quiet.closeMUDcast)
	if quiet.mudcastEventGate(quiet.player) {
		t.Fatal("the event gate is open without a stream")
	}
	open("control")

	// Switched into a mobile.
	s.manager.mu.Lock()
	s.isSwitched, s.switchedOriginal = true, s.player
	s.manager.mu.Unlock()
	closed("a switched session")
	s.manager.mu.Lock()
	s.isSwitched, s.switchedOriginal = false, nil
	s.manager.mu.Unlock()
	open("after switching back")

	// The masks, one at a time, each lifted before the next.
	for _, tc := range []struct {
		mode string
		mask string
	}{
		{"map", mudcast.MaskMap},
		{"blackout", mudcast.MaskBlackout},
	} {
		s.HandleGMCP("MUDcast.Mask", `{"mode":"`+tc.mode+`"}`)
		waitUntilMUDcast(t, tc.mode+" mask held", func() bool { return s.mudcastMask() == tc.mask })
		closed("under the " + tc.mode + " mask")
		s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
		waitUntilMUDcast(t, "no mask", func() bool { return s.mudcastMask() == mudcast.MaskNone && !s.mudcast.suppress.Load() })
		open("after the " + tc.mode + " mask")
	}

	// A private room.
	if !s.manager.world.SetRoomFlagBit(1002, bits.TrailingZeros64(game.RoomPrivate)) {
		t.Fatal("setup: room 1002 could not be flagged private")
	}
	s.player.SetRoom(1002)
	closed("in a private room")
	s.player.SetRoom(1001)
	open("after leaving the private room")

	// The gate itself publishes nothing.
	assertNoMUDcastOutput(t, hub, "the event gate asked")
}

// TestMUDcastRoundBreakRidesTheGate: the stream's own blank line is offered
// through the same gate as every event, asked directly. In production it is
// only ever offered after a flush the stream already published, so the combat
// line's own refusal always precedes it and an end-to-end offer cannot show
// its gate working; a helper that could be called with the stream's framing
// from anywhere is held on its own.
func TestMUDcastRoundBreakRidesTheGate(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	hub := newMockMUDcastHub(t, 0)
	s, _ := pairMUDcastLive(t, hub, 0, `{"sharing":{"combat":true}}`)
	withheld := func(what string) {
		t.Helper()
		s.captureMUDcastRoundBreak(s.player, true)
		assertNoMUDcastOutput(t, hub, what)
	}
	// A compact player's flush was not framed: nothing is offered, ever.
	s.captureMUDcastRoundBreak(s.player, false)
	(*Session)(nil).captureMUDcastRoundBreak(s.player, true)
	s.captureMUDcastRoundBreak(nil, true)
	assertNoMUDcastOutput(t, hub, "no frame, no session, no player")
	// Another body's flush.
	s.captureMUDcastRoundBreak(game.NewPlayer(2, "Foreign", 1001), true)
	assertNoMUDcastOutput(t, hub, "another body")

	// Control: the game framed this flush, and every gate is open.
	s.captureMUDcastRoundBreak(s.player, true)
	if got := waitMUDcastOutput(t, hub); got != mudcastRoundBreak {
		t.Fatalf("control: frame = %q, want the game's blank line alone", got)
	}

	if !s.manager.world.SetRoomFlagBit(1002, bits.TrailingZeros64(game.RoomPrivate)) {
		t.Fatal("setup: room 1002 could not be flagged private")
	}
	s.player.SetRoom(1002)
	withheld("the blank line in a private room")
	s.player.SetRoom(1001)

	s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
	waitUntilMUDcast(t, "map mask confirmed", func() bool { return s.mudcastMask() == mudcast.MaskMap && !s.mudcast.suppress.Load() })
	// Under the masks the funnel would drop this line too (enqueueMUDcast),
	// so these two cases hold whichever layer is asked; the gate's own mask
	// clauses are held by TestMUDcastEventGate. They stay as the end-to-end
	// statement that no blank line arrives under a mask.
	withheld("the blank line under the map mask")
	s.HandleGMCP("MUDcast.Mask", `{"mode":"blackout"}`)
	waitUntilMUDcast(t, "blackout confirmed", func() bool { return s.mudcastMask() == mudcast.MaskBlackout })
	withheld("the blank line under blackout")
	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	waitUntilMUDcast(t, "no mask confirmed", func() bool { return s.mudcastMask() == mudcast.MaskNone && !s.mudcast.suppress.Load() })

	s.manager.mu.Lock()
	s.isSwitched, s.switchedOriginal = true, s.player
	s.manager.mu.Unlock()
	withheld("the blank line of a switched session")
	s.manager.mu.Lock()
	s.isSwitched, s.switchedOriginal = false, nil
	s.manager.mu.Unlock()

	s.handleMUDcastStop()
	waitUntilMUDcast(t, "stream stopped", func() bool { return !s.mudcast.active.Load() })
	withheld("the blank line after the stream stopped")

	// A line the game framed arms no prompt of its own, and two offers are
	// two lines: the helper adds nothing and merges nothing.
	s2, _ := pairMUDcastLive(t, hub, 0, `{"sharing":{"combat":true}}`)
	s2.captureMUDcastRoundBreak(s2.player, true)
	s2.captureMUDcastRoundBreak(s2.player, true)
	for range 2 {
		if got := waitMUDcastOutput(t, hub); got != mudcastRoundBreak {
			t.Fatalf("blank line = %q, want %q", got, mudcastRoundBreak)
		}
	}
	s2.notePlayerOutput()
	s2.sendPromptNow()
	drainQueued(t, s2)
	assertNoMUDcastOutput(t, hub, "a flush of private text after a blank line")
}

// TestMUDcastPromptNeverFromAnEditorsFlush: while an editor owns the input
// (a CON_* editor's flush, and do_string's, which stays in CON_PLAYING), a
// prompt pass never offers the stream a prompt or its blank line, even after
// a flush that carried stream text; and that pass consumes the stream's
// trigger, so the editor's buffered text is not framed once the editor
// closes either. The player's own "] " prompt is the player's, as ever.
func TestMUDcastPromptNeverFromAnEditorsFlush(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	for _, tc := range []struct {
		name        string
		playing     bool
		sharePrompt bool
	}{
		{"CON_ editor, prompt shared", false, true},
		{"do_string editor, prompt shared", true, true},
		{"CON_ editor, prompt withheld", false, false},
		{"do_string editor, prompt withheld", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub := newMockMUDcastHub(t, 0)
			s, _ := pairMUDcastLive(t, hub, 0, fmt.Sprintf(`{"sharing":{"combat":true,"prompt":%t}}`, tc.sharePrompt))
			o := gmcpObserver{m: s.manager}
			o.CombatLine(s.player, game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatToneOutgoing, Text: "You hit the rat.\r\n"})
			if got, want := waitMUDcastOutput(t, hub), screen.KYEL+"You hit the rat."+screen.KNRM+"\r\n"; got != want {
				t.Fatalf("combat line = %q, want %q", got, want)
			}

			// The editor's own prompt pass, for the flush that carried the
			// round: the player gets the editor's prompt.
			s.textEdit = &textEditState{playingEditor: tc.playing}
			s.notePlayerOutput()
			s.sendPromptNow()
			// do_string's editor stays in CON_PLAYING, so its flush is framed
			// like any other (prompt_frame_test.go); a CON_* editor's is not.
			wantPrompt := "] "
			if tc.playing {
				wantPrompt = "\r\n] "
			}
			if wire := captureWire(s); wire != wantPrompt {
				t.Fatalf("fixture: the player's editor prompt = %q, want %q", wire, wantPrompt)
			}
			assertNoMUDcastOutput(t, hub, "an editor's prompt pass")

			// Still in the editor, another flush of private text: nothing.
			s.Send("Someone tells you, 'secret'\r\n")
			s.notePlayerOutput()
			s.sendPromptNow()
			captureWire(s)
			assertNoMUDcastOutput(t, hub, "a private flush inside the editor")

			// The editor closes. The pass that consumed the round's trigger
			// was the editor's, so the round is never framed or prompted
			// afterwards; a later round is, as before.
			s.textEdit = nil
			s.notePlayerOutput()
			s.sendPromptNow()
			captureWire(s)
			assertNoMUDcastOutput(t, hub, "the first flush after the editor")
			o.CombatLine(s.player, game.CombatNarration{Kind: game.CombatNarrationDamage, Tone: combat.CombatToneIncoming, Text: "The rat hits you.\r\n"})
			if got, want := waitMUDcastOutput(t, hub), screen.KRED+"The rat hits you."+screen.KNRM+"\r\n"; got != want {
				t.Fatalf("combat line after the editor = %q, want %q", got, want)
			}
			s.notePlayerOutput()
			s.sendPromptNow()
			drainQueued(t, s)
			want := mudcastRoundBreak
			if tc.sharePrompt {
				want = mudcastStatsPromptStyled(s.player, true).text
			}
			if got := waitMUDcastOutput(t, hub); got != want {
				t.Fatalf("frame after the editor = %q, want %q", got, want)
			}
		})
	}
}
