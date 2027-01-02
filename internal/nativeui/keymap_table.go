package nativeui

// The one table of keyboard actions. Registration (handleShortcuts), help, tooltips, the command
// palette, the app menu and Settings → Keyboard all read the keymap resolved from it, so a key
// shown is a key that works.

import (
	"context"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/diver80/mailcove/internal/config"
)

// keyScope is where an action's keys act. Keys of different scopes may be the same, except that
// keyScopeAll shares its keys with none.
type keyScope int

const (
	keyScopeAll keyScope = iota
	keyScopeMail
	keyScopeCalendar
	keyScopeContacts
)

func (s keyScope) overlaps(o keyScope) bool {
	return s == o || s == keyScopeAll || o == keyScopeAll
}

// keyAction is one action with its keys. Keys are written as config.json holds them
// (parseKeys), the one shown in tooltips first.
type keyAction struct {
	id     string
	scope  keyScope
	de, en string
	keys   string
	// windowsKeys are further default keys on Windows, which reports keys by position.
	windowsKeys string
	// presets are the keys in a preset where they differ from keys ("" for none).
	presets map[string]string
	// inDialogs keeps a key with ⌘/Ctrl or a function key working while a dialog is open.
	inDialogs bool
	// quiet actions redraw what they change themselves.
	quiet bool
	run   func(a *App, ctx context.Context, c *ui.Context)
}

const (
	keyPresetDefault     = ""
	keyPresetGmail       = "gmail"
	keyPresetSuperhuman  = "superhuman"
	keyPresetThunderbird = "thunderbird"
)

var keyPresets = []struct{ id, name string }{
	{keyPresetDefault, "MailCove"},
	{keyPresetGmail, "Gmail"},
	{keyPresetSuperhuman, "Superhuman"},
	{keyPresetThunderbird, "Thunderbird"},
}

func keyPresetIndex(id string) int {
	for i, p := range keyPresets {
		if p.id == id {
			return i
		}
	}
	return 0
}

// viewActions are the views with an action of their own, in sidebar order. Digits sit on the same
// keys on QWERTZ and QWERTY, and with ⌘ they never type.
var viewActions = []struct{ nav, de, en string }{
	{"focus", "Ansicht: Fokus", "View: Focus"},
	{"recent", "Ansicht: Aktuell", "View: Recent"},
	{"action", "Ansicht: Action", "View: Action"},
	{"snoozed", "Ansicht: Zurückgestellt", "View: Snoozed"},
	{"calendar", "Ansicht: Kalender", "View: Calendar"},
	{"contacts", "Ansicht: Kontakte", "View: Contacts"},
	{"activity", "Ansicht: Aktivität", "View: Activity"},
}

// keyActions is filled in init: its functions lead back to it.
var keyActions []keyAction

