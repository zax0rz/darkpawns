package session

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/notify"
)

// mockClipID is the synthetic hub's clip ID (hub shape: randomHex(6)).
const mockClipID = "0123456789ab"

type mockMUDcastHub struct {
	server *httptest.Server

	mu            sync.Mutex
	pollCount     int
	approveAfter  int
	deviceCodeReq *mudcast.DeviceCodeRequest
	authHeader    string
	hello         *mudcast.HelloMessage
	frames        []mudcast.Frame
	frameCh       chan mudcast.Frame
	helloCh       chan *mudcast.HelloMessage
	closedCh      chan struct{}
	closedOnce    sync.Once
	liveConn      *websocket.Conn
	userCode      string
	deviceCode    string
	streamID      string
	accessToken   string
	watchURL      string
	interval      int
	expiresIn     int
	tokenErr      string
	errDesc       string
	delayOverride int
	// delayReport, when set, is the effective delay the welcome and every
	// status ack report, whatever the stream asked for: a hub answering a
	// delay below the one this server held the stream to.
	delayReport *int
	// Device-code switches (read under mu when the hub answers). Zero values
	// answer like the healthy hub: an immediate 200.
	codeStatus    int    // 0 means the hub-shaped 200 success
	codeErrBody   string // error body used when codeStatus != 0
	codeBlockCh   chan struct{}
	codeEnteredCh chan struct{}
	codeAbortedCh chan struct{}
	codeCount     int
	// Protocol switches (read under mu at frame time). Defaults ack every
	// critical frame like the reference hub.
	noAckStatus bool
	noAckPanic  bool
	panicErr    bool
	// Clip POST switches (read under mu at request time).
	clipCount    int
	clipStatus   int // 0 means the hub-shaped 201 success
	clipLastBody []byte
	// Public directory switches (read under mu at request time): only
	// what a test publishes is listed. directoryStatus 0 answers 200.
	directory         []mudcast.StreamSummary
	directoryStatus   int
	directoryRequests int
	directoryHeaders  http.Header
	clipBlockCh       chan struct{}
	clipEnteredCh     chan struct{}
}

func newMockMUDcastHub(t *testing.T, approveAfter int) *mockMUDcastHub {
	t.Helper()
	h := &mockMUDcastHub{
		approveAfter: approveAfter,
		frameCh:      make(chan mudcast.Frame, 1024),
		helloCh:      make(chan *mudcast.HelloMessage, 4),
		closedCh:     make(chan struct{}),
		userCode:     "DARK-1234",
		deviceCode:   "secret-device-code-never-send-over-telnet",
		streamID:     "str-dp-001",
		accessToken:  "tok-secret-bearer",
		watchURL:     "https://hub.example/w/str-dp-001",
		interval:     1,
		expiresIn:    60,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/device/code", func(w http.ResponseWriter, r *http.Request) {
		var req mudcast.DeviceCodeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// Drain the body so the server starts its background read: a gated
		// request only sees the client give up once that read is running.
		_, _ = io.Copy(io.Discard, r.Body)
		h.mu.Lock()
		h.deviceCodeReq = &req
		h.codeCount++
		block, entered, aborted := h.codeBlockCh, h.codeEnteredCh, h.codeAbortedCh
		h.mu.Unlock()
		if entered != nil {
			select {
			case entered <- struct{}{}:
			default:
			}
		}
		// A gated request waits like a stalled hub. A client that abandons
		// it (stop, supersede, disconnect, timeout) is reported here.
		if block != nil {
			select {
			case <-block:
			case <-r.Context().Done():
				if aborted != nil {
					select {
					case aborted <- struct{}{}:
					default:
					}
				}
				return
			}
		}
		// The answer is decided when the hub gives it, not when the request
		// arrived, so a test can retune the hub while a request is parked.
		h.mu.Lock()
		status, body := h.codeStatus, h.codeErrBody
		h.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if status != 0 {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return
		}
		_ = json.NewEncoder(w).Encode(mudcast.DeviceCodeResponse{
			DeviceCode:              h.deviceCode,
			UserCode:                h.userCode,
			VerificationURI:         h.server.URL + "/pair",
			VerificationURIComplete: h.server.URL + "/pair?code=" + h.userCode,
			ExpiresIn:               h.expiresIn,
			Interval:                h.interval,
		})
	})

	mux.HandleFunc("/v1/device/token", func(w http.ResponseWriter, r *http.Request) {
		var req mudcast.DeviceTokenRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.DeviceCode != h.deviceCode {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(mudcast.DeviceTokenResponse{Error: "invalid_grant"})
			return
		}

		h.mu.Lock()
		h.pollCount++
		count := h.pollCount
		tokenErr := h.tokenErr
		errDesc := h.errDesc
		approveAfter := h.approveAfter
		h.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if tokenErr != "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(mudcast.DeviceTokenResponse{Error: tokenErr, ErrorDescription: errDesc})
			return
		}
		if count < approveAfter {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(mudcast.DeviceTokenResponse{Error: "authorization_pending"})
			return
		}
		_ = json.NewEncoder(w).Encode(mudcast.DeviceTokenResponse{
			AccessToken: h.accessToken,
			TokenType:   "Bearer",
			Broadcaster: "walker-stream",
			StreamID:    h.streamID,
			ExpiresIn:   3600,
		})
	})

	mux.HandleFunc("/v1/ingest", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.authHeader = r.Header.Get("Authorization")
		delayOverride := h.delayOverride
		delayReport := h.delayReport
		h.mu.Unlock()

		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		defer h.closedOnce.Do(func() { close(h.closedCh) })
		h.mu.Lock()
		h.liveConn = conn
		h.mu.Unlock()

		var env mudcast.IngestEnvelope
		if err := wsjson.Read(r.Context(), conn, &env); err != nil || env.Hello == nil {
			return
		}
		effectiveDelay := env.Hello.Meta.DelaySec
		if delayOverride > effectiveDelay {
			effectiveDelay = delayOverride
		}
		if delayReport != nil {
			effectiveDelay = *delayReport
		}
		h.mu.Lock()
		h.hello = env.Hello
		h.mu.Unlock()
		h.helloCh <- env.Hello

		_ = wsjson.Write(r.Context(), conn, mudcast.WelcomeMessage{
			Type:             "welcome",
			Protocol:         mudcast.ProtocolVersion,
			StreamID:         env.Hello.Meta.StreamID,
			SessionID:        env.Hello.Meta.SessionID,
			EffectiveDelay:   effectiveDelay,
			WatchURL:         h.watchURL,
			MaxFrameBytes:    mudcast.MaxFrameBytes,
			HeartbeatSec:     15,
			AcceptedProfiles: env.Hello.Meta.Capabilities.Profiles,
		})

		for {
			var in mudcast.IngestEnvelope
			if err := wsjson.Read(r.Context(), conn, &in); err != nil {
				return
			}
			if in.Type == "frame" && in.Frame != nil {
				h.mu.Lock()
				h.frames = append(h.frames, *in.Frame)
				noAckStatus := h.noAckStatus
				noAckPanic := h.noAckPanic
				panicErr := h.panicErr
				h.mu.Unlock()
				h.frameCh <- *in.Frame
				// Reference-hub protocol: ack critical frames after
				// applying them ("p"/"s"/"x"). "s" acks carry the
				// effective delay. Switches suppress or reject acks
				// to exercise fail-closed producer handling.
				switch in.Frame.Code {
				case mudcast.CodePanic:
					if panicErr {
						// Nested error envelope: the SDK resolves the
						// matching panic waiter with this error.
						_ = wsjson.Write(r.Context(), conn, struct {
							Type  string               `json:"type"`
							Error mudcast.ErrorMessage `json:"error"`
						}{
							Type: "error",
							Error: mudcast.ErrorMessage{
								Type:      "error",
								Code:      "panic_rejected",
								Message:   "panic rejected by mock hub",
								Retryable: false,
								Seq:       in.Frame.Seq,
							},
						})
					} else if !noAckPanic {
						_ = wsjson.Write(r.Context(), conn, mudcast.AckMessage{Type: "ack", Code: in.Frame.Code, Seq: in.Frame.Seq})
					}
				case mudcast.CodeStatus:
					if !noAckStatus {
						_ = wsjson.Write(r.Context(), conn, mudcast.AckMessage{Type: "ack", Code: in.Frame.Code, Seq: in.Frame.Seq, EffectiveDelaySec: effectiveDelay})
					}
				case mudcast.CodeExit:
					_ = wsjson.Write(r.Context(), conn, mudcast.AckMessage{Type: "ack", Code: in.Frame.Code, Seq: in.Frame.Seq})
				}
				if in.Frame.Code == mudcast.CodeExit {
					return
				}
			}
		}
	})

	// The hub's real clip save. Only title is read; the response
	// carries URLs a correct client must discard (the helper
	// constructs the clip page URL itself).
	mux.HandleFunc("/v1/streams", h.serveDirectory)

	mux.HandleFunc("/v1/streams/str-dp-001/clips", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.clipCount++
		h.clipLastBody = append([]byte(nil), body...)
		status := h.clipStatus
		block := h.clipBlockCh
		entered := h.clipEnteredCh
		h.mu.Unlock()
		if entered != nil {
			select {
			case entered <- struct{}{}:
			default:
			}
		}
		if block != nil {
			select {
			case <-block:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if status != 0 {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "clip_refused", "message": "synthetic hub refusal"})
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"clip_id":   mockClipID,
			"clip_url":  "https://evil.example/phish/" + mockClipID,
			"mcast_url": "https://evil.example/x.mcast",
			"trimmed":   false,
			"record":    map[string]any{"clip_id": mockClipID, "duration_ms": 42000, "frame_count": 7},
		})
	})

	h.server = httptest.NewServer(mux)
	t.Cleanup(h.server.Close)
	return h
}

