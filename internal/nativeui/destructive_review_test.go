package nativeui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/pgp"
	"github.com/diver80/mailcove/internal/smime"
	"github.com/diver80/mailcove/internal/triage"
)

// destructiveDirect records the destructive engine calls of the settings screens.
type destructiveDirect struct {
	DirectController
	mu        sync.Mutex
	calls     []string
	deleteErr error
	smimeIDs  []smime.CertInfo
	pgpIDs    []pgp.KeyInfo
}

func (f *destructiveDirect) record(c string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	return f.deleteErr
}

func (f *destructiveDirect) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *destructiveDirect) ListSMIMEIdentities() []smime.CertInfo { return f.smimeIDs }
func (f *destructiveDirect) ListSMIMEContacts() []smime.CertInfo   { return nil }
func (f *destructiveDirect) ListPGPIdentities() []pgp.KeyInfo      { return f.pgpIDs }
func (f *destructiveDirect) ListPGPContacts() []pgp.KeyInfo        { return nil }
func (f *destructiveDirect) DeleteSMIMEIdentity(email, fingerprint string) error {
	return f.record("smime-id:" + email + "/" + fingerprint)
}
func (f *destructiveDirect) DeletePGPIdentity(email, fingerprint string) error {
	return f.record("pgp-id:" + email + "/" + fingerprint)
}
func (f *destructiveDirect) DeleteCardDAVAccount(_ context.Context, id string) error {
	return f.record("carddav:" + id)
}
func (f *destructiveDirect) DeleteCalDAVAccount(_ context.Context, id string) error {
	return f.record("caldav:" + id)
}
func (f *destructiveDirect) DeleteFilter(_ context.Context, accountID, name string) error {
	return f.record("rule:" + accountID + "/" + name)
}
func (f *destructiveDirect) AccountsStatus(context.Context) []mailengine.AccountSyncStatus {
	return nil
}
func (f *destructiveDirect) AndroidPIMStatus(context.Context) mailengine.AndroidPIMStatus {
	return mailengine.AndroidPIMStatus{}
}

func (f *destructiveDirect) GoogleCalStatus(context.Context) mailengine.GoogleCalStatus {
	return mailengine.GoogleCalStatus{}
}

// H1: the trash icon of an own S/MIME identity only opens a warning; the private key goes only on
// confirm, and a failing delete is reported instead of "removed".
func TestOwnSMIMEIdentityDeleteAsksFirstAndReportsError(t *testing.T) {
	fd := &destructiveDirect{
		smimeIDs:  []smime.CertInfo{{Email: "me@example.org", Subject: "CN=Me", Fingerprint: "FP"}},
		deleteErr: errors.New("keychain locked"),
	}
	app := newAuditApp(t, fd)
	app.reloadSMIMECerts()
	tt := ui.NewTester(func() {
		rerenderOnRev(app.App, func() {
			app.winW, app.winH = 1000, 900
			app.renderDirectSMIMESection()
		})
	}, 1000, 900)
	tt.Frame()
	if err := tt.Click("Zertifikat entfernen"); err != nil {
		t.Fatalf("trash icon: %v (%v)", err, tt.Texts())
	}
	tt.Frame()
	if n := fd.count("smime-id:"); n != 0 {
		t.Fatalf("one click must not delete the private key (%d calls)", n)
	}
	if !hasTextContaining(tt, "privatem Schlüssel") || !hasTextContaining(tt, ".p12/.pfx-Datei") {
		t.Fatalf("confirm box must name the private key and the backup; texts=%v", tt.Texts())
	}
	if err := tt.Click("Zertifikat und privaten Schlüssel löschen"); err != nil {
		t.Fatalf("confirm: %v (%v)", err, tt.Texts())
	}
	app.waitFor(t, "delete call + error report", func() bool { return fd.count("smime-id:me@example.org/FP") == 1 && app.direct.smimeErr })
	if !strings.Contains(app.direct.smimeMsg, "konnte nicht entfernt werden") {
		t.Fatalf("error must be reported, got %q", app.direct.smimeMsg)
	}
}

