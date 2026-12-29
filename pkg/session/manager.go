// Package session manages WebSocket connections and player sessions.
package session

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/zax0rz/darkpawns/pkg/auth"
	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/db"
	"github.com/zax0rz/darkpawns/pkg/events"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/mudletmap"
	"github.com/zax0rz/darkpawns/pkg/notify"
	"github.com/zax0rz/darkpawns/pkg/observer"
	"github.com/zax0rz/darkpawns/pkg/olc"
	"golang.org/x/time/rate"
)

// jwtEffectiveLifetime is the effective token lifetime before the session
// rotates the JWT. The underlying JWT library issues 24h tokens, but the
// session layer treats tokens as expired after this duration and proactively
// refreshes them starting at jwtRefreshWindow before expiry.
const (
	jwtEffectiveLifetime = 1 * time.Hour
	jwtRefreshWindow     = 15 * time.Minute
)

// webSocketMaxConnsPerIP caps simultaneous WebSocket sessions from one client
// address (WEBSOCKET_MAX_CONNS_PER_IP). The C server had no per-address cap
// at all; this is flood protection, so it is sized for the game's own
// multiplay allowance of three characters per player (help MULTIPLAY), for
// two players sharing a home connection, with room to reconnect. The
// three-character rule itself stays what it was in C: policy, enforced by
// immortals, not code.
// webSocketMaxConnsPerIP is atomic: the admin console's settings manager
// swaps it live, so a saved change applies to the next upgrade request.
var webSocketMaxConnsPerIP atomic.Int32

// webSocketMaxTotalConns caps simultaneous WebSocket sessions process-wide
// (WEBSOCKET_MAX_TOTAL_CONNS). Per-IP accounting cannot bound a flood on its
// own: auth.GetIPFromRequest returns the full-precision source address with no
// IPv6 /64 aggregation, so a client rotating addresses keeps every per-IP
// bucket under its limit. This total, like the telnet listener's
// maxTotalConns pre-handshake limit, is the real protection. The default keeps
// worst-case descriptor use under a stock 1024 soft RLIMIT_NOFILE even with
// the 200-connection telnet listener, its reverse-DNS and WHOD sockets, and
// every listening descriptor.
// webSocketMaxTotalConns is atomic for the same live-swap reason as the
// per-IP cap above.
var webSocketMaxTotalConns atomic.Int32

func init() {
	webSocketMaxConnsPerIP.Store(8)
	webSocketMaxTotalConns.Store(500)
	if v := os.Getenv("WEBSOCKET_MAX_CONNS_PER_IP"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > math.MaxInt32 {
			slog.Warn("WEBSOCKET_MAX_CONNS_PER_IP invalid, using default", "value", v, "default", webSocketMaxConnsPerIP.Load())
		} else {
			webSocketMaxConnsPerIP.Store(int32(n)) // #nosec G109 -- n bounds-checked against math.MaxInt32 above
		}
	}
	if v := os.Getenv("WEBSOCKET_MAX_TOTAL_CONNS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > math.MaxInt32 {
			slog.Warn("WEBSOCKET_MAX_TOTAL_CONNS invalid, using default", "value", v, "default", webSocketMaxTotalConns.Load())
		} else {
			webSocketMaxTotalConns.Store(int32(n)) // #nosec G109 -- n bounds-checked against math.MaxInt32 above
		}
	}
}

// ApplyWebSocketLimits replaces the live WebSocket caps and the pre-auth
// idle deadline (which mirrors the telnet listener's). Values below 1 (and a
// non-positive idle) are refused so a bad save cannot reject everyone.
func ApplyWebSocketLimits(perIP, total int, idle time.Duration) error {
	if perIP < 1 || total < 1 || perIP > math.MaxInt32 || total > math.MaxInt32 || idle <= 0 {
		return fmt.Errorf("websocket limits must be positive and within int32: perIP=%d total=%d idle=%s", perIP, total, idle)
	}
	webSocketMaxConnsPerIP.Store(int32(perIP))
	webSocketMaxTotalConns.Store(int32(total))
	preAuthIdleTimeoutNanos.Store(int64(idle))
	return nil
}

// allowedWebSocketOrigins lists the public origins that may connect.
var allowedWebSocketOrigins = []string{
	"https://darkpawns.org",
}

// Manager handles all active sessions.
type Manager struct {
	observer        *observer.Hub
	observers       sync.Map // *game.Player -> *observation, independent of the lifecycle lock
	outputBatch     heartbeatOutput
	deferAsyncMu    sync.Mutex
	deferAsyncDepth int
	notifications   *notify.Service // installed before listeners start

	// mudletMap is the generated Mudlet world map (GMCP Client.Map and the
	// /darkpawns-map.xml endpoint).
	mudletMap *mudletmap.Cache

	// Serializes body admission, duplicate adoption and retirement. C performs
	// these operations sequentially (comm.c game_loop / close_socket).
	// Never acquire this while holding mu or a world lock.
	playerLifecycleMu sync.Mutex

	entryNameMu  sync.Mutex // Protects names held by non-playing descriptors.
	entryNames   map[*Session]string
	creationMu   sync.Mutex // Serializes first-player selection with persistence.
	mu           sync.RWMutex
	snoopMu      sync.RWMutex          // protects the bidirectional snoop links
	sessions     map[string]*Session   // keyed by player name
	descMu       sync.Mutex            // guards descriptors only; never held while taking mu
	descriptors  map[*Session]struct{} // all live descriptors (including pre-login)
	world        *game.World
	whod         *whodListener // C's WHOD daemon (src/whod.c); nil when disabled
	combatEngine *combat.CombatEngine
	shopManager  *game.ShopManager
	pulsePumpMu  sync.RWMutex
	pulsePump    func(int) error
	db           db.GameStore
	hasDB        bool
	loginLimiter *auth.IPRateLimiter // Rate limiter for login attempts
	upgrader     websocket.Upgrader

	// Per-IP connection tracking (C5)
	ipConnCount map[string]int
	// totalConnCount is every accepted WebSocket connection process-wide, the
	// counterpart of the telnet listener's maxTotalConns. Guarded by ipConnMu.
	totalConnCount int
	ipConnMu       sync.Mutex

	// Autosave bookkeeping: C's heartbeat-local mins_since_crashsave
	// (comm.c:832-837), guarded separately so the autosave slot never
	// contends the session map lock.
	autosaveMu         sync.Mutex
	minsSinceCrashsave int

	// Login attempt lockout tracker (H-15)
	loginAttempts *auth.LoginAttemptTracker
	// accountBudget bounds wrong passwords per account name across IPs (L2-004); nil-safe no-op when disabled.
	accountBudget *auth.AccountBudgetTracker

	// Account-level login lockout tracker (DP-592)

	// olcRegistry is the typed admission registry shared by every OLC
	// frontend. The registry owns claims; the session owns descriptor state.
	olcRegistry *olc.Registry

	// Wizlock state — when true, only immortal players may log in
	wizlockMutex sync.Mutex
	wizlocked    bool
	wizlockLevel int

	// godCrowned is the in-process latch for the first-player-God bootstrap
	// (init_char, db.c:3016). Under DP_FRESH_MUD (the oracle harness path), the
	// MUD is treated as fresh and exactly ONE character per process is crowned —
	// godCrowned flips true on the first crown so subsequent chars are ordinary
	// mortals, matching C's "first player ever" semantics within a single boot.
	// Production uses the persisted CountPlayers()==0 check instead.
	godCrowned atomic.Bool

	// nextConnectionNumber mirrors C's last_desc counter for the dc command.
	// It is protected by m.mu and wraps from 999 back to 1.
	nextConnectionNumber int

	// nextEphemeralPlayerID mirrors C's process-local idnum sequence when the
	// development/oracle server is deliberately running without a database.
	// It is never persisted and is not used when the database owns identity.
	nextEphemeralPlayerID int

	// shutdownRequests carries C do_shutdown's process-level request to the
	// server entrypoint after the command has emitted its player-facing bytes.
	shutdownRequests chan ShutdownRequest
}

// ShutdownRequest describes a C do_shutdown option. Marker is written beside
// the server working directory by cmd/server for reboot/die/pause semantics.
type ShutdownRequest struct {
	Marker string
}

