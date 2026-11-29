package game

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/parser"
)

// C writes a room's name, an extra description and an exit's description with
// send_to_char, which writes the stored string as it is (src/comm.c:2335-2339).
// The port framed each one as an act() line, and a framed line is other bytes
// wherever the string begins in lowercase, ends in blank lines, or leaves its
// last line open. worldText frames only where the framed line is C's bytes.
//
// The parser stores a line break as LF and fread_string as CRLF
// (src/db.c:2705-2717); the line carrying the tilde gets none (:2705-2710).
// Each want below is C's write, in that stored form.

func newWorldTextWorld(t *testing.T, world *parser.World) (*World, *Player) {
	t.Helper()
	w, err := NewWorld(world)
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(w.StopAITicker)
	ch := NewPlayer(1, "Viewer", 1001)
	ch.SetAutoExit(false)
	if err := w.AddPlayer(ch); err != nil {
		t.Fatalf("AddPlayer: %v", err)
	}
	return w, ch
}

// checkWorldText renders one look result and compares its writes with C's:
// want is every write in delivery order, and wantLiteral the part that must
// reach the descriptor untouched. A framed write is a line act() has ended;
// a literal one is the bytes themselves, which is where a send_to_char buffer
// that act() could not reproduce must arrive.
func checkWorldText(t *testing.T, w *World, result ObservationResult, want, wantLiteral string) {
	t.Helper()
	var all, literal strings.Builder
	w.MessageSink = func(_ string, msg []byte) { all.Write(msg) }
	w.LiteralMessageSink = func(_ string, msg []byte) {
		all.Write(msg)
		literal.Write(msg)
	}
	w.RenderObservationMessages(result)
	if got := all.String(); got != want {
		t.Errorf("look writes = %q, want C's writes %q", got, want)
	}
	if got := literal.String(); got != wantLiteral {
		t.Errorf("literal writes = %q, want C's untouched bytes %q", got, wantLiteral)
	}
}

// look_at_room sends a room's name with send_to_char, then the colour reset
// and "\r\n" (src/act.informative.c:805-811). Framed, act()'s cap()
// capitalized a name that begins in lowercase; the shipped world has one,
// 8111 in lib/world/wld/80.wld. With colour on, the three list brackets are
// literal writes too (src/act.informative.c:823-836).
func TestRoomLookNameIsWrittenAsCSendsIt(t *testing.T) {
	const brackets = "\x1b[32m\x1b[33m\x1b[0m"
	lowercase := parser.Room{VNum: 1001, Name: "stable room, do not delete"}
	cases := []struct {
		name        string
		room        parser.Room
		colour      bool
		roomFlags   bool
		want        string
		wantLiteral string
	}{
		{
			name:        "name begins in lowercase",
			room:        lowercase,
			want:        "stable room, do not delete\r\n",
			wantLiteral: "stable room, do not delete\r\n",
		},
		{
			// CCCYN and CCNRM expand around the name, so cap() sees the
			// escape first and changes nothing.
			name:        "name begins in lowercase, colour on",
			room:        lowercase,
			colour:      true,
			want:        "\x1b[36mstable room, do not delete\x1b[0m\r\n" + brackets,
			wantLiteral: brackets,
		},
		{
			name: "name begins in uppercase",
			room: parser.Room{VNum: 1001, Name: "Temple of Midgaard"},
			want: "Temple of Midgaard\r\n",
		},
		{
			name:      "room flags replace the name",
			room:      lowercase,
			roomFlags: true,
			want:      "[ 1001] stable room, do not delete [ NOBITS ] [ Inside ]\r\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, ch := newWorldTextWorld(t, &parser.World{Rooms: []parser.Room{tc.room}})
			if tc.colour {
				ch.SetPlrFlag(PrfColor1, true)
				ch.SetPlrFlag(PrfColor2, true)
			}
			if tc.roomFlags {
				ch.SetPlrFlag(PrfRoomFlags, true)
			}
			checkWorldText(t, w, w.DoLookRoomAt(ch, 1001, true), tc.want, tc.wantLiteral)
		})
	}
}

