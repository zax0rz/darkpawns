package game

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// RoomView.ItemSources says, for each line the view lists, whether it is the
// prototype's own description or one the game wrote on the object at run
// time (pkg/game/look.go, buildRoomView). The player's look is not touched
// by it: Items still lists every object the viewer can see, by the line the
// game prints, and these tests hold the view to that look. Every fixture is
// invented.

// itemTextWorld is one lit room and four object prototypes: two plain, one
// that takes its wearer's name, one nobody sees.
func itemTextWorld() *parser.World {
	lit := []string{"0", "0", "0", "0"}
	return &parser.World{
		Zones: []parser.Zone{{Number: 1, Name: "Proving Grounds", TopRoom: 1099}},
		Rooms: []parser.Room{{VNum: 1001, Name: "Workshop", Zone: 1, Sector: SECT_INSIDE, Flags: lit, Description: "Benches stand in rows.\n"}},
		Objs: []parser.Obj{
			{VNum: 99001, Keywords: "stone", ShortDesc: "a painted stone", LongDesc: "A painted stone lies here.", Weight: 2},
			{VNum: 99002, Keywords: "golden halo", ShortDesc: "a golden halo", LongDesc: "A golden halo hovers here.", Weight: 1},
			{VNum: 99003, Keywords: "longsword", ShortDesc: "a longsword", LongDesc: "A longsword rests here.", Weight: 5, ExtraFlags: [4]int{1 << 17}},
			{VNum: 99004, Keywords: "veiled cap", ShortDesc: "a veiled cap", LongDesc: "A veiled cap lies here.", Weight: 1, ExtraFlags: [4]int{1 << 5}},
		},
	}
}

// TestRoomViewItemSourcesSayWhoseTextALineIs: a line the player reads is in
// the view whatever its source, and the source beside it says which lines
// are the prototype's own and which the game wrote at run time. Every
// runtime case is made by the code that makes it in play.
func TestRoomViewItemSourcesSayWhoseTextALineIs(t *testing.T) {
	w, ch := newWorldTextWorld(t, itemTextWorld())
	instance := func(vnum int) *ObjectInstance {
		t.Helper()
		proto, ok := w.GetObjPrototype(vnum)
		if !ok {
			t.Fatalf("no object prototype %d", vnum)
		}
		return NewObjectInstance(proto, -1)
	}
	room := func(item *ObjectInstance) {
		t.Helper()
		w.AddItemToRoom(item, 1001)
	}

	// The prototype's own line.
	room(instance(99001))

	// make_corpse: the line names who died, a player or a mobile.
	playerCorpse := w.makeCorpse("MARKER-DEAD", SexMale, nil, nil, 1001, combat.TYPE_UNDEFINED, 0, false, 100)
	if !strings.Contains(playerCorpse.GetLongDesc(), "MARKER-DEAD") {
		t.Fatalf("fixture: the player corpse's line does not name the dead player: %q", playerCorpse.GetLongDesc())
	}
	room(playerCorpse)
	room(w.makeCorpse("a paper puppet", SexNeutral, nil, nil, 1001, combat.TYPE_UNDEFINED, 0, true, 10, "puppet"))

	// create_money: the line is an amount bucket.
	money := w.createMoneyObject(37)
	if money.Prototype != nil || money.GetLongDesc() == "" {
		t.Fatalf("fixture: the money pile is not a prototype-less object with its own line: %+v", money.Prototype)
	}
	room(money)

	// The mold skill: a player's own words (the command is an immortal's).
	molder := NewPlayer(2, "Molder", 1001)
	molder.Inventory.SetCapacity(18, 0, 18, 10)
	halo := instance(99002)
	if err := molder.Inventory.AddItem(halo); err != nil {
		t.Fatal(err)
	}
	if res := DoMold(molder, "halo", "dragon", "MARKER-MOLD a tiny dragon"); !res.Success {
		t.Fatalf("mold: %s", res.MessageToCh)
	}
	room(halo)

	// The string command: a builder's words on the instance.
	strung := instance(99001)
	strung.SetLiveLongDesc("MARKER-STAFF somebody's own words lie here.")
	room(strung)

	// A name-taker's name was rewritten on the instance; its room line is
	// still the prototype's, and is world text.
	taker := instance(99003)
	NameEquippedObject(NewPlayer(3, "MARKER-WEARER", 1001), taker)
	if taker.GetShortDesc() == taker.Prototype.ShortDesc || taker.GetLongDesc() != taker.Prototype.LongDesc {
		t.Fatalf("fixture: the name-taker's short description was not rewritten, or its long one was: %q / %q", taker.GetShortDesc(), taker.GetLongDesc())
	}
	room(taker)

	// A line written at run time survives a save with the object.
	saved := instance(99001)
	saved.Runtime.LongDesc = "MARKER-SAVED a rewritten line loads with the object."
	room(saved)

	// An object the viewer cannot see is not listed at all
	// (src/act.informative.c:252), so it has no source either.
	unseen := instance(99004)
	room(unseen)
	if chCanSeeObj(ch, unseen) {
		t.Fatal("fixture: the viewer sees the object meant to be invisible")
	}

	result := w.DoLookRoomAt(ch, 1001, true)
	view := result.Room
	if view == nil {
		t.Fatal("the look built no view")
	}
	if len(view.Items) != 8 || len(view.ItemSources) != len(view.Items) {
		t.Fatalf("%d items and %d sources, want 8 and one source per item: %q", len(view.Items), len(view.ItemSources), view.Items)
	}
	if strings.Contains(strings.Join(view.Items, "\n"), "veiled") {
		t.Fatalf("the unseen object is listed: %q", view.Items)
	}

	// The player's own look lists every one of them by the same line the
	// view holds: the view's text is the player's, whichever its source.
	writes := roomLookWrites(w, result)
	for i, line := range view.Items {
		if !strings.Contains(writes, line) {
			t.Fatalf("item %d is in the view and not on the player's own screen: %q\n%s", i, line, writes)
		}
	}

	sourceOf := func(marker string) ItemTextSource {
		t.Helper()
		for i, line := range view.Items {
			if strings.Contains(line, marker) {
				return view.ItemSource(i)
			}
		}
		t.Fatalf("%q is not a listed line: %q", marker, view.Items)
		return ItemTextUnstated
	}
	for marker, want := range map[string]ItemTextSource{
		"A painted stone lies here.": ItemTextWorld, // the prototype's own
		"A longsword rests here.":    ItemTextWorld, // a rewritten name, an unrewritten line
		"MARKER-DEAD":                ItemTextRuntime,
		"corpse of a paper puppet":   ItemTextRuntime,
		money.GetLongDesc():          ItemTextRuntime,
		"MARKER-MOLD":                ItemTextRuntime,
		"MARKER-STAFF":               ItemTextRuntime,
		"MARKER-SAVED":               ItemTextRuntime,
	} {
		if got := sourceOf(marker); got != want {
			t.Errorf("source of the line holding %q = %v, want %v", marker, got, want)
		}
	}
	world := 0
	for _, source := range view.ItemSources {
		if source == ItemTextWorld {
			world++
		}
	}
	if world != 2 {
		t.Errorf("%d world lines, want 2: %q", world, view.Items)
	}
}