// isLoopback reports whether remoteAddr resolves to the loopback interface
// (127.0.0.0/8 or ::1). It tolerates missing ports.
func isLoopback(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// forwardedForSomeoneElse reports whether a reverse proxy forwarded this
// request on a client's behalf. Caddy's reverse_proxy always sets
// X-Forwarded-For; a client cannot remove a header the proxy adds, so a
// proxied request can never pass for a local one.
func forwardedForSomeoneElse(r *http.Request) bool {
	return r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != ""
}

// checkOrigin validates WebSocket origins. Public origins in the allowlist are
// permitted. An unproxied loopback connection with no Origin header is allowed
// for local harnesses and tools; when Origin is present it must be allowlisted
// or a local origin paired with a local Host header (DP-594, DP-1302).
func (m *Manager) checkOrigin(r *http.Request) bool {
	// A proxied request arrives from loopback too, so loopback alone does not
	// mean local: behind Caddy every WebSocket did, and the origin allowlist
	// was never enforced in production (DP-1302). Only an unproxied loopback
	// peer may omit Origin (CI smoke tests, local harnesses).
	proxied := forwardedForSomeoneElse(r)
	origin := r.Header.Get("Origin")
	if origin == "" {
		if isLoopback(r.RemoteAddr) && !proxied {
			return true
		}
		slog.Warn("rejected WebSocket connection without Origin header", "remote_addr", r.RemoteAddr)
		return false
	}

	for _, allowed := range allowedWebSocketOrigins {
		if origin == allowed {
			return true
		}
	}

	// Allow a localhost/127.0.0.1/[::1] origin only when the site being
	// requested is also local: same-host local browser access or a local dev
	// server connecting to a local game port. A local Origin against a
	// non-local Host is rejected (VULN-007).
	if u, err := url.Parse(origin); err == nil {
		originHost := strings.ToLower(u.Hostname())
		if originHost == "localhost" || originHost == "127.0.0.1" || originHost == "::1" {
			if isLocalHostHeader(r.Host) {
				return true
			}
		}
	}

	slog.Warn("rejected WebSocket connection from unauthorized origin", "origin", origin) // #nosec G706
	return false
}

// isLocalHostHeader reports whether the request's Host names this machine:
// localhost, 127.0.0.1, or [::1] on any port.
func isLocalHostHeader(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// PlayerRenamed moves ephemeral account throttles after
// the admin editor commits the durable character rename.
func (m *Manager) PlayerRenamed(oldName, newName string) {
	if m == nil || strings.EqualFold(oldName, newName) {
		return
	}
	if m.accountBudget != nil {
		m.accountBudget.Rename(oldName, newName)
	}
}

// NewManager creates a new session manager.
func NewManager(world *game.World, database db.GameStore) *Manager {
	ce := combat.NewCombatEngine()
	ce.Start()

	// House-control uses the C get_name_by_id()/get_id_by_name() seam
	// (src/db.c:2313-2336, reading the persistent player index). When a
	// database is present the DB-backed pair resolves offline players;
	// the online-only world scan below is only the no-DB fallback.
	if hl, ok := database.(interface {
		HousePlayerLookups() (func(int64) (string, error), func(string) (int64, error))
	}); ok && database != nil {
		nameByID, idByName := hl.HousePlayerLookups()
		game.RegisterHousePlayerLookup(nameByID, idByName)
	} else {
		game.RegisterHousePlayerLookup(
			func(id int64) (string, error) {
				player := world.GetPlayerByID(int(id))
				if player == nil {
					return "", nil
				}
				return player.GetName(), nil
			},
			func(name string) (int64, error) {
				for _, player := range world.GetPlayers() {
					if strings.EqualFold(player.GetName(), name) {
						return int64(player.GetID()), nil
					}
				}
				return -1, nil
			},
		)
	}

	shopManager := game.NewShopManager()
	if existing, ok := world.GetShopManager().(*game.ShopManager); ok && existing != nil {
		shopManager = existing
	}
	m := &Manager{
		sessions:         make(map[string]*Session),
		world:            world,
		combatEngine:     ce,
		shopManager:      shopManager,
		shutdownRequests: make(chan ShutdownRequest, 1),
		loginLimiter:     auth.NewIPRateLimiter(),
		loginAttempts: auth.NewLoginAttemptTracker(auth.LoginAttemptConfig{
			Threshold: 10,
			Lockout:   15 * time.Minute,
		}),
		// L2-004: opt-in per-account budget across all source IPs; disabled
		// by default (the renewable per-account lockout was removed by
		// design in 2c3e269e4, and C has no account lockout).
		accountBudget:         auth.AccountBudgetFromEnvironment(),
		ipConnCount:           make(map[string]int),
		olcRegistry:           olc.NewRegistry(),
		nextEphemeralPlayerID: 1,
	}
	world.OccupiedZoneRooms = m.occupiedZoneRooms
	world.PlayerHasPlayingDescriptor = m.playerHasPlayingDescriptor
	world.PlayingDescriptorBodies = m.playingDescriptorBodies
	world.PlayerHasDescriptor = m.playerHasDescriptor
	// Guard against the typed-nil interface trap: a nil *db.DB stored in a
	// db.GameStore interface is itself non-nil. Normalize it to a real nil so
	// the no-database path below is taken instead of dereferencing nil. (DP-589)
	if concreteDB, ok := database.(*db.DB); ok && concreteDB == nil {
		database = nil
	}

	if database != nil {
		m.db = database
		m.hasDB = true
	}

	m.upgrader = websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		CheckOrigin:     m.checkOrigin,
	}

	world.IdleCloseDescriptor = m.closeIdleDescriptor
	// Wire MessageSink so that Player.SendMessage routes through Session.send
	world.MessageSink = func(playerName string, msg []byte) {
		s, switched := m.switchDescriptorByName(playerName)
		if !switched {
			var ok bool
			s, ok = m.GetSession(playerName)
			if !ok {
				return
			}
		}
		if s == nil {
			return
		}
		// C's do_switch detaches the original body's descriptor while the
		// rider is in an NPC (act.wizard.c:1200, ch->desc = NULL), so a
		// send_to_char addressed to the switched-away original drops at the
		// descriptor gate.
		if m.switchedAwayOriginal(s, playerName) {
			return
		}
		// Wrap in JSON event envelope for WebSocket clients
		wrapped, err := json.Marshal(ServerMessage{
			Type: MsgEvent,
			Data: EventData{
				Type: "text",
				Text: string(msg),
			},
		})
		if err != nil {
			slog.Error("MessageSink marshal error", "error", err)
			return
		}
		if s.stageHeartbeat(wrapped, string(msg), true) {
			return
		}
		s.notePlayerOutput()
		s.forwardSnoopOutput(string(msg))
		if switched {
			s.sendGuarded(wrapped)
			return
		}
		// Preserve main's ordinary queue path exactly outside active switching.
		if !s.offerSend(wrapped) {
			slog.Warn("MessageSink channel full — dropping message", "player", playerName)
		}
	}

	// Wire LiteralMessageSink so Player.SendLiteral routes bytes exactly as
	// C wrote them: sendLiteralText stages heartbeat output in order, keeps
	// prompt bookkeeping, forwards the raw bytes to snooping immortals
	// (forwardSnoopText's literal path), and drops safely on a closed or
	// full channel. A descriptor actively switched into another body
	// resolves to the controlling session first, like the ordinary sink;
	// ordinary message delivery above is unchanged.
	world.LiteralMessageSink = func(playerName string, msg []byte) {
		s, switched := m.switchDescriptorByName(playerName)
		if !switched {
			var ok bool
			s, ok = m.GetSession(playerName)
			if !ok {
				return
			}
		}
		if s == nil {
			return
		}
		// Same descriptor gate as MessageSink: the mob-switched original has
		// no descriptor (act.wizard.c:1200).
		if m.switchedAwayOriginal(s, playerName) {
			return
		}
		s.sendLiteralText(string(msg))
	}

	world.MobileMessageSink = func(body *game.MobInstance, msg []byte) {
		attached := m.combatSession(body)
		if attached != nil {
			attached.notePlayerOutput()
			attached.forwardSnoopOutput(string(msg))
			wrapped, err := json.Marshal(ServerMessage{Type: MsgEvent, Data: EventData{Type: "text", Text: string(msg)}})
			if err != nil {
				slog.Error("MobileMessageSink marshal error", "error", err)
				return
			}
			attached.sendGuarded(wrapped)
		}
	}
	world.MobileRawSink = func(body *game.MobInstance, msg []byte) {
		attached := m.combatSession(body)
		if attached != nil {
			attached.sendRawEvent(string(msg))
		}
	}
	// C's send_to_char to a switched mobile writes to the wizard's descriptor
	// (src/comm.c:2335-2339). sendLiteralText is the player's literal path:
	// the bytes go out untouched, as player output, so the prompt follows and
	// a snooper sees them.
	world.MobileLiteralSink = func(body *game.MobInstance, msg []byte) {
		attached := m.combatSession(body)
		if attached != nil {
			attached.sendLiteralText(string(msg))
		}
	}
	world.MobileDescriptorOwner = m.mobileDescriptorOwner
	// extract_char returns a switched rider to the original body when the
	// borrowed NPC is freed (src/handler.c:1158-1159).
	world.SwitchedMobReturn = m.returnSwitchedMob

	// C's do_simple_move calls look_at_room before follower recursion. Keep the
	// renderer in session while letting the game transaction own that ordering.
	world.MovementLook = func(player *game.Player) {
		s, ok := m.bodySessionByName(player.Name)
		if !ok || s == nil {
			return
		}
		if err := cmdMovementLook(s); err != nil {
			slog.Error("movement look failed", "player", player.Name, "error", err)
		}
	}

	// Structured copies of room renders, channel lines, and regen ticks for
	// GMCP clients. The observer only reads state; text delivery is untouched.
	world.OutOfBand = gmcpObserver{m: m}
	// The Mudlet world map is generated from the live world, so OLC edits
	// reach it within the cache's lifetime.
	m.mudletMap = mudletmap.NewCache(world, mudletMapTTL)

	// Wire CloseConnection so game-layer close requests route through the session
	world.CloseConn = func(playerName string) {
		m.UnregisterAndClose(playerName)
	}

	// Wire game-level callbacks
	// HasActiveCharacter allows game.ValidName to check against active sessions.
	game.HasActiveCharacter = func(name string) bool {
		m.mu.RLock()
		defer m.mu.RUnlock()
		for sessName := range m.sessions {
			if strings.EqualFold(sessName, name) {
				return true
			}
		}
		return false
	}

	// Load ban list and invalid name list at startup
	if err := game.LoadBanned(); err != nil {
		slog.Warn("Failed to load ban list", "error", err)
	}
	if err := game.ReadInvalidList(); err != nil {
		slog.Warn("Failed to load invalid name list", "error", err)
	}

	// Observe structured milestones without forwarding private mudlog text.
	world.Events.Subscribe(events.PlayerLeveledEvent{}.Type(), func(ctx context.Context, ev events.BusEvent) error {
		if ple, ok := ev.(events.PlayerLeveledEvent); ok {
			if sess, found := m.GetSession(ple.PlayerID); found && notificationVisible(sess) {
				m.notifications.Publish(notify.Event{ID: notify.Level, Player: ple.PlayerID, Level: ple.NewLevel})
			}
		}
		return nil
	})

	world.Events.Subscribe(events.PlayerDiedEvent{}.Type(), func(_ context.Context, ev events.BusEvent) error {
		if death, ok := ev.(events.PlayerDiedEvent); ok {
			if sess, found := m.GetSession(death.PlayerID); found && notificationVisible(sess) {
				m.notifications.Publish(notify.Event{ID: notify.Death, Player: death.PlayerID})
			}
		}
		return nil
	})

	// mudlog reaches in-game immortals through this manager (DP-1338).
	game.SetImmortalSessionProvider(m)
	return m
}

// allocateConnectionNumber mirrors C's last_desc counter. The value is
// assigned when the transport session is created, before character login.
func (m *Manager) allocateConnectionNumber() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextConnectionNumber++
	if m.nextConnectionNumber == 1000 {
		m.nextConnectionNumber = 1
	}
	return m.nextConnectionNumber
}

func (m *Manager) trackDescriptor(s *Session) {
	if m == nil || s == nil {
		return
	}
	m.descMu.Lock()
	if m.descriptors == nil {
		m.descriptors = make(map[*Session]struct{})
	}
	m.descriptors[s] = struct{}{}
	m.descMu.Unlock()
}

func (m *Manager) untrackDescriptor(s *Session) {
	if m == nil || s == nil {
		return
	}
	// descMu, not mu: close paths reach here while register() holds mu
	// (session takeover calls CloseSend under mu), and mu is not reentrant.
	m.descMu.Lock()
	delete(m.descriptors, s)
	m.descMu.Unlock()
}

