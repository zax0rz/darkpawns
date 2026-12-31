package session

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/game"
)

const (
	mudcastDefaultMUD          = "darkpawns"
	mudcastDefaultMUDName      = "Dark Pawns"
	mudcastDefaultPlayURL      = "https://darkpawns.org/play"
	mudcastDefaultLiveURL      = "https://darkpawns.org/live"
	mudcastDefaultDomain       = "darkpawns.org"
	mudcastDefaultSigningKID   = "dp-2026-01"
	mudcastDefaultPollInterval = 5 * time.Second
	mudcastRequestTimeout      = 10 * time.Second
	mudcastEmitTimeout         = 2 * time.Second
	mudcastCloseTimeout        = 3 * time.Second
	mudcastEmitQueueSize       = 256
)

// mudcastAckTimeout bounds hub confirmation waits for critical frames
// (panic purge, mask/status). It is a var so tests can shorten it; the
// emit loop treats a timeout as unconfirmed and fails closed.
var mudcastAckTimeout = 10 * time.Second

// MUDcastConfig configures server-initiated GMCP MUDcast 1 streaming
// (RFC 8628 device pairing + structural privacy output tee).
// An empty HubURL disables MUDcast. There is deliberately no go-live
// callback: a stream that has just connected is not yet public, and the
// only announcement path is the evidence-gated watcher in
// mudcast_announce.go.
type MUDcastConfig struct {
	HubURL      string
	PublicURL   string
	MinDelaySec int
	PlayURL     string
	LiveURL     string
	MUD         string
	MUDName     string
	Domain      string
	SigningKey  string
	SigningKID  string
	HTTPClient  *http.Client
}

var mudcastCfg struct {
	mu  sync.RWMutex
	cfg MUDcastConfig
}

// SetMUDcastConfig configures MUDcast 1 streaming. Passing an empty HubURL
// disables it.
func SetMUDcastConfig(cfg MUDcastConfig) {
	cfg.HubURL = strings.TrimRight(strings.TrimSpace(cfg.HubURL), "/")
	cfg.PublicURL = strings.TrimRight(strings.TrimSpace(cfg.PublicURL), "/")
	if cfg.PublicURL == "" {
		cfg.PublicURL = cfg.HubURL
	}
	cfg.PlayURL = strings.TrimSpace(cfg.PlayURL)
	cfg.LiveURL = strings.TrimSpace(cfg.LiveURL)
	cfg.MUD = strings.TrimSpace(cfg.MUD)
	cfg.MUDName = strings.TrimSpace(cfg.MUDName)
	cfg.Domain = strings.TrimSpace(cfg.Domain)
	cfg.SigningKey = strings.TrimSpace(cfg.SigningKey)
	cfg.SigningKID = strings.TrimSpace(cfg.SigningKID)
	if cfg.MinDelaySec < 0 {
		cfg.MinDelaySec = 0
	}
	if cfg.HubURL != "" {
		if cfg.MUD == "" {
			cfg.MUD = mudcastDefaultMUD
		}
		if cfg.MUDName == "" {
			cfg.MUDName = mudcastDefaultMUDName
		}
		if cfg.PlayURL == "" {
			cfg.PlayURL = mudcastDefaultPlayURL
		}
		if cfg.LiveURL == "" {
			cfg.LiveURL = mudcastDefaultLiveURL
		}
		if cfg.Domain == "" {
			cfg.Domain = mudcastDefaultDomain
		}
		if cfg.SigningKID == "" {
			cfg.SigningKID = mudcastDefaultSigningKID
		}
		if cfg.SigningKey != "" {
			if _, err := mudcast.ParseSigningKey(cfg.SigningKey); err != nil {
				slog.Warn("invalid MUDcast signing key; signing-configured streams will fail closed at pairing", "error", err)
			}
		}
	}
	mudcastCfg.mu.Lock()
	mudcastCfg.cfg = cfg
	mudcastCfg.mu.Unlock()
}

func getMUDcastConfig() MUDcastConfig {
	mudcastCfg.mu.RLock()
	defer mudcastCfg.mu.RUnlock()
	return mudcastCfg.cfg
}

type mudcastEmitKind uint8

const (
	mudcastEmitText mudcastEmitKind = iota + 1
	mudcastEmitGMCP
	mudcastEmitMask
)

type mudcastEmitItem struct {
	isPrompt bool // Prompt text must not arm another prompt.
	kind     mudcastEmitKind
	text     string
	pkg      string
	data     json.RawMessage
	mode     string
	// epoch stamps the mask epoch at enqueue time (see maskEpoch on
	// mudcastState). The emit loop drops data items whose epoch no
	// longer matches, so a frame captured before a mask transition
	// cannot publish after the transition is acked.
	epoch uint64
}

// mudcastPanicReq is a priority panic request for the emit loop. Panic
// bypasses the data queue so it is not stuck behind text/GMCP frames.
type mudcastPanicReq struct {
	reason string
}

// mudcastPendingMask is a mask/status frame written to the hub whose "s"
// ack has not arrived yet. Owned by the emit loop goroutine.
type mudcastPendingMask struct {
	seq  uint64
	mode string
}

// mudcastState holds a session's active MUDcast pairing flow and producer.
// Zero value is disabled and safe to use.
type mudcastState struct {
	mu           sync.Mutex
	active       atomic.Bool
	pairing      atomic.Bool
	clipInFlight atomic.Bool
	source       atomic.Pointer[mudcastBody] // set during a GMCP sync
	// suppress is the local fail-closed gate: while true the emit loop
	// drops text/GMCP frames before they can publish. It is set
	// synchronously on panic and on any mask request, and cleared only
	// when the hub acks a non-blackout mask (or a fresh stream installs).
	suppress       atomic.Bool
	gen            uint64
	pairCancel     context.CancelFunc
	producer       *mudcast.Producer
	streamID       string
	hubURL         string
	watchURL       string
	effectiveDelay int
	// mask is the hub-confirmed mask (optimistically blackout from the
	// moment a panic is requested locally).
	mask string
	// maskEpoch increments on every suppress engagement (mask request,
	// panic) and on every hub-acked mask application. Guarded by mu.
	maskEpoch    uint64
	allowClips   bool
	streamCtx    context.Context
	streamCancel context.CancelFunc
	emitCancel   context.CancelFunc
	emitQueue    chan mudcastEmitItem
	emitDone     chan struct{}
	panicCh      chan mudcastPanicReq
	ackCh        chan mudcast.AckMessage
	// sharing is the stream's event scope, frozen when the pairing starts
	// (the pair request narrowed by the policy then in force; see
	// mudcast_policy.go). The zero value is the legacy room-only scope:
	// no captureMUDcastEvent category passes.
	sharing MUDcastSharing
	// promptArm is maskEpoch+1 at the latest queued stream text, or zero.
	// It lets the next prompt pass send a stream prompt: player output alone
	// (a tell, say) must not. promptArmSince is the switch time it was armed
	// under. Guarded by mu.
	promptArm      uint64
	promptArmSince time.Time
	// liveAt is when the hub accepted this stream, on the server clock; the
	// announcement watcher's horizon counts from it. announceBlocked is set
	// when the stream blacked out (panic or blackout mask) and clears only
	// with the stream. announceDone is closed by the stream's announcement
	// watcher when it exits. All guarded by mu.
	liveAt          time.Time
	announceBlocked bool
	announceDone    chan struct{}
}

