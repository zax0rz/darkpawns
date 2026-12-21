package game

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/parser"
)

// newDoorMirrorWorld is the door-handler world plus the exits the mirror must
// refuse: a described one, a secret one, a keywordless door, and a keyworded
// exit that is not a door.
func newDoorMirrorWorld(t *testing.T) (*World, *Player, *recordingObserver, map[string][]string) {
	t.Helper()
	w, p, messages := newDoorHandlerTestWorld(t)
	room := w.GetRoomInWorld(100)
	room.Exits["east"] = parser.Exit{Direction: "east", ToRoom: 101, ExitInfo: parser.ExitClosed, Keywords: "gate", Description: "A gate beyond lies closed.\r\n"}
	room.Exits["west"] = parser.Exit{Direction: "west", ToRoom: 101, DoorState: 1, ExitInfo: parser.ExitIsDoor | parser.ExitClosed, Keywords: "secret hatch"}
	room.Exits["south"] = parser.Exit{Direction: "south", ToRoom: 101, DoorState: 1, ExitInfo: parser.ExitIsDoor | parser.ExitClosed}
	room.Exits["up"] = parser.Exit{Direction: "up", ToRoom: 101, ExitInfo: parser.ExitClosed, Keywords: "arch"}
	observer := &recordingObserver{}
	w.OutOfBand = observer
	return w, p, observer, messages
}

type wantDoor struct{ dir, name, state string }

func doorsFor(o *recordingObserver, name string) []wantDoor {
	var out []wantDoor
	for _, d := range o.doors {
		if d.to == name {
			if d.room != 100 {
				out = append(out, wantDoor{"ROOM " + string(rune('0'+d.room)), "", ""})
			}
			out = append(out, wantDoor{d.dir, d.name, d.state})
		}
	}
	return out
}

func checkDoors(t *testing.T, o *recordingObserver, name string, want ...wantDoor) {
	t.Helper()
	got := doorsFor(o, name)
	o.doors = nil
	if len(got) != len(want) {
		t.Fatalf("door events %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("door events %+v, want %+v", got, want)
		}
	}
}

func lookDir(t *testing.T, w *World, p *Player, dir string) string {
	t.Helper()
	result := w.DoLook(p, "look", dir)
	var text strings.Builder
	for _, m := range result.Messages {
		text.WriteString(m.Format)
	}
	w.RenderObservationMessages(result)
	return text.String()
}

func TestRoomDoorLookDirection(t *testing.T) {
	w, p, o, _ := newDoorMirrorWorld(t)

	// CFName is C's fname(): the first keyword, "iron".
	if text := lookDir(t, w, p, "north"); !strings.Contains(text, "The iron is closed.\n\r") {
		t.Fatalf("closed look text %q", text)
	}
	// The exit is locked as well; the line establishes closed only.
	checkDoors(t, o, p.Name, wantDoor{"n", "iron", DoorStateClosed})

	if text := lookDir(t, w, p, "east"); !strings.Contains(text, "A gate beyond lies closed.") {
		t.Fatalf("description text %q", text)
	}
	checkDoors(t, o, p.Name) // general_description returns before any state line

	if text := lookDir(t, w, p, "west"); !strings.Contains(text, "You see nothing special.\n\r") || strings.Contains(text, "hatch") {
		t.Fatalf("secret look text %q", text)
	}
	checkDoors(t, o, p.Name) // a secret door is withheld: never reported

	checkDoors(t, o, p.Name) // keywordless closed exit: no line, no event
	lookDir(t, w, p, "south")
	checkDoors(t, o, p.Name)
	lookDir(t, w, p, "up") // keyworded but not a door, closed: "is closed" is still the line
	checkDoors(t, o, p.Name, wantDoor{"u", "arch", DoorStateClosed})

	// Open states come from the mirror of the player's own commands below.
	giveDoorTestObject(t, w, p, 900)
	w.DoUnlock(p, "door")
	w.DoOpen(p, "door")
	o.doors = nil
	if text := lookDir(t, w, p, "north"); !strings.Contains(text, "The iron is open.\n\r") {
		t.Fatalf("open look text %q", text)
	}
	checkDoors(t, o, p.Name, wantDoor{"n", "iron", DoorStateOpen})
	lookDir(t, w, p, "south") // open keywordless door: C's open line asks for a keyword
	checkDoors(t, o, p.Name)
}

