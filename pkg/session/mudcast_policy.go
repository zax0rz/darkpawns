package session

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/screen"
)

// MUDcast operator policy: what native broadcast may carry on this server.
// The admin console reads it through CurrentMUDcastPolicy and replaces it
// through SaveMUDcastPolicy; a stream never reads it directly. A pairing
// freezes a copy (see handleMUDcastPair), so a live stream keeps the scope
// it was approved with.
type MUDcastPolicy struct {
	Enabled   bool   `json:"enabled"`
	DelaySec  int    `json:"delay_sec"`
	Combat    bool   `json:"combat"`
	Prompt    bool   `json:"prompt"`
	Equipment bool   `json:"equipment"`
	Socials   bool   `json:"socials"`
	Score     string `json:"score"`
	Say       string `json:"say"`
	Channels  bool   `json:"channels"`
}

// MUDcastSharing is the per-stream scope: the same fields as MUDcastPolicy
// minus enabled and delay_sec. A client sends one as the pair payload's
// optional "sharing" object; the server stores the request narrowed by the
// policy (see MUDcastPolicy.Narrow). The zero value shares no event
// category, which is the legacy room-only scope.
type MUDcastSharing struct {
	Combat    bool   `json:"combat"`
	Prompt    bool   `json:"prompt"`
	Equipment bool   `json:"equipment"`
	Socials   bool   `json:"socials"`
	Score     string `json:"score"`
	Say       string `json:"say"`
	Channels  bool   `json:"channels"`
}

const (
	// MUDcastMaxDelaySec bounds MUDcastPolicy.DelaySec.
	MUDcastMaxDelaySec = 3600

	MUDcastScoreOff      = "off"
	MUDcastScoreStandard = "standard"
	MUDcastScoreFull     = "full"

	MUDcastSayOff      = "off"
	MUDcastSayMine     = "mine"
	MUDcastSayEveryone = "everyone"

	// Event categories of captureMUDcastEvent, exact strings.
	MUDcastEventCombat    = "combat"
	MUDcastEventPrompt    = "prompt"
	MUDcastEventEquipment = "equipment"
	MUDcastEventSocials   = "socials"
	MUDcastEventScore     = "score"
	MUDcastEventScoreFull = "score_full" // extra fields only
	MUDcastEventSaySelf   = "say_self"
	MUDcastEventSayOther  = "say_other"
	MUDcastEventChannels  = "channels"
)

var (
	// ErrMUDcastPolicyBusy: a pairing is pending or a stream is live.
	ErrMUDcastPolicyBusy = errors.New("mudcast policy cannot change while a pairing is pending or a stream is live")
	// ErrMUDcastPolicyInvalid: a field is outside its allowed values.
	ErrMUDcastPolicyInvalid = errors.New("invalid mudcast policy")
	// ErrMUDcastPolicyUnconfigured: no policy store is installed (LoadMUDcastPolicy).
	ErrMUDcastPolicyUnconfigured = errors.New("mudcast policy store is not configured")
)

// DefaultMUDcastPolicy is the first-run policy: adventure, combat, prompt,
// equipment, socials and standard score on, the caster's own say only, no
// channels, a 30 second floor, streaming enabled.
func DefaultMUDcastPolicy() MUDcastPolicy {
	return MUDcastPolicy{
		Enabled:   true,
		DelaySec:  30,
		Combat:    true,
		Prompt:    true,
		Equipment: true,
		Socials:   true,
		Score:     MUDcastScoreStandard,
		Say:       MUDcastSayMine,
		Channels:  false,
	}
}

var (
	mudcastScoreRank = map[string]int{MUDcastScoreOff: 0, MUDcastScoreStandard: 1, MUDcastScoreFull: 2}
	mudcastSayRank   = map[string]int{MUDcastSayOff: 0, MUDcastSayMine: 1, MUDcastSayEveryone: 2}
)

// normalizeMUDcastPolicy validates p and returns it in canonical form
// (trimmed, lower-case enumerations). Anything unrecognized is an error:
// the caller then changes nothing, since a guess could widen a scope.
func normalizeMUDcastPolicy(p MUDcastPolicy) (MUDcastPolicy, error) {
	p.Score = strings.ToLower(strings.TrimSpace(p.Score))
	p.Say = strings.ToLower(strings.TrimSpace(p.Say))
	if p.DelaySec < 0 || p.DelaySec > MUDcastMaxDelaySec {
		return MUDcastPolicy{}, fmt.Errorf("%w: delay_sec must be an integer in [0, %d], got %d", ErrMUDcastPolicyInvalid, MUDcastMaxDelaySec, p.DelaySec)
	}
	if _, ok := mudcastScoreRank[p.Score]; !ok {
		return MUDcastPolicy{}, fmt.Errorf("%w: score must be one of off, standard, full", ErrMUDcastPolicyInvalid)
	}
	if _, ok := mudcastSayRank[p.Say]; !ok {
		return MUDcastPolicy{}, fmt.Errorf("%w: say must be one of off, mine, everyone", ErrMUDcastPolicyInvalid)
	}
	return p, nil
}

