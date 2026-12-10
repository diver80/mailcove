package nativeui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

func TestEncryptedAndReplyEncryptedAutoSaveBlocked(t *testing.T) {
	app, loop, st := keymapApp(t)
	_ = loop
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	d := 1
	cfg.App.DraftAutoSaveSeconds = &d
	app.applyConfig(cfg)

	checkBlocked := func(label string, setup func()) {
		t.Helper()
		app.OpenComposeNew()
		app.composeTo = "alice@example.org"
		app.composeSubject = "Secret"
		app.composeBody = "Secret message"
		app.composeBaseline = "stale-baseline"
		app.composeDirtyAt = time.Now().Add(-10 * time.Second)
		app.composeAutoSaveLast = time.Time{}
		setup()
		app.maybeAutoSaveComposeDraft()
		time.Sleep(30 * time.Millisecond)
		loop.drain()
		methods, _ := st.rpc.snapshot()
		for _, m := range methods {
			if m == "compose.draft" {
				t.Fatalf("%s: expected compose.draft auto-save to be blocked, got RPCs=%v", label, methods)
			}
		}
	}

	checkBlocked("composeEncrypt", func() { app.composeEncrypt = true })
	checkBlocked("composeHasDecrypted", func() { app.composeHasDecrypted = true })
	checkBlocked("composeReplyEncrypted", func() { app.composeReplyEncrypted = true })
}

func TestPendingSendAndAutoSaveTickerShutdownRaceFree(t *testing.T) {
	app, loop, _ := keymapApp(t)
	_ = loop
	d := 1
	app.cfg.App.DraftAutoSaveSeconds = &d
	app.OpenComposeNew()
	app.startComposeAutoSaveTicker(app.composeSessionSeq)
	if app.composeAutoSaveStop == nil {
		t.Fatal("expected composeAutoSaveStop channel to be initialized")
	}
	req := backend.ComposeRequest{AccountID: "acc1", To: []string{"bob@example.org"}, Subject: "Hi", Body: "Test"}
	app.enqueuePendingSend(req, "nonce-1", composeDraftBackup{}, 5)
	ps := app.popPendingSend("nonce-1")
	if ps == nil || ps.stop == nil {
		t.Fatal("expected pending send with stop channel")
	}
	app.closeCompose()
	if app.composeAutoSaveStop != nil {
		t.Fatal("expected closeCompose to stop and clear composeAutoSaveStop")
	}
}

func TestExecuteUnsubscribeBlocksNonPublicTargets(t *testing.T) {
	app, _, _ := keymapApp(t)
	origOpen := openExternalURLFn
	var opened []string
	openExternalURLFn = func(u string) error {
		opened = append(opened, u)
		return nil
	}
	defer func() { openExternalURLFn = origOpen }()

	for _, bad := range []string{
		"http://digest.io/unsub",
		"https://localhost/unsub",
		"https://localhost./unsub",
		"https://printer.local./unsub",
		"https://100.64.0.1/unsub",
		"https://2130706433/unsub",
		"https://0177.0.0.1/unsub",
		"https://192.168.1.1/unsub",
		"https://[::1]/unsub",
		"https://[fe80::1%25en0]/unsub",
	} {
		app.toasts = nil
		app.executeUnsubscribeTarget(context.Background(), "acc1", bad, "", true)
		if len(opened) > 0 {
			t.Fatalf("unsafe unsubscribe URL %q must never open externally (%v)", bad, opened)
		}
		if len(app.toasts) == 0 {
			t.Fatalf("expected blocked toast for %q", bad)
		}
	}
}

