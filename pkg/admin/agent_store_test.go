package admin

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// tempStorePath returns a temp file path for a test store and a cleanup function.
func tempStorePath(t *testing.T) (string, func()) {
	t.Helper()
	dir := t.TempDir()
	return filepath.Join(dir, "admin_store.json"), func() {}
}

func TestAgentStore_New(t *testing.T) {
	path, _ := tempStorePath(t)
	store, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("NewAgentStore failed: %v", err)
	}
	agents := store.GetAgents()
	if len(agents) != 2 {
		t.Errorf("expected 2 agents (daeron, reek), got %d", len(agents))
	}
}

func TestAgentStore_InvalidJSONMovedAsideAndStartsFresh(t *testing.T) {
	path, _ := tempStorePath(t)
	want := []byte(`{"findings":[`)
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatalf("write malformed store: %v", err)
	}

	store, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("malformed store stopped startup: %v", err)
	}
	if len(store.GetAgents()) == 0 {
		t.Fatal("fresh store after a corrupt file has no seeded agents")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("corrupt store left in place where the next Save would overwrite it: %v", err)
	}
	aside, err := filepath.Glob(path + ".corrupt-*")
	if err != nil || len(aside) != 1 {
		t.Fatalf("want one moved-aside copy, got %v (%v)", aside, err)
	}
	got, err := os.ReadFile(aside[0])
	if err != nil {
		t.Fatalf("read moved-aside store: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("moved-aside store changed: got %q, want %q", got, want)
	}
}

func TestAgentStore_UpdateStatus(t *testing.T) {
	path, _ := tempStorePath(t)
	store, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("NewAgentStore failed: %v", err)
	}

	// Update daeron to "active"
	agent, ok, err := store.UpdateAgentStatus("daeron", "active")
	if err != nil {
		t.Fatalf("UpdateAgentStatus returned error: %v", err)
	}
	if !ok {
		t.Fatal("UpdateAgentStatus returned false for daeron")
	}
	if agent.Status != "active" {
		t.Errorf("status = %q, want %q", agent.Status, "active")
	}

	// Verify via GetAgents
	agents := store.GetAgents()
	found := false
	for _, a := range agents {
		if a.AgentID == "daeron" && a.Status == "active" {
			found = true
			break
		}
	}
	if !found {
		t.Error("daeron status not reflected in GetAgents")
	}
}

func TestAgentStore_UpdateStatusUnknown(t *testing.T) {
	path, _ := tempStorePath(t)
	store, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("NewAgentStore failed: %v", err)
	}
	_, ok, err := store.UpdateAgentStatus("nonexistent", "active")
	if err != nil {
		t.Fatalf("UpdateAgentStatus returned error: %v", err)
	}
	if ok {
		t.Error("UpdateAgentStatus should return false for unknown agent")
	}
}

func TestAgentStore_AddAndGetFindings(t *testing.T) {
	path, _ := tempStorePath(t)
	store, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("NewAgentStore failed: %v", err)
	}

	// Add findings
	f1, err := store.AddFinding("reek", "high", "nil panic", "handlers.go", 42, "potential nil dereference")
	if err != nil {
		t.Fatalf("AddFinding returned error: %v", err)
	}
	if f1.ID != 1 {
		t.Errorf("first finding ID = %d, want 1", f1.ID)
	}
	if f1.Status != "open" {
		t.Errorf("default status = %q, want %q", f1.Status, "open")
	}

	f2, err := store.AddFinding("daeron", "medium", "unused variable", "server.go", 10, "unused param")
	if err != nil {
		t.Fatalf("AddFinding returned error: %v", err)
	}
	if f2.ID != 2 {
		t.Errorf("second finding ID = %d, want 2", f2.ID)
	}

	// Get all findings — no filters
	all := store.GetFindings("", "", "")
	if len(all) != 2 {
		t.Errorf("GetFindings() returned %d, want 2", len(all))
	}
}

