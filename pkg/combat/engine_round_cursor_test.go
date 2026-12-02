package combat

import "testing"

// TestPerformRoundDoesNotVisitRemovedAndReenrolledCursorEntry pins C's
// next_combat_list behavior (src/fight.c:1906-1908, 245-249). If the next
// fighter is removed and prepended again during the current fighter's turn,
// the already-captured C cursor continues from the removed body's old next
// pointer. A snapshot of combatOrder would visit the re-enrolled body anyway.
func TestPerformRoundDoesNotVisitRemovedAndReenrolledCursorEntry(t *testing.T) {
	newest := &mockCombatant{name: "newest", npc: true, room: 1, level: 1, hp: 1000, maxHP: 1000, position: PosStanding}
	focus := &mockCombatant{name: "focus", room: 1, level: 10, hp: 1000, maxHP: 1000, position: PosStanding}
	stale := &mockCombatant{name: "stale", npc: true, room: 1, level: 1, hp: 1000, maxHP: 1000, position: PosStanding}
	rival := &mockCombatant{name: "rival", room: 1, level: 10, hp: 1000, maxHP: 1000, position: PosStanding}

	ce := NewCombatEngine()
	if err := ce.StartCombat(stale, rival); err != nil {
		t.Fatalf("StartCombat(stale, rival): %v", err)
	}
	if err := ce.StartCombat(focus, newest); err != nil {
		t.Fatalf("StartCombat(focus, newest): %v", err)
	}

	visits := make(map[Combatant]int)
	var rethreaded bool
	ce.MobSpecialFunc = func(mob Combatant) bool {
		visits[mob]++
		if mob == newest && !rethreaded {
			rethreaded = true
			ce.StopCombat(stale)
			if err := ce.StartCombat(stale, rival); err != nil {
				t.Errorf("StartCombat re-enrolled stale fighter: %v", err)
			}
		}
		return false
	}

	rng := &countingThenOneRoller{}
	WithRoller(rng, ce.PerformRound)
	if !rethreaded {
		t.Fatal("newest fighter's special did not re-enroll the stale entry")
	}
	if visits[stale] != 0 {
		t.Fatalf("re-enrolled fighter took %d turns from its stale snapshot entry, want 0", visits[stale])
	}

	wantOrder := []Combatant{stale, newest, focus, rival}
	if got := combatantNames(ce.combatOrder); len(got) != len(wantOrder) {
		t.Fatalf("combatOrder after re-enrollment = %v, want %v", got, combatantNames(wantOrder))
	} else {
		for i, want := range wantOrder {
			if ce.combatOrder[i] != want {
				t.Fatalf("combatOrder after re-enrollment = %v, want %v", got, combatantNames(wantOrder))
			}
			next := Combatant(nil)
			if i+1 < len(wantOrder) {
				next = wantOrder[i+1]
			}
			if ce.combatNext[want] != next {
				t.Fatalf("combatNext[%s] = %v, want %v", want.GetName(), ce.combatNext[want], next)
			}
		}
	}
}
