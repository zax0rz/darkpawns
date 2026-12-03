// Port of weather.c — time and weather system
//
// All rights reserved.  See license.doc for complete information.
//
// Copyright (C) 1993, 94 by the Trustees of the Johns Hopkins University
// CircleMUD is based on DikuMUD, Copyright (C) 1990, 1991.
//
// All parts of this code not covered by the copyright by the Trustees of
// the Johns Hopkins University are Copyright (C) 1996, 97, 98 by the
// Dark Pawns Coding Team.
//
// This includes all original code done for Dark Pawns MUD by other authors.
// All code is the intellectual property of the author, and is used here
// by permission.
//
// No original code may be duplicated, reused, or executed without the
// written permission of the author. All rights reserved.
//
// See dp-team.txt or "help coding" online for members of the Dark Pawns
// Coding Team.

package game

import (
	"log/slog"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// Sun state constants — from structs.h:571-575
const (
	SunDark  = 0
	SunRise  = 1
	SunLight = 2
	SunSet   = 3
)

// Sky condition constants — from structs.h:579-582
const (
	SkyCloudless = 0
	SkyCloudy    = 1
	SkyRaining   = 2
	SkyLightning = 3
)

// Moon phase constants — from structs.h:595-602
const (
	MoonNew          = 0
	MoonQuarterFull  = 1
	MoonHalfFull     = 2
	MoonThreeFull    = 3
	MoonFull         = 4
	MoonQuarterEmpty = 5
	MoonHalfEmpty    = 6
	MoonThreeEmpty   = 7
)

// MUD calendar constants — from utils.h:135-138. The MUD clock advances faster
// than real time: one MUD hour = 63 real seconds, so a full MUD day is ~25
// minutes. These must match C exactly — mud_time_passed's modular arithmetic
// depends on them.
const (
	secsPerMUDHour  = 63
	secsPerMUDDay   = 24 * secsPerMUDHour
	secsPerMUDMonth = 35 * secsPerMUDDay
	secsPerMUDYear  = 17 * secsPerMUDMonth
)

// beginningOfTime is C's epoch for the game calendar (db.c:417
// `long beginning_of_time = 650336715;`, a Unix timestamp in 1990-07). Elapsed
// seconds since this instant are converted to {hours,day,month,year} by
// mudTimePassed, exactly as C's reset_time() does at boot.
const beginningOfTime = 650336715

// nowFunc returns the Unix timestamp reset_time() derives the calendar from.
// It is a seam so tests and deterministic runs can inject a fixed time
// instead of wall time. ConfigureNowFromEnv overrides it from DP_FIXED_TIME;
// otherwise production uses time.Now().Unix(), matching C's reset_time()
// calling time(0). Age checks and new character birth timestamps use the same
// seam so DP_FIXED_TIME freezes a new character's birthday consistently.
//
// Note: DP_FIXED_TIME is intentionally separate from DP_CLOCK. DP_CLOCK's
// presence freezes real-time game pulses (internal/dpclock.Frozen) for the
// oracle harness, which also drives heartbeats explicitly via ~dpclock pulse.
// Tests that need real-time pulses (e.g. e2e combat, which observes live
// combat rounds) but still require a pinned, daytime clock use DP_FIXED_TIME
// instead, so pulses keep running while sunlight stays stable.
//
// fixedTimePinned records whether the seam is active. The oracle build's
// patched reset_time (darkpawns-c-oracle/src/db.c:415-432) skips
// read_mud_date_from_file when DP_FIXED_TIME is set — the pinned epoch IS the
// calendar for both engines there — and Go mirrors that skip so a stale
// date_record can never override a pinned calendar. Production (seam unset)
// takes C's faithful path: epoch first, then the date_record override.
var (
	nowFunc         = func() int64 { return time.Now().Unix() }
	fixedTimePinned bool
)

// ConfigureNowFromEnv wires nowFunc to the DP_FIXED_TIME seam: when set to a
// Unix timestamp, reset_time() derives the calendar from that fixed instant
// instead of time.Now(). This pins sunlight/weather deterministically,
// independent of the wall-clock MUD hour (which advances every 63 real
// seconds). Returns the configured timestamp and true when a value was
// applied.
func ConfigureNowFromEnv() (int64, bool) {
	v, ok := os.LookupEnv("DP_FIXED_TIME")
	if !ok || v == "" {
		return 0, false
	}
	ts, err := strconv.ParseInt(v, 10, 64)
	if err != nil || ts < 0 {
		return 0, false
	}
	nowFunc = func() int64 { return ts }
	fixedTimePinned = true
	return ts, true
}

// mudTimePassed ports C's mud_time_passed (utils.c:306-327). It converts
// elapsed real seconds (t2 - t1) into {hours, day, month, year} on the MUD
// calendar using integer division with sequential subtraction — the exact
// arithmetic C uses, so the same (now - beginning_of_time) yields identical
// fields on both engines. moon is left for ResetTime to derive (C sets it to
// 0 here and computes it in reset_time from day).
func mudTimePassed(t2, t1 int64) TimeInfoData {
	secs := t2 - t1

	now := TimeInfoData{}
	now.Hours = int((secs / secsPerMUDHour) % 24)
	secs -= secsPerMUDHour * int64(now.Hours)

	now.Day = int((secs / secsPerMUDDay) % 35)
	secs -= secsPerMUDDay * int64(now.Day)

	now.Month = int((secs / secsPerMUDMonth) % 17)
	secs -= secsPerMUDMonth * int64(now.Month)

	now.Year = int(secs / secsPerMUDYear)

	now.Moon = 0
	return now
}

// TimeInfoData holds the current MUD time.
// Ported from structs.h:struct time_info_data.
type TimeInfoData struct {
	Hours int
	Day   int
	Month int
	Year  int
	Moon  int
}

// WeatherData holds the current weather state.
// Ported from structs.h:struct weather_data.
type WeatherData struct {
	Pressure int
	Change   int
	Sky      int
	Sunlight int
}

var (
	weatherInitNumber = dprng.Number
	timeInfo          = TimeInfoData{
		Hours: 0,
		Day:   0,
		Month: 0,
		Year:  0,
		Moon:  MoonNew,
	}
	weatherInfo = WeatherData{
		Pressure: 1013,
		Change:   0,
		Sky:      SkyCloudless,
		Sunlight: SunLight,
	}
	weatherMu    sync.RWMutex
	weatherWorld *World // set via SetWeatherWorld; used by event functions
)

// ResetTime ports C's reset_time() (db.c:415-451): it derives the game
// calendar from the real-time epoch (beginningOfTime), then derives sunlight
// from the hour, the moon phase from the day, and initial barometric pressure
// (whose dice roll is the first PRNG draw during boot, ahead of mob prototypes
// and zone resets — see db.c:447-451). Call once at boot where the world
// initializes its clock, matching C's boot ordering (reset_time is the first
// thing boot_db does, db.c:311).
//
// C's reset_time calls read_mud_date_from_file() at this point (db.c:421) to
// overwrite {year,month,day} from etc/date_record; the file's absence or
// corruption keeps the computed calendar (db.c:3203-3214). The DP_FIXED_TIME
// seam skips the read on both engines — see fixedTimePinned above.
//
// The calendar derived from the epoch alone remains the faithful default C
// falls back to when date_record is missing (db.c:3206-3208).
func ResetTime() {
	weatherMu.Lock()
	defer weatherMu.Unlock()

	resetTimeLocked()
}

// resetTimeLocked is the lock-holding body of ResetTime, split out so a single
// weatherMu.Lock() guards the time → sunlight → moon → pressure sequence.
func resetTimeLocked() {
	// db.c:420 — time_info = mud_time_passed(time(0), beginning_of_time);
	timeInfo = mudTimePassed(nowFunc(), beginningOfTime)

	// db.c:421 — read_mud_date_from_file() overrides {year,month,day} from
	// etc/date_record so the calendar survives restarts (DP-1603). Skipped
	// when DP_FIXED_TIME pins the calendar (see fixedTimePinned).
	if !fixedTimePinned {
		readMudDateFromFile()
	}

	// db.c:423-432 — sunlight from the hour of day.
	switch {
	case timeInfo.Hours <= 4:
		weatherInfo.Sunlight = SunDark
	case timeInfo.Hours == 5:
		weatherInfo.Sunlight = SunRise
	case timeInfo.Hours <= 20:
		weatherInfo.Sunlight = SunLight
	case timeInfo.Hours == 21:
		weatherInfo.Sunlight = SunSet
	default:
		weatherInfo.Sunlight = SunDark
	}

	// db.c:438-445 — moon phase from the day of month. The cascade of < checks
	// means each line refines the phase downward as the day decreases.
	timeInfo.Moon = MoonThreeEmpty
	if timeInfo.Day < 33 {
		timeInfo.Moon = MoonHalfEmpty
	}
	if timeInfo.Day < 29 {
		timeInfo.Moon = MoonQuarterEmpty
	}
	if timeInfo.Day < 25 {
		timeInfo.Moon = MoonFull
	}
	if timeInfo.Day < 21 {
		timeInfo.Moon = MoonThreeFull
	}
	if timeInfo.Day < 16 {
		timeInfo.Moon = MoonHalfFull
	}
	if timeInfo.Day < 11 {
		timeInfo.Moon = MoonQuarterFull
	}
	if timeInfo.Day < 5 {
		timeInfo.Moon = MoonNew
	}

	// db.c:447-451 — initial pressure. The range narrows in months 7-12. This
	// dice() roll is the first draw from the process-wide stream during boot.
	pressureRange := 80
	if timeInfo.Month >= 7 && timeInfo.Month <= 12 {
		pressureRange = 50
	}
	weatherInfo.Pressure = 960 + weatherInitNumber(1, pressureRange)
	weatherInfo.Change = 0
	// db.c:455-462 — initial sky condition derived from pressure.
	switch {
	case weatherInfo.Pressure <= 980:
		weatherInfo.Sky = SkyLightning
	case weatherInfo.Pressure <= 1000:
		weatherInfo.Sky = SkyRaining
	case weatherInfo.Pressure <= 1020:
		weatherInfo.Sky = SkyCloudy
	default:
		weatherInfo.Sky = SkyCloudless
	}
}

// WorldClimateSnapshot is an immutable point-in-time copy of the canonical
// time_info and weather_info globals. Both halves are captured under the same
// read lock so commands cannot observe a clock tick paired with stale weather.
type WorldClimateSnapshot struct {
	Time    TimeInfoData
	Weather WeatherData
}

// TimeWeatherSnapshot returns the canonical time and weather state atomically.
// GetMoon returns the current moon phase (MoonNew … MoonThreeEmpty).
// Class (d) test seam, kept on purpose: the weather characterization, heartbeat and race tests drive it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func GetMoon() int {
	weatherMu.RLock()
	defer weatherMu.RUnlock()
	return timeInfo.Moon
}

