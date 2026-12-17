package nativeui

import (
	"context"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/copilot"
)

func (a *App) renderCopilotPane() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(280), s.Background(s.Palette.Surface)).Children(func() {
		a.sidePanelHeader("cp-hd", iconSparkles, a.tr("KI-Assistent", "AI Assistant"),
			func() { a.renderCopilotModelPill("cp-model-pill") },
			func() { a.renderCopilotHeaderActions(false) },
			a.tr("KI-Assistent schließen (⌘J)", "Close AI Assistant (⌘J)"),
			func() { a.showCopilot = false })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.copilotModelOpen {
			ui.Column().Key("cp-settings").Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.Background(s.Palette.Background), s.BorderColor(s.Palette.
				Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				a.renderCopilotModelSettings()
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !a.isPhone() && isMailNav(a.navID) && a.selectedMsg != nil && a.hasInspectorAIContent() {
			ui.ScrollView().Key("cp-insp-scroll").TrackScroll(a.scrollState("cp-insp-scroll")).Style(s.Width(s.Fill), s.MaxHeight(340), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12)).Children(func() {
					a.renderInspectorAIResult(a.selectedMsg)
				})
			})
		}
		a.renderCopilotChat(false)
	})
}

// renderCopilotHeaderActions shows stop (while streaming) or clear chat in the panel header.
func (a *App) renderCopilotHeaderActions(phone bool) {
	if a.chatStreaming {
		ui.Spinner()
		ghostIconBtn("cp-stop", iconStop, a.tr("Generierung stoppen", "Stop generating"), ghostDanger, false, false).OnClick(func() {
			if a.chatCancel != nil {
				a.chatCancel()
			}
		})
	} else if len(a.chatEntries) > 0 {
		ghostIconBtn("cp-clear", iconTrash, a.tr("Chat leeren", "Clear chat"), ghostNeutral, false, false).OnClick(func() {
			a.ClearChat()
			a.notifyUI()
		})
	}
}

// copilotModelLabel is the short "backend · model" text of the model pill.
func (a *App) copilotModelLabel() string {
	backend := strings.TrimSpace(a.providerLabel)
	if backend == "" {
		backend = strings.TrimSpace(a.agentBackend)
	}
	model := strings.TrimSpace(a.agentModel)
	if model == "" {
		model = a.tr("Standard", "Default")
	}
	if backend == "" {
		return truncateText(model, 34)
	}
	return truncateText(backend+" · "+model, 34)
}

// renderCopilotModelPill shows the active backend/model under the panel title; a click
// unfolds the provider and model settings, which stay out of the way otherwise.
func (a *App) renderCopilotModelPill(key string) {
	// The header has little room: the pill names the model (the backend while it uses its
	// default); the tooltip spells out both.
	label := a.copilotModelLabel()
	if m := strings.TrimSpace(a.agentModel); m != "" {
		label = truncateText(m, 28)
	}
	tip := a.copilotModelLabel() + " — " + a.tr("KI-Anbieter und Modell wählen", "Choose AI provider and model")
	if a.copilotSessionOverride() {
		label += a.tr(" (Sitzung)", " (session)")
		tip += a.tr(" · gerade nur für diese Sitzung gewählt", " · picked for this session only")
	}
	a.sidePanelPill(key, label, tip, a.copilotModelOpen, func() {
		a.copilotModelOpen = !a.copilotModelOpen
	})
}

// renderCopilotControls is the phone's settings strip: the model pill and, unfolded, the
// provider and model choice (the quick prompts live in the chat's empty state).
func (a *App) renderCopilotControls(phone bool) {
	a.renderCopilotModelPill("ph-cp-model-pill")
	if a.copilotModelOpen {
		a.renderCopilotModelSettings()
	}
}

