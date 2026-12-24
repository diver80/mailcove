package nativeui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/diagnostics"
)

// diagTestApp has two accounts with personal data and mails with subjects in the list.
func diagTestApp(t *testing.T) (*App, *uiLoop, *testStack, string) {
	t.Helper()
	app, loop, st := updateTestApp(t)
	dir := t.TempDir()
	app.opts.CrashDir = dir
	app.cfg.Direct.Accounts = []config.DirectAccount{
		{ID: "acc1", Name: "Firma Postfach", Email: "max.muster@firma.example", Username: "mmuster", IMAPHost: "mail.firma.example", SMTPHost: "smtp.firma.example", Enabled: true},
		{ID: "acc2", Email: "max@gmail.com", IMAPHost: "imap.gmail.com", AuthType: "xoauth2", OAuthProvider: "google", Enabled: true},
	}
	app.syncErrors = map[string]string{"acc1": "IMAP login: authentication failed for mmuster"}
	app.cfg.Features.Assistant = true
	app.cfg.AI.Default = config.ProviderConfig{Backend: "openai", Endpoint: "https://ai.firma.example/v1", Model: "/Users/max/models/x.gguf"}
	origHome := userHomeDir
	userHomeDir = func() (string, error) { return "/Users/max", nil }
	t.Cleanup(func() { userHomeDir = origHome })
	return app, loop, st, dir
}

// The preview shows version and coarse account facts, and none of the personal data, mail
// subjects or senders, AI endpoint or model path.
func TestDiagnosticsPreviewIsScrubbed(t *testing.T) {
	app, loop, _, dir := diagTestApp(t)
	crash := filepath.Join(dir, "crash-20261224-063100-4242.log")
	if err := os.WriteFile(crash, []byte("mailcove 0.10.31 darwin/arm64\npanic: nil map for max.muster@firma.example in /Users/max/src\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var copied string
	origClip := writeClipboardText
	writeClipboardText = func(s string) { copied = s }
	t.Cleanup(func() { writeClipboardText = origClip })
	var opened []string
	origOpen := openExternalURLFn
	openExternalURLFn = func(u string) error { opened = append(opened, u); return nil }
	t.Cleanup(func() { openExternalURLFn = origOpen })

	app.openDiagnostics(true)
	if !loop.waitUntil(t, 3*time.Second, func() bool { return !app.diag.loading && app.diag.text != "" }) {
		t.Fatal("diagnostics not built")
	}
	text := app.diag.text
	for _, want := range []string{"Version: 0.10.31", "Accounts: 2", "custom host · auth: password · state: error (auth_failed)",
		"gmail.com · auth: oauth2 (google)", "AI backend: openai", "panic: nil map for <email> in ~/src"} {
		if !strings.Contains(text, want) {
			t.Errorf("preview misses %q:\n%s", want, text)
		}
	}
	for _, leak := range []string{"max.muster", "firma", "mmuster", "max@gmail.com", "Firma Postfach", "acc1",
		"ai.firma.example", "x.gguf", "/Users/max", "Eins", "Zwei", "Drei", "alice@acme.de", "Alice", "Bob"} {
		if strings.Contains(text, leak) {
			t.Errorf("preview leaks %q:\n%s", leak, text)
		}
	}

	tt := ui.NewTester(app.RenderMain, 1380, 900)
	tt.Frame()
	if !tt.HasText("Fehler melden") || !tt.HasText("Kopieren & GitHub öffnen") {
		t.Fatalf("dialog missing: %v", tt.Texts())
	}
	app.reportProblem()
	if copied != text {
		t.Fatal("report must copy exactly the previewed text")
	}
	if len(opened) != 1 || opened[0] != diagnostics.IssueURL || strings.Contains(opened[0], "Version") {
		t.Fatalf("opened %v", opened)
	}
}

// The crash hint shows once per crash log: the next start with the same config stays quiet,
// the current run's own log never counts.
func TestCrashHintShownOnce(t *testing.T) {
	app, loop, st, dir := diagTestApp(t)
	cur := filepath.Join(dir, "crash-20261224-090000-2.log")
	_ = os.WriteFile(cur, []byte("mailcove header only\n"), 0o600)
	app.opts.CrashLogPath = cur
	app.CheckPreviousCrash()
	loop.waitUntil(t, 200*time.Millisecond, func() bool { return false })
	if app.diag.crashHint {
		t.Fatal("no previous crash: no hint")
	}

	old := filepath.Join(dir, "crash-20261223-090000-1.log")
	_ = os.WriteFile(old, []byte("mailcove header\npanic: boom\n"), 0o600)
	app.diag.crashChecked = false
	app.CheckPreviousCrash()
	if !loop.waitUntil(t, 3*time.Second, func() bool { return app.diag.crashHint }) {
		t.Fatal("crash hint not shown")
	}
	tt := ui.NewTester(app.RenderMain, 1380, 900)
	tt.Frame()
	if !tt.HasText("MailCove wurde unerwartet beendet – Diagnose kopieren?") {
		t.Fatalf("crash banner missing: %v", tt.Texts())
	}
	if !loop.waitUntil(t, 3*time.Second, func() bool { c, _ := st.box.load(); return c.App.CrashHintSeen == filepath.Base(old) }) {
		t.Fatal("seen crash not persisted")
	}

	next := st.newApp()
	nextLoop := attachUILoop(next, nil)
	next.opts.CrashDir = dir
	next.CheckPreviousCrash()
	nextLoop.waitUntil(t, 300*time.Millisecond, func() bool { return false })
	if next.diag.crashHint {
		t.Fatal("crash hint must show only once")
	}
}

// Phone parity: "Copy diagnostics" and "Report a problem …" are in Settings on the phone too,
// and the preview dialog opens there.
func TestDiagnosticsSettingsOnPhone(t *testing.T) {
	app, loop, _, _ := diagTestApp(t)
	app.OpenSettings()
	ph := ui.NewTester(app.RenderMain, 390, 4000)
	ph.Frame()
	ph.Frame()
	if !app.isPhone() || !ph.HasText("Diagnose kopieren") || !ph.HasText("Fehler melden …") {
		t.Fatalf("phone settings miss diagnostics (phone=%v): %v", app.isPhone(), ph.Texts())
	}
	app.settings.open = false
	app.openDiagnostics(false)
	if !loop.waitUntil(t, 3*time.Second, func() bool { return !app.diag.loading }) {
		t.Fatal("diagnostics not built")
	}
	app.NotifyUI()
	ph.Frame()
	if !ph.HasText("Das ist der genaue Text, der kopiert wird. Prüfe ihn vor dem Teilen.") || !ph.HasText("Kopieren") {
		t.Fatalf("phone preview missing: %v", ph.Texts())
	}
	app.SetLanguage("en")
	app.NotifyUI()
	ph.Frame()
	if !ph.HasText("This is the exact text that gets copied. Check it before sharing.") || !ph.HasText("Copy & open GitHub") {
		t.Fatalf("english preview missing: %v", ph.Texts())
	}
}
