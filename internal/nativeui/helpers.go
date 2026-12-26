package nativeui

import (
	"context"
	"fmt"
	"net/mail"
	"net/url"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/diver80/mailcove/internal/theme"
)

type uiThemeState struct {
	theme *ui.Theme
}

func newUIThemeState(pal theme.Palette) *uiThemeState {
	return &uiThemeState{theme: PaletteToUITheme(pal)}
}

func (s *uiThemeState) setPalette(pal theme.Palette) {
	s.theme = PaletteToUITheme(pal)
}

type listStateHolder struct {
	selected    int
	selectedKey *ui.Signal[string]
	scroll      *ui.ScrollState
	scrollTo    func(int)
	anchor      listScrollAnchor
}

type uiWidgetsState struct {
	chatScroll           *ui.ScrollState
	inspectorScroll      *ui.ScrollState
	calScroll            *ui.ScrollState
	calWeekScroll        *ui.ScrollState
	calDayScroll         *ui.ScrollState
	calSidebarScroll     *ui.ScrollState
	flyoutScroll         *ui.ScrollState
	helpScroll           *ui.ScrollState
	quickRuleScroll      *ui.ScrollState
	directScroll         *ui.ScrollState
	contactsListScroll   *ui.ScrollState
	contactsListAnchor   listScrollAnchor
	contactsDetailScroll *ui.ScrollState
	activityScroll       *ui.ScrollState
	phoneListScroll      *ui.ScrollState
	phoneListAnchor      listScrollAnchor
	phoneBoxesScroll     *ui.ScrollState
	settingsScroll       *ui.ScrollState
	mdInspector          markdown.Options
	mdBody               markdown.Options
	mdSig                markdown.Options // signatures in the reading view: smaller, muted
	mdHist               markdown.Options // quoted reply history in the reading view: muted
	mdCompose            markdown.Options // the compose preview (compose_markdown_view.go)
	mdChat               map[string]*markdown.Options
}

func (a *App) chatMarkdownOpts(id string, streaming bool) *markdown.Options {
	if a.widgets.mdChat == nil {
		a.widgets.mdChat = make(map[string]*markdown.Options)
	}
	opts, ok := a.widgets.mdChat[id]
	if !ok {
		opts = &markdown.Options{
			WrapCode:       true,
			ShareSelection: false,
			LinkMenu:       a.buildMarkdownLinkMenu,
		}
		a.aiAnswerMarkdownOpts(opts)
		a.widgets.mdChat[id] = opts
	}
	opts.ShareSelection = a.isPhone()
	if streaming {
		if opts.Reveal == nil {
			opts.Reveal = &markdown.Reveal{Unit: markdown.ByWord}
		}
	} else {
		opts.Reveal = nil
	}
	return opts
}

// aiAnswerMarkdownOpts gives a markdown view of AI output the same link policy as mail bodies
// (safe web links through the app's opener, mailto: to compose, other schemes dropped) instead of
// mygo opening links on its own. Link text in an AI answer may come from a hostile mail, so a web
// link also names its real host when it opens.
func (a *App) aiAnswerMarkdownOpts(o *markdown.Options) *markdown.Options {
	if o.OnLink == nil {
		o.OnLink = a.aiAnswerLink
	}
	if o.LinkMenu == nil {
		o.LinkMenu = a.buildMarkdownLinkMenu
	}
	return o
}

// aiAnswerLink handles a click on a link in AI output (see aiAnswerMarkdownOpts).
func (a *App) aiAnswerLink(u string) bool {
	u = strings.TrimSpace(u)
	if n, ok := strings.CutPrefix(u, citationScheme); ok {
		a.emitUpdate(func() { a.openCitation(context.Background(), n) })
		return true
	}
	if isSafeWebURL(u) && a.openMailMisleads(u) == "" { // else a question comes first
		if pu, err := url.Parse(u); err == nil && pu.Hostname() != "" {
			host := pu.Hostname()
			a.emitUpdate(func() {
				a.toast(a.trf("Öffne %s im Browser", "Opening %s in the browser", host), "info")
			})
		}
	}
	return a.bodyMarkdownOpts().OnLink(u)
}

func pillBadge(text string, bg, fg style.Color) {
	ui.Row().Style(style.Padding(2, 8), style.Radius(999), style.Background(bg), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Text(text).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(fg), style.SingleLine(true))
	})
}

func statusDot(clr style.Color, size float32) {
	ui.Box().Style(style.Width(size), style.Height(size), style.Radius(size/2), style.Background(clr), style.NoShrink(true))
}

