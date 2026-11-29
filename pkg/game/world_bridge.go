package game

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/engine"

	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/scripting"
	"github.com/zax0rz/darkpawns/pkg/spells"
)

// This file is the game's side of the Lua bridge (pkg/scripting/bridge.go):
// every method answers a C table function or binding from the live world,
// through the port's own game functions.

var _ scripting.Bridge = (*WorldScriptableAdapter)(nil)

func (a *WorldScriptableAdapter) resolveChar(ref scripting.CharRef) (Actor, *Player, *MobInstance) {
	if ref.NPC {
		a.world.mu.RLock()
		m := a.world.mobileObjectOwnerLocked(ref.ID)
		a.world.mu.RUnlock()
		if m == nil {
			return nil, nil, nil
		}
		return m, nil, m
	}
	p := a.world.GetPlayerByID(ref.ID)
	if p == nil {
		return nil, nil, nil
	}
	return p, p, nil
}

func (a *WorldScriptableAdapter) resolveObj(ref scripting.ObjRef) *ObjectInstance {
	a.world.mu.RLock()
	defer a.world.mu.RUnlock()
	return a.world.objectInstances[ref.ID]
}

func objRefs(objs []*ObjectInstance) []scripting.ObjRef {
	refs := make([]scripting.ObjRef, 0, len(objs))
	for _, o := range objs {
		if o != nil {
			refs = append(refs, scripting.ObjRef{ID: o.ID})
		}
	}
	return refs
}

// charRefFor names a live Player or MobInstance for the bridge.
func charRefFor(c any) *scripting.CharRef {
	switch v := c.(type) {
	case *Player:
		if v != nil {
			return &scripting.CharRef{ID: v.ID}
		}
	case *MobInstance:
		if v != nil {
			return &scripting.CharRef{NPC: true, ID: v.GetID()}
		}
	}
	return nil
}

// masterRef retains an already selected master; names are display fields only.
func (a *WorldScriptableAdapter) masterRef(self Actor, following string) *scripting.CharRef {
	body, ok := self.(combat.Combatant)
	if !ok {
		return nil
	}
	master := a.world.combatFollowingBody(body)
	if master == nil || master == body {
		return nil
	}
	return charRefFor(master)
}

// CharFields is char_to_table's view of a character (scripts.c:1823-1891).
func (a *WorldScriptableAdapter) CharFields(ref scripting.CharRef) (scripting.CharFields, bool) {
	_, p, m := a.resolveChar(ref)
	switch {
	case p != nil:
		f := scripting.CharFields{
			Name:  p.GetName(),
			Alias: charKeywords(p),
			Align: p.GetAlignment(),
			Gold:  p.GetGold(),
			Level: p.GetLevel(),
			HP:    p.GetHP(),
			MaxHP: p.GetMaxHP(),
			Pos:   p.GetPosition(),
			Evil:  p.GetAlignment() <= -350,
			IDNum: p.ID,
			Exp:   p.GetExp(),
			Bank:  p.GetBankGold(),
			Mana:  p.GetMana(),
			Move:  p.GetMove(),
			Cha:   p.GetCha(),
		}
		p.mu.RLock()
		f.Jail = p.JailTimer
		f.Tattoo = p.Tattoo
		p.mu.RUnlock()
		if p.Inventory != nil {
			f.Carry = objRefs(p.Inventory.FindItems(""))
		}
		if p.Equipment != nil {
			for slot := SlotLight; slot < SlotMax; slot++ {
				if item, ok := p.Equipment.GetItemInSlot(slot); ok && item != nil {
					f.Worn = append(f.Worn, scripting.ObjRef{ID: item.ID})
				}
			}
		}
		f.Master = a.masterRef(p, p.GetFollowing())
		f.Followers = a.world.NumFollowers(p.GetName())
		return f, true
	case m != nil:
		f := scripting.CharFields{
			Name:  m.GetName(),
			Alias: charKeywords(m),
			Align: m.GetAlignment(),
			Gold:  m.GetGold(),
			Level: m.GetLevel(),
			HP:    m.GetHP(),
			MaxHP: m.GetMaxHP(),
			Pos:   m.GetPosition(),
			Evil:  m.GetAlignment() <= -350,
			NPC:   true,
			VNum:  m.GetVNum(),
			Timer: m.GetMobWait(), // GET_MOB_WAIT (scripts.c:1887)
		}
		m.mu.RLock()
		f.Carry = objRefs(m.Inventory)
		for where := range NumWears {
			if item := m.Equipment[where]; item != nil {
				f.Worn = append(f.Worn, scripting.ObjRef{ID: item.ID})
			}
		}
		m.mu.RUnlock()
		f.Master = a.masterRef(m, m.GetFollowing())
		return f, true
	}
	return scripting.CharFields{}, false
}

// ObjFields is obj_to_table's view of an object (scripts.c:1894-1925).
func (a *WorldScriptableAdapter) ObjFields(ref scripting.ObjRef) (scripting.ObjFields, bool) {
	o := a.resolveObj(ref)
	if o == nil {
		return scripting.ObjFields{}, false
	}
	f := scripting.ObjFields{
		Name:     o.GetShortDesc(),
		Alias:    o.GetKeywords(),
		VNum:     o.GetVNum(),
		Cost:     o.GetCost(),
		Type:     o.GetTypeFlag(),
		Weight:   o.GetWeight(),
		Timer:    o.GetTimer(),
		Contents: objRefs(o.Contains),
	}
	if o.Prototype != nil {
		f.PercLoad = int(o.Prototype.LoadPercent)
	}
	for i := range 4 {
		f.Val[i] = o.GetValue(i)
	}
	return f, true
}

// RoomFields is room_to_table's view of a room (scripts.c:1928-1972). People
// are in C's people-list order: most recent arrival first.
func (a *WorldScriptableAdapter) RoomFields(vnum int) (scripting.RoomFields, bool) {
	room := a.world.GetRoomInWorld(vnum)
	if room == nil {
		return scripting.RoomFields{}, false
	}
	f := scripting.RoomFields{VNum: room.VNum, Sect: room.Sector}
	for dir := range f.Exits {
		f.Exits[dir] = -1
		if exit, ok := room.Exits[dirKeys[dir]]; ok {
			f.Exits[dir] = exit.ToRoom
		}
	}
	for _, person := range a.world.COrderedRoomPeople(vnum) {
		if ref := charRefFor(person); ref != nil {
			f.People = append(f.People, *ref)
		}
	}
	f.Objs = objRefs(a.world.GetItemsInRoom(vnum))
	return f, true
}

