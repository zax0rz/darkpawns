package game

import (
	"fmt"
	"sort"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/screen"
)

// ObservationResult is the game-owned boundary for look-family commands.
// Rules and visibility are resolved here; transports only render Messages and
// translate Room into their existing structured payload.
type ObservationResult struct {
	// Room text mirrors C look_at_room send_to_char, which reaches sleepers.
	roomDelivery bool
	Messages     []ObservationMessage
	Room         *RoomView
	Events       []SemanticEvent
	// viewer is the player a room render (Room != nil) was built for; the
	// renderer reports that room to the out-of-band observer once the text
	// has been delivered.
	viewer *Player
	// door is the exit whose state the text stated (look <direction>); the
	// renderer reports it to the out-of-band observer once the text has been
	// delivered, for the player who asked.
	door *doorNotice
	// linePrefix is text C sent without ending the line (do_description's
	// trailing space). The session ends every message's line, so it is
	// carried onto the start of the next message instead.
	linePrefix string
}

// takeLinePrefix returns and clears the pending line prefix.
func (r *ObservationResult) takeLinePrefix() string {
	prefix := r.linePrefix
	r.linePrefix = ""
	return prefix
}

// ObservationMessage is a deferred act() call. Literal marks world-authored
// descriptions whose '$' bytes must not be interpreted as act substitutions.
// Bare marks control bytes C wrote with no line ending — the escapes that open
// and close the room-content lists (src/act.informative.c:823-833) — so they
// reach the terminal untouched and unframed. Verbatim marks a write C sent
// with send_to_char that a framed act() line could not reproduce
// (writeRoomDescription); it is sent untouched too, and counts as player
// output so the prompt still follows.
// Observation is single-viewer, so every message is routed ToChar.
type ObservationMessage struct {
	Format        string
	Literal       bool
	Raw           bool
	Bare          bool
	Verbatim      bool
	HideInvisible bool
	Actor         Actor
	Target        Actor
	Object        *ObjectInstance
	TargetObject  *ObjectInstance
	Argument      string
}

// SemanticEvent reserves the typed event portion of the result boundary for
// later consumers. Observation is read-only, so current operations emit none.
type SemanticEvent struct {
	Type string
}

// RoomView contains viewer-resolved room facts used by structured clients.
// The WebSocket adapter preserves the existing StateData/RoomState schema.
//
// MobAuras and AutoExits are the details look_at_room shows that the lists
// alone cannot restate. Each is recorded only where the game prints it for
// this viewer, so restating the view cannot show more than the viewer was
// shown; the WebSocket adapter does not translate either.
//
// ItemSources is not a detail but a provenance: Items lists every object the
// viewer can see, by the line the game prints for it, as it always did; the
// source beside each entry says whether that line is world text.
type RoomView struct {
	VNum        int
	Name        string
	Description string
	Exits       []string
	Doors       []DoorView
	Players     []string
	Mobs        []string
	Items       []string
	// ItemSources says, for the entry of Items at the same index, where that
	// line's text came from (ItemTextSource). Both are filled together, one
	// source per item, and a consumer that restates Items to somebody else
	// asks ItemSource for each entry; an index with no recorded source
	// answers ItemTextUnstated.
	ItemSources []ItemTextSource
	// MobAuras are the sanctuary lines the game sent after a listed mobile's
	// own line. A player in the room gets no entry, whatever the player's
	// affects.
	MobAuras []MobAuraView
	// AutoExits is do_auto_exits' list for this viewer when the viewer's
	// autoexit preference is on, and the line was written; nil when it is
	// off, and no exit line was written. It is not the room's Exits above,
	// which list every exit with a destination, closed ones included.
	AutoExits *AutoExitsView
}

// ItemTextSource is where a listed object's line came from.
type ItemTextSource uint8

const (
	// ItemTextUnstated is the zero value: the view did not say. A restatement
	// vouches for nothing it was not told, so an entry with no source is
	// treated like one whose text is not world text.
	ItemTextUnstated ItemTextSource = iota
	// ItemTextWorld is the prototype's long description, the text only the
	// world files author (pkg/parser/obj.go), as the player reads it: the
	// object still shows its prototype's line and nothing rewrote it on the
	// instance.
	ItemTextWorld
	// ItemTextRuntime is a line the game wrote on the object at run time
	// (ObjectRuntimeState.LongDesc, which GetLongDesc answers with first).
	// It is not world text, and some of it is somebody's: a corpse's line
	// names who died (make_corpse, src/fight.c:284), a money pile's is an
	// amount (create_money, src/handler.c:1454-1485), the mold skill's and
	// the string command's are a player's or a builder's words, and a
	// severed head's carries the corpse's name. It survives a save.
	ItemTextRuntime
)

// ItemSource is the source of the line at index i of Items. An index the
// view has no source for answers ItemTextUnstated, never a guess.
func (v *RoomView) ItemSource(i int) ItemTextSource {
	if v == nil || i < 0 || i >= len(v.ItemSources) {
		return ItemTextUnstated
	}
	return v.ItemSources[i]
}

// itemTextSource says whether the line the viewer reads for item is its
// prototype's own. GetLongDesc answers with the instance's long description
// first and the prototype's only while that is empty, so the line is world
// text exactly when a prototype exists and nothing was written on the
// instance. An object made without a prototype is not world text either,
// whatever line stands in for it.
func itemTextSource(item *ObjectInstance) ItemTextSource {
	if item == nil || item.Prototype == nil || item.Runtime.LongDesc != "" {
		return ItemTextRuntime
	}
	return ItemTextWorld
}

// MobAuraView is one affect line list_one_char sends right after a listed
// mobile's own line (src/act.informative.c:527-543, 613-625): the mobile it
// follows, by index in RoomView.Mobs; the affect it states; and the line as
// the game wrote it for this viewer.
type MobAuraView struct {
	Mob  int
	Kind MobAuraKind
	Text string
}

// MobAuraKind names the affect a MobAuraView states.
type MobAuraKind uint8

const (
	// MobAuraSanctuary is AFF_SANCTUARY: "...$e glows with a bright light!",
	// or "...$e is surrounded by a black aura!" for an evil mobile. It is
	// the one affect the view records; a hidden one (AFF_BLIND) and the
	// others (AFF_INVULN, AFF_FLAMING) are left to a decision per affect.
	MobAuraSanctuary MobAuraKind = iota + 1
)

// AutoExitsView is do_auto_exits' list for one viewer.
type AutoExitsView struct {
	// Exits holds one entry per direction listed, in C's dirs[] order. It is
	// empty when the line said "None! ".
	Exits []ExitView
}

// ExitView is one direction do_auto_exits listed. It names the direction
// and nothing else: no door keyword, no destination.
type ExitView struct {
	Direction string
	// Closed marks an exit that is closed. do_auto_exits lists one only for
	// an immortal viewer, in parentheses.
	Closed bool
}

// DoorView is the game-owned representation of a visible room door.
type DoorView struct {
	Direction string
	Closed    bool
	Locked    bool
}

// doorNotice is one look <direction> line that stated an exit's state, with
// the player who was sent it.
type doorNotice struct {
	viewer *Player
	dir    int
	name   string
	state  string
}

// doorNotice records the exit state one of this result's lines stated, for
// the out-of-band mirror after the text. Only a player body is reported: a
// mobile has no player session to mirror to.
func (r *ObservationResult) doorNotice(ch combat.Combatant, dir int, name, state string) {
	if player, ok := ch.(*Player); ok {
		r.door = &doorNotice{viewer: player, dir: dir, name: name, state: state}
	}
}

func (r *ObservationResult) literal(ch combat.Combatant, text string) {
	r.Messages = append(r.Messages, ObservationMessage{
		Format:  r.takeLinePrefix() + normalizeObservationText(text),
		Literal: true,
		Actor:   observationBodyActor(ch),
	})
}

// worldText queues a string C wrote with send_to_char: a room's name
// (src/act.informative.c:805-811), an extra description (:1035, :1043, :1052,
// :1063) or an exit's description (:858). send_to_char writes the stored
// string as it is (src/comm.c:2335-2339), so C's bytes are its stored form
// (CStoredForm). The framed literal line is used only where it is those bytes
// (framedWorldText).
//
// Any other string goes to the descriptor untouched: as it is stored when C's
// write ended the line, and with no line ending at all when C left the line
// open for whatever it wrote next (a description whose last line carries the
// tilde, src/db.c:2705-2710).
func (r *ObservationResult) worldText(ch combat.Combatant, text string) {
	body := CStoredForm(text)
	if line, ok := framedWorldText(body); ok {
		r.literal(ch, line)
		return
	}
	if strings.HasSuffix(body, "\r\n") {
		r.verbatim(ch, body)
		return
	}
	r.bare(ch, body)
}

// framedWorldText reports how a framed literal message can carry a string C
// wrote with send_to_char, byte for byte. literal() trims the text's trailing
// line breaks (normalizeObservationText), act() capitalizes the first rune
// and supplies one CRLF, so the framed line is body only when body ends its
// own line exactly once and those two steps leave the text alone. An empty
// line is never framed: literal() gives act() an empty format, which delivers
// nothing. The checks ask cap() and normalizeObservationText() themselves, so
// this cannot drift from what the framed path does.
func framedWorldText(body string) (line string, ok bool) {
	line = normalizeObservationText(body)
	return line, line != "" && cap(line)+"\r\n" == body
}

