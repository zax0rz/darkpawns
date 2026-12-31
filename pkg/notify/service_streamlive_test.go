package notify

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/time/rate"
)

// streamLiveService is a service whose operator consented to stream
// announcements on an enabled, ready Discord destination.
func streamLiveService(t *testing.T) *Service {
	t.Helper()
	s := testService(t)
	c := s.View().Config
	c.Discord = Destination{Enabled: true, Events: []string{Login}}
	c.AnnounceStreamLive = true
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	if !s.StreamLiveEnabled() {
		t.Fatal("consented service reports StreamLiveEnabled false")
	}
	return s
}

func queuedStreamLive(t *testing.T, s *Service) uint64 {
	t.Helper()
	return s.View().Status[Discord].Queued
}

// streamLiveStatus reads the two announce counters in one snapshot.
func streamLiveStatus(t *testing.T, s *Service) (queued, suppressed uint64) {
	t.Helper()
	st := s.View().Status[Discord]
	return st.StreamLive, st.StreamLiveSuppressed
}

const streamLiveWatchLink = "https://hub.example/?stream=walker-stream-walker-1a2b3c"

func TestPublishStreamLiveQueuesHTTPSAnnounce(t *testing.T) {
	s := streamLiveService(t)
	s.PublishStreamLive("Walker", streamLiveWatchLink)
	if got := queuedStreamLive(t, s); got != 1 {
		t.Fatalf("queued = %d, want 1", got)
	}
	j := <-s.workers[Discord].jobs
	// The reference hub's watch link: publicBaseURL + "/?stream=" + id.
	want := "Walker is now live on Dark Pawns: " + streamLiveWatchLink
	if j.message != want {
		t.Fatalf("message = %q, want %q", j.message, want)
	}
	if j.test {
		t.Fatal("an announcement was queued as a test job")
	}
	if j.revision != s.View().Config.Revision {
		t.Fatalf("job revision = %d, want the current %d", j.revision, s.View().Config.Revision)
	}
	if q, sup := streamLiveStatus(t, s); q != 1 || sup != 0 {
		t.Fatalf("status = (stream_live %d, suppressed %d), want (1, 0)", q, sup)
	}
}

// Enabling the Discord destination for character events is not consent to
// announce streams: the switch is its own, explicit, and off by default.
func TestPublishStreamLiveRequiresExplicitConsent(t *testing.T) {
	s := testService(t)
	c := s.View().Config
	if c.AnnounceStreamLive {
		t.Fatal("a fresh settings file consents to stream announcements")
	}
	c.Discord = Destination{Enabled: true, Events: []string{Login}}
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	s.PublishStreamLive("Walker", streamLiveWatchLink)
	if got := queuedStreamLive(t, s); got != 0 {
		t.Fatalf("destination enabled without consent queued %d, want 0", got)
	}
	if s.StreamLiveEnabled() {
		t.Fatal("StreamLiveEnabled without consent")
	}

	// Consent cannot be saved while the destination is off or unproven.
	off := s.View().Config
	off.AnnounceStreamLive = true
	off.Discord.Enabled = false
	if err := s.Save(off); !errors.Is(err, ErrStreamLiveUnavailable) {
		t.Fatalf("consent with the destination off: %v, want ErrStreamLiveUnavailable", err)
	}
	unready := testService(t)
	c = unready.View().Config
	c.Discord = Destination{Enabled: true}
	c.AnnounceStreamLive = true
	unready.ready = func(string) bool { return false }
	if err := unready.Save(c); !errors.Is(err, ErrNotReady) {
		t.Fatalf("consent with unready credentials: %v, want ErrNotReady", err)
	}
	if got := unready.View().Config.Revision; got != 1 {
		t.Fatalf("a refused save moved the revision to %d", got)
	}

	// Consent is read again at publish time: withdrawn while a stream
	// waited, the announcement is dropped.
	drawn := streamLiveService(t)
	c = drawn.View().Config
	c.AnnounceStreamLive = false
	if err := drawn.Save(c); err != nil {
		t.Fatal(err)
	}
	drawn.PublishStreamLive("Walker", streamLiveWatchLink)
	if got := queuedStreamLive(t, drawn); got != 0 {
		t.Fatalf("withdrawn consent queued %d, want 0", got)
	}
	if drawn.StreamLiveEnabled() {
		t.Fatal("StreamLiveEnabled after consent was withdrawn")
	}
}

