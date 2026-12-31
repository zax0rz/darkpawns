//nolint:unused // Game logic port — not yet wired to command registry.
package game

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/scripting"
)

// canTakeObj checks if a player can take an object
func (w *World) canTakeObj(ch *Player, obj *ObjectInstance) bool {
	if ch.Inventory.GetItemCount() >= ch.MaxCarryItems() {
		w.actToChar(ch, "$p: you can't carry that many items.", obj, nil)
		return false
	}
	// C can_take_obj (src/act.item.c:162-166) reads GET_OBJ_WEIGHT(obj), which
	// includes the object's contents (handler.c:951-955 folds them).
	if ch.CarriedWeight()+obj.GetTotalWeight() > ch.MaxCarryWeight() {
		w.actToChar(ch, "$p: you can't carry that much weight.", obj, nil)
		return false
	}
	// CAN_WEAR(obj, ITEM_WEAR_TAKE): WearFlags stores bitmasks, not one
	// flag value per array element. C reads the object's own flags; the
	// synthetic money pile carries ITEM_WEAR_TAKE through the instance
	// override create_money sets (src/handler.c:1484-1486).
	hasTake := false
	for _, wf := range obj.GetWearFlags() {
		if wf&1 != 0 {
			hasTake = true
			break
		}
	}
	if !hasTake {
		w.actToChar(ch, "$p: you can't take that!", obj, nil)
		return false
	}
	return true
}

// getCheckMoney handles auto-conversion of money items on pickup
func (w *World) getCheckMoney(ch *Player, obj *ObjectInstance) {
	amount := obj.GetValue(0)
	if obj.GetTypeFlag() != ITEM_MONEY || amount <= 0 {
		return
	}
	// Consume-once: extraction and the credit must be one critical section.
	// getFromRoom picks the object out of a snapshot copy, so two concurrent
	// getters can both still hold the same pile; ExtractObject is idempotent
	// (it no-ops once Location is nowhere), so without this guard each getter
	// would be credited the full amount and one pile would be minted twice
	// (CWE-362/CWE-367).
	w.mu.Lock()
	if obj.Location.Kind == ObjNowhere {
		w.mu.Unlock()
		return
	}
	w.extractObjectLocked(obj)
	w.mu.Unlock()

	if amount > 1 {
		ch.SendMessage(fmt.Sprintf("There were %d coins.\r\n", amount))
	}
	ch.AddGold(amount)
}

// getOrigin says which game path asked for a get. It changes nothing in the
// get itself: the same gates, text and draws. It only lets the out-of-band
// lane tell the auto-loot tail from a typed get, so that what a player took
// by hand is never reported as auto-loot (DoGetAutoLoot).
type getOrigin uint8

const (
	getTyped    getOrigin = iota // the get command, and every other caller of DoGet
	getAutoLoot                  // damage()'s auto-loot tail
)

// performGetFromContainer gets an item from a container
func (w *World) performGetFromContainer(ch *Player, obj, cont *ObjectInstance, mode int) {
	w.performGetFromContainerOrigin(ch, obj, cont, mode, getTyped)
}

func (w *World) performGetFromContainerOrigin(ch *Player, obj, cont *ObjectInstance, mode int, origin getOrigin) {
	if mode == findObjInv || w.canTakeObj(ch, obj) {
		if ch.Inventory.GetItemCount() >= ch.MaxCarryItems() {
			w.actToChar(ch, "$p: you can't hold any more items.", obj, nil)
			return
		}
		// Ensure Location is set so MoveObject's detach can find the container
		obj.Location = LocContainer(cont.ID)
		if err := w.MoveObjectToPlayerInventory(obj, ch); err != nil {
			w.actToChar(ch, "You can't carry that much.\n", nil, nil)
			// Rollback: move back into container (MoveObject handles re-attach)
			if rbErr := w.MoveObjectToContainer(obj, cont); rbErr != nil {
				slog.Error("rollback after failed get: container restore failed", "player", ch.Name, "obj_vnum", obj.VNum, "error", rbErr)
			}
			return
		}
		w.actToChar(ch, "You get $p from $P.", obj, cont)
		w.actToRoom(ch, "$n gets $p from $P.", obj, cont, true)
		// Out of band after the player's own line, for the auto-loot tail
		// only. Money is wealth, and is never reported (out_of_band_everyday.go).
		if origin == getAutoLoot && obj.GetTypeFlag() != ITEM_MONEY {
			w.itemAutoLooted(ch, obj)
		}
		w.getCheckMoney(ch, obj)
		w.fireOnGet(ch, obj)
	}
}

