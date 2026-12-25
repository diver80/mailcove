package nativeui

import (
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backup"
	"github.com/diver80/mailcove/internal/config"
)

func TestBackupFileThereAndBack(t *testing.T) {
	app, loop, _ := keymapApp(t)
	b := &app.settings.backup
	idle := func() {
		t.Helper()
		if !loop.waitUntil(t, 20*time.Second, func() bool { return !b.busy && b.msg != "" }) {
			t.Fatal("no result")
		}
	}
	path := filepath.Join(t.TempDir(), backup.FileName(time.Now()))
	app.SetFilePickerHook(func(_ FilePickRequest, done func([]string)) { done([]string{path}) })
	tpl := config.ComposeTemplate{ID: "tpl-9", Name: "Danke", Body: "Vielen Dank"}
	if _, err := app.updateConfig(func(c *config.Config) error { c.App.ComposeTemplates = []config.ComposeTemplate{tpl}; return nil }); err != nil {
		t.Fatal(err)
	}

	b.passphrase = "kurz"
	app.ExportBackup()
	if !b.err || b.busy {
		t.Fatalf("weak passphrase: %q", b.msg)
	}
	b.passphrase, b.repeat = "vier zufällige Wörter", "vier zufällige Worte"
	app.ExportBackup()
	if !b.err || b.busy {
		t.Fatalf("different passphrases: %q", b.msg)
	}
	b.repeat = b.passphrase
	app.ExportBackup()
	idle()
	st, err := os.Stat(path)
	if b.err || err != nil || b.passphrase != "" || b.repeat != "" {
		t.Fatalf("export: %q (%v)", b.msg, err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}

	if _, err := app.updateConfig(func(c *config.Config) error { c.App.ComposeTemplates = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	b.passphrase, b.msg = "ein ganz anderes Kennwort", ""
	app.ImportBackup()
	idle()
	if !b.err || !strings.Contains(b.msg, "Falsches Kennwort") {
		t.Fatalf("wrong passphrase: %q", b.msg)
	}
	for _, want := range []string{"1 Vorlagen", "Nichts geändert"} {
		b.passphrase, b.msg = "vier zufällige Wörter", ""
		app.ImportBackup()
		idle()
		if b.err || !strings.Contains(b.msg, want) {
			t.Fatalf("import: %q, want %q", b.msg, want)
		}
		if ts := app.cfg.App.ComposeTemplates; len(ts) != 1 || ts[0] != tpl {
			t.Fatalf("templates: %+v", ts)
		}
	}

	// Phones hand the file to the system's save dialog; closing the settings forgets the passphrase.
	var handed string
	app.SetSaveCopyHook(func(p, name string) (string, error) {
		data, err := os.ReadFile(p)
		if _, oerr := backup.Open(data, "vier zufällige Wörter"); err != nil || oerr != nil {
			t.Errorf("handed file: %v, %v", err, oerr)
		}
		handed = p
		return "", nil // cancelled
	})
	b.passphrase, b.repeat, b.msg = "vier zufällige Wörter", "vier zufällige Wörter", ""
	app.ExportBackup()
	if !loop.waitUntil(t, 20*time.Second, func() bool { return !b.busy }) || b.err || b.passphrase == "" {
		t.Fatalf("cancelled: %q", b.msg)
	}
	if _, err := os.Stat(handed); handed == "" || !os.IsNotExist(err) {
		t.Fatalf("the copy for the dialog must go: %q %v", handed, err)
	}
	app.stopLANQRSession()
	if b.passphrase != "" || b.repeat != "" {
		t.Fatal("passphrase still there")
	}

	for _, w := range []float32{700, 360} {
		app.winW = w
		tt := ui.NewTester(func() { ui.Column().Children(app.renderSettingsBackupSection) }, w, 420)
		tt.Frame()
		for _, want := range []string{"Sichern…", "Aus Datei übernehmen…"} {
			if r, ok := tt.Find(want); !ok || r.X+r.W > w {
				t.Fatalf("%v: %q at %v", w, want, r)
			}
		}
		if dir := os.Getenv("SHOT"); dir != "" {
			f, _ := os.Create(filepath.Join(dir, "backup-"+string(rune('0'+int(w/100)))+".png"))
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}
}
