package session

import (
	"encoding/json"
	"math/bits"
	"reflect"
	"strings"
	"testing"
	"time"

	mudcast "github.com/mudcast/mudcast/sdk/go"
	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// Typed room details on the stream: the exit line and the sanctuary line
// after a listed mobile (mudcast_capture.go, mudcast_room_layout.go). Each is
// written from a detail the game layer resolved for this viewer
// (game.RoomView.AutoExits and MobAuras), never from the room or the mobile,
// and each test holds the stream to what the player's own look wrote. Every
// fixture is invented.

// Affect bit indices as pkg/game names them (AFF_* order, src/structs.h);
// the unexported ones are repeated here only to dress a fixture, and every
// use has the player's own line as its control.
const (
	detailAffSanctuary   = 7
	detailAffDetectAlign = 2
	detailAffDetectMagic = 4
)

// detailWorld is two lit rooms. Room A has an open exit, an open door, a
// closed concealed door, an exit to nowhere and one object, so that a look
// at it has every kind of line the stream writes and do_auto_exits has one
// exit of each kind to decide on; Room B is where the real ones lead.
func detailWorld(mobs []parser.Mob) *parser.World {
	lit := []string{"0", "0", "0", "0"}
	return &parser.World{
		Zones: []parser.Zone{{Number: 1, Name: "Proving Grounds", TopRoom: 1099}},
		Rooms: []parser.Room{
			{
				VNum: 1001, Name: "Room A", Zone: 1, Sector: game.SECT_INSIDE, Flags: lit, Description: "A plain room.",
				Exits: map[string]parser.Exit{
					"north": {Direction: "north", ToRoom: 1002},
					"east":  {Direction: "east", ToRoom: 1002, Keywords: "secret hatch", ExitInfo: parser.ExitIsDoor | parser.ExitClosed},
					"west":  {Direction: "west", ToRoom: 1002, Keywords: "gate", ExitInfo: parser.ExitIsDoor},
					// An exit to nowhere (NOWHERE is 0) is never listed.
					"up": {Direction: "up", ToRoom: 0},
				},
			},
			{VNum: 1002, Name: "Room B", Zone: 1, Sector: game.SECT_INSIDE, Flags: lit},
		},
		Mobs: mobs,
		Objs: []parser.Obj{{VNum: 99003, Keywords: "kettle", ShortDesc: "a tin kettle", LongDesc: "a tin kettle rests here."}},
	}
}

// detailMob is a mobile standing at its default position, so the look lists
// it by its long description. parser.Mob.Sex is C's encoding: 1 is male.
func detailMob(vnum int, keyword, short, long string) parser.Mob {
	return parser.Mob{
		VNum: vnum, Keywords: keyword, ShortDesc: short, LongDesc: long + "\n", Sex: 1,
		Position: combat.PosStanding, DefaultPos: combat.PosStanding, HP: parser.DiceRoll{Plus: 10},
	}
}

// detailLiveSession pairs a live stream for Walker, in world's room 1001, the
// way startLiveMUDcastPair does, and puts Walker in the world so the look's
// writes reach the sinks.
func detailLiveSession(t *testing.T, hub *mockMUDcastHub, world *parser.World) (*Session, *game.World) {
	t.Helper()
	t.Cleanup(func() { SetMUDcastConfig(MUDcastConfig{}) })
	SetMUDcastConfig(MUDcastConfig{HubURL: hub.server.URL, MinDelaySec: 0})
	w, err := game.NewWorld(world)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)
	m := newTestManager(t, w, nil)
	s := makeTestSession(t, m, "Walker", 1001, true)
	m.mu.Lock()
	m.sessions["walker"] = s
	m.mu.Unlock()
	t.Cleanup(s.closeMUDcast)
	s.player.SetPosition(combat.PosStanding)
	if err := w.AddPlayer(s.player); err != nil {
		t.Fatal(err)
	}
	kettle, err := w.SpawnObject(99003, 1001)
	if err != nil {
		t.Fatal(err)
	}
	w.AddItemToRoom(kettle, 1001)
	s.EnableGMCP()
	drainQueued(t, s)
	s.HandleGMCP("MUDcast.Pair", `{}`)
	waitForGMCP(t, s, "MUDcast.PairCode")
	waitForGMCP(t, s, "MUDcast.Status")
	drainQueued(t, s)
	return s, w
}

