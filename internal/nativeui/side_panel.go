package nativeui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The right-hand side panels (AI Assistant, the AI writing assistant while composing, the web
// preview) share one look: a header with an icon tile, title and a muted subtitle; calm content
// sections with small uppercase labels; and, where the panel takes input, a prominent composer
// pinned to the bottom, so the input field is not overlooked below the content.

// sidePanelHeader draws a side panel's header. sub renders under the title (may be nil),
// actions sit before the close button (may be nil); onClose nil hides the close button.
func (a *App) sidePanelHeader(key string, icon *ui.SVG, title string, sub, actions func(), closeTip string, onClose func()) {
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(10), s.Align(s.Center), s.BorderColor(s.Palette.
		Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Column().Style(s.Width(28), s.Height(28), s.Radius(8), s.Background(withAlpha(s.Palette.Accent, 0.16)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
			ui.Icon(icon).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Accent))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3), s.Align(s.Start)).Children(func() {
			ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.SingleLine(true))
			if sub != nil {
				sub()
			}
		})
		if actions != nil {
			actions()
		}
		if onClose != nil {
			if closeTip == "" {
				closeTip = a.tr("Schließen", "Close")
			}
			iconBtn(key+"-close", iconX, closeTip, s.Palette.TextMuted, false).OnClick(func() {
				onClose()
				a.notifyUI()
			})
		}
	})
}

// modalHeader renders a consistent dialog header with an accent-tinted icon tile, bold title,
// optional muted subtitle, optional trailing widgets (e.g. badges/refresh), and a vector close button.
func (a *App) modalHeader(closeKey string, icon *ui.SVG, title, subtitle string, trailing func(), onClose func()) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		if icon != nil {
			ui.Column().Style(s.Width(28), s.Height(28), s.Radius(8), s.Background(withAlpha(s.Palette.Accent, 0.14)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				ui.Icon(icon).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Accent))
			})
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(15.5), s.FontWeight(s.Bold), s.SingleLine(true))
			if subtitle != "" {
				ui.Text(subtitle).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			}
		})
		if trailing != nil {
			trailing()
		}
		if onClose != nil {
			closeBtn := iconBtn(closeKey, iconX, a.tr("Schließen", "Close"), s.Palette.TextMuted, false)
			if a.isPhone() {
				closeBtn.Style(s.MinHeight(40), s.Padding(8, 10))
			}
			closeBtn.OnClick(func() {
				onClose()
				a.notifyUI()
			})
		}
	})
}

// sidePanelPill is a small clickable chip under a panel title (e.g. the active AI model); it
// shows a chevron and calls onClick when clicked.
func (a *App) sidePanelPill(key, label, tooltip string, open bool, onClick func()) {
	bg := withAlpha(s.Palette.Accent, 0.10)
	bdr := withAlpha(s.Palette.Accent, 0.30)
	if open {
		bg = withAlpha(s.Palette.Accent, 0.20)
		bdr = withAlpha(s.Palette.Accent, 0.60)
	}
	b := ui.Button("").Key(key).Style(s.Padding(2, 8), s.Gap(4), s.Align(s.Center), s.Radius(999), s.Background(bg), s.BorderWidth(1), s.BorderColor(bdr)).Label(label)
	if tooltip != "" {
		b.Tooltip(tooltip)
	}
	b.Children(func() {
		ui.Icon(iconCpu).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.Accent))
		ui.Text(label).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		chev := iconChevronDn
		if open {
			chev = iconChevronUp
		}
		ui.Icon(chev).Style(s.Width(10), s.Height(10), s.TextColor(s.Palette.TextMuted))
	})
	b.OnClick(func() {
		if onClick != nil {
			onClick()
		}
		a.notifyUI()
	})
}

// sidePanelSectionLabel is the small uppercase caption above a group in a side panel.
func sidePanelSectionLabel(text string) {
	ui.Text(strings.ToUpper(text)).Style(s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
}

// sidePanelSuggestion is a full-width, left-aligned, borderless action row with an icon, a
// label and an optional muted hint (used for quick prompts / quick actions); only hovering
// gives it a background.
func (a *App) sidePanelSuggestion(key string, icon *ui.SVG, label, hint string, disabled bool, onClick func()) {
	b := ui.ButtonBase().Key(key).Style(s.Width(s.Fill), s.Padding(7, 10), s.Gap(10), s.Align(s.Center), s.Justify(s.Start), s.Radius(8),
		s.Hover(s.Background(s.Palette.SurfaceHover)), s.Disabled(s.Opacity(0.45))).Label(label)
	if hint != "" {
		b.Tooltip(hint)
	}
	if disabled {
		b.Disabled(true)
	}
	b.Children(func() {
		ui.Icon(icon).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Accent), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(label).Style(s.FontSize(12.5), s.SingleLine(true))
			if hint != "" {
				ui.Text(hint).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			}
		})
	})
	b.OnClick(func() {
		if !disabled && onClick != nil {
			onClick()
			a.notifyUI()
		}
	})
}

// sidePanelComposerOpts configures sidePanelComposer.
type sidePanelComposerOpts struct {
	Key         string
	Text        *string
	Placeholder string
	Focus       *bool  // set to focus the field once
	Busy        bool   // disables the send button (e.g. while streaming)
	SendLabel   string // e.g. "Senden" / "Generieren"
	SendIcon    *ui.SVG
	SendTip     string
	Hint        string // muted text left of the send button (e.g. "⌘↩ to send")
	Above       func() // context chips above the field (may be nil)
	OnSubmit    func(viaShortcut bool)
}

// sidePanelComposer is the prominent input at the bottom of a side panel: an accent-tinted
// strip with a tall, accent-bordered text field and the primary send button below it.
func (a *App) sidePanelComposer(o sidePanelComposerOpts) {
	ui.Column().Key(o.Key).Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.Background(withAlpha(s.Palette.Accent, 0.06)), s.BorderColor(withAlpha(s.Palette.
		Accent, 0.35)), s.BorderWidth(1, 0, 0, 0)).Children(func() {
		if o.Above != nil {
			o.Above()
		}
		ta := a.textArea(o.Text).Placeholder(o.Placeholder).
			Lines(3, 10)
		ta.Key(o.Key + "-in").Style(s.Width(s.Fill), s.MinHeight(0), s.CaretWidth(2), s.Padding(9, 11), s.Radius(10), s.Background(s.Palette.
			Background), s.BorderWidth(1.5), s.BorderColor(withAlpha(s.Palette.
			Accent, 0.55)))
		if o.Focus != nil && *o.Focus {
			ta.AutoFocus()
			*o.Focus = false
		}
		ta.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
			if !o.Busy && o.OnSubmit != nil {
				o.OnSubmit(true)
				a.notifyUI()
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(o.Hint).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			btn := iconLabelBtn(o.Key+"-send", o.SendIcon, o.SendLabel, true, o.SendTip)
			if o.Busy {
				btn.Disabled(true)
			}
			btn.OnClick(func() {
				if !o.Busy && o.OnSubmit != nil {
					o.OnSubmit(false)
					a.notifyUI()
				}
			})
		})
	})
}
