package session

// typed_spacing_test.go — PF-193 cover: typed spacing must survive from
// the raw argument text into the printed handlers (C prints arguments
// verbatim). These assert the *Text forms carry runs/trailing spaces the
// old Join forms couldn't; the corpus proof is typed-space-depth (census).

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/game"
)

// spacingPair builds an actor/victim pair with speaking stats and the
// channels' minimum level (INT/WIS like dollarPair, level like it too).
func spacingPair(t *testing.T, actorName, peerName string) (*Session, *Session) {
	t.Helper()
	m := makeTestManager(t)
	actor := makeCommandTestSession(t, m, actorName, 1, 1001)
	peer := makeCommandTestSession(t, m, peerName, 1, 1001)
	for _, s := range []*Session{actor, peer} {
		s.player.SetLevel(5)
		s.player.Stats.Int = 10
		s.player.Stats.Wis = 10
		s.player.CopyBaseAttributes()
		registerInWorld(t, s)
	}
	return actor, peer
}

func TestCmdSayTextPreservesInteriorAndTrailing(t *testing.T) {
	actor, _ := spacingPair(t, "Actor", "Peer")

	if err := cmdSayText(actor, "hi     there"); err != nil {
		t.Fatalf("cmdSayText: %v", err)
	}
	if got, want := readSessionText(t, actor), "You say 'hi     there'\r\n"; got != want {
		t.Errorf("say text = %q, want %q", got, want)
	}
}

func TestCmdSayTextKeepsTrailingSpace(t *testing.T) {
	actor, _ := spacingPair(t, "Actor", "Peer")

	if err := cmdSayText(actor, "tail   "); err != nil {
		t.Fatalf("cmdSayText: %v", err)
	}
	if got, want := readSessionText(t, actor), "You say 'tail   '\r\n"; got != want {
		t.Errorf("say text = %q, want %q", got, want)
	}
}

func TestCmdTellTextPreservesMessageSpacing(t *testing.T) {
	actor, peer := spacingPair(t, "Actor", "Peer")

	if err := cmdTellText(actor, "Peer quiet     words"); err != nil {
		t.Fatalf("cmdTellText: %v", err)
	}
	if got := readMsgText(t, peer); !strings.Contains(got, "'quiet     words'") {
		t.Errorf("tell text = %q, want the runs preserved", got)
	}
}

func TestCmdReplyTextPreservesTrailing(t *testing.T) {
	actor, peer := spacingPair(t, "Actor", "Peer")
	// A tell so the actor has someone to reply to.
	if err := cmdTell(peer, []string{"Actor", "hello"}); err != nil {
		t.Fatalf("cmdTell: %v", err)
	}
	if got := readMsgText(t, peer); !strings.Contains(got, "'hello'") {
		t.Fatalf("peer tell echo = %q", got)
	}

	if err := cmdReplyText(actor, "thanks     a lot  "); err != nil {
		t.Fatalf("cmdReplyText: %v", err)
	}
	if got := readMsgText(t, peer); !strings.Contains(got, "'thanks     a lot  '") {
		t.Errorf("reply text = %q, want the runs/trailing preserved", got)
	}
}

func TestCmdChannelTextPreservesGossipRuns(t *testing.T) {
	actor, peer := spacingPair(t, "Actor", "Peer")

	if err := cmdChannelText(actor, "one  two   three", "gossip"); err != nil {
		t.Fatalf("cmdChannelText: %v", err)
	}
	if got := readMsgText(t, peer); !strings.Contains(got, "Actor gossips, 'one  two   three'") {
		t.Errorf("gossip text = %q, want the runs preserved", got)
	}
}

func TestCmdEmoteTextPreservesRuns(t *testing.T) {
	actor, _ := spacingPair(t, "Actor", "Peer")

	if err := cmdEmoteText(actor, "waves     slowly   "); err != nil {
		t.Fatalf("cmdEmoteText: %v", err)
	}
	if got := readSessionText(t, actor); !strings.Contains(got, "Actor waves     slowly  ") {
		t.Errorf("emote text = %q, want the runs preserved", got)
	}
}

func TestCmdWhisperTextPreservesMessageRuns(t *testing.T) {
	actor, victim := spacingPair(t, "Actor", "Victim")

	if err := cmdWhisperText(actor, "Victim quiet     words"); err != nil {
		t.Fatalf("cmdWhisperText: %v", err)
	}
	if got := readMsgText(t, victim); !strings.Contains(got, "'quiet     words'") {
		t.Errorf("whisper text = %q, want the runs preserved", got)
	}
}

func TestCmdAskTextPreservesMessageRuns(t *testing.T) {
	actor, victim := spacingPair(t, "Actor", "Victim")

	if err := cmdAskText(actor, "Victim are you     there?"); err != nil {
		t.Fatalf("cmdAskText: %v", err)
	}
	if got := readMsgText(t, victim); !strings.Contains(got, "'are you     there?'") {
		t.Errorf("ask text = %q, want the runs preserved", got)
	}
}

func TestCmdThinkTextPreservesInterior(t *testing.T) {
	actor, _ := spacingPair(t, "Actor", "Peer")

	if err := cmdThinkText(actor, "hmm     hm"); err != nil {
		t.Fatalf("cmdThinkText: %v", err)
	}
	if got := readSessionText(t, actor); !strings.Contains(got, "hmm     hm") {
		t.Errorf("think text = %q, want the runs preserved", got)
	}
}

func TestCmdEchoTextPreservesTrailing(t *testing.T) {
	actor, _ := spacingPair(t, "Actor", "Peer")

	if err := cmdEchoText(actor, "loud     noise   "); err != nil {
		t.Fatalf("cmdEchoText: %v", err)
	}
	// Echo capitalizes the opening; runs/trailing are preserved.
	if got := readSessionText(t, actor); !strings.Contains(got, "oud     noise   ") {
		t.Errorf("echo text = %q, want the runs/trailing preserved", got)
	}
}

