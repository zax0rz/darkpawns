package game

import (
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/parser"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/engine"
	"github.com/zax0rz/darkpawns/pkg/spells"
)

func init() {
	// Chunk 1: ninelives, normal_checker, whirlpool, couch, stableboy, tipster
	RegisterSpec("ninelives", specNineLives)
	RegisterSpec("normal_checker", specNormalChecker)
	RegisterSpec("whirlpool", specWhirlpool)
	RegisterSpec("couch", specCouch)
	RegisterSpec("stableboy", specStableboy)
	RegisterSpec("tipster", specTipster)

	// Chunk 2: rescuer, pissedalchemist, remorter, assassin, tattoo1, tattoo2
	RegisterSpec("rescuer", specRescuer)
	RegisterSpec("pissedalchemist", specPissedalchemist)
	RegisterSpec("remorter", specRemorter)
	RegisterSpec("assassin", specAssassin)
	RegisterSpec("tattoo1", specTattoo1)
	RegisterSpec("tattoo2", specTattoo2)

	// Chunk 3: tattoo3, eviltrade, identifier, tattoo4, evillead, little_boy
	RegisterSpec("tattoo3", specTattoo3)
	RegisterSpec("eviltrade", specEviltrade)
	RegisterSpec("identifier", specIdentifier)
	RegisterSpec("tattoo4", specTattoo4)
	RegisterSpec("evillead", specEvilLead)
	RegisterSpec("little_boy", specLittleBoy)

	// Chunk 4: ira, take_to_jail, jail, medusa, eq_thief, portal_room
	RegisterSpec("ira", specIra)
	RegisterSpec("take_to_jail", specTakeToJail)
	RegisterSpec("jail", specJail)
	RegisterSpec("medusa", specMedusa)
	RegisterSpec("eq_thief", specEqThief)
	RegisterSpec("portal_room", specPortalRoom)

	// Chunk 5: breed_killer, carrion, bat_room, bat, no_move_east, key_seller
	RegisterSpec("breed_killer", specBreedKiller)
	RegisterSpec("carrion", specCarrion)
	RegisterSpec("bat_room", specBatRoom)
	RegisterSpec("bat", specBat)
	RegisterSpec("no_move_east", specNoMoveEast)
	RegisterSpec("key_seller", specKeySeller)

	// Chunk 6: castle_guard_east, mindflayer, backstabber, teleporter, no_move_west, no_move_north
	RegisterSpec("castle_guard_east", specCastleGuardEast)
	RegisterSpec("mindflayer", specMindflayer)
	RegisterSpec("backstabber", specBackstabber)
	RegisterSpec("teleporter", specTeleporter)
	RegisterSpec("no_move_west", specNoMoveWest)
	RegisterSpec("no_move_north", specNoMoveNorth)

	// Chunk 7: never_die, no_move_south, chosen_guard, castle_guard_down, castle_guard_up, castle_guard_north, wall_guard_ns
	RegisterSpec("never_die", specNeverDie)
	RegisterSpec("no_move_south", specNoMoveSouth)
	RegisterSpec("chosen_guard", specChosenGuard)
	RegisterSpec("castle_guard_down", specCastleGuardDown)
	RegisterSpec("castle_guard_up", specCastleGuardUp)
	RegisterSpec("castle_guard_north", specCastleGuardNorth)
	RegisterSpec("wall_guard_ns", specWallGuardNS)
}

// ================================================================
// Helpers
// ================================================================

// isOwner checks if a player owns (or is a guest of) the house at roomVNum.
// C equivalent: is_owner() in spec_procs2.c:1844-1876
func isOwner(w *World, ch *Player, roomVNum int) bool {
	if ch.IsNPC() {
		return false
	}
	i := findHouse(w.HouseControl, roomVNum)
	if i < 0 {
		return false
	}
	h := w.HouseControl[i]
	if int64(ch.GetID()) == h.Owner {
		return true
	}
	for j := 0; j < h.NumOfGuests; j++ {
		if int64(ch.GetID()) == h.Guests[j] {
			return true
		}
	}
	return false
}

// isOwnerGrouped checks if a player is grouped with the house owner.
func isOwnerGrouped(w *World, ch *Player, roomVNum int) bool {
	if ch.GetFollowing() == "" {
		return false
	}
	leader, ok := w.GetPlayer(ch.GetFollowing())
	if !ok {
		return false
	}
	return isOwner(w, leader, roomVNum)
}

// tellFromMob ports the direct do_tell(mobile, target + message, ...) calls in
// the mobile specials through the same tell body and argument parser.
func tellFromMob(w *World, me *MobInstance, target *Player, msg string) {
	w.NPCCommandDirect(me, "tell", target.GetName()+" "+msg)
}

// mobName returns the display name for a mob — use ShortDesc for display.
func mobName(me *MobInstance) string {
	return me.GetShortDesc()
}

// ================================================================
// normal_checker — Sees non-immortals, jumps and attacks them
// ================================================================
func specNormalChecker(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// ch is nil during autonomous mob activity (MobileActivity); in the
	// original C (spec_procs2.c:162), ch IS the mob on that path, so these
	// guards are about the mob's own state (me), not a triggering player's.
	if cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 {
		return false
	}
	if me.GetFightingBody() != nil {
		return false
	}
	for _, pl := range w.GetPlayersInRoom(me.GetRoomVNum()) {
		if !pl.IsNPC() && pl.GetLevel() < LVL_IMMORT {
			Act(w, true, me, pl, nil, nil, "$n sees $N and jumps quite high!", "", ToNotVict)
			Act(nil, false, me, pl, nil, nil, "$n sees you and jumps high, right at you!", "", ToVict)
			if err := w.mobHit(me, pl); err != nil {
				slog.Warn("Attack failed in spec proc", "mob", me.GetName(), "error", err)
			}
			return true
		}
	}
	return false
}

// ================================================================
// whirlpool — Sucks players in and teleports them to random rooms 4600-4699
// ================================================================
// ================================================================
// ninelives — chest opener, then nine revives (src/spec_procs2.c:190-237)
// ================================================================
func specNineLives(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if me == nil {
		return false
	}
	if cmd != "" {
		if ch == nil {
			return false
		}
		// src/spec_procs2.c:195: (!AWAKE(ch) && GET_HIT(ch) > 0).
		if ch.GetPosition() <= combat.PosSleeping && ch.GetHP() > 0 {
			return false
		}
		// src/spec_procs2.c:202-207: skip_spaces, empty and strstr("chest")
		// gates. strstr is a substring test, so a trailing space still
		// matches, exactly like C.
		a := skipSpaces(arg)
		if a == "" {
			return false
		}
		if !strings.Contains(a, "chest") {
			return false
		}
		// src/spec_procs2.c:208-212: open/look/examine return TRUE with a
		// conditional hit; every other command falls to FALSE.
		if cmd != "open" && cmd != "look" && cmd != "examine" {
			return false
		}
		// src/spec_procs2.c:208: !IS_NPC(ch) && CAN_SEE(mobile, ch) &&
		// !PRF_NOHASSLE(ch). The player lane's ch is always a player.
		if !ch.IsNPC() && canSeeForPers(me, ch) && ch.GetFlags()&(1<<uint(PrfNohassle)) == 0 {
			if err := w.mobHit(me, ch); err != nil {
				slog.Warn("Attack failed in spec proc", "mob", me.GetName(), "error", err)
			}
		}
		return true
	}
	// src/spec_procs2.c:195, pulse lane: (!AWAKE(ch) && GET_HIT(ch) > 0).
	if me.GetPosition() <= combat.PosSleeping && me.GetHP() > 0 {
		return false
	}
	// src/spec_procs2.c:218: !FIGHTING(ch) || GET_HIT(ch) > 0.
	if me.GetFightingBody() == nil || me.GetHP() > 0 {
		return false
	}
	// src/spec_procs2.c:220: MAX_MOVE is the life counter, capped at 8.
	if maxMove := me.GetMaxMove(); maxMove > 0 {
		if maxMove > 8 {
			me.SetMovePool(me.GetMove(), 8)
		} else {
			me.SetMovePool(me.GetMove(), maxMove-1)
		}
		// src/spec_procs2.c:225: GET_HIT(ch) = GET_MAX_HIT(ch).
		me.SetHealth(me.GetMaxHP())
		// src/spec_procs2.c:227-234: stop both fights, then re-engage.
		if fighter := me.GetFightingBody(); fighter != nil {
			Act(w, true, me, fighter, nil, nil, "$n rises from the dead and keeps fighting!\n\n", "", ToRoom)
			if fighter.GetFightingBody() == me {
				stopFighter(fighter)
			}
			me.SetFightingBody(nil)
			if err := w.mobHit(me, fighter); err != nil {
				slog.Warn("Attack failed in spec proc", "mob", me.GetName(), "error", err)
			}
		}
		return true
	}
	return false
}

// stopFighter runs C stop_fighting (src/fight.c:230) on one body.
func stopFighter(body combat.Combatant) {
	switch b := body.(type) {
	case *Player:
		b.StopFighting()
	case *MobInstance:
		b.StopFighting()
	}
}

// specWhirlpool ports SPECIAL(whirlpool) (src/spec_procs2.c:244-275), assigned
// to mob vnum 12200 (spec_assign.c:342). C iterates the mob's room people and
// pulls every victim that is not PRF_NOHASSLE, not the mobile itself, and not
// an NPC; the destination draw is number(real_room(4600), real_room(4699)) —
// an integer over the vnum-sorted room-index (rnum) space, NOT over vnums —
// rejecting PRIVATE/GODROOM/DEATH/NOMOB rooms with an unbounded redraw loop.
// specWhirlpool is the player lane of SPECIAL(whirlpool), src/spec_procs2.c:244-275.
func specWhirlpool(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// C: if (mini_mud || !ch) return FALSE (src/spec_procs2.c:250). On the
	// mobile pulse C's ch is the whirlpool mob itself, never NULL, but the Go
	// pulse adapter passes a nil Player (callMobSpecSafely, mobact.go), so a
	// nil ch here must not decline: it is C's ch == mobile case. C then reads
	// world[ch->in_room], which is the mob's room on the pulse and the
	// commanding player's (same) room at command time (R5e).
	if w == nil || me == nil {
		return false
	}
	room := me.GetRoomVNum()
	if ch != nil {
		room = ch.GetRoomVNum()
	}
	return specWhirlpoolPulls(w, room)
}

// ================================================================
// couch — Mimic attacks when player looks at couch, ported from
// SPECIAL(couch) (src/spec_procs2.c:282-313). Object special: me is nil
// (see GetObjSpecForObject); ch->in_room is the looker's room.
// ================================================================
const mimicRoomVnum = 5798

func specCouch(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil {
		return false
	}
	// C: skip_spaces then strcmp(argument, "couch") — a trailing space fails
	// (src/spec_procs2.c:289-291).
	if (cmd != "look" && cmd != "examine") || skipSpaces(arg) != "couch" {
		return false
	}
	playerRoom := ch.GetRoomVNum()
	for _, obj := range w.GetItemsInRoom(playerRoom) {
		if !canSeeObject(ch, obj) || obj.GetKeywords() != "couch" {
			continue
		}
		w.ExtractObject(obj, playerRoom)
		// The move is C's char_from_room/char_to_room pair on the first
		// mob in the mimic home (newest-first people order).
		mimics := w.COrderedRoomMobs(mimicRoomVnum)
		if len(mimics) == 0 {
			continue
		}
		mimic := mimics[0]
		if err := w.MobTransfer(mimic, playerRoom); err != nil {
			slog.Warn("Couch mimic transfer failed", "mob", mimic.GetName(), "error", err)
		}
		Act(w, true, ch, nil, nil, nil,
			"Starved and needing food to make more pillows, the mimic attacks!\n\r", "", ToRoom)
		ch.SendMessage("Starved and needing food to make more pillows, the mimic attacks you!\n\r\n\r")
		if err := w.mobHit(mimic, ch); err != nil {
			slog.Warn("Attack failed in spec proc", "mob", mimic.GetName(), "error", err)
		}
		return true
	}
	return false
}

