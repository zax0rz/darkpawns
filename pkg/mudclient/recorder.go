package mudclient

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// TrajectoryRecord is one JSONL row captured for offline evaluation or
// demonstration dataset curation.
type TrajectoryRecord struct {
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
	partial string
	lastSeq uint64
}

const maxPartialLineBytes = 4096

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
		rec = redactPrivateCommsWithState(rec, st)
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

// redactPrivateCommsWithState redacts private communications while preserving
// incomplete-line state across observation boundaries when st is non-nil.
func redactPrivateCommsWithState(rec TrajectoryRecord, st *sessionLineState) TrajectoryRecord {
	if isPrivateCommand(rec.Command) {
		rec.Command = "[redacted-private-comm]"
	}

	type pendingFrag struct {
		eventIdx int // -1 when carried over from a previous observation
		text     string
	}

	// Determine whether this record continues the stream from st or replays
	// earlier events (e.g., an overlapping Observe(0)).
	continuing := st != nil
	if continuing {
		for _, ev := range rec.Events {
			if ev.Kind == EventText {
				if ev.Seq > 0 && ev.Seq <= st.lastSeq {
					continuing = false
				}
				break
			}
		}
	}

	filtered := make([]Event, 0, len(rec.Events))
	var lineBuf strings.Builder
	var pending []pendingFrag

	if continuing && st.partial != "" {
		lineBuf.WriteString(st.partial)
		pending = append(pending, pendingFrag{eventIdx: -1, text: st.partial})
	}

	flushLine := func(includeNewline bool, carryTargetIdx int) {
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
			target := f.eventIdx
			if target < 0 {
				target = carryTargetIdx
			}
			if target >= 0 && target < len(filtered) {
				filtered[target].Text += txt
			}
		}
	}

	hasTextEvents := false
	advanced := false
	lastTextIdx := -1
	for _, ev := range rec.Events {
		if ev.Kind == EventChannel && isPrivateChannel(ev.Channel) {
			continue
		}
		if ev.Kind == EventPrompt {
			// A prompt boundary terminates any pending incomplete line
			// (such as "21H 100M 82V > " without a trailing newline).
			if len(pending) > 0 {
				flushLine(false, lastTextIdx)
			}
			if st != nil && ev.Seq > st.lastSeq {
				st.lastSeq = ev.Seq
				advanced = true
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
		lastTextIdx = idx
		filtered = append(filtered, evCopy)

		parts := strings.Split(ev.Text, "\n")
		for i, part := range parts {
			lineBuf.WriteString(part)
			pending = append(pending, pendingFrag{eventIdx: idx, text: part})
			if i < len(parts)-1 {
				flushLine(true, idx)
			} else if lineBuf.Len() > maxPartialLineBytes {
				flushLine(false, idx)
			}
		}
		if st != nil && ev.Seq > st.lastSeq {
			st.lastSeq = ev.Seq
			advanced = true
		}
	}

	if st != nil {
		// Hold incomplete trailing lines across observation boundaries so a
		// tell split across Observe()/Wait() calls — including switching from
		// an overlapping Observe(0) to incremental Observe(afterSeq) — cannot
		// leak either half.
		if continuing || advanced {
			st.partial = lineBuf.String()
		}
	} else if len(pending) > 0 {
		flushLine(false, lastTextIdx)
	}

	// Drop EventText entries that became completely empty after redaction or
	// while waiting for a line terminator.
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
