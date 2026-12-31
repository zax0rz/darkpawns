// Package game: act_movement.go — movement commands, door handling, sleep/rest/stand/sit/wake, follow.
//
// Ported from src/act.movement.c (CircleMUD / Dark Pawns MUD).
package game

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// ---------------------------------------------------------------------------
// Constants ported from structs.h / constants.c
// ---------------------------------------------------------------------------

// Room flag bit indices from structs.h.
const (
	roomFlagDeath      = 1
	roomFlagIndoors    = 3
	roomFlagTunnel     = 8
	roomFlagSecretMark = 20
)

// Sector type constants — from structs.h SECT_*.
const (
	SECT_INSIDE       = 0
	SECT_CITY         = 1
	SECT_FIELD        = 2
	SECT_FOREST       = 3
	SECT_HILLS        = 4
	SECT_MOUNTAIN     = 5
	SECT_WATER_SWIM   = 6
	SECT_WATER_NOSWIM = 7
	SECT_UNDERWATER   = 8
	SECT_FLYING       = 9
	SECT_DESERT       = 10
	SECT_FIRE         = 11
	SECT_EARTH        = 12
	SECT_WIND         = 13
	SECT_WATER        = 14
	SECT_SWAMP        = 15
)

// Direction name array (matching dirs[] from constants.c).
var dirs = []string{
	"north",
	"east",
	"south",
	"west",
	"up",
	"down",
}

// revDir reverses direction indices (2 ↔ 0, 3 ↔ 1, 5 ↔ 4).
var revDir = []int{
	2, // north → south
	3, // east → west
	0, // south → north
	1, // west → east
	5, // up → down
	4, // down → up
}

// movementLoss is the single shared per-sector movement-cost table, indexed by
// the SECT_* enum (from src/constants.c movement_loss[]).
//
// WARNING — do NOT "fix" indices 8/9 by copying C's inline comments verbatim.
// C's array comments are swapped relative to the enum: the comment at index 8
// reads "/* Flying */" but the enum is SECT_UNDERWATER=8, and index 9 reads
// "/* Underwater */" but the enum is SECT_FLYING=9. The array is indexed by
// SECT(room) at runtime, so the VALUES win and the comments are noise. Runtime
// behavior: UNDERWATER (sector 8) = 2, FLYING (sector 9) = 6.
// See docs/briefs/BRIEF-2026-07-11-glm-dp1029-movement-cost.md.
var movementLoss = []int{
	2, // INSIDE (0)
	2, // CITY (1)
	3, // FIELD (2)
	4, // FOREST (3)
	5, // HILLS (4)
	7, // MOUNTAIN (5)
	5, // WATER_SWIM (6)
	6, // WATER_NOSWIM (7)
	2, // UNDERWATER (sector 8) — C comment LIES ("Flying"); enum wins
	6, // FLYING (sector 9) — C comment LIES ("Underwater"); enum wins
	8, // DESERT (10)
	6, // FIRE (11)
	6, // EARTH (12)
	6, // WIND (13)
	6, // WATER (14)
	4, // SWAMP (15)
}

// Door command indices.
const (
	scmdOpen   = 0
	scmdClose  = 1
	scmdUnlock = 2
	scmdLock   = 3
	scmdPick   = 4
)

// cmdDoor names (matching cmd_door[] in C).
var cmdDoor = []string{
	"open",
	"close",
	"unlock",
	"lock",
	"pick",
}

// Door subcommand requirement flags.
const (
	needOpen     = 1 << 0
	needClosed   = 1 << 1
	needUnlocked = 1 << 2
	needLocked   = 1 << 3
)

