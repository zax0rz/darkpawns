package combat

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// narration.go's reports are read from the delivery itself: one per line the
// funnel delivers, carrying that delivery's bytes. These tests pin three
// things: the hook changes no delivered byte (R1), every delivered line is
// reported exactly once with the receiver's own rendering, and the kind
// follows C's arm (hit, miss, die).

type narrationEvent struct {
	Receiver, Kind, Line, Attacker, Victim string
}

// narrationCallbacks is the production funnel in miniature: BroadcastPerReceiver
// renders once per body it delivers to and sends what the render returned.
func narrationCallbacks(hook bool, room []Combatant, unseen Combatant) (cb *GameCallbacks, delivered map[string][]string, events *[]narrationEvent) {
	delivered = map[string][]string{}
	reported := []narrationEvent{}
	cb = &GameCallbacks{
		BroadcastPerReceiver: func(_ int, render func(to Combatant) string, exclude []Combatant) {
			for _, to := range room {
				if slices.Contains(exclude, to) {
					continue
				}
				delivered[to.GetName()] = append(delivered[to.GetName()], render(to))
			}
		},
		SendToChar: func(name Combatant, msg string) {
			delivered[name.GetName()] = append(delivered[name.GetName()], msg)
		},
	}
	if unseen != nil {
		cb.CanSee = func(observer, _ Combatant) bool { return observer != unseen }
	}
	if hook {
		cb.CombatLine = func(receiver Combatant, ev CombatLineEvent) {
			reported = append(reported, narrationEvent{
				Receiver: receiver.GetName(), Kind: ev.Kind, Line: ev.Line,
				Attacker: ev.Attacker.GetName(), Victim: ev.Victim.GetName(),
			})
		}
	}
	return cb, delivered, &reported
}

// withCallbacks installs cb for the duration of fn.
func withCallbacks(t *testing.T, cb *GameCallbacks, fn func()) {
	t.Helper()
	old := callbacks
	SetCallbacks(cb)
	defer SetCallbacks(old)
	fn()
}

// checkReportedDelivered asserts the invariant the stream rests on: each
// delivered line is reported once, to the body that received it, with the
// same bytes, and nothing else is reported.
func checkReportedDelivered(t *testing.T, delivered map[string][]string, events []narrationEvent, kind, attacker, victim string) {
	t.Helper()
	var want []narrationEvent
	for name, lines := range delivered {
		for _, line := range lines {
			want = append(want, narrationEvent{Receiver: name, Kind: kind, Line: line, Attacker: attacker, Victim: victim})
		}
	}
	slices.SortFunc(want, func(a, b narrationEvent) int {
		return strings.Compare(a.Receiver+"\x00"+a.Line, b.Receiver+"\x00"+b.Line)
	})
	got := slices.Clone(events)
	slices.SortFunc(got, func(a, b narrationEvent) int {
		return strings.Compare(a.Receiver+"\x00"+a.Line, b.Receiver+"\x00"+b.Line)
	})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reported events differ from delivered lines\n got: %+v\nwant: %+v", got, want)
	}
	if len(got) == 0 {
		t.Fatal("nothing was delivered; the fixture proves no report")
	}
}

func TestNarrationDamMessageLeavesBytesAndReportsEachDelivery(t *testing.T) {
	attacker := NewNamedCombatant("Alice", 100)
	victim := NewNamedCombatant("Bob", 100)
	watcher := NewNamedCombatant("Watcher", 100)
	room := []Combatant{attacker, victim, watcher}

	plainCb, plain, _ := narrationCallbacks(false, room, nil)
	withCallbacks(t, plainCb, func() { DamMessage(25, attacker, victim, 0) })

	hookCb, hooked, events := narrationCallbacks(true, room, nil)
	withCallbacks(t, hookCb, func() { DamMessage(25, attacker, victim, 0) })

	if !reflect.DeepEqual(plain, hooked) {
		t.Fatalf("the narration hook changed delivered bytes (R1)\nplain:  %q\nhooked: %q", plain, hooked)
	}
	// Room line to the watcher; the attacker's and victim's own lines.
	for _, name := range []string{"Alice", "Bob", "Watcher"} {
		if len(hooked[name]) != 1 {
			t.Fatalf("%s received %d lines, want 1: %q", name, len(hooked[name]), hooked[name])
		}
	}
	if !strings.HasPrefix(hooked["Alice"][0], "You ") || !strings.Contains(hooked["Bob"][0], " you ") {
		t.Fatalf("self lines are not the C TO_CHAR/TO_VICT shapes: %q", hooked)
	}
	checkReportedDelivered(t, hooked, *events, CombatLineDamage, "Alice", "Bob")
}