// activeDescriptors returns all live descriptors (including pre-login
// connections not yet in m.sessions) plus any test sessions inserted directly
// into m.sessions.
func (m *Manager) activeDescriptors() []*Session {
	if m == nil {
		return nil
	}
	// Lock order: mu before descMu. descMu is never held while taking mu.
	m.mu.RLock()
	defer m.mu.RUnlock()
	m.descMu.Lock()
	seen := make(map[*Session]struct{}, len(m.descriptors)+len(m.sessions))
	out := make([]*Session, 0, len(m.descriptors)+len(m.sessions))
	for s := range m.descriptors {
		if s == nil {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	m.descMu.Unlock()
	for _, s := range m.sessions {
		if s == nil {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	sortSessionsDescriptorOrder(out)
	return out
}

// SetCombatBroadcastFunc sets the broadcast function for combat messages.
// Must be called after the manager is created and before combat starts.
func (m *Manager) SetCombatBroadcastFunc() {
	m.combatEngine.SetBroadcastFunc(func(roomVNum int, message string, exclude []combat.Combatant) {
		msg, err := json.Marshal(ServerMessage{
			Type: MsgEvent,
			Data: EventData{
				Type: "combat",
				Text: message,
			},
		})
		if err != nil {
			slog.Error("json.Marshal error", "error", err)
			return
		}
		for _, s := range m.combatAudience(roomVNum, exclude) {
			s.allowObservation(message)
			s.sendGuarded(msg)
		}
	})
}

// WireCombatCallbacks wires the game-layer character-state callbacks into the
// combat engine. Called once during initialization before SetCombatMessageFunc.
func (m *Manager) WireCombatCallbacks() {
	cb := m.world.WireCombatCallbacks()
	m.combatEngine.SetCallbacks(cb)
}

// loadCombatMessages is the boot-time combat-message corpus load. It is a var so
// a test can drive the failure path: C's load_messages() exits(1) when the file
// cannot be read (src/fight.c:133-137), so the port must stop startup rather
// than substitute invented text (R4).
var loadCombatMessages = combat.InitEmbeddedFightMessages

// SetCombatMessageFunc wires the golden-tested DamMessage() path into the live
// combat engine. It builds a combat.GameCallbacks struct with the game-layer
// broadcast/send implementations and wires it into the engine. A corpus load
// failure is returned so boot can stop, as C does.
func (m *Manager) SetCombatMessageFunc() error {
	wrap := func(text string) []byte {
		msg, err := json.Marshal(ServerMessage{
			Type: MsgEvent,
			Data: EventData{
				Type: "combat",
				Text: text,
			},
		})
		if err != nil {
			slog.Error("json.Marshal error in combat message", "error", err)
			return nil
		}
		return msg
	}
	// enqueueCombatMessage shares the player-output framing used by the world
	// MessageSink. Combat callbacks historically wrote directly to s.send; the
	// session queue keeps both sources in one C-style flush boundary.
	enqueueCombatMessage := func(s *Session, message string) {
		if s == nil {
			return
		}
		msg := wrap(message)
		if msg == nil {
			return
		}
		// Preserve the combat renderer's recipient-specific text. An
		// untagged emote can imitate a combat sentence (act.wizard.c:144).
		s.allowObservation(message)
		if s.stageHeartbeat(msg, "", true) {
			return
		}
		s.notePlayerOutput()
		if !s.offerSend(msg) {
			slog.Warn("dropping combat message: channel full", "player", s.playerName)
		}
	}

	broadcast := func(room int, message string, exclude []combat.Combatant) {
		for _, s := range m.combatAudience(room, exclude) {
			enqueueCombatMessage(s, message)
		}
	}
	// A character still inside Crash_load has a descriptor but no registered
	// session: C's skill_message writes ch->desc there too (the DEX arm's
	// TYPE_SUFFERING line, src/fight.c:1534-1535). Only the entry sinks the
	// replay installs reach it, so the live path is unchanged.
	sendToChar := func(body combat.Combatant, message string) {
		if s := m.combatSession(body); s != nil {
			enqueueCombatMessage(s, message)
		} else if p, ok := body.(*game.Player); ok {
			p.DeliverEntryText(message)
		}
	}
	sendRaw := func(body combat.Combatant, message string) {
		if s := m.combatSession(body); s != nil {
			s.allowObservation(message)
			s.sendRawEvent(message)
		} else if p, ok := body.(*game.Player); ok {
			p.DeliverEntryRaw(message)
		}
	}

	// Reuse the callbacks struct wired by WireCombatCallbacks so PR2 character
	// state hooks are preserved. If no struct exists yet, create one.
	cb := m.combatEngine.Callbacks
	if cb == nil {
		cb = &combat.GameCallbacks{}
	}
	cb.Broadcast = broadcast
	// BroadcastPerReceiver renders act() text per recipient so C's PERS()
	// masking applies: an actor the recipient cannot see is named "someone"
	// (src/comm.c act(); DP-1481 shape 3).
	cb.BroadcastPerReceiver = func(room int, render func(combat.Combatant) string, exclude []combat.Combatant) {
		for _, s := range m.combatAudience(room, exclude) {
			enqueueCombatMessage(s, render(s.combatBody()))
		}
	}
	cb.SendToChar = sendToChar
	cb.SendText = func(body combat.Combatant, message string) {
		if s := m.combatSession(body); s != nil {
			s.allowObservation(message)
			if err := s.SendMessage(message); err != nil {
				slog.Error("combat text delivery failed", "error", err)
			}
		}
	}
	cb.SendRaw = sendRaw
	if err := loadCombatMessages(cb); err != nil {
		// C cannot run without the corpus: load_messages() prints
		// "Error reading combat message file %s" and exit(1)
		// (src/fight.c:133-137). The port embeds the corpus, so this fires only
		// on corrupt embedded data, and it still stops startup rather than
		// falling back to invented skill text (R4).
		return fmt.Errorf("loading combat messages (src/fight.c:133-137 exits here): %w", err)
	}
	m.combatEngine.SetCallbacks(cb)

	m.combatEngine.MessageFunc = func(attacker, defender combat.Combatant, dam, attackType int) bool {
		combat.SendWeaponMessage(dam, attacker, defender, attackType)
		return true
	}
	return nil
}

// GetCombatEngine returns the combat engine for AI integration.
// GetShopManager returns the session manager's shop manager.
func (m *Manager) GetShopManager() *game.ShopManager {
	return m.shopManager
}

func (m *Manager) GetCombatEngine() *combat.CombatEngine {
	return m.combatEngine
}

// SetPulsePump installs the DP_CLOCK-only synchronous heartbeat driver.
func (m *Manager) SetPulsePump(pump func(int) error) {
	m.pulsePumpMu.Lock()
	defer m.pulsePumpMu.Unlock()
	m.pulsePump = pump
}

// ExtractPendingChars drains the world's C-style deferred extraction pass and
// routes each victim's descriptor the way extract_char_final does: a live
// descriptor (death, legal quit) returns to the menu; a NULL descriptor
// receives nothing. C NULLs the descriptor before extract on two paths —
// check_idling's idle disconnect (limits.c:442-444) and a linkdead
// close_socket (comm.c:2129) — and both must retire the session here instead.
// deleteCrashFile ports extract_char_final's Crash_delete_crashfile call
// (src/handler.c:1163; src/objsave.c:177-201) at the extraction site that
// already reproduces the adjacent save_char (:1162). C deletes the crash file
// only when its header holds RENT_CRASH, so a rent or cryo file survives for
// the next Crash_load to log, while a LOSTEQ quit — which skipped
// Crash_rentsave — leaves no file: that character's next entry is the no-file
// arm. Without this the stored code outlives the file C would have removed.
func (m *Manager) deleteCrashFile(p *game.Player) {
	if !m.hasDB || p == nil || p.ID <= 0 {
		return
	}
	if err := db.DeleteCrashObjectSave(m.db, p.GetName()); err != nil {
		slog.Error("crash-file delete failed", "player", p.GetName(), "error", err)
	}
}

func (m *Manager) ExtractPendingChars() {
	work := m.world.HasPendingExtractions()
	if !work {
		for _, p := range m.world.GetAllPlayers() {
			if p.IdleDisconnect {
				if attached, involved := m.switchDescriptor(p); involved && attached != nil {
					work = true
					break
				}
			}
		}
	}
	if !work {
		return
	}
	m.playerLifecycleMu.Lock()
	defer m.playerLifecycleMu.Unlock()
	// check_idling closes the acting descriptor before extraction, even if it
	// was switched (src/limits.c:442-444). Original bodies have no descriptor.
	for _, p := range m.world.GetAllPlayers() {
		if !p.IdleDisconnect {
			continue
		}
		if attached, involved := m.switchDescriptor(p); involved && attached != nil {
			m.handleTransportDisconnect(attached)
			attached.Close()
		}
	}
	m.drainPendingExtractionsLocked()
}

// drainPendingExtractions drains queued world characters and applies the
// session-side extraction transition. Room-wide purge calls this without the
// heartbeat's check_idling pass; both entry points serialize through
// playerLifecycleMu before calling the shared locked half.
func (m *Manager) drainPendingExtractions() {
	if !m.world.HasPendingExtractions() {
		return
	}
	m.playerLifecycleMu.Lock()
	defer m.playerLifecycleMu.Unlock()
	m.drainPendingExtractionsLocked()
}

// drainPendingExtractionsLocked requires playerLifecycleMu.
func (m *Manager) drainPendingExtractionsLocked() {
	extracted := m.world.ExtractPendingPlayers()
	for _, player := range extracted {
		// C returns a descriptor whose original or attached body is extracted
		// (src/handler.c:1107-1110,1158-1159), before the menu decision.
		m.mu.RLock()
		switched := make([]*Session, 0)
		original := false
		for _, s := range m.sessions {
			if s.activePCSwitch() && (s.switchedOriginal == player || s.switchedPlayer == player) {
				switched = append(switched, s)
				original = original || s.switchedOriginal == player
			}
		}
		m.mu.RUnlock()
		for _, s := range switched {
			_ = m.returnSwitch(s)
		}
		if original {
			player.IdleDisconnect = false
		}
		m.mu.RLock()
		var victim *Session
		for _, s := range m.sessions {
			if s.player == player {
				victim = s
				break
			}
		}
		m.mu.RUnlock()
		if victim == nil {
			continue
		}
		m.notifyLeftWorld(victim, player.GetName())
		if len(switched) > 0 && !original && !victim.hasTransport() {
			if !player.RentedOut {
				victim.savePlayer(player, "switched extraction", player.GetLoadRoom())
			}
			// C extracts this body too (handler.c:1161-1163), so the
			// crash-file decision applies on this path as well.
			m.deleteCrashFile(player)
			m.mu.Lock()
			victim.menuActive = true // no second close_socket save: C frees this body
			m.mu.Unlock()
			m.unregisterSession(victim, victim.playerName)
			continue
		}
		// extract_char saves the character (handler.c:1162). A renter was
		// saved with their objects when they quit or were idle-disconnected;
		// everyone else is saved as extraction left them (what they carried is
		// on the floor or in a corpse). Both carry the in-memory load room —
		// C's extract pass saves GET_LOADROOM, not the (now NOWHERE) position.
		if !player.RentedOut {
			victim.saveCharacter("extraction", player.GetLoadRoom())
		}
		// extract_char then deletes a crash file that still holds RENT_CRASH
		// (src/handler.c:1163; Crash_delete_crashfile, src/objsave.c:177-201).
		m.deleteCrashFile(player)
		if player.IdleDisconnect {
			victim.endObservation("forced rent")
			// limits.c:438-451: close_socket(ch->desc) ran and ch->desc is
			// NULL before extract_char (handler.c:1172-1175), so an
			// idle-disconnected player is force-rented and dropped — never
			// returned to the menu. Retire the session and close the
			// transport; C sends no room announcement on this path
			// (close_socket's only room act is "has lost $s link",
			// src/comm.c:2131).
			m.unregisterSession(victim, victim.playerName)
			// Unregister saved the rent objects. C then frees them with
			// Crash_extract_objs (src/objsave.c:947-955); detach from this
			// retired body rather than resolving its now-unregistered name.
			m.world.DiscardLoadedPlayerObjects(player)
			if !victim.idleTransportClosed.Load() {
				victim.Close()
			}
			continue
		}
		if !victim.hasTransport() {
			// The character was extracted by the tick-driven lifecycle
			// (World.CheckIdling's IDLE_DISCONNECT branch, limits.c:438-451)
			// after its transport died (DP-1323): the linkdead session stayed
			// registered only so the character could finish the C lifecycle
			// in the world. Extraction is that end — retire the session now,
			// or the sessions map leaks a stale entry for a character that no
			// longer exists. The world's extraction pass already saved the
			// character (char_mgmt.go extract pass); UnregisterSession runs
			// the normal cleanup (combat stop, snoop/edit release, channel
			// close) with no live transport left to race.
			m.unregisterSession(victim, victim.playerName)
			continue
		}
		victim.endObservation("logout")
		victim.showMainMenu()
	}
}

// PumpPulses advances the deterministic heartbeat without routing through the
// command interpreter. After the heartbeats return, every session that
// received player-bound output during the pump gets its prompt — C's
// process_output flushes every player every game-loop pass and each flush
// carries the prompt at its tail (comm.c:626-642, 1624-1640).
func (m *Manager) PumpPulses(n int) error {
	return m.PumpPulsesFrom(nil, n)
}

// PumpPulsesFrom is PumpPulses with the session whose control line drove the
// pump. The DP_CLOCK control is consumed inside process_input before the line
// enters C's input queue, so it does not clear has_prompt; pulse output is
// therefore flushed with the existing prompt's leading CRLF (comm.c:607,
// 1620-1643; tools/oracle-seam/dp-determinism.patch).
func (m *Manager) PumpPulsesFrom(_ *Session, n int) error {
	m.pulsePumpMu.RLock()
	pump := m.pulsePump
	m.pulsePumpMu.RUnlock()
	if pump == nil {
		return fmt.Errorf("pulse pump is not configured")
	}
	m.beginPumpHeartbeatOutput()
	if err := pump(n); err != nil {
		m.EndHeartbeatOutput()
		return err
	}
	// C's DP_CLOCK game_loop runs dp_command_phase(0) after while(dp_seam_take())
	// without setting wait=1 on executed commands (comm.c:489, 520-532, 669-701,
	// 737-740): pass 1 drains one ready command per descriptor inside the pump's
	// output flush + prompt, and each subsequent pass is its own output turn with
	// its own prompt.
	drained := m.drainInputPass(false)
	m.EndHeartbeatOutput()
	m.flushAsyncPrompts()
	if drained {
		for m.runPostPumpDrainTurn() {
		}
	}
	return nil
}

// flushAsyncPrompts emits the trailing prompt for sessions that received
// game output outside their own command path (pumped pulse output delivered
// to idle players).
func (m *Manager) flushAsyncPrompts() {
	m.mu.RLock()
	sessions := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.RUnlock()
	for _, s := range sessions {
		// A session running its own input line prompts itself when the line
		// is done; a prompt now would land in the middle of its output. A
		// linkdead session has nobody to prompt.
		if s.inputBusy.Load() || !s.hasTransport() || s.SendClosed() {
			continue
		}
		s.flushPendingAsync()
		if s.outputSincePrompt.Load() > 0 && !s.IsCharCreating() && !s.IsMenuActive() {
			s.SendPrompt()
		}
	}
}

// FlushAsyncPrompts is C's end-of-pass prompt sweep (comm.c:626-642): every
// descriptor that received output this pass gets its prompt, whatever caused
// the output. The live game loop calls it after each pulse; a session calls it
// after each input line for everyone else its command reached (DP-1307).
func (m *Manager) FlushAsyncPrompts() {
	m.flushAsyncPrompts()
}

// Stop halts the manager's background workers and waits for them to exit.
// Tests must register this with t.Cleanup after NewManager so combat rounds
// cannot outlive their manager and race later package-global callback wiring.
func (m *Manager) Stop() {
	m.combatEngine.Stop()
	// A stopped manager is no longer mudlog's session list.
	game.ClearImmortalSessionProvider(m)
}

// RequestShutdown hands an accepted do_shutdown option to the process
// lifecycle owner. A second request cannot replace the first C shutdown arm.
func (m *Manager) RequestShutdown(marker string) {
	select {
	case m.shutdownRequests <- ShutdownRequest{Marker: marker}:
	default:
		slog.Warn("shutdown request already pending")
	}
}

// ShutdownRequests returns the process-level shutdown request stream.
func (m *Manager) ShutdownRequests() <-chan ShutdownRequest {
	return m.shutdownRequests
}

// GetBanManager returns the ban manager for checking host bans.
func (m *Manager) GetBanManager() *game.BanManager {
	return m.world.Bans
}

// SetDeathFunc wires the game-layer death handler into the combat engine.
func (m *Manager) SetDeathFunc() {
	m.combatEngine.DeathFunc = func(victim, killer combat.Combatant, attackType int) {
		if m.observer != nil && !victim.IsNPC() {
			m.combatSession(victim).endObservation("death")
		}
		m.world.HandleDeath(victim, killer, attackType)

		// A dead player gets no look: C's raw_kill ends in extract_char
		// (src/fight.c:534-580), which sends the player to the menu. The
		// invented post-death look was silent only while DoLook's stars line
		// went through Act; it prints now that it uses send_to_char semantics.
		if !victim.IsNPC() {
			return
		}

		// HandleDeath already routed autoloot through the game's ordinary get
		// path. Mark the derived inventory and room views dirty for the session.
		if killer != nil && !killer.IsNPC() {
			if player, ok := killer.(*game.Player); ok && IsAutoLootEnabled(player) {
				if s := m.combatSession(killer); s != nil {
					s.markDirty(VarInventory, VarRoomItems)
				}
			}
		}
	}
}

// SetDamageFunc wires health dirty-tracking into the combat engine.
// When a player takes damage in combat, their HEALTH and MAX_HEALTH vars are
// marked dirty so the next flushDirtyVars call will push the update.
func (m *Manager) SetDamageFunc() {
	m.combatEngine.DamageFunc = func(victim combat.Combatant) {
		if s := m.combatSession(victim); s != nil && !victim.IsNPC() {
			s.markDirty(VarHealth, VarMaxHealth)
			s.flushDirtyVars()
			s.gmcpVitals()
			s.observeVitals("damage")
		}

		// Proactively find any player session fighting this victim to update their target display in real-time
		m.mu.RLock()
		sessions := make([]*Session, 0, len(m.sessions))
		for _, s := range m.sessions {
			if s.wantsStructuredData {
				sessions = append(sessions, s)
			}
		}
		m.mu.RUnlock()

		for _, s := range sessions {
			if target, fighting := m.combatEngine.GetCombatTarget(s.player); fighting && target == victim {
				s.markDirty(VarFighting)
				s.flushDirtyVars()
			}
		}
	}
}

// SetScriptFightFunc wires the fight trigger into the combat engine.
// After each combat round, if the mob has a fight script, it fires.
func (m *Manager) SetScriptFightFunc() {
	m.combatEngine.ScriptFightFunc = func(mob, target combat.Combatant, roomVNum int) {
		m.world.FireMobFightScript(mob, target, roomVNum)
	}
}

// SetMobSpecialFunc wires native MOB_SPEC procedures into the combat engine.
// C perform_violence() invokes an assigned mob special after the mob's
// ordinary attack loop; mobile_activity() deliberately skips fighters, so the
// combat seam is the only correct call path for combat-time specials.
func (m *Manager) SetMobSpecialFunc() {
	m.combatEngine.MobSpecialFunc = func(mob combat.Combatant) bool {
		instance, ok := mob.(*game.MobInstance)
		if !ok || instance == nil || !instance.HasFlag("spec") || instance.HasMobFlag(game.MobFlagExtract) {
			return false
		}
		spec := game.GetMobSpec(instance.GetVNum())
		if spec == nil {
			return false
		}
		return spec(m.world, nil, instance, "", "")
	}
}

// SetScriptDeathFunc wires the death trigger into the combat engine.
// When a mob dies, if it has a death script, it fires.
func (m *Manager) SetScriptDeathFunc() {
	m.combatEngine.ScriptDeathFunc = func(victim, killer combat.Combatant, roomVNum int) {
		m.world.FireMobDeathScript(victim, killer, roomVNum)
	}
}

// SetOnRoundEnd wires the combat engine's per-round-end callback. Player wait
// states used to be decremented here (once per combat round), but the faithful
// command-drain port (DP-1201) moved that decrement to the heartbeat's per-pulse
// OnDrainInput (Manager.DrainInputQueues), matching comm.c:603 where wait
// decrements once per loop pass, not once per combat round. The seam is kept so
// CombatEngine.PerformRound's OnRoundEnd dispatch is unchanged, and to host any
// future round-granular work. The mob wait-state decrement
// (combat/engine.go:429-433) is separate and still runs.
func (m *Manager) SetOnRoundEnd() {
	m.combatEngine.OnRoundEnd = m.observeRound
}

// SetCommandExecFunc wires the session layer's command dispatch into the game
// world so that doOrder can execute commands on charmed followers.
func (m *Manager) SetCommandExecFunc() {
	m.world.CommandExecFunc = func(ch *game.Player, command string) bool {
		sess, ok := m.bodySessionByName(ch.GetName())
		if !ok || sess == nil {
			return false
		}
		defer markMUDcastCommanded(sess.player)()
		if err := ExecuteCommand(sess, command, nil); err != nil {
			slog.Error("order command failed", "player", ch.GetName(), "command", command, "error", err)
			return false
		}
		return true
	}
	m.world.CharacterCommandExecFunc = func(body combat.Combatant, command string) game.CharacterCommandResult {
		sess := m.combatSession(body)
		return m.executeCharacterCommand(body, sess, command)
	}
	m.world.CharacterCommandDirectExecFunc = func(body combat.Combatant, command, argument string, subcmd int) game.CharacterCommandResult {
		sess := m.combatSession(body)
		return m.executeCharacterCommandDirect(body, sess, command, argument, subcmd)
	}
}

// shouldCrownFirstPlayer reports whether the character currently being created
// should be crowned God (init_char first-player block, db.c:3016). Two paths:
//
//  1. Harness path: DP_FRESH_MUD is set → treat the MUD as fresh and crown the
//     FIRST character created this process, gated by the in-process godCrowned
//     latch (exactly one crown per boot). The harness runs Go with a dead DB, so
//     CountPlayers can't be used there; the env + latch stand in for "no players
//     yet."
//
//  2. Production path: DP_FRESH_MUD unset → crown iff the persisted player
//     store is empty (CountPlayers == 0). Only the very first player ever is
//     crowned; subsequent ones see a non-empty store and are ordinary mortals.
//
// DP_FRESH_MUD is a Go-side test control over initial store state (the
// DP_SEED/DP_CLOCK category — an external input), NOT a gameplay-output
// injection; the harness sets it ONLY for God-fixture scenarios so existing
// scenarios (combat-death, backstab-opener) still get ordinary mortals.
func (m *Manager) shouldCrownFirstPlayer() bool {
	if os.Getenv("DP_FRESH_MUD") != "" {
		// Harness path: crown exactly one, then the latch sticks.
		return !m.godCrowned.Swap(true)
	}
	// Production path: persisted store must be empty. No DB → can't be fresh
	// (there's nothing to be "first" against); behave as a normal mortal MUD.
	if !m.hasDB {
		return false
	}
	count, err := m.db.CountPlayers()
	if err != nil {
		slog.Warn("CountPlayers failed during char-creation God check; treating as non-fresh", "error", err)
		return false
	}
	return count == 0
}

// queuedInput is a single buffered command awaiting the per-pulse drain
// (DP-1201; port of comm.c:603 game_loop input queue).
type queuedInput struct {
	cmd     string
	args    []string
	rawArgs string
	aliased bool
	// held marks a line taken at the password prompt while the name step's
	// wait held it: rawArgs is the whole line, not yet split or routed.
	held bool
	// commanded marks the rest of an alias that a forced or ordered command
	// expanded, so it stays unauthored when the drain runs it (MUDcast).
	commanded bool
}

// maxQueuedInput is Zach's DP-1400 security divergence. C's complete-line
// queue is unbounded; this is not a translation of MAX_RAW_INPUT_LENGTH.
const maxQueuedInput = 128

// enqueueInput pre-seeds the queue in tests, with the same admission bound.
// Class (d) test seam, kept on purpose: the input-queue cap tests (vuln-042) observe through it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func (s *Session) enqueueInput(cmd string, args []string) {
	s.inputMu.Lock()
	if s.inputOverflow {
		s.inputMu.Unlock()
		return
	}
	accepted := s.reserveQueuedInputLocked(1)
	if accepted {
		s.inputQueue = append(s.inputQueue, queuedInput{cmd: cmd, args: args})
	}
	s.inputMu.Unlock()
	if !accepted {
		s.Close()
	}
}

// queueLen returns the current drain-queue depth (test helper).
// Class (d) test seam, kept on purpose: the input-queue cap tests (vuln-042) observe through it; deadcode -test with
// cmd/tools roots does not count this package's own tests, so it is falsely
// listed; do not delete without moving that coverage first.
func (s *Session) queueLen() int {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	return len(s.inputQueue)
}

// tryExecuteNow is the single player-input funnel gate (called from
// handleCommand in session_login.go). It mirrors comm.c:603: a command issued
// while wait>0 is NOT rejected — it stays queued and drains later, with no
// message. It returns true when the command was queued or overflow closed the transport (caller returns nil,
// emitting nothing — the C delay), and false when the command should execute
// immediately (the wait==0 fast path).
//
// The wait>0 / queue-empty check and the append are one atomic critical section
// under inputMu. This preserves strict FIFO order: once the queue is non-empty,
// every new command appends to the tail, so a freshly-typed command can never
// jump ahead of a still-draining queue (e.g. if [A,B] are queued from a wait,
// A drains without setting a new wait, then a freshly-typed C arrives while
// wait==0 — C must still go behind B). The fast path is taken only when BOTH
// wait==0 AND the queue is empty.
func (s *Session) tryExecuteNow(cmd string, args []string, rawArgText ...string) bool {
	// The descriptor body is published under manager.mu during switch/return.
	// Keep the manager -> inputMu order used by DrainInputQueues so wait lookup
	// and queue admission see one descriptor body without racing a lifecycle
	// transition.
	managerLocked := s.manager != nil
	if managerLocked {
		s.manager.mu.RLock()
	}
	body := s.commandBodyLocked()
	s.inputMu.Lock()
	if s.inputOverflow {
		s.inputMu.Unlock()
		if managerLocked {
			s.manager.mu.RUnlock()
		}
		return true
	}
	waitState := 0
	if waiter, ok := body.(interface{ GetWaitState() int }); ok {
		waitState = waiter.GetWaitState()
	}
	if waitState > 0 || len(s.inputQueue) > 0 {
		rawArgs := ""
		if len(rawArgText) > 0 {
			rawArgs = rawArgText[0]
		}
		accepted := s.reserveQueuedInputLocked(1)
		if accepted {
			s.inputQueue = append(s.inputQueue, queuedInput{cmd: cmd, args: args, rawArgs: rawArgs})
			// The line stays on d->input: comm.c:613 clears has_prompt only
			// when a line is taken, so the prompt pass writes nothing for it
			// (comm.c:646-648). TerminalLine reads this to skip its prompt.
			s.lineHeld.Store(true)
		}
		s.inputMu.Unlock()
		if managerLocked {
			s.manager.mu.RUnlock()
		}
		if !accepted {
			s.Close()
		}
		return true
	}
	s.inputMu.Unlock()
	if managerLocked {
		s.manager.mu.RUnlock()
	}
	return false
}

// playingLineWouldHold reports whether a line typed now would be held on
// d->input by comm.c:597 (the character is waiting, or earlier lines are
// still queued). It is a read-only twin of tryExecuteNow's gate, used before
// the line is read so TerminalLine can leave has_prompt alone (comm.c:613).
func (s *Session) playingLineWouldHold() bool {
	if s.player == nil {
		return false
	}
	managerLocked := s.manager != nil
	if managerLocked {
		s.manager.mu.RLock()
		defer s.manager.mu.RUnlock()
	}
	body := s.commandBodyLocked()
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	if s.inputOverflow {
		return true
	}
	waitState := 0
	if waiter, ok := body.(interface{ GetWaitState() int }); ok {
		waitState = waiter.GetWaitState()
	}
	return waitState > 0 || len(s.inputQueue) > 0
}

// queueNonPlayingLine applies C's src/comm.c:597 wait/queue gate to
// non-playing descriptor states (CON_MENU, char creation with a loaded
// character, pager, and string/OLC editors). When the descriptor's character
// (or switched body) still has wait > 0 or queued input, the raw line is held
// on s.inputQueue and drained one line per pulse in DrainInputQueues instead
// of running immediately. Enforces maxQueuedInput (DP-1400).
func (s *Session) queueNonPlayingLine(rawLine string) bool {
	managerLocked := s.manager != nil
	if managerLocked {
		s.manager.mu.RLock()
	}
	body := s.commandBodyLocked()
	s.inputMu.Lock()
	if s.inputOverflow {
		s.inputMu.Unlock()
		if managerLocked {
			s.manager.mu.RUnlock()
		}
		return true
	}
	waitState := 0
	if waiter, ok := body.(interface{ GetWaitState() int }); ok {
		waitState = waiter.GetWaitState()
	}
	if waitState > 0 || len(s.inputQueue) > 0 {
		accepted := s.reserveQueuedInputLocked(1)
		if accepted {
			s.inputQueue = append(s.inputQueue, queuedInput{rawArgs: rawLine, held: true})
		}
		s.inputMu.Unlock()
		if managerLocked {
			s.manager.mu.RUnlock()
		}
		if !accepted {
			s.Close()
		}
		return true
	}
	s.inputMu.Unlock()
	if managerLocked {
		s.manager.mu.RUnlock()
	}
	return false
}

// holdEntryLine queues a line for a session still at the password prompt, as
// C leaves it on d->input while the loaded character's wait holds
// (src/interpreter.c:1766; the gate is comm.c:597). Only a session without a
// player is held: once the password is read, tryExecuteNow keeps later lines
// behind the queue. It reports whether the line was queued, or overflow
// closed the transport.
func (s *Session) holdEntryLine(rawLine string) bool {
	// Same manager -> inputMu order as tryExecuteNow and DrainInputQueues.
	managerLocked := s.manager != nil
	if managerLocked {
		s.manager.mu.RLock()
	}
	atPassword := s.player == nil
	s.inputMu.Lock()
	if !atPassword || (s.entryWait.Load() <= 0 && len(s.inputQueue) == 0) {
		s.inputMu.Unlock()
		if managerLocked {
			s.manager.mu.RUnlock()
		}
		return false
	}
	if s.inputOverflow {
		s.inputMu.Unlock()
		if managerLocked {
			s.manager.mu.RUnlock()
		}
		return true
	}
	accepted := s.reserveQueuedInputLocked(1)
	if accepted {
		s.inputQueue = append(s.inputQueue, queuedInput{rawArgs: rawLine, held: true})
	}
	s.inputMu.Unlock()
	if managerLocked {
		s.manager.mu.RUnlock()
	}
	if !accepted {
		s.Close()
	}
	return true
}

// decrementEntryWait is a pulsing pass's --(d->character->wait)
// (src/comm.c:597) for the wait the name step set. An idle pass leaves it
// alone, as the oracle's does under the frozen clock.
func (s *Session) decrementEntryWait() {
	for {
		wait := s.entryWait.Load()
		if wait <= 0 || s.entryWait.CompareAndSwap(wait, wait-1) {
			return
		}
	}
}

// drainEntryWait is the drain's step for a session without a player: a pulsing
// pass decrements the wait the name step set, and a ready session gives up the
// line held at its password prompt.
func (s *Session) drainEntryWait(decrement bool) (queuedInput, bool) {
	if decrement {
		s.decrementEntryWait()
	}
	if s.entryWait.Load() > 0 {
		return queuedInput{}, false
	}
	return s.dequeueHeldInput()
}

// dequeueHeldInput pops the queue's head for a session without a player, and
// only if it is a line held at the password prompt. Any other entry there
// belongs to a session whose player is gone and stays queued.
func (s *Session) dequeueHeldInput() (queuedInput, bool) {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	if len(s.inputQueue) == 0 || !s.inputQueue[0].held {
		return queuedInput{}, false
	}
	head := s.inputQueue[0]
	s.inputQueue[0] = queuedInput{}
	s.inputQueue = s.inputQueue[1:]
	if len(s.inputQueue) == 0 {
		s.inputQueue = nil
	}
	return head, true
}

// routeHeldEntryLine hands a line held at the password prompt to the nanny or
// the menu, if the session is still in their hands once the password is read.
// It reports whether one of them took it; otherwise the session is playing and
// the line is an ordinary command (src/comm.c:621-628).
func (s *Session) routeHeldEntryLine(rawLine string) bool {
	switch {
	case s.IsMenuActive():
		s.terminalError(s.handleMenuInput(entryChoiceData(rawLine)))
		return true
	case s.IsCharCreating():
		s.terminalError(s.handleCharInput(entryChoiceData(rawLine)))
		return true
	}
	return false
}

// entryChoiceData is the message terminalCharInput builds for a nanny line.
func entryChoiceData(choice string) json.RawMessage {
	data, err := json.Marshal(map[string]any{"choice": choice})
	if err != nil {
		return nil
	}
	return data
}

// reserveQueuedInputLocked checks every queue insertion under inputMu. An
// overflow discards retained commands and latches admission closed, preventing
// a concurrent pump or heartbeat from executing more input before teardown.
func (s *Session) reserveQueuedInputLocked(count int) bool {
	if count > maxQueuedInput-len(s.inputQueue) {
		s.inputOverflow = true
		s.inputQueue = nil
		return false
	}
	return true
}

// prependAliasedInputs places the complete remaining alias expansion ahead of
// pending input. Admission is atomic for the whole expansion; overflow closes
// outside inputMu, preserving transport/lifecycle lock order.
func (s *Session) prependAliasedInputs(commands []string) {
	if len(commands) == 0 {
		return
	}
	s.inputMu.Lock()
	if s.inputOverflow {
		s.inputMu.Unlock()
		return
	}
	if !s.reserveQueuedInputLocked(len(commands)) {
		s.inputMu.Unlock()
		s.Close()
		return
	}
	inputs := make([]queuedInput, 0, len(commands)+len(s.inputQueue))
	commanded := isMUDcastCommanded(s.player)
	for _, command := range commands {
		cmd, args := splitCommandInput(command)
		// The queued line keeps its typed spacing (PF-193).
		inputs = append(inputs, queuedInput{cmd: cmd, args: args, rawArgs: CommandArgumentText(command), aliased: true, commanded: commanded})
	}
	inputs = append(inputs, s.inputQueue...)
	s.inputQueue = inputs
	s.inputMu.Unlock()
}

// dequeueInput pops the head of the drain queue. Returns ok=false when empty.
func (s *Session) dequeueInput() (queuedInput, bool) {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	if len(s.inputQueue) == 0 {
		return queuedInput{}, false
	}
	head := s.inputQueue[0]
	s.inputQueue[0] = queuedInput{}
	s.inputQueue = s.inputQueue[1:]
	if len(s.inputQueue) == 0 {
		s.inputQueue = nil
	}
	return head, true
}

// DrainInputQueues is the heartbeat's per-pulse command-drain step (wired as
// OnDrainInput, dispatched at the TOP of heartbeat before OnPerformViolence —
// comm.c drains commands before perform_violence within a pass). Per session it:
//  1. decrements the player's wait by one pulse (comm.c:603 `--wait`); and
//  2. if wait<=0 and the queue is non-empty, dequeues exactly one command
//     (the drain is an `if`, not a `while` — one command per pulse).
//
// ExecuteCommand is deferred to a lock-free pass. Go's RWMutex is not
// reentrant, and command handlers reach GetSession/broadcasts that re-acquire
// m.mu — so mirroring the DamageFunc pattern (manager.go SetDamageFunc), we
// collect the drainable (session, cmd, args) tuples under m.mu.RLock, release
// the lock, then ExecuteCommand each outside it. Player and mob wait accessors
// touch only body state and never reacquire m.mu.
func (m *Manager) DrainInputQueues() {
	m.drainInputPass(true)
}

func (m *Manager) runPostPumpDrainTurn() bool {
	m.BeginHeartbeatOutput()
	drained := m.drainInputPass(false)
	m.EndHeartbeatOutput()
	if drained {
		m.flushAsyncPrompts()
	}
	return drained
}

func (m *Manager) drainInputPass(decrement bool) bool {
	type drainJob struct {
		s         *Session
		cmd       string
		args      []string
		rawArgs   string
		aliased   bool
		held      bool
		commanded bool
	}

	m.mu.RLock()
	jobs := make([]drainJob, 0)
	// A session at the password prompt carries the wait the name step set on
	// its loaded character (src/interpreter.c:1766): a pulsing pass
	// decrements it, and a ready session gives up the line held there.
	takeHeld := func(s *Session) {
		if input, ok := s.drainEntryWait(decrement); ok {
			jobs = append(jobs, drainJob{s: s, rawArgs: input.rawArgs, held: true})
		}
	}
	drainSession := func(s *Session) {
		if s.player == nil {
			takeHeld(s)
			return
		}
		if attached, involved := m.switchDescriptorLocked(s.player); involved && attached != s {
			return
		}
		// C decrements d->character->wait, which is the switched body when this
		// descriptor controls a mobile or borrowed player.
		body := s.commandBodyLocked()
		waiter, ok := body.(interface {
			GetWaitState() int
			DecrementWaitState()
		})
		if !ok {
			return
		}
		if decrement {
			// Fact 2: wait decrements once per pulse.
			waiter.DecrementWaitState()
		}
		// Fact 3: one command drains per pass (if, not while).
		if waiter.GetWaitState() <= 0 {
			if input, ok := s.dequeueInput(); ok {
				// Lines held at the password prompt or in non-playing states
				// keep held=true so their raw line routes to the active handler.
				jobs = append(jobs, drainJob{s: s, cmd: input.cmd, args: input.args, rawArgs: input.rawArgs, aliased: input.aliased, held: input.held, commanded: input.commanded})
			}
		}
	}
	for _, s := range m.sessionsInDescriptorOrderLocked() {
		drainSession(s)
	}
	// C's loop walks descriptor_list, every connection (src/comm.c:577). A
	// connection is in m.sessions only once it enters the game; until then it
	// is only in m.descriptors: at the name or password prompt, and between
	// the password and the menu choice. Lock order is mu before descMu, as in
	// activeDescriptors.
	m.descMu.Lock()
	entries := make([]*Session, 0, len(m.descriptors))
	for s := range m.descriptors {
		if s == nil || m.sessions[s.playerName] == s {
			continue
		}
		entries = append(entries, s)
	}
	m.descMu.Unlock()
	for _, s := range entries {
		drainSession(s)
	}
	m.mu.RUnlock()

	for _, job := range jobs {
		// Taking the queued line clears has_prompt (comm.c:613); a line from
		// an alias expansion sets it again (comm.c:621-623).
		if job.aliased {
			job.s.MarkAliasedInput()
		} else {
			job.s.ClearPromptShown()
		}
		// comm.c:600-601: the dequeue from d->input is the idle-reset point,
		// so a command deferred here resets and void-returns at execution,
		// same as the immediate path through handleCommand.
		if job.s.player != nil {
			job.s.resetIdleOnCommand()
		}
		if job.held {
			// Mirror src/comm.c:614-628 dispatch order: descriptor editors
			// (d->str / OLC), pager (d->showstr_count), nanny (menu / char
			// creation), then command_interpreter.
			if job.s.routeDescriptorLine("", nil, job.rawArgs) {
				if !job.s.SendClosed() {
					job.s.SendPrompt()
				}
				continue
			}
			if job.s.IsPaging() {
				job.s.navigatePager(job.rawArgs)
				if !job.s.SendClosed() {
					job.s.SendPrompt()
				}
				continue
			}
			if job.s.routeHeldEntryLine(job.rawArgs) || job.s.player == nil {
				// Still with the nanny or the menu, or the session left the
				// password prompt without entering the game.
				continue
			}
			// The password or menu choice put the session in the game, so the
			// line goes to the command interpreter (src/comm.c:628).
			job.cmd, job.args = SplitCommandInput(strings.TrimSpace(job.rawArgs))
		} else {
			// A command queued while playing may drain after the session
			// entered a descriptor editor, pager, or post-death CON_MENU
			// (src/comm.c:614-627).
			if job.s.routeDescriptorLine(job.cmd, job.args, job.rawArgs) {
				continue
			}
			if job.s.IsPaging() {
				job.s.navigatePager(commandInputLine(job.cmd, job.args))
				if !job.s.SendClosed() {
					job.s.SendPrompt()
				}
				continue
			}
			if job.s.routeHeldEntryLine(commandInputLine(job.cmd, job.args)) {
				continue
			}
		}
		release := func() {}
		if job.commanded {
			release = markMUDcastCommanded(job.s.player)
		}
		if err := executeCommandRaw(job.s, job.cmd, job.args, !job.aliased, job.rawArgs); err != nil {
			slog.Error("drained command failed",
				"player", job.s.playerName, "command", job.cmd, "error", err)
		}
		release()
	}
	return len(jobs) > 0
}

// SetFleeHooks wires wimpy auto-flee into the combat engine (DP-389).
// Must be called after WireCombatCallbacks() so the GameCallbacks struct exists.
func (m *Manager) SetFleeHooks() {
	cb := m.combatEngine.Callbacks
	if cb == nil {
		cb = &combat.GameCallbacks{}
		m.combatEngine.SetCallbacks(cb)
	}
	cb.DoFlee = func(body combat.Combatant) {
		if mob, ok := body.(*game.MobInstance); ok {
			// C's damage() calls do_flee(victim) directly for a low-HP
			// MOB_WIMPY (src/fight.c:1599). That ACMD skips
			// command_interpreter's preamble, so the direct NPC lane is the
			// faithful call. This hook used to drop mobs, which meant a wimpy
			// mob never fled and do_flee's six direction draws
			// (src/act.offensive.c:392-393) never happened — the RNG stream
			// drift behind the werewolf diagnostic's claw-damage report
			// (R1/R3/R5e).
			m.world.NPCCommandDirect(mob, "flee", "")
			return
		}
		s := m.combatSession(body)
		if s == nil {
			return
		}
		s.observeAction("automatic", "server", "flee")
		if err := cmdFlee(s); err != nil {
			slog.Error("DoFlee failed", "player", body.GetName(), "error", err)
		}
	}
	cb.DoRetreat = func(body combat.Combatant) {
		if body.IsNPC() {
			// Unreachable in C: the retreat arm is gated on
			// GET_SKILL(victim, SKILL_RETREAT/ESCAPE), and a mobile's skills
			// live in the shared dummy_mob record, whose entries are all zero
			// (src/utils.h:343; src/fight.c:1606-1618). A mobile therefore
			// always takes do_flee above.
			return
		}
		s := m.combatSession(body)
		if s == nil {
			return
		}
		if err := cmdRetreat(s); err != nil {
			slog.Error("DoRetreat failed", "player", body.GetName(), "error", err)
		}
	}
}

// HandleWebSocket upgrades HTTP to WebSocket and manages the session.
func (m *Manager) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := m.upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("WebSocket upgrade failed", "error", err)
		return
	}

	ip := auth.GetIPFromRequest(r)

	// Ban check: BanAll → reject before creating a session (DP-418).
	// C's accept-time check is isbanned() over d->host and the two wildcard
	// strings derived from it (src/comm.c:1567-1569). This transport has no
	// reverse-DNS worker, so d->host is always the zero-padded quad (see
	// identification in pkg/telnet for the resolving transport).
	mudHost := CConnectionHost(ip)
	ipBanLevel := AcceptBanLevel(m.GetBanManager(), mudHost, false)
	if ipBanLevel == game.BanAll {
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "your site has been banned"))
		_ = conn.Close()
		// comm.c:1573-1574. The transport keeps its own close frame — a
		// Go-only transport with no C bytes — and logs C's producer with the
		// host d->host would hold.
		game.MudLog(fmt.Sprintf("Connection attempt denied from [%s]", mudHost), game.MudlogComplete, game.LVL_GOD, true)
		return
	}

	// Per-IP and process-wide connection limits (C5). The total cap is checked
	// first: source rotation keeps every per-IP bucket under its limit, so the
	// per-IP count alone cannot bound a flood.
	m.ipConnMu.Lock()
	if m.totalConnCount >= int(webSocketMaxTotalConns.Load()) {
		atCapacity := m.totalConnCount
		m.ipConnMu.Unlock()
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "server is at capacity"))
		_ = conn.Close()
		slog.Warn("WebSocket connection rejected: server at capacity", "ip", ip, "connections", atCapacity, "limit", webSocketMaxTotalConns.Load())
		return
	}
	if m.ipConnCount[ip] >= int(webSocketMaxConnsPerIP.Load()) {
		m.ipConnMu.Unlock()
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "too many connections from your IP"))
		_ = conn.Close()
		return
	}
	m.ipConnCount[ip]++
	m.totalConnCount++
	m.ipConnMu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	session := &Session{
		banLevel:            ipBanLevel, // BanNew/BanSelect enforced at entry
		banHosts:            []string{mudHost},
		mudHost:             mudHost,
		conn:                conn,
		request:             r, // Store the HTTP request for IP extraction
		manager:             m,
		send:                make(chan []byte, 256),
		limiter:             rate.NewLimiter(rate.Limit(10), 10),
		subscribedVars:      make(map[string]bool),
		dirtyVars:           make(map[string]bool),
		connectedAt:         time.Now(),
		wantsStructuredData: true,
		proxied:             forwardedForSomeoneElse(r),
		sessionCtx:          ctx,
		cancelFunc:          cancel,
		transportDone:       make(chan struct{}),
		writerDone:          make(chan struct{}),
		connectionNumber:    m.allocateConnectionNumber(),
	}

	// Start goroutines for reading and writing
	m.trackDescriptor(session)
	go session.writePump()
	go session.readPump()
}

