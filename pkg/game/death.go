package game

// death.go — implements die() / raw_kill() / make_corpse() from fight.c
//
// Original Dark Pawns behavior (fight.c):
//   die(ch):         gain_exp(ch, -(GET_EXP(ch)/3)); raw_kill(ch)
//   raw_kill(ch):    stop_fighting, clear affects, make_corpse, extract_char
//   make_corpse(ch): create container obj named "<name> corpse",
//                    transfer all inventory+equipment+gold into it,
//                    place corpse in room (or mortal_start_room if NOWHERE)
//
// Extraction is deferred until the next heartbeat, matching C's
// extract_char()/extract_pending_chars() lifecycle. A player is not
// synchronously respawned by the death path.

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/zax0rz/darkpawns/pkg/parser"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/events"
	"github.com/zax0rz/darkpawns/pkg/spells"

	"github.com/zax0rz/darkpawns/pkg/metrics"
)

// conLossNumber is the RNG seam for die_with_killer's two CON-loss draws
// (src/fight.c:603, :606). Production uses the shared deterministic stream;
// focused tests pin both gates so the unfloored decrement is observable inside
// one death.
var conLossNumber = number

// Con loss probability thresholds — from fight.c die_with_killer()
// These exactly mirror the C logic:
//
//	level 1-4:  always lose 1 con (no random check)
//	level 5-9:  lose 1 con on !number(0,1) = 50% (ConLossLevel5Chance = 2 means 1-in-2)
//	level 10+:  lose 1 con on !number(0,2) = 33% (ConLossLevel10Chance = 3 means 1-in-3)
//	level 5+:   also get the first check (GET_LEVEL(ch) > 5 && !number(0,3) in C)
//
// The C code actually does:
//
//	if (GET_LEVEL(ch) > 5 && !number(0,3)) // 1/4 chance, 3/4 no loss
//	if (GET_LEVEL(ch) > 20 && !number(0,5)) // 1/6 additional chance for second con
//
// This means:
//
//	level 1-5:   no CON loss from die_with_killer (the >5 check fails)
//	level 6-20:  !number(0,3) = 25% chance lose 1 con
//	level 21+:   same 25% + additional !number(0,5) = 16.7% chance for 2nd con
const (
	ConLossCheckChance  = 4  // !number(0,3) = 3/4 chance skip, 1/4 chance lose 1 con
	ConLossSecondChance = 6  // !number(0,5) = 5/6 chance skip, 1/6 chance lose 2nd con
	ConLossMinLevel     = 6  // Level > 5 → minimum level 6 for any CON loss
	ConLossSecondLevel  = 21 // Level > 20 → minimum level 21 for second CON loss
)

// Corpse decay timers — src/config.c:85-86
// max_npc_corpse_time = 5, max_pc_corpse_time = 10 (in ticks)
const (
	MaxNPCCorpseTime = 5
	MaxPCCorpseTime  = 10
)

// counter_procs milestones — fight.c:1252-1310
// Milestone kills that grant stat boosts (MAX_HIT/MAX_MANA/MAX_MOVE++)
var counterProcsBoostMilestones = map[int]bool{
	1000: true, 2000: true, 10000: true, 20000: true,
	30000: true, 40000: true, 50000: true,
}

// Milestone kills that just heal to full
var counterProcsHealMilestones = map[int]bool{
	5000: true, 15000: true, 25000: true, 35000: true, 45000: true,
}

// LoadRoomNowhere is C's NOWHERE (-1, structs.h) as a saved load-room value:
// a character whose record carries it falls back to the start rooms at the
// next login (interpreter.c:2194-2201).
const LoadRoomNowhere = -1

// MortalStartRoom is the vnum of the mortal start room (config.c: mortal_start_room = 8004)
const MortalStartRoom = 8004

// NewbieStartRoom is the vnum of the newbie intro room for brand-new characters.
// interpreter.c line 2241: char_to_room(d->character, real_room(8099))
const NewbieStartRoom = 8099

// NewbieHometownRoom returns the room where the newbie intro sends a character.
// spec_procs.c start_room maps hometown 1/2/3 to Kir Drax'in/Kir-Oshi/Alaozar.
func NewbieHometownRoom(hometown int) int {
	switch hometown {
	case 1:
		return 8162
	case 2:
		return 18201
	case 3:
		return 21202
	default:
		return MortalStartRoom
	}
}

// ImmortStartRoom is where immortals (level >= LVL_IMMORT) start (config.c: immort_start_room = 1204)
const ImmortStartRoom = 1204

// FrozenStartRoom is where frozen/punished players are held (config.c: frozen_start_room = 1202)
const FrozenStartRoom = 1202

// DonationRoom1 and DonationRoom2 are the community donation areas (config.c: donation_room_*)
const (
	DonationRoom1 = 8053
	DonationRoom2 = 18204
)

// IsDonationRoom returns true if the given room VNUM is a donation room.
func IsDonationRoom(vnum int) bool {
	return vnum == DonationRoom1 || vnum == DonationRoom2
}

// SelectLoginRoom ports the load-room selection every main-menu entry runs
// (src/interpreter.c:2191-2210):
//
//	if ((load_room = GET_LOADROOM(ch)) != NOWHERE)
//	  load_room = real_room(load_room);
//	if (load_room == NOWHERE) {          /* saved NOWHERE, or bad vnum */
//	  if (GET_LEVEL(ch) >= LVL_IMMORT) load_room = r_immort_start_room;
//	  else                              load_room = r_mortal_start_room;
//	}
//	if (PLR_FLAGGED(ch, PLR_FROZEN))     load_room = r_frozen_start_room;
//	if (load_room < 0)                   load_room = r_mortal_start_room;
//
// A valid saved load room wins over the start rooms; PLR_FROZEN overrides both
// (2203-2204); a load room whose vnum no longer resolves falls back to the
// level-based start room exactly like real_room's failure. The final < 0 belt
// (2207-2208) is subsumed by the resolution check.
func (w *World) SelectLoginRoom(p *Player) int {
	room := p.GetLoadRoom()
	if room != roomNowhere {
		if _, ok := w.GetRoom(room); !ok {
			room = roomNowhere
		}
	}
	if (p.GetFlags() & (1 << uint(PlrFrozen))) != 0 {
		return FrozenStartRoom
	}
	if room != roomNowhere {
		return room
	}
	if p.GetLevel() >= LVL_IMMORT {
		return ImmortStartRoom
	}
	return MortalStartRoom
}