// pillTabs renders a consistent pill tab bar with high-contrast active highlight across
// Settings, Accounts, Security, and Calendar view switchers.
func (a *App) pillTabs(key string, selected *int, labels []string, fillWidth, wrap bool, onChange ...func(int)) {
	rowAttrs := []style.Attr{
		style.Padding(3), style.Gap(3), style.Radius(8),
		style.Background(style.Palette.Background),
		style.BorderWidth(1), style.BorderColor(style.Palette.Border),
		style.Align(style.Center),
	}
	if fillWidth {
		rowAttrs = append(rowAttrs, style.Width(style.Fill))
	} else {
		rowAttrs = append(rowAttrs, style.NoShrink(true))
	}
	if wrap {
		rowAttrs = append(rowAttrs, style.Wrap(true))
	}
	ui.Row().Key(key).Style(rowAttrs...).Children(func() {
		for i, lbl := range labels {
			idx := i
			active := *selected == idx
			fg := style.Palette.TextMuted
			btnAttrs := []style.Attr{style.Padding(4, 10), style.Radius(6), style.Align(style.Center), style.NoShrink(true)}
			btnAttrs = append(btnAttrs, phoneTapHeight()...)
			if active {
				btnAttrs = append(btnAttrs, style.Background(withAlpha(style.Palette.Accent, 0.18)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.45)))
				fg = style.Palette.Accent
			}
			b := ui.ButtonBase().Key(fmt.Sprintf("%s-%d", key, idx)).Style(btnAttrs...).Label(lbl)
			b.Children(func() {
				txtAttrs := []style.Attr{style.FontSize(12), style.TextColor(fg), style.SingleLine(true)}
				if active {
					txtAttrs = append(txtAttrs, style.FontWeight(style.Bold))
				}
				ui.Text(lbl).Style(txtAttrs...)
			})
			b.OnClick(func() {
				if *selected != idx {
					*selected = idx
					for _, fn := range onChange {
						if fn != nil {
							fn(idx)
						}
					}
					a.notifyUI()
				}
			})
		}
	})
}

// phoneLayoutShown is set while the app shows its phone layout (App.isPhone), for the shared
// controls that are drawn without the App: their touch targets grow to 44 points then.
var phoneLayoutShown atomic.Bool

func phoneTouchTargets() bool {
	return runtime.GOOS == "android" || phoneLayoutShown.Load()
}

func iconBtn(key string, svg *ui.SVG, tooltip string, fg style.Color, active bool) ui.Element {
	phone := phoneTouchTargets()
	btnAttrs := []style.Attr{style.Align(style.Center), style.Justify(style.Center)}
	if phone {
		btnAttrs = append(btnAttrs, style.MinWidth(44), style.MinHeight(44), style.Padding(10))
	} else {
		btnAttrs = append(btnAttrs, style.Padding(6, 7))
	}
	if active {
		btnAttrs = append(btnAttrs, style.Background(withAlpha(style.Palette.Accent, 0.16)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.45)))
		if !fg.IsSet() {
			fg = style.Palette.Accent
		}
	}
	b := ui.Button("").Style(btnAttrs...).Label(tooltip)
	if key != "" {
		b.Key(key)
	}
	if tooltip != "" {
		b.Tooltip(tooltip)
	}
	b.Children(func() {
		iconSz := float32(15)
		if phone {
			iconSz = 18
		}
		icAttrs := []style.Attr{style.Width(iconSz), style.Height(iconSz)}
		if fg.IsSet() {
			icAttrs = append(icAttrs, style.TextColor(fg))
		}
		ui.Icon(svg).Style(icAttrs...)
	})
	return b
}

// togglePillBtn renders a calm stateful toggle pill (e.g., AI panel open, Web Preview active)
// using a soft accent tint when active instead of competing with solid primary CTAs.
func togglePillBtn(key string, svg *ui.SVG, label string, active bool, tooltip string) ui.Element {
	fg := style.Palette.Text
	btnAttrs := append([]style.Attr{style.Padding(5, 10), style.Gap(6), style.Align(style.Center)}, phoneTapHeight()...)
	if active {
		btnAttrs = append(btnAttrs, style.Background(withAlpha(style.Palette.Accent, 0.16)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.50)))
		fg = style.Palette.Accent
	}
	b := ui.Button("").Style(btnAttrs...).Label(label)
	if key != "" {
		b.Key(key)
	}
	if tooltip != "" {
		b.Tooltip(tooltip)
	}
	b.Children(func() {
		if svg != nil {
			ui.Icon(svg).Style(style.Width(14), style.Height(14), style.TextColor(fg))
		}
		txtAttrs := []style.Attr{style.FontSize(12.5), style.TextColor(fg), style.SingleLine(true)}
		if active {
			txtAttrs = append(txtAttrs, style.FontWeight(style.Bold))
		}
		ui.Text(label).Style(txtAttrs...)
	})
	return b
}

// keycapHint renders a subtle [key] label hint matching the footer's keyboard legend.
func keycapHint(keys, label string) {
	if keys == "" {
		return // the action has no key
	}
	ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
		ui.Text(formatShortcuts(keys)).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(style.Bold), style.SingleLine(true), style.Padding(1, 5), style.Radius(4), style.Background(style.Palette.
			Surface), style.BorderWidth(1), style.BorderColor(style.Palette.
			Border), style.TextColor(style.Palette.
			TextMuted))
		ui.Text(label).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	})
}

