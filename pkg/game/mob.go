// Package game manages the game world state and player interactions.
package game

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zax0rz/darkpawns/pkg/dprng"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/engine"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/scripting"

	"github.com/zax0rz/darkpawns/pkg/metrics"
)

// MobInstance represents a spawned mob in the world.
type MobInstance struct {
	mu    sync.RWMutex
	world *World // immutable owner, set before the mobile is published

	// Link to prototype. Stored atomically: the pointed-to parser.Mob is
	// never mutated in place (writers clone+swap), so readers can Load()
	// without holding mu. This fixes the data race where RefreshLiveMobStrings
	// mutated shared prototype fields while look.go read them unlocked.
	prototype atomic.Pointer[parser.Mob]
	VNum      int
	ID        int // World-assigned instance ID

	// Current state
	alive atomic.Bool // CRIT-004: fast alive check without acquiring mu
	// redeathClaim keeps do_kill's second death single-shot under concurrent
	// swings (DP-963 discipline): a body raw_kill flagged while still standing
	// dies once more through damage() (src/fight.c:1318-1345, 1634-1691), and
	// C's own gate — POS_DEAD set by the second die_with_killer
	// (src/fight.c:617) — is not atomic here.
	redeathClaim atomic.Bool
	RoomVNum     int // -1 if not in a room (carried, etc.)
	// RoomEntrySequence mirrors char_to_room's prepend order for room looks.
	// Higher values are newer arrivals and therefore appear first.
	RoomEntrySequence uint64
	// characterSequence records read_mobile insertion into C's global list.
	// Unlike RoomEntrySequence, movement between rooms never changes it.
	characterSequence uint64
	CurrentHP         int
	MaxHP             int
	CurrentMana       int
	MaxMana           int
	CurrentMove       int
	MaxMove           int
	Status            string // "standing", "sleeping", "fighting", etc.
	// floatingPos preserves the exact C position for Status == "floating"
	// (src/act.informative.c:1355 default arm). C accepts 9..14 via medit
	// (src/olc.h:46 NUM_POSITIONS=15, src/medit.c:1061) and loadpos copies
	// the prototype verbatim (src/db.c:1744); collapsing them to one byte
	// would invent equality for GET_POS vs GET_DEFAULT_POS look checks.
	floatingPos int
	Level       int // Level override (0 = use prototype level)

	// AI
	// Brain *ai.Brain // Temporarily commented out to fix circular import

	// Inventory and equipment
	Inventory []*ObjectInstance
	Equipment map[int]*ObjectInstance // C WEAR_* index, never a player EquipmentSlot

	// Combat state
	Target        *MobInstance     // or Player
	fightingBody  combat.Combatant // C FIGHTING: actual runtime opponent
	combatRetired bool
	// WaitState is ch->wait in pulses: WAIT_STATE's writes land here
	// (src/utils.h:462-464). Nothing reads a descriptorless mob's ch->wait —
	// only descriptors drain it (src/comm.c:597) — so it is faithfully
	// write-only for mobs. SetWaitState stores rounds*PULSE_VIOLENCE like
	// the player accessor.
	WaitState int
	// ambushAction mirrors C's GET_ACTION slot for a delayed mobile ambush.
	ambushAction uint64
	// MobWait is GET_MOB_WAIT (src/utils.h:434,
	// mob_specials.wait_state): the Lua bridge's timer is its only writer
	// (src/scripts.c:2015-2018) and the violence pass drains it by
	// PULSE_VIOLENCE per round while zeroing the mob's attacks
	// (src/fight.c:1977-1981). C never clamps it, so it may go negative.
	MobWait int

	// Memory: names of players this mob remembers attacking it
	// Source: mobact.c:262-285, remember()/forget() in mobact.c:346-407
	Memory []string

	// MountRider: name of player riding this mount — from src/utils.c
	MountRider string

	// Hunting: name of player being hunted — from src/utils.c
	Hunting      string
	HuntingID    string
	HuntingMobID int

	// CustomData stores arbitrary per-instance data (e.g., damroll bonus for brain eater)
	CustomData map[string]any

	// Runtime state — typed replacement for CustomData (e.g., damroll_bonus)
	Runtime MobRuntimeState

	// Ability scores — instance-level values initialized from prototype + level boosts
	// db.c:1053-1062 applies random bonuses for mobs above level 15
	effectiveAttributes *CharStats
	affectSequence      uint64
	affectOrder         map[string]uint64
	Str                 int
	Intel               int
	Wis                 int
	Dex                 int
	Con                 int
	Cha                 int

	// Gold — instance-level with +/-20% variance from prototype (db.c:1766-1775)
	Gold           int
	bankGold       int // C GET_BANK_GOLD on this runtime body, not its controller
	BirthTime      time.Time
	Weight, Height int
	SavingThrows   [5]int

	// RaceHates tracks 5 racial hatred slots (src/structs.h race_hate[5]).
	// Initialized to -1 for all slots; matching a mob's race triggers aggression.
	RaceHates [5]int

	// Affect flags bitmask — same bit positions as AFF_* constants used by Player
	Affects uint64

	// Mob flags bitmask — from src/structs.h MOB_* defines
	Flags uint64

	// Following — name of player this mob follows (for charmed pets, etc.)
	Following         string
	followingBody     combat.Combatant
	followingSequence uint64
}

