package nativeui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/egoist/mygo/ui"
)

// M2: "Mark all read" on a folder marks every unread mail on the server (also the ones not
// loaded) and cannot be undone, so more than one unread mail needs a second press.
func TestMarkAllReadFolderNeedsSecondPress(t *testing.T) {
	app, _, st := keymapApp(t)
	app.folders = []backend.Folder{{ID: "f1", AccountID: "acc1", Name: "Newsletter", Path: "/Newsletter", UnreadCount: 1200}}
	app.navID = "folder:f1"
	app.selectedAccount = "acc1"

	app.MarkCurrentViewAllRead(context.Background())
	time.Sleep(150 * time.Millisecond)
	if st.rpc.lastParams("messages.markAllRead") != nil {
		t.Fatal("first press must only arm the confirmation, not mark 1200 mails read")
	}
	if len(app.toasts) == 0 || !strings.Contains(app.toasts[len(app.toasts)-1].msg, "1200") || !strings.Contains(app.toasts[len(app.toasts)-1].msg, "Newsletter") {
		t.Fatalf("the warning must name the count and folder: %+v", app.toasts)
	}
	app.MarkCurrentViewAllRead(context.Background())
	deadline := time.Now().Add(3 * time.Second)
	for st.rpc.lastParams("messages.markAllRead") == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if p := st.rpc.lastParams("messages.markAllRead"); p == nil || p["folderId"] != "f1" || p["accountId"] != "acc1" {
		t.Fatalf("second press must mark the folder read, got %v", p)
	}
}

// M2: the phone header only offers "Mark all read" when there is something unread (as on desktop).
func TestPhoneMarkAllReadHiddenWithoutUnread(t *testing.T) {
	app := newParityApp(t, nil, nil)
	app.engineReady = true
	app.folders = []backend.Folder{{ID: "f1", AccountID: "acc1", Name: "Newsletter", Path: "/Newsletter"}}
	app.setNav("folder:f1")
	app.setMessages([]backend.MessageHeader{{ID: "m1", AccountID: "acc1", Subject: "Gelesen"}})
	app.phone.router = ui.NewRouter(phoneRouteList)
	render := func() *ui.Tester {
		tt := ui.NewTester(func() {
			app.winW, app.winH = 380, 760
			app.renderPhone()
		}, 380, 760)
		tt.Frame()
		return tt
	}
	tt := render()
	if _, ok := tt.Find("Suchen"); !ok {
		t.Fatalf("phone list header not rendered: %v", tt.Texts())
	}
	if _, ok := tt.Find("Alle gelesen"); ok {
		t.Fatal("mark-all-read must be hidden when nothing is unread")
	}
	app.folders[0].UnreadCount = 3
	if _, ok := render().Find("Alle gelesen"); !ok {
		t.Fatal("mark-all-read must show when the folder has unread mails")
	}
}

// F2: the minute ticker must not force a full rebuild when nothing on screen changed (it
// interrupts typing in compose), but still rebuilds for a new reminder or a changed time label.
func TestMinuteTickRebuildsOnlyOnVisibleChange(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.navID = "focus"
	rev := app.revSignal()
	tick := func(key *string) uint64 {
		before := rev.Peek()
		app.tickMeetingReminders(context.Background(), key)
		loop.drain()
		return rev.Peek() - before
	}
	var key string
	tick(&key) // the first tick records the fingerprint
	if n := tick(&key); n != 0 {
		t.Fatalf("an idle minute tick rebuilt the view %d time(s)", n)
	}
	// A meeting starting within the reminder lead raises an alert and must rebuild.
	app.notifyEnabled = true
	start := clockNow().Add(5 * time.Minute).UTC().Format(time.RFC3339)
	app.events = []backend.CalendarEvent{{ID: "e1", CalendarID: "c1", Title: "Standup", Start: start, ReminderMinutes: 10}}
	if n := tick(&key); n == 0 {
		t.Fatal("a due reminder (and the live-meeting pill) must rebuild the view")
	}
	// On the calendar the now-line moves every minute.
	app.navID = "calendar"
	if n := tick(&key); n == 0 {
		t.Fatal("switching the visible minute-dependent view must rebuild once")
	}
}

