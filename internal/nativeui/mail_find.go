package nativeui

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// Finding text in the open mail and the unfolded mails of its conversation. The mail list and its
// search stay as they are.

type mailFind struct {
	open  bool
	focus bool   // the field takes the focus in the next render
	msgID string // the mail the bar was opened for
	query string

	// parts are the texts of the mail in the order they show, each marked on its own: mygo passes
	// over selectable views inside a marked element. marks keeps them over redraws.
	parts []*ui.TextHighlight
	marks map[findText]*ui.TextHighlight
	built *ui.Signal[int]  // parts is complete
	match *ui.Signal[int]  // the match the reader is at, from 0, counted over all parts
	away  *ui.Signal[bool] // the reader scrolled away from it: a redraw must not scroll back

	settle int     // frames until the scroll position is the current match's
	y      float32 // that position
}

// findText is one text of the mail: the key of its view and what it shows.
type findText struct{ key, text string }

// findSettle is how many frames a new match takes to be counted and scrolled to.
const findSettle = 4

// findInMail opens the find bar, or gives it the focus again (UI thread).
func (a *App) findInMail() {
	msg := a.selectedMsg
	if msg == nil {
		return
	}
	// The web view, the source view and the phone's text field have no texts to mark.
	if mode := a.readerMode(); mode >= 2 || (mode == 1 && a.isPhone()) {
		a.setReaderMode(context.Background(), msg, 0)
	}
	f := &a.find
	if f.match == nil {
		f.match, f.away, f.built = ui.NewSignal(0), ui.NewSignal(false), ui.NewSignal(0)
	}
	if !f.open {
		f.settle = findSettle
		f.away.Set(false)
		f.match.Set(0)
		f.marks = map[findText]*ui.TextHighlight{}
	}
	f.open, f.focus, f.msgID = true, true, msg.ID
}

func (a *App) closeFind() {
	a.find.open, a.find.focus = false, false
	a.find.parts, a.find.marks = nil, nil
}

// dropFind closes the find bar once its mail is no longer on the screen, so that opening the mail
// again starts without it.
func (a *App) dropFind() {
	if a.find.open && (a.selectedMsg == nil || !isMailNav(a.navID) || (a.isPhone() && a.phoneRouter().Path() != phoneRouteMail)) {
		a.closeFind()
	}
}

// finding reports whether the find bar shows for msg; another mail closes it.
func (a *App) finding(msg *backend.MessageDetail) bool {
	if a.find.open && (msg == nil || a.find.msgID != msg.ID || a.readerMode() >= 2) {
		a.closeFind()
	}
	return a.find.open
}

// count is the number of matches in all parts. It tracks them.
func (f *mailFind) count() int {
	f.built.Get()
	n := 0
	for _, p := range f.parts {
		n += p.Count()
	}
	return n
}

func (a *App) stepFind(d int) {
	f := &a.find
	n := f.count()
	if n == 0 {
		return
	}
	f.settle = findSettle
	f.away.Set(false)
	f.match.Set((min(f.match.Peek(), n-1) + d + n) % n)
}

// markFound marks what the find bar looks for in el, a view of the open mail that shows text. The
// views have to come in the order they show.
func (a *App) markFound(el ui.Element, key, text string) {
	f := &a.find
	if !f.open {
		return
	}
	id := findText{key, text}
	part := f.marks[id]
	if part == nil {
		query := a.strSig(&f.query)
		part = &ui.TextHighlight{Terms: func() []string { return []string{query.Get()} }}
		part.Current = func() int {
			if f.away.Get() {
				return -1
			}
			at := f.match.Get()
			for _, p := range f.parts {
				if p == part {
					return at // past its last match, none is marked
				}
				if at -= p.Count(); at < 0 {
					return -1
				}
			}
			return -1
		}
		f.marks[id] = part
	}
	f.parts = append(f.parts, part)
	el.HighlightText(part)
}

// foundAll ends the views of a mail given to markFound.
func (a *App) foundAll() {
	if f := &a.find; f.open {
		f.built.Set(f.built.Peek() + 1)
	}
}

