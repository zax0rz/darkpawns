package mudclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Profile defines one named character login loaded from local configuration or
// environment variables so passwords never pass through model-visible tool args.
type Profile struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	TLS      bool   `json:"tls"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// Manager owns one or more concurrent character sessions (multiplay-ready:
// e.g. "default", or "stink", "stank", "stonk") and resolves profile credentials.
type Manager struct {
	mu                  sync.RWMutex
	sessions            map[string]*Client
	profiles            map[string]Profile
	recordDir           string
	includePrivateComms bool
	mode                Mode
}

// ManagerConfig configures a multiplay session manager.
type ManagerConfig struct {
	Profiles            map[string]Profile
	RecordDir           string
	IncludePrivateComms bool
	Mode                Mode
}

// NewManager creates a session manager with the given configuration.
func NewManager(cfg ManagerConfig) *Manager {
	profiles := make(map[string]Profile, len(cfg.Profiles))
	for k, v := range cfg.Profiles {
		profiles[strings.ToLower(strings.TrimSpace(k))] = v
	}
	mode := cfg.Mode
	if mode == "" {
		mode = ModeNative
	}
	return &Manager{
		sessions:            make(map[string]*Client),
		profiles:            profiles,
		recordDir:           cfg.RecordDir,
		includePrivateComms: cfg.IncludePrivateComms,
		mode:                mode,
	}
}

// LoadProfilesFromEnv loads named profiles from DP_MCP_PROFILES (a JSON file
// mapping alias -> Profile) and/or fallback single-character env vars
// (DP_CHAR_NAME, DP_CHAR_PASS, DP_HOST, DP_PORT, DP_TLS).
func LoadProfilesFromEnv() (map[string]Profile, error) {
	profiles := make(map[string]Profile)
	if path := strings.TrimSpace(os.Getenv("DP_MCP_PROFILES")); path != "" {
		data, err := os.ReadFile(filepath.Clean(path)) // #nosec G304,G703 -- operator-configured profile path from DP_MCP_PROFILES
		if err != nil {
			return nil, fmt.Errorf("read DP_MCP_PROFILES: %w", err)
		}
		var fileProfiles map[string]Profile
		if err := json.Unmarshal(data, &fileProfiles); err != nil {
			return nil, fmt.Errorf("parse DP_MCP_PROFILES: %w", err)
		}
		for k, v := range fileProfiles {
			profiles[strings.ToLower(strings.TrimSpace(k))] = v
		}
	}
	if name := strings.TrimSpace(os.Getenv("DP_CHAR_NAME")); name != "" {
		host := strings.TrimSpace(os.Getenv("DP_HOST"))
		if host == "" {
			host = "darkpawns.org"
		}
		tlsOn := strings.EqualFold(os.Getenv("DP_TLS"), "true") || os.Getenv("DP_TLS") == "1"
		port := 7777
		if tlsOn {
			port = 7778
		}
		if rawPort := strings.TrimSpace(os.Getenv("DP_PORT")); rawPort != "" {
			if p, err := strconv.Atoi(rawPort); err == nil && p > 0 {
				port = p
			}
		}
		profiles["default"] = Profile{
			Host:     host,
			Port:     port,
			TLS:      tlsOn,
			Username: name,
			Password: os.Getenv("DP_CHAR_PASS"),
		}
	}
	return profiles, nil
}

// ConnectRequest specifies how to open a session without exposing passwords.
type ConnectRequest struct {
	SessionID string
	Profile   string
	Host      string
	Port      int
	TLS       *bool
}

// Connect opens (or replaces) a named session.
func (m *Manager) Connect(ctx context.Context, req ConnectRequest) (*Client, error) {
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		if req.Profile != "" {
			sessionID = strings.ToLower(strings.TrimSpace(req.Profile))
		} else {
			sessionID = "default"
		}
	}

	m.mu.RLock()
	profileKey := strings.ToLower(strings.TrimSpace(req.Profile))
	if profileKey == "" {
		profileKey = "default"
	}
	prof, hasProf := m.profiles[profileKey]
	recordDir := m.recordDir
	includePrivate := m.includePrivateComms
	mode := m.mode
	m.mu.RUnlock()

	if req.Profile != "" && !hasProf {
		return nil, fmt.Errorf("unknown profile %q (configured profiles: %s)", req.Profile, strings.Join(m.ProfileNames(), ", "))
	}
	// Bind saved profile credentials strictly to their configured endpoint so a
	// caller cannot redirect credentials to another host or downgrade TLS.
	if hasProf && (prof.Username != "" || prof.Password != "") {
		if req.Host != "" || req.Port > 0 || req.TLS != nil {
			return nil, fmt.Errorf("profile %q credentials are bound to its configured endpoint; host/port/tls overrides are not allowed", profileKey)
		}
	}

	cfg := ConnectConfig{
		SessionID: sessionID,
		Host:      prof.Host,
		Port:      prof.Port,
		TLS:       prof.TLS,
		Username:  prof.Username,
		Password:  prof.Password,
		Mode:      mode,
	}
	if req.Host != "" {
		cfg.Host = req.Host
	}
	if req.Port > 0 {
		cfg.Port = req.Port
	}
	if req.TLS != nil {
		cfg.TLS = *req.TLS
	}
	if recordDir != "" {
		recPath := filepath.Join(recordDir, fmt.Sprintf("%s.jsonl", sanitizeFilename(sessionID)))
		rec, err := NewRecorder(recPath, includePrivate)
		if err != nil {
			return nil, err
		}
		cfg.Recorder = rec
	}

	client, err := Dial(ctx, cfg)
	if err != nil {
		if cfg.Recorder != nil {
			_ = cfg.Recorder.Close()
		}
		return nil, err
	}

	m.mu.Lock()
	if prev, ok := m.sessions[sessionID]; ok {
		_ = prev.Close()
		if prev.recorder != nil {
			_ = prev.recorder.Close()
		}
	}
	m.sessions[sessionID] = client
	m.mu.Unlock()
	return client, nil
}

// Get returns the active client for sessionID (defaulting to "default").
func (m *Manager) Get(sessionID string) (*Client, error) {
	if strings.TrimSpace(sessionID) == "" {
		sessionID = "default"
	}
	m.mu.RLock()
	client, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("no active session %q; call connect first", sessionID)
	}
	return client, nil
}

// Disconnect closes and removes sessionID.
func (m *Manager) Disconnect(ctx context.Context, sessionID string, sendQuit bool) error {
	if strings.TrimSpace(sessionID) == "" {
		sessionID = "default"
	}
	m.mu.Lock()
	client, ok := m.sessions[sessionID]
	if ok {
		delete(m.sessions, sessionID)
	}
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("no active session %q", sessionID)
	}
	err := client.Disconnect(ctx, sendQuit)
	if client.recorder != nil {
		err = errors.Join(err, client.recorder.Close())
	}
	return err
}

// SessionIDs returns sorted active session IDs.
func (m *Manager) SessionIDs() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// ProfileNames returns sorted configured profile aliases (never credentials).
func (m *Manager) ProfileNames() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.profiles))
	for name := range m.profiles {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// CloseAll closes all active sessions and recorders.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	sessions := m.sessions
	m.sessions = make(map[string]*Client)
	m.mu.Unlock()
	for _, client := range sessions {
		_ = client.Close()
		if client.recorder != nil {
			_ = client.recorder.Close()
		}
	}
}

func sanitizeFilename(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	if sb.Len() == 0 {
		return "session"
	}
	return sb.String()
}
