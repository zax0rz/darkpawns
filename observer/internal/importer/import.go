// Package importer is a one-way adapter. Unknown fields, credentials,
// creation, state, hidden metadata and rationale never enter the store.
package importer

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zax0rz/darkpawns/observer/internal/replay"
	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

type row struct {
	Type, Kind, Wall, Char, Detail, Text, Raw, Command               string
	Schema                                                           int
	Party                                                            string `json:"party_id"`
	Lab                                                              string `json:"lab_commit"`
	Public                                                           string `json:"public_commit"`
	Mono                                                             int64  `json:"mono_ns"`
	Seq, Pulse                                                       int64
	Aliased                                                          bool
	WaitState                                                        int `json:"wait_state"`
	Opponent                                                         string
	HP, Mana, Move                                                   int
	MaxHP                                                            int `json:"max_hp"`
	MaxMana                                                          int `json:"max_mana"`
	MaxMove                                                          int `json:"max_move"`
	Started, Character, Session, Phase, Output, Goal, Choice, Policy string
	Head                                                             string `json:"go_head"`
	Model                                                            string `json:"teacher_model"`
	ChoiceKey                                                        string `json:"choice_key"`
	DecisionEnd                                                      int64  `json:"decision_end_step"`
	Options                                                          []struct{ Command, Source, Kind, Key string }
	Confidence                                                       *float64
	Escalate                                                         *bool
	Step, Pulses                                                     int64
}

var (
	name   = regexp.MustCompile(`^[a-zA-Z]{2,24}$`)
	label  = regexp.MustCompile(`^[a-zA-Z0-9_.:/ -]{1,96}$`)
	prompt = regexp.MustCompile(`^(-?[0-9]+H )?(-?[0-9]+M )?(-?[0-9]+V )?>$`)
)

func safe(v string) string {
	if !label.MatchString(v) {
		return ""
	}
	for _, x := range []string{"password", "token", "secret", "bearer", "tell ", "whisper ", "mail "} {
		if strings.Contains(strings.ToLower(v), x) {
			return ""
		}
	}
	return v
}
func digest(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:16]) }
func millis(raw string) int64 {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return 0
	}
	return max(0, t.UnixMilli())
}

type (
	Report struct {
		Keys                []string
		Skipped, Incomplete int
	}
	segment struct {
		t              replay.Track
		id, seq, pulse int64
		events         []wire.Event
		lab            bool
		restricted     bool
	}
)

func header(r *row) (*segment, error) {
	s := &segment{}
	s.t.Origin = "Local file"
	s.t.Ended = true
	switch {
	case r.Type == "header" && r.Schema == 1:
		s.lab = true
		// File rotation can occur in an editor. Wait for a trustworthy
		// gameplay boundary before admitting raw input or output.
		s.restricted = true
		s.t.Name = r.Char
		s.t.Format = "Capture v1 · monotonic"
		s.t.Build = safe(r.Lab) + " / " + safe(r.Public)
		// No common run UUID in this format. Never join independent files by
		// character name or a reused party label.
		s.t.Run = digest(r.Lab + "|" + r.Wall + "|" + r.Char)
		if r.Party != "" {
			s.t.Format += " · party clock unverified"
		}
	case r.Kind == "session" && r.Character != "":
		s.t.Name = r.Character
		s.t.Build = safe(r.Head)
		s.t.Format = "Play window · step order"
		s.t.Run = digest(r.Started + "|" + r.Session + "|" + r.Head)
	case r.Kind == "window_start" || r.Kind == "window_restart":
		return nil, errors.New("window manifest contains no transcript. Choose the individual session JSONL files")
	default:
		return nil, errors.New("unsupported recording. Choose a capture v1 or play session JSONL")
	}
	if !name.MatchString(s.t.Name) {
		return nil, errors.New("invalid character in header")
	}
	s.t.ID = digest(s.t.Run + r.Session + s.t.Name)
	return s, nil
}

