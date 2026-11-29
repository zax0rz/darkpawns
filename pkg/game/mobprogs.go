// mobprogs.go — Ported from src/mobprog.c
//
// Mobile program triggers: greeting, bribery, sound, rescue, and town-citizen
// helpers for NPC behavior.

package game

import (
	"log/slog"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/dprng"

	"github.com/zax0rz/darkpawns/pkg/combat"
)

// mobProgNumber is a test seam for the C-compatible draws in mobile programs.
var mobProgNumber = dprng.Number

// ---------------------------------------------------------------------------
// IS_* checks from mobprog.h
// ---------------------------------------------------------------------------

func isDog(mob *MobInstance) bool       { v := mob.GetVNum(); return v == 8063 || v == 8065 }
func isJanitor(mob *MobInstance) bool   { return mob.GetVNum() == 8061 }
func isDemon(mob *MobInstance) bool     { return mob.GetVNum() == 14401 }
func isMercenary(mob *MobInstance) bool { return mob.GetVNum() == 3063 }

func isWhore(mob *MobInstance) bool {
	specName, ok := MobSpecAssign[mob.GetVNum()]
	return ok && specName == "prostitute"
}

// ---------------------------------------------------------------------------
// MpGreet — port of mp_greet()
// ---------------------------------------------------------------------------

func (w *World) MpGreet(who *Player, room int) {
	w.MpGreetActor(who, room)
}

// MpGreetActor ports mp_greet() from src/mobprog.c:62-88 for any mover,
// including a mobile fleeing through a direct do_flee() call.
func (w *World) MpGreetActor(who combat.Combatant, room int) {
	if room < 0 || who == nil {
		return
	}
	for _, host := range w.COrderedRoomMobs(room) {
		if host == nil || host == who {
			continue
		}
		if isDog(host) {
			// C draws only after the dog-vnum gate and before checking the
			// mover's alignment.
			// #nosec G404 — game RNG, not cryptographic
			if mobProgNumber(0, 5) == 0 {
				command := "lick"
				if combatantAlignment(who) < 0 {
					command = "growl"
				}
				// C: do_action(tch, GET_NAME(who), cmd, 0)
				// (src/mobprog.c:79,81) — the mover's name, not its body.
				w.mobSocialForName(host, command, who)
			}
		} else if IsShopkeeperMob(w, host) && isCombatantDog(who) {
			Act(w, true, host, nil, nil, nil, "$n mutters something about filthy animals in $s shop...", "", ToRoom)
			if err := w.mobHit(host, who); err != nil {
				slog.Warn("mp_greet shopkeeper attack failed", "mob_vnum", host.GetVNum(), "target", who.GetName(), "error", err)
			}
		} else if host.GetVNum() == 19406 {
			leader := w.combatFollowingBody(who)
			if leader == nil || leader == who {
				Act(w, true, host, nil, nil, nil, "$n says, 'Have a seat there! Stay a while, rest your bones and warm your feet by the fire!'", "", ToRoom)
			}
		}
	}
}

func combatantAlignment(ch combat.Combatant) int {
	switch body := ch.(type) {
	case *Player:
		return body.GetAlignment()
	case *MobInstance:
		return body.GetAlignment()
	default:
		return 0
	}
}

func isCombatantDog(ch combat.Combatant) bool {
	mob, ok := ch.(*MobInstance)
	return ok && isDog(mob)
}

// cGetName is GET_NAME(ch) (src/utils.h:275-276): an NPC's short description,
// a player's name. C's do_* call sites pass this string rather than the body,
// so the command has to find its target again by keyword.
func cGetName(body any) string {
	if named, ok := body.(interface{ GetName() string }); ok {
		return named.GetName()
	}
	return ""
}

