package nativeui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

// keyTester renders the main window and returns a press helper that drains the UI loop.
func keyTester(t *testing.T, app *App, loop *uiLoop) (*ui.Tester, *ui.Context, func(ui.Modifiers, ui.Key)) {
	t.Helper()
	var mainCtx *ui.Context
	tt := ui.NewTester(func() {
		mainCtx = ui.Current()
		app.RenderMain()
	}, 1380, 860)
	tt.Frame()
	press := func(mods ui.Modifiers, k ui.Key) {
		t.Helper()
		tt.Key(mods, k)
		loop.drain()
		tt.Frame()
	}
	return tt, mainCtx, press
}

func hasToast(app *App, part string) bool {
	for _, ts := range app.toasts {
		if strings.Contains(ts.msg, part) {
			return true
		}
	}
	return false
}

// Opening a compose over one with unsaved edits asks first: Keep writing keeps the text,
// Discard opens the requested compose. An untouched compose is simply replaced.
func TestComposeOpenersNeverWipeDirtyCompose(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.OpenComposeNew()
	loop.drain()
	if !app.composeOpen || app.composeCloseAsk {
		t.Fatalf("compose must open, open=%v ask=%v", app.composeOpen, app.composeCloseAsk)
	}
	// Untouched: c again replaces without asking.
	app.composeNewKey()
	if app.composeCloseAsk {
		t.Fatal("an untouched compose must be replaced without asking")
	}

	app.composeTo = "bob@acme.de"
	app.composeBody = "Wichtiger Entwurf"
	reply := &backend.MessageDetail{MessageHeader: backend.MessageHeader{ID: "m2", MessageID: "m2@x", AccountID: "acc1", From: "Bob <bob@acme.de>", Subject: "Zwei"}}
	app.OpenComposeReply(reply, "")
	if !app.composeCloseAsk || app.composeBody != "Wichtiger Entwurf" || app.composePendingOpen == nil {
		t.Fatalf("reply over a dirty compose must ask, ask=%v body=%q", app.composeCloseAsk, app.composeBody)
	}
	app.keepWritingCompose()
	if app.composeCloseAsk || app.composePendingOpen != nil || app.composeBody != "Wichtiger Entwurf" {
		t.Fatalf("keep writing must keep the text and drop the opener, body=%q", app.composeBody)
	}

	app.composeNewKey()
	if !app.composeCloseAsk {
		t.Fatal("c over a dirty compose must ask")
	}
	app.discardCompose()
	loop.drain()
	if !app.composeOpen || app.composeBody != "" || app.composeTo != "" {
		t.Fatalf("discard must open the new compose, open=%v body=%q to=%q", app.composeOpen, app.composeBody, app.composeTo)
	}
}

// An undone send waits behind a dirty compose even through "Keep writing", and a later opener
// queues behind it.
func TestUndoneSendWaitsForDirtyCompose(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.OpenComposeNew()
	loop.drain()
	app.composeBody = "anderer Text"
	var order []string
	app.guardComposeOpenSticky(func() { order = append(order, "restore") })
	app.keepWritingCompose()
	if app.composePendingOpen == nil {
		t.Fatal("keep writing must not drop an undone send")
	}
	app.guardComposeOpen(func() { order = append(order, "new") })
	app.closeCompose()
	if strings.Join(order, ",") != "restore,new" {
		t.Fatalf("closing must restore the undone send first, then open the new one: %v", order)
	}
}

// n over an event with unsaved edits asks instead of wiping it.
func TestNewEventNeverWipesDirtyEvent(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.OpenNewEventModal(nil)
	loop.drain()
	if !app.eventOpen {
		t.Fatal("event dialog must open")
	}
	app.eventTitle = "Planung"
	app.OpenNewEventModal(nil)
	if !app.eventCloseAsk || app.eventTitle != "Planung" {
		t.Fatalf("a new event over a dirty one must ask, ask=%v title=%q", app.eventCloseAsk, app.eventTitle)
	}
	app.discardEventDialog()
	loop.drain()
	if !app.eventOpen || app.eventTitle != "" || app.eventCloseAsk {
		t.Fatalf("discard must open the new event, open=%v title=%q", app.eventOpen, app.eventTitle)
	}
}