func TestRoomDoorBlockedMove(t *testing.T) {
	w, p, o, messages := newDoorMirrorWorld(t)

	w.DoMove(p, "north")
	if got := joinedDoorMessages(messages, p.Name); !strings.Contains(got, "The iron seems to be closed.") {
		t.Fatalf("blocked move text %q", got)
	}
	// EX_CLOSED|EX_LOCKED: "seems to be closed" establishes closed, not locked.
	checkDoors(t, o, p.Name, wantDoor{"n", "iron", DoorStateClosed})

	w.DoMove(p, "south")
	checkDoors(t, o, p.Name, wantDoor{"s", "", DoorStateClosed}) // "It seems to be closed.": no name

	messages[p.Name] = nil
	w.DoMove(p, "west")
	if got := joinedDoorMessages(messages, p.Name); got != "Alas, you cannot go that way...\r\n" {
		t.Fatalf("secret move text %q", got)
	}
	checkDoors(t, o, p.Name) // the secret door was withheld

	w.DoMove(p, "down")
	checkDoors(t, o, p.Name) // "Alas, you cannot go that way": no door
}

func TestRoomDoorOwnDoorCommands(t *testing.T) {
	w, p, o, messages := newDoorMirrorWorld(t)

	// Refusals that do not state the door's condition send no event.
	w.DoUnlock(p, "door") // no key carried yet
	w.DoPick(p, "door")   // no lockpicks held
	checkDoors(t, o, p.Name)
	giveDoorTestObject(t, w, p, 900) // the iron key

	// "door" names the exit alone; "iron" would also match the key once carried.
	w.DoOpen(p, "door") // locked: the refusal states it
	checkDoors(t, o, p.Name, wantDoor{"", "", DoorStateLocked})

	w.DoUnlock(p, "door")
	checkDoors(t, o, p.Name, wantDoor{"", "", DoorStateClosed}) // *Click*: closed, no longer locked

	w.DoUnlock(p, "door")
	checkDoors(t, o, p.Name) // "Oh.. it wasn't locked, after all.." states no open/closed/locked condition

	w.DoClose(p, "door")
	checkDoors(t, o, p.Name, wantDoor{"", "", DoorStateClosed}) // "But it's already closed!"
	messages[p.Name] = nil
	w.DoClose(p, "door north")
	if got := joinedDoorMessages(messages, p.Name); got != "But it's already closed!\r\n" {
		t.Fatalf("close by keyword and direction: %q", got)
	}
	checkDoors(t, o, p.Name, wantDoor{"n", "", DoorStateClosed})

	w.DoLock(p, "door")
	checkDoors(t, o, p.Name, wantDoor{"", "", DoorStateLocked})

	w.DoOpen(p, "door")
	checkDoors(t, o, p.Name, wantDoor{"", "", DoorStateLocked})

	giveDoorTestObject(t, w, p, 8027)
	picks := w.itemsInRoomOrInventoryForTest(t, p, 8027)
	if err := w.MoveObject(picks, LocEquippedPlayer(p.Name, SlotHold)); err != nil {
		t.Fatalf("hold picks: %v", err)
	}
	p.SetSkill(SkillPickLock, 101)
	oldNumber := doorNumber
	doorNumber = func(int, int) int { return 0 }
	t.Cleanup(func() { doorNumber = oldNumber })
	w.DoPick(p, "door")
	if got := joinedDoorMessages(messages, p.Name); !strings.HasSuffix(got, "The lock quickly yields to your skills.\r\n") {
		t.Fatalf("pick text %q", got)
	}
	checkDoors(t, o, p.Name, wantDoor{"", "", DoorStateClosed})

	// A keywordless door is reached as "<word> <direction>" (C find_door
	// returns the direction's exit whatever the word is once it has none).
	w.DoClose(p, "door south")
	checkDoors(t, o, p.Name, wantDoor{"s", "", DoorStateClosed})
	w.DoClose(p, "x south")
	checkDoors(t, o, p.Name, wantDoor{"s", "", DoorStateClosed}) // "But it's already closed!"
	w.DoOpen(p, "x south")
	checkDoors(t, o, p.Name, wantDoor{"s", "", DoorStateOpen})
}

