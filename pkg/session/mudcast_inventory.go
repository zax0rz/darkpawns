package session

import (
	"strings"

	"github.com/zax0rz/darkpawns/pkg/game"
)

// Typed inventory for a MUDcast stream: what the broadcaster's own character
// carries, reduced to a list the game can name safely. This file is the
// privacy lane's: which items are listed and what each may be called is
// decided here. How the list is laid out is the rendering lane's, in
// mudcast_inventory_render.go, which receives the typed entries below and
// nothing else, so a layout change cannot widen what leaves.
//
// The category is "inventory" (MUDcastEventInventory). It is off in the
// first-run policy and off in the Mudlet package's defaults, and a stream
// carries it only when the operator's policy and the player's own request
// both say so (MUDcastPolicy.Narrow). captureMUDcastStyled then applies the
// gates every event passes: own non-switched body, mask neither map nor
// blackout, not in a private room, checked against the palette.
//
// Why an item is named by its prototype and not as the player sees it.
// GetShortDesc is not a world string: several parts of the game rewrite one
// instance's name at run time, with text the stream has no category for.
//
//   - The mold skill writes the player's own free text into it
//     (pkg/game/skill_special.go, DoMold). Relaying it would publish an
//     unclassified string under a category that promises item names, and
//     would put arbitrary player text on the stream without the consent the
//     say category carries.
//   - Equipping an item that takes its wearer's name writes
//     "<player> name <item>" (pkg/game/item_equipment.go). Looted from its
//     first owner, that is another player's name.
//   - Mobile equipment, Lua table_to_obj and the builder's string command
//     write their own; money, corpses, mail and severed heads are made
//     without a prototype, with amount-shaped strings and the names of the
//     characters they came from.
//
// The prototype's short description is the one name only the world files
// author (pkg/parser/obj.go), the same class of text as the room names,
// occupant names and ground items the room view already restates. So an
// item is named by it, and only while nothing has rewritten the instance's
// name; anything else on the list is carried but not named.
//
// What is never in an entry, whichever way the list is rendered: weight (a
// container's includes its contents, so it would tell how much is inside),
// extra flags and the glow, hum and invisibility annotations, type values,
// keywords, long and extra descriptions, the text written on a note, the
// text of a mail, a mold's name, a container's contents, affects.

const mudcastStatsCatInventory = "inventory"

// mudcastInventoryEntry is one line of the stream's inventory, and the whole
// of what the render helper receives.
type mudcastInventoryEntry struct {
	// Count is how many carried items the line stands for.
	Count int
	// Name is the prototype's short description of those items, or
	// mudcastInventoryUnnamed. One line: it carries no line break and no
	// byte a terminal acts on other than tab.
	Name string
}

// mudcastInventoryUnnamed stands for a carried item the stream does not
// name. It is the game's own word for an item it will not show
// (do_equipment's "Something.", src/act.informative.c:1488).
const mudcastInventoryUnnamed = "Something."

// captureMUDcastStatsInventory streams what p carries, as the stream may
// name it. Call it after the game has printed the inventory command for p,
// so the stream never describes the inventory more often than the player
// asked to see it.
//
// Unless the stream is live for p as the session's own, non-switched
// character and its frozen scope was granted the inventory category, nothing
// is enumerated: with the category off, the default, this reads no item at
// all. captureMUDcastStyled repeats the scope check and applies the rest.
func (s *Session) captureMUDcastStatsInventory(p *game.Player) {
	if !s.mudcastStatsOwnBody(p) || !s.mudcastStreamAllows(mudcastStatsCatInventory) {
		return
	}
	s.captureMUDcastStyled(p, mudcastStatsCatInventory, mudcastInventoryStyled(mudcastInventoryProjectionOf(p)))
}

// mudcastInventoryProjectionOf is the projection captureMUDcastStatsInventory
// reads, as a variable so a test can record when it is consulted: only for
// an own body and a stream granted the category, never otherwise.
var mudcastInventoryProjectionOf = mudcastInventoryProjection

// mudcastStreamAllows reports whether the stream's frozen scope permits a
// captureMUDcastEvent category. It is the scope gate itself (the last check
// in captureMUDcastRendered), and a preview of it for a caller that would
// rather not do work (enumerate an inventory, build a prompt) for an event
// the gate is going to drop. The stream is live for the length of a capture,
// and a pairing freezes the scope for the stream's life, so the answer
// holds from the preview to the gate; every other gate is applied there.
func (s *Session) mudcastStreamAllows(category string) bool {
	if s == nil {
		return false
	}
	s.mudcast.mu.Lock()
	defer s.mudcast.mu.Unlock()
	return s.mudcast.sharing.allows(category)
}

// mudcastInventoryProjection is what p carries as the stream may list it:
// the items of p's inventory (the list the inventory command prints,
// src/act.informative.c:1460-1467) that p can see, each by the name
// mudcastInventoryName allows, identical ones counted together, in the
// order the player's own list shows them. Items p cannot see are left out
// as list_obj_to_char leaves them out (:252). Two items are counted
// together when they are the same prototype and so have one name; the
// player's list also keeps apart items that differ in weight or flags, and
// the stream does not, because it carries neither: its count can be larger
// than the number of lines on the player's screen, never smaller.
//
// An item that is not named gets a line of its own and is never counted
// with another: two unnamed items are not known to be alike.
func mudcastInventoryProjection(p *game.Player) []mudcastInventoryEntry {
	if p == nil {
		return nil
	}
	type group struct {
		vnum int
		name string
	}
	var entries []mudcastInventoryEntry
	named := map[group]int{}
	for _, item := range p.GetInventory() {
		if item == nil || !game.ChCanSeeObj(p, item) {
			continue
		}
		name, ok := mudcastInventoryName(item)
		if !ok {
			entries = append(entries, mudcastInventoryEntry{Count: 1, Name: mudcastInventoryUnnamed})
			continue
		}
		g := group{vnum: item.GetVNum(), name: name}
		if i, seen := named[g]; seen {
			entries[i].Count++
			continue
		}
		named[g] = len(entries)
		entries = append(entries, mudcastInventoryEntry{Count: 1, Name: name})
	}
	// The carrying list is newest first (C obj_to_char), and the game shows
	// it back to front (oc_add_front, then oc_show_list: :273, :281); so
	// does the stream.
	for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
		entries[i], entries[j] = entries[j], entries[i]
	}
	return entries
}

// mudcastInventoryName is the name the stream may give a carried item: its
// prototype's short description, and only that. ok is false for an item
// made without a prototype, one whose name was rewritten on the instance
// (see the file comment), one whose prototype has no name, and one whose
// name would not stay on one line.
func mudcastInventoryName(item *game.ObjectInstance) (name string, ok bool) {
	if item == nil || item.Prototype == nil || item.Runtime.ShortDesc != "" || item.Runtime.ShortDescOverride != "" {
		return "", false
	}
	name = strings.TrimSpace(item.Prototype.ShortDesc)
	if name == "" || mudcastMultiline(name) {
		return "", false
	}
	return name, true
}

// mudcastMultiline reports whether text would not render as one line: it
// has a line break, or a byte a terminal acts on that mudcastSanitize would
// only remove (an escape, another C0 control, DEL, a C1 byte). Tab is kept
// by the sanitizer and here.
func mudcastMultiline(text string) bool {
	for i := 0; i < len(text); i++ {
		if c := text[i]; c == '\n' || c == '\r' || mudcastControlByte(c) {
			return true
		}
	}
	return false
}
