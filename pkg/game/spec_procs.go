// spec_procs.go — Special procedure implementations for mobiles/objects/rooms.
//
// Ported from Dark Pawns MUD C source (spec_procs.c).
// Each handler is registered via RegisterSpec in an init() function.
//
// Signature: func(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool
//   - cmd is the command string typed by the player (e.g. "practice", "drop", "north")
//   - cmd == "" means the mob triggers on its own pulse/tick
//   - arg is the remainder of the command line after the command
//   - return true if the spec handled the interaction (blocking further processing)
//   - return false if the spec did not handle it

package game

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/zax0rz/darkpawns/pkg/dprng"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/spells"
)

// ================================================================
// Helpers
// ================================================================

func randRange(min, max int) int {
	return dprng.Number(min, max)
}

// citizenNumber is the C citizen special's RNG seam. It is kept separate from
// the general helper so focused tests can pin both conditional draws without
// changing the process-wide stream used by other specials.
var citizenNumber = dprng.Number

// roomMessage delivers pre-rendered text from C act()-equivalent room paths.
// Callers that replace C send_to_room() must use World.SendToRoom instead,
// whose recipient rule differs by allowing PLR_WRITING recipients.
func (w *World) roomMessage(roomVNum int, msg string) {
	w.sendActRoomMessage(roomVNum, msg+"\r\n")
}

// actMessage sends audience-aware messages to occupants in a room.
// toChar is sent to the actor, toVict to the victim, and toRoom to everyone
// else (including switched mobiles). Empty strings are skipped.
// Mirrors C's act() with TO_CHAR / TO_VICT / TO_ROOM.
func (w *World) actMessage(roomVNum int, actor, victim combat.Combatant, toChar, toVict, toRoom string) {
	// C's perform_act capitalizes the substituted line (CAP(lbuf),
	// src/comm.c:2477); every message here mirrors a C act() built from
	// lowercase short descriptions, so the same CAP applies (R1).
	for _, to := range w.actChar(roomVNum) {
		if !w.hasRoomDescriptor(to) || !CanReceiveActActor(to) {
			continue
		}
		if actor != nil && any(to) == any(actor) {
			if toChar != "" {
				to.SendMessage(cap(toChar) + "\r\n")
			}
			continue
		}
		if victim != nil && any(to) == any(victim) {
			if toVict != "" {
				to.SendMessage(cap(toVict) + "\r\n")
			}
			continue
		}
		if toRoom != "" {
			to.SendMessage(cap(toRoom) + "\r\n")
		}
	}
}

// sendToChar writes msg to the player followed by a CRLF terminator. C's
// send_to_char writes its argument verbatim — the terminator lives in the C
// literal (src/comm.c:2335-2339) — so this helper is Go-side sugar for the
// common case where the port dropped the trailing CRLF from the literal.
//
// A caller whose string ALREADY carries its line ending (or that contributes a
// fragment to a line built across several calls, as C's do_gen_door/ok_pick and
// the enter-circle special do) must call ch.SendMessage directly: passing a
// terminated string here appends a second terminator and prints an extra blank
// line the C oracle never wrote. The door and bank families were converted to
// SendMessage for exactly this reason; do not reintroduce a terminated literal
// here.
func sendToChar(ch *Player, msg string) {
	ch.SendMessage(msg + "\r\n")
}

// isMoveCmd is C's IS_MOVE(cmd) (src/interpreter.h:36): cmd 1..6, the six
// movement commands. C tests the resolved command number, so only the full
// direction names reach here — the command interpreter hands special() the
// resolved name (CMD_NAME), never the typed abbreviation.
func isMoveCmd(cmd string) bool {
	switch cmd {
	case "north", "south", "east", "west", "up", "down":
		return true
	}
	return false
}

func (w *World) roomCleanup(roomVNum int) int {
	items := w.GetItemsInRoom(roomVNum)
	totalVal := 0
	for _, obj := range items {
		// C: act("$p vanishes in a puff of smoke!", FALSE, 0, k, 0, TO_ROOM)
		// (src/spec_procs.c:264 and :275). act() renders $p through OBJS and
		// CAPs the first character, so the line begins with the object's name
		// capitalised ("A barrel vanishes…"), and with no actor the audience is
		// the object's own room.
		Act(w, false, nil, nil, obj, nil, "$p vanishes in a puff of smoke!", "", ToRoom)
		// C extract_obj frees the object (src/spec_procs.c:265, :277) and
		// decrements the existing count, so a later reset reloads it; parking
		// in nowhere would keep the count and stop the reload.
		w.ExtractObject(obj, roomVNum)
		cost := obj.GetCost()
		if cost < 1 {
			cost = 1
		}
		v := cost / 10
		if v < 1 {
			v = 1
		}
		if v > 10 {
			v = 10
		}
		totalVal += v
	}
	return totalVal
}

// mobFightingTarget returns the canonical FIGHTING body, independently of
// the mobile's separate AI/scripting Target relationship.
func mobFightingTarget(_ *World, me *MobInstance) combat.Combatant {
	if me == nil {
		return nil
	}
	return me.GetFightingBody()
}

// ================================================================
// MOB SPECIALS
// ================================================================

// guild — practice skills with a guildmaster mob
// specGuild ports the guildmaster mob spec SPECIAL(guild) (spec_procs.c:201).
// It intercepts `practice` for a player standing with the guildmaster: no-arg
// lists the catalog; a named skill/spell is learned (guild-owned mutation),
// gaining MIN(MAXGAIN, MAX(MINGAIN, int_app[INT].learn)) up to the learned cap.
func specGuild(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if ch.IsNPC() || cmd != "practice" {
		return false
	}

	class := ch.GetClass()
	// C: skip_spaces strips leading whitespace only, so a trailing space stays
	// in the find_skill_num argument (src/spec_procs.c:211-213).
	arg = skipSpaces(arg)

	if arg == "" {
		// RenderSkillList already contains the terminal CRLF because the
		// standalone practice command sends it directly.
		ch.SendMessage(RenderSkillList(ch))
		return true
	}
	// Reserve the session up front. The check and the deduction were separated
	// by the skill/level/learned branches, so two concurrent practices both
	// passed the check and one session bought two practices (CWE-367). The
	// intervening refusals refund it, so the byte flow is unchanged.
	if !ch.TrySpendPractices(1) {
		sendToChar(ch, "You do not seem to be able to practice now.")
		return true
	}

	skillNum := FindSkillNum(arg)
	if skillNum < 1 || ch.GetLevel() < ClassSkillMinLevel(class, skillNum) {
		ch.AddPractices(1)
		sendToChar(ch, fmt.Sprintf("You do not know of that %s.", SplSkl(class)))
		return true
	}

	name := SkillStorageName(skillNum)
	learned := pracLearned(class)
	if ch.GetSkill(name) >= learned {
		ch.AddPractices(1)
		sendToChar(ch, "You are already learned in that area.")
		return true
	}

	sendToChar(ch, "You practice for a while...")

	// percent += MIN(MAXGAIN, MAX(MINGAIN, int_app[GET_INT].learn)) (spec_procs.c:242)
	gain := intAppLearn(ch.GetInt())
	if gain < pracMin(class) {
		gain = pracMin(class)
	}
	if gain > pracMax(class) {
		gain = pracMax(class)
	}
	percent := ch.GetSkill(name) + gain
	if percent > learned {
		percent = learned
	}
	ch.SetSkill(name, percent)

	if ch.GetSkill(name) >= learned {
		sendToChar(ch, "You are now learned in that area.")
	}
	return true
}

