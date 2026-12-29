package replay

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

// say builds what the game sends for one command: input, dispatch, answers, prompt.
func say(cmd string, answers ...string) []wire.Event {
	ev := []wire.Event{{Kind: "received", Text: cmd}, {Kind: "executed", Text: cmd}}
	for _, a := range answers {
		if a == "" {
			ev = append(ev, wire.Event{Kind: "omitted"})
			continue
		}
		ev = append(ev, wire.Event{Kind: "output", Text: a})
	}
	return append(ev, wire.Event{Kind: "prompt", Text: "> "})
}

func round(during ...string) []wire.Event {
	return slices.Concat(say("look", append([]string{"A street"}, during...)...), say("exits", "Obvious exits:"), say("inventory", "You are carrying:"), say("score", "Wren\nHit points: 9\nYou are fighting a rat.\nLevel: 1"), say("look in skin", ""))
}

func shown(v *View) string {
	var out []string
	for i := range v.Lines {
		l := &v.Lines[i]
		if l.Event.Kind == "received" || l.Event.Kind == "output" || l.Event.Kind == "checks" {
			out = append(out, l.Event.Kind[:1]+":"+l.Event.Text)
		}
	}
	return strings.Join(out, "|")
}

func TestFoldChecks(t *testing.T) {
	ctx := t.Context()
	s := openTest(t, filepath.Join(t.TempDir(), "library.sqlite"))
	const checks = "c:look, exits, inventory, score, look in skin"
	dark := round()[:len(round())-4]
	events := slices.Concat(
		say("look", "A street"), say("inventory", "Nothing"), // a person's own commands stay
		round(), round(), say("north", "A square"),
		round("A rat misses you."), say("look", "A square"), // a chosen look stays
		round(), []wire.Event{{Kind: "output", Text: "A cart rolls past."}},
		dark, say("south", "A street"), round())
	for i := range events {
		events[i].ID = int64(i + 1)
		events[i].Tick = int64(i + 1)
	}
	tr, err := s.Append(ctx, Track{ID: "one", Name: "Wren"}, events)
	if err != nil {
		t.Fatal(err)
	}
	last := int64(len(events))
	v, err := s.View(ctx, Cursor{Key: tr.Key, Fold: true})
	if err != nil {
		t.Fatal(err)
	}
	want := "r:look|o:A street|r:inventory|o:Nothing|" + checks + "|r:north|o:A square|c:look|o:A rat misses you.|c:exits, inventory, score, look in skin|r:look|o:A square|" + checks + "|o:A cart rolls past.|c:look, exits, inventory, score|r:south|o:A street|" + checks
	if got := shown(&v); got != want {
		t.Errorf("folded:\n%s\nwant\n%s", got, want)
	}
	next := int64(1)
	for _, l := range v.Lines {
		if l.From != next {
			t.Fatalf("line %d starts at %d, want %d", l.Event.ID, l.From, next)
		}
		next = l.Event.ID + 1
	}
	if next != last+1 || v.ID != last {
		t.Fatal("events lost", next, v.ID)
	}
	// Every event can be the current one, and always has the last line.
	for id := int64(1); id <= last; id++ {
		v, err = s.View(ctx, Cursor{Key: tr.Key, ID: id, Fold: true})
		if err != nil || v.Lines[len(v.Lines)-1].Event.ID != id {
			t.Fatal(id, err)
		}
	}
	// A chosen look stays one even as the last event read.
	v, err = s.View(ctx, Cursor{Key: tr.Key, ID: 1, Fold: true})
	if err != nil || shown(&v) != "r:look" {
		t.Error(shown(&v), err)
	}
	// Unfolded reading is unchanged.
	v, err = s.View(ctx, Cursor{Key: tr.Key})
	if err != nil || strings.Contains(shown(&v), "c:") || len(v.Lines) != min(pageLines, len(events)) {
		t.Fatal(len(v.Lines), err)
	}
	// Command steps visit choices only, both ways.
	texts := func(mode string, id int64) (got []string) {
		for {
			v, err := s.View(ctx, Cursor{Key: tr.Key, ID: id, Mode: mode, Fold: true})
			if err != nil {
				return got
			}
			id = v.ID
			got = append(got, events[id-1].Text)
		}
	}
	choices := []string{"look", "inventory", "north", "look", "south"}
	if got := texts("command+", 1); !slices.Equal(got, choices) {
		t.Error("forward", got)
	}
	slices.Reverse(choices)
	if got := texts("command-", last); !slices.Equal(got, choices) {
		t.Error("back", got)
	}
}

func TestCheckRounds(t *testing.T) {
	full := []string{"look", "exits", "inventory", "score", "look in skin"}
	for _, c := range []struct {
		name  string
		cmds  []string
		end   bool
		folds int // leading commands marked, the rest must stay
	}{
		{"before paying", []string{"look", "inventory", "score", "buy bread"}, false, 3},
		{"full then short", append(slices.Clone(full), "look", "inventory", "score", "buy bread"), false, 8},
		{"short round under way", []string{"look", "inventory"}, true, 2},
		{"a player's own look", []string{"look", "inventory", "south"}, false, 0},
		{"a player's own look, live", []string{"look", "inventory", "south"}, true, 0},
		{"another order", []string{"look", "score", "inventory"}, false, 0},
	} {
		for i, folded := range checkRounds(c.cmds, false, c.end) {
			if folded != (i < c.folds) {
				t.Errorf("%s: %q folded=%v", c.name, c.cmds[i], folded)
			}
		}
	}
}
