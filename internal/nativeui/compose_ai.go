package nativeui

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

// composeTailStart returns the index of the first line of what follows the user's own text in a
// plain-text compose body: the signature ("-- "), a quoted reply or a forwarded block.
func composeTailStart(lines []string) int {
	for i, ln := range lines {
		tr := strings.TrimSpace(ln)
		if tr == "--" ||
			strings.HasPrefix(tr, ">") ||
			strings.HasPrefix(tr, "---------- ") ||
			(strings.HasPrefix(tr, "Am ") && strings.Contains(tr, " schrieb ")) ||
			(strings.HasPrefix(tr, "On ") && strings.Contains(tr, " wrote:")) {
			return i
		}
	}
	return len(lines)
}

// insertComposeSnippet adds snippet at the end of the user's own text: above the signature, the
// quoted original or a forwarded mail, not below them.
func insertComposeSnippet(body, snippet string) string {
	lines := strings.Split(body, "\n")
	splitIdx := composeTailStart(lines)
	if splitIdx == len(lines) {
		if body != "" && !strings.HasSuffix(body, "\n") && !strings.HasPrefix(snippet, "\n") {
			return body + " " + snippet
		}
		return body + snippet
	}
	cut := len(strings.Join(lines[:splitIdx], "\n"))
	if splitIdx > 0 {
		cut++ // the line break before the tail
	}
	head, tail := body[:cut], body[cut:]
	user := strings.TrimRight(head, " \t\r\n")
	gap := head[len(user):]
	if !strings.Contains(gap, "\n") {
		gap = "\n\n" + strings.TrimLeft(gap, " \t")
	}
	if user != "" && !strings.HasPrefix(snippet, "\n") {
		if strings.Contains(snippet, "\n") {
			user += "\n\n" // a paragraph of its own
		} else {
			user += " "
		}
	}
	return user + strings.TrimRight(snippet, "\n") + gap + tail
}

// insertComposeSnippetAt inserts snippet at rune offset caret of body and returns the new body
// and the caret after the snippet.
func insertComposeSnippetAt(body, snippet string, caret int) (string, int) {
	r := []rune(body)
	caret = min(max(caret, 0), len(r))
	return string(r[:caret]) + snippet + string(r[caret:]), caret + len([]rune(snippet))
}

// insertComposeText inserts text into the plain-text compose body (UI thread): at the caret the
// user left in the text field, else at the end of the own text above signature and quote.
func (a *App) insertComposeText(text string) {
	if a.composeCaretOK && a.composeCaretBody == a.composeBody {
		body, caret := insertComposeSnippetAt(a.composeBody, text, a.composeCaret)
		a.composeBody = body
		a.composeCaret, a.composeCaretBody = caret, body
		a.composeCaretApply = true
	} else {
		a.composeBody = insertComposeSnippet(a.composeBody, text)
	}
	a.composeDirtyAt = clockNow()
}

// replaceComposeUserText replaces only the user-authored top portion of a plain-text compose
// body while preserving trailing signatures ("-- "), quoted replies, and forwarded blocks.
func replaceComposeUserText(body, nextUserText string) string {
	norm := strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(norm, "\n")
	splitIdx := composeTailStart(lines)
	next := strings.TrimSpace(strings.ReplaceAll(nextUserText, "\r\n", "\n"))
	tail := ""
	if splitIdx < len(lines) {
		tail = strings.TrimLeft(strings.Join(lines[splitIdx:], "\n"), "\n")
	}
	if tail == "" {
		return next
	}
	if next == "" {
		return "\n\n" + tail
	}
	return next + "\n\n" + tail
}

func (a *App) resetComposeAIState() {
	a.composeAISeq++
	a.composeAIOpen = false
	a.composeAIPrompt = ""
	a.composeAILoading = false
	a.composeAIMode = ""
	a.composeAIResult = ""
	a.composeAISubject = ""
	a.composeAIReview = nil
	a.composeAIError = ""
	a.composeAIBeforeUndo = ""
	a.composeAIUndoReady = false
}

