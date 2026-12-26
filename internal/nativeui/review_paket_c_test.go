package nativeui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/secretstore"
	"github.com/diver80/mailcove/internal/triage"
)

type blockingCertDirectController struct {
	*mailengine.Engine
	gate   chan struct{}
	wantFP string
}

func (b *blockingCertDirectController) TestAccount(ctx context.Context, acc config.DirectAccount, password string) mailengine.AccountTestResult {
	if b.gate != nil {
		<-b.gate
	}
	return mailengine.AccountTestResult{
		IMAPOK:    false,
		IMAPError: "x509: certificate signed by unknown authority",
		IMAPUntrusted: &mailengine.UntrustedCertInfo{
			Service:     "IMAP",
			Host:        acc.IMAPHost,
			Port:        acc.IMAPPort,
			Fingerprint: b.wantFP,
			NotAfter:    time.Now().Add(24 * time.Hour),
			SelfSigned:  true,
		},
		SMTPOK: true,
	}
}

func TestDirectAccountStaleTestCallbackIgnoredAndHostChangeClearsCert(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Direct.Mode = config.EngineDirect
	eng, err := mailengine.New(mailengine.Options{
		DBPath:  filepath.Join(dir, "mail.db"),
		Secrets: secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) {
			return cfg, nil
		},
	})
	if err != nil {
		t.Fatalf("mailengine.New: %v", err)
	}
	defer eng.Close()

	gate := make(chan struct{})
	ctrl := &blockingCertDirectController{
		Engine: eng,
		gate:   gate,
		wantFP: strings.Repeat("ef", 32),
	}
	loadCfg := func() (config.Config, error) { return cfg, nil }
	store := triage.NewStoreAt(filepath.Join(dir, "triage"))
	bc := backend.New(backend.Options{
		Engine:     eng,
		Events:     eng.Events(),
		Store:      store,
		LoadConfig: loadCfg,
		Version:    "test",
	})
	app := NewApp(Options{
		Backend:      bc,
		Direct:       ctrl,
		Store:        store,
		ConfigLoader: loadCfg,
		Version:      "test",
	})

	updates := make(chan func(), 8)
	app.SetHooks(func(fn func()) { updates <- fn }, nil, nil, nil, nil)

	app.OpenDirectModal(0)
	app.direct.accEmail = "user@example.org"
	app.direct.accPassword = "secret"
	app.direct.imapHost = "127.0.0.1"
	app.direct.imapPort = "1143"
	app.direct.imapTLS = "starttls"
	app.direct.smtpHost = "127.0.0.1"
	app.direct.smtpPort = "1025"
	app.direct.smtpTLS = "starttls"

	// Start test, then reset form before the goroutine finishes.
	app.testDirectAccountForm(context.Background())
	app.resetDirectAccountForm()
	close(gate)

	select {
	case fn := <-updates:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stale test callback")
	}
	if len(app.direct.pendingUntrustedCerts) != 0 || app.direct.accStatusMsg != "" {
		t.Fatalf("stale callback mutated reset form: certs=%d msg=%q", len(app.direct.pendingUntrustedCerts), app.direct.accStatusMsg)
	}

	// Now run a fresh test (the closed gate no longer blocks) and verify changing IMAP host clears the
	// pending cert card.
	app.direct.accEmail = "user@example.org"
	app.direct.accPassword = "secret"
	app.direct.imapHost = "127.0.0.1"
	app.direct.imapPort = "1143"
	app.direct.smtpHost = "127.0.0.1"
	app.direct.smtpPort = "1025"
	app.testDirectAccountForm(context.Background())
	for late := time.After(5 * time.Second); len(app.direct.pendingUntrustedCerts) == 0; { // other updates may come first
		select {
		case fn := <-updates:
			fn()
		case <-late:
			t.Fatal("timed out waiting for fresh test callback")
		}
	}
	if len(app.direct.pendingUntrustedCerts) != 1 {
		t.Fatalf("expected 1 pending untrusted cert, got %d", len(app.direct.pendingUntrustedCerts))
	}

	// Changing host invalidates pending cert on next render and prevents blind trust.
	app.direct.imapHost = "mail.other-host.example"
	tt := ui.NewTester(app.RenderMain, 1100, 800)
	tt.Frame()
	if len(app.direct.pendingUntrustedCerts) != 0 {
		t.Fatalf("expected host edit to clear pendingUntrustedCerts, got %d", len(app.direct.pendingUntrustedCerts))
	}
}

