package jobs

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/safe"
	"github.com/diver80/mailcove/internal/signin"
	"github.com/diver80/mailcove/internal/triage"
)

// Scheduled triage jobs (config mailbox.triageJobs) go through the triage inboxes, suggest one
// action per mail and apply the ones the job may apply itself. The Stage-0 rules suggest for the
// mails they recognise (0 tokens); the rest goes to the job's model in batches. A mail keeps its
// suggestion, so later runs only look at new mails.

const (
	suggestTimeout = 3 * time.Minute // one batch; CLI backends can be slow
	applyTimeout   = 5 * time.Minute
	snoozeHour     = 8
)

// ErrJobNotFound is returned for an unknown job ID.
var ErrJobNotFound = errors.New("not_found:triage_job")

func isMobile() bool { return runtime.GOOS == "android" || runtime.GOOS == "ios" }

func findJob(cfg config.Config, id string) (config.TriageJob, bool) {
	for _, j := range cfg.Mailbox.TriageJobs {
		if id == "" || j.ID == id {
			return j, true
		}
	}
	return config.TriageJob{}, false
}

// JobName is the name activity entries and runs show for a job.
func JobName(j config.TriageJob) string {
	if n := strings.TrimSpace(j.Name); n != "" {
		return n
	}
	return "KI-Triage"
}

// StartJob starts a run of a triage job ("" = the first) in the background and returns the
// run's ID. Events: "triage.job.started", "triage.job.progress" ({runId, scanned, done, total}:
// mails read, and mails the model has checked out of those it gets), then "triage.job.finished"
// (data: triage.Run) or "triage.job.failed" ({runId, error}). It shares the scan's slot: one at a
// time.
func (r *Runner) StartJob(jobID, reason string) (string, error) {
	cfg := r.config()
	job, ok := findJob(cfg, jobID)
	if !ok {
		return "", ErrJobNotFound
	}
	if err := checkScan(cfg, ""); err != nil {
		return "", err
	}
	if !r.connected() {
		return "", ErrDisconnected
	}
	r.mu.Lock()
	if r.scanning {
		r.mu.Unlock()
		return "", ErrBusy
	}
	r.scanning = true
	r.mu.Unlock()

	runID := fmt.Sprintf("run-%d", time.Now().UnixMilli())
	r.publish("triage.job.started", map[string]any{"runId": runID, "jobId": job.ID, "reason": reason})
	go func() {
		var run triage.Run
		var err error
		if panicErr := safe.Run("triage-job", func() {
			run, err = r.RunJob(r.ctx, job, runID, reason)
		}); panicErr != nil && err == nil {
			err = panicErr
		}
		r.mu.Lock()
		r.scanning = false
		r.mu.Unlock()
		if err != nil {
			r.publish("triage.job.failed", map[string]any{"runId": runID, "error": err.Error()})
			return
		}
		r.publish("triage.job.finished", run)
	}()
	return runID, nil
}

// suggestItem is a mail waiting for the model, and where its result goes.
type suggestItem struct {
	idx int
	m   triage.MessageInput
}

