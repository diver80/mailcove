package nativeui

import (
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui/markdown"
)

// Links in AI answers (assistant chat, selection summary) go through the same safe handler as
// mail bodies instead of mygo opening them on its own: safe web links via the app's opener with
// the real host named, unsafe schemes dropped.
func TestAIAnswerLinksUseTheAppLinkPolicy(t *testing.T) {
	app := newParityApp(t, nil, nil)
	app.storeLang("en")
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

	for name, opts := range map[string]*markdown.Options{
		"chat":      app.chatMarkdownOpts("e1", false),
		"selection": app.aiAnswerMarkdownOpts(&app.selSum.md),
	} {
		if opts.OnLink == nil {
			t.Fatalf("%s: no OnLink: mygo would open AI links itself", name)
		}
		if !opts.OnLink("javascript:alert(1)") || !opts.OnLink("file:///etc/passwd") {
			t.Fatalf("%s: unsafe links must be handled (dropped), not left to mygo", name)
		}
		if !opts.OnLink("https://evil.example/invoice") {
			t.Fatalf("%s: web link not handled", name)
		}
	}
	app.waitFor(t, "links opened", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(opened) == 2
	})
	for _, u := range opened {
		if u != "https://evil.example/invoice" {
			t.Fatalf("unexpected URL opened: %v", opened)
		}
	}
	named := false
	for _, ts := range app.toasts {
		if strings.Contains(ts.msg, "evil.example") {
			named = true
		}
	}
	if !named {
		t.Fatalf("the real host was not shown: %+v", app.toasts)
	}
}