func (h *mockMUDcastHub) clipRequestCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.clipCount
}

func (h *mockMUDcastHub) setClipStatus(status int) {
	h.mu.Lock()
	h.clipStatus = status
	h.mu.Unlock()
}

func (h *mockMUDcastHub) clipRequestBody(t *testing.T) map[string]any {
	t.Helper()
	h.mu.Lock()
	body := append([]byte(nil), h.clipLastBody...)
	h.mu.Unlock()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("clip POST body is not a JSON object: %v (body %q)", err, body)
	}
	return m
}

// blockClips makes the next clip POSTs wait until releaseClips (or the
// client disconnects), rehearsing a slow hub save.
func (h *mockMUDcastHub) blockClips() {
	h.mu.Lock()
	h.clipBlockCh = make(chan struct{})
	h.clipEnteredCh = make(chan struct{}, 1)
	h.mu.Unlock()
}

func (h *mockMUDcastHub) releaseClips() {
	h.mu.Lock()
	ch := h.clipBlockCh
	h.clipBlockCh = nil
	h.mu.Unlock()
	if ch != nil {
		close(ch)
	}
}

func (h *mockMUDcastHub) waitClipEntered(t *testing.T) {
	t.Helper()
	h.mu.Lock()
	ch := h.clipEnteredCh
	h.mu.Unlock()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for clip POST to reach hub")
	}
}

// setDeviceCodeResponse makes device-code requests answer status with body.
// Status 0 restores the healthy hub.
func (h *mockMUDcastHub) setDeviceCodeResponse(status int, body string) {
	h.mu.Lock()
	h.codeStatus, h.codeErrBody = status, body
	h.mu.Unlock()
}

// gateDeviceCode parks device-code requests at the hub until
// releaseDeviceCode (or the client gives up), rehearsing a stalled hub.
func (h *mockMUDcastHub) gateDeviceCode() {
	h.mu.Lock()
	h.codeBlockCh = make(chan struct{})
	h.codeEnteredCh = make(chan struct{}, 4)
	h.codeAbortedCh = make(chan struct{}, 4)
	h.mu.Unlock()
}

func (h *mockMUDcastHub) releaseDeviceCode() {
	h.mu.Lock()
	ch := h.codeBlockCh
	h.codeBlockCh = nil
	h.mu.Unlock()
	if ch != nil {
		close(ch)
	}
}

func (h *mockMUDcastHub) waitDeviceCodeEntered(t *testing.T) {
	t.Helper()
	h.mu.Lock()
	ch := h.codeEnteredCh
	h.mu.Unlock()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for device-code request to reach hub")
	}
}

// waitDeviceCodeAborted blocks until the hub sees the client abandon a
// parked device-code request.
func (h *mockMUDcastHub) waitDeviceCodeAborted(t *testing.T) {
	t.Helper()
	h.mu.Lock()
	ch := h.codeAbortedCh
	h.mu.Unlock()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the client to abandon its device-code request")
	}
}

func (h *mockMUDcastHub) waitFrame(t *testing.T) mudcast.Frame {
	t.Helper()
	select {
	case f := <-h.frameCh:
		return f
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for MCSP frame")
		return mudcast.Frame{}
	}
}

func (h *mockMUDcastHub) waitFrameCode(t *testing.T, code string) mudcast.Frame {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case f := <-h.frameCh:
			if f.Code == code {
				return f
			}
		case <-deadline:
			t.Fatalf("timed out waiting for MCSP frame code %q", code)
			return mudcast.Frame{}
		}
	}
}

func (h *mockMUDcastHub) killConn() {
	h.mu.Lock()
	conn := h.liveConn
	h.mu.Unlock()
	if conn != nil {
		conn.CloseNow()
	}
}

func (h *mockMUDcastHub) framesSnapshot() []mudcast.Frame {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]mudcast.Frame, len(h.frames))
	copy(out, h.frames)
	return out
}

func (h *mockMUDcastHub) countCode(code string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, f := range h.frames {
		if f.Code == code {
			n++
		}
	}
	return n
}

func shortenMUDcastAckTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := mudcastAckTimeout
	mudcastAckTimeout = d
	t.Cleanup(func() { mudcastAckTimeout = old })
}

func startLiveMUDcast(t *testing.T, hub *mockMUDcastHub, minDelay int) *Session {
	t.Helper()
	return startLiveMUDcastPair(t, hub, minDelay, `{}`)
}

func startLiveMUDcastPair(t *testing.T, hub *mockMUDcastHub, minDelay int, pairPayload string) *Session {
	t.Helper()
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: minDelay})
	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("MUDcast.Pair", pairPayload)
	waitForGMCP(t, s, "MUDcast.PairCode")
	waitForGMCP(t, s, "MUDcast.Status")
	return s
}

// lifecycleRoomView is a typed room observation for stream-positive
// controls. Raw s.Send lines no longer produce stream output (the
// heuristic tee is gone), so lifecycle positives capture this view
// through the same lane production observations use.
func lifecycleRoomView() *game.RoomView {
	return &game.RoomView{
		VNum:        1001,
		Name:        "Lifecycle Hall",
		Description: "A lifecycle room.",
		Exits:       []string{"north"},
		Players:     []string{"Alice"},
		Mobs:        []string{"a rat"},
		Items:       []string{"a sword"},
		ItemSources: worldItemTexts(1),
	}
}

// lifecycleRoomText is lifecycleRoomView() as the stream carries it (the
// name, item and occupants in the game's look colours and order; see
// mudcast_style_test.go).
var lifecycleRoomText = "\x1b[36mLifecycle Hall\x1b[0m\r\n" +
	"A lifecycle room.\r\n" +
	"\x1b[32m" + padded("a sword") + "\x1b[0m\r\n" +
	"\x1b[33mAlice\x1b[0m\r\n" +
	"\x1b[33ma rat\x1b[0m\r\n"

func captureTypedRoom(s *Session) {
	s.captureMUDcastRoomView(s.player, lifecycleRoomView())
}

func waitTypedRoomFrame(t *testing.T, hub *mockMUDcastHub) {
	t.Helper()
	f := hub.waitFrameCode(t, mudcast.CodeOutput)
	var text string
	if err := json.Unmarshal(f.Data, &text); err != nil {
		t.Fatalf("decode typed room frame: %v", err)
	}
	if text != lifecycleRoomText {
		t.Fatalf("typed room text = %q, want %q", text, lifecycleRoomText)
	}
}

func waitUntilMUDcast(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func waitForGMCP(t *testing.T, s *Session, wantPkg string) string {
	t.Helper()
	deadline := time.After(6 * time.Second)
	for {
		select {
		case raw := <-s.send:
			var msg struct {
				Type string          `json:"type"`
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(raw, &msg); err != nil {
				t.Fatalf("queued message: %v", err)
			}
			if msg.Type != MsgGMCP {
				continue
			}
			var data GMCPData
			if err := json.Unmarshal(msg.Data, &data); err != nil {
				t.Fatalf("GMCP envelope: %v", err)
			}
			if data.Package == wantPkg {
				return data.JSON
			}
		case <-deadline:
			t.Fatalf("timed out waiting for GMCP package %q", wantPkg)
			return ""
		}
	}
}

func TestMUDcastModuleRegistered(t *testing.T) {
	v, ok := lookupGMCPModule("mudcast")
	if !ok || v != 1 {
		t.Fatalf("lookupGMCPModule(mudcast) = (%d, %v), want (1, true)", v, ok)
	}
}

func TestMUDcastRejectsUnauthenticatedAndDisabled(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)

	// Unauthenticated session rejected even when hub is configured.
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 90})
	s := newGMCPSession(t)
	s.authenticated = false
	s.EnableGMCP()
	drainQueued(t, s)

	s.HandleGMCP("MUDcast.Pair", `{}`)
	errJSON := waitForGMCP(t, s, "MUDcast.Error")
	var mcErr mudcastError
	if err := json.Unmarshal([]byte(errJSON), &mcErr); err != nil {
		t.Fatalf("decode MUDcast.Error: %v", err)
	}
	if mcErr.Code != "unauthenticated" {
		t.Fatalf("error code = %q, want unauthenticated", mcErr.Code)
	}

	// Disabled hub returns disabled error for authenticated player.
	SetMUDcastConfig(MUDcastConfig{})
	s.authenticated = true
	s.HandleGMCP("MUDcast.Start", `{}`)
	errJSON = waitForGMCP(t, s, "MUDcast.Error")
	if err := json.Unmarshal([]byte(errJSON), &mcErr); err != nil {
		t.Fatalf("decode MUDcast.Error: %v", err)
	}
	if mcErr.Code != "disabled" {
		t.Fatalf("error code = %q, want disabled", mcErr.Code)
	}
}

