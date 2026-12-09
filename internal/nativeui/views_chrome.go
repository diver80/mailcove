package nativeui

import (
	"context"

	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/mailengine"
)

// Window chrome: the slim toolbar on top (menu, workspace switcher, search, primary actions) and
// the status bar at the bottom (connection, selection, account, sync time, keyboard legend).
// Settings that are not used daily (language, theme, alerts, panels) live in the ☰ menu.

func (a *App) renderToolbar() {
	ui.Row().Style(s.Width(s.Fill), s.Padding(8, 14), s.Gap(10), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			a.renderAppMenuButton()
			ui.Text("MailCove").Style(s.FontSize(14), s.FontWeight(s.Bold), s.SingleLine(true))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if v := a.versionTag(); v != "" {
				ui.Text(v).Style(s.FontSize(9.5), s.TextColor(withAlpha(s.Palette.TextMuted, 0.68)), s.Margin(2, 0, 0, 0), s.SingleLine(true))
			}
			ui.Box().Style(s.Width(1), s.Height(18), s.Background(s.Palette.Border), s.Margin(0, 4))
			a.renderWorkspaceSwitcher()
		})

		// Context-aware search & filter (Calendar search + multi-select calendars in Calendar view;
		// Mail search + account filter otherwise).
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(8), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			wideSearchHint := a.winW == 0 || a.winW >= 1340
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.navID == "calendar" {
				calPH := a.tr("Termine durchsuchen", "Search calendar")
				if wideSearchHint {
					calPH += "  ( / )"
				}
				sf := a.searchField(&a.calSearchQuery, func(v string) {
					curQ := strings.TrimSpace(v)
					if (curQ != "" && a.lastCalSearch == "") || (curQ == "" && a.lastCalSearch != "") {
						a.lastCalSearch = curQ
						a.RefreshAll(context.Background())
					}
				}).Placeholder(calPH)
				sf.Key("tb-cal-search").Style(s.Grow(1), s.MinWidth(100), s.MaxWidth(560))
				if a.focusSearch {
					sf.AutoFocus()
					a.focusSearch = false
				}
				sf.OnSubmit(func() {
					a.lastCalSearch = strings.TrimSpace(a.calSearchQuery)
					a.RefreshAll(context.Background())
				})
				if len(a.calendars) > 0 && a.hideSidebar {
					a.renderCalendarFilterButton()
				}
			} else {
				sf := a.searchField(&a.searchQuery, func(v string) {
					if strings.TrimSpace(v) == "" && a.lastSearchQuery != "" {
						a.clearSearch()
						a.LoadMessages(context.Background())
					}
				}).Placeholder(a.searchPlaceholder(wideSearchHint))
				sf.Key("tb-mail-search").Style(s.Grow(1), s.MinWidth(100), s.MaxWidth(560), s.CaretWidth(2))
				if a.focusSearch {
					sf.AutoFocus()
					a.focusSearch = false
				}
				sf.OnSubmit(func() {
					if !isMailNav(a.navID) && a.navID != "calendar" {
						a.setNav("recent")
					}
					a.lastSearchQuery = strings.TrimSpace(a.searchQuery)
					a.lastCheckedIndex = -1
					a.LoadMessages(context.Background())
					a.notifyUI()
				})
				if isMailNav(a.navID) && len(a.accountLabels) > 1 {
					accLabel := allAccountsLabelLang(a.uiLang())
					for lbl, id := range a.accountIDByLabel {
						if id == a.selectedAccount {
							accLabel = lbl
							break
						}
					}
					a.selectValue(accLabel, a.accountLabels, func(picked string) {
						a.selectedAccount = a.accountIDByLabel[picked]
						if a.selectedAccount != "" && strings.HasPrefix(a.navID, "folder:") {
							fid := strings.TrimPrefix(a.navID, "folder:")
							for _, f := range a.folders {
								if f.ID == fid && f.AccountID != "" && f.AccountID != a.selectedAccount {
									a.setNav("focus")
									break
								}
							}
						}
						a.lastCheckedIndex = -1
						a.RefreshAll(context.Background())
					}).Key("tb-acc").Style(s.Width(122))
				}
			}
		})

		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if a.winW == 0 || a.winW >= 960 {
				a.renderLiveMeetingPill()
			}
			if a.winW == 0 || a.winW >= 900 {
				cmdTip := a.tr("Befehlspalette öffnen (⌘K)", "Open Command Palette (⌘K)")
				cmdBtn := ui.ButtonBase().Key("tb-cmdk").Style(s.Padding(4, 8), s.Radius(7), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.
					Border), s.Align(s.Center), s.Hover(s.Background(s.Palette.SurfaceHover))).Label(cmdTip).Tooltip(cmdTip)
				cmdBtn.Children(func() {
					ui.Text(formatShortcuts("⌘K")).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
				cmdBtn.OnClick(func() {
					a.OpenCommandPalette()
				})
			}
			iconBtn("tb-refresh", iconRefresh, a.tr("Aktualisieren (⌘R)", "Refresh (⌘R)"), s.Color{}, false).OnClick(func() {
				if a.isDirectMode() {
					if a.navID == "calendar" {
						a.syncDirectCalendarsNow(context.Background())
					} else {
						a.syncDirectAccountNow(context.Background(), a.selectedAccount)
					}
				} else {
					a.RefreshAll(context.Background())
				}
				a.notifyUI()
			})
			if a.isDirectMode() {
				if len(a.outboxItems) > 0 {
					obLbl, onlyLater := a.outboxLabel()
					obClr := s.Palette.Warning
					if onlyLater {
						obClr = s.Palette.Accent // mails sent later are planned, not a problem
					}
					ui.Button(obLbl).Key("tb-outbox").Style(s.TextColor(obClr)).Tooltip(a.tr("Wartende und geplante E-Mails im Postausgang anzeigen & senden", "View & send queued and scheduled Outbox emails")).OnClick(func() {
						a.outboxOpen = true
						a.LoadOutbox(context.Background())
						a.notifyUI()
					})
				}
			}
			if a.hideSidebar && isMailNav(a.navID) {
				iconLabelBtn("tb-compose", iconCompose, a.tr("Verfassen", "Compose"), false, a.tr("Neue E-Mail (c / ⌘N)", "New email (c / ⌘N)")).OnClick(func() {
					a.OpenComposeNew()
					a.notifyUI()
				})
			}
			togglePillBtn("tb-copilot", iconSparkles, a.tr("KI", "AI"), a.showCopilot, a.tr("KI-Assistent ein/aus (⌘J)", "Toggle AI Assistant (⌘J)")).OnClick(func() {
				a.showCopilot = !a.showCopilot
				a.persistLayoutPrefs()
				a.notifyUI()
			})
		})
	})
}

