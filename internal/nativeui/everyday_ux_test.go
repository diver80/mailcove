package nativeui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
)

// Login and sync errors reach the user in plain words with a next step, in both languages,
// instead of raw (often German) server text.
func TestLocalizeErrorClassifiesMailErrors(t *testing.T) {
	cases := []struct {
		raw    string
		de, en string
	}{
		{"IMAP Anmeldung fehlgeschlagen (bob): NO [AUTHENTICATIONFAILED] Invalid credentials", "Passwort oder Benutzername abgelehnt", "Password or username rejected"},
		{"IMAP Anmeldung fehlgeschlagen (bob): NO [ALERT] Application-specific password required", "App-Passwort", "App Password"},
		{"SMTP Anmeldung fehlgeschlagen (bob): 534-5.7.9 Please log in with your web browser", "App-Passwort", "App Password"},
		{"IMAP Verbindung zu imap.x.de:993 fehlgeschlagen: tls: failed to verify certificate: x509: certificate signed by unknown authority", "Sichere Verbindung", "Secure connection"},
		{"IMAP Verbindung zu imap.nope.invalid:993 fehlgeschlagen: dial tcp: lookup imap.nope.invalid: no such host", "Server nicht gefunden", "Server not found"},
		{"SMTP Verbindung zu smtp.x.de:465 fehlgeschlagen: dial tcp 1.2.3.4:465: connect: connection refused", "Verbindung zum Server fehlgeschlagen", "Could not connect"},
		{"IMAP Verbindung zu imap.x.de:993 fehlgeschlagen: dial tcp 1.2.3.4:993: i/o timeout", "Zeitüberschreitung", "Timed out"},
		{"IMAP Anmeldung fehlgeschlagen: NO IMAP access is disabled for this account", "IMAP-Zugriff ist deaktiviert", "IMAP access is disabled"},
		{"SMTP DATA fehlgeschlagen: 552 5.2.2 Mailbox full (quota exceeded)", "Speicherlimit", "Storage quota"},
		{"kein Passwort gespeichert für bob@example.org", "Kein Passwort gespeichert", "No password stored"},
		{"claude CLI nicht im PATH gefunden / not found in PATH", "KI-Programm (CLI) nicht gefunden", "AI CLI tool not found"},
		{"network offline", "Keine Internetverbindung", "No internet connection"},
		{"feature_disabled: assistant", "KI-Assistent ist ausgeschaltet", "AI assistant is switched off"},
	}
	for _, c := range cases {
		err := errors.New(c.raw)
		if got := localizeError(err, "de"); !strings.Contains(got, c.de) {
			t.Errorf("de %q -> %q, want %q", c.raw, got, c.de)
		}
		got := localizeError(err, "en")
		if !strings.Contains(got, c.en) {
			t.Errorf("en %q -> %q, want %q", c.raw, got, c.en)
		}
		if strings.Contains(got, "fehlgeschlagen") || strings.Contains(got, "gespeichert") {
			t.Errorf("en %q -> %q still carries German", c.raw, got)
		}
	}
	got := localizeError(errors.New("invalid_argument: keine gültige E-Mail-Adresse: bob@exmaple"), "en")
	if !strings.Contains(got, "Invalid email address") || !strings.Contains(got, "bob@exmaple") {
		t.Errorf("recipient error must name the address in English, got %q", got)
	}
}

// directFake is a DirectController double for the account form and the folder dialogs.
type directFake struct {
	DirectController
	mu        sync.Mutex
	testRes   mailengine.AccountTestResult
	tested    int
	saved     []config.DirectAccount
	deleted   []string
	emptied   []string
	folderCnt int
}

func (d *directFake) TestAccount(_ context.Context, _ config.DirectAccount, _ string) mailengine.AccountTestResult {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tested++
	return d.testRes
}

func (d *directFake) SaveAccount(_ context.Context, acc config.DirectAccount, _ string) (config.DirectAccount, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if acc.ID == "" {
		acc.ID = "acc-new"
	}
	d.saved = append(d.saved, acc)
	return acc, nil
}

func (d *directFake) SyncNow(context.Context, string) error { return nil }

func (d *directFake) AccountsStatus(context.Context) []mailengine.AccountSyncStatus { return nil }

func (d *directFake) AndroidPIMStatus(context.Context) mailengine.AndroidPIMStatus {
	return mailengine.AndroidPIMStatus{}
}

func (d *directFake) GoogleCalStatus(context.Context) mailengine.GoogleCalStatus {
	return mailengine.GoogleCalStatus{}
}

func (d *directFake) DeleteFolder(_ context.Context, _, folderID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.deleted = append(d.deleted, folderID)
	return nil
}