// ModifyWeatherChange adjusts the weather change variable.
// Used by spell_control_weather.
// Class (d) test seam, kept on purpose: the weather characterization, heartbeat and race tests drive it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func ModifyWeatherChange(delta int) {
	weatherMu.Lock()
	weatherInfo.Change += delta
	weatherMu.Unlock()
}

// ModifyWeatherChange implements the spell-world adapter used by the manual
// Control Weather spell (src/spells.h:353; src/spells.c:997-1007).
func (*World) ModifyWeatherChange(delta int) {
	ModifyWeatherChange(delta)
}

// weatherWorldSnapshot preserves synchronized direct-helper entry points.
// Combined ticks pass their owner-captured pointer directly to the event
// bodies, so they never re-enter weatherMu.
// Class (d) test seam, kept on purpose: the weather characterization, heartbeat and race tests drive it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func weatherWorldSnapshot() *World {
	weatherMu.RLock()
	defer weatherMu.RUnlock()
	return weatherWorld
}

func TimeWeatherSnapshot() WorldClimateSnapshot {
	weatherMu.RLock()
	defer weatherMu.RUnlock()
	return WorldClimateSnapshot{Time: timeInfo, Weather: weatherInfo}
}

// TimeSnapshot returns a read-only copy of the canonical MUD clock.
func TimeSnapshot() TimeInfoData {
	return TimeWeatherSnapshot().Time
}

