package nativeui

import (
	"context"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// navRailWidth is the width of the narrow icon rail on the far left of the desktop window.
const navRailWidth = 56

// renderNavRail is the desktop's narrow icon rail: Compose on top, the workspaces (Mail,
// Calendar, Contacts, Activity) below it, and the sidebar toggle and the ☰ menu at the bottom.
// It replaces the workspace tabs, the version label and the Compose button that used to crowd
// the top bar. Phones keep their own navigation (phone.go).
func (a *App) renderNavRail() {
	isMail := isMailNav(a.navID)
	ui.Column().Key("nav-rail").Style(s.Width(navRailWidth), s.Height(s.Fill), s.NoShrink(true), s.Padding(10, 0), s.Gap(4), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
		compose := ui.ButtonBase().Key("rail-compose").Style(
			s.Width(38), s.Height(38), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.Margin(0, 0, 8, 0),
			s.Background(s.Palette.Accent), s.Hover(s.Background(s.Palette.AccentHover)),
		).Label(a.tr("Neue E-Mail", "New Email")).Tooltip(a.tr("Neue E-Mail (c / ⌘N)", "New email (c / ⌘N)"))
		compose.Children(func() {
			ui.Icon(iconCompose).Style(s.Width(18), s.Height(18), s.TextColor(s.Palette.AccentText))
		})
		compose.OnClick(func() {
			a.OpenComposeNew()
			a.notifyUI()
		})

		mailBadge := 0
		if !isMail {
			mailBadge = a.focusCount()
		}
		a.navRailItem("rail-mail", iconMail, a.tr("Mail", "Mail"), mailBadge, isMail, func() {
			target := a.lastMailNavID
			if target == "" || !isMailNav(target) {
				target = "focus"
			}
			a.setNav(target)
			a.LoadMessages(context.Background())
		})
		a.navRailItem("rail-cal", iconCal, a.tr("Kalender", "Calendar"), len(a.todayEvents()), a.navID == "calendar", func() {
			a.setNav("calendar")
		})
		if a.isDirectMode() {
			a.navRailItem("rail-contacts", iconUsers, a.tr("Kontakte", "Contacts"), 0, a.navID == "contacts", func() {
				a.setNav("contacts")
				a.LoadContacts(context.Background())
			})
			a.navRailItem("rail-activity", iconActivity, a.tr("Aktivität", "Activity"), 0, a.navID == "activity", func() {
				a.setNav("activity")
				a.LoadActivity(context.Background(), false)
			})
		}

		ui.Spacer()

		if isMail || a.navID == "calendar" {
			sbTip := a.tr("Seitenleiste ein/aus", "Toggle sidebar")
			sb := a.railButton("rail-sidebar", sbTip, false)
			sb.Children(func() {
				ui.Icon(iconPanelLeft).Style(s.Width(18), s.Height(18))
			})
			sb.OnClick(func() {
				a.hideSidebar = !a.hideSidebar
				a.persistLayoutPrefs()
				a.notifyUI()
			})
		}
		a.renderAppMenuButton()
	})
}

// railButton is the rail's plain 40×40 icon button: no border, a soft hover, and an accent
// tint while active.
func (a *App) railButton(key, label string, active bool) ui.Element {
	attrs := []s.Attr{s.Width(40), s.Height(40), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text))}
	if active {
		attrs = append(attrs, s.Background(withAlpha(s.Palette.Accent, 0.16)), s.TextColor(s.Palette.Accent))
	}
	return ui.ButtonBase().Key(key).Style(attrs...).Label(label).Tooltip(label)
}

// navRailItem is one workspace entry of the rail, with an accent bar on its left edge while
// active and a small count badge in its corner.
func (a *App) navRailItem(key string, icon *ui.SVG, label string, badge int, active bool, onClick func()) {
	b := a.railButton(key, label, active)
	b.Children(func() {
		if active {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(10), s.Bottom(10), s.Width(2), s.Radius(1), s.Background(s.Palette.Accent))
		}
		ui.Icon(icon).Style(s.Width(19), s.Height(19))
		if badge > 0 {
			txt := fmt.Sprintf("%d", badge)
			if badge > 99 {
				txt = "99+"
			}
			ui.Text(txt).Style(s.Position(s.Absolute), s.Top(2), s.Right(1), s.MinWidth(15), s.Padding(0, 4), s.Radius(999),
				s.FontSize(9.5), s.FontWeight(s.Bold), s.TextAlign(s.Center), s.SingleLine(true),
				s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))
		}
	})
	b.OnClick(func() {
		if !active && onClick != nil {
			onClick()
		}
		a.notifyUI()
	})
}