type (
	// mudcastPairRequest is the client MUDcast.Pair payload. Unknown
	// fields (including the retired include_party_chat) are ignored by
	// encoding/json: there is no party lane to opt into. Sharing is the
	// optional per-stream scope; absent, it leaves the stream room-only.
	mudcastPairRequest struct {
		Title      string          `json:"title"`
		DelaySec   int             `json:"delay_sec"`
		AllowClips *bool           `json:"allow_clips"`
		Sharing    *MUDcastSharing `json:"sharing"`
		// AnnounceDiscord is the broadcaster's opt-in to one go-live
		// announcement on the server's Discord once the stream is publicly
		// watchable. It is the broadcaster's yes; the operator's is the
		// notification routing, and neither implies the other. Absent, as on
		// every client that predates it, or false: the stream is never
		// announced.
		AnnounceDiscord *bool `json:"announce_discord"`
	}
	mudcastPairCode struct {
		Code              string `json:"code"`
		VerifyURL         string `json:"verify_url"`
		VerifyURLComplete string `json:"verify_url_complete,omitempty"`
		ExpiresIn         int    `json:"expires_in"`
	}
	mudcastStatus struct {
		State             string `json:"state"`
		URL               string `json:"url,omitempty"`
		StreamID          string `json:"stream_id,omitempty"`
		EffectiveDelaySec int    `json:"effective_delay_sec,omitempty"`
		Mask              string `json:"mask,omitempty"`
		// Sharing reports the scope a stream was granted (the request
		// narrowed by policy) on the status that announces it live. Absent
		// for a stream started without a sharing object.
		Sharing *MUDcastSharing `json:"sharing,omitempty"`
	}
	mudcastMaskRequest struct {
		Mode string `json:"mode"`
	}
	mudcastPanicRequest struct {
		Reason string `json:"reason"`
	}
	mudcastClipRequest struct {
		Title string `json:"title"`
		// Seconds is the client-offered clip length. It is validated
		// and bounded locally (see saveMUDcastClip); the hub chooses
		// the actual published window.
		Seconds int `json:"seconds"`
	}
	mudcastClipCreated struct {
		URL string `json:"url"`
	}
	mudcastError struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
)

// mudcastBody is one consistent view of who the descriptor is and drives.
type mudcastBody struct {
	owner    *game.Player // the broadcaster's own character, even while switched
	switched bool
	playing  bool
	since    time.Time // start of the latest switch; changes on every switch
}

// stampMUDcastSource records the switch state a GMCP sync starts from, so
// forwardMUDcastGMCP can drop payloads that a switch may have built from
// another body. Callers hold gmcp.syncMu and call the returned release.
func (s *Session) stampMUDcastSource() func() {
	if !s.mudcast.active.Load() {
		return func() {}
	}
	body := s.mudcastBodySnapshot()
	s.mudcast.source.Store(&body)
	return func() { s.mudcast.source.Store(nil) }
}

// mudcastBodySnapshot reads switch and login state under Manager.mu, which
// guards their writers. The lock is released before returning, so callers
// never nest it with mudcast.mu. Callers must not hold Manager.mu.
func (s *Session) mudcastBodySnapshot() mudcastBody {
	if s == nil {
		return mudcastBody{}
	}
	if s.manager != nil {
		s.manager.mu.RLock()
		defer s.manager.mu.RUnlock()
	}
	b := mudcastBody{owner: s.player, switched: s.isSwitched, since: s.switchedStartTime}
	if s.isSwitched && s.switchedOriginal != nil {
		b.owner = s.switchedOriginal
	}
	b.playing = s.authenticated && s.player != nil && !s.menuActive && !s.charCreating
	return b
}

func (s *Session) isMUDcastPlaying() bool {
	return s.mudcastBodySnapshot().playing
}

func (s *Session) sendMUDcastGMCP(pkg string, data any) {
	if s == nil || !s.GMCPEnabled() {
		return
	}
	payload, err := json.Marshal(data)
	if err != nil {
		slog.Error("MUDcast GMCP marshal failed", "package", pkg, "error", err)
		return
	}
	s.sendGMCPRaw(pkg, string(payload))
}

func (s *Session) sendMUDcastError(code, message string) {
	s.sendMUDcastGMCP("MUDcast.Error", mudcastError{Code: code, Message: message})
}

