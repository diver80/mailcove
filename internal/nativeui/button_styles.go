package nativeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Borderless button styles of the main window. Toolbars use ghost buttons (ghostIconBtn: no
// background until hovered); inline actions in the reading pane and the side panels use soft
// buttons: a faint fill, no border. Borders stay for inputs and cards.

// softBtn is a borderless button with a faint fill, an optional icon and a label.
func softBtn(key string, icon *ui.SVG, label, tip string) ui.Element {
	b := ui.ButtonBase().Key(key).Style(softBtnStyle()...).Label(label)
	if tip != "" {
		b.Tooltip(tip)
	}
	b.Children(func() {
		if icon != nil {
			ui.Icon(icon).Style(s.Width(14), s.Height(14), s.NoShrink(true))
		}
		ui.Text(label).Style(s.FontSize(12.5), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
	})
	return b
}

// softIconBtn is the icon-only soft button (e.g. an attachment's download).
func softIconBtn(key string, icon *ui.SVG, tip string) ui.Element {
	b := ui.ButtonBase().Key(key).Style(append(softBtnStyle(), s.Padding(5, 7))...).Label(tip).Tooltip(tip)
	if phoneTouchTargets() {
		b.Style(s.MinWidth(44), s.Justify(s.Center))
	}
	b.Children(func() {
		ui.Icon(icon).Style(s.Width(14), s.Height(14))
	})
	return b
}

func softBtnStyle() []s.Attr {
	attrs := []s.Attr{
		s.Padding(5, 10), s.Gap(6), s.Radius(7), s.Align(s.Center), s.MinWidth(0),
		s.Background(withAlpha(s.Palette.TextMuted, 0.10)), s.TextColor(s.Palette.Text),
		s.Hover(s.Background(withAlpha(s.Palette.TextMuted, 0.18))),
		s.Disabled(s.Opacity(0.45)),
	}
	return append(attrs, phoneTapHeight()...)
}

// phoneTapHeight makes a button as high as a fingertip needs on phones (nothing on desktops).
func phoneTapHeight() []s.Attr {
	if !phoneTouchTargets() {
		return nil
	}
	return []s.Attr{s.MinHeight(44)}
}
