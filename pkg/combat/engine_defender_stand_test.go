package combat

import "testing"

// TestStartCombat_StandsDefenderAtEntry pins C's set_fighting() semantics
// (src/fight.c:207-225, src/act.offensive.c:575-576): direct StartCombat
// enrollment sets both FIGHTING and POS_FIGHTING immediately for an unstunned,
// unfighting defender (used by do_rescue and other non-hit() entries).
// Synchronous hit() openers use PerformDeferredInitialAttack so to-hit and
// prone-target damage math still read pre-combat position before damage()
// calls set_fighting(victim, ch) (src/fight.c:1443-1445).
func TestStartCombat_StandsDefenderAtEntry(t *testing.T) {
	for _, pos := range []int{PosSleeping, PosResting, PosSitting, PosStanding} {
		attacker := &mockCombatant{name: "Hero", npc: false, room: 1, position: PosStanding, fighting: nil, hp: 100, maxHP: 100, level: 10, ac: 10, thac0: 10}
		defender := &mockCombatant{name: "Orc", npc: true, room: 1, position: pos, hp: 100, maxHP: 100, ac: 10}

		ce := NewCombatEngine()
		if err := ce.StartCombat(attacker, defender); err != nil {
			t.Fatalf("StartCombat(pos=%d): %v", pos, err)
		}
		if defender.GetPosition() != PosFighting {
			t.Errorf("defender position must be PosFighting at direct entry (src/fight.c:223): pos %d became %d", pos, defender.GetPosition())
		}
		if defender.GetFighting() != "Hero" {
			t.Errorf("defender must be enrolled as fighting at entry: GetFighting()=%q", defender.GetFighting())
		}
		if attacker.GetPosition() != PosFighting {
			t.Errorf("attacker must stand at entry: pos %d", attacker.GetPosition())
		}
	}
}

func TestStartCombat_PreservesStunnedOrAlreadyFightingDefenderPosition(t *testing.T) {
	t.Run("stunned", func(t *testing.T) {
		attacker := &mockCombatant{name: "Hero", room: 1, position: PosStanding, hp: 100, maxHP: 100, level: 10}
		defender := &mockCombatant{name: "Orc", npc: true, room: 1, position: PosStunned, hp: 100, maxHP: 100}

		ce := NewCombatEngine()
		if err := ce.StartCombat(attacker, defender); err != nil {
			t.Fatalf("StartCombat(stunned): %v", err)
		}
		if defender.GetPosition() != PosStunned {
			t.Errorf("stunned defender position = %d, want PosStunned", defender.GetPosition())
		}
	})

	t.Run("already-fighting-sitting", func(t *testing.T) {
		attacker := &mockCombatant{name: "Hero", room: 1, position: PosStanding, hp: 100, maxHP: 100, level: 10}
		other := &mockCombatant{name: "Ally", room: 1, position: PosFighting, hp: 100, maxHP: 100, level: 10}
		defender := &mockCombatant{name: "Orc", npc: true, room: 1, position: PosSitting, fighting: other, hp: 100, maxHP: 100}

		ce := NewCombatEngine()
		if err := ce.StartCombat(attacker, defender); err != nil {
			t.Fatalf("StartCombat(already-fighting): %v", err)
		}
		if defender.GetPosition() != PosSitting {
			t.Errorf("already-fighting sitting defender position = %d, want PosSitting", defender.GetPosition())
		}
		if defender.GetFightingBody() != other {
			t.Errorf("already-fighting defender changed target to %v", defender.GetFightingBody())
		}
	})
}

func TestPerformDeferredInitialAttack_StandsSleepingDefenderOnlyAtDamagePoint(t *testing.T) {
	orig := GetCallbacks()
	SetCallbacks(defaultCombatCallbacks())
	t.Cleanup(func() { SetCallbacks(orig) })

	attacker := &mockCombatant{name: "Hero", room: 1, position: PosStanding, hp: 100, maxHP: 100, level: 10, thac0: 10}
	defender := &mockCombatant{name: "Orc", npc: true, room: 1, position: PosSleeping, hp: 100, maxHP: 100, level: 10, ac: 100}

	ce := NewCombatEngine()
	// Roll 1 would miss an awake defender, but a sleeping defender is auto-hit
	// before damage() calls set_fighting(victim, ch) (src/fight.c:1443-1445).
	WithRoller(NewScriptedRoller([]int{1, 1, 1, 1}), func() {
		if err := ce.PerformDeferredInitialAttack(attacker, defender); err != nil {
			t.Fatalf("PerformDeferredInitialAttack: %v", err)
		}
	})
	if defender.GetHP() >= 100 {
		t.Fatalf("sleeping defender was not auto-hit: hp=%d", defender.GetHP())
	}
	if defender.GetPosition() != PosFighting {
		t.Fatalf("sleeping defender position after hit = %d, want PosFighting", defender.GetPosition())
	}
}
