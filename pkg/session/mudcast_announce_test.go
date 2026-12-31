package session

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/notify"
)

// shortenMUDcastAnnounce makes the watcher's timings test-sized. The
// production values are in mudcast_announce.go.
func shortenMUDcastAnnounce(t *testing.T) {
	t.Helper()
	margin, poll, pollMax, timeout := mudcastAnnounceMargin, mudcastAnnouncePoll, mudcastAnnouncePollMax, mudcastAnnounceTimeout
	t.Cleanup(func() {
		mudcastAnnounceMargin, mudcastAnnouncePoll, mudcastAnnouncePollMax, mudcastAnnounceTimeout = margin, poll, pollMax, timeout
	})
	mudcastAnnounceMargin, mudcastAnnouncePoll, mudcastAnnouncePollMax, mudcastAnnounceTimeout = 100*time.Millisecond, 20*time.Millisecond, 40*time.Millisecond, 2*time.Second
}

func shortenMUDcastAnnounceWindow(t *testing.T, window time.Duration) {
	t.Helper()
	previous := mudcastAnnounceWindow
	t.Cleanup(func() { mudcastAnnounceWindow = previous })
	mudcastAnnounceWindow = window
}

// mudcastAnnounceDone is closed when this session's announcement watcher
// exits; nil when none was started for the current stream.
func (s *Session) mudcastAnnounceDone() <-chan struct{} {
	s.mudcast.mu.Lock()
	defer s.mudcast.mu.Unlock()
	return s.mudcast.announceDone
}

// serveDirectory is the mock hub's public directory: GET /v1/streams answers
// exactly what the test published, with no notion of a clock. A test that
// wants the stream listed lists it; one that wants it still inside the
// delay leaves it out.
func (h *mockMUDcastHub) serveDirectory(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.directoryRequests++
	h.directoryHeaders = r.Header.Clone()
	listing := append([]mudcast.StreamSummary(nil), h.directory...)
	status := h.directoryStatus
	h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	_ = json.NewEncoder(w).Encode(listing)
}

func (h *mockMUDcastHub) setDirectory(listing []mudcast.StreamSummary) {
	h.mu.Lock()
	h.directory = listing
	h.mu.Unlock()
}

func (h *mockMUDcastHub) directoryRequestCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.directoryRequests
}

// directoryEntry is the stream this server produces, as the reference hub
// would list it once it is publicly watchable.
func directoryEntry(h *mockMUDcastHub, character string) mudcast.StreamSummary {
	return mudcast.StreamSummary{
		StreamID:        h.streamID,
		Title:           "anything at all <@everyone>",
		MUD:             "darkpawns",
		MUDName:         "Dark Pawns",
		Broadcaster:     "walker-stream",
		BroadcasterType: mudcast.BroadcasterHuman,
		Character:       character,
		State:           "live",
		EffectiveDelay:  0,
	}
}

// announceRig is a live, fully consented stream on a session whose manager
// carries a real notify service (no workers: jobs queue, nothing is sent).
type announceRig struct {
	hub    *mockMUDcastHub
	svc    *notify.Service
	s      *Session
	stream string
	public string
	// pairError is the MUDcast.Error payload that ended a pairing the rig
	// asked the hub to refuse; empty for a stream that went live.
	pairError string
}

type announceOptions struct {
	pair            string
	operatorConsent bool
	publicURL       string
	hubWatchURL     string
	// pairingError makes the mock hub end the device-code poll with that
	// RFC 8628 error code, so the stream never goes live.
	pairingError string
	// floor is the server's deployment delay floor (MinDelaySec).
	floor int
	// hubDelay is the effective delay the hub reports in its welcome,
	// whatever the stream asked for.
	hubDelay *int
}

func startAnnounceStream(t *testing.T, opts announceOptions) *announceRig {
	t.Helper()
	shortenMUDcastAnnounce(t)
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", "https://discord.com/api/webhooks/123456/test-token")
	svc, err := notify.New(filepath.Join(t.TempDir(), "notify.json"))
	if err != nil {
		t.Fatalf("notify.New: %v", err)
	}
	c := svc.View().Config
	c.Discord = notify.Destination{Enabled: true, Events: []string{notify.Login}}
	c.AnnounceStreamLive = opts.operatorConsent
	if err := svc.Save(c); err != nil {
		t.Fatalf("notify save: %v", err)
	}

	hub := newMockMUDcastHub(t, 1)
	public := opts.publicURL
	if public == "" {
		public = "https://hub.example"
	}
	watch := opts.hubWatchURL
	if watch == "" {
		watch = public + "/?stream=" + hub.streamID
	}
	hub.mu.Lock()
	hub.watchURL = watch
	hub.delayReport = opts.hubDelay
	if opts.pairingError != "" {
		hub.tokenErr = opts.pairingError
	}
	hub.mu.Unlock()
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, PublicURL: public, MinDelaySec: opts.floor, MUDName: "Dark Pawns"})

	s := newGMCPSession(t)
	// Stop the stream at the end, then wait for its watcher: it reads the
	// timing vars and the publish call that earlier cleanups restore.
	t.Cleanup(func() {
		done := s.mudcastAnnounceDone()
		s.closeMUDcast()
		if done != nil {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("the announcement watcher outlived its stream")
			}
		}
	})
	s.manager.SetNotifications(svc)
	s.EnableGMCP()
	drainQueued(t, s)
	pair := opts.pair
	if pair == "" {
		pair = `{"announce_discord":true}`
	}
	s.HandleGMCP("MUDcast.Pair", pair)
	waitForGMCP(t, s, "MUDcast.PairCode")
	rig := &announceRig{hub: hub, svc: svc, s: s, stream: hub.streamID, public: public}
	if opts.pairingError != "" {
		rig.pairError = waitForGMCP(t, s, "MUDcast.Error")
		waitUntilMUDcast(t, "the refused pairing to be released", func() bool {
			return !s.mudcast.pairing.Load() && !s.mudcast.active.Load()
		})
		return rig
	}
	statusJSON := waitForGMCP(t, s, "MUDcast.Status")
	var st mudcastStatus
	if err := json.Unmarshal([]byte(statusJSON), &st); err != nil || st.State != "live" {
		t.Fatalf("stream did not go live: %s (err=%v)", statusJSON, err)
	}
	return rig
}

func (r *announceRig) listStream() {
	r.hub.setDirectory([]mudcast.StreamSummary{directoryEntry(r.hub, r.s.player.GetName())})
}

func (r *announceRig) discordStatus(t *testing.T) notify.Status {
	t.Helper()
	return r.svc.View().Status[notify.Discord]
}