// mobSocialForName is do_action(actor, GET_NAME(victim), cmd, 0), the shape
// src/mobprog.c:79,81 (dog greet) and :237 (citizen's bow) call it in.
//
// do_action takes one_argument of the string (src/act.social.c:122), which
// skips only the fill words in/from/with/the/on/at/to
// (src/interpreter.c:853-862, :1267-1284), and resolves the result with
// get_char_room_vis (src/act.social.c:132 → src/handler.c:1277-1300), a
// whole-word isname match. A victim whose short description opens with "a",
// "an" or "some" is therefore not found at all: the social prints its
// not_found line to the actor, and a descriptorless mobile shows nothing. C
// meant to greet the arriving mob and does not (docs/fidelity/C-ERRATA.md
// E-035); the port reproduces the silence (R1, R4).
func (w *World) mobSocialForName(actor *MobInstance, command string, victim any) {
	if actor == nil {
		return
	}
	w.npcSocial(actor, command, cGetName(victim))
}

// ---------------------------------------------------------------------------
// MpRideGreet — port of mp_ride_greet()
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// MpGive / MpBribe — port of mp_give()
// ---------------------------------------------------------------------------

func (w *World) MpGive(mob *MobInstance, ch *Player, amount int) {
	if mob == nil || ch == nil {
		return
	}
	vnum := mob.GetVNum()

	switch {
	case isDog(mob):
		Act(w, true, mob, nil, nil, nil, "$n sniffs the coins and proceeds to eat them.", "", ToRoom)
		mob.SetGold(mob.GetGold() - amount)

	case isJanitor(mob):
		Act(w, true, mob, nil, nil, nil, "$n tips his hat and smiles a thank you.", "", ToRoom)

	case isMercenary(mob):
		if amount > 99 && mob.GetFollowing() == "" {
			mob.SetAffected(affCharm)
			mob.SetGold(mob.GetGold() - amount)
			ch.SendMessage("The mercenary counts the coins then secrets them away.\r\n")
			ch.SendMessage("The mercenary swears his allegiance to you.\r\n")
			AddFollowerMob(w, mob, ch)
			Act(w, false, ch, mob, nil, nil, "$n hires the mercenary.", "", ToRoom)
		} else {
			Act(w, true, mob, nil, nil, nil, "$n laughs somewhat rudely.", "", ToRoom)
		}

	case vnum == 8088:
		if amount < ch.GetLevel()*ch.GetLevel() {
			Act(w, true, mob, nil, nil, nil, "$n says, 'Are you trying to bribe me?  That's against the law you\r\nknow...'\r\n", "", ToRoom)
			Act(w, true, mob, nil, nil, nil, "$n says, 'And not quite enough cash, either.'\r\n", "", ToRoom)
			Act(w, true, mob, nil, nil, nil, "$n grins evilly.", "", ToRoom)
			mob.SetGold(mob.GetGold() - amount)
			ch.AddGold(amount)
		} else {
			Act(w, true, mob, nil, nil, nil, "$n says, 'Thank you very much, monsieur.'\r\n", "", ToRoom)
			Act(w, true, mob, nil, nil, nil, "$n says, 'Now get outta here!'\r\n", "", ToRoom)
			Act(w, true, ch, mob, nil, nil, "$N throws you out of the cell!", "", ToChar)
			Act(w, true, mob, ch, nil, nil, "$n throws $N out of the cell!", "", ToNotVict)
			mob.SetGold(mob.GetGold() - amount)
			w.MovePlayerToRoom(ch, 8117)
			if mount := w.GetMount(ch); mount != nil {
				w.MovePlayerToRoom(mount, 8117)
			}
		}

	case w.isCityguard(mob):
		// #nosec G404 — game RNG, not cryptographic
		// #nosec G404
		if dprng.Number(0, 2) == 0 || amount < 200 {
			Act(w, true, mob, nil, nil, nil, "$n says, 'Are you trying to bribe me?  That's against the law you know...'", "", ToRoom)
			// C: hit(mob, ch, TYPE_UNDEFINED) after the refusal act
			// (mobprog.c:220-226) — draws, then damage()'s gates, then
			// enrolment.
			w.mobFirstHit(mob, ch)
		} else {
			Act(w, true, mob, nil, nil, nil, "$n glances around warily and says, 'I am off duty now...'", "", ToRoom)
			Act(w, true, mob, nil, nil, nil, "$n lays down and falls asleep on the job!", "", ToRoom)
			mob.SetStatus("sleeping")
			mob.SetGold(mob.GetGold() - amount)
		}

	case w.isCitizen(mob):
		Act(w, true, mob, nil, nil, nil, "$n says, 'Thanks for the investment, I appreciate it.'", "", ToRoom)
		// C: do_action(mob, GET_NAME(ch), cmd_bow, 0) (src/mobprog.c:237).
		w.mobSocialForName(mob, "bow", ch)

	case isWhore(mob):
		if amount >= 5 {
			Act(w, true, mob, ch, nil, nil, "$n pulls $N into the shadows for a few minutes... you decide not to watch.", "", ToNotVict)
			Act(w, true, mob, ch, nil, nil, "$n pulls you into the shadows, and gives you a lot more than you\r\nexpected for your money.", "", ToVict)
			ch.SendMessage("A few coins lighter and quite a bit happier, you continue on your way.\r\n")
		} else {
			Act(w, true, mob, nil, nil, nil, "$n says, 'Thanks hon, but I ain't THAT cheap.'", "", ToRoom)
		}

	case vnum == 13108:
		if amount >= 1000 {
			Act(w, true, mob, ch, nil, nil, "$n leads $N through a hidden door.", "", ToNotVict)
			w.MovePlayerToRoom(ch, 13154)
			if mount := w.GetMount(ch); mount != nil {
				w.MovePlayerToRoom(mount, 13154)
			}
			ch.SendMessage("  You follow the gremlin through a series of tunnels, full of twists, turns,\r\nand circles. Slowly you become aware of a tiny crack of light coming through\r\nthe top of the cavern. Suddenly the gremlin turns around and hurries away\r\nbefore you can even turn around.\r\n\r\n")
			w.LookAtRoom(ch, false)
		} else {
			Act(w, true, mob, nil, nil, nil, "$n exclaims, 'Cheap bastard, come back with some money!'", "", ToRoom)
			Act(w, true, mob, ch, nil, nil, "$N gets kicked out on $S ass!'", "", ToNotVict)
			Act(w, true, mob, ch, nil, nil, "$n kicks you out on your ass!\r\n", "", ToVict)
			w.MovePlayerToRoom(ch, 13193)
			w.LookAtRoom(ch, false)
		}
	}
}

