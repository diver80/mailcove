package nativeui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

// RenderComposeWindow renders the detached native Compose window on desktop.
func (a *App) RenderComposeWindow() {
	c := ui.Current()
	a.trackWindowContext(c)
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
			if a.when.open && a.when.ids == nil { // only the question about the time
				a.when = whenUI{}
				a.notifyUI()
				return
			}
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
		a.untrackDialog(&a.composeOpen)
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
			a.composeDirtyAt = clockNow()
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
				askText := a.tr("Nicht gesendet.", "Not sent.")
				if a.composePendingOpen != nil {
					askText = a.tr("Nicht gesendet — erst speichern oder verwerfen, dann öffnet sich die neue E-Mail.", "Not sent — save or discard it first, then the new email opens.")
				}
				ui.Text(askText).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(askText)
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
					a.keepWritingCompose()
					a.notifyUI()
				})
			})
		}
		if inWindow {
			a.renderComposeWhen()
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
					if len(a.accounts) > 1 && a.composeAccountID != "" {
						ui.Box().Key("cmp-from-dot").Style(style.Width(9), style.Height(9), style.Radius(4.5), style.Background(a.accountColor(a.composeAccountID)), style.NoShrink(true))
					}
					a.selectBox(&a.composeAccountLabel, labels, func(lbl string) {
						oldPlain, _, _ := a.composeSignatureParts(a.composeAccountID, a.composeFromEmail)
						oldSig := stripSignatureDelim(oldPlain)
						ch := choiceByLabel[lbl]
						a.moveAlwaysBCC(a.composeAccountID, ch.AccountID)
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
						if a.composeMD {
							// Markdown mode: the signature lives in the editor HTML's tail.
							sigHTML := composeSignatureBlockHTMLFromParts(newPlain, newHTML)
							a.composeBodyHTML = replaceComposeTailSignature(a.composeBodyHTML, sigHTML, newBelow)
							return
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
					ui.Button(a.tr("Kontakte…", "Contacts…")).Key("cmp-pick-contacts").Style(style.Padding(5, 9)).Style(phoneTapHeight()...).OnClick(func() {
						a.composeContactPickerOpen = !a.composeContactPickerOpen
						if a.composeContactPickerOpen && len(a.contacts.list) == 0 {
							a.LoadContacts(context.Background())
						}
						a.notifyUI()
					})
				}
				if !a.composeCcShown() {
					ui.Button("Cc/Bcc").Key("cmp-cc-tog").Style(style.Padding(5, 9)).Style(phoneTapHeight()...).Tooltip(a.tr("CC- und BCC-Felder einblenden", "Show the CC and BCC fields")).OnClick(func() {
						a.composeCcOpen = true
						a.notifyUI()
					})
				}
			})
			if a.composeContactPickerOpen {
				a.renderComposeContactPicker()
			}
			a.renderComposeSuggestionRow("to")

			// CC & BCC row (on demand: Cc/Bcc in the To row) + fine-grained autocomplete suggestions
			if a.composeCcShown() {
				ui.Row().Key("cmp-cc-row").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					if !a.isPhone() {
						ui.Text("CC:").Style(style.FontSize(12), style.Width(48), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
					}
					a.composeRecipientInput("cc", a.tr("CC (optional)…", "CC (optional)…")).Key("cmp-cc").Style(style.Grow(1), style.CaretWidth(2))
					a.composeRecipientInput("bcc", a.tr("BCC (optional)…", "BCC (optional)…")).Key("cmp-bcc").Style(style.Grow(1), style.CaretWidth(2))
				})
				a.renderComposeSuggestionRow("cc")
				a.renderComposeSuggestionRow("bcc")
			}

			// Phones: the subject has the row to itself, its tools follow below.
			subjectTools := func() {
				if a.aiActionsVisible() {
					togglePillBtn("cmp-ai-tog", iconSparkles, a.tr("KI-Hilfe", "AI Assist"), a.composeAIOpen, a.tr("KI-Assistent zum Entwerfen, Verbessern, Übersetzen & Prüfen (⌘J)", "AI assistant to draft, polish, translate & review (⌘J)")).OnClick(func() {
						a.composeAIOpen = !a.composeAIOpen
						if a.composeAIOpen {
							a.focusComposeAI = true
						}
						a.notifyUI()
					})
				}
				tplLabel := a.tr("Vorlagen ▾", "Templates ▾")
				if n := len(a.cfg.App.ComposeTemplates); n > 0 {
					tplLabel = fmt.Sprintf("%s (%d) ▾", a.tr("Vorlagen", "Templates"), n)
				}
				ui.Button(tplLabel).Key("cmp-tpl-btn").Style(style.Padding(5, 9)).Style(phoneTapHeight()...).OnClick(func() {
					a.composeTplOpen = !a.composeTplOpen
					a.notifyUI()
				})
			}
			ui.Row().Key("cmp-sub-row").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				if !a.isPhone() {
					ui.Text(a.tr("Betreff:", "Subject:")).Style(style.FontSize(12), style.Width(48), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				}
				a.textInput(&a.composeSubject).Placeholder(a.tr("Betreff…", "Subject…")).Key("cmp-sub").Style(style.Grow(1), style.CaretWidth(2))
				if !a.isPhone() {
					subjectTools()
				}
			})
			if a.isPhone() {
				ui.Row().Key("cmp-sub-tools").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(subjectTools)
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
								if al := composeSnippetAlias(tp.Name); al != "" && !a.isPhone() {
									lbl += "  ;" + al
								}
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
					if len(a.cfg.App.ComposeTemplates) > 0 && !a.isPhone() {
						ui.Text(a.tr("Tipp: ;kürzel und Tab im Text fügt den Baustein ein, der Anfang des Kürzels genügt.", "Tip: type ;alias and Tab in the text to insert a snippet; the start of the alias is enough.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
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
			if a.composeFmtBar && !a.composeMDPreview {
				a.renderComposeMarkdownFormatBar()
			}
			if a.composeMDPreview {
				a.renderComposePreview(inWindow)
				goto afterComposeEditor
			}
			{
				// inPane: the text area fills the top pane of the Markdown split.
				renderBodyArea := func(inPane bool) {
					bodyPlaceholder := a.tr("Nachrichtentext (⌘↩ zum Senden)…", "Message body (⌘↩ to send)…")
					if a.isPhone() {
						bodyPlaceholder = a.tr("Nachrichtentext…", "Message body…")
					}
					bodyArea := a.textArea(&a.composeBody).Placeholder(bodyPlaceholder)
					bodyArea.Key("cmp-body").Style(style.Width(style.Fill), style.CaretWidth(2))
					switch {
					case inPane:
						bodyArea.Style(style.Grow(1), style.MinHeight(0))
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
					bodyArea.OnKey(func(k ui.KeyEvent) bool {
						if k.Key != ui.KeyTab || k.Mods != 0 {
							return false
						}
						start, end := bodyArea.TextSelection()
						return a.expandComposeSnippet(start, end) || a.runComposeSlash(start, end)
					})
					bodyArea.OnChange(func() {
						_, a.composeCaret = bodyArea.TextSelection()
						a.composeCaretBody, a.composeCaretOK = a.composeBody, true
					})
					a.bindTextFocus(bodyArea.Element, &a.composeBody, bodyArea.TextSelection, func(start, end int) { bodyArea.SetTextSelection(start, end) }, func(focused bool) {
						if !focused {
							start, end := bodyArea.TextSelection()
							a.composeCaret = end
							a.rememberComposeSelection(start, end)
							a.composeCaretBody, a.composeCaretOK = a.composeBody, true
						}
					})
					bodyArea.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
						if a.readOnly || a.composeBusy {
							return
						}
						a.composeAIHandledEnter = true
						a.composeSendKey(true)
						a.notifyUI()
					})
				}
				a.renderComposeBody(inWindow, renderBodyArea)
			}
		afterComposeEditor:
			if a.composeForwardHTML != "" && !a.composeMD && (!a.composeUsingWYSIWYG() || a.composeEditor.Widget() == nil) {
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
					ui.Spacer()
					a.renderComposeModeControls()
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

			a.renderComposeRecipientError()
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
					ui.Button(a.tr("Entwurf speichern", "Save Draft")).Key("cmp-draft").Style(phoneTapHeight()...).OnClick(func() {
						defer a.notifyUI()
						a.SaveDraft(context.Background(), a.buildComposeReq(false), a.composeDraftSavedMsg())
					})
					sendLabel := a.tr("Senden", "Send")
					if a.composeSendArmed() && !a.composeArchive {
						sendLabel = a.tr("Wirklich senden?", "Confirm Send?")
					}
					if a.composeBusy {
						sendLabel = a.tr("Sende…", "Sending…")
					}
					// Only the engine keeps mails for later; without it there is no "send later".
					if a.isDirectMode() {
						a.renderSendLaterButton()
					}
					if a.composeCanArchive() {
						lbl := a.tr("Senden & archivieren", "Send & archive")
						if a.composeArchive && a.composeSendArmed() {
							lbl = a.tr("Wirklich senden?", "Confirm Send?")
						}
						ui.Button(lbl).Key("cmp-send-arc").Disabled(a.composeBusy).Style(phoneTapHeight()...).
							Tooltip(a.tr("Senden und die beantwortete Mail archivieren (⌘⇧↩)", "Send and archive the email you are answering (⌘⇧↩)")).OnClick(func() {
							a.composeSendArchive(false)
							a.notifyUI()
						})
					}
					ui.PrimaryButton(sendLabel).Key("cmp-send").Style(phoneTapHeight()...).Tooltip(a.tr("Senden (⌘↩)", "Send (⌘↩)")).OnClick(func() {
						if a.composeBusy {
							return
						}
						a.composeSendKey(false)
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
				a.composeSendKey(true)
				a.notifyUI()
			})
			ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyEnter, func() {
				if a.readOnly || a.composeBusy {
					return
				}
				a.composeSendArchive(true)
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
	cursor := a.composeSuggestCursor(field)
	ui.Row().Key("cmp-sug-"+field).Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center), style.PaddingLeft(indent)).Children(func() {
		for i, s := range suggestions {
			sCopy := s
			lbl := sCopy.Email
			if sCopy.DisplayName != "" && !strings.EqualFold(sCopy.DisplayName, sCopy.Email) {
				lbl = fmt.Sprintf("%s <%s>", sCopy.DisplayName, sCopy.Email)
			}
			bg := style.Palette.Background
			if i == cursor && !a.isPhone() {
				bg = withAlpha(style.Palette.Accent, 0.18)
			}
			btn := ui.Button(lbl).Key(fmt.Sprintf("cmp-sug-%s-%d", field, i)).Style(style.Padding(3, 8), style.Background(bg), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.45)))
			if a.isPhone() {
				btn.Style(style.MinHeight(44), style.Padding(8, 12)) // touch target
			}
			btn.OnClick(func() {
				a.applyComposeSuggestion(field, sCopy)
			})
		}
		if !a.isPhone() {
			ui.Text(a.tr("↑/↓ wählen · ↩ übernimmt", "↑/↓ choose · ↩ accepts")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		}
	})
}

func (a *App) buildComposeReq(openWindow bool) backend.ComposeRequest {
	accID := a.composeAccountID
	if accID == "" {
		accID = a.selectedAccount
	}
	a.syncComposeMarkdownSession()
	req := backend.ComposeRequest{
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
	if a.composeArchive && a.composeCanArchive() {
		req.ArchiveMessageID = a.composeReplyTo
	}
	if a.composeMD {
		req.BodyHTML, req.Body = composeMarkdownOutgoing(a.composeBody, a.composeBodyHTML)
		req.IsHTML = true
	}
	return req
}
