package notify

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Go-live announcements: one Discord message per MUDcast stream, carrying
// the broadcaster's public character name and the hub's public watch link.
//
// Nothing here decides whether a stream may be announced. That judgement
// belongs to the caller (pkg/session's watcher), which requires the
// broadcaster's opt-in, the operator's consent read back here, and the
// hub's own directory listing the stream as live. This file is the last
// gate: consent re-read under the publisher lock, the link shape, the
// name, and a process-wide guard against repeats.
//
// The link rule lives in one function, ValidStreamLiveURL, and has exactly
// two callers: PublishStreamLive here, and the watcher's link builder, which
// is the only place a link is built. They cannot drift apart, so a link the
// watcher accepts is one the last gate posts.

// ErrStreamLiveUnavailable is returned when consent to stream announcements
// is saved without a Discord destination that could take one.
var ErrStreamLiveUnavailable = errors.New("stream announcements need the Discord alerts destination enabled with ready credentials")

// StreamLiveEnabled reports whether the operator has consented to go-live
// announcements and the Discord destination could take one. It is the cheap
// gate a stream is checked against when it goes live; PublishStreamLive
// reads the consent again under the publisher lock, because settings can
// change while a stream waits for its announcement.
func (s *Service) StreamLiveEnabled() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streamLiveAllowed()
}

// Callers hold s.mu.
func (s *Service) streamLiveAllowed() bool {
	return s.cfg.AnnounceStreamLive && s.cfg.Discord.Enabled && s.ready(Discord)
}

// PublishStreamLive queues one go-live announcement for the Discord
// destination and reports whether it did. It performs no disk or network
// I/O, never blocks the caller, and queues nothing unless every gate passes:
//
//   - the operator consented (AnnounceStreamLive) and the Discord
//     destination is enabled with ready credentials;
//   - the name reduces to letters, so it cannot carry a mention, markdown,
//     a link or a control byte;
//   - the link is a ValidStreamLiveURL shape;
//   - neither this stream nor this character was announced inside its
//     window (streamLiveGuard).
//
// The caller must already know the stream is publicly watchable: this
// primitive cannot tell a stream past its publication horizon from one
// that is still inside the delay.
func (s *Service) PublishStreamLive(player, liveURL string) bool {
	if s == nil {
		return false
	}
	name := sanitizePlayerName(player)
	if name == "" {
		return false
	}
	target, ok := ValidStreamLiveURL(liveURL)
	if !ok {
		return false
	}
	token := streamLiveToken(target)
	message := fmt.Sprintf("%s is now live on Dark Pawns: %s", name, target)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.streamLiveAllowed() {
		return false
	}
	if !s.streamLive.allowed(name, token, time.Now()) {
		s.countStreamLive(Discord, false)
		return false
	}
	if err := s.enqueue(Discord, job{message: message, revision: s.cfg.Revision}); err != nil {
		// Not queued, so not announced: the guard stays untouched and a
		// later attempt by this stream is still judged on its merits.
		return false
	}
	s.streamLive.record(name, token, time.Now())
	s.countStreamLive(Discord, true)
	return true
}

// Callers hold s.mu.
func (s *Service) countStreamLive(id string, queued bool) {
	st := s.status[id]
	if queued {
		st.StreamLive++
	} else {
		st.StreamLiveSuppressed++
	}
	s.status[id] = st
}

const (
	// streamLiveCooldown is how long one character waits between
	// announcements. A stop and re-pair yields a new stream id within
	// seconds; without this window it would yield a new ping each time.
	streamLiveCooldown = 10 * time.Minute
	// streamLiveRemember is how long a stream id stays announced. Streams
	// do not last a day, so one id is announced at most once per process.
	streamLiveRemember = 24 * time.Hour
	// streamLiveGuardCap bounds both tables. At the cap new announcements
	// are refused rather than evicting an entry that still holds a repeat
	// back: that rate is a fault, not traffic to keep up with.
	streamLiveGuardCap = 4096
)

// streamLiveGuard is the process-wide repeat guard for go-live
// announcements. tokens holds when each stream was last announced; names,
// when each character was. Both are pruned on every read and bounded.
type streamLiveGuard struct {
	tokens map[string]time.Time
	names  map[string]time.Time
}

func (g *streamLiveGuard) allowed(name, token string, now time.Time) bool {
	g.prune(now, streamLiveRemember, streamLiveCooldown)
	if len(g.tokens) >= streamLiveGuardCap {
		slog.Warn("MUDcast go-live announcement refused: the repeat guard is full")
		return false
	}
	return !within(g.tokens[token], now, streamLiveRemember) &&
		!within(g.names[strings.ToLower(name)], now, streamLiveCooldown)
}

