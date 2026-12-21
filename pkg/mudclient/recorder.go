package mudclient

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// TrajectoryRecord is one JSONL row captured for offline evaluation or
// demonstration dataset curation.
type TrajectoryRecord struct {
	// source lets Record recover skipped events solely for line redaction.
	// It is never serialized. Events remains the requested observation window.
	source *EventBuffer

	SessionID      string        `json:"session_id"`
	Mode           Mode          `json:"mode"`
	Timestamp      time.Time     `json:"ts"`
	Seq            uint64        `json:"seq"`
	Action         string        `json:"action"` // "command", "observe", "wait"
	Command        string        `json:"command,omitempty"`
	Text           string        `json:"text"`
	StateBefore    StateSnapshot `json:"state_before"`
	StateAfter     StateSnapshot `json:"state_after"`
	Events         []Event       `json:"events"`
	PromptReceived bool          `json:"prompt_received"`
}

// Recorder writes structured JSONL trajectory files. By default private
// communications (tell, reply, group, clan) are excluded from capture,
// including lines split across TCP reads or observation boundaries.
type Recorder struct {
	mu                  sync.Mutex
	file                *os.File
	includePrivateComms bool
	lineState           map[string]*sessionLineState
}

type sessionLineState struct {
	discardToBoundary bool
	partial           string
	lastSeq           uint64
	lastTextSeq       uint64
	bySeq             map[uint64]redactedEntry
	order             []uint64
}

type redactedEntry struct {
	ev   Event
	keep bool
}

const (
	maxPartialLineBytes = 4096
	maxCachedRedactions = 4096
)

func (st *sessionLineState) store(seq uint64, entry redactedEntry) {
	if st.bySeq == nil {
		st.bySeq = make(map[uint64]redactedEntry)
	}
	if _, exists := st.bySeq[seq]; !exists {
		st.order = append(st.order, seq)
		if len(st.order) > maxCachedRedactions {
			evict := st.order[0]
			st.order = st.order[1:]
			delete(st.bySeq, evict)
		}
	}
	st.bySeq[seq] = entry
}

func (st *sessionLineState) appendKeptText(seq uint64, text string) {
	if text == "" || seq == 0 {
		return
	}
	entry, ok := st.bySeq[seq]
	if !ok {
		return
	}
	entry.ev.Text += text
	entry.keep = true
	st.bySeq[seq] = entry
}

func (st *sessionLineState) flushLine(targetSeq uint64, includeNewline bool) {
	assembled := st.partial
	st.partial = ""
	if assembled == "" && !includeNewline {
		return
	}
	if isPrivateLine(assembled) {
		return
	}
	if includeNewline {
		assembled += "\n"
	}
	st.appendKeptText(targetSeq, assembled)
}

// ingest processes one event in strict monotonic sequence order, redacting
// private channels and lines once and caching the finalized result by Seq.
func (st *sessionLineState) ingest(ev Event) {
	if ev.Seq <= st.lastSeq {
		return
	}
	// A gap can start us in the middle of a private line after eviction.
	if ev.Seq != st.lastSeq+1 {
		st.partial = ""
		st.discardToBoundary = true
	}
	st.lastSeq = ev.Seq

	if ev.Kind == EventChannel && isPrivateChannel(ev.Channel) {
		st.store(ev.Seq, redactedEntry{keep: false})
		return
	}
	if ev.Kind == EventPrompt {
		st.discardToBoundary = false
		if st.partial != "" {
			st.flushLine(st.lastTextSeq, false)
		}
		st.store(ev.Seq, redactedEntry{ev: ev, keep: true})
		return
	}
	if ev.Kind != EventText {
		st.store(ev.Seq, redactedEntry{ev: ev, keep: true})
		return
	}

	evCopy := ev
	evCopy.Text = ""
	st.store(ev.Seq, redactedEntry{ev: evCopy, keep: false})
	st.lastTextSeq = ev.Seq

	if st.discardToBoundary {
		_, suffix, ok := strings.Cut(ev.Text, "\n")
		if !ok {
			return
		}
		ev.Text = suffix
		st.discardToBoundary = false
	}
	parts := strings.Split(ev.Text, "\n")
	for i, part := range parts {
		st.partial += part
		if i < len(parts)-1 {
			st.flushLine(ev.Seq, true)
		} else if len(st.partial) > maxPartialLineBytes {
			st.partial = ""
			st.discardToBoundary = true
		}
	}
}

// NewRecorder creates a JSONL trajectory recorder writing to path.
func NewRecorder(path string, includePrivateComms bool) (*Recorder, error) {
	clean := filepath.Clean(path)
	if err := os.MkdirAll(filepath.Dir(clean), 0o750); err != nil {
		return nil, fmt.Errorf("create trajectory dir: %w", err)
	}
	f, err := os.OpenFile(clean, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) // #nosec G304 -- operator-configured trajectory output path
	if err != nil {
		return nil, fmt.Errorf("open trajectory file: %w", err)
	}
	return &Recorder{
		file:                f,
		includePrivateComms: includePrivateComms,
		lineState:           make(map[string]*sessionLineState),
	}, nil
}