// Register adds a session for a player.
// If the player is already online, the existing session is forcibly closed
// ("link-dead" takeover, matching original C MUD behavior) and replaced
// with the new session. This prevents players from being locked out when
// their previous connection drops uncleanly and the 60s read-deadline hasn't
// fired yet.
// Register associates a player name with a session. It is safe to call
// concurrently — m.mu serialises session-map mutations.
//
// LOCK ORDERING: Register must NEVER call methods that acquire w.mu while
// holding m.mu. This caused a deadlock (LRN-20260519-001): RemovePlayer
// acquires w.mu, so it must be called AFTER releasing m.mu. Rule:
//
//	m.mu  →  w.mu  = FORBIDDEN (causes deadlock)
//	w.mu  →  m.mu  = OK (never happens in practice)
//
// If you need both locks, always acquire w.mu first.
func (m *Manager) Register(playerName string, s *Session) error {
	m.playerLifecycleMu.Lock()
	defer m.playerLifecycleMu.Unlock()
	return m.register(playerName, s)
}

// register requires playerLifecycleMu, but never nests manager/world locks.
func (m *Manager) register(playerName string, s *Session) error {
	// RemovePlayer (called below for takeover) acquires w.mu. To avoid the
	// m.mu → w.mu lock ordering that caused a deadlock during char creation,
	// we record whether removal is needed under m.mu, release m.mu, then call
	// RemovePlayer separately so the two locks are never held simultaneously.
	var needsWorldRemove bool
	var oldBody *game.Player

	m.mu.Lock()
	if oldSess, exists := m.sessions[playerName]; exists {
		if oldSess == s {
			m.mu.Unlock()
			return nil
		}

		// Notify the old session that it's being taken over, then close it.
		// sendOnce ensures the send channel is closed exactly once, which
		// causes writePump to exit. Closing the conn causes readPump to exit,
		// which calls Unregister — but we've already replaced the session map
		// entry, so the stale Unregister is harmless.
		if !oldSess.stageHeartbeat([]byte("\r\nYour connection has been taken over by a new login.\r\n"), "", false) {
			oldSess.sendMu.RLock()
			if !oldSess.sendClosed {
				select {
				case oldSess.send <- []byte("\r\nYour connection has been taken over by a new login.\r\n"):
				default:
					// send buffer full; skip notification rather than block
				}
			}
			oldSess.sendMu.RUnlock()
		}
		oldSess.CloseSend()

		oldBody = oldSess.player
		if oldSess.switchedOriginal != nil {
			oldBody = oldSess.switchedOriginal
		}
		needsWorldRemove = oldBody != nil
		slog.Info("session takeover", "player", playerName)
	}

	m.sessions[playerName] = s
	s.playerName = playerName
	m.mu.Unlock()

	// Remove the old player from the world AFTER releasing m.mu.
	// This call acquires w.mu independently; no nested locking with m.mu.
	// The caller (completeCharCreation / handleLogin) will call AddPlayer
	// after Register returns, so the window where the player is absent from
	// the world is intentional and bounded.
	if needsWorldRemove {
		m.world.RemovePlayerBody(oldBody)
	}

	return nil
}