// isMailNav reports whether nav is a mail view (a box or folder), not one of the other
// workspaces.
func isMailNav(nav string) bool {
	return nav != "calendar" && nav != "contacts" && nav != "activity"
}

// renderWorkspaceSwitcher separates top-level app modes (Mail, Calendar, Contacts) cleanly in
// the toolbar so Calendar and Contacts do not get lost among mail folders in the sidebar.
func (a *App) renderWorkspaceSwitcher() {
	isCal := a.navID == "calendar"
	isContacts := a.navID == "contacts"
	isActivity := a.navID == "activity"
	isMail := isMailNav(a.navID)

	modeTab := func(key string, svg *ui.SVG, label string, badge int, active bool, onClick func()) {
		fg := s.Palette.TextMuted
		btnAttrs := []s.Attr{s.Padding(4, 10), s.Radius(6), s.Gap(5), s.Align(s.Center), s.NoShrink(true)}
		if active {
			btnAttrs = append(btnAttrs, s.Background(withAlpha(s.Palette.Accent, 0.16)))
			fg = s.Palette.Accent
		}
		b := ui.ButtonBase().Key(key).Style(btnAttrs...).Label(label)
		b.Children(func() {
			ui.Icon(svg).Style(s.Width(14), s.Height(14), s.TextColor(fg))
			txtAttrs := []s.Attr{s.FontSize(12), s.TextColor(fg), s.SingleLine(true)}
			if active {
				txtAttrs = append(txtAttrs, s.FontWeight(s.Bold))
			}
			ui.Text(label).Style(txtAttrs...)
			if badge > 0 {
				bBg := withAlpha(s.Palette.TextMuted, 0.16)
				bFg := s.Palette.TextMuted
				if active {
					bBg = withAlpha(s.Palette.Accent, 0.22)
					bFg = s.Palette.Accent
				}
				ui.Textf("%d", badge).Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(bFg), s.Padding(1, 5), s.Radius(999), s.Background(bBg), s.SingleLine(true))
			}
		})
		b.OnClick(func() {
			if !active && onClick != nil {
				onClick()
				a.notifyUI()
			}
		})
	}

	mailBadge := 0
	if !isMail {
		mailBadge = a.focusCount()
	}
	calBadge := len(a.todayEvents())

	ui.Row().Key("tb-mode").Style(s.Padding(2), s.Gap(2), s.Radius(8), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		modeTab("tb-mode-mail", iconMail, a.tr("Mail", "Mail"), mailBadge, isMail, func() {
			target := a.lastMailNavID
			if target == "" || !isMailNav(target) {
				target = "focus"
			}
			a.setNav(target)
			a.LoadMessages(context.Background())
		})
		modeTab("tb-mode-cal", iconCal, a.tr("Kalender", "Calendar"), calBadge, isCal, func() {
			a.setNav("calendar")
		})
		if a.isDirectMode() {
			modeTab("tb-mode-contacts", iconUsers, a.tr("Kontakte", "Contacts"), 0, isContacts, func() {
				a.setNav("contacts")
				a.LoadContacts(context.Background())
			})
			modeTab("tb-mode-activity", iconActivity, a.tr("Aktivität", "Activity"), 0, isActivity, func() {
				a.setNav("activity")
				a.LoadActivity(context.Background(), false)
			})
		}
	})
}