// emptyStateView renders a calm centered empty state with a tinted icon tile, title,
// optional subtitle, and optional footer content (buttons or keyboard hints).
func emptyStateView(icon *ui.SVG, title, subtitle string, extra func()) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(28), style.Gap(10)).Children(func() {
		if icon != nil {
			ui.Column().Style(style.Width(48), style.Height(48), style.Radius(14), style.Background(withAlpha(style.Palette.Accent, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.
				Accent, 0.25)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Icon(icon).Style(style.Width(22), style.Height(22), style.TextColor(style.Palette.Accent))
			})
		}
		ui.Text(title).Style(style.FontSize(15.5), style.FontWeight(style.Bold))
		if subtitle != "" {
			ui.Column().Style(style.MaxWidth(360), style.Align(style.Center)).Children(func() {
				ui.Text(subtitle).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
			})
		}
		if extra != nil {
			extra()
		}
	})
}

func iconLabelBtn(key string, svg *ui.SVG, label string, primary bool, tooltip string) ui.Element {
	var b ui.Element
	if primary {
		b = ui.PrimaryButton("")
	} else {
		b = ui.Button("")
	}
	if key != "" {
		b.Key(key)
	}
	b.Style(tapStyle(style.Padding(5, 10))...).Style(style.Gap(6), style.Align(style.Center)).Label(label)
	if tooltip != "" {
		b.Tooltip(tooltip)
	}
	b.Children(func() {
		if svg != nil {
			ui.Icon(svg).Style(style.Width(14), style.Height(14))
		}
		ui.Text(label).Style(style.FontSize(12.5), style.SingleLine(true))
	})
	return b
}

func eventDayKey(raw string) string {
	t, err := parseEventTime(raw)
	if err != nil {
		if len(raw) >= 10 {
			return raw[:10]
		}
		return raw
	}
	return t.Local().Format("2006-01-02")
}

// formatEmailAddress formats a display name + email cleanly, quoting names that contain commas or RFC 5322 specials.
func formatEmailAddress(name, email string) string {
	email = strings.TrimSpace(email)
	name = strings.TrimSpace(name)
	if name == "" || strings.EqualFold(name, email) || strings.Contains(name, "<") {
		return email
	}
	if strings.ContainsAny(name, ",;\"<>\\()") {
		return (&mail.Address{Name: name, Address: email}).String()
	}
	return name + " <" + email + ">"
}

func splitEmailList(raw string) []string {
	trimmed := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(raw), ",;"))
	if trimmed == "" {
		return nil
	}
	if addrs, err := mail.ParseAddressList(trimmed); err == nil && len(addrs) > 0 {
		out := make([]string, 0, len(addrs))
		for _, a := range addrs {
			if a.Name == "" {
				out = append(out, a.Address)
			} else {
				out = append(out, a.String())
			}
		}
		return out
	}
	// Not RFC 5322 – typically a name with a comma and without quotes ("Müller, Hans <h@x.de>")
	// or ";" between addresses. A part without "@" belongs to the next one; each entry is then
	// written so the engine can parse it (quoted, encoded name).
	var out []string
	pending := ""
	for _, p := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' }) {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if pending != "" {
			p, pending = pending+", "+p, ""
		}
		if !strings.Contains(p, "@") {
			pending = p
			continue
		}
		out = append(out, normalizeRecipient(p))
	}
	if pending != "" {
		out = append(out, pending) // sending names it as no address
	}
	return out
}

// normalizeRecipient writes "Name <a@b>" with an unquoted name in RFC 5322 form.
func normalizeRecipient(s string) string {
	if a, err := mail.ParseAddress(s); err == nil {
		if a.Name == "" {
			return a.Address
		}
		return a.String()
	}
	if i := strings.LastIndex(s, "<"); i > 0 && strings.HasSuffix(s, ">") {
		name := strings.Trim(strings.TrimSpace(s[:i]), `"`)
		if addr, err := mail.ParseAddress(strings.TrimSpace(s[i+1 : len(s)-1])); err == nil {
			return (&mail.Address{Name: name, Address: addr.Address}).String()
		}
	}
	return s
}

func normalizeDateTimeInput(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if _, err := time.Parse(time.RFC3339, s); err == nil {
		return s
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04", s, time.Local); err == nil {
		return t.Format(time.RFC3339)
	}
	if t, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local); err == nil {
		return t.Format(time.RFC3339)
	}
	return s
}

func truncateText(s string, maxLen int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen || maxLen <= 1 {
		return string(r)
	}
	return string(r[:maxLen-1]) + "…"
}

// miniTag is a small rounded label for list rows (folder, triage column).
func miniTag(text string, fg, bg style.Color) {
	ui.Row().Style(style.Padding(1, 6), style.Radius(999), style.Background(bg), style.Align(style.Center), style.NoShrink(true), style.MaxWidth(130)).Children(func() {
		ui.Text(text).Style(style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(fg), style.SingleLine(true))
	})
}
