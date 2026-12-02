// mobact.go — Ported from src/mobact.c
//
// Mobile AI: generates intelligent (?) behavior in mobiles.
//
// All rights reserved. See LICENSE for license information.

package game

import (
	"fmt"
	"log/slog"

	"github.com/zax0rz/darkpawns/pkg/dprng"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// mobactNumber is a test seam for verifying the shared CMWC draw order.
// Production always uses the process-wide deterministic stream.
var mobactNumber = dprng.Number

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func hasMobFlag(mob *MobInstance, flag string) bool {
	return mob.HasFlag(flag)
}

func roomHasFlag(room *parser.Room, flag string) bool {
	return roomHasNamedFlag(room, flag)
}

// mobCarriedWeight returns the total weight a mob is currently carrying.
// Mirrors C's IS_CARRYING_W(ch) (utils.h). Used by the scavenger check.
func mobCarriedWeight(m *MobInstance) int {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	weight := m.Runtime.CarriedWeight
	inventory := append([]*ObjectInstance(nil), m.Inventory...)
	m.mu.RUnlock()
	for _, obj := range inventory {
		if obj != nil {
			weight += obj.GetTotalWeight()
		}
	}
	return weight
}

// mobCarriedItemCount returns the live C carrying count plus registered items.
func mobCarriedItemCount(m *MobInstance) int {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.Runtime.CarriedNumber + len(m.Inventory)
}

// mobMaxCarryWeight returns the maximum weight a mob can carry.
// Mirrors C's CAN_CARRY_W(ch) = str_app[STRENGTH_APPLY_INDEX(ch)].carry_w
// (utils.h:448), including exceptional strength (18/xx).
func mobMaxCarryWeight(m *MobInstance) int {
	return combat.CarryWeight(m.GetStr(), m.GetStrAdd())
}

// mobMaxCarryCount returns the maximum number of items a mob can carry.
// Mirrors C's CAN_CARRY_N(ch) = 5 + (GET_DEX(ch) >> 1) + (GET_LEVEL(ch) >> 1)
// (utils.h:449).
func mobMaxCarryCount(m *MobInstance) int {
	return 5 + (m.GetDex() >> 1) + (m.GetLevel() >> 1)
}

// callMobSpecSafely invokes a mob's registered spec proc during autonomous
// activity (ch=nil, matching the "no player involved" tick path) and
// recovers from any panic. Spec procs are called for every spec-flagged mob
// on every AI tick, and several were ported from C code where `ch` was the
// acting mob itself during this path (not absent) — a proc that dereferences
// `ch` without a nil-check will panic here. One misbehaving spec proc must
// not crash-loop the whole server; this is a safety net, not a substitute
// for fixing the individual procs (BRIEF-2026-07-04-spec-proc-nil-crash.md).
func callMobSpecSafely(specFn SpecFunc, w *World, mob *MobInstance) (handled bool) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("mob spec proc panicked during autonomous activity — skipping this tick",
				"mob", mob.GetName(), "vnum", mob.Proto().VNum, "panic", r)
			handled = false
		}
	}()
	return specFn(w, nil, mob, "", "")
}

func mobIsEvil(mob *MobInstance) bool {
	if mob == nil || mob.Proto() == nil {
		return false
	}
	return mob.GetAlignment() <= -350
}

func mobIsGood(mob *MobInstance) bool {
	if mob == nil || mob.Proto() == nil {
		return false
	}
	return mob.GetAlignment() >= 350
}

// getMobVNumSpec looks up a mob's registered spec proc by its VNum.
func getMobVNumSpec(vnum int) SpecFunc {
	specName, ok := MobSpecAssign[vnum]
	if !ok || specName == "" {
		return nil
	}
	return GetSpec(specName)
}

// ---------------------------------------------------------------------------
// Main AI Dispatch
// ---------------------------------------------------------------------------