// handleMUDcastPair initiates an RFC 8628 device pairing flow asynchronously so
// the telnet input loop never blocks on network I/O. No device secret is ever
// sent over Telnet/GMCP.
func (s *Session) handleMUDcastPair(payload string) {
	body := s.mudcastBodySnapshot()
	if !body.playing {
		s.sendMUDcastError("unauthenticated", "You must be playing a character to start a MUDcast stream")
		return
	}
	cfg := getMUDcastConfig()
	if cfg.HubURL == "" {
		s.sendMUDcastError("disabled", "MUDcast is not configured on this server")
		return
	}
	if !CurrentMUDcastPolicy().Enabled {
		// Checked again under the policy lock below, before the pairing is
		// reserved; this early look only spares a live stream the restart.
		s.sendMUDcastError("disabled", "MUDcast is disabled on this server")
		return
	}

	var req mudcastPairRequest
	if trimmed := strings.TrimSpace(payload); trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
			s.sendMUDcastError("invalid_request", "Invalid MUDcast pair payload")
			return
		}
	}

	// Clips are off unless the client explicitly opts in at pairing.
	// The hub enforces the same consent on save; defaulting on here
	// would advertise publication the broadcaster never asked for.
	allowClips := false
	if req.AllowClips != nil {
		allowClips = *req.AllowClips
	}
	// The announcement opt-in is read like clips: off unless the client
	// says yes for this stream. The server never infers it.
	announceDiscord := req.AnnounceDiscord != nil && *req.AnnounceDiscord
	reqDelay := max(req.DelaySec, 0)

	charName := body.owner.GetName()
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = charName + " on " + cfg.MUDName
	}

	// Supersede any existing pairing poll or live producer (non-blocking).
	s.stopMUDcastInternal("restarted")

	baseCtx := context.Background()
	if s.sessionCtx != nil {
		baseCtx = s.sessionCtx
	}
	pairCtx, pairCancel := context.WithCancel(baseCtx)

	// Reserve the pairing and freeze the stream's policy under the policy
	// lock. SaveMUDcastPolicy holds that lock from its pending/live check
	// through its write, so it either sees this reservation (and refuses)
	// or has already finished (and this is the policy the stream freezes:
	// its scope and its delay floor). The session lock is taken first, as
	// everywhere; see mudcastPolicyStore.
	s.mudcast.mu.Lock()
	mudcastPolicies.mu.Lock()
	policy := mudcastPolicies.policy
	if !policy.Enabled {
		mudcastPolicies.mu.Unlock()
		s.mudcast.mu.Unlock()
		pairCancel()
		s.sendMUDcastError("disabled", "MUDcast is disabled on this server")
		return
	}
	// The floor is frozen for the stream too; the attestation below
	// signs it, so the hub holds the stream to it.
	floor := mudcastDelayFloorLocked(cfg)
	delaySec := max(floor, reqDelay)
	var sharing *MUDcastSharing
	if req.Sharing != nil {
		narrowed := policy.Narrow(*req.Sharing)
		sharing = &narrowed
	}
	s.mudcast.gen++
	gen := s.mudcast.gen
	s.mudcast.pairCancel = pairCancel
	s.mudcast.sharing = derefMUDcastSharing(sharing)
	s.mudcast.setPairing(true)
	mudcastPolicies.mu.Unlock()
	s.mudcast.mu.Unlock()

	params := mudcastPollParams{
		charName:   charName,
		title:      title,
		delaySec:   delaySec,
		floor:      floor,
		allowClips: allowClips,
		announce:   announceDiscord,
		sharing:    sharing,
	}

	go func() {
		// Consent disclosure for the hub pairing page: report exactly what
		// approval will publish. VerifiedMUD is never self-asserted, even
		// when a signing key is configured: verification is the hub's
		// conclusion from the signed attestation, not a client claim.
		// AllowVOD stays false: VOD publication is not supported here.
		codeCtx, codeCancel := context.WithTimeout(pairCtx, mudcastRequestTimeout)
		resp, err := mudcast.RequestDeviceCode(codeCtx, cfg.HTTPClient, cfg.HubURL, mudcast.DeviceCodeRequest{
			MUD:             cfg.MUD,
			MUDName:         cfg.MUDName,
			Character:       charName,
			Title:           title,
			BroadcasterType: mudcast.BroadcasterHuman,
			DelaySec:        delaySec,
			PrivacyMode:     mudcast.PrivacyStructural,
			VerifiedMUD:     false,
			AllowClips:      allowClips,
			AllowVOD:        false,
			GMCP:            true,
		})
		codeCancel()
		if err != nil {
			slog.Warn("MUDcast RequestDeviceCode failed", "player", charName, "error", err)
			s.reportMUDcastDeviceCodeFailure(gen, pairCtx, pairCancel)
			return
		}

		// Bail out if stopped or superseded while RequestDeviceCode was in flight.
		s.mudcast.mu.Lock()
		stale := s.mudcast.gen != gen || pairCtx.Err() != nil
		s.mudcast.mu.Unlock()
		if stale {
			pairCancel()
			return
		}

		// Send ONLY the public user verification code and URI — never resp.DeviceCode.
		s.sendMUDcastGMCP("MUDcast.PairCode", mudcastPairCode{
			Code:              resp.UserCode,
			VerifyURL:         resp.VerificationURI,
			VerifyURLComplete: resp.VerificationURIComplete,
			ExpiresIn:         resp.ExpiresIn,
		})

		s.pollMUDcastDevice(pairCtx, pairCancel, gen, cfg, resp, params)
	}()
}

type mudcastPollParams struct {
	charName string
	title    string
	delaySec int
	// floor is the policy-frozen least delay (see handleMUDcastPair).
	floor      int
	allowClips bool
	// announce is the broadcaster's opt-in to a Discord go-live
	// announcement for this stream (pair payload announce_discord).
	announce bool
	sharing  *MUDcastSharing // nil: legacy room-only scope
}

func derefMUDcastSharing(s *MUDcastSharing) MUDcastSharing {
	if s == nil {
		return MUDcastSharing{}
	}
	return *s
}

// reportMUDcastDeviceCodeFailure tells the player their pairing never got a
// code because the hub could not be reached, then releases the pairing. Like
// pollMUDcastDevice it defers the release: clearMUDcastPairing cancels the
// pairing context, so the staleness read has to come first. Taken after the
// cancel, pairCtx.Err() is non-nil on every exit, current or not, and the
// player never hears that pairing failed. A stale generation (stopped,
// superseded, or on a dead connection context) stays silent; its context is
// still cancelled.
func (s *Session) reportMUDcastDeviceCodeFailure(gen uint64, pairCtx context.Context, cancel context.CancelFunc) {
	defer s.clearMUDcastPairing(gen, cancel)

	s.mudcast.mu.Lock()
	stale := s.mudcast.gen != gen || pairCtx.Err() != nil
	s.mudcast.mu.Unlock()
	if stale {
		return
	}
	// A static message: neither the transport error nor anything the hub
	// answered is player-facing text.
	s.sendMUDcastError("pair_failed", "Unable to reach MUDcast hub to start pairing")
}

// clearMUDcastPairing cancels the pairing context and, while gen is still
// the current generation, releases the session's pairing state. It cancels
// first, so a caller reporting to the player reads its staleness (the
// generation and ctx.Err()) before calling, as the poll loop does ahead of
// its deferred clear.
func (s *Session) clearMUDcastPairing(gen uint64, cancel context.CancelFunc) {
	cancel()
	s.mudcast.mu.Lock()
	if s.mudcast.gen == gen {
		s.mudcast.pairCancel = nil
		s.mudcast.setPairing(false)
	}
	s.mudcast.mu.Unlock()
}

