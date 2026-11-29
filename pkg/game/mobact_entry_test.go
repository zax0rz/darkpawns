package game

import (
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// DP-1438 mobile half: every mobact arm's hit() draws number(1,20) before
// damage()'s protection block, so a first swing refused by the peaceful gate
// still advances the shared stream and enrols nobody (fight.c:1815, 1335-1342;
// mobact.c:223/227/254/279/299/320/334). The old StartCombat arms enrolled
// eagerly — no swing draws, and the gate's FIGHTING(victim)==ch exemption let
// the damage land. Both refused tests fail on that shape (R5h); room 8162 is
// the aggr24-weaker case (flags 28, lib/world/wld/80.wld).

func newRealPulseWorld(t *testing.T, peaceful bool, mobs ...parser.Mob) (*World, *combat.CombatEngine) {
	t.Helper()
	flags := []string{"0", "0", "0", "0"}
	if peaceful {
		flags[0] = "16" // ROOM_PEACEFUL (combat_gates_test's parsed-world pattern)
	}
	parsed := &parser.World{
		Rooms: []parser.Room{{VNum: 1001, Name: "Pulse Room", Zone: 1, Flags: flags}},
		Mobs:  mobs,
	}
	w, err := NewWorld(parsed)
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(w.StopAITicker)
	w.MessageSink = func(string, []byte) {}
	oldCB := combat.GetCallbacks()
	ce := combat.NewCombatEngine()
	ce.SetCallbacks(w.WireCombatCallbacks())
	w.SetCombatEngine(ce)
	t.Cleanup(func() { ce.Stop(); combat.SetCallbacks(oldCB) })
	return w, ce
}

// missAfterPulseDraws finds a seed whose stream, after the pulse's
// unconditional door and sound draws, rolls a natural 1 for hit()'s
// number(1,20) — a miss, so no damage-dice draws follow.
func missAfterPulseDraws(t *testing.T) uint32 {
	t.Helper()
	for seed := uint32(1); seed < 8192; seed++ {
		dprng.ResetStream(seed)
		dprng.Number(0, 18)
		dprng.Number(0, 15)
		if dprng.Number(1, 20) == 1 {
			return seed
		}
	}
	t.Fatal("no seed found with a missed swing after the pulse draws")
	return 0
}

func replayMissedSwing(seed uint32) int {
	dprng.ResetStream(seed)
	dprng.Number(0, 18)
	dprng.Number(0, 15)
	dprng.Number(1, 20)
	return dprng.Number(0, 999)
}

func TestMobactAggr24WeakerMobilePeacefulFirstHitRefused(t *testing.T) {
	w, ce := newRealPulseWorld(t, true,
		parser.Mob{
			VNum: 9601, Keywords: "lord", ShortDesc: "the lord", Level: 33,
			HP: parser.DiceRoll{Num: 1, Sides: 1, Plus: 500}, ActionFlags: []string{"aggr24", "aggressive", "sentinel"},
		},
		parser.Mob{
			VNum: 9602, Keywords: "courier", ShortDesc: "the courier", Level: 5,
			HP: parser.DiceRoll{Num: 1, Sides: 1, Plus: 100},
		},
	)
	lord, err := w.SpawnMob(9601, 1001)
	if err != nil {
		t.Fatalf("SpawnMob lord: %v", err)
	}
	courier, err := w.SpawnMob(9602, 1001)
	if err != nil {
		t.Fatalf("SpawnMob courier: %v", err)
	}

	seed := missAfterPulseDraws(t)
	dprng.ResetStream(seed)
	w.mobileActivityForMob(lord)
	gotNext := dprng.Number(0, 999)
	if want := replayMissedSwing(seed); gotNext != want {
		t.Fatalf("peaceful first hit changed the draw stream: next=%d, want %d (door, sound, number(1,20) consumed)", gotNext, want)
	}
	if ce.IsFighting(lord) || courier.GetFightingBody() != nil {
		t.Fatal("peaceful first hit enrolled anyone (C: damage() refuses before set_fighting)")
	}
}

func TestMobactAggressivePeacefulRoomRefusesAndDraws(t *testing.T) {
	w, ce := newRealPulseWorld(t, true,
		parser.Mob{
			VNum: 9603, Keywords: "brute", ShortDesc: "the brute", Level: 10,
			HP: parser.DiceRoll{Num: 1, Sides: 1, Plus: 100}, ActionFlags: []string{"aggressive", "sentinel"},
		},
	)
	mob, err := w.SpawnMob(9603, 1001)
	if err != nil {
		t.Fatalf("SpawnMob: %v", err)
	}
	p := NewPlayer(1, "Bystander", 1001)
	if err := w.AddPlayer(p); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}

	seed := missAfterPulseDraws(t)
	dprng.ResetStream(seed)
	w.mobileActivityForMob(mob)
	gotNext := dprng.Number(0, 999)
	if want := replayMissedSwing(seed); gotNext != want {
		t.Fatalf("peaceful aggressive swing changed the draw stream: next=%d, want %d", gotNext, want)
	}
	if ce.IsFighting(mob) || p.GetFightingBody() != nil {
		t.Fatal("peaceful aggressive swing enrolled anyone")
	}
}

