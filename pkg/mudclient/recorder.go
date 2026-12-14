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
// communications (tell, reply, group, clan) are excluded from capture.
type Recorder struct {
	mu                  sync.Mutex
	file                *os.File
	includePrivateComms bool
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
	return &Recorder{file: f, includePrivateComms: includePrivateComms}, nil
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
		rec = redactPrivateComms(rec)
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
	if isPrivateCommand(rec.Command) {
		rec.Command = "[redacted-private-comm]"
	}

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

	for _, ev := range rec.Events {
		if ev.Kind == EventChannel && isPrivateChannel(ev.Channel) {
			continue
		}
		if ev.Kind != EventText {
			filtered = append(filtered, ev)
			continue
		}
		// Reserve a slot for this EventText; text is populated line-by-line
		// once each complete line is verified non-private.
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

	// Drop EventText entries that became completely empty after redaction.
	compacted := make([]Event, 0, len(filtered))
	for _, ev := range filtered {
		if ev.Kind == EventText && ev.Text == "" {
			continue
		}
		compacted = append(compacted, ev)
	}
	rec.Events = compacted
	rec.Text = stripPrivateLines(rec.Text)
	return rec
}
