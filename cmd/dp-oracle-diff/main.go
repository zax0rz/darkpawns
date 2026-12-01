// Command dp-oracle-diff launches the C oracle and Go port, drives both over
// telnet with one scenario, and reports their normalized transcript divergence.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zax0rz/darkpawns/internal/bootmarker"
	"github.com/zax0rz/darkpawns/internal/oraclediff"
	"github.com/zax0rz/darkpawns/pkg/db"
	"github.com/zax0rz/darkpawns/pkg/game"

	"golang.org/x/crypto/bcrypt"
)

const (
	// fixedTime pins the game calendar on both engines (DP_FIXED_TIME seam,
	// orthogonal to DP_CLOCK's pulse freeze). 1770838461 => 2pm/daytime,
	// {hours:14,day:17,month:8,year:1245}; both derive an identical calendar.
	// A scenario's fixed-time fixture overrides it (fixedTimeFor).
	fixedTime    = "1770838461"
	settlePulses = 40 // C PULSE_MOBILE: births a newbie exactly once.
)

//go:embed scenarios/*.txt
var scenarioFiles embed.FS

type process struct {
	name    string
	cmd     *exec.Cmd
	done    chan struct{}
	waitErr error
	log     *safeBuffer
}

type safeBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// engine owns the process currently running one side of the comparison, so a
// <RESTART> probe step can replace it while readiness gates, dialers and the
// deferred cleanup keep pointing at the process that is actually running.
// Every start gets a fresh log buffer, which is what makes a post-restart
// wait-for-marker a real wait instead of a match on the first boot's line.
type engine struct {
	name  string
	start func() (*process, error)
	proc  *process
}

// ensure returns the running process, starting it on first use.
func (e *engine) ensure() (*process, error) {
	if e.proc != nil {
		return e.proc, nil
	}
	proc, err := e.start()
	if err != nil {
		return nil, err
	}
	e.proc = proc
	return proc, nil
}

// bounce stops the engine and starts it again on the same disposable data
// directory and the same ports, returning the fresh process.
func (e *engine) bounce() (*process, error) {
	e.stop()
	return e.ensure()
}

// stop signals the running process and waits for it to exit. It is safe to call
// more than once and after a failed start.
func (e *engine) stop() {
	if e.proc == nil {
		return
	}
	e.proc.stop()
	e.proc = nil
}

// crashKill stops the running process with an immediate SIGKILL — no SIGINT,
// no grace window — and waits for the exit. It is safe to call more than once
// and after a failed start. Restarting afterwards is a plain ensure(), so the
// engine comes back on the same disposable data directory and ports.
func (e *engine) crashKill() {
	if e.proc == nil {
		return
	}
	e.proc.kill()
	e.proc = nil
}

// restartAfterCrash starts the engine again after crashKill, on the same
// disposable data directory and ports. It does not wait for readiness; the
// crashRestart composition does.
func (e *engine) restartAfterCrash() error {
	_, err := e.ensure()
	return err
}

// crashRestart composes the <CRASH> step's engine side: an immediate
// SIGKILL, then a restart that blocks on the fresh process's readiness
// marker before the step dials. The readiness wait is not optional — the
// WebSocket dialer launches its client without dial retries, so an unbound
// listener would fail the crash step spuriously — and it must observe the
// fresh process: await closures read the engine's current process, whose
// log buffer is new for every start.
func crashRestart(e *engine, await func() error) (kill func() error, restart func() error) {
	kill = func() error { e.crashKill(); return nil }
	restart = func() error {
		if err := e.restartAfterCrash(); err != nil {
			return err
		}
		return await()
	}
	return kill, restart
}

// log returns the running process's output, or a placeholder when no process is
// running, so error messages can be built without nil checks.
func (e *engine) log() string {
	if e.proc == nil {
		return e.name + " is not running"
	}
	return e.proc.log.String()
}

func main() {
	os.Exit(run())
}

func run() int {
	var (
		scenarioName      = flag.String("scenario", "look-start-room", "scenario name from scenarios/<name>.txt")
		scenarioFile      = flag.String("scenario-file", "", "load scenario (or scenario head in -lockstep mode) from this file path instead of embedded scenarios/<name>.txt")
		seed              = flag.String("seed", "1", "shared deterministic DP_SEED value")
		showOracle        = flag.Bool("show-oracle", false, "print normalized C blocks even when both implementations match")
		dumpOracle        = flag.String("dump-oracle", "", "write each run's normalized C blocks to <dir>/<scenario>.txt")
		showGoLog         = flag.Bool("show-go-log", false, "print the Go port server log after the report (debugging aid)")
		firstByteWait     = flag.Duration("first-byte-wait", 2*time.Second, "maximum wait for the first response byte after issuing a command; 0 uses the quiescence window")
		quiescence        = flag.Duration("quiescence", 300*time.Millisecond, "silence interval that marks the end of an output burst")
		bootTimeout       = flag.Duration("boot-timeout", 30*time.Second, "maximum wait for each telnet listener")
		drawParity        = flag.Bool("draw-parity", false, "also compare the C oracle's and the Go port's RNG draw streams (needs a reference oracle built with the DP draw-log seam); a draw-only mismatch exits 5")
		goTransport       = flag.String("go-transport", envOr("DP_ORACLE_GO_TRANSPORT", "telnet"), "how the Go port is driven: telnet, or ws (the /play browser client, run headless under node); default from DP_ORACLE_GO_TRANSPORT")
		enforceProbeSetup = flag.Bool("enforce-probe-setup-refusals", enforceProbeSetupRefusals, "fail the run if any setup-shaped [probe] step receives a C refusal without # probe-setup-refusal-reason:")
		lockstep          = flag.Bool("lockstep", false, "interactive lockstep mode: boot from a scenario head, read JSONL commands from stdin, and write one JSONL verdict per step")
		lockstepOut       = flag.String("lockstep-out", "", "in -lockstep mode, atomically write the replayable scenario file after every step")
		expectedDivPath   = flag.String("expected-divergences", "", "optional path to expected_divergences.tsv (defaults to repo cmd/dp-oracle-diff/expected_divergences.tsv)")
		expectedPinsPath  = flag.String("expected-divergence-pins", "", "optional path to expected_divergence_pins.tsv (defaults to repo cmd/dp-oracle-diff/expected_divergence_pins.tsv)")
	)
	flag.Parse()
	if _, err := strconv.ParseUint(*seed, 10, 64); err != nil {
		fmt.Fprintln(os.Stderr, "dp-oracle-diff: seed must be an unsigned integer")
		return 1
	}

	oracleBin := os.Getenv("DP_ORACLE_BIN")
	if oracleBin == "" {
		// Never report success without the oracle: a bare exit 0 here is
		// indistinguishable from "both implementations agree", which is how a
		// genuinely divergent scenario can read as green when the harness is
		// invoked outside scripts/oracle_regression.sh.
		fmt.Fprintln(os.Stderr, "dp-oracle-diff: DP_ORACLE_BIN is unset; refusing to run without the C oracle (set it to the circle binary)")
		return 2
	}
	if *goTransport != "telnet" && *goTransport != "ws" {
		fmt.Fprintln(os.Stderr, "dp-oracle-diff: -go-transport must be telnet or ws")
		return 1
	}
	if *lockstep {
		if *goTransport != "telnet" {
			fmt.Fprintln(os.Stderr, "dp-oracle-diff: -lockstep supports telnet transport only (no GMCP/ws)")
			return 1
		}
		if err := executeLockstep(lockstepConfig{
			scenarioName:     *scenarioName,
			scenarioFile:     *scenarioFile,
			lockstepOut:      *lockstepOut,
			quiescence:       *quiescence,
			firstByteWait:    *firstByteWait,
			bootTimeout:      *bootTimeout,
			oracleBin:        oracleBin,
			seed:             *seed,
			drawParity:       *drawParity,
			expectedDivPath:  *expectedDivPath,
			expectedPinsPath: *expectedPinsPath,
		}, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "dp-oracle-diff:", err)
			return 1
		}
		return 0
	}
	if err := execute(*scenarioName, *scenarioFile, *quiescence, *firstByteWait, *bootTimeout, oracleBin, *seed, *showOracle, *dumpOracle, *showGoLog, *goTransport, *drawParity, *enforceProbeSetup); err != nil {
		fmt.Fprintln(os.Stderr, "dp-oracle-diff:", err)
		if errors.Is(err, errDivergence) {
			return 3
		}
		if errors.Is(err, errDrawDivergence) {
			return 5
		}
		return 1
	}
	return 0
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// errDivergence is the sentinel for "the run completed and the normalized
// transcripts differ." main maps it to exit code 3 so drivers can grade
// content divergence separately from crashes (exit 1).
var errDivergence = errors.New("normalized divergence detected")

// errDrawDivergence is "the transcripts match but the RNG draw streams do
// not" (-draw-parity). main maps it to exit code 5, separate from content
// divergence, because a coincidence-green transcript is a different finding.
var errDrawDivergence = errors.New("rng draw streams diverge")

// enforceProbeSetupRefusals controls whether DP-1597's in-probe setup refusal
// check fails the run or runs report-only. Every intentional refusal in a
// setup-shaped [probe] step must be named explicitly via
// `# probe-setup-refusal-reason: "<step>": <why>`.
const enforceProbeSetupRefusals = true

type harnessConfig struct {
	quiescence    time.Duration
	firstByteWait time.Duration
	bootTimeout   time.Duration
	oracleBin     string
	seed          string
	goTransport   string
	drawParity    bool
}

type harnessSession struct {
	scenario       oraclediff.Scenario
	repoRoot       string
	tmp            string
	oracleData     string
	goWorld        string
	scriptTwinPath string
	cDrawLog       string
	goDrawLog      string
	oracleAddr     string
	goAddr         string
	oracleEngine   *engine
	goEngine       *engine
	oracleConn     oraclediff.Conn
	goConn         oraclediff.Conn
	oraclePrimary  oraclediff.Conn
	goPrimary      oraclediff.Conn
	oracleActor    oraclediff.Conn
	goActor        oraclediff.Conn
	oracleAudience map[string]oraclediff.Conn
	goAudience     map[string]oraclediff.Conn
	oracleSetup    string
	goSetup        string
	oracleDraws    []oraclediff.DrawBoundary
	goDraws        []oraclediff.DrawBoundary
	faults         faultTrees
	drawParity     bool
	quiescence     time.Duration
	bootTimeout    time.Duration
	peerNames      []string
	newTCPConn     func(net.Conn) *oraclediff.TCPConn
	dialGo         func() (oraclediff.Conn, error)
	runSetup       func(oraclediff.Conn, []string) (string, error)
	cleanups       []func()
	cleanupMu      sync.Mutex
	// lifetime is cancelled when the session closes; see prepareHarness.
	lifetime context.Context
}

func (h *harnessSession) close() {
	h.cleanupMu.Lock()
	cleanups := h.cleanups
	h.cleanups = nil
	h.cleanupMu.Unlock()
	for i := len(cleanups) - 1; i >= 0; i-- {
		cleanups[i]()
	}
}

func (h *harnessSession) deferCleanup(fn func()) {
	h.cleanupMu.Lock()
	h.cleanups = append(h.cleanups, fn)
	h.cleanupMu.Unlock()
}

func loadScenario(scenarioName, scenarioFile string, allowEmptyProbe bool) (oraclediff.Scenario, string, error) {
	var raw []byte
	var name string
	if scenarioFile != "" {
		data, err := os.ReadFile(filepath.Clean(scenarioFile)) // #nosec G304 -- user-supplied scenario file path
		if err != nil {
			return oraclediff.Scenario{}, "", fmt.Errorf("open scenario file %q: %w", scenarioFile, err)
		}
		raw = data
		base := filepath.Base(scenarioFile)
		name = strings.TrimSuffix(base, filepath.Ext(base))
	} else {
		path := filepath.ToSlash(filepath.Join("scenarios", scenarioName+".txt"))
		data, err := scenarioFiles.ReadFile(path)
		if err != nil {
			return oraclediff.Scenario{}, "", fmt.Errorf("open scenario %q: %w", scenarioName, err)
		}
		raw = data
		name = scenarioName
	}
	var (
		scenario oraclediff.Scenario
		err      error
	)
	if allowEmptyProbe {
		scenario, err = oraclediff.ParseScenarioHead(name, bytes.NewReader(raw))
	} else {
		scenario, err = oraclediff.ParseScenario(name, bytes.NewReader(raw))
	}
	if err != nil {
		return oraclediff.Scenario{}, "", err
	}
	return scenario, string(raw), nil
}