// look_at_target sends a room's extra description with send_to_char and
// returns (src/act.informative.c:1033-1037).
func TestRoomExtraDescriptionIsWrittenAsCSendsIt(t *testing.T) {
	cases := []struct {
		name   string
		desc   string
		framed bool // the framed line is C's bytes as well
		want   string
	}{
		{
			name: "trailing blank line",
			desc: "The sign says:\nWelcome.\n\n",
			want: "The sign says:\r\nWelcome.\r\n\r\n",
		},
		{
			// The painting in 20073 (lib/world/wld/200.wld:1929-1932).
			name: "two trailing blank lines",
			desc: "and find yourself...\n\n\n",
			want: "and find yourself...\r\n\r\n\r\n",
		},
		{
			name: "last line carries the tilde",
			desc: "The sign is blank.",
			want: "The sign is blank.",
		},
		{
			name: "first letter lowercase",
			desc: "a small sign stands here.\n",
			want: "a small sign stands here.\r\n",
		},
		{
			name:   "one line ending",
			desc:   "The sign says:\nWelcome.\n",
			framed: true,
			want:   "The sign says:\r\nWelcome.\r\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, ch := newWorldTextWorld(t, &parser.World{Rooms: []parser.Room{{
				VNum: 1001, Name: "Square",
				ExtraDescs: []parser.ExtraDesc{{Keywords: "sign", Description: tc.desc}},
			}}})
			wantLiteral := tc.want
			if tc.framed {
				wantLiteral = ""
			}
			checkWorldText(t, w, w.DoLookTarget(ch, "sign"), tc.want, wantLiteral)
		})
	}
}

// look_at_target sends an object's extra description with send_to_char and
// follows it with show_obj_to_char's mode 6: the object's flags and one CRLF,
// or that CRLF alone (src/act.informative.c:1058-1071, :124-178). The flags
// line is a framed act() line; the lone CRLF is a bare write.
func TestObjectExtraDescriptionIsWrittenAsCSendsIt(t *testing.T) {
	cases := []struct {
		name        string
		desc        string
		glow        bool
		framed      bool // the description's framed line is C's bytes as well
		want        string
		wantLiteral string
	}{
		{
			name:        "trailing blank line",
			desc:        "A label.\n\n",
			want:        "A label.\r\n\r\n\r\n",
			wantLiteral: "A label.\r\n\r\n\r\n",
		},
		{
			name:        "trailing blank line before the flags line",
			desc:        "A label.\n\n",
			glow:        true,
			want:        "A label.\r\n\r\n (glowing)\r\n",
			wantLiteral: "A label.\r\n\r\n",
		},
		{
			name:        "first letter lowercase",
			desc:        "a label.\n",
			want:        "a label.\r\n\r\n",
			wantLiteral: "a label.\r\n\r\n",
		},
		{
			// create_money builds a description with no line ending; C's
			// next write continues the line.
			name:        "no line ending",
			desc:        "some coins",
			want:        "some coins\r\n",
			wantLiteral: "some coins\r\n",
		},
		{
			name:        "one line ending",
			desc:        "A label.\n",
			framed:      true,
			want:        "A label.\r\n\r\n",
			wantLiteral: "\r\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			flags := [4]int{}
			if tc.glow {
				flags[0] = 1 << itemExtraGlow
			}
			proto := parser.Obj{
				VNum: 7001, Keywords: "label parchment", ShortDesc: "a label", LongDesc: "A label lies here.",
				ExtraFlags: flags,
				ExtraDescs: []parser.ExtraDesc{{Keywords: "label", Description: tc.desc}},
			}
			w, ch := newWorldTextWorld(t, &parser.World{
				Rooms: []parser.Room{{VNum: 1001, Name: "Square"}},
				Objs:  []parser.Obj{proto},
			})
			w.AddItemToRoom(NewObjectInstance(&proto, 1001), 1001)
			checkWorldText(t, w, w.DoLookTarget(ch, "label"), tc.want, tc.wantLiteral)
		})
	}
}