// NewMob creates a new mob instance from a prototype.
// This is called NewMob to match the existing code in world.go
func NewMob(proto *parser.Mob, roomVNum int) *MobInstance {
	// Roll HP from the mob's hit dice — C read_mobile() rolls dice(hp_num, hp_size)
	// per instance (db.c), consuming hp_num shared-PRNG draws. A prior "average"
	// shortcut drew nothing, desyncing the seeded stream on every mob spawn.
	// C's read_mobile computes dice(hit, mana) + move unconditionally
	// (src/db.c:1748-1751), and dice() returns 0 without drawing when either
	// count is non-positive (src/utils.c:66-77). A prototype whose hit dice are
	// empty therefore lands at exactly the plus, not at an invented default: a
	// medit-built mobile with no hit dice has no maximum, which
	// diag_char_to_char reports as "is bleeding awfully from big wounds."
	// (src/act.informative.c:359-381).
	hp := proto.HP.Plus
	if proto.HP.Num > 0 && proto.HP.Sides > 0 {
		hp = dprng.Dice(proto.HP.Num, proto.HP.Sides) + proto.HP.Plus
	}

	// Initialize ability scores from prototype. C applies the level>15 random
	// stat boosts (db.c:1053-1062) ONCE, at parse/boot time on the prototype
	// (parse_simple_mob); read_mobile only copies the prototype and rolls HP
	// dice + gold. The Go parser (parser/mob.go) already applies those boosts
	// at parse time with the matching draw order, so NewMob must NOT re-roll
	// them — doing so double-applied the boost and burned 6 extra PRNG draws
	// per high-level mob spawn, desyncing the shared stream (fixes the
	// hunger-thirst stat divergence).
	str := proto.Str
	intel := proto.Int
	wis := proto.Wis
	dex := proto.Dex
	con := proto.Con
	cha := proto.Cha

	// Gold variance +/-(1-20%) — db.c:1766-1774. C draws number(0,1) (the sign
	// coin-flip) BEFORE number(1,20) (the percentage), and the number(1,20) is
	// drawn inside the taken branch. Draw order is law: the two draws must match
	// C's sequence or the shared stream desyncs / mob gold values diverge.
	gold := proto.Gold
	if gold > 0 {
		// #nosec G404
		if dprng.Number(0, 1) == 0 {
			// #nosec G404
			gold += dprng.Number(1, 20) * gold / 100
		} else {
			// #nosec G404
			gold -= dprng.Number(1, 20) * gold / 100
		}
		if gold < 0 {
			gold = 0
		}
	}

	effectiveSpawnPos := proto.Position
	// A prototype with both positions unset (0,0) is the zero value of a
	// directly constructed parser.Mob, not a medit dead load: the parser
	// defaults a missing position line to 8/8 (pkg/parser/mob.go), and
	// medit leaves the default position at 8 when it writes 0 (DP-1553).
	if effectiveSpawnPos == 0 && proto.DefaultPos == 0 {
		effectiveSpawnPos = combat.PosStanding
	}
	mob := &MobInstance{
		VNum:      proto.VNum,
		RoomVNum:  roomVNum,
		CurrentHP: hp,
		MaxHP:     hp,
		// C read_mobile initializes every ordinary mob's mana fields to 10
		// (src/db.c:1069-1072), then copies that prototype state into the
		// instance (src/db.c:1744).
		CurrentMana: 10,
		MaxMana:     10,
		CurrentMove: 50,
		MaxMove:     50,
		// C read_mobile copies the whole prototype struct (db.c:1744), so the
		// mob file's loadpos (line-11 first field) is the spawn position — a
		// sleeping loader like 2109 must spawn asleep or mobile_activity's
		// position gate lets it wander on the very first settle pulses.
		// medit writes any 0..14 (src/medit.c:1061), so POS_DEAD (0) and
		// floating (9..14) are reachable load positions (DP-1553).
		Status: positionStatus(effectiveSpawnPos),
		// C read_mobile copies the whole prototype struct (db.c:1744), so the
		// mob file's act flags ride along. Without this, HasMobFlag reads a
		// zero mask for every world-loaded mob and C's MOB_AWARE backstab
		// guard (act.offensive.c:212) never fires.
		Flags: actionFlagBits(proto.ActionFlags),
		// ...and the mob file's AFFECTED flags ride along the same way —
		// nearly a thousand world mobs carry innate AFF bits (sanctuary,
		// invisibility, ...), and mag_affects' mob-affection gate
		// (magic.c:1387-1394) refuses spells whose bitvector the mob holds
		// innately.
		Affects:      affectFlagBits(proto.AffectFlags),
		Inventory:    make([]*ObjectInstance, 0),
		Equipment:    make(map[int]*ObjectInstance),
		fightingBody: nil,
		Memory:       make([]string, 0),
		CustomData:   make(map[string]any),
		Runtime:      MobRuntimeState{},
		Str:          str,
		Intel:        intel,
		Wis:          wis,
		Dex:          dex,
		Con:          con,
		Cha:          cha,
		Gold:         gold,
		Weight:       proto.Weight, Height: proto.Height,
		BirthTime: time.Unix(nowFunc(), 0),
	}
	mob.SetProto(proto)
	if mob.Status == "floating" {
		mob.floatingPos = effectiveSpawnPos
	}
	strAdd := proto.StrAdd
	mob.Runtime.StrAddOverride = &strAdd
	mob.CopyBaseAttributes()

	mob.alive.Store(true)

	// Initialize race-hate slots to empty (-1) per src/db.c.
	for i := range mob.RaceHates {
		mob.RaceHates[i] = -1
	}

	// Create AI brain
	// mob.Brain = ai.NewBrain(mob) // Temporarily commented out

	return mob
}

// SetAlive marks the mob as alive or dead.
func (m *MobInstance) SetAlive(v bool) {
	m.alive.Store(v)
}

// GetID returns the world-assigned instance ID.
func (m *MobInstance) GetID() int {
	return m.ID
}

// GetSex returns the mob's sex in Go's actor encoding
// (0=male, 1=female, 2=neutral). Mob files retain C's encoding
// (0=neutral, 1=male, 2=female), so translate at the Actor boundary.
func (m *MobInstance) GetSex() int {
	if m.Runtime.SexOverride != nil {
		return *m.Runtime.SexOverride
	}
	if m.Proto() != nil {
		switch m.Proto().Sex {
		case 1:
			return 0
		case 2:
			return 1
		default:
			return 2
		}
	}
	return 2 // neutral default
}

// GetShortDesc returns the mob's short description.
func (m *MobInstance) GetShortDesc() string {
	if m.Proto() != nil {
		return m.Proto().ShortDesc
	}
	return "a generic mob"
}

// GetRoom returns the mob's current room.
func (m *MobInstance) GetRoom() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.RoomVNum
}

// SetRoom sets the mob's current room.
func (m *MobInstance) SetRoom(vnum int) {
	if m.world != nil {
		w := m.world
		w.stopRoomFights(m)
		w.mu.Lock()
		m.moveRoomLocked(w, vnum)
		if vnum >= 0 {
			w.nextRoomEntrySequence++
			m.mu.Lock()
			m.RoomEntrySequence = w.nextRoomEntrySequence
			m.mu.Unlock()
		}
		w.mu.Unlock()
		return
	}
	m.mu.Lock()
	m.RoomVNum = vnum
	m.mu.Unlock()
}

// moveRoomLocked applies char_from_room/char_to_room's one-light adjustment
// and updates World's per-room mob index (src/handler.c:523,537-538).
// Caller holds World.mu; Mob.mu follows it, with no callbacks under either.
func (m *MobInstance) moveRoomLocked(w *World, vnum int) {
	m.mu.Lock()
	oldRoom := m.RoomVNum
	lit := false
	for _, obj := range m.Equipment {
		if isLitLightSource(obj) {
			lit = true
			break
		}
	}
	if lit && oldRoom >= 0 {
		w.adjustRoomLight(oldRoom, -1)
	}
	m.RoomVNum = vnum
	if lit && vnum >= 0 {
		w.adjustRoomLight(vnum, 1)
	}
	m.mu.Unlock()

	if oldRoom >= 0 {
		w.removeRoomMobLocked(oldRoom, m)
	}
	if vnum >= 0 && w.activeMobs[m.ID] == m {
		w.addRoomMobLocked(vnum, m)
	}
}

// GetRoomEntrySequence returns the runtime arrival order used by room looks.
func (m *MobInstance) GetRoomEntrySequence() uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.RoomEntrySequence
}

// GetMove returns the mob's current movement points. C initializes every
// spawned mobile to max_move=50 in read_mobile (src/db.c:1073,1758).
func (m *MobInstance) GetMove() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.CurrentMove
}

// SetMove sets the mob's current movement points.
func (m *MobInstance) SetMove(move int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CurrentMove = move
}

// GetMaxMove returns the mob's maximum movement points.
func (m *MobInstance) GetMaxMove() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.MaxMove
}

// SetMovePool sets the current and maximum movement points together. C assigns
// points.move then points.max_move with no interleaving (single-threaded,
// src/spec_procs2.c:359-360,444-445); one lock keeps the live pool atomic here,
// so a concurrent point_update cannot clamp the new current value to the old
// read_mobile maximum of 50 (src/db.c:1073).
func (m *MobInstance) SetMovePool(current, max int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CurrentMove = current
	m.MaxMove = max
}

