package combat

import "testing"

func TestStartCombatAfterDamageReenrollsDefenderAfterStopCombat(t *testing.T) {
	attacker := &mockCombatant{
		name: "Hero", room: 1001, hp: 100, maxHP: 100, position: PosStanding,
	}
	defender := &mockCombatant{
		name: "a new recruit", npc: true, room: 1001, hp: 10, maxHP: 10, position: PosStanding,
	}
	engine := NewCombatEngine()
	if err := engine.StartCombat(attacker, defender); err != nil {
		t.Fatalf("StartCombat: %v", err)
	}
	if len(engine.combatOrder) != 2 || engine.combatOrder[0] != defender || engine.combatOrder[1] != attacker {
		t.Fatalf("initial combatOrder = %v, want defender then attacker", combatantNames(engine.combatOrder))
	}

	// damage() stops an unconscious victim and removes it from C's combat_list
	// (fight.c:1630-1632), while the attacker remains linked to that target.
	defender.hp = 0
	defender.position = PosStunned
	engine.StopCombat(defender)
	if len(engine.combatOrder) != 1 || engine.combatOrder[0] != attacker {
		t.Fatalf("combatOrder after stop_fighting = %v, want attacker only", combatantNames(engine.combatOrder))
	}

	// A later damage(0) after the NPC has recovered reaches C's set_fighting
	// victim gate and prepends it again (fight.c:1443-1445, 207-215).
	defender.hp = 1
	defender.position = PosStanding
	defender.SetFightingBody(attacker)
	if err := engine.StartCombatAfterDamage(attacker, defender); err != nil {
		t.Fatalf("StartCombatAfterDamage for existing pair: %v", err)
	}
	if len(engine.combatOrder) != 2 || engine.combatOrder[0] != defender || engine.combatOrder[1] != attacker {
		t.Fatalf("combatOrder after re-enrollment = %v, want defender then attacker", combatantNames(engine.combatOrder))
	}
}

func combatantNames(combatants []Combatant) []string {
	names := make([]string, len(combatants))
	for i, combatant := range combatants {
		if combatant == nil {
			names[i] = "<nil>"
			continue
		}
		names[i] = combatant.GetName()
	}
	return names
}