// RunJob runs one job synchronously and stores its run.
func (r *Runner) RunJob(ctx context.Context, job config.TriageJob, runID, reason string) (triage.Run, error) {
	cfg := r.config()
	run := triage.Run{ID: runID, JobID: job.ID, JobName: JobName(job), Reason: reason, StartedAt: nowISO()}
	if err := checkScan(cfg, ""); err != nil {
		return run, err
	}
	var col collected
	params := map[string]any{"limit": cfg.Mailbox.ScanLimit, "days": cfg.Mailbox.ScanDays, "max": maxScanMessages, "protections": true}
	if err := r.call(ctx, collectTimeout, "host.triage.collect", params, &col); err != nil {
		return run, err
	}
	cfg = r.config()
	if err := checkScan(cfg, ""); err != nil {
		return run, err
	}
	if j, ok := findJob(cfg, job.ID); ok {
		job = j
	}
	if _, err := r.store.RetainAccounts(cfg.Mailbox); err != nil {
		return run, err
	}
	prev, _ := r.store.Load()
	now := time.Now()
	lang := cfg.Language

	var results []triage.Classification
	var pending []suggestItem
	byID := map[string]triage.MessageInput{}
	isRead := map[string]bool{}
	fresh := map[string]bool{} // suggestions made by this run
	for _, m := range col.Messages {
		if !cfg.Mailbox.TriageIncludes(m.AccountID) {
			continue
		}
		byID[m.ID] = m
		isRead[m.ID] = !m.Unread
		run.Scanned++
		base, matched := triage.EvaluateStage0(m, cfg.AI.SkipNewsletters)
		// The previous card of this very mail: same local key and the same RFC Message-ID. Every
		// mail of a conversation keeps its own card, so a new reply gets its own suggestion.
		p, hasPrev := prev.Classifications[m.ID]
		hasPrev = hasPrev && triage.SameMail(p, m.ThreadID, m.HeaderMessageID)
		var cls triage.Classification
		switch {
		case matched:
			cls = base
		case hasPrev:
			cls = p
			cls.MessageID, cls.AccountID, cls.Folder, cls.FolderID = m.ID, m.AccountID, m.Folder, m.FolderID
		default:
			cls = ai.ClassifyLocalWithBase(cfg.AI, m, base, "", "")
		}
		cls.HeaderMessageID = m.HeaderMessageID
		if hasPrev && p.Suggestion != nil {
			cls.Suggestion = p.Suggestion
			results = append(results, cls)
			continue
		}
		if m.Flagged {
			// Starred by the owner: the job leaves it alone.
			results = append(results, cls)
			continue
		}
		if matched {
			if act, conf := ai.SuggestFromBucket(base, m.Unread); act != config.TriageActKeep {
				cls.Suggestion = r.newSuggestion(job, runID, m, act, conf, localReason(lang, base.Bucket), "", now)
				fresh[m.ID] = true
			}
			results = append(results, cls)
			continue
		}
		if triage.HideSignIn(m).Subject == signin.Hidden {
			// The model sees no such mail, so it must not propose to file or trash it.
			results = append(results, cls)
			continue
		}
		pending = append(pending, suggestItem{idx: len(results), m: m})
		results = append(results, cls)
	}

	r.publish("triage.job.progress", map[string]any{"runId": runID, "scanned": run.Scanned, "done": 0, "total": len(pending)})
	if len(pending) > 0 {
		r.suggestWithModel(ctx, cfg, job, runID, lang, now, pending, results, fresh, &run)
	}
	for _, c := range results {
		if c.Suggestion != nil && fresh[c.MessageID] && c.Suggestion.Action != config.TriageActKeep {
			run.Suggested++
		}
	}
	if _, err := r.store.SaveScanBatch(results, isRead); err != nil {
		return run, err
	}

	// Apply what the job may apply itself. Phones never act on their own: the Mac does.
	if !cfg.Mailbox.ReadOnly && !isMobile() {
		log, _ := r.store.LoadRuns()
		var items []applyItem
		for _, c := range results {
			sg := c.Suggestion
			if sg == nil || !fresh[c.MessageID] || sg.Protected != "" || sg.Action == config.TriageActKeep {
				continue
			}
			if !job.Auto(sg.Action, now) || sg.Confidence < job.MinConfidence {
				continue
			}
			m := byID[c.MessageID]
			if _, undone := log.NoAuto[strings.Trim(m.HeaderMessageID, "<> ")]; undone {
				continue
			}
			if len(items) >= job.MaxActions {
				break
			}
			items = append(items, applyItem{ID: c.MessageID, ExpectedMessageID: m.HeaderMessageID, Action: sg.Action, SnoozeUntil: snoozeUnix(sg.SnoozeUntil, now), Auto: true})
		}
		if len(items) > 0 {
			items = r.dropStarredMeanwhile(ctx, items, &run)
		}
		if len(items) > 0 {
			runItems, failed, err := r.applySuggestions(ctx, runID, run.JobName, items, true)
			run.Items = runItems
			run.Applied = len(runItems)
			run.Failed = failed
			if err != nil && run.Error == "" {
				run.Error = err.Error()
			}
		}
	}
	run.FinishedAt = nowISO()
	if err := r.store.SaveRun(run); err != nil {
		return run, err
	}
	return run, nil
}