func TestCmdTitleTextStoresTrailingSpace(t *testing.T) {
	actor, _ := spacingPair(t, "Actor", "Peer")

	if err := cmdTitleText(actor, "The   Wanderer  "); err != nil {
		t.Fatalf("cmdTitleText: %v", err)
	}
	if got, want := actor.player.Title, "The   Wanderer  "; got != want {
		t.Errorf("stored title = %q, want %q", got, want)
	}
}

func TestCmdAliasReplayPreservesReplacementRuns(t *testing.T) {
	actor, _ := spacingPair(t, "Actor", "Peer")
	actor.player.Aliases = []game.Alias{{
		Alias:       "w1",
		Replacement: " say grounded  here  ",
		Type:        game.AliasSimple,
	}}

	// The alias must re-dispatch `say` with the replacement text as typed.
	if err := executeCommandRaw(actor, "w1", nil, true, ""); err != nil {
		t.Fatalf("executeCommandRaw: %v", err)
	}
	if got := readSessionText(t, actor); !strings.Contains(got, "'grounded  here  '") {
		t.Errorf("alias replay = %q, want the replacement's spacing preserved", got)
	}
}

func TestCmdCTellTextPreservesMessageSpacing(t *testing.T) {
	// Same clan gating as TestClanTellOnlyBroadcastsToConPlayingDescriptors
	// but over the raw text path: execCTell prints the remainder verbatim.
	f := newConPlayingFixture(t)
	f.actor.player.SetLevel(10)
	for _, s := range []*Session{f.actor, f.playing, f.mailing, f.noteWrite} {
		s.player.ClanID, s.player.ClanRank = 1, 1
	}
	if err := cmdCTellText(f.actor, "proof    trailing   "); err != nil {
		t.Fatalf("cmdCTellText: %v", err)
	}
	if got, want := drainSessionText(t, f.actor), []string{"You tell your clan, 'proof    trailing   '\r\n"}; !equalStrings(got, want) {
		t.Fatalf("actor ctell bytes = %q, want %q", got, want)
	}
}

func TestCmdAliasTextStoresReplacementSpacing(t *testing.T) {
	actor, _ := spacingPair(t, "Actor", "Peer")
	actor.player.Aliases = nil

	if err := cmdAliasText(actor, "w1 say welcome  back  "); err != nil {
		t.Fatalf("cmdAliasText: %v", err)
	}
	found := false
	for _, a := range actor.player.Aliases {
		if a.Alias == "w1" {
			found = true
			// The replacement keeps its interior runs and trailing spaces.
			if !strings.Contains(a.Replacement, "welcome  back  ") {
				t.Errorf("alias replacement = %q, want runs/trailing preserved", a.Replacement)
			}
		}
	}
	if !found {
		t.Fatal("alias w1 not stored")
	}
	// The list shows the stored replacement byte-exact (drain any earlier
	// sends first so the channel starts at the list output; the list is
	// emitted line by line, so read both unit sends).
	_ = readMsgText(t, actor)
	if err := cmdAliasList(actor); err != nil {
		t.Fatalf("cmdAliasList: %v", err)
	}
	got := readMsgText(t, actor)
	if got != "Currently defined aliases:\r\n" {
		t.Fatalf("alias list head = %q", got)
	}
	if got := readMsgText(t, actor); !strings.Contains(got, "welcome  back  ") {
		t.Errorf("alias list = %q, want the stored spacing", got)
	}
}

// A session switched into a mobile speaks as the mobile: C's $n is the
// switched body ch (do_say act(buf, ..., ch, ..., TO_ROOM), src/act.comm.c:801;
// perform_tell, :876-878). The raw-text lanes speak as s.player, so they must
// not run for a switched body (full census on 977f54361: 15 switched-body
// scenarios printed the immortal's name).
func TestSwitchedBodySayAndTellSpeakAsTheMobile(t *testing.T) {
	m := makeTestManagerWithMobs(t)
	actor := makeCommandTestSession(t, m, "Switcher", 34, 1001)
	peer := makeCommandTestSession(t, m, "Peer", 5, 1001)
	for _, s := range []*Session{actor, peer} {
		s.player.Stats.Int = 10
		s.player.Stats.Wis = 10
		s.player.CopyBaseAttributes()
		registerInWorld(t, s)
	}
	rat := registerMob(t, m, 2004, 1001)
	rat.Intel, rat.Wis = 10, 10 // past do_say's too-stupid gate (act.comm.c:766-771)
	rat.CopyBaseAttributes()
	actor.isSwitched, actor.switchedMob, actor.switchedOriginal = true, rat, actor.player
	var heard strings.Builder
	m.world.MessageSink = func(_ string, message []byte) { heard.Write(message) }

	for _, tc := range []struct{ cmd, raw, want string }{
		{"say", "hello  there", "A rat says, 'hello  there'"},
		{"tell", "Peer quiet  words", "A rat tells you, 'quiet  words'"},
	} {
		if err := executeCommandRaw(actor, tc.cmd, strings.Fields(tc.raw), false, tc.raw); err != nil {
			t.Fatalf("%s: %v", tc.cmd, err)
		}
		got := heard.String() + strings.Join(drainSessionText(t, peer), "")
		heard.Reset()
		if strings.Contains(got, "Switcher") || !strings.Contains(got, tc.want) {
			t.Errorf("%s from a switched rat reached the peer as %q, want %q", tc.cmd, got, tc.want)
		}
	}
}