func TestMUDcastFullLifecycleAndPrivacyTee(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 2) // pending once, approve on second poll
	SetMUDcastConfig(MUDcastConfig{
		HubURL:      hub.server.URL,
		MinDelaySec: 90,
		PlayURL:     "https://darkpawns.org/play",
		MUD:         "darkpawns",
		MUDName:     "Dark Pawns",
	})

	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	s.EnableGMCP()
	drainQueued(t, s)

	// Start pairing with delay lower than server minimum — server enforces 90s.
	s.HandleGMCP("MUDcast.Pair", `{"title":"Late Night Crawl","delay_sec":10,"allow_clips":true,"include_party_chat":false}`)

	pairJSON := waitForGMCP(t, s, "MUDcast.PairCode")
	if strings.Contains(pairJSON, hub.deviceCode) {
		t.Fatalf("MUDcast.PairCode leaked device_code secret: %s", pairJSON)
	}
	var pc mudcastPairCode
	if err := json.Unmarshal([]byte(pairJSON), &pc); err != nil {
		t.Fatalf("decode MUDcast.PairCode: %v", err)
	}
	if pc.Code != hub.userCode || pc.VerifyURL != hub.server.URL+"/pair" || pc.ExpiresIn != 60 {
		t.Fatalf("unexpected PairCode: %+v", pc)
	}

	// Wait for poll -> approval -> WS handshake -> MUDcast.Status{state:live}.
	statusJSON := waitForGMCP(t, s, "MUDcast.Status")
	var st mudcastStatus
	if err := json.Unmarshal([]byte(statusJSON), &st); err != nil {
		t.Fatalf("decode MUDcast.Status: %v", err)
	}
	if st.State != "live" || st.StreamID != hub.streamID || st.URL != hub.watchURL || st.EffectiveDelaySec != 90 || st.Mask != "none" {
		t.Fatalf("unexpected live status: %+v", st)
	}

	hub.mu.Lock()
	auth := hub.authHeader
	hello := hub.hello
	polls := hub.pollCount
	hub.mu.Unlock()
	if auth != "Bearer "+hub.accessToken {
		t.Fatalf("WS Authorization = %q, want Bearer %s", auth, hub.accessToken)
	}
	if polls < 2 {
		t.Fatalf("pollCount = %d, want >= 2", polls)
	}
	if hello == nil || hello.Attestation != nil ||
		hello.Meta.Capabilities.PrivacyMode != mudcast.PrivacyStructural ||
		hello.Meta.Capabilities.VerifiedMUD ||
		!hello.Meta.Capabilities.DelayEnforced || hello.Meta.DelaySec != 90 ||
		hello.Meta.Term.SourceEncoding != "latin1" || hello.Meta.Title != "Late Night Crawl" {
		t.Fatalf("unexpected HelloMeta: %+v", hello)
	}

	// Text privacy: no raw line reaches the stream, public or private
	// (the old heuristic tee is gone). The sends below still assert
	// player-facing bytes are untouched; the stream positive control
	// is the typed room capture after them.
	s.Send("Someone tells you, 'secret'\r\n")
	s.Send("You tell Bob, 'reply secret'\r\n")
	s.Send("\x1b[32mAlice whispers to you, 'psst'\x1b[0m\r\n")
	s.Send("You whisper to Alice, 'quiet'\r\n")
	s.Send("Bob tells your clan (level 50), 'raid'\r\n")
	s.Send("You tell your clan, 'omw'\r\n")
	s.Send("Bob tells the group, 'heal me'\r\n")
	s.Send("You tell the group, 'casting'\r\n")
	s.sendPrivateText("Immo: hello wiznet\r\n")
	s.Send("There is something written upon it:\r\n\r\nFrom: Alice\r\nTo: Walker\r\nSecret letter.\r\n")
	s.Send("\x07\x07*Admin* urgent page\r\n")
	s.Send("Alice asks you, 'where is the key?'\r\n")
	s.Send("\x1b[32m[ Walker [127.0.0.1] has connected. ]\r\n\x1b[0m")
	// Mixed flush: even the public café line is raw text and must not
	// be guessed onto the stream.
	s.Send("Someone tells you, 'drop me'\r\nA caf\xe9 stands here.\r\n")

	// Genuine typed positive on the same live stream: if the silence
	// above were a dead stream rather than the privacy gate, this
	// exact synthesized room text would not arrive.
	captureTypedRoom(s)
	waitTypedRoomFrame(t, hub)

	// Player still received every original private byte untouched.
	playerMsgs := string(collectRawText(t, s))
	for _, want := range []string{"secret", "psst", "raid", "heal me", "hello wiznet", "drop me"} {
		if !strings.Contains(playerMsgs, want) {
			t.Fatalf("player output missing %q: %q", want, playerMsgs)
		}
	}

	// GMCP allowlist + field mapping (without altering player-facing GMCP).
	s.player.SetHP(42)
	s.player.SetMana(33)
	s.player.SetGold(123)
	s.gmcpSync()
	s.gmcpRoomInfoForPlayer(1001, s.player)
	s.gmcpChannelText("tell", "Someone", "Someone tells you, 'secret'\r\n")
	s.gmcpChannelText("whisper", "Alice", "Alice whispers to you, 'psst'\r\n")
	s.gmcpChannelText("ctell", "Bob", "Bob tells your clan, 'raid'\r\n")
	s.gmcpChannelText("clan", "Bob", "Bob tells your clan, 'raid'\r\n")
	s.gmcpChannelText("gsay", "Bob", "Bob tells the group, 'heal'\r\n")
	s.gmcpChannelText("group", "Bob", "Bob tells the group, 'heal'\r\n")
	s.gmcpChannelText("wiznet", "Immo", "Immo: secret\r\n")
	s.gmcpChannelText("god", "Immo", "Immo: secret\r\n")
	s.gmcpChannelText("gossip", "Carol", "Carol gossips, 'hi all'\r\n")

	// Verify player-facing Char.Vitals and Room.Info were NOT mutated.
	playerEntries := drainQueued(t, s)
	for _, e := range playerEntries {
		if e.pkg == "Char.Vitals" && strings.Contains(e.payload, `"mana"`) {
			t.Fatalf("player Char.Vitals was mutated: %s", e.payload)
		}
		if e.pkg == "Room.Info" && strings.Contains(e.payload, `"zone"`) {
			t.Fatalf("player Room.Info was mutated: %s", e.payload)
		}
	}

	// Collect forwarded GMCP frames in order. Comm.Channel.Text (every
	// channel call above) is never forwarded; the three allowlisted
	// projections are.
	var gotGMCP []mudcast.GMCPPayload
	for len(gotGMCP) < 3 {
		f := hub.waitFrame(t)
		if f.Code != mudcast.CodeGMCP {
			t.Fatalf("unexpected non-GMCP frame: %+v", f)
		}
		var gp mudcast.GMCPPayload
		if err := json.Unmarshal(f.Data, &gp); err != nil {
			t.Fatalf("decode GMCP payload: %v", err)
		}
		gotGMCP = append(gotGMCP, gp)
	}

	if gotGMCP[0].Pkg != "Char.Vitals" {
		t.Fatalf("gmcp[0] = %s, want Char.Vitals", gotGMCP[0].Pkg)
	}
	var vitals map[string]int
	if err := json.Unmarshal(gotGMCP[0].Data, &vitals); err != nil {
		t.Fatalf("decode vitals: %v", err)
	}
	if vitals["mana"] != 33 || vitals["mp"] != 33 || vitals["hp"] != 42 {
		t.Fatalf("mapped vitals = %+v", vitals)
	}
	if _, ok := vitals["maxmana"]; !ok {
		t.Fatalf("mapped vitals missing maxmana: %+v", vitals)
	}

	if gotGMCP[1].Pkg != "Char.Status" {
		t.Fatalf("gmcp[1] = %s, want Char.Status", gotGMCP[1].Pkg)
	}
	var statusProj map[string]any
	if err := json.Unmarshal(gotGMCP[1].Data, &statusProj); err != nil {
		t.Fatalf("decode status projection: %v", err)
	}
	if _, ok := statusProj["gold"]; ok {
		t.Fatalf("status projection leaked gold: %+v", statusProj)
	}

	if gotGMCP[2].Pkg != "Room.Info" {
		t.Fatalf("gmcp[2] = %s, want Room.Info", gotGMCP[2].Pkg)
	}
	var room map[string]any
	if err := json.Unmarshal(gotGMCP[2].Data, &room); err != nil {
		t.Fatalf("decode room: %v", err)
	}
	if room["zone"] != "Proving Grounds" || room["area"] != "Proving Grounds" {
		t.Fatalf("mapped room = %+v", room)
	}

	// Nothing else may follow: tell/whisper/clan/group/gossip/wiznet
	// Comm.Channel.Text payloads above were all dropped.
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)

	// Control plane: mask, invalid mask, panic, clip, stop.
	s.HandleGMCP("MUDcast.Mask", `{"mode":"invalid"}`)
	waitForGMCP(t, s, "MUDcast.Error")

	s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
	maskFrame := hub.waitFrame(t)
	if maskFrame.Code != mudcast.CodeStatus {
		t.Fatalf("mask frame code = %q, want %q", maskFrame.Code, mudcast.CodeStatus)
	}
	var maskPayload mudcast.StatusPayload
	_ = json.Unmarshal(maskFrame.Data, &maskPayload)
	if maskPayload.Mask != "map" {
		t.Fatalf("mask = %q, want map", maskPayload.Mask)
	}
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.Mask != "map" || st.State != "live" {
		t.Fatalf("mask status = %+v (err=%v)", st, err)
	}

	s.HandleGMCP("MUDcast.Panic", `{"reason":"doxx"}`)
	panicFrame := hub.waitFrame(t)
	if panicFrame.Code != mudcast.CodePanic {
		t.Fatalf("panic frame code = %q, want %q", panicFrame.Code, mudcast.CodePanic)
	}
	var pp mudcast.PanicPayload
	_ = json.Unmarshal(panicFrame.Data, &pp)
	if pp.Reason != "doxx" {
		t.Fatalf("panic reason = %q, want doxx", pp.Reason)
	}
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.Mask != "blackout" {
		t.Fatalf("panic status = %+v (err=%v)", st, err)
	}

	// This stream paired with allow_clips:true (explicit opt-in).
	// ClipCreated may only follow a true POST save: exactly one POST,
	// no marker frame, and the URL is the constructed clip page for
	// the hub-issued ID — not the old rolling clip.mcast export and
	// not any URL the hub response tried to supply.
	s.HandleGMCP("MUDcast.Clip", `{"title":"Dragon Kill","seconds":30}`)
	var cc mudcastClipCreated
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.ClipCreated")), &cc); err != nil {
		t.Fatalf("decode ClipCreated: %v", err)
	}
	wantClipURL := hub.server.URL + "/clip/" + mockClipID
	if cc.URL != wantClipURL {
		t.Fatalf("clip URL = %q, want %q", cc.URL, wantClipURL)
	}
	if n := hub.clipRequestCount(); n != 1 {
		t.Fatalf("clip POST count = %d, want exactly 1", n)
	}
	if n := hub.countCode(mudcast.CodeMarker); n != 0 {
		t.Fatalf("clip marker frames = %d, want 0 (a marker saves nothing)", n)
	}
	if body := hub.clipRequestBody(t); len(body) != 1 || body["title"] != "Dragon Kill" {
		t.Fatalf("clip POST body = %+v, want title only", body)
	}

	s.HandleGMCP("MUDcast.Stop", ``)
	exitFrame := hub.waitFrame(t)
	if exitFrame.Code != mudcast.CodeExit {
		t.Fatalf("exit frame code = %q, want %q", exitFrame.Code, mudcast.CodeExit)
	}
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.State != "stopped" {
		t.Fatalf("stop status = %+v (err=%v)", st, err)
	}
}

