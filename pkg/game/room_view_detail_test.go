package game

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/parser"
)

// Details look_at_room shows that the typed view records for a
// viewer-resolved projection: do_auto_exits' list (RoomView.AutoExits) and
// the sanctuary line after a listed mobile (RoomView.MobAuras). Each is
// recorded where the game prints it, for the viewer the game printed it for,
// so these tests hold the view to the player's own bytes: a detail the
// player was not shown is not in the view, and one the player was shown is.
// Every fixture is invented.

// roomLookWrites renders result and returns everything it wrote, framed
// act() lines and C's literal writes alike, in delivery order.
func roomLookWrites(w *World, result ObservationResult) string {
	var all strings.Builder
	w.MessageSink = func(_ string, msg []byte) { all.Write(msg) }
	w.LiteralMessageSink = func(_ string, msg []byte) { all.Write(msg) }
	w.RenderObservationMessages(result)
	return all.String()
}

// autoExitDirections is a view's exit list as the directions it names.
func autoExitDirections(list *AutoExitsView) string {
	directions := make([]string, len(list.Exits))
	for i, exit := range list.Exits {
		directions[i] = exit.Direction
	}
	return strings.Join(directions, " ")
}

// autoExitsDetailWorld has one exit of each kind do_auto_exits decides on,
// in a map whose iteration order is none of them, and a room with nothing
// to list.
func autoExitsDetailWorld() *parser.World {
	return &parser.World{Rooms: []parser.Room{
		{
			VNum: 1001, Name: "Landing",
			Exits: map[string]parser.Exit{
				"down": {Direction: "down", ToRoom: 1002},
				// A door that stands open is listed like any exit.
				"west": {Direction: "west", ToRoom: 1002, Keywords: "gate", ExitInfo: parser.ExitIsDoor},
				// An exit to nowhere is never listed: NOWHERE itself, and less.
				"up":    {Direction: "up", ToRoom: 0},
				"south": {Direction: "south", ToRoom: -1},
				// A closed door: listed for an immortal viewer only.
				"east":  {Direction: "east", ToRoom: 1002, Keywords: "secret hatch", ExitInfo: parser.ExitIsDoor | parser.ExitClosed | parser.ExitLocked},
				"north": {Direction: "north", ToRoom: 1002},
			},
		},
		{VNum: 1002, Name: "Yard"},
		{VNum: 1003, Name: "Cell", Exits: map[string]parser.Exit{
			"up": {Direction: "up", ToRoom: 1002, ExitInfo: parser.ExitIsDoor | parser.ExitClosed},
		}},
	}}
}

