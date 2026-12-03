package oraclediff

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const enterStep = "<ENTER>"

const enterGameStep = "1"

const pulseControl = "~dpclock pulse "

// spaceMarker expands to one literal space inside a step line. The parser
// trims every line, so trailing spaces (and leading runs) cannot be written
// directly; a marker keeps them exact. Ordinary lines are untouched.
const spaceMarker = "<SP>"

// beginningOfTime mirrors src/db.c:417 for fixed-time validation.
const beginningOfTime = 650336715

// Scenario is a split differential script: per-server setup (not diffed) plus
// a shared probe (diffed block-by-block).
type Scenario struct {
	Name        string
	SetupOracle []string
	SetupPort   []string
	// ReloginOracle and ReloginPort are the login lines each server needs for
	// a returning character, played by ReloginStep.
	ReloginOracle []string
	ReloginPort   []string
	Warmup        []string
	Probe         []string
	ProbeActor    string
	// PeerDrop names one passive peer whose TCP connection is closed after
	// setup/warmup and before the compared probe. The character remains in the
	// live-world lifecycle, which exposes C's linkless descriptor branches.
	PeerDrop            string
	Peers               map[string]*PeerSetup
	MiscFiles           []MiscFileFixture
	FaultFixtures       []FaultFixture
	Fixtures            []ObjectFixture
	ObjectSpawns        []ObjectSpawnFixture
	MobFixtures         []MobFixture
	ZoneCommandFixtures []ZoneCommandFixture
	MobObjectFixtures   []MobObjectFixture
	MobAffFixtures      []MobAffFixture
	MobFlagFixtures     []MobFlagFixture
	ObjIndexFixtures    []ObjIndexFixture
	WldIndexFixtures    []WldIndexFixture
	QuietZones          []int
	QuietAllMobs        bool
	EmptyPlayers        bool
	// SeedPlayer seeds the port's player store with C's shipped first player
	// (Testor, player ID 1) before boot, so both engines log in an existing
	// player and neither side rolls character-creation draws. Mutually
	// exclusive with empty-players.
	SeedPlayer bool
	// FixedTime pins the boot calendar on both engines to this DP_FIXED_TIME
	// unix timestamp (0 keeps the harness default). Calendar-boundary
	// scenarios boot one or two mud hours before a rollover instead of
	// pumping there from the default date.
	FixedTime        int64
	ScriptlessMobIDs []int
	ForceLoadVNums   []int
	RoomExitFixtures []RoomExitFixture
	RoomFlagFixtures []RoomFlagFixture
	RoomSectors      []RoomSectorFixture
	RoomScripts      []RoomScriptFixture
	HouseControls    []HouseControlFixture
	ClanRecords      []ClanRecordFixture
	ScriptTwin       *ScriptTwinFixture
	// LuaScripts are files written into both servers' script trees, and
	// MobScripts attach a script to a mobile prototype in both worlds. With
	// them a scenario certifies a Lua binding that no script C ships calls.
	LuaScripts []LuaScriptFixture
	MobScripts []MobScriptFixture
	// SkipSetupSettle leaves the frozen clock untouched after character
	// creation. Focused vehicles use this when a spawned autonomous mob must
	// survive until a later warmup command places the actor beside it.
	SkipSetupSettle bool
	// KeepANSI compares probe blocks with ANSI escapes intact (NormalizeKeepANSI)
	// instead of stripping them. It is the raw-byte proof mode for C surfaces
	// whose embedded colors are player-facing bytes, such as OLC menus colored
	// through get_char_cols. Scenarios using it must keep every probe block
	// inside that surface: colored prompts and vitals outside it are masked by
	// rules that expect ANSI already stripped.
	KeepANSI bool
	// KeepPrompts compares the captured telnet text bytes without Tier-1
	// normalization. Use only focused prompt scenarios: the ordinary normalizer
	// discards prompt lines, trailing spaces, and line-ending distinctions.
	KeepPrompts bool
	// EntryPromptOnly compares the final newline run and simple command prompt
	// of an un-settled creation transcript. Earlier entry text has separate
	// coverage and can contain unrelated raw-byte gaps.
	EntryPromptOnly bool
	// DiffSetup diffs the primary client's whole setup transcript (the
	// character-creation dialogue) as one normalized block, instead of
	// draining it. Set by the [creation:oracle]/[creation:port] sections,
	// whose keystrokes still feed the ordinary setup machinery.
	DiffSetup bool
	// CompareClose renders CloseMarker into every probe block whose read
	// observed the server closing that transport. A server-initiated
	// disconnect is otherwise invisible to the diff: an empty block and a
	// closed block look identical. Opt in with the `compare-close` fixture.
	CompareClose bool
	// AllowSetupRefusal opts the scenario's [warmup] out of the
	// setup-refusal gate (DP-1456): a warmup step may legitimately be
	// refused on both engines. The parser only accepts the directive when
	// the scenario also carries a "# setup-refusal-reason:" comment, kept
	// verbatim in SetupRefusalReason.
	AllowSetupRefusal  bool
	SetupRefusalReason string
	// ProbeSetupRefusalReasons maps exact setup-shaped [probe] step text to
	// its documented reason for intentionally expecting a C refusal (DP-1597).
	// Parsed from one or more "# probe-setup-refusal-reason: \"<step>\": <why>"
	// lines. Whole-file opt-outs are rejected at parse time so a scenario that
	// tests one intentional refusal cannot hide an unrelated broken setup step.
	ProbeSetupRefusalReasons map[string]string
}

// PeerSetup describes a passive client that remains connected while the
// primary actor runs the probe. This lets a scenario compare per-recipient
// room messages, including TO_VICT and TO_NOTVICT output.
type PeerSetup struct {
	SetupOracle []string
	SetupPort   []string
}

// MiscFileFixture is an identical numbered LF text file in disposable lib/misc.
type MiscFileFixture struct {
	Name  string
	Lines int
	Text  string
}

// FaultFixture is one opt-in fault-injection verb
// (docs/design/fault-injection-fixture.md). It mutates both engines'
// disposable harness trees so the C oracle and the Go port observe the same
// unreadable or corrupt state.
type FaultFixture struct {
	Verb   string // fault-dir, fault-corrupt-mail, fault-board, fault-crash-file, fault-shop-temper, fault-luaedit
	Target string // logical path (dir), corruption mode (mail), player (crash), shop vnum
	Detail string // malformation (board), temper value (shop)
}

// ScriptTwinFixture describes a direct on-disk twin for a live editor save.
// The oracle vehicle writes Append plus LF through the editor, then the
// harness compares both disposable server files with the directly-written
// expected twin.
type ScriptTwinFixture struct {
	Path   string
	Append string
}

// LuaScriptFixture is a "[lua-script <path>]" section: the section's lines
// (trimmed; blank and #-comment lines dropped) written to <scripts>/<path>
// in both disposable trees. Path is relative to the scripts root, e.g.
// mob/oracle/probe.lua.
type LuaScriptFixture struct {
	Path  string
	Lines []string
}

// MobScriptFixture is "mob-script <vnum> <path> <flags>": the mobile's
// "Script: <path> <flags>" line, which both servers read relative to
// scripts/mob/ with C's MS_* flag mask.
type MobScriptFixture struct {
	MobVNum int
	Path    string
	Flags   int
}

// ObjectFixture identifies an object prototype to turn into an inert scroll in
// each server's disposable world copy. The source world trees are never modified.
type ObjectFixture struct {
	ObjectVNum int
}

// ObjectSpawnFixture adds one object reset command (O 0 vnum max room) to a
// disposable zone file. Used to place deterministic objects in a room for an
// oracle scenario without modifying either source world tree.
type ObjectSpawnFixture struct {
	ObjectVNum  int
	MaxExisting int
	RoomVNum    int
	ZoneNumber  int
}

// MobFixture adds one reset command to a disposable zone file. It is used to
// place deterministic special-procedure actors in an oracle scenario without
// modifying either source world trees.
type MobFixture struct {
	MobVNum     int
	MaxExisting int
	RoomVNum    int
	ZoneNumber  int
}

// ZoneCommandFixture inserts one raw three-argument reset opcode into a
// disposable zone file before its S terminator. It exercises C's imported
// unknown-command handling without editing either source world tree.
type ZoneCommandFixture struct {
	ZoneNumber int
	Command    string
	IfFlag     int
	Arg1       int
	Arg2       int
}

// MobObjectFixture appends a G reset for the last mob reset in a disposable
// zone. It is deliberately paired with spawn-mob in focused vehicles so a
// scenario can populate a known keeper without editing authoritative zones.
type MobObjectFixture struct {
	WearPosition *int // nil: G; otherwise E at this C WEAR_* position
	MobVNum      int
	ObjectVNum   int
	MaxExisting  int
	ZoneNumber   int
}

