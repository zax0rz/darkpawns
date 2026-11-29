package game

import (
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// mobSocialForName ports do_action(actor, GET_NAME(victim), cmd, 0): C hands
// the social a name string, do_action parses it with one_argument and resolves
// the first word with get_char_room_vis. These cases pin what that means for
// the dog greet (src/mobprog.c:79,81), where C's own comment register the
// failure as C-ERRATA E-035.

// greetNameTestWorld builds room 8075 (the Avenue of the Gods, where the
// play-lab warg stop was found) with a warg proto (8063, IS_DOG) and a
// watching player who captures the room's bytes.
func greetNameTestWorld(t *testing.T) (*World, map[string]string, *MobInstance, *Player) {
	t.Helper()
	w, err := NewWorld(&parser.World{
		Rooms: []parser.Room{
			{VNum: 8075, Name: "The Avenue of the Gods", Zone: 80},
		},
		Mobs: []parser.Mob{
			{
				VNum: 8063, Keywords: "warg hybrid fido dog carve_meat", ShortDesc: "the hybrid warg",
				LongDesc: "A hybrid warg runs the streets, looking for fresh kills.", Level: 8,
				HP: parser.DiceRoll{Num: 1, Sides: 19, Plus: 9}, Alignment: -200, Race: 0,
				Int: 8, Wis: 8, Sex: 1, Position: combat.PosStanding, DefaultPos: combat.PosStanding,
			},
			{
				VNum: 8079, Keywords: "mime", ShortDesc: "a mime",
				LongDesc: "A mime stands here, trapped in an invisible box.", Level: 1,
				HP: parser.DiceRoll{Num: 1, Sides: 19, Plus: 9}, Alignment: 4, Race: 0,
				Int: 8, Wis: 8, Sex: 1, Position: combat.PosStanding, DefaultPos: combat.PosStanding,
			},
			{
				VNum: 99001, Keywords: "twin", ShortDesc: "the twin one",
				LongDesc: "One twin stands here.", Level: 1,
				HP: parser.DiceRoll{Num: 1, Sides: 10, Plus: 9}, Alignment: 0, Race: 0,
				Int: 8, Wis: 8, Sex: 1, Position: combat.PosStanding, DefaultPos: combat.PosStanding,
			},
			{
				VNum: 99002, Keywords: "twin", ShortDesc: "the twin two",
				LongDesc: "Another twin stands here.", Level: 1,
				HP: parser.DiceRoll{Num: 1, Sides: 10, Plus: 9}, Alignment: 0, Race: 0,
				Int: 8, Wis: 8, Sex: 1, Position: combat.PosStanding, DefaultPos: combat.PosStanding,
			},
		},
	})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(w.StopAITicker)
	out := map[string]string{}
	w.MessageSink = func(name string, msg []byte) { out[name] += string(msg) }
	// The watcher rests (awake, so TO_ROOM reaches it) in the dog's room.
	watcher := NewPlayer(1, "Watcher", 8075)
	watcher.SetPosition(combat.PosResting)
	if err := w.AddPlayer(watcher); err != nil {
		t.Fatalf("AddPlayer watcher: %v", err)
	}
	out["Watcher"] = ""
	dog, err := w.SpawnMobQuiet(8063, 8075)
	if err != nil {
		t.Fatalf("SpawnMobQuiet warg: %v", err)
	}
	return w, out, dog, watcher
}

func spawnGreetVictim(t *testing.T, w *World, vnum int) *MobInstance {
	t.Helper()
	mob, err := w.SpawnMobQuiet(vnum, 8075)
	if err != nil {
		t.Fatalf("SpawnMobQuiet %d: %v", vnum, err)
	}
	mob.SetPosition(combat.PosStanding)
	return mob
}

// TestMobSocialForName_ResolvesLikeC pins the four resolutions the brief
// names: an article-leading short description ("a mime") is not found, a
// fill-word one ("the hybrid warg") resolves on its next word, a player name
// resolves, and two bodies sharing a keyword resolve to C's first match in
// room order (the newest body, src/handler.c:1277-1300) rather than to the
// body the caller passed.
func TestMobSocialForName_ResolvesLikeC(t *testing.T) {
	t.Run("article short description is not found", func(t *testing.T) {
		w, out, dog, _ := greetNameTestWorld(t)
		mime := spawnGreetVictim(t, w, 8079)
		w.mobSocialForName(dog, "lick", mime)
		// C sends the social's not_found line to the dog, which has no
		// descriptor, so nobody sees anything.
		if got := out["Watcher"]; got != "" {
			t.Fatalf("watcher saw %q, want silence", got)
		}
	})

	t.Run("fill word short description resolves on the next word", func(t *testing.T) {
		w, out, dog, _ := greetNameTestWorld(t)
		other := spawnGreetVictim(t, w, 8063)
		w.mobSocialForName(dog, "lick", other)
		want := "The hybrid warg licks the hybrid warg.\r\n"
		if got := out["Watcher"]; got != want {
			t.Fatalf("watcher saw %q, want %q", got, want)
		}
	})

	t.Run("player name resolves", func(t *testing.T) {
		w, out, dog, _ := greetNameTestWorld(t)
		player := NewPlayer(2, "Plaaac", 8075)
		player.SetPosition(combat.PosStanding)
		if err := w.AddPlayer(player); err != nil {
			t.Fatalf("AddPlayer: %v", err)
		}
		w.mobSocialForName(dog, "lick", player)
		want := "The hybrid warg licks Plaaac.\r\n"
		if got := out["Watcher"]; got != want {
			t.Fatalf("watcher saw %q, want %q", got, want)
		}
	})

	t.Run("shared keyword resolves the newest body", func(t *testing.T) {
		w, out, dog, _ := greetNameTestWorld(t)
		one := spawnGreetVictim(t, w, 99001)
		_ = spawnGreetVictim(t, w, 99002) // newer, so first in C's room order
		w.mobSocialForName(dog, "lick", one)
		want := "The hybrid warg licks the twin two.\r\n"
		if got := out["Watcher"]; got != want {
			t.Fatalf("watcher saw %q, want %q", got, want)
		}
	})
}

// seedForMobProgNumber05 finds a stream seed whose first number(0,5) — the
// dog greet's draw (src/mobprog.c:78) — is want.
func seedForMobProgNumber05(t *testing.T, want int) uint32 {
	t.Helper()
	for seed := uint32(1); seed < 200000; seed++ {
		dprng.ResetStream(seed)
		if mobProgNumber(0, 5) == want {
			return seed
		}
	}
	t.Fatalf("no seed in 1..199999 draws %d first", want)
	return 0
}

// TestMpGreetActor_ArticleVictimStaysSilent is the call site, not just the
// helper: the dog's greet runs even when the mover's short description leads
// with an article, draws its number(0,5), and still prints nothing — because
// C's do_action cannot find "a" (src/mobprog.c:79 → src/act.social.c:132).
// The player-arrival control in the same room does print, which is the R5h
// proof that the silence comes from the name, not from a dead greet path.
func TestMpGreetActor_ArticleVictimStaysSilent(t *testing.T) {
	w, out, _, _ := greetNameTestWorld(t)
	mime := spawnGreetVictim(t, w, 8079)
	dprng.ResetStream(seedForMobProgNumber05(t, 0))
	w.MpGreetActor(mime, 8075)
	if got := out["Watcher"]; got != "" {
		t.Fatalf("watcher saw %q, want silence for an article-leading mover", got)
	}

	// Control: the same draw and the same dog, but a mover C can find.
	out["Watcher"] = ""
	player := NewPlayer(2, "Plaaac", 8075)
	player.SetPosition(combat.PosStanding)
	if err := w.AddPlayer(player); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}
	dprng.ResetStream(seedForMobProgNumber05(t, 0))
	w.MpGreetActor(player, 8075)
	want := "The hybrid warg licks Plaaac.\r\n"
	if got := out["Watcher"]; got != want {
		t.Fatalf("watcher saw %q, want %q", got, want)
	}
}