// renderCopilotModelSettings shows the provider and model choice.
func (a *App) renderCopilotModelSettings() {
	cliHint, hasCLIHint := ai.CLIModelHints(a.agentBackend)
	sidePanelSectionLabel(a.tr("Anbieter & Modell", "Provider & model"))
	ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
		if len(a.providerLabels) > 0 {
			a.selectValue(a.providerLabel, a.providerLabels, func(picked string) {
				a.selectProvider(context.Background(), picked)
			}).Key("cp-prov").Style(s.Grow(1), s.MinWidth(0))
		}
		if len(a.modelChoices) > 0 {
			a.selectBox(&a.agentModel, a.modelChoices).Key("cp-model").Style(s.Grow(1), s.MinWidth(0))
		} else {
			ph := a.tr("Modell…", "Model…")
			if hasCLIHint {
				ph = a.tr(cliHint.PlaceholderDE, cliHint.PlaceholderEN)
			}
			a.textInput(&a.agentModel).Placeholder(ph).Key("cp-model-in").Style(s.Grow(1), s.MinWidth(0))
		}
		if !hasCLIHint {
			ref := iconBtn("cp-models-ref", iconRefresh, a.tr("Modelle neu laden", "Reload models"), s.Color{}, false)
			if a.modelsLoading {
				ref.Disabled(true)
			}
			ref.OnClick(func() {
				if !a.modelsLoading {
					a.LoadModelsAsync(context.Background())
					a.notifyUI()
				}
			})
		}
	})
	if hasCLIHint {
		a.renderCLIModelHintChips("cp-cli-m", &a.agentModel, cliHint)
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.modelsError != "" {
		ui.Text(a.tr("Modelle nicht ladbar: ", "Could not load models: ")+a.modelsError).Style(s.FontSize(11), s.TextColor(s.Palette.Warning))
	}
	if a.copilotSessionOverride() {
		ui.Text(a.tr("Nur für diese Sitzung: gilt bis zum Neustart für Chat und Schreiben mit KI. Gespeichert ist ", "This session only: applies to chat and writing with AI until restart. Saved is ")+a.providerSummary(a.agentSaved)+".").
			Style(s.FontSize(11), s.TextColor(s.Palette.Warning))
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
			ui.Button(a.copilotSaveLabel()).Key("cp-prov-save").OnClick(func() {
				a.saveCopilotProvider()
				a.notifyUI()
			})
			ui.Button(a.tr("Zurücksetzen", "Reset")).Key("cp-prov-reset").OnClick(func() {
				a.resetCopilotProvider(context.Background())
				a.notifyUI()
			})
		})
	} else {
		ui.Text(a.tr("Gespeicherte Auswahl. Ein Wechsel hier gilt nur für diese Sitzung; dauerhaft unter Einstellungen → KI & Sync.", "Saved choice. Switching here applies to this session only; to keep it, use Settings → AI & Sync.")).
			Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
	}
}

// renderCopilotSuggestions lists the quick prompts as full-width rows.
func (a *App) renderCopilotSuggestions() {
	busy := a.chatStreaming
	ui.Column().Key("cp-sugg").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		if a.selectedMsg != nil && !a.copilotMailDetached() {
			a.sidePanelSuggestion("qp-sel", iconMail, a.tr("Diese Mail", "This email"),
				a.tr("Zusammenfassen und nächsten Schritt vorschlagen", "Summarize and suggest the next step"), busy, func() {
					a.SendCopilotPrompt(context.Background(), a.tr(
						"Fasse die aktuell ausgewählte Mail zusammen und schlage die nächste sinnvolle Aktion oder einen Antwort-Entwurf vor.",
						"Summarize the currently selected email and suggest the next best action or reply draft.",
					))
				})
		}
		if checkedCount := len(a.CheckedMessageIDs()); checkedCount > 0 {
			a.sidePanelSuggestion("qp-checked", iconCheck, a.trf("%d markierte Mails", "%d selected emails", checkedCount),
				a.tr("Zusammenhänge und offene Aktionen", "Connections and open action items"), busy, func() {
					a.SendCopilotPrompt(context.Background(), a.trf(
						"Fasse die %d markierten Mails kurz zusammen, zeige Zusammenhänge und nenne offene Aktionen.",
						"Briefly summarize the %d marked emails, highlight connections, and list open action items.",
						checkedCount,
					))
				})
		}
		a.sidePanelSuggestion("qp-action", iconBolt, a.tr("Action-Mails", "Action emails"),
			a.tr("Was braucht heute eine Antwort von mir?", "What needs a reply from me today?"), busy, func() {
				a.SendCopilotPrompt(context.Background(), a.tr(
					"Welche ungelesenen Mails erfordern heute eine Antwort oder Entscheidung von mir?",
					"Which unread emails require a reply or decision from me today?",
				))
			})
		a.sidePanelSuggestion("qp-free", iconCal, a.tr("Freie Slots", "Free slots"),
			a.tr("Freie Zeitfenster heute und morgen", "Free time today and tomorrow"), busy, func() {
				a.SendCopilotPrompt(context.Background(), a.tr(
					"Prüfe meinen Kalender für heute und morgen und nenne freie Zeitfenster.",
					"Check my calendar for today and tomorrow and list free time slots.",
				))
			})
		a.sidePanelSuggestion("qp-followup", iconReply, a.tr("Follow-ups", "Follow-ups"),
			a.tr("Wo warte ich noch auf Rückmeldung?", "Where am I still waiting for a reply?"), busy, func() {
				a.SendCopilotPrompt(context.Background(), a.tr(
					"Prüfe meine letzten Mails der vergangenen 7 Tage: Wo warte ich noch auf eine Rückmeldung oder sollte nachfassen? Liste konkrete offene Threads mit Empfänger und schlage bei Bedarf Nachfass-Entwürfe vor.",
					"Check my recent emails from the last 7 days: where am I still waiting for a reply or need to follow up? List open threads with recipients and offer follow-up drafts if helpful.",
				))
			})
		a.sidePanelSuggestion("qp-brief", iconBookOpen, a.tr("Tagesbriefing", "Daily briefing"),
			a.tr("Mails, Termine und offene Punkte von heute", "Today's mail, events and open items"), busy, func() {
				a.OpenDayBriefing(context.Background())
			})
	})
}