// MobAffFixture patches a mob prototype's innate affected-by bitmask (the
// flag line's second field) in each server's disposable world copy. C
// read_mobile copies those bits onto every instance, and mag_affects'
// mob-affection gate (magic.c:1387-1394) refuses spells whose bitvector the
// mob carries innately — this fixture is the live vehicle for that gate.
type MobAffFixture struct {
	MobVNum int
	AffMask int
}

// MobFlagFixture sets or clears one action flag on a mob prototype in
// disposable worlds. This is used when an authoritative procedure's authored
// placement flags need a focused two-engine vehicle (for example, enabling a
// registered but dormant MOB_SPEC procedure).
type MobFlagFixture struct {
	MobVNum int
	Flag    string
	Enabled bool
}

// ObjIndexFixture adds one filename to the disposable obj index so the boot
// loader reads an otherwise-unindexed .obj file. Real world vehicles live in
// files the shipped index omits entirely (131.obj's plaid potion casts
// blindness, 58.obj's return scroll casts curse), which made every scenario
// step touching them vacuously fail on BOTH servers.
type ObjIndexFixture struct {
	FileName string
}

// WldIndexFixture adds a world-file filename to the disposable wld/index so
// an otherwise-unindexed authoritative room file can be loaded by both
// engines for a focused oracle vehicle.
type WldIndexFixture struct {
	FileName string
}

// RoomExitFixture replaces every exit on a disposable room with either no
// exits, one explicitly described exit, or all six directions to one room. Keeping this deliberately small
// makes RNG-sensitive movement scenarios deterministic without creating a
// second world-file language inside scenario files.
type RoomExitFixture struct {
	RoomVNum  int
	Direction string
	ToRoom    int
	DoorState int
	Keyword   string
}

// RoomFlagFixture enables or disables one C ROOM_* bit on a disposable room.
type RoomFlagFixture struct {
	RoomVNum int
	Bit      int
	Enabled  bool
}

// RoomSectorFixture replaces the sector type on one disposable room.
type RoomSectorFixture struct {
	RoomVNum int
	Sector   int
}

// RoomScriptFixture replaces one room's R record with a temporary script and
// trigger mask in both disposable worlds.
type RoomScriptFixture struct {
	RoomVNum int
	Path     string
	Flags    int
}

// HouseControlFixture adds one valid player-house record to both disposable
// engines. The C oracle consumes its native binary house-control record while
// the Go port consumes the equivalent JSON record.
type HouseControlFixture struct {
	VNum      int
	Atrium    int
	ExitNum   int
	Owner     int64
	PortOwner int64
	Key       int
	Guests    []int64
}

// ClanRecordFixture adds one clan-table record to both disposable engines.
// The C oracle consumes its native binary clan_rec record while the Go port
// consumes the equivalent data/clans.json record.
type ClanRecordFixture struct {
	ID     int32
	Name   string
	Spells [5]int32
}

// ProbeBlock is one probe command and the raw output it produced.
type ProbeBlock struct {
	Command string
	Output  string
}

// AudienceProbeBlock is one command's output as seen by one connected client.
type AudienceProbeBlock struct {
	Command  string
	Audience string
	Output   string
	// Closed is true when this block's read observed the server closing that
	// transport. Scenario.CompareClose turns it into a CloseMarker line.
	Closed bool
	// PulseBarrier is true when this block was captured by RunPulseWithBarrier
	// (a "~dpclock pulse N" step paired with an "<ENTER>" barrier in one read).
	PulseBarrier bool
	// StartedAtCommandPrompt records whether the actor's connection ended its
	// preceding read at a playing "> " prompt before RunPulseWithBarrier ran.
	StartedAtCommandPrompt bool
	// PreBarrierPromptConfirmed is true when the single-read output contained
	// both a pre-barrier playing prompt after pulse prose and the trailing
	// "<ENTER>" barrier prompt before the duplicate prompt was trimmed.
	PreBarrierPromptConfirmed bool
}

// ParseScenario reads a sectioned scenario file:
//
//	[setup:oracle]      # sent only to the C oracle; not diffed
//	<creation keystrokes…>
//	[setup:port]        # sent only to the Go port; not diffed
//	<creation keystrokes…>
//	[setup:oracle:victim] / [setup:port:victim]
//	<optional passive-client creation keystrokes…>
//	[fixture]
//	inert-scroll 8038         # patch this prototype in disposable worlds only
//	spawn-mob 18306 1 8162 80 # mob, max existing, room, zone file
//	set-mob-aff 18306 128     # mob, innate affected-by bitmask (AFF_* positions)
//	clear-mob-flag 4 RANDZON # clear one action flag in the disposable copy
//	set-mob-flag 14411 SPEC # set one action flag in the disposable copy
//	add-obj-index 131.obj    # load an otherwise-unindexed obj file's prototypes
//	add-wld-index 181.wld    # load an otherwise-unindexed room file
//	spawn-obj 8010 1 8004 80  # object, max existing, room, zone file
//	zone-command 80 X 0 1 2   # raw unknown opcode, inserted before the zone S
//	give-object 12100 12132 1 121 # mob, object, max existing, zone file
//	equip-object 18301 12120 1 16 80 # mob, object, max, C wear slot, zone
//	quiet-zone 80             # suppress mobile resets in a disposable zone
//	quiet-mobs                # suppress mobile resets in every disposable zone
//	seed-player               # seed the port's store with C's shipped Testor
//	fixed-time 650812932      # pin both engines' boot calendar (DP_FIXED_TIME)
//	strip-mob-script 18306    # force native special dispatch in both copies
//	compare-close             # render a <CLOSE> marker where the server closed the transport
//	allow-setup-refusal       # opt [warmup] out of the setup-refusal gate (needs "# setup-refusal-reason:")
//	force-load 4903           # rewrite the prototype load percent to 500% in both copies
//	replace-room-exits 8162 none
//	replace-room-exits 8162 all 8161 0
//	replace-room-exits 8162 north 8161 1 gate
//	set-room-flag 8161 1 on  # ROOM_DEATH
//	set-room-sector 8161 7   # SECT_WATER_NOSWIM
//	house-control 19676 19674 south 1 19604
//	house-control 19676 19674 south 1 0 19604 # optional Go-port owner
//	house-control 8162 8161 north 1 1 19604 guests=1001,1002 # prefilled guest IDs
//	clan-record 17 Wolves 42 0 0 0 0 # id, name, and five C spell slots
//	[warmup]            # shared commands sent and discarded after peer setup
//	get scroll
//	[peer-drop]         # close one named passive peer before [probe]
//	peer
//	[probe]             # sent to BOTH; this is the only diffed section
//	                    # steps may prefix wait-prompt:[<N>:]command or
//	                    # wait-prompt:[<N>:]editor to wait for N occurrences
//	                    # of C's "> " or "] " prompt before starting trailing
//	                    # quiescence (composes with send:<peer>, DP-1592)
//	look
//	look sign
//	quit
//	[probe:victim]      # alternatively, send and diff from a named peer
//
// The probe may also use the <RELOGIN>, <RESTART> and <CRASH> control steps
// (each at most once, none combinable with passive peers): <RELOGIN> closes
// the actor's transport and logs in again; <RESTART> settles, closes, stops
// the engine with SIGINT (escalating to SIGKILL), and starts it again;
// <CRASH> SIGKILLs the engine immediately — no settle, no close, no grace
// window — waits for the exit, restarts it, and logs in again. All three
// need the scenario's [relogin:oracle]/[relogin:port] lines and relog the
// primary client.
//
// Blank lines and lines beginning with # are comments; <ENTER> represents an
// intentional empty command. Inside a step, <SP> expands to one literal
// space, so a step can carry exact interior or trailing spacing (e.g.
// "say hi<SP><SP>" types "say hi  "). Probe setup-refusal reasons quote the
// expanded step text.
func ParseScenario(name string, r io.Reader) (Scenario, error) {
	return parseScenario(name, r, false)
}

// ParseScenarioHead parses a scenario head for lockstep mode: all fixtures,
// setup, relogin, and warmup sections are parsed identically to ParseScenario,
// but an empty [probe] section is permitted because probe steps arrive live
// over stdin.
func ParseScenarioHead(name string, r io.Reader) (Scenario, error) {
	return parseScenario(name, r, true)
}

