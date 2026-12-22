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
	c := ui.Current()
	ui.Row().Key("topbar").Style(s.Width(s.Fill), s.Height(56), s.Padding(0, 16), s.Gap(14), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
		ui.Text("MailCove").Style(s.FontSize(14), s.FontWeight(s.Bold), s.SingleLine(true), s.NoShrink(true))

		// Context-aware search in the middle: the calendar's in Calendar, the mail search
		// (all mailboxes) everywhere else.
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.navID == "calendar" {
				a.searchBox(&a.calSearchQuery, func() *ui.TextInputElement {
					sf := a.searchField(&a.calSearchQuery, func(v string) {
						curQ := strings.TrimSpace(v)
						if (curQ != "" && a.lastCalSearch == "") || (curQ == "" && a.lastCalSearch != "") {
							a.lastCalSearch = curQ
							a.RefreshAll(context.Background())
						}
					}).Placeholder(a.tr("Termine durchsuchen", "Search calendar"))
					sf.Key("tb-cal-search")
					if a.focusSearch {
						sf.AutoFocus()
						a.focusSearch = false
					}
					sf.OnSubmit(func() {
						a.lastCalSearch = strings.TrimSpace(a.calSearchQuery)
						a.blurTextFocus(c)
						a.RefreshAll(context.Background())
						a.notifyUI()
					})
					return sf
				})
				if len(a.calendars) > 0 && a.hideSidebar {
					a.renderCalendarFilterButton()
				}
				return
			}
			a.searchBox(&a.searchQuery, func() *ui.TextInputElement {
				sf := a.searchField(&a.searchQuery, func(v string) {
					if strings.TrimSpace(v) == "" && a.lastSearchQuery != "" {
						a.clearSearch()
						a.LoadMessages(context.Background())
					}
				}).Placeholder(a.searchPlaceholder(false))
				sf.Key("tb-mail-search").Tooltip(a.tr(
					"Suche: from: to: subject: is:unread is:read is:starred has:attachment before:JJJJ-MM-TT after:JJJJ-MM-TT -ausschließen \"exakte Phrase\" · ⌘⇧F wechselt Bereich",
					"Search: from: to: subject: is:unread is:read is:starred has:attachment before:YYYY-MM-DD after:YYYY-MM-DD -exclude \"exact phrase\" · ⌘⇧F cycles scope",
				))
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
					a.blurTextFocus(c)
					a.LoadMessages(context.Background())
					a.notifyUI()
				})
				return sf
			})
		})

		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if a.winW == 0 || a.winW >= 1100 {
				a.renderLiveMeetingPill()
			}
			if a.isDirectMode() && len(a.outboxItems) > 0 {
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
			if isMailNav(a.navID) && len(a.accountLabels) > 1 {
				a.renderAccountFilter()
			}
			refresh := a.topbarIconButton("tb-refresh", a.tr("Aktualisieren (⌘R)", "Refresh (⌘R)"))
			refresh.Children(func() {
				ui.Icon(iconRefresh).Style(s.Width(16), s.Height(16))
			})
			refresh.OnClick(func() {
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
			a.renderAIToggle()
		})
	})
}

// searchBox lays out a top-bar search field (made by field) with the ⌘K badge inside its right
// end while it is empty (the field's clear button takes that spot once it has text). A click
// on the badge opens the Command Palette, which used to have a button of its own.
func (a *App) searchBox(query *string, field func() *ui.TextInputElement) {
	ui.Box().Key("tb-search-box").Style(s.Grow(1), s.MinWidth(120), s.MaxWidth(560)).Children(func() {
		field().Style(s.Width(s.Fill), s.CaretWidth(2), s.Padding(7, 52, 7, 28))
		sig := a.strSig(query)
		ui.Show(func() bool { return sig.Get() == "" }, func() {
			tip := a.tr("Befehlspalette öffnen (⌘K)", "Open Command Palette (⌘K)")
			badge := ui.ButtonBase().Key("tb-cmdk").Style(s.Position(s.Absolute), s.Right(7), s.Top(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center)).Label(tip).Tooltip(tip)
			badge.Children(func() {
				ui.Text(formatShortcuts("⌘K")).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
					s.Padding(1, 6), s.Radius(5), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
			})
			badge.OnClick(func() {
				a.OpenCommandPalette()
				a.notifyUI()
			})
		})
	})
}

// topbarIconButton is a borderless icon button of the top bar with a soft hover.
func (a *App) topbarIconButton(key, tip string) ui.Element {
	return ui.ButtonBase().Key(key).Style(s.Padding(7), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text))).Label(tip).Tooltip(tip)
}

// renderAccountFilter is the "All Accounts ▾" filter of the mail views.
func (a *App) renderAccountFilter() {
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
	}).Key("tb-acc").Style(s.Width(140))
}

