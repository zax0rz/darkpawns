package game

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/engine"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// legacyScanMobsInRoom is the pre-index full-world scan of w.activeMobs kept
// strictly as the test oracle for GetMobsInRoom equivalence checks.
func legacyScanMobsInRoom(w *World, roomVNum int) []*MobInstance {
	w.mu.RLock()
	allMobs := make([]*MobInstance, 0, len(w.activeMobs))
	for _, mob := range w.activeMobs {
		allMobs = append(allMobs, mob)
	}
	w.mu.RUnlock()

	var mobs []*MobInstance
	for _, mob := range allMobs {
		if mob.GetRoom() == roomVNum {
			mobs = append(mobs, mob)
		}
	}
	sort.SliceStable(mobs, func(i, j int) bool {
		si, sj := mobs[i].GetRoomEntrySequence(), mobs[j].GetRoomEntrySequence()
		if si != sj {
			return si > sj
		}
		return mobs[i].GetName() < mobs[j].GetName()
	})
	return mobs
}

// checkRoomMobIndexEquivalence verifies that w.GetMobsInRoom agrees with the
// legacy full-world scan for every room in the world (exact pointer order) and
// that w.roomMobs holds no stale, duplicate, or empty entries.
func checkRoomMobIndexEquivalence(w *World) error {
	// Collect all room VNums and build legacy room->mobs buckets in one pass so
	// checking 8,218 rooms stays fast even under -race.
	w.mu.RLock()
	rooms := make(map[int]struct{}, len(w.rooms)+len(w.roomMobs))
	for vnum := range w.rooms {
		rooms[vnum] = struct{}{}
	}
	indexedTotal := 0
	for vnum, list := range w.roomMobs {
		rooms[vnum] = struct{}{}
		if len(list) == 0 {
			w.mu.RUnlock()
			return fmt.Errorf("room %d has empty slice in w.roomMobs", vnum)
		}
		seen := make(map[*MobInstance]struct{}, len(list))
		for _, m := range list {
			if m == nil {
				w.mu.RUnlock()
				return fmt.Errorf("room %d has nil mob in w.roomMobs", vnum)
			}
			if _, dup := seen[m]; dup {
				w.mu.RUnlock()
				return fmt.Errorf("room %d has duplicate mob ID=%d in w.roomMobs", vnum, m.ID)
			}
			seen[m] = struct{}{}
		}
		indexedTotal += len(list)
	}
	allMobs := make([]*MobInstance, 0, len(w.activeMobs))
	for _, m := range w.activeMobs {
		allMobs = append(allMobs, m)
	}
	w.mu.RUnlock()

	legacyBuckets := make(map[int][]*MobInstance)
	expectedTotal := 0
	for _, m := range allMobs {
		r := m.GetRoom()
		if r >= 0 {
			expectedTotal++
			rooms[r] = struct{}{}
			legacyBuckets[r] = append(legacyBuckets[r], m)
		}
	}
	if indexedTotal != expectedTotal {
		return fmt.Errorf("roomMobs total count = %d, want %d active mobs in rooms", indexedTotal, expectedTotal)
	}
	for r := range rooms {
		want := legacyBuckets[r]
		sort.SliceStable(want, func(i, j int) bool {
			si, sj := want[i].GetRoomEntrySequence(), want[j].GetRoomEntrySequence()
			if si != sj {
				return si > sj
			}
			return want[i].GetName() < want[j].GetName()
		})
		got := w.GetMobsInRoom(r)
		if len(got) != len(want) {
			return fmt.Errorf("room %d: GetMobsInRoom len=%d, legacy scan len=%d", r, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				return fmt.Errorf("room %d index %d: got mob ID=%d (seq=%d name=%q), want ID=%d (seq=%d name=%q)",
					r, i,
					got[i].ID, got[i].GetRoomEntrySequence(), got[i].GetName(),
					want[i].ID, want[i].GetRoomEntrySequence(), want[i].GetName())
			}
		}
	}
	return nil
}

