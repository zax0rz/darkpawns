package session

import (
	"strconv"
	"strings"
)

// Render helper for the stream's inventory. This file is the rendering
// lane's: it may change how the list is laid out, and it owns nothing else.
//
// What it receives is the privacy lane's typed list (mudcastInventoryEntry,
// mudcast_inventory.go): a count and one name per line. It has no player and
// no game object to read, so a change here can change the layout and
// nothing about what is described. Keep it that way: a layout that needs
// another field needs the privacy lane to add it to the entry first.
//
// The layout must keep to:
//
//   - plain text. No colour and no other escape sequence: do_inventory paints
//     nothing, and mudcastInventoryStyled strips whatever else is here.
//   - one line per entry, each ending in CRLF, and no text other than the
//     entries and the fixed strings written here. The player wrote none of
//     it, so none of it is a place for anything read from the game.
//
// The inventory command's own shape is the model (do_inventory,
// src/act.informative.c:1460-1467, and C's oc_show_list): the line it opens
// with, then the " Num  Item" columns with the count right-aligned in two.
// The table head, its rule and the Encumbrance column are left out: they
// announce a weight the stream does not carry. The game's "Nothing." ends an
// empty list (list_obj_to_char, :286).
//
// mudcastInventoryStyled is the layout as it is published: the pane's default
// colour, with the Num column's leading pad kept, so counts stay aligned.
func mudcastInventoryStyled(entries []mudcastInventoryEntry) mudcastStyledText {
	return mudcastStyleLines("", mudcastInventoryText(entries))
}

// mudcastInventoryText lays out the stream's inventory.
func mudcastInventoryText(entries []mudcastInventoryEntry) string {
	var b strings.Builder
	b.WriteString("You are carrying:\r\n")
	if len(entries) == 0 {
		b.WriteString("Nothing.\r\n")
		return b.String()
	}
	for _, entry := range entries {
		count := strconv.Itoa(max(entry.Count, 1))
		if len(count) < 2 {
			count = " " + count
		}
		b.WriteString(" " + count + "   " + entry.Name + "\r\n")
	}
	return b.String()
}
