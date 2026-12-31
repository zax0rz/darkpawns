package game

import (
	"slices"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
)

// The engine's tone rides the game layer's report unchanged (R4: the report
// restates, it does not derive), and the game layer's own combat lines carry
// none because C colours none of them.

func TestCombatNarrationCarriesTheEngineTone(t *testing.T) {
	recorder := &combatNarrationRecorder{report: map[string][]CombatNarration{}}
	w, players := narrationWorld(t, recorder)
	watcher := players["Watcher"]
	w.combatLine(watcher, combat.CombatLineEvent{Kind: CombatNarrationDamage, Tone: combat.CombatToneOutgoing, Line: "You pound the rat.\r\n"})
	w.combatLine(watcher, combat.CombatLineEvent{Kind: CombatNarrationDamage, Tone: combat.CombatToneIncoming, Line: "A rat hits you.\r\n"})
	w.combatLine(watcher, combat.CombatLineEvent{Kind: CombatNarrationCondition, Tone: combat.CombatToneWounded, Line: "You wish that your wounds would stop BLEEDING so much!\r\n"})
	w.combatLine(watcher, combat.CombatLineEvent{Kind: CombatNarrationDeath, Line: "A rat is dead!  R.I.P.\r\n"})
	w.narrateCombat(watcher, CombatNarrationXP, "You receive 3 experience points.\r\n")
	w.sendNarrated(watcher, CombatNarrationLoot, "You loot 5 gold from the corpse.\r\n")

	want := []CombatNarration{
		{Kind: CombatNarrationDamage, Tone: combat.CombatToneOutgoing, Text: "You pound the rat.\r\n"},
		{Kind: CombatNarrationDamage, Tone: combat.CombatToneIncoming, Text: "A rat hits you.\r\n"},
		{Kind: CombatNarrationCondition, Tone: combat.CombatToneWounded, Text: "You wish that your wounds would stop BLEEDING so much!\r\n"},
		{Kind: CombatNarrationDeath, Tone: combat.CombatToneNone, Text: "A rat is dead!  R.I.P.\r\n"},
		{Kind: CombatNarrationXP, Tone: combat.CombatToneNone, Text: "You receive 3 experience points.\r\n"},
		{Kind: CombatNarrationLoot, Tone: combat.CombatToneNone, Text: "You loot 5 gold from the corpse.\r\n"},
	}
	if got := recorder.reports("Watcher"); !slices.Equal(got, want) {
		t.Fatalf("reported %+v, want %+v", got, want)
	}
}

// kick is the kick command's damage call: skill damage with skill_message
// behind it, as every skill command runs it (pkg/command/skill_commands.go,
// ApplySkillDamageWithMessage).
func kick(w *World, attacker, victim combat.Combatant, dam int) {
	w.ApplySkillDamageWithMessage(attacker, victim, dam, SkillKickNum, func(dam int) {
		combat.EmitSkillMessage(dam, attacker, victim, SkillKickNum, attacker.GetRoom())
	})
}

// wiredNarrationFight is deathNarrationFight with the session manager's
// message wiring (session/manager.go SetCombatMessageFunc), which that
// fixture leaves out: an attacker's and a victim's own copies of an attack
// line reach a player's descriptor, and skill_message has its corpus.
func wiredNarrationFight(t *testing.T) (*World, *Player, *Player, *MobInstance, *combatNarrationRecorder, map[string]string) {
	t.Helper()
	w, god, watcher, mob, r, messages := deathNarrationFight(t)
	cb := combat.GetCallbacks()
	cb.SendToChar = func(body combat.Combatant, msg string) {
		if p, ok := body.(*Player); ok && p != nil {
			w.MessageSink(p.GetName(), []byte(msg))
		}
	}
	corpus, err := combat.LoadEmbeddedFightMessages()
	if err != nil {
		t.Fatalf("load embedded fight messages: %v", err)
	}
	combat.InitFightMessages(cb, corpus)
	w.combatEngine.(*combat.CombatEngine).SetCallbacks(cb)
	combat.SetCallbacks(cb)
	return w, god, watcher, mob, r, messages
}