func TestToggleCheckCurrentRespectsVisibleFilteredRows(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.setMessages([]backend.MessageHeader{
		{ID: "m1", Subject: "Read", Read: true, Unread: false},
		{ID: "m2", Subject: "Unread 1", Unread: true},
		{ID: "m3", Subject: "Unread 2", Unread: true},
	})
	app.setMailListFilter(1) // Unread -> vis = [1 (m2), 2 (m3)]
	app.selectedID = "m2"
	app.toggleCheckCurrent(false)
	if !app.IsMailChecked("m2") || app.IsMailChecked("m1") {
		t.Fatalf("expected toggleCheckCurrent to check visible m2, checked=%v", app.checkedIDs)
	}
	app.selectedID = "m3"
	app.toggleCheckCurrent(true)
	if !app.IsMailChecked("m3") || app.IsMailChecked("m1") {
		t.Fatalf("expected Shift+x to check m3 and skip hidden m1, checked=%v", app.checkedIDs)
	}
}

func TestPlainTextComposeEnterRequiresTwoPresses(t *testing.T) {
	app, loop, st := keymapApp(t)
	noUndo := 0
	app.cfg.App.UndoSendSeconds = &noUndo
	app.OpenComposeNew()
	app.composeTo = "alice@acme.de"
	app.composeSubject = "Plain Ctrl+Enter"
	app.composeBody = "Hi Alice"
	app.composeEditor = nil // plain-text TextArea fallback
	app.composeFmtBar = true

	tt := ui.NewTester(app.RenderComposeWindow, 900, 680)
	tt.Frame()

	// Click below the "Format:" row to focus plain-text cmp-body TextArea.
	r, ok := tt.Find("Format:")
	if !ok {
		t.Fatalf("expected Format: row above cmp-body; texts=%v", tt.Texts())
	}
	tt.ClickAt(pt(r.X+40, r.Y+r.H+25))
	tt.Frame()
	tt.Type("!")
	tt.Frame()
	if !strings.Contains(app.composeBody, "!") {
		t.Fatalf("expected cmp-body focused and accepting typed text, composeBody=%q", app.composeBody)
	}

	// First Cmd+Enter arms composeConfirm without sending in the same frame.
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	loop.drain()
	if !app.composeConfirm {
		t.Fatal("expected first Cmd+Enter to arm composeConfirm")
	}
	methods, _ := st.rpc.snapshot()
	for _, m := range methods {
		if m == "compose.send" {
			t.Fatalf("first Cmd+Enter must not immediately send in the same frame; RPCs=%v", methods)
		}
	}

	// Second Cmd+Enter dispatches compose.send.
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if !loop.waitUntil(t, 2*time.Second, func() bool {
		m, _ := st.rpc.snapshot()
		for _, name := range m {
			if name == "compose.send" {
				return true
			}
		}
		return false
	}) {
		t.Fatal("expected second Cmd+Enter to dispatch compose.send")
	}
}

func TestInviteFreeBusyBadgeGuardsUnloadedCalendar(t *testing.T) {
	app, _, _ := keymapApp(t)
	start := time.Date(2026, 12, 1, 14, 0, 0, 0, time.Local).Format(time.RFC3339)
	end := time.Date(2026, 12, 1, 15, 0, 0, 0, time.Local).Format(time.RFC3339)
	inv := backend.CalendarEvent{Start: start, End: end}
	if _, _, _, ok := app.inviteFreeBusyBadge(inv, &ui.Theme{}); ok {
		t.Fatal("expected inviteFreeBusyBadge to return false when calLoadedStart is zero and events are empty")
	}
}