func init() {
	gmail := func(keys string) map[string]string { return map[string]string{keyPresetGmail: keys} }
	bird := func(keys string) map[string]string { return map[string]string{keyPresetThunderbird: keys} }
	keyActions = []keyAction{
		// --- Mail ---
		{id: "mail.next", scope: keyScopeMail, keys: "J", presets: bird("F"),
			de: "Nächste Mail öffnen (mit markierten Mails: ohne sie als gelesen zu markieren)", en: "Open next email (with checked emails: without marking it read)",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.moveSelection(ctx, 1) }},
		{id: "mail.previous", scope: keyScopeMail, keys: "K", presets: bird("B"),
			de: "Vorige Mail öffnen", en: "Open previous email",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.moveSelection(ctx, -1) }},
		{id: "mail.scroll-down", scope: keyScopeMail, keys: "Shift+J", quiet: true,
			de: "Lesebereich nach unten scrollen", en: "Scroll the reading pane down",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.scrollReader(1) }},
		{id: "mail.scroll-up", scope: keyScopeMail, keys: "Shift+K", quiet: true,
			de: "Lesebereich nach oben scrollen", en: "Scroll the reading pane up",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.scrollReader(-1) }},
		{id: "mail.back", scope: keyScopeMail, presets: gmail("U"),
			de: "Auswahl aufheben / Mail schließen (wie esc)", en: "Clear selection / close email (as esc does)",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.escapeKey() }},
		{id: "mail.check", scope: keyScopeMail, keys: "X",
			de: "Mail markieren", en: "Check email",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.toggleCheckCurrent(false) }},
		{id: "mail.check-range", scope: keyScopeMail, keys: "Shift+X",
			de: "Bereich markieren", en: "Check range",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.toggleCheckCurrent(true) }},
		{id: "mail.check-all", scope: keyScopeMail, keys: "CmdOrCtrl+A",
			de: "Alle sichtbaren Mails auswählen / abwählen", en: "Select / deselect all visible emails",
			run: func(a *App, _ context.Context, _ *ui.Context) {
				if len(a.messages) > 0 {
					a.ToggleSelectAllVisibleMails()
				}
			}},
		{id: "mail.star", scope: keyScopeMail, keys: "S",
			de: "Stern setzen/entfernen (markierte: alle mit Stern, oder alle ohne, wenn schon alle einen haben)", en: "Toggle star (checked: star all, or unstar all when all are starred)",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.starKey(ctx) }},
		// With next (read) and trash one key per decision while going through Focus.
		{id: "mail.star-next", scope: keyScopeMail, keys: "Shift+S",
			de: "Stern setzen, öffnet die nächste Mail", en: "Star and open the next email",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.starNextKey(ctx) }},
		{id: "mail.toggle-read", scope: keyScopeMail, keys: "U", presets: map[string]string{keyPresetGmail: "", keyPresetThunderbird: "M"},
			de: "Gelesen/ungelesen (markierte: alle gelesen, oder alle ungelesen, wenn schon alle gelesen sind)", en: "Read/unread (checked: mark all read, or all unread when all are read)",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.readKey(ctx, nil) }},
		{id: "mail.mark-read", scope: keyScopeMail, presets: gmail("Shift+I"),
			de: "Als gelesen markieren", en: "Mark as read",
			run: func(a *App, ctx context.Context, _ *ui.Context) { read := true; a.readKey(ctx, &read) }},
		{id: "mail.mark-unread", scope: keyScopeMail, presets: gmail("Shift+U"),
			de: "Als ungelesen markieren", en: "Mark as unread",
			run: func(a *App, ctx context.Context, _ *ui.Context) { read := false; a.readKey(ctx, &read) }},
		// Backspace is the Mac's "delete" key. '#' of Gmail and Superhuman has no key code in mygo.
		{id: "mail.trash", scope: keyScopeMail, keys: "D Backspace Delete",
			presets: map[string]string{keyPresetGmail: "Backspace Delete", keyPresetSuperhuman: "Backspace Delete", keyPresetThunderbird: "Delete Backspace"},
			de:      "In den Papierkorb, öffnet die nächste Mail · mehrere markierte: zweimal drücken", en: "Move to Trash and open the next email · several checked: press twice",
			run: func(a *App, ctx context.Context, c *ui.Context) {
				// A held key must not confirm "press again" by itself.
				if !c.ShortcutRepeated() {
					a.trashKey(ctx)
				}
			}},
		{id: "mail.archive", scope: keyScopeMail, keys: "E", presets: bird("A"),
			de: "Archivieren, öffnet die nächste Mail", en: "Archive and open the next email",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.archiveKey(ctx) }},
		{id: "mail.move", scope: keyScopeMail, keys: "V",
			de: "Verschieben nach… (Ordner desselben Kontos)", en: "Move to… (folders of the same account)",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.OpenMovePicker() }},
		{id: "mail.snooze", scope: keyScopeMail, keys: "B", presets: map[string]string{keyPresetSuperhuman: "H", keyPresetThunderbird: ""},
			de: "Zurückstellen (Zeit in der Befehlspalette wählen)", en: "Snooze (pick the time in the Command Palette)",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.snoozeKey() }},
		{id: "mail.mute", scope: keyScopeMail, keys: "M", presets: map[string]string{keyPresetSuperhuman: "Shift+M", keyPresetThunderbird: "K"},
			de: "Unterhaltung stummschalten: neue Antworten ohne Fokus und Mitteilung", en: "Mute conversation: new replies skip Focus and notifications",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.muteKey(ctx) }},
		{id: "mail.reply", scope: keyScopeMail, keys: "R", presets: bird("CmdOrCtrl+R"),
			de: "Antworten", en: "Reply",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.replyKey("reply") }},
		{id: "mail.reply-all", scope: keyScopeMail, keys: "A Shift+R", presets: bird("CmdOrCtrl+Shift+R"),
			de: "Allen antworten", en: "Reply All",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.replyKey("replyAll") }},
		{id: "mail.forward", scope: keyScopeMail, keys: "F", presets: bird("CmdOrCtrl+L"),
			de: "Weiterleiten", en: "Forward",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.replyKey("forward") }},
		{id: "mail.quick-rule", scope: keyScopeMail, keys: "Q",
			de: "Quick-Regel aus Auswahl", en: "Quick rule from selection",
			run: func(a *App, _ context.Context, _ *ui.Context) {
				if len(a.CheckedMessageIDs()) > 0 || a.selectedID != "" {
					a.OpenQuickRuleWizard()
				}
			}},
		{id: "mail.suggestion-apply", scope: keyScopeMail, keys: "O",
			de: "KI-Triage-Vorschlag übernehmen (markierte oder geöffnete Mail)", en: "Apply the AI triage suggestion (checked or open email)",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.suggestionKey(ctx, true) }},
		{id: "mail.suggestion-dismiss", scope: keyScopeMail, keys: "Shift+O",
			de: "KI-Triage-Vorschlag verwerfen", en: "Dismiss the AI triage suggestion",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.suggestionKey(ctx, false) }},
		// The card above the mail; the AI actions live in the reading toolbar's ⋯ menu.
		{id: "mail.summarize", scope: keyScopeMail, keys: "Shift+A",
			de: "Geöffnete Mail mit KI zusammenfassen", en: "Summarize the open email with AI",
			run: func(a *App, ctx context.Context, _ *ui.Context) {
				if a.selectedMsg != nil && isMailNav(a.navID) {
					a.RunInspectorAI(ctx, "summarize")
				}
			}},
		{id: "mail.original", scope: keyScopeMail, keys: "W",
			de: "Zwischen Original-Layout und formatierter Ansicht wechseln", en: "Switch between the original layout and the formatted view",
			run: func(a *App, ctx context.Context, _ *ui.Context) {
				if isMailNav(a.navID) {
					a.toggleOriginalView(ctx)
				}
			}},
		{id: "go.folder", scope: keyScopeMail, keys: "G",
			de: "Gehe zu Ordner (Befehlspalette)", en: "Go to folder (Command Palette)",
			run: func(a *App, _ context.Context, _ *ui.Context) {
				a.openCommandPaletteWith(a.tr("Ordner: ", "Folder: "))
			}},
		{id: "go.account", scope: keyScopeMail, keys: "Shift+G",
			de: "Gehe zu Konto (Befehlspalette)", en: "Go to account (Command Palette)",
			run: func(a *App, _ context.Context, _ *ui.Context) {
				a.openCommandPaletteWith(a.tr("Konto: ", "Account: "))
			}},

		// --- Everywhere ---
		{id: "app.compose", keys: "C CmdOrCtrl+N", presets: bird("CmdOrCtrl+N"),
			de: "Neue E-Mail", en: "New email",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.composeNewKey() }},
		{id: "app.find", keys: "CmdOrCtrl+F",
			de: "In der geöffneten Mail suchen (ohne offene Mail: Suche)", en: "Find in the open email (no email open: search)",
			run: func(a *App, _ context.Context, _ *ui.Context) {
				if a.selectedMsg != nil && isMailNav(a.navID) {
					a.findInMail()
				} else {
					a.focusSearch = true
				}
			}},
		{id: "app.search", keys: "/",
			de: "Suche (↩ sucht und verlässt das Feld)", en: "Search (↩ searches and leaves the field)",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.focusSearch = true }},
		{id: "app.search-scope", keys: "CmdOrCtrl+Shift+F",
			de: "Suchbereich wechseln: überall / Konto / Ordner", en: "Cycle search scope: everywhere / account / folder",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.cycleSearchScope(); a.focusSearch = true }},
		{id: "app.palette", keys: "CmdOrCtrl+K", inDialogs: true,
			de: "Befehlspalette", en: "Command Palette",
			run: func(a *App, _ context.Context, _ *ui.Context) {
				if !a.modalOpen() || a.cmdPaletteOpen() {
					a.ToggleCommandPalette()
				}
			}},
		{id: "app.assistant", keys: "CmdOrCtrl+J",
			de: "KI-Assistent ein/aus", en: "Toggle AI Assistant",
			run: func(a *App, _ context.Context, _ *ui.Context) {
				a.showCopilot = !a.showCopilot
				if a.showCopilot {
					a.focusChat = true
				}
			}},
		{id: "app.refresh", keys: "CmdOrCtrl+R", presets: bird("F5 F9"),
			de: "Aktualisieren", en: "Refresh",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.RefreshAll(ctx) }},
		{id: "app.undo", keys: "CmdOrCtrl+Z", presets: map[string]string{keyPresetGmail: "Z CmdOrCtrl+Z", keyPresetSuperhuman: "Z CmdOrCtrl+Z"},
			de: "Rückgängig: erst ein noch wartendes Senden, sonst die letzte Mail-Aktion", en: "Undo: a send still waiting first, else the last mail action",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.undoKey(ctx) }},
		{id: "app.print", keys: "CmdOrCtrl+P", quiet: true,
			de: "Geöffnete Mail drucken", en: "Print open email",
			run: func(a *App, ctx context.Context, _ *ui.Context) {
				if a.selectedMsg != nil {
					a.PrintSelectedMessage(ctx)
				}
			}},
		{id: "app.settings", keys: "CmdOrCtrl+,",
			de: "Einstellungen", en: "Settings",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.OpenSettings() }},
		{id: "app.shortcuts", keys: "H", windowsKeys: "Shift+/", presets: map[string]string{keyPresetSuperhuman: ""},
			de: "Kürzel-Übersicht", en: "Shortcuts overview",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.toggleShortcuts() }},
		{id: "app.help", keys: "CmdOrCtrl+/", inDialogs: true,
			de: "Hilfe mit allen Kürzeln", en: "Help with all shortcuts",
			run: func(a *App, _ context.Context, _ *ui.Context) { a.toggleHelp("all") }},
	}
	for i, v := range viewActions {
		nav := v.nav
		keyActions = append(keyActions, keyAction{id: "view." + nav, keys: "CmdOrCtrl+" + string(rune('1'+i)), de: v.de, en: v.en,
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.jumpToNav(ctx, nav) }})
	}
	mode := func(id, keys, de, en string, mode int) keyAction {
		return keyAction{id: id, scope: keyScopeCalendar, keys: keys, de: de, en: en,
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.setCalendarMode(ctx, mode) }}
	}
	keyActions = append(keyActions,
		// --- Calendar and contacts ---
		keyAction{id: "calendar.new", scope: keyScopeCalendar, keys: "N",
			de: "Neuer Termin", en: "New event",
			run: func(a *App, _ context.Context, _ *ui.Context) {
				if !a.readOnly {
					a.OpenNewEventModal(nil)
				}
			}},
		keyAction{id: "calendar.next", scope: keyScopeCalendar, keys: "J",
			de: "Kalender: weiter", en: "Calendar: next",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.stepCalendar(ctx, 1) }},
		keyAction{id: "calendar.previous", scope: keyScopeCalendar, keys: "K",
			de: "Kalender: zurück", en: "Calendar: previous",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.stepCalendar(ctx, -1) }},
		keyAction{id: "calendar.today", scope: keyScopeCalendar, keys: "T",
			de: "Kalender: heute", en: "Calendar: today",
			run: func(a *App, ctx context.Context, _ *ui.Context) { a.calendarToday(ctx) }},
		mode("calendar.day", "D", "Kalender: Tag", "Calendar: day", 2),
		mode("calendar.week", "W", "Kalender: Woche", "Calendar: week", 1),
		mode("calendar.month", "M", "Kalender: Monat", "Calendar: month", 0),
		keyAction{id: "contacts.new", scope: keyScopeContacts, keys: "N",
			de: "Neuer Kontakt", en: "New contact",
			run: func(a *App, _ context.Context, _ *ui.Context) {
				if a.isDirectMode() {
					a.guardContactLeave(a.startNewContact)
				}
			}},
	)
}