// prepareHarness boots both engines, applies all scenario fixtures, opens
// telnet (or ws) connections, and configures relogin/restart/crash wrappers.
// Both batch census execution (execute) and interactive lockstep mode
// (bootHarness -> executeLockstep) share this single boot path.
func prepareHarness(scenario oraclediff.Scenario, cfg harnessConfig) (_ *harnessSession, retErr error) {
	if cfg.firstByteWait < 0 {
		return nil, errors.New("first-byte-wait must be nonnegative")
	}
	if cfg.quiescence <= 0 {
		return nil, errors.New("quiescence must be positive")
	}
	repoRoot, err := findRepoRoot()
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "dp-oracle-diff-")
	if err != nil {
		return nil, fmt.Errorf("create work directory: %w", err)
	}
	// The session is the root of this harness: nothing above it carries a
	// context, so its lifetime context starts here and is cancelled when the
	// session closes. Every build, listener, dial and engine process hangs off it.
	ctx, cancel := context.WithCancel(context.Background())
	h := &harnessSession{
		lifetime:   ctx,
		scenario:   scenario,
		repoRoot:   repoRoot,
		tmp:        tmp,
		cDrawLog:   filepath.Join(tmp, "c-draws.log"),
		goDrawLog:  filepath.Join(tmp, "go-draws.log"),
		drawParity: cfg.drawParity,
		quiescence: cfg.quiescence,
	}
	h.deferCleanup(cancel)
	h.deferCleanup(func() {
		// Some opt-in filesystem-failure scenarios make a disposable directory
		// read-only. Restore directory write permission before removing scratch.
		_ = filepath.WalkDir(tmp, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				_ = os.Chmod(path, 0o750) // #nosec G122 -- tmp is a private os.MkdirTemp root used only by this harness before cleanup.
			}
			return nil
		})
		_ = os.RemoveAll(tmp)
	})
	defer func() {
		if retErr != nil {
			h.close()
		}
	}()

	// -draw-parity: each engine appends its RNG draws to its own file (the C
	// seam reads DP_C_DRAW_LOG_FILE, the Go port DP_DRAW_LOG_FILE), so a
	// <RESTART> keeps one continuous log per side.
	var oracleDrawEnv []string
	if cfg.drawParity {
		oracleDrawEnv = []string{"DP_C_DRAW_LOG_FILE=" + h.cDrawLog}
	}

	goBin := filepath.Join(tmp, "dp-server")
	// ORACLE_REGRESSION_SERVER lets scripts/oracle_regression.sh build the
	// server once per corpus run instead of once per scenario (934 compiles
	// per run otherwise — half the wall time and a memory-pressure storm).
	// The driver builds it from the same checkout this harness runs in, so
	// the tree under test is identical; a stale manually-supplied binary
	// would silently test old code, so this stays script-internal.
	if prebuilt := os.Getenv("ORACLE_REGRESSION_SERVER"); prebuilt != "" {
		abs, absErr := filepath.Abs(prebuilt)
		if absErr != nil {
			return nil, fmt.Errorf("resolve ORACLE_REGRESSION_SERVER: %w", absErr)
		}
		// #nosec G703 -- dev oracle-diff harness; the path derives from the trusted local regression driver's env, not request input (same class as findOracleRoot's DP_ORACLE_BIN walk).
		if _, statErr := os.Stat(abs); statErr != nil {
			return nil, fmt.Errorf("ORACLE_REGRESSION_SERVER %q: %w", abs, statErr)
		}
		goBin = abs
	} else {
		// #nosec G702 -- dev oracle-diff harness. argv is the fixed `go build`
		// invocation plus the toolchain's own output path: goBin is either a
		// process-local temp file (os.MkdirTemp above) or the prebuilt server
		// binary scripts/oracle_regression.sh handed in through
		// ORACLE_REGRESSION_SERVER. No shell, and nothing request- or
		// network-derived reaches argv.
		build := exec.CommandContext(ctx, "go", "build", "-o", goBin, "./cmd/server")
		build.Dir = repoRoot
		if output, buildErr := build.CombinedOutput(); buildErr != nil {
			return nil, fmt.Errorf("build Go server: %w\n%s", buildErr, output)
		}
	}

	oracleRoot, err := findOracleRoot(cfg.oracleBin)
	if err != nil {
		return nil, err
	}
	oracleData := filepath.Join(tmp, "oracle-lib")
	h.oracleData = oracleData
	if err := prepareOracleData(filepath.Join(oracleRoot, "lib"), oracleData, scenario.EmptyPlayers); err != nil {
		return nil, err
	}
	// Keep the Go world disposable for every scenario, not only fixture cases.
	// The server anchors relative runtime state (player saves and the instance
	// data directory) to the world directory's parent; sharing repoRoot/lib lets
	// one scenario's quit save poison later scenarios and makes a clean oracle
	// comparison flaky.
	goWorld := filepath.Join(tmp, "go-world")
	h.goWorld = goWorld
	if err := os.CopyFS(goWorld, os.DirFS(filepath.Join(repoRoot, "lib", "world"))); err != nil {
		return nil, fmt.Errorf("copy Go world to throwaway directory: %w", err)
	}
	for _, root := range []string{oracleData, filepath.Dir(goWorld)} {
		if err := applyMiscFileFixtures(root, scenario.MiscFiles); err != nil {
			return nil, fmt.Errorf("apply disposable misc fixtures: %w", err)
		}
	}
	if scenario.ScriptTwin != nil {
		sourcePath := filepath.Join(oracleData, "scripts", filepath.FromSlash(scenario.ScriptTwin.Path))
		source, err := os.ReadFile(sourcePath)
		if err != nil {
			return nil, fmt.Errorf("read script twin source %s: %w", scenario.ScriptTwin.Path, err)
		}
		if !bytes.HasSuffix(source, []byte("\n")) {
			return nil, fmt.Errorf("script twin source %s must end with LF", scenario.ScriptTwin.Path)
		}
		h.scriptTwinPath = filepath.Join(tmp, "script-twin")
		expected := append(append([]byte(nil), source...), []byte(scenario.ScriptTwin.Append+"\n")...)
		if err := os.WriteFile(h.scriptTwinPath, expected, 0o600); err != nil { // #nosec G703 -- scriptTwinPath is a file directly under the os.MkdirTemp scratch root
			return nil, fmt.Errorf("write script twin: %w", err)
		}
	}
	// Sibling lib/text rides along: the server derives help (and future static
	// text) from the -world dir's parent, so the throwaway layout mirrors
	// lib/{world,text}.
	if err := os.CopyFS(filepath.Join(tmp, "text"), os.DirFS(filepath.Join(repoRoot, "lib", "text"))); err != nil {
		return nil, fmt.Errorf("copy lib/text to throwaway directory: %w", err)
	}
	if len(scenario.Fixtures) > 0 || len(scenario.ObjectSpawns) > 0 || len(scenario.MobFixtures) > 0 || len(scenario.ZoneCommandFixtures) > 0 || len(scenario.MobObjectFixtures) > 0 || len(scenario.MobAffFixtures) > 0 || len(scenario.MobFlagFixtures) > 0 || len(scenario.ObjIndexFixtures) > 0 || len(scenario.WldIndexFixtures) > 0 || len(scenario.QuietZones) > 0 || scenario.QuietAllMobs || len(scenario.ScriptlessMobIDs) > 0 || len(scenario.RoomExitFixtures) > 0 || len(scenario.RoomFlagFixtures) > 0 || len(scenario.RoomSectors) > 0 || len(scenario.RoomScripts) > 0 || len(scenario.ForceLoadVNums) > 0 || len(scenario.HouseControls) > 0 {
		if err := applyObjIndexFixtures(filepath.Join(oracleData, "world"), scenario.ObjIndexFixtures); err != nil {
			return nil, fmt.Errorf("apply C oracle obj index fixtures: %w", err)
		}
		if err := applyObjIndexFixtures(goWorld, scenario.ObjIndexFixtures); err != nil {
			return nil, fmt.Errorf("apply Go port obj index fixtures: %w", err)
		}
		if err := applyWldIndexFixtures(filepath.Join(oracleData, "world"), scenario.WldIndexFixtures); err != nil {
			return nil, fmt.Errorf("apply C oracle wld index fixtures: %w", err)
		}
		if err := applyWldIndexFixtures(goWorld, scenario.WldIndexFixtures); err != nil {
			return nil, fmt.Errorf("apply Go port wld index fixtures: %w", err)
		}
		if err := applyObjectFixtures(filepath.Join(oracleData, "world"), scenario.Fixtures); err != nil {
			return nil, fmt.Errorf("apply C oracle fixtures: %w", err)
		}
		if err := applyObjectFixtures(goWorld, scenario.Fixtures); err != nil {
			return nil, fmt.Errorf("apply Go port fixtures: %w", err)
		}
		if err := applyObjectSpawnFixtures(filepath.Join(oracleData, "world"), scenario.ObjectSpawns); err != nil {
			return nil, fmt.Errorf("apply C oracle object spawn fixtures: %w", err)
		}
		if err := applyObjectSpawnFixtures(goWorld, scenario.ObjectSpawns); err != nil {
			return nil, fmt.Errorf("apply Go port object spawn fixtures: %w", err)
		}
		if err := applyForceLoadFixtures(filepath.Join(oracleData, "world"), scenario.ForceLoadVNums); err != nil {
			return nil, fmt.Errorf("apply C oracle force-load fixtures: %w", err)
		}
		if err := applyForceLoadFixtures(goWorld, scenario.ForceLoadVNums); err != nil {
			return nil, fmt.Errorf("apply Go port force-load fixtures: %w", err)
		}
		if err := applyQuietZoneFixtures(filepath.Join(oracleData, "world"), scenario.QuietZones); err != nil {
			return nil, fmt.Errorf("apply C oracle quiet-zone fixtures: %w", err)
		}
		if err := applyQuietZoneFixtures(goWorld, scenario.QuietZones); err != nil {
			return nil, fmt.Errorf("apply Go port quiet-zone fixtures: %w", err)
		}
		if scenario.QuietAllMobs {
			if err := applyQuietMobFixtures(filepath.Join(oracleData, "world")); err != nil {
				return nil, fmt.Errorf("apply C oracle quiet-mob fixture: %w", err)
			}
			if err := applyQuietMobFixtures(goWorld); err != nil {
				return nil, fmt.Errorf("apply Go port quiet-mob fixture: %w", err)
			}
		}
		if err := applyZoneCommandFixtures(filepath.Join(oracleData, "world"), scenario.ZoneCommandFixtures); err != nil {
			return nil, fmt.Errorf("apply C oracle zone-command fixtures: %w", err)
		}
		if err := applyZoneCommandFixtures(goWorld, scenario.ZoneCommandFixtures); err != nil {
			return nil, fmt.Errorf("apply Go port zone-command fixtures: %w", err)
		}
		if err := applyMobFixtures(filepath.Join(oracleData, "world"), scenario.MobFixtures); err != nil {
			return nil, fmt.Errorf("apply C oracle mob fixtures: %w", err)
		}
		if err := applyMobFixtures(goWorld, scenario.MobFixtures); err != nil {
			return nil, fmt.Errorf("apply Go port mob fixtures: %w", err)
		}
		if err := applyMobObjectFixtures(filepath.Join(oracleData, "world"), scenario.MobObjectFixtures); err != nil {
			return nil, fmt.Errorf("apply C oracle mob-object fixtures: %w", err)
		}
		if err := applyMobObjectFixtures(goWorld, scenario.MobObjectFixtures); err != nil {
			return nil, fmt.Errorf("apply Go port mob-object fixtures: %w", err)
		}
		if err := applyMobFlagFixtures(filepath.Join(oracleData, "world"), scenario.MobFlagFixtures); err != nil {
			return nil, fmt.Errorf("apply C oracle mob flag fixtures: %w", err)
		}
		if err := applyMobFlagFixtures(goWorld, scenario.MobFlagFixtures); err != nil {
			return nil, fmt.Errorf("apply Go port mob flag fixtures: %w", err)
		}
		if err := applyMobAffFixtures(filepath.Join(oracleData, "world"), scenario.MobAffFixtures); err != nil {
			return nil, fmt.Errorf("apply C oracle mob aff fixtures: %w", err)
		}
		if err := applyMobAffFixtures(goWorld, scenario.MobAffFixtures); err != nil {
			return nil, fmt.Errorf("apply Go port mob aff fixtures: %w", err)
		}
		if err := applyScriptlessMobFixtures(filepath.Join(oracleData, "world"), scenario.ScriptlessMobIDs); err != nil {
			return nil, fmt.Errorf("apply C oracle mob script fixtures: %w", err)
		}
		if err := applyScriptlessMobFixtures(goWorld, scenario.ScriptlessMobIDs); err != nil {
			return nil, fmt.Errorf("apply Go port mob script fixtures: %w", err)
		}
		if err := applyRoomFixtures(filepath.Join(oracleData, "world"), scenario.RoomExitFixtures, scenario.RoomFlagFixtures, scenario.RoomSectors, scenario.RoomScripts); err != nil {
			return nil, fmt.Errorf("apply C oracle room fixtures: %w", err)
		}
		if err := applyRoomFixtures(goWorld, scenario.RoomExitFixtures, scenario.RoomFlagFixtures, scenario.RoomSectors, scenario.RoomScripts); err != nil {
			return nil, fmt.Errorf("apply Go port room fixtures: %w", err)
		}
	}
	for _, target := range []struct{ scripts, world string }{
		{filepath.Join(oracleData, "scripts"), filepath.Join(oracleData, "world")},
		{filepath.Join(goWorld, "scripts"), goWorld},
	} {
		if err := applyLuaScriptFixtures(target.scripts, scenario.LuaScripts); err != nil {
			return nil, err
		}
		if err := applyMobScriptFixtures(target.world, scenario.MobScripts); err != nil {
			return nil, err
		}
	}
	if err := applyOracleHouseControlFixtures(oracleData, scenario.HouseControls); err != nil {
		return nil, fmt.Errorf("apply C oracle house-control fixtures: %w", err)
	}

	goWork := filepath.Join(tmp, "go-work")
	if err := os.MkdirAll(goWork, 0o750); err != nil {
		return nil, fmt.Errorf("create Go runtime directory: %w", err)
	}
	if err := applyOracleClanRecordFixtures(oracleData, scenario.ClanRecords); err != nil {
		return nil, fmt.Errorf("apply C oracle clan-record fixtures: %w", err)
	}
	if err := applyGoClanRecordFixtures(filepath.Dir(goWorld), scenario.ClanRecords); err != nil {
		return nil, fmt.Errorf("apply Go port clan-record fixtures: %w", err)
	}
	h.faults = faultTrees{oracleLib: oracleData, goRoot: filepath.Dir(goWorld), goWorld: goWorld}
	if err := applyFaultFixtures(h.faults, scenario.FaultFixtures); err != nil {
		return nil, fmt.Errorf("apply fault fixtures: %w", err)
	}
	if err := applyGoHouseControlFixtures(filepath.Dir(goWorld), scenario.HouseControls); err != nil {
		return nil, fmt.Errorf("apply Go port house-control fixtures: %w", err)
	}
	releasePorts, err := bootLease(ctx, cfg.bootTimeout)
	if err != nil {
		return nil, err
	}
	oracleListener, whodListener, goTelnetListener, goWHODListener, goHTTPListener, err := allocatePorts(ctx)
	releasePorts()
	if err != nil {
		return nil, err
	}
	h.deferCleanup(func() {
		for _, ln := range []net.Listener{oracleListener, whodListener, goTelnetListener, goWHODListener, goHTTPListener} {
			_ = ln.Close()
		}
	})
	oraclePort := oracleListener.Addr().(*net.TCPAddr).Port
	goTelnetPort := goTelnetListener.Addr().(*net.TCPAddr).Port
	goHTTPPort := goHTTPListener.Addr().(*net.TCPAddr).Port

	// goEnv and goDB are filled in below, before the Go port first starts. The
	// engine closures read them lazily, so a <RESTART> step reuses the same
	// environment and the same durable store as the first boot.
	var goEnv []string
	var goDB string
	for _, ff := range scenario.FaultFixtures {
		if ff.Verb == "fault-crash-file" {
			// Go's twin of C's unreadable crash file: the session layer turns
			// the store read into Crash_load's failure arm for this player
			// (docs/design/fault-injection-fixture.md).
			goEnv = append(goEnv, "DP_FAULT_OBJECT_SAVE="+ff.Target)
		}
	}
	pinnedTime := fixedTimeFor(&scenario)

	oracleEngine := &engine{
		name: "C oracle",
		start: func() (*process, error) {
			return startProcess(ctx, "C oracle", oracleRoot,
				oracleServerEnv(os.Environ(), cfg.seed, pinnedTime, oracleDrawEnv...), cfg.oracleBin, "-d", oracleData, fmt.Sprint(oraclePort))
		},
	}
	goEngine := &engine{
		name: "Go port",
		start: func() (*process, error) {
			return startProcess(ctx, "Go port", goWork, goEnv, goBin,
				"-world", goWorld,
				"-port", fmt.Sprint(goHTTPPort),
				"-telnet-port", fmt.Sprint(goTelnetPort),
				"-db", goDB)
		},
	}
	h.oracleEngine = oracleEngine
	h.goEngine = goEngine
	// One cleanup for both engines, evaluated on the way out so it stops
	// whichever process a <RESTART> step left running.
	h.deferCleanup(func() {
		goEngine.stop()
		oracleEngine.stop()
	})

	oracleEngine.start = ownedStart(ctx, cfg.bootTimeout, []net.Listener{oracleListener, whodListener}, []int{oraclePort, oraclePort + 1}, oracleEngine.start)
	goEngine.start = ownedStart(ctx, cfg.bootTimeout, []net.Listener{goTelnetListener, goWHODListener, goHTTPListener}, []int{goTelnetPort, goTelnetPort + 1, goHTTPPort}, goEngine.start)
	if _, err := oracleEngine.ensure(); err != nil {
		return nil, err
	}

	goEnv = goServerEnv(os.Environ(), cfg.seed, pinnedTime, cfg.drawParity, h.goDrawLog, scenario.EmptyPlayers)
	// Every scenario boots the Go port with a real SQLite store, the same one
	// login and the record consumers use: C always has its player file, and a
	// store-less boot silenced every saved-player surface (DP-1463, DP-1464).
	goDB, err = prepareGoReloginDB(goWork, scenario.EmptyPlayers, scenario.SeedPlayer, filepath.Join(oracleRoot, "lib", "etc", "players"))
	if err != nil {
		return nil, err
	}
	if _, err := goEngine.ensure(); err != nil {
		return nil, err
	}

	oracleAddr := fmt.Sprintf("127.0.0.1:%d", oraclePort)
	goAddr := fmt.Sprintf("127.0.0.1:%d", goTelnetPort)
	h.oracleAddr = oracleAddr
	h.goAddr = goAddr
	awaitOracle := func() error {
		c, dialErr := dialWhenReady(ctx, oracleEngine.proc, oracleAddr, cfg.bootTimeout)
		if dialErr != nil {
			return dialErr
		}
		return c.Close()
	}
	awaitGo := func() error {
		if err := waitForLog(goEngine.proc, bootmarker.Ready, cfg.bootTimeout); err != nil {
			return err
		}
		return requirePersistence(goEngine.proc)
	}
	restartOracle := func() error {
		if _, bounceErr := oracleEngine.bounce(); bounceErr != nil {
			return bounceErr
		}
		return awaitOracle()
	}
	restartGo := func() error {
		if _, bounceErr := goEngine.bounce(); bounceErr != nil {
			return bounceErr
		}
		return awaitGo()
	}

	oracleNetConn, err := dialWhenReady(ctx, oracleEngine.proc, oracleAddr, cfg.bootTimeout)
	if err != nil {
		return nil, err
	}
	newTCPConn := func(conn net.Conn) *oraclediff.TCPConn {
		c := oraclediff.NewTCPConn(conn)
		c.SetFirstByteWait(cfg.firstByteWait)
		return c
	}

	oracleConn := newTCPConn(oracleNetConn)
	h.deferCleanup(func() { _ = oracleConn.Close() })
	readyAddr := goAddr
	if cfg.goTransport == "ws" {
		readyAddr = fmt.Sprintf("127.0.0.1:%d", goHTTPPort)
	}
	goNetConn, err := dialWhenReady(ctx, goEngine.proc, readyAddr, cfg.bootTimeout)
	if err != nil {
		return nil, err
	}
	if err := awaitGo(); err != nil {
		return nil, err
	}
	goWSURL := fmt.Sprintf("ws://127.0.0.1:%d/ws", goHTTPPort)
	dialGo := func() (oraclediff.Conn, error) {
		if cfg.goTransport == "ws" {
			if err := waitOwnedListener(goEngine.proc, goHTTPPort, cfg.bootTimeout); err != nil {
				return nil, err
			}
			c, err := oraclediff.NewWSConn(ctx, "node",
				filepath.Join(repoRoot, "internal", "oraclediff", "wsdriver", "driver.mjs"),
				filepath.Join(repoRoot, "web", "public", "mud-client.js"),
				goWSURL)
			if err == nil {
				if ownErr := waitOwnedListener(goEngine.proc, goHTTPPort, cfg.bootTimeout); ownErr != nil {
					_ = c.Close()
					return nil, ownErr
				}
				c.SetFirstByteWait(cfg.firstByteWait)
			}
			return c, err
		}
		c, dialErr := dialWhenReady(ctx, goEngine.proc, goAddr, cfg.bootTimeout)
		if dialErr != nil {
			return nil, dialErr
		}
		return newTCPConn(c), nil
	}
	var goConn oraclediff.Conn
	if cfg.goTransport == "ws" {
		_ = goNetConn.Close()
		if goConn, err = dialGo(); err != nil {
			return nil, err
		}
		h.goAddr = goWSURL + " (browser client)"
	} else {
		goConn = newTCPConn(goNetConn)
	}
	h.deferCleanup(func() { _ = goConn.Close() })

	runSetup := func(conn oraclediff.Conn, setup []string) (string, error) {
		if scenario.SkipSetupSettle {
			return oraclediff.RunSetup(conn, setup, cfg.quiescence)
		}
		return oraclediff.RunSetupAndSettle(conn, setup, settlePulses, cfg.quiescence)
	}
	runRelogin := func(conn oraclediff.Conn, setup []string) (string, error) {
		if !oraclediff.HasEnterGameStep(setup) {
			return oraclediff.RunSetup(conn, setup, cfg.quiescence)
		}
		return runSetup(conn, setup)
	}

	restartsActor := slices.Contains(scenario.Probe, oraclediff.RestartStep)
	crashesActor := slices.Contains(scenario.Probe, oraclediff.CrashStep)
	var oraclePrimary, goPrimary oraclediff.Conn = oracleConn, goConn
	if len(scenario.ReloginOracle) > 0 {
		oracleDial := func() (oraclediff.Conn, error) {
			c, dialErr := dialWhenReady(ctx, oracleEngine.proc, oracleAddr, cfg.bootTimeout)
			if dialErr != nil {
				return nil, dialErr
			}
			return newTCPConn(c), nil
		}
		oracleLogin := func(c oraclediff.Conn) (string, error) { return runRelogin(c, scenario.ReloginOracle) }
		oracleSettle := func(c oraclediff.Conn) (string, error) { return oraclediff.PumpPulses(c, settlePulses, cfg.quiescence) }
		switch {
		case restartsActor:
			oraclePrimary = oraclediff.NewRestartConn(oracleConn, oracleDial, oracleLogin, oracleSettle, restartOracle)
		case crashesActor:
			crashKillOracle, crashRestartOracle := crashRestart(oracleEngine, awaitOracle)
			oraclePrimary = oraclediff.NewCrashConn(oracleConn, oracleDial, oracleLogin, crashKillOracle, crashRestartOracle)
		default:
			oraclePrimary = oraclediff.NewReloginConn(oracleConn, oracleDial, oracleLogin, oracleSettle)
		}
		h.deferCleanup(func() { _ = oraclePrimary.Close() })
	}
	if len(scenario.ReloginPort) > 0 {
		goLogin := func(c oraclediff.Conn) (string, error) { return runRelogin(c, scenario.ReloginPort) }
		goSettle := func(c oraclediff.Conn) (string, error) { return oraclediff.PumpPulses(c, settlePulses, cfg.quiescence) }
		switch {
		case restartsActor:
			goPrimary = oraclediff.NewRestartConn(goConn, dialGo, goLogin, goSettle, restartGo)
		case crashesActor:
			crashKillGo, crashRestartGo := crashRestart(goEngine, awaitGo)
			goPrimary = oraclediff.NewCrashConn(goConn, dialGo, goLogin, crashKillGo, crashRestartGo)
		default:
			goPrimary = oraclediff.NewReloginConn(goConn, dialGo, goLogin, goSettle)
		}
		h.deferCleanup(func() { _ = goPrimary.Close() })
	}

	peerNames := make([]string, 0, len(scenario.Peers))
	for name := range scenario.Peers {
		peerNames = append(peerNames, name)
	}
	sort.Strings(peerNames)

	h.oracleConn = oracleConn
	h.goConn = goConn
	h.oraclePrimary = oraclePrimary
	h.goPrimary = goPrimary
	h.bootTimeout = cfg.bootTimeout
	h.peerNames = peerNames
	h.newTCPConn = newTCPConn
	h.dialGo = dialGo
	h.runSetup = runSetup
	return h, nil
}

