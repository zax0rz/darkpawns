package game

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// TestTakeDamageMatchesCHitPoints is the DP-1429 regression: C applies
// GET_HIT(victim) -= dam with no floor (src/fight.c:1483-1484), so a massive
// blow leaves HP far below -11. update_pos — not TakeDamage — is what turns
// HP <= -11 into POS_DEAD (src/fight.c:192-193).
func TestTakeDamageMatchesCHitPoints(t *testing.T) {
	p := NewPlayer(1, "Bleeder", 1001)
	p.SetHP(5)
	p.TakeDamage(100)
	if got := p.GetHP(); got != -95 {
		t.Errorf("player HP after massive hit = %d, want -95 (C has no floor)", got)
	}

	// damage()'s 3000 cap is the largest single blow C can deal.
	p.SetHP(10)
	p.TakeDamage(3000)
	if got := p.GetHP(); got != -2990 {
		t.Errorf("player HP after a 3000 blow = %d, want -2990 (C has no floor)", got)
	}

	// Sub-lethal damage lands in the wounded band, not clamped to 0.
	p.SetHP(5)
	p.TakeDamage(9) // 5 - 9 = -4
	if got := p.GetHP(); got != -4 {
		t.Errorf("player HP = %d, want -4 (wounded band, not clamped to 0)", got)
	}

	m := &MobInstance{CurrentHP: 5, MaxHP: 30}
	m.TakeDamage(100)
	if got := m.GetHP(); got != -95 {
		t.Errorf("mob HP after massive hit = %d, want -95 (C has no floor)", got)
	}
}

// TestDoDamage_WoundedBandThreshold verifies a mob dropped to 0 (or into the
// wounded band) is NOT dead — only crossing -11 (POS_DEAD) kills it. DP-1021.
func TestDoDamage_WoundedBandThreshold(t *testing.T) {
	w, player := newCombatTestWorld(t)
	mob := spawnTargetMob(t, w)

	// Drop to exactly 0 HP → POS_STUNNED, still alive.
	hp := mob.GetHP()
	w.ApplySkillDamage(player, mob, hp, SkillBashNum)
	if !mob.IsAlive() {
		t.Fatal("mob at 0 HP should be stunned, not dead")
	}
	if mob.GetPosition() != combat.PosStunned {
		t.Errorf("mob position at 0 HP = %d, want PosStunned(%d)", mob.GetPosition(), combat.PosStunned)
	}

	// Bleed into the mortally-wounded band (HP -8), still alive.
	w.ApplySkillDamage(player, mob, 8, SkillBashNum)
	if !mob.IsAlive() {
		t.Fatal("mob at -8 HP should be mortally wounded, not dead")
	}
	if mob.GetPosition() != combat.PosMortally {
		t.Errorf("mob position at -8 HP = %d, want PosMortally(%d)", mob.GetPosition(), combat.PosMortally)
	}

	// Cross the POS_DEAD threshold (HP <= -11) → dead.
	w.ApplySkillDamage(player, mob, 5, SkillBashNum)
	if mob.IsAlive() {
		t.Error("mob at -11 HP should be dead")
	}
}

// TestPointUpdateBleedOut drives the point-update tick: an incapacitated
// character bleeds instead of regenerating, and worsens through the wounded
// band (incap → mortally). DP-1021 / limits.c:510-513. The final death at
// HP <= -11 is covered by TestDoDamage_WoundedBandThreshold (crossing -11
// here would immediately respawn the player, hiding the transient death).
func TestPointUpdateBleedOut(t *testing.T) {
	w, _ := newCombatTestWorld(t)
	p := NewPlayer(42, "Dying", 1001)
	p.SetHP(-4) // incapacitated
	p.SetPosition(combat.PosIncap)
	if err := w.AddPlayer(p); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}

	// Tick 1: incapacitated bleeds 1/tick — must NOT regenerate to positive HP.
	w.PointUpdate()
	if p.GetHP() != -5 {
		t.Fatalf("incap HP after 1 tick = %d, want -5 (bled 1, not regenerated)", p.GetHP())
	}
	if p.GetPosition() != combat.PosIncap {
		t.Errorf("position after 1 tick = %d, want PosIncap(%d)", p.GetPosition(), combat.PosIncap)
	}

	// Tick 2: crosses into the mortally-wounded band (HP <= -6).
	w.PointUpdate()
	if p.GetHP() != -6 {
		t.Fatalf("HP after 2 ticks = %d, want -6", p.GetHP())
	}
	if p.GetPosition() != combat.PosMortally {
		t.Errorf("position at HP -6 = %d, want PosMortally(%d)", p.GetPosition(), combat.PosMortally)
	}
}