// composeAIRun is one request to the AI from the compose window.
type composeAIRun struct {
	mode, tone, prompt string
	passage            string // only this text is sent as the draft, not the whole one
	// place puts the answer where it was asked for in the text instead of showing it in the AI
	// panel. It runs off the UI thread and calls done on it; done(false) shows the answer after all.
	place func(ctx context.Context, answer string, done func(placed bool))
}

// RunComposeAI invokes MailCove's configured AI provider (local or cloud) directly from the
// open Compose/Reply window to draft, improve, shorten, formalize, translate, or review the mail.
func (a *App) RunComposeAI(ctx context.Context, mode, tone string) {
	a.runComposeAI(ctx, composeAIRun{mode: mode, tone: tone, prompt: strings.TrimSpace(a.composeAIPrompt)})
}

func (a *App) runComposeAI(ctx context.Context, r composeAIRun) {
	if a.composeAILoading {
		return
	}
	// fail shows an error in the panel, and where nobody sees that as a toast (UI thread).
	fail := func(msg string) {
		a.composeAIError = msg
		if !a.composeAIOpen {
			a.toast(msg, "error")
		}
	}
	if r.place == nil {
		a.composeAIOpen = true
	}
	mode, tone, prompt := r.mode, r.tone, r.prompt
	if a.composeHasDecrypted || a.composeEncrypt || (a.composeSourceMsg != nil && detailIsEncrypted(*a.composeSourceMsg)) {
		fail(a.tr(
			"Verschlüsselte Mail-Inhalte werden aus Datenschutzgründen nicht an die KI gesendet.",
			"Encrypted email content is not sent to AI for privacy.",
		))
		return
	}
	session := a.composeSessionSeq
	if !a.aiGate(a.agentBackend, func() {
		if a.composeOpen && session == a.composeSessionSeq { // else r belongs to another mail
			a.runComposeAI(ctx, r)
		}
	}) {
		return
	}
	if r.place != nil && !a.composeAIOpen {
		a.toast(a.tr("KI schreibt…", "AI is writing…"), "info")
	}
	a.composeAISeq++
	seq := a.composeAISeq
	a.composeAILoading = true
	a.composeAIError = ""
	a.composeAIResult = ""
	a.composeAISubject = ""
	a.composeAIReview = nil

	aiBackend, model := a.agentBackend, a.agentModel
	lang := a.uiLang()
	subject := strings.TrimSpace(a.composeSubject)
	accountID := a.composeAccountID
	plainFallback := a.composeBody
	ed := a.composeEditor
	useWYSIWYG := a.composeUsingWYSIWYG() && ed != nil && ed.Widget() != nil

	var srcCopy *backend.MessageDetail
	if a.composeSourceMsg != nil {
		cp := *a.composeSourceMsg
		srcCopy = &cp
	}
	convSize := 0
	if srcCopy != nil && srcCopy.ID != "" {
		convSize = a.conversationSize(srcCopy.ID)
	}
	attNames := make([]string, 0, len(a.composeAttachments)+len(a.composeSourceAttachments))
	for _, sa := range a.composeSourceAttachments {
		if n := strings.TrimSpace(sa.Name); n != "" {
			attNames = append(attNames, n)
		}
	}
	for _, p := range a.composeAttachments {
		if n := strings.TrimSpace(filepath.Base(p)); n != "" {
			attNames = append(attNames, n)
		}
	}
	bc, _ := a.client()
	hiddenCals := a.hiddenCalendarsCopy()
	cachedCalHint, hasCachedCal := a.snapshotCalendarHint(clockNow())

	go func() {
		rawDraft := plainFallback
		var threadMsgs []triage.MessageInput
		calHint := cachedCalHint
		wantMode := strings.TrimSpace(mode)

		var preWG sync.WaitGroup
		if useWYSIWYG && ed != nil && r.passage == "" {
			preWG.Add(1)
			go func() {
				defer preWG.Done()
				rctx, rcancel := context.WithTimeout(ctx, 800*time.Millisecond)
				_, edPlain, ok := ed.ReadContent(rctx)
				rcancel()
				if ok && strings.TrimSpace(edPlain) != "" {
					rawDraft = edPlain
				}
			}()
		}
		if srcCopy != nil && (wantMode == "" || wantMode == "draft_reply" || wantMode == "review_draft" || wantMode == "write_passage") {
			preWG.Add(1)
			go func() {
				defer preWG.Done()
				threadMsgs = threadForAI(ctx, bc, srcCopy.ID, convSize)
			}()
		}
		if srcCopy != nil && !hasCachedCal && (wantMode == "" || wantMode == "draft_reply") {
			preWG.Add(1)
			go func() {
				defer preWG.Done()
				calHint = calendarHintForAI(ctx, bc, hiddenCals, clockNow())
			}()
		}
		preWG.Wait()

		userDraft := extractComposeUserTextOnly(rawDraft)
		if r.passage != "" {
			userDraft = r.passage
		}

		effMode := wantMode
		if effMode == "" {
			switch {
			case srcCopy != nil && userDraft == "":
				effMode = "draft_reply"
			case userDraft != "":
				effMode = "improve_draft"
			default:
				effMode = "compose_new"
			}
		}
		// If the user clicked Improve/Translate/Review on an empty draft without a prompt, guide gently.
		if (effMode == "improve_draft" || effMode == "translate_draft" || effMode == "review_draft") && userDraft == "" {
			if srcCopy != nil && effMode == "improve_draft" {
				effMode = "draft_reply"
			} else {
				a.emitUpdate(func() {
					if seq != a.composeAISeq {
						return
					}
					a.composeAILoading = false
					a.composeAIError = a.tr(
						"Bitte zuerst etwas Text im Entwurf schreiben (oder „Antwort entwerfen“ / eine Anweisung nutzen).",
						"Please type some draft text first (or use “Draft reply” / enter an instruction).",
					)
				})
				return
			}
		}
		if effMode == "compose_new" && prompt == "" && userDraft == "" && subject == "" {
			a.emitUpdate(func() {
				if seq != a.composeAISeq {
					return
				}
				a.composeAILoading = false
				a.composeAIError = a.tr(
					"Bitte kurz angeben, worum die E-Mail gehen soll.",
					"Please enter a brief note on what the email should say.",
				)
			})
			return
		}

		req := ai.AnalyzeRequest{
			AccountID:        accountID,
			Backend:          aiBackend,
			Model:            model,
			Mode:             effMode,
			Language:         lang,
			Question:         prompt,
			UserDraft:        userDraft,
			DraftAttachments: attNames,
			Tone:             tone,
		}
		if srcCopy != nil && effMode != "rewrite_selection" {
			bodyText := strings.TrimSpace(srcCopy.BodyText)
			if bodyText == "" && strings.TrimSpace(srcCopy.BodyHtml) != "" {
				if md, _ := htmlMailMarkdown(srcCopy.BodyHtml); strings.TrimSpace(md) != "" {
					bodyText = strings.TrimSpace(md)
				}
			}
			req.PrimaryMessage = triage.MessageInput{
				ID:       srcCopy.ID,
				Subject:  srcCopy.Subject,
				From:     srcCopy.From,
				To:       srcCopy.To,
				Date:     srcCopy.Date,
				BodyText: bodyText,
			}
			if effMode == "draft_reply" || effMode == "review_draft" || effMode == "write_passage" {
				req.ThreadMessages = threadMsgs
			}
			if effMode == "draft_reply" {
				req.CalendarHint = calHint
			}
		} else if subject != "" && effMode != "rewrite_selection" {
			req.PrimaryMessage = triage.MessageInput{Subject: subject}
		}

		c, cancel := context.WithTimeout(ctx, backend.AIRequestTimeout)
		defer cancel()
		var res ai.AnalyzeResponse
		var err error
		if bc != nil {
			res, err = bc.AIAnalyze(c, req)
		} else {
			cfg, cerr := a.opts.ConfigLoader()
			if cerr != nil {
				cfg = config.Default()
			}
			cfg.AI = cfg.AIForAccount(req.AccountID)
			prov := ai.ProviderForBackend(cfg.AI, aiBackend)
			if model != "" {
				prov.Model = model
			}
			cfg.AI.Agent = prov
			res, err = ai.Analyze(c, cfg.AI, req)
		}
		if err != nil {
			a.emitUpdate(func() {
				if seq != a.composeAISeq {
					return
				}
				a.composeAILoading = false
				fail(a.errText(err))
			})
			return
		}

		// Only a draft_reply proposal is mail text; other kinds (move_folder, …) have no place
		// in the compose window and are left out. In review_draft, only use an explicit draft
		// proposal so review commentary is never inserted as email body text.
		draftBody := ""
		if effMode != "review_draft" && r.place == nil {
			draftBody = strings.TrimSpace(res.Answer)
		}
		draftSubj := ""
		if p, ok := res.DraftProposal(); ok {
			draftBody = strings.TrimSpace(p.Body)
			draftSubj = strings.TrimSpace(p.Subject)
		}
		if r.place != nil {
			a.emitUpdate(func() {
				if seq != a.composeAISeq || !a.composeOpen {
					return
				}
				if draftBody == "" {
					a.composeAILoading = false
					fail(a.tr("Die KI hat keinen Text geliefert.", "The AI returned no text."))
					return
				}
				go r.place(ctx, draftBody, func(placed bool) {
					if seq != a.composeAISeq || !a.composeOpen {
						return
					}
					a.composeAILoading = false
					if !placed {
						a.composeAIOpen = true
						a.composeAIMode, a.composeAIResult = effMode, plainPassage(draftBody)
						a.toast(a.tr("Der Vorschlag passt nicht mehr an seine Stelle. Er steht jetzt in der KI-Hilfe.", "The suggestion no longer fits its place. It is in the AI assistant now."), "info")
					}
				})
			})
			return
		}
		a.emitUpdate(func() {
			if seq != a.composeAISeq || !a.composeOpen {
				return
			}
			a.composeAILoading = false
			a.composeAIMode = effMode
			a.composeAIResult = draftBody
			a.composeAISubject = draftSubj
			a.composeAIReview = res.ReviewIssues
		})
	}()
}