type sideSetupResult struct {
	setup    string
	actor    oraclediff.Conn
	audience map[string]oraclediff.Conn
	draws    []oraclediff.DrawBoundary
}

func (h *harnessSession) markDraws(draws *[]oraclediff.DrawBoundary, path, label string) {
	if h.drawParity {
		*draws = append(*draws, oraclediff.DrawBoundary{Label: label, Count: oraclediff.CountDrawLines(path)})
	}
}

func (h *harnessSession) setupOracleSide() (res sideSetupResult, sideErr error) {
	res.setup, sideErr = h.runSetup(h.oracleConn, h.scenario.SetupOracle)
	if sideErr != nil {
		return res, fmt.Errorf("run C oracle setup: %w\nserver log:\n%s", sideErr, h.oracleEngine.log())
	}
	peers := make(map[string]oraclediff.Conn, len(h.scenario.Peers))
	for _, name := range h.peerNames {
		peer := h.scenario.Peers[name]
		oraclePeerNet, dialErr := dialWhenReady(h.lifetime, h.oracleEngine.proc, h.oracleAddr, h.bootTimeout)
		if dialErr != nil {
			return res, fmt.Errorf("dial C oracle %s: %w", name, dialErr)
		}
		oraclePeer := h.newTCPConn(oraclePeerNet)
		h.deferCleanup(func() { _ = oraclePeer.Close() })
		if _, setupErr := h.runSetup(oraclePeer, peer.SetupOracle); setupErr != nil {
			return res, fmt.Errorf("run C oracle %s setup: %w\nserver log:\n%s", name, setupErr, h.oracleEngine.log())
		}
		peers[name] = oraclePeer
	}
	if err := drainClients(h.quiescence, h.oracleConn, peers); err != nil {
		return res, fmt.Errorf("drain C oracle setup output: %w", err)
	}
	h.markDraws(&res.draws, h.cDrawLog, "setup")
	if err := oraclediff.RunWarmup(h.oraclePrimary, peers, h.scenario.Warmup, h.quiescence, oraclediff.WarmupPolicy{
		Engine: "c",
		Capture: func(blocks []oraclediff.AudienceProbeBlock) error {
			return retainWarmupEvidence(os.Getenv("DP_ORACLE_EVIDENCE_ROOT"), os.Getenv("DP_ORACLE_EVIDENCE"), "c", blocks)
		},
		AllowSetupRefusal: h.scenario.AllowSetupRefusal,
	}); err != nil {
		return res, fmt.Errorf("run C oracle warmup: %w", err)
	}
	if h.scenario.PeerDrop != "" {
		oraclePeer, ok := peers[h.scenario.PeerDrop]
		if !ok {
			return res, fmt.Errorf("c oracle peer-drop target %q is not connected", h.scenario.PeerDrop)
		}
		if err := oraclePeer.Close(); err != nil {
			return res, fmt.Errorf("close C oracle peer %q: %w", h.scenario.PeerDrop, err)
		}
		delete(peers, h.scenario.PeerDrop)
	}
	res.actor, res.audience = probeClients(h.oraclePrimary, peers, h.scenario.ProbeActor)
	h.markDraws(&res.draws, h.cDrawLog, "warmup")
	return res, nil
}

func (h *harnessSession) setupGoSide() (res sideSetupResult, sideErr error) {
	res.setup, sideErr = h.runSetup(h.goConn, h.scenario.SetupPort)
	if sideErr != nil {
		return res, fmt.Errorf("run Go port setup: %w\nserver log:\n%s", sideErr, h.goEngine.log())
	}
	peers := make(map[string]oraclediff.Conn, len(h.scenario.Peers))
	for _, name := range h.peerNames {
		peer := h.scenario.Peers[name]
		goPeer, dialErr := h.dialGo()
		if dialErr != nil {
			return res, fmt.Errorf("dial Go port %s: %w", name, dialErr)
		}
		h.deferCleanup(func() { _ = goPeer.Close() })
		if _, setupErr := h.runSetup(goPeer, peer.SetupPort); setupErr != nil {
			return res, fmt.Errorf("run Go port %s setup: %w\nserver log:\n%s", name, setupErr, h.goEngine.log())
		}
		peers[name] = goPeer
	}
	if err := drainClients(h.quiescence, h.goConn, peers); err != nil {
		return res, fmt.Errorf("drain Go port setup output: %w", err)
	}
	h.markDraws(&res.draws, h.goDrawLog, "setup")
	if err := oraclediff.RunWarmup(h.goPrimary, peers, h.scenario.Warmup, h.quiescence, oraclediff.WarmupPolicy{
		Engine: "go",
		Capture: func(blocks []oraclediff.AudienceProbeBlock) error {
			return retainWarmupEvidence(os.Getenv("DP_ORACLE_EVIDENCE_ROOT"), os.Getenv("DP_ORACLE_EVIDENCE"), "go", blocks)
		},
		AllowSetupRefusal: h.scenario.AllowSetupRefusal,
	}); err != nil {
		return res, fmt.Errorf("run Go port warmup: %w", err)
	}
	if h.scenario.PeerDrop != "" {
		goPeer, ok := peers[h.scenario.PeerDrop]
		if !ok {
			return res, fmt.Errorf("go port peer-drop target %q is not connected", h.scenario.PeerDrop)
		}
		if err := goPeer.Close(); err != nil {
			return res, fmt.Errorf("close Go port peer %q: %w", h.scenario.PeerDrop, err)
		}
		delete(peers, h.scenario.PeerDrop)
	}
	res.actor, res.audience = probeClients(h.goPrimary, peers, h.scenario.ProbeActor)
	h.markDraws(&res.draws, h.goDrawLog, "warmup")
	return res, nil
}

// bootHarness prepares both engines and runs setup/warmup concurrently, leaving
// both sides ready for interactive lockstep commands.
func bootHarness(scenario oraclediff.Scenario, cfg harnessConfig) (_ *harnessSession, retErr error) {
	h, err := prepareHarness(scenario, cfg)
	if err != nil {
		return nil, err
	}
	defer func() {
		if retErr != nil {
			h.close()
		}
	}()
	var oracleRes, goRes sideSetupResult
	var oracleSideErr, goSideErr error
	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		oracleRes, oracleSideErr = h.setupOracleSide()
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		goRes, goSideErr = h.setupGoSide()
	}()
	<-done
	<-done
	if oracleSideErr != nil {
		return nil, oracleSideErr
	}
	if goSideErr != nil {
		return nil, goSideErr
	}
	h.oracleSetup = oracleRes.setup
	h.goSetup = goRes.setup
	h.oracleActor = oracleRes.actor
	h.goActor = goRes.actor
	h.oracleAudience = oracleRes.audience
	h.goAudience = goRes.audience
	h.oracleDraws = oracleRes.draws
	h.goDraws = goRes.draws
	return h, nil
}