// The view's exit list is the line the player reads: written only when the
// viewer's autoexit preference is on, in C's dirs[] order whatever the
// room's map order, closed exits for an immortal only. The view's raw Exits
// is not that list, and stays what it was.
func TestRoomViewAutoExitsFollowThePreferenceAndTheGameLine(t *testing.T) {
	w, ch := newWorldTextWorld(t, autoExitsDetailWorld()) // autoexit off
	if ch.GetAutoExit() {
		t.Fatal("setup: newWorldTextWorld leaves autoexit off")
	}

	// Preference off: the player reads no exit line and the view has none,
	// while the view's raw Exits still lists every exit with a destination,
	// the closed one included.
	result := w.DoLookRoomAt(ch, 1001, true)
	if result.Room == nil || result.Room.AutoExits != nil {
		t.Fatalf("autoexit off: view has an exit list: %+v", result.Room)
	}
	if got, want := strings.Join(result.Room.Exits, " "), "north east west down"; got != want {
		t.Fatalf("autoexit off: raw Exits = %q, want %q (the test's control)", got, want)
	}
	if got := roomLookWrites(w, result); got != "Landing\r\n" {
		t.Fatalf("autoexit off: look = %q, want no exit line", got)
	}

	// Preference on, a mortal: directions only, the closed door left out.
	ch.SetAutoExit(true)
	result = w.DoLookRoomAt(ch, 1001, true)
	wantList := &AutoExitsView{Exits: []ExitView{{Direction: "north"}, {Direction: "west"}, {Direction: "down"}}}
	if result.Room == nil || !reflect.DeepEqual(result.Room.AutoExits, wantList) {
		t.Fatalf("mortal: view exits = %+v, want %+v", result.Room, wantList)
	}
	if got, want := roomLookWrites(w, result), "Landing\r\n[ Exits: north west down ]\r\n"; got != want {
		t.Fatalf("mortal: look = %q, want %q", got, want)
	}

	// Nothing to list is a line too: C's "None! ", and an empty list, not
	// no list.
	result = w.DoLookRoomAt(ch, 1003, true)
	if result.Room == nil || result.Room.AutoExits == nil || len(result.Room.AutoExits.Exits) != 0 {
		t.Fatalf("empty list: view exits = %+v, want an empty list", result.Room)
	}
	if got, want := roomLookWrites(w, result), "Cell\r\n[ Exits: None! ]\r\n"; got != want {
		t.Fatalf("empty list: look = %q, want %q", got, want)
	}

	// An immortal is shown the closed door, in parentheses, in its place.
	ch.SetLevel(LVL_IMMORT)
	result = w.DoLookRoomAt(ch, 1001, true)
	wantList = &AutoExitsView{Exits: []ExitView{
		{Direction: "north"}, {Direction: "east", Closed: true}, {Direction: "west"}, {Direction: "down"},
	}}
	if result.Room == nil || !reflect.DeepEqual(result.Room.AutoExits, wantList) {
		t.Fatalf("immortal: view exits = %+v, want %+v", result.Room, wantList)
	}
	if got, want := roomLookWrites(w, result), "Landing\r\n[ Exits: north (east) west down ]\r\n"; got != want {
		t.Fatalf("immortal: look = %q, want %q", got, want)
	}
	// The list names directions: the door's keyword and every destination
	// stayed out of it, as they stay out of the player's line.
	listed := autoExitDirections(result.Room.AutoExits)
	for _, secret := range []string{"hatch", "secret", "Yard", "1002"} {
		if strings.Contains(listed, secret) {
			t.Fatalf("view exit list carries %q: %q", secret, listed)
		}
	}
}

// A look that shows nothing builds no view, so there is no exit list to
// restate: a dark room, and a blind viewer.
func TestRoomViewAutoExitsAbsentWhenNothingIsShown(t *testing.T) {
	lit, dark := []string{"0", "0", "0", "0"}, []string{"1", "0", "0", "0"} // word zero: bit 0 is ROOM_DARK
	w, ch := newWorldTextWorld(t, &parser.World{Rooms: []parser.Room{
		{VNum: 1001, Name: "Landing", Flags: lit, Exits: map[string]parser.Exit{"north": {Direction: "north", ToRoom: 1002}}},
		{VNum: 1002, Name: "Cellar", Flags: dark, Exits: map[string]parser.Exit{"south": {Direction: "south", ToRoom: 1001}}},
	}})
	ch.SetAutoExit(true)

	// The control: the lit room's look carries its list.
	if result := w.DoLookRoomAt(ch, 1001, true); result.Room == nil || result.Room.AutoExits == nil {
		t.Fatalf("control: the lit view lacks its exit list: %+v", result.Room)
	}
	if got := roomLookWrites(w, w.DoLookRoomAt(ch, 1001, true)); !strings.Contains(got, "[ Exits: north ]\r\n") {
		t.Fatalf("control: the lit look lacks its exit line: %q", got)
	}

	// The dark room: the player is told it is dark, and no line is written.
	result := w.DoLookRoomAt(ch, 1002, true)
	if result.Room != nil {
		t.Fatalf("dark room: a look with no view built one: %+v", result.Room)
	}
	if got := roomLookWrites(w, result); !strings.HasPrefix(got, "Darkness\r\n") || strings.Contains(got, "Exits") {
		t.Fatalf("dark room: look = %q, want darkness and no exit line", got)
	}

	// Blind: the same, in the lit room (observeRoom's own blindness line).
	ch.SetAffect(affBlind, true)
	result = w.DoLookRoomAt(ch, 1001, true)
	if result.Room != nil {
		t.Fatalf("blind: a look with no view built one: %+v", result.Room)
	}
	if got := roomLookWrites(w, result); !strings.Contains(got, "You see nothing but infinite darkness") || strings.Contains(got, "Exits") {
		t.Fatalf("blind: look = %q, want the darkness line and no exit line", got)
	}
}