// An address with an earlier certificate: the list says which one only reads, and only the chosen
// one is deleted.
func TestEarlierSMIMECertificateIsListedAndDeletedAlone(t *testing.T) {
	fd := &destructiveDirect{smimeIDs: []smime.CertInfo{
		{Email: "me@example.org", Subject: "CN=Me", Fingerprint: "NEW"},
		{Email: "me@example.org", Subject: "CN=Me", Fingerprint: "OLD", Previous: true},
	}}
	app := newAuditApp(t, fd)
	app.reloadSMIMECerts()
	if msg := app.smimeImportedText(fd.smimeIDs[0]); !strings.Contains(msg, "bisherige Zertifikat bleibt") {
		t.Errorf("after a renewal: %q", msg)
	}
	if msg := app.smimeImportedText(fd.smimeIDs[1]); !strings.Contains(msg, "signiert weiter mit dem aktuellen") {
		t.Errorf("after importing an earlier one: %q", msg)
	}
	key := "me@example.org/OLD"
	app.armDestructive("smime-id", key)
	tt := ui.NewTester(func() {
		rerenderOnRev(app.App, func() {
			app.winW, app.winH = 1000, 900
			app.renderDirectSMIMESection()
		})
	}, 1000, 900)
	tt.Frame()
	if !hasTextContaining(tt, "nur noch zum Lesen älterer Mails") {
		t.Fatalf("the earlier one is not marked: %v", tt.Texts())
	}
	if err := tt.Click("Zertifikat und privaten Schlüssel löschen"); err != nil {
		t.Fatal(err)
	}
	app.waitFor(t, "delete call", func() bool { return fd.count("smime-id:") == 1 })
	if fd.count("smime-id:"+key) != 1 {
		t.Fatalf("deleted the wrong one: %v", fd.calls)
	}
}

