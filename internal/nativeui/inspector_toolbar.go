package nativeui

import (
	"context"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// ghostTone colors a borderless toolbar icon button on hover.
type ghostTone int

const (
	ghostNeutral ghostTone = iota
	ghostDanger            // red tint on hover (Trash)
	ghostWarning           // amber tint on hover (Star)
)

// ghostIconBtn is the reading pane toolbar's borderless icon button: muted at rest, a subtle
// background on hover (tinted for Trash and Star), an accent or amber icon while active.
func ghostIconBtn(key string, svg *ui.SVG, tip string, tone ghostTone, active bool, disabled bool) ui.Element {
	fg, hoverFg, hoverBg := s.Palette.TextMuted, s.Palette.Text, s.Palette.SurfaceHover
	switch tone {
	case ghostDanger:
		hoverFg, hoverBg = s.Palette.Danger, withAlpha(s.Palette.Danger, 0.12)
	case ghostWarning:
		hoverFg = s.Palette.Warning
	}
	if active {
		fg = s.Palette.Accent
		if tone == ghostWarning {
			fg = s.Palette.Warning
		}
		hoverFg = fg
	}
	b := ui.ButtonBase().Key(key).Style(
		s.Width(32), s.Height(32), s.Radius(7), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.TextColor(fg),
		s.Hover(s.Background(hoverBg), s.TextColor(hoverFg)),
		s.Disabled(s.Opacity(0.38)),
	).Label(tip).Tooltip(tip)
	if disabled {
		b.Disabled(true)
	}
	b.Children(func() {
		ui.Icon(svg).Style(s.Width(16), s.Height(16))
	})
	return b
}

// toolbarDivider separates the groups of the reading pane toolbar.
func toolbarDivider() {
	ui.Box().Style(s.Width(1), s.Height(16), s.Background(s.Palette.Border), s.Margin(0, 6), s.NoShrink(true))
}

// setReaderMode switches the reading view between formatted Markdown (0), plain text (1),
// raw source (2), and sandboxed original HTML (3).
func (a *App) setReaderMode(ctx context.Context, msg *backend.MessageDetail, mode int) {
	if mode == 3 && !a.canShowOriginal(msg) {
		mode = 0
	}
	a.readerPlain = mode == 1
	a.readerSource = mode == 2
	a.readerHTML = mode == 3
	if a.readerSource {
		a.clearReaderHTMLContent()
		a.ensureMessageSourceLoaded(ctx, msg)
		return
	}
	if a.readerHTML {
		a.loadReaderHTML(ctx, msg)
		return
	}
	a.clearReaderHTMLContent()
}

// canShowOriginal reports whether msg has a layout of its own that the HTML view can show.
func (a *App) canShowOriginal(msg *backend.MessageDetail) bool {
	return msg != nil && strings.TrimSpace(msg.BodyHtml) != "" && msg.Security.Readable() && a.readerHTMLAvailable()
}

// toggleOriginalView switches the open mail between its original layout and the formatted view.
func (a *App) toggleOriginalView(ctx context.Context) {
	msg := a.selectedMsg
	if !a.canShowOriginal(msg) {
		return
	}
	mode := 3
	if a.readerMode() == 3 {
		mode = 0
	}
	a.setReaderMode(ctx, msg, mode)
}

// originalViewLabel names what the view switch does now.
func (a *App) originalViewLabel() string {
	if a.readerMode() == 3 {
		return a.tr("Formatierte Ansicht", "Formatted view")
	}
	return a.tr("Original-Layout anzeigen", "Show original layout")
}

// readerMode is the reading view's current mode (0 formatted, 1 text, 2 source, 3 HTML).
func (a *App) readerMode() int {
	switch {
	case a.readerSource:
		return 2
	case a.readerHTML:
		return 3
	case a.readerPlain:
		return 1
	}
	return 0
}

// renderInspectorActionBar is the reading pane's single-row toolbar: borderless icon groups
// (reply · file away · star) on the left and the ⋯ menu on the right, which holds the view
// mode, Translate, Print, the AI actions and everything used less often. It never wraps,
// also not while the AI Assistant panel takes room on the right.
func (a *App) renderInspectorActionBar(msg *backend.MessageDetail) {
	ui.Row().Key("insp-action-bar").Style(s.Width(s.Fill), s.Height(48), s.Padding(0, 14), s.Gap(2), s.Align(s.Center), s.NoShrink(true),
		s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Align(s.Center), s.Overflow(s.Clip)).Children(func() {
			if a.isDraftsMessage(msg) {
				iconLabelBtn("insp-edit-draft", iconPen, a.tr("Entwurf weiterbearbeiten", "Edit Draft"), true, a.tr("Gespeicherten Entwurf im Editor öffnen", "Open saved draft in compose editor")).OnClick(func() {
					a.OpenComposeFromDraft(msg)
					a.notifyUI()
				})
				toolbarDivider()
			}
			ghostIconBtn("insp-reply", iconReply, a.withKey(a.tr("Antworten", "Reply"), "mail.reply"), ghostNeutral, false, false).OnClick(func() {
				a.OpenComposeReply(msg, a.inspectorDraft)
				a.notifyUI()
			})
			ghostIconBtn("insp-reply-all", iconReplyAll, a.withKey(a.tr("Allen antworten", "Reply All"), "mail.reply-all"), ghostNeutral, false, false).OnClick(func() {
				a.OpenComposeReplyAll(msg, a.inspectorDraft)
				a.notifyUI()
			})
			ghostIconBtn("insp-forward", iconForward, a.withKey(a.tr("Weiterleiten", "Forward"), "mail.forward"), ghostNeutral, false, false).OnClick(func() {
				a.OpenComposeForward(msg)
				a.notifyUI()
			})
			toolbarDivider()

			ro := a.readOnly
			roTip := a.tr("Im Read-Only-Modus deaktiviert (Einstellungen → Konten)", "Disabled in read-only mode (Settings → Accounts)")
			tipOr := func(tip string) string {
				if ro {
					return roTip
				}
				return tip
			}
			ghostIconBtn("insp-arch", iconArchive, tipOr(a.withKey(a.tr("Archivieren", "Archive"), "mail.archive")), ghostNeutral, false, ro).OnClick(func() {
				if ro {
					return
				}
				defer a.notifyUI()
				a.performMessageAction(context.Background(), msg.ID, backend.MessageActionsRequest{Archive: true}, a.tr("Archiviert", "Archived"), a.neighborAfterRemoval(msg.ID))
			})
			if !ro {
				snoozeActive := msg.SnoozedUntil > clockNow().Unix()
				snzBtn := ghostIconBtn("insp-snz", iconClock, a.tr("Zurückstellen", "Snooze"), ghostNeutral, snoozeActive, false)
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
			ghostIconBtn("insp-move", iconFolderInput, tipOr(a.withKey(a.tr("Verschieben nach…", "Move to…"), "mail.move")), ghostNeutral, false, ro).OnClick(func() {
				if ro {
					return
				}
				a.OpenMovePicker()
				a.notifyUI()
			})
			trashTip := a.withKey(a.tr("In Papierkorb verschieben", "Move to Trash"), "mail.trash")
			if a.isTrashFolder(msg.FolderID) {
				trashTip = a.withKey(a.tr("Endgültig löschen", "Delete permanently"), "mail.trash")
			}
			ghostIconBtn("insp-trash", iconTrash, tipOr(trashTip), ghostDanger, false, ro).OnClick(func() {
				if ro {
					return
				}
				a.trashMails(context.Background(), nil, msg.ID)
				a.notifyUI()
			})
			toolbarDivider()

			starIcon, targetFlag := iconStar, true
			starTip := a.withKey(a.tr("Mit Stern markieren", "Add star"), "mail.star")
			if msg.Flagged {
				starIcon, targetFlag = iconStarFilled, false
				starTip = a.withKey(a.tr("Markierung entfernen", "Remove star"), "mail.star")
			}
			ghostIconBtn("insp-star", starIcon, tipOr(starTip), ghostWarning, msg.Flagged, ro).OnClick(func() {
				if ro {
					return
				}
				defer a.notifyUI()
				a.PerformMessageAction(context.Background(), msg.ID, backend.MessageActionsRequest{Flagged: &targetFlag}, a.tr("Markierung aktualisiert", "Star updated"))
			})
			if a.isDirectMode() && !ro && a.isJunkMessage(msg) {
				toolbarDivider()
				iconLabelBtn("insp-not-spam", iconCheck, a.tr("Kein Spam", "Not Spam"), false, a.tr("Aus Spam-Ordner zurück in den Posteingang verschieben", "Move out of Spam back to Inbox")).OnClick(func() {
					defer a.notifyUI()
					a.MarkMailNotSpam(context.Background(), msg.ID)
				})
			}
		})

		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if a.preview.open {
				togglePillBtn("insp-preview", iconLink, a.tr("Web-Vorschau", "Web Preview"), true, a.tr("Eingebettete Browser-Vorschau schließen", "Close embedded browser preview")).OnClick(func() {
					a.ToggleWebPreview()
					a.notifyUI()
				})
			}
			if a.canShowOriginal(msg) {
				ghostIconBtn("insp-original", iconLayout, a.withKey(a.originalViewLabel(), "mail.original"), ghostNeutral, a.readerMode() == 3, false).OnClick(func() {
					a.toggleOriginalView(context.Background())
					a.notifyUI()
				})
			}
			ghostIconBtn("insp-more", iconDots, a.tr("Weitere Aktionen", "More actions"), ghostNeutral, false, false).PopoverMenuButton(func(m *ui.Menu) {
				a.inspectorMoreMenu(m, msg)
			})
		})
	})
}