// enterWorld keeps descriptor registration and body admission in one lifecycle
// operation. Otherwise a transport can retire the descriptor before AddPlayer.
func (m *Manager) enterWorld(name string, s *Session) error {
	m.playerLifecycleMu.Lock()
	defer m.playerLifecycleMu.Unlock()
	if err := m.register(name, s); err != nil {
		return err
	}
	if err := m.world.AddPlayer(s.player); err != nil {
		m.unregister(name)
		return err
	}
	s.beginObservation("login")
	if s.authenticated && !s.notificationInWorld.Swap(true) && notificationVisible(s) {
		m.notifications.Publish(notify.Event{ID: notify.Login, Player: name})
	}
	return nil
}

// Unregister removes a session and saves the player to DB.
// cleanupSession performs all teardown for a session. Idempotent — safe to call
// multiple times for the same session. Both Unregister and UnregisterAndClose
// delegate here to guarantee consistent cleanup ordering.
func (m *Manager) cleanupSession(s *Session, playerName string, retainWorldBody bool) {
	if rec := m.beginCleanup(s, playerName); rec != nil {
		m.saveDeparting(rec, playerName)
	}
	m.finishCleanup(s, retainWorldBody)
}

// beginCleanup is the half of cleanupSession before the save. It returns the
// record to write, or nil when this session has nothing to save. Like the rest
// of the teardown it requires playerLifecycleMu.
func (m *Manager) beginCleanup(s *Session, playerName string) *db.PlayerRecord {
	s.endObservation("logout")
	m.untrackDescriptor(s)
	if s.activePCSwitch() {
		m.detachPCSwitch(s, false)
	}
	// C close_socket clears CON_TEDIT through cleanup_olc before it handles the
	// character's departure. Preserve the editor's in-memory cache (without a
	// disk commit) and emit the shared OLC room transition first.
	s.cancelTextEdit()
	s.cancelRoomEdit()

	// 1. Stop combat
	m.combatEngine.StopCombat(s.player)

	// 2. No room announcement here. C sends "has left the game." only from
	// do_quit (src/act.other.c:134), which execQuit delivers through Act;
	// close_socket's only room-facing act is "has lost $s link"
	// (src/comm.c:2131), delivered on the idle/purge paths. Generic
	// disconnect cleanup must stay silent.

	m.notifyLeftWorld(s, playerName)

	// 3. Clean snoop references
	m.snoopMu.Lock()
	if s.snoopBy != nil {
		s.snoopBy.snooping = nil
	}
	if s.snooping != nil {
		s.snooping.snoopBy = nil
	}
	s.snoopBy = nil
	s.snooping = nil
	m.snoopMu.Unlock()

	// 3b. M-16: Auto-return from switched body on disconnect
	if s.isSwitched {
		if s.switchedPlayer != nil {
			s.switchedPlayer.SetSwitchedOriginal(nil)
		}
		if s.switchedOriginal != nil {
			slog.Warn(
				"auto-return on disconnect",
				"wizard", s.switchedOriginal.Name,
				"from_mob", s.switchedMob != nil,
				"from_player", s.switchedPlayer != nil,
			)
			s.player = s.switchedOriginal
		}
		s.isSwitched = false
		s.switchedOriginal = nil
		s.switchedMob = nil
		s.switchedPlayer = nil
	}

	// 3c. Cancel any in-progress mail or paper note writing
	if s.player != nil {
		game.CancelMailWriting(s.player.ID)
		game.CancelNoteWrite(s.player)
	}

	// 3d. Discard any in-progress medit (CON_MEDIT) session, mirroring C's
	// cleanup_olc(d, CLEANUP_ALL) on descriptor close. Unsaved changes are
	// discarded; the writing flag is cleared and the stop-editing broadcast
	// goes out.
	s.textEditMu.Lock()
	if s.mobEdit != nil {
		s.finishMeditLocked(cleanupMeditAll)
	}
	if s.oedit != nil {
		s.finishOeditLocked()
	}
	if s.zedit != nil {
		s.finishZeditLocked(false)
	}
	s.textEditMu.Unlock()

	// 4. Build the record to save. A descriptor at the menu has no character
	// in the game: C's close_socket saves only CON_PLAYING characters, and an
	// extracted one was already saved by extract_char.
	if !m.hasDB || s.player == nil || s.player.ID <= 0 || s.menuActive {
		return nil
	}
	// C's close_socket saves a playing character with load_room NOWHERE
	// (comm.c:2130).
	rec, err := s.playerRecordForSave(s.player, game.LoadRoomNowhere)
	if err != nil {
		slog.Error("DB save error: build record", "player", playerName, "error", err)
		return nil
	}
	// C close_socket's save_char runs char_to_store (src/db.c:2547-2639)
	// before the record is written.
	s.player.ApplyCharToStoreSideEffects()
	return rec
}

