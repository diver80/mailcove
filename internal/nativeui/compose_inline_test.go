package nativeui

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// writingAI answers every request with the body answer() gives and keeps what it was sent.
type writingAI struct {
	mu     sync.Mutex
	answer string
	got    []string
}

func (w *writingAI) requests() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.got...)
}

func inlineApp(t *testing.T, answer string) (*App, *uiLoop, *writingAI) {
	t.Helper()
	w := &writingAI{answer: answer}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.mu.Lock()
		w.got = append(w.got, string(body))
		text, _ := json.Marshal(map[string]any{"answer": "ok", "proposals": []map[string]any{{"kind": "draft_reply", "title": "x", "summary": "x", "body": w.answer}}})
		w.mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(rw).Encode(map[string]any{"id": "c", "object": "chat.completion", "model": "m", "choices": []map[string]any{{"index": 0, "finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": string(text)}}}})
	}))
	t.Cleanup(srv.Close)
	st := newTestStack(t)
	cfg, _ := st.box.load()
	cfg.AI.Agent.Endpoint = srv.URL + "/v1"
	cfg.AI.Default = cfg.AI.Agent
	if err := st.box.save(cfg); err != nil {
		t.Fatal(err)
	}
	app := st.newApp()
	loop := attachUILoop(app, nil)
	app.engineReady, app.readOnly = true, false
	return app, loop, w
}

func TestInlineRewriteInTheHTMLEditor(t *testing.T) {
	app, loop, ai := inlineApp(t, "Hi ⟦1⟧Ann⟦/1⟧!")
	ed := &fakeComposeEditorHost{ensured: true, passage: editorPassage{ID: 7, HTML: "Hallo liebe <b>Ann</b>!", Text: "Hallo liebe Ann!"}}
	app.SetComposeEditorHost(ed)
	app.OpenComposeNew()
	app.composeSubject = "Betreff bleibt hier"
	app.NotifyComposeInlineAI("short")
	placed := func() string { ed.mu.Lock(); defer ed.mu.Unlock(); return ed.placed }
	if !loop.waitUntil(t, 5*time.Second, func() bool { return placed() != "" && !app.composeAILoading }) {
		t.Fatalf("not placed: %q", app.composeAIError)
	}
	if placed() != "Hi <b>Ann</b>!" || app.composeAIOpen || app.composeAIUndoReady {
		t.Fatalf("%q panel=%v undo=%v", placed(), app.composeAIOpen, app.composeAIUndoReady)
	}
	if req := strings.Join(ai.requests(), "\n"); !strings.Contains(req, "Hallo liebe ⟦1⟧Ann⟦/1⟧!") || strings.Contains(req, "Betreff bleibt hier") {
		t.Fatalf("sent %s", req)
	}
	// The text changed meanwhile: the suggestion is not lost.
	ed.mu.Lock()
	ed.refuse = true
	ed.mu.Unlock()
	app.NotifyComposeInlineAI("formal")
	if !loop.waitUntil(t, 5*time.Second, func() bool { return app.composeAIResult != "" }) || app.composeAIResult != "Hi Ann!" || !app.composeAIOpen || app.composeAILoading {
		t.Fatalf("%q", app.composeAIResult)
	}
}

func TestInlineAINeverSeesEncryptedMail(t *testing.T) {
	for name, set := range map[string]func(*App){
		"encrypt":   func(a *App) { a.composeEncrypt = true },
		"decrypted": func(a *App) { a.composeHasDecrypted = true },
		"source": func(a *App) {
			a.composeSourceMsg = &backend.MessageDetail{}
			a.composeSourceMsg.Security.Encrypted = true
		},
	} {
		app, loop, ai := inlineApp(t, "x")
		ed := &fakeComposeEditorHost{ensured: true, passage: editorPassage{ID: 1, HTML: "geheim", Text: "/geheim"}}
		app.SetComposeEditorHost(ed)
		app.OpenComposeNew()
		set(app)
		app.NotifyComposeInlineAI("short")
		app.NotifyComposeInlineAI("prompt")
		loop.waitUntil(t, 5*time.Second, func() bool { return app.composeAIError != "" })
		app.composeEditor = nil
		app.composeBody = "geheim\n/schreib was"
		app.rememberComposeSelection(0, 6)
		app.rewriteComposeSelection("short")
		app.runComposeSlash(19, 19)
		loop.waitUntil(t, 200*time.Millisecond, func() bool { return false })
		if len(ai.requests()) != 0 || app.composeAILoading || app.composeAIError == "" || app.composeBody != "geheim\n/schreib was" {
			t.Fatalf("%s: %d requests, %q", name, len(ai.requests()), app.composeAIError)
		}
	}
}

