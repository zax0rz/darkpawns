package session

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
)

// Typed speech sources for the MUDcast stream (mudcast_speech.go): the
// broadcaster's own say and the stock socials the broadcaster performs reach
// the policy gate as the line the game sent the broadcaster; nothing any
// other character says or does, and no private or freeform communication,
// ever does. The gate is replaced by a recorder so these tests pin the
// source, not the policy.

type speechCapture struct {
	player   *game.Player
	category string
	text     string
}

func recordMUDcastSpeech(t *testing.T) *[]speechCapture {
	t.Helper()
	var got []speechCapture
	prev := mudcastSpeechGate
	mudcastSpeechGate = func(s *Session, player *game.Player, category, text string) {
		got = append(got, speechCapture{player: player, category: category, text: text})
	}
	t.Cleanup(func() { mudcastSpeechGate = prev })
	return &got
}

func assertNoSpeech(t *testing.T, got *[]speechCapture, what string) {
	t.Helper()
	if len(*got) != 0 {
		t.Fatalf("%s: %d speech line(s) offered to the stream, want none: %+v", what, len(*got), *got)
	}
}

// speechShown drains the text queued for s. The handlers under test run
// synchronously, so everything they sent is already queued.
func speechShown(t *testing.T, s *Session) string {
	t.Helper()
	var b strings.Builder
	for {
		select {
		case msg := <-s.send:
			var sm ServerMessage
			if err := json.Unmarshal(msg, &sm); err != nil {
				t.Fatalf("queued message: %v", err)
			}
			data, err := json.Marshal(sm.Data)
			if err != nil {
				t.Fatalf("queued message data: %v", err)
			}
			switch sm.Type {
			case MsgText:
				var td TextData
				_ = json.Unmarshal(data, &td)
				b.WriteString(td.Text)
			case MsgEvent:
				var ed EventData
				_ = json.Unmarshal(data, &ed)
				if ed.Type == "text" || ed.Type == "raw" {
					b.WriteString(ed.Text)
				}
			default:
				// Control frames carry no text.
			}
		default:
			return b.String()
		}
	}
}

// speechSession is a player in room 1001 who can stand and speak (a fresh
// test player has no intelligence or wisdom, and do_say refuses them). With
// live set the session's stream is marked live with no hub, so a source
// that ran can be seen at the gate and nothing leaves the process.
func speechSession(t *testing.T, m *Manager, name string, live bool) *Session {
	t.Helper()
	s := makeTestSession(t, m, name, 1001, true)
	registerInWorld(t, s)
	s.player.SetPosition(combat.PosStanding)
	s.player.SetStat("INT", 11)
	s.player.SetStat("WIS", 11)
	s.player.CopyBaseAttributes()
	if live {
		s.mudcast.active.Store(true)
	}
	return s
}

func liveSpeechSession(t *testing.T, m *Manager, name string) *Session {
	t.Helper()
	return speechSession(t, m, name, true)
}

// The broadcaster's own say reaches the gate as exactly the line the game
// sent the broadcaster, for each of do_say's four verbs. A typed $ is
// compared through the game's own $$ collapse rather than restated.
func TestMUDcastSpeechOwnSayIsTheDeliveredLine(t *testing.T) {
	m := makeTestManager(t)
	s := liveSpeechSession(t, m, "Walker")
	got := recordMUDcastSpeech(t)

	for _, tc := range []struct{ said, want string }{
		{"hello there", "You say 'hello there'\r\n"},
		{"watch out!", "You exclaim 'watch out!'\r\n"},
		{"where to?", "You ask 'where to?'\r\n"},
		{"it is fine.", "You state 'it is fine.'\r\n"},
		{"it costs $5", "You say 'it costs $5'\r\n"},
	} {
		if err := cmdSayText(s, tc.said); err != nil {
			t.Fatalf("cmdSayText(%q): %v", tc.said, err)
		}
		if delivered := speechShown(t, s); delivered != tc.want {
			t.Fatalf("player was sent %q, want %q", delivered, tc.want)
		}
		if len(*got) != 1 {
			t.Fatalf("say %q: %d lines offered, want 1: %+v", tc.said, len(*got), *got)
		}
		if got := (*got)[0]; got.player != s.player || got.category != mudcastCategorySaySelf || got.text != tc.want {
			t.Fatalf("say %q offered %+v, want {%s %s %q}", tc.said, got, "owner", mudcastCategorySaySelf, tc.want)
		}
		*got = nil
	}
}

