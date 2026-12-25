package mudclient

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestSkillsState(t *testing.T) {
	c := Client{buf: NewEventBuffer(16)}
	c.handleGMCP("Char.Skills", `{"practices":0,"kind":"skill","skills":[{"name":"kick","proficiency":"average"}]}`)
	got := c.State().Skills
	want := Tracked[Skills]{Known: true, Fresh: true, Seq: 1, Value: Skills{Practices: 0, Kind: "skill", Skills: []SkillEntry{{Name: "kick", Proficiency: "average"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("skills:\n got %+v\nwant %+v", got, want)
	}
	// A cost is kept exactly as the text showed it.
	c.handleGMCP("Char.Skills", `{"practices":1,"kind":"arts","skills":[{"name":"mind poke","proficiency":"poor","cost":15,"cost_unit":"psi pts"}]}`)
	if e := c.State().Skills.Value.Skills; len(e) != 1 || e[0].Cost != 15 || e[0].CostUnit != "psi pts" {
		t.Fatalf("cost entry: %+v", e)
	}
	// An empty list stays an observed [].
	c.handleGMCP("Char.Skills", `{"practices":0,"kind":"skill","skills":[]}`)
	if e := c.State().Skills.Value.Skills; e == nil || len(e) != 0 {
		t.Fatalf("empty skills: %#v", e)
	}
	raw, _ := json.Marshal(c.State())
	if !strings.Contains(string(raw), `"skills":{"known":true,"fresh":true,"seq":3,"value":{"practices":0,"kind":"skill","skills":[]}}`) {
		t.Fatalf("skills JSON: %s", raw)
	}
}

func TestSkillsMalformedChangesNothing(t *testing.T) {
	c := Client{buf: NewEventBuffer(16)}
	c.handleGMCP("Char.Skills", `{"practices":2,"kind":"skill","skills":[{"name":"kick","proficiency":"average"}]}`)
	before := c.State().Skills
	for _, bad := range []string{
		"null", "", `{`, `{}`, `[]`,
		`{"practices":0,"kind":"skill","skills":5}`,
		`{"practices":"0","kind":"skill","skills":[]}`,
		`{"practices":0,"kind":"skill","skills":[{"name":"kick","proficiency":"average","cost":"5"}]}`,
	} {
		c.handleGMCP("Char.Skills", bad)
		if got := c.State().Skills; !reflect.DeepEqual(got, before) {
			t.Fatalf("payload %q changed state to %+v", bad, got)
		}
	}
}

func TestDoorsFollowTheCurrentRoom(t *testing.T) {
	c := Client{buf: NewEventBuffer(64)}
	// Before any room is known, a door event has no room to belong to.
	c.handleGMCP("Room.Door", `{"num":3001,"dir":"s","name":"door","state":"closed"}`)
	if c.State().Doors.Known {
		t.Fatal("doors adopted before the room was known")
	}
	c.handleGMCP("Room.Info", `{"num":3001,"name":"The Temple Square","area":"Kir Drax'in","environment":"City","exits":{"n":3002}}`)
	c.handleGMCP("Room.Door", `{"num":3001,"dir":"s","name":"door","state":"closed"}`)
	c.handleGMCP("Room.Door", `{"num":3001,"dir":"e","state":"locked"}`)
	got := c.State().Doors
	want := Tracked[RoomDoors]{Known: true, Fresh: true, Seq: 4, Value: RoomDoors{Num: 3001, Doors: map[string]RoomDoor{
		"s": {Name: "door", State: "closed"}, "e": {State: "locked"},
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("doors:\n got %+v\nwant %+v", got, want)
	}

	// An event for another room never pollutes the current one.
	snapshot := c.State()
	c.handleGMCP("Room.Door", `{"num":3002,"dir":"n","name":"gate","state":"open"}`)
	if got := c.State().Doors; !reflect.DeepEqual(got, want) {
		t.Fatalf("a foreign room's door was folded in: %+v", got)
	}
	// A later event does not mutate a snapshot already handed out.
	c.handleGMCP("Room.Door", `{"num":3001,"dir":"s","state":"open"}`)
	if got := snapshot.Doors.Value.Doors["s"]; got.State != "closed" {
		t.Fatalf("earlier snapshot changed to %+v", got)
	}
	if got := c.State().Doors.Value.Doors["s"]; got != (RoomDoor{Name: "door", State: "open"}) {
		t.Fatalf("same exit not updated: %+v", got)
	}

	for _, bad := range []string{
		"null", "", `{`, `{}`, `[]`,
		`{"num":3001,"dir":"x","state":"closed"}`,
		`{"num":3001,"dir":"s","state":"ajar"}`,
		`{"num":"3001","dir":"s","state":"closed"}`,
		`{"num":0,"dir":"s","state":"closed"}`,
		`{"num":3001,"dir":"s","name":5,"state":"closed"}`,
	} {
		before := c.State().Doors
		c.handleGMCP("Room.Door", bad)
		if got := c.State().Doors; !reflect.DeepEqual(got, before) {
			t.Fatalf("payload %q changed state to %+v", bad, got)
		}
	}

	// The same room rendered again keeps its doors.
	c.handleGMCP("Room.Info", `{"num":3001,"name":"The Temple Square","area":"Kir Drax'in","environment":"City","exits":{}}`)
	if !c.State().Doors.Known || len(c.State().Doors.Value.Doors) != 2 {
		t.Fatalf("doors dropped on a same-room render: %+v", c.State().Doors)
	}
	raw, _ := json.Marshal(c.State())
	if !strings.Contains(string(raw), `"doors":{"known":true,"fresh":true,"seq":6,"value":{"num":3001,"doors":{"e":{"state":"locked"},"s":{"name":"door","state":"open"}}}}`) {
		t.Fatalf("doors JSON: %s", raw)
	}

	// A command that may change the room view marks them stale...
	c.markRoomStale()
	if c.State().Doors.Fresh {
		t.Fatal("doors still fresh after a room-changing command")
	}
	// ...and a different room drops them, until that room reports a door.
	c.handleGMCP("Room.Info", `{"num":3002,"name":"The Main Temple","area":"Kir Drax'in","environment":"Inside","exits":{}}`)
	if c.State().Doors.Known {
		t.Fatalf("doors kept across a room change: %+v", c.State().Doors)
	}
	c.handleGMCP("Room.Door", `{"num":3002,"dir":"n","state":"open"}`)
	if d := c.State().Doors; !d.Known || !d.Fresh || d.Value.Num != 3002 || !reflect.DeepEqual(d.Value.Doors, map[string]RoomDoor{"n": {State: "open"}}) {
		t.Fatalf("new room's door: %+v", d)
	}
}

func TestDoorEventWithoutNameOrDirection(t *testing.T) {
	c := Client{buf: NewEventBuffer(64)}
	c.handleGMCP("Room.Info", `{"num":3001,"name":"The Temple Square","exits":{"n":3002}}`)
	c.handleGMCP("Room.Door", `{"num":3001,"dir":"s","name":"gate","state":"closed"}`)
	c.handleGMCP("Room.Door", `{"num":3001,"dir":"s","state":"open"}`)
	if got := c.State().Doors.Value.Doors["s"]; got != (RoomDoor{Name: "gate", State: "open"}) {
		t.Fatalf("the exit's known name was lost: %+v", got)
	}
	// Another room's undirected event says nothing about these doors.
	c.handleGMCP("Room.Door", `{"num":3002,"state":"closed"}`)
	if !c.State().Doors.Known {
		t.Fatal("a foreign room's event dropped the doors")
	}
	// Some door here changed, but not which: no remembered state can be trusted.
	c.handleGMCP("Room.Door", `{"num":3001,"state":"closed"}`)
	if got := c.State().Doors; got.Known {
		t.Fatalf("kept %+v after an undirected change", got)
	}
}