func TestInlineAIInTheTextField(t *testing.T) {
	app, loop, ai := inlineApp(t, "Passt mir.")
	app.OpenComposeNew()
	app.composeEditor = nil
	app.composeBody = "Hallo Ann,\nTut mir leid, aber das passt mir ganz gut. \nGruß\n-- \nIch"
	app.rememberComposeSelection(11, 55)
	if app.composeSelectedText() == "" {
		t.Fatal("nothing selected")
	}
	app.rewriteComposeSelection("short")
	if !loop.waitUntil(t, 5*time.Second, func() bool { return !app.composeAILoading }) || app.composeBody != "Hallo Ann,\nPasst mir. \nGruß\n-- \nIch" {
		t.Fatalf("%q %q", app.composeBody, app.composeAIError)
	}
	app.undoComposeAIApply()
	if !strings.Contains(app.composeBody, "Tut mir leid") {
		t.Fatalf("undo: %q", app.composeBody)
	}
	// Neither the signature nor an old selection.
	app.rememberComposeSelection(len([]rune(app.composeBody))-2, len([]rune(app.composeBody)))
	if got := app.composeSelectedText(); got != "" {
		t.Fatalf("signature: %q", got)
	}

	// A line with a request.
	app.composeBody = "Hallo Ann,\n/sag zu, Dienstag\nGruß"
	if app.runComposeSlash(3, 3) {
		t.Fatal("no request in this line")
	}
	if !app.runComposeSlash(20, 20) || !loop.waitUntil(t, 5*time.Second, func() bool { return !app.composeAILoading }) || app.composeBody != "Hallo Ann,\nPasst mir.\nGruß" {
		t.Fatalf("%q %q", app.composeBody, app.composeAIError)
	}
	if got := ai.requests(); !strings.Contains(got[len(got)-1], "Owner request: sag zu, Dienstag") {
		t.Fatalf("%s", got[len(got)-1])
	}
	// Changed while the AI was writing.
	app.composeBody = "/sag ab bitte"
	app.runComposeSlash(13, 13)
	app.composeBody = "doch selbst geschrieben"
	if !loop.waitUntil(t, 5*time.Second, func() bool { return app.composeAIResult == "Passt mir." }) || app.composeBody != "doch selbst geschrieben" {
		t.Fatalf("%q %q", app.composeBody, app.composeAIResult)
	}
	for line, want := range map[string]string{"/ sag zu": "sag zu", "//x y": "", "/": "", "/a": "", "a /b": "", "  /ab ": "ab"} {
		if got := slashRequest(line); got != want {
			t.Errorf("%q: %q", line, got)
		}
	}
}

func TestSelectionButtonsShowInTheAIPanel(t *testing.T) {
	app, _, _ := inlineApp(t, "x")
	app.OpenComposeNew()
	app.composeEditor = nil
	app.composeBody = "Hallo Ann, das ist ein Text."
	app.composeAIOpen = true
	app.rememberComposeSelection(0, 9)
	tt := ui.NewTester(app.RenderComposeWindow, 1100, 900)
	tt.Frame()
	if _, ok := tt.Find("Freundlicher"); !ok {
		t.Fatalf("%v", tt.Texts())
	}
	doc := composeEditorDocumentHTML("<p>x</p>", app.composeThemePalette(), "de")
	if !strings.Contains(doc, `<button data-ai="grammar">Fehler korrigieren</button>`) || strings.Contains(doc, "%!") {
		t.Fatal("the editor page lacks the AI buttons")
	}
}