func (s *segment) capture(r *row) []wire.Event {
	if r.Type != "drops" && r.Char != s.t.Name {
		return nil
	}
	if r.Seq > 0 && r.Seq <= s.seq {
		return nil
	}
	s.seq = r.Seq
	e := wire.Event{At: millis(r.Wall), Tick: r.Mono / 1000, Pulse: r.Pulse, Source: "capture", Ref: strconv.FormatInt(r.Seq, 10)}
	switch r.Type {
	case "session":
		s.restricted = r.Detail != "login" && r.Detail != "reconnect"
		switch r.Detail {
		case "login", "logout", "link-dead", "reconnect", "death", "forced rent":
			e.Kind = r.Detail
		default:
			return nil
		}
	case "drops":
		e.Kind = "gap"
		e.Text = "Recorder reported drops · affected character unknown"
	case "input_received":
		if s.restricted {
			return nil
		}
		e.Kind = "received"
		e.Source = "client"
		e.Text = wire.Action(r.Raw)
	case "input_executed":
		if s.restricted {
			return nil
		}
		e.Kind = "executed"
		e.Source = "interpreter"
		if r.Aliased {
			e.Source = "alias"
		}
		e.Text = wire.Action(r.Command)
		e.Ref = fmt.Sprintf("seq %d · wait %d", r.Seq, r.WaitState)
	case "prompt":
		stripped := strings.TrimSpace(wire.Plain(r.Text))
		if r.Kind == "entry" || stripped == "]" {
			s.restricted = true
			return nil
		}
		if r.Kind != "prompt" || !prompt.MatchString(stripped) {
			return nil
		}
		s.restricted = false
		e.Kind = "prompt"
		e.Text = r.Text
	case "output_flush":
		if s.restricted || r.Kind != "" && r.Kind != "text" {
			return nil
		}
		e.Kind = "output"
		if wire.Output(r.Text) {
			e.Text = r.Text
		}
	case "violence_round":
		e.Kind = "round"
		e.Text = safe(r.Opponent)
		if r.MaxHP > 0 {
			e.Vitals = &wire.Vitals{HP: r.HP, MaxHP: r.MaxHP, Mana: r.Mana, MaxMana: r.MaxMana, Move: r.Move, MaxMove: r.MaxMove}
		}
	default:
		return nil
	}
	if e.Text == "" && (e.Kind == "received" || e.Kind == "executed" || e.Kind == "output") {
		e.Kind = "omitted"
	}
	return []wire.Event{e}
}

func (s *segment) play(r *row) []wire.Event {
	e := wire.Event{Source: "play window", Ref: fmt.Sprintf("step %d", r.Step), Pulse: s.pulse}
	switch r.Kind {
	case "session":
		e.Kind = "start"
		e.At = millis(r.Started)
	case "step":
		switch r.Phase {
		case "play", "bootstrap", "pulse":
		default:
			return nil
		}
		if r.Seq > 0 && r.Seq <= s.seq {
			return nil
		}
		s.seq = r.Seq
		e.Ref = fmt.Sprintf("seq %d · step %d", r.Seq, r.Step)
		var result []wire.Event
		if r.Phase != "pulse" {
			if cmd := wire.Action(r.Command); cmd != "" {
				e.Kind = "automation"
				e.Text = cmd
				result = append(result, e)
			}
		} else if r.Pulses > 0 {
			s.pulse += r.Pulses
			e.Pulse = s.pulse
			e.Kind = "pulse"
			result = append(result, e)
		}
		// Only split a recognizable final prompt on its own line. Keep
		// the exact suffix, including spacing and SGR, as recorded.
		suffix := ""
		if i := strings.LastIndexAny(r.Output, "\r\n") + 1; i < len(r.Output) && prompt.MatchString(strings.TrimSpace(wire.Plain(r.Output[i:]))) {
			suffix, r.Output = r.Output[i:], r.Output[:i]
		}
		if r.Output != "" {
			e.Kind = "omitted"
			e.Source = "oracle"
			e.Text = ""
			if wire.Output(r.Output) {
				e.Kind = "output"
				e.Text = r.Output
			}
			result = append(result, e)
		}
		if suffix != "" {
			e.Source = "oracle"
			e.Kind = "prompt"
			e.Text = suffix
			result = append(result, e)
		}
		return result
	case "decision":
		if r.DecisionEnd > r.Step {
			e.Ref = fmt.Sprintf("step %d · through %d", r.Step, r.DecisionEnd)
		}
		d := &wire.Decision{Goal: safe(r.Goal), Choice: wire.Action(r.Choice), Policy: safe(r.Policy), Model: safe(r.Model), Confidence: r.Confidence, Escalate: r.Escalate}
		for _, opt := range r.Options {
			if len(d.Options) >= 128 {
				break
			}
			action := wire.Action(opt.Command)
			if opt.Command == "" && opt.Kind == "wait" {
				action = "wait"
				// The play window records a wait by option key. Neither
				// an empty command nor elapsed pulses identify a choice.
				if r.Choice == "" && r.ChoiceKey != "" && opt.Key == r.ChoiceKey {
					d.Choice = action
				}
			}
			if action != "" {
				if src := safe(opt.Source); src != "" {
					action += " · " + src
				}
				d.Options = append(d.Options, action)
			}
		}
		e.Kind = "decision"
		e.Source = "policy"
		e.Decision = d
	case "end":
		e.Kind = "end"
	default:
		return nil
	}
	return []wire.Event{e}
}

