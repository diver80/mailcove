package nativeui

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
)

// keymapSystems are the systems a test can stand in for: on a Mac ui.Cmd is the ⌘ key, so the rules
// of the others do not apply there.
var keymapSystems = func() []string {
	if runtime.GOOS == "darwin" {
		return []string{"darwin"}
	}
	return []string{"darwin", "linux", "windows"}
}()

// Every preset must give each key to one action per scope, on every system.
func TestKeyPresetsHaveNoConflicts(t *testing.T) {
	seen := map[string]bool{}
	for i := range keyActions {
		act := &keyActions[i]
		if act.id == "" || seen[act.id] || act.de == "" || act.en == "" || act.run == nil {
			t.Errorf("action %q is incomplete or there twice", act.id)
		}
		seen[act.id] = true
		for preset, keys := range act.presets {
			if keyPresets[keyPresetIndex(preset)].id != preset {
				t.Errorf("%s: unknown preset %q", act.id, preset)
			}
			if got := parseKeys(strings.Fields(keys)); len(got) != len(strings.Fields(keys)) {
				t.Errorf("%s: %q does not parse", act.id, keys)
			}
		}
		if all := strings.Fields(act.keys + " " + act.windowsKeys); len(parseKeys(all)) != len(all) {
			t.Errorf("%s: %q does not parse", act.id, all)
		}
	}
	for _, preset := range keyPresets {
		for _, goos := range keymapSystems {
			for i := range keyActions {
				x := &keyActions[i]
				for _, k := range x.presetKeys(preset.id, goos) {
					if reservedKey(k, goos) && keySpec(k) != "CmdOrCtrl+A" && keySpec(k) != "CmdOrCtrl+Z" {
						t.Errorf("%s/%s: %s uses the reserved key %s", preset.name, goos, x.id, keySpec(k))
					}
					for j := range keyActions[:i] {
						y := &keyActions[j]
						for _, o := range y.presetKeys(preset.id, goos) {
							if x.scope.overlaps(y.scope) && keysClash(k, o, goos) {
								t.Errorf("%s/%s: %s is both %s and %s", preset.name, goos, keySpec(k), x.id, y.id)
							}
						}
					}
				}
			}
			// What the window listens to is free of doubles as well.
			for _, scope := range []keyScope{keyScopeMail, keyScopeCalendar, keyScopeContacts} {
				taken := map[ui.KeyShortcut]string{}
				resolveKeymap(config.Keyboard{Preset: preset.id}, goos).bindings(func(act *keyAction, k ui.KeyShortcut) {
					if !act.scope.overlaps(scope) {
						return
					}
					if other := taken[k]; other != "" {
						t.Errorf("%s/%s: %s runs %s and %s", preset.name, goos, keySpec(k), other, act.id)
					}
					taken[k] = act.id
				})
			}
		}
	}
}

func TestResolveKeymapCustomKeys(t *testing.T) {
	spec := func(km *keymap, id string) string { return strings.Join(keySpecs(km.keys[id]), " ") }
	for _, goos := range keymapSystems {
		km := resolveKeymap(config.Keyboard{Custom: map[string][]string{
			"mail.archive":     {"D", "CmdOrCtrl+E"}, // takes d from trash
			"mail.star":        {},                   // no key
			"mail.move":        {"D", "Y", "Nonsense", "", "CmdOrCtrl+Q", "Escape"},
			"calendar.today":   {"D"}, // another scope than mail, but day has it there
			"app.assistant":    {"T"}, // everywhere: also in the calendar
			"does.not.exist":   {"J"},
			"mail.next":        {"CmdOrCtrl+K"}, // the palette has it only from the preset
			"mail.check-all":   {"CmdOrCtrl+A"}, // reserved, but its own
			"mail.toggle-read": {"/"},
		}}, goos)
		for id, want := range map[string]string{
			"mail.archive": "D CmdOrCtrl+E", "mail.trash": "Backspace Delete", "mail.star": "", "mail.move": "Y",
			"calendar.today": "D", "calendar.day": "", "app.assistant": "T", "mail.next": "CmdOrCtrl+K", "app.palette": "",
			"mail.check-all": "CmdOrCtrl+A", "mail.toggle-read": "/", "app.search": "", "app.find": "CmdOrCtrl+F", "mail.reply": "R",
		} {
			if got := spec(km, id); got != want {
				t.Errorf("%s: %s = %q, want %q", goos, id, got, want)
			}
		}
	}
	if km := resolveKeymap(config.Keyboard{Preset: "vim"}, "linux"); spec(km, "mail.next") != "J" {
		t.Errorf("an unknown preset must act as MailCove's, got %q", spec(km, "mail.next"))
	}
}

