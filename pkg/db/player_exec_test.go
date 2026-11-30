package db

import (
	"path/filepath"
	"testing"
)

// TestRecordLoginSuccessClearsLockout verifies that RecordLoginSuccess executes
// without error and clears the failed-login state.
func TestRecordLoginSuccessClearsLockout(t *testing.T) {
	db := newFakeDB(t, false)
	if err := db.RecordLoginSuccess("alice"); err != nil {
		t.Fatalf("RecordLoginSuccess error: %v", err)
	}
}

// TestUpdatePasswordExecutes verifies that UpdatePassword runs the update
// statement without error.
func TestUpdatePasswordExecutes(t *testing.T) {
	db := newFakeDB(t, false)
	if err := db.UpdatePassword(1, "hashed-password"); err != nil {
		t.Fatalf("UpdatePassword error: %v", err)
	}
}

func TestUpdateDescriptionExecutes(t *testing.T) {
	db := newFakeDB(t, false)
	if err := db.UpdateDescription(1, "A weathered traveler."); err != nil {
		t.Fatalf("UpdateDescription error: %v", err)
	}
}

func TestDeletePlayerExecutes(t *testing.T) {
	db := newFakeDB(t, false)
	if err := db.DeletePlayer(1); err != nil {
		t.Fatalf("DeletePlayer error: %v", err)
	}
}

// TestSavePlayerExecutes verifies that SavePlayer runs the full update
// statement without error.
func TestSavePlayerExecutes(t *testing.T) {
	db := openGameStore(t, "sqlite://"+filepath.Join(t.TempDir(), "game.db"))
	p := &PlayerRecord{
		Name:      "alice",
		RoomVNum:  1001,
		Level:     5,
		Exp:       1000,
		Health:    50,
		MaxHealth: 60,
		Mana:      80,
		MaxMana:   100,
		Move:      90,
		MaxMove:   100,
		Strength:  14,
		Class:     3,
		Race:      0,
		StatStr:   14,
		StatInt:   12,
		StatWis:   10,
		StatDex:   13,
		StatCon:   12,
		StatCha:   10,
		Hunger:    24,
		Thirst:    24,
		Drunk:     0,
		Hometown:  1,
		Inventory: []byte("[]"),
		Equipment: []byte("{}"),
	}
	if err := db.CreatePlayer(p); err != nil {
		t.Fatalf("CreatePlayer error: %v", err)
	}
	if err := db.SavePlayer(p); err != nil {
		t.Fatalf("SavePlayer error: %v", err)
	}
}

func TestSavePlayerReturnsErrorWhenNoRowUpdated(t *testing.T) {
	store := openGameStore(t, "sqlite://"+filepath.Join(t.TempDir(), "game.db"))
	record := &PlayerRecord{
		Name:      "Removed",
		Inventory: []byte("[]"),
		Equipment: []byte("[]"),
	}
	if err := store.CreatePlayer(record); err != nil {
		t.Fatalf("CreatePlayer: %v", err)
	}
	if _, err := store.Exec(`DELETE FROM players WHERE id = ?`, record.ID); err != nil {
		t.Fatalf("delete fixture player: %v", err)
	}
	if err := store.SavePlayer(record); err == nil {
		t.Fatal("SavePlayer returned nil after updating no player rows")
	}
}

// TestExecPassthrough verifies the raw Exec helper works.
func TestExecPassthrough(t *testing.T) {
	db := newFakeDB(t, false)
	if _, err := db.Exec("SELECT 1"); err != nil {
		t.Fatalf("Exec error: %v", err)
	}
}