// PRF_NOREPEAT keeps the echo off the broadcaster's own screen; the room
// still hears the say, so the stream still gets the broadcaster's line.
func TestMUDcastSpeechOwnSayWithNoRepeat(t *testing.T) {
	m := makeTestManager(t)
	s := liveSpeechSession(t, m, "Walker")
	s.player.Flags |= 1 << uint(game.PrfNoRepeat)
	got := recordMUDcastSpeech(t)

	if err := cmdSayText(s, "quiet echo"); err != nil {
		t.Fatalf("cmdSayText: %v", err)
	}
	if delivered := speechShown(t, s); delivered != "Ok.\n\r" {
		t.Fatalf("player was sent %q, want C's %q", delivered, "Ok.\n\r")
	}
	if len(*got) != 1 || (*got)[0].text != "You say 'quiet echo'\r\n" {
		t.Fatalf("offered %+v, want the spoken line once", *got)
	}
}

// A say the game refuses was never spoken, so nothing is offered: the mute
// and empty-argument refusals are do_say's own and print before any speech.
func TestMUDcastSpeechRefusedSayIsNotOffered(t *testing.T) {
	m := makeTestManager(t)
	got := recordMUDcastSpeech(t)

	s := liveSpeechSession(t, m, "Walker")
	if err := cmdSayText(s, "   "); err != nil {
		t.Fatalf("cmdSayText: %v", err)
	}
	if delivered := speechShown(t, s); delivered != "Yes, but WHAT do you want to say?\r\n" {
		t.Fatalf("empty say: player was sent %q", delivered)
	}

	muted := liveSpeechSession(t, m, "Mute")
	muted.player.Flags |= 1 << uint(game.PlrNoshout)
	if err := cmdSayText(muted, "let me out"); err != nil {
		t.Fatalf("cmdSayText: %v", err)
	}
	if delivered := speechShown(t, muted); delivered != "You cannot speak!\r\n" {
		t.Fatalf("muted say: player was sent %q", delivered)
	}
	assertNoSpeech(t, got, "refused says")
}

// Stock socials the broadcaster performs are offered as the actor's own line:
// no argument, a target, and the self-targeted form do_action sends with
// SendMessage rather than act(). A social that performed nothing — absent
// target, target not in a position for it, muted actor — offers nothing.
func TestMUDcastSpeechOwnStockSocials(t *testing.T) {
	m := makeTestManager(t)
	s := liveSpeechSession(t, m, "Walker")
	other := speechSession(t, m, "Other", false)
	got := recordMUDcastSpeech(t)
	speechShown(t, other)

	for _, tc := range []struct{ social, arg, want string }{
		{"grin", "", "You grin evilly.\r\n"},
		{"grin", "Other", "You grin at him.\r\n"},
		{"grin", "self", "You sit back with a smug grin.\r\n"},
	} {
		game.DoAction(m.world, s.player, tc.social, tc.arg)
		if delivered := speechShown(t, s); delivered != tc.want {
			t.Fatalf("%s %q: player was sent %q, want %q", tc.social, tc.arg, delivered, tc.want)
		}
		if len(*got) != 1 || (*got)[0].category != mudcastCategorySocials || (*got)[0].text != tc.want || (*got)[0].player != s.player {
			t.Fatalf("%s %q offered %+v, want one %s line %q", tc.social, tc.arg, *got, mudcastCategorySocials, tc.want)
		}
		*got = nil
	}
	speechShown(t, other)

	// Nothing performed: the target is not in the room; the target is not in a
	// position for the social; or the actor is muted.
	game.DoAction(m.world, s.player, "grin", "Nobody")
	if delivered := speechShown(t, s); delivered != "Grin at whom?\r\n" {
		t.Fatalf("absent target: player was sent %q", delivered)
	}
	other.player.SetPosition(combat.PosSleeping)
	game.DoAction(m.world, s.player, "hug", "Other")
	other.player.SetPosition(combat.PosStanding)
	if delivered := speechShown(t, s); delivered != "Other is not in a proper position for that.\r\n" {
		t.Fatalf("sleeping target: player was sent %q", delivered)
	}
	s.player.Flags |= 1 << uint(game.PlrNoshout)
	game.DoAction(m.world, s.player, "grin", "")
	s.player.Flags &^= 1 << uint(game.PlrNoshout)
	if delivered := speechShown(t, s); delivered != "You cannot perform emotes!\r\n" {
		t.Fatalf("muted actor: player was sent %q", delivered)
	}
	speechShown(t, other)
	assertNoSpeech(t, got, "socials that performed nothing")
}

