package nativeui

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

func TestSecReviewAttachmentAllowlistAndDesktopReveal(t *testing.T) {
	riskyNames := []string{
		"invoice.terminal", "invoice.fileloc", "invoice.webloc", "invoice.inetloc",
		"a.url", "a.chm", "a.cpl", "a.msc", "a.library-ms", "a.appref-ms",
		"a.iso", "a.img", "a.vhd", "a.vhdx", "a.desktop", "a.docm", "a.xlsm", "a.pptm",
		"a.scpt", "a.workflow", "a.tool", "a.zip", `C:\Users\x\Downloads\evil.exe.`,
		"a.application", "a.settingcontent-ms", "a.search-ms", "a.xll", "a.msix",
		"a.appx", "a.ps1xml", "a.ws", "a.gadget", "a.html", "a.svg", "noext", "invoice.pdf.",
	}
	for _, n := range riskyNames {
		if !isRiskyAttachmentExt(n) {
			t.Errorf("expected %q to be treated as risky (not on allowlist)", n)
		}
	}

	safeNames := []string{
		"invoice.pdf", "photo.png", "photo.JPG", "pic.jpeg", "anim.gif", "img.webp",
		"pic.bmp", "scan.tif", "scan.tiff", "phone.heic", "modern.avif",
		"notes.txt", "table.csv", "readme.md", "invite.ics", "contact.vcf", "mail.eml",
		"report.docx", "budget.xlsx", "slides.pptx", "doc.odt", "sheet.ods", "deck.odp",
		"letter.rtf", "track.mp3", "voice.m4a", "clip.wav", "audio.ogg",
		"video.mp4", "movie.mov", "clip.webm",
	}
	for _, n := range safeNames {
		if isRiskyAttachmentExt("/tmp/" + n) {
			t.Errorf("expected allowlisted %q to be safe for auto-open", n)
		}
	}

	// Verify desktop DownloadAndOpenAttachment reveals risky attachments instead of launching them,
	// and opens allowlisted safe attachments.
	origOpen, origReveal := openLocalFileFn, revealLocalFileFn
	defer func() {
		openLocalFileFn = origOpen
		revealLocalFileFn = origReveal
	}()
	var mu sync.Mutex
	var opened, revealed []string
	openLocalFileFn = func(p string) error {
		mu.Lock()
		opened = append(opened, filepath.Base(p))
		mu.Unlock()
		return nil
	}
	revealLocalFileFn = func(p string) error {
		mu.Lock()
		revealed = append(revealed, filepath.Base(p))
		mu.Unlock()
		return nil
	}

	app := newAuditApp(t, &fakeSaveDirect{dir: t.TempDir()})
	app.DownloadAndOpenAttachment(context.Background(), "m1", "1", "invoice.terminal")
	app.waitFor(t, "risky reveal", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(revealed) == 1
	})
	app.DownloadAndOpenAttachment(context.Background(), "m1", "2", "invoice.pdf")
	app.waitFor(t, "safe open", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(opened) == 1
	})
	mu.Lock()
	defer mu.Unlock()
	if len(opened) != 1 || opened[0] != "invoice.pdf" {
		t.Fatalf("unexpected opened files: %v", opened)
	}
	if len(revealed) != 1 || revealed[0] != "invoice.terminal" {
		t.Fatalf("unexpected revealed files: %v", revealed)
	}
}

