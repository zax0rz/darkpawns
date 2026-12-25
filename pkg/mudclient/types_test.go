package mudclient

import (
	"encoding/json"
	"testing"
)

func TestTrackedJSONSemantics(t *testing.T) {
	t.Run("known fresh observed-empty inventory preserves empty array", func(t *testing.T) {
		in := Tracked[[]ItemEntry]{Known: true, Fresh: true, Seq: 5, Value: []ItemEntry{}}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		const want = `{"known":true,"fresh":true,"seq":5,"value":[]}`
		if string(raw) != want {
			t.Fatalf("got %s, want %s", raw, want)
		}
		var roundTrip Tracked[[]ItemEntry]
		if err := json.Unmarshal(raw, &roundTrip); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !roundTrip.Known || !roundTrip.Fresh || roundTrip.Seq != 5 || roundTrip.Value == nil || len(roundTrip.Value) != 0 {
			t.Fatalf("round-trip lost observed-empty inventory: %#v", roundTrip)
		}
	})

	t.Run("known stale observed-empty inventory preserves empty array", func(t *testing.T) {
		in := Tracked[[]ItemEntry]{Known: true, Fresh: false, Seq: 5, Value: []ItemEntry{}}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		const want = `{"known":true,"fresh":false,"seq":5,"value":[]}`
		if string(raw) != want {
			t.Fatalf("got %s, want %s", raw, want)
		}
	})

	t.Run("known fresh observed-empty equipment preserves empty object", func(t *testing.T) {
		in := Tracked[map[string]ItemEntry]{Known: true, Fresh: true, Seq: 6, Value: map[string]ItemEntry{}}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		const want = `{"known":true,"fresh":true,"seq":6,"value":{}}`
		if string(raw) != want {
			t.Fatalf("got %s, want %s", raw, want)
		}
		var roundTrip Tracked[map[string]ItemEntry]
		if err := json.Unmarshal(raw, &roundTrip); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !roundTrip.Known || !roundTrip.Fresh || roundTrip.Seq != 6 || roundTrip.Value == nil || len(roundTrip.Value) != 0 {
			t.Fatalf("round-trip lost observed-empty equipment: %#v", roundTrip)
		}
	})

	t.Run("known stale observed-empty equipment preserves empty object", func(t *testing.T) {
		in := Tracked[map[string]ItemEntry]{Known: true, Fresh: false, Seq: 6, Value: map[string]ItemEntry{}}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		const want = `{"known":true,"fresh":false,"seq":6,"value":{}}`
		if string(raw) != want {
			t.Fatalf("got %s, want %s", raw, want)
		}
	})

	t.Run("known non-empty inventory and equipment preserve entries", func(t *testing.T) {
		invRaw, err := json.Marshal(Tracked[[]ItemEntry]{
			Known: true,
			Fresh: true,
			Seq:   9,
			Value: []ItemEntry{{Name: "a waterskin", VNum: 3138}},
		})
		if err != nil {
			t.Fatalf("marshal non-empty inventory: %v", err)
		}
		if string(invRaw) != `{"known":true,"fresh":true,"seq":9,"value":[{"name":"a waterskin","vnum":3138}]}` {
			t.Fatalf("non-empty inventory = %s", invRaw)
		}

		eqRaw, err := json.Marshal(Tracked[map[string]ItemEntry]{
			Known: true,
			Fresh: true,
			Seq:   10,
			Value: map[string]ItemEntry{"wield": {Name: "a short sword", VNum: 3020}},
		})
		if err != nil {
			t.Fatalf("marshal non-empty equipment: %v", err)
		}
		if string(eqRaw) != `{"known":true,"fresh":true,"seq":10,"value":{"wield":{"name":"a short sword","vnum":3020}}}` {
			t.Fatalf("non-empty equipment = %s", eqRaw)
		}
	})

	t.Run("known nil inventory and equipment omit value without inventing empty collections", func(t *testing.T) {
		invRaw, err := json.Marshal(Tracked[[]ItemEntry]{Known: true, Fresh: true, Seq: 7, Value: nil})
		if err != nil {
			t.Fatalf("marshal nil inventory: %v", err)
		}
		if string(invRaw) != `{"known":true,"fresh":true,"seq":7}` {
			t.Fatalf("nil inventory = %s, want omitted value", invRaw)
		}
		var invRT Tracked[[]ItemEntry]
		if err := json.Unmarshal(invRaw, &invRT); err != nil {
			t.Fatalf("unmarshal nil inventory: %v", err)
		}
		if !invRT.Known || invRT.Value != nil {
			t.Fatalf("nil inventory round-trip = %#v, want Value == nil", invRT)
		}

		eqRaw, err := json.Marshal(Tracked[map[string]ItemEntry]{Known: true, Fresh: true, Seq: 8, Value: nil})
		if err != nil {
			t.Fatalf("marshal nil equipment: %v", err)
		}
		if string(eqRaw) != `{"known":true,"fresh":true,"seq":8}` {
			t.Fatalf("nil equipment = %s, want omitted value", eqRaw)
		}
		var eqRT Tracked[map[string]ItemEntry]
		if err := json.Unmarshal(eqRaw, &eqRT); err != nil {
			t.Fatalf("unmarshal nil equipment: %v", err)
		}
		if !eqRT.Known || eqRT.Value != nil {
			t.Fatalf("nil equipment round-trip = %#v, want Value == nil", eqRT)
		}
	})

	t.Run("unknown buckets omit value and never invent placeholder structs or collections", func(t *testing.T) {
		cases := []struct {
			name string
			val  any
		}{
			{"inventory", Tracked[[]ItemEntry]{}},
			{"inventory with stale payload when unknown", Tracked[[]ItemEntry]{Known: false, Value: []ItemEntry{{Name: "leak", VNum: 1}}}},
			{"equipment", Tracked[map[string]ItemEntry]{}},
			{"affects", Tracked[Affects]{}},
			{"room", Tracked[RoomInfo]{}},
			{"room with stale payload when unknown", Tracked[RoomInfo]{Known: false, Value: RoomInfo{Num: 3001, Name: "Temple Square"}}},
			{"entities", Tracked[RoomEntities]{}},
			{"group", Tracked[GroupInfo]{}},
			{"vitals", Tracked[Vitals]{}},
		}
		for _, tc := range cases {
			raw, err := json.Marshal(tc.val)
			if err != nil {
				t.Fatalf("%s marshal: %v", tc.name, err)
			}
			if string(raw) != `{"known":false,"fresh":false}` {
				t.Fatalf("%s = %s, want {\"known\":false,\"fresh\":false}", tc.name, raw)
			}
		}
	})

	t.Run("known struct collection buckets preserve empty collections", func(t *testing.T) {
		cases := []struct {
			name string
			val  any
			want string
		}{
			{
				name: "affects",
				val:  Tracked[Affects]{Known: true, Fresh: true, Seq: 1, Value: Affects{Affects: []string{}}},
				want: `{"known":true,"fresh":true,"seq":1,"value":{"affects":[]}}`,
			},
			{
				name: "room empty exits",
				val:  Tracked[RoomInfo]{Known: true, Fresh: false, Seq: 2, Value: RoomInfo{Num: 3001, Name: "Cell", Area: "Jail", Environment: "Inside", Exits: map[string]int{}}},
				want: `{"known":true,"fresh":false,"seq":2,"value":{"num":3001,"name":"Cell","area":"Jail","environment":"Inside","exits":{}}}`,
			},
			{
				name: "entities empty",
				val:  Tracked[RoomEntities]{Known: true, Fresh: true, Seq: 3, Value: RoomEntities{Num: 3001, Players: []RoomPlayer{}, Mobs: []RoomMob{}, Items: []RoomItem{}}},
				want: `{"known":true,"fresh":true,"seq":3,"value":{"num":3001,"players":[],"mobs":[],"items":[]}}`,
			},
			{
				name: "group ungrouped",
				val:  Tracked[GroupInfo]{Known: true, Fresh: true, Seq: 4, Value: GroupInfo{Grouped: false, Members: []GroupMember{}}},
				want: `{"known":true,"fresh":true,"seq":4,"value":{"grouped":false,"members":[]}}`,
			},
		}
		for _, tc := range cases {
			raw, err := json.Marshal(tc.val)
			if err != nil {
				t.Fatalf("%s marshal: %v", tc.name, err)
			}
			if string(raw) != tc.want {
				t.Fatalf("%s = %s, want %s", tc.name, raw, tc.want)
			}
		}
	})
}