func TestAgentStore_FindingsFiltered(t *testing.T) {
	path, _ := tempStorePath(t)
	store, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("NewAgentStore failed: %v", err)
	}

	if _, err := store.AddFinding("reek", "critical", "CRIT-001", "panic.go", 1, "critical bug"); err != nil {
		t.Fatalf("AddFinding returned error: %v", err)
	}
	if _, err := store.AddFinding("reek", "high", "HIGH-001", "server.go", 2, "high bug"); err != nil {
		t.Fatalf("AddFinding returned error: %v", err)
	}
	if _, err := store.AddFinding("daeron", "low", "LOW-001", "config.go", 3, "low bug"); err != nil {
		t.Fatalf("AddFinding returned error: %v", err)
	}

	// Filter by severity
	highFindings := store.GetFindings("", "high", "")
	if len(highFindings) != 1 {
		t.Errorf("filter severity=high returned %d, want 1", len(highFindings))
	}

	// Filter by source
	reekFindings := store.GetFindings("", "", "reek")
	if len(reekFindings) != 2 {
		t.Errorf("filter source=reek returned %d, want 2", len(reekFindings))
	}

	// Filter by status
	openFindings := store.GetFindings("open", "", "")
	if len(openFindings) != 3 {
		t.Errorf("filter status=open returned %d, want 3", len(openFindings))
	}
}

func TestAgentStore_UpdateFindingStatus(t *testing.T) {
	path, _ := tempStorePath(t)
	store, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("NewAgentStore failed: %v", err)
	}

	f, err := store.AddFinding("reek", "high", "test", "file.go", 1, "desc")
	if err != nil {
		t.Fatalf("AddFinding returned error: %v", err)
	}
	if f.ID != 1 {
		t.Fatalf("expected ID 1, got %d", f.ID)
	}

	// Update status to confirmed
	updated, ok, err := store.UpdateFindingStatus(1, "confirmed")
	if err != nil {
		t.Fatalf("UpdateFindingStatus returned error: %v", err)
	}
	if !ok {
		t.Fatal("UpdateFindingStatus returned false")
	}
	if updated.Status != "confirmed" {
		t.Errorf("status = %q, want %q", updated.Status, "confirmed")
	}

	// Verify filter
	confirmed := store.GetFindings("confirmed", "", "")
	if len(confirmed) != 1 {
		t.Errorf("found %d confirmed, want 1", len(confirmed))
	}

	// Update unknown ID
	_, ok, err = store.UpdateFindingStatus(999, "fixed")
	if err != nil {
		t.Fatalf("UpdateFindingStatus returned error: %v", err)
	}
	if ok {
		t.Error("UpdateFindingStatus for unknown ID should return false")
	}
}

func TestAgentStore_TriageSummaries(t *testing.T) {
	path, _ := tempStorePath(t)
	store, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("NewAgentStore failed: %v", err)
	}

	// Add summaries
	s1, err := store.AddTriageSummary("2026-05-01", "Good day", 5, 1, 2)
	if err != nil {
		t.Fatalf("AddTriageSummary returned error: %v", err)
	}
	if s1.ID != 1 {
		t.Errorf("first triage ID = %d, want 1", s1.ID)
	}

	s2, err := store.AddTriageSummary("2026-05-02", "Bad day", 2, 4, 0)
	if err != nil {
		t.Fatalf("AddTriageSummary returned error: %v", err)
	}
	if s2.ID != 2 {
		t.Errorf("second triage ID = %d, want 2", s2.ID)
	}

	summaries := store.GetTriageSummaries()
	if len(summaries) != 2 {
		t.Errorf("got %d summaries, want 2", len(summaries))
	}
	if summaries[0].Date != "2026-05-01" {
		t.Errorf("first summary date = %q, want %q", summaries[0].Date, "2026-05-01")
	}
}