func parseScenario(name string, r io.Reader, allowEmptyProbe bool) (Scenario, error) {
	sc := Scenario{Name: name, Peers: make(map[string]*PeerSetup)}
	scanner := bufio.NewScanner(r)
	var section *[]string
	fixtureSection := false
	scriptTwinSection := false
	var luaScript *LuaScriptFixture
	peerDropSection := false
	setupRefusalReasonSeen := false
	plainProbeSeen := false
	actorProbeSeen := false
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			// The setup-refusal-reason comment is the mandatory companion of
			// the allow-setup-refusal fixture: an opt-out without a written
			// reason would silently reintroduce the hollow-pass class.
			if reason, ok := strings.CutPrefix(line, "# setup-refusal-reason:"); ok {
				reason = strings.TrimSpace(reason)
				if reason == "" {
					return Scenario{}, fmt.Errorf("scenario %q line %d: empty setup-refusal-reason", name, lineNo)
				}
				sc.SetupRefusalReason = reason
				setupRefusalReasonSeen = true
			}
			if raw, ok := strings.CutPrefix(line, "# probe-setup-refusal-reason:"); ok {
				step, reason, err := parseProbeSetupRefusalReason(raw)
				if err != nil {
					return Scenario{}, fmt.Errorf("scenario %q line %d: %w", name, lineNo, err)
				}
				if sc.ProbeSetupRefusalReasons == nil {
					sc.ProbeSetupRefusalReasons = make(map[string]string)
				}
				if _, dup := sc.ProbeSetupRefusalReasons[step]; dup {
					return Scenario{}, fmt.Errorf("scenario %q line %d: duplicate probe-setup-refusal-reason for step %q", name, lineNo, step)
				}
				sc.ProbeSetupRefusalReasons[step] = reason
			}
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			fixtureSection = false
			scriptTwinSection = false
			peerDropSection = false
			luaScript = nil
			lower := strings.ToLower(line)
			if strings.HasPrefix(lower, "[lua-script ") {
				path := strings.TrimSpace(line[len("[lua-script ") : len(line)-1])
				if !safeScriptPath(path) {
					return Scenario{}, fmt.Errorf("scenario %q line %d: unsafe lua-script path %q", name, lineNo, path)
				}
				sc.LuaScripts = append(sc.LuaScripts, LuaScriptFixture{Path: path})
				luaScript = &sc.LuaScripts[len(sc.LuaScripts)-1]
				section = nil
				continue
			}
			switch lower {
			case "[setup:oracle]":
				section = &sc.SetupOracle
			case "[setup:port]", "[setup:go]":
				section = &sc.SetupPort
			case "[creation:oracle]":
				// Same keystroke stream as [setup:oracle], but the resulting
				// transcript is diffed rather than drained.
				section = &sc.SetupOracle
				sc.DiffSetup = true
			case "[creation:port]", "[creation:go]":
				section = &sc.SetupPort
				sc.DiffSetup = true
			case "[relogin:oracle]":
				section = &sc.ReloginOracle
			case "[relogin:port]", "[relogin:go]":
				section = &sc.ReloginPort
			case "[probe]":
				if actorProbeSeen {
					return Scenario{}, fmt.Errorf("scenario %q line %d: [probe] after [probe:%s]; the parser keeps one probe actor, so the later section would silently retarget the earlier steps — send directed send:<peer> steps from one [probe] instead", name, lineNo, sc.ProbeActor)
				}
				plainProbeSeen = true
				section = &sc.Probe
				sc.ProbeActor = ""
			case "[warmup]":
				section = &sc.Warmup
			case "[fixture]", "[fixtures]":
				section = nil
				fixtureSection = true
			case "[script-twin]":
				section = nil
				scriptTwinSection = true
			case "[peer-drop]":
				section = nil
				peerDropSection = true
			default:
				parts := strings.Split(strings.Trim(lower, "[]"), ":")
				if len(parts) == 2 && parts[0] == "probe" && parts[1] != "" {
					if plainProbeSeen {
						return Scenario{}, fmt.Errorf("scenario %q line %d: [probe:%s] after [probe]; the parser keeps one probe actor, so the later section would silently retarget the earlier steps — send directed send:%s steps from one [probe] instead", name, lineNo, parts[1], parts[1])
					}
					actorProbeSeen = true
					section = &sc.Probe
					sc.ProbeActor = parts[1]
					continue
				}
				if len(parts) != 3 || parts[0] != "setup" || parts[2] == "" {
					return Scenario{}, fmt.Errorf("scenario %q line %d: unknown section %q", name, lineNo, line)
				}
				peer := sc.Peers[parts[2]]
				if peer == nil {
					peer = &PeerSetup{}
					sc.Peers[parts[2]] = peer
				}
				switch parts[1] {
				case "oracle":
					section = &peer.SetupOracle
				case "port", "go":
					section = &peer.SetupPort
				default:
					return Scenario{}, fmt.Errorf("scenario %q line %d: unknown section %q", name, lineNo, line)
				}
			}
			continue
		}
		if luaScript != nil {
			luaScript.Lines = append(luaScript.Lines, line)
			continue
		}
		if scriptTwinSection {
			fields := strings.Fields(line)
			if len(fields) < 2 || sc.ScriptTwin != nil {
				return Scenario{}, fmt.Errorf("scenario %q line %d: invalid script twin %q", name, lineNo, line)
			}
			path := fields[0]
			if strings.HasPrefix(path, "/") || strings.Contains(path, "..") || !strings.HasSuffix(path, ".lua") {
				return Scenario{}, fmt.Errorf("scenario %q line %d: unsafe script twin path %q", name, lineNo, path)
			}
			appendText := strings.TrimSpace(strings.TrimPrefix(line, path))
			if appendText == "" {
				return Scenario{}, fmt.Errorf("scenario %q line %d: empty script twin append", name, lineNo)
			}
			sc.ScriptTwin = &ScriptTwinFixture{Path: path, Append: appendText}
			continue
		}
		if fixtureSection {
			fields := strings.Fields(line)
			if ff, ok := parseFaultFixture(fields); ok {
				sc.FaultFixtures = append(sc.FaultFixtures, ff)
				continue
			} else if len(fields) > 0 && strings.EqualFold(fields[0], "fault-dir") ||
				strings.EqualFold(fields[0], "fault-corrupt-mail") ||
				strings.EqualFold(fields[0], "fault-board") ||
				strings.EqualFold(fields[0], "fault-crash-file") ||
				strings.EqualFold(fields[0], "fault-shop-temper") ||
				strings.EqualFold(fields[0], "fault-luaedit") {
				return Scenario{}, fmt.Errorf("scenario %q line %d: invalid fault fixture", name, lineNo)
			}
			if len(fields) == 6 && strings.EqualFold(fields[0], "zone-command") {
				zoneNumber, zoneErr := strconv.Atoi(fields[1])
				ifFlag, ifErr := strconv.Atoi(fields[3])
				arg1, arg1Err := strconv.Atoi(fields[4])
				arg2, arg2Err := strconv.Atoi(fields[5])
				command := strings.ToUpper(fields[2])
				if zoneErr == nil && ifErr == nil && arg1Err == nil && arg2Err == nil && zoneNumber > 0 && (ifFlag == 0 || ifFlag == 1) && len(command) == 1 && !strings.ContainsRune("MOEPDRLGS*$", rune(command[0])) {
					sc.ZoneCommandFixtures = append(sc.ZoneCommandFixtures, ZoneCommandFixture{ZoneNumber: zoneNumber, Command: command, IfFlag: ifFlag, Arg1: arg1, Arg2: arg2})
					continue
				}
				return Scenario{}, fmt.Errorf("scenario %q line %d: invalid zone-command fixture", name, lineNo)
			}
			if len(fields) >= 4 && fields[0] == "misc-file" {
				count, err := strconv.Atoi(fields[2])
				fileName := fields[1]
				text := strings.Join(fields[3:], " ")
				if err != nil || count < 1 || count > 128 || count*(len(text)+6+(len(text)+5)/255) > 8191 || (fileName != "bugs" && fileName != "ideas" && fileName != "todo" && fileName != "typos") {
					return Scenario{}, fmt.Errorf("scenario %q line %d: invalid misc-file fixture", name, lineNo)
				}
				sc.MiscFiles = append(sc.MiscFiles, MiscFileFixture{Name: fileName, Lines: count, Text: text})
				continue
			}
			if len(fields) == 3 && strings.EqualFold(fields[0], "replace-room-exits") && strings.EqualFold(fields[2], "none") {
				roomVNum, roomErr := strconv.Atoi(fields[1])
				if roomErr == nil && roomVNum > 0 {
					sc.RoomExitFixtures = append(sc.RoomExitFixtures, RoomExitFixture{RoomVNum: roomVNum})
					continue
				}
			}
			if (len(fields) == 5 || len(fields) == 6) && strings.EqualFold(fields[0], "replace-room-exits") {
				roomVNum, roomErr := strconv.Atoi(fields[1])
				toRoom, toErr := strconv.Atoi(fields[3])
				doorState, doorErr := strconv.Atoi(fields[4])
				direction := strings.ToLower(fields[2])
				if roomErr == nil && toErr == nil && doorErr == nil && roomVNum > 0 && toRoom > 0 && doorState >= 0 && doorState <= 2 && validFixtureDirection(direction) {
					fixture := RoomExitFixture{RoomVNum: roomVNum, Direction: direction, ToRoom: toRoom, DoorState: doorState}
					if len(fields) == 6 {
						fixture.Keyword = fields[5]
					}
					sc.RoomExitFixtures = append(sc.RoomExitFixtures, fixture)
					continue
				}
			}
			if len(fields) == 4 && strings.EqualFold(fields[0], "set-room-flag") {
				roomVNum, roomErr := strconv.Atoi(fields[1])
				bit, bitErr := strconv.Atoi(fields[2])
				enabled, enabledOK := parseFixtureToggle(fields[3])
				if roomErr == nil && bitErr == nil && enabledOK && roomVNum > 0 && bit >= 0 && bit < 64 {
					sc.RoomFlagFixtures = append(sc.RoomFlagFixtures, RoomFlagFixture{RoomVNum: roomVNum, Bit: bit, Enabled: enabled})
					continue
				}
			}
			if len(fields) == 3 && strings.EqualFold(fields[0], "set-room-sector") {
				roomVNum, roomErr := strconv.Atoi(fields[1])
				sector, sectorErr := strconv.Atoi(fields[2])
				if roomErr == nil && sectorErr == nil && roomVNum > 0 && sector >= 0 && sector <= 15 {
					sc.RoomSectors = append(sc.RoomSectors, RoomSectorFixture{RoomVNum: roomVNum, Sector: sector})
					continue
				}
			}
			if len(fields) == 4 && strings.EqualFold(fields[0], "room-script") {
				roomVNum, roomErr := strconv.Atoi(fields[1])
				flags, flagsErr := strconv.Atoi(fields[3])
				if roomErr != nil || flagsErr != nil || roomVNum <= 0 || flags <= 0 || !safeScriptPath(fields[2]) {
					return Scenario{}, fmt.Errorf("scenario %q line %d: invalid room-script %q", name, lineNo, line)
				}
				sc.RoomScripts = append(sc.RoomScripts, RoomScriptFixture{RoomVNum: roomVNum, Path: fields[2], Flags: flags})
				continue
			}
			if len(fields) >= 6 && strings.EqualFold(fields[0], "house-control") {
				guestIDs := []int64(nil)
				if strings.HasPrefix(fields[len(fields)-1], "guests=") {
					var guestsErr error
					guestIDs, guestsErr = parseHouseFixtureGuests(strings.TrimPrefix(fields[len(fields)-1], "guests="))
					if guestsErr != nil {
						return Scenario{}, fmt.Errorf("scenario %q line %d: invalid house-control guests: %w", name, lineNo, guestsErr)
					}
					fields = fields[:len(fields)-1]
				}
				if len(fields) != 6 && len(fields) != 7 {
					return Scenario{}, fmt.Errorf("scenario %q line %d: invalid house-control %q", name, lineNo, line)
				}
				vnum, vnumErr := strconv.Atoi(fields[1])
				atrium, atriumErr := strconv.Atoi(fields[2])
				direction := strings.ToLower(fields[3])
				owner, ownerErr := strconv.ParseInt(fields[4], 10, 64)
				portOwner := owner
				var portOwnerErr error
				keyField := 5
				if len(fields) == 7 {
					portOwner, portOwnerErr = strconv.ParseInt(fields[5], 10, 64)
					keyField = 6
				}
				key, keyErr := strconv.Atoi(fields[keyField])
				if vnumErr != nil || atriumErr != nil || ownerErr != nil || portOwnerErr != nil || keyErr != nil || vnum <= 0 || atrium <= 0 || owner <= 0 || portOwner < 0 || key <= 0 || !validFixtureDirection(direction) || fixtureDirectionIndex(direction) < 0 {
					return Scenario{}, fmt.Errorf("scenario %q line %d: invalid house-control %q", name, lineNo, line)
				}
				sc.HouseControls = append(sc.HouseControls, HouseControlFixture{
					VNum: vnum, Atrium: atrium, ExitNum: fixtureDirectionIndex(direction), Owner: owner, PortOwner: portOwner, Key: key, Guests: guestIDs,
				})
				continue
			}
			if len(fields) == 8 && strings.EqualFold(fields[0], "clan-record") {
				id, idErr := strconv.ParseInt(fields[1], 10, 32)
				if idErr != nil || id <= 0 || len(fields[2]) == 0 || len(fields[2]) >= 32 || strings.ContainsRune(fields[2], '\x00') {
					return Scenario{}, fmt.Errorf("scenario %q line %d: invalid clan-record %q", name, lineNo, line)
				}
				fixture := ClanRecordFixture{ID: int32(id), Name: fields[2]}
				for i := range fixture.Spells {
					spell, spellErr := strconv.ParseInt(fields[i+3], 10, 32)
					if spellErr != nil {
						return Scenario{}, fmt.Errorf("scenario %q line %d: invalid clan-record %q", name, lineNo, line)
					}
					fixture.Spells[i] = int32(spell)
				}
				sc.ClanRecords = append(sc.ClanRecords, fixture)
				continue
			}
			if len(fields) == 2 && strings.EqualFold(fields[0], "inert-scroll") {
				objVNum, objErr := strconv.Atoi(fields[1])
				if objErr != nil || objVNum <= 0 {
					return Scenario{}, fmt.Errorf("scenario %q line %d: invalid fixture %q", name, lineNo, line)
				}
				sc.Fixtures = append(sc.Fixtures, ObjectFixture{ObjectVNum: objVNum})
				continue
			}
			if len(fields) == 2 && strings.EqualFold(fields[0], "add-obj-index") {
				name := fields[1]
				if strings.HasSuffix(name, ".obj") && !strings.ContainsRune(name, '/') {
					sc.ObjIndexFixtures = append(sc.ObjIndexFixtures, ObjIndexFixture{FileName: name})
					continue
				}
			}
			if len(fields) == 2 && strings.EqualFold(fields[0], "add-wld-index") {
				name := fields[1]
				if strings.HasSuffix(name, ".wld") && !strings.ContainsRune(name, '/') {
					sc.WldIndexFixtures = append(sc.WldIndexFixtures, WldIndexFixture{FileName: name})
					continue
				}
			}
			if len(fields) == 3 && strings.EqualFold(fields[0], "set-mob-aff") {
				mobVNum, mobErr := strconv.Atoi(fields[1])
				affMask, affErr := strconv.Atoi(fields[2])
				if mobErr == nil && affErr == nil && mobVNum > 0 && affMask > 0 {
					sc.MobAffFixtures = append(sc.MobAffFixtures, MobAffFixture{MobVNum: mobVNum, AffMask: affMask})
					continue
				}
			}
			if len(fields) == 3 && (strings.EqualFold(fields[0], "clear-mob-flag") || strings.EqualFold(fields[0], "set-mob-flag")) {
				mobVNum, mobErr := strconv.Atoi(fields[1])
				flag := strings.ToUpper(fields[2])
				if mobErr == nil && mobVNum > 0 && (flag == "SENTINEL" || flag == "AGGRESSIVE" || flag == "RANDZON" || flag == "SPEC" || flag == "HELPER" || flag == "AGGR24") {
					sc.MobFlagFixtures = append(sc.MobFlagFixtures, MobFlagFixture{MobVNum: mobVNum, Flag: flag, Enabled: strings.EqualFold(fields[0], "set-mob-flag")})
					continue
				}
			}
			if len(fields) == 5 && strings.EqualFold(fields[0], "spawn-mob") {
				values := make([]int, 4)
				valid := true
				for i := range values {
					parsed, parseErr := strconv.Atoi(fields[i+1])
					values[i] = parsed
					if parseErr != nil || values[i] <= 0 {
						valid = false
						break
					}
				}
				if valid {
					sc.MobFixtures = append(sc.MobFixtures, MobFixture{
						MobVNum: values[0], MaxExisting: values[1], RoomVNum: values[2], ZoneNumber: values[3],
					})
					continue
				}
			}
			if len(fields) == 6 && strings.EqualFold(fields[0], "equip-object") {
				values := make([]int, 5)
				valid := true
				for i := range values {
					parsed, err := strconv.Atoi(fields[i+1])
					values[i] = parsed
					if err != nil || i != 3 && parsed <= 0 || i == 3 && (parsed < 0 || parsed >= 22) {
						valid = false
						break
					}
				}
				if valid {
					position := values[3]
					sc.MobObjectFixtures = append(sc.MobObjectFixtures, MobObjectFixture{MobVNum: values[0], ObjectVNum: values[1], MaxExisting: values[2], WearPosition: &position, ZoneNumber: values[4]})
					continue
				}
			}
			if len(fields) == 5 && strings.EqualFold(fields[0], "give-object") {
				values := make([]int, 4)
				valid := true
				for i := range values {
					parsed, parseErr := strconv.Atoi(fields[i+1])
					values[i] = parsed
					if parseErr != nil || values[i] <= 0 {
						valid = false
						break
					}
				}
				if valid {
					sc.MobObjectFixtures = append(sc.MobObjectFixtures, MobObjectFixture{
						MobVNum: values[0], ObjectVNum: values[1], MaxExisting: values[2], ZoneNumber: values[3],
					})
					continue
				}
			}
			if len(fields) == 5 && strings.EqualFold(fields[0], "spawn-obj") {
				values := make([]int, 4)
				valid := true
				for i := range values {
					parsed, parseErr := strconv.Atoi(fields[i+1])
					values[i] = parsed
					if parseErr != nil || values[i] < 0 {
						valid = false
						break
					}
				}
				if valid && values[0] > 0 && values[1] > 0 && values[2] > 0 && values[3] >= 0 {
					sc.ObjectSpawns = append(sc.ObjectSpawns, ObjectSpawnFixture{
						ObjectVNum: values[0], MaxExisting: values[1], RoomVNum: values[2], ZoneNumber: values[3],
					})
					continue
				}
			}
			if len(fields) == 2 && strings.EqualFold(fields[0], "quiet-zone") {
				zoneNumber, zoneErr := strconv.Atoi(fields[1])
				if zoneErr == nil && zoneNumber > 0 {
					sc.QuietZones = append(sc.QuietZones, zoneNumber)
					continue
				}
			}
			// Accepted as a no-op: every scenario now boots with a real player
			// store, so the old opt-in fixture is the default (DP-1463/DP-1464).
			if len(fields) == 1 && strings.EqualFold(fields[0], "live-store") {
				continue
			}
			if len(fields) == 1 && strings.EqualFold(fields[0], "quiet-mobs") {
				sc.QuietAllMobs = true
				continue
			}
			if len(fields) == 1 && strings.EqualFold(fields[0], "empty-players") {
				sc.EmptyPlayers = true
				continue
			}
			if len(fields) == 1 && strings.EqualFold(fields[0], "seed-player") {
				sc.SeedPlayer = true
				continue
			}
			if len(fields) == 2 && strings.EqualFold(fields[0], "fixed-time") {
				secs, timeErr := strconv.ParseInt(fields[1], 10, 64)
				// mud_time_passed counts mud hours from beginning_of_time
				// (src/db.c:417), so an earlier pin yields a negative
				// calendar no scenario wants.
				if timeErr != nil || secs < beginningOfTime {
					return Scenario{}, fmt.Errorf("scenario %q line %d: fixed-time %q is not a unix timestamp at or after %d", name, lineNo, fields[1], beginningOfTime)
				}
				sc.FixedTime = secs
				continue
			}
			if len(fields) == 1 && strings.EqualFold(fields[0], "no-settle") {
				sc.SkipSetupSettle = true
				continue
			}
			if len(fields) == 1 && strings.EqualFold(fields[0], "keep-ansi") {
				sc.KeepANSI = true
				continue
			}
			if len(fields) == 1 && strings.EqualFold(fields[0], "keep-prompts") {
				sc.KeepPrompts = true
				continue
			}
			if len(fields) == 1 && strings.EqualFold(fields[0], "compare-close") {
				sc.CompareClose = true
				continue
			}
			if len(fields) == 1 && strings.EqualFold(fields[0], "allow-setup-refusal") {
				sc.AllowSetupRefusal = true
				continue
			}
			if len(fields) == 1 && strings.EqualFold(fields[0], "entry-prompt") {
				sc.EntryPromptOnly = true
				continue
			}
			if len(fields) == 4 && strings.EqualFold(fields[0], "mob-script") {
				mobVNum, vnumErr := strconv.Atoi(fields[1])
				flags, flagErr := strconv.Atoi(fields[3])
				if vnumErr != nil || flagErr != nil || mobVNum <= 0 || flags <= 0 || !safeScriptPath(fields[2]) {
					return Scenario{}, fmt.Errorf("scenario %q line %d: invalid mob-script %q", name, lineNo, line)
				}
				sc.MobScripts = append(sc.MobScripts, MobScriptFixture{MobVNum: mobVNum, Path: fields[2], Flags: flags})
				continue
			}
			if len(fields) == 2 && strings.EqualFold(fields[0], "strip-mob-script") {
				mobVNum, mobErr := strconv.Atoi(fields[1])
				if mobErr == nil && mobVNum > 0 {
					sc.ScriptlessMobIDs = append(sc.ScriptlessMobIDs, mobVNum)
					continue
				}
			}
			if len(fields) == 2 && strings.EqualFold(fields[0], "force-load") {
				objVNum, objErr := strconv.Atoi(fields[1])
				if objErr == nil && objVNum > 0 {
					sc.ForceLoadVNums = append(sc.ForceLoadVNums, objVNum)
					continue
				}
			}
			return Scenario{}, fmt.Errorf("scenario %q line %d: invalid fixture %q", name, lineNo, line)
		}
		if peerDropSection {
			if sc.PeerDrop != "" {
				return Scenario{}, fmt.Errorf("scenario %q line %d: duplicate peer-drop", name, lineNo)
			}
			if len(strings.Fields(line)) != 1 {
				return Scenario{}, fmt.Errorf("scenario %q line %d: invalid peer-drop %q", name, lineNo, line)
			}
			sc.PeerDrop = line
			continue
		}
		if section == nil {
			return Scenario{}, fmt.Errorf("scenario %q line %d: command %q before any [section]", name, lineNo, line)
		}
		if line == enterStep {
			line = ""
		} else {
			// <SP> expands to one literal space, so a step can end with
			// the trailing spaces C's command_interpreter would see.
			// Applied after section/fixture parsing: directives never
			// expand, and marker-free lines are byte-identical.
			line = strings.ReplaceAll(line, spaceMarker, " ")
		}
		*section = append(*section, line)
	}
	if err := scanner.Err(); err != nil {
		return Scenario{}, fmt.Errorf("read scenario: %w", err)
	}
	if len(sc.Probe) == 0 && !sc.DiffSetup && !allowEmptyProbe {
		return Scenario{}, fmt.Errorf("scenario %q has no [probe] steps", name)
	}
	if sc.EntryPromptOnly && (!sc.DiffSetup || !sc.SkipSetupSettle || !sc.KeepPrompts) {
		return Scenario{}, fmt.Errorf("scenario %q: entry-prompt requires creation, no-settle, and keep-prompts", name)
	}
	if sc.SeedPlayer && sc.EmptyPlayers {
		return Scenario{}, fmt.Errorf("scenario %q: seed-player and empty-players are mutually exclusive", name)
	}
	if sc.AllowSetupRefusal && !setupRefusalReasonSeen {
		return Scenario{}, fmt.Errorf("scenario %q: allow-setup-refusal requires a \"# setup-refusal-reason:\" comment", name)
	}
	for _, step := range sc.Warmup {
		if _, _, _, err := parsePromptWait(step); err != nil {
			return Scenario{}, fmt.Errorf("scenario %q warmup %q: %w", name, step, err)
		}
	}
	restartCount := 0
	crashCount := 0
	for _, step := range sc.Probe {
		if _, _, _, err := parsePromptWait(step); err != nil {
			return Scenario{}, fmt.Errorf("scenario %q probe %q: %w", name, step, err)
		}
		if step == ReloginStep || step == RestartStep || step == CrashStep {
			if len(sc.ReloginOracle) == 0 || len(sc.ReloginPort) == 0 {
				return Scenario{}, fmt.Errorf("scenario %q uses %s without both [relogin:oracle] and [relogin:port]", name, step)
			}
			if sc.ProbeActor != "" {
				return Scenario{}, fmt.Errorf("scenario %q: %s relogs the primary client, not probe actor %q", name, step, sc.ProbeActor)
			}
		}
		if step == RestartStep {
			restartCount++
		}
		if step == CrashStep {
			crashCount++
		}
	}
	if restartCount > 0 && crashCount > 0 {
		return Scenario{}, fmt.Errorf("scenario %q uses both %s and %s; the actor connection wraps either a restarter or a crasher, not both", name, RestartStep, CrashStep)
	}
	if restartCount > 1 {
		return Scenario{}, fmt.Errorf("scenario %q uses %s %d times; a probe may restart once, because each engine is bounced inside its own pass and a second restart would replay the durable effects of the first pass's post-restart commands", name, RestartStep, restartCount)
	}
	if crashCount > 1 {
		return Scenario{}, fmt.Errorf("scenario %q uses %s %d times; a probe may crash once, because each engine is killed inside its own pass and a second crash would replay the durable effects of the first pass's post-crash commands", name, CrashStep, crashCount)
	}
	if (restartCount > 0 || crashCount > 0) && len(sc.Peers) > 0 {
		return Scenario{}, fmt.Errorf("scenario %q combines %s/%s with passive peers; bouncing an engine closes every connection to it, so a peer's later audience blocks could not be captured", name, RestartStep, CrashStep)
	}
	if sc.ProbeActor != "" {
		if _, ok := sc.Peers[sc.ProbeActor]; !ok {
			return Scenario{}, fmt.Errorf("scenario %q probe actor %q is not a configured peer", name, sc.ProbeActor)
		}
	}
	if sc.PeerDrop != "" {
		if _, ok := sc.Peers[sc.PeerDrop]; !ok {
			return Scenario{}, fmt.Errorf("scenario %q peer-drop target %q is not a configured peer", name, sc.PeerDrop)
		}
	}
	return sc, nil
}

