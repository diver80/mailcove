package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The desktop keeps a hidden, prewarmed compose window (desktopShell.prewarmCompose). While no
// compose session is open, its view must not touch the editor host (which would move the
// WebView to the main window), and the blank editor page must not mark anything dirty.
func TestClosedComposeWindowLeavesEditorAlone(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.SetHooks(func(func()) {}, nil, nil, nil, nil)
	host := &fakeComposeEditorHost{}
	app.SetComposeEditorHost(host)

	tt := ui.NewTester(app.RenderComposeWindow, 920, 660)
	tt.Frame()
	host.mu.Lock()
	ensured, loaded := host.ensured, len(host.loaded)
	host.mu.Unlock()
	if ensured || loaded != 0 {
		t.Fatalf("closed compose window used the editor host: ensured=%v loads=%d", ensured, loaded)
	}
	app.NotifyComposeDirty()
	if app.composeEditorDirty {
		t.Fatal("dirty report without an open compose session was taken")
	}

	app.OpenComposeNew()
	tt = ui.NewTester(app.RenderComposeWindow, 920, 660)
	tt.Frame()
	host.mu.Lock()
	ensured, loaded = host.ensured, len(host.loaded)
	host.mu.Unlock()
	if !ensured || loaded == 0 {
		t.Fatalf("open compose window did not load the editor: ensured=%v loads=%d", ensured, loaded)
	}
}
