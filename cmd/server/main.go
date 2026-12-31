// ARCHITECTURAL NOTE [M-07]: Manual wiring with no lifecycle management
//
// This main.go constructs and wires all dependencies in init-order-dependent
// imperative code. Initialization must happen in exact sequence:
//   1. Parse world files
//   2. Create game world
//   3. Init scripting engine (depends on world)
//   4. Connect to database (optional, graceful fallback)
//   5. Create session manager (depends on world + db)
//   6. Register manager hooks: combat broadcast, death, memory, damage, scripts, parry/dodge
//   7. Setup HTTP routes
//   8. Start zone reset goroutine
//   9. Start HTTP server
// 10. Block on signal for shutdown
//
// Problems:
//   - Init order is implicit and fragile — reordering breaks at runtime.
//   - No graceful shutdown of in-flight connections or goroutines.
//   - No centralized error handling for partial-init failures.
//   - Hook registration is scattered across multiple Set*Func() calls.
//
// Suggested improvement: App struct with explicit Start/Stop lifecycle.
//   type App struct {
//       world    *game.World
//       db       *db.DB
//       manager  *session.Manager
//       script   *scripting.Engine
//       server   *http.Server
//   }
//   func (a *App) Start(ctx context.Context) error  // init all, start serving
//   func (a *App) Stop(ctx context.Context) error    // graceful drain + cleanup
//
// Deferred to future refactor. See RESEARCH-LOG.md [DESIGN].

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/internal/bootmarker"
	"github.com/zax0rz/darkpawns/internal/dpclock"
	"github.com/zax0rz/darkpawns/internal/launchctl"
	"github.com/zax0rz/darkpawns/internal/loophealth"
	"github.com/zax0rz/darkpawns/mudlet"
	"github.com/zax0rz/darkpawns/pkg/admin"
	"github.com/zax0rz/darkpawns/pkg/apidoc"
	"github.com/zax0rz/darkpawns/pkg/audit"
	"github.com/zax0rz/darkpawns/pkg/auth"
	"github.com/zax0rz/darkpawns/pkg/contact"
	"github.com/zax0rz/darkpawns/pkg/db"
	"github.com/zax0rz/darkpawns/pkg/dprng"
	"github.com/zax0rz/darkpawns/pkg/engine"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/metrics"
	"github.com/zax0rz/darkpawns/pkg/mudlog"
	"github.com/zax0rz/darkpawns/pkg/notify"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/scripting"
	"github.com/zax0rz/darkpawns/pkg/session"
	"github.com/zax0rz/darkpawns/pkg/settings"
	"github.com/zax0rz/darkpawns/pkg/telemetry"
	"github.com/zax0rz/darkpawns/pkg/telnet"
	"github.com/zax0rz/darkpawns/web"
)

// Defaults for a checkout run from the repository root, so that `./server` with
// no flags does something sane. lib/world is the directory the parser expects
// (it reads wld/, mob/, obj/, zon/ and shp/ out of the path it is handed);
// passing lib/ has never worked but was the obvious guess.
const (
	defaultWorldDir = "lib/world"
	defaultWebDir   = "web/public"
)

// usage is the operator's first stop after a boot refusal, so it leads with a
// command that works in a fresh checkout and only then lists the flags. The
// checkout command needs nothing external: the server boots against an embedded
// SQLite database by default, and SQLite is the only runtime database there is.
func usage() {
	out := flag.CommandLine.Output()
	// Header and footer are checked separately because flag.PrintDefaults has to
	// run between them; a failure to write usage is worth a log line, not an exit.
	if _, err := fmt.Fprint(out, "Dark Pawns server\n\n"+
		"Usage:\n  server [flags]\n\n"+
		"In a checkout, from the repository root:\n\n"+
		"  export JWT_SECRET=\"$(openssl rand -hex 32)\"\n"+
		"  ./server\n\n"+
		"Boots against an embedded SQLite database in data/ by default. Pass -db\n"+
		"(or set DP_SQLITE_PATH) to name a different SQLite file. PostgreSQL is\n"+
		"not a runtime database: a postgres:// DSN is refused, not ignored.\n\n"+
		"Flags:\n"); err != nil {
		slog.Warn("writing usage failed", "error", err)
		return
	}
	flag.PrintDefaults()
	if _, err := fmt.Fprint(out, "\nSee DEPLOYMENT.md for database setup and the supported deployment model,\n"+
		"and `go run ./cmd/server` for a build-free local run.\n"); err != nil {
		slog.Warn("writing usage failed", "error", err)
	}
}

// trackedMux wraps a ServeMux and records every pattern registered on it.
// The API route drift gate (TestAPIRouteDriftGate in api_routes_test.go)
// enumerates rootRoutes so a route added to the root mux outside Huma or the
// commented allowlist fails CI.
type trackedMux struct {
	inner    *http.ServeMux
	patterns []string
}

func (t *trackedMux) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	t.patterns = append(t.patterns, pattern)
	t.inner.HandleFunc(pattern, handler)
}

func (t *trackedMux) Handle(pattern string, handler http.Handler) {
	t.patterns = append(t.patterns, pattern)
	t.inner.Handle(pattern, handler)
}

func (t *trackedMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t.inner.ServeHTTP(w, r)
}

// dumpAPIRoutes prints the registered root patterns and the Huma operations
// from the shared OpenAPI document as one JSON line prefixed with
// dumpRoutesPrefix. main calls it only under the DP_DUMP_API_ROUTES test
// hook, before any listener binds.
const dumpRoutesPrefix = "DP_API_ROUTES_JSON: "

func dumpAPIRoutes(rootMux *trackedMux, doc *apidoc.Doc) {
	ops := make([]string, 0)
	for p, item := range doc.OpenAPI().Paths {
		if item.Delete != nil {
			ops = append(ops, "DELETE "+p)
		}
		if item.Get != nil {
			ops = append(ops, "GET "+p)
		}
		if item.Head != nil {
			ops = append(ops, "HEAD "+p)
		}
		if item.Options != nil {
			ops = append(ops, "OPTIONS "+p)
		}
		if item.Patch != nil {
			ops = append(ops, "PATCH "+p)
		}
		if item.Post != nil {
			ops = append(ops, "POST "+p)
		}
		if item.Put != nil {
			ops = append(ops, "PUT "+p)
		}
		if item.Trace != nil {
			ops = append(ops, "TRACE "+p)
		}
	}
	// Huma serves the document at these routes without documenting them in it;
	// they are Huma-handled operations of the API, so the drift gate should
	// treat them like the operations below.
	ops = append(ops,
		"GET /openapi.json",
		"GET /openapi.yaml",
		"GET /openapi-3.0.json",
		"GET /openapi-3.0.yaml",
	)
	sort.Strings(ops)
	line, err := json.Marshal(map[string]any{
		"root": rootMux.patterns,
		"ops":  ops,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "dump routes:", err)
		os.Exit(1)
	}
	fmt.Println(dumpRoutesPrefix + string(line))
}

// listenAddr composes the HTTP listen address: an empty bind is all
// interfaces (":<port>", the historical behavior); a named bind prefixes it
// so a same-host proxy deployment can confine /ws, /api and /admin to
// loopback.
func listenAddr(bind, port string) string {
	if bind == "" {
		return ":" + port
	}
	return net.JoinHostPort(bind, port)
}

// isLoopbackBind reports whether a listener bind confines that listener to
// loopback. The empty bind means all interfaces — public — so it is not
// loopback.
func isLoopbackBind(bind string) bool {
	if ip := net.ParseIP(bind); ip != nil {
		return ip.IsLoopback()
	}
	return strings.EqualFold(bind, "localhost")
}

// sanitizeBindsForEmptyWorld keeps a characterless world off the internet
// (L1-005, approved 2026-10-22 option B): with no persisted players, C's
// first-character-is-Implementor rule (src/db.c:3016 — inherited, unchanged)
// would crown any stranger who reaches character creation first, so every
// non-loopback listener bind is downgraded to 127.0.0.1 with the remedy
// logged. The game itself behaves exactly as C; creating the first character
// locally and restarting lifts the guard.
func sanitizeBindsForEmptyWorld(playerCount int, httpBind, telnetBind, telnetTLSBind, whodBind *string) {
	if playerCount != 0 {
		return
	}
	for _, entry := range []struct {
		name string
		bind *string
	}{
		{"-http-bind", httpBind},
		{"-telnet-bind", telnetBind},
		{"-telnet-tls-bind", telnetTLSBind},
		{"-whod-bind", whodBind},
	} {
		if isLoopbackBind(*entry.bind) {
			continue
		}
		slog.Error("world has no characters: "+entry.name+" downgraded to loopback",
			"was", *entry.bind,
			"hint", "create the first character (it becomes the immortal) via the local listener, then restart to expose public binds")
		*entry.bind = "127.0.0.1"
	}
}

