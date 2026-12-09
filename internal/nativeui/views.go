package nativeui

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

// RenderMain builds the entire native GPU-accelerated MailCove UI.
func (a *App) RenderMain() {
	c := ui.Current()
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
	a.syncSignals()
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

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		a.renderToolbar()
		ui.Divider()

		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			if !a.hideSidebar && isMailNav(a.navID) {
				a.renderSidebar()
				ui.Divider()
			} else if !a.hideSidebar && a.navID == "calendar" {
				a.renderCalendarSidebar()
				ui.Divider()
			}

			if a.showCopilot {
				w := sz.Width
				avail := w - a.sidebarWidth()
				if a.copilotSplit <= 0 {
					if w > 660 {
						a.copilotSplit = max(420, avail-380)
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

	if !a.detachedAuxWindows {
		a.guardComposeClose()
		a.renderComposeModal()
		a.guardComposeClose()
	}
	a.renderDialogs()
	a.maybePersistLayoutSplits()
}

func (a *App) renderComposeContactPicker() {
	ui.Column().Key("cmp-ct-pick").Style(style.Width(style.Fill), style.Padding(8), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			a.searchField(&a.composeContactFilter, func(string) { a.notifyUI() }).Placeholder(a.tr("Kontakte filtern…", "Filter contacts…")).Key("cmp-ct-search").Style(style.Grow(1))
			ui.Button("✕").Key("cmp-ct-close").Style(style.Padding(3, 8)).OnClick(func() {
				a.composeContactPickerOpen = false
				a.notifyUI()
			})
		})
		q := strings.ToLower(strings.TrimSpace(a.composeContactFilter))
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
	})
}

// renderDialogs shows the dialogs over the main window (desktop and phone).
func (a *App) renderDialogs() {
	a.renderEventModal()
	a.renderEventDetailModal()
	a.renderQuickRuleModal()
	a.renderCalDeleteModal()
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
	a.renderCommandPalette()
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
		ui.Row().Style(style.Width(style.Fill), style.Padding(10, 10, 4, 10)).Children(func() {
			iconLabelBtn("sb-compose", iconCompose, a.tr("Neue E-Mail", "New Email"), true, a.tr("Neue E-Mail verfassen (c / ⌘N)", "Compose new email (c / ⌘N)")).Style(style.Width(style.Fill)).OnClick(func() {
				a.OpenComposeNew()
				a.notifyUI()
			})
		})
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
				ui.SidebarItem("recent", iconMail, a.tr("Aktuelle Mails", "Recent Mail")).Children(func() {
					if a.totalMessages > 0 && a.navID == "recent" {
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

func (a *App) renderMailWorkspace() {
	c := ui.Current()
	t := currentTheme(c)
	ui.Split(a.splitSig(&a.mailSplit), func() {
		// Message list column
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
			checked := a.CheckedMessageIDs()
			searching := a.searchActive()
			visibleIdx := a.visibleMessageIndices()
			showFilterBar := !searching && len(a.messages) > 0
			hdrRow := ui.Row().Style(style.Width(style.Fill), style.Padding(8, 12, 6, 10), style.Gap(8), style.Align(style.Center), style.NoShrink(true))
			if !showFilterBar {
				hdrRow.Style(style.BorderWidth(0, 0, 1, 0), style.BorderColor(style.Palette.Border))
			}
			hdrRow.Children(func() {
				if len(a.messages) > 0 {
					allChecked := a.AllVisibleMailsChecked()
					someChecked := len(checked) > 0 && !allChecked
					chkBg, chkBorder := style.Palette.Surface, style.Palette.Border
					if allChecked {
						chkBg, chkBorder = style.Palette.Accent, style.Palette.Accent
					} else if someChecked {
						chkBg, chkBorder = withAlpha(style.Palette.Accent, 0.25), style.Palette.Accent
					}
					selTip := a.tr("Alle sichtbaren Mails auswählen (⌘A)", "Select all visible emails (⌘A)")
					if allChecked {
						selTip = a.tr("Auswahl aufheben (⌘A)", "Clear selection (⌘A)")
					}
					selAllBtn := ui.ButtonBase().Key("list-select-all").Style(style.Padding(2, 0), style.Radius(4), style.NoShrink(true)).Label(selTip).Tooltip(selTip)
					selAllBtn.Children(func() {
						ui.Box().Style(style.Width(15), style.Height(15), style.Radius(4), style.Background(chkBg), style.BorderWidth(1.2), style.BorderColor(chkBorder), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
							if allChecked {
								ui.Icon(iconCheck).Style(style.Width(11), style.Height(11), style.TextColor(style.Palette.AccentText))
							} else if someChecked {
								ui.Box().Style(style.Width(7), style.Height(2), style.Radius(1), style.Background(style.Palette.Accent))
							}
						})
					})
					selAllBtn.OnClick(func() {
						a.ToggleSelectAllVisibleMails()
						a.notifyUI()
					})
				}
				title := a.currentViewTitle()
				if searching {
					title = "„" + strings.TrimSpace(a.lastSearchQuery) + "“ · " + a.searchScopeIn()
				}
				ui.Text(title).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				if !searching && !a.readOnly && a.engineReady && (a.navID == "focus" || strings.HasPrefix(a.navID, "folder:")) {
					hasUnread := a.navID == "focus" && a.unreadCount() > 0
					if !hasUnread {
						for _, m := range a.messages {
							if m.Unread {
								hasUnread = true
								break
							}
						}
					}
					if !hasUnread && strings.HasPrefix(a.navID, "folder:") {
						fid := strings.TrimPrefix(a.navID, "folder:")
						for _, f := range a.folders {
							if f.ID == fid && f.UnreadCount > 0 {
								hasUnread = true
								break
							}
						}
					}
					if hasUnread {
						iconBtn("list-mark-all-read", iconMailOpen, a.tr("Alle in dieser Ansicht als gelesen markieren", "Mark all in this view as read"), style.Palette.Accent, false).OnClick(func() {
							defer a.notifyUI()
							a.MarkCurrentViewAllRead(context.Background())
						})
					}
				}
				if trashAcc := a.currentTrashAccountID(); !searching && trashAcc != "" && a.isDirectMode() && len(a.messages) > 0 && !a.readOnly {
					armed := a.direct.emptyTrashArmID == trashAcc && time.Since(a.direct.emptyTrashArmAt) < 5*time.Second
					lbl := a.tr("Papierkorb leeren", "Empty Trash")
					if armed {
						lbl = a.tr("Wirklich leeren?", "Confirm Empty?")
					}
					btn := ui.Button(lbl).Key("trash-empty").Style(style.Padding(3, 8))
					if armed {
						btn.Style(style.Background(withAlpha(style.Palette.Danger, 0.18)), style.BorderWidth(1), style.BorderColor(style.Palette.Danger))
					}
					btn.OnClick(func() {
						if armed {
							a.EmptyAccountTrash(context.Background(), trashAcc)
						} else {
							a.direct.emptyTrashArmID = trashAcc
							a.direct.emptyTrashArmAt = time.Now()
						}
						a.notifyUI()
					})
				}
				if spamAcc := a.currentSpamAccountID(); !searching && spamAcc != "" && a.isDirectMode() && len(a.messages) > 0 && !a.readOnly {
					armed := a.direct.emptySpamArmID == spamAcc && time.Since(a.direct.emptySpamArmAt) < 5*time.Second
					lbl := a.tr("Spam leeren", "Empty Spam")
					if armed {
						lbl = a.tr("Wirklich leeren?", "Confirm Empty?")
					}
					btn := ui.Button(lbl).Key("spam-empty").Style(style.Padding(3, 8))
					if armed {
						btn.Style(style.Background(withAlpha(style.Palette.Danger, 0.18)), style.BorderWidth(1), style.BorderColor(style.Palette.Danger))
					}
					btn.OnClick(func() {
						if armed {
							a.EmptyAccountSpam(context.Background(), spamAcc)
						} else {
							a.direct.emptySpamArmID = spamAcc
							a.direct.emptySpamArmAt = time.Now()
						}
						a.notifyUI()
					})
				}
				if searching {
					ui.Text(a.trf("%d Treffer", "%d matches", len(a.messages))).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				} else {
					ui.Text(a.trf("%d Mails", "%d emails", len(visibleIdx))).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				}
			})

			if showFilterBar {
				ui.Row().Key("list-filter-bar").Style(style.Width(style.Fill), style.Padding(0, 12, 8, 12), style.Gap(5), style.Wrap(true), style.Align(style.Center), style.NoShrink(true), style.BorderColor(style.Palette.
					Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
					filterPill := func(key, label string, mode int) {
						active := a.mailListFilter == mode
						b := ui.Button(label).Key(key).Style(style.Padding(2, 8), style.Radius(999))
						if active {
							b.Style(style.Background(withAlpha(style.Palette.Accent, 0.16)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.55)), style.TextColor(style.Palette.Accent), style.FontWeight(style.Bold))
						}
						b.OnClick(func() {
							a.setMailListFilter(mode)
							a.notifyUI()
						})
					}
					filterPill("lf-all", a.tr("Alle", "All"), 0)
					filterPill("lf-unread", a.tr("Ungelesen", "Unread"), 1)
					filterPill("lf-star", "★", 2)
					filterPill("lf-att", a.tr("Anhang", "Attachments"), 3)
				})
				visibleIdx = a.visibleMessageIndices()
			}

			a.renderSearchScopeBar("search-scope")

			// Server-side IMAP full-text search bar (searches mail bodies not yet downloaded locally).
			if q := strings.TrimSpace(a.searchQuery); q != "" && a.engineReady {
				ui.Row().Key("srv-search-bar").Style(style.Width(style.Fill), style.Padding(6, 10), style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.Background(style.Palette.Surface), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
					if a.serverSearchBusy {
						ui.Spinner()
						ui.Text(a.tr("Suche auf IMAP-Server…", "Searching on IMAP server…")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
					} else if a.serverSearchDoneKey == a.serverSearchScopeKey(q) {
						ui.Icon(iconSearch).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.Success))
						ui.Text(a.trf("Server-Suche: %d Treffer", "Server search: %d matches", a.serverSearchCount)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
						ui.Button(a.tr("Erneut", "Retry")).Key("srv-search-again").Style(style.Padding(2, 7)).OnClick(func() {
							defer a.notifyUI()
							a.SearchMessagesOnServer(context.Background())
						})
					} else {
						ui.Text(a.tr("Nur bereits geladene Mails durchsucht.", "Searched downloaded mail only.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
						iconLabelBtn("srv-search-go", iconSearch, a.tr("Auch auf dem Server suchen", "Search the server too"), false, a.serverSearchTooltip()).OnClick(func() {
							defer a.notifyUI()
							a.SearchMessagesOnServer(context.Background())
						})
					}
				})
			}

			a.renderUndoSendBar()

			// Inline Undo bar for recent reversible mail actions (Archive, Move, Trash, Read, Star).
			if a.undo != nil && time.Since(a.undo.CreatedAt) <= undoExpiry {
				ui.Row().Key("undo-bar").Style(style.Width(style.Fill), style.Padding(6, 10), style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.Background(withAlpha(style.Palette.Accent, 0.10)), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
					ui.Icon(iconUndo).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.Accent), style.NoShrink(true))
					ui.Text(a.undo.Label).Style(style.FontSize(11.5), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
					undoBtn := ui.Button(a.tr("Rückgängig (⌘Z)", "Undo (⌘Z)")).Key("undo-do").Style(style.Padding(2, 8))
					if a.undoBusy {
						undoBtn.Disabled(true)
					}
					undoBtn.OnClick(func() {
						defer a.notifyUI()
						if !a.undoBusy {
							a.PerformUndo(context.Background())
						}
					})
					iconBtn("undo-close", iconX, a.tr("Schließen", "Close"), style.Palette.TextMuted, false).Style(style.Padding(3, 5)).OnClick(func() {
						a.undo = nil
						a.notifyUI()
					})
				})
			}

			if len(checked) > 0 {
				ui.Column().Key("bulk-bar").Style(style.Width(style.Fill), style.Padding(6, 10), style.Gap(5), style.NoShrink(true), style.Background(withAlpha(style.Palette.Accent, 0.12)), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Text(a.trf("%d / %d markiert", "%d / %d selected", len(checked), len(visibleIdx))).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
						allBtnLbl := a.tr("Alle", "All")
						if a.AllVisibleMailsChecked() {
							allBtnLbl = a.tr("Keine", "None")
						}
						ui.Button(allBtnLbl).Key("bulk-select-all").Style(style.Padding(2, 7)).Tooltip(a.tr("Alle sichtbaren Mails auswählen / abwählen (⌘A)", "Select / deselect all visible emails (⌘A)")).OnClick(func() {
							a.ToggleSelectAllVisibleMails()
							a.notifyUI()
						})
						iconBtn("bulk-clear", iconX, a.tr("Auswahl aufheben (esc)", "Clear selection (esc)"), style.Palette.TextMuted, false).Style(style.Padding(3, 5)).OnClick(func() {
							a.ClearMailSelection()
							a.notifyUI()
						})
					})
					ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(4), style.Align(style.Center)).Children(func() {
						iconLabelBtn("bulk-qr", iconFilter, a.tr("Quick-Regel", "Quick Rule"), true, a.tr("Aus markierten Mails eine Filterregel erstellen (q · mit Preview)", "Create filter rule from selected emails (q · with preview)")).OnClick(func() {
							a.OpenQuickRuleWizard()
							a.notifyUI()
						})
						iconBtn("bulk-ai", iconSparkles, a.tr("KI: Auswahl zusammenfassen", "AI: Summarize selection"), style.Palette.Accent, a.selSum.loading).OnClick(func() {
							defer a.notifyUI()
							a.RunSelectionSummary(context.Background())
						})
						if !a.readOnly {
							checkedMsgs := a.CheckedMessages()
							anyUnread := false
							anyUnflagged := false
							for _, cm := range checkedMsgs {
								if cm.Unread {
									anyUnread = true
								}
								if !cm.Flagged {
									anyUnflagged = true
								}
							}
							readIcon, readTip, readTarget := iconMailOpen, a.tr("Markierte als gelesen markieren (u)", "Mark selected as read (u)"), true
							readClr := style.Palette.Accent
							if !anyUnread {
								readIcon, readTip, readTarget = iconMailUnread, a.tr("Markierte als ungelesen markieren (u)", "Mark selected as unread (u)"), false
								readClr = style.Color{}
							}
							iconBtn("bulk-read", readIcon, readTip, readClr, false).OnClick(func() {
								target := readTarget
								msg := a.tr("Als gelesen markiert", "Marked as read")
								if !target {
									msg = a.tr("Als ungelesen markiert", "Marked as unread")
								}
								a.PerformBatchAction(context.Background(), checked, backend.MessageActionsRequest{Read: &target}, msg)
								a.ClearMailSelection()
								a.notifyUI()
							})
							starIcon, starClr, starTip := iconStarFilled, style.Palette.Warning, a.tr("Markierung entfernen (s)", "Remove star (s)")
							if anyUnflagged {
								starIcon, starClr, starTip = iconStar, style.Color{}, a.tr("Markierte mit Stern markieren (s)", "Star selected (s)")
							}
							iconBtn("bulk-star", starIcon, starTip, starClr, !anyUnflagged).OnClick(func() {
								flagVal := anyUnflagged
								a.PerformBatchAction(context.Background(), checked, backend.MessageActionsRequest{Flagged: &flagVal}, a.tr("Markierung aktualisiert", "Star updated"))
								a.ClearMailSelection()
								a.notifyUI()
							})
							iconBtn("bulk-arch", iconArchive, a.tr("Markierte archivieren (e)", "Archive selected (e)"), style.Color{}, false).OnClick(func() {
								a.PerformBatchAction(context.Background(), checked, backend.MessageActionsRequest{Archive: true}, a.tr("Archiviert", "Archived"))
								a.ClearMailSelection()
								a.notifyUI()
							})
							bulkSnzBtn := iconBtn("bulk-snz", iconClock, a.tr("Markierte zurückstellen", "Snooze selected"), style.Color{}, false)
							bulkSnzSig := a.watchedBoolSig(&a.bulkSnoozeOpen, true)
							bulkSnzBtn.OnClick(func() {
								next := !bulkSnzSig.Peek()
								a.bulkSnoozeOpen = next
								bulkSnzSig.Set(next)
							})
							anyCheckedSnoozed := false
							nowUnix := time.Now().Unix()
							for _, cm := range checkedMsgs {
								if cm.SnoozedUntil > nowUnix {
									anyCheckedSnoozed = true
									break
								}
							}
							ui.Popover(bulkSnzBtn, bulkSnzSig, func(panel ui.Element) {
								a.renderSnoozeMenuForIDs(checked, anyCheckedSnoozed, func() {
									a.bulkSnoozeOpen = false
									bulkSnzSig.Set(false)
								})
							})

							iconBtn("bulk-move", iconFolderInput, a.tr("Markierte verschieben nach… (v)", "Move selected to… (v)"), style.Color{}, false).OnClick(func() {
								a.OpenMovePicker()
								a.notifyUI()
							})
							if a.isDirectMode() {
								iconBtn("bulk-spam", iconSpam, a.tr("Markierte als Spam markieren", "Mark selected as spam"), style.Color{}, false).OnClick(func() {
									defer a.notifyUI()
									a.MarkMailsSpam(context.Background(), checked)
								})
							}
							iconBtn("bulk-trash", iconTrash, a.tr("Markierte in Papierkorb verschieben (d d)", "Move selected to Trash (d d)"), style.Palette.Danger, a.confirmArmed("trash", checked)).OnClick(func() {
								a.trashMails(context.Background(), checked, "")
								a.notifyUI()
							})
						}
					})
				})
			}

			if !a.engineReady {
				a.renderOfflineBanner()
				return
			}
			if a.isDirectMode() && len(a.accounts) == 0 {
				if !a.accountsLoaded {
					a.renderStartupLoading()
					return
				}
				a.renderDirectOnboarding()
				return
			}
			if len(visibleIdx) == 0 && a.firstLoadPending() {
				a.renderStartupLoading()
				return
			}
			if len(visibleIdx) == 0 {
				emptyStateView(iconFocus,
					a.tr("Keine Nachrichten in dieser Ansicht", "No messages in this view"),
					func() string {
						if a.mailListFilter != 0 && len(a.messages) > 0 {
							return a.tr("Für den aktiven Filter liegen aktuell keine passenden Mails vor.", "No emails match the active filter right now.")
						}
						return a.tr("Prüfe Filter, Konto oder klicke auf Aktualisieren.", "Check filters, account, or click Refresh.")
					}(),
					func() {
						if a.mailListFilter != 0 && len(a.messages) > 0 {
							ui.Button(a.tr("Filter zurücksetzen", "Reset filter")).Key("lf-reset").OnClick(func() {
								a.setMailListFilter(0)
								a.notifyUI()
							})
						}
					})
				return
			}

			selKey := a.strSig(&a.selectedID)
			a.mailList.selectedKey = selKey
			selAlpha := float32(0.15)
			if !t.Dark {
				selAlpha = 0.11
			}
			// Rows say where a mail lies when the list spans folders; across accounts, also which.
			crossFolder := !strings.HasPrefix(a.navID, "folder:") || (a.searchActive() && a.effectiveSearchScope() != searchFolder)
			crossAccount := len(a.accounts) > 1 && (a.selectedAccount == "" && !strings.HasPrefix(a.navID, "folder:") || a.searchActive() && a.effectiveSearchScope() == searchEverywhere)
			outboundView := a.isCurrentViewOutbound()
			showSnippet := a.cfg.App.EffectiveListSnippets()
			nowUnix := time.Now().Unix()
			listEl := ui.List(visibleIdx, func(origIdx int) string {
				if origIdx >= 0 && origIdx < len(a.messages) {
					return a.messages[origIdx].ID
				}
				return fmt.Sprintf("#%d", origIdx)
			}, func(origIdx int, r ui.ListRow) {
				if origIdx < 0 || origIdx >= len(a.messages) {
					return
				}
				m := a.messages[origIdx]
				selected := m.ID == a.selectedID
				isChecked := a.IsMailChecked(m.ID)

				peerForAvatar := m.From
				if outboundView && len(m.To) > 0 {
					peerForAvatar = m.To[0]
				}

				// Right-click: the row's actions, on the checked selection when the row is in it.
				mRow := m
				rowOuter := ui.Row().Key("mail-"+m.ID).Style(style.Width(style.Fill), style.Radius(7), style.Align(style.Center)).ContextMenu(func(menu *ui.Menu) {
					a.buildMailRowMenu(menu, mRow)
				})
				if isChecked {
					rowOuter.Style(style.Background(withAlpha(style.Palette.Accent, 0.16)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.42)))
				}
				rowOuter.Children(func() {
					if selected && !isChecked {
						ui.Box().Style(style.Width(3), style.Height(38), style.Radius(2), style.Margin(0, 0, 0, 3), style.Background(style.Palette.Accent), style.NoShrink(true))
					} else {
						ui.Box().Style(style.Width(3), style.Height(38), style.Margin(0, 0, 0, 3), style.NoShrink(true))
					}
					chkTap := ui.Row().Key("chk-"+m.ID).Style(style.Padding(10, 4, 10, 5), style.Align(style.Center), style.NoShrink(true))
					chkTap.Children(func() {
						if isChecked {
							ui.Box().Style(style.Width(30), style.Height(30), style.Radius(15), style.Background(style.Palette.Accent), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
								ui.Icon(iconCheck).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.AccentText))
							})
						} else if len(checked) > 0 {
							ui.Box().Style(style.Width(30), style.Height(30), style.Radius(15), style.Background(style.Palette.Surface), style.BorderWidth(1.5), style.BorderColor(withAlpha(style.Palette.Border, 0.85)))
						} else {
							a.renderSenderAvatar(peerForAvatar, 30)
						}
					})
					chkTap.OnClick(func() {
						a.ToggleMailChecked(origIdx, c.Modifiers()&ui.Shift != 0)
						a.notifyUI()
					})

					// Clean 3-tier row: Sender + Meta, unobstructed Subject, Snippet + quiet tags.
					hasFocusRead := a.navID == "focus" && m.ID == a.selectedID && a.focusReadIDs[m.ID] && !m.Unread && !m.Flagged
					hasWaiting := a.waitingReplyIDs[m.ID]
					hasSnooze := m.SnoozedUntil > nowUnix
					hasFolder := crossFolder && m.Folder != ""
					triageCol := a.triageColumnFor(m.ID)
					hasTags := hasSnooze || hasFocusRead || hasWaiting || hasFolder || triageCol != ""
					row := ui.Column().Key("mail-body-"+m.ID).Style(style.Grow(1), style.MinWidth(0), style.Padding(9, 10, 9, 6), style.Gap(3)).Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
							if m.Unread {
								statusDot(style.Palette.Accent, 6)
							}
							peerLabel := shortSender(m.From)
							if outboundView {
								if len(m.To) > 0 {
									peerLabel = a.tr("An: ", "To: ") + shortSender(strings.Join(m.To, ", "))
								} else {
									peerLabel = a.tr("(Kein Empfänger)", "(No recipient)")
								}
							}
							st := ui.Text(peerLabel).Style(style.FontSize(12), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
							if m.Unread {
								st.Style(style.FontWeight(style.Bold))
							} else {
								st.Style(style.TextColor(style.Palette.TextMuted))
							}
							if m.Flagged {
								if !a.readOnly {
									sTip := a.tr("Markierung entfernen (s)", "Remove star (s)")
									sb := ui.ButtonBase().Key("row-star-"+m.ID).Style(style.Padding(2), style.Radius(4), style.NoShrink(true)).Label(sTip).Tooltip(sTip)
									sb.Children(func() {
										ui.Icon(iconStarFilled).Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.Warning))
									})
									sb.OnClick(func() {
										defer a.notifyUI()
										flagVal := false
										a.PerformMessageAction(context.Background(), m.ID, backend.MessageActionsRequest{Flagged: &flagVal}, a.tr("Markierung aktualisiert", "Star updated"))
									})
								} else {
									ui.Icon(iconStarFilled).Style(style.Width(11), style.Height(11), style.TextColor(style.Palette.Warning), style.NoShrink(true))
								}
							}
							if m.HasAttachments {
								ui.Icon(iconPaperclip).Style(style.Width(11), style.Height(11), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
							}
							if m.ThreadCount > 1 {
								threadBadge(m.ThreadCount)
							}
							ui.Text(formatRelTimeLang(m.Date, a.uiLang())).Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
						})
						subj := m.Subject
						if subj == "" {
							subj = a.tr("(Kein Betreff)", "(No Subject)")
						}
						subTxt := ui.Text(subj).Style(style.FontSize(13), style.Width(style.Fill), style.MinWidth(0), style.SingleLine(true))
						if m.Unread {
							subTxt.Style(style.FontWeight(style.Bold))
						} else {
							subTxt.Style(style.TextColor(withAlpha(style.Palette.Text, 0.90)))
						}
						if (showSnippet && m.Snippet != "") || hasTags {
							ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Align(style.Center)).Children(func() {
								if showSnippet && m.Snippet != "" {
									ui.Text(m.Snippet).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
								} else {
									ui.Spacer()
								}
								if hasSnooze {
									miniTag(formatSnoozeWake(m.SnoozedUntil, a.uiLang()), style.Palette.Accent, withAlpha(style.Palette.Accent, 0.14))
								}
								if hasFocusRead {
									miniTag(a.tr("Gelesen", "Read"), style.Palette.TextMuted, withAlpha(style.Palette.TextMuted, 0.14))
								}
								if hasWaiting {
									miniTag(a.tr("Wartet", "Waiting"), style.Palette.Warning, withAlpha(style.Palette.Warning, 0.16))
								}
								if hasFolder {
									acc := ""
									if crossAccount && m.AccountID != "" {
										acc = a.accountShortLabel(m.AccountID)
									}
									tag := compactLocationTag(m.Folder, acc)
									miniTag(tag, style.Palette.TextMuted, withAlpha(style.Palette.TextMuted, 0.12))
								}
								if triageCol != "" {
									miniTag(strings.ToUpper(triageCol), style.Palette.Accent, withAlpha(style.Palette.Accent, 0.14))
								}
							})
						}
					})
					// Dragging the row onto a sidebar folder moves it (or the checked selection).
					if !a.readOnly {
						dragging := ui.NewSignal(false)
						row.Drag(a.rowDragValue(m)).OnDragging(func(d bool) {
							dragging.Set(d)
						}).Style(style.Opacity(func() float32 {
							if dragging.Get() {
								return 0.5
							}
							return 1
						}))
					}
					row.OnClick(func() {
						mods := c.Modifiers()
						if mods&(ui.Cmd|ui.Ctrl|ui.Shift) != 0 {
							a.ToggleMailChecked(origIdx, mods&ui.Shift != 0)
							a.notifyUI()
						} else {
							a.SelectMessage(context.Background(), m.ID)
						}
					})
				})
			}).Select(selKey).SelectionColor(withAlpha(style.Palette.Accent, selAlpha)).NearEnd(15).EndReached(func(int) {
				a.loadMoreMessages(context.Background())
			}).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Padding(4, 6))
			visibleIDs := make([]string, len(visibleIdx))
			for i, origIdx := range visibleIdx {
				if origIdx >= 0 && origIdx < len(a.messages) {
					visibleIDs[i] = a.messages[origIdx].ID
				}
			}
			listEl.Key("mail-list")
			a.mailList.anchor.bind(&a.mailList.scroll, listEl.Element, listEl.Valid, listEl.Visible, listEl.ScrollTo, visibleIDs)
			a.mailList.scrollTo = func(i int) {
				if i >= 0 && i < len(visibleIdx) {
					listEl.ScrollTo(i, style.Center)
				}
			}
			listEl.OnChange(func() {
				if id := selKey.Peek(); id != "" && id != a.selectedID {
					a.SelectMessage(context.Background(), id)
				}
			})
		})
	}, func() {
		a.renderMessageInspector()
	}).Style(style.Width(style.Fill), style.Height(style.Fill))
}

