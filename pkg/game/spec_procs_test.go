package game

import (
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/engine"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/scripting"
	"github.com/zax0rz/darkpawns/pkg/spells"
)

// newSpecProcTestWorld creates a minimal world for spec proc tests.
func newSpecProcTestWorld(t *testing.T) (*World, *Player, func() string) {
	t.Helper()

	parsed := &parser.World{
		Rooms: []parser.Room{
			{VNum: 1001, Name: "Dump Room", Zone: 1},
		},
		Objs: []parser.Obj{
			{
				VNum:      3001,
				Keywords:  "sword steel",
				ShortDesc: "a steel sword",
				LongDesc:  "A steel sword lies here.",
				Cost:      100,
			},
		},
	}

	w, err := NewWorld(parsed)
	if err != nil {
		t.Fatalf("NewWorld failed: %v", err)
	}
	t.Cleanup(func() { w.StopAITicker() })
	wireLiveNPCDispatchForTest(w)

	var out strings.Builder
	w.MessageSink = func(_ string, msg []byte) { out.Write(msg) }
	lastMsg := func() string { s := out.String(); out.Reset(); return s }

	player := NewPlayer(1, "Tester", 1001)
	player.SetLevel(5)
	if err := w.AddPlayer(player); err != nil {
		t.Fatalf("AddPlayer failed: %v", err)
	}

	return w, player, lastMsg
}

var specProcTestMobVNum atomic.Int64

// newSpecProcTestMob creates a minimal, non-spec-bearing mob instance for use
// in spec proc tests. The mob is positioned in roomVNum with the given level,
// standing, and positive HP.
func newSpecProcTestMob(t *testing.T, w *World, roomVNum, level int) *MobInstance {
	t.Helper()

	vnum := int(specProcTestMobVNum.Add(1)) + 99000
	proto := &parser.Mob{
		VNum:      vnum,
		Keywords:  "testmob",
		ShortDesc: "a test mob",
		LongDesc:  "A test mob is here.",
		Level:     level,
		HP:        parser.DiceRoll{Num: 1, Sides: 8, Plus: 20},
		Alignment: 0,
		Race:      1,
		// C parse_simple_mob seeds INT/WIS 11 (src/db.c:1034-1035); a literal
		// that leaves them 0 is silenced by do_say (src/act.comm.c:766-771).
		Int: 11,
		Wis: 11,
	}
	w.mu.Lock()
	w.mobs[vnum] = proto
	w.mu.Unlock()

	mob, err := w.SpawnMob(vnum, roomVNum)
	if err != nil {
		t.Fatalf("SpawnMob failed: %v", err)
	}
	mob.SetLevel(level)
	mob.SetPosition(combat.PosStanding)
	mob.CurrentHP = 50
	return mob
}

// assertNotPanic wraps fn in a deferred recover and fails the test if it panics.
func assertNotPanic(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic: %v\n%s", r, debug.Stack())
		}
	}()
	fn()
}

// isMobSpecName returns true if name appears in MobSpecAssign.
func isMobSpecName(name string) bool {
	for _, n := range MobSpecAssign {
		if n == name {
			return true
		}
	}
	return false
}

// isObjSpecName returns true if name appears in ObjSpecAssign.
func isObjSpecName(name string) bool {
	for _, n := range ObjSpecAssign {
		if n == name {
			return true
		}
	}
	return false
}

// isRoomSpecName returns true if name appears in RoomSpecAssign.
func isRoomSpecName(name string) bool {
	for _, n := range RoomSpecAssign {
		if n == name {
			return true
		}
	}
	return false
}

func TestGetMobVNumSpecUsesCFinalAssignments(t *testing.T) {
	for vnum, want := range map[int]string{
		8014:  "guild",  // later C ASSIGNMOB overrides guild_guard
		11024: "cleric", // later C ASSIGNMOB overrides magic_user
	} {
		if got := MobSpecAssign[vnum]; got != want {
			t.Errorf("MobSpecAssign[%d] = %q, want C's final %q", vnum, got, want)
		}
		if GetMobSpec(vnum) == nil {
			t.Errorf("GetMobSpec(%d) = nil for registered %q", vnum, want)
		}
	}
}

// TestSpecProc_SmokeAll invokes every registered spec proc with benign input
// and asserts no panic. This catches nil-pointer crashes across the entire
// spec proc registry (DP-965).
func TestSpecProc_SmokeAll(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)
	mob := newSpecProcTestMob(t, w, 1001, 10)

	names := AllSpecNames()
	for name := range names {
		t.Run(name, func(t *testing.T) {
			fn := GetSpec(name)
			if fn == nil {
				t.Skipf("spec %q registered but function is nil", name)
			}

			if isMobSpecName(name) {
				// Mob specs are dispatched with a non-nil me.
				assertNotPanic(t, func() {
					fn(w, player, mob, "look", "")
				})
				// Autonomous AI tick: ch is nil, cmd is empty.
				assertNotPanic(t, func() {
					fn(w, nil, mob, "", "")
				})
			}

			if isObjSpecName(name) || isRoomSpecName(name) {
				// Object and room specs are dispatched with me == nil.
				assertNotPanic(t, func() {
					fn(w, player, nil, "look", "")
				})
			}
		})
	}
}

func TestSpecCouchActPreservesCLineBreakBytes(t *testing.T) {
	// C's act() string ends in LFCR before perform_act adds CRLF
	// (src/spec_procs2.c:302-305).
	w, err := NewWorld(&parser.World{
		Rooms: []parser.Room{
			{VNum: 1001, Name: "Pillow Room", Zone: 1},
			{VNum: mimicRoomVnum, Name: "Mimic Home", Zone: 1},
		},
		Objs: []parser.Obj{{VNum: 3002, Keywords: "couch", ShortDesc: "a worn couch"}},
	})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(w.StopAITicker)
	actor := NewPlayer(1, "Couchlook", 1001)
	observer := NewPlayer(2, "Couchwatch", 1001)
	if err := w.AddPlayer(actor); err != nil {
		t.Fatalf("AddPlayer actor: %v", err)
	}
	if err := w.AddPlayer(observer); err != nil {
		t.Fatalf("AddPlayer observer: %v", err)
	}
	couch, err := w.SpawnObject(3002, 1001)
	if err != nil {
		t.Fatalf("SpawnObject couch: %v", err)
	}
	w.AddItemToRoom(couch, 1001)
	proc := newSpecProcTestMob(t, w, 1001, 10)
	mimic := newSpecProcTestMob(t, w, mimicRoomVnum, 10)
	messages := make(map[string]string)
	w.MessageSink = func(name string, msg []byte) { messages[name] += string(msg) }

	if !specCouch(w, actor, proc, "look", "couch") {
		t.Fatal("specCouch did not handle the couch")
	}
	const roomBytes = "Starved and needing food to make more pillows, the mimic attacks!\n\r\r\n"
	if got := messages[observer.Name]; !strings.HasPrefix(got, roomBytes) {
		t.Fatalf("observer output bytes = %q, want prefix %q", got, roomBytes)
	}
	const actorBytes = "Starved and needing food to make more pillows, the mimic attacks you!\n\r\n\r"
	if got := messages[actor.Name]; !strings.HasPrefix(got, actorBytes) {
		t.Fatalf("actor output bytes = %q, want prefix %q", got, actorBytes)
	}
	if got := mimic.GetRoomVNum(); got != actor.GetRoomVNum() {
		t.Fatalf("mimic room = %d, want actor room %d", got, actor.GetRoomVNum())
	}
}