func TestReservedKeys(t *testing.T) {
	for _, goos := range keymapSystems {
		for spec, want := range map[string]bool{
			"J": false, "Shift+J": false, "CmdOrCtrl+E": false, "F5": false, "Delete": false, "-": false,
			"Escape": true, "Enter": true, "Tab": true, "Space": true, "Up": true, "CmdOrCtrl+C": true, "CmdOrCtrl+Enter": true,
			"CmdOrCtrl+Q": true, "CmdOrCtrl+Backspace": true, "Alt+L": true, "Alt+F4": true, "CmdOrCtrl+Shift+Z": true,
			"CmdOrCtrl+M": goos == "darwin",
		} {
			k := parseKeys([]string{spec})
			if len(k) != 1 || reservedKey(k[0], goos) != want {
				t.Errorf("%s: %s reserved = %v, want %v (%v)", goos, spec, !want, want, k)
			}
		}
		// Keys mygo cannot write down could not be saved.
		if !reservedKey(ui.KeyShortcut{Key: ui.Key(0)}, goos) {
			t.Errorf("%s: unnamed key must be reserved", goos)
		}
	}
}

// The preset drives keys, tooltips, help, the short list and the palette alike.
func TestKeyPresetHeadless(t *testing.T) {
	app, loop, _ := keymapApp(t)
	cfg := app.cfg
	cfg.App.Keyboard = config.Keyboard{Preset: keyPresetThunderbird, Custom: map[string][]string{"mail.archive": {"Y"}}}
	cfg.Mailbox.ReadOnly = false
	called := 0
	app.SetKeymapHook(func() { called++ })
	app.applyConfig(cfg)
	app.applyConfig(cfg)
	if called != 1 {
		t.Fatalf("the app menu must follow a changed keymap once, got %d", called)
	}
	tt := ui.NewTester(app.RenderMain, 1380, 860)
	tt.Frame()
	press := func(mods ui.Modifiers, k ui.Key) {
		t.Helper()
		tt.Key(mods, k)
		loop.drain()
		tt.Frame()
	}
	press(0, ui.KeyJ)
	if app.selectedID != "" {
		t.Fatal("j is no key of the Thunderbird preset")
	}
	press(0, ui.KeyF)
	press(0, ui.KeyF)
	press(0, ui.KeyB)
	if app.selectedID != "m1" {
		t.Fatalf("f f b opens the first mail, got %q", app.selectedID)
	}
	if got := app.withKey("Archivieren", "mail.archive"); got != "Archivieren (y)" {
		t.Fatalf("tooltip = %q", got)
	}
	if got := app.withKey("Zurückstellen", "mail.snooze"); got != "Zurückstellen" {
		t.Fatalf("an action without a key has none in its tooltip: %q", got)
	}
	reply := app.keyText(ui.KeyShortcut{Mods: ui.Cmd, Key: ui.KeyR})
	var help []string
	for _, sec := range app.shortcutHelp() {
		for _, r := range sec.rows {
			help = append(help, r.Keys+" "+r.Label)
		}
	}
	if !slices.Contains(help, reply+" Antworten") || !slices.Contains(help, "y Archivieren, öffnet die nächste Mail") {
		t.Fatalf("help does not show the preset's keys: %q", help)
	}
	if got := hintKeys(app.shortcutList()); !strings.HasPrefix(got, "f / b "+reply) {
		t.Fatalf("short list = %q", got)
	}
	for _, it := range app.buildCommandPaletteItems() {
		if it.ID == "act:refresh" && it.Shortcut.Key != ui.KeyF5 {
			t.Fatalf("palette shows %v for refresh", it.Shortcut)
		}
	}
	if app.menuAccelerator("mail.archive") != "" || app.menuAccelerator("app.palette") == "" {
		t.Fatal("the app menu must take the palette's key, but no key that types")
	}

	// A function key acts while the search field has the focus, a mail key does not.
	press(0, ui.KeyF)
	open := app.selectedID
	press(0, ui.KeySlash)
	press(ui.Cmd, ui.KeyR)
	if app.selectedID != open || app.composeOpen {
		t.Fatal("⌘R replied from the search field")
	}
}