// detailRoomText is Room A as the stream carries it up to its occupants:
// the name, the description, the given exit line and the room's object, in
// look_at_room's order. An empty exits writes no exit line.
func detailRoomText(exits string) string {
	text := mudcastInkLine(mudcastInkRoom, "Room A") + "\r\n" + "A plain room.\r\n"
	if exits != "" {
		text += detailExitLine(exits)
	}
	return text + mudcastInkLine(mudcastInkItem, padded("a tin kettle rests here.")) + "\r\n"
}

// detailLook has Walker look at the room they stand in, through the real
// observation path, and returns the look's typed view and every byte the
// look wrote to Walker's own terminal. It reads nothing from the hub: what
// the stream did with the look is for the caller to decide.
func detailLook(t *testing.T, s *Session) (view *game.RoomView, terminal string) {
	t.Helper()
	var own strings.Builder
	capture := func(name string, message []byte) {
		if name == s.player.GetName() {
			own.Write(message)
		}
	}
	s.manager.world.MessageSink = capture
	s.manager.world.LiteralMessageSink = capture

	result := s.manager.world.DoLookRoom(s.player, true)
	if result.Room == nil {
		t.Fatal("the look built no view: is the fixture room lit and the viewer sighted?")
	}
	if err := s.sendObservation(result, ""); err != nil {
		t.Fatalf("sendObservation: %v", err)
	}
	drainQueued(t, s) // Room.Info and the state frame are the player's own client's
	return result.Room, own.String()
}

// detailOutput reads the stream's next text frame.
func detailOutput(t *testing.T, hub *mockMUDcastHub) string {
	t.Helper()
	var stream string
	if err := json.Unmarshal(hub.waitFrameCode(t, mudcast.CodeOutput).Data, &stream); err != nil {
		t.Fatalf("decode output frame: %v", err)
	}
	return stream
}

func detailExitLine(exits string) string {
	return mudcastInkLine(mudcastInkRoom, "[ Exits: "+exits+" ]") + "\r\n"
}

// detailPaintedLines is how many lines mudcastRoomBlock paints for one view
// entry: the non-empty lines left after sanitizing, or none for white space.
func detailPaintedLines(entry string) int {
	text := strings.TrimRight(mudcastSanitize(entry), "\r\n")
	if strings.TrimSpace(text) == "" {
		return 0
	}
	painted := 0
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if line != "" {
			painted++
		}
	}
	return painted
}