func TestSpecItohActPreservesCLineBreakBytesAndAudience(t *testing.T) {
	// The itoh special's room acts begin and end with CRLFs, then act() adds
	// another CRLF (src/spec_procs3.c:583-605).
	w, err := NewWorld(&parser.World{Rooms: []parser.Room{
		{VNum: 1001, Name: "Origin", Zone: 1},
		{VNum: 19875, Name: "Destination", Zone: 1},
	}})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(w.StopAITicker)
	actor := NewPlayer(1, "Itohactor", 1001)
	actor.SetStat("INT", 11)
	actor.SetStat("WIS", 11)
	awake := NewPlayer(2, "Itohawake", 1001)
	sleeper := NewPlayer(3, "Itohsleeper", 1001)
	sleeper.SetPosition(combat.PosSleeping)
	writer := NewPlayer(4, "Itohwriter", 1001)
	writer.SetPlrFlag(PlrWriting, true)
	destination := NewPlayer(5, "Itohdestination", 19875)
	for _, player := range []*Player{actor, awake, sleeper, writer, destination} {
		if err := w.AddPlayer(player); err != nil {
			t.Fatalf("AddPlayer %s: %v", player.Name, err)
		}
	}
	actor.CopyBaseAttributes()
	messages := make(map[string]string)
	w.MessageSink = func(name string, msg []byte) { messages[name] += string(msg) }

	if !specItoh(w, actor, nil, "say", "itoh") {
		t.Fatal("specItoh did not handle its command")
	}
	// C calls do_look after the arrival act (src/spec_procs3.c:606), so a
	// standing arrival also receives the destination room look.
	wantActorPrefix := "You say 'itoh'\r\n\r\nWith a blinding flash of light and a crack of thunder, you are teleported...\r\n"
	if got := messages[actor.Name]; !strings.HasPrefix(got, wantActorPrefix) || !strings.Contains(got, "Destination") {
		t.Fatalf("actor bytes = %q, want teleport line plus destination look", got)
	}
	const wantDisappear = "Itohactor says, 'itoh'\r\n\r\nWith a blinding flash of light and a crack of thunder, Itohactor disappears!\r\n\r\n\r\n"
	if got := messages[awake.Name]; got != wantDisappear {
		t.Fatalf("origin observer bytes = %q, want %q", got, wantDisappear)
	}
	for _, name := range []string{sleeper.Name, writer.Name} {
		if got := messages[name]; got != "" {
			t.Errorf("%s received the room act: %q", name, got)
		}
	}
	const wantAppear = "\r\nWith a blinding flash of light and a crack of thunder, Itohactor appears!\r\n\r\n\r\n"
	if got := messages[destination.Name]; got != wantAppear {
		t.Fatalf("destination observer bytes = %q, want %q", got, wantAppear)
	}
}

// TestSpecGuild_Golden verifies guildmaster practice behavior.
func TestSpecGuild_Golden(t *testing.T) {
	w, player, lastMsg := newSpecProcTestWorld(t)

	// A thief who can learn backstab (skill 131, thief min level 1).
	player.Class = ClassThief
	player.SetLevel(5)
	player.SetPractices(5)
	player.Stats.Int = 13 // int_app[13].learn = 25 → full gain (thief MAXGAIN = 25)
	player.CopyBaseAttributes()

	mob := newSpecProcTestMob(t, w, 1001, 10)

	// Non-practice commands pass through (spec_procs.c:208).
	if specGuild(w, player, mob, "look", "") {
		t.Error("specGuild should return false for non-practice commands")
	}

	// No-arg → list_skills catalog.
	specGuild(w, player, mob, "practice", "")
	if msg := lastMsg(); !strings.Contains(msg, "You know of the following skills:") {
		t.Errorf("expected catalog listing, got %q", msg)
	}

	// A skill the class cannot learn → "You do not know of that <splskl>."
	specGuild(w, player, mob, "practice", "fireball") // a mage spell
	if msg := lastMsg(); !strings.Contains(msg, "You do not know of that skill.") {
		t.Errorf("expected unknown-skill message, got %q", msg)
	}

	// Practicing a learnable skill: message, one practice consumed, skill gains
	// MIN(MAXGAIN, MAX(MINGAIN, int_app[INT].learn)) = MIN(25, 25) from 0 → 25.
	specGuild(w, player, mob, "practice", "backstab")
	if msg := lastMsg(); !strings.Contains(msg, "You practice for a while...") {
		t.Errorf("expected practice message, got %q", msg)
	}
	if player.GetPractices() != 4 {
		t.Errorf("practices = %d, want 4 (one consumed)", player.GetPractices())
	}
	if got := player.GetSkill("backstab"); got != 25 {
		t.Errorf("backstab %% = %d, want 25", got)
	}
}

func TestSpecGuildPracticeListUsesDescriptorPagerCallback(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)
	player.Class = ClassPsionic
	player.SetLevel(LVL_IMMORT)
	mob := newSpecProcTestMob(t, w, player.GetRoomVNum(), 10)
	var paged string
	result := DispatchCharacterSpecial("guild", w, CharacterSpecialContext{
		Actor: player,
		PageOutput: func(text string) {
			paged = text
		},
	}, mob, "practice", "")
	if result != SpecialHandled {
		t.Fatalf("guild practice special result = %v, want handled", result)
	}
	if want := RenderSkillList(player); paged != want {
		t.Fatalf("paged catalog bytes differed from RenderSkillList: len=%d want=%d", len(paged), len(want))
	}
}