// renderCopilotChat shows the conversation and the composer below it.
func (a *App) renderCopilotChat(phone bool) {
	// Streaming chat log
	chatSc := ensureScroll(&a.widgets.chatScroll)
	if a.chatStreaming && chatSc.Y() >= chatSc.MaxY()-2 {
		chatSc.ScrollTo(0, math.MaxFloat32)
	}
	ui.ScrollView().Key("cp-scroll").TrackScroll(chatSc).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(a.chatEntries) == 0 {
				ui.Column().Key("cp-empty").Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(4, 2)).Children(func() {
						ui.Text(a.tr("Wie kann ich helfen?", "How can I help?")).Style(s.FontSize(15), s.FontWeight(s.Bold))
						ui.Text(a.tr(
							"Live-Zugriff auf Mail & Kalender. Schreibende Aktionen schlage ich nur vor — ausgeführt wird erst nach deinem Klick.",
							"Live access to mail & calendar. Write actions are only proposed — nothing runs until you click.",
						)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
					sidePanelSectionLabel(a.tr("Vorschläge", "Suggestions"))
					a.renderCopilotSuggestions()
				})
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, entry := range a.chatEntries {
				e := entry
				if e.Role == "user" {
					ui.Row().Key(e.ID).Style(s.Width(s.Fill)).Children(func() {
						ui.Spacer()
						ui.Column().Style(s.Padding(9, 12), s.Radius(10), s.Background(withAlpha(s.Palette.Accent, 0.22)), s.BorderWidth(1), s.BorderColor(withAlpha(s.Palette.Accent, 0.45))).Children(func() {
							ui.Text(e.Content).Style(s.FontSize(12.5)).Selectable()
						})
					})
					continue
				}
				ui.Column().Key(e.ID).Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(10), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8)).Children(func() {
					if len(e.Tools) > 0 {
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
							for _, tr := range e.Tools {
								lbl := "⚙ " + tr.Name
								bg, fg := withAlpha(s.Palette.Warning, 0.16), s.Palette.Warning
								if tr.Done {
									lbl = "✓ " + tr.Name
									if tr.Summary != "" {
										lbl += ": " + tr.Summary
									}
									bg, fg = withAlpha(s.Palette.Success, 0.16), s.Palette.Success
								}
								pillBadge(lbl, bg, fg)
							}
						})
					}
					if e.Status != "" {
						ui.Text(e.Status).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					}
					if e.Error != "" {
						ui.Text(a.tr("Fehler: ", "Error: ")+e.Error).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
					}
					if e.Content != "" {
						opts := a.chatMarkdownOpts(e.ID, e.Streaming)
						if e.Streaming {
							markdown.Stream(e.Content, false, opts)
						} else {
							markdown.View(e.Content, opts)
						}
					}
					for _, id := range e.ActionIDs {
						if pa := a.pendingActions[id]; pa != nil {
							a.renderActionCard(id, pa)
						}
					}
				})
			}
		})
	})

	// Composer pinned at the bottom.
	ph := a.tr("Frag deinen KI-Assistenten…", "Ask your AI Assistant…")
	hint := a.tr("⌘↩ zum Senden", "⌘↩ to send")
	if phone {
		hint = ""
	}
	a.sidePanelComposer(sidePanelComposerOpts{
		Key:         "cp-input",
		Text:        &a.chatInput,
		Placeholder: ph,
		Focus:       &a.focusChat,
		Busy:        a.chatStreaming,
		SendLabel:   a.tr("Senden", "Send"),
		SendIcon:    iconSend,
		SendTip:     a.tr("Nachricht senden (⌘Enter)", "Send message (⌘Enter)"),
		Hint:        hint,
		Above: func() {
			a.renderCopilotMailChip()
			checkedCount := len(a.CheckedMessageIDs())
			if checkedCount == 0 {
				return
			}
			ui.Row().Key("cp-ctx-checked").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(4, 8), s.Radius(6), s.Background(withAlpha(s.Palette.Accent, 0.12)), s.BorderWidth(1), s.BorderColor(withAlpha(s.Palette.Accent, 0.35))).Children(func() {
				ui.Icon(iconCheck).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Accent), s.NoShrink(true))
				ctxLbl := a.trf("Kontext: %d markierte Mails", "Context: %d marked emails", checkedCount)
				if checkedCount == 1 {
					ctxLbl = a.tr("Kontext: 1 markierte Mail", "Context: 1 marked email")
				} else if checkedCount > copilot.MaxCheckedContextMessages {
					ctxLbl = a.trf("Kontext: %d von %d markierten Mails", "Context: %d of %d marked emails", copilot.MaxCheckedContextMessages, checkedCount)
				}
				ui.Text(ctxLbl).Style(s.FontSize(11), s.TextColor(s.Palette.Accent), s.Grow(1), s.SingleLine(true))
			})
		},
		OnSubmit: func(bool) {
			a.SendCopilotPrompt(context.Background(), a.chatInput)
		},
	})
}