// firstLoadPending reports whether the very first refresh after launch is still running, so an
// empty list means "not loaded yet" rather than "nothing here" (UI thread).
func (a *App) firstLoadPending() bool {
	return a.loading && a.lastSync.IsZero() && len(a.messages) == 0
}

// renderStartupLoading fills the main view while the first accounts/mails are being loaded, so a
// slow start does not look like a missing setup. If the account list failed, it offers a retry
// instead of the onboarding card.
func (a *App) renderStartupLoading() {
	ui.Column().Key("startup-loading").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(28), style.Gap(10)).Children(func() {
		failed := !a.refreshing && !a.accountsLoaded
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !failed {
			ui.Spinner()
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.accountsLoaded {
			ui.Text(a.tr("Lade Nachrichten…", "Loading messages…")).Style(style.FontSize(15), style.FontWeight(style.Bold))
		} else {
			ui.Text(a.tr("MailCove lädt deine Konten…", "MailCove is loading your accounts…")).Style(style.FontSize(15), style.FontWeight(style.Bold))
		}
		if !failed {
			return
		}
		ui.Text(a.tr(
			"Die Kontenliste konnte nicht geladen werden. Deine Einrichtung ist nicht verloren.",
			"The account list could not be loaded. Your setup is not lost.",
		)).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
		msg := a.lastLoadWarning
		if msg == "" {
			msg = a.lastError
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if msg != "" {
			ui.Text(msg).Style(style.FontSize(11.5), style.TextColor(style.Palette.Danger))
		}
		ui.PrimaryButton(a.tr("Erneut versuchen", "Try again")).Key("startup-retry").Style(style.MinHeight(44)).OnClick(func() {
			a.RefreshAll(context.Background())
		})
	})
}

func (a *App) renderOfflineBanner() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(28), style.Gap(10)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.lastError == "" {
			ui.Spinner()
		}
		ui.Text(a.tr("Mail-Engine startet…", "Starting mail engine…")).Style(style.FontSize(15), style.FontWeight(style.Bold))
		ui.Text(a.tr(
			"MailCove verbindet sich lokal mit der IMAP/SMTP-Engine. Falls ein Fehler auftritt, prüfe deine Kontoeinstellungen.",
			"MailCove is connecting to the local IMAP/SMTP engine. If an error occurs, check your account settings.",
		)).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.lastError != "" {
			ui.Text(a.lastError).Style(style.FontSize(11.5), style.TextColor(style.Palette.Danger))
		}
		ui.PrimaryButton(a.tr("Verbindung prüfen", "Check Connection")).Key("retry-conn").OnClick(func() {
			a.RefreshAll(context.Background())
		})
	})
}

