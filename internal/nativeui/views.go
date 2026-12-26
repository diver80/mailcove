package nativeui

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// RenderMain builds the entire native GPU-accelerated MailCove UI.
func (a *App) RenderMain() {
	c := ui.Current()
	a.trackWindowContext(c)
	c.Root().Style(style.Background(style.Palette.Background))

	type mainRenderKey struct {
		rev   uint64
		sz    ui.Size
		phone bool
	}
	ui.DynamicOn(func() mainRenderKey {
		sz := c.Size().Get()
		if runtime.GOOS == "android" || (sz.Width > 0 && sz.Width < phoneMaxWidth) {
			// Phone: the shell must outlive revision bumps and keyboard resizes, or the Router's
			// pages are remade mid back-gesture/slide and get stuck half-way (and inputs lose
			// focus). Every phone page re-renders on the revision by itself.
			return mainRenderKey{phone: true}
		}
		return mainRenderKey{rev: a.revSignal().Get(), sz: sz}
	}, func(k mainRenderKey) {
		if k.phone {
			a.renderPhoneShell(c)
			return
		}
		a.renderMainBody(c, k.sz)
	})
}

// renderFrameChrome applies the per-revision window state: signals, theme and queued toasts.
func (a *App) renderFrameChrome(c *ui.Context) {
	a.dropFind()
	a.syncSignals()
	a.applyTextScale(c)
	if a.uiTheme != nil && a.uiTheme.theme != nil {
		c.SetTheme(a.uiTheme.theme)
	}
	if len(a.toasts) > 0 {
		for _, tst := range a.toasts {
			c.AddToast(ui.Toast{Title: tst.msg, Type: tst.kind})
		}
		a.toasts = nil
	}
}

// renderPhoneShell is the stable phone root (see RenderMain): only its parts that depend on the
// revision re-render, never the Router itself.
func (a *App) renderPhoneShell(c *ui.Context) {
	ui.Watch(func() ui.Size { return c.Size().Get() }, func(cur, prev ui.Size) {
		if cur.Width > 0 {
			a.winW, a.winH = cur.Width, cur.Height
		}
		if prev.Width != 0 && cur.Width != prev.Width {
			a.notifyUI() // rotation: let the pages lay out again (keyboard changes only the height)
		}
	})
	ui.DynamicOn(func() uint64 { return a.revSignal().Get() }, func(uint64) {
		if sz := ui.Untrack(c.Size().Get); sz.Width > 0 {
			a.winW, a.winH = sz.Width, sz.Height
		}
		a.renderFrameChrome(c)
	})
	a.renderPhone()
	ui.DynamicOn(func() uint64 { return a.revSignal().Get() }, func(uint64) {
		a.renderDialogs()
	})
}

func (a *App) renderMainBody(c *ui.Context, sz ui.Size) {
	a.renderFrameChrome(c)
	a.winW, a.winH = sz.Width, sz.Height
	if a.isPhone() {
		// Tests and tools may call renderMainBody directly with a phone size.
		a.renderPhone()
		a.renderDialogs()
		return
	}

	a.handleShortcuts()

	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		a.renderNavRail()
		ui.Divider()
		a.renderMainColumn(sz)
	})

	if !a.detachedAuxWindows {
		a.guardComposeClose()
	}
	a.renderComposeModal() // in a window of its own, this only takes it off the dialogs
	if !a.detachedAuxWindows {
		a.guardComposeClose()
	}
	a.renderDialogs()
	a.maybePersistLayoutSplits()
}

