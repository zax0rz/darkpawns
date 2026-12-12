package wire

import "testing"

func TestPrivateFrames(t *testing.T) {
	for _, s := range []string{"tell Rook a", "tell", "password foo", "gossip hello", "someone tells you, 'You hit me'", "You hit the rat.\r\nRook tells you, 'hi'", "You tell the group, 'hi'", "Flee; tell x y", "[mail]", "Name:", "\x1b[1;31mSomeone whispers to you, 'hi'"} {
		if Output(s) || Action(s) != "" {
			t.Error(s)
		}
	}
	if Action("flee") != "flee" || !Output("\x1b[31mA rat scratches you.\x1b[0m\r\n") || Decode("caf\xe9") != "café" {
		t.Fatal("lost play")
	}
}

// src/act.offensive.c:415. A failed escape is a different outcome.
func TestFailedEscape(t *testing.T) {
	if !Output("PANIC!  You couldn't escape!\r\n") || Output("PANIC!  You couldn't escape! private") {
		t.Fatal("failed escape filter")
	}
}
