package nativeui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

func (a *App) renderOutboxModal() {
	a.modal(&a.outboxOpen, func() {
		ui.Column().Style(style.Width(a.modalW(620)), style.MaxHeight(a.modalH(520)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10)).Children(func() {
			a.modalHeader("ob-x", iconSend, a.tr("Postausgang", "Outbox"), "", nil, func() {
				a.outboxOpen = false
			})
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
									switch item.Status {
									case mailengine.OutboxStatusFailed:
										statusLbl = a.tr("Fehlgeschlagen", "Failed")
										statusCol = style.Palette.Danger
									case mailengine.OutboxStatusOutcomeUnknown:
										statusLbl = a.tr("Status unbekannt", "Outcome unknown")
										statusCol = style.Palette.Danger
									case mailengine.OutboxStatusSending:
										statusLbl = a.tr("Wird gesendet…", "Sending…")
										statusCol = style.Palette.Accent
									}
									if outboxScheduled(item, clockNow()) {
										ui.Text(a.tr("Geplant: ", "Scheduled: ")+a.formatSendAt(time.Unix(item.ScheduledAt, 0))).Style(style.FontSize(11), style.TextColor(style.Palette.Accent), style.FontWeight(style.Bold), style.NoShrink(true))
									} else {
										ui.Textf("%s · %dx", statusLbl, item.Attempts).Style(style.FontSize(11), style.TextColor(statusCol), style.FontWeight(style.Bold), style.NoShrink(true))
									}
								})
								if item.Status == mailengine.OutboxStatusOutcomeUnknown {
									ui.Text(a.tr(
										"Die Verbindung wurde während der Übertragung unterbrochen. Bitte prüfe zuerst den Ordner „Gesendet“, bevor du erneut sendest, um doppelte E-Mails zu vermeiden.",
										"The connection was interrupted during transmission. Please check your Sent folder before retrying to avoid duplicate emails.",
									)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Warning))
								}
								ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
									ui.Spacer()
									if a.readOnly {
										return
									}
									sending := item.Status == mailengine.OutboxStatusSending
									if item.ScheduledAt > 0 && item.Status != mailengine.OutboxStatusOutcomeUnknown {
										// A "send later" mail: back into the drafts rather than lost.
										ui.Button(a.tr("Zurück zu Entwürfen", "Back to Drafts")).Key("ob-drafts-" + item.ID).Style(tapStyle(style.Padding(3, 8))...).Disabled(a.outboxBusy || sending).OnClick(func() {
											defer a.notifyUI()
											a.OutboxToDrafts(context.Background(), item.ID)
										})
									} else {
										// Discarding deletes the composed mail for good: arm a confirm box first.
										ui.Button(a.tr("Verwerfen", "Discard")).Key("ob-del-" + item.ID).Style(append(tapStyle(style.Padding(3, 8)), style.TextColor(style.Palette.Danger))...).Disabled(a.outboxBusy || sending).OnClick(func() {
											a.armDestructive("outbox", item.ID)
											a.notifyUI()
										})
									}
									sendLbl := a.tr("Jetzt senden", "Send now")
									if item.Status == mailengine.OutboxStatusOutcomeUnknown || item.Status == mailengine.OutboxStatusFailed {
										sendLbl = a.tr("Erneut senden", "Retry")
									}
									ui.Button(sendLbl).Key("ob-now-" + item.ID).Style(tapStyle(style.Padding(3, 8))...).Disabled(a.outboxBusy || sending).OnClick(func() {
										defer a.notifyUI()
										a.OutboxSendNow(context.Background(), item.ID)
									})
								})
								if !a.readOnly && a.destructiveArmed("outbox", item.ID) {
									a.renderDestructiveConfirm("ob-del-box-"+item.ID, a.outboxDiscardWarning(item), a.tr("Endgültig verwerfen", "Discard permanently"), func() {
										a.DeleteOutboxItem(context.Background(), item.ID)
									})
								}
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
				hasAutoSendable := false
				now := clockNow()
				for _, it := range a.outboxItems {
					if !outboxScheduled(it, now) && it.Status != mailengine.OutboxStatusOutcomeUnknown && it.Status != mailengine.OutboxStatusSending {
						hasAutoSendable = true
						break
					}
				}
				if hasAutoSendable && !a.readOnly {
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
		// The preview, the rule banner and the save row follow the condition fields through their
		// signals: typing re-renders those sections only, not the whole window.
		ruleFields := a.quickRuleFieldsSig()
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
						a.textInput(&a.quickRuleFromText).Placeholder(a.tr("z. B. newsletter@shop.de, @domain.de (kommagetrennt)", "e.g. newsletter@shop.de, @domain.de (comma-separated)")).Key("qr-from").Style(style.Grow(1))
					})
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(a.tr("Betreff enthält", "Subject contains")).Style(style.Width(130), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						a.textInput(&a.quickRuleSubjectText).Placeholder(a.tr("optional, z. B. [Alert], Wochenangebot (kommagetrennt)", "optional, e.g. [Alert], Weekly Deals (comma-separated)")).Key("qr-subj").Style(style.Grow(1))
					})
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(a.tr("Header enthält", "Header contains")).Style(style.Width(130), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						a.textInput(&a.quickRuleHeaderText).Placeholder(a.tr("optional, z. B. List-Id: jira, X-Mailer: Atlassian", "optional, e.g. List-Id: jira, X-Mailer: Atlassian")).Key("qr-hdr").Style(style.Grow(1))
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

					if a.quickRuleInfo != "" {
						ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(withAlpha(style.Palette.Accent, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.35))).Children(func() {
							ui.Text(a.quickRuleInfo).Style(style.FontSize(11.5))
						})
					}
					ui.DynamicOn(ruleFields, func(k quickRuleFields) {
						a.applyQuickRuleFields(k)
						preview := a.QuickRulePreview()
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

							for i, w := range preview.Warnings {
								clr := style.Palette.Warning
								if w.Broad && preview.Destructive {
									clr = style.Palette.Danger
								}
								ui.Row().Key(fmt.Sprintf("qr-warn-%d", i)).Style(style.Width(style.Fill), style.Padding(6, 10), style.Radius(6), style.Background(withAlpha(clr, 0.14)), style.BorderWidth(1), style.BorderColor(withAlpha(clr, 0.45))).Children(func() {
									ui.Text(a.tr(w.DE, w.EN)).Style(style.FontSize(11.5), style.TextColor(clr))
								})
							}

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

			ui.DynamicOn(ruleFields, func(k quickRuleFields) {
				a.applyQuickRuleFields(k)
				preview := a.QuickRulePreview()
				blockReason := a.quickRuleSaveBlockReason(preview)
				errText := a.quickRuleError
				if errText == "" && blockReason != "" && preview.MarkedTotal > 0 {
					errText = blockReason
				}
				if errText != "" {
					ui.Text(errText).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
				}

				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					iconLabelBtn("qr-manage", iconFilter, a.tr("Filterregeln verwalten", "Manage Filter Rules"), false, a.tr("Gespeicherte MailCove-Regeln anzeigen und verwalten", "View and manage saved MailCove filter rules")).OnClick(func() {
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
	})
}

// renderCalDeleteModal asks before deleting a calendar event; recurring events offer
// "only this occurrence" vs "whole series".
func (a *App) renderCalDeleteModal() {
	a.modal(&a.calDelOpen, func() {
		ev := a.calDelEvent
		recurring := ev.IsRecurring || ev.RecurrenceID != ""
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
			if recurring {
				ui.Text(a.tr(
					"Dieser Termin gehört zu einer Serie. Soll nur dieses Vorkommen oder die ganze Serie gelöscht werden?",
					"This event is part of a series. Delete only this occurrence or the whole series?",
				)).Style(style.FontSize(12))
			}
			switch {
			case ev.CanNotify:
				a.checkbox(&a.calDelNotify, a.trf("Absage an %d Teilnehmer senden", "Send a cancellation to %d attendees", len(ev.Attendees))).Key("cd-notify")
				if !a.calDelNotify && a.calendarType(ev.CalendarID) == "microsoft" {
					a.microsoftTellsAttendees()
				}
			case ev.CanDecline:
				a.checkbox(&a.calDelNotify, a.trf("Absage an den Organisator senden (%s)", "Decline to the organizer (%s)", ev.Organizer)).Key("cd-notify")
				if !a.calDelNotify {
					ui.Text(a.tr("Der Termin verschwindet nur aus deinem Kalender; der Organisator erfährt nichts.", "The event only leaves your calendar; the organizer is not told.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				}
			}
			if a.calDelError != "" {
				ui.Text(a.calDelError).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
			}
			// On phones the buttons are 44pt high and stacked: "Only this occurrence" and "Delete whole
			// series" have very different outcomes and must not sit side by side under a thumb.
			phone := phoneTouchTargets()
			var btnRow ui.Element
			var btnStyle []style.Attr
			if phone {
				btnRow = ui.Column().Style(style.Width(style.Fill), style.Gap(8))
				btnStyle = []style.Attr{style.Width(style.Fill), style.MinHeight(44), style.Padding(8, 12)}
			} else {
				btnRow = ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center))
			}
			btnRow.Children(func() {
				if a.calDelBusy {
					ui.Spinner()
				}
				if !phone {
					ui.Spacer()
				}
				cancel := ui.Button(a.tr("Abbrechen", "Cancel")).Key("cd-cancel").Style(btnStyle...)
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
					occ := ui.Button(a.tr("Nur dieses Vorkommen", "Only this occurrence")).Key("cd-occ").Style(btnStyle...)
					if a.calDelBusy || ev.RecurrenceID == "" {
						occ.Disabled(true)
					}
					occ.OnClick(func() {
						if !a.calDelBusy && ev.RecurrenceID != "" {
							a.ConfirmDeleteCalendarEvent(context.Background(), backend.ScopeOccurrence)
						}
					})
					series := ui.PrimaryButton(a.tr("Ganze Serie löschen", "Delete whole series")).Key("cd-series").Style(append(btnStyle, style.Background(style.Palette.Danger))...)
					if a.calDelBusy {
						series.Disabled(true)
					}
					series.OnClick(func() {
						if !a.calDelBusy {
							a.ConfirmDeleteCalendarEvent(context.Background(), backend.ScopeSeries)
						}
					})
				} else {
					del := ui.PrimaryButton(a.tr("Löschen", "Delete")).Key("cd-del").Style(append(btnStyle, style.Background(style.Palette.Danger))...)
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
		ui.Column().Style(style.Width(a.modalW(720)), style.MaxHeight(a.modalH(760)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10)).Children(func() {
			a.modalHeader("help-x", iconHelp, a.tr("Hilfe · Überblick, Filterregeln & KI-Transparenz", "Help · Overview, Filter Rules & AI Transparency"), "", func() {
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
								a.tr("• MailCove ist dein eigenständiger nativer E-Mail-, Kalender- & Kontakte-Client: direkte IMAP/SMTP-Anbindung (IDLE), Google Kalender, Microsoft 365, CalDAV/CardDAV & iCal (.ics), Cron-Kalenderansicht mit Mini-Monat & Live-Meeting-Pill sowie optionale KI rechts.", "• MailCove is your standalone native email, calendar & contacts client: direct IMAP/SMTP (IDLE), Google Calendar, Microsoft 365, CalDAV/CardDAV & iCal (.ics), Cron-style calendar with mini-month & live-meeting pill, plus optional right-side AI."),
								a.tr("• Ruhige Inbox Zero Workflows: Mails zurückstellen („Zurückgestellt“), lokale „Wartet auf Antwort“-Erkennung ohne KI, Newsletter unter „Abos aufräumen“ abmelden, Quick-Filter und Quick-Regel-Assistent.", "• Calm Inbox Zero workflows: Snooze emails, local 0-token Waiting-for-Reply detection, Newsletter cleanup (“Subscriptions”), quick filters, and Quick-Rule Wizard."),
								a.tr("• KI bleibt strikt opt-in: Solange du keinen KI-Button klickst, läuft die App 100 % lokal direkt über IMAP/SMTP ohne Token-Verbrauch.", "• AI stays strictly opt-in: until you trigger an AI action, everything runs 100% locally via IMAP/SMTP with zero token usage."),
							},
						)
					}

					if show("local") {
						helpSection(iconShieldChk, style.Palette.Success,
							a.tr("1. 100% Lokal · Keine KI, 0 Tokens", "1. 100% Local · No AI, 0 Tokens"),
							[]string{
								a.withKeys(a.tr("• Postfach-Sync (IMAP IDLE), Senden (SMTP), Anhänge, Ordner, Quick-Filter, Suche{app.search}, Befehlspalette{app.palette}, Multi-Select, Schnellantwort (manuell), Aktivitäten-Log & Quelltext-Ansicht laufen komplett lokal.", "• Mailbox sync (IMAP IDLE), SMTP sending, attachments, folders, quick filters, search{app.search}, Command Palette{app.palette}, multi-select, manual Quick Reply, Activity log, and raw source view run 100% locally.")),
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
								a.withKeys(a.tr("• Ein KI-Schalter: ✦ KI oben rechts{app.assistant} öffnet den KI-Assistenten rechts. Er bekommt die geöffnete Mail als Kontext (Chip über dem Eingabefeld; × = ganzes Postfach & Kalender). „Übersetzen“ und die KI-Aktionen (Zusammenfassen, Antwort-Entwurf, Termin, Kontakte) stehen im ⋯-Menü der Mail; in „Neue E-Mail“ / „Antworten“ sitzt ✨ KI-Hilfe rechts neben dem Editor. Schnellantwort-„Vorschläge“ starten nur nach Klick.", "• One AI trigger: ✦ AI at the top right{app.assistant} opens the AI Assistant on the right. It gets the open email as context (chip above its input; × = whole mailbox & calendar). “Translate” and the AI actions (Summarize, Draft reply, Event, Contacts) are in the email's ⋯ menu; in Compose/Reply, ✨ AI Assist docks beside the editor. Quick-Reply “Suggestions” run on click only.")),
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
								a.tr("• Workflow: Mehrere ähnliche Mails per Absender-Avatar (oder ⌘-Klick / Shift-Klick) markieren → „Quick-Regel“ klicken → Live-Preview prüfen → speichern & sofort anwenden.", "• Workflow: Select multiple similar emails by clicking sender avatars (or ⌘-click / Shift-click) → click “Quick Rule” → review live preview → save & apply immediately."),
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

// outboxDiscardWarning names the unsent mail that "Discard" deletes for good.
func (a *App) outboxDiscardWarning(item backend.OutboxEntry) string {
	subj := strings.TrimSpace(item.Subject)
	if subj == "" {
		subj = a.tr("(Kein Betreff)", "(No subject)")
	}
	to := strings.Join(item.Recipients, ", ")
	return a.trf(
		"Ungesendete E-Mail „%s“ an %s endgültig verwerfen? Sie wird samt Anhängen gelöscht und kann nicht wiederhergestellt werden.",
		"Discard the unsent email “%s” to %s permanently? It is deleted with its attachments and cannot be restored.",
		subj, to,
	)
}
