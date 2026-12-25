package game

// char_mgmt.go — character lifecycle and helper functions
//
// Ported from CircleMUD handler.c and utils.c.

import (
	"log/slog"
	"sort"
)

// CircleMUD constants used for character management.
const (
	plrExtractBit     = 21 // PLR_EXTRACT from structs.h (bit 21)
	roomNowhere       = -1 // NOWHERE from structs.h
	itemLightTypeFlag = 1  // ITEM_LIGHT from structs.h (type 1)
)

// ---------------------------------------------------------------------------
// has_light — handler.c:823
// ---------------------------------------------------------------------------

// HasLight reports a lit ITEM_LIGHT in ANY wear position — normally WEAR_HOLD —
// reading the runtime fuel value[2]. Source: src/handler.c has_light()
// lines 823-835: the slot loop covers every position and the light is on
// exactly when GET_OBJ_VAL(obj, 2) != 0.
func (p *Player) HasLight() bool {
	if p.Equipment == nil {
		return false
	}
	for _, item := range p.Equipment.GetEquippedItems() {
		if isLitLightSource(item) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// update_char_objects — handler.c:1016
// ---------------------------------------------------------------------------

// updateCharObjects ports C's update_char_objects (handler.c:1046-1082): the
// held-light burn, then — on every path through the light block — a timer
// walk over every worn item (use 2) and the whole carried list (use 1). The
// walk only decrements timers; extraction stays with the global object walk
// in the point update (limits.c:553+), so a worn or carried corpse decays
// faster than one on the ground (DP-1447).
func (w *World) updateCharObjects(p *Player) {
	if p == nil {
		return
	}
	w.burnHeldLight(p)

	if p.Equipment != nil {
		for _, item := range p.Equipment.Snapshot() {
			UpdateObject(item, 2)
		}
	}
	if p.Inventory != nil {
		for _, item := range p.Inventory.Snapshot() {
			UpdateObject(item, 1)
		}
	}
}

// burnHeldLight is update_char_objects' WEAR_HOLD block (handler.c:1053-1074):
// value[2] counts down by one per call, with separate actor and room acts at
// the one-hour and zero-hour boundaries, and an unmodified light is removed
// when it expires. C falls through to the timer walks after every arm.
func (w *World) burnHeldLight(p *Player) {
	if p.Equipment == nil {
		return
	}
	item, ok := p.Equipment.GetItemInSlot(SlotHold)
	if !ok || item == nil || item.GetTypeFlag() != itemLightTypeFlag {
		return
	}

	hours := item.GetValue(2)
	if hours <= 0 {
		return
	}
	hours--
	item.SetValue(2, hours)
	if hours == 1 {
		w.actToChar(p, "Your light begins to flicker and fade.", nil, nil)
		w.actToRoom(p, "$n's light begins to flicker and fade.", nil, nil, false)
		return
	}
	if hours != 0 {
		return
	}

	w.actToChar(p, "Your light sputters out and dies.", nil, nil)
	w.actToRoom(p, "$n's light sputters out and dies.", nil, nil, false)
	w.adjustRoomLight(p.GetRoom(), -1)

	hasAffects := false
	for _, affect := range item.GetAffects() {
		if affect.Location != ApplyNone {
			hasAffects = true
			break
		}
	}
	if hasAffects {
		return
	}

	p.SendMessage("It crumbles into dust.\r\n")
	if err := w.MoveObjectToNowhere(item); err != nil {
		slog.Error("expired held light could not be detached", "player", p.Name, "obj_vnum", item.GetVNum(), "error", err)
		return
	}
	w.ExtractObject(item, p.GetRoom())
}

// ---------------------------------------------------------------------------
// update_char_objects_ar — handler.c:1047
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// extract_char — handler.c:1194
// ---------------------------------------------------------------------------

// ExtractChar flags a character for extraction (removal from game).
// Source: src/handler.c extract_char() lines 1194-1221.
// The character is saved and then removed from the world on the next tick
// by ExtractPendingChars.
func ExtractChar(p *Player) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.Flags |= 1 << uint(plrExtractBit)
	p.mu.Unlock()
}

// QueuePlayerExtraction records a player for the next heartbeat. This is the
// World-aware form used by death paths; the flag remains in place because it
// is the same observable lifecycle marker as C's PLR_EXTRACT bit.
func (w *World) QueuePlayerExtraction(p *Player) {
	if w == nil || p == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pendingPlayerExtractions == nil {
		w.pendingPlayerExtractions = make(map[*Player]struct{})
	}
	w.pendingPlayerExtractions[p] = struct{}{}
	p.mu.Lock()
	p.Flags |= 1 << uint(plrExtractBit)
	p.mu.Unlock()
}

// ExtractPendingChars processes all characters marked for extraction.
// Source: src/handler.c extract_pending_chars() lines 1221-1265.
// Must be called each heartbeat tick after event processing.
func (w *World) ExtractPendingChars() {
	_ = w.ExtractPendingPlayers()
}

// HasPendingExtractions reports queued extraction work without scanning all
// active mobiles on every idle pulse, mirroring C's extractions_pending check
// (src/handler.c:42,1208,1228). Legacy standalone ExtractChar(p) calls without
// a World are still caught by the O(players) flag scan.
func (w *World) HasPendingExtractions() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if len(w.pendingPlayerExtractions) > 0 || len(w.pendingMobileExtractions) > 0 {
		return true
	}
	extractMask := uint64(1 << uint(plrExtractBit))
	for _, p := range w.players {
		if p.GetFlags()&extractMask != 0 {
			return true
		}
	}
	return false
}

