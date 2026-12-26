package nativeui

import (
	"context"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// navRailWidth is the width of the narrow icon rail on the far left of the desktop window.
const navRailWidth = 60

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
		).Label(a.tr("Neue E-Mail", "New Email")).Tooltip(a.withKey(a.tr("Neue E-Mail", "New email"), "app.compose"))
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
		a.navRailItem("rail-mail", iconMail, a.tr("Mail", "Mail"), a.tr("Mail", "Mail"), mailBadge, isMail, func() {
			target := a.lastMailNavID
			if target == "" || !isMailNav(target) {
				target = "focus"
			}
			a.setNav(target)
			a.LoadMessages(context.Background())
		})
		if isMail && a.sidebarHidden() {
			// With the folder sidebar folded away, group the smart boxes visually into one pill.
			ui.Column().Key("rail-smart-group").Style(
				s.Padding(3, 2), s.Gap(2), s.Radius(10), s.Align(s.Center),
				s.Background(withAlpha(s.Palette.Text, 0.04)),
			).Children(func() {
				for _, box := range []struct {
					id    string
					icon  *ui.SVG
					short string
					label string
					count int
				}{
					{"focus", iconFocus, a.tr("Fokus", "Focus"), a.tr("Fokus", "Focus"), a.focusCount()},
					// Everything recent, unfiltered: where a mail Focus let slip through turns up.
					{"recent", iconMails, a.tr("Neu", "Recent"), a.tr("Aktuelle Mails", "Recent Mail"), 0},
					{"action", iconBolt, "Action", a.tr("Action / Warten", "Action / Waiting"), a.actionWaitingCount()},
					{"snoozed", iconClock, a.tr("Später", "Snooze"), a.tr("Zurückgestellt", "Snoozed"), a.snoozedCount},
				} {
					a.navRailItem("rail-box-"+box.id, box.icon, box.short, box.label, box.count, a.navID == box.id && !a.searchActive(), func() {
						a.openNavEntry(box.id)
					})
					if box.id == "focus" {
						a.renderNavRailTriageGroup()
					}
				}
			})
		}
		a.navRailItem("rail-cal", iconCal, a.tr("Kalender", "Calendar"), a.tr("Kalender", "Calendar"), len(a.todayEvents()), a.navID == "calendar", func() {
			a.setNav("calendar")
		})
		if a.isDirectMode() {
			a.navRailItem("rail-contacts", iconUsers, a.tr("Kontakte", "Contacts"), a.tr("Kontakte", "Contacts"), 0, a.navID == "contacts", func() {
				a.setNav("contacts")
				a.LoadContacts(context.Background())
			})
			a.navRailItem("rail-activity", iconActivity, a.tr("Aktivität", "Activity"), a.tr("Aktivität", "Activity"), 0, a.navID == "activity", func() {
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
				a.toggleSidebar()
				a.notifyUI()
			})
		}
		a.renderAppMenuButton()
	})
}

// railButton is the rail's plain 48×44 icon button: no border, a soft hover, and an accent
// tint while active.
func (a *App) railButton(key, label string, active bool) ui.Element {
	attrs := []s.Attr{s.Width(48), s.Height(42), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text))}
	if active {
		attrs = append(attrs, s.Background(withAlpha(s.Palette.Accent, 0.16)), s.TextColor(s.Palette.Accent))
	}
	return ui.ButtonBase().Key(key).Style(attrs...).Label(label).Tooltip(label)
}

func renderRailIconLabel(icon *ui.SVG, short string) {
	ui.Column().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(2), s.Width(s.Fill)).Children(func() {
		ui.Icon(icon).Style(s.Width(17), s.Height(17))
		if short != "" {
			ui.Text(short).Style(s.FontSize(9), s.SingleLine(true), s.TextAlign(s.Center), s.Width(s.Fill), s.Padding(0, 1))
		}
	})
}