// Narrow returns req as this policy allows it: every category needs both the
// policy and the request, and an enumerated field takes the lesser of the
// two. A request can therefore only narrow, never widen. An unrecognized
// value ranks as off.
//
// Two lanes are never granted, whatever either side says: other people's
// speech (say stays at mine) and channels. The session layer has no
// reliable speaker permission to consult, so those events are dropped at
// capture (MUDcastSharing.allows); clamping here keeps the scope a stream
// reports to the scope it will actually publish.
func (p MUDcastPolicy) Narrow(req MUDcastSharing) MUDcastSharing {
	say := mudcastNarrowRank(mudcastSayRank, MUDcastSayOff, p.Say, req.Say)
	if mudcastSayRank[say] > mudcastSayRank[MUDcastSayMine] {
		say = MUDcastSayMine
	}
	return MUDcastSharing{
		Combat:    p.Combat && req.Combat,
		Prompt:    p.Prompt && req.Prompt,
		Equipment: p.Equipment && req.Equipment,
		Socials:   p.Socials && req.Socials,
		Score:     mudcastNarrowRank(mudcastScoreRank, MUDcastScoreOff, p.Score, req.Score),
		Say:       say,
		Channels:  false,
	}
}

func mudcastNarrowRank(ranks map[string]int, off, allowed, requested string) string {
	a, okA := ranks[allowed]
	r, okR := ranks[requested]
	switch {
	case !okA || !okR:
		return off
	case r < a:
		return requested
	default:
		return allowed
	}
}

// allows reports whether the scope permits a captureMUDcastEvent category.
// say_other and channels are refused here whatever the scope says: the
// session layer has no reliable speaker permission to consult (the capture
// signature carries no speaker), and another player's speech must not be
// published on the broadcaster's consent alone.
func (sh MUDcastSharing) allows(category string) bool {
	switch category {
	case MUDcastEventCombat:
		return sh.Combat
	case MUDcastEventPrompt:
		return sh.Prompt
	case MUDcastEventEquipment:
		return sh.Equipment
	case MUDcastEventSocials:
		return sh.Socials
	case MUDcastEventScore:
		return mudcastScoreRank[sh.Score] >= mudcastScoreRank[MUDcastScoreStandard]
	case MUDcastEventScoreFull:
		return sh.Score == MUDcastScoreFull
	case MUDcastEventSaySelf:
		return mudcastSayRank[sh.Say] >= mudcastSayRank[MUDcastSayMine]
	case MUDcastEventSayOther, MUDcastEventChannels:
		return false
	}
	return false
}

// mudcastPolicies is the process-wide policy store. mu serializes a policy
// replacement against the start of a pairing: a pairing takes the lock to
// reserve itself and freeze the policy, and SaveMUDcastPolicy holds it from
// its counts check through the write. One of the two always comes first, so
// no stream is ever live on a policy the operator believes replaced.
// Lock order: a session's mudcast.mu, then this mu; never the reverse.
type mudcastPolicyStore struct {
	mu     sync.RWMutex
	path   string        // empty until LoadMUDcastPolicy installs a store
	policy MUDcastPolicy // canonical form
}

var mudcastPolicies = mudcastPolicyStore{policy: DefaultMUDcastPolicy()}

// Per-session totals behind MUDcastCounts. A session's mudcastState raises
// its flag exactly once (CompareAndSwap) and moves the total with it.
var (
	mudcastLiveTotal    atomic.Int64
	mudcastPairingTotal atomic.Int64
)

// setPairing flips this session's pairing flag and, when that is a change,
// the process-wide pairing total with it. A rise is only taken under
// mudcastPolicies.mu (handleMUDcastPair); a fall needs no lock.
func (st *mudcastState) setPairing(on bool) {
	if st.pairing.CompareAndSwap(!on, on) {
		mudcastPairingTotal.Add(mudcastCountDelta(on))
	}
}

// setLive is setPairing for the live flag. Going live raises live before
// setPairing(false) lowers pairing, so a stream under approval never shows
// neither pending nor live to SaveMUDcastPolicy.
func (st *mudcastState) setLive(on bool) {
	if st.active.CompareAndSwap(!on, on) {
		mudcastLiveTotal.Add(mudcastCountDelta(on))
	}
}

func mudcastCountDelta(on bool) int64 {
	if on {
		return 1
	}
	return -1
}

// CurrentMUDcastPolicy returns the policy in force.
func CurrentMUDcastPolicy() MUDcastPolicy {
	mudcastPolicies.mu.RLock()
	defer mudcastPolicies.mu.RUnlock()
	return mudcastPolicies.policy
}