// One Escape in the search field only leaves the field: the checked mails stay checked.
func TestEscapeInSearchOnlyBlurs(t *testing.T) {
	app, loop, _ := keymapApp(t)
	tt, mainCtx, press := keyTester(t, app, loop)
	app.SetMailChecked(0, true, false)
	app.SetMailChecked(1, true, false)
	tt.Frame()
	press(0, ui.KeySlash)
	if !app.textFocusedSig(mainCtx).Peek() {
		t.Fatal("/ must focus the search")
	}
	press(0, ui.KeyEscape)
	if app.textFocusedSig(mainCtx).Peek() {
		t.Fatal("Escape must leave the empty search field")
	}
	if got := len(app.CheckedMessageIDs()); got != 2 {
		t.Fatalf("the Escape that left the field must not clear the selection, checked=%d", got)
	}
	press(0, ui.KeyEscape)
	if got := len(app.CheckedMessageIDs()); got != 0 {
		t.Fatalf("a second Escape clears the selection, checked=%d", got)
	}
}

// Enter in the search field runs the search and gives the keys back to the list.
func TestSearchSubmitReleasesFocus(t *testing.T) {
	app, loop, _ := keymapApp(t)
	tt, mainCtx, press := keyTester(t, app, loop)
	press(0, ui.KeySlash)
	tt.Type("Eins")
	loop.drain()
	tt.Frame()
	press(0, ui.KeyEnter)
	if app.textFocusedSig(mainCtx).Peek() {
		t.Fatal("Enter in the search must release the focus")
	}
	loop.waitUntil(t, 2*time.Second, func() bool { return len(app.messages) > 0 })
	tt.Frame()
	press(0, ui.KeyJ)
	if app.selectedID == "" {
		t.Fatal("j right after the search must move in the list")
	}
}