func TestMCPTargetsAndJSONEdgeCases(t *testing.T) {
	winAppData := filepath.Join(string(filepath.Separator), "tmp", "win-roaming")
	t.Setenv("APPDATA", winAppData)
	winTargets := mcpClientTargets("", "windows")
	if len(winTargets) == 0 || !strings.HasPrefix(winTargets[0].ConfigPath, winAppData) {
		t.Fatalf("expected Windows Claude config to honor APPDATA %q, got %+v", winAppData, winTargets)
	}

	xdgCfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdgCfg)
	linTargets := mcpClientTargets("", "linux")
	if len(linTargets) == 0 || !strings.HasPrefix(linTargets[0].ConfigPath, xdgCfg) {
		t.Fatalf("expected Linux Claude config to honor XDG_CONFIG_HOME %q, got %+v", xdgCfg, linTargets)
	}

	// Preserve large integer precision & unescaped <>& characters.
	cfgPath := filepath.Join(t.TempDir(), "claude.json")
	orig := `{
  "bigId": 9007199254740993,
  "expr": "a < b & c > d",
  "mcpServers": {}
}`
	if err := os.WriteFile(cfgPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installMCPServerConfig(cfgPath, "mailcove", []string{"--mcp"}); err != nil {
		t.Fatalf("installMCPServerConfig: %v", err)
	}
	updated, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updated), "9007199254740993") || !strings.Contains(string(updated), `"a < b & c > d"`) {
		t.Fatalf("expected preserved int64 and unescaped <>&, got:\n%s", string(updated))
	}
	var parsed map[string]any
	if err := json.Unmarshal(updated, &parsed); err != nil {
		t.Fatalf("updated JSON invalid: %v", err)
	}

	if runtime.GOOS != "windows" {
		broken := filepath.Join(t.TempDir(), "broken.json")
		if err := os.Symlink(filepath.Join(t.TempDir(), "does-not-exist"), broken); err != nil {
			t.Fatal(err)
		}
		if err := installMCPServerConfig(broken, "mailcove", []string{"--mcp"}); err == nil {
			t.Fatal("expected broken symlink to be rejected")
		}
	}
}

func TestApplyComposeAIResultUpdatesEditorAndBodySynchronously(t *testing.T) {
	app, _, _ := keymapApp(t)
	host := &fakeComposeEditorHost{}
	_ = host.Ensure()
	app.SetComposeEditorHost(host)
	app.OpenComposeNew()
	app.composeBody = "Hallo"

	app.composeAIResult = "Zusatztext"
	app.applyComposeAIResult(false)
	if !strings.Contains(app.composeBody, "Zusatztext") {
		t.Fatalf("expected composeBody updated synchronously on insert, got %q", app.composeBody)
	}
	if len(host.inserted) != 1 || !strings.Contains(host.inserted[0], "Zusatztext") {
		t.Fatalf("expected InsertHTML called synchronously, got %v", host.inserted)
	}

	app.composeAIResult = "Komplett neu"
	app.applyComposeAIResult(true)
	if !strings.Contains(app.composeBody, "Komplett neu") || strings.Contains(app.composeBody, "Zusatztext") {
		t.Fatalf("expected composeBody replaced synchronously, got %q", app.composeBody)
	}
	if len(host.inserted) != 2 || !strings.HasPrefix(host.inserted[1], "SET:") {
		t.Fatalf("expected SetUserHTML called synchronously on replace, got %v", host.inserted)
	}
}