// MUDcastCounts returns how many streams are live and how many pairings are
// pending on this server.
func MUDcastCounts() (live int, pairing int) {
	return int(mudcastLiveTotal.Load()), int(mudcastPairingTotal.Load())
}

// MUDcastConfigured reports whether a hub is configured: streaming is
// possible on this server at all. The policy's own enabled flag is
// separate (see CurrentMUDcastPolicy).
func MUDcastConfigured() bool {
	return getMUDcastConfig().HubURL != ""
}

// MUDcastDelayFloorSec returns the least delay a new stream may use: the
// configured minimum, raised to the policy's delay_sec once a policy store
// is installed. Without a store MUDcastConfig.MinDelaySec is the floor on
// its own, as it always was.
func MUDcastDelayFloorSec() int {
	return mudcastDelayFloor(getMUDcastConfig())
}

func mudcastDelayFloor(cfg MUDcastConfig) int {
	mudcastPolicies.mu.RLock()
	defer mudcastPolicies.mu.RUnlock()
	return mudcastDelayFloorLocked(cfg)
}

// Callers hold mudcastPolicies.mu (read or write).
func mudcastDelayFloorLocked(cfg MUDcastConfig) int {
	if mudcastPolicies.path == "" {
		return cfg.MinDelaySec
	}
	return max(cfg.MinDelaySec, mudcastPolicies.policy.DelaySec)
}

// SaveMUDcastPolicy validates and persists p to the installed policy path
// and makes it current. It changes nothing while any pairing is pending or
// any stream is live (ErrMUDcastPolicyBusy), and nothing at all when the
// write fails.
func SaveMUDcastPolicy(p MUDcastPolicy) error {
	p, err := normalizeMUDcastPolicy(p)
	if err != nil {
		return err
	}
	mudcastPolicies.mu.Lock()
	defer mudcastPolicies.mu.Unlock()
	if mudcastPolicies.path == "" {
		return ErrMUDcastPolicyUnconfigured
	}
	if mudcastLiveTotal.Load() > 0 || mudcastPairingTotal.Load() > 0 {
		return ErrMUDcastPolicyBusy
	}
	if err := writeMUDcastPolicyFile(mudcastPolicies.path, p); err != nil {
		return err
	}
	mudcastPolicies.policy = p
	return nil
}

// LoadMUDcastPolicy installs path as the policy store and loads it. An
// absent file installs the defaults. A file that cannot be read or does not
// decode installs a policy with streaming disabled (never the defaults,
// which enable it), and returns the error: a damaged file must not turn
// broadcasting back on.
func LoadMUDcastPolicy(path string) error {
	path = strings.TrimSpace(path)
	mudcastPolicies.mu.Lock()
	defer mudcastPolicies.mu.Unlock()
	if path == "" {
		mudcastPolicies.path = ""
		mudcastPolicies.policy = DefaultMUDcastPolicy()
		return nil
	}
	p, err := readMUDcastPolicyFile(path)
	if err != nil {
		mudcastPolicies.path = path
		// Canonical off, not the zero value: the wire always carries a
		// valid enumeration even for a store nobody can read.
		mudcastPolicies.policy = MUDcastPolicy{Score: MUDcastScoreOff, Say: MUDcastSayOff}
		return err
	}
	mudcastPolicies.path = path
	mudcastPolicies.policy = p
	return nil
}

const mudcastPolicyMaxBytes = 16 << 10

func readMUDcastPolicyFile(path string) (MUDcastPolicy, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return MUDcastPolicy{}, fmt.Errorf("mudcast policy directory: %w", err)
	}
	defer root.Close() //nolint:errcheck // read-only handle; nothing to flush
	f, err := root.Open(filepath.Base(path))
	if errors.Is(err, os.ErrNotExist) {
		return DefaultMUDcastPolicy(), nil
	}
	if err != nil {
		return MUDcastPolicy{}, fmt.Errorf("mudcast policy file: %w", err)
	}
	defer f.Close() //nolint:errcheck // read-only handle
	data, err := io.ReadAll(io.LimitReader(f, mudcastPolicyMaxBytes+1))
	if err != nil {
		return MUDcastPolicy{}, fmt.Errorf("mudcast policy file: %w", err)
	}
	if len(data) > mudcastPolicyMaxBytes {
		return MUDcastPolicy{}, errors.New("mudcast policy file exceeds the size limit")
	}
	var p MUDcastPolicy
	dec := json.NewDecoder(strings.NewReader(string(data)))
	// Strict: a misspelled key must disable the store, not silently keep
	// the default of the field it meant.
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return MUDcastPolicy{}, fmt.Errorf("mudcast policy file: %w", err)
	}
	p, err = normalizeMUDcastPolicy(p)
	if err != nil {
		return MUDcastPolicy{}, fmt.Errorf("mudcast policy file: %w", err)
	}
	return p, nil
}

