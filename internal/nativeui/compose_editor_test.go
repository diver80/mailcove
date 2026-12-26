package nativeui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/events"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/triage"
)

type fakeComposeEditorHost struct {
	mu       sync.Mutex
	ensured  bool
	passage  editorPassage
	refuse   bool   // PlaceAI: the text has changed
	placed   string // the HTML it put in
	loaded   []string
	sigs     []string
	inserted []string
	outHTML  string
	outText  string
}

func (f *fakeComposeEditorHost) Widget() ui.NativeWebView {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.ensured {
		return nil
	}
	return (*mygo.WebView)(nil)
}

func (f *fakeComposeEditorHost) Ensure() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensured = true
	return nil
}

func (f *fakeComposeEditorHost) LoadContent(initialHTML string, pal ComposeThemePalette, lang string) error {
	_ = ComposeThemePalette(pal)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loaded = append(f.loaded, composeEditorDocumentHTML(initialHTML, pal, lang))
	return nil
}

func (f *fakeComposeEditorHost) UpdateSignature(sigHTML string) {
	f.mu.Lock()
	f.sigs = append(f.sigs, sigHTML)
	f.mu.Unlock()
}

func (f *fakeComposeEditorHost) UpdateTheme(ComposeThemePalette) {}

func (f *fakeComposeEditorHost) InsertHTML(fragHTML string) {
	f.mu.Lock()
	f.inserted = append(f.inserted, fragHTML)
	f.mu.Unlock()
}

func (f *fakeComposeEditorHost) SetUserHTML(fragHTML string) {
	f.mu.Lock()
	f.inserted = append(f.inserted, "SET:"+fragHTML)
	f.mu.Unlock()
}

func (f *fakeComposeEditorHost) ReadContent(context.Context) (string, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.outHTML, f.outText, true
}

func (f *fakeComposeEditorHost) AIPassage(context.Context) (editorPassage, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.passage, f.passage.ID > 0
}
func (f *fakeComposeEditorHost) PlaceAI(_ context.Context, id int, frag string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id != f.passage.ID || f.refuse {
		return false
	}
	f.placed = frag
	return true
}
func (f *fakeComposeEditorHost) Focus()   {}
func (f *fakeComposeEditorHost) Destroy() {}

func TestComposeEditorSanitizesForwardHTMLAndReadsOnSend(t *testing.T) {
	initial := buildComposeEditorInitialHTML(
		"Hallo!",
		"Alice Example\nExample GmbH",
		"---------- Forwarded message ----------\nFrom: bob@example.com",
		`<div><p>Bericht</p><script>alert(1)</script><p onclick="evil()">Text</p></div>`,
		nil,
		"",
	)
	if strings.Contains(initial, "<script") || strings.Contains(initial, "onclick") {
		t.Fatalf("buildComposeEditorInitialHTML kept unsafe markup: %s", initial)
	}
	if !strings.Contains(initial, `data-mdv-sig="1"`) || !strings.Contains(initial, `data-mdv-fwd="1"`) || !strings.Contains(initial, "Bericht") {
		t.Fatalf("unexpected initial HTML: %s", initial)
	}
	doc := composeEditorDocumentHTML(initial, ComposeThemePalette{
		Bg: "#151821", Surface: "#1e222d", Text: "#e6edf3", Muted: "#9ca3af", Border: "#2f3545", Accent: "#f59e0b", Dark: true,
	}, "de")
	for _, want := range []string{"tbl-r-add", "tbl-c-add", "insertOrderedList", "removeFormat", "btn-img", "btn-tbl"} {
		if !strings.Contains(doc, want) {
			t.Fatalf("compose editor document missing %q", want)
		}
	}
}

type composeCaptureRPC struct {
	mu   sync.Mutex
	sent []backend.ComposeRequest
}

func (*composeCaptureRPC) Connected() bool { return true }
func (r *composeCaptureRPC) Call(_ context.Context, method string, params any) (json.RawMessage, error) {
	if method == "compose.send" {
		raw, _ := json.Marshal(params)
		var req backend.ComposeRequest
		_ = json.Unmarshal(raw, &req)
		r.mu.Lock()
		r.sent = append(r.sent, req)
		r.mu.Unlock()
		return json.RawMessage(`{"ok":true}`), nil
	}
	return json.RawMessage(`{}`), nil
}