func TestSecReviewHandoffBlocksEncryptedMailAndRedactsThreads(t *testing.T) {
	stateRoot := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateRoot)

	// Decrypted S/MIME/PGP email must still be blocked from OpenConversationIn.
	encMsg := &backend.MessageDetail{
		MessageHeader: backend.MessageHeader{
			ID:      "enc-1",
			Subject: "Confidential Contract",
			From:    "alice@example.org",
		},
		Security: backend.MessageSecurity{
			Encrypted:  true,
			SMIME:      true,
			Decryption: "success",
		},
		BodyText:    "TOP SECRET DECRYPTED BODY",
		Attachments: []backend.Attachment{{Name: "secret-plan.pdf", Size: 2048}},
	}
	app := newAuditApp(t, nil)
	app.OpenConversationIn(context.Background(), encMsg, handoffClaudeCode)
	if len(app.toasts) == 0 || (!strings.Contains(app.toasts[len(app.toasts)-1].msg, "Verschlüsselte") && !strings.Contains(app.toasts[len(app.toasts)-1].msg, "Encrypted")) {
		t.Fatalf("expected warning toast blocking encrypted handoff, got %+v", app.toasts)
	}
	if _, err := os.Stat(filepath.Join(stateRoot, "mailcove", "handoff")); !os.IsNotExist(err) {
		t.Fatal("handoff directory must not be created for encrypted email")
	}

	// Direct conversationMarkdown call on a decrypted encrypted mail must redact body & attachments.
	mdSingle := conversationMarkdown(encMsg, nil, "en")
	if strings.Contains(mdSingle, "TOP SECRET DECRYPTED BODY") || strings.Contains(mdSingle, "secret-plan.pdf") {
		t.Fatalf("decrypted content leaked into conversationMarkdown:\n%s", mdSingle)
	}
	if !strings.Contains(mdSingle, "_[encrypted – content not available]_") {
		t.Fatalf("expected encrypted placeholder in conversationMarkdown:\n%s", mdSingle)
	}

	// Unencrypted open mail in a thread containing a decrypted encrypted message must redact that message.
	openPlain := &backend.MessageDetail{
		MessageHeader: backend.MessageHeader{ID: "m2", Subject: "Re: Confidential"},
		BodyText:      "Public follow-up",
	}
	thread := []triage.MessageInput{
		{From: "alice@example.org", BodyText: "DECRYPTED THREAD SECRET", Attachments: []string{"secret.pdf"}, Encrypted: true},
		{From: "bob@example.org", BodyText: "Public follow-up", Encrypted: false},
	}
	mdThread := conversationMarkdown(openPlain, thread, "en")
	if strings.Contains(mdThread, "DECRYPTED THREAD SECRET") || strings.Contains(mdThread, "secret.pdf") {
		t.Fatalf("encrypted thread message leaked into conversationMarkdown:\n%s", mdThread)
	}
	if !strings.Contains(mdThread, "Public follow-up") || !strings.Contains(mdThread, "_[encrypted – content not available]_") {
		t.Fatalf("unexpected thread markdown:\n%s", mdThread)
	}
}