// fireOnGet runs the room's onget trigger after a successful get, mirroring C
// perform_get_from_room/perform_get_from_container (act.item.c:211,283):
// run_script(ch, ch, obj, room, "onget", LT_ROOM) when the room carries the
// RS_ONGET flag (1<<4).
func (w *World) fireOnGet(ch *Player, obj *ObjectInstance) {
	w.RunRoomObjTriggerScript(ch, obj, rsOnGet, "onget")
}

// fireOnDrop runs the room's ondrop trigger after a successful drop, mirroring
// C perform_drop (act.item.c:505-506): run_script(..., "ondrop", LT_ROOM) when
// the room carries RS_ONDROP (1<<3), on the drop path only (junk and donate
// never reach it).
func (w *World) fireOnDrop(ch *Player, obj *ObjectInstance) {
	w.RunRoomObjTriggerScript(ch, obj, rsOnDrop, "ondrop")
}

// getFromContainer implements C get_from_container() for individual, all,
// and all.<keyword> object modes.
func (w *World) getFromContainer(ch *Player, cont *ObjectInstance, arg string, mode int, origin getOrigin) {
	if contIsClosed(cont) {
		w.actToChar(ch, "$p is closed.", cont, nil)
		return
	}

	dotmode := findAllDots(arg)
	if dotmode == findIndiv {
		if obj := objInListVis(ch, arg, cont.Contains); obj != nil {
			w.performGetFromContainerOrigin(ch, obj, cont, mode, origin)
			return
		}
		w.actToChar(ch, fmt.Sprintf("There doesn't seem to be %s %s in $p.", an(arg), arg), cont, nil)
		return
	}

	keyword := strings.TrimPrefix(arg, "all.")
	if dotmode == findAlldot && keyword == "" {
		ch.SendMessage("Get all of what?\r\n")
		return
	}

	items := append([]*ObjectInstance(nil), cont.Contains...)
	found := false
	for _, obj := range items {
		if !canSeeObject(ch, obj) || (dotmode == findAlldot && !isnameWithAbbrevs(keyword, obj.GetKeywords())) {
			continue
		}
		found = true
		w.performGetFromContainerOrigin(ch, obj, cont, mode, origin)
	}
	if found {
		return
	}
	if dotmode == findAll {
		w.actToChar(ch, "$p seems to be empty.", cont, nil)
	} else {
		w.actToChar(ch, fmt.Sprintf("You can't seem to find any %ss in $p.", keyword), cont, nil)
	}
}

// performGetFromRoom picks up an item from the room floor. quiet ports
// perform_get_from_room's third argument (src/act.item.c:269-283): a quiet
// pickup (do_palm's prob>percent, src/new_cmds.c:2122) suppresses the room
// "$n gets $p." act and instead trains SKILL_PALM, exactly as C does.
func (w *World) performGetFromRoom(ch *Player, obj *ObjectInstance, quiet bool) {
	// The room snapshot is stale: a concurrent getter may already have taken
	// this object. Re-moving an extracted object would resurrect it, and for a
	// money pile it would re-credit the amount (CWE-362/CWE-367).
	if obj.Location.Kind == ObjNowhere {
		return
	}
	if w.canTakeObj(ch, obj) {
		if err := w.MoveObjectToPlayerInventory(obj, ch); err != nil {
			w.actToChar(ch, "You can't carry that much.\n", nil, nil)
			// Put item back in room (MoveObject handles rollback internally)
			return
		}
		w.actToChar(ch, "You get $p.", obj, nil)
		if !quiet {
			w.actToRoom(ch, "$n gets $p.", obj, nil, true)
		}
		if quiet {
			improveSkill(ch, SkillPalm)
		}
		w.getCheckMoney(ch, obj)
		w.fireOnGet(ch, obj)
	}
}