func specGuildWithPlayerContext(w *World, ctx CharacterSpecialContext, me *MobInstance, cmd, arg string) SpecialResult {
	ch, ok := ctx.Actor.(*Player)
	if !ok {
		return SpecialDeclined
	}
	if cmd == "practice" && skipSpaces(arg) == "" && ctx.PageOutput != nil {
		ctx.PageOutput(RenderSkillList(ch))
		return SpecialHandled
	}
	if specGuild(w, ch, me, cmd, arg) {
		return SpecialHandled
	}
	return SpecialDeclined
}

// intAppLearn returns int_app[intScore].learn with bounds clamping.
func intAppLearn(intScore int) int {
	if intScore < 0 {
		intScore = 0
	}
	if intScore >= len(intApp) {
		intScore = len(intApp) - 1
	}
	return intApp[intScore].Learn
}

// dump — room spec: trash items vanish, player gets XP/gold
func specDump(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	roomVNum := ch.GetRoomVNum()
	_ = w.roomCleanup(roomVNum)

	if cmd != "drop" {
		return false
	}

	// Perform the actual drop (mirrors C's do_drop(ch, argument, cmd, 0)).
	// This moves items from player inventory to the room so they can be valued.
	w.doDrop(ch, me, cmd, arg)

	// Value and remove the dropped items.
	value := w.roomCleanup(roomVNum)
	if value > 0 {
		sendToChar(ch, "You are awarded for outstanding performance.")
		// src/spec_procs.c:282-284 uses act(..., TRUE, ch, ..., TO_ROOM):
		// omit the actor and hide the message from observers who cannot see them.
		Act(w, true, ch, nil, nil, nil, "$n has been awarded by the gods!", "", ToRoom)
		ch.mu.Lock()
		if ch.Level < 3 {
			ch.Exp += value
		} else {
			ch.Gold += value
		}
		ch.mu.Unlock()
	}
	return true
}

// snake — mob spec: poison bite in combat
func specSnake(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "" || me.GetPosition() != combat.PosFighting || me.GetHP() < 0 {
		return false
	}
	// C short-circuits its draw behind FIGHTING(ch) and the same-room check
	// (src/spec_procs.c:338-339); a snake with no same-room victim draws
	// nothing. The victim is the FIGHTING body, not the mobile's separate
	// hunt target.
	vict := me.GetFightingBody()
	if vict == nil || vict.GetRoom() != me.GetRoom() {
		return false
	}
	// #nosec G404 — game RNG, not cryptographic
	if number(0, 32-me.GetLevel()) != 0 {
		return false
	}
	Act(w, true, me, vict, nil, nil, "$n bites $N!", "", ToNotVict)
	Act(w, true, me, vict, nil, nil, "$n bites you!", "", ToVict)
	spells.Cast(me, vict, spells.SpellPoison, me.GetLevel(), w)
	return true
}

// resolveHuntingTarget resolves the active combatant a mobile is hunting:
// retained mobile body ID first, then player ID through a playing descriptor,
// then legacy name-only fallback.
func (w *World) resolveHuntingTarget(m *MobInstance) combat.Combatant {
	if w == nil || m == nil {
		return nil
	}
	m.mu.RLock()
	preyID, playerID, preyName := m.HuntingMobID, m.HuntingID, m.Hunting
	m.mu.RUnlock()

	if preyID != 0 {
		w.mu.RLock()
		prey := w.activeMobs[preyID]
		w.mu.RUnlock()
		if prey != nil {
			return prey
		}
		return nil
	}
	if playerID != "" {
		id, err := parseHuntingPlayerID(playerID)
		if err != nil {
			return nil
		}
		player := w.GetPlayerByID(id)
		if player == nil || !w.playerHasPlayingDescriptor(player) {
			return nil
		}
		return player
	}
	if preyName != "" {
		if player := w.findPlayerByName(preyName); player != nil {
			if !w.playerHasPlayingDescriptor(player) {
				return nil
			}
			return player
		}
		if mob := w.GetMobByName(preyName); mob != nil {
			return mob
		}
	}
	return nil
}

// specSummoner ports SPECIAL(summoner) (src/spec_procs.c:349-386).
// Checks hunting target first, then walks descriptor_list (newest connection
// first) for a playing, visible remembered player in a valid room,
// short-circuiting !number(0, 3) before casting SPELL_SUMMON via
// call_magic(..., CAST_SPELL) and calling hit() if the victim is now in the
// mob's room.
func specSummoner(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "" || me == nil || me.GetPosition() != combat.PosStanding {
		return false
	}

	var vict combat.Combatant
	found := false

	if hunting := w.resolveHuntingTarget(me); hunting != nil {
		vict = hunting
		found = true
	}

	if vict == nil {
		if mem := me.GetMemory(); len(mem) > 0 {
			for _, p := range w.playingPlayersInDescriptorOrder() {
				if p == nil || !canSeeForPers(me, p) || w.GetRoomInWorld(p.GetRoomVNum()) == nil {
					continue
				}
				for _, memName := range mem {
					if memName == p.Name {
						vict = p
						found = true
						break
					}
				}
				if found {
					break
				}
			}
		}
	}

	// #nosec G404 — game RNG, not cryptographic
	if vict != nil && found && dprng.Number(0, 3) == 0 {
		spells.CallMagic(me, vict, nil, spells.SpellSummon, me.GetLevel(), spells.CastSpell, w)
		if me.GetRoomVNum() == vict.GetRoom() {
			if err := w.mobHit(me, vict); err != nil {
				slog.Warn("summoner mobHit failed", "mob", me.GetName(), "target", vict.GetName(), "error", err)
			}
		}
		return true
	}
	return false
}

// thief — mob spec: steals gold
func specThief(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "" || me.GetPosition() != combat.PosStanding {
		return false
	}
	for _, p := range w.GetPlayersInRoom(me.RoomVNum) {
		if !p.IsNPC() && p.GetLevel() < LVL_IMMORT && number(0, 4) == 0 {
			npcSteal(w, me, p)
			return true
		}
	}
	return false
}

func npcSteal(w *World, me *MobInstance, victim *Player) {
	// C src/spec_procs.c:307: GET_LEVEL(victim) >= LVL_IMMORT refuses the steal.
	if victim.IsNPC() || victim.GetLevel() >= LVL_IMMORT {
		return
	}
	if victim.GetPosition() > combat.PosSleeping && number(0, me.GetLevel()) == 0 {
		Act(w, false, me, victim, nil, nil,
			"You discover that $n has $s hands in your wallet.", "", ToVict)
		Act(w, true, me, victim, nil, nil,
			"$n tries to steal gold from $N.", "", ToNotVict)
	} else {
		gold := (victim.GetGold() * randRange(1, 10)) / 100
		if gold > 0 {
			victim.SetGold(victim.GetGold() - gold)
			me.SetGold(me.GetGold() + gold)
		}
	}
}

