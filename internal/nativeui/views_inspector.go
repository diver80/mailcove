package nativeui

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

func (a *App) renderMessageInspector() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
		if a.selSum.open {
			// The AI summary of the checked mails sits on top of the reading pane.
			ui.ScrollView().Key("selsum-pane").TrackScroll(a.scrollState("selsum-pane")).Style(style.Width(style.Fill), style.MaxHeight(420), style.NoShrink(true)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(12, 12, 0, 12)).Children(func() {
					a.renderSelectionSummaryCard()
				})
			})
		}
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
		if a.selectedMsg == nil {
			emptyStateView(iconMail,
				a.tr("Keine Mail ausgewählt", "No Email Selected"),
				a.tr(
					"Wähle links eine Nachricht aus, um Details, KI-Zusammenfassung, Antwort-Entwurf, Termin- oder Kontakterkennung zu starten.",
					"Select an email on the left to view details or trigger AI summary, reply draft, event, or contact extraction.",
				),
				func() {
					ui.Row().Style(style.Gap(14), style.Wrap(true), style.Align(style.Center), style.Padding(6, 0, 0, 0)).Children(func() {
						keycapHint(a.firstKeys("/", "mail.next", "mail.previous"), a.tr("Auswählen", "Select"))
						keycapHint(a.firstKeys("", "app.compose"), a.tr("Verfassen", "Compose"))
						keycapHint(a.firstKeys("", "app.palette"), a.tr("Befehle", "Commands"))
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
				a.renderInspectorActionBar(msg)

				a.renderFindBar(msg, ensureScroll(&a.widgets.inspectorScroll))
				ui.ScrollView().Key("insp-scroll").TrackScroll(ensureScroll(&a.widgets.inspectorScroll)).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(20, 24), style.Gap(14)).Children(func() {
						// Calm Reader Header with sender avatar + privacy/tracker pill
						ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
							subj := msg.Subject
							if subj == "" {
								subj = a.tr("(Kein Betreff)", "(No Subject)")
							}
							a.markFound(ui.Text(subj).Style(style.FontSize(19), style.FontWeight(style.Bold)).Selectable(), "subject", subj)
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
									if msg.Folder != "" || msg.Muted || msg.SnoozedUntil > clockNow().Unix() || hasPrivPill {
										ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
											if msg.Folder != "" {
												pillBadge(msg.Folder, style.Palette.Surface, style.Palette.TextMuted)
											}
											if msg.Muted {
												pillBadge(a.tr("Stumm", "Muted"), style.Palette.Surface, style.Palette.TextMuted)
											}
											if msg.SnoozedUntil > clockNow().Unix() {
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

						a.renderSignInCard(msg)
						a.renderWaitingFollowUpBanner(msg)
						a.renderSuggestionCard(msg)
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
					a.foundAll()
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
						inv := msg.ICSInvite
						if inv.RecurrenceRule != "" && inv.RecurrenceID == "" {
							// A series: what repeats, the next meeting and since when, not just its first date.
							st, _ := parseEventTime(inv.Start)
							if rec := recurrenceSummary(inv.RecurrenceRule, st.Local(), a.uiLang()); rec != "" {
								parts = append(parts, "↻ "+rec)
							}
							if inv.NextStart != "" {
								if when := formatInviteWhenLang(inv.AllDay, inv.NextStart, inv.NextEnd, a.uiLang()); when != "" {
									parts = append(parts, a.tr("Nächster Termin: ", "Next: ")+when)
								}
								if !st.IsZero() {
									parts = append(parts, a.tr("seit ", "since ")+inviteDate(st.Local(), a.uiLang()))
								}
							} else if when := formatInviteWhenLang(inv.AllDay, inv.Start, inv.End, a.uiLang()); when != "" {
								parts = append(parts, a.tr("ab ", "from ")+when)
							}
						} else if when := formatInviteWhenLang(inv.AllDay, inv.Start, inv.End, a.uiLang()); when != "" {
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
						iconLabelBtn("ics-join", iconLink, joinLabel, true, joinURL).OnClick(func() {
							_ = openExternalURL(joinURL)
						})
					}
				}
			})
			if a.isDirectMode() && a.readOnly {
				// RSVP sends an iTIP reply and writes calendars; the engine refuses it in read-only
				// mode, so the buttons are replaced by a hint instead of failing on click.
				ui.Row().Key("ics-readonly-hint").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Icon(iconLock).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.TextMuted))
					ui.Text(a.tr("Read-Only-Modus: Zusagen, Absagen und Übernehmen sind gesperrt. Zum Antworten Read-Only in den Einstellungen ausschalten.",
						"Read-only mode: accepting, declining and importing are blocked. Turn off read-only in Settings to reply.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1))
				})
			} else if a.isDirectMode() {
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
						iconLabelBtn("ics-import", iconCalPlus, a.tr("Nur übernehmen", "Import Only"), false, a.tr("Termin ohne E-Mail-Antwort in den gewählten Kalender übernehmen", "Import event into selected calendar without sending RSVP")).OnClick(func() {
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
	if a.hasInspectorAIContent() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(14), style.Radius(10), style.BorderWidth(1), style.BorderColor(style.Palette.Accent), style.Background(style.Palette.Surface), style.Gap(10)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Icon(iconSparkles).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.Accent))
				ui.Text(a.tr("KI-Analyse", "AI Analysis")+" ("+inspectorModeLabelLang(a.inspectorMode, a.uiLang())+")").Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent), style.Grow(1))
				if a.inspectorLoading {
					ui.Spinner()
				}
				ghostIconBtn("insp-ai-close", iconX, a.tr("Schließen", "Close"), ghostNeutral, false, false).OnClick(func() {
					defer a.notifyUI()
					a.clearInspectorAI()
				})
			})
			if a.inspectorError != "" {
				ui.Text(a.inspectorError).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
			}
			if a.inspectorResult != "" {
				a.widgets.mdInspector.ShareSelection = a.isPhone()
				markdown.View(a.inspectorResult, a.aiAnswerMarkdownOpts(&a.widgets.mdInspector))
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
						softBtn("insp-ai-draft", iconCheck, a.tr("Als Entwurf speichern", "Save Draft"), a.tr("Im Entwürfe-Ordner speichern", "Save to Drafts folder")).OnClick(func() {
							defer a.notifyUI()
							a.SaveDraft(context.Background(), backend.ComposeRequest{
								AccountID:        msg.AccountID,
								ReplyToMessageID: msg.ID,
								ReplyType:        "reply",
								AlwaysBCC:        true,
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
					softBtn("insp-ai-move", iconFolderInput, a.tr("Verschieben nach ", "Move to ")+name, a.tr("Von der KI vorgeschlagen", "Suggested by AI")).OnClick(func() {
						defer a.notifyUI()
						a.ApplyInspectorMove(context.Background())
					})
				})
			}
			if a.inspectorEvent != nil && !a.readOnly {
				ui.Row().Style(style.Gap(8)).Children(func() {
					iconLabelBtn("insp-ai-event", iconCalPlus, a.tr("Termin übernehmen: ", "Add Event: ")+a.inspectorEvent.Title, true, "").OnClick(func() {
						a.openInspectorEvent(msg)
					})
				})
			}
		})
	}

}