// ---------------------------------------------------------------------------
// MpGiveObject — port of mp_give() (the object-give trigger)
// ---------------------------------------------------------------------------

// MpGiveObject ports C's mp_give(ch, mob, obj) (src/mobprog.c:112-170): the
// mob's reaction to being handed an object. C's perform_give calls it for NPC
// victims after the three give acts and before the MS_ONGIVE script; the Go
// callers are performGiveToMob (player giver) and npcPerformGive (mobile
// giver, the scripted action(me, "give ...") path via command_interpreter).
// The MpGive/MpBribe pair above ports C's mp_bribe (the gold-give trigger),
// not mp_give.
func (w *World) MpGiveObject(ch Actor, mob *MobInstance, obj *ObjectInstance) {
	if isDog(mob) && obj.GetTypeFlag() == ITEM_FOOD {
		Act(w, true, mob, nil, obj, nil, "$n devours $p and wags $s tail happily.", "", ToRoom)
		w.ExtractObject(obj, mob.GetRoom())
	} else if isDog(mob) {
		Act(w, true, mob, nil, obj, nil, "$n sniffs around and plays with $p for a while.", "", ToRoom)
		// C obj_to_room prepends to world[room].contents; the port's room
		// lists keep C's raw newest-first order and the look renderer
		// reverses it (look.go roomObjectLines), same as inventory addItem.
		if err := w.MoveObjectToRoomFront(obj, mob.GetRoom()); err != nil {
			slog.Error("mp_give dog drop failed", "mob_vnum", mob.GetVNum(), "obj_vnum", obj.VNum, "error", err)
		}
		Act(w, true, mob, nil, nil, nil, "$n quickly loses interest.", "", ToRoom)
	}

	if isDemon(mob) {
		if obj.VNum != 9900 {
			Act(w, true, mob, nil, obj, nil, "$n peers at $p closely, then hands it back.", "", ToRoom)
			Act(w, true, mob, nil, nil, nil, "$n growls, 'Are you mocking me?'", "", ToRoom)
			// C obj_to_char(obj, ch) returns the object to whichever
			// character handed it over, prepending to their carrying. Both
			// port paths prepend too: Inventory.addItem inserts at the head
			// of Items (inventory.go), and MoveObjectToMobInventoryFront
			// reorders to the mob carrying head.
			var err error
			switch g := ch.(type) {
			case *Player:
				err = w.MoveObjectToPlayerInventory(obj, g)
			case *MobInstance:
				err = w.MoveObjectToMobInventoryFront(obj, g)
			}
			if err != nil {
				slog.Error("mp_give demon return failed", "mob_vnum", mob.GetVNum(), "obj_vnum", obj.VNum, "error", err)
			}
		} else {
			// C read_object(19611, VIRTUAL) creates the portal up front; it
			// enters the giver's room only after the soul is extracted.
			portal, portalErr := w.SpawnObject(19611, -1)
			if portalErr != nil {
				slog.Error("mp_give portal load failed", "mob_vnum", mob.GetVNum(), "error", portalErr)
			}
			Act(w, true, mob, nil, nil, nil, "$n peers at the soul, then licks $s lips.", "", ToRoom)
			Act(w, true, mob, nil, nil, nil, "$n says, 'This will do nicely.. you may enter!'", "", ToRoom)
			Act(w, true, mob, nil, nil, nil, "$n pops the soul into his mouth and swallows it, as a hideous\r\n screaming rings in your ears...", "", ToRoom)
			w.ExtractObject(obj, mob.GetRoom())
			Act(w, true, mob, nil, nil, nil, "$n parts his gnarled hands and a shimmering black portal materializes before you!", "", ToRoom)
			if portal != nil {
				portal.SetValue(2, 2)
				// C obj_to_room prepends (see the dog-drop branch above).
				if err := w.MoveObjectToRoomFront(portal, ch.GetRoom()); err != nil {
					slog.Error("mp_give portal placement failed", "mob_vnum", mob.GetVNum(), "obj_vnum", portal.VNum, "error", err)
				}
			}
			// C do_say(mob, "Enter the portal quickly! It will not last long!",
			// 0, 0) (src/mobprog.c:159). Route through npcSay so the INT/WIS
			// gate (src/act.comm.c:766-771) applies; the '!' ending renders
			// "exclaims" (src/act.comm.c:786-790).
			w.npcSay(mob, "Enter the portal quickly! It will not last long!")
		}
	}

	if isJanitor(mob) {
		if isJunk(obj) {
			Act(w, true, mob, nil, nil, nil, "$n says, 'Thanks for helping clean this place up...'", "", ToRoom)
		} else {
			Act(w, true, mob, nil, nil, nil, "$n says, 'Wow, this is pretty neat, thanks.'", "", ToRoom)
		}
	}
}