func TestPublishStreamLiveRejectsInsecureOrMalformedURLs(t *testing.T) {
	cases := map[string][]string{
		"insecure or malformed": {
			"http://example.com/live",
			"http://192.168.1.5/live",
			"javascript:alert(1)",
			"ftp://example.com/live",
			"//example.com/live",
			"https://user:pass@example.com/live",
			"https://example.com/live?token=x",
			"https://example.com/live#fragment",
			"https://",
			"",
			"not a url",
			"https://example.com/" + strings.Repeat("a", 600),
			"https://hub.example/?stream=",
			"https://hub.example/?stream",
			"https://hub.example/?stream=abc&other=1",
			"https://hub.example/?other=1&stream=abc",
			"https://hub.example/?stream=" + strings.Repeat("a", 129),
		},
		// A link is public text in a public channel: nothing in it may
		// read as a mention, markdown or a second destination.
		"mention or markdown injection": {
			"https://hub.example/?stream=<@everyone>",
			"https://hub.example/?stream=x@everyone",
			"https://hub.example/?stream=@here",
			"https://hub.example/?stream=a_b",
			"https://hub.example/?stream=a*b",
			"https://hub.example/?stream=a~b",
			"https://hub.example/?stream=a`b",
			"https://hub.example/?stream=a|b",
			"https://hub.example/?stream=a#b",
			"https://hub.example/?stream=a%40everyone",
			"https://hub.example/?stream=a%0Ab",
			"https://hub.example/?stream=a+b",
			"https://hub.example/@everyone",
			"https://hub.example/live/@here",
			"https://hub.example/_live_",
			"https://hub.example/live?x",
			"https://hub.example/li%2Fve",
			"https://hub.example//evil.example/live",
			"https://hub.example/../live",
			"https://hub.example/./live",
			"https://hub.example/live;x",
			"https://hub.example/live,x",
			"https://hub.example/live=x",
			"https://hub.example/live&x",
			"https://hub.example/live$x",
			"https://hub.example/live:x",
			"https://hub.example/live\n",
			"https://hub.example/\tlive",
		},
		// net/url accepts sub-delims and the emphasis marks in a host. The
		// host is the operator's own hub: an odd one is refused whole, since
		// a link in a public channel is not where to learn what Discord makes
		// of https://hub_x.example.
		"emphasis or sub-delim in the host": {
			"https://hub_example.com/live",
			"https://hub~example.com/live",
			"https://hub*example.com/live",
			"https://hub`example.com/live",
			"https://hu_b.example/?stream=abc",
			"https://hub!example.com/live",
			"https://hub$example.com/live",
			"https://hub'example.com/live",
			"https://hub(example.com/live",
			"https://hub+example.com/live",
			"https://hub,example.com/live",
			"https://hub;example.com/live",
			"https://hub=example.com/live",
			"https://hub\"example.com/live",
			"https://hub<example.com/live",
			"https://b\u00fccher.example/live",
			"https://hub.example.com:/live",
			"https://[::1%25zone]/live",
			"https://[fe80::1%25eth0]/live",
		},
	}
	for name, links := range cases {
		t.Run(name, func(t *testing.T) {
			for _, raw := range links {
				s := streamLiveService(t)
				s.PublishStreamLive("Walker", raw)
				if got := queuedStreamLive(t, s); got != 0 {
					t.Errorf("PublishStreamLive(%q) queued %d, want 0", raw, got)
				}
				if n := len(s.workers[Discord].jobs); n != 0 {
					t.Errorf("PublishStreamLive(%q) left %d jobs, want 0", raw, n)
				}
			}
		})
	}
}

func TestPublishStreamLiveAllowsLoopbackHTTP(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1:8080/live", "http://localhost/live", "http://[::1]/live"} {
		s := streamLiveService(t)
		s.PublishStreamLive("Walker", raw)
		if got := queuedStreamLive(t, s); got != 1 {
			t.Errorf("PublishStreamLive(%q) queued %d, want 1", raw, got)
		}
	}
}