func keyActionByID(id string) *keyAction {
	for i := range keyActions {
		if keyActions[i].id == id {
			return &keyActions[i]
		}
	}
	return nil
}

// presetKeys are the action's keys in preset on goos.
func (k *keyAction) presetKeys(preset, goos string) []ui.KeyShortcut {
	keys, own := k.presets[preset]
	if !own {
		keys = k.keys
	}
	if goos == "windows" {
		keys += " " + k.windowsKeys
	}
	return parseKeys(strings.Fields(keys))
}

// parseKeys reads keys as "J", "Shift+J" or "CmdOrCtrl+Shift+F"; what is no key is left out.
func parseKeys(list []string) []ui.KeyShortcut {
	var out []ui.KeyShortcut
	for _, s := range list {
		if k, err := ui.ParseKeyShortcut(s); err == nil && !k.IsZero() {
			out = append(out, k)
		}
	}
	return out
}

// keySpec writes k for config.json, the same on every system.
func keySpec(k ui.KeyShortcut) string {
	if k.Mods&ui.Cmd != 0 {
		k.Mods &^= ui.Cmd
		return "CmdOrCtrl+" + k.Accelerator()
	}
	return k.Accelerator()
}

func keySpecs(keys []ui.KeyShortcut) []string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, keySpec(k))
	}
	return out
}