func TestBulkTriageApplyRequiresSecondClick(t *testing.T) {
	app, _, _ := keymapApp(t)

	// Single archive applies immediately.
	if !app.confirmBulkTriageApply(config.TriageActArchive, []string{"m1"}) {
		t.Fatal("single archive should not require double confirmation")
	}

	// Multiple archive requires confirmation on first click, succeeds on second.
	if app.confirmBulkTriageApply(config.TriageActArchive, []string{"m1", "m2"}) {
		t.Fatal("first click on multi-mail archive must require confirmation")
	}
	if !app.confirmBulkTriageApply(config.TriageActArchive, []string{"m1", "m2"}) {
		t.Fatal("second click on multi-mail archive must confirm")
	}

	// Multiple trash also requires confirmation on first click, succeeds on second.
	if app.confirmBulkTriageApply(config.TriageActTrash, []string{"m3", "m4"}) {
		t.Fatal("first click on multi-mail trash must require confirmation")
	}
	if !app.confirmBulkTriageApply(config.TriageActTrash, []string{"m3", "m4"}) {
		t.Fatal("second click on multi-mail trash must confirm")
	}
}

func TestGlobalShortcutsBlockedWhileModalOpen(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.settings.open = true

	tt := ui.NewTester(app.RenderMain, 1280, 800)
	tt.Frame()

	tt.Key(ui.Cmd, ui.KeyN)
	tt.Key(ui.Cmd, ui.KeyJ)
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()

	if app.composeOpen {
		t.Fatal("Cmd+N must not open compose while Settings modal is open")
	}
	if app.showCopilot {
		t.Fatal("Cmd+J must not toggle copilot while Settings modal is open")
	}
	if app.cmdPaletteOpen() {
		t.Fatal("Cmd+K must not open command palette over another modal")
	}
	if app.focusSearch {
		t.Fatal("Cmd+F must not focus background search while Settings modal is open")
	}

	// When no modal is open, Cmd+K opens the command palette cleanly.
	app.settings.open = false
	app.NotifyUI()
	tt.Frame()

	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if !app.cmdPaletteOpen() {
		t.Fatal("Cmd+K should open command palette when no modal is open")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.cmdPaletteOpen() {
		t.Fatal("Escape should close command palette")
	}
}

func TestTriageReviewRendersOnPhoneViewport(t *testing.T) {
	app, _, st := keymapApp(t)
	enableTriage(st)
	app.cfg.Features.Triage = true
	app.cfg.Mailbox.TriageJobs = []config.TriageJob{config.DefaultTriageJob()}
	app.winW = 390
	app.triageState = triage.State{Classifications: map[string]triage.Classification{
		"m1": {
			MessageID: "m1",
			Subject:   "Newsletter",
			From:      "news@example.org",
			Suggestion: &triage.Suggestion{
				Action:     config.TriageActTrash,
				Confidence: 0.96,
				Reason:     "Promotional digest",
				Decision:   triage.DecisionPending,
			},
		},
	}}
	app.triageRev.open = true
	app.triageRev.expanded = map[string]bool{config.TriageActTrash: true}
	app.triageRev.runs = []triage.Run{{
		ID:        "run-1",
		Reason:    "manual",
		StartedAt: time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339),
		Applied:   1,
	}}

	tt := ui.NewTester(app.RenderMain, 390, 844)
	tt.Frame()
	if !app.isPhone() {
		t.Fatal("expected phone layout at 390px")
	}
	if _, ok := tt.Find("KI-Triage"); !ok {
		t.Fatalf("expected KI-Triage dialog header on phone, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Rückgängig"); !ok {
		t.Fatalf("expected Undo button in phone triage review, texts=%v", tt.Texts())
	}
}