// Undo of a bulk "mark read" reverts only the mails the action changed.
func TestBulkReadUndoRevertsOnlyChangedMails(t *testing.T) {
	app, loop, st := keymapApp(t)
	st.rpc.mu.Lock()
	st.rpc.answers = map[string]string{"messages.batchActions": `{"ok":true,"okIds":["m1","m2","m3"]}`}
	// Reloads after the action list the same mails (m1 unread, m2/m3 read).
	st.rpc.msgsJSON = `[{"id":"m1","messageId":"m1@x","accountId":"acc1","folder":"INBOX","subject":"Eins","unread":true},` +
		`{"id":"m2","messageId":"m2@x","accountId":"acc1","folder":"INBOX","subject":"Zwei"},` +
		`{"id":"m3","messageId":"m3@x","accountId":"acc1","folder":"INBOX","subject":"Drei","flagged":true}]`
	st.rpc.mu.Unlock()
	ctx := context.Background()
	read := true
	app.PerformBatchAction(ctx, []string{"m1", "m2", "m3"}, backend.MessageActionsRequest{Read: &read}, "gelesen")
	if !loop.waitUntil(t, 3*time.Second, func() bool { return app.undo != nil && !app.undo.Pending }) {
		t.Fatalf("the bulk action must leave an undo, undo=%+v", app.undo)
	}
	if n := len(app.undo.ToggleItems); n != 1 || app.undo.ToggleItems[0].ID != "m1" {
		t.Fatalf("undo must hold only m1 (m2/m3 were read already), items=%+v", app.undo.ToggleItems)
	}
	app.PerformUndo(ctx)
	if !loop.waitUntil(t, 3*time.Second, func() bool { return !app.undoBusy }) {
		t.Fatal("undo must finish")
	}
	p := st.rpc.lastParams("messages.batchActions")
	items, _ := p["items"].([]any)
	action, _ := p["action"].(map[string]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != "m1" || action["read"] != false {
		t.Fatalf("undo must mark only m1 unread again, params=%v", p)
	}

}

// A bulk action that changed nothing offers no undo, and the previous undo stays.
func TestBulkNoOpKeepsPreviousUndo(t *testing.T) {
	app, loop, st := keymapApp(t)
	st.rpc.mu.Lock()
	st.rpc.answers = map[string]string{"messages.batchActions": `{"ok":true,"okIds":["m2","m3"]}`}
	st.rpc.mu.Unlock()
	older := &undoAction{Kind: "move", CreatedAt: time.Now()}
	app.undo = older
	read := true
	app.PerformBatchAction(context.Background(), []string{"m2", "m3"}, backend.MessageActionsRequest{Read: &read}, "gelesen")
	if !loop.waitUntil(t, 3*time.Second, func() bool { return app.undo == nil || !app.undo.Pending }) {
		t.Fatal("the action must finish")
	}
	if app.undo != older {
		t.Fatalf("a no-op must keep the previous undo, undo=%+v", app.undo)
	}
}

// ⌘Z while the action is still running says so instead of undoing an older action.
func TestUndoWhileActionRunsSaysStillRunning(t *testing.T) {
	app, _, _ := keymapApp(t)
	older := &undoAction{Kind: "read", CreatedAt: time.Now()}
	app.undo = older
	marker := app.beginUndoable("läuft")
	if app.visibleUndo() != nil {
		t.Fatal("a running action shows no undo bar")
	}
	app.PerformUndo(context.Background())
	if !hasToast(app, "Aktion läuft noch") {
		t.Fatalf("⌘Z during a running action must say so, toasts=%v", app.toasts)
	}
	app.finishUndoable(marker, nil)
	if app.undo != older {
		t.Fatal("an action without undo must give the previous undo back")
	}
}

// ⌘Z takes back the newest queued send first.
func TestUndoKeyCancelsNewestPendingSend(t *testing.T) {
	app, loop, st := keymapApp(t)
	st.rpc.mu.Lock()
	st.rpc.answers = map[string]string{"outbox.reclaim": `{"reclaimed":true}`}
	st.rpc.mu.Unlock()
	app.pendingSends = []*pendingComposeSend{
		{Nonce: "old", OutboxID: "ob-old", Restore: composeDraftBackup{To: "old@acme.de"}, Deadline: time.Now().Add(time.Minute)},
		{Nonce: "new", OutboxID: "ob-new", Restore: composeDraftBackup{To: "new@acme.de"}, Deadline: time.Now().Add(time.Minute)},
	}
	app.undo = &undoAction{Kind: "read", CreatedAt: time.Now()}
	app.undoKey(context.Background())
	loop.waitUntil(t, 3*time.Second, func() bool { return app.composeOpen })
	if len(app.pendingSends) != 1 || app.pendingSends[0].Nonce != "old" {
		t.Fatalf("⌘Z must cancel the newest send, left=%d", len(app.pendingSends))
	}
	if !app.composeOpen || app.composeTo != "new@acme.de" {
		t.Fatalf("the cancelled send must come back in compose, open=%v to=%q", app.composeOpen, app.composeTo)
	}
	if app.undo == nil {
		t.Fatal("the mail action's undo must stay for the next ⌘Z")
	}
}

// The two-step ⌘↩ send expires.
func TestComposeSendArmingExpires(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.OpenComposeNew()
	loop.drain()
	app.armComposeSend()
	if !app.composeSendArmed() {
		t.Fatal("arming must take effect")
	}
	app.composeConfirmAt = time.Now().Add(-batchKeyConfirmWindow - time.Second)
	if app.composeSendArmed() {
		t.Fatal("arming must expire after batchKeyConfirmWindow")
	}
}

// j/k with checked mails moves without marking anything read.
func TestJKWithCheckedMailsDoesNotMarkRead(t *testing.T) {
	app, loop, st := keymapApp(t)
	_, _, press := keyTester(t, app, loop)
	app.SetMailChecked(2, true, false)
	press(0, ui.KeyJ)
	if app.selectedID != "m1" {
		t.Fatalf("j must open m1, got %q", app.selectedID)
	}
	time.Sleep(150 * time.Millisecond)
	loop.drain()
	writes, _ := st.rpc.snapshot()
	if len(writes) != 0 || !app.messages[0].Unread {
		t.Fatalf("j with checked mails must not mark read, writes=%v unread=%v", writes, app.messages[0].Unread)
	}
}

// ⌘1…⌘7 switch views, b/g open the palette pre-filled, ⇧⌘F cycles the search scope.
func TestPowerUserKeys(t *testing.T) {
	app, loop, _ := keymapApp(t)
	tt, _, press := keyTester(t, app, loop)
	press(ui.Cmd, ui.Key2)
	if app.navID != "recent" {
		t.Fatalf("⌘2 must open recent, nav=%q", app.navID)
	}
	press(ui.Cmd, ui.Key1)
	if app.navID != "focus" {
		t.Fatalf("⌘1 must open focus, nav=%q", app.navID)
	}

	app.setMessages([]backend.MessageHeader{
		{ID: "m1", MessageID: "m1@x", AccountID: "acc1", Folder: "INBOX", Subject: "Eins", Unread: true},
		{ID: "m2", MessageID: "m2@x", AccountID: "acc1", Folder: "INBOX", Subject: "Zwei"},
	})
	tt.Frame()
	press(0, ui.KeyJ)
	press(0, ui.KeyB)
	if st := app.ensureCmdPalette(); !st.Open.Peek() || st.Query.Peek() != "Zurückstellen" {
		t.Fatalf("b must open the palette with the snooze times, open=%v query=%q", st.Open.Peek(), st.Query.Peek())
	}
	app.ensureCmdPalette().Open.Set(false)
	app.notifyUI()
	tt.Frame()
	press(0, ui.KeyG)
	if st := app.ensureCmdPalette(); !st.Open.Peek() || st.Query.Peek() != "Ordner: " {
		t.Fatalf("g must open the palette on folders, query=%q", st.Query.Peek())
	}
	app.ensureCmdPalette().Open.Set(false)
	app.notifyUI()
	tt.Frame()

	app.selectedAccount = "acc1"
	before := app.effectiveSearchScope()
	press(ui.Cmd|ui.Shift, ui.KeyF)
	if app.effectiveSearchScope() == before {
		t.Fatalf("⇧⌘F must change the search scope, before=%d after=%d", before, app.effectiveSearchScope())
	}
}

// Calendar keys: d/w/m switch the view, t jumps to today.
func TestCalendarKeys(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.calViewLoaded = true // as after startup: a late config load must not reset the view
	_, _, press := keyTester(t, app, loop)
	press(ui.Cmd, ui.Key5)
	if app.navID != "calendar" {
		t.Fatalf("⌘5 must open the calendar, nav=%q", app.navID)
	}
	press(0, ui.KeyW)
	if app.calViewMode != 1 {
		t.Fatalf("w must switch to the week, mode=%d", app.calViewMode)
	}
	press(0, ui.KeyD)
	if app.calViewMode != 2 {
		t.Fatalf("d must switch to the day, mode=%d", app.calViewMode)
	}
	app.calCursor = time.Now().AddDate(0, 3, 0)
	press(0, ui.KeyT)
	if y, m, d := app.calCursor.Date(); y != time.Now().Year() || m != time.Now().Month() || d != time.Now().Day() {
		t.Fatalf("t must jump to today, cursor=%v", app.calCursor)
	}
	press(0, ui.KeyJ)
	if !app.calCursor.After(time.Now()) {
		t.Fatalf("j must step forward, cursor=%v", app.calCursor)
	}
}

// ↑/↓ choose among the recipient suggestions and Enter takes the highlighted one.
func TestRecipientSuggestionCursor(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.setComposeSuggestions("to", []mailengine.RecipientSuggestion{{Email: "a@acme.de"}, {Email: "b@acme.de"}, {Email: "c@acme.de"}})
	if !app.moveComposeSuggestCursor("to", 1) || app.composeSuggestCursor("to") != 1 {
		t.Fatalf("Down must move the cursor, got %d", app.composeSuggestCursor("to"))
	}
	app.moveComposeSuggestCursor("to", 5)
	if got := app.composeSuggestCursor("to"); got != 2 {
		t.Fatalf("the cursor stops at the last suggestion, got %d", got)
	}
	app.moveComposeSuggestCursor("to", -1)
	app.composeTo = "b"
	app.acceptFirstComposeSuggestion("to")
	if !strings.Contains(app.composeTo, "b@acme.de") {
		t.Fatalf("Enter must take the highlighted suggestion, to=%q", app.composeTo)
	}
}

// Palette commands act on the checked mails; read-only blocks c; r while loading waits.
func TestPaletteActsOnCheckedSelection(t *testing.T) {
	app, loop, st := keymapApp(t)
	ctx := context.Background()
	app.SetMailChecked(0, true, false)
	app.SetMailChecked(1, true, false)
	app.dispatchCommandPalette(ctx, "mail:toggle-star")
	if !loop.waitUntil(t, 3*time.Second, func() bool { w, _ := st.rpc.snapshot(); return len(w) > 0 }) {
		t.Fatal("palette star must write")
	}
	time.Sleep(100 * time.Millisecond)
	loop.drain()
	_, params := st.rpc.snapshot()
	var ids []string
	for _, p := range params {
		if id, ok := p["id"].(string); ok {
			ids = append(ids, id)
		}
		if raw, ok := p["ids"].([]any); ok {
			for _, id := range raw {
				ids = append(ids, id.(string))
			}
		}
	}
	if strings.Join(ids, ",") != "m1,m2" {
		t.Fatalf("palette star must act on both checked mails, got %v", ids)
	}
}

func TestReadOnlyBlocksComposeAndReplyQueuesWhileLoading(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.readOnly = true
	app.composeNewKey()
	if app.composeOpen {
		t.Fatal("read-only must block c / ⌘N")
	}
	app.readOnly = false
	app.selectedID = "m2"
	app.selectedMsg = nil
	app.replyKey("forward")
	if app.rowCompose.id != "m2" || app.rowCompose.kind != "forward" || app.composeOpen {
		t.Fatalf("f while the mail loads must wait for it, req=%+v", app.rowCompose)
	}
}

// Closing a window drops its text-focus state.
func TestClosedWindowDropsFocusState(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.OpenComposeNew()
	loop.drain()
	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		app.RenderComposeWindow()
	}, 900, 700)
	tt.Frame()
	app.textFocusedSig(c)
	app.textFocusBindSig(c)
	if _, ok := app.sigs.textFocused[c]; !ok {
		t.Fatal("the compose window must have focus state while open")
	}
	tt.Close()
	if _, ok := app.sigs.textFocused[c]; ok {
		t.Fatal("closing the window must drop its textFocused entry")
	}
	if _, ok := app.sigs.textFocusBind[c]; ok {
		t.Fatal("closing the window must drop its textFocusBind entry")
	}
}