func TestPassageThatWouldLoseSomething(t *testing.T) {
	p, ok := markPassage("liebe ")
	if got, _ := p.html("teure"); !ok || got != "teure " {
		t.Errorf("blank after the word: %q", got)
	}
	for _, frag := range []string{"<td>A1</td><td>B1</td>", " <tr><td>A</td></tr><tr><td>B</td></tr>"} {
		if _, ok := markPassage(frag); ok {
			t.Errorf("cells would merge: %s", frag)
		}
	}
	p, _ = markPassage("<b>liebe </b>")
	if got, _ := p.html("⟦1⟧teure⟦/1⟧"); got != "<b>teure </b>" {
		t.Errorf("blank in the element: %q", got)
	}
	p, _ = markPassage("<b><i>liebe </i></b>Anna")
	if got, ok := p.html("⟦1⟧⟦2⟧liebe ⟦/2⟧⟦/1⟧Anna"); !ok || got != "<b><i>liebe </i></b>Anna" {
		t.Errorf("nested, unchanged: %q", got)
	}
	if got, _ := p.html("⟦1⟧⟦2⟧liebe⟦/2⟧⟦/1⟧ Anna"); got != "<b><i>liebe</i></b> Anna" {
		t.Errorf("blank behind the marks: %q", got)
	}
	p, _ = markPassage("<b>liebe\u00a0</b>Anna")
	if got, _ := p.html("⟦1⟧liebe\u00a0⟦/1⟧Anna"); got != "<b>liebe\u00a0</b>Anna" {
		t.Errorf("non-breaking blank: %q", got)
	}
	p, _ = markPassage(`<b>a <img src="x.png"></b>`)
	if got, _ := p.html("⟦1⟧a ⟦2/⟧⟦/1⟧"); strings.HasSuffix(got, " </b>") {
		t.Errorf("blank after a picture: %q", got)
	}
	p, _ = markPassage(`Mehr <a href="https://x.de">hier</a> und dann`)
	for answer, want := range map[string]bool{
		"Mehr ⟦1⟧da⟦/1⟧.": true, "Mehr ⟦1/⟧.": false, "⟦1⟧⟦/1⟧Mehr da.": false, "Mehr ⟦1⟧da und so weiter": false,
	} {
		if got, ok := p.html(answer); ok != want {
			t.Errorf("%s: %q %v", answer, got, ok)
		}
	}
}

func TestInlineAIRefusals(t *testing.T) {
	app, loop, ai := inlineApp(t, "Hallo ⟦1⟧Ann⟦/1⟧!")
	ed := &fakeComposeEditorHost{ensured: true, passage: editorPassage{ID: 1, HTML: "Hallo <b>Ann</b>!", Text: "Hallo Ann!"}}
	app.SetComposeEditorHost(ed)
	app.OpenComposeNew()
	done := func() bool { return len(ai.requests()) > 0 && !app.composeAILoading }

	// Nothing to correct is no failure.
	app.NotifyComposeInlineAI("grammar")
	if !loop.waitUntil(t, 5*time.Second, done) || ed.placed != "" || app.composeAIResult != "" || app.composeAIOpen {
		t.Fatalf("placed %q, result %q", ed.placed, app.composeAIResult)
	}
	// The panel never offers to replace the whole mail with one passage.
	ed.refuse = true
	ai.mu.Lock()
	ai.answer = "Hi ⟦1⟧Ann⟦/1⟧!"
	ai.mu.Unlock()
	app.NotifyComposeInlineAI("short")
	if !loop.waitUntil(t, 5*time.Second, func() bool { return app.composeAIResult != "" }) {
		t.Fatal("no suggestion")
	}
	texts := func() string {
		tt := ui.NewTester(app.RenderComposeWindow, 1100, 900)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}
	if got := texts(); strings.Contains(got, "Übernehmen") || !strings.Contains(got, "Einfügen") {
		t.Fatal(got)
	}
	// A second request while one runs is not started and not silent.
	app.composeAILoading, app.toasts = true, nil
	before := len(ai.requests())
	app.NotifyComposeInlineAI("short")
	app.composeAILoading = false
	if len(ai.requests()) != before || len(app.toasts) != 1 {
		t.Fatalf("%+v", app.toasts)
	}
}

// Leaving the text field with a selection must not move the buttons under the mouse.
func TestSelectionDoesNotMoveQuickActions(t *testing.T) {
	app, _, _ := inlineApp(t, "x")
	app.OpenComposeNew()
	app.composeEditor = nil
	app.composeBody = "Hallo Ann, das ist ein Text."
	app.composeAIOpen = true
	tt := ui.NewTester(app.RenderComposeWindow, 1100, 900)
	tt.Frame()
	before, ok := tt.Find("Verbessern")
	app.rememberComposeSelection(0, 9)
	tt.Frame()
	after, ok2 := tt.Find("Verbessern")
	if _, shown := tt.Find("Freundlicher"); !ok || !ok2 || !shown || before != after {
		t.Fatalf("%v %v shown=%v", before, after, shown)
	}
}