func TestMobactAggressiveNormalRoomSwingsAndEnrols(t *testing.T) {
	w, ce := newRealPulseWorld(t, false,
		parser.Mob{
			VNum: 9604, Keywords: "brute", ShortDesc: "the brute", Level: 10,
			HP: parser.DiceRoll{Num: 1, Sides: 1, Plus: 100}, ActionFlags: []string{"aggressive", "sentinel"},
		},
	)
	mob, err := w.SpawnMob(9604, 1001)
	if err != nil {
		t.Fatalf("SpawnMob: %v", err)
	}
	p := NewPlayer(1, "Victim", 1001)
	if err := w.AddPlayer(p); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}

	seed := missAfterPulseDraws(t)
	dprng.ResetStream(seed)
	w.mobileActivityForMob(mob)
	gotNext := dprng.Number(0, 999)
	if want := replayMissedSwing(seed); gotNext != want {
		t.Fatalf("aggressive swing changed the draw stream: next=%d, want %d", gotNext, want)
	}
	// C's miss arm still calls damage(ch, vict, 0, w_type), which enrols both
	// sides (fight.c:1408, 1445).
	if !ce.IsFighting(mob) || p.GetFightingBody() != mob {
		t.Fatal("missed first swing failed to enrol the pair")
	}
}

func TestMobactAggr24UsesCOrderedRoomMobs(t *testing.T) {
	// C's world[room].people is LIFO (most recent arrival first), so aggr24 +
	// aggressive (src/mobact.c:324-336) must deterministically target the most
	// recently spawned weaker mob rather than iterating an unordered Go map.
	for iter := 0; iter < 20; iter++ {
		w, ce := newRealPulseWorld(t, false,
			parser.Mob{
				VNum: 9610, Keywords: "lord", ShortDesc: "the lord", Level: 33,
				HP: parser.DiceRoll{Num: 1, Sides: 1, Plus: 500}, ActionFlags: []string{"aggr24", "aggressive", "sentinel"},
			},
			parser.Mob{
				VNum: 9611, Keywords: "first", ShortDesc: "the first victim", Level: 5,
				HP: parser.DiceRoll{Num: 1, Sides: 1, Plus: 100},
			},
			parser.Mob{
				VNum: 9612, Keywords: "second", ShortDesc: "the second victim", Level: 5,
				HP: parser.DiceRoll{Num: 1, Sides: 1, Plus: 100},
			},
		)
		lord, err := w.SpawnMob(9610, 1001)
		if err != nil {
			t.Fatalf("SpawnMob lord: %v", err)
		}
		first, err := w.SpawnMob(9611, 1001)
		if err != nil {
			t.Fatalf("SpawnMob first: %v", err)
		}
		second, err := w.SpawnMob(9612, 1001)
		if err != nil {
			t.Fatalf("SpawnMob second: %v", err)
		}
		seed := missAfterPulseDraws(t)
		dprng.ResetStream(seed)
		w.mobileActivityForMob(lord)
		target, ok := ce.GetCombatTarget(lord)
		if !ok || target != second {
			t.Fatalf("iter %d: aggr24 targeted %v (first=%v, second=%v), want second (LIFO room head)", iter, target, first, second)
		}
	}
}