// F6: shortcuts stay off behind the quit-with-encrypted-draft, selection-summary and phone
// folder-rename dialogs.
func TestModalOpenCoversAllDialogs(t *testing.T) {
	app, _, _ := keymapApp(t)
	drawOnce(app, 1380, 1000)
	drawOnce(app, 360, 740) // the phone home screen has the rename dialog
	for name, set := range map[string]func(bool){
		"composeQuitAsk":     func(v bool) { app.composeQuitAsk = v },
		"sendQuitAsk":        func(v bool) { app.sendQuitAsk = v },
		"selSum.open":        func(v bool) { app.selSum.open = v },
		"phone.folderRename": func(v bool) { app.phone.folderRename = v },
	} {
		set(true)
		if !app.modalOpen() {
			t.Errorf("%s open but modalOpen() is false", name)
		}
		set(false)
	}
}

// quickConnectDirect passes the account test and save; the first sync fails with syncErr.
type quickConnectDirect struct {
	DirectController
	syncErr error
}

func (*quickConnectDirect) TestAccount(context.Context, config.DirectAccount, string) mailengine.AccountTestResult {
	return mailengine.AccountTestResult{IMAPOK: true, SMTPOK: true}
}
func (*quickConnectDirect) SaveAccount(_ context.Context, acc config.DirectAccount, _ string) (config.DirectAccount, error) {
	return acc, nil
}
func (f *quickConnectDirect) SyncNow(context.Context, string) error { return f.syncErr }
func (*quickConnectDirect) AccountsStatus(context.Context) []mailengine.AccountSyncStatus {
	return nil
}
func (*quickConnectDirect) AndroidPIMStatus(context.Context) mailengine.AndroidPIMStatus {
	return mailengine.AndroidPIMStatus{}
}

func (*quickConnectDirect) GoogleCalStatus(context.Context) mailengine.GoogleCalStatus {
	return mailengine.GoogleCalStatus{}
}

// L1: connecting an imported account from its card must not claim "connected & synced" when the
// first sync failed.
func TestQuickConnectReportsFailedFirstSync(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
		kind string
	}{
		{errors.New("folder INBOX: NO access"), "erster Sync mit Hinweis", "error"},
		{context.DeadlineExceeded, "im Hintergrund weiter", "success"},
		{nil, "verbunden & synchronisiert", "success"},
	} {
		app := newAuditApp(t, &quickConnectDirect{syncErr: tc.err})
		app.box.mu.Lock()
		app.box.cfg.Direct.Accounts = []config.DirectAccount{{ID: "tb1", Name: "Import", Email: "max@example.org", NeedsPassword: true}}
		app.box.mu.Unlock()
		app.direct.inlinePasswords = map[string]string{"tb1": "pw"}
		app.quickConnectAccount(context.Background(), "tb1")
		app.waitFor(t, "quick connect done", func() bool { return app.direct.inlineBusyID == "" && len(app.toasts) > 0 })
		last := app.toasts[len(app.toasts)-1]
		if !strings.Contains(last.msg, tc.want) || last.kind != tc.kind {
			t.Errorf("sync err %v: toast %q (%s), want %q (%s)", tc.err, last.msg, last.kind, tc.want, tc.kind)
		}
	}
}

// contactsDirect serves contacts for the contacts-screen tests.
type contactsDirect struct {
	DirectController
	listErr error
	recs    []backend.ContactRecord
}

func (f *contactsDirect) ListContacts(context.Context, string) ([]backend.ContactRecord, error) {
	return f.recs, f.listErr
}

