package session

import (
	"fmt"
	"reflect"
	"regexp"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/spells"
)

func skillsFrame(t *testing.T, s *Session, pkg string) []queued {
	t.Helper()
	var out []queued
	for _, e := range drainQueued(t, s) {
		if e.kind != MsgGMCP {
			t.Fatalf("unexpected non-GMCP message %+v", e)
		}
		if e.pkg == pkg {
			out = append(out, e)
		}
	}
	return out
}

func TestGMCPCharSkillsState(t *testing.T) {
	s := newGMCPSession(t)
	kick := game.SkillStorageName(game.FindSkillNum("kick"))
	s.player.SetClass(game.ClassWarrior)
	s.player.SetLevel(1)
	s.player.SetSkill(kick, 50)
	s.EnableGMCP()
	drainQueued(t, s)

	// Enabling the module sends the current state once.
	s.HandleGMCP("Core.Supports.Set", `["Char.Skills 1"]`)
	got := skillsFrame(t, s, "Char.Skills")
	want := []queued{{kind: MsgGMCP, pkg: "Char.Skills", payload: `{"practices":0,"kind":"skill","skills":[{"name":"kick","proficiency":"average"}]}`}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("enable:\n got %+v\nwant %+v", got, want)
	}

	s.gmcpSync()
	if got := skillsFrame(t, s, "Char.Skills"); len(got) != 0 {
		t.Fatalf("unchanged state was resent: %+v", got)
	}

	s.player.SetSkill(kick, 10)
	s.player.SetPractices(1)
	s.gmcpSync()
	want[0].payload = `{"practices":1,"kind":"skill","skills":[{"name":"kick","proficiency":"awful"}]}`
	if got := skillsFrame(t, s, "Char.Skills"); !reflect.DeepEqual(got, want) {
		t.Fatalf("change:\n got %+v\nwant %+v", got, want)
	}

	// Disabling the module stops it; a change while disabled is not sent.
	s.HandleGMCP("Core.Supports.Remove", `["Char.Skills"]`)
	skillsFrame(t, s, "Char.Skills")
	s.player.SetSkill(kick, 99)
	s.gmcpSync()
	if got := skillsFrame(t, s, "Char.Skills"); len(got) != 0 {
		t.Fatalf("sent while disabled: %+v", got)
	}

	// Re-enabling resets the change tracker and sends the current state.
	s.HandleGMCP("Core.Supports.Add", `["Char.Skills"]`)
	want[0].payload = `{"practices":1,"kind":"skill","skills":[{"name":"kick","proficiency":"MASTER"}]}`
	if got := skillsFrame(t, s, "Char.Skills"); !reflect.DeepEqual(got, want) {
		t.Fatalf("re-enable:\n got %+v\nwant %+v", got, want)
	}

	// The parent module covers it, like every other Char.* package.
	s.HandleGMCP("Core.Supports.Remove", `["Char.Skills"]`)
	skillsFrame(t, s, "Char.Skills")
	s.player.SetSkill(kick, 80)
	s.gmcpSync()
	if got := skillsFrame(t, s, "Char.Skills"); len(got) != 0 {
		t.Fatalf("sent after removing the only enabling entry: %+v", got)
	}
	s.HandleGMCP("Core.Supports.Add", `["Char 1"]`)
	want[0].payload = `{"practices":1,"kind":"skill","skills":[{"name":"kick","proficiency":"good"}]}`
	if got := skillsFrame(t, s, "Char.Skills"); !reflect.DeepEqual(got, want) {
		t.Fatalf("parent module:\n got %+v\nwant %+v", got, want)
	}
}