// Instakill performs an immortal instakill extraction without XP, counters,
// or penalties.
// Source: src/act.offensive.c do_kill() calls raw_kill(vict, TYPE_SLASH)
// (fight.c:534-577) directly — no die()/die_with_killer bookkeeping. raw_kill
// sends the death cry, makes the corpse, and extracts the victim; C defers
// the actual extraction (and the victim's return to the main menu) to the
// next heartbeat's extract_pending_chars, so nothing further reaches the
// victim's connection synchronously.
func (w *World) Instakill(victim, killer combat.Combatant, attackType int) {
	if victim.IsNPC() {
		w.handleMobDeath(victim, killer, attackType)
		return
	}

	player, ok := victim.(*Player)
	if !ok {
		return
	}

	// raw_kill proper — do_kill calls it directly (src/act.offensive.c →
	// raw_kill, fight.c:534-577), so the full strip sequence runs here too:
	// affects, tattoo, nightbreed (not just AFF_WEREWOLF), unmount, and mob
	// memory/hunting, then the cry.
	w.rawKillPreCorpse(player)

	w.deathCry(player)

	// make_corpse: everything carried, worn, and the gold go into the corpse.
	var inventoryItems []*ObjectInstance
	player.mu.Lock()
	if player.Inventory != nil {
		inventoryItems = player.Inventory.TakeAll()
	}
	var equipmentItems []*ObjectInstance
	if player.Equipment != nil {
		for _, item := range player.Equipment.GetEquippedItems() {
			equipmentItems = append(equipmentItems, item)
		}
		player.Equipment.mu.Lock()
		player.Equipment.slots = make(map[EquipmentSlot]*ObjectInstance)
		player.Equipment.mu.Unlock()
	}
	player.mu.Unlock()
	if len(equipmentItems) > 0 {
		player.AffectTotal()
	}
	// make_corpse takes each worn item through unequip_char, dropping every
	// lit light from the room's counter before the corpse holds it
	// (src/fight.c:406-407; src/handler.c:779-782).
	for _, item := range equipmentItems {
		if room := player.GetRoom(); room >= 0 && isLitLightSource(item) {
			w.mu.Lock()
			w.adjustRoomLight(room, -1)
			w.mu.Unlock()
		}
	}
	playerGold := player.GetGold()
	player.SetGold(0)

	roomVNum := player.GetRoom()
	if attackType == 93 { // SPELL_DISINTEGRATE
		w.makeDust(player, inventoryItems, equipmentItems, roomVNum, playerGold, attackType)
	} else {
		// C's make_corpse never calls obj_to_char/obj_from_char (fight.c:399,
		// 406-407), so PLR_CRASH keeps its pre-death state across the corpse
		// transfer; the port's container moves would set it.
		wasCrash := player.NeedsCrashSave()
		corpse := w.makeCorpse(player.GetName(), player.GetSex(), inventoryItems, equipmentItems, roomVNum, attackType, playerGold, false, player.GetWeight())
		// C make_corpse ends with obj_to_room(corpse, ...) (fight.c:423-427).
		if err := w.MoveObjectToRoomFront(corpse, roomVNum); err != nil {
			slog.Warn("MoveObjectToRoomFront failed in instakill", "corpse_vnum", corpse.GetVNum(), "room", roomVNum, "error", err)
		}
		player.RestoreCrashFlagAfterCorpse(wasCrash)
	}

	// C extract_char only queues the victim; extract_pending_chars drains it on
	// the next heartbeat, where extract_char_final returns a live descriptor to
	// CON_MENU. No invented resurrection bytes reach the victim synchronously
	// (R4).
	// src/act.offensive.c:160 calls raw_kill directly; unlike die_with_killer
	// (src/fight.c:618), it does not assign POS_DEAD. Preserve AWAKE for
	// final-extraction follower notices (src/utils.c:422-423).
	w.QueuePlayerExtraction(player)
}

// changeAlignment shifts a player's alignment based on the victim's alignment.
// Source: src/fight.c:484-502 change_alignment(ch, victim).
func changeAlignment(player *Player, victimAlign int) {
	// Neutral victims do not affect alignment.
	if victimAlign > -350 && victimAlign < 350 {
		return
	}
	newAlign := player.GetAlignment() + (-victimAlign-player.GetAlignment())>>4
	if newAlign > 1000 {
		newAlign = 1000
	}
	if newAlign < -1000 {
		newAlign = -1000
	}
	player.SetAlignment(newAlign)
}

// HandleDeath is the DeathFunc set on the combat engine.
// It handles both player and mob death faithfully to the original.
// This is called for combat deaths (die_with_killer).
// Source: fight.c die_with_killer() uses GET_EXP(ch)/37
func (w *World) HandleDeath(victim, killer combat.Combatant, attackType int) {
	// Capture killer info once for both branches and the shared kill-counter block.
	killerName := ""
	if killer != nil {
		killerName = killer.GetName()
	}

	if victim.IsNPC() {
		// DP-963: idempotent death guard for mobs. The alive CAS filters out
		// concurrent HandleDeath calls for the same mob (two goroutines
		// both delivering lethal damage). Only the first caller proceeds;
		// the second finds alive already false and returns immediately.
		// Without this guard, AwardMobKillXP and Kills++ would fire twice.
		//
		// One C death legitimately reaches here with alive already false:
		// do_kill's raw_kill flags a body without setting POS_DEAD and
		// without a death branch (src/act.offensive.c:155-161;
		// src/fight.c:534-578), so a later swing whose damage() gates pass
		// on the standing body runs the full death branch again — exp,
		// kills, die_with_killer and a second raw_kill (src/fight.c:1634-
		// 1691, 610-622). A flagged body distinguishes the two cases here:
		// MobFlagExtract is set only after a death branch claimed (program
		// order below), so an unclaimed flagged body is exactly raw_kill's
		// leftover. Its re-death is single-shot — C refuses a third at
		// POS_DEAD (src/fight.c:617), which redeathClaim holds atomically.
		if mob, ok := victim.(*MobInstance); ok {
			if !mob.alive.CompareAndSwap(true, false) {
				if !mob.HasMobFlag(MobFlagExtract) || !mob.redeathClaim.CompareAndSwap(false, true) {
					return
				}
			} else {
				mob.redeathClaim.Store(true)
			}
		}

		// Capture mob vnum/exp/gold before the mob is removed from the world.
		// Source: src/fight.c:1634-1667 — damage() awards the victim's XP/gold.
		mobExp := 0
		mobGold := 0
		mobVNum := 0
		mobLevel := 0
		if mob, ok := victim.(*MobInstance); ok && mob.Proto() != nil {
			mobExp = mob.GetExp()
			mobGold = mob.GetGold()
			mobVNum = mob.Proto().VNum
			mobLevel = mob.GetLevel()
		}
		// Publish typed event bus event
		if w.Events != nil {
			if err := w.Events.Publish(context.Background(), events.MobKilledEvent{
				KillerID: killerName,
				MobVNum:  mobVNum,
				RoomVNum: victim.GetRoom(),
			}); err != nil {
				slog.Warn("Publish MobKilledEvent failed", "killer", killerName, "mob_vnum", mobVNum, "error", err)
			}
		}
		// Capture victim alignment for the alignment shift inside AwardMobKillXP.
		// Source: fight.c:1667 — change_alignment is called inside the gain path.
		victimAlign := 0
		if al, ok := victim.(interface{ GetAlignment() int }); ok {
			victimAlign = al.GetAlignment()
		}

		// Award XP, gold, and alignment shift to killer and party members.
		// fight.c group_gain() lines 708-830; change_alignment at line 704.
		if killer != nil {
			victimActor, _ := victim.(Actor)
			w.AwardMobKillXP(killer, victimActor, mobExp, mobGold, mobLevel, victimAlign)
			if kp, ok := killer.(*Player); ok && kp.AutoGold && mobGold != 0 && !w.combatIsInGroup(killer) {
				if mob, ok := victim.(*MobInstance); ok {
					Act(w, false, kp, mob, nil, nil, "$n loots some gold from the corpse of $N.", "", ToRoom)
					mob.SetGold(0)
				}
			}
		}
		// damage() awards XP/autogold before raw_kill's cry and corpse
		// (src/fight.c:1644-1667, 1691, 573-578).
		w.recordKill(killer)
		// die_with_killer's first line drains the victim's experience by
		// 1/37 for every character — mobiles included, because gain_exp's
		// immortal guard only skips PCs (src/fight.c:588;
		// src/limits.c:287-291). The drained value stays visible through
		// the deferred-extraction window.
		if mob, ok := victim.(*MobInstance); ok {
			drained := max(0, mob.GetExp()-mob.GetExp()/37)
			mob.mu.Lock()
			mob.Runtime.ExpOverride = &drained
			mob.mu.Unlock()
		}
		// die_with_killer's dying spec arm (src/fight.c:590-594): a
		// spec-flagged victim's own special runs once more, with FIGHTING set
		// to the killer. The special is dispatched with cmd 0 against the
		// dying body's own state (POS_DEAD, HP below zero); gates written
		// against that state act — puff says "Shit, I'm dead."
		// (src/spec_procs.c:619-623), never_die fully heals and cancels the
		// death tail below (src/spec_procs2.c:2075-2090).
		if killer != nil {
			if mob, ok := victim.(*MobInstance); ok && mob.HasMobFlag(MobFlagSpec) {
				if spec := GetMobSpec(mob.GetVNum()); spec != nil {
					mob.SetFightingBody(killer)
					spec(w, nil, mob, "", "")
				}
			}
		}
		if mob, ok := victim.(*MobInstance); ok && mob.GetHP() >= 0 {
			// never_die-style cancel: die_with_killer's HP<0 tail never runs
			// (src/fight.c:599) — no stop_fighting, no POS_DEAD, no raw_kill —
			// but damage()'s attitude-loot and autoloot tail still does
			// (src/fight.c:1693-1712), against the still-standing body. The
			// body stays in the world, so undo the death guard's latch.
			mob.SetAlive(true)
			w.attitudeLootAfterKill(killer, victim)
			w.quanLoGossipAfterKill(killer, victim)
			if playerKiller, ok := killer.(*Player); ok && killer != victim && playerKiller.GetFlags()&(1<<PrfAutoLoot) != 0 {
				w.DoGet(playerKiller, "all corpse")
			}
			return
		}
		w.finishMobDeath(victim, killer, attackType)
	} else {
		w.recordKill(killer)
		w.handlePlayerDeath(victim, true, attackType, killerName, killer) // combat death with killer
		// die_with_killer's stop_fighting(killer) (src/fight.c:615-616).
		w.stopKillerAfterDie(killer)
		w.attitudeLootAfterKill(killer, victim)
		// Publish typed event bus event
		if w.Events != nil {
			if err := w.Events.Publish(context.Background(), events.PlayerKilledEvent{
				KillerID: killerName,
				VictimID: victim.GetName(),
				RoomVNum: victim.GetRoom(),
			}); err != nil {
				slog.Warn("Publish PlayerKilledEvent failed", "killer", killerName, "victim", victim.GetName(), "error", err)
			}
		}
		w.quanLoGossipAfterKill(killer, victim)
	}
}

