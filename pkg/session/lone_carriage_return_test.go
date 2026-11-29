package session

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// A world line that is only a carriage return. fread_string keeps it as CR
// CRLF (src/db.c:2711-2716): one line break on a terminal. The frame of an
// ordinary text event turns a lone CR into a line break of its own
// (NormalizeCRLF, terminal.go), which would make two of that line. The strings
// below are as the parser keeps them: a break is LF, except after a line that
// ends in a carriage return, which keeps C's CRLF.

// do_stat_room sends the room's description and each exit's description with
// send_to_char (src/act.wizard.c:437-438, :504-508): as stored, so a
// description whose last line carries no break leaves the line open.
func TestStatRoomDescriptionsAreSentAsStored(t *testing.T) {
	w, err := game.NewWorld(&parser.World{Rooms: []parser.Room{
		{
			VNum: 1001, Name: "Labyrinth Passageway", Description: "\r\r\nYou are in a twisty passage.\r\n",
			Exits: map[string]parser.Exit{"east": {Direction: "east", Description: "\r\r\n"}},
		},
		{
			VNum: 1002, Name: "An Ordinary Room", Description: "An ordinary room.\n",
			Exits: map[string]parser.Exit{"east": {Direction: "east", Description: "It leads away.\n"}},
		},
		{VNum: 1003, Name: "An Open Line", Description: "No final break"},
	}})
	if err != nil {
		t.Fatalf("NewWorld: %v", err)
	}
	t.Cleanup(w.StopAITicker)
	s := makeTestSession(t, newTestManager(t, w, nil), "Statgod", 1001, true)

	cases := []struct {
		name string
		vnum int
		want []string // each in the rendered wire
	}{
		{
			name: "carriage return line",
			vnum: 1001,
			want: []string{"Description:\r\n\r\r\nYou are in a twisty passage.\r\n"},
		},
		{
			name: "ordinary",
			vnum: 1002,
			want: []string{"Description:\r\nAn ordinary room.\r\n", "\r\n It leads away.\r\n"},
		},
		{
			name: "last line open",
			vnum: 1003,
			want: []string{"Description:\r\nNo final breakChars present:"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s.player.SetRoom(tc.vnum)
			s.sendStatRoom()
			out := renderAllOutput(s)
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Fatalf("stat room = %q, want it to carry %q", out, want)
				}
			}
			if tc.vnum == 1001 && !strings.HasSuffix(out, "\r\n \r\r\n") {
				t.Fatalf("stat room ends %q, want the exit's description as stored", out[len(out)-24:])
			}
		})
	}
}

// The editors put a stored string in CRLF spelling through text events, and
// show a line C stores as CR CRLF as the one line break it always showed as.
// Unfolded, the frame would make two of it.
func TestEditorCRLFShowsACarriageReturnLineAsOneBreak(t *testing.T) {
	cases := []struct{ in, want string }{
		{"\r\r\nText.\n", "\r\nText.\r\n"},
		{"\r\r\n", "\r\n"},
		{"Line one.\nLine two.\n", "Line one.\r\nLine two.\r\n"},
		{"Line one.\r\n", "Line one.\r\n"},
	}
	for _, tc := range cases {
		if got := editorCRLF(tc.in); got != tc.want {
			t.Errorf("editorCRLF(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