// TestGMCPCharSkillsCostsAndNoPercent pins a whole payload against a list
// whose text was captured from the pre-change code: every word, cost and
// cost_unit, in list order, and no percent anywhere.
func TestGMCPCharSkillsCostsAndNoPercent(t *testing.T) {
	s := newGMCPSession(t)
	s.player.SetClass(game.ClassPsionic)
	s.player.SetLevel(7)
	s.player.SetPractices(1)
	for num := 1; num < spells.SkillCatalogSize(); num++ {
		s.player.SetSkill(game.SkillStorageName(num), (num*7)%101)
	}
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("Core.Supports.Set", `["Char.Skills 1"]`)
	got := skillsFrame(t, s, "Char.Skills")
	// SplSkl is the bare word ("art"); the text's "arts" adds the s.
	want := `{"practices":1,"kind":"art","skills":[` +
		`{"name":"adrenaline boost","proficiency":"MASTER","cost":35,"cost_unit":"psi pts"},` +
		`{"name":"chameleon","proficiency":"poor","cost":45,"cost_unit":"psi pts"},` +
		`{"name":"flesh alter","proficiency":"fair"},` +
		`{"name":"lesser perception","proficiency":"good","cost":36,"cost_unit":"psi pts"},` +
		`{"name":"mind attack","proficiency":"superb","cost":53,"cost_unit":"psi pts"},` +
		`{"name":"mind poke","proficiency":"poor","cost":15,"cost_unit":"psi pts"},` +
		`{"name":"mindsight","proficiency":"very good","cost":67,"cost_unit":"psi pts"},` +
		`{"name":"psychic shield","proficiency":"awful","cost":25,"cost_unit":"psi pts"}]}`
	if len(got) != 1 || got[0].payload != want {
		t.Fatalf("Char.Skills:\n got %+v\nwant %s", got, want)
	}
	// The only numbers are the practice count and the costs the text shows.
	numbers := regexpNumbers(got[0].payload)
	allowed := map[string]bool{"1": true, "35": true, "45": true, "36": true, "53": true, "15": true, "67": true, "25": true}
	for _, n := range numbers {
		if !allowed[n] {
			t.Fatalf("payload carries a number the text did not show (%s): %s", n, got[0].payload)
		}
	}
}

var jsonNumber = regexp.MustCompile(`[0-9]+`)

func regexpNumbers(payload string) []string { return jsonNumber.FindAllString(payload, -1) }

func TestGMCPRoomDoorEvent(t *testing.T) {
	s := newGMCPSession(t)
	s.EnableGMCP()
	drainQueued(t, s)
	observer := gmcpObserver{m: s.manager}

	observer.DoorShown(s.player, 1001, "e", "door", game.DoorStateClosed)
	observer.DoorShown(s.player, 1001, "e", "", game.DoorStateOpen)
	observer.DoorShown(s.player, 1001, "", "", game.DoorStateOpen)
	// Same name, different character: only the session's own player is mirrored.
	impostor := game.NewPlayer(9, "Walker", 1001)
	observer.DoorShown(impostor, 1002, "n", "gate", game.DoorStateLocked)
	got := drainQueued(t, s)
	want := []queued{
		{kind: MsgGMCP, pkg: "Room.Door", payload: fmt.Sprintf(`{"num":%d,"dir":"e","name":"door","state":"closed"}`, 1001)},
		{kind: MsgGMCP, pkg: "Room.Door", payload: `{"num":1001,"dir":"e","state":"open"}`},
		{kind: MsgGMCP, pkg: "Room.Door", payload: `{"num":1001,"state":"open"}`},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Room.Door:\n got %+v\nwant %+v", got, want)
	}

	// Module off: no event. The parent module covers it.
	s.HandleGMCP("Core.Supports.Set", `["Room.Info 1"]`)
	drainQueued(t, s)
	observer.DoorShown(s.player, 1001, "e", "door", game.DoorStateClosed)
	if got := drainQueued(t, s); len(got) != 0 {
		t.Fatalf("Room.Door sent with the module disabled: %+v", got)
	}
	s.HandleGMCP("Core.Supports.Add", `["Room 1"]`)
	drainQueued(t, s)
	observer.DoorShown(s.player, 1001, "s", "door", game.DoorStateLocked)
	if got := drainQueued(t, s); len(got) != 1 || got[0].pkg != "Room.Door" || got[0].payload != `{"num":1001,"dir":"s","name":"door","state":"locked"}` {
		t.Fatalf("Room.Door under the Room module: %+v", got)
	}
}