func TestSecReviewSanitizerComposeTrackingAndCSP(t *testing.T) {
	payloads := []string{
		`<img src=x onerror=alert(1)>`,
		`<a href="javascript:alert(1)">x</a>`,
		`<a href=" javascript:alert(1)">x</a>`,
		`<a href="java&#x09;script:alert(1)">x</a>`,
		`<noscript><p title="</noscript><img src=x onerror=alert(1)>">`,
		`<xmp><img src=x onerror=alert(1)></xmp>`,
		`<plaintext><img src=x onerror=alert(1)>`,
		`<noembed><img src=x onerror=alert(1)></noembed>`,
		`<noframes><img src=x onerror=alert(1)></noframes>`,
		`<math><mtext><table><mglyph><style><img src=x onerror=alert(1)>`,
		`<svg><p><style><img src=x onerror=alert(1)></style>`,
		`<div style="background: image-set('https://tracker.example/p.gif' 1x)">x</div>`,
		`<div style="background: -webkit-image-set('https://tracker.example/p.gif' 1x)">x</div>`,
		`<div style="list-style: image-set('https://tracker.example/p.gif' 1x)">x</div>`,
		`<div style="border-image-source: image-set('https://tracker.example/p.gif' 1x)">x</div>`,
		`<div style="background: u/*x*/rl(https://tracker.example/p.gif)">x</div>`,
		`<img src="https://tracker.example/pixel.gif">`,
		`<details open ontoggle=alert(1)><summary>x</summary></details>`,
		`<table background="https://tracker.example/bg.gif"><tr><td>x</td></tr></table>`,
		`<div style="behavior:url(x)">a</div>`,
		`<img src="data:image/png;base64,iVBORw0KGgo=" onerror=alert(1)>`,
		`<title><img src=x onerror=alert(1)></title><p>t</p>`,
		`<form><math><mtext></form><form><mglyph><style></math><img src onerror=alert(1)>`,
	}
	forbidden := []string{"onerror", "ontoggle", "javascript:", "image-set", "tracker.example", "behavior", "<script", "<svg", "<math", "<xmp", "<plaintext", "<noembed", "<noframes", "<noscript"}
	for _, p := range payloads {
		out := SanitizeEmailHTML(p, nil, true)
		low := strings.ToLower(out)
		for _, bad := range forbidden {
			if strings.Contains(low, bad) {
				t.Errorf("SanitizeEmailHTML(%q) leaked %q in %q", p, bad, out)
			}
		}
	}

	// Forward initial HTML must block remote tracking pixels by default.
	fwd := buildComposeEditorInitialHTML("", "", "hdr", `<p>hi</p><img src="https://tracker.example/pixel.gif?u=victim">`, nil, "")
	if strings.Contains(fwd, "tracker.example") {
		t.Fatalf("buildComposeEditorInitialHTML leaked remote tracker: %s", fwd)
	}

	// OpenComposeForward and OpenComposeFromDraft must respect reader remote-image permission.
	app := NewApp(Options{ConfigLoader: func() (config.Config, error) { return config.Default(), nil }})
	msg := &backend.MessageDetail{
		MessageHeader: backend.MessageHeader{ID: "m-track", From: "news@sender.example", Subject: "Hello"},
		BodyHtml:      `<p>Hi</p><img src="https://tracker.example/pixel.gif">`,
	}
	app.OpenComposeForward(msg)
	if strings.Contains(app.composeBodyHTML, "tracker.example") || strings.Contains(app.composeBodyHTML, "<img") {
		t.Fatalf("OpenComposeForward must block remote images when reader blocked them: %s", app.composeBodyHTML)
	}
	app.OpenComposeFromDraft(msg)
	if strings.Contains(app.composeBodyHTML, "tracker.example") || strings.Contains(app.composeBodyHTML, "<img") {
		t.Fatalf("OpenComposeFromDraft must block remote images when reader blocked them: %s", app.composeBodyHTML)
	}

	// Once the user explicitly allows remote images for the message, forwarding preserves them in the sanitized body.
	app.setReaderRemoteImagesAllowed(msg.ID, true)
	app.OpenComposeForward(msg)
	if !strings.Contains(app.composeBodyHTML, "https://tracker.example/pixel.gif") {
		t.Fatalf("OpenComposeForward should preserve remote images when explicitly allowed: %s", app.composeBodyHTML)
	}

	// Compose editor document must carry a strict nonce-based CSP blocking remote image loads.
	doc1 := composeEditorDocumentHTML("<p>Hello</p>", ComposeThemePalette{}, "en")
	doc2 := composeEditorDocumentHTML("<p>Hello</p>", ComposeThemePalette{}, "en")
	if strings.Contains(doc1, "%!") {
		t.Fatalf("compose editor document contains fmt error: %s", doc1)
	}
	nonceRE := regexp.MustCompile(`script-src 'nonce-([A-Za-z0-9_-]+)'`)
	m1 := nonceRE.FindStringSubmatch(doc1)
	m2 := nonceRE.FindStringSubmatch(doc2)
	if len(m1) != 2 || len(m2) != 2 {
		t.Fatalf("expected CSP script-src nonce in compose editor document")
	}
	if m1[1] == m2[1] {
		t.Fatalf("expected fresh random CSP nonce per render, got identical %q", m1[1])
	}
	if !strings.Contains(doc1, `img-src data: blob:`) || !strings.Contains(doc1, `default-src 'none'`) {
		t.Fatalf("expected strict CSP directives in compose editor document")
	}
	if !strings.Contains(doc1, `<script nonce="`+m1[1]+`">`) {
		t.Fatalf("expected matching <script nonce=...> tag for nonce %q", m1[1])
	}
}

