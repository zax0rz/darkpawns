package moderation

import (
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// newClosedDBManager returns a Manager whose DB is open but closed, so every
// Exec fails with "sql: database is closed". This exercises the persistence
// error path without a live database; the SQLite driver is registered
// package-wide by pkg/db, which this package shares a connection with.
func newClosedDBManager(t *testing.T) *Manager {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "closed.db"))
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close: %v", err)
	}
	return &Manager{
		db:              db,
		hasDB:           true,
		activePenalties: make(map[string][]PlayerPenalty),
		wordFilters:     make([]WordFilterEntry, 0),
		messageHistory:  make(map[string][]time.Time),
	}
}

// TestAddPenalty_DBFailureReturnsError verifies AddPenalty surfaces a DB write
// failure (so cmdBan/cmdMute can warn the admin) while still applying the
// penalty in memory. Regression guard for #45 (silently swallowed DB errors).
func TestAddPenalty_DBFailureReturnsError(t *testing.T) {
	m := newClosedDBManager(t)
	err := m.AddPenalty(PlayerPenalty{
		PlayerName:  "villain",
		PenaltyType: ActionBan,
		IssuedAt:    time.Now(),
	})
	if err == nil {
		t.Fatal("expected error when DB write fails, got nil")
	}
	if got := len(m.GetPlayerPenalties("villain")); got != 1 {
		t.Errorf("penalty should still be applied in memory on DB failure, got %d", got)
	}
}

// TestAddWordFilter_DBFailureReturnsError verifies AddWordFilter surfaces a DB
// write failure while keeping the filter active in memory.
func TestAddWordFilter_DBFailureReturnsError(t *testing.T) {
	m := newClosedDBManager(t)
	err := m.AddWordFilter("badword", false, "censor", "admin")
	if err == nil {
		t.Fatal("expected error when DB write fails, got nil")
	}
	if got := len(m.GetWordFilters()); got != 1 {
		t.Errorf("filter should still be active in memory on DB failure, got %d", got)
	}
}

// TestAddReport_DBFailureReturnsError verifies AddReport surfaces a DB write
// failure so the report command can warn admins.
func TestAddReport_DBFailureReturnsError(t *testing.T) {
	m := newClosedDBManager(t)
	err := m.AddReport(AbuseReport{
		Reporter:   "alice",
		Target:     "bob",
		ReportType: ReportTypeHarassment,
		Timestamp:  time.Now(),
		Status:     ReportStatusPending,
	})
	if err == nil {
		t.Fatal("expected error when DB write fails, got nil")
	}
}

// TestRemoveWordFilter_DBFailureKeepsMemoryEntry verifies RemoveWordFilter
// preserves the in-memory entry when the DB delete fails, keeping the slice in
// sync with the database so the filter does not reappear after a restart.
func TestRemoveWordFilter_DBFailureKeepsMemoryEntry(t *testing.T) {
	m := newClosedDBManager(t)
	m.wordFilters = []WordFilterEntry{
		{ID: 7, Pattern: "badword", Action: FilterActionCensor},
	}

	m.RemoveWordFilter(7)

	filters := m.GetWordFilters()
	if len(filters) != 1 {
		t.Fatalf("expected filter to remain in memory on DB failure, got %d filter(s)", len(filters))
	}
	if filters[0].ID != 7 {
		t.Errorf("remaining filter ID = %d, want 7", filters[0].ID)
	}
}

// TestRemoveWordFilter_NoDBRemovesMemoryEntry confirms the no-DB path removes
// the in-memory entry (there is no DB row to stay in sync with).
func TestRemoveWordFilter_NoDBRemovesMemoryEntry(t *testing.T) {
	m := newMemoryManager()
	m.wordFilters = []WordFilterEntry{
		{ID: 7, Pattern: "badword", Action: FilterActionCensor},
	}

	m.RemoveWordFilter(7)

	if got := len(m.GetWordFilters()); got != 0 {
		t.Errorf("expected filter removed from memory, got %d filter(s)", got)
	}
}

func TestRemoveWordFilterWaitsForPendingInsert(t *testing.T) {
	m := newModerationManager(t, "sqlite://"+filepath.Join(t.TempDir(), "pending-remove.db"))
	pattern := uniqueModerationName("pendingremove")
	previousInsert := insertWordFilterRow
	insertEntered := make(chan struct{})
	releaseInsert := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseInsert) }) }
	insertWordFilterRow = func(manager *Manager, pattern string, isRegex bool, action FilterAction, createdBy string) (int, error) {
		close(insertEntered)
		<-releaseInsert
		return previousInsert(manager, pattern, isRegex, action, createdBy)
	}

	var workers sync.WaitGroup
	addDone := make(chan error, 1)
	workers.Go(func() {
		addDone <- m.AddWordFilter(pattern, false, "censor", "admin")
	})
	removeDone := make(chan struct{})
	t.Cleanup(func() {
		release()
		done := make(chan struct{})
		go func() {
			workers.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("word-filter workers did not finish during cleanup")
		}
		insertWordFilterRow = previousInsert
	})
	select {
	case <-insertEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("word-filter insert did not reach the persistence boundary")
	}
	filters := m.GetWordFilters()
	if len(filters) != 1 || filters[0].Pattern != pattern {
		t.Fatalf("pending in-memory filters = %+v", filters)
	}
	filterID := filters[0].ID
	workers.Go(func() {
		m.RemoveWordFilter(filterID)
		close(removeDone)
	})

	removedDuringInsert := false
	select {
	case <-removeDone:
		removedDuringInsert = true
	case <-time.After(100 * time.Millisecond):
	}
	release()
	if err := <-addDone; err != nil {
		t.Fatalf("AddWordFilter: %v", err)
	}
	if !removedDuringInsert {
		select {
		case <-removeDone:
		case <-time.After(3 * time.Second):
			t.Fatal("RemoveWordFilter did not finish after the insert")
		}
	}
	var rows int
	if err := m.queryRow(`SELECT COUNT(*) FROM word_filters WHERE pattern = ?`, pattern).Scan(&rows); err != nil {
		t.Fatalf("count persisted word filters: %v", err)
	}
	if rows != 0 {
		t.Fatalf("removed pending filter still has %d database row(s)", rows)
	}
}

// TestAddPenalty_NoDBReturnsNil confirms the no-DB path reports success.
func TestAddPenalty_NoDBReturnsNil(t *testing.T) {
	m := newMemoryManager()
	t.Cleanup(m.Close)
	if err := m.AddPenalty(PlayerPenalty{
		PlayerName:  "villain",
		PenaltyType: ActionMute,
		IssuedAt:    time.Now(),
	}); err != nil {
		t.Errorf("AddPenalty with no DB should return nil, got %v", err)
	}
}