// The exit line is the player's own: with autoexit on, the open exits in the
// game's order; the closed door for an immortal only, in parentheses; and no
// line at all, for anyone, with the preference off. What the player was not
// shown never reaches the stream.
func TestMUDcastRoomExitsStreamAsThePlayerReadsThem(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	s, _ := detailLiveSession(t, hub, detailWorld(nil))
	if !s.player.GetAutoExit() {
		t.Fatal("setup: a new character's autoexit is on")
	}

	// A mortal: north and west, between the description and the object. The
	// concealed east door is in neither the line nor the stream.
	view, terminal := detailLook(t, s)
	if stream, want := detailOutput(t, hub), detailRoomText("north west"); stream != want || stream != mudcastRoomText(view) {
		t.Fatalf("stream = %q, want %q (view %+v)", stream, want, view)
	}
	if !strings.Contains(terminal, "[ Exits: north west ]\r\n") || strings.Contains(terminal, "east") {
		t.Fatalf("control: the player's own look = %q, want \"[ Exits: north west ]\" and no east", terminal)
	}
	for _, secret := range []string{"east", "hatch", "Room B", "1002"} {
		if strings.Contains(mudcastRoomText(view), secret) {
			t.Fatalf("stream carries %q: %q", secret, mudcastRoomText(view))
		}
	}

	// Preference off: the player reads no exit line, and neither does the
	// stream, though the room's exits are unchanged.
	s.player.SetAutoExit(false)
	view, terminal = detailLook(t, s)
	if stream := detailOutput(t, hub); stream != detailRoomText("") || view.AutoExits != nil {
		t.Fatalf("autoexit off: stream = %q (view %+v), want the room without an exit line", stream, view)
	}
	if strings.Contains(terminal, "Exits") {
		t.Fatalf("control: autoexit off and the player still reads an exit line: %q", terminal)
	}

	// An immortal is shown the closed door; the stream's parentheses say
	// what the player's do. The door's keyword and destination stay out.
	s.player.SetAutoExit(true)
	s.player.SetLevel(game.LVL_IMMORT)
	view, terminal = detailLook(t, s)
	if stream, want := detailOutput(t, hub), detailRoomText("north (east) west"); stream != want || view.AutoExits == nil {
		t.Fatalf("immortal: stream = %q (view %+v), want %q", stream, view, want)
	}
	if !strings.Contains(terminal, "[ Exits: north (east) west ]\r\n") {
		t.Fatalf("control: the immortal's own look = %q, want \"[ Exits: north (east) west ]\"", terminal)
	}
	for _, secret := range []string{"hatch", "Room B", "1002"} {
		if strings.Contains(mudcastRoomText(view), secret) {
			t.Fatalf("immortal: stream carries %q: %q", secret, mudcastRoomText(view))
		}
	}
}

// The view's exit list and Room.Info's exits are one selection: for a mortal
// and for an immortal, the directions the one lists are the directions the
// other maps, closed ones included or left out together. (That a closed exit
// is in Room.Info for an immortal only is gmcpVisibleExits' own rule, and
// that the view marks it Closed for an immortal only is pinned in pkg/game.)
func TestMUDcastViewAutoExitsMatchTheRoomInfoFilter(t *testing.T) {
	w, err := game.NewWorld(detailWorld(nil))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)
	for _, viewer := range []struct {
		name     string
		level    int
		immortal bool
		want     []game.ExitView
	}{
		{name: "mortal", level: 1, want: []game.ExitView{{Direction: "north"}, {Direction: "west"}}},
		{name: "immortal", level: game.LVL_IMMORT, immortal: true, want: []game.ExitView{
			{Direction: "north"}, {Direction: "east", Closed: true}, {Direction: "west"},
		}},
	} {
		t.Run(viewer.name, func(t *testing.T) {
			ch := game.NewPlayer(1, "Viewer", 1001)
			ch.SetLevel(viewer.level)
			ch.SetAutoExit(true)
			result := w.DoLookRoomAt(ch, 1001, true)
			if result.Room == nil || !reflect.DeepEqual(result.Room.AutoExits, &game.AutoExitsView{Exits: viewer.want}) {
				t.Fatalf("view exits = %+v, want %+v", result.Room, viewer.want)
			}
			info := gmcpVisibleExits(w.GetRoomInWorld(1001), viewer.immortal)
			if len(info) != len(viewer.want) {
				t.Fatalf("Room.Info exits %v list %d directions, the view %d", info, len(info), len(viewer.want))
			}
			for _, exit := range viewer.want {
				if info[gmcpExitKeys[exit.Direction]] != 1002 {
					t.Fatalf("Room.Info exits %v lack %q", info, exit.Direction)
				}
			}
		})
	}
}