func (w *World) finishMobDeath(victim, killer combat.Combatant, attackType int) {
	w.handleMobDeath(victim, killer, attackType)
	// die_with_killer's stop_fighting(killer) (src/fight.c:615-616): the
	// killer leaves the fight its lethal blow ended; other combatants
	// still fighting the flagged body do not (src/handler.c:1147-1151).
	w.stopKillerAfterDie(killer)
	w.attitudeLootAfterKill(killer, victim)
	w.quanLoGossipAfterKill(killer, victim)
	if playerKiller, ok := killer.(*Player); ok && killer != victim && playerKiller.GetFlags()&(1<<PrfAutoLoot) != 0 {
		// C damage() runs the ordinary do_get only after die_with_killer
		// and its attitude-loot tail have returned (src/fight.c:1691-1712).
		w.DoGet(playerKiller, "all corpse")
	}
}

// recordKill preserves damage()'s bookkeeping before die_with_killer
// (src/fight.c:1689-1691), without changing counter_procs reward logic.
func (w *World) recordKill(killer combat.Combatant) {
	// Increment kill counter and check milestone blessings — fight.c:1689-1690.
	// C fires GET_KILLS(ch)++ and counter_procs(ch) for ALL kills, including PK.
	// DP-963: guard Kills++ with player.mu to prevent data race under concurrent
	// HandleDeath calls (same killer, multiple mob kills). Extract kills before
	// calling counter_procs to avoid reentrant lock (counter_procs calls ch.Lock()).
	if kp, ok := killer.(*Player); ok && kp != nil {
		kp.mu.Lock()
		kp.Kills++
		kills := kp.Kills
		kp.mu.Unlock()
		w.counter_procs(kp, kills)
	} else if killer != nil && killer.IsNPC() {
		// Every mob prototype points at C's one dummy_mob.player_specials
		// record, so the kill count is shared by all NPCs. counter_procs itself
		// returns immediately for NPCs (src/fight.c:1252-1254).
		w.mobKillCount.Add(1)
	}
}

// HandleNonCombatDeath handles non-combat deaths (bleed-out, legacy).
// Source: fight.c die() uses GET_EXP(ch)/3
func (w *World) HandleNonCombatDeath(victim combat.Combatant) {
	if victim.IsNPC() {
		w.handleMobDeath(victim, nil, -1) // TYPE_UNDEFINED
	} else {
		w.handlePlayerDeath(victim, false, -1, "") // non-combat death, TYPE_UNDEFINED, no killer
	}
}

// handleMobDeath implements the normal NPC death path.
// Original: make_corpse (transfers inventory+equipment+gold), extract_char.
func (w *World) handleMobDeath(victim combat.Combatant, killer combat.Combatant, attackType int) {
	w.unmountRawKillBody(victim)
	// raw_kill strips a mob victim's affects and clears every mob's memory of
	// and hunt for it before death_cry (src/fight.c:544-572). RawKillCombatant
	// runs both on its own path before calling here; they are idempotent.
	if m, ok := victim.(*MobInstance); ok {
		m.removeRawKillAffects()
	}
	w.forgetRawKillVictim(victim.GetName())
	// raw_kill cries while the victim is still in the room, then silently
	// builds the corpse (src/fight.c:573-578, 258-427; R1/R4).
	combat.DeathCry(victim)
	metrics.Death()
	roomVNum := victim.GetRoom()

	// Find the MobInstance
	w.mu.Lock()
	var deadMob *MobInstance
	var deadMobID int
	var equipmentItems []*ObjectInstance
	var inventoryItems []*ObjectInstance
	for id, mob := range w.activeMobs {
		if mob == victim {
			deadMob = mob
			deadMobID = id
			break
		}
	}
	// MED-011: mark dead and remove from active list immediately.
	// Prevents two combat rounds from targeting the same mob.
	if deadMob != nil {
		deadMob.SetAlive(false)
		// Unequip before retiring the owner: later corpse transfers cannot
		// resolve an owner that has already left activeMobs (R5e).
		deadMob.mu.Lock()
		inventoryItems = append(inventoryItems, deadMob.Inventory...)
		deadMob.Inventory = nil
		deadMob.Flags |= 1 << uint(MobFlagExtract)
		for _, item := range inventoryItems {
			item.Location = LocNowhere()
		}
		for slot := 0; slot < NumWears; slot++ {
			if item := deadMob.unequipMobileLocked(w, slot); item != nil {
				equipmentItems = append(equipmentItems, item)
			}
		}
		deadMob.mu.Unlock()
		w.pendingMobileExtractions[deadMob] = struct{}{}
		// C's extract_char only sets MOB_EXTRACT and counts the pending
		// extraction (src/handler.c:1194-1209); the body leaves
		// character_list and world[room].people in extract_char_final, run by
		// extract_pending_chars at the start of the next heartbeat
		// (src/comm.c:805, src/handler.c:1221-1248). The body therefore stays
		// addressable for the rest of this pulse: room listings hide it
		// (MOB_EXTRACT), but get_char_room_vis still finds it, which is why C
		// answers `hit <dead mob>` with a full swing — to-hit and damage draws
		// included — before damage()'s gates refuse it. Removing it here made
		// the port answer "They don't seem to be here." and lose that draw
		// (carve-depth, R1/R3).
	}
	w.mu.Unlock()

	if deadMob == nil {
		return
	}
	// raw_kill's own stop (src/fight.c:541-542): only the dying body leaves
	// combat here. Survivors still fighting it keep their FIGHTING pointer at
	// the flagged corpse and keep swinging at it until extract_char_final
	// (src/handler.c:1147-1151); sweeping them here would end their turns a
	// heartbeat early and drop those draws.
	w.stopRawKillBody(deadMob)

	// Cancel all pending events for this mob.
	// Source: events.c event_cancel() — in original, extract_char would
	// clean up any pending events tied to the character.
	if w.EventQueue != nil {
		w.EventQueue.CancelBySource(deadMobID)
	}

	// make_corpse: create a container object in the room
	// Transfer BOTH inventory items AND all equipped slots into the corpse container
	// Source: fight.c:make_corpse() lines ~383-410

	// Transfer gold into corpse (as money objects)
	mobGold := deadMob.GetGold()

	// HIGH-013: If the killer is a player with AutoGold, gold was already
	// awarded via AwardMobKillXP. Don't also put it in the corpse or it
	// gets duplicated (player gets gold + can loot gold from corpse).
	corpseGold := mobGold
	if killer != nil && !killer.IsNPC() {
		if pk, ok := killer.(*Player); ok && pk.AutoGold {
			corpseGold = 0
		}
	}

	// Check for SPELL_DISINTEGRATE (93) - use makeDust instead
	if attackType == 93 || rawKillRace(deadMob) == combat.RACE_UNDEAD || rawKillRace(deadMob) == combat.RACE_VAMPIRE {
		w.makeDust(deadMob, inventoryItems, equipmentItems, roomVNum, corpseGold, attackType)
	} else {
		corpseKeywords := deadMob.GetName()
		if deadMob.Proto() != nil && deadMob.Proto().Keywords != "" {
			corpseKeywords = deadMob.Proto().Keywords
		}
		corpse := w.makeCorpse(deadMob.GetName(), deadMob.GetSex(), inventoryItems, equipmentItems, roomVNum, attackType, corpseGold, true, deadMob.Weight, corpseKeywords)
		// C make_corpse ends with obj_to_room(corpse, ...) (fight.c:423-427).
		if err := w.MoveObjectToRoomFront(corpse, roomVNum); err != nil {
			slog.Warn("MoveObjectToRoomFront failed in mob death", "corpse_vnum", corpse.GetVNum(), "room", roomVNum, "error", err)
		}
	}

	// Decrement spawner instance count so the mob can respawn on next zone reset.
	// Without this, zone max-in-world checks stay saturated for killed mob vnums.
	if w.spawner != nil {
		w.spawner.RemoveMobInstance(deadMob.VNum, deadMob)
	}

	// HIGH-016: Clear MOB_MEMORY grudges for this mob.
	// Matches C handler.c:clearMemory(ch) in extract_char — clears the dying mob's own memory.
	clearMemory(deadMob)

	// Matches C fight.c:raw_kill forget() loop — make other mobs with MOB_MEMORY
	// forget about this dead mob.
	for _, mob := range w.GetAllMobs() {
		if mob.HasMobFlag(MobFlagMemory) && mob.IsAlive() {
			mob.Forget(deadMob.GetShortDesc())
		}
	}
}

