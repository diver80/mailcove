package nativeui

import (
	"context"
	"html"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// AI right in the text: a selected passage is rewritten in its place, and a line "/what to write"
// and Tab becomes that text. Encrypted and decrypted mail is refused in runComposeAI, like for the
// AI panel.

// inlineRewrite is a way to rewrite a selected passage.
type inlineRewrite struct {
	id, de, en string
	tone       string
	request    string
}

var inlineRewrites = []inlineRewrite{
	{"short", "Kürzer", "Shorter", "kurz", "Make the passage clearly shorter."},
	{"friendly", "Freundlicher", "Friendlier", "freundlich", "Make the passage friendlier and warmer, without exaggerating."},
	{"formal", "Formeller", "More formal", "formal", "Make the passage more formal and polite."},
	{"grammar", "Fehler korrigieren", "Fix grammar", "", "Correct spelling, grammar and punctuation only. Leave wording and tone as they are."},
}

func inlineRewriteByID(id string) (inlineRewrite, bool) {
	for _, r := range inlineRewrites {
		if r.id == id {
			return r, true
		}
	}
	return inlineRewrite{}, false
}

// inlineAIButtonsHTML are the buttons in the HTML editor's bar over selected text.
func inlineAIButtonsHTML(lang string) string {
	var b strings.Builder
	for _, r := range inlineRewrites {
		b.WriteString(`<button data-ai="` + r.id + `">` + html.EscapeString(trLang(lang, r.de, r.en)) + `</button>`)
	}
	return b.String()
}

// slashRequest is what a line "/tell Ann yes" asks the AI to write ("" = nothing).
func slashRequest(line string) string {
	req, ok := strings.CutPrefix(strings.TrimSpace(line), "/")
	if req = strings.TrimSpace(req); !ok || strings.HasPrefix(req, "/") || len([]rune(req)) < 2 {
		return ""
	}
	return req
}

// NotifyComposeInlineAI: the HTML editor marked a passage for the AI, op says what for (UI thread).
func (a *App) NotifyComposeInlineAI(op string) {
	ed := a.composeEditor
	if !a.composeOpen || ed == nil {
		return
	}
	if a.composeAILoading {
		a.toast(a.tr("Die KI schreibt noch am letzten Auftrag.", "The AI is still working on the last request."), "info")
		return
	}
	session := a.composeSessionSeq
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		p, ok := ed.AIPassage(ctx)
		cancel()
		a.emitUpdate(func() {
			if !a.composeOpen || session != a.composeSessionSeq {
				return
			}
			if !ok {
				a.passageRefused()
				return
			}
			a.runEditorPassage(op, p)
		})
	}()
}

func (a *App) passageRefused() {
	a.toast(a.tr("Diese Stelle kann die KI nicht umschreiben. Bitte anders markieren.", "The AI cannot rewrite this passage. Please select it differently."), "info")
}

func (a *App) runEditorPassage(op string, p editorPassage) {
	ed := a.composeEditor
	placeIn := func(toHTML func(answer string) (string, bool)) func(context.Context, string, func(bool)) {
		return func(ctx context.Context, answer string, done func(bool)) {
			placed := false
			if frag, ok := toHTML(answer); ok {
				c, cancel := context.WithTimeout(ctx, 3*time.Second)
				placed = ed.PlaceAI(c, p.ID, frag)
				cancel()
			}
			a.emitUpdate(func() { done(placed) })
		}
	}
	if op == "prompt" {
		request := slashRequest(p.Text)
		if request == "" {
			a.passageRefused()
			return
		}
		a.runInlinePrompt(request, placeIn(func(answer string) (string, bool) { return inlineTextHTML(answer), true }))
		return
	}
	marked, ok := markPassage(p.HTML)
	if !ok {
		a.passageRefused()
		return
	}
	place := placeIn(marked.html)
	a.runInlineRewrite(op, marked.Text, func(ctx context.Context, answer string, done func(bool)) {
		if strings.TrimSpace(strings.ReplaceAll(answer, "\r\n", "\n")) == marked.Text {
			a.emitUpdate(func() { a.passageUnchanged(); done(true) })
			return
		}
		place(ctx, answer, done)
	})
}

func (a *App) passageUnchanged() {
	a.toast(a.tr("Die KI ändert daran nichts.", "The AI would change nothing here."), "info")
}

// inlineTextHTML is text for a place inside a paragraph: a single paragraph needs none of its own.
func inlineTextHTML(text string) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if strings.Contains(text, "\n\n") {
		return plainBlockToEditableHTML(text)
	}
	return strings.ReplaceAll(html.EscapeString(text), "\n", "<br>")
}

func (a *App) runInlineRewrite(op, passage string, place func(context.Context, string, func(bool))) {
	r, ok := inlineRewriteByID(op)
	if !ok {
		return
	}
	a.runInline(composeAIRun{mode: "rewrite_selection", tone: r.tone, prompt: r.request, passage: passage, place: place})
}

