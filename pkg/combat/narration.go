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

// CombatLineTone is the colour the game gives a delivered line's copy, as
// the site that delivered it reports it. C brackets the attacker's own copy
// of a hit, a miss or a killing blow in CCYEL/CCNRM and the victim's own
// copy in CCRED/CCNRM (src/fight.c:1001-1014, 1049-1087). The room's copy,
// the god_msg arm (:1039-1043, the immortal victim) and every other line
// of damage() carry none, except the wounded-band line, whose CCRED/CCNRM
// are part of its own string (:1595-1596).
//
// It is the site's knowledge, not something to read back: neither the
// wording nor "was the receiver the attacker or the victim" tells the
// god_msg arm from the others, and a self-inflicted hit delivers both the
// yellow and the red copy to one body. A transport that restates the line
// paints it from this; whether the player itself saw the colour is the
// player's own colour level (CCYEL(ch, C_CMP)), not a property of the line.
type CombatLineTone uint8

const (
	// CombatToneNone is a line the game sends without colour.
	CombatToneNone CombatLineTone = iota
	// CombatToneOutgoing is the attacker's own copy, inside CCYEL/CCNRM.
	CombatToneOutgoing
	// CombatToneIncoming is the victim's own copy, inside CCRED/CCNRM.
	CombatToneIncoming
	// CombatToneWounded is damage()'s wounded-band line to the victim, red
	// at C_SPR with the escapes inside the string (src/fight.c:1593-1597).
	CombatToneWounded
)

// CombatLineEvent is one combat narration line as delivered to Receiver.
type CombatLineEvent struct {
	Kind     string
	Tone     CombatLineTone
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
// sends what it returns, so one report equals one delivered line. A room
// copy carries no colour in C, so every report it makes is CombatToneNone.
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
// reports it with the colour the game gives it. Of damage()'s own lines only
// the wounded-band one has any (CombatToneWounded, the two sites that send
// BleedLine); every other caller passes CombatToneNone.
func sendNarrated(body Combatant, tone CombatLineTone, kind, line string) {
	sendCombatMessage(body, line)
	cbCombatLine(body, CombatLineEvent{Kind: kind, Tone: tone, Victim: body, Line: line})
}

// narratedSelfLine reports a direct TO_CHAR / TO_VICT line that
// sendColorBracketed has just delivered: same gate, an empty message or a
// body act()'s SENDOK refuses (skill_messages.go sendColorBracketed). tone is
// the colour that call bracketed the line with: the attacker's copy is
// CombatToneOutgoing and the victim's CombatToneIncoming, except in
// skill_message's god_msg arm, which C sends uncolored.
func narratedSelfLine(body, attacker, victim Combatant, kind, line string, toSleep bool, tone CombatLineTone) {
	if line == "" || !skillActSendOK(body, toSleep) {
		return
	}
	cbCombatLine(body, CombatLineEvent{Kind: kind, Tone: tone, Attacker: attacker, Victim: victim, Line: line})
}