func isFunctionKey(k ui.Key) bool { return k >= ui.KeyF1 && k <= ui.KeyF12 }

// typesText tells keys that would type or edit in a text field.
func typesText(k ui.KeyShortcut) bool {
	return k.Mods&^ui.Shift == 0 && !isFunctionKey(k.Key)
}

// keyVariants are all the presses that count as k. "/" is the slash key on QWERTY and ⇧7 on
// QWERTZ, which macOS and Linux both report as the slash key (with Shift on QWERTZ). Windows
// reports keys by position, so there ⇧7 is the "/" of QWERTZ, and ⇧/ the "?" of QWERTY.
func keyVariants(k ui.KeyShortcut, goos string) []ui.KeyShortcut {
	if k.Key != ui.KeySlash || k.Mods&ui.Shift != 0 {
		return []ui.KeyShortcut{k}
	}
	shifted := ui.KeyShortcut{Mods: k.Mods | ui.Shift, Key: ui.KeySlash}
	if goos == "windows" && typesText(k) {
		shifted.Key = ui.Key7
	}
	return []ui.KeyShortcut{k, shifted}
}

func keysClash(x, y ui.KeyShortcut, goos string) bool {
	ys := keyVariants(y, goos)
	return slices.ContainsFunc(keyVariants(x, goos), func(v ui.KeyShortcut) bool { return slices.Contains(ys, v) })
}

