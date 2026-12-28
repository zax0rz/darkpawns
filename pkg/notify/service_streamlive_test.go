package notify

import (
	"strings"
	"testing"
)

func streamLiveService(t *testing.T) *Service {
	t.Helper()
	s := testService(t)
	c := s.View().Config
	c.Discord = Destination{Enabled: true, Events: []string{Login}}
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	return s
}

func queuedStreamLive(t *testing.T, s *Service) uint64 {
	t.Helper()
	return s.View().Status[Discord].Queued
}

func TestPublishStreamLiveQueuesHTTPSAnnounce(t *testing.T) {
	s := streamLiveService(t)
	s.PublishStreamLive("Walker", "https://darkpawns.org/live")
	if got := queuedStreamLive(t, s); got != 1 {
		t.Fatalf("queued = %d, want 1", got)
	}
	select {
	case j := <-s.workers[Discord].jobs:
		want := "Walker is now live on Dark Pawns: https://darkpawns.org/live"
		if j.message != want {
			t.Fatalf("message = %q, want %q", j.message, want)
		}
	default:
		t.Fatal("queued job missing")
	}
}

func TestPublishStreamLiveRejectsInsecureOrMalformedURLs(t *testing.T) {
	cases := []string{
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
	}
	for _, raw := range cases {
		s := streamLiveService(t)
		s.PublishStreamLive("Walker", raw)
		if got := queuedStreamLive(t, s); got != 0 {
			t.Errorf("PublishStreamLive(%q) queued %d, want 0", raw, got)
		}
		if n := len(s.workers[Discord].jobs); n != 0 {
			t.Errorf("PublishStreamLive(%q) left %d jobs, want 0", raw, n)
		}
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

// The Discord destination is opt-in (disabled by default) and the announce
// additionally requires ready credentials.
func TestPublishStreamLiveDisabledByDefault(t *testing.T) {
	s := testService(t)
	s.PublishStreamLive("Walker", "https://darkpawns.org/live")
	if got := queuedStreamLive(t, s); got != 0 {
		t.Fatalf("disabled destination queued %d, want 0", got)
	}

	s2 := streamLiveService(t)
	s2.ready = func(string) bool { return false }
	s2.PublishStreamLive("Walker", "https://darkpawns.org/live")
	if got := queuedStreamLive(t, s2); got != 0 {
		t.Fatalf("unready destination queued %d, want 0", got)
	}
}

func TestPublishStreamLiveSanitizesName(t *testing.T) {
	s := streamLiveService(t)
	s.PublishStreamLive("@everyone<Walker>\nEvil", "https://darkpawns.org/live")
	if got := queuedStreamLive(t, s); got != 1 {
		t.Fatalf("queued = %d, want 1", got)
	}
	j := <-s.workers[Discord].jobs
	if strings.ContainsAny(j.message, "@<>\n\r") {
		t.Fatalf("unsafe message %q", j.message)
	}

	s2 := streamLiveService(t)
	s2.PublishStreamLive("12345 !!!", "https://darkpawns.org/live")
	if got := queuedStreamLive(t, s2); got != 0 {
		t.Fatalf("empty sanitized name queued %d, want 0", got)
	}
}