// castMobSpell is the native NPC cast_spell() path.  Unlike a player command,
// a mob special enters cast_spell() directly, so the procedure must emit the
// verbal component before dispatching call_magic (spell_parser.c:827-909).
func castMobSpell(w *World, me *MobInstance, victim combat.Combatant, spellNum int) bool {
	// Port of C cast_spell() gates in exact order (src/spell_parser.c:832-901).
	// Every refusal sends only to the caster (send_to_char/stc), whose
	// descriptor is absent on autonomous/combat mob specs, and consumes zero
	// RNG draws before returning 0 (gate divergence s00089; R3/R5g).
	if spellNum < 0 || spellNum > 299 { // TOP_SPELL_DEFINE (src/spells.h:260, spell_parser.c:832)
		return false
	}
	// GET_MOB_WAIT is the Lua timer counter, tested nonzero like C's
	// `if (GET_MOB_WAIT(ch))` (src/spell_parser.c:845-849): the unclamped
	// violence drain can leave it negative, and negative still refuses.
	if me.GetWis() == 0 || me.GetInt() == 0 || me.GetMobWait() != 0 {
		return false
	}
	info := spells.GetSpellInfo(spellNum)
	if info == nil {
		return false
	}
	// src/spell_parser.c:851-872: GET_POS(ch) < SINFO.min_position (e.g. a
	// fighting mob picking POS_STANDING SPELL_FLAMESTRIKE in magic_user).
	if me.GetPosition() < int(info.MinPosition) {
		return false
	}
	// src/spell_parser.c:873-877: IS_AFFECTED(ch, AFF_CHARM) && ch->master == tch.
	if me.IsAffected(affCharm) && victim != nil && w.MasterBody(me) == any(victim) {
		return false
	}
	// src/spell_parser.c:878-893: TAR_SELF_ONLY / TAR_NOT_SELF target gates.
	self := victim == combat.Combatant(me)
	if !self && info.HasTarget(spells.TarSelfOnly) {
		return false
	}
	if self && info.HasTarget(spells.TarNotSelf) {
		return false
	}
	// src/spell_parser.c:894-901: MAG_GROUPS requires AFF_GROUP.
	if info.HasRoutine(spells.RoutineGroups) && !me.IsAffected(affGroup) {
		return false
	}
	spells.SaySpell(me, spellNum, victim, nil, w)
	return spells.Cast(me, victim, spellNum, me.GetLevel(), w)
}

// magic_user — mob spec: casts combat spells while fighting
func specMagicUser(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "" || me.GetPosition() != combat.PosFighting || me.GetHP() < 0 {
		return false
	}

	// C walks world[ch->in_room].people — players and mobiles in prepend
	// order — and draws number(0,4) only for a body that is fighting the
	// caster (src/spec_procs.c:417-420); the fallback is FIGHTING(ch), any
	// body.
	var vict combat.Combatant
	for _, body := range w.GetAllCharsInRoom(me.RoomVNum) {
		c, ok := body.(combat.Combatant)
		if !ok {
			continue
		}
		if c.GetFightingBody() != nil && c.GetFightingBody() == combat.Combatant(me) && number(0, 4) == 0 {
			vict = c
			break
		}
	}
	if vict == nil {
		vict = me.GetFightingBody()
	}
	if vict == nil {
		return false
	}

	spellRoll := number(0, me.GetLevel()/2) + me.GetLevel()/2
	switch {
	case spellRoll <= 5:
		castMobSpell(w, me, vict, spells.SpellMagicMissile)
	case spellRoll <= 7:
		castMobSpell(w, me, vict, spells.SpellChillTouch)
	case spellRoll <= 9:
		castMobSpell(w, me, vict, spells.SpellBurningHands)
	case spellRoll <= 11:
		castMobSpell(w, me, vict, spells.SpellShockingGrasp)
	case spellRoll == 12:
		// src/spec_procs.c:450: `if (IS_EVIL(vict) && !IS_EVIL(ch))`
		// dispel-evil, `else if (IS_GOOD(vict) && !IS_GOOD(ch))` dispel-good
		// (src/utils.h:454-455) — a neutral caster dispels good too.
		if !mobIsEvil(me) && combatantAlignment(vict) <= -350 {
			castMobSpell(w, me, vict, spells.SpellDispelEvil)
		} else if !mobIsGood(me) && combatantAlignment(vict) >= 350 {
			castMobSpell(w, me, vict, spells.SpellDispelGood)
		}
	case spellRoll == 13:
		castMobSpell(w, me, vict, spells.SpellLightningBolt)
	case spellRoll == 14:
		if number(0, 10) == 0 {
			castMobSpell(w, me, vict, spells.SpellTeleport)
		}
	case spellRoll >= 15 && spellRoll <= 17:
		castMobSpell(w, me, vict, spells.SpellColorSpray)
	case spellRoll == 20:
		castMobSpell(w, me, vict, spells.SpellHellfire)
	case spellRoll == 25:
		castMobSpell(w, me, vict, spells.SpellFlamestrike)
	case spellRoll == 30:
		castMobSpell(w, me, vict, spells.SpellDisintegrate)
	case spellRoll >= 31 && spellRoll <= 33:
		castMobSpell(w, me, vict, spells.SpellDisrupt)
	case spellRoll == 34:
		castMobSpell(w, me, me, spells.SpellInvulnerability)
	case spellRoll >= 35 && spellRoll <= 36:
		if w.IsOutside(me.GetRoom()) {
			castMobSpell(w, me, vict, spells.SpellFlamestrike)
		}
	case spellRoll == 37:
		if w.IsOutside(me.GetRoom()) {
			castMobSpell(w, me, vict, spells.SpellMeteorSwarm)
		}
	case spellRoll == 38:
		castMobSpell(w, me, vict, spells.SpellDisrupt)
	default:
		castMobSpell(w, me, vict, spells.SpellFireball)
	}
	return true
}

// fighter — mob spec: uses martial skills in combat
func mobCombatSpecialTarget(w *World, me *MobInstance, cmd string) (combat.Combatant, bool) {
	if cmd != "" || me.GetPosition() != combat.PosFighting || me.GetHP() < 0 || me.GetFightingBody() == nil {
		return nil, false
	}
	if me.GetMobWait() != 0 { // SPECIAL(fighter/paladin): nonzero test, src/spec_procs.c:516,544
		return nil, false
	}
	melee := mobFightingTarget(w, me)
	if melee == nil {
		return nil, false
	}
	return melee, true
}

func specFighter(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	melee, ok := mobCombatSpecialTarget(w, me, cmd)
	if !ok {
		return false
	}
	switch number(0, 10) {
	case 1:
		w.NPCCommandDirect(me, "headbutt", melee.GetName(), 1)
	case 2:
		w.NPCCommandDirect(me, "parry", melee.GetName(), 1)
	case 3:
		w.NPCCommandDirect(me, "bash", melee.GetName(), 1)
	case 4:
		w.NPCCommandDirect(me, "berserk", "", 1)
	default:
		return false
	}
	return true
}

// playerFighter is SPECIAL(fighter) run with ch = a player
// (src/spec_procs.c:509-535): wall_guard_ns's command arm hands it the typing
// player as both arguments (src/spec_procs2.c:2268-2270; C-ERRATA E-034), so
// the free martial move — and the swallowed command — belong to the player,
// not the guard. The inner call's cmd is NULL, so only the player's own
// combat state gates the draw. GET_MOB_WAIT(ch) reads mob_specials.wait_state
// (src/utils.h:434), which only mobact sets; a player's is always 0.
func (w *World) playerFighter(ch *Player) bool {
	if ch == nil || ch.GetPosition() != combat.PosFighting || ch.GetHP() < 0 {
		return false
	}
	vict := ch.GetFightingBody()
	if vict == nil {
		return false
	}
	// fighter passes GET_NAME(vict) as the argument (NULL for berserk) and
	// returns TRUE after the call, swallowing the typed command
	// (src/spec_procs.c:522-534).
	switch number(0, 10) {
	case 1:
		w.playerDirectACMD(ch, "headbutt", vict.GetName(), 1)
	case 2:
		w.playerDirectACMD(ch, "parry", vict.GetName(), 1)
	case 3:
		w.playerDirectACMD(ch, "bash", vict.GetName(), 1)
	case 4:
		w.playerDirectACMD(ch, "berserk", "", 1)
	default:
		return false
	}
	return true
}

