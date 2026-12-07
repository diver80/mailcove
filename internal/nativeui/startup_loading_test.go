package nativeui

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/secretstore"
	"github.com/diver80/mailcove/internal/triage"
)

// A slow start must not look like a lost setup: until the engine has answered the account list,
// desktop and phone show a loading state instead of the welcome/onboarding card.
func TestStartupShowsLoadingInsteadOfOnboarding(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Direct.Mode = config.EngineDirect
	cfg.Language = "de"
	loadCfg := func() (config.Config, error) { return cfg, nil }
	saveCfg := func(next config.Config) error { cfg = next; return nil }
	eng, err := mailengine.New(mailengine.Options{
		DBPath:       filepath.Join(dir, "mailcove.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: loadCfg,
		ConfigSaver:  saveCfg,
	})
	if err != nil {
		t.Fatalf("mailengine.New: %v", err)
	}
	defer func() { _ = eng.Close() }()

	app := NewApp(Options{ConfigLoader: loadCfg, ConfigSaver: saveCfg, Store: triage.NewStoreAt(dir), Direct: eng})
	app.SetHooks(func(func()) {}, nil, nil, nil, nil)
	app.engineReady = true
	app.refreshing = true
	app.loading = true

	const onboarding = "IMAP/SMTP-Konto verbinden"
	const loadingAccounts = "MailCove lädt deine Konten…"
	desk := ui.NewTester(app.RenderMain, 1280, 820)
	phone := ui.NewTester(app.reactiveTestView(func() {
		app.winW, app.winH = 380, 760
		app.renderPhone()
	}), 380, 760)

	for name, tt := range map[string]*ui.Tester{"desktop": desk, "phone": phone} {
		tt.Frame()
		if !tt.HasText(loadingAccounts) {
			t.Fatalf("%s: expected the account loading state while accounts are unknown", name)
		}
		if tt.HasText(onboarding) {
			t.Fatalf("%s: onboarding must not show before the account list is loaded", name)
		}
	}

	// The account list failed and the refresh ended: offer a retry, still no onboarding.
	app.refreshing = false
	app.loading = false
	app.lastLoadWarning = "Konten: timeout"
	app.NotifyUI()
	for name, tt := range map[string]*ui.Tester{"desktop": desk, "phone": phone} {
		tt.Frame()
		if !tt.HasText("Erneut versuchen") || !tt.HasText("Konten: timeout") {
			t.Fatalf("%s: expected retry with the load error after a failed account list", name)
		}
		if tt.HasText(onboarding) {
			t.Fatalf("%s: onboarding must not show after a failed account list", name)
		}
	}

	// The engine answered: no account configured, so the onboarding card is right now.
	app.applyLoadedAccounts(nil)
	for name, tt := range map[string]*ui.Tester{"desktop": desk, "phone": phone} {
		tt.Frame()
		if !tt.HasText(onboarding) {
			t.Fatalf("%s: expected onboarding once the engine reported no accounts", name)
		}
		if tt.HasText(loadingAccounts) {
			t.Fatalf("%s: loading state must disappear once accounts are loaded", name)
		}
	}
}
