package replay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/observer/internal/replay"
	"github.com/zax0rz/darkpawns/pkg/observer"
	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

func measure(t *testing.T, samples []time.Duration, name string) {
	t.Helper()
	slices.Sort(samples)
	t.Logf("%s n=%d median=%s p95=%s max=%s", name, len(samples), samples[len(samples)/2], samples[len(samples)*95/100], samples[len(samples)-1])
}

func TestDay(t *testing.T) {
	if os.Getenv("OBSERVER_BENCH") != "1" {
		t.Skip("set OBSERVER_BENCH=1")
	}
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "day.sqlite")
	s, err := replay.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := time.Now()
	tracks := make([]replay.Track, 5)
	var timings []time.Duration
	for first := 1; first <= 86400; first += 240 {
		for worker := range 5 {
			track := replay.Track{ID: fmt.Sprint(worker), Origin: "Benchmark", Run: "24h", Name: fmt.Sprintf("Sample%d", worker)}
			batch := make([]wire.Event, 0, 240)
			for i := int64(first); i < int64(first+240); i++ {
				e := wire.Event{ID: i, Tick: i * 1000000, At: 1780000000000 + i*1000, Pulse: i * 10, Kind: "output", Source: "terminal", Text: "A rat scratches you.\r\n"}
				switch i % 12 {
				case 0:
					e.Text = "You flee head over heels.\r\n"
				case 1:
					e.Kind = "prompt"
					e.Text = "5H 100M 83V > "
					e.State = &wire.Sheet{Vitals: &wire.Vitals{HP: 5, MaxHP: 21, Mana: 100, MaxMana: 100, Move: 83, MaxMove: 89}, Inventory: []string{"a brass key", "a loaf of bread"}, Equipment: []string{"Body · a frayed tunic"}, Abilities: []string{"Strength · good", "Wisdom · very good"}, Practice: "kick (poor)", Room: "South Road", Class: "Thief", Race: "Human", Level: 1, Wimpy: 5}
				case 2:
					e.Kind = "executed"
					e.Text = "kill rat"
				case 3:
					e.Kind = "round"
					e.Text = ""
					e.Vitals = &wire.Vitals{HP: 8, MaxHP: 21}
				}
				batch = append(batch, e)
			}
			one := time.Now()
			tracks[worker], err = s.Append(ctx, track, batch)
			if err != nil {
				t.Fatal(err)
			}
			timings = append(timings, time.Since(one))
		}
	}
	elapsed := time.Since(start)
	stat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	t.Logf("432000 events 5 sessions accelerated in %s = %.0f/s; main DB bytes %d heap alloc %d", elapsed, 432000/elapsed.Seconds(), stat.Size(), mem.Alloc)
	measure(t, timings, "commit 240")
	var seeks, searches, traces, allSessions []time.Duration
	for i := range 100 {
		key := tracks[i%5].Key
		one := time.Now()
		v, err := s.View(ctx, replay.Cursor{Key: key, ID: int64(1 + (i*7319)%86400)})
		if err != nil || len(v.Lines) > 140 || v.Sheet == nil {
			t.Fatal(err)
		}
		seeks = append(seeks, time.Since(one))
		one = time.Now()
		hits, err := s.Search(ctx, replay.Filter{Key: key, Text: []string{"flee", "scratches", "rat", "phantom"}[i%4]})
		if err != nil || i%4 != 3 && len(hits) != 50 {
			t.Fatal(err, len(hits))
		}
		searches = append(searches, time.Since(one))
		one = time.Now()
		trace, err := s.Trace(ctx, key)
		if err != nil || len(trace) != 180 {
			t.Fatal(err, len(trace))
		}
		traces = append(traces, time.Since(one))
		one = time.Now()
		hits, err = s.Search(ctx, replay.Filter{Text: []string{"flee", "scratches", "rat", "phantom"}[i%4]})
		if err != nil || i%4 != 3 && len(hits) != 50 || i%4 == 3 && len(hits) != 0 {
			t.Fatal(err, len(hits))
		}
		allSessions = append(allSessions, time.Since(one))
	}
	measure(t, allSessions, "library search")
	measure(t, seeks, "seek")
	measure(t, searches, "search")
	measure(t, traces, "timeline")
}