// trailingPulseCount returns N when the last probe step is "~dpclock pulse N".
func trailingPulseCount(probe []string) int {
	if len(probe) == 0 {
		return 0
	}
	last := strings.TrimSpace(probe[len(probe)-1])
	if !strings.HasPrefix(last, "~dpclock pulse ") {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(last, "~dpclock pulse ")))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func execute(scenarioName, scenarioFile string, quiescence, firstByteWait, bootTimeout time.Duration, oracleBin, seed string, showOracle bool, dumpOracle string, showGoLog bool, goTransport string, drawParity bool, enforceProbeSetup bool) error {
	scenario, _, err := loadScenario(scenarioName, scenarioFile, false)
	if err != nil {
		return err
	}
	h, err := prepareHarness(scenario, harnessConfig{
		quiescence:    quiescence,
		firstByteWait: firstByteWait,
		bootTimeout:   bootTimeout,
		oracleBin:     oracleBin,
		seed:          seed,
		goTransport:   goTransport,
		drawParity:    drawParity,
	})
	if err != nil {
		return err
	}
	defer h.close()

	trailingPulses := trailingPulseCount(scenario.Probe)

	// Run each engine's setup, warmup, and probe continuously in its own
	// goroutine (no mid-run barrier between warmup and probe, matching
	// origin/main). When drawParity is enabled and the scenario ends on a
	// "~dpclock pulse N" step, drain the pulse queue via DrainPulseBarrier
	// AFTER all probe blocks are captured and BEFORE reportDrawParity reads
	// the draw logs, so a slow live-world pulse pump never races the draw read.
	var oracleBlocks, goBlocks []oraclediff.AudienceProbeBlock
	var oracleSideErr, goSideErr error
	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		setupRes, sideErr := h.setupOracleSide()
		if sideErr != nil {
			oracleSideErr = sideErr
			return
		}
		h.oracleSetup = setupRes.setup
		h.oracleDraws = setupRes.draws
		blocks, probeErr := oraclediff.RunAudienceProbeWithOptions(setupRes.actor, setupRes.audience, scenario.Probe, quiescence, oraclediff.ProbeOptions{
			AfterStep: func(i int, step string) {
				h.markDraws(&h.oracleDraws, h.cDrawLog, fmt.Sprintf("probe step %d: %s", i+1, step))
			},
			Fault:     func(step string) error { return applyFaultStep(h.faults, step) },
			QuietMobs: scenario.QuietAllMobs,
		})
		if probeErr != nil {
			oracleSideErr = fmt.Errorf("run C oracle probe: %w\nserver log:\n%s", probeErr, h.oracleEngine.log())
			return
		}
		if drawParity && trailingPulses > 0 {
			_, _ = oraclediff.DrainPulseBarrier(setupRes.actor, trailingPulses, quiescence)
		}
		printCaptureStats(blocks)
		oracleBlocks = blocks
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		setupRes, sideErr := h.setupGoSide()
		if sideErr != nil {
			goSideErr = sideErr
			return
		}
		h.goSetup = setupRes.setup
		h.goDraws = setupRes.draws
		blocks, probeErr := oraclediff.RunAudienceProbeWithOptions(setupRes.actor, setupRes.audience, scenario.Probe, quiescence, oraclediff.ProbeOptions{
			AfterStep: func(i int, step string) {
				h.markDraws(&h.goDraws, h.goDrawLog, fmt.Sprintf("probe step %d: %s", i+1, step))
			},
			Fault:     func(step string) error { return applyFaultStep(h.faults, step) },
			QuietMobs: scenario.QuietAllMobs,
		})
		if probeErr != nil {
			goSideErr = fmt.Errorf("run Go port probe: %w\nserver log:\n%s", probeErr, h.goEngine.log())
			return
		}
		if drawParity && trailingPulses > 0 {
			_, _ = oraclediff.DrainPulseBarrier(setupRes.actor, trailingPulses, quiescence)
		}
		printCaptureStats(blocks)
		goBlocks = blocks
	}()
	<-done
	<-done
	if oracleSideErr != nil {
		return oracleSideErr
	}
	if goSideErr != nil {
		return goSideErr
	}

	diffs := make([]oraclediff.BlockDiff, 0, len(oracleBlocks)+1)
	var hollowSteps []hollowPromptStep
	normalize := oraclediff.NormalizerFor(scenario)
	// Character-creation coverage: diff the whole normalized setup transcript
	// (the nanny dialogue) as one block when the scenario opts in via
	// [creation:oracle]/[creation:port].
	if scenario.DiffSetup {
		oracleCreation := normalize(h.oracleSetup)
		goCreation := normalize(h.goSetup)
		if scenario.EntryPromptOnly {
			oracleCreation = oraclediff.TrailingSimplePromptFrame(oracleCreation)
			goCreation = oraclediff.TrailingSimplePromptFrame(goCreation)
		}
		diffs = append(diffs, oraclediff.BlockDiff{
			Command: "creation",
			Oracle:  oracleCreation,
			Go:      goCreation,
			Diff:    oraclediff.UnifiedDiff("c-oracle", "go-port", oracleCreation, goCreation),
		})
	}
	for i, oracleResult := range oracleBlocks {
		var goResult oraclediff.AudienceProbeBlock
		hasGo := i < len(goBlocks)
		if hasGo {
			goResult = goBlocks[i]
		}
		cmp := oraclediff.CompareProbeBlock(scenario, oracleResult, goResult, hasGo, nil)
		if cmp.Hollow {
			hollowSteps = append(hollowSteps, hollowPromptStep{
				block:   i,
				command: oracleResult.Command,
			})
		}
		diffs = append(diffs, cmp.Diff)
	}

	if err := retainEvidence(os.Getenv("DP_ORACLE_EVIDENCE_ROOT"), os.Getenv("DP_ORACLE_EVIDENCE"), h.cDrawLog, h.goDrawLog, diffs, h.oracleEngine.log(), h.goEngine.log()); err != nil {
		return err
	}

	fmt.Printf("hollow-prompt-steps\tcount=%d\n", len(hollowSteps))
	for _, hs := range hollowSteps {
		fmt.Printf("hollow-prompt-step\tblock=%d\tcommand=%s\n", hs.block, hs.command)
	}

	probeSetupRefusals := oraclediff.CheckProbeSetupRefusalsForScenario(oracleBlocks, scenario.ProbeSetupRefusalReasons)
	fmt.Printf("probe-setup-refusals\tcount=%d\n", len(probeSetupRefusals))
	for _, hit := range probeSetupRefusals {
		fmt.Printf("probe-setup-refusal\tstep=%d\tcmd=%q\tline=%q\tcite=%s\n", hit.StepIndex, hit.Step, hit.Line, hit.Cite)
	}
	if enforceProbeSetup && len(probeSetupRefusals) > 0 {
		h := probeSetupRefusals[0]
		return fmt.Errorf("probe-setup-refused: probe step %d %q engine=c: %s (%s)", h.StepIndex, h.Step, h.Line, h.Cite)
	}

	// Per-block divergence fingerprints: the regression driver pins the SHAPE of
	// ledger-expected divergences so a scenario-level baseline can never bless an
	// UNRELATED new divergence inside the same scenario.
	for _, d := range diffs {
		if d.Diff != "" {
			fmt.Printf("divergence-fingerprint\t%s\t%s\n", d.Command, oraclediff.DiffFingerprint(d.Diff))
		}
	}

	fmt.Print(oraclediff.Report(oraclediff.ReportMeta{
		Scenario:   scenario.Name,
		OracleAddr: h.oracleAddr,
		GoAddr:     h.goAddr,
		Seed:       seed,
	}, diffs))
	if showOracle {
		fmt.Print(oracleBlocksText(diffs))
	}
	if dumpOracle != "" {
		// Written before the divergence check on purpose: coverage is a claim
		// about what C printed, and a divergent scenario still printed it.
		if err := writeOracleDump(dumpOracle, scenario.Name, diffs); err != nil {
			return err
		}
	}
	if showGoLog {
		fmt.Println("go port server log:")
		fmt.Print(h.goEngine.log())
	}
	if h.scriptTwinPath != "" {
		expected, err := os.ReadFile(h.scriptTwinPath)
		if err != nil {
			return fmt.Errorf("read script twin: %w", err)
		}
		cPath := filepath.Join(h.oracleData, "scripts", filepath.FromSlash(scenario.ScriptTwin.Path))
		goPath := filepath.Join(h.goWorld, "scripts", filepath.FromSlash(scenario.ScriptTwin.Path))
		cSaved, err := os.ReadFile(cPath)
		if err != nil {
			return fmt.Errorf("read saved C script twin: %w", err)
		}
		goSaved, err := os.ReadFile(goPath)
		if err != nil {
			return fmt.Errorf("read saved Go script twin: %w", err)
		}
		if !bytes.Equal(expected, cSaved) || !bytes.Equal(expected, goSaved) {
			return fmt.Errorf("script twin divergence for %s", scenario.ScriptTwin.Path)
		}
		sum := sha256.Sum256(expected)
		fmt.Printf("script-twin: %s sha256=%x\n", scenario.ScriptTwin.Path, sum)
	}
	drawMismatch := false
	if drawParity {
		var err error
		if drawMismatch, err = reportDrawParity(h.cDrawLog, h.goDrawLog, h.oracleDraws, h.goDraws); err != nil {
			return err
		}
	}
	for _, d := range diffs {
		if d.Diff != "" {
			return errDivergence
		}
	}
	if drawMismatch {
		return errDrawDivergence
	}
	return nil
}

func printCaptureStats(blocks []oraclediff.AudienceProbeBlock) {
	empty, closedEmpty := 0, 0
	for _, block := range blocks {
		if block.Output == "" {
			if block.Closed {
				closedEmpty++
			} else {
				empty++
			}
		}
	}
	fmt.Printf("capture-statistics\tblocks=%d\tempty-open=%d\tempty-closed=%d\n", len(blocks), empty, closedEmpty)
}

func withCloseMarker(raw string, closed bool) string {
	return oraclediff.WithCloseMarker(raw, closed)
}

type hollowPromptStep struct {
	block   int
	command string
}

func isHollowPromptStep(command, audience, oracleRaw, goRaw, oracleBefore, goBefore, oracleAfter, goAfter string) bool {
	return oraclediff.IsHollowPromptStep(command, audience, oracleRaw, goRaw, oracleBefore, goBefore, oracleAfter, goAfter)
}

// oracleBlocksText renders the normalized C blocks exactly as --show-oracle
// prints them, so a dump file is a verbatim copy of that output and a reader can
// diff the two by eye.
func oracleBlocksText(diffs []oraclediff.BlockDiff) string {
	var b strings.Builder
	b.WriteString("normalized C oracle blocks:\n")
	for _, diff := range diffs {
		fmt.Fprintf(&b, "--- [%s]\n%s", diff.Command, diff.Oracle)
	}
	return b.String()
}

// writeOracleDump leaves one scenario's normalized C blocks on disk for
// cmd/dp-census-coverage. Default off: the census measures timing, and a full
// corpus run writes one small file per scenario.
func writeOracleDump(dir, scenario string, diffs []oraclediff.BlockDiff) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create oracle dump directory: %w", err)
	}
	path := filepath.Join(dir, scenario+".txt")
	if err := os.WriteFile(path, []byte(oracleBlocksText(diffs)), 0o644); err != nil {
		return fmt.Errorf("write oracle dump: %w", err)
	}
	return nil
}

func prepareOracleData(source, destination string, emptyPlayers bool) error {
	if err := os.CopyFS(destination, os.DirFS(source)); err != nil {
		return fmt.Errorf("copy C oracle lib to throwaway directory: %w", err)
	}
	if err := makeCPlayerFileDirs(destination); err != nil {
		return err
	}
	if !emptyPlayers {
		return nil
	}
	playersPath := filepath.Join(destination, "etc", "players")
	if err := os.WriteFile(playersPath, nil, 0o600); err != nil {
		return fmt.Errorf("empty disposable C oracle player file: %w", err)
	}
	return nil
}

// cPlayerFileDirs are the per-player file trees get_filename() writes into
// (src/utils.c: plrpoof, plralias, plrobjs, plrtext, each split A-E .. ZZZ).
// A production C lib has them; the checked-in oracle lib does not, and C's
// writers fail silently without them: Crash_rentsave returns before taking a
// quitter's objects, so extract_char dropped a legally-quitting player's gear
// on the floor in the harness only.
var cPlayerFileDirs = []string{"plrpoof", "plralias", "plrobjs", "plrtext"}

var cPlayerFileBuckets = []string{"A-E", "F-J", "K-O", "P-T", "U-Z", "ZZZ"}

func makeCPlayerFileDirs(lib string) error {
	for _, dir := range cPlayerFileDirs {
		for _, bucket := range cPlayerFileBuckets {
			if err := os.MkdirAll(filepath.Join(lib, dir, bucket), 0o750); err != nil {
				return fmt.Errorf("create C player file directory %s/%s: %w", dir, bucket, err)
			}
		}
	}
	return nil
}

const cHouseControlRecordSize = 520

func houseFixtureUint32(field string, value int) (uint32, error) {
	if value < 0 || int64(value) > int64(^uint32(0)) {
		return 0, fmt.Errorf("house fixture %s %d does not fit uint32", field, value)
	}
	return uint32(value), nil
}

func houseFixtureUint64(field string, value int64) (uint64, error) {
	if value < 0 {
		return 0, fmt.Errorf("house fixture %s %d does not fit uint64", field, value)
	}
	return uint64(value), nil
}