// isJunk ports is_junk() (src/mobprog.c:462-470).
func isJunk(obj *ObjectInstance) bool {
	return obj.IsTakeable() && (obj.IsDrinkContainer() || obj.GetCost() <= 10)
}

// ---------------------------------------------------------------------------
// EntryProg — port of entry_prog()
// ---------------------------------------------------------------------------

func (w *World) EntryProg(mob *MobInstance, room int) {
	if room < 0 || mob.GetVNum() != 8059 {
		return
	}
	// C: entry_prog walks world[room].people newest-first (src/mobprog.c:296).
	for _, tch := range w.COrderedRoomMobs(room) {
		if tch == mob {
			continue
		}
		switch {
		case w.isCityguard(tch):
			if tch.GetPosition() < PosStanding {
				Act(w, true, mob, nil, nil, nil, "$n barks 'On your feet, slacker!'", "", ToRoom)
				Act(w, true, tch, nil, nil, nil, "$n wakes up and quickly snaps to attention!", "", ToRoom)
				Act(w, true, mob, nil, nil, nil, "$n growls, 'Report to my office at 0500 tomorrow morning.'", "", ToRoom)
				tch.SetStatus("standing")
			} else {
				Act(w, true, tch, nil, nil, nil, "$n snaps to attention and salutes!", "", ToRoom)
				Act(w, true, mob, nil, nil, nil, "$n growls, 'At ease, soldier.'", "", ToRoom)
			}
			return
		case w.isCitizen(tch):
			Act(w, true, mob, tch, nil, nil, "$n frowns at $N.", "", ToRoom)
			Act(w, true, tch, nil, nil, nil, "$n says, 'Hail unto the True One, Captain.'", "", ToRoom)
			return
		}
	}
}