// RawKillCombatant implements the C raw_kill tail for a command that owns its
// authored act ordering. Player extraction stays on combat.RawKill's callback
// bridge; NPCs use the game death path so their corpse and active-mob removal
// are performed without combat XP/kills bookkeeping (R1/R3/R5e).
func (w *World) RawKillCombatant(victim combat.Combatant, attackType int) {
	w.rawKillCombatant(victim, attackType, nil)
}

func (w *World) rawKillCombatant(victim combat.Combatant, attackType int, killer combat.Combatant) {
	if victim == nil || victim.GetRoom() < 0 {
		return
	}
	if victim.IsNPC() {
		victim.StopFighting()
		if m, ok := victim.(*MobInstance); ok {
			m.removeRawKillAffects()
			m.RemoveAffected(affWerewolf)
			if m.IsAffected(affVampire) {
				m.RemoveAffected(affVampire)
				if m.GetMana() > m.GetMaxMana() {
					m.SetMana(m.GetMaxMana())
				}
			}
			w.unmountRawKillBody(m)
			w.forgetRawKillVictim(m.GetName())
		}
		w.handleMobDeath(victim, nil, attackType)
		return
	}
	combat.RawKill(victim, attackType, killer)
}

// handlePlayerDeath implements die()/die_with_killer() + raw_kill() for players.
// Original:
//
//	die_with_killer(): gain_exp(ch, -(GET_EXP(ch)/37))  (combat death)
//	die():             gain_exp(ch, -(GET_EXP(ch)/3))   (non-combat death)
//	raw_kill(): stop_fighting, make_corpse, extract_char
//
// CON loss (die_with_killer only, fight.c lines 598-607):
//
//	if GET_LEVEL(ch) > 5 && !number(0,3):  lose 1 con (1/4 chance)
//	if GET_LEVEL(ch) > 20 && !number(0,5): lose 1 more con (1/6 additional chance)
//
// Extraction is deferred to the next heartbeat, matching extract_char() /
// extract_pending_chars() in handler.c. The session layer then returns the
// descriptor to the login menu.
func (w *World) handlePlayerDeath(victim combat.Combatant, isCombatDeath bool, attackType int, killerName string, killerBodies ...combat.Combatant) {
	// Player half of deaths_total; the mob half is handleMobDeath
	// below. The two split by species and never call each other, so a death is
	// counted exactly once no matter which of the raw_kill paths reached it.
	metrics.Death()
	roomVNum := victim.GetRoom()

	// Find the Player
	player, ok := victim.(*Player)
	if !ok {
		return
	}

	extractMask := uint64(1 << uint(plrExtractBit))
	// extract_char() is idempotent while a player is queued. This also closes
	// the sequential duplicate-delivery window after the CAS latch resets.
	if player.GetFlags()&extractMask != 0 {
		return
	}

	// DP-943: idempotent death guard. Concurrent kills (combat tick + skill/spell
	// session goroutine) can both drop the same player to <=0 HP. Only the first
	// caller runs the full death path; the second finds dying already set and
	// no-ops. In production this window is narrow (HP > 0 after respawn), but
	// the guard protects against the theoretical race.
	if !player.dying.CompareAndSwap(false, true) {
		return
	}
	defer player.dying.Store(false)

	// In the single-threaded C original, die()/die_with_killer() are only ever
	// reached with HP already <= 0.
	if player.GetHP() > 0 {
		return
	}

	// fight.c:1671-1681: the death goes to the syslog (BRF, LVL_IMMORT), and
	// a pkill flags the killer outlaw.
	//
	// R1a: C builds this line with world[victim->in_room].name (:1673-1680).
	// During Crash_load in_room is NOWHERE and world is a heap pointer
	// (src/act.comm.c:42), so world[-1] reads the allocator's chunk header and
	// the reference dereferences whatever pointer sits there — it does not
	// produce a room name to reproduce. The port prints the empty segment its
	// room lookup yields for an unresolvable vnum; the rest of the line
	// (name, killer, the BRF/LVL_IMMORT/file flags) is C's.
	if killerName != "" {
		roomName := ""
		if room, roomOK := w.GetRoom(roomVNum); roomOK {
			roomName = room.Name
		}
		line := fmt.Sprintf("%s killed by %s at %s", player.GetName(), killerName, roomName)
		var killer *Player
		if len(killerBodies) != 0 {
			// Live combat supplies the actual body; an NPC name must never
			// select an unrelated player's credit or outlaw flags.
			killer, _ = killerBodies[0].(*Player)
		} else {
			// Legacy direct death adapters designate a unique player name.
			killer, _ = w.GetPlayer(killerName)
		}
		if killer != nil && killer != player {
			line = "(PK) " + line
			// Flag killer as outlaw if the victim wasn't already an outlaw.
			if player.GetFlags()&(1<<uint(PlrOutlaw)) == 0 {
				killer.SetPlrFlag(PlrOutlaw, true)
			}
			killer.PKs++
		}
		MudLog(line, MudlogBrief, lvlImmort, true)
	}

	w.observePlayerDeath(player)
	var observedKiller combat.Combatant
	if len(killerBodies) != 0 {
		observedKiller = killerBodies[0]
	}
	w.recordPlayerDeath(player, observedKiller, "unknown")

	// Death counter — fight.c:1689. GET_DEATHS(victim)++ is unconditional.
	player.Deaths++
	player.LastDeath = time.Now().Unix()

	// EXP loss — both C paths call gain_exp, so its level gate and its
	// -max_exp_loss clamp apply: die_with_killer passes -(GET_EXP/37)
	// (src/fight.c:590) and die() passes -(GET_EXP/3) (:628).
	if isCombatDeath {
		w.GainExp(player, -(player.GetExp() / 37))
	} else {
		w.GainExp(player, -(player.GetExp() / 3))
	}

	// CON loss — fight.c die_with_killer() lines 598-607
	// Only applies to combat deaths (die_with_killer path). C decrements
	// real_abils.con with NO floor (src/fight.c:605-607); affect_total is what
	// clamps the effective CON to 0..18, so enough deaths reach effective
	// CON 0 and C's croak (src/comm.c:748-754) and "You are too unhealthy to
	// play!" entry gate (src/interpreter.c:2174-2178).
	if isCombatDeath {
		playerLevel := player.GetLevel()
		if playerLevel > ConLossMinLevel-1 {
			// GET_LEVEL(ch) > 5 means level 6+
			if conLossNumber(0, ConLossCheckChance-1) == 0 {
				player.mu.Lock()
				player.Stats.Con--
				// GET_LEVEL(ch) > 20 means level 21+
				if playerLevel >= ConLossSecondLevel && conLossNumber(0, ConLossSecondChance-1) == 0 {
					player.Stats.Con--
				}
				player.mu.Unlock()
				player.AffectTotal() // src/fight.c:608
			}
		}
	}

	// raw_kill's NOWHERE guard (src/fight.c:538-539). C returns before
	// stop_fighting, affect removal, death_cry, make_corpse and extract_char,
	// so a lethal trip during Crash_load — where reset_char has left in_room
	// NOWHERE (src/db.c:2945) — leaves the character POS_DEAD in place: no
	// corpse, no dust, no affect stripping, no extraction. die_with_killer has
	// already run its own stop_fighting and GET_POS = POS_DEAD
	// (src/fight.c:618-621), and the caller's position bytes and mudlog have
	// already been emitted.
	if roomVNum == roomNowhere {
		player.StopFighting()
		player.SetPosition(combat.PosDead)
		return
	}

	// raw_kill proper, after die()/die_with_killer's bookkeeping above:
	// stop fighting, strip affects, tattoo and nightbreed, unmount, clear
	// mob memory/hunting (src/fight.c:541-572), then cry (fight.c:573).
	w.rawKillPreCorpse(player)
	combat.DeathCry(player) // src/fight.c:573, before make_corpse

	// Inventory & Equipment — still needs manual lock (no getters for Inventory/Equipment)
	var inventoryItems []*ObjectInstance
	var equipmentItems []*ObjectInstance
	player.mu.Lock()
	if player.Inventory != nil {
		inventoryItems = player.Inventory.TakeAll()
	}
	if player.Equipment != nil {
		equipped := player.Equipment.GetEquippedItems()
		for _, item := range equipped {
			equipmentItems = append(equipmentItems, item)
		}
		player.Equipment.mu.Lock()
		player.Equipment.slots = make(map[EquipmentSlot]*ObjectInstance)
		player.Equipment.mu.Unlock()
	}
	player.mu.Unlock()
	if len(equipmentItems) > 0 {
		player.AffectTotal()
	} // make_corpse unequips each worn item
	// … and each unequip_char drops a lit light from the room's counter
	// before the corpse takes it (src/fight.c:406-407; src/handler.c:779-782).
	for _, item := range equipmentItems {
		if roomVNum >= 0 && isLitLightSource(item) {
			w.mu.Lock()
			w.adjustRoomLight(roomVNum, -1)
			w.mu.Unlock()
		}
	}

	// Gold
	playerGold := player.GetGold()
	player.SetGold(0)

	// C's gain_exp(ch, -loss) and the real_abils.con decrements are silent
	// (fight.c:589-628, 600-608): no death-penalty line reaches the player.

	// Check for SPELL_DISINTEGRATE (93) or undead/vampire race - use makeDust instead (src/fight.c:575-578)
	if attackType == 93 || rawKillRace(player) == combat.RACE_UNDEAD || rawKillRace(player) == combat.RACE_VAMPIRE {
		w.makeDust(player, inventoryItems, equipmentItems, roomVNum, playerGold, attackType)
	} else {
		// C's make_corpse never calls obj_to_char/obj_from_char (fight.c:399,
		// 406-407), so PLR_CRASH keeps its pre-death state across the corpse
		// transfer; the port's container moves would set it.
		wasCrash := player.NeedsCrashSave()
		corpse := w.makeCorpse(player.GetName(), player.GetSex(), inventoryItems, equipmentItems, roomVNum, attackType, playerGold, false, player.GetWeight())
		// C make_corpse ends with obj_to_room(corpse, ...) (fight.c:423-427).
		if err := w.MoveObjectToRoomFront(corpse, roomVNum); err != nil {
			slog.Warn("MoveObjectToRoomFront failed in player death", "corpse_vnum", corpse.GetVNum(), "room", roomVNum, "error", err)
		}
		player.RestoreCrashFlagAfterCorpse(wasCrash)
	}

	// raw_kill() queues extract_char(); it does not synchronously respawn a
	// player or emit a temple/room-body narration (fight.c:534-577).
	player.StopFighting()
	player.SetPosition(combat.PosDead)
	w.QueuePlayerExtraction(player)

	// The nightbreed clear (HIGH-016, and AFF_WEREWOLF/AFF_VAMPIRE's vampire
	// mana clamp) now runs inside rawKillPreCorpse above, at C's position in
	// the sequence (src/fight.c:554-561), not after the corpse.
}