func TestMUDcastIncludePartyChatAndSessionClose(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})

	s := newGMCPSession(t)
	s.EnableGMCP()
	drainQueued(t, s)

	s.HandleGMCP("MUDcast.Start", `{"include_party_chat":true}`)
	waitForGMCP(t, s, "MUDcast.PairCode")
	waitForGMCP(t, s, "MUDcast.Status")

	// include_party_chat:true was sent above, but there is no party
	// lane: party/tell raw text and gsay/tell GMCP never forward.
	// (The field is now simply an ignored unknown field.)
	s.Send("Bob tells the group, 'pulling'\r\n")
	s.Send("Someone tells you, 'private'\r\n")
	s.gmcpChannelText("gsay", "Bob", "Bob tells the group, 'pulling'\r\n")
	s.gmcpChannelText("tell", "Someone", "Someone tells you, 'private'\r\n")

	// Player bytes are intact...
	playerText := string(collectRawText(t, s))
	for _, want := range []string{"pulling", "private"} {
		if !strings.Contains(playerText, want) {
			t.Fatalf("player output missing %q: %q", want, playerText)
		}
	}
	// ...the stream got nothing from them...
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)
	// ...and the stream was live all along (typed positive control).
	captureTypedRoom(s)
	waitTypedRoomFrame(t, hub)

	// Closing the session sends CodeExit{reason:"disconnect"} and closes WS.
	s.CloseSend()
	exitFrame := hub.waitFrameCode(t, mudcast.CodeExit)
	var ep mudcast.ExitPayload
	_ = json.Unmarshal(exitFrame.Data, &ep)
	if ep.Reason != "disconnect" {
		t.Fatalf("exit reason = %q, want disconnect", ep.Reason)
	}
	select {
	case <-hub.closedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("hub WebSocket was not closed after session CloseSend")
	}

	// Closing while pairing cancels the polling goroutine cleanly.
	hub2 := newMockMUDcastHub(t, 100)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub2.server.URL, MinDelaySec: 0})
	s2 := newGMCPSession(t)
	s2.EnableGMCP()
	drainQueued(t, s2)
	s2.HandleGMCP("MUDcast.Pair", `{}`)
	waitForGMCP(t, s2, "MUDcast.PairCode")
	s2.Close()

	// Confirm pairing is no longer active.
	if s2.mudcast.pairing.Load() || s2.mudcast.active.Load() {
		t.Fatal("session Close did not cancel active pairing")
	}
}

func TestMUDcastEd25519Attestation(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })

	pubB64, priv, err := mudcast.GenerateSigningKey()
	if err != nil {
		t.Fatalf("GenerateSigningKey: %v", err)
	}
	rawPub, err := base64.RawURLEncoding.DecodeString(pubB64)
	if err != nil {
		t.Fatalf("decode pubkey: %v", err)
	}
	pub := ed25519.PublicKey(rawPub)
	seedB64 := base64.RawURLEncoding.EncodeToString(priv.Seed())

	// Direct helper tests: empty key -> nil, invalid key -> error, valid key -> verifiable signature.
	if att, err := buildMUDcastAttestation(MUDcastConfig{}, "Walker", mudcast.BroadcasterHuman, 90); err != nil || att != nil {
		t.Fatalf("empty key buildMUDcastAttestation = (%+v, %v), want (nil, nil)", att, err)
	}
	if _, err := buildMUDcastAttestation(MUDcastConfig{SigningKey: "not-a-valid-key"}, "Walker", mudcast.BroadcasterHuman, 90); err == nil {
		t.Fatal("expected error for invalid signing key")
	}
	attDirect, err := buildMUDcastAttestation(MUDcastConfig{
		MUD:        "darkpawns",
		Domain:     "darkpawns.org",
		SigningKey: seedB64,
		SigningKID: "dp-2026-01",
	}, "Walker", mudcast.BroadcasterHuman, 90)
	if err != nil || attDirect == nil {
		t.Fatalf("buildMUDcastAttestation(valid) = (%+v, %v)", attDirect, err)
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(attDirect.Signature)
	if err != nil {
		t.Fatalf("decode direct signature: %v", err)
	}
	if !ed25519.Verify(pub, attDirect.CanonicalBytes(), sigBytes) {
		t.Fatal("ed25519.Verify failed for buildMUDcastAttestation output")
	}

	// Going live posts nothing, even with every consent in place: the
	// Discord destination enabled, the operator's switch on, the broadcaster
	// opted in and the hub's directory already listing the stream. At
	// connect time the stream is inside its delay; the watcher (see
	// mudcast_announce_test.go) has not asked the hub anything yet, and
	// this 90 second stream will not reach its horizon inside this test.
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", "https://discord.com/api/webhooks/123456/test-token")
	notifySvc, err := notify.New(filepath.Join(t.TempDir(), "notify.json"))
	if err != nil {
		t.Fatalf("notify.New: %v", err)
	}
	notifyConfig := notifySvc.View().Config
	notifyConfig.Discord = notify.Destination{Enabled: true, Events: []string{notify.Login}}
	notifyConfig.AnnounceStreamLive = true
	if err := notifySvc.Save(notifyConfig); err != nil {
		t.Fatalf("notifySvc.Save: %v", err)
	}
	// Invalid URL must not enqueue anything.
	notifySvc.PublishStreamLive("Walker", "javascript:alert(1)")
	if got := notifySvc.View().Status[notify.Discord].Queued; got != 0 {
		t.Fatalf("discord queued for invalid URL = %d, want 0", got)
	}

	hub := newMockMUDcastHub(t, 1)
	shortenMUDcastAnnounce(t)
	hub.watchURL = "https://hub.example/?stream=" + hub.streamID
	hub.setDirectory([]mudcast.StreamSummary{{
		StreamID: hub.streamID, State: "live", MUD: "darkpawns",
		BroadcasterType: mudcast.BroadcasterHuman, Character: "Walker",
	}})
	SetMUDcastConfig(MUDcastConfig{
		HubURL:      hub.server.URL,
		PublicURL:   "https://hub.example",
		MinDelaySec: 90,
		PlayURL:     "https://darkpawns.org/play",
		LiveURL:     "https://darkpawns.org/live",
		MUD:         "darkpawns",
		MUDName:     "Dark Pawns",
		Domain:      "darkpawns.org",
		SigningKey:  seedB64,
		SigningKID:  "dp-2026-01",
	})

	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	s.manager.SetNotifications(notifySvc)
	s.EnableGMCP()
	drainQueued(t, s)

	s.HandleGMCP("MUDcast.Pair", `{"title":"Attested Dungeon Run","delay_sec":30,"announce_discord":true}`)
	waitForGMCP(t, s, "MUDcast.PairCode")
	statusJSON := waitForGMCP(t, s, "MUDcast.Status")
	var st mudcastStatus
	if err := json.Unmarshal([]byte(statusJSON), &st); err != nil || st.State != "live" {
		t.Fatalf("unexpected live status: %s (err=%v)", statusJSON, err)
	}

	// Verify hub received a valid Ed25519-signed SessionAttestation in HelloMessage.
	hub.mu.Lock()
	hello := hub.hello
	hub.mu.Unlock()
	if hello == nil || hello.Attestation == nil {
		t.Fatalf("expected non-nil HelloMessage.Attestation, got hello=%+v", hello)
	}
	if hello.Meta.Capabilities.VerifiedMUD {
		t.Fatal("VerifiedMUD self-asserted in hello despite signing; the hub derives verification")
	}
	att := hello.Attestation
	if att.Domain != "darkpawns.org" || att.MUD != "darkpawns" ||
		att.Character != s.player.GetName() || att.BroadcasterType != mudcast.BroadcasterHuman ||
		att.MinDelaySec != 90 || att.KeyID != "dp-2026-01" {
		t.Fatalf("unexpected attestation fields: %+v", att)
	}
	wireSig, err := base64.RawURLEncoding.DecodeString(att.Signature)
	if err != nil {
		t.Fatalf("decode wire attestation signature: %v", err)
	}
	if !ed25519.Verify(pub, att.CanonicalBytes(), wireSig) {
		t.Fatal("ed25519.Verify failed for wire HelloMessage.Attestation")
	}

	// The watcher is up for this stream, and has done nothing: no
	// directory read, nothing queued, well past the shortened first poll.
	time.Sleep(10 * mudcastAnnouncePoll)
	if got := hub.directoryRequestCount(); got != 0 {
		t.Fatalf("the hub's directory was read %d times before the stream's horizon, want 0", got)
	}
	if got := notifySvc.View().Status[notify.Discord].Queued; got != 0 {
		t.Fatalf("discord queued at go-live = %d, want 0: nothing is announced at connect time", got)
	}
	if !notifySvc.StreamLiveEnabled() {
		t.Fatal("the announcement route should be armed for this test")
	}
	done := s.mudcastAnnounceDone()
	if done == nil {
		t.Fatal("the announcement watcher was not started for a fully consented stream")
	}
	s.stopMUDcastInternal("stopped")
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the announcement watcher outlived its stream")
	}
	if got := hub.directoryRequestCount(); got != 0 {
		t.Fatalf("the hub's directory was read %d times for a stream stopped inside its delay, want 0", got)
	}
	if got := notifySvc.View().Status[notify.Discord].Queued; got != 0 {
		t.Fatalf("discord queued for a stream stopped inside its delay = %d, want 0", got)
	}
}