// bare queues control bytes with no line ending and no act() formatting,
// mirroring C's send_to_char(CCxxx(ch, C_NRM), ch) writes that bracket the
// room-content lists (src/act.informative.c:823-833).
//
// It consumes the pending line prefix. C has already written that byte:
// do_description's `sprintf(buf2, "%s ", description)` puts the space
// immediately before the next send_to_char, whatever kind it is
// (src/act.informative.c:2773-2804), so the bracket that follows a room
// description is prefixed by it. Leaving it for "the next line" carried it past
// the brackets and onto the first character-list entry instead, which is a
// different byte stream from C's. An empty bare write still consumes it: with
// colour off C's send_to_char("") writes nothing and the space stands alone.
func (r *ObservationResult) bare(ch combat.Combatant, text string) {
	prefix := r.takeLinePrefix()
	if text == "" && prefix == "" {
		return
	}
	r.Messages = append(r.Messages, ObservationMessage{
		Format: prefix + text,
		Bare:   true,
		Actor:  observationBodyActor(ch),
	})
}

// verbatim queues bytes as C's send_to_char wrote them, for the writes a
// framed act() line cannot reproduce: do_description's buffer in the cases
// writeRoomDescription names. They reach the descriptor as they are; a framed
// message would apply act()'s rules.
func (r *ObservationResult) verbatim(ch combat.Combatant, text string) {
	r.Messages = append(r.Messages, ObservationMessage{
		Format:   r.takeLinePrefix() + text,
		Verbatim: true,
		Actor:    observationBodyActor(ch),
	})
}

// stored queues a world string through the raw path, unless the text frame
// could not carry it as it is. The frame makes every line break CRLF and
// otherwise leaves the text alone, except that it turns a lone carriage return
// into a line break (NormalizeCRLF, pkg/session/terminal.go). fread_string keeps
// a line that is only a carriage return as CR CRLF (src/db.c:2711-2716): one
// line break on a terminal, two through the frame. Six shipped detailed
// descriptions begin with such a line. Those go to the descriptor untouched,
// in C's spelling.
func (r *ObservationResult) stored(ch combat.Combatant, text string) {
	if hasLoneCarriageReturn(text) {
		r.verbatim(ch, CStoredForm(text))
		return
	}
	r.raw(ch, text)
}

// hasLoneCarriageReturn reports a CR that is not the first byte of a CRLF.
func hasLoneCarriageReturn(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] == '\r' && (i+1 == len(text) || text[i+1] != '\n') {
			return true
		}
	}
	return false
}

// raw queues a block sent verbatim via SendMessage — bypassing act(), so it is
// neither capitalized nor $-substituted. Mirrors C send_to_char for list output
// (inventory / look-in container). Ordering is preserved with other messages.
func (r *ObservationResult) raw(ch combat.Combatant, text string) {
	r.Messages = append(r.Messages, ObservationMessage{
		Format: r.takeLinePrefix() + text,
		Raw:    true,
		Actor:  observationBodyActor(ch),
	})
}

func (r *ObservationResult) act(ch combat.Combatant, target Actor, obj *ObjectInstance, format string) {
	r.Messages = append(r.Messages, ObservationMessage{
		Format: r.takeLinePrefix() + format,
		Actor:  observationBodyActor(ch),
		Target: target,
		Object: obj,
	})
}

// RenderObservationMessages is the shared text adapter. Both telnet and
// WebSocket sessions receive these viewer-resolved messages through the
// canonical act() delivery path.
func (w *World) RenderObservationMessages(result ObservationResult) {
	for _, message := range result.Messages {
		// bare and verbatim are C's send_to_char writes: the bare ones carry no
		// line ending (the list brackets, src/act.informative.c:823-833), the
		// verbatim ones a whole buffer a framed act() line could not reproduce.
		// Either body's literal sink keeps the bytes as they are and still
		// counts them as output, so the prompt follows.
		if message.Bare || message.Verbatim {
			if message.Actor != nil {
				sendLiteral(message.Actor, message.Format)
			}
			continue
		}
		if message.Raw {
			if message.Actor != nil {
				message.Actor.SendMessage(message.Format)
			}
			continue
		}
		format := message.Format
		if message.Literal {
			format = strings.ReplaceAll(format, "$", "$$")
		}
		actType := ToChar
		if result.roomDelivery {
			actType |= ToSleep
		}
		Act(
			w,
			message.HideInvisible,
			message.Actor,
			message.Target,
			message.Object,
			message.TargetObject,
			format,
			message.Argument,
			actType,
		)
	}
	if result.Room != nil && result.viewer != nil {
		if observer := w.outOfBand(); observer != nil {
			observer.RoomShown(result.viewer, result.Room.VNum)
		}
	}
	if door := result.door; door != nil && door.viewer != nil {
		if observer := w.outOfBand(); observer != nil {
			observer.DoorShown(door.viewer, door.viewer.GetRoom(), doorDirectionKey(door.dir), door.name, door.state)
		}
		// The same line for the everyday lane, without the name. It is the
		// line of a look down an exit, which the player typed.
		w.doorMet(door.viewer, door.dir, door.state, false)
	}
}

// sendLiteral delivers C's send_to_char bytes to a body's descriptor untouched.
// A player has the literal sink for that, and so does a mobile a wizard
// SWITCHed onto (do_switch moves the wizard's descriptor to the mobile body,
// src/act.wizard.c:1198-1199); the framed path closed the mobile's line.
// Any other Actor keeps the framed path it has.
func sendLiteral(to Actor, text string) {
	switch body := to.(type) {
	case *Player:
		body.SendLiteral(text)
	case *MobInstance:
		body.SendLiteral(text)
	default:
		to.SendMessage(text)
	}
}

// DoLook routes look/read syntax to the canonical observation operations.
func (w *World) DoLook(ch combat.Combatant, cmd, arg string) ObservationResult {
	var result ObservationResult
	if ch == nil {
		return result
	}
	if ch.GetPosition() < posSleeping {
		// C sends these with send_to_char (src/act.informative.c:1107,1112),
		// which has no SENDOK gate: a sub-sleeping looker still receives
		// the stars line. Act ToChar would drop it for a sleeper.
		result.raw(ch, "You can't see anything but stars!\r\n")
		return result
	}
	if observationBodyAffected(ch, affBlind) {
		result.raw(ch, "You can't see a damned thing, you're blind!\r\n")
		return result
	}

	first, rest := splitArg(strings.ToLower(arg))
	if strings.EqualFold(cmd, "read") {
		if first == "" {
			result.literal(ch, "Read what?")
			return result
		}
		return w.DoLookTarget(ch, first)
	}

	switch {
	case first == "":
		return w.DoLookRoom(ch, true)
	case isAbbrev(first, "in"):
		return w.DoLookIn(ch, rest)
	case directionIndex(first) >= 0:
		return w.DoLookDirection(ch, directionIndex(first))
	case isAbbrev(first, "at"):
		return w.DoLookTarget(ch, rest)
	default:
		return w.DoLookTarget(ch, first)
	}
}

// DoLookRoom observes the viewer's current room.
func (w *World) DoLookRoom(ch combat.Combatant, ignoreBrief bool) ObservationResult {
	if ch == nil {
		return ObservationResult{}
	}
	room := w.GetRoomInWorld(ch.GetRoom())
	if room == nil {
		var result ObservationResult
		result.literal(ch, "You are in a void.")
		return result
	}
	return w.observeRoom(ch, room, ignoreBrief, true)
}

// DoLookRoomAt observes a specific room without moving the viewer. It is used
// by entry-state rendering and preserves the same visibility rules as a normal
// room look.
func (w *World) DoLookRoomAt(ch combat.Combatant, roomVNum int, ignoreBrief bool) ObservationResult {
	if ch == nil {
		return ObservationResult{}
	}
	room := w.GetRoomInWorld(roomVNum)
	if room == nil {
		var result ObservationResult
		result.literal(ch, "You are in a void.")
		return result
	}
	return w.observeRoom(ch, room, ignoreBrief, true)
}

func (w *World) observeRoom(ch combat.Combatant, room *parser.Room, ignoreBrief, includeView bool) ObservationResult {
	result := ObservationResult{roomDelivery: true}
	if room == nil {
		result.literal(ch, "You are in a void.")
		return result
	}

	isBlind := observationBodyAffected(ch, affBlind)
	isDark := w.isRoomDark(room.VNum) && !chCanSeeInDark(observationBodyActor(ch))
	if isBlind || isDark {
		cyan, normal := observationColors(ch, "\x1b[36m"), observationColors(ch, "\x1b[0m")
		if isBlind {
			result.literal(ch, cyan+"Darkness\r\n"+normal+"\r\nYou see nothing but infinite darkness...")
			return result
		}
		result.literal(ch, cyan+"Darkness\r\n"+normal+"\r\nIt is too dark here to see much of anything...")
		w.appendDarkOccupants(&result, ch, room)
		return result
	}

	showDescription := observationBodyFlags(ch)&(1<<uint(PrfBrief)) == 0 || ignoreBrief || w.roomIsDeath(room)
	view := w.buildRoomView(ch, room, showDescription)
	if observationBodyAutoExit(ch) {
		// The exit line look_at_room has the game print below, typed for the
		// view. Asked here, once, the view's list and the player's line are
		// one decision; with the preference off neither is written.
		view.AutoExits = autoExitsView(ch, room)
	}
	if includeView {
		result.Room = &view
		if player, ok := ch.(*Player); ok {
			result.viewer = player
		}
	}

	// look_at_room sends the name's colour, the name, the reset and "\r\n" as
	// four send_to_char writes (src/act.informative.c:765-811), which is one
	// string ending its line once. Framed, act()'s cap() capitalized a name
	// that begins in lowercase (8111, "stable room, do not delete").
	cyan, normal := observationColors(ch, "\x1b[36m"), observationColors(ch, "\x1b[0m")
	roomName := room.Name
	if observationBodyRoomFlags(ch) {
		roomName = formatRoomFlags(room)
	}
	result.worldText(ch, cyan+roomName+normal+"\r\n")
	if showDescription && room.Description != "" {
		writeRoomDescription(&result, ch, room)
	}
	if observationBodyAutoExit(ch) {
		result.literal(ch, w.autoExitsText(ch, room))
	}

	// C brackets each room-content list once: CCGRN before the object list,
	// CCYEL before the character list, and one CCNRM after both
	// (src/act.informative.c:823-833). Those three are direct writes with no
	// line ending, so the lists' own lines carry the terminators; wrapping
	// each entry instead closed the colour per line and dropped C's trailing
	// reset. The escapes are sent unconditionally, as C sends them, and each
	// is empty below the C_NRM gate.
	green, yellow := observationColors(ch, "\x1b[32m"), observationColors(ch, "\x1b[33m")
	result.bare(ch, green)
	for _, line := range w.roomObjectLines(ch, room) {
		result.literal(ch, line)
	}
	result.bare(ch, yellow)
	w.appendRoomCharacters(&result, ch, room, &view)
	result.bare(ch, normal)
	return result
}