func (d *directFake) EmptyTrash(_ context.Context, accountID string) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.emptied = append(d.emptied, accountID)
	return d.folderCnt, nil
}

func (d *directFake) FolderMessageCount(context.Context, string, string) (int, error) {
	return d.folderCnt, nil
}

func (d *directFake) state() (tested, saved, deleted, emptied int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tested, len(d.saved), len(d.deleted), len(d.emptied)
}

// "Save & Sync" tests the login first: a refused login keeps the form filled, shows why, and
// only "Save anyway" stores the account.
func TestSaveAccountTestsLoginFirstAndOffersSaveAnyway(t *testing.T) {
	fd := &directFake{testRes: mailengine.AccountTestResult{
		IMAPError: "IMAP Anmeldung fehlgeschlagen (bob): NO [AUTHENTICATIONFAILED] Invalid credentials",
		SMTPError: "SMTP Anmeldung fehlgeschlagen (bob): 535 5.7.8 Authentication failed",
	}}
	app := newParityApp(t, fd, nil)
	app.storeLang("en")
	app.resetDirectAccountForm()
	d := &app.direct
	d.accEmail, d.accPassword = "bob@gmx.de", "wrong"
	app.onDirectEmailChanged(d.accEmail)
	if d.presetID != "gmx" || d.imapHost != "imap.gmx.net" {
		t.Fatalf("gmx.de must pick the GMX preset at once, got %q %q", d.presetID, d.imapHost)
	}

	app.saveDirectAccountForm(context.Background(), false)
	app.waitFor(t, "login test", func() bool { return !d.accBusy })
	if _, saved, _, _ := fd.state(); saved != 0 {
		t.Fatal("a refused login must not save the account")
	}
	if d.accEmail != "bob@gmx.de" || d.accPassword != "wrong" {
		t.Fatalf("form must stay filled, got %q / %q", d.accEmail, d.accPassword)
	}
	if !d.accStatusErr || !strings.Contains(d.accStatusMsg, "Password or username rejected") || strings.Contains(d.accStatusMsg, "fehlgeschlagen") {
		t.Fatalf("expected a plain English reason, got %q", d.accStatusMsg)
	}
	if !d.accSaveAnywayReady {
		t.Fatal("expected the Save anyway choice")
	}

	app.saveDirectAccountForm(context.Background(), true)
	app.waitFor(t, "forced save", func() bool { _, saved, _, _ := fd.state(); return saved == 1 && !d.accBusy })
	if tested, _, _, _ := fd.state(); tested != 1 {
		t.Fatalf("Save anyway must not test again, tested %d times", tested)
	}
}