// TestSpecGuild_Gates covers the remaining player-visible guild branches from
// src/spec_procs.c:208-249: no practices, already learned, and learning to the
// class cap. The unknown-skill and non-practice gates are covered above in the
// same source call path.
func TestSpecGuild_Gates(t *testing.T) {
	w, player, lastMsg := newSpecProcTestWorld(t)
	player.Class = ClassThief
	player.SetLevel(5)
	player.Stats.Int = 13
	player.CopyBaseAttributes()
	mob := newSpecProcTestMob(t, w, 1001, 10)
	_ = lastMsg() // discard the mob's spawn announcement

	player.SetPractices(0)
	if !specGuild(w, player, mob, "practice", "backstab") {
		t.Fatal("zero-practice branch should be handled")
	}
	if got := lastMsg(); got != "You do not seem to be able to practice now.\r\n" {
		t.Errorf("zero-practice message = %q", got)
	}

	player.SetPractices(1)
	player.SetSkill("backstab", pracLearned(ClassThief))
	if !specGuild(w, player, mob, "practice", "backstab") {
		t.Fatal("already-learned branch should be handled")
	}
	if got := lastMsg(); got != "You are already learned in that area.\r\n" {
		t.Errorf("already-learned message = %q", got)
	}
	if player.GetPractices() != 1 {
		t.Errorf("already-learned practices = %d, want 1", player.GetPractices())
	}

	player.SetSkill("backstab", pracLearned(ClassThief)-10)
	if !specGuild(w, player, mob, "practice", "backstab") {
		t.Fatal("learn-to-cap branch should be handled")
	}
	if got := lastMsg(); got != "You practice for a while...\r\nYou are now learned in that area.\r\n" {
		t.Errorf("learn-to-cap message = %q", got)
	}
	if player.GetPractices() != 0 {
		t.Errorf("learn-to-cap practices = %d, want 0", player.GetPractices())
	}
	if player.GetSkill("backstab") != pracLearned(ClassThief) {
		t.Errorf("backstab = %d, want learned cap %d", player.GetSkill("backstab"), pracLearned(ClassThief))
	}
}

// TestSpecDump_Golden verifies C-fidelity dump value awards.
func TestSpecDump_Golden(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)

	sword := NewObjectInstance(w.objs[3001], -1)
	if err := w.MoveObjectToPlayerInventory(sword, player); err != nil {
		t.Fatalf("MoveObjectToPlayerInventory failed: %v", err)
	}

	if got := specDump(w, player, nil, "look", ""); got {
		t.Error("specDump should return false for non-drop commands")
	}

	startGold := player.GetGold()
	if got := specDump(w, player, nil, "drop", "sword"); !got {
		t.Fatal("specDump should handle drop command")
	}
	if player.GetGold() != startGold+10 {
		t.Errorf("level 5 dump of 100-cost sword awarded %d gold, want %d", player.GetGold()-startGold, 10)
	}

	// Non-matching drop consumes the command but awards nothing.
	startGold = player.GetGold()
	if got := specDump(w, player, nil, "drop", "nonexistent"); !got {
		t.Error("specDump should consume drop command even with no match")
	}
	if player.GetGold() != startGold {
		t.Errorf("non-matching drop awarded %d gold, want 0", player.GetGold()-startGold)
	}

	// Low-level player receives EXP instead of gold.
	lowLevel := NewPlayer(2, "Newbie", 1001)
	lowLevel.SetLevel(2)
	lowLevel.SkillManager = engine.NewSkillManager()
	lowLevel.Inventory = NewInventory()
	lowLevel.Inventory.SetCapacity(10, 0, 10, 1)
	if err := w.AddPlayer(lowLevel); err != nil {
		t.Fatalf("AddPlayer failed: %v", err)
	}
	cheap := NewObjectInstance(w.objs[3001], -1)
	if err := w.MoveObjectToPlayerInventory(cheap, lowLevel); err != nil {
		t.Fatalf("MoveObjectToPlayerInventory failed: %v", err)
	}
	startExp := lowLevel.GetExp()
	if got := specDump(w, lowLevel, nil, "drop", "sword"); !got {
		t.Error("specDump should handle drop for low-level player")
	}
	if lowLevel.GetExp() != startExp+10 {
		t.Errorf("level 2 dump awarded %d exp, want %d", lowLevel.GetExp()-startExp, 10)
	}
}

// TestSpecSnake_Golden verifies guard conditions for the snake poison bite.
func TestSpecSnake_Golden(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)
	mob := newSpecProcTestMob(t, w, 1001, 10)
	victim := newSpecProcTestMob(t, w, 1001, 10)

	if got := specSnake(w, player, mob, "look", ""); got {
		t.Error("specSnake should return false for non-empty cmd")
	}

	mob.SetPosition(combat.PosStanding)
	if got := specSnake(w, nil, mob, "", ""); got {
		t.Error("specSnake should return false when not fighting")
	}

	mob.SetPosition(combat.PosFighting)
	mob.SetTarget(victim)
	assertNotPanic(t, func() {
		_ = specSnake(w, nil, mob, "", "")
	})
}

// TestSpecThief_Golden verifies thief guard conditions and steal path.
func TestSpecThief_Golden(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)
	mob := newSpecProcTestMob(t, w, 1001, 10)

	if got := specThief(w, player, mob, "look", ""); got {
		t.Error("specThief should return false for non-empty cmd")
	}

	mob.SetPosition(combat.PosStanding)
	player.SetLevel(LVL_IMMORT)
	if got := specThief(w, nil, mob, "", ""); got {
		t.Error("specThief should return false when all players are LVL_IMMORT+")
	}

	player.SetLevel(10)
	player.SetPosition(combat.PosSleeping)
	player.Gold = 1000
	startGold := player.GetGold()
	// Sleeping victims are stealable; specThief returns true if it attempts a steal.
	if got := specThief(w, nil, mob, "", ""); got {
		if player.GetGold() >= startGold {
			t.Error("specThief should steal gold from a sleeping victim")
		}
	}

	player.SetPosition(combat.PosStanding)
	player.Gold = 1000
	assertNotPanic(t, func() {
		_ = specThief(w, nil, mob, "", "")
	})
}

