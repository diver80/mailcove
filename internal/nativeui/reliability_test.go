package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/events"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/secretstore"
	"github.com/diver80/mailcove/internal/triage"
)

// Finding 1: Corrupt config.json surfaces a clear bilingual banner on both Desktop and Phone
// and prevents any UI save path from overwriting the file with defaults.
func TestCorruptConfigBannerDesktopPhoneAndSaveRefused(t *testing.T) {
	corruptErr := &config.CorruptConfigError{
		Path:           "/tmp/fake/config.json",
		QuarantinePath: "/tmp/fake/config.json.broken-20260101-120000",
		Err:            errors.New("invalid character '}'"),
	}
	var saveCalls atomic.Int32
	app := NewApp(Options{
		ConfigLoader: func() (config.Config, error) { return config.Default(), corruptErr },
		ConfigSaver: func(config.Config) error {
			saveCalls.Add(1)
			return nil
		},
		Store: triage.NewStoreAt(t.TempDir()),
	})
	if app.ConfigLoadError() == "" {
		t.Fatal("expected ConfigLoadError to be populated on corrupt config load")
	}

	// Attempt several UI persistence paths: NONE may call ConfigSaver.
	app.SetLanguage("en")
	app.persistCalendarView()
	app.persistHiddenCalendars()
	app.persistLayoutPrefs()
	app.SetWebPreviewAutoEnabled(true)
	app.SaveSettings()
	time.Sleep(30 * time.Millisecond)
	if n := saveCalls.Load(); n != 0 {
		t.Fatalf("ConfigSaver was called %d times after failed config load; must be 0", n)
	}

	// Desktop render must show the config error banner & quarantine copy path.
	ttDesktop := ui.NewTester(func() {
		app.winW, app.winH = 1200, 800
		app.renderMainBody(ui.Current(), ui.Size{Width: 1200, Height: 800})
	}, 1200, 800)
	ttDesktop.Frame()
	if !hasTextContaining(ttDesktop, "config.json") || !hasTextContaining(ttDesktop, "broken-20260101-120000") {
		t.Fatalf("desktop missing corrupt config banner; texts=%v", ttDesktop.Texts())
	}

	// Phone render must also show the config error banner.
	ttPhone := ui.NewTester(func() {
		app.winW, app.winH = 360, 740
		app.renderPhone()
	}, 360, 740)
	ttPhone.Frame()
	if !hasTextContaining(ttPhone, "config.json") || !hasTextContaining(ttPhone, "broken-20260101-120000") {
		t.Fatalf("phone missing corrupt config banner; texts=%v", ttPhone.Texts())
	}
}

// Finding 3: Outbox modal displays a bilingual warning + Retry/Discard for outcome_unknown rows
// and hides bulk "Send All Now" when no auto-sendable items remain.
func TestOutboxModalOutcomeUnknownUI(t *testing.T) {
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	cfg.Language = "en"
	app := NewApp(Options{
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(config.Config) error { return nil },
		Store:        triage.NewStoreAt(t.TempDir()),
	})
	app.outboxOpen = true
	app.outboxItems = []backend.OutboxEntry{{
		ID:         "ob-unk",
		AccountID:  "acc1",
		FromEmail:  "me@example.org",
		Recipients: []string{"bob@example.org"},
		Subject:    "Ambiguous Mail",
		Status:     mailengine.OutboxStatusOutcomeUnknown,
		Attempts:   1,
		LastError:  "delivery outcome unknown after restart",
	}}

	tt := ui.NewTester(func() {
		app.winW, app.winH = 1000, 700
		app.renderOutboxModal()
	}, 1000, 700)
	tt.Frame()
	if !hasTextContaining(tt, "Outcome unknown") {
		t.Fatalf("expected Outcome unknown status label; texts=%v", tt.Texts())
	}
	if !hasTextContaining(tt, "check your Sent folder") {
		t.Fatalf("expected Sent-folder hint for outcome_unknown; texts=%v", tt.Texts())
	}
	if !tt.HasText("Retry") || !tt.HasText("Discard") {
		t.Fatalf("expected manual Retry and Discard buttons; texts=%v", tt.Texts())
	}
	if tt.HasText("Send All Now") {
		t.Fatalf("bulk Send All Now must not appear when only outcome_unknown items exist")
	}
}

