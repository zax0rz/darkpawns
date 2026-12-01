package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/internal/oraclediff"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

func TestApplyZoneCommandFixturesInsertsUnknownOpcodeBeforeStop(t *testing.T) {
	worldDir := t.TempDir()
	zoneDir := filepath.Join(worldDir, "zon")
	if err := os.MkdirAll(zoneDir, 0o750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(zoneDir, "80.zon")
	before := "#80\nTest zone~\n8199 25 2\nM 0 1 1 8004\nS\n$\n"
	if err := os.WriteFile(path, []byte(before), 0o640); err != nil {
		t.Fatal(err)
	}
	fixture := oraclediff.ZoneCommandFixture{ZoneNumber: 80, Command: "X", IfFlag: 0, Arg1: 1, Arg2: 2}
	if err := applyZoneCommandFixtures(worldDir, []oraclediff.ZoneCommandFixture{fixture}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(before, "S\n", "X 0 1 2\nS\n", 1)
	if string(got) != want {
		t.Fatalf("zone command fixture output = %q, want %q", got, want)
	}
}

func TestWithCloseMarkerRendersObservedServerClose(t *testing.T) {
	if got := withCloseMarker("", false); got != "" {
		t.Errorf("withCloseMarker(\"\", false) = %q, want empty", got)
	}
	// An observed close on an otherwise silent transport must still render a
	// compared line: that is the whole point of the marker.
	if got := withCloseMarker("", true); got != oraclediff.CloseMarker+"\n" {
		t.Errorf("empty closed block = %q, want the marker alone", got)
	}
	// Bytes before the close are kept in place, terminated, marker last.
	got := withCloseMarker("You have been idle, and are pulled into a void.\r\n", true)
	want := "You have been idle, and are pulled into a void.\r\n" + oraclediff.CloseMarker + "\n"
	if got != want {
		t.Errorf("withCloseMarker = %q, want %q", got, want)
	}
	if got := withCloseMarker("open", false); got != "open" {
		t.Errorf("open block = %q, want unchanged", got)
	}
}

func TestHouseControlFixturesWriteMatchingGuestArrays(t *testing.T) {
	root := t.TempDir()
	oracleData := filepath.Join(root, "oracle")
	if err := os.MkdirAll(filepath.Join(oracleData, "etc"), 0o750); err != nil {
		t.Fatal(err)
	}
	fixture := []oraclediff.HouseControlFixture{{
		VNum: 8162, Atrium: 8161, ExitNum: 0, Owner: 1, PortOwner: 1, Key: 19604, Guests: []int64{1001, 1002},
	}}
	if err := applyOracleHouseControlFixtures(oracleData, fixture); err != nil {
		t.Fatal(err)
	}
	cData, err := os.ReadFile(filepath.Join(oracleData, "etc", "hcontrol"))
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint32(cData[40:]); got != 2 {
		t.Fatalf("C guest count = %d, want 2", got)
	}
	for i, want := range []uint64{1001, 1002} {
		if got := binary.LittleEndian.Uint64(cData[48+i*8:]); got != want {
			t.Errorf("C guest ID %d = %d, want %d", i, got, want)
		}
	}

	goRoot := filepath.Join(root, "go")
	if err := applyGoHouseControlFixtures(goRoot, fixture); err != nil {
		t.Fatal(err)
	}
	goData, err := os.ReadFile(filepath.Join(goRoot, "house", "house_control.json"))
	if err != nil {
		t.Fatal(err)
	}
	var records []struct {
		NumOfGuests int       `json:"num_of_guests"`
		Guests      [50]int64 `json:"guests"`
	}
	if err := json.Unmarshal(goData, &records); err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].NumOfGuests != 2 || records[0].Guests[0] != 1001 || records[0].Guests[1] != 1002 {
		t.Fatalf("Go house guest record = %#v", records)
	}
}

func TestClanRecordFixturesWriteMatchingData(t *testing.T) {
	root := t.TempDir()
	oracleData := filepath.Join(root, "oracle")
	if err := os.MkdirAll(filepath.Join(oracleData, "etc"), 0o750); err != nil {
		t.Fatal(err)
	}
	fixtures := []oraclediff.ClanRecordFixture{{ID: 17, Name: "Wolves", Spells: [5]int32{42, 0, -5, 0, 0}}}
	if err := applyOracleClanRecordFixtures(oracleData, fixtures); err != nil {
		t.Fatalf("write C clan record: %v", err)
	}
	cData, err := os.ReadFile(filepath.Join(oracleData, "etc", "clans"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(cData), 4+cClanRecordSize; got != want {
		t.Fatalf("C clan file size = %d, want %d", got, want)
	}
	if got := binary.LittleEndian.Uint32(cData); got != 1 {
		t.Fatalf("C clan count = %d, want 1", got)
	}
	record := cData[4:]
	if got := int32(binary.LittleEndian.Uint32(record)); got != 17 {
		t.Fatalf("C clan ID = %d, want 17", got)
	}
	if got := string(bytes.TrimRight(record[cClanRecordNameOffset:cClanRecordNameOffset+32], "\x00")); got != "Wolves" {
		t.Fatalf("C clan name = %q, want Wolves", got)
	}
	for i, want := range fixtures[0].Spells {
		got := int32(binary.LittleEndian.Uint32(record[cClanRecordSpells+i*4:]))
		if got != want {
			t.Errorf("C clan spell %d = %d, want %d", i, got, want)
		}
	}

	gameRoot := filepath.Join(root, "go")
	if err := applyGoClanRecordFixtures(gameRoot, fixtures); err != nil {
		t.Fatalf("write Go clan record: %v", err)
	}
	goData, err := os.ReadFile(filepath.Join(gameRoot, "data", "clans.json"))
	if err != nil {
		t.Fatal(err)
	}
	var records []struct {
		ID     int32    `json:"id"`
		Name   string   `json:"name"`
		Spells [5]int32 `json:"spells"`
	}
	if err := json.Unmarshal(goData, &records); err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].ID != 17 || records[0].Name != "Wolves" || records[0].Spells != fixtures[0].Spells {
		t.Fatalf("Go clan records = %#v", records)
	}
}

func TestApplyObjectFixturesPreparesDisposableWorlds(t *testing.T) {
	repoRoot, err := findRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	worldDir := filepath.Join(t.TempDir(), "world")
	if err := os.CopyFS(worldDir, os.DirFS(filepath.Join(repoRoot, "lib", "world"))); err != nil {
		t.Fatalf("copy world: %v", err)
	}
	fixture := oraclediff.ObjectFixture{ObjectVNum: 8038}
	if err := applyObjectFixtures(worldDir, []oraclediff.ObjectFixture{fixture}); err != nil {
		t.Fatalf("apply fixtures: %v", err)
	}
	parsed, err := parser.ParseWorld(worldDir)
	if err != nil {
		t.Fatalf("parse disposable world: %v", err)
	}
	foundObject := false
	for _, obj := range parsed.Objs {
		if obj.VNum == 8038 {
			foundObject = true
			if got := obj.TypeFlag; got != 2 {
				t.Fatalf("fixture type = %d, want scroll type 2", got)
			}
			if got := obj.Values[1]; got != -1 {
				t.Fatalf("fixture spell slot = %d, want -1", got)
			}
		}
	}
	if !foundObject {
		t.Fatal("fixture object 8038 was not parsed")
	}
}

func TestApplyRoomFixturesReplacesExitsAndSetsFlags(t *testing.T) {
	repoRoot, err := findRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	worldDir := filepath.Join(t.TempDir(), "world")
	if err := os.CopyFS(worldDir, os.DirFS(filepath.Join(repoRoot, "lib", "world"))); err != nil {
		t.Fatalf("copy world: %v", err)
	}
	if err := applyRoomFixtures(
		worldDir,
		[]oraclediff.RoomExitFixture{{RoomVNum: 8162, Direction: "all", ToRoom: 8161, DoorState: 1, Keyword: "gate"}},
		[]oraclediff.RoomFlagFixture{{RoomVNum: 8161, Bit: 1, Enabled: true}},
		[]oraclediff.RoomSectorFixture{{RoomVNum: 8161, Sector: 7}},
		[]oraclediff.RoomScriptFixture{{RoomVNum: 8162, Path: "oracle/item_transfer.lua", Flags: 24}},
	); err != nil {
		t.Fatalf("applyRoomFixtures: %v", err)
	}
	parsed, err := parser.ParseWorld(worldDir)
	if err != nil {
		t.Fatalf("parse disposable world: %v", err)
	}
	rooms := make(map[int]parser.Room, len(parsed.Rooms))
	for _, room := range parsed.Rooms {
		rooms[room.VNum] = room
	}
	if got := rooms[8162].Exits; len(got) != 6 || got["west"].ToRoom != 8161 || got["up"].ToRoom != 8161 || got["north"].Keywords != "gate" || got["north"].DoorState != 1 {
		t.Fatalf("room 8162 exits = %#v, want all six directions to 8161", got)
	}
	deathRoom := rooms[8161]
	if !deathRoom.HasFlag(1) {
		t.Fatal("room 8161 missing ROOM_DEATH bit")
	}
	if deathRoom.Sector != 7 {
		t.Fatalf("room 8161 sector = %d, want 7", deathRoom.Sector)
	}
	if got := rooms[8162]; got.ScriptName != "oracle/item_transfer.lua" || got.ScriptFunctions != 24 {
		t.Fatalf("room 8162 script = %q/%d, want oracle/item_transfer.lua/24", got.ScriptName, got.ScriptFunctions)
	}
}

func TestObservationMobFixturesPrepareDisposableWorld(t *testing.T) {
	worldDir := t.TempDir()
	zoneDir := filepath.Join(worldDir, "zon")
	mobDir := filepath.Join(worldDir, "mob")
	if err := os.MkdirAll(zoneDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(mobDir, 0o750); err != nil {
		t.Fatal(err)
	}
	zonePath := filepath.Join(zoneDir, "80.zon")
	zone := "#80\nFixture Zone~\n8199 30 2\nM 0 1 1 8000\nG 1 2 1\nE 1 3 1 5\nO 0 4 1 8000\nS\n$\n"
	if err := os.WriteFile(zonePath, []byte(zone), 0o600); err != nil {
		t.Fatal(err)
	}
	mobPath := filepath.Join(mobDir, "183.mob")
	mobs := "#18306\ncuchi~\nScript: cuchi.lua\nE\n#18307\nother~\nScript: other.lua\nE\n$\n"
	if err := os.WriteFile(mobPath, []byte(mobs), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := applyQuietZoneFixtures(worldDir, []int{80}); err != nil {
		t.Fatalf("quiet zone: %v", err)
	}
	fixture := oraclediff.MobFixture{MobVNum: 18306, MaxExisting: 1, RoomVNum: 8162, ZoneNumber: 80}
	if err := applyMobFixtures(worldDir, []oraclediff.MobFixture{fixture}); err != nil {
		t.Fatalf("spawn mob: %v", err)
	}
	objectFixture := oraclediff.MobObjectFixture{MobVNum: 18306, ObjectVNum: 8038, MaxExisting: 1, ZoneNumber: 80}
	if err := applyMobObjectFixtures(worldDir, []oraclediff.MobObjectFixture{objectFixture}); err != nil {
		t.Fatalf("give object: %v", err)
	}
	if err := applyScriptlessMobFixtures(worldDir, []int{18306}); err != nil {
		t.Fatalf("strip mob script: %v", err)
	}

	gotZoneBytes, err := os.ReadFile(zonePath)
	if err != nil {
		t.Fatal(err)
	}
	gotZone := string(gotZoneBytes)
	for _, reset := range []string{"M 0 1 1 8000", "G 1 2 1", "E 1 3 1 5"} {
		if !strings.Contains(gotZone, "* oracle fixture: "+reset) {
			t.Fatalf("zone did not suppress reset %q:\n%s", reset, gotZone)
		}
	}
	if !strings.Contains(gotZone, "O 0 4 1 8000") || !strings.Contains(gotZone, "M 0 18306 1 8162\nG 1 8038 1 -1\nS\n$") {
		t.Fatalf("zone did not preserve objects and insert deterministic mob:\n%s", gotZone)
	}

	gotMobBytes, err := os.ReadFile(mobPath)
	if err != nil {
		t.Fatal(err)
	}
	gotMobs := string(gotMobBytes)
	if !strings.Contains(gotMobs, "* oracle fixture: Script: cuchi.lua") || !strings.Contains(gotMobs, "Script: other.lua") {
		t.Fatalf("script fixture changed the wrong mob record:\n%s", gotMobs)
	}
}

func TestPrepareOracleDataEmptiesOnlyDisposablePlayerFile(t *testing.T) {
	source := filepath.Join(t.TempDir(), "lib")
	if err := os.MkdirAll(filepath.Join(source, "etc"), 0o750); err != nil {
		t.Fatal(err)
	}
	sourcePlayers := filepath.Join(source, "etc", "players")
	if err := os.WriteFile(sourcePlayers, []byte("existing players"), 0o600); err != nil {
		t.Fatal(err)
	}

	destination := filepath.Join(t.TempDir(), "lib")
	if err := prepareOracleData(source, destination, true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(destination, "etc", "players"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("disposable player file = %q, want empty", got)
	}
	original, err := os.ReadFile(sourcePlayers)
	if err != nil {
		t.Fatal(err)
	}
	if string(original) != "existing players" {
		t.Fatalf("source player file changed to %q", original)
	}
}

func TestPrepareOracleDataPreservesPlayersByDefault(t *testing.T) {
	source := filepath.Join(t.TempDir(), "lib")
	if err := os.MkdirAll(filepath.Join(source, "etc"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "etc", "players"), []byte("existing players"), 0o600); err != nil {
		t.Fatal(err)
	}

	destination := filepath.Join(t.TempDir(), "lib")
	if err := prepareOracleData(source, destination, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(destination, "etc", "players"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "existing players" {
		t.Fatalf("disposable player file = %q, want preserved contents", got)
	}
}

func TestWithFreshMUDEnvFollowsEmptyPlayersFixture(t *testing.T) {
	base := []string{"KEEP=1", "DP_FRESH_MUD=stale", "DP_ALLOW_NO_DB=1"}
	enabled := withFreshMUDEnv(base, true)
	if got := strings.Join(enabled, ","); got != "KEEP=1,DP_FRESH_MUD=1" {
		t.Fatalf("enabled env = %q", got)
	}
	disabled := withFreshMUDEnv(base, false)
	if got := strings.Join(disabled, ","); got != "KEEP=1" {
		t.Fatalf("disabled env = %q", got)
	}
}

// A boot without persistence must not compare: C always has its player file,
// and the store-less fallback silently emptied every saved-player surface
// (DP-1463, DP-1464). Revert proof: drop the guard and a store-less boot
// sails through to the comparison.
func TestRequirePersistenceRejectsStorelessBoot(t *testing.T) {
	for _, marker := range noPersistenceMarkers {
		p := &process{name: "Go port", log: &safeBuffer{}}
		_, _ = p.log.Write([]byte("Database connection failed: " + marker + "\n"))
		err := requirePersistence(p)
		if err == nil {
			t.Fatalf("marker %q was not rejected", marker)
		}
		if !strings.Contains(err.Error(), marker) {
			t.Fatalf("error %q does not name the cause %q", err, marker)
		}
	}
	clean := &process{name: "Go port", log: &safeBuffer{}}
	_, _ = clean.log.Write([]byte("Database connected.\nworld boot complete\n"))
	if err := requirePersistence(clean); err != nil {
		t.Fatalf("clean boot rejected: %v", err)
	}
}

func TestProbeClientsSelectsNamedPeerAndKeepsOtherAudiences(t *testing.T) {
	var primary oraclediff.Conn = &scriptedTestConn{name: "primary"}
	var mortal oraclediff.Conn = &scriptedTestConn{name: "mortal"}
	var observer oraclediff.Conn = &scriptedTestConn{name: "observer"}
	actor, audience := probeClients(primary, map[string]oraclediff.Conn{
		"mortal":   mortal,
		"observer": observer,
	}, "mortal")

	if actor != mortal {
		t.Fatal("named peer was not selected as probe actor")
	}
	if audience["primary"] != primary || audience["observer"] != observer {
		t.Fatalf("audience = %#v, want primary and observer", audience)
	}
	if _, ok := audience["mortal"]; ok {
		t.Fatal("probe actor was also retained as an audience peer")
	}
}

type scriptedTestConn struct {
	name string
}

func (*scriptedTestConn) Send(string) error                                { return nil }
func (*scriptedTestConn) ReadUntilQuiescent(time.Duration) (string, error) { return "", nil }
func (*scriptedTestConn) Close() error                                     { return nil }

func TestAllocatePortsHoldsReservationsOpen(t *testing.T) {
	oracle, whod, goTelnet, goWHOD, goHTTP, err := allocatePorts(context.Background())
	if err != nil {
		t.Fatalf("allocatePorts: %v", err)
	}
	t.Cleanup(func() {
		_ = oracle.Close()
		_ = whod.Close()
		_ = goTelnet.Close()
		_ = goWHOD.Close()
		_ = goHTTP.Close()
	})

	// Regression for the TOCTOU (DP-1262): the returned listeners must still
	// be bound so the ports stay reserved until the caller closes them.
	oraclePort := oracle.Addr().(*net.TCPAddr).Port
	whodPort := whod.Addr().(*net.TCPAddr).Port
	if whodPort != oraclePort+1 {
		t.Fatalf("WHOD port = %d, want oracle+1 (%d)", whodPort, oraclePort+1)
	}
	for _, port := range []int{oraclePort, whodPort, goWHOD.Addr().(*net.TCPAddr).Port, goTelnet.Addr().(*net.TCPAddr).Port, goHTTP.Addr().(*net.TCPAddr).Port} {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			_ = ln.Close()
			t.Errorf("port %d was free while its reservation listener was held open", port)
		}
	}
}

func TestMobileEquipmentFixtureWritesEForLastMob(t *testing.T) {
	for _, target := range []string{"oracle", "port"} {
		t.Run(target, func(t *testing.T) {
			worldDir := t.TempDir()
			zoneDir := filepath.Join(worldDir, "zon")
			if err := os.MkdirAll(zoneDir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(zoneDir, "80.zon")
			zone := "#80\nfixture~\n8199 30 2\nM 0 18301 1 8105\nS\n$\n"
			if err := os.WriteFile(path, []byte(zone), 0o600); err != nil {
				t.Fatal(err)
			}
			pos := 16
			fixture := oraclediff.MobObjectFixture{MobVNum: 18301, ObjectVNum: 12120, MaxExisting: 1, ZoneNumber: 80, WearPosition: &pos}
			if err := applyMobObjectFixtures(worldDir, []oraclediff.MobObjectFixture{fixture}); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), "M 0 18301 1 8105\nE 1 12120 1 16\nS") {
				t.Fatalf("fixture failed to append exact M/E reset: %s", data)
			}
			zone = strings.Replace(zone, "\nS", "\nM 0 18302 1 8105\nS", 1)
			if err := os.WriteFile(path, []byte(zone), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := applyMobObjectFixtures(worldDir, []oraclediff.MobObjectFixture{fixture}); err == nil {
				t.Fatal("equipment fixture accepted a different last M")
			}
		})
	}
}

func TestIsHollowPromptStep(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		command      string
		audience     string
		oracleRaw    string
		goRaw        string
		oracleBefore string
		goBefore     string
		want         bool
	}{
		{
			name:         "c_empty_go_prompt_only_actor",
			command:      "look",
			audience:     "actor",
			oracleRaw:    "",
			goRaw:        "< 100H 100M 100V > ",
			oracleBefore: "\n",
			goBefore:     "<PROMPT>\n",
			want:         true,
		},
		{
			name:         "go_empty_c_prompt_only_actor_dp1526",
			command:      "score",
			audience:     "actor",
			oracleRaw:    "\r\n",
			goRaw:        "",
			oracleBefore: "\n",
			goBefore:     "\n",
			want:         true,
		},
		{
			name:         "directed_peer_actor_hollow",
			command:      "send:mortal look",
			audience:     "mortal",
			oracleRaw:    "",
			goRaw:        "< 100H 100M 100V > ",
			oracleBefore: "\n",
			goBefore:     "<PROMPT>\n",
			want:         true,
		},
		{
			name:         "non_actor_observer_ignored",
			command:      "look",
			audience:     "observer",
			oracleRaw:    "",
			goRaw:        "< 100H 100M 100V > ",
			oracleBefore: "\n",
			goBefore:     "<PROMPT>\n",
			want:         false,
		},
		{
			name:         "dpclock_pulse_ignored",
			command:      "~dpclock pulse 20",
			audience:     "actor",
			oracleRaw:    "",
			goRaw:        "< 100H 100M 100V > ",
			oracleBefore: "\n",
			goBefore:     "<PROMPT>\n",
			want:         false,
		},
		{
			name:         "real_output_with_reconciled_prompt_not_hollow",
			command:      "look",
			audience:     "actor",
			oracleRaw:    "Temple Square\r\n",
			goRaw:        "Temple Square\r\n< 100H 100M 100V > ",
			oracleBefore: "Temple Square\n",
			goBefore:     "Temple Square\n<PROMPT>\n",
			want:         false,
		},
		{
			name:         "both_empty_not_prompt_reconciled",
			command:      "look",
			audience:     "actor",
			oracleRaw:    "",
			goRaw:        "",
			oracleBefore: "\n",
			goBefore:     "\n",
			want:         false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			oracleAfter, goAfter := oraclediff.ReconcilePromptFrames(tc.oracleBefore, tc.goBefore)
			got := isHollowPromptStep(tc.command, tc.audience, tc.oracleRaw, tc.goRaw, tc.oracleBefore, tc.goBefore, oracleAfter, goAfter)
			if got != tc.want {
				t.Fatalf("isHollowPromptStep(%q, %q, %q, %q) = %v, want %v (after: %q, %q)",
					tc.command, tc.audience, tc.oracleBefore, tc.goBefore, got, tc.want, oracleAfter, goAfter)
			}
		})
	}
}
