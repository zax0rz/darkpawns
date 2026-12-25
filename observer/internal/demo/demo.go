// Package demo builds deterministic, entirely synthetic perspectives. No
// server connection, recording or player database is used.
package demo

import (
	"context"
	"fmt"
	"time"

	"github.com/zax0rz/darkpawns/observer/internal/replay"
	"github.com/zax0rz/darkpawns/pkg/observer/wire"
)

const (
	Origin = "Sample play"
	Run    = "synthetic-1"
	Focus  = 16
)

type character struct {
	name, class string
	max         int
}

var cast = []character{{"Wren", "Thief", 21}, {"Rook", "Warrior", 24}, {"Hester", "Cleric", 19}, {"Flint", "Warrior", 28}, {"Sable", "Magic User", 17}, {"Lark", "Thief", 18}, {"Perrin", "Cleric", 22}, {"Fen", "Warrior", 23}}

func Install(ctx context.Context, s *replay.Store) (string, error) {
	var key string
	for n, c := range cast {
		t := replay.Track{Origin: Origin, Run: Run, ID: fmt.Sprintf("sample-%d", n+1), Name: c.name, Build: "synthetic-v1", Format: "Synthetic", Ended: true}
		events := eventsFor(n, c)
		t, err := s.Append(ctx, t, events)
		if err != nil {
			return "", err
		}
		if n == 0 {
			key = t.Key
		}
	}
	return key, nil
}