// The sanctuary line the view records is the one the player was sent, after
// the mobile it belongs to and nowhere else: for a mobile on either
// list_one_char branch, in both of its wordings. Every other affect line
// the player reads — another mobile's blindness, a glowing sphere, flames,
// and any player's sanctuary — reaches the look and not the view.
func TestRoomViewSanctuaryAuraIsTheLineTheLookSent(t *testing.T) {
	mobs := []parser.Mob{
		{
			VNum: 99001, Keywords: "rat", ShortDesc: "a rat", LongDesc: "a rat scurries here.\n", Sex: 1,
			Position: posStanding, DefaultPos: posStanding, HP: parser.DiceRoll{Plus: 10},
		},
		{
			VNum: 99002, Keywords: "warden", ShortDesc: "a warden", LongDesc: "a warden stands guard here.\n", Sex: 1,
			Position: posStanding, DefaultPos: posStanding, HP: parser.DiceRoll{Plus: 10},
		},
		// Not at its default position: list_one_char's general branch.
		{
			VNum: 99003, Keywords: "priest", ShortDesc: "a priest", LongDesc: "a priest kneels here.\n", Sex: 1,
			Position: posSitting, DefaultPos: posStanding, HP: parser.DiceRoll{Plus: 10},
		},
		{
			VNum: 99004, Keywords: "imp", ShortDesc: "an imp", LongDesc: "an imp leers at you.\n", Sex: 0, Alignment: -500,
			Position: posStanding, DefaultPos: posStanding, HP: parser.DiceRoll{Plus: 10},
		},
		{
			VNum: 99005, Keywords: "bat", ShortDesc: "a bat", LongDesc: "a bat hangs here.\n", Sex: 0,
			Position: posStanding, DefaultPos: posStanding, HP: parser.DiceRoll{Plus: 10},
		},
	}
	w, ch := newWorldTextWorld(t, &parser.World{
		Rooms: []parser.Room{{VNum: 1001, Name: "Nave"}},
		Mobs:  mobs,
	})
	var spawned []*MobInstance
	for _, vnum := range []int{99001, 99002, 99003, 99004, 99005} {
		mob, err := w.SpawnMob(vnum, 1001)
		if err != nil {
			t.Fatalf("SpawnMob(%d): %v", vnum, err)
		}
		spawned = append(spawned, mob)
	}
	rat, warden, priest, imp, bat := spawned[0], spawned[1], spawned[2], spawned[3], spawned[4]
	_ = rat // listed without an aura: the control between the mobiles that have one
	warden.SetAffected(affSanctuary)
	warden.SetAffected(affInvuln)
	warden.SetAffected(affFlaming)
	priest.SetAffected(affSanctuary)
	imp.SetAffected(affSanctuary)
	bat.SetAffected(affSanctuary)
	bat.SetAffected(affBlind)

	// A player under sanctuary: listed, and the look sends the line after
	// the player's own; the view records none of it.
	alice := NewPlayer(2, "Alice", 1001)
	alice.SetPosition(posStanding)
	alice.SetAffect(affSanctuary, true)
	// Female, so her line ("...she glows...") is not the text of any
	// mobile's: the withheld check below cannot pass by coincidence.
	alice.SetSex(SexFemale)
	if err := w.AddPlayer(alice); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}

	result := w.DoLookRoomAt(ch, 1001, true)
	view := result.Room
	if view == nil {
		t.Fatal("the look built no view")
	}
	// The look lists players first and then mobiles, newest arrival first.
	wantMobs := []string{"a bat hangs here.", "an imp leers at you.", "A priest is sitting here.", "a warden stands guard here.", "a rat scurries here."}
	if !reflect.DeepEqual(view.Mobs, wantMobs) {
		t.Fatalf("view mobiles = %q, want %q", view.Mobs, wantMobs)
	}
	// The view's player list holds names only, as it did before.
	if !reflect.DeepEqual(view.Players, []string{"Alice"}) {
		t.Fatalf("view players = %q, want [Alice]", view.Players)
	}

	wantAuras := []MobAuraView{
		{Mob: 0, Kind: MobAuraSanctuary, Text: "...it glows with a bright light!"},     // the bat
		{Mob: 1, Kind: MobAuraSanctuary, Text: "...it is surrounded by a black aura!"}, // the evil imp
		{Mob: 2, Kind: MobAuraSanctuary, Text: "...he glows with a bright light!"},     // the priest, general branch
		{Mob: 3, Kind: MobAuraSanctuary, Text: "...he glows with a bright light!"},     // the warden
	}
	if !reflect.DeepEqual(view.MobAuras, wantAuras) {
		t.Fatalf("view auras = %+v\nwant %+v", view.MobAuras, wantAuras)
	}
	// Every entry names the mobile its line follows, by index.
	for i, text := range view.Mobs {
		follows := ""
		for _, aura := range view.MobAuras {
			if aura.Mob == i {
				follows = aura.Text
			}
		}
		if want := map[string]string{
			"a bat hangs here.":           "...it glows with a bright light!",
			"an imp leers at you.":        "...it is surrounded by a black aura!",
			"A priest is sitting here.":   "...he glows with a bright light!",
			"a warden stands guard here.": "...he glows with a bright light!",
		}[text]; follows != want {
			t.Fatalf("mobile %q is followed in the view by %q, want %q", text, follows, want)
		}
	}

	// The player's look, every line: the recorded ones where the view says,
	// and the withheld ones only here.
	aliceLine := "..." + hssh(alice) + " glows with a bright light!"
	// list_one_char writes "%s %s" of the name and the title, so a player
	// without a title gets two spaces (src/act.informative.c:549).
	alicePresence := "Alice " + strings.TrimSpace(alice.GetTitle()) + " is standing here."
	want := "Nave\r\n" +
		alicePresence + "\r\n" + aliceLine + "\r\n" +
		"a bat hangs here.\r\n...it glows with a bright light!\r\n...it is groping around blindly!\r\n" +
		"an imp leers at you.\r\n...it is surrounded by a black aura!\r\n" +
		"A priest is sitting here.\r\n...he glows with a bright light!\r\n" +
		"a warden stands guard here.\r\n...he glows with a bright light!\r\n...he is surrounded by a glowing sphere!\r\n...he is engulfed in flames!\r\n" +
		"a rat scurries here.\r\n"
	looked := roomLookWrites(w, result)
	if looked != want {
		t.Fatalf("look =\n%q\nwant\n%q", looked, want)
	}

	// Reach control for the withheld lines: the player was sent each, so
	// leaving it out of the view is a decision and not a gap in the fixture.
	inView := func(text string) bool {
		for _, aura := range view.MobAuras {
			if aura.Text == text {
				return true
			}
		}
		return false
	}
	for _, line := range []string{
		"...it is groping around blindly!", "...he is surrounded by a glowing sphere!",
		"...he is engulfed in flames!", aliceLine,
	} {
		if !strings.Contains(looked, line+"\r\n") {
			t.Fatalf("fixture: the look does not send %q", line)
		}
		if inView(line) {
			t.Fatalf("view records %q, which is not a mobile's sanctuary line", line)
		}
	}
}