// look_in_direction sends an exit's description with send_to_char and returns
// (src/act.informative.c:856-860). 418 of the shipped exits end theirs on the
// line that carries the tilde, so C leaves the line open.
func TestExitDescriptionIsWrittenAsCSendsIt(t *testing.T) {
	cases := []struct {
		name   string
		dir    string
		desc   string
		framed bool   // the framed line is C's bytes as well
		want   string // C's writes after "You look <dir>wards."
	}{
		{
			name: "last line carries the tilde",
			dir:  "north",
			desc: "The street continues north.",
			want: "The street continues north.",
		},
		{
			name: "several lines, the last carries the tilde",
			dir:  "north",
			desc: "Line one.\nLine two.",
			want: "Line one.\r\nLine two.",
		},
		{
			// The west door of 2885 (lib/world/wld/27.wld).
			name: "trailing blank line",
			dir:  "west",
			desc: "You look towards Caine's rooms.\n\n",
			want: "You look towards Caine's rooms.\r\n\r\n",
		},
		{
			name: "first letter lowercase",
			dir:  "north",
			desc: "the door is barred.\n",
			want: "the door is barred.\r\n",
		},
		{
			name:   "one line ending",
			dir:    "north",
			desc:   "It leads away.\n",
			framed: true,
			want:   "It leads away.\r\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, ch := newWorldTextWorld(t, &parser.World{Rooms: []parser.Room{
				{VNum: 1001, Name: "Square", Exits: map[string]parser.Exit{
					tc.dir: {Direction: tc.dir, ToRoom: 1002, Description: tc.desc},
				}},
				{VNum: 1002, Name: "Beyond"},
			}})
			preface := "You look " + tc.dir + "wards.\r\n"
			wantLiteral := tc.want
			if tc.framed {
				wantLiteral = ""
			}
			checkWorldText(t, w, w.DoLookDirection(ch, directionIndex(tc.dir)), preface+tc.want, wantLiteral)
		})
	}
}

// look_at_char sends a mobile's detailed description with send_to_char
// (src/act.informative.c:394-395) and follows it with diag_char_to_char's one
// line (src/act.informative.c:354-384). 55 shipped descriptions end in a blank
// line. They take the raw path, not literal(), so nothing trimmed them; this
// guards that the class's largest member stays as it is.
func TestLookAtMobileKeepsDescriptionTrailingBlankLines(t *testing.T) {
	w, ch := newWorldTextWorld(t, &parser.World{
		Rooms: []parser.Room{{VNum: 1001, Name: "Pond"}},
		Mobs: []parser.Mob{{
			VNum: 9001, Keywords: "frog", ShortDesc: "a frog", LongDesc: "A frog sits here.\n",
			DetailedDesc: "He is tall.\n\n",
		}},
	})
	mob, err := w.SpawnMob(9001, 1001)
	if err != nil {
		t.Fatalf("SpawnMob: %v", err)
	}
	condition := cap("a frog " + diagCondition(mob.GetHP(), mob.GetMaxHP()))
	// The raw write hands the sink the parser's LF line breaks; the session's
	// text frame turns each into CRLF (NormalizeCRLF, pkg/session/terminal.go)
	// and, unlike literal(), trims nothing.
	checkWorldText(t, w, w.DoLookTarget(ch, "frog"), "He is tall.\n\n"+condition+"\r\n", "")
}

// look_in_direction sends a keyworded exit's state with one send_to_char
// (src/act.informative.c:861-881): "The <name> is closed.\n\r" for a closed
// exit and "The <name> is open.\n\r" for a door that is not closed, <name>
// being the keyword's first word (fname). An exit
// with a keyword and no door gets nothing: C asks for EX_ISDOOR before the
// open line (:872). The port framed both lines, which ended them "\r\n", and
// printed the open line for any exit with a keyword that was not closed.
func TestLookDirectionDoorLinesAreSentAsCSendsThem(t *testing.T) {
	cases := []struct {
		name     string
		exitInfo int
		want     string // C's write after "You look northwards.\r\n"
	}{
		{
			name:     "closed door",
			exitInfo: parser.ExitIsDoor | parser.ExitClosed | parser.ExitLocked,
			want:     "The oak is closed.\n\r",
		},
		{
			name:     "open door",
			exitInfo: parser.ExitIsDoor,
			want:     "The oak is open.\n\r",
		},
		{
			// 2920's north exit (lib/world/wld/27.wld:4654-4657).
			name:     "keyword and no door",
			exitInfo: 0,
			want:     "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, ch := newWorldTextWorld(t, &parser.World{Rooms: []parser.Room{{
				VNum: 1001, Name: "Julian's Room",
				// The exit leads nowhere, so no destination look follows.
				Exits: map[string]parser.Exit{
					"north": {Direction: "north", Keywords: "oak door", DoorState: 1, ExitInfo: tc.exitInfo},
				},
			}}})
			checkWorldText(t, w, w.DoLookDirection(ch, directionIndex("north")), "You look northwards.\r\n"+tc.want, tc.want)
		})
	}
}