// reservedKey reports whether k cannot be given to an action: the system, text fields or fixed
// keys of MailCove need it, or it cannot be written down.
func reservedKey(k ui.KeyShortcut, goos string) bool {
	if k.Accelerator() == "" || keySpec(k) == "" {
		return true
	}
	if back, err := ui.ParseKeyShortcut(keySpec(k)); err != nil || back != k {
		return true
	}
	switch k.Key {
	case ui.KeyEscape, ui.KeyEnter, ui.KeyTab, ui.KeySpace, ui.KeyUp, ui.KeyDown, ui.KeyLeft, ui.KeyRight,
		ui.KeyHome, ui.KeyEnd, ui.KeyPageUp, ui.KeyPageDown:
		return true
	case ui.KeyBackspace, ui.KeyDelete:
		return k.Mods != 0 // text fields delete words and lines with them
	case ui.KeyF4:
		if k.Mods != 0 {
			return true // Alt+F4 and Ctrl+F4 close windows
		}
	}
	if k.Mods&ui.Alt != 0 && !isFunctionKey(k.Key) && (k.Mods&ui.Cmd == 0 || goos != "darwin") {
		return true // Option, Alt and AltGr type characters or open menus
	}
	if goos != "darwin" && k.Mods&ui.Super != 0 {
		return true // the desktop's own
	}
	if goos == "darwin" && k.Mods&ui.Ctrl != 0 && k.Mods&ui.Cmd == 0 && !isFunctionKey(k.Key) {
		return true // moves the cursor in text fields
	}
	switch k.Mods {
	case ui.Cmd:
		switch k.Key {
		case ui.KeyA, ui.KeyC, ui.KeyV, ui.KeyX, ui.KeyY, ui.KeyZ, ui.KeyQ, ui.KeyW, ui.KeyS, ui.KeyG:
			return true
		case ui.KeyH, ui.KeyM:
			return goos == "darwin"
		}
	case ui.Cmd | ui.Shift:
		return k.Key == ui.KeyZ || k.Key == ui.KeyV || k.Key == ui.KeyG
	}
	return false
}

