package mudlog

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestNtfyKickRemovesSupersededSubscriber(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var handlerOnce sync.Once
	var releaseOnce sync.Once
	releasePost := func() { releaseOnce.Do(func() { close(release) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		handlerOnce.Do(func() { close(entered); <-release })
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	defer releasePost()

	feed := NewFeed(1024, 32)
	feed.Start()
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); feed.Stop() }()
	cfg := &NtfyConfig{URL: server.URL, MinLevel: 31, MinType: 1, RatePerMin: 1000}
	sub := feed.SubscribeNtfy(ctx, cfg, server.Client())
	waitFor(t, "initial subscriber", func() bool {
		feed.mu.Lock()
		defer feed.mu.Unlock()
		return len(feed.subs) == 1
	})
	feed.mu.Lock()
	var original *subscriber
	for original = range feed.subs {
		break
	}
	feed.mu.Unlock()
	feed.Tap("", "blocking event", 1, 31, false)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("ntfy post did not block")
	}
	for range 400 {
		feed.Tap("", "overflow event", 1, 31, false)
	}
	waitFor(t, "subscriber kick", func() bool { return original.gone.Load() })
	releasePost()
	waitFor(t, "replacement subscriber", func() bool {
		feed.mu.Lock()
		defer feed.mu.Unlock()
		for subscriber := range feed.subs {
			if subscriber != original && !subscriber.gone.Load() {
				return true
			}
		}
		return false
	})
	waitFor(t, "first post completion", func() bool { return sub.Stats().Posted > 0 })
	feed.mu.Lock()
	count := len(feed.subs)
	feed.mu.Unlock()
	if count != 1 {
		t.Fatalf("feed retains %d subscribers after kick recovery, want 1", count)
	}
}