// SpendMove deducts movement points after all movement gates pass.
func (m *MobInstance) SpendMove(cost int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cost < 0 || m.CurrentMove < cost {
		return false
	}
	m.CurrentMove -= cost
	return true
}

// GainMove restores movement points up to the mob's fixed maximum.
func (m *MobInstance) GainMove(gain int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CurrentMove += gain
	if m.CurrentMove > m.MaxMove {
		m.CurrentMove = m.MaxMove
	}
}

// SetFollowing changes who the mob is following.
func (m *MobInstance) SetFollowing(leader string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Following = leader
	m.followingBody = nil
	if leader == "" {
		m.followingSequence = 0
	} else {
		m.followingSequence = nextFollowerSequence()
	}
}

func (m *MobInstance) GetFollowingSequence() uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.followingSequence
}

// GetFollowing returns who the mob is following.
func (m *MobInstance) GetFollowing() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.Following
}

// HasFlag reports MOB_FLAGGED(m, flag) by name. A MOB_* action flag reads the
// instance's own bitmask, which read_mobile copies from the prototype and
// which the game and scripts may change for one mobile (mob_flags,
// SET_BIT_AR(MOB_FLAGS)). A name that is not an action bit falls back to
// the prototype's flag list.
func (m *MobInstance) HasFlag(flag string) bool {
	if m == nil {
		return false
	}
	name := strings.ToUpper(strings.TrimPrefix(strings.ToUpper(flag), "MOB_"))
	if bit, ok := actionFlagBitIndex[name]; ok {
		return m.HasMobFlag(bit)
	}
	if m.Proto() == nil {
		return false
	}
	for _, f := range m.Proto().ActionFlags {
		if strings.EqualFold(strings.TrimPrefix(f, "MOB_"), name) {
			return true
		}
	}
	return false
}

// Update runs the mob's AI update.
func (m *MobInstance) Update(world *World) error {
	// if m.Brain != nil {
	// 	return m.Brain.Update(m, world)
	// }
	return nil
}

// GetLongDesc returns the mob's long description.
func (m *MobInstance) GetLongDesc() string {
	if m.Proto() != nil {
		return m.Proto().LongDesc
	}
	return "A generic mob is here."
}

// TakeDamage applies damage to the mob.
// Death state (alive=false, removal from activeMobs, XP awards, events) is
// handled exclusively by HandleDeath — not here. Storing alive=false here
// would pre-empt HandleDeath's CompareAndSwap guard and skip the entire
// kill-payout pipeline (XP, gold, kill counter, corpse, events).
func (m *MobInstance) TakeDamage(amount int) {
	// Every one of the 24 TakeDamage call sites — melee, spells, spec procs,
	// ambush, hunger and thirst — arrives here, which is why the metric counts
	// damage taken rather than damage dealt: this side knows who lost the hit
	// points, not who took them off. Healing arrives as a negative amount and
	// is not damage.
	if amount > 0 {
		metrics.DamageTaken("mob", amount)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CurrentHP -= amount
}

// Heal restores HP to the mob.
func (m *MobInstance) Heal(amount int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CurrentHP += amount
	if m.CurrentHP > m.MaxHP {
		m.CurrentHP = m.MaxHP
	}
}

// IsAlive returns true if the mob is alive (atomic, no lock needed).
func (m *MobInstance) IsAlive() bool {
	return m.alive.Load()
}

// GetMana returns the mob's current mana.
func (m *MobInstance) GetMana() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.CurrentMana
}

// SetMana sets the mob's current mana.
func (m *MobInstance) SetMana(v int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CurrentMana = v
}

// GetMaxMana returns the mob's maximum mana.
func (m *MobInstance) GetMaxMana() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.MaxMana
}

// SetMaxMana sets the mob's maximum mana.
func (m *MobInstance) SetMaxMana(v int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.MaxMana = v
}

// AddToInventory adds an object to the mob's inventory.
func (m *MobInstance) AddToInventory(obj *ObjectInstance) {
	m.mu.Lock()
	defer m.mu.Unlock()
	obj.Location = LocInventoryMob(m.ID)
	m.Inventory = append(m.Inventory, nil)
	copy(m.Inventory[1:], m.Inventory[:len(m.Inventory)-1])
	m.Inventory[0] = obj
}

// InventorySnapshot returns the Mob's carrying list in C obj_to_char order.
func (m *MobInstance) InventorySnapshot() []*ObjectInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]*ObjectInstance(nil), m.Inventory...)
}

// RemoveFromInventory removes an object from the mob's inventory.
func (m *MobInstance) RemoveFromInventory(obj *ObjectInstance) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, item := range m.Inventory {
		if item == obj {
			m.Inventory = append(m.Inventory[:i], m.Inventory[i+1:]...)
			obj.Location = LocNowhere()
			return true
		}
	}
	return false
}

// EquipItem mirrors do_wear's obj_from_char then equip_char. Positions are C indices.
func (m *MobInstance) EquipItem(obj *ObjectInstance, position int) bool {
	if m.world != nil {
		return m.world.equipMobileFromInventory(m, obj, position)
	}

	m.mu.Lock()
	for i, item := range m.Inventory {
		if item == obj {
			m.Inventory = append(m.Inventory[:i], m.Inventory[i+1:]...)
			obj.Location = LocNowhere()
			break
		}
	}
	_, err := m.equipMobileLocked(nil, obj, position)
	equipped := m.Equipment[position] == obj
	m.mu.Unlock()
	return err == nil && equipped
}

// UnequipItem is the inventory-returning caller of unequip_char used by disarm.
func (m *MobInstance) UnequipItem(position int) *ObjectInstance {
	if m.world != nil {
		obj := m.Equipped(position)
		if obj == nil {
			return nil
		}
		if err := m.world.MoveObjectToMobInventoryFront(obj, m); err != nil {
			return nil
		}
		return obj
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	obj := m.unequipMobileLocked(nil, position)
	if obj != nil {
		obj.Location = LocInventoryMob(m.ID)
		m.Inventory = append([]*ObjectInstance{obj}, m.Inventory...)
	}
	return obj
}

// GetAC returns the mob's armor class.
func (m *MobInstance) GetAC() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ac, _, _ := m.mobilePointTotalsLocked()
	return ac
}

