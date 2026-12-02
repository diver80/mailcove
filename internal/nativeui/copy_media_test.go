package nativeui

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
)

func makeTestPNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeTestJPEGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 80, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestEncodeImageBytesAsPNG(t *testing.T) {
	pngIn := makeTestPNGBytes(t, 8, 6)
	out, err := encodeImageBytesAsPNG(pngIn)
	if err != nil {
		t.Fatalf("PNG passthrough failed: %v", err)
	}
	if !bytes.Equal(out, pngIn) {
		t.Fatalf("expected PNG passthrough to preserve bytes")
	}

	jpgIn := makeTestJPEGBytes(t, 12, 10)
	converted, err := encodeImageBytesAsPNG(jpgIn)
	if err != nil {
		t.Fatalf("JPEG->PNG failed: %v", err)
	}
	if !bytes.HasPrefix(converted, pngSignature) {
		t.Fatalf("expected PNG signature after JPEG conversion")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(converted))
	if err != nil || cfg.Width != 12 || cfg.Height != 10 {
		t.Fatalf("unexpected PNG dimensions after conversion: %dx%d err=%v", cfg.Width, cfg.Height, err)
	}

	if _, err := encodeImageBytesAsPNG([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)); err == nil {
		t.Fatalf("expected SVG to be rejected")
	}
	if _, err := encodeImageBytesAsPNG([]byte("not an image")); err == nil {
		t.Fatalf("expected invalid image bytes to fail")
	}
}

func TestBuildCopyEmailHTML(t *testing.T) {
	pngBytes := makeTestPNGBytes(t, 4, 4)
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	msg := &backend.MessageDetail{
		ID:      "m1",
		Subject: "Wiki Report",
		From:    "Alice <alice@example.com>",
		To:      []string{"bob@example.com"},
		Date:    "2026-12-02T09:00:00Z",
		BodyHtml: `<html><head><script>evil()</script><style>body{color:red}</style></head><body>` +
			`<p>Hello <b>Wiki</b></p>` +
			`<img src="cid:chart1@example.com" alt="Chart">` +
			`<img src="cid:badsvg@example.com" alt="BadSVG">` +
			`<img src="https://cdn.example.com/banner.png" alt="Banner">` +
			`<a href="javascript:alert(1)" onclick="hack()">bad</a>` +
			`<a href="https://example.com/docs">Docs</a>` +
			`</body></html>`,
		BodyText: "Hello Wiki",
	}
	inlineImgs := map[string]mailengine.InlineImage{
		"chart1@example.com": {ContentType: "image/png", Data: pngBytes},
		"badsvg@example.com": {ContentType: "image/svg+xml", Data: svgBytes},
	}

	// Remote images blocked: cid PNG embedded, SVG blocked, remote https stripped, scripts stripped.
	htmlBlocked, plain := BuildCopyEmailHTML(msg, inlineImgs, false)
	wantDataPrefix := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	if !strings.Contains(htmlBlocked, wantDataPrefix) {
		t.Fatalf("expected embedded cid PNG data URI in HTML, got: %s", htmlBlocked)
	}
	if strings.Contains(htmlBlocked, "cdn.example.com/banner.png") {
		t.Fatalf("remote image URL must not be kept when allowRemote=false")
	}
	if strings.Contains(htmlBlocked, "<script") || strings.Contains(htmlBlocked, "evil()") || strings.Contains(htmlBlocked, "javascript:") || strings.Contains(htmlBlocked, "onclick") {
		t.Fatalf("dangerous HTML/scripts leaked into clipboard HTML: %s", htmlBlocked)
	}
	if strings.Contains(htmlBlocked, "image/svg") {
		t.Fatalf("SVG cid image must not be embedded: %s", htmlBlocked)
	}
	if !strings.Contains(htmlBlocked, `href="https://example.com/docs"`) {
		t.Fatalf("expected safe https link to be preserved: %s", htmlBlocked)
	}
	if !strings.Contains(plain, "Wiki Report") || !strings.Contains(plain, "Hello Wiki") {
		t.Fatalf("unexpected plain fallback: %q", plain)
	}

	// Remote images allowed: remote https image URL preserved alongside cid PNG.
	htmlAllowed, _ := BuildCopyEmailHTML(msg, inlineImgs, true)
	if !strings.Contains(htmlAllowed, "https://cdn.example.com/banner.png") {
		t.Fatalf("expected remote image URL when allowRemote=true, got: %s", htmlAllowed)
	}
}