// On the wired engine, every report's tone is the one C gives the copy that
// player received: the attacker's own line is the attacker's (yellow), the
// victim's own line the victim's (red), the wound red, and what the room
// hears, the experience and the gold uncolored. The stream reads the tone and
// compares nobody with the fight.
func TestCombatNarrationToneOnTheWiredEngine(t *testing.T) {
	t.Run("the attacker", func(t *testing.T) {
		w, god, watcher, mob, r, messages := wiredNarrationFight(t)
		kick(w, god, mob, 60)
		if mob.IsAlive() {
			t.Fatalf("fixture: the mob survived at %d HP", mob.GetHP())
		}
		reports := r.reports(god.Name)
		if len(reports) == 0 {
			t.Fatalf("the attacker was reported nothing: %q", messages[god.Name])
		}
		// First delivered is the attacker's own copy of the kick, a killing
		// blow: C colours the die arm like a hit (fight.c:1049-1057).
		own := reports[0]
		if own.Tone != combat.CombatToneOutgoing || (own.Kind != CombatNarrationDeath && own.Kind != CombatNarrationDamage) {
			t.Fatalf("the attacker's own copy is %+v, want the killing blow with the outgoing tone", own)
		}
		if strings.Count(messages[god.Name], own.Text) != 1 {
			t.Fatalf("the attacker's own copy %q did not reach the attacker once: %q", own.Text, messages[god.Name])
		}
		for _, n := range reports {
			if n.Tone != combat.CombatToneOutgoing && n.Tone != combat.CombatToneNone {
				t.Fatalf("the attacker was reported a victim's or a wounded tone: %+v", n)
			}
		}
		// The room's line of the same blow, to the attacker and a watcher alike.
		reportedOnce(t, r, messages, god.Name, CombatNarrationDeath, "Fish is dead!  R.I.P.")
		reportedOnce(t, r, messages, watcher.Name, CombatNarrationDeath, "Fish is dead!  R.I.P.")
		for _, n := range r.reports(watcher.Name) {
			if n.Tone != combat.CombatToneNone {
				t.Fatalf("a watcher was reported tone %d, want none: %+v", n.Tone, n)
			}
		}
	})
	t.Run("the victim and the wound", func(t *testing.T) {
		w, _, watcher, mob, r, messages := wiredNarrationFight(t)
		watcher.MaxHealth = 100
		watcher.SetHealth(60)
		kick(w, mob, watcher, 40)
		// Each report is a line the watcher was sent exactly once.
		reportedOnce(t, r, messages, watcher.Name, CombatNarrationCondition, "That really did HURT!")
		reportedOnce(t, r, messages, watcher.Name, CombatNarrationCondition, "stop BLEEDING")

		var own, hurt, wound int
		for _, n := range r.reports(watcher.Name) {
			switch {
			case strings.Contains(n.Text, "stop BLEEDING"):
				wound++
				if n.Tone != combat.CombatToneWounded {
					t.Fatalf("the wound carries tone %d, want wounded: %+v", n.Tone, n)
				}
			case strings.Contains(n.Text, "That really did HURT!"):
				hurt++
				if n.Tone != combat.CombatToneNone {
					t.Fatalf("the pain line carries tone %d, C sends it uncolored: %+v", n.Tone, n)
				}
			case n.Tone == combat.CombatToneIncoming:
				own++
				if strings.Count(messages[watcher.Name], n.Text) != 1 {
					t.Fatalf("the victim's own copy %q did not reach the victim once: %q", n.Text, messages[watcher.Name])
				}
			case n.Tone != combat.CombatToneNone:
				t.Fatalf("the victim was reported tone %d: %+v", n.Tone, n)
			}
		}
		if own != 1 || hurt != 1 || wound != 1 {
			t.Fatalf("the victim's reports: %d own copies, %d pain lines, %d wounds; want 1, 1, 1: %+v",
				own, hurt, wound, r.reports(watcher.Name))
		}
	})
}