// resolveWhodPort applies C's WHOD port rule to the startup flags. C opens the
// who-daemon one port above the game port (src/whod.c:249, called with the
// game port at src/comm.c:274), so a -whod-port of -1 derives telnet port + 1
// and a stock self-host matches C; 0 disables; anything else is explicit. The
// second return names the flag ("-telnet-port" or "-telnet-tls-port") whose
// listener already owns the effective port, "" when it is free: WHOD binds
// before the TLS telnet listener, whose bind failure is fatal, so a collision
// must refuse WHOD here rather than take the port down with it.
func resolveWhodPort(whod, telnet, telnetTLS int) (port int, collision string) {
	port = whod
	if port < 0 {
		port = 0
		if telnet > 0 {
			port = telnet + 1
		}
	}
	if port == 0 {
		return port, ""
	}
	// port is positive here, so an equality match means that flag's listener
	// is on and owns the port. TLS is named first: its bind failure is fatal.
	if port == telnetTLS {
		return port, "-telnet-tls-port"
	}
	if port == telnet {
		return port, "-telnet-port"
	}
	return port, ""
}

var (
	version = "dev"  // Set by the same release build as the portable launcher.
	commit  = "none" // Ditto; checkout builds keep these sentinels.
)

// Shutdown waits run one after another, plus one second for the shutdown notice
// to reach players. Something else kills the server if they take too long: the
// launcher 30 seconds after its interrupt (internal/portable/run.go), and
// systemd after TimeoutStopSec, 45 seconds in the unit the launcher installs
// (internal/portable/service.go) and 90 in docs/portable-hosting.md. Together
// these must stay below the shortest, with room left to close the database.
const (
	heartbeatStopTimeout = 10 * time.Second
	httpStopTimeout      = 5 * time.Second
	playerSaveTimeout    = 10 * time.Second
)

