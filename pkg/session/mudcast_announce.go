package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/notify"
)

// publishMUDcastAnnounce is the one call that can post a stream outside
// this server. It is a var so tests can observe the name and link the
// watcher hands over; production never replaces it.
var publishMUDcastAnnounce = (*notify.Service).PublishStreamLive

// Go-live announcement: the only path that can post a stream to the
// server's Discord, and the only consumer of notify.PublishStreamLive.
//
// Nothing is announced when a stream connects. Pairing and ingest say what
// the stream intends, not what the public can see: the hub holds every
// frame behind the publication horizon, and moves that horizon later if the
// delay is raised (timeline_restrict.go raiseDelayLocked). So a stream is
// announced only once two independent sources agree that it is live:
//
//   - the hub's public directory, GET /v1/streams, which "returns directory
//     summaries strictly from published (<= t_pub) state" and omits every
//     stream that has not reached its publication start (Hub.Streams).
//     This is the same surface, and the same rule, the hub applies to its
//     own stream.live webhooks. A stream the directory does not list is not
//     public, whatever this server believes about the clock;
//   - this server's own state for the stream: the same generation, still
//     live, with the hub-confirmed mask at none and the fail-closed
//     suppress gate clear. The directory carries no mask, so the mask is
//     read here.
//
// Before either is consulted the watcher waits out the local horizon: the
// hub-confirmed delay, never less than the delay floor the stream was held
// to at pairing. The hub is never asked about a stream that may still be
// inside its delay.
//
// Three consents gate every announcement, and none implies another: the
// operator's (notify.Config.AnnounceStreamLive, on an enabled Discord
// destination with ready credentials), the broadcaster's (announce_discord
// in the pair request, absent on every client that predates it), and the
// hub's (the directory listing). A stream is announced at most once.

// Timings are vars so tests can shorten them. A poll is one small GET per
// pending stream; the interval doubles to its maximum and the whole watch
// ends with the window, so a hub that never lists the stream costs a
// bounded number of requests and then nothing.
var (
	// mudcastAnnounceMargin follows the local horizon before the first
	// directory read: a first read that arrives before the hub's own
	// horizon only costs another poll, but there is no reason to spend it.
	mudcastAnnounceMargin = 2 * time.Second
	// mudcastAnnouncePoll is the interval between directory reads while
	// the stream is not listed yet.
	mudcastAnnouncePoll = 3 * time.Second
	// mudcastAnnouncePollMax bounds the doubled interval.
	mudcastAnnouncePollMax = 30 * time.Second
	// mudcastAnnounceWindow is how long after its horizon a stream may
	// still be announced. "Now live" goes stale: a stream the hub has not
	// listed by then, or that stayed masked, is left unannounced.
	mudcastAnnounceWindow = 10 * time.Minute
	// mudcastAnnounceTimeout bounds one directory read.
	mudcastAnnounceTimeout = 5 * time.Second
)

const (
	// mudcastAnnounceMaxDirectoryBytes bounds one directory read. A hub
	// with more live streams than this is read as unavailable, never
	// truncated into a listing that might be missing the stream.
	mudcastAnnounceMaxDirectoryBytes = 4 << 20
	// mudcastAnnounceStateLive is the directory state of a stream a viewer
	// can watch now (hub.go: StateLive).
	mudcastAnnounceStateLive = "live"
)

// mudcastAnnounceStreamID is the hub's stream id alphabet as the reference
// hub mints it (pairing.go makePairedStreamID: lower-case letters, digits,
// hyphens); an upper-case letter is tolerated for another hub. Anything
// else is refused before it is ever put in a link.
var mudcastAnnounceStreamID = regexp.MustCompile(`\A[A-Za-z0-9-]{1,128}\z`)

// Fixed errors: a directory read never propagates a transport error, a
// response body or a URL. They only choose a log line.
var (
	errMUDcastAnnounceRequest  = errors.New("mudcast announce: could not build the directory request")
	errMUDcastAnnounceFetch    = errors.New("mudcast announce: directory request failed")
	errMUDcastAnnounceStatus   = errors.New("mudcast announce: directory unavailable")
	errMUDcastAnnounceResponse = errors.New("mudcast announce: directory response unusable")
)

// mudcastAnnounce is one stream's watcher: everything it needs, captured
// when the stream goes live, so it never reads the process-wide config
// after that and never outlives its stream (ctx is the stream context).
type mudcastAnnounce struct {
	gen      uint64
	streamID string
	charName string
	mud      string
	hubURL   string // server to hub: where the directory is read
	link     string // the operator's public hub base + the stream id, as it is posted
	liveAt   time.Time
	// floor is the least delay the stream was held to at pairing, the same
	// number the attestation signed.
	floor    int
	deadline time.Time
	client   *http.Client
	ctx      context.Context
	done     chan struct{}
}