func (s *Session) pollMUDcastDevice(
	ctx context.Context,
	cancel context.CancelFunc,
	gen uint64,
	cfg MUDcastConfig,
	codeResp *mudcast.DeviceCodeResponse,
	params mudcastPollParams,
) {
	defer s.clearMUDcastPairing(gen, cancel)

	interval := time.Duration(codeResp.Interval) * time.Second
	if interval <= 0 {
		interval = mudcastDefaultPollInterval
	}
	var deadline time.Time
	if codeResp.ExpiresIn > 0 {
		deadline = time.Now().Add(time.Duration(codeResp.ExpiresIn) * time.Second)
	}

	for {
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		if !deadline.IsZero() && time.Now().After(deadline) {
			if s.isMUDcastGenCurrent(gen) {
				s.sendMUDcastError("expired_token", "MUDcast pairing code expired")
			}
			return
		}

		pollCtx, pollCancel := context.WithTimeout(ctx, mudcastRequestTimeout)
		tok, err := mudcast.PollDeviceToken(pollCtx, cfg.HTTPClient, cfg.HubURL, codeResp.DeviceCode)
		pollCancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Warn("MUDcast PollDeviceToken failed", "player", params.charName, "error", err)
			if s.isMUDcastGenCurrent(gen) {
				s.sendMUDcastError("pair_failed", "Failed to poll MUDcast hub for pairing approval")
			}
			return
		}
		if tok.Error != "" {
			// Player-facing messages are static strings keyed by the RFC
			// 8628 error code. Hub free text (ErrorDescription) is never
			// echoed to the player or written to logs.
			switch tok.Error {
			case "authorization_pending":
				continue
			case "slow_down":
				interval += 5 * time.Second
				if interval > time.Minute {
					interval = time.Minute
				}
				continue
			case "expired_token":
				slog.Warn("MUDcast pairing expired", "player", params.charName, "code", tok.Error)
				if s.isMUDcastGenCurrent(gen) {
					s.sendMUDcastError("expired_token", "MUDcast pairing code expired")
				}
				return
			case "access_denied":
				slog.Warn("MUDcast pairing denied", "player", params.charName, "code", tok.Error)
				if s.isMUDcastGenCurrent(gen) {
					s.sendMUDcastError("access_denied", "MUDcast pairing was denied")
				}
				return
			default:
				slog.Warn("MUDcast pairing failed", "player", params.charName, "code", tok.Error)
				if s.isMUDcastGenCurrent(gen) {
					s.sendMUDcastError("pair_failed", "MUDcast pairing failed")
				}
				return
			}
		}
		if tok.AccessToken == "" {
			if s.isMUDcastGenCurrent(gen) {
				s.sendMUDcastError("pair_failed", "MUDcast pairing failed")
			}
			return
		}
		if tok.TokenType != "" && !strings.EqualFold(tok.TokenType, "Bearer") {
			slog.Warn("MUDcast pairing returned unexpected token type", "player", params.charName, "token_type", tok.TokenType)
			if s.isMUDcastGenCurrent(gen) {
				s.sendMUDcastError("pair_failed", "MUDcast pairing failed")
			}
			return
		}

		wsURL, err := mudcastIngestWSURL(cfg.HubURL)
		if err != nil {
			slog.Warn("MUDcast invalid hub URL", "error", err)
			if s.isMUDcastGenCurrent(gen) {
				s.sendMUDcastError("invalid_hub_url", "Server MUDcast hub URL is misconfigured")
			}
			return
		}

		broadcaster := tok.Broadcaster
		if broadcaster == "" {
			broadcaster = params.charName
		}

		att, attErr := buildMUDcastAttestation(cfg, params.charName, mudcast.BroadcasterHuman, params.floor)
		if attErr != nil {
			// Signing was configured but failed. Fail closed: never
			// dial the hub unattested in place of an attested stream
			// the operator configured, and never claim verification.
			slog.Warn("MUDcast session attestation signing failed; failing closed", "player", params.charName, "error", attErr)
			if s.isMUDcastGenCurrent(gen) {
				s.sendMUDcastError("pair_failed", "MUDcast stream attestation failed")
			}
			return
		}

		meta := mudcast.StreamMeta{
			StreamID:        tok.StreamID,
			Title:           params.title,
			MUD:             cfg.MUD,
			MUDName:         cfg.MUDName,
			PlayURL:         cfg.PlayURL,
			Broadcaster:     broadcaster,
			BroadcasterType: mudcast.BroadcasterHuman,
			Character:       params.charName,
			Capabilities: mudcast.Capabilities{
				// Never self-asserted: the hub derives verification
				// from the attestation signature when one is present.
				VerifiedMUD:   false,
				PrivacyMode:   mudcast.PrivacyStructural,
				DelayEnforced: params.floor > 0,
				Profiles:      []string{mudcast.ProfileBasic},
			},
			Retention: mudcast.RetentionPolicy{
				AllowClips: params.allowClips,
				AllowVOD:   false,
			},
			Term: mudcast.TermConfig{
				Cols:           80,
				Rows:           28,
				SourceEncoding: "latin1",
			},
			DelaySec: params.delaySec,
		}

		// The bearer token stays in this local variable: it is used only
		// for the ingest dial below, never stored on the session, logged,
		// or sent over GMCP. AllowInsecure is deliberately not set, so the
		// SDK refuses to send it over plaintext to a non-loopback host.
		panicCh := make(chan mudcastPanicReq, 1)
		ackCh := make(chan mudcast.AckMessage, 16)
		dialCtx, dialCancel := context.WithTimeout(ctx, mudcastRequestTimeout)
		prod, err := mudcast.DialWSWithOptions(dialCtx, wsURL, meta, mudcast.DialOptions{
			BearerToken: tok.AccessToken,
			Attestation: att,
			OnAck: func(a mudcast.AckMessage) {
				select {
				case ackCh <- a:
				default:
					slog.Debug("MUDcast ack channel full — dropping ack", "player", params.charName, "code", a.Code)
				}
			},
			OnError: func(e mudcast.ErrorMessage) {
				slog.Warn("MUDcast hub error", "player", params.charName, "code", e.Code, "retryable", e.Retryable)
			},
		})
		dialCancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Warn("MUDcast DialWSWithOptions failed", "player", params.charName, "error", err)
			if s.isMUDcastGenCurrent(gen) {
				s.sendMUDcastError("connect_failed", "Failed to connect stream to MUDcast hub")
			}
			return
		}

		welcome := prod.Welcome()
		emitCtx, emitCancel := context.WithCancel(context.Background())
		emitQueue := make(chan mudcastEmitItem, mudcastEmitQueueSize)
		emitDone := make(chan struct{})

		s.mudcast.mu.Lock()
		if s.mudcast.gen != gen || ctx.Err() != nil {
			s.mudcast.mu.Unlock()
			emitCancel()
			closeCtx, closeCancel := context.WithTimeout(context.Background(), mudcastCloseTimeout)
			_ = prod.Close(closeCtx, "stopped")
			closeCancel()
			return
		}
		s.mudcast.pairCancel = nil
		s.mudcast.producer = prod
		s.mudcast.streamID = tok.StreamID
		s.mudcast.hubURL = cfg.PublicURL
		s.mudcast.watchURL = welcome.WatchURL
		s.mudcast.effectiveDelay = welcome.EffectiveDelay
		s.mudcast.mask = mudcast.MaskNone
		s.mudcast.maskEpoch++
		s.mudcast.allowClips = params.allowClips
		// streamCtx parents background work (clip saves) that must
		// never outlive this stream: stopping cancels it and stale
		// generations drop their results instead of delivering.
		streamCtx, streamCancel := context.WithCancel(emitCtx)
		s.mudcast.streamCtx = streamCtx
		s.mudcast.streamCancel = streamCancel
		s.mudcast.emitCancel = emitCancel
		s.mudcast.emitQueue = emitQueue
		s.mudcast.emitDone = emitDone
		s.mudcast.panicCh = panicCh
		s.mudcast.ackCh = ackCh
		s.mudcast.suppress.Store(false)
		liveAt := time.Now()
		s.mudcast.liveAt = liveAt
		s.mudcast.announceBlocked = false
		s.mudcast.announceDone = nil
		// Do not let a policy save observe half of the pairing-to-live
		// transition. The session lock is always taken before the policy lock.
		mudcastPolicies.mu.Lock()
		s.mudcast.setLive(true)
		s.mudcast.setPairing(false)
		mudcastPolicies.mu.Unlock()
		s.mudcast.mu.Unlock()

		go s.runMUDcastEmitLoop(emitCtx, gen, prod, emitQueue, panicCh, ackCh, emitDone, tok.StreamID, cfg.PublicURL, welcome.WatchURL, welcome.EffectiveDelay)

		// Nothing is posted because a stream connected: the watcher waits out
		// the delay and requires the hub's public directory to list the stream
		// before one announcement can be queued (mudcast_announce.go). It is
		// attached before the player reads the stream as live, so whether this
		// stream has a watcher is settled by the time anything observes the
		// stream at all.
		s.startMUDcastAnnounce(cfg, gen, params, tok.StreamID, welcome.WatchURL, liveAt)

		s.sendMUDcastGMCP("MUDcast.Status", mudcastStatus{
			State:             "live",
			URL:               welcome.WatchURL,
			StreamID:          tok.StreamID,
			EffectiveDelaySec: welcome.EffectiveDelay,
			Mask:              mudcast.MaskNone,
			Sharing:           params.sharing,
		})
		return
	}
}