// TestRoomMobIndexEquivalenceDetectsBypassedWriter proves R5h: if any writer
// mutates MobInstance.RoomVNum without updating w.roomMobs, the equivalence
// checker fails immediately on both the stale source and missing destination.
func TestRoomMobIndexEquivalenceDetectsBypassedWriter(t *testing.T) {
	w, err := NewWorld(&parser.World{
		Rooms: []parser.Room{
			{VNum: 1001, Name: "Start"},
			{VNum: 1002, Name: "Dest"},
		},
		Mobs: []parser.Mob{
			{VNum: 2001, Keywords: "guard", ShortDesc: "a guard", Position: 8, DefaultPos: 8},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)

	mob, err := w.SpawnMob(2001, 1001)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkRoomMobIndexEquivalence(w); err != nil {
		t.Fatalf("clean state failed equivalence: %v", err)
	}

	// Simulate a writer that bypasses w.roomMobs by assigning RoomVNum directly.
	mob.mu.Lock()
	mob.RoomVNum = 1002
	mob.mu.Unlock()

	err = checkRoomMobIndexEquivalence(w)
	if err == nil {
		t.Fatal("expected equivalence check to fail when a writer bypasses w.roomMobs, but it passed")
	}
	if !strings.Contains(err.Error(), "room 1001") && !strings.Contains(err.Error(), "room 1002") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

// TestRoomMobIndexAllWritersAndOrdering exercises every mob-room writer class
// (spawn, hunting spawn, SetRoom, same-room re-entry, roomNowhere, MobTransfer,
// CharTransfer, CharacterTransferForSpell, mounted PlayerTransfer,
// TransferRangedVictim, RawKill/HandleDeath, ExtractMob, zone-R removal,
// post-extraction stale SetRoom, and equal-sequence Name tie-break) and checks
// full equivalence after every step.
func TestRoomMobIndexAllWritersAndOrdering(t *testing.T) {
	w, err := NewWorld(&parser.World{
		Rooms: []parser.Room{
			{VNum: 1001, Name: "One", Zone: 1},
			{VNum: 1002, Name: "Two", Zone: 1},
			{VNum: 1003, Name: "Three", Zone: 1},
			{VNum: huntingStartRoom, Name: "Kir-Oshi", Zone: 1},
		},
		Mobs: []parser.Mob{
			{VNum: 2001, Keywords: "alpha", ShortDesc: "alpha mob", Position: 8, DefaultPos: 8, HP: parser.DiceRoll{Plus: 20}},
			{VNum: 2002, Keywords: "beta", ShortDesc: "beta mob", Position: 8, DefaultPos: 8, HP: parser.DiceRoll{Plus: 20}},
			{VNum: 2003, Keywords: "horse", ShortDesc: "a warhorse", Position: 8, DefaultPos: 8, HP: parser.DiceRoll{Plus: 20}},
			{VNum: 2004, Keywords: "hunter", ShortDesc: "a hunter", Position: 8, DefaultPos: 8, HP: parser.DiceRoll{Plus: 20}},
		},
		Zones: []parser.Zone{
			{Number: 1, Lifespan: 10, ResetMode: 2},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)
	ce := combat.NewCombatEngine()
	w.SetCombatEngine(ce)
	combat.SetCallbacks(w.WireCombatCallbacks())
	if err := w.StartZoneResets(); err != nil {
		t.Fatal(err)
	}

	assertEquiv := func(step string) {
		t.Helper()
		if err := checkRoomMobIndexEquivalence(w); err != nil {
			t.Fatalf("after %s: %v", step, err)
		}
		for _, r := range []int{1001, 1002, 1003, huntingStartRoom} {
			got := w.GetMobsInRoom(r)
			want := legacyScanMobsInRoom(w, r)
			if len(got) != len(want) {
				t.Fatalf("after %s room %d: GetMobsInRoom len=%d, legacyScanMobsInRoom len=%d", step, r, len(got), len(want))
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("after %s room %d[%d]: got %v, want %v", step, r, i, got[i], want[i])
				}
			}
		}
	}

	// 1. SpawnMob
	m1, err := w.SpawnMob(2001, 1001)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := w.SpawnMob(2002, 1001)
	if err != nil {
		t.Fatal(err)
	}
	assertEquiv("SpawnMob")
	if got := w.GetMobsInRoom(1001); len(got) != 2 || got[0] != m2 || got[1] != m1 {
		t.Fatalf("spawn order mismatch: got %v, want [%v, %v]", got, m2, m1)
	}

	// 2. CreateMobileI hunting arm (spawns then SetRoom(18201))
	hunter, err := w.CreateMobileI(nil, 2004, 1001, 10, true)
	if err != nil {
		t.Fatal(err)
	}
	assertEquiv("CreateMobileI(hunting)")
	if got := w.GetMobsInRoom(huntingStartRoom); len(got) != 1 || got[0] != hunter {
		t.Fatalf("hunting spawn room %d = %v, want [%v]", huntingStartRoom, got, hunter)
	}

	// 3. SetRoom: same-room re-entry moves older mob to head
	m1.SetRoom(1001)
	assertEquiv("SetRoom(same room)")
	if got := w.GetMobsInRoom(1001); len(got) != 2 || got[0] != m1 || got[1] != m2 {
		t.Fatalf("same-room SetRoom order mismatch: got %v, want [%v, %v]", got, m1, m2)
	}

	// 4. SetRoom: cross-room, roomNowhere, and return from roomNowhere
	m1.SetRoom(1002)
	assertEquiv("SetRoom(1002)")
	m1.SetRoom(roomNowhere)
	assertEquiv("SetRoom(roomNowhere)")
	m1.SetRoom(1001)
	assertEquiv("SetRoom(return from roomNowhere)")

	// 5. MobTransfer, CharTransfer, CharacterTransferForSpell, TransferRangedVictim
	if err := w.MobTransfer(m1, 1002); err != nil {
		t.Fatal(err)
	}
	assertEquiv("MobTransfer")
	if err := w.CharTransfer(m1.GetName(), true, 1003); err != nil {
		t.Fatal(err)
	}
	assertEquiv("CharTransfer")
	if err := w.CharacterTransferForSpell(m1, 1001); err != nil {
		t.Fatal(err)
	}
	assertEquiv("CharacterTransferForSpell")
	if err := w.TransferRangedVictim(m1, 1002); err != nil {
		t.Fatal(err)
	}
	assertEquiv("TransferRangedVictim")

	// 6. PlayerTransfer carrying a ridden mount
	rider := NewPlayer(1, "Rider", 1001)
	if err := w.AddPlayer(rider); err != nil {
		t.Fatal(err)
	}
	mount, err := w.SpawnMob(2003, 1001)
	if err != nil {
		t.Fatal(err)
	}
	mount.SetFollowingBody(rider)
	mount.SetAffected(affMounted)
	mount.SetMountRider(rider.Name)
	rider.SetAffect(affMounted, true)
	rider.MountName = mount.GetName()
	if err := w.PlayerTransfer(rider, 1003); err != nil {
		t.Fatal(err)
	}
	assertEquiv("PlayerTransfer(with mount)")
	if got := w.GetMobsInRoom(1003); len(got) != 1 || got[0] != mount {
		t.Fatalf("mount not indexed in 1003: got %v", got)
	}

	// 7. Equal-RoomEntrySequence Name tie-break matches legacy scan
	m1.mu.Lock()
	m1.RoomEntrySequence = 999999
	m1.mu.Unlock()
	m2.SetRoom(1002)
	m2.mu.Lock()
	m2.RoomEntrySequence = 999999
	m2.mu.Unlock()
	assertEquiv("equal-RoomEntrySequence tie-break")
	if got := w.GetMobsInRoom(1002); len(got) != 2 || got[0] != m1 || got[1] != m2 {
		t.Fatalf("tie-break order = [%s, %s], want [alpha mob, beta mob]", got[0].GetName(), got[1].GetName())
	}

	// 8. RawKillCombatant (deferred until ExtractPendingChars)
	w.RawKillCombatant(m1, combat.TYPE_SLASH)
	assertEquiv("RawKillCombatant(pre-drain)")
	w.ExtractPendingChars()
	assertEquiv("RawKillCombatant(post-drain)")

	// Stale SetRoom after extraction must not re-insert into w.roomMobs.
	m1.SetRoom(1001)
	assertEquiv("stale SetRoom after extraction")

	// 9. ExtractMob + ExtractPendingChars
	w.ExtractMob(m2)
	assertEquiv("ExtractMob(pre-drain)")
	w.ExtractPendingChars()
	assertEquiv("ExtractMob(post-drain)")

	// 10. Spawner.removeMobFromRoom (zone reset R)
	removed := w.spawner.removeMobFromRoom(huntingStartRoom, 2004)
	if removed != hunter {
		t.Fatalf("removeMobFromRoom = %v, want %v", removed, hunter)
	}
	if !w.HasPendingExtractions() {
		t.Fatal("removeMobFromRoom did not mark HasPendingExtractions()")
	}
	assertEquiv("removeMobFromRoom(pre-drain)")
	w.ExtractPendingChars()
	assertEquiv("removeMobFromRoom(post-drain)")
}

// TestRoomMobIndexEquivalenceLongFrozenRun runs the full shipped world under a
// frozen deterministic clock across 25 MUD hours (15,750 pulses) with zone
// resets, wandering, NPC-vs-NPC combat, deaths, and deferred extractions,
// proving w.GetMobsInRoom equals the legacy full-world scan for every room at
// every hourly checkpoint.
func TestRoomMobIndexEquivalenceLongFrozenRun(t *testing.T) {
	weatherMu.Lock()
	origWeather := weatherInfo
	origTime := timeInfo
	origWeatherWorld := weatherWorld
	weatherMu.Unlock()
	t.Cleanup(func() {
		weatherMu.Lock()
		weatherInfo = origWeather
		timeInfo = origTime
		weatherWorld = origWeatherWorld
		weatherMu.Unlock()
	})

	t.Setenv("DP_CLOCK", "1")
	t.Setenv("DP_FIXED_TIME", "1770838461")
	dprng.ResetStream(7)
	ResetTime()

	parsed, err := parser.ParseWorld(shippedLibWorld(t))
	if err != nil {
		t.Fatalf("ParseWorld: %v", err)
	}
	w, err := NewWorld(parsed)
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	w.WorldPath = shippedLibWorld(t)
	w.PostInit()
	t.Cleanup(w.StopAITicker)

	ce := combat.NewCombatEngine()
	var combatDeaths int
	ce.DeathFunc = func(victim, killer combat.Combatant, attackType int) {
		combatDeaths++
		w.HandleDeath(victim, killer, attackType)
	}
	w.SetCombatEngine(ce)
	combat.SetCallbacks(w.WireCombatCallbacks())
	SetWeatherWorld(w)
	if err := w.StartZoneResets(); err != nil {
		t.Fatalf("StartZoneResets: %v", err)
	}

	gl := engine.NewGameLoop(engine.GameLoopCallbacks{
		OnZoneUpdate:      w.ZoneUpdate,
		OnExtractPending:  w.ExtractPendingChars,
		OnPerformViolence: ce.PerformRound,
		OnMobileActivity:  w.MobileActivity,
		OnRoomActivity:    w.RoomActivity,
		OnObjectActivity:  w.ObjectActivity,
		OnWeatherAndTime:  func() { WeatherAndTime(true, nil) },
		OnAffectUpdate:    w.AffectUpdate,
		OnPointUpdate:     w.PointUpdate,
		OnHuntItems:       w.HuntItems,
	})

	if err := checkRoomMobIndexEquivalence(w); err != nil {
		t.Fatalf("hour 0 (boot): %v", err)
	}
	initialMobs := w.ActiveMobCount()
	initialSeq := w.nextRoomEntrySequence
	initialNextMobID := w.nextMobID
	sawDeathOrRemoval := false

	const (
		mudHours      = 25
		pulsesPerHour = 630
	)
	for hour := 1; hour <= mudHours; hour++ {
		if err := gl.PumpPulses(pulsesPerHour); err != nil {
			t.Fatalf("hour %d PumpPulses: %v", hour, err)
		}
		if err := checkRoomMobIndexEquivalence(w); err != nil {
			t.Fatalf("hour %d (pulse %d): %v", hour, hour*pulsesPerHour, err)
		}
		if w.ActiveMobCount() < initialMobs {
			sawDeathOrRemoval = true
		}
	}
	t.Logf("25 MUD hours (%d pulses): activeMobs %d -> %d, nextMobID %d -> %d, roomEntrySeq delta %d, combatDeaths %d",
		mudHours*pulsesPerHour, initialMobs, w.ActiveMobCount(), initialNextMobID, w.nextMobID, w.nextRoomEntrySequence-initialSeq, combatDeaths)

	// R5h: prove the run actually exercised wandering, resets, combat, and deaths.
	if w.nextRoomEntrySequence <= initialSeq+1000 {
		t.Fatalf("expected extensive mob movement across %d hours, got room-entry delta %d",
			mudHours, w.nextRoomEntrySequence-initialSeq)
	}
	if w.nextMobID <= initialNextMobID {
		t.Fatalf("expected zone resets to spawn new mobs across %d hours, nextMobID stayed %d",
			mudHours, w.nextMobID)
	}
	if combatDeaths == 0 || !sawDeathOrRemoval {
		t.Fatalf("expected combat deaths/extractions during %d-hour run (combatDeaths=%d, sawDeathOrRemoval=%v)",
			mudHours, combatDeaths, sawDeathOrRemoval)
	}
}

// TestRoomMobIndexConcurrentReadWrite hammers GetMobsInRoom, actChar, SetRoom,
// MobTransfer, SpawnMob, ExtractMob, ExtractPendingChars, and COrderedPlayers
// concurrently to verify race-freedom and the non-nested lock discipline.
func TestRoomMobIndexConcurrentReadWrite(t *testing.T) {
	w, err := NewWorld(&parser.World{
		Rooms: []parser.Room{
			{VNum: 1001, Name: "A"},
			{VNum: 1002, Name: "B"},
			{VNum: 1003, Name: "C"},
		},
		Mobs: []parser.Mob{
			{VNum: 2001, Keywords: "runner", ShortDesc: "a runner", Position: 8, DefaultPos: 8},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)

	mobs := make([]*MobInstance, 0, 12)
	for range 12 {
		m, err := w.SpawnMob(2001, 1001)
		if err != nil {
			t.Fatal(err)
		}
		mobs = append(mobs, m)
	}

	var wg sync.WaitGroup
	// Concurrent room readers
	for range 4 {
		wg.Go(func() {
			for i := range 200 {
				room := 1001 + (i % 3)
				_ = w.GetMobsInRoom(room)
				_ = w.COrderedRoomMobs(room)
				_ = w.actChar(room)
				_ = w.HasPendingExtractions()
				_ = w.COrderedPlayers()
			}
		})
	}
	// Concurrent movers (SetRoom + MobTransfer)
	for idx, m := range mobs[:6] {
		wg.Go(func() {
			for step := range 100 {
				dst := 1001 + ((idx + step) % 3)
				if step%2 == 0 {
					m.SetRoom(dst)
				} else {
					_ = w.MobTransfer(m, dst)
				}
			}
		})
	}
	// Concurrent spawners and extractors
	wg.Go(func() {
		for range 40 {
			m, err := w.SpawnMob(2001, 1002)
			if err != nil {
				t.Error(err)
				return
			}
			m.SetRoom(1003)
			w.ExtractMob(m)
			w.ExtractPendingChars()
		}
	})
	wg.Wait()
	w.ExtractPendingChars()

	if err := checkRoomMobIndexEquivalence(w); err != nil {
		t.Fatalf("post-concurrency equivalence failed: %v", err)
	}
}

// TestCOrderedPlayersMatchesCOrderedCharacters verifies that the player-only
// COrderedPlayers fast path produces the exact same sequence as filtering
// cOrderedCharacters across interleaved player/mob spawns and equal-sequence ties.
func TestCOrderedPlayersMatchesCOrderedCharacters(t *testing.T) {
	w, err := NewWorld(&parser.World{
		Rooms: []parser.Room{{VNum: 1001, Name: "Lobby"}},
		Mobs:  []parser.Mob{{VNum: 2001, Keywords: "mob", ShortDesc: "a mob", Position: 8, DefaultPos: 8}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)

	// 0-player fast path with many mobs present
	for range 50 {
		if _, err := w.SpawnMob(2001, 1001); err != nil {
			t.Fatal(err)
		}
	}
	if got := w.COrderedPlayers(); len(got) != 0 {
		t.Fatalf("0-player COrderedPlayers len=%d, want 0", len(got))
	}

	// Interleave players and mobs
	names := []string{"Zara", "Alden", "Mina", "Bram", "Kira"}
	for i, name := range names {
		p := NewPlayer(i+1, name, 1001)
		if err := w.AddPlayer(p); err != nil {
			t.Fatal(err)
		}
		for range 5 {
			if _, err := w.SpawnMob(2001, 1001); err != nil {
				t.Fatal(err)
			}
		}
	}

	compare := func(label string) {
		t.Helper()
		var want []*Player
		for _, oc := range w.cOrderedCharacters() {
			if oc.player != nil {
				want = append(want, oc.player)
			}
		}
		got := w.COrderedPlayers()
		if len(got) != len(want) {
			t.Fatalf("%s: len(COrderedPlayers)=%d, want %d", label, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s index %d: got %s (seq=%d), want %s (seq=%d)",
					label, i, got[i].Name, got[i].characterSequence, want[i].Name, want[i].characterSequence)
			}
		}
	}
	compare("interleaved spawns")

	// Force equal characterSequence tie to check alphabetical Name tie-break
	w.mu.Lock()
	for _, p := range w.players {
		p.characterSequence = 42
	}
	w.mu.Unlock()
	compare("equal-sequence name tie-break")
}

// TestHasPendingExtractionsCoversAllMobAndPlayerWriters verifies that
// HasPendingExtractions returns false on an idle world and true for every
// mob and player extraction path without scanning w.activeMobs.
func TestHasPendingExtractionsCoversAllMobAndPlayerWriters(t *testing.T) {
	w, err := NewWorld(&parser.World{
		Rooms: []parser.Room{{VNum: 1001, Name: "Arena", Zone: 1}},
		Mobs:  []parser.Mob{{VNum: 2001, Keywords: "foe", ShortDesc: "a foe", Position: 8, DefaultPos: 8, HP: parser.DiceRoll{Plus: 10}}},
		Zones: []parser.Zone{{Number: 1, Lifespan: 10, ResetMode: 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)
	ce := combat.NewCombatEngine()
	w.SetCombatEngine(ce)
	combat.SetCallbacks(w.WireCombatCallbacks())
	if err := w.StartZoneResets(); err != nil {
		t.Fatal(err)
	}

	if w.HasPendingExtractions() {
		t.Fatal("fresh world reported pending extractions")
	}

	// 1. ExtractMob
	m1, err := w.SpawnMob(2001, 1001)
	if err != nil {
		t.Fatal(err)
	}
	if w.HasPendingExtractions() {
		t.Fatal("idle mob reported pending extractions")
	}
	w.ExtractMob(m1)
	if !w.HasPendingExtractions() {
		t.Fatal("ExtractMob did not set HasPendingExtractions")
	}
	w.ExtractPendingChars()
	if w.HasPendingExtractions() {
		t.Fatal("HasPendingExtractions remained true after draining ExtractMob")
	}

	// 2. RawKillCombatant (death path)
	m2, err := w.SpawnMob(2001, 1001)
	if err != nil {
		t.Fatal(err)
	}
	w.RawKillCombatant(m2, combat.TYPE_SLASH)
	if !w.HasPendingExtractions() {
		t.Fatal("RawKillCombatant did not set HasPendingExtractions")
	}
	w.ExtractPendingChars()
	if w.HasPendingExtractions() {
		t.Fatal("HasPendingExtractions remained true after draining RawKillCombatant")
	}

	// 3. Spawner.removeMobFromRoom (zone reset R)
	m3, err := w.SpawnMob(2001, 1001)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.spawner.removeMobFromRoom(1001, 2001); got != m3 {
		t.Fatalf("removeMobFromRoom = %v, want %v", got, m3)
	}
	if !w.HasPendingExtractions() {
		t.Fatal("Spawner.removeMobFromRoom did not set HasPendingExtractions")
	}
	w.ExtractPendingChars()
	if w.HasPendingExtractions() {
		t.Fatal("HasPendingExtractions remained true after draining removeMobFromRoom")
	}

	// 4. SetMobFlag(MobFlagExtract) and ClearMobFlag(MobFlagExtract)
	m4, err := w.SpawnMob(2001, 1001)
	if err != nil {
		t.Fatal(err)
	}
	m4.SetMobFlag(MobFlagExtract)
	if !w.HasPendingExtractions() {
		t.Fatal("SetMobFlag(MobFlagExtract) did not set HasPendingExtractions")
	}
	m4.ClearMobFlag(MobFlagExtract)
	if w.HasPendingExtractions() {
		t.Fatal("ClearMobFlag(MobFlagExtract) left HasPendingExtractions true")
	}

	// 5. QueuePlayerExtraction and legacy standalone ExtractChar
	p1 := NewPlayer(1, "Queued", 1001)
	if err := w.AddPlayer(p1); err != nil {
		t.Fatal(err)
	}
	w.QueuePlayerExtraction(p1)
	if !w.HasPendingExtractions() {
		t.Fatal("QueuePlayerExtraction did not set HasPendingExtractions")
	}
	w.ExtractPendingChars()
	if w.HasPendingExtractions() {
		t.Fatal("HasPendingExtractions remained true after draining QueuePlayerExtraction")
	}

	p2 := NewPlayer(2, "Legacy", 1001)
	if err := w.AddPlayer(p2); err != nil {
		t.Fatal(err)
	}
	ExtractChar(p2)
	if !w.HasPendingExtractions() {
		t.Fatal("legacy ExtractChar did not set HasPendingExtractions")
	}
	w.ExtractPendingChars()
	if w.HasPendingExtractions() {
		t.Fatal("HasPendingExtractions remained true after draining legacy ExtractChar")
	}
}
