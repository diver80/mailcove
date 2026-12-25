package nativeui

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

func (a *App) renderMailWorkspace() {
	c := ui.Current()
	t := currentTheme(c)
	ui.Split(a.splitSig(&a.mailSplit), func() {
		// Message list column
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
			checked := a.CheckedMessageIDs()
			searching := a.searchActive()
			visibleIdx := a.visibleMessageIndices()
			// The chips stay while searching and while a filter leaves no mail (to reset it).
			showFilterBar := len(a.messages) > 0 || a.mailListFilter != 0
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
					selTip := a.withKey(a.tr("Alle sichtbaren Mails auswählen", "Select all visible emails"), "mail.check-all")
					if allChecked {
						selTip = a.withKey(a.tr("Auswahl aufheben", "Clear selection"), "mail.check-all")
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
					if a.currentViewUnreadCount() > 0 {
						ghostIconBtn("list-mark-all-read", iconMailOpen, a.tr("Alle in dieser Ansicht als gelesen markieren", "Mark all in this view as read"), ghostNeutral, false, false).OnClick(func() {
							defer a.notifyUI()
							a.MarkCurrentViewAllRead(context.Background())
						})
					}
				}
				if trashAcc := a.currentTrashAccountID(); !searching && trashAcc != "" && a.isDirectMode() && len(a.messages) > 0 && !a.readOnly {
					btn := softBtn("trash-empty", nil, a.tr("Papierkorb leeren…", "Empty Trash…"), "").Style(style.Padding(3, 8))
					btn.OnClick(func() {
						a.OpenEmptyFolderDialog(trashAcc, "trash")
						a.notifyUI()
					})
				}
				if spamAcc := a.currentSpamAccountID(); !searching && spamAcc != "" && a.isDirectMode() && len(a.messages) > 0 && !a.readOnly {
					btn := softBtn("spam-empty", nil, a.tr("Spam leeren…", "Empty Spam…"), "").Style(style.Padding(3, 8))
					btn.OnClick(func() {
						a.OpenEmptyFolderDialog(spamAcc, "spam")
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
						attrs := []style.Attr{style.Padding(3, 9), style.Radius(6), style.TextColor(style.Palette.TextMuted),
							style.Hover(style.Background(style.Palette.SurfaceHover), style.TextColor(style.Palette.Text))}
						if active {
							attrs = append(attrs, style.Background(withAlpha(style.Palette.Accent, 0.16)), style.TextColor(style.Palette.Accent),
								style.Hover(style.Background(withAlpha(style.Palette.Accent, 0.22)), style.TextColor(style.Palette.Accent)))
						}
						b := ui.ButtonBase().Key(key).Style(attrs...).Label(label)
						b.Children(func() {
							txt := []style.Attr{style.FontSize(12.5), style.SingleLine(true)}
							if active {
								txt = append(txt, style.FontWeight(style.Bold))
							}
							ui.Text(label).Style(txt...)
						})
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
			// It follows the submitted search (lastSearchQuery, set on Enter with a view refresh), not
			// the typed text, which changes without a refresh and would show the bar too late or stale.
			if q := strings.TrimSpace(a.lastSearchQuery); q != "" && a.engineReady {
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
			if u := a.visibleUndo(); u != nil {
				ui.Row().Key("undo-bar").Style(style.Width(style.Fill), style.Padding(6, 10), style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.Background(withAlpha(style.Palette.Accent, 0.10)), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
					ui.Icon(iconUndo).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.Accent), style.NoShrink(true))
					ui.Text(u.Label).Style(style.FontSize(11.5), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
					undoBtn := ui.Button(a.withKey(a.tr("Rückgängig", "Undo"), "app.undo")).Key("undo-do").Style(style.Padding(2, 8))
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
						ui.Button(allBtnLbl).Key("bulk-select-all").Style(style.Padding(2, 7)).Tooltip(a.withKey(a.tr("Alle sichtbaren Mails auswählen / abwählen", "Select / deselect all visible emails"), "mail.check-all")).OnClick(func() {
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
						if a.aiActionsVisible() {
							iconBtn("bulk-ai", iconSparkles, a.tr("KI: Auswahl zusammenfassen", "AI: Summarize selection"), style.Palette.Accent, a.selSum.loading).OnClick(func() {
								defer a.notifyUI()
								a.RunSelectionSummary(context.Background())
							})
						}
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
							readIcon, readTip, readTarget := iconMailOpen, a.withKey(a.tr("Markierte als gelesen markieren", "Mark selected as read"), "mail.toggle-read"), true
							readClr := style.Palette.Accent
							if !anyUnread {
								readIcon, readTip, readTarget = iconMailUnread, a.withKey(a.tr("Markierte als ungelesen markieren", "Mark selected as unread"), "mail.toggle-read"), false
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
							starIcon, starClr, starTip := iconStarFilled, style.Palette.Warning, a.withKey(a.tr("Markierung entfernen", "Remove star"), "mail.star")
							if anyUnflagged {
								starIcon, starClr, starTip = iconStar, style.Color{}, a.withKey(a.tr("Markierte mit Stern markieren", "Star selected"), "mail.star")
							}
							iconBtn("bulk-star", starIcon, starTip, starClr, !anyUnflagged).OnClick(func() {
								flagVal := anyUnflagged
								a.PerformBatchAction(context.Background(), checked, backend.MessageActionsRequest{Flagged: &flagVal}, a.tr("Markierung aktualisiert", "Star updated"))
								a.ClearMailSelection()
								a.notifyUI()
							})
							iconBtn("bulk-arch", iconArchive, a.withKey(a.tr("Markierte archivieren", "Archive selected"), "mail.archive"), style.Color{}, false).OnClick(func() {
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
							nowUnix := clockNow().Unix()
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

							iconBtn("bulk-move", iconFolderInput, a.withKey(a.tr("Markierte verschieben nach…", "Move selected to…"), "mail.move"), style.Color{}, false).OnClick(func() {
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
						if a.mailListFilter != 0 {
							return a.tr("Für den aktiven Filter liegen aktuell keine passenden Mails vor.", "No emails match the active filter right now.")
						}
						if n := a.accountsNeedingPasswordCount(); n > 0 && n >= len(a.accounts) {
							return a.tr("Deine importierten Konten brauchen noch ihr Passwort – tippe oben auf den Hinweis.", "Your imported accounts still need their password – use the notice above.")
						}
						return a.tr("Hier ist gerade nichts. Neue Mails erscheinen automatisch – oder klicke auf Aktualisieren.", "Nothing here right now. New emails appear automatically – or click Refresh.")
					}(),
					func() {
						if a.mailListFilter != 0 {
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
			crossAccount := a.isUnifiedMultiAccountView()
			outboundView := a.isCurrentViewOutbound()
			showSnippet := a.cfg.App.EffectiveListSnippets()
			nowUnix := clockNow().Unix()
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
					if crossAccount && m.AccountID != "" {
						barClr := withAlpha(a.accountColor(m.AccountID), 0.78)
						if selected && !isChecked {
							barClr = a.accountColor(m.AccountID)
						}
						ui.Box().Key("acc-bar-"+m.ID).Style(style.Width(3), style.Height(38), style.Radius(2), style.Margin(0, 0, 0, 3), style.Background(barClr), style.NoShrink(true))
					} else if selected && !isChecked {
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
					hasSuggestion := a.openSuggestion(m.ID) != nil
					hasTags := m.Muted || hasSnooze || hasFocusRead || hasWaiting || hasFolder || triageCol != "" || hasSuggestion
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
									sTip := a.withKey(a.tr("Markierung entfernen", "Remove star"), "mail.star")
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
								if m.Muted {
									miniTag(a.tr("Stumm", "Muted"), style.Palette.TextMuted, withAlpha(style.Palette.TextMuted, 0.14))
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
								if hasSuggestion {
									a.renderSuggestionTag(m.ID)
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
		if !failed {
			ui.Spinner()
		}
		if a.accountsLoaded {
			ui.Text(a.tr("Lade Nachrichten…", "Loading messages…")).Style(style.FontSize(15), style.FontWeight(style.Bold))
		} else {
			startupLoadingText(a)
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
		if msg != "" {
			ui.Text(msg).Style(style.FontSize(11.5), style.TextColor(style.Palette.Danger))
		}
		ui.PrimaryButton(a.tr("Erneut versuchen", "Try again")).Key("startup-retry").Style(style.MinHeight(44)).OnClick(func() {
			a.RefreshAll(context.Background())
		})
	})
}

// startupLoadingText is the same before and after the engine answers, so a start shows one steady
// screen instead of texts replacing each other.
func startupLoadingText(a *App) {
	ui.Text(a.tr("MailCove lädt deine Konten…", "MailCove is loading your accounts…")).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextAlign(style.Center))
}

// renderOfflineBanner fills the main view while the engine is not ready: loading on a normal
// start, an error with a retry once starting failed.
func (a *App) renderOfflineBanner() {
	if a.lastError == "" && (a.refreshing || a.lastSync.IsZero()) {
		ui.Column().Key("startup-loading").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(28), style.Gap(10)).Children(func() {
			ui.Spinner()
			startupLoadingText(a)
		})
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(28), style.Gap(10)).Children(func() {
		if a.lastError == "" {
			ui.Text(a.tr("MailCove ist noch nicht bereit", "MailCove is not ready yet")).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextAlign(style.Center))
		} else {
			ui.Text(a.tr("MailCove konnte nicht starten", "MailCove could not start")).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(style.Palette.Danger))
			ui.Text(a.lastError).Style(style.FontSize(13), style.TextColor(style.Palette.Text))
			ui.Text(a.tr(
				"Deine Mails und Einstellungen sind nicht verloren. Versuche es erneut; hilft das nicht, beende MailCove und starte es neu.",
				"Your emails and settings are not lost. Try again; if that does not help, quit MailCove and start it again.",
			)).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
		}
		ui.PrimaryButton(a.tr("Erneut versuchen", "Try again")).Key("retry-conn").OnClick(func() {
			a.RefreshAll(context.Background())
		})
	})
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
		if act, ok := triageNavAction(a.navID); ok {
			return a.triageViewTitle(act)
		}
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
