package game

import (
	"slices"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
)

// deathNarrationFight is secondDeathWorld plus a second player watching, with
// a narration recorder installed. The fight runs on the wired engine and
// callbacks, so every report comes from a production delivery site.
func deathNarrationFight(t *testing.T) (*World, *Player, *Player, *MobInstance, *combatNarrationRecorder, map[string]string) {
	t.Helper()
	oldRoller := combat.GetRoller()
	t.Cleanup(func() { combat.SetRoller(oldRoller) })
	combat.SetRoller(combat.NewSeededRoller(3))
	w, god, mob, _, messages := secondDeathWorld(t)
	watcher := NewPlayer(2, "Watcher", 1001)
	if err := w.AddPlayer(watcher); err != nil {
		t.Fatal(err)
	}
	recorder := &combatNarrationRecorder{report: map[string][]CombatNarration{}}
	w.OutOfBand = recorder
	// Production adds per-receiver delivery and wires the engine's own callback
	// table (session/manager.go).
	cb := combat.GetCallbacks()
	cb.BroadcastPerReceiver = func(room int, render func(combat.Combatant) string, exclude []combat.Combatant) {
		for _, p := range w.GetPlayersInRoom(room) {
			if !slices.Contains(exclude, combat.Combatant(p)) {
				p.SendMessage(render(p))
			}
		}
	}
	w.combatEngine.(*combat.CombatEngine).SetCallbacks(cb)
	return w, god, watcher, mob, recorder, messages
}

// reportedOnce requires exactly one report to name containing text, of kind,
// and that the player was sent that line exactly once.
func reportedOnce(t *testing.T, r *combatNarrationRecorder, messages map[string]string, name, kind, text string) {
	t.Helper()
	var found []CombatNarration
	for _, n := range r.reports(name) {
		if strings.Contains(n.Text, text) {
			found = append(found, n)
		}
	}
	if len(found) != 1 || found[0].Kind != kind {
		t.Fatalf("%s: reports of %q = %+v, want one of kind %q (all: %+v)", name, text, found, kind, r.reports(name))
	}
	if got := strings.Count(messages[name], text); got != 1 {
		t.Fatalf("%s: delivered %q %d times, want 1: %q", name, text, got, messages[name])
	}
}

func notReported(t *testing.T, r *combatNarrationRecorder, name, text string) {
	t.Helper()
	if slices.ContainsFunc(r.reports(name), func(n CombatNarration) bool { return strings.Contains(n.Text, text) }) {
		t.Fatalf("%s was reported a line it was not sent (%q): %+v", name, text, r.reports(name))
	}
}

func TestCombatNarrationMobDeathOnEveryKillPath(t *testing.T) {
	kills := map[string]func(*testing.T, *World, *Player, *MobInstance){
		"melee": func(t *testing.T, w *World, god *Player, mob *MobInstance) {
			ce := w.combatEngine.(*combat.CombatEngine)
			if err := ce.StartCombat(god, mob); err != nil {
				t.Fatal(err)
			}
			if err := ce.PerformDeferredInitialAttack(god, mob); err != nil {
				t.Fatal(err)
			}
		},
		"skill": func(t *testing.T, w *World, god *Player, mob *MobInstance) {
			w.ApplySkillDamage(god, mob, 60, SkillKickNum)
		},
		"spell": func(t *testing.T, w *World, god *Player, mob *MobInstance) {
			w.DoSpellDamage(god, mob, 60, "hellfire")
		},
	}
	for name, kill := range kills {
		t.Run(name, func(t *testing.T) {
			w, god, watcher, mob, r, messages := deathNarrationFight(t)
			kill(t, w, god, mob)
			if mob.IsAlive() {
				t.Fatalf("the mob survived at %d HP", mob.GetHP())
			}
			for _, p := range []*Player{god, watcher} {
				reportedOnce(t, r, messages, p.Name, CombatNarrationDeath, "Fish is dead!  R.I.P.")
			}
		})
	}
}

// A report carries the receiver's own rendering: a watcher who cannot see the
// victim is told "Someone", never the name.
func TestCombatNarrationDeathKeepsVisibility(t *testing.T) {
	w, god, watcher, mob, r, messages := deathNarrationFight(t)
	mob.SetAffected(affInvisible)
	w.ApplySkillDamage(god, mob, 60, SkillKickNum)
	reportedOnce(t, r, messages, watcher.Name, CombatNarrationDeath, "Someone is dead!  R.I.P.")
	notReported(t, r, watcher.Name, "Fish")
	notReported(t, r, watcher.Name, "fish")
}

