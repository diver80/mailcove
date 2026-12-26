package nativeui

import (
	"maps"
	"runtime"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
)

func cloneKeyboard(k config.Keyboard) config.Keyboard {
	k.Custom = maps.Clone(k.Custom)
	return k
}

func (st *settingsUI) stopRecordingKey() {
	st.recording, st.keyRefused, st.keyClash, st.keyClashFor = "", "", ui.KeyShortcut{}, ""
}

// setActionKeys gives an action its own keys in the settings draft; keys that are the preset's
// are no change and leave no entry.
func (st *settingsUI) setActionKeys(act *keyAction, keys []ui.KeyShortcut, goos string) {
	kb := cloneKeyboard(st.keyboard)
	if slices.Equal(keys, act.presetKeys(keyPresets[keyPresetIndex(kb.Preset)].id, goos)) {
		delete(kb.Custom, act.id)
	} else {
		if kb.Custom == nil {
			kb.Custom = map[string][]string{}
		}
		kb.Custom[act.id] = keySpecs(keys)
	}
	st.keyboard = kb
}

// recordKey takes the key pressed for the action being recorded. A reserved key or one another
// action has is refused with the reason, and recording goes on.
func (a *App) recordKey(k ui.KeyShortcut) {
	st := &a.settings
	act := keyActionByID(st.recording)
	if act == nil {
		return
	}
	st.keyRefused, st.keyClash, st.keyClashFor = "", ui.KeyShortcut{}, ""
	// "?" of other systems than Windows is the "/" of QWERTZ (keyVariants).
	if k.Key == ui.KeySlash && k.Mods == ui.Shift && runtime.GOOS != "windows" {
		k.Mods = 0
	}
	preset := act.presetKeys(keyPresets[keyPresetIndex(st.keyboard.Preset)].id, runtime.GOOS)
	if reservedKey(k, runtime.GOOS) && !slices.Contains(preset, k) {
		name := a.keyText(k)
		if name == "" {
			st.keyRefused = a.tr("Diese Taste lässt sich nicht verwenden.", "This key cannot be used.")
		} else {
			st.keyRefused = a.trf("%s ist fest belegt und lässt sich nicht verwenden.", "%s is reserved and cannot be used.", name)
		}
		return
	}
	if o := resolveKeymap(st.keyboard, runtime.GOOS).owner(act, k); o != nil && o != act {
		st.keyClash, st.keyClashFor = k, o.id
		st.keyRefused = a.trf("%s gehört schon zu „%s“.", "%s already belongs to “%s”.", a.keyText(k), a.tr(o.de, o.en))
		return
	}
	a.assignKey(act, k)
}

// assignKey makes k the action's only key and takes it from whichever actions have it.
func (a *App) assignKey(act *keyAction, k ui.KeyShortcut) {
	st := &a.settings
	st.setActionKeys(act, []ui.KeyShortcut{k}, runtime.GOOS)
	for i := range keyActions {
		o := &keyActions[i]
		own, custom := st.keyboard.Custom[o.id]
		if o == act || !custom || !o.scope.overlaps(act.scope) {
			continue // the preset's keys give way by themselves, and come back with a reset
		}
		keys := parseKeys(own)
		left := slices.DeleteFunc(slices.Clone(keys), func(h ui.KeyShortcut) bool { return keysClash(h, k, runtime.GOOS) })
		if len(left) != len(keys) {
			st.setActionKeys(o, left, runtime.GOOS)
		}
	}
	if _, custom := st.keyboard.Custom[act.id]; !custom && resolveKeymap(st.keyboard, runtime.GOOS).owner(act, k) != act {
		// The preset's own key, taken by another action before: write it down so that it wins.
		kb := cloneKeyboard(st.keyboard)
		if kb.Custom == nil {
			kb.Custom = map[string][]string{}
		}
		kb.Custom[act.id] = []string{keySpec(k)}
		st.keyboard = kb
	}
	st.stopRecordingKey()
}

// recordingKeyPress handles a key while a shortcut is being recorded.
func (a *App) recordingKeyPress(ev ui.KeyEvent) bool {
	if a.settings.recording == "" {
		return false
	}
	st := &a.settings
	switch {
	case ev.Repeat || ev.Key == ui.KeyUnknown && (ev.Code == 0 || ev.Code == ui.CodeCapsLock || ev.Code >= ui.CodeControlLeft && ev.Code <= ui.CodeSuperRight):
		return true // a modifier alone
	case ev.Key == ui.KeyEnter && ev.Mods == 0 && st.keyClashFor != "":
		a.assignKey(keyActionByID(st.recording), st.keyClash)
	case ev.Key == ui.KeyTab && ev.Mods&^ui.Shift == 0:
		a.settings.stopRecordingKey()
		a.notifyUI()
		return false // the focus moves on
	case ev.Key == ui.KeyEscape && ev.Mods == 0:
		a.settings.stopRecordingKey()
	default:
		a.recordKey(ui.KeyShortcut{Mods: ev.Mods & (ui.Super | ui.Ctrl | ui.Alt | ui.Shift), Key: ev.Key})
	}
	a.notifyUI()
	return true
}