func (w *World) appendDarkOccupants(result *ObservationResult, ch combat.Combatant, room *parser.Room) {
	for _, person := range w.COrderedRoomPeople(room.VNum) {
		switch body := person.(type) {
		case *MobInstance:
			if body == nil || body.HasMobFlag(MobFlagExtract) {
				continue // C list_char_to_char skips MOB_EXTRACT before visibility checks
			}
			// C list_char_to_char suppresses a mount while get_rider(mob) is
			// non-nil; the rider's presence line represents the pair. get_rider is
			// IS_MOUNTED(mount) (src/utils.c:387-392), so a cleared AFF_MOUNT shows
			// the mount again even though the master link survives.
			if mobHasRider(body) {
				continue
			}
			if body.IsAffected(affSneak) || body.IsAffected(affHide) {
				continue
			}
			if body.IsAffected(affInfravision) {
				result.literal(ch, "You see a pair of glowing red eyes.")
			} else {
				result.literal(ch, "You hear someone or something moving around nearby.")
			}
		case *Player:
			if body == nil || combat.Combatant(body) == ch || body.GetLevel() >= LVL_IMMORT {
				continue
			}
			if body.IsAffected(affSneak) || body.IsAffected(affHide) {
				continue
			}
			if body.IsAffected(affInfravision) {
				result.literal(ch, "You see a pair of glowing red eyes.")
			} else {
				result.literal(ch, "You hear someone or something moving around nearby.")
			}
		}
	}
}

func (w *World) buildRoomView(ch combat.Combatant, room *parser.Room, showDescription bool) RoomView {
	view := RoomView{
		VNum:  room.VNum,
		Name:  room.Name,
		Exits: make([]string, 0, len(room.Exits)),
	}
	if showDescription {
		view.Description = normalizeObservationText(room.Description)
	}
	for _, direction := range dirList {
		exit, ok := room.Exits[direction]
		if !ok || exit.ToRoom <= 0 {
			continue
		}
		view.Exits = append(view.Exits, direction)
		if exit.ExitInfo&parser.ExitIsDoor != 0 {
			view.Doors = append(view.Doors, DoorView{
				Direction: direction,
				Closed:    exit.ExitInfo&parser.ExitClosed != 0,
				Locked:    exit.ExitInfo&parser.ExitLocked != 0,
			})
		}
	}
	// list_obj_to_char lists an object the viewer can see by the instance's
	// long description and leaves out one the viewer cannot
	// (src/act.informative.c:250-278). The view's line is that same text
	// (Items, unchanged); its source is recorded beside it.
	for _, item := range w.GetItemsInRoom(room.VNum) {
		if item != nil && chCanSeeObj(observationBodyActor(ch), item) {
			view.Items = append(view.Items, normalizeObservationText(item.GetLongDesc()))
			view.ItemSources = append(view.ItemSources, itemTextSource(item))
		}
	}
	return view
}

// autoExitsView is do_auto_exits' list for ch in room, typed: every exit
// with a destination, a closed one only for an immortal viewer, in C's
// dirs[] order (src/act.informative.c:656-674). It is the selection
// autoExitsText writes for the player and the one Room.Info's exits carry
// (session.gmcpVisibleExits); tests hold the three together. It names a
// direction and nothing else, and paints nothing.
func autoExitsView(ch combat.Combatant, room *parser.Room) *AutoExitsView {
	list := &AutoExitsView{}
	for _, direction := range dirList {
		exit, ok := room.Exits[direction]
		if !ok || exit.ToRoom <= 0 {
			continue
		}
		closed := exit.ExitInfo&parser.ExitClosed != 0
		if closed && ch.GetLevel() < LVL_IMMORT {
			continue
		}
		list.Exits = append(list.Exits, ExitView{Direction: direction, Closed: closed})
	}
	return list
}

// addSanctuaryAura records, for the view, the line list_one_char sends for
// AFF_SANCTUARY after the mobile at index mob of Mobs. auras are the lines
// presenceAuras built for that mobile, the ones being sent: they state
// sanctuary first, and only when the mobile is affected, so the text kept
// is the very string the player was sent. No other affect is recorded.
func (v *RoomView) addSanctuaryAura(mob int, body *MobInstance, auras []string) {
	if !body.IsAffected(affSanctuary) || len(auras) == 0 {
		return
	}
	v.MobAuras = append(v.MobAuras, MobAuraView{Mob: mob, Kind: MobAuraSanctuary, Text: auras[0]})
}

func (w *World) roomObjectLines(ch combat.Combatant, room *parser.Room) []string {
	type group struct {
		line  string
		count int
		item  *ObjectInstance
	}
	groups := make(map[string]*group)
	order := make([]string, 0)
	for _, item := range w.GetItemsInRoom(room.VNum) {
		if item == nil || !chCanSeeObj(observationBodyActor(ch), item) {
			continue
		}
		line := normalizeObservationText(item.GetLongDesc())
		if line == "" {
			line = normalizeObservationText(item.GetShortDesc())
		}
		// C list_obj_to_char (src/act.informative.c:259-260) calls
		// oc_onlist(GET_OBJ_VNUM(i), i->obj_flags.extra_flags, GET_OBJ_WEIGHT(i), text, head),
		// which compares extra_flags[0] (*extras) and GET_OBJ_WEIGHT(i) — including
		// container/corpse contents folded by obj_to_obj (src/oc.c:64-80).
		key := fmt.Sprintf("%d:%d:%d:%s", item.GetVNum(), item.GetExtraFlags()[0], item.GetTotalWeight(), line)
		if existing := groups[key]; existing != nil {
			existing.count++
			continue
		}
		groups[key] = &group{line: line, count: 1, item: item}
		order = append(order, key)
	}
	// C's oc_add_front builds this display list in reverse discovery order.
	// Mode 20 (room) is the wide variant with no indent and no weight: every
	// line's text is padded to 63 bytes - "[%2d] " then %-63s for a stack
	// (src/oc.c:122-124), a bare %-63s for a single object (:111-112). The
	// trailing spaces are player-facing bytes the census normalizer trims
	// (R1b); the padding is pinned by TestRoomObjectLinesPadToC63Bytes.
	lines := make([]string, 0, len(order))
	for i := len(order) - 1; i >= 0; i-- {
		entry := groups[order[i]]
		line := fmt.Sprintf("%-63s", entry.line)
		if entry.count > 1 {
			line = fmt.Sprintf("[%2d] %-63s", entry.count, entry.line)
		}
		lines = append(lines, line)
		if flags := roomObjectVisibleFlags(ch, entry.item); flags != "" {
			lines = append(lines, flags)
		}
	}
	return lines
}

// roomObjectVisibleFlags renders the second line emitted by C's oc_show_list
// for room contents. It deliberately differs from show_obj_to_char: room
// lists use the plain "...it glows" vocabulary, not parenthesized flags.
func roomObjectVisibleFlags(ch combat.Combatant, object *ObjectInstance) string {
	if object == nil {
		return ""
	}
	extras := object.GetExtraFlags()[0]
	var flags []string
	if extras&(1<<itemExtraInvisible) != 0 {
		flags = append(flags, "...it is invisible ")
	}
	if extras&(1<<itemExtraBless) != 0 && observationBodyAffected(ch, affDetectAlign) {
		flags = append(flags, "...it glows blue")
	}
	if extras&(1<<itemExtraMagic) != 0 && observationBodyAffected(ch, affDetectMagic) {
		flags = append(flags, "...it glows gold")
	}
	if extras&(1<<itemExtraGlow) != 0 {
		flags = append(flags, "...it glows white")
	}
	if extras&(1<<itemExtraHum) != 0 {
		flags = append(flags, "...it is humming")
	}
	if len(flags) == 0 {
		return ""
	}
	return "          " + strings.Join(flags, "")
}

// listsHiddenBody is list_char_to_char's second disjunct: a looker carrying
// PRF_HOLYLIGHT lists a body that is otherwise filtered for AFF_HIDE, as long as
// its real level covers the body's invis level
// (src/act.informative.c:635-638). The sense-life "hidden presence" line is the
// else of that same chain, so a holylight immortal with sense life gets the
// listing rather than the hint.
func listsHiddenBody(viewer combat.Combatant, body interface{}) bool {
	if !observationBodyHolyLight(viewer) {
		return false
	}
	invis := 0
	if iv, ok := body.(invisLevelSubject); ok {
		invis = iv.GetInvisLevel()
	}
	return invis <= 0 || realLevel(viewer, nil) >= invis
}