func (a *App) applyComposeAIResult(replace bool) {
	text := strings.TrimSpace(a.composeAIResult)
	if text == "" {
		return
	}
	subj := a.composeAISubject
	mode := a.composeAIMode

	a.composeAIBeforeUndo = extractComposeUserTextOnly(a.composeBody)
	a.composeAIUndoReady = true
	if replace {
		a.composeBody = replaceComposeUserText(a.composeBody, text)
		if a.composeUsingWYSIWYG() && a.composeEditor != nil && a.composeEditor.Widget() != nil {
			a.composeEditor.SetUserHTML(plainBlockToEditableHTML(text))
			a.NotifyComposeDirty()
		}
	} else {
		a.insertComposeText(text)
		if a.composeUsingWYSIWYG() && a.composeEditor != nil && a.composeEditor.Widget() != nil {
			a.composeEditor.InsertHTML(plainBlockToEditableHTML(text))
			a.NotifyComposeDirty()
		}
	}
	if subj != "" && (strings.TrimSpace(a.composeSubject) == "" || mode == "translate_draft") {
		a.composeSubject = subj
	}
	a.composeDirtyAt = clockNow()
	a.composeAIResult = ""
	a.composeAISubject = ""
	a.composeAIReview = nil
	a.composeAIError = ""
}

