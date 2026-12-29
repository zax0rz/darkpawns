package demo

import (
	"strings"
	"testing"

	"github.com/zax0rz/darkpawns/observer/internal/replay"
)

func TestThresholdAndParties(t *testing.T) {
	ctx := t.Context()
	db, err := replay.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	k, err := Install(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := db.List(ctx)
	if len(sessions) != 8 || err != nil {
		t.Fatal(err, len(sessions))
	}
	v, err := db.View(ctx, replay.Cursor{Key: k, ID: Focus})
	if err != nil || v.Sheet.Wimpy != 5 || v.Sheet.Vitals.HP != 5 || v.Sheet.Vitals.MaxHP != 21 || len(v.Peers) != 2 {
		t.Fatal(err, v)
	}
	for _, p := range v.Peers {
		other, err := db.View(ctx, replay.Cursor{Key: p.Key, Mode: "tick", ID: v.Clock})
		if err != nil || other.Clock != v.Clock || other.Track.Name == v.Track.Name || other.Sheet.Room != v.Sheet.Room || len(other.Peers) != 2 {
			t.Fatal(err, other)
		}
		for _, x := range other.Lines {
			if x.Event.Text == "get key" || strings.Contains(x.Event.Text, "scratches you") {
				t.Fatal("wrong perspective")
			}
		}
	}
	last, err := db.View(ctx, replay.Cursor{Key: k})
	if err != nil {
		t.Fatal(err)
	}
	rows := last.Lines
	if rows[16].Event.Kind != "received" || rows[17].Event.Kind != "executed" || rows[19].Event.Text != "You flee head over heels.\r\n" {
		t.Fatal("explicit flee order")
	}
	for _, x := range rows {
		if x.Event.Kind == "automatic" {
			t.Fatal("automatic at equality")
		}
	}
	before, err := db.View(ctx, replay.Cursor{Key: k, ID: 7})
	if err != nil || len(before.Sheet.Inventory) != 1 || len(v.Sheet.Inventory) != 2 {
		t.Fatal("pickup crossed cursor")
	}
	for _, s := range sessions {
		if s.Name == "Rook" || s.Name == "Hester" || s.Name == "Wren" {
			continue
		}
		v, err := db.View(ctx, replay.Cursor{Key: s.Key})
		if err != nil || len(v.Peers) != 0 {
			t.Fatal("independent grouped", s.Name, err)
		}
		switch s.Name {
		case "Flint":
			f, err := db.View(ctx, replay.Cursor{Key: s.Key, ID: 7})
			if err != nil || f.Sheet.Vitals.HP >= f.Sheet.Wimpy || f.Lines[6].Event.Kind != "automatic" {
				t.Fatal("missing automatic flee", err)
			}
		case "Sable":
			if v.Lines[5].Event.Text != "They don't seem to be here.\r\n" || v.Lines[7].Event.Kind != "pager" || v.Lines[9].Event.Source != "alias" {
				t.Fatal("missing failed attempt, pager or alias")
			}
		case "Lark":
			if len(v.Sheet.Inventory) != 0 || v.Sheet.Vitals.HP != 1 {
				t.Fatal("death or reconnect")
			}
		case "Perrin":
			if !strings.Contains(v.Lines[len(v.Lines)-1].Flag, "Idle") || v.Sheet != nil {
				t.Fatal("idle rent")
			}
		case "Fen":
			if !s.Partial || v.Sheet != nil || v.Decision != nil {
				t.Fatal("gap")
			}
		}
	}
}