// TestSpecThief_StateAndAudience proves the C thief's draw ranges, gold
// transfer, and act() recipient split. C's outer number(0,4) gate must be
// followed by npc_steal's awake-victim number(0,level) or sleeping-victim
// number(1,10) branch (spec_procs.c:300-327,389-406).
func TestSpecThief_StateAndAudience(t *testing.T) {
	t.Run("sleeping victim transfers gold to thief", func(t *testing.T) {
		w, player, _ := newSpecProcTestWorld(t)
		mob := newSpecProcTestMob(t, w, 1001, 10)
		player.SetLevel(10)
		player.SetPosition(combat.PosSleeping)
		player.SetGold(1000)
		mob.SetGold(100)

		var seed uint32
		var wantPercent int
		for seed = 1; seed < 10000; seed++ {
			dprng.ResetStream(seed)
			if dprng.Number(0, 4) != 0 {
				continue
			}
			wantPercent = dprng.Number(1, 10)
			if wantPercent > 0 {
				break
			}
		}
		if seed == 10000 {
			t.Fatal("failed to find deterministic thief steal seed")
		}

		dprng.ResetStream(seed)
		if !specThief(w, nil, mob, "", "") {
			t.Fatal("specThief should handle the successful outer gate")
		}
		wantGold := 1000 * wantPercent / 100
		if got := player.GetGold(); got != 1000-wantGold {
			t.Errorf("victim gold = %d, want %d", got, 1000-wantGold)
		}
		if got := mob.GetGold(); got != 100+wantGold {
			t.Errorf("thief gold = %d, want %d", got, 100+wantGold)
		}
	})

	t.Run("awake victim uses C audiences and pronouns", func(t *testing.T) {
		w, player, _ := newSpecProcTestWorld(t)
		mob := newSpecProcTestMob(t, w, 1001, 10)
		observer := NewPlayer(2, "Observer", 1001)
		observer.SetLevel(60)
		if err := w.AddPlayer(observer); err != nil {
			t.Fatalf("AddPlayer observer: %v", err)
		}
		player.SetLevel(10)
		player.SetPosition(combat.PosStanding)
		{
			p := *mob.Proto()
			p.Sex = 0 // C SEX_NEUTRAL renders its in this fixture.
			mob.SetProto(&p)
		}

		var msgs syncMap
		w.MessageSink = func(name string, msg []byte) { msgs.Store(name, string(msg)) }

		var seed uint32
		for seed = 1; seed < 10000; seed++ {
			dprng.ResetStream(seed)
			if dprng.Number(0, 4) == 0 && dprng.Number(0, mob.GetLevel()) == 0 {
				break
			}
		}
		if seed == 10000 {
			t.Fatal("failed to find deterministic thief detection seed")
		}

		dprng.ResetStream(seed)
		if !specThief(w, nil, mob, "", "") {
			t.Fatal("specThief should handle the successful outer gate")
		}
		if got := msgs.Load(player.Name); got != "You discover that a test mob has its hands in your wallet.\r\n" {
			t.Errorf("victim message = %q", got)
		}
		if got := msgs.Load(observer.Name); got != "A test mob tries to steal gold from Tester.\r\n" {
			t.Errorf("bystander message = %q", got)
		}
	})
}

// TestSpecMagicUser_Golden verifies magic user guard conditions and cast path.
func TestSpecMagicUser_Golden(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)
	mob := newSpecProcTestMob(t, w, 1001, 10)

	if got := specMagicUser(w, player, mob, "look", ""); got {
		t.Error("specMagicUser should return false for non-empty cmd")
	}

	mob.SetPosition(combat.PosStanding)
	if got := specMagicUser(w, nil, mob, "", ""); got {
		t.Error("specMagicUser should return false when not fighting")
	}

	mob.SetPosition(combat.PosFighting)
	mob.SetFightingBody(player)
	player.SetFightingBody(mob)
	if got := specMagicUser(w, nil, mob, "", ""); !got {
		t.Error("specMagicUser should return true when fighting with a target")
	}
}

// magicUserSeed returns a seed whose first draw is the room-opponent probe and
// whose second draw selects targetRoll.  The helper mirrors the two C draws
// before SPECIAL(magic_user)'s switch so focused proofs do not depend on a
// guessed seed.
func magicUserSeed(t *testing.T, level, targetRoll int) uint32 {
	t.Helper()
	base := level / 2
	for seed := uint32(1); seed < 10000; seed++ {
		dprng.ResetStream(seed)
		_ = dprng.Number(0, 4)
		if dprng.Number(0, base) == targetRoll-base {
			return seed
		}
	}
	t.Fatalf("failed to find magic_user seed for level %d roll %d", level, targetRoll)
	return 0
}

// TestSpecMagicUser_SelfTargetAndDispelGate proves the two branches whose
// target/conditional behavior was previously divergent from C: invulnerability
// lands on the caster, and neutral targets do not receive unconditional dispel.
func TestSpecMagicUser_SelfTargetAndDispelGate(t *testing.T) {
	t.Run("invulnerability targets the mob", func(t *testing.T) {
		w, player, _ := newSpecProcTestWorld(t)
		mob := newSpecProcTestMob(t, w, 1001, 34)
		mob.Intel, mob.Wis = 10, 10
		mob.CopyBaseAttributes()
		mob.SetPosition(combat.PosFighting)
		mob.SetFightingBody(player)
		player.SetFightingBody(mob)

		seed := magicUserSeed(t, 34, 34)
		dprng.ResetStream(seed)
		if !specMagicUser(w, nil, mob, "", "") {
			t.Fatal("specMagicUser should handle the forced invulnerability branch")
		}
		if !mob.HasAffect(affInvuln) {
			t.Error("invulnerability should affect the magic-user mob")
		}
		if player.HasSpellAffect(spells.SpellInvulnerability) {
			t.Error("invulnerability should not target the fighting player")
		}
	})

	t.Run("neutral target blocks dispel", func(t *testing.T) {
		w, player, lastMsg := newSpecProcTestWorld(t)
		mob := newSpecProcTestMob(t, w, 1001, 24)
		mob.Intel, mob.Wis = 10, 10
		mob.CopyBaseAttributes()
		mob.SetPosition(combat.PosFighting)
		mob.SetFightingBody(player)
		player.SetFightingBody(mob)
		player.SetAlignment(0)
		_ = lastMsg() // discard setup output before the direct special call

		seed := magicUserSeed(t, 24, 12)
		dprng.ResetStream(seed)
		if !specMagicUser(w, nil, mob, "", "") {
			t.Fatal("specMagicUser should handle the forced dispel switch arm")
		}
		if got := lastMsg(); got != "" {
			t.Errorf("neutral target should not receive a dispel cast, got %q", got)
		}
	})
}

// TestSpecMagicUser_OutsideGate proves C's OUTSIDE guard for the high-level
// flamestrike/meteor-swarm arms while keeping the spell draw identical.
func TestSpecMagicUser_OutsideGate(t *testing.T) {
	w, player, lastMsg := newSpecProcTestWorld(t)
	mob := newSpecProcTestMob(t, w, 1001, 38)
	mob.Intel, mob.Wis = 10, 10
	mob.CopyBaseAttributes()
	mob.SetPosition(combat.PosFighting)
	mob.SetFightingBody(player)
	player.SetFightingBody(mob)

	room := w.GetRoomInWorld(1001)
	room.Flags = []string{"8"}
	room.Sector = SECT_INSIDE
	_ = lastMsg() // discard spawn output before the direct special call
	seed := magicUserSeed(t, 38, 37)
	dprng.ResetStream(seed)
	if !specMagicUser(w, nil, mob, "", "") {
		t.Fatal("specMagicUser should handle the forced meteor-swarm switch arm")
	}
	if got := lastMsg(); got != "" {
		t.Errorf("indoor room should suppress the outdoor spell, got %q", got)
	}

	room.Flags = nil
	dprng.ResetStream(seed)
	// C's SPELL_METEOR_SWARM has min_position = POS_STANDING (src/spell_parser.c:1537),
	// so even outdoors cast_spell() rejects it while GET_POS(ch) == POS_FIGHTING
	// (src/spell_parser.c:851-872) without emitting SaySpell or drawing RNG (s00089).
	if !specMagicUser(w, nil, mob, "", "") {
		t.Fatal("specMagicUser should handle the outdoor meteor-swarm switch arm")
	}
	if got := lastMsg(); got != "" {
		t.Errorf("fighting mob must be refused by cast_spell min_position=POS_STANDING for meteor swarm, got %q", got)
	}
}

