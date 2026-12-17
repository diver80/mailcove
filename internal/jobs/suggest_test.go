package jobs

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

// jobTB adds the triage job host methods to fakeTB.
type jobTB struct {
	fakeTB
	mu      sync.Mutex
	applied []applyItem
	undo    []map[string]any
}

func (f *jobTB) CallHost(ctx context.Context, method string, params any) (json.RawMessage, error) {
	switch method {
	case "host.triage.apply":
		raw, _ := json.Marshal(params)
		var p struct {
			Items []applyItem `json:"items"`
		}
		_ = json.Unmarshal(raw, &p)
		f.mu.Lock()
		f.applied = append(f.applied, p.Items...)
		f.mu.Unlock()
		var res []applyResult
		for _, it := range p.Items {
			res = append(res, applyResult{ID: it.ID, Action: it.Action, OK: true, AccountID: "acc1", MessageID: "mid-" + it.ID,
				FromFolder: "INBOX", ToFolder: map[bool]string{true: "Trash"}[it.Action == config.TriageActTrash], WasUnread: true})
		}
		return json.Marshal(map[string]any{"results": res})
	case "host.triage.undo":
		raw, _ := json.Marshal(params)
		var p struct {
			Items []map[string]any `json:"items"`
		}
		_ = json.Unmarshal(raw, &p)
		f.mu.Lock()
		f.undo = append(f.undo, p.Items...)
		f.mu.Unlock()
		out := make([]bool, len(p.Items))
		for i := range out {
			out[i] = true
		}
		return json.Marshal(map[string]any{"undone": out})
	case "host.triage.present":
		return json.RawMessage(`{"present":{}}`), nil
	}
	return f.fakeTB.CallHost(ctx, method, params)
}

func (f *jobTB) appliedIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []string
	for _, it := range f.applied {
		ids = append(ids, it.ID+":"+it.Action)
	}
	return ids
}

type fakeModel struct {
	mu      sync.Mutex
	calls   int
	inputs  [][]ai.SuggestInput
	answers map[string]ai.SuggestOutput // by subject
}

func (m *fakeModel) suggest(_ context.Context, _ config.AIConfig, _ config.ProviderConfig, items []ai.SuggestInput, _ ai.SuggestOptions) ([]ai.SuggestOutput, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	m.inputs = append(m.inputs, items)
	var out []ai.SuggestOutput
	for _, it := range items {
		a, ok := m.answers[it.Subject]
		if !ok {
			a = ai.SuggestOutput{Action: "keep", Confidence: 0.5, Bucket: "fyi", Urgency: "low"}
		}
		a.Ref = it.Ref
		out = append(out, a)
	}
	return out, "fake:model", nil
}

func jobConfig() config.Config {
	cfg := triageConfig()
	cfg.Mailbox.ReadOnly = false
	cfg.AI.SkipNewsletters = true
	cfg.Mailbox.TriageJobs = []config.TriageJob{{
		ID: "j1", Name: "Weihnachten", Enabled: true, Schedule: "0 7 * * *",
		Provider:      config.ProviderConfig{Backend: "ollama"},
		AutoActions:   []string{config.TriageActRead, config.TriageActStar},
		MinConfidence: 0.9, MaxActions: 50,
	}}
	return cfg
}

func jobMessages() []triage.MessageInput {
	return []triage.MessageInput{
		{ID: "n1", ThreadID: "t-n1", AccountID: "acc1", Subject: "Newsletter Dezember", From: "news@shop.de", Unread: true,
			Headers: map[string]string{"List-Unsubscribe": "<mailto:u@shop.de>"}, HeaderMessageID: "hn1"},
		{ID: "p1", ThreadID: "t-p1", AccountID: "acc1", Subject: "Build failed", From: "ci@build.de", BodyText: "Pipeline failed", Unread: true, HeaderMessageID: "hp1"},
		{ID: "p2", ThreadID: "t-p2", AccountID: "acc1", Subject: "Rabatt nur heute", From: "promo@shop.de", BodyText: "50% auf alles", Unread: true, HeaderMessageID: "hp2"},
		{ID: "p3", ThreadID: "t-p3", AccountID: "acc1", Subject: "Kurze Frage", From: "Anna <anna@kunde.de>", BodyText: "Hast du Zeit?", Unread: true, KnownSender: true, HeaderMessageID: "hp3"},
		{ID: "p4", ThreadID: "t-p4", AccountID: "acc1", Subject: "Vertrag", From: "anwalt@kanzlei.de", Encrypted: true, Unread: true, HeaderMessageID: "hp4"},
		{ID: "p5", ThreadID: "t-p5", AccountID: "acc1", Subject: "Merken", From: "x@y.de", BodyText: "wichtig", Flagged: true, HeaderMessageID: "hp5"},
		{ID: "o1", ThreadID: "t-o1", AccountID: "other", Subject: "Fremd", From: "x@y.de", BodyText: "nicht erlaubt", Unread: true},
	}
}