// Finding 5: a mail with an undo countdown is in the local outbox before the app quits, and is held
// while the question about quitting is open.
func TestPendingSendIsInOutboxBeforeQuit(t *testing.T) {
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	var cmu sync.Mutex
	eng, err := mailengine.New(mailengine.Options{
		DBPath:       filepath.Join(t.TempDir(), "quit-outbox.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { cmu.Lock(); defer cmu.Unlock(); return cfg, nil },
		ConfigSaver:  func(c config.Config) error { cmu.Lock(); cfg = c; cmu.Unlock(); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	acc, err := eng.SaveAccount(context.Background(), config.DirectAccount{
		Name: "Work", Email: "me@example.org",
		IMAPHost: "127.0.0.1", IMAPPort: 1, SMTPHost: "127.0.0.1", SMTPPort: 1,
	}, "pw")
	if err != nil {
		t.Fatal(err)
	}

	loadCfg := func() (config.Config, error) { cmu.Lock(); defer cmu.Unlock(); return cfg, nil }
	app := NewApp(Options{
		ConfigLoader: loadCfg,
		ConfigSaver:  func(c config.Config) error { cmu.Lock(); cfg = c; cmu.Unlock(); return nil },
		Direct:       eng,
		Backend:      backend.New(backend.Options{Engine: eng, LoadConfig: loadCfg}),
		Store:        triage.NewStoreAt(t.TempDir()),
	})
	app.readOnly = false
	uiQueue := make(chan func(), 64)
	app.SetHooks(func(fn func()) { uiQueue <- fn }, nil, nil, nil, nil)
	run := func(what string, done func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !done(); {
			select {
			case fn := <-uiQueue:
				fn()
			case <-time.After(10 * time.Millisecond):
			}
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}
	app.enqueuePendingSend(backend.ComposeRequest{
		AccountID: acc.ID, To: []string{"bob@example.org"}, Subject: "Saved on Quit", Body: "Must survive exit",
	}, "quit-nonce-1", composeDraftBackup{}, 15)
	app.WaitPendingHandover()
	if !app.AskQuitWithPendingSends() || !app.sendQuitAsk {
		t.Fatal("quitting must ask while the countdown runs")
	}
	held := func(want bool) func() bool {
		return func() bool {
			items, _ := eng.ListOutbox(context.Background())
			return len(items) == 1 && (items[0].HeldAt > 0) == want
		}
	}
	run("the countdown goes on behind the question", held(true))
	run("the bar knows no entry", func() bool { return len(app.pendingSends) == 1 && app.pendingSends[0].OutboxID != "" })
	app.sendQuitAsk = false // "Don't quit"
	ui.NewTester(app.renderQuitPendingSendsModal, 800, 600).Frame()
	run("the countdown must go on", held(false))
	app.AskQuitWithPendingSends()
	run("held again", held(true))
	app.sendQuitAsk, app.sendQuitConfirmed = false, true // "Send later & quit"
	if app.AskQuitWithPendingSends() {
		t.Fatal("asked twice")
	}
	items, err := eng.ListOutbox(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Subject != "Saved on Quit" || items[0].Status != mailengine.OutboxStatusQueued {
		t.Fatalf("expected 1 queued outbox item, got %+v", items)
	}
}

// Finding 6: Dirty non-encrypted compose is saved on quit & suspend; dirty encrypted compose
// is NEVER saved unencrypted and triggers HasDirtyEncryptedCompose + bilingual quit modal.
func TestComposeQuitAndSuspendSaveAndEncryptedGuard(t *testing.T) {
	app := newAuditApp(t, nil)
	app.OpenComposeNew()
	app.composeAccountID = "acc1"
	app.composeTo = "bob@example.org"
	app.composeSubject = "Unencrypted Draft"
	app.composeBody = "Important notes"
	app.composeBaseline = "initial-empty"

	if app.HasDirtyEncryptedCompose() {
		t.Fatal("plain compose must not report HasDirtyEncryptedCompose")
	}
	if !app.FlushComposeDraftOnQuit() {
		t.Fatal("expected FlushComposeDraftOnQuit to save dirty plain compose")
	}
	if got := len(app.rpc.find("compose.draft")); got != 1 {
		t.Fatalf("expected 1 compose.draft call on quit, got %d", got)
	}
	// A second call right after must be a no-op since baseline was updated.
	if app.FlushComposeDraftOnQuit() {
		t.Fatal("expected second FlushComposeDraftOnQuit to be a no-op")
	}

	// Dirty plain compose on mobile suspend forces immediate auto-save even when dirtyAt is fresh.
	app.composeBody = "Edited right before Android suspend"
	app.composeDirtyAt = time.Now()
	app.composeAutoSaveLast = time.Now()
	app.FlushComposeDraftOnSuspend()
	app.waitFor(t, "suspend compose.draft", func() bool { return len(app.rpc.find("compose.draft")) == 2 })

	// Now test dirty encrypted compose: NEVER auto-saved on quit or suspend.
	app.composeSubject = "Secret Draft"
	app.composeBody = "Top secret text"
	app.composeEncrypt = true
	if !app.HasDirtyEncryptedCompose() {
		t.Fatal("expected HasDirtyEncryptedCompose == true for dirty encrypted compose")
	}
	if app.FlushComposeDraftOnQuit() {
		t.Fatal("FlushComposeDraftOnQuit must NOT save encrypted compose unencrypted")
	}
	app.FlushComposeDraftOnSuspend()
	time.Sleep(30 * time.Millisecond)
	if got := len(app.rpc.find("compose.draft")); got != 2 {
		t.Fatalf("encrypted compose triggered compose.draft (count=%d, want 2)", got)
	}

	// Verify bilingual quit confirmation modal renders cleanly.
	app.composeQuitAsk = true
	tt := ui.NewTester(func() {
		app.winW, app.winH = 1000, 700
		app.renderQuitEncryptedComposeModal()
	}, 1000, 700)
	tt.Frame()
	if !hasTextContaining(tt, "Verschlüsselte E-Mail") || !tt.HasText("Verwerfen & Beenden") {
		t.Fatalf("expected encrypted quit modal texts, got %v", tt.Texts())
	}
}

type blockingDraftRPC struct {
	mu             sync.Mutex
	calls          []string
	draftStarted   chan struct{}
	releaseDraft   chan struct{}
	startedOnce    sync.Once
	discardDraftID string
}

func (b *blockingDraftRPC) Connected() bool { return true }

func (b *blockingDraftRPC) Call(_ context.Context, method string, params any) (json.RawMessage, error) {
	b.mu.Lock()
	b.calls = append(b.calls, method)
	b.mu.Unlock()
	switch method {
	case "compose.draft":
		b.startedOnce.Do(func() { close(b.draftStarted) })
		<-b.releaseDraft
		return json.RawMessage(`{"ok":true,"draftId":"orphan-draft-99"}`), nil
	case "compose.send":
		return json.RawMessage(`{"ok":true,"sent":true}`), nil
	case "compose.discardDraft":
		if m, ok := params.(map[string]any); ok {
			b.mu.Lock()
			if id, ok := m["draftId"].(string); ok {
				b.discardDraftID = id
			}
			b.mu.Unlock()
		}
		return json.RawMessage(`{"ok":true}`), nil
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (b *blockingDraftRPC) count(method string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, c := range b.calls {
		if c == method {
			n++
		}
	}
	return n
}

// Finding 7: Sending while an autosave is in flight cleans up the late orphan draft on IMAP.
func TestSendWhileAutoSaveInFlightDeletesOrphanDraft(t *testing.T) {
	rpc := &blockingDraftRPC{
		draftStarted: make(chan struct{}),
		releaseDraft: make(chan struct{}),
	}
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	undoZero := 0
	cfg.App.UndoSendSeconds = &undoZero
	box := newCfgBox(cfg)
	bc := backend.New(backend.Options{
		Engine:     rpc,
		Events:     events.NewHub(),
		Store:      triage.NewStoreAt(t.TempDir()),
		LoadConfig: box.load,
		Version:    "test",
	})
	app := NewApp(Options{
		ConfigLoader: box.load,
		ConfigSaver:  box.save,
		Backend:      bc,
		Store:        triage.NewStoreAt(t.TempDir()),
	})
	uiQ := make(chan func(), 256)
	app.SetHooks(func(fn func()) { uiQ <- fn }, nil, nil, nil, nil)
	drain := func(cond func() bool, label string) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for !cond() {
			select {
			case fn := <-uiQ:
				fn()
			case <-tick.C:
			case <-deadline:
				t.Fatalf("timed out waiting for %s", label)
			}
		}
	}

	app.OpenComposeNew()
	app.composeAccountID = "acc1"
	app.composeTo = "bob@example.org"
	app.composeSubject = "Race test"
	app.composeBody = "Body text"
	app.composeBaseline = "empty"

	// Start autosave; wait until its compose.draft RPC is in flight.
	app.autoSaveDraft(context.Background(), app.composeSnapshot())
	<-rpc.draftStarted

	// Send immediately while autosave is still in flight.
	app.finalizeComposeSend(context.Background(), app.composeSessionSeq, app.buildComposeReq(false))
	drain(func() bool { return rpc.count("compose.send") == 1 && !app.composeOpen }, "compose.send & close")

	// Now let the racing autosave return its newly created draft ID.
	close(rpc.releaseDraft)
	drain(func() bool { return rpc.count("compose.discardDraft") == 1 }, "compose.discardDraft")

	rpc.mu.Lock()
	gotID := rpc.discardDraftID
	rpc.mu.Unlock()
	if gotID != "orphan-draft-99" {
		t.Fatalf("discardDraft got %q, want orphan-draft-99", gotID)
	}
}