// openInspectorEvent opens the new-event form with the event the AI found in msg. The mail's
// people are the likely attendees; inviting them stays a choice of its own. All of it happens
// inside the open guard: while another event form holds unsaved edits, the guard only asks, and
// that form must not get these attendees. The form is shown afresh once it is filled.
func (a *App) openInspectorEvent(msg *backend.MessageDetail) {
	if a.inspectorEvent == nil {
		return
	}
	prefill := *a.inspectorEvent
	atts := a.mailParticipants(msg)
	a.guardEventOpen(func() {
		a.openNewEventModalImpl(&prefill)
		a.resetEventAttendees(atts)
		a.eventSendInvites = false
		a.eventBaseline = a.eventSnapshot() // the prefill is no unsaved edit (as OpenNewEventOnDateHour)
		a.notifyUI()
	})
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
		for i, att := range msg.Attachments {
			attCopy := att
			lbl := fmt.Sprintf("%s (%s)", attCopy.Name, formatByteSize(attCopy.Size))
			if a.isDirectMode() {
				if isPreviewableAttachmentName(attCopy.Name) {
					isImgAtt := isImageAttachmentName(attCopy.Name)
					ui.Row().Key(fmt.Sprintf("att-pair-%d", i)).Style(style.Gap(2), style.Align(style.Center)).Children(func() {
						pvBtn := softBtn(fmt.Sprintf("att-pv-%d", i), iconBookOpen, lbl, a.tr("Anhang direkt in der App ansehen", "Preview attachment in app"))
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
							softIconBtn(fmt.Sprintf("att-save-%d", i), iconDownload, a.tr("Speichern unter…", "Save to…")).OnClick(func() {
								defer a.notifyUI()
								a.SaveAttachmentCopy(context.Background(), msg.ID, attCopy.PartName, attCopy.Name)
							})
						} else {
							softIconBtn(fmt.Sprintf("att-dl-%d", i), iconDownload, a.tr("In ~/Downloads speichern & öffnen", "Save to ~/Downloads & open")).OnClick(func() {
								defer a.notifyUI()
								a.DownloadAndOpenAttachment(context.Background(), msg.ID, attCopy.PartName, attCopy.Name)
							})
						}
					})
				} else {
					softBtn(fmt.Sprintf("att-dl-%d", i), iconDownload, lbl, a.tr("In ~/Downloads speichern & öffnen", "Save to ~/Downloads & open")).OnClick(func() {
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
								btn := iconLabelBtn(fmt.Sprintf("ct-enrich-%d", idx), iconCheck, a.tr("Daten vervollständigen", "Complete Missing Fields"), true, a.tr("Nur fehlende Felder im bestehenden Kontakt ergänzen", "Only add missing fields to existing contact"))
								if a.contactsBusy {
									btn.Disabled(true)
								}
								btn.OnClick(func() {
									defer a.notifyUI()
									a.ApplyContactProposal(context.Background(), idx)
								})
							} else {
								btn := iconLabelBtn(fmt.Sprintf("ct-import-%d", idx), iconUserPlus, a.tr("Kontakt importieren", "Import Contact"), true, a.tr("Neuen Kontakt im Adressbuch anlegen", "Create new contact in address book"))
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
