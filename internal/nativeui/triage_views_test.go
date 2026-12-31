package nativeui

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/jobs"
	"github.com/diver80/mailcove/internal/triage"
)

// The waiting suggestions show as virtual folders under Focus, one per action. A folder lists
// its mails through the engine's id filter; the bar applies them, the card above the open mail
// and the o key its own suggestion, after which the mail leaves the folder.
func TestTriageViewsUnderFocus(t *testing.T) {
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
	// m1 waits for "read", m2 for "trash"; "keep" gets no folder.
	if !tt.HasExactText("Papierkorb") || !tt.HasExactText("Als gelesen markieren") || tt.HasExactText("Behalten") {
		t.Fatalf("sidebar triage views: %v", tt.Texts())
	}
	if got := app.triageViewCounts(); got[config.TriageActTrash] != 1 || got[config.TriageActRead] != 1 || len(got) != 2 {
		t.Fatalf("counts = %v", got)
	}

	today := time.Now().Format("2006-01-02")
	st.rpc.mu.Lock()
	st.rpc.msgsJSON = `[{"id":"m2","messageId":"m2@x","accountId":"acc1","folderId":"f1","folder":"INBOX","inInbox":true,"subject":"Zwei","from":"Bob <bob@acme.de>","date":"` + today + `T08:15:00Z"}]`
	st.rpc.getJSON = `{"id":"m2","messageId":"m2@x","accountId":"acc1","folder":"INBOX","subject":"Zwei","from":"Bob <bob@acme.de>","bodyText":"Hallo"}`
	st.rpc.mu.Unlock()
	app.openNavEntry(triageNavPrefix + config.TriageActTrash)
	if !loop.waitUntil(t, 5*time.Second, func() bool { return len(app.messages) == 1 && app.messages[0].ID == "m2" }) {
		t.Fatalf("triage view did not load: %+v", app.messages)
	}
	p := st.rpc.lastParams("messages.list")
	if p["byIds"] != true || fmt.Sprint(p["ids"]) != "[m2]" {
		t.Fatalf("messages.list params = %v", p)
	}
	tt.Frame()
	for _, want := range []string{"KI: Papierkorb", "Die KI schlägt vor: Papierkorb", "Übernehmen (alle)", "Verwerfen (alle)"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q: %v", want, tt.Texts())
		}
	}

	app.SelectMessage(context.Background(), "m2")
	if !loop.waitUntil(t, 5*time.Second, func() bool { return app.selectedMsg != nil && app.selectedMsg.ID == "m2" }) {
		t.Fatal("m2 did not open")
	}
	tt.Frame()
	if !tt.HasText("KI-Vorschlag: Papierkorb") || !tt.HasText("weil") || !tt.HasText("Kontakt") {
		t.Fatalf("suggestion card: %v", tt.Texts())
	}

	tt.Key(0, ui.KeyO)
	loop.drain()
	if len(app.messages) != 0 || app.selectedID != "" {
		t.Fatalf("applied mail stays listed: %+v open=%q", app.messages, app.selectedID)
	}
	if !loop.waitUntil(t, 5*time.Second, func() bool {
		s, _ := st.store.Load()
		return s.Classifications["m2"].Suggestion.Decision == triage.DecisionAccepted
	}) {
		t.Fatal("o did not apply the suggestion")
	}
	if items, _ := st.rpc.lastParams("host.triage.apply")["items"].([]any); len(items) != 1 {
		t.Fatalf("applied items = %v", items)
	}

	// The other folder: dismissing from the bar leaves the mail as it is.
	app.dismissSuggestions(context.Background(), []string{"m1"})
	if !loop.waitUntil(t, 5*time.Second, func() bool { return triage.PendingSuggestions(app.triageState) == 0 }) {
		t.Fatal("dismiss did not clear the suggestion")
	}
	tt.Frame()
	if tt.HasExactText("Als gelesen markieren") {
		t.Fatalf("empty triage view still listed: %v", tt.Texts())
	}
}

