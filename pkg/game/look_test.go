package game

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// TestListObjToCharCorpse verifies listObjToChar doesn't panic on a
// Prototype-nil object (a corpse) and renders its Runtime long description,
// matching list_obj_to_char mode 20 used by C room observation.
func TestListObjToCharCorpse(t *testing.T) {
	w, ch, lastMsg := newDonateTestWorld(t)

	corpse := w.makeCorpse("a goblin", 1, nil, nil, 1001, 0, 0, true, 50)
	w.AddItemToRoom(corpse, 1001)

	room := w.GetRoomInWorld(1001)
	if room == nil {
		t.Fatalf("expected room 1001 to exist")
	}

	w.listObjToChar(room, ch) // must not panic on the Prototype-nil corpse
	if msg := lastMsg(); !strings.Contains(msg, "The corpse of a goblin is lying here.") {
		t.Errorf("expected corpse long desc in room listing, got %q", msg)
	}
}

func TestPeekPreservesCLeadingActLineBreakBytes(t *testing.T) {
	// C uses one act() for the equipment heading and one for the inventory
	// heading (src/act.informative.c:451,467).
	w, err := NewWorld(&parser.World{
		Rooms: []parser.Room{{VNum: 1001, Name: "Peek Room", Zone: 1}},
	})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(w.StopAITicker)
	viewer := NewPlayer(1, "Peekviewer", 1001)
	viewer.SetLevel(LVL_IMMORT)
	viewer.Class = ClassThief
	viewer.SetPosition(combat.PosStanding)
	target := NewPlayer(2, "Peektarget", 1001)
	target.SetSex(SexMale)
	for _, player := range []*Player{viewer, target} {
		if err := w.AddPlayer(player); err != nil {
			t.Fatalf("AddPlayer %s: %v", player.Name, err)
		}
	}
	sword := NewObjectInstance(&parser.Obj{
		VNum: 2001, Keywords: "sword", ShortDesc: "a plain sword",
		WearFlags: [4]int{8193, 0, 0, 0},
	}, -1)
	if err := target.Inventory.AddItem(sword); err != nil {
		t.Fatalf("AddItem sword: %v", err)
	}
	if err := w.EquipItem(target, sword, eqWearWield); err != nil {
		t.Fatalf("EquipItem sword: %v", err)
	}
	output := make(map[string]string)
	w.MessageSink = func(name string, msg []byte) { output[name] += string(msg) }

	w.doPeek(viewer, nil, "peek", target.Name)
	for _, want := range []string{
		"\r\nPeektarget is using:\r\n",
		"\r\nYou attempt to peek at his inventory:\r\n",
	} {
		if !strings.Contains(output[viewer.Name], want) {
			t.Errorf("peek output %q is missing C act bytes %q", output[viewer.Name], want)
		}
	}
}

// observationMessageText joins the deferred message formats of an observation
// result so tests can assert on the exact bytes a viewer would receive.
func observationMessageText(result ObservationResult) string {
	var b strings.Builder
	for _, message := range result.Messages {
		b.WriteString(message.Format)
		b.WriteString("\n")
	}
	return b.String()
}

// C builds a player line as name + space + title, then appends its position;
// a missing title therefore leaves the doubled space (src/act.informative.c:551-566).
func TestPlayerPresenceLineUsesTitleWithoutInventedClassFallback(t *testing.T) {
	w := &World{}
	viewer := NewPlayer(1, "Viewer", 1001)
	player := NewPlayer(2, "Elvish", 1001)
	player.Race = RaceElf
	player.Class = ClassMageUser

	if got, want := w.playerPresenceLine(player, viewer), "Elvish  is standing here."; got != want {
		t.Fatalf("playerPresenceLine() = %q, want C title-based line %q", got, want)
	}
}

// DP-1133: C show_obj_to_char (mode 5) colorizes the bless/magic/glow
// annotations at complete color level.
func TestDoLookTargetObjectColorizesObjectFlagsAtCompleteColor(t *testing.T) {
	w, p, _ := newViewTestWorld(t)
	enableDetectAffects(p)
	setViewerColorLevel(p, 3)

	orb := newGlowFlaggedObject(5101)
	if err := p.Inventory.AddItem(orb); err != nil {
		t.Fatalf("AddItem: %v", err)
	}

	got := observationMessageText(w.DoLookTarget(p, "orb"))
	want := "You see nothing special.. (\x1b[34mblue glow\x1b[0m) (\x1b[33myellow glow\x1b[0m) (\x1b[37mglowing\x1b[0m)"
	if !strings.Contains(got, want) {
		t.Fatalf("object look at complete color = %q, want substring %q", got, want)
	}
}