func (w *World) getFromRoom(ch *Player, arg string, quiet bool) {
	// C get_from_room (act.item.c:297) rejects a mounted actor before any
	// lookup: a rider cannot reach objects on the floor.
	if ch.IsMounted() {
		ch.SendMessage("You can't reach it from your mount.\r\n")
		return
	}
	dotmode := findAllDots(arg)
	items := w.GetItemsInRoom(ch.GetRoom()) // snapshot copy under w.mu (VULN-019)
	if dotmode == findIndiv {
		if obj := objInListVis(ch, arg, items); obj != nil {
			w.performGetFromRoom(ch, obj, quiet)
			return
		}
		ch.SendMessage(fmt.Sprintf("You don't see %s %s here.\r\n", an(arg), arg))
		return
	}

	keyword := strings.TrimPrefix(arg, "all.")
	if dotmode == findAlldot && keyword == "" {
		ch.SendMessage("Get all of what?\r\n")
		return
	}
	found := false
	for _, obj := range items {
		if !canSeeObject(ch, obj) || (dotmode == findAlldot && !isnameWithAbbrevs(keyword, obj.GetKeywords())) {
			continue
		}
		found = true
		w.performGetFromRoom(ch, obj, quiet)
	}
	if found {
		return
	}
	if dotmode == findAll {
		ch.SendMessage("There doesn't seem to be anything here.\r\n")
	} else {
		ch.SendMessage(fmt.Sprintf("You don't see any %ss here.\r\n", keyword))
	}
}

// DoGet is the exported wrapper for doGet. Handles player get commands.
func (w *World) DoGet(ch *Player, arg string) {
	w.doGet(ch, nil, "get", arg)
}

// DoGetAutoLoot is the auto-loot tail of damage in C: the ordinary get
// command with "all corpse", run for the killer once the victim is dead. It
// is the same get as DoGet with that argument, down to the bytes and the
// draws. The origin only lets the out-of-band lane report what this path
// took (ItemAutoLooted) without reporting a get the player typed.
func (w *World) DoGetAutoLoot(ch *Player) {
	w.doGetOrigin(ch, nil, "get", "all corpse", getAutoLoot)
}

// DoGive is the exported wrapper for doGive. Handles player give commands.
func (w *World) DoGive(ch *Player, arg string) {
	w.doGive(ch, nil, "give", arg)
}

// DoDrop is the exported wrapper for doDrop. Handles player drop commands.
func (w *World) DoDrop(ch *Player, arg string) {
	w.doDrop(ch, nil, "drop", arg)
}

// doGet handles the get/take command
func (w *World) doGet(ch *Player, me *MobInstance, cmd, arg string) bool {
	return w.doGetOrigin(ch, me, cmd, arg, getTyped)
}

func (w *World) doGetOrigin(ch *Player, me *MobInstance, cmd, arg string, origin getOrigin) bool {
	// C do_get parses with two_arguments (interpreter.c), which drops fill
	// words ("get in pack" -> "get pack") and lowercases each argument.
	arg1, arg2 := twoArguments(arg)

	if ch.Inventory.GetItemCount() >= ch.MaxCarryItems() {
		ch.SendMessage("Your arms are already full!\r\n")
		return true
	}
	if arg1 == "" {
		ch.SendMessage("Get what?\r\n")
		return true
	}
	if arg2 == "" {
		w.getFromRoom(ch, arg1, false)
		return true
	}

	contDotmode := findAllDots(arg2)
	if contDotmode != findIndiv {
		keyword := strings.TrimPrefix(arg2, "all.")
		if contDotmode == findAlldot && keyword == "" {
			ch.SendMessage("Get from all of what?\r\n")
			return true
		}
		found := false
		containers := ch.Inventory.Snapshot()
		containers = append(containers, w.GetItemsInRoom(ch.GetRoom())...) // snapshot (VULN-019)
		for _, cont := range containers {
			if !canSeeObject(ch, cont) || (contDotmode == findAlldot && !isnameWithAbbrevs(keyword, cont.GetKeywords())) {
				continue
			}
			if cont.GetTypeFlag() != ITEM_CONTAINER {
				if contDotmode == findAlldot {
					found = true
					w.actToChar(ch, "$p is not a container.", cont, nil)
				}
				continue
			}
			found = true
			mode := findObjRoom
			if cont.Location.InInventoryOfPlayer(ch.Name) {
				mode = findObjInv
			}
			w.getFromContainer(ch, cont, arg1, mode, origin)
		}
		if !found {
			if contDotmode == findAll {
				ch.SendMessage("You can't seem to find any containers.\r\n")
			} else {
				ch.SendMessage(fmt.Sprintf("You can't seem to find any %ss here.\r\n", keyword))
			}
		}
		return true
	}

	cont, found := w.ResolveObjectInInventory(ch, arg2)
	mode := findObjInv
	if !found {
		cont, _ = w.ResolveObjectInRoom(ch, arg2)
		mode = findObjRoom
	}
	if cont == nil {
		ch.SendMessage(fmt.Sprintf("You don't have %s %s.\r\n", an(arg2), arg2))
		return true
	}
	if cont.GetTypeFlag() != ITEM_CONTAINER {
		w.actToChar(ch, "$p is not a container.", cont, nil)
		return true
	}
	w.getFromContainer(ch, cont, arg1, mode, origin)
	return true
}