func TestCombatNarrationAutogoldGoesToItsRecipient(t *testing.T) {
	w, god, watcher, mob, r, messages := deathNarrationFight(t)
	god.AutoGold = true
	mob.SetGold(50)
	w.ApplySkillDamage(god, mob, 60, SkillKickNum)
	reportedOnce(t, r, messages, god.Name, CombatNarrationLoot, "You loot 50 gold from the corpse.")
	reportedOnce(t, r, messages, watcher.Name, CombatNarrationLoot, "loots some gold from the corpse of")
	notReported(t, r, watcher.Name, "You loot")
}

func TestCombatNarrationPlayerDeathAndWounds(t *testing.T) {
	t.Run("death", func(t *testing.T) {
		w, god, watcher, mob, r, messages := deathNarrationFight(t)
		// The mortal dies: an immortal victim takes no damage (fight.c).
		watcher.SetHealth(1)
		w.ApplySkillDamage(mob, watcher, 60, SkillKickNum)
		reportedOnce(t, r, messages, watcher.Name, CombatNarrationDeath, "You are dead!  Sorry...")
		reportedOnce(t, r, messages, god.Name, CombatNarrationDeath, "Watcher is dead!  R.I.P.")
		notReported(t, r, watcher.Name, "Watcher is dead")
	})
	t.Run("incapacitated", func(t *testing.T) {
		w, god, watcher, mob, r, messages := deathNarrationFight(t)
		watcher.SetHealth(1)
		w.ApplySkillDamage(mob, watcher, 6, SkillKickNum)
		reportedOnce(t, r, messages, watcher.Name, CombatNarrationCondition, "You are incapacitated")
		reportedOnce(t, r, messages, god.Name, CombatNarrationCondition, "Watcher is incapacitated")
		notReported(t, r, god.Name, "You are incapacitated")
	})
	t.Run("hurt and bleeding", func(t *testing.T) {
		w, _, watcher, mob, r, messages := deathNarrationFight(t)
		watcher.MaxHealth = 100
		watcher.SetHealth(60)
		w.ApplySkillDamage(mob, watcher, 40, SkillKickNum)
		reportedOnce(t, r, messages, watcher.Name, CombatNarrationCondition, "That really did HURT!")
		reportedOnce(t, r, messages, watcher.Name, CombatNarrationCondition, "stop BLEEDING")
	})
}

// Mob fighter skills have their own position arms (spec_fighter.go).
func TestCombatNarrationMobSkillDeath(t *testing.T) {
	w, god, watcher, mob, r, messages := deathNarrationFight(t)
	w.emitMobSkillSurvival(mob, watcher, 10, combat.PosDead)
	reportedOnce(t, r, messages, watcher.Name, CombatNarrationDeath, "You are dead!  Sorry...")
	reportedOnce(t, r, messages, god.Name, CombatNarrationDeath, "Watcher is dead!  R.I.P.")
}

func TestCombatNarrationAutosplitReportsEachRecipient(t *testing.T) {
	w, god, watcher, mob, r, messages := deathNarrationFight(t)
	god.AutoGold, god.AutoSplit = true, true
	w.awardGroupKillGold(god, mob, "a fish", 50, 1001, god, true,
		[]combat.Combatant{god, watcher}, 2, god)
	reportedOnce(t, r, messages, god.Name, CombatNarrationLoot, "You loot 50 coins")
	reportedOnce(t, r, messages, god.Name, CombatNarrationLoot, "You share 25 gold with Watcher.")
	reportedOnce(t, r, messages, watcher.Name, CombatNarrationLoot, "splits some gold with you, you get 25.")
	notReported(t, r, watcher.Name, "You share")
}

// Normal melee has its own copy of damage()'s default arm in the engine.
func TestCombatNarrationMeleeConditionLines(t *testing.T) {
	w, _, watcher, mob, r, messages := deathNarrationFight(t)
	watcher.MaxHealth = 100
	mob.MaxHP = 1000
	mob.SetHealth(1000)
	watcher.SetHealth(20)
	ce := w.combatEngine.(*combat.CombatEngine)
	if err := ce.StartCombat(mob, watcher); err != nil {
		t.Fatal(err)
	}
	for range 40 {
		ce.PerformRound()
		if strings.Contains(messages[watcher.Name], "stop BLEEDING") {
			break
		}
		watcher.SetHealth(20)
	}
	reportedOnce(t, r, messages, watcher.Name, CombatNarrationCondition, "stop BLEEDING")
}