// ExtractPendingPlayers drains the C-style extraction pass and returns the
// players removed in this heartbeat. The session layer uses that result to
// reproduce extract_char_final()'s descriptor-to-CON_MENU transition.
func (w *World) ExtractPendingPlayers() []*Player {
	w.mu.Lock()

	extractMask := uint64(1 << uint(plrExtractBit))
	extracted := make([]*Player, 0)
	pending := make([]*Player, 0, len(w.pendingPlayerExtractions))
	seen := make(map[*Player]struct{}, len(w.pendingPlayerExtractions))
	for p := range w.pendingPlayerExtractions {
		if current, ok := w.players[p.Name]; ok && current == p {
			pending = append(pending, p)
			seen[p] = struct{}{}
		} else {
			delete(w.pendingPlayerExtractions, p)
		}
	}
	// ExtractChar is also used by non-death lifecycle paths that do not have a
	// World to enqueue on. Keep the legacy flag scan as a compatibility arm,
	// sorted in C character_list order (newest-first).
	var fallbackPending []*Player
	for _, p := range w.players {
		if p.GetFlags()&extractMask != 0 {
			if _, alreadyQueued := seen[p]; alreadyQueued {
				continue
			}
			fallbackPending = append(fallbackPending, p)
			seen[p] = struct{}{}
		}
	}
	sort.SliceStable(fallbackPending, func(i, j int) bool {
		if fallbackPending[i].characterSequence != fallbackPending[j].characterSequence {
			return fallbackPending[i].characterSequence > fallbackPending[j].characterSequence
		}
		return fallbackPending[i].Name < fallbackPending[j].Name
	})
	pending = append(pending, fallbackPending...)

	// Snapshot this pass before dropping World.mu. Newly queued bodies wait for
	// the next pass; follower Act callbacks must run without the world lock.
	var pendingMobs []*MobInstance
	seenMobs := make(map[*MobInstance]struct{})
	for _, m := range w.activeMobs {
		if m.HasMobFlag(MobFlagExtract) {
			pendingMobs = append(pendingMobs, m)
			seenMobs[m] = struct{}{}
		}
	}
	for m := range w.pendingMobileExtractions {
		if _, seen := seenMobs[m]; !seen {
			pendingMobs = append(pendingMobs, m)
		}
	}
	sort.SliceStable(pendingMobs, func(i, j int) bool {
		if pendingMobs[i].characterSequence != pendingMobs[j].characterSequence {
			return pendingMobs[i].characterSequence > pendingMobs[j].characterSequence
		}
		return pendingMobs[i].GetID() > pendingMobs[j].GetID()
	})
	w.mu.Unlock()

	for _, p := range pending {
		if current, ok := w.GetPlayer(p.GetName()); !ok || current != p || p.GetFlags()&extractMask == 0 {
			continue
		}
		// C's extract_char_final cancels GET_ACTION before running follower
		// cleanup or returning a descriptor to the menu (handler.c:1100-1104).
		if w.EventQueue != nil {
			w.EventQueue.CancelBySource(p.ID)
		}
		p.ClearAmbushAction()
		// src/handler.c:1116-1117: master and followers are still room occupants.
		w.DieFollower(p)
		w.mu.Lock()
		name := p.Name
		if w.players[name] != p || p.GetFlags()&extractMask == 0 {
			w.mu.Unlock()
			continue
		}
		slog.Debug("extracting player", "name", name)

		roomVNum := p.RoomVNum

		// extract_char drops what the character still holds where they are
		// (handler.c:1132-1142): first the carried list from its head, then
		// each worn slot in WEAR_* order. obj_to_room prepends each object,
		// so preserve that linked-list order while applying each head insert.
		// A character who rented has
		// nothing left to drop: the rent file took it (Crash_rentsave then
		// Crash_extract_objs).
		if !p.RentedOut {
			var drops []*ObjectInstance
			if p.Inventory != nil {
				drops = append(drops, p.Inventory.TakeAll()...)
			}
			if p.Equipment != nil {
				hadEquipment := len(p.Equipment.Snapshot()) > 0
				p.Equipment.mu.Lock()
				for cPos := range NumWears {
					slot, ok := CWearPosToSlot(cPos)
					if !ok {
						continue
					}
					if item := p.Equipment.slots[slot]; item != nil {
						if isLitLightSource(item) {
							w.adjustRoomLight(roomVNum, -1)
						}
						delete(p.Equipment.slots, slot)
						drops = append(drops, item)
					}
				}
				p.Equipment.mu.Unlock()
				if hadEquipment {
					p.AffectTotal()
				}
			}
			for _, item := range drops {
				if roomVNum >= 0 {
					items := w.roomItems[roomVNum]
					w.roomItems[roomVNum] = append(items, nil)
					copy(w.roomItems[roomVNum][1:], items)
					w.roomItems[roomVNum][0] = item
					item.Location = LocRoom(roomVNum)
					item.RoomVNum = roomVNum
					// obj_to_room does not alter room light
					// (src/handler.c:901-913): the unequip above already
					// dropped each lit light from the counter, so a dropped
					// lit lantern leaves the room dark.
				} else {
					item.Location = LocNowhere()
					item.RoomVNum = -1
				}
			}
		}

		// Remove from world
		delete(w.players, name)

		// The session extraction callback writes SQLite (handler.c:1162).

		// Clear flag
		p.mu.Lock()
		p.Flags &^= extractMask
		p.mu.Unlock()
		delete(w.pendingPlayerExtractions, p)
		extracted = append(extracted, p)

		slog.Debug("player extracted", "name", name)
		w.mu.Unlock()
		w.retireCombatBody(p)
		p.SetRoom(roomNowhere)
	}

	// src/handler.c:1116-1117 also applies to NPCs, including bodies already
	// retired from combat but retained until this final extraction pass.
	for _, m := range pendingMobs {
		// extract_pending_chars clears MOB_EXTRACT before entering
		// extract_char_final (handler.c:1231-1234).
		m.mu.Lock()
		m.Flags &^= 1 << uint(MobFlagExtract)
		m.mu.Unlock()
		// C's extract_char_final cancels GET_ACTION immediately after the
		// pending flag is cleared (handler.c:1100-1104,1231-1234).
		if w.EventQueue != nil {
			w.EventQueue.CancelBySource(m.ID)
		}
		m.clearAmbushAction()
		w.DieFollowerMob(m)
		// src/handler.c:1158-1159: a body hosting a descriptor (do_switch)
		// returns its rider to the original body before the character is
		// freed. die_follower already ran at :1116-1117, matching C's order.
		if w.SwitchedMobReturn != nil {
			w.SwitchedMobReturn(m)
		}
		w.mu.Lock()
		_, queued := w.pendingMobileExtractions[m]
		if w.activeMobs[m.ID] != m && !queued {
			w.mu.Unlock()
			continue
		}
		w.dropMobilePossessionsLocked(m)
		if w.activeMobs[m.ID] == m {
			w.removeRoomMobLocked(m.GetRoom(), m)
			delete(w.activeMobs, m.ID)
		}
		delete(w.pendingMobileExtractions, m)
		w.mu.Unlock()
		w.retireCombatBody(m)
		// char_from_room in extract_char_final removes the NPC from its room
		// after stopping combat (handler.c:1144-1156).
		if w.spawner != nil {
			w.spawner.RemoveMobInstance(m.VNum, m)
		}
		m.SetRoom(roomNowhere)
	}
	return extracted
}

// ---------------------------------------------------------------------------
// update_object — handler.c:1006
// ---------------------------------------------------------------------------

// UpdateObject decrements an object's timer by `use` ticks.
// Source: src/handler.c update_object() lines 1006-1014.
func UpdateObject(obj *ObjectInstance, use int) {
	if obj == nil {
		return
	}
	timer := obj.GetTimer()
	if timer > 0 {
		obj.SetTimer(timer - use)
	}
	for _, c := range obj.Contains {
		UpdateObject(c, use)
	}
}