// performDrop drops an item to the room floor
func (w *World) performDropNamed(ch *Player, obj *ObjectInstance, sname string) {
	if obj.HasExtraFlag(0, extraFlagNoDrop) && ch.GetLevel() < lvlImmort {
		w.actToChar(ch, fmt.Sprintf("You can't %s $p, it must be CURSED!", sname), obj, nil)
		return
	}
	// C perform_drop's SCMD_DROP arm is obj_to_room (act.item.c:504),
	// which prepends to the room's contents.
	if err := w.MoveObjectToRoomFront(obj, ch.GetRoomVNum()); err != nil {
		slog.Error("drop failed: MoveObjectToRoomFront", "player", ch.Name, "obj_vnum", obj.VNum, "error", err)
		w.actToChar(ch, "You can't drop that right now.\n", nil, nil)
		return
	}
	w.actToChar(ch, fmt.Sprintf("You %s $p.", sname), obj, nil)
	w.actToRoom(ch, fmt.Sprintf("$n %ss $p.", sname), obj, nil, true)
	w.fireOnDrop(ch, obj)
}

func (w *World) performDrop(ch *Player, obj *ObjectInstance) {
	w.performDropNamed(ch, obj, "drop")
}

func (w *World) performDropGold(ch *Player, amount int) {
	if amount <= 0 {
		ch.SendMessage("Heh heh heh.. we are jolly funny today, eh?\r\n")
		return
	}
	if !ch.SpendGold(amount) {
		ch.SendMessage("You don't have that many coins!\r\n")
		return
	}

	money := w.createMoneyObject(amount)
	// C perform_drop_gold's drop arm is obj_to_room (act.item.c:461).
	if err := w.MoveObjectToRoomFront(money, ch.GetRoomVNum()); err != nil {
		slog.Error("drop gold failed", "player", ch.Name, "amount", amount, "error", err)
		ch.AddGold(amount) // the deduction must not survive a failed drop
		ch.SendMessage("You can't drop that right now.\r\n")
		return
	}
	ch.SetWaitState(1)
	ch.SendMessage("You drop some gold.\r\n")
	w.actToRoom(ch, fmt.Sprintf("$n drops %s.", createMoneyDesc(amount)), nil, nil, false)
}