// mobilePointTotalsLocked computes C's aff_abils points for a mobile: the
// base (wizard-set override or prototype) plus every equipment affect and
// every timed affect record with APPLY_AC / APPLY_HITROLL / APPLY_DAMROLL.
// C's affect_modify and affect_total run for NPCs exactly as for players
// (src/handler.c:289-335, :337-372) — affect_to_char's berserk records are
// what move a berserked mobile's GET_AC/GET_HITROLL/GET_DAMROLL, and a
// cursed or poisoned mobile's hit/dam rolls shift the same way. The port's
// getters used to read only the override/prototype, so every such affect
// was inert in a mobile's combat math (the fighter-round draw split).
func (m *MobInstance) mobilePointTotalsLocked() (ac, hitroll, damroll int) {
	if m.Runtime.ACOverride != nil {
		ac = *m.Runtime.ACOverride
	} else if m.Proto() != nil {
		ac = m.Proto().AC
	}
	if m.Runtime.HitrollOverride != nil {
		hitroll = *m.Runtime.HitrollOverride
	} else if m.Proto() != nil {
		hitroll = 20 - m.Proto().THAC0
	}
	damroll = m.Runtime.DamrollBonus
	if m.Runtime.DamrollOverride != nil {
		damroll += *m.Runtime.DamrollOverride
	}
	add := func(location, modifier int) {
		switch location {
		case ApplyAC:
			ac += modifier
		case ApplyHitroll:
			hitroll += modifier
		case ApplyDamroll:
			damroll += modifier
		}
	}
	// Equipment affects are already folded into the Runtime overrides by the
	// equip pipeline (mobile_equipment.go refreshes HitrollOverride and
	// DamrollBonus on every change); re-adding them here would double-count.
	// Only the timed affect records were missing from the getters.
	for _, value := range m.CustomData {
		if af, ok := value.(*engine.Affect); ok {
			add(af.Location, af.Magnitude)
		}
	}
	// C stores hit and dam rolls as sbytes (structs.h:917); the accumulated
	// total wraps exactly as affect_total's add/remove cycles do.
	return ac, sbyteValue(hitroll), sbyteValue(damroll)
}

// GetLevel returns the mob's effective level (override or prototype).
func (m *MobInstance) GetLevel() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.Level > 0 {
		return m.Level
	}
	if m.Proto() != nil {
		return m.Proto().Level
	}
	return 1
}

// SetLevel overrides the mob's level (used by conjure_elemental, divine_int, etc.)
func (m *MobInstance) SetLevel(level int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Level = level
}

// ConfigureCreatedMobile applies create_mobile()'s per-instance level stats.
// C new_cmds2.c:588-618 writes these fields after read_mobile(), so they must
// remain instance-local and never mutate the shared mob prototype.
func (m *MobInstance) ConfigureCreatedMobile(level int) {
	damroll := 0
	ndd := 0
	if level > 10 {
		damroll = int(float64(level+1) / 1.50)
		ndd = int(float64(level) / 1.50)
	} else {
		damroll = (level + 1) / 2
		ndd = (level + 1) / 2
	}
	sdd := 4
	ac := 100 - (10 * level)
	hitroll := level
	maxHP := 10*level + 10
	if level > 22 {
		maxHP += 13 * (level - 22)
	}
	if level > 30 {
		maxHP += 560 * (level - 30)
	}
	zeroExp := 0

	m.mu.Lock()
	defer m.mu.Unlock()
	m.Level = level
	damroll = mobileSignedPoint(damroll, 8)
	m.Runtime.DamrollOverride = &damroll
	m.Runtime.DamrollBonus = 0
	m.Runtime.DamageNumOverride = &ndd
	m.Runtime.DamageSidesOverride = &sdd
	m.Runtime.HitrollOverride = &hitroll
	m.Runtime.ACOverride = &ac
	m.Runtime.ExpOverride = &zeroExp
	m.MaxHP = maxHP
	m.CurrentHP = maxHP
	// C's create_mobile zeroes the carry counters (src/new_cmds2.c:606-607).
	m.Runtime.CarriedNumber = 0
	m.Runtime.CarriedWeight = 0
}

// SetSexOverride sets the mob instance's live sex (C's clone->player.sex
// assignment in spell_mirror_image, src/spells.c:1150). The value uses Go's
// actor sex encoding (SexMale=0, SexFemale=1, SexNeutral=2), the same encoding
// GetSex returns.
func (m *MobInstance) SetSexOverride(sex int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Runtime.SexOverride = &sex
}

// SetDamroll overrides the mob's instance-local GET_DAMROLL value. C specials
// may assign points.damroll on a spawned mobile without changing its shared
// prototype (src/spec_procs2.c:1743).
func (m *MobInstance) SetDamroll(damroll int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Runtime.DamrollOverride = &damroll
}

// adjustHitroll mirrors a direct mutation of char_data.points.hitroll while
// keeping the change on this mobile instance rather than its shared prototype.
func (m *MobInstance) adjustHitroll(delta int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	hitroll := 0
	if m.Runtime.HitrollOverride != nil {
		hitroll = *m.Runtime.HitrollOverride
	} else if proto := m.Proto(); proto != nil {
		hitroll = 20 - proto.THAC0
	}
	hitroll = mobileSignedPoint(hitroll+delta, 8)
	m.Runtime.HitrollOverride = &hitroll
}

// adjustDamroll mirrors a direct mutation of char_data.points.damroll while
// keeping the change on this mobile instance rather than its shared prototype.
func (m *MobInstance) adjustDamroll(delta int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	damroll := mobileSignedPoint(m.damrollPointLocked()+delta, 8)
	m.Runtime.DamrollOverride = &damroll
	m.Runtime.DamrollBonus = 0
}

// SetDamageDice overrides the instance-local mob_specials damage dice.
// Native specials can mutate these without changing the shared prototype.
func (m *MobInstance) SetDamageDice(num, sides int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Runtime.DamageNumOverride = &num
	m.Runtime.DamageSidesOverride = &sides
}

// AddDamrollBonus adds to the instance-local GET_DAMROLL value without
// mutating the shared mob prototype. C specials use this for permanent
// per-instance growth such as brain_eater at level 30.
func (m *MobInstance) AddDamrollBonus(bonus int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	damroll := mobileSignedPoint(m.damrollPointLocked()+bonus, 8)
	m.Runtime.DamrollOverride = &damroll
	m.Runtime.DamrollBonus = 0
}

// GetDamageRoll returns the damage dice for the mob's attacks.
func (m *MobInstance) GetDamageRoll() combat.DiceRoll {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.Proto() != nil {
		num := m.Proto().Damage.Num
		sides := m.Proto().Damage.Sides
		plus := m.Proto().Damage.Plus
		if m.Runtime.DamageNumOverride != nil {
			num = *m.Runtime.DamageNumOverride
		}
		if m.Runtime.DamageSidesOverride != nil {
			sides = *m.Runtime.DamageSidesOverride
		}
		if m.Runtime.DamrollOverride != nil {
			// The mob-file damage plus is the normal Go representation of the
			// C damroll value. Once C overwrites points.damroll, it must not be
			// counted again as the dice roll's plus component.
			plus = 0
		}
		return combat.DiceRoll{
			Num:   num,
			Sides: sides,
			Plus:  plus,
		}
	}
	return combat.DiceRoll{Num: 0, Sides: 0, Plus: 0} // bare hands
}

// Combatant interface implementation

// GetTHAC0 returns the mob's THAC0.
func (m *MobInstance) GetTHAC0() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.Proto() != nil {
		return m.Proto().THAC0
	}
	return 20 // Default
}

// GetHP returns the mob's current health.
func (m *MobInstance) GetHP() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.CurrentHP
}

// GetMaxHP returns the mob's maximum health.
func (m *MobInstance) GetMaxHP() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.MaxHP
}

// SetMaxHP sets the mob's maximum health.
func (m *MobInstance) SetMaxHP(hp int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.MaxHP = hp
}

// IsNPC returns true for mobs.
func (m *MobInstance) IsNPC() bool {
	return true
}

// GetStatus returns the mob's status string.
func (m *MobInstance) GetStatus() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.Status
}

// SetStatus sets the mob's status string.
func (m *MobInstance) SetStatus(status string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Status = status
	if status != "floating" {
		m.floatingPos = 0
	} else if m.floatingPos == 0 {
		m.floatingPos = 9
	}
}

