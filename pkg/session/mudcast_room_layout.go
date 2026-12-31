package session

import (
	"strings"

	"github.com/zax0rz/darkpawns/pkg/game"
)

// Line layout for the stream's room text (mudcastRoomText). It arranges the
// strings a RoomView already carries the way the game writes them; it derives
// nothing the view does not hold. The exit line and the sanctuary lines are
// laid out here for the same reason: each is written from a detail the view
// already resolved for this viewer, never from the room or the mobile.

// mudcastRoomObjectWidth is the width list_obj_to_char pads a room object's
// text to (%-63s, src/oc.c:111-112).
const mudcastRoomObjectWidth = 63

// mudcastRoomBlock renders one view entry as painted, CRLF-terminated lines.
// Spaces and tabs are kept as stored: the game does not trim them. Trailing
// line breaks are dropped, and an entry with nothing but white space after
// sanitizing is left out, so no bare colour is emitted.
//
// width pads the whole entry with spaces, counted in bytes as C's %-63s
// counts them (the text is Latin-1, so Go's rune-counting verb would not do).
// An entry that spans lines is painted line by line, for viewers that render
// each line on its own (see mudcastInkLine).
func mudcastRoomBlock(ink mudcastInk, text string, width int) string {
	text = strings.TrimRight(mudcastSanitize(text), "\r\n")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\n", "\r\n")
	if pad := width - len(text); pad > 0 {
		text += strings.Repeat(" ", pad)
	}
	var b strings.Builder
	for line := range strings.SplitSeq(text, "\r\n") {
		if line != "" {
			b.WriteString(mudcastInkLine(ink, line))
		}
		b.WriteString("\r\n")
	}
	return b.String()
}

// mudcastAutoExitsText is do_auto_exits' line for a list the view already
// filtered for this viewer (game.AutoExitsView): "[ Exits: ", each direction
// and one space, then "]", a closed one in parentheses, and C's "None! "
// when nothing is listed (src/act.informative.c:663-680). A list entry names
// a direction and holds nothing else, so there is nothing else to write; the
// direction is sanitized like every string the view carries.
//
// At complete colour the game paints an immortal-only closed exit's
// parentheses red (CCRED, C_CMP). The stream does not: its room palette is
// the three inks, and the parentheses already say closed.
func mudcastAutoExitsText(exits []game.ExitView) string {
	var list strings.Builder
	for _, exit := range exits {
		direction := mudcastSanitize(exit.Direction)
		if exit.Closed {
			direction = "(" + direction + ")"
		}
		list.WriteString(direction)
		list.WriteString(" ")
	}
	entries := list.String()
	if entries == "" {
		entries = "None! "
	}
	return "[ Exits: " + entries + "]"
}

// mudcastSanctuaryAuras renders, in the view's order, the sanctuary lines
// the view records for the mobile at index mob of Mobs, in the occupants'
// ink: C sends each inside the character list's CCYEL
// (src/act.informative.c:527-543, 613-625, 823-833). Only
// game.MobAuraSanctuary is rendered; an entry of any other kind adds
// nothing. The caller asks for a mobile whose own line it has just written,
// and an entry is rendered only for the index it names, so a line never
// reaches the stream without the mobile it belongs to.
func mudcastSanctuaryAuras(view *game.RoomView, mob int) string {
	var b strings.Builder
	for _, aura := range view.MobAuras {
		if aura.Mob != mob || aura.Kind != game.MobAuraSanctuary {
			continue
		}
		b.WriteString(mudcastRoomBlock(mudcastInkOccupant, aura.Text, 0))
	}
	return b.String()
}