// Another player's say and stock socials reach the broadcaster as room lines
// and stop there: say_other has no source. The test first proves each line
// was delivered to the broadcaster, so it can fail if a lane is ever added
// without a speaker's permission behind it.
func TestMUDcastSpeechOtherPlayersAreNeverForwarded(t *testing.T) {
	m := makeTestManager(t)
	owner := liveSpeechSession(t, m, "Walker")
	// The other player also has a live stream: their own lines are theirs to
	// carry, and must not be offered to the broadcaster's session.
	other := liveSpeechSession(t, m, "Other")
	got := recordMUDcastSpeech(t)

	marker := "zqmarker"
	if err := cmdSayText(other, marker+" one"); err != nil {
		t.Fatalf("cmdSayText: %v", err)
	}
	game.DoAction(m.world, other.player, "grin", "")
	game.DoAction(m.world, other.player, "grin", "Walker")
	room := speechShown(t, owner)
	for _, want := range []string{"Other says, '" + marker + " one'\r\n", "Other grins evilly.\r\n", "Other grins at you.\r\n"} {
		if !strings.Contains(room, want) {
			t.Fatalf("broadcaster was not shown %q; room text: %q", want, room)
		}
	}
	if speechShown(t, other) == "" {
		t.Fatal("the other player was shown nothing; the say and socials did not run")
	}

	// Only the other player's own say and socials were offered, each to their
	// own session, and none carry the broadcaster as the player.
	for _, c := range *got {
		if c.player != other.player {
			t.Fatalf("a line of another player's reached the broadcaster: %+v", c)
		}
	}
	if len(*got) != 3 {
		t.Fatalf("other player's own lines offered: %d, want 3 (one say, two socials)", len(*got))
	}
}