// Files only opens explicit selections. A repeated header (including after
// rotation) is a separate segment. Stable header identities make re-reading
// an interrupted append idempotent, including bookmarks on the old prefix.
func Files(ctx context.Context, store *replay.Store, paths []string) (Report, error) {
	var report Report
	if len(paths) > 128 {
		return report, errors.New("select up to 128 files")
	}
	sort.Strings(paths)
	for _, path := range paths {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		info, err := os.Lstat(filepath.Clean(path))
		if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<30 {
			return report, errors.New("choose a regular file up to 2 GiB")
		}
		f, err := os.Open(filepath.Clean(path))
		if err != nil {
			return report, errors.New("unable to open recording")
		}
		err = read(ctx, store, io.LimitReader(f, info.Size()), &report)
		f.Close()
		if err != nil {
			return report, err
		}
	}
	return report, nil
}

func read(ctx context.Context, store *replay.Store, input io.Reader, report *Report) error {
	b := bufio.NewReaderSize(input, 2<<20)
	var s *segment
	flush := func() error {
		if s == nil || s.id == 0 {
			return nil
		}
		t, err := store.Append(ctx, s.t, s.events)
		if err != nil {
			return err
		}
		s.events = nil
		if len(report.Keys) == 0 || report.Keys[len(report.Keys)-1] != t.Key {
			report.Keys = append(report.Keys, t.Key)
		}
		return nil
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line, err := b.ReadSlice('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return errors.New("unreadable recording or row larger than 2 MiB")
		}
		if len(line) == 0 {
			break
		}
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var r row
		if json.Unmarshal([]byte(wire.Decode(string(line))), &r) != nil {
			if errors.Is(err, io.EOF) && s != nil {
				report.Incomplete++
				s.t.Incomplete = true
				break
			}
			return errors.New("malformed JSONL row")
		}
		if s == nil || r.Type == "header" || r.Kind == "session" && r.Type == "" {
			if err = flush(); err != nil {
				return err
			}
			s, err = header(&r)
			if err != nil {
				return err
			}
			if s.lab {
				continue
			}
		}
		var events []wire.Event
		if s.lab {
			events = s.capture(&r)
		} else {
			events = s.play(&r)
		}
		if len(events) == 0 {
			report.Skipped++
		}
		for i := range events {
			e := &events[i]
			if e.Kind == "omitted" {
				report.Skipped++
			}
			s.id++
			e.ID = s.id
			s.events = append(s.events, *e)
		}
		if len(s.events) >= 128 {
			if err = flush(); err != nil {
				return err
			}
		}
	}
	if s == nil {
		return errors.New("empty recording")
	}
	return flush()
}
