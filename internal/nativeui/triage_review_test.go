package nativeui

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

func seedSuggestions(t *testing.T, st *testStack) {
	t.Helper()
	sug := func(action string, conf float64, protected string) *triage.Suggestion {
		return &triage.Suggestion{Action: action, Confidence: conf, Reason: "weil", Protected: protected, Decision: triage.DecisionPending, JobID: "triage-default"}
	}
	_, err := st.store.SaveScanBatch([]triage.Classification{
		{MessageID: "m1", ThreadID: "m1@x", AccountID: "acc1", Subject: "Eins", From: "Alice <alice@acme.de>", Bucket: triage.BucketFYI, Suggestion: sug(config.TriageActRead, 0.95, "")},
		{MessageID: "m2", ThreadID: "m2@x", AccountID: "acc1", Subject: "Zwei", From: "Bob <bob@acme.de>", Bucket: triage.BucketNewsletter, Suggestion: sug(config.TriageActTrash, 0.99, "contact")},
		{MessageID: "m3", ThreadID: "m3@x", AccountID: "acc1", Subject: "Drei", From: "Carol <carol@acme.de>", Bucket: triage.BucketFYI, Suggestion: sug(config.TriageActKeep, 0.5, "")},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
}

// Suggestions show as a banner and row tags; the review dialog groups them by action, applies a
// group and lists the run, which can be undone.
func TestTriageReviewAcceptAndUndo(t *testing.T) {
	app, loop, st := keymapApp(t)
	enableTriage(st)
	st.box.mu.Lock()
	st.box.cfg.Mailbox.TriageJobs = []config.TriageJob{config.DefaultTriageJob()}
	st.box.mu.Unlock()
	cfg, _ := st.box.load()
	app.applyConfig(cfg)
	seedSuggestions(t, st)
	app.triageState, _ = st.store.Load()

	tt := ui.NewTester(app.RenderMain, 1380, 860)
	tt.Frame()
	if !tt.HasText("KI-Triage: 2 Vorschläge warten") {
		t.Fatalf("banner missing: %v", tt.Texts())
	}
	if !tt.HasText("✦ Gelesen") || !tt.HasText("✦ Papierkorb") {
		t.Fatalf("row tags missing: %v", tt.Texts())
	}

	mustClick(t, tt, "Prüfen →")
	if !app.triageRev.open {
		t.Fatal("dialog not open")
	}
	if !loop.waitUntil(t, 5*time.Second, func() bool { return !app.triageRev.loading && app.triageRev.present != nil }) {
		t.Fatal("review did not load")
	}
	tt.Frame()
	for _, want := range []string{"Papierkorb", "Als gelesen markieren", "2 offene Vorschläge"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q: %v", want, tt.Texts())
		}
	}
	// Opening the trash group shows the mail, why the job left it alone and the confidence.
	mustClick(t, tt, "Papierkorb")
	if !tt.HasText("Kontakt") || !tt.HasText("99 %") {
		t.Fatalf("trash group rows: %v", tt.Texts())
	}

	// The first group is the trash: apply it.
	mustClick(t, tt, "Übernehmen")
	if !loop.waitUntil(t, 5*time.Second, func() bool {
		return !app.triageRev.busy && len(app.triageRev.runs) == 1
	}) {
		t.Fatalf("accept did not finish: busy=%v runs=%v", app.triageRev.busy, app.triageRev.runs)
	}
	p := st.rpc.lastParams("host.triage.apply")
	items, _ := p["items"].([]any)
	first, _ := func() (map[string]any, bool) {
		if len(items) != 1 {
			return nil, false
		}
		m, ok := items[0].(map[string]any)
		return m, ok
	}()
	if first == nil || first["id"] != "m2" || first["action"] != config.TriageActTrash {
		t.Fatalf("applied = %v", items)
	}
	stt, _ := st.store.Load()
	if stt.Classifications["m2"].Suggestion.Decision != triage.DecisionAccepted {
		t.Fatalf("m2 decision = %+v", stt.Classifications["m2"].Suggestion)
	}
	tt.Frame()
	if !tt.HasText("1 offene Vorschläge") {
		t.Fatalf("only the read suggestion is left: %v", tt.Texts())
	}

	// Undo the accepted run from the dialog.
	mustClick(t, tt, "Rückgängig")
	if !loop.waitUntil(t, 5*time.Second, func() bool {
		return !app.triageRev.busy && len(app.triageRev.runs) == 1 && app.triageRev.runs[0].Undone
	}) {
		t.Fatalf("undo did not finish: %+v", app.triageRev.runs)
	}
	if st.rpc.lastParams("host.triage.undo") == nil {
		t.Fatal("undo did not reach the engine")
	}

	// Dismissing the rest empties the list.
	app.dismissSuggestions(context.Background(), []string{"m1"})
	if !loop.waitUntil(t, 5*time.Second, func() bool { return triage.PendingSuggestions(app.triageState) == 0 }) {
		t.Fatal("dismiss did not clear the suggestion")
	}
}

// "Just this once" runs the action without storing consent; the triage settings only offer a
// lasting OK, as the job runs in the background.
func TestConsentOnceAndJobNeedsLastingConsent(t *testing.T) {
	app := newParityApp(t, nil, func(cfg *config.Config) {
		cfg.AI.Agent = config.ProviderConfig{Backend: "claude-api"}
		cfg.AI.Default = cfg.AI.Agent
	})
	ux := &app.direct.ux
	ux.aiReadyFn = func(config.AIConfig, string) (bool, string) { return true, "" }
	ran := 0
	if app.aiGate("claude-api", func() { ran++ }) {
		t.Fatal("cloud AI must ask first")
	}
	tt := ui.NewTester(app.RenderMain, 1280, 820)
	tt.Frame()
	mustClick(t, tt, "Nur dieses Mal")
	if ran != 1 {
		t.Fatalf("once must run the action, ran %d", ran)
	}
	if cfg, _ := app.box.load(); len(cfg.AI.CloudConsentProviders) != 0 {
		t.Fatalf("once must not store consent: %v", cfg.AI.CloudConsentProviders)
	}
	if !app.aiGate("claude-api", func() { ran++ }) {
		t.Fatal("once holds until the app quits")
	}

	// Settings: turning the job on with a cloud provider asks for lasting consent only.
	app.OpenSettings()
	app.settings.triageOn = true
	app.settings.job.on = true
	app.settings.job.backend = "openai"
	if app.SaveSettings() {
		t.Fatal("saved without consent for the job's cloud provider")
	}
	if !ux.consentOpen || !ux.consentPersist || ux.consentBackend != "openai" {
		t.Fatalf("consent sheet: open=%v persist=%v backend=%q", ux.consentOpen, ux.consentPersist, ux.consentBackend)
	}
	app.NotifyUI()
	tt.Frame()
	if tt.HasText("Nur dieses Mal") {
		t.Fatal("the job's consent must not offer “just this once”")
	}
	mustClick(t, tt, "Immer erlauben")
	cfg, _ := app.box.load()
	if len(cfg.Mailbox.TriageJobs) != 1 || !cfg.Mailbox.TriageJobs[0].Enabled || cfg.Mailbox.TriageJobs[0].Provider.Backend != "openai" {
		t.Fatalf("job not saved after consent: %+v", cfg.Mailbox.TriageJobs)
	}
	if cfg.Mailbox.TriageJobs[0].Schedule != config.DefaultTriageSchedule || len(cfg.Mailbox.TriageJobs[0].AutoActions) != 0 {
		t.Fatalf("defaults: %+v", cfg.Mailbox.TriageJobs[0])
	}
}

// The settings presets fill the per-action switches; a bad cron is refused.
func TestTriageJobSettingsPresets(t *testing.T) {
	app := newParityApp(t, nil, nil)
	app.OpenSettings()
	j := &app.settings.job
	labels := app.triageLevelLabels()
	j.setAuto(triageLevels[1])
	if app.levelLabel(j) != labels[1] {
		t.Fatalf("level = %q", app.levelLabel(j))
	}
	j.autoTrash = true
	if app.levelLabel(j) != labels[3] {
		t.Fatal("extra trash must show as custom")
	}
	j.on = true
	j.schedPreset = app.customScheduleLabel()
	j.schedCustom = "jeden Morgen"
	if _, err := app.triageJobFromSettings(j); err == nil {
		t.Fatal("bad cron accepted")
	}
	j.schedCustom = "15 6 * * 1-5"
	j.awayUntil = "2027-01-06"
	j.confidence = "95 %"
	job, err := app.triageJobFromSettings(j)
	if err != nil || job.Schedule != "15 6 * * 1-5" || job.MinConfidence != 0.95 || job.AwayUntil != "2027-01-06" {
		t.Fatalf("job = %+v, %v", job, err)
	}
	j.awayUntil = "6.1.2027"
	if _, err := app.triageJobFromSettings(j); err == nil {
		t.Fatal("bad date accepted")
	}
}

// "Check now" in the settings saves pending edits, closes Settings and opens the review dialog,
// so a run can be started without waiting for the schedule.
func TestTriageSettingsCheckNow(t *testing.T) {
	app := newParityApp(t, nil, nil)
	app.OpenSettings()
	app.settings.tab = settingsTabAI
	app.settings.triageOn = true
	app.settings.job.on = true
	app.settings.job.backend = "ollama"
	tt := ui.NewTester(app.RenderMain, 1380, 900)
	tt.Frame()
	if !tt.HasText("Speichern & jetzt prüfen") {
		t.Fatal("button missing")
	}
	app.runTriageJobFromSettings()
	if app.settings.open {
		t.Fatalf("settings still open: %q consent=%v", app.settings.err, app.direct.ux.consentOpen)
	}
	if !app.triageRev.open {
		t.Fatal("review dialog not open")
	}
	cfg, _ := app.box.load()
	if len(cfg.Mailbox.TriageJobs) != 1 || !cfg.Mailbox.TriageJobs[0].Enabled || !cfg.Features.Triage {
		t.Fatalf("job not saved: %+v", cfg.Mailbox.TriageJobs)
	}

	// Without edits the button only starts the run.
	app.triageRev.open = false
	app.triageRev.running = false
	app.OpenSettings()
	app.settings.tab = settingsTabAI
	app.NotifyUI()
	tt.Frame()
	if tt.HasText("Speichern & jetzt prüfen") {
		t.Fatal("unchanged settings must not offer saving")
	}
	if !tt.HasText("Jetzt prüfen") {
		t.Fatal("button missing")
	}
	app.runTriageJobFromSettings()
	if app.settings.open || !app.triageRev.open {
		t.Fatalf("settings open=%v review open=%v", app.settings.open, app.triageRev.open)
	}
}

// While a run is under way the dialog says so, with its progress, instead of “all done”.
func TestTriageReviewShowsRunningJob(t *testing.T) {
	app := newParityApp(t, nil, func(cfg *config.Config) {
		cfg.Mailbox.TriageJobs = []config.TriageJob{config.DefaultTriageJob()}
	})
	app.triageRev.open = true
	app.triageRev.expanded = map[string]bool{}
	ctx := context.Background()
	app.handleTriageJobEvent(ctx, "triage.job.started", nil)
	app.waitFor(t, "started", func() bool { return app.triageRev.running })
	app.NotifyUI()
	tt := ui.NewTester(app.RenderMain, 1380, 860)
	tt.Frame()
	if tt.HasText("Alles erledigt – neue Vorschläge erscheinen nach dem nächsten Lauf.") || !tt.HasText("Liest die Posteingänge…") || !tt.HasText("Läuft…") {
		t.Fatalf("running dialog: %v", tt.Texts())
	}
	app.handleTriageJobEvent(ctx, "triage.job.progress", []byte(`{"runId":"r1","scanned":80,"done":25,"total":60}`))
	app.waitFor(t, "progress", func() bool { return app.triageRev.progress.Known })
	tt.Frame()
	if !tt.HasText("80 Mails gelesen · KI prüft 25 von 60…") {
		t.Fatalf("progress: %v", tt.Texts())
	}
	app.handleTriageJobEvent(ctx, "triage.job.finished", []byte(`{"id":"r1","reason":"manual","scanned":80}`))
	app.waitFor(t, "finished", func() bool { return !app.triageRev.running })
	tt.Frame()
	if app.triageRev.running || !tt.HasText("Jetzt prüfen") {
		t.Fatalf("finished: running=%v %v", app.triageRev.running, tt.Texts())
	}
}