// TestRoomViewItemSourceFailsClosed: an entry the view recorded no source
// for is not vouched for. The zero value of the slice, an index past its
// end, a negative index and a view that is nil all answer ItemTextUnstated,
// which no consumer mistakes for world text.
func TestRoomViewItemSourceFailsClosed(t *testing.T) {
	if ItemTextUnstated != 0 || ItemTextWorld == 0 {
		t.Fatal("the zero value of ItemTextSource must be ItemTextUnstated, never ItemTextWorld")
	}
	handMade := &RoomView{Items: []string{"a painted stone lies here."}, ItemSources: []ItemTextSource{ItemTextWorld}}
	if got := handMade.ItemSource(0); got != ItemTextWorld {
		t.Fatalf("a recorded source = %v, want world", got)
	}
	for _, tc := range []struct {
		what string
		view *RoomView
		i    int
	}{
		{"a view that records no source", &RoomView{Items: []string{"a painted stone lies here."}}, 0},
		{"an index past the recorded sources", handMade, 1},
		{"a negative index", handMade, -1},
		{"no view", nil, 0},
	} {
		if got := tc.view.ItemSource(tc.i); got != ItemTextUnstated {
			t.Errorf("%s: ItemSource = %v, want unstated", tc.what, got)
		}
	}
	// The predicate behind the recorded source: world text is a prototype's
	// line with nothing written over it; everything else is not.
	proto := &parser.Obj{VNum: 1, Keywords: "stone", ShortDesc: "a painted stone", LongDesc: "A painted stone lies here."}
	if itemTextSource(NewObjectInstance(proto, -1)) != ItemTextWorld {
		t.Error("a prototype's own line is not world text")
	}
	rewritten := NewObjectInstance(proto, -1)
	rewritten.Runtime.LongDesc = "Somebody's words lie here."
	for _, item := range []*ObjectInstance{nil, {}, rewritten} {
		if itemTextSource(item) != ItemTextRuntime {
			t.Errorf("%+v: source = world text, want runtime", item)
		}
	}
}