// renderAppMenuButton is the ☰ menu: view toggles, language, theme, alerts and help.
func (a *App) renderAppMenuButton() {
	iconBtn("tb-menu", iconMenu, a.tr("Menü", "Menu"), s.Color{}, false).PopoverMenuButton(func(m *ui.Menu) {
		if a.isDirectMode() {
			m.Item(a.tr("Konten & Kalender…", "Accounts & Calendars…")).OnClick(func() {
				a.OpenDirectModal(0)
				a.notifyUI()
			})
			m.Separator()
		}
		m.Item(a.tr("Seitenleiste", "Sidebar")).Checked(!a.hideSidebar).OnClick(func() {
			a.hideSidebar = !a.hideSidebar
			a.persistLayoutPrefs()
			a.notifyUI()
		})
		m.Item(a.tr("KI-Assistent", "AI Assistant")).Checked(a.showCopilot).Shortcut(ui.Cmd, ui.KeyJ).OnClick(func() {
			a.showCopilot = !a.showCopilot
			a.persistLayoutPrefs()
			a.notifyUI()
		})
		m.Item(a.tr("Tages-Briefing (KI)", "Daily Briefing (AI)")).OnClick(func() {
			a.OpenDayBriefing(context.Background())
			a.notifyUI()
		})
		m.Item(a.tr("Web-Vorschau (automatisch)", "Web preview (auto)")).Checked(a.cfg.App.LinkPreview.Enabled).OnClick(func() {
			a.ToggleWebPreviewAuto()
			a.notifyUI()
		})
		m.Item(a.tr("Desktop-Meldungen", "Desktop alerts")).Checked(a.notifyEnabled).OnClick(func() {
			a.notifyEnabled = !a.notifyEnabled
			a.persistLayoutPrefs()
			a.notifyUI()
		})
		m.Separator()
		m.Submenu(a.tr("Sprache", "Language"), func(m *ui.Menu) {
			for _, lbl := range langChoiceLabels() {
				lblCopy := lbl
				m.Item(lblCopy).Radio(a.langLabel == lblCopy).OnClick(func() {
					a.langLabel = lblCopy
					a.applyLanguageChoice(lblCopy)
					a.notifyUI()
				})
			}
		})
		m.Submenu(a.tr("Design", "Theme"), func(m *ui.Menu) {
			for _, lbl := range a.themeLabelList() {
				lblCopy := lbl
				m.Item(lblCopy).Radio(a.themeLabel == lblCopy).OnClick(func() {
					a.applyThemeChoice(lblCopy)
					a.notifyUI()
				})
			}
		})
		m.Separator()
		scanLbl := a.tr("Triage-Scan starten", "Run triage scan")
		if a.scanRunning {
			scanLbl = a.tr("Triage-Scan läuft…", "Triage scan running…")
		}
		m.Item(scanLbl).Disabled(!a.engineReady || a.scanRunning || !a.cfg.Features.Triage).OnClick(func() {
			a.StartTriageScan(context.Background())
			a.notifyUI()
		})
		m.Item(a.tr("Archiv & Aufräumen…", "Archive & cleanup…")).Disabled(!a.engineReady).OnClick(func() {
			a.OpenArchiveDialog(context.Background())
			a.notifyUI()
		})
		m.Item(a.tr("Filterregeln verwalten…", "Manage filter rules…")).Disabled(!a.engineReady).OnClick(func() {
			a.OpenFilterRules(context.Background())
			a.notifyUI()
		})
		m.Item(a.tr("Abos & Newsletter aufräumen…", "Subscriptions & cleanup…")).Disabled(!a.engineReady).OnClick(func() {
			a.OpenSubscriptionsModal(context.Background())
			a.notifyUI()
		})
		m.Separator()
		m.Item(a.tr("Einstellungen…", "Settings…")).Shortcut(ui.Cmd, ui.KeyComma).OnClick(func() {
			a.OpenSettings()
			a.notifyUI()
		})
		m.Item(a.tr("Tastenkürzel…", "Keyboard shortcuts…")).Shortcut(0, ui.KeyH).OnClick(func() {
			a.toggleHelp("shortcuts")
			a.notifyUI()
		})
		m.Item(a.tr("Hilfe…", "Help…")).Shortcut(ui.Cmd, ui.KeySlash).OnClick(func() {
			a.toggleHelp("all")
			a.notifyUI()
		})
		if v := a.versionTag(); v != "" {
			m.Separator()
			m.Item("MailCove " + v).Disabled(true)
		}
	})
}

