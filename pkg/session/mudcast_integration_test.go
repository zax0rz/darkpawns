package session

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
	"github.com/zax0rz/darkpawns/pkg/screen"
)

// Tests the integration of the v1.0.6 lanes wrote: each holds two lanes'
// work together where neither lane's own tests could see the other. The
// lanes' files keep their own tests; every fixture here is invented.

// TestMUDcastRoomViewHoldsToThePalette: the room view passes the same
// last-point check as every styled lane (mudcastTrustedStreamText), so a
// token outside the stream palette withholds the whole view instead of
// reaching a viewer. The room's renderers can only make the palette's own
// tokens, so the check withholds nothing a lane of this package writes: the
// controls on either side are the same view, published whole. Each of the
// three room inks is the one outside the palette in turn, so a renderer
// that borrowed another lane's colour cannot slip past by being unused.
func TestMUDcastRoomViewHoldsToThePalette(t *testing.T) {
	installMUDcastPolicyStore(t, t.TempDir())
	hub := newMockMUDcastHub(t, 0)
	s, _ := pairMUDcastLive(t, hub, 0, policyTestSharing)

	show := func(step string) {
		t.Helper()
		s.captureMUDcastRoomView(s.player, syntheticRoomView())
		if got := waitMUDcastOutput(t, hub); got != syntheticRoomText {
			t.Fatalf("%s: room frame = %q, want %q", step, got, syntheticRoomText)
		}
	}
	show("before")

	palette := mudcastInkSGR
	t.Cleanup(func() { mudcastInkSGR = palette })
	for _, tc := range []struct {
		what string
		ink  mudcastInk
	}{
		{"the room name", mudcastInkRoom},
		{"an occupant", mudcastInkOccupant},
		{"an item", mudcastInkItem},
	} {
		mudcastInkSGR = palette
		mudcastInkSGR[tc.ink] = "\x1b[1m" // intensity: not a palette token
		if mudcastPalette["\x1b[1m"] {
			t.Fatal("fixture: intensity is in the palette")
		}
		if mudcastTrustedStreamText(mudcastRoomText(syntheticRoomView())) {
			t.Fatalf("fixture: a view painted with intensity passed the last-point check")
		}
		s.captureMUDcastRoomView(s.player, syntheticRoomView())
		assertNoMUDcastOutput(t, hub, "a room view with "+tc.what+" painted outside the palette")
	}
	mudcastInkSGR = palette
	show("after")
}

// TestMUDcastEquipmentGlowRidesTheStyledFrame: the equipment lane's glow
// (the room/equipment detail lane) on the frame the presentation seam
// paints (the combat/prompt/equipment rendering lane). The two lanes were
// written apart: one pinned the glow in plain text and in the plain funnel's
// frame, the other pinned the styled frame with no glow. Together: the frame
// is the styled one, do_equipment's spacing kept, and the glow, in the game's
// colour, follows the seen item's name inside it.
func TestMUDcastEquipmentGlowRidesTheStyledFrame(t *testing.T) {
	m := makeTestManager(t)
	s := scoreFixture(t, m)
	lamp := game.NewObjectInstance(&parser.Obj{VNum: 4401, Keywords: "lamp", ShortDesc: "a tin lamp", ExtraFlags: [4]int{inventoryFixtureGlow}}, -1)
	veiled := game.NewObjectInstance(&parser.Obj{VNum: 4402, Keywords: "veil", ShortDesc: "a veiled lamp", ExtraFlags: [4]int{inventoryFixtureGlow | inventoryFixtureInvisible}}, -1)
	if err := s.player.Equipment.SetSlot(game.SlotWield, lamp); err != nil {
		t.Fatal(err)
	}
	if err := s.player.Equipment.SetSlot(game.SlotHold, veiled); err != nil {
		t.Fatal(err)
	}
	if !game.ChCanSeeObj(s.player, lamp) || game.ChCanSeeObj(s.player, veiled) {
		t.Fatal("fixture: the lamp must be seen and the veil must hide its lamp")
	}

	const listing = "You are using:\r\n" +
		"<wielded>            a tin lamp (glowing)\r\n" +
		"<held>               Something.\r\n"
	if got := mudcastStatsEquipmentText(s.player); got != listing {
		t.Fatalf("equipment text = %q, want %q", got, listing)
	}
	frame := mudcastStatsEquipmentStyled(s.player).text
	if want := equipmentFrame(listing); frame != want {
		t.Fatalf("styled frame = %q, want %q", frame, want)
	}
	if !mudcastTrustedStreamText(frame) {
		t.Fatalf("the styled equipment frame is not trusted stream text: %q", frame)
	}
	// One glow, the seen lamp's: the word alone in the game's colour, reset
	// before the closing paren.
	if n := strings.Count(frame, "glowing"); n != 1 {
		t.Fatalf("%d glows in the frame, want the seen lamp's alone: %q", n, frame)
	}
	if !strings.Contains(frame, "\r\n<wielded>            a tin lamp ("+screen.KWHT+"glowing"+screen.KNRM+")\r\n") {
		t.Fatalf("the seen lamp's line is not as the game paints it: %q", frame)
	}
}

// worldItemTexts is ItemSources for a room view built by hand whose every
// Items entry stands for an object's prototype line. A view the game builds
// records one source per item itself (game.buildRoomView); a fixture that
// records none would have its items left out of the stream, as an entry
// whose source nobody vouched for is.
func worldItemTexts(items int) []game.ItemTextSource {
	sources := make([]game.ItemTextSource, items)
	for i := range sources {
		sources[i] = game.ItemTextWorld
	}
	return sources
}