func fixtureDirectionIndex(direction string) int {
	switch direction {
	case "north":
		return 0
	case "east":
		return 1
	case "south":
		return 2
	case "west":
		return 3
	case "up":
		return 4
	case "down":
		return 5
	default:
		return -1
	}
}

func validFixtureDirection(direction string) bool {
	switch direction {
	case "north", "east", "south", "west", "up", "down", "all":
		return true
	default:
		return false
	}
}

func parseHouseFixtureGuests(value string) ([]int64, error) {
	const maxHouseGuests = 50
	if value == "" {
		return nil, fmt.Errorf("guest ID list is empty")
	}
	parts := strings.Split(value, ",")
	if len(parts) > maxHouseGuests {
		return nil, fmt.Errorf("guest ID list has %d entries; maximum is %d", len(parts), maxHouseGuests)
	}
	guests := make([]int64, 0, len(parts))
	seen := make(map[int64]struct{}, len(parts))
	for _, part := range parts {
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid guest ID %q", part)
		}
		if _, ok := seen[id]; ok {
			return nil, fmt.Errorf("duplicate guest ID %d", id)
		}
		seen[id] = struct{}{}
		guests = append(guests, id)
	}
	return guests, nil
}

func parseFixtureToggle(value string) (bool, bool) {
	switch strings.ToLower(value) {
	case "on", "true", "1":
		return true, true
	case "off", "false", "0":
		return false, true
	default:
		return false, false
	}
}