// A hidden mobile under sanctuary is not listed for a viewer who cannot see
// it, so the view holds no line of it; under sense life the player gets the
// hint and the view still holds nothing.
func TestRoomViewSanctuaryAuraNeedsAMobileTheViewerSees(t *testing.T) {
	w, ch := newWorldTextWorld(t, &parser.World{
		Rooms: []parser.Room{{VNum: 1001, Name: "Alcove"}},
		Mobs: []parser.Mob{{
			VNum: 99007, Keywords: "wretch", ShortDesc: "a wretch", LongDesc: "a wretch cowers here.\n", Sex: 0,
			Position: posStanding, DefaultPos: posStanding, HP: parser.DiceRoll{Plus: 10},
		}},
	})
	mob, err := w.SpawnMob(99007, 1001)
	if err != nil {
		t.Fatal(err)
	}
	mob.SetAffected(affSanctuary)
	mob.SetAffected(affHide)

	result := w.DoLookRoomAt(ch, 1001, true)
	if len(result.Room.MobAuras) != 0 || len(result.Room.Mobs) != 0 {
		t.Fatalf("a hidden mobile reached the view: %+v", result.Room)
	}
	if got := roomLookWrites(w, result); got != "Alcove\r\n" {
		t.Fatalf("look = %q, want nothing of the hidden mobile", got)
	}

	ch.SetAffect(affSenseLife, true)
	result = w.DoLookRoomAt(ch, 1001, true)
	if len(result.Room.MobAuras) != 0 || len(result.Room.Mobs) != 0 {
		t.Fatalf("sense life put the hidden mobile in the view: %+v", result.Room)
	}
	if got, want := roomLookWrites(w, result), "Alcove\r\nYou sense a hidden presence in the room.\r\n"; got != want {
		t.Fatalf("look = %q, want %q", got, want)
	}

	// The control: seen, the mobile is listed and its sanctuary line is
	// recorded after it.
	mob.RemoveAffected(affHide)
	result = w.DoLookRoomAt(ch, 1001, true)
	want := []MobAuraView{{Mob: 0, Kind: MobAuraSanctuary, Text: "...it glows with a bright light!"}}
	if !reflect.DeepEqual(result.Room.MobAuras, want) {
		t.Fatalf("view auras = %+v, want %+v", result.Room.MobAuras, want)
	}
	if got, want := roomLookWrites(w, result), "Alcove\r\na wretch cowers here.\r\n...it glows with a bright light!\r\n"; got != want {
		t.Fatalf("look = %q, want %q", got, want)
	}
}