// The host rule on its own, through the one function both callers share:
// a DNS name, an IPv4 or IPv6 literal and a numeric port are the whole
// alphabet of a host an announcement may name, and the result is the parsed
// link, never the input bytes.
func TestValidStreamLiveURLShapes(t *testing.T) {
	accepted := map[string]struct{ raw, want string }{
		"bare origin":               {"https://hub.example", "https://hub.example"},
		"bare origin with a slash":  {"https://hub.example/", "https://hub.example/"},
		"scheme and host case":      {"HTTPS://Hub.Example/?stream=a-b", "https://Hub.Example/?stream=a-b"},
		"single-label name":         {"https://hub/watch", "https://hub/watch"},
		"numeric port":              {"https://hub.example:8443/watch", "https://hub.example:8443/watch"},
		"ipv4 literal":              {"https://192.0.2.1/live", "https://192.0.2.1/live"},
		"ipv6 literal":              {"https://[2001:db8::1]/live", "https://[2001:db8::1]/live"},
		"ipv6 literal and port":     {"https://[2001:db8::1]:443/live", "https://[2001:db8::1]:443/live"},
		"nested path":               {"https://hub.example/mudcast/live", "https://hub.example/mudcast/live"},
		"loopback http with a port": {"http://127.0.0.1:8080/live", "http://127.0.0.1:8080/live"},
		"loopback ipv6 http":        {"http://[::1]/live", "http://[::1]/live"},
	}
	for name, tc := range accepted {
		t.Run(name, func(t *testing.T) {
			got, ok := ValidStreamLiveURL(tc.raw)
			if !ok || got != tc.want {
				t.Fatalf("ValidStreamLiveURL(%q) = (%q, %v), want (%q, true)", tc.raw, got, ok, tc.want)
			}
		})
	}
	refused := []string{
		// Hosts net/url accepts that carry a character Discord formats.
		"https://hub_example.com/live",
		"https://hub~example.com/live",
		"https://hub*example.com/live",
		"https://hub`example.com/live",
		"https://hu_b.example/?stream=abc",
		"https://hub!example.com/live",
		"https://hub$example.com/live",
		"https://hub'example.com/live",
		"https://hub(example.com/live",
		"https://hub+example.com/live",
		"https://hub,example.com/live",
		"https://hub;example.com/live",
		"https://hub=example.com/live",
		"https://hub\"example.com/live",
		"https://hub<example.com/live",
		// Not a name, a literal and a port.
		"https://b\u00fccher.example/live",
		"https://hub.example.com:/live",
		"https://hub.example.com:8443x/live",
		"https://[::1%25zone]/live",
		"https://[fe80::1%25eth0]/live",
		"https://hub.example.com:live/x",
		// A path or query outside the unreserved alphabet.
		"https://hub.example/_live_",
		"https://hub.example/li%2Fve",
		"https://hub.example//live",
		"https://hub.example/a/../live",
		"https://hub.example/live?x",
		"https://hub.example/?stream=a_b",
		"https://hub.example/?stream=%40everyone",
		"https://hub.example/?stream=a&b",
		"https://hub.example/?stream=a#b",
		// The usual refusals.
		"https://user:pass@hub.example/live",
		"https://@hub.example/live",
		"https://hub.example/live#fragment",
		"https://hub.example/live\n",
		" https://hub.example/live",
		"https://hub.example/live ",
		"http://hub.example/live",
		"http://192.168.1.5/live",
		"https:///live",
		"https://hub.example:bad/live",
		"//hub.example/live",
		"https:hub.example/live",
	}
	for _, raw := range refused {
		if got, ok := ValidStreamLiveURL(raw); ok {
			t.Errorf("ValidStreamLiveURL(%q) accepted it as %q", raw, got)
		}
	}
	for _, raw := range []string{"", "https://hub.example/" + strings.Repeat("a", 600)} {
		if got, ok := ValidStreamLiveURL(raw); ok {
			t.Errorf("ValidStreamLiveURL(%d bytes) accepted it as %q", len(raw), got)
		}
	}
}

// The Discord destination is opt-in (disabled by default) and the announce
// additionally requires ready credentials.
func TestPublishStreamLiveDisabledByDefault(t *testing.T) {
	s := testService(t)
	s.PublishStreamLive("Walker", streamLiveWatchLink)
	if got := queuedStreamLive(t, s); got != 0 {
		t.Fatalf("disabled destination queued %d, want 0", got)
	}

	s2 := streamLiveService(t)
	s2.ready = func(string) bool { return false }
	s2.PublishStreamLive("Walker", streamLiveWatchLink)
	if got := queuedStreamLive(t, s2); got != 0 {
		t.Fatalf("unready destination queued %d, want 0", got)
	}
	if s2.StreamLiveEnabled() {
		t.Fatal("StreamLiveEnabled with unready credentials")
	}
}