// TestCastMobSpellGatesMatchC verifies C's cast_spell() gates in exact order
// (src/spell_parser.c:832-901): min_position, AFF_CHARM vs master,
// TAR_SELF_ONLY, TAR_NOT_SELF, and MAG_GROUPS, each returning false with zero
// RNG draws (gate divergence s00089).
func TestCastMobSpellGatesMatchC(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)
	mob := newSpecProcTestMob(t, w, 1001, 37)
	mob.Intel, mob.Wis = 18, 18
	mob.CopyBaseAttributes()

	// 1. min_position: SPELL_FLAMESTRIKE requires POS_STANDING (spell_parser.c:1377).
	mob.SetPosition(combat.PosFighting)
	if castMobSpell(w, mob, player, spells.SpellFlamestrike) {
		t.Fatal("expected castMobSpell to refuse SPELL_FLAMESTRIKE while PosFighting")
	}

	// 2. AFF_CHARM && ch->master == tch (spell_parser.c:873-877).
	mob.SetPosition(combat.PosStanding)
	mob.SetAffected(affCharm)
	AddFollowerMob(w, mob, player)
	if castMobSpell(w, mob, player, spells.SpellMagicMissile) {
		t.Fatal("expected castMobSpell to refuse casting on master while AFF_CHARM")
	}
	mob.RemoveAffected(affCharm)

	// 3. TAR_SELF_ONLY with non-self target (spell_parser.c:878-885).
	if castMobSpell(w, mob, player, spells.SpellProtFromEvil) {
		t.Fatal("expected castMobSpell to refuse TAR_SELF_ONLY spell on another target")
	}

	// 4. TAR_NOT_SELF with self target (spell_parser.c:886-893).
	if castMobSpell(w, mob, mob, spells.SpellFlamestrike) {
		t.Fatal("expected castMobSpell to refuse TAR_NOT_SELF spell on self")
	}

	// 5. MAG_GROUPS without AFF_GROUP (spell_parser.c:894-901).
	if castMobSpell(w, mob, mob, spells.SpellGroupHeal) {
		t.Fatal("expected castMobSpell to refuse MAG_GROUPS spell without AFF_GROUP")
	}
}

// TestSpecFighter_Golden verifies fighter guard conditions.
func TestSpecFighter_Golden(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)
	mob := newSpecProcTestMob(t, w, 1001, 10)

	if got := specFighter(w, player, mob, "look", ""); got {
		t.Error("specFighter should return false for non-empty cmd")
	}

	mob.SetPosition(combat.PosStanding)
	if got := specFighter(w, nil, mob, "", ""); got {
		t.Error("specFighter should return false when not fighting")
	}

	mob.SetPosition(combat.PosFighting)
	if got := specFighter(w, nil, mob, "", ""); got {
		t.Error("specFighter should return false without a FIGHTING target")
	}
	mob.SetFightingBody(player)
	player.SetFightingBody(mob)
	mob.SetMobWait(1)
	if got := specFighter(w, nil, mob, "", ""); got {
		t.Error("specFighter should return false while GET_MOB_WAIT is set")
	}
	mob.SetMobWait(0)
	mob.TakeDamage(mob.GetHP() + 1)
	if got := specFighter(w, nil, mob, "", ""); got {
		t.Error("specFighter should return false below zero HP")
	}
	assertNotPanic(t, func() {
		mob.Heal(51)
		mob.SetPosition(combat.PosFighting)
		_ = specFighter(w, nil, mob, "", "")
	})
}

// TestSpecFighter_NativeSkills proves the four subcommand paths that the C
// special dispatches with subcmd=1: headbutt, bash, parry, and berserk.

// TestSpecCleric_Golden verifies cleric guard conditions and cast path.
func TestSpecCleric_Golden(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)
	mob := newSpecProcTestMob(t, w, 1001, 10)

	if got := specCleric(w, player, mob, "look", ""); got {
		t.Error("specCleric should return false for non-empty cmd")
	}

	mob.SetPosition(combat.PosStanding)
	if got := specCleric(w, nil, mob, "", ""); got {
		t.Error("specCleric should return false when not fighting")
	}

	mob.SetPosition(combat.PosFighting)
	mob.SetFightingBody(player)
	player.SetFightingBody(mob)
	assertNotPanic(t, func() {
		_ = specCleric(w, nil, mob, "", "")
	})
}

// TestSpecCityguard_Golden verifies cityguard patrol and intervention logic.
func TestSpecCityguard_Golden(t *testing.T) {
	w, player, lastMsg := newSpecProcTestWorld(t)
	guard := newSpecProcTestMob(t, w, 1001, 10)
	engine := &cityguardTestCombatEngine{}
	w.SetCombatEngine(engine)

	if got := specCityguard(w, player, guard, "look", ""); got {
		t.Error("specCityguard should return false for non-empty cmd")
	}

	guard.SetPosition(combat.PosStanding)
	if got := specCityguard(w, nil, guard, "", ""); got {
		t.Error("specCityguard should return false with no outlaws or crime")
	}

	player.SetPlrFlag(PlrOutlaw, true)
	_ = lastMsg()
	specCityguard(w, nil, guard, "", "")
	if len(engine.initialAttacks) != 1 {
		t.Error("specCityguard should hit an outlaw through the engine")
	}
	if msg := lastMsg(); !strings.Contains(msg, "OUTLAWS") {
		t.Errorf("expected outlaw warning message, got %q", msg)
	}
	player.SetPlrFlag(PlrOutlaw, false)

	evildoer := NewPlayer(3, "Evildoer", 1001)
	evildoer.SetLevel(5)
	evildoer.SetAlignment(-500)
	if err := w.AddPlayer(evildoer); err != nil {
		t.Fatalf("AddPlayer failed: %v", err)
	}
	victim := newSpecProcTestMob(t, w, 1001, 5)
	{
		p := *victim.Proto()
		p.Alignment = 100
		victim.SetProto(&p)
	}
	evildoer.SetFightingBody(victim)
	victim.SetFightingBody(evildoer)
	_ = lastMsg()
	specCityguard(w, nil, guard, "", "")
	if len(engine.initialAttacks) != 2 {
		t.Error("specCityguard should hit an evil attacker through the engine")
	}
	if msg := lastMsg(); !strings.Contains(msg, "You just pissed me off") {
		t.Errorf("expected protect message, got %q", msg)
	}
}

