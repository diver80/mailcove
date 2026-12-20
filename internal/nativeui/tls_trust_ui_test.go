package nativeui

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/secretstore"
	"github.com/diver80/mailcove/internal/triage"
)

type fakeCertDirectController struct {
	*mailengine.Engine
	mu       sync.Mutex
	wantFP   string
	lastTest config.DirectAccount
}

func (f *fakeCertDirectController) TestAccount(ctx context.Context, acc config.DirectAccount, password string) mailengine.AccountTestResult {
	f.mu.Lock()
	f.lastTest = acc
	wantFP := f.wantFP
	f.mu.Unlock()

	for _, fp := range config.NormalizeCertFingerprints(acc.TrustedCertFingerprints) {
		if fp == wantFP {
			return mailengine.AccountTestResult{
				IMAPOK:      true,
				IMAPFolders: 4,
				SMTPOK:      true,
			}
		}
	}
	cert := &mailengine.UntrustedCertInfo{
		Service:     "IMAP",
		Host:        acc.IMAPHost,
		Port:        acc.IMAPPort,
		Subject:     "127.0.0.1",
		Issuer:      "127.0.0.1",
		Fingerprint: wantFP,
		NotAfter:    time.Now().Add(365 * 24 * time.Hour),
		SelfSigned:  true,
		Reason:      "x509: certificate signed by unknown authority",
	}
	smtpCert := *cert
	smtpCert.Service = "SMTP"
	smtpCert.Port = acc.SMTPPort
	return mailengine.AccountTestResult{
		IMAPOK:        false,
		IMAPError:     "x509: certificate signed by unknown authority",
		IMAPUntrusted: cert,
		SMTPOK:        false,
		SMTPError:     "x509: certificate signed by unknown authority",
		SMTPUntrusted: &smtpCert,
	}
}

func TestCollectUntrustedCertsDeduplicatesSharedBridgeCert(t *testing.T) {
	fp := strings.Repeat("ab", 32)
	res := mailengine.AccountTestResult{
		IMAPUntrusted: &mailengine.UntrustedCertInfo{Service: "IMAP", Host: "127.0.0.1", Port: 1143, Fingerprint: fp},
		SMTPUntrusted: &mailengine.UntrustedCertInfo{Service: "SMTP", Host: "127.0.0.1", Port: 1025, Fingerprint: fp},
	}
	got := collectUntrustedCerts(res)
	if len(got) != 1 {
		t.Fatalf("expected 1 merged cert, got %d", len(got))
	}
	if got[0].Service != "IMAP & SMTP" || got[0].Host != "127.0.0.1:1143 / 1025" {
		t.Fatalf("unexpected merged cert: %+v", got[0])
	}

	res.SMTPUntrusted.Fingerprint = strings.Repeat("cd", 32)
	got2 := collectUntrustedCerts(res)
	if len(got2) != 2 {
		t.Fatalf("expected 2 distinct certs, got %d", len(got2))
	}
}

func TestDirectAccountUntrustedCertTrustFlowUI(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Direct.Mode = config.EngineDirect
	cfg.Language = "en"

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

	wantFP := strings.Repeat("1a", 32)
	fakeDC := &fakeCertDirectController{Engine: eng, wantFP: wantFP}

	store := triage.NewStoreAt(dir)
	bc := backend.New(backend.Options{Engine: eng, Events: eng.Events(), Store: store, LoadConfig: loadCfg, Version: "test"})
	app := NewApp(Options{
		ConfigLoader: loadCfg,
		ConfigSaver:  saveCfg,
		Store:        store,
		Backend:      bc,
		Direct:       fakeDC,
	})

	updates := make(chan func(), 64)
	app.SetHooks(func(fn func()) {
		updates <- fn
	}, nil, nil, nil, nil)

	drainUntil := func(cond func() bool) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for !cond() {
			select {
			case fn := <-updates:
				fn()
			case <-deadline:
				t.Fatalf("timed out waiting for UI state")
			}
		}
	}

	app.OpenDirectModal(0)
	app.direct.accEmail = "alice@proton.me"
	app.onDirectEmailChanged(app.direct.accEmail)
	if app.direct.presetID != "proton-bridge" || app.direct.imapHost != "127.0.0.1" || app.direct.imapPort != "1143" {
		t.Fatalf("expected proton-bridge auto-detection, got preset=%q imap=%s:%s", app.direct.presetID, app.direct.imapHost, app.direct.imapPort)
	}
	app.direct.accPassword = "bridge-password"

	// 1. Trigger connection test → untrusted certificate card must appear.
	app.testDirectAccountForm(context.Background())
	drainUntil(func() bool { return !app.direct.accTesting })

	if len(app.direct.pendingUntrustedCerts) != 1 || app.direct.pendingUntrustedCerts[0].Fingerprint != wantFP {
		t.Fatalf("expected 1 pending untrusted cert with fp=%s, got %+v", wantFP, app.direct.pendingUntrustedCerts)
	}

	// Render desktop & phone frames to ensure trust card and button render cleanly.
	desktopTester := ui.NewTester(app.RenderMain, 1280, 820)
	app.winW = 1280
	desktopTester.Frame()
	if !desktopTester.HasText("Untrusted TLS certificate detected") {
		t.Fatalf("expected untrusted cert warning in desktop UI, texts=%v", desktopTester.Texts())
	}
	if !desktopTester.HasText("Trust certificate & re-test") {
		t.Fatalf("expected trust button in desktop UI")
	}

	phoneTester := ui.NewTester(app.RenderMain, 390, 844)
	app.winW = 390
	phoneTester.Frame()
	if !phoneTester.HasText("Untrusted TLS certificate detected") {
		t.Fatalf("expected untrusted cert warning in phone UI")
	}
	app.winW = 1280

	// 2. Trust pending cert → pins fingerprint & automatically re-tests successfully.
	app.trustPendingCerts(context.Background())
	drainUntil(func() bool { return !app.direct.accTesting })

	if app.direct.accStatusErr || len(app.direct.pendingUntrustedCerts) != 0 {
		t.Fatalf("expected connection test to succeed after trusting cert, err=%v msg=%q pending=%d",
			app.direct.accStatusErr, app.direct.accStatusMsg, len(app.direct.pendingUntrustedCerts))
	}
	if len(app.direct.trustedCertFPs) != 1 || app.direct.trustedCertFPs[0] != wantFP {
		t.Fatalf("expected pinned fingerprint %s, got %v", wantFP, app.direct.trustedCertFPs)
	}

	// Render advanced settings with trusted certificate list on desktop and phone.
	app.direct.accShowAdvanced = true
	app.NotifyUI()
	desktopTester.Frame()
	if !desktopTester.HasText("Trusted TLS certificates") {
		t.Fatalf("expected trusted TLS certificates list in advanced settings, texts=%v", desktopTester.Texts())
	}
	app.winW = 390
	app.NotifyUI()
	phoneTester.Frame()
	if !phoneTester.HasText("Trusted TLS certificates") {
		t.Fatalf("expected trusted TLS certificates list in phone advanced settings, texts=%v", phoneTester.Texts())
	}
}