// navRailItem is one workspace entry of the rail, with an accent bar on its left edge while
// active, a compact caption underneath, and a small count badge in its corner.
func (a *App) navRailItem(key string, icon *ui.SVG, short, label string, badge int, active bool, onClick func()) {
	b := a.railButton(key, label, active)
	b.Children(func() {
		if active {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(9), s.Bottom(9), s.Width(2), s.Radius(1), s.Background(s.Palette.Accent))
		}
		renderRailIconLabel(icon, short)
		renderRailBadge(badge)
	})
	b.OnClick(func() {
		if !active && onClick != nil {
			onClick()
		}
		a.notifyUI()
	})
}

func renderRailBadge(badge int) {
	if badge <= 0 {
		return
	}
	txt := fmt.Sprintf("%d", badge)
	if badge > 99 {
		txt = "99+"
	}
	ui.Text(txt).Style(s.Position(s.Absolute), s.Top(2), s.Right(1), s.MinWidth(15), s.Padding(0, 4), s.Radius(999),
		s.FontSize(9.5), s.FontWeight(s.Bold), s.TextAlign(s.Center), s.SingleLine(true),
		s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))
}

// renderNavRailTriageGroup collapses all virtual AI triage folders into a single ✦ menu button in
// the narrow rail (with total count badge), avoiding unlabeled duplicate icons like clock/bolt.
func (a *App) renderNavRailTriageGroup() {
	if !a.cfg.Features.Triage {
		return
	}
	counts := a.triageViewCounts()
	activeAct, inTriage := triageNavAction(a.navID)
	active := inTriage && !a.searchActive()
	total := 0
	var actions []string
	for _, act := range suggestionOrder {
		n := counts[act]
		total += n
		if n > 0 || (inTriage && activeAct == act) {
			actions = append(actions, act)
		}
	}
	if len(actions) == 0 {
		return
	}
	tip := a.tr("KI-Triage", "AI triage")
	if active {
		tip = a.triageViewTitle(activeAct)
	}
	btn := a.railButton("rail-box-triage", tip, active)
	btn.Children(func() {
		if active {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(9), s.Bottom(9), s.Width(2), s.Radius(1), s.Background(s.Palette.Accent))
		}
		renderRailIconLabel(iconSparkles, a.tr("KI", "AI"))
		renderRailBadge(total)
	})
	btn.PopoverMenuButton(func(m *ui.Menu) {
		for _, act := range actions {
			target := triageNavPrefix + act
			label := a.suggestionLabel(act)
			if n := counts[act]; n > 0 {
				label = fmt.Sprintf("%s (%d)", label, n)
			}
			m.Item(label).Radio(active && activeAct == act).OnClick(func() {
				a.openNavEntry(target)
				a.notifyUI()
			})
		}
		m.Separator()
		m.Item(a.tr("Übersicht & Verlauf…", "Overview & history…")).OnClick(func() {
			a.OpenTriageReview(context.Background())
			a.notifyUI()
		})
	})
}

// sidebarAutoCollapseWidth is the window width below which the open AI panel folds the mail
// sidebar away, so the reading pane keeps room (rail + sidebar + list + mail + panel).
const sidebarAutoCollapseWidth = 1680

// sidebarAutoCollapses reports whether the AI panel takes the mail sidebar's room right now.
func (a *App) sidebarAutoCollapses() bool {
	return a.showCopilot && isMailNav(a.navID) && !a.isPhone() && a.winW > 0 && a.winW < sidebarAutoCollapseWidth
}

// sidebarHidden reports whether the mail sidebar is folded away: by the user, or by the open
// AI panel in a narrow window unless the user brought it back this session.
func (a *App) sidebarHidden() bool {
	return a.hideSidebar || (a.sidebarAutoCollapses() && !a.sidebarPeek)
}

// toggleSidebar shows or hides the mail sidebar. While the AI panel folds it away it only
// overrides that for the session; otherwise it flips (and saves) the user's choice.
func (a *App) toggleSidebar() {
	auto := a.sidebarAutoCollapses()
	if a.sidebarHidden() {
		if a.hideSidebar {
			a.hideSidebar = false
			a.persistLayoutPrefs()
		}
		a.sidebarPeek = auto
		return
	}
	if auto {
		a.sidebarPeek = false
		return
	}
	a.hideSidebar = true
	a.persistLayoutPrefs()
}