// keymap is which keys the actions have now.
type keymap struct {
	goos string
	keys map[string][]ui.KeyShortcut
}

// resolveKeymap gives every action its keys: the user's own first, then the preset's. A key goes to
// one action only, so a hand-edited config.json cannot make two actions run at once.
func resolveKeymap(cfg config.Keyboard, goos string) *keymap {
	km := &keymap{goos: goos, keys: make(map[string][]ui.KeyShortcut, len(keyActions))}
	preset := keyPresets[keyPresetIndex(cfg.Preset)].id
	for i := range keyActions {
		act := &keyActions[i]
		own, ok := cfg.Custom[act.id]
		if !ok {
			continue
		}
		fromPreset := act.presetKeys(preset, goos)
		for _, k := range parseKeys(own) {
			if (!reservedKey(k, goos) || slices.Contains(fromPreset, k)) && km.owner(act, k) == nil {
				km.keys[act.id] = append(km.keys[act.id], k)
			}
		}
	}
	for i := range keyActions {
		act := &keyActions[i]
		if _, ok := cfg.Custom[act.id]; ok {
			continue
		}
		for _, k := range act.presetKeys(preset, goos) {
			if km.owner(act, k) == nil {
				km.keys[act.id] = append(km.keys[act.id], k)
			}
		}
	}
	return km
}

// owner is the action that has k where act would use it (act itself included), nil when it is free.
func (km *keymap) owner(act *keyAction, k ui.KeyShortcut) *keyAction {
	for i := range keyActions {
		o := &keyActions[i]
		if !o.scope.overlaps(act.scope) {
			continue
		}
		for _, have := range km.keys[o.id] {
			if keysClash(have, k, km.goos) {
				return o
			}
		}
	}
	return nil
}