// MobileActivity runs the full mobact.c AI tick for every active mob.
// Faithful port of mobile_activity() in src/mobact.c (lines 24-340).
// Acquires per-mob locks for each mob in the iteration.
//
// C macros translated:
//
//	IS_MOB(mob)   → mob.Proto() != nil
//	FIGHTING(mob) → mob.GetFightingBody() != nil
//	AWAKE(mob)    → mob.GetPosition() >= combat.PosSitting
//	MOB_FLAGGED   → hasMobFlag()
//	hit()         → w.mobFirstHit() (DP-1438 deferred entry)
//	GET_HIT       → mob.GetHP()
//	GET_MAX_HIT   → mob.GetMaxHP()
//	CAN_SEE       → canSeePlayer()
//	PRF_NOHASSLE  → hasPrfNoHassle()
//	GET_MOB_RNUM  → mob.Proto().VNum
//	mob_index[].func → getMobVNumSpec()
func (w *World) MobileActivity() {
	for _, character := range w.cOrderedCharacters() {
		ch := character.mob
		if ch == nil {
			continue
		}
		if !ch.IsAlive() {
			continue
		}
		// Do NOT hold ch.mu across mobileActivityForMob. That dispatch runs
		// entirely through self-locking accessors (GetFighting, GetPosition,
		// SetStatus, wanderMob → GetRoom, …); holding the write lock here made
		// the very first accessor self-deadlock, wedging the heartbeat on the
		// first awake mob and hanging every player command that scanned its
		// room. The accessors provide their own synchronization. (DP-590)
		ch.mu.RLock()
		ready := ch.Proto() != nil
		ch.mu.RUnlock()
		if !ready {
			continue
		}
		if w.mobileActivityForMob(ch) {
			return
		}
	}
}