// H1: an own OpenPGP key: cancel keeps it, the warning names every address sharing the secret
// key, confirm deletes it and reports success.
func TestOwnPGPKeyDeleteAsksFirstNamesSharedAddresses(t *testing.T) {
	fd := &destructiveDirect{pgpIDs: []pgp.KeyInfo{
		{Email: "me@example.org", UserID: "Me", KeyID: "ABCD", Fingerprint: "FP1"},
		{Email: "alias@example.org", UserID: "Me", KeyID: "ABCD", Fingerprint: "FP1"},
	}}
	app := newAuditApp(t, fd)
	app.reloadPGPKeys()
	tt := ui.NewTester(func() {
		rerenderOnRev(app.App, func() {
			app.winW, app.winH = 1000, 1200
			app.renderDirectPGPTab()
		})
	}, 1000, 1200)
	tt.Frame()
	if err := tt.Click("Schlüssel entfernen"); err != nil {
		t.Fatalf("trash icon: %v (%v)", err, tt.Texts())
	}
	tt.Frame()
	if !hasTextContaining(tt, "keine weitere Kopie") || !hasTextContaining(tt, "alias@example.org") {
		t.Fatalf("warning must name the loss and the shared alias; texts=%v", tt.Texts())
	}
	if err := tt.Click("Abbrechen"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if hasTextContaining(tt, "keine weitere Kopie") || fd.count("pgp-id:") != 0 {
		t.Fatalf("cancel must close the box and keep the key (calls %v)", fd.calls)
	}
	if err := tt.Click("Schlüssel entfernen"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Geheimen Schlüssel löschen"); err != nil {
		t.Fatalf("confirm: %v (%v)", err, tt.Texts())
	}
	app.waitFor(t, "pgp delete", func() bool { return fd.count("pgp-id:me@example.org/FP1") == 1 && app.direct.pgpMsg != "" })
	if app.direct.pgpErr || !strings.Contains(app.direct.pgpMsg, "entfernt") {
		t.Fatalf("success message expected, got %q (err=%v)", app.direct.pgpMsg, app.direct.pgpErr)
	}
}

// M1: "Discard" in the outbox asks before deleting the unsent mail.
func TestOutboxDiscardAsksFirst(t *testing.T) {
	app := newAuditApp(t, nil)
	app.outboxOpen = true
	app.outboxItems = []backend.OutboxEntry{{
		ID: "ob1", AccountID: "acc1", Recipients: []string{"bob@example.org"},
		Subject: "Angebot", Status: mailengine.OutboxStatusFailed, Attempts: 2,
	}}
	tt := ui.NewTester(func() {
		rerenderOnRev(app.App, func() {
			app.winW, app.winH = 1000, 700
			app.renderOutboxModal()
		})
	}, 1000, 700)
	tt.Frame()
	if err := tt.Click("Verwerfen"); err != nil {
		t.Fatalf("discard: %v (%v)", err, tt.Texts())
	}
	tt.Frame()
	app.drain()
	if got := app.rpc.find("outbox.delete"); len(got) != 0 {
		t.Fatalf("one click must not delete the unsent mail: %v", got)
	}
	if !hasTextContaining(tt, "„Angebot“ an bob@example.org") {
		t.Fatalf("confirm box must name the mail; texts=%v", tt.Texts())
	}
	if err := tt.Click("Endgültig verwerfen"); err != nil {
		t.Fatalf("confirm: %v (%v)", err, tt.Texts())
	}
	app.waitFor(t, "outbox.delete", func() bool { return len(app.rpc.find("outbox.delete")) == 1 })
	if id := app.rpc.find("outbox.delete")[0]["id"]; id != "ob1" {
		t.Fatalf("deleted %v", id)
	}
}

// M5: on phones the series/occurrence buttons of the delete modal are 44pt targets, stacked.
func TestCalDeleteModalPhoneTouchTargets(t *testing.T) {
	app := newAuditApp(t, nil)
	app.calDelOpen = true
	app.calDelEvent = backend.CalendarEvent{ID: "e1", Title: "Jour fixe", IsRecurring: true, RecurrenceID: "r1"}
	tt := ui.NewTester(func() {
		rerenderOnRev(app.App, func() {
			app.winW, app.winH = 360, 740
			app.isPhone()
			app.renderCalDeleteModal()
		})
	}, 360, 740)
	defer phoneLayoutShown.Store(false)
	tt.Frame()
	tt.Frame()
	occ, ok1 := tt.Find("Nur dieses Vorkommen")
	series, ok2 := tt.Find("Ganze Serie löschen")
	if !ok1 || !ok2 {
		t.Fatalf("buttons missing: %v", tt.Texts())
	}
	if occ.H < 44 || series.H < 44 {
		t.Fatalf("touch targets too small: occ %v series %v", occ, series)
	}
	if series.Y < occ.Y+occ.H {
		t.Fatalf("series button must sit below, not beside, the occurrence button: occ %v series %v", occ, series)
	}
}

// M4: a CardDAV address book is removed only after confirming, and a failure is shown.
func TestCardDAVRemovalAsksFirstAndShowsError(t *testing.T) {
	fd := &destructiveDirect{deleteErr: errors.New("server says no")}
	app := newAuditApp(t, fd)
	app.direct.carddavList = []config.DAVAccountConfig{{ID: "cd1", Name: "Nextcloud Kontakte", URL: "https://cloud.example.org/dav"}}
	tt := ui.NewTester(func() {
		rerenderOnRev(app.App, func() {
			app.winW, app.winH = 1000, 1600
			app.renderDirectCalendarTab()
		})
	}, 1000, 1600)
	tt.Frame()
	if err := tt.Click("CardDAV entfernen"); err != nil {
		t.Fatalf("trash: %v (%v)", err, tt.Texts())
	}
	tt.Frame()
	if fd.count("carddav:") != 0 {
		t.Fatal("one click must not remove the address book")
	}
	if !hasTextContaining(tt, "alle Kontakte dieses Adressbuchs") {
		t.Fatalf("box must name the lost contacts; texts=%v", tt.Texts())
	}
	if err := tt.Click("Adressbuch entfernen"); err != nil {
		t.Fatalf("confirm: %v (%v)", err, tt.Texts())
	}
	app.waitFor(t, "carddav error", func() bool { return fd.count("carddav:cd1") == 1 && app.direct.davErr })
	if !strings.Contains(app.direct.davMsg, "server says no") || !strings.Contains(app.direct.davMsg, "Nextcloud Kontakte") {
		t.Fatalf("error must be shown, got %q", app.direct.davMsg)
	}
}

// M4: a filter rule is deleted only after confirming.
func TestFilterRuleDeleteAsksFirst(t *testing.T) {
	fd := &destructiveDirect{}
	app := newAuditApp(t, fd)
	app.direct.rules = []triage.NativeFilter{{Name: "Newsletter", AccountID: "acc1", Enabled: true}}
	tt := ui.NewTester(func() {
		rerenderOnRev(app.App, func() {
			app.winW, app.winH = 1000, 1600
			app.renderDirectRulesTab()
		})
	}, 1000, 1600)
	tt.Frame()
	if err := tt.Click("Regel löschen"); err != nil {
		t.Fatalf("trash: %v (%v)", err, tt.Texts())
	}
	tt.Frame()
	if fd.count("rule:") != 0 {
		t.Fatal("one click must not delete the rule")
	}
	if !hasTextContaining(tt, "Filterregel „Newsletter“ löschen?") {
		t.Fatalf("box must name the rule; texts=%v", tt.Texts())
	}
	if err := tt.Click("Regel endgültig löschen"); err != nil {
		t.Fatalf("confirm: %v (%v)", err, tt.Texts())
	}
	app.waitFor(t, "rule delete", func() bool { return fd.count("rule:acc1/Newsletter") == 1 })
}

// The confirm slot is per item and exclusive: arming one box closes any other.
func TestDestructiveConfirmArming(t *testing.T) {
	app := newAuditApp(t, nil)
	app.armDestructive("rule", "acc1\x00Newsletter")
	if app.destructiveArmed("rule", "acc1\x00Other") || !app.destructiveArmed("rule", "acc1\x00Newsletter") {
		t.Fatal("arming must be per rule")
	}
	app.armDestructive("outbox", "ob1")
	if app.destructiveArmed("rule", "acc1\x00Newsletter") {
		t.Fatal("only one confirm box at a time")
	}
	app.disarmDestructive()
	if app.destructiveArmed("outbox", "ob1") {
		t.Fatal("disarm must close the box")
	}
}

// rerenderOnRev re-runs view whenever the app bumps its view revision (notifyUI), as the real
// window's Dynamic sections do.
func rerenderOnRev(app *App, view func()) {
	ui.DynamicOn(func() uint64 { return app.revSignal().Get() }, func(_ uint64) { view() })
}

func (f *destructiveDirect) MicrosoftCalStatus(context.Context) mailengine.MicrosoftCalStatus {
	return mailengine.MicrosoftCalStatus{}
}

func (f *destructiveDirect) StartMicrosoftCalAuth(context.Context, string, string) (string, error) {
	return "", nil
}

func (f *destructiveDirect) DisconnectMicrosoftCal(context.Context) error { return nil }

// An earlier OpenPGP key is listed as such and deleted alone.
func TestEarlierPGPKeyIsListedAndDeletedAlone(t *testing.T) {
	fd := &destructiveDirect{pgpIDs: []pgp.KeyInfo{
		{Email: "me@example.org", UserID: "Me", KeyID: "NEW", Fingerprint: "FP2"},
		{Email: "me@example.org", UserID: "Me", KeyID: "OLD", Fingerprint: "FP1", Previous: true},
	}}
	app := newAuditApp(t, fd)
	app.reloadPGPKeys()
	tt := ui.NewTester(func() {
		rerenderOnRev(app.App, func() {
			app.winW, app.winH = 1000, 1200
			app.renderDirectPGPTab()
		})
	}, 1000, 1200)
	tt.Frame()
	if !hasTextContaining(tt, "Früherer Schlüssel") {
		t.Fatalf("not listed as an earlier key: %v", tt.Texts())
	}
	app.armDestructive("pgp-id", "me@example.org/FP1")
	app.notifyUI()
	tt.Frame()
	if !hasTextContaining(tt, "KeyID OLD") {
		t.Fatalf("asks about the wrong key: %v", tt.Texts())
	}
	if err := tt.Click("Geheimen Schlüssel löschen"); err != nil {
		t.Fatal(err)
	}
	app.waitFor(t, "delete call", func() bool { return fd.count("pgp-id:") == 1 })
	if fd.count("pgp-id:me@example.org/FP1") != 1 {
		t.Fatalf("deleted the wrong one: %v", fd.calls)
	}
}