// A triage view lists only mails still in an inbox that still need the action.
func TestTriageViewKeepsMailsStillNeedingTheAction(t *testing.T) {
	now := clockNow().Unix()
	msgs := []backend.MessageHeader{
		{ID: "a", InInbox: true, Unread: true},
		{ID: "b", InInbox: true},
		{ID: "c", Unread: true},
		{ID: "d", InInbox: true, Unread: true, SnoozedUntil: now + 3600},
	}
	ids := func(act string) string {
		var out []string
		for _, m := range (messageLoad{triageAction: act}).keep(msgs) {
			out = append(out, m.ID)
		}
		return fmt.Sprint(out)
	}
	if got := ids(config.TriageActRead); got != "[a d]" {
		t.Fatalf("read keeps %s", got)
	}
	if got := ids(config.TriageActSnooze); got != "[a b]" {
		t.Fatalf("snooze keeps %s", got)
	}
	if got := ids(config.TriageActArchive); got != "[a b d]" {
		t.Fatalf("archive keeps %s", got)
	}
	if got := fmt.Sprint(len((messageLoad{navID: "focus"}).keep(msgs))); got != "4" {
		t.Fatalf("other views keep everything, got %s", got)
	}
	if _, ok := triageNavAction("triage:keep"); ok {
		t.Fatal("keep has no view")
	}
}

// The phone lists the triage views under Focus too, and opens one like any mailbox.
func TestPhoneTriageViews(t *testing.T) {
	app := newParityApp(t, nil, func(cfg *config.Config) { cfg.Features.Triage = true })
	app.engineReady = true
	app.triageState = triage.State{Classifications: map[string]triage.Classification{
		"m1": {MessageID: "m1", Subject: "Eins", Suggestion: &triage.Suggestion{Action: config.TriageActArchive, Decision: triage.DecisionPending}},
	}}
	app.phone.drawer = true
	tt := app.phoneTester()
	swipeSettle(tt, 300*time.Millisecond)
	if !tt.HasExactText("Archivieren") {
		t.Fatalf("phone boxes miss the triage view: %v", tt.Texts())
	}
	mustClick(t, tt, "Archivieren")
	if app.navID != triageNavPrefix+config.TriageActArchive {
		t.Fatalf("nav = %q", app.navID)
	}
	if !tt.HasText("KI: Archivieren") {
		t.Fatalf("phone list title: %v", tt.Texts())
	}
}

func TestTriageReviewFixes(t *testing.T) {
	app, _, st := keymapApp(t)
	enableTriage(st)
	app.cfg.Features.Triage = true
	app.cfg.Features.Assistant = true
	app.cfg.AI.Default = config.ProviderConfig{Backend: "openai"}
	app.cfg.AI.CloudConsentProviders = nil
	app.cfg.Mailbox.TriageJobs = []config.TriageJob{config.DefaultTriageJob()}
	app.direct.ux.aiReadyFn = func(config.AIConfig, string) (bool, string) { return true, "" }
	app.direct.ux.sessionConsents = map[string]bool{"openai": true}

	// 1. StartTriageJobNow must require persistent consent even when session-only consent exists.
	app.StartTriageJobNow(context.Background())
	if !app.direct.ux.consentOpen || !app.direct.ux.consentPersist || app.direct.ux.consentBackend != "openai" {
		t.Fatalf("StartTriageJobNow consent = open:%v persist:%v backend:%q", app.direct.ux.consentOpen, app.direct.ux.consentPersist, app.direct.ux.consentBackend)
	}
	app.direct.ux.consentOpen = false

	// 2. modalOpen covers triage review and everyday UX dialogs.
	drawOnce(app, 1380, 1000)
	if app.modalOpen() {
		t.Fatal("expected modalOpen false initially")
	}
	for _, set := range []func(bool){
		func(v bool) { app.triageRev.open = v },
		func(v bool) { app.direct.ux.consentOpen = v },
		func(v bool) { app.direct.ux.aiSetupOpen = v },
		func(v bool) { app.direct.ux.delFolderOpen = v },
		func(v bool) { app.direct.ux.emptyOpen = v },
		func(v bool) { app.direct.ux.settingsConfirmOpen = v },
	} {
		set(true)
		if !app.modalOpen() {
			t.Fatal("expected modalOpen true when dialog is open")
		}
		set(false)
	}

	// 3. Stale suggestion hidden when presence reports handled/absent; counts respect selectedAccount.
	app.triageState = triage.State{Classifications: map[string]triage.Classification{
		"m1": {MessageID: "m1", AccountID: "acc1", Suggestion: &triage.Suggestion{Action: config.TriageActRead, Decision: triage.DecisionPending}},
		"m2": {MessageID: "m2", AccountID: "acc2", Suggestion: &triage.Suggestion{Action: config.TriageActArchive, Decision: triage.DecisionPending}},
		"m3": {MessageID: "m3", AccountID: "acc1", Suggestion: &triage.Suggestion{Action: config.TriageActArchive, Decision: triage.DecisionPending}},
	}}
	app.triageRev.present = map[string]jobs.Presence{
		"m1": {InInbox: true, Unread: false}, // already read -> stale
		"m2": {InInbox: true, Unread: true},
		"m3": {InInbox: true, Unread: true},
	}
	if app.openSuggestion("m1") != nil {
		t.Fatal("expected already-read suggestion to be hidden")
	}
	if got := app.triageViewCounts(); got[config.TriageActArchive] != 2 || got[config.TriageActRead] != 0 {
		t.Fatalf("all-account counts = %v", got)
	}
	app.selectedAccount = "acc1"
	if got := app.triageViewCounts(); got[config.TriageActArchive] != 1 {
		t.Fatalf("acc1 counts = %v", got)
	}
	app.selectedAccount = ""

	// 4. triageJobFromSettings preserves model and endpoint when backend is unchanged.
	cfg := config.Default()
	cfg.Mailbox.TriageJobs = []config.TriageJob{{
		ID: "triage-default", Enabled: true, Schedule: config.DefaultTriageSchedule,
		Provider:      config.ProviderConfig{Backend: "ollama", Model: "qwen3", Endpoint: "http://127.0.0.1:11434"},
		MinConfidence: 0.9, MaxActions: 50,
	}}
	form := app.loadTriageJobSettings(cfg)
	job, err := app.triageJobFromSettings(&form)
	if err != nil {
		t.Fatalf("triageJobFromSettings: %v", err)
	}
	if job.Provider.Model != "qwen3" || job.Provider.Endpoint != "http://127.0.0.1:11434" {
		t.Fatalf("lost migrated provider fields: %+v", job.Provider)
	}

	// 5. Multi-select o requires a second press confirmation, and busy queues new IDs.
	app.checkedIDs = map[string]bool{"m2": true, "m3": true}
	app.triageRev.busy = true
	app.suggestionKey(context.Background(), true)
	if len(app.triageRev.acceptQueue) != 0 {
		t.Fatalf("first press should ask confirmation, queued %v", app.triageRev.acceptQueue)
	}
	app.suggestionKey(context.Background(), true)
	if len(app.triageRev.acceptQueue) != 2 {
		t.Fatalf("second press should queue both IDs while busy, got %v", app.triageRev.acceptQueue)
	}

	// 6. English run summary prefix.
	en := "en"
	app.lang = en
	app.langAtomic.Store(&en)
	if got := app.triageRunSummary(triage.Run{Reason: "accept", Applied: 2}); got != "AI triage: 2 applied" {
		t.Fatalf("english summary = %q", got)
	}
}