// renderCopilotMailChip shows which mail the assistant gets as context, right above its input:
// the open mail's subject (it follows the selection) with an × that detaches this mail,
// switching the chat to the whole mailbox & calendar, and then a pill that attaches it again.
// Opening another mail makes that one the context.
func (a *App) renderCopilotMailChip() {
	msg := a.selectedMsg
	if msg == nil || !isMailNav(a.navID) {
		return
	}
	if a.copilotMailDetached() {
		lbl := a.tr("+ Aktuelle Mail anhängen", "+ Attach current email")
		b := ui.ButtonBase().Key("cp-ctx-attach").Style(s.Padding(3, 9), s.Radius(6), s.Align(s.Center), s.TextColor(s.Palette.TextMuted),
			s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
			s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text))).
			Label(lbl).Tooltip(a.tr("Die geöffnete Mail wieder als Kontext mitgeben", "Give the open email to the assistant as context again"))
		b.Children(func() {
			ui.Text(lbl).Style(s.FontSize(11), s.SingleLine(true))
		})
		b.OnClick(func() {
			a.copilotDetachedID = ""
			a.notifyUI()
		})
		return
	}
	subj := strings.TrimSpace(msg.Subject)
	if subj == "" {
		subj = a.tr("(Kein Betreff)", "(No Subject)")
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		a.renderCopilotMailChipBody(subj)
	})
}

func (a *App) renderCopilotMailChipBody(subj string) {
	ui.Row().Key("cp-ctx-mail").Style(s.Shrink(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6), s.Padding(3, 4, 3, 8), s.Radius(6),
		s.Background(withAlpha(s.Palette.Accent, 0.12)), s.BorderWidth(1), s.BorderColor(withAlpha(s.Palette.Accent, 0.35))).
		Label(a.tr("Mail-Kontext: ", "Email context: ") + subj).Children(func() {
		ui.Icon(iconMail).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Accent), s.NoShrink(true))
		ui.Text(subj).Style(s.FontSize(11), s.TextColor(s.Palette.Accent), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).Tooltip(subj)
		x := ui.ButtonBase().Key("cp-ctx-detach").Style(s.Width(18), s.Height(18), s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.TextColor(s.Palette.TextMuted), s.Hover(s.Background(withAlpha(s.Palette.Accent, 0.2)), s.TextColor(s.Palette.Text))).
			Label(a.tr("Mail-Kontext entfernen", "Detach email context")).
			Tooltip(a.tr("Mail-Kontext entfernen – der Assistent arbeitet dann mit dem ganzen Postfach & Kalender", "Detach the email – the assistant then works with the whole mailbox & calendar"))
		x.Children(func() {
			ui.Icon(iconX).Style(s.Width(11), s.Height(11))
		})
		x.OnClick(func() {
			a.copilotDetachedID = a.selectedID
			a.notifyUI()
		})
	})
}

