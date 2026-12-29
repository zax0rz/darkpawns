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

func TestEmoteIsNotCombat(t *testing.T) {
	for _, text := range []string{
		"Rook hits the road, meet me behind the Temple tonight.",
		"Rook leaves forever!",
		"A goblin hits on you, find me at the inn.",
		"Rook escapes!",
	} {
		if Output(text) {
			t.Errorf("admitted free text %q", text)
		}
	}
}

func TestExitCommandsDoNotAuthorizeUntaggedText(t *testing.T) {
	for _, cmd := range []string{"exit", "exits", "look north"} {
		if Action(cmd) != cmd {
			t.Errorf("missing %q", cmd)
		}
	}
	for _, frame := range []string{"Obvious exits:", "North - A Private Room", "North - A Private Room\r\nRook tells you, 'hello'", "exit; tell rook hi"} {
		if Output(frame) || Action(frame) != "" {
			t.Errorf("untrusted text %q", frame)
		}
	}
}

func TestErrandCommands(t *testing.T) {
	for _, cmd := range []string{"list", "recall", "fill skin fountain", "buy bread"} {
		if Action(cmd) != cmd {
			t.Errorf("missing %q", cmd)
		}
	}
	for _, cmd := range []string{"list; tell rook hi", "recall meet me at the inn", "fill skin fountain then meet me"} {
		if Action(cmd) != "" {
			t.Errorf("untrusted text %q", cmd)
		}
	}
	for _, text := range []string{"You now have a loaf of bread.\n\r", "You gently fill a water skin from a large fountain.\r\n"} {
		if !Output(text) {
			t.Errorf("lost %q", text)
		}
	}
}