// ================================================================
// stableboy — Buy/list/stable/collect horses
// ================================================================
const horseVnum = 8021

// applyStableHorseState ports the initialisation C's stableboy applies to every
// horse it hands over — buy and collect use the same block
// (src/spec_procs2.c:348-360 and 431-445):
//
//	GET_EXP(horse) = 0;
//	IS_CARRYING_W(horse) = 1000;   /* Be certain that pets can't carry items */
//	IS_CARRYING_N(horse) = 100;
//	GET_MOVE(horse) = 230;
//	GET_MAX_MOVE(horse) = 230;
//
// The move pool is the mob's live points.move/max_move, not a side record: Go
// previously filed 230 only in Runtime.Horse and left the pool at read_mobile's
// 50, so bought horses were exhausted after a fraction of C's range.
func applyStableHorseState(horse *MobInstance) {
	if horse == nil {
		return
	}
	zeroExp := 0
	horse.mu.Lock()
	horse.Runtime.ExpOverride = &zeroExp
	horse.Runtime.CarriedWeight = 1000
	horse.Runtime.CarriedNumber = 100
	horse.mu.Unlock()
	horse.SetMovePool(230, 230)
}

func specStableboy(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil || ch.IsNPC() {
		return false
	}
	// C: skip_spaces then strcmp(argument, "horse") — a trailing space fails
	// (src/spec_procs2.c:323-325).
	a := skipSpaces(arg)

	switch cmd {
	case "list":
		tellFromMob(w, me, ch, "You can buy a horse for 300 gold coins.")
		return true

	case "buy":
		return specStableboyBuy(w, ch, me, a)
	case "stable":
		var horse *MobInstance
		if ch.IsMounted() {
			// Find the mount mob and unmount (C: world[ch->in_room].people, src/spec_procs2.c:373).
			for _, m := range w.COrderedRoomMobs(ch.GetRoom()) {
				if m.GetMountRider() == ch.Name {
					horse = m
					Unmount(ch, horse)
					horse.RemoveAffected(affMounted)
					ch.SetAffect(affMounted, false)
					break
				}
			}
		} else {
			// Find an unmounted mountable follower. C walks ch->followers
			// newest-first (src/spec_procs2.c:387-394). Fall back to C room
			// order for fixtures whose followers lack a FollowingSequence.
			for _, f := range w.OrderedGroupFollowers(ch.Name) {
				if m, ok := f.(*MobInstance); ok && m.GetRoom() == ch.GetRoom() && m.HasFlag("mountable") && !m.IsMountedMob() {
					horse = m
					break
				}
			}
			if horse == nil {
				for _, m := range w.COrderedRoomMobs(ch.GetRoom()) {
					if m.GetFollowing() == ch.Name && m.HasFlag("mountable") && !m.IsMountedMob() {
						horse = m
						break
					}
				}
			}
		}
		if horse == nil {
			tellFromMob(w, me, ch, "How do you expect to stable a mount, you don't have a mount!")
			return true
		}
		horse.RemoveAffected(affCharm)
		StopFollowerMob(w, horse)
		ch.MountRentTime = time.Now().Unix()
		ch.MountVNum = horse.VNum
		ch.MountCostDay = 5
		Act(w, false, horse, me, nil, nil, "$N takes $n out back to the stables.", "", ToRoom)
		w.ExtractMob(horse)
		tellFromMob(w, me, ch, fmt.Sprintf("I will take good care of 'em, for %d coins a day.", ch.MountCostDay))
		return true

	case "collect":
		if ch.MountVNum == 0 {
			tellFromMob(w, me, ch, "Hey now, you need to have stabled a mount to pick one up.")
			return true
		}
		rentDuration := time.Now().Unix() - ch.MountRentTime
		days := int(rentDuration / 86400)
		if days < 1 {
			days = 1
		}
		cost := ch.MountCostDay * days
		if cost > ch.GetGold() {
			tellFromMob(w, me, ch, fmt.Sprintf("Hey man, you can't afford the %d gold you need to get your mount outa' hock.", cost))
			return true
		}
		horse, err := w.spawnMobQuiet(ch.MountVNum, ch.GetRoom())
		if err != nil {
			tellFromMob(w, me, ch, "Sorry, we are unable to gather your mount, try back later.")
			MudLog("Mount not loaded in stable", MudlogBrief, LVL_GRGOD, true)
			return true
		}
		ch.MountVNum = 0
		ch.MountCostDay = 0
		ch.MountRentTime = 0
		horse.SetAffected(affCharm)
		Act(w, false, horse, me, nil, nil, "$N brings $n up from the stables out back.", "", ToRoom)
		AddFollowerMob(w, horse, ch)
		applyStableHorseState(horse)
		ch.SetGold(ch.GetGold() - cost)
		tellFromMob(w, me, ch, fmt.Sprintf("Here ya go pal, all patted down and ready to go... cost ya %d to keep 'em here.", cost))
		return true
	}
	return false
}

func specStableboyBuy(w *World, ch *Player, me *MobInstance, a string) bool {
	if a != "horse" {
		tellFromMob(w, me, ch, "Buy what, fine adventurer?")
		return true
	}
	if w.NumFollowers(ch.Name) >= ch.GetCha()/2 {
		sendToChar(ch, "You can't have any more followers!")
		return true
	}
	if ch.GetGold() < 300 {
		tellFromMob(w, me, ch, "You can't afford a mount!")
		return true
	}
	horse, err := w.spawnMobQuiet(horseVnum, ch.GetRoom())
	if err != nil {
		tellFromMob(w, me, ch, "Sorry we are all out of mounts at the moment, try again later.")
		return true
	}
	horse.SetAffected(affCharm)
	Act(w, false, horse, me, nil, nil, "$N brings $n up from the stables out back.", "", ToRoom)
	AddFollowerMob(w, horse, ch)
	applyStableHorseState(horse)
	ch.SetGold(ch.GetGold() - 300)
	tellFromMob(w, me, ch, "That'll be 300 coins, treat'er well")
	return true
}

// ================================================================
// tipster — Random tip messages on pulse
// ================================================================

// tipsterNumber is the tipster special's RNG seam, kept separate so a focused
// test can pin the C draw range without touching the process-wide stream.
var tipsterNumber = dprng.Number

// specTipster ports SPECIAL(tipster) (src/spec_procs2.c:464-520). C draws
// number(0, 50) on an autonomous pulse and speaks one of thirteen canned
// do_say lines (case 6 speaks two). C's ch is the host mob on that lane, so the
// gate and the say both use me; a nil ch from callMobSpecSafely is expected.
// The special is declared but never ASSIGNMOB'd (src/spec_assign.c:110), so its
// proof is this direct call, not the census.
func specTipster(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "" || me == nil {
		return false
	}
	if me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 {
		return false
	}
	if me.GetFightingBody() != nil {
		return false
	}

	switch tipsterNumber(0, 50) {
	case 0:
		w.npcSay(me, "For ansi color, type COLOR COMPLETE!")
	case 1:
		w.npcSay(me, "Wargs make a tasty meal if you CARVE their corpse.")
	case 2:
		w.npcSay(me, "AUTO EXIT will show you the exits for every room.")
	case 3:
		w.npcSay(me, "It's always safest to quit in the temple.")
	case 4:
		w.npcSay(me, "You're allowed to play up to 3 characters at once.")
	case 5:
		w.npcSay(me, "You can hire a mercenary by giving him 100 coins.")
	case 6:
		w.npcSay(me, "A bribe of a couple hundred coins will make a guard look the other way while you fight.")
		w.npcSay(me, "Guards will attack you if you fight in front of them.")
	case 7:
		w.npcSay(me, "Use the CONSIDER command!")
	case 8:
		w.npcSay(me, "If you don't like something, use the IDEA command.")
	case 9:
		w.npcSay(me, "If you see something out of place, use the BUG command.")
	case 10:
		w.npcSay(me, "If you see something spelled incorrectly, use the TYPO command.")
	case 11:
		w.npcSay(me, "Use an identify scroll on yourself to see your numerical statistics. (Available at your local magick shop.)")
	case 12:
		w.npcSay(me, "Check out HELP ALIAS to see how to abbreviate commands or do multiple commands at once.")
	}

	// C returns FALSE even when it speaks, letting the rest of
	// mobile_activity() continue with its normal AI work.
	return false
}

// ================================================================
// rescuer — a mob defends a fellow mob that's being attacked by a
// non-NPC, by attacking that attacker.
// Source: src/spec_procs2.c:523 SPECIAL(rescuer) — `ch` there is the mob
// itself during autonomous activity, and the proc scans for another NPC
// `i` fighting a non-NPC, then does `do_rescue(ch, GET_NAME(i), 0, 1)`
// (ch defends i). The Go port previously misread this as "rescue a
// player" and routed through the player-only doRescue(), which both
// diverged from the real behavior and crashed on the nil ch passed in
// during autonomous ticks.
// ================================================================
func specRescuer(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if me == nil || cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 {
		return false
	}
	if mobRescuerIsReciprocallyFighting(w, me) {
		return false
	}

	// C: SPECIAL(rescuer) walks world[ch->in_room].people newest-first (src/spec_procs2.c:535).
	allies := w.COrderedRoomMobs(me.GetRoomVNum())
	for _, ally := range allies {
		if ally == nil || ally.GetID() == me.GetID() || ally.GetFightingBody() == nil {
			continue
		}
		// C's GET_MOB_SPEC(i) != rescuer gate is on the ally, not on the
		// rescuer. A second rescuer may therefore be selected only when it is
		// assigned some other procedure (or no procedure at all).
		if MobSpecAssign[ally.GetVNum()] == "rescuer" {
			continue
		}
		// src/spec_procs2.c:534: `!IS_NPC(FIGHTING(i))` only — C checks the
		// opponent is a player, not its room, so a fleeing victim still
		// draws the rescue attempt.
		if _, ok := combatPlayer(ally.GetFightingBody()); !ok {
			continue
		}
		// SPECIAL(rescuer) unconditionally returns TRUE after calling
		// do_rescue(), including when do_rescue rejects its short-description
		// argument or its 1-in-101 success roll.
		w.NPCCommandDirect(me, "rescue", ally.GetName(), 1)
		return true
	}
	return false
}

// mobRescuerIsReciprocallyFighting implements the exact early return in
// src/spec_procs2.c:528-529. C rejects the special only when the rescuer's
// current opponent points back at it; a one-way/stale FIGHTING pointer still
// reaches do_rescue and is then cleared by that procedure.
func mobRescuerIsReciprocallyFighting(w *World, me *MobInstance) bool {
	target := me.GetFightingBody()
	return target != nil && target.GetFightingBody() == me
}

