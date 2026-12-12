package session

import (
	"testing"

	"github.com/zax0rz/darkpawns/pkg/game"
	"github.com/zax0rz/darkpawns/pkg/parser"
)

// TestManagerExtractPendingCharsIdleAndActive verifies that the idle fast path
// (no pending extractions, 0 or >0 online players without IdleDisconnect) does
// not drop real mob/player extraction work when queued.
func TestManagerExtractPendingCharsIdleAndActive(t *testing.T) {
	w, err := game.NewWorld(&parser.World{
		Rooms: []parser.Room{{VNum: 1001, Name: "Square", Zone: 1}},
		Mobs:  []parser.Mob{{VNum: 2001, Keywords: "guard", ShortDesc: "a guard", Position: 8, DefaultPos: 8}},
		Zones: []parser.Zone{{Number: 1, Lifespan: 10, ResetMode: 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.StopAITicker)
	m := NewManager(w, nil)

	// Spawn mobs with 0 players; idle ExtractPendingChars must leave them live.
	m1, err := w.SpawnMob(2001, 1001)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := w.SpawnMob(2001, 1001)
	if err != nil {
		t.Fatal(err)
	}
	m.ExtractPendingChars()
	if got := len(w.GetMobsInRoom(1001)); got != 2 {
		t.Fatalf("idle ExtractPendingChars removed mobs: len=%d, want 2", got)
	}

	// Queue one mob for extraction; ExtractPendingChars must drain only m1.
	w.ExtractMob(m1)
	if !w.HasPendingExtractions() {
		t.Fatal("ExtractMob did not report pending work")
	}
	m.ExtractPendingChars()
	got := w.GetMobsInRoom(1001)
	if len(got) != 1 || got[0] != m2 {
		t.Fatalf("post-drain room mobs = %v, want [%v]", got, m2)
	}
	if w.HasPendingExtractions() {
		t.Fatal("pending extractions remained true after drain")
	}
}