// ApplyChar is table_to_char (scripts.c:1975-2052).
func (a *WorldScriptableAdapter) ApplyChar(ref scripting.CharRef, w scripting.CharWrite) {
	_, p, m := a.resolveChar(ref)
	switch {
	case p != nil:
		// If the character died during the script, keep what death left.
		if p.GetFlags()&(1<<uint(plrExtractBit)) != 0 || p.IsDying() {
			return
		}
		p.SetAlignment(w.Align)
		p.SetGold(w.Gold)
		p.SetLevel(w.Level)
		p.SetHP(w.HP)
		p.SetPosition(w.Pos)
		p.SetBankGold(w.Bank)
		p.SetExp(w.Exp)
		p.SetMana(w.Mana)
		p.SetMove(w.Move)
		p.mu.Lock()
		p.JailTimer = w.Jail
		p.Tattoo = w.Tattoo
		p.mu.Unlock()
		p.AffectTotal() // scripts.c:1302, lua_save_char
	case m != nil:
		// table_to_char returns before writing any field on an extracted body
		// (scripts.c:1985), even though the body remains resolvable until the
		// heartbeat's extract_pending_chars pass.
		if !m.IsAlive() || m.HasMobFlag(MobFlagExtract) {
			return
		}
		m.SetAlignment(w.Align)
		m.SetGold(w.Gold)
		m.SetLevel(w.Level)
		m.SetHealth(w.HP)
		m.SetPosition(w.Pos)
		m.SetMobWait(w.Timer) // GET_MOB_WAIT (scripts.c:2015-2018), raw counter
		m.AffectTotal()
	}
}

// ApplyObj is table_to_obj (scripts.c:2054-2094).
func (a *WorldScriptableAdapter) ApplyObj(ref scripting.ObjRef, w scripting.ObjWrite) {
	o := a.resolveObj(ref)
	if o == nil {
		return
	}
	// C strcpy's into obj->short_description; the port keeps it per instance.
	o.Runtime.ShortDescOverride = w.Name
	cost, weight := w.Cost, w.Weight
	o.CostOverride = &cost
	o.WeightOverride = &weight
	values := w.Val
	o.ValuesOverride = &values
	o.SetTimer(w.Timer)
}

// CharRoom is ch->in_room as a vnum.
func (a *WorldScriptableAdapter) CharRoom(ref scripting.CharRef) (int, bool) {
	actor, _, _ := a.resolveChar(ref)
	if actor == nil {
		return 0, false
	}
	room := actor.GetRoom()
	return room, room >= 0
}

// InRoomAboveZero is run_script's "ch->in_room > 0": a room whose real
// number is above 0, the lowest-numbered room being real number 0.
func (a *WorldScriptableAdapter) InRoomAboveZero(ref scripting.CharRef) bool {
	room, ok := a.CharRoom(ref)
	if !ok {
		return false
	}
	return a.world.RoomRNum(room) > 0
}

func (a *WorldScriptableAdapter) actorFor(ref *scripting.CharRef) Actor {
	if ref == nil {
		return nil
	}
	actor, _, _ := a.resolveChar(*ref)
	return actor
}

// Act is act() with the script's actors (scripts.c:80-120).
func (a *WorldScriptableAdapter) Act(txt string, hideInvisible bool, me *scripting.CharRef, obj *scripting.ObjRef, vict *scripting.CharRef, where int) {
	var object *ObjectInstance
	if obj != nil {
		object = a.resolveObj(*obj)
	}
	Act(a.world, hideInvisible, a.actorFor(me), a.actorFor(vict), object, nil, txt, "", luaActType(where))
}

// luaActType maps the TO_* values scripts pass (globals.lua: TO_ROOM 1,
// TO_VICT 2, TO_NOTVICT 3, TO_CHAR 4, TO_SLEEP 128) to the port's act types.
func luaActType(where int) int {
	actType := 0
	switch where &^ 128 {
	case 1:
		actType = ToRoom
	case 2:
		actType = ToVict
	case 3:
		actType = ToNotVict
	case 4:
		actType = ToChar
	}
	if where&128 != 0 {
		actType |= ToSleep
	}
	return actType
}

func (a *WorldScriptableAdapter) mobFor(ref scripting.CharRef) *MobInstance {
	_, _, m := a.resolveChar(ref)
	return m
}

// Say is lua_say's do_say(me, text).
func (a *WorldScriptableAdapter) Say(me scripting.CharRef, text string) {
	if m := a.mobFor(me); m != nil {
		a.world.NPCCommandDirect(m, "say", text)
	}
}

// Emote is lua_emote's do_echo(me, text, SCMD_EMOTE).
func (a *WorldScriptableAdapter) Emote(me scripting.CharRef, text string) {
	if m := a.mobFor(me); m != nil {
		a.world.NPCCommandDirect(m, "emote", text, npcACMDSubcmdEmote)
	}
}

// Tell is lua_tell's do_tell(me, " name message").
func (a *WorldScriptableAdapter) Tell(me scripting.CharRef, argument string) {
	if m := a.mobFor(me); m != nil {
		a.world.NPCCommandDirect(m, "tell", argument)
	}
}

// Command is lua_action's command_interpreter(ch, line).
func (a *WorldScriptableAdapter) Command(ref scripting.CharRef, line string) {
	_, p, m := a.resolveChar(ref)
	switch {
	case m != nil:
		a.world.NPCCommand(m, line)
	case p != nil:
		if a.world.CommandExecFunc != nil {
			a.world.CommandExecFunc(p, line)
		}
	}
}

// CharIsHunting is HUNTING(ch) != NULL.
func (a *WorldScriptableAdapter) CharIsHunting(ref scripting.CharRef) bool {
	if m := a.mobFor(ref); m != nil {
		return m.IsHunting()
	}
	return false
}

