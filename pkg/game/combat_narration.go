package game

import (
	"github.com/zax0rz/darkpawns/pkg/combat"
)

// Structural combat narration: typed copies of the combat lines a player was
// just sent, for a transport to restate out of band. It follows the
// out-of-band contract (OutOfBandObserver): every report is made after, and
// never instead of, the C-faithful text, and it only restates what the player
// was just shown. A line reaches a player through the engine's own
// per-recipient rendering, so a name that player cannot see is already
// "someone" in it (DP-1481 shape 3); nothing here re-derives a name.
//
// The report carries no raw command input and no output: only lines authored
// by the combat message sites (combat/narration.go) and the kill-experience
// and death-cry sites below.

// Combat narration kinds.
const (
	CombatNarrationDamage = "damage"
	CombatNarrationMiss   = "miss"
	CombatNarrationDeath  = "death"
	CombatNarrationXP     = "xp"
	CombatNarrationLevel  = "level"

	CombatNarrationCondition = "condition"
	CombatNarrationLoot      = "loot"
)

// CombatNarration is one combat line as the player received it. Tone is the
// colour the game gave that player's copy of it (combat.CombatLineTone):
// decided where the line was delivered and copied here, never inferred
// from the text or from who was fighting whom.
type CombatNarration struct {
	Kind string
	Tone combat.CombatLineTone
	Text string
}

// CombatNarrationObserver receives each player's combat lines. Optional: an
// OutOfBandObserver that does not implement it gets no reports.
type CombatNarrationObserver interface {
	CombatLine(p *Player, n CombatNarration)
}

func (w *World) combatNarrator() CombatNarrationObserver {
	if o, ok := w.outOfBand().(CombatNarrationObserver); ok {
		return o
	}
	return nil
}

// combatLine is the combat engine's CombatLine callback. It runs on the
// violence pulse, inside the engine's delivery funnel; it reads the observer
// and reports, nothing else.
func (w *World) combatLine(receiver combat.Combatant, ev combat.CombatLineEvent) {
	observer := w.combatNarrator()
	if observer == nil {
		return
	}
	p, ok := combatPlayer(receiver)
	if !ok {
		return
	}
	observer.CombatLine(p, CombatNarration{Kind: ev.Kind, Tone: ev.Tone, Text: ev.Line})
}

// narrateCombat reports one line the game layer has just sent body, through
// the same gate the engine's reports pass. body must be the line's recipient.
// The line carries no colour in C (experience, gold, levels, death cries), so
// its tone is none.
func (w *World) narrateCombat(body combat.Combatant, kind, line string) {
	observer := w.combatNarrator()
	if observer == nil || line == "" {
		return
	}
	p, ok := combatPlayer(body)
	if !ok {
		return
	}
	observer.CombatLine(p, CombatNarration{Kind: kind, Text: line})
}

// sendNarrated delivers body its own line and reports it, without colour:
// the game layer's own combat lines (loot, party gold) have none in C.
func (w *World) sendNarrated(body combat.Combatant, kind, line string) {
	combatSendMessage(body, line)
	w.narrateCombat(body, kind, line)
}

// narrateCombatAct delivers an act() line exactly as Act does and reports
// each delivered copy to its recipient. It is Act's own delivery
// (actDeliver with Act's sink), so the player bytes are Act's.
func (w *World) narrateCombatAct(hideInvisible bool, ch, vict Actor, format string, actType int, kind string) {
	observer := w.combatNarrator()
	if observer == nil {
		Act(w, hideInvisible, ch, vict, nil, nil, format, "", actType)
		return
	}
	actDeliver(w, hideInvisible, ch, vict, nil, nil, format, "", actType, func(to Actor, line string) {
		sendActLineWithWorld(w, to, line)
		if p, ok := to.(*Player); ok && p != nil {
			observer.CombatLine(p, CombatNarration{Kind: kind, Text: line})
		}
	})
}