func main() {
	// Every path has a real default so that `./server`, run from a checkout
	// root, does something. The world tree is lib/world, not lib/: the parser
	// reads wld/, mob/, obj/ and zon/ directly out of the directory it is
	// handed, and handing it lib/ fails with "parse rooms: open lib/wld".
	var (
		greetingOverlay = flag.Bool("greeting-overlay", false, "Replace only the dated pwipe line with the build version; preserve the original credits")
		worldDir        = flag.String("world", defaultWorldDir, "World data directory: the one holding wld/, mob/, obj/, zon/ and shp/")
		scriptsDir      = flag.String("scripts", "", "Lua script directory (defaults to <world>/scripts)")
		port            = flag.String("port", "4350", "HTTP and WebSocket port")
		dbURL           = flag.String("db", "", "SQLite database path (or sqlite:// URL); falls back to DP_SQLITE_PATH, then to the embedded default beside the world data")
		webDir          = flag.String("web", defaultWebDir, "Browser client directory served at / (index.html, client.js, style.css)")
		staticDir       = flag.String("static", "", "Static site directory served at /, takes precedence over -web")
		hugoDir         = flag.String("hugo", "", "Deprecated alias for -static; still works, warns")
		telnetPort      = flag.Int("telnet-port", 7777, "Telnet port (0 to disable)")
		telnetTLS       = flag.Int("telnet-tls-port", 0, "TLS telnet port (0 to disable); needs TELNET_TLS_CERT_FILE and TELNET_TLS_KEY_FILE")
		whodPort        = flag.Int("whod-port", -1, "WHOD listener port (src/whod.c); -1 derives telnet port + 1 (C's rule), 0 disables; refused if the port equals -telnet-port or -telnet-tls-port")
		telnetBind      = flag.String("telnet-bind", "", "Interface for plaintext telnet (all interfaces if empty)")
		telnetTLSBind   = flag.String("telnet-tls-bind", "", "Interface for TLS telnet (all interfaces if empty)")
		whodBind        = flag.String("whod-bind", "", "Interface for WHOD (all interfaces if empty)")
		httpBind        = flag.String("http-bind", "", "Interface the HTTP/WebSocket server listens on (all interfaces if empty). Behind a same-host reverse proxy, bind 127.0.0.1 so /ws, /api and /admin are reachable only through the proxy")
	)
	flag.Usage = usage
	flag.Parse()
	if *greetingOverlay {
		session.SetOperatorGreeting(version)
	}
	// Hugo was removed from this repository (no config, no content, no themes);
	// the flag has been a plain file server for a while. Scripts and systemd
	// units still pass it, so keep honoring it and say once per boot that the
	// spelling moved on.
	if *hugoDir != "" {
		if *staticDir == "" {
			*staticDir = *hugoDir
		}
		slog.Warn("-hugo is deprecated; use -static instead", "hugo", *hugoDir, "static", *staticDir)
	}
	seed, err := dprng.ConfigureFromEnvironment()
	if err != nil {
		slog.Error("Invalid DP_SEED", "error", err)
		os.Exit(1)
	}
	slog.Info("Random stream initialized", "seed", seed, "deterministic", os.Getenv("DP_SEED") != "")
	if dpclock.Frozen() {
		slog.Info("DP_CLOCK enabled; real-time game pulses are frozen")
	}
	// DP_FIXED_TIME pins the Unix instant reset_time() derives the calendar
	// from, so sunlight/weather are stable independent of wall-clock MUD hour.
	// Separate from DP_CLOCK (which freezes pulses); tests needing real-time
	// pulses plus a pinned daytime clock use DP_FIXED_TIME.
	if ts, ok := game.ConfigureNowFromEnv(); ok {
		slog.Info("DP_FIXED_TIME pinned", "now", ts)
	}

	// Refuse a world directory that cannot be parsed here, where the message can
	// still name the path the operator meant. Deeper in, the parser says
	// "parse rooms: open lib/wld: no such file" — true, but it does not say
	// that -world takes lib/world and not its parent. Start dir must exist,
	// must be a directory, and must hold wld/.
	if err := validateWorldDir(*worldDir); err != nil {
		slog.Error("world directory unusable; refusing to start",
			"path", *worldDir,
			"error", err,
			"hint", "from the repository root run: ./server -world ./lib/world -web ./web/public",
			"layout", "the -world directory holds wld/, mob/, obj/, zon/ and shp/; in this checkout that is lib/world")
		os.Exit(1)
	}
	// Decide what / serves before the world parse spends seconds on files.
	// -static (a built site) wins over -web (the bundled browser client), and
	// neither is required: /ws and /api/* work without a front door.
	switch {
	case *staticDir != "":
		if err := validateDir(*staticDir); err != nil {
			slog.Error("static site directory unusable; refusing to start",
				"path", *staticDir,
				"error", err,
				"hint", "pass -static <dir>, or drop the flag to serve the bundled client")
			os.Exit(1)
		}
	case *webDir != "":
		if err := validateDir(*webDir); err != nil {
			if *webDir != defaultWebDir {
				slog.Error("web client directory unusable; refusing to start",
					"path", *webDir,
					"error", err,
					"hint", "pass -web <dir>, or -static <dir> to serve a built site instead")
				os.Exit(1)
			}
			// An installed deployment may carry the binary without this
			// checkout's web/ tree, and the operator never asked for this path,
			// so warn rather than refuse. The front door goes dark but the
			// game does not: /ws, /api/*, telnet and /health all still answer.
			slog.Warn("bundled web client not found; serving the plain-text index only",
				"path", *webDir,
				"error", err,
				"hint", "pass -web <dir> to serve the browser client")
			*webDir = ""
		}
	}
	// Anchor the process to the game root (parent of the world/lib dir)
	// before anything reads or writes a relative data/ path (DP-1193).
	// Every persistence path — data/shops.json, data/aliases/, data/mail,
	// data/bugs.txt, admin store — is CWD-relative; a daemon started from
	// the wrong directory would silently fork the data set. Relative flag
	// paths are resolved against the original CWD first.
	absWorld, err := filepath.Abs(*worldDir)
	if err != nil {
		slog.Error("resolving world path", "error", err)
		os.Exit(1)
	}
	for _, d := range []*string{worldDir, scriptsDir, webDir, staticDir} {
		if *d != "" {
			if abs, aerr := filepath.Abs(*d); aerr == nil {
				*d = abs
			}
		}
	}
	gameRoot := filepath.Dir(absWorld)
	if err := os.Chdir(gameRoot); err != nil {
		slog.Error("chdir to game root", "dir", gameRoot, "error", err)
		os.Exit(1)
	}
	slog.Info("Working directory anchored to game root", "dir", gameRoot)
	// Pin the shops persistence path explicitly (DP-1193) — belt and
	// suspenders with the chdir above.
	if err := os.Setenv("DARKPAWNS_DATA_DIR", filepath.Join(gameRoot, "data")); err != nil {
		slog.Error("failed to set persistence data directory", "error", err)
		os.Exit(1)
	}
	// The one runtime database setting, resolved in one place. Order: the -db
	// flag, then DP_SQLITE_PATH, then the legacy DATABASE_URL (which is only ever
	// honoured for a SQLite path), then the embedded default beside the world
	// data. A PostgreSQL DSN is refused below rather than ignored: being ignored
	// would boot the server against a fresh empty SQLite file and look healthy
	// while holding none of the characters that were migrated.
	if *dbURL == "" {
		*dbURL = os.Getenv("DP_SQLITE_PATH")
	}
	if *dbURL == "" {
		if legacy := os.Getenv("DATABASE_URL"); legacy != "" {
			*dbURL = legacy
			slog.Warn("DATABASE_URL is a legacy spelling and is only honoured for a SQLite path; prefer -db or DP_SQLITE_PATH",
				"value", db.RedactDSN(legacy))
		}
	}
	if *dbURL == "" {
		if os.Getenv("DP_ALLOW_NO_DB") == "1" {
			// The explicitly allowed no-persistence path: the empty setting falls
			// through to db.New below, which fails, and boot continues without
			// a store. cmd/dp-oracle-diff sets this and does not guarantee a
			// database in the environment it builds. Honoured here and not only
			// on connection failure so the defaulting branch cannot resurrect
			// persistence against the operator's stated intent.
		} else {
			// Boot with no external services: default to embedded SQLite beside
			// the world data. The path is anchored the same way as
			// DARKPAWNS_DATA_DIR (DP-1193): the directory holding the world
			// dir's sibling data.
			defaultPath := filepath.Clean(filepath.Join(*worldDir, "..", "data", "darkpawns.db"))
			if err := os.MkdirAll(filepath.Dir(defaultPath), 0o755); err != nil {
				slog.Error("default database directory unusable; refusing to start",
					"dir", filepath.Dir(defaultPath), "error", err)
				os.Exit(1)
			}
			*dbURL = defaultPath
			slog.Info("no database configured; defaulting to embedded SQLite beside the world data",
				"path", defaultPath)
		}
	}
	if *dbURL != "" {
		// Validated before the world is loaded so a misconfiguration fails in
		// milliseconds with a message about the configuration, not later with one
		// about a table.
		if _, err := db.SQLitePath(*dbURL); err != nil {
			slog.Error("database configuration refused", "error", err)
			os.Exit(1)
		}
	}

	// Validate JWT signing secret at boot. A sub-32-char secret silently breaks
	// token issuance for the whole process lifetime (DP-910): GenerateJWT/
	// ValidateJWT return an error that call sites log-and-continue, so WS agent
	// clients get empty tokens and CI never notices because telnet play doesn't
	// need a token. Fail loud at startup instead, and name the command.
	//   - production: refuse to start with the export line to paste.
	//   - development: derive an ephemeral 32-byte secret so local boot works.
	// Which reverse proxies may name the client in X-Forwarded-For. Without
	// this, every browser behind a same-machine proxy appears as 127.0.0.1:
	// one shared per-IP connection cap, one shared login rate limit, and IP
	// bans that can't single anyone out. Unset means the loopback defaults;
	// set but empty means trust no proxy.
	// Operator settings (admin-configuration design): the launcher passes
	// DP_SETTINGS_PATH; a checkout defaults beside the world data like the
	// notification store. The file is authoritative — exported variables
	// remain a checkout override the console badges — and a damaged file
	// degrades to defaults instead of wedging boot, refusing saves until
	// repaired.
	settingsPath := os.Getenv("DP_SETTINGS_PATH")
	if settingsPath == "" {
		settingsPath = "data/settings.json"
	}
	settingsManager, settingsErr := settings.New(settingsPath)
	if settingsErr != nil {
		slog.Error("settings store unusable; running on defaults until repaired",
			"path", settingsPath, "error", settingsErr)
	}
	// Native broadcast policy: what /admin/mudcast saves, in the instance's
	// data directory beside the settings file. A first run has no file and
	// installs the defaults (streaming on, 30 second delay). A damaged file
	// disables broadcasting for this boot instead of restoring defaults that
	// would turn it back on.
	mudcastPolicyPath := mudcastPolicyPath(settingsPath, os.LookupEnv)
	if abs, absErr := filepath.Abs(mudcastPolicyPath); absErr == nil {
		mudcastPolicyPath = abs
	}
	if err := session.LoadMUDcastPolicy(mudcastPolicyPath); err != nil {
		slog.Error("MUDcast policy file unusable; native broadcasting disabled until it is repaired or removed",
			"path", mudcastPolicyPath, "error", err)
	}
	for _, note := range settingsManager.Notes() {
		slog.Info("settings", "note", note)
	}
	applySettingsEnvironment(settingsManager)
	settingsLive := settingsManager.Effective()
	loginBudget := auth.NewAccountBudgetTracker(settingsLive.Sessions.AccountFailureBudget, time.Duration(settingsLive.Sessions.AccountFailureWindowMinutes)*time.Minute)
	contactHandler := contact.NewDynamicHandler()
	settingsManager.SetOnLive(func(live *settings.Live) {
		if err := telnet.ApplyLimits(live.TelnetMaxConnsPerIP, live.TelnetMaxConns, live.LoginIdleTimeout); err != nil {
			slog.Error("live telnet limits refused", "error", err)
		}
		if err := session.ApplyWebSocketLimits(live.WebSocketMaxConnsPerIP, live.WebSocketMaxTotalConns, live.LoginIdleTimeout); err != nil {
			slog.Error("live WebSocket limits refused", "error", err)
		}
		web.SetCORSOrigins(live.CORSAllowedOrigins)
		admin.SetAdminCORSOrigin(live.AdminCORSOrigin)
		loginBudget.Configure(live.AccountFailureBudget, live.AccountFailureWindow)
	})
	settingsManager.SetOnContact(func(c settings.Contact, smtpPassword, turnstileSecret string) {
		err := contactHandler.Configure(contact.Config{
			To:                 c.To,
			SMTPHost:           c.SMTPHost,
			SMTPPort:           c.SMTPPort,
			SMTPUser:           c.SMTPUser,
			SMTPPassword:       smtpPassword,
			TurnstileSiteKey:   c.TurnstileSiteKey,
			TurnstileSecret:    turnstileSecret,
			TurnstileHostnames: c.TurnstileHostnames,
		})
		if err != nil {
			slog.Warn("Website contact form disabled", "error", err)
		} else {
			slog.Info("Website contact form enabled", "hostnames", c.TurnstileHostnames, "site_key_set", c.TurnstileSiteKey != "")
		}
	})
	settingsManager.ApplyLive()
	// The launcher's scoped capability: update and restart transactions for
	// the console. Nil on a checkout deployment, which the console reports.
	controlClient := launchctl.FromEnvironment()
	if controlClient != nil {
		slog.Info("Managed instance: launcher control available for updates and restarts")
	}

	proxies := auth.DefaultTrustedProxies
	if value, set := os.LookupEnv("TRUSTED_PROXIES"); set {
		proxies = strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' })
	}
	if err := auth.SetTrustedProxies(proxies); err != nil {
		slog.Warn("TRUSTED_PROXIES has invalid entries; the valid ones apply", "error", err)
	}
	slog.Info("Trusted proxies for client addresses", "cidrs", proxies)

	if err := auth.ValidateJWTSecret(); err != nil {
		if os.Getenv("ENVIRONMENT") != "development" {
			slog.Error("JWT_SECRET invalid; refusing to start outside development",
				"error", err,
				"hint", `export JWT_SECRET="$(openssl rand -hex 32)"`,
				"development", "ENVIRONMENT=development generates an ephemeral secret instead, and issued tokens do not survive a restart")
			os.Exit(1)
		}
		ephemeral, gerr := generateEphemeralJWTSecret()
		if gerr != nil {
			slog.Error("failed to generate ephemeral dev JWT secret", "error", gerr)
			os.Exit(1)
		}
		if err := os.Setenv("JWT_SECRET", ephemeral); err != nil {
			slog.Error("failed to install ephemeral dev JWT secret", "error", err)
			os.Exit(1)
		}
		slog.Warn("JWT_SECRET missing/short in development; generated an ephemeral secret",
			"hint", "issued tokens are invalid across restarts; set JWT_SECRET for stable dev")
	}

	slog.Info("Dark Pawns Phase 1 Server Starting...")

	// Connect to database before the world boots: House_boot (inside
	// game.NewWorld) resolves house owners through the player index, so the
	// house system's name/id lookups must be registered first (BRIEF-2026-
	// 10-24 Investigation 4; the C helpers read the player index file).
	slog.Info("Connecting to database...")
	database, err := db.New(*dbURL)
	if err != nil {
		if os.Getenv("DP_ALLOW_NO_DB") != "1" {
			slog.Error("Database initialization failed; refusing logins without persistence", "error", err)
			os.Exit(1)
		}
		slog.Warn("Database connection failed, explicitly running without persistence", "error", err)
		database = nil
	} else {
		slog.Info("Database connected.", "path", *dbURL)
		// A first boot and a boot against an existing database otherwise look
		// identical in the log, and the difference matters: an operator who
		// expects the migrated database wants to see that it was opened, not that
		// a new empty one was created beside it. The line is additional, never a
		// replacement for "connected", which other tooling reads.
		if database.Created() {
			slog.Warn("database file did not exist and was created (fresh install); it holds no characters yet",
				"path", *dbURL)
		}
	}
	if database != nil {
		nameByID, idByName := database.HousePlayerLookups()
		game.RegisterHousePlayerLookup(nameByID, idByName)
	}

	// C reset_time() (db.c:415-451) is the first thing boot_db does: it derives
	// the game calendar from the real-time epoch (beginning_of_time), then
	// derives sunlight, moon phase, and initial barometric pressure. That
	// pressure dice roll is the first draw from the process-wide stream,
	// ahead of mob prototypes and zone resets, so ResetTime must run before
	// the world is parsed.
	game.ResetTime()

	// Parse world files
	slog.Info("Loading world", "path", *worldDir)
	parsedWorld, err := parser.ParseWorld(*worldDir)
	if err != nil {
		slog.Error("Failed to parse world", "error", err)
		os.Exit(1)
	}
	slog.Info(parsedWorld.Stats())

	// Create game world
	gameWorld, err := game.NewWorld(parsedWorld)
	if err != nil {
		slog.Error("Failed to create game world", "error", err)
		os.Exit(1)
	}
	gameWorld.WorldPath = *worldDir
	gameWorld.PostInit()
	// The close defer sits after the world-boot failure exits (gocritic
	// exitAfterDefer) at the spot the connection block used to occupy.
	if database != nil {
		defer func() {
			if err := database.Close(); err != nil {
				slog.Error("database close failed during server shutdown", "error", err)
			}
		}()
	}

	// Set ban/xnames file paths relative to world directory (DP-421)
	game.SetBanFilePaths(*worldDir)

	// Create session manager.
	// gameStore is a true-nil interface when there is no database: a nil *db.DB
	// stored in an interface is itself non-nil, which would defeat the nil
	// checks downstream and panic. (DP-589)
	var gameStore db.GameStore
	if database != nil {
		gameStore = database
	}

	manager := session.NewManager(gameWorld, gameStore)
	// L1-005: guard the empty-world window before any listener uses these
	// binds. The no-DB development/oracle configuration is exempt — no
	// persistent store, no first-character race to lose.
	startedWithoutCharacters := false
	if database != nil {
		playerCount, countErr := database.CountPlayers()
		if countErr != nil {
			// Fail closed: an unreadable count is an empty world for this
			// guard's purposes.
			slog.Error("player count unavailable; treating the world as empty for bind guarding", "error", countErr)
			playerCount = 0
		}
		startedWithoutCharacters = playerCount == 0
		sanitizeBindsForEmptyWorld(playerCount, httpBind, telnetBind, telnetTLSBind, whodBind)
	}
	var mailIdentityCache *mailIdentity
	if database == nil {
		// The no-DB mode is an explicitly non-persistent development/oracle
		// configuration. Its process-local IDs cannot safely address mail
		// across an offline login and restart, so do not wire an incomplete
		// online-only identity lookup.
		slog.Warn("Mail disabled: persistent player identity requires a database")
		// C's boot still scans the mail store regardless of the player index
		// (src/db.c:363-371): a corrupt or unreadable file disables mail even
		// here, so run the scan with no identity hooks — an intact store
		// leaves behavior unchanged.
		game.InitMailSystem(nil, nil)
	} else {
		var mailErr error
		mailIdentityCache, mailErr = initializePersistentMail(gameStore)
		if mailErr != nil {
			// C's boot_db() sets no_mail and continues when scan_file() fails.
			// Mail is optional; do not make an unavailable mail store take down
			// the world, listener, or unrelated player sessions.
			slog.Error("Mail disabled; continuing server boot", "error", mailErr)
		} else {
			slog.Info("Mail system initialized with persistent player identity")
		}
	}
	gameWorld.SetShopManager(manager.GetShopManager()) // Wire shop system to world
	game.SetWeatherWorld(gameWorld)                    // Wire world for weather broadcasts
	manager.SetCombatBroadcastFunc()                   // Enable combat messages to rooms
	manager.SetDeathFunc()                             // Enable death/respawn handling
	manager.SetDamageFunc()                            // Enable HEALTH dirty-tracking for agents

	manager.SetScriptFightFunc()                         // Enable mob fight scripts after each combat round
	manager.SetMobSpecialFunc()                          // Enable combat-time native mob specials
	manager.SetScriptDeathFunc()                         // Enable mob death scripts on kill
	manager.SetOnRoundEnd()                              // Decrement wait states each combat round
	manager.SetCommandExecFunc()                         // Wire doOrder command dispatch for charmed followers
	gameWorld.SetCombatEngine(manager.GetCombatEngine()) // Enable AI to use combat
	manager.WireCombatCallbacks()                        // Wire PR2/PR3 character-state hooks into combat engine
	// C's load_messages() exits(1) if the corpus cannot be read (src/fight.c:133-137),
	// so a load failure stops boot here too.
	if err := manager.SetCombatMessageFunc(); err != nil {
		fatal("combat messages did not load — refusing to start: %v", err)
	}
	manager.SetFleeHooks() // Wire wimpy auto-flee after callback replacement (DP-389)

	// Verify critical combat hooks are wired (DP-952).
	// This check is placed before any long-lived resource with a defer so that
	// an early exit does not skip cleanup.
	if err := manager.GetCombatEngine().ValidateCallbacks(); err != nil {
		fatal("critical combat hook not wired — refusing to start: %v", err)
	}

	// Initialize scripting engine
	if *scriptsDir == "" {
		*scriptsDir = *worldDir + "/scripts"
	}
	gameWorld.ScriptsDir = *scriptsDir
	slog.Info("Loading scripts", "path", *scriptsDir)
	worldAdapter := game.NewWorldScriptableAdapter(gameWorld)
	scriptEngine := scripting.NewEngine(*scriptsDir, worldAdapter)
	defer scriptEngine.Close()
	game.ScriptEngine = scriptEngine

	// The store-of-record save seam (DP-1365): every game-layer save point
	// (the save command, autosave, the void pull) writes the database login
	// reads, through the player's session so session-owned record fields
	// survive. A missing session reports a skipped save, never a successful
	// one.
	manager.WirePlayerSaver(gameWorld)

	// Initialize board system (DP-422)
	gameWorld.GetOrInitBoards(*worldDir)
	gameWorld.Boards.SetWorld(gameWorld)

	// Notification workers never run on the game loop. No credentials in the
	// API responses: portal credentials use encrypted storage; environment values
	// remain a compatibility fallback.
	notificationPath := os.Getenv("DP_NOTIFICATION_CONFIG_PATH")
	if notificationPath == "" {
		notificationPath = "data/notifications.json"
	}
	notifications, err := notify.New(notificationPath)
	if err != nil {
		fatal("Initialize notifications: %v", err)
	}
	manager.SetNotifications(notifications)
	gameWorld.SetGossipObserver(notifications.PublishGossip)
	loopHealth := loophealth.NewTracker()
	notificationCtx, stopNotifications := context.WithCancel(context.Background())
	defer stopNotifications()
	notifications.Run(notificationCtx, loopHealth.LastCompleted)

	// Start game loop (heartbeat, mobile activity, combat ticks).
	// PointUpdate shares the hourly heartbeat in live and DP_CLOCK modes.
	gameLoop := engine.NewGameLoop(engine.GameLoopCallbacks{
		OnBeginOutputTurn: manager.BeginHeartbeatOutput,
		OnEndOutputTurn: func() {
			manager.EndHeartbeatOutput()
			loopHealth.PulseCompleted()
		},
		OnDrainInput: func() {
			// DP-1201: per-pulse command drain (comm.c:603). Drains one queued
			// command per session when its wait reaches 0. Runs every tick, at
			// the top of heartbeat before OnPerformViolence.
			manager.DrainInputQueues()
		},
		OnEventProcess: func() {
			gameWorld.EventQueue.Process(context.Background())
		},
		OnZoneUpdate: gameWorld.ZoneUpdate,
		OnExtractPending: func() {
			manager.ExtractPendingChars()
		},
		OnPerformViolence: func() {
			// Production combat keeps its standalone ticker until the Phase 2
			// unification. Pumped DP_CLOCK heartbeats must dispatch C's
			// perform_violence slot, which is a no-op before combat begins.
			if dpclock.Frozen() {
				manager.GetCombatEngine().PerformRound()
			}
		},
		OnMobileActivity: func() {
			gameWorld.MobileActivity()
		},
		// comm.c:710-720 room_activity — FLAMING/UNDERWATER/WATER_NOSWIM fixed
		// self-damage, pulse-time room specs, and FLYING-sector falls, in C's
		// heartbeat position right after mobile_activity.
		OnRoomActivity: func() {
			gameWorld.RoomActivity()
		},
		// comm.c:758-797 object_activity — OS_ONPULSE object scripts, in C's
		// heartbeat position after room_activity.
		OnObjectActivity: func() {
			gameWorld.ObjectActivity()
		},
		OnWeatherAndTime: func() {
			game.WeatherAndTime(true, manager.SendToOutdoor)
		},
		OnAffectUpdate: func() {
			gameWorld.AffectUpdate()
		},
		// src/comm.c:825-830: hourly point_update then hunt_items, in both live
		// and deterministic-clock execution.
		OnPointUpdate: gameWorld.PointUpdate,
		OnHuntItems:   gameWorld.HuntItems,
		OnCheckIdlePasswords: func() {
			manager.CheckIdlePasswords()
		},
		// DP-1307: output that arrived without the player typing (combat
		// rounds, mobs, weather, another player's say) gets its prompt.
		OnFlushOutput: func() {
			manager.FlushAsyncPrompts()
		},
		// comm.c:832-837 auto_save — the one-minute slot whose tenth pass
		// runs Crash_save_all (objsave.c:1211-1223) over connected, playing,
		// PLR_CRASH-flagged characters.
		OnAutosave: func() {
			manager.AutosaveTick()
		},
		// comm.c:843 — write_mud_date_to_file every 60 minutes of pulses,
		// after record_usage, so etc/date_record tracks a long-running mud
		// calendar even without a shutdown (DP-1603).
		OnWriteMudDate: func() {
			if err := game.WriteMudDateToFile(); err != nil {
				slog.Error("write mud date record", "error", err)
			}
		},
	})
	manager.SetPulsePump(gameLoop.PumpPulses)
	// loopCtx ties the heartbeat to the server lifetime: canceling it drains the
	// loop the same way gameLoop.Stop() does (DP-892). Stop() remains the primary
	// signal-driven shutdown path below; loopCancel is the belt-and-suspenders.
	loopCtx, loopCancel := context.WithCancel(context.Background())
	defer loopCancel()
	gameLoop.Start(loopCtx)

	// Setup HTTP routes
	rootMux := &trackedMux{inner: http.DefaultServeMux}
	// apiDoc is the single OpenAPI document for the HTTP API. Huma generates
	// it from the registered operations; the root API below serves it at
	// /openapi.json, /api/openapi.json mirrors it, and the admin router adds
	// its migrated operations to it.
	apiDoc := apidoc.New()
	rootAPI := apiDoc.NewAPI(rootMux)
	apidoc.RegisterHealth(rootAPI, loopHealth.Check)
	apidoc.RegisterSetupStatus(rootAPI, func() (int, error) {
		if database == nil {
			return 0, fmt.Errorf("persistent player store unavailable")
		}
		return database.CountPlayers()
	}, startedWithoutCharacters)
	apidoc.RegisterConnections(rootAPI, func() apidoc.ConnectionInfo {
		plain, encrypted := telnet.ListenerAddresses()
		return apidoc.ConnectionInfo{Telnet: apidoc.ConnectionAt(plain), TelnetTLS: apidoc.ConnectionAt(encrypted), Whod: apidoc.ConnectionAt(manager.WhodListenerAddr())}
	})

	rootMux.HandleFunc("/ws", manager.HandleWebSocket)
	// The Mudlet world map, generated from the live world. Public on purpose:
	// Mudlet downloads it before anyone logs in, and the site already
	// publishes the same rooms and exits.
	rootMux.Handle("/darkpawns-map.xml", manager.MudletMap())
	// Gauges describe state, not events, so they are sampled rather than
	// maintained. Tracking every mutation means finding every mutation, and one
	// missed path leaves the gauge wrong until restart; re-reading the truth on
	// a timer cannot drift. Ten seconds is well inside a normal scrape interval.
	//
	// Until this existed, /metrics answered 200 with every gauge reading zero:
	// the collectors were registered and nothing ever wrote them, so a scraper
	// saw a healthy target reporting an empty world. Silence that looks like
	// data is worse than an endpoint that is honestly absent.
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-loopCtx.Done():
				return
			case <-ticker.C:
				metrics.SetPlayersOnline(gameWorld.GetPlayerCount())
				metrics.SetRoomsActive(len(gameWorld.Rooms()))
				metrics.SetMobsActive(gameWorld.ActiveMobCount())
			}
		}
	}()
	rootMux.Handle("/api/contact", contactHandler)
	// Serve the front door: -static wins, then the bundled browser client, then
	// a plain-text index. Both directories were validated at startup, so the
	// only way here with an empty field is a deliberate omission.
	if *staticDir != "" {
		fs := revalidated(http.FileServer(http.Dir(*staticDir)))
		rootMux.Handle("/", fs)
		slog.Info("Serving static site", "path", *staticDir)
	} else if *webDir != "" {
		fs := revalidated(http.FileServer(http.Dir(*webDir)))
		rootMux.Handle("/", fs)
		slog.Info("Serving web client", "path", *webDir)
	} else {
		rootMux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			if _, err := w.Write([]byte("Dark Pawns Server\nWebSocket: ws://" + r.Host + "/ws\n")); err != nil {
				slog.Warn("index page write failed", "error", err)
			}
		})
	}

	// The generated API contract is published without authentication so clients
	// can discover how to authenticate before making a protected request.
	// Huma serves it at /openapi.json; /api/openapi.json is the compatibility
	// alias deploy scripts and the website already point at.
	rootMux.HandleFunc("/api/openapi.json", apiDoc.Handler())

	// All other /api/ endpoints require a JWT bearer token.
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		web.WriteJSONError(w, http.StatusNotFound, "ENDPOINT_NOT_FOUND", "The requested API endpoint does not exist.", "Consult /openapi.json for supported endpoints.")
	})
	rootMux.Handle("/api/", web.AuthMiddleware(apiMux))

	// Admin routes — JWT-protected, role-gated
	// The log belongs beside the instance's other runtime state, under the game
	// root the process anchored to above (lib/ in a checkout). Naming it
	// absolutely keeps the warning below pointing at the file it means, instead
	// of at a logs/ directory that only exists relative to a CWD nobody chose.
	auditLogPath := filepath.Join(gameRoot, "logs", "audit.log")
	auditLogger, err := audit.NewAuditLogger(auditLogPath)
	if err != nil {
		// Non-fatal by design. NewAuditLogger creates the directory itself, so
		// what is left is a real permissions problem, and refusing to boot the
		// game over an admin-only log would be disproportionate: telnet, /ws,
		// /health and the world do not need it. Name what stops being recorded,
		// because a silent audit trail is indistinguishable from a clean one.
		slog.Warn("Audit trail disabled: world edits through /admin/ and security events (LogSecurityEvent) will not be recorded",
			"error", err, "path", auditLogPath)
	} else {
		// Reuse the panel's logger for the package-global one that
		// LogSecurityEvent (lockouts, bad-password probes, name validation
		// rejections) writes through — one append handle on the file, not two.
		audit.Use(auditLogger)
	}

	// Log buffer for admin operations panel — captures slog output in-memory
	logBuffer := admin.NewLogBuffer(1000)
	// Wire slog to also write to the buffer.
	// We use a fresh TextHandler writing to os.Stderr as the base, NOT
	// slog.Default().Handler(), because SetDefault with a wrapping handler
	// that references the old default creates a recursive lock in Go 1.26+.
	baseHandler := slog.NewTextHandler(os.Stderr, nil)
	logHandler := admin.NewSlogHandler(baseHandler, logBuffer)
	slog.SetDefault(slog.New(logHandler))

	// Mudlog observer (mudlog-push design, slice 1): the tap inside
	// game.MudLog feeds an in-memory ring the admin console reads, plus one
	// optional ntfy push from the ops environment (off unless
	// DP_MUDLOG_NTFY_URL is set — private by default). StartDefault wires
	// the process feed — the one the tap actually feeds — so the readers
	// and the tap can never be two different feeds.
	mudlogFeed := mudlog.StartDefault(context.Background(), nil)
	defer mudlogFeed.Stop()

	history := telemetry.New(time.Now())
	historyPath := filepath.Join(os.Getenv("DARKPAWNS_DATA_DIR"), "admin-history.json")
	if err := history.Load(historyPath); err != nil {
		slog.Error("load admin history", "error", err)
	}
	history.ObserveRelease(telemetry.CurrentRelease(), time.Now())
	historyDone := make(chan struct{})
	go func() { defer close(historyDone); history.Run(loopCtx, historyPath, gameWorld.GetPlayerCount) }()
	defer func() { loopCancel(); <-historyDone }()
	adminRouter, err := admin.NewRouter(gameWorld, auditLogger, logBuffer, database, manager, admin.WithSharedSpec(apiDoc), admin.WithMudlogFeed(mudlogFeed), admin.WithNotifications(notifications), admin.WithSettings(settingsManager), admin.WithLaunchctl(controlClient), admin.WithNetworkObserved(func() admin.NetworkObserved {
		plain, encrypted := telnet.ListenerAddresses()
		httpNumber, _ := strconv.Atoi(*port)
		return admin.NetworkObserved{
			HTTPPort:  httpNumber,
			HTTPBind:  *httpBind,
			Telnet:    plain,
			TelnetTLS: encrypted,
			Whod:      manager.WhodListenerAddr(),
		}
	}), admin.WithBuildInfo(version, commit), admin.WithAccountBudget(loginBudget), admin.WithHistory(history), admin.WithPlayerRenameObserver(mailIdentityCache), admin.WithMUDcastPolicy(mudcastAdminStore{}))
	if err != nil {
		fatal("failed to init admin router: %v", err)
	}
	// Health endpoint is unauthenticated — registered before the auth-wrapped catch-all
	rootMux.HandleFunc("/admin/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{"status":"ok"}`)); err != nil {
			slog.Warn("admin health write failed", "error", err)
		}
	})
	rootMux.Handle("/admin/", adminRouter)
	rootMux.Handle("/login", adminLoginPage(adminRouter))

	// Serve admin UI static assets (compiled React app)
	adminUIDir := os.Getenv("ADMIN_UI_DIR")
	if adminUIDir == "" {
		adminUIDir = "admin-ui-dist"
	}
	rootMux.Handle("/assets/", http.StripPrefix("/assets/", fingerprinted(http.FileServer(http.Dir(filepath.Join(adminUIDir, "assets"))))))

	// Test hook for the API route drift gate (TestAPIRouteDriftGate in
	// api_routes_test.go): with the env guard set, print the root route table
	// and the generated operations and exit before any listener binds. The
	// subprocess boot pattern is documented in main_test.go.
	if os.Getenv("DP_DUMP_API_ROUTES") == "1" {
		dumpAPIRoutes(rootMux, apiDoc)
		os.Exit(0) //nolint:gocritic // exitAfterDefer: test-hook subprocess (see api_routes_test.go); defers intentionally skipped
	}

	// Track the production zone reset goroutine for graceful shutdown.
	// DP_CLOCK performs this initial population synchronously so the harness's
	// readiness marker guarantees fixtures exist before character setup.
	var wg sync.WaitGroup
	initializeWorld := func() {
		slog.Info("Starting zone resets...")
		if err := gameWorld.StartZoneResets(); err != nil {
			slog.Error("Zone reset error", "error", err)
		} else {
			slog.Info("Zone resets complete")
		}

		// C's boot_db() rebuilds the world from the static area files and the
		// zone reset tables and restores no transient state: dropped objects,
		// corpses, loose money, ash, mob positions, door state and recent
		// gossip all disappear on restart. A world snapshot written by an older
		// Go build is ignored, reported once, and never replayed (RULEBOOK R4).
		game.IgnoreLegacyWorldState()

		// Build initial spec-room cache now that mobs/items are in place.

		// Readiness marker, shared with cmd/dp-oracle-diff through
		// internal/bootmarker so the two cannot drift. The differential harness
		// holds every scenario here, and holds a restarted engine here again.
		slog.Info(bootmarker.Ready, "world", "area files and zone resets")
	}
	if dpclock.Frozen() {
		initializeWorld()
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			initializeWorld()
		}()
	}

	// Start server
	addr := listenAddr(*httpBind, *port)
	slog.Info("Server listening", "address", addr)
	slog.Info("WebSocket endpoint", "url", "ws://localhost:"+*port+"/ws")

	// Offer the Mudlet package over GMCP Client.GUI. Off unless configured:
	// once on, every Mudlet player downloads from this URL, so it must be a
	// public copy of mudlet/darkpawns.xml at the version this binary embeds.
	if packageURL := os.Getenv("DP_MUDLET_PACKAGE_URL"); packageURL != "" {
		session.SetGMCPClientGUI(packageURL, mudlet.Version)
		slog.Info("Mudlet package offered over GMCP", "url", packageURL, "version", mudlet.Version)
	}
	// Offer the world map over GMCP Client.Map: the public URL through which
	// this server's /darkpawns-map.xml is reached. Off unless configured.
	if mapURL := os.Getenv("DP_MUDLET_MAP_URL"); mapURL != "" {
		session.SetGMCPClientMap(mapURL)
		slog.Info("Mudlet world map offered over GMCP", "url", mapURL)
	}
	// Offer Discord Rich Presence over GMCP External.Discord (Mudlet standard).
	// Off unless DP_DISCORD_APPLICATION_ID or DP_DISCORD_INVITE_URL is set.
	if appID, inviteURL := os.Getenv("DP_DISCORD_APPLICATION_ID"), os.Getenv("DP_DISCORD_INVITE_URL"); appID != "" || inviteURL != "" {
		session.SetGMCPDiscord(session.GMCPDiscordConfig{
			ApplicationID:  appID,
			InviteURL:      inviteURL,
			Game:           os.Getenv("DP_DISCORD_GAME_NAME"),
			SmallImage:     os.Getenv("DP_DISCORD_SMALL_IMAGE"),
			SmallImageText: os.Getenv("DP_DISCORD_SMALL_IMAGE_TEXT"),
		})
		slog.Info("Discord Rich Presence offered over GMCP", "application_id_set", appID != "", "invite_url", inviteURL)
	}
	// Offer server-initiated streaming over GMCP MUDcast 1 (MCSP; RFC 8628
	// device pairing + structural privacy tee). Off unless DP_MUDCAST_HUB_URL
	// is set to a validated hub URL: https is required outside loopback, and
	// http is accepted only for loopback hosts. An invalid hub URL, min-delay,
	// or signing-key option disables MUDcast for this boot without refusing
	// the game itself, and never falls back to plaintext or unattested
	// streaming. There is no go-live hook and no environment switch for a
	// Discord announcement: a stream that has just connected is inside its
	// delay and is not public yet. The only announcement path is the
	// evidence-gated watcher (pkg/session/mudcast_announce.go), which needs
	// the broadcaster's opt-in and the operator's consent in the
	// notification routing, and posts nothing until the hub's public
	// directory lists the stream. It is off until a HIGOD turns it on in the
	// console; the log line reports which way it is set.
	if mudcastCfg, mudcastEnabled, mudcastErr := mudcastConfigFromEnv(os.LookupEnv); mudcastErr != nil {
		slog.Error("MUDcast disabled: invalid configuration", "error", mudcastErr)
	} else if mudcastEnabled {
		session.SetMUDcastConfig(mudcastCfg)
		hubHost := ""
		if hubParsed, parseErr := url.Parse(mudcastCfg.HubURL); parseErr == nil {
			hubHost = hubParsed.Host
		}
		slog.Info("MUDcast 1 offered over GMCP",
			"hub_host", hubHost,
			"min_delay_sec", session.MUDcastDelayFloorSec(),
			"policy_enabled", session.CurrentMUDcastPolicy().Enabled,
			"domain", mudcastCfg.Domain,
			"signing_kid", mudcastCfg.SigningKID,
			"attestation_enabled", mudcastCfg.SigningKey != "",
			"discord_go_live_announce", notifications.StreamLiveEnabled(),
		)
	}

	telnet.SetMSSPIdentity(msspIdentityFromEnv())

	exitOnStartupFailure := func() {
		gameWorld.StopAITicker()
		loopCancel()
		gameLoop.Stop()
		telnet.Stop()
		manager.StopWhodListener()
		wg.Wait()
	}

	// Start telnet listener
	if *telnetPort > 0 {
		if err := telnet.ListenOn(*telnetBind, *telnetPort, manager); err != nil {
			slog.Error("Telnet listener failed", "error", err)
			exitOnStartupFailure()
			os.Exit(1) //nolint:gocritic // exitAfterDefer: resources stopped explicitly above
		}
		slog.Info("Telnet listening", "port", *telnetPort)
	}

	// WHOD is C's separate who-daemon port (src/whod.c; init_whod is called
	// with the game port at src/comm.c:274). C's rule is the game port + 1, so
	// the flag's -1 default derives it from -telnet-port and a stock self-host
	// matches C. That derivation collides with a TLS listener on telnet+1
	// (prod: 7777/7778) — WHOD binds first and the TLS bind then fails
	// fatally, which would have crash-looped prod on 2026-10-13 had the deploy
	// pre-flight not caught it and given the unit an explicit -whod-port 7779
	// — so an effective port, derived or explicit, that -telnet-port or
	// -telnet-tls-port already owns turns WHOD off with an error naming both
	// flags instead of taking the TLS port down. Like C's daemon, plaintext
	// only.
	whodListenPort, whodCollision := resolveWhodPort(*whodPort, *telnetPort, *telnetTLS)
	switch {
	case whodCollision != "":
		slog.Error("WHOD disabled: -whod-port collides with "+whodCollision,
			"port", whodListenPort)
	case whodListenPort > 0:
		if err := manager.StartWhodListenerOn(*whodBind, whodListenPort); err != nil {
			slog.Error("WHOD listener failed", "port", whodListenPort, "error", err)
			exitOnStartupFailure()
			os.Exit(1) //nolint:gocritic // exitAfterDefer: resources stopped explicitly above
		}
		slog.Info("WHOD listening", "port", whodListenPort)
	}

	// TLS telnet is opt-in, with its own certificate variables: TLS_CERT_FILE
	// and TLS_KEY_FILE switch the HTTP server to HTTPS, which a deployment
	// behind a TLS-terminating proxy must not do. Asking for the port without
	// a certificate is a broken configuration, not a reason to serve plaintext.
	if *telnetTLS > 0 {
		certFile, keyFile := os.Getenv("TELNET_TLS_CERT_FILE"), os.Getenv("TELNET_TLS_KEY_FILE")
		if certFile == "" || keyFile == "" {
			slog.Error("-telnet-tls-port needs TELNET_TLS_CERT_FILE and TELNET_TLS_KEY_FILE")
			exitOnStartupFailure()
			os.Exit(1) //nolint:gocritic // exitAfterDefer: resources stopped explicitly above
		}
		if err := telnet.ListenTLSOn(*telnetTLSBind, *telnetTLS, manager, certFile, keyFile); err != nil {
			slog.Error("Telnet TLS listener failed", "error", err)
			exitOnStartupFailure()
			os.Exit(1) //nolint:gocritic // exitAfterDefer: resources stopped explicitly above
		}
	}

	// Handle shutdown gracefully
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	// Create handler with security middleware
	handler := web.SecurityHeaders(http.DefaultServeMux)

	// TLS configuration:
	//   - Cert + key both set → TLS enabled automatically
	//   - USE_TLS=true but certs missing → fatal (explicit intent, broken config)
	//   - No certs → plaintext with warning
	certFile := os.Getenv("TLS_CERT_FILE")
	keyFile := os.Getenv("TLS_KEY_FILE")
	useTLS := os.Getenv("USE_TLS") == "true"

	if useTLS && (certFile == "" || keyFile == "") {
		slog.Error("USE_TLS=true but TLS_CERT_FILE and TLS_KEY_FILE are not set")
		gameLoop.Stop()
		os.Exit(1) //nolint:gocritic // exitAfterDefer: gameLoop.Stop() called explicitly above
	}
	haveCerts := certFile != "" && keyFile != ""

	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
	}

	errChan := make(chan error, 1)

	go func() {
		if haveCerts {
			slog.Info("Starting HTTPS server", "address", addr)
			if err := srv.ListenAndServeTLS(certFile, keyFile); err != nil && err != http.ErrServerClosed {
				errChan <- err
			}
		} else {
			slog.Warn("TLS disabled — WebSocket and API traffic is unencrypted. Set TLS_CERT_FILE and TLS_KEY_FILE for production.", "address", addr)
			if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				errChan <- err
			}
		}
	}()

	shutdownFromCommand := false
	serverErr := false
	select {
	case <-sigChan:
		slog.Info("Received shutdown signal")
	case request := <-manager.ShutdownRequests():
		if request.Marker != "" {
			markerPath := filepath.Join("..", request.Marker)
			file, markerErr := os.OpenFile(filepath.Clean(markerPath), os.O_CREATE|os.O_WRONLY, 0o640)
			if markerErr != nil {
				slog.Error("failed to write shutdown marker", "path", markerPath, "error", markerErr)
			} else if closeErr := file.Close(); closeErr != nil {
				slog.Error("failed to close shutdown marker", "path", markerPath, "error", closeErr)
			}
		}
		slog.Info("Shutdown requested by command", "marker", request.Marker)
		// The command already sent C's global text and all-save output.
		shutdownFromCommand = true
	case err := <-errChan:
		slog.Error("Server error, shutting down gracefully", "error", err)
		serverErr = true
	}
	slog.Info("Shutting down gracefully...")

	// 1. Stop standalone world tickers, then stop heartbeat callbacks. A
	// heartbeat callback can be doing slow world work, so bound the wait
	// instead of allowing SIGKILL to decide (see heartbeatStopTimeout).
	// The AI ticker and point update ticker share the World's done channel;
	// StopAITicker closes it and stops both. Zone resets use this heartbeat.
	gameWorld.StopAITicker()
	loopCancel()
	heartbeatCtx, heartbeatCancel := context.WithTimeout(context.Background(), heartbeatStopTimeout)
	heartbeatErr := gameLoop.StopContext(heartbeatCtx)
	heartbeatCancel()
	if heartbeatErr != nil {
		slog.Error("Heartbeat did not stop before shutdown deadline", "error", heartbeatErr)
	}

	// 2. Stop telnet listener (accepting new TCP connections)
	telnet.Stop()

	// 2b. Stop the WHOD daemon (src/comm.c:290 close_whod)
	manager.StopWhodListener()

	// 3. Stop HTTP/WebSocket server (accepting new WebSocket connections)
	ctx, cancel := context.WithTimeout(context.Background(), httpStopTimeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		slog.Error("HTTP server shutdown error", "error", err)
	}

	// 4. Drain active player sessions (stops combat, broadcasts leave, saves profiles, closes connections)
	if shutdownFromCommand {
		manager.ShutdownGracefullyWithoutNotice(playerSaveTimeout)
	} else {
		manager.ShutdownGracefully(playerSaveTimeout)
	}

	// Wait for the boot/zone-reset goroutine to finish so nothing is still
	// mutating the world while sessions close.
	wg.Wait()

	// C's shutdown writes the mud date after the sockets close and alongside
	// the clan/whod saves (src/comm.c:289-291: save_clans, close_whod,
	// write_mud_date_to_file). Player profiles were drained above; transient
	// world state is rebuilt from the area files on the next boot. Do not
	// reintroduce a world snapshot (RULEBOOK R4).
	if err := game.WriteMudDateToFile(); err != nil {
		slog.Error("write mud date record", "error", err)
	}
	slog.Info("Shutdown complete. Farewell.")
	if serverErr {
		os.Exit(1) //nolint:gocritic // exitAfterDefer: graceful shutdown completed above
	}
}