// deathCry is fight.c death_cry (506-529): the room hears $n's cry (TO_ROOM,
// so not the victim) and adjacent rooms hear "someone's".
func (w *World) deathCry(ch Actor) {
	Act(w, false, ch, nil, nil, nil,
		"Your blood freezes as you hear $n's death cry.", "", ToRoom)
	if room := w.GetRoomInWorld(ch.GetRoom()); room != nil {
		for _, dir := range dirs {
			// CAN_GO (src/utils.h:565-567): C's death_cry repoints ch into
			// adjacent rooms through CAN_GO, so a closed door muffles the
			// cry (src/fight.c:520-527).
			if exit, exists := room.Exits[dir]; exists && exit.ToRoom > 0 &&
				exit.ExitInfo&parser.ExitClosed == 0 {
				w.roomMessage(exit.ToRoom,
					"Your blood freezes as you hear someone's death cry.")
			}
		}
	}
}

// deathTrap is a mortal entering a ROOM_DEATH room (src/act.movement.c:288-301):
// log_death_trap, death_cry, extract_char, and the same for a mount. No
// corpse, no experience or CON loss; extract_char drops what the victim
// carried in the trap room and returns the descriptor to the menu, as for
// any extraction. Called from MovePlayer, OUTSIDE w.mu.
func (w *World) deathTrap(player *Player) {
	if player.GetFlags()&(1<<uint(plrExtractBit)) == 0 {
		w.recordPlayerDeath(player, nil, "trap")
	}
	// src/act.movement.c:291; src/utils.c:145-148.
	if room := w.GetRoomInWorld(player.GetRoom()); room != nil {
		LogDeathTrap(player.GetName(), room.VNum, room.Name)
	}
	player.StopFighting()
	w.deathCry(player)
	// The mount dies with its rider (act.movement.c:296-300).
	w.deathTrapMount(player)
	w.QueuePlayerExtraction(player)
}

// deathTrapMount extracts a player's mount when the player hits a death trap.
// C's act.movement.c:296-300 extracts both rider and mount via extract_char().
// This helper finds the mount in the player's current room, removes it from the
// world, and clears the player's mounted state so they respawn dismounted.
func (w *World) deathTrapMount(player *Player) {
	if !player.IsMounted() {
		return
	}

	roomVNum := player.GetRoom()
	mounts := w.GetMobsInRoom(roomVNum)
	var mount *MobInstance
	for _, m := range mounts {
		if m.GetMountRider() == player.GetName() {
			mount = m
			break
		}
	}

	// Mount not found in room (e.g. already extracted or Go movement left it
	// behind). Still clear the player's mounted state so they don't ride a ghost.
	if mount == nil {
		player.MountName = ""
		player.SetAffect(affMounted, false)
		player.SetFollowing("")
		return
	}

	// C calls death_cry(mount), so the rider and adjacent rooms hear the
	// mount's death cry through the same act path as any other dying body.
	w.deathCry(mount)

	// Extract the mount using the shared delayed-extraction helper. It remains
	// in world lists until the next heartbeat, then the pending pass removes its
	// spawner references and room membership along with the body.
	w.ExtractMob(mount)
	mount.SetMountRider("")

	player.MountName = ""
	player.SetAffect(affMounted, false)
	player.SetFollowing("")
}

// Attack type constants (TYPE_*) from spells.h:266-283
// Weapon types: TYPE_HIT(300) through TYPE_SUFFERING(399)
const (
	TypeUndefined = -1
	TypeHit       = 300
	TypeSting     = 301
	TypeWhip      = 302
	TypeSlash     = 303
	TypeBite      = 304
	TypeBludgeon  = 305
	TypeCrush     = 306
	TypePound     = 307
	TypeClaw      = 308
	TypeMaul      = 309
	TypeThrash    = 310
	TypePierce    = 311
	TypeBlast     = 312
	TypePunch     = 313
	TypeStab      = 314
	TypeSuffering = 399
)