// TestSpecDragonBreath_Golden verifies dragon breath guard conditions.
func TestSpecDragonBreath_Golden(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)
	mob := newSpecProcTestMob(t, w, 1001, 10)
	victim := newSpecProcTestMob(t, w, 1001, 10)

	if got := specDragonBreath(w, player, mob, "look", ""); got {
		t.Error("specDragonBreath should return false for non-empty cmd")
	}

	mob.SetPosition(combat.PosStanding)
	player.SetPlrFlag(PrfNohassle, true)
	if got := specDragonBreath(w, nil, mob, "", ""); got {
		t.Error("specDragonBreath should return false with no eligible room victim")
	}

	mob.SetPosition(combat.PosFighting)
	mob.SetTarget(victim)
	assertNotPanic(t, func() {
		_ = specDragonBreath(w, nil, mob, "", "")
	})
}

// TestSpecJanitor_Golden verifies janitor cleanup behavior.
func TestSpecJanitor_Golden(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)
	mob := newSpecProcTestMob(t, w, 1001, 10)

	if got := specJanitor(w, player, mob, "look", ""); got {
		t.Error("specJanitor should return false for non-empty cmd")
	}

	mob.SetPosition(combat.PosStanding)
	if got := specJanitor(w, nil, mob, "", ""); got {
		t.Error("specJanitor should return false in an empty room")
	}

	trash := NewObjectInstance(w.objs[3001], 1001)
	w.AddItemToRoom(trash, 1001)
	assertNotPanic(t, func() {
		_ = specJanitor(w, nil, mob, "", "")
	})
}

// TestSpecDumpPerformDrop verifies that specDump actually drops the item,
// removes it from inventory, and awards gold for the dumped value (DP-944).
func TestSpecDumpPerformDrop(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)

	sword := NewObjectInstance(w.objs[3001], -1)
	if err := w.MoveObjectToPlayerInventory(sword, player); err != nil {
		t.Fatalf("MoveObjectToPlayerInventory failed: %v", err)
	}

	startGold := player.GetGold()
	if got := specDump(w, player, nil, "drop", "sword"); !got {
		t.Fatal("specDump should handle drop command")
	}

	if _, ok := player.Inventory.FindItem("sword"); ok {
		t.Error("dropped sword should no longer be in inventory")
	}

	// Cost 100 → value clamp(100/10, 1, 10) = 10 gold for a level 5 player.
	if player.GetGold() <= startGold {
		t.Errorf("player should receive gold award, got %d want > %d", player.GetGold(), startGold)
	}

	// Room should be cleaned after awarding.
	items := w.GetItemsInRoom(1001)
	for _, item := range items {
		if item == sword {
			t.Error("dropped sword should have been cleaned from room")
		}
	}
}

// TestSpecDumpNonDropPassThrough verifies that specDump returns false for
// commands other than drop, allowing normal command processing.
func TestSpecDumpNonDropPassThrough(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)

	if got := specDump(w, player, nil, "look", ""); got {
		t.Error("specDump should return false for non-drop commands")
	}
}

// TestSpecHorn_UseHornDoesNotPanic verifies the object-aware horn dispatch
// receives the concrete held object and emits the exact actor bytes.
func TestSpecHorn_UseHornDoesNotPanic(t *testing.T) {
	w, player, lastMsg := newSpecProcTestWorld(t)
	horn := NewObjectInstance(&parser.Obj{
		VNum:      14415,
		Keywords:  "silver horn",
		ShortDesc: "a silver horn",
		WearFlags: [4]int{16385},
	}, -1)
	if err := player.Inventory.AddItem(horn); err != nil {
		t.Fatalf("add horn to inventory: %v", err)
	}
	if err := player.Equipment.Equip(horn, player.Inventory); err != nil {
		t.Fatalf("hold horn: %v", err)
	}

	if got := specHornObject(w, player, horn, "use", "horn"); !got {
		t.Fatal("specHorn should handle 'use horn'")
	}

	output := lastMsg()
	want := "You inhale deeply then blow hard!\r\nA blaring note resounds through the air.\r\n"
	if output != want {
		t.Errorf("actor output = %q, want %q", output, want)
	}
}

// TestSpecDump_ExpGoldLocked exercises the specDump award path from multiple
// goroutines. Each goroutine uses its own player in a distinct room so that
// only the ch.Exp/ch.Gold writes are exercised concurrently. Under the race
// detector this verifies those writes are protected by ch.mu (DP-QA#2).
func TestSpecDump_ExpGoldLocked(t *testing.T) {
	parsed := &parser.World{
		Objs: []parser.Obj{
			{
				VNum:      3001,
				Keywords:  "sword steel",
				ShortDesc: "a steel sword",
				LongDesc:  "A steel sword lies here.",
				Cost:      100,
			},
		},
	}
	for i := 0; i < 10; i++ {
		vnum := 1000 + i
		parsed.Rooms = append(parsed.Rooms, parser.Room{VNum: vnum, Name: "Dump Room", Zone: 1})
	}

	w, err := NewWorld(parsed)
	if err != nil {
		t.Fatalf("NewWorld failed: %v", err)
	}
	t.Cleanup(func() { w.StopAITicker() })
	wireLiveNPCDispatchForTest(w)

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			roomVNum := 1000 + idx
			player := NewPlayer(idx, fmt.Sprintf("Tester%d", idx), roomVNum)
			player.SetLevel(5)
			if err := w.AddPlayer(player); err != nil {
				t.Errorf("AddPlayer failed: %v", err)
				return
			}
			sword := NewObjectInstance(w.objs[3001], -1)
			if err := w.MoveObjectToPlayerInventory(sword, player); err != nil {
				t.Errorf("MoveObjectToPlayerInventory failed: %v", err)
				return
			}
			if !specDump(w, player, nil, "drop", "sword") {
				t.Errorf("specDump should handle drop command")
			}
		}(i)
	}
	wg.Wait()
}