// DP-1133: mode 6 (object with an extra description) goes through the same
// C show_obj_to_char flag code and must colorize identically.
func TestDoLookTargetObjectExtraDescColorizesObjectFlags(t *testing.T) {
	w, p, _ := newViewTestWorld(t)
	enableDetectAffects(p)
	setViewerColorLevel(p, 3)

	orb := NewObjectInstance(&parser.Obj{
		VNum:      5102,
		ShortDesc: "a runed orb",
		Keywords:  "orb",
		Weight:    1,
		ExtraDescs: []parser.ExtraDesc{{
			Keywords:    "orb",
			Description: "Ancient runes cover the orb.",
		}},
	}, -1)
	orb.SetExtraFlag(0, itemExtraGlow)
	if err := p.Inventory.AddItem(orb); err != nil {
		t.Fatalf("AddItem: %v", err)
	}

	got := observationMessageText(w.DoLookTarget(p, "orb"))
	if !strings.Contains(got, "Ancient runes cover the orb.") {
		t.Fatalf("mode 6 look lost the extra description: %q", got)
	}
	if !strings.Contains(got, " (\x1b[37mglowing\x1b[0m)") {
		t.Fatalf("mode 6 look at complete color = %q, want white glowing annotation", got)
	}
}

func TestDoLookTargetSyntheticExtraDescHasNoExtraBlankLine(t *testing.T) {
	w, p, _ := newViewTestWorld(t)
	money := w.createMoneyObject(1)
	if err := p.Inventory.AddItem(money); err != nil {
		t.Fatalf("AddItem: %v", err)
	}
	res := w.DoLookTarget(p, "coin")
	if len(res.Messages) != 2 {
		t.Fatalf("len(Messages) = %d, want 2 (%+v)", len(res.Messages), res.Messages)
	}
	if !res.Messages[0].Bare || res.Messages[0].Format != "It's just one miserable little gold coin." {
		t.Fatalf("Messages[0] = %+v, want bare money extra desc", res.Messages[0])
	}
	if !res.Messages[1].Bare || res.Messages[1].Format != "\r\n" {
		t.Fatalf("Messages[1] = %+v, want bare mode-6 empty line %q", res.Messages[1], "\r\n")
	}
}

// DP-1133: equipment shown by look <character> is C show_obj_to_char mode 1
// and colorizes at complete color level.
func TestDoLookTargetPlayerEquipmentColorizesObjectFlags(t *testing.T) {
	w, p, _ := newViewTestWorld(t)
	enableDetectAffects(p)
	setViewerColorLevel(p, 3)

	wielder := NewPlayer(2, "Wielder", 100)
	if err := w.AddPlayer(wielder); err != nil {
		t.Fatalf("AddPlayer wielder: %v", err)
	}
	orb := newGlowFlaggedObject(5103)
	if err := wielder.Inventory.AddItem(orb); err != nil {
		t.Fatalf("AddItem: %v", err)
	}
	if err := w.EquipItem(wielder, orb, eqWearWield); err != nil {
		t.Fatalf("Equip orb: %v", err)
	}

	got := observationMessageText(w.DoLookTarget(p, "wielder"))
	want := "a runed orb (\x1b[34mblue glow\x1b[0m) (\x1b[33myellow glow\x1b[0m) (\x1b[37mglowing\x1b[0m)"
	if !strings.Contains(got, want) {
		t.Fatalf("player equipment look at complete color = %q, want substring %q", got, want)
	}
}

// Room object lines render C's list_obj_to_char → oc_show_list path, whose
// annotations use the plain "...it glows" vocabulary at every color level.
// Test roomObjectLines directly so unrelated room-view ANSI (titles) is out
// of scope.
func TestRoomObjectLinesLeaveObjectFlagsUncolored(t *testing.T) {
	w, p, _ := newViewTestWorld(t)
	enableDetectAffects(p)
	setViewerColorLevel(p, 3)

	orb := newGlowFlaggedObject(5104)
	w.AddItemToRoom(orb, 100)

	room := w.GetRoomInWorld(100)
	if room == nil {
		t.Fatalf("expected room 100 to exist")
	}
	got := strings.Join(w.roomObjectLines(p, room), "\n")
	if strings.Contains(got, "\x1b[") {
		t.Fatalf("room object lines emitted ANSI on the oc_show_list path: %q", got)
	}
	for _, want := range []string{"...it glows blue", "...it glows gold", "...it glows white"} {
		if !strings.Contains(got, want) {
			t.Fatalf("room object lines lost plain annotation %q: %q", want, got)
		}
	}
}

