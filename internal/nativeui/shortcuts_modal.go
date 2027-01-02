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
	var out []keyHint
	h := func(keys, de, en string) {
		if keys != "" {
			out = append(out, keyHint{Keys: keys, Label: a.tr(de, en)})
		}
	}
	first := func(ids ...string) string { return a.firstKeys(" / ", ids...) }
	h(first("mail.next", "mail.previous"), "Nächste / vorige Mail", "Next / previous email")
	h(first("mail.reply", "mail.reply-all", "mail.forward"), "Antworten / Allen / Weiterleiten", "Reply / All / Forward")
	if !a.readOnly {
		trash := a.keymap().keys["mail.trash"]
		h(first("mail.archive"), "Archivieren", "Archive")
		h(a.keyTexts(trash[:min(2, len(trash))], " / "), "Papierkorb", "Trash")
		h(first("mail.move"), "Verschieben", "Move to folder")
		h(first("mail.star"), "Stern", "Star")
		h(first("mail.toggle-read", "mail.mark-read", "mail.mark-unread"), "Gelesen / Ungelesen", "Read / Unread")
		h(first("mail.star-next"), "Stern + nächste Mail", "Star + next email")
		h(first("mail.snooze"), "Zurückstellen", "Snooze")
		h(first("mail.mute"), "Stummschalten", "Mute conversation")
	}
	h(first("mail.check", "mail.check-range"), "Markieren / Bereich", "Check / range")
	h(first("mail.scroll-down", "mail.scroll-up"), "Mail scrollen", "Scroll email")
	h(first("mail.original"), "Original-Layout / formatiert", "Original layout / formatted")
	h(first("mail.summarize"), "Mit KI zusammenfassen", "Summarize with AI")
	h(first("app.search"), "Suchen", "Search")
	h(first("app.find"), "In der Mail suchen", "Find in the email")
	h(first("go.folder"), "Gehe zu Ordner", "Go to folder")
	h(a.viewKeys(), "Ansichten", "Views")
	h(first("app.compose"), "Neue E-Mail", "New email")
	h(first("app.palette"), "Befehlspalette", "Command Palette")
	h(first("app.assistant"), "KI-Assistent ein/aus", "Toggle AI Assistant")
	h(first("app.refresh"), "Aktualisieren", "Refresh")
	h("esc", "Zurück / Schließen", "Back / Close")
	return out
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