func buildMUDcastAttestation(cfg MUDcastConfig, charName, broadcasterType string, minDelaySec int) (*mudcast.SessionAttestation, error) {
	if strings.TrimSpace(cfg.SigningKey) == "" {
		return nil, nil
	}
	priv, err := mudcast.ParseSigningKey(cfg.SigningKey)
	if err != nil {
		return nil, err
	}
	mudID := strings.TrimSpace(cfg.MUD)
	if mudID == "" {
		mudID = mudcastDefaultMUD
	}
	domain := strings.TrimSpace(cfg.Domain)
	if domain == "" {
		domain = mudcastDefaultDomain
	}
	kid := strings.TrimSpace(cfg.SigningKID)
	if kid == "" {
		kid = mudcastDefaultSigningKID
	}
	if strings.TrimSpace(broadcasterType) == "" {
		broadcasterType = mudcast.BroadcasterHuman
	}
	if minDelaySec < 0 {
		minDelaySec = 0
	}
	att := &mudcast.SessionAttestation{
		Domain:          domain,
		MUD:             mudID,
		Character:       charName,
		BroadcasterType: broadcasterType,
		MinDelaySec:     minDelaySec,
		KeyID:           kid,
	}
	if err := mudcast.SignAttestation(priv, att); err != nil {
		return nil, err
	}
	return att, nil
}

func (s *Session) mudcastEpoch() uint64 {
	s.mudcast.mu.Lock()
	defer s.mudcast.mu.Unlock()
	return s.mudcast.maskEpoch
}

func (s *Session) isMUDcastGenCurrent(gen uint64) bool {
	s.mudcast.mu.Lock()
	defer s.mudcast.mu.Unlock()
	return s.mudcast.gen == gen
}