// MUDcast (MCSP) configuration defaults. The hub URL is the only opt-in:
// DP_MUDCAST_HUB_URL enables streaming, and the remaining DP_MUDCAST_*
// variables below refine it only when the hub URL is set. Play/live URLs are
// fixed Dark Pawns values rather than operator input.
//
// The delay is two settings, and the higher is the floor of every stream:
// DP_MUDCAST_MIN_DELAY is the operator's, fixed for the boot, and the
// admin policy's delay_sec (session.MUDcastPolicy, 30 by default) is the
// administrator's. An unset variable adds nothing, so the administrator
// can adjust the delay; a set one holds the line from below.
const (
	mudcastMaxMinDelaySec    = session.MUDcastMaxDelaySec
	mudcastDefaultSigningKID = "dp-2026-01"
	mudcastDefaultDomain     = "darkpawns.org"
	mudcastPlayURL           = "https://darkpawns.org/play"
	mudcastLiveURL           = "https://darkpawns.org/live"
)

// isLoopbackHostname reports whether a URL hostname names this host only:
// the localhost name or a loopback IP literal.
func isLoopbackHostname(host string) bool {
	name := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if name == "localhost" {
		return true
	}
	ip := net.ParseIP(name)
	return ip != nil && ip.IsLoopback()
}