// ExtractObj is extract_obj.
func (a *WorldScriptableAdapter) ExtractObj(ref scripting.ObjRef) {
	if o := a.resolveObj(ref); o != nil {
		a.world.ExtractObject(o, -1)
	}
}

// LoadObjToChar is read_object + obj_to_char (prepends, no carry limits).
func (a *WorldScriptableAdapter) LoadObjToChar(vnum int, to scripting.CharRef) (scripting.ObjRef, bool) {
	_, p, m := a.resolveChar(to)
	if p == nil && m == nil {
		return scripting.ObjRef{}, false
	}
	obj, err := a.world.SpawnObject(vnum, -1)
	if err != nil {
		return scripting.ObjRef{}, false
	}
	if p != nil {
		err = a.world.PlaceWizardLoadedObjectInInventory(obj, p)
	} else {
		err = a.world.MoveObjectToMobInventoryFront(obj, m)
	}
	if err != nil {
		slog.Error("lua oload to char failed", "vnum", vnum, "error", err)
		a.world.ExtractObject(obj, -1)
		return scripting.ObjRef{}, false
	}
	return scripting.ObjRef{ID: obj.ID}, true
}

// LoadObjToRoom is read_object + obj_to_room.
func (a *WorldScriptableAdapter) LoadObjToRoom(vnum int, roomVNum int) (scripting.ObjRef, bool) {
	obj, err := a.world.SpawnObject(vnum, -1)
	if err != nil {
		return scripting.ObjRef{}, false
	}
	if err := a.world.MoveObjectToRoomFront(obj, roomVNum); err != nil {
		slog.Error("lua oload to room failed", "vnum", vnum, "room", roomVNum, "error", err)
		a.world.ExtractObject(obj, -1)
		return scripting.ObjRef{}, false
	}
	return scripting.ObjRef{ID: obj.ID}, true
}

// SetSkill mirrors SET_SKILL and affect_total (src/scripts.c:1379).
func (a *WorldScriptableAdapter) SetSkill(ref scripting.CharRef, skill, level int) {
	_, p, m := a.resolveChar(ref)
	if p != nil {
		if name := SkillStorageName(skill); name != "" {
			p.SetSkill(name, level)
		}
		p.AffectTotal()
	} else if m != nil {
		a.world.SetDummyMobSkill(skill, level)
		m.AffectTotal()
	}
}

// Teleport is lua_tport's char_from_room, char_to_room and look_at_room.
func (a *WorldScriptableAdapter) Teleport(ref scripting.CharRef, roomVNum int) bool {
	if a.world.GetRoomInWorld(roomVNum) == nil {
		return false
	}
	_, p, m := a.resolveChar(ref)
	switch {
	case p != nil:
		if err := a.world.PlayerTransfer(p, roomVNum); err != nil {
			return false
		}
		a.world.lookAtRoom(p, false) // look_at_room(vict, 0)
	case m != nil:
		if err := a.world.MobTransfer(m, roomVNum); err != nil {
			return false
		}
	default:
		return false
	}
	return true
}

// RawKill is lua_raw_kill (scripts.c:1225-1258).
func (a *WorldScriptableAdapter) RawKill(vict scripting.CharRef, killer *scripting.CharRef, attackType int) {
	victim, p, m := a.resolveChar(vict)
	if victim == nil {
		return
	}
	// C-ERRATA E-001: scripts.c declares raw_kill with three parameters
	// (src/scripts.c:1231) but the real function takes two — victim and
	// attack type (src/fight.c:534) — so C reads the killer pointer as the
	// attack type: 0 with no killer, an unmatched pointer value otherwise.
	// Both land on make_corpse's default plain corpse (src/fight.c:369-370)
	// and neither is SPELL_DISINTEGRATE in make_dust (src/fight.c:470), so
	// every Lua raw_kill death leaves the plain corpse. Pass the 0 C
	// effectively gets; it produces the same result in both branches. The
	// script's own type argument is still read and validated by the binding
	// (src/scripts.c:1244; bridgeRawKill), so a bad argument logs the same.
	const cAttackType = 0
	if p != nil {
		// src/scripts.c:1246-1252: C logs a PC victim at BRF/LVL_IMMORT/file
		// FALSE before raw_kill, naming the killer and the victim's room when
		// the script passed one. NPC victims log nothing.
		roomName := ""
		if room := a.world.GetRoomInWorld(p.GetRoom()); room != nil {
			roomName = room.Name
		}
		killerName := ""
		var killerBody combat.Combatant
		if killer != nil {
			if k := a.actorFor(killer); k != nil {
				killerName = k.GetName()
				killerBody, _ = k.(combat.Combatant)
			}
		}
		if killerName != "" {
			MudLog(fmt.Sprintf("%s killed by %s at %s.", p.GetName(), killerName, roomName), MudlogBrief, lvlImmort, false)
		} else {
			MudLog(fmt.Sprintf("%s killed at %s.", p.GetName(), roomName), MudlogBrief, lvlImmort, false)
		}
		a.world.rawKillCombatant(p, cAttackType, killerBody)
		return
	}
	a.world.RawKillCombatant(m, cAttackType)
}

// Log is mudlog for a script.
func (a *WorldScriptableAdapter) Log(msg string) {
	MudLog(msg, MudlogBrief, lvlImmort, false)
}

// MudLog is the script-level producer's file-TRUE sink: mudlog(msg, typ, level,
// TRUE). C's run_script and open_lua_file producers (src/scripts.c:1694, 1765,
// 1779, 1800) write the file as well as broadcasting, and the Bridge's Log is
// fixed at BRF/LVL_IMMORT/file FALSE.
//
// It is a stateless one-line forward to the package producer, mirroring
// (*World).MudLog in logging.go and the assertion pattern in
// pkg/spells/affect_spells.go:3516-3521. Adding this method changes no
// existing signature and adds nothing to the scripting Bridge interface, so no
// other Bridge implementation moves.
func (a *WorldScriptableAdapter) MudLog(msg string, typ, level int, toFile bool) {
	MudLog(msg, typ, level, toFile)
}

