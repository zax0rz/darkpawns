package game

import (
	"slices"
	"sync"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// combatNarrationRecorder is an out-of-band observer that also takes combat
// narration, and keeps what was reported for each player.
type combatNarrationRecorder struct {
	plainObserver
	mu     sync.Mutex
	report map[string][]CombatNarration
}

// plainObserver is an out-of-band observer that takes no combat narration
// (a GMCP-only host).
type plainObserver struct{}

func (plainObserver) RoomShown(*Player, int)                         {}
func (plainObserver) ChannelLine(*Player, string, string, string)    {}
func (plainObserver) DoorShown(*Player, int, string, string, string) {}
func (plainObserver) PointUpdated()                                  {}

func (r *combatNarrationRecorder) CombatLine(p *Player, n CombatNarration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p != nil {
		r.report[p.Name] = append(r.report[p.Name], n)
	}
}

func (r *combatNarrationRecorder) reports(name string) []CombatNarration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.report[name])
}

// narrationWorld is death_cry_doors_world's shape: a dying body and a
// watcher in one room, an open side and a closed side beside it.
func narrationWorld(t *testing.T, observer OutOfBandObserver) (*World, map[string]*Player) {
	t.Helper()
	w, err := NewWorld(&parser.World{
		Rooms: []parser.Room{
			{
				VNum: 1001, Zone: 1,
				Exits: map[string]parser.Exit{
					"north": {ToRoom: 1002},
					"west":  {ToRoom: 1003, Keywords: "iron gate", ExitInfo: parser.ExitClosed},
				},
			},
			{VNum: 1002, Zone: 1},
			{VNum: 1003, Zone: 1},
		},
	})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(w.StopAITicker)
	w.OutOfBand = observer
	players := map[string]*Player{}
	for i, spec := range [][2]any{{"Doomed", 1001}, {"Watcher", 1001}, {"Openside", 1002}, {"Behindgate", 1003}} {
		p := NewPlayer(i+1, spec[0].(string), spec[1].(int))
		if err := w.AddPlayer(p); err != nil {
			t.Fatal(err)
		}
		players[p.Name] = p
	}
	return w, players
}

// narrationSink records every line each player is sent.
func narrationSink(w *World) func(name string) []string {
	var mu sync.Mutex
	sent := map[string][]string{}
	w.MessageSink = func(name string, msg []byte) {
		mu.Lock()
		defer mu.Unlock()
		sent[name] = append(sent[name], string(msg))
	}
	return func(name string) []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sent[name])
	}
}

// The death cry under the narration seam is Act's delivery: the same bytes
// Act sends without it, and each in-room player's report is the line that
// player received.
func TestCombatNarrationDeathCryIsActDelivery(t *testing.T) {
	plain, plainPlayers := narrationWorld(t, nil)
	plainSent := narrationSink(plain)
	recorder := &combatNarrationRecorder{report: map[string][]CombatNarration{}}
	narrated, narratedPlayers := narrationWorld(t, recorder)
	narratedSent := narrationSink(narrated)

	plain.deathCry(plainPlayers["Doomed"])
	narrated.deathCry(narratedPlayers["Doomed"])

	if len(plainSent("Watcher")) == 0 {
		t.Fatalf("the watcher heard no cry through Act: %q", plainSent("Watcher"))
	}
	for _, name := range []string{"Watcher", "Doomed", "Openside", "Behindgate"} {
		if !slices.Equal(plainSent(name), narratedSent(name)) {
			t.Fatalf("%s: the narration seam changed delivered bytes (R1)\nplain:     %q\nnarrated: %q", name, plainSent(name), narratedSent(name))
		}
	}

	// actDeliver hands its sink the finished line, terminator included: the
	// report is byte-for-byte what the player was sent.
	want := plainSent("Watcher")[0]
	got := recorder.reports("Watcher")
	if len(got) != 1 {
		t.Fatalf("the watcher's one delivered line was reported %d times: %+v", len(got), got)
	}
	if got[0].Kind != CombatNarrationDeath || got[0].Text != want {
		t.Fatalf("the watcher's report is not the watcher's own line: %+v (want %q)", got[0], want)
	}
	// TO_ROOM excludes the dying body, and the adjacent rooms' "someone's"
	// cry is not the fight's line: neither is reported.
	for _, name := range []string{"Doomed", "Openside", "Behindgate"} {
		if got := recorder.reports(name); len(got) != 0 {
			t.Fatalf("%s was reported %d lines, want none: %+v", name, len(got), got)
		}
	}
}

// An out-of-band observer that takes no combat narration (a GMCP-only host)
// still gets Act's delivery.
func TestCombatNarrationObserverIsOptional(t *testing.T) {
	w, players := narrationWorld(t, plainObserver{})
	sent := narrationSink(w)
	w.deathCry(players["Doomed"])
	if len(sent("Watcher")) == 0 {
		t.Fatalf("without a narration observer the cry was not delivered: %q", sent("Watcher"))
	}
	w.narrateCombat(players["Watcher"], CombatNarrationXP, "You receive 3 experience points.\r\n")
}

// Only a player body is reported, an empty line never is, and the seam is
// safe without a world.
func TestCombatNarrationReportsPlayersOnly(t *testing.T) {
	recorder := &combatNarrationRecorder{report: map[string][]CombatNarration{}}
	w, players := narrationWorld(t, recorder)
	watcher := players["Watcher"]
	mob := &MobInstance{}
	xp := "You receive 3 experience points.\r\n"

	w.narrateCombat(watcher, CombatNarrationXP, xp)
	w.narrateCombat(mob, CombatNarrationXP, xp)
	w.narrateCombat(nil, CombatNarrationXP, xp)
	w.narrateCombat(watcher, CombatNarrationXP, "")
	w.combatLine(mob, combat.CombatLineEvent{Kind: CombatNarrationDamage, Line: "x"})
	w.combatLine(watcher, combat.CombatLineEvent{Kind: CombatNarrationDamage, Line: "A recruit hits you.\r\n"})

	got := recorder.reports("Watcher")
	want := []CombatNarration{
		{Kind: CombatNarrationXP, Text: xp},
		{Kind: CombatNarrationDamage, Text: "A recruit hits you.\r\n"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("reported %+v, want %+v", got, want)
	}

	var nilWorld *World
	nilWorld.narrateCombat(watcher, CombatNarrationXP, xp)
	nilWorld.combatLine(watcher, combat.CombatLineEvent{Kind: CombatNarrationDamage, Line: "x"})
}