func (a *App) renderMessageInspector() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.selSum.open {
			// The AI summary of the checked mails sits on top of the reading pane.
			ui.ScrollView().Key("selsum-pane").TrackScroll(a.scrollState("selsum-pane")).Style(style.Width(style.Fill), style.MaxHeight(420), style.NoShrink(true)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(12, 12, 0, 12)).Children(func() {
					a.renderSelectionSummaryCard()
				})
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.selectedMsg == nil && a.selectedID != "" {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(28), style.Gap(8)).Children(func() {
				if a.inspectorError != "" {
					ui.Text(a.inspectorError).Style(style.FontSize(12.5), style.TextColor(style.Palette.Danger))
					return
				}
				ui.Spinner()
				ui.Text(a.tr("Lade Mail…", "Loading email…")).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
			})
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.selectedMsg == nil {
			emptyStateView(iconMail,
				a.tr("Keine Mail ausgewählt", "No Email Selected"),
				a.tr(
					"Wähle links eine Nachricht aus, um Details, KI-Zusammenfassung, Antwort-Entwurf, Termin- oder Kontakterkennung zu starten.",
					"Select an email on the left to view details or trigger AI summary, reply draft, event, or contact extraction.",
				),
				func() {
					ui.Row().Style(style.Gap(14), style.Wrap(true), style.Align(style.Center), style.Padding(6, 0, 0, 0)).Children(func() {
						keycapHint("j/k", a.tr("Auswählen", "Select"))
						keycapHint("c", a.tr("Verfassen", "Compose"))
						keycapHint("⌘K", a.tr("Befehle", "Commands"))
					})
				})
			return
		}
		msg := a.selectedMsg
		if a.preview.msgID != msg.ID {
			a.syncPreviewForMessage(msg)
		}

		renderMailPane := func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				// Sticky clean action bar above scroll area
				ui.Row().Key("insp-action-bar").Style(style.Width(style.Fill), style.Padding(7, 16), style.Gap(5), style.Wrap(true), style.Align(style.Center), style.Background(style.Palette.
					Surface), style.BorderColor(style.Palette.
					Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).Children(func() {
					if a.isDraftsMessage(msg) {
						// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
						iconLabelBtn("", iconPen, a.tr("Entwurf weiterbearbeiten", "Edit Draft"), true, a.tr("Gespeicherten Entwurf im Editor öffnen", "Open saved draft in compose editor")).OnClick(func() {
							a.OpenComposeFromDraft(msg)
						})
						ui.Box().Style(style.Width(1), style.Height(18), style.Background(style.Palette.Border), style.Margin(0, 2))
					}
					// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
					iconBtn("", iconReply, a.tr("Antworten (r)", "Reply (r)"), style.Color{}, false).OnClick(func() {
						a.OpenComposeReply(msg, a.inspectorDraft)
					})
					// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
					iconBtn("", iconReplyAll, a.tr("Allen antworten (a)", "Reply All (a)"), style.Color{}, false).OnClick(func() {
						a.OpenComposeReplyAll(msg, a.inspectorDraft)
					})
					// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
					iconBtn("", iconForward, a.tr("Weiterleiten (f)", "Forward (f)"), style.Color{}, false).OnClick(func() {
						a.OpenComposeForward(msg)
					})
					ui.Box().Style(style.Width(1), style.Height(18), style.Background(style.Palette.Border), style.Margin(0, 2))
					roTip := a.tr("Im Read-Only-Modus deaktiviert (Einstellungen → Konten)", "Disabled in read-only mode (Settings → Accounts)")
					archTip := a.tr("Archivieren (e)", "Archive (e)")
					if a.readOnly {
						archTip = roTip
					}
					archBtn := iconBtn("insp-arch", iconArchive, archTip, style.Color{}, false)
					if a.readOnly {
						archBtn.Disabled(true)
					} else {
						archBtn.OnClick(func() {
							defer a.notifyUI()
							a.performMessageAction(context.Background(), msg.ID, backend.MessageActionsRequest{Archive: true}, a.tr("Archiviert", "Archived"), a.neighborAfterRemoval(msg.ID))
						})
					}
					if !a.readOnly {
						snoozeClr := style.Color{}
						snoozeActive := msg.SnoozedUntil > time.Now().Unix()
						if snoozeActive {
							snoozeClr = style.Palette.Accent
						}
						snzBtn := iconBtn("insp-snz", iconClock, a.tr("Zurückstellen", "Snooze"), snoozeClr, snoozeActive)
						snzSig := a.watchedBoolSig(&a.actSnoozeOpen, true)
						snzBtn.OnClick(func() {
							next := !snzSig.Peek()
							a.actSnoozeOpen = next
							snzSig.Set(next)
						})
						ui.Popover(snzBtn, snzSig, func(panel ui.Element) {
							a.renderSnoozeMenuContent(msg.ID, msg.SnoozedUntil, func() {
								a.actSnoozeOpen = false
								snzSig.Set(false)
							})
						})
					}
					moveTip := a.tr("Verschieben nach… (v)", "Move to… (v)")
					if a.readOnly {
						moveTip = roTip
					}
					moveBtn := iconBtn("insp-move", iconFolderInput, moveTip, style.Color{}, false)
					if a.readOnly {
						moveBtn.Disabled(true)
					} else {
						moveBtn.OnClick(func() {
							a.OpenMovePicker()
							a.notifyUI()
						})
					}
					trashTip := a.tr("In Papierkorb verschieben (d)", "Move to Trash (d)")
					if a.isTrashFolder(msg.FolderID) {
						trashTip = a.tr("Endgültig löschen (d)", "Delete permanently (d)")
					}
					if a.readOnly {
						trashTip = roTip
					}
					trashBtn := iconBtn("insp-trash", iconTrash, trashTip, style.Palette.Danger, false)
					if a.readOnly {
						trashBtn.Disabled(true)
					} else {
						trashBtn.OnClick(func() {
							a.trashMails(context.Background(), nil, msg.ID)
							a.notifyUI()
						})
					}
					starIcon := iconStar
					starTip := a.tr("Mit Stern markieren", "Add star") + " (s)"
					starClr := style.Color{}
					targetFlag := true
					if msg.Flagged {
						starIcon = iconStarFilled
						starTip = a.tr("Markierung entfernen", "Remove star") + " (s)"
						starClr = style.Palette.Warning
						targetFlag = false
					}
					if a.readOnly {
						starTip = roTip
					}
					starBtn := iconBtn("insp-star", starIcon, starTip, starClr, msg.Flagged)
					if a.readOnly {
						starBtn.Disabled(true)
					} else {
						starBtn.OnClick(func() {
							defer a.notifyUI()
							a.PerformMessageAction(context.Background(), msg.ID, backend.MessageActionsRequest{Flagged: &targetFlag}, a.tr("Markierung aktualisiert", "Star updated"))
						})
					}
					if a.isDirectMode() && !a.readOnly && a.isJunkMessage(msg) {
						iconLabelBtn("insp-not-spam", iconCheck, a.tr("Kein Spam", "Not Spam"), false, a.tr("Aus Spam-Ordner zurück in den Posteingang verschieben", "Move out of Spam back to Inbox")).OnClick(func() {
							defer a.notifyUI()
							a.MarkMailNotSpam(context.Background(), msg.ID)
						})
					}

					ui.Spacer()

					ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
						if a.preview.open {
							togglePillBtn("insp-preview", iconLink, a.tr("Web-Vorschau", "Web Preview"), true, a.tr("Eingebettete Browser-Vorschau schließen", "Close embedded browser preview")).OnClick(func() {
								a.ToggleWebPreview()
								a.notifyUI()
							})
						}

						iconLabelBtn("insp-sum", iconSparkles, a.tr("Zusammenfassen", "Summarize"), false, a.tr("Thread per KI zusammenfassen", "Summarize thread with AI")).Style(style.Padding(4, 9)).OnClick(func() {
							defer a.notifyUI()
							a.RunInspectorAI(context.Background(), "summarize")
						})
						iconBtn("insp-tr", iconGlobe, a.tr("Übersetzen", "Translate"), style.Color{}, false).OnClick(func() {
							defer a.notifyUI()
							a.RunInspectorAI(context.Background(), "translate")
						})

						iconLabelBtn("insp-ai-menu", iconSparkles, a.tr("KI ▾", "AI ▾"), false, a.tr("KI-Aktionen für diese Mail (Zusammenfassen, Übersetzen, Antwort-Entwurf, Termin, Kontakte)", "AI actions for this email (Summarize, Translate, Draft reply, Event, Contacts)")).PopoverMenuButton(func(m *ui.Menu) {
							m.Item(a.tr("Zusammenfassen", "Summarize")).OnClick(func() {
								defer a.notifyUI()
								a.RunInspectorAI(context.Background(), "summarize")
							})
							m.Item(a.tr("Übersetzen", "Translate")).OnClick(func() {
								defer a.notifyUI()
								a.RunInspectorAI(context.Background(), "translate")
							})
							m.Item(a.tr("Antwort-Entwurf erstellen", "Draft reply")).OnClick(func() {
								defer a.notifyUI()
								a.RunInspectorAI(context.Background(), "draft_reply")
							})
							m.Item(a.tr("Termin erkennen", "Extract event")).OnClick(func() {
								defer a.notifyUI()
								a.RunInspectorAI(context.Background(), "extract_events")
							})
							m.Item(a.tr("Kontakte erkennen", "Extract contacts")).OnClick(func() {
								defer a.notifyUI()
								a.RunInspectorAI(context.Background(), "extract_contacts")
							})
							m.Separator()
							m.Item(a.tr("Im KI-Assistent fragen…", "Ask AI Assistant…")).Shortcut(ui.Cmd, ui.KeyJ).OnClick(func() {
								a.showCopilot = true
								a.persistLayoutPrefs()
								a.SendCopilotPrompt(context.Background(), a.tr(
									"Fasse die aktuell ausgewählte Mail zusammen und schlage die nächste sinnvolle Aktion oder einen Antwort-Entwurf vor.",
									"Summarize the currently selected email and suggest the next best action or reply draft.",
								))
								a.notifyUI()
							})
						})

						iconBtn("insp-more", iconDots, a.tr("Weitere Aktionen", "More actions"), style.Color{}, false).PopoverMenuButton(func(m *ui.Menu) {
							readLbl := a.tr("Als gelesen markieren", "Mark as read")
							targetRead := true
							if !msg.Unread {
								readLbl = a.tr("Als ungelesen markieren", "Mark as unread")
								targetRead = false
							}
							m.Item(readLbl).OnClick(func() {
								defer a.notifyUI()
								a.PerformMessageAction(context.Background(), msg.ID, backend.MessageActionsRequest{Read: &targetRead}, a.tr("Lesestatus aktualisiert", "Read status updated"))
							})
							if !a.readOnly && a.isDirectMode() && !a.isJunkMessage(msg) {
								m.Item(a.tr("Als Spam markieren", "Mark as Spam")).OnClick(func() {
									defer a.notifyUI()
									a.MarkMailSpam(context.Background(), msg.ID)
								})
							}
							if unsubHTTPS, unsubMailto, _ := parseUnsubscribeTargets(msg); unsubHTTPS != "" || unsubMailto != "" {
								m.Item(a.tr("Vom Newsletter abmelden", "Unsubscribe from newsletter")).OnClick(func() {
									a.PerformUnsubscribe(context.Background(), msg)
								})
							}
							m.Separator()
							prevLbl := a.tr("Web-Vorschau ein/aus", "Toggle Web Preview")
							if len(a.preview.links) > 0 && !a.preview.open {
								prevLbl = fmt.Sprintf("%s (%d)", a.tr("Web-Vorschau öffnen", "Open Web Preview"), len(a.preview.links))
							}
							m.Item(prevLbl).Checked(a.preview.open).OnClick(func() {
								a.ToggleWebPreview()
								a.notifyUI()
							})
							m.Item(a.tr("Filterregel erstellen…", "Create filter rule…")).OnClick(func() {
								a.OpenQuickRuleWizard()
								a.notifyUI()
							})
							m.Separator()
							m.Item(a.tr("Mail inkl. Bildern kopieren", "Copy email with images")).OnClick(func() {
								defer a.notifyUI()
								a.CopyMessageWithImages(context.Background(), msg)
							})
							m.Item(a.tr("Drucken", "Print")).Shortcut(ui.Cmd, ui.KeyP).OnClick(func() {
								defer a.notifyUI()
								a.PrintSelectedMessage(context.Background())
							})
							if a.isDirectMode() {
								m.Item(a.tr("Als .eml speichern", "Save as .eml")).OnClick(func() {
									a.SaveSelectedMessageEML(context.Background())
								})
							}
							m.Submenu(a.tr("Unterhaltung öffnen in", "Open conversation in"), func(sm *ui.Menu) {
								sm.Item(a.tr("Claude Code (Terminal)", "Claude Code (terminal)")).OnClick(func() {
									a.OpenConversationIn(context.Background(), msg, handoffClaudeCode)
								})
								sm.Item(a.tr("Antigravity (App)", "Antigravity (app)")).OnClick(func() {
									a.OpenConversationIn(context.Background(), msg, handoffAntigravity)
								})
								sm.Item(a.tr("Antigravity-Agent (Terminal)", "Antigravity agent (terminal)")).OnClick(func() {
									a.OpenConversationIn(context.Background(), msg, handoffAgy)
								})
								sm.Item(a.tr("Claude (App, über Zwischenablage)", "Claude (app, via clipboard)")).OnClick(func() {
									a.OpenConversationIn(context.Background(), msg, handoffClaudeApp)
								})
								sm.Separator()
								sm.Item(a.tr("Als Markdown kopieren", "Copy as Markdown")).OnClick(func() {
									a.OpenConversationIn(context.Background(), msg, handoffCopy)
								})
							})
						})
					})
				})

				ui.ScrollView().Key("insp-scroll").TrackScroll(ensureScroll(&a.widgets.inspectorScroll)).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(20, 24), style.Gap(14)).Children(func() {
						// Calm Reader Header with sender avatar + privacy/tracker pill
						ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
							subj := msg.Subject
							if subj == "" {
								subj = a.tr("(Kein Betreff)", "(No Subject)")
							}
							ui.Text(subj).Style(style.FontSize(19), style.FontWeight(style.Bold)).Selectable()
							ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
								a.renderSenderAvatar(msg.From, 36)
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
									senderName := strings.TrimSpace(shortSender(msg.From))
									senderEmail := strings.TrimSpace(extractSenderEmail(msg.From))
									ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
										if senderName != "" && senderEmail != "" && !strings.EqualFold(senderName, senderEmail) {
											ui.Text(senderName).Style(style.FontSize(13), style.FontWeight(style.Bold)).Selectable()
											ui.Text("<"+senderEmail+">").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0)).Selectable()
										} else {
											ui.Text(msg.From).Style(style.FontSize(13), style.FontWeight(style.Bold), style.SingleLine(true), style.Grow(1), style.MinWidth(0)).Selectable()
										}
										ui.Text(formatDateTimeLang(msg.Date, a.uiLang())).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
									})
									if len(msg.To) > 0 {
										ui.Text(a.tr("An: ", "To: ")+strings.Join(msg.To, ", ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted)).Selectable()
									}
									if len(msg.CC) > 0 {
										ui.Text("CC: "+strings.Join(msg.CC, ", ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted)).Selectable()
									}
									hasPrivPill := a.readerBody.MsgID == msg.ID && (a.readerBody.TrackingPixels > 0 || a.readerBody.BlockedImages > 0)
									if msg.Folder != "" || msg.SnoozedUntil > time.Now().Unix() || hasPrivPill {
										ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
											if msg.Folder != "" {
												pillBadge(msg.Folder, style.Palette.Surface, style.Palette.TextMuted)
											}
											if msg.SnoozedUntil > time.Now().Unix() {
												pillBadge(a.tr("Bis ", "Until ")+formatSnoozeWake(msg.SnoozedUntil, a.uiLang()), withAlpha(style.Palette.Accent, 0.14), style.Palette.Accent)
											}
											a.renderReaderPrivacyPill(msg)
										})
									}
								})
							})
							if len(msg.Attachments) > 0 {
								ui.Column().Key("insp-hdr-atts").Style(style.Width(style.Fill), style.Padding(4, 0, 0, 0), style.Gap(4)).Children(func() {
									a.renderAttachmentChips(msg)
								})
							}
						})

						a.renderWaitingFollowUpBanner(msg)
						a.renderICSBanner(msg)
						if a.isPhone() || !a.showCopilot {
							a.renderInspectorAIResult(msg)
						}

						ui.Divider()

						// Conversation: newer mails above the open one, older ones below (newest on top).
						newerMails, olderMails := a.conversationSplit(msg)
						a.renderConversationGroup("newer", a.trf("Neuere Mails in dieser Unterhaltung (%d)", "Newer emails in this conversation (%d)", len(newerMails)), newerMails)

						// Body
						a.renderMailBody(msg)

						// Inline Quick-Reply Card directly below body
						a.renderInlineQuickReplyCard(msg)

						a.renderConversationGroup("older", a.trf("Frühere Mails in dieser Unterhaltung (%d)", "Earlier emails in this conversation (%d)", len(olderMails)), olderMails)
					})
				})
			})
		}

		if !a.preview.open {
			renderMailPane()
			return
		}
		a.preview.splitPct = clampPreviewSplitPct(a.preview.splitPct)
		if a.preview.layout == "bottom" {
			ui.SplitVerticalPercent(a.splitSig(&a.preview.splitPct), renderMailPane, func() {
				a.renderWebPreviewPane()
			}).Key("insp-prev-vsplit").
				Style(style.Width(style.Fill), style.Height(style.Fill))
		} else {
			ui.SplitPercent(a.splitSig(&a.preview.splitPct), renderMailPane, func() {
				a.renderWebPreviewPane()
			}).Key("insp-prev-hsplit").
				Style(style.Width(style.Fill), style.Height(style.Fill))
		}
	})
}

// defaultICSTargetCalendar picks the best writable calendar label for an .ics invitation:
// 1. The calendar the event is already in (if writable),
// 2. A writable calendar matching the receiving mail account's email or domain,
// 3. The last calendar manually chosen by the user for an .ics invite,
// 4. The first non-local synced writable calendar (e.g. Google Calendar / CalDAV),
// 5. Fallback to the first available writable calendar.
func (a *App) defaultICSTargetCalendar(msg *backend.MessageDetail) string {
	if len(a.eventCalLabels) == 0 {
		return ""
	}
	if msg != nil && msg.ICSInvite != nil {
		if inCal := strings.TrimSpace(msg.ICSInvite.InCalendarName); inCal != "" {
			if _, ok := a.eventCalByLabel[inCal]; ok {
				return inCal
			}
		}
	}
	if msg != nil {
		var hints []string
		for _, acc := range a.accounts {
			if acc.ID == msg.AccountID {
				for _, id := range acc.Identities {
					if em := strings.ToLower(strings.TrimSpace(id.Email)); em != "" {
						hints = append(hints, em)
					}
				}
				if nm := strings.ToLower(strings.TrimSpace(acc.Name)); strings.Contains(nm, "@") {
					hints = append(hints, nm)
				}
				break
			}
		}
		for _, addr := range msg.To {
			if em := strings.ToLower(strings.TrimSpace(addr)); em != "" {
				hints = append(hints, em)
			}
		}
		genericDomains := map[string]bool{
			"gmail": true, "googlemail": true, "gmx": true, "web": true,
			"icloud": true, "me": true, "outlook": true, "hotmail": true,
			"live": true, "yahoo": true, "posteo": true, "mailbox": true,
			"proton": true, "protonmail": true, "t-online": true,
		}
		for _, raw := range hints {
			em := raw
			if lt := strings.IndexByte(em, '<'); lt >= 0 {
				if gt := strings.IndexByte(em[lt+1:], '>'); gt >= 0 {
					em = strings.TrimSpace(em[lt+1 : lt+1+gt])
				}
			}
			domBase := ""
			if at := strings.LastIndexByte(em, '@'); at >= 0 && at+1 < len(em) {
				dom := em[at+1:]
				if dot := strings.IndexByte(dom, '.'); dot > 0 {
					domBase = dom[:dot]
				} else {
					domBase = dom
				}
				if len(domBase) < 3 || genericDomains[domBase] {
					domBase = ""
				}
			}
			for _, cal := range a.calendars {
				if cal.ReadOnly {
					continue
				}
				if _, ok := a.eventCalByLabel[cal.Name]; !ok {
					continue
				}
				lowName := strings.ToLower(cal.Name)
				lowID := strings.ToLower(cal.ID)
				if (em != "" && (strings.Contains(lowName, em) || strings.Contains(lowID, em))) ||
					(domBase != "" && strings.Contains(lowName, domBase)) {
					return cal.Name
				}
			}
		}
	}
	if a.icsLastCalLabel != "" {
		if _, ok := a.eventCalByLabel[a.icsLastCalLabel]; ok {
			return a.icsLastCalLabel
		}
	}
	for _, cal := range a.calendars {
		if cal.ReadOnly || cal.ID == mailengine.LocalCalendarID {
			continue
		}
		if _, ok := a.eventCalByLabel[cal.Name]; ok {
			return cal.Name
		}
	}
	return a.eventCalLabels[0]
}

