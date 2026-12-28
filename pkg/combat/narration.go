package combat

// Structural combat narration seam.
//
// The engine already renders every fight line per recipient, because C's
// act() substitutes $n/$N through PERS() for each body it delivers to
// (src/comm.c act(); DP-1481 shape 3). These helpers report each line at the
// moment it is delivered, to the body it is delivered to, as a typed event.
//
// They add no output, draw nothing from the roller (R3) and never change the
// bytes a player receives (R1): a wrapped render closure returns exactly what
// the original returned, and narratedSelfLine applies the same gate
// sendColorBracketed does.
//
// This is not a text tee. Nothing here reads a session's output stream; a
// line is reported only from the sites that author combat narration
// (dam_message, skill_message and damage()'s position and default arms).

// Combat line kinds: one per thing a line establishes.
const (
	CombatLineDamage = "damage"
	CombatLineMiss   = "miss"
	CombatLineDeath  = "death"

	// CombatLineCondition is a wound, pain or position change.
	CombatLineCondition = "condition"
)

// CombatLineEvent is one combat narration line as delivered to Receiver.
type CombatLineEvent struct {
	Kind     string
	Attacker Combatant // nil for a line with no attacker (a death line)
	Victim   Combatant // nil for a line with no victim
	// Line is the exact text delivered to Receiver: the engine's own
	// per-recipient rendering, so a name the receiver cannot see is already
	// "someone" in it.
	Line string
}

// cbCombatLine reports one delivered line to the game layer. A nil receiver
// is the engine-less fallback's render(nil), which delivers to nobody.
func cbCombatLine(receiver Combatant, ev CombatLineEvent) {
	if receiver == nil || ev.Line == "" {
		return
	}
	if cb := callbacks; cb != nil && cb.CombatLine != nil {
		cb.CombatLine(receiver, ev)
	}
}

// narratedRoomRender wraps a per-recipient room render so that every delivery
// the funnel makes from it is reported first. The game layer's
// BroadcastPerReceiver calls render(to) once per body it delivers to and
// sends what it returns, so one report equals one delivered line.
func narratedRoomRender(attacker, victim Combatant, kind string, render func(to Combatant) string) func(to Combatant) string {
	if cb := callbacks; cb == nil || cb.CombatLine == nil {
		return render
	}
	return func(to Combatant) string {
		line := render(to)
		cbCombatLine(to, CombatLineEvent{Kind: kind, Attacker: attacker, Victim: victim, Line: line})
		return line
	}
}

// deathRoomFormat is damage()'s room line for POS_DEAD (src/fight.c:1582).
const deathRoomFormat = "$n is dead!  R.I.P."

// RoomActKind classifies an ActRoom format for the narration report.
func RoomActKind(format string) string {
	if format == deathRoomFormat {
		return CombatLineDeath
	}
	return CombatLineCondition
}

// sendNarrated delivers one of the body's own condition or death lines and
// reports it.
func sendNarrated(body Combatant, kind, line string) {
	sendCombatMessage(body, line)
	cbCombatLine(body, CombatLineEvent{Kind: kind, Victim: body, Line: line})
}

// narratedSelfLine reports a direct TO_CHAR / TO_VICT line that
// sendColorBracketed has just delivered: same gate, an empty message or a
// body act()'s SENDOK refuses (skill_messages.go sendColorBracketed).
func narratedSelfLine(body, attacker, victim Combatant, kind, line string, toSleep bool) {
	if line == "" || !skillActSendOK(body, toSleep) {
		return
	}
	cbCombatLine(body, CombatLineEvent{Kind: kind, Attacker: attacker, Victim: victim, Line: line})
}