func TestSecReviewWebPreviewSpoofAndNoArbitraryAutoLoad(t *testing.T) {
	cfg := config.Default().App.LinkPreview

	// 1. Display-name + URL-path spoof must NOT match.
	spoof1 := &backend.MessageDetail{
		MessageHeader: backend.MessageHeader{ID: "s1", From: `"Jira atlassian" <noreply@evil.example>`, Subject: "ABC-1 updated"},
		BodyHtml:      `<a href="https://evil.example/atlassian.net/browse/ABC-1">view</a>`,
	}
	if u, rule, ok := MatchPreviewLink(spoof1, ExtractMessageLinks(spoof1), cfg); ok {
		t.Fatalf("display-name + URL-path spoof must not auto-load: rule=%q url=%q", rule, u)
	}

	// 2. Host prefix spoof (evil-atlassian.net) must NOT match even with real sender.
	spoof2 := &backend.MessageDetail{
		MessageHeader: backend.MessageHeader{ID: "s2", From: `Jira <jira@acme.atlassian.net>`, Subject: "ABC-1"},
		BodyHtml:      `<a href="https://evil-atlassian.net/browse/ABC-1">view</a>`,
	}
	if u, rule, ok := MatchPreviewLink(spoof2, ExtractMessageLinks(spoof2), cfg); ok {
		t.Fatalf("host-prefix spoof must not match: rule=%q url=%q", rule, u)
	}

	// 3. Display-name spoof pointing to real atlassian.net must NOT match because sender domain is evil.example.
	spoof3 := &backend.MessageDetail{
		MessageHeader: backend.MessageHeader{ID: "s3", From: `"Jira atlassian" <phish@evil.example>`, Subject: "ABC-1"},
		BodyHtml:      `<a href="https://acme.atlassian.net/browse/ABC-1">view</a>`,
	}
	if u, rule, ok := MatchPreviewLink(spoof3, ExtractMessageLinks(spoof3), cfg); ok {
		t.Fatalf("sender display-name spoof must not match: rule=%q url=%q", rule, u)
	}

	// 4. All-noise/tracker mail must NOT fall back to links[0] in PickPrimaryLink.
	noiseMsg := &backend.MessageDetail{
		MessageHeader: backend.MessageHeader{ID: "n1", From: "news@tracker.example", Subject: "Offer"},
		BodyHtml:      `<a href="https://tracker.example/unsubscribe?id=123">Unsubscribe</a><a href="https://tracker.example/open?u=1">Pixel</a>`,
	}
	if u, _ := PickPrimaryLink(noiseMsg, ExtractMessageLinks(noiseMsg), cfg); u != "" {
		t.Fatalf("PickPrimaryLink must not fall back to noise/tracker link: got %q", u)
	}

	// 5. Navigating to an un-matched mail while preview pane is open must NOT auto-load arbitrary links.
	app := NewApp(Options{})
	app.cfg.App.LinkPreview.Enabled = true
	host := &fakePreviewHost{}
	app.SetWebPreviewHost(host)
	app.preview.open = true
	app.preview.autoOpened = false

	trackerMail := &backend.MessageDetail{
		MessageHeader: backend.MessageHeader{ID: "t1", From: "promo@shop.example", Subject: "Sale"},
		BodyHtml:      `<a href="https://shop.example/track/click?u=victim">Deal</a>`,
	}
	app.syncPreviewForMessage(trackerMail)
	if app.preview.activeURL != "" || len(host.loaded) != 0 {
		t.Fatalf("switching to non-matching mail must not auto-load arbitrary link: activeURL=%q loaded=%v", app.preview.activeURL, host.loaded)
	}
}

func TestSecReviewPrintFallbackUsesPrivateDir(t *testing.T) {
	origOpen := openLocalFileFn
	defer func() { openLocalFileFn = origOpen }()

	var openedPath string
	openLocalFileFn = func(p string) error {
		openedPath = p
		return nil
	}

	if err := openPrintHTMLFallback("<!DOCTYPE html><html><body>Hi</body></html>"); err != nil {
		t.Fatalf("openPrintHTMLFallback: %v", err)
	}
	defer os.Remove(openedPath)
	if openedPath == "" {
		t.Fatal("expected print fallback file path")
	}
	dir := filepath.Dir(openedPath)
	if dir == filepath.Join(os.TempDir(), "mailcove-print") {
		t.Fatalf("print fallback must not use predictable shared /tmp/mailcove-print dir: %q", dir)
	}
	if runtime.GOOS != "windows" {
		if di, err := os.Lstat(dir); err != nil || di.Mode().Perm() != 0o700 {
			t.Fatalf("print dir %q mode = %o (err=%v), want 0700", dir, di.Mode().Perm(), err)
		}
		if fi, err := os.Lstat(openedPath); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("print file %q mode = %o (err=%v), want 0600", openedPath, fi.Mode().Perm(), err)
		}
	}
}