// renderICSBanner shows a calendar invitation in a mail with its answers (desktop and phone).
func (a *App) renderICSBanner(msg *backend.MessageDetail) {
	c := ui.Current()
	t := currentTheme(c)
	// .ics Calendar Invitation Banner (RSVP Accept/Tentative/Decline + 1-click import, 0 AI tokens)
	if msg.HasICS && msg.ICSInvite != nil && (msg.ICSInvite.Method == "REPLY" || msg.ICSInvite.Method == "CANCEL") {
		a.renderICSNoticeBanner(msg.ICSInvite)
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if msg.HasICS {
		status := ""
		inCal := ""
		if msg.ICSInvite != nil {
			status = strings.TrimSpace(msg.ICSInvite.ResponseStatus)
			inCal = strings.TrimSpace(msg.ICSInvite.InCalendarName)
		}

		bannerTint := style.Palette.Accent
		badgeText := ""
		badgeFg := style.Palette.Accent
		badgeBg := withAlpha(style.Palette.Accent, 0.16)
		switch status {
		case "accepted":
			bannerTint = style.Palette.Success
			badgeText = a.tr("✓ Zugesagt", "✓ Accepted")
			badgeFg = style.Palette.Success
			badgeBg = withAlpha(style.Palette.Success, 0.18)
		case "tentative":
			bannerTint = style.Palette.Warning
			badgeText = a.tr("? Vorläufig", "? Tentative")
			badgeFg = style.Palette.Warning
			badgeBg = withAlpha(style.Palette.Warning, 0.20)
		case "declined":
			bannerTint = style.Palette.Danger
			badgeText = a.tr("✕ Abgesagt", "✕ Declined")
			badgeFg = style.Palette.Danger
			badgeBg = withAlpha(style.Palette.Danger, 0.18)
		case "needsAction":
			badgeText = a.tr("Antwort offen", "Pending")
			badgeFg = style.Palette.Accent
			badgeBg = withAlpha(style.Palette.Accent, 0.16)
		case "imported":
			badgeText = a.tr("✓ Im Kalender", "✓ In Calendar")
			badgeFg = style.Palette.Success
			badgeBg = withAlpha(style.Palette.Success, 0.16)
		}
		if badgeText != "" && inCal != "" && status != "declined" {
			badgeText += " · " + inCal
		}

		ui.Column().Key("ics-banner").Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(withAlpha(bannerTint, 0.10)), style.BorderWidth(1), style.BorderColor(withAlpha(bannerTint, 0.45)), style.Gap(8)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Icon(iconCal).Style(style.Width(18), style.Height(18), style.TextColor(bannerTint), style.NoShrink(true))
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					invTitle := a.tr("Termineinladung (.ics)", "Calendar Invitation (.ics)")
					if msg.ICSInvite != nil && msg.ICSInvite.Title != "" {
						invTitle = msg.ICSInvite.Title
					}
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
						ui.Text(invTitle).Style(style.FontSize(12.5), style.FontWeight(style.Bold)).Selectable()
						if badgeText != "" {
							pillBadge(badgeText, badgeBg, badgeFg)
						}
						if msg.ICSInvite != nil && status != "declined" && !msg.ICSInvite.AllDay && msg.ICSInvite.Start != "" && msg.ICSInvite.End != "" {
							if fbText, fbBg, fbFg, ok := a.inviteFreeBusyBadge(*msg.ICSInvite, t); ok {
								pillBadge(fbText, fbBg, fbFg)
							}
						}
					})
					if msg.ICSInvite != nil {
						var parts []string
						if when := formatInviteWhenLang(msg.ICSInvite.AllDay, msg.ICSInvite.Start, msg.ICSInvite.End, a.uiLang()); when != "" {
							parts = append(parts, when)
						}
						if msg.ICSInvite.Location != "" {
							parts = append(parts, msg.ICSInvite.Location)
						}
						if msg.ICSInvite.Organizer != "" {
							parts = append(parts, a.tr("Organisator: ", "Organizer: ")+msg.ICSInvite.Organizer)
						}
						if len(parts) > 0 {
							ui.Text(strings.Join(parts, " · ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted)).Selectable()
						}
						if inv := msg.ICSInvite; len(inv.Attendees) > 0 {
							a.renderAttendees("ics-att-"+msg.ID, inv.Attendees, status, !inv.AttendeesFromMail)
							if inv.AttendeesFromMail {
								ui.Text(a.tr("Die Einladung nennt keine Teilnehmer – das sind die Empfänger der Mail.", "The invitation names no attendees – these are the mail's recipients.")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
							}
						}
					}
				})
				if msg.ICSInvite != nil {
					if joinURL, joinLabel := a.eventJoinLink(*msg.ICSInvite); joinURL != "" {
						// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
						iconLabelBtn("", iconLink, joinLabel, true, joinURL).OnClick(func() {
							_ = openExternalURL(joinURL)
						})
					}
				}
			})
			if a.isDirectMode() {
				if a.icsTargetMsgID != msg.ID {
					a.icsTargetMsgID = msg.ID
					a.icsTargetCal = a.defaultICSTargetCalendar(msg)
				} else if _, ok := a.eventCalByLabel[a.icsTargetCal]; !ok {
					a.icsTargetCal = a.defaultICSTargetCalendar(msg)
				}
				targetCalID := a.eventCalByLabel[a.icsTargetCal]
				if targetCalID == "" {
					targetCalID = mailengine.LocalCalendarID
				}
				alreadyInSelected := inCal != "" && (a.icsTargetCal == "" || strings.EqualFold(inCal, a.icsTargetCal))

				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
					acceptPrimary := status == "" || status == "needsAction" || status == "imported"
					acceptLabel := a.tr("Zusagen", "Accept")
					if status == "accepted" {
						acceptLabel = a.tr("Zugesagt", "Accepted")
					}
					acceptBtn := iconLabelBtn("ics-accept", iconCheck, acceptLabel, acceptPrimary, a.tr("Einladung annehmen, in den gewählten Kalender übernehmen & Antwort senden", "Accept invitation, add to selected calendar & send RSVP reply"))
					if status == "accepted" {
						acceptBtn.Style(style.Background(withAlpha(style.Palette.Success, 0.22)), style.BorderWidth(1), style.BorderColor(style.Palette.Success), style.TextColor(style.Palette.Success))
					}
					acceptBtn.OnClick(func() {
						a.RespondMailICS(context.Background(), msg.ID, targetCalID, "accepted")
					})

					tentLabel := a.tr("Vielleicht", "Tentative")
					if status == "tentative" {
						tentLabel = a.tr("✓ Vielleicht", "✓ Tentative")
					}
					tentBtn := ui.Button(tentLabel).Key("ics-tentative")
					if status == "tentative" {
						tentBtn.Style(style.Background(withAlpha(style.Palette.Warning, 0.22)), style.BorderWidth(1), style.BorderColor(style.Palette.Warning), style.TextColor(style.Palette.Warning))
					}
					tentBtn.OnClick(func() {
						a.RespondMailICS(context.Background(), msg.ID, targetCalID, "tentative")
					})

					declLabel := a.tr("Absagen", "Decline")
					if status == "declined" {
						declLabel = a.tr("✕ Abgesagt", "✕ Declined")
					}
					declBtn := ui.Button(declLabel).Key("ics-decline").Style(style.TextColor(style.Palette.Danger))
					if status == "declined" {
						declBtn.Style(style.Background(withAlpha(style.Palette.Danger, 0.22)), style.BorderWidth(1), style.BorderColor(style.Palette.Danger))
					}
					declBtn.OnClick(func() {
						a.RespondMailICS(context.Background(), msg.ID, targetCalID, "declined")
					})
					if len(a.eventCalLabels) > 1 {
						ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
							ui.Text(a.tr("Kalender:", "Calendar:")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
							a.selectBox(&a.icsTargetCal, a.eventCalLabels, func(v string) {
								a.icsLastCalLabel = v
							}).Key("ics-cal-sel").Style(style.MinWidth(140))
						})
					}
					if !alreadyInSelected {
						ui.Spacer()
						// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
						iconLabelBtn("", iconCalPlus, a.tr("Nur übernehmen", "Import Only"), false, a.tr("Termin ohne E-Mail-Antwort in den gewählten Kalender übernehmen", "Import event into selected calendar without sending RSVP")).OnClick(func() {
							a.ImportMailICS(context.Background(), msg.ID, targetCalID)
						})
					}
				})
			}
		})
	}

}

// renderInspectorAIResult shows the result of an AI action on the open mail (desktop and phone).
func (a *App) renderInspectorAIResult(msg *backend.MessageDetail) {
	// AI Result Card (rendered natively via markdown.View)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.hasInspectorAIContent() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(14), style.Radius(10), style.BorderWidth(1), style.BorderColor(style.Palette.Accent), style.Background(style.Palette.Surface), style.Gap(10)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Icon(iconSparkles).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.Accent))
				ui.Text(a.tr("KI-Analyse", "AI Analysis")+" ("+inspectorModeLabelLang(a.inspectorMode, a.uiLang())+")").Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent), style.Grow(1))
				if a.inspectorLoading {
					ui.Spinner()
				}
				// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
				iconBtn("", iconX, a.tr("Schließen", "Close"), style.Palette.TextMuted, false).Style(style.Padding(3, 5)).OnClick(func() {
					defer a.notifyUI()
					a.clearInspectorAI()
				})
			})
			if a.inspectorError != "" {
				ui.Text(a.inspectorError).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
			}
			if a.inspectorResult != "" {
				a.widgets.mdInspector.ShareSelection = a.isPhone()
				markdown.View(a.inspectorResult, &a.widgets.mdInspector)
			}
			if len(a.inspectorContacts) > 0 {
				a.renderInspectorContacts()
			}
			if a.inspectorDraft != "" {
				ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
					iconLabelBtn("insp-ai-reply", iconReply, a.tr("In Antworten öffnen", "Open in Reply"), true, a.tr("Entwurf im Antworten-Dialog bearbeiten & senden", "Edit & send draft in Reply modal")).OnClick(func() {
						a.OpenComposeReply(msg, a.inspectorDraft)
						a.notifyUI()
					})
					if !a.readOnly {
						iconLabelBtn("insp-ai-draft", iconCheck, a.tr("Als Entwurf speichern", "Save Draft"), false, a.tr("Im Entwürfe-Ordner speichern", "Save to Drafts folder")).OnClick(func() {
							defer a.notifyUI()
							a.SaveDraft(context.Background(), backend.ComposeRequest{
								AccountID:        msg.AccountID,
								ReplyToMessageID: msg.ID,
								ReplyType:        "reply",
								Body:             a.inspectorDraft,
							}, a.tr("Entwurf im Entwürfe-Ordner gespeichert", "Draft saved to Drafts folder"))
						})
					}
				})
			}
			if f := a.inspectorMove; f != nil && a.inspectorMoveMsgID == msg.ID && !a.readOnly {
				name := f.Name
				if name == "" {
					name = cleanFolderPath(f.Path)
				}
				ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
					// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
					iconLabelBtn("", iconFolderInput, a.tr("Verschieben nach ", "Move to ")+name, false, a.tr("Von der KI vorgeschlagen", "Suggested by AI")).OnClick(func() {
						defer a.notifyUI()
						a.ApplyInspectorMove(context.Background())
					})
				})
			}
			if a.inspectorEvent != nil && !a.readOnly {
				ui.Row().Style(style.Gap(8)).Children(func() {
					// TODO(mygo 1.0): this handler changes a.eventSendInvites, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
					iconLabelBtn("", iconCalPlus, a.tr("Termin übernehmen: ", "Add Event: ")+a.inspectorEvent.Title, true, "").OnClick(func() {
						a.OpenNewEventModal(a.inspectorEvent)
						// The people of the mail are the likely attendees; inviting them stays a
						// choice of its own.
						a.resetEventAttendees(a.mailParticipants(msg))
						a.eventSendInvites = false
					})
				})
			}
		})
	}

}

func formatByteSize(n int64) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", max(0, n))
	}
}

func (a *App) renderAttachmentChips(msg *backend.MessageDetail) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, att := range msg.Attachments {
			attCopy := att
			lbl := fmt.Sprintf("%s (%s)", attCopy.Name, formatByteSize(attCopy.Size))
			if a.isDirectMode() {
				if isPreviewableAttachmentName(attCopy.Name) {
					isImgAtt := isImageAttachmentName(attCopy.Name)
					ui.Row().Key(fmt.Sprintf("att-pair-%d", i)).Style(style.Gap(2), style.Align(style.Center)).Children(func() {
						pvBtn := iconLabelBtn(fmt.Sprintf("att-pv-%d", i), iconBookOpen, lbl, false, a.tr("Anhang direkt in der App ansehen", "Preview attachment in app"))
						if isImgAtt {
							pvBtn.ContextMenu(func(m *ui.Menu) {
								m.Item(a.tr("Bild kopieren", "Copy Image")).OnClick(func() {
									a.CopyAttachmentImage(context.Background(), msg.ID, attCopy.PartName, attCopy.Name)
								})
								m.Item(a.tr("Vorschau öffnen", "Open Preview")).OnClick(func() {
									defer a.notifyUI()
									a.OpenAttachmentPreview(context.Background(), msg.ID, attCopy.PartName, attCopy.Name)
								})
								m.Item(a.tr("Speichern & Öffnen", "Save & Open")).OnClick(func() {
									defer a.notifyUI()
									a.DownloadAndOpenAttachment(context.Background(), msg.ID, attCopy.PartName, attCopy.Name)
								})
							})
						}
						pvBtn.OnClick(func() {
							defer a.notifyUI()
							a.OpenAttachmentPreview(context.Background(), msg.ID, attCopy.PartName, attCopy.Name)
						})
						if a.onSaveCopy != nil {
							// Phones: the private cache is no place to keep it; the user picks one.
							iconBtn(fmt.Sprintf("att-save-%d", i), iconDownload, a.tr("Speichern unter…", "Save to…"), style.Color{}, false).OnClick(func() {
								defer a.notifyUI()
								a.SaveAttachmentCopy(context.Background(), msg.ID, attCopy.PartName, attCopy.Name)
							})
						} else {
							iconBtn(fmt.Sprintf("att-dl-%d", i), iconDownload, a.tr("In ~/Downloads speichern & öffnen", "Save to ~/Downloads & open"), style.Color{}, false).OnClick(func() {
								defer a.notifyUI()
								a.DownloadAndOpenAttachment(context.Background(), msg.ID, attCopy.PartName, attCopy.Name)
							})
						}
					})
				} else {
					iconLabelBtn(fmt.Sprintf("att-dl-%d", i), iconDownload, lbl, false, a.tr("In ~/Downloads speichern & öffnen", "Save to ~/Downloads & open")).OnClick(func() {
						defer a.notifyUI()
						a.DownloadAndOpenAttachment(context.Background(), msg.ID, attCopy.PartName, attCopy.Name)
					})
				}
			} else {
				pillBadge(lbl, style.Palette.Background, style.Palette.Text)
			}
		}
	})
}

// renderAttachments lists the open mail's attachments inline (phone view & compact layouts).
func (a *App) renderAttachments(msg *backend.MessageDetail) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(msg.Attachments) > 0 {
		ui.Column().Style(style.Width(style.Fill), style.Padding(10), style.Radius(8), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Icon(iconPaperclip).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.Accent), style.NoShrink(true))
				ui.Text(a.trf("Anhänge (%d)", "Attachments (%d)", len(msg.Attachments))).Style(style.FontSize(12), style.FontWeight(style.Bold))
			})
			a.renderAttachmentChips(msg)
		})
	}
}

// RenderComposeWindow renders the detached native Compose window on desktop.
func (a *App) RenderComposeWindow() {
	c := ui.Current()
	c.Root().Style(style.Background(style.Palette.Surface))

	type composeRenderKey struct {
		rev uint64
		sz  ui.Size
	}
	ui.DynamicOn(func() composeRenderKey {
		return composeRenderKey{
			rev: a.revSignal().Get(),
			sz:  c.Size().Get(),
		}
	}, func(k composeRenderKey) {
		if a.uiTheme != nil && a.uiTheme.theme != nil {
			c.SetTheme(a.uiTheme.theme)
		}
		if !a.composeOpen {
			// The desktop keeps a prewarmed, hidden compose window (prewarmCompose): nothing to
			// show, and no editor host use that would move its WebView to the main window.
			return
		}
		if a.composeBaseline == "" {
			a.composeBaseline = a.composeSnapshot()
		}
		ui.Shortcut(0, ui.KeyEscape, func() {
			a.TryCloseComposeWindow()
			a.notifyUI()
		})
		if !a.isPhone() {
			ui.Shortcut(ui.Cmd, ui.KeyJ, func() {
				a.composeAIOpen = !a.composeAIOpen
				if a.composeAIOpen {
					a.focusComposeAI = true
				}
				a.notifyUI()
			})
		}
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16), style.Background(style.Palette.Surface), style.Gap(10)).Children(func() {
			a.renderComposeContent(true)
		})
	})
}

func (a *App) renderComposeModal() {
	if a.detachedAuxWindows {
		return
	}

	a.modal(&a.composeOpen, func() {
		modalW := float32(640)
		if a.composeAIOpen && !a.isPhone() {
			modalW = 980
		}
		ui.Column().Style(style.Width(a.modalW(modalW)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10)).Children(func() {
			a.renderComposeContent(false)
		})
	})
}