// The sanctuary line follows its own mobile, in the occupants' ink, wherever
// the mobile sits in the list, and a mobile without it gets none.
func TestMUDcastRoomSanctuaryAuraFollowsItsMobile(t *testing.T) {
	const (
		black  = "...he is surrounded by a black aura!"
		bright = "...he glows with a bright light!"
	)
	view := &game.RoomView{
		Name:    "Nave",
		Players: []string{"Alice"},
		Mobs:    []string{"a rat scurries here.", "a warden stands guard here.", "A priest is sitting here."},
		// Recorded out of list order on purpose: each must still land
		// after the mobile it names.
		MobAuras: []game.MobAuraView{
			{Mob: 2, Kind: game.MobAuraSanctuary, Text: bright},
			{Mob: 1, Kind: game.MobAuraSanctuary, Text: black},
		},
	}
	plain := mudcastInkLine(mudcastInkRoom, "Nave") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, "Alice") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, "a rat scurries here.") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, "a warden stands guard here.") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, "A priest is sitting here.") + "\r\n"
	want := mudcastInkLine(mudcastInkRoom, "Nave") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, "Alice") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, "a rat scurries here.") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, "a warden stands guard here.") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, black) + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, "A priest is sitting here.") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, bright) + "\r\n"
	if got := mudcastRoomText(view); got != want {
		t.Fatalf("room text = %q, want %q", got, want)
	}
	// Nothing recorded: the same room, without the two lines. A view built
	// before the field existed has exactly this shape.
	view.MobAuras = nil
	if got := mudcastRoomText(view); got != plain {
		t.Fatalf("room text without auras = %q, want %q", got, plain)
	}
}

// An aura entry reaches the stream only as game.MobAuraSanctuary, and only
// for a mobile whose own line the stream wrote: another kind, an index that
// names no mobile, or a mobile with nothing to show adds no line.
func TestMUDcastRoomSanctuaryAuraNegatives(t *testing.T) {
	const line = "...he glows with a bright light!"
	name := mudcastInkLine(mudcastInkRoom, "Nave") + "\r\n"
	rat := mudcastInkLine(mudcastInkOccupant, "a rat scurries here.") + "\r\n"
	warden := mudcastInkLine(mudcastInkOccupant, "a warden stands guard here.") + "\r\n"
	aura := mudcastInkLine(mudcastInkOccupant, line) + "\r\n"

	cases := []struct {
		name   string
		aura   game.MobAuraView
		warden string // the second mobile's own line; the rat's is fixed
		want   string
	}{
		{name: "sanctuary, the control", aura: game.MobAuraView{Mob: 1, Kind: game.MobAuraSanctuary, Text: line}, warden: "a warden stands guard here.", want: name + rat + warden + aura},
		{name: "zero kind", aura: game.MobAuraView{Mob: 1, Kind: 0, Text: line}, warden: "a warden stands guard here.", want: name + rat + warden},
		{name: "a kind nothing records", aura: game.MobAuraView{Mob: 1, Kind: game.MobAuraKind(2), Text: line}, warden: "a warden stands guard here.", want: name + rat + warden},
		{name: "the largest kind", aura: game.MobAuraView{Mob: 1, Kind: game.MobAuraKind(255), Text: line}, warden: "a warden stands guard here.", want: name + rat + warden},
		{name: "index past the list", aura: game.MobAuraView{Mob: 2, Kind: game.MobAuraSanctuary, Text: line}, warden: "a warden stands guard here.", want: name + rat + warden},
		{name: "negative index", aura: game.MobAuraView{Mob: -1, Kind: game.MobAuraSanctuary, Text: line}, warden: "a warden stands guard here.", want: name + rat + warden},
		// The mobile's own line is blank: the game would have had nothing to
		// follow, so the aura is not written either.
		{name: "a mobile with no line of its own", aura: game.MobAuraView{Mob: 1, Kind: game.MobAuraSanctuary, Text: line}, warden: " \t", want: name + rat},
		{name: "a mobile whose line is only an escape", aura: game.MobAuraView{Mob: 1, Kind: game.MobAuraSanctuary, Text: line}, warden: "\x1b[31m", want: name + rat},
		{name: "an aura that is only an escape", aura: game.MobAuraView{Mob: 1, Kind: game.MobAuraSanctuary, Text: "\x1b[0m"}, warden: "a warden stands guard here.", want: name + rat + warden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			view := &game.RoomView{Name: "Nave", Mobs: []string{"a rat scurries here.", tc.warden}, MobAuras: []game.MobAuraView{tc.aura}}
			if got := mudcastRoomText(view); got != tc.want {
				t.Fatalf("room text = %q, want %q", got, tc.want)
			}
		})
	}

	// A room of players only: an entry cannot attach a line to any of them,
	// whatever index it names. Players are listed by name and nothing else.
	players := &game.RoomView{
		Name: "Nave", Players: []string{"Alice", "Bob"},
		MobAuras: []game.MobAuraView{{Mob: 0, Kind: game.MobAuraSanctuary, Text: line}},
	}
	if got, want := mudcastRoomText(players),
		name+mudcastInkLine(mudcastInkOccupant, "Alice")+"\r\n"+mudcastInkLine(mudcastInkOccupant, "Bob")+"\r\n"; got != want {
		t.Fatalf("players-only room text = %q, want %q", got, want)
	}
}