// renderAIToggle is the one ✦ AI trigger of the main window (⌘J): filled with the accent
// color while the AI Assistant panel is open.
func (a *App) renderAIToggle() {
	if !a.aiActionsVisible() {
		return // switched off under Settings → AI & Sync
	}
	tip := a.tr("KI-Assistent ein/aus (⌘J)", "Toggle AI Assistant (⌘J)")
	attrs := []s.Attr{s.Padding(6, 12), s.Radius(8), s.Gap(6), s.Align(s.Center)}
	fg := s.Palette.Text
	if a.showCopilot {
		attrs = append(attrs, s.Background(s.Palette.Accent), s.Hover(s.Background(s.Palette.AccentHover)))
		fg = s.Palette.AccentText
	} else {
		attrs = append(attrs, s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Hover(s.Background(s.Palette.SurfaceHover)))
	}
	b := ui.ButtonBase().Key("tb-copilot").Style(attrs...).Label(a.tr("KI", "AI")).Tooltip(tip)
	b.Children(func() {
		ui.Text("✦").Style(s.FontSize(12), s.TextColor(fg), s.SingleLine(true))
		ui.Text(a.tr("KI", "AI")).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(fg), s.SingleLine(true))
	})
	b.OnClick(func() {
		a.showCopilot = !a.showCopilot
		a.persistLayoutPrefs()
		a.notifyUI()
	})
}

// isMailNav reports whether nav is a mail view (a box or folder), not one of the other
// workspaces.
func isMailNav(nav string) bool {
	return nav != "calendar" && nav != "contacts" && nav != "activity"
}

// renderAppMenuButton is the ☰ menu: view toggles, language, theme, alerts and help.
func (a *App) renderAppMenuButton() {
	menu := a.railButton("tb-menu", a.tr("Menü & Einstellungen", "Menu & settings"), false)
	menu.Children(func() {
		ui.Icon(iconMenu).Style(s.Width(18), s.Height(18))
	})
	menu.PopoverMenuButton(func(m *ui.Menu) {
		if a.isDirectMode() {
			m.Item(a.tr("Konten & Kalender…", "Accounts & Calendars…")).OnClick(func() {
				a.OpenDirectModal(0)
				a.notifyUI()
			})
			m.Separator()
		}
		m.Item(a.tr("Seitenleiste", "Sidebar")).Checked(!a.sidebarHidden()).OnClick(func() {
			a.toggleSidebar()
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
		runLbl := a.tr("KI-Triage jetzt ausführen", "Run AI triage now")
		if a.triageRev.running {
			runLbl = a.tr("KI-Triage läuft…", "AI triage running…")
		}
		m.Item(runLbl).Disabled(!a.engineReady || a.triageRev.running || !a.cfg.Features.Triage).OnClick(func() {
			ctx := context.Background()
			a.OpenTriageReview(ctx)
			a.StartTriageJobNow(ctx)
			a.notifyUI()
		})
		m.Item(a.tr("KI-Triage: Vorschläge prüfen…", "AI triage: review suggestions…")).Disabled(!a.engineReady || !a.cfg.Features.Triage).OnClick(func() {
			a.OpenTriageReview(context.Background())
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
			a.toggleShortcuts()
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
		return a.tr("Verbunden", "Connected"), t.Success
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
	// Raw server text (often German, never a next step) becomes a plain message with what to do.
	return best, a.errString(a.syncErrors[best])
}

// renderFooter is the slim status bar: the connection dot with the last sync time on the left
// (the full status as its tooltip, spelled out only when something is wrong), sync errors, the
// read-only badge and the checked count next to it, and "? Shortcuts" on the right.
func (a *App) renderFooter() {
	t := currentTheme(ui.Current())
	status, dot := a.footerStatus(t)
	healthy := dot == t.Success
	checked := len(a.CheckedMessageIDs())
	label := status
	if healthy {
		label = a.tr("Verbunden", "Connected")
		if !a.lastSync.IsZero() {
			label = a.tr("Stand ", "Synced ") + a.lastSync.Format("15:04")
		}
	}

	metaSep := func() {
		ui.Text("·").Style(s.FontSize(11), s.TextColor(withAlpha(s.Palette.TextMuted, 0.45)), s.NoShrink(true))
	}

	ui.Row().Key("footer").Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 14), s.Gap(8), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
		ui.Row().Key("ft-status").Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Tooltip(status).Children(func() {
			statusDot(dot, 7)
			ui.Text(label).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if acc, msg := a.firstSyncError(); acc != "" {
			metaSep()
			b := ui.Button("").Key("ft-sync-error").Style(s.Padding(1, 6)).Tooltip(msg).Label(msg)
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

		ui.Spacer()
		tip := a.trf("Tastenkürzel anzeigen (%s)", "Show keyboard shortcuts (%s)", helpKeysLabel())
		sc := ui.ButtonBase().Key("ft-shortcuts").Style(s.Padding(2, 8), s.Radius(6), s.Gap(5), s.Align(s.Center), s.TextColor(s.Palette.TextMuted),
			s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text))).Label(a.tr("Tastenkürzel", "Shortcuts")).Tooltip(tip)
		sc.Children(func() {
			ui.Text("?").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.SingleLine(true))
			ui.Text(a.tr("Kürzel", "Shortcuts")).Style(s.FontSize(11.5), s.SingleLine(true))
		})
		sc.OnClick(func() {
			a.toggleShortcuts()
			a.notifyUI()
		})
	})
}

// sidebarWidth is the width the left sidebar takes (0 while hidden or in Contacts/Activity).
func (a *App) sidebarWidth() float32 {
	if !isMailNav(a.navID) && a.navID != "calendar" {
		return 0
	}
	if (isMailNav(a.navID) && a.sidebarHidden()) || (a.navID == "calendar" && a.hideSidebar) {
		return 0
	}
	return 230
}
