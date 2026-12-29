//go:build desktop || observerui

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/zax0rz/darkpawns/observer/internal/replay"
)

// harnessLink says which local program knows why a character acts. The owner
// names it in a file, and OBSERVER_HARNESS holds that file's path. Observer
// asks the program for decisions, passes on the owner's answers and can start
// or stop an errand. It never chooses or sends a game command.
type harnessLink struct {
	Origin  string // the game server these characters play on
	World   string // the harness's own name for that server
	Command []string
	Env     map[string]string
	// Start is an optional program that sends one of Characters out on an
	// errand. It reads {"character","goal"} and prints {"id"} or {"error"} once
	// the character is on its way, leaving the errand running.
	Start      []string
	Characters []string
	// Models is an optional program that lists the models able to play. It reads
	// {} or {"check": id} and prints {"models": [...]}. Start is then told which
	// one the owner picked, as "model".
	Models []string
}

type (
	Odds struct {
		Option string   `json:"option"`
		Odds   *float64 `json:"odds"`
	}
	Decision struct {
		Step     int       `json:"step"`
		At       time.Time `json:"at"`
		Room     string    `json:"room"`
		Options  []Odds    `json:"options"`
		Choice   string    `json:"choice"`
		Model    string    `json:"model"`
		Blocked  string    `json:"blocked"`
		Result   string    `json:"result"`
		Reply    string    `json:"reply"`
		After    string    `json:"after"`
		Question string    `json:"question"`
		Answer   string    `json:"answer"`
	}
	Decisions struct {
		ID        string     `json:"id"`
		Goal      string     `json:"goal"`
		State     string     `json:"state"`
		Reason    string     `json:"reason"`
		NeedsHelp bool       `json:"needs_help"`
		SaysDone  bool       `json:"says_done"`
		Terminal  bool       `json:"terminal"`
		Decisions []Decision `json:"decisions"`
	}
)

func (d *Desk) harness() (harnessLink, error) {
	var h harnessLink
	path := os.Getenv("OBSERVER_HARNESS")
	if path == "" {
		return h, nil
	}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &h)
	}
	if err != nil || len(h.Command) == 0 || h.Origin == "" || h.World == "" {
		return harnessLink{}, errors.New("cannot read the harness file named by OBSERVER_HARNESS")
	}
	return h, nil
}

// Decisions returns what a harness decided for a character, up to a moment in
// Unix milliseconds. Zero means now. It returns nil when no harness is set up
// for that server.
func (d *Desk) Decisions(ctx context.Context, origin, name string, at int64) (*Decisions, error) {
	h, err := d.harness()
	if err != nil || h.Origin != origin {
		return nil, err
	}
	when := time.Now()
	if at > 0 {
		when = time.UnixMilli(at)
	}
	var res Decisions
	if err = h.call(ctx, "mission.decisions", map[string]string{"world": h.World, "character": name, "at": when.UTC().Format(time.RFC3339Nano)}, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// call runs one harness operation.
func (h harnessLink) call(ctx context.Context, op string, req, res any) error {
	return h.run(ctx, 5*time.Second, append(slices.Clone(h.Command), op, "--json"), req, res)
}

// run gives a program one JSON object and reads one back. What it printed is
// decoded even when it failed, because that may say why.
func (h harnessLink) run(ctx context.Context, limit time.Duration, command []string, req, res any) error {
	in, err := json.Marshal(req)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, command[0], command[1:]...) // #nosec G204 -- the owner's own file names the program
	cmd.Stdin = bytes.NewReader(in)
	cmd.WaitDelay = time.Second
	cmd.Env = os.Environ()
	for k, v := range h.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.Output()
	if e := json.Unmarshal(out, res); err != nil || e != nil {
		return errors.New("the harness did not answer")
	}
	return nil
}

// Question is a character waiting for its owner. ID and Step name it.
type Question struct {
	ID    string
	Step  int
	Name  string
	Track string
	At    time.Time
	Text  string
	Done  bool // the character thinks its goal is reached
}

func (q Question) same(o Question) bool { return q.ID == o.ID && q.Step == o.Step }

// Asking returns the live characters waiting for an answer.
func (d *Desk) Asking() []Question {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Question{}, d.asking...)
}

// Answer tells a waiting character something, and an empty text lets it carry
// on without help. The words go to the harness, which shows them to whatever is
// playing. Nothing is sent to the game.
func (d *Desk) Answer(ctx context.Context, id string, step int, text string) error {
	if text = strings.TrimSpace(text); text == "" {
		return d.settle(ctx, id, step, "mission.resume", map[string]any{"id": id})
	}
	return d.settle(ctx, id, step, "mission.answer", map[string]any{"id": id, "text": text})
}

// Agree ends the errand of a character that thinks its goal is reached.
func (d *Desk) Agree(ctx context.Context, id string, step int) error {
	return d.settle(ctx, id, step, "mission.answer", map[string]any{"id": id, "done": true})
}

