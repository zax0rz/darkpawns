package main

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/zax0rz/darkpawns/pkg/db"
	"github.com/zax0rz/darkpawns/pkg/testutil"
)

func TestMailIdentityUsesPersistentRecordsForOfflineAndRestartLookups(t *testing.T) {
	database := testutil.NewMockDatabase()
	sender := &db.PlayerRecord{Name: "Sender"}
	recipient := &db.PlayerRecord{Name: "Recipient"}
	if err := database.CreatePlayer(sender); err != nil {
		t.Fatalf("create sender: %v", err)
	}
	if err := database.CreatePlayer(recipient); err != nil {
		t.Fatalf("create recipient: %v", err)
	}

	identity, err := newMailIdentity(database)
	if err != nil {
		t.Fatalf("newMailIdentity: %v", err)
	}
	if got := identity.idByName("recipient"); got != recipient.ID {
		t.Fatalf("case-insensitive recipient ID = %d, want %d", got, recipient.ID)
	}
	if got := identity.nameByID(sender.ID); got != sender.Name {
		t.Fatalf("offline sender name = %q, want %q", got, sender.Name)
	}

	// A record created after boot is resolved from the same persistent source
	// on a reverse-lookup miss; no online World entry is required.
	late := &db.PlayerRecord{Name: "LatePlayer"}
	if err := database.CreatePlayer(late); err != nil {
		t.Fatalf("create late player: %v", err)
	}
	if got := identity.nameByID(late.ID); got != late.Name {
		t.Fatalf("post-boot persistent name = %q, want %q", got, late.Name)
	}
}

