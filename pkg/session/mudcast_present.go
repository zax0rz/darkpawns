package session

import (
	"strings"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/screen"
)

// Combat, prompt and equipment presentation for a MUDcast stream: the game's
// own colours and spacing, put on text that is already approved for the
// stream. Nothing here decides whether a line may be published; every gate
// stays in the capture lane (captureMUDcastStyled, mudcast_policy.go).

// mudcastStyledText is stream text whose only escape sequences are the
// palette's. The field is unexported and only the renderers in this file and
// mudcast_stats.go fill it, each after sanitizing the game text it was
// given. The capture lane does not rely on that: it checks the text against
// the palette once more before the frame is queued (mudcastTrustedStreamText)
// and drops what fails.

type mudcastStyledText struct{ text string }

// mudcastCombatTone is how the game colours one combat line for the player it
// was sent to. It comes from the delivery site (combat.CombatLineTone, by way
// of game.CombatNarration), never from the wording and never from comparing
// the broadcaster with the fight's attacker and victim.
type mudcastCombatTone uint8

const (
	// mudcastToneNeutral is a line the game sends without colour: what others
	// in the room do, "$n is dead!", experience, gold, levels and positions,
	// and skill_message's god_msg arm.
	mudcastToneNeutral mudcastCombatTone = iota
	// mudcastToneOutgoing is the attacker's own copy, inside CCYEL/CCNRM
	// (src/fight.c:1001-1006, 1049-1082).
	mudcastToneOutgoing
	// mudcastToneIncoming is the victim's own copy, inside CCRED/CCNRM
	// (src/fight.c:1009-1014, 1054-1087).
	mudcastToneIncoming
	// mudcastToneWounded is damage()'s wounded-band line, whose CCRED/CCNRM
	// are part of the string itself (src/fight.c:1595-1596).
	mudcastToneWounded
)

// The bytes are C's own (src/screen.h:32-38 by way of pkg/screen). As in the
// room view, the stream paints whatever the broadcaster's colour level is,
// since the pane is the viewer's; what it will not do is paint a copy the
// game leaves uncolored for everyone, which is what the tone says.
var mudcastToneSGR = [...]string{
	mudcastToneNeutral:  "",
	mudcastToneOutgoing: screen.KYEL,
	mudcastToneIncoming: screen.KRED,
	mudcastToneWounded:  screen.KRED,
}

// mudcastCombatToneOf reads a narration's tone from its typed field. A tone
// the stream does not know renders neutral: an engine that grew a tone would
// have its lines published uncolored until the stream learns it, never in a
// colour nobody chose for it.
func mudcastCombatToneOf(n game.CombatNarration) mudcastCombatTone {
	switch n.Tone {
	case combat.CombatToneOutgoing:
		return mudcastToneOutgoing
	case combat.CombatToneIncoming:
		return mudcastToneIncoming
	case combat.CombatToneWounded:
		return mudcastToneWounded
	}
	return mudcastToneNeutral
}

// mudcastStyleCombat renders one combat narration: sanitized, each non-empty
// line painted in tone, and every line ended with one CRLF. Spaces and blank
// lines inside the text are kept; an all-blank text renders as nothing.
//
// The game's CCNRM follows the line's CRLF. The stream closes the colour
// before it, as mudcastInkLine does and for the same reason; every printed
// character keeps the colour the game gave it.
func mudcastStyleCombat(tone mudcastCombatTone, text string) mudcastStyledText {
	return mudcastStyleLines(mudcastToneSGR[tone], text)
}

// mudcastStyleLines renders text as the stream prints it, in one colour: the
// game's own shape of label, padding and blank line, every line ended with
// CRLF. It is the one place a lane's text meets the palette.
//
// The whole text is sanitized before anything else happens to it, so a
// string sequence opened on one line cannot run past the line break and
// reappear as text on the next, and no byte of the text can complete an
// escape the palette opened. Line breaks are then C's either way round
// (CRLF or its "\n\r"), a lone LF and a lone CR; trailing ones are dropped;
// an interior blank line stays a bare CRLF. Each non-empty line is painted
// and closed before its line break, for viewers that render a line on its
// own (mudcastInkLine). A text with nothing but white space renders as
// nothing, so no bare colour is ever emitted.
func mudcastStyleLines(sgr, text string) mudcastStyledText {
	text = mudcastSanitize(text)
	if strings.TrimSpace(text) == "" {
		return mudcastStyledText{}
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\n\r", "\n"), "\r", "\n")
	text = strings.TrimRight(text, "\n")
	var b strings.Builder
	for line := range strings.SplitSeq(text, "\n") {
		if sgr != "" && strings.TrimSpace(line) != "" {
			line = sgr + line + mudcastInkReset
		}
		b.WriteString(line)
		b.WriteString("\r\n")
	}
	return mudcastStyledText{b.String()}
}

// mudcastPromptName is a body's name as player sees it, safe to place inside
// the one-line prompt.
func mudcastPromptName(body combat.Combatant, player *game.Player) string {
	return strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").
		Replace(mudcastSanitize(game.PersName(body, player)))
}