// L2: contact errors are shown localized with a bilingual prefix, not as raw engine text.
func TestContactsListErrorIsLocalized(t *testing.T) {
	app := newAuditApp(t, &contactsDirect{listErr: context.DeadlineExceeded})
	app.LoadContacts(context.Background())
	app.waitFor(t, "contacts loaded", func() bool { return app.contacts.loaded })
	msg := app.contacts.statusMsg
	if !app.contacts.statusErr || !strings.HasPrefix(msg, "Kontakte konnten nicht geladen werden: ") ||
		strings.Contains(msg, "context deadline exceeded") || msg == "Kontakte konnten nicht geladen werden: " {
		t.Fatalf("status = %q", msg)
	}
}

func (f *contactsDirect) SaveContact(_ context.Context, rec backend.ContactRecord) (backend.ContactRecord, error) {
	if rec.ID == "" {
		rec.ID = "new"
	}
	return rec, nil
}

// M3: switching to another contact or starting a new one keeps unsaved edits (also AI-filled
// ones) and asks first; Discard or a successful Save then continue.
func TestContactSwitchGuardsUnsavedEdits(t *testing.T) {
	recs := []backend.ContactRecord{{ID: "c1", DisplayName: "Max Muster"}, {ID: "c2", DisplayName: "Erika Muster"}}
	app := newAuditApp(t, &contactsDirect{recs: recs})
	app.selectContact(recs[0])
	if app.contactIsDirty() {
		t.Fatal("a freshly opened contact is not dirty")
	}
	// Unchanged: switching is immediate.
	if !app.guardContactLeave(func() { app.selectContact(recs[1]) }) || app.contacts.selectedID != "c2" {
		t.Fatal("an unchanged contact must switch at once")
	}
	app.contacts.editPhone = "+49 30 1234" // typed (or filled by "Complete with AI")
	app.guardContactLeave(func() { app.selectContact(recs[0]) })
	if app.contacts.selectedID != "c2" || app.contacts.editPhone != "+49 30 1234" || !app.contacts.leaveAsk {
		t.Fatalf("edits lost on switch: selected %q phone %q ask %v", app.contacts.selectedID, app.contacts.editPhone, app.contacts.leaveAsk)
	}
	app.keepEditingContact()
	app.guardContactLeave(app.startNewContact)
	if app.contacts.editingNew || app.contacts.editPhone == "" {
		t.Fatal("New contact must not wipe unsaved edits")
	}
	app.discardContactEdits()
	if !app.contacts.editingNew || app.contacts.leaveAsk {
		t.Fatal("Discard must continue to the new contact")
	}

	// Save from the question: saved, then the waiting switch runs.
	app.selectContact(recs[1])
	app.contacts.editPhone = "+49 30 9999"
	app.guardContactLeave(func() { app.selectContact(recs[0]) })
	app.contacts.leaveAfterSave = true
	app.saveContactForm(context.Background())
	app.waitFor(t, "saved and switched", func() bool { return app.contacts.selectedID == "c1" })
	if app.contacts.leaveAsk || app.contactIsDirty() {
		t.Fatal("after Save the question must close")
	}
}

// M3: the phone's system back on a changed contact keeps it open and asks; Discard then leaves.
func TestPhoneBackOnChangedContactAsks(t *testing.T) {
	app := newParityApp(t, nil, nil)
	app.engineReady = true
	app.setNav("contacts")
	app.contacts.loaded = true
	app.contacts.list = []backend.ContactRecord{{ID: "c1", DisplayName: "Max Muster", Email: "max.muster@example.org"}}
	r := app.phoneRouter()
	r.Push(phoneRouteList)
	tt := app.phoneTester()
	tt.Frame()
	mustClick(t, tt, "Max Muster")
	tt.Frame()
	app.contacts.editPhone = "+49 30 1234"
	app.notifyUI()
	tt.Frame()
	androidBack(tt, app)
	swipeSettle(tt, 300*time.Millisecond)
	if app.contacts.selectedID != "c1" || app.contacts.editPhone != "+49 30 1234" || r.Query(phoneDetailQuery) != "contact" {
		t.Fatalf("back dropped the edits: selected %q phone %q at %q", app.contacts.selectedID, app.contacts.editPhone, r.Location())
	}
	if !tt.HasText("Ungespeicherte Änderungen an diesem Kontakt — speichern oder verwerfen?") {
		t.Fatalf("no save/discard question: %v", tt.Texts())
	}
	for _, label := range []string{"Speichern", "Verwerfen", "Weiter bearbeiten", "← Alle Kontakte"} {
		if rect, ok := tt.Find(label); !ok || rect.H < 44 {
			t.Fatalf("%q: %v (found %v), want a 44pt target", label, rect, ok)
		}
	}
	mustClick(t, tt, "Verwerfen")
	swipeSettle(tt, 300*time.Millisecond)
	if app.contacts.selectedID != "" || r.Path() != phoneRouteList || r.Query(phoneDetailQuery) != "" {
		t.Fatalf("discard must leave the contact: selected %q at %q", app.contacts.selectedID, r.Location())
	}
}

