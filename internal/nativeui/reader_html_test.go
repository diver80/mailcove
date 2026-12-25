package nativeui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

type fakeReaderHTMLHost struct {
	mu        sync.Mutex
	available bool
	loadErr   error
	docs      []string
	clears    int
	destroyed bool
}

func (f *fakeReaderHTMLHost) Available() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.available
}

func (f *fakeReaderHTMLHost) Widget() ui.NativeWebView { return nil }

func (f *fakeReaderHTMLHost) LoadHTML(htmlDoc string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.available {
		return errors.New("webview unavailable")
	}
	if f.loadErr != nil {
		return f.loadErr
	}
	f.docs = append(f.docs, htmlDoc)
	return nil
}

func (f *fakeReaderHTMLHost) Clear() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clears++
}

func (f *fakeReaderHTMLHost) Destroy() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.destroyed = true
}

func (f *fakeReaderHTMLHost) lastDoc() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.docs) == 0 {
		return ""
	}
	return f.docs[len(f.docs)-1]
}

func (f *fakeReaderHTMLHost) docCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.docs)
}

func (f *fakeReaderHTMLHost) clearCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.clears
}

type fakeInlineDirectController struct {
	DirectController
	mu    sync.Mutex
	imgs  map[string]map[string]mailengine.InlineImage
	gate  chan struct{}
	calls int
}

func (f *fakeInlineDirectController) ReadAllInlineImages(ctx context.Context, msgID string) (map[string]mailengine.InlineImage, error) {
	f.mu.Lock()
	f.calls++
	gate := f.gate
	res := f.imgs[msgID]
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return res, nil
}

func TestBuildReaderHTMLSecurityAndCSP(t *testing.T) {
	pngBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	inlineImgs := map[string]mailengine.InlineImage{
		"logo@ticket": {ContentType: "image/png; name=\"logo.png\"", Data: pngBytes},
		"evil@svg":    {ContentType: "image/svg+xml", Data: []byte(`<svg onload="alert(1)"/>`)},
		"evil@html":   {ContentType: "text/html", Data: []byte(`<script>alert(1)</script>`)},
	}
	rawHTML := `<!doctype html><html><head><style>body{background:url(https://track.example/css.png)}</style></head><body>
		<table border="1" cellpadding="6"><tr><td style="background-color:#f5f5f5;position:fixed;z-index:9999;background-image:url(https://track.example/bg.png)">Invoice #42</td></tr></table>
		<script>alert('xss')</script>
		<iframe src="https://evil.example/frame"></iframe>
		<form action="https://evil.example/steal"><input name="pw"><button>Go</button></form>
		<svg onload="alert(2)"><circle r="5"/></svg>
		<p onclick="alert(3)" style="color:#222">Safe paragraph</p>
		<a href="https://tickets.example/order/42" target="_blank">Open Ticket</a>
		<a href="javascript:alert(4)">Bad JS Link</a>
		<img src="cid:logo@ticket" alt="Logo">
		<img src="cid:evil@svg" alt="Bad SVG">
		<img src="cid:evil@html" alt="Bad HTML">
		<img src="https://cdn.example/banner.png" alt="Banner">
		<img src="http://127.0.0.1:8080/probe.png" alt="Loopback">
		<img src="http://192.168.1.1/router.png" alt="LAN">
		<img src="http://169.254.169.254/latest/meta-data" alt="Metadata">
		<img src="http://localhost/local.png" alt="Localhost">
	</body></html>`

	// 1. Default: remote images blocked.
	docBlocked := BuildReaderHTML(rawHTML, inlineImgs, false)
	for _, want := range []string{
		"default-src 'none'",
		"img-src data:;",
		"script-src 'none'",
		"frame-src 'none'",
		"object-src 'none'",
		"connect-src 'none'",
		"form-action 'none'",
		"base-uri 'none'",
		`name="referrer" content="no-referrer"`,
		"Invoice #42",
		"Safe paragraph",
		`href="https://tickets.example/order/42"`,
		`src="data:image/png;base64,`,
	} {
		if !strings.Contains(docBlocked, want) {
			t.Errorf("BuildReaderHTML(blocked) missing %q\ndoc:\n%s", want, docBlocked)
		}
	}
	for _, forbidden := range []string{
		"<script", "alert(", "<iframe", "<form", "<input", "<svg",
		"onclick=", "javascript:", "target=",
		"track.example", "position: fixed", "z-index", "background-image",
		"cdn.example/banner.png", "127.0.0.1", "192.168.1.1", "169.254.169.254", "localhost",
		"data:image/svg", "data:text/html",
	} {
		if strings.Contains(strings.ToLower(docBlocked), strings.ToLower(forbidden)) {
			t.Errorf("BuildReaderHTML(blocked) leaked %q\ndoc:\n%s", forbidden, docBlocked)
		}
	}

	// 2. Remote images allowed: public https image permitted, localhost/private IP still blocked.
	docAllowed := BuildReaderHTML(rawHTML, inlineImgs, true)
	if !strings.Contains(docAllowed, "img-src data: https: http:;") {
		t.Errorf("BuildReaderHTML(allowed) expected http/https in CSP img-src:\n%s", docAllowed)
	}
	if !strings.Contains(docAllowed, "script-src 'none'") {
		t.Errorf("BuildReaderHTML(allowed) must still forbid scripts:\n%s", docAllowed)
	}
	if !strings.Contains(docAllowed, `src="https://cdn.example/banner.png"`) {
		t.Errorf("BuildReaderHTML(allowed) should allow safe public remote image:\n%s", docAllowed)
	}
	for _, privateURL := range []string{"127.0.0.1", "192.168.1.1", "169.254.169.254", "localhost"} {
		if strings.Contains(docAllowed, privateURL) {
			t.Errorf("BuildReaderHTML(allowed) must still block private/local image %q:\n%s", privateURL, docAllowed)
		}
	}
}