func (g *streamLiveGuard) record(name, token string, now time.Time) {
	g.init()
	g.tokens[token] = now
	g.names[strings.ToLower(name)] = now
}

func (g *streamLiveGuard) init() {
	if g.tokens == nil {
		g.tokens = map[string]time.Time{}
	}
	if g.names == nil {
		g.names = map[string]time.Time{}
	}
}

func (g *streamLiveGuard) prune(now time.Time, tokenWindow, nameWindow time.Duration) {
	g.init()
	for key, at := range g.tokens {
		if !within(at, now, tokenWindow) {
			delete(g.tokens, key)
		}
	}
	for key, at := range g.names {
		if !within(at, now, nameWindow) {
			delete(g.names, key)
		}
	}
}

func within(at, now time.Time, window time.Duration) bool {
	return !at.IsZero() && now.Sub(at) < window
}

// streamLiveToken is the guard's identity of a link: the hub's stream id
// when the link carries one, otherwise the link itself.
func streamLiveToken(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return link
	}
	if token := u.Query().Get("stream"); token != "" {
		return "stream:" + token
	}
	return "link:" + link
}

var (
	// streamLiveQuery is the one query an announcement link may carry: the
	// hub's watch link is "/?stream=<stream id>".
	streamLiveQuery = regexp.MustCompile(`\Astream=[A-Za-z0-9.-]{1,128}\z`)
	// streamLivePath keeps the path to characters Discord cannot read as
	// markdown or a mention: letters, digits, dots, slashes and hyphens,
	// so no underscore, tilde, asterisk or backtick can reach the channel
	// through the page part of a link.
	streamLivePath = regexp.MustCompile(`\A/[A-Za-z0-9./-]*\z`)
	// streamLiveHost keeps the host to a DNS name or an IP literal and a
	// numeric port. net/url also accepts sub-delims and the emphasis marks
	// in a host (https://hub_x.example, https://hub~x.example), and whatever
	// Discord would make of those, a link in a public channel is not the
	// place to find out. The host is the operator's own hub: refusing an odd
	// one costs an announcement nobody can rely on anyway.
	streamLiveHost = regexp.MustCompile(`\A(?:[A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(?::[0-9]{1,5})?\z`)
)

// ValidStreamLiveURL accepts the two link shapes an announcement may carry:
// a plain HTTPS page, or a hub watch link whose only query parameter is the
// stream token. Outside loopback only HTTPS qualifies. Beyond the usual
// refusals (credentials, fragment, an escaped path, control bytes), the
// host, the path and the token are limited to characters Discord cannot
// read as a mention, markdown or a second destination, so a hostile or
// broken hub cannot turn its own link into a ping. Nothing is trimmed: the
// link is built by this server, and stray whitespace around it is a fault
// to refuse, not to repair. The result is the parsed link re-encoded,
// never the input.
//
// It is exported for the watcher that builds the link (pkg/session), so a
// link the last gate would refuse is refused when the stream goes live,
// where the operator can see why, instead of at the horizon as an
// announcement that merely never appears.
func ValidStreamLiveURL(raw string) (string, bool) {
	s := raw
	if s == "" || len(s) > 512 {
		return "", false
	}
	for _, r := range s {
		if r <= ' ' || r == 0x7f {
			return "", false
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.Fragment != "" || u.RawPath != "" || u.ForceQuery {
		return "", false
	}
	if !streamLiveHost.MatchString(u.Host) {
		return "", false
	}
	if u.RawQuery != "" && !streamLiveQuery.MatchString(u.RawQuery) {
		return "", false
	}
	// An empty path is the bare origin, which has no page part to read.
	if u.Path != "" && (!streamLivePath.MatchString(u.Path) || strings.Contains(u.Path, "//") || hasDotSegment(u.Path)) {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && (scheme != "http" || !isLoopbackStreamHost(u.Hostname())) {
		return "", false
	}
	u.Scheme = scheme
	return u.String(), true
}

// hasDotSegment reports a "." or ".." path segment, which a browser or the
// hub could resolve to a different page than the one written.
func hasDotSegment(path string) bool {
	for seg := range strings.SplitSeq(path, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

func isLoopbackStreamHost(host string) bool {
	name := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if name == "localhost" {
		return true
	}
	ip := net.ParseIP(name)
	return ip != nil && ip.IsLoopback()
}