// renderMainColumn is everything right of the icon rail: the top bar, the sidebar, the
// workspace with the AI panel, and the status bar.
func (a *App) renderMainColumn(sz ui.Size) {
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill)).Children(func() {
		a.renderToolbar()
		ui.Divider()
		a.renderConfigErrorBanner()
		if isMailNav(a.navID) {
			a.renderAccountBanners(false)
		}

		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			if !a.sidebarHidden() && isMailNav(a.navID) {
				a.renderSidebar()
				ui.Divider()
			} else if !a.hideSidebar && a.navID == "calendar" {
				a.renderCalendarSidebar()
				ui.Divider()
			}

			if a.showCopilot {
				w := sz.Width - navRailWidth
				avail := w - a.sidebarWidth()
				if a.copilotSplit <= 0 {
					if w > 660 {
						a.copilotSplit = max(420, avail-350)
					} else {
						a.copilotSplit = 540
					}
				}
				if w > 0 {
					if avail > 640 {
						a.copilotSplit = min(max(a.copilotSplit, 360), avail-280)
					} else if avail > 320 {
						a.copilotSplit = max(240, avail*0.58)
					}
				}
				ui.Split(a.splitSig(&a.copilotSplit), func() {
					a.renderWorkspace()
				}, func() {
					a.renderCopilotPane()
				}).Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill))
			} else {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill)).Children(func() {
					a.renderWorkspace()
				})
			}
		})
		ui.Divider()
		a.renderFooter()
	})
}

func (a *App) renderComposeContactPicker() {
	ui.Column().Key("cmp-ct-pick").Style(style.Width(style.Fill), style.Padding(8), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			a.searchField(&a.composeContactFilter).Placeholder(a.tr("Kontakte filtern…", "Filter contacts…")).Key("cmp-ct-search").Style(style.Grow(1))
			ui.Button("✕").Key("cmp-ct-close").Style(style.Padding(3, 8)).OnClick(func() {
				a.composeContactPickerOpen = false
				a.notifyUI()
			})
		})
		// The list follows the filter through its signal: typing re-renders the list only.
		ui.DynamicOn(a.strSig(&a.composeContactFilter).Get, func(filter string) {
			a.renderComposeContactMatches(filter)
		})
	})
}

// renderComposeContactMatches lists the contacts with an address that match filter.
func (a *App) renderComposeContactMatches(filter string) {
	q := strings.ToLower(strings.TrimSpace(filter))
	var matches []backend.ContactRecord
	for _, rec := range a.contacts.list {
		if strings.TrimSpace(rec.Email) == "" {
			continue
		}
		if q != "" {
			hay := strings.ToLower(rec.DisplayName + " " + rec.FirstName + " " + rec.LastName + " " + rec.Email + " " + rec.Company)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		matches = append(matches, rec)
		if len(matches) >= 20 {
			break
		}
	}
	if len(matches) == 0 {
		ui.Text(a.tr("Keine passenden Kontakte mit E-Mail-Adresse.", "No matching contacts with email address.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
		return
	}
	ui.ScrollView().Key("cmp-ct-list").TrackScroll(a.scrollState("cmp-ct-list")).Style(style.Width(style.Fill), style.MaxHeight(160)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			for _, rec := range matches {
				rc := rec
				formatted := formatEmailAddress(rc.DisplayName, rc.Email)
				appendAddr := func(cur string) string {
					cur = strings.TrimSpace(cur)
					if cur == "" {
						return formatted
					}
					return cur + ", " + formatted
				}
				ui.Row().Key("cmp-ct-row-"+rc.ID).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					label := rc.DisplayName
					if label == "" {
						label = rc.Email
					} else {
						label += " <" + rc.Email + ">"
					}
					ui.Text(label).Style(style.FontSize(12), style.Grow(1), style.SingleLine(true))
					ui.Button(a.tr("+ An", "+ To")).Key("cmp-ct-to-" + rc.ID).Style(style.Padding(2, 7)).OnClick(func() {
						a.composeTo = appendAddr(a.composeTo)
						a.notifyUI()
					})
					ui.Button("+ CC").Key("cmp-ct-cc-" + rc.ID).Style(style.Padding(2, 7)).OnClick(func() {
						a.composeCC = appendAddr(a.composeCC)
						a.notifyUI()
					})
					ui.Button("+ BCC").Key("cmp-ct-bcc-" + rc.ID).Style(style.Padding(2, 7)).OnClick(func() {
						a.composeBCC = appendAddr(a.composeBCC)
						a.notifyUI()
					})
				})
			}
		})
	})
}