func (a *App) undoComposeAIApply() {
	if !a.composeAIUndoReady {
		return
	}
	prev := a.composeAIBeforeUndo
	a.composeAIBeforeUndo = ""
	a.composeAIUndoReady = false
	a.composeBody = replaceComposeUserText(a.composeBody, prev)
	if a.composeUsingWYSIWYG() && a.composeEditor != nil && a.composeEditor.Widget() != nil {
		a.composeEditor.SetUserHTML(plainBlockToEditableHTML(prev))
		a.NotifyComposeDirty()
	}
	a.composeDirtyAt = clockNow()
}

func (a *App) renderComposeAIAssist() {
	if !a.composeAIOpen {
		return
	}
	if !a.isPhone() {
		a.renderComposeAIPanel()
		return
	}

	hasReplySource := a.composeSourceMsg != nil || a.composeReplyTo != ""
	modelHint := strings.TrimSpace(a.agentModel)
	if modelHint == "" {
		modelHint = strings.TrimSpace(a.agentBackend)
	}

	ui.Column().Key("cmp-ai-box").Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.Background(withAlpha(s.Palette.
		Accent, 0.08)), s.BorderWidth(1), s.BorderColor(withAlpha(s.Palette.
		Accent, 0.40)), s.Gap(6)).Children(func() {
		// Header row: title + close always stay visible; model badge / Undo wrap cleanly below if needed.
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Icon(iconSparkles).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.Accent), s.NoShrink(true))
			ui.Text(a.tr("KI-Hilfe beim Schreiben", "AI Writing Assistant")).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			ui.Button("✕").Key("cmp-ai-close").Style(s.Padding(2, 6)).OnClick(func() {
				a.composeAIOpen = false
				a.notifyUI()
			})
		})
		if modelHint != "" || (a.composeAIUndoReady && !a.composeAILoading) {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
				if modelHint != "" {
					pillBadge(truncateText(modelHint, 24), withAlpha(s.Palette.Accent, 0.14), s.Palette.TextMuted)
				}
				if a.composeAIUndoReady && !a.composeAILoading {
					ui.Button(a.tr("↶ KI-Text rückgängig", "↶ Undo AI text")).Key("cmp-ai-undo").Style(s.Padding(2, 7)).OnClick(func() {
						defer a.notifyUI()
						a.undoComposeAIApply()
					})
				}
			})
		}

		// Prompt input + Generate button
		ph := a.tr("Anweisung an die KI…", "Prompt for AI…")
		// Multi-line, growing with the notes: Return breaks the line, ⌘↩ generates.
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.End)).Children(func() {
			in := a.textArea(&a.composeAIPrompt).Placeholder(ph).Lines(1, 10)
			in.Key("cmp-ai-prompt").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.CaretWidth(2))
			if a.focusComposeAI {
				in.AutoFocus()
				a.focusComposeAI = false
			}
			in.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
				a.composeAIHandledEnter = true
				if !a.composeAILoading {
					a.RunComposeAI(context.Background(), "", "")
					a.notifyUI()
				}
			})
			goLabel := a.tr("Generieren", "Generate")
			if a.composeAILoading {
				goLabel = a.tr("Läuft…", "Working…")
			}
			ui.PrimaryButton(goLabel).Key("cmp-ai-go").Tooltip(a.tr("Generieren (⌘↩)", "Generate (⌘↩)")).OnClick(func() {
				if !a.composeAILoading {
					a.RunComposeAI(context.Background(), "", "")
					a.notifyUI()
				}
			})
		})

		// 1-click quick actions
		ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true), s.Align(s.Center)).Children(func() {
			if hasReplySource {
				ui.Button(a.tr("Antwort entwerfen", "Draft Reply")).Key("cmp-ai-reply").Style(s.Padding(3, 8)).OnClick(func() {
					if !a.composeAILoading {
						a.RunComposeAI(context.Background(), "draft_reply", "")
						a.notifyUI()
					}
				})
			}
			ui.Button(a.tr("Verbessern", "Polish")).Key("cmp-ai-improve").Style(s.Padding(3, 8)).OnClick(func() {
				if !a.composeAILoading {
					a.RunComposeAI(context.Background(), "improve_draft", "")
					a.notifyUI()
				}
			})
			ui.Button(a.tr("Kürzer", "Shorter")).Key("cmp-ai-short").Style(s.Padding(3, 8)).OnClick(func() {
				if !a.composeAILoading {
					a.RunComposeAI(context.Background(), "improve_draft", "kurz")
					a.notifyUI()
				}
			})
			ui.Button(a.tr("Formeller", "More Formal")).Key("cmp-ai-formal").Style(s.Padding(3, 8)).OnClick(func() {
				if !a.composeAILoading {
					a.RunComposeAI(context.Background(), "improve_draft", "formal")
					a.notifyUI()
				}
			})
			ui.Button("DE ⇄ EN").Key("cmp-ai-trans").Style(s.Padding(3, 8)).Tooltip(a.tr("Entwurf zwischen Deutsch und Englisch übersetzen", "Translate draft between German and English")).OnClick(func() {
				if !a.composeAILoading {
					a.RunComposeAI(context.Background(), "translate_draft", "")
					a.notifyUI()
				}
			})
			ui.Button(a.tr("Prüfen", "Review")).Key("cmp-ai-review").Style(s.Padding(3, 8)).Tooltip(a.tr("Antwort auf fehlende Punkte, Tonfall & vergessene Anhänge prüfen", "Check reply for missed questions, tone & forgotten attachments")).OnClick(func() {
				if !a.composeAILoading {
					a.RunComposeAI(context.Background(), "review_draft", "")
					a.notifyUI()
				}
			})
		})

		// Below everything else: it comes and goes when the text field loses the focus, which a click
		// on a button above does, and must not move that button away.
		a.renderComposeAIOutput()
		a.renderComposeSelectionAI()
	})
}