// M5: on phones the contact editor, the event detail dialog and the move picker rows are 44pt
// touch targets; desktops keep the compact buttons.
func TestPhoneTapTargetsContactsEventDetailMovePicker(t *testing.T) {
	defer phoneLayoutShown.Store(false)
	app := newParityApp(t, nil, nil)
	app.engineReady = true
	app.setNav("contacts")
	app.contacts.loaded = true
	rec := backend.ContactRecord{ID: "c1", DisplayName: "Max Muster", Email: "max.muster@example.org"}
	app.contacts.list = []backend.ContactRecord{rec}
	app.selectContact(rec)
	app.phone.router = ui.NewRouter(phoneRouteList)
	tt := app.phoneTester()
	tt.Frame()
	want44 := func(tt *ui.Tester, labels ...string) {
		t.Helper()
		for _, label := range labels {
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("%q not found: %v", label, tt.Texts())
			}
			if r.H < 44 {
				t.Errorf("%q is %.0fpt high on the phone, want ≥ 44", label, r.H)
			}
		}
	}
	want44(tt, "Kontakt speichern", "E-Mail schreiben", "Mit KI vervollständigen", "← Alle Kontakte")

	app.OpenEventDetails(backend.CalendarEvent{ID: "e1", CalendarID: "c1", Title: "Weekly", Start: "2026-12-24T10:00:00Z", End: "2026-12-24T11:00:00Z"})
	tt.Frame()
	want44(tt, "Bearbeiten", "Löschen", "Schließen")
	app.evDetailOpen = false

	app.folders = []backend.Folder{{ID: "f1", AccountID: "acc1", Name: "INBOX", Path: "/INBOX", Type: "inbox"}, {ID: "f2", AccountID: "acc1", Name: "Projekte", Path: "/Projekte"}}
	app.moveAccount, app.moveOpen = "acc1", true
	app.notifyUI()
	tt.Frame()
	want44(tt, "Projekte")

	// Desktop: the event detail buttons stay compact.
	app.moveOpen = false
	app.OpenEventDetails(backend.CalendarEvent{ID: "e1", CalendarID: "c1", Title: "Weekly", Start: "2026-12-24T10:00:00Z", End: "2026-12-24T11:00:00Z"})
	desk := ui.NewTester(func() {
		app.winW, app.winH = 1200, 800
		app.isPhone()
		app.renderDialogs()
	}, 1200, 800)
	desk.Frame()
	if r, ok := desk.Find("Schließen"); !ok || r.H >= 44 {
		t.Fatalf("desktop close button %v (found %v), want compact", r, ok)
	}
}

func (*quickConnectDirect) MicrosoftCalStatus(context.Context) mailengine.MicrosoftCalStatus {
	return mailengine.MicrosoftCalStatus{}
}

func (*quickConnectDirect) StartMicrosoftCalAuth(context.Context, string, string) (string, error) {
	return "", nil
}

func (*quickConnectDirect) DisconnectMicrosoftCal(context.Context) error { return nil }