// The list filter chips query the engine (also while searching), and a reload keeps the range
// scrolled through beyond 1000 mails.
func TestListFilterChipsQueryEngine(t *testing.T) {
	app, loop, st := keymapApp(t)
	app.setMailListFilter(2)
	if !loop.waitUntil(t, 3*time.Second, func() bool { p := st.rpc.lastParams("messages.list"); return p != nil && p["flagged"] == true }) {
		t.Fatalf("★ chip must query flagged mails, params=%v", st.rpc.lastParams("messages.list"))
	}
	app.searchQuery = "Angebot"
	app.setMailListFilter(3)
	if !loop.waitUntil(t, 3*time.Second, func() bool {
		p := st.rpc.lastParams("messages.list")
		return p != nil && p["hasAttachments"] == true && p["q"] == "Angebot"
	}) {
		t.Fatalf("attachment chip must combine with the search, params=%v", st.rpc.lastParams("messages.list"))
	}
	app.searchQuery = ""
	app.mailListFilter = 0
	big := make([]backend.MessageHeader, 1500)
	for i := range big {
		big[i] = backend.MessageHeader{ID: fmt.Sprintf("x%d", i), AccountID: "acc1"}
	}
	app.listKey = app.viewLoad().key
	app.setMessages(big)
	if got := app.viewLoad().filter.Limit; got != 1500 {
		t.Fatalf("a reload must keep the 1500 loaded mails, limit=%d", got)
	}
}