func TestMailIdentityRenameRefreshesStableIDNameCache(t *testing.T) {
	database, err := db.New(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	player := &db.PlayerRecord{Name: "Oldname"}
	if err := database.CreatePlayer(player); err != nil {
		t.Fatal(err)
	}
	identity, err := newMailIdentity(database)
	if err != nil {
		t.Fatal(err)
	}
	if got := identity.nameByID(player.ID); got != "Oldname" {
		t.Fatalf("cached pre-rename name = %q", got)
	}
	if _, err := database.Exec("UPDATE players SET name=? WHERE id=?", "Newname", player.ID); err != nil {
		t.Fatal(err)
	}
	identity.PlayerRenamed("Oldname", "Newname")
	if got := identity.nameByID(player.ID); got != "Newname" {
		t.Fatalf("mail sender/recipient name after rename = %q, want Newname", got)
	}
}

func TestMailIdentityRefreshPreservesRememberedPlayerAfterStaleSnapshot(t *testing.T) {
	database := testutil.NewMockDatabase()
	existing := &db.PlayerRecord{Name: "Existing"}
	if err := database.CreatePlayer(existing); err != nil {
		t.Fatal(err)
	}
	identity, err := newMailIdentity(database)
	if err != nil {
		t.Fatal(err)
	}

	snapshotStarted := make(chan struct{})
	releaseSnapshot := make(chan struct{})
	var snapshotOnce sync.Once
	release := func() { snapshotOnce.Do(func() { close(releaseSnapshot) }) }
	identity.database = &mailIdentityRefreshSnapshotDB{
		GameStore: database,
		name:      existing.Name,
		started:   snapshotStarted,
		release:   releaseSnapshot,
	}
	refreshDone := make(chan error, 1)
	refreshExited := make(chan struct{})
	go func() {
		defer close(refreshExited)
		refreshDone <- identity.refresh()
	}()
	t.Cleanup(func() {
		release()
		select {
		case <-refreshExited:
		case <-time.After(3 * time.Second):
			t.Error("identity refresh did not exit during cleanup")
		}
	})
	select {
	case <-snapshotStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("identity refresh did not read its stale snapshot")
	}

	late := &db.PlayerRecord{Name: "LatePlayer"}
	if err := database.CreatePlayer(late); err != nil {
		t.Fatal(err)
	}
	rememberStarted := make(chan struct{})
	rememberDone := make(chan error, 1)
	go func() {
		close(rememberStarted)
		rememberDone <- identity.remember(late)
	}()
	select {
	case <-rememberStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("remember did not start")
	}
	rememberedBeforeRefreshFinished := false
	select {
	case err := <-rememberDone:
		if err != nil {
			t.Fatalf("remember late player: %v", err)
		}
		rememberedBeforeRefreshFinished = true
	case <-time.After(100 * time.Millisecond):
	}

	release()
	if err := <-refreshDone; err != nil {
		t.Fatalf("refresh stale snapshot: %v", err)
	}
	if !rememberedBeforeRefreshFinished {
		if err := <-rememberDone; err != nil {
			t.Fatalf("remember late player after refresh: %v", err)
		}
	}
	identity.mu.RLock()
	got := identity.byID[late.ID]
	identity.mu.RUnlock()
	if got != late.Name {
		t.Fatalf("mail identity after stale refresh = %q, want %q", got, late.Name)
	}
}

func TestMailIdentityRefreshCannotOverwriteCompletedRename(t *testing.T) {
	database, err := db.New(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	player := &db.PlayerRecord{Name: "Oldname"}
	if err := database.CreatePlayer(player); err != nil {
		t.Fatal(err)
	}
	identity, err := newMailIdentity(database)
	if err != nil {
		t.Fatal(err)
	}
	staleReadStarted := make(chan struct{})
	releaseStaleRead := make(chan struct{})
	identity.database = &mailIdentityStaleSnapshotDB{
		GameStore: database,
		player:    player,
		started:   staleReadStarted,
		release:   releaseStaleRead,
	}
	identity.mu.Lock()
	delete(identity.byID, player.ID)
	identity.mu.Unlock()

	refreshDone := make(chan struct{})
	go func() {
		identity.nameByID(player.ID)
		close(refreshDone)
	}()
	<-staleReadStarted
	if _, err := database.Exec("UPDATE players SET name=? WHERE id=?", "Newname", player.ID); err != nil {
		t.Fatal(err)
	}
	renameDone := make(chan struct{})
	go func() {
		identity.PlayerRenamed("Oldname", "Newname")
		close(renameDone)
	}()
	select {
	case <-renameDone:
		// The unguarded observer can publish the new name before the stale
		// refresh is released. Releasing it afterward reproduces the overwrite.
	case <-time.After(100 * time.Millisecond):
		// A serialized observer waits for the in-flight refresh to finish.
	}
	close(releaseStaleRead)
	<-refreshDone
	<-renameDone
	if got := identity.nameByID(player.ID); got != "Newname" {
		t.Fatalf("mail identity after concurrent refresh and rename = %q, want Newname", got)
	}
}

func TestMailIdentityRejectsIncompletePersistentAuthority(t *testing.T) {
	listErr := errors.New("player index unavailable")
	_, err := newMailIdentity(&mailIdentityFaultDB{
		GameStore: testutil.NewMockDatabase(),
		listErr:   listErr,
	})
	if !errors.Is(err, listErr) {
		t.Fatalf("newMailIdentity error = %v, want %v", err, listErr)
	}

	database := testutil.NewMockDatabase()
	identity, err := newMailIdentity(database)
	if err != nil {
		t.Fatalf("newMailIdentity with empty database: %v", err)
	}
	lookupErr := errors.New("player lookup unavailable")
	identity.database = &mailIdentityFaultDB{
		GameStore: database,
		getErr:    lookupErr,
	}
	if got := identity.idByName("Recipient"); got != -1 {
		t.Fatalf("failed ID lookup = %d, want -1", got)
	}

	_, err = newMailIdentity(&mailIdentityFaultDB{
		GameStore: testutil.NewMockDatabase(),
		listNames: []string{"Ghost"},
	})
	if err == nil {
		t.Fatal("newMailIdentity accepted a listed name with no persistent record")
	}
}

type mailIdentityFaultDB struct {
	db.GameStore
	listErr   error
	getErr    error
	listNames []string
}

type mailIdentityStaleSnapshotDB struct {
	db.GameStore
	player  *db.PlayerRecord
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

type mailIdentityRefreshSnapshotDB struct {
	db.GameStore
	name    string
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (f *mailIdentityRefreshSnapshotDB) ListPlayerNames() ([]string, error) {
	return []string{f.name}, nil
}

func (f *mailIdentityRefreshSnapshotDB) GetPlayer(name string) (*db.PlayerRecord, error) {
	if name == f.name {
		f.once.Do(func() { close(f.started) })
		<-f.release
	}
	return f.GameStore.GetPlayer(name)
}

func (f *mailIdentityStaleSnapshotDB) ListPlayerNames() ([]string, error) {
	return []string{f.player.Name}, nil
}

func (f *mailIdentityStaleSnapshotDB) GetPlayer(name string) (*db.PlayerRecord, error) {
	if name == f.player.Name {
		f.once.Do(func() { close(f.started) })
		<-f.release
		return &db.PlayerRecord{ID: f.player.ID, Name: f.player.Name}, nil
	}
	return f.GameStore.GetPlayer(name)
}

func (f *mailIdentityFaultDB) ListPlayerNames() ([]string, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.listNames != nil {
		return f.listNames, nil
	}
	return f.GameStore.ListPlayerNames()
}

func (f *mailIdentityFaultDB) GetPlayer(name string) (*db.PlayerRecord, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.GameStore.GetPlayer(name)
}