// IsShopKeeper reports whether a mob VNum is a shop keeper's. C's
// lua_item_check scans the shop table for SHOP_KEEPER(shop_nr) == me->nr
// (src/scripts.c:734-736) and logs "Unable to determine shop" when no shop
// matches; the port's ShopBuysType bool cannot separate that from a shop that
// does not buy the type, so the engine asks this instead. It is another
// stateless forward, reached by inline assertion like MudLog above.
func (a *WorldScriptableAdapter) IsShopKeeper(vnum int) bool {
	_, ok := a.world.GetShopByKeeper(vnum)
	return ok
}

// CanSee is CAN_SEE(me, vict).
func (a *WorldScriptableAdapter) CanSee(me, vict scripting.CharRef) bool {
	observer, subject := a.actorFor(&me), a.actorFor(&vict)
	if observer == nil || subject == nil {
		return false
	}
	return canSee(observer, subject)
}

// InWorldMob is lua_inworld("mob", vnum): C keeps the last match in
// character_list, and read_mobile pushes each new mobile on the front, so
// the oldest instance wins. Mobile IDs are allocated in spawn order.
func (a *WorldScriptableAdapter) InWorldMob(vnum int) (scripting.CharRef, bool) {
	var oldest *MobInstance
	for _, m := range a.world.GetAllMobs() {
		if m.GetVNum() == vnum && (oldest == nil || m.GetID() < oldest.GetID()) {
			oldest = m
		}
	}
	if oldest == nil {
		return scripting.CharRef{}, false
	}
	return *charRefFor(oldest), true
}

// InWorldChar is lua_inworld("char", name): strcmp on GET_NAME, a player's
// name or a mobile's short description. The oldest mobile wins among
// mobiles, as in InWorldMob; players have no creation order the port
// shares with mobiles, so an exact mobile match is preferred to a player,
// which only matters when a mobile's short description is a player's name.
func (a *WorldScriptableAdapter) InWorldChar(name string) (scripting.CharRef, bool) {
	var oldest *MobInstance
	for _, m := range a.world.GetAllMobs() {
		if m.GetName() == name && (oldest == nil || m.GetID() < oldest.GetID()) {
			oldest = m
		}
	}
	if oldest != nil {
		return *charRefFor(oldest), true
	}
	for _, p := range a.world.GetAllPlayers() {
		if p.GetName() == name {
			return *charRefFor(p), true
		}
	}
	return scripting.CharRef{}, false
}

// AffFlagged is AFF_FLAGGED(ch, bit).
func (a *WorldScriptableAdapter) AffFlagged(ref scripting.CharRef, bit int) bool {
	switch _, p, m := a.resolveChar(ref); {
	case p != nil:
		return p.IsAffected(bit)
	case m != nil:
		return bit >= 0 && bit < 64 && m.IsAffected(bit)
	}
	return false
}

// SetAffFlag is SET_BIT_AR / REMOVE_BIT_AR on AFF_FLAGS(ch).
func (a *WorldScriptableAdapter) SetAffFlag(ref scripting.CharRef, bit int, on bool) {
	if bit < 0 || bit >= 64 {
		return
	}
	switch _, p, m := a.resolveChar(ref); {
	case p != nil:
		p.SetAffect(bit, on)
	case m != nil && on:
		m.SetAffected(bit)
	case m != nil:
		m.RemoveAffected(bit)
	}
}

// ActFlagged reads char_specials.saved.act: MOB_FLAGS for a mobile and
// PLR_FLAGS for a player are the same field.
func (a *WorldScriptableAdapter) ActFlagged(ref scripting.CharRef, bit int) bool {
	if bit < 0 || bit >= 64 {
		return false
	}
	switch _, p, m := a.resolveChar(ref); {
	case p != nil:
		return p.GetFlags()&(1<<uint(bit)) != 0
	case m != nil:
		return m.HasMobFlag(bit)
	}
	return false
}

// SetActFlag sets or clears a bit of the shared act field.
func (a *WorldScriptableAdapter) SetActFlag(ref scripting.CharRef, bit int, on bool) {
	if bit < 0 || bit >= 64 {
		return
	}
	switch _, p, m := a.resolveChar(ref); {
	case p != nil:
		p.SetPlrFlag(bit, on)
	case m != nil && on:
		m.SetMobFlag(bit)
	case m != nil:
		m.ClearMobFlag(bit)
	}
}

// ObjFlagged is OBJ_FLAGGED(obj, bit): bit indexes the extra-flag array.
func (a *WorldScriptableAdapter) ObjFlagged(ref scripting.ObjRef, bit int) bool {
	obj := a.resolveObj(ref)
	return obj != nil && bit >= 0 && obj.HasExtraFlag(bit/32, bit%32)
}

// SetObjExtra is SET_BIT_AR / REMOVE_BIT_AR on GET_OBJ_EXTRA(obj).
func (a *WorldScriptableAdapter) SetObjExtra(ref scripting.ObjRef, bit int, on bool) {
	obj := a.resolveObj(ref)
	if obj == nil || bit < 0 {
		return
	}
	if on {
		obj.SetExtraFlag(bit/32, bit%32)
	} else {
		obj.RemoveExtraFlag(bit/32, bit%32)
	}
}

// RoomExitInfo is dir_option[dir]->exit_info.
func (a *WorldScriptableAdapter) RoomExitInfo(room scripting.RoomRef, dir int) (int, bool) {
	r := a.world.GetRoomInWorld(room.VNum)
	if r == nil || dir < 0 || dir >= len(dirKeys) {
		return 0, false
	}
	exit, ok := r.Exits[dirKeys[dir]]
	return exit.ExitInfo, ok
}

// SetRoomExitInfo replaces dir_option[dir]->exit_info.
func (a *WorldScriptableAdapter) SetRoomExitInfo(room scripting.RoomRef, dir int, info int) bool {
	if dir < 0 || dir >= len(dirKeys) {
		return false
	}
	return a.world.SetExitInfo(room.VNum, dirKeys[dir], info)
}

// SetRoomSector is table_to_room's sector_type write.
func (a *WorldScriptableAdapter) SetRoomSector(room scripting.RoomRef, sect int) {
	a.world.mutateRoom(room.VNum, func(r *parser.Room) bool {
		r.Sector = sect
		return true
	})
}