// mobRescueVictim resolves a name the way an NPC command body does: C parses
// the argument with one_argument (fill words skipped, lowercased —
// src/interpreter.c:1267) and resolves the result with get_char_room_vis
// (src/handler.c:1277-1300). SPECIAL(rescuer) passes GET_NAME(ally) and the
// shopkeeper slap passes GET_NAME(attacker), so an article-leading short
// description such as "a guard trainee" looks for the keyword "a" and
// usually finds nobody, while "the keeper" skips "the" and resolves
// "keeper".
func mobRescueVictim(w *World, me *MobInstance, name string) combat.Combatant {
	arg, _ := oneArgument(name)
	if arg == "" {
		return nil
	}
	t, ok := w.resolveCharInRoomAt(me, me.GetRoomVNum(), arg)
	if !ok {
		return nil
	}
	return t.Combatant
}

// ================================================================
// pissedalchemist — reveals its secret, then attacks nearby players.
// Source: src/spec_procs2.c:546-590.
// ================================================================
func specPissedalchemist(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if me == nil || cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 || me.GetFightingBody() != nil {
		return false
	}
	players := w.GetPlayersInRoom(me.GetRoomVNum())
	// src/spec_procs2.c:556: `cont` holds only for a non-NPC below
	// LEVEL_IMMORT (src/structs.h:620-621); an immortals-only room returns
	// FALSE before any say or swing.
	cont := false
	for _, player := range players {
		if player.GetLevel() < lvlImmort {
			cont = true
			break
		}
	}
	if !cont {
		return false
	}
	if me.GetAlignment() != -69 {
		me.SetAlignment(-69)
		w.NPCCommandDirect(me, "say", "So, finally come to steal my secret!?!")
		w.NPCCommandDirect(me, "say", "The secret of the Philosopher's Stone!?!")
		return false
	}
	w.NPCCommandDirect(me, "say", "Well -- Ya can't have it!! Die!!!")
	for _, player := range players {
		if player.Class == ClassMageUser {
			if err := w.mobHit(me, player); err != nil {
				slog.Warn("Pissed alchemist attack failed", "mob", me.GetName(), "target", player.GetName(), "error", err)
			}
			return true
		}
	}
	if len(players) > 0 {
		if err := w.mobHit(me, players[0]); err != nil {
			slog.Warn("Pissed alchemist attack failed", "mob", me.GetName(), "target", players[0].GetName(), "error", err)
		}
		return true
	}
	me.SetMobFlag(MobFlagAggressive)
	return true
}

// ================================================================
// remorter — Remort info NPC, random tips on pulse, can buy remort
// ================================================================
func specRemorter(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// C's SPECIAL(remorter) is a player-command procedure. Its autonomous
	// invocation exits at IS_NPC(ch), so a nil actor must not draw RNG either.
	if ch == nil || ch.IsNPC() {
		return false
	}

	switch cmd {
	case "buy", "list":
		remorterTell(w, me, ch, "Type REMORT to remort!")
		return true
	case "remort":
		if ch.GetLevel() < LVL_IMMORT-1 {
			remorterTell(w, me, ch, fmt.Sprintf("You can't remort until level %d!\r\n", LVL_IMMORT-1))
			return true
		}
		if ch.GetLevel() >= LVL_IMMORT {
			remorterTell(w, me, ch, "Immortals cannot remort!\r\n")
			return true
		}
		if ch.GetGold() < 60000 {
			remorterTell(w, me, ch, fmt.Sprintf("It costs %d gold to work my magicks.", 60000))
			return true
		}
		if ch.Equipment != nil && len(ch.Equipment.GetEquippedItems()) > 0 {
			SendToChar(ch, "You must come unto me naked, wearing only thy old body.\r\n")
			return true
		}

		remortPlayer(ch)
		remorterTell(w, me, ch, "Enjoy your new life...")
		SendToChar(ch, "The remorter moves his hands over your eyes, closing them with a touch.\r\nColors spiral in your sight... You open your eyes, feeling refreshed.\r\n")
		return true
	default:
		return false
	}
}

// remorterTell is the C do_tell(mobile, ...) path used by SPECIAL(remorter).
// Keeping the mob as the act() actor preserves the player-facing name and
// punctuation of a native NPC tell while sending only to the command actor.
func remorterTell(w *World, me *MobInstance, ch *Player, msg string) {
	tellFromMob(w, me, ch, msg)
}

// remortPlayer is the successful body of SPECIAL(remorter), following
// src/spec_procs2.c:728-840.  Keep the state transition here, after all entry
// gates, so failed remort commands cannot consume RNG or mutate the player.
func remortPlayer(ch *Player) {
	oldClass := ch.GetClass()
	newClass := remorterClass(oldClass, ch.GetRace())

	ch.SetPlrFlag(PlrIt, false)
	ch.SetPlrFlag(PlrVampire, false)
	ch.SetPlrFlag(PlrWerewolf, false)
	ch.SetAffect(affVampire, false)
	ch.SetAffect(affWerewolf, false)

	// The live Go path stores spell effects in ActiveAffects. MasterAffects is
	// the compatibility path for older affect callers; unwind its direct
	// modifiers before dropping the records, matching C affect_remove().
	clearRemortAffects(ch)

	ch.SetGold(ch.GetGold() - 60000)
	ch.SetClass(newClass)
	ch.SetLevel(1)
	ch.SetExp(1)
	// src/spec_procs2.c:757: `GET_WIMP_LEV(ch) = 0`.
	ch.WimpLevel = 0

	ch.SetMaxHP(number(30, 40))
	ch.SetMaxMana(100 + number(20, 30))
	ch.SetHP(ch.GetMaxHP())
	ch.SetMana(ch.GetMaxMana())
	ch.SetMove(ch.GetMaxMove())

	// C removes tattoo modifiers before its two remort stat adjustments.
	TattooAf(ch, false)
	stat := firstRemortAdjust(ch)
	secondRemortAdjust(ch, stat)

	ch.SetPlrFlag(PlrRemort, true)
	if ch.SkillManager != nil {
		for _, skill := range ch.SkillManager.GetAllSkills() {
			ch.SkillManager.ForgetSkill(skill.Name)
		}
	}
	setRemortSkills(ch, newClass)
	if ch.GetRace() == RaceKender {
		ch.SetSkill(SkillSteal, 45)
	}
	if ch.GetRace() == RaceMinotaur {
		ch.SetSkill(SkillHeadbutt, 45)
	}
	ch.SetPractices(10)

	TattooAf(ch, true)
	// Rebuild effective abilities after base remort adjustments and the
	// old-tattoo removal/new-tattoo application (src/spec_procs2.c:942).
	// C advance_level() raises maxima but does not heal the current pools;
	// the remorter set them immediately before this call.
	ch.AffectTotal() // src/spec_procs2.c:942
	MudLog("Due to remorting:", MudlogBrief, LVL_IMMORT, true)
	ch.AdvanceLevel()
}

func clearRemortAffects(ch *Player) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	for _, affect := range ch.MasterAffects {
		if affect == nil {
			continue
		}
		switch affect.Location {
		case engine.ApplyStr:
			ch.Stats.Str -= affect.Modifier
		case engine.ApplyDex:
			ch.Stats.Dex -= affect.Modifier
		case engine.ApplyInt:
			ch.Stats.Int -= affect.Modifier
		case engine.ApplyWis:
			ch.Stats.Wis -= affect.Modifier
		case engine.ApplyCon:
			ch.Stats.Con -= affect.Modifier
		case engine.ApplyCha:
			ch.Stats.Cha -= affect.Modifier
		case engine.ApplyMana:
			ch.MaxMana -= affect.Modifier
		case engine.ApplyHit:
			ch.MaxHealth -= affect.Modifier
		case engine.ApplyMove:
			ch.MaxMove -= affect.Modifier
		case engine.ApplyAC:
			ch.AC += affect.Modifier
		case engine.ApplyHitroll:
			ch.Hitroll -= affect.Modifier
		case engine.ApplyDamroll:
			ch.Damroll -= affect.Modifier
		case engine.ApplySavingPara, engine.ApplySavingRod, engine.ApplySavingPetri, engine.ApplySavingBreath, engine.ApplySavingSpell:
			index := affect.Location - engine.ApplySavingPara
			if index >= 0 && index < len(ch.SavingThrows) {
				ch.SavingThrows[index] -= affect.Modifier
			}
		}
		ch.Affects &^= affect.Bitvector
	}
	ch.ActiveAffects = nil
	ch.MasterAffects = nil
	ch.Affects = 0
}

func remorterClass(class, race int) int {
	switch class {
	case ClassWarrior, ClassPaladin, ClassRanger:
		if race == RaceHuman || race == RaceElf || race == RaceDwarf {
			return ClassPaladin
		}
		return ClassRanger
	case ClassCleric:
		return ClassAvatar
	case ClassThief:
		return ClassAssassin
	case ClassMageUser:
		return ClassMagus
	case ClassPsionic:
		return ClassMystic
	default:
		return class
	}
}

const (
	remortStatDefault = iota
	remortStatCon
	remortStatStr
	remortStatWis
	remortStatInt
	remortStatDex
	remortStatCha
)

func firstRemortAdjust(ch *Player) int {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if ch.Stats.Con < 17 {
		ch.Stats.Con += 2
		return remortStatCon
	}
	if ch.Stats.Str < 17 {
		ch.Stats.Str += 2
		return remortStatStr
	}
	if ch.Stats.Wis < 17 {
		ch.Stats.Wis += 2
		return remortStatWis
	}
	if ch.Stats.Int < 17 {
		ch.Stats.Int += 2
		return remortStatInt
	}
	if ch.Stats.Dex < 17 {
		ch.Stats.Dex += 2
		return remortStatDex
	}
	if ch.Stats.Cha < 17 {
		ch.Stats.Cha += 2
		return remortStatCha
	}
	return remortStatDefault
}

func secondRemortAdjust(ch *Player, adjusted int) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if ch.Stats.Str == 18 && adjusted != remortStatStr && ch.Stats.StrAdd < 100 {
		if ch.Stats.StrAdd != 0 {
			ch.Stats.StrAdd += 20
		} else {
			ch.Stats.StrAdd = 20
		}
	}

	// GET_ORIG_CON is not separately persisted by the Go Player model. On a
	// fresh character it equals real CON; the visible real-stat adjustment is
	// therefore only made by firstRemortAdjust, just as in C.
	if ch.Stats.Con < 18 && adjusted != remortStatCon {
		return
	}
	if ch.Stats.Str < 18 && adjusted != remortStatStr {
		ch.Stats.Str++
		return
	}
	if ch.Stats.Wis < 18 && adjusted != remortStatWis {
		ch.Stats.Wis++
		return
	}
	if ch.Stats.Int < 18 && adjusted != remortStatInt {
		ch.Stats.Int++
		return
	}
	if ch.Stats.Dex < 18 && adjusted != remortStatDex {
		ch.Stats.Dex++
		return
	}
	if ch.Stats.Cha < 18 && adjusted != remortStatCha {
		ch.Stats.Cha++
		return
	}

	// If every stat path is exhausted, C uses the bonus adjustment to turn
	// off thirst first, then hunger. Keep both the named fields and the
	// persisted condition array synchronized.
	if ch.Conditions[CondThirst] != -1 {
		ch.Conditions[CondThirst] = -1
		ch.Thirst = -1
		return
	}
	if ch.Conditions[CondFull] != -1 {
		ch.Conditions[CondFull] = -1
		ch.Hunger = -1
		return
	}
}