// runMUDcastEmitLoop serializes ALL producer writes off the game/telnet
// goroutines. Data frames (text/GMCP) keep FIFO order, but panic preempts
// the queue between writes, and a mask/status change is only reported to
// the player after the hub acks it. Until acked, the local suppress gate
// drops text/GMCP instead of risking publication under the wrong mask.
// An unconfirmed panic or mask fails closed: suppress, report, tear down.
// Stale generations (stop/disconnect/restart) never write another frame.
func (s *Session) runMUDcastEmitLoop(
	ctx context.Context,
	gen uint64,
	prod *mudcast.Producer,
	queue <-chan mudcastEmitItem,
	panicCh <-chan mudcastPanicReq,
	ackCh <-chan mudcast.AckMessage,
	done chan<- struct{},
	streamID, publicURL, watchURL string,
	effectiveDelay int,
) {
	defer close(done)

	var pending *mudcastPendingMask
	var maskTimer *time.Timer
	var maskTimeout <-chan time.Time
	clearPending := func() {
		if maskTimer != nil {
			maskTimer.Stop()
			maskTimer = nil
			maskTimeout = nil
		}
		pending = nil
	}
	defer clearPending()

	stale := func() bool {
		return ctx.Err() != nil || !s.isMUDcastGenCurrent(gen) || !s.mudcast.active.Load()
	}
	failClosed := func(code, message string) {
		slog.Warn("MUDcast critical frame unconfirmed; tearing down stream", "player", s.playerName, "code", code)
		s.mudcast.suppress.Store(true)
		s.sendMUDcastError(code, message)
		s.stopMUDcastInternal("stopped")
		s.sendMUDcastGMCP("MUDcast.Status", mudcastStatus{State: "stopped"})
	}
	handleDisconnect := func() {
		if s.isMUDcastGenCurrent(gen) && s.mudcast.active.Load() {
			slog.Warn("MUDcast ingest connection dropped", "player", s.playerName, "error", prod.Err())
			s.mudcast.suppress.Store(true)
			s.stopMUDcastInternal("disconnect")
			s.sendMUDcastGMCP("MUDcast.Status", mudcastStatus{State: "stopped"})
			s.sendMUDcastError("disconnected", "MUDcast connection lost")
		}
	}
	// Stop must not cancel a panic: an accepted purge still has to reach the
	// hub, and cancelling an in-flight write closes the connection before
	// Close can send the exit frame. Stop stays bounded because it closes the
	// producer after mudcastCloseTimeout, which also ends the ack wait.
	emitPanic := func(reason string) error {
		panicCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mudcastAckTimeout)
		defer cancel()
		err := prod.EmitPanic(panicCtx, reason)
		if err != nil {
			slog.Warn("MUDcast panic unconfirmed", "player", s.playerName, "error", err)
		}
		return err
	}
	// Runs before done closes, so every exit path sends a panic accepted
	// before stop ahead of the exit frame.
	defer func() {
		select {
		case req := <-panicCh:
			_ = emitPanic(req.reason) // logged above; the stream is ending
		default:
		}
	}()
	handlePanic := func(reason string) (exit bool) {
		clearPending()
		if err := emitPanic(reason); err != nil {
			if stale() {
				return true
			}
			failClosed("panic_failed", "MUDcast panic was not confirmed by the hub; the stream has been blacked out and stopped")
			return true
		}
		if stale() {
			return true
		}
		s.mudcast.mu.Lock()
		if s.mudcast.producer == prod {
			s.mudcast.mask = mudcast.MaskBlackout
			s.mudcast.maskEpoch++
		}
		s.mudcast.mu.Unlock()
		s.mudcast.suppress.Store(true)
		return false
	}

	for {
		// Priority pre-checks: a disconnect or a pending panic must not
		// wait behind queued data frames.
		select {
		case <-prod.Done():
			handleDisconnect()
			return
		default:
		}
		select {
		case req := <-panicCh:
			if handlePanic(req.reason) {
				return
			}
			continue
		default:
		}

		select {
		case <-prod.Done():
			handleDisconnect()
			return
		case <-ctx.Done():
			return
		case req := <-panicCh:
			if handlePanic(req.reason) {
				return
			}
		case ack := <-ackCh:
			if pending != nil && ack.Code == mudcast.CodeStatus && ack.Seq == pending.seq {
				mode := pending.mode
				clearPending()
				if stale() {
					return
				}
				eff := effectiveDelay
				if ack.EffectiveDelaySec > 0 {
					eff = ack.EffectiveDelaySec
				}
				s.mudcast.mu.Lock()
				if s.mudcast.producer == prod {
					s.mudcast.mask = mode
					s.mudcast.effectiveDelay = eff
					// Invalidate anything queued before this ack:
					// it was captured under the previous mask.
					s.mudcast.maskEpoch++
				}
				s.mudcast.mu.Unlock()
				effectiveDelay = eff
				if mode == mudcast.MaskBlackout {
					s.mudcast.suppress.Store(true)
				} else {
					s.mudcast.suppress.Store(false)
				}
				s.sendMUDcastGMCP("MUDcast.Status", mudcastStatus{
					State:             "live",
					URL:               watchURL,
					StreamID:          streamID,
					EffectiveDelaySec: eff,
					Mask:              mode,
				})
			}
		case <-maskTimeout:
			mode := pending.mode
			if stale() {
				return
			}
			slog.Warn("MUDcast mask unconfirmed", "player", s.playerName, "mode", mode)
			failClosed("mask_failed", "MUDcast mask change was not confirmed by the hub; the stream has been stopped")
			return
			// Cancelling an in-flight WebSocket write closes the connection
		// before Close can send the exit frame. Stop dequeuing on cancel,
		// but finish the current write within the close deadline.
		case item, ok := <-queue:
			if !ok || stale() {
				return
			}
			switch item.kind {
			case mudcastEmitText, mudcastEmitGMCP:
				if s.mudcast.suppress.Load() || !s.isMUDcastPlaying() {
					continue
				}
				if item.epoch != s.mudcastEpoch() {
					// Captured before a mask transition (or acked
					// under a previous mask): stale, drop it even
					// though suppress has since cleared.
					continue
				}
				itemCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mudcastEmitTimeout)
				var err error
				if item.kind == mudcastEmitText {
					err = prod.EmitOutput(itemCtx, []byte(item.text), mudcast.DefaultPane)
				} else {
					err = prod.EmitGMCP(itemCtx, item.pkg, item.data, mudcast.DefaultPane)
				}
				cancel()
				if err != nil && ctx.Err() == nil {
					slog.Debug("MUDcast emit failed", "kind", item.kind, "package", item.pkg, "error", err)
				}
			case mudcastEmitMask:
				if item.mode != mudcast.MaskBlackout && !s.isMUDcastPlaying() {
					s.mudcast.mu.Lock()
					confirmed := s.mudcast.mask
					s.mudcast.mu.Unlock()
					if confirmed != mudcast.MaskBlackout {
						s.mudcast.suppress.Store(false)
					}
					continue
				}
				clearPending()
				itemCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mudcastEmitTimeout)
				err := prod.EmitMask(itemCtx, item.mode)
				cancel()
				if err != nil {
					if stale() {
						return
					}
					slog.Warn("MUDcast mask write failed", "player", s.playerName, "mode", item.mode, "error", err)
					s.mudcast.mu.Lock()
					confirmed := s.mudcast.mask
					s.mudcast.mu.Unlock()
					if confirmed != mudcast.MaskBlackout && item.mode != mudcast.MaskBlackout {
						s.mudcast.suppress.Store(false)
					}
					s.sendMUDcastError("mask_failed", "Failed to update MUDcast mask")
					continue
				}
				if stale() {
					return
				}
				pending = &mudcastPendingMask{seq: prod.LastSeq(), mode: item.mode}
				maskTimer = time.NewTimer(mudcastAckTimeout)
				maskTimeout = maskTimer.C
				// Clips are deliberately not an emit-loop item: saving
				// one is an HTTP request that must never delay a panic
				// frame queued behind it. handleMUDcastClip saves off
				// this loop and reports only on a true hub save.
			}
		}
	}
}

func mudcastIngestWSURL(hubURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(hubURL))
	if err != nil {
		return "", err
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", &url.Error{Op: "parse", URL: hubURL, Err: http.ErrSchemeMismatch}
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/ingest"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

func (s *Session) handleMUDcastMask(payload string) {
	var req mudcastMaskRequest
	if err := json.Unmarshal([]byte(strings.TrimSpace(payload)), &req); err != nil {
		s.sendMUDcastError("invalid_request", "Invalid MUDcast mask payload")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case mudcast.MaskNone, mudcast.MaskMap, mudcast.MaskBlackout:
	default:
		s.sendMUDcastError("invalid_mask", "Mask mode must be one of: none, map, blackout")
		return
	}
	// Unmasking requires a playing session. Blackout is a safety control
	// and stays available whenever a stream is live.
	if mode != mudcast.MaskBlackout && !s.isMUDcastPlaying() {
		s.sendMUDcastError("unauthenticated", "You must be playing a character to change the MUDcast mask")
		return
	}

	s.mudcast.mu.Lock()
	queue := s.mudcast.emitQueue
	if queue == nil {
		s.mudcast.mu.Unlock()
		s.sendMUDcastError("not_live", "No active MUDcast stream")
		return
	}
	confirmed := s.mudcast.mask
	if mode == mudcast.MaskBlackout {
		// A blackout ends this stream's chance of an announcement, for
		// good: unmasking later does not restore it.
		s.mudcast.announceBlocked = true
	}
	// Local suppress engages immediately (fail closed): nothing publishes
	// under the old mask while the change is unacked. It clears only on
	// the hub's "s" ack for a non-blackout mask. The epoch bump (plus
	// the drain) invalidates data frames queued under the old mask so
	// they cannot publish stale after the new mask is acked; the mask
	// item enqueued below supersedes any still-queued mask item.
	s.mudcast.suppress.Store(true)
	s.mudcast.maskEpoch++
	drainMUDcastQueue(queue)
	select {
	case queue <- mudcastEmitItem{kind: mudcastEmitMask, mode: mode}:
		s.mudcast.mu.Unlock()
	default:
		if confirmed != mudcast.MaskBlackout {
			s.mudcast.suppress.Store(false)
		}
		s.mudcast.mu.Unlock()
		s.sendMUDcastError("mask_failed", "MUDcast emit queue full")
	}
}

func (s *Session) handleMUDcastPanic(payload string) {
	var req mudcastPanicRequest
	if trimmed := strings.TrimSpace(payload); trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
			s.sendMUDcastError("invalid_request", "Invalid MUDcast panic payload")
			return
		}
	}

	// Panic is a safety control: no playing-session gate. Anyone who can
	// reach this handler over an established GMCP transport can black out
	// the stream promptly.
	s.mudcast.mu.Lock()
	queue := s.mudcast.emitQueue
	panicCh := s.mudcast.panicCh
	if queue == nil || panicCh == nil {
		s.mudcast.mu.Unlock()
		s.sendMUDcastError("not_live", "No active MUDcast stream")
		return
	}
	// Prompt local blackout first: suppress and drop everything buffered
	// before the hub purge is even attempted, so no queued frame can beat
	// the panic to publication. The announcement is over for this stream.
	s.mudcast.announceBlocked = true
	s.mudcast.suppress.Store(true)
	s.mudcast.mask = mudcast.MaskBlackout
	s.mudcast.maskEpoch++
	streamID := s.mudcast.streamID
	watchURL := s.mudcast.watchURL
	effDelay := s.mudcast.effectiveDelay
	drainMUDcastQueue(queue)
	select {
	case panicCh <- mudcastPanicReq{reason: strings.TrimSpace(req.Reason)}:
	default:
		// A panic is already in flight; blackout outcome is identical.
	}
	s.mudcast.mu.Unlock()
	s.sendMUDcastGMCP("MUDcast.Status", mudcastStatus{
		State:             "live",
		URL:               watchURL,
		StreamID:          streamID,
		EffectiveDelaySec: effDelay,
		Mask:              mudcast.MaskBlackout,
	})
}

