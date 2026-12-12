package game

import (
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

func TestMobileActivityRunsMobGreetAfterWander(t *testing.T) {
	w, wanderer := newMobactWanderTestWorld(t, SECT_FIELD)
	dog := NewMob(&parser.Mob{
		VNum: 8063, Keywords: "dog", ShortDesc: "a dog",
		Position: int(combat.PosSleeping), DefaultPos: int(combat.PosSleeping),
	}, 1002)
	dog.ID = 1
	w.mu.Lock()
	w.registerActiveMobLocked(dog)
	w.nextMobID = 2
	w.mu.Unlock()
	observer := NewPlayer(1, "Observer", 1002)
	if err := w.AddPlayer(observer); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}
	messages := make(map[string]string)
	w.MessageSink = func(name string, message []byte) { messages[name] += string(message) }

	var draws []mobactDrawRange
	oldMobactNumber, oldMobProgNumber := mobactNumber, mobProgNumber
	mobactNumber = func(from, to int) int {
		draws = append(draws, mobactDrawRange{from: from, to: to})
		if from == 0 && to == 18 {
			return 0 // wander north into the sleeping dog
		}
		return 1 // skip the sound branch
	}
	mobProgNumber = func(from, to int) int {
		draws = append(draws, mobactDrawRange{from: from, to: to})
		return 0 // the dog reacts to the arriving mobile
	}
	t.Cleanup(func() {
		mobactNumber, mobProgNumber = oldMobactNumber, oldMobProgNumber
	})

	w.MobileActivity()

	if got, want := wanderer.GetRoom(), 1002; got != want {
		t.Fatalf("wanderer room = %d, want %d", got, want)
	}
	assertMobactDraws(t, &draws, []mobactDrawRange{{0, 18}, {0, 5}, {0, 15}})
	// The dog's number(0,5) is drawn — it is in the list above, before the
	// wanderer's sound gate — but the greet lands on nothing. C passes
	// GET_NAME(who) ("a wanderer") to do_action, whose one_argument reduces it
	// to "a" and whose get_char_room_vis finds no such keyword
	// (src/mobprog.c:79, src/act.social.c:122,132, C-ERRATA E-035), so the
	// room sees only the arrival. TestMpGreetActor_ArticleVictimStaysSilent
	// pins the control that does print.
	want := "A wanderer arrives from the south.\r\n"
	if got := messages[observer.Name]; got != want {
		t.Fatalf("observer output = %q, want %q (no greet for an article-named mover)", got, want)
	}
}