// list_one_char writes a mobile that stands at its default position with one
// send_to_char of its long description (src/act.informative.c:511-526): no
// capital, and the line breaks as the string is stored. The act() line after
// it starts a line of its own (src/act.informative.c:528-543).
func TestRoomLookMobileLongDescriptionIsWrittenAsCSendsIt(t *testing.T) {
	cases := []struct {
		name        string
		long        string
		sanctuary   bool
		framed      bool // the framed line is C's bytes as well
		want        string
		wantLiteral string
	}{
		{
			name:        "first letter lowercase",
			long:        "a cloven footed goat-like demon wanders around here.\n",
			want:        "a cloven footed goat-like demon wanders around here.\r\n",
			wantLiteral: "a cloven footed goat-like demon wanders around here.\r\n",
		},
		{
			name:        "trailing blank line",
			long:        "A frog sits here.\n\n",
			want:        "A frog sits here.\r\n\r\n",
			wantLiteral: "A frog sits here.\r\n\r\n",
		},
		{
			// C's next write continues the description's last line.
			name:        "last line carries the tilde, then an act() line",
			long:        "A frog sits here.",
			sanctuary:   true,
			want:        "A frog sits here....it glows with a bright light!\r\n",
			wantLiteral: "A frog sits here.",
		},
		{
			name:   "one line ending",
			long:   "A frog sits here.\n",
			framed: true,
			want:   "A frog sits here.\r\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, ch := newWorldTextWorld(t, &parser.World{
				Rooms: []parser.Room{{VNum: 1001, Name: "Pond"}},
				Mobs: []parser.Mob{{
					VNum: 9001, Keywords: "frog", ShortDesc: "a frog", LongDesc: tc.long,
					Position: posStanding, DefaultPos: posStanding,
				}},
			})
			mob, err := w.SpawnMob(9001, 1001)
			if err != nil {
				t.Fatalf("SpawnMob: %v", err)
			}
			if tc.sanctuary {
				mob.SetAffected(affSanctuary)
			}
			checkWorldText(t, w, w.DoLookRoomAt(ch, 1001, true), "Pond\r\n"+tc.want, tc.wantLiteral)
		})
	}
}