func setRemortSkills(ch *Player, class int) {
	setSkill := func(num, level int) {
		name := SkillStorageName(num)
		if name != "" {
			ch.SetSkill(name, level)
		}
	}

	switch class {
	case ClassMageUser:
		setSkill(spells.SpellMagicMissile, 20)
		setSkill(spells.SpellAcidBlast, 20)
	case ClassMagus:
		setSkill(spells.SpellMagicMissile, 40)
		setSkill(spells.SpellAcidBlast, 40)
	case ClassCleric:
		setSkill(spells.SpellCureLight, 20)
		setSkill(spells.SpellArmor, 20)
	case ClassAvatar:
		setSkill(spells.SpellCureLight, 40)
		setSkill(spells.SpellArmor, 40)
	case ClassWarrior:
		ch.SetSkill(SkillKick, 20)
	case ClassPaladin, ClassRanger:
		ch.SetSkill(SkillKick, 40)
	case ClassPsionic, ClassMystic:
		setSkill(spells.SpellMindPoke, 20)
	case ClassThief, ClassAssassin:
		ch.SetSkill(SkillSneak, 20)
		ch.SetSkill(SkillHide, 10)
		ch.SetSkill(SkillSteal, 30)
		ch.SetSkill(SkillBackstab, 20)
		ch.SetSkill(SkillPickLock, 20)
		ch.SetSkill("track", 20)
	}
}

// ================================================================
// assassin — Room-based assassin shop
// ================================================================
// C: src/spec_procs2.c:845-928, assigned by ASSIGNROOM(8114, assassin).
// The C procedure uses the next internal room index as its hidden roster;
// room vnums are contiguous in the authoritative world here, so room 8115
// is the corresponding Go room. It is a room special, not a mob special.
func specAssassin(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || ch == nil || me != nil {
		return false
	}

	rosterRoom := ch.GetRoomVNum() + 1
	switch cmd {
	case "list":
		sendToChar(ch, "To hire an assassin: hire <assassin> <victim>")
		sendToChar(ch, "Available assassins are:")
		for _, member := range assassinRoster(w, rosterRoom) {
			sendToChar(ch, fmt.Sprintf("%8d - %s", memberLevel(member)*1000, memberName(member)))
		}
		return true
	case "hire":
		first, second := twoAssassinArguments(arg)
		if first == "" {
			sendToChar(ch, "Hire who?")
			return true
		}

		assassin := findAssassinRosterMember(w, rosterRoom, first)
		if assassin == nil {
			sendToChar(ch, "There is nobody called that!")
			return true
		}
		if player, ok := assassin.(*Player); ok {
			sendToChar(player, "GET THE HELL OUT OF THAT ROOM, NOW !!!")
			MudLog(fmt.Sprintf("%s is in the assassin store room.", player.GetName()), MudlogBrief, LVL_IMMORT, true)
			sendToChar(ch, "You can't hire players.")
			return true
		}
		assassinMob, ok := assassin.(*MobInstance)
		if !ok {
			return true
		}
		if second == "" {
			sendToChar(ch, "Whom do you want to assassinate?")
			return true
		}

		price := memberLevel(assassin) * 1000
		if ch.GetGold() < price {
			sendToChar(ch, "You don't have enough gold!")
			return true
		}

		victim := findVisibleAssassinVictim(w, assassinMob, second)
		if victim == nil {
			sendToChar(ch, "Our underground doesn't know the whereabouts of the victim!")
			return true
		}
		if victim.GetLevel() < 5 {
			sendToChar(ch, "We cannot lower ourselves to such easy prey.")
			return true
		}

		ch.SetGold(ch.GetGold() - price)
		hired, err := w.spawnMobQuiet(assassinMob.GetVNum(), ch.GetRoom())
		if err != nil {
			slog.Error("assassin hire failed to spawn mob", "vnum", assassinMob.GetVNum(), "error", err)
			return true
		}
		hired.SetMobFlag(MobFlagHunter)
		// spec_procs2.c:893-907: get_player_vis found a player, so the hired
		// assassin's prey has an id number and set_hunting logs first.
		w.SetHuntingTarget(hired, victim)
		sendToChar(ch, "We cannot contact you if the job succeeds or not...security, you know.")
		Act(w, false, ch, hired, nil, nil, "$n hires $N for a job.", "", ToRoom)
		MudLog(fmt.Sprintf("%s hires %s to kill %s.\r\n", ch.GetName(), hired.GetName(), victim.GetName()), MudlogBrief, LVL_IMMORT, true)
		return true
	default:
		return false
	}
}

func twoAssassinArguments(arg string) (string, string) {
	fields := strings.Fields(arg)
	if len(fields) == 0 {
		return "", ""
	}
	if len(fields) == 1 {
		return fields[0], ""
	}
	return fields[0], fields[1]
}

// assassinRoster returns room occupants in C's world[as_loc].people order
// (newest arrival first).
func assassinRoster(w *World, roomVNum int) []Actor {
	return w.actChar(roomVNum)
}

func findAssassinRosterMember(w *World, roomVNum int, name string) Actor {
	ordinal := GetNumber(&name)
	if ordinal == 0 {
		return nil
	}
	matches := 0
	for _, member := range assassinRoster(w, roomVNum) {
		if !isnameWithAbbrevs(name, assassinMemberKeywords(member)) {
			continue
		}
		matches++
		if matches == ordinal {
			return member
		}
	}
	return nil
}

func assassinMemberKeywords(member Actor) string {
	switch value := member.(type) {
	case *Player:
		return value.GetName()
	case *MobInstance:
		return charKeywords(value)
	default:
		return ""
	}
}

func memberLevel(member Actor) int {
	switch value := member.(type) {
	case *Player:
		return value.GetLevel()
	case *MobInstance:
		return value.GetLevel()
	default:
		return 0
	}
}

func memberName(member Actor) string {
	if member == nil {
		return ""
	}
	return member.GetName()
}

func findVisibleAssassinVictim(w *World, assassin *MobInstance, name string) *Player {
	for _, player := range w.GetAllPlayers() {
		if strings.EqualFold(player.GetName(), name) && canSee(assassin, player) {
			return player
		}
	}
	return nil
}

// ================================================================
// tattoo1 — Buy one of the tattooist's five tattoos.
// C: src/spec_procs2.c:927-1008, src/constants.c:1416-1433
// ================================================================

type tattooOffer struct {
	number      int
	price       int
	name        string
	description string
}

var tattoo1Offers = [...]tattooOffer{
	{number: TattooDragon, price: 30666, name: "of a green dragon", description: "grow stronger and hit harder"},
	{number: TattooTribal, price: 3000, name: "in a tribal design", description: "increase your dexterity"},
	{number: TattooEagle, price: 10000, name: "of a screaming eagle", description: "move like the wind"},
	{number: TattooFox, price: 3000, name: "of a fox", description: "gain the intelligence of the fox"},
	{number: TattooOwl, price: 3000, name: "of an owl", description: "gain the wisdom of the owl"},
}

func sendTattooList(ch *Player, offers []tattooOffer) {
	ch.SendMessage("To buy a tattoo: BUY <number of tattoo>.\r\n")
	ch.SendMessage("Available tattoos are:\r\n")
	for i, offer := range offers {
		ch.SendMessage(fmt.Sprintf("[%d] - (%d) tattoo %s : %s\r\n", i, offer.price, offer.name, offer.description))
	}
}

func parseTattooChoice(ch *Player, arg string, offerCount int) (int, bool) {
	arg = skipSpaces(arg)
	if arg == "" {
		sendToChar(ch, "Buy what number?")
		return 0, false
	}
	if arg[0] < '0' || arg[0] > '9' {
		sendToChar(ch, "Buy by number!")
		return 0, false
	}
	choice := atoi(arg)
	// C (spec_procs2.c:989/1044) only rejects choice >= num_tats; a negative
	// choice — reachable when a huge token overflows atoi — indexes tats[choice]
	// out of bounds, which is undefined behaviour. The port must not reproduce
	// UB as a crash (R1a), so treat it as invalid.
	if choice < 0 || choice >= offerCount {
		sendToChar(ch, "Buy by number!")
		return 0, false
	}
	return choice, true
}

func specTattoo1(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil || ch.IsNPC() {
		return false
	}

	switch strings.ToLower(cmd) {
	case "list":
		sendTattooList(ch, tattoo1Offers[:])
		return true
	case "buy":
		if me == nil {
			return false
		}
		if ch.Tattoo != TattooNone {
			tellFromMob(w, me, ch, "Your magickal center is already tattooed. Get a new arm or get rid of that tattoo then come back.")
			return true
		}

		choice, ok := parseTattooChoice(ch, arg, len(tattoo1Offers))
		if !ok {
			return true
		}

		offer := tattoo1Offers[choice]
		if ch.GetGold() < offer.price {
			tellFromMob(w, me, ch, "You look a little short on the price there, kid.")
			return true
		}

		giveTattoo(w, ch, me, offer)
		return true
	}
	return false
}

// giveTattoo is the give_tat() helper shared by the C tattoo procedures.
// The position assignment followed by update_pos is intentional: a healthy
// player ends standing even though give_tat briefly assigns POS_STUNNED.
func giveTattoo(w *World, ch *Player, me *MobInstance, offer tattooOffer) {
	ch.SetGold(ch.GetGold() - offer.price)
	ch.Tattoo = offer.number
	Act(w, true, me, ch, nil, nil, "$n starts to work on $N's tattoo...", "", ToNotVict)
	Act(w, true, me, ch, nil, nil, "A ghastly scream is ripped from $N's lips just before $E blacks out.", "", ToNotVict)
	Act(nil, true, me, ch, nil, nil, "$n starts to work on your tattoo...", "", ToVict)
	ch.SendMessage("The pain is incredible; it seems to eat into your soul.\r\nA scream is ripped from your lips...\r\n")
	w.doGenComm(ch, me, "shout", "Arrrrrrrrrgggggggghhhh!")
	ch.SendMessage("You black out.\r\n")
	ch.SetPosition(combat.PosStunned)
	updatePosFromHP(ch, ch.GetHP())
	TattooAf(ch, true)
	// src/spec_procs2.c:942: `affect_total(ch)` runs right after
	// `tattoo_af(ch, TRUE)` in C's give_tat (shared by tattoo1-4).
	ch.AffectTotal()
}

// ================================================================
// tattoo2 — Buy one of the monk tattooist's four tattoos.
// C: src/spec_procs2.c:1010-1072, src/constants.c:1416-1433
// ================================================================

var tattoo2Offers = [...]tattooOffer{
	{number: TattooTiger, price: 14000, name: "of a leaping tiger", description: "the nimbleness and stamina of the tiger"},
	{number: TattooHeart, price: 17000, name: "of a heart", description: "live longer through trust in your heart"},
	{number: TattooStar, price: 17000, name: "of a star", description: "gain the magic of the stars"},
	{number: TattooJyhadi, price: 19000, name: "of the symbol of the Jyhad", description: "the power of fighting a holy war"},
}

func specTattoo2(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil {
		return false
	}

	switch strings.ToLower(cmd) {
	case "list":
		sendTattooList(ch, tattoo2Offers[:])
		return true
	case "buy":
		if ch.IsNPC() {
			return false
		}
		choice, ok := parseTattooChoice(ch, arg, len(tattoo2Offers))
		if !ok {
			return true
		}
		if me == nil {
			return false
		}
		if ch.Tattoo != TattooNone {
			tellFromMob(w, me, ch, "Your magickal center is already tattooed. Your tattoo... is enough magick for such as yourself.")
			return true
		}

		offer := tattoo2Offers[choice]
		if ch.GetGold() < offer.price {
			tellFromMob(w, me, ch, "Without more coins, I can give no wisdom.")
			return true
		}

		giveTattoo(w, ch, me, offer)
		return true
	}
	return false
}