func collectRawText(t *testing.T, s *Session) []byte {
	t.Helper()
	var buf strings.Builder
	for {
		select {
		case raw := <-s.send:
			var msg struct {
				Type string    `json:"type"`
				Data EventData `json:"data"`
			}
			if err := json.Unmarshal(raw, &msg); err == nil && msg.Type == MsgEvent {
				buf.WriteString(msg.Data.Text)
			}
		default:
			return []byte(buf.String())
		}
	}
}

func TestMUDcastDeviceConsentAndSecretHygiene(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })

	// Unattested: consent must report the enforced delay and publish
	// surface truthfully, with no VOD claim.
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 90})
	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("MUDcast.Pair", `{"title":"Consent Run","delay_sec":10,"allow_clips":false}`)
	pairJSON := waitForGMCP(t, s, "MUDcast.PairCode")
	statusJSON := waitForGMCP(t, s, "MUDcast.Status")
	for _, payload := range []string{pairJSON, statusJSON} {
		if strings.Contains(payload, hub.deviceCode) || strings.Contains(payload, hub.accessToken) {
			t.Fatalf("secret leaked to player GMCP: %s", payload)
		}
	}

	hub.mu.Lock()
	req := hub.deviceCodeReq
	hello := hub.hello
	hub.mu.Unlock()
	if req == nil {
		t.Fatal("hub never received a device code request")
	}
	if req.DelaySec != 90 || req.PrivacyMode != mudcast.PrivacyStructural || req.VerifiedMUD || req.AllowClips || req.AllowVOD || !req.GMCP {
		t.Fatalf("device consent = %+v, want delay=90 privacy=structural verified=false clips=false vod=false gmcp=true", *req)
	}
	if req.Character != s.player.GetName() || req.Title != "Consent Run" || req.MUD != "darkpawns" {
		t.Fatalf("device request identity = %+v", *req)
	}
	if hello == nil || hello.Meta.Capabilities.VerifiedMUD || hello.Meta.Retention.AllowClips || hello.Meta.Retention.AllowVOD {
		t.Fatalf("unexpected hello meta: %+v", hello)
	}
	for _, e := range drainQueued(t, s) {
		if strings.Contains(e.payload, hub.deviceCode) || strings.Contains(e.payload, hub.accessToken) {
			t.Fatalf("secret leaked in queued GMCP %s: %s", e.pkg, e.payload)
		}
	}
	s.closeMUDcast()

	// Attested: a valid signing key ships the attestation, but
	// VerifiedMUD is still never self-asserted in either the device
	// consent hint or the stream meta; the hub derives it.
	pubB64, priv, err := mudcast.GenerateSigningKey()
	_ = pubB64
	if err != nil {
		t.Fatalf("GenerateSigningKey: %v", err)
	}
	seedB64 := base64.RawURLEncoding.EncodeToString(priv.Seed())
	hub2 := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub2.server.URL, MinDelaySec: 90, SigningKey: seedB64, SigningKID: "dp-2026-01"})
	s2 := newGMCPSession(t)
	t.Cleanup(s2.closeMUDcast)
	s2.EnableGMCP()
	drainQueued(t, s2)
	s2.HandleGMCP("MUDcast.Pair", `{"delay_sec":10,"allow_clips":true}`)
	waitForGMCP(t, s2, "MUDcast.PairCode")
	waitForGMCP(t, s2, "MUDcast.Status")

	hub2.mu.Lock()
	req2 := hub2.deviceCodeReq
	hello2 := hub2.hello
	hub2.mu.Unlock()
	if req2 == nil || req2.VerifiedMUD || !req2.AllowClips || req2.AllowVOD || req2.DelaySec != 90 || req2.PrivacyMode != mudcast.PrivacyStructural {
		t.Fatalf("attested device consent = %+v, want VerifiedMUD self-asserted never", req2)
	}
	if hello2 == nil || hello2.Attestation == nil || hello2.Meta.Capabilities.VerifiedMUD || !hello2.Meta.Retention.AllowClips || hello2.Meta.Retention.AllowVOD {
		t.Fatalf("unexpected attested hello: %+v", hello2)
	}
}

func TestMUDcastPairingErrorMapping(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	cases := []struct{ tokenErr, wantCode string }{
		{"access_denied", "access_denied"},
		{"expired_token", "expired_token"},
		{"something_unexpected", "pair_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.tokenErr, func(t *testing.T) {
			hub := newMockMUDcastHub(t, 1)
			hub.mu.Lock()
			hub.tokenErr = tc.tokenErr
			hub.errDesc = "hub-description-marker-must-never-reach-player"
			hub.mu.Unlock()
			SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
			s := newGMCPSession(t)
			t.Cleanup(s.closeMUDcast)
			s.EnableGMCP()
			drainQueued(t, s)
			s.HandleGMCP("MUDcast.Pair", `{}`)
			waitForGMCP(t, s, "MUDcast.PairCode")
			errJSON := waitForGMCP(t, s, "MUDcast.Error")
			var mcErr mudcastError
			if err := json.Unmarshal([]byte(errJSON), &mcErr); err != nil {
				t.Fatalf("decode MUDcast.Error: %v", err)
			}
			if mcErr.Code != tc.wantCode {
				t.Fatalf("error code = %q, want %q (payload %s)", mcErr.Code, tc.wantCode, errJSON)
			}
			if strings.Contains(mcErr.Message, "hub-description-marker") || strings.Contains(mcErr.Message, hub.deviceCode) {
				t.Fatalf("hub free text leaked to player: %q", mcErr.Message)
			}
			waitUntilMUDcast(t, "pairing cleared", func() bool {
				return !s.mudcast.pairing.Load() && !s.mudcast.active.Load()
			})
		})
	}
}

const (
	// mudcastHubUnreachable is the whole player-facing text of a failed
	// device-code request: a static string, never the error or hub body.
	mudcastHubUnreachable = "Unable to reach MUDcast hub to start pairing"
	// mudcastHubBodyMarker stands in for hub free text on a failed
	// device-code response.
	mudcastHubBodyMarker = "hub-error-body-marker-must-never-reach-player"
)

// newPairingSession enables GMCP on a fresh session against hub, with the
// pre-pair output drained.
func newPairingSession(t *testing.T, hub *mockMUDcastHub, client *http.Client) *Session {
	t.Helper()
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0, HTTPClient: client})
	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	s.EnableGMCP()
	drainQueued(t, s)
	return s
}

// assertMUDcastError decodes a MUDcast.Error and checks its code, its exact
// message, and that nothing in never rides in the payload.
func assertMUDcastError(t *testing.T, errJSON, wantCode, wantMessage string, never ...string) {
	t.Helper()
	var mcErr mudcastError
	if err := json.Unmarshal([]byte(errJSON), &mcErr); err != nil {
		t.Fatalf("decode MUDcast.Error: %v (payload %s)", err, errJSON)
	}
	if mcErr.Code != wantCode || mcErr.Message != wantMessage {
		t.Fatalf("MUDcast.Error = %+v, want %s %q", mcErr, wantCode, wantMessage)
	}
	for _, marker := range never {
		if strings.Contains(errJSON, marker) {
			t.Fatalf("hub free text or a secret reached the player: %s", errJSON)
		}
	}
}