func TestRoomDoorNeverFiresWhenTextWithheldOrWasNotAboutADoor(t *testing.T) {
	w, p, o, messages := newDoorMirrorWorld(t)
	chest := giveDoorTestObject(t, w, p, 700)
	chest.SetValue(contFlags, contCloseable|contClosed|contLocked)

	for _, tt := range []struct{ name, text string }{
		{"secret keyword", "There doesn't seem to be a hatch here."},
		{"secret direction", "I really don't see how you can do anything there."},
		{"absent keyword", "There doesn't seem to be a foo here."},
		{"absent by direction", "I see no foo there."},
		{"container closed", "It seems to be locked."},
		{"not a door", "You can't open that!"},
	} {
		o.doors = nil
		messages[p.Name] = nil
		switch tt.name {
		case "secret keyword":
			w.DoOpen(p, "hatch")
		case "secret direction":
			w.DoOpen(p, "hatch west")
		case "absent keyword":
			w.DoOpen(p, "foo")
		case "absent by direction":
			w.DoOpen(p, "foo north")
		case "container closed":
			w.DoOpen(p, "test")
			w.DoClose(p, "test")
		case "not a door":
			w.DoOpen(p, "arch")
		}
		if got := joinedDoorMessages(messages, p.Name); !strings.Contains(got, tt.text) {
			t.Fatalf("%s: text %q lacks %q (the control proved nothing)", tt.name, got, tt.text)
		}
		if got := doorsFor(o, p.Name); len(got) != 0 {
			t.Fatalf("%s: fired %+v", tt.name, got)
		}
	}

	// Mob, container, dark and blind looks, room entry and exits: no door event.
	o.doors = nil
	w.DoLook(p, "look", "test")
	w.DoLook(p, "look", "me")
	w.DoLookRoom(p, false)
	w.DoExits(p)
	w.RenderObservationMessages(w.DoLookRoom(p, false))
	if got := doorsFor(o, p.Name); len(got) != 0 {
		t.Fatalf("look/exits/entry fired %+v", got)
	}
}

// TestRoomDoorDirectionOnlyWhenTyped: with two doors of the same name, a bare
// "close door" is answered "But it's already closed!" and nothing says which
// exit the game picked. The event must not say it either (R4).
func TestRoomDoorDirectionOnlyWhenTyped(t *testing.T) {
	w, p, o, messages := newDoorMirrorWorld(t)
	room := w.GetRoomInWorld(100)
	room.Exits["east"] = parser.Exit{Direction: "east", ToRoom: 101, ExitInfo: parser.ExitIsDoor | parser.ExitClosed, Keywords: "door"}

	w.DoClose(p, "door")
	if got := joinedDoorMessages(messages, p.Name); got != "But it's already closed!\r\n" {
		t.Fatalf("text %q", got)
	}
	checkDoors(t, o, p.Name, wantDoor{"", "", DoorStateClosed})
	w.DoClose(p, "door east")
	checkDoors(t, o, p.Name, wantDoor{"e", "", DoorStateClosed})
}

func (w *World) itemsInRoomOrInventoryForTest(t *testing.T, p *Player, vnum int) *ObjectInstance {
	t.Helper()
	for _, item := range p.Inventory.Snapshot() {
		if item.VNum == vnum {
			return item
		}
	}
	t.Fatalf("no item %d carried", vnum)
	return nil
}

// TestRoomDoorSecondPlayerGetsNothing: the room's act() line is text only.
func TestRoomDoorSecondPlayerGetsNothing(t *testing.T) {
	w, p, o, messages := newDoorMirrorWorld(t)
	other := NewPlayer(2, "Watcher", 100)
	if err := w.AddPlayer(other); err != nil {
		t.Fatal(err)
	}
	giveDoorTestObject(t, w, p, 900)
	w.DoUnlock(p, "door")
	o.doors = nil
	messages[other.Name] = nil
	w.DoOpen(p, "door")
	if got := joinedDoorMessages(messages, other.Name); got != "DoorTester opens the iron.\r\n" {
		t.Fatalf("the other player did not see the act line: %q", got)
	}
	checkDoors(t, o, p.Name, wantDoor{"", "", DoorStateOpen})
	if got := doorsFor(o, other.Name); len(got) != 0 {
		t.Fatalf("other player received %+v", got)
	}
}