// bindings calls fn for every press the actions listen to.
func (km *keymap) bindings(fn func(act *keyAction, k ui.KeyShortcut)) {
	for i := range keyActions {
		for _, k := range km.keys[keyActions[i].id] {
			for _, v := range keyVariants(k, km.goos) {
				fn(&keyActions[i], v)
			}
		}
	}
}

// keymap is the keymap of the current settings (UI thread).
func (a *App) keymap() *keymap {
	if a.keys == nil {
		a.keys = resolveKeymap(a.cfg.App.Keyboard, runtime.GOOS)
	}
	return a.keys
}

// keyText writes k as MailCove shows keys: "j", "⇧J", "⌘K" or "Ctrl+K", "⌫".
func (a *App) keyText(k ui.KeyShortcut) string {
	if k.IsZero() {
		return ""
	}
	name := k.String()
	switch {
	case k.Mods == 0 && k.Key == ui.KeyBackspace:
		return "⌫"
	case k.Mods == 0 && k.Key == ui.KeyDelete:
		return a.tr("entf", "del")
	case k.Mods == 0 && len(name) == 1:
		return strings.ToLower(name)
	case k.Mods == ui.Shift:
		return "⇧" + ui.KeyShortcut{Key: k.Key}.String()
	}
	return name
}

func (a *App) keyTexts(keys []ui.KeyShortcut, sep string) string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, a.keyText(k))
	}
	return strings.Join(out, sep)
}

// actionKey is the first key of an action (zero when it has none).
func (a *App) actionKey(id string) ui.KeyShortcut {
	if keys := a.keymap().keys[id]; len(keys) > 0 {
		return keys[0]
	}
	return ui.KeyShortcut{}
}

// withKey adds the action's key to a tooltip: "Archive (e)".
func (a *App) withKey(tip, id string) string {
	if k := a.keyText(a.actionKey(id)); k != "" {
		return tip + " (" + k + ")"
	}
	return tip
}

// withKeys fills in the keys of a longer text: "Search{app.search}" becomes "Search (/)".
func (a *App) withKeys(text string) string {
	return keyPlaceholderRe.ReplaceAllStringFunc(text, func(m string) string {
		return a.withKey("", m[1:len(m)-1])
	})
}

var keyPlaceholderRe = regexp.MustCompile(`\{[a-z]+\.[a-z-]+\}`)

// paletteKey is the key the command palette shows for an action. The one with ⌘/Ctrl wins, as it
// also works while typing.
func (a *App) paletteKey(id string) command.Shortcut {
	best := a.actionKey(id)
	for _, k := range a.keymap().keys[id] {
		if !typesText(k) {
			best = k
			break
		}
	}
	return command.Shortcut{Mods: best.Mods, Key: best.Key}
}

// menuAccelerator is the action's key for the app menu, which would take keys that type.
func (a *App) menuAccelerator(id string) string {
	for _, k := range a.keymap().keys[id] {
		if !typesText(k) {
			return k.Accelerator()
		}
	}
	return ""
}

// firstKeys are the first keys of several actions as one hint ("j / k"), without those that have
// none.
func (a *App) firstKeys(sep string, ids ...string) string {
	var keys []ui.KeyShortcut
	for _, id := range ids {
		if k := a.actionKey(id); !k.IsZero() {
			keys = append(keys, k)
		}
	}
	return a.keyTexts(keys, sep)
}

// viewKeys are the views' keys: "⌘1 … ⌘7" while they are in a row, else one after the other.
func (a *App) viewKeys() string {
	ids := make([]string, 0, len(viewActions))
	row := true
	first := a.actionKey("view." + viewActions[0].nav)
	for i, v := range viewActions {
		k := a.actionKey("view." + v.nav)
		row = row && k.Mods == first.Mods && k.Key == ui.Key1+ui.Key(i)
		ids = append(ids, "view."+v.nav)
	}
	if row {
		return a.firstKeys(" … ", ids[0], ids[len(ids)-1])
	}
	return a.firstKeys(" ", ids...)
}