// The shipped mob files, read by the shipped parser. parse_mobile reads the
// long description with fread_string (src/db.c:1299), which keeps each line's
// break until the line that carries the tilde (src/db.c:2705-2717): every
// shipped long description ends with its break before a standalone '~', and
// 19708's and 19712's run to two lines (lib/world/mob/197.mob:110-111,
// :164-165). The parser used to keep one line and no break, folding the second
// line of those two into the detailed description. 9918's begins in lowercase
// (lib/world/mob/99.mob:249).
func TestShippedMobLongDescriptionsReachTheLookAsStored(t *testing.T) {
	var mobs []parser.Mob
	for _, name := range []string{"99.mob", "163.mob", "197.mob"} {
		parsed, err := parser.ParseMobFile(filepath.Join(shippedLibWorld(t), "mob", name))
		if err != nil {
			t.Fatalf("ParseMobFile(%s): %v", name, err)
		}
		mobs = append(mobs, parsed...)
	}
	cases := []struct {
		name     string
		vnum     int
		long     string // as the parser stores it: LF where fread_string has CRLF
		detailed string
		aura     string // the act() lines after it, src/act.informative.c:528-543
		framed   bool   // the framed line is C's bytes as well
	}{
		{
			name:     "ends with its line break",
			vnum:     16303,
			long:     "A grey outfitted guard trainee is here.\n",
			detailed: "Dressed in a simple grey jumpsuit, this trainee looks a little confused as\nto what he's suppose to be doing.\n",
			framed:   true,
		},
		{
			name: "begins in lowercase",
			vnum: 9918,
			long: "a cloven footed goat-like demon wanders around here.\n",
			detailed: "This creature has the head and legs of a goat and the torso and arms of a\n" +
				"human.  It is covered in a coarse fur, growing especially thick at the legs and\n" +
				"shoulders, and it has a tangled beard.  Its legs feature two knees apiece, the\n" +
				"lower set of which bend backward just above its hooves.\n",
		},
		{
			name:     "two lines",
			vnum:     19708,
			long:     "On a small pedestal sits an old book with arcane symbols written in gold\nleaf upon the binding.\n",
			detailed: "The book is quite old, and you wonder what wisdom is contained therein.\n",
			framed:   true,
		},
		{
			// 19712 has AFF_SANCTUARY (lib/world/mob/197.mob:170).
			name: "two lines, then the sanctuary line",
			vnum: 19712,
			long: "Old King Seilon glares at you.  You have invaded his space and trespassed where\nyou should not have.  He looks kind of pissed.\n",
			detailed: "King Seilon is an OLD man, you wonder how he's managed to live this long!  Even\n" +
				"though he's so old, however, he looks tougher than shoe leather.\n",
			aura:   "...he glows with a bright light!\r\n",
			framed: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, ch := newWorldTextWorld(t, &parser.World{
				Rooms: []parser.Room{{VNum: 1001, Name: "Hall"}},
				Mobs:  mobs,
			})
			mob, err := w.SpawnMob(tc.vnum, 1001)
			if err != nil {
				t.Fatalf("SpawnMob(%d): %v", tc.vnum, err)
			}
			if got := mob.Proto().LongDesc; got != tc.long {
				t.Fatalf("parser stored the long description %q, want fread_string's string with LF breaks %q", got, tc.long)
			}
			if got := mob.Proto().DetailedDesc; got != tc.detailed {
				t.Fatalf("parser stored the detailed description %q, want %q", got, tc.detailed)
			}
			want := strings.ReplaceAll(tc.long, "\n", "\r\n") + tc.aura
			wantLiteral := ""
			if !tc.framed {
				wantLiteral = strings.ReplaceAll(tc.long, "\n", "\r\n")
			}
			checkWorldText(t, w, w.DoLookRoomAt(ch, 1001, true), "Hall\r\n"+want, wantLiteral)
		})
	}
}