func eventsFor(n int, c character) []wire.Event {
	start := time.Date(2026, 11, 7, 19, 39, 23, 0, time.UTC).UnixMilli()
	st := wire.Sheet{
		Class: c.class, Race: "Human", Level: 1, XP: 124, Gold: 9, Wimpy: 5, Position: "You are standing.", Room: "The Chapel Door", Exits: []string{"s"},
		Inventory: []string{"a loaf of bread"}, Equipment: []string{"Body · a frayed tunic", "Wield · a short sword"},
		Abilities: []string{"Strength · good", "Dexterity · very good", "Intelligence · good", "Wisdom · fair", "Constitution · good", "Charisma · good"},
		Effects:   []string{}, Practice: "You have 4 practice sessions remaining.\r\nYou know of the following skills:\r\nsneak                  (poor)\r\nbackstab               (fair)",
	}
	if n < 3 {
		st.Party = "chapel"
	}
	if c.class == "Cleric" {
		st.Practice = "You know of the following spells:\r\ncure light             (good)"
		st.Effects = []string{"bless"}
	}
	if c.class == "Warrior" {
		st.Practice = "You know of the following skills:\r\nkick                   (fair)"
	}
	if c.class == "Magic User" {
		st.Practice = "You know of the following spells:\r\nmagic missile          (fair)"
	}
	var rows []wire.Event
	hp := c.max
	add := func(sec int64, kind, src, text string, snapshot bool) {
		e := wire.Event{ID: int64(len(rows) + 1), At: start + 1000*sec, Tick: 1_000_000 * (sec + 1), Pulse: 10 * (sec + 1), Kind: kind, Source: src, Text: text}
		if snapshot {
			now := st
			now.Vitals = &wire.Vitals{HP: hp, MaxHP: c.max, Mana: 100, MaxMana: 100, Move: 83, MaxMove: 89}
			e.State = &now
		}
		rows = append(rows, e)
	}
	out := func(sec int64, text string) { add(sec, "output", "terminal", text+"\r\n", false) }
	prompt := func(sec int64) { add(sec, "prompt", "terminal", fmt.Sprintf("\r\n%dH 100M 83V > ", hp), true) }
	hit := func(sec int64, left int, text string) {
		hp = left
		st.Position = "You are fighting."
		st.Target = "a chapel guard"
		add(sec, "round", "server", "", true)
		out(sec, "\x1b[31m"+text+"\x1b[0m")
		prompt(sec)
	}
	if n >= 3 {
		st.Room = []string{"The Bridge", "The Well", "The Mill", "Temple Infirmary", "The Old Road"}[n-3]
	}
	add(0, "login", "server", "", true)
	if n >= 3 {
		out(1, st.Room)
		prompt(1)
		switch n {
		case 3:
			hit(3, 4, "A chapel guard wounds you.")
			add(4, "automatic", "server", "flee", false)
			out(4, "You wimp out, and attempt to flee!")
			out(5, "You flee head over heels.")
			st.Room = "The Old Road"
			st.Target = ""
			st.Position = "You are standing."
			prompt(5)
		case 4:
			add(4, "received", "client", "kill rat", false)
			add(4, "executed", "interpreter", "kill rat", false)
			out(5, "They don't seem to be here.")
			prompt(5)
			add(9, "pager", "client", "flee", false)
			add(10, "received", "client", "stock", false)
			add(11, "executed", "alias", "get bread", false)
			add(13, "executed", "alias", "eat bread", false)
		case 5:
			hit(3, 6, "A chapel guard wounds you.")
			out(6, "You are dead!")
			add(6, "death", "server", "", false)
			add(41, "reconnect", "server", "", false)
			st.Target = ""
			st.Inventory = []string{}
			st.Equipment = []string{}
			st.Room = "Temple Infirmary"
			st.Position = "You are resting."
			hp = 1
			prompt(42)
		case 6:
			add(12, "link-dead", "server", "", false)
			add(4800, "forced rent", "server", "", false)
		case 7:
			add(3, "decision", "policy", "", false)
			rows[len(rows)-1].Decision = &wire.Decision{Goal: "Return to town", Policy: "synthetic", Choice: "south", Confidence: new(0.8), Escalate: new(false), Options: []string{"south · exit", "look · room"}}
			add(4, "automation", "client", "south", false)
			add(6, "gap", "server", "3 events dropped", false)
		}
		return rows
	}
	out(1, "\x1b[36mThe Chapel Door\r\n[ Exits: south ]\x1b[0m\r\n   The last bell is still ringing. A narrow stair leads down\r\nto the road. A chapel guard stands beside the door.")
	if n == 0 {
		out(2, "Rook arrives from the south.\r\nHester arrives from the south.")
		prompt(2)
		add(3, "received", "client", "get key", false)
		add(3, "executed", "interpreter", "get key", false)
		out(4, "You get a small brass key.")
		st.Inventory = []string{"a loaf of bread", "a small brass key"}
		prompt(4)
		add(5, "received", "client", "kill guard", false)
		add(5, "executed", "interpreter", "kill guard", false)
		hit(7, 13, "A chapel guard wounds you.")
		hit(15, 5, "A chapel guard scratches you as he hits you.")
		add(16, "received", "client", "flee", false)
		add(17, "executed", "interpreter", "flee", false)
		st.Room = "The South Road"
		st.Target = ""
		st.Exits = []string{"n", "s"}
		st.Position = "You are standing."
		out(18, "\x1b[36mThe South Road\r\n[ Exits: north south ]\x1b[0m")
		out(18, "You flee head over heels.")
		prompt(18)
		add(24, "received", "client", "rest", false)
		add(24, "executed", "interpreter", "rest", false)
		out(25, "You sit down and rest your tired bones.")
		st.Position = "You are resting."
		hp = 8
		prompt(27)
	} else {
		prompt(2)
		out(4, "Wren gets a small brass key.")
		out(7, "A chapel guard wounds Wren.")
		if n == 1 {
			add(8, "received", "client", "kick guard", false)
			add(9, "executed", "interpreter", "kick guard", false)
			hit(12, 17, "A chapel guard hits you.")
		} else {
			add(10, "received", "client", "cast 'cure light' wren", false)
			add(11, "executed", "interpreter", "cast 'cure light' wren", false)
			out(12, "You lost your concentration!")
			prompt(12)
		}
		out(15, "A chapel guard scratches Wren.")
		prompt(15)
		out(18, "Wren panics, and attempts to flee!\r\nWren leaves south.")
		prompt(18)
		prompt(28)
	}
	return rows
}