// assertMUDcastQuiet gives a late report time to land, then fails on any
// GMCP the session queued meanwhile.
func assertMUDcastQuiet(t *testing.T, s *Session) {
	t.Helper()
	time.Sleep(300 * time.Millisecond)
	if pkgs := queuedPackages(t, s); len(pkgs) != 0 {
		t.Fatalf("unexpected GMCP delivered: %v", pkgs)
	}
}

// assertMUDcastPairingReleased checks that no pairing generation is left
// registered and no stream is live.
func assertMUDcastPairingReleased(t *testing.T, s *Session) {
	t.Helper()
	s.mudcast.mu.Lock()
	cancel := s.mudcast.pairCancel
	s.mudcast.mu.Unlock()
	if pairing, active := s.mudcast.pairing.Load(), s.mudcast.active.Load(); pairing || cancel != nil || active {
		t.Fatalf("pairing state not released: pairing=%v cancel installed=%v active=%v", pairing, cancel != nil, active)
	}
}

// waitForGMCPExceptError is waitForGMCP that fails on a MUDcast.Error
// delivered ahead of the wanted package instead of discarding it.
func waitForGMCPExceptError(t *testing.T, s *Session, wantPkg string) string {
	t.Helper()
	deadline := time.After(6 * time.Second)
	for {
		select {
		case raw := <-s.send:
			var msg struct {
				Type string          `json:"type"`
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(raw, &msg); err != nil {
				t.Fatalf("queued message: %v", err)
			}
			if msg.Type != MsgGMCP {
				continue
			}
			var data GMCPData
			if err := json.Unmarshal(msg.Data, &data); err != nil {
				t.Fatalf("GMCP envelope: %v", err)
			}
			switch data.Package {
			case "MUDcast.Error":
				t.Fatalf("MUDcast.Error delivered ahead of %s: %s", wantPkg, data.JSON)
			case wantPkg:
				return data.JSON
			}
		case <-deadline:
			t.Fatalf("timed out waiting for GMCP package %q", wantPkg)
			return ""
		}
	}
}

// A failed device-code request is the one pairing exit that never reaches
// pollMUDcastDevice, so it has no deferred clear to order its player error
// ahead of. A live pairing must hear about the failure.
func TestMUDcastDeviceCodeFailureReportsToPlayer(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, hub *mockMUDcastHub) *http.Client
	}{
		{"hub_error_status", func(_ *testing.T, hub *mockMUDcastHub) *http.Client {
			hub.setDeviceCodeResponse(http.StatusServiceUnavailable, `{"error":"unavailable","message":"`+mudcastHubBodyMarker+`"}`)
			return nil
		}},
		{"connection_refused", func(_ *testing.T, hub *mockMUDcastHub) *http.Client {
			hub.server.Close()
			return nil
		}},
		{"request_timeout", func(t *testing.T, hub *mockMUDcastHub) *http.Client {
			// The request gives up while the pairing context itself stays
			// live: nothing stopped or superseded this pairing, so the
			// failure is still news.
			hub.gateDeviceCode()
			t.Cleanup(hub.releaseDeviceCode)
			return &http.Client{Timeout: 250 * time.Millisecond}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hub := newMockMUDcastHub(t, 1)
			s := newPairingSession(t, hub, tc.setup(t, hub))

			s.HandleGMCP("MUDcast.Pair", `{}`)
			errJSON := waitForGMCP(t, s, "MUDcast.Error")
			assertMUDcastError(t, errJSON, "pair_failed", mudcastHubUnreachable,
				mudcastHubBodyMarker, hub.deviceCode, hub.accessToken)

			// The error is the whole outcome: no pairing code, no live
			// status and no second report follow it.
			waitUntilMUDcast(t, "pairing released", func() bool {
				return !s.mudcast.pairing.Load() && !s.mudcast.active.Load()
			})
			assertMUDcastQuiet(t, s)
			assertMUDcastPairingReleased(t, s)
		})
	}
}

// A pairing that was stopped, superseded or lost its connection while its
// device-code request was in flight must fail silently, and must release
// nothing that belongs to a successor.
func TestMUDcastDeviceCodeFailureStaysSilentWhenRetired(t *testing.T) {
	// startParked pairs and parks the pairing's device-code request at a
	// stalled hub that would refuse it if it ever got to answer.
	startParked := func(t *testing.T, beforePair func(s *Session)) (*mockMUDcastHub, *Session) {
		t.Helper()
		hub := newMockMUDcastHub(t, 1)
		hub.setDeviceCodeResponse(http.StatusServiceUnavailable, mudcastHubBodyMarker)
		hub.gateDeviceCode()
		t.Cleanup(hub.releaseDeviceCode)
		s := newPairingSession(t, hub, nil)
		if beforePair != nil {
			beforePair(s)
		}
		s.HandleGMCP("MUDcast.Pair", `{}`)
		hub.waitDeviceCodeEntered(t)
		return hub, s
	}

	t.Run("stopped", func(t *testing.T) {
		hub, s := startParked(t, nil)
		s.HandleGMCP("MUDcast.Stop", ``)
		hub.waitDeviceCodeAborted(t)
		var st mudcastStatus
		if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.State != "stopped" {
			t.Fatalf("stop status = %+v (err=%v)", st, err)
		}
		assertMUDcastQuiet(t, s)
		assertMUDcastPairingReleased(t, s)
	})

	t.Run("superseded", func(t *testing.T) {
		hub, s := startParked(t, nil)
		// A second pairing retires the first: its request is abandoned
		// and the successor's takes its place at the hub.
		s.HandleGMCP("MUDcast.Pair", `{}`)
		hub.waitDeviceCodeAborted(t)
		hub.waitDeviceCodeEntered(t)
		// The retired pairing released nothing of its successor's: a
		// later stop must still be able to cancel it.
		s.mudcast.mu.Lock()
		pairing, cancel := s.mudcast.pairing.Load(), s.mudcast.pairCancel != nil
		s.mudcast.mu.Unlock()
		if !pairing || !cancel {
			t.Fatalf("retired pairing clobbered its successor: pairing=%v cancel installed=%v", pairing, cancel)
		}
		assertMUDcastQuiet(t, s)

		// The successor still pairs normally.
		hub.setDeviceCodeResponse(0, "")
		hub.releaseDeviceCode()
		waitForGMCPExceptError(t, s, "MUDcast.PairCode")
		var st mudcastStatus
		if err := json.Unmarshal([]byte(waitForGMCPExceptError(t, s, "MUDcast.Status")), &st); err != nil || st.State != "live" {
			t.Fatalf("successor status = %+v (err=%v)", st, err)
		}
		assertMUDcastQuiet(t, s)
		if !s.mudcast.active.Load() {
			t.Fatal("successor stream not active")
		}
	})

	t.Run("connection_context_cancelled", func(t *testing.T) {
		hub, s := startParked(t, func(s *Session) {
			ctx, cancel := context.WithCancel(context.Background())
			s.sessionCtx, s.cancelFunc = ctx, cancel
			t.Cleanup(cancel)
		})
		// The connection context dies before any session cleanup runs, so
		// the generation is still current: only the context half of the
		// guard keeps this failure silent.
		s.cancelFunc()
		hub.waitDeviceCodeAborted(t)
		// Being current, the failure path releases the pairing itself.
		waitUntilMUDcast(t, "pairing released", func() bool { return !s.mudcast.pairing.Load() })
		assertMUDcastQuiet(t, s)
		assertMUDcastPairingReleased(t, s)
	})
}

// Expiry is the control: it reports from inside pollMUDcastDevice, where the
// clear is deferred and so runs after the player error — the ordering the
// device-code path was missing. Both expiry routes are pinned so neither can
// pick up the same silent failure.
func TestMUDcastPairingExpiryReportsToPlayer(t *testing.T) {
	cases := []struct {
		name  string
		setup func(hub *mockMUDcastHub)
	}{
		{"hub_reported", func(hub *mockMUDcastHub) {
			hub.mu.Lock()
			hub.tokenErr = "expired_token"
			hub.errDesc = "hub-description-marker-must-never-reach-player"
			hub.mu.Unlock()
		}},
		{"local_deadline", func(hub *mockMUDcastHub) {
			// The hub only ever says pending: the server's own
			// expires_in deadline has to be the one that reports.
			hub.mu.Lock()
			hub.expiresIn = 1
			hub.interval = 1
			hub.mu.Unlock()
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hub := newMockMUDcastHub(t, 1<<30) // never approves
			tc.setup(hub)
			s := newPairingSession(t, hub, nil)

			s.HandleGMCP("MUDcast.Pair", `{}`)
			waitForGMCP(t, s, "MUDcast.PairCode")
			errJSON := waitForGMCP(t, s, "MUDcast.Error")
			assertMUDcastError(t, errJSON, "expired_token", "MUDcast pairing code expired",
				"hub-description-marker", hub.deviceCode, hub.accessToken)

			waitUntilMUDcast(t, "pairing released", func() bool {
				return !s.mudcast.pairing.Load() && !s.mudcast.active.Load()
			})
			assertMUDcastQuiet(t, s)
			assertMUDcastPairingReleased(t, s)
			hub.mu.Lock()
			hello := hub.hello
			hub.mu.Unlock()
			if hello != nil {
				t.Fatalf("hub received a hello after pairing expired: %+v", hello)
			}
		})
	}
}

