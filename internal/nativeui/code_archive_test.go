package nativeui

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type fakeCodeArchiver struct {
	DirectController
	noted chan string
}

func (f *fakeCodeArchiver) NoteCodeCopied(_ context.Context, id string, _ time.Time) error {
	f.noted <- id
	return nil
}

func (f *fakeCodeArchiver) ArchiveCopiedCodes(context.Context, time.Time, string) (int, error) {
	return 0, nil
}

func TestCopiedCodeIsNotedOnlyWhenWanted(t *testing.T) {
	orig := clipboardWriteSecretFn
	clipboardWriteSecretFn = func(string) error { return nil }
	t.Cleanup(func() { clipboardWriteSecretFn = orig })
	fake := &fakeCodeArchiver{noted: make(chan string, 4)}
	app := newAuditApp(t, fake)
	app.copySignInCode("m1", "123456")

	app.OpenSettings()
	tt := ui.NewTester(app.reactiveTestView(func() {
		app.winW, app.winH = 360, 740
		app.renderSettingsBody()
	}), 360, 2400)
	tt.Frame()
	if r, ok := tt.Find("Code-Mails nach dem Kopieren archivieren"); !ok || r.X+r.W > 360 {
		t.Errorf("cut off: %+v", r)
	}
	if err := tt.Click("Code-Mails nach dem Kopieren archivieren"); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := app.box.load(); !cfg.App.ArchiveCopiedCodes || !app.cfg.App.ArchiveCopiedCodes {
		t.Fatal("the setting is not saved")
	}
	app.copySignInCode("m2", "123456")
	select {
	case id := <-fake.noted:
		if id != "m2" {
			t.Errorf("noted %q", id)
		}
	case <-time.After(3 * time.Second):
		t.Error("not noted")
	}
}