// cIsCorpse is IS_CORPSE (utils.h:490-491).
func cIsCorpse(o *ObjectInstance) bool {
	return o.GetTypeFlag() == ITEM_CONTAINER && o.GetValue(3) == 1
}

// objInListVis is get_obj_in_list_vis (handler.c): the number-th object in
// list, in list order, whose keywords the name abbreviates and that the
// viewer can see (a light always counts).
func objInListVis(viewer Actor, name string, list []*ObjectInstance) *ObjectInstance {
	arg := strings.TrimSpace(name)
	number := GetNumber(&arg)
	if number <= 0 || arg == "" {
		return nil
	}
	found := 0
	for _, obj := range list {
		if !isnameWithAbbrevs(arg, obj.GetKeywords()) {
			continue
		}
		if !canSeeObjectInList(viewer, obj) {
			continue
		}
		found++
		if found == number {
			return obj
		}
	}
	return nil
}

// canSeeObjectInList is get_obj_in_list_vis's object visibility gate
// (handler.c:1339-1340): CAN_SEE_OBJ or ITEM_LIGHT. The light exception is
// local to this list lookup; bulk command loops that use CAN_SEE_OBJ call
// canSeeObject directly.
func canSeeObjectInList(viewer Actor, obj *ObjectInstance) bool {
	return obj != nil && (canSeeObject(viewer, obj) || obj.GetTypeFlag() == ITEM_LIGHT)
}

// carriedList and wornBySlot are ch->carrying and GET_EQ(ch, 0..NUM_WEARS-1)
// in C's order.
func (a *WorldScriptableAdapter) carriedList(ref scripting.CharRef) []*ObjectInstance {
	var out []*ObjectInstance
	f, ok := a.CharFields(ref)
	if !ok {
		return nil
	}
	for _, r := range f.Carry {
		if o := a.resolveObj(r); o != nil {
			out = append(out, o)
		}
	}
	return out
}

func (a *WorldScriptableAdapter) wornBySlot(ref scripting.CharRef) []*ObjectInstance {
	var out []*ObjectInstance
	f, ok := a.CharFields(ref)
	if !ok {
		return nil
	}
	for _, r := range f.Worn {
		if o := a.resolveObj(r); o != nil {
			out = append(out, o)
		}
	}
	return out
}

// LoadMob is lua_mload's read_mobile + char_to_room.
func (a *WorldScriptableAdapter) LoadMob(vnum, roomVNum int) (scripting.CharRef, bool) {
	if _, ok := a.world.GetMobPrototype(vnum); !ok {
		return scripting.CharRef{}, false
	}
	if a.world.GetRoomInWorld(roomVNum) == nil {
		slog.Error("lua mload: no such room (C's char_to_room gets NOWHERE)", "vnum", vnum, "room", roomVNum)
		return scripting.CharRef{}, false
	}
	mob, err := a.world.SpawnMob(vnum, roomVNum)
	if err != nil || mob == nil {
		slog.Error("lua mload failed", "vnum", vnum, "room", roomVNum, "error", err)
		return scripting.CharRef{}, false
	}
	return *charRefFor(mob), true
}

// ExtractChar is lua_extchar's extract_char. Both kinds of character remain in
// world lists until extract_pending_chars at the next heartbeat
// (handler.c:1194-1209; comm.c:805). A player then drops what they carry and
// wear, is saved, and returns to the menu (extract_char_final,
// handler.c:1131-1175), the same drain death and death traps use.
func (a *WorldScriptableAdapter) ExtractChar(ref scripting.CharRef) {
	switch _, p, m := a.resolveChar(ref); {
	case m != nil:
		a.world.ExtractMob(m)
	case p != nil:
		a.world.QueuePlayerExtraction(p)
	}
}

// ObjList is lua_obj_list's search (scripts.c:1040-1126). vict is the
// character whose carrying list or equipment held the object, which the
// binding makes the ch global.
func (a *WorldScriptableAdapter) ObjList(me scripting.CharRef, arg, where string) (scripting.ObjRef, *scripting.CharRef, bool) {
	viewer := a.actorFor(&me)
	room, ok := a.CharRoom(me)
	if viewer == nil || !ok {
		return scripting.ObjRef{}, nil, false
	}
	var list []*ObjectInstance
	var vict *scripting.CharRef
	switch where {
	case "room":
		list = a.world.GetItemsInRoom(room)
	case "char":
		for _, obj := range a.wornBySlot(me) {
			if isnameWithAbbrevs(arg, obj.GetKeywords()) {
				return scripting.ObjRef{ID: obj.ID}, nil, true
			}
		}
		list = a.carriedList(me)
	case "vict":
		people, _ := a.RoomFields(room)
		for _, p := range people.People {
			p := p
			carried := a.carriedList(p)
			if objInListVis(viewer, arg, carried) != nil {
				list, vict = carried, &p
				break
			}
			for _, obj := range a.wornBySlot(p) {
				if isnameWithAbbrevs(arg, obj.GetKeywords()) {
					return scripting.ObjRef{ID: obj.ID}, &p, true
				}
			}
		}
	case "cont", "corpse":
		for _, holder := range a.world.GetItemsInRoom(room) {
			if len(holder.Contains) == 0 || (where == "corpse" && !cIsCorpse(holder)) {
				continue
			}
			if objInListVis(viewer, arg, holder.Contains) != nil {
				list = holder.Contains
				break
			}
		}
	}
	if obj := objInListVis(viewer, arg, list); obj != nil {
		return scripting.ObjRef{ID: obj.ID}, vict, true
	}
	return scripting.ObjRef{}, nil, false
}

// ObjFrom is obj_from_room / obj_from_char / obj_from_obj: the object leaves
// where it is, when it is there.
func (a *WorldScriptableAdapter) ObjFrom(ref scripting.ObjRef, from string) {
	obj := a.resolveObj(ref)
	if obj == nil {
		return
	}
	loc := obj.Location
	var there bool
	switch from {
	case "room":
		there = loc.Kind == ObjInRoom
	case "char":
		there = loc.Kind == ObjInInventory
	case "obj":
		there = loc.Kind == ObjInContainer
	default:
		return
	}
	if !there {
		slog.Error("lua objfrom: object is not there", "obj_vnum", obj.VNum, "from", from)
		return
	}
	if err := a.world.MoveObjectToNowhere(obj); err != nil {
		slog.Error("lua objfrom failed", "obj_vnum", obj.VNum, "error", err)
	}
}