// renderActionCard shows a proposed write action with every detail and Execute/Discard buttons.
func (a *App) renderActionCard(id string, pa *pendingAction) {
	act := pa.Action
	border := s.Palette.Warning
	switch pa.Status {
	case actionDone:
		border = s.Palette.Success
	case actionDiscarded:
		border = s.Palette.Border
	case actionFailed:
		border = s.Palette.Danger
	}
	row := func(label, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Width(78), s.NoShrink(true))
			ui.Text(value).Style(s.FontSize(11.5), s.Grow(1), s.MinWidth(0)).Selectable()
		})
	}
	ui.Column().Key("pa-"+id).Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(8), s.Background(s.Palette.Surface), s.BorderWidth(1.2), s.BorderColor(border), s.Gap(6)).Children(func() {
		var title string
		switch act.Kind {
		case copilot.ActionDraft:
			title = a.tr("Vorschlag: E-Mail-Entwurf speichern", "Proposal: save email draft")
		case copilot.ActionCalendarEvent:
			title = a.tr("Vorschlag: Termin anlegen", "Proposal: create calendar event")
		case copilot.ActionMarkRead:
			if act.MarkRead != nil && !act.MarkRead.Read {
				title = a.tr("Vorschlag: Als ungelesen markieren", "Proposal: mark as unread")
			} else {
				title = a.tr("Vorschlag: Als gelesen markieren", "Proposal: mark as read")
			}
		case copilot.ActionMove:
			if act.Move != nil && act.Move.Archive {
				title = a.tr("Vorschlag: Archivieren", "Proposal: archive emails")
			} else if act.Move != nil && act.Move.FolderPath != "" {
				title = a.trf("Vorschlag: Verschieben nach „%s“", "Proposal: move to “%s”", act.Move.FolderPath)
			} else {
				title = a.tr("Vorschlag: Verschieben", "Proposal: move emails")
			}
		case copilot.ActionFlag:
			if act.Flag != nil && !act.Flag.Flagged {
				title = a.tr("Vorschlag: Stern entfernen", "Proposal: remove star")
			} else {
				title = a.tr("Vorschlag: Mit Stern markieren", "Proposal: star emails")
			}
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Icon(iconShieldChk).Style(s.Width(13), s.Height(13), s.TextColor(border))
			ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.Grow(1))
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch pa.Status {
			case actionPending:
				pillBadge(a.tr("Wartet auf Bestätigung", "Awaiting confirmation"), withAlpha(s.Palette.Warning, 0.18), s.Palette.Warning)
			case actionRunning:
				ui.Spinner()
			case actionDone:
				pillBadge(a.tr("Ausgeführt", "Executed"), withAlpha(s.Palette.Success, 0.18), s.Palette.Success)
			case actionDiscarded:
				pillBadge(a.tr("Verworfen", "Discarded"), s.Palette.Background, s.Palette.TextMuted)
			case actionFailed:
				pillBadge(a.tr("Fehler", "Failed"), withAlpha(s.Palette.Danger, 0.18), s.Palette.Danger)
			}
		})

		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch act.Kind {
		case copilot.ActionDraft:
			if d := act.Draft; d != nil {
				if d.ReplyToMessageID != "" {
					kind := a.tr("Antwort auf", "Reply to")
					switch d.ReplyType {
					case "replyAll":
						kind = a.tr("Allen antworten", "Reply all")
					case "forward":
						kind = a.tr("Weiterleiten", "Forward")
					}
					row(kind+":", strings.TrimSpace(d.ReplyToSubject+" · "+d.ReplyToFrom))
				}
				to := strings.Join(d.To, ", ")
				if to == "" && d.ReplyToMessageID != "" {
					to = a.tr("(Empfänger der Original-Mail)", "(recipients of the original email)")
				}
				row(a.tr("An:", "To:"), to)
				row("CC:", strings.Join(d.CC, ", "))
				row(a.tr("Betreff:", "Subject:"), d.Subject)
				ui.Column().Style(s.Width(s.Fill), s.Padding(8), s.Radius(6), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
					ui.Text(truncateText(d.Body, 700)).Style(s.FontSize(11.5)).Selectable()
				})
				ui.Text(a.tr("Wird im Entwürfe-Ordner gespeichert — nicht gesendet.", "Saved to Drafts folder — not sent.")).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			}
		case copilot.ActionCalendarEvent:
			if ev := act.Event; ev != nil {
				row(a.tr("Titel:", "Title:"), ev.Title)
				when := formatDateTimeLang(ev.Start, a.uiLang())
				if ev.AllDay {
					when = ev.Start + " · " + a.tr("ganztägig", "all day")
				} else if ev.End != "" {
					when += " – " + formatEventRangeLang(false, ev.End, "", a.uiLang())
				}
				row(a.tr("Wann:", "When:"), when)
				row(a.tr("Ort:", "Location:"), ev.Location)
				row(a.tr("Notiz:", "Notes:"), truncateText(ev.Description, 300))
				if len(a.eventCalLabels) > 0 && (pa.Status == actionPending || pa.Status == actionFailed) {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text(a.tr("Kalender:", "Calendar:")).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Width(78), s.NoShrink(true))
						a.selectBox(&pa.CalendarLabel, a.eventCalLabels).Key("pa-cal-" + id).Style(s.Grow(1))
					})
				} else {
					row(a.tr("Kalender:", "Calendar:"), pa.CalendarLabel)
				}
			}
		case copilot.ActionMarkRead, copilot.ActionMove, copilot.ActionFlag:
			var targets []copilot.MarkReadTarget
			if act.Kind == copilot.ActionMarkRead && act.MarkRead != nil {
				targets = act.MarkRead.Targets
			} else if act.Kind == copilot.ActionMove && act.Move != nil {
				targets = act.Move.Targets
			} else if act.Kind == copilot.ActionFlag && act.Flag != nil {
				targets = act.Flag.Targets
			}
			if len(targets) > 0 {
				maxShow := min(len(targets), 5)
				for i := 0; i < maxShow; i++ {
					tg := targets[i]
					ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Text("•").Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
						ui.Text(truncateText(shortSender(tg.From), 24)).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.NoShrink(true))
						ui.Text(truncateText(tg.Subject, 60)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1))
					})
				}
				if len(targets) > maxShow {
					ui.Text(a.trf("… und %d weitere", "… and %d more", len(targets)-maxShow)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}
			}
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if pa.Err != "" {
			ui.Text(pa.Err).Style(s.FontSize(11.5), s.TextColor(s.Palette.Danger))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if pa.Result != "" {
			ui.Text(pa.Result).Style(s.FontSize(11.5), s.TextColor(s.Palette.Success))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if pa.Status == actionPending || pa.Status == actionFailed {
			blocked := a.actionBlockedReason()
			if blocked != "" {
				ui.Text(blocked).Style(s.FontSize(11), s.TextColor(s.Palette.Warning))
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Spacer()
				ui.Button(a.tr("Verwerfen", "Discard")).Key("pa-discard-" + id).OnClick(func() {
					a.DiscardCopilotAction(id)
				})
				exec := iconLabelBtn("pa-exec-"+id, iconCheck, a.tr("Ausführen", "Execute"), true, a.tr("Aktion jetzt ausführen", "Run this action now"))
				if blocked != "" {
					exec.Disabled(true)
				}
				exec.OnClick(func() {
					if blocked == "" {
						a.ExecuteCopilotAction(context.Background(), id)
						a.notifyUI()
					}
				})
			})
		}
	})
}