// A world line that is only a carriage return. fread_string keeps it as CR
// CRLF (src/db.c:2711-2716), one line break on a terminal. The parser dropped
// the CR, because bufio.ScanLines reads "\r\n" as an empty line, so each of
// these printed one CR short. The strings come from the shipped files and each
// want is C's bytes copied from them; 32 loaded strings hold such a line.
func TestShippedCarriageReturnLinesReachTheLookAsCSendsThem(t *testing.T) {
	var rooms []parser.Room
	for _, name := range []string{"91.wld", "200.wld", "212.wld"} {
		parsed, err := parser.ParseWldFile(filepath.Join(shippedLibWorld(t), "wld", name))
		if err != nil {
			t.Fatalf("ParseWldFile(%s): %v", name, err)
		}
		rooms = append(rooms, parsed...)
	}
	var mobs []parser.Mob
	for _, name := range []string{"144.mob", "200.mob"} {
		parsed, err := parser.ParseMobFile(filepath.Join(shippedLibWorld(t), "mob", name))
		if err != nil {
			t.Fatalf("ParseMobFile(%s): %v", name, err)
		}
		mobs = append(mobs, parsed...)
	}
	// 20029 is a DARK room (lib/world/wld/200.wld:663).
	const labyrinth = "\r\r\nLabyrinth Passageway\r\nYou are in a small, twisty passage in a strange, magical maze.  Four\r\n" +
		"passages intersect here and you may go north, south, east or west.\r\n"
	const sign = "\r\r\nThe sign says:\r\n\r\nWelcome to Twice Sold Tales!\r\n\r\n" +
		"We buy and sell books, scrolls, and the like.\r\n\r\nUse the LIST, VALUE, BUY and SELL commands to shop.\r\n"
	const thrall = "\r\r\nThe Thrall looks much like an Orc; he has a pig-like nose and cloven feet.\r\n" +
		"But he is much larger than a normal orc and is covered by some strange kind\r\n" +
		"of scales, almost like a fish.  Tufts of fur protrude from the scaled skin\r\n" +
		"and grow thick on his back, head and chest.  His eyes are bloodshot and\r\n" +
		"yellow in color.  He has two, large, sharp teeth and massive claws on his\r\n" +
		"fingers.\r\n\r\nThis particular Thrall, like most, you assume, smells revolting.\r\n"
	cases := []struct {
		name        string
		vnum        int
		look        func(w *World, ch *Player) ObservationResult
		want        string // every write of the look
		wantLiteral string // what must reach the descriptor untouched
	}{
		{
			// 200.wld:657-661. The room's name is a framed line.
			name:        "room description",
			vnum:        20029,
			look:        func(w *World, ch *Player) ObservationResult { return w.DoLookRoomAt(ch, 20029, true) },
			want:        "The world spins for a moment, then the feeling passes.\r\n" + labyrinth,
			wantLiteral: labyrinth,
		},
		{
			// 212.wld:373-383
			name:        "room extra description",
			vnum:        21218,
			look:        func(w *World, ch *Player) ObservationResult { return w.DoLookTarget(ch, "sign") },
			want:        sign,
			wantLiteral: sign,
		},
		{
			// 91.wld:4894-4898, the east exit
			name:        "exit description",
			vnum:        9338,
			look:        func(w *World, ch *Player) ObservationResult { return w.DoLookDirection(ch, directionIndex("east")) },
			want:        "You look eastwards.\r\n\r\r\n",
			wantLiteral: "\r\r\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, ch := newWorldTextWorld(t, &parser.World{Rooms: rooms})
			ch.SetRoom(tc.vnum)
			ch.SetAffect(affInfravision, true)
			checkWorldText(t, w, tc.look(w, ch), tc.want, tc.wantLiteral)
		})
	}

	t.Run("mobile long description", func(t *testing.T) {
		// 144.mob:207: the shadow fiend's whole long description is that line.
		// It is hidden (AFF_HIDE, 144.mob:212), so only holy light lists it.
		w, ch := newWorldTextWorld(t, &parser.World{
			Rooms: []parser.Room{{VNum: 1001, Name: "Hall"}},
			Mobs:  mobs,
		})
		if _, err := w.SpawnMob(14413, 1001); err != nil {
			t.Fatalf("SpawnMob: %v", err)
		}
		ch.SetHolyLight(true)
		checkWorldText(t, w, w.DoLookRoomAt(ch, 1001, true), "Hall\r\n\r\r\n", "\r\r\n")
	})

	t.Run("mobile detailed description", func(t *testing.T) {
		// 200.mob:463-471. The frame of the raw path would turn the CR into a
		// second line break, so the description goes to the descriptor untouched.
		w, ch := newWorldTextWorld(t, &parser.World{
			Rooms: []parser.Room{{VNum: 1001, Name: "Hall"}},
			Mobs:  mobs,
		})
		thrallMob, err := w.SpawnMob(20028, 1001)
		if err != nil {
			t.Fatalf("SpawnMob: %v", err)
		}
		condition := cap("an Ugly Thrall " + diagCondition(thrallMob.GetHP(), thrallMob.GetMaxHP()))
		checkWorldText(t, w, w.DoLookTarget(ch, "thrall"), thrall+condition+"\r\n", thrall)
	})
}