// Skill numeric IDs from spells.h — used in attack type resolution.
// Note: skills.go uses string identifiers; these numeric values match C source.
// Only defined here because attackTypeToCorpseAttack receives int (C-style numeric type).
const (
	SkillBackstabNum    = 131
	SkillBashNum        = 132
	SkillCutthroatNum   = 143
	SkillBearhugNum     = 142
	SkillKickNum        = 134
	SkillPunchNum       = 136
	SkillBiteNum        = 150
	SkillHeadbuttNum    = 141
	SkillTripNum        = 144
	SkillSmackheadsNum  = 145
	SkillSlugNum        = 146
	SkillChargeNum      = 147
	SkillSerpentKickNum = 156
	SkillCircleNum      = 173
	SkillGroinripNum    = 174
	SkillDisembowelNum  = 184
	SkillSleeperNum     = 187
	SkillNeckbreakNum   = 190
	SkillDragonKickNum  = 188
	SkillStrikeNum      = 155
	// SkillAmbushNum is C's SKILL_AMBUSH (spells.h:239). do_ambush passes it to
	// damage(), so it selects both the Ambush message set (191 in
	// lib/misc/messages) and the corpse wording (fight.c make_corpse: no group,
	// the plain default line).
	SkillAmbushNum = 191
	// SkillTigerPunchNum is C's SKILL_TIGER_PUNCH (spells.h:237) and the
	// lib/misc/messages set key the skill_message path looks up. It is also the
	// value fight.c:321 maps to the bruised corpse wording.
	SkillTigerPunchNum = 189
)

// CorpseAttackType describes what killed the victim, for corpse descriptions.
// Source: fight.c:283-370
type CorpseAttackType int

const (
	AttackUndefined   CorpseAttackType = iota // TYPE_UNDEFINED: "The corpse of X is lying here."
	AttackFire                                // fire spells: "The charred corpse of X is lying here, still smoking."
	AttackCold                                // chill touch: "The frozen corpse of X is thawing here."
	AttackBlast                               // COLOR_SPRAY/DISRUPT: "A blasted corpse lies here in pieces."
	AttackEnergyDrain                         // ENERGY_DRAIN: "A dried up husk of a corpse is lying here."
	AttackLightning                           // LIGHTNING_BOLT: "The shocked looking corpse of X is lying here."
	AttackPsiblast                            // PSIBLAST: "The corpse of X is lying here, brains exploded everywhere."
	AttackSlash                               // TYPE_SLASH/SKILL_BITE: "The hacked up, bloody corpse of X is lying here."
	AttackDisembowel                          // SKILL_DISEMBOWEL: "The corpse of X is lying here, guts spilled everywhere."
	AttackDrowning                            // SPELL_DROWNING: "The bloated, waterlogged corpse of X is lying here."
	AttackPetrify                             // SPELL_PETRIFY: "The corpse of X is here, frozen in stone."
	AttackCrush                               // TYPE_CRUSH/MAUL: "The crushed, barely recognizable corpse of X is lying here."
	AttackBruised                             // BASH/KICK/PUNCH etc: "The bruised, battered corpse of X is lying here."
	AttackPierce                              // TYPE_PIERCE/STAB: "The well-ventilated corpse of X is lying here."
	AttackNeckBreak                           // SKILL_NECKBREAK: "The corpse of X is lying here, his/her neck snapped in two."
)

// attackTypeToCorpseAttack converts numeric attack type to CorpseAttackType
// Source: fight.c:283-370
func attackTypeToCorpseAttack(attackType int) CorpseAttackType {
	switch attackType {
	case spells.SpellBurningHands, spells.SpellFireball, spells.SpellHellfire, spells.SpellFlameStrike:
		return AttackFire
	case spells.SpellChillTouch:
		return AttackCold
	case spells.SpellColorSpray, spells.SpellMeteorSwarm, spells.SpellDisrupt, combat.TYPE_BLAST:
		return AttackBlast
	case spells.SpellEnergyDrain, spells.SpellSoulLeech:
		return AttackEnergyDrain
	case spells.SpellLightningBolt, spells.SpellCallLightning, spells.SpellShockingGrasp:
		return AttackLightning
	case spells.SpellPsiblast:
		return AttackPsiblast
	case spells.SpellDisintegrate: // handled separately by makeDust in the raw_kill paths
		return AttackUndefined // Should not reach here for disintegrate
	case spells.SpellDrowning:
		return AttackDrowning
	case spells.SpellPetrify:
		return AttackPetrify
	case TypeBludgeon, TypePound, TypePunch, TypeWhip,
		SkillBashNum, SkillKickNum, SkillPunchNum, SkillDragonKickNum, SkillTigerPunchNum,
		SkillHeadbuttNum, SkillSmackheadsNum, SkillSlugNum, SkillSerpentKickNum:
		return AttackBruised
	case SkillBiteNum, TypeBite, TypeClaw, TypeSlash,
		SkillBackstabNum, SkillCircleNum:
		return AttackSlash
	case SkillDisembowelNum:
		return AttackDisembowel
	case SkillNeckbreakNum:
		return AttackNeckBreak
	case TypeCrush, TypeMaul, TypeThrash:
		return AttackCrush
	case TypePierce, TypeStab:
		return AttackPierce
	default:
		// Check if it's a negative number (TYPE_UNDEFINED or non-combat death)
		if attackType < 0 {
			return AttackUndefined
		}
		// For now, treat all other attack types as undefined
		return AttackUndefined
	}
}

// corpseAttackLongDesc returns the long description for a corpse based on attack type.
// Source: fight.c:283-370
func corpseAttackLongDesc(name string, attackType CorpseAttackType, gender string) string {
	switch attackType {
	case AttackFire:
		return fmt.Sprintf("The charred corpse of %s is lying here, still smoking.", name)
	case AttackCold:
		return fmt.Sprintf("The frozen corpse of %s is thawing here.", name)
	case AttackBlast:
		return "A blasted corpse lies here in pieces."
	case AttackEnergyDrain:
		return "A dried up husk of a corpse is lying here."
	case AttackLightning:
		return fmt.Sprintf("The shocked looking corpse of %s is lying here.", name)
	case AttackPsiblast:
		return fmt.Sprintf("The corpse of %s is lying here, brains exploded everywhere.", name)
	case AttackSlash:
		return fmt.Sprintf("The hacked up, bloody corpse of %s is lying here.", name)
	case AttackDisembowel:
		return fmt.Sprintf("The corpse of %s is lying here, guts spilled everywhere.", name)
	case AttackDrowning:
		return fmt.Sprintf("The bloated, waterlogged corpse of %s is lying here.", name)
	case AttackPetrify:
		return fmt.Sprintf("The corpse of %s is here, frozen in stone.", name)
	case AttackCrush:
		return fmt.Sprintf("The crushed, barely recognizable corpse of %s is lying here.", name)
	case AttackBruised:
		return fmt.Sprintf("The bruised, battered corpse of %s is lying here.", name)
	case AttackPierce:
		return fmt.Sprintf("The well-ventilated corpse of %s is lying here.", name)
	case AttackNeckBreak:
		return fmt.Sprintf("The corpse of %s is lying here, %s neck snapped in two.", name, gender)
	default: // AttackUndefined
		return fmt.Sprintf("The corpse of %s is lying here.", name)
	}
}