// appendRoomCharacters is list_char_to_char (src/act.informative.c:630-653):
// each body's presence line (list_one_char, :494-626) and the act() lines
// that follow it.
func (w *World) appendRoomCharacters(result *ObservationResult, ch combat.Combatant, room *parser.Room, view *RoomView) {
	for _, person := range w.COrderedRoomPeople(room.VNum) {
		switch body := person.(type) {
		case *MobInstance:
			if body == nil || combat.Combatant(body) == ch || body.HasMobFlag(MobFlagExtract) {
				continue // act.informative.c:list_one_char skips MOB_EXTRACT first
			}
			// C list_char_to_char suppresses a mount while get_rider(mob) is
			// non-nil; the rider's presence line represents the pair. get_rider
			// is IS_MOUNTED(mount) (src/utils.c:387-392), so a cleared AFF_MOUNT
			// shows the mount again even though the master link survives.
			if mobHasRider(body) {
				continue
			}
			hidden := body.IsAffected(affHide)
			if (!canSee(observationBodyActor(ch), body) || hidden) && !listsHiddenBody(ch, body) {
				if hidden && observationBodyAffected(ch, affSenseLife) {
					result.literal(ch, "You sense a hidden presence in the room.")
				}
				continue
			}
			// A mobile at its default position is one send_to_char of its long
			// description (src/act.informative.c:511-526). C neither
			// capitalizes it nor ends its line itself; 9918's begins "a cloven
			// footed". Every other presence line is built and given one CRLF
			// (src/act.informative.c:546-612).
			if defaultPosition := mobAtDefaultPosition(body); defaultPosition {
				line := mobDefaultPositionLine(body, ch)
				result.worldText(ch, line)
				view.Mobs = append(view.Mobs, normalizeObservationText(line))
				auras := presenceAuras(body, true)
				view.addSanctuaryAura(len(view.Mobs)-1, body, auras)
				for _, aura := range auras {
					result.literal(ch, aura)
				}
				continue
			}
			line := mobPresenceLine(body, ch)
			result.literal(ch, line)
			view.Mobs = append(view.Mobs, line)
			auras := presenceAuras(body, false)
			view.addSanctuaryAura(len(view.Mobs)-1, body, auras)
			for _, aura := range auras {
				result.literal(ch, aura)
			}
		case *Player:
			if body == nil || combat.Combatant(body) == ch {
				continue
			}
			hidden := body.IsAffected(affHide)
			if (!canSee(observationBodyActor(ch), body) || hidden) && !listsHiddenBody(ch, body) {
				if hidden && observationBodyAffected(ch, affSenseLife) {
					result.literal(ch, "You sense a hidden presence in the room.")
				}
				continue
			}
			result.literal(ch, w.playerPresenceLine(body, ch))
			for _, aura := range presenceAuras(body, false) {
				result.literal(ch, aura)
			}
			view.Players = append(view.Players, body.GetName())
		}
	}
}

// DoLookTarget resolves room features and nearby objects in the authoritative
// observation order, then characters. Room extra descriptions deliberately
// win over objects with the same keyword.
func (w *World) DoLookTarget(ch combat.Combatant, arg string) ObservationResult {
	var result ObservationResult
	arg = strings.TrimSpace(arg)
	if arg == "" {
		result.literal(ch, "Look at what?")
		return result
	}
	room := w.GetRoomInWorld(ch.GetRoom())
	if room == nil {
		result.literal(ch, "You do not see that here.")
		return result
	}

	foundObj := w.findObservationObject(ch, arg)
	// look_at_target writes the room's extra description with send_to_char and
	// returns (src/act.informative.c:1033-1037), so its trailing blank lines
	// and an open last line are C's (20073's painting ends in two).
	if desc, ok := findExtraDescription(arg, room.ExtraDescs); ok {
		result.worldText(ch, desc)
		return result
	}
	for cPosition := 0; cPosition < int(SlotMax); cPosition++ {
		item, ok := observationBodyEquipped(ch, cPosition)
		if !ok || !chCanSeeObj(observationBodyActor(ch), item) {
			continue
		}
		if desc, found := findExtraDescription(arg, item.GetExtraDescs()); found {
			appendObjectExtraDescLook(&result, ch, item, desc)
			return result
		}
	}
	for _, item := range observationBodyInventory(ch) {
		if item == nil || !chCanSeeObj(observationBodyActor(ch), item) {
			continue
		}
		if desc, found := findExtraDescription(arg, item.GetExtraDescs()); found {
			appendObjectExtraDescLook(&result, ch, item, desc)
			return result
		}
	}
	for _, item := range w.GetItemsInRoom(room.VNum) {
		if item == nil || !chCanSeeObj(observationBodyActor(ch), item) {
			continue
		}
		if desc, found := findExtraDescription(arg, item.GetExtraDescs()); found {
			appendObjectExtraDescLook(&result, ch, item, desc)
			return result
		}
	}
	if target, ok := w.ResolveCharInRoom(ch, arg); ok {
		w.appendCharacterLook(&result, ch, target)
		w.appendLookAtNotifications(ch, target)
		return result
	}
	if foundObj != nil {
		appendObjectLook(&result, ch, foundObj, 5)
		return result
	}
	result.literal(ch, "You do not see that here.")
	return result
}

// appendLookedDescription writes C's send_to_char(i->player.description, ch)
// (act.informative.c:394-395) verbatim: no act() capitalization and no added
// terminator. C's next write therefore lands on the same line whenever the
// description carries no line ending — which is exactly what do_string's inline
// write stores, since the trailing-CRLF append there is commented out
// (src/modify.c:762). nextLine supplies that following line so the two can be
// emitted as one write; the transport terminates every message it is handed.
// Returns true when the line was merged and the caller must not emit it again.
func appendLookedDescription(result *ObservationResult, ch combat.Combatant, description string, nextLine func() string) bool {
	if descriptionEndsLine(description) {
		result.stored(ch, description)
		return false
	}
	result.stored(ch, description+nextLine()+"\r\n")
	return true
}

// descriptionEndsLine reports whether C's next send_to_char would start a new
// line: the stored string already ends with \n or \r.
func descriptionEndsLine(text string) bool {
	return strings.HasSuffix(text, "\n") || strings.HasSuffix(text, "\r")
}

// appendLookedDescriptionPlayer is the player-target form: the line after the
// description is the race (or flesh-alter) sentence, which C builds with
// sprintf and no capitalization (act.informative.c:400-411). The merged write
// keeps the cap() the ordinary literal path applies so both paths agree.
func appendLookedDescriptionPlayer(result *ObservationResult, ch combat.Combatant, description string, raceLine func() string) bool {
	return appendLookedDescription(result, ch, description, func() string { return cap(raceLine()) })
}

func (w *World) appendCharacterLook(result *ObservationResult, ch combat.Combatant, target CharTarget) {
	if target.Player != nil {
		player := target.Player
		raceLine := func() string {
			if player.IsAffected(affFleshAlter) {
				return fmt.Sprintf("%s is %s, but %s hand is a %s!", persName(player, ch), PCRaceTypes[player.GetRace()], hshr(player), FleshAlterWeapon(player.GetLevel()))
			}
			return fmt.Sprintf("%s is %s.", persName(player, ch), PCRaceTypes[player.GetRace()])
		}
		merged := false
		if description := player.GetDescription(); description != "" {
			merged = appendLookedDescriptionPlayer(result, ch, description, raceLine)
		} else {
			result.act(ch, player, nil, "You see nothing special about $M.")
		}
		if !merged {
			result.literal(ch, raceLine())
		}
		appendCharacterAffectLook(result, ch, player)
		result.act(ch, player, nil, "$N "+diagCondition(player.GetHP(), player.GetMaxHP()))
		appendPlayerEquipment(result, ch, player)
		appendPeekInventory(result, ch, player)
		return
	}
	if target.Mob != nil {
		mob := target.Mob
		description := ""
		if mob.Proto() != nil {
			description = mob.Proto().DetailedDesc
		}
		// diag_char_to_char builds PERS(i,ch), CAPs it, and appends the condition
		// sentence (act.informative.c:363-382) — the same bytes act() renders.
		diagLine := func() string {
			bodyActor := observationBodyActor(ch)
			return cap(performAct("$N "+diagCondition(mob.GetHP(), mob.GetMaxHP()), bodyActor, mob, nil, nil, "", "", bodyActor))
		}
		merged := false
		if description != "" {
			merged = appendLookedDescription(result, ch, description, diagLine)
		} else {
			result.act(ch, mob, nil, "You see nothing special about $M.")
		}
		if !merged {
			result.act(ch, mob, nil, "$N "+diagCondition(mob.GetHP(), mob.GetMaxHP()))
		}
		appendMobEquipment(result, ch, mob)
		appendPeekInventory(result, ch, mob)
	}
}

// appendLookAtNotifications ports the observer echo look_at_target emits right
// after look_at_char (act.informative.c:1022-1029). It applies to mob targets as
// well as players: the target hears "$n looks at you." when it can see the
// looker, and the rest of the room sees "$n looks at $N.".
func (w *World) appendLookAtNotifications(ch combat.Combatant, target CharTarget) {
	if ch == nil || target.Combatant == nil {
		return
	}
	victim := asActor(target.Combatant)
	if victim == nil || victim == observationBodyActor(ch) {
		return
	}
	if canSee(victim, observationBodyActor(ch)) {
		Act(w, true, observationBodyActor(ch), victim, nil, nil, "$n looks at you.", "", ToVict)
	}
	Act(w, true, observationBodyActor(ch), victim, nil, nil, "$n looks at $N.", "", ToNotVict)
}