func (a *App) renderComposeContent(inWindow bool) {
	c := ui.Current()
	a.composeAIHandledEnter = false
	title := a.ComposeWindowTitle()
	if snap := a.composeSnapshot(); snap != a.composePrevSnap {
		if a.composePrevSnap != "" {
			a.composeDirtyAt = time.Now()
		}
		a.composePrevSnap = snap
	}
	a.maybeAutoSaveComposeDraft()
	dragOverSig := ui.NewSignal(false)
	cmpWrap := ui.Column().Key("cmp-wrap").Style(style.Width(style.Fill), style.Gap(8))
	if inWindow {
		cmpWrap.Style(style.Width(style.Fill), style.Height(style.Fill))
	}
	if !a.readOnly {
		cmpWrap.OnFileDragOver(func(over bool) {
			dragOverSig.Set(over)
		})
		cmpWrap.OnFileDrop(func(dropped []string) {
			dragOverSig.Set(false)
			if len(dropped) == 0 || a.readOnly {
				return
			}
			added := 0
			for _, p := range dropped {
				before := len(a.composeAttachments)
				a.addComposeAttachment(p)
				if len(a.composeAttachments) > before {
					added++
				}
			}
			if added > 0 {
				a.toast(a.trf("%d Datei(en) als Anhang hinzugefügt", "%d file(s) attached", added), "success")
			}
			a.notifyUI()
		})
		cmpWrap.Style(style.Dynamic(func() style.Attr {
			if dragOverSig.Get() {
				return style.Of(style.BorderWidth(2), style.BorderColor(style.Palette.Accent), style.Radius(8), style.Padding(4))
			}
			return style.Of()
		}))
	}
	if !a.readOnly && !a.isPhone() {
		ui.Shortcut(ui.Cmd, ui.KeyV, func() {
			if !c.FocusTakesText() {
				a.pasteClipboardIntoCompose(true)
				a.notifyUI()
			}
		})
	}
	cmpWrap.Children(func() {
		ui.Show(dragOverSig, func() {
			ui.Row().Key("cmp-drop-hint").Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(withAlpha(style.Palette.
				Accent, 0.16)), style.BorderWidth(1), style.BorderColor(style.Palette.
				Accent)).Children(func() {
				ui.Icon(iconPaperclip).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.Accent))
				ui.Text(a.tr("Dateien hier ablegen, um sie als Anhang hinzuzufügen", "Drop files here to attach them")).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent))
			})
		})
		if !inWindow {
			a.modalHeader("cmp-x", iconCompose, title, "", nil, func() {
				a.composeOpen = false
				a.notifyUI()
			})
		}
		if a.composeCloseAsk {
			ui.Row().Key("cmp-close-ask").Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(withAlpha(style.Palette.
				Warning, 0.16)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.
				Warning, 0.5))).Children(func() {
				ui.Text(a.tr("Nicht gesendet.", "Not sent.")).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				if !a.readOnly {
					ui.PrimaryButton(a.tr("Als Entwurf speichern", "Save as draft")).Key("cmp-ask-save").OnClick(func() {
						defer a.notifyUI()
						a.SaveDraft(context.Background(), a.buildComposeReq(false), a.composeDraftSavedMsg())
					})
				}
				ui.Button(a.tr("Verwerfen", "Discard")).Key("cmp-ask-discard").OnClick(func() {
					a.discardCompose()
					a.notifyUI()
				})
				ui.Button(a.tr("Weiter schreiben", "Keep writing")).Key("cmp-ask-keep").OnClick(func() {
					a.composeCloseAsk = false
					a.notifyUI()
				})
			})
		}

		leftForm := func() {
			// Sender account / alias identity selector when multiple identities exist
			if choices := a.composeIdentityChoices(); len(choices) > 1 {
				labels := make([]string, 0, len(choices))
				choiceByLabel := make(map[string]composeIdentityChoice, len(choices))
				for _, ch := range choices {
					labels = append(labels, ch.Label)
					choiceByLabel[ch.Label] = ch
				}
				if _, ok := choiceByLabel[a.composeAccountLabel]; !ok && len(choices) > 0 {
					a.composeAccountLabel = choices[0].Label
					a.composeAccountID = choices[0].AccountID
					a.composeIdentityID = choices[0].IdentityID
					a.composeFromEmail = choices[0].Email
					a.composeFromName = choices[0].Name
				}
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(a.tr("Von:", "From:")).Style(style.FontSize(12), style.Width(48), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
					a.selectBox(&a.composeAccountLabel, labels, func(lbl string) {
						oldPlain, _, _ := a.composeSignatureParts(a.composeAccountID, a.composeFromEmail)
						oldSig := stripSignatureDelim(oldPlain)
						ch := choiceByLabel[lbl]
						a.composeAccountID = ch.AccountID
						a.composeIdentityID = ch.IdentityID
						a.composeFromEmail = ch.Email
						a.composeFromName = ch.Name
						newPlain, newHTML, newBelow := a.composeSignatureParts(a.composeAccountID, a.composeFromEmail)
						newSig := stripSignatureDelim(ch.Signature)
						if newSig == "" {
							newSig = stripSignatureDelim(newPlain)
						} else {
							newPlain = ch.Signature
						}
						if oldSig != "" && strings.Contains(a.composeBody, "-- \n"+oldSig) {
							if newSig != "" {
								a.composeBody = strings.Replace(a.composeBody, "-- \n"+oldSig, "-- \n"+newSig, 1)
							} else {
								a.composeBody = strings.Replace(a.composeBody, "\n\n-- \n"+oldSig, "", 1)
								a.composeBody = strings.Replace(a.composeBody, "-- \n"+oldSig, "", 1)
							}
						} else if oldSig == "" && newSig != "" {
							a.composeBody = appendAccountSignature(a.composeBody, newSig)
						}
						if a.composeUsingWYSIWYG() && a.composeEditor.Widget() != nil {
							sigHTML := composeSignatureBlockHTMLFromParts(newPlain, newHTML)
							if newBelow && sigHTML != "" {
								sigHTML = strings.Replace(sigHTML, `data-mdv-sig="1"`, `data-mdv-sig="1" data-mdv-sig-below="1"`, 1)
							}
							a.composeEditor.UpdateSignature(sigHTML)
						}
					}).Key("cmp-from").Style(style.Grow(1))
				})
			}

			// To field + Contacts picker + fine-grained autocomplete suggestions
			ui.Row().Key("cmp-to-row").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				if !a.isPhone() {
					ui.Text(a.tr("An:", "To:")).Style(style.FontSize(12), style.Width(48), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				}
				a.composeRecipientInput("to", a.tr("Empfänger (Komma-getrennt)…", "Recipients (comma-separated)…")).Key("cmp-to").Style(style.Grow(1), style.CaretWidth(2))
				if a.isDirectMode() {
					ui.Button(a.tr("Kontakte…", "Contacts…")).Key("cmp-pick-contacts").Style(style.Padding(5, 9)).OnClick(func() {
						a.composeContactPickerOpen = !a.composeContactPickerOpen
						if a.composeContactPickerOpen && len(a.contacts.list) == 0 {
							a.LoadContacts(context.Background())
						}
						a.notifyUI()
					})
				}
			})
			if a.composeContactPickerOpen {
				a.renderComposeContactPicker()
			}
			a.renderComposeSuggestionRow("to")

			// CC & BCC row + fine-grained autocomplete suggestions
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				if !a.isPhone() {
					ui.Text("CC:").Style(style.FontSize(12), style.Width(48), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				}
				a.composeRecipientInput("cc", a.tr("CC (optional)…", "CC (optional)…")).Key("cmp-cc").Style(style.Grow(1), style.CaretWidth(2))
				a.composeRecipientInput("bcc", a.tr("BCC (optional)…", "BCC (optional)…")).Key("cmp-bcc").Style(style.Grow(1), style.CaretWidth(2))
			})
			a.renderComposeSuggestionRow("cc")
			a.renderComposeSuggestionRow("bcc")

			ui.Row().Key("cmp-sub-row").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				if !a.isPhone() {
					ui.Text(a.tr("Betreff:", "Subject:")).Style(style.FontSize(12), style.Width(48), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				}
				a.textInput(&a.composeSubject).Placeholder(a.tr("Betreff…", "Subject…")).Key("cmp-sub").Style(style.Grow(1), style.CaretWidth(2))
				togglePillBtn("cmp-ai-tog", iconSparkles, a.tr("KI-Hilfe", "AI Assist"), a.composeAIOpen, a.tr("KI-Assistent zum Entwerfen, Verbessern, Übersetzen & Prüfen (⌘J)", "AI assistant to draft, polish, translate & review (⌘J)")).OnClick(func() {
					a.composeAIOpen = !a.composeAIOpen
					if a.composeAIOpen {
						a.focusComposeAI = true
					}
					a.notifyUI()
				})
				tplLabel := a.tr("Vorlagen ▾", "Templates ▾")
				if n := len(a.cfg.App.ComposeTemplates); n > 0 {
					tplLabel = fmt.Sprintf("%s (%d) ▾", a.tr("Vorlagen", "Templates"), n)
				}
				ui.Button(tplLabel).Key("cmp-tpl-btn").Style(style.Padding(5, 9)).OnClick(func() {
					a.composeTplOpen = !a.composeTplOpen
					a.notifyUI()
				})
			})
			if a.isPhone() {
				a.renderComposeAIAssist()
			}
			if a.composeTplOpen {
				ui.Column().Key("cmp-tpl-box").Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
					if len(a.cfg.App.ComposeTemplates) == 0 {
						ui.Text(a.tr("Noch keine Textbausteine gespeichert.", "No templates saved yet.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
					} else {
						for _, tpl := range a.cfg.App.ComposeTemplates {
							tp := tpl
							ui.Row().Key("cmp-tpl-r-"+tp.ID).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
								lbl := tp.Name
								if tp.Subject != "" {
									lbl += " · " + tp.Subject
								}
								ui.Button(lbl).Key("cmp-tpl-ins-"+tp.ID).Style(style.Grow(1), style.Padding(3, 8)).OnClick(func() {
									a.insertComposeTemplate(tp)
									a.notifyUI()
								})
								ui.Button("✕").Key("cmp-tpl-rm-" + tp.ID).Style(style.Padding(2, 6)).OnClick(func() {
									a.deleteComposeTemplate(tp.ID)
									a.notifyUI()
								})
							})
						}
					}
					ui.Divider()
					ui.Row().Key("cmp-tpl-save-row").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
						a.textInput(&a.composeTplName).Placeholder(a.tr("Name für neuen Textbaustein (übernimmt aktuellen Text)…", "Name for new snippet (saves current body)…")).Key("cmp-tpl-name").Style(style.Grow(1))
						ui.Button(a.tr("+ Als Vorlage speichern", "+ Save as template")).Key("cmp-tpl-save").Style(style.Padding(3, 8)).OnClick(func() {
							bodyTxt := extractComposeUserTextOnly(a.composeBody)
							if a.saveNewComposeTemplate(a.composeTplName, a.composeSubject, bodyTxt) {
								a.composeTplName = ""
							}
							a.notifyUI()
						})
					})
				})
			}
			if a.composeUsingWYSIWYG() {
				if a.composeEditor.Widget() == nil {
					_ = a.composeEditor.Ensure()
				}
				if w := a.composeEditor.Widget(); w != nil {
					if a.composeEditorLoadedGen != a.composeEditorGen {
						if err := a.composeEditor.LoadContent(a.composeBodyHTML, a.composeThemePalette(), a.uiLang()); err == nil {
							a.composeEditorLoadedGen = a.composeEditorGen
						}
					}
					wvEl := ui.WebView(w).Style(style.Width(style.Fill))
					if inWindow {
						wvEl.Style(style.Grow(1), style.MinHeight(240))
					} else {
						wvEl.Style(style.Height(290))
					}
					goto afterComposeEditor
				}
			}
			ui.Row().Key("cmp-fmt-bar").Style(style.Width(style.Fill), style.Padding(4, 8), style.Radius(7), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(4), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Text(a.tr("Format:", "Format:")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Padding(0, 4, 0, 2))
				ui.Button("B").Key("cmp-fmt-b").Style(style.Padding(1, 7)).Tooltip(a.tr("Fett (**Text**)", "Bold (**text**)")).OnClick(func() {
					a.insertComposeText(a.tr("**fett**", "**bold**"))
					a.notifyUI()
				})
				ui.Button("I").Key("cmp-fmt-i").Style(style.Padding(1, 7)).Tooltip(a.tr("Kursiv (*Text*)", "Italic (*text*)")).OnClick(func() {
					a.insertComposeText(a.tr("*kursiv*", "*italic*"))
					a.notifyUI()
				})
				ui.Button("</>").Key("cmp-fmt-code").Style(style.Padding(1, 7)).Tooltip(a.tr("Code (`code`)", "Code (`code`)")).OnClick(func() {
					a.insertComposeText("`code`")
					a.notifyUI()
				})
				ui.Button(a.tr("• Liste", "• List")).Key("cmp-fmt-ul").Style(style.Padding(1, 7)).Tooltip(a.tr("Aufzählung (- Punkt)", "Bullet list (- item)")).OnClick(func() {
					a.insertComposeText(a.tr("\n- Punkt 1\n- Punkt 2", "\n- Item 1\n- Item 2"))
					a.notifyUI()
				})
				ui.Button(a.tr("▦ Tabelle", "▦ Table")).Key("cmp-fmt-table").Style(style.Padding(1, 7)).Tooltip(a.tr(
					"Tabelle einfügen: übernimmt eine kopierte Tabelle (Confluence, Excel, Webseite) mit Links, sonst eine leere Vorlage. Wird als echte Tabelle gesendet.",
					"Insert table: takes a copied table (Confluence, Excel, web page) with its links, or an empty template. Sent as a real table.")).OnClick(func() {
					a.insertComposeTable()
					a.notifyUI()
				})
			})
			{
				bodyPlaceholder := a.tr("Nachrichtentext (⌘↩ zum Senden)…", "Message body (⌘↩ to send)…")
				if a.isPhone() {
					bodyPlaceholder = a.tr("Nachrichtentext…", "Message body…")
				}
				bodyArea := a.textArea(&a.composeBody).Placeholder(bodyPlaceholder)
				bodyArea.Key("cmp-body").Style(style.Width(style.Fill), style.CaretWidth(2))
				switch {
				case inWindow:
					bodyArea.Style(style.Grow(1), style.MinHeight(180))
				case a.isPhone():
					bodyArea.Style(style.MinHeight(max(240, a.winH-380)))
				default:
					bodyArea.Style(style.Height(190))
				}
				// The format buttons, templates and AI "Einfügen" insert at the caret left here.
				if a.composeCaretApply {
					bodyArea.SetTextSelection(a.composeCaret, a.composeCaret)
					a.composeCaretApply = false
				}
				bodyArea.OnChange(func() {
					_, a.composeCaret = bodyArea.TextSelection()
					a.composeCaretBody, a.composeCaretOK = a.composeBody, true
				})
				a.bindTextFocus(bodyArea.Element, &a.composeBody, bodyArea.TextSelection, func(start, end int) { bodyArea.SetTextSelection(start, end) }, func(focused bool) {
					if !focused {
						_, a.composeCaret = bodyArea.TextSelection()
						a.composeCaretBody, a.composeCaretOK = a.composeBody, true
					}
				})
				bodyArea.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
					if a.readOnly || a.composeBusy {
						return
					}
					a.composeAIHandledEnter = true
					if !a.composeConfirm {
						a.composeConfirm = true
						a.toast(a.tr("Nochmal ⌘↩ drücken zum Senden", "Press ⌘↩ again to send"), "info")
					} else {
						a.requestComposeSend(context.Background(), a.buildComposeReq(false))
					}
					a.notifyUI()
				})
			}
		afterComposeEditor:
			if a.composeForwardHTML != "" && (!a.composeUsingWYSIWYG() || a.composeEditor.Widget() == nil) {
				a.checkbox(&a.composeKeepHTML, a.tr("Original-Formatierung (HTML) beim Weiterleiten beibehalten", "Keep original HTML formatting when forwarding")).Key("cmp-keep-html")
			}

			// Outgoing attachments bar (native file picker + clipboard paste + optional path input + carried-over draft/forward attachments)
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
					browseBtn := iconLabelBtn("cmp-att-browse", iconPaperclip, a.tr("Datei wählen…", "Attach File…"), false, a.tr("Dateien als Anhang auswählen", "Choose files to attach")).Style(style.Padding(4, 9))
					browseBtn.OnClick(func() {
						defer a.notifyUI()
						a.pickFile(FilePickRequest{
							Mode:  "open-multi",
							Title: a.tr("Anhänge auswählen", "Select Attachments"),
						}, func(paths []string) {
							for _, p := range paths {
								a.addComposeAttachment(p)
							}
							a.notifyUI()
						})
					})
					if !a.isPhone() {
						iconLabelBtn("cmp-att-paste", iconCopy, a.tr("Zwischenablage", "Paste Clipboard"), false, a.tr("Kopierte Dateien oder Bilder als Anhang einfügen (oder Dateien hierher ziehen)", "Attach copied files or images from clipboard (or drag & drop files)")).Style(style.Padding(4, 9)).OnClick(func() {
							a.pasteClipboardIntoCompose(false)
							a.notifyUI()
						})
						ui.Button(a.tr("Pfad…", "Path…")).Key("cmp-att-path-tog").Style(style.Padding(4, 8)).Tooltip(a.tr("Dateipfad direkt eingeben", "Type file path directly")).OnClick(func() {
							a.composeAttachPathOpen = !a.composeAttachPathOpen
							a.notifyUI()
						})
						ui.Text(a.tr("oder Dateien hierher ziehen", "or drop files here")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					}
				})
				if !a.isPhone() && (a.composeAttachPathOpen || strings.TrimSpace(a.composeAttachInput) != "") {
					ui.Row().Key("cmp-att-path-row").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
						addFromInput := func() {
							if strings.TrimSpace(a.composeAttachInput) != "" {
								a.addComposeAttachment(a.composeAttachInput)
								a.notifyUI()
							}
						}
						attIn := a.textInput(&a.composeAttachInput).Placeholder(a.tr("Dateipfad eingeben (z. B. ~/Downloads/datei.pdf)…", "Type file path (e.g. ~/Downloads/file.pdf)…"))
						attIn.OnSubmit(addFromInput)
						attIn.Key("cmp-att-in").Style(style.Grow(1))
						ui.Button(a.tr("Anhängen", "Attach")).Key("cmp-att-add").Style(style.Padding(4, 9)).OnClick(addFromInput)
					})
				}
				if len(a.composeSourceAttachments) > 0 || len(a.composeAttachments) > 0 {
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
						for i, sa := range a.composeSourceAttachments {
							idx := i
							name := sa.Name
							if name == "" {
								name = "attachment"
							}
							ui.Row().Key(fmt.Sprintf("cmp-src-att-%d", idx)).Style(style.Padding(3, 8), style.Radius(6), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6), style.Align(style.Center)).Children(func() {
								attIcon := iconPaperclip
								if strings.HasSuffix(strings.ToLower(name), ".ics") {
									attIcon = iconCal
								}
								ui.Icon(attIcon).Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.Accent))
								ui.Text(name).Style(style.FontSize(11.5), style.SingleLine(true))
								ui.Button("✕").Key(fmt.Sprintf("cmp-src-att-rm-%d", idx)).Style(style.Padding(1, 4)).OnClick(func() {
									a.removeComposeSourceAttachment(idx)
									a.notifyUI()
								})
							})
						}
						for i, p := range a.composeAttachments {
							idx := i
							name := filepath.Base(p)
							ui.Row().Key(fmt.Sprintf("cmp-att-%d", idx)).Style(style.Padding(3, 8), style.Radius(6), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6), style.Align(style.Center)).Children(func() {
								ui.Icon(iconPaperclip).Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.Accent))
								ui.Text(name).Style(style.FontSize(11.5), style.SingleLine(true))
								ui.Button("✕").Key(fmt.Sprintf("cmp-att-rm-%d", idx)).Style(style.Padding(1, 4)).OnClick(func() {
									a.removeComposeAttachment(idx)
									a.notifyUI()
								})
							})
						}
					})
				}
			})

			if a.composeReplyEncrypted && a.composeHasDecrypted && a.composeEncrypt {
				ui.Text(a.tr(
					"Die Original-Mail war verschlüsselt und ist unten zitiert – die Antwort wird ebenfalls verschlüsselt gesendet. Entwürfe werden nicht automatisch gespeichert.",
					"The original mail was encrypted and is quoted below – the reply is sent encrypted too. Drafts are not saved automatically.",
				)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			} else if a.composeReplyEncrypted {
				if a.composeCryptoTech == 2 {
					ui.Text(a.tr(
						"Hinweis: Die Original-Mail war OpenPGP-verschlüsselt. Aktiviere unten „Verschlüsseln“, falls der Empfänger-Public-Key vorhanden ist.",
						"Note: the original email was OpenPGP-encrypted. Enable “Encrypt” below if the recipient public key is available.",
					)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Warning))
				} else {
					ui.Text(a.tr(
						"Hinweis: Die Original-Mail war verschlüsselt. Aktiviere unten „S/MIME verschlüsseln“, falls das Empfänger-Zertifikat vorhanden ist.",
						"Note: the original email was encrypted. Enable “S/MIME encrypt” below if the recipient certificate is available.",
					)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Warning))
				}
			}

			if a.isDirectMode() && !a.readOnly {
				ui.Row().Key("cmp-smime-bar").Style(style.Width(style.Fill), style.Gap(10), style.Wrap(true), style.Align(style.Center)).Children(func() {
					ui.Icon(iconLock).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.TextMuted))
					ui.Text(a.tr("Sicherheit:", "Security:")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
					a.segmented(&a.composeSign, a.tr("Auto", "Auto"), a.tr("Signieren", "Sign"), a.tr("Ohne", "Off")).Key("cmp-sign")
					a.checkbox(&a.composeEncrypt, a.tr("Verschlüsseln", "Encrypt")).Key("cmp-enc")
					a.segmented(&a.composeCryptoTech, a.tr("Auto", "Auto"), "S/MIME", "OpenPGP").Key("cmp-tech")
				})
			}

			if a.readOnly {
				ui.Text(a.tr("Read-Only-Modus aktiv — Senden und Speichern sind deaktiviert.", "Read-only mode active — sending and saving are disabled.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.Warning))
			}

			if a.composePlainWarn {
				ui.Row().Key("cmp-plain-warn").Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Gap(8), style.Wrap(true), style.Align(style.Center), style.Background(withAlpha(style.Palette.
					Danger, 0.14)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.
					Danger, 0.5))).Children(func() {
					ui.Text(a.tr("Die Mail enthält den Text einer verschlüsselten Mail, würde aber unverschlüsselt gesendet.", "This mail contains the text of an encrypted mail but would be sent unencrypted.")).
						Style(style.FontSize(12), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0))
					ui.PrimaryButton(a.tr("Verschlüsselt senden", "Send encrypted")).Key("cmp-plain-enc").OnClick(func() {
						a.composePlainWarn = false
						a.composeEncrypt = true
						req := a.buildComposeReq(false)
						req.SendAt = a.composeWarnSendAt
						a.requestComposeSend(context.Background(), req)
						a.notifyUI()
					})
					ui.Button(a.tr("Unverschlüsselt senden", "Send unencrypted")).Key("cmp-plain-send").OnClick(func() {
						a.composePlainWarn = false
						a.composePlainAck = true
						req := a.buildComposeReq(false)
						req.SendAt = a.composeWarnSendAt
						a.requestComposeSend(context.Background(), req)
						a.notifyUI()
					})
					ui.Button("✕").Key("cmp-plain-x").Style(style.Padding(2, 6)).OnClick(func() {
						a.composePlainWarn = false
						a.notifyUI()
					})
				})
			}

			if a.composeMissingAttWarn != "" {
				ui.Row().Key("cmp-att-warn").Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Gap(8), style.Align(style.Center), style.Background(withAlpha(style.Palette.
					Warning, 0.16)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.
					Warning, 0.5))).Children(func() {
					ui.Text(a.trf("Anhang vergessen? Im Text steht „%s“, es ist aber keine Datei angehängt.", "Forgot attachment? Body mentions “%s”, but no file is attached.", a.composeMissingAttWarn)).
						Style(style.FontSize(12), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0))
					ui.Button(a.tr("Datei wählen…", "Browse…")).Key("cmp-attw-pick").OnClick(func() {
						a.composeMissingAttWarn = ""
						a.notifyUI()
						a.pickFile(FilePickRequest{
							Mode:  "open-multi",
							Title: a.tr("Anhänge auswählen", "Select Attachments"),
						}, func(paths []string) {
							for _, p := range paths {
								a.addComposeAttachment(p)
							}
							a.notifyUI()
						})
					})
					ui.PrimaryButton(a.tr("Trotzdem senden", "Send anyway")).Key("cmp-attw-send").OnClick(func() {
						a.composeMissingAttAck = true
						a.composeMissingAttWarn = ""
						req := a.buildComposeReq(false)
						req.SendAt = a.composeWarnSendAt
						a.requestComposeSend(context.Background(), req)
						a.notifyUI()
					})
					ui.Button("✕").Key("cmp-attw-x").Style(style.Padding(2, 6)).OnClick(func() {
						a.composeMissingAttWarn = ""
						a.notifyUI()
					})
				})
			}

			ui.Divider()
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				if inWindow {
					ui.Button(a.tr("Schließen", "Close")).Key("cmp-win-close").OnClick(func() {
						a.TryCloseComposeWindow()
						a.notifyUI()
					})
				}
				a.renderComposeAutoSaveStatus()
				ui.Spacer()
				if !a.readOnly {
					ui.Button(a.tr("Entwurf speichern", "Save Draft")).Key("cmp-draft").OnClick(func() {
						defer a.notifyUI()
						a.SaveDraft(context.Background(), a.buildComposeReq(false), a.composeDraftSavedMsg())
					})
					sendLabel := a.tr("Senden", "Send")
					if a.composeConfirm {
						sendLabel = a.tr("Wirklich senden?", "Confirm Send?")
					}
					if a.composeBusy {
						sendLabel = a.tr("Sende…", "Sending…")
					}
					// Only the engine keeps mails for later; without it there is no "send later".
					if a.isDirectMode() {
						a.renderSendLaterButton()
					}
					ui.PrimaryButton(sendLabel).Key("cmp-send").Tooltip(a.tr("Senden (⌘↩)", "Send (⌘↩)")).OnClick(func() {
						if a.composeBusy {
							return
						}
						if !a.composeConfirm {
							a.composeConfirm = true
						} else {
							a.requestComposeSend(context.Background(), a.buildComposeReq(false))
						}
						a.notifyUI()
					})
				}
			})
		}

		// Keep leftForm in a stable Row->Column container so toggling composeAIOpen never
		// reparents or tears down the embedded HTML WYSIWYG WebView.
		cw := c.Size().Peek().Width
		splitRow := ui.Row().Key("cmp-split-row").Style(style.Width(style.Fill), style.Gap(12))
		if inWindow {
			splitRow.Style(style.Grow(1), style.MinHeight(0))
		}
		splitRow.Children(func() {
			leftCol := ui.Column().Key("cmp-left-col").Style(style.Grow(1), style.MinWidth(0), style.Gap(8))
			if inWindow {
				leftCol.Style(style.Height(style.Fill))
			}
			leftCol.Children(leftForm)
			if a.composeAIOpen && !a.isPhone() {
				aiW := float32(340)
				if cw > 0 && cw < 860 {
					aiW = min(340, max(240, cw*0.36))
				}
				ui.Box().Style(style.Width(1), style.Height(style.Fill), style.Background(style.Palette.Border))
				aiCol := ui.Column().Key("cmp-ai-col").Style(style.Width(aiW), style.NoShrink(true))
				if inWindow {
					aiCol.Style(style.Height(style.Fill))
				} else {
					aiCol.Style(style.MaxHeight(a.modalH(580)))
				}
				aiCol.Children(func() {
					a.renderComposeAIAssist()
				})
			}
		})
		if !a.readOnly && !a.composeBusy {
			ui.Shortcut(ui.Cmd, ui.KeyEnter, func() {
				if a.composeAIHandledEnter || a.readOnly || a.composeBusy {
					return
				}
				if !a.composeConfirm {
					a.composeConfirm = true
					a.toast(a.tr("Nochmal ⌘↩ drücken zum Senden", "Press ⌘↩ again to send"), "info")
				} else {
					a.requestComposeSend(context.Background(), a.buildComposeReq(false))
				}
				a.notifyUI()
			})
			ui.Shortcut(ui.Cmd, ui.KeyS, func() {
				a.SaveDraft(context.Background(), a.buildComposeReq(false), a.composeDraftSavedMsg())
			})
		}
	})
}