// DP-1133 negative control: container contents render the same plain C
// oc_show_list vocabulary.
func TestDoLookInContainerLeavesObjectFlagsUncolored(t *testing.T) {
	w, p, _ := newViewTestWorld(t)
	enableDetectAffects(p)
	setViewerColorLevel(p, 3)

	sack := NewObjectInstance(&parser.Obj{
		VNum: 5105, ShortDesc: "a leather sack", Keywords: "sack",
		TypeFlag: ITEM_CONTAINER, Values: [4]int{1000, 0, 0, 0},
	}, -1)
	sack.Contains = append(sack.Contains, newGlowFlaggedObject(5106))
	if err := p.Inventory.AddItem(sack); err != nil {
		t.Fatalf("AddItem: %v", err)
	}

	got := observationMessageText(w.DoLookIn(p, "sack"))
	if strings.Contains(got, "\x1b[") {
		t.Fatalf("container contents emitted ANSI on the oc_show_list path: %q", got)
	}
	// C oc_show_list (mode 15) annotates flags as plain "...it glows X" lines.
	for _, want := range []string{"...it glows blue", "...it glows gold", "...it glows white"} {
		if !strings.Contains(got, want) {
			t.Fatalf("container contents lost mode-15 annotation %q: %q", want, got)
		}
	}
}

func TestObservationResultDefersDeliveryUntilRendered(t *testing.T) {
	world, err := NewWorld(&parser.World{Rooms: []parser.Room{{
		VNum:        1001,
		Name:        "Deferred Hall",
		Description: "The result owns this description.",
		Flags:       []string{"0", "0", "0", "0"},
	}}})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(world.StopAITicker)
	viewer := NewPlayer(1, "Viewer", 1001)
	if err := world.AddPlayer(viewer); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}
	var delivered strings.Builder
	world.MessageSink = func(_ string, message []byte) { delivered.Write(message) }

	result := world.DoLookRoom(viewer, true)
	if delivered.Len() != 0 {
		t.Fatalf("canonical operation delivered text before rendering: %q", delivered.String())
	}
	if result.Room == nil || result.Room.VNum != 1001 {
		t.Fatalf("RoomView = %#v, want room 1001", result.Room)
	}

	world.RenderObservationMessages(result)
	if !strings.Contains(delivered.String(), "Deferred Hall") {
		t.Fatalf("rendered messages omitted room name: %q", delivered.String())
	}
}

func TestLookTargetRoomExtraDescriptionPrecedesObjectExtraDescription(t *testing.T) {
	world, err := NewWorld(&parser.World{
		Rooms: []parser.Room{{
			VNum:  1001,
			Name:  "Precedence Room",
			Flags: []string{"0", "0", "0", "0"},
			ExtraDescs: []parser.ExtraDesc{{
				Keywords:    "sign plaque",
				Description: "The room-authored sign wins.",
			}},
		}},
		Objs: []parser.Obj{{
			VNum:      2001,
			Keywords:  "sign object",
			ShortDesc: "an object sign",
			LongDesc:  "An object sign is here.",
			ExtraDescs: []parser.ExtraDesc{{
				Keywords:    "sign",
				Description: "The object's sign loses.",
			}},
		}},
	})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(world.StopAITicker)
	viewer := NewPlayer(1, "Viewer", 1001)
	object, err := world.SpawnObject(2001, 1001)
	if err != nil {
		t.Fatalf("SpawnObject: %v", err)
	}
	world.AddItemToRoom(object, 1001)

	result := world.DoLookTarget(viewer, "sign")
	if len(result.Messages) != 1 {
		t.Fatalf("messages = %#v, want exactly the room extra description", result.Messages)
	}
	if got := result.Messages[0].Format; got != "The room-authored sign wins." {
		t.Fatalf("first target match = %q, want room extra description", got)
	}
}

// oc_show_list's room mode prefixes stacked objects with "[%2d] "
// (src/oc.c:123; mode 20 has no show_indent), so two identical objects in a
// room render as "[ 2] <description>" — never a suffixed count. Taught by
// kill-body-second-death-depth: the second corpse made the room hold two
// identical corpse objects and the census had never compared a stacked room
// line before (R1/R5h).
func TestRoomObjectLinesStackIdenticalObjectsWithCountPrefix(t *testing.T) {
	for _, tc := range []struct {
		count int
		want  string
	}{
		{2, "[ 2] A runed orb has been left here."},
		{12, "[12] A runed orb has been left here."},
	} {
		w, p, _ := newViewTestWorld(t)
		for i := 0; i < tc.count; i++ {
			w.AddItemToRoom(newGlowFlaggedObject(5104), 100)
		}
		room := w.GetRoomInWorld(100)
		if room == nil {
			t.Fatalf("expected room 100 to exist")
		}
		got := strings.Join(w.roomObjectLines(p, room), "\n")
		if !strings.Contains(got, tc.want) {
			t.Fatalf("count %d: room object lines = %q, want line %q", tc.count, got, tc.want)
		}
	}
}

