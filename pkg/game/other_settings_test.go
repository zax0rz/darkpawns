package game

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/engine"
)

// TestDoGenTogRealCommandNames verifies doGenTog dispatches by the literal
// command name a player types (src/interpreter.c registers each toggle as
// its own top-level command), including the four cases where that name
// differs from the historical internal map key: "nosummon" (not "summon"),
// "noshout" (not "deaf"), "nograts" (not "nogratz"), "nobroadcast" (not
// "nobroad"). Before the Bucket E fix, doGenTog's cmdMap was keyed by the
// internal names directly, so these real command names always fell through
// to "Unknown toggle."
//
// noctell is excluded from the flag-toggling loop because C gates it on clan
// membership (act.other.c:1194) — a clanless fresh player gets "You aren't
// even in a clan!" and the flag never flips. It has its own test below.
//
// The wantFirst field pins the C-verbatim tog_messages[SCMD_*][TOG_ON] string
// for the toggles whose Go port was previously an invented re-skin — these
// assertions would have failed against the pre-fidelity-fix messages.
func TestDoGenTogRealCommandNames(t *testing.T) {
	cases := []struct {
		cmd       string
		flag      int
		wantFirst string // C tog_messages[subcmd][TOG_ON] when the flag flips ON
	}{
		{"nosummon", PrfSummonable, "You may now be summoned by other players.\r\n"},
		{"nohassle", PrfNohassle, "Nohassle enabled.\r\n"},
		{"brief", PrfBrief, "Brief mode on.\r\n"},
		{"compact", PrfCompact, "Compact mode on.\r\n"},
		{"notell", PrfNotell, "You are now deaf to tells.\r\n"},
		{"noauction", PrfNoAuctions, "You are now deaf to auctions.\r\n"},
		{"noshout", PrfDeaf, "You are now deaf to shouts.\r\n"},
		{"nogossip", PrfNoGossip, "You are now deaf to gossip.\r\n"},
		{"nograts", PrfNoGratz, "You are now deaf to the congratulation messages.\r\n"},
		{"quest", PrfQuest, "Okay, you are part of the Quest!\r\n"},
		{"norepeat", PrfNoRepeat, "You will no longer have your communication repeated.\r\n"},
		{"nonewbie", PrfNoNewbie, "Newbie channel off.\r\n"},
		{"nobroadcast", PrfNoBroad, "Broadcast channel is now off.\r\n"},
	}

	for _, c := range cases {
		w, ch, lastMsg := newDonateTestWorld(t)
		if ch.GetFlags()&(1<<c.flag) != 0 {
			t.Fatalf("%s: flag should start unset", c.cmd)
		}

		w.doGenTog(ch, nil, c.cmd, "")
		if ch.GetFlags()&(1<<c.flag) == 0 {
			t.Errorf("%s: flag should be set after first toggle", c.cmd)
		}
		msg := lastMsg()
		if strings.Contains(msg, "Unknown toggle") {
			t.Errorf("%s: got %q, want a real toggle message", c.cmd, msg)
		}
		if c.wantFirst != "" && msg != c.wantFirst {
			t.Errorf("%s first-toggle message:\n got %q\nwant %q (C act.other.c tog_messages)", c.cmd, msg, c.wantFirst)
		}

		w.doGenTog(ch, nil, c.cmd, "")
		if ch.GetFlags()&(1<<c.flag) != 0 {
			t.Errorf("%s: flag should be cleared after second toggle", c.cmd)
		}
	}
}

// TestDoGenTogNoCTellClanGate verifies the SCMD_NOCTELL clan gate
// (act.other.c:1194): a clanless player cannot toggle clan tells — C prints
// "You aren't even in a clan!" and never touches PRF_NOCTELL. The Go port
// formerly invented a "You are now deaf to clan tells." message and flipped
// the flag unconditionally.
func TestDoGenTogNoCTellClanGate(t *testing.T) {
	w, ch, lastMsg := newDonateTestWorld(t)
	if ch.ClanID != 0 {
		t.Fatalf("test player should be clanless, got ClanID=%d", ch.ClanID)
	}

	w.doGenTog(ch, nil, "noctell", "")
	if ch.GetFlags()&(1<<PrfNoCTell) != 0 {
		t.Errorf("clanless noctell must not set PRF_NOCTELL")
	}
	if msg := lastMsg(); msg != "You aren't even in a clan!\r\n" {
		t.Errorf("noctell clan-gate message:\n got %q\nwant %q", msg, "You aren't even in a clan!\r\n")
	}
}

