package audit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestAuditLogger_CloseReturnsError(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "audit.log")

	logger, err := NewAuditLogger(path)
	if err != nil {
		t.Fatalf("NewAuditLogger failed: %v", err)
	}

	if err := logger.Close(); err != nil {
		t.Fatalf("Close returned unexpected error: %v", err)
	}

	// Second close should return an error because the file is already closed.
	if err := logger.Close(); err == nil {
		t.Error("expected error on second Close, got nil")
	}
}

func TestAuditLogger_CloseClosesAfterSyncFailure(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("create pipe: %v", err)
	}
	defer reader.Close()
	defer writer.Close()

	if err := writer.Sync(); err == nil {
		t.Skip("this platform can sync a pipe")
	}

	logger := &AuditLogger{file: writer}
	if err := logger.Close(); err == nil {
		t.Fatal("Close should return the sync error")
	}
	if _, err := writer.Stat(); err == nil {
		t.Fatal("Close left the file descriptor open after Sync failed")
	}
}

// closeGlobalLogger closes and clears the package logger when the test ends.
// Windows can't delete the test's directory while the log is open.
func closeGlobalLogger(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		loggerMu.Lock()
		defer loggerMu.Unlock()
		if globalLogger != nil {
			_ = globalLogger.Close()
			globalLogger = nil
		}
	})
}

func TestAuditInit_RepeatedCalls(t *testing.T) {
	tmpDir := t.TempDir()
	closeGlobalLogger(t)
	first := filepath.Join(tmpDir, "audit1.log")
	second := filepath.Join(tmpDir, "audit2.log")

	if err := Init(first); err != nil {
		t.Fatalf("first Init failed: %v", err)
	}

	LogEvent(AuditEvent{EventType: "test", Action: "first", Success: true})

	if err := Init(second); err != nil {
		t.Fatalf("second Init failed: %v", err)
	}

	LogEvent(AuditEvent{EventType: "test", Action: "second", Success: true})

	// Verify the second file received its event.
	data, err := os.ReadFile(second)
	if err != nil {
		t.Fatalf("read second audit log: %v", err)
	}
	if !bytes.Contains(data, []byte(`"action":"second"`)) {
		t.Errorf("second audit log missing expected event: %s", data)
	}
}

func TestAuditInit_FailedReplacementKeepsCurrentLogger(t *testing.T) {
	tmpDir := t.TempDir()
	first := filepath.Join(tmpDir, "audit.log")
	if err := Init(first); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() {
		loggerMu.Lock()
		if globalLogger != nil {
			_ = globalLogger.Close()
			globalLogger = nil
		}
		loggerMu.Unlock()
	})

	if err := Init(filepath.Join(tmpDir, "invalid..log")); err == nil {
		t.Fatal("Init accepted an invalid replacement path")
	}
	LogEvent(AuditEvent{EventType: "test", Action: "after failed replacement", Success: true})

	data, err := os.ReadFile(first)
	if err != nil {
		t.Fatalf("read existing audit log: %v", err)
	}
	if !bytes.Contains(data, []byte(`"action":"after failed replacement"`)) {
		t.Fatalf("current logger stopped recording after replacement failure: %s", data)
	}
}

func TestAuditInit_ConcurrentLogEvent(t *testing.T) {
	tmpDir := t.TempDir()
	closeGlobalLogger(t)
	first := filepath.Join(tmpDir, "audit1.log")
	second := filepath.Join(tmpDir, "audit2.log")

	if err := Init(first); err != nil {
		t.Fatalf("first Init failed: %v", err)
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// Goroutine continuously logging events.
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				LogEvent(AuditEvent{EventType: "test", Action: "concurrent", Success: true})
			}
		}
	})

	// Re-initialize from the main goroutine while logging is active.
	if err := Init(second); err != nil {
		close(stop)
		wg.Wait()
		t.Fatalf("second Init failed: %v", err)
	}

	close(stop)
	wg.Wait()
}