// playerDirectACMD is a direct C ACMD call with a player ch, as fighter's
// cases make (src/spec_procs.c:524-530). It shares the mobile direct
// dispatcher; the session layer owns the player lane.
func (w *World) playerDirectACMD(ch *Player, commandName, argument string, subcmd int) {
	if w == nil || ch == nil || w.CharacterCommandDirectExecFunc == nil {
		return
	}
	w.CharacterCommandDirectExecFunc(ch, strings.ToLower(strings.TrimSpace(commandName)), argument, subcmd)
}

// paladin — mob spec: paladin combat
func specPaladin(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	melee, ok := mobCombatSpecialTarget(w, me, cmd)
	if !ok {
		return false
	}
	switch number(0, 8) {
	case 0:
		w.NPCCommandDirect(me, "parry", melee.GetName(), 1)
	case 1:
		w.NPCCommandDirect(me, "bash", melee.GetName(), 1)
	case 2:
		w.NPCCommandDirect(me, "charge", melee.GetName(), 1)
	case 3:
		castMobSpell(w, me, melee, paladinDispelSpell(me))
	case 5:
		w.NPCCommandDirect(me, "disarm", melee.GetName(), 1)
	}
	return true
}

func paladinDispelSpell(me *MobInstance) int {
	if mobIsEvil(me) {
		return spells.SpellDispelGood
	}
	return spells.SpellDispelEvil
}

// guild_guard — mob spec: blocks unauthorized entry
func specGuildGuard(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd == "flee" || cmd == "escape" || cmd == "retreat" {
		sendToChar(ch, "You try to flee inside the guild but the guard stops you!")
		Act(w, false, ch, nil, nil, nil,
			// C's act format ends with its own \r\n (spec_procs.c:580);
			// act() appends the second — the room's blank line.
			"$n tries to flee inside the guild but the guard block $s way!\r\n", "", ToRoom)
		return true
	}
	direction, moving := guildGuardDirection(cmd)
	if !moving || me.IsAffected(affBlind) {
		if me.IsFighting() {
			return specFighter(w, nil, me, "", "")
		}
		return false
	}
	if ch.GetLevel() >= LVL_IMMORT || isRemortOnlyClass(ch.GetClass()) || w.IsHunting(ch.GetName(), false) {
		return false
	}
	roomVNum := ch.GetRoomVNum()
	for _, e := range GuildInfo {
		if ch.GetClass() != e.Class && roomVNum == e.Room && direction == e.Direction {
			sendToChar(ch, "The guard humiliates you, and blocks your way.")
			Act(w, false, ch, nil, nil, nil,
				"The guard humiliates $n, and blocks $s way.", "", ToRoom)
			return true
		}
	}
	return false
}

// guildGuardDirection maps a resolved movement command to guild_info's
// direction index. C compares cmd_info's command number against
// guild_info[i][2] after IS_MOVE(cmd) (src/spec_procs.c:585-599); the resolved
// name is the port's handle on that number, so the typed abbreviations no
// longer appear. cmd_info's number is one-based (RESERVED is 0,
// src/interpreter.c:311-319), so this returns that number minus 1, as do_move
// does for perform_move (src/act.movement.c:365).
func guildGuardDirection(cmd string) (int, bool) {
	switch cmd {
	case "north":
		return 0, true
	case "east":
		return 1, true
	case "south":
		return 2, true
	case "west":
		return 3, true
	case "up":
		return 4, true
	case "down":
		return 5, true
	default:
		return -1, false
	}
}

func isRemortOnlyClass(class int) bool {
	switch class {
	case ClassMagus, ClassAvatar, ClassAssassin, ClassPaladin, ClassRanger, ClassMystic:
		return true
	default:
		return false
	}
}

// puff — mob spec: ambient random speech/emotes on pulse
func specPuff(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "" {
		return false
	}
	if me.GetHP() < 0 {
		puffSay(w, me, "Shit, I'm dead.")
		return true
	}
	switch number(0, 90) {
	case 0:
		puffSay(w, me, "My god!  It's full of stars!")
	case 1:
		puffSay(w, me, "How'd all those fish get up here?")
	case 2:
		puffSay(w, me, "I'm a very female dragon.")
	case 3:
		puffSay(w, me, "I've got this peaceful, easy feeling.")
	case 4, 5, 6:
		return true
	case 7:
		puffSay(w, me, "Goddamn, what a trip! Listen to those colors!")
	case 8:
		puffSay(w, me, "Bring out your dead!")
	case 9:
		puffSay(w, me, "Rule number 6...there is NO rule number 6.")
	case 10:
		puffSay(w, me, "To be rich is no longer a sin...its a MIRACLE!")
	case 11, 12:
		return true
	case 13:
		puffEmote(w, me, "$n looks at you and then breaks out in a fit of laughter!")
	case 14:
		return true
	case 15:
		puffSay(w, me, "What is the sound of down?")
	case 16:
		return true
	case 17:
		puffEmote(w, me, "$n wonders where she left that darn wand.")
	case 18, 19:
		return true
	case 20, 21:
		puffSay(w, me, "Do you want to stroke my tail?")
	case 22:
		return true
	case 23, 24:
		puffEmote(w, me, "$n does female stuff.")
	case 25:
		return true
	case 26:
		puffEmote(w, me, "$n contemplates the meaning of life.")
	case 27:
		puffSay(w, me, "NIH!")
	case 28, 29, 30:
		return true
	case 31, 32:
		puffEmote(w, me, "$n rocks out to some funky beats.")
	case 33, 34, 35, 36:
		return true
	case 37, 38, 39:
		puffSay(w, me, "I'm gonna kick your ASS!")
	case 40, 41, 42:
		return true
	default:
		return false
	}
	return true
}

func puffSay(w *World, me *MobInstance, saying string) {
	w.NPCCommandDirect(me, "say", saying)
}

func puffEmote(w *World, me *MobInstance, emote string) {
	Act(w, true, me, nil, nil, nil, emote, "", ToRoom)
}

// fido — mob spec: dog scavenges corpses
func specFido(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if me.IsFighting() || cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 {
		return false
	}
	items := w.GetItemsInRoom(me.RoomVNum)
	for _, obj := range items {
		if obj.GetTypeFlag() == ITEM_CONTAINER && obj.GetValue(3) != 0 {
			Act(w, false, me, nil, nil, nil, "$n savagely devours a corpse.", "", ToRoom)
			// Spill corpse contents to the room before extracting the corpse.
			// Matches C src/spec_procs.c:735-741: obj_from_obj + obj_to_room.
			for len(obj.GetContents()) > 0 {
				content := obj.GetContents()[0]
				if err := w.MoveObjectToRoomFront(content, me.RoomVNum); err != nil {
					slog.Error("MoveObjectToRoom failed in fido spec", "obj_vnum", content.GetVNum(), "room", me.RoomVNum, "error", err)
					return false
				}
			}
			// C extract_obj frees the corpse (src/spec_procs.c:742) and
			// decrements the existing count, so a later reset reloads it.
			w.ExtractObject(obj, me.RoomVNum)
			return true
		}
	}
	return false
}