// FaultControlPrefix marks a probe step as a harness-only fault verb: the
// driver applies it to both engines' trees and never sends it to an engine.
const FaultControlPrefix = "~fault"

// parseFaultFixture recognizes the opt-in fault verbs:
//
//	fault-dir <logical>                     (object_idlist | mail | misc/bugs)
//	fault-corrupt-mail <unaligned|bad-header>
//	fault-board <object-vnum> <malformation>
//	fault-crash-file <player>
//	fault-luaedit <delete|write>
func parseFaultFixture(fields []string) (FaultFixture, bool) {
	if len(fields) < 2 {
		return FaultFixture{}, false
	}
	switch strings.ToLower(fields[0]) {
	case "fault-dir":
		if len(fields) == 2 && (fields[1] == "object_idlist" || fields[1] == "mail" || fields[1] == "misc/bugs") {
			return FaultFixture{Verb: "fault-dir", Target: fields[1]}, true
		}
	case "fault-corrupt-mail":
		if len(fields) == 2 && (fields[1] == "unaligned" || fields[1] == "bad-header") {
			return FaultFixture{Verb: "fault-corrupt-mail", Target: fields[1]}, true
		}
	case "fault-board":
		if len(fields) == 3 {
			if _, err := strconv.Atoi(fields[1]); err == nil {
				switch fields[2] {
				case "empty-message-valid-slot", "empty-message-huge-slot", "nul-heading":
					return FaultFixture{Verb: "fault-board", Target: fields[1], Detail: fields[2]}, true
				}
			}
		}
	case "fault-crash-file":
		if len(fields) == 2 {
			return FaultFixture{Verb: "fault-crash-file", Target: fields[1]}, true
		}
	case "fault-shop-temper":
		if len(fields) == 3 {
			if vnum, err := strconv.Atoi(fields[1]); err == nil && vnum > 0 {
				if temper, temperErr := strconv.Atoi(fields[2]); temperErr == nil && temper >= 0 && temper <= 10 {
					return FaultFixture{Verb: "fault-shop-temper", Target: fields[1], Detail: fields[2]}, true
				}
			}
		}
	case "fault-luaedit":
		if len(fields) == 2 && (fields[1] == "delete" || fields[1] == "write") {
			return FaultFixture{Verb: "fault-luaedit", Target: fields[1]}, true
		}
	}
	return FaultFixture{}, false
}