// applyOracleHouseControlFixtures writes the native 64-bit Linux C record
// consumed by House_boot (src/house.h:31-47). The oracle and the Go fixture
// share the house identity, owner, key, and optional guest IDs; all other
// record bytes remain zero, just as a newly built C house record does.
func applyOracleHouseControlFixtures(oracleData string, fixtures []oraclediff.HouseControlFixture) error {
	if len(fixtures) == 0 {
		return nil
	}
	data := make([]byte, 0, len(fixtures)*cHouseControlRecordSize)
	for _, fixture := range fixtures {
		vnum, err := houseFixtureUint32("vnum", fixture.VNum)
		if err != nil {
			return err
		}
		atrium, err := houseFixtureUint32("atrium", fixture.Atrium)
		if err != nil {
			return err
		}
		exitNum, err := houseFixtureUint32("exit number", fixture.ExitNum)
		if err != nil {
			return err
		}
		owner, err := houseFixtureUint64("owner", fixture.Owner)
		if err != nil {
			return err
		}
		key, err := houseFixtureUint32("key", fixture.Key)
		if err != nil {
			return err
		}
		if len(fixture.Guests) > 50 {
			return fmt.Errorf("house fixture has %d guest IDs; maximum is 50", len(fixture.Guests))
		}
		record := make([]byte, cHouseControlRecordSize)
		binary.LittleEndian.PutUint32(record[0:], vnum)
		binary.LittleEndian.PutUint32(record[4:], atrium)
		binary.LittleEndian.PutUint32(record[8:], exitNum)
		binary.LittleEndian.PutUint32(record[24:], 0) // HOUSE_PRIVATE
		binary.LittleEndian.PutUint64(record[32:], owner)
		binary.LittleEndian.PutUint32(record[40:], uint32(len(fixture.Guests))) // #nosec G115 -- guest count is capped at 50 above; wire field is uint32.
		for i, guestID := range fixture.Guests {
			guest, err := houseFixtureUint64("guest ID", guestID)
			if err != nil || guest == 0 {
				if err == nil {
					err = fmt.Errorf("house fixture guest ID must be positive")
				}
				return err
			}
			binary.LittleEndian.PutUint64(record[48+i*8:], guest)
		}
		binary.LittleEndian.PutUint32(record[456:], key)
		data = append(data, record...)
	}
	path := filepath.Join(oracleData, "etc", "hcontrol")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

const (
	cClanRecordSize       = 1568
	cClanRecordNameOffset = 4
	cClanRecordSpells     = 464
)

// applyOracleClanRecordFixtures writes the 64-bit Linux C clan_rec records
// consumed by init_clans (src/clan.c:836-861; src/clan.h:61-78). These offsets
// include the native padding before long and char* fields. Unspecified record
// bytes are zero, matching a newly initialized clan.
func applyOracleClanRecordFixtures(oracleData string, fixtures []oraclediff.ClanRecordFixture) error {
	if len(fixtures) == 0 {
		return nil
	}
	if len(fixtures) > 20 {
		return fmt.Errorf("clan fixture has %d records; maximum is 20", len(fixtures))
	}
	data := make([]byte, 4+len(fixtures)*cClanRecordSize)
	binary.LittleEndian.PutUint32(data, uint32(len(fixtures))) // #nosec G115 -- len(fixtures) is capped at 20 above.
	for i, fixture := range fixtures {
		record := data[4+i*cClanRecordSize : 4+(i+1)*cClanRecordSize]
		binary.LittleEndian.PutUint32(record, uint32(fixture.ID)) // #nosec G115 -- fixture parser restricts the value to C's int32 range.
		copy(record[cClanRecordNameOffset:cClanRecordNameOffset+32], fixture.Name)
		for spellIndex, spell := range fixture.Spells {
			binary.LittleEndian.PutUint32(record[cClanRecordSpells+spellIndex*4:], uint32(spell)) // #nosec G115 -- preserve the int32 bit pattern used by C.
		}
	}
	path := filepath.Join(oracleData, "etc", "clans")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func applyGoClanRecordFixtures(gameRoot string, fixtures []oraclediff.ClanRecordFixture) error {
	if len(fixtures) == 0 {
		return nil
	}
	type clanRecord struct {
		ID          int32      `json:"id"`
		Name        string     `json:"name"`
		Ranks       int        `json:"ranks"`
		RankName    [20]string `json:"rank_name"`
		Treasure    int64      `json:"treasure"`
		Members     int        `json:"members"`
		Power       int        `json:"power"`
		AppFee      int        `json:"app_fee"`
		Dues        int        `json:"dues"`
		Spells      [5]int32   `json:"spells"`
		ApplLevel   int        `json:"app_level"`
		Privilege   [20]int    `json:"privilege"`
		AtWar       [4]int     `json:"at_war"`
		Plan        string     `json:"plan"`
		Description string     `json:"description"`
		Private     int        `json:"private"`
	}
	records := make([]clanRecord, 0, len(fixtures))
	for _, fixture := range fixtures {
		records = append(records, clanRecord{ID: fixture.ID, Name: fixture.Name, Spells: fixture.Spells})
	}
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal clan records: %w", err)
	}
	path := filepath.Join(gameRoot, "data", "clans.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create Go clan data directory: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func applyGoHouseControlFixtures(goWork string, fixtures []oraclediff.HouseControlFixture) error {
	if len(fixtures) == 0 {
		return nil
	}
	type houseControl struct {
		VNum        int       `json:"vnum"`
		Atrium      int       `json:"atrium"`
		ExitNum     int       `json:"exit_num"`
		BuiltOn     int64     `json:"built_on"`
		Mode        int       `json:"mode"`
		Owner       int64     `json:"owner"`
		NumOfGuests int       `json:"num_of_guests"`
		Guests      [50]int64 `json:"guests"`
		LastPayment int64     `json:"last_payment"`
		Key         int       `json:"key"`
		Spare1      int64     `json:"spare1"`
		Spare2      int64     `json:"spare2"`
		Spare3      int64     `json:"spare3"`
		Spare4      int64     `json:"spare4"`
		Spare5      int64     `json:"spare5"`
		Spare6      int64     `json:"spare6"`
		Spare7      int64     `json:"spare7"`
	}
	records := make([]houseControl, 0, len(fixtures))
	for _, fixture := range fixtures {
		records = append(records, houseControl{
			VNum: fixture.VNum, Atrium: fixture.Atrium, ExitNum: fixture.ExitNum, Owner: fixture.PortOwner,
			NumOfGuests: len(fixture.Guests), Guests: houseFixtureGuestArray(fixture.Guests), Key: fixture.Key,
		})
	}
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal house controls: %w", err)
	}
	houseDir := filepath.Join(goWork, "house")
	if err := os.MkdirAll(houseDir, 0o750); err != nil {
		return fmt.Errorf("create %s: %w", houseDir, err)
	}
	path := filepath.Join(houseDir, "house_control.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func houseFixtureGuestArray(guestIDs []int64) (guests [50]int64) {
	for i, id := range guestIDs {
		if i == len(guests) {
			break
		}
		guests[i] = id
	}
	return guests
}

// prepareGoReloginDB creates the port's throwaway SQLite store. The C oracle's
// copied lib keeps its existing player file unless the scenario empties it, and
// the Go store mirrors that at boot: an empty-players scenario starts with an
// empty store on both sides; every other scenario seeds a Go twin of every
// char_file_u record in C's shipped player file and advances the ID sequence
// past the highest shipped idnum (build_player_index / create_entry, src/db.c).
func prepareGoReloginDB(goWork string, emptyPlayers, _ bool, shippedPfile string) (string, error) {
	url := "sqlite://" + filepath.Join(goWork, "relogin.db")
	if emptyPlayers {
		return url, nil
	}
	store, err := db.New(url)
	if err != nil {
		return "", fmt.Errorf("create relogin store: %w", err)
	}
	defer func() { _ = store.Close() }()

	records, top, err := decodeShippedPlayers(shippedPfile)
	if err != nil {
		return "", err
	}
	for _, record := range records {
		if err := store.CreatePlayer(record); err != nil {
			return "", fmt.Errorf("seed relogin store (%s): %w", record.Name, err)
		}
		if record.FailedLoginAttempts > 0 {
			// The insert statement does not carry the failed-login counter; the
			// shipped bad_pws would otherwise be lost.
			if err := store.SetFailedLoginAttempts(record.ID, record.FailedLoginAttempts); err != nil {
				return "", fmt.Errorf("seed relogin store login counter (%s): %w", record.Name, err)
			}
		}
	}
	// C's next fresh mortal takes ++top_idnum from the shipped player file in
	// every non-empty mode; without advancing the sequence the port's IDs
	// diverge in stat/set/whois/finger output.
	if err := store.SetNextPlayerID(top + 1); err != nil {
		return "", fmt.Errorf("seed relogin store id sequence: %w", err)
	}
	return url, nil
}

const shippedPlayerRecordSize = 1656

// decodeShippedPlayers decodes every char_file_u record in C's shipped player
// file and returns the decoded Go PlayerRecords together with C's top_idnum.
// The layout is frozen by the struct's *DO*NOT*CHANGE* warnings (src/structs.h):
// sizeof 1656, idnum at offset 392 (char_specials_saved.idnum, 64-bit long).
func decodeShippedPlayers(pfile string) ([]*db.PlayerRecord, int64, error) {
	data, err := os.ReadFile(filepath.Clean(pfile)) // #nosec G703 -- harness-joined path under the C oracle checkout, never request-derived
	if err != nil {
		return nil, 0, fmt.Errorf("read shipped player file: %w", err)
	}
	if len(data) == 0 || len(data)%shippedPlayerRecordSize != 0 {
		return nil, 0, fmt.Errorf("shipped player file %s is %d bytes, expected non-empty multiple of %d-byte records", pfile, len(data), shippedPlayerRecordSize)
	}
	records := make([]*db.PlayerRecord, 0, len(data)/shippedPlayerRecordSize)
	var top int64
	for off := 0; off+shippedPlayerRecordSize <= len(data); off += shippedPlayerRecordSize {
		rec, idnum, err := decodeShippedPlayerRecord(data[off : off+shippedPlayerRecordSize])
		if err != nil {
			return nil, 0, fmt.Errorf("record at offset %d: %w", off, err)
		}
		records = append(records, rec)
		if idnum > top {
			top = idnum
		}
	}
	return records, top, nil
}

func readCString(b []byte) string {
	if idx := bytes.IndexByte(b, 0); idx >= 0 {
		b = b[:idx]
	}
	return string(b)
}

func cSexToGo(cSex byte) int {
	switch cSex {
	case 1: // C SEX_MALE
		return game.SexMale
	case 2: // C SEX_FEMALE
		return game.SexFemale
	default: // C SEX_NEUTRAL (0)
		return game.SexNeutral
	}
}

func decodeShippedPlayerRecord(rec []byte) (*db.PlayerRecord, int64, error) {
	const (
		offName          = 0
		lenName          = 21
		offDescription   = 21
		lenDescription   = 240
		offTitle         = 261
		lenTitle         = 81
		offSex           = 342
		offClass         = 343
		offLevel         = 344
		offHometown      = 346
		offBirth         = 352
		offPlayed        = 360
		offWeight        = 364
		offHeight        = 365
		offPwd           = 366
		lenPwd           = 11
		offAlignment     = 384
		offIDNum         = 392
		offSkills        = 448
		lenSkills        = 201
		offWimpLevel     = 656
		offFreezeLevel   = 660
		offInvisLevel    = 662
		offLoadRoom      = 664
		offPref          = 668
		offBadPws        = 684
		offConditions    = 685
		offRace          = 712
		offOrigCon       = 716
		offClanRank      = 717
		offSpellsToLearn = 720
		offOlcZone       = 724
		offClan          = 744
		offAbilities     = 808
		offMana          = 816
		offMaxMana       = 818
		offHit           = 820
		offMaxHit        = 822
		offMove          = 824
		offMaxMove       = 826
		offArmor         = 828
		offGold          = 832
		offBankGold      = 836
		offExp           = 840
		offHitroll       = 844
		offDamroll       = 845
		offLastLogon     = 1616
		offHost          = 1624
		lenHost          = 31
	)

	name := readCString(rec[offName : offName+lenName])
	description := readCString(rec[offDescription : offDescription+lenDescription])
	title := readCString(rec[offTitle : offTitle+lenTitle])
	sex := cSexToGo(rec[offSex])
	class := int(rec[offClass])
	level := int(rec[offLevel])
	hometown := int(int16(binary.LittleEndian.Uint16(rec[offHometown : offHometown+2]))) // #nosec G115 -- src/structs.h char_file_u.hometown is C sh_int.
	birth := int64(binary.LittleEndian.Uint64(rec[offBirth : offBirth+8]))               // #nosec G115 -- src/structs.h char_file_u.birth is signed C time_t.
	played := int64(int32(binary.LittleEndian.Uint32(rec[offPlayed : offPlayed+4])))     // #nosec G115 -- src/structs.h char_file_u.played is C int.
	weight := int(rec[offWeight])
	height := int(rec[offHeight])
	cPwd := readCString(rec[offPwd : offPwd+lenPwd])
	alignment := int(int32(binary.LittleEndian.Uint32(rec[offAlignment : offAlignment+4]))) // #nosec G115 -- src/structs.h char_special_data_saved.alignment is C int.
	rawID := binary.LittleEndian.Uint64(rec[offIDNum : offIDNum+8])
	if rawID > math.MaxInt64 {
		return nil, 0, fmt.Errorf("idnum %d overflows int64", rawID)
	}
	idnum := int64(rawID) // #nosec G115 -- src/structs.h char_special_data_saved.idnum is C long; the max check above rejects overflow.

	wimpLevel := int(int32(binary.LittleEndian.Uint32(rec[offWimpLevel : offWimpLevel+4]))) // #nosec G115 -- src/structs.h player_special_data_saved.wimp_level is C int.
	freezeLevel := int(rec[offFreezeLevel])
	invisLevel := int(int16(binary.LittleEndian.Uint16(rec[offInvisLevel : offInvisLevel+2]))) // #nosec G115 -- src/structs.h player_special_data_saved.invis_level is C sh_int.
	loadRoom := int(int16(binary.LittleEndian.Uint16(rec[offLoadRoom : offLoadRoom+2])))       // #nosec G115 -- src/structs.h player_special_data_saved.load_room is C sh_int.
	pref0 := binary.LittleEndian.Uint32(rec[offPref : offPref+4])
	badPws := int(rec[offBadPws])
	condDrunk := int(int8(rec[offConditions]))                               // #nosec G115 -- src/structs.h player_special_data_saved.conditions uses C sbyte.
	condFull := int(int8(rec[offConditions+1]))                              // #nosec G115 -- src/structs.h player_special_data_saved.conditions uses C sbyte.
	condThirst := int(int8(rec[offConditions+2]))                            // #nosec G115 -- src/structs.h player_special_data_saved.conditions uses C sbyte.
	race := int(int32(binary.LittleEndian.Uint32(rec[offRace : offRace+4]))) // #nosec G115 -- src/structs.h player_special_data_saved.race is C int.
	origCon := int(rec[offOrigCon])
	clanRank := int(rec[offClanRank])
	spellsToLearn := int(int32(binary.LittleEndian.Uint32(rec[offSpellsToLearn : offSpellsToLearn+4]))) // #nosec G115 -- src/structs.h player_special_data_saved.spells_to_learn is C int.
	olcZone := int(int32(binary.LittleEndian.Uint32(rec[offOlcZone : offOlcZone+4])))                   // #nosec G115 -- src/structs.h player_special_data_saved.olc_zone is C int.
	clan := int(int32(binary.LittleEndian.Uint32(rec[offClan : offClan+4])))                            // #nosec G115 -- src/structs.h player_special_data_saved.clan is C int.

	stats := game.CharStats{
		Str:    int(int8(rec[offAbilities])),   // #nosec G115 -- src/structs.h char_ability_data.str is C sbyte.
		StrAdd: int(int8(rec[offAbilities+1])), // #nosec G115 -- src/structs.h char_ability_data.str_add is C sbyte.
		Int:    int(int8(rec[offAbilities+2])), // #nosec G115 -- src/structs.h char_ability_data.intel is C sbyte.
		Wis:    int(int8(rec[offAbilities+3])), // #nosec G115 -- src/structs.h char_ability_data.wis is C sbyte.
		Dex:    int(int8(rec[offAbilities+4])), // #nosec G115 -- src/structs.h char_ability_data.dex is C sbyte.
		Con:    int(int8(rec[offAbilities+5])), // #nosec G115 -- src/structs.h char_ability_data.con is C sbyte.
		Cha:    int(int8(rec[offAbilities+6])), // #nosec G115 -- src/structs.h char_ability_data.cha is C sbyte.
	}

	p := game.RestoreCharacterWithStats(int(idnum), name, class, race, stats)
	p.Sex = sex
	p.Description = description
	game.SetTitle(p, title)
	p.SetLevel(level)
	if p.Inventory != nil {
		p.Inventory.SetCapacity(p.GetStr(), p.GetStrAdd(), p.GetDex(), p.GetLevel())
	}
	p.SetExp(int(int32(binary.LittleEndian.Uint32(rec[offExp : offExp+4]))))              // #nosec G115 -- src/structs.h char_point_data.exp is C int.
	p.Mana = int(int16(binary.LittleEndian.Uint16(rec[offMana : offMana+2])))             // #nosec G115 -- src/structs.h char_point_data.mana is C sh_int.
	p.MaxMana = int(int16(binary.LittleEndian.Uint16(rec[offMaxMana : offMaxMana+2])))    // #nosec G115 -- src/structs.h char_point_data.max_mana is C sh_int.
	p.Health = int(int16(binary.LittleEndian.Uint16(rec[offHit : offHit+2])))             // #nosec G115 -- src/structs.h char_point_data.hit is C sh_int.
	p.MaxHealth = int(int16(binary.LittleEndian.Uint16(rec[offMaxHit : offMaxHit+2])))    // #nosec G115 -- src/structs.h char_point_data.max_hit is C sh_int.
	p.Move = int(int16(binary.LittleEndian.Uint16(rec[offMove : offMove+2])))             // #nosec G115 -- src/structs.h char_point_data.move is C sh_int.
	p.MaxMove = int(int16(binary.LittleEndian.Uint16(rec[offMaxMove : offMaxMove+2])))    // #nosec G115 -- src/structs.h char_point_data.max_move is C sh_int.
	p.AC = int(int16(binary.LittleEndian.Uint16(rec[offArmor : offArmor+2])))             // #nosec G115 -- src/structs.h char_point_data.armor is C sh_int.
	p.Gold = int(int32(binary.LittleEndian.Uint32(rec[offGold : offGold+4])))             // #nosec G115 -- src/structs.h char_point_data.gold is C int.
	p.BankGold = int(int32(binary.LittleEndian.Uint32(rec[offBankGold : offBankGold+4]))) // #nosec G115 -- src/structs.h char_point_data.bank_gold is C int.
	p.Hitroll = int(int8(rec[offHitroll]))                                                // #nosec G115 -- src/structs.h char_point_data.hitroll is C sbyte.
	p.Damroll = int(int8(rec[offDamroll]))                                                // #nosec G115 -- src/structs.h char_point_data.damroll is C sbyte.
	p.Alignment = alignment
	p.Hometown = hometown
	p.Height = height
	p.Weight = weight
	p.Birth = birth
	p.PlayedDuration = played
	p.OrigCon = origCon
	p.WimpLevel = wimpLevel
	p.FreezeLevel = freezeLevel
	p.InvisLevel = invisLevel
	p.Practices = spellsToLearn
	p.ClanID = clan
	p.ClanRank = clanRank
	p.Conditions[game.CondDrunk] = condDrunk
	p.Conditions[game.CondFull] = condFull
	p.Conditions[game.CondThirst] = condThirst
	p.Drunk = condDrunk
	p.Hunger = condFull
	p.Thirst = condThirst

	p.SetPlrFlag(game.PrfDisphp, pref0&(1<<4) != 0)
	p.SetPlrFlag(game.PrfDispmmana, pref0&(1<<5) != 0)
	p.SetPlrFlag(game.PrfDispmove, pref0&(1<<6) != 0)
	p.SetAutoExit(pref0&(1<<7) != 0)

	for num := 1; num < lenSkills; num++ {
		val := int(rec[offSkills+num])
		if val <= 0 {
			continue
		}
		skillName := game.SkillStorageName(num)
		if skillName != "" {
			p.SetSkill(skillName, val)
		}
	}

	room := loadRoom
	if room < 0 {
		if level >= game.LVL_IMMORT {
			room = game.ImmortStartRoom
		} else {
			room = game.MortalStartRoom
		}
	}
	p.SetRoom(room)

	lastLogon := int64(binary.LittleEndian.Uint64(rec[offLastLogon : offLastLogon+8])) // #nosec G115 -- src/structs.h char_file_u.last_logon is signed C time_t.
	p.LastLogon = lastLogon
	host := readCString(rec[offHost : offHost+lenHost])

	record, err := db.PlayerToRecord(p, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("encode %s twin: %w", name, err)
	}
	record.OlcZone = olcZone
	record.Host = host
	record.FailedLoginAttempts = badPws
	record.LastLogon = lastLogon
	if strings.EqualFold(name, "Testor") {
		// The password is the one the C record has verified since the pfile
		// shipped: "testpassword". Other shipped records hold C DES crypt()
		// hashes whose plaintext is not in the repo.
		hash, err := bcrypt.GenerateFromPassword([]byte("testpassword"), bcrypt.MinCost)
		if err != nil {
			return nil, 0, fmt.Errorf("hash %s twin password: %w", name, err)
		}
		record.Password = string(hash)
	} else {
		record.Password = cPwd
	}
	return record, idnum, nil
}

func oracleServerEnv(base []string, seed, pinnedTime string, extra ...string) []string {
	env := make([]string, 0, len(base)+3+len(extra))
	for _, entry := range base {
		if !strings.HasPrefix(entry, "DP_SQLITE_SYNCHRONOUS=") {
			env = append(env, entry)
		}
	}
	env = append(env, "DP_SEED="+seed, "DP_CLOCK=1", "DP_FIXED_TIME="+pinnedTime)
	return append(env, extra...)
}

func goServerEnv(base []string, seed, pinnedTime string, drawParity bool, goDrawLog string, emptyPlayers bool) []string {
	env := make([]string, 0, len(base)+8)
	env = append(env, base...)
	env = append(
		env,
		"DP_SEED="+seed,
		"DP_CLOCK=1",
		"DP_SQLITE_SYNCHRONOUS=NORMAL",
		"DP_FIXED_TIME="+pinnedTime,
		"JWT_SECRET=oracle-diff-secret-at-least-32-characters-long",
		"ENVIRONMENT=development",
	)
	if drawParity {
		env = append(env, "DP_DRAW_LOG=1", "DP_DRAW_LOG_FILE="+goDrawLog)
	}
	return withFreshMUDEnv(env, emptyPlayers)
}

func withFreshMUDEnv(env []string, enabled bool) []string {
	filtered := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(entry, "DP_FRESH_MUD=") && !strings.HasPrefix(entry, "DP_ALLOW_NO_DB=") {
			filtered = append(filtered, entry)
		}
	}
	// DP_ALLOW_NO_DB is stripped and never set: a census run must not fall back
	// to a store-less boot (the no-persistence guard below classifies that INFRA).
	if enabled {
		filtered = append(filtered, "DP_FRESH_MUD=1")
	}
	return filtered
}

func probeClients(primary oraclediff.Conn, peers map[string]oraclediff.Conn, actorName string) (oraclediff.Conn, map[string]oraclediff.Conn) {
	if actorName == "" {
		return primary, peers
	}
	audience := make(map[string]oraclediff.Conn, len(peers))
	audience["primary"] = primary
	for name, conn := range peers {
		if name != actorName {
			audience[name] = conn
		}
	}
	return peers[actorName], audience
}

func drainClients(quiescence time.Duration, primary oraclediff.Conn, peers map[string]oraclediff.Conn) error {
	if _, err := primary.ReadUntilQuiescent(quiescence); err != nil {
		return fmt.Errorf("actor: %w", err)
	}
	// Peers drain concurrently — each keeps its own quiescence window —
	// with per-connection errors reported under the same "name: err" text
	// the sequential loop produced (the actor keeps first-error precedence).
	var mu sync.Mutex
	firstErr := error(nil)
	var wg sync.WaitGroup
	for name, conn := range peers {
		wg.Add(1)
		go func(name string, conn oraclediff.Conn) {
			defer wg.Done()
			if _, err := conn.ReadUntilQuiescent(quiescence); err != nil {
				mu.Lock()
				defer mu.Unlock()
				if firstErr == nil {
					firstErr = fmt.Errorf("%s: %w", name, err)
				}
			}
		}(name, conn)
	}
	wg.Wait()
	return firstErr
}

func applyObjectFixtures(worldDir string, fixtures []oraclediff.ObjectFixture) error {
	for _, fixture := range fixtures {
		if err := makeScrollFixtureInert(worldDir, fixture.ObjectVNum); err != nil {
			return err
		}
	}
	return nil
}

func applyObjectSpawnFixtures(worldDir string, fixtures []oraclediff.ObjectSpawnFixture) error {
	for _, fixture := range fixtures {
		path := filepath.Join(worldDir, "zon", fmt.Sprintf("%d.zon", fixture.ZoneNumber))
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read zone %d: %w", fixture.ZoneNumber, err)
		}
		marker := []byte("\nS\n$")
		index := bytes.LastIndex(data, marker)
		if index < 0 {
			return fmt.Errorf("zone %d has no terminal reset marker", fixture.ZoneNumber)
		}
		command := fmt.Sprintf("\nO 0 %d %d %d", fixture.ObjectVNum, fixture.MaxExisting, fixture.RoomVNum)
		updated := make([]byte, 0, len(data)+len(command))
		updated = append(updated, data[:index]...)
		updated = append(updated, command...)
		updated = append(updated, data[index:]...)
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat zone %d: %w", fixture.ZoneNumber, err)
		}
		if err := os.WriteFile(path, updated, info.Mode().Perm()); err != nil { // #nosec G703 -- dev oracle-diff harness; path is a filepath.Join of a trusted world dir and an integer vnum, not request-derived
			return fmt.Errorf("write zone %d: %w", fixture.ZoneNumber, err)
		}
	}
	return nil
}