// makeCorpse creates a corpse container object, faithfully to make_corpse() in fight.c.
// The corpse is an ObjectInstance with ITEM_NODONATE, containing the victim's inventory.
// createMoneyObject creates a gold coin/money object with the given amount.
// Source: handler.c create_money() — creates a container-type object representing coins.
// In the original, this is a special object without a prototype VNum.
func (w *World) createMoneyObject(amount int) *ObjectInstance {
	if amount <= 0 {
		return nil
	}
	// Build description and extra description based on amount (src/handler.c:1454-1485).
	var shortDesc, longDesc, name, exKeyword, exDesc string
	if amount == 1 {
		name = "coin gold"
		shortDesc = "a gold coin"
		longDesc = "One miserable gold coin is lying here."
		exKeyword = "coin gold"
		exDesc = "It's just one miserable little gold coin."
	} else {
		name = "coins gold"
		shortDesc = createMoneyDesc(amount)
		longDesc = fmt.Sprintf("%s is lying here.", capitalize(createMoneyDesc(amount)))
		exKeyword = "coins gold"
		switch {
		case amount < 10:
			exDesc = fmt.Sprintf("There are %d coins.", amount)
		case amount < 100:
			exDesc = fmt.Sprintf("There are about %d coins.", 10*(amount/10))
		case amount < 1000:
			exDesc = fmt.Sprintf("It looks to be about %d coins.", 100*(amount/100))
		case amount < 100000:
			exDesc = fmt.Sprintf("You guess there are, maybe, %d coins.",
				1000*((amount/1000)+dprng.Number(0, amount/1000)))
		default:
			exDesc = "There are a LOT of coins."
		}
	}

	typeFlag := ITEM_MONEY
	values := [4]int{amount, 0, 0, 0}
	// src/handler.c:1492 — GET_OBJ_COST(obj) = amount; scavengers test
	// GET_OBJ_COST(obj) > max (max = 1, src/mobact.c:105-111), so money piles
	// of 2+ coins must carry their coin count as GET_OBJ_COST.
	cost := amount
	// src/handler.c:1484-1486 — create_money zeroes the wear flags and then
	// SET_BIT_AR(GET_OBJ_WEAR(obj), ITEM_WEAR_TAKE), so every money object is
	// takeable. The prototype-less pile cannot carry that bit on a prototype.
	wearFlags := [4]int{1, 0, 0, 0} // ITEM_WEAR_TAKE = bit 0
	money := &ObjectInstance{
		Prototype:         nil, // synthetic object, no prototype
		VNum:              -1,
		RoomVNum:          -1,
		Contains:          make([]*ObjectInstance, 0),
		TypeFlagOverride:  &typeFlag,
		ValuesOverride:    &values,
		CostOverride:      &cost,
		WearFlagsOverride: &wearFlags,
		CustomData: map[string]any{
			"is_money":     true,
			"money_amount": amount,
		},
	}
	money.Runtime.Name = name
	money.Runtime.Keywords = name
	money.Runtime.ShortDesc = shortDesc
	money.Runtime.LongDesc = longDesc
	money.SetLiveExtraDescs([]parser.ExtraDesc{{Keywords: exKeyword, Description: exDesc}})
	// C's create_money never assigns a weight: create_obj zeroes the object
	// and every money pile weighs 0 (handler.c:1440-1488). The
	// prototype-less fallback in GetWeight would otherwise report 1.
	money.SetWeight(0)

	w.mu.Lock()
	money.ID = w.nextObjID
	w.nextObjID++
	w.objectInstances[money.ID] = money
	w.mu.Unlock()

	return money
}

// createMoneyDesc wraps the amount for the short description.
// Source: src/handler.c:1397 — money_desc()
func createMoneyDesc(amount int) string {
	if amount <= 0 {
		return "a gold coin" // should never happen, but don't crash
	}
	if amount == 1 {
		return "a gold coin"
	} else if amount <= 10 {
		return "a tiny pile of gold coins"
	} else if amount <= 20 {
		return "a handful of gold coins"
	} else if amount <= 75 {
		return "a little pile of gold coins"
	} else if amount <= 200 {
		return "a small pile of gold coins"
	} else if amount <= 1000 {
		return "a pile of gold coins"
	} else if amount <= 5000 {
		return "a big pile of gold coins"
	} else if amount <= 10000 {
		return "a large heap of gold coins"
	} else if amount <= 20000 {
		return "a huge mound of gold coins"
	} else if amount <= 75000 {
		return "an enormous mound of gold coins"
	} else if amount <= 150000 {
		return "a small mountain of gold coins"
	} else if amount <= 250000 {
		return "a mountain of gold coins"
	} else if amount <= 500000 {
		return "a huge mountain of gold coins"
	} else if amount <= 1000000 {
		return "an enormous mountain of gold coins"
	}
	return "an absolutely colossal mountain of gold coins"
}

// capitalize capitalizes the first letter of a string.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] = r[0] - 32
	}
	return string(r)
}

// CapitalizeSentence uppercases the first rune, mirroring C act()'s CAP(lbuf)
// (comm.c:2477) for messages assembled from lowercase $e/$n substitutions.
func CapitalizeSentence(s string) string {
	return capitalize(s)
}

// genderPronoun returns the possessive pronoun for the given sex value.
// Go encoding: 0=male, 1=female, 2=neutral. The default (including unknown
// values) maps to male ("his").
func genderPronoun(sex int) string {
	switch sex {
	case 1:
		return "her" // SEX_FEMALE
	case 2:
		return "its" // SEX_NEUTRAL
	default:
		return "his" // SEX_MALE (0) or unknown
	}
}

func (w *World) makeCorpse(name string, sex int, inventory []*ObjectInstance, equipment []*ObjectInstance, roomVNum int, attackType int, gold int, isNPC bool, bodyWeight int, keywordLists ...string) *ObjectInstance {
	// src/fight.c make_corpse(): GET_OBJ_TYPE(corpse) = ITEM_CONTAINER
	containerType := ITEM_CONTAINER
	// src/utils.h IS_CORPSE(): GET_OBJ_TYPE == ITEM_CONTAINER && GET_OBJ_VAL(obj,3) == 1
	corpseValues := [4]int{0, 0, 0, 1}

	corpse := &ObjectInstance{
		Prototype:        nil, // synthetic object, no prototype vnum
		VNum:             -1,
		RoomVNum:         roomVNum,
		Contains:         make([]*ObjectInstance, 0),
		IsCorpse:         true,
		TypeFlagOverride: &containerType,
		ValuesOverride:   &corpseValues,
		CustomData: map[string]any{
			"is_corpse":   true,
			"corpse_name": name,
		},
	}
	// src/fight.c:388 — SET_BIT_AR(GET_OBJ_EXTRA(corpse), ITEM_NODONATE)
	corpse.SetExtraFlag(0, extraFlagNoDonate)

	// src/fight.c:391: GET_OBJ_WEIGHT(corpse) = GET_WEIGHT(ch) + IS_CARRYING_W(ch).
	// C folds the victim's carried weight (and later the equipment, via
	// obj_to_obj) into the corpse's stored weight, which every GET_OBJ_WEIGHT
	// reader then sees. The port never folds weights into containers (contents
	// are summed by GetTotalWeight), so the corpse's stored weight is the body
	// alone; GetTotalWeight then reproduces C's value exactly: body + the
	// inventory and equipment that makeCorpse places in Contains.
	corpse.WeightOverride = new(int)
	*corpse.WeightOverride = bodyWeight

	// src/fight.c: if (IS_NPC(ch)) timer = max_npc_corpse_time else max_pc_corpse_time
	if isNPC {
		corpse.Timer = MaxNPCCorpseTime
	} else {
		corpse.Timer = MaxPCCorpseTime
	}

	// Name and descriptions — from make_corpse() in fight.c
	// C uses ch->player.name (the mob keyword list, not GET_NAME()) and appends
	// " corpse".  Player callers have no separate keyword list, so their name
	// remains the fallback.  This matters to commands such as carve, whose C
	// path tests the generated corpse's original keywords.
	corpseKeywords := name
	if len(keywordLists) > 0 && keywordLists[0] != "" {
		corpseKeywords = keywordLists[0]
	}
	corpse.Runtime.Keywords = fmt.Sprintf("%s corpse", corpseKeywords)
	corpse.Runtime.Name = fmt.Sprintf("%s corpse", corpseKeywords)
	corpse.Runtime.ShortDesc = fmt.Sprintf("the corpse of %s", name)
	// Convert attack type to corpse description
	corpseAttackType := attackTypeToCorpseAttack(attackType)
	gender := genderPronoun(sex)
	corpse.Runtime.LongDesc = corpseAttackLongDesc(name, corpseAttackType, gender)

	// Give the corpse a unique ID before MoveObjectToContainer (needs valid ContainerObjID)
	w.mu.Lock()
	corpse.ID = w.nextObjID
	w.nextObjID++
	w.objectInstances[corpse.ID] = corpse
	w.mu.Unlock()

	// Copy inventory slice to avoid mutation issues during MoveObjectToContainer
	// (MoveObjectToContainer's detach will modify the mob's Inventory backing slice)
	invCopy := make([]*ObjectInstance, len(inventory))
	copy(invCopy, inventory)
	equipCopy := make([]*ObjectInstance, len(equipment))
	copy(equipCopy, equipment)

	// C transfers the carrying list intact (src/fight.c:399-402).
	// MoveObjectToContainer prepends, so visit the snapshot from its tail.
	for i := len(invCopy) - 1; i >= 0; i-- {
		item := invCopy[i]
		if item != nil {
			if err := w.MoveObjectToContainer(item, corpse); err != nil {
				slog.Error("failed to move item to corpse",
					"player", name, "item_vnum", item.VNum, "error", err)
				if fallbackErr := w.MoveObjectToRoom(item, roomVNum); fallbackErr != nil {
					slog.Error("failed to move item to floor after corpse transfer failure",
						"player", name, "item_vnum", item.VNum, "room", roomVNum, "error", fallbackErr)
				}
			}
		}
	}
	for _, item := range equipCopy {
		if item != nil {
			if err := w.MoveObjectToContainer(item, corpse); err != nil {
				slog.Error("failed to move equipped item to corpse",
					"player", name, "item_vnum", item.VNum, "error", err)
				if fallbackErr := w.MoveObjectToRoom(item, roomVNum); fallbackErr != nil {
					slog.Error("failed to move equipped item to floor after corpse transfer failure",
						"player", name, "item_vnum", item.VNum, "room", roomVNum, "error", fallbackErr)
				}
			}
		}
	}

	// Transfer gold — fight.c make_corpse() lines 406-413:
	// if (GET_GOLD(ch) > 0) { money = create_money(GET_GOLD(ch)); obj_to_obj(money, corpse); GET_GOLD(ch) = 0; }
	if gold > 0 {
		moneyObj := w.createMoneyObject(gold)
		if err := w.MoveObjectToContainer(moneyObj, corpse); err != nil {
			slog.Error("failed to move gold to corpse",
				"player", name, "error", err)
			if fallbackErr := w.MoveObjectToRoom(moneyObj, roomVNum); fallbackErr != nil {
				slog.Error("failed to move gold to floor after corpse transfer failure",
					"player", name, "item_vnum", moneyObj.VNum, "room", roomVNum, "error", fallbackErr)
			}
		}
	}

	return corpse
}