// mobileActivityForMob is the internal per-mob AI dispatch.
// Caller must NOT hold mob.mu; accessors lock individually (DP-590).
// Returns true when the charmed-helper assist arm ends the entire pulse walk.
func (w *World) mobileActivityForMob(ch *MobInstance) bool {
	// C: if (!IS_MOB(ch) || FIGHTING(ch) || !AWAKE(ch)) continue;
	if ch.GetFightingBody() != nil || ch.GetPosition() <= combat.PosSleeping {
		return false
	}

	// Hunter mobs chase their targets two steps at a time. C performs both
	// calls before special procedures and every other per-tick activity.
	if ch.GetPosition() == combat.PosStanding && hasMobFlag(ch, "hunter") && ch.GetFightingBody() == nil {
		w.huntVictim(ch)
	}
	if ch.GetPosition() == combat.PosStanding && hasMobFlag(ch, "hunter") && ch.GetFightingBody() == nil {
		w.huntVictim(ch)
	}

	// -- MOB_SPEC: special procedure dispatch --
	// C: spec proc returns true to skip to next mob.
	if hasMobFlag(ch, "spec") {
		specFn := getMobVNumSpec(ch.Proto().VNum)
		if specFn != nil && callMobSpecSafely(specFn, w, ch) {
			return false
		}
	}
	if !ch.IsAlive() || ch.RoomVNum < 0 {
		return false
	}

	// -- Wake sleeper'd mobs --
	// C: src/mobact.c:97-100 — `if (!AWAKE(ch) && !affected_by_spell(ch, SKILL_SLEEPER))`
	// calls do_wake(ch, "", 0, 0) and do_stand(ch, "", 0, 0). AWAKE(ch) is
	// GET_POS(ch) > POS_SLEEPING (src/utils.h:158), so POS_RESTING mobs never
	// stand up here (gate divergence s00087).
	if ch.GetPosition() <= combat.PosSleeping {
		sleeperActive := false
		for _, af := range ch.OrderedAffects() {
			if af.SpellID == SkillSleeperNum {
				sleeperActive = true
				break
			}
		}
		if !sleeperActive {
			wakeBody(w, ch, "", nil)
			w.doPositionCommand(ch, positionCommandSpecs[0], nil)
		}
	}

	// -- Scavenger (pick up best item, ~1-in-10 chance) --
	// C: mobact.c:103-117 — checks CAN_GET_OBJ(ch, obj) (ITEM_WEAR_TAKE,
	// carry weight/count headroom, and CAN_SEE_OBJ) AND GET_OBJ_COST(obj) > max
	// starting with max=1, so items costing 0 or 1 are never picked up.
	if hasMobFlag(ch, "scavenger") {
		w.scavengerPickup(ch)
	}

	// -- Mob Movement (wandering) --
	// C draws the door unconditionally before checking SENTINEL, position, or
	// whether the exit exists. Every mob that passed the outer gate burns it.
	// #nosec G404 — game RNG, not cryptographic
	door := mobactNumber(0, 18)
	if !hasMobFlag(ch, "sentinel") && ch.GetPosition() == combat.PosStanding {
		if w.wanderMobWithDoor(ch, door) {
			return false // C's sector-gate continue skips the rest of this mob's pulse.
		}
	}
	// Sound trigger (C: 1-in-16 chance for mp_sound + lua sound).
	// C's `if (!ch || ch->in_room < 0) continue;` sits BEFORE perform_move()
	// (src/mobact.c:139-142), NOT after, and check_dead(ch) does not run until
	// src/mobact.c:177 (after mp_sound, MS_SOUND, and MS_ONPULSE_ALL). A mob
	// killed during perform_move() stays in world[ch->in_room].people with
	// MOB_EXTRACT set (src/handler.c:1194-1209), so it still runs mobact.c:146-175
	// (including mp_sound's own RNG draws) before check_dead(ch) skips the rest
	// of its pulse (R3).
	// #nosec G404 — game RNG, not cryptographic
	if mobactNumber(0, 15) == 0 {
		w.MpSound(ch)
		// mobact.c:148-158: the sound script, with the mobile as ch and me,
		// only when a player (a non-mobile) is in the room.
		if ch.RoomVNum >= 0 && ch.HasScript("sound") && w.roomHasOtherOccupant(ch, true) {
			w.runPulseScript(ch, "sound")
		}
	}

	// mobact.c:161-175: onpulse_all when anyone else is in the room; a TRUE
	// return ends this mobile's turn.
	if ch.RoomVNum >= 0 && ch.HasScript("onpulse_all") && w.roomHasOtherOccupant(ch, false) {
		if w.runPulseScript(ch, "onpulse_all") {
			return false
		}
	}
	if !ch.IsAlive() || ch.HasMobFlag(MobFlagExtract) || ch.RoomVNum < 0 { // utils.c:check_dead
		return false
	}

	// mobact.c:180-193: onpulse_pc when a player is in the room.
	if ch.HasScript("onpulse_pc") && w.roomHasOtherOccupant(ch, true) {
		w.runPulseScript(ch, "onpulse_pc")
	}
	if !ch.IsAlive() || ch.HasMobFlag(MobFlagExtract) || ch.RoomVNum < 0 { // utils.c:check_dead
		return false
	}

	// -- Aggressive Mobs --
	aggressive := hasMobFlag(ch, "aggressive")
	aggrEvil := hasMobFlag(ch, "aggr_evil")
	aggrGood := hasMobFlag(ch, "aggr_good")
	aggrNeutral := hasMobFlag(ch, "aggr_neutral")
	wimpy := hasMobFlag(ch, "wimpy")
	// C's MOB_AGGR_TO_ALIGN macro ORs bit numbers 8, 10, and 9, producing
	// bit 11 (MOB_MEMORY), rather than testing any alignment flag.
	if aggressive || hasMobFlag(ch, "memory") {
		for _, vict := range w.GetPlayersInRoom(ch.RoomVNum) {
			if vict.IsNPC() {
				continue
			}
			// C: !CAN_SEE(ch, vict)
			if !canSeeForPers(ch, vict) {
				continue
			}
			// C: PRF_NOHASSLE
			if vict.GetFlags()&(1<<PrfNohassle) != 0 {
				continue
			}
			// C: MOB_WIMPY && AWAKE(vict)
			if wimpy && vict.GetPosition() > combat.PosSleeping {
				continue
			}
			// C: AFF_PROTECT_EVIL + IS_EVIL(ch) + !number(0,5)
			// #nosec G404 — game RNG, not cryptographic
			if vict.IsAffected(12) && mobIsEvil(ch) && mobactNumber(0, 5) == 0 {
				continue
			}
			// C: AFF_PROTECT_GOOD + IS_GOOD(ch) + !number(0,5)
			// #nosec G404 — game RNG, not cryptographic
			if vict.IsAffected(13) && mobIsGood(ch) && mobactNumber(0, 5) == 0 {
				continue
			}
			// C: AFF_SNEAK + !number(0,3) — 1-in-4 skip
			// #nosec G404 — game RNG, not cryptographic
			if vict.IsAffected(affSneak) && mobactNumber(0, 3) == 0 {
				continue
			}
			vAlign := vict.GetAlignment()
			alignmentHit := (!aggrEvil && aggrNeutral && aggrGood) ||
				(aggrEvil && vAlign <= -350) ||
				(aggrNeutral && vAlign > -350 && vAlign < 350) ||
				(aggrGood && vAlign >= 350)
			if alignmentHit {
				w.mobFirstHit(ch, vict)
			}
			if aggressive {
				w.mobFirstHit(ch, vict)
			}
			if alignmentHit || aggressive {
				break
			}
		}
	}
	if !ch.IsAlive() || ch.RoomVNum < 0 {
		return false
	}

	// -- Race-hate aggression (src/mobact.c:236-258) --
	// Mobs attack players whose race_hate slots match the mob's race.
	if MobSpecAssign[ch.Proto().VNum] != "shop_keeper" {
		mobRace := ch.Proto().Race
		for _, vict := range w.GetPlayersInRoom(ch.RoomVNum) {
			if vict.IsNPC() {
				continue
			}
			attacked := false
			for i := 0; i < 5 && !attacked; i++ {
				vict.mu.RLock()
				hates := vict.RaceHates[i] == mobRace
				vict.mu.RUnlock()
				if !hates {
					continue
				}
				if !canSeeForPers(ch, vict) {
					continue
				}
				if vict.GetFlags()&(1<<PrfNohassle) != 0 {
					continue
				}
				// AFF_PROTECT_EVIL blocks unless the mob is evil AND a 1-in-6 check passes.
				// #nosec G404 — game RNG, not cryptographic
				if vict.IsAffected(affProtectEvil) && (!mobIsEvil(ch) || mobactNumber(0, 5) != 0) {
					continue
				}
				// #nosec G404 — game RNG, not cryptographic
				if mobactNumber(0, 5) == 0 && ch.CanSpeak() {
					w.RoomEcho(ch.RoomVNum, fmt.Sprintf("'Come to destroy my kin? Die!', exclaims %s.", ch.GetName()), ch.GetName())
				}
				// C: hit(ch, vict, TYPE_UNDEFINED) — mobact.c:254.
				w.mobFirstHit(ch, vict)
				attacked = true
			}
			if attacked {
				break
			}
		}
	}
	if !ch.IsAlive() || ch.RoomVNum < 0 {
		return false
	}

	// -- Mob Memory --
	// C: src/mobact.c:261-282. The remembered victim is the first occupant in
	// room order that is not a mobile, is visible to ch, and does not carry
	// PRF_NOHASSLE. The two warning acts are the two halves of one
	// ROOM_PEACEFUL gate: a speaking mobile exclaims, a silent one growls.
	// The attack that follows is unconditional (R1/R4).
	if hasMobFlag(ch, "memory") && len(ch.Memory) > 0 {
		peaceful := w.roomHasFlag(ch.RoomVNum, "peaceful")
		found := false
		for _, vict := range w.GetPlayersInRoom(ch.RoomVNum) {
			if found {
				break
			}
			if vict.IsNPC() {
				continue
			}
			// C: !CAN_SEE(ch, vict)
			if !canSeeForPers(ch, vict) {
				continue
			}
			// C: PRF_FLAGGED(vict, PRF_NOHASSLE)
			if vict.GetFlags()&(1<<PrfNohassle) != 0 {
				continue
			}
			for _, name := range ch.Memory {
				if name != vict.GetName() {
					continue
				}
				found = true
				if !peaceful {
					if ch.CanSpeak() {
						Act(w, false, ch, nil, nil, nil,
							"'Hey!  You're the fiend that attacked me!!!', exclaims $n.", "", ToRoom)
					} else {
						Act(w, false, ch, nil, nil, nil,
							"You hear a low growl in the back of $n's throat.", "", ToRoom)
					}
				}
				// C: hit(ch, vict, TYPE_UNDEFINED) — mobact.c:279. The attack
				// is unconditional after the acts: damage()'s peaceful gate,
				// not mobact, refuses it.
				w.mobFirstHit(ch, vict)
				break
			}
		}
	}
	if !ch.IsAlive() || ch.RoomVNum < 0 {
		return false
	}

	// -- Helper Mobs --
	// C: src/mobact.c:284-302. A charmed helper whose master is fighting
	// calls do_assist with the master's name and ends its pulse; otherwise it
	// joins the first mobile in room order that is fighting a player it can
	// see. Go has no npc_rescue wiring here: C's npc_rescue (src/mobprog.c:435)
	// is defined but never called, so the port's call was an invention (R4).
	if hasMobFlag(ch, "helper") {
		if ch.IsAffected(affCharm) && ch.GetFollowing() != "" {
			if master := w.followingActor(ch.GetFollowing()); master != nil {
				if c, ok := master.(combat.Combatant); ok && c.GetFightingBody() != nil {
					// C: do_assist(ch, GET_NAME(ch->master), 0, 0)
					w.NPCCommandDirect(ch, "assist", master.GetName())
					return true
				}
			}
		}
		found := false
		for _, vict := range w.COrderedRoomMobs(ch.RoomVNum) {
			if found {
				break
			}
			if vict == ch {
				continue
			}
			target := vict.GetFightingBody()
			if target == nil || target.IsNPC() || target == combat.Combatant(ch) {
				continue
			}
			if !canSeeForPers(ch, target) {
				continue
			}
			found = true
			Act(w, false, ch, vict, nil, nil, "$n jumps to the aid of $N!", "", ToRoom)
			// C: hit(ch, FIGHTING(vict), TYPE_UNDEFINED) — mobact.c:299.
			w.mobFirstHit(ch, target)
		}
	}
	if !ch.IsAlive() || ch.RoomVNum < 0 {
		return false
	}

	// -- MOB_AGGR24: attack players level 24+ --
	// C: src/mobact.c:304-322. Target selection runs first, then the room
	// grin, the optional speak pair (can_speak), and finally hit().
	if hasMobFlag(ch, "aggr24") {
		var vict *Player
		for _, p := range w.GetPlayersInRoom(ch.RoomVNum) {
			// C: !IS_NPC(tmp_ch) && CAN_SEE(ch, tmp_ch) && !PRF_NOHASSLE && !ROOM_PEACEFUL
			if p.IsNPC() {
				continue
			}
			if !canSeeForPers(ch, p) {
				continue
			}
			if p.GetFlags()&(1<<PrfNohassle) != 0 {
				continue
			}
			if w.roomHasFlag(ch.RoomVNum, "peaceful") {
				continue
			}
			if p.GetLevel() >= 24 {
				vict = p
				break
			}
		}
		if vict != nil {
			Act(w, false, ch, nil, nil, nil, "$n grins evilly.", "", ToRoom)
			if ch.CanSpeak() {
				Act(w, false, ch, nil, nil, nil,
					"'Another dark pawn trying to be a knight, eh?', asks $n.", "", ToRoom)
				Act(w, false, ch, nil, nil, nil,
					"$n says, 'I can fix that.'\n\r", "", ToRoom)
			}
			// C: hit(ch, vict, 0) — mobact.c:320.
			w.mobFirstHit(ch, vict)
		}
	}
	if !ch.IsAlive() || ch.RoomVNum < 0 {
		return false
	}

	// -- AGGR24 + AGGRESSIVE + Full HP: attack weaker NPCs --
	// C: src/mobact.c:324-336. The grin act fires at C's point, between
	// selecting the visible weaker mobile and hit().
	if hasMobFlag(ch, "aggr24") && hasMobFlag(ch, "aggressive") && ch.GetHP() == ch.GetMaxHP() {
		for _, vict := range w.COrderedRoomMobs(ch.RoomVNum) {
			if vict == ch {
				continue
			}
			if !canSeeForPers(ch, vict) {
				continue
			}
			if vict.GetLevel()+3 < ch.GetLevel() {
				Act(w, false, ch, nil, nil, nil, "$n grins evilly.", "", ToRoom)
				// C: hit(ch, vict, 0) — mobact.c:334. No peaceful check at
				// selection: damage()'s gate refuses the first swing in a
				// peaceful room and nobody enrols (the room-8162 courier).
				w.mobFirstHit(ch, vict)
				break
			}
		}
	}
	return false
}