func (a *App) renderSettingsKeyboard(field func(string, string, func()), note func(string, s.Color)) {
	st := &a.settings
	km := resolveKeymap(st.keyboard, runtime.GOOS)

	a.settingsSection(a.tr("Tastenkürzel", "Keyboard Shortcuts"))
	names := make([]string, len(keyPresets))
	for i, p := range keyPresets {
		names[i] = p.name
	}
	field("set-key-preset", a.tr("Voreinstellung", "Preset"), func() {
		a.selectValue(names[keyPresetIndex(st.keyboard.Preset)], names, func(v string) {
			st.stopRecordingKey()
			st.keyboard.Preset = keyPresets[max(slices.Index(names, v), 0)].id
		}).Key("set-key-preset-s").Style(s.Grow(1))
	})
	if keyPresetIndex(st.keyboard.Preset) != 0 {
		note(a.tr("So nah am Vorbild, wie es geht: Tastenfolgen (g i) und # gibt es in MailCove nicht.",
			"As close to the original as possible: MailCove has no key sequences (g i) and no #."), s.Palette.TextMuted)
	}
	note(a.tr("Klicke auf eine Taste und drücke die neue; sie ersetzt alle bisherigen dieser Aktion. Esc bricht ab. Einzeltasten wirken nur, wenn kein Eingabefeld aktiv ist.",
		"Click a key and press the new one; it replaces all the action had. Esc cancels. Single keys only act while no text field has focus."), s.Palette.TextMuted)
	if n := len(st.keyboard.Custom); n > 0 {
		ui.Row().Key("set-key-own").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(a.trf("Eigene Belegungen: %d", "Keys of your own: %d", n)).Style(s.FontSize(12), s.Grow(1))
			ui.Button(a.tr("Alle zurücksetzen", "Reset all")).Key("set-key-reset-all").OnClick(func() {
				st.stopRecordingKey()
				st.keyboard.Custom = nil
				a.notifyUI()
			})
		})
	}
	for _, sec := range a.keyScopes() {
		a.settingsSection(sec.title)
		for i := range keyActions {
			if act := &keyActions[i]; act.scope == sec.scope {
				a.renderKeyRow(act, km)
			}
		}
	}
}

func (a *App) renderKeyRow(act *keyAction, km *keymap) {
	st := &a.settings
	label := a.tr(act.de, act.en)
	recording := st.recording == act.id
	_, custom := st.keyboard.Custom[act.id]
	keys := km.keys[act.id]
	rec := ui.NewSignal(recording)
	ui.Column().Key("set-key-"+act.id).Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0))
			text, fg, border := a.keyTexts(keys, "  ·  "), s.Palette.Text, s.Palette.Border
			switch {
			case text == "":
				text, fg = a.tr("keine", "none"), s.Palette.TextMuted
			case custom:
				border = s.Palette.Accent
			}
			btn := ui.ButtonBase().Key("set-key-rec-"+act.id).Style(s.MinWidth(130), s.NoShrink(true), s.Justify(s.Center), s.Padding(3, 8), s.Radius(5),
				s.Background(s.Palette.Background), s.BorderWidth(1),
				s.BorderColor(func() s.Color {
					if rec.Get() {
						return s.Palette.Accent
					}
					return border
				}),
				s.TextColor(func() s.Color {
					if rec.Get() {
						return s.Palette.Accent
					}
					return fg
				}), s.Hover(s.Background(s.Palette.SurfaceHover))).
				Label(a.trf("Taste ändern: %s (%s)", "Change key: %s (%s)", label, text))
			btn.Children(func() {
				ui.Text(func() string {
					if rec.Get() {
						return a.tr("Taste drücken…", "Press a key…")
					}
					return text
				}).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Bold), s.SingleLine(true))
			})
			btn.OnClick(func() {
				again := st.recording == act.id
				st.stopRecordingKey()
				if !again {
					st.recording = act.id
				}
				a.notifyUI()
			})
			btn.OnKey(a.recordingKeyPress)
			if recording {
				st.recordRender++
				render := st.recordRender // a redraw replaces the button, which then loses the focus to the new one
				btn.OnFocus(func(in bool) {
					if !in && st.recording == act.id && render == st.recordRender {
						st.stopRecordingKey()
						rec.Set(false) // a redraw here would swallow the click that took the focus
					}
				})
				btn.Focus()
			}
			// As wide as both buttons, so that the keys stay in one column.
			ui.Row().Style(s.Width(68), s.NoShrink(true), s.Gap(6)).Children(func() {
				if len(keys) > 0 {
					iconBtn("set-key-clear-"+act.id, iconX, a.trf("Keine Taste: %s", "No key: %s", label), s.Color{}, false).OnClick(func() {
						st.stopRecordingKey()
						st.setActionKeys(act, nil, runtime.GOOS)
						a.notifyUI()
					})
				}
				if custom {
					iconBtn("set-key-reset-"+act.id, iconUndo, a.trf("Zurücksetzen: %s", "Reset: %s", label), s.Color{}, false).OnClick(func() {
						st.stopRecordingKey()
						kb := cloneKeyboard(st.keyboard)
						delete(kb.Custom, act.id)
						st.keyboard = kb
						a.notifyUI()
					})
				}
			})
		})
		if recording && st.keyRefused != "" {
			// Hidden, not removed, when recording ends: the rows below stay under the pointer.
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Opacity(func() float32 {
				if rec.Get() {
					return 1
				}
				return 0
			})).Children(func() {
				ui.Text(st.keyRefused).Style(s.FontSize(11.5), s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0))
				if st.keyClashFor != "" {
					ui.Button(a.tr("Trotzdem hier verwenden (↩)", "Use it here instead (↩)")).Key("set-key-take").KeepFocus().OnClick(func() {
						if st.recording == act.id && st.keyClashFor != "" {
							a.assignKey(act, st.keyClash)
						}
						a.notifyUI()
					})
				}
			})
		}
	})
}
