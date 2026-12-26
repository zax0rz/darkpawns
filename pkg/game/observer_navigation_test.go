package game

import (
	"slices"
	"testing"
)

func TestObserverNavigationUsesVisibleLines(t *testing.T) {
	w, p := newMovementTestWorld(t)
	var lines []string
	w.ObserverText = func(viewer *Player, line string) {
		if viewer != p {
			t.Fatal("wrong recipient")
		}
		lines = append(lines, line)
	}
	render := func(r ObservationResult) {
		t.Helper()
		if r.Room != nil {
			t.Fatal("a preview must not replace the current room")
		}
		lines = nil
		w.RenderObservationMessages(r)
	}
	render(w.DoExits(p))
	if !slices.Equal(lines, []string{"Obvious exits:", "North - Room South"}) {
		t.Errorf("exit list: %q", lines)
	}
	room := p.GetRoom()
	render(w.DoLookDirection(p, 0))
	if p.GetRoom() != room || !slices.Contains(lines, "You look northwards.") || !slices.Contains(lines, "Room South") {
		t.Errorf("direction: %q", lines)
	}
	destination, _ := w.GetRoom(1002)
	destination.Flags = []string{"1"}
	render(w.DoExits(p))
	if !slices.Equal(lines, []string{"Obvious exits:", "North - Too dark to tell"}) {
		t.Errorf("dark: %q", lines)
	}
	p.SetAffect(affBlind, true)
	render(w.DoExits(p))
	if !slices.Equal(lines, []string{"You can't see a damned thing, you're blind!"}) {
		t.Errorf("blind: %q", lines)
	}
	render(w.DoLookTarget(p, "nobody"))
	if len(lines) > 0 {
		t.Errorf("unrelated message trusted: %q", lines)
	}
}