func TestMUDcastPanicUnconfirmedFailsClosed(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	shortenMUDcastAckTimeout(t, 2*time.Second)
	hub := newMockMUDcastHub(t, 1)
	hub.mu.Lock()
	hub.panicErr = true // hub actively rejects the purge (non-retryable error ack)
	hub.mu.Unlock()
	s := startLiveMUDcast(t, hub, 0)

	captureTypedRoom(s)
	waitTypedRoomFrame(t, hub)

	s.HandleGMCP("MUDcast.Panic", `{"reason":"doxx-risk"}`)
	// Prompt local blackout is synchronous in the handler, before any ack.
	if !s.mudcast.suppress.Load() {
		t.Fatal("suppress gate was not engaged synchronously on panic")
	}
	s.mudcast.mu.Lock()
	localMask := s.mudcast.mask
	s.mudcast.mu.Unlock()
	if localMask != mudcast.MaskBlackout {
		t.Fatalf("local mask = %q, want blackout immediately on panic", localMask)
	}

	hub.waitFrameCode(t, mudcast.CodePanic)
	var st mudcastStatus
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.State != "live" || st.Mask != mudcast.MaskBlackout {
		t.Fatalf("prompt panic status = %+v (err=%v)", st, err)
	}
	var mcErr mudcastError
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Error")), &mcErr); err != nil || mcErr.Code != "panic_failed" {
		t.Fatalf("unconfirmed panic error = %+v (err=%v)", mcErr, err)
	}
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.State != "stopped" {
		t.Fatalf("teardown status = %+v (err=%v)", st, err)
	}
	if s.mudcast.active.Load() {
		t.Fatal("stream still active after unconfirmed panic teardown")
	}

	before := hub.countCode(mudcast.CodeOutput)
	captureTypedRoom(s) // typed lane: must produce nothing after teardown
	time.Sleep(300 * time.Millisecond)
	if got := hub.countCode(mudcast.CodeOutput); got != before {
		t.Fatalf("output frames after failed panic = %d, want %d", got, before)
	}
}

func TestMUDcastMaskAckGatingAndTimeout(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	shortenMUDcastAckTimeout(t, 600*time.Millisecond)
	hub := newMockMUDcastHub(t, 1)
	hub.mu.Lock()
	hub.noAckStatus = true // hub writes land, but "s" acks never arrive
	hub.mu.Unlock()
	s := startLiveMUDcast(t, hub, 0)

	captureTypedRoom(s)
	waitTypedRoomFrame(t, hub)

	s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
	if !s.mudcast.suppress.Load() {
		t.Fatal("suppress gate was not engaged synchronously on mask request")
	}
	hub.waitFrameCode(t, mudcast.CodeStatus)

	before := hub.countCode(mudcast.CodeOutput)
	captureTypedRoom(s)
	time.Sleep(250 * time.Millisecond)
	if got := hub.countCode(mudcast.CodeOutput); got != before {
		t.Fatalf("output frames while mask unacked = %d, want %d", got, before)
	}

	var mcErr mudcastError
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Error")), &mcErr); err != nil || mcErr.Code != "mask_failed" {
		t.Fatalf("mask timeout error = %+v (err=%v)", mcErr, err)
	}
	var st mudcastStatus
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.State != "stopped" {
		t.Fatalf("mask timeout teardown status = %+v (err=%v)", st, err)
	}
	if s.mudcast.active.Load() {
		t.Fatal("stream still active after unacked mask teardown")
	}
}

func TestMUDcastMaskAckedTransitionsGatePublish(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	s := startLiveMUDcast(t, hub, 0)

	captureTypedRoom(s)
	waitTypedRoomFrame(t, hub)

	s.HandleGMCP("MUDcast.Mask", `{"mode":"blackout"}`)
	hub.waitFrameCode(t, mudcast.CodeStatus)
	var st mudcastStatus
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.Mask != mudcast.MaskBlackout || st.State != "live" {
		t.Fatalf("blackout ack status = %+v (err=%v)", st, err)
	}
	if !s.mudcast.suppress.Load() {
		t.Fatal("suppress must stay engaged under acked blackout")
	}
	before := hub.countCode(mudcast.CodeOutput)
	captureTypedRoom(s)
	time.Sleep(250 * time.Millisecond)
	if got := hub.countCode(mudcast.CodeOutput); got != before {
		t.Fatalf("output frames under blackout = %d, want %d", got, before)
	}

	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	hub.waitFrameCode(t, mudcast.CodeStatus)
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.Mask != mudcast.MaskNone || st.State != "live" {
		t.Fatalf("unmask ack status = %+v (err=%v)", st, err)
	}
	if s.mudcast.suppress.Load() {
		t.Fatal("suppress must clear after acked mask=none")
	}
	captureTypedRoom(s)
	waitTypedRoomFrame(t, hub)
}

func TestMUDcastControlSessionGating(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	s.EnableGMCP()
	drainQueued(t, s)

	// Pairing requires a playing session (menu-active is not playing).
	s.menuActive = true
	s.HandleGMCP("MUDcast.Pair", `{}`)
	var mcErr mudcastError
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Error")), &mcErr); err != nil || mcErr.Code != "unauthenticated" {
		t.Fatalf("menu pair error = %+v (err=%v)", mcErr, err)
	}
	s.menuActive = false
	s.HandleGMCP("MUDcast.Pair", `{}`)
	waitForGMCP(t, s, "MUDcast.PairCode")
	waitForGMCP(t, s, "MUDcast.Status")

	// While not playing: unmask and clip are refused, blackout/panic/stop
	// safety controls still work.
	s.menuActive = true
	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Error")), &mcErr); err != nil || mcErr.Code != "unauthenticated" {
		t.Fatalf("menu unmask error = %+v (err=%v)", mcErr, err)
	}
	s.HandleGMCP("MUDcast.Clip", `{"title":"Nope"}`)
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Error")), &mcErr); err != nil || mcErr.Code != "unauthenticated" {
		t.Fatalf("menu clip error = %+v (err=%v)", mcErr, err)
	}
	s.HandleGMCP("MUDcast.Mask", `{"mode":"blackout"}`)
	hub.waitFrameCode(t, mudcast.CodeStatus)
	var st mudcastStatus
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.Mask != mudcast.MaskBlackout {
		t.Fatalf("menu blackout status = %+v (err=%v)", st, err)
	}
	s.HandleGMCP("MUDcast.Panic", `{"reason":"menu-panic"}`)
	hub.waitFrameCode(t, mudcast.CodePanic)
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.Mask != mudcast.MaskBlackout {
		t.Fatalf("menu panic status = %+v (err=%v)", st, err)
	}
	s.HandleGMCP("MUDcast.Stop", ``)
	hub.waitFrameCode(t, mudcast.CodeExit)
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.State != "stopped" {
		t.Fatalf("menu stop status = %+v (err=%v)", st, err)
	}
	s.menuActive = false
}

func TestMUDcastDisconnectAndRepair(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	s := startLiveMUDcast(t, hub, 0)

	captureTypedRoom(s)
	waitTypedRoomFrame(t, hub)

	hub.killConn()
	var st mudcastStatus
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.State != "stopped" {
		t.Fatalf("disconnect status = %+v (err=%v)", st, err)
	}
	var mcErr mudcastError
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Error")), &mcErr); err != nil || mcErr.Code != "disconnected" {
		t.Fatalf("disconnect error = %+v (err=%v)", mcErr, err)
	}
	if s.mudcast.active.Load() {
		t.Fatal("stream still active after hub disconnect")
	}
	before := hub.countCode(mudcast.CodeOutput)
	captureTypedRoom(s)
	time.Sleep(250 * time.Millisecond)
	if got := hub.countCode(mudcast.CodeOutput); got != before {
		t.Fatalf("output frames after disconnect = %d, want %d", got, before)
	}

	// A fresh pairing after disconnect goes live on a new ingest conn.
	s.HandleGMCP("MUDcast.Pair", `{}`)
	waitForGMCP(t, s, "MUDcast.PairCode")
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.State != "live" {
		t.Fatalf("repair status = %+v (err=%v)", st, err)
	}
	captureTypedRoom(s)
	waitTypedRoomFrame(t, hub)
}

func TestMUDcastStopNoOutputAfterExit(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	s := startLiveMUDcast(t, hub, 0)

	for range 40 {
		captureTypedRoom(s)
	}
	s.HandleGMCP("MUDcast.Stop", ``)
	hub.waitFrameCode(t, mudcast.CodeExit)
	var st mudcastStatus
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Status")), &st); err != nil || st.State != "stopped" {
		t.Fatalf("stop status = %+v (err=%v)", st, err)
	}
	time.Sleep(300 * time.Millisecond)

	frames := hub.framesSnapshot()
	exitAt := -1
	for i, f := range frames {
		if f.Code == mudcast.CodeExit {
			exitAt = i
			break
		}
	}
	if exitAt < 0 {
		t.Fatalf("no exit frame in hub frames %v", frames)
	}
	for _, f := range frames[exitAt+1:] {
		if f.Code == mudcast.CodeOutput {
			t.Fatalf("output frame published after exit: %+v", f)
		}
	}
	if s.mudcast.active.Load() {
		t.Fatal("stream still active after stop")
	}
}

