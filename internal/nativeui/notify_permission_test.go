package nativeui

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
)

func fakeAndroidNotify(t *testing.T, status *atomic.Int32, asked *atomic.Int32) {
	t.Helper()
	oldReq, oldAndroid := sysNotifyRequestFn, sysNotifyIsAndroid
	sysNotifyIsAndroid = func() bool { return true }
	sysNotifyRequestFn = func(context.Context) sysNotifyStatus {
		asked.Add(1)
		status.Store(int32(sysNotifyGranted))
		return sysNotifyGranted
	}
	t.Cleanup(func() { sysNotifyRequestFn, sysNotifyIsAndroid = oldReq, oldAndroid })
}

// Android: the settings show that notifications are not allowed yet and ask on a tap; the
// answer shows at once.
func TestAndroidNotifyPermissionFromSettings(t *testing.T) {
	var status, asked atomic.Int32
	status.Store(int32(sysNotifyNotAsked))
	fakeAndroidNotify(t, &status, &asked)
	app := newParityApp(t, nil, nil)
	app.notifyEnabled = true
	app.SetSystemNotifyProbe(func() sysNotifyStatus { return sysNotifyStatus(status.Load()) }, func(bool) {})
	tt := ui.NewTester(func() {
		ui.DynamicOn(func() uint64 { return app.revSignal().Get() }, func(uint64) { app.renderSystemNotifyHint() })
	}, 380, 400)
	app.waitFor(t, "status probed", func() bool { tt.Frame(); return app.sysNotify == sysNotifyNotAsked })
	tt.Frame()
	mustClick(t, tt, "Benachrichtigungen erlauben")
	app.waitFor(t, "permission granted", func() bool { return app.sysNotify == sysNotifyGranted })
	tt.Frame()
	if asked.Load() != 1 {
		t.Fatalf("asked %d times", asked.Load())
	}
	if !tt.HasText("Android erlaubt MailCoves Benachrichtigungen.") {
		t.Fatalf("granted status not shown: %v", tt.Texts())
	}
}

// Android asks once at start when notifications are on and it never asked; not when MailCove's
// notifications are off or Android already decided.
func TestAndroidNotifyPermissionAskedAtStart(t *testing.T) {
	for _, tc := range []struct {
		name      string
		enabled   bool
		initial   sysNotifyStatus
		wantAsked int32
	}{
		{"not asked yet", true, sysNotifyNotAsked, 1},
		{"notifications off", false, sysNotifyNotAsked, 0},
		{"denied before", true, sysNotifyDenied, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var status, asked atomic.Int32
			status.Store(int32(tc.initial))
			fakeAndroidNotify(t, &status, &asked)
			app := newParityApp(t, nil, nil)
			app.notifyEnabled = tc.enabled
			probed := atomic.Bool{}
			app.SetSystemNotifyProbe(func() sysNotifyStatus { probed.Store(true); return sysNotifyStatus(status.Load()) }, func(bool) {})
			app.askSystemNotifyPermissionAtStart()
			if tc.enabled {
				app.waitFor(t, "probe", func() bool { return probed.Load() && !app.sysNotifyAsking && app.sysNotify != sysNotifyUnknown })
			}
			app.waitFor(t, "settled", func() bool { return !app.sysNotifyAsking })
			if got := asked.Load(); got != tc.wantAsked {
				t.Fatalf("asked %d times, want %d", got, tc.wantAsked)
			}
		})
	}
}