// WarmupPolicy configures RunWarmup's setup-refusal gate (DP-1456).
type WarmupPolicy struct {
	// Capture retains warmup evidence before checking refusals, including opt-outs.
	Capture func([]AudienceProbeBlock) error
	// Engine names the engine whose warmup is being played ("c" or "go") in
	// the setup-refused error, so a census FAIL row attributes the refusal.
	Engine string
	// AllowSetupRefusal skips the gate. It is the [fixture]
	// allow-setup-refusal opt-out, which the parser only accepts together
	// with a "# setup-refusal-reason:" comment.
	AllowSetupRefusal bool
}

// RunWarmup plays shared commands after every client has completed setup,
// discards their output as comparison material, and checks the sender's
// output of every step against C's setup refusal strings. A warmup step
// answered with a refusal failed to configure what it claims — if both
// engines refuse identically the probe would compare two unconfigured worlds
// and pass hollow, so the first refusal fails the run. It is useful for
// acquiring disposable fixtures before the first compared probe command.
func RunWarmup(primary Conn, peers map[string]Conn, steps []string, quiescence time.Duration, policy WarmupPolicy) error {
	if len(steps) == 0 {
		return nil
	}
	blocks, err := RunAudienceProbe(primary, peers, steps, quiescence)
	if err != nil {
		return err
	}
	if policy.Capture != nil {
		if err := policy.Capture(blocks); err != nil {
			return fmt.Errorf("retain warmup evidence: %w", err)
		}
	}
	if policy.AllowSetupRefusal {
		return nil
	}
	return checkWarmupRefusals(steps, blocks, len(peers), policy.Engine)
}

// RunAudienceProbe plays commands through the primary actor and captures the
// resulting output separately for the actor and every passive peer. A directed
// step of the form send:<peer> <line> sends the line to that named peer and
// captures the primary plus all other peers as its audience. This is used by
// multi-descriptor vehicles whose C behavior depends on which connection owns
// the next input line.
func RunAudienceProbe(primary Conn, peers map[string]Conn, probe []string, quiescence time.Duration) ([]AudienceProbeBlock, error) {
	return RunAudienceProbeHooked(primary, peers, probe, quiescence, nil)
}

// RunAudienceProbeHooked is RunAudienceProbe with an optional callback that
// runs after each probe step's output (actor and audience) has been read. The
// draw-parity mode uses it to record how many RNG draws each step consumed.
func RunAudienceProbeHooked(primary Conn, peers map[string]Conn, probe []string, quiescence time.Duration, afterStep func(index int, step string)) ([]AudienceProbeBlock, error) {
	return runAudienceProbe(primary, peers, probe, quiescence, ProbeOptions{AfterStep: afterStep})
}

// ProbeOptions configures RunAudienceProbeWithOptions.
type ProbeOptions struct {
	AfterStep func(index int, step string)
	Fault     func(step string) error
	QuietMobs bool
}

// RunAudienceProbeWithOptions runs a probe with explicit ProbeOptions.
func RunAudienceProbeWithOptions(primary Conn, peers map[string]Conn, probe []string, quiescence time.Duration, opts ProbeOptions) ([]AudienceProbeBlock, error) {
	return runAudienceProbe(primary, peers, probe, quiescence, opts)
}

func runAudienceProbe(primary Conn, peers map[string]Conn, probe []string, quiescence time.Duration, opts ProbeOptions) ([]AudienceProbeBlock, error) {
	blocks := make([]AudienceProbeBlock, 0, len(probe)*(len(peers)+1))
	for i := 0; i < len(probe); i++ {
		step := probe[i]
		// When an actor "~dpclock pulse N" step is immediately followed by an
		// "<ENTER>" ("") barrier step, read the pair once through
		// RunPulseWithBarrier so batch replay uses the exact same single-read
		// barrier path as interactive lockstep and cannot split slow pulse
		// output across the two steps.
		if i+1 < len(probe) && probe[i+1] == "" {
			if pulses, ok := bareActorPulseCount(step); ok {
				mayClose := i+1 == len(probe)-1 || probe[i+2] == ReloginStep || probe[i+2] == RestartStep || probe[i+2] == CrashStep
				pulseBlk, barrierBlk, err := RunPulseWithBarrier(primary, pulses, quiescence, opts.QuietMobs)
				if err != nil {
					return blocks, fmt.Errorf("probe step %d %q: %w", i+1, step, err)
				}
				pulseBlk.Command = step
				blocks = append(blocks, pulseBlk)
				peerBlocks, peerErr := readAudiencePeers(peers, step, i, quiescence, mayClose)
				blocks = append(blocks, peerBlocks...)
				if peerErr != nil {
					return blocks, peerErr
				}
				if opts.AfterStep != nil {
					opts.AfterStep(i, step)
				}
				var bBlk AudienceProbeBlock
				if barrierBlk != nil {
					bBlk = *barrierBlk
				} else {
					bBlk = AudienceProbeBlock{Command: "", Audience: "actor", Closed: connObservedClose(primary)}
				}
				blocks = append(blocks, bBlk)
				blocks = append(blocks, emptyAudiencePeerBlocks(peers, "")...)
				if opts.AfterStep != nil {
					opts.AfterStep(i+1, "")
				}
				i++
				continue
			}
		}
		// The connection may close at the last step, or just before a relogin
		// or restart (a quit that ends the session); either is the scenario's
		// intent.
		mayClose := i == len(probe)-1 || probe[i+1] == ReloginStep || probe[i+1] == RestartStep || probe[i+1] == CrashStep
		stepBlocks, err := RunSingleAudienceProbeStep(primary, peers, step, i, mayClose, quiescence, opts)
		blocks = append(blocks, stepBlocks...)
		if err != nil {
			return blocks, err
		}
	}
	return blocks, nil
}