func jobRunner(t *testing.T, cfg config.Config) (*Runner, *jobTB, *fakeModel, *triage.Store, *events) {
	t.Helper()
	tb := &jobTB{fakeTB: fakeTB{messages: jobMessages()}}
	r, ev, store := testRunner(t, cfg, &tb.fakeTB)
	r.rpc = tb
	model := &fakeModel{answers: map[string]ai.SuggestOutput{
		"Build failed":     {Action: "read", Confidence: 0.95, Reason: "CI", Bucket: "fyi", Urgency: "low", Summary: "CI rot"},
		"Rabatt nur heute": {Action: "trash", Confidence: 0.99, Reason: "Werbung", Bucket: "newsletter", Urgency: "low"},
		"Kurze Frage":      {Action: "read", Confidence: 0.97, Reason: "kurz", Bucket: "action", Urgency: "medium"},
		"Vertrag":          {Action: "star", Confidence: 0.96, Reason: "Vertrag", Bucket: "action", Urgency: "high"},
	}}
	r.suggest = model.suggest
	return r, tb, model, store, ev
}

func TestJobSuggestsInOneBatchAndAppliesOnlyAllowedActions(t *testing.T) {
	r, tb, model, store, _ := jobRunner(t, jobConfig())
	run, err := r.RunJob(context.Background(), jobConfig().Mailbox.TriageJobs[0], "run-1", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 || run.AICalls != 1 {
		t.Fatalf("model calls = %d, run.AICalls = %d; want one batch", model.calls, run.AICalls)
	}
	// The newsletter is sorted by the local rules (0 tokens), the starred mail is left alone and
	// the other account never reaches the model.
	var subjects []string
	for _, in := range model.inputs[0] {
		subjects = append(subjects, in.Subject)
		if in.Subject == "Vertrag" && (in.Snippet != "" || !in.Encrypted) {
			t.Fatalf("encrypted mail went to the model with content: %+v", in)
		}
	}
	if got := strings.Join(subjects, ","); got != "Build failed,Rabatt nur heute,Kurze Frage,Vertrag" {
		t.Fatalf("batch = %s", got)
	}
	// Applied itself: the newsletter (local read 0.9) and the CI mail (read 0.95). Not the trash
	// (not allowed), not the contact's mail and not the encrypted one (protected).
	if got := strings.Join(tb.appliedIDs(), ","); got != "n1:read,p1:read" {
		t.Fatalf("applied = %s", got)
	}
	if run.Applied != 2 || run.Suggested != 5 || run.Model != "fake:model" {
		t.Fatalf("run = %+v", run)
	}
	st, _ := store.Load()
	want := map[string]string{"n1": triage.DecisionAuto, "p1": triage.DecisionAuto, "p2": triage.DecisionPending, "p3": triage.DecisionPending, "p4": triage.DecisionPending}
	for id, dec := range want {
		sg := st.Classifications[id].Suggestion
		if sg == nil || sg.Decision != dec {
			t.Fatalf("%s suggestion = %+v, want %s", id, sg, dec)
		}
	}
	if st.Classifications["p3"].Suggestion.Protected != "contact" || st.Classifications["p4"].Suggestion.Protected != "encrypted" {
		t.Fatalf("protections: %+v %+v", st.Classifications["p3"].Suggestion, st.Classifications["p4"].Suggestion)
	}
	if st.Classifications["p5"].Suggestion != nil {
		t.Fatal("starred mail got a suggestion")
	}
	if _, ok := st.Classifications["o1"]; ok {
		t.Fatal("mail of a non-triage account stored")
	}
	if n := triage.PendingSuggestions(st); n != 3 {
		t.Fatalf("pending = %d, want 3", n)
	}
	log, _ := store.LoadRuns()
	if len(log.Runs) != 1 || log.Runs[0].ID != "run-1" || len(log.Runs[0].Items) != 2 {
		t.Fatalf("runs = %+v", log.Runs)
	}

	// A second run asks the model about nothing: every mail has its suggestion.
	if _, err := r.RunJob(context.Background(), jobConfig().Mailbox.TriageJobs[0], "run-2", "manual"); err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 {
		t.Fatalf("second run called the model again (%d calls)", model.calls)
	}
}

func TestJobAfterAwayDateOnlySuggests(t *testing.T) {
	cfg := jobConfig()
	cfg.Mailbox.TriageJobs[0].AwayUntil = time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	r, tb, _, _, _ := jobRunner(t, cfg)
	run, err := r.RunJob(context.Background(), cfg.Mailbox.TriageJobs[0], "run-1", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if len(tb.appliedIDs()) != 0 || run.Applied != 0 {
		t.Fatalf("applied after the away date: %v", tb.appliedIDs())
	}
}

func TestJobReadOnlyNeverApplies(t *testing.T) {
	cfg := jobConfig()
	cfg.Mailbox.ReadOnly = true
	r, tb, _, _, _ := jobRunner(t, cfg)
	if _, err := r.RunJob(context.Background(), cfg.Mailbox.TriageJobs[0], "run-1", "manual"); err != nil {
		t.Fatal(err)
	}
	if len(tb.appliedIDs()) != 0 {
		t.Fatalf("applied in read-only mode: %v", tb.appliedIDs())
	}
}

func TestJobWithoutConsentSkipsCloudModel(t *testing.T) {
	cfg := jobConfig()
	cfg.Mailbox.TriageJobs[0].Provider = config.ProviderConfig{Backend: "claude-cli"}
	r, _, model, _, _ := jobRunner(t, cfg)
	run, err := r.RunJob(context.Background(), cfg.Mailbox.TriageJobs[0], "run-1", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 0 || run.Error == "" {
		t.Fatalf("model calls = %d, error = %q; want no call and an error", model.calls, run.Error)
	}
}

func TestAcceptDismissAndUndo(t *testing.T) {
	cfg := jobConfig()
	r, tb, _, store, _ := jobRunner(t, cfg)
	if _, err := r.RunJob(context.Background(), cfg.Mailbox.TriageJobs[0], "run-1", "manual"); err != nil {
		t.Fatal(err)
	}
	run, err := r.AcceptSuggestions(context.Background(), []string{"p2", "p1"}) // p1 was already applied
	if err != nil {
		t.Fatal(err)
	}
	if run.Applied != 1 || run.Items[0].LocalID != "p2" || run.Items[0].Action != config.TriageActTrash || run.Items[0].AppliedAuto {
		t.Fatalf("accept run = %+v", run)
	}
	if err := r.DismissSuggestions([]string{"p3"}); err != nil {
		t.Fatal(err)
	}
	st, _ := store.Load()
	if st.Classifications["p2"].Suggestion.Decision != triage.DecisionAccepted || st.Classifications["p3"].Suggestion.Decision != triage.DecisionDismissed {
		t.Fatalf("decisions: %+v %+v", st.Classifications["p2"].Suggestion, st.Classifications["p3"].Suggestion)
	}

	// Undo the job's own run: both mails come back, and jobs never act on them by themselves again.
	n, err := r.UndoRun(context.Background(), "run-1")
	if err != nil || n != 2 {
		t.Fatalf("undo = %d, %v", n, err)
	}
	if len(tb.undo) != 2 {
		t.Fatalf("undo items = %+v", tb.undo)
	}
	log, _ := store.LoadRuns()
	var undone bool
	for _, rr := range log.Runs {
		if rr.ID == "run-1" {
			undone = rr.Undone
		}
	}
	if !undone {
		t.Fatal("run not marked undone")
	}
	if _, ok := log.NoAuto["mid-p1"]; !ok {
		t.Fatalf("noAuto = %v", log.NoAuto)
	}
	if n, _ := r.UndoRun(context.Background(), "run-1"); n != 0 {
		t.Fatal("second undo did something")
	}

	// The same mail under a new local ID (moved back) gets a suggestion but is not applied again.
	tb.messages = []triage.MessageInput{{ID: "p1b", ThreadID: "t-p1b", AccountID: "acc1", Subject: "Build failed", From: "ci@build.de", BodyText: "x", Unread: true, HeaderMessageID: "mid-p1"}}
	tb.applied = nil
	if _, err := r.RunJob(context.Background(), cfg.Mailbox.TriageJobs[0], "run-3", "manual"); err != nil {
		t.Fatal(err)
	}
	if len(tb.appliedIDs()) != 0 {
		t.Fatalf("re-applied an undone mail: %v", tb.appliedIDs())
	}
}

func TestScheduler(t *testing.T) {
	cfg := jobConfig()
	r, _, _, store, ev := jobRunner(t, cfg)
	day := time.Date(2026, 12, 23, 6, 0, 0, 0, time.Local)
	if id := r.checkSchedule(day); id != "" {
		t.Fatal("a job that never ran started at once")
	}
	if id := r.checkSchedule(day.Add(30 * time.Minute)); id != "" {
		t.Fatal("started before its slot")
	}
	// The Mac slept through two 7:00 slots: one run catches up.
	if id := r.checkSchedule(day.Add(49 * time.Hour)); id != "j1" {
		t.Fatalf("due job not started: %q", id)
	}
	waitFor(t, func() bool { _, ok := ev.last("triage.job.finished"); return ok })
	// The run reports its progress; the last report covers every mail the model got.
	if d, ok := ev.last("triage.job.progress"); !ok {
		t.Fatal("no progress event")
	} else if p := d.(map[string]any); p["done"] != p["total"] || p["scanned"].(int) == 0 {
		t.Fatalf("last progress = %v", p)
	}
	if id := r.checkSchedule(day.Add(49*time.Hour + time.Minute)); id != "" {
		t.Fatal("ran the missed slots twice")
	}
	if got := store.LastRun("j1"); !got.Equal(day.Add(49 * time.Hour)) {
		t.Fatalf("last run = %v", got)
	}

	cfg.Mailbox.TriageJobs[0].Enabled = false
	r.loadConfig = func() (config.Config, error) { return cfg, nil }
	if id := r.checkSchedule(day.Add(200 * time.Hour)); id != "" {
		t.Fatal("disabled job started")
	}
}

func TestNextRunsAndSnoozeTimes(t *testing.T) {
	from := time.Date(2026, 12, 23, 9, 30, 0, 0, time.Local) // Wednesday
	runs, err := NextRuns("0 7,12,17 * * *", from, 3)
	if err != nil {
		t.Fatal(err)
	}
	if runs[0].Hour() != 12 || runs[1].Hour() != 17 || runs[2].Day() != 24 || runs[2].Hour() != 7 {
		t.Fatalf("next runs = %v", runs)
	}
	if _, err := NextRuns("jeden Morgen", from, 1); err == nil {
		t.Fatal("invalid cron accepted")
	}
	if got := SnoozeTime("next_week", config.TriageJob{}, from); got.Weekday() != time.Monday || got.Day() != 28 || got.Hour() != 8 {
		t.Fatalf("next week = %v", got)
	}
	if got := SnoozeTime("tomorrow", config.TriageJob{}, from); got.Day() != 24 || got.Hour() != 8 {
		t.Fatalf("tomorrow = %v", got)
	}
	away := config.TriageJob{AwayUntil: "2027-01-06"}
	if got := SnoozeTime("after_away", away, from); got.Month() != time.January || got.Day() != 7 || got.Hour() != 8 {
		t.Fatalf("after away = %v", got)
	}
}