// GetPosition returns the mob's current position.
func (m *MobInstance) GetPosition() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	// Convert status string to position constant
	switch m.Status {
	case "dead":
		return combat.PosDead
	case "mortally_wounded":
		return combat.PosMortally
	case "incapacitated":
		return combat.PosIncap
	case "stunned":
		return combat.PosStunned
	case "sleeping":
		return combat.PosSleeping
	case "resting":
		return combat.PosResting
	case "sitting":
		return combat.PosSitting
	case "fighting":
		return combat.PosFighting
	case "standing":
		return combat.PosStanding
	case "floating":
		if m.floatingPos != 0 {
			return m.floatingPos
		}
		// Status set directly without a recorded value: the first
		// floating position (src/act.informative.c:1355).
		return 9
	default:
		// Zero-value / unknown status falls back to standing: only an
		// explicit "floating" status (from a 9..14 load position) is
		// floating. The do_score default arm handles int positions
		// outside 0..8 at the text layer, not this string fallback.
		return combat.PosStanding
	}
}

// actionFlagBitIndex maps an action flag name to its MOB_* bit, from the
// canonical ActionBitNames table (index = C MOB_* bit), so extended flags
// such as AGGR24 and LOOTS are carried onto mob instances.
var actionFlagBitIndex = func() map[string]int {
	index := make(map[string]int, len(ActionBitNames))
	for i, n := range ActionBitNames {
		index[n] = i
	}
	return index
}()

// actionFlagBits converts parsed act-flag names to the C MOB_* bitmask.
func actionFlagBits(names []string) uint64 {
	var bits uint64
	for _, n := range names {
		name := strings.TrimPrefix(strings.ToUpper(n), "MOB_")
		if bit, ok := actionFlagBitIndex[name]; ok {
			bits |= 1 << uint(bit)
		}
	}
	return bits
}

// affectFlagBitNames mirrors the parser's affect-flag name table
// (parser/mob.go affectBitNames); index = C AFF_* bit (structs.h:310-348).
// Kept in sync by TestAffectFlagBitsMatchParserTable.
var affectFlagBitNames = []string{
	"BLIND", "INVISIBLE", "DETECT_ALIGN", "DETECT_INVIS", "DETECT_MAGIC",
	"SENSE_LIFE", "WATERWALK", "SANCTUARY", "GROUP", "CURSE",
	"INFRAVISION", "POISON", "PROTECT_EVIL", "PROTECT_GOOD", "SLEEP",
	"NOTRACK", "FLESH_ALTER", "DODGE", "SNEAK", "HIDE",
	"BERSERK", "CHARM", "FOLLOW", "WIMPY", "KUJI_KIRI",
	"CUTTHROAT", "FLY", "WEREWOLF", "VAMPIRE", "MOUNT",
	"INVULN", "FLAMING", "NOTHING", "HASTE", "SLOW",
	"DREAM", "WATERBREATHE", "METALSKIN", "ROBBED",
}

// affectFlagBits converts parsed affect-flag names to the C AFF_* bitmask.
// The bits are C struct positions — the same positions MobInstance.Affects
// and the spells package's mob-affection gate use.
func affectFlagBits(names []string) uint64 {
	index := make(map[string]int, len(affectFlagBitNames))
	for i, n := range affectFlagBitNames {
		index[n] = i
	}
	var bits uint64
	for _, n := range names {
		if bit, ok := index[n]; ok {
			bits |= 1 << uint(bit)
		}
	}
	return bits
}

// positionStatus maps a C POS_* loadpos constant to the Status string
// encoding. Values outside 0..8 are floating: C's do_score default arm
// (src/act.informative.c:1355) prints floating for any position medit
// (src/medit.c:1061, src/olc.h:46) or a world file stores above standing.
func positionStatus(pos int) string {
	switch pos {
	case combat.PosDead:
		return "dead"
	case combat.PosMortally:
		return "mortally_wounded"
	case combat.PosIncap:
		return "incapacitated"
	case combat.PosStunned:
		return "stunned"
	case combat.PosSleeping:
		return "sleeping"
	case combat.PosResting:
		return "resting"
	case combat.PosSitting:
		return "sitting"
	case combat.PosFighting:
		return "fighting"
	case combat.PosStanding:
		return "standing"
	default:
		return "floating"
	}
}

// SetPosition sets the mob's position using the same int constants as Player.
func (m *MobInstance) SetPosition(pos int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch pos {
	case combat.PosDead:
		m.Status = "dead"
		m.floatingPos = 0
	case combat.PosMortally:
		m.Status = "mortally_wounded"
		m.floatingPos = 0
	case combat.PosIncap:
		m.Status = "incapacitated"
		m.floatingPos = 0
	case combat.PosStunned:
		m.Status = "stunned"
		m.floatingPos = 0
	case combat.PosSleeping:
		m.Status = "sleeping"
		m.floatingPos = 0
	case combat.PosResting:
		m.Status = "resting"
		m.floatingPos = 0
	case combat.PosSitting:
		m.Status = "sitting"
		m.floatingPos = 0
	case combat.PosFighting:
		m.Status = "fighting"
		m.floatingPos = 0
	case combat.PosStanding:
		m.Status = "standing"
		m.floatingPos = 0
	default:
		m.Status = "floating"
		m.floatingPos = pos
	}
}

// GetName returns the mob's short description as its name.
func (m *MobInstance) GetName() string {
	m.mu.RLock()
	name := m.Runtime.NameOverride
	m.mu.RUnlock()
	if name != "" {
		return name
	}
	return m.GetShortDesc()
}

// SendMessage sends a message to the mob (no-op for mobs, but needed for interface).
func (m *MobInstance) SendMessage(msg string) {
	// C send_to_char writes to ch->desc (comm.c): a descriptorless mobile is
	// a silent no-op, and a mobile a wizard SWITCHed onto delivers to that
	// wizard's connection. Descriptor ownership is only ever non-nil for a
	// switched body, so this stays a no-op for every ordinary mobile.
	if m.world == nil || m.world.MobileMessageSink == nil || m.world.MobileDescriptorOwner == nil {
		return
	}
	if m.world.MobileDescriptorOwner(m) != nil {
		m.world.MobileMessageSink(m, []byte(msg))
	}
}

// SendRaw writes bytes to a switched mobile's descriptor owner without text
// framing (C send_to_char into the same output buffer). Used by the VT infobar
// frame, which must concatenate with the following line exactly as C does.
func (m *MobInstance) SendRaw(msg string) {
	if m.world == nil || m.world.MobileRawSink == nil || m.world.MobileDescriptorOwner == nil {
		return
	}
	if m.world.MobileDescriptorOwner(m) != nil {
		m.world.MobileRawSink(m, []byte(msg))
	}
}

// SendLiteral is Player.SendLiteral for a switched mobile: the bytes reach the
// wizard's descriptor as C's send_to_char wrote them, with no terminator
// appended and no line ending folded, and they count as output, so the prompt
// follows. Silent for an ordinary descriptorless mobile, like SendMessage.
func (m *MobInstance) SendLiteral(msg string) {
	if m.world == nil || m.world.MobileLiteralSink == nil || m.world.MobileDescriptorOwner == nil {
		return
	}
	if m.world.MobileDescriptorOwner(m) != nil {
		m.world.MobileLiteralSink(m, []byte(msg))
	}
}

