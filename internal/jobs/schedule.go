package jobs

import (
	"strings"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/safe"
)

// The scheduler starts triage jobs at the times of their cron expression (local time) while the
// app runs on a desktop. A slot missed while the Mac slept or MailCove was closed runs once on
// the next check, not once per missed slot. A slot that finds a scan or run busy waits for the
// next check. Phones have no scheduler: they cannot keep to times in the background.

const (
	schedulerStartDelay = time.Minute // let the first sync settle
	schedulerTick       = 30 * time.Second
)

// ParseSchedule parses a five-field cron expression ("0 7,12,17 * * *").
func ParseSchedule(expr string) (cron.Schedule, error) {
	return cron.ParseStandard(strings.TrimSpace(expr))
}

// NextRuns returns the next n times expr fires after from (for the settings preview).
func NextRuns(expr string, from time.Time, n int) ([]time.Time, error) {
	sched, err := ParseSchedule(expr)
	if err != nil {
		return nil, err
	}
	out := make([]time.Time, 0, n)
	t := from
	for range n {
		t = sched.Next(t)
		if t.IsZero() {
			break
		}
		out = append(out, t)
	}
	return out, nil
}

// StartScheduler runs due triage jobs until the runner's context ends (desktops only).
func (r *Runner) StartScheduler() {
	if isMobile() {
		return
	}
	safe.Go("triage-scheduler", func() {
		select {
		case <-r.ctx.Done():
			return
		case <-time.After(schedulerStartDelay):
		}
		t := time.NewTicker(schedulerTick)
		defer t.Stop()
		for {
			r.checkSchedule(time.Now())
			select {
			case <-r.ctx.Done():
				return
			case <-t.C:
			}
		}
	})
}

// checkSchedule starts the first due job. It reports the started job's ID ("" if none).
func (r *Runner) checkSchedule(now time.Time) string {
	cfg := r.config()
	if !cfg.Features.Triage || !r.connected() {
		return ""
	}
	for _, job := range cfg.Mailbox.TriageJobs {
		if !job.Enabled {
			continue
		}
		if !dueJob(r, job, now) {
			continue
		}
		if _, err := r.StartJob(job.ID, "scheduled"); err != nil {
			// Busy or not possible now: the slot stays due and is tried on the next check.
			continue
		}
		_ = r.store.SetLastRun(job.ID, now)
		return job.ID
	}
	return ""
}

// dueJob reports whether job has a slot between its last run and now. A job that never ran
// starts counting now (no run right after it is switched on).
func dueJob(r *Runner, job config.TriageJob, now time.Time) bool {
	sched, err := ParseSchedule(job.Schedule)
	if err != nil {
		return false
	}
	last := r.store.LastRun(job.ID)
	if last.IsZero() {
		_ = r.store.SetLastRun(job.ID, now)
		return false
	}
	next := sched.Next(last)
	return !next.IsZero() && !now.Before(next)
}