// WeatherSnapshot returns a read-only copy of the canonical weather state.
func WeatherSnapshot() WeatherData {
	return TimeWeatherSnapshot().Weather
}

// IsOutside applies C's OUTSIDE(ch) room contract:
// !ROOM_INDOORS || sector != SECT_INSIDE.
func (w *World) IsOutside(roomVNum int) bool {
	room := w.GetRoomInWorld(roomVNum)
	if room == nil {
		return false
	}
	return !movementRoomHasFlag(room, roomFlagIndoors, "indoors") || room.Sector != SECT_INSIDE
}

// SetWeatherWorld sets the World reference used by weather event broadcasts.
func SetWeatherWorld(w *World) {
	weatherMu.Lock()
	weatherWorld = w
	weatherMu.Unlock()
}

// WeatherAndTime advances time and updates weather.
// Ported from weather.c:weather_and_time().
// mode controls whether weather_change() is called (mode=1 or true).
// sendToOutdoor is invoked while weatherMu is write-locked, in the same
// positions as the C event sequence. It must not call a weather accessor or
// mutator that attempts to acquire weatherMu.
func WeatherAndTime(mode bool, sendToOutdoor func(string)) {
	weatherMu.Lock()
	defer weatherMu.Unlock()

	anotherHourLocked(mode, sendToOutdoor, weatherWorld)
	if mode {
		weatherChangeLocked(sendToOutdoor)
	}
}

