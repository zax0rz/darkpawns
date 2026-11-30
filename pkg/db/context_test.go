package db

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// A request that goes away must not abandon a write half-done: the admin
// callers detach writes with context.WithoutCancel, and reads honour the
// caller's context.
func TestContextVariantsWriteDetachedReadCancelled(t *testing.T) {
	database := openGameStore(t, "sqlite://"+filepath.Join(t.TempDir(), "game.db"))
	rec := &PlayerRecord{Name: "Ctxtest", Password: "x", Health: 10, MaxHealth: 10}
	if err := database.CreatePlayer(rec); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := database.GetPlayerContext(cancelled, "Ctxtest"); !errors.Is(err, context.Canceled) {
		t.Fatalf("read with cancelled ctx: err = %v, want context.Canceled", err)
	}
	if err := database.PrepareCharacterRenameContext(context.WithoutCancel(cancelled), "Ctxtest", "Ctxnew", nil); err != nil {
		t.Fatalf("detached write from cancelled request: %v", err)
	}
	pending, err := database.ListPendingCharacterRenamesContext(context.Background())
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending renames = %v, err = %v; want the journal row written", pending, err)
	}
	if err := database.PrepareCharacterRenameContext(cancelled, "A", "B", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("write with cancelled ctx: err = %v, want context.Canceled (nothing written)", err)
	}
}