// ================================================================
// tattoo3 — Buy one of the tattoo artist's four tattoos.
// C: src/spec_procs2.c:1075-1137, src/constants.c:1416-1433
// ================================================================

var tattoo3Offers = [...]tattooOffer{
	{number: TattooEye, price: 18000, name: "of an open eye", description: "see that which is normally unseen"},
	{number: TattooSwords, price: 20000, name: "of crossed swords", description: "miss less and hit harder"},
	{number: TattooShip, price: 11000, name: "of a ship", description: "gain the ability of movement over water"},
	{number: TattooMom, price: 15000, name: "of the word 'MOM'", description: "the wisdom of your elders"},
}

func specTattoo3(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil {
		return false
	}

	switch strings.ToLower(cmd) {
	case "list":
		sendTattooList(ch, tattoo3Offers[:])
		return true
	case "buy":
		if ch.IsNPC() {
			return false
		}
		choice, ok := parseTattooChoice(ch, arg, len(tattoo3Offers))
		if !ok {
			return true
		}
		if me == nil {
			return false
		}
		if ch.Tattoo != TattooNone {
			tellFromMob(w, me, ch, "Your mathickal thenter is awready tattooed. Your tattoo... ith enough mathick for such as yoursewf.")
			return true
		}

		offer := tattoo3Offers[choice]
		if ch.GetGold() < offer.price {
			tellFromMob(w, me, ch, "You don't have enough cash, hot stuff.")
			return true
		}

		giveTattoo(w, ch, me, offer)
		return true
	}
	return false
}

// identifierValCost reproduces val_cost() from src/spec_procs2.c:1179-1191.
// The magic surcharge is part of the C helper even though the first proof
// vehicle uses an ordinary loaf of bread.
func identifierValCost(obj *ObjectInstance) int {
	if obj == nil {
		return 1
	}
	cost := obj.GetCost()
	price := cost / 10
	if cost >= 5000 {
		price = int(float64(cost) * 0.14)
	}
	if obj.HasExtraFlag(0, itemExtraMagic) {
		price += cost / 20
	}
	if price < 1 {
		return 1
	}
	return price
}

// specIdentifier is the identifier mob special.
// C: src/spec_procs2.c:1193-1280. The unusual give syntax is intentional:
// the procedure only consumes "give <object> <identifier-keyword>" and lets
// normal do_give handle every other form.
func specIdentifier(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil || me == nil {
		return false
	}

	switch strings.ToLower(cmd) {
	case "list":
		tellFromMob(w, me, ch, "Just read the sign!")
		return true
	case "value":
		arg = skipSpaces(arg)
		if arg == "" {
			tellFromMob(w, me, ch, "Value what?")
			return true
		}
		obj, ok := w.ResolveObjectInInventory(ch, arg)
		if !ok {
			tellFromMob(w, me, ch, "You don't seem to have that.")
			return true
		}
		tellFromMob(w, me, ch, fmt.Sprintf("I'll identify that fully for about %d coins.", identifierValCost(obj)))
		return true
	case "give":
		if skipSpaces(arg) == "" {
			return false
		}
		objName, rest := oneArgument(arg)
		targetName, _ := oneArgument(rest)
		if objName == "" || targetName == "" || !isnameWithAbbrevs(targetName, charKeywords(me)) {
			return false
		}
		obj, ok := w.ResolveObjectInInventory(ch, objName)
		if !ok {
			return false
		}

		price := identifierValCost(obj)
		if ch.GetGold() < price {
			tellFromMob(w, me, ch, fmt.Sprintf("That's a fine item, but I'll need %d coins from you to id it.. and you're a little short..", price))
			tellFromMob(w, me, ch, "Keep it until you get the gold.")
			return true
		}

		ch.SetGold(ch.GetGold() - price)
		Act(nil, false, ch, me, obj, nil, "You give $p to $N.", "", ToChar)
		Act(nil, false, ch, me, obj, nil, "$n gives you $p.", "", ToVict)
		Act(w, true, ch, me, obj, nil, "$n gives $p to $N.", "", ToNotVict)
		Act(w, true, me, nil, nil, nil, "$n studies it carefully, comparing it to ancient texts,\r\nweighing it on scales, and chanting a number of odd spells over its surface.", "", ToRoom)
		Act(nil, false, me, ch, obj, nil, "Finally looking up, you give $p back to $N.", "", ToChar)
		Act(nil, false, me, ch, obj, nil, "Finally looking up, $n gives you back $p.", "", ToVict)
		Act(w, true, me, ch, obj, nil, "Finally looking up, $n gives back $p to $N.", "", ToNotVict)
		Act(nil, false, ch, me, obj, nil, "$N touches your forehead, and knowledge fills your mind.", "", ToChar)
		Act(nil, false, ch, me, obj, nil, "You touch $n gently on the forehead.", "", ToVict)
		Act(w, true, ch, me, obj, nil, "$N touches $n gently on the forehead.", "", ToNotVict)
		ch.SendMessage("\r\n")
		// src/spec_procs2.c:1275: `spell_identify(LEVEL_IMMORT, ...)` — the
		// cast level is LVL_IMMORT (31), not the customer's own level.
		spells.CallMagic(ch, nil, obj, spells.SpellIdentify, lvlImmort, spells.CastSpell, w)
		return true
	}
	return false
}

// ================================================================
// eviltrade — accepts or refuses player gifts
// ================================================================
func specEviltrade(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || ch == nil || me == nil || ch.IsNPC() || cmd != "give" {
		return false
	}
	if skipSpaces(arg) == "" {
		return false
	}
	objName, rest := oneArgument(arg)
	targetName, _ := oneArgument(rest)
	if objName == "" || targetName == "" || !isCName(targetName, charKeywords(me)) {
		return false
	}
	obj, found := w.ResolveObjectInInventory(ch, objName)
	if !found {
		return false
	}
	if obj.GetVNum() != 13111 {
		tellFromMob(w, me, ch, "Don't give me that crap.")
		return true
	}
	if ch.GetAlignment() > 0 {
		tellFromMob(w, me, ch, "Get lost, goody-goody.")
		return true
	}
	if err := w.MoveObjectToMobInventoryFront(obj, me); err != nil {
		slog.Error("eviltrade could not take the gold watch", "player", ch.GetName(), "mob", me.GetName(), "error", err)
		return false
	}
	tellFromMob(w, me, ch, "eneeswseswseswseswsesw")
	return true
}

// ================================================================
// tattoo4 — Buy one of the sleazy tattoo artist's three tattoos.
// C: src/spec_procs2.c:1282-1340, src/constants.c:174-193,1416-1433
// ================================================================

var tattoo4Offers = [...]tattooOffer{
	{number: TattooWorm, price: 25000, name: "of an ice worm", description: "hit with the fierceness of the remorhaz"},
	{number: TattooDragon, price: 30666, name: "of a green dragon", description: "grow stronger and hit harder"},
	{number: TattooSkull, price: 18000, name: "of a flaming skull", description: "summon a flaming skull to aid against thy enemies."},
}

func specTattoo4(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// C has no IS_NPC gate here (src/spec_procs2.c:1282-1340); Player.IsNPC()
	// is always false, so the gate was dead text (R4).
	if ch == nil || me == nil {
		return false
	}

	switch strings.ToLower(cmd) {
	case "list":
		sendTattooList(ch, tattoo4Offers[:])
		return true
	case "buy":
		choice, ok := parseTattooChoice(ch, arg, len(tattoo4Offers))
		if !ok {
			return true
		}
		if ch.Tattoo != TattooNone {
			tellFromMob(w, me, ch, "Get outta here, punk, you already have one. ")
			return true
		}

		offer := tattoo4Offers[choice]
		if ch.GetGold() < offer.price {
			tellFromMob(w, me, ch, "You don't have enough gold, get outta here!")
			return true
		}
		giveTattoo(w, ch, me, offer)
		return true
	}
	return false
}

// ================================================================
// evillead — SPECIAL(evillead) (src/spec_procs2.c:1342-1388) (DP-1485).
// C declares obj = NULL (:1345) and never fetches it: unlike eviltrade
// (:1149-1152) there is no get_obj_in_list_vis call. Every give that
// passes the argument and target gates (:1349-1353) then meets
// `if (!obj) return(FALSE)` (:1354-1355), and every other path returns
// FALSE too, with no output and no state change. The junk, goody-goody
// and trapdoor arms after it are unreachable in C, so the faithful port
// returns false and the give proceeds normally (R1/R4). Zach ruled the
// Go must match C (2026-11-18).
// ================================================================
func specEvilLead(_ *World, _ *Player, _ *MobInstance, _ string, _ string) bool {
	return false
}

// ================================================================
// little_boy — Random exclamation, ported from SPECIAL(little_boy)
// (src/spec_procs2.c:1391-1403). C has no give/note exchange; the
// flower logic (and littleBoyVnum) was invented (R4).
// ================================================================
func specLittleBoy(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if me == nil || ch != nil || cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 || me.IsFighting() {
		return false
	}
	if number(0, 10) == 0 {
		Act(w, false, me, nil, nil, nil, "$n exclaims, 'Don't let the bad man hurt me, mommy!", "", ToRoom)
		return true
	}
	return false
}

// ================================================================
// ira — Exclaims at the first player, ported from SPECIAL(ira)
// (src/spec_procs2.c:1405-1425). No RNG, no CAN_SEE check, no
// invented warning (R4).
// ================================================================
func specIra(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if me == nil || ch != nil || cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 || me.IsFighting() {
		return false
	}
	for _, pl := range w.GetPlayersInRoom(me.GetRoomVNum()) {
		if pl.GetFlags()&(1<<uint(PrfNohassle)) != 0 {
			continue
		}
		Act(w, false, me, nil, nil, nil, "$n exclaims, 'Dirty Orange Scum!'", "", ToRoom)
		if err := w.mobHit(me, pl); err != nil {
			slog.Warn("Attack failed in spec proc", "mob", me.GetName(), "error", err)
		}
		return true
	}
	return false
}

