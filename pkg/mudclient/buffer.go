package mudclient

import (
	"slices"
	"strings"
	"sync"
	"time"
)

const defaultBufferCap = 2048

// EventBuffer is a bounded, thread-safe ring buffer of monotonically sequenced
// game observations supporting Since(afterSeq) queries.
type EventBuffer struct {
	mu      sync.RWMutex
	cap     int
	nextSeq uint64
	events  []Event
}

// NewEventBuffer constructs an EventBuffer with capacity maxEvents.
func NewEventBuffer(maxEvents int) *EventBuffer {
	if maxEvents <= 0 {
		maxEvents = defaultBufferCap
	}
	return &EventBuffer{
		cap:    maxEvents,
		events: make([]Event, 0, min(maxEvents, 256)),
	}
}

// Append assigns the next monotonic sequence number and stores the event.
func (b *EventBuffer) Append(ev Event) uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextSeq++
	ev.Seq = b.nextSeq
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	if len(b.events) >= b.cap {
		// Drop oldest half when full to keep amortized O(1).
		drop := b.cap / 4
		if drop < 1 {
			drop = 1
		}
		copy(b.events, b.events[drop:])
		b.events = b.events[:len(b.events)-drop]
	}
	b.events = append(b.events, ev)
	return ev.Seq
}

// LatestSeq returns the highest sequence number assigned so far (0 if empty).
func (b *EventBuffer) LatestSeq() uint64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.nextSeq
}

// Since returns all buffered events with Seq > afterSeq, along with the latest
// sequence number at the moment of the snapshot.
func (b *EventBuffer) Since(afterSeq uint64) ([]Event, uint64) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	latest := b.nextSeq
	if len(b.events) == 0 || afterSeq >= latest {
		return []Event{}, latest
	}
	out := make([]Event, 0)
	for _, ev := range b.events {
		if ev.Seq > afterSeq {
			out = append(out, ev)
		}
	}
	return out, latest
}

// RecentTranscript returns up to limit recent text blocks joined into a string.
func (b *EventBuffer) RecentTranscript(limit int) string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if limit <= 0 {
		limit = 50
	}
	texts := make([]string, 0, limit)
	for i := len(b.events) - 1; i >= 0 && len(texts) < limit; i-- {
		if b.events[i].Kind == EventText && b.events[i].Text != "" {
			texts = append(texts, b.events[i].Text)
		}
	}
	var sb strings.Builder
	for _, text := range slices.Backward(texts) {
		sb.WriteString(text)
	}
	return sb.String()
}