func drainMUDcastQueue(queue <-chan mudcastEmitItem) {
	for {
		select {
		case _, ok := <-queue:
			if !ok {
				return
			}
		default:
			return
		}
	}
}

func (s *Session) handleMUDcastClip(payload string) {
	if !s.isMUDcastPlaying() {
		s.sendMUDcastError("unauthenticated", "You must be playing a character to save a MUDcast clip")
		return
	}
	var req mudcastClipRequest
	if trimmed := strings.TrimSpace(payload); trimmed != "" {
		if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
			s.sendMUDcastError("invalid_request", "Invalid MUDcast clip payload")
			return
		}
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "Clip"
	}
	// The offered length is bounded before any hub request; the hub
	// still chooses the actual published window (see saveMUDcastClip).
	if req.Seconds < 0 || req.Seconds > mudcastClipMaxSeconds {
		s.sendMUDcastError("clip_failed", "Invalid MUDcast clip length")
		return
	}

	s.mudcast.mu.Lock()
	if !s.mudcast.active.Load() || s.mudcast.streamID == "" || s.mudcast.streamCtx == nil {
		s.mudcast.mu.Unlock()
		s.sendMUDcastError("not_live", "No active MUDcast stream")
		return
	}
	if !s.mudcast.allowClips {
		s.mudcast.mu.Unlock()
		s.sendMUDcastError("clips_disabled", "MUDcast clips are not enabled for this stream")
		return
	}
	if !s.mudcast.clipInFlight.CompareAndSwap(false, true) {
		s.mudcast.mu.Unlock()
		s.sendMUDcastError("clip_failed", "A MUDcast clip save is already in progress")
		return
	}
	gen := s.mudcast.gen
	streamID := s.mudcast.streamID
	hubURL := s.mudcast.hubURL
	streamCtx := s.mudcast.streamCtx
	s.mudcast.mu.Unlock()

	// Save off every player/emit goroutine: the HTTP request can
	// take seconds and must never delay a panic. streamCtx is
	// cancelled by stop, which also fails the request; the gen and
	// stream checks on return make any late result undeliverable.
	ctx, cancel := context.WithCancel(streamCtx)
	go func() {
		defer cancel()
		clipURL, err := saveMUDcastClip(ctx, hubURL, streamID, title, req.Seconds)
		s.mudcast.clipInFlight.Store(false)
		s.mudcast.mu.Lock()
		current := s.mudcast.gen == gen && s.mudcast.active.Load() &&
			s.mudcast.streamID == streamID && streamCtx.Err() == nil
		s.mudcast.mu.Unlock()
		if !current {
			return
		}
		if err != nil {
			s.sendMUDcastError("clip_failed", "Failed to save MUDcast clip")
			return
		}
		// Only a true hub save reaches this line: saveMUDcastClip
		// performed the POST and constructed the URL from the
		// validated clip ID. No marker ever stood in for a save.
		s.sendMUDcastGMCP("MUDcast.ClipCreated", mudcastClipCreated{URL: clipURL})
	}()
}

func (s *Session) handleMUDcastStop() {
	s.stopMUDcastInternal("stopped")
	s.sendMUDcastGMCP("MUDcast.Status", mudcastStatus{State: "stopped"})
}

func (s *Session) closeMUDcast() {
	if s == nil || (!s.mudcast.active.Load() && !s.mudcast.pairing.Load()) {
		return
	}
	s.stopMUDcastInternal("disconnect")
}

// stopMUDcastInternal detaches all active MUDcast state immediately and runs
// network/WS teardown asynchronously so the game heartbeat, Manager.mu, and
// telnet input goroutine NEVER block on network I/O.
func (s *Session) stopMUDcastInternal(reason string) {
	s.mudcast.mu.Lock()
	s.mudcast.gen++
	pairCancel := s.mudcast.pairCancel
	s.mudcast.pairCancel = nil
	s.mudcast.setPairing(false)

	prod := s.mudcast.producer
	emitCancel := s.mudcast.emitCancel
	streamCancel := s.mudcast.streamCancel
	emitQueue := s.mudcast.emitQueue
	emitDone := s.mudcast.emitDone

	s.mudcast.producer = nil
	s.mudcast.streamID = ""
	s.mudcast.hubURL = ""
	s.mudcast.watchURL = ""
	s.mudcast.effectiveDelay = 0
	s.mudcast.mask = ""
	s.mudcast.maskEpoch++
	s.mudcast.allowClips = false
	s.mudcast.streamCtx = nil
	s.mudcast.streamCancel = nil
	s.mudcast.emitCancel = nil
	s.mudcast.emitQueue = nil
	s.mudcast.emitDone = nil
	s.mudcast.panicCh = nil
	s.mudcast.ackCh = nil
	s.mudcast.sharing = MUDcastSharing{}
	s.mudcast.liveAt = time.Time{}
	s.mudcast.announceBlocked = false
	s.mudcast.announceDone = nil
	s.mudcast.suppress.Store(true)
	s.mudcast.setLive(false)
	if emitQueue != nil {
		close(emitQueue)
	}
	s.mudcast.mu.Unlock()

	if pairCancel != nil {
		pairCancel()
	}
	// Cancel in-flight clip saves synchronously: their goroutines
	// observe streamCtx done (or the gen bump) and deliver nothing.
	if streamCancel != nil {
		streamCancel()
	}
	// Cancel synchronously (non-blocking) so the emit loop's next stale
	// check or in-flight write fails immediately instead of publishing
	// one more frame after the stop.
	if emitCancel != nil {
		emitCancel()
	}
	if emitDone == nil && emitCancel == nil && prod == nil {
		return
	}
	go func() {
		if emitDone != nil {
			select {
			case <-emitDone:
			case <-time.After(mudcastCloseTimeout):
				slog.Warn("MUDcast emit loop did not exit before close timeout", "player", s.playerName)
			}
		}
		if prod != nil {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), mudcastCloseTimeout)
			_ = prod.Close(closeCtx, reason)
			closeCancel()
		}
	}()
}

