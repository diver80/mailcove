package nativeui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
)

// fakeMailHandler is a system whose default mail app another program is.
type fakeMailHandler struct {
	mu    sync.Mutex
	st    mailHandlerState
	err   error
	takes bool // the system does what it is asked
	used  int
}

func (f *fakeMailHandler) handler() mailHandler {
	return mailHandler{
		state: func() mailHandlerState { f.mu.Lock(); defer f.mu.Unlock(); return f.st },
		use: func() error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.used++
			if f.err == nil && f.takes {
				f.st.Default, f.st.Current = true, "MailCove"
			}
			return f.err
		},
	}
}

func TestDefaultMailAppSetting(t *testing.T) {
	other := mailHandlerState{Supported: true, Current: "Thunderbird"}
	asks := other
	asks.Asks = true
	for _, tc := range []struct {
		name string
		fake *fakeMailHandler
		want string
	}{
		{"taken over", &fakeMailHandler{st: other, takes: true}, "öffnen sich in MailCove"},
		{"declined", &fakeMailHandler{st: other, err: errors.New("declined")}, "nicht übernommen"},
		{"ignored", &fakeMailHandler{st: other}, "weiterhin mit einem anderen Programm"},
		{"windows asks", &fakeMailHandler{st: asks}, "Windows-Einstellungen"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newParityApp(t, nil, nil)
			app.SetMailHandler(tc.fake.handler())
			app.settings.open, app.settings.tab = true, settingsTabGeneral
			tt := ui.NewTester(app.reactiveTestView(func() {
				app.winW, app.winH = 360, 2400
				app.renderSettingsModal()
			}), 360, 2400)
			has := func(s string) bool { return strings.Contains(strings.Join(tt.Texts(), "|"), s) }
			app.waitFor(t, "state", func() bool { tt.Frame(); return has("öffnet derzeit „Thunderbird“") })
			if tc.fake.used != 0 {
				t.Fatal("changed the default mail app without a click")
			}
			mustClick(t, tt, "MailCove verwenden")
			app.waitFor(t, tc.want, func() bool { tt.Frame(); return has(tc.want) })
			if tc.fake.used != 1 {
				t.Errorf("asked the system %d times", tc.fake.used)
			}
			if got := has("MailCove verwenden"); got == tc.fake.st.Default {
				t.Errorf("button shown = %v", got)
			}
		})
	}
}

func TestDesktopEntryOfDefaultMailApp(t *testing.T) {
	for entry, want := range map[string]bool{
		"mailcove.desktop": true, "MailCove.url-handler.desktop": true, "dev.mailcove.app.url-handler.desktop": true,
		"": false, "thunderbird.desktop": false, "notmailcove.desktop": false,
	} {
		if got := isMailCoveDesktopEntry(entry); got != want {
			t.Errorf("isMailCoveDesktopEntry(%q) = %v", entry, got)
		}
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "applications"), 0o700); err != nil {
		t.Fatal(err)
	}
	entry := "[Desktop Entry]\nGenericName=Mail\nName=Mozilla Thunderbird\nName[de]=X\n[Desktop Action a]\nName=Compose\n"
	if err := os.WriteFile(filepath.Join(dir, "applications", "tb.desktop"), []byte(entry), 0o600); err != nil {
		t.Fatal(err)
	}
	dirs := []string{t.TempDir(), dir}
	for in, want := range map[string]string{"tb.desktop": "Mozilla Thunderbird", "gone.desktop": "gone", "": "", "../x.desktop": ""} {
		if got := desktopEntryName(dirs, in); got != want {
			t.Errorf("desktopEntryName(%q) = %q, want %q", in, got, want)
		}
	}
}

// In a mailto: link "+" is a plus, not a space (RFC 6068): name+tag@… is a common address.
func TestMailtoKeepsPlusInAddresses(t *testing.T) {
	f, ok := ParseMailtoURL("mailto:?to=a+shop@example.org&cc=b%2Bx@example.org&subject=A%20B")
	if !ok || f.To != "a+shop@example.org" || f.CC != "b+x@example.org" || f.Subject != "A B" {
		t.Errorf("got %+v, %v", f, ok)
	}
	// Built without encoding, as some apps do.
	f, ok = ParseMailtoURL("mailto:a@example.org?subject=Ticket #5&body=100% sure\nLine 2")
	if !ok || f.To != "a@example.org" || f.Subject != "Ticket #5" || f.Body != "100% sure\nLine 2" {
		t.Errorf("unencoded: got %+v, %v", f, ok)
	}
}