func TestPublishStreamLiveSanitizesName(t *testing.T) {
	s := streamLiveService(t)
	s.PublishStreamLive("@everyone<Walker>\nEvil", streamLiveWatchLink)
	if got := queuedStreamLive(t, s); got != 1 {
		t.Fatalf("queued = %d, want 1", got)
	}
	j := <-s.workers[Discord].jobs
	if strings.ContainsAny(j.message, "@<>\n\r") {
		t.Fatalf("unsafe message %q", j.message)
	}
	if !strings.HasPrefix(j.message, "everyoneWalkerEvil is now live on Dark Pawns: https://") {
		t.Fatalf("unexpected sanitized message %q", j.message)
	}

	s2 := streamLiveService(t)
	s2.PublishStreamLive("12345 !!!", streamLiveWatchLink)
	if got := queuedStreamLive(t, s2); got != 0 {
		t.Fatalf("empty sanitized name queued %d, want 0", got)
	}

	// Bidirectional overrides and zero-width joiners are not letters: a
	// name cannot reorder the line or hide a character of the link.
	s3 := streamLiveService(t)
	s3.PublishStreamLive("Walk\u202eer\u200b", streamLiveWatchLink)
	j = <-s3.workers[Discord].jobs
	if !strings.HasPrefix(j.message, "Walker is now live on Dark Pawns: ") {
		t.Fatalf("format characters survived in %q", j.message)
	}
}

// The link in the message is the parsed link re-encoded, and the stream id
// it carries is what the repeat guard remembers.
func TestPublishStreamLiveWatchLinkIsReencoded(t *testing.T) {
	s := streamLiveService(t)
	s.PublishStreamLive("Walker", "HTTPS://HUB.example/?stream=a-b.c.d")
	j := <-s.workers[Discord].jobs
	const want = "Walker is now live on Dark Pawns: https://HUB.example/?stream=a-b.c.d"
	if j.message != want {
		t.Fatalf("message = %q, want %q", j.message, want)
	}
	// The same stream, spelled differently, is still the same stream.
	s.PublishStreamLive("Walker", "https://hub.example/?stream=a-b.c.d")
	if q, sup := streamLiveStatus(t, s); q != 1 || sup != 1 {
		t.Fatalf("status = (stream_live %d, suppressed %d), want (1, 1)", q, sup)
	}
	// Surrounding whitespace is a fault in a server-built link, not a
	// detail to trim: the link is refused as it stands.
	s.PublishStreamLive("Avery", " "+streamLiveWatchLink)
	if q, _ := streamLiveStatus(t, s); q != 1 {
		t.Fatalf("a link with stray whitespace was announced: stream_live %d, want 1", q)
	}
}