// makeDust implements make_dust() for SPELL_DISINTEGRATE
// Source: fight.c lines 433-480
func (w *World) makeDust(victim any, inventory []*ObjectInstance, equipment []*ObjectInstance, roomVNum int, gold int, attackType int) {
	// Scatter ALL inventory items directly to room floor
	for _, item := range inventory {
		if item != nil {
			// C make_dust scatters with obj_to_room (fight.c:446).
			if err := w.MoveObjectToRoomFront(item, roomVNum); err != nil {
				slog.Error("failed to scatter inventory item to room in makeDust",
					"item_vnum", item.VNum, "room", roomVNum, "error", err)
			}
		}
	}

	// Scatter ALL equipment directly to room floor
	for _, item := range equipment {
		if item != nil {
			// C make_dust scatters with obj_to_room (fight.c:452).
			if err := w.MoveObjectToRoomFront(item, roomVNum); err != nil {
				slog.Error("failed to scatter equipped item to room in makeDust",
					"item_vnum", item.VNum, "room", roomVNum, "error", err)
			}
		}
	}

	// Scatter gold as money objects to room floor (original make_dust also drops gold)
	if gold > 0 {
		moneyObj := w.createMoneyObject(gold)
		// C make_dust drops gold with obj_to_room (fight.c:461).
		if err := w.MoveObjectToRoomFront(moneyObj, roomVNum); err != nil {
			slog.Error("failed to scatter gold to room in makeDust",
				"room", roomVNum, "error", err)
		}
	}

	// src/fight.c:468-480 uses the actual dust prototypes and emits no act.
	vnum := 18
	if race := rawKillRace(victim); race == combat.RACE_VAMPIRE && attackType != 93 {
		vnum = 1230
	}
	ash, err := w.SpawnObject(vnum, -1)
	if err != nil {
		slog.Error("makeDust prototype unavailable", "vnum", vnum, "error", err)
		return
	}
	if vnum == 18 {
		ash.Timer = MaxNPCCorpseTime
	}
	ash.SetValue(0, 0)
	ash.SetValue(3, 1)
	if err := w.MoveObjectToRoomFront(ash, roomVNum); err != nil {
		slog.Error("place dust", "vnum", vnum, "room", roomVNum, "error", err)
	}
}

// counter_procs checks kill milestone rewards after every player kill.
// Source: fight.c:1252-1310 — counter_procs()
// At certain kill counts, players receive stat boosts or full heals.
//
// The C switch(number(1,3)) has fall-through WITH a default clause (DP-1040):
//
//	switch(number(1,3)) {
//	case 1: GET_MAX_HIT(ch)++;   // falls through
//	case 2: GET_MAX_MANA(ch)++;  // falls through
//	case 3: GET_MAX_MOVE(ch)++;  // falls through
//	default: GET_MAX_HIT(ch)++; break;
//	}
//
// Outcomes:
//
//	roll 1: +2 hit, +1 mana, +1 move  (case 1→2→3→default)
//	roll 2: +1 hit, +1 mana, +1 move  (case 2→3→default)
//	roll 3: +1 hit, +1 move           (case 3→default, no mana)
func (w *World) counter_procs(ch *Player, kills int) {
	if counterProcsBoostMilestones[kills] {
		ch.SendMessage("The gods reward your many victories!\n\r")
		// Faithful C fall-through: case 3 → default always fires (+1 move,
		// +1 hit); case 2 adds +1 mana; case 1 adds another +1 hit.
		// #nosec G404 — game RNG, not cryptographic
		roll := combat.GetRoller().Number(1, 3) // C: number(1, 3) → 1..3
		ch.Lock()
		ch.MaxMove++   // case 3 (always reached via fall-through)
		ch.MaxHealth++ // default (always reached via fall-through)
		if roll <= 2 { // case 2 (reached from roll 1 or 2)
			ch.MaxMana++
		}
		if roll <= 1 { // case 1 (reached from roll 1 only)
			ch.MaxHealth++
		}
		ch.Health = ch.MaxHealth // C: GET_HIT(ch)=GET_MAX_HIT(ch)
		ch.Unlock()
	} else if counterProcsHealMilestones[kills] {
		ch.SendMessage("The gods reward your glory in battle!\n\r")
		ch.SetHP(ch.GetMaxHP()) // heal to full
	} else {
		return // not a milestone
	}

	// Blessing message + full heal to ALL other connected players
	// Source: fight.c:1304-1310 — heals everyone in the game
	for _, p := range w.playingPlayers() {
		if p != ch {
			p.SendMessage("The gods of war and death bestow a blessing upon you.\r\n")
			p.SetHP(p.GetMaxHP()) // heal everyone
		}
	}

	// src/fight.c:1308-1309: after rewards and the global blessing.
	MudLog(fmt.Sprintf("%s hit %d kills.", ch.GetName(), kills), MudlogNormal, LVL_IMMORT, false)
}

// R4: operational observation only. Both die() and the raw_kill callback reach
// this seam after their guards, with no RNG, output, or game-state mutation.
func (w *World) observePlayerDeath(player *Player) {
	if w.Events != nil {
		if err := w.Events.Publish(context.Background(), events.PlayerDiedEvent{PlayerID: player.GetName()}); err != nil {
			slog.Warn("Publish PlayerDiedEvent failed", "error", err)
		}
	}
}

// quanLoGossipAfterKill is damage()'s vnum-19405 tail (src/fight.c:1699-1706).
// It follows die_with_killer and attitude_loot for every victim, player or
// NPC, and whether or not die_with_killer finished the death.
func (w *World) quanLoGossipAfterKill(killer, victim combat.Combatant) {
	killerMob, ok := killer.(*MobInstance)
	if !ok || killerMob.GetVNum() != 19405 {
		return
	}
	w.mobGlobalGossip(killerMob, fmt.Sprintf("%s has just learned the Five Fingers of Enlightenment. Who else wishes to learn from the master?", victim.GetName()))
}