func (d *Desk) settle(ctx context.Context, id string, step int, op string, req map[string]any) error {
	h, err := d.harness()
	if err != nil {
		return err
	}
	asked := Question{ID: id, Step: step}
	waiting := func(q Question) bool { return q.same(asked) }
	if !slices.ContainsFunc(d.Asking(), waiting) {
		return errors.New("that question is no longer open")
	}
	var res struct {
		NeedsHelp bool `json:"needs_help"`
	}
	if err = h.call(ctx, op, req, &res); err != nil {
		return errors.New("your answer did not arrive. The question may already be settled")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.settled = asked
	d.asking = slices.DeleteFunc(d.asking, waiting)
	return nil
}

// watch keeps Asking current until ctx ends, and calls tell once for each new
// question.
func (d *Desk) watch(ctx context.Context, every time.Duration, tell func(Question)) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		d.look(ctx, tell)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (d *Desk) look(ctx context.Context, tell func(Question)) {
	h, err := d.harness()
	if err != nil || h.Origin == "" {
		return
	}
	d.mu.Lock()
	var st replay.Status
	if d.link != nil {
		st = d.link.Status()
	}
	d.mu.Unlock()
	tracks := []replay.Track{}
	if st.Origin != h.Origin {
		h.Start = nil // signed out, or signed in somewhere else
	} else {
		for i := range st.Sessions {
			tracks = append(tracks, st.Sessions[i].Track)
		}
	}
	d.gather(ctx, h, tracks, tell)
	d.recall(ctx, h)
}

// Run is the errand a recording holds.
type Run struct {
	Goal  string
	State string
	Steps int
	last  int64 // the recording's length when this was read
	over  bool  // nothing more can come of it
	id    string
	began int64 // set while the recording may be the one its errand began in
}

// recall names the owner's recordings after the errands in them, a few at a
// time. A recording with no errand, such as one made while a character was got
// ready, gets an empty Run.
func (d *Desk) recall(ctx context.Context, h harnessLink) {
	tracks, err := d.archive.List(ctx)
	if err != nil {
		return
	}
	d.mu.Lock()
	if d.link != nil {
		sessions := d.link.Status().Sessions
		for i := range sessions {
			if t := sessions[i].Track; strings.HasPrefix(t.Key, "live:") {
				tracks = append(tracks, t)
			}
		}
	}
	d.mu.Unlock()
	left := 4
	for i := range tracks {
		t := &tracks[i]
		d.mu.Lock()
		known, ok := d.runs[t.Key]
		d.mu.Unlock()
		if t.Origin != h.Origin || t.Last == 0 || ok && known.last == t.Last && known.over {
			continue
		}
		if left--; left < 0 {
			return
		}
		s, k, _, err := d.store(t.Key)
		if err != nil {
			continue // signed out meanwhile
		}
		began, err := s.Began(ctx, k)
		if err != nil {
			continue // deleted meanwhile
		}
		log, err := d.Decisions(ctx, t.Origin, t.Name, t.Updated)
		if err != nil || log == nil {
			return
		}
		run := Run{last: t.Last, over: log.Terminal || time.Since(time.UnixMilli(t.Updated)) > 10*time.Minute}
		if n := len(log.Decisions); n > 0 && log.Decisions[n-1].At.UnixMilli() >= began {
			run.id, run.Goal, run.State, run.Steps = log.ID, log.Goal, log.State, log.Decisions[n-1].Step
			if began <= log.Decisions[0].At.UnixMilli() {
				run.began = began
			}
		}
		d.mu.Lock()
		if d.runs == nil {
			d.runs = map[string]Run{}
		}
		// The session that got the character ready can outlast the first choice.
		// The errand is in the last one to open before it.
		for key, o := range d.runs {
			if key == t.Key || o.id != run.id || o.began == 0 || run.began == 0 {
				continue
			}
			if o.began > run.began {
				run = Run{last: run.last, over: run.over}
			} else {
				d.runs[key] = Run{last: o.last, over: o.over}
			}
		}
		d.runs[t.Key] = run
		d.mu.Unlock()
	}
}

// gather asks the harness about each character and replaces what is known.
func (d *Desk) gather(ctx context.Context, h harnessLink, tracks []replay.Track, tell func(Question)) {
	names := []string{}
	if len(h.Start) > 0 {
		names = append(names, h.Characters...)
	}
	for i := range tracks {
		if !slices.Contains(names, tracks[i].Name) {
			names = append(names, tracks[i].Name)
		}
	}
	found, outings := []Question{}, []Outing{}
	for _, name := range names {
		log, err := d.Decisions(ctx, h.Origin, name, 0)
		if err != nil || log == nil {
			return // keep what is known until the harness speaks again
		}
		// A character has one live session. An errand that is over may only have
		// an ended one, and the newest is the one it was played in.
		var t replay.Track
		for i := range tracks {
			o := &tracks[i]
			if o.Name == name && (!o.Ended || log.Terminal) && (t.Key == "" || t.Ended && !o.Ended || t.Ended == o.Ended && o.Updated > t.Updated) {
				t = *o
			}
		}
		out := Outing{ID: log.ID, Name: name, Goal: log.Goal, State: log.State, Terminal: log.Terminal, Track: t.Key}
		if n := len(log.Decisions); n > 0 {
			last := log.Decisions[n-1]
			out.Step, out.Room = last.Step, last.Room
			out.Silent = log.Terminal && last.Blocked == "policy error"
			if last.After != "" {
				out.Room = last.After
			}
			// Nothing since the first choice means another session, such as one
			// used to get the character ready, that has yet to be marked ended.
			if !log.Terminal && t.Updated < log.Decisions[0].At.UnixMilli() {
				out.Track = ""
			}
			if log.NeedsHelp && t.Key != "" {
				found = append(found, Question{ID: log.ID, Step: last.Step, Name: name, Track: t.Key, At: last.At, Text: last.Question, Done: log.SaysDone})
			}
		}
		if len(h.Start) > 0 && slices.Contains(h.Characters, name) {
			outings = append(outings, out)
		}
	}
	d.mu.Lock()
	found = slices.DeleteFunc(found, d.settled.same)
	before := d.asking
	d.asking, d.outings = found, outings
	d.mu.Unlock()
	for _, q := range found {
		if tell != nil && !slices.ContainsFunc(before, q.same) {
			tell(q)
		}
	}
}

// Outing is the latest errand of a character the owner can send out. ID is
// empty before the first one.
type Outing struct {
	ID       string
	Name     string
	Goal     string
	State    string
	Room     string
	Track    string
	Step     int
	Terminal bool
	Silent   bool // over because the model gave no answer
}

// Outings returns the characters that can be sent out from here.
func (d *Desk) Outings() []Outing {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Outing{}, d.outings...)
}