// renderComposeAIPanel is the desktop compose window's AI side panel, in the shared side-panel
// look: header with the model pill, quick actions as a list, the result, and the prompt
// composer pinned to the bottom.
func (a *App) renderComposeAIPanel() {
	hasReplySource := a.composeSourceMsg != nil || a.composeReplyTo != ""
	busy := a.composeAILoading
	ui.Column().Key("cmp-ai-box").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
		a.sidePanelHeader("cmp-ai-hd", iconSparkles, a.tr("KI-Hilfe beim Schreiben", "AI Writing Assistant"),
			func() { a.renderCopilotModelPill("cmp-ai-model-pill") },
			func() {
				if a.composeAIUndoReady && !busy {
					ghostIconBtn("cmp-ai-undo", iconUndo, a.tr("KI-Text rückgängig", "Undo AI text"), ghostNeutral, false, false).OnClick(func() {
						defer a.notifyUI()
						a.undoComposeAIApply()
					})
				}
			},
			"", func() { a.composeAIOpen = false })
		if a.copilotModelOpen {
			ui.Column().Key("cmp-ai-settings").Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.Background(s.Palette.Background), s.BorderColor(s.Palette.
				Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				a.renderCopilotModelSettings()
			})
		}
		ui.ScrollView().Key("cmp-ai-scroll").TrackScroll(a.scrollState("cmp-ai-scroll")).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
				a.renderComposeAIOutput()
				sidePanelSectionLabel(a.tr("Schnellaktionen", "Quick actions"))
				if hasReplySource {
					a.sidePanelSuggestion("cmp-ai-reply", iconReply, a.tr("Antwort entwerfen", "Draft Reply"), a.tr("Antwort auf die Original-Mail", "Reply to the original email"), busy, func() {
						a.RunComposeAI(context.Background(), "draft_reply", "")
					})
				}
				a.sidePanelSuggestion("cmp-ai-improve", iconSparkles, a.tr("Verbessern", "Polish"), a.tr("Klarer und flüssiger formulieren", "Clearer, smoother wording"), busy, func() {
					a.RunComposeAI(context.Background(), "improve_draft", "")
				})
				a.sidePanelSuggestion("cmp-ai-short", iconPen, a.tr("Kürzer", "Shorter"), a.tr("Auf das Wesentliche kürzen", "Cut to the essentials"), busy, func() {
					a.RunComposeAI(context.Background(), "improve_draft", "kurz")
				})
				a.sidePanelSuggestion("cmp-ai-formal", iconPen, a.tr("Formeller", "More Formal"), a.tr("Höflicher, geschäftlicher Ton", "Polite, business tone"), busy, func() {
					a.RunComposeAI(context.Background(), "improve_draft", "formal")
				})
				a.sidePanelSuggestion("cmp-ai-trans", iconGlobe, "DE ⇄ EN", a.tr("Zwischen Deutsch & Englisch übersetzen", "Translate draft between German & English"), busy, func() {
					a.RunComposeAI(context.Background(), "translate_draft", "")
				})
				a.sidePanelSuggestion("cmp-ai-review", iconShieldChk, a.tr("Prüfen", "Review"), a.tr("Fehlende Punkte, Tonfall, vergessene Anhänge", "Missed questions, tone, forgotten attachments"), busy, func() {
					a.RunComposeAI(context.Background(), "review_draft", "")
				})
				a.renderComposeSelectionAI() // last, see the phone panel above
			})
		})
		goLabel := a.tr("Generieren", "Generate")
		if busy {
			goLabel = a.tr("Läuft…", "Working…")
		}
		a.sidePanelComposer(sidePanelComposerOpts{
			Key:         "cmp-ai-prompt",
			Text:        &a.composeAIPrompt,
			Placeholder: a.tr("Was soll die KI schreiben oder ändern?", "What should the AI write or change?"),
			Focus:       &a.focusComposeAI,
			Busy:        busy,
			SendLabel:   goLabel,
			SendIcon:    iconSparkles,
			SendTip:     a.tr("Generieren (⌘↩)", "Generate (⌘↩)"),
			Hint:        a.tr("⌘↩ zum Generieren", "⌘↩ to generate"),
			OnSubmit: func(viaShortcut bool) {
				if viaShortcut {
					a.composeAIHandledEnter = true
				}
				a.RunComposeAI(context.Background(), "", "")
			},
		})
	})
}