func (a *App) renderComposeSuggestions(field string, suggestions []mailengine.RecipientSuggestion) {
	if len(suggestions) == 0 {
		return
	}

	indent := float32(56) // align chips under the input (48pt label + 8pt gap)
	if a.isPhone() || field == "event" {
		indent = 0
	}
	ui.Row().Key("cmp-sug-"+field).Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center), style.PaddingLeft(indent)).Children(func() {
		for i, s := range suggestions {
			sCopy := s
			lbl := sCopy.Email
			if sCopy.DisplayName != "" && !strings.EqualFold(sCopy.DisplayName, sCopy.Email) {
				lbl = fmt.Sprintf("%s <%s>", sCopy.DisplayName, sCopy.Email)
			}
			btn := ui.Button(lbl).Key(fmt.Sprintf("cmp-sug-%s-%d", field, i)).Style(style.Padding(3, 8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.45)))
			if a.isPhone() {
				btn.Style(style.MinHeight(44), style.Padding(8, 12)) // touch target
			}
			btn.OnClick(func() {
				a.applyComposeSuggestion(field, sCopy)
			})
		}
		if !a.isPhone() {
			ui.Text(a.tr("↩ übernimmt den ersten Vorschlag", "↩ accepts the first suggestion")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		}
	})
}

func (a *App) buildComposeReq(openWindow bool) backend.ComposeRequest {
	accID := a.composeAccountID
	if accID == "" {
		accID = a.selectedAccount
	}
	return backend.ComposeRequest{
		AccountID:         accID,
		IdentityID:        a.composeIdentityID,
		FromEmail:         a.composeFromEmail,
		FromName:          a.composeFromName,
		DraftMessageID:    a.composeDraftID,
		To:                splitEmailList(a.composeTo),
		CC:                splitEmailList(a.composeCC),
		BCC:               splitEmailList(a.composeBCC),
		Subject:           strings.TrimSpace(a.composeSubject),
		Body:              a.composeBody,
		Attachments:       append([]string(nil), a.composeAttachments...),
		SourceAttachments: append([]backend.SourceAttachment(nil), a.composeSourceAttachments...),
		ReplyToMessageID:  a.composeReplyTo,
		ReplyType:         a.composeReplyType,
		InReplyTo:         a.composeInReplyTo,
		References:        a.composeReferences,
		OpenWindow:        openWindow,
		Sign:              [...]string{"", "on", "off"}[min(max(a.composeSign, 0), 2)],
		Encrypt:           a.composeEncrypt,
		CryptoTech:        [...]string{"", "smime", "pgp"}[min(max(a.composeCryptoTech, 0), 2)],
	}
}

func (a *App) currentViewTitle() string {
	switch a.navID {
	case "focus":
		return a.tr("Fokus (Ungelesen & ★)", "Focus (Unread & ★)")
	case "recent":
		return a.tr("Aktuelle Mails", "Recent Mail")
	case "action":
		return a.tr("Action & Warten", "Action & Waiting")
	case "snoozed":
		return a.tr("Zurückgestellt", "Snoozed")
	case "calendar":
		return a.tr("Kalender & Termine", "Calendar & Events")
	case "contacts":
		return a.tr("Kontakte", "Contacts")
	case "activity":
		return a.tr("Aktivität", "Activity")
	default:
		if strings.HasPrefix(a.navID, "folder:") {
			fid := strings.TrimPrefix(a.navID, "folder:")
			for _, f := range a.folders {
				if f.ID == fid {
					if f.Name != "" {
						return f.Name
					}
					return f.Path
				}
			}
			return a.tr("Ordner", "Folder")
		}
		return a.tr("Postfach", "Mailbox")
	}
}

func inspectorModeLabel(mode string) string {
	return inspectorModeLabelLang(mode, "de")
}

func inspectorModeLabelLang(mode, lang string) string {
	switch mode {
	case "summarize":
		return trLang(lang, "Zusammenfassung", "Summary")
	case "translate":
		return trLang(lang, "Übersetzung", "Translation")
	case "quick_replies":
		return trLang(lang, "Antwortvorschläge", "Quick Replies")
	case "draft_reply":
		return trLang(lang, "Antwort-Entwurf", "Reply Draft")
	case "extract_events":
		return trLang(lang, "Termin-Erkennung", "Event Extraction")
	case "extract_contacts":
		return trLang(lang, "Kontakte aus Footer", "Footer Contacts")
	default:
		return mode
	}
}

func (a *App) renderInspectorContacts() {
	ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Icon(iconUserPlus).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.Accent))
			ui.Text(a.trf("Erkannte Kontakte (%d)", "Detected Contacts (%d)", len(a.inspectorContacts))).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.Grow(1))
			if len(a.contactsBookLabels) > 0 && !a.readOnly {
				a.selectBox(&a.selectedContactBook, a.contactsBookLabels).Key("ct-book").Style(style.Width(175))
			}
		})

		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i := range a.inspectorContacts {
			p := a.inspectorContacts[i]
			if p.Ignored {
				continue
			}
			idx := i
			ex := p.Extracted
			name := ex.DisplayName
			if name == "" {
				name = strings.TrimSpace(ex.FirstName + " " + ex.LastName)
			}
			if name == "" {
				name = ex.Email
			}

			ui.Column().Key(fmt.Sprintf("ct-card-%d", idx)).Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
					ui.Text(name).Style(style.FontSize(13), style.FontWeight(style.Bold))
					if ex.Email != "" && ex.Email != name {
						ui.Text(ex.Email).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
					}
					ui.Spacer()
					switch {
					case p.Applied && p.AppliedAction == "enriched":
						pillBadge(a.tr("Vervollständigt", "Completed"), withAlpha(style.Palette.Success, 0.18), style.Palette.Success)
					case p.Applied:
						pillBadge(a.tr("Importiert", "Imported"), withAlpha(style.Palette.Success, 0.18), style.Palette.Success)
					case p.Status == "new":
						pillBadge(a.tr("Neuer Kontakt", "New Contact"), withAlpha(style.Palette.Accent, 0.18), style.Palette.Accent)
					case p.Status == "enrich":
						pillBadge(a.tr("Daten fehlen", "Missing Fields"), withAlpha(style.Palette.Warning, 0.20), style.Palette.Warning)
					default:
						pillBadge(a.tr("Bereits vollständig", "Already Complete"), withAlpha(style.Palette.Success, 0.18), style.Palette.Success)
					}
				})

				var meta []string
				if ex.JobTitle != "" && ex.Company != "" {
					meta = append(meta, ex.JobTitle+" · "+ex.Company)
				} else if ex.Company != "" {
					meta = append(meta, ex.Company)
				} else if ex.JobTitle != "" {
					meta = append(meta, ex.JobTitle)
				}
				if ex.Phone != "" {
					meta = append(meta, a.tr("Tel: ", "Phone: ")+ex.Phone)
				}
				if ex.Mobile != "" {
					meta = append(meta, a.tr("Mobil: ", "Mobile: ")+ex.Mobile)
				}
				if ex.Website != "" {
					meta = append(meta, ex.Website)
				}
				if len(meta) > 0 {
					ui.Text(strings.Join(meta, " · ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				}
				if ex.Address != "" {
					ui.Text(ex.Address).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				}

				if !p.Applied && p.Status != "complete" {
					if p.Status == "enrich" {
						prompt := a.tr(
							"Kontakt existiert im Adressbuch — fehlende Felder ergänzen: ",
							"Contact exists in address book — fill missing fields: ",
						) + strings.Join(p.MissingFields, ", ") + "?"
						ui.Text(prompt).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.Warning))
					} else {
						ui.Text(a.tr(
							"Neuer Kontakt im Footer erkannt — in dein MailCove-Adressbuch importieren?",
							"New contact detected in footer — import into your MailCove address book?",
						)).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent))
					}

					if a.readOnly {
						ui.Text(a.tr(
							"Read-Only-Modus aktiv: Importieren/Vervollständigen gesperrt.",
							"Read-only mode active: import and field updates are disabled.",
						)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Warning))
					} else {
						ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
							if p.Status == "enrich" {
								// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
								btn := iconLabelBtn("", iconCheck, a.tr("Daten vervollständigen", "Complete Missing Fields"), true, a.tr("Nur fehlende Felder im bestehenden Kontakt ergänzen", "Only add missing fields to existing contact"))
								if a.contactsBusy {
									btn.Disabled(true)
								}
								btn.OnClick(func() {
									defer a.notifyUI()
									a.ApplyContactProposal(context.Background(), idx)
								})
							} else {
								// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
								btn := iconLabelBtn("", iconUserPlus, a.tr("Kontakt importieren", "Import Contact"), true, a.tr("Neuen Kontakt im Adressbuch anlegen", "Create new contact in address book"))
								if a.contactsBusy {
									btn.Disabled(true)
								}
								btn.OnClick(func() {
									defer a.notifyUI()
									a.ApplyContactProposal(context.Background(), idx)
								})
							}
							ui.Button(a.tr("Ignorieren", "Dismiss")).Key(fmt.Sprintf("ct-skip-%d", idx)).OnClick(func() {
								defer a.notifyUI()
								a.DismissContactProposal(idx)
							})
						})
					}
				}
			})
		}
	})
}