// janitor — mob spec: cleans up items
func specJanitor(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 {
		return false
	}
	items := w.GetItemsInRoom(me.RoomVNum)
	for _, obj := range items {
		// C uses CAN_WEAR(i, ITEM_WEAR_TAKE) and the reversed isname(i->name,
		// "corpse") call at src/spec_procs.c:759.
		if !obj.IsTakeable() || cIsName(obj.GetKeywords(), "corpse") {
			continue
		}
		Act(w, false, me, nil, nil, nil, "$n picks up some trash.", "", ToRoom)
		// Move to janitor's inventory through the canonical path. C obj_to_char
		// prepends, so preserve that order for later player-visible inspection.
		if err := w.MoveObjectToMobInventoryFront(obj, me); err != nil {
			slog.Error("MoveObjectToMobInventoryFront failed in janitor spec", "obj_vnum", obj.GetVNum(), "mob", me.GetVNum(), "error", err)
			return false
		}
		return true
	}
	return false
}

// cityguard — mob spec: guards patrol, arrest outlaws, and protect citizens.
// Ported from src/spec_procs.c:771-821. Handles the reachable autonomous
// branches; fighter() is a shared callee owned by mob.fighter.
func specCityguard(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// src/spec_procs.c:776: `if (cmd || !AWAKE(ch)) return FALSE;` — AWAKE is
	// POS > POS_SLEEPING (src/utils.h:450), so sleeping and resting guards
	// must not act.
	if cmd != "" || me.GetPosition() <= combat.PosSleeping {
		return false
	}

	// C's mobile_activity() skips fighting mobs before calling a special, so
	// this branch is only relevant to the command path, where cityguard's
	// cmd gate has already returned FALSE. Keep the direct C call path explicit
	// for callers that invoke the proc synchronously in focused tests.
	if me.IsFighting() {
		return specFighter(w, ch, me, cmd, arg)
	}

	players := w.GetPlayersInRoom(me.RoomVNum)

	// Scan for outlaws — attack on sight (src/spec_procs.c:785-796). C gates
	// this branch with CAN_SEE and emits an act() template, not a pre-rendered
	// room string.
	for _, tch := range players {
		if !canSee(me, tch) || tch.GetFlags()&(1<<uint(PlrOutlaw)) == 0 {
			continue
		}
		Act(w, false, me, nil, nil, nil,
			"$n says, 'We don't like OUTLAWS like you in this city!'", "", ToRoom)
		if err := w.mobHit(me, tch); err != nil {
			slog.Warn("cityguard outlaw attack failed", "guard", me.GetName(), "target", tch.GetName(), "error", err)
		}
		return specFighter(w, ch, me, cmd, arg)
	}

	// cityguard() calls breed_killer() before its protection scan. Keep this
	// nested special on the same C call path; it is not a random 5% cityguard
	// action (src/spec_procs.c:799-801, src/spec_procs2.c:1679-1722).
	if specBreedKiller(w, nil, me, "", "") {
		return true
	}

	// Find the lowest-aligned visible combatant attacking a good-aligned target
	// (src/spec_procs.c:799-821). The C condition intentionally allows either
	// side of the fight to be an NPC; preserve that topology here.
	var evil cityguardAlignedCombatant
	var evilTarget cityguardAlignedCombatant
	maxEvil := 1000
	for _, candidate := range cityguardRoomCombatants(w, me.RoomVNum) {
		tch, ok := candidate.(cityguardAlignedCombatant)
		if !ok {
			continue
		}
		if !canSee(me, tch) || tch.GetFightingBody() == nil {
			continue
		}
		align := tch.GetAlignment()
		target := tch.GetFightingBody()
		targetAligned, ok := target.(cityguardAlignedCombatant)
		if targetAligned == nil || !ok || align >= maxEvil || (!tch.IsNPC() && !target.IsNPC()) {
			continue
		}
		maxEvil = align
		evil = tch
		evilTarget = targetAligned
	}
	if evil != nil && evilTarget.GetAlignment() >= 0 {
		Act(w, false, me, evil, nil, nil,
			"$n says, 'You just pissed me off, $N!'", "", ToRoom)
		if err := w.mobHit(me, evil); err != nil {
			slog.Warn("cityguard protect attack failed", "guard", me.GetName(), "target", evil.GetName(), "error", err)
		}
		return specFighter(w, ch, me, cmd, arg)
	}

	return false
}

type cityguardAlignedCombatant interface {
	combat.Combatant
	GetAlignment() int
}

// cityguardRoomCombatants mirrors the C world[].people walk closely enough
// for the cityguard's visible protection scan. The Go world stores players and
// mobs separately, so retain both sets at this boundary.
// cityguardRoomCombatants returns every room occupant in C's world[room].people
// order (newest arrival first).
func cityguardRoomCombatants(w *World, roomVNum int) []combat.Combatant {
	people := w.actChar(roomVNum)
	actors := make([]combat.Combatant, 0, len(people))
	for _, person := range people {
		if body, ok := person.(combat.Combatant); ok {
			actors = append(actors, body)
		}
	}
	return actors
}

// mobHit mirrors C hit(): a mob special's swing consumes hit()'s draws and
// runs damage()'s gates against the pre-enrolment state, enrolling both
// sides at the damage point only when the damage is not refused
// (fight.c:1318-1445). Production worlds always provide the canonical
// initial-attack seam; a nil engine cannot reproduce hit(), so it errors.
func (w *World) mobHit(attacker *MobInstance, defender combat.Combatant) error {
	if w.combatEngine == nil {
		return fmt.Errorf("mob special without combat engine cannot attack %q", defender.GetName())
	}
	// A special that swings at a body C has flagged for extraction but not yet
	// freed (src/handler.c:1194-1209) still runs hit(): the to-hit and damage
	// draws happen and damage() then refuses the flagged corpse (src/fight.c:
	// 1319-1326). cityguard's outlaw scan reaches this every time it kills its
	// outlaw in the same pass it re-scans the room (src/spec_procs.c:785-793).
	if combat.BodyRetired(defender) {
		if swinger, ok := w.combatEngine.(interface {
			PerformPendingBodySwing(combat.Combatant, combat.Combatant) error
		}); ok {
			return swinger.PerformPendingBodySwing(attacker, defender)
		}
	}
	if hitter, ok := w.combatEngine.(interface {
		PerformDeferredInitialAttack(combat.Combatant, combat.Combatant) error
	}); ok {
		return hitter.PerformDeferredInitialAttack(attacker, defender)
	}
	starter, hasDeferredStarter := w.combatEngine.(interface {
		StartCombatFromMob(combat.Combatant, combat.Combatant) error
	})
	var err error
	if hasDeferredStarter {
		err = starter.StartCombatFromMob(attacker, defender)
	} else {
		err = w.combatEngine.StartCombat(attacker, defender)
	}
	if err != nil {
		return err
	}
	if initial, ok := w.combatEngine.(interface {
		PerformInitialAttack(combat.Combatant, combat.Combatant) error
	}); ok {
		return initial.PerformInitialAttack(attacker, defender)
	}
	return nil
}

// mayorState holds per-mob state for the mayor path-walking system.
// Keyed by mob instance ID. Goroutine-safe via mayorMu.
type mayorState struct {
	path string
	pos  int // current index into path
}

var (
	mayorMu     sync.Mutex
	mayorStates = map[int]*mayorState{}
)

// mayorOpenPath and mayorClosePath are the mayor's daily walk routes.
// Ported from src/spec_procs.c:823-924.
// Characters: 0-3=direction(N/E/S/W), W=wake, S=sleep, a-e/E=emote/say, O=open gate, C=close gate, .=done.
const (
	mayorOpenPath  = "W3a3003b33000c111d0d111Oe333333Oe22c222112212111a1S."
	mayorClosePath = "W3a3003b33000c111d0d111CE333333CE22c222112212111a1S."
)