// suggestWithModel sends pending mails to the job's model in batches, within the scan's call budget.
func (r *Runner) suggestWithModel(ctx context.Context, cfg config.Config, job config.TriageJob, runID, lang string, now time.Time,
	pending []suggestItem, results []triage.Classification, fresh map[string]bool, run *triage.Run) {
	provider := ai.SuggestProvider(cfg.AI, job.Provider)
	if provider.Backend == "" {
		run.Error = "no_ai_provider"
		return
	}
	if ok, code := ai.BackendReady(cfg.AI, provider.Backend); !ok {
		run.Error = "ai_not_ready:" + code
		return
	}
	// Consent for the job provider's own endpoint (a remote Ollama is not local).
	if !ai.ConsentGivenFor(cfg.AI, provider) {
		run.Error = "ai_consent_missing"
		return
	}
	aiCfg := cfg.AI
	aiCfg.Language = lang
	opts := ai.SuggestOptions{Language: lang, Today: now.Format("2006-01-02"), AwayUntil: job.AwayUntil}
	for start := 0; start < len(pending); start += ai.SuggestBatchSize {
		if run.AICalls >= cfg.AI.MaxAICallsPerScan || ctx.Err() != nil {
			return
		}
		batch := pending[start:min(start+ai.SuggestBatchSize, len(pending))]
		inputs := make([]ai.SuggestInput, len(batch))
		refs := make(map[string]suggestItem, len(batch))
		for i, it := range batch {
			ref := fmt.Sprintf("m%d", i+1)
			refs[ref] = it
			in := ai.SuggestInput{Ref: ref, From: it.m.From, Subject: it.m.Subject, Date: it.m.Date, Unread: it.m.Unread,
				List: hasHeader(it.m.Headers, "list-unsubscribe") || hasHeader(it.m.Headers, "list-id"), Encrypted: it.m.Encrypted}
			if !it.m.Encrypted {
				// Encrypted mails go by sender and subject only (their body is never collected).
				in.Snippet = triage.PrepareSnippet(it.m.BodyText, 400)
				in.Attachments = it.m.Attachments
			}
			inputs[i] = in
		}
		run.AICalls++
		c, cancel := context.WithTimeout(ctx, suggestTimeout)
		outs, model, err := r.suggest(c, aiCfg, job.Provider, inputs, opts)
		cancel()
		if model != "" {
			run.Model = model
		}
		if err != nil {
			// The rest waits for the next run; one failing backend should not burn the budget.
			run.Error = "ai_error: " + err.Error()
			return
		}
		for _, o := range outs {
			it, ok := refs[o.Ref]
			if !ok {
				continue
			}
			cls := &results[it.idx]
			if !cls.PinnedColumn {
				bucket := triage.Bucket(o.Bucket)
				needs := bucket == triage.BucketAction || bucket == triage.BucketEvent || bucket == triage.BucketInvoice
				cls.Bucket, cls.Urgency, cls.NeedsAttention = bucket, o.Urgency, needs
				cls.KanbanColumn = triage.BucketToKanban(bucket, needs || it.m.Unread)
				triage.ApplyFolderKanbanColumn(cls, it.m.Folder)
			}
			if o.Summary != "" {
				cls.Summary, cls.SummaryKey = o.Summary, ""
			}
			cls.Stage, cls.Model = "stage1-llm", model
			cls.Suggestion = r.newSuggestion(job, runID, it.m, o.Action, o.Confidence, o.Reason, o.Snooze, now)
			fresh[it.m.ID] = true
		}
		r.publish("triage.job.progress", map[string]any{"runId": runID, "scanned": run.Scanned, "done": start + len(batch), "total": len(pending)})
	}
}