// TestActMessageAudienceRouting verifies actMessage sends the correct message
// to actor, victim, and bystanders (DP-945 helper regression).
func TestActMessageAudienceRouting(t *testing.T) {
	parsed := &parser.World{
		Rooms: []parser.Room{{VNum: 1001, Name: "Theater", Zone: 1}},
	}
	w, err := NewWorld(parsed)
	if err != nil {
		t.Fatalf("NewWorld failed: %v", err)
	}
	t.Cleanup(func() { w.StopAITicker() })
	wireLiveNPCDispatchForTest(w)

	actor := NewPlayer(1, "Actor", 1001)
	victim := NewPlayer(2, "Victim", 1001)
	bystander := NewPlayer(3, "Bystander", 1001)
	for _, p := range []*Player{actor, victim, bystander} {
		if err := w.AddPlayer(p); err != nil {
			t.Fatalf("AddPlayer failed: %v", err)
		}
	}

	var msgs syncMap
	w.MessageSink = func(name string, msg []byte) { msgs.Store(name, string(msg)) }

	w.actMessage(
		1001, actor, victim,
		"You poke yourself.",
		"Actor pokes you!",
		"Actor pokes Victim.",
	)

	if got := msgs.Load("Actor"); !strings.Contains(got, "You poke yourself.") {
		t.Errorf("actor message = %q, want containing 'You poke yourself.'", got)
	}
	if got := msgs.Load("Victim"); !strings.Contains(got, "Actor pokes you!") {
		t.Errorf("victim message = %q, want containing 'Actor pokes you!'", got)
	}
	if got := msgs.Load("Bystander"); !strings.Contains(got, "Actor pokes Victim.") {
		t.Errorf("bystander message = %q, want containing 'Actor pokes Victim.'", got)
	}
}

// syncMap is a tiny test helper for collecting per-player messages.
type syncMap struct {
	m map[string]string
}

func (s *syncMap) Store(key, value string) {
	if s.m == nil {
		s.m = make(map[string]string)
	}
	s.m[key] += value
}

func (s *syncMap) Load(key string) string {
	if s.m == nil {
		return ""
	}
	return s.m[key]
}

// TestSpecTakeToJail_NilChNoPanic reproduces a production crash: specTakeToJail
// runs only autonomously (cmd == ""), where ch is always nil, but it sent the
// jail taunt to ch — panicking in sendToChar the moment it actually jailed a
// player. Loop enough that the 1-in-7 jail roll fires with a player present.
func TestSpecTakeToJail_NilChNoPanic(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)
	player.SetLevel(5) // < 50, so eligible to be jailed
	mob := newSpecProcTestMob(t, w, 1001, 10)

	assertNotPanic(t, func() {
		for i := 0; i < 300; i++ {
			player.SetRoom(1001) // reset in case a prior iteration jailed them
			specTakeToJail(w, nil, mob, "", "")
		}
	})
}

type specParryCombatEngine struct {
	markedName   string
	markedAction string
}

func (e *specParryCombatEngine) StartCombat(combat.Combatant, combat.Combatant) error {
	return nil
}

func (e *specParryCombatEngine) IsFighting(combat.Combatant) bool { return true }

func (e *specParryCombatEngine) GetCombatTarget(combat.Combatant) (combat.Combatant, bool) {
	return nil, false
}

func (e *specParryCombatEngine) MarkParried(body combat.Combatant, action string) {
	e.markedName = body.GetName()
	e.markedAction = action
}

func fighterSeed(t *testing.T, firstFrom, firstTo, secondFrom, secondTo int, success bool) uint32 {
	t.Helper()
	for seed := uint32(1); seed < 10000; seed++ {
		rng := dprng.New(seed)
		first := rng.Number(firstFrom, firstTo)
		second := rng.Number(secondFrom, secondTo)
		if (first <= second) == success {
			return seed
		}
	}
	t.Fatal("could not find a deterministic fighter seed")
	return 0
}

// TestSpecFighter_NativeSkills proves the four subcommand paths that the C
// special dispatches with subcmd=1: headbutt, bash, parry, and berserk.
func TestSpecFighter_NativeSkills(t *testing.T) {
	w, player, lastMsg := newSpecProcTestWorld(t)
	mob := newSpecProcTestMob(t, w, 1001, 10)
	mob.SetPosition(combat.PosFighting)
	mob.SetFightingBody(player)
	player.SetFightingBody(mob)
	player.SetPosition(combat.PosFighting)
	player.SetHP(100)

	// do_headbutt: a successful subcmd roll applies the mob's level to the
	// victim, takes the level/4 recoil, and sits the awake victim down.
	seed := fighterSeed(t, 1, 121, 50, 100, true)
	dprng.ResetStream(seed)
	startMobHP, startPlayerHP := mob.GetHP(), player.GetHP()
	callLiveMobSkill(w, mob, "headbutt", player)
	if got := mob.GetMobWait(); got != 0 {
		t.Errorf("headbutt changed GET_MOB_WAIT to %d", got)
	}
	if got, want := mob.GetHP(), startMobHP-mob.GetLevel()/4; got != want {
		t.Errorf("headbutt recoil HP = %d, want %d", got, want)
	}
	if got, want := player.GetHP(), startPlayerHP-mob.GetLevel(); got != want {
		t.Errorf("headbutt victim HP = %d, want %d", got, want)
	}
	if player.GetPosition() != combat.PosSitting {
		t.Errorf("headbutt victim position = %d, want sitting", player.GetPosition())
	}

	// do_bash: subcmd probability is fixed at 131, so a normal-AC awake
	// victim succeeds after movement is spent and receives a two-round wait.
	player.SetHP(100)
	player.SetPosition(combat.PosFighting)
	player.SetFightingBody(mob)
	mob.SetFightingBody(player)
	mob.SetPosition(combat.PosFighting)
	mob.SetMove(20)
	dprng.ResetStream(1)
	callLiveMobSkill(w, mob, "bash", player)
	if got := mob.GetMobWait(); got != 0 {
		t.Errorf("bash changed GET_MOB_WAIT to %d", got)
	}
	if got, want := mob.GetMove(), 10; got != want {
		t.Errorf("bash movement = %d, want %d", got, want)
	}
	if got, want := player.GetHP(), 100-(mob.GetLevel()/2+1); got != want {
		t.Errorf("bash victim HP = %d, want %d", got, want)
	}
	if player.GetPosition() != combat.PosSitting {
		t.Errorf("bash victim position = %d, want sitting", player.GetPosition())
	}
	if got, want := player.GetWaitState(), 2*engine.PULSE_VIOLENCE; got != want {
		t.Errorf("bash victim wait = %d, want %d", got, want)
	}

	// do_parry: equip a wielded object, force a successful probability roll,
	// and verify both C audience messages plus the next-turn marker.
	weapon, err := w.SpawnObject(3001, 1001)
	if err != nil {
		t.Fatalf("SpawnObject failed: %v", err)
	}
	mob.Equipment[mobWearWield] = weapon
	parryEngine := &specParryCombatEngine{}
	w.SetCombatEngine(parryEngine)
	seed = fighterSeed(t, 1, 101, 50, 100, true)
	dprng.ResetStream(seed)
	_ = lastMsg()
	callLiveMobSkill(w, mob, "parry", player)
	if got := mob.GetMobWait(); got != 0 {
		t.Errorf("parry changed GET_MOB_WAIT to %d", got)
	}
	if parryEngine.markedName != player.Name || parryEngine.markedAction != "parry" {
		t.Errorf("parry marker = (%q, %q), want (%q, parry)", parryEngine.markedName, parryEngine.markedAction, player.Name)
	}
	if got := lastMsg(); strings.Count(got, "dazzling show of swordplay") != 2 {
		t.Errorf("parry audience output = %q, want two C messages", got)
	}

	// do_berserk: even a failed subcmd attempt installs the three inert C
	// affects, sets AFF_BERSERK, and writes ch->wait for two violence pulses
	// (src/new_cmds.c:2193); a descriptorless NPC simply never drains it.
	mob.SetAffectFlags(0)
	mob.CustomData = nil
	dprng.ResetStream(1)
	callLiveMobSkill(w, mob, "berserk", nil)
	if got, want := mob.GetWaitState(), 2*engine.PULSE_VIOLENCE; got != want {
		t.Errorf("berserk ch->wait = %d, want %d pulses", got, want)
	}
	if !mob.HasAffect(affBerserk) {
		t.Error("berserk did not set AFF_BERSERK")
	}
	if _, ok := mob.CustomData["affect_171"]; !ok {
		t.Error("berserk did not retain the native affect record")
	}
}

