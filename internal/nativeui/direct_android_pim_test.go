package nativeui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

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