// doDrop handles the drop command
func (w *World) doDrop(ch *Player, me *MobInstance, cmd, arg string) bool {
	// C do_drop parses with one_argument (interpreter.c): leading fill words
	// dropped, argument lowercased.
	arg1, rest := oneArgument(arg)
	if arg1 == "" {
		ch.SendMessage("What do you want to drop?\r\n")
		return true
	}
	sname := "drop"

	if CIsNumber(arg1) {
		amount := atoi(arg1)
		arg2, _ := oneArgument(rest)
		if arg2 == "coin" || arg2 == "coins" {
			w.performDropGold(ch, amount)
		} else {
			ch.SendMessage("Sorry, you can't do that to more than one item at a time.\r\n")
		}
		return true
	}

	dotmode := findAllDots(arg1)

	if dotmode == findAll {
		if ch.Inventory.GetItemCount() == 0 {
			ch.SendMessage("You don't seem to be carrying anything.\r\n")
			return true
		}
		items := ch.Inventory.Snapshot()
		for _, obj := range items {
			w.performDropNamed(ch, obj, sname)
		}
		return true
	}

	if dotmode == findAlldot {
		keyword := arg1[4:]
		if keyword == "" {
			ch.SendMessage(fmt.Sprintf("What do you want to %s all of?\r\n", sname))
			return true
		}
		items := ch.Inventory.Snapshot()
		found := false
		for _, obj := range items {
			if canSeeObjectInList(ch, obj) && isnameWithAbbrevs(keyword, obj.GetKeywords()) {
				w.performDropNamed(ch, obj, sname)
				found = true
			}
		}
		if !found {
			ch.SendMessage(fmt.Sprintf("You don't seem to have any %ss.\r\n", keyword))
		}
		return true
	}

	// Individual drop
	obj := getObjInInvVis(ch, arg1)
	if obj == nil {
		ch.SendMessage(fmt.Sprintf("You don't seem to have %s %s.\r\n", an(arg1), arg1))
		return true
	}
	w.performDropNamed(ch, obj, sname)
	return true
}

// performGiveAny adapts a player giver's resolved target to performGive.
func (w *World) performGiveAny(ch *Player, vict CharTarget, obj *ObjectInstance) {
	if vict.Mob != nil {
		w.performGive(ch, vict.Mob, obj)
		return
	}
	w.performGive(ch, vict.Player, obj)
}

// performGive is perform_give (src/act.item.c:670-706): one body for any giver
// (a player, or a mobile through a switched descriptor or a special) and any
// recipient, in C's gate order. Giver-side lines are TO_CHAR acts, so a
// descriptorless mobile giver drops them, as in C.
func (w *World) performGive(giver, vict Actor, obj *ObjectInstance) {
	giverLevel := 0
	if l, ok := giver.(interface{ GetLevel() int }); ok {
		giverLevel = l.GetLevel()
	}
	victMob, victIsMob := vict.(*MobInstance)
	if victIsMob && !victMob.HasFlag("OKGIVE") && giverLevel < lvlImmort {
		Act(w, false, giver, vict, obj, nil, "$N doesn't seem to be interested in $p.", "", ToChar)
		return
	}
	if obj.HasExtraFlag(0, extraFlagNoDrop) && giverLevel < lvlImmort {
		Act(w, false, giver, nil, obj, nil, "You can't let go of $p!!  Yeech!", "", ToChar)
		return
	}
	switch v := vict.(type) {
	case *Player:
		// The hands-full gate is player-only in C (!IS_NPC(vict)).
		if v.Inventory.IsFull() {
			Act(w, false, giver, v, obj, nil, "$N seems to have $S hands full.", "", ToChar)
			return
		}
		// C perform_give weight gate: GET_OBJ_WEIGHT(obj) + IS_CARRYING_W(vict) >
		// CAN_CARRY_W(vict) (src/act.item.c:692-695; utils.h:448). The limit is
		// str_app[STRENGTH_APPLY_INDEX(vict)].carry_w (DP-1516 item 1).
		if obj.GetTotalWeight()+v.CarriedWeight() > v.MaxCarryWeight() {
			Act(w, false, giver, v, nil, nil, "$E can't carry that much weight.", "", ToChar)
			return
		}
		// C has no failure branch here: once the gates pass, obj_from_char and
		// obj_to_char are unconditional (src/act.item.c:695-696). The Go move
		// can still fail when the recipient's stored inventory capacity is
		// stale against the live MaxCarryWeight gate; send nothing (R4), log
		// it, and make sure the object ends with the giver.
		if err := w.MoveObjectToPlayerInventory(obj, v); err != nil {
			slog.Error("give move failed after gates passed", "giver", giver.GetName(), "victim", v.Name, "obj_vnum", obj.VNum, "error", err)
			if p, ok := giver.(*Player); ok {
				if rbErr := w.MoveObjectToPlayerInventory(obj, p); rbErr != nil {
					slog.Error("rollback after failed give: restore to giver failed", "player", p.Name, "obj_vnum", obj.VNum, "error", rbErr)
				}
			}
			return
		}
	case *MobInstance:
		if obj.GetTotalWeight()+mobCarriedWeight(v) > mobMaxCarryWeight(v) {
			Act(w, false, giver, v, nil, nil, "$E can't carry that much weight.", "", ToChar)
			return
		}
		if err := w.MoveObjectToMobInventoryFront(obj, v); err != nil {
			// Defensive guard only; C has no refusal message at this transfer step.
			slog.Error("give to mob failed", "giver", giver.GetName(), "mob_vnum", v.GetVNum(), "obj_vnum", obj.VNum, "error", err)
			return
		}
	default:
		return
	}

	Act(w, false, giver, vict, obj, nil, "You give $p to $N.", "", ToChar)
	Act(w, false, giver, vict, obj, nil, "$n gives you $p.", "", ToVict)
	Act(w, true, giver, vict, obj, nil, "$n gives $p to $N.", "", ToNotVict)

	if !victIsMob {
		return
	}
	// C perform_give (src/act.item.c:700-701): the mp_give mob reaction runs
	// after the give acts and before the ongive script.
	w.MpGiveObject(giver, victMob, obj)
	// C runs the mob's ongive behaviour only after the object has moved, with
	// the giver as ch (src/act.item.c:703-705).
	if ScriptEngine != nil && victMob.HasScript("ongive") {
		var ctx *ScriptContext
		switch g := giver.(type) {
		case *Player:
			ctx = victMob.CreateScriptContext(g, obj, "")
			ctx.World = NewWorldScriptableAdapter(w)
			ctx.RoomVNum = victMob.GetRoom()
		case *MobInstance:
			ctx = victMob.CreateScriptContext(nil, obj, "")
			ctx.ChRef = &scripting.CharRef{NPC: true, ID: g.GetID()}
			ctx.RoomVNum = g.GetRoom()
		default:
			return
		}
		if _, err := victMob.RunScript("ongive", ctx); err != nil {
			slog.Warn("ongive script error", "mob_vnum", victMob.GetVNum(), "error", err)
		}
	}
}

