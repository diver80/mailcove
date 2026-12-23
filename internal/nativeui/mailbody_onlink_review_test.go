package nativeui

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// TestMailBodyOnLinkPolicy pins the mail-body link contract under mygo 1.0's
// OnLink(func(string) bool) API: returning false lets mygo handle the link
// itself, so only in-document #anchors may return false. mailto: opens
// compose, safe http(s) links go through openExternalURLFn, and every other
// scheme from untrusted mail is dropped (handled=true) and never opened.
func TestMailBodyOnLinkPolicy(t *testing.T) {
	app := newParityApp(t, nil, nil)
	var mu sync.Mutex
	var opened []string
	orig := openExternalURLFn
	openExternalURLFn = func(u string) error {
		mu.Lock()
		opened = append(opened, u)
		mu.Unlock()
		return nil
	}
	defer func() { openExternalURLFn = orig }()

	onLink := app.bodyMarkdownOpts().OnLink
	if onLink == nil {
		t.Fatal("mail body has no OnLink: mygo would open every link itself")
	}

	for _, u := range []string{"#section-2", "  #top"} {
		if onLink(u) {
			t.Fatalf("OnLink(%q) = true; in-document anchors must fall back to mygo's scrolling", u)
		}
	}

	unsafe := []string{
		"file:///etc/passwd",
		"javascript:alert(1)",
		"JavaScript:alert(document.cookie)",
		"x-custom://do-something",
		"data:text/html,<script>alert(1)</script>",
		"vbscript:msgbox(1)",
		"https://",             // no host
		"https://exa mple.org", // embedded space
		"",
	}
	for _, u := range unsafe {
		if !onLink(u) {
			t.Fatalf("OnLink(%q) = false; unsafe links must be handled (dropped), never left to mygo", u)
		}
	}

	web := []string{"https://example.org/ticket/42", "HTTP://example.org/x"}
	for _, u := range web {
		if !onLink(u) {
			t.Fatalf("OnLink(%q) = false; web links must be opened by the app", u)
		}
	}

	if !onLink("mailto:bob@example.org?subject=Hallo") {
		t.Fatal("OnLink(mailto:) = false; mailto must be handled by the app")
	}
	app.waitFor(t, "compose from mailto", func() bool {
		return strings.Contains(app.composeTo, "bob@example.org")
	})
	if app.composeSubject != "Hallo" {
		t.Fatalf("mailto subject not taken over: %q", app.composeSubject)
	}

	app.waitFor(t, "web links opened", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(opened) == len(web)
	})
	// Give any stray opener goroutine for an unsafe link time to show up.
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(opened) != len(web) {
		t.Fatalf("opened %v; only the web links may be opened", opened)
	}
	got := map[string]bool{}
	for _, u := range opened {
		got[u] = true
	}
	for _, u := range web {
		if !got[u] {
			t.Fatalf("web link %q not opened (opened %v)", u, opened)
		}
	}
}