// validateMUDcastHubURL checks a hub base URL for plaintext or credential
// risk and returns its normalized form. Errors never echo the raw value,
// which may carry credentials.
func validateMUDcastHubURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	for _, r := range s {
		if r <= ' ' || r == 0x7f {
			return "", fmt.Errorf("invalid DP_MUDCAST_HUB_URL: contains whitespace or control characters")
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("invalid DP_MUDCAST_HUB_URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", fmt.Errorf("invalid DP_MUDCAST_HUB_URL: scheme must be https (http is allowed only on loopback)")
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("invalid DP_MUDCAST_HUB_URL: missing host")
	}
	if u.User != nil {
		return "", fmt.Errorf("invalid DP_MUDCAST_HUB_URL: must not contain credentials")
	}
	if u.RawQuery != "" || u.ForceQuery {
		return "", fmt.Errorf("invalid DP_MUDCAST_HUB_URL: must not contain a query")
	}
	if u.Fragment != "" {
		return "", fmt.Errorf("invalid DP_MUDCAST_HUB_URL: must not contain a fragment")
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		return "", fmt.Errorf("invalid DP_MUDCAST_HUB_URL: host must name a hub address")
	}
	if scheme == "http" && !isLoopbackHostname(host) {
		return "", fmt.Errorf("invalid DP_MUDCAST_HUB_URL: https is required outside loopback")
	}
	u.Scheme = scheme
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

// parseMUDcastMinDelay reads DP_MUDCAST_MIN_DELAY. A blank value is unset:
// it adds no floor, and the admin policy's delay_sec (30 by default) is the
// least delay a stream may use. Any other value must be an integer in
// [0, 3600].
func parseMUDcastMinDelay(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > mudcastMaxMinDelaySec {
		return 0, fmt.Errorf("invalid DP_MUDCAST_MIN_DELAY %q: must be an integer in [0, %d]", raw, mudcastMaxMinDelaySec)
	}
	return n, nil
}

func validateMUDcastKID(kid string) error {
	if len(kid) == 0 || len(kid) > 64 {
		return fmt.Errorf("invalid DP_MUDCAST_SIGNING_KID")
	}
	for _, r := range kid {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' && r != '.' {
			return fmt.Errorf("invalid DP_MUDCAST_SIGNING_KID")
		}
	}
	return nil
}

func validateMUDcastDomain(domain string) error {
	d := strings.ToLower(strings.TrimSpace(domain))
	if len(d) == 0 || len(d) > 253 || !strings.Contains(d, ".") {
		return fmt.Errorf("invalid DP_MUDCAST_DOMAIN")
	}
	for _, label := range strings.Split(d, ".") {
		if len(label) == 0 || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return fmt.Errorf("invalid DP_MUDCAST_DOMAIN")
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return fmt.Errorf("invalid DP_MUDCAST_DOMAIN")
			}
		}
	}
	return nil
}