func TestMarkReadAndUnreadKeys(t *testing.T) {
	app, loop, st := keymapApp(t)
	read, unread := true, false
	app.selectedID = "m2" // read already
	before, _ := st.rpc.snapshot()
	app.readKey(context.Background(), &read)
	loop.drain()
	if after, _ := st.rpc.snapshot(); len(after) != len(before) || app.currentHeader().Unread {
		t.Fatal("marking a read mail read must do nothing")
	}
	app.readKey(context.Background(), &unread)
	loop.drain()
	if !app.currentHeader().Unread {
		t.Fatal("mail not marked unread")
	}
}

// Settings → Keyboard: record a key, see a conflict, take the key over, save, and reset.
func TestSettingsKeyboardHeadless(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.OpenSettings()
	app.settings.tab = settingsTabKeyboard
	tt := ui.NewTester(app.RenderMain, 1380, 1000)
	tt.Frame()
	press := func(mods ui.Modifiers, k ui.Key) {
		t.Helper()
		tt.Key(mods, k)
		loop.drain()
		tt.Frame()
	}
	click := func(s string) {
		t.Helper()
		if err := tt.Click(s); err != nil {
			t.Fatalf("%v: %v", err, tt.Texts())
		}
		loop.drain()
		tt.Frame()
	}
	const next = "Nächste Mail öffnen (mit markierten Mails: ohne sie als gelesen zu markieren)"
	record := "Taste ändern: " + next + " (j)"
	click(record)
	if !tt.HasText("Taste drücken…") {
		t.Fatalf("not recording: %v", tt.Texts())
	}
	press(0, ui.KeyEscape)
	if app.settings.recording != "" || !app.settings.open || app.settingsDirty() {
		t.Fatal("Esc must only stop recording")
	}
	click(record)
	press(ui.Cmd, ui.KeyC)
	if !tt.HasText("ist fest belegt") || app.settings.recording == "" {
		t.Fatalf("a reserved key must be refused: %v", tt.Texts())
	}
	press(0, ui.KeyE)
	if !tt.HasText("e gehört schon zu „Archivieren") {
		t.Fatalf("a key in use must be refused: %v", tt.Texts())
	}
	click("Trotzdem hier verwenden (↩)")
	km := resolveKeymap(app.settings.keyboard, runtime.GOOS)
	if app.keyTexts(km.keys["mail.next"], " ") != "e" || len(km.keys["mail.archive"]) != 0 || !app.settingsDirty() {
		t.Fatalf("e not taken over: %v", app.settings.keyboard)
	}
	// The recorder ends with the focus, and Enter takes a key over like the button.
	click("Taste ändern: Mail markieren (x)")
	click("Voreinstellung")
	if app.settings.recording != "" || !tt.HasText("Voreinstellung") {
		t.Fatal("recording must end when the button loses the focus")
	}
	click("Taste ändern: Mail markieren (x)")
	press(0, ui.KeyS)
	press(0, ui.KeyEnter)
	if km := resolveKeymap(app.settings.keyboard, runtime.GOOS); app.keyTexts(km.keys["mail.check"], " ") != "s" || app.settings.recording != "" {
		t.Fatalf("Enter must take s over: %v", app.settings.keyboard)
	}
	// A real click has frames between press and release: the one that ends a recording still counts.
	slowClick := func(s string) {
		t.Helper()
		r, ok := tt.Find(s)
		if !ok {
			t.Fatalf("no %q: %v", s, tt.Texts())
		}
		at := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		tt.Press(at, 0)
		loop.drain()
		tt.Frame()
		tt.Release(at)
		loop.drain()
		tt.Frame()
	}
	click("Taste ändern: Bereich markieren (⇧X)")
	slowClick("Voreinstellung")
	if app.settings.recording != "" || tt.HasText("Taste drücken…") {
		t.Fatal("a click on blank space must end the recording")
	}
	click("Taste ändern: Bereich markieren (⇧X)")
	slowClick("Taste ändern: Vorige Mail öffnen (k)")
	if app.settings.recording != "mail.previous" {
		t.Fatalf("the click on another key was lost: %q", app.settings.recording)
	}
	slowClick("Allgemein")
	if app.settings.tab != settingsTabGeneral {
		t.Fatal("the click on a tab was lost")
	}
	app.settings.tab = settingsTabKeyboard
	app.NotifyUI()
	tt.Frame()
	// Taking it back leaves the loser without a key, and the archive with a key that wins.
	app.assignKey(keyActionByID("mail.archive"), ui.KeyShortcut{Key: ui.KeyE})
	km = resolveKeymap(app.settings.keyboard, runtime.GOOS)
	if app.keyTexts(km.keys["mail.archive"], " ") != "e" || len(km.keys["mail.next"]) != 0 {
		t.Fatalf("e not taken back: %v", app.settings.keyboard)
	}
	app.settings.recording = "mail.next"
	app.recordKey(ui.KeyShortcut{Mods: ui.Shift, Key: ui.KeyN})
	if app.keyText(app.actionKey("mail.next")) != "j" {
		t.Fatal("the draft must not act before it is saved")
	}
	if !app.SaveSettings() {
		t.Fatal(app.settings.err)
	}
	if app.keyText(app.actionKey("mail.next")) != "⇧N" {
		t.Fatalf("saved key not in use: %v", app.cfg.App.Keyboard)
	}
	app.NotifyUI() // as the Save button does
	tt.Frame()
	press(ui.Shift, ui.KeyN)
	if app.selectedID != "m1" {
		t.Fatalf("⇧N must open the first mail, got %q", app.selectedID)
	}
	app.OpenSettings()
	app.settings.tab = settingsTabKeyboard
	app.NotifyUI()
	tt.Frame()
	click("Alle zurücksetzen")
	if len(app.settings.keyboard.Custom) != 0 || len(app.cfg.App.Keyboard.Custom) == 0 {
		t.Fatal("reset must clear the draft only")
	}
}

// Keys that can be changed are named through withKey and its like, never in a text itself.
func TestNoFixedKeysInTexts(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	hint := regexp.MustCompile(`"[^"\n]*(?:[⌘⇧]+(?:[A-Z0-9]\b|[,/][^a-z])| \([a-z]\)|\([a-z] / )[^"\n]*"`)
	fixed := map[string]string{ // keys that never change
		"handoff.go": "⌘V", "views_compose.go": "⌘J", "views_copilot.go": "⌘Enter", "keymap.go": "", "i18n.go": "", "compose_editor.go": "",
	}
	for _, name := range files {
		ok, known := fixed[name]
		if strings.HasSuffix(name, "_test.go") || known && ok == "" {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			for _, m := range hint.FindAllString(line, -1) {
				if !known || !strings.Contains(m, ok) {
					t.Errorf("%s:%d names a key itself: %s", name, i+1, m)
				}
			}
		}
	}
	app := &App{cfg: config.Default()}
	app.cfg.App.Keyboard.Custom = map[string][]string{"app.search": {}, "app.palette": {"Y"}}
	if got := app.withKeys("Suche{app.search}, Palette{app.palette}"); got != "Suche, Palette (y)" {
		t.Errorf("withKeys = %q", got)
	}
}