func TestTopMailAutoMarkReadFocusAndFilterPolish(t *testing.T) {
	fresh := NewApp(Options{})
	if fresh.mailList.selected != -1 {
		t.Fatalf("expected fresh NewApp mailList.selected == -1, got %d", fresh.mailList.selected)
	}

	// Brand-new unread mail newer than open read top ghost stays above the ghost.
	app, _, _ := keymapApp(t)
	tOld := time.Date(2026, 12, 1, 9, 0, 0, 0, time.Local).Format(time.RFC3339)
	tOpen := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local).Format(time.RFC3339)
	tNew := time.Date(2026, 12, 1, 10, 5, 0, 0, time.Local).Format(time.RFC3339)
	app.navID = "focus"
	app.messages = []backend.MessageHeader{
		{ID: "open", Date: tOpen, Unread: false, Read: true},
		{ID: "old", Date: tOld, Unread: true},
	}
	app.selectedID = "open"
	reordered := app.keepOpenMail([]backend.MessageHeader{
		{ID: "brandNew", Date: tNew, Unread: true},
		{ID: "old", Date: tOld, Unread: true},
	})
	if len(reordered) != 3 || reordered[0].ID != "brandNew" || reordered[1].ID != "open" || reordered[2].ID != "old" {
		t.Fatalf("expected brandNew above open read ghost, got %+v", reordered)
	}

	// Unread filter keeps the currently open mail visible until user switches away.
	app.messages = []backend.MessageHeader{
		{ID: "hidden-read", Unread: false, Read: true},
		{ID: "open-read", Unread: false, Read: true},
		{ID: "unread-next", Unread: true},
	}
	app.selectedID = "open-read"
	app.mailListFilter = 1
	vis := app.visibleMessageIndices()
	if len(vis) != 2 || app.messages[vis[0]].ID != "open-read" || app.messages[vis[1]].ID != "unread-next" {
		t.Fatalf("expected Unread filter to retain open-read mail, got vis=%v", vis)
	}

	// pruneFocusGhost stores visible index (and -1 when nothing is selected).
	app.navID = "focus"
	app.focusReadIDs = map[string]bool{"ghost": true, "ghost2": true}
	app.messages = []backend.MessageHeader{
		{ID: "ghost", Unread: false, Read: true},
		{ID: "hidden-read", Unread: false, Read: true},
		{ID: "unread-open", Unread: true},
	}
	app.selectedID = "unread-open"
	app.pruneFocusGhost("ghost")
	if len(app.messages) != 2 || app.mailList.selected != 0 {
		t.Fatalf("expected len==2 and mailList.selected == 0 (visible index under Unread filter), got len=%d selected=%d", len(app.messages), app.mailList.selected)
	}
	app.selectedID = ""
	app.messages = append([]backend.MessageHeader{{ID: "ghost2", Unread: false, Read: true}}, app.messages...)
	app.mailList.selected = 1
	app.pruneFocusGhost("ghost2")
	if len(app.messages) != 2 || app.mailList.selected != -1 {
		t.Fatalf("expected len==2 and mailList.selected == -1 when nothing is selected, got len=%d selected=%d", len(app.messages), app.mailList.selected)
	}
}

func TestPhoneFilterPillsSearchUnsnoozeAndNextBoundary(t *testing.T) {
	app := newParityApp(t, nil, nil)
	app.storeLang("de")
	app.engineReady = true
	app.navID = "focus"
	snoozedUntil := time.Now().Add(2 * time.Hour).Unix()
	app.messages = []backend.MessageHeader{
		{ID: "m1", Subject: "Unread 1", Unread: true, SnoozedUntil: snoozedUntil},
		{ID: "m2", Subject: "Read 2", Read: true},
	}

	// Filter pills stay visible when phone search bar is open with empty query.
	app.phone.search = true
	app.searchQuery = ""
	app.phoneRouter().Push(phoneRouteList)
	tt := app.phoneTester()
	tt.Frame()
	if !tt.HasText("Ungelesen") {
		t.Fatalf("expected filter pills visible with empty open phone search bar; texts=%v", tt.Texts())
	}

	// Bulk sheet offers "Zurückstellen aufheben" when a checked mail is snoozed.
	app.phone.search = false
	app.SetMailChecked(0, true, false)
	app.phone.bulkMore = true
	app.NotifyUI()
	tt.Frame()
	if !tt.HasText("Zurückstellen aufheben") {
		t.Fatalf("expected Unsnooze action in phone bulk More sheet; texts=%v", tt.Texts())
	}

	// Next button in phone reader uses filtered visibleMessageIndices boundary.
	app.ClearMailSelection()
	app.setMailListFilter(1) // Unread only -> m1 only
	app.selectedID = "m1"
	app.selectedMsg = &backend.MessageDetail{MessageHeader: app.messages[0], BodyText: "Hi"}
	app.phoneRouter().Push(phoneRouteMail)
	tt.Frame()
	// Clicking "Nächste Mail" must do nothing because idx+1 == len(vis) (1) and m2 is filtered out.
	_ = tt.Click("Nächste Mail")
	tt.Frame()
	if app.selectedID != "m1" {
		t.Fatalf("expected phone Next button disabled/no-op at end of filtered list, moved to %q", app.selectedID)
	}
}