func TestMobactDeadDuringMoveStillRunsMpSound(t *testing.T) {
	// C's mobile_activity runs mp_sound(ch) on !number(0, 15) before check_dead(ch)
	// at src/mobact.c:177. When dog 8063 wanders into a shopkeeper's room and is
	// killed by mp_greet (src/mobprog.c:82-86), it remains in the room with
	// MOB_EXTRACT set (src/handler.c:1194-1209) and still consumes mp_sound's
	// IS_DOG number(0, 25) draw (src/mobprog.c:630-632) when number(0, 15) == 0.
	parsed := &parser.World{
		Rooms: []parser.Room{
			{
				VNum: 8107, Name: "Street", Zone: 80,
				Exits: map[string]parser.Exit{"east": {ToRoom: 8014}},
			},
			{
				VNum: 8014, Name: "Mage Guild Entrance", Zone: 80,
				Exits: map[string]parser.Exit{"west": {ToRoom: 8107}},
			},
		},
		Mobs: []parser.Mob{
			{
				VNum: 8014, Keywords: "guildmaster", ShortDesc: "the mage guildmaster", Level: 30,
				HP:     parser.DiceRoll{Num: 1, Sides: 1, Plus: 500},
				Damage: parser.DiceRoll{Num: 10, Sides: 10, Plus: 100},
				THAC0:  1, Str: 18, Dex: 18, Int: 13, Wis: 13, Con: 13, Cha: 13,
				ActionFlags: []string{"SENTINEL"},
			},
			{
				VNum: 8063, Keywords: "warg", ShortDesc: "the hybrid warg", Level: 1,
				HP: parser.DiceRoll{Num: 1, Sides: 1, Plus: 0},
				AC: 100, ActionFlags: []string{"STAY_ZONE"},
			},
		},
	}
	newShopWorld := func(t *testing.T) *World {
		t.Helper()
		w, err := NewWorld(parsed)
		if err != nil {
			t.Fatalf("NewWorld: %v", err)
		}
		w.MessageSink = func(string, []byte) {}
		ce := combat.NewCombatEngine()
		ce.DeathFunc = w.HandleDeath
		ce.SetCallbacks(w.WireCombatCallbacks())
		combat.SetCallbacks(w.WireCombatCallbacks())
		w.SetCombatEngine(ce)
		t.Cleanup(func() { ce.Stop(); w.StopAITicker() })
		return w
	}

	oldCB := combat.GetCallbacks()
	t.Cleanup(func() { combat.SetCallbacks(oldCB) })

	// Search for a deterministic seed where:
	// - wander door roll number(0, 18) == 1 (east into 8014),
	// - guildmaster's mp_greet attack kills warg (1 HP),
	// - post-move sound roll number(0, 15) == 0 (entering MpSound -> number(0, 25)).
	var chosenSeed uint32
	var expectedAfterMpSound int
	found := false
	for s := uint32(1); s < 50000; s++ {
		dprng.ResetStream(s)
		if dprng.Number(0, 18) != 1 {
			continue
		}
		testW := newShopWorld(t)
		k, err := testW.SpawnMob(8014, 8014)
		if err != nil {
			t.Fatalf("SpawnMob keeper: %v", err)
		}
		k.SetStatus("standing")
		dog, err := testW.SpawnMob(8063, 8107)
		if err != nil {
			t.Fatalf("SpawnMob dog: %v", err)
		}
		dog.SetStatus("standing")

		dprng.ResetStream(s)
		door := dprng.Number(0, 18)
		testW.wanderMobWithDoor(dog, door)
		if dog.IsAlive() {
			continue
		}
		if dprng.Number(0, 15) != 0 {
			continue
		}
		_ = dprng.Number(0, 25) // IS_DOG draw inside MpSound
		expectedAfterMpSound = dprng.Number(0, 999999)
		chosenSeed = s
		found = true
		break
	}
	if !found {
		t.Fatal("failed to find seed where dog dies in mp_greet and rolls soundRoll == 0")
	}

	w := newShopWorld(t)
	keeper, err := w.SpawnMob(8014, 8014)
	if err != nil {
		t.Fatalf("SpawnMob keeper: %v", err)
	}
	keeper.SetStatus("standing")
	dog, err := w.SpawnMob(8063, 8107)
	if err != nil {
		t.Fatalf("SpawnMob dog: %v", err)
	}
	dog.SetStatus("standing")

	dprng.ResetStream(chosenSeed)
	w.mobileActivityForMob(dog)
	if dog.IsAlive() {
		t.Fatal("expected dog to be dead after shopkeeper mp_greet")
	}
	gotNext := dprng.Number(0, 999999)
	if gotNext != expectedAfterMpSound {
		t.Fatalf("stream sentinel after mobileActivityForMob = %d, want %d (MpSound number(0,25) skipped)", gotNext, expectedAfterMpSound)
	}
}