// Typing an address picks the provider from a local table; unknown domains ask the domain's
// autoconfig and then Mozilla's ISPDB (HTTPS only, off the UI thread), and stale answers are ignored.
func TestAccountAutodiscoveryFromEmail(t *testing.T) {
	app := newParityApp(t, &directFake{}, nil)
	app.storeLang("en")
	app.resetDirectAccountForm()
	d := &app.direct
	if d.presetID != "auto" {
		t.Fatalf("a new account starts on auto-detect, not a provider: %q", d.presetID)
	}
	for email, want := range map[string]string{"a@googlemail.com": "gmail", "b@me.com": "icloud", "c@web.de": "webde", "d@outlook.com": "m365-oauth"} {
		app.resetDirectAccountForm()
		app.onDirectEmailChanged(email)
		if d.presetID != want {
			t.Errorf("%s -> %q, want %q", email, d.presetID, want)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/domain/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	mux.HandleFunc("/ispdb/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<clientConfig version="1.1"><emailProvider id="corp.example"><displayShortName>Corp</displayShortName>
<incomingServer type="imap"><hostname>imap.corp.example</hostname><port>993</port><socketType>SSL</socketType></incomingServer>
<outgoingServer type="smtp"><hostname>smtp.corp.example</hostname><port>587</port><socketType>STARTTLS</socketType></outgoingServer>
</emailProvider></clientConfig>`))
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	app.resetDirectAccountForm()
	d.autodiscoverDebounce = -1
	d.autodiscoverOpts = &config.AutodiscoverOptions{
		DomainURL:  func(dom string) string { return srv.URL + "/domain/" + dom },
		ISPDBURL:   func(dom string) string { return srv.URL + "/ispdb/" + dom },
		HTTPClient: srv.Client(),
	}
	d.accEmail = "eve@corp.example"
	app.onDirectEmailChanged(d.accEmail)
	if !d.autodiscoverBusy {
		t.Fatal("expected a background lookup for an unknown domain")
	}
	app.waitFor(t, "autodiscovery", func() bool { return !d.autodiscoverBusy })
	if d.imapHost != "imap.corp.example" || d.smtpHost != "smtp.corp.example" || d.smtpPort != "587" || d.smtpTLS != "starttls" {
		t.Fatalf("ISPDB result not applied: %s %s:%s/%s", d.imapHost, d.smtpHost, d.smtpPort, d.smtpTLS)
	}
	if !strings.Contains(d.autodiscoverNote, "Corp") {
		t.Fatalf("expected a note naming the provider, got %q", d.autodiscoverNote)
	}

	// A provider the user picked stays: later typing does not override it.
	app.resetDirectAccountForm()
	if p, ok := config.PresetByID("ionos"); ok {
		d.presetUserOverridden = true
		app.applyDirectPreset(p)
	}
	app.onDirectEmailChanged("x@gmail.com")
	if d.presetID != "ionos" {
		t.Fatalf("manual provider choice was overridden: %q", d.presetID)
	}
}

// English preset labels carry no German, and the Gmail OAuth hint names the English preset.
func TestProviderPresetLabelsAreBilingual(t *testing.T) {
	for _, p := range config.MailProviderPresets() {
		en := p.LocalizedLabel("en")
		for _, de := range []string{"Passwort", "eigene", "Benutzerdefiniert", "Anmeldung", "Automatisch"} {
			if strings.Contains(en, de) {
				t.Errorf("English label %q of %s contains German %q", en, p.ID, de)
			}
		}
		if p.LocalizedLabel("de") == "" {
			t.Errorf("%s has no German label", p.ID)
		}
	}
	if tbProfileLabel(mailengine.TBProfileInfo{Name: "default", IsDefault: true}, "en") != "default (default)" {
		t.Error("the Thunderbird default profile must be marked in English")
	}
}

// Deleting a folder names the number of mails and that they are gone for good; nothing is
// deleted before the user confirms.
func TestDeleteFolderDialogNamesCountAndPermanence(t *testing.T) {
	fd := &directFake{folderCnt: 42}
	app := newParityApp(t, fd, nil)
	app.engineReady = true
	app.OpenDeleteFolderDialog(backend.Folder{ID: "f9", AccountID: "acc1", Name: "Projekte", Path: "Projekte"})
	app.waitFor(t, "count", func() bool { return app.direct.ux.delFolderCount == 42 })
	tt := ui.NewTester(app.RenderMain, 1280, 820)
	tt.Frame()
	if !tt.HasText("42 Mails") || !tt.HasText("endgültig") {
		t.Fatalf("dialog must state the count and permanence: %v", tt.Texts())
	}
	if _, _, deleted, _ := fd.state(); deleted != 0 {
		t.Fatal("deleted before confirmation")
	}
	mustClick(t, tt, "Ordner und 42 Mails endgültig löschen")
	app.waitFor(t, "delete", func() bool { _, _, deleted, _ := fd.state(); return deleted == 1 })
}

// Emptying the Trash says how many mails go and that it is permanent.
func TestEmptyTrashDialogNamesCount(t *testing.T) {
	fd := &directFake{folderCnt: 7}
	app := newParityApp(t, fd, nil)
	app.storeLang("en")
	app.engineReady = true
	app.navID = "folder:trash1"
	app.OpenEmptyFolderDialog("acc1", "trash")
	app.waitFor(t, "count", func() bool { return app.direct.ux.emptyCount == 7 })
	tt := ui.NewTester(app.RenderMain, 1280, 820)
	tt.Frame()
	if !tt.HasText("7 emails will be permanently deleted") {
		t.Fatalf("expected count + permanence: %v", tt.Texts())
	}
	mustClick(t, tt, "Permanently delete 7 emails")
	app.waitFor(t, "empty", func() bool { _, _, _, emptied := fd.state(); return emptied == 1 })
}

// Cloud AI asks once before mail content leaves the device; local AI needs no consent; a
// switched-off assistant or a missing CLI explains what to do instead of failing.
func TestAIGateConsentAndSetup(t *testing.T) {
	app := newParityApp(t, nil, func(cfg *config.Config) {
		cfg.AI.Agent = config.ProviderConfig{Backend: "claude-api"}
		cfg.AI.Default = cfg.AI.Agent
	})
	ux := &app.direct.ux
	ready := true
	ux.aiReadyFn = func(config.AIConfig, string) (bool, string) {
		if ready {
			return true, ""
		}
		return false, "cli_missing"
	}
	ran := 0
	retry := func() { ran++ }
	if app.aiGate("claude-api", retry) {
		t.Fatal("cloud AI must ask first")
	}
	if !ux.consentOpen || ux.consentBackend != "claude-api" {
		t.Fatalf("consent sheet not open: %+v", ux.consentBackend)
	}
	tt := ui.NewTester(app.RenderMain, 1280, 820)
	tt.Frame()
	if !tt.HasText("Anthropic (Claude API)") {
		t.Fatalf("the sheet must name the service: %v", tt.Texts())
	}
	if !tt.HasText("Nur dieses Mal") || !tt.HasText("Abbrechen") {
		t.Fatalf("the sheet offers once / cancel: %v", tt.Texts())
	}
	mustClick(t, tt, "Immer erlauben")
	if ran != 1 {
		t.Fatalf("allowing must run the action once, ran %d", ran)
	}
	if cfg, _ := app.box.load(); len(cfg.AI.CloudConsentProviders) != 1 || cfg.AI.CloudConsentProviders[0] != "claude-api" {
		t.Fatalf("consent not stored: %v", cfg.AI.CloudConsentProviders)
	}
	if !app.aiGate("claude-api", retry) {
		t.Fatal("after consent the action runs directly")
	}
	if !app.aiGate("ollama", retry) {
		t.Fatal("local AI needs no consent")
	}

	ready = false
	if app.aiGate("claude-cli", retry) || !ux.aiSetupOpen || ux.aiSetupCode != "cli_missing" {
		t.Fatalf("missing CLI must open the setup hint: open=%v code=%q", ux.aiSetupOpen, ux.aiSetupCode)
	}
	app.NotifyUI()
	tt.Frame()
	if !tt.HasText("KI ist noch nicht bereit") || !tt.HasText("„claude“") {
		t.Fatalf("setup hint must name the program: %v", tt.Texts())
	}
	ux.aiSetupOpen = false

	app.cfg.Features.Assistant = false
	if app.aiGate("ollama", retry) || ux.aiSetupCode != "disabled" {
		t.Fatal("a switched-off assistant must explain where to turn it on")
	}
	if app.aiActionsVisible() {
		t.Fatal("AI buttons must hide while the assistant is off")
	}
}

// A typo in To/Cc/Bcc or an empty To stops the send while compose is still open, naming the
// address – instead of failing after the undo countdown.
func TestComposeRecipientCheckBeforeClosing(t *testing.T) {
	app := newParityApp(t, nil, func(cfg *config.Config) {
		v := 10
		cfg.App.UndoSendSeconds = &v
	})
	app.storeLang("en")
	app.composeOpen = true
	seq := app.composeSessionSeq
	app.finalizeComposeSend(context.Background(), seq, backend.ComposeRequest{To: []string{"bob@example.org"}, CC: []string{"carol@gmailcom"}})
	if !app.composeOpen || len(app.pendingSends) != 0 {
		t.Fatal("a bad address must keep compose open and nothing queued")
	}
	if !strings.Contains(app.direct.ux.composeRecipientErr, "carol@gmailcom") || !strings.Contains(app.direct.ux.composeRecipientErr, "not a valid email address") {
		t.Fatalf("error must name the address in English: %q", app.direct.ux.composeRecipientErr)
	}
	app.finalizeComposeSend(context.Background(), seq, backend.ComposeRequest{CC: []string{"carol@example.org"}})
	if !strings.Contains(app.direct.ux.composeRecipientErr, "“To”") {
		t.Fatalf("empty To must be named: %q", app.direct.ux.composeRecipientErr)
	}
	if bad, noTo := invalidRecipients(backend.ComposeRequest{To: []string{"Bob <bob@example.org>, alice@example.com"}}); len(bad) != 0 || noTo {
		t.Fatalf("valid lists must pass: %v %v", bad, noTo)
	}
}

// Closing Settings with unsaved edits asks first (✕, Close, Esc/outside click alike); without
// edits it closes at once.
func TestSettingsAskBeforeDroppingChanges(t *testing.T) {
	app := newParityApp(t, nil, nil)
	app.OpenSettings()
	app.requestCloseSettings()
	if app.settings.open {
		t.Fatal("unchanged settings close at once")
	}

	app.OpenSettings()
	app.settings.markRead = 2
	app.requestCloseSettings()
	if !app.settings.open || !app.direct.ux.settingsConfirmOpen {
		t.Fatal("unsaved changes must ask before closing")
	}
	tt := ui.NewTester(app.RenderMain, 1280, 820)
	tt.Frame()
	if !tt.HasText("Änderungen speichern?") {
		t.Fatalf("confirm missing: %v", tt.Texts())
	}
	mustClick(t, tt, "Verwerfen")
	if app.settings.open {
		t.Fatal("Discard must close")
	}

	// Save from the prompt writes the change.
	app.OpenSettings()
	app.settings.markRead = 2
	app.requestCloseSettings()
	app.NotifyUI()
	tt.Frame()
	mustClick(t, tt, "Speichern")
	if cfg, _ := app.box.load(); cfg.App.MarkRead != config.MarkReadNever || app.settings.open {
		t.Fatalf("Save from the prompt must store and close: %q open=%v", cfg.App.MarkRead, app.settings.open)
	}
}

// The AI and triage switches and read-only live in Settings, not only in config.json.
func TestSettingsAISwitchesSave(t *testing.T) {
	app := newParityApp(t, nil, nil)
	app.OpenSettings()
	app.settings.assistantOn = false
	app.settings.triageOn = true
	app.settings.readOnlyOn = true
	if !app.SaveSettings() {
		t.Fatalf("save failed: %s", app.settings.err)
	}
	cfg, _ := app.box.load()
	if cfg.Features.Assistant || !cfg.Features.Triage || !cfg.Mailbox.ReadOnly {
		t.Fatalf("switches not saved: %+v readOnly=%v", cfg.Features, cfg.Mailbox.ReadOnly)
	}
}

// Imported accounts waiting for their password show a banner above the mail list (desktop and
// phone) that leads to the account card.
func TestNeedsPasswordBanner(t *testing.T) {
	app := newParityApp(t, &directFake{}, func(cfg *config.Config) {
		cfg.Direct.Mode = config.EngineDirect
		cfg.Direct.Accounts = []config.DirectAccount{
			{ID: "a1", Name: "Alt", Email: "alt@example.org", IMAPHost: "imap.example.org", NeedsPassword: true},
			{ID: "a2", Name: "Neu", Email: "neu@example.org", IMAPHost: "imap.example.org", Enabled: true},
		}
	})
	cfg, _ := app.box.load()
	app.applyConfig(cfg)
	app.storeLang("en")
	app.engineReady = true
	app.accountsLoaded = true
	app.accounts = []backend.Account{{ID: "a1", Name: "Alt"}, {ID: "a2", Name: "Neu"}}
	if !app.isDirectMode() {
		t.Skip("not in direct mode")
	}
	tt := ui.NewTester(app.RenderMain, 1280, 820)
	tt.Frame()
	if !tt.HasText("1 imported account needs its password") {
		t.Fatalf("banner missing: %v", tt.Texts())
	}
	mustClick(t, tt, "1 imported account needs its password")
	if !app.settings.open || app.settings.tab != settingsTabAccounts {
		t.Fatal("the banner opens the accounts")
	}
}

// The text size setting zooms the window and is stored.
func TestTextScaleSetting(t *testing.T) {
	app := newParityApp(t, nil, func(cfg *config.Config) { cfg.App.TextScale = 1.15 })
	cfg, _ := app.box.load()
	app.applyConfig(cfg)
	var zoom float32
	tt := ui.NewTester(func() {
		app.RenderMain()
		zoom = ui.Current().Zoom()
	}, 1280, 820)
	tt.Frame()
	tt.Frame()
	if zoom < 1.14 || zoom > 1.16 {
		t.Fatalf("zoom = %v, want 1.15", zoom)
	}
}

// Esc (or a click outside) on Settings with unsaved edits asks too, on desktop and phone.
func TestSettingsEscapeAsksWhenDirty(t *testing.T) {
	for name, w := range map[string]float32{"desktop": 1280, "phone": 380} {
		app := newParityApp(t, nil, nil)
		app.OpenSettings()
		app.settings.markRead = 1
		tt := ui.NewTester(app.RenderMain, w, 820)
		tt.Frame()
		tt.Key(0, ui.KeyEscape)
		app.waitFor(t, "escape handled", func() bool { return app.direct.ux.settingsConfirmOpen || !app.settings.open })
		tt.Frame()
		if !app.settings.open || !app.direct.ux.settingsConfirmOpen {
			t.Fatalf("%s: Esc with unsaved changes must ask, open=%v confirm=%v", name, app.settings.open, app.direct.ux.settingsConfirmOpen)
		}
	}
}

func (d *directFake) MicrosoftCalStatus(context.Context) mailengine.MicrosoftCalStatus {
	return mailengine.MicrosoftCalStatus{}
}

func (d *directFake) StartMicrosoftCalAuth(context.Context, string, string) (string, error) {
	return "", nil
}

func (d *directFake) DisconnectMicrosoftCal(context.Context) error { return nil }