// GetWaitState returns the mob's remaining ch->wait in pulses. Nothing gates
// on it for a descriptorless mob (C reads ch->wait only through descriptors).
func (m *MobInstance) GetWaitState() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.WaitState
}

// SetWaitState sets the mob's ch->wait. The argument is expressed in
// PULSE_VIOLENCE rounds (WAIT_STATE(ch, PULSE_VIOLENCE*n)), converted to
// pulses like the player accessor so shared call sites write identical
// values to both body kinds.
func (m *MobInstance) SetWaitState(rounds int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.WaitState = rounds * engine.PULSE_VIOLENCE
}

// SetWaitStatePulses sets the raw ch->wait pulse count for C paths whose
// WAIT_STATE argument is not an even number of PULSE_VIOLENCE rounds.
func (m *MobInstance) SetWaitStatePulses(pulses int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if pulses < 0 {
		pulses = 0
	}
	m.WaitState = pulses
}

func (m *MobInstance) getAmbushAction() uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.ambushAction
}

func (m *MobInstance) setAmbushAction(action uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ambushAction = action
}

func (m *MobInstance) clearAmbushAction() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ambushAction = 0
}

// DecrementWaitState reduces ch->wait by one pulse, for a mob carrying a
// switched descriptor (port of comm.c:597's per-loop decrement).
func (m *MobInstance) DecrementWaitState() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.WaitState > 0 {
		m.WaitState--
	}
}

// GetMobWait returns GET_MOB_WAIT: the Lua timer counter the flee, cast and
// spec gates read and the violence pass drains (src/utils.h:434).
func (m *MobInstance) GetMobWait() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.MobWait
}

// SetMobWait sets GET_MOB_WAIT. The value is the raw counter C stores — the
// Lua bridge writes scripts' timer verbatim, and the violence pass subtracts
// PULSE_VIOLENCE per round without clamping (may go negative; a negative
// counter keeps blocking the NPC stand-up, C's own arithmetic).
func (m *MobInstance) SetMobWait(pulses int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.MobWait = pulses
}

// SetFightingBody sets the actual opponent without changing posture.
// C damage stands the victim after the opener has read its sleeping posture.
func (m *MobInstance) SetFightingBody(target combat.Combatant) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fightingBody = target
}

func (m *MobInstance) GetFightingBody() combat.Combatant {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.fightingBody
}

// StopFighting clears the fighting state.
func (m *MobInstance) StopFighting() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fightingBody = nil
	// Re-derive position from HP rather than forcing "standing": a mob beaten
	// into the wounded band must stay downed when it stops fighting. Mirrors
	// Merc stop_fighting (reset to default_pos, then update_pos). DP-1021.
	m.Status = mobStatusFromHP(m.CurrentHP)
	m.floatingPos = 0
}

// mobStatusFromHP maps HP to the Status string for the wounded band, matching
// combat.GetPositionFromHP for positive HP → standing and the negative bands.
func mobStatusFromHP(hp int) string {
	if hp > 0 {
		return "standing"
	}
	if hp <= -11 {
		return "dead"
	}
	if hp <= -6 {
		return "mortally_wounded"
	}
	if hp <= -3 {
		return "incapacitated"
	}
	return "stunned"
}

// GetFighting returns who the mob is fighting (empty string if not fighting).
func (m *MobInstance) GetFighting() string {
	target := m.GetFightingBody()
	if target == nil {
		return ""
	}
	return target.GetName()
}

// GetClass returns the mob's class
func (m *MobInstance) GetClass() int {
	if m.Runtime.ClassOverride != nil {
		return *m.Runtime.ClassOverride
	}
	return 0 // CLASS_MAGE
}

// GetStr returns the mob's strength (instance-level, includes level boosts).
func (m *MobInstance) GetStr() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.effectiveAttributesLocked().Str
}

// GetDex returns the mob's dexterity (instance-level, includes level boosts).
func (m *MobInstance) GetDex() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.effectiveAttributesLocked().Dex
}

// GetInt returns the mob's intelligence (instance-level, includes level boosts).
func (m *MobInstance) GetInt() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.effectiveAttributesLocked().Int
}

// GetWis returns the mob's wisdom (instance-level, includes level boosts).
func (m *MobInstance) GetWis() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.effectiveAttributesLocked().Wis
}

// GetCon returns the mob's constitution (instance-level, includes level boosts).
func (m *MobInstance) GetCon() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.effectiveAttributesLocked().Con
}

// GetCha returns the mob's charisma (instance-level, includes level boosts).
func (m *MobInstance) GetCha() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.effectiveAttributesLocked().Cha
}

// GetHitroll returns the mob's file-derived hitroll plus equipment bonuses.
// C parses the mob-file THAC0 field as points.hitroll = 20 - thac0
// (src/db.c:1064), while hit() itself always starts NPCs at THAC0 20. The
// field is an sbyte (src/structs.h:916), so both the file-derived value and
// any later write wrap to it.
func (m *MobInstance) GetHitroll() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, hitroll, _ := m.mobilePointTotalsLocked()
	return hitroll
}

// GetDamroll returns the mob's damroll: base (override + equip bonus) plus
// every APPLY_DAMROLL affect record, as C's affect_total recomputes it
// (src/handler.c:337-372). GET_DAMROLL is points.damroll, an sbyte
// (src/structs.h:917), so the accumulated value wraps exactly as
// affect_total's add/remove cycles do.
func (m *MobInstance) GetDamroll() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, _, damroll := m.mobilePointTotalsLocked()
	return damroll
}

// GetStrAdd returns the mob's strength add
func (m *MobInstance) GetStrAdd() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.effectiveAttributesLocked().StrAdd
}

// Scripting interface implementations

func (m *MobInstance) GetVNum() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.VNum
}

func (m *MobInstance) GetHealth() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.CurrentHP
}

// GetExp returns the instance experience value, including create_mobile's
// explicit zero override, falling back to the prototype for ordinary mobs.
func (m *MobInstance) GetExp() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.Runtime.ExpOverride != nil {
		return *m.Runtime.ExpOverride
	}
	if m.Proto() != nil {
		return m.Proto().Exp
	}
	return 0
}

func (m *MobInstance) SetHealth(health int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CurrentHP = health
}

func (m *MobInstance) GetMaxHealth() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.MaxHP
}

func (m *MobInstance) GetGold() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.Gold
}

// GetBankGold reads the balance of this live mobile body.
func (m *MobInstance) GetBankGold() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.bankGold
}

func (m *MobInstance) DepositGold(amount int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if amount <= 0 || m.Gold < amount {
		return 0
	}
	m.Gold -= amount
	m.bankGold += amount
	return amount
}

func (m *MobInstance) WithdrawBankGold(amount int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if amount <= 0 || m.bankGold < amount {
		return 0
	}
	m.Gold += amount
	m.bankGold -= amount
	return amount
}

// SetGold updates the mob's instance gold.
func (m *MobInstance) SetGold(gold int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Gold = gold
}

// SpendGold atomically checks and deducts the mob's gold, mirroring
// Player.SpendGold. A separate GetGold check followed by SetGold(GetGold()-n)
// is a check-then-act that two concurrent commands both pass (CWE-367).
// Compares m.Gold < amount directly without an amount > 0 bypass (DP-1625).
func (m *MobInstance) SpendGold(amount int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Gold < amount {
		return false
	}
	m.Gold -= amount
	return true
}