func TestHandleGMCPObservedEmptyAndNullPayloads(t *testing.T) {
	c := Client{buf: NewEventBuffer(64)}

	// Null GMCP payloads must not fabricate known buckets.
	c.handleGMCP("Char.Items.Inv", "null")
	c.handleGMCP("Char.Items.Eq", "null")
	c.handleGMCP("Room.Info", "null")
	if st := c.State(); st.Inventory.Known || st.Equipment.Known || st.Room.Known {
		t.Fatalf("null GMCP payload marked state known: inv=%+v eq=%+v room=%+v", st.Inventory, st.Equipment, st.Room)
	}

	// Non-empty then observed-empty transitions for inventory and equipment.
	c.handleGMCP("Char.Items.Inv", `[{"name":"a waterskin","vnum":3138}]`)
	c.handleGMCP("Char.Items.Eq", `{"wield":{"name":"a short sword","vnum":3020}}`)
	c.handleGMCP("Char.Items.Inv", `[]`)
	c.handleGMCP("Char.Items.Eq", `{}`)
	c.handleGMCP("Char.Affects", `{"affects":[]}`)
	c.handleGMCP("Room.Info", `{"num":3001,"name":"Cell","area":"Jail","environment":"Inside","exits":{}}`)
	c.handleGMCP("Room.Entities", `{"num":3001,"players":[],"mobs":[],"items":[]}`)
	c.handleGMCP("Group.Info", `{"grouped":false,"members":[]}`)

	raw, err := json.Marshal(c.State())
	if err != nil {
		t.Fatalf("marshal state: %v", err)
	}
	var full map[string]any
	if err := json.Unmarshal(raw, &full); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	decoded := make(map[string]map[string]any, 7)
	for _, k := range []string{"inventory", "equipment", "affects", "room", "entities", "group", "world_time"} {
		m, ok := full[k].(map[string]any)
		if !ok {
			t.Fatalf("missing bucket %q in %s", k, raw)
		}
		decoded[k] = m
	}

	invVal, ok := decoded["inventory"]["value"].([]any)
	if !ok || len(invVal) != 0 {
		t.Fatalf("inventory bucket lost observed-empty array: %#v", decoded["inventory"])
	}
	eqVal, ok := decoded["equipment"]["value"].(map[string]any)
	if !ok || len(eqVal) != 0 {
		t.Fatalf("equipment bucket lost observed-empty object: %#v", decoded["equipment"])
	}
	if _, hasVal := decoded["world_time"]["value"]; hasVal {
		t.Fatalf("unknown world_time bucket should omit value: %#v", decoded["world_time"])
	}

	// Mark room stale: known=true, fresh=false, value preserved.
	c.markRoomStale()
	staleRaw, err := json.Marshal(c.State())
	if err != nil {
		t.Fatalf("marshal stale state: %v", err)
	}
	var staleFull map[string]any
	if err := json.Unmarshal(staleRaw, &staleFull); err != nil {
		t.Fatalf("unmarshal stale state: %v", err)
	}
	roomObj := staleFull["room"].(map[string]any)
	if roomObj["known"] != true || roomObj["fresh"] != false {
		t.Fatalf("stale room metadata = %#v", roomObj)
	}
	if _, hasVal := roomObj["value"]; !hasVal {
		t.Fatalf("stale room lost value: %#v", roomObj)
	}

	// Darkness invalidation: known=false, fresh=false, value omitted.
	c.handleText("Darkness\r\n\r\nIt is too dark here to see much of anything...\r\n")
	darkRaw, err := json.Marshal(c.State())
	if err != nil {
		t.Fatalf("marshal dark state: %v", err)
	}
	var darkFull map[string]any
	if err := json.Unmarshal(darkRaw, &darkFull); err != nil {
		t.Fatalf("unmarshal dark state: %v", err)
	}
	for _, k := range []string{"room", "entities"} {
		b := darkFull[k].(map[string]any)
		if b["known"] != false || b["fresh"] != false {
			t.Fatalf("dark %s metadata = %#v", k, b)
		}
		if _, hasVal := b["value"]; hasVal {
			t.Fatalf("dark %s must omit value: %#v", k, b)
		}
	}
}