func withGame(t *testing.T) (*observer.Hub, string, string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("server-side grant fixtures require POSIX directory modes")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("c", 64)
	names := []string{"Wren", "Rook", "Hester", "Lark", "Sable", "Fen", "Vigil", "Perrin"}
	g := observer.Grant{Hash: observer.Digest(key), Expires: time.Now().Add(time.Hour), Players: map[string]int{}, Rights: wire.Rights{Roster: true, Live: true, History: true, Export: true}}
	for i, n := range names {
		g.Players[n] = i + 1
	}
	buf, _ := json.Marshal(g)
	f := filepath.Join(dir, "test.json")
	if err := os.WriteFile(f, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := observer.Open(t.Context(), dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.StripPrefix("/observer", h.Handler()))
	t.Cleanup(srv.Close)
	return h, srv.URL, key, f
}

func TestSustained(t *testing.T) {
	if os.Getenv("OBSERVER_LIVE_BENCH") != "1" {
		t.Skip("set OBSERVER_LIVE_BENCH=1")
	}
	h, url, key, _ := withGame(t)
	store, err := replay.Open(filepath.Join(t.TempDir(), "live.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var sources []*observer.Source
	names := []string{"Wren", "Rook", "Hester", "Lark", "Sable", "Fen", "Vigil", "Perrin"}
	for i, name := range names {
		s := h.Start(name, i+1, "login")
		sources = append(sources, s)
	}
	r, err := replay.NewRemote(url, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := r.SignIn(t.Context()); err != nil {
		t.Fatal(err)
	}
	l, err := replay.NewLink(t.Context(), r, store, true)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	clock := time.NewTicker(100 * time.Millisecond)
	defer clock.Stop()
	sampler := time.NewTicker(25 * time.Millisecond)
	defer sampler.Stop()
	begin := time.Now()
	var lags, handoff []time.Duration
	// Every source has one login (#1), 1200 timed events and a logout.
	// Record the first observation of each committed ID, including every
	// member of a batch. This bounds commit latency from above by including
	// the sampler's delay and the cost of reading back SQLite metadata.
	sent := map[string][]time.Time{}
	counts := map[string]int64{}
	sample := func() []replay.Track {
		list, err := store.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		for i := range list {
			tr := &list[i]
			if tr.Partial || tr.First != 1 || tr.Last < counts[tr.Name] {
				t.Fatal("gap or rewind", tr)
			}
			for id := max(2, counts[tr.Name]+1); id <= min(1201, tr.Last); id++ {
				lags = append(lags, now.Sub(sent[tr.Name][id-2]))
			}
			counts[tr.Name] = tr.Last
		}
		return list
	}
	for i := 0; i < 1200; {
		select {
		case <-sampler.C:
			sample()
			continue
		case <-clock.C:
		}
		for j, s := range sources {
			e := wire.Event{Kind: "output", Source: "terminal", Text: "You flee head over heels.\r\n"}
			if i%10 == 0 {
				e.Kind = "prompt"
				e.Text = "5H 100M 83V > "
				e.State = &wire.Sheet{Vitals: &wire.Vitals{HP: 5, MaxHP: 21}, Wimpy: 5, Inventory: []string{"a key"}}
				if j < 3 {
					e.State.Party = "synthetic"
				}
			}
			at := time.Now()
			s.Send(e)
			handoff = append(handoff, time.Since(at))
			sent[names[j]] = append(sent[names[j]], at)
		}
		i++
		if i == 50 || i == 600 || i == 1190 {
			list := sample()
			if len(list) != 8 {
				t.Fatalf("expected eight streams: %+v", l.Status())
			}
			for j := range list {
				tr := &list[j]
				v, err := store.View(t.Context(), replay.Cursor{Key: tr.Key})
				if err != nil || v.Sheet == nil || len(v.Lines) > 140 {
					t.Fatal("invalid live view", err)
				}
				grouped := slices.Contains(names[:3], tr.Name)
				if grouped && len(v.Peers) != 2 || !grouped && len(v.Peers) != 0 {
					t.Fatal("wrong party membership", tr.Name, v.Peers)
				}
			}
		}
	}
	for _, s := range sources {
		s.End("logout")
	}
	deadline := time.Now().Add(6 * time.Second)
	for {
		list := sample()
		ok := len(list) == 8
		for _, tr := range list {
			if tr.Last != 1202 || tr.Partial {
				ok = false
			}
		}
		if ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("incomplete live archive", list, l.Status())
		}
		<-sampler.C
	}
	if len(lags) != 9600 {
		t.Fatal("incomplete latency sampling", len(lags))
	}
	t.Logf("8 independent HTTP streams, first 3 grouped, 80 events/sec, 9616 ordered events in %s", time.Since(begin))
	measure(t, lags, "send to first durable read, sampled every 25ms")
	measure(t, handoff, "server send")
}
