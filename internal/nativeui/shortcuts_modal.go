package nativeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// toggleShortcuts opens or closes the compact keyboard shortcuts dialog (h, "? Shortcuts").
func (a *App) toggleShortcuts() {
	a.shortcutsOpen = !a.shortcutsOpen
}

// shortcutList is what the compact shortcuts dialog lists, most used first. Write actions are
// left out in read-only mode, where their keys only report that the change is blocked.
func (a *App) shortcutList() []keyHint {
	h := func(keys, de, en string) keyHint { return keyHint{Keys: formatShortcuts(keys), Label: a.tr(de, en)} }
	out := []keyHint{
		h("j / k", "Nächste / vorige Mail", "Next / previous email"),
		h("r / a / f", "Antworten / Allen / Weiterleiten", "Reply / All / Forward"),
	}
	if !a.readOnly {
		out = append(out,
			h("e", "Archivieren", "Archive"),
			h("d / ⌫", "Papierkorb", "Trash"),
			h("v", "Verschieben", "Move to folder"),
			h("s / u", "Stern / Gelesen", "Star / Unread"),
			h("shift+s", "Stern + nächste Mail", "Star + next email"),
			h("b", "Zurückstellen", "Snooze"),
		)
	}
	return append(out,
		h("x / shift+x", "Markieren / Bereich", "Check / range"),
		h("shift+j / k", "Mail scrollen", "Scroll email"),
		h("shift+a", "Mit KI zusammenfassen", "Summarize with AI"),
		h("/", "Suchen", "Search"),
		h("g", "Gehe zu Ordner", "Go to folder"),
		h("⌘1 … ⌘7", "Ansichten", "Views"),
		h("c", "Neue E-Mail", "New email"),
		h("⌘K", "Befehlspalette", "Command Palette"),
		h("⌘J", "KI-Assistent ein/aus", "Toggle AI Assistant"),
		h("⌘R", "Aktualisieren", "Refresh"),
		h("esc", "Zurück / Schließen", "Back / Close"),
	)
}

// renderShortcutsModal is the small centered keyboard shortcuts overlay; the full list and
// the help chapters stay one click away.
func (a *App) renderShortcutsModal() {
	a.modal(&a.shortcutsOpen, func() {
		ui.Column().Key("shortcuts-modal").Style(s.Width(a.modalW(360)), s.Padding(16, 18), s.Radius(12), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text(a.tr("Tastenkürzel", "Keyboard Shortcuts")).Style(s.FontSize(14), s.FontWeight(s.Bold), s.Grow(1))
				esc := ui.ButtonBase().Key("shortcuts-x").Style(s.Padding(2, 6), s.Radius(5), s.TextColor(s.Palette.TextMuted), s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text))).
					Label(a.tr("Schließen", "Close")).Tooltip(a.tr("Schließen (esc)", "Close (esc)"))
				esc.Children(func() {
					ui.Text("ESC").Style(s.FontSize(10.5), s.FontWeight(s.Bold), s.SingleLine(true))
				})
				esc.OnClick(func() {
					a.shortcutsOpen = false
					a.notifyUI()
				})
			})
			ui.Column().Style(s.Width(s.Fill), s.Gap(7)).Children(func() {
				for _, h := range a.shortcutList() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
						ui.Text(h.Label).Style(s.FontSize(12.5), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
						ui.Text(h.Keys).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
							s.Padding(1, 6), s.Radius(4), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
					})
				}
			})
			ui.Divider()
			more := ui.ButtonBase().Key("shortcuts-help").Style(s.Padding(2, 0), s.TextColor(s.Palette.Accent), s.Hover(s.TextColor(s.Palette.AccentHover))).
				Label(a.tr("Alle Kürzel & Hilfe…", "All shortcuts & help…"))
			more.Children(func() {
				ui.Text(a.tr("Alle Kürzel & Hilfe…", "All shortcuts & help…")).Style(s.FontSize(12), s.SingleLine(true))
			})
			more.OnClick(func() {
				a.shortcutsOpen = false
				a.toggleHelp("shortcuts")
				a.notifyUI()
			})
		})
	})
}
