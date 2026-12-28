package nativeui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/mailengine"
)

func TestKeepOriginalsSetting(t *testing.T) {
	for _, w := range []int{360, 900} {
		app := newAuditApp(t, nil)
		app.OpenSettings()
		tt := ui.NewTester(app.reactiveTestView(func() {
			app.winW, app.winH = float32(w), 740
			app.renderSettingsBody()
		}), float32(w), 2400)
		tt.Frame()
		if r, ok := tt.Find("90 Tage"); !ok || r.X+r.W > float32(w) {
			t.Fatalf("%d: the default is not shown: %+v %q", w, r, tt.Texts())
		}
		if err := tt.Click("90 Tage"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click("Immer behalten"); err != nil {
			t.Fatalf("%v %q", err, tt.Texts())
		}
		app.drain()
		tt.Frame()
		if saved, _ := app.box.load(); saved.Mailbox.EffectiveKeepOriginalsDays() != -1 {
			t.Errorf("%d: saved %d", w, saved.Mailbox.KeepOriginalsDays)
		}
		if !strings.Contains(strings.Join(tt.Texts(), "|"), "viele Gigabyte") {
			t.Errorf("%d: no hint about the space it takes", w)
		}
	}
}

// A shorter time removes attachments from the device: it asks first, and Cancel changes nothing.
func TestShorterKeepOriginalsAsksFirst(t *testing.T) {
	for _, w := range []int{360, 900} {
		app := newAuditApp(t, nil)
		app.OpenSettings()
		tt := ui.NewTester(app.reactiveTestView(func() {
			app.winW, app.winH = float32(w), 740
			app.renderSettingsBody()
		}), float32(w), 2600)
		tt.Frame()
		pick := func(from, to string) {
			t.Helper()
			if err := tt.Click(from); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if err := tt.Click(to); err != nil {
				t.Fatalf("%v %q", err, tt.Texts())
			}
			app.drain()
			tt.Frame()
		}
		saved := func() int {
			c, _ := app.box.load()
			return c.Mailbox.EffectiveKeepOriginalsDays()
		}
		pick("90 Tage", "30 Tage")
		if saved() != 90 {
			t.Fatalf("%d: shortened to %d without asking", w, saved())
		}
		if r, ok := tt.Find("Auf 30 Tage verkürzen"); !ok || r.X+r.W > float32(w) {
			t.Fatalf("%d: no question: %+v %q", w, r, tt.Texts())
		}
		if err := tt.Click("Abbrechen"); err != nil {
			t.Fatal(err)
		}
		app.drain()
		tt.Frame()
		if _, ok := tt.Find("Auf 30 Tage verkürzen"); ok || saved() != 90 {
			t.Fatalf("%d: Cancel left the question or changed the setting (%d)", w, saved())
		}
		pick("90 Tage", "30 Tage")
		if err := tt.Click("Auf 30 Tage verkürzen"); err != nil {
			t.Fatal(err)
		}
		app.drain()
		tt.Frame()
		if saved() != 30 {
			t.Fatalf("%d: saved %d", w, saved())
		}
		pick("30 Tage", "1 Jahr") // longer: nothing is lost, no question
		if saved() != 365 {
			t.Fatalf("%d: longer needs no question, saved %d", w, saved())
		}
	}
}

func TestStorageStatusText(t *testing.T) {
	app := newAuditApp(t, nil)
	if text, _ := app.storageStatusText(mailengine.StorageStatus{}); text != "" {
		t.Fatalf("unknown size: %q", text)
	}
	text, warn := app.storageStatusText(mailengine.StorageStatus{Bytes: 8 << 30, Unused: 5 << 30, Shrinks: true})
	if warn || !strings.Contains(text, "8.0 GB") || !strings.Contains(text, "5.0 GB ungenutzt") {
		t.Fatalf("%v %q", warn, text)
	}
	text, warn = app.storageStatusText(mailengine.StorageStatus{Bytes: 8 << 30, Unused: 5 << 30, NeedFree: 7 << 30, Free: 2 << 30})
	if !warn || !strings.Contains(text, "7.0 GB freien Speicherplatz") || !strings.Contains(text, "frei sind 2.0 GB") {
		t.Fatalf("%v %q", warn, text)
	}
	app.direct.storage = mailengine.StorageStatus{Bytes: 3 << 30}
	app.OpenSettings()
	tt := ui.NewTester(app.reactiveTestView(func() {
		app.winW, app.winH = 360, 740
		app.renderSettingsBody()
	}), 360, 2600)
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), "|"), "Datenbank auf diesem Gerät: 3.0 GB") {
		t.Fatalf("the size is not shown: %q", tt.Texts())
	}
}

func TestKeepOriginalsChoicesShowOtherNumbers(t *testing.T) {
	labels, days := (&App{}).keepOriginalsChoices(45)
	if len(labels) != 5 || days[0] != 45 || !strings.HasPrefix(labels[0], "45") {
		t.Fatalf("%v %v", labels, days)
	}
}