// mudcastPolicyPath names the file the native broadcast policy is saved in:
// DP_MUDCAST_POLICY_PATH when set, else mudcast-policy.json beside the
// settings file. For a managed instance that directory is the instance's
// lib/data (the launcher names it with DP_SETTINGS_PATH), so the policy
// lives with the hub URL file's instance and is snapshotted with it.
func mudcastPolicyPath(settingsPath string, lookup func(string) (string, bool)) string {
	if v, ok := lookup("DP_MUDCAST_POLICY_PATH"); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	if strings.TrimSpace(settingsPath) == "" {
		settingsPath = "data/settings.json"
	}
	return filepath.Join(filepath.Dir(settingsPath), "mudcast-policy.json")
}

// mudcastConfigFromEnv resolves MCSP streaming from the environment. An
// unset or blank DP_MUDCAST_HUB_URL leaves streaming disabled with no error;
// any other variable alone never enables it. A set hub URL with an invalid
// delay, signing key, key ID, or domain returns an error so the caller can
// leave streaming disabled instead of connecting insecurely or unattested
// when attestation was configured.
func mudcastConfigFromEnv(lookup func(string) (string, bool)) (session.MUDcastConfig, bool, error) {
	hubRaw, ok := lookup("DP_MUDCAST_HUB_URL")
	if !ok || strings.TrimSpace(hubRaw) == "" {
		return session.MUDcastConfig{}, false, nil
	}
	hubURL, err := validateMUDcastHubURL(hubRaw)
	if err != nil {
		return session.MUDcastConfig{}, false, err
	}
	delayRaw, _ := lookup("DP_MUDCAST_MIN_DELAY")
	minDelay, err := parseMUDcastMinDelay(delayRaw)
	if err != nil {
		return session.MUDcastConfig{}, false, err
	}
	signingKey := ""
	if v, present := lookup("DP_MUDCAST_SIGNING_KEY"); present {
		signingKey = strings.TrimSpace(v)
	}
	if signingKey != "" {
		if _, err := mudcast.ParseSigningKey(signingKey); err != nil {
			return session.MUDcastConfig{}, false, fmt.Errorf("invalid DP_MUDCAST_SIGNING_KEY: %w", err)
		}
	}
	signingKID := mudcastDefaultSigningKID
	if v, present := lookup("DP_MUDCAST_SIGNING_KID"); present && strings.TrimSpace(v) != "" {
		signingKID = strings.TrimSpace(v)
		if err := validateMUDcastKID(signingKID); err != nil {
			return session.MUDcastConfig{}, false, err
		}
	}
	domain := mudcastDefaultDomain
	if v, present := lookup("DP_MUDCAST_DOMAIN"); present && strings.TrimSpace(v) != "" {
		domain = strings.ToLower(strings.TrimSpace(v))
		if err := validateMUDcastDomain(domain); err != nil {
			return session.MUDcastConfig{}, false, err
		}
	}
	return session.MUDcastConfig{
		HubURL:      hubURL,
		MinDelaySec: minDelay,
		PlayURL:     mudcastPlayURL,
		LiveURL:     mudcastLiveURL,
		MUD:         "darkpawns",
		MUDName:     "Dark Pawns",
		Domain:      domain,
		SigningKey:  signingKey,
		SigningKID:  signingKID,
		// No announcement setting is read here on purpose. Consent to a
		// Discord go-live announcement lives in the notification routing
		// (notify.Config.AnnounceStreamLive), where the console sets it and
		// the audit trail records it; an environment variable would be a
		// second, untracked way to turn it on.
	}, true, nil
}