// specMayor — mob spec: daily walk schedule (New Thalos mayor opens/closes bazaar).
// Ported from src/spec_procs.c:823-924.
func specMayor(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || me == nil {
		return false
	}

	mayorMu.Lock()
	st, exists := mayorStates[me.GetID()]
	if !exists {
		st = &mayorState{}
		mayorStates[me.GetID()] = st
	}
	mayorMu.Unlock()

	if st.path == "" || st.pos >= len(st.path) {
		switch timeInfo.Hours {
		case 6:
			mayorMu.Lock()
			st.path, st.pos = mayorOpenPath, 0
			mayorMu.Unlock()
		case 20:
			mayorMu.Lock()
			st.path, st.pos = mayorClosePath, 0
			mayorMu.Unlock()
		default:
			return false
		}
	}

	if cmd != "" || st.path == "" || me.GetPosition() < combat.PosSleeping || me.GetPosition() == combat.PosFighting {
		return false
	}

	mayorMu.Lock()
	if st.pos >= len(st.path) {
		mayorMu.Unlock()
		return false
	}
	action := st.path[st.pos]
	st.pos++
	mayorMu.Unlock()

	switch action {
	case '0', '1', '2', '3':
		w.performMoveMob(me, int(action-'0'), true)
	case 'W':
		me.SetPosition(combat.PosStanding)
		Act(w, false, me, nil, nil, nil, "$n awakens and groans loudly.", "", ToRoom)
	case 'S':
		me.SetPosition(combat.PosSleeping)
		Act(w, false, me, nil, nil, nil, "$n lies down and instantly falls asleep.", "", ToRoom)
	case 'a':
		Act(w, false, me, nil, nil, nil, "$n says 'Hello Honey!'", "", ToRoom)
		Act(w, false, me, nil, nil, nil, "$n smirks.", "", ToRoom)
	case 'b':
		Act(w, false, me, nil, nil, nil, "$n says 'What a view!  I must get something done about that dump!'", "", ToRoom)
	case 'c':
		Act(w, false, me, nil, nil, nil, "$n says 'Vandals!  Youngsters nowadays have no respect for anything!'", "", ToRoom)
	case 'd':
		Act(w, false, me, nil, nil, nil, "$n says 'Good day, citizens!'", "", ToRoom)
	case 'e':
		Act(w, false, me, nil, nil, nil, "$n says 'I hereby declare the bazaar open!'", "", ToRoom)
	case 'E':
		Act(w, false, me, nil, nil, nil, "$n says 'I hereby declare Bourbon closed!'", "", ToRoom)
	case 'O':
		w.mobGenDoor(me, "gate", scmdUnlock)
		w.mobGenDoor(me, "gate", scmdOpen)
	case 'C':
		w.mobGenDoor(me, "gate", scmdClose)
		w.mobGenDoor(me, "gate", scmdLock)
	case '.':
		mayorMu.Lock()
		st.path, st.pos = "", 0
		mayorMu.Unlock()
	}
	// C's SPECIAL(mayor) returns FALSE after every path action so normal
	// mobile activity continues (src/spec_procs.c:849-924).
	return false
}

// dragonBreathSpell returns the spell selected by SPECIAL(dragon_breath)'s
// exact VNUM switch (src/spec_procs.c:937-954). The default is intentional:
// an assigned future dragon still uses C's fire-breath fallback.
func dragonBreathSpell(vnum int) int {
	switch vnum {
	case 4209, 4705:
		return spells.SpellFrostBreath
	case 11000:
		return spells.SpellAcidBreath
	case 11001, 20027:
		return spells.SpellLightningBreath
	case 11002:
		return spells.SpellFireBreath
	default:
		return spells.SpellFireBreath
	}
}

// specDragonBreath — mob spec: lair threat and breath weapon.
// Ported from src/spec_procs.c:926-983. The autonomous caller reaches the
// non-fighting branch; the combat engine reaches the fighting branch after
// the ordinary NPC attack loop, matching fight.c:1898-2032.
func specDragonBreath(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if me == nil || cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 {
		return false
	}

	spell := dragonBreathSpell(me.GetVNum())
	fighting := mobFightingTarget(w, me)
	if fighting != nil {
		if me.GetPosition() > combat.PosSleeping && me.GetPosition() < combat.PosFighting {
			w.NPCCommandDirect(me, "stand", "")
		} else if number(0, 3) == 0 {
			spells.CallMagic(me, fighting, nil, spell, me.GetLevel(), spells.CastBreath, w)
			return specMagicUser(w, nil, me, "", "")
		}
		return true
	}

	for _, victim := range w.GetPlayersInRoom(me.GetRoom()) {
		if !canSee(me, victim) || victim.GetFlags()&(1<<PrfNohassle) != 0 {
			continue
		}
		Act(w, true, me, nil, nil, nil, "$n looks at you.", "", ToRoom)
		Act(w, true, me, nil, nil, nil, "$n growls, 'So, you have found my lair...'", "", ToRoom)
		Act(w, true, me, nil, nil, nil, "$n exclaims, 'For that you must die!'", "", ToRoom)
		// C still calls mag_areas when its selected room victim is dead or
		// pending extraction. mag_damage consumes the saving throw before
		// damage() rejects that victim (src/magic.c:1611-1615, 825-827;
		// src/fight.c:1318-1325). Keep that draw even though no second breath
		// message or damage reaches the dead player.
		spells.CallMagic(me, victim, nil, spell, me.GetLevel(), spells.CastBreath, w)
		return true
	}
	return false
}

// citizen — mob spec: random greetings.
// Ported from src/spec_procs.c:986-1032. C calls this with ch==the mob on
// autonomous/combat paths, while command dispatch supplies the player as ch;
// the nil/non-nil distinction preserves that NPC gate in this signature.
func specCitizen(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if me == nil || ch != nil || cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 {
		return false
	}

	if me.GetFightingBody() != nil {
		if me.GetPosition() > combat.PosSleeping && me.GetPosition() < combat.PosFighting {
			w.NPCCommandDirect(me, "stand", "")
		}
		return false
	}

	if citizenNumber(0, 19) != 0 {
		return false
	}

	switch citizenNumber(1, 10) {
	case 1:
		Act(w, true, me, nil, nil, nil, "$n jingles some change in $s pocket.", "", ToRoom)
	case 2:
		Act(w, true, me, nil, nil, nil, "$n stares into the sky.", "", ToRoom)
		Act(w, true, me, nil, nil, nil, "$n says, 'Looks like rain. *sigh*'", "", ToRoom)
	case 3:
		Act(w, true, me, nil, nil, nil, "$n glances at you out of the corner of $s eye.", "", ToRoom)
	case 4:
		Act(w, true, me, nil, nil, nil, "$n mumbles something about the price of a crappy loaf of bread.", "", ToRoom)
	case 5:
		Act(w, true, me, nil, nil, nil, "$n kicks a pebble out of the road.", "", ToRoom)
	case 6:
		Act(w, true, me, nil, nil, nil, "$n looks at you and shouts 'Repent! The end is near!'", "", ToRoom)
	case 7:
		Act(w, true, me, nil, nil, nil, "$n eyes your coin purse.", "", ToRoom)
	case 8:
		Act(w, true, me, nil, nil, nil, "$n looks around for the cityguards just before giving you the bird.", "", ToRoom)
	}

	// C returns FALSE even when it emits a room message, allowing the rest of
	// mobile_activity() to continue with its normal AI work.
	return false
}