func bareActorPulseCount(step string) (int, bool) {
	if strings.HasPrefix(step, "wait-prompt:") || strings.HasPrefix(step, "send:") {
		return 0, false
	}
	return pulseControlCount(step)
}

func pulseControlCount(step string) (int, bool) {
	trimmed := strings.TrimSpace(step)
	if !strings.HasPrefix(trimmed, pulseControl) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(trimmed, pulseControl)))
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func emptyAudiencePeerBlocks(audience map[string]Conn, step string) []AudienceProbeBlock {
	if len(audience) == 0 {
		return nil
	}
	peerNames := make([]string, 0, len(audience))
	for name := range audience {
		peerNames = append(peerNames, name)
	}
	sort.Strings(peerNames)
	out := make([]AudienceProbeBlock, 0, len(peerNames))
	for _, name := range peerNames {
		out = append(out, AudienceProbeBlock{
			Command:  step,
			Audience: name,
			Closed:   connObservedClose(audience[name]),
		})
	}
	return out
}

// RunSingleAudienceProbeStep executes one probe step against primary and its
// passive audience peers. Both batch census scenarios (via runAudienceProbe)
// and interactive lockstep sessions call this function so step execution,
// prompt waits, pulse wait extensions, relogin/restart/crash hooks, and
// audience draining share one code path.
func RunSingleAudienceProbeStep(primary Conn, peers map[string]Conn, step string, stepIdx int, mayClose bool, quiescence time.Duration, opts ProbeOptions) ([]AudienceProbeBlock, error) {
	if opts.Fault != nil && strings.HasPrefix(step, FaultControlPrefix+" ") {
		if err := opts.Fault(step); err != nil {
			return nil, fmt.Errorf("probe step %d %q: %w", stepIdx+1, step, err)
		}
		blocks := []AudienceProbeBlock{{Command: step}}
		if opts.AfterStep != nil {
			opts.AfterStep(stepIdx, step)
		}
		return blocks, nil
	}
	var output string
	target, targetName, audience := primary, "actor", peers
	switch step {
	case ReloginStep:
		relogger, ok := primary.(Relogger)
		if !ok {
			return nil, fmt.Errorf("probe step %d: %w", stepIdx+1, errNoRelogin)
		}
		transcript, err := relogger.Relogin(quiescence)
		if err != nil {
			return nil, fmt.Errorf("probe step %d relogin: %w\ntranscript so far:\n%s", stepIdx+1, err, transcript)
		}
		output = transcript
	case RestartStep:
		restarter, ok := primary.(Restarter)
		if !ok {
			return nil, fmt.Errorf("probe step %d: %w", stepIdx+1, errNoRestart)
		}
		transcript, err := restarter.Restart(quiescence)
		if err != nil {
			return nil, fmt.Errorf("probe step %d restart: %w\ntranscript so far:\n%s", stepIdx+1, err, transcript)
		}
		output = transcript
	case CrashStep:
		crasher, ok := primary.(Crasher)
		if !ok {
			return nil, fmt.Errorf("probe step %d: %w", stepIdx+1, errNoCrash)
		}
		transcript, err := crasher.Crash(quiescence)
		if err != nil {
			return nil, fmt.Errorf("probe step %d crash: %w\ntranscript so far:\n%s", stepIdx+1, err, transcript)
		}
		output = transcript
	default:
		promptSuffix, promptCount, innerStep, err := parsePromptWait(step)
		if err != nil {
			return nil, fmt.Errorf("probe step %d %q: %w", stepIdx+1, step, err)
		}
		var sendLine string
		target, targetName, audience, sendLine, err = resolveAudienceProbeTarget(primary, peers, innerStep)
		if err != nil {
			return nil, fmt.Errorf("probe step %d %q: %w", stepIdx+1, step, err)
		}
		if err := target.Send(sendLine); err != nil {
			return nil, fmt.Errorf("probe step %d send %q: %w", stepIdx+1, step, err)
		}
		restoreWait := extendPulseFirstByteWait(target, sendLine, opts.QuietMobs)
		if pulses, isPulse := pulseControlCount(sendLine); isPulse {
			if promptSuffix != "" {
				output, err = readConnUntilPrompt(target, quiescence, max(promptWaitMax, PulseDrainTimeout(pulses)), promptSuffix, promptCount)
			} else {
				output, err = readConnUntilPrompt(target, quiescence, PulseDrainTimeout(pulses), pulseStateAckPrompt, 1)
			}
			output = stripPulseStateMarkers(output)
		} else if promptSuffix != "" {
			output, err = readConnUntilPrompt(target, quiescence, promptWaitMax, promptSuffix, promptCount)
		} else {
			output, err = target.ReadUntilQuiescent(quiescence)
		}
		restoreWait()
		if err != nil && (!mayClose || !errors.Is(err, io.EOF)) {
			return nil, fmt.Errorf("probe step %d read actor after %q: %w\noutput so far:\n%s", stepIdx+1, step, err, output)
		}
		step = innerStep
	}
	blocks := make([]AudienceProbeBlock, 0, 1+len(audience))
	blocks = append(blocks, AudienceProbeBlock{Command: step, Audience: targetName, Output: output, Closed: connObservedClose(target)})

	peerBlocks, peerErr := readAudiencePeers(audience, step, stepIdx, quiescence, mayClose)
	blocks = append(blocks, peerBlocks...)
	if peerErr != nil {
		return blocks, peerErr
	}
	if opts.AfterStep != nil {
		opts.AfterStep(stepIdx, step)
	}
	return blocks, nil
}

func extendPulseFirstByteWait(target Conn, line string, quietMobs bool) func() {
	if quietMobs {
		return func() {}
	}
	waiter, ok := target.(FirstByteWaiter)
	if !ok {
		return func() {}
	}
	prev := waiter.FirstByteWait()
	if prev <= 0 {
		return func() {}
	}
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, pulseControl) {
		return func() {}
	}
	n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(trimmed, pulseControl)))
	if err != nil || n < 100 {
		return func() {}
	}
	// Live-world ~dpclock pulse bursts (>=100 pulses, including 1-hour 630-pulse
	// ticks and populated-world soaks) hold output until PumpPulses(N) finishes
	// and regularly take 2.5–3s+ on Go, exceeding the default 2s firstByteWait
	// (DP-1439). Extend firstByteWait proportionally without adding any input.
	const maxPulseFirstByteWait = 60 * time.Second
	pulseWait := min(time.Duration(n)*12*time.Millisecond, maxPulseFirstByteWait)
	if pulseWait <= prev {
		return func() {}
	}
	waiter.SetFirstByteWait(pulseWait)
	return func() { waiter.SetFirstByteWait(prev) }
}

// readAudiencePeers drains every audience connection after one probe step,
// concurrently — each connection gets its own ReadUntilQuiescent(quiescence),
// and the per-connection wall clocks overlap instead of stacking. The
// collected blocks come back in the sorted-name order the sequential loop
// produced, so block content and ordering are byte-identical. The
// connection may close at the last step, or just before a relogin or
// restart, for every connected client — not only for the step's target:
// a server that ends a descriptor is compared by its bytes, and the
// scenario's CompareClose marker records the disconnect itself.
func readAudiencePeers(audience map[string]Conn, step string, stepIdx int, quiescence time.Duration, mayClose bool) ([]AudienceProbeBlock, error) {
	peerNames := make([]string, 0, len(audience))
	for name := range audience {
		peerNames = append(peerNames, name)
	}
	sort.Strings(peerNames)
	type peerRead struct {
		output string
		err    error
		closed bool
	}
	reads := make([]peerRead, len(peerNames))
	var wg sync.WaitGroup
	for i, name := range peerNames {
		wg.Add(1)
		go func(i int, conn Conn) {
			defer wg.Done()
			output, err := conn.ReadUntilQuiescent(quiescence)
			reads[i] = peerRead{output: output, err: err, closed: connObservedClose(conn)}
		}(i, audience[name])
	}
	wg.Wait()
	var out []AudienceProbeBlock
	for i, name := range peerNames {
		if reads[i].err != nil {
			if !mayClose || !errors.Is(reads[i].err, io.EOF) {
				// Match the sequential loop's error text, including the
				// partial output of the failing connection.
				return out, fmt.Errorf("probe step %d read %s after %q: %w\noutput so far:\n%s", stepIdx+1, name, step, reads[i].err, reads[i].output)
			}
		}
		out = append(out, AudienceProbeBlock{Command: step, Audience: name, Output: reads[i].output, Closed: reads[i].closed})
	}
	return out, nil
}

