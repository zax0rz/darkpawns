package telnet

import (
	"strings"
	"testing"
)

// gmcpDoorScript walks to the keep's closed door and uses every text that
// reports a door: a look at it, a move it blocks, and the player's own door
// commands, including the two refusals that state its condition.
// A new mortal can only QUIT in the start room, so the walk comes back down
// to it before quitting. Ten commands: the session's command bucket allows ten
// per second and the script helper sends them in one burst.
var gmcpDoorScript = []string{"north", "look east", "east", "open door", "open door", "close door", "close door", "practice", "south", "quit"}

// TestGMCPDoorAndSkillsSocket is the byte-level proof over a real socket:
// the live command path sends Room.Door after each door line and Char.Skills
// once, and the plain client's visible text is identical to the GMCP
// client's.
func TestGMCPDoorAndSkillsSocket(t *testing.T) {
	world := gmcpTestWorld(t)
	manager := newTelnetManagerWithPlayers(t, world, "Gmcptwina", "Gmcptwinb")
	t.Cleanup(Stop)
	port := listenerEntryPort(t)
	if err := Listen(port, manager); err != nil {
		t.Fatal(err)
	}

	rich := parseTelnetStream(t, runTelnetScript(t, port, mudletPreamble(), "Gmcptwina", gmcpDoorScript))
	wantDoors := [][]string{
		{"The door is closed.", `{"num":8005,"dir":"e","name":"door","state":"closed"}`},
		{"The door seems to be closed.", `{"num":8005,"dir":"e","name":"door","state":"closed"}`},
		{"Okay.", `{"num":8005,"state":"open"}`},
		{"But it's currently open!", `{"num":8005,"state":"open"}`},
		{"Okay.", `{"num":8005,"state":"closed"}`},
		{"But it's already closed!", `{"num":8005,"state":"closed"}`},
	}
	var text strings.Builder
	gotDoors := gmcpFrames(rich, "Room.Door")
	if len(gotDoors) != len(wantDoors) {
		t.Fatalf("Room.Door frames = %d, want %d: %+v", len(gotDoors), len(wantDoors), gotDoors)
	}
	for i, want := range wantDoors {
		if gotDoors[i].payload != want[1] {
			t.Fatalf("Room.Door[%d] = %s, want %s", i, gotDoors[i].payload, want[1])
		}
	}

	// Each event follows the text that told the player, never precedes it.
	var seen int
	text.Reset()
	for _, ev := range rich {
		if ev.kind == "gmcp" && ev.pkg == "Room.Door" {
			if !strings.HasSuffix(strings.TrimRight(text.String(), "\r\n"), wantDoors[seen][0]) {
				t.Fatalf("Room.Door[%d] does not follow its text %q; text up to it %q", seen, wantDoors[seen][0], text.String())
			}
			seen++
		}
		if ev.kind == "text" {
			text.WriteString(ev.text)
		}
	}

	// Char.Skills rides ahead of the first prompt and is not resent when the
	// later bare practice shows the same list.
	skills := gmcpFrames(rich, "Char.Skills")
	wantSkills := `{"practices":2,"kind":"skill","skills":[{"name":"backstab","proficiency":"not learned"},` +
		`{"name":"compare","proficiency":"not learned"},{"name":"peek","proficiency":"not learned"}]}`
	if len(skills) != 1 || skills[0].payload != wantSkills {
		t.Fatalf("Char.Skills frames = %+v, want one %s", skills, wantSkills)
	}
	if !strings.Contains(visibleText(rich), "backstab              (not learned) \r\ncompare               (not learned) \r\npeek                  (not learned) \r\n") {
		t.Fatalf("practice text differs from the Char.Skills payload: %q", visibleText(rich))
	}

	waitSessionGone(t, manager, "Gmcptwina")
	plain := parseTelnetStream(t, runTelnetScript(t, port, nil, "Gmcptwinb", gmcpDoorScript))

	for _, event := range plain {
		if event.kind != "text" {
			t.Fatalf("plain client received out-of-band %s event: %+v", event.kind, event)
		}
	}
	plainText := visibleText(plain)
	for _, line := range []string{"The door is closed.", "The door seems to be closed.", "But it's currently open!", "But it's already closed!", "You know of the following skills:"} {
		if !strings.Contains(plainText, line) {
			t.Fatalf("the script never reached %q; the comparison below would prove nothing: %q", line, plainText)
		}
	}
	const quitNotice = "Goodbye, friend.. Come back soon!"
	got, _, gotQuit := strings.Cut(plainText, quitNotice)
	want, _, wantQuit := strings.Cut(visibleText(rich), quitNotice)
	if !gotQuit || !wantQuit {
		t.Fatal("both sessions must reach the quit transition")
	}
	if got != want {
		t.Fatalf("plain client gameplay text differs from GMCP client text:\nplain: %q\n gmcp: %q", got, want)
	}
}