// ObjToRoom is obj_to_room.
func (a *WorldScriptableAdapter) ObjToRoom(ref scripting.ObjRef, roomVNum int) bool {
	obj := a.resolveObj(ref)
	if a.world.GetRoomInWorld(roomVNum) == nil {
		return false
	}
	if obj != nil {
		if err := a.world.MoveObjectToRoomFront(obj, roomVNum); err != nil {
			slog.Error("lua objto room failed", "obj_vnum", obj.VNum, "error", err)
		}
	}
	return true
}

// ObjToChar is obj_to_char, which prepends to the carrying list.
func (a *WorldScriptableAdapter) ObjToChar(ref scripting.ObjRef, to scripting.CharRef) {
	obj := a.resolveObj(ref)
	if obj == nil {
		return
	}
	var err error
	switch _, p, m := a.resolveChar(to); {
	case p != nil:
		err = a.world.PlaceWizardLoadedObjectInInventory(obj, p)
	case m != nil:
		err = a.world.MoveObjectToMobInventoryFront(obj, m)
	default:
		return
	}
	if err != nil {
		slog.Error("lua objto char failed", "obj_vnum", obj.VNum, "error", err)
	}
}

// ObjToObj is obj_to_obj.
func (a *WorldScriptableAdapter) ObjToObj(ref, into scripting.ObjRef) {
	obj, container := a.resolveObj(ref), a.resolveObj(into)
	if obj == nil || container == nil {
		return
	}
	if err := a.world.MoveObjectToContainer(obj, container); err != nil {
		slog.Error("lua objto obj failed", "obj_vnum", obj.VNum, "error", err)
	}
}

// Steal is lua_steal: obj_from_char(obj), obj_to_char(obj, me).
func (a *WorldScriptableAdapter) Steal(me scripting.CharRef, ref scripting.ObjRef) {
	a.ObjFrom(ref, "char")
	a.ObjToChar(ref, me)
}

// EquipCharObj is lua_equip_char: obj_from_char(obj), then equip_char(ch, obj,
// find_eq_pos(ch, obj, NULL)) (handler.c:679-747).
func (a *WorldScriptableAdapter) EquipCharObj(ref scripting.CharRef, objRef scripting.ObjRef) {
	obj := a.resolveObj(objRef)
	actor, p, m := a.resolveChar(ref)
	if obj == nil || actor == nil {
		return
	}
	pos := findEqPos(obj, "")
	if pos < 0 {
		// equip_char asserts pos >= 0 (handler.c:685): C aborts (R1a).
		slog.Error("lua equip_char: no wear position (C asserts)", "obj_vnum", obj.VNum)
		return
	}
	a.ObjFrom(objRef, "char")
	if m != nil {
		if err := a.world.EquipMobileObject(m, obj, pos); err != nil {
			slog.Error("lua equip_char failed", "obj_vnum", obj.VNum, "error", err)
		}
		return
	}
	occupied := false
	if p != nil {
		occupied = a.world.IsEquipped(p, pos)
	}
	if occupied {
		// "SYSERR: Char is already equipped": the object, already taken
		// from the carrier, is in no list.
		slog.Error("lua equip_char: char is already equipped", "char", actor.GetName(), "obj_vnum", obj.VNum)
		return
	}
	align := 0
	if p != nil {
		align = p.GetAlignment()
	} else {
		align = m.GetAlignment()
	}
	flags := obj.GetExtraFlags()[0]
	if flags&FlagAntiEvil != 0 && align <= -350 || flags&FlagAntiGood != 0 && align >= 350 ||
		flags&FlagAntiNeutral != 0 && align > -350 && align < 350 {
		Act(nil, false, actor, nil, obj, nil, "You are zapped by $p and instantly let go of it.", "", ToChar)
		Act(a.world, false, actor, nil, obj, nil, "$n is zapped by $p and instantly lets go of it.", "", ToRoom)
		a.ObjToChar(objRef, ref)
		return
	}
	if p != nil && objInvalidClass(p, obj) {
		Act(nil, false, actor, nil, obj, nil, "You cannot use $p.", "", ToChar)
		a.ObjToChar(objRef, ref)
		return
	}
	switch {
	case p != nil:
		if err := a.world.EquipItem(p, obj, pos); err != nil {
			slog.Error("lua equip_char failed", "player", p.GetName(), "obj_vnum", obj.VNum, "error", err)
		}
	}
}

// AppendExtraDescs is lua_extra (scripts.c:512-540): every extra
// description gets the text appended, and the rebuilt list is in reverse
// order (each new entry is pushed on the front).
func (a *WorldScriptableAdapter) AppendExtraDescs(ref scripting.ObjRef, text string) {
	obj := a.resolveObj(ref)
	if obj == nil {
		return
	}
	descs := obj.LiveExtraDescs()
	out := make([]parser.ExtraDesc, 0, len(descs))
	for _, d := range slices.Backward(descs) {

		d.Description += text
		out = append(out, d)
	}
	obj.SetLiveExtraDescs(out)
}