// renderDialogs shows the dialogs over the main window (desktop and phone).
func (a *App) renderDialogs() {
	a.renderQuitEncryptedComposeModal()
	a.renderQuitPendingSendsModal()
	a.renderEventModal()
	a.renderEventDetailModal()
	a.renderQuickRuleModal()
	a.renderCalDeleteModal()
	a.renderPairLinkModal()
	a.renderLinkWarnModal()
	a.renderMovePicker()
	a.renderAttachmentPreviewModal()
	a.renderArchiveModal()
	a.renderOutboxModal()
	a.renderSelectionSummaryModal()
	a.renderSubscriptionsModal()
	a.renderSendLaterModal()
	a.renderSettingsModal()
	a.renderDirectModal()
	a.renderHelpModal()
	a.renderShortcutsModal()
	a.renderCommandPalette()
	a.renderEverydayDialogs()
}

func (a *App) themeLabelList() []string {
	out := make([]string, len(a.themeChoices))
	for i, ch := range a.themeChoices {
		out[i] = ch.Label
	}
	return out
}

func (a *App) renderSidebar() {
	ui.Column().Style(style.Width(a.sidebarWidth()), style.Height(style.Fill), style.Background(style.Palette.Surface), style.NoShrink(true)).Children(func() {
		// While a search shows its results, it has its own entry on top and is the selected one:
		// any other entry ends the search and opens, even the one the search started from.
		searching := a.searchActive()
		sel := a.navID
		if searching {
			sel = searchNavID
		}
		selSig := ui.NewSignal(sel)
		ui.Sidebar(selSig, func() {
			ui.SidebarSection(a.tr("Postfach", "Mailbox"), a.watchedBoolSig(&a.secViewsOpen, false), func() {
				if searching {
					ui.SidebarItem(searchNavID, iconSearch, a.trf("Suche: %s", "Search: %s", strings.TrimSpace(a.lastSearchQuery)))
				}
				// Short label: the full "Fokus (Ungelesen & ★)" truncated in the sidebar; the list
				// header still spells it out.
				ui.SidebarItem("focus", iconFocus, a.tr("Fokus", "Focus")).Children(func() {
					if n := a.focusCount(); n > 0 {
						ui.Badge(fmt.Sprintf("%d", n))
					}
				})
				a.renderTriageSidebarItems()
				ui.SidebarItem("recent", iconMails, a.tr("Aktuelle Mails", "Recent Mail")).Children(func() {
					if a.totalMessages > 0 && a.navID == "recent" && !a.listSearched {
						ui.Badge(fmt.Sprintf("%d", a.totalMessages))
					}
				})
				ui.SidebarItem("action", iconBolt, a.tr("Action / Warten", "Action / Waiting")).Children(func() {
					if n := a.actionWaitingCount(); n > 0 {
						ui.Badge(fmt.Sprintf("%d", n))
					}
				})
				ui.SidebarItem("snoozed", iconClock, a.tr("Zurückgestellt", "Snoozed")).Children(func() {
					if a.snoozedCount > 0 {
						ui.Badge(fmt.Sprintf("%d", a.snoozedCount))
					}
				})
			})

			a.renderFolderSections()
		}).Key("mail-sidebar").TrackScroll(a.scrollState("mail-sidebar")).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).OnChange(func() {
			next := selSig.Peek()
			if next == "" || next == searchNavID {
				return
			}
			a.openNavEntry(next)
			a.notifyUI()
		})

		if a.engineReady {
			ui.Row().Style(style.Width(style.Fill), style.Padding(4, 10)).Children(func() {
				subsLbl := a.tr("Abos aufräumen", "Subscriptions")
				b := ui.ButtonBase().Key("sb-subs").Style(
					style.Width(style.Fill), style.Padding(6, 10), style.Radius(6), style.Gap(8), style.Align(style.Center),
					style.Hover(style.Background(style.Palette.SurfaceHover)),
				).Label(subsLbl).
					Tooltip(a.tr("Wiederkehrende Newsletter verwalten & abmelden", "Review and unsubscribe from newsletters"))
				b.Children(func() {
					ui.Icon(iconMailOpen).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
					ui.Text(subsLbl).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				})
				b.OnClick(func() {
					a.OpenSubscriptionsModal(context.Background())
					a.notifyUI()
				})
			})
		}

		// Compact "Today" mini-agenda at bottom of sidebar
		today := a.todayEvents()
		ui.Divider()
		if len(today) == 0 {
			ui.Row().Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Text(a.tr("Heute · Keine Termine", "Today · No events")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
				ui.Button(a.tr("Kalender", "Calendar")).Key("sb-cal").Style(style.Padding(1, 6), style.Background(style.Transparent), style.BorderWidth(0), style.BorderColor(style.Transparent), style.TextColor(style.Palette.Accent)).OnClick(func() {
					a.setNav("calendar")
					a.notifyUI()
				})
			})
		} else {
			ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
					sidePanelSectionLabel(a.tr("Heute", "Today"))
					ui.Spacer()
					ui.Button(a.tr("Alle", "All")).Key("sb-cal").Style(style.Padding(1, 6), style.Background(style.Transparent), style.BorderWidth(0), style.BorderColor(style.Transparent), style.TextColor(style.Palette.Accent)).OnClick(func() {
						a.setNav("calendar")
						a.notifyUI()
					})
				})
				maxShow := min(len(today), 3)
				for i := 0; i < maxShow; i++ {
					ev := today[i]
					evClr := a.calColorForEvent(ev, style.Palette.Accent)
					row := ui.ButtonBase().Key(fmt.Sprintf("sb-today-%d", i)).Style(
						style.Width(style.Fill), style.Padding(5, 7), style.Radius(6), style.Background(style.Palette.Background),
						style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6), style.Align(style.Center),
						style.Hover(style.Background(style.Palette.SurfaceHover)),
					).Label(ev.Title)
					row.Children(func() {
						ui.Box().Style(style.Width(3), style.Height(14), style.Radius(2), style.Background(evClr), style.NoShrink(true))
						ui.Text(formatEventRangeLang(ev.AllDay, ev.Start, "", a.uiLang())).Style(style.FontSize(11), style.FontFeatures("tnum"), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent), style.NoShrink(true))
						ui.Text(ev.Title).Style(style.FontSize(11.5), style.SingleLine(true), style.Grow(1))
					})
					row.OnClick(func() {
						a.setNav("calendar")
						a.notifyUI()
					})
				}
			})
		}
	})
}