// oc_show_list's room mode pads every line's text to 63 bytes after the
// prefix (src/oc.c:111-124: bare %-63s for a single object, "[%2d] " then
// %-63s for a stack). The trailing spaces are player-facing bytes the census
// normalizer trims (R1b) — this byte-level check is the proof mode for them.
func TestRoomObjectLinesPadToC63Bytes(t *testing.T) {
	w, p, _ := newViewTestWorld(t)

	one := newGlowFlaggedObject(5104)
	w.AddItemToRoom(one, 100)
	room := w.GetRoomInWorld(100)
	single := w.roomObjectLines(p, room)
	if len(single) == 0 {
		t.Fatal("no room object lines")
	}
	got := single[0]
	if len(got) != 63 {
		t.Fatalf("single-object line is %d bytes, want C's 63-byte pad: %q", len(got), got)
	}
	if !strings.HasPrefix(got, "A runed orb has been left here.") {
		t.Fatalf("single-object line text misplaced: %q", got)
	}

	for range 2 {
		w.AddItemToRoom(newGlowFlaggedObject(5105), 100)
	}
	stacked := w.roomObjectLines(p, room)
	var stackLine string
	for _, l := range stacked {
		if strings.HasPrefix(l, "[ 2]") {
			stackLine = l
		}
	}
	if stackLine == "" {
		t.Fatalf("no stacked line in %q", stacked)
	}
	// "[ 2] " is 5 bytes + 63 padded = 68.
	if len(stackLine) != 68 {
		t.Fatalf("stacked line is %d bytes, want 5 + C's 63-byte pad: %q", len(stackLine), stackLine)
	}
	if !strings.HasPrefix(stackLine, "[ 2] A runed orb has been left here.") || strings.TrimRight(stackLine, " ") != "[ 2] A runed orb has been left here." {
		t.Fatalf("stacked line text misplaced: %q", stackLine)
	}
}

// C list_obj_to_char (src/act.informative.c:259-260) passes GET_OBJ_WEIGHT(i)
// and *extra_flags to oc_onlist (src/oc.c:64-80). Because C folds container
// and corpse contents into GET_OBJ_WEIGHT, roomObjectLines must group on
// GetTotalWeight() and extra_flags[0] (s00083).
func TestRoomObjectLinesGroupByTotalWeightAndExtraWord0(t *testing.T) {
	w, p, _ := newViewTestWorld(t)
	room := w.GetRoomInWorld(100)

	newBag := func(vnum int) *ObjectInstance {
		return NewObjectInstance(&parser.Obj{
			VNum:      vnum,
			Keywords:  "bag",
			ShortDesc: "a leather bag",
			LongDesc:  "A leather bag lies here.",
			TypeFlag:  15, // ITEM_CONTAINER
			Weight:    2,
		}, -1)
	}
	stoneProto := &parser.Obj{
		VNum:      5202,
		Keywords:  "stone",
		ShortDesc: "a heavy stone",
		LongDesc:  "A heavy stone lies here.",
		Weight:    5,
	}

	bagFull1 := newBag(5201)
	bagFull1.AddToContainer(NewObjectInstance(stoneProto, -1))
	bagFull2 := newBag(5201)
	bagFull2.AddToContainer(NewObjectInstance(stoneProto, -1))
	bagEmpty := newBag(5201)
	// Differ only in extra_flags[1] (outside C's *extras = extra_flags[0]);
	// bagFull2 should still stack with bagFull1.
	bagFull2.SetExtraFlag(1, 0)

	w.AddItemToRoom(bagEmpty, 100)
	w.AddItemToRoom(bagFull1, 100)
	w.AddItemToRoom(bagFull2, 100)

	lines := w.roomObjectLines(p, room)
	if len(lines) != 2 {
		t.Fatalf("got %d lines %q, want 2 (one [ 2] stack + one unstacked empty bag)", len(lines), lines)
	}
	if !strings.HasPrefix(lines[0], "A leather bag lies here.") || !strings.HasPrefix(lines[1], "[ 2] A leather bag lies here.") {
		t.Fatalf("unexpected room object lines: %q", lines)
	}
}
