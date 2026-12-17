package config

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Actions a scheduled triage job can suggest for an inbox mail. "keep" means leave it alone.
const (
	TriageActRead    = "read"
	TriageActStar    = "star"
	TriageActTodo    = "todo"
	TriageActArchive = "archive"
	TriageActSnooze  = "snooze"
	TriageActTrash   = "trash"
	TriageActKeep    = "keep"
)

// TriageAutoActions are the actions a job may apply on its own, in the order the settings list
// them. "keep" needs no applying; deleting for good is never one of them.
var TriageAutoActions = []string{TriageActStar, TriageActTodo, TriageActRead, TriageActArchive, TriageActSnooze, TriageActTrash}

const (
	// DefaultTriageSchedule runs a job at 7:00, 12:00 and 17:00 local time.
	DefaultTriageSchedule = "0 7,12,17 * * *"
	// DefaultTriageMinConfidence is how sure the model must be before a job applies an action itself.
	DefaultTriageMinConfidence = 0.9
	// DefaultTriageMaxActions caps the actions one run applies itself.
	DefaultTriageMaxActions = 200
	maxTriageMaxActions     = 1000
)

// TriageJob is a scheduled triage run: it goes through the triage inboxes, suggests an action per
// mail (read, star, to-do, archive, snooze, trash or keep) and applies the actions listed in
// AutoActions itself when the model is sure enough. Everything else waits in the review list.
type TriageJob struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Enabled bool   `json:"enabled"`
	// Schedule is a five-field cron expression in local time ("0 7,12,17 * * *").
	Schedule string `json:"schedule"`
	// Provider is the AI backend for the run; an empty backend uses ai.classifier.
	Provider ProviderConfig `json:"provider"`
	// AutoActions lists the actions the job applies itself (empty: suggestions only).
	AutoActions []string `json:"autoActions,omitempty"`
	// MinConfidence (0.5–1) is the confidence an action needs before it is applied itself.
	MinConfidence float64 `json:"minConfidence,omitempty"`
	// MaxActions caps the actions one run applies itself; the rest stay suggestions.
	MaxActions int `json:"maxActions,omitempty"`
	// AwayUntil (YYYY-MM-DD, optional) is the last day the job acts on its own; after it, it only
	// suggests. It is also the "after the holidays" snooze target.
	AwayUntil string `json:"awayUntil,omitempty"`
}

// Auto reports whether the job may apply action itself on day now (local time).
func (j TriageJob) Auto(action string, now time.Time) bool {
	if !slices.Contains(j.AutoActions, action) {
		return false
	}
	if until, ok := j.AwayUntilDate(); ok {
		end := until.AddDate(0, 0, 1) // the whole last day
		if !now.Before(end) {
			return false
		}
	}
	return true
}

// AwayUntilDate parses AwayUntil as a local date.
func (j TriageJob) AwayUntilDate() (time.Time, bool) {
	s := strings.TrimSpace(j.AwayUntil)
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// DefaultTriageJob is the job the settings start with: suggestions only, three times a day.
func DefaultTriageJob() TriageJob {
	return TriageJob{
		ID:            "triage-default",
		Schedule:      DefaultTriageSchedule,
		MinConfidence: DefaultTriageMinConfidence,
		MaxActions:    DefaultTriageMaxActions,
	}
}

// ValidateTriageAwayUntil checks an optional YYYY-MM-DD date.
func ValidateTriageAwayUntil(s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if _, err := time.ParseInLocation("2006-01-02", s, time.Local); err != nil {
		return fmt.Errorf("invalid date %q (YYYY-MM-DD)", s)
	}
	return nil
}

func normalizeTriageJobs(jobs []TriageJob) []TriageJob {
	if len(jobs) == 0 {
		return nil
	}
	out := make([]TriageJob, 0, len(jobs))
	seen := map[string]bool{}
	for i, j := range jobs {
		j.ID = strings.TrimSpace(j.ID)
		if j.ID == "" {
			j.ID = fmt.Sprintf("triage-%d", i+1)
		}
		if seen[j.ID] {
			continue
		}
		seen[j.ID] = true
		j.Name = strings.TrimSpace(j.Name)
		j.Schedule = strings.Join(strings.Fields(j.Schedule), " ")
		if j.Schedule == "" {
			j.Schedule = DefaultTriageSchedule
		}
		j.Provider.Backend = strings.TrimSpace(j.Provider.Backend)
		j.Provider.Model = strings.TrimSpace(j.Provider.Model)
		j.Provider.Endpoint = strings.TrimSpace(j.Provider.Endpoint)
		var acts []string
		for _, a := range TriageAutoActions {
			if slices.Contains(j.AutoActions, a) {
				acts = append(acts, a)
			}
		}
		j.AutoActions = acts
		if j.MinConfidence <= 0 {
			j.MinConfidence = DefaultTriageMinConfidence
		}
		j.MinConfidence = min(max(j.MinConfidence, 0.5), 1)
		if j.MaxActions <= 0 {
			j.MaxActions = DefaultTriageMaxActions
		}
		j.MaxActions = min(j.MaxActions, maxTriageMaxActions)
		j.AwayUntil = strings.TrimSpace(j.AwayUntil)
		if ValidateTriageAwayUntil(j.AwayUntil) != nil {
			j.AwayUntil = ""
		}
		out = append(out, j)
	}
	return out
}