func (a *App) renderOutboxModal() {
	if !a.outboxOpen {
		return
	}

	a.modal(&a.outboxOpen, func() {
		// TODO(mygo 1.0): .Width(a.modalW(620)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .MaxHeight(a.modalH(520)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(a.modalW(620)), style.MaxHeight(a.modalH(520)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10)).Children(func() {
			a.modalHeader("ob-x", iconSend, a.tr("Postausgang", "Outbox"), "", nil, func() {
				a.outboxOpen = false
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(a.outboxItems) == 0 {
				ui.Text(a.tr("Der Postausgang ist leer.", "The Outbox is empty.")).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
			} else {
				ui.ScrollView().Key("ob-scroll").TrackScroll(a.scrollState("ob-scroll")).Style(style.Width(style.Fill), style.MaxHeight(340)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
						for _, it := range a.outboxItems {
							item := it
							ui.Column().Key("ob-item-"+item.ID).Style(style.Width(style.Fill), style.Padding(10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(4)).Children(func() {
								ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
									subj := item.Subject
									if strings.TrimSpace(subj) == "" {
										subj = a.tr("(Kein Betreff)", "(No subject)")
									}
									ui.Text(subj).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1), style.SingleLine(true))
									statusLbl := a.tr("Wartend", "Queued")
									statusCol := style.Palette.Warning
									if item.Status == "failed" {
										statusLbl = a.tr("Fehlgeschlagen", "Failed")
										statusCol = style.Palette.Danger
									}
									if outboxScheduled(item, time.Now()) {
										ui.Text(a.tr("Geplant: ", "Scheduled: ")+a.formatSendAt(time.Unix(item.ScheduledAt, 0))).Style(style.FontSize(11), style.TextColor(style.Palette.Accent), style.FontWeight(style.Bold), style.NoShrink(true))
									} else {
										ui.Textf("%s · %dx", statusLbl, item.Attempts).Style(style.FontSize(11), style.TextColor(statusCol), style.FontWeight(style.Bold), style.NoShrink(true))
									}
								})
								ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
									ui.Spacer()
									if a.readOnly {
										return
									}
									if item.ScheduledAt > 0 {
										// A "send later" mail: back into the drafts rather than lost.
										ui.Button(a.tr("Zurück zu Entwürfen", "Back to Drafts")).Key("ob-drafts-" + item.ID).Style(style.Padding(3, 8)).Disabled(a.outboxBusy).OnClick(func() {
											defer a.notifyUI()
											a.OutboxToDrafts(context.Background(), item.ID)
										})
									} else {
										ui.Button(a.tr("Verwerfen", "Discard")).Key("ob-del-"+item.ID).Style(style.Padding(3, 8), style.TextColor(style.Palette.Danger)).OnClick(func() {
											a.DeleteOutboxItem(context.Background(), item.ID)
										})
									}
									ui.Button(a.tr("Jetzt senden", "Send now")).Key("ob-now-" + item.ID).Style(style.Padding(3, 8)).Disabled(a.outboxBusy).OnClick(func() {
										defer a.notifyUI()
										a.OutboxSendNow(context.Background(), item.ID)
									})
								})
								ui.Text(a.tr("An: ", "To: ")+strings.Join(item.Recipients, ", ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
								if item.LastError != "" {
									ui.Text(item.LastError).Style(style.FontSize(11), style.TextColor(style.Palette.Danger), style.MaxLines(2))
								}
							})
						}
					})
				})
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Children(func() {
				ui.Button(a.tr("Schließen", "Close")).Key("ob-close").OnClick(func() {
					a.outboxOpen = false
					a.notifyUI()
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if _, onlyLater := a.outboxLabel(); len(a.outboxItems) > 0 && !onlyLater && !a.readOnly {
					lbl := a.tr("Alle jetzt senden", "Send All Now")
					if a.outboxBusy {
						lbl = a.tr("Sende…", "Sending…")
					}
					ui.PrimaryButton(lbl).Key("ob-flush").Disabled(a.outboxBusy).OnClick(func() {
						defer a.notifyUI()
						a.FlushOutbox(context.Background())
					})
				}
			})
		})
	})
}

func (a *App) renderQuickRuleModal() {
	a.modal(&a.quickRuleOpen, func() {
		preview := a.QuickRulePreview()
		// TODO(mygo 1.0): .Width(a.modalW(740)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .MaxHeight(a.modalH(760)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(a.modalW(740)), style.MaxHeight(a.modalH(760)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10)).Children(func() {
			a.modalHeader("qr-x", iconFilter, a.tr("Quick-Regel-Assistent · Filterregel", "Quick-Rule Wizard · Filter Rule"), "", func() {
				pillBadge(a.tr("Vorschlag & Preview: 0 Tokens", "Draft & Preview: 0 Tokens"), withAlpha(style.Palette.Success, 0.18), style.Palette.Success)
			}, func() {
				a.quickRuleOpen = false
				a.notifyUI()
			})

			// Context (account scope) & optional AI refinement bar
			markedCount := len(a.quickRuleMarked)
			ui.Row().Style(style.Width(style.Fill), style.Padding(8, 12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.Text(a.tr("Konto:", "Account:")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				if len(a.quickRuleAccountIDs) > 1 {
					labels := make([]string, 0, len(a.quickRuleAccountIDs))
					for _, id := range a.quickRuleAccountIDs {
						labels = append(labels, a.accountDisplayName(id))
					}
					a.selectBox(&a.quickRuleAccountLabel, labels, func(v string) {
						a.applyQuickRuleAccountChoice(v)
					}).Key("qr-acc").Style(style.Width(190))
				} else {
					ui.Text(a.quickRuleAccountLabelText()).Style(style.FontSize(12), style.FontWeight(style.Bold))
				}
				pillBadge(a.trf("%d markierte Mail(s)", "%d selected email(s)", markedCount), withAlpha(style.Palette.Accent, 0.16), style.Palette.Accent)
				if n := a.quickRuleExcludedCount(); n > 0 {
					pillBadge(a.trf("%d aus anderen Konten ignoriert", "%d from other accounts ignored", n), withAlpha(style.Palette.Warning, 0.18), style.Palette.Warning)
				}
				if a.readOnly {
					pillBadge(a.tr("Read-Only aktiv", "Read-Only Active"), withAlpha(style.Palette.Warning, 0.20), style.Palette.Warning)
				}
				ui.Spacer()
				aiLbl := a.tr("Mit KI verfeinern", "Refine with AI")
				if a.quickRuleAILoading {
					aiLbl = a.tr("Analysiere…", "Analyzing…")
				}
				iconLabelBtn("qr-ai-refine", iconSparkles, aiLbl, false, a.tr("Muster optional per KI verfeinern (verbraucht KI-Tokens)", "Optionally refine patterns with AI (uses AI tokens)")).OnClick(func() {
					defer a.notifyUI()
					if !a.quickRuleAILoading {
						a.RefineQuickRuleWithAI(context.Background())
					}
				})
			})

			ui.ScrollView().Key("qr-scroll").TrackScroll(ensureScroll(&a.widgets.quickRuleScroll)).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
					// Rule Name
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(a.tr("Regelname", "Rule Name")).Style(style.Width(130), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						a.textInput(&a.quickRuleName).Placeholder(a.tr("z. B. Auto-Filter: Newsletter", "e.g. Auto filter: Newsletter")).Key("qr-name").Style(style.Grow(1))
					})

					// Match mode toggle (AND vs OR)
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(a.tr("Verknüpfung", "Match Logic")).Style(style.Width(130), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						orBtn := ui.Button(a.tr("Mindestens eine Bedingung (ODER)", "Match ANY condition (OR)")).Key("qr-or")
						if !a.quickRuleMatchAll {
							orBtn.Style(style.Background(withAlpha(style.Palette.Accent, 0.18)), style.BorderWidth(1), style.BorderColor(style.Palette.Accent))
						}
						orBtn.OnClick(func() {
							a.quickRuleMatchAll = false
							a.notifyUI()
						})
						andBtn := ui.Button(a.tr("Alle Bedingungen erfüllen (UND)", "Match ALL conditions (AND)")).Key("qr-and")
						if a.quickRuleMatchAll {
							andBtn.Style(style.Background(withAlpha(style.Palette.Accent, 0.18)), style.BorderWidth(1), style.BorderColor(style.Palette.Accent))
						}
						andBtn.OnClick(func() {
							a.quickRuleMatchAll = true
							a.notifyUI()
						})
					})

					// Editable conditions
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(a.tr("Absender enthält", "From contains")).Style(style.Width(130), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						a.textInput(&a.quickRuleFromText, func(string) { a.notifyUI() }).Placeholder(a.tr("z. B. newsletter@shop.de, @domain.de (kommagetrennt)", "e.g. newsletter@shop.de, @domain.de (comma-separated)")).Key("qr-from").Style(style.Grow(1))
					})
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(a.tr("Betreff enthält", "Subject contains")).Style(style.Width(130), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						a.textInput(&a.quickRuleSubjectText, func(string) { a.notifyUI() }).Placeholder(a.tr("optional, z. B. [Alert], Wochenangebot (kommagetrennt)", "optional, e.g. [Alert], Weekly Deals (comma-separated)")).Key("qr-subj").Style(style.Grow(1))
					})
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(a.tr("Header enthält", "Header contains")).Style(style.Width(130), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						a.textInput(&a.quickRuleHeaderText, func(string) { a.notifyUI() }).Placeholder(a.tr("optional, z. B. List-Id: jira, X-Mailer: Atlassian", "optional, e.g. List-Id: jira, X-Mailer: Atlassian")).Key("qr-hdr").Style(style.Grow(1))
					})

					// Action & optional folder
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
						ui.Text(a.tr("Aktion", "Action")).Style(style.Width(130), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						a.selectBox(&a.quickRuleActionLabel, quickRuleActionLabelsLang(a.uiLang()), func(v string) {
							a.applyQuickRuleActionChoice(v)
						}).Key("qr-act").Style(style.Width(280))
						if a.quickRuleAction == "move" {
							folders := a.quickRuleAccountFolderPaths()
							if len(folders) > 0 {
								if a.quickRuleFolderPath == "" {
									a.quickRuleFolderPath = folders[0]
								}
								a.selectBox(&a.quickRuleFolderPath, folders).Key("qr-folder").Style(style.Grow(1))
							} else {
								a.textInput(&a.quickRuleFolderPath).Placeholder(a.tr("Ordnerpfad, z. B. Archive/News", "Folder path, e.g. Archive/News")).Key("qr-folder-in").Style(style.Grow(1))
							}
						}
					})

					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if a.quickRuleInfo != "" {
						ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(withAlpha(style.Palette.Accent, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.35))).Children(func() {
							ui.Text(a.quickRuleInfo).Style(style.FontSize(11.5))
						})
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if tf := a.quickRuleTarget; tf != nil {
						msg := a.trf("Ergänzt die bestehende Regel „%s“ um diese Bedingungen (ODER); ihre Aktionen bleiben.", "Adds these conditions to the existing rule “%s” (OR); its actions stay.", tf.Name)
						if a.quickRuleTargetMode == "replace" {
							msg = a.trf("Ersetzt die bestehende Regel „%s“ durch diese Regel.", "Replaces the existing rule “%s” with this rule.", tf.Name)
						} else if !quickRuleAppendable(backend.FilterUpsertRequest{MatchAll: a.quickRuleMatchAll, Conditions: a.quickRuleConditions()}) {
							msg = a.trf("Diese Bedingungen gelten nur zusammen (UND) und lassen sich nicht an „%s“ anhängen; es wird eine neue Regel angelegt.",
								"These conditions only apply together (AND) and can't be added to “%s”; a new rule is created.", tf.Name)
						}
						ui.Row().Key("qr-target").Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Radius(8), style.Align(style.Center), style.Wrap(true), style.Background(withAlpha(style.Palette.Warning, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Warning, 0.4))).Children(func() {
							ui.Text(msg).Style(style.FontSize(11.5), style.Grow(1), style.MinWidth(160))
							ui.Button(a.tr("Stattdessen neue Regel", "Create a new rule instead")).Key("qr-target-new").Style(style.Padding(3, 9)).OnClick(func() {
								a.quickRuleTarget, a.quickRuleTargetMode = nil, ""
								a.notifyUI()
							})
						})
					}

					// Live Preview BEFORE saving
					ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
							ui.Text(a.tr("Live-Preview vor dem Speichern", "Live Preview Before Saving")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
							markColor := style.Palette.Success
							if preview.MarkedTotal > 0 && preview.MarkedMatched < preview.MarkedTotal {
								markColor = style.Palette.Warning
							}
							if preview.MarkedMatched == 0 {
								markColor = style.Palette.Danger
							}
							pillBadge(a.trf("Markiert: %d/%d", "Selected: %d/%d", preview.MarkedMatched, preview.MarkedTotal), withAlpha(markColor, 0.18), markColor)
							extraClr := style.Palette.TextMuted
							extraBg := style.Palette.Surface
							if preview.ExtraTotal > 0 {
								extraClr = style.Palette.Warning
								extraBg = withAlpha(style.Palette.Warning, 0.18)
							}
							pillBadge(a.trf("+%d weitere Treffer im Posteingang", "+%d more inbox matches", preview.ExtraTotal), extraBg, extraClr)
						})

						// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						for i, w := range preview.Warnings {
							clr := style.Palette.Warning
							if w.Broad && preview.Destructive {
								clr = style.Palette.Danger
							}
							ui.Row().Key(fmt.Sprintf("qr-warn-%d", i)).Style(style.Width(style.Fill), style.Padding(6, 10), style.Radius(6), style.Background(withAlpha(clr, 0.14)), style.BorderWidth(1), style.BorderColor(withAlpha(clr, 0.45))).Children(func() {
								ui.Text(a.tr(w.DE, w.EN)).Style(style.FontSize(11.5), style.TextColor(clr))
							})
						}

						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if len(preview.MarkedItems) > 0 {
							ui.Text(a.tr("Markierte Mails:", "Selected emails:")).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
							maxShow := min(len(preview.MarkedItems), 5)
							for i := 0; i < maxShow; i++ {
								it := preview.MarkedItems[i]
								badge := "✓"
								clr := style.Palette.Success
								if !it.Matched {
									badge = "✕"
									clr = style.Palette.Danger
								}
								ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
									ui.Text(badge).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(clr), style.NoShrink(true))
									ui.Text(truncateText(shortSender(it.From), 24)).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.NoShrink(true))
									ui.Text(truncateText(it.Subject, 48)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1))
								})
							}
							if len(preview.MarkedItems) > maxShow {
								ui.Text(a.trf("… und %d weitere markierte Mails", "… and %d more selected emails", len(preview.MarkedItems)-maxShow)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
							}
						}

						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if len(preview.ExtraMatches) > 0 {
							ui.Text(a.tr("Weitere passende Mails im Posteingang dieses Kontos (aktuelle Ansicht):", "Other matching inbox emails of this account (current view):")).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
							maxEx := min(len(preview.ExtraMatches), 5)
							for i := 0; i < maxEx; i++ {
								it := preview.ExtraMatches[i]
								ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
									ui.Text("•").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Warning), style.NoShrink(true))
									ui.Text(truncateText(shortSender(it.From), 24)).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.NoShrink(true))
									ui.Text(truncateText(it.Subject, 48)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1))
								})
							}
							if len(preview.ExtraMatches) > maxEx {
								ui.Text(a.trf("… und %d weitere Treffer", "… and %d more matches", len(preview.ExtraMatches)-maxEx)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
							}
							a.checkbox(&a.quickRuleApplyPreview, a.trf(
								"Aktion jetzt auch sofort auf die %d weiteren Preview-Treffer anwenden",
								"Also apply action immediately to the %d additional preview matches",
								len(preview.ExtraMatches),
							)).Key("qr-apply-all")

						} else if preview.MarkedTotal > 0 && preview.MarkedMatched == preview.MarkedTotal {
							ui.Text(a.tr("Keine unerwarteten Beifänge im Posteingang dieses Kontos gefunden.", "No unintended extra matches in this account's inbox.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.Success))
						}
					})

					// Maintenance notice
					ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(func() {
						notice := a.tr(
							"Hinweis: Die Regel wird lokal in MailCove gespeichert, sofort auf die passenden Mails angewendet und künftig automatisch bei neu eintreffenden Posteingangs-Mails ausgeführt. Verwalten & Löschen unter Einstellungen → Konten → Regeln.",
							"Note: The rule is saved locally in MailCove, applied right away to matching emails, and executed automatically on newly arriving inbox mail. Manage or delete rules under Settings → Accounts → Rules.",
						)
						ui.Text(notice).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
					})
				})
			})

			blockReason := a.quickRuleSaveBlockReason(preview)
			errText := a.quickRuleError
			if errText == "" && blockReason != "" && preview.MarkedTotal > 0 {
				errText = blockReason
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if errText != "" {
				ui.Text(errText).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
			}

			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
				iconLabelBtn("", iconFilter, a.tr("Filterregeln verwalten", "Manage Filter Rules"), false, a.tr("Gespeicherte MailCove-Regeln anzeigen und verwalten", "View and manage saved MailCove filter rules")).OnClick(func() {
					defer a.notifyUI()
					a.OpenFilterRules(context.Background())
				})
				ui.Spacer()
				ui.Button(a.tr("Abbrechen", "Cancel")).Key("qr-cancel").OnClick(func() {
					a.quickRuleOpen = false
					a.notifyUI()
				})
				saveLbl := a.tr("Regel speichern & anwenden", "Save Rule & Apply")
				armed := preview.RequiresConfirm && a.quickRuleConfirmArmed()
				switch {
				case a.quickRuleBusy:
					saveLbl = a.tr("Wird gespeichert…", "Saving…")
				case armed:
					saveLbl = a.tr("Breite Regel bestätigen & speichern", "Confirm broad rule & save")
				}
				save := ui.PrimaryButton(saveLbl).Key("qr-save")
				if armed {
					save.Style(style.Background(style.Palette.Danger))
				}
				if blockReason != "" || a.quickRuleBusy {
					save.Disabled(true)
				}
				save.OnClick(func() {
					if !a.quickRuleBusy && blockReason == "" {
						a.SaveAndApplyQuickRule(context.Background())
						a.notifyUI()
					}
				})
			})
		})
	})
}