// startMUDcastAnnounce launches the watcher for the stream that just went
// live. It launches nothing unless every consent is already in place: the
// broadcaster opted in at pairing, and the operator's routing could take an
// announcement right now. A stream that goes live while the route is off is
// never announced, and never costs the hub a request.
func (s *Session) startMUDcastAnnounce(cfg MUDcastConfig, gen uint64, params mudcastPollParams, streamID, hubWatchURL string, liveAt time.Time) {
	if !params.announce {
		return
	}
	if s.manager == nil || s.manager.notifications == nil || !s.manager.notifications.StreamLiveEnabled() {
		return
	}
	// Refuse before the first wait, not at the horizon: a link this server
	// would not post is a configuration fault the operator can fix now.
	link, ok := mudcastAnnounceLink(cfg.PublicURL, streamID, hubWatchURL)
	if !ok {
		slog.Warn("MUDcast go-live announcement refused: the hub's watch link does not match the configured public hub URL, or that URL is not a public https hub address a link can be posted from",
			"player", params.charName)
		return
	}
	hubURL, err := mudcastClipBaseURL(cfg.HubURL)
	if err != nil {
		slog.Warn("MUDcast go-live announcement refused: the hub URL is not usable", "player", params.charName)
		return
	}
	a := mudcastAnnounce{
		gen:      gen,
		streamID: streamID,
		charName: params.charName,
		mud:      cfg.MUD,
		hubURL:   hubURL,
		link:     link,
		liveAt:   liveAt,
		floor:    max(params.floor, 0),
		client:   mudcastAnnounceClient(cfg.HTTPClient),
		done:     make(chan struct{}),
	}
	s.mudcast.mu.Lock()
	// The stream may have been stopped or superseded between the install
	// and here. Its context is gone with it; nothing is launched.
	if s.mudcast.gen != gen || s.mudcast.streamCtx == nil {
		s.mudcast.mu.Unlock()
		return
	}
	a.deadline = liveAt.Add(time.Duration(max(s.mudcast.effectiveDelay, a.floor))*time.Second + mudcastAnnounceWindow)
	a.ctx = s.mudcast.streamCtx
	s.mudcast.announceDone = a.done
	s.mudcast.mu.Unlock()
	go s.runMUDcastAnnounce(a)
}

// mudcastAnnounceDelay is the least delay the watcher counts the stream's
// horizon from: the hub-confirmed delay, and never less than the floor this
// stream was held to at pairing. The hub raises its horizon when the delay
// is raised, so it is read again on every round; the floor is this server's
// own statement, which a hub answering a smaller delay does not lower.
func (s *Session) mudcastAnnounceDelay(a *mudcastAnnounce) int {
	return max(s.mudcastEffectiveDelay(), a.floor)
}