// AnotherHour advances the MUD time by one hour.
// Ported from weather.c:another_hour().
// sendToOutdoor is invoked while weatherMu is write-locked and must not call
// a weather accessor or mutator that attempts to acquire weatherMu.
// Class (d) test seam, kept on purpose: the weather characterization, heartbeat and race tests drive it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func AnotherHour(mode bool, sendToOutdoor func(string)) {
	weatherMu.Lock()
	defer weatherMu.Unlock()

	anotherHourLocked(mode, sendToOutdoor, weatherWorld)
}

// anotherHourLocked advances time while the caller owns weatherMu's write
// lock. The world pointer is captured by that owner so event bodies do not
// re-enter weatherMu during the combined tick.
func anotherHourLocked(mode bool, sendToOutdoor func(string), w *World) {
	timeInfo.Hours++

	if mode {
		switch timeInfo.Hours {
		case 5:
			weatherInfo.Sunlight = SunRise
			if sendToOutdoor != nil {
				sendToOutdoor("The suns rise in the east and north.\r\n")
			}
			ghostShipDisappearForWorld(w)
			removeNightGateForWorld(w)
		case 6:
			weatherInfo.Sunlight = SunLight
			if sendToOutdoor != nil {
				sendToOutdoor("The day has begun.\r\n")
			}
		case 21:
			weatherInfo.Sunlight = SunSet
			if sendToOutdoor != nil {
				sendToOutdoor("The suns slowly disappear in the west and south.\r\n")
			}
			ghostShipAppearForWorld(w)
			loadNightGateForWorld(w, timeInfo.Moon)
			if timeInfo.Day+1 < 26 && timeInfo.Day+1 >= 22 {
				fullMoonForWorld(w, WorldClimateSnapshot{Time: timeInfo, Weather: weatherInfo})
				lunarHunterForWorld(w)
			}
		case 22:
			weatherInfo.Sunlight = SunDark
			if sendToOutdoor != nil {
				sendToOutdoor("The night has begun.\r\n")
			}
		}
	}

	if timeInfo.Hours > 23 {
		timeInfo.Hours -= 24
		timeInfo.Day++

		switch timeInfo.Day {
		case 1:
			timeInfo.Moon = MoonNew
		case 6:
			timeInfo.Moon = MoonQuarterFull
		case 12:
			timeInfo.Moon = MoonHalfFull
		case 17:
			timeInfo.Moon = MoonThreeFull
		case 22:
			timeInfo.Moon = MoonFull
		case 26:
			timeInfo.Moon = MoonQuarterEmpty
		case 30:
			timeInfo.Moon = MoonHalfEmpty
		case 34:
			timeInfo.Moon = MoonThreeEmpty
		}

		if timeInfo.Day > 34 {
			timeInfo.Day = 0
			timeInfo.Month++

			if timeInfo.Month > 16 {
				timeInfo.Month = 0
				timeInfo.Year++
			}
		}
	}
}

// WeatherChange updates the weather based on pressure changes.
// Ported from weather.c:weather_change().
// sendToOutdoor is invoked while weatherMu is write-locked and must not call
// a weather accessor or mutator that attempts to acquire weatherMu.
// Class (d) test seam, kept on purpose: the weather characterization, heartbeat and race tests drive it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func WeatherChange(sendToOutdoor func(string)) {
	weatherMu.Lock()
	defer weatherMu.Unlock()

	weatherChangeLocked(sendToOutdoor)
}