// ================================================================
// take_to_jail — city guard special; hit() owns the jail redirect
// ================================================================
func specTakeToJail(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || me == nil || cmd != "" {
		return false
	}
	// mobile_activity() passes the mob as both ch and me, while the Go special
	// adapter uses ch=nil for that same autonomous path. C's AWAKE(ch) gate is
	// therefore the mob's position here.
	if me.GetPosition() <= combat.PosSleeping {
		return false
	}
	if me.IsFighting() {
		// C delegates an already-fighting guard to fighter(). The autonomous
		// mobile_activity() filter normally makes this unreachable, but retain
		// the real special call path for direct callers and combat handoffs.
		return specFighter(w, nil, me, "", "")
	}

	// C interleaves outlaw, breed_killer and protection checks in one
	// world[].people walk (src/spec_procs2.c:1438-1460). A later outlaw
	// must not jump ahead of an earlier candidate's breed intervention.
	var evil cityguardAlignedCombatant
	var evilTarget cityguardAlignedCombatant
	maxEvil := 1000
	for _, candidate := range cOrderedRoomCombatants(w, me.GetRoomVNum()) {
		if pl, ok := candidate.(*Player); ok && canSee(me, pl) && pl.GetFlags()&(1<<uint(PlrOutlaw)) != 0 {
			Act(w, false, me, nil, nil, nil,
				"$n says 'We don't like OUTLAWS like you in this city!'", "", ToRoom)
			if err := w.mobHit(me, pl); err != nil {
				slog.Warn("take_to_jail outlaw attack failed", "guard", me.GetName(), "target", pl.GetName(), "error", err)
			}
			return specFighter(w, nil, me, "", "")
		}
		if specBreedKiller(w, nil, me, "", "") {
			return true
		}
		tch, ok := candidate.(cityguardAlignedCombatant)
		if !ok || !canSee(me, tch) || tch.GetFightingBody() == nil {
			continue
		}
		target := tch.GetFightingBody()
		targetAligned, ok := target.(cityguardAlignedCombatant)
		// C's take_to_jail candidate gate is the mirror of cityguard's:
		// (!IS_NPC(tch) || IS_NPC(FIGHTING(tch))) — the villain must be a
		// player (src/spec_procs2.c:1450-1451), unlike cityguard's
		// (IS_NPC(tch) || ...) at src/spec_procs.c:805-806.
		if !ok || targetAligned == nil || tch.GetAlignment() >= maxEvil ||
			(tch.IsNPC() && !target.IsNPC()) {
			continue
		}
		maxEvil = tch.GetAlignment()
		evil = tch
		evilTarget = targetAligned
	}
	if evil != nil && evilTarget.GetAlignment() >= 0 {
		Act(w, false, me, evil, nil, nil,
			"$n says, 'You just pissed me off, $N!'", "", ToRoom)
		if err := w.mobHit(me, evil); err != nil {
			slog.Warn("take_to_jail protection attack failed", "guard", me.GetName(), "target", evil.GetName(), "error", err)
		}
		return specFighter(w, nil, me, "", "")
	}

	return false
}

// cOrderedRoomCombatants merges the separate player/mobile stores into C's
// newest-first world[room].people order using char_to_room arrival sequences.
func cOrderedRoomCombatants(w *World, room int) []combat.Combatant {
	actors := cityguardRoomCombatants(w, room)
	sequence := func(actor combat.Combatant) uint64 {
		if p, ok := actor.(*Player); ok {
			return p.GetRoomEntrySequence()
		}
		return actor.(*MobInstance).GetRoomEntrySequence()
	}
	sort.SliceStable(actors, func(i, j int) bool { return sequence(actors[i]) > sequence(actors[j]) })
	return actors
}

// ================================================================
// jail — src/spec_procs2.c:1470-1493, reached from room_activity.
// ================================================================
func specJail(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// Go has no mini_mud runtime mode. Command calls still fall through.
	if cmd != "" || ch == nil || ch.GetLevel() >= LVL_IMMORT || w.IsHunting(ch.GetName(), false) {
		return false
	}
	ch.mu.RLock()
	timer := ch.JailTimer
	ch.mu.RUnlock()
	if timer != 0 || ch.GetInvisLevel() >= LVL_IMMORT {
		return false
	}
	if ch.GetPosition() <= PosSleeping {
		ch.SetPosition(PosSitting)
	}
	Act(w, true, ch, ch, nil, nil, "The guard says, 'Time's up, scum!'", "", ToRoom)
	Act(w, true, ch, ch, nil, nil, "The guard says, 'Time's up, scum!'", "", ToVict)
	Act(w, true, ch, ch, nil, nil, "$N gets thrown out of the cell!", "", ToNotVict)
	Act(w, true, ch, ch, nil, nil, "The guard throws you out of the cell!\r\n", "", ToVict)
	if err := w.transferBody(ch, 8117, false); err != nil {
		slog.Error("jail release destination unavailable", "player", ch.GetName(), "error", err)
		return true
	}
	w.lookAtRoom(ch, false)
	return true
}

// ================================================================
// medusa — look at the medusa and risk petrification
// ================================================================
func specMedusa(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// SPECIAL(medusa), src/spec_procs2.c:1552-1590. The commandless arm is
	// the same re-entrant magic_user() call used by other spellcaster mobs.
	if cmd == "" {
		if me != nil && me.IsFighting() {
			return specMagicUser(w, nil, me, "", "")
		}
		return false
	}
	if ch == nil || me == nil || (cmd != "look" && cmd != "examine") {
		return false
	}

	// C uses isname(argument, mobile->player.name) (src/spec_procs2.c:1561),
	// exact case-insensitive token — a prefix like "med" must not look at
	// the medusa. C skip_spaces strips leading whitespace only, so a trailing
	// space fails isname, as it fails the C strcmp gates.
	if !isCName(skipSpaces(arg), charKeywords(me)) {
		return false
	}

	// mag_savingthrow() returns TRUE when the actor saves. A save falls through
	// to ordinary look/examine; only the actor who looked can be petrified.
	if spells.CheckSavingThrow(ch, spells.SavePetrify) {
		return false
	}

	Act(w, false, ch, ch, nil, nil,
		"With a sound like that of a crashing wave, $N slowly turns to stone!", "", ToNotVict)
	Act(nil, false, ch, nil, nil, nil,
		"With growing horror and increasing agony, your body slowly turns to stone!", "", ToChar)

	// SPECIAL(medusa) explicitly accounts the death and applies a level-cubed
	// loss before raw_kill(); this is not die_with_killer()'s combat penalty.
	MudLog(fmt.Sprintf("%s killed by Medusa special at %s", ch.GetName(), w.GetRoomInWorld(ch.GetRoom()).Name), MudlogBrief, LVL_IMMORT, true)
	ch.Deaths++
	level := ch.GetLevel()
	w.GainExp(ch, -(level * level * level))
	w.Instakill(ch, nil, spells.SpellPetrify)
	return true
}

// ================================================================
// eq_thief — commandless kender equipment thief
// ================================================================

// specEqThiefKenderSteal mirrors npc_kender_steal() in
// src/spec_procs2.c:1583-1611. The strict order of the visibility, item, and
// outcome draws is part of the shared CMWC stream (R3); in particular, the
// percent draw is consumed before the sleeping/peaceful/immortal overrides.
func specEqThiefKenderSteal(w *World, thief *MobInstance, victim *Player) {
	for _, obj := range victim.GetInventory() {
		if !canSeeObject(thief, obj) || dprng.Number(0, 60) >= thief.GetLevel() {
			continue
		}

		percent := dprng.Number(1, 101)
		if victim.GetPosition() < combat.PosSleeping {
			percent = -1
		}
		if victim.GetLevel() >= LVL_IMMORT || w.roomHasFlag(thief.GetRoomVNum(), "peaceful") {
			percent = 101
		}
		if thief.GetLevel() > LVL_IMMORT && victim.GetLevel() < thief.GetLevel() {
			percent = -1
		}

		if percent < dprng.Number(50, 100) {
			if err := w.MoveObjectToMobInventoryFront(obj, thief); err != nil {
				slog.Error("eq thief steal failed", "thief", thief.GetName(), "victim", victim.GetName(), "obj_vnum", obj.GetVNum(), "error", err)
			}
			return
		}
	}
}

func specEqThief(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// C receives the mobile as both ch and mob on mobile_activity(). The Go
	// adapter leaves ch nil for that autonomous call, so me is the authoritative
	// actor. Any player command reaches this special with cmd != "" and falls
	// through without consuming RNG (src/interpreter.c:1407-1456).
	if cmd != "" || me == nil || me.GetPosition() != combat.PosStanding {
		return false
	}

	for _, victim := range w.GetPlayersInRoom(me.GetRoomVNum()) {
		if victim.GetLevel() >= LVL_IMMORT || dprng.Number(0, 4) != 0 {
			continue
		}

		specEqThiefKenderSteal(w, me, victim)
		if len(me.Inventory) > 0 && me.Inventory[0].GetTypeFlag() == ITEM_CONTAINER {
			w.NPCCommandDirect(me, "get", "all.black "+me.Inventory[0].GetKeywords())
		}
		for _, obj := range me.Inventory {
			if !canSeeObject(me, obj) || !isnameWithAbbrevs("black", obj.GetKeywords()) {
				continue
			}
			Act(nil, false, me, nil, obj, nil, "You junk $p. It vanishes in a puff of smoke!", "", ToChar)
			Act(w, true, me, nil, obj, nil, "$n junks $p. It vanishes in a puff of smoke!", "", ToRoom)
			w.ExtractObject(obj, me.GetRoomVNum())
			break
		}
		return true
	}
	return false
}

// ================================================================
// portal_room — Say kallinistra teleports to 21264, ported from
// SPECIAL(portal_room) (src/spec_procs2.c:1648-1677). Random-move
// teleport was invented (R4). Room special: me is nil (see specItoh).
// ================================================================
func specPortalRoom(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "say" && cmd != "'" {
		return false
	}
	if ch == nil {
		return false
	}
	// C: skip_spaces then strcasecmp(argument, "kallinistra") — a trailing
	// space fails (src/spec_procs2.c:1659-1660).
	if !strings.EqualFold(skipSpaces(arg), "kallinistra") {
		return false
	}
	w.DoSay(ch, arg)
	ch.SendMessage("\r\nWith a blinding flash of light and a crack of thunder, you are teleported...\r\n")
	Act(w, false, ch, nil, nil, nil,
		"\r\nWith a blinding flash of light and a crack of thunder, $n disappears!\r\n\r\n", "", ToRoom)
	if err := w.PlayerTransferNoMount(ch, 21264); err != nil {
		slog.Warn("portal teleport failed", "player", ch.GetName(), "error", err)
	}
	Act(w, false, ch, nil, nil, nil,
		"\r\nWith a blinding flash of light and a crack of thunder, $n appears!\r\n\r\n", "", ToRoom)
	w.doLook(ch, nil, "look", "")
	return true
}

// ================================================================
// breed_killer — 5% chance per tick to screech and attack
// ================================================================
func specBreedKiller(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// The C special is also called synchronously from cityguard(), so use the
	// supplied mob for all state gates (src/spec_procs2.c:1679-1689).
	if me == nil || cmd != "" {
		return false
	}
	if me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 {
		return false
	}
	if me.GetFightingBody() != nil {
		// C delegates a fighting breed_killer to fighter()
		// (src/spec_procs2.c:1688-1690); perform_violence reaches this arm
		// every combat round (src/fight.c:2030-2031).
		return specFighter(w, nil, me, "", "")
	}

	var victim combat.Combatant
	for _, candidate := range cityguardRoomCombatants(w, me.GetRoomVNum()) {
		if !isNightbreed(candidate) {
			continue
		}
		victim = candidate
		break
	}
	if victim == nil || !canSee(me, victim) {
		return false
	}

	// C's speaking branch emits the exclamation without consuming RNG. The
	// fallback growl is the only draw in this special's authored body.
	noHassle := false
	if player, ok := victim.(*Player); ok {
		noHassle = player.GetFlags()&(1<<uint(PrfNohassle)) != 0
	}
	if me.CanSpeak() && !noHassle {
		Act(w, true, me, nil, nil, nil, "$n exclaims, 'Die, nightbreed!!'", "", ToRoom)
	} else if randRange(0, 5) == 0 {
		Act(w, false, me, nil, nil, nil, "You hear a low growl in the back of $n's throat.", "", ToRoom)
	}
	// C calls do_spike directly for a wielded spike/stake before its ordinary
	// hit, preserving the command body's output, kill and wait effects
	// (src/spec_procs2.c:1708-1717).
	if weapon := mobileWielded(me); weapon != nil {
		keywords := objName(weapon, me)
		commandName := ""
		subcmd := 0
		if strings.Contains(keywords, "spike") {
			commandName = "spike"
		} else if strings.Contains(keywords, "stake") {
			commandName = "stake"
			subcmd = 1
		}
		if commandName != "" {
			arg := victim.GetName()
			CharacterCombatSkill(CharacterCommandContext{
				Actor: me, DescriptorOwner: ch, World: w,
				RawArgs: arg, DirectCall: true, Subcmd: subcmd,
			}, commandName, []string{arg})
		}
	}

	// C suppresses the actual hit for NOHASSLE victims, but still handles the
	// special after the authored speech/growl branch.
	if noHassle || victim.GetRoom() != me.GetRoomVNum() {
		return true
	}
	if err := w.mobHit(me, victim); err != nil {
		slog.Warn("Attack failed in spec proc", "mob", me.GetName(), "error", err)
	}
	return true
}