// The view's raw Exits and Doors are never read: they list the closed and
// concealed exits a mortal was not shown. The exit line comes from
// RoomView.AutoExits alone, so a view that carries both says only what the
// typed list holds.
func TestMUDcastRoomTextNeverReadsTheUnfilteredExits(t *testing.T) {
	title := mudcastInkLine(mudcastInkRoom, "Room A") + "\r\n"
	raw := []string{"north", "east"}
	doors := []game.DoorView{{Direction: "east", Closed: true, Locked: true}}

	if got := mudcastRoomText(&game.RoomView{Name: "Room A", Exits: raw, Doors: doors}); got != title {
		t.Fatalf("a view with raw exits and no typed list wrote an exit line: %q", got)
	}
	if got := mudcastRoomText(&game.RoomView{Name: "Room A", Exits: raw, Doors: doors, AutoExits: &game.AutoExitsView{}}); got != title+detailExitLine("None!") {
		t.Fatalf("an empty typed list = %q, want %q", got, title+detailExitLine("None!"))
	}
	withNorth := title + detailExitLine("north")
	if got := mudcastRoomText(&game.RoomView{
		Name: "Room A", Exits: raw, Doors: doors,
		AutoExits: &game.AutoExitsView{Exits: []game.ExitView{{Direction: "north"}}},
	}); got != withNorth {
		t.Fatalf("typed list of north = %q, want %q", got, withNorth)
	}
	// Brief: no description, so the exit line follows the name directly.
	if got := mudcastRoomText(&game.RoomView{
		Name: "Room A", Exits: raw,
		AutoExits: &game.AutoExitsView{Exits: []game.ExitView{{Direction: "up"}, {Direction: "down"}}},
	}); got != title+detailExitLine("up down") {
		t.Fatalf("brief room = %q, want %q", got, title+detailExitLine("up down"))
	}
}