// renderCalDeleteModal asks before deleting a calendar event; recurring events offer
// "only this occurrence" vs "whole series".
func (a *App) renderCalDeleteModal() {
	a.modal(&a.calDelOpen, func() {
		ev := a.calDelEvent
		recurring := ev.IsRecurring || ev.RecurrenceID != ""
		// TODO(mygo 1.0): .Width(a.modalW(440)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(a.modalW(440)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Icon(iconTrash).Style(style.Width(16), style.Height(16), style.TextColor(style.Palette.Danger))
				ui.Text(a.tr("Termin löschen?", "Delete event?")).Style(style.FontSize(15), style.FontWeight(style.Bold), style.Grow(1))
			})
			ui.Text(ev.Title).Style(style.FontSize(13), style.FontWeight(style.Bold))
			meta := formatDateTimeLang(ev.Start, a.uiLang())
			if ev.AllDay {
				meta = eventDayKey(ev.Start) + " · " + a.tr("ganztägig", "all day")
			}
			if ev.Calendar != "" {
				meta += " · " + ev.Calendar
			}
			ui.Text(meta).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if recurring {
				ui.Text(a.tr(
					"Dieser Termin gehört zu einer Serie. Soll nur dieses Vorkommen oder die ganze Serie gelöscht werden?",
					"This event is part of a series. Delete only this occurrence or the whole series?",
				)).Style(style.FontSize(12))
			}
			switch {
			case ev.CanNotify:
				a.checkbox(&a.calDelNotify, a.trf("Absage an %d Teilnehmer senden", "Send a cancellation to %d attendees", len(ev.Attendees))).Key("cd-notify")
			case ev.CanDecline:
				a.checkbox(&a.calDelNotify, a.trf("Absage an den Organisator senden (%s)", "Decline to the organizer (%s)", ev.Organizer)).Key("cd-notify")
				if !a.calDelNotify {
					ui.Text(a.tr("Der Termin verschwindet nur aus deinem Kalender; der Organisator erfährt nichts.", "The event only leaves your calendar; the organizer is not told.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				}
			}
			if a.calDelError != "" {
				ui.Text(a.calDelError).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				if a.calDelBusy {
					ui.Spinner()
				}
				ui.Spacer()
				cancel := ui.Button(a.tr("Abbrechen", "Cancel")).Key("cd-cancel")
				if a.calDelBusy {
					cancel.Disabled(true)
				}
				cancel.OnClick(func() {
					if !a.calDelBusy {
						a.calDelOpen = false
						a.notifyUI()
					}
				})
				if recurring {
					occ := ui.Button(a.tr("Nur dieses Vorkommen", "Only this occurrence")).Key("cd-occ")
					if a.calDelBusy || ev.RecurrenceID == "" {
						occ.Disabled(true)
					}
					occ.OnClick(func() {
						if !a.calDelBusy && ev.RecurrenceID != "" {
							a.ConfirmDeleteCalendarEvent(context.Background(), backend.ScopeOccurrence)
						}
					})
					series := ui.PrimaryButton(a.tr("Ganze Serie löschen", "Delete whole series")).Key("cd-series").Style(style.Background(style.Palette.Danger))
					if a.calDelBusy {
						series.Disabled(true)
					}
					series.OnClick(func() {
						if !a.calDelBusy {
							a.ConfirmDeleteCalendarEvent(context.Background(), backend.ScopeSeries)
						}
					})
				} else {
					del := ui.PrimaryButton(a.tr("Löschen", "Delete")).Key("cd-del").Style(style.Background(style.Palette.Danger))
					if a.calDelBusy {
						del.Disabled(true)
					}
					del.OnClick(func() {
						if !a.calDelBusy {
							a.ConfirmDeleteCalendarEvent(context.Background(), "")
						}
					})
				}
			})
		})
	})
}

func (a *App) renderHelpModal() {
	a.modal(&a.helpOpen, func() {
		// TODO(mygo 1.0): .Width(a.modalW(720)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .MaxHeight(a.modalH(760)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(a.modalW(720)), style.MaxHeight(a.modalH(760)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10)).Children(func() {
			a.modalHeader("help-x", iconHelp, a.tr("Hilfe · Überblick, Filterregeln & KI-Transparenz", "Help · Overview, Filter Rules & AI Transparency"), "", func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if v := a.versionTag(); v != "" {
					ui.Text(v).Style(style.FontSize(10.5), style.TextColor(withAlpha(style.Palette.TextMuted, 0.72)), style.SingleLine(true))
				}
			}, func() {
				a.helpOpen = false
			})

			// Current configuration status bar
			backendInfo := a.agentBackend
			if a.agentModel != "" {
				backendInfo += " · " + a.agentModel
			}
			provCfg := ai.ProviderForBackend(a.cfg.AI, a.agentBackend)
			isLocalModel := a.agentBackend == "ollama" || a.agentBackend == "llamacpp" || a.agentBackend == "llamafile" ||
				(a.agentBackend == "openaicompat" && isLoopbackEndpointURL(provCfg.Endpoint))
			tokenBadge := a.tr("Cloud/CLI Tokens bei KI-Aktion", "Cloud/CLI Tokens on AI Action")
			badgeBg, badgeFg := withAlpha(style.Palette.Accent, 0.16), style.Palette.Accent
			if isLocalModel {
				tokenBadge = a.tr("Lokal (0 Cloud-Tokens)", "Local (0 Cloud Tokens)")
				badgeBg, badgeFg = withAlpha(style.Palette.Success, 0.18), style.Palette.Success
			}
			ui.Row().Style(style.Width(style.Fill), style.Padding(8, 12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Text(a.tr("Aktives KI-Backend:", "Active AI Backend:")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				ui.Text(backendInfo).Style(style.FontSize(12), style.FontWeight(style.Bold))
				ui.Spacer()
				pillBadge(tokenBadge, badgeBg, badgeFg)
				if a.readOnly {
					pillBadge(a.tr("Read-Only aktiv", "Read-Only Active"), withAlpha(style.Palette.Warning, 0.20), style.Palette.Warning)
				}
			})

			// Inhaltsverzeichnis / Interactive Table of Contents
			if a.helpTopic == "" {
				a.helpTopic = "all"
			}
			tocItems := []struct {
				id    string
				label string
			}{
				{"all", a.tr("Alle Kapitel", "All Chapters")},
				{"overview", a.tr("Überblick", "Overview")},
				{"local", a.tr("1. 100% Lokal", "1. 100% Local")},
				{"ai", a.tr("2. KI-Aktionen", "2. AI Actions")},
				{"tokens", a.tr("3. Tokens", "3. Tokens")},
				{"rules", a.tr("4. Filterregeln", "4. Filter Rules")},
				{"contacts", a.tr("5. Kontakte", "5. Contacts")},
				{"shortcuts", a.tr("6. Kürzel", "6. Shortcuts")},
			}
			ui.Row().Key("help-toc").Style(style.Width(style.Fill), style.Gap(5), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Text(a.tr("Inhalt:", "Contents:")).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
				for _, item := range tocItems {
					it := item
					active := a.helpTopic == it.id
					btn := ui.Button(it.label).Key("toc-" + it.id).Style(style.Padding(4, 8))
					if active {
						btn.Style(style.Background(withAlpha(style.Palette.Accent, 0.18)), style.BorderWidth(1), style.BorderColor(style.Palette.Accent))
					}
					btn.OnClick(func() {
						a.helpTopic = it.id
						ensureScroll(&a.widgets.helpScroll).ScrollTo(0, 0)
						a.notifyUI()
					})
				}
			})

			show := func(topic string) bool {
				return a.helpTopic == "all" || a.helpTopic == topic
			}

			ui.ScrollView().Key("help-scroll").TrackScroll(ensureScroll(&a.widgets.helpScroll)).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
					if show("overview") {
						helpSection(iconBookOpen, style.Palette.Accent,
							a.tr("Was MailCove macht · Überblick", "What MailCove Does · Overview"),
							[]string{
								a.tr("• MailCove ist dein eigenständiger nativer E-Mail-, Kalender- & Kontakte-Client: direkte IMAP/SMTP-Anbindung (IDLE), Google Kalender, CalDAV/CardDAV & iCal (.ics), Cron-Kalenderansicht mit Mini-Monat & Live-Meeting-Pill sowie optionale KI rechts.", "• MailCove is your standalone native email, calendar & contacts client: direct IMAP/SMTP (IDLE), Google Calendar, CalDAV/CardDAV & iCal (.ics), Cron-style calendar with mini-month & live-meeting pill, plus optional right-side AI."),
								a.tr("• Ruhige Inbox Zero Workflows: Mails zurückstellen („Zurückgestellt“), lokale „Wartet auf Antwort“-Erkennung ohne KI, Newsletter unter „Abos aufräumen“ abmelden, Quick-Filter und Quick-Regel-Assistent.", "• Calm Inbox Zero workflows: Snooze emails, local 0-token Waiting-for-Reply detection, Newsletter cleanup (“Subscriptions”), quick filters, and Quick-Rule Wizard."),
								a.tr("• KI bleibt strikt opt-in: Solange du keinen KI-Button klickst, läuft die App 100 % lokal direkt über IMAP/SMTP ohne Token-Verbrauch.", "• AI stays strictly opt-in: until you trigger an AI action, everything runs 100% locally via IMAP/SMTP with zero token usage."),
							},
						)
					}

					if show("local") {
						helpSection(iconShieldChk, style.Palette.Success,
							a.tr("1. 100% Lokal · Keine KI, 0 Tokens", "1. 100% Local · No AI, 0 Tokens"),
							[]string{
								a.tr("• Postfach-Sync (IMAP IDLE), Senden (SMTP), Anhänge, Ordner, Quick-Filter, Suche (⌘F), Befehlspalette (⌘K), Multi-Select, Schnellantwort (manuell), Aktivitäten-Log & Quelltext-Ansicht laufen komplett lokal.", "• Mailbox sync (IMAP IDLE), SMTP sending, attachments, folders, quick filters, search (⌘F), Command Palette (⌘K), multi-select, manual Quick Reply, Activity log, and raw source view run 100% locally."),
								a.tr("• Zurückstellen (Snooze), „Wartet auf Antwort“ (eigene gesendete Threads nach 2–30 Tagen), „Abos aufräumen“ (List-Unsubscribe), Tracking-Pixel-Blocker & S/MIME/OpenPGP arbeiten ohne KI-Tokens.", "• Snooze, Waiting-for-Reply (unanswered Sent threads after 2–30 days), Subscriptions cleanup (List-Unsubscribe), tracking-pixel blocking, and S/MIME/OpenPGP work with 0 AI tokens."),
								a.tr("• Quick-Regel-Assistent & Live-Preview prüfen Absender-/Betreff-/Header-Muster komplett lokal ohne KI-Tokens.", "• Quick-Rule Wizard & live preview evaluate sender/subject/header patterns completely locally without AI tokens."),
								a.tr("• Kalender (Google, CalDAV & .ics-Einladungen inkl. Frei/Belegt-Prüfung & Live-Meeting-Pill), Kontakte (vCard, CardDAV, Google Sync, Dubletten-Merge) & Benachrichtigungen kosten 0 Tokens.", "• Calendar (Google, CalDAV & .ics invites incl. free/busy check & live-meeting pill), Contacts (vCard, CardDAV, Google Sync, duplicate merge) & alerts cost 0 tokens."),
							},
						)
					}

					if show("ai") {
						helpSection(iconSparkles, style.Palette.Accent,
							a.tr("2. Wann KI & Tokens verwendet werden (Explizite Aktionen)", "2. When AI & Tokens Are Used (User-Triggered Actions)"),
							[]string{
								a.tr("• Einheitliches KI-Dock rechts: „Zusammenfassen“, „Übersetzen“, „Antwort-Entwurf“, „Termin“ & „Kontakte“ öffnen rechts im KI-Dock; in „Neue E-Mail“ / „Antworten“ sitzt ✨ KI-Hilfe ebenfalls rechts neben dem Editor. Schnellantwort-„Vorschläge“ starten nur nach Klick.", "• Consistent right-side AI dock: “Summarize”, “Translate”, “Draft reply”, “Event”, and “Contacts” appear in the right AI dock; in Compose/Reply, ✨ AI Assist docks beside the editor. Quick-Reply “Suggestions” run on click only."),
								a.tr("• Datenschutz-Grenze: Verschlüsselte (S/MIME / OpenPGP) und im Klartext entschlüsselte Mails werden niemals an ein KI-Modell oder MCP gesendet.", "• Privacy boundary: Encrypted (S/MIME / OpenPGP) and locally decrypted emails are never sent to any AI model or MCP."),
								a.tr("• Quick-Regel optional: Nur ein Klick auf „Mit KI verfeinern“ im Assistenten nutzt das Modell für komplexe Betreff-Muster.", "• Quick Rule optional: only clicking “Refine with AI” inside the wizard uses the model for complex patterns."),
								a.tr("• KI-Assistent & Schreib-Vorschläge: „Briefing“ und Chat nutzen das gewählte Modell; schreibende Aktionen (Entwurf speichern, Termin anlegen, Gelesen, Stern, Verschieben/Archiv) zeigen vorab einen Vorschlag und laufen erst nach Klick. Mails sendet die KI nie.", "• AI Assistant & write proposals: “Briefing” and chat use your selected model; write actions (save draft, create event, read, star, move/archive) always preview first and require your click. AI never sends emails."),
								a.tr("• Lokaler MCP-Server (mailcove --mcp): Externe Agenten (Claude Desktop, Cursor, Antigravity — 1-Klick-Setup in den Einstellungen) lesen per stdio ohne direktes Senden oder endgültiges Löschen.", "• Local MCP server (mailcove --mcp): External agents (Claude Desktop, Cursor, Antigravity — 1-click setup in Settings) connect over stdio and never send emails or permanently delete."),
							},
						)
					}

					if show("tokens") {
						helpSection(iconCpu, style.Palette.Warning,
							a.tr("3. Wo Tokens anfallen — Lokal vs. Cloud vs. CLI", "3. Where Tokens Apply — Local vs. Cloud vs. CLI"),
							[]string{
								a.tr("• Cloud-APIs (claude-api, gemini-api, openai): Verbrauchen bezahlte API-Tokens beim jeweiligen Anbieter.", "• Cloud APIs (claude-api, gemini-api, openai): Consume paid API tokens with that provider."),
								a.tr("• Lokale Modelle (ollama, openaicompat für MTPLX/Inkling, llama.cpp, LM Studio): Laufen komplett auf deinem Gerät — keine Cloud-Übertragung, 0 Token-Kosten.", "• Local models (ollama, openaicompat for MTPLX/Inkling, llama.cpp, LM Studio): Run entirely on your machine — no cloud traffic, 0 token cost."),
								a.tr("• CLI-Agenten (claude-cli, agy): Nutzen dein lokal installiertes CLI-Konto bzw. Abo.", "• CLI agents (claude-cli, agy): Use your locally installed CLI account or subscription."),
							},
						)
					}

					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if show("rules") {
						ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(7)).Children(func() {
								ui.Icon(iconFilter).Style(style.Width(15), style.Height(15), style.TextColor(style.Palette.Accent))
								ui.Text(a.tr("4. Quick-Regeln & Automatische Filter", "4. Quick Rules & Automatic Filters")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
								iconLabelBtn("help-rules", iconFilter, a.tr("Filterregeln verwalten", "Manage Filter Rules"), false, a.tr("Gespeicherte Filterregeln öffnen", "Open saved filter rules")).OnClick(func() {
									a.helpOpen = false
									a.OpenFilterRules(context.Background())
									a.notifyUI()
								})
							})
							for _, line := range []string{
								a.tr("• Workflow: Mehrere ähnliche Mails per Absender-Avatar (oder x / ⌘-Klick / Shift-Klick) markieren → „Quick-Regel“ klicken → Live-Preview prüfen → speichern & sofort anwenden.", "• Workflow: Select multiple similar emails by clicking sender avatars (or x / ⌘-click / Shift-click) → click “Quick Rule” → review live preview → save & apply immediately."),
								a.tr("• Sichere Voreinstellung: Standardaktion ist „In Papierkorb verschieben“, damit versehentliche Treffer wiederherstellbar bleiben. Breite Regeln brauchen eine zweite Bestätigung.", "• Safe default: Default action is “Move to Trash” so any unexpected match remains recoverable. Broad rules require a second confirmation."),
								a.tr("• Verwaltung: Alle gespeicherten Regeln findest du unter Einstellungen → Konten → Regeln (Pausieren, manuell Ausführen oder Löschen).", "• Management: View, pause, manually run, or delete all saved rules under Settings → Accounts → Rules."),
							} {
								ui.Text(line).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
							}
						})
					}

					if show("contacts") {
						helpSection(iconUserPlus, style.Palette.Accent,
							a.tr("5. Kontakte, vCard (.vcf), CardDAV/Google Sync & Footer-Erkennung", "5. Contacts, vCard (.vcf), CardDAV/Google Sync & Footer Extraction"),
							[]string{
								a.tr("• Eigener Arbeitsbereich „Kontakte“ in der oberen Leiste: Kontakte suchen, anlegen, bearbeiten, Dubletten zusammenführen und mit 1 Klick eine E-Mail schreiben.", "• Dedicated “Contacts” workspace in the top toolbar: search, create, edit contacts, merge duplicates, and compose an email with 1 click."),
								a.tr("• Import & Sync: vCard-Dateien (.vcf) importieren/exportieren, CardDAV oder Google Kontakte (über deine Google-Anmeldung) synchronisieren.", "• Import & Sync: import/export vCard (.vcf) files or sync CardDAV and Google Contacts."),
								a.tr("• Autocomplete im Verfassen-Dialog: Beim Tippen in „An:“ oder „CC:“ schlägt MailCove passende Kontakte und letzte Absender vor.", "• Compose autocomplete: typing in “To:” or “CC:” suggests matching contacts and recent senders."),
								a.tr("• KI-Footer-Erkennung: Klicke in einer Mail auf „KI ▾ → Kontakte erkennen“, um Kontaktdaten aus der Signatur zu extrahieren und fehlende Felder zu ergänzen.", "• AI footer extraction: click “AI ▾ → Extract contacts” on any email to extract signature details and fill missing fields after confirmation."),
							},
						)
					}

					if show("shortcuts") {
						a.renderShortcutHelp()
					}
				})
			})

			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				ui.Text(a.tr(
					"Datenschutz: Passwörter liegen im System-Schlüsselbund; Schreibaktionen, Assistent-Vorschläge & Regeln wirken erst nach deinem Klick.",
					"Privacy: passwords stay in your system keychain; write actions, assistant proposals and filters only take effect after your explicit click.",
				)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1))
				ui.PrimaryButton(a.tr("Verstanden", "Got it")).Key("help-close").OnClick(func() {
					a.helpOpen = false
					a.notifyUI()
				})
			})
		})
	})
}

func helpSection(ic *ui.SVG, clr style.Color, title string, lines []string) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(7)).Children(func() {
			ui.Icon(ic).Style(style.Width(15), style.Height(15), style.TextColor(clr))
			ui.Text(title).Style(style.FontSize(13), style.FontWeight(style.Bold))
		})
		for _, line := range lines {
			ui.Text(line).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		}
	})
}

// compactLocationTag shortens the folder/account chip in mail rows so the preview line keeps
// its room: only the leaf folder is shown, and INBOX is dropped when the account is shown.
func compactLocationTag(folder, account string) string {
	leaf := strings.TrimSpace(folder)
	if i := strings.LastIndexAny(leaf, "/."); i >= 0 && i < len(leaf)-1 {
		leaf = leaf[i+1:]
	}
	if account == "" {
		return leaf
	}
	if leaf == "" || strings.EqualFold(leaf, "INBOX") {
		return account
	}
	return leaf + " · " + account
}