func isNightbreed(candidate combat.Combatant) bool {
	switch character := candidate.(type) {
	case *Player:
		return character.IsAffected(affVampire) || character.IsAffected(affWerewolf)
	case *MobInstance:
		return character.IsAffected(affVampire) || character.IsAffected(affWerewolf)
	default:
		return false
	}
}

// ================================================================
// carrion — disturbance of corpses in the food-storage room
// ================================================================
// C: src/spec_procs2.c:1726-1754, assigned by ASSIGNROOM(14305, carrion).
// This is a room special, so me is nil on the command-dispatch path.  The
// spawned stalker's combat opener belongs to the shared mob-hit seam; this
// handler owns only the C room gate, spawn, room Act, and TRUE return.
// specCarrion is the player lane of SPECIAL(carrion), src/spec_procs2.c:1726-1754.
// carrion is a room special (src/spec_assign.c:587): a non-nil receiver means the
// assignment moved.
func specCarrion(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil || me != nil {
		return false
	}
	return specCarrionBody(w, ch, cmd, arg)
}

// ================================================================
// bat_room — Sleeping bats may wake, ported from SPECIAL(bat_room)
// (src/spec_procs2.c:1756-1768). Movement-blocking was invented (R4).
// Room special: me is nil; always returns FALSE.
// ================================================================
func specBatRoom(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil {
		return false
	}
	for _, mob := range w.COrderedRoomMobs(ch.GetRoomVNum()) {
		if !isCName("bat", charKeywords(mob)) {
			continue
		}
		if mob.GetPosition() > combat.PosSleeping {
			continue
		}
		if number(0, 6) == 0 {
			Act(w, true, mob, nil, nil, nil, "Your movements wake up $n!", "", ToRoom)
			mob.SetPosition(combat.PosStanding)
		}
	}
	return false
}

// ================================================================
// bat — Autonomous swoops and sleep, ported from SPECIAL(bat)
// (src/spec_procs2.c:1770-1821). Look/dripping attacks were invented (R4).
// ================================================================
func specBat(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if me == nil || cmd != "" || (me.GetPosition() <= combat.PosSleeping && me.GetHP() > 0) {
		return false
	}
	switch number(0, 6) {
	case 0, 1:
		Act(w, true, me, nil, nil, nil, "$n swoops down, narrowly missing your face.", "", ToRoom)
	case 2, 3:
		Act(w, true, me, nil, nil, nil, "$n lets out a shrill, piercing scream.", "", ToRoom)
	case 4, 5:
		Act(w, true, me, nil, nil, nil, "Circling around your head, $n lets out a high-pitched shriek.", "", ToRoom)
	default:
		// C: any !IS_NPC(i) in world[mobile->in_room].people — the only
		// non-NPCs are players, so this is a player-presence check.
		waking := len(w.GetPlayersInRoom(me.GetRoomVNum())) > 0
		if !waking {
			me.SetPosition(combat.PosSleeping)
			return true
		}
		var bat *MobInstance
		for _, i := range w.COrderedRoomMobs(me.GetRoomVNum()) {
			if isCName("bat", charKeywords(i)) && i.GetPosition() <= combat.PosSleeping {
				bat = i
			}
		}
		if bat != nil {
			Act(w, true, me, bat, nil, nil, "$n wakes $n up with it's flapping!", "", ToRoom)
			bat.SetPosition(combat.PosStanding)
			return true
		}
	}
	return false
}

// ================================================================
// no_move_* — Blocks movement in one direction
// ================================================================

// noMoveGuardLegacy is the player lane of the C SPECIAL(no_move_*) bodies
// (src/spec_procs2.c:1823-1842 east, :2033-2052 west, :2054-2073 north,
// :2092-2111 south): `if (!cmd || mini_mud || !IS_MOVE(cmd) || !AWAKE(mobile))
// return FALSE ;`, then `if (GET_LEVEL(ch) >= LVL_IMMORT || HUNTING(ch)) return
// FALSE;`, then the directional arm. The immortal, hunting and awake gates are
// part of the C body: an immortal or hunting leader, or a sleeping guard, walks
// past. specNoMove*Actor carries the same body for a mobile actor.
func noMoveGuardLegacy(w *World, ch *Player, me *MobInstance, cmd string, spec noMoveGuardSpec) bool {
	if w == nil || ch == nil || me == nil || cmd == "" || !isMoveCmd(cmd) || me.GetPosition() <= combat.PosSleeping {
		return false
	}
	if ch.GetLevel() >= LVL_IMMORT || w.IsHunting(ch.GetName(), false) {
		return false
	}
	if cmd != spec.direction || ch.GetLevel() >= LVL_IMMORT { // C's directional arm repeats the level guard with LEVEL_IMMORT.
		return false
	}
	Act(w, false, me, ch, nil, nil, spec.blockToNotVict, "", ToNotVict)
	Act(w, false, me, ch, nil, nil, spec.blockToVict, "", ToVict)
	if spec.roomLine != "" {
		Act(w, false, me, nil, nil, nil, spec.roomLine, "", ToRoom)
	}
	return true
}

// no_move_east — Blocks movement east
func specNoMoveEast(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil || ch.IsNPC() {
		return false
	}
	return noMoveGuardLegacy(w, ch, me, cmd, noMoveGuardSpec{
		direction:      "east",
		blockToNotVict: "$n humiliates $N, and blocks $S way.",
		blockToVict:    "$n humiliates you and blocks your way.",
	})
}

// ================================================================
// specKeySeller — Sells the configured house key to its owner.
// C: spec_procs2.c:key_seller (1870-1932)
// ================================================================
func specKeySeller(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || ch == nil || me == nil || ch.IsNPC() {
		return false
	}
	if cmd != "buy" && cmd != "list" {
		return false
	}

	i := findHouse(w.HouseControl, me.GetRoomVNum())
	if i < 0 {
		return false
	}
	house := w.HouseControl[i]
	if int64(ch.GetID()) != house.Owner {
		tellFromMob(w, me, ch, "Sorry, I only serve the house owner.")
		return true
	}

	// C: skip_spaces then strcmp(argument, "key") — a trailing space fails
	// (src/spec_procs2.c:1893-1897).
	a := skipSpaces(arg)
	if cmd == "buy" {
		if a != "key" {
			tellFromMob(w, me, ch, "I only sell keys, currently.")
			return true
		}
		if ch.GetGold() < 10000 {
			tellFromMob(w, me, ch, "You can't afford a key.")
			return true
		}
		obj, err := w.SpawnObject(house.Key, -1)
		if err != nil {
			return false
		}
		if err := w.MoveObjectToPlayerInventory(obj, ch); err != nil {
			slog.Warn("key seller item grant failed", "vnum", house.Key, "player", ch.Name, "error", err)
			w.ExtractObject(obj, -1)
			return false
		}
		Act(w, true, me, ch, obj, nil, "$n produces $p from the folds of $s long robe and hands it to $N.", "", ToNotVict)
		Act(nil, false, me, ch, obj, nil, "$n produces $p from the folds of $s long robe and hands it to you.", "", ToVict)
		ch.SetGold(ch.GetGold() - 10000)
		return true
	}

	tellFromMob(w, me, ch, "You can buy a key for 10,000 gold coins.")
	return true
}

// ================================================================
// specCastleGuardEast — Blocks movement east into the castle.
// Ported from SPECIAL(castle_guard_east) (src/spec_procs2.c:1934-1970).
// Unlike the down, up and north castle guards, which block without a hit,
// east yells and hits, and snaps via one TO_ROOM line; it does not share
// specCastleGuardActor's shape, so it keeps its own body (R5c).
// ================================================================
func specCastleGuardEast(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if me == nil || me.GetPosition() <= combat.PosSleeping {
		return false
	}
	if cmd != "" {
		if ch == nil || ch.GetLevel() >= LVL_IMMORT {
			return false
		}
		if cmd == "east" && !isOwner(w, ch, me.GetRoomVNum()+2) {
			if isOwnerGrouped(w, ch, me.GetRoomVNum()+2) {
				Act(w, false, me, nil, nil, nil, "$n snaps to attention as you pass.", "", ToRoom)
			} else {
				Act(w, false, me, nil, nil, nil, "$n yells, 'Stay outta there!'", "", ToRoom)
				if err := w.mobHit(me, ch); err != nil {
					slog.Warn("Attack failed in spec proc", "mob", me.GetName(), "error", err)
				}
				return true
			}
		}
		return false
	}
	if me.GetFightingBody() != nil {
		return false
	}
	// C: castle_guard_east walks world[mobile->in_room].people newest-first (src/spec_procs2.c:1960).
	for _, other := range w.COrderedRoomMobs(me.GetRoomVNum()) {
		if other == me || MobSpecAssign[other.GetVNum()] != "castle_guard_east" || !other.IsFighting() {
			continue
		}
		target := other.GetFightingBody()
		if target == nil || target == me {
			continue
		}
		if err := w.mobHit(me, target); err != nil {
			slog.Warn("Attack failed in spec proc", "mob", me.GetName(), "error", err)
		}
		return true
	}
	return false
}

// ================================================================
// specMindflayer — Soul leech / psiblast combat special
// ================================================================
func specMindflayer(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// C SPECIAL(mindflayer) (spec_procs2.c:1972-2000) is a combat-time
	// procedure. mobile_activity() skips fighting mobs, so the combat engine
	// invokes this after the mob's ordinary turn with ch=nil and me as the
	// registered mob. The native entry gates are exactly commandless, awake,
	// and currently fighting; there is no extra hit-point gate here.
	if cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetFightingBody() == nil {
		return false
	}
	vict := mobFightingTarget(w, me)
	if vict == nil {
		return false
	}

	switch dprng.Number(0, 15) {
	case 0, 5:
		// C uses damage() with the victim's level as a direct amount, not
		// call_magic()/mag_damage(). damage() then routes attack type 83
		// through skill_message before the soul-leech healing side effect.
		Act(w, false, me, vict, nil, nil,
			"The tentacles on $n's face surge forward, wrapping around $N's head!", "", ToNotVict)
		Act(nil, false, me, vict, nil, nil,
			"The tentacles on $n's face surge forward, wrapping around your head!", "", ToVict)
		victimLevel := vict.GetLevel()
		w.mobSkillDamage(me, vict, victimLevel, spells.SpellSoulLeech)
		me.SetHealth(me.GetHP() + victimLevel)
	case 15:
		Act(w, false, me, vict, nil, nil,
			"Blood runs from $N's nose and ears as $n stares intently at $M.", "", ToNotVict)
		Act(nil, false, me, vict, nil, nil,
			"$n stares intently at you.. you feel $m battering your mind!", "", ToVict)
		w.mobSkillDamage(me, vict, me.GetLevel(), spells.SpellPsiblast)
	default:
		return false
	}
	return true
}