func TestCopyImageBytesAndCopyMessageWithImages(t *testing.T) {
	origWriteImg := clipboardWriteImageFn
	origWriteData := clipboardWriteDataFn
	t.Cleanup(func() {
		clipboardWriteImageFn = origWriteImg
		clipboardWriteDataFn = origWriteData
	})

	var mu sync.Mutex
	var gotPNG []byte
	var gotData transfer.Data
	imgDone := make(chan struct{}, 1)
	dataDone := make(chan struct{}, 1)

	clipboardWriteImageFn = func(pngBytes []byte) error {
		mu.Lock()
		gotPNG = append([]byte(nil), pngBytes...)
		mu.Unlock()
		select {
		case imgDone <- struct{}{}:
		default:
		}
		return nil
	}
	clipboardWriteDataFn = func(d transfer.Data) error {
		mu.Lock()
		gotData = d
		mu.Unlock()
		select {
		case dataDone <- struct{}{}:
		default:
		}
		return nil
	}

	cfg := config.Default()
	app := NewApp(Options{ConfigLoader: func() (config.Config, error) { return cfg, nil }})
	var uiMu sync.Mutex
	app.SetHooks(func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		if fn != nil {
			fn()
		}
	}, nil, nil, nil, nil)

	// 1. Copy JPEG image bytes -> converted to PNG and written to clipboard.
	app.CopyImageBytes(makeTestJPEGBytes(t, 10, 8))
	select {
	case <-imgDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for CopyImageBytes")
	}
	mu.Lock()
	if !bytes.HasPrefix(gotPNG, pngSignature) {
		t.Fatalf("expected PNG bytes written to clipboard, got len=%d", len(gotPNG))
	}
	mu.Unlock()

	// 2. Copy full message -> writes both transfer.HTML and transfer.Text.
	pngBytes := makeTestPNGBytes(t, 4, 4)
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	msg := &backend.MessageDetail{
		ID:       "m-copy-1",
		Subject:  "Screenshot Mail",
		From:     "sender@example.com",
		BodyHtml: `<p>See screenshot:</p><img src="` + dataURI + `" alt="Shot">`,
		BodyText: "See screenshot:",
	}
	app.CopyMessageWithImages(context.Background(), msg)
	select {
	case <-dataDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for CopyMessageWithImages")
	}
	mu.Lock()
	htmlBytes, htmlErr := gotData.Read(transfer.HTML)
	textBytes, textErr := gotData.Read(transfer.Text)
	mu.Unlock()
	if htmlErr != nil || !strings.Contains(string(htmlBytes), dataURI) {
		t.Fatalf("expected HTML clipboard item with embedded data URI, err=%v html=%q", htmlErr, string(htmlBytes))
	}
	if textErr != nil || !strings.Contains(string(textBytes), "Screenshot Mail") {
		t.Fatalf("expected Text clipboard item fallback, err=%v text=%q", textErr, string(textBytes))
	}
}

func TestRenderMailBodyInteractiveImageBlock(t *testing.T) {
	pngBytes := makeTestPNGBytes(t, 16, 12)
	dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)

	cfg := config.Default()
	app := NewApp(Options{ConfigLoader: func() (config.Config, error) { return cfg, nil }})
	var uiMu sync.Mutex
	app.SetHooks(func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		if fn != nil {
			fn()
		}
	}, nil, nil, nil, nil)

	msg := &backend.MessageDetail{
		ID:       "m-img-render",
		Subject:  "Inline Image",
		From:     "a@example.com",
		BodyHtml: `<p>Intro</p><p><img src="` + dataURI + `" alt="Diagram"></p>`,
		BodyText: "Intro",
	}
	app.resetReaderImages(msg.ID)
	// Preload into cache synchronously so the headless frame renders the loaded ui.Image block.
	if _, err := app.loadMailImage(dataURI); err != nil {
		t.Fatalf("loadMailImage(dataURI): %v", err)
	}
	src, raw, failed := app.readerImageCached(dataURI)
	if src == nil || len(raw) == 0 || failed {
		t.Fatalf("expected cached image & raw bytes, got src=%v raw=%d failed=%v", src != nil, len(raw), failed)
	}

	tester := ui.NewTester(func(c *ui.Context) {
		uiMu.Lock()
		defer uiMu.Unlock()
		app.renderMailBody(c, msg)
	}, 800, 600)
	tester.Frame()
}