// cuchi — mob spec: Easter egg + random speech.
// Matches src/spec_procs.c:1034-1071.
func specCuchi(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	// C's CMD_IS("pat") gate is command-table based, so autonomous dispatch
	// (cmd == "") and every other command fall through without side effects.
	if cmd != "pat" || ch == nil || me == nil {
		return false
	}

	// The C act() calls use ch as the actor and TO_ROOM, so the command actor
	// receives only the two stc() messages and everyone else receives the two
	// room messages. The literal Cuchi is intentional; it is not me's runtime
	// short description.
	sendToChar(ch, "You pat Cuchi on the head and rub around her ears.")
	Act(w, false, ch, nil, nil, nil, "$n pats Cuchi on the head and rubs around her ears.", "", ToRoom)

	if ch.GetName() == "Orodreth" {
		// C also sets GET_LEVEL(ch) = LVL_IMPL here (spec_procs.c:1049), a
		// name-based backdoor. Deliberate security divergence, approved by
		// Zach (DP-1373): the purr flavour stays, the promotion does not.
		sendToChar(ch, "Cuchi purrs at you contently.")
		Act(w, false, ch, nil, nil, nil, "Cuchi purrs contently at $n.", "", ToRoom)
	} else {
		ch.mu.Lock()
		ch.Gold += 10
		ch.mu.Unlock()
		sendToChar(ch, "Cuchi purrs at you and bestows a gift from the gods.")
		Act(w, false, ch, nil, nil, nil, "Cuchi purrs at $n and bestows a gift from the gods.", "", ToRoom)
	}

	return true
}

// miniThiefNumber pins the unassigned special's conditional C draws in direct-call tests.
var miniThiefNumber = dprng.Number

// mini_thief ports SPECIAL(mini_thief) (src/spec_procs.c:1072-1135).
func specMiniThief(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if w == nil || me == nil || cmd != "" || me.GetPosition() <= combat.PosSleeping || !me.IsNPC() || me.GetHP() < 0 {
		return false
	}
	if miniThiefNumber(0, 19) != 0 {
		return false
	}

	var victim *Player
	for _, player := range w.GetPlayersInRoom(me.GetRoom()) {
		if player.IsNPC() || !CanSee(me, player) || player.GetLevel() >= LVL_IMMORT || player.GetLevel() < 5 {
			continue
		}
		victim = player
		break
	}
	if victim == nil {
		return false
	}

	skillRoll := miniThiefNumber(1, 100)
	if skillRoll < 35 {
		amount := miniThiefNumber(10, 25)
		gold := victim.GetGold()
		if gold <= 2*amount {
			amount = gold / 5
		}
		me.SetGold(me.GetGold() + amount)
		victim.SetGold(victim.GetGold() - amount)
		if skillRoll < 10 {
			return true
		}
		sendBodyMessage(w, victim, fmt.Sprintf("You catch %s's hand coming out of your coin purse.\r\n", me.GetName()))
		Act(w, false, me, victim, nil, nil, "$N catchs $n's hand leaving thier coin purse a little lighter.", "", ToRoom)
		return true
	}
	if skillRoll < 75 {
		sendBodyMessage(w, victim, fmt.Sprintf("You catch %s's hand going into your coin purse.\r\n", me.GetName()))
		Act(w, false, me, victim, nil, nil, "$N catchs $n's hand entering thier coin purse.", "", ToRoom)
		return true
	}
	return true
}

// specUndeadKnight is shared by black_undead_knight and red_undead_knight
// (src/spec_procs.c:1144-1268): a knight that is already fighting taunts,
// otherwise it scans the room's mobiles in C's people order for the hated
// knight and attacks the first one whose !number(0,2) roll passes.
// Both specials are declared at src/spec_assign.c:108-109 but never
// ASSIGNMOB'd, so neither C nor Go ever dispatches them; the body is ported
// faithfully anyway. battleCry is the caller's battle-cry format verbatim
// (src/spec_procs.c:1197/:1256), so the string census can vouch for both
// colour lines without a concatenated segment.
func specUndeadKnight(w *World, me *MobInstance, cmd string, hatedVNum int, battleCry string, taunt func()) bool {
	// src/spec_procs.c:1151: !AWAKE(ch) || !IS_NPC(ch) || cmd || GET_HIT(ch) < 0.
	// Go's me is always a *MobInstance, so !IS_NPC(ch) can never reject (R5e).
	if cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 {
		return false
	}
	if me.IsFighting() {
		taunt()
		return true
	}
	for _, m := range w.COrderedRoomMobs(me.GetRoomVNum()) {
		if m.VNum == hatedVNum && number(0, 2) == 0 {
			Act(w, false, me, nil, nil, nil, battleCry, "", ToRoom)
			if err := w.mobHit(me, m); err != nil {
				slog.Warn("undead knight mobHit failed", "mob", me.GetName(), "target", m.GetName(), "error", err)
			}
			return true
		}
	}
	return false
}

// black_undead_knight — mob spec: taunts + hates red undead
func specBlackUndeadKnight(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	return specUndeadKnight(w, me, cmd, 18402, "$n sees the knight dressed in red and gives a battle cry!", func() {
		switch randRange(1, 20) {
		case 1:
			Act(w, false, me, nil, nil, nil, "$n screams, 'Protect the kingdom!'", "", ToRoom)
		case 2:
			Act(w, false, me, nil, nil, nil, "$n shouts, 'If I'm going to hell, your going with me!'", "", ToRoom)
		case 3:
			Act(w, false, me, nil, nil, nil, "$n says, 'You dirty rotten scoundrel.  I'm gonna make you very sorry.'", "", ToRoom)
		case 4:
			Act(w, false, me, nil, nil, nil, "$n says, 'I know what your thinking...'", "", ToRoom)
			Act(w, false, me, nil, nil, nil, "$n says, 'Did he fire five shots, or did he fire six.'", "", ToRoom)
			Act(w, false, me, nil, nil, nil, "$n says, 'Well let me ask you...'", "", ToRoom)
			Act(w, false, me, nil, nil, nil, "$n asks, 'Do you feel lucky PUNK?  Well... DO YOU?'", "", ToRoom)
		case 5:
			Act(w, false, me, nil, nil, nil, "$n claims, 'I am the greatest!'", "", ToRoom)
		}
	})
}

// red_undead_knight — mob spec: taunts + hates black undead
func specRedUndeadKnight(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	return specUndeadKnight(w, me, cmd, 18401, "$n sees the knight dressed in black and gives a battle cry!", func() {
		switch randRange(1, 20) {
		case 1:
			Act(w, false, me, nil, nil, nil, "$n screams, 'Protect the homeland!'", "", ToRoom)
		case 2:
			Act(w, false, me, nil, nil, nil, "$n shouts, 'If you think you have had a bad day before, watch this!'", "", ToRoom)
		case 3:
			Act(w, false, me, nil, nil, nil, "$n says, 'Don't ever argue with the big dog,'", "", ToRoom)
			Act(w, false, me, nil, nil, nil, "$n says, 'cause the big dog is always right.'", "", ToRoom)
		case 4:
			Act(w, false, me, nil, nil, nil, "$n says, 'There's more that one way to skin a cat:'", "", ToRoom)
			Act(w, false, me, nil, nil, nil, "$n continues: 'Way number 15 -- Krazy Glue and a toothbrush.'", "", ToRoom)
		case 5:
			Act(w, false, me, nil, nil, nil, "$n says, 'A friend with weed is a friend indeed.'", "", ToRoom)
		}
	})
}