// appendCharacterAffectLook ports the direct player-visible status lines in
// C look_at_char (act.informative.c:408-438). They are deliberately separate
// from the generic room-listing status rendering: look_at_char always exposes
// these lines to its viewer.
func appendCharacterAffectLook(result *ObservationResult, ch combat.Combatant, target *Player) {
	if target.Tattoo != TattooNone {
		tattoo := tattooDescription(target.Tattoo)
		if tattoo != "" {
			// C wraps the word "glows" in CCWHT(ch, C_CMP) ... CCNRM(ch, C_CMP)
			// (src/act.informative.c:415-417), so the sandwich appears only at
			// complete colour.
			glow := screen.Wrap("glows", screen.KWHT, screen.CompleteOn(colorLevel(ch)))
			result.literal(ch, fmt.Sprintf("On %s right arm is a tattoo %s... it %s softly.", hshr(target), tattoo, glow))
		}
	}
	if target.IsAffected(affVampire) {
		result.literal(ch, fmt.Sprintf("Looking at %s closely, you see two white fangs --  %s is a vampire!", hmhr(target), hssh(target)))
	}
	if target.IsAffected(affWerewolf) {
		result.literal(ch, fmt.Sprintf("May the gods have mercy --  %s is a werewolf!", hssh(target)))
	}
	if target.IsAffected(affMetalskin) {
		result.literal(ch, fmt.Sprintf("You notice %s skin has a metallic hue!", hshr(target)))
	}
	if target.IsAffected(affCutthroat) {
		result.literal(ch, fmt.Sprintf("%s's throat has been slit from ear to ear!", persName(target, ch)))
	}
}

func tattooDescription(tattoo int) string {
	if tattoo < TattooNone || tattoo > TattooOwl {
		return ""
	}
	return []string{
		"None", "of a green dragon", "in a tribal design", "of a flaming skull",
		"of a leaping tiger", "of an ice worm", "of an open eye", "of crossed swords",
		"of a screaming eagle", "of a heart", "of a star", "of a ship", "of a spider",
		"of the symbol of the Jyhad", "of the word 'MOM'", "of an angel", "of a fox", "of an owl",
	}[tattoo]
}

// appendPeekInventory is the inventory half of C look_at_char. It is part of
// the ordinary look_at_char path, so both look-at-character and peek preserve
// the same class, higher-immortal, visibility, and per-object RNG gates.
func appendPeekInventory(result *ObservationResult, ch combat.Combatant, target Actor) {
	if ch == nil || target == nil || ch == target {
		return
	}
	class := ch.GetClass()
	if ch.IsNPC() {
		class = ClassMageUser // C GET_CLASS reads dummy_mob's zero-valued player_specials.
	}
	if class != ClassThief && class != ClassAssassin && ch.GetLevel() < LVL_IMMORT {
		return
	}

	// C passes the observed character as act()'s actor and the viewer as its
	// victim object, so $s is the observed character's possessive pronoun.
	result.literal(ch, "\r\nYou attempt to peek at "+hshr(target)+" inventory:")
	if player, ok := target.(*Player); ok && player.GetLevel() > LVL_IMMORT && ch.GetLevel() < player.GetLevel() {
		result.literal(ch, "Your soul (burning)")
		return
	}

	items := characterInventory(target)
	found := false
	for _, item := range items {
		if item == nil || !chCanSeeObj(observationBodyActor(ch), item) {
			continue
		}
		// C number(0,20) is evaluated only after CAN_SEE_OBJ succeeds.
		if dprng.Number(0, 20) < ch.GetLevel() {
			result.raw(ch, item.GetShortDesc()+coloredObjectVisibleFlags(ch, item)+"\r\n")
			found = true
		}
	}
	if !found {
		result.literal(ch, "You can't see anything.")
	}
}

func characterInventory(target Actor) []*ObjectInstance {
	if body, ok := target.(combat.Combatant); ok {
		return observationBodyInventory(body)
	}
	return nil
}

// DoLookDirection renders C's direction preface, exit state, and—when open—the
// complete destination room without moving the character.
func (w *World) DoLookDirection(ch combat.Combatant, direction int) ObservationResult {
	var result ObservationResult
	if ch.GetFightingBody() != nil {
		result.literal(ch, "You're a little busy right now!")
		return result
	}
	if direction < 0 || direction >= len(dirList) {
		return result
	}
	result.literal(ch, fmt.Sprintf("You look %swards.", dirList[direction]))
	room := w.GetRoomInWorld(ch.GetRoom())
	if room == nil {
		return result
	}
	exit, ok := w.getExitForDirection(room, direction)
	if !ok {
		return result
	}
	if exit.Description != "" {
		// look_in_direction writes the exit's description with send_to_char
		// and returns (src/act.informative.c:856-860).
		result.worldText(ch, exit.Description)
		return result
	}
	secret := strings.Contains(exit.Keywords, "secret")
	revealSecret := roomHasFlagBit(room.Flags, 20)
	// look_in_direction sends a keyworded exit's state with one send_to_char,
	// ended "\n\r" (src/act.informative.c:866-869, :877-880). The open line is
	// for a door only: C asks for EX_ISDOOR there (:872). Sixteen shipped
	// exits carry a keyword and no door, and listed as open.
	switch {
	case exit.ExitInfo&parser.ExitClosed != 0 && exit.Keywords != "" && (revealSecret || !secret):
		result.bare(ch, fmt.Sprintf("The %s is closed.\n\r", CFName(exit.Keywords)))
		// A locked exit is also EX_CLOSED, and the line says closed only.
		result.doorNotice(ch, direction, CFName(exit.Keywords), DoorStateClosed)
	case exit.ExitInfo&parser.ExitIsDoor != 0 && exit.ExitInfo&parser.ExitClosed == 0 && exit.Keywords != "" && (revealSecret || !secret):
		result.bare(ch, fmt.Sprintf("The %s is open.\n\r", CFName(exit.Keywords)))
		result.doorNotice(ch, direction, CFName(exit.Keywords), DoorStateOpen)
	}
	if secret && !revealSecret {
		// C sends this one with an explicit \n\r, not the module's usual
		// \r\n (src/act.informative.c:885), so it goes out through the bare
		// literal path. The nowhere branch at :908 sends the same text with no
		// terminator; it is dead, because an exit to vnum 0 resolves to index 0
		// and C's `EXIT(ch,dir)->to_room` test skips it.
		result.bare(ch, "You see nothing special.\n\r")
	}
	if exit.ToRoom <= 0 || exit.ExitInfo&parser.ExitClosed != 0 {
		return result
	}
	destination := w.GetRoomInWorld(exit.ToRoom)
	if destination == nil {
		result.literal(ch, "You see nothing special.")
		return result
	}
	destinationResult := w.observeRoom(ch, destination, false, false)
	result.Messages = append(result.Messages, destinationResult.Messages...)
	return result
}

// DoLookIn renders container and drink-container contents using instance
// values and searches inventory, room, and equipment.
func (w *World) DoLookIn(ch combat.Combatant, arg string) ObservationResult {
	var result ObservationResult
	arg = strings.TrimSpace(arg)
	if arg == "" {
		result.literal(ch, "Look in what?")
		return result
	}
	object, location := w.findObservationObjectWithLocation(ch, arg)
	if object == nil {
		article := "a"
		if startsWithVowel(arg) {
			article = "an"
		}
		result.literal(ch, fmt.Sprintf("There doesn't seem to be %s %s here.", article, arg))
		return result
	}
	if object.GetTypeFlag() != ITEM_DRINKCON && object.GetTypeFlag() != ITEM_FOUNTAIN && object.GetTypeFlag() != ITEM_CONTAINER {
		result.literal(ch, "There's nothing inside that!")
		return result
	}
	if object.GetTypeFlag() == ITEM_CONTAINER {
		if object.GetValue(contFlags)&contClosed != 0 {
			result.literal(ch, "It is closed.")
			return result
		}
		where := map[observationObjectLocation]string{
			observationInventory: "carried",
			observationRoom:      "here",
			observationEquipment: "used",
		}[location]
		// C look_in_obj sends the header (fname) and the mode-15 content list
		// raw via send_to_char — NOT through act() — so neither is capitalized,
		// and the contents use the same Num/Item/Encumbrance table as inventory.
		result.raw(ch, fmt.Sprintf("%s (%s): \r\n", CFName(object.GetKeywords()), where)+
			w.renderObjectListMode15(ch, object.GetContents()))
		return result
	}

	capacity, amount, liquid := object.GetValue(0), object.GetValue(1), object.GetValue(2)
	if amount <= 0 {
		result.literal(ch, "It is empty.")
		return result
	}
	if capacity <= 0 || amount > capacity {
		result.literal(ch, "Its contents seem somewhat murky.")
		return result
	}
	fullness := []string{"less than half ", "about half ", "more than half ", ""}
	index := (amount * 3) / capacity
	if index < 0 || index >= len(fullness) {
		index = 0
	}
	color := "UNDEFINED"
	if liquid >= 0 && liquid < len(Liquids) {
		color = Liquids[liquid].Color
	}
	result.literal(ch, fmt.Sprintf("It's %sfull of a %s liquid.", fullness[index], color))
	return result
}

// DoExits lists only open obvious exits, with immortal vnums exactly where C
// exposes them.
func (w *World) DoExits(ch combat.Combatant) ObservationResult {
	var result ObservationResult
	if observationBodyAffected(ch, affBlind) {
		result.literal(ch, "You can't see a damned thing, you're blind!")
		return result
	}
	room := w.GetRoomInWorld(ch.GetRoom())
	result.literal(ch, "Obvious exits:")
	if room == nil {
		result.literal(ch, " None.")
		return result
	}
	count := 0
	for _, direction := range dirList {
		exit, ok := room.Exits[direction]
		if !ok || exit.ToRoom <= 0 || exit.ExitInfo&parser.ExitClosed != 0 {
			continue
		}
		destination := w.GetRoomInWorld(exit.ToRoom)
		if destination == nil {
			continue
		}
		label := strings.ToUpper(direction[:1]) + direction[1:]
		if ch.GetLevel() >= LVL_IMMORT {
			result.literal(ch, fmt.Sprintf("%-5s - [%5d] %s", label, destination.VNum, destination.Name))
		} else if w.isRoomDark(destination.VNum) && !chCanSeeInDark(observationBodyActor(ch)) {
			result.literal(ch, fmt.Sprintf("%-5s - Too dark to tell", label))
		} else {
			result.literal(ch, fmt.Sprintf("%-5s - %s", label, destination.Name))
		}
		count++
	}
	if count == 0 {
		result.literal(ch, " None.")
	}
	return result
}