func applyMobFixtures(worldDir string, fixtures []oraclediff.MobFixture) error {
	for _, fixture := range fixtures {
		path := filepath.Join(worldDir, "zon", fmt.Sprintf("%d.zon", fixture.ZoneNumber))
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read zone %d: %w", fixture.ZoneNumber, err)
		}
		marker := []byte("\nS\n$")
		index := bytes.LastIndex(data, marker)
		if index < 0 {
			return fmt.Errorf("zone %d has no terminal reset marker", fixture.ZoneNumber)
		}
		command := fmt.Sprintf("\nM 0 %d %d %d", fixture.MobVNum, fixture.MaxExisting, fixture.RoomVNum)
		updated := make([]byte, 0, len(data)+len(command))
		updated = append(updated, data[:index]...)
		updated = append(updated, command...)
		updated = append(updated, data[index:]...)
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat zone %d: %w", fixture.ZoneNumber, err)
		}
		if err := os.WriteFile(path, updated, info.Mode().Perm()); err != nil { // #nosec G703 -- dev oracle-diff harness; path is a filepath.Join of a trusted world dir and an integer vnum, not request-derived
			return fmt.Errorf("write zone %d: %w", fixture.ZoneNumber, err)
		}
	}
	return nil
}

func applyMobObjectFixtures(worldDir string, fixtures []oraclediff.MobObjectFixture) error {
	for _, fixture := range fixtures {
		path := filepath.Join(worldDir, "zon", fmt.Sprintf("%d.zon", fixture.ZoneNumber))
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read zone %d: %w", fixture.ZoneNumber, err)
		}
		marker := []byte("\nS\n$")
		index := bytes.LastIndex(data, marker)
		if index < 0 {
			return fmt.Errorf("zone %d has no terminal reset marker", fixture.ZoneNumber)
		}
		mobPrefix := []byte(fmt.Sprintf("\nM 0 %d ", fixture.MobVNum))
		if !bytes.Contains(data[:index], mobPrefix) {
			return fmt.Errorf("zone %d has no preceding mob fixture for mob %d", fixture.ZoneNumber, fixture.MobVNum)
		}
		// A G command attaches to the most recently executed M command, and a
		// G before the terminal S therefore attaches to whatever mob the zone
		// loads last (Sol, #2174: zone 121's last M loads mob 8, so
		// keeper-directed G lines were silently re-gifted). Insert the G
		// directly after the requested mob's own M line, the way an authored
		// zone writes it, so the fixture attaches to the requested mob by
		// construction.
		mobLine := bytes.LastIndex(data[:index], mobPrefix)
		// mobLine points at the prefix's leading newline; the M line ends at
		// the next one. Keep walking past the G/E lines already following
		// that M (authored or from earlier fixtures) so multiple objects for
		// one mob land in fixture order.
		insertAt := mobLine + 1 + bytes.IndexByte(data[mobLine+1:], '\n')
		for {
			rest := data[insertAt+1:]
			if len(rest) == 0 || (rest[0] != 'G' && rest[0] != 'E') {
				break
			}
			next := bytes.IndexByte(rest, '\n')
			if next < 0 {
				break
			}
			insertAt += 1 + next
		}
		command := fmt.Sprintf("\nG 1 %d %d -1", fixture.ObjectVNum, fixture.MaxExisting)
		if fixture.WearPosition != nil {
			if *fixture.WearPosition < 0 || *fixture.WearPosition >= 22 {
				return fmt.Errorf("invalid equipment position %d", *fixture.WearPosition)
			}
			lastMob := 0
			for _, line := range strings.Split(string(data[:index]), "\n") {
				fields := strings.Fields(line)
				if len(fields) >= 3 && fields[0] == "M" {
					lastMob, _ = strconv.Atoi(fields[2])
				}
			}
			if lastMob != fixture.MobVNum {
				return fmt.Errorf("equipment fixture mob %d is not last M (%d)", fixture.MobVNum, lastMob)
			}
			command = fmt.Sprintf("\nE 1 %d %d %d", fixture.ObjectVNum, fixture.MaxExisting, *fixture.WearPosition)
		}
		updated := make([]byte, 0, len(data)+len(command))
		updated = append(updated, data[:insertAt]...)
		updated = append(updated, command...)
		updated = append(updated, data[insertAt:]...)
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat zone %d: %w", fixture.ZoneNumber, err)
		}
		if err := os.WriteFile(path, updated, info.Mode().Perm()); err != nil { // #nosec G703 -- dev oracle-diff harness; path is a filepath.Join of a trusted world dir and validated fixture values
			return fmt.Errorf("write zone %d: %w", fixture.ZoneNumber, err)
		}
	}
	return nil
}