// weatherChangeLocked updates weather while the caller owns weatherMu's write
// lock. It preserves the C draw sites and their existing branch conditions.
func weatherChangeLocked(sendToOutdoor func(string)) {
	var diff int
	if timeInfo.Month >= 9 && timeInfo.Month <= 16 {
		// Winter months
		if weatherInfo.Pressure > 985 {
			diff = -2
		} else {
			diff = 2
		}
	} else {
		// Summer months
		if weatherInfo.Pressure > 1015 {
			diff = -2
		} else {
			diff = 2
		}
	}

	change := (dice(1, 4) * diff) + dice(2, 6) - dice(2, 6)

	weatherInfo.Change += change

	if weatherInfo.Change > 12 {
		weatherInfo.Change = 12
	}
	if weatherInfo.Change < -12 {
		weatherInfo.Change = -12
	}

	weatherInfo.Pressure += weatherInfo.Change

	if weatherInfo.Pressure > 1040 {
		weatherInfo.Pressure = 1040
	}
	if weatherInfo.Pressure < 960 {
		weatherInfo.Pressure = 960
	}

	skyChange := 0

	switch weatherInfo.Sky {
	case SkyCloudless:
		if weatherInfo.Pressure < 990 {
			skyChange = 1
		} else if weatherInfo.Pressure < 1010 {
			if number(1, 4) == 1 {
				skyChange = 1
			}
		}
	case SkyCloudy:
		if weatherInfo.Pressure < 970 {
			skyChange = 2
		} else if weatherInfo.Pressure < 990 {
			if number(1, 4) == 1 {
				skyChange = 2
			} else {
				skyChange = 0
			}
		} else if weatherInfo.Pressure > 1030 {
			if number(1, 4) == 1 {
				skyChange = 3
			}
		}
	case SkyRaining:
		if weatherInfo.Pressure < 970 {
			if number(1, 4) == 1 {
				skyChange = 4
			} else {
				skyChange = 0
			}
		} else if weatherInfo.Pressure > 1030 {
			skyChange = 5
		} else if weatherInfo.Pressure > 1010 {
			if number(1, 4) == 1 {
				skyChange = 5
			}
		}
	case SkyLightning:
		if weatherInfo.Pressure > 1010 {
			skyChange = 6
		} else if weatherInfo.Pressure > 990 {
			if number(1, 4) == 1 {
				skyChange = 6
			}
		}
	default:
		skyChange = 0
		weatherInfo.Sky = SkyCloudless
	}

	switch skyChange {
	case 0:
		// no change
	case 1:
		if sendToOutdoor != nil {
			sendToOutdoor("The sky starts to get cloudy.\r\n")
		}
		weatherInfo.Sky = SkyCloudy
	case 2:
		if sendToOutdoor != nil {
			sendToOutdoor("It starts to rain.\r\n")
		}
		weatherInfo.Sky = SkyRaining
	case 3:
		if sendToOutdoor != nil {
			sendToOutdoor("The clouds disappear.\r\n")
		}
		weatherInfo.Sky = SkyCloudless
	case 4:
		if sendToOutdoor != nil {
			sendToOutdoor("Lightning starts to show in the sky.\r\n")
		}
		weatherInfo.Sky = SkyLightning
	case 5:
		if sendToOutdoor != nil {
			sendToOutdoor("The rain stops.\r\n")
		}
		weatherInfo.Sky = SkyCloudy
	case 6:
		if sendToOutdoor != nil {
			sendToOutdoor("The lightning stops.\r\n")
		}
		weatherInfo.Sky = SkyRaining
	}
}

// dice simulates the C number() dice roll: roll "num" dice with "size" sides.
func dice(num, size int) int {
	return dprng.Dice(num, size)
}

// ---------------------------------------------------------------------------
// Special weather events — Dark Pawns-specific world effects.
// These trigger at specific times/conditions and deliver their own effects.
// ---------------------------------------------------------------------------

// fullMoon force-transforms every playing vampire and werewolf (src/new_cmds.c:1310-1328).
// Called on day 22-25 at hour 21 (sunset).
// Class (d) test seam, kept on purpose: the weather characterization, heartbeat and race tests drive it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func fullMoon() {
	fullMoonForWorld(weatherWorldSnapshot(), TimeWeatherSnapshot())
}

