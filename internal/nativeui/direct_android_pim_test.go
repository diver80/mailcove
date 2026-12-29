package nativeui

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/androidpim"
	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

// The card says before the switch where the device's data can go, and fits a phone.
func TestAndroidPIMCardSaysWhatItShares(t *testing.T) {
	for _, lang := range []string{"de", "en"} {
		app := newAuditApp(t, nil)
		app.SetLanguage(lang)
		app.direct.androidPIM = mailengine.AndroidPIMStatus{Supported: true}
		tt := ui.NewTester(app.reactiveTestView(func() {
			app.winW, app.winH = 360, 740
			app.renderAndroidPIMCard()
		}), 360, 1200)
		tt.Frame()
		all := strings.Join(tt.Texts(), "|")
		for _, want := range map[string][]string{
			"de": {"eingestellte KI", "erscheinen seine Termine doppelt", "Aus"},
			"en": {"configured AI", "its events show twice", "Off"},
		}[lang] {
			if !strings.Contains(all, want) {
				t.Errorf("%s: %q is missing in %q", lang, want, all)
			}
		}
		app.direct.androidPIM = mailengine.AndroidPIMStatus{}
		app.notifyUI()
		tt.Frame()
		if len(tt.Texts()) != 0 {
			t.Errorf("%s: shown where the device has none: %q", lang, tt.Texts())
		}
	}
}

// androidPIMDirect is a device whose user can deny the contacts and allow them in Android's settings later.
type androidPIMDirect struct {
	DirectController
	mu     sync.Mutex
	st     mailengine.AndroidPIMStatus
	opened int
}

func (d *androidPIMDirect) AndroidPIMStatus(context.Context) mailengine.AndroidPIMStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.st
}

func (d *androidPIMDirect) SetAndroidContactsEnabled(_ context.Context, on bool) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if on && !d.st.ContactsPermission {
		return 0, androidpim.ErrPermissionDenied
	}
	d.st.ContactsEnabled = on
	return 2, nil
}

func (d *androidPIMDirect) OpenAndroidAppSettings(context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.opened++
	return nil
}

func (d *androidPIMDirect) SyncAndroidCalendars(context.Context) (int, error) { return 1, nil }
func (d *androidPIMDirect) SyncAndroidContacts(context.Context) (int, error)  { return 0, nil }

func (d *androidPIMDirect) AllContacts(context.Context) ([]backend.ContactRecord, error) {
	return nil, nil
}

func (d *androidPIMDirect) ListContacts(context.Context, string) ([]backend.ContactRecord, error) {
	return nil, nil
}

// After a denial Android no longer asks: the card leads to its settings, and coming back finishes the switch.
func TestAndroidContactsDeniedThenAllowedInSettings(t *testing.T) {
	dc := &androidPIMDirect{st: mailengine.AndroidPIMStatus{Supported: true}}
	app := newAuditApp(t, dc)
	app.direct.androidPIM = dc.st
	tt := ui.NewTester(app.reactiveTestView(func() {
		app.winW, app.winH = 360, 740
		app.renderAndroidPIMCard()
	}), 360, 1200)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 500; i++ {
			app.drain()
			if ok() {
				tt.Frame()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out: %s", what)
	}
	idle := func() bool { return !app.direct.androidPIMBusy }
	const button = "Android-Einstellungen öffnen"
	shown := func() bool { return slices.Contains(tt.Texts(), button) }

	tt.Frame()
	if shown() {
		t.Error("the way to Android's settings is shown before anything was denied")
	}
	app.toggleAndroidContacts(context.Background(), true)
	wait("denied", idle)
	if !shown() {
		t.Fatalf("no way to Android's settings after the denial: %q", tt.Texts())
	}
	app.openAndroidAppSettings(context.Background())
	wait("settings", func() bool { dc.mu.Lock(); defer dc.mu.Unlock(); return dc.opened == 1 })

	app.androidAccessReturned(context.Background()) // back without having allowed it
	wait("unchanged", idle)
	if !shown() || app.direct.androidPIM.ContactsEnabled {
		t.Error("coming back without the permission must change nothing")
	}

	dc.mu.Lock()
	dc.st.ContactsPermission = true
	dc.mu.Unlock()
	app.androidAccessReturned(context.Background())
	wait("allowed", idle)
	if !app.direct.androidPIM.ContactsEnabled || app.direct.androidPIMErr || shown() {
		t.Errorf("not finished after the permission was given: %+v, %q", app.direct.androidPIM, app.direct.androidPIMMsg)
	}
	app.androidAccessReturned(context.Background())
	if app.direct.androidPIMBusy {
		t.Error("nothing is left to do, but it started again")
	}
}

// What waits for its permission is not forgotten by a sync of the other one, and the contacts view learns
// after a restart that the permission was taken back.
func TestAndroidPIMStatusKeepsWhatIsOpen(t *testing.T) {
	dc := &androidPIMDirect{st: mailengine.AndroidPIMStatus{Supported: true, CalendarsEnabled: true, CalendarPermission: true}}
	app := newAuditApp(t, dc)
	app.direct.androidPIM = dc.st
	app.direct.androidCtDenied = true
	app.syncAndroidPIMNow(context.Background())
	for i := 0; i < 500 && app.direct.androidPIMBusy; i++ {
		time.Sleep(5 * time.Millisecond)
		app.drain()
	}
	if app.direct.androidPIMBusy || !app.direct.androidCtDenied {
		t.Error("the sync of the calendars dropped the contacts that wait for their permission")
	}

	dc = &androidPIMDirect{st: mailengine.AndroidPIMStatus{Supported: true, ContactsEnabled: true}}
	app = newAuditApp(t, dc)
	app.readAndroidPIMStatus(context.Background())
	for i := 0; i < 500 && !app.androidContactsNeedSetup(); i++ {
		time.Sleep(5 * time.Millisecond)
		app.drain()
	}
	if !app.androidContactsNeedSetup() {
		t.Error("a permission taken back before the start is not noticed")
	}
}

// The contacts view offers the device's contacts where they are not shown, and only on Android.
func TestContactsViewOffersAndroidContacts(t *testing.T) {
	for _, tc := range []struct {
		name string
		st   mailengine.AndroidPIMStatus
		want bool
	}{
		{"other systems", mailengine.AndroidPIMStatus{}, false},
		{"off", mailengine.AndroidPIMStatus{Supported: true}, true},
		{"taken back", mailengine.AndroidPIMStatus{Supported: true, ContactsEnabled: true}, true},
		{"on", mailengine.AndroidPIMStatus{Supported: true, ContactsEnabled: true, ContactsPermission: true}, false},
	} {
		app := newAuditApp(t, &androidPIMDirect{})
		app.contacts.loaded = true
		app.direct.androidPIM = tc.st
		tt := ui.NewTester(app.reactiveTestView(func() {
			app.winW, app.winH = 360, 740
			app.renderContactsWorkspace()
		}), 360, 740)
		tt.Frame()
		for _, label := range []string{"Android-Kontakte", "Kontakte dieses Geräts anzeigen"} {
			if got := slices.Contains(tt.Texts(), label); got != tc.want {
				t.Errorf("%s: %q shown = %v, want %v", tc.name, label, got, tc.want)
			}
		}
	}
}