// saveDeparting writes the record beginCleanup built.
func (m *Manager) saveDeparting(rec *db.PlayerRecord, playerName string) {
	if err := m.db.SavePlayer(rec); err != nil {
		slog.Error("DB save error", "player", playerName, "error", err)
	}
}

// finishCleanup is the half of cleanupSession after the save. It requires
// playerLifecycleMu.
func (m *Manager) finishCleanup(s *Session, retainWorldBody bool) {
	// 5. Remove from world after a normal session close. do_purge closes the
	// descriptor first, then queues extract_char for the next heartbeat.
	if !retainWorldBody {
		m.world.RemovePlayerBody(s.player)
	}

	// 6. Close send channel (guarded + sync.Once makes this idempotent)
	s.CloseSend()

	// 7. Cancel session context if defined
	if s.cancelFunc != nil {
		s.cancelFunc()
	}
}

// HandleTransportDisconnect preserves an authenticated playing character after
// an unexpected disconnect, telnet EOF or a closed browser tab (DP-1323). C close_socket() saves the character and clears its
// descriptor, but leaves it in character_list so directed speech can report
// that the target is linkless. The linkdead reaper later owns extraction.
// It returns true when the session was retained as linkdead; orderly quits
// and pre-auth disconnects return false and use normal cleanup.
func (m *Manager) HandleTransportDisconnect(s *Session) bool {
	m.playerLifecycleMu.Lock()
	defer m.playerLifecycleMu.Unlock()
	return m.handleTransportDisconnect(s)
}

// handleTransportDisconnect requires playerLifecycleMu.
func (m *Manager) handleTransportDisconnect(s *Session) bool {
	// Idle close already performed C close_socket. Keep its lifecycle owner
	// until the existing deferred extraction pass; transport teardown must
	// neither repeat the act/save nor unregister before RentOut finishes.
	if s != nil && s.idleTransportClosed.Load() {
		return true
	}
	if s == nil || !s.authenticated || s.player == nil || (s.SendClosed() && !s.activePCSwitch()) || s.superseded.Load() {
		return false
	}
	// C close_socket (comm.c:2129) retains only CON_PLAYING. Authentication
	// and accepted-stat persistence precede world entry and are not sufficient.
	if s.charCreating || s.creationSaved || s.menuActive {
		return false
	}
	s.cancelTextEdit()
	s.cancelRoomEdit()
	s.cancelMedit()
	s.cancelOedit()
	s.cancelSedit()

	p := s.player
	p.SetLinkless(true)
	s.detachObservation()
	// C's close_socket writes "$n has lost $s link." to observers' output
	// buffers and lets the game-loop pass or observer's next command flush it.
	deferAsync := !m.heartbeatOutputActive()
	if deferAsync {
		m.beginDeferAsyncOutput()
	}
	game.Act(m.world, true, p, nil, nil, nil, "$n has lost $s link.", "", game.ToRoom)
	if deferAsync {
		m.endDeferAsyncOutput()
	}
	game.MudLog(fmt.Sprintf("Closing link to: %s.", p.GetName()), game.MudlogNormal, max(game.LVL_IMMORT, p.GetInvisLevel()), true) // comm.c:2132-2133

	if s.activePCSwitch() {
		s.saveCharacter("switched lost link", game.LoadRoomNowhere)
	} else if m.hasDB && p.ID > 0 {
		// Lost-link save: load_room NOWHERE (comm.c:2130).
		if rec, err := s.playerRecordForSave(p, game.LoadRoomNowhere); err != nil {
			slog.Error("linkdead save error: build record", "player", s.playerName, "error", err)
		} else if err := m.db.SavePlayer(rec); err != nil {
			slog.Error("linkdead save error", "player", s.playerName, "error", err)
		}
	}

	s.DetachTransport()
	if s.activePCSwitch() {
		// close_socket leaves both characters descriptor-less; no do_return byte.
		m.detachPCSwitch(s, false)
	}
	// Do not flush async prompts eagerly inside HandleDisconnect: in C,
	// close_socket queues "$n has lost $s link." into observers' d->output
	// and lets the game-loop pass (OnFlushOutput / PumpPulsesFrom) or the
	// observer's next command flush once at pass end (comm.c:613, 634-649).
	return true
}

// UnregisterSession is Unregister for a transport tearing down its own
// session. It removes the name only while this session still holds it: a
// session superseded by a new login (performDupeCheck) must not unregister
// or clean up the character the new session now plays.
func (m *Manager) UnregisterSession(s *Session) {
	m.playerLifecycleMu.Lock()
	defer m.playerLifecycleMu.Unlock()
	if s == nil {
		return
	}
	// C's close_socket producer for a descriptor that never played
	// (src/comm.c:2136-2143). A playing descriptor logs "Closing link to:"
	// where its linkdead transition happens instead, so it is skipped here.
	if !s.IsPlaying() {
		s.LoseDescriptor()
	}
	m.unregisterSession(s, s.playerName)
}

// unregisterSession requires playerLifecycleMu.
func (m *Manager) unregisterSession(s *Session, key string) {
	if s != nil && m.removeSession(s, key) {
		m.cleanupSession(s, key, false)
	}
}

// removeSession takes s out of the session map and reports whether the caller
// now owes it a cleanup: a superseded session no longer owns its character. It
// requires playerLifecycleMu; the key lets shutdown retire its captured
// descriptor without assuming a mutable display name is a key.
func (m *Manager) removeSession(s *Session, key string) bool {
	// C close_socket frees the descriptor and the entry name it holds in one
	// step: REMOVE_FROM_LIST drops it from descriptor_list (comm.c:2148), so
	// Valid_Name stops seeing it (ban.c:266-268). Release the claim before the
	// session leaves m.sessions, or a reconnect can observe the descriptor gone
	// while the name is still held for the whole of cleanupSession.
	// entryNameMu is a leaf lock and is taken without m.mu, which
	// reserveOfflineRename acquires in the opposite order.
	s.releaseEntryName()
	m.mu.Lock()
	current, ok := m.sessions[key]
	if ok && current == s {
		delete(m.sessions, key)
	}
	m.mu.Unlock()
	if ok && current == s {
		return true
	}
	if s.cancelFunc != nil {
		s.cancelFunc()
	}
	return false
}

func (m *Manager) Unregister(playerName string) {
	m.playerLifecycleMu.Lock()
	defer m.playerLifecycleMu.Unlock()
	m.unregister(playerName)
}

// unregister requires playerLifecycleMu (also called by duplicate menu close).
func (m *Manager) unregister(playerName string) {
	// Free any entry-name hold with the descriptor, exactly as close_socket does
	// (comm.c:2148; ban.c:266-268). Peek under m.mu's read side so the leaf name
	// lock is never held together with m.mu (reserveOfflineRename takes the name
	// lock and then m.mu).
	m.mu.RLock()
	held := m.sessions[playerName]
	m.mu.RUnlock()
	if held != nil {
		held.releaseEntryName()
	}

	m.mu.Lock()
	s, ok := m.sessions[playerName]
	if ok {
		delete(m.sessions, playerName)
	}
	m.mu.Unlock()

	if ok {
		m.cleanupSession(s, playerName, false)
	}
}

// closeDuplicateSessions implements C do_quit's IDNUM anti-dupe sweep. Each
// duplicate is fully cleaned up (including its save) before the quitting
// session performs its final save, so the selected quit equipment policy wins.
func (m *Manager) closeDuplicateSessions(quitting *Session) {
	m.playerLifecycleMu.Lock()
	defer m.playerLifecycleMu.Unlock()
	if quitting == nil || quitting.player == nil || quitting.player.GetID() <= 0 {
		return
	}

	type duplicate struct {
		name    string
		session *Session
	}
	id := quitting.player.GetID()
	m.mu.RLock()
	duplicates := make([]duplicate, 0)
	for name, candidate := range m.sessions {
		if candidate != quitting && candidate != nil && candidate.player != nil && candidate.player.GetID() == id {
			duplicates = append(duplicates, duplicate{name: name, session: candidate})
		}
	}
	m.mu.RUnlock()

	for _, duplicate := range duplicates {
		m.mu.Lock()
		current, ok := m.sessions[duplicate.name]
		if ok && current == duplicate.session {
			delete(m.sessions, duplicate.name)
		}
		m.mu.Unlock()
		if !ok || current != duplicate.session {
			continue
		}
		m.cleanupSession(duplicate.session, duplicate.name, false)
		duplicate.session.Close()
	}
}

// Idle lifecycle policy (DP-1311): C decides idling purely on
// char_specials.timer ticks advanced by point_update's check_idling
// (limits.c:419-454); elapsed wall-clock silence is never proof of anything.
// A quiet live socket is alive; a dead socket is proven only by a read error /
// close or ping timeout, which already marks the player linkless via
// HandleTransportDisconnect. The tick-driven World.CheckIdling owns void and
// extract; Manager.ExtractPendingChars retires the session afterwards,
// including a linkdead session whose transport is already gone (DP-1323).

// GetSession returns a session by player name.
// EachSession is the descriptor list mudlog walks (game.ImmortalSessionProvider):
// every connected session with a character in the game.
func (m *Manager) EachSession(fn func(player any, send func(msg string))) {
	sessions := m.sessionsInDescriptorOrder()
	for _, s := range sessions {
		m.mu.RLock()
		p := s.player
		m.mu.RUnlock()
		if attached, involved := m.switchDescriptor(p); involved && attached != s {
			continue
		}
		if p == nil || !s.isConPlaying() {
			continue
		}
		fn(p, p.SendMessage)
	}
}

