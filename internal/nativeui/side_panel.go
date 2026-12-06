package nativeui

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// The right-hand side panels (AI Assistant, the AI writing assistant while composing, the web
// preview) share one look: a header with an icon tile, title and a muted subtitle; calm content
// sections with small uppercase labels; and, where the panel takes input, a prominent composer
// pinned to the bottom, so the input field is not overlooked below the content.

// sidePanelHeader draws a side panel's header. sub renders under the title (may be nil),
// actions sit before the close button (may be nil); onClose nil hides the close button.
func (a *App) sidePanelHeader(c *ui.Context, key string, icon *ui.SVG, title string, sub, actions func(), closeTip string, onClose func()) {
	t := c.Theme()
	ui.Row(c.Key(key)).FillWidth().Padding(10, 12).Gap(10).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		ui.Column(c).Width(28).Height(28).Radius(8).Background(withAlpha(t.Accent, 0.16)).
			AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
			ui.Icon(c, icon).Size(15, 15).TextColor(t.Accent)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).AlignItems(ui.Start).Children(func() {
			ui.Text(c, title).FontSize(13.5).Bold().SingleLine()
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
			if iconBtn(c.Key(key+"-x"), iconX, closeTip, t.TextMuted, false).Clicked() {
				onClose()
			}
		}
	})
}

// modalHeader renders a consistent dialog header with an accent-tinted icon tile, bold title,
// optional muted subtitle, optional trailing widgets (e.g. badges/refresh), and a vector close button.
func (a *App) modalHeader(c *ui.Context, closeKey string, icon *ui.SVG, title, subtitle string, trailing func(), onClose func()) {
	t := c.Theme()
	ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		if icon != nil {
			ui.Column(c).Size(28, 28).Radius(8).Background(withAlpha(t.Accent, 0.14)).
				AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
				ui.Icon(c, icon).Size(15, 15).TextColor(t.Accent)
			})
		}
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(15.5).Bold().SingleLine()
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(11.5).TextColor(t.TextMuted).SingleLine()
			}
		})
		if trailing != nil {
			trailing()
		}
		if onClose != nil {
			closeBtn := iconBtn(c.Key(closeKey), iconX, a.tr("Schließen", "Close"), t.TextMuted, false)
			if a.isPhone() {
				closeBtn.MinHeight(40).Padding(8, 10)
			}
			if closeBtn.Clicked() {
				onClose()
			}
		}
	})
}

// sidePanelPill is a small clickable chip under a panel title (e.g. the active AI model); it
// shows a chevron and reports a click.
func sidePanelPill(c *ui.Context, key, label, tooltip string, open bool) bool {
	t := c.Theme()
	b := ui.Button(c.Key(key), "").Padding(2, 8).Gap(4).AlignItems(ui.Center).Radius(999).
		Background(withAlpha(t.Accent, 0.10)).Border(1, withAlpha(t.Accent, 0.30)).Label(label)
	if tooltip != "" {
		b.Tooltip(tooltip)
	}
	if open {
		b.Background(withAlpha(t.Accent, 0.20)).Border(1, withAlpha(t.Accent, 0.6))
	}
	b.Children(func() {
		ui.Icon(c, iconCpu).Size(11, 11).TextColor(t.Accent)
		ui.Text(c, label).FontSize(11).TextColor(t.TextMuted).SingleLine()
		chev := iconChevronDn
		if open {
			chev = iconChevronUp
		}
		ui.Icon(c, chev).Size(10, 10).TextColor(t.TextMuted)
	})
	return b.Clicked()
}

// sidePanelSectionLabel is the small uppercase caption above a group in a side panel.
func sidePanelSectionLabel(c *ui.Context, text string) {
	ui.Text(c, strings.ToUpper(text)).FontSize(10.5).Bold().TextColor(c.Theme().TextMuted).SingleLine()
}

// sidePanelSuggestion is a full-width, left-aligned action row with an icon, a label and an
// optional muted hint (used for quick prompts / quick actions).
func sidePanelSuggestion(c *ui.Context, key string, icon *ui.SVG, label, hint string, disabled bool) bool {
	t := c.Theme()
	b := ui.Button(c.Key(key), "").FillWidth().Padding(7, 10).Gap(10).AlignItems(ui.Center).
		Justify(ui.Start).Radius(8).Background(t.Background).Border(1, t.Border).Label(label)
	if hint != "" {
		b.Tooltip(hint)
	}
	if disabled {
		b.Disabled(true)
	}
	b.Children(func() {
		ui.Icon(c, icon).Size(14, 14).TextColor(t.Accent).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, label).FontSize(12.5).SingleLine()
			if hint != "" {
				ui.Text(c, hint).FontSize(11).TextColor(t.TextMuted).SingleLine()
			}
		})
	})
	return b.Clicked() && !disabled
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
}

// sidePanelComposerResult reports how the composer was submitted.
type sidePanelComposerResult struct {
	Shortcut bool // ⌘↩ in the field
	Clicked  bool // the send button
}

func (r sidePanelComposerResult) Submitted() bool { return r.Shortcut || r.Clicked }

// sidePanelComposer is the prominent input at the bottom of a side panel: an accent-tinted
// strip with a tall, accent-bordered text field and the primary send button below it.
func sidePanelComposer(c *ui.Context, o sidePanelComposerOpts) sidePanelComposerResult {
	t := c.Theme()
	var res sidePanelComposerResult
	ui.Column(c.Key(o.Key)).FillWidth().Padding(10, 12).Gap(8).Background(withAlpha(t.Accent, 0.06)).
		BorderWidth(1, 0, 0, 0).BorderColor(withAlpha(t.Accent, 0.35)).Children(func() {
		if o.Above != nil {
			o.Above()
		}
		ta := ui.TextArea(c.Key(o.Key+"-in"), o.Text).Placeholder(o.Placeholder).FillWidth().
			MinHeight(0).Lines(3, 10).CaretWidth(2).Padding(9, 11).Radius(10).
			Background(t.Background).Border(1.5, withAlpha(t.Accent, 0.55))
		if o.Focus != nil && *o.Focus {
			ta.Focus()
			*o.Focus = false
		}
		res.Shortcut = ta.Shortcut(ui.Cmd, ui.KeyEnter)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, o.Hint).FontSize(11).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
			btn := iconLabelBtn(c.Key(o.Key+"-send"), o.SendIcon, o.SendLabel, true, o.SendTip)
			if o.Busy {
				btn.Disabled(true)
			}
			res.Clicked = btn.Clicked() && !o.Busy
		})
	})
	return res
}