// ---------------------------------------------------------------------------
// isCitizen / isCityguard — port of is_citizen(), is_cityguard()
// ---------------------------------------------------------------------------

func (w *World) isCitizen(ch *MobInstance) bool {
	if ch == nil || !ch.IsNPC() {
		return false
	}
	switch ch.GetVNum() {
	case 2749, 2750, 8062, 18201, 18202, 21243:
		return true
	}
	return false
}

func (w *World) isCityguard(ch *MobInstance) bool {
	if ch == nil || !ch.IsNPC() {
		return false
	}
	specName, ok := MobSpecAssign[ch.GetVNum()]
	if ok && specName == "cityguard" {
		return true
	}
	switch ch.GetVNum() {
	case 2747, 8001, 8002, 8020, 8027, 8059, 8060, 12111, 21200, 21201, 21203, 21227, 21228:
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// NpcRescue — port of npc_rescue()
// ---------------------------------------------------------------------------

func (w *World) NpcRescue(chHero *MobInstance, chVictim *Player) bool {
	// C: npc_rescue walks world[ch_hero->in_room].people newest-first (src/mobprog.c:439).
	roomMobs := w.COrderedRoomMobs(chHero.GetRoom())
	var chBadGuy *MobInstance
	for _, m := range roomMobs {
		if m.GetFightingBody() == chVictim {
			chBadGuy = m
			break
		}
	}
	if chBadGuy == nil || chBadGuy == chHero {
		return false
	}

	// C delivers all three lines through act() (src/mobprog.c:445-448). The
	// hero's TO_CHAR line reaches no descriptor on a mobile, so only the
	// victim's and the room's survive. This port is dead code in both engines
	// — npc_rescue is never called (src/mobprog.c:435 defines it, nothing
	// calls it) — so these bytes are pinned by unit test, not the census.
	Act(w, false, chVictim, chHero, nil, nil, "You are rescued by $N, your loyal friend!\r\n", "", ToChar)
	Act(w, false, chHero, chVictim, nil, nil, "$n heroically rescues $N.", "", ToNotVict)

	if chBadGuy.GetFightingBody() != nil {
		chBadGuy.StopFighting()
	}
	if chHero.GetFightingBody() != nil {
		chHero.StopFighting()
	}
	chHero.SetFightingBody(chBadGuy)
	chBadGuy.SetFightingBody(chHero)
	return true
}

// ---------------------------------------------------------------------------
// MpSound — port of mp_sound()
// ---------------------------------------------------------------------------

func (w *World) MpSound(mob *MobInstance) {
	sound := ""
	useSay := false

	// C's `if (number(0, 1))` selects the first arm for any nonzero result.
	switch mob.GetVNum() {
	case 8066:
		// #nosec G404 — game RNG, not cryptographic
		// #nosec G404
		if mobProgNumber(0, 1) != 0 {
			sound = "Sign this, please! There's too much violence!"
		} else {
			sound = "You look like a kind person.. sign this petition?"
		}
		useSay = true
	case 8067:
		// #nosec G404 — game RNG, not cryptographic
		// #nosec G404
		if mobProgNumber(0, 1) != 0 {
			sound = "adjusts his tool belt."
		} else {
			sound = "wipes the sweat of labor from his brow."
		}
		useSay = false
	case 8068:
		// #nosec G404 — game RNG, not cryptographic
		// #nosec G404
		if mobProgNumber(0, 1) != 0 {
			sound = "Arch Bishop Dinive to arrive on the Day of Winter Dawning!"
		} else {
			sound = "By mandate of the church, no violence in town! The penalty is jail time!"
		}
		useSay = true
	case 8069:
		sound = "Repent sinners! The end time is near!"
		useSay = true
	case 8071:
		// #nosec G404 — game RNG, not cryptographic
		// #nosec G404
		if mobProgNumber(0, 1) != 0 {
			sound = "Spare a coin, buddy?"
			useSay = true
		} else {
			sound = "jingles his cup."
			useSay = false
		}
	case 8072:
		sound = "sings an old war ditty... badly off-key."
		useSay = false
	case 8074:
		// #nosec G404 — game RNG, not cryptographic
		// #nosec G404
		if mobProgNumber(0, 1) != 0 {
			sound = "plays a lilting tune about your mother's beauty."
		} else {
			sound = "sings a melody about your conquests in battle."
		}
		useSay = false
	case 8079:
		sound = "tries to escape from an invisible box only he can see."
		useSay = false
	case 14202:
		sound = "tokes up on some kind bud."
		useSay = false
	case 8059:
		// C: do_echo(mob, "looks at you.", emote, SCMD_EMOTE) (src/mobprog.c:582).
		w.npcEmote(mob, "looks at you.")
		sound = "Carry on, citizen."
		useSay = true
	case 8023:
		sound = "jiggles in your direction."
		useSay = false
	case 16300:
		// #nosec G404 — game RNG, not cryptographic
		// #nosec G404
		if mobProgNumber(0, 1) != 0 {
			sound = "smiles at you."
		} else {
			sound = "shuffles some papers around on his desk."
		}
		useSay = false
	}

	if sound != "" {
		// C delivers through do_say / do_echo SCMD_EMOTE (src/mobprog.c:604-606),
		// which render "$n says/exclaims/asks/states, '...'" via act()
		// (src/act.comm.c:797-802,804). roomMessage sends pre-rendered text and
		// passed the raw templates through, so players literally saw "$n says".
		if useSay {
			w.npcSay(mob, sound)
		} else {
			w.npcEmote(mob, sound)
		}
	}

	// #nosec G404 — game RNG, not cryptographic
	// #nosec G404
	if isDemon(mob) {
		if mobProgNumber(0, 2) != 0 {
			return
		}
		switch mob.GetAlignment() {
		case -1000:
			w.npcSay(mob, "I seek the dull blackened stones in which the souls of mortals have been trapped!")
			mob.SetAlignment(-999)
		case -999:
			w.npcSay(mob, "I shall open a portal to the Grey Fortress in exchange for a soul stone.")
			mob.SetAlignment(-1000)
		}
	}

	// #nosec G404 — game RNG, not cryptographic
	// #nosec G404
	if isDog(mob) && mobProgNumber(0, 25) == 0 {
		w.npcEmote(mob, "relieves itself, nearly hitting your foot.")
		puddle := w.CreateObject(20, mob.GetRoom())
		if puddle != nil {
			puddle.SetTimer(2)
		}
	}
}

// ---------------------------------------------------------------------------
// Helper methods needed by mobprogs
// ---------------------------------------------------------------------------

// GetFirstMobInRoomByVNum returns the first mob in a room with the given VNum
// in C's world[room].people order (newest-first).
func (w *World) GetFirstMobInRoomByVNum(roomVNum int, vnum int) *MobInstance {
	for _, m := range w.COrderedRoomMobs(roomVNum) {
		if m.GetVNum() == vnum {
			return m
		}
	}
	return nil
}

// MovePlayerToRoom moves a player or mob to a room by VNum.
func (w *World) MovePlayerToRoom(p interface{ SetRoom(int) }, vnum int) {
	p.SetRoom(vnum)
}

// GetMount returns the player's mount if they have one.
func (w *World) GetMount(p *Player) *MobInstance {
	if !p.IsAffected(affMounted) {
		return nil
	}
	return w.mountedFollowerFor(p)
}

// LookAtRoom sends the room description to the player.
func (w *World) LookAtRoom(p *Player, brief bool) {
	w.lookAtRoom(p, !brief)
}

// CreateObject creates an object instance from a prototype and spawns it in a room.
func (w *World) CreateObject(vnum int, roomVNum int) *ObjectInstance {
	proto, ok := w.GetObjPrototype(vnum)
	if !ok {
		return nil
	}
	obj := w.NewObjectFromProto(proto, roomVNum)
	// Every caller ports a C obj_to_room site (mobprog.c:643 dog puddle,
	// new_cmds.c:334/347 drink puddle, gate.c:378 red gate), which prepends.
	if err := w.MoveObjectToRoomFront(obj, roomVNum); err != nil {
		slog.Warn("MoveObjectToRoom failed in CreateObject", "obj_vnum", obj.GetVNum(), "room", roomVNum, "error", err)
		w.ExtractObject(obj, roomVNum)
		return nil
	}
	return obj
}

// StartRoomCombat initiates combat between a mob and a player.
// StartRoomCombat initiates combat between attacker and defender.
func (w *World) StartRoomCombat(attacker, defender combat.Combatant) {
	if w.combatEngine != nil {
		if err := w.combatEngine.StartCombat(attacker, defender); err != nil {
			slog.Warn("StartCombat failed in StartRoomCombat", "error", err)
		}
	}
}

// StartMobCombat initiates combat between two mobs.
func (w *World) StartMobCombat(attacker, defender *MobInstance) {
	if w.combatEngine != nil {
		if err := w.combatEngine.StartCombat(attacker, defender); err != nil {
			slog.Warn("StartCombat failed in StartMobCombat", "error", err)
		}
	}
}

// plrFlagMap maps PLR flag names to their bit positions.
var plrFlagMap = map[string]int{
	"outlaw":    PlrOutlaw,
	"open":      PlrOpen,
	"frozen":    PlrFrozen,
	"dontset":   PlrDontset,
	"writing":   PlrWriting,
	"mailing":   PlrMailing,
	"crash":     PlrCrash,
	"siteok":    PlrSiteok,
	"noshout":   PlrNoshout,
	"notitle":   PlrNotitle,
	"deleted":   PlrDeleted,
	"loadroom":  PlrLoadroom,
	"nowizlist": PlrNowizlist,
	"nodelete":  PlrNODELETE,
	"invstart":  PlrInvstart,
	"cryo":      PlrCRYO,
	"werewolf":  PlrWerewolf,
	"vampire":   PlrVampire,
	"it":        PlrIt,
	"chosen":    PlrChosen,
	"remort":    PlrRemort,
	"extract":   PlrExtract,
	"calibrate": 22, // custom flag used by emporium guard mobprogs
}

// hasPlrFlag checks if a player has a named PLR flag.
func hasPlrFlag(p *Player, flag string) bool {
	bit, ok := plrFlagMap[strings.ToLower(flag)]
	if !ok {
		return false
	}
	return p.Flags&(1<<uint(bit)) != 0
}

// IsTakeable returns true if the object has ITEM_WEAR_TAKE flag.
// C reads the object's own wear flags (CAN_WEAR(obj, ITEM_WEAR_TAKE));
// GetWearFlags covers both a prototype's flags and an instance override such
// as the one create_money writes (src/handler.c:1484-1486).
func (o *ObjectInstance) IsTakeable() bool {
	if o == nil {
		return false
	}
	wear := o.GetWearFlags()
	return wear[0]&1 != 0
}

// IsDrinkContainer returns true if the object is a drink container.
func (o *ObjectInstance) IsDrinkContainer() bool {
	if o.Prototype == nil {
		return false
	}
	return o.Prototype.TypeFlag == 9 // ITEM_DRINKCON = 9
}