// Echo is lua_echo (scripts.c:342-383): "room" is send_to_room, "outdoor"
// send_to_outdoor, "zone" send_to_zone for ch, "local" do_echo and "global"
// do_gecho as ch.
func (a *WorldScriptableAdapter) Echo(kind string, room *scripting.RoomRef, ch *scripting.CharRef, text string) {
	w := a.world
	switch kind {
	case "room":
		if room != nil {
			for _, p := range w.GetPlayersInRoom(room.VNum) {
				if p.GetPosition() <= combat.PosSleeping {
					continue
				}
				p.SendMessage(text)
			}
		}
	case "outdoor":
		if text == "" {
			return
		}
		for _, p := range w.playingPlayers() {
			if p.GetPosition() > combat.PosSleeping && w.IsOutside(p.GetRoomVNum()) {
				p.SendMessage(text)
			}
		}
	case "zone":
		if roomVNum, ok := a.CharRoom(*ch); ok && text != "" {
			w.sendToZoneExceptRoom(roomVNum, text)
		}
	case "local", "global":
		actor, p, _ := a.resolveChar(*ch)
		if actor == nil {
			return
		}
		if mob, ok := actor.(*MobInstance); ok {
			if kind == "local" {
				a.world.NPCCommandDirect(mob, "echo", text)
			} else {
				a.world.NPCCommandDirect(mob, "gecho", text)
			}
			return
		}
		text = strings.TrimLeft(text, " \t\r\n\v\f") // skip_spaces
		if text == "" {
			if p != nil {
				if kind == "local" {
					p.SendMessage("Yes.. but what?\r\n")
				} else {
					p.SendMessage("That must be a mistake...\r\n")
				}
			}
			return
		}
		noRepeat := p != nil && p.GetFlags()&(1<<uint(PrfNoRepeat)) != 0
		if kind == "local" {
			// do_echo, SCMD_ECHO (act.wizard.c): act to the room, then to ch.
			Act(w, false, actor, nil, nil, nil, text, "", ToRoom)
			if noRepeat {
				p.SendMessage("Okay.\r\n") // OK (config.c:92)
			} else {
				Act(nil, false, actor, nil, nil, nil, text, "", ToChar)
			}
			return
		}
		// do_gecho: every other player, then ch.
		line := text + "\r\n"
		for _, other := range w.playingPlayers() {
			if other != p {
				other.SendMessage(line)
			}
		}
		if p != nil {
			if noRepeat {
				p.SendMessage("Okay.\r\n") // OK (config.c:92)
			} else {
				p.SendMessage(line)
			}
		}
	}
}

// Gossip is lua_gossip's do_gen_comm(me, text, SCMD_GOSSIP).
func (a *WorldScriptableAdapter) Gossip(me scripting.CharRef, text string) {
	if m := a.mobFor(me); m != nil {
		a.world.NPCCommandDirect(m, "gossip", text, npcACMDSubcmdGossip)
	}
}

// Social is lua_social: do_action(me, GET_NAME(vict), social). ok is false
// when the name is no social (C's find_command fails, or do_action finds no
// action for the command).
func (a *WorldScriptableAdapter) Social(me, vict scripting.CharRef, social string) bool {
	m := a.mobFor(me)
	target := a.actorFor(&vict)
	if m == nil || target == nil {
		return false
	}
	body, ok := target.(combat.Combatant)
	if !ok {
		return false
	}
	if _, ok := socialMinPosition[social]; !ok {
		return false
	}
	a.world.NPCCommandDirect(m, social, body.GetName())
	return true
}

// Follow is lua_follow: do_follow(me, leader->player.name), and AFF_CHARM on
// me when charm is set. do_follow resolves that name in me's room, so a mobile
// selected by inworld may resolve to a different local body with the same
// keyword.
func (a *WorldScriptableAdapter) Follow(me, leader scripting.CharRef, charm bool) {
	m := a.mobFor(me)
	if m == nil {
		return
	}
	selected, _, _ := a.resolveChar(leader)
	if body, ok := selected.(combat.Combatant); ok {
		a.world.NPCCommandDirect(m, "follow", charKeywords(body))
	}
	if charm {
		m.SetAffected(affCharm)
	}
}

// SetHunt is lua_set_hunt's set_hunting(hunter, vict).
func (a *WorldScriptableAdapter) SetHunt(hunter scripting.CharRef, vict *scripting.CharRef) {
	actor, _, _ := a.resolveChar(hunter)
	if actor == nil {
		slog.Warn("lua set_hunt target could not be resolved", "id", hunter.ID, "npc", hunter.NPC)
		return
	}
	var prey Actor
	if vict != nil {
		prey = a.actorFor(vict)
	}
	// scripts.c:1358: set_hunting(hunter, vict); preserve the typed target
	// identity so HUNTING resolves the same player ID or mobile body as C.
	a.world.SetHuntingTarget(actor, prey)
}

// Spell is lua_spell: cast_spell(me, vict, obj, spell) when vocal, else
// call_magic(me, vict, obj, spell, GET_LEVEL(me), CAST_SPELL).
func (a *WorldScriptableAdapter) Spell(me scripting.CharRef, vict *scripting.CharRef, obj *scripting.ObjRef, spellNum int, vocal bool) {
	actor := a.actorFor(&me)
	caster, ok := actor.(combat.Combatant)
	if !ok || caster == nil {
		return
	}
	var targetObj *ObjectInstance
	if obj != nil {
		targetObj = a.resolveObj(*obj)
	}
	var target combat.Combatant
	if vict != nil {
		if actor := a.actorFor(vict); actor != nil {
			target, _ = actor.(combat.Combatant)
		}
	}
	if vocal {
		castSpellC(a.world, caster, me, vict, a.masterRef(actor, ""), target, targetObj, spellNum)
		return
	}
	spells.CastFromSpecialTarget(caster, target, targetObj, spellNum, caster.GetLevel(), a.world)
}

// SpellObjectAct dispatches mag_alter_objs' act() output to the caster or room.
func (w *World) SpellObjectAct(caster, target any, message string, toRoom bool) {
	ch, chOK := caster.(Actor)
	obj, objOK := target.(*ObjectInstance)
	if !chOK || !objOK {
		return
	}
	where := ToChar
	if toRoom {
		where = ToRoom
	}
	Act(w, true, ch, nil, obj, nil, message, "", where)
}

// SpellActToChar dispatches a spell's act(..., TO_CHAR) report through the
// canonical C-compatible formatter. C performs target pronoun and object
// visibility/short-description substitution in src/comm.c:2397-2477.
func (w *World) SpellActToChar(caster, victim, object any, message string) {
	ch, chOK := caster.(Actor)
	if !chOK {
		return
	}
	target, _ := victim.(Actor)
	obj, _ := object.(*ObjectInstance)
	Act(w, false, ch, target, obj, nil, message, "", ToChar)
}