// generateEphemeralJWTSecret returns a random hex-encoded 32-byte secret for
// development boots where JWT_SECRET is unset or too short. The result is 64
// hex chars (>= auth.MinJWTSecretLength). Used only when ENVIRONMENT=development.
func generateEphemeralJWTSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// validateDir reports, in operator terms, why a directory cannot be served.
func validateDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("not a directory")
	}
	return nil
}

// validateWorldDir checks the two mistakes that cost the most time to diagnose:
// a -world path that does not exist, and a -world path one level too high
// (lib/ instead of lib/world), which the room parser reports only as a missing
// lib/wld file several steps later.
func validateWorldDir(dir string) error {
	if err := validateDir(dir); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, "wld")); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("no wld/ subdirectory: -world wants the directory holding wld/, mob/, obj/, zon/ and shp/, not its parent")
		}
		return err
	}
	return nil
}

// fatal logs an error message and exits the process. Kept in a helper so that
// early validation failures in main do not trip gocritic's exitAfterDefer check.
func fatal(format string, args ...interface{}) {
	slog.Error(fmt.Sprintf(format, args...))
	os.Exit(1)
}

// Cache policy for static files, which differs by whether the filename carries
// a build hash.
//
// The front door ships unversioned names — style.css, client.js — and sent no
// Cache-Control at all, leaving browsers to cache it heuristically. A browser
// that had stored the pre-restructure stylesheet went on using it, so the page
// rendered new markup against the old rules: the wordmark lost its .brand rule
// and fell back to the user-agent's link blue. "no-cache" does not forbid
// storing, only using a stored copy without asking, so Last-Modified still
// yields a 304 and the body is sent again only when it has actually changed.
func revalidated(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

// Vite fingerprints the admin bundle, so a changed file is a changed URL and
// the old one is never requested again. Those can be cached hard.
func fingerprinted(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		h.ServeHTTP(w, r)
	})
}