// footerStatus returns the connection label and its dot color.
func (a *App) footerStatus(t *ui.Theme) (string, s.Color) {
	if a.networkOffline {
		return a.tr("Offline (kein Netz)", "Offline (no network)"), t.Warning
	}
	if !a.engineReady {
		return a.tr("Nicht verbunden", "Offline"), t.Danger
	}
	// An account whose sync failed (a refused login, say) is not connected, whatever the engine.
	failed, auth := 0, false
	for _, msg := range a.syncErrors {
		if a.networkOffline && mailengine.IsTransientNetworkErrorMsg(msg) {
			continue
		}
		failed++
		low := strings.ToLower(msg)
		auth = auth || strings.Contains(low, "authentication") || strings.Contains(low, "anmeldung") || strings.Contains(low, "login")
	}
	switch {
	case failed == 0:
		return a.tr("Verbunden (IMAP)", "Connected (IMAP)"), t.Success
	case failed >= len(a.accounts) && auth:
		return a.tr("Anmeldung fehlgeschlagen", "Login failed"), t.Danger
	case failed >= len(a.accounts):
		return a.tr("Nicht verbunden", "Not connected"), t.Danger
	}
	return a.trf("Teilweise verbunden (%d/%d)", "Partly connected (%d/%d)", len(a.accounts)-failed, len(a.accounts)), t.Warning
}

// clearTransientSyncErrors drops stale DNS/network error banners (e.g. from Android Doze or
// system sleep) while keeping real authentication/configuration errors visible.
func (a *App) clearTransientSyncErrors() {
	for id, msg := range a.syncErrors {
		if mailengine.IsTransientNetworkErrorMsg(msg) {
			delete(a.syncErrors, id)
		}
	}
}

// firstSyncError returns an account whose last sync failed and the error ("" if none), in a
// stable order.
func (a *App) firstSyncError() (string, string) {
	best := ""
	for id, msg := range a.syncErrors {
		if a.networkOffline && mailengine.IsTransientNetworkErrorMsg(msg) {
			continue
		}
		if best == "" || id < best {
			best = id
		}
	}
	if best == "" {
		return "", ""
	}
	return best, a.syncErrors[best]
}