func TestMobactScavengerPicksUpCreatedMoneyPile(t *testing.T) {
	// C's create_money sets GET_OBJ_COST(obj) = amount (src/handler.c:1492), so
	// MOB_SCAVENGER (max = 1, src/mobact.c:105-111) picks up piles of 2+ coins
	// and leaves 1-coin piles alone.
	w, _ := newRealPulseWorld(t, false,
		parser.Mob{
			VNum: 7900, Keywords: "anastatia", ShortDesc: "Anastatia", Level: 31,
			HP:          parser.DiceRoll{Num: 1, Sides: 1, Plus: 500},
			ActionFlags: []string{"SCAVENGER", "SENTINEL"},
		},
	)
	scav, err := w.SpawnMob(7900, 1001)
	if err != nil {
		t.Fatalf("SpawnMob: %v", err)
	}
	scav.SetStatus("standing")

	oneCoin := w.createMoneyObject(1)
	if err := w.MoveObjectToRoom(oneCoin, 1001); err != nil {
		t.Fatalf("MoveObjectToRoom(1): %v", err)
	}
	tenCoins := w.createMoneyObject(10)
	if err := w.MoveObjectToRoom(tenCoins, 1001); err != nil {
		t.Fatalf("MoveObjectToRoom(10): %v", err)
	}

	// Pick a seed where scavenger's number(0, 10) == 0.
	var scavSeed uint32
	for s := uint32(1); s < 1000; s++ {
		dprng.ResetStream(s)
		if dprng.Number(0, 10) == 0 {
			scavSeed = s
			break
		}
	}
	if scavSeed == 0 {
		t.Fatal("no scavenger seed found")
	}

	dprng.ResetStream(scavSeed)
	w.mobileActivityForMob(scav)

	roomItems := w.GetItemsInRoom(1001)
	if len(roomItems) != 1 || roomItems[0] != oneCoin {
		t.Fatalf("room items after scavenger pass = %v, want only 1-coin pile left", roomItems)
	}
	inv := scav.InventorySnapshot()
	if len(inv) != 1 || inv[0] != tenCoins {
		t.Fatalf("scavenger inventory = %v, want 10-coin pile", inv)
	}
}
