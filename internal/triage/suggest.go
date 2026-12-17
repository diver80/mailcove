package triage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Suggestion is what a scheduled triage job proposes for one inbox mail. The user accepts or
// dismisses it in the review list, or the job applied it itself (Decision "auto").
type Suggestion struct {
	Action     string  `json:"action"` // config.TriageAct…
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason,omitempty"`
	// SnoozeUntil is the RFC 3339 time a "snooze" suggestion wakes the mail.
	SnoozeUntil string `json:"snoozeUntil,omitempty"`
	// Protected names why the job never applies this mail's action itself ("contact",
	// "own_thread", "invite", "encrypted", "flagged"); the user can still accept it.
	Protected string `json:"protected,omitempty"`
	Decision  string `json:"decision"` // Decision…
	DecidedAt string `json:"decidedAt,omitempty"`
	RunID     string `json:"runId,omitempty"`
	JobID     string `json:"jobId,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	// HeaderMessageID is the RFC Message-ID captured when the suggestion was made, so manual accept
	// guards against resynced local IDs just like automatic runs do.
	HeaderMessageID string `json:"headerMessageId,omitempty"`
	// Error is why applying the suggestion failed (Decision "failed").
	Error string `json:"error,omitempty"`
}

// Suggestion decisions.
const (
	DecisionPending   = "pending"
	DecisionAccepted  = "accepted"
	DecisionDismissed = "dismissed"
	DecisionAuto      = "auto"
	DecisionFailed    = "failed"
	DecisionUndone    = "undone"
)

// Open reports whether the suggestion still waits for the user.
func (s *Suggestion) Open() bool {
	return s != nil && (s.Decision == DecisionPending || s.Decision == DecisionFailed)
}

// RunItem is one action a run (or the user accepting suggestions) applied, with what is needed
// to undo it.
type RunItem struct {
	LocalID     string `json:"localId"`
	MessageID   string `json:"messageId,omitempty"` // RFC Message-ID
	AccountID   string `json:"accountId"`
	Subject     string `json:"subject,omitempty"`
	From        string `json:"from,omitempty"`
	Action      string `json:"action"`
	FromFolder  string `json:"fromFolder,omitempty"`
	ToFolder    string `json:"toFolder,omitempty"`
	WasUnread   bool   `json:"wasUnread,omitempty"`
	WasFlagged  bool   `json:"wasFlagged,omitempty"`
	Undone      bool   `json:"undone,omitempty"`
	AppliedAuto bool   `json:"auto,omitempty"`
}

// Run is one triage job run, or one "apply" of accepted suggestions.
type Run struct {
	ID         string    `json:"id"`
	JobID      string    `json:"jobId,omitempty"`
	JobName    string    `json:"jobName,omitempty"`
	Reason     string    `json:"reason"` // "scheduled", "manual", "accept"
	StartedAt  string    `json:"startedAt"`
	FinishedAt string    `json:"finishedAt,omitempty"`
	Model      string    `json:"model,omitempty"`
	Scanned    int       `json:"scanned"`
	Suggested  int       `json:"suggested"`
	AICalls    int       `json:"aiCalls"`
	Applied    int       `json:"applied"`
	Failed     int       `json:"failed,omitempty"`
	Error      string    `json:"error,omitempty"`
	Items      []RunItem `json:"items,omitempty"`
	Undone     bool      `json:"undone,omitempty"`
}

// RunLog is the job state kept apart from the board: the last run per job (for the schedule)
// and the recent runs (for the review list and undo).
type RunLog struct {
	LastRun map[string]string `json:"lastRun"` // job ID -> RFC 3339 time of its last scheduled slot
	Runs    []Run             `json:"runs"`
	// NoAuto lists RFC Message-IDs whose applied action the user undid (-> RFC 3339 time): jobs
	// never apply anything to them on their own again; they only suggest.
	NoAuto map[string]string `json:"noAuto,omitempty"`
}

const noAutoRetention = 120 * 24 * time.Hour

// AddNoAuto records mails jobs must not act on by themselves any more.
func (s *Store) AddNoAuto(messageIDs []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	log, err := s.loadRunsLocked()
	if err != nil {
		return err
	}
	if log.NoAuto == nil {
		log.NoAuto = map[string]string{}
	}
	now := time.Now()
	for id, at := range log.NoAuto {
		if t, err := time.Parse(time.RFC3339, at); err != nil || now.Sub(t) > noAutoRetention {
			delete(log.NoAuto, id)
		}
	}
	for _, id := range messageIDs {
		if id = strings.Trim(strings.TrimSpace(id), "<>"); id != "" {
			log.NoAuto[id] = now.UTC().Format(time.RFC3339)
		}
	}
	return s.writeRunsLocked(log)
}

const maxRuns = 40

func (s *Store) runsPath() string { return filepath.Join(s.dir, "triage-runs.json") }

func (s *Store) loadRunsLocked() (RunLog, error) {
	log := RunLog{LastRun: map[string]string{}}
	data, err := os.ReadFile(s.runsPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return log, nil
		}
		return log, err
	}
	if json.Unmarshal(data, &log) != nil {
		return RunLog{LastRun: map[string]string{}}, nil
	}
	if log.LastRun == nil {
		log.LastRun = map[string]string{}
	}
	return log, nil
}

func (s *Store) writeRunsLocked(log RunLog) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	if len(log.Runs) > maxRuns {
		log.Runs = log.Runs[len(log.Runs)-maxRuns:]
	}
	return writeAtomicJSON(s.runsPath(), log)
}

// LoadRuns returns the run log.
func (s *Store) LoadRuns() (RunLog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadRunsLocked()
}

// LastRun returns when job last had its scheduled slot (zero if never).
func (s *Store) LastRun(jobID string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	log, _ := s.loadRunsLocked()
	t, _ := time.Parse(time.RFC3339, log.LastRun[jobID])
	return t
}

// SetLastRun records the scheduled slot job last ran for.
func (s *Store) SetLastRun(jobID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	log, err := s.loadRunsLocked()
	if err != nil {
		return err
	}
	log.LastRun[jobID] = at.UTC().Format(time.RFC3339)
	return s.writeRunsLocked(log)
}

// SaveRun adds or replaces (by ID) a run.
func (s *Store) SaveRun(run Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	log, err := s.loadRunsLocked()
	if err != nil {
		return err
	}
	for i := range log.Runs {
		if log.Runs[i].ID == run.ID {
			log.Runs[i] = run
			return s.writeRunsLocked(log)
		}
	}
	log.Runs = append(log.Runs, run)
	sort.SliceStable(log.Runs, func(i, j int) bool { return log.Runs[i].StartedAt < log.Runs[j].StartedAt })
	return s.writeRunsLocked(log)
}

// UpdateRun changes a stored run in place; it reports false when there is no run with that ID.
func (s *Store) UpdateRun(id string, fn func(*Run)) (Run, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	log, err := s.loadRunsLocked()
	if err != nil {
		return Run{}, false, err
	}
	for i := range log.Runs {
		if log.Runs[i].ID == id {
			fn(&log.Runs[i])
			return log.Runs[i], true, s.writeRunsLocked(log)
		}
	}
	return Run{}, false, nil
}

// SetSuggestions stores suggestions for classified mails (by local message ID). Mails without a
// classification yet are skipped.
func (s *Store) SetSuggestions(sugs map[string]Suggestion) (State, error) {
	return s.UpdateSuggestions(func(id string, c *Classification) bool {
		sg, ok := sugs[id]
		if !ok {
			return false
		}
		c.Suggestion = &sg
		return true
	})
}

// UpdateSuggestions calls fn for every classification; fn reports whether it changed one.
func (s *Store) UpdateSuggestions(fn func(id string, c *Classification) bool) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.loadLocked()
	if err != nil {
		return st, err
	}
	changed := false
	for id, c := range st.Classifications {
		if fn(id, &c) {
			st.Classifications[id] = c
			changed = true
		}
	}
	if !changed {
		return st, nil
	}
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return st, s.writeLocked(st)
}

// SetDecision records the user's or a run's decision on the suggestions of ids.
func (s *Store) SetDecision(ids []string, decision, errText string) (State, error) {
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return s.UpdateSuggestions(func(id string, c *Classification) bool {
		if !want[id] || c.Suggestion == nil {
			return false
		}
		c.Suggestion.Decision = decision
		c.Suggestion.DecidedAt = now
		c.Suggestion.Error = errText
		return true
	})
}

// SetTodo puts mails on (or takes them off) the board's action column, as a to-do.
func (s *Store) SetTodo(ids []string, todo bool) (State, error) {
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	return s.UpdateSuggestions(func(id string, c *Classification) bool {
		if !want[id] {
			return false
		}
		if todo {
			c.KanbanColumn, c.PinnedColumn, c.NeedsAttention = "action", true, true
		} else {
			c.PinnedColumn = false
			c.KanbanColumn = BucketToKanban(c.Bucket, false)
		}
		return true
	})
}

// PendingSuggestions counts the suggestions that wait for the user.
func PendingSuggestions(st State) int {
	n := 0
	for _, c := range st.Classifications {
		if c.Suggestion.Open() && c.Suggestion.Action != "" && c.Suggestion.Action != "keep" {
			n++
		}
	}
	return n
}