// TestMUDcastRoomTextRestatesWorldTextOnly: the stream's object list carries
// a line only where the view says it is the prototype's own
// (game.ItemTextWorld). A line the game wrote on the object at run time is
// left out whole, and so is an entry whose source the view did not record,
// or recorded as nothing: the list then has fewer lines, never a substitute,
// and the rest of the room is as it was.
func TestMUDcastRoomTextRestatesWorldTextOnly(t *testing.T) {
	const worldLine, runtimeLine = "A painted stone lies here.", "The corpse of MARKER-DEAD is lying here."
	item := func(text string) string { return mudcastInkLine(mudcastInkItem, padded(text)) + "\r\n" }
	room := mudcastInkLine(mudcastInkRoom, "Workshop") + "\r\n"
	occupant := mudcastInkLine(mudcastInkOccupant, "Alice") + "\r\n"

	// Two of three lines are world text. The list is last-found first, and
	// leaving one out moves neither of the others.
	view := &game.RoomView{
		Name:        "Workshop",
		Items:       []string{worldLine, runtimeLine, worldLine},
		ItemSources: []game.ItemTextSource{game.ItemTextWorld, game.ItemTextRuntime, game.ItemTextWorld},
		Players:     []string{"Alice"},
	}
	if got, want := mudcastRoomText(view), room+item(worldLine)+item(worldLine)+occupant; got != want {
		t.Fatalf("room text = %q, want %q", got, want)
	}

	// The unstated zero value is not world text either: a source slice of
	// the wrong content withholds like a missing one.
	view.ItemSources = []game.ItemTextSource{game.ItemTextWorld, 0, game.ItemTextWorld}
	if got, want := mudcastRoomText(view), room+item(worldLine)+item(worldLine)+occupant; got != want {
		t.Fatalf("room text with an unstated entry = %q, want %q", got, want)
	}
	for _, sources := range [][]game.ItemTextSource{nil, {}, {game.ItemTextRuntime}} {
		view.ItemSources = sources
		if got, want := mudcastRoomText(view), room+occupant; got != want {
			t.Fatalf("room text with sources %v = %q, want the room with no object line %q", sources, got, want)
		}
	}
	// Every line runtime: no object line, and no bare item colour either.
	view.ItemSources = []game.ItemTextSource{game.ItemTextRuntime, game.ItemTextRuntime, game.ItemTextRuntime}
	if got, want := mudcastRoomText(view), room+occupant; got != want {
		t.Fatalf("room text with every line runtime = %q, want %q", got, want)
	}
}

// TestMUDcastRoomWithholdsRuntimeObjectLines: end to end, through a real
// look, a room holding a world object, a corpse and a pile of coins. The
// player's own look lists all three, by the game's own lines. The stream
// carries the room and the world object, and neither line the game wrote at
// run time: the name the corpse's line carries and the coins never reach
// the hub. (A player's corpse is the same maker, make_corpse, and is held
// to its line in pkg/game's room_view_item_text_test.go.)
func TestMUDcastRoomWithholdsRuntimeObjectLines(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	s, w := detailLiveSession(t, hub, detailWorld([]parser.Mob{
		detailMob(1101, "puppet", "a MARKER-DEAD puppet", "a paper puppet bows to no one."),
	}))
	// A mobile in the room, killed by the game's own death path: the corpse
	// it leaves is described by a line the game writes then, naming it.
	mob, err := w.SpawnMob(1101, 1001)
	if err != nil {
		t.Fatal(err)
	}
	w.RawKillCombatant(mob, combat.TYPE_UNDEFINED)
	// Coins on the floor, by the command that drops them.
	s.player.Gold = 37
	if err := ExecuteCommand(s, "drop 37 coins", nil); err != nil {
		t.Fatal(err)
	}

	view, terminal := detailLook(t, s)
	for _, want := range []string{"tin kettle rests here.", "The corpse of a MARKER-DEAD puppet is lying here.", "gold coins is lying here."} {
		if !strings.Contains(terminal, want) {
			t.Fatalf("control: the player's own look lacks %q:\n%s", want, terminal)
		}
	}
	if len(view.Items) != 3 || len(view.ItemSources) != 3 {
		t.Fatalf("the view lists %d items with %d sources, want 3 and 3: %q", len(view.Items), len(view.ItemSources), view.Items)
	}
	sourceOf := func(marker string) game.ItemTextSource {
		t.Helper()
		for i, line := range view.Items {
			if strings.Contains(line, marker) {
				return view.ItemSource(i)
			}
		}
		t.Fatalf("%q is not a listed line: %q", marker, view.Items)
		return game.ItemTextUnstated
	}
	if sourceOf("tin kettle rests here.") != game.ItemTextWorld {
		t.Errorf("the kettle's prototype line is not world text: %q", view.Items)
	}
	for _, marker := range []string{"MARKER-DEAD", "gold coins is lying here."} {
		if sourceOf(marker) != game.ItemTextRuntime {
			t.Errorf("the runtime line holding %q is not marked runtime: %q", marker, view.Items)
		}
	}

	stream := detailOutput(t, hub)
	if want := detailRoomText("north west"); stream != want {
		t.Fatalf("stream = %q, want the room with the kettle alone %q", stream, want)
	}
	for _, secret := range []string{"MARKER-DEAD", "corpse", "coins", "gold"} {
		if strings.Contains(stream, secret) {
			t.Fatalf("the stream carries %q: %q", secret, stream)
		}
	}
}