// updateGold applies a balance change while holding the mob lock. The callback
// returns the replacement balance and whether the operation was accepted.
func (m *MobInstance) updateGold(change func(int) (int, bool)) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	gold, ok := change(m.Gold)
	if ok {
		m.Gold = gold
	}
	return ok
}

// IsAffected returns true if the given AFF bit is set on the mob.
func (m *MobInstance) IsAffected(bit int) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.Affects&(1<<bit) != 0
}

// HasSpellAffect reports whether the mob currently carries an active affect
// record for spellID, matching C's affected_by_spell (src/handler.c:460-469).
func (m *MobInstance) HasSpellAffect(spellID int) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, value := range m.CustomData {
		if aff, ok := value.(*engine.Affect); ok && aff != nil && aff.SpellID == spellID {
			return true
		}
	}
	return false
}

// IsInGroup reports the mobile's AFF_GROUP state, as tested by C callers such
// as spell_parser.c:894. C's are_grouped helper adds the leader/follower
// relationship checks (src/utils.c:655-674).
func (m *MobInstance) IsInGroup() bool {
	return m.IsAffected(affGroup)
}

// SetAffected sets the given AFF bit on the mob.
func (m *MobInstance) SetAffected(bit int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Affects |= (1 << bit)
}

// RemoveAffected clears the given AFF bit on the mob.
func (m *MobInstance) RemoveAffected(bit int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Affects &^= (1 << bit)
}

func (m *MobInstance) GetRoomVNum() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.RoomVNum
}

func (m *MobInstance) GetPrototype() scripting.ScriptableMobPrototype {
	return m.Proto()
}

// HasMobFlag returns true if the given MOB flag bit is set.
func (m *MobInstance) HasMobFlag(bit int) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if bit < 0 || bit >= 64 {
		return false
	}
	return m.Flags&(1<<uint(bit)) != 0
}

// SetMobFlag sets the given MOB flag bit.
func (m *MobInstance) SetMobFlag(bit int) {
	if bit < 0 || bit >= 64 {
		return
	}
	if bit == MobFlagExtract && m.world != nil {
		w := m.world
		w.mu.Lock()
		m.mu.Lock()
		m.Flags |= 1 << uint(bit)
		m.mu.Unlock()
		if w.activeMobs[m.ID] == m {
			if w.pendingMobileExtractions == nil {
				w.pendingMobileExtractions = make(map[*MobInstance]struct{})
			}
			w.pendingMobileExtractions[m] = struct{}{}
		}
		w.mu.Unlock()
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Flags |= 1 << uint(bit)
}

// GetHunting returns the mob's current hunting target name.
func (m *MobInstance) GetHunting() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.Hunting
}

// IsHunting returns true if the mob has an active hunting target.
func (m *MobInstance) IsHunting() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.Hunting != ""
}

// ClearHunting clears the mob's hunting target.
func (m *MobInstance) ClearHunting() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Hunting = ""
	m.HuntingID = ""
	m.HuntingMobID = 0
}

// SetHunting — defined in deferred_fight_fns.go (full implementation with nil guard)
// func (m *MobInstance) SetHunting(targetName string) — kept there

// GetTarget returns the mob's current combat target.
func (m *MobInstance) GetTarget() *MobInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.Target
}

// SetTarget sets the mob's current combat target.
func (m *MobInstance) SetTarget(target *MobInstance) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Target = target
}

// GetMemory returns a copy of the mob's memory list.
// Mutations go through Remember() and Forget() in deferred_fight_fns.go.
func (m *MobInstance) GetMemory() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, len(m.Memory))
	copy(out, m.Memory)
	return out
}

// ClearMemory clears the mob's entire memory list.
func (m *MobInstance) ClearMemory() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Memory = nil
}

// GetMountRider returns the name of the player riding this mount.
func (m *MobInstance) GetMountRider() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.MountRider
}

// SetMountRider sets the name of the player riding this mount.
func (m *MobInstance) SetMountRider(rider string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.MountRider = rider
}

// SetAffectFlags replaces the mob's entire affect flags bitmask.
func (m *MobInstance) SetAffectFlags(flags uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Affects = flags
}

// GetHuntingID returns the ID of the player being hunted.
func (m *MobInstance) GetHuntingID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.HuntingID
}

// SetHuntingID sets the ID of the player being hunted.
func (m *MobInstance) SetHuntingID(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.HuntingID = id
}

// GetAffects returns the mob's affect flags bitmask.
func (m *MobInstance) GetAffects() uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.Affects
}

// HasAffect checks if a specific affect bit is set.
func (m *MobInstance) HasAffect(bit int) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.Affects&(1<<bit) != 0
}

// ClearAffect clears a specific affect bit.
func (m *MobInstance) ClearAffect(bit int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Affects &= ^(1 << bit)
}

// GetMobFlags returns the mob's flags bitmask.
func (m *MobInstance) GetMobFlags() uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.Flags
}