func TestNarrationDamMessageMissArm(t *testing.T) {
	attacker := NewNamedCombatant("Alice", 100)
	victim := NewNamedCombatant("Bob", 100)
	watcher := NewNamedCombatant("Watcher", 100)
	room := []Combatant{attacker, victim, watcher}

	cb, delivered, events := narrationCallbacks(true, room, nil)
	withCallbacks(t, cb, func() { DamMessage(0, attacker, victim, 0) })

	checkReportedDelivered(t, delivered, *events, CombatLineMiss, "Alice", "Bob")
}

// A watcher who cannot see the attacker is told "someone", and the report
// carries that rendering: the stream learns nothing the watcher's own text
// withheld (DP-1481 shape 3).
func TestNarrationCarriesTheRecipientsOwnMasking(t *testing.T) {
	attacker := NewNamedCombatant("Alice", 100)
	victim := NewNamedCombatant("Bob", 100)
	watcher := NewNamedCombatant("Watcher", 100)
	room := []Combatant{attacker, victim, watcher}

	cb, _, events := narrationCallbacks(true, room, watcher)
	withCallbacks(t, cb, func() { DamMessage(25, attacker, victim, 0) })

	for _, ev := range *events {
		if ev.Receiver != "Watcher" {
			continue
		}
		if strings.Contains(ev.Line, "Alice") || !strings.Contains(ev.Line, "someone") {
			t.Fatalf("the watcher's report is not the watcher's own rendering: %q", ev.Line)
		}
		return
	}
	t.Fatal("the watcher's line was not reported")
}

// skill_message: the file-backed corpus, the path most misses take.
func TestNarrationSkillMessageArms(t *testing.T) {
	messages, err := LoadEmbeddedFightMessages()
	if err != nil {
		t.Fatalf("load embedded fight messages: %v", err)
	}
	attackType := -1
	for typ, variants := range messages {
		if len(variants) > 0 {
			if attackType < 0 || typ < attackType {
				attackType = typ
			}
		}
	}
	if attackType < 0 {
		t.Fatal("the embedded corpus has no variants")
	}

	for _, tc := range []struct {
		name     string
		dam      int
		victimHP int
		kind     string
	}{
		{name: "hit", dam: 25, victimHP: 100, kind: CombatLineDamage},
		{name: "die", dam: 25, victimHP: -11, kind: CombatLineDeath},
		{name: "miss", dam: 0, victimHP: 100, kind: CombatLineMiss},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attacker := NewNamedCombatant("Alice", 100)
			victim := NewNamedCombatant("Bob", 100)
			watcher := NewNamedCombatant("Watcher", 100)
			room := []Combatant{attacker, victim, watcher}

			run := func(hook bool) (bool, map[string][]string, *[]narrationEvent) {
				cb, delivered, events := narrationCallbacks(hook, room, nil)
				cb.GetHP = func(combatant Combatant) int {
					if combatant == victim {
						return tc.victimHP
					}
					return 100
				}
				InitFightMessages(cb, messages)
				var ok bool
				withCallbacks(t, cb, func() { ok = cb.SkillMessage(tc.dam, attacker, victim, attackType, 100) })
				return ok, delivered, events
			}

			plainOK, plain, _ := run(false)
			hookedOK, hooked, events := run(true)
			if !plainOK || !hookedOK {
				t.Fatalf("skill_message declined attack type %d (plain %v, hooked %v)", attackType, plainOK, hookedOK)
			}
			if !reflect.DeepEqual(plain, hooked) {
				t.Fatalf("the narration hook changed delivered bytes (R1)\nplain:  %q\nhooked: %q", plain, hooked)
			}
			checkReportedDelivered(t, hooked, *events, tc.kind, "Alice", "Bob")
		})
	}
}

// Without the game layer's CombatLine the seam is inert: narratedRoomRender
// returns the original closure.
func TestNarrationWithoutHookReturnsOriginalRender(t *testing.T) {
	original := func(to Combatant) string { return "x" }
	if got := narratedRoomRender(nil, nil, CombatLineDamage, original); reflect.ValueOf(got).Pointer() != reflect.ValueOf(original).Pointer() {
		t.Fatal("narratedRoomRender wrapped the render although no CombatLine is wired")
	}
}