// TestNegativeMobWaitBlocksAllNonzeroGates pins that a negative GET_MOB_WAIT
// still refuses every C gate that tests the counter as nonzero: cast_spell
// (src/spell_parser.c:844) and the fighter/paladin specials
// (src/spec_procs.c:516,544). The violence drain runs unclamped
// (src/fight.c:1977-1981), so a timer that is not a multiple of
// PULSE_VIOLENCE (25 → 5 → -15) parks negative, and C's `if
// (GET_MOB_WAIT(ch))` keeps refusing. Red if any gate tests > 0.
// A negative counter is not reachable in the shipped world — no live script
// writes a mob timer that is not a multiple of PULSE_VIOLENCE — so this unit
// test is the proof.
func TestNegativeMobWaitBlocksAllNonzeroGates(t *testing.T) {
	w, player, _ := newSpecProcTestWorld(t)
	mob := newSpecProcTestMob(t, w, 1001, 10)
	mob.Wis = 11
	mob.Intel = 11
	mob.CopyBaseAttributes() // re-cache the effective stats after the writes
	mob.SetMobWait(-15)

	// Both cast gates' refusals reach only a switched descriptor's session
	// (act.go sendActLineWithWorld), so wire the mobile sink and assert the
	// exact C byte — this makes each gate's assertion fail if its test is
	// ever relaxed to > 0, where the gate would pass and the spell machinery
	// would run instead.
	var mobOut strings.Builder
	w.MobileDescriptorOwner = func(*MobInstance) *Player { return player }
	w.MobileMessageSink = func(_ *MobInstance, msg []byte) { mobOut.Write(msg) }

	// castSpellC: the Lua caster's cast_spell gate (src/spell_parser.c:844-848).
	if castSpellC(w, mob, scripting.CharRef{NPC: true, ID: mob.GetID()}, nil, nil, player, nil, 1) {
		t.Error("castSpellC passed a negative GET_MOB_WAIT; C's nonzero gate refuses")
	}
	if got, want := mobOut.String(), "You can't cast anything yet!\r\n"; got != want {
		t.Fatalf("castSpellC negative-counter output = %q, want %q", got, want)
	}
	// castMobSpell: the native NPC cast_spell gate (src/spell_parser.c:844-848).
	// This gate refuses silently — C's stc reaches a descriptorless mob's
	// nobody — so the return value is the observable.
	mobOut.Reset()
	if castMobSpell(w, mob, player, 1) {
		t.Error("castMobSpell passed a negative GET_MOB_WAIT; C's nonzero gate refuses")
	}
	// mobCombatSpecialTarget: SPECIAL(fighter/paladin)'s entry gate
	// (src/spec_procs.c:516-517,544-545).
	mob.SetPosition(combat.PosFighting)
	mob.SetFightingBody(player)
	player.SetFightingBody(mob)
	if target, ok := mobCombatSpecialTarget(w, mob, ""); ok || target != nil {
		t.Error("mobCombatSpecialTarget passed a negative GET_MOB_WAIT; C's nonzero gate refuses")
	}

	// Control: the same mob with a clear counter passes the special's entry
	// gate, so the refusal above is the wait gate and nothing else.
	mob.SetMobWait(0)
	if target, ok := mobCombatSpecialTarget(w, mob, ""); !ok || target == nil {
		t.Error("mobCombatSpecialTarget refused a clear GET_MOB_WAIT")
	}
}

// TestSpecSnake_ActBytesMatchC pins the snake bite's act bytes against C
// (R1): Act applies CAP and recipient-specific PERS substitutions, so the
// lowercase mob short description is capitalized and an invisible victim is
// named "someone" to the observer (src/spec_procs.c:340-341;
// src/comm.c:2477). Level 32 makes number(0, 32-32) a constant 0, so the bite
// is deterministic without seams.
func TestSpecSnake_ActBytesMatchC(t *testing.T) {
	w, player, out := newSpecProcTestWorld(t)
	messages := make(map[string]string)
	w.MessageSink = func(name string, msg []byte) { messages[name] += string(msg) }
	peer := NewPlayer(2, "Observer", 1001)
	if err := w.AddPlayer(peer); err != nil {
		t.Fatalf("AddPlayer observer: %v", err)
	}
	mob := newSpecProcTestMob(t, w, 1001, 32)
	mob.SetPosition(combat.PosFighting)
	mob.SetFightingBody(player)
	player.SetPosition(combat.PosFighting)
	player.SetFightingBody(mob)
	player.SetAffect(affInvisible, true)

	if got := specSnake(w, nil, mob, "", ""); !got {
		t.Fatal("same-room fighting snake should bite")
	}
	_ = out()
	if got, want := messages[player.GetName()], "A test mob bites you!\r\n"; !strings.Contains(got, want) {
		t.Errorf("victim bite bytes = %q, want %q", got, want)
	}
	if got, want := messages[peer.GetName()], "A test mob bites someone!\r\n"; !strings.Contains(got, want) {
		t.Errorf("observer bite bytes = %q, want PERS substitution %q", got, want)
	}
}