// footerAccount names the account in focus: the open mail's, else the account filter's.
func (a *App) footerAccount() string {
	if a.selectedMsg != nil && a.selectedMsg.ID == a.selectedID && a.selectedMsg.AccountID != "" {
		return a.accountDisplayName(a.selectedMsg.AccountID)
	}
	if a.selectedAccount != "" {
		return a.accountDisplayName(a.selectedAccount)
	}
	return ""
}

func (a *App) renderFooter() {
	c := ui.Current()
	t := currentTheme(c)
	w := c.Size().Peek().Width
	status, dot := a.footerStatus(t)
	checked := len(a.CheckedMessageIDs())
	account := a.footerAccount()
	sync := ""
	if !a.lastSync.IsZero() {
		sync = a.tr("Stand ", "Synced ") + a.lastSync.Format("15:04")
	}

	// Rough width of the left part, so the legend never overlaps it.
	left := float32(72) + float32(len([]rune(status)))*6.5
	if a.readOnly {
		left += 80
	}
	if checked > 0 {
		left += 96
	}
	left += float32(len([]rune(account))+len([]rune(sync)))*6.5 + 56
	hints := fitHints(a.footerHints(), w-left-24)

	metaSep := func() {
		ui.Text("·").Style(s.FontSize(11), s.TextColor(withAlpha(s.Palette.TextMuted, 0.45)), s.NoShrink(true))
	}

	ui.Row().Key("footer").Style(s.Width(s.Fill), s.Padding(4, 10), s.Gap(8), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
		sb := ui.Button("").Key("ft-sidebar").Style(s.Padding(3, 4)).Label(a.tr("Seitenleiste ein/aus", "Toggle sidebar")).Tooltip(a.tr("Seitenleiste ein/aus", "Toggle sidebar"))
		sb.Children(func() {
			icAttrs := []s.Attr{s.Width(14), s.Height(14)}
			if a.hideSidebar {
				icAttrs = append(icAttrs, s.TextColor(s.Palette.TextMuted))
			}
			ui.Icon(iconPanelLeft).Style(icAttrs...)
		})
		sb.OnClick(func() {
			a.hideSidebar = !a.hideSidebar
			a.persistLayoutPrefs()
			a.notifyUI()
		})

		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			statusDot(dot, 7)
			ui.Text(status).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if acc, msg := a.firstSyncError(); acc != "" {
			metaSep()
			b := ui.Button("").Key("ft-sync-error").Style(s.Padding(2, 6)).Tooltip(msg).Label(msg)
			b.Children(func() {
				ui.Text(a.tr("Sync-Fehler: ", "Sync error: ")+a.accountDisplayName(acc)).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Danger), s.SingleLine(true))
			})
			b.OnClick(func() {
				defer a.notifyUI()
				a.OpenDirectModal(0)
			})
		}
		if a.readOnly {
			pillBadge(a.tr("Nur lesen", "Read-only"), withAlpha(s.Palette.Warning, 0.20), s.Palette.Warning)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if checked > 0 {
			metaSep()
			ui.Text(a.trf("%d markiert", "%d selected", checked)).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.SingleLine(true), s.NoShrink(true))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if account != "" {
			metaSep()
			ui.Text(account).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		}
		if sync != "" {
			metaSep()
			ui.Text(sync).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true))
		}

		ui.Spacer()
		ui.Row().Key("footer-hints").Style(s.Gap(12), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, h := range hints {
				ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
					ui.Text(h.Keys).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(s.Bold), s.SingleLine(true), s.Padding(1, 5), s.Radius(4), s.Background(s.Palette.
						Background), s.BorderWidth(1), s.BorderColor(s.Palette.
						Border))
					ui.Text(h.Label).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			}
		})
	})
}

// sidebarWidth is the width the left sidebar takes (0 while hidden or in Contacts/Activity).
func (a *App) sidebarWidth() float32 {
	if a.hideSidebar || (!isMailNav(a.navID) && a.navID != "calendar") {
		return 0
	}
	return 230
}
