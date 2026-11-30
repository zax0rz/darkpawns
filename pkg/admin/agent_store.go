package admin

// Retention caps for the persistent admin store (L2-025/035).
import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// AgentStatus represents the status of an AI agent.
type AgentStatus struct {
	AgentID     string    `json:"agent_id"`
	Name        string    `json:"name"`
	Status      string    `json:"status"` // "active", "idle", "error"
	LastRun     time.Time `json:"last_run"`
	Model       string    `json:"model"`
	Description string    `json:"description"`
}

// Finding represents a code review finding from Reek or Daeron.
type Finding struct {
	ID            int       `json:"id"`
	Source        string    `json:"source"`   // "reek" or "daeron"
	Severity      string    `json:"severity"` // "critical", "high", "medium", "low"
	Status        string    `json:"status"`   // "open", "confirmed", "rejected", "fixed"
	Title         string    `json:"title"`
	File          string    `json:"file"`
	Line          int       `json:"line"`
	Description   string    `json:"description"`
	LinearIssueID string    `json:"linear_issue_id,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// TriageSummary represents a daily triage summary.
type TriageSummary struct {
	ID        int       `json:"id"`
	Date      string    `json:"date"`
	Confirmed int       `json:"confirmed"`
	Rejected  int       `json:"rejected"`
	Pending   int       `json:"pending"`
	Summary   string    `json:"summary"`
	CreatedAt time.Time `json:"created_at"`
}

// storeJSON is the on-disk persistence format.
type storeJSON struct {
	Agents        map[string]*AgentStatus `json:"agents"`
	Findings      []Finding               `json:"findings"`
	Triages       []TriageSummary         `json:"triages"`
	NextFindingID int                     `json:"next_finding_id"`
	NextTriageID  int                     `json:"next_triage_id"`
}

// AgentStore is a store for agent statuses, findings, and triage summaries.
// Data is persisted to a JSON file on every mutation.
type AgentStore struct {
	mu            sync.RWMutex
	filePath      string
	agents        map[string]*AgentStatus
	findings      []Finding
	triages       []TriageSummary
	nextFindingID int
	nextTriageID  int
}

// defaultAgents returns the seeded agent defaults.
const (
	maxRetainedFindings        = 500
	maxRetainedTriageSummaries = 200
)

func defaultAgents() map[string]*AgentStatus {
	return map[string]*AgentStatus{
		"daeron": {
			AgentID:     "daeron",
			Name:        "Daeron",
			Status:      "idle",
			Model:       "mimo-v2.5-base",
			Description: "Loremaster — triage, verification, monitoring",
			LastRun:     time.Now(),
		},
		"reek": {
			AgentID:     "reek",
			Name:        "Reek",
			Status:      "idle",
			Model:       "deepseek-v4-flash",
			Description: "Code Crawler — nightly code review",
			LastRun:     time.Now(),
		},
	}
}

// NewAgentStore creates an AgentStore, loading from filePath if it exists.
// If the file doesn't exist, a fresh store with seeded defaults is created.
// An unreadable or corrupt file is moved aside (path + ".corrupt-<time>")
// with an error log, and a fresh store is created.
// It returns an error if the parent directory cannot be created, so callers
// fail loudly at boot instead of silently losing every subsequent Save
// (DP-1016).
func NewAgentStore(filePath string) (*AgentStore, error) {
	// Ensure parent directory exists
	dir := filepath.Dir(filePath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil { // #nosec G703 -- filePath is operator-set (ADMIN_STORE_PATH env), not request-derived
			return nil, fmt.Errorf("create agent store directory %q: %w", dir, err)
		}
	}

	s := &AgentStore{
		filePath: filePath,
	}

	data, err := os.ReadFile(filePath) // #nosec G703 -- filePath is operator-set (ADMIN_STORE_PATH env), not request-derived
	if err == nil {
		var sj storeJSON
		if err = json.Unmarshal(data, &sj); err == nil {
			s.agents = sj.Agents
			s.findings = sj.Findings
			s.triages = sj.Triages
			s.nextFindingID = sj.NextFindingID
			s.nextTriageID = sj.NextTriageID
			return s, nil
		}
		err = fmt.Errorf("decode: %w", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		// An unreadable or corrupt store must not stop the game from booting,
		// and must not be overwritten by the next Save. Move it aside, keep
		// its bytes for the operator, and start fresh. If it can't be moved,
		// refuse: starting fresh would destroy it.
		aside := filePath + ".corrupt-" + time.Now().UTC().Format("20060102T150405.000000000Z")
		if renameErr := os.Rename(filePath, aside); renameErr != nil { // #nosec G703 -- operator-set path
			return nil, fmt.Errorf("agent store %q unusable (%w) and could not be moved aside: %w", filePath, err, renameErr)
		}
		slog.Error("admin agent store unusable; moved aside and starting fresh", "path", filePath, "moved_to", aside, "error", err)
	}

	// Fresh store with seeded defaults
	s.agents = defaultAgents()
	s.nextFindingID = 1
	s.nextTriageID = 1
	return s, nil
}

// GetAgents returns all agent statuses.
func (s *AgentStore) GetAgents() []*AgentStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Value copies: callers encode these after the lock is released, so a
	// live pointer would race concurrent updates (VULN-031).
	result := make([]*AgentStatus, 0, len(s.agents))
	for _, a := range s.agents {
		copyA := *a
		result = append(result, &copyA)
	}
	return result
}

// UpdateAgentStatus updates the status for a given agent and persists the store.
// The boolean indicates whether the agent was found. An error indicates the
// in-memory update succeeded but persistence failed.
func (s *AgentStore) UpdateAgentStatus(agentID, status string) (*AgentStatus, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	agent, ok := s.agents[agentID]
	if !ok {
		return nil, false, nil
	}
	agent.Status = status
	agent.LastRun = time.Now()
	updated := *agent // copy: the caller serializes after unlock (VULN-031)
	return &updated, true, s.save()
}

// GetFindings returns findings, optionally filtered.
func (s *AgentStore) GetFindings(status, severity, source string) []Finding {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]Finding, 0, len(s.findings))
	for i := range s.findings {
		f := &s.findings[i]
		if status != "" && f.Status != status {
			continue
		}
		if severity != "" && f.Severity != severity {
			continue
		}
		if source != "" && f.Source != source {
			continue
		}
		result = append(result, *f)
	}
	return result
}

// AddFinding adds a new finding and returns it with its assigned ID.
// An error indicates the finding was recorded in memory but persistence failed.
func (s *AgentStore) AddFinding(source, severity, title, file string, line int, description string) (Finding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	f := Finding{
		ID:          s.nextFindingID,
		Source:      source,
		Severity:    severity,
		Status:      "open",
		Title:       title,
		File:        file,
		Line:        line,
		Description: description,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	// L2-025: builder findings are persistent state; cap the retained list,
	// dropping the oldest when full.
	if len(s.findings) >= maxRetainedFindings {
		s.findings = s.findings[len(s.findings)-maxRetainedFindings+1:]
	}
	s.findings = append(s.findings, f)
	s.nextFindingID++
	return f, s.save()
}

// UpdateFindingStatus updates the status of a finding by ID and persists the store.
func (s *AgentStore) UpdateFindingStatus(id int, status string) (*Finding, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.findings {
		if s.findings[i].ID == id {
			s.findings[i].Status = status
			s.findings[i].UpdatedAt = time.Now()
			updated := s.findings[i] // copy: caller serializes after unlock (VULN-031)
			return &updated, true, s.save()
		}
	}
	return nil, false, nil
}

// UpdateFinding updates both the status and linear_issue_id of a finding by ID.
func (s *AgentStore) UpdateFinding(id int, status, linearIssueID string) (*Finding, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.findings {
		if s.findings[i].ID == id {
			if status != "" {
				s.findings[i].Status = status
			}
			if linearIssueID != "" {
				s.findings[i].LinearIssueID = linearIssueID
			}
			s.findings[i].UpdatedAt = time.Now()
			updated := s.findings[i] // copy: caller serializes after unlock (VULN-031)
			return &updated, true, s.save()
		}
	}
	return nil, false, nil
}

// GetTriageSummaries returns all triage summaries.
func (s *AgentStore) GetTriageSummaries() []TriageSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]TriageSummary, len(s.triages))
	copy(result, s.triages)
	return result
}

// AddTriageSummary adds a new triage summary.
// An error indicates the summary was recorded in memory but persistence failed.
func (s *AgentStore) AddTriageSummary(date, summary string, confirmed, rejected, pending int) (TriageSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	t := TriageSummary{
		ID:        s.nextTriageID,
		Date:      date,
		Confirmed: confirmed,
		Rejected:  rejected,
		Pending:   pending,
		Summary:   summary,
		CreatedAt: time.Now(),
	}
	// L2-035: triage summaries are persistent state; cap the retained list.
	if len(s.triages) >= maxRetainedTriageSummaries {
		s.triages = s.triages[len(s.triages)-maxRetainedTriageSummaries+1:]
	}
	s.triages = append(s.triages, t)
	s.nextTriageID++
	return t, s.save()
}

// save writes the store to disk. Caller must hold s.mu (at least a write lock).
func (s *AgentStore) save() error {
	sj := storeJSON{
		Agents:        s.agents,
		Findings:      s.findings,
		Triages:       s.triages,
		NextFindingID: s.nextFindingID,
		NextTriageID:  s.nextTriageID,
	}

	data, err := json.MarshalIndent(sj, "", "  ")
	if err != nil {
		return err
	}

	tmp := s.filePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil { // #nosec G703 -- filePath is operator-set (ADMIN_STORE_PATH env), not request-derived
		return err
	}
	return os.Rename(tmp, s.filePath) // #nosec G703 -- filePath is operator-set (ADMIN_STORE_PATH env), not request-derived
}