func TestComposeWYSIWYGSendAndFileDrop(t *testing.T) {
	cfg := config.Default()
	cfg.Language = "de"
	cfg.Mailbox.ReadOnly = false
	rpc := &composeCaptureRPC{}
	bc := backend.New(backend.Options{
		Engine:     rpc,
		Events:     events.NewHub(),
		Store:      triage.NewStoreAt(t.TempDir()),
		LoadConfig: func() (config.Config, error) { return cfg, nil },
		Version:    "test",
	})
	uiQueue := make(chan func(), 32)
	app := NewApp(Options{
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		Backend:      bc,
	})
	app.SetHooks(func(fn func()) { uiQueue <- fn }, nil, nil, nil, nil)
	host := &fakeComposeEditorHost{
		outHTML: `<!doctype html><html><body><p><b>Fett</b> und <img src="data:image/png;base64,iVBORw0KGgo="></p></body></html>`,
		outText: "Fett und",
	}
	app.SetComposeEditorHost(host)
	app.OpenComposeNew()
	app.composeTo = "alice@example.com"
	app.composeSubject = "WYSIWYG Test"

	tmpFile := filepath.Join(t.TempDir(), "angebot.pdf")
	if err := os.WriteFile(tmpFile, []byte("%PDF-1.4"), 0o600); err != nil {
		t.Fatal(err)
	}

	tt := ui.NewTester(func() {
		app.winW = 1280
		app.winH = 820
		app.renderComposeContent(true)
	}, 900, 680)
	tt.Frame()

	if len(host.loaded) != 1 {
		t.Fatalf("expected WebView editor loaded once on first frame, got %d", len(host.loaded))
	}
	if !tt.DropFiles(pt(400, 300), tmpFile) {
		t.Fatal("compose container did not accept dropped file")
	}
	tt.Frame()
	if len(app.composeAttachments) != 1 || app.composeAttachments[0] != tmpFile {
		t.Fatalf("dropped attachment not added: %v", app.composeAttachments)
	}

	app.SendCompose(context.Background(), app.buildComposeReq(false))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case fn := <-uiQueue:
			if fn != nil {
				fn()
			}
		default:
			rpc.mu.Lock()
			n := len(rpc.sent)
			rpc.mu.Unlock()
			if n > 0 {
				goto done
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
done:
	rpc.mu.Lock()
	defer rpc.mu.Unlock()
	if len(rpc.sent) != 1 {
		t.Fatalf("expected 1 sent request, got %d", len(rpc.sent))
	}
	sent := rpc.sent[0]
	if !sent.IsHTML || !strings.Contains(sent.BodyHTML, "<b>Fett</b>") || sent.Body != "Fett und" {
		t.Fatalf("expected WYSIWYG HTML/text forwarded to compose.send, got %+v", sent)
	}
}

func TestSettingsModelFieldRendersDropdownWhenModelsAvailable(t *testing.T) {
	cfg := config.Default()
	cfg.Language = "en"
	cfg.AI.Agent.Backend = "ollama"
	cfg.AI.Agent.Model = "example-mini:latest"
	cfg.AI.Default = cfg.AI.Agent
	app := NewApp(Options{
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(config.Config) error { return nil },
		Store:        triage.NewStoreAt(t.TempDir()),
	})
	app.OpenSettings()
	app.settings.tab = settingsTabAI
	app.settings.std.modelsKey = "ollama|"
	app.settings.std.models = []string{"example-mini:latest", "example-pro:latest"}

	tt := ui.NewTester(func() {
		app.winW = 1280
		app.winH = 820
		app.renderSettingsModal()
	}, 900, 760)
	tt.Frame()
	if !tt.HasText("example-mini:latest") {
		t.Fatalf("expected model select displaying example-mini:latest, texts=%v", tt.Texts())
	}
}

func TestComposeEditorEnhancedToolbarAndImageControls(t *testing.T) {
	pal := ComposeThemePalette{
		Bg:      "#111317",
		Surface: "#1a1d24",
		Text:    "#f3f4f6",
		Muted:   "#9ca3af",
		Border:  "#2e3340",
		Accent:  "#f59e0b",
		Dark:    true,
	}
	for _, lang := range []string{"de", "en"} {
		doc := composeEditorDocumentHTML("<p>Hello</p>", pal, lang)
		if strings.Contains(doc, "%!(") {
			t.Fatalf("lang=%s: unexpected fmt.Sprintf error in compose HTML:\n%s", lang, doc)
		}
		for _, want := range []string{
			`id="btn-undo"`,
			`id="btn-redo"`,
			`id="btn-hr"`,
			`id="img-bar"`,
			`id="img-handle"`,
			`data-img-pct="25"`,
			`data-img-pct="50"`,
			`data-img-pct="75"`,
			`data-img-pct="100"`,
			`id="img-smaller"`,
			`id="img-larger"`,
			`id="img-del"`,
			`mdv-img-sel`,
			`#editor [data-mdv-sig="1"]`,
			`protectSignatures`,
			`ensureParagraphInUserBox`,
			`defaultParagraphSeparator`,
			`insertSoftLineBreak`,
			`#editor p { margin: 0 0 0.75em 0; }`,
			`updateFormatStates`,
			`sanitizePastedHTML`,
			`DOMParser`,
			`clampSelectionBeforeSig`,
			`normalizeUserDivsPreservingSelection`,
			`ensureTrailingBRSentinel`,
			`removeAttribute('contenteditable')`,
		} {
			if !strings.Contains(doc, want) {
				t.Fatalf("lang=%s: expected %q in compose editor document", lang, want)
			}
		}
	}
}

func TestVersionDisplayedInUIAndCSVPreview(t *testing.T) {
	cfg := config.Default()
	cfg.Language = "de"
	app := NewApp(Options{
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(config.Config) error { return nil },
		Store:        triage.NewStoreAt(t.TempDir()),
		Version:      "0.7.13",
	})
	tt := ui.NewTester(func() {
		app.winW = 1280
		app.winH = 820
		app.renderToolbar()
	}, 1280, 120)
	tt.Frame()
	// The version moved out of the top bar into the ☰ menu and the help dialog.
	if !tt.HasText("MailCove") || tt.HasText("v0.7.13") || app.versionTag() != "v0.7.13" {
		t.Fatalf("expected MailCove without version in toolbar (tag %q), texts=%v", app.versionTag(), tt.Texts())
	}

	app.applyComposeSuggestion("to", mailengine.RecipientSuggestion{DisplayName: "Bob", Email: "bob@example.com"})
	app.composeTo = `"Doe, Jane" <jane@example.com>, bo`
	app.applyComposeSuggestion("to", mailengine.RecipientSuggestion{DisplayName: "Bob", Email: "bob@example.com"})
	if !strings.HasPrefix(app.composeTo, `"Doe, Jane" <jane@example.com>, Bob <bob@example.com>`) {
		t.Fatalf("quoted display name comma corrupted by applyComposeSuggestion: %q", app.composeTo)
	}

	md, cut, ok := formatDelimitedTableMarkdown("Name;Betrag\nAlice;12,50\nBob;9,00\n", ".csv", 200)
	if !ok || cut || !strings.Contains(md, "| Name | Betrag |") || !strings.Contains(md, "| Alice | 12,50 |") {
		t.Fatalf("unexpected CSV markdown preview: ok=%v cut=%v md=%q", ok, cut, md)
	}

	// Focus unread badge must reflect Focus (last 14 days), not older folder unread counts.
	app.navID = "focus"
	app.folders = []backend.Folder{
		{ID: "f1", AccountID: "acc1", Name: "INBOX", Path: "INBOX", Type: "inbox", UnreadCount: 60},
		{ID: "f2", AccountID: "acc1", Name: "Partner", Path: "INBOX/Partner", UnreadCount: 4},
	}
	app.messages = []backend.MessageHeader{
		{ID: "m1", Subject: "Starred only", Unread: false, Flagged: true},
	}
	app.totalMessages = 1
	app.focusUnread = 0
	app.focusTotal = 1
	if got := app.unreadCount(); got != 0 {
		t.Fatalf("Focus unreadCount with 0 recent unread + 1 read starred must be 0 (not 64), got %d", got)
	}
	if got := app.focusCount(); got != 1 {
		t.Fatalf("Focus badge focusCount with 1 starred mail must be 1, got %d", got)
	}
}

func TestComposeAIAssistReplaceUndoAndRender(t *testing.T) {
	// 1. replaceComposeUserText preserves signature and quoted reply.
	orig := "Erster Entwurf.\n\n-- \nAlex Muster\n\nAm 23.11. schrieb Alice:\n> Frage?"
	got := replaceComposeUserText(orig, "Hallo Alice,\n\n15 Uhr passt mir gut!\n\nViele Grüße\nFrank")
	if !strings.HasPrefix(got, "Hallo Alice,\n\n15 Uhr passt mir gut!") {
		t.Fatalf("expected replaced top text, got %q", got)
	}
	if !strings.Contains(got, "-- \nAlex Muster") || !strings.Contains(got, "> Frage?") {
		t.Fatalf("signature or reply quote lost during replaceComposeUserText: %q", got)
	}

	// 2. Render Compose window with AI Assist panel open, apply preview, and undo.
	app := NewApp(Options{ConfigLoader: func() (config.Config, error) {
		c := config.Default()
		c.Language = "de"
		return c, nil
	}})
	app.agentBackend = "llamacpp"
	app.agentModel = "mtplx-inkling-2-mini-optimized-speed"
	app.OpenComposeReply(&backend.MessageDetail{
		MessageHeader: backend.MessageHeader{
			ID:      "m-reply-1",
			Subject: "Projekt-Termin",
			From:    "Alice <alice@example.com>",
			Date:    "2026-11-23T10:00:00Z",
		},
		BodyText: "Können wir um 15 Uhr sprechen?",
	}, "Alter Text")
	app.composeAIOpen = true
	app.composeAIResult = "Hallo Alice,\n\n15 Uhr passt wunderbar."
	app.composeAIReview = []string{"Terminzeit bestätigt."}

	tt := ui.NewTester(app.RenderComposeWindow, 760, 680)
	tt.Frame()
	if !tt.HasText("KI-Hilfe") || !tt.HasText("Antwort entwerfen") || !tt.HasText("DE ⇄ EN") || !tt.HasText("Übernehmen") {
		t.Fatalf("expected Compose AI Assist controls in detached reply window, texts=%v", tt.Texts())
	}

	app.applyComposeAIResult(true)
	if !strings.HasPrefix(app.composeBody, "Hallo Alice,\n\n15 Uhr passt wunderbar.") || !strings.Contains(app.composeBody, "> Können wir um 15 Uhr sprechen?") {
		t.Fatalf("applyComposeAIResult did not replace user text cleanly: %q", app.composeBody)
	}
	if !app.composeAIUndoReady {
		t.Fatalf("expected composeAIUndoReady after apply")
	}
	app.undoComposeAIApply()
	if !strings.HasPrefix(app.composeBody, "Alter Text") || !strings.Contains(app.composeBody, "> Können wir um 15 Uhr sprechen?") {
		t.Fatalf("undoComposeAIApply did not restore previous draft: %q", app.composeBody)
	}
}

func TestComposeEditorCaretUsesAccent(t *testing.T) {
	doc := composeEditorDocumentHTML("<p>Hallo</p>", ComposeThemePalette{}, "de")
	if !strings.Contains(doc, "#editor, #editor * { caret-color: var(--accent) !important; }") {
		t.Fatal("the editor caret should use the accent color")
	}
	if !strings.Contains(doc, "__mdvFocusEditor") || !strings.Contains(doc, "createContextualFragment") {
		t.Fatal("editor should expose __mdvFocusEditor and DOM fragment insert fallback")
	}
	if strings.Contains(doc, "%!") {
		t.Fatal("format verbs broken in the editor document")
	}
}

func TestComposeAIPromptGrowsAndReturnBreaksTheLine(t *testing.T) {
	app := NewApp(Options{ConfigLoader: func() (config.Config, error) {
		c := config.Default()
		c.Language = "de"
		return c, nil
	}})
	app.OpenComposeReply(&backend.MessageDetail{
		MessageHeader: backend.MessageHeader{ID: "m-1", Subject: "Termin", From: "Alice <alice@example.com>", Date: "2026-11-23T10:00:00Z"},
		BodyText:      "Passt Freitag?",
	}, "")
	app.composeAIOpen = true

	tt := ui.NewTester(app.RenderComposeWindow, 760, 680)
	tt.Frame()
	before, ok := tt.Find("Antwort entwerfen")
	if !ok {
		t.Fatalf("quick actions missing, texts=%v", tt.Texts())
	}
	gen, ok := tt.Find("Generieren")
	if !ok {
		t.Fatalf("generate button missing, texts=%v", tt.Texts())
	}
	tt.ClickAt(pt(gen.X-40, gen.Y-30)) // the prompt field above it (side-panel composer)
	tt.Type("Freitag passt")
	for _, line := range []string{"ab 14 Uhr", "Agenda vorab schicken", "Raum buchen"} {
		tt.Key(0, ui.KeyEnter)
		tt.Type(line)
	}
	tt.Frame()
	if app.composeAILoading || strings.Count(app.composeAIPrompt, "\n") != 3 {
		t.Fatalf("Return must break the line, not generate: loading=%v prompt=%q", app.composeAILoading, app.composeAIPrompt)
	}
	// The prompt composer is pinned to the panel's bottom and grows upward: the Generate button
	// stays put and the quick actions stay reachable above it.
	after, ok := tt.Find("Antwort entwerfen")
	if !ok || after.Y != before.Y {
		t.Fatalf("quick actions should stay in place while the prompt grows: at %v (found %v), before %v", after.Y, ok, before.Y)
	}
	gen2, ok := tt.Find("Generieren")
	if !ok || gen2.Y != gen.Y {
		t.Fatalf("Generate should stay pinned at the bottom: at %v, before %v", gen2.Y, gen.Y)
	}
}

type suggestStubDirect struct {
	DirectController
}

func (suggestStubDirect) SuggestRecipients(_ context.Context, q string, _ int) []mailengine.RecipientSuggestion {
	if strings.Contains(strings.ToLower(q), "al") {
		return []mailengine.RecipientSuggestion{
			{DisplayName: "Alice Meyer", Email: "alice@acme.de"},
		}
	}
	return nil
}

func drainUIUntil(t *testing.T, tt *ui.Tester, q chan func(), cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		select {
		case fn := <-q:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
		tt.Frame()
	}
	return cond()
}

func newSuggestComposeTester(t *testing.T) (*App, *ui.Tester, chan func()) {
	t.Helper()
	cfg := config.Default()
	cfg.Language = "de"
	app := NewApp(Options{
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		Direct:       suggestStubDirect{},
	})
	q := make(chan func(), 256)
	app.SetHooks(func(fn func()) { q <- fn }, nil, nil, nil, nil)
	app.OpenComposeNew()

	tt := ui.NewTester(app.RenderComposeWindow, 900, 680)
	tt.Frame()
	toLabel, ok := tt.Find("An:")
	if !ok {
		t.Fatalf("expected To label; texts=%v", tt.Texts())
	}
	tt.ClickAt(pt(toLabel.X+toLabel.W+60, toLabel.Y+toLabel.H/2))
	tt.Frame()
	return app, tt, q
}

func TestComposeRecipientInputKeepsFocusDuringLookupAndNotifyUI(t *testing.T) {
	app, tt, q := newSuggestComposeTester(t)

	for i, ch := range "alice@acme.de" {
		tt.Type(string(ch))
		tt.Frame()
		// Simulate an unrelated background sync rebuild mid-typing.
		if i == 3 {
			app.NotifyUI()
			tt.Frame()
		}
		// Let some lookups complete while typing continues.
		if i%4 == 0 {
			select {
			case fn := <-q:
				fn()
				tt.Frame()
			default:
			}
		}
	}
	if app.composeTo != "alice@acme.de" {
		t.Fatalf("typing email address lost focus during lookup/rebuild: composeTo=%q", app.composeTo)
	}
	if !drainUIUntil(t, tt, q, func() bool { return tt.HasText("Alice Meyer <alice@acme.de>") }) {
		t.Fatalf("expected live autocomplete suggestion chip rendered; texts=%v", tt.Texts())
	}
}

func TestComposeSuggestionEnterAcceptsAndKeepsTyping(t *testing.T) {
	app, tt, q := newSuggestComposeTester(t)
	tt.Type("ali")
	tt.Frame()
	if !drainUIUntil(t, tt, q, func() bool { return len(app.composeSuggestTo) == 1 }) {
		t.Fatalf("expected async suggestion; texts=%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.composeTo != `"Alice Meyer" <alice@acme.de>, ` && app.composeTo != "Alice Meyer <alice@acme.de>, " {
		t.Fatalf("Enter should accept the first suggestion, got %q", app.composeTo)
	}
	// Focus must stay in the To input: further typing appends the next address.
	tt.Type("b")
	tt.Frame()
	if !strings.HasSuffix(app.composeTo, ", b") {
		t.Fatalf("focus/caret not restored after accepting suggestion: %q", app.composeTo)
	}
}

func TestComposeSuggestionClickReturnsFocusToInput(t *testing.T) {
	app, tt, q := newSuggestComposeTester(t)
	tt.Type("ali")
	tt.Frame()
	if !drainUIUntil(t, tt, q, func() bool { return tt.HasText("Alice Meyer <alice@acme.de>") }) {
		t.Fatalf("expected suggestion chip; texts=%v", tt.Texts())
	}
	if err := tt.Click("Alice Meyer <alice@acme.de>"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("x")
	tt.Frame()
	if !strings.Contains(app.composeTo, "alice@acme.de") || !strings.HasSuffix(app.composeTo, ", x") {
		t.Fatalf("clicking a suggestion should keep typing in the To field: %q", app.composeTo)
	}
}

func TestPlainTextToPasteHTML(t *testing.T) {
	got := plainTextToPasteHTML("Hallo <b>Welt</b>\r\nZeile 2\n\n")
	want := "Hallo &lt;b&gt;Welt&lt;/b&gt;<br>Zeile 2"
	if got != want {
		t.Fatalf("plainTextToPasteHTML = %q, want %q", got, want)
	}
}

func TestComposeEditorHasPastePlainControls(t *testing.T) {
	doc := composeEditorDocumentHTML("<p>x</p>", ComposeThemePalette{}, "de")
	for _, want := range []string{`id="btn-paste-plain"`, "mdv:paste-plain", "Als reinen Text einfügen", "el.style.fontSize = ''"} {
		if !strings.Contains(doc, want) {
			t.Fatalf("compose editor document missing %q", want)
		}
	}
	if strings.Contains(doc, "%!") {
		t.Fatalf("compose editor template has mismatched format args")
	}
}

func TestComposeAutoSaveStatusUpdatesWithoutRebuild(t *testing.T) {
	app, tt, q := newSuggestComposeTester(t)
	app.cfg.Mailbox.ReadOnly = false
	app.readOnly = false
	app.NotifyUI()
	tt.Frame()
	rev := app.revSignal().Peek()

	app.postUI(func() { app.setComposeAutoSaveStatus(true, time.Time{}) })
	if !drainUIUntil(t, tt, q, func() bool { return tt.HasText("Speichere Entwurf…") }) {
		t.Fatalf("busy auto-save status not shown; texts=%v", tt.Texts())
	}
	at := time.Date(2026, 12, 8, 14, 5, 0, 0, time.Local)
	app.postUI(func() { app.setComposeAutoSaveStatus(false, at) })
	if !drainUIUntil(t, tt, q, func() bool { return tt.HasText("Entwurf auto-gespeichert (14:05)") }) {
		t.Fatalf("auto-saved status not shown; texts=%v", tt.Texts())
	}
	if got := app.revSignal().Peek(); got != rev {
		t.Fatalf("auto-save status must not trigger a full rebuild (rev %d -> %d)", rev, got)
	}
	// Typing continues in the focused To field across these updates.
	tt.Type("q")
	tt.Frame()
	if app.composeTo != "q" {
		t.Fatalf("focus lost during auto-save status updates: composeTo=%q", app.composeTo)
	}
}