func TestAuditLogger_ConcurrentWriteProducesValidJSON(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "audit.log")

	logger, err := NewAuditLogger(path)
	if err != nil {
		t.Fatalf("NewAuditLogger failed: %v", err)
	}

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			for range 50 {
				logger.Log(AuditEvent{
					EventType: "test",
					Action:    "concurrent_write",
					Details:   strings.Repeat("x", 1000),
					Success:   true,
				})
			}
		})
	}
	wg.Wait()

	if err := logger.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open audit log: %v", err)
	}
	defer f.Close()

	count := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var e AuditEvent
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			t.Fatalf("invalid JSON line: %v", err)
		}
		count++
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan audit log: %v", err)
	}
	if count != 500 {
		t.Errorf("expected 500 events, got %d", count)
	}
}

func TestNewAuditLogger_PathTraversalRejected(t *testing.T) {
	for _, p := range []string{"/foo/../../etc/passwd", "../../etc/passwd", "a/../../../etc/hosts"} {
		_, err := NewAuditLogger(p)
		if err == nil {
			t.Errorf("expected error for path %q", p)
		}
	}
}

// TestNewAuditLogger_CreatesMissingDirectory covers the fresh checkout: logs/ is
// gitignored, and O_CREATE on the file does not create it, so an install with no
// logs/ directory silently ran with the admin audit trail off.
func TestNewAuditLogger_CreatesMissingDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "audit.log")

	logger, err := NewAuditLogger(path)
	if err != nil {
		t.Fatalf("NewAuditLogger failed to create the log directory: %v", err)
	}
	if err := logger.Close(); err != nil {
		t.Fatalf("Close returned unexpected error: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat audit log: %v", err)
	}
	assertAuditLogMode(t, info)
}

func TestNewAuditLoggerSetsExistingFileMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	if err := os.WriteFile(path, []byte("existing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}

	logger, err := NewAuditLogger(path)
	if err != nil {
		t.Fatalf("NewAuditLogger failed: %v", err)
	}
	if err := logger.Close(); err != nil {
		t.Fatalf("Close returned unexpected error: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat audit log: %v", err)
	}
	assertAuditLogMode(t, info)
}

func assertAuditLogMode(t *testing.T, info os.FileInfo) {
	t.Helper()
	got := info.Mode().Perm()
	if runtime.GOOS == "windows" {
		// Windows exposes writable versus read-only in FileMode.Perm.
		if got&0o200 == 0 {
			t.Errorf("audit log mode = %o, want writable file mode", got)
		}
		return
	}
	if got != 0o600 {
		t.Errorf("audit log mode = %o, want 600", got)
	}
}

func TestLogEvent_SilentDropWhenUninitialized(t *testing.T) {
	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))

	// Reset global logger — prior tests may have called Init.
	loggerMu.Lock()
	globalLogger = nil
	loggerMu.Unlock()

	LogEvent(AuditEvent{EventType: "test", Action: "dropped", Success: true})

	if buf.Len() == 0 {
		t.Error("expected a log warning when globalLogger is nil")
	}
}

func TestAuditLogger_LogAndClose(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "audit.log")

	logger, err := NewAuditLogger(path)
	if err != nil {
		t.Fatalf("NewAuditLogger failed: %v", err)
	}

	logger.Log(AuditEvent{
		EventType: "test",
		Action:    "unit_test",
		Success:   true,
	})

	if err := logger.Close(); err != nil {
		t.Fatalf("Close returned unexpected error: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat audit log: %v", err)
	}
	if info.Size() == 0 {
		t.Error("expected audit log to contain data after Log and Close")
	}
}

// Init wires LogSecurityEvent (and every other package-level helper) to a
// real file. Production boot never called it until 2026-10, so security
// events were dropped while the admin panel's own logger looked healthy —
// this pins the global path end to end.
func TestInitRoutesGlobalSecurityEventsToFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	if err := Init(path); err != nil {
		t.Fatalf("Init: %v", err)
	}
	closeGlobalLogger(t)

	LogSecurityEvent("login_failed", "no stored password hash", "Tester", "10.0.0.1")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	if !strings.Contains(string(data), `"action":"login_failed"`) {
		t.Fatalf("event = %s, want a login_failed record", data)
	}
	if !strings.Contains(string(data), `"event_type":"security"`) {
		t.Fatalf("event = %s, want event_type security", data)
	}
	if strings.Contains(string(data), "10.0.0.1") {
		t.Fatalf("event = %s, want the IP hashed, not stored in the clear", data)
	}
}