// sendPrivateText sends player-facing text unchanged. It marks delivery
// paths whose bytes must never reach a MUDcast stream (wiznet and the wiznet
// roster); with the structural capture in mudcast_capture.go no generic text
// tee remains, so the marking is documentation rather than a filter input.
func (s *Session) sendPrivateText(message string) {
	s.Send(message)
}

func (s *Session) enqueueMUDcast(item mudcastEmitItem) {
	// Read before mudcast.mu: the two locks never nest.
	var since time.Time
	armPrompt := item.kind == mudcastEmitText && !item.isPrompt
	if armPrompt {
		since = s.mudcastBodySnapshot().since
	}
	s.mudcast.mu.Lock()
	queue := s.mudcast.emitQueue
	if queue == nil {
		s.mudcast.mu.Unlock()
		return
	}
	// Suppress/mask gate at the last funnel before the queue: data
	// captured while suppress is active (a mask change or panic is
	// unacked) is dropped here rather than queued to publish stale
	// after the gate clears. Map additionally drops room text and
	// Room.Info (location) at the funnel; capture already checks,
	// this covers direct callers. The send happens under mu, so
	// stopMUDcastInternal cannot close the queue mid-send.
	if item.kind == mudcastEmitText || item.kind == mudcastEmitGMCP {
		if s.mudcast.suppress.Load() || s.mudcast.mask == mudcast.MaskBlackout {
			s.mudcast.mu.Unlock()
			return
		}
		if s.mudcast.mask == mudcast.MaskMap &&
			(item.kind == mudcastEmitText || strings.EqualFold(item.pkg, "Room.Info")) {
			s.mudcast.mu.Unlock()
			return
		}
	}
	item.epoch = s.mudcast.maskEpoch
	select {
	case queue <- item:
		if armPrompt {
			s.mudcast.promptArm = item.epoch + 1
			s.mudcast.promptArmSince = since
		}
	default:
		slog.Warn("MUDcast emit queue full — dropping frame", "player", s.playerName, "package", item.pkg)
	}
	s.mudcast.mu.Unlock()
}

// takeMUDcastPromptArm consumes the stream prompt trigger and reports whether
// it still applies: same mask epoch (no mask change, panic, stop or new
// stream since) and same switch state.
func (s *Session) takeMUDcastPromptArm() bool {
	if !s.mudcast.active.Load() {
		return false // stop bumps maskEpoch, so a leftover arm is already dead
	}
	body := s.mudcastBodySnapshot()
	s.mudcast.mu.Lock()
	defer s.mudcast.mu.Unlock()
	arm := s.mudcast.promptArm
	s.mudcast.promptArm = 0
	return arm == s.mudcast.maskEpoch+1 && !body.switched && s.mudcast.promptArmSince.Equal(body.since)
}

// Generic player text is never teed to MUDcast: the heuristic line filter
// that used to guess public lines from raw output is gone. Stream text comes
// only from typed room observations (captureMUDcastRoomView in
// mudcast_capture.go), and stream GMCP only from the typed projections in
// forwardMUDcastGMCP below.

// forwardMUDcastGMCP tees typed projections of allowlisted GMCP packages to
// the active MUDcast producer without altering Dark Pawns' own GMCP payloads.
// Each package is decoded into its typed struct and re-marshaled from an
// explicit projection, so a future payload field cannot leak by default.
// Comm.Channel.Text is never forwarded: its text is a raw delivered line,
// whatever the channel. Switched sessions and blackout forward nothing;
// map suppresses Room.Info (location) but keeps vitals/status/combat.
func (s *Session) forwardMUDcastGMCP(pkg, payload string) {
	if s == nil || !s.mudcast.active.Load() {
		return
	}
	body := s.mudcastBodySnapshot()
	if !body.playing || body.switched {
		return
	}
	if src := s.mudcast.source.Load(); src != nil && (src.switched || !src.since.Equal(body.since)) {
		return
	}
	if s.mudcast.suppress.Load() {
		return
	}
	mask := s.mudcastMask()
	if mask == mudcast.MaskBlackout {
		return
	}

	var data json.RawMessage
	switch strings.ToLower(pkg) {
	case "char.vitals":
		var v gmcpCharVitals
		if err := json.Unmarshal([]byte(payload), &v); err != nil {
			return
		}
		raw, err := json.Marshal(mudcastVitalsProjection{
			HP: v.HP, MaxHP: v.MaxHP, MP: v.MP, MaxMP: v.MaxMP,
			MV: v.MV, MaxMV: v.MaxMV, Mana: v.MP, MaxMana: v.MaxMP,
		})
		if err != nil {
			return
		}
		data = raw

	case "char.status":
		var st gmcpCharStatus
		if err := json.Unmarshal([]byte(payload), &st); err != nil {
			return
		}
		// Gold is deliberately excluded: identity fields are public, the
		// purse is not part of the broadcast surface.
		raw, err := json.Marshal(mudcastStatusProjection{
			Name: st.Name, Level: st.Level, Race: st.Race, Class: st.Class,
		})
		if err != nil {
			return
		}
		data = raw

	case "char.combat":
		// The payload is already visibility-resolved by gmcpCombatLocked:
		// an unseen target is reported as "Someone" and condition is a
		// coarse bucket, never exact hit points.
		var c gmcpCharCombat
		if err := json.Unmarshal([]byte(payload), &c); err != nil {
			return
		}
		raw, err := json.Marshal(c)
		if err != nil {
			return
		}
		data = raw

	case "room.info":
		if mask == mudcast.MaskMap {
			return
		}
		var r gmcpRoomInfo
		if err := json.Unmarshal([]byte(payload), &r); err != nil {
			return
		}
		// Room.Info can be built for a borrowed body and arrive after
		// return, so it must describe the room the owner is in.
		if r.Num != body.owner.GetRoomVNum() {
			return
		}
		// A private room's name, number and exits stay off the stream
		// (mudcast_location.go).
		if s.mudcastPrivateLocation(body.owner) {
			return
		}
		raw, err := json.Marshal(mudcastRoomProjection{
			Num: r.Num, Name: r.Name, Area: r.Area, Zone: r.Area,
			Environment: r.Environment, Exits: r.Exits,
		})
		if err != nil {
			return
		}
		data = raw

	default:
		return
	}

	s.enqueueMUDcast(mudcastEmitItem{
		kind: mudcastEmitGMCP,
		pkg:  pkg,
		data: data,
	})
}
