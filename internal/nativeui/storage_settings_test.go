package nativeui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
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

func TestKeepOriginalsChoicesShowOtherNumbers(t *testing.T) {
	labels, days := (&App{}).keepOriginalsChoices(45)
	if len(labels) != 5 || days[0] != 45 || !strings.HasPrefix(labels[0], "45") {
		t.Fatalf("%v %v", labels, days)
	}
}