// TestMpGreetActor_ZeroDrawIsSilent proves the greet's draw still gates the
// social: a non-zero roll leaves the room silent even for a resolvable mover.
func TestMpGreetActor_ZeroDrawIsSilent(t *testing.T) {
	w, out, _, _ := greetNameTestWorld(t)
	player := NewPlayer(2, "Plaaac", 8075)
	player.SetPosition(combat.PosStanding)
	if err := w.AddPlayer(player); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}
	dprng.ResetStream(seedForMobProgNumber05(t, 3))
	w.MpGreetActor(player, 8075)
	if got := out["Watcher"]; got != "" {
		t.Fatalf("watcher saw %q on a non-zero greet roll", got)
	}
}

// TestMobSocialForName_GrowlIgnoresName pins the no-target social arm: growl
// has no char_found message, so do_action never parses the argument and the
// dog growls whatever arrives (lib/misc/socials "growl").
func TestMobSocialForName_GrowlIgnoresName(t *testing.T) {
	w, out, dog, _ := greetNameTestWorld(t)
	mime := spawnGreetVictim(t, w, 8079)
	w.mobSocialForName(dog, "growl", mime)
	want := "The hybrid warg growls.\r\n"
	if got := out["Watcher"]; got != want {
		t.Fatalf("watcher saw %q, want %q", got, want)
	}
}