// TestDoDamage_SanctuaryHalvesLiveSkillDamage is the DP-1025 regression: skill
// (path-2) damage now routes through combat.ApplyDamageModifiers, so a mob under
// AFF_SANCTUARY takes half damage — previously the modifier block was dead code
// and sanctuary did nothing against melee/skills. Requires the production
// callbacks wired so cbHasAffect resolves the mob's affect bit.
func TestDoDamage_SanctuaryHalvesLiveSkillDamage(t *testing.T) {
	w, player := newCombatTestWorld(t)
	mob := spawnTargetMob(t, w)

	orig := combat.GetCallbacks()
	defer combat.SetCallbacks(orig)
	combat.SetCallbacks(w.WireCombatCallbacks())

	mob.CurrentHP = 200
	mob.MaxHP = 200

	// Baseline: no sanctuary, 100 damage lands in full.
	w.ApplySkillDamage(player, mob, 100, SkillBashNum)
	if got := mob.GetHP(); got != 100 {
		t.Fatalf("no-sanctuary: mob HP = %d, want 100 (took full 100)", got)
	}

	// With sanctuary (AFF bit 7), 100 damage is halved to 50.
	mob.SetAffected(affSanctuary)
	w.ApplySkillDamage(player, mob, 100, SkillBashNum)
	if got := mob.GetHP(); got != 50 {
		t.Errorf("sanctuary: mob HP = %d, want 50 (took halved 50)", got)
	}
}

func TestDoDamage_WornApplySpellProvidesSanctuary(t *testing.T) {
	w, attacker := newCombatTestWorld(t)
	victim := NewPlayer(2, "Wearing", 1001)
	victim.Health = 200
	if err := w.AddPlayer(victim); err != nil {
		t.Fatal(err)
	}
	item := NewObjectInstance(&parser.Obj{
		VNum: 9001, Keywords: "sanctuary staff", ShortDesc: "a sanctuary staff",
		Affects: []parser.ObjAffect{{Location: ApplySpell, Modifier: affSanctuary}},
	}, -1)
	if err := victim.Equipment.SetSlot(SlotWield, item); err != nil {
		t.Fatal(err)
	}
	victim.AffectTotal()

	orig := combat.GetCallbacks()
	defer combat.SetCallbacks(orig)
	combat.SetCallbacks(w.WireCombatCallbacks())
	w.ApplySkillDamage(attacker, victim, 100, SkillBashNum)
	if got := victim.GetHP(); got != 150 {
		t.Fatalf("worn sanctuary HP = %d, want 150", got)
	}

	if err := victim.Equipment.Unequip(SlotWield, victim.Inventory); err != nil {
		t.Fatal(err)
	}
	victim.AffectTotal()
	w.ApplySkillDamage(attacker, victim, 100, SkillBashNum)
	if got := victim.GetHP(); got != 50 {
		t.Fatalf("HP after removing worn sanctuary = %d, want 50", got)
	}
}

// TestApplySkillDamageZeroDamagePositionBand pins damage()'s tail on a
// zero-damage skill call. C runs update_pos and the position switch whatever
// the amount (src/fight.c:1561-1580), so a kick aimed at an already-stunned
// victim prints the band line again even though the call is
// damage(ch, vict, 0, SKILL_KICK) (src/act.offensive.c:622-624) — exactly what
// the play lab saw at s00000 step 58. The game-layer skill seam used to return
// before the tail whenever the amount was <= 0, so only the miss line survived.
func TestApplySkillDamageZeroDamagePositionBand(t *testing.T) {
	w, player := newCombatTestWorld(t)
	mob := spawnTargetMob(t, w)

	var out []string
	w.MessageSink = func(name string, msg []byte) {
		if name == player.GetName() {
			out = append(out, string(msg))
		}
	}

	// 0 HP is the stunned band (fight.c update_pos).
	mob.SetHealth(0)
	mob.SetPosition(combat.PosStunned)

	if dealt := w.ApplySkillDamage(player, mob, 0, SkillKickNum); dealt {
		t.Fatal("a zero-damage call cannot report damage applied")
	}
	if !strings.Contains(strings.Join(out, ""), "is stunned, but will probably regain consciousness again.") {
		t.Fatalf("player output = %q, want the stunned band line (src/fight.c:1561-1580)", out)
	}
	if got := mob.GetPosition(); got != combat.PosStunned {
		t.Fatalf("victim position = %d, want PosStunned(%d) after a zero-damage call", got, combat.PosStunned)
	}

	// Control: a standing, healthy victim gets no band line from a zero-damage
	// call, so the assertion above cannot pass on any output at all.
	healthy, err := w.SpawnMob(2001, 1001)
	if err != nil {
		t.Fatalf("SpawnMob: %v", err)
	}
	out = nil
	w.ApplySkillDamage(player, healthy, 0, SkillKickNum)
	if strings.Contains(strings.Join(out, ""), "regain consciousness") {
		t.Fatalf("standing victim output = %q, want no band line", out)
	}
}