// writeMUDcastPolicyFile replaces the policy file atomically: a complete
// temporary file in the same directory, then a rename. Both go through an
// os.Root of that directory, so a symlink cannot redirect either. The
// temporary name carries 16 random bytes and is created exclusively, so
// nothing can pre-create it.
func writeMUDcastPolicyFile(path string, p MUDcastPolicy) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("mudcast policy directory: %w", err)
	}
	defer root.Close() //nolint:errcheck // nothing buffered on the handle
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return fmt.Errorf("mudcast policy file: %w", err)
	}
	tmp := ".mudcast-policy-" + hex.EncodeToString(nonce[:]) + ".tmp"
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("mudcast policy file: %w", err)
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr == nil {
		writeErr = syncErr
	}
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr == nil {
		writeErr = root.Rename(tmp, filepath.Base(path))
	}
	if writeErr != nil {
		_ = root.Remove(tmp)
		return fmt.Errorf("mudcast policy file: %w", writeErr)
	}
	return nil
}

// captureMUDcastEvent enqueues one typed event line set for the stream. The
// callers are the game's own typed narration lanes (combat, prompt,
// equipment, socials, score, say); none passes player input or freeform
// command output, and this function cannot tell one from the other.
//
// The gates, all of which must pass, are those of captureMUDcastRoomView
// plus the stream's scope: a stream is live; the session plays its own,
// non-switched character and player is that character; the mask is neither
// map nor blackout; the broadcaster is not in a private room
// (mudcast_location.go); the category is known and the stream's frozen scope
// (MUDcastSharing) permits it. A stream started without a sharing object
// has the zero scope and sends no event.
//
// Every line is sanitized (mudcastSanitize) and may carry one colour, from
// the stream's own palette by category, never from the text.
func (s *Session) captureMUDcastEvent(player *game.Player, category, text string) {
	if s == nil || player == nil || text == "" || !s.mudcast.active.Load() {
		return
	}
	if body := s.mudcastBodySnapshot(); !body.playing || body.switched || player != body.owner {
		return
	}
	if mask := s.mudcastMask(); mask == mudcast.MaskMap || mask == mudcast.MaskBlackout {
		return
	}
	// A private room publishes no event, whatever the category
	// (mudcast_location.go).
	if s.mudcastPrivateLocation(player) {
		return
	}
	s.mudcast.mu.Lock()
	allowed := s.mudcast.sharing.allows(category)
	s.mudcast.mu.Unlock()
	if !allowed {
		return
	}
	out, ok := mudcastEventText(category, text)
	if !ok {
		slog.Warn("MUDcast event dropped: too long for one frame", "player", s.playerName, "category", category)
		return
	}
	if out == "" {
		return
	}
	s.enqueueMUDcast(mudcastEmitItem{kind: mudcastEmitText, text: out, isPrompt: category == MUDcastEventPrompt})
}

// mudcastEventMaxBytes bounds one event's stream text. A longer event is
// dropped whole rather than cut mid-line.
const mudcastEventMaxBytes = 16 << 10

// mudcastEventSGR is the stream's colour for each painted event category.
// A category missing from it paints nothing: the game shows prompt and
// score unpainted, and an invented colour would not be the game's. The rest
// follow the room view's palette for what they describe: equipment like the
// item list, speech and socials like the character list, and narration of
// harm in the palette's red. All four are C's own bytes (src/screen.h:32-38
// by way of pkg/screen), in the same SGR 30-37 family as mudcastInkSGR.
var mudcastEventSGR = map[string]string{
	MUDcastEventCombat:    screen.KRED,
	MUDcastEventEquipment: screen.KGRN,
	MUDcastEventSocials:   screen.KYEL,
	MUDcastEventSaySelf:   screen.KYEL,
}

// mudcastEventText renders an event as stream-pane text: each line
// sanitized, trimmed, painted in its category's colour and closed with
// CRLF. Empty lines are left out. ok is false when the result would exceed
// mudcastEventMaxBytes.
func mudcastEventText(category, text string) (out string, ok bool) {
	sgr, painted := mudcastEventSGR[category]
	var b strings.Builder
	for line := range strings.SplitSeq(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n") {
		line = strings.TrimSpace(mudcastSanitize(line))
		if line == "" {
			continue
		}
		if painted {
			// mudcastInkLine's shape (colour, text, reset) with this
			// lane's own constant: the only escapes are the two.
			line = sgr + line + mudcastInkReset
		}
		b.WriteString(line)
		b.WriteString("\r\n")
		if b.Len() > mudcastEventMaxBytes {
			return "", false
		}
	}
	return b.String(), true
}