func TestHandleReaderHTMLLinkRoutesSafely(t *testing.T) {
	app, loop, _ := keymapApp(t)

	var openedMu sync.Mutex
	var opened []string
	openedCh := make(chan string, 4)
	origOpen := openExternalURLFn
	openExternalURLFn = func(u string) error {
		openedMu.Lock()
		opened = append(opened, u)
		openedMu.Unlock()
		openedCh <- u
		return nil
	}
	t.Cleanup(func() { openExternalURLFn = origOpen })

	// Unsafe schemes must be rejected and never trigger openExternalURLFn or compose.
	for _, bad := range []string{
		"",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"data:text/html,<script>alert(1)</script>",
		"vbscript:msgbox(1)",
		"https://evil.example/a\nb",
		"blob:https://example.com/123",
	} {
		if app.HandleReaderHTMLLink(bad) {
			t.Errorf("HandleReaderHTMLLink(%q) should return false", bad)
		}
	}
	loop.drain()
	if app.composeOpen {
		t.Fatal("unsafe link must not open compose")
	}

	// Safe HTTPS link routes through openExternalURLFn.
	if !app.HandleReaderHTMLLink("https://tickets.example/booking/123") {
		t.Fatal("expected https link to be handled")
	}
	select {
	case got := <-openedCh:
		if got != "https://tickets.example/booking/123" {
			t.Fatalf("opened url = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for openExternalURLFn")
	}

	// mailto: routes through OpenComposeFromMailto.
	if !app.HandleReaderHTMLLink("mailto:support@example.org?subject=Ticket") {
		t.Fatal("expected mailto link to be handled")
	}
	loop.drain()
	if !app.composeOpen || app.composeTo != "support@example.org" || app.composeSubject != "Ticket" {
		t.Fatalf("mailto compose unexpected: open=%v to=%q subj=%q", app.composeOpen, app.composeTo, app.composeSubject)
	}
}

func TestDesktopReaderHTMLToggleAndRemoteImages(t *testing.T) {
	app, loop, _ := keymapApp(t)
	host := &fakeReaderHTMLHost{available: true}
	app.SetReaderHTMLHost(host)

	msg := &backend.MessageDetail{
		MessageHeader: app.messages[0],
		BodyText:      "Plain fallback text",
		BodyHtml:      `<div><h1>Rechnung 2026</h1><img src="https://cdn.example/logo.png"><p>Betrag: 49,00 EUR</p></div>`,
	}
	app.selectedID = msg.ID
	app.selectedMsg = msg

	tt := ui.NewTester(app.RenderMain, 1380, 1000)
	tt.Frame()

	// Default mode must remain Markdown (mode == 0).
	if app.readerMode() != 0 || app.readerHTML {
		t.Fatalf("expected default Markdown mode 0, got mode=%d html=%v", app.readerMode(), app.readerHTML)
	}

	// Switch to HTML (Original) via toolbar ⋯ menu.
	for _, step := range []string{"Weitere Aktionen", "HTML (Original)"} {
		if err := tt.Click(step); err != nil {
			t.Fatalf("click %q: %v (texts=%v)", step, err, tt.Texts())
		}
		tt.Frame()
	}
	if app.readerMode() != 3 || !app.readerHTML {
		t.Fatalf("expected HTML mode 3, got mode=%d html=%v", app.readerMode(), app.readerHTML)
	}
	if host.docCount() == 0 {
		t.Fatal("expected HTML host to receive sanitized document")
	}
	if strings.Contains(host.lastDoc(), "https://cdn.example/logo.png") {
		t.Fatal("remote images must stay blocked by default in HTML view")
	}
	if !strings.Contains(host.lastDoc(), "img-src data:;") {
		t.Fatal("CSP must block remote images by default")
	}

	// Allow remote images while in HTML view -> reloads HTML document with remote image enabled.
	beforeCount := host.docCount()
	if err := tt.Click("Bilder anzeigen"); err != nil {
		t.Fatalf("click Bilder anzeigen: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if host.docCount() <= beforeCount {
		t.Fatalf("expected HTML host reload after allowing remote images; count=%d", host.docCount())
	}
	if !strings.Contains(host.lastDoc(), `src="https://cdn.example/logo.png"`) {
		t.Fatalf("expected remote image to appear after allowing; doc:\n%s", host.lastDoc())
	}

	// Hide remote images again -> reloads HTML document without remote image.
	beforeCount = host.docCount()
	if err := tt.Click("Ausblenden"); err != nil {
		t.Fatalf("click Ausblenden: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if host.docCount() <= beforeCount {
		t.Fatalf("expected HTML host reload after hiding remote images; count=%d", host.docCount())
	}
	if strings.Contains(host.lastDoc(), "https://cdn.example/logo.png") {
		t.Fatal("remote image must be removed again after hiding")
	}

	// Clicking the HTML (Original) view chip returns to Formatted Markdown and clears the host.
	clearsBefore := host.clearCount()
	if err := tt.Click("HTML (Original)"); err != nil {
		t.Fatalf("click view chip HTML (Original): %v", err)
	}
	tt.Frame()
	if app.readerMode() != 0 || app.readerHTML {
		t.Fatalf("expected Formatted mode restored, mode=%d html=%v", app.readerMode(), app.readerHTML)
	}
	if host.clearCount() <= clearsBefore {
		t.Fatal("expected HTML host Clear() when leaving HTML view")
	}

	// Toggle via Command Palette too.
	app.dispatchCommandPalette(context.Background(), "mail:toggle-html-view")
	if !app.readerHTML || app.readerMode() != 3 {
		t.Fatal("command palette mail:toggle-html-view should enable HTML mode")
	}

	// Switching to another message resets HTML view back to Markdown default.
	app.SelectMessage(context.Background(), "m2")
	loop.drain()
	if app.readerHTML || app.readerMode() != 0 {
		t.Fatalf("SelectMessage must reset HTML view to Markdown default, html=%v mode=%d", app.readerHTML, app.readerMode())
	}
}

func TestReaderHTMLAsyncCIDAndStaleGuard(t *testing.T) {
	app, loop, _ := keymapApp(t)
	host := &fakeReaderHTMLHost{available: true}
	app.SetReaderHTMLHost(host)

	gate := make(chan struct{})
	dc := &fakeInlineDirectController{
		gate: gate,
		imgs: map[string]map[string]mailengine.InlineImage{
			"m1": {
				"qr@db": {ContentType: "image/png", Data: []byte{0x89, 'P', 'N', 'G'}},
			},
		},
	}
	app.opts.Direct = dc

	msg1 := &backend.MessageDetail{
		MessageHeader: app.messages[0],
		BodyHtml:      `<p>Ticket</p><img src="cid:qr@db">`,
	}
	app.selectedID = msg1.ID
	app.selectedMsg = msg1

	// Enter HTML mode: triggers async ReadAllInlineImages.
	app.setReaderMode(context.Background(), msg1, 3)
	if !app.readerHTMLBusy {
		t.Fatal("expected readerHTMLBusy=true while cid: inline images are loading")
	}

	// Switch away BEFORE inline images finish: stale callback must be ignored!
	app.resetReaderHTML()
	close(gate)
	time.Sleep(30 * time.Millisecond)
	loop.drain()
	if host.docCount() != 0 {
		t.Fatalf("stale async cid load must not load into host after reset; count=%d", host.docCount())
	}

	// Now load without blocking gate and verify cid: image gets embedded.
	dc.mu.Lock()
	dc.gate = nil
	dc.mu.Unlock()
	app.setReaderMode(context.Background(), msg1, 3)
	if !loop.waitUntil(t, 2*time.Second, func() bool { return host.docCount() == 1 && !app.readerHTMLBusy }) {
		t.Fatalf("timed out waiting for async cid load; count=%d busy=%v", host.docCount(), app.readerHTMLBusy)
	}
	if !strings.Contains(host.lastDoc(), "data:image/png;base64,") {
		t.Fatalf("expected cid image embedded as data URI; doc:\n%s", host.lastDoc())
	}
}

func TestReaderHTMLUnavailableAndEncryptedGuards(t *testing.T) {
	app, _, _ := keymapApp(t)
	unavail := &fakeReaderHTMLHost{available: false}
	app.SetReaderHTMLHost(unavail)

	msg := &backend.MessageDetail{
		MessageHeader: app.messages[0],
		BodyHtml:      `<p>Hello HTML</p>`,
	}
	app.selectedID = msg.ID
	app.selectedMsg = msg

	// Unavailable host hides HTML option from menu and refuses mode 3.
	tt := ui.NewTester(app.RenderMain, 1380, 900)
	tt.Frame()
	if err := tt.Click("Weitere Aktionen"); err != nil {
		t.Fatalf("open more menu: %v", err)
	}
	tt.Frame()
	if tt.HasText("HTML (Original)") {
		t.Fatalf("menu must not offer HTML (Original) when WebView is unavailable; texts=%v", tt.Texts())
	}
	app.setReaderMode(context.Background(), msg, 3)
	if app.readerHTML || app.readerMode() != 0 {
		t.Fatalf("mode 3 must fall back to 0 when unavailable, html=%v mode=%d", app.readerHTML, app.readerMode())
	}

	// Encrypted unreadable message cannot enter HTML mode even when host is available.
	avail := &fakeReaderHTMLHost{available: true}
	app.SetReaderHTMLHost(avail)
	encMsg := &backend.MessageDetail{
		MessageHeader: app.messages[0],
		BodyHtml:      `<p>should not show</p>`,
		Security:      backend.MessageSecurity{Encrypted: true, Decryption: "fail"},
	}
	app.selectedMsg = encMsg
	app.setReaderMode(context.Background(), encMsg, 3)
	if app.readerHTML || app.readerMode() != 0 {
		t.Fatalf("encrypted unreadable message must not enter HTML mode, html=%v mode=%d", app.readerHTML, app.readerMode())
	}

	// mygoReaderHTMLHost.Available() respects webViewAvailable and nil receiver.
	var nilHost *mygoReaderHTMLHost
	if nilHost.Available() {
		t.Fatal("nil mygoReaderHTMLHost must not report Available")
	}
	origProbe := webViewAvailable
	webViewAvailable = func() bool { return false }
	t.Cleanup(func() { webViewAvailable = origProbe })
	realHost := newMygoReaderHTMLHost(nil, app)
	if realHost.Available() {
		t.Fatal("mygoReaderHTMLHost must report unavailable when webViewAvailable() is false")
	}
}

func TestPhoneMoreSheetOffersReaderHTMLWhenAvailable(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.winW = 390
	host := &fakeReaderHTMLHost{available: true}
	app.SetReaderHTMLHost(host)

	msg := &backend.MessageDetail{
		MessageHeader: app.messages[0],
		BodyText:      "Plain body",
		BodyHtml:      `<table><tr><td>DB Ticket</td></tr></table>`,
	}
	app.selectedID = msg.ID
	app.selectedMsg = msg
	app.phoneRouter().Push(phoneRouteMail)
	app.phone.more = true

	tt := ui.NewTester(app.RenderMain, 390, 844)
	swipeSettle(tt, 300*time.Millisecond)
	if !tt.HasText("Ansicht: HTML (Original)") {
		t.Fatalf("phone more sheet missing HTML view option; texts=%v", tt.Texts())
	}
	if err := tt.Click("Ansicht: HTML (Original)"); err != nil {
		t.Fatalf("click phone HTML view option: %v", err)
	}
	swipeSettle(tt, 300*time.Millisecond)
	if !app.readerHTML || app.readerMode() != 3 || host.docCount() == 0 {
		t.Fatalf("expected phone HTML view active; html=%v mode=%d docs=%d", app.readerHTML, app.readerMode(), host.docCount())
	}
	if !tt.HasText("HTML (Original)") {
		t.Fatalf("expected HTML (Original) back chip on phone; texts=%v", tt.Texts())
	}
	// Clicking the chip returns to Formatted on phone too.
	if err := tt.Click("HTML (Original)"); err != nil {
		t.Fatalf("click phone HTML back chip: %v", err)
	}
	tt.Frame()
	if app.readerHTML || app.readerMode() != 0 {
		t.Fatalf("expected phone Formatted mode restored; html=%v mode=%d", app.readerHTML, app.readerMode())
	}
}