// playerHasPlayingDescriptor is the game-layer view of a live descriptor.
// It snapshots the matching session under Manager.mu, then evaluates editor
// and transport state after releasing the manager lock.
func (m *Manager) playerHasPlayingDescriptor(player *game.Player) bool {
	if player == nil {
		return false
	}
	m.mu.RLock()
	candidates := make([]*Session, 0, 1)
	for _, sess := range m.sessions {
		if sess != nil && sess.player == player {
			candidates = append(candidates, sess)
		}
	}
	m.mu.RUnlock()
	for _, candidate := range candidates {
		if candidate.isConPlaying() {
			return true
		}
	}
	return false
}

// playerHasDescriptor reports whether any registered session for this player
// still owns a transport. Unlike playerHasPlayingDescriptor, menu and editor
// states still count because C's linkless checks test character->desc.
func (m *Manager) playerHasDescriptor(player *game.Player) bool {
	if player == nil {
		return false
	}
	m.mu.RLock()
	candidates := make([]*Session, 0, 1)
	for _, sess := range m.sessions {
		if sess != nil && sess.player == player {
			candidates = append(candidates, sess)
		}
	}
	m.mu.RUnlock()
	for _, candidate := range candidates {
		if candidate.hasDescriptor() {
			return true
		}
	}
	return false
}

// autosaveTime is C's autosave_time (config.c:125): ten minutes between
// Crash_save_all passes.
const autosaveTime = 10

// AutosaveTick is the game loop's one-minute autosave slot (C comm.c:832-
// 837: ++mins_since_crashsave >= autosave_time). The counter advances every
// slot; the tenth fires the save pass and resets it.
func (m *Manager) AutosaveTick() {
	m.autosaveMu.Lock()
	m.minsSinceCrashsave++
	fire := m.minsSinceCrashsave >= autosaveTime
	if fire {
		m.minsSinceCrashsave = 0
	}
	m.autosaveMu.Unlock()
	if !fire {
		return
	}
	m.CrashSaveAll("autosave")
}

// CrashSaveAll ports Crash_save_all (objsave.c:1211-1223): every connected,
// playing, non-guest character flagged PLR_CRASH is written to the store of
// record. The flag clears only after a successful write (the seam's
// policy); failed or skipped saves keep it for the next pass. C walks
// descriptor_list, so a retained link-dead session — no live descriptor —
// is not eligible, and neither are menu or creation states (not
// CON_PLAYING).
func (m *Manager) CrashSaveAll(why string) {
	sessions := m.sessionsInDescriptorOrder()
	for _, s := range sessions {
		if s == nil || s.player == nil || !s.authenticated {
			continue
		}
		if s.charCreating || s.creationSaved || s.menuActive || s.conEditorActive.Load() || s.inOLCEditorState() {
			continue
		}
		if s.player.IsLinkless() {
			continue
		}
		if !s.player.NeedsCrashSave() {
			continue
		}
		if res := m.world.SavePlayerRecord(s.player, why, game.LoadRoomNowhere, game.SaveCrash); res == game.SaveFailed {
			slog.Error("autosave failed", "player", s.player.Name)
		}
	}
}

// SaveCharSite writes the store of record for a character at a bare C
// save_char(vict, NOWHERE) site — character-only, so PLR_CRASH is left
// alone. The wizard paths whose C counterparts end in save_char use it.
func (m *Manager) SaveCharSite(p *game.Player, why string) {
	if res := m.world.SavePlayerRecord(p, why, game.LoadRoomNowhere, game.SaveCharOnly); res == game.SaveFailed {
		slog.Error("store-of-record save failed", "player", p.GetName(), "why", why)
	}
}

// WirePlayerSaver connects the game layer's store-of-record save seam
// (World.PlayerSaver) to this manager's sessions: the server calls it at
// boot, and the persistence tests call it to exercise the same wiring.
func (m *Manager) WirePlayerSaver(w *game.World) {
	w.ObjectSaver = func(p *game.Player, kind int) error {
		if !m.hasDB || p == nil || p.ID <= 0 {
			return nil
		}
		r, err := db.PlayerToRecord(p, nil)
		if err != nil {
			return err
		}
		return db.SaveObjectSnapshot(m.db, p.GetName(), kind, r.Inventory, r.Equipment)
	}
	w.PlayerStoreList = func() ([]*game.Player, error) {
		if !m.hasDB {
			return nil, nil
		}
		names, err := m.db.ListPlayerNames()
		if err != nil {
			return nil, err
		}
		var players []*game.Player
		for _, name := range names {
			r, err := m.db.GetPlayer(name)
			if err != nil {
				return nil, err
			}
			if r == nil {
				continue
			}
			metadata := *r
			metadata.Inventory, metadata.Equipment = nil, nil
			p, err := db.RecordToPlayer(&metadata, nil)
			if err != nil {
				return nil, err
			}
			players = append(players, p)
		}
		return players, nil
	}
	w.PlayerStoreEdit = func(name string, change func(*game.Player)) error {
		if !m.hasDB {
			return fmt.Errorf("player store unavailable")
		}
		r, err := m.db.GetPlayer(name)
		if err != nil {
			return err
		}
		if r == nil {
			return fmt.Errorf("no such player: %s", name)
		}
		p, err := db.RecordToPlayer(r, w)
		if err != nil {
			return err
		}
		change(p)
		p.AccountCharacterSave()
		updated, err := db.PlayerToRecord(p, nil)
		if err != nil {
			return err
		}
		updated.OlcZone = r.OlcZone
		// Offline playerfile edits do not write C’s separate crash objects.
		updated.Inventory, updated.Equipment = r.Inventory, r.Equipment
		return db.SavePlayerIfCurrent(m.db, updated, r)
	}
	if w.Clans != nil && w.Clans.ClanCount() > 0 {
		if players, err := w.StoredPlayers(); err != nil {
			slog.Error("clan member census failed", "error", err)
		} else {
			w.Clans.RecountMembers(players)
		}
	}
	w.PlayerSaver = func(p *game.Player, why string, loadRoom int) game.SaveResult {
		s, ok := m.GetSession(p.GetName())
		if !ok {
			return game.SaveSkipped
		}
		// The wizard `set file` path edits a *separate* Player loaded from
		// the store; saving the live session player under that edit's name must
		// never be reported as the edit's success (and must not write the
		// un-edited live record over the store).
		m.mu.RLock()
		owned := s.player == p || (s.activePCSwitch() && s.switchedOriginal == p)
		m.mu.RUnlock()
		if !owned {
			return game.SaveSkipped
		}
		return s.SaveToStore(p, why, loadRoom)
	}
}

func (m *Manager) GetSession(playerName string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[playerName]
	if !ok {
		for name, candidate := range m.sessions {
			if strings.EqualFold(name, playerName) {
				return candidate, true
			}
		}
	}
	return s, ok
}

// Kick disconnects a live session by player name, mirroring the link-dead
// takeover close: an optional notice is queued, then CloseSend lets the
// pumps' deferred cleanup do the rest (linkdead retention for a playing
// character, otherwise unregistration). Lookup is case-insensitive like
// GetSession. Returns false when no session is registered under that name.
func (m *Manager) Kick(playerName string, notice string) bool {
	m.mu.RLock()
	s, ok := m.sessions[playerName]
	if !ok {
		for name, candidate := range m.sessions {
			if strings.EqualFold(name, playerName) {
				s, ok = candidate, true
				break
			}
		}
	}
	m.mu.RUnlock()
	if !ok || s == nil {
		return false
	}
	if notice != "" {
		s.Send(notice)
	}
	s.CloseSend()
	return true
}

// allocateEphemeralPlayerID returns the process-local idnum used by the
// no-database runtime. C assigns every newly created character an idnum even
// before the pfile is written; keeping the same small seam lets commands that
// inspect an online player retain C's identity shape without changing the Go
// save format.
func (m *Manager) allocateEphemeralPlayerID() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextEphemeralPlayerID
	m.nextEphemeralPlayerID++
	return id
}

// SessionCount returns the number of active player sessions.
func (m *Manager) SessionCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.sessions)
}

// World returns the game world this manager serves. The world pointer is
// set once at construction and never reassigned, so no lock is needed.
func (m *Manager) World() *game.World {
	return m.world
}