func (w *World) scavengerPickup(ch *MobInstance) {
	items := w.GetItemsInRoom(ch.RoomVNum)
	// C only burns this draw when the room actually has contents.
	// #nosec G404 — game RNG, not cryptographic
	if len(items) > 0 && mobactNumber(0, 10) == 0 {
		maxCost := 1 // C: max = 1; items must cost > 1 to be picked up
		var best *ObjectInstance
		for _, obj := range items {
			if !w.canGetObject(ch, obj) { // C: CAN_GET_OBJ(ch, obj)
				continue
			}
			if obj.GetCost() <= maxCost { // GET_OBJ_COST(obj) > max
				continue
			}
			best = obj
			maxCost = obj.GetCost()
		}
		if best != nil {
			w.RemoveItemFromRoom(best, ch.RoomVNum)
			ch.AddToInventory(best)
			Act(w, false, ch, nil, best, nil, "$n gets $p.", "", ToRoom)
		}
	}
}

// mobAssist is do_assist() (src/act.offensive.c:54-98) driven by a mobile, as
// mobile_activity's charmed-master arm calls it (src/mobact.c:287-291).
// FIGHTING(ch) is already false — the pulse skips fighting mobiles — and every
// send_to_char line C aims at ch is dropped, because a mobile has no
// descriptor. What remains observable is the helpee line, the room act, and
// the swing. The opponent scan uses the port's room-occupant helper; C's true
// room-list order is DP-1364.
func (w *World) mobAssist(ch *MobInstance, argument string) {
	if ch == nil {
		return
	}
	// C: if (FIGHTING(ch)) return;
	if ch.GetFightingBody() != nil {
		return
	}
	// C: if (IS_MOUNTED(ch)) { stc("Dismount first!\r\n", ch); return; }
	if ch.IsAffected(affMount) {
		return
	}
	// C: one_argument(argument, arg); then helpee = get_char_room_vis(ch, arg).
	// The lookup is by name and needs CAN_SEE, so a mobile that cannot see its
	// master (an invisible player, say) gets NOPERSON and assists nobody.
	arg, _ := oneArgument(argument)
	if arg == "" {
		return
	}
	tgt, ok := w.resolveCharInRoomAt(ch, ch.GetRoom(), arg)
	if !ok {
		return
	}
	helpee := asActor(tgt.Combatant)
	// C: helpee == ch
	if helpee == nil || Actor(ch) == helpee {
		return
	}
	var opponent Actor
	var opponentCombat combat.Combatant
	for _, to := range w.actChar(ch.GetRoom()) {
		c, ok := to.(combat.Combatant)
		if !ok || to == ch {
			continue
		}
		if any(c.GetFightingBody()) == any(helpee) {
			opponent, opponentCombat = to, c
			break
		}
	}
	// C's "But nobody is fighting $M!" and "You can't see who is fighting $M!"
	// are TO_CHAR lines to a descriptorless mobile, so they are silent.
	if opponent == nil || !canSeeForPers(ch, opponent) {
		return
	}
	// C: act("$N assists you!", 0, helpee, 0, ch, TO_CHAR) — the helpee hears
	// it, and $N is the assisting mobile.
	Act(w, false, helpee, ch, nil, nil, "$N assists you!", "", ToChar)
	// C: act("$n assists $N.", FALSE, ch, 0, helpee, TO_NOTVICT).
	Act(w, false, ch, helpee, nil, nil, "$n assists $N.", "", ToNotVict)
	// C: hit(ch, opponent, TYPE_UNDEFINED) after the audience lines
	// (act.offensive.c:95): draws, then damage()'s gates, then enrolment.
	w.mobFirstHit(ch, opponentCombat)
}

// roomHasOtherOccupant is mobact.c's people scan for the pulse triggers:
// anyone in ch's room other than ch, or with playersOnly, anyone who is not
// a mobile.
func (w *World) roomHasOtherOccupant(ch *MobInstance, playersOnly bool) bool {
	if len(w.GetPlayersInRoom(ch.RoomVNum)) > 0 {
		return true
	}
	if playersOnly {
		return false
	}
	for _, other := range w.GetMobsInRoom(ch.RoomVNum) {
		if other != ch {
			return true
		}
	}
	return false
}

// runPulseScript is run_script(ch, ch, NULL, room, NULL, trigger, LT_MOB)
// for the pulse triggers, and returns the script's result.
func (w *World) runPulseScript(ch *MobInstance, trigger string) bool {
	if ScriptEngine == nil {
		return false
	}
	ctx := ch.CreateSelfScriptContext()
	ctx.World = NewWorldScriptableAdapter(w)
	handled, err := ch.RunScript(trigger, ctx)
	if err != nil {
		slog.Warn("mob pulse script error", "trigger", trigger, "mob_vnum", ch.GetVNum(), "error", err)
	}
	return handled
}