// DoExamine is C's look-at-target followed by the container contents probe.
func (w *World) DoExamine(ch combat.Combatant, arg string) ObservationResult {
	first, _ := splitArg(arg)
	if first == "" {
		var result ObservationResult
		result.literal(ch, "Examine what?")
		return result
	}
	result := w.DoLookTarget(ch, first)
	object := w.findObservationObject(ch, first)
	if object == nil {
		return result
	}
	if object.GetTypeFlag() == ITEM_DRINKCON || object.GetTypeFlag() == ITEM_FOUNTAIN || object.GetTypeFlag() == ITEM_CONTAINER {
		result.literal(ch, "When you look inside, you see:")
		inside := w.DoLookIn(ch, first)
		result.Messages = append(result.Messages, inside.Messages...)
	}
	return result
}

// DoDiagnose ports do_diagnose/diag_char_to_char. With no explicit target C
// diagnoses the current opponent, otherwise it asks who.
func (w *World) DoDiagnose(ch combat.Combatant, arg string) ObservationResult {
	var result ObservationResult
	first, _ := splitArg(arg)
	var target CharTarget
	var ok bool
	if first == "" {
		// C passes FIGHTING(ch) directly to diag_char_to_char. Go stores
		// that pointer as a name, and a mob's name is its multi-word short
		// description, so do not send it back through keyword lookup.
		target, ok = w.ResolveFightingTarget(ch)
		if !ok {
			result.literal(ch, "Diagnose who?")
			return result
		}
	} else {
		target, ok = w.ResolveCharInRoom(ch, first)
	}
	if !ok {
		result.literal(ch, "No-one by that name here.")
		return result
	}
	if target.Player != nil {
		result.act(ch, target.Player, nil, "$N "+diagCondition(target.Player.GetHP(), target.Player.GetMaxHP()))
	} else if target.Mob != nil {
		result.act(ch, target.Mob, nil, "$N "+diagCondition(target.Mob.GetHP(), target.Mob.GetMaxHP()))
	}
	return result
}

// Legacy game callers (mobprogs/specprocs/death display) now consume the same
// canonical results instead of maintaining a second observation implementation.
func (w *World) doLook(ch combat.Combatant, me *MobInstance, cmd, arg string) bool {
	_ = me
	result := w.DoLook(ch, cmd, arg)
	w.RenderObservationMessages(result)
	return true
}

func (w *World) lookAtRoom(ch combat.Combatant, ignoreBrief bool) {
	w.RenderObservationMessages(w.DoLookRoom(ch, ignoreBrief))
}

// LookAtRoomForSpell exposes the native spell landing look through a narrow bridge.
// The spells package cannot import game, but C spell_teleport calls
// look_at_room(victim, 0) after moving a player (spells.c:213-214).
func (w *World) LookAtRoomForSpell(victim any) {
	player, ok := victim.(*Player)
	if !ok || player == nil {
		return
	}
	w.lookAtRoom(player, false)
}

// DoLookForSpell exposes C's full do_look through the same bridge for
// spells whose C call is do_look, not look_at_room (spell_mindsight,
// src/spells.c:942). Below POS_SLEEPING the arrival is the stars line and
// blind is the damned-thing line (src/act.informative.c:1107,1112).
func (w *World) DoLookForSpell(victim any) {
	player, ok := victim.(*Player)
	if !ok || player == nil {
		return
	}
	w.doLook(player, nil, "look", "")
}

func (w *World) listObjToChar(room *parser.Room, ch combat.Combatant) {
	var result ObservationResult
	for _, line := range w.roomObjectLines(ch, room) {
		result.literal(ch, line)
	}
	w.RenderObservationMessages(result)
}

func (w *World) getExitForDirection(room *parser.Room, direction int) (parser.Exit, bool) {
	if direction < 0 || direction >= len(dirList) {
		return parser.Exit{}, false
	}
	exit, ok := room.Exits[dirList[direction]]
	return exit, ok
}

func (w *World) autoExitsText(ch combat.Combatant, room *parser.Room) string {
	// C builds the list one direction at a time, appending a trailing space after
	// every entry, and wraps an imm-only closed door in
	// CCRED(ch, C_CMP) "(" dir ")" CCCYN(ch, C_NRM) (src/act.informative.c:663-674).
	// The whole list is then bracketed by CCCYN(ch, C_NRM) ... CCNRM(ch, C_NRM)
	// with no space before the closing bracket (line 676), and the empty fallback
	// is C's literal "None! " — trailing space included.
	cyan := observationColors(ch, "\x1b[36m")
	normal := observationColors(ch, "\x1b[0m")
	immOnlyRed := ""
	if completeObservationColor(ch) {
		immOnlyRed = "\x1b[31m"
	}

	var list strings.Builder
	for _, direction := range dirList {
		exit, ok := room.Exits[direction]
		if !ok || exit.ToRoom <= 0 {
			continue
		}
		closed := exit.ExitInfo&parser.ExitClosed != 0
		if closed && ch.GetLevel() < LVL_IMMORT {
			continue
		}
		if closed {
			// Imm-only closed door: red parentheses, then back to the list's cyan.
			list.WriteString(immOnlyRed)
			list.WriteString("(")
			list.WriteString(direction)
			list.WriteString(")")
			list.WriteString(cyan)
		} else {
			list.WriteString(direction)
		}
		list.WriteString(" ")
	}
	entries := list.String()
	if entries == "" {
		entries = "None! "
	}
	return fmt.Sprintf("%s[ Exits: %s]%s", cyan, entries, normal)
}

// DiagCondition is the exported diag_char_to_char condition sentence
// (act.informative.c:363-382) for agent-facing feeds: the exact bytes a
// mortal sees, never integer HP (R4).
func DiagCondition(hp, maxHP int) string { return diagCondition(hp, maxHP) }

// AsActor adapts a combat.Combatant to the Actor interface; nil when the
// combatant is neither player nor mob. Exported for session-layer visibility
// checks on combat targets.
func AsActor(c combat.Combatant) Actor { return asActor(c) }

func diagCondition(hp, maxHP int) string {
	percent := -1
	if maxHP > 0 {
		percent = (100 * hp) / maxHP
	}
	switch {
	case percent >= 100:
		return "is in excellent condition."
	case percent >= 90:
		return "has a few scratches."
	case percent >= 75:
		return "has some small wounds and bruises."
	case percent >= 50:
		return "has quite a few wounds."
	case percent >= 30:
		return "has some big nasty wounds and scratches."
	case percent >= 15:
		return "looks pretty hurt."
	case percent >= 0:
		return "is in awful condition."
	default:
		return "is bleeding awfully from big wounds."
	}
}

func appendObjectExtraDescLook(result *ObservationResult, ch combat.Combatant, object *ObjectInstance, desc string) {
	// C's look_at_target writes the extra description with send_to_char(desc, ch)
	// (src/act.informative.c:1043,1052,1063). Disk prototypes end in CRLF, while
	// synthetic descriptions (create_money) do not, and C's next write then
	// continues on the same line.
	result.worldText(ch, desc)
	appendObjectLook(result, ch, object, 6)
}

func appendObjectLook(result *ObservationResult, ch combat.Combatant, object *ObjectInstance, mode int) {
	if object == nil {
		return
	}
	if mode == 6 {
		flags := coloredObjectVisibleFlags(ch, object)
		if flags == "" {
			// C show_obj_to_char(mode 6) emits an empty line ("\r\n") with no space
			// when no flags match (src/act.informative.c:99,177).
			result.bare(ch, "\r\n")
		} else {
			result.literal(ch, flags)
		}
		return
	}
	if object.GetTypeFlag() == ITEM_NOTE {
		// C reads one per-object field, action_description, for both the
		// mailed-letter text and a written note; a fresh instance starts
		// as the prototype's (src/db.c read_object's struct copy; look and
		// read both route through show_obj_to_char mode 5,
		// src/act.informative.c:106-117,183-199).
		if object.Runtime.MailText != "" {
			mailText := strings.TrimRight(object.Runtime.MailText, "\x00")
			result.literal(ch, "There is something written upon it:\r\n\r\n"+mailText)
			return
		}
		if actionDesc := object.ActionDescription(); actionDesc != "" {
			result.literal(ch, "There is something written upon it:\r\n\r\n"+actionDesc)
		} else {
			result.literal(ch, "It's blank.")
		}
		return
	}
	text := "You see nothing special.."
	if object.GetTypeFlag() == ITEM_DRINKCON {
		text = "It looks like a drink container."
	}
	result.literal(ch, text+coloredObjectVisibleFlags(ch, object))
}

// objectVisibleFlags builds the parenthesized flag annotations C appends in
// show_obj_to_char and list_obj_to_char, without color. This is the form used
// by C's oc_show_list-derived views (room contents, container contents,
// inventory), which stay plain at every color level (src/oc.c:82-170).
func objectVisibleFlags(ch combat.Combatant, object *ObjectInstance) string {
	return objectFlagAnnotations(ch, object, false)
}