// TestDoGenTogGlobalAdminToggles pins the two do_gen_tog branches that mutate
// process-wide C configuration rather than a player PRF bit (act.other.c:
// 1251-1258). Their command rows are LVL_IMPL-1 gated in interpreter.c; the
// direct test reaches the handler and verifies both state transitions and the
// exact output strings.
func TestDoGenTogGlobalAdminToggles(t *testing.T) {
	oldIdent, oldNameserverIsSlow := identEnabled, nameserverIsSlow
	identEnabled = false
	nameserverIsSlow = true
	t.Cleanup(func() {
		identEnabled = oldIdent
		nameserverIsSlow = oldNameserverIsSlow
	})

	w, ch, lastMsg := newDonateTestWorld(t)
	for _, c := range []struct {
		cmd        string
		wantFirst  string
		wantSecond string
	}{
		{"ident", "Ident changed to YES;  remote usernames lookups will be attempted.\r\n", "Ident changed to NO;  remote username lookups will not be attempted.\r\n"},
		{"slowns", "Nameserver_is_slow changed to NO; IP addresses will now be resolved.\r\n", "Nameserver_is_slow changed to YES; sitenames will no longer be resolved.\r\n"},
	} {
		w.doGenTog(ch, nil, c.cmd, "ignored arguments")
		if msg := lastMsg(); msg != c.wantFirst {
			t.Errorf("%s first toggle: got %q, want %q", c.cmd, msg, c.wantFirst)
		}
		w.doGenTog(ch, nil, c.cmd, "ignored arguments")
		if msg := lastMsg(); msg != c.wantSecond {
			t.Errorf("%s second toggle: got %q, want %q", c.cmd, msg, c.wantSecond)
		}
	}
}

// TestDoGenTogNoSummonWaitState pins the one toggle-specific cooldown in C:
// WAIT_STATE(ch, PULSE_VIOLENCE * 2) after SCMD_NOSUMMON flips the bit.
func TestDoGenTogNoSummonWaitState(t *testing.T) {
	w, ch, _ := newDonateTestWorld(t)
	w.doGenTog(ch, nil, "nosummon", "")
	if got, want := ch.GetWaitState(), engine.PULSE_VIOLENCE*2; got != want {
		t.Fatalf("nosummon wait state = %d, want %d pulses", got, want)
	}
}

// TestDoGenTogImmortalGated verifies nohassle/nowiz/roomflags/holylight stay
// behind the registry's LVL_IMMORT gate — doGenTog's own internal nowiz
// check (the only one of the four enforced inside the function itself,
// matching src/act.other.c:1200) still rejects a mortal who somehow reaches
// it with C's verbatim "Huh?!?" (the dispatcher-level gate prints the same).
func TestDoGenTogImmortalGated(t *testing.T) {
	w, ch, lastMsg := newDonateTestWorld(t)
	ch.SetLevel(1)

	w.doGenTog(ch, nil, "nowiz", "")
	if ch.GetFlags()&(1<<PrfNowiz) != 0 {
		t.Errorf("mortal should not be able to set nowiz")
	}
	if msg := lastMsg(); msg != "Huh?!?\r\n" {
		t.Errorf("nowiz-blocked message:\n got %q\nwant %q", msg, "Huh?!?\r\n")
	}
}

func TestObservationPreferencesReadPersistedPRFBits(t *testing.T) {
	w, ch, _ := newDonateTestWorld(t)

	w.doGenTog(ch, nil, "roomflags", "")
	if !ch.GetRoomFlags() {
		t.Fatal("roomflags getter did not observe PRF_ROOMFLAGS toggle")
	}
	w.doGenTog(ch, nil, "roomflags", "")
	if ch.GetRoomFlags() {
		t.Fatal("roomflags getter remained set after PRF_ROOMFLAGS cleared")
	}

	w.doGenTog(ch, nil, "holylight", "")
	if !ch.GetHolyLight() {
		t.Fatal("holylight getter did not observe PRF_HOLYLIGHT toggle")
	}
	w.doGenTog(ch, nil, "holylight", "")
	if ch.GetHolyLight() {
		t.Fatal("holylight getter remained set after PRF_HOLYLIGHT cleared")
	}
}

// TestDoGenTogUnknownCommand verifies a command name with no mapping (e.g.
// the old, incorrect "autocxits"/"npcident" stub entries that were removed)
// falls through cleanly instead of touching player state.
func TestDoGenTogUnknownCommand(t *testing.T) {
	w, ch, lastMsg := newDonateTestWorld(t)
	before := ch.GetFlags()

	w.doGenTog(ch, nil, "autocxits", "")
	if msg := lastMsg(); msg != "" {
		t.Errorf("unmapped command message: got %q, want empty", msg)
	}
	if ch.GetFlags() != before {
		t.Errorf("unmapped command should not change player flags")
	}
}