func TestAuxCloseRepaintDelaysAndCloseComposeResetsEditorGen(t *testing.T) {
	if d := auxCloseRepaintDelays(false); len(d) != 1 || d[0] <= 0 {
		t.Fatalf("unexpected non-fullscreen delays: %v", d)
	}
	if d := auxCloseRepaintDelays(true); len(d) != 2 || d[1] <= d[0] {
		t.Fatalf("unexpected fullscreen delays: %v", d)
	}

	cfg := config.Default()
	app := NewApp(Options{ConfigLoader: func() (config.Config, error) { return cfg, nil }})
	app.composeOpen = true
	app.composeEditorLoadedGen = 7
	app.closeCompose()
	if app.composeOpen {
		t.Fatal("expected composeOpen to be false after closeCompose")
	}
	if app.composeEditorLoadedGen != 0 {
		t.Fatalf("expected composeEditorLoadedGen=0 after closeCompose, got %d", app.composeEditorLoadedGen)
	}
}

func TestSettingsModelProbeWithUnsavedKeyAndEndpoint(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"custom-model-1"},{"id":"custom-model-2"}]}`))
	}))
	defer srv.Close()

	cfg := config.Default()
	app := NewApp(Options{
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
	})
	done := make(chan struct{}, 1)
	var uiMu sync.Mutex
	app.SetHooks(func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		if fn != nil {
			fn()
		}
		if !app.settings.agentModelsLoading {
			select {
			case done <- struct{}{}:
			default:
			}
		}
	}, nil, nil, nil, nil)

	app.OpenSettings()
	// Simulate user typing a brand-new (unsaved) API key and custom endpoint for openaicompat.
	for i := range app.settings.keys {
		if app.settings.keys[i].backend == "openaicompat" {
			app.settings.keys[i].input = "sk-unsaved-test-key"
		}
	}
	wantKey := "openaicompat|" + srv.URL + "/v1"
	app.settings.agentModelsKey = wantKey
	app.loadSettingsModels("openaicompat", srv.URL+"/v1", &app.settings.agentModels, &app.settings.agentModelsKey, &app.settings.agentModelsLoading, &app.settings.agentModelsSeq, &app.settings.agentModelsErr, wantKey, true)

	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for loadSettingsModels")
	}

	uiMu.Lock()
	defer uiMu.Unlock()
	if app.settings.agentModelsErr != "" {
		t.Fatalf("unexpected model load error: %s", app.settings.agentModelsErr)
	}
	if len(app.settings.agentModels) != 2 || app.settings.agentModels[0] != "custom-model-1" {
		t.Fatalf("unexpected models loaded: %v", app.settings.agentModels)
	}
	if gotAuth != "Bearer sk-unsaved-test-key" {
		t.Fatalf("expected typed unsaved API key in Authorization header, got %q", gotAuth)
	}
}

func TestRenderCopilotPaneShowsCheckedContextBannerAndChip(t *testing.T) {
	cfg := config.Default()
	app := NewApp(Options{ConfigLoader: func() (config.Config, error) { return cfg, nil }})
	app.messages = []backend.MessageHeader{
		{ID: "m1", Subject: "First", From: "a@example.com"},
		{ID: "m2", Subject: "Second", From: "b@example.com"},
	}
	app.checkedIDs = map[string]bool{"m1": true, "m2": true}
	app.showCopilot = true

	if got := app.CheckedMessageIDs(); len(got) != 2 || got[0] != "m1" || got[1] != "m2" {
		t.Fatalf("CheckedMessageIDs() = %v, want [m1 m2]", got)
	}

	tester := ui.NewTester(func(c *ui.Context) {
		app.renderCopilotPane(c)
	}, 420, 720)
	tester.Frame()
}