func TestAgentStore_PersistenceFailureReturnsError(t *testing.T) {
	// Create a read-only directory so the atomic save cannot complete.
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod failed: %v", err)
	}
	defer os.Chmod(dir, 0o755) // best-effort cleanup

	path := filepath.Join(dir, "admin_store.json")
	store, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("NewAgentStore failed: %v", err)
	}

	if _, _, err := store.UpdateAgentStatus("daeron", "active"); err == nil {
		t.Error("UpdateAgentStatus expected persistence error, got nil")
	}
	if _, err := store.AddFinding("reek", "high", "test", "f.go", 1, "desc"); err == nil {
		t.Error("AddFinding expected persistence error, got nil")
	}
	if _, _, err := store.UpdateFindingStatus(1, "confirmed"); err == nil {
		t.Error("UpdateFindingStatus expected persistence error, got nil")
	}
	if _, err := store.AddTriageSummary("2026-05-14", "test", 1, 0, 0); err == nil {
		t.Error("AddTriageSummary expected persistence error, got nil")
	}
}

func TestAgentStore_EmptyFindings(t *testing.T) {
	path, _ := tempStorePath(t)
	store, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("NewAgentStore failed: %v", err)
	}
	findings := store.GetFindings("", "", "")
	if len(findings) != 0 {
		t.Errorf("new store should have 0 findings, got %d", len(findings))
	}
}

func TestAgentStore_ThreadSafety(t *testing.T) {
	path, _ := tempStorePath(t)
	store, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("NewAgentStore failed: %v", err)
	}

	done := make(chan bool)
	go func() {
		for i := range 50 {
			if _, err := store.AddFinding("reek", "high", "test", "f.go", i, "desc"); err != nil {
				t.Errorf("AddFinding error: %v", err)
			}
			if _, _, err := store.UpdateFindingStatus(i+1, "confirmed"); err != nil {
				t.Errorf("UpdateFindingStatus error: %v", err)
			}
		}
		done <- true
	}()

	go func() {
		for range 50 {
			store.GetFindings("", "", "")
			store.GetAgents()
			if _, _, err := store.UpdateAgentStatus("daeron", "active"); err != nil {
				t.Errorf("UpdateAgentStatus error: %v", err)
			}
		}
		done <- true
	}()

	<-done
	<-done

	// Should have 50 findings (2 pre-seeded + 50 new)
	findings := store.GetFindings("", "", "")
	if len(findings) != 50 {
		t.Errorf("expected 50 findings, got %d (race)", len(findings))
	}
}

// TestAgentStore_NewAgentStore_MkdirAllError guards DP-1016: NewAgentStore
// previously logged but ignored the os.MkdirAll error and returned a store
// anyway, so every later Save silently failed. With a file where a directory
// is expected in the path, MkdirAll must fail and the error must propagate.
func TestAgentStore_NewAgentStore_MkdirAllError(t *testing.T) {
	dir := t.TempDir()
	// Create a regular file where a directory would need to be created.
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("create blocker: %v", err)
	}
	// MkdirAll needs to create "blocker/sub" but "blocker" is a file.
	path := filepath.Join(blocker, "sub", "admin_store.json")

	store, err := NewAgentStore(path)
	if err == nil {
		t.Fatal("expected error when MkdirAll fails, got nil")
	}
	if store != nil {
		t.Errorf("expected nil store on error, got %T", store)
	}
}

// TestAgentStore_RoundTrip verifies the happy path: NewAgentStore succeeds,
// and a Save followed by a reload round-trips the data.
func TestAgentStore_RoundTrip(t *testing.T) {
	path, _ := tempStorePath(t)
	store, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("NewAgentStore failed: %v", err)
	}

	if _, err := store.AddFinding("reek", "high", "roundtrip", "f.go", 1, "desc"); err != nil {
		t.Fatalf("AddFinding failed: %v", err)
	}

	// Reload from disk and confirm the finding persisted.
	reloaded, err := NewAgentStore(path)
	if err != nil {
		t.Fatalf("reload NewAgentStore failed: %v", err)
	}
	findings := reloaded.GetFindings("", "", "")
	if len(findings) != 1 || findings[0].Title != "roundtrip" {
		t.Errorf("reload round-trip failed: %+v", findings)
	}
}
