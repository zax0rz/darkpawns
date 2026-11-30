package db

// house_lookup_test.go — the player-id lookups the house system registers at
// startup (cmd/server/main.go → game.RegisterHousePlayerLookup). C's helpers
// read the player index file (src/house.c:41-58); the port reads the players
// table with GetPlayer's case-insensitive name matching.

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestHousePlayerLookups(t *testing.T) {
	database := openGameStore(t, "sqlite://"+filepath.Join(t.TempDir(), "game.db"))
	for _, name := range []string{"Houselord", "Egon"} {
		if err := database.CreatePlayer(&PlayerRecord{Name: name, Level: 1}); err != nil {
			t.Fatalf("CreatePlayer(%q): %v", name, err)
		}
	}

	nameByID, idByName := database.HousePlayerLookups()

	lordID, err := idByName("houselord") // case-insensitive, like GetPlayer
	if err != nil {
		t.Fatalf("idByName(houselord): %v", err)
	}
	if lordID <= 0 {
		t.Fatalf("idByName(houselord) = %d, want a real id", lordID)
	}
	gotName, err := nameByID(lordID)
	if err != nil {
		t.Fatalf("nameByID(%d): %v", lordID, err)
	}
	if got, want := gotName, "Houselord"; got != want {
		t.Fatalf("nameByID(%d) = %q, want %q", lordID, got, want)
	}
	if got, err := idByName("nobody"); err != nil || got != -1 {
		t.Fatalf("idByName(nobody) = %d, want -1", got)
	}
	if got, err := nameByID(999999); err != nil || got != "" {
		t.Fatalf("nameByID(999999) = %q, want empty", got)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := nameByID(lordID); err == nil || errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("nameByID(%d) database error = %v, want non-missing error", lordID, err)
	}
	if _, err := idByName("Houselord"); err == nil || errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("idByName(Houselord) database error = %v, want non-missing error", err)
	}
}