func TestNavRailGroupsAITriageIcons(t *testing.T) {
	app, loop, st := keymapApp(t)
	enableTriage(st)
	app.cfg.Features.Triage = true
	app.hideSidebar = true
	app.triageState = triage.State{Classifications: map[string]triage.Classification{
		"m1": {MessageID: "m1", Suggestion: &triage.Suggestion{Action: config.TriageActTrash, Decision: triage.DecisionPending}},
		"m2": {MessageID: "m2", Suggestion: &triage.Suggestion{Action: config.TriageActArchive, Decision: triage.DecisionPending}},
	}}
	tt := ui.NewTester(app.RenderMain, 1280, 800)
	tt.Frame()
	if _, ok := tt.Find("KI-Triage"); !ok {
		t.Fatalf("expected grouped KI-Triage rail button when sidebar is hidden, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("KI: Papierkorb"); ok {
		t.Fatal("expected individual AI triage trash rail icon to be collapsed into the group")
	}
	if _, ok := tt.Find("KI: Archivieren"); ok {
		t.Fatal("expected individual AI triage archive rail icon to be collapsed into the group")
	}
	// Total badge should show 2.
	if !tt.HasExactText("2") {
		t.Fatalf("expected total badge 2 on grouped rail button, texts=%v", tt.Texts())
	}
	// Rail captions should be visible.
	for _, cap := range []string{"Fokus", "KI", "Neu", "Action", "Später"} {
		if !tt.HasExactText(cap) {
			t.Fatalf("expected rail caption %q, texts=%v", cap, tt.Texts())
		}
	}

	// Expanded sidebar shows a collapsible "KI-Vorschläge" header that folds the action rows.
	app.hideSidebar = false
	app.notifyUI()
	loop.drain()
	tt.Frame()
	if !tt.HasExactText("KI-Vorschläge") || !tt.HasExactText("Papierkorb") {
		t.Fatalf("expected expanded AI suggestions group, texts=%v", tt.Texts())
	}
	mustClick(t, tt, "KI-Vorschläge")
	tt.Frame()
	if tt.HasExactText("Papierkorb") {
		t.Fatalf("expected Papierkorb to hide after collapsing KI-Vorschläge, texts=%v", tt.Texts())
	}
}