func (r *announceRig) waitStreamLive(t *testing.T, want uint64) notify.Status {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := r.discordStatus(t)
		if st.StreamLive == want {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	st := r.discordStatus(t)
	t.Fatalf("stream_live = %d, want %d (status %+v)", st.StreamLive, want, st)
	return st
}

// assertSilent gives the watcher several polls and the queue a settle, then
// requires that nothing reached Discord.
func (r *announceRig) assertSilent(t *testing.T, why string) {
	t.Helper()
	time.Sleep(15 * mudcastAnnouncePoll)
	if st := r.discordStatus(t); st.Queued != 0 || st.StreamLive != 0 || st.StreamLiveSuppressed != 0 {
		t.Fatalf("Discord received something %s: %+v", why, st)
	}
}

func (r *announceRig) waitWatcherDone(t *testing.T) {
	t.Helper()
	done := r.waitWatcherStarted(t)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the announcement watcher did not exit")
	}
}

// waitWatcherStarted waits for this stream's watcher to be up and returns
// the channel it closes on exit. The watcher is attached before the live
// status is sent, so this returns at once; the wait is here so that a loaded
// machine cannot report its own scheduling as a missing watcher.
func (r *announceRig) waitWatcherStarted(t *testing.T) <-chan struct{} {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if done := r.s.mudcastAnnounceDone(); done != nil {
			return done
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no announcement watcher was started for a fully consented stream")
	return nil
}

// setMask requests a mask change and waits for the hub's confirmation, as
// the session records it. Status frames are not used: a second request
// supersedes the first before the hub answers it, and only the last is
// reported.
func (r *announceRig) setMask(t *testing.T, mode string) {
	t.Helper()
	r.s.HandleGMCP("MUDcast.Mask", `{"mode":"`+mode+`"}`)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.s.mudcast.mu.Lock()
		confirmed := r.s.mudcast.mask
		r.s.mudcast.mu.Unlock()
		if confirmed == mode {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("mask %s was not confirmed", mode)
}

// setInvisLevel writes under the lock the watcher reads the level with.
func (r *announceRig) setInvisLevel(level int) {
	r.s.mudcast.mu.Lock()
	defer r.s.mudcast.mu.Unlock()
	r.s.player.SetInvisLevel(level)
}

// producerGone reads the producer under the lock the emit loop detaches it.
func (r *announceRig) producerGone() bool {
	r.s.mudcast.mu.Lock()
	defer r.s.mudcast.mu.Unlock()
	return r.s.mudcast.producer == nil
}

// streamLiveAt is when the hub accepted the stream on the server clock, as
// the watcher counts from it: the bound a horizon test measures against.
func (r *announceRig) streamLiveAt() time.Time {
	r.s.mudcast.mu.Lock()
	defer r.s.mudcast.mu.Unlock()
	return r.s.mudcast.liveAt
}

// captureAnnouncements replaces the publish call for one test and returns
// everything the watcher hands over: the name and the link, in order.
func captureAnnouncements(t *testing.T) (captured <-chan [2]string, published *atomic.Int32) {
	t.Helper()
	ch := make(chan [2]string, 16)
	count := &atomic.Int32{}
	previous := publishMUDcastAnnounce
	t.Cleanup(func() { publishMUDcastAnnounce = previous })
	publishMUDcastAnnounce = func(svc *notify.Service, name, link string) bool {
		// Never block: the call runs under the session's MUDcast lock, so a
		// watcher that publishes without end has to fail the test on its
		// count, not hang it on a full channel while holding that lock.
		select {
		case ch <- [2]string{name, link}:
		default:
		}
		count.Add(1)
		return svc != nil
	}
	return ch, count
}

// assertNotHandedOver requires that the watcher handed nothing to the
// routing. assertSilent sees a real service only: a test that replaced the
// publish call has to look at what the replacement received, or a watcher
// that announces without evidence would stay green behind it.
func assertNotHandedOver(t *testing.T, captured <-chan [2]string, why string) {
	t.Helper()
	select {
	case got := <-captured:
		t.Fatalf("the watcher handed an announcement to the routing %s: %v", why, got)
	default:
	}
}

// The evidence-gated path: the stream goes live, nothing happens until the
// hub's directory lists it, then exactly one announcement carries the public
// character name and the link built from the configured public hub base.
func TestMUDcastAnnounceAfterDirectoryListsStream(t *testing.T) {
	captured, published := captureAnnouncements(t)
	r := startAnnounceStream(t, announceOptions{operatorConsent: true})
	r.assertSilent(t, "while the directory did not list the stream")
	assertNotHandedOver(t, captured, "before the directory listed the stream")
	if got := published.Load(); got != 0 {
		t.Fatalf("the watcher handed over %d announcements before the directory listed the stream", got)
	}
	if got := r.hub.directoryRequestCount(); got == 0 {
		t.Fatal("the watcher never read the hub's directory")
	}
	// Every directory read is an anonymous GET of the public listing.
	r.hub.mu.Lock()
	headers := r.hub.directoryHeaders
	r.hub.mu.Unlock()
	if headers.Get("Authorization") != "" || headers.Get("Cookie") != "" || headers.Get("Origin") != "" {
		t.Fatalf("a directory request carried server credentials: %v", headers)
	}

	r.listStream()
	select {
	case got := <-captured:
		if got[0] != r.s.player.GetName() {
			t.Fatalf("announced name %q, want the public character %q", got[0], r.s.player.GetName())
		}
		want := r.public + "/?stream=" + r.stream
		if got[1] != want {
			t.Fatalf("announced link %q, want %q", got[1], want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the listed stream was not announced")
	}
	r.waitWatcherDone(t)
	time.Sleep(10 * mudcastAnnouncePoll)
	if got := published.Load(); got != 1 {
		t.Fatalf("the stream was published %d times, want exactly 1", got)
	}
}

// The local horizon is a lower bound the watcher never steps before, even
// with the directory already listing the stream: inside the delay the hub
// is not asked, and nothing is queued.
func TestMUDcastAnnounceWaitsForHorizon(t *testing.T) {
	captured, published := captureAnnouncements(t)
	r := startAnnounceStream(t, announceOptions{operatorConsent: true, pair: `{"announce_discord":true,"delay_sec":2}`})
	if st := r.s.mudcastEffectiveDelay(); st != 2 {
		t.Fatalf("effective delay = %d, want 2", st)
	}
	r.listStream()
	liveAt := r.streamLiveAt()
	time.Sleep(1500 * time.Millisecond)
	if got := r.hub.directoryRequestCount(); got != 0 {
		t.Fatalf("the directory was read %d times inside the stream's delay, want 0", got)
	}
	assertNotHandedOver(t, captured, "inside the delay")
	if got := published.Load(); got != 0 {
		t.Fatalf("the watcher handed over %d announcements inside the delay", got)
	}
	// Past the horizon and the margin, the listed stream is announced.
	select {
	case <-captured:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream was not announced after its horizon")
	}
	if early := liveAt.Add(2*time.Second + mudcastAnnounceMargin - 20*time.Millisecond); time.Now().Before(early) {
		t.Fatalf("announced at %v, not before %v", time.Now(), early)
	}
	if got := r.hub.directoryRequestCount(); got != 1 {
		t.Fatalf("the directory was read %d times for a stream listed on the first read, want 1", got)
	}
}

// The local horizon counts from the hub-confirmed delay, and never from less
// than the floor the stream was held to at pairing. A hub answering a
// smaller delay than the one this server signed for the stream does not move
// the announcement ahead of the operator's floor.
func TestMUDcastAnnounceHorizonNeverBelowTheFloor(t *testing.T) {
	captured, published := captureAnnouncements(t)
	zero := 0
	r := startAnnounceStream(t, announceOptions{operatorConsent: true, floor: 2, hubDelay: &zero})
	if got := r.s.mudcastEffectiveDelay(); got != 0 {
		t.Fatalf("control: the hub-confirmed delay is %d, want the 0 the hub reported", got)
	}
	r.listStream()
	liveAt := r.streamLiveAt()
	time.Sleep(1500 * time.Millisecond)
	if got := r.hub.directoryRequestCount(); got != 0 {
		t.Fatalf("the directory was read %d times inside the floor, want 0", got)
	}
	assertNotHandedOver(t, captured, "inside the floor")
	if got := published.Load(); got != 0 {
		t.Fatalf("the watcher handed over %d announcements inside the floor", got)
	}
	select {
	case <-captured:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream was not announced after the floor")
	}
	if early := liveAt.Add(2*time.Second + mudcastAnnounceMargin - 20*time.Millisecond); time.Now().Before(early) {
		t.Fatalf("announced at %v, not before %v", time.Now(), early)
	}
	r.waitWatcherDone(t)
}

// Both consents are required, and neither is inferred: a client that does
// not opt in, one that opts out, an operator route that is off or that
// could not deliver. In each case no watcher starts, the hub's directory is
// never read, and the listed stream is not announced.
func TestMUDcastAnnounceRequiresBilateralConsent(t *testing.T) {
	for name, opts := range map[string]announceOptions{
		"client predates the switch":        {operatorConsent: true, pair: `{}`},
		"client opted out":                  {operatorConsent: true, pair: `{"announce_discord":false}`},
		"client opted in, operator did not": {pair: `{"announce_discord":true}`, operatorConsent: false},
	} {
		t.Run(name, func(t *testing.T) {
			r := startAnnounceStream(t, opts)
			if done := r.s.mudcastAnnounceDone(); done != nil {
				t.Fatal("an announcement watcher started without both consents")
			}
			r.listStream()
			time.Sleep(15 * mudcastAnnouncePoll)
			if got := r.hub.directoryRequestCount(); got != 0 {
				t.Fatalf("the directory was read %d times without both consents, want 0", got)
			}
			r.assertSilent(t, "without both consents")
		})
	}
	// The operator's destination switched off: no route, no watcher, even
	// with the switch left on.
	r := startAnnounceStream(t, announceOptions{operatorConsent: true})
	if r.s.mudcastAnnounceDone() == nil {
		t.Fatal("control: the fully consented stream started no watcher")
	}
	c := r.svc.View().Config
	c.Discord.Enabled = false
	c.AnnounceStreamLive = false
	if err := r.svc.Save(c); err != nil {
		t.Fatal(err)
	}
	c.AnnounceStreamLive = true
	if err := r.svc.Save(c); err == nil {
		t.Fatal("control: consent was saved on a disabled destination")
	}
}

// The directory must show this stream, live, as this character's human
// stream on this MUD. Anything else is not evidence.
func TestMUDcastAnnounceRejectsUnrelatedDirectoryEntries(t *testing.T) {
	base := func(h *mockMUDcastHub) mudcast.StreamSummary {
		return directoryEntry(h, "Walker")
	}
	cases := map[string]func(h *mockMUDcastHub, e *mudcast.StreamSummary) []mudcast.StreamSummary{
		"not listed": func(h *mockMUDcastHub, e *mudcast.StreamSummary) []mudcast.StreamSummary { return nil },
		"listed as reconnecting": func(h *mockMUDcastHub, e *mudcast.StreamSummary) []mudcast.StreamSummary {
			e.State = "reconnecting"
			return []mudcast.StreamSummary{*e}
		},
		"listed as ended": func(h *mockMUDcastHub, e *mudcast.StreamSummary) []mudcast.StreamSummary {
			e.State = "ended"
			return []mudcast.StreamSummary{*e}
		},
		"listed as starting": func(h *mockMUDcastHub, e *mudcast.StreamSummary) []mudcast.StreamSummary {
			e.State = "starting"
			return []mudcast.StreamSummary{*e}
		},
		"no state": func(h *mockMUDcastHub, e *mudcast.StreamSummary) []mudcast.StreamSummary {
			e.State = ""
			return []mudcast.StreamSummary{*e}
		},
		"another character": func(h *mockMUDcastHub, e *mudcast.StreamSummary) []mudcast.StreamSummary {
			e.Character = "Avery"
			return []mudcast.StreamSummary{*e}
		},
		"another MUD": func(h *mockMUDcastHub, e *mudcast.StreamSummary) []mudcast.StreamSummary {
			e.MUD = "elsewhere"
			return []mudcast.StreamSummary{*e}
		},
		"an AI stream": func(h *mockMUDcastHub, e *mudcast.StreamSummary) []mudcast.StreamSummary {
			e.BroadcasterType = "ai"
			return []mudcast.StreamSummary{*e}
		},
		"listed twice": func(h *mockMUDcastHub, e *mudcast.StreamSummary) []mudcast.StreamSummary {
			return []mudcast.StreamSummary{*e, *e}
		},
		"shadowed by a second entry": func(h *mockMUDcastHub, e *mudcast.StreamSummary) []mudcast.StreamSummary {
			other := *e
			other.State = "ended"
			return []mudcast.StreamSummary{*e, other}
		},
	}
	for name, listing := range cases {
		t.Run(name, func(t *testing.T) {
			shortenMUDcastAnnounceWindow(t, 500*time.Millisecond)
			r := startAnnounceStream(t, announceOptions{operatorConsent: true})
			entry := base(r.hub)
			r.hub.setDirectory(listing(r.hub, &entry))
			r.waitWatcherDone(t)
			if st := r.discordStatus(t); st.StreamLive != 0 || st.Queued != 0 {
				t.Fatalf("announced from a directory entry that is not this live stream: %+v", st)
			}
			if got := r.hub.directoryRequestCount(); got == 0 {
				t.Fatal("the watcher never read the directory")
			}
		})
	}
}

// A stream that is masked when the directory lists it is not announced
// while masked; it is announced once the hub confirms the mask is off. A
// blackout, by mask or by panic, ends the stream's announcement for good.
func TestMUDcastAnnounceMaskBlackoutAndPanic(t *testing.T) {
	t.Run("map mask holds, unmask announces", func(t *testing.T) {
		captured, published := captureAnnouncements(t)
		r := startAnnounceStream(t, announceOptions{operatorConsent: true})
		r.setMask(t, mudcast.MaskMap)
		r.listStream()
		time.Sleep(15 * mudcastAnnouncePoll)
		if got := published.Load(); got != 0 {
			t.Fatalf("announced while masked %d times", got)
		}
		r.setMask(t, mudcast.MaskNone)
		select {
		case <-captured:
		case <-time.After(5 * time.Second):
			t.Fatal("not announced after the mask was lifted")
		}
		r.waitWatcherDone(t)
	})
	t.Run("blackout mask is final", func(t *testing.T) {
		_, published := captureAnnouncements(t)
		r := startAnnounceStream(t, announceOptions{operatorConsent: true})
		r.setMask(t, mudcast.MaskBlackout)
		r.setMask(t, mudcast.MaskNone)
		r.listStream()
		r.waitWatcherDone(t)
		time.Sleep(10 * mudcastAnnouncePoll)
		if got := published.Load(); got != 0 {
			t.Fatalf("announced a stream that had blacked out, %d times", got)
		}
	})
	t.Run("panic is final", func(t *testing.T) {
		_, published := captureAnnouncements(t)
		r := startAnnounceStream(t, announceOptions{operatorConsent: true})
		r.s.HandleGMCP("MUDcast.Panic", `{}`)
		r.setMask(t, mudcast.MaskNone)
		r.listStream()
		r.waitWatcherDone(t)
		time.Sleep(10 * mudcastAnnouncePoll)
		if got := published.Load(); got != 0 {
			t.Fatalf("announced a stream after its panic, %d times", got)
		}
	})
}

// A stop, a disconnect or a superseding pairing inside the delay ends the
// watcher with nothing announced and, for a stop inside the delay, without
// the hub having been asked.
func TestMUDcastAnnounceStoppedStreamQueuesNothing(t *testing.T) {
	for name, stop := range map[string]func(t *testing.T, r *announceRig){
		"stopped by the player": func(t *testing.T, r *announceRig) { r.s.HandleGMCP("MUDcast.Stop", `{}`) },
		"session closed":        func(t *testing.T, r *announceRig) { r.s.closeMUDcast() },
		"pairing restarted":     func(t *testing.T, r *announceRig) { r.s.stopMUDcastInternal("restarted") },
	} {
		t.Run(name, func(t *testing.T) {
			r := startAnnounceStream(t, announceOptions{operatorConsent: true, pair: `{"announce_discord":true,"delay_sec":2}`})
			done := r.waitWatcherStarted(t)
			r.listStream()
			time.Sleep(150 * time.Millisecond)
			stop(t, r)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the watcher outlived its stream")
			}
			if got := r.hub.directoryRequestCount(); got != 0 {
				t.Fatalf("the directory was read %d times for a stream stopped inside its delay, want 0", got)
			}
			r.assertSilent(t, "for a stream that stopped inside its delay")
		})
	}
}

// The hub ends a stream too: a revoked pairing or a lost ingest connection
// closes the producer inside the delay. The watcher ends with it, and the
// stream is never announced, though the directory already lists it.
func TestMUDcastAnnounceStreamEndedByTheHubInsideDelay(t *testing.T) {
	_, published := captureAnnouncements(t)
	r := startAnnounceStream(t, announceOptions{operatorConsent: true, pair: `{"announce_discord":true,"delay_sec":2}`})
	done := r.waitWatcherStarted(t)
	r.listStream()
	r.hub.killConn()
	waitUntilMUDcast(t, "the dropped stream to be stopped", func() bool {
		return !r.s.mudcast.active.Load() && r.producerGone()
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher outlived the stream the hub ended")
	}
	if got := published.Load(); got != 0 {
		t.Fatalf("a stream the hub ended inside its delay was announced %d times", got)
	}
	if got := r.hub.directoryRequestCount(); got != 0 {
		t.Fatalf("the directory was read %d times for a stream the hub ended, want 0", got)
	}
	r.assertSilent(t, "for a stream the hub ended inside its delay")
}

// A pairing that never goes live has nothing to announce. The broadcaster
// refusing on the hub page, or the code expiring, ends the pairing before
// a stream exists: no watcher starts, and even a directory that lists the
// id is not consulted.
func TestMUDcastAnnounceRefusedPairingStartsNoWatcher(t *testing.T) {
	for _, code := range []string{"access_denied", "expired_token"} {
		t.Run(code, func(t *testing.T) {
			r := startAnnounceStream(t, announceOptions{operatorConsent: true, pairingError: code})
			var mcErr mudcastError
			if err := json.Unmarshal([]byte(r.pairError), &mcErr); err != nil || mcErr.Code != code {
				t.Fatalf("pairing ended with %q, want MUDcast.Error %s", r.pairError, code)
			}
			if done := r.s.mudcastAnnounceDone(); done != nil {
				t.Fatal("an announcement watcher started for a pairing that never went live")
			}
			r.listStream()
			time.Sleep(15 * mudcastAnnouncePoll)
			if got := r.hub.directoryRequestCount(); got != 0 {
				t.Fatalf("the directory was read %d times for a refused pairing, want 0", got)
			}
			r.assertSilent(t, "for a pairing that never went live")
		})
	}
}

// Invisible staff are excluded from every observation, this one included;
// a switched session is not its character's stream. Each holds the
// announcement, and neither is announced until the session is its visible
// playing character again.
func TestMUDcastAnnounceHoldsForInvisibleAndSwitched(t *testing.T) {
	t.Run("invisible", func(t *testing.T) {
		captured, published := captureAnnouncements(t)
		r := startAnnounceStream(t, announceOptions{operatorConsent: true})
		r.setInvisLevel(1)
		r.listStream()
		time.Sleep(15 * mudcastAnnouncePoll)
		if got := published.Load(); got != 0 {
			t.Fatalf("announced an invisible character %d times", got)
		}
		if got := r.hub.directoryRequestCount(); got != 0 {
			t.Fatalf("the hub was asked %d times about a stream that cannot be announced yet", got)
		}
		r.setInvisLevel(0)
		select {
		case <-captured:
		case <-time.After(5 * time.Second):
			t.Fatal("not announced after the character became visible")
		}
		r.waitWatcherDone(t)
	})
	t.Run("switched", func(t *testing.T) {
		captured, published := captureAnnouncements(t)
		r := startAnnounceStream(t, announceOptions{operatorConsent: true})
		r.s.manager.mu.Lock()
		r.s.isSwitched = true
		r.s.switchedOriginal = r.s.player
		r.s.manager.mu.Unlock()
		r.listStream()
		time.Sleep(15 * mudcastAnnouncePoll)
		if got := published.Load(); got != 0 {
			t.Fatalf("announced a switched session %d times", got)
		}
		r.s.manager.mu.Lock()
		r.s.isSwitched = false
		r.s.switchedOriginal = nil
		r.s.manager.mu.Unlock()
		select {
		case got := <-captured:
			if got[0] != "Walker" {
				t.Fatalf("announced %q, want the owner's public character", got[0])
			}
		case <-time.After(5 * time.Second):
			t.Fatal("not announced after the switch ended")
		}
		r.waitWatcherDone(t)
	})
}

// The window is bounded. A stream the hub does not list in time, or a hub
// that cannot answer, costs a bounded number of reads and is then left
// alone. A hub that recovers inside the window is announced.
func TestMUDcastAnnounceWindowAndHubFailures(t *testing.T) {
	t.Run("never listed", func(t *testing.T) {
		shortenMUDcastAnnounceWindow(t, 400*time.Millisecond)
		r := startAnnounceStream(t, announceOptions{operatorConsent: true})
		start := time.Now()
		r.waitWatcherDone(t)
		if lasted := time.Since(start); lasted > 3*time.Second {
			t.Fatalf("the watcher ran %v past a %v window", lasted, mudcastAnnounceWindow)
		}
		// A 100ms margin, then reads backing off from 20ms to 40ms inside a
		// 400ms window: a handful, and none after the window closed.
		if got := r.hub.directoryRequestCount(); got < 3 || got > 12 {
			t.Fatalf("directory reads = %d, want a few with the interval doubling", got)
		}
		before := r.hub.directoryRequestCount()
		time.Sleep(200 * time.Millisecond)
		if got := r.hub.directoryRequestCount(); got != before {
			t.Fatalf("directory reads continued after the window closed: %d then %d", before, got)
		}
		r.assertSilent(t, "for a stream the hub never listed")
	})
	t.Run("hub fails then recovers", func(t *testing.T) {
		r := startAnnounceStream(t, announceOptions{operatorConsent: true})
		r.hub.mu.Lock()
		r.hub.directoryStatus = http.StatusBadGateway
		r.hub.mu.Unlock()
		r.listStream()
		time.Sleep(15 * mudcastAnnouncePoll)
		if got := r.discordStatus(t).StreamLive; got != 0 {
			t.Fatalf("announced from a failing hub: stream_live %d", got)
		}
		r.hub.mu.Lock()
		r.hub.directoryStatus = 0
		r.hub.mu.Unlock()
		r.waitStreamLive(t, 1)
		r.waitWatcherDone(t)
	})
}

// The route can change while a stream waits: consent withdrawn before the
// directory lists it means no announcement, decided by the service at
// publish time.
func TestMUDcastAnnounceFollowsConsentWithdrawnMidStream(t *testing.T) {
	r := startAnnounceStream(t, announceOptions{operatorConsent: true})
	c := r.svc.View().Config
	c.AnnounceStreamLive = false
	if err := r.svc.Save(c); err != nil {
		t.Fatal(err)
	}
	r.listStream()
	r.waitWatcherDone(t)
	r.assertSilent(t, "after the operator withdrew consent")
}

// The webhook can change while a stream waits, which withdraws the consent
// given to the old one. The directory's listing is still what it was: the
// service decides at publish time, and a stream that reaches its listing
// while the consent stands withdrawn is not announced, then or after a
// later opt-in. A fresh opt-in before the listing is what lets the stream
// through, to the webhook saved now.
func TestMUDcastAnnounceFollowsCredentialsReplacedMidStream(t *testing.T) {
	replace := func(t *testing.T, r *announceRig) {
		t.Helper()
		if !r.svc.StreamLiveEnabled() {
			t.Fatal("control: the rig does not start with the route on")
		}
		replacement := notify.Credentials{URL: "https://discord.com/api/webhooks/654321/another-test-token"}
		if err := r.svc.SaveCredentials(notify.Discord, r.svc.View().Config.Revision, &replacement); err != nil {
			t.Fatal(err)
		}
		if r.svc.StreamLiveEnabled() || r.svc.View().Config.AnnounceStreamLive {
			t.Fatalf("replacing the Discord webhook left the route on: %+v", r.svc.View().Config)
		}
	}
	optInAgain := func(t *testing.T, r *announceRig) {
		t.Helper()
		c := r.svc.View().Config
		c.AnnounceStreamLive = true
		if err := r.svc.Save(c); err != nil {
			t.Fatal(err)
		}
		if !r.svc.StreamLiveEnabled() {
			t.Fatal("control: the fresh opt-in did not turn the route on")
		}
	}
	t.Run("withdrawn when the directory lists it", func(t *testing.T) {
		r := startAnnounceStream(t, announceOptions{operatorConsent: true})
		replace(t, r)
		r.listStream()
		// The watcher exits on its refused attempt, not on a window that
		// closes: the window here is the production ten minutes.
		r.waitWatcherDone(t)
		r.assertSilent(t, "after the Discord webhook was replaced")
		// A later opt-in does not reach back into a stream whose chance is
		// spent: nothing is watching it any more.
		optInAgain(t, r)
		r.assertSilent(t, "after a fresh opt-in for a stream already refused")
	})
	t.Run("announced after a fresh opt-in before the directory lists it", func(t *testing.T) {
		r := startAnnounceStream(t, announceOptions{operatorConsent: true})
		replace(t, r)
		// Still inside its delay as far as the directory is concerned, the
		// watcher has nothing to attempt and keeps waiting.
		r.assertSilent(t, "after the Discord webhook was replaced")
		optInAgain(t, r)
		r.listStream()
		if st := r.waitStreamLive(t, 1); st.Queued != 1 {
			t.Fatalf("queued = %d, want exactly the announcement: %+v", st.Queued, st)
		}
		r.waitWatcherDone(t)
		time.Sleep(10 * mudcastAnnouncePoll)
		if st := r.discordStatus(t); st.Queued != 1 || st.StreamLive != 1 {
			t.Fatalf("the stream was announced more than once: %+v", st)
		}
	})
}

// The title is the player's free text. None of it reaches the
// announcement: the watcher hands over the public character name and the
// link, nothing else.
func TestMUDcastAnnounceCarriesNoTitle(t *testing.T) {
	const title = "@everyone <script> **buy gold** https://evil.example"
	captured, published := captureAnnouncements(t)
	r := startAnnounceStream(t, announceOptions{operatorConsent: true, pair: `{"announce_discord":true,"title":` + strconv.Quote(title) + `}`})
	r.listStream()
	select {
	case got := <-captured:
		if got[0] != r.s.player.GetName() || got[1] != r.public+"/?stream="+r.stream {
			t.Fatalf("announced %q, want (%q, %q)", got, r.s.player.GetName(), r.public+"/?stream="+r.stream)
		}
		if strings.Contains(got[0]+got[1], "everyone") || strings.Contains(got[0]+got[1], "evil.example") {
			t.Fatalf("the title reached the announcement: %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not announced")
	}
	r.waitWatcherDone(t)
	time.Sleep(10 * mudcastAnnouncePoll)
	if got := published.Load(); got != 1 {
		t.Fatalf("the stream was handed over %d times, want exactly the one", got)
	}
}

// Through the real service, one announcement is one queued Discord job,
// whatever the title said.
func TestMUDcastAnnounceQueuesOneJobThroughTheService(t *testing.T) {
	r := startAnnounceStream(t, announceOptions{operatorConsent: true, pair: `{"announce_discord":true,"title":` + strconv.Quote("@everyone <@31337> *italic*") + `}`})
	r.assertSilent(t, "before the directory listed the stream")
	r.listStream()
	if st := r.waitStreamLive(t, 1); st.Queued != 1 {
		t.Fatalf("queued = %d, want exactly the announcement: %+v", st.Queued, st)
	}
	r.waitWatcherDone(t)
	time.Sleep(10 * mudcastAnnouncePoll)
	if st := r.discordStatus(t); st.Queued != 1 || st.StreamLive != 1 {
		t.Fatalf("the stream was announced more than once: %+v", st)
	}
}

// A hub whose own link disagrees with the operator's public hub URL, or a
// public base that is not public https, is refused before the first wait:
// no watcher, no directory read, nothing queued.
func TestMUDcastAnnounceRefusesUntrustedLink(t *testing.T) {
	for name, opts := range map[string]announceOptions{
		"hub on another origin":         {operatorConsent: true, hubWatchURL: "https://evil.example/?stream=str-dp-001"},
		"hub link is plaintext":         {operatorConsent: true, hubWatchURL: "http://hub.example/?stream=str-dp-001"},
		"hub link names another stream": {operatorConsent: true, hubWatchURL: "https://hub.example/?stream=str-other"},
		"hub link carries more":         {operatorConsent: true, hubWatchURL: "https://hub.example/?stream=str-dp-001&x=1"},
		"no hub link":                   {operatorConsent: true, hubWatchURL: " "},
		"public base is loopback":       {operatorConsent: true, publicURL: "http://127.0.0.1:8080", hubWatchURL: "http://127.0.0.1:8080/?stream=str-dp-001"},
		"public base is plaintext":      {operatorConsent: true, publicURL: "http://hub.example", hubWatchURL: "http://hub.example/?stream=str-dp-001"},
	} {
		t.Run(name, func(t *testing.T) {
			r := startAnnounceStream(t, opts)
			if done := r.s.mudcastAnnounceDone(); done != nil {
				t.Fatal("a watcher started for a link this server must not post")
			}
			r.listStream()
			time.Sleep(15 * mudcastAnnouncePoll)
			if got := r.hub.directoryRequestCount(); got != 0 {
				t.Fatalf("the directory was read %d times, want 0", got)
			}
			r.assertSilent(t, "for an untrusted link")
		})
	}
	// The hub's relative form (a hub with no public base configured) is
	// trusted against the operator's public base.
	r := startAnnounceStream(t, announceOptions{operatorConsent: true, hubWatchURL: "/?stream=str-dp-001"})
	if r.s.mudcastAnnounceDone() == nil {
		t.Fatal("control: the hub's relative link was refused")
	}
}

// A stop and re-pair is a new stream, but the same character inside the
// cooldown: the service's repeat guard holds the second announcement, and
// counts it.
func TestMUDcastAnnounceRepeatGuardHoldsRestart(t *testing.T) {
	r := startAnnounceStream(t, announceOptions{operatorConsent: true})
	r.listStream()
	r.waitStreamLive(t, 1)
	r.waitWatcherDone(t)
	r.s.HandleGMCP("MUDcast.Stop", `{}`)
	r.s.HandleGMCP("MUDcast.Pair", `{"announce_discord":true}`)
	waitForGMCP(t, r.s, "MUDcast.PairCode")
	waitForGMCP(t, r.s, "MUDcast.Status")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st := r.discordStatus(t); st.StreamLiveSuppressed == 1 {
			if st.StreamLive != 1 || st.Queued != 1 {
				t.Fatalf("the restart was announced: %+v", st)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the restarted stream was not judged by the repeat guard: %+v", r.discordStatus(t))
}

// The link builder on its own.
func TestMUDcastAnnounceLinkTrustedAndEncoded(t *testing.T) {
	const id = "walker-stream-walker-1a2b3c"
	const built = "https://hub.example/?stream=" + id
	for name, tc := range map[string]struct{ public, streamID, hub string }{
		"identical":                  {"https://hub.example", id, built},
		"public base trailing slash": {"https://hub.example/", id, built},
		"hub scheme and host case":   {"https://hub.example", id, "HTTPS://HUB.EXAMPLE/?stream=" + id},
		"hub relative":               {"https://hub.example", id, "/?stream=" + id},
		"path prefix":                {"https://hub.example/mudcast", id, "https://hub.example/mudcast/?stream=" + id},
		"explicit default port":      {"https://hub.example:443", id, "https://hub.example:443/?stream=" + id},
	} {
		t.Run(name, func(t *testing.T) {
			link, ok := mudcastAnnounceLink(tc.public, tc.streamID, tc.hub)
			want := strings.TrimRight(tc.public, "/") + "/?stream=" + id
			if !ok || link != want {
				t.Fatalf("mudcastAnnounceLink = (%q, %v), want (%q, true)", link, ok, want)
			}
		})
	}
	for name, tc := range map[string]struct{ public, streamID, hub string }{
		"another origin":                   {"https://hub.example", id, "https://evil.example/?stream=" + id},
		"another port":                     {"https://hub.example", id, "https://hub.example:8443/?stream=" + id},
		"another path":                     {"https://hub.example", id, "https://hub.example/other/?stream=" + id},
		"plaintext hub link":               {"https://hub.example", id, "http://hub.example/?stream=" + id},
		"loopback hub link":                {"https://hub.example", id, "https://127.0.0.1/?stream=" + id},
		"another stream":                   {"https://hub.example", id, "https://hub.example/?stream=str-other"},
		"extra parameter":                  {"https://hub.example", id, "https://hub.example/?stream=" + id + "&x=1"},
		"reordered parameter":              {"https://hub.example", id, "https://hub.example/?x=1&stream=" + id},
		"no query":                         {"https://hub.example", id, "https://hub.example/"},
		"fragment":                         {"https://hub.example", id, built + "#x"},
		"credentials":                      {"https://hub.example", id, "https://user:pass@hub.example/?stream=" + id},
		"escaped path":                     {"https://hub.example", id, "https://hub.example/%2F?stream=" + id},
		"mention in the stream":            {"https://hub.example", id, "https://hub.example/?stream=%40everyone"},
		"empty hub link":                   {"https://hub.example", id, ""},
		"relative, other stream":           {"https://hub.example", id, "/?stream=str-other"},
		"relative, another page":           {"https://hub.example", id, "/live?stream=" + id},
		"plaintext public base":            {"http://hub.example", id, "http://hub.example/?stream=" + id},
		"loopback public base":             {"http://127.0.0.1:8080", id, "http://127.0.0.1:8080/?stream=" + id},
		"loopback https public base":       {"https://localhost", id, "https://localhost/?stream=" + id},
		"public base with query":           {"https://hub.example?x=1", id, "https://hub.example/?stream=" + id},
		"public base with credentials":     {"https://user:pass@hub.example", id, "https://hub.example/?stream=" + id},
		"invalid public base":              {"hub.example", id, "https://hub.example/?stream=" + id},
		"public base is not a hub address": {"https://0.0.0.0", id, "https://0.0.0.0/?stream=" + id},
		"private address public base":      {"https://10.0.0.1", id, "https://10.0.0.1/?stream=" + id},
		"link-local public base":           {"https://169.254.1.1", id, "https://169.254.1.1/?stream=" + id},
		"ipv6 loopback public base":        {"https://[::1]", id, "https://[::1]/?stream=" + id},
		"emphasis mark in the public base": {"https://hub_example.com", id, "https://hub_example.com/?stream=" + id},
		"tilde in the public base":         {"https://hub~example.com", id, "https://hub~example.com/?stream=" + id},
		"asterisk in the public base":      {"https://hub*example.com", id, "https://hub*example.com/?stream=" + id},
		"sub-delim in the public base":     {"https://hub;example.com", id, "https://hub;example.com/?stream=" + id},
		"non-ASCII public base":            {"https://b\u00fccher.example", id, "https://b\u00fccher.example/?stream=" + id},
		"empty port in the public base":    {"https://hub.example:", id, "https://hub.example:/?stream=" + id},
	} {
		t.Run(name, func(t *testing.T) {
			if link, ok := mudcastAnnounceLink(tc.public, tc.streamID, tc.hub); ok {
				t.Fatalf("mudcastAnnounceLink accepted (%q, %q, %q) as %q", tc.public, tc.streamID, tc.hub, link)
			}
		})
	}
	for _, badID := range []string{"", "str/001", "str..001", "@everyone", "str 001", "str%2F001", "str?x", "str#x", strings.Repeat("a", 129), "str\u202e001"} {
		if link, ok := mudcastAnnounceLink("https://hub.example", badID, "/?stream="+badID); ok {
			t.Fatalf("stream id %q accepted as %q", badID, link)
		}
	}
}

// The builder and the last gate share one rule (notify.ValidStreamLiveURL).
// Every link the builder accepts is one the gate posts, byte for byte: a
// stream is never held past its horizon for a link the routing refuses. In
// the other direction the builder is the stricter one by design (a public
// https hub the operator named), which the refused table above pins.
func TestMUDcastAnnounceLinkAgreesWithTheLastGate(t *testing.T) {
	// The Discord destination's credentials come from the environment; the
	// service queues and never sends (no workers run).
	t.Setenv("DP_NOTIFY_DISCORD_WEBHOOK", "https://discord.com/api/webhooks/123456/test-token")
	const id = "walker-stream-walker-1a2b3c"
	accepted := map[string][3]string{ // public base, stream id, the hub's own link
		"plain":                    {"https://hub.example", id, "https://hub.example/?stream=" + id},
		"trailing slash":           {"https://hub.example/", id, "https://hub.example/?stream=" + id},
		"hub relative":             {"https://hub.example", id, "/?stream=" + id},
		"hub scheme and host case": {"https://hub.example", id, "HTTPS://HUB.EXAMPLE/?stream=" + id},
		"path prefix":              {"https://hub.example/mudcast", id, "https://hub.example/mudcast/?stream=" + id},
		"explicit port":            {"https://hub.example:8443", id, "https://hub.example:8443/?stream=" + id},
		"host case kept":           {"https://Hub.Example", id, "https://Hub.Example/?stream=" + id},
		"ipv4 literal":             {"https://192.0.2.1", id, "https://192.0.2.1/?stream=" + id},
		"ipv6 literal":             {"https://[2001:db8::1]", id, "https://[2001:db8::1]/?stream=" + id},
		"single-character id":      {"https://hub.example", "a", "https://hub.example/?stream=a"},
		"upper-case id":            {"https://hub.example", "Walker-1", "https://hub.example/?stream=Walker-1"},
		"longest id":               {"https://hub.example", strings.Repeat("a", 128), "https://hub.example/?stream=" + strings.Repeat("a", 128)},
	}
	for name, tc := range accepted {
		t.Run(name, func(t *testing.T) {
			link, ok := mudcastAnnounceLink(tc[0], tc[1], tc[2])
			if !ok {
				t.Fatalf("mudcastAnnounceLink refused (%q, %q, %q)", tc[0], tc[1], tc[2])
			}
			posted, gate := notify.ValidStreamLiveURL(link)
			if !gate || posted != link {
				t.Fatalf("the builder accepted %q and the last gate answered (%q, %v)", link, posted, gate)
			}
			want := strings.TrimRight(tc[0], "/") + "/?stream=" + tc[1]
			if link != want {
				t.Fatalf("link = %q, want %q", link, want)
			}
		})
	}
	// Through the service: the builder's link is queued, as the message a
	// channel receives. One service per case: the guard would otherwise
	// hold every case after the first as the same character's repeat.
	for name, tc := range accepted {
		t.Run("queued "+name, func(t *testing.T) {
			link, ok := mudcastAnnounceLink(tc[0], tc[1], tc[2])
			if !ok {
				t.Fatalf("mudcastAnnounceLink refused (%q, %q, %q)", tc[0], tc[1], tc[2])
			}
			svc, err := notify.New(filepath.Join(t.TempDir(), "notify.json"))
			if err != nil {
				t.Fatal(err)
			}
			c := svc.View().Config
			c.Discord = notify.Destination{Enabled: true}
			c.AnnounceStreamLive = true
			if err := svc.Save(c); err != nil {
				t.Fatal(err)
			}
			if !svc.PublishStreamLive("Walker", link) {
				t.Fatalf("the service refused the builder's link %q", link)
			}
			if got := svc.View().Status[notify.Discord].StreamLive; got != 1 {
				t.Fatalf("stream_live = %d, want 1", got)
			}
		})
	}
}

// The directory reader on its own, against throwaway servers.
func TestMUDcastDirectoryListsLive(t *testing.T) {
	want := mudcastDirectoryStream{streamID: "str-dp-001", charName: "Walker", mud: "darkpawns"}
	entry := mudcast.StreamSummary{StreamID: "str-dp-001", State: "live", MUD: "DarkPawns", Character: "Walker", BroadcasterType: mudcast.BroadcasterHuman}
	newServer := func(status int, body string, headers map[string]string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/streams" || r.URL.RawQuery != "" {
				t.Errorf("unexpected directory request %s %s", r.Method, r.URL)
			}
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" {
				t.Errorf("directory request carried credentials: %v", r.Header)
			}
			if r.Header.Get("Accept") != "application/json" {
				t.Errorf("directory request accept = %q", r.Header.Get("Accept"))
			}
			for k, v := range headers {
				w.Header().Set(k, v)
			}
			if status != 0 {
				w.WriteHeader(status)
			}
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	client := mudcastAnnounceClient(nil)
	lists := func(srv *httptest.Server) (bool, error) {
		return mudcastDirectoryListsLive(t.Context(), client, srv.URL, want)
	}
	if ok, err := lists(newServer(0, `[{"stream_id":"str-dp-001","state":"live","mud":"darkpawns","character":"Walker","broadcaster_type":"human"}]`, nil)); !ok || err != nil {
		t.Fatalf("listed stream = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := lists(newServer(0, `[]`, nil)); ok || err != nil {
		t.Fatalf("empty directory = (%v, %v), want (false, nil)", ok, err)
	}
	secretMarker := "private-token-marker"
	for name, tc := range map[string]struct {
		status  int
		body    string
		headers map[string]string
	}{
		"not found":         {http.StatusNotFound, secretMarker, nil},
		"server error":      {http.StatusInternalServerError, secretMarker, nil},
		"unauthorized":      {http.StatusUnauthorized, secretMarker, nil},
		"not json":          {0, secretMarker, nil},
		"wrong shape":       {0, `{"streams":[]}`, nil},
		"truncated":         {0, `[{"stream_id":"str-dp-001"`, nil},
		"oversized":         {0, `[{"title":"` + strings.Repeat("a", mudcastAnnounceMaxDirectoryBytes) + `"}]`, nil},
		"redirect":          {http.StatusFound, "", map[string]string{"Location": "https://evil.example/elsewhere"}},
		"redirect relative": {http.StatusTemporaryRedirect, "", map[string]string{"Location": "/v1/streams/other"}},
	} {
		t.Run(name, func(t *testing.T) {
			ok, err := lists(newServer(tc.status, tc.body, tc.headers))
			if ok || err == nil {
				t.Fatalf("unreadable directory = (%v, %v), want (false, error)", ok, err)
			}
			if strings.Contains(err.Error(), secretMarker) || strings.Contains(err.Error(), "http") {
				t.Fatalf("directory error carries the response or the URL: %v", err)
			}
		})
	}
	// A closed hub is a failed read, not a panic and not a leak.
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.URL = "http://127.0.0.1:1"
	if ok, err := lists(closed); ok || err == nil {
		t.Fatalf("unreachable hub = (%v, %v), want (false, error)", ok, err)
	}
	// A redirect target is never touched.
	var followed atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		followed.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirect.Close()
	if ok, err := lists(redirect); ok || err == nil || followed.Load() != 0 {
		t.Fatalf("redirect: (%v, %v) followed %d times", ok, err, followed.Load())
	}
	// The context bounds the read: a cancelled stream's read ends at once.
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(2 * time.Second)
	}))
	defer stalled.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if ok, err := mudcastDirectoryListsLive(ctx, client, stalled.URL, want); ok || err == nil {
		t.Fatalf("cancelled read = (%v, %v), want (false, error)", ok, err)
	}
	// A directory listing the id under another identity is not evidence.
	for name, other := range map[string]func(e *mudcast.StreamSummary) string{
		"reconnecting":    func(e *mudcast.StreamSummary) string { e.State = "reconnecting"; return "" },
		"ended":           func(e *mudcast.StreamSummary) string { e.State = "ended"; return "" },
		"other character": func(e *mudcast.StreamSummary) string { e.Character = "Avery"; return "" },
		"other mud":       func(e *mudcast.StreamSummary) string { e.MUD = "elsewhere"; return "" },
		"ai broadcaster":  func(e *mudcast.StreamSummary) string { e.BroadcasterType = "ai"; return "" },
	} {
		t.Run(name, func(t *testing.T) {
			e := entry
			other(&e)
			raw, _ := json.Marshal([]mudcast.StreamSummary{e})
			if ok, err := lists(newServer(0, string(raw), nil)); ok || err != nil {
				t.Fatalf("unrelated entry = (%v, %v), want (false, nil)", ok, err)
			}
		})
	}
}