// The move picker starts on the first other folder, skips the current one and lists recent
// targets on top.
func TestMovePickerCursorAndRecentTargets(t *testing.T) {
	app, loop, st := keymapApp(t)
	moveFixture(app)
	tt, _, press := keyTester(t, app, loop)
	press(0, ui.KeyJ)
	press(0, ui.KeyV)
	rows := app.movePickerRows("")
	if rows[app.moveCursor].Folder.ID == "f1" {
		t.Fatal("the cursor must not start on the current folder")
	}
	press(0, ui.KeyEnter)
	if !loop.waitUntil(t, 3*time.Second, func() bool { w, _ := st.rpc.snapshot(); return len(w) == 1 }) {
		t.Fatal("Enter must move the mail")
	}
	_, params := st.rpc.snapshot()
	target := params[0]["moveToFolderId"]
	if target == "f1" {
		t.Fatal("Enter on a fresh picker must not target the current folder")
	}
	loop.drain()
	tt.Frame()
	app.openMovePickerFor([]string{"m2"}, false, "acc1", true)
	rows = app.movePickerRows("")
	if len(rows) == 0 || !rows[0].recent || rows[0].Folder.ID != target {
		t.Fatalf("the last target must be offered on top, rows=%+v", rows)
	}
	for range len(rows) {
		app.stepMoveCursor(1)
		if rows[app.moveCursor].Folder.ID == "f1" {
			t.Fatal("arrows must skip the current folder")
		}
	}
}
