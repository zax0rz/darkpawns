package session

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// A mobile's long description ends with its own line break however it was
// written: fread_string keeps it (src/db.c:1299, :2711-2716), and so do the
// string editor (src/modify.c:214-215) and do_string's inline write
// (src/modify.c:648). Two port consumers used to add a break of their own
// because the mob parser dropped that one.

// do_stat_character sends "L-Des: " and the stored long description with one
// send_to_char (src/act.wizard.c:733-734), and a NULL one as "<None>\r\n". The
// next line of the report follows the string's own break.
func TestStatMobLongDescriptionIsSentAsStored(t *testing.T) {
	cases := []struct {
		name string
		long string
		want string
	}{
		{
			name: "as the parser stores it",
			long: "a cloven footed goat-like demon wanders around here.\n",
			want: "L-Des: a cloven footed goat-like demon wanders around here.\r\nMonster Class: ",
		},
		{
			name: "as an editor stores it",
			long: "An unfinished mob stands here.\r\n",
			want: "L-Des: An unfinished mob stands here.\r\nMonster Class: ",
		},
		{
			name: "none",
			long: "",
			want: "L-Des: <None>\r\nMonster Class: ",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, err := game.NewWorld(&parser.World{
				Rooms: []parser.Room{{VNum: 1001, Name: "Barracks"}},
				Mobs: []parser.Mob{{
					VNum: 300, Keywords: "schirim", ShortDesc: "a schirim", LongDesc: tc.long,
					Str: 11, Int: 11, Wis: 11, Dex: 11, Con: 11, Cha: 11,
					Damage: parser.DiceRoll{Num: 1, Sides: 4, Plus: 1},
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(w.StopAITicker)
			s := makeTestSession(t, newTestManager(t, w, nil), "Statgod", 1001, true)
			mob, err := w.SpawnMob(300, 1001)
			if err != nil {
				t.Fatal(err)
			}

			s.sendStatMob(mob)
			out := drainSessionOutput(t, s)
			if !strings.Contains(out, tc.want) {
				t.Fatalf("stat report = %q, want it to carry %q", out, tc.want)
			}
		})
	}
}

// medit_disp_menu prints GET_LDESC(mob) as stored (src/medit.c:633), and the
// next field follows the string's own break.
func TestMeditMenuPrintsLongDescriptionAsStored(t *testing.T) {
	cases := []struct {
		name string
		long string
		crlf string // the same string as C stores it
	}{
		{
			name: "as the parser stores it",
			long: "a cloven footed goat-like demon wanders around here.\n",
			crlf: "a cloven footed goat-like demon wanders around here.\r\n",
		},
		{
			name: "as an editor stores it",
			long: "An unfinished mob stands here.\r\n",
			crlf: "An unfinished mob stands here.\r\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, err := game.NewWorld(&parser.World{
				Rooms: []parser.Room{{VNum: 3000, Name: "Zone 30 Room", Zone: 30}},
				Zones: []parser.Zone{{Number: 30, Name: "Zone Thirty", TopRoom: 3099}},
				Mobs: []parser.Mob{{
					VNum: 3001, Keywords: "schirim", ShortDesc: "a schirim", LongDesc: tc.long,
					DetailedDesc: "It is a schirim.\n", ActionFlags: []string{"ISNPC"},
				}},
				SourceDir: t.TempDir(),
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(w.StopAITicker)
			s := makeCommandTestSession(t, newTestManager(t, w, nil), "Meditbuilder", 31, 3000)
			s.olcZone = 30
			if err := cmdMedit(s, []string{"3001"}); err != nil {
				t.Fatal(err)
			}

			menu := readMsgText(t, s)
			// The next field's header follows the long description's own
			// break. (The detailed description after it is the parser's LF
			// string, which the terminal frame makes CRLF.)
			want := "4) L-Desc:-\r\n" + tc.crlf + "5) D-Desc:-\r\n"
			if !strings.Contains(menu, want) {
				t.Fatalf("medit menu = %q, want it to carry %q", menu, want)
			}
		})
	}
}