// applySettingsEnvironment installs the settings file's effective values into
// the process environment for the boot-time integrations that still read
// env (the ntfy pusher, contact form, proxy trust). It is
// idempotent: effective already prefers an exported variable, so an
// overridden field writes its own value back and nothing flips. Installs go
// through the manager, which remembers what it wrote: a boot-installed
// variable is not an operator export, so later console saves are never
// masked or badged by the values this function put there.
func applySettingsEnvironment(manager *settings.Manager) {
	effective := manager.Effective()
	// Install only real file changes: a value equal to the compiled-in
	// default would otherwise manufacture a phantom environment override,
	// and an inherited exported variable stays authoritative as it always
	// was. The console badges whatever still wins.
	install := func(name, value, defaultValue string) {
		if value == "" || value == defaultValue {
			return
		}
		if _, err := manager.InstallEnv(name, value); err != nil {
			// A failed write only means the inherited environment value (or
			// the integration's default) still applies; say so and continue.
			slog.Warn("could not install settings value into environment", "name", name, "error", err)
		}
	}
	join := func(values []string) string { return strings.Join(values, ",") }
	install("TRUSTED_PROXIES", join(effective.Access.TrustedProxies), "")
	install("DP_MUDLOG_NTFY_URL", effective.StaffPush.URL, "")
	install("DP_MUDLOG_NTFY_LEVEL", strconv.Itoa(effective.StaffPush.MinLevel), "31")
	install("DP_MUDLOG_NTFY_TYPE", strconv.Itoa(effective.StaffPush.MinType), "1")
	install("DP_MUDLOG_NTFY_RATE", strconv.Itoa(effective.StaffPush.RatePerMinute), "30")
	install("CONTACT_TO", effective.Contact.To, "")
	install("CONTACT_SMTP_HOST", effective.Contact.SMTPHost, "")
	install("CONTACT_SMTP_PORT", strconv.Itoa(effective.Contact.SMTPPort), "0")
	install("CONTACT_SMTP_USER", effective.Contact.SMTPUser, "")
	install("CONTACT_TURNSTILE_SITE_KEY", effective.Contact.TurnstileSiteKey, "")
	install("CONTACT_TURNSTILE_HOSTNAMES", join(effective.Contact.TurnstileHostnames), "")
	setSecret := func(name string, kind string) {
		value, ok := manager.SecretValue(kind)
		if !ok {
			return
		}
		if _, err := manager.InstallEnv(name, value); err != nil {
			slog.Warn("could not install settings secret into environment", "name", name, "error", err)
		}
	}
	setSecret("DP_MUDLOG_NTFY_TOKEN", settings.SecretStaffPushToken)
	setSecret("CONTACT_SMTP_PASSWORD", settings.SecretContactSMTP)
	setSecret("CONTACT_TURNSTILE_SECRET", settings.SecretContactTurnstile)
}