func (a *App) runInlinePrompt(request string, place func(context.Context, string, func(bool))) {
	if request != "" {
		a.runInline(composeAIRun{mode: "write_passage", prompt: request, place: place})
	}
}

func (a *App) runInline(r composeAIRun) {
	a.runComposeAI(context.Background(), r)
}

// Plain-text and Markdown editor.

// rememberComposeSelection keeps the selection the user leaves in the text field, for the AI panel.
func (a *App) rememberComposeSelection(start, end int) {
	before := a.composeSelectedText()
	a.composeSelA, a.composeSelB, a.composeSelBody = min(start, end), max(start, end), a.composeBody
	if a.composeAIOpen && a.composeSelectedText() != before {
		a.notifyUI()
	}
}

// composeSelectedText is the passage selected in the text field, "" without one or when the text
// has changed since, or when it reaches into the signature or a quote.
func (a *App) composeSelectedText() string {
	body := []rune(a.composeBody)
	if a.composeUsingWYSIWYG() || a.composeSelBody != a.composeBody || a.composeSelA < 0 || a.composeSelB > len(body) || a.composeSelA >= a.composeSelB {
		return ""
	}
	lines := strings.Split(a.composeBody, "\n")
	if own := len([]rune(strings.Join(lines[:composeTailStart(lines)], "\n"))); own == 0 || a.composeSelB > own+1 {
		return ""
	}
	text := string(body[a.composeSelA:a.composeSelB])
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}

// placeInBody puts an answer in place of old, which stood at rune offset at of the text field.
func (a *App) placeInBody(at int, old string) func(context.Context, string, func(bool)) {
	return func(_ context.Context, answer string, done func(bool)) {
		a.emitUpdate(func() {
			body := []rune(a.composeBody)
			n := len([]rune(old))
			if !a.composeOpen || a.composeUsingWYSIWYG() || at+n > len(body) || string(body[at:at+n]) != old {
				done(false)
				return
			}
			// The blanks around a selection are not the AI's business.
			lead := old[:len(old)-len(strings.TrimLeft(old, " \t\n"))]
			trail := old[len(strings.TrimRight(old, " \t\n")):]
			next := lead + plainPassage(answer) + trail
			if next == old {
				a.passageUnchanged()
				done(true)
				return
			}
			a.composeAIBeforeUndo, a.composeAIUndoReady = extractComposeUserTextOnly(a.composeBody), true
			a.composeBody = string(body[:at]) + next + string(body[at+n:])
			a.composeCaret, a.composeCaretBody = at+len([]rune(next)), a.composeBody
			a.composeCaretOK, a.composeCaretApply = true, true
			a.composeDirtyAt = clockNow()
			done(true)
		})
	}
}

// rewriteComposeSelection rewrites the passage selected in the text field (UI thread).
func (a *App) rewriteComposeSelection(op string) {
	if text := a.composeSelectedText(); text != "" {
		a.runInlineRewrite(op, text, a.placeInBody(a.composeSelA, text))
	}
}

// runComposeSlash is Tab in the text field: a line "/what to write" with the caret in it is sent to
// the AI. It reports whether there was one.
func (a *App) runComposeSlash(start, end int) bool {
	body := []rune(a.composeBody)
	if start != end || end > len(body) || !a.cfg.Features.Assistant || a.composeAILoading {
		return false
	}
	from, to := end, end
	for from > 0 && body[from-1] != '\n' {
		from--
	}
	for to < len(body) && body[to] != '\n' {
		to++
	}
	line := string(body[from:to])
	request := slashRequest(line)
	if request == "" || strings.Count(string(body[:from]), "\n") >= composeTailStart(strings.Split(a.composeBody, "\n")) {
		return false
	}
	a.runInlinePrompt(request, a.placeInBody(from, line))
	a.notifyUI()
	return true
}

// renderComposeSelectionAI offers the rewrites for the passage selected in the text field.
func (a *App) renderComposeSelectionAI() {
	text := a.composeSelectedText()
	if text == "" || a.composeAILoading {
		return
	}
	ui.Column().Key("cmp-ai-sel").Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
		ui.Text(a.tr("Nur markierter Text: ", "Selected text only: ")+"„"+truncateText(strings.Join(strings.Fields(text), " "), 60)+"“").
			Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		ui.Row().Style(s.Width(s.Fill), s.Gap(5), s.Wrap(true), s.Align(s.Center)).Children(func() {
			for _, r := range inlineRewrites {
				ui.Button(a.tr(r.de, r.en)).Key("cmp-ai-sel-" + r.id).Style(s.Padding(3, 8)).Style(phoneTapHeight()...).OnClick(func() {
					a.rewriteComposeSelection(r.id)
					a.notifyUI()
				})
			}
		})
	})
}