func TestStreamLiveGuardSuppressesRepeats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := streamLiveService(t)
		s.workers[Discord].limiter = rate.NewLimiter(rate.Inf, 1)
		drain := func() {
			for {
				select {
				case <-s.workers[Discord].jobs:
				default:
					return
				}
			}
		}
		const second = "https://hub.example/?stream=walker-stream-walker-2"
		start := time.Now()
		s.PublishStreamLive("Walker", streamLiveWatchLink)
		drain()

		// The same stream again: never, for the life of the process.
		time.Sleep(time.Second)
		s.PublishStreamLive("Walker", streamLiveWatchLink)
		if q, sup := streamLiveStatus(t, s); q != 1 || sup != 1 {
			t.Fatalf("same stream again: (stream_live %d, suppressed %d), want (1, 1)", q, sup)
		}

		// A stop and re-pair yields a new stream id. Inside the cooldown it
		// is a repeat for the channel; outside it is a new session.
		time.Sleep(time.Second)
		s.PublishStreamLive("Walker", second)
		if q, sup := streamLiveStatus(t, s); q != 1 || sup != 2 {
			t.Fatalf("new stream inside the cooldown: (stream_live %d, suppressed %d), want (1, 2)", q, sup)
		}
		time.Sleep(time.Until(start.Add(streamLiveCooldown + time.Second)))
		s.PublishStreamLive("Walker", second)
		if q, sup := streamLiveStatus(t, s); q != 2 || sup != 2 {
			t.Fatalf("new stream after the cooldown: (stream_live %d, suppressed %d), want (2, 2)", q, sup)
		}

		// Names compare without case: one character, one window.
		s.PublishStreamLive("walker", "https://hub.example/?stream=walker-stream-walker-3")
		if q, sup := streamLiveStatus(t, s); q != 2 || sup != 3 {
			t.Fatalf("case variant of the same character: (stream_live %d, suppressed %d), want (2, 3)", q, sup)
		}

		// Another character is not held back by Walker's window.
		s.PublishStreamLive("Avery", "https://hub.example/?stream=avery-stream-avery-1")
		if q, _ := streamLiveStatus(t, s); q != 3 {
			t.Fatalf("another character queued: stream_live %d, want 3", q)
		}

		// A day after the last announcement, the next attempt prunes every
		// expired entry and the first stream id can be announced again.
		time.Sleep(time.Until(start.Add(streamLiveRemember + 2*streamLiveCooldown)))
		// Three streams and two names are still held: nothing is forgotten
		// until the next attempt prunes.
		if n := len(s.streamLive.tokens) + len(s.streamLive.names); n != 5 {
			t.Fatalf("guard holds %d entries before pruning, want 5", n)
		}
		s.PublishStreamLive("Walker", streamLiveWatchLink)
		if q, _ := streamLiveStatus(t, s); q != 4 {
			t.Fatalf("after the remember window: stream_live %d, want 4", q)
		}
		if n := len(s.streamLive.tokens) + len(s.streamLive.names); n != 2 {
			t.Fatalf("guard holds %d entries, want one stream and one name", n)
		}
	})
}

// The guard is bounded. At the cap announcements are refused, never an
// entry that still holds a repeat back.
func TestStreamLiveGuardBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := streamLiveService(t)
		s.workers[Discord].limiter = rate.NewLimiter(rate.Inf, 1)
		for i := range streamLiveGuardCap {
			s.PublishStreamLive(guardName(i), fmt.Sprintf("https://hub.example/?stream=s%d", i))
			select {
			case <-s.workers[Discord].jobs:
			default:
				t.Fatalf("announcement %d was not queued", i)
			}
		}
		if n := len(s.streamLive.tokens); n != streamLiveGuardCap {
			t.Fatalf("guard holds %d streams, want %d", n, streamLiveGuardCap)
		}
		s.PublishStreamLive(guardName(streamLiveGuardCap), fmt.Sprintf("https://hub.example/?stream=s%d", streamLiveGuardCap))
		if q, sup := streamLiveStatus(t, s); q != streamLiveGuardCap || sup != 1 {
			t.Fatalf("at the cap: (stream_live %d, suppressed %d), want (%d, 1)", q, sup, streamLiveGuardCap)
		}
		if n := len(s.streamLive.tokens); n != streamLiveGuardCap {
			t.Fatalf("a refused announcement grew the guard to %d", n)
		}
		// Once the window has passed the table is empty and admits again.
		time.Sleep(streamLiveRemember)
		s.PublishStreamLive(guardName(streamLiveGuardCap), "https://hub.example/?stream=fresh")
		if q, _ := streamLiveStatus(t, s); q != streamLiveGuardCap+1 {
			t.Fatalf("after the remember window: stream_live %d, want %d", q, streamLiveGuardCap+1)
		}
	})
}

// guardName is the i-th distinct letters-only character name.
func guardName(i int) string {
	var b strings.Builder
	b.WriteByte('P')
	for n := i + 1; n > 0; n = n / 26 {
		b.WriteByte(byte('a' + n%26))
	}
	return b.String()
}