// TestDoDisplay pins do_display (src/act.other.c:1024) output fidelity:
//   - no arg  → the usage line
//   - "all"   → sets the PRF_DISP* bits, replies "Okay.\r\n" (C OK macro, config.c:92)
//   - "off"   → clears the bits and returns SILENTLY (act.other.c:1053-1055 skips
//     the trailing send_to_char(OK)); Go previously replied "Ok.\r\n" — the bug
//     this guards.
//   - letters → sets only the named bits, replies "Okay.\r\n"
func TestDoDisplay(t *testing.T) {
	const usage = "Usage: prompt { H | M | V | T | F | all | none }\r\n"

	t.Run("no arg prints usage", func(t *testing.T) {
		w, ch, lastMsg := newDonateTestWorld(t)
		w.doDisplay(ch, nil, "display", "")
		if got := lastMsg(); got != usage {
			t.Errorf("no-arg: got %q, want %q", got, usage)
		}
	})

	t.Run("all sets flags and replies Okay", func(t *testing.T) {
		w, ch, lastMsg := newDonateTestWorld(t)
		w.doDisplay(ch, nil, "display", "all")
		if got := lastMsg(); got != "Okay.\r\n" {
			t.Errorf("all: got %q, want %q", got, "Okay.\r\n")
		}
		if ch.GetFlags()&(1<<PrfDisphp) == 0 {
			t.Errorf("all: PrfDisphp should be set")
		}
	})

	t.Run("off clears flags and stays silent", func(t *testing.T) {
		w, ch, lastMsg := newDonateTestWorld(t)
		w.doDisplay(ch, nil, "display", "all")
		lastMsg() // drain the "all" reply
		w.doDisplay(ch, nil, "display", "off")
		if got := lastMsg(); got != "" {
			t.Errorf("off must be silent (C skips OK): got %q, want empty", got)
		}
		if ch.GetFlags()&(1<<PrfDisphp) != 0 {
			t.Errorf("off: PrfDisphp should be cleared")
		}
	})

	// do_display exact-compares the raw remainder, so a trailing space fails
	// every keyword and lands in the letters arm with the bits cleared
	// (src/act.other.c:1033-1071); Go must not trim it back.
	t.Run("trailing space misses the keyword", func(t *testing.T) {
		w, ch, _ := newDonateTestWorld(t)
		w.doDisplay(ch, nil, "display", "on ")
		if ch.GetFlags()&(1<<PrfDisphp) != 0 {
			t.Errorf("on: PrfDisphp should be cleared like C")
		}
	})

	t.Run("letters set only named bits and reply Okay", func(t *testing.T) {
		w, ch, lastMsg := newDonateTestWorld(t)
		w.doDisplay(ch, nil, "display", "hm")
		if got := lastMsg(); got != "Okay.\r\n" {
			t.Errorf("hm: got %q, want %q", got, "Okay.\r\n")
		}
		if ch.GetFlags()&(1<<PrfDisphp) == 0 || ch.GetFlags()&(1<<PrfDispmmana) == 0 {
			t.Errorf("hm: hp and mana bits should be set")
		}
		if ch.GetFlags()&(1<<PrfDispmove) != 0 {
			t.Errorf("hm: move bit should NOT be set")
		}
	})
}

func TestDoWimpyUsesCIsdigitAndOneArgument(t *testing.T) {
	w := &World{}
	var out strings.Builder
	w.MessageSink = func(_ string, msg []byte) { out.Write(msg) }
	player := NewPlayer(1, "Wimpy", 8162)
	player.worldRef = w

	w.doWimpy(player, nil, "wimpy", "-5")
	w.doWimpy(player, nil, "wimpy", "+5")
	w.doWimpy(player, nil, "wimpy", "the 5 trailing words")

	want := "Specify at how many hit points you want to wimp out at.  (0 to disable)\r\n" +
		"Specify at how many hit points you want to wimp out at.  (0 to disable)\r\n" +
		"Okay, you'll wimp out if you drop below 5 hit points.\r\n"
	if got := out.String(); got != want {
		t.Fatalf("wimpy output = %q, want %q", got, want)
	}
	if player.WimpLevel != 5 {
		t.Fatalf("wimp level = %d, want 5", player.WimpLevel)
	}
}
