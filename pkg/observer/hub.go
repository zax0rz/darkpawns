// Package observer owns a bounded, optional spectator feed. Neither HTTP
// readers nor the grants filesystem share a lock with game producers.
package observer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

const (
	maxTracks = 64
	maxEvents = 8192
	maxBytes  = 4 << 20
	maxFrame  = 64 << 10
	pageSize  = 64
)

type Hub struct {
	salt   string
	hello  wire.Hello
	start  time.Time
	access atomic.Pointer[permissions]
	pulse  atomic.Int64
	next   atomic.Uint64
	queue  chan packet
	mu     sync.RWMutex // consumer and readers only
	tracks map[string]*track
}
type track struct {
	wire.Session
	player   int
	src      *Source
	rows     []entry
	size     int
	snapshot wire.Event
}
type (
	entry struct {
		event wire.Event
		size  int
	}
	packet struct {
		src   *Source
		event wire.Event
		lost  int64
	}
	Source struct {
		hub      *Hub
		id, name string
		player   int
		serial   uint64
		drops    atomic.Int64
		ended    atomic.Bool
	}
)

func Open(ctx context.Context, dir, build string) (*Hub, error) {
	g, err := readGrants(dir)
	if err != nil {
		return nil, err
	}
	var id [16]byte
	rand.Read(id[:])
	var salt [32]byte
	rand.Read(salt[:])
	h := &Hub{salt: hex.EncodeToString(salt[:]), hello: wire.Hello{Version: wire.Version, Run: hex.EncodeToString(id[:]), Build: build}, start: time.Now(), queue: make(chan packet, 1024), tracks: map[string]*track{}}
	h.install(g)
	go h.consume(ctx)
	go h.reload(ctx, dir)
	return h, nil
}

func (h *Hub) reload(ctx context.Context, dir string) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	failed := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			g, err := readGrants(dir)
			if err != nil && !failed {
				slog.Error("Observer denied all access", "error", err)
			}
			failed = err != nil
			h.mu.Lock()
			h.install(g)
			for id, t := range h.tracks {
				if !t.src.permitted() {
					// A reissued grant must never restart an old ID at event 1.
					t.src.ended.Store(true)
					delete(h.tracks, id)
				}
			}
			h.mu.Unlock()
		}
	}
}

func (h *Hub) Enabled(name string, player int) bool {
	return h != nil && player > 0 && time.Now().Before(h.access.Load().enabled[identity{name, player}].until)
}
func (h *Hub) Pulse() { h.pulse.Add(1) }
func (h *Hub) Start(name string, player int, kind string) *Source {
	if h == nil || player <= 0 {
		return nil
	}
	v := h.access.Load().enabled[identity{name, player}]
	if !time.Now().Before(v.until) {
		return nil
	}
	s := &Source{hub: h, id: h.hello.Run + "-" + strconv.FormatUint(h.next.Add(1), 10), name: name, player: player, serial: v.serial}
	s.Send(wire.Event{Kind: kind, Source: "server"})
	return s
}

func (s *Source) permitted() bool {
	v := s.hub.access.Load().enabled[identity{s.name, s.player}]
	return s.serial == v.serial && time.Now().Before(v.until)
}

func (s *Source) Active() bool { return s != nil && !s.ended.Load() && s.permitted() }

func (s *Source) Send(e wire.Event) {
	if !s.Active() {
		return
	}
	s.offer(e)
}

func (s *Source) End(kind string) {
	if s != nil && !s.ended.Swap(true) {
		s.offer(wire.Event{Kind: kind, Source: "server"})
	}
}

func (s *Source) offer(e wire.Event) {
	now := time.Now()
	e.At = now.UnixMilli()
	e.Tick = now.Sub(s.hub.start).Microseconds()
	e.Pulse = s.hub.pulse.Load()
	if len(e.Text) > maxFrame {
		s.drops.Add(1)
		return
	}
	n := s.drops.Swap(0)
	select {
	case s.hub.queue <- packet{s, e, n}:
	default:
		s.drops.Add(n + 1)
	}
}

func (h *Hub) consume(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case p := <-h.queue:
			h.append(p)
		case <-tick.C:
			h.mu.Lock()
			for id, t := range h.tracks {
				if len(h.queue) == 0 && !t.Ended && t.src != nil {
					if n := t.src.drops.Swap(0); n > 0 {
						now := time.Now()
						e := wire.Event{At: now.UnixMilli(), Tick: now.Sub(h.start).Microseconds(), Pulse: h.pulse.Load(), Kind: "gap", Source: "server", Text: strconv.FormatInt(n, 10) + " events dropped"}
						t.add(e, 160)
						if t.src.ended.Load() {
							e.Kind = "disconnected"
							e.Text = ""
							t.add(e, 160)
						}
					}
				}
				if t.Ended && time.Since(time.UnixMilli(t.Updated)) > time.Hour {
					delete(h.tracks, id)
				}
			}
			h.mu.Unlock()
		}
	}
}

func (h *Hub) append(p packet) {
	s, e := p.src, p.event
	data, err := json.Marshal(e)
	if err != nil || len(data) > maxFrame {
		e = wire.Event{At: e.At, Tick: e.Tick, Pulse: e.Pulse, Kind: "gap", Source: "server", Text: "Oversize event omitted"}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	// End may already have queued a legitimate terminal event. Validate
	// the permission interval here, not the source's producer-side bit.
	if !s.permitted() {
		return
	}
	t := h.tracks[s.id]
	if t == nil {
		if len(h.tracks) >= maxTracks {
			var oldest *track
			for _, v := range h.tracks {
				if v.Ended && (oldest == nil || v.Updated < oldest.Updated) {
					oldest = v
				}
			}
			if oldest == nil {
				s.drops.Add(1)
				return
			}
			delete(h.tracks, oldest.ID)
		}
		t = &track{ID: s.id, Name: s.name, player: s.player, src: s}
		h.tracks[s.id] = t
	}
	if t.Ended {
		return
	}
	if n := p.lost; n > 0 {
		t.add(wire.Event{At: e.At, Tick: e.Tick, Pulse: e.Pulse, Kind: "gap", Source: "server", Text: strconv.FormatInt(n, 10) + " events dropped"}, 160)
	}
	t.add(e, min(len(data), maxFrame))
}

func (t *track) add(e wire.Event, size int) {
	t.Last++
	e.ID = t.Last
	t.Updated = e.At
	switch e.Kind {
	case "logout", "forced rent", "death", "disconnected", "revoked":
		t.Ended = true
		t.snapshot = wire.Event{}
	case "link-dead":
		t.Linkless = true
		t.snapshot = e
	case "gap":
		t.snapshot = e
	}
	if e.State != nil {
		t.snapshot = e
	}
	if e.Vitals != nil && t.snapshot.State != nil {
		st := *t.snapshot.State
		st.Vitals = e.Vitals
		basis := t.snapshot.SheetID
		if basis == 0 {
			basis = t.snapshot.ID
		}
		t.snapshot = e
		t.snapshot.State = &st
		t.snapshot.SheetID = basis
	}
	t.rows = append(t.rows, entry{e, size})
	t.size += size
	for len(t.rows) > maxEvents || t.size > maxBytes {
		t.size -= t.rows[0].size
		t.rows[0] = entry{}
		t.rows = t.rows[1:]
	}
	t.First = t.rows[0].event.ID
}

// Group is a per-run opaque identifier for actual group membership.
func (h *Hub) Group(leader int) string { return Digest(h.salt + strconv.Itoa(leader))[:24] }