// fullMoonForWorld is C's full_moon (src/new_cmds.c:1310-1328): every playing
// vampire or werewolf who is not already in transformed form receives the two
// lunar lines and is force-transformed by do_transform. The climate is passed
// in because the sunset tick holds weatherMu's write lock; do_transform must
// not re-acquire it (see doTransformAt).
func fullMoonForWorld(w *World, climate WorldClimateSnapshot) {
	if w == nil {
		return
	}
	for _, p := range w.playingPlayersInDescriptorOrder() {
		if !p.HasPLRFlag(PlrVampire) && !p.HasPLRFlag(PlrWerewolf) {
			continue
		}
		if p.IsAffected(affVampire) || p.IsAffected(affWerewolf) {
			continue
		}
		p.SendMessage("The lunar light infuses your body, forcing you to transform!\r\n")
		p.SendMessage("Racked with the pain of the transformation, your head is thrown\r\nback and an unearthly moan escapes your lips.\r\n")
		w.doTransformAt(p, climate)
	}
}

// lunarHunter hunts level-13+ players with vnum-7 hunters (src/new_cmds.c:2662-2683).
// Called alongside fullMoon on day 22-25 at hour 21.
// Class (d) test seam, kept on purpose: the weather characterization, heartbeat and race tests drive it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func lunarHunter() {
	lunarHunterForWorld(weatherWorldSnapshot())
}

// lunarHunterForWorld is C's lunar_hunter (src/new_cmds.c:2662-2683). For each
// playing player at level 13..immort it rolls number(0,5) (short-circuit: the
// roll happens only when the level gate passes), and on 0 creates a vnum-7
// hunter at level (level/2)+2 hunting that player through the shared
// create_mobile path, moves it to room 8067, and has it tell the player its
// DIE line. The rolls run in descriptor order (newest first) on the shared
// dprng stream, so call order here is the draw order (R3).
func lunarHunterForWorld(w *World) {
	if w == nil {
		return
	}
	for _, p := range w.playingPlayersInDescriptorOrder() {
		if p.GetLevel() <= 12 || p.GetLevel() >= lvlImmort {
			continue
		}
		if dprng.Number(0, 5) != 0 {
			continue
		}
		hunter, err := w.CreateMobileI(p, 7, 8067, p.GetLevel()/2+2, true)
		if err != nil {
			slog.Warn("lunar hunter: create hunter failed", "player", p.GetName(), "error", err)
			continue
		}
		// C char_from_room + char_to_room(8067) after create_mobile's hunting
		// placement at 18201 (src/new_cmds.c:2675-2677).
		hunter.SetRoom(8067)
		w.performTell(hunter, p, "By the light of the full moon.. DIE!")
	}
}

// loadNightGate broadcasts the night gate appearance.
// Called at hour 21 (sunset).
// Class (d) test seam, kept on purpose: the weather characterization, heartbeat and race tests drive it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func loadNightGate() {
	weatherMu.RLock()
	w, moon := weatherWorld, timeInfo.Moon
	weatherMu.RUnlock()
	loadNightGateForWorld(w, moon)
}

func loadNightGateForWorld(w *World, moon int) {
	if w == nil {
		return
	}
	for _, gate := range gatePhases {
		if gate.Phase == -1 || gate.Phase != moon {
			continue
		}
		room := w.RealRoom(gate.Room)
		if w.GetRoomInWorld(room) == nil {
			continue
		}
		portal, err := w.SpawnObject(BluePortalVNum, -1)
		if err != nil {
			slog.Warn("load night gate: spawn blue portal", "room", room, "error", err)
			continue
		}
		if err := w.MoveObjectToRoomFront(portal, room); err != nil {
			w.ExtractObject(portal, -1)
			slog.Warn("load night gate: place blue portal", "room", room, "error", err)
			continue
		}
		sendWeatherRoom(w, room, "A shimmering portal of blue light suddenly appears in the darkness!")
	}
}

// removeNightGate broadcasts the night gate removal.
// Called at hour 5 (sunrise).
// Class (d) test seam, kept on purpose: the weather characterization, heartbeat and race tests drive it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func removeNightGate() {
	removeNightGateForWorld(weatherWorldSnapshot())
}