// Control bytes in the new view fields — a direction, an aura's text —
// reach the stream as text or not at all: nothing a terminal can act on
// survives, and every escape in the frame is the palette's, two per painted
// line.
func TestMUDcastRoomDetailInjectionSafety(t *testing.T) {
	for _, p := range styleInjectPayloads {
		text := "Before" + p.in
		if !p.atEnd {
			text += "After"
		}
		for name, tc := range map[string]struct {
			view *game.RoomView
			// entry is the view entry the detail's lines are laid out
			// from, as mudcastRoomText hands it to mudcastRoomBlock.
			entry func() string
		}{
			"direction": {
				view:  &game.RoomView{Name: "Hall", AutoExits: &game.AutoExitsView{Exits: []game.ExitView{{Direction: text}}}},
				entry: func() string { return mudcastAutoExitsText([]game.ExitView{{Direction: text}}) },
			},
			"closed": {
				view:  &game.RoomView{Name: "Hall", AutoExits: &game.AutoExitsView{Exits: []game.ExitView{{Direction: text, Closed: true}}}},
				entry: func() string { return mudcastAutoExitsText([]game.ExitView{{Direction: text, Closed: true}}) },
			},
			"aura text": {
				view:  &game.RoomView{Name: "Hall", Mobs: []string{"a rat"}, MobAuras: []game.MobAuraView{{Mob: 0, Kind: game.MobAuraSanctuary, Text: text}}},
				entry: func() string { return text },
			},
		} {
			stream := mudcastRoomText(tc.view)
			plain := withoutInk(stream)
			assertStreamTextIsClean(t, name+" "+p.name, plain)

			// The name, the detail, and for the aura the mobile between them.
			painted := 1 + len(tc.view.Mobs) + detailPaintedLines(tc.entry())
			if esc := strings.Count(stream, "\x1b"); esc != 2*painted {
				t.Fatalf("%s %s: %d escapes for %d painted lines: %q", name, p.name, esc, painted, stream)
			}
			if !strings.Contains(plain, "Before") {
				t.Fatalf("%s %s: lost the text before the payload: %q", name, p.name, plain)
			}
			if !p.atEnd && strings.Contains(plain, "After") == p.eatsRest {
				t.Fatalf("%s %s: text after the payload %s: %q", name, p.name, map[bool]string{true: "survived", false: "was lost"}[p.eatsRest], plain)
			}
		}
	}
}

// A real look, streamed: the exit line where the player reads it, and the
// sanctuary line of the one mobile under sanctuary, after that mobile and in
// the occupants' ink. A player under sanctuary is listed by name, as before,
// and gets no sanctuary line on the stream, though the player's own look
// sends one.
func TestMUDcastRoomSanctuaryAuraStreamsForMobilesOnly(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	s, w := detailLiveSession(t, hub, detailWorld([]parser.Mob{
		detailMob(99001, "rat", "a rat", "a rat scurries here."),
		detailMob(99002, "warden", "a warden", "a warden stands guard here."),
	}))
	warden, err := w.SpawnMob(99002, 1001)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.SpawnMob(99001, 1001); err != nil { // arrived last: listed first among the mobiles
		t.Fatal(err)
	}
	warden.SetAffected(detailAffSanctuary)

	alice := game.NewPlayer(2, "Alice", 1001)
	alice.SetPosition(combat.PosStanding)
	alice.SetAffect(detailAffSanctuary, true)
	alice.SetSex(game.SexFemale)
	if err := w.AddPlayer(alice); err != nil {
		t.Fatal(err)
	}

	view, terminal := detailLook(t, s)
	stream := detailOutput(t, hub)
	want := detailRoomText("north west") +
		mudcastInkLine(mudcastInkOccupant, "Alice") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, "a rat scurries here.") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, "a warden stands guard here.") + "\r\n" +
		mudcastInkLine(mudcastInkOccupant, "...he glows with a bright light!") + "\r\n"
	if stream != want || stream != mudcastRoomText(view) {
		t.Fatalf("stream = %q, want %q (view %+v)", stream, want, view)
	}
	// Reach controls: the player's own look has both sanctuary lines, the
	// player's and the mobile's, each right after its own line; the rat,
	// not under sanctuary, has none.
	const aliceAura = "...she glows with a bright light!"
	for _, pair := range [][2]string{
		{"Alice  is standing here.\r\n", aliceAura + "\r\n"},
		{"a warden stands guard here.\r\n", "...he glows with a bright light!\r\n"},
	} {
		if !strings.Contains(terminal, pair[0]+pair[1]) {
			t.Fatalf("control: the player's look lacks %q after %q: %q", pair[1], pair[0], terminal)
		}
	}
	if strings.Contains(terminal, "a rat scurries here.\r\n...") {
		t.Fatalf("control: the look gives the rat an aura line: %q", terminal)
	}
	for _, leak := range []string{aliceAura, "she glows"} {
		if strings.Contains(stream, leak) {
			t.Fatalf("stream carries the player's sanctuary %q: %q", leak, stream)
		}
	}
}