// sgrSequence is a colour code, for reading the player's string as a
// terminal shows it.
var sgrSequence = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// ObjectGlowAnnotations is the glow part of the string show_obj_to_char
// gives the player, and only that: every combination of the three glow
// flags and the two detects, with "(invisible)" before the glow and
// "(humming)" after it in the player's string and absent from the
// annotations, at every colour level.
func TestObjectGlowAnnotationsAreTheGlowOfShowObjToChar(t *testing.T) {
	const bless, magic, glow, hum, invis = itemExtraBless, itemExtraMagic, itemExtraGlow, itemExtraHum, itemExtraInvisible
	cases := []struct {
		name                     string
		flags                    []int
		detectAlign, detectMagic bool
		want                     string
	}{
		{name: "no flag", want: ""},
		{name: "glow", flags: []int{glow}, want: " (glowing)"},
		{name: "blessed, no detect alignment", flags: []int{bless}, want: ""},
		{name: "blessed under detect alignment", flags: []int{bless}, detectAlign: true, want: " (blue glow)"},
		{name: "magic, no detect magic", flags: []int{magic}, want: ""},
		{name: "magic under detect magic", flags: []int{magic}, detectMagic: true, want: " (yellow glow)"},
		{name: "detect magic does not reveal a blessing", flags: []int{bless}, detectMagic: true, want: ""},
		{name: "detect alignment does not reveal magic", flags: []int{magic}, detectAlign: true, want: ""},
		{name: "three glows, both detects", flags: []int{glow, magic, bless}, detectAlign: true, detectMagic: true, want: " (blue glow) (yellow glow) (glowing)"},
		{name: "glow needs no detect", flags: []int{glow}, detectAlign: true, detectMagic: true, want: " (glowing)"},
		{name: "humming and invisible are not glow", flags: []int{hum, invis}, detectAlign: true, detectMagic: true, want: ""},
		{name: "every flag", flags: []int{invis, bless, magic, glow, hum}, detectAlign: true, detectMagic: true, want: " (blue glow) (yellow glow) (glowing)"},
	}
	levels := []struct {
		name             string
		colour1, colour2 bool
	}{
		{name: "colour off"},
		{name: "normal", colour2: true},
		{name: "complete", colour1: true, colour2: true},
	}
	_, ch := newWorldTextWorld(t, &parser.World{Rooms: []parser.Room{{VNum: 1001, Name: "Storeroom"}}})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ch.SetAffect(affDetectAlign, tc.detectAlign)
			ch.SetAffect(affDetectMagic, tc.detectMagic)
			mask := 0
			for _, flag := range tc.flags {
				mask |= 1 << uint(flag)
			}
			object := NewObjectInstance(&parser.Obj{VNum: 99010, Keywords: "trinket", ShortDesc: "a trinket", ExtraFlags: [4]int{mask}}, -1)

			if got := ObjectGlowAnnotations(ch, object); got != tc.want {
				t.Fatalf("annotations = %q, want %q", got, tc.want)
			}
			// The player's string is "(invisible)", then the glow, then
			// "(humming)": the annotations are its middle at every colour
			// level, and stay unpainted where the player's is painted.
			before, after := "", ""
			if mask&(1<<uint(invis)) != 0 {
				before = " (invisible)"
			}
			if mask&(1<<uint(hum)) != 0 {
				after = " (humming)"
			}
			for _, level := range levels {
				ch.SetPlrFlag(PrfColor1, level.colour1)
				ch.SetPlrFlag(PrfColor2, level.colour2)
				whole := coloredObjectVisibleFlags(ch, object)
				if plain := sgrSequence.ReplaceAllString(whole, ""); plain != before+tc.want+after {
					t.Fatalf("%s: player's string = %q (%q), want %q", level.name, whole, plain, before+tc.want+after)
				}
				if got := ObjectGlowAnnotations(ch, object); got != tc.want || strings.Contains(got, "\x1b") {
					t.Fatalf("%s: annotations = %q, want %q unpainted", level.name, got, tc.want)
				}
			}
		})
	}

	// Without an object there is nothing to describe; without a viewer only
	// what no detect reveals.
	glowing := NewObjectInstance(&parser.Obj{VNum: 99011, Keywords: "lamp", ShortDesc: "a lamp", ExtraFlags: [4]int{1 << glow}}, -1)
	blessed := NewObjectInstance(&parser.Obj{VNum: 99012, Keywords: "charm", ShortDesc: "a charm", ExtraFlags: [4]int{1 << bless}}, -1)
	if got := ObjectGlowAnnotations(ch, nil); got != "" {
		t.Fatalf("nil object = %q, want empty", got)
	}
	if got, want := ObjectGlowAnnotations(nil, glowing), " (glowing)"; got != want {
		t.Fatalf("nil viewer, glowing object = %q, want %q", got, want)
	}
	if got := ObjectGlowAnnotations(nil, blessed); got != "" {
		t.Fatalf("nil viewer, blessed object = %q, want empty: no viewer, no detect", got)
	}
}
