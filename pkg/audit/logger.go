package audit

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// AuditEvent represents a single auditable action such as a login, security incident, or admin operation.
type AuditEvent struct {
	Timestamp time.Time `json:"timestamp"`
	EventType string    `json:"event_type"`
	User      string    `json:"user,omitempty"`
	IPAddress string    `json:"ip_address,omitempty"`
	Action    string    `json:"action"`
	Details   string    `json:"details,omitempty"`
	Success   bool      `json:"success"`
}

// AuditLogger writes structured audit events to an append-only file.
type AuditLogger struct {
	mu   sync.Mutex
	file *os.File
}

// NewAuditLogger opens (or creates) an audit log file with restrictive permissions.
func NewAuditLogger(filename string) (*AuditLogger, error) {
	if strings.Contains(filename, "..") {
		return nil, fmt.Errorf("invalid audit log path: %s", filename)
	}
	clean := filepath.Clean(filename)
	// O_CREATE creates the file, never the directory above it. logs/ is
	// gitignored, so a fresh checkout has no logs/ directory at all: the open
	// failed with ENOENT and every admin world edit went unrecorded. Create the
	// parent here rather than at the call site so any path a caller names works;
	// 0o750 because the directory holds nothing but this log.
	if dir := filepath.Dir(clean); dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("create audit log directory %s: %w", dir, err)
		}
	}
	file, err := os.OpenFile(clean, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	// OpenFile's mode applies only when creating the file. Reapply it so an
	// existing log follows the same permission setting.
	if err := file.Chmod(0o600); err != nil {
		return nil, errors.Join(fmt.Errorf("set audit log mode for %s: %w", clean, err), file.Close())
	}

	return &AuditLogger{file: file}, nil
}

// Log writes an AuditEvent to the log file, pseudonymising the IP address: a
// truncated, unsalted SHA-256 is pseudonymous, not anonymous.
// Filename returns the audit log's path for read-only views (the settings
// history). It reports an empty string before the file is opened.
func (a *AuditLogger) Filename() string {
	if a == nil || a.file == nil {
		return ""
	}
	return a.file.Name()
}

func (a *AuditLogger) Log(event AuditEvent) {
	event.Timestamp = time.Now()

	// Hash IP address for privacy
	if event.IPAddress != "" {
		h := sha256.Sum256([]byte(event.IPAddress))
		event.IPAddress = fmt.Sprintf("%x", h[:8]) // first 8 bytes (16 hex chars)
	}

	data, err := json.Marshal(event)
	if err != nil {
		slog.Error("Failed to marshal audit event", "error", err)
		return
	}

	a.mu.Lock()
	_, werr := a.file.Write(append(data, '\n'))
	if werr == nil {
		werr = a.file.Sync()
	}
	a.mu.Unlock()
	if werr != nil {
		slog.Error("audit log write/sync failed", "error", werr)
	}

	// Also log to console for important events
	if !event.Success || event.EventType == "security" {
		slog.Warn(
			"audit event",
			"event_type", event.EventType,
			"action", event.Action,
			"user", event.User,
			"ip_address", event.IPAddress,
		)
	}
}

// Close flushes and closes the underlying audit log file.
func (a *AuditLogger) Close() error {
	syncErr := a.file.Sync()
	if syncErr != nil {
		slog.Error("audit log sync on close failed", "error", syncErr)
	}
	closeErr := a.file.Close()
	if closeErr != nil {
		slog.Error("audit log close failed", "error", closeErr)
	}
	return errors.Join(syncErr, closeErr)
}

// Global audit logger instance
var (
	globalLogger *AuditLogger
	loggerMu     sync.RWMutex
)

// Initialize the global audit logger
func Init(filename string) error {
	loggerMu.Lock()
	defer loggerMu.Unlock()

	logger, err := NewAuditLogger(filename)
	if err != nil {
		return err
	}

	if globalLogger != nil {
		if err := globalLogger.Close(); err != nil {
			slog.Warn("audit logger close on re-init failed", "error", err)
		}
	}

	globalLogger = logger
	return nil
}

// Use installs an existing AuditLogger as the package-global logger — the
// handle-sharing counterpart to Init for callers that already constructed
// their own logger.
func Use(logger *AuditLogger) {
	loggerMu.Lock()
	defer loggerMu.Unlock()
	globalLogger = logger
}

// LogEvent logs an event using the global logger
func LogEvent(event AuditEvent) {
	loggerMu.RLock()
	defer loggerMu.RUnlock()

	if globalLogger != nil {
		globalLogger.Log(event)
	} else {
		slog.Warn("audit event dropped: globalLogger not initialized")
	}
}

// Convenience functions
// LogLoginAttempt records a login success or failure for auditing.
func LogLoginAttempt(user, ip string, success bool) {
	event := AuditEvent{
		EventType: "authentication",
		User:      user,
		IPAddress: ip,
		Action:    "login_attempt",
		Success:   success,
	}

	if !success {
		event.Details = "Failed login attempt"
	}

	LogEvent(event)
}

// LogSecurityEvent records a security-relevant event (e.g. rate limit exceeded, invalid token).
func LogSecurityEvent(action, details, user, ip string) {
	event := AuditEvent{
		EventType: "security",
		User:      user,
		IPAddress: ip,
		Action:    action,
		Details:   details,
		Success:   false, // Security events are typically about issues
	}

	LogEvent(event)
}

// LogAdminAction records an administrative action performed by a staff member.
func LogAdminAction(user, action, details string) {
	event := AuditEvent{
		EventType: "administration",
		User:      user,
		Action:    action,
		Details:   details,
		Success:   true,
	}

	LogEvent(event)
}