// The details ride the room text's lane and inherit its gates: under the map
// mask and blackout, and in a private room, the look reaches the player and
// the stream gets nothing of it, exits and sanctuary line included. Each
// withheld case has a control on both sides, from the same stream.
func TestMUDcastRoomDetailWithheldUnderMasksAndInPrivateRooms(t *testing.T) {
	hub := newMockMUDcastHub(t, 1)
	s, w := detailLiveSession(t, hub, detailWorld([]parser.Mob{detailMob(99002, "warden", "a warden", "a warden stands guard here.")}))
	warden, err := w.SpawnMob(99002, 1001)
	if err != nil {
		t.Fatal(err)
	}
	warden.SetAffected(detailAffSanctuary)

	const (
		exits = "[ Exits: north west ]"
		aura  = "...he glows with a bright light!"
	)
	// expectStreamed: the look reaches the player with both details, and
	// the stream with the same room text.
	expectStreamed := func(step string) {
		t.Helper()
		view, terminal := detailLook(t, s)
		stream := detailOutput(t, hub)
		for _, detail := range []string{exits, aura} {
			if !strings.Contains(stream, detail) || !strings.Contains(terminal, detail) {
				t.Fatalf("%s: %q is not on both the stream %q and the player's look %q", step, detail, stream, terminal)
			}
		}
		if stream != mudcastRoomText(view) {
			t.Fatalf("%s: stream %q is not the view's text %q", step, stream, mudcastRoomText(view))
		}
	}
	// expectWithheld: the look reaches the player, whole, and the hub has
	// received no frame for it.
	expectWithheld := func(step string) {
		t.Helper()
		_, terminal := detailLook(t, s)
		for _, detail := range []string{exits, aura} {
			if !strings.Contains(terminal, detail) {
				t.Fatalf("%s control: the player's look lacks %q: %q", step, detail, terminal)
			}
		}
		assertNoMUDcastFrame(t, hub, 300*time.Millisecond)
	}
	expectStreamed("unmasked")

	// Map mask, confirmed by the hub: location is withheld whole.
	s.HandleGMCP("MUDcast.Mask", `{"mode":"map"}`)
	hub.waitFrameCode(t, mudcast.CodeStatus)
	waitForGMCP(t, s, "MUDcast.Status")
	expectWithheld("map mask")

	s.HandleGMCP("MUDcast.Mask", `{"mode":"none"}`)
	hub.waitFrameCode(t, mudcast.CodeStatus)
	waitForGMCP(t, s, "MUDcast.Status")
	expectStreamed("after unmask")

	// Blackout, as a panic leaves it.
	s.mudcast.mu.Lock()
	s.mudcast.mask = mudcast.MaskBlackout
	s.mudcast.mu.Unlock()
	expectWithheld("blackout")
	s.mudcast.mu.Lock()
	s.mudcast.mask = mudcast.MaskNone
	s.mudcast.mu.Unlock()
	expectStreamed("after blackout")

	// A private room: standing in it, the stream says nothing of the look.
	if !w.SetRoomFlagBit(1002, bits.TrailingZeros64(game.RoomPrivate)) {
		t.Fatal("setup: room 1002 could not be flagged private")
	}
	s.player.SetRoom(1002)
	_, terminal := detailLook(t, s)
	if !strings.Contains(terminal, "Room B") {
		t.Fatalf("private room control: the player's look lacks the room: %q", terminal)
	}
	assertNoMUDcastFrame(t, hub, 300*time.Millisecond)
	s.player.SetRoom(1001)
	expectStreamed("outside the private room")
}