func hasHeader(h map[string]string, name string) bool {
	for k, v := range h {
		if strings.EqualFold(k, name) && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

// newSuggestion builds a pending suggestion, with the reason the job never applies it itself.
func (r *Runner) newSuggestion(job config.TriageJob, runID string, m triage.MessageInput, action string, conf float64, reason, snooze string, now time.Time) *triage.Suggestion {
	sg := &triage.Suggestion{Action: action, Confidence: conf, Reason: reason, Decision: triage.DecisionPending,
		RunID: runID, JobID: job.ID, CreatedAt: now.UTC().Format(time.RFC3339), HeaderMessageID: m.HeaderMessageID}
	switch {
	case m.Encrypted:
		sg.Protected = "encrypted"
	case m.Invite:
		sg.Protected = "invite"
	case m.OwnThread:
		sg.Protected = "own_thread"
	case m.KnownSender:
		sg.Protected = "contact"
	}
	if action == config.TriageActSnooze {
		sg.SnoozeUntil = SnoozeTime(snooze, job, now).UTC().Format(time.RFC3339)
	}
	return sg
}

// SnoozeTime is when a snooze suggestion wakes the mail: tomorrow, next Monday or the day after
// the job's away date, at 8:00 local time.
func SnoozeTime(kind string, job config.TriageJob, now time.Time) time.Time {
	day := time.Date(now.Year(), now.Month(), now.Day(), snoozeHour, 0, 0, 0, time.Local)
	switch kind {
	case "next_week":
		d := (8 - int(day.Weekday())) % 7
		if d == 0 {
			d = 7
		}
		return day.AddDate(0, 0, d)
	case "after_away":
		if until, ok := job.AwayUntilDate(); ok {
			t := time.Date(until.Year(), until.Month(), until.Day(), snoozeHour, 0, 0, 0, time.Local).AddDate(0, 0, 1)
			if t.After(now) {
				return t
			}
		}
	}
	return day.AddDate(0, 0, 1)
}

func snoozeUnix(rfc string, now time.Time) int64 {
	if t, err := time.Parse(time.RFC3339, rfc); err == nil && t.After(now) {
		return t.Unix()
	}
	return SnoozeTime("tomorrow", config.TriageJob{}, now).Unix()
}

func localReason(lang string, bucket triage.Bucket) string {
	de, en := "Lokale Regel", "Local rule"
	switch bucket {
	case triage.BucketNewsletter:
		de, en = "Newsletter / Mailingliste", "Newsletter / mailing list"
	case triage.BucketFYI:
		de, en = "Automatische Benachrichtigung", "Automated notification"
	case triage.BucketInvoice:
		de, en = "Rechnung / Beleg", "Invoice / receipt"
	}
	if lang == "en" {
		return en
	}
	return de
}

// applyItem mirrors the engine's TriageApplyItem.
type applyItem struct {
	ID                string `json:"id"`
	ExpectedMessageID string `json:"expectedMessageId,omitempty"`
	Action            string `json:"action"`
	SnoozeUntil       int64  `json:"snoozeUntil,omitempty"`
	// Auto marks an action the job applies on its own (not a click in the review list), so the
	// engine can refuse it when the owner starred the mail meanwhile.
	Auto bool `json:"auto,omitempty"`
}

type applyResult struct {
	ID         string `json:"id"`
	Action     string `json:"action"`
	OK         bool   `json:"ok"`
	Error      string `json:"error"`
	AccountID  string `json:"accountId"`
	MessageID  string `json:"messageId"`
	Subject    string `json:"subject"`
	From       string `json:"from"`
	FromFolder string `json:"fromFolder"`
	ToFolder   string `json:"toFolder"`
	WasUnread  bool   `json:"wasUnread"`
	WasFlagged bool   `json:"wasFlagged"`
}

// dropStarredMeanwhile removes auto actions for mails the owner starred while the model worked
// (a run can take minutes): a star always wins over the job. Their suggestions stay in the review
// list, marked protected. When the current state cannot be read, nothing is applied on its own.
func (r *Runner) dropStarredMeanwhile(ctx context.Context, items []applyItem, run *triage.Run) []applyItem {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	pres, err := r.SuggestionPresence(ctx, ids)
	if err != nil {
		if run.Error == "" {
			run.Error = "presence_check_failed: " + err.Error()
		}
		return nil
	}
	starred := map[string]bool{}
	keep := make([]applyItem, 0, len(items))
	for _, it := range items {
		if p, ok := pres[it.ID]; ok && p.Flagged {
			starred[it.ID] = true
			continue
		}
		keep = append(keep, it)
	}
	if len(starred) > 0 {
		ids := make([]string, 0, len(starred))
		for id := range starred {
			ids = append(ids, id)
		}
		r.markStarred(ids)
	}
	return keep
}

// markStarred marks the suggestions of ids as protected by the owner's star.
func (r *Runner) markStarred(ids []string) {
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	_, _ = r.store.UpdateSuggestions(func(id string, c *triage.Classification) bool {
		if !want[id] || c.Suggestion == nil || c.Suggestion.Protected != "" {
			return false
		}
		c.Suggestion.Protected = "flagged"
		return true
	})
}

// goneErrors mean the mail left the inbox meanwhile (the owner handled it): the suggestion is moot.
var goneErrors = map[string]bool{"not_found": true, "not_in_inbox": true, "message_changed": true}

// applySuggestions applies items in the engine, records the decisions and returns what was done.
func (r *Runner) applySuggestions(ctx context.Context, runID, jobName string, items []applyItem, auto bool) ([]triage.RunItem, int, error) {
	var res struct {
		Results []applyResult `json:"results"`
	}
	if err := r.call(ctx, applyTimeout, "host.triage.apply", map[string]any{"runId": runID, "jobName": jobName, "items": items}, &res); err != nil {
		return nil, 0, err
	}
	var done, gone, todo, starred []string
	var runItems []triage.RunItem
	failedErr := map[string][]string{}
	for _, it := range res.Results {
		switch {
		case it.OK:
			done = append(done, it.ID)
			if it.Action == config.TriageActTodo {
				todo = append(todo, it.ID)
			}
			runItems = append(runItems, triage.RunItem{LocalID: it.ID, MessageID: it.MessageID, AccountID: it.AccountID, Subject: it.Subject,
				From: it.From, Action: it.Action, FromFolder: it.FromFolder, ToFolder: it.ToFolder, WasUnread: it.WasUnread,
				WasFlagged: it.WasFlagged, AppliedAuto: auto})
		case goneErrors[it.Error]:
			gone = append(gone, it.ID)
		case it.Error == "protected_flagged":
			// Starred meanwhile: the suggestion waits for the owner instead.
			starred = append(starred, it.ID)
		default:
			failedErr[it.Error] = append(failedErr[it.Error], it.ID)
		}
	}
	if len(todo) > 0 {
		_, _ = r.store.SetTodo(todo, true)
	}
	decision := triage.DecisionAccepted
	if auto {
		decision = triage.DecisionAuto
	}
	if len(done) > 0 {
		_, _ = r.store.SetDecision(done, decision, "")
	}
	if len(gone) > 0 {
		_, _ = r.store.SetDecision(gone, triage.DecisionDismissed, "")
	}
	if len(starred) > 0 {
		r.markStarred(starred)
	}
	failed := 0
	var firstErr error
	for msg, ids := range failedErr {
		failed += len(ids)
		if firstErr == nil {
			firstErr = errors.New(msg)
		}
		if !auto {
			_, _ = r.store.SetDecision(ids, triage.DecisionFailed, msg)
		}
	}
	return runItems, failed, firstErr
}

// AcceptSuggestions applies the open suggestions of ids (local message IDs) the owner accepted.
// It is recorded as a run of its own, so it can be undone as a whole.
func (r *Runner) AcceptSuggestions(ctx context.Context, ids []string) (triage.Run, error) {
	cfg := r.config()
	if cfg.Mailbox.ReadOnly {
		return triage.Run{}, ErrReadOnly
	}
	st, err := r.store.Load()
	if err != nil {
		return triage.Run{}, err
	}
	now := time.Now()
	run := triage.Run{ID: fmt.Sprintf("accept-%d", now.UnixMilli()), Reason: "accept", StartedAt: nowISO(), JobName: "KI-Triage"}
	var items []applyItem
	var dismiss []string
	for _, id := range ids {
		c, ok := st.Classifications[id]
		if !ok || !c.Suggestion.Open() {
			continue
		}
		sg := c.Suggestion
		if sg.Action == config.TriageActKeep {
			dismiss = append(dismiss, id)
			continue
		}
		if j, ok := findJob(cfg, sg.JobID); ok {
			run.JobID, run.JobName = j.ID, JobName(j)
		}
		items = append(items, applyItem{ID: id, ExpectedMessageID: sg.HeaderMessageID, Action: sg.Action, SnoozeUntil: snoozeUnix(sg.SnoozeUntil, now)})
	}
	if len(dismiss) > 0 {
		_, _ = r.store.SetDecision(dismiss, triage.DecisionDismissed, "")
	}
	if len(items) == 0 {
		return run, nil
	}
	runItems, failed, err := r.applySuggestions(ctx, run.ID, run.JobName, items, false)
	run.Items, run.Applied, run.Failed = runItems, len(runItems), failed
	if err != nil {
		run.Error = err.Error()
	}
	run.FinishedAt = nowISO()
	if serr := r.store.SaveRun(run); serr != nil && err == nil {
		err = serr
	}
	r.publish("triage.job.applied", run)
	if len(runItems) == 0 && err != nil {
		return run, err
	}
	return run, nil
}

// DismissSuggestions records that the owner rejected the suggestions of ids.
func (r *Runner) DismissSuggestions(ids []string) error {
	_, err := r.store.SetDecision(ids, triage.DecisionDismissed, "")
	return err
}

// UndoRun takes back what a run applied. Jobs never act on those mails on their own again.
func (r *Runner) UndoRun(ctx context.Context, runID string) (int, error) {
	if r.config().Mailbox.ReadOnly {
		return 0, ErrReadOnly
	}
	log, err := r.store.LoadRuns()
	if err != nil {
		return 0, err
	}
	var run *triage.Run
	for i := range log.Runs {
		if log.Runs[i].ID == runID {
			run = &log.Runs[i]
		}
	}
	if run == nil {
		return 0, fmt.Errorf("not_found: run %q", runID)
	}
	type undoItem struct {
		LocalID    string `json:"localId"`
		MessageID  string `json:"messageId"`
		AccountID  string `json:"accountId"`
		Action     string `json:"action"`
		FromFolder string `json:"fromFolder"`
		ToFolder   string `json:"toFolder"`
		WasUnread  bool   `json:"wasUnread"`
		WasFlagged bool   `json:"wasFlagged"`
	}
	var items []undoItem
	var idx []int
	for i, it := range run.Items {
		if it.Undone {
			continue
		}
		items = append(items, undoItem{it.LocalID, it.MessageID, it.AccountID, it.Action, it.FromFolder, it.ToFolder, it.WasUnread, it.WasFlagged})
		idx = append(idx, i)
	}
	if len(items) == 0 {
		return 0, nil
	}
	var res struct {
		Undone []bool `json:"undone"`
	}
	if err := r.call(ctx, applyTimeout, "host.triage.undo", map[string]any{"items": items}, &res); err != nil {
		return 0, err
	}
	var localIDs, msgIDs, todo []string
	n := 0
	for k, i := range idx {
		if k >= len(res.Undone) || !res.Undone[k] {
			continue
		}
		it := run.Items[i]
		n++
		localIDs = append(localIDs, it.LocalID)
		msgIDs = append(msgIDs, it.MessageID)
		if it.Action == config.TriageActTodo {
			todo = append(todo, it.LocalID)
		}
	}
	if len(todo) > 0 {
		_, _ = r.store.SetTodo(todo, false)
	}
	_, _ = r.store.SetDecision(localIDs, triage.DecisionUndone, "")
	_ = r.store.AddNoAuto(msgIDs)
	undoneSet := map[string]bool{}
	for _, id := range localIDs {
		undoneSet[id] = true
	}
	_, _, err = r.store.UpdateRun(runID, func(rr *triage.Run) {
		all := true
		for i := range rr.Items {
			if undoneSet[rr.Items[i].LocalID] {
				rr.Items[i].Undone = true
			}
			all = all && rr.Items[i].Undone
		}
		rr.Undone = all
	})
	r.publish("triage.job.undone", map[string]any{"runId": runID, "undone": n})
	return n, err
}

// Presence is what host.triage.present reports for a mail still in its inbox.
type Presence struct {
	InInbox bool `json:"inInbox"`
	Unread  bool `json:"unread"`
	Flagged bool `json:"flagged"`
	Snoozed bool `json:"snoozed"`
}

// SuggestionPresence reports which of ids are still in an inbox (the review list hides the rest).
func (r *Runner) SuggestionPresence(ctx context.Context, ids []string) (map[string]Presence, error) {
	var res struct {
		Present map[string]Presence `json:"present"`
	}
	if err := r.call(ctx, time.Minute, "host.triage.present", map[string]any{"ids": ids}, &res); err != nil {
		return nil, err
	}
	if res.Present == nil {
		res.Present = map[string]Presence{}
	}
	return res.Present, nil
}

// Store returns the triage store (the app reads suggestions and runs from it).
func (r *Runner) Store() *triage.Store { return r.store }