// giveFindVict finds the victim for a give command. C give_find_vict
// (src/act.item.c:709-728) resolves the target with get_char_room_vis
// (src/handler.c:1277-1300), which answers "me"/"self" with the giver
// itself, honours N.<name> ordinals and CAN_SEE, and scans the room's
// people list in arrival order with players and mobs together.
func (w *World) giveFindVict(ch *Player, arg string) (CharTarget, bool) {
	if arg == "" {
		ch.SendMessage("To who?\r\n")
		return CharTarget{}, false
	}
	vict, ok := w.ResolveCharInRoom(ch, arg)
	if !ok {
		ch.SendMessage(NoPersonHere)
		return CharTarget{}, false
	}
	if vict.Player == ch {
		ch.SendMessage("What's the point of that?\r\n")
		return CharTarget{}, false
	}
	return vict, true
}

func (w *World) performGiveGold(ch *Player, vict *Player, amount int) {
	if amount <= 0 {
		ch.SendMessage("Heh heh heh ... we are jolly funny today, eh?\r\n")
		return
	}

	// Transfer atomically (SpendGold/AddGold), then report: concurrent gives
	// against one balance were a double-spend (VULN-020), and the historical
	// dual-lock attempt deadlocked against the locking accessors.
	if ch.GetLevel() < lvlGod {
		if !ch.SpendGold(amount) {
			ch.SendMessage("You don't have that many coins!\r\n")
			return
		}
	}
	vict.AddGold(amount)

	ch.SendMessage("Okay.\r\n")
	// C sprintf()s the amount/money_desc into the string before act(); the act
	// helpers only substitute $n/$N, so pre-format here.
	actToVictim(ch, vict, fmt.Sprintf("$n gives you %d gold coins.", amount), nil, nil)
	w.actToRoomExclude(ch, vict, fmt.Sprintf("$n gives %s to $N.", createMoneyDesc(amount)), nil, vict, true)
}