// An announcement that was not queued is not recorded as announced: the
// repeat guard only ever holds messages that reached the queue.
func TestStreamLiveGuardRecordsOnlyQueuedAnnouncements(t *testing.T) {
	s := streamLiveService(t)
	s.workers[Discord].limiter = rate.NewLimiter(rate.Inf, 1)
	capacity := cap(s.workers[Discord].jobs)
	for i := range capacity {
		s.PublishStreamLive(guardName(i), fmt.Sprintf("https://hub.example/?stream=s%d", i))
	}
	if q, _ := streamLiveStatus(t, s); int(q) != capacity {
		t.Fatalf("stream_live = %d, want the queue capacity %d", q, capacity)
	}
	// The queue is full: the next announcement is refused by the queue and
	// counted as dropped, and must not be recorded as announced.
	s.PublishStreamLive(guardName(capacity), "https://hub.example/?stream=dropped")
	st := s.View().Status[Discord]
	if st.Queued != uint64(capacity) || st.Dropped != 1 || st.StreamLive != uint64(capacity) || st.StreamLiveSuppressed != 0 {
		t.Fatalf("status = %+v, want %d queued, 1 dropped, %d announced, 0 suppressed", st, capacity, capacity)
	}
	if _, recorded := s.streamLive.tokens["stream:dropped"]; recorded {
		t.Fatal("an announcement the queue refused was recorded as announced")
	}
	// Once a slot frees, the same announcement is queued and counted.
	<-s.workers[Discord].jobs
	s.PublishStreamLive(guardName(capacity), "https://hub.example/?stream=dropped")
	if q, _ := streamLiveStatus(t, s); int(q) != capacity+1 {
		t.Fatalf("stream_live = %d, want %d", q, capacity+1)
	}
}

// Consent survives a restart with its settings file, is written under its
// own key, and is absent from a file written before it existed. Removing
// the Discord credentials withdraws it.
func TestStreamLiveConsentPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notifications.json")
	legacy := filepath.Join(dir, "legacy.json")
	if err := os.WriteFile(legacy, []byte(`{"revision":4,"pushover":{"enabled":false,"events":[]},"discord":{"enabled":true,"events":["player.login"]},"heartbeat":false,"gossip":false,"gossip_notice":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := New(legacy)
	if err != nil {
		t.Fatal(err)
	}
	old.ready = func(string) bool { return true }
	if old.View().Config.AnnounceStreamLive || old.StreamLiveEnabled() {
		t.Fatal("a settings file from before the switch consents to stream announcements")
	}
	c := old.View().Config
	c.AnnounceStreamLive = true
	if err := old.Save(c); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"announce_stream_live": true`) {
		t.Fatalf("settings file does not record the consent under its own key: %s", data)
	}

	// The webhook is saved from the console: with one from the environment a
	// restart withdraws the consent (load_streamlive_test.go).
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	saved := Credentials{URL: "https://discord.com/api/webhooks/123/saved-synthetic"}
	if err := s.SaveCredentials(Discord, s.View().Config.Revision, &saved); err != nil {
		t.Fatal(err)
	}
	c = s.View().Config
	c.Discord = Destination{Enabled: true}
	c.AnnounceStreamLive = true
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	loaded, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.View().Config.AnnounceStreamLive || !loaded.StreamLiveEnabled() {
		t.Fatal("consent did not survive a reload of the settings file")
	}
	if loaded.View().Config.Revision != 3 {
		t.Fatalf("reloaded revision = %d, want 3", loaded.View().Config.Revision)
	}
}