// mickey — mob spec: harasses and attacks (from Natural Born Killers)
// Ported statement-for-statement from SPECIAL(mickey)
// (src/spec_procs.c:1269-1371). Go has no mini_mud runtime mode, so
// !mini_mud always holds; ch != nil maps C's !IS_NPC(ch) (autonomous
// dispatch passes a nil player, src/spec_procs.c:1274).
func specMickey(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if me == nil || ch != nil || cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 {
		return false
	}
	if me.IsFighting() {
		if me.GetPosition() > combat.PosSleeping && me.GetPosition() < combat.PosFighting {
			// C: do_stand(ch, "", 0, 0) (src/spec_procs.c:1280), which emits the
			// ordinary stand acts for the mobile's position.
			w.doPositionCommand(me, positionCommandSpecs[0], nil)
		} else {
			// C case 5 (:1301-1303) has no break and falls into default
			// (:1304-1305, a break); one number(1,10) draw either way (R3).
			switch randRange(1, 10) {
			case 1:
				Act(w, false, me, nil, nil, nil, "$n shouts, 'I'll always love you Mal, no matter what!'", "", ToRoom)
			case 2:
				Act(w, false, me, nil, nil, nil, "$n asks, 'Do you believe in fate?'", "", ToRoom)
			case 3:
				Act(w, false, me, nil, nil, nil, "$n says, 'You're not centered.'", "", ToRoom)
			case 4:
				Act(w, false, me, nil, nil, nil, "$n shouts, 'When they come and ask you who did this, tell them it was Mickey and Mallory Knox!'", "", ToRoom)
			case 5:
				Act(w, false, me, nil, nil, nil, "$n states, 'It's not nice to point.'", "", ToRoom)
			default:
				break
			}
		}
		return true
	}
	// Non-combat approach (src/spec_procs.c:1310-1370): the first visible
	// non-NOHASSLE player in the room, tracked in GET_ALIGNMENT.
	var victim *Player
	for _, candidate := range w.GetPlayersInRoom(me.GetRoomVNum()) {
		if !canSee(me, candidate) {
			continue
		}
		if candidate.GetFlags()&(1<<uint(PrfNohassle)) != 0 {
			continue
		}
		victim = candidate
		if victim.GetID() != me.GetAlignment() {
			me.ResetTalk()
			me.SetAlignment(victim.GetID())
		}
		break
	}
	if victim == nil {
		return false
	}
	chances := 0
	if me.GetTalk(1) != 0 {
		chances++
	}
	if me.GetTalk(2) != 0 {
		chances++
	}
	switch chances {
	case 0:
		wakeBody(w, me, victim.GetName(), nil)
		Act(w, false, me, victim, nil, nil, "$n says, '$N, I'm gonna kill you.'", "", ToRoom)
		me.SetTalk(1, 1)
		return true
	case 1:
		// C's IS_NPC(victim) arm (:1342) is dead: the loop above admits
		// only players. Keep it for fidelity (R4).
		if victim.IsNPC() {
			w.DoFlee(victim)
		} else {
			Act(w, false, me, victim, nil, nil, "$n asks, 'And you wanna know why?'", "", ToRoom)
		}
		me.SetTalk(2, 1)
		return true
	default:
		if w.roomHasFlag(me.GetRoomVNum(), "peaceful") {
			Act(w, false, me, victim, nil, nil, "$n says, 'I'll tell you later, $N'.", "", ToRoom)
			Act(w, false, me, victim, nil, nil, "$n walks out the door and vanishes.", "", ToRoom)
			if err := w.MobTransfer(me, 11369); err != nil {
				slog.Warn("Mickey transfer to MICKSROOM failed", "mob", me.GetName(), "error", err)
			}
		} else {
			Act(w, false, me, victim, nil, nil, "$n says, 'Shit $N, I'm a natural born killer.'.", "", ToRoom)
			if err := w.mobHit(me, victim); err != nil {
				slog.Warn("Attack failed in spec proc", "mob", me.GetName(), "error", err)
			}
		}
		me.ResetTalk()
	}
	return true
}

// mallory — mob spec: barks + calls mickey for revenge
// Ported statement-for-statement from SPECIAL(mallory)
// (src/spec_procs.c:1374-1422). Always returns FALSE (DP-1413, DP-1455);
// Go has no mini_mud runtime mode, so !mini_mud always holds (see
// specMickey).
func specMallory(w *World, ch *Player, me *MobInstance, cmd string, arg string) bool {
	if me == nil || ch != nil || cmd != "" || me.GetPosition() <= combat.PosSleeping || me.GetHP() < 0 {
		return false
	}
	if me.IsFighting() {
		if me.GetPosition() > combat.PosSleeping && me.GetPosition() < combat.PosFighting {
			w.doPositionCommand(me, positionCommandSpecs[0], nil)
		} else {
			switch randRange(1, 10) {
			case 1:
				Act(w, false, me, nil, nil, nil, "$n asks, 'How do you like me now?'", "", ToRoom)
			case 2:
				Act(w, false, me, nil, nil, nil, "$n says, 'That was the worst head I've ever got.'", "", ToRoom)
			case 3:
				Act(w, false, me, nil, nil, nil, "$n asks, 'How sexy am i now, fucker?'", "", ToRoom)
				Act(w, false, me, nil, nil, nil, "$n asks, 'How sexy am i NOW?'", "", ToRoom)
			case 4:
			case 5:
				Act(w, false, me, nil, nil, nil, "$n giggles madly.", "", ToRoom)
			default:
				Act(w, false, me, nil, nil, nil, "$n shouts, 'You stupid biiitch!'", "", ToRoom)
			}
		}
		// Revenge mallory (src/spec_procs.c:1412-1419): the newest Mickey
		// (7969, src/spec_procs.c:1267) in C's character_list order.
		mickey := newestMickey(w)
		if mickey == nil {
			return false
		}
		if mickey.IsHunting() {
			return false
		}
		w.SetHuntingTarget(mickey, me.GetFightingBody())
	}
	return false
}

// newestMickey returns the newest live mobile with MICKEY's vnum in C's
// newest-first character_list order (src/shop.c:1345-1350,
// src/spec_procs.c:1267), or nil.
func newestMickey(w *World) *MobInstance {
	for _, oc := range w.cOrderedCharacters() {
		if oc.mob != nil && oc.mob.GetVNum() == 7969 {
			return oc.mob
		}
	}
	return nil
}

// ================================================================
// Initialization — registers all spec procs into SpecRegistry
// ================================================================

func init() {
	RegisterSpec("guild", specGuild)
	RegisterPlayerContextSpec("guild", specGuildWithPlayerContext)
	RegisterSpec("dump", specDump)
	RegisterSpec("snake", specSnake)
	RegisterSpec("summoner", specSummoner)
	RegisterSpec("thief", specThief)
	RegisterSpec("magic_user", specMagicUser)
	RegisterSpec("fighter", specFighter)
	RegisterSpec("paladin", specPaladin)
	RegisterSpec("guild_guard", specGuildGuard)
	RegisterSpec("puff", specPuff)
	RegisterSpec("fido", specFido)
	RegisterSpec("janitor", specJanitor)
	RegisterSpec("cityguard", specCityguard)
	RegisterSpec("mayor", specMayor)
	RegisterSpec("dragon_breath", specDragonBreath)
	RegisterSpec("citizen", specCitizen)
	RegisterSpec("cuchi", specCuchi)
	RegisterSpec("mini_thief", specMiniThief)
	RegisterSpec("black_undead_knight", specBlackUndeadKnight)
	RegisterSpec("red_undead_knight", specRedUndeadKnight)
	RegisterSpec("mickey", specMickey)
	RegisterSpec("mallory", specMallory)
}