// renderCLIModelHintChips shows clickable model suggestions (aliases + full IDs) and a short
// naming guide for CLI backends so users never have to guess valid --model / -m values.
func (a *App) renderCLIModelHintChips(keyPrefix string, model *string, hint ai.CLIModelHint) {
	cur := strings.TrimSpace(*model)
	ui.Column().Key(keyPrefix+"-box").Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(4), s.Wrap(true), s.Align(s.Center)).Children(func() {
			defAttrs := []s.Attr{s.Padding(2, 7)}
			if cur == "" {
				defAttrs = append(defAttrs, s.Background(withAlpha(s.Palette.Accent, 0.2)), s.BorderWidth(1), s.BorderColor(s.Palette.Accent))
			}
			ui.Button(a.tr("Standard", "Default")).Key(keyPrefix + "-def").Style(defAttrs...).OnClick(func() {
				*model = ""
				a.notifyUI()
			})
			for _, m := range hint.Models {
				mCopy := m
				btnAttrs := []s.Attr{s.Padding(2, 7)}
				if strings.EqualFold(cur, mCopy) {
					btnAttrs = append(btnAttrs, s.Background(withAlpha(s.Palette.Accent, 0.2)), s.BorderWidth(1), s.BorderColor(s.Palette.Accent))
				}
				ui.Button(mCopy).Key(keyPrefix + "-" + mCopy).Style(btnAttrs...).OnClick(func() {
					*model = mCopy
					a.notifyUI()
				})
			}
		})
		ui.Text(a.tr(hint.HintDE, hint.HintEN)).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
	})
}