// applyMobFlagFixtures sets or clears action flags on authoritative mob
// prototypes in disposable worlds. The fixture is intentionally restricted to
// the flags needed by focused vehicles: SENTINEL for stable placement,
// AGGRESSIVE/RANDZON for controlled combat, SPEC for a registered native
// procedure whose authored mob is dormant, and HELPER for the mobile_activity
// assist arms (src/mobact.c:284-302).
func applyMobFlagFixtures(worldDir string, fixtures []oraclediff.MobFlagFixture) error {
	for _, fixture := range fixtures {
		bit, ok := map[string]uint{"SPEC": 0, "SENTINEL": 1, "AGGRESSIVE": 5, "HELPER": 12, "AGGR24": 19, "RANDZON": 20}[strings.ToUpper(fixture.Flag)]
		if !ok {
			return fmt.Errorf("unsupported mob flag %q", fixture.Flag)
		}
		path := filepath.Join(worldDir, "mob", fmt.Sprintf("%d.mob", fixture.MobVNum/100))
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read mob file for vnum %d: %w", fixture.MobVNum, err)
		}
		lines := strings.Split(string(data), "\n")
		header := fmt.Sprintf("#%d", fixture.MobVNum)
		inTarget := false
		blocksClosed := 0
		patched := false
		for index, line := range lines {
			if strings.HasPrefix(line, "#") {
				inTarget = line == header
				blocksClosed = 0
				continue
			}
			if !inTarget || patched {
				continue
			}
			trimmed := strings.TrimSpace(line)
			if blocksClosed < 4 {
				if strings.HasSuffix(trimmed, "~") {
					blocksClosed++
				}
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 1 {
				return fmt.Errorf("mob %d action flag line %q is empty", fixture.MobVNum, line)
			}
			mask, parseErr := strconv.ParseUint(fields[0], 10, 64)
			if parseErr != nil {
				return fmt.Errorf("mob %d action flag line %q is invalid: %w", fixture.MobVNum, line, parseErr)
			}
			if fixture.Enabled {
				mask |= 1 << bit
			} else {
				mask &^= 1 << bit
			}
			fields[0] = strconv.FormatUint(mask, 10)
			lines[index] = strings.Join(fields, " ")
			patched = true
		}
		if !patched {
			return fmt.Errorf("mob %d not found or flag line not reached in %s", fixture.MobVNum, path)
		}
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat mob file for vnum %d: %w", fixture.MobVNum, err)
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), info.Mode().Perm()); err != nil { // #nosec G703 -- dev oracle-diff harness; path is a filepath.Join of a trusted world dir and an integer-derived vnum
			return fmt.Errorf("write mob file for vnum %d: %w", fixture.MobVNum, err)
		}
	}
	return nil
}

// applyMobAffFixtures patches a mob prototype's innate affected-by bitmask in
// a disposable world copy: the flag line after the vnum header's four
// ~-terminated text blocks carries act, then affected, as its first two
// fields. C's read_mobile copies those bits onto every instance, which is
// what mag_affects' mob-affection gate tests.
func applyMobAffFixtures(worldDir string, fixtures []oraclediff.MobAffFixture) error {
	for _, fixture := range fixtures {
		path := filepath.Join(worldDir, "mob", fmt.Sprintf("%d.mob", fixture.MobVNum/100))
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read mob file for vnum %d: %w", fixture.MobVNum, err)
		}
		lines := strings.Split(string(data), "\n")
		header := fmt.Sprintf("#%d", fixture.MobVNum)
		inTarget := false
		blocksClosed := 0
		patched := false
		for index, line := range lines {
			if strings.HasPrefix(line, "#") {
				inTarget = line == header
				blocksClosed = 0
				continue
			}
			if !inTarget || patched {
				continue
			}
			// Four Diku text blocks (alias, short, long, detail) precede the
			// flag line; each closes on a line ENDING with '~' — the marker may
			// be inline ("trainee guard~") or standalone ("~").
			trimmed := strings.TrimSpace(line)
			if blocksClosed < 4 {
				if strings.HasSuffix(trimmed, "~") {
					blocksClosed++
				}
				continue
			}
			// Flag-line layout (db.c parse_mobile): eight flag words — act
			// words 1-4, AFFECTED words 5-8 — then alignment, then the type
			// letter. The first affected word (fields[4]) carries AFF bits
			// 0-31, which is what the mob-affection gate tests.
			fields := strings.Fields(line)
			if len(fields) < 5 {
				return fmt.Errorf("mob %d flag line %q has no affected word", fixture.MobVNum, line)
			}
			fields[4] = fmt.Sprintf("%d", fixture.AffMask)
			lines[index] = strings.Join(fields, " ")
			patched = true
		}
		if !patched {
			return fmt.Errorf("mob %d not found or flag line not reached in %s", fixture.MobVNum, path)
		}
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat mob file for vnum %d: %w", fixture.MobVNum, err)
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), info.Mode().Perm()); err != nil { // #nosec G703 -- dev oracle-diff harness; path is a filepath.Join of a trusted world dir and an integer-derived file name
			return fmt.Errorf("write mob file for vnum %d: %w", fixture.MobVNum, err)
		}
	}
	return nil
}

// applyObjIndexFixtures adds filenames to the disposable obj index so
// the boot loader parses otherwise-unindexed .obj prototypes. The index is a
// whitespace-separated filename list terminated by "$" (db.c index_boot /
// parser indexedDataFileNames read the same format on both servers).
func applyObjIndexFixtures(worldDir string, fixtures []oraclediff.ObjIndexFixture) error {
	filenames := make([]string, 0, len(fixtures))
	for _, fixture := range fixtures {
		filenames = append(filenames, fixture.FileName)
	}
	return applyIndexFileFixtures(worldDir, "obj", ".obj", filenames)
}

// applyWldIndexFixtures adds filenames to the disposable wld/index so
// the boot loader parses otherwise-unindexed authoritative room files. The
// world-file index is a whitespace-separated list terminated by "$", just
// like the object index.
func applyWldIndexFixtures(worldDir string, fixtures []oraclediff.WldIndexFixture) error {
	filenames := make([]string, 0, len(fixtures))
	for _, fixture := range fixtures {
		filenames = append(filenames, fixture.FileName)
	}
	return applyIndexFileFixtures(worldDir, "wld", ".wld", filenames)
}

// applyIndexFileFixtures inserts each new numeric file at its own position
// before the index terminator. Existing entries retain their relative order;
// this matters because C's real_object() binary-searches index_boot order.
func applyIndexFileFixtures(worldDir, indexDir, extension string, fixtures []string) error {
	if len(fixtures) == 0 {
		return nil
	}
	path := filepath.Join(worldDir, indexDir, "index")
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s index: %w", indexDir, err)
	}
	number := func(name string) int {
		n, err := strconv.Atoi(strings.TrimSuffix(name, extension))
		if err != nil {
			return -1
		}
		return n
	}
	names := strings.Fields(string(data))
	terminator := slices.Index(names, "$")
	if terminator < 0 {
		return fmt.Errorf("%s index has no $ terminator", indexDir)
	}

	existing := make(map[string]struct{}, len(names))
	for _, name := range names[:terminator] {
		existing[name] = struct{}{}
	}
	added := make([]string, 0, len(fixtures))
	for _, name := range fixtures {
		if _, ok := existing[name]; ok {
			continue
		}
		existing[name] = struct{}{}
		added = append(added, name)
	}
	if len(added) == 0 {
		return nil
	}
	slices.SortStableFunc(added, func(a, b string) int {
		aNumber, bNumber := number(a), number(b)
		switch {
		case aNumber < bNumber:
			return -1
		case aNumber > bNumber:
			return 1
		default:
			return 0
		}
	})

	for _, name := range added {
		insertAt := slices.IndexFunc(names[:terminator], func(existingName string) bool {
			return number(existingName) > number(name)
		})
		if insertAt < 0 {
			insertAt = terminator
		}
		names = append(names, "")
		copy(names[insertAt+1:], names[insertAt:])
		names[insertAt] = name
		terminator++
	}

	updated := []byte(strings.Join(names, "\n") + "\n")
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat %s index: %w", indexDir, err)
	}
	if err := os.WriteFile(path, updated, info.Mode().Perm()); err != nil { // #nosec G703 -- dev oracle-diff harness; path is a filepath.Join of a trusted world dir
		return fmt.Errorf("write %s index: %w", indexDir, err)
	}
	return nil
}

func applyScriptlessMobFixtures(worldDir string, mobVNums []int) error {
	for _, mobVNum := range mobVNums {
		path := filepath.Join(worldDir, "mob", fmt.Sprintf("%d.mob", mobVNum/100))
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read mob zone %d: %w", mobVNum/100, err)
		}
		lines := strings.Split(string(data), "\n")
		inTarget := false
		found := false
		for index, line := range lines {
			if strings.HasPrefix(line, "#") {
				inTarget = line == fmt.Sprintf("#%d", mobVNum)
				continue
			}
			if inTarget && strings.HasPrefix(strings.TrimSpace(line), "Script:") {
				lines[index] = "* oracle fixture: " + line
				found = true
			}
		}
		if !found {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat mob zone %d: %w", mobVNum/100, err)
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), info.Mode().Perm()); err != nil { // #nosec G703 -- dev oracle-diff harness; path is a filepath.Join of a trusted world dir and an integer vnum, not request-derived
			return fmt.Errorf("write mob zone %d: %w", mobVNum/100, err)
		}
	}
	return nil
}

func applyQuietZoneFixtures(worldDir string, zoneNumbers []int) error {
	for _, zoneNumber := range zoneNumbers {
		path := filepath.Join(worldDir, "zon", fmt.Sprintf("%d.zon", zoneNumber))
		if err := quietMobResets(path); err != nil {
			return fmt.Errorf("quiet zone %d: %w", zoneNumber, err)
		}
	}
	return nil
}

func applyZoneCommandFixtures(worldDir string, fixtures []oraclediff.ZoneCommandFixture) error {
	for _, fixture := range fixtures {
		path := filepath.Join(worldDir, "zon", fmt.Sprintf("%d.zon", fixture.ZoneNumber))
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read zone %d: %w", fixture.ZoneNumber, err)
		}
		lines := strings.Split(string(data), "\n")
		inserted := false
		for i, line := range lines {
			if strings.TrimSpace(line) != "S" {
				continue
			}
			command := fmt.Sprintf("%s %d %d %d", fixture.Command, fixture.IfFlag, fixture.Arg1, fixture.Arg2)
			lines = append(lines[:i], append([]string{command}, lines[i:]...)...)
			inserted = true
			break
		}
		if !inserted {
			return fmt.Errorf("zone %d has no S terminator", fixture.ZoneNumber)
		}
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat zone %d: %w", fixture.ZoneNumber, err)
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), info.Mode().Perm()); err != nil { // #nosec G703 -- zone number is parsed and joined under a disposable world root
			return fmt.Errorf("write zone %d: %w", fixture.ZoneNumber, err)
		}
	}
	return nil
}

func applyQuietMobFixtures(worldDir string) error {
	paths, err := filepath.Glob(filepath.Join(worldDir, "zon", "*.zon"))
	if err != nil {
		return fmt.Errorf("list zone files: %w", err)
	}
	for _, path := range paths {
		if err := quietMobResets(path); err != nil {
			return err
		}
	}
	return nil
}

func quietMobResets(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	lines := strings.Split(string(data), "\n")
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "M ") || strings.HasPrefix(trimmed, "G ") || strings.HasPrefix(trimmed, "E ") {
			lines[index] = "* oracle fixture: " + line
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), info.Mode().Perm()); err != nil { // #nosec G703 -- dev oracle-diff harness; path is a filepath.Join of a trusted world dir and an integer vnum, not request-derived
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func makeScrollFixtureInert(worldDir string, objectVNum int) error {
	path := filepath.Join(worldDir, "obj", fmt.Sprintf("%d.obj", objectVNum/100))
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read object file for %d: %w", objectVNum, err)
	}
	startMarker := fmt.Sprintf("#%d\n", objectVNum)
	start := bytes.Index(data, []byte(startMarker))
	if start < 0 {
		return fmt.Errorf("object %d not found in %s", objectVNum, path)
	}
	end := bytes.Index(data[start+len(startMarker):], []byte("\n#"))
	if end < 0 {
		end = len(data) - start - len(startMarker)
	}
	end += start + len(startMarker)
	record := string(data[start:end])
	lines := strings.Split(record, "\n")
	changed := false
	for i := 0; i+1 < len(lines); i++ {
		fields := strings.Fields(lines[i])
		if len(fields) < 9 {
			continue
		}
		validFlags := true
		for _, field := range fields[:9] {
			if _, parseErr := strconv.Atoi(field); parseErr != nil {
				validFlags = false
				break
			}
		}
		if !validFlags {
			continue
		}
		values := strings.Fields(lines[i+1])
		if len(values) != 4 {
			return fmt.Errorf("object %d has invalid scroll values %q", objectVNum, lines[i+1])
		}
		fields[0] = "2"
		lines[i] = strings.Join(fields, " ")
		lines[i+1] = values[0] + " -1 -1 -1"
		changed = true
		break
	}
	if !changed {
		return fmt.Errorf("object %d is not a scroll fixture", objectVNum)
	}
	updated := append([]byte{}, data[:start]...)
	updated = append(updated, strings.Join(lines, "\n")...)
	updated = append(updated, data[end:]...)
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat object file for %d: %w", objectVNum, err)
	}
	if err := os.WriteFile(path, updated, info.Mode().Perm()); err != nil { // #nosec G703 -- dev oracle-diff harness; path is a filepath.Join of a trusted world dir and an integer vnum, not request-derived
		return fmt.Errorf("write object file for %d: %w", objectVNum, err)
	}
	return nil
}

// applyForceLoadFixtures rewrites one object prototype's load percent to a
// always-true 500% in each server's disposable world copy. Circle gates every
// zone-reset object load on percent_load (GET_OBJ_LOAD > uniform()*100), so a
// low-percent prototype would load — or not — on a seeded RNG draw and make
// spawn-obj fixtures probabilistic. The source world trees are never modified.
func applyForceLoadFixtures(worldDir string, objectVNums []int) error {
	for _, objectVNum := range objectVNums {
		if err := forceObjectLoad(worldDir, objectVNum); err != nil {
			return err
		}
	}
	return nil
}