// inspectorMoreMenu fills the reading pane's ⋯ menu.
func (a *App) inspectorMoreMenu(m *ui.Menu, msg *backend.MessageDetail) {
	ctx := context.Background()
	// The view mode (the phone's ⋯ sheet offers it too).
	fromHTML := a.readerBody.MsgID != msg.ID || a.readerBody.FromHTML
	mode := a.readerMode()
	m.Item(a.tr("Ansicht", "View mode")).Disabled(true)
	if fromHTML {
		m.Item(a.tr("Formatiert", "Formatted")).Radio(mode == 0).OnClick(func() {
			a.setReaderMode(ctx, msg, 0)
			a.notifyUI()
		})
		if msg.Security.Readable() && a.readerHTMLAvailable() {
			m.Item(a.tr("HTML (Original)", "HTML (Original)")).Radio(mode == 3).OnClick(func() {
				a.setReaderMode(ctx, msg, 3)
				a.notifyUI()
			})
		}
	}
	m.Item(a.tr("Nur Text", "Plain text")).Radio(mode == 1 || (!fromHTML && mode == 0)).OnClick(func() {
		a.setReaderMode(ctx, msg, 1)
		a.notifyUI()
	})
	m.Item(a.tr("Quelltext", "View source")).Radio(mode == 2).OnClick(func() {
		a.setReaderMode(ctx, msg, 2)
		a.notifyUI()
	})
	m.Separator()
	aiOn := a.aiActionsVisible()
	if aiOn {
		m.Item(a.tr("Mail übersetzen", "Translate email")).OnClick(func() {
			defer a.notifyUI()
			a.RunInspectorAI(ctx, "translate")
		})
	}
	m.Item(a.tr("In dieser Mail suchen", "Find in this email")).OnClick(func() {
		a.findInMail()
		a.notifyUI()
	})
	m.Item(a.tr("Drucken…", "Print…")).Shortcut(ui.Cmd, ui.KeyP).OnClick(func() {
		defer a.notifyUI()
		a.PrintSelectedMessage(ctx)
	})
	if aiOn {
		m.Submenu(a.tr("KI-Aktionen", "AI actions"), func(sm *ui.Menu) {
			sm.Item(a.tr("Zusammenfassen", "Summarize")).Shortcut(ui.Shift, ui.KeyA).OnClick(func() {
				defer a.notifyUI()
				a.RunInspectorAI(ctx, "summarize")
			})
			sm.Item(a.tr("Antwort-Entwurf erstellen", "Draft reply")).OnClick(func() {
				defer a.notifyUI()
				a.RunInspectorAI(ctx, "draft_reply")
			})
			sm.Item(a.tr("Termin erkennen", "Extract event")).OnClick(func() {
				defer a.notifyUI()
				a.RunInspectorAI(ctx, "extract_events")
			})
			sm.Item(a.tr("Kontakte erkennen", "Extract contacts")).OnClick(func() {
				defer a.notifyUI()
				a.RunInspectorAI(ctx, "extract_contacts")
			})
		})
	}
	m.Separator()

	readLbl, targetRead := a.tr("Als gelesen markieren", "Mark as read"), true
	if !msg.Unread {
		readLbl, targetRead = a.tr("Als ungelesen markieren", "Mark as unread"), false
	}
	m.Item(readLbl).OnClick(func() {
		defer a.notifyUI()
		a.PerformMessageAction(ctx, msg.ID, backend.MessageActionsRequest{Read: &targetRead}, a.tr("Lesestatus aktualisiert", "Read status updated"))
	})
	if !a.readOnly {
		muted := msg.Muted
		m.Item(a.muteLabel(muted)).OnClick(func() {
			a.setMailsMuted(ctx, []string{msg.ID}, !muted)
			a.notifyUI()
		})
	}
	if a.canBlockSender(msg) {
		blocked := msg.SenderBlocked
		m.Item(a.blockLabel(msg)).OnClick(func() {
			a.setSenderBlocked(ctx, msg, !blocked)
			a.notifyUI()
		})
	}
	if !a.readOnly && a.isDirectMode() && !a.isJunkMessage(msg) {
		m.Item(a.tr("Als Spam markieren", "Mark as Spam")).OnClick(func() {
			defer a.notifyUI()
			a.MarkMailSpam(ctx, msg.ID)
		})
	}
	if unsubHTTPS, unsubMailto, _ := parseUnsubscribeTargets(msg); unsubHTTPS != "" || unsubMailto != "" {
		m.Item(a.tr("Vom Newsletter abmelden", "Unsubscribe from newsletter")).OnClick(func() {
			a.PerformUnsubscribe(ctx, msg)
			a.notifyUI()
		})
	}
	m.Item(a.tr("Filterregel erstellen…", "Create filter rule…")).OnClick(func() {
		a.OpenQuickRuleWizard()
		a.notifyUI()
	})
	prevLbl := a.tr("Web-Vorschau ein/aus", "Toggle Web Preview")
	if len(a.preview.links) > 0 && !a.preview.open {
		prevLbl = fmt.Sprintf("%s (%d)", a.tr("Web-Vorschau öffnen", "Open Web Preview"), len(a.preview.links))
	}
	m.Item(prevLbl).Checked(a.preview.open).OnClick(func() {
		a.ToggleWebPreview()
		a.notifyUI()
	})
	m.Separator()
	m.Item(a.tr("Mail inkl. Bildern kopieren", "Copy email with images")).OnClick(func() {
		defer a.notifyUI()
		a.CopyMessageWithImages(ctx, msg)
	})
	if a.isDirectMode() {
		m.Item(a.tr("Als .eml speichern", "Save as .eml")).OnClick(func() {
			a.SaveSelectedMessageEML(ctx)
			a.notifyUI()
		})
	}
	if msg.Security.Encrypted {
		m.Item(a.tr("Unterhaltung öffnen in (bei verschlüsselter Mail deaktiviert)", "Open conversation in (disabled for encrypted email)")).Disabled(true)
	} else {
		m.Submenu(a.tr("Unterhaltung öffnen in", "Open conversation in"), func(sm *ui.Menu) {
			sm.Item(a.tr("Claude Code (Terminal)", "Claude Code (terminal)")).OnClick(func() {
				defer a.notifyUI()
				a.OpenConversationIn(ctx, msg, handoffClaudeCode)
			})
			sm.Item(a.tr("Antigravity (App)", "Antigravity (app)")).OnClick(func() {
				defer a.notifyUI()
				a.OpenConversationIn(ctx, msg, handoffAntigravity)
			})
			sm.Item(a.tr("Antigravity-Agent (Terminal)", "Antigravity agent (terminal)")).OnClick(func() {
				defer a.notifyUI()
				a.OpenConversationIn(ctx, msg, handoffAgy)
			})
			sm.Item(a.tr("Claude (App, über Zwischenablage)", "Claude (app, via clipboard)")).OnClick(func() {
				defer a.notifyUI()
				a.OpenConversationIn(ctx, msg, handoffClaudeApp)
			})
			sm.Separator()
			sm.Item(a.tr("Als Markdown kopieren", "Copy as Markdown")).OnClick(func() {
				defer a.notifyUI()
				a.OpenConversationIn(ctx, msg, handoffCopy)
			})
		})
	}
}
