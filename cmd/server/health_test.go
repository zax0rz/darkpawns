package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zax0rz/darkpawns/internal/loophealth"
	"github.com/zax0rz/darkpawns/pkg/apidoc"
	"github.com/zax0rz/darkpawns/pkg/engine"
)

// healthProbe serves /health the way main does and returns a function that
// asks it once.
func healthProbe(tracker *loophealth.Tracker) func() *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	apidoc.RegisterHealth(apidoc.New().NewAPI(mux), tracker.Check)
	return func() *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/health", nil))
		return response
	}
}

// TestHealthReportsStalledGameLoop reproduces the 2026-12-23 production freeze:
// a callback blocks forever while the HTTP side keeps answering. It drives the
// real game loop on synctest's clock.
func TestHealthReportsStalledGameLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tracker := loophealth.NewTracker()
		probe := healthProbe(tracker)
		block := make(chan struct{})
		release := sync.OnceFunc(func() { close(block) })
		blockFrom := time.Now().Add(time.Hour)
		loop := engine.NewGameLoop(engine.GameLoopCallbacks{
			OnDrainInput: func() {
				if !time.Now().Before(blockFrom) {
					<-block
				}
			},
			OnEndOutputTurn: tracker.PulseCompleted,
		})
		loop.Start(context.Background())
		defer loop.Stop()
		defer release()

		// Long past the stall limit, a progressing loop keeps the historical
		// bytes that existing callers match on.
		time.Sleep(59 * time.Minute)
		if r := probe(); r.Code != http.StatusOK || r.Body.String() != "OK\n" {
			t.Fatalf("progressing loop: %d %q", r.Code, r.Body)
		}

		time.Sleep(time.Minute + loophealth.StallAfter - time.Second)
		if r := probe(); r.Code != http.StatusOK {
			t.Fatalf("a pause inside the limit was reported as a stall: %d %q", r.Code, r.Body)
		}
		time.Sleep(2 * time.Second)
		r := probe()
		if r.Code != http.StatusServiceUnavailable || !strings.Contains(r.Body.String(), "game loop stalled") {
			t.Fatalf("stalled loop: %d %q, want 503", r.Code, r.Body)
		}
		if got := r.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
			t.Fatalf("Content-Type = %q", got)
		}

		release()
		time.Sleep(time.Second)
		if r := probe(); r.Code != http.StatusOK {
			t.Fatalf("recovered loop: %d %q", r.Code, r.Body)
		}
	})
}

// The launcher and the update health gate wait for 200 while the server boots,
// so a loop that has not completed its first pulse is healthy. It is not
// healthy forever: a first pulse that never finishes is a stall too.
func TestHealthBeforeFirstPulse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		probe := healthProbe(loophealth.NewTracker())
		for _, step := range []struct {
			advance time.Duration
			want    int
		}{
			{0, http.StatusOK},
			{loophealth.StallAfter - time.Second, http.StatusOK},
			{2 * time.Second, http.StatusServiceUnavailable},
		} {
			time.Sleep(step.advance)
			if r := probe(); r.Code != step.want {
				t.Fatalf("no pulse after another %v: %d, want %d", step.advance, r.Code, step.want)
			}
		}
	})
}

// Under DP_CLOCK pulses advance only when the harness asks, so a long silence
// is normal both before the first pumped pulse and after one.
func TestHealthWithFrozenClock(t *testing.T) {
	t.Setenv("DP_CLOCK", "1")
	synctest.Test(t, func(t *testing.T) {
		tracker := loophealth.NewTracker()
		probe := healthProbe(tracker)
		loop := engine.NewGameLoop(engine.GameLoopCallbacks{OnEndOutputTurn: tracker.PulseCompleted})
		loop.Start(context.Background())
		time.Sleep(time.Hour)
		if r := probe(); r.Code != http.StatusOK {
			t.Fatalf("frozen clock before any pulse: %d %q", r.Code, r.Body)
		}
		if err := loop.PumpPulses(1); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		if r := probe(); r.Code != http.StatusOK {
			t.Fatalf("frozen clock after a pumped pulse: %d %q", r.Code, r.Body)
		}
	})
}