// ================================================================
// specBackstabber — Backstabs unsuspecting players
// ================================================================
func specBackstabber(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "" || me.GetFightingBody() != nil || me.GetPosition() <= combat.PosSleeping {
		return false
	}
	for _, pl := range w.GetPlayersInRoom(me.GetRoomVNum()) {
		// C scans world[ch->in_room].people and selects the first player that
		// is not PRF_NOHASSLE and is visible to the mob. It does not skip a
		// player who is already fighting; do_backstab() owns that later gate
		// and returns TRUE without consuming the skill rolls.
		if pl.GetFlags()&(1<<uint(PrfNohassle)) == 0 && canSee(me, pl) {
			w.NPCCommandDirect(me, "backstab", pl.GetName(), 1)
			return true
		}
	}
	return false
}

// ================================================================
// specTeleporter — Teleports the wounded procedure mob
// ================================================================
func specTeleporter(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "" || me.GetFightingBody() == nil || me.GetPosition() <= combat.PosSleeping {
		return false
	}
	if me.GetHP() < me.GetMaxHP()/2 {
		// C: act("$n says, 'My work here is done.'", TRUE, ch, 0, 0,
		// TO_ROOM), then call_magic(ch, ch, 0, SPELL_TELEPORT, ...).
		Act(w, true, me, nil, nil, nil, "$n says, 'My work here is done.'", "", ToRoom)
		spells.CastFromSpecial(me, me, spells.SpellTeleport, me.GetLevel(), w)
		return true
	}
	return false
}

// ================================================================
// specNoMoveWest — Blocks movement west
// ================================================================
func specNoMoveWest(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil || ch.IsNPC() {
		return false
	}
	return noMoveGuardLegacy(w, ch, me, cmd, noMoveGuardSpec{
		direction:      "west",
		blockToNotVict: "$n humiliates $N, and blocks $S way.",
		blockToVict:    "$n humiliates you and blocks your way.",
	})
}

// ================================================================
// specNoMoveNorth — Blocks movement north
// ================================================================
func specNoMoveNorth(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil || ch.IsNPC() {
		return false
	}
	return noMoveGuardLegacy(w, ch, me, cmd, noMoveGuardSpec{
		direction:      "north",
		blockToNotVict: "$n blocks $N's way.",
		blockToVict:    "$n blocks your way.",
		roomLine:       "$n says 'I cannot let you pass.'",
	})
}

// ================================================================
// specNeverDie — Revives at full HP when killed
// ================================================================
func specNeverDie(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// C: SPECIAL(never_die) is always called with ch==the mob itself here
	// (mobile_activity.c calls func(ch, ch, 0, "")); ch is nil in the Go
	// autonomous path, so the mob's own state must be read via me.
	if cmd != "" {
		return false
	}
	if me.GetHP() < me.GetMaxHP() {
		me.SetHealth(me.GetMaxHP())
		// C update_pos after the heal (src/spec_procs2.c:2085): a body at
		// POS_DEAD or below stands back up, so the fight continues instead of
		// leaving a "standing" corpse that nothing can hit.
		if me.GetPosition() <= combat.PosStunned {
			me.SetPosition(combat.PosStanding)
		}
		return true
	}
	return false
}

// ================================================================
// specNoMoveSouth — Blocks movement south
// ================================================================
func specNoMoveSouth(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil || ch.IsNPC() {
		return false
	}
	return noMoveGuardLegacy(w, ch, me, cmd, noMoveGuardSpec{
		direction:      "south",
		blockToNotVict: "$n blocks $N's way.",
		blockToVict:    "$n blocks your way.",
		roomLine:       "$n says 'Thou shalt not pass.'",
	})
}

// ================================================================
// specChosenGuard — Blocks south movement for non-chosen mortals
// ================================================================
func specChosenGuard(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch == nil || cmd == "" || me.GetPosition() <= combat.PosSleeping {
		return false
	}
	if ch.GetLevel() >= LVL_IMMORT || ch.HasPLRFlag(PlrChosen) {
		return false
	}
	if cmd != "south" {
		return false
	}
	Act(w, false, me, ch, nil, nil, "$n blocks $N's way.", "", ToNotVict)
	Act(w, false, me, ch, nil, nil, "$n blocks your way.", "", ToVict)
	Act(w, false, me, nil, nil, nil, "$n says 'Thou shalt not pass.'", "", ToRoom)
	return true
}

type castleGuardSpec struct {
	direction          string
	ownerOffset        int
	groupedOwnerOffset int
	assignedName       string
}

// specCastleGuard shares the command gate and autonomous second-guard scan
// across the three directional castle guards. The offsets remain explicit:
// C's up guard checks a different house coordinate for its grouped-owner arm.
func specCastleGuard(w *World, ch *Player, me *MobInstance, cmd string, spec castleGuardSpec) bool {
	if me == nil || me.GetPosition() <= combat.PosSleeping {
		return false
	}

	// C's command path receives a player, while the commandless mobile path
	// passes the guard as both ch and me. The Go autonomous dispatcher uses a
	// nil ch to represent that same commandless call.
	if cmd != "" {
		if ch == nil || ch.GetLevel() >= LVL_IMMORT {
			return false
		}

		if cmd == spec.direction && !isOwner(w, ch, me.GetRoomVNum()+spec.ownerOffset) {
			if isOwnerGrouped(w, ch, me.GetRoomVNum()+spec.groupedOwnerOffset) {
				Act(w, false, me, ch, nil, nil, "$n moves aside and allows you to pass.", "", ToVict)
				Act(w, false, me, ch, nil, nil, "$n moves aside and allows $N to pass.", "", ToNotVict)
			} else {
				Act(w, false, me, ch, nil, nil, "$n blocks your way.", "", ToVict)
				Act(w, false, me, ch, nil, nil, "$n blocks $N's path.", "", ToNotVict)
				Act(w, false, me, nil, nil, nil, "$n states, 'Thou shalt not pass.'", "", ToRoom)
				return true
			}
		}
		return false
	}

	// C's !cmd arm scans world[mobile->in_room].people, not just players. A
	// second guard that is already fighting another character is handed to the
	// canonical hit() seam, even when that target is a mob.
	if me.GetFightingBody() == nil {
		// C: castle_guard_down/up/north walks world[mobile->in_room].people newest-first (src/spec_procs2.c:2164,2206,2248).
		for _, other := range w.COrderedRoomMobs(me.GetRoomVNum()) {
			if MobSpecAssign[other.GetVNum()] != spec.assignedName || !other.IsFighting() {
				continue
			}
			target := other.GetFightingBody()
			if target == nil || target == me {
				continue
			}
			if err := w.mobHit(me, target); err != nil {
				slog.Warn("Attack failed in spec proc", "mob", me.GetName(), "error", err)
			}
			return true
		}
	}

	return false
}

// ================================================================
// specCastleGuardDown — Blocks movement down into the castle.
// C equivalent: castle_guard_down in spec_procs2.c:2123-2184
// ================================================================
func specCastleGuardDown(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	return specCastleGuard(w, ch, me, cmd, castleGuardSpec{
		direction:          "down",
		ownerOffset:        2,
		groupedOwnerOffset: 2,
		assignedName:       "castle_guard_down",
	})
}

// ================================================================
// specCastleGuardUp — Blocks movement up into the castle.
// C equivalent: castle_guard_up in spec_procs2.c:2176-2216
// Uses +1 for the house check (vs +2 for other guards).
// ================================================================
func specCastleGuardUp(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	return specCastleGuard(w, ch, me, cmd, castleGuardSpec{
		direction:          "up",
		ownerOffset:        1,
		groupedOwnerOffset: 0,
		assignedName:       "castle_guard_up",
	})
}

// ================================================================
// specCastleGuardNorth — Blocks movement north into the castle.
// C equivalent: castle_guard_north in spec_procs2.c:2218-2258
// ================================================================
func specCastleGuardNorth(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	return specCastleGuard(w, ch, me, cmd, castleGuardSpec{
		direction:          "north",
		ownerOffset:        2,
		groupedOwnerOffset: 2,
		assignedName:       "castle_guard_north",
	})
}

// ================================================================
// specWallGuardNS — Patrols north-south corridor, walks wall.
// C equivalent: wall_guard_ns in spec_procs2.c:2260-2310
// Uses package-level state for patrol direction and talk flag.
// ================================================================

// Wall-guard patrol directions use the canonical dirKeys indices
// (north=0, south=2): perform_move takes a direction index, and the old
// bespoke enum (DIR_NORTH=1..) silently mismatched it.

var (
	wallGuardDirToMove int
	wallGuardTalk      bool = true
)

func specWallGuardNS(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// src/spec_procs2.c:2268-2270: `if (cmd || sleeping || FIGHTING) return
	// (fighter(ch, ch, 0, NULL))`. On a typed command ch is the player who
	// typed it, so C's fighter runs as the player — their combat state, their
	// number(0,10), their move, their swallowed command (C-ERRATA E-034).
	if cmd != "" {
		return w.playerFighter(ch)
	}
	// On the pulse ch is the guard itself, so fighter runs as the mob.
	if me.GetPosition() <= combat.PosSleeping || me.GetFightingBody() != nil {
		return specFighter(w, nil, me, "", "")
	}

	room := w.GetRoomInWorld(me.GetRoomVNum())
	if room == nil {
		return false
	}

	// C picks the direction with CAN_GO — the exit exists, leads somewhere
	// real, and is not closed (src/spec_procs2.c:2271-2277).
	canGo := func(dirName string) bool {
		exit, ok := room.Exits[dirName]
		return ok && exit.ToRoom != -1 && exit.ExitInfo&parser.ExitClosed == 0
	}
	canNorth, canSouth := canGo("north"), canGo("south")

	if canSouth && !canNorth {
		wallGuardDirToMove = 2 // south
	}
	if canNorth && !canSouth {
		wallGuardDirToMove = 0 // north
	}

	// perform_move(mobile, dir_to_move, 1) (src/spec_procs2.c:2281): the
	// canonical mover, with its leave/arrive audiences. C ignores the
	// return and greets the room either way.
	w.performMoveMob(me, wallGuardDirToMove, true)

	// Greet church guard (VNum 8020) when encountered on patrol (C: src/spec_procs2.c:2283).
	for _, mob := range w.COrderedRoomMobs(me.GetRoomVNum()) {
		if mob == me {
			continue
		}
		if mob.IsNPC() && mob.GetVNum() == 8020 && wallGuardTalk {
			Act(w, true, me, mob, nil, nil, "$n snaps to attention and salutes $N!", "", ToRoom)
			Act(w, true, me, mob, nil, nil, "$n says, 'Hello gents!'", "", ToRoom)
			Act(w, true, me, mob, nil, nil, "$N nods at $n.", "", ToRoom)
			Act(w, true, me, mob, nil, nil, "$N says, 'On your way, soldier!'", "", ToRoom)
			wallGuardTalk = false
		}
	}

	wallGuardTalk = true
	return false
}