// mudcastAnnounceClient is the directory reader: the pairing client when the
// configuration supplies one (tests route it), with cookies and redirects
// both refused. The directory is public; nothing the server holds for this
// hub, least of all the pairing token, belongs in a directory request.
func mudcastAnnounceClient(base *http.Client) *http.Client {
	client := &http.Client{Timeout: mudcastAnnounceTimeout}
	if base != nil {
		copied := *base
		client = &copied
	}
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

// mudcastAnnounceGate is what the watcher finds when it looks at its stream.
type mudcastAnnounceGate uint8

const (
	// mudcastAnnounceGone: stopped, superseded, disconnected or otherwise
	// no longer this stream. The watcher exits.
	mudcastAnnounceGone mudcastAnnounceGate = iota
	// mudcastAnnounceBlocked: the stream blacked out in this generation (a
	// panic or a blackout mask). It is never announced, not after it
	// resumes: a stream whose broadcaster hit the emergency brake is not
	// one to draw an audience to. The watcher exits.
	mudcastAnnounceBlocked
	// mudcastAnnounceHold: not announcable right now, and maybe later: the
	// mask is not none or a change is unconfirmed, the session is switched
	// or not playing, or the character is invisible. The watcher waits.
	mudcastAnnounceHold
	// mudcastAnnounceClear: announcable this instant.
	mudcastAnnounceClear
)

// runMUDcastAnnounce waits out the horizon, then reads the directory until
// it lists the stream live, then announces it once. Every state it reads
// is re-read after the network call, under the lock that stop, mask and
// panic take, and the announcement is queued under that same lock: a
// blackout that begins after the check begins after the announcement.
func (s *Session) runMUDcastAnnounce(a mudcastAnnounce) {
	defer close(a.done)
	next := mudcastAnnouncePoll
	for {
		// The local horizon is a lower bound on the hub's. The confirmed
		// delay can grow while the stream waits, so it is read each round.
		if !s.mudcastAnnounceSleep(&a, time.Until(a.liveAt.Add(time.Duration(s.mudcastAnnounceDelay(&a))*time.Second+mudcastAnnounceMargin))) {
			return
		}
		if time.Now().After(a.deadline) {
			slog.Info("MUDcast go-live announcement window closed without an announcement", "player", a.charName)
			return
		}
		switch s.mudcastAnnounceGate(&a, nil) {
		case mudcastAnnounceGone:
			return
		case mudcastAnnounceBlocked:
			slog.Info("MUDcast go-live announcement skipped: the stream blacked out", "player", a.charName)
			return
		case mudcastAnnounceHold:
			// Nothing to ask the hub while the stream is masked or its
			// broadcaster is not visibly playing.
			if !s.mudcastAnnounceSleep(&a, next) {
				return
			}
			continue
		}
		listed, err := mudcastDirectoryListsLive(a.ctx, a.client, a.hubURL, mudcastDirectoryStream{
			streamID: a.streamID,
			charName: a.charName,
			mud:      a.mud,
		})
		if err != nil {
			slog.Debug("MUDcast go-live announcement: directory read failed", "player", a.charName, "error", err)
		}
		if listed {
			switch s.mudcastAnnounceGate(&a, func() {
				// Under the same lock as the judgement: a stop, mask or
				// panic that begins after this begins after the queue.
				if publishMUDcastAnnounce(s.manager.notifications, a.charName, a.link) {
					slog.Info("MUDcast go-live announcement queued", "player", a.charName)
				} else {
					// The routing changed under the stream, or the repeat
					// guard held it; the notification status says which.
					slog.Info("MUDcast go-live announcement not queued", "player", a.charName)
				}
			}) {
			case mudcastAnnounceClear:
				// Announced, or refused by the routing: either way this
				// stream is done.
				return
			case mudcastAnnounceHold:
				// Listed, but masked or switched in the moment since. It
				// may clear inside the window.
			case mudcastAnnounceGone:
				return
			case mudcastAnnounceBlocked:
				slog.Info("MUDcast go-live announcement skipped: the stream blacked out", "player", a.charName)
				return
			}
		}
		if !s.mudcastAnnounceSleep(&a, next) {
			return
		}
		next = min(2*next, mudcastAnnouncePollMax)
	}
}

// mudcastAnnounceSleep waits d, or until the stream ends. It reports whether
// the stream is still alive.
func (s *Session) mudcastAnnounceSleep(a *mudcastAnnounce, d time.Duration) bool {
	if d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-a.ctx.Done():
			return false
		case <-timer.C:
		}
	}
	return a.ctx.Err() == nil
}

// mudcastAnnounceGate looks at the stream and, when it is clear, runs
// publish before releasing the lock it was judged under. publish may be nil
// to look without acting. The body snapshot is taken first: it acquires the
// manager lock, which must never nest with the session's mudcast lock.
func (s *Session) mudcastAnnounceGate(a *mudcastAnnounce, publish func()) mudcastAnnounceGate {
	if a.ctx.Err() != nil {
		return mudcastAnnounceGone
	}
	body := s.mudcastBodySnapshot()
	s.mudcast.mu.Lock()
	defer s.mudcast.mu.Unlock()
	gate := s.mudcastAnnounceGateLocked(a, body)
	if gate == mudcastAnnounceClear && publish != nil {
		publish()
	}
	return gate
}

// Callers hold s.mudcast.mu.
func (s *Session) mudcastAnnounceGateLocked(a *mudcastAnnounce, body mudcastBody) mudcastAnnounceGate {
	if s.mudcast.gen != a.gen || !s.mudcast.active.Load() || s.mudcast.producer == nil ||
		s.mudcast.streamID != a.streamID || s.mudcast.streamCtx == nil || s.mudcast.streamCtx.Err() != nil {
		return mudcastAnnounceGone
	}
	if s.mudcast.announceBlocked {
		return mudcastAnnounceBlocked
	}
	// The mask is the hub-confirmed one; suppress is set the moment a mask
	// change or a panic is requested and clears only when the hub confirms
	// a non-blackout mask. Either being set means the stream is not showing
	// what the broadcaster consented to publish.
	if s.mudcast.mask != mudcast.MaskNone || s.mudcast.suppress.Load() ||
		!body.playing || body.switched || body.owner == nil || body.owner.GetInvisLevel() != 0 {
		return mudcastAnnounceHold
	}
	return mudcastAnnounceClear
}

func (s *Session) mudcastEffectiveDelay() int {
	s.mudcast.mu.Lock()
	defer s.mudcast.mu.Unlock()
	return s.mudcast.effectiveDelay
}