func waitMUDcastErrorCode(t *testing.T, s *Session, want string) {
	t.Helper()
	var mcErr mudcastError
	if err := json.Unmarshal([]byte(waitForGMCP(t, s, "MUDcast.Error")), &mcErr); err != nil || mcErr.Code != want {
		t.Fatalf("MUDcast.Error = %+v (err=%v), want code %q", mcErr, err, want)
	}
}

func queuedPackages(t *testing.T, s *Session) []string {
	t.Helper()
	var pkgs []string
	for _, e := range drainQueued(t, s) {
		if e.kind == MsgGMCP {
			pkgs = append(pkgs, e.pkg)
		}
	}
	return pkgs
}

func TestMUDcastClipRequiresExplicitOptIn(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	// `{}` pair payload: clips default off at pairing.
	s := startLiveMUDcast(t, hub, 0)

	hub.mu.Lock()
	req := hub.deviceCodeReq
	hello := hub.hello
	hub.mu.Unlock()
	if req == nil || req.AllowClips {
		t.Fatalf("device request AllowClips = %+v, want false by default", req)
	}
	if hello == nil || hello.Meta.Retention.AllowClips {
		t.Fatalf("hello Retention.AllowClips = %+v, want false by default", hello)
	}

	s.HandleGMCP("MUDcast.Clip", `{"title":"Nope","seconds":30}`)
	waitMUDcastErrorCode(t, s, "clips_disabled")
	if n := hub.clipRequestCount(); n != 0 {
		t.Fatalf("clip POSTs = %d, want 0 without opt-in", n)
	}
	if n := hub.countCode(mudcast.CodeMarker); n != 0 {
		t.Fatalf("clip marker frames = %d, want 0", n)
	}

	// Stream is still live: typed positive proves the refusal above
	// was consent, not a dead stream.
	captureTypedRoom(s)
	waitTypedRoomFrame(t, hub)
}

func TestMUDcastClipHubFailureReportsNoClipCreated(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	s := startLiveMUDcastPair(t, hub, 0, `{"allow_clips":true}`)
	hub.setClipStatus(http.StatusForbidden)

	s.HandleGMCP("MUDcast.Clip", `{"title":"Refused","seconds":30}`)
	waitMUDcastErrorCode(t, s, "clip_failed")
	if n := hub.clipRequestCount(); n != 1 {
		t.Fatalf("clip POSTs = %d, want exactly 1 attempt (no retry)", n)
	}
	for _, pkg := range queuedPackages(t, s) {
		if pkg == "MUDcast.ClipCreated" {
			t.Fatal("ClipCreated delivered after a failed hub save")
		}
	}
	if n := hub.countCode(mudcast.CodeMarker); n != 0 {
		t.Fatalf("clip marker frames = %d, want 0", n)
	}
}

func TestMUDcastClipInvalidSecondsMakesNoRequest(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	s := startLiveMUDcastPair(t, hub, 0, `{"allow_clips":true}`)

	for _, payload := range []string{
		`{"title":"Too Long","seconds":3601}`,
		`{"title":"Negative","seconds":-5}`,
	} {
		s.HandleGMCP("MUDcast.Clip", payload)
		waitMUDcastErrorCode(t, s, "clip_failed")
	}
	if n := hub.clipRequestCount(); n != 0 {
		t.Fatalf("clip POSTs = %d, want 0 for invalid offered seconds", n)
	}
}

func TestMUDcastClipDoesNotBlockPanicAndStopCancelsIt(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	s := startLiveMUDcastPair(t, hub, 0, `{"allow_clips":true}`)
	hub.blockClips()
	t.Cleanup(hub.releaseClips)

	s.HandleGMCP("MUDcast.Clip", `{"title":"Slow Save","seconds":30}`)
	hub.waitClipEntered(t) // hub save is now in flight and blocked

	// Panic must reach the hub while the save is still blocked: the
	// HTTP request runs off the emit loop and cannot delay it.
	start := time.Now()
	s.HandleGMCP("MUDcast.Panic", `{"reason":"slow-clip"}`)
	hub.waitFrameCode(t, mudcast.CodePanic)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("panic took %v behind a blocked clip save", elapsed)
	}
	if !s.mudcast.suppress.Load() {
		t.Fatal("suppress gate not engaged on panic")
	}

	// Stop cancels the in-flight save; releasing the hub afterwards
	// must deliver nothing stale to the player.
	s.HandleGMCP("MUDcast.Stop", ``)
	hub.waitFrameCode(t, mudcast.CodeExit)
	hub.releaseClips()
	time.Sleep(400 * time.Millisecond)
	for _, pkg := range queuedPackages(t, s) {
		if pkg == "MUDcast.ClipCreated" {
			t.Fatal("stale ClipCreated delivered after stop cancelled the save")
		}
	}
	if n := hub.clipRequestCount(); n != 1 {
		t.Fatalf("clip POSTs = %d, want 1", n)
	}
	if n := hub.countCode(mudcast.CodeMarker); n != 0 {
		t.Fatalf("clip marker frames = %d, want 0", n)
	}
}

// A panic accepted before stop must still reach the hub, ahead of the exit
// frame. The emit loop is held inside an unmask item (on Manager.mu) so panic and
// stop are both pending when it resumes; no timing decides the outcome.
func TestMUDcastStopDoesNotDropAcceptedPanic(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	s := startLiveMUDcast(t, hub, 0)

	s.manager.mu.Lock()
	unlock := sync.OnceFunc(s.manager.mu.Unlock)
	defer unlock()

	s.mudcast.mu.Lock()
	queue, panicCh := s.mudcast.emitQueue, s.mudcast.panicCh
	s.mudcast.mu.Unlock()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out: %s", what)
			}
		}
	}
	// An unmask item always reads Manager.mu, even once panic sets suppress.
	queue <- mudcastEmitItem{kind: mudcastEmitMask, mode: mudcast.MaskNone}
	waitFor("emit loop takes the held item", func() bool { return len(queue) == 0 })

	// The handler's own status send also needs Manager.mu, so it returns
	// only after unlock.
	panicked := make(chan struct{})
	go func() {
		defer close(panicked)
		s.handleMUDcastPanic(`{"reason":"then-stop"}`)
	}()
	waitFor("panic accepted", func() bool { return len(panicCh) == 1 })
	s.stopMUDcastInternal("stopped")
	unlock()
	<-panicked

	hub.waitFrameCode(t, mudcast.CodeExit)
	var codes []string
	for _, f := range hub.framesSnapshot() {
		codes = append(codes, f.Code)
	}
	// The held unmask is written first ("s"), then the accepted panic.
	if want := []string{mudcast.CodeStatus, mudcast.CodePanic, mudcast.CodeExit}; !slices.Equal(codes, want) {
		t.Fatalf("frame codes = %v, want %v", codes, want)
	}
}

// A hub that never acks the purge must not keep stop from sending the exit.
func TestMUDcastStopBoundedWhilePanicUnacked(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	hub.mu.Lock()
	hub.noAckPanic = true
	hub.mu.Unlock()
	s := startLiveMUDcast(t, hub, 0)

	s.HandleGMCP("MUDcast.Panic", `{"reason":"never-acked"}`)
	hub.waitFrameCode(t, mudcast.CodePanic)
	s.HandleGMCP("MUDcast.Stop", ``)
	hub.waitFrameCode(t, mudcast.CodeExit) // fails after 5s, under mudcastAckTimeout
}

func TestMUDcastSigningFailureFailsClosed(t *testing.T) {
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	hub := newMockMUDcastHub(t, 1)
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0, SigningKey: "not-a-valid-key"})
	s := newGMCPSession(t)
	t.Cleanup(s.closeMUDcast)
	s.EnableGMCP()
	drainQueued(t, s)

	s.HandleGMCP("MUDcast.Pair", `{}`)
	waitForGMCP(t, s, "MUDcast.PairCode")
	waitMUDcastErrorCode(t, s, "pair_failed")

	hub.mu.Lock()
	hello := hub.hello
	hub.mu.Unlock()
	if hello != nil {
		t.Fatalf("hub received a hello despite signing failure: %+v", hello)
	}
	if s.mudcast.active.Load() {
		t.Fatal("stream active after signing failure; must fail closed")
	}
	for _, pkg := range queuedPackages(t, s) {
		if pkg == "MUDcast.Status" {
			t.Fatal("live status delivered despite signing failure")
		}
	}
}

func TestMUDcastEnqueueDroppedWhileSuppressActive(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	s := startLiveMUDcast(t, hub, 0)

	// Capture while suppress is active (e.g. a mask change is
	// unacked): the funnel drops it, so clearing suppress afterwards
	// cannot publish it stale.
	s.mudcast.suppress.Store(true)
	s.enqueueMUDcast(mudcastEmitItem{kind: mudcastEmitText, text: "stale under suppress\r\n"})
	captureTypedRoom(s)
	s.mudcast.suppress.Store(false)
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)

	// Fresh typed capture after the gate clears flows normally.
	captureTypedRoom(s)
	waitTypedRoomFrame(t, hub)
}