// End to end through the delivery worker with a fake transport: the wire
// payload carries the message with mentions parsing disabled, and neither
// the logs nor the delivery status ever carry the webhook token.
func TestStreamLiveAnnouncementWireAndSecretRedaction(t *testing.T) {
	setProviderEnv(t)
	var logs strings.Builder
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	s, err := New(filepath.Join(t.TempDir(), "notifications.json"))
	if err != nil {
		t.Fatal(err)
	}
	c := s.View().Config
	c.Discord = Destination{Enabled: true}
	c.AnnounceStreamLive = true
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}

	var body string
	var calls atomic.Int32
	var fail atomic.Bool
	original := providerClient.Transport
	t.Cleanup(func() { providerClient.Transport = original })
	providerClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.String() != "https://discord.com/api/webhooks/123/private-token?wait=true" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		body = string(raw)
		if fail.Load() {
			return &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader("private-token")), Header: http.Header{}}, nil
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
	})
	s.Run(t.Context(), nil)

	s.PublishStreamLive("Walker", streamLiveWatchLink)
	waitStatus(t, s, func(st Status) bool { return st.LastSuccess != nil })
	if got := calls.Load(); got != 1 {
		t.Fatalf("transport called %d times, want 1", got)
	}
	var payload struct {
		Content         string `json:"content"`
		AllowedMentions struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
		Embeds []json.RawMessage `json:"embeds"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("payload is not JSON: %v (%s)", err, body)
	}
	if payload.Content != "Walker is now live on Dark Pawns: "+streamLiveWatchLink {
		t.Fatalf("content = %q", payload.Content)
	}
	if payload.AllowedMentions.Parse == nil || len(payload.AllowedMentions.Parse) != 0 {
		t.Fatalf("mentions are not disabled: %s", body)
	}
	if len(payload.Embeds) != 0 {
		t.Fatalf("an announcement carried embeds: %s", body)
	}
	if q, _ := streamLiveStatus(t, s); q != 1 {
		t.Fatalf("stream_live = %d, want 1", q)
	}

	// A provider failure is recorded without the token, in the status and
	// in the log alike. A different character: the first is inside its
	// cooldown.
	fail.Store(true)
	s.PublishStreamLive("Avery", "https://hub.example/?stream=avery-1")
	waitStatus(t, s, func(st Status) bool { return st.StreamLive == 2 && st.LastFailure != nil && st.LastError != "" })
	for _, text := range []string{logs.String(), s.View().Status[Discord].LastError, s.View().Status[Discord].Source} {
		if strings.Contains(text, "private-token") || strings.Contains(text, "discord.com/api/webhooks") {
			t.Fatalf("credential leaked: %q", text)
		}
	}
}

// A queued announcement is tied to the settings revision it was queued
// under: withdrawn consent, a disabled destination or replaced credentials
// before delivery drop it, as they drop every other queued event.
func TestStreamLiveQueuedAnnouncementFollowsSettings(t *testing.T) {
	setProviderEnv(t)
	changes := map[string]func(t *testing.T, s *Service){
		"consent withdrawn": func(t *testing.T, s *Service) {
			c := s.View().Config
			c.AnnounceStreamLive = false
			if err := s.Save(c); err != nil {
				t.Fatal(err)
			}
		},
		"destination disabled": func(t *testing.T, s *Service) {
			c := s.View().Config
			c.Discord.Enabled = false
			c.AnnounceStreamLive = false
			if err := s.Save(c); err != nil {
				t.Fatal(err)
			}
		},
		"credentials replaced": func(t *testing.T, s *Service) {
			other := Credentials{URL: "https://discord.com/api/webhooks/456/other-token"}
			if err := s.SaveCredentials(Discord, s.View().Config.Revision, &other); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			s, err := New(filepath.Join(t.TempDir(), "notifications.json"))
			if err != nil {
				t.Fatal(err)
			}
			c := s.View().Config
			c.Discord = Destination{Enabled: true}
			c.AnnounceStreamLive = true
			if err := s.Save(c); err != nil {
				t.Fatal(err)
			}
			s.PublishStreamLive("Walker", streamLiveWatchLink)
			change(t, s)

			var calls atomic.Int32
			original := providerClient.Transport
			t.Cleanup(func() { providerClient.Transport = original })
			providerClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
			})
			s.Run(t.Context(), nil)
			// A later test send proves the worker drained the queue: whatever
			// was ahead of it was dropped, not delivered.
			if err := s.Test(Discord); err != nil {
				t.Fatal(err)
			}
			waitStatus(t, s, func(st Status) bool { return st.LastSuccess != nil })
			time.Sleep(50 * time.Millisecond)
			if got := calls.Load(); got != 1 {
				t.Fatalf("provider received %d requests, want only the test send", got)
			}
		})
	}
}

// The console's test send proves the destination with a line that says it
// is a test. It is not, and can never be, a stream announcement.
func TestStreamLiveTestSendIsNotAnAnnouncement(t *testing.T) {
	s := streamLiveService(t)
	if err := s.Test(Discord); err != nil {
		t.Fatal(err)
	}
	j := <-s.workers[Discord].jobs
	if !j.test || !strings.HasPrefix(j.message, "Test notification.") {
		t.Fatalf("test send = %+v", j)
	}
	if strings.Contains(j.message, "is now live") || strings.Contains(j.message, "http") {
		t.Fatalf("test send looks like an announcement: %q", j.message)
	}
	if q, _ := streamLiveStatus(t, s); q != 0 {
		t.Fatalf("a test send counted as an announcement: %d", q)
	}
	if len(s.streamLive.tokens) != 0 {
		t.Fatal("a test send was recorded by the repeat guard")
	}
}