// IsSpellCharmShopkeeper mirrors spells.c:424's exact GET_MOB_SPEC ==
// shop_keeper predicate. Shop records assign that special at boot; other
// protected special mobs are not included here.
func (w *World) IsSpellCharmShopkeeper(victim any) bool {
	mob, ok := victim.(*MobInstance)
	if !ok || mob == nil || w == nil {
		return false
	}
	vnum := mob.GetVNum()
	if MobSpecAssign[vnum] == "shop_keeper" {
		return true
	}
	_, ok = w.GetShopByKeeper(vnum)
	return ok
}

// castSpellC is cast_spell (spell_parser.c) for a Lua caster. Room and object
// scripts can bind me to a player as well as a mobile; C's visible gates must
// therefore deliver to either body before say_spell and call_magic.
func castSpellC(w *World, me combat.Combatant, meRef scripting.CharRef, victRef, masterRef *scripting.CharRef, tch combat.Combatant, tobj *ObjectInstance, spellNum int) bool {
	if spellNum < 0 || spellNum > 299 { // TOP_SPELL_DEFINE (spells.h:260)
		return false
	}
	body, ok := me.(interface {
		IsAffected(int) bool
	})
	if !ok {
		return false
	}
	if me.GetWis() == 0 || me.GetInt() == 0 {
		sendActLineWithWorld(w, me, "You're not smart enough to cast!\r\n")
		return false
	}
	// C's gate reads GET_MOB_WAIT (src/spell_parser.c:844-848) — the Lua
	// timer counter, not the WAIT_STATE ch->wait a bash writes, and nonzero
	// rather than positive: the unclamped violence drain can leave the
	// counter negative, and C's `if (GET_MOB_WAIT(ch))` still refuses.
	// Players never carry GET_MOB_WAIT and never take this refusal.
	if mob, isMob := me.(*MobInstance); isMob && mob.GetMobWait() != 0 {
		sendActLineWithWorld(w, me, "You can't cast anything yet!\r\n")
		return false
	}
	info := spells.GetSpellInfo(spellNum)
	if info == nil {
		return false
	}
	if me.GetPosition() < int(info.MinPosition) {
		sendActLineWithWorld(w, me, spells.CastPositionRefusalMessage(me.GetPosition()))
		return false
	}
	if body.IsAffected(affCharm) && tch != nil && masterRef != nil && victRef != nil && *masterRef == *victRef {
		sendActLineWithWorld(w, me, "You are afraid you might hurt your master!\r\n")
		return false
	}
	self := tch != nil && victRef != nil && *victRef == meRef
	power := !me.IsNPC() && (me.GetClass() == ClassPsionic || me.GetClass() == ClassMystic)
	if !self && info.HasTarget(spells.TarSelfOnly) {
		message := "You can only cast this spell upon yourself!\r\n"
		if power {
			message = "You can only will this power upon yourself!\r\n"
		}
		sendActLineWithWorld(w, me, message)
		return false
	}
	if self && info.HasTarget(spells.TarNotSelf) {
		message := "You cannot cast this spell upon yourself!\r\n"
		if power {
			message = "You cannot will this power upon yourself!\r\n"
		}
		sendActLineWithWorld(w, me, message)
		return false
	}
	if info.HasRoutine(spells.RoutineGroups) && !body.IsAffected(affGroup) {
		message := "You can't cast this spell if you're not in a group!\r\n"
		if power {
			message = "You cannot use this power if you are not in a group!\r\n"
		}
		sendActLineWithWorld(w, me, message)
		return false
	}
	sendActLineWithWorld(w, me, "Okay.\r\n")
	spells.SaySpell(me, spellNum, tch, tobj, w)
	return spells.CastFromSpecialTarget(me, tch, tobj, spellNum, me.GetLevel(), w)
}

// Unaffect is lua_unaffect: affect_remove for every affect on vict.
func (a *WorldScriptableAdapter) Unaffect(ref scripting.CharRef) {
	switch _, p, m := a.resolveChar(ref); {
	case p != nil:
		p.mu.Lock()
		affects := p.ActiveAffects
		p.ActiveAffects = nil
		p.mu.Unlock()
		for _, af := range affects {
			engine.AffectFromChar(p, af.SpellID)
		}
		if len(affects) > 0 {
			p.AffectTotal()
		}
	case m != nil:
		m.mu.Lock()
		var removed []*engine.Affect
		for key, value := range m.CustomData {
			if af, ok := value.(*engine.Affect); ok && strings.HasPrefix(key, "affect_") {
				removed = append(removed, af)
				delete(m.CustomData, key)
				delete(m.affectOrder, key)
			}
		}
		m.mu.Unlock()
		for _, af := range removed {
			for engFlag, cBit := range EngineFlagToAffBit {
				if af.Flags&engFlag != 0 {
					m.RemoveAffected(cBit)
				}
			}
		}
		if len(removed) > 0 {
			m.AffectTotal()
		}
	}
}

// Mount is lua_mount: do_ride(rider, GET_NAME(mount)), do_dismount(rider)
// or unmount(rider, get_mount(rider)). The supplied CharRef resolves to the
// real player or mobile body; C's CAN_MOUNT gate still refuses mobile riders.
func (a *WorldScriptableAdapter) Mount(rider scripting.CharRef, mount *scripting.CharRef, how string) {
	actor, p, m := a.resolveChar(rider)
	if actor == nil {
		return
	}
	switch how {
	case "ride":
		name := ""
		if mount != nil {
			if actor := a.actorFor(mount); actor != nil {
				name = actor.GetName()
			}
		}
		if p != nil {
			a.world.doRide(p, nil, "ride", name)
		} else if m != nil {
			a.world.NPCCommandDirect(m, "ride", name)
		}
	case "dismount":
		if m != nil {
			a.world.NPCCommandDirect(m, "dismount", "")
		} else {
			a.world.doDismountActor(actor)
		}
	case "unmount":
		a.world.unmountActor(actor)
	}
}

// CombatTargetName is the existing isfighting table's display projection of
// the canonical kind/ID body handle. Its incomplete table shape stays on C1.
func (a *WorldScriptableAdapter) CombatTargetName(ref scripting.CharRef) (string, bool) {
	actor, _, _ := a.resolveChar(ref)
	body, ok := actor.(combat.Combatant)
	if !ok {
		return "", false
	}
	target := body.GetFightingBody()
	if target == nil {
		return "", false
	}
	return target.GetName(), true
}