// renderFindBar is the bar above the open mail, which scrolls in scroll (UI thread). The mail's
// views follow it, up to foundAll.
func (a *App) renderFindBar(msg *backend.MessageDetail, scroll *ui.ScrollState) {
	if !a.finding(msg) {
		return
	}
	f := &a.find
	f.parts = nil
	// Marking the current match scrolls to it, also when a redraw (new mail, say) makes it anew.
	if d := scroll.Y() - f.y; f.settle == 0 && (d > 1 || d < -1) {
		f.away.Set(true)
	}
	ui.AfterFrame(func() {
		if f.settle > 0 {
			f.settle--
			f.y = scroll.Y()
		}
	})
	phone := a.isPhone()
	closeBar := func() {
		a.closeFind()
		a.notifyUI()
	}
	count := func() string {
		n, m := f.count(), f.match.Get()
		switch {
		case a.strSig(&f.query).Get() == "":
			return ""
		case n == 0:
			return a.tr("Keine Treffer", "No matches")
		}
		return a.trf("%d von %d", "%d of %d", min(m+1, n), n)
	}
	none := func() bool { return f.count() == 0 }
	button := func(key string, svg *ui.SVG, label string, off func() bool, run func()) {
		var b ui.Element
		if phone {
			b = phoneIconButton(svg, label, s.Color{}).Key(key)
		} else {
			b = ghostIconBtn(key, svg, label, ghostNeutral, false, false)
		}
		if off != nil {
			b.Disabled(off)
		}
		b.OnClick(run)
	}
	next, prev := func() { a.stepFind(1) }, func() { a.stepFind(-1) }

	ui.Column().Key("find-bar").Style(s.Width(s.Fill), s.NoShrink(true), s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Shortcut(ui.Cmd, ui.KeyG, next)
		ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyG, prev)
		ui.Row().Style(s.Width(s.Fill), s.Padding(4, 14), s.Gap(4), s.Align(s.Center)).Children(func() {
			in := a.textInput(&f.query, func(string) {
				f.settle = findSettle
				f.away.Set(false)
				f.match.Set(0)
			}).Placeholder(a.tr("In dieser Mail suchen", "Find in this email"))
			in.Key("find-field").Label(a.tr("In dieser Mail suchen", "Find in this email")).Style(s.Grow(1), s.MinWidth(0))
			if !phone {
				in.Style(s.MaxWidth(360), s.Padding(5, 10))
			}
			if f.focus {
				f.focus = false
				in.AutoFocus()
				in.SetTextSelection(0, len([]rune(f.query)))
			}
			in.OnSubmit(next)
			in.OnKey(func(k ui.KeyEvent) bool {
				switch {
				case k.Key == ui.KeyEnter && k.Mods == ui.Shift:
					prev()
					return true
				case k.Key == ui.KeyEscape && k.Mods == 0:
					a.blurTextFocus(ui.Current())
					closeBar()
					return true
				}
				return false
			})
			ui.Text(count).Key("find-count").Role(ui.RoleStatus).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.Padding(0, 6), s.NoShrink(true), s.SingleLine(true))
			button("find-prev", iconChevronUp, a.tr("Voriger Treffer (⇧↩)", "Previous match (⇧↩)"), none, prev)
			button("find-next", iconChevronDn, a.tr("Nächster Treffer (↩)", "Next match (↩)"), none, next)
			if !phone {
				ui.Spacer()
			}
			button("find-close", iconX, a.tr("Suche schließen (esc)", "Close find (esc)"), nil, closeBar)
		})
		// Folded mails show no text to search. Unfolding reads them, so it takes a click.
		newer, older := a.conversationSplit(msg)
		var folded []backend.ConversationMessage
		for _, m := range append(newer, older...) {
			if a.conversation.open[m.ID] == nil {
				folded = append(folded, m)
			}
		}
		if len(folded) > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Padding(0, 14, 6, 14)).Children(func() {
				b := softBtn("find-unfold", iconThread, a.trf("Auch in %d weiteren Mails der Unterhaltung suchen", "Also search %d more emails of the conversation", len(folded)),
					a.tr("Klappt sie auf und markiert sie als gelesen", "Unfolds them and marks them as read"))
				if phone {
					b.Style(s.MinHeight(44))
				}
				b.OnClick(func() {
					defer a.notifyUI()
					for _, m := range folded {
						a.toggleConversationMail(context.Background(), m)
					}
				})
			})
		}
	})
}
