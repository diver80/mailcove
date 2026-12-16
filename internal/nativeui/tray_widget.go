package nativeui

import (
	"context"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// RenderStatusWidget builds the native menu bar / tray flyout status widget.
func (a *App) RenderStatusWidget() {
	c := ui.Current()
	type widgetRenderKey struct {
		rev      uint64
		vibrancy bool
	}
	ui.DynamicOn(func() widgetRenderKey {
		return widgetRenderKey{
			rev:      a.revSignal().Get(),
			vibrancy: c.Vibrancy().Get(),
		}
	}, func(k widgetRenderKey) {
		a.syncSignals()
		if a.uiTheme != nil && a.uiTheme.theme != nil {
			c.SetTheme(a.uiTheme.theme)
		}

		rootAttrs := []s.Attr{s.Padding(14), s.Gap(10)}
		if k.vibrancy {
			rootAttrs = append(rootAttrs, s.Background(s.Transparent))
		} else {
			rootAttrs = append(rootAttrs, s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(12))
		}
		c.Root().Style(rootAttrs...)

		openMainAt := func(nav string) {
			a.setNav(nav)
			if a.onHideFly != nil {
				a.onHideFly()
			}
			if a.onShowMain != nil {
				a.onShowMain()
			}
			if nav != "calendar" {
				a.LoadMessages(context.Background())
			}
			a.notifyUI()
		}

		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(10)).Children(func() {
			// Header row: Brand + live status + quick controls
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				var dotClr s.Color
				var statusTxt string
				switch {
				case a.engineReady:
					dotClr = s.Palette.Success
					statusTxt = a.tr("Verbunden", "Connected")
				default:
					dotClr = s.Palette.Danger
					statusTxt = a.tr("Nicht verbunden", "Offline")
				}
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text("MailCove").Style(s.FontSize(14), s.FontWeight(s.Bold), s.SingleLine(true))
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						statusDot(dotClr, 7)
						ui.Text(statusTxt).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					})
				})
				if a.readOnly {
					pillBadge(a.tr("Nur lesen", "Read-Only"), withAlpha(s.Palette.Warning, 0.2), s.Palette.Warning)
				}
				// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
				iconBtn("", iconRefresh, a.tr("Aktualisieren", "Refresh"), s.Color{}, false).OnClick(func() {
					a.RefreshAll(context.Background())
				})
				// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
				iconLabelBtn("", iconExternal, a.tr("Öffnen", "Open"), true, a.tr("MailCove öffnen", "Open MailCove")).OnClick(func() {
					openMainAt(a.navID)
				})
			})

			// 4 interactive KPI cards
			today := a.todayEvents()
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				a.renderStatusKPI("kpi-unread", a.tr("Ungelesen", "Unread"), fmt.Sprintf("%d", a.unreadCount()), s.Palette.Accent, func() {
					openMainAt("focus")
				})
				a.renderStatusKPI("kpi-action", "Action", fmt.Sprintf("%d", a.barSummary.ActionCount), s.Palette.Warning, func() {
					openMainAt("action")
				})
				a.renderStatusKPI("kpi-wait", a.tr("Warten", "Waiting"), fmt.Sprintf("%d", a.barSummary.WaitingCount), s.Palette.TextMuted, func() {
					openMainAt("action")
				})
				a.renderStatusKPI("kpi-cal", a.tr("Heute", "Today"), fmt.Sprintf("%d", len(today)), s.Palette.Success, func() {
					openMainAt("calendar")
				})
			})

			// Scrollable middle: Today's Events + Top Focus Mails + Recent Notifications
			ui.ScrollView().Key("tw-scroll").TrackScroll(ensureScroll(&a.widgets.flyoutScroll)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
					// Today's Agenda
					ui.Column().Style(s.Width(s.Fill), s.Padding(10), s.Radius(8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(6)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
							ui.Text(a.tr("Heute im Kalender", "Today's Calendar")).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Grow(1))
							ui.Button(a.tr("Kalender →", "Calendar →")).Key("tw-cal-all").OnClick(func() {
								openMainAt("calendar")
							})
						})
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if len(today) == 0 {
							ui.Text(a.tr("Keine anstehenden Termine heute.", "No upcoming events today.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
						} else {
							maxEv := min(len(today), 4)
							for i := 0; i < maxEv; i++ {
								ev := today[i]
								ui.Row().Key("twev-"+ev.ID).Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
									ui.Text(formatEventRangeLang(ev.AllDay, ev.Start, "", a.uiLang())).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.NoShrink(true))
									ui.Text(ev.Title).Style(s.FontSize(12), s.SingleLine(true), s.Grow(1))
								})
							}
						}
					})

					// Top Unread / Focus Mails
					ui.Column().Style(s.Width(s.Fill), s.Padding(10), s.Radius(8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(6)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
							ui.Text(a.tr("Aktuelle Fokus-Mails", "Recent Focus Mail")).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Grow(1))
							ui.Button(a.tr("Alle →", "All →")).Key("tw-mail-all").OnClick(func() {
								openMainAt("focus")
							})
						})
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if len(a.messages) == 0 {
							msg := a.tr("Keine ungelesenen Mails geladen.", "No unread emails loaded.")
							if !a.engineReady {
								msg = a.tr("Mail-Engine verbindet sich…", "Mail engine connecting…")
							}
							ui.Text(msg).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
						} else {
							maxMail := min(len(a.messages), 4)
							for i := 0; i < maxMail; i++ {
								m := a.messages[i]
								row := ui.Row().Key("twm-"+m.ID).Style(s.Width(s.Fill), s.Padding(5, 7), s.Radius(6), s.Background(s.Palette.Background), s.Gap(6), s.Align(s.Center)).Children(func() {
									if m.Unread {
										statusDot(s.Palette.Accent, 6)
									}
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
										ui.Text(shortSender(m.From)).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.SingleLine(true))
										ui.Text(m.Subject).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
									})
									ui.Text(formatRelTimeLang(m.Date, a.uiLang())).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
								})
								row.OnClick(func() {
									if a.onHideFly != nil {
										a.onHideFly()
									}
									if a.onShowMain != nil {
										a.onShowMain()
									}
									a.SelectMessage(context.Background(), m.ID)
								})
							}
						}
					})

					// Recent Alerts + Notification toggle
					ui.Column().Style(s.Width(s.Fill), s.Padding(10), s.Radius(8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(6)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
							ui.Icon(iconBell).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted))
							ui.Text(a.tr("Desktop-Meldungen", "Desktop Alerts")).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Grow(1))
							a.switchToggle(&a.notifyEnabled, "", func(bool) { a.persistLayoutPrefs() }).Key("tw-notify")
						})
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if len(a.recentAlerts) == 0 {
							ui.Text(a.tr("Noch keine neuen Benachrichtigungen.", "No recent notifications yet.")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
						} else {
							maxAlerts := min(len(a.recentAlerts), 3)
							for i := 0; i < maxAlerts; i++ {
								al := a.recentAlerts[i]
								row := ui.Row().Key("twal-"+al.ID).Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
									pillBadge(al.Subtitle, withAlpha(s.Palette.Accent, 0.16), s.Palette.Accent)
									ui.Text(al.Title+": "+al.Body).Style(s.FontSize(11.5), s.SingleLine(true), s.Grow(1))
								})
								row.OnClick(func() {
									if a.onHideFly != nil {
										a.onHideFly()
									}
									a.HandleNotificationClick(al.ID)
								})
							}
						}
					})
				})
			})

			// Footer Quick Actions
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
				iconLabelBtn("", iconSparkles, a.tr("Tages-Briefing (KI)", "Daily Briefing (AI)"), true, a.tr("Tages-Briefing starten", "Start daily briefing")).Style(s.Grow(1), s.Justify(s.Center)).OnClick(func() {
					if a.onHideFly != nil {
						a.onHideFly()
					}
					a.OpenDayBriefing(context.Background())
				})
				if !a.readOnly {
					// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
					iconBtn("", iconCompose, a.tr("Neue E-Mail verfassen", "Compose new email"), s.Color{}, false).OnClick(func() {
						if a.onHideFly != nil {
							a.onHideFly()
						}
						if a.onShowMain != nil {
							a.onShowMain()
						}
						a.OpenComposeNew()
					})
				}
			})
		})
	})
}

func (a *App) renderStatusKPI(key, label, value string, accent s.Color, onClick func()) {
	card := ui.Column().Key(key).Style(s.Grow(1), s.MinWidth(0), s.Padding(8, 10), s.Radius(8), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(2)).Children(func() {
		ui.Text(value).Style(s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(accent), s.SingleLine(true))
		ui.Text(label).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
	})
	if onClick != nil {
		card.OnClick(onClick)
	}
}