// coloredObjectVisibleFlags is the C show_obj_to_char variant: at exactly
// complete color level (COLOR_LEV(ch)==C_CMP) the bless/magic/glow phrases are
// wrapped in KBLU/KYEL/KWHT and reset with KNRM before the closing paren
// (src/act.informative.c:132-164, src/screen.h). Levels 0-2 stay plain.
func coloredObjectVisibleFlags(ch combat.Combatant, object *ObjectInstance) string {
	return objectFlagAnnotations(ch, object, completeObservationColor(ch))
}

// ObjectGlowAnnotations is the glow annotations show_obj_to_char appends to
// an object's short description for viewer, and nothing else: "(blue glow)"
// on a blessed object under AFF_DETECT_ALIGN, "(yellow glow)" on a magic one
// under AFF_DETECT_MAGIC, "(glowing)" on a glowing one, in that order after
// one leading space (src/act.informative.c:132-164). Each is a property the
// viewer's own affects reveal, so the answer is the viewer's. It leaves out
// "(invisible)", "(humming)" and "(covered)", and paints nothing at any
// colour level. objectFlagAnnotations is the player's whole string; tests
// hold the two together.
//
// It is for a projection that names an object the viewer already sees. A
// caller that has not established CAN_SEE_OBJ must not call it: the
// annotations would then describe an object the viewer cannot see.
func ObjectGlowAnnotations(viewer combat.Combatant, object *ObjectInstance) string {
	return objectGlows(viewer, object, false)
}

// ObjectGlowAnnotationsStyled is ObjectGlowAnnotations with the glow words in
// the colours show_obj_to_char gives a viewer at complete colour (KBLU, KYEL,
// KWHT, reset before the closing paren), whatever the viewer's own colour
// level. The same CAN_SEE_OBJ rule applies.
func ObjectGlowAnnotationsStyled(viewer combat.Combatant, object *ObjectInstance) string {
	return objectGlows(viewer, object, true)
}

// objectGlows renders both of the above.
func objectGlows(viewer combat.Combatant, object *ObjectInstance, colorize bool) string {
	if object == nil {
		return ""
	}
	var flags []string
	if object.HasExtraFlag(0, itemExtraBless) && observationBodyAffected(viewer, affDetectAlign) {
		flags = append(flags, glowAnnotation("\x1b[34m", "blue glow", colorize)) // KBLU
	}
	if object.HasExtraFlag(0, itemExtraMagic) && observationBodyAffected(viewer, affDetectMagic) {
		flags = append(flags, glowAnnotation("\x1b[33m", "yellow glow", colorize)) // KYEL
	}
	if object.HasExtraFlag(0, itemExtraGlow) {
		flags = append(flags, glowAnnotation("\x1b[37m", "glowing", colorize)) // KWHT
	}
	if len(flags) == 0 {
		return ""
	}
	return " " + strings.Join(flags, " ")
}

func objectFlagAnnotations(ch combat.Combatant, object *ObjectInstance, colorize bool) string {
	if object == nil {
		return ""
	}
	var flags []string
	if object.HasExtraFlag(0, itemExtraInvisible) {
		flags = append(flags, "(invisible)")
	}
	if object.HasExtraFlag(0, itemExtraBless) && observationBodyAffected(ch, affDetectAlign) {
		flags = append(flags, glowAnnotation("\x1b[34m", "blue glow", colorize)) // KBLU
	}
	if object.HasExtraFlag(0, itemExtraMagic) && observationBodyAffected(ch, affDetectMagic) {
		flags = append(flags, glowAnnotation("\x1b[33m", "yellow glow", colorize)) // KYEL
	}
	if object.HasExtraFlag(0, itemExtraGlow) {
		flags = append(flags, glowAnnotation("\x1b[37m", "glowing", colorize)) // KWHT
	}
	if object.HasExtraFlag(0, itemExtraHum) {
		flags = append(flags, "(humming)")
	}
	if len(flags) == 0 {
		return ""
	}
	return " " + strings.Join(flags, " ")
}

// glowAnnotation renders one parenthesized glow flag the way C's
// show_obj_to_char does: " (" + color + phrase + KNRM + ")" when colorized,
// " (" + phrase + ")" otherwise. Parentheses and the leading space are never
// colored.
func glowAnnotation(color, phrase string, colorize bool) string {
	if colorize {
		return "(" + color + phrase + "\x1b[0m)" // KNRM
	}
	return "(" + phrase + ")"
}

// completeObservationColor reports whether the viewer's color level reaches
// C's C_CMP (3): both PRF_COLOR bits set. C gates show_obj_to_char's flag colors
// on COLOR_LEV(ch)==C_CMP, so levels 0-2 must stay plain here; this is
// deliberately stricter than observationColors, which colors other views at
// level >= 2. The level itself comes from pkg/screen.
func completeObservationColor(ch combat.Combatant) bool {
	return screen.CompleteOn(colorLevel(ch))
}

func appendPlayerEquipment(result *ObservationResult, ch combat.Combatant, target *Player) {
	if target.Equipment == nil {
		return
	}
	if len(target.Equipment.GetEquippedItems()) == 0 {
		return
	}
	result.act(ch, target, nil, "\r\n$N is using:")
	for slot := SlotLight; slot < SlotMax; slot++ {
		cPos := int(slot)
		item, _ := target.Equipment.GetItemInSlot(slot)
		if item == nil || !chCanSeeObj(observationBodyActor(ch), item) {
			continue
		}
		if observationBodyEquipmentPositionCovered(target, cPos) && ch != target && ch.GetLevel() <= LVL_IMMORT {
			continue
		}
		result.literal(ch, cWearWhere[cPos]+item.GetShortDesc()+coloredEquipmentObjectFlags(ch, target, item, cPos))
	}
}

func appendMobEquipment(result *ObservationResult, ch combat.Combatant, target *MobInstance) {
	equipment := target.EquipmentSnapshot()
	if len(equipment) == 0 {
		return
	}
	result.act(ch, target, nil, "\r\n$N is using:")
	positions := make([]int, 0, len(equipment))
	for position := range equipment {
		positions = append(positions, position)
	}
	sort.Ints(positions)
	for _, position := range positions {
		item := equipment[position]
		if item == nil || !chCanSeeObj(observationBodyActor(ch), item) {
			continue
		}
		where := "<used>               "
		if position >= 0 && position < len(cWearWhere) {
			where = cWearWhere[position]
		}
		result.literal(ch, where+item.GetShortDesc()+coloredObjectVisibleFlags(ch, item))
	}
}

type observationObjectLocation int

const (
	observationNowhere observationObjectLocation = iota
	observationInventory
	observationRoom
	observationEquipment
)

func (w *World) findObservationObject(ch combat.Combatant, name string) *ObjectInstance {
	object, _ := w.findObservationObjectWithLocation(ch, name)
	return object
}

// findObservationObjectWithLocation is the look-family port of C generic_find's
// object scopes (DP-1518): look_in_obj (src/act.informative.c:924),
// look_at_target (src/act.informative.c:1017), and do_examine
// (src/act.informative.c:1152) all search equipment before inventory before
// room (src/handler.c:1537-1556). It delegates to the shared GenericFindObject
// so the order lives in exactly one place (R5c); the location is mapped back
// to the "(carried)"/"(here)"/"(used)" vocabulary look_in_obj needs.
func (w *World) findObservationObjectWithLocation(ch combat.Combatant, name string) (*ObjectInstance, observationObjectLocation) {
	object, scope := w.GenericFindObject(ch, name)
	switch scope {
	case GenericFindEquip:
		return object, observationEquipment
	case GenericFindInv:
		return object, observationInventory
	case GenericFindRoom:
		return object, observationRoom
	default:
		return nil, observationNowhere
	}
}

func findExtraDescription(name string, descriptions []parser.ExtraDesc) (string, bool) {
	for _, description := range descriptions {
		if isnameWithAbbrevs(name, description.Keywords) {
			// find_exdesc returns the first keyword match's description
			// pointer and every caller tests it against NULL
			// (src/act.informative.c:987-996, :1033-1066): a NULL description
			// is "not found", and the scan does NOT continue to later nodes.
			if description.NullDescription {
				return "", false
			}
			return description.Description, true
		}
	}
	return "", false
}

func (w *World) playerPresenceLine(player *Player, viewer combat.Combatant) string {
	// list_one_char's general branch for a player (act.informative.c:546-611).
	buf := player.GetName() + " " + strings.TrimSpace(player.GetTitle())
	buf += presenceTags(player)
	if player.IsLinkless() {
		buf += " (linkless)"
	}
	flags := player.GetFlags()
	if flags&(1<<uint(PlrWriting)) != 0 {
		buf += " (writing)"
	}
	if flags&(1<<uint(PlrIt)) != 0 {
		buf += " (IT)"
	}
	switch {
	case player.IsMounted():
		buf += " is here, mounted on "
		if mount := w.riddenMount(player); mount != nil {
			buf += persName(mount, observationBodyActor(viewer)) + "."
		} else {
			buf += "thin air."
		}
	case player.GetPosition() == posFighting:
		buf += fightingPresence(player.GetFightingBody(), viewer)
	default:
		buf += positionPresence(player.GetPosition())
	}
	buf += alignAuraTag(player, viewer)
	if player.GetAFK() {
		buf += " (AFK)"
	}
	return buf
}

// mobAtDefaultPosition reports the branch list_one_char takes for a mobile:
// IS_NPC(i) && i->player.long_descr && GET_POS(i) == GET_DEFAULT_POS(i)
// (src/act.informative.c:511).
func mobAtDefaultPosition(mob *MobInstance) bool {
	return mob.Proto() != nil && mob.Proto().LongDesc != "" && mob.GetPosition() == mob.Proto().DefaultPos
}

