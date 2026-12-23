package nativeui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/lansync"
	"github.com/diver80/mailcove/internal/mailengine"
)

// The footer "Close" button of the standalone accounts modal must close it right away
// (it used to flip d.open without a revision bump, so the dialog stayed up).
func TestMygo10DirectModalFooterCloseCloses(t *testing.T) {
	app := NewApp(Options{Direct: struct{ DirectController }{}})
	app.direct.open = true
	tt := ui.NewTester(app.reactiveTestView(func() {
		app.winW, app.winH = 1000, 900
		app.renderDirectModal()
	}), 1000, 900)
	tt.Frame()
	const title = "Accounts, Calendars, Rules & Import"
	if !tt.HasText(title) {
		t.Fatalf("modal not shown: %v", tt.Texts())
	}
	// "Close" also labels the header's X: aim at the footer button, right of "Copy Diag Log".
	r, ok := tt.Find("Copy Diag Log")
	if !ok {
		t.Fatalf("footer not shown: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: r.X + r.W + 34, Y: r.Y + r.H/2})
	tt.Frame()
	if app.direct.open {
		t.Fatal("footer Close did not reach the button")
	}
	if tt.HasText(title) {
		t.Fatal("modal still shown after Close")
	}
}

// tbImportDirect blocks ApplyThunderbirdImport until release is closed.
type tbImportDirect struct {
	DirectController
	release chan struct{}
}

func (f *tbImportDirect) ApplyThunderbirdImport(ctx context.Context, _ string, _ mailengine.TBImportOptions) (mailengine.TBImportReport, error) {
	select {
	case <-f.release:
	case <-ctx.Done():
	}
	return mailengine.TBImportReport{}, errors.New("test: aborted")
}

// Starting the Thunderbird import shows the busy label at once, not only when it ends.
func TestMygo10TBImportShowsBusyImmediately(t *testing.T) {
	fake := &tbImportDirect{release: make(chan struct{})}
	app := NewApp(Options{Direct: fake})
	updates := make(chan func(), 8)
	app.SetHooks(func(fn func()) { updates <- fn }, nil, nil, nil, nil)
	d := &app.direct
	d.tbProfilePath = "/nonexistent/tb-profile"
	d.tbPreview = &mailengine.TBImportPreview{}
	tt := ui.NewTester(app.reactiveTestView(func() {
		app.winW, app.winH = 1000, 1400
		app.renderDirectTBImportTab()
	}), 1000, 1400)
	tt.Frame()
	if err := tt.Click("Import Selected Data"); err != nil {
		t.Fatalf("click: %v (texts %v)", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Importing…") {
		t.Fatalf("busy label missing right after starting: %v", tt.Texts())
	}
	close(fake.release)
	select {
	case fn := <-updates:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("import never finished")
	}
	tt.Frame()
	if d.tbBusy || !tt.HasText("Import Selected Data") {
		t.Fatalf("busy state not cleared: busy=%v texts=%v", d.tbBusy, tt.Texts())
	}
}

// The LAN transfer countdown follows the clock, and the section swaps back to the start
// button when the session expires or the other device fetched the bundle.
func TestMygo10LANQRCountdownAndEnd(t *testing.T) {
	base := time.Date(2026, 12, 23, 12, 0, 0, 0, time.Local)
	now := base
	clockNow = func() time.Time { return now }
	t.Cleanup(func() { clockNow = time.Now })

	app := NewApp(Options{})
	sess := &lansync.Session{URI: "mailcove-pair://v1?test", ExpiresAt: base.Add(90 * time.Second)}
	app.settings.lanSession = sess
	if !app.lanQRTick(sess) {
		t.Fatal("a fresh session must keep ticking")
	}
	tt := ui.NewTester(app.reactiveTestView(func() {
		app.winW, app.winH = 900, 1200
		app.renderSettingsLANQRSection()
	}), 900, 1200)
	tt.Frame()
	if !tt.HasText("Transfer active (90s)") {
		t.Fatalf("countdown start: %v", tt.Texts())
	}

	now = base.Add(30 * time.Second)
	if !app.lanQRTick(sess) {
		t.Fatal("session still running")
	}
	tt.Frame()
	if !tt.HasText("Transfer active (60s)") {
		t.Fatalf("countdown did not follow the clock: %v", tt.Texts())
	}

	now = base.Add(91 * time.Second)
	if app.lanQRTick(sess) {
		t.Fatal("an expired session must stop ticking")
	}
	tt.Frame()
	if app.settings.lanSession != nil || !tt.HasText("Generate Transfer QR Code") {
		t.Fatalf("expired session still shown: %v", tt.Texts())
	}

	// A session the other device has fetched swaps back to the start button too.
	now = base
	done := &lansync.Session{URI: "mailcove-pair://v1?done", ExpiresAt: base.Add(90 * time.Second)}
	app.settings.lanSession = done
	app.lanQRTick(done)
	app.notifyUI()
	tt.Frame()
	if !tt.HasText("Transfer active (90s)") {
		t.Fatalf("second session not shown: %v", tt.Texts())
	}
	done.Close() // marks it completed, as a fetch does
	if app.lanQRTick(done) {
		t.Fatal("a completed session must stop ticking")
	}
	tt.Frame()
	if !tt.HasText("Generate Transfer QR Code") {
		t.Fatalf("completed session still shown: %v", tt.Texts())
	}
	// A stale ticker of a replaced session does nothing.
	if app.lanQRTick(sess) {
		t.Fatal("ticker of a replaced session must stop")
	}
}