// do_switch moves the wizard's descriptor to the mobile body
// (src/act.wizard.c:1198-1199), so a send_to_char to that body is a write to
// the wizard's connection, the same bytes it would be to the wizard. The port
// framed them for a mobile: do_description's space became a line of its own,
// and a lowercase room name was capitalized. A mobile has no colour
// preferences, so the list brackets are empty writes here.
func TestSwitchedMobileLookWritesThroughTheLiteralSink(t *testing.T) {
	w, err := NewWorld(&parser.World{
		Rooms: []parser.Room{
			{
				VNum: 1001, Name: "stable room, do not delete", Description: "A stable.\n",
				ExtraDescs: []parser.ExtraDesc{{Keywords: "straw", Description: "Straw."}},
			},
			{VNum: 1002, Name: "Yard"},
		},
		Mobs: []parser.Mob{{VNum: 9001, Keywords: "pony", ShortDesc: "a pony", LongDesc: "a pony stands here.\n"}},
	})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(w.StopAITicker)
	pony, err := w.SpawnMob(9001, 1001)
	if err != nil {
		t.Fatalf("SpawnMob: %v", err)
	}

	var framed, literal strings.Builder
	w.MobileMessageSink = func(_ *MobInstance, msg []byte) { framed.Write(msg) }
	w.MobileLiteralSink = func(_ *MobInstance, msg []byte) { literal.Write(msg) }
	w.MobileDescriptorOwner = func(*MobInstance) *Player { return NewPlayer(2, "Wizard", 1002) }

	// look_at_room writes the name, then do_description's sprintf("%s ",
	// description) (src/act.informative.c:2784), whose space starts
	// whatever is written next.
	w.RenderObservationMessages(w.DoLookRoom(pony, true))
	const wantName, wantDescription = "stable room, do not delete\r\n", "A stable.\r\n"
	if got := literal.String(); got != wantName+" " {
		t.Errorf("switched mobile's literal writes = %q, want C's name write and do_description's space %q", got, wantName+" ")
	}
	if got := framed.String(); got != wantDescription {
		t.Errorf("switched mobile's framed writes = %q, want only the description line %q", got, wantDescription)
	}
}

// shippedLibWorld is the repository's lib/world, as the shipped servers
// load it. The parser refuses paths that contain "..".
func shippedLibWorld(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../lib/world")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// The shipped world files, read by the shipped parser. fread_string keeps an
// empty last line as a CRLF (src/db.c:2705-2717) and so does readTildeString:
// nine shipped room descriptions end in one, which a note in #3116 doubted.
func TestShippedWorldTextReachesTheLookAsStored(t *testing.T) {
	libWorld := shippedLibWorld(t)
	var rooms []parser.Room
	for _, name := range []string{"27.wld", "80.wld", "200.wld"} {
		parsed, err := parser.ParseWldFile(filepath.Join(libWorld, "wld", name))
		if err != nil {
			t.Fatalf("ParseWldFile(%s): %v", name, err)
		}
		rooms = append(rooms, parsed...)
	}
	w, ch := newWorldTextWorld(t, &parser.World{Rooms: rooms})
	byVNum := make(map[int]parser.Room, len(rooms))
	for _, room := range rooms {
		byVNum[room.VNum] = room
	}

	t.Run("2854 description keeps its empty last line", func(t *testing.T) {
		// This held before worldText: writeRoomDescription already wrote such
		// a buffer verbatim. It answers #3116's note; it is not a fix.
		const stored = "  This is a small balcony over the Great Hall where the musicians sit\nand play.\n\n"
		if got := byVNum[2854].Description; got != stored {
			t.Fatalf("parser stored %q, want fread_string's string with LF breaks %q", got, stored)
		}
		description := strings.ReplaceAll(stored, "\n", "\r\n")
		checkWorldText(t, w, w.DoLookRoomAt(ch, 2854, true), "Musicians' Loft\r\n"+description, description)
	})
	t.Run("8111 name", func(t *testing.T) {
		const want = "stable room, do not delete\r\nstable room\r\n"
		checkWorldText(t, w, w.DoLookRoomAt(ch, 8111, true), want, want)
	})
	t.Run("20073 painting", func(t *testing.T) {
		ch.SetRoom(20073)
		want := "The painting is very very large and seems to depict some sort of strange\r\n" +
			"garden hedge maze.  As you look at it you swear it is moving!  You begin\r\n" +
			"to lose track of time as your eyes search out every last detail of the\r\n" +
			"artist's masterpiece.  Soon you realize that the air has begun to smell\r\n" +
			"like flowers and the room has grown a great deal brighter.  The world\r\n" +
			"spins and you feel like you are high.  Abruptly, you snap to your senses\r\n" +
			"and find yourself...\r\n\r\n\r\n"
		checkWorldText(t, w, w.DoLookTarget(ch, "painting"), want, want)
	})
	t.Run("2885 west door", func(t *testing.T) {
		ch.SetRoom(2885)
		const want = "You look westwards.\r\nYou look towards Caine's rooms.\r\n\r\n"
		checkWorldText(t, w, w.DoLookDirection(ch, directionIndex("west")), want, "You look towards Caine's rooms.\r\n\r\n")
	})
}