// mobDefaultPositionLine is list_one_char's default-position branch
// (src/act.informative.c:511-526): the long description as it is stored,
// behind the invisible marker and the alignment aura. It is what C hands
// send_to_char, with no capital and no line ending of its own.
func mobDefaultPositionLine(mob *MobInstance, viewer combat.Combatant) string {
	prefix := ""
	if mob.IsAffected(affInvisible) {
		prefix = "*"
	}
	if observationBodyAffected(viewer, affDetectAlign) {
		switch align := mob.GetAlignment(); {
		case align <= -350:
			prefix += "(Red Aura) "
		case align >= 350:
			prefix += "(Blue Aura) "
		}
	}
	return prefix + mob.Proto().LongDesc
}

// mobPresenceLine is list_one_char's general branch (act.informative.c:546-612)
// for a mobile: CAP(short_descr), with the one CRLF that branch appends (:611)
// supplied by the framed line.
func mobPresenceLine(mob *MobInstance, viewer combat.Combatant) string {
	buf := capitalize(mob.GetShortDesc()) + presenceTags(mob)
	if mob.GetPosition() == posFighting {
		buf += fightingPresence(mob.GetFightingBody(), viewer)
	} else {
		buf += positionPresence(mob.GetPosition())
	}
	return buf + alignAuraTag(mob, viewer)
}

// presenceTags are list_one_char's " (invisible)" and " (hidden)".
func presenceTags(i interface{ IsAffected(int) bool }) string {
	tags := ""
	if i.IsAffected(affInvisible) {
		tags += " (invisible)"
	}
	if i.IsAffected(affHide) {
		tags += " (hidden)"
	}
	return tags
}

// fightingPresence is list_one_char's fighting text.
func fightingPresence(target combat.Combatant, viewer combat.Combatant) string {
	switch target {
	case nil:
		return " is here struggling with thin air."
	case viewer:
		return " is here, fighting YOU!"
	default:
		return " is here, fighting " + persName(asActor(target), observationBodyActor(viewer)) + "!"
	}
}

// alignAuraTag is " (Red Aura)" / " (Blue Aura)" for a viewer with
// AFF_DETECT_ALIGN.
func alignAuraTag(i interface{ GetAlignment() int }, viewer combat.Combatant) string {
	if !observationBodyAffected(viewer, affDetectAlign) {
		return ""
	}
	switch align := i.GetAlignment(); {
	case align <= -350:
		return " (Red Aura)"
	case align >= 350:
		return " (Blue Aura)"
	}
	return ""
}

// presenceAuras are the act() lines list_one_char sends after a
// character's line (act.informative.c:527-541, 612-625). BLIND is shown
// only on the default-position branch.
func presenceAuras(i Actor, defaultBranch bool) []string {
	affected := i.(interface{ IsAffected(int) bool })
	align := i.(interface{ GetAlignment() int }).GetAlignment()
	var lines []string
	if affected.IsAffected(affSanctuary) {
		if align <= -350 {
			lines = append(lines, "..."+hssh(i)+" is surrounded by a black aura!")
		} else {
			lines = append(lines, "..."+hssh(i)+" glows with a bright light!")
		}
	}
	if defaultBranch && affected.IsAffected(affBlind) {
		lines = append(lines, "..."+hssh(i)+" is groping around blindly!")
	}
	if affected.IsAffected(affInvuln) {
		lines = append(lines, "..."+hssh(i)+" is surrounded by a glowing sphere!")
	}
	if affected.IsAffected(affFlaming) {
		lines = append(lines, "..."+hssh(i)+" is engulfed in flames!")
	}
	return lines
}

func positionPresence(position int) string {
	positions := []string{
		" is lying here, dead.",
		" is lying here, mortally wounded.",
		" is lying here, incapacitated.",
		" is lying here, stunned.",
		" is sleeping here.",
		" is resting here.",
		" is sitting here.",
		"!FIGHTING!",
		" is standing here.",
	}
	if position < 0 || position >= len(positions) {
		return " is standing here."
	}
	return positions[position]
}

func formatRoomFlags(room *parser.Room) string {
	roomFlagNames := []string{
		"DARK", "DEATH", "!MOB", "INDOORS", "PEACEFUL", "SOUNDPROOF", "!TRACK", "!MAGIC",
		"TUNNEL", "PRIVATE", "GODROOM", "HOUSE", "HCRSH", "ATRIUM", "OLC", "*", "NEUTRAL",
		"BFR", "REGENROOM", "NO_WHO_ROOM", "**", "FLOW_NORTH", "FLOW_SOUTH", "FLOW_EAST",
		"FLOW_WEST", "FLOW_UP", "FLOW_DOWN", "ARENA",
	}
	var flags []string
	for bit, name := range roomFlagNames {
		if roomHasFlagBit(room.Flags, bit) {
			flags = append(flags, name)
		}
	}
	flagText := "NOBITS"
	if len(flags) > 0 {
		flagText = strings.Join(flags, " ")
	}
	sector := "Unknown"
	sectorNames := []string{
		"Inside", "City", "Field", "Forest", "Hills", "Mountain",
		"Water Swim", "Water Noswim", "Underwater", "Flying", "Desert",
		"Fire", "Earth", "Wind", "Water",
	}
	if room.Sector >= 0 && room.Sector < len(sectorNames) {
		sector = sectorNames[room.Sector]
	}
	return fmt.Sprintf("[%5d] %s [ %s ] [ %s ]", room.VNum, room.Name, flagText, sector)
}

func observationColors(ch combat.Combatant, code string) string {
	if !screen.NormalOn(colorLevel(ch)) {
		return ""
	}
	return code
}

// colorLevel is C's COLOR_LEV(ch), defined once in pkg/screen so this package and
// pkg/session cannot drift apart on the thresholds again.
func colorLevel(ch combat.Combatant) int {
	return screen.LevelFromFlags(observationBodyFlags(ch), uint(PrfColor1), uint(PrfColor2))
}

// writeRoomDescription sends do_description's buffer the way C's one
// send_to_char does (src/act.informative.c:2802): framed only where the framed
// line is C's bytes (framedWorldText), verbatim everywhere else. Framing is
// act(): it capitalizes the first rune, trims trailing line breaks and ends the
// line once. On a buffer that does not fit that shape it prints bytes C never
// printed. Lockstep play found one: in room 8061 the keyword "guild" is the
// description's last word, so the colour reset follows the final CR, the
// framed line ended at the reset and act() ended it again, a blank line
// before the exits.
func writeRoomDescription(result *ObservationResult, ch combat.Combatant, room *parser.Room) {
	desc := doDescription(room.Description, room.ExtraDescs, colorLevel(ch) > 0)
	// A room with extra descriptions gets sprintf("%s ", description)
	// (src/act.informative.c:2784): the space follows the last line break and
	// starts whatever look_at_room writes next. The session ends every
	// message's line, so a framed line carries it as the next line's prefix.
	body, prefix := desc, ""
	if strings.HasSuffix(body, "\r\n ") {
		body, prefix = body[:len(body)-1], " "
	}
	if line, ok := framedWorldText(body); ok {
		result.literal(ch, line)
		result.linePrefix = prefix
		return
	}
	result.verbatim(ch, desc)
}

// doDescription is do_description (src/act.informative.c:2757-2803), which
// look_at_room sends the room description through. It returns the bytes of
// C's one send_to_char. A room with no extra descriptions sends its
// description as it is. Otherwise C sends sprintf("%s ", description), so a
// space follows the description's last newline and starts whatever
// look_at_room prints next; and for a viewer with any color level it bolds
// each extra-description keyword where it first appears (strstr, so inside a
// longer word too), taking in the character before the match and the
// whitespace after it.
//
// The line breaks are C's (CStoredForm): fread_string keeps every whole line
// of the world file as CRLF, where the parser keeps LF. C's scan for the
// keyword's trailing whitespace stops at the CR, so when the keyword is the
// description's last word the colour reset lands between that CR and the LF
// (src/act.informative.c:2789-2796).
func doDescription(description string, extras []parser.ExtraDesc, color bool) string {
	description = CStoredForm(description)
	var keywords []string
	for _, ed := range extras {
		keywords = append(keywords, strings.Fields(ed.Keywords)...)
	}
	if len(keywords) == 0 {
		return description
	}
	buf := description + " "
	if !color {
		return buf
	}
	const bold, normal = "\x1b[0;1m", "\x1b[0m" // VT_BOLDTEX, VT_NORMALT (vt100.h:43-44)
	for _, keyword := range keywords {
		begin := strings.Index(buf, keyword)
		if begin <= 0 { // C steps back one byte; at the buffer's start that is outside it
			continue
		}
		end := begin
		for end < len(buf) && !isCSpace(buf[end]) {
			end++
		}
		if end >= len(buf) {
			continue // the "%s " space guarantees whitespace; stay defensive
		}
		buf = buf[:begin-1] + bold + buf[begin-1:begin] + buf[begin:end] + buf[end:end+1] + normal + buf[end+1:]
	}
	return buf
}

// isCSpace is isspace in the C locale.
func isCSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

func directionIndex(name string) int {
	for index, direction := range dirList {
		if isAbbrev(name, direction) {
			return index
		}
	}
	return -1
}

// CStoredForm is a world string as C stored it. The parser keeps each line
// break as LF; fread_string keeps it as CRLF (src/db.c:2705-2717), as do the
// port's own writers of a mobile's long description. Nothing else moves, so a
// lone CR inside a line stays the byte it was. Exported for the callers that
// print a stored string as C's send_to_char wrote it: do_stat_character's
// "L-Des: " (src/act.wizard.c:733-734) and the medit menu (src/medit.c:633).
func CStoredForm(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
}

func normalizeObservationText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimRight(text, "\n")
	return strings.ReplaceAll(text, "\n", "\r\n")
}

func startsWithVowel(text string) bool {
	if text == "" {
		return false
	}
	return strings.ContainsRune("aeiouyAEIOUY", rune(text[0]))
}