// openNavEntry opens a sidebar (or rail) entry: it ends a running search, closes the open mail
// and loads the entry's content.
func (a *App) openNavEntry(next string) {
	if a.searchActive() {
		a.clearSearch()
	}
	a.selectedID = ""
	a.selectedMsg = nil
	a.syncPreviewForMessage(nil)
	a.setNav(next)
	switch a.navID {
	case "calendar":
		// Calendar events are loaded via RefreshAll.
	case "contacts":
		a.LoadContacts(context.Background())
	case "activity":
		a.LoadActivity(context.Background(), false)
	default:
		a.LoadMessages(context.Background())
	}
}

func (a *App) renderWorkspace() {
	switch a.navID {
	case "calendar":
		a.renderCalendarWorkspace()
	case "contacts":
		a.renderContactsWorkspace()
	case "activity":
		a.renderActivityWorkspace()
	default:
		a.renderMailWorkspace()
	}
}

func (a *App) currentTrashAccountID() string {
	if !strings.HasPrefix(a.navID, "folder:") {
		return ""
	}
	fid := strings.TrimPrefix(a.navID, "folder:")
	for _, f := range a.folders {
		if f.ID == fid && strings.EqualFold(f.Type, "trash") {
			return f.AccountID
		}
	}
	return ""
}

func (a *App) currentSpamAccountID() string {
	if !strings.HasPrefix(a.navID, "folder:") {
		return ""
	}
	fid := strings.TrimPrefix(a.navID, "folder:")
	for _, f := range a.folders {
		if f.ID == fid {
			if strings.EqualFold(f.Type, "junk") || slices.Contains(f.SpecialUse, "junk") {
				return f.AccountID
			}
			base := strings.ToLower(strings.TrimSpace(filepath.Base(strings.ReplaceAll(f.Path, "\\", "/"))))
			if base == "junk" || base == "spam" || base == "junk e-mail" || base == "bulk mail" {
				return f.AccountID
			}
		}
	}
	return ""
}