// Private and freeform communication of the broadcaster's own is shown to its
// audience and never offered: tells, replies, whispers, asks, freeform emote
// and thought. Each is shown to fail first, so the test can fail.
func TestMUDcastSpeechPrivateAndFreeformNeverForwarded(t *testing.T) {
	m := makeTestManager(t)
	owner := liveSpeechSession(t, m, "Walker")
	other := speechSession(t, m, "Other", false)
	got := recordMUDcastSpeech(t)
	const marker = "zqsecret"

	steps := []struct {
		name string
		do   func() error
		seen func() (actor, other string)
	}{
		{
			"tell", func() error { return cmdTellText(owner, "Other "+marker) },
			func() (string, string) { return speechShown(t, owner), speechShown(t, other) },
		},
		{
			"reply", func() error { return cmdReplyText(other, marker) },
			func() (string, string) { return speechShown(t, other), speechShown(t, owner) },
		},
		{
			"whisper", func() error { return cmdWhisperText(owner, "Other "+marker) },
			func() (string, string) { return speechShown(t, owner), speechShown(t, other) },
		},
		{
			"ask", func() error { return cmdAskText(owner, "Other "+marker) },
			func() (string, string) { return speechShown(t, owner), speechShown(t, other) },
		},
		{
			"emote", func() error { return cmdEmoteText(owner, marker) },
			func() (string, string) { return speechShown(t, owner), speechShown(t, other) },
		},
		{
			"think", func() error { return cmdThinkText(owner, marker) },
			func() (string, string) { return speechShown(t, owner), speechShown(t, other) },
		},
	}
	for _, step := range steps {
		if err := step.do(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		actor, listener := step.seen()
		if !strings.Contains(actor+listener, marker) {
			t.Fatalf("%s: neither player was shown %q (actor %q, listener %q)", step.name, marker, actor, listener)
		}
		assertNoSpeech(t, got, step.name)
	}
}

// The public channels the broadcaster speaks on have no source either.
func TestMUDcastSpeechChannelsNeverForwarded(t *testing.T) {
	m := makeTestManager(t)
	owner := liveSpeechSession(t, m, "Walker")
	owner.player.Level = 3                         // gossip and auction open at level 2
	owner.player.Flags |= 1 << uint(game.PrfQuest) // and qsay needs the quest flag
	other := speechSession(t, m, "Other", false)
	got := recordMUDcastSpeech(t)
	const marker = "zqchannel"

	for _, step := range []struct {
		name string
		do   func() error
	}{
		{"gossip", func() error { return cmdChannelText(owner, marker, "gossip") }},
		{"shout", func() error { return cmdChannelText(owner, marker, "shout") }},
		{"auction", func() error { return cmdChannelText(owner, marker, "auction") }},
		{"qsay", func() error { return cmdQsayText(owner, marker) }},
		{"race-say", func() error { return cmdRaceSayText(owner, marker) }},
	} {
		if err := step.do(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		shown := speechShown(t, owner) + speechShown(t, other)
		if !strings.Contains(shown, marker) {
			t.Fatalf("%s: the channel line carrying %q was not shown (got %q); the step proves nothing", step.name, marker, shown)
		}
		assertNoSpeech(t, got, step.name)
	}
}

// Speech stops at the source under map and blackout, for a switched
// descriptor, and when the line is not the played character's.
func TestMUDcastSpeechSourceFailsClosed(t *testing.T) {
	m := makeTestManager(t)
	s := liveSpeechSession(t, m, "Walker")
	other := speechSession(t, m, "Other", false)
	got := recordMUDcastSpeech(t)
	const line = "You say 'still here'\r\n"

	for _, mask := range []string{mudcast.MaskNone, mudcast.MaskMap, mudcast.MaskBlackout, mudcast.MaskNone} {
		s.mudcast.mu.Lock()
		s.mudcast.mask = mask
		s.mudcast.mu.Unlock()
		s.captureMUDcastSpeech(s.player, mudcastCategorySaySelf, line)
		want := 1
		if mask != mudcast.MaskNone {
			want = 0
		}
		if len(*got) != want {
			t.Fatalf("mask %q: %d lines offered, want %d", mask, len(*got), want)
		}
		*got = nil
	}

	// Another character's line offered under the broadcaster's session.
	s.captureMUDcastSpeech(other.player, mudcastCategorySaySelf, line)
	// A category this source does not produce.
	s.captureMUDcastSpeech(s.player, "say_other", line)
	s.captureMUDcastSpeech(s.player, "channels", line)
	// A switched descriptor drives a mobile; its speech is not the owner's.
	m.mu.Lock()
	s.isSwitched = true
	m.mu.Unlock()
	s.captureMUDcastSpeech(s.player, mudcastCategorySaySelf, line)
	m.mu.Lock()
	s.isSwitched = false
	m.mu.Unlock()
	// No stream, no source.
	s.mudcast.active.Store(false)
	s.captureMUDcastSpeech(s.player, mudcastCategorySaySelf, line)
	assertNoSpeech(t, got, "closed source states")
}

// An author can put any byte in a say; the stream gets the line without
// anything a terminal can act on.
func TestMUDcastSpeechTextSanitizes(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"You say 'plain'\r\n", "You say 'plain'\r\n"},
		{"  You say '\x1b]0;pwn\x07title'\r\n", "You say 'title'\r\n"},
		{"You say '\x1b[31mred\x1b[0m'\r\n", "You say 'red'\r\n"},
		{"You say 'a\x07b\x00c\x7fd\x9fe'\r\n", "You say 'abcde'\r\n"},
		{"You say 'one\ntwo'\r\n", "You say 'one\r\ntwo'\r\n"},
		{" \r\n", ""},
		{"\x1b", ""},
	} {
		if got := mudcastSpeechText(tc.in); got != tc.want {
			t.Errorf("mudcastSpeechText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// End to end, through the live policy gate: the
// broadcaster's own say and stock social leave on the stream as one output
// frame each, and another player's say leaves nothing.
func TestMUDcastSpeechOwnLinesReachTheStream(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("MUDcast.Pair", `{"sharing":{"say":"mine","socials":true}}`)
	waitForGMCP(t, s, "MUDcast.PairCode")
	waitForGMCP(t, s, "MUDcast.Status")
	drainQueued(t, s)
	if err := s.manager.world.AddPlayer(s.player); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}
	s.player.SetPosition(combat.PosStanding)
	s.player.SetStat("INT", 11)
	s.player.SetStat("WIS", 11)
	s.player.CopyBaseAttributes()
	other := speechSession(t, s.manager, "Other", false)

	if err := cmdSayText(s, "streamed words"); err != nil {
		t.Fatalf("cmdSayText: %v", err)
	}
	game.DoAction(s.manager.world, s.player, "grin", "")
	drainQueued(t, s)

	for _, want := range []string{"You say 'streamed words'\r\n", "You grin evilly.\r\n"} {
		f := hub.waitFrame(t)
		if f.Code != mudcast.CodeOutput {
			t.Fatalf("frame code = %q, want %q", f.Code, mudcast.CodeOutput)
		}
		var text string
		if err := json.Unmarshal(f.Data, &text); err != nil {
			t.Fatalf("decode output frame: %v", err)
		}
		// Byte for byte what the game sends its player: do_say and
		// do_action paint nothing, so neither does the stream.
		if text != want {
			t.Fatalf("stream text = %q, want %q", text, want)
		}
	}

	// Another player's say is shown to the broadcaster and goes no further.
	if err := cmdSayText(other, "zqmarker not mine"); err != nil {
		t.Fatalf("cmdSayText: %v", err)
	}
	// The game may hide the name in darkness. Require the exact spoken
	// message in either case before checking it never reached the hub.
	if room := speechShown(t, s); !strings.Contains(room, "says, 'zqmarker not mine'") {
		t.Fatalf("broadcaster was not shown the other player's say: %q", room)
	}
	assertNoMUDcastFrame(t, hub, 200*time.Millisecond)
}