// mudcastDirectoryStream is what the directory must say about this stream.
type mudcastDirectoryStream struct {
	streamID string
	charName string
	mud      string
}

// mudcastDirectoryListsLive reads the hub's public directory and reports
// whether it lists this stream, live, as this character's human stream on
// this MUD. A listing that is not there, not readable, or that shows the
// id under another identity is not evidence; the result is false and the
// reason is a fixed error that carries no URL, body or token.
func mudcastDirectoryListsLive(ctx context.Context, client *http.Client, hubURL string, want mudcastDirectoryStream) (bool, error) {
	readCtx, cancel := context.WithTimeout(ctx, mudcastAnnounceTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(readCtx, http.MethodGet, hubURL+"/v1/streams", nil)
	if err != nil {
		return false, errMUDcastAnnounceRequest
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return false, errMUDcastAnnounceFetch
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false, errMUDcastAnnounceStatus
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, mudcastAnnounceMaxDirectoryBytes+1))
	if err != nil || len(raw) > mudcastAnnounceMaxDirectoryBytes {
		return false, errMUDcastAnnounceResponse
	}
	var listing []mudcast.StreamSummary
	if err := json.Unmarshal(raw, &listing); err != nil {
		return false, errMUDcastAnnounceResponse
	}
	listed := false
	for i := range listing {
		item := &listing[i]
		if item.StreamID != want.streamID {
			continue
		}
		// The id appears twice, or under another state, character, MUD or
		// broadcaster type: this is not the stream this server is producing.
		if listed || item.State != mudcastAnnounceStateLive || item.Character != want.charName ||
			!strings.EqualFold(item.MUD, want.mud) || item.BroadcasterType != mudcast.BroadcasterHuman {
			return false, nil
		}
		listed = true
	}
	return listed, nil
}

// mudcastAnnouncePublicHost reports whether host can name a hub the public
// reaches. A name is taken as public (this server cannot see the operator's
// DNS); an address must be a globally routable unicast one, so a loopback,
// link-local, private, unspecified or multicast address is refused.
func mudcastAnnouncePublicHost(host string) bool {
	ip := net.ParseIP(host)
	if ip == nil {
		return !mudcastClipLoopbackHost(host) && host != ""
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback()
}

// mudcastAnnounceLink is the one link an announcement may carry, and ok is
// false unless it is trusted on both ends:
//
//   - built here from the operator-configured public hub base and a
//     strictly validated stream id, so it is properly encoded and points at
//     the hub the operator named. It must be public https: a plaintext or
//     loopback hub is a development setup, and its link is no link for a
//     public channel;
//   - identical to the hub's own link from its welcome. The reference hub
//     answers an absolute link built from its public base URL, or a
//     relative "/?stream=<id>" when it has none. A hub whose public base
//     differs from the one this server was configured with is announcing to
//     a different origin than the operator approved, so nothing is posted.
//
// The built link is then put through notify.ValidStreamLiveURL, which is the
// last gate's own rule, and that re-encoded result is the link posted: the
// two cannot drift, so nothing is accepted here and refused at the horizon.
// A refusal here is logged when the stream goes live, where the operator
// can see it; a refusal there would only be an announcement that never
// appears.
func mudcastAnnounceLink(publicURL, streamID, hubWatchURL string) (string, bool) {
	if !mudcastAnnounceStreamID.MatchString(streamID) || hubWatchURL == "" {
		return "", false
	}
	base, err := mudcastClipBaseURL(publicURL)
	if err != nil {
		return "", false
	}
	configured, err := url.Parse(base)
	if err != nil || configured.Scheme != "https" || !mudcastAnnouncePublicHost(configured.Hostname()) {
		return "", false
	}
	link, ok := notify.ValidStreamLiveURL(base + "/?stream=" + streamID)
	if !ok {
		return "", false
	}
	hub, err := url.Parse(hubWatchURL)
	if err != nil || hub.Opaque != "" || hub.User != nil || hub.Fragment != "" || hub.RawPath != "" || hub.ForceQuery {
		return "", false
	}
	const watchQuery = "stream="
	if hub.IsAbs() {
		if !strings.EqualFold(hub.Scheme, "https") || hub.Hostname() == "" || !mudcastAnnouncePublicHost(hub.Hostname()) ||
			!strings.EqualFold(hub.Hostname(), configured.Hostname()) || hub.Port() != configured.Port() ||
			strings.TrimRight(hub.Path, "/") != strings.TrimRight(configured.Path, "/") || hub.RawQuery != watchQuery+streamID {
			return "", false
		}
		return link, true
	}
	if hubWatchURL != "/?"+watchQuery+streamID {
		return "", false
	}
	return link, true
}