// BroadcastToRoom sends a message to all players in a room.
func (m *Manager) BroadcastToRoom(roomVNum int, message []byte, excludePlayer string) {
	// Some callers hand over a raw text line instead of a marshaled
	// ServerMessage envelope. Every transport renders only envelope frames
	// (the telnet writeLoop json.Unmarshals each send), so raw payloads were
	// silently dropped for every client — wrap them at the sink.
	if !json.Valid(message) {
		if envelope, err := json.Marshal(ServerMessage{
			Type: MsgEvent,
			Data: EventData{Type: "text", Text: string(message)},
		}); err == nil {
			message = envelope
		}
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	for name, s := range m.sessions {
		if name == excludePlayer {
			continue
		}
		body := s.combatBody()
		actBody, ok := body.(game.Actor)
		if ok && actBody != nil && body.GetRoom() == roomVNum {
			if !game.CanReceiveActActor(actBody) {
				continue
			}
			s.sendGuarded(message)
		}
	}
}

// Session represents a single WebSocket connection.
type Session struct {
	watch               atomic.Pointer[observation]
	detachedWatch       atomic.Pointer[observer.Source]
	notificationInWorld atomic.Bool

	conn                 *websocket.Conn
	request              *http.Request // Store the original HTTP request for IP extraction
	remoteIP             string        // Store remote IP directly for non-HTTP (Telnet) sessions
	manager              *Manager
	send                 chan []byte
	player               *game.Player
	playerName           string
	authenticated        bool
	connCountDecremented bool     // C5: prevents double-decrement of IP connection count
	banHosts             []string // C's d->host string(s); checked again at entry (interpreter.c:1822,1896)
	banLevel             int      // ban level from IsBanned (BanNew or BanSelect); 0 = no ban
	// mudHost is C's d->host: the zero-padded dotted quad, or the resolved
	// name when a lookup ran and succeeded (src/comm.c:1534-1563). Set once at
	// accept; see MudHost().
	mudHost string
	// descriptorBound mirrors C's `d->character != NULL`: C creates the
	// character on the first input at the name prompt before it even checks
	// for an empty line (src/interpreter.c:1743-1752), so close_socket's
	// "Losing descriptor without char." arm only fires before that input.
	descriptorBound bool
	// descriptorLossOnce makes close_socket's non-playing producer fire once
	// per descriptor, as C's single close_socket does, even though Go closes a
	// descriptor from both its transport and the manager.
	descriptorLossOnce sync.Once

	// outputSincePrompt counts player-bound messages enqueued since the last
	// prompt. C's process_output appends "\r\n" + make_prompt to every output
	// flush (comm.c:1624-1640); this counter lets SendPrompt reproduce that
	// trailing framing and lets the post-pulse sweep find sessions that owe an
	// async prompt after pumped heartbeat output.
	outputSincePrompt atomic.Int64

	pendingAsyncMu sync.Mutex
	pendingAsync   [][]byte

	connectedAt      time.Time // set on session creation, used for sessionID()
	connectionNumber int       // C descriptor number, used by do_dc
	olcZone          int       // C GET_OLC_ZONE; zero until an OLC zone is assigned

	// H-25: JWT token rotation state
	tokenIssuedAt time.Time // when the current JWT was issued

	// agentMu protects all agent-related state from concurrent access.
	// readPump goroutine and combat ticker goroutine (via DamageFunc) both
	// call markDirty/flushDirtyVars which touch the maps below.
	agentMu        sync.Mutex
	subscribedVars map[string]bool // vars this session subscribed to
	dirtyVars      map[string]bool // vars changed since last flush
	// seenObjectIDs gives feed-stable local IDs to objects constructed
	// outside the world's registry (raw constructors all carry ID 0).
	seenObjectIDs       map[*game.ObjectInstance]int
	localObjectSeq      int
	wantsStructuredData bool
	// proxied records that this WebSocket arrived through a reverse proxy
	// (a loopback peer that named a forwarded client; forwardedForSomeoneElse).
	// It gates empty-world character creation (L1-005): a proxied stranger
	// must not win a fresh world's immortal crown. Telnet sessions never set it.
	proxied bool
	// gmcp is the telnet GMCP negotiation and change-tracking state; see
	// gmcp.go. It is independent of wantsStructuredData, which also changes
	// text delivery (the pager) and so must never follow from GMCP.
	gmcp gmcpState
	// mudcast holds optional server-initiated GMCP MUDcast 1 streaming state;
	// see mudcast.go.
	mudcast mudcastState

	// Character creation state
	creationReplacement *db.PlayerRecord // Deleted record retained until accepted stats.
	creationSaved       bool             // New character persisted at accepted stats, not yet admitted.
	loginFailures       atomic.Int32
	// terminalNamed is set once a terminal client's name line has been
	// accepted and handed to the nanny (see TerminalLine).
	terminalNamed bool
	// lastInput is the descriptor's last_input: the line "!" repeats and
	// "^old^new" edits (src/comm.c:1999-2005).
	lastInput string
	// browserTerminal marks a WebSocket session driven as a terminal: its
	// queued frames are rendered to telnet's bytes before they are sent.
	// Written by readPump, read by writePump.
	browserTerminal atomic.Bool
	// Both WebSocket pumps can discover a disconnect. Only one may decide
	// whether to retain the playing character or unregister the session.
	transportCleanupOnce sync.Once
	// superseded is set when a new login takes over this session's character
	// (performDupeCheck). Its transport teardown then leaves the character
	// and the name's registration to the new session.
	superseded atomic.Bool
	// conEditorActive mirrors the descriptor's non-playing OLC/TEDIT state.
	// It is atomic because fan-out may be called while textEditMu is held.
	conEditorActive atomic.Bool
	// inputBusy is set while this session runs one of its own input lines
	// (TerminalLine). The end-of-pass prompt sweep skips it (DP-1307).
	inputBusy atomic.Bool
	// promptShown is C's d->has_prompt: a playing prompt was written and no
	// line has been read since (TrackPrompt, DP-1307).
	promptShown atomic.Bool
	// lineHeld is set by tryExecuteNow when it queues the line just typed
	// instead of running it. TerminalLine swaps it to decide whether the line
	// earns a prompt: a held line does not (comm.c:613, 646-648).
	lineHeld atomic.Bool
	// writerDone is closed when the WebSocket writer exits, so an orderly
	// close (goodbye, refused login) can let it flush before the socket goes.
	writerDone chan struct{}

	charCreating bool
	charStage    string // current stage in creation flow (color, sex, race, class, hometown, stats_roll)
	charName     string
	charPassword string // hashed password during creation
	charColor    bool   // ANSI color preference
	charSex      int
	charRace     int
	charClass    int
	charHometown int
	charStats    game.CharStats

	// Post-MOTD main menu state. This is separate from character creation
	// because returning players pass through the same menu before world entry.
	menuActive             bool
	menuStage              string
	menuDescription        string
	menuDescriptionPresent bool
	menuDescriptionKnown   bool
	menuPasswordHash       string
	menuNewPasswordHash    string

	// Output pager state (DP-1195; port of the Buselli pager, modify.c:346-527).
	// While pagerCount > 0, every input line routes to handlePagerInput instead
	// of the command interpreter — mirroring C's showstr_count routing
	// (comm.c:617). pagerPages holds the pre-split page byte slices,
	// pagerPage is the 0-based current page (C's showstr_page). Telnet/plain-text
	// only; structured-data clients receive whole text and never enter this mode.
	pagerLiteral bool // only byte-preserving C reports opt into literal delivery
	pagerPages   [][]byte
	pagerPage    int
	pagerCount   int

	// Character switch state (wizard commands)
	isSwitched        bool
	switchedOriginal  *game.Player
	switchedStartTime time.Time // M-16: when switch began
	switchedMob       *game.MobInstance
	switchedPlayer    *game.Player

	// Rate limit: capacity=10, refill=10/sec (token bucket via golang.org/x/time/rate).
	// This protects the server from command floods.
	limiter *rate.Limiter

	// C-faithful per-pulse command-drain queue (DP-1201; port of comm.c:603
	// game_loop). A command issued while wait>0 is NOT rejected — it stays
	// queued here and drains one per heartbeat pulse once wait reaches 0, with
	// no message (the C delay). tryExecuteNow is the single funnel at
	// handleCommand (session_login.go); DrainInputQueues drains from the
	// heartbeat's OnDrainInput. inputMu guards the slice; the queue is only
	// admitted at the funnel or alias expansion and popped at the drain; the atomic
	// wait>0/empty check + append under inputMu preserves strict FIFO order
	// (nothing can jump a draining queue).
	inputMu       sync.Mutex
	inputQueue    []queuedInput
	inputOverflow bool // guarded by inputMu; latched until transport teardown

	// entryWait is the wait the nanny's name step puts on a loaded character
	// (src/interpreter.c:1766: d->character->wait = 1) while the session has no
	// player to carry it. Under the frozen clock only a pulsing pass decrements
	// it, so the password line waits on inputQueue until a pump, as it does in
	// the oracle. Live play never sets it: C's loop decrements every
	// descriptor's wait on every pass (src/comm.c:597), long before a password
	// arrives.
	entryWait atomic.Int32

	// Temporary data storage for command handlers
	tempData map[string]any

	// textEditMu/textEdit mirror a descriptor's d->str/backstr/OLC_STORAGE
	// while CON_TEDIT is active. The descriptor snapshot is session-owned, but
	// the active buffer is serialized through the shared static-text cache so
	// tedit and news/motd/etc. retain C's one live global authority.
	textEditMu sync.Mutex
	textEdit   *textEditState
	// roomEdit is the descriptor-owned CON_REDIT state. It uses textEditMu as
	// its serialization boundary so disconnect cleanup and raw-line input
	// cannot commit or discard the same working room concurrently.
	roomEdit *reditState

	// mobEdit holds the descriptor-owned medit (CON_MEDIT) working state.
	// It is guarded by textEditMu, mirroring how the C descriptor owns the
	// OLC struct while CON_MEDIT is active.
	mobEdit *meditState

	// oedit holds the descriptor-owned oedit (CON_OEDIT) working state.
	// Guarded by textEditMu, mirroring the C descriptor-owned OLC struct.
	oedit *oeditState

	// zedit holds the descriptor-owned zedit (CON_ZEDIT) working state.
	// Guarded by textEditMu, mirroring the C descriptor-owned OLC struct.
	zedit *zeditState

	// sedit holds the descriptor-owned sedit (CON_SEDIT) working state.
	// Guarded by textEditMu, mirroring the C descriptor-owned OLC struct.
	sedit *seditState

	// Infobar / display state (from act.display.c)
	screenSize                          int //nolint:unused // terminal height in lines; 0 = unset (defaults to 25)
	infobarMode                         int //nolint:unused // InfobarOff (0) or InfobarOn (1)
	infobarLastHit, infobarLastMaxHit   int
	infobarLastMana, infobarLastMaxMana int
	infobarLastMove, infobarLastMaxMove int
	// infoBarRepaintPending marks C's bare-prompt path (DP-1539): the next
	// prompt pass queues the changed-field repaint instead of consuming it.
	infoBarRepaintPending           atomic.Bool
	infobarLastExp, infobarLastGold int

	// Communication state
	snooping *Session // Session being snooped (for wizard snoop)
	snoopBy  *Session // Session that is snooping us

	// lastActive is the Unix-nano timestamp of the most recent inbound message.
	// Updated by readPump on every successful ReadMessage and used by the
	// linkdead reaper to detect dead TCP sockets (DP-902).
	lastActive atomic.Int64

	// Force-command safety state
	IsForced             bool      // true while executing a forced command (prevents transitive force)
	ForcedPrivilegeLevel int       // target's privilege level during forced execution (0 = not forced)
	LastForceTime        time.Time // last time this session was the target of a force command

	// idleTicsSet tracks whether the idle timeout counter has been set
	// for pre-login sessions. Used by CheckIdlePasswords().
	idleTicsSet bool

	// sendOnce ensures s.send is closed exactly once across all disconnect paths.
	sendOnce sync.Once

	// sendMu makes sends on s.send mutually exclusive with closing it. A send on
	// a closed channel panics even inside a select, so SendMessage takes RLock
	// (concurrent sends are safe) and the close path takes the exclusive Lock and
	// flips sendClosed. This prevents a use-after-close panic when a caller holds
	// a session reference across a concurrent disconnect (e.g. admin kick).
	// sendMu is a leaf lock: never acquire another lock while holding it.
	sendMu              sync.RWMutex
	sendClosed          bool
	outputDiscarded     atomic.Bool
	idleTransportClosed atomic.Bool

	// msgSeq is a monotonically incrementing sequence number stamped on every
	// outbound WebSocket message. Zero is never sent (first message gets seq=1).
	msgSeq uint64

	// sessionCtx is the long-running connection context.
	sessionCtx context.Context
	// cancelFunc triggers cancellation of the entire session context on disconnect.
	cancelFunc context.CancelFunc

	// closeFunc is an optional transport-specific close callback. WebSocket
	// sessions use s.conn directly; telnet/other transports set this so that
	// s.Close() can tear down the underlying connection (DP-928).
	closeFunc func()
	// drainBeforeCloseFunc joins a non-WebSocket output writer after send closes.
	drainBeforeCloseFunc func()

	// transportDone is closed when a transport disappears while an
	// authenticated player remains linkdead in the world. The send channel is
	// deliberately left open until the linkdead session is reaped.
	transportDone chan struct{}
	transportOnce sync.Once
}

// GetOLCClaims returns the value snapshot consumed by the admin read surface.
// The registry remains owned by session; admin only sees copied entries.
func (m *Manager) GetOLCClaims() []olc.ClaimEntry {
	return m.olcClaims().List()
}

// GetOLCDirtyZones returns the shared typed dirty-zone snapshot consumed by
// the admin read surface.
func (m *Manager) GetOLCDirtyZones() []olc.DirtyEntry {
	return olcSaveList.List()
}

// ShutdownGracefully drains and shuts down all active sessions gracefully.
// It returns once every player is saved, or when timeout has passed since the
// notice went out. The process exits soon afterwards, so any save still running
// at the timeout is lost and is logged by player name.
func (m *Manager) ShutdownGracefully(timeout time.Duration) {
	m.shutdownGracefully(timeout, true)
}

// ShutdownGracefullyWithoutNotice is used after C do_shutdown has already
// broadcast its exact shutdown text and forced the all-save continuation.
func (m *Manager) ShutdownGracefullyWithoutNotice(timeout time.Duration) {
	m.shutdownGracefully(timeout, false)
}

func (m *Manager) shutdownGracefully(timeout time.Duration, notify bool) {
	m.Stop()

	m.mu.Lock()
	sessions := maps.Clone(m.sessions)
	m.mu.Unlock()

	if len(sessions) > 0 {
		slog.Info("session manager: shutting down active sessions", "count", len(sessions))
	}

	// 1. Notify players of an external shutdown. A command-triggered C
	// shutdown already emitted its own global bytes and save notices.
	if notify && len(sessions) > 0 {
		for _, s := range sessions {
			s.Send("Shutting down for maintenance.\r\n")
		}
		// 2. Wait a brief moment for messages to flush
		time.Sleep(1 * time.Second)
	}

	// 3. Save and clean up every session. This runs even with no sessions: a
	// player who has just quit is out of the map while their save still runs.
	m.drainSessions(sessions, timeout)
}

// drainSessions retires sessions within one overall deadline. The saves run
// side by side, so a stuck one costs only its own player.
//
// One goroutine holds playerLifecycleMu for the whole drain, so no login can
// adopt a body or load a record while its save is running, and every teardown
// step stays serialized. If the deadline passes, that goroutine keeps the lock:
// the process is about to exit, and an unfinished save must stay protected.
func (m *Manager) drainSessions(sessions map[string]*Session, timeout time.Duration) {
	var mu sync.Mutex // guards stages, which holds only players not yet saved
	stages := make(map[string]string, len(sessions))
	for name := range sessions {
		stages[name] = "waiting for cleanup"
	}
	setStage := func(name, stage string) {
		mu.Lock()
		defer mu.Unlock()
		stages[name] = stage
	}
	settled := func(name string) {
		mu.Lock()
		defer mu.Unlock()
		delete(stages, name)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.playerLifecycleMu.Lock()
		defer m.playerLifecycleMu.Unlock()

		saved := make(chan string, len(sessions))
		saving := 0
		for _, name := range shutdownOrder(sessions) {
			s := sessions[name]
			var rec *db.PlayerRecord
			owed := false
			setStage(name, "cleaning up")
			if !guardShutdownCleanup(name, func() {
				if owed = m.removeSession(s, name); owed {
					rec = m.beginCleanup(s, name)
				}
			}) || !owed {
				settled(name)
				continue
			}
			setStage(name, "saving")
			saving++
			go func() {
				defer func() { saved <- name }()
				if rec != nil {
					guardShutdownCleanup(name, func() { m.saveDeparting(rec, name) })
				}
				settled(name)
			}()
		}
		for range saving {
			name := <-saved
			guardShutdownCleanup(name, func() { m.finishCleanup(sessions[name], false) })
		}
	}()

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	select {
	case <-done:
		return
	case <-deadline.C:
	}

	mu.Lock()
	defer mu.Unlock()
	if len(stages) == 0 {
		slog.Error("session cleanup timed out during graceful shutdown: every active player is saved, but a player who left just before may not be")
	}
	for _, name := range slices.Sorted(maps.Keys(stages)) {
		slog.Error("session cleanup timed out during graceful shutdown", "player", name, "stage", stages[name])
		if cancel := sessions[name].cancelFunc; cancel != nil {
			cancel()
		}
	}
}

// shutdownOrder puts sessions whose editor lock is held last. Cleanup needs
// that lock, so a command stuck inside an editor would otherwise block every
// player behind it.
func shutdownOrder(sessions map[string]*Session) []string {
	order := make([]string, 0, len(sessions))
	var busy []string
	for name, s := range sessions {
		if s.textEditMu.TryLock() {
			s.textEditMu.Unlock()
			order = append(order, name)
		} else {
			busy = append(busy, name)
		}
	}
	return append(order, busy...)
}

// guardShutdownCleanup keeps one player's panic from losing the others. It
// reports whether step returned normally.
func guardShutdownCleanup(name string, step func()) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error(
				"CRITICAL PANIC in session shutdown cleanup",
				"player", name,
				"recover", r,
			)
		}
	}()
	step()
	return true
}

// readPump reads messages from the WebSocket.
var (
	ErrPlayerAlreadyOnline = fmt.Errorf("player already online")
	ErrNotAuthenticated    = fmt.Errorf("not authenticated")
	ErrUnknownMessageType  = fmt.Errorf("unknown message type")
	ErrInvalidPlayerName   = fmt.Errorf("invalid player name")
	ErrNotInCharCreation   = fmt.Errorf("not in character creation")
	// ErrFirstCharacterMustBeLocal refuses proxied character creation on a
	// world with no characters (L1-005): C crowns the first character
	// Implementor (src/db.c:3016), so that creation belongs to the local
	// operator, not to whoever reaches an empty hosted world first.
	ErrFirstCharacterMustBeLocal = fmt.Errorf("this world has no characters: the first one becomes its immortal, so create it locally before opening remote access")
)

// Command management methods to implement common.CommandManager interface

// RegisterCommand registers a command handler

// SetNotifications installs the observer before network listeners start.
func (m *Manager) SetNotifications(service *notify.Service) { m.notifications = service }

func (m *Manager) notifyLeftWorld(s *Session, name string) {
	if s.notificationInWorld.Swap(false) && notificationVisible(s) {
		m.notifications.Publish(notify.Event{ID: notify.Logout, Player: name})
	}
}

// Public-safe templates also respect invisible staff presence.
func notificationVisible(s *Session) bool {
	return s.player != nil && s.player.GetInvisLevel() == 0
}