func (d *Desk) outing(name string) (Outing, error) {
	for _, o := range d.Outings() {
		if o.Name == name {
			return o, nil
		}
	}
	return Outing{}, errors.New("sign in to this character's game first")
}

// Start sends a character out and returns the errand's ID. It runs the program
// the owner's harness file names, which holds any keys and passwords itself.
func (d *Desk) Start(ctx context.Context, name, goal string) (string, error) {
	h, err := d.harness()
	if err != nil {
		return "", err
	}
	o, err := d.outing(name)
	if err != nil {
		return "", err
	}
	if o.ID != "" && !o.Terminal {
		return "", errors.New(name + " is already out")
	}
	if !d.starting.TryLock() {
		return "", errors.New(name + " is already getting ready")
	}
	defer d.starting.Unlock()
	var res struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}
	req := map[string]string{"character": name, "goal": goal}
	if len(h.Models) > 0 {
		d.mu.Lock()
		if d.prefs.Model != "" {
			req["model"] = d.prefs.Model
		}
		d.mu.Unlock()
	}
	err = h.run(ctx, 2*time.Minute, h.Start, req, &res)
	if res.Error != "" {
		return "", errors.New(res.Error)
	}
	if err != nil || res.ID == "" {
		return "", errors.New(name + " could not set out. Try again")
	}
	return res.ID, nil
}

// Stop ends a character's errand. The character stays where it is.
func (d *Desk) Stop(ctx context.Context, name string) error {
	h, err := d.harness()
	if err != nil {
		return err
	}
	o, err := d.outing(name)
	if err != nil {
		return err
	}
	if o.ID == "" || o.Terminal {
		return errors.New(name + " is not out")
	}
	var res struct{}
	return h.call(ctx, "mission.stop", map[string]string{"id": o.ID}, &res)
}

// Model is one that can play the owner's characters. Observer learns the name
// of the key it needs and whether there is one, never the key.
type Model struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	KeyName   string `json:"key_name"`
	HasKey    bool   `json:"has_key"`
	Works     bool   `json:"works"`
	LatencyMS int64  `json:"latency_ms"`
	Problem   string `json:"problem"`
	Chosen    bool
}

// Models lists the models the harness can use, and asks the one named by check
// a small question to see if it answers. It returns nil when there is no choice.
func (d *Desk) Models(ctx context.Context, check string) ([]Model, error) {
	h, err := d.harness()
	if err != nil || len(h.Models) == 0 {
		return nil, err
	}
	req := map[string]string{}
	if check != "" {
		req["check"] = check
	}
	var res struct {
		Models []Model `json:"models"`
	}
	if err = h.run(ctx, 40*time.Second, h.Models, req, &res); err != nil {
		return nil, errors.New("could not ask the harness about its models")
	}
	d.mu.Lock()
	chosen := d.prefs.Model
	d.mu.Unlock()
	named := func(m Model) bool { return m.ID == chosen }
	if len(res.Models) > 0 {
		res.Models[max(0, slices.IndexFunc(res.Models, named))].Chosen = true
	}
	return res.Models, nil
}

// UseModel remembers which model plays from the next Start.
func (d *Desk) UseModel(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	prefs := d.prefs
	prefs.Model = id
	return d.save(prefs)
}