var flagsDoor = []int{
	needClosed | needUnlocked, // SCMD_OPEN
	needOpen,                  // SCMD_CLOSE
	needClosed | needLocked,   // SCMD_UNLOCK
	needClosed | needUnlocked, // SCMD_LOCK
	needClosed | needLocked,   // SCMD_PICK
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// getExit returns the exit in the given direction for the player's current room.
// Direction is an index into dirs[] (0=north...5=down).
func getExit(w *World, ch *Player, dir int) (parser.Exit, bool) {
	if dir < 0 || dir >= len(dirs) {
		return parser.Exit{}, false
	}
	room := w.GetRoomInWorld(ch.GetRoom())
	if room == nil {
		return parser.Exit{}, false
	}
	ext, ok := room.Exits[dirs[dir]]
	return ext, ok
}

// hasBoat checks if a player can traverse water sectors.
func hasBoat(w *World, ch *Player) bool {
	if ch.GetLevel() >= lvlImmort {
		return true
	}
	if ch.IsAffected(affWaterWalk) {
		return true
	}
	if ch.IsAffected(affFly) {
		return true
	}
	// Check inventory for ITEM_BOAT
	if ch.Inventory != nil {
		for _, obj := range ch.Inventory.Snapshot() {
			if obj != nil && obj.Prototype != nil && obj.Prototype.TypeFlag == ITEM_BOAT {
				return true
			}
		}
	}
	// Check equipment for ITEM_BOAT
	if ch.Equipment != nil {
		for _, obj := range ch.Equipment.Snapshot() {
			if obj != nil && obj.Prototype != nil && obj.Prototype.TypeFlag == ITEM_BOAT {
				return true
			}
		}
	}
	return false
}

// hasKey checks if a player has a key object by vnum (src/act.movement.c:428-441).
func hasKey(ch *Player, key int) bool {
	if ch.Inventory != nil {
		for _, obj := range ch.Inventory.Snapshot() {
			if obj != nil && obj.VNum == key {
				return true
			}
		}
	}
	if ch.Equipment != nil {
		if obj, ok := ch.Equipment.GetItemInSlot(SlotHold); ok && obj != nil && obj.VNum == key {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Core Movement
// ---------------------------------------------------------------------------

// MoveResult describes the players moved by one command-layer movement
// transaction. Messages are emitted through Act while the transaction runs;
// the session layer uses this result only for room observations and dirty vars.
type MoveResult struct {
	Success     bool
	NewRoomVNum int
	Followers   []string
}

// DoMove is the canonical command-layer directional movement entry point.
func (w *World) DoMove(ch *Player, direction string) MoveResult {
	dir := searchBlock(strings.ToLower(strings.TrimSpace(direction)), dirs, false)
	if dir < 0 {
		// C never parses a direction string here.
		return MoveResult{}
	}
	result := MoveResult{}
	result.Success = performMoveResult(w, ch, dir, false, &result)
	if result.Success {
		result.NewRoomVNum = ch.GetRoom()
	}
	return result
}

// DoFleeMove executes the do_simple_move leg selected by C do_flee. Unlike a
// normal directional command it does not move followers, and it re-runs the
// direction special-procedure check because C passes need_specials_check=TRUE.
func (w *World) DoFleeMove(ch *Player, direction string) bool {
	dir := searchBlock(strings.ToLower(strings.TrimSpace(direction)), dirs, false)
	if dir < 0 {
		return false
	}
	return doSimpleMove(w, ch, dir, true)
}

// doSimpleMove moves a character assuming follower traversal is handled by
// performMoveResult. It mirrors C do_simple_move.
func doSimpleMove(w *World, ch *Player, dir int, needSpecialsCheck bool) bool {
	if needSpecialsCheck && w.movementSpecialBlocks(ch, dirs[dir]) {
		return false
	}

	// Charmed check
	if ch.IsAffected(affCharm) && ch.GetFollowing() != "" {
		if leader := w.followingActor(ch.GetFollowing()); leader != nil && ch.GetRoom() == leader.GetRoom() {
			movementSendToChar(ch, "The thought of leaving your master makes you weep.")
			return false
		}
	}

	ext, ok := getExit(w, ch, dir)
	if !ok {
		movementSendToChar(ch, "Alas, you cannot go that way...")
		w.moveBlocked(ch, dir, MoveBlockedNoWay, needSpecialsCheck)
		return false
	}

	toRoom := w.GetRoomInWorld(ext.ToRoom)
	if toRoom == nil {
		movementSendToChar(ch, "Alas, you cannot go that way...")
		w.moveBlocked(ch, dir, MoveBlockedNoWay, needSpecialsCheck)
		return false
	}

	room := w.GetRoomInWorld(ch.GetRoom())
	if room == nil {
		return false
	}

	// Water sector boat check
	if room.Sector == SECT_WATER_NOSWIM || toRoom.Sector == SECT_WATER_NOSWIM {
		if !hasBoat(w, ch) {
			movementSendToChar(ch, "You need a boat to go there.")
			w.moveBlocked(ch, dir, MoveBlockedBoat, needSpecialsCheck)
			return false
		}
	}

	// Validate sector types before indexing movementLoss (DP-924).
	// C uses SECT() macro with no bounds check (UB on bad values);
	// Go panics on out-of-range, so we guard explicitly.
	if room.Sector < 0 || room.Sector >= len(movementLoss) ||
		toRoom.Sector < 0 || toRoom.Sector >= len(movementLoss) {
		movementSendToChar(ch, "You can't go that way.")
		return false
	}

	// Movement points needed is avg of src and dest sector movement loss.
	needMovement := (movementLoss[room.Sector] + movementLoss[toRoom.Sector]) >> 1

	mount := w.riddenMount(ch)
	if ch.IsMounted() && mount == nil {
		w.clearMountedPair(ch, nil)
		return false
	}

	// Exhaustion is checked before tunnel/indoors gates, but movement is not
	// deducted until every precondition has passed.
	if mount != nil && mount.GetPosition() < combat.PosStanding {
		movementSendToChar(ch, "Your mount is in no position to go ANYWHERE!")
		return false
	}
	if mount != nil && mount.GetMove() < needMovement {
		movementSendToChar(ch, "Your mount is too exhausted to carry you further.")
		SendToChar(mount, "You are too exhausted to carry your rider further.\r\n")
		return false
	}
	if mount == nil && ch.GetLevel() < lvlImmort && ch.GetMove() < needMovement {
		if needSpecialsCheck && ch.GetFollowing() != "" {
			movementSendToChar(ch, "You are too exhausted to follow.")
		} else {
			movementSendToChar(ch, "You are too exhausted.")
		}
		w.moveBlocked(ch, dir, MoveBlockedExhausted, needSpecialsCheck)
		return false
	}

	// Room tunnel check
	if movementRoomHasFlag(toRoom, roomFlagTunnel, "tunnel") {
		players := w.GetPlayersInRoom(toRoom.VNum)
		if len(players) >= 1 {
			movementSendToChar(ch, "There isn't enough room there!")
			return false
		}
	}

	if mount != nil && movementRoomHasFlag(toRoom, roomFlagIndoors, "indoors") {
		movementSendToChar(ch, "You can't ride in there! Dismount first!")
		return false
	}

	if mount == nil && ch.GetLevel() < lvlImmort && !ch.SpendMove(needMovement) {
		return false
	}

	wasIn := ch.GetRoom()

	// Leave message
	if mount != nil {
		if !mount.IsAffected(affSneak) {
			Act(w, true, mount, ch, nil, nil, fmt.Sprintf("$N rides %s on $n.", dirs[dir]), "", ToNotVict)
		}
		if err := w.MobTransfer(mount, ext.ToRoom); err != nil {
			slog.Error("mount movement transfer failed", "mount", mount.GetName(), "from", wasIn, "to", ext.ToRoom, "error", err)
			return false
		}
	} else if !ch.IsAffected(affSneak) {
		Act(w, true, ch, nil, nil, nil, fmt.Sprintf("$n leaves %s.", dirs[dir]), "", ToRoom)
	}

	// Move character using the world transfer primitive so light accounting and
	// room membership invariants remain centralized.
	if err := w.PlayerTransfer(ch, ext.ToRoom); err != nil {
		slog.Error("movement transfer failed", "player", ch.Name, "from", wasIn, "to", ext.ToRoom, "error", err)
		if mount != nil {
			if rollbackErr := w.MobTransfer(mount, wasIn); rollbackErr != nil {
				slog.Error("mount movement rollback failed", "mount", mount.GetName(), "to", wasIn, "error", rollbackErr)
			}
		}
		return false
	}
	if mount != nil && !mount.SpendMove(needMovement) {
		return false
	}

	// Arrival message
	sendPlayerMovementArrival(w, ch, mount, dir, toRoom)

	// C renders the mover's destination room here, before greet/entry triggers
	// and before perform_move recursively moves followers (R1/R5e). The session
	// callback is nil for NPCs and disconnected players, matching ch->desc.
	if w.MovementLook != nil {
		w.MovementLook(ch)
	}

	if !ch.IsAffected(affSneak) {
		// MobProg greet: C-style trigger for specific mobs.
		w.MpGreetActor(ch, ext.ToRoom)
		// Lua greet triggers for all mobs in the new room with the script
		// in C's world[room].people newest-first order.
		if ScriptEngine != nil {
			for _, mob := range w.COrderedRoomMobs(ext.ToRoom) {
				if mob.HasScript("greet") {
					ctx := mob.CreateScriptContext(ch, nil, "")
					ctx.World = NewWorldScriptableAdapter(w)
					ctx.RoomVNum = ext.ToRoom
					if _, err := mob.RunScript("greet", ctx); err != nil {
						slog.Warn("greet script error", "mob_vnum", mob.GetVNum(), "error", err)
					}
				}
			}
		}
	}

	// Death trap check
	if movementRoomHasFlag(toRoom, roomFlagDeath, "death") && ch.GetLevel() < lvlImmort {
		w.deathTrap(ch)
		return false
	}

	// C act.movement.c:304-305 — run_script(ch, ch, NULL, &world[ch->in_room],
	// NULL, "enter", LT_ROOM) after a successful move; the return value is
	// ignored.
	w.RunRoomEnterScript(ch)

	return true
}

func sendPlayerMovementArrival(w *World, ch *Player, mount *MobInstance, dir int, toRoom *parser.Room) {
	if !ch.IsAffected(affSneak) {
		switch dir {
		case 0, 1, 2, 3:
			direct := dirs[revDir[dir]]
			var msg string
			if ch.IsAffected(affFly) {
				msg = fmt.Sprintf("$n flies in from the %s.", direct)
			} else if toRoom.Sector == SECT_UNDERWATER {
				msg = fmt.Sprintf("$n swims in from the %s.", direct)
			} else if mount != nil {
				msg = fmt.Sprintf("$n rides in from the %s on $N.", direct)
			} else {
				msg = fmt.Sprintf("$n arrives from the %s.", direct)
			}
			Act(w, true, ch, mount, nil, nil, msg, "", ToRoom)
		case 4:
			if ch.IsAffected(affFly) {
				Act(w, true, ch, nil, nil, nil, "$n flies in from below.", "", ToRoom)
			} else if toRoom.Sector == SECT_UNDERWATER {
				Act(w, true, ch, nil, nil, nil, "$n swims in from below.", "", ToRoom)
			} else if mount != nil {
				Act(w, true, ch, mount, nil, nil, "$n rides in from below on $N.", "", ToRoom)
			} else {
				Act(w, true, ch, nil, nil, nil, "$n climbs in from below.", "", ToRoom)
			}
		case 5:
			if ch.IsAffected(affFly) {
				Act(w, true, ch, nil, nil, nil, "$n flies in from above.", "", ToRoom)
			} else if toRoom.Sector == SECT_UNDERWATER {
				Act(w, true, ch, nil, nil, nil, "$n swims in from above.", "", ToRoom)
			} else if mount != nil {
				Act(w, true, ch, mount, nil, nil, "$n rides in from above on $N.", "", ToRoom)
			} else {
				Act(w, true, ch, nil, nil, nil, "$n climbs in from above.", "", ToRoom)
			}
		}
	}
}

func (w *World) riddenMount(rider *Player) *MobInstance {
	if rider == nil {
		return nil
	}
	return w.mountedFollowerFor(rider)
}

func (w *World) clearMountedPair(rider *Player, mount *MobInstance) {
	if rider != nil {
		rider.SetAffect(affMounted, false)
		rider.MountName = ""
	}
	if mount != nil {
		mount.SetMountRider("")
	}
}

// movementSpecialBlocks mirrors C special(ch, dir+1, "") for recursively
// moved followers. The command interpreter has already run specials for the
// original mover, but followers must independently be allowed or blocked by
// the entities in their room.
func (w *World) movementSpecialBlocks(ch *Player, direction string) bool {
	roomVNum := ch.GetRoom()
	for _, mob := range w.COrderedRoomMobs(roomVNum) {
		if spec := GetMobSpec(mob.VNum); spec != nil && spec(w, ch, mob, direction, "") {
			return true
		}
	}
	if spec := GetRoomSpec(roomVNum); spec != nil && spec(w, ch, nil, direction, "") {
		return true
	}
	for _, item := range w.GetItemsInRoom(roomVNum) {
		if item == nil {
			continue
		}
		if spec := GetObjSpecForObject(item.VNum); spec != nil && spec(w, ch, item, direction, "") {
			return true
		}
	}
	if ch.Equipment != nil {
		for _, item := range ch.Equipment.GetEquippedItems() {
			if item == nil {
				continue
			}
			if spec := GetObjSpecForObject(item.VNum); spec != nil && spec(w, ch, item, direction, "") {
				return true
			}
		}
	}
	if ch.Inventory != nil {
		for _, item := range ch.Inventory.FindItems("") {
			if item == nil {
				continue
			}
			if spec := GetObjSpecForObject(item.VNum); spec != nil && spec(w, ch, item, direction, "") {
				return true
			}
		}
	}
	return false
}

// roomHasFlag supports both parsed numeric bitmasks and the legacy named flags
// used by focused in-memory tests.
func movementRoomHasFlag(room *parser.Room, bit int, legacyName string) bool {
	if room == nil {
		return false
	}
	if roomHasFlagBit(room.Flags, bit) {
		return true
	}
	return roomHasNamedFlag(room, legacyName)
}

func performMoveResult(w *World, ch *Player, dir int, needSpecialsCheck bool, result *MoveResult) bool {
	if ch == nil || dir < 0 || dir >= len(dirs) {
		return false
	}

	ext, ok := getExit(w, ch, dir)
	if !ok || ext.ToRoom == -1 {
		movementSendToChar(ch, "Alas, you cannot go that way...")
		w.moveBlocked(ch, dir, MoveBlockedNoWay, needSpecialsCheck)
		return false
	}

	if ext.ExitInfo&parser.ExitClosed != 0 {
		if ext.Keywords != "" {
			room := w.GetRoomInWorld(ch.GetRoom())
			isSecret := strings.Contains(ext.Keywords, "secret")
			if isSecret && !movementRoomHasFlag(room, roomFlagSecretMark, "secret_mark") {
				movementSendToChar(ch, "Alas, you cannot go that way...")
				w.moveBlocked(ch, dir, MoveBlockedNoWay, needSpecialsCheck)
			} else {
				movementSendToChar(ch, fmt.Sprintf("The %s seems to be closed.", CFName(ext.Keywords)))
				// A locked door is still EX_CLOSED: the line says closed only.
				w.doorShown(ch, dir, CFName(ext.Keywords), DoorStateClosed)
				w.doorMet(ch, dir, DoorStateClosed, needSpecialsCheck)
			}
		} else {
			movementSendToChar(ch, "It seems to be closed.")
			w.doorShown(ch, dir, "", DoorStateClosed)
			w.doorMet(ch, dir, DoorStateClosed, needSpecialsCheck)
		}
		return false
	}

	wasIn := ch.GetRoom()
	if !doSimpleMove(w, ch, dir, needSpecialsCheck) {
		return false
	}

	// Followers: C walks ch->followers, players and mobiles alike, newest
	// first (src/act.movement.c:342-351).
	for _, follower := range w.GetFollowerActors(ch.Name) {
		switch f := follower.(type) {
		case *Player:
			if f.GetRoom() == wasIn && f.GetPosition() >= combat.PosStanding {
				Act(nil, false, f, ch, nil, nil, "You follow $N.\r\n", "", ToChar)
				f.SetAffect(affHide, false)
				if performMoveResult(w, f, dir, true, result) && result != nil {
					result.Followers = append(result.Followers, f.Name)
				}
			}
		case *MobInstance:
			w.moveMobFollower(f, ch, wasIn, dir)
		}
	}
	return true
}

// moveMobFollower is one mobile iteration of perform_move's follower loop
// (src/act.movement.c:344-349): a standing follower still in the room the
// leader left, and not the leader's own ridden mount (get_rider), follows
// through perform_move(follower, dir, 1). Its "You follow $N." has no
// descriptor to reach.
func (w *World) moveMobFollower(f *MobInstance, leader Actor, wasIn, dir int) {
	if f == nil || f.GetRoom() != wasIn || f.GetPosition() < combat.PosStanding {
		return
	}
	if rider := w.GetRider(f); rider != nil && Actor(rider) == leader {
		return
	}
	f.RemoveAffected(affHide)
	w.performMoveMob(f, dir, true)
}

// ---------------------------------------------------------------------------
// Door Commands
// ---------------------------------------------------------------------------

// findDoor locates a door by keyword or direction.
// Returns door index (0-5) or -1 on failure.
func findDoor(w *World, ch *Player, doorType, dir, cmdname string) int {
	room := w.GetRoomInWorld(ch.GetRoom())
	revealsSecrets := room != nil && room.HasFlag(20)
	if dir != "" {
		// A direction was specified
		door := searchBlock(dir, dirs, false)
		if door == -1 {
			ch.SendMessage("That's not a direction.\r\n")
			return -1
		}
		ext, ok := getExit(w, ch, door)
		if !ok || strings.Contains(ext.Keywords, "secret") && !revealsSecrets {
			ch.SendMessage("I really don't see how you can do anything there.\r\n")
			return -1
		}
		if ext.Keywords != "" {
			if cIsName(doorType, ext.Keywords) {
				return door
			}
			ch.SendMessage(fmt.Sprintf("I see no %s there.\r\n", doorType))
			return -1
		}
		// No keywords on exit — it's just a direction, return the door index
		return door
	}

	// Try to locate by keyword
	if doorType == "" {
		ch.SendMessage(fmt.Sprintf("What is it you want to %s?\r\n", cmdname))
		return -1
	}

	if room == nil {
		return -1
	}

	for door := range dirs {
		ext, ok := room.Exits[dirs[door]]
		if ok && ext.Keywords != "" && cIsName(doorType, ext.Keywords) &&
			(!strings.Contains(ext.Keywords, "secret") || revealsSecrets) {
			return door
		}
	}

	ch.SendMessage(fmt.Sprintf("There doesn't seem to be %s %s here.\r\n", an(doorType), doorType))
	return -1
}

// doDoorcmd executes a container or exit subcommand after the exact C
// precondition ladder has succeeded.
func doDoorcmd(w *World, ch *Player, obj *ObjectInstance, door int, scmd int) {
	room := w.GetRoomInWorld(ch.GetRoom())
	if room == nil || obj == nil && (door < 0 || door >= len(dirs)) {
		return
	}

	var ext parser.Exit
	if obj == nil {
		var hasExt bool
		ext, hasExt = room.Exits[dirs[door]]
		if !hasExt {
			return
		}
	}

	otherRoomVNum := -1
	var backExt parser.Exit
	hasBack := false
	if obj == nil {
		otherRoomVNum = ext.ToRoom
	}
	if obj == nil && otherRoomVNum != -1 {
		otherRoom := w.GetRoomInWorld(otherRoomVNum)
		if otherRoom != nil {
			backDir := revDir[door]
			if backDir >= 0 && backDir < len(dirs) {
				backExt, hasBack = otherRoom.Exits[dirs[backDir]]
				if hasBack && backExt.ToRoom != ch.GetRoom() {
					hasBack = false
				}
			}
		}
	}

	switch scmd {
	case scmdOpen, scmdClose:
		toggleDoorFlag(w, ch, obj, door, ext, otherRoomVNum, backExt, hasBack, contClosed, parser.ExitClosed)
		ch.SendMessage("Okay.\r\n")

	case scmdUnlock, scmdLock, scmdPick:
		toggleDoorFlag(w, ch, obj, door, ext, otherRoomVNum, backExt, hasBack, contLocked, parser.ExitLocked)
		if scmd == scmdPick {
			ch.SendMessage("The lock quickly yields to your skills.\r\n")
		} else {
			ch.SendMessage("*Click*\r\n")
		}
	}

	// Notify the room
	roomFormat := fmt.Sprintf("$n %ss ", cmdDoor[scmd])
	if scmd == scmdPick {
		roomFormat = "$n skillfully picks the lock on "
	}
	if obj != nil {
		roomFormat += "$p."
		if obj.Location.Kind == ObjInRoom {
			Act(w, false, ch, nil, obj, nil, roomFormat, "", ToRoom)
		}
	} else {
		roomFormat += "the "
		if ext.Keywords != "" {
			roomFormat += "$F."
		} else {
			roomFormat += "door."
		}
		Act(w, false, ch, nil, nil, nil, roomFormat, ext.Keywords, ToRoom)
	}

	// Notify the other room for open/close
	if (scmd == scmdOpen || scmd == scmdClose) && hasBack {
		backName := "door"
		if backExt.Keywords != "" {
			backName = CFName(backExt.Keywords)
		}
		suffix := "ed"
		if scmd == scmdClose {
			suffix = "d"
		}
		msg := fmt.Sprintf("The %s %s %s%s from the other side.\r\n",
			backName, verbIs(backName), cmdDoor[scmd], suffix)
		actDoorDestinationMessage(w, otherRoomVNum, msg)
	}
}

// actDoorDestinationMessage mirrors C's paired TO_ROOM/TO_CHAR calls for the
// far-side door notice (src/act.movement.c:519-530). The supplied text already
// ends in CRLF; Act appends its own CRLF as perform_act does.
func actDoorDestinationMessage(w *World, roomVNum int, message string) {
	actors := w.actChar(roomVNum)
	if len(actors) == 0 {
		return
	}
	actor := actors[0]
	Act(w, false, actor, nil, nil, nil, message, "", ToRoom)
	Act(w, false, actor, nil, nil, nil, message, "", ToChar)
}

func toggleDoorFlag(w *World, ch *Player, obj *ObjectInstance, door int, ext parser.Exit, otherRoomVNum int, backExt parser.Exit, hasBack bool, objectFlag, exitFlag int) {
	if obj != nil {
		obj.SetValue(contFlags, obj.GetValue(contFlags)^objectFlag)
		return
	}

	ext.ExitInfo ^= exitFlag
	w.SetExitInfo(ch.GetRoom(), dirs[door], ext.ExitInfo)
	if hasBack {
		backExt.ExitInfo ^= exitFlag
		w.SetExitInfo(otherRoomVNum, dirs[revDir[door]], backExt.ExitInfo)
	}
}

var doorNumber = number

// okPick checks whether a pick attempt succeeds.
func okPick(w *World, ch *Player, keynum int, pickproof bool, scmd int) bool {
	percent := doorNumber(1, 101)
	if scmd != scmdPick {
		return true
	}

	var picks *ObjectInstance
	if ch.Equipment != nil {
		picks, _ = ch.Equipment.GetItemInSlot(SlotHold)
	}
	canBreak := 0
	switch {
	case keynum < 0:
		sendToChar(ch, "Odd - you can't seem to find a keyhole.")
	case (picks == nil || picks.VNum != 8027) && ch.GetLevel() < lvlImmort:
		sendToChar(ch, "You'll need to hold a set of lockpicks before you can pick a lock!")
	case pickproof:
		sendToChar(ch, "It resists your attempts to pick it.")
		canBreak = 2
	case percent > ch.GetSkill(SkillPickLock):
		sendToChar(ch, "You failed to pick the lock.")
		canBreak = 1
	default:
		return true
	}

	if picks != nil && canBreak != 0 && ch.GetLevel() < doorNumber(0, 30)+canBreak {
		Act(w, false, ch, nil, nil, nil, "$n curses as $e bends some of $s lockpicks.", "", ToRoom)
		sendToChar(ch, "You ruin your lockpicks in the process.")
		if err := ch.Equipment.Unequip(SlotHold, ch.Inventory); err != nil {
			slog.Error("unequip ruined lockpicks", "player", ch.GetName(), "error", err)
			return false
		}
		ch.applySpellUnequipWipe(picks)
		w.ExtractObject(picks, ch.GetRoom())
		broken, err := w.SpawnObject(8028, -1)
		if err != nil {
			slog.Error("spawn broken lockpicks", "player", ch.GetName(), "error", err)
			return false
		}
		if err := ch.Equipment.Equip(broken, ch.Inventory); err != nil {
			slog.Error("equip broken lockpicks", "player", ch.GetName(), "error", err)
			if moveErr := w.MoveObject(broken, LocInventoryPlayer(ch.GetName())); moveErr != nil {
				slog.Error("rollback broken lockpicks to inventory", "player", ch.GetName(), "error", moveErr)
			}
		} else {
			ch.checkEquipmentStats()
		}
	}
	return false
}

// doGenDoor generic door command handler (open/close/lock/unlock/pick).
func doGenDoor(w *World, ch *Player, argument string, scmd int) {
	// C do_gen_door: skip_spaces, then an empty argument gives "%s what?"
	// (src/act.movement.c:604-608). An argument that is only fill words is not
	// empty, so it survives and reaches find_door's "What is it you want to
	// %s?" (:403-410). Go collapsed both into the post-fill-word empty case and
	// printed "Open what?" for "open the" (DP-1516 item 2).
	if strings.TrimSpace(argument) == "" {
		ch.SendMessage(strings.ToUpper(cmdDoor[scmd][:1]) + cmdDoor[scmd][1:] + " what?\r\n")
		return
	}
	doorType, dir := twoArguments(argument)
	if doorType == "" {
		ch.SendMessage(fmt.Sprintf("What is it you want to %s?\r\n", cmdDoor[scmd]))
		return
	}

	obj, _ := w.ResolveObjectInInventory(ch, doorType)
	if obj == nil {
		obj, _ = w.ResolveObjectInRoom(ch, doorType)
	}

	door := -1
	if obj == nil {
		door = findDoor(w, ch, doorType, dir, cmdDoor[scmd])
		if door < 0 {
			return
		}
	}

	var keynum int
	var openable, open, unlocked, pickproof bool
	if obj != nil {
		keynum = obj.GetValue(contKey)
		flags := obj.GetValue(contFlags)
		openable = obj.GetTypeFlag() == ITEM_CONTAINER && flags&contCloseable != 0
		open = flags&contClosed == 0
		unlocked = flags&contLocked == 0
		pickproof = flags&contPickproofBit != 0
	} else {
		ext, ok := getExit(w, ch, door)
		if !ok {
			return
		}
		keynum = ext.Key
		openable = ext.ExitInfo&parser.ExitIsDoor != 0
		open = ext.ExitInfo&parser.ExitClosed == 0
		unlocked = ext.ExitInfo&parser.ExitLocked == 0
		pickproof = ext.ExitInfo&parser.ExitPickproof != 0
	}

	needed := flagsDoor[scmd]
	// doorState is what the line this command sends establishes about the
	// exit (never a container), for the out-of-band mirror once it is sent.
	doorState := ""
	switch {
	case !openable:
		Act(nil, false, ch, nil, nil, nil, "You can't $F that!", cmdDoor[scmd], ToChar)
	case !open && needed&needOpen != 0:
		ch.SendMessage("But it's already closed!\r\n")
		doorState = DoorStateClosed
	case open && needed&needClosed != 0:
		ch.SendMessage("But it's currently open!\r\n")
		doorState = DoorStateOpen
	case unlocked && needed&needLocked != 0:
		ch.SendMessage("Oh.. it wasn't locked, after all..\r\n")
	case !unlocked && needed&needUnlocked != 0:
		ch.SendMessage("It seems to be locked.\r\n")
		doorState = DoorStateLocked
	case !hasKey(ch, keynum) && ch.GetLevel() < LVL_GOD && (scmd == scmdLock || scmd == scmdUnlock):
		ch.SendMessage("You don't seem to have the proper key.\r\n")
	case okPick(w, ch, keynum, pickproof, scmd):
		doDoorcmd(w, ch, obj, door, scmd)
		if obj == nil {
			// The ladder passed, so a lock/unlock/pick acted on a closed door.
			doorState = DoorStateClosed
			switch scmd {
			case scmdOpen:
				doorState = DoorStateOpen
			case scmdLock:
				doorState = DoorStateLocked
			}
		}
	}
	if obj == nil && doorState != "" {
		// find_door picked the exit itself when no direction was typed, and no
		// line here says which one it picked, so the mirror must not either.
		if dir == "" {
			door = -1
		}
		w.doorShown(ch, door, "", doorState)
		// The player's own door command: typed, whichever exit was picked.
		w.doorMet(ch, door, doorState, false)
	}
}

func (w *World) DoOpen(ch *Player, argument string)   { doGenDoor(w, ch, argument, scmdOpen) }
func (w *World) DoClose(ch *Player, argument string)  { doGenDoor(w, ch, argument, scmdClose) }
func (w *World) DoUnlock(ch *Player, argument string) { doGenDoor(w, ch, argument, scmdUnlock) }
func (w *World) DoLock(ch *Player, argument string)   { doGenDoor(w, ch, argument, scmdLock) }
func (w *World) DoPick(ch *Player, argument string)   { doGenDoor(w, ch, argument, scmdPick) }

// CharacterDoor ports do_gen_door for a mobile body with a live descriptor.
// The command context selects the body once; object and exit reads therefore
// use the mobile while its descriptor continues to receive TO_CHAR output.
// NPC GET_SKILL reads Circle's dummy_mob, whose skill records are zero-initialized
// (src/db.c:104,1281; src/utils.h:343).
func CharacterDoor(ctx CharacterCommandContext, commandName string) CharacterCommandResult {
	if ctx.Actor == nil || ctx.World == nil {
		return CharacterCommandUnsupported
	}
	scmd, ok := map[string]int{
		"open": scmdOpen, "close": scmdClose, "unlock": scmdUnlock,
		"lock": scmdLock, "pick": scmdPick,
	}[strings.ToLower(commandName)]
	if !ok || scmd < scmdOpen || scmd > scmdPick {
		return CharacterCommandUnsupported
	}
	if player, ok := ctx.Actor.(*Player); ok {
		switch scmd {
		case scmdOpen:
			ctx.World.DoOpen(player, ctx.RawArgs)
		case scmdClose:
			ctx.World.DoClose(player, ctx.RawArgs)
		case scmdUnlock:
			ctx.World.DoUnlock(player, ctx.RawArgs)
		case scmdLock:
			ctx.World.DoLock(player, ctx.RawArgs)
		case scmdPick:
			ctx.World.DoPick(player, ctx.RawArgs)
		}
		return CharacterCommandHandled
	}
	mob, ok := ctx.Actor.(*MobInstance)
	if !ok {
		return CharacterCommandUnsupported
	}
	ctx.World.characterMobGenDoor(mob, ctx.RawArgs, scmd)
	return CharacterCommandHandled
}

func (w *World) characterMobGenDoor(mob *MobInstance, argument string, scmd int) {
	if mob == nil {
		return
	}
	send := mob.SendMessage // send_to_char follows the switched body's descriptor.
	if strings.TrimSpace(argument) == "" {
		send(strings.ToUpper(cmdDoor[scmd][:1]) + cmdDoor[scmd][1:] + " what?\r\n")
		return
	}
	doorType, dir := twoArguments(argument)
	if doorType == "" {
		send(fmt.Sprintf("What is it you want to %s?\r\n", cmdDoor[scmd]))
		return
	}

	obj, _ := w.ResolveObjectInInventory(mob, doorType)
	if obj == nil {
		obj, _ = w.ResolveObjectInRoom(mob, doorType)
	}
	door := -1
	var ext parser.Exit
	if obj == nil {
		var found bool
		door, found = w.findDoorMobForCharacter(mob, doorType, dir, cmdDoor[scmd])
		if !found {
			return
		}
		room := w.GetRoomInWorld(mob.GetRoom())
		ext, found = room.Exits[dirs[door]]
		if !found {
			return
		}
	}

	var keynum int
	var openable, open, unlocked, pickproof bool
	if obj != nil {
		flags := obj.GetValue(contFlags)
		keynum = obj.GetValue(contKey)
		openable = obj.GetTypeFlag() == ITEM_CONTAINER && flags&contCloseable != 0
		open = flags&contClosed == 0
		unlocked = flags&contLocked == 0
		pickproof = flags&contPickproofBit != 0
	} else {
		keynum = ext.Key
		openable = ext.ExitInfo&parser.ExitIsDoor != 0
		open = ext.ExitInfo&parser.ExitClosed == 0
		unlocked = ext.ExitInfo&parser.ExitLocked == 0
		pickproof = ext.ExitInfo&parser.ExitPickproof != 0
	}
	needed := flagsDoor[scmd]
	switch {
	case !openable:
		Act(w, false, mob, nil, nil, nil, "You can't $F that!", cmdDoor[scmd], ToChar)
	case !open && needed&needOpen != 0:
		send("But it's already closed!\r\n")
	case open && needed&needClosed != 0:
		send("But it's currently open!\r\n")
	case unlocked && needed&needLocked != 0:
		send("Oh.. it wasn't locked, after all..\r\n")
	case !unlocked && needed&needUnlocked != 0:
		send("It seems to be locked.\r\n")
	case !hasMobKey(mob, keynum) && mob.GetLevel() < LVL_GOD && (scmd == scmdLock || scmd == scmdUnlock):
		send("You don't seem to have the proper key.\r\n")
	case characterMobOKPick(w, mob, keynum, pickproof, scmd):
		w.characterMobDoorcmd(mob, obj, door, ext, scmd)
	}
}

func (w *World) findDoorMobForCharacter(mob *MobInstance, doorType, dir, commandName string) (int, bool) {
	room := w.GetRoomInWorld(mob.GetRoom())
	if room == nil {
		return -1, false
	}
	revealsSecrets := movementRoomHasFlag(room, roomFlagSecretMark, "secret_mark")
	if dir != "" {
		door := searchBlock(dir, dirs, false)
		if door == -1 {
			mob.SendMessage("That's not a direction.\r\n")
			return -1, false
		}
		ext, exists := room.Exits[dirs[door]]
		if !exists || strings.Contains(ext.Keywords, "secret") && !revealsSecrets {
			mob.SendMessage("I really don't see how you can do anything there.\r\n")
			return -1, false
		}
		if ext.Keywords == "" {
			return door, true
		}
		if cIsName(doorType, ext.Keywords) {
			return door, true
		}
		mob.SendMessage(fmt.Sprintf("I see no %s there.\r\n", doorType))
		return -1, false
	}
	if doorType == "" {
		mob.SendMessage(fmt.Sprintf("What is it you want to %s?\r\n", commandName))
		return -1, false
	}
	for door := range dirs {
		ext, exists := room.Exits[dirs[door]]
		if exists && ext.Keywords != "" && cIsName(doorType, ext.Keywords) &&
			(!strings.Contains(ext.Keywords, "secret") || revealsSecrets) {
			return door, true
		}
	}
	mob.SendMessage(fmt.Sprintf("There doesn't seem to be %s %s here.\r\n", an(doorType), doorType))
	return -1, false
}

func characterMobOKPick(w *World, mob *MobInstance, keynum int, pickproof bool, scmd int) bool {
	percent := doorNumber(1, 101) // C ok_pick draws before its SCMD_PICK branch.
	if scmd != scmdPick {
		return true
	}
	picks := mob.Equipped(int(SlotHold))
	canBreak := 0
	switch {
	case keynum < 0:
		mob.SendMessage("Odd - you can't seem to find a keyhole.\r\n")
	case (picks == nil || picks.VNum != 8027) && mob.GetLevel() < LVL_IMMORT:
		mob.SendMessage("You'll need to hold a set of lockpicks before you can pick a lock!\r\n")
	case pickproof:
		mob.SendMessage("It resists your attempts to pick it.\r\n")
		canBreak = 2
	case percent > 0: // GET_SKILL on an NPC is dummy_mob's zero-valued skill.
		mob.SendMessage("You failed to pick the lock.\r\n")
		canBreak = 1
	default:
		return true
	}
	if picks != nil && canBreak != 0 && mob.GetLevel() < doorNumber(0, 30)+canBreak {
		Act(w, false, mob, nil, nil, nil, "$n curses as $e bends some of $s lockpicks.", "", ToRoom)
		mob.SendMessage("You ruin your lockpicks in the process.\r\n")
		if removed := mob.UnequipItem(int(SlotHold)); removed != picks {
			slog.Error("unequip mobile lockpicks failed", "mob", mob.GetName())
			return false
		}
		w.ExtractObject(picks, mob.GetRoom())
		broken, err := w.SpawnObject(8028, -1)
		if err != nil {
			slog.Error("spawn broken mobile lockpicks failed", "mob", mob.GetName(), "error", err)
			return false
		}
		if err := w.MoveObjectToMobInventoryFront(broken, mob); err != nil {
			slog.Error("move broken mobile lockpicks failed", "mob", mob.GetName(), "error", err)
			w.ExtractObject(broken, mob.GetRoom())
			return false
		}
		if !mob.EquipItem(broken, int(SlotHold)) {
			slog.Error("equip broken mobile lockpicks failed", "mob", mob.GetName())
		}
	}
	return false
}

func (w *World) characterMobDoorcmd(mob *MobInstance, obj *ObjectInstance, door int, ext parser.Exit, scmd int) {
	room := w.GetRoomInWorld(mob.GetRoom())
	if room == nil || obj == nil && (door < 0 || door >= len(dirs)) {
		return
	}
	otherRoomVNum := -1
	var backExt parser.Exit
	hasBack := false
	if obj == nil {
		otherRoomVNum = ext.ToRoom
		if otherRoom := w.GetRoomInWorld(otherRoomVNum); otherRoom != nil {
			backDir := revDir[door]
			if backDir >= 0 && backDir < len(dirs) {
				backExt, hasBack = otherRoom.Exits[dirs[backDir]]
				if hasBack && backExt.ToRoom != mob.GetRoom() {
					hasBack = false
				}
			}
		}
	}

	switch scmd {
	case scmdOpen, scmdClose:
		if obj != nil {
			obj.SetValue(contFlags, obj.GetValue(contFlags)^contClosed)
		} else {
			ext.ExitInfo ^= parser.ExitClosed
			w.SetExitInfo(mob.GetRoom(), dirs[door], ext.ExitInfo)
			if hasBack {
				backExt.ExitInfo ^= parser.ExitClosed
				w.SetExitInfo(otherRoomVNum, dirs[revDir[door]], backExt.ExitInfo)
			}
		}
		mob.SendMessage("Okay.\r\n")
	case scmdUnlock, scmdLock, scmdPick:
		if obj != nil {
			obj.SetValue(contFlags, obj.GetValue(contFlags)^contLocked)
		} else {
			ext.ExitInfo ^= parser.ExitLocked
			w.SetExitInfo(mob.GetRoom(), dirs[door], ext.ExitInfo)
			if hasBack {
				backExt.ExitInfo ^= parser.ExitLocked
				w.SetExitInfo(otherRoomVNum, dirs[revDir[door]], backExt.ExitInfo)
			}
		}
		if scmd == scmdPick {
			mob.SendMessage("The lock quickly yields to your skills.\r\n")
		} else {
			mob.SendMessage("*Click*\r\n")
		}
	}

	roomFormat := fmt.Sprintf("$n %ss ", cmdDoor[scmd])
	if scmd == scmdPick {
		roomFormat = "$n skillfully picks the lock on "
	}
	if obj != nil {
		roomFormat += "$p."
		if obj.Location.Kind == ObjInRoom {
			Act(w, false, mob, nil, obj, nil, roomFormat, "", ToRoom)
		}
	} else {
		roomFormat += "the "
		if ext.Keywords != "" {
			roomFormat += "$F."
		} else {
			roomFormat += "door."
		}
		Act(w, false, mob, nil, nil, nil, roomFormat, ext.Keywords, ToRoom)
	}
	if (scmd == scmdOpen || scmd == scmdClose) && hasBack {
		backName := "door"
		if backExt.Keywords != "" {
			backName = CFName(backExt.Keywords)
		}
		suffix := "ed"
		if scmd == scmdClose {
			suffix = "d"
		}
		msg := fmt.Sprintf("The %s %s %s%s from the other side.\r\n", backName, verbIs(backName), cmdDoor[scmd], suffix)
		actDoorDestinationMessage(w, otherRoomVNum, msg)
	}
}

// ---------------------------------------------------------------------------
// Keyword matching helpers
// ---------------------------------------------------------------------------

// searchBlock returns the index of the first element with the given prefix.
// Returns -1 if not found.
func searchBlock(name string, list []string, exact bool) int {
	lower := strings.ToLower(name)
	for i, s := range list {
		if exact {
			if s == lower {
				return i
			}
		} else {
			if strings.HasPrefix(s, lower) {
				return i
			}
		}
	}
	return -1
}

// The prefix matcher isName() was removed in DP-1505. Its callers now use the
// exact matchers: door keyword search uses cIsName (C isname, src/handler.c:81),
// and generic_find object lookup uses isnameWithAbbrevs (C isname_with_abbrevs,
// src/handler.c:115).

// firstWord returns the first whitespace-delimited word (C's one_argument
// token). It is NOT C's fname(): see CFName in world_object.go for that.
func firstWord(keywords string) string {
	parts := strings.Fields(keywords)
	if len(parts) > 0 {
		return parts[0]
	}
	return keywords
}

// an is defined in act_item.go

// verbIs returns "are" if the word ends with 's', "is" otherwise.
// Rough approximation of "this door is" vs "these doors are".
func verbIs(s string) string {
	if s != "" && s[len(s)-1] == 's' {
		return "are"
	}
	return "is"
}

// hasMobKey is has_key (src/act.movement.c:428-441) for a mobile: the key
// object anywhere in carrying, or in the hold slot only.
func hasMobKey(m *MobInstance, key int) bool {
	for _, obj := range m.InventorySnapshot() {
		if obj != nil && obj.VNum == key {
			return true
		}
	}
	if held, ok := m.EquipmentSnapshot()[int(SlotHold)]; ok && held != nil && held.VNum == key {
		return true
	}
	return false
}

// mobGenDoor is do_gen_door (src/act.movement.c:605-642) for a descriptor-less
// mobile: the same two_arguments parse, the same generic_find object branch,
// the same find_door direction/keyword scan, gate ladder, and do_doorcmd
// mutations and audiences, with every TO_CHAR line dropped — C's
// send_to_char has no descriptor to reach on a mobile. hunt_victim builds
// "<keyword list> <direction>" and calls the real command (src/graph.c:
// 320-338 — the rev_dir switch maps back to the direction of travel); the
// mayor passes "gate" for its unlock/open/close/lock cycle (src/spec_procs.c:
// 905-913).
func (w *World) mobGenDoor(m *MobInstance, argument string, scmd int) {
	if m == nil {
		return
	}

	// two_arguments (src/interpreter.c:1265-1283): the first word is the
	// object/door type, the second the direction; trailing words are
	// dropped. A multi-word keyword list therefore puts a keyword word in
	// the direction slot and the command dies at find_door's direction
	// parse — 233 world doors carry such lists, and in C they stop hunters.
	doorType, dir := twoArguments(argument)
	if doorType == "" {
		return // "<cmd> what?" is TO_CHAR and dropped
	}

	// generic_find(type, FIND_OBJ_INV | FIND_OBJ_ROOM) runs before find_door
	// (src/act.movement.c:612), and a match does not end the command: C
	// carries obj through the gate ladder into do_doorcmd
	// (src/act.movement.c:615-635, 477), so a closed unlocked container
	// that matches the keyword is opened instead of the door.
	obj := w.mobDoorObjectTarget(m, doorType)
	door := -1
	var ext parser.Exit
	if obj == nil {
		door = w.findDoorMob(m, doorType, dir)
		if door < 0 {
			return
		}
		room := w.GetRoomInWorld(m.GetRoom())
		if room == nil {
			return
		}
		var hasExit bool
		ext, hasExit = room.Exits[dirs[door]]
		if !hasExit {
			return
		}
	}

	// do_gen_door's gate ladder (src/act.movement.c:620-640) over the
	// DOOR_* macros' two arms (src/act.movement.c:577-596): container value
	// bits for an object, EX_* bits for an exit. The refusal lines are
	// TO_CHAR and vanish for a mobile.
	needed := flagsDoor[scmd]
	var openable, open, unlocked bool
	var keynum int
	if obj != nil {
		flags := obj.GetValue(contFlags)
		keynum = obj.GetValue(contKey)
		openable = obj.GetTypeFlag() == ITEM_CONTAINER && flags&contCloseable != 0
		open = flags&contClosed == 0
		unlocked = flags&contLocked == 0
	} else {
		keynum = ext.Key
		openable = ext.ExitInfo&parser.ExitIsDoor != 0
		open = ext.ExitInfo&parser.ExitClosed == 0
		unlocked = ext.ExitInfo&parser.ExitLocked == 0
	}
	switch {
	case !openable:
		return
	case !open && needed&needOpen != 0:
		return
	case open && needed&needClosed != 0:
		return
	case unlocked && needed&needLocked != 0:
		return
	case !unlocked && needed&needUnlocked != 0:
		return
	case !hasMobKey(m, keynum) && m.GetLevel() < LVL_GOD && (scmd == scmdLock || scmd == scmdUnlock):
		return
	}

	// do_gen_door calls ok_pick after its gate ladder for every accepted
	// command, including open/close (src/act.movement.c:634, 536-542).
	// The mobile has no descriptor, but C still consumes this draw.
	// #nosec G404 — game RNG, not cryptographic
	_ = doorNumber(1, 101) // src/act.movement.c:541

	// do_doorcmd's object path (src/act.movement.c:484-511): toggle the
	// container bits, and the room act fires only for a room-located object
	// (src/act.movement.c:528-531, obj->in_room != NOWHERE); a carried
	// object has no audience and the TO_CHAR "Okay."/"*Click*" is dropped.
	if obj != nil {
		switch scmd {
		case scmdOpen, scmdClose:
			obj.SetValue(contFlags, obj.GetValue(contFlags)^contClosed)
		case scmdUnlock, scmdLock:
			obj.SetValue(contFlags, obj.GetValue(contFlags)^contLocked)
		}
		if obj.Location.Kind == ObjInRoom {
			Act(w, false, m, nil, obj, nil, fmt.Sprintf("$n %ss $p.", cmdDoor[scmd]), "", ToRoom)
		}
		return
	}

	// do_doorcmd (src/act.movement.c:479-524) for an exit: resolve the back
	// exit, toggle this side, toggle the back side.
	otherRoomVNum := ext.ToRoom
	hasBack := false
	var backExt parser.Exit
	if otherRoom := w.GetRoomInWorld(otherRoomVNum); otherRoom != nil {
		backDir := revDir[door]
		if backDir >= 0 && backDir < len(dirs) {
			backExt, hasBack = otherRoom.Exits[dirs[backDir]]
			if hasBack && backExt.ToRoom != m.GetRoom() {
				hasBack = false
			}
		}
	}

	switch scmd {
	case scmdOpen, scmdClose:
		ext.ExitInfo ^= parser.ExitClosed
		w.SetExitInfo(m.GetRoom(), dirs[door], ext.ExitInfo)
		if hasBack {
			backExt.ExitInfo ^= parser.ExitClosed
			w.SetExitInfo(otherRoomVNum, dirs[revDir[door]], backExt.ExitInfo)
		}
	case scmdUnlock, scmdLock:
		ext.ExitInfo ^= parser.ExitLocked
		w.SetExitInfo(m.GetRoom(), dirs[door], ext.ExitInfo)
		if hasBack {
			backExt.ExitInfo ^= parser.ExitLocked
			w.SetExitInfo(otherRoomVNum, dirs[revDir[door]], backExt.ExitInfo)
		}
	}

	// do_doorcmd's audiences: the room act names the exit by its keyword
	// list ($F) or "door" (src/act.movement.c:524-536); open/close also
	// notify the far side (src/act.movement.c:543-556).
	roomFormat := fmt.Sprintf("$n %ss the ", cmdDoor[scmd])
	if ext.Keywords != "" {
		Act(w, false, m, nil, nil, nil, roomFormat+"$F.", ext.Keywords, ToRoom)
	}
	if (scmd == scmdOpen || scmd == scmdClose) && hasBack {
		backName := "door"
		if backExt.Keywords != "" {
			backName = CFName(backExt.Keywords)
		}
		suffix := "ed"
		if scmd == scmdClose {
			suffix = "d"
		}
		msg := fmt.Sprintf("The %s %s %s%s from the other side.\r\n", backName, verbIs(backName), cmdDoor[scmd], suffix)
		actDoorDestinationMessage(w, otherRoomVNum, msg)
	}
}

// mobDoorObjectTarget is generic_find's FIND_OBJ_INV | FIND_OBJ_ROOM arm for
// a mobile (src/act.movement.c:612): the first get_obj_in_list_vis match in
// the mobile's carrying or the room, including the ITEM_LIGHT exception.
func (w *World) mobDoorObjectTarget(m *MobInstance, doorType string) *ObjectInstance {
	obj, _ := w.ResolveObjectInInventory(m, doorType)
	if obj == nil {
		obj, _ = w.ResolveObjectInRoom(m, doorType)
	}
	return obj
}

// findDoorMob is find_door (src/act.movement.c:370-421) for a mobile: with a
// direction word, only that exit is considered (an unparsable word is not a
// direction and stops the command); without one, the first keyword match
// wins. Refusal lines are TO_CHAR and dropped.
func (w *World) findDoorMob(m *MobInstance, doorType, dir string) int {
	room := w.GetRoomInWorld(m.GetRoom())
	if room == nil {
		return -1
	}
	revealsSecrets := movementRoomHasFlag(room, roomFlagSecretMark, "secret_mark")
	if dir != "" {
		door := searchBlock(dir, dirs, false)
		if door == -1 {
			return -1 // "That's not a direction."
		}
		ext, ok := room.Exits[dirs[door]]
		if !ok || strings.Contains(ext.Keywords, "secret") && !revealsSecrets {
			return -1 // "I really don't see how you can do anything there."
		}
		if ext.Keywords == "" {
			return door
		}
		if cIsName(doorType, ext.Keywords) {
			return door
		}
		return -1 // "I see no %s there."
	}
	if doorType == "" {
		return -1
	}
	for door := range dirs {
		ext, ok := room.Exits[dirs[door]]
		if ok && ext.Keywords != "" && cIsName(doorType, ext.Keywords) &&
			(!strings.Contains(ext.Keywords, "secret") || revealsSecrets) {
			return door
		}
	}
	return -1 // "There doesn't seem to be %s %s here."
}