// doGiveCoins handles the coin form of give, including mob bribes.
func (w *World) doGiveCoins(ch *Player, victName string, amount int) bool {
	vict, found := w.giveFindVict(ch, victName)
	if !found {
		return true
	}
	if mob := vict.Mob; mob != nil {
		// C perform_give_gold (src/act.item.c:738-754): the amount
		// and purse checks come before the bribe, and a god's purse is
		// never checked or charged.
		if amount <= 0 {
			ch.SendMessage("Heh heh heh ... we are jolly funny today, eh?\r\n")
			return true
		}
		if ch.GetLevel() < lvlGod && !ch.SpendGold(amount) {
			ch.SendMessage("You don't have that many coins!\r\n")
			return true
		}
		ch.SendMessage("Okay.\r\n")
		Act(w, true, ch, mob, nil, nil, fmt.Sprintf("$n gives %s to $N.", createMoneyDesc(amount)), "", ToNotVict)
		w.MpGive(mob, ch, amount)
		if ScriptEngine != nil && mob.HasScript("bribe") {
			ctx := mob.CreateScriptContext(ch, nil, fmt.Sprintf("%d", amount))
			ctx.World = NewWorldScriptableAdapter(w)
			ctx.RoomVNum = mob.GetRoom()
			if _, err := mob.RunScript("bribe", ctx); err != nil {
				slog.Warn("bribe script error", "mob_vnum", mob.GetVNum(), "error", err)
			}
		}
		return true
	}
	w.performGiveGold(ch, vict.Player, amount)
	return true
}

// doGive handles the give command
func (w *World) doGive(ch *Player, me *MobInstance, cmd, arg string) bool {
	// C do_give parses each token with one_argument (interpreter.c): leading
	// fill words dropped, tokens lowercased.
	arg1, rest := oneArgument(arg)
	if arg1 == "" {
		ch.SendMessage("Give what to who?\r\n")
		return true
	}

	// Check if first arg is a number (gold)
	if CIsNumber(arg1) {
		amount := atoi(arg1)
		arg2, rest2 := oneArgument(rest)
		if arg2 == "coins" || arg2 == "coin" {
			victName, _ := oneArgument(rest2)
			return w.doGiveCoins(ch, victName, amount)
		}
		// Just a number wasn't coins
		ch.SendMessage("You can't give more than one item at a time.\r\n")
		return true
	}

	// Give object — vict name is the next token after the object name.
	// C do_give resolves one victim through give_find_vict and then runs the
	// dotmode logic for it whatever it is (src/act.item.c:798-830); the mob
	// and player bodies share the same perform_give.
	victName, _ := oneArgument(rest)

	vict, found := w.giveFindVict(ch, victName)
	if !found {
		return true
	}

	dotmode := findAllDots(arg1)

	if dotmode == findIndiv {
		obj := getObjInInvVis(ch, arg1)
		if obj == nil {
			ch.SendMessage(fmt.Sprintf("You don't seem to have %s %s.\r\n", an(arg1), arg1))
			return true
		}
		w.performGiveAny(ch, vict, obj)
	} else {
		// C checks the empty-keyword ("give all.") case before the
		// empty-inventory case (act.item.c:814-819).
		keyword := strings.TrimPrefix(arg1, "all.")
		if dotmode == findAlldot && keyword == "" {
			ch.SendMessage("All of what?\r\n")
			return true
		}
		if ch.Inventory.GetItemCount() == 0 {
			ch.SendMessage("You don't seem to be holding anything.\r\n")
			return true
		}
		items := ch.Inventory.Snapshot()
		for _, obj := range items {
			// CAN_SEE_OBJ(ch, obj) — act.item.c:824. The C give-all loop skips
			// items the giver can't see; it has no extra-flags bit check.
			if !canSeeObject(ch, obj) {
				continue
			}
			if dotmode == findAll || isnameWithAbbrevs(keyword, obj.GetKeywords()) {
				w.performGiveAny(ch, vict, obj)
			}
		}
	}
	return true
}