func forceObjectLoad(worldDir string, objectVNum int) error {
	path := filepath.Join(worldDir, "obj", fmt.Sprintf("%d.obj", objectVNum/100))
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read object file for %d: %w", objectVNum, err)
	}
	startMarker := fmt.Sprintf("#%d\n", objectVNum)
	start := bytes.Index(data, []byte(startMarker))
	if start < 0 {
		return fmt.Errorf("object %d not found in %s", objectVNum, path)
	}
	end := bytes.Index(data[start+len(startMarker):], []byte("\n#"))
	if end < 0 {
		end = len(data) - start - len(startMarker)
	}
	end += start + len(startMarker)
	record := string(data[start:end])
	lines := strings.Split(record, "\n")
	changed := false
	for i := 0; i+2 < len(lines); i++ {
		fields := strings.Fields(lines[i])
		if len(fields) < 9 {
			continue
		}
		validFlags := true
		for _, field := range fields[:9] {
			if _, parseErr := strconv.Atoi(field); parseErr != nil {
				validFlags = false
				break
			}
		}
		if !validFlags {
			continue
		}
		wcl := strings.Fields(lines[i+2])
		if len(wcl) < 3 {
			return fmt.Errorf("object %d has invalid weight/cost/load line %q", objectVNum, lines[i+2])
		}
		if _, parseErr := strconv.ParseFloat(wcl[2], 64); parseErr != nil {
			return fmt.Errorf("object %d has invalid load percent %q", objectVNum, wcl[2])
		}
		wcl[2] = "500.00"
		lines[i+2] = strings.Join(wcl, " ")
		changed = true
		break
	}
	if !changed {
		return fmt.Errorf("object %d is not a force-load fixture candidate", objectVNum)
	}
	updated := append([]byte{}, data[:start]...)
	updated = append(updated, strings.Join(lines, "\n")...)
	updated = append(updated, data[end:]...)
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat object file for %d: %w", objectVNum, err)
	}
	if err := os.WriteFile(path, updated, info.Mode().Perm()); err != nil { // #nosec G703 -- dev oracle-diff harness; path is a filepath.Join of a trusted world dir and an integer vnum, not request-derived
		return fmt.Errorf("write object file for %d: %w", objectVNum, err)
	}
	return nil
}

func startProcess(ctx context.Context, name, dir string, env []string, command string, args ...string) (*process, error) {
	log := &safeBuffer{}
	cmd := exec.CommandContext(ctx, command, args...) // #nosec G702 -- dev oracle-diff harness; command/args are hardcoded engine binaries, not request-derived
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = log
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", name, err)
	}
	p := &process{name: name, cmd: cmd, done: make(chan struct{}), log: log}
	go func() {
		p.waitErr = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

// stop signals the engine and waits for it to exit, escalating to SIGKILL after
// three seconds.
//
// The escalation is silent: a restart whose process had to be killed is
// reported exactly like a clean one, so a "graceful restart" proof can
// unknowingly become a crash-recovery proof. That is acceptable for the
// <RESTART> vehicles today — they quit their actor first, so what the step
// proves is the boot-plus-relogin contract, not the engine's own shutdown path
// — but a future vehicle that means to prove a graceful stop must not inherit
// this silence: have stop() report the escalation and assert on it.
func (p *process) stop() {
	if p == nil || p.cmd.Process == nil {
		return
	}
	_ = p.cmd.Process.Signal(os.Interrupt)
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

// kill SIGKILLs the process immediately and waits for it to exit. Unlike
// stop, no signal is sent first and no grace window is allowed, so no
// shutdown, disconnect or save path can run: this is the crash behind the
// <CRASH> probe step. A process that ignored SIGINT would survive stop()'s
// first signal but cannot survive this one.
func (p *process) kill() {
	if p == nil || p.cmd.Process == nil {
		return
	}
	_ = p.cmd.Process.Kill()
	<-p.done
}

func dialWhenReady(ctx context.Context, p *process, addr string, timeout time.Duration) (net.Conn, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		select {
		case <-p.done:
			return nil, fmt.Errorf("%s exited before readiness: %w\nserver log:\n%s", p.name, p.waitErr, p.log.String())
		default:
		}
		_, rawPort, splitErr := net.SplitHostPort(addr)
		if splitErr != nil {
			return nil, splitErr
		}
		port, parseErr := strconv.Atoi(rawPort)
		if parseErr != nil {
			return nil, parseErr
		}
		if ownErr := waitOwnedListener(p, port, time.Until(deadline)); ownErr != nil {
			return nil, ownErr
		}
		dialer := net.Dialer{Timeout: time.Second}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			if ownErr := waitOwnedListener(p, port, time.Until(deadline)); ownErr != nil {
				_ = conn.Close()
				return nil, ownErr
			}
			return conn, nil
		}
		lastErr = err
		time.Sleep(100 * time.Millisecond)
	}
	return nil, fmt.Errorf("%s did not accept connections on %s within %s: %w\nserver log:\n%s",
		p.name, addr, timeout, lastErr, p.log.String())
}

func waitForLog(p *process, marker string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(p.log.String(), marker) {
			return nil
		}
		select {
		case <-p.done:
			return fmt.Errorf("%s exited before logging %q: %w\nserver log:\n%s", p.name, marker, p.waitErr, p.log.String())
		default:
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("%s did not log %q within %s\nserver log:\n%s", p.name, marker, timeout, p.log.String())
}

// noPersistenceMarkers are cmd/server's two no-database boot lines: the
// refusal (main.go:556, "refusing logins without persistence") and the
// DP_ALLOW_NO_DB warning (main.go:559, "explicitly running without
// persistence"). A census run must never compare on such a boot: C always has
// its player file, and a store-less Go silently empties every saved-player
// surface (DP-1463, DP-1464).
var noPersistenceMarkers = []string{
	"refusing logins without persistence",
	"explicitly running without persistence",
}

// requirePersistence refuses to compare a run whose Go server started without
// a player store. The error names the marker line so the worker classifies the
// attempt INFRA (has_infra_signature) rather than scoring a content diff.
func requirePersistence(p *process) error {
	log := p.log.String()
	for _, marker := range noPersistenceMarkers {
		if strings.Contains(log, marker) {
			return fmt.Errorf("go boot: server started without persistence (%q); the scenario must not compare", marker)
		}
	}
	return nil
}

// allocatePorts reserves all five listeners, including Go WHOD (telnet+1).
// Callers hold the host boot lease while allocating and during ownedStart.
func allocatePorts(ctx context.Context) (oracle, whod, goTelnet, goWHOD, goHTTP net.Listener, err error) {
	for attempt := 0; attempt < 50; attempt++ {
		var held []net.Listener
		listen := func(port int) net.Listener {
			ln, listenErr := reserveOraclePort(ctx, port)
			if listenErr != nil {
				err = listenErr
				return nil
			}
			held = append(held, ln)
			return ln
		}
		if oracle = listen(0); oracle != nil {
			whod = listen(oracle.Addr().(*net.TCPAddr).Port + 1)
		}
		if err == nil {
			goTelnet = listen(0)
		}
		if err == nil {
			goWHOD = listen(goTelnet.Addr().(*net.TCPAddr).Port + 1)
		}
		if err == nil {
			goHTTP = listen(0)
		}
		if err == nil {
			return
		}
		for _, ln := range held {
			_ = ln.Close()
		}
		err = nil
	}
	return nil, nil, nil, nil, nil, errors.New("listener ownership: could not reserve five ports")
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("could not locate repository root (go.mod)")
		}
		dir = parent
	}
}

func findOracleRoot(bin string) (string, error) {
	absBin, err := filepath.Abs(bin)
	if err != nil {
		return "", fmt.Errorf("resolve DP_ORACLE_BIN: %w", err)
	}
	info, err := os.Stat(absBin) // #nosec G703 -- dev oracle-diff harness; absBin derives from the developer-supplied DP_ORACLE_BIN, not request input
	if err != nil {
		return "", fmt.Errorf("DP_ORACLE_BIN %q: %w", absBin, err)
	}
	if info.IsDir() || info.Mode()&0o111 == 0 {
		return "", fmt.Errorf("DP_ORACLE_BIN %q is not an executable file", absBin)
	}
	for dir := filepath.Dir(absBin); ; dir = filepath.Dir(dir) {
		world := filepath.Join(dir, "lib", "world")
		if stat, statErr := os.Stat(world); statErr == nil && stat.IsDir() { // #nosec G703 -- dev harness walking up from the trusted oracle binary
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
	}
	return "", fmt.Errorf("could not find C oracle lib/world above DP_ORACLE_BIN %q", absBin)
}

// applyLuaScriptFixtures writes each [lua-script] section into a server's
// script tree (C: lib/scripts, the port: lib/world/scripts).
func applyLuaScriptFixtures(scriptsDir string, scripts []oraclediff.LuaScriptFixture) error {
	for _, script := range scripts {
		path := filepath.Join(scriptsDir, filepath.FromSlash(script.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return fmt.Errorf("create script dir for %s: %w", script.Path, err)
		}
		body := strings.Join(script.Lines, "\n") + "\n"
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil { // #nosec G703 -- dev oracle-diff harness; path is a scenario-validated relative .lua path under the throwaway scripts dir
			return fmt.Errorf("write lua-script %s: %w", script.Path, err)
		}
	}
	return nil
}

// applyMobScriptFixtures sets a mobile's "Script: <path> <flags>" line in a
// world's mob file: it replaces an existing one or adds one before the E
// that ends the mobile's E-spec block. The mobile must use the E format.
func applyMobScriptFixtures(worldDir string, fixtures []oraclediff.MobScriptFixture) error {
	for _, fixture := range fixtures {
		path := filepath.Join(worldDir, "mob", fmt.Sprintf("%d.mob", fixture.MobVNum/100))
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read mob file for vnum %d: %w", fixture.MobVNum, err)
		}
		lines := strings.Split(string(data), "\n")
		scriptLine := fmt.Sprintf("Script: %s %d", fixture.Path, fixture.Flags)
		header := fmt.Sprintf("#%d", fixture.MobVNum)
		start := -1
		for index, line := range lines {
			if strings.TrimSpace(line) == header {
				start = index
				break
			}
		}
		if start < 0 {
			return fmt.Errorf("mob %d not found in %s", fixture.MobVNum, path)
		}
		patched := false
		for index := start + 1; index < len(lines); index++ {
			trimmed := strings.TrimSpace(lines[index])
			if strings.HasPrefix(trimmed, "#") || trimmed == "$" {
				break
			}
			if strings.HasPrefix(trimmed, "Script:") {
				lines[index] = scriptLine
				patched = true
				break
			}
			if trimmed == "E" {
				lines = append(lines[:index], append([]string{scriptLine}, lines[index:]...)...)
				patched = true
				break
			}
		}
		if !patched {
			return fmt.Errorf("mob %d in %s has no E-spec block to attach a script to", fixture.MobVNum, path)
		}
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("stat mob file for vnum %d: %w", fixture.MobVNum, err)
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), info.Mode().Perm()); err != nil { // #nosec G703 -- dev oracle-diff harness; path is a filepath.Join of a trusted world dir and an integer vnum, not request-derived
			return fmt.Errorf("write mob file for vnum %d: %w", fixture.MobVNum, err)
		}
	}
	return nil
}

// fixedTimeFor is the DP_FIXED_TIME value both engines boot with: the
// scenario's fixed-time fixture when it pins one, the harness default
// otherwise. Calendar-boundary scenarios use it to boot next to a rollover
// instead of pumping there from the default date.
func fixedTimeFor(s *oraclediff.Scenario) string {
	if s.FixedTime != 0 {
		return strconv.FormatInt(s.FixedTime, 10)
	}
	return fixedTime
}

// applyMiscFileFixtures writes only under the run's disposable root. execute's
// existing RemoveAll removes these files alongside the world and player store.
func applyMiscFileFixtures(root string, fixtures []oraclediff.MiscFileFixture) error {
	for _, fixture := range fixtures {
		switch fixture.Name {
		case "bugs", "ideas", "todo", "typos":
		default:
			return fmt.Errorf("invalid misc name %q", fixture.Name)
		}
		dir := filepath.Join(root, "misc")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return err
		}
		var body strings.Builder
		for i := 1; i <= fixture.Lines; i++ {
			fmt.Fprintf(&body, "%02d %s\n", i, fixture.Text)
		}
		if err := os.WriteFile(filepath.Join(dir, fixture.Name), []byte(body.String()), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// reportDrawParity compares the two engines' RNG draw logs and prints one
// "draw-parity" line: MATCH with the shared draw count, or MISMATCH with the
// first diverging calls, the probe step each side was in, and a short window
// of context. It reports true on a mismatch.
func reportDrawParity(cPath, goPath string, cSteps, goSteps []oraclediff.DrawBoundary) (bool, error) {
	cDraws, err := oraclediff.ReadDrawLog(cPath)
	if err != nil {
		return false, fmt.Errorf("read C draw log: %w", err)
	}
	goDraws, err := oraclediff.ReadDrawLog(goPath)
	if err != nil {
		return false, fmt.Errorf("read Go draw log: %w", err)
	}
	if len(cDraws) == 0 {
		// A C oracle without the draw-log seam writes nothing; that is a tooling
		// problem, never a parity result.
		return false, errors.New("draw-parity: the C oracle wrote no draw log (is DP_ORACLE_BIN built with the DP draw-log seam?)")
	}
	r := oraclediff.CompareDraws(cDraws, goDraws)
	if r.Match {
		fmt.Printf("draw-parity\tMATCH\tentries=%d\tstream=%d\n", r.CCount, r.Stream)
		return false, nil
	}
	call := func(draws []oraclediff.DrawCall, i int) string {
		if i < len(draws) {
			return draws[i].String()
		}
		return "(log ends)"
	}
	fmt.Printf("draw-parity\tMISMATCH\tstream=%d\tc=%s\tgo=%s\tc-step=%s\tgo-step=%s\n",
		r.Stream, call(cDraws, r.CEntry), call(goDraws, r.GoEntry),
		oraclediff.StepFor(cSteps, r.CEntry), oraclediff.StepFor(goSteps, r.GoEntry))
	window := func(name string, draws []oraclediff.DrawCall, at int) {
		for i := max(0, at-4); i < min(len(draws), at+4); i++ {
			mark := " "
			if i == at {
				mark = ">"
			}
			fmt.Printf("draw-context\t%s\t%s %d\t%s\n", name, mark, i, draws[i])
		}
	}
	window("c", cDraws, r.CEntry)
	window("go", goDraws, r.GoEntry)
	return true, nil
}