// ClearMobFlag clears a specific mob flag bit.
func (m *MobInstance) ClearMobFlag(bit int) {
	if bit < 0 || bit >= 64 {
		return
	}
	if bit == MobFlagExtract && m.world != nil {
		w := m.world
		w.mu.Lock()
		m.mu.Lock()
		m.Flags &= ^(1 << uint(bit))
		m.mu.Unlock()
		delete(w.pendingMobileExtractions, m)
		w.mu.Unlock()
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Flags &= ^(1 << uint(bit))
}

// IsFighting returns whether the mob is currently in combat.
func (m *MobInstance) IsFighting() bool { return m.GetFightingBody() != nil }

// GetAlignment returns the mob's alignment from its prototype.
func (m *MobInstance) GetAlignment() int {
	return m.alignmentLocked()
}

func (m *MobInstance) alignmentLocked() int {
	if m.Runtime.AlignmentOverride != nil {
		return *m.Runtime.AlignmentOverride
	}
	if m.Proto() != nil {
		return m.Proto().Alignment
	}
	return 0
}

// Proto returns the mob's prototype snapshot. The returned
// *parser.Mob is immutable — writers clone+swap via SetProto — so
// callers can safely dereference it without holding the instance lock.
func (m *MobInstance) Proto() *parser.Mob {
	return m.prototype.Load()
}

// SetProto atomically replaces the mob's prototype snapshot.
// Callers must pass a freshly cloned *parser.Mob, never a shared pointer
// that will be mutated afterwards.
func (m *MobInstance) SetProto(p *parser.Mob) {
	m.prototype.Store(p)
}

// SetName sets the mob instance's short description (name).
func (m *MobInstance) SetName(name string) {
	if proto := m.Proto(); proto != nil {
		clone := *proto
		clone.ShortDesc = name
		m.SetProto(&clone)
	}
}

// AddAffect adds an engine.Affect to the mob's affect flags.
// For mobs, affects are tracked as bitmask flags on AffectFlags.
func (m *MobInstance) AddAffect(aff *engine.Affect) {
	m.mu.Lock()
	if m.CustomData == nil {
		m.CustomData = make(map[string]any)
	}
	if m.affectOrder == nil {
		m.affectOrder = make(map[string]uint64)
	}
	key := fmt.Sprintf("affect_%d", aff.SpellID)
	for n := 1; m.CustomData[key] != nil; n++ {
		key = fmt.Sprintf("affect_%d_%d", aff.SpellID, n)
	}
	m.affectSequence++
	m.CustomData[key] = aff
	m.affectOrder[key] = m.affectSequence
	m.mu.Unlock()
	for engFlag, cBit := range EngineFlagToAffBit {
		if aff.Flags&engFlag != 0 {
			m.SetAffected(cBit)
		}
	}
	m.AffectTotal()
}

// JoinAffect chooses the newest matching record, C's affected-list head
// (src/handler.c:476-495), without depending on Go map iteration order.
func (m *MobInstance) JoinAffect(aff *engine.Affect, addDuration, addMagnitude bool) {
	m.mu.Lock()
	var current *engine.Affect
	var selected string
	var sequence uint64
	for key, value := range m.CustomData {
		candidate, ok := value.(*engine.Affect)
		if !ok || candidate.SpellID != aff.SpellID || candidate.Location != aff.Location {
			continue
		}
		order := m.affectOrder[key]
		if current == nil || order > sequence || (order == sequence && key > selected) {
			current = candidate
			selected = key
			sequence = order
		}
	}
	if current != nil {
		if addDuration {
			aff.Duration += current.Duration
		}
		if addMagnitude {
			aff.Magnitude += current.Magnitude
		}
		delete(m.CustomData, selected)
		delete(m.affectOrder, selected)
	}
	m.mu.Unlock()
	aff.ExpiresAt = time.Now().Add(time.Duration(aff.Duration) * engine.TickDuration)
	m.AddAffect(aff)
}

// RemoveAffectRecord unlinks exactly one affect record — af — the way C's
// affect_remove removes the single expiring node (src/handler.c:428-438):
// every other record of the same spell survives with its own modifier. This
// is the expiry-path removal; RemoveAffectBySpell below is affect_from_char,
// C's remove-all, and belongs on the dispel/die paths (DP-1478).
func (m *MobInstance) RemoveAffectRecord(af *engine.Affect) {
	m.mu.Lock()
	removed := false
	var remainingFlags uint64
	for key, value := range m.CustomData {
		candidate, ok := value.(*engine.Affect)
		if !ok {
			continue
		}
		if candidate == af {
			delete(m.CustomData, key)
			delete(m.affectOrder, key)
			removed = true
			continue
		}
		remainingFlags |= candidate.Flags
	}
	m.mu.Unlock()
	if !removed {
		return
	}
	for engFlag, cBit := range EngineFlagToAffBit {
		if af.Flags&engFlag != 0 && remainingFlags&engFlag == 0 {
			m.RemoveAffected(cBit)
		}
	}
	m.AffectTotal()
}

// RemoveAffectBySpell removes every location for this spell, as affect_from_char
// does in src/handler.c:449-456. A missing spell does not run affect_total.
func (m *MobInstance) RemoveAffectBySpell(spellNum int) {
	m.mu.Lock()
	var removed []*engine.Affect
	var remainingFlags uint64
	for key, value := range m.CustomData {
		aff, ok := value.(*engine.Affect)
		if !ok {
			continue
		}
		if aff.SpellID != spellNum {
			remainingFlags |= aff.Flags
			continue
		}
		removed = append(removed, aff)
		delete(m.CustomData, key)
		delete(m.affectOrder, key)
	}
	m.mu.Unlock()
	for _, aff := range removed {
		for engFlag, cBit := range EngineFlagToAffBit {
			if aff.Flags&engFlag != 0 {
				m.RemoveAffected(cBit)
			}
		}
	}
	if len(removed) > 0 {
		for engFlag, cBit := range EngineFlagToAffBit {
			if remainingFlags&engFlag != 0 {
				m.SetAffected(cBit)
			}
		}
		m.AffectTotal()
	}
}

// OrderedAffects returns active spell affects in C's newest-first ch->affected
// order (src/handler.c:391,415).
func (m *MobInstance) OrderedAffects() []*engine.Affect {
	m.mu.RLock()
	defer m.mu.RUnlock()
	type entry struct {
		key   string
		order uint64
		aff   *engine.Affect
	}
	var entries []entry
	for key, value := range m.CustomData {
		if aff, ok := value.(*engine.Affect); ok && aff != nil {
			entries = append(entries, entry{key: key, order: m.affectOrder[key], aff: aff})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].order != entries[j].order {
			return entries[i].order > entries[j].order
		}
		return entries[i].key > entries[j].key
	})
	out := make([]*engine.Affect, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.aff)
	}
	return out
}

// HitModifiers returns combat modifiers for the mob's equipped weapon.
// Source: fight.c:1793 (ITEM_BLESS weapon bonus). Mobs do not have a drunk condition.
func (m *MobInstance) HitModifiers() combat.HitModifiers {
	var blessed bool
	if weapon := m.Equipped(mobWearWield); weapon != nil && weapon.GetTypeFlag() == ITEM_WEAPON {
		blessed = weapon.HasExtraFlag(0, itemExtraBless)
	}
	return combat.HitModifiers{
		WeaponBlessed: blessed,
	}
}

// SetAlignment sets GET_ALIGNMENT on this instance.
func (m *MobInstance) SetAlignment(align int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Runtime.AlignmentOverride = &align
}

// GetTalk reads C's GET_TALK(ch, i) (src/spec_procs.c:1328-1329).
func (m *MobInstance) GetTalk(i int) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if i < 0 || i >= len(m.Runtime.Talk) {
		return 0
	}
	return m.Runtime.Talk[i]
}

// SetTalk writes C's GET_TALK(ch, i) (src/spec_procs.c:1318-1320).
func (m *MobInstance) SetTalk(i, v int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i < 0 || i >= len(m.Runtime.Talk) {
		return
	}
	m.Runtime.Talk[i] = v
}

// ResetTalk zeroes C's GET_TALK(ch, 0..2) (src/spec_procs.c:1318-1320,
// :1365-1367).
func (m *MobInstance) ResetTalk() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Runtime.Talk = [3]int{}
}

// GetSavingThrow exposes C points.saving_throws to the existing spell accessor.
func (m *MobInstance) GetSavingThrow(kind int) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if kind < 0 || kind >= len(m.SavingThrows) {
		return 0
	}
	return m.SavingThrows[kind]
}

// GetDamrollPoint reads C points.damroll, including the mob-file dice plus.
// Combatant keeps that plus in GetDamageRoll until the first runtime write.
func (m *MobInstance) GetDamrollPoint() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.damrollPointLocked()
}

func (m *MobInstance) damrollPointLocked() int {
	base := 0
	if proto := m.Proto(); proto != nil {
		base = proto.Damage.Plus
	}
	if m.Runtime.DamrollOverride != nil {
		base = *m.Runtime.DamrollOverride
	}
	return mobileSignedPoint(base+m.Runtime.DamrollBonus, 8)
}

// SetFollowingBody preserves the selected leader across duplicate descriptions.
func (m *MobInstance) SetFollowingBody(body combat.Combatant) {
	name := ""
	if body != nil {
		name = body.GetName()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Following = name
	m.followingBody = body
	if body == nil {
		m.followingSequence = 0
	} else {
		m.followingSequence = nextFollowerSequence()
	}
}

func (b *MobInstance) CombatRetired() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.combatRetired
}

func (b *MobInstance) SetCombatRetired(retired bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.combatRetired = retired
}