// renderComposeAIOutput shows progress, errors, review notes and the suggested text.
func (a *App) renderComposeAIOutput() {
	if a.composeAILoading {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Padding(4, 0)).Children(func() {
			ui.Spinner()
			ui.Text(a.tr("KI formuliert Vorschlag…", "AI is drafting suggestion…")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		})
	}

	if a.composeAIError != "" {
		ui.Text(a.composeAIError).Style(s.FontSize(11.5), s.TextColor(s.Palette.Danger))
	}

	if len(a.composeAIReview) > 0 {
		ui.Column().Key("cmp-ai-review-box").Style(s.Width(s.Fill), s.Padding(6, 8), s.Radius(6), s.Background(withAlpha(s.Palette.
			Warning, 0.12)), s.BorderWidth(1), s.BorderColor(withAlpha(s.Palette.
			Warning, 0.40)), s.Gap(3)).Children(func() {
			ui.Text(a.tr("KI-Prüfhinweise:", "AI review notes:")).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Warning))
			for _, issue := range a.composeAIReview {
				ui.Text("• "+issue).Style(s.FontSize(11.5), s.TextColor(s.Palette.Text))
			}
		})
	}

	if a.composeAIResult != "" {
		ui.Column().Key("cmp-ai-preview").Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(6), s.Background(s.Palette.
			Background), s.BorderWidth(1), s.BorderColor(s.Palette.
			Border), s.Gap(6)).Children(func() {
			if a.composeAISubject != "" {
				ui.Text(a.tr("Betreff: ", "Subject: ")+a.composeAISubject).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent)).Selectable()
			}
			ui.ScrollView().Key("cmp-ai-prev-scroll").TrackScroll(a.scrollState("cmp-ai-prev-scroll")).Style(s.Width(s.Fill), s.MaxHeight(140)).Children(func() {
				ui.Text(a.composeAIResult).Style(s.FontSize(12), s.TextColor(s.Palette.Text)).Selectable()
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
				// The rewrite of a passage must not replace the whole mail.
				if a.composeAIMode != "rewrite_selection" && a.composeAIMode != "write_passage" {
					ui.PrimaryButton(a.tr("Übernehmen", "Use Draft")).Key("cmp-ai-apply").Tooltip(a.tr("Ersetzt deinen Entwurfstext (Signatur & Zitat bleiben erhalten)", "Replaces your draft text (keeps signature & reply quote)")).OnClick(func() {
						defer a.notifyUI()
						a.applyComposeAIResult(true)
					})
				}
				ui.Button(a.tr("Einfügen", "Insert")).Key("cmp-ai-insert").Tooltip(a.tr("Fügt den Text zusätzlich an der Cursorposition ein", "Inserts text without replacing existing draft")).OnClick(func() {
					defer a.notifyUI()
					a.applyComposeAIResult(false)
				})
				ui.Spacer()
				ui.Button(a.tr("Verwerfen", "Dismiss")).Key("cmp-ai-discard").OnClick(func() {
					a.composeAIResult = ""
					a.composeAISubject = ""
					a.composeAIReview = nil
					a.notifyUI()
				})
			})
		})
	}
}