// Record appends one sanitized trajectory row.
func (r *Recorder) Record(rec TrajectoryRecord) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return nil
	}
	if !r.includePrivateComms {
		st := r.lineState[rec.SessionID]
		if st == nil {
			st = &sessionLineState{}
			r.lineState[rec.SessionID] = st
		}
		// Advance the privacy filter over the whole stream through this
		// snapshot, even if the caller only requested a suffix of it.
		if rec.source != nil && rec.Seq > st.lastSeq {
			events, _ := rec.source.Since(st.lastSeq)
			for _, ev := range events {
				if ev.Seq > rec.Seq {
					break
				}
				st.ingest(ev)
			}
		}
		rec = redactPrivateCommsWithState(rec, st)
	}
	// The ordinary transcript already carries help. Do not record a second
	// copy outside the text redactor or modify the live observation slice.
	copied := false
	for i, ev := range rec.Events {
		if ev.Kind == EventGMCP && ev.Package == "Help.Topic" {
			if !copied {
				rec.Events = slices.Clone(rec.Events)
				copied = true
			}
			rec.Events[i].Help = nil
		}
	}
	if rec.Events == nil {
		rec.Events = []Event{}
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = r.file.Write(data)
	return err
}

// Close flushes and closes the underlying trajectory file.
func (r *Recorder) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return nil
	}
	err := r.file.Close()
	r.file = nil
	return err
}

func isPrivateChannel(channel string) bool {
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case "tell", "group", "clan":
		return true
	default:
		return false
	}
}

func isPrivateCommand(cmd string) bool {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(cmd)))
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "tell", "t", "reply", "rep", "gsay", "gtell", "gt", "ctell", "ct":
		return true
	default:
		return false
	}
}

func isPrivateLine(line string) bool {
	low := strings.ToLower(line)
	return strings.Contains(low, " tells you, ") || strings.Contains(low, "you tell ") ||
		strings.Contains(low, " tells the group, ") || strings.Contains(low, "you tell the group, ") ||
		strings.Contains(low, " tells the clan, ") || strings.Contains(low, "you tell the clan, ")
}

func stripPrivateLines(text string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if isPrivateLine(line) {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// redactPrivateComms removes private commands, private channel events, and
// private text lines — including lines split across multiple EventText chunks.
func redactPrivateComms(rec TrajectoryRecord) TrajectoryRecord {
	return redactPrivateCommsWithState(rec, nil)
}

// redactPrivateCommsWithState redacts private communications once per
// monotonic Event.Seq when st is non-nil, making recording privacy independent
// of overlapping, retried, or historical observation windows.
func redactPrivateCommsWithState(rec TrajectoryRecord, st *sessionLineState) TrajectoryRecord {
	if isPrivateCommand(rec.Command) {
		rec.Command = "[redacted-private-comm]"
	}

	// Sequenced stream path: ingest each unseen Seq once in order, then emit
	// only the finalized non-private entries for the requested window.
	if st != nil && hasSequencedEvents(rec.Events) {
		for _, ev := range rec.Events {
			if ev.Seq > st.lastSeq {
				st.ingest(ev)
			}
		}
		compacted := make([]Event, 0, len(rec.Events))
		for _, ev := range rec.Events {
			if entry, ok := st.bySeq[ev.Seq]; ok && entry.keep {
				compacted = append(compacted, entry.ev)
			}
		}
		rec.Events = compacted
		rec.Text, _ = collectTextAndPrompt(compacted)
		return rec
	}

	// Stateless fallback (used when st == nil or events carry Seq == 0).
	type pendingFrag struct {
		eventIdx int
		text     string
	}

	filtered := make([]Event, 0, len(rec.Events))
	var lineBuf strings.Builder
	var pending []pendingFrag

	flushLine := func(includeNewline bool) {
		assembled := lineBuf.String()
		lineBuf.Reset()
		frags := pending
		pending = nil
		if isPrivateLine(assembled) {
			return
		}
		for i, f := range frags {
			txt := f.text
			if includeNewline && i == len(frags)-1 {
				txt += "\n"
			}
			if txt == "" {
				continue
			}
			filtered[f.eventIdx].Text += txt
		}
	}

	hasTextEvents := false
	for _, ev := range rec.Events {
		if ev.Kind == EventChannel && isPrivateChannel(ev.Channel) {
			continue
		}
		if ev.Kind == EventPrompt {
			if len(pending) > 0 {
				flushLine(false)
			}
			filtered = append(filtered, ev)
			continue
		}
		if ev.Kind != EventText {
			filtered = append(filtered, ev)
			continue
		}
		hasTextEvents = true
		evCopy := ev
		evCopy.Text = ""
		idx := len(filtered)
		filtered = append(filtered, evCopy)

		parts := strings.Split(ev.Text, "\n")
		for i, part := range parts {
			lineBuf.WriteString(part)
			pending = append(pending, pendingFrag{eventIdx: idx, text: part})
			if i < len(parts)-1 {
				flushLine(true)
			}
		}
	}
	if len(pending) > 0 {
		flushLine(false)
	}

	compacted := make([]Event, 0, len(filtered))
	for _, ev := range filtered {
		if ev.Kind == EventText && ev.Text == "" {
			continue
		}
		compacted = append(compacted, ev)
	}
	rec.Events = compacted
	if hasTextEvents {
		rec.Text, _ = collectTextAndPrompt(compacted)
	} else {
		rec.Text = stripPrivateLines(rec.Text)
	}
	return rec
}

func hasSequencedEvents(events []Event) bool {
	for _, ev := range events {
		if ev.Seq > 0 {
			return true
		}
	}
	return false
}