func removeNightGateForWorld(w *World) {
	if w == nil {
		return
	}
	for _, gate := range gatePhases {
		if gate.Phase == -1 {
			continue
		}
		room := w.RealRoom(gate.Room)
		for _, obj := range w.GetItemsInRoom(room) {
			if obj.GetVNum() != BluePortalVNum {
				continue
			}
			w.ExtractObject(obj, room)
			sendWeatherRoom(w, room, "The shimmering blue portal of light fades out of existence.")
		}
	}
}

// ghostShipAppear broadcasts the ghost ship sighting.
// Called at hour 21 (sunset).
// Class (d) test seam, kept on purpose: the weather characterization, heartbeat and race tests drive it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func ghostShipAppear() {
	ghostShipAppearForWorld(weatherWorldSnapshot())
}

func ghostShipAppearForWorld(w *World) {
	if w == nil {
		return
	}
	dock := w.RealRoom(19173)
	ship := w.RealRoom(19100)
	if dprng.Number(0, 1) == 0 {
		dock = w.RealRoom(19174)
	}
	if dock == 0 || ship == 0 || w.GetRoomInWorld(dock) == nil || w.GetRoomInWorld(ship) == nil {
		return
	}
	if !w.CreateRoomExit(dock, "north", ship) || !w.CreateRoomExit(ship, "south", dock) {
		return
	}
	sendWeatherRoom(w, dock, "Suddenly a ghostly ship appears to the north!")
	sendWeatherRoom(w, ship, "Suddenly a dock appears to the south!")
}

// ghostShipDisappear broadcasts the ghost ship departure.
// Called at hour 5 (sunrise).
// Class (d) test seam, kept on purpose: the weather characterization, heartbeat and race tests drive it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func ghostShipDisappear() {
	ghostShipDisappearForWorld(weatherWorldSnapshot())
}

func ghostShipDisappearForWorld(w *World) {
	if w == nil {
		return
	}
	dock := w.RealRoom(19173)
	dock2 := w.RealRoom(19174)
	ship := w.RealRoom(19100)
	if dock == 0 || dock2 == 0 || ship == 0 ||
		w.GetRoomInWorld(dock) == nil || w.GetRoomInWorld(dock2) == nil || w.GetRoomInWorld(ship) == nil {
		return
	}
	for _, room := range []int{dock, dock2} {
		removed := false
		w.updateRoom(room, func(r *parser.Room) {
			if r.Exits == nil {
				return
			}
			if _, ok := r.Exits["north"]; ok {
				delete(r.Exits, "north")
				removed = true
			}
		})
		// C sends both removal messages to the first dock, 19173, including
		// the one for 19174's exit (new_cmds.c:2727-2732). A player on 19174
		// sees nothing; one on 19173 sees it even when the ship left from the
		// other dock. The bytes are the game (R1).
		if removed {
			sendWeatherRoom(w, dock, "Suddenly the ghostly ship to the north disappears!")
		}
	}
	removed := false
	w.updateRoom(ship, func(r *parser.Room) {
		if r.Exits == nil {
			return
		}
		if _, ok := r.Exits["south"]; ok {
			delete(r.Exits, "south")
			removed = true
		}
	})
	if removed {
		sendWeatherRoom(w, ship, "Suddenly the dock to the south disappears!")
		sendWeatherRoom(w, ship, "The ghost ship has set sail!")
	}
}

// sendWeatherRoom mirrors comm.c:send_to_room's awake-recipient gate for the
// dusk events. C send_to_room excludes positions at or below POS_SLEEPING.
func sendWeatherRoom(w *World, room int, message string) {
	for _, player := range w.GetPlayersInRoom(room) {
		if player.GetPosition() > combat.PosSleeping {
			player.SendMessage(message + "\r\n")
		}
	}
	for _, mob := range w.GetMobsInRoom(room) {
		if mob.GetPosition() > combat.PosSleeping {
			mob.SendMessage(message + "\r\n")
		}
	}
}

// GetSunlight returns the current sunlight state.
// Ported from weather.c — used by IS_DARK() macro to determine if outdoor
// rooms are dark at night.
func GetSunlight() int {
	weatherMu.RLock()
	defer weatherMu.RUnlock()
	return weatherInfo.Sunlight
}