const (
	promptWaitPrefix  = "wait-prompt:"
	promptWaitMax     = 5 * time.Second
	setupEnterWaitMax = 10 * time.Second
)

// parsePromptWait parses an optional "wait-prompt:[<N>:]<kind> <step>" prefix.
// Supported kinds match C's make_prompt terminators:
//   - "command" -> "> " (normal command prompt, src/comm.c:1058+)
//   - "editor"  -> "] " (string_add editor prompt, src/comm.c:1039-1040)
func parsePromptWait(step string) (suffix string, minCount int, innerStep string, err error) {
	if !strings.HasPrefix(step, promptWaitPrefix) {
		return "", 0, step, nil
	}
	rest := strings.TrimPrefix(step, promptWaitPrefix)
	spec, inner, ok := strings.Cut(rest, " ")
	if !ok || strings.TrimSpace(inner) == "" {
		return "", 0, "", fmt.Errorf("wait-prompt requires a command after %q", spec)
	}
	minCount = 1
	kind := spec
	if before, after, hasCount := strings.Cut(spec, ":"); hasCount {
		n, convErr := strconv.Atoi(before)
		if convErr != nil || n <= 0 {
			return "", 0, "", fmt.Errorf("invalid wait-prompt count %q", before)
		}
		minCount = n
		kind = after
	}
	switch kind {
	case "command":
		suffix = "> "
	case "editor":
		suffix = "] "
	default:
		return "", 0, "", fmt.Errorf("unknown wait-prompt kind %q (want command or editor)", kind)
	}
	return suffix, minCount, inner, nil
}

func resolveAudienceProbeTarget(primary Conn, peers map[string]Conn, step string) (target Conn, targetName string, audience map[string]Conn, sendLine string, err error) {
	if !strings.HasPrefix(step, "send:") {
		return primary, "actor", peers, step, nil
	}

	directed := strings.TrimPrefix(step, "send:")
	before, after, ok0 := strings.Cut(directed, " ")
	name := directed
	if ok0 {
		name = before
		sendLine = after
	}
	if name == "" {
		return nil, "", nil, "", fmt.Errorf("directed probe has no target")
	}

	audience = make(map[string]Conn, len(peers)+1)
	if name == "primary" {
		target = primary
		targetName = "primary"
		for peerName, peer := range peers {
			audience[peerName] = peer
		}
		return target, targetName, audience, sendLine, nil
	}

	var ok bool
	target, ok = peers[name]
	if !ok {
		return nil, "", nil, "", fmt.Errorf("directed probe target %q is not configured", name)
	}
	targetName = name
	audience["primary"] = primary
	for peerName, peer := range peers {
		if peerName != name {
			audience[peerName] = peer
		}
	}
	return target, targetName, audience, sendLine, nil
}

// RunSetup plays one server's setup lines and returns the captured transcript.
// It reads and discards the initial greeting before the first scripted line.
func RunSetup(conn Conn, setup []string, quiescence time.Duration) (string, error) {
	return runSetup(conn, setup, -1, 0, quiescence)
}

// HasEnterGameStep reports whether a login script chooses "1" at the menu. A
// relogin that reconnects to a linkdead body has no such step: C's
// perform_dupe_check puts the descriptor straight back in the game, with no
// MOTD or menu and no newbie start-room transition to settle.
func HasEnterGameStep(setup []string) bool {
	for _, step := range setup {
		if step == enterGameStep {
			return true
		}
	}
	return false
}

// RunSetupAndSettle plays setup and advances a frozen DP_CLOCK immediately
// after the final "1" menu choice enters the game. C's newbie start-room
// transition is pulse-driven, so post-entry setup commands must not run before
// this settle point.
func RunSetupAndSettle(conn Conn, setup []string, pulses int, quiescence time.Duration) (string, error) {
	entryIndex := -1
	entryCount := 0
	for i, step := range setup {
		if step == enterGameStep {
			entryIndex = i
			entryCount++
		}
	}
	if entryIndex < 0 {
		return "", errors.New("setup has no enter-game step")
	}
	if entryCount > 1 {
		return "", errors.New("setup has ambiguous enter-game steps")
	}
	if pulses <= 0 {
		return "", errors.New("settle pulse count must be positive")
	}
	return runSetup(conn, setup, entryIndex, pulses, quiescence)
}

// setupPasswordRefusal reports the nanny's password refusal if a setup got
// one. A setup that means to enter the game and is refused leaves its
// character at a password prompt on both servers, and every later step then
// compares two identical failures: six scenarios passed that way until
// 2026-09-24, their observers never logged in.
func setupPasswordRefusal(transcript string) string {
	for _, refusal := range []string{"Illegal password.", "Passwords don't match"} {
		if strings.Contains(transcript, refusal) {
			return refusal
		}
	}
	return ""
}

func runSetup(conn Conn, setup []string, settleAfter, pulses int, quiescence time.Duration) (string, error) {
	var transcript strings.Builder
	// A freshly dialed connection has no preceding Send, so ReadUntilQuiescent
	// would only wait quiescence (300ms) for the greeting banner. Under heavy
	// census load the server can take longer to emit the greeting; wait up to
	// firstByteWait when the transport configures one (DP-1623).
	var initial string
	var err error
	if fbw, ok := conn.(FirstByteWaiter); ok && fbw.FirstByteWait() > quiescence {
		initial, err = readConnUntilPrompt(conn, quiescence, fbw.FirstByteWait(), "", 0)
	} else {
		initial, err = conn.ReadUntilQuiescent(quiescence)
	}
	if err != nil {
		return "", fmt.Errorf("read greeting: %w", err)
	}
	transcript.WriteString(initial)
	for i, step := range setup {
		if err := conn.Send(step); err != nil {
			return transcript.String(), fmt.Errorf("setup step %d send %q: %w\ntranscript so far:\n%s", i+1, step, err, transcript.String())
		}
		// Menu choice "1" enters the game and (in Go) runs synchronous SQLite
		// writes (saveCreationRecord / saveCharacter) before enterWorld and
		// sendWelcome. Under concurrent disk fsync load those writes can exceed
		// firstByteWait (2s); returning early on timeout lets [warmup] run
		// teleport before the peer is registered in the world (DP-1623). Wait
		// for C's in-game command prompt "> " (src/comm.c:1156,1198,1201),
		// which cannot be emitted until world registration has finished.
		var output string
		if step == enterGameStep {
			output, err = readConnUntilPrompt(conn, quiescence, setupEnterWaitMax, "> ", 1)
		} else if pulses, isPulse := pulseControlCount(step); isPulse {
			output, err = readConnUntilPrompt(conn, quiescence, PulseDrainTimeout(pulses), pulseStateAckPrompt, 1)
			output = stripPulseStateMarkers(output)
		} else {
			output, err = conn.ReadUntilQuiescent(quiescence)
		}
		if err != nil {
			transcript.WriteString(output)
			return transcript.String(), fmt.Errorf("setup step %d read after %q: %w\ntranscript so far:\n%s", i+1, step, err, transcript.String())
		}
		transcript.WriteString(output)
		if i == settleAfter {
			settleOutput, settleErr := PumpPulses(conn, pulses, quiescence)
			transcript.WriteString(settleOutput)
			if settleErr != nil {
				return transcript.String(), fmt.Errorf("settle after setup step %d %q: %w\ntranscript so far:\n%s", i+1, step, settleErr, transcript.String())
			}
		}
	}
	if refusal := setupPasswordRefusal(transcript.String()); refusal != "" {
		return transcript.String(), fmt.Errorf("setup never entered the game: the server answered %q (C refuses passwords over 10 characters, MAX_PWD_LENGTH in structs.h)\ntranscript:\n%s", refusal, transcript.String())
	}
	return transcript.String(), nil
}

// PumpPulses advances a DP_CLOCK-frozen server and returns all heartbeat
// side-effect output. The control line itself is intercepted before either
// command interpreter; its out-of-band boundary acknowledgement is consumed
// and stripped here so it never reaches compared output.
func PumpPulses(conn Conn, pulses int, quiescence time.Duration) (string, error) {
	if pulses <= 0 {
		return "", fmt.Errorf("pulse count must be positive")
	}
	if err := conn.Send(pulseControl + strconv.Itoa(pulses)); err != nil {
		return "", fmt.Errorf("send pulse control: %w", err)
	}
	output, err := readConnUntilPrompt(conn, quiescence, PulseDrainTimeout(pulses), pulseStateAckPrompt, 1)
	output = stripPulseStateMarkers(output)
	if err != nil {
		return output, fmt.Errorf("read pulse output: %w", err)
	}
	return output, nil
}

// safeScriptPath reports whether a fixture script path is a relative .lua
// path that stays inside the scripts tree.
func safeScriptPath(path string) bool {
	return path != "" && !strings.HasPrefix(path, "/") && !strings.Contains(path, "..") &&
		!strings.Contains(path, "\\") && strings.HasSuffix(path, ".lua")
}
