package nativeui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

func keymapApp(t *testing.T) (*App, *uiLoop, *testStack) {
	t.Helper()
	st := newTestStack(t)
	app := st.newApp()
	loop := attachUILoop(app, nil)
	app.engineReady = true
	app.readOnly = false
	app.setMessages([]backend.MessageHeader{
		{ID: "m1", MessageID: "m1@x", AccountID: "acc1", Folder: "INBOX", From: "Alice <alice@acme.de>", Subject: "Eins", Unread: true},
		{ID: "m2", MessageID: "m2@x", AccountID: "acc1", Folder: "INBOX", From: "Bob <bob@acme.de>", Subject: "Zwei"},
		{ID: "m3", MessageID: "m3@x", AccountID: "acc1", Folder: "INBOX", From: "Carol <carol@acme.de>", Subject: "Drei", Flagged: true},
	})
	return app, loop, st
}

func hintKeys(h []keyHint) string {
	keys := make([]string, len(h))
	for i, k := range h {
		keys[i] = k.Keys
	}
	return strings.Join(keys, " ")
}

// The shortcuts dialog never advertises write keys in read-only mode.
func TestShortcutListHidesWriteKeysWhenReadOnly(t *testing.T) {
	app, _, _ := keymapApp(t)
	if got := hintKeys(app.shortcutList()); !strings.HasPrefix(got, "j / k") || !strings.Contains(got, "d / ⌫") {
		t.Fatalf("shortcut list = %q", got)
	}
	app.readOnly = true
	for _, h := range app.shortcutList() {
		if h.Keys == "d / ⌫" || h.Keys == "e" || h.Keys == "s / u" || h.Keys == "v" {
			t.Fatalf("read-only must not advertise %q", h.Keys)
		}
	}
}

// TestSingleKeysDriveTheListHeadless presses real keys into the rendered window: j/k/x/esc act
// on the list, but never while the search field has the focus or a modal is open.
func TestSingleKeysDriveTheListHeadless(t *testing.T) {
	app, loop, _ := keymapApp(t)
	tt := ui.NewTester(app.RenderMain, 1380, 860)
	tt.Frame()
	press := func(mods ui.Modifiers, k ui.Key) {
		t.Helper()
		tt.Key(mods, k)
		loop.drain()
		tt.Frame()
	}

	if !tt.HasText("Auswählen") || !(tt.HasExactText("Verbunden") || tt.HasText("Stand ")) || !tt.HasText("Kürzel") {
		t.Fatalf("footer with status and the shortcuts button expected, texts=%v", tt.Texts())
	}

	press(0, ui.KeyJ)
	if app.selectedID != "m1" {
		t.Fatalf("j on a fresh list opens the first mail, got %q", app.selectedID)
	}
	press(0, ui.KeyJ)
	press(0, ui.KeyJ)
	press(0, ui.KeyJ) // stays on the last mail
	if app.selectedID != "m3" {
		t.Fatalf("j moves down and stops at the end, got %q", app.selectedID)
	}
	press(0, ui.KeyK)
	if app.selectedID != "m2" {
		t.Fatalf("k moves up, got %q", app.selectedID)
	}
	// The hints follow once the mail is loaded.
	if !loop.waitUntil(t, 10*time.Second, func() bool { tt.Frame(); return tt.HasText("Antworten") }) {
		t.Fatal("message hints expected in the footer")
	}

	press(0, ui.KeyX)
	if !app.IsMailChecked("m2") {
		t.Fatal("x checks the open mail")
	}
	press(0, ui.KeyEscape)
	if len(app.checkedIDs) != 0 || app.selectedID != "m2" {
		t.Fatalf("first esc clears the selection only, checked=%v open=%q", app.checkedIDs, app.selectedID)
	}
	press(0, ui.KeyEscape)
	if app.selectedID != "" {
		t.Fatalf("second esc closes the mail, open=%q", app.selectedID)
	}

	// "/" focuses search; letters then type text instead of triggering shortcuts.
	press(0, ui.KeySlash)
	tt.Key(0, ui.KeyJ)
	tt.Type("j")
	tt.Key(0, ui.KeyX)
	tt.Type("x")
	loop.drain()
	tt.Frame()
	if app.searchQuery != "jx" || app.selectedID != "" || len(app.checkedIDs) != 0 {
		t.Fatalf("typing in search must not move or check: query=%q open=%q checked=%v", app.searchQuery, app.selectedID, app.checkedIDs)
	}

	// Window shortcuts are off behind a modal.
	app.searchQuery = ""
	app.helpOpen = true
	tt.Frame()
	press(0, ui.KeyJ)
	if app.selectedID != "" {
		t.Fatalf("j behind the help modal must do nothing, open=%q", app.selectedID)
	}
}

func TestTrashKeyOpensNeighbourAndSeveralNeedSecondPress(t *testing.T) {
	app, loop, st := keymapApp(t)
	ctx := context.Background()

	// Several checked mails: the first d only arms.
	app.SetMailChecked(0, true, false)
	app.SetMailChecked(1, true, false)
	app.trashKey(ctx)
	if writes, _ := st.rpc.snapshot(); len(writes) != 0 {
		t.Fatalf("first d on several mails must not write, got %v", writes)
	}
	if len(app.toasts) == 0 || !strings.Contains(app.toasts[len(app.toasts)-1].msg, "Nochmal d") {
		t.Fatalf("expected a confirm toast, got %+v", app.toasts)
	}
	// An expired arm does not count.
	app.keyArmAt = time.Now().Add(-2 * batchKeyConfirmWindow)
	app.trashKey(ctx)
	if writes, _ := st.rpc.snapshot(); len(writes) != 0 {
		t.Fatalf("expired confirmation must re-arm, not write: %v", writes)
	}
	app.trashKey(ctx)
	if !loop.waitUntil(t, 3*time.Second, func() bool { w, _ := st.rpc.snapshot(); return len(w) == 2 }) {
		w, _ := st.rpc.snapshot()
		t.Fatalf("second d must trash both mails, writes=%v", w)
	}
	_, params := st.rpc.snapshot()
	for i, want := range []string{"m1", "m2"} {
		if params[i]["id"] != want || params[i]["trash"] != true || params[i]["expectedMessageId"] != want+"@x" {
			t.Fatalf("batch trash %d: %+v", i, params[i])
		}
	}

	// One open mail: trashed at once, and its neighbour opens.
	loop.drain()
	app.setMessages([]backend.MessageHeader{
		{ID: "m1", MessageID: "m1@x", AccountID: "acc1", Subject: "Eins"},
		{ID: "m2", MessageID: "m2@x", AccountID: "acc1", Subject: "Zwei"},
	})
	app.ClearMailSelection()
	app.selectedID = "m1"
	app.trashKey(ctx)
	if !loop.waitUntil(t, 3*time.Second, func() bool { return app.selectedID == "m2" }) {
		t.Fatalf("after d the next mail must open, open=%q", app.selectedID)
	}

	// Read-only blocks the key.
	before, _ := st.rpc.snapshot()
	app.readOnly = true
	app.trashKey(ctx)
	loop.drain()
	if after, _ := st.rpc.snapshot(); len(after) != len(before) {
		t.Fatalf("read-only d must not write: %v", after)
	}
}

func TestReadAndStarKeysToggleOpenMail(t *testing.T) {
	app, loop, st := keymapApp(t)
	ctx := context.Background()

	app.selectedID = "m1" // unread → u marks read
	app.readKey(ctx)
	app.selectedID = "m3" // flagged → s removes the star
	app.starKey(ctx)
	if !loop.waitUntil(t, 3*time.Second, func() bool { w, _ := st.rpc.snapshot(); return len(w) == 2 }) {
		w, _ := st.rpc.snapshot()
		t.Fatalf("expected two actions, got %v", w)
	}
	_, params := st.rpc.snapshot()
	byID := map[string]map[string]any{}
	for _, p := range params {
		byID[p["id"].(string)] = p
	}
	if byID["m1"]["read"] != true {
		t.Fatalf("u on an unread mail must mark it read: %+v", byID["m1"])
	}
	if byID["m3"]["flagged"] != false {
		t.Fatalf("s on a starred mail must remove the star: %+v", byID["m3"])
	}
}

// ⇧S stars the open mail and opens the next one; a starred mail keeps its star.
func TestStarNextKey(t *testing.T) {
	app, loop, st := keymapApp(t)
	tt := ui.NewTester(app.RenderMain, 1380, 860)
	tt.Frame()
	press := func(mods ui.Modifiers, k ui.Key) {
		t.Helper()
		tt.Key(mods, k)
		loop.drain()
		tt.Frame()
	}
	press(0, ui.KeyJ)
	if app.selectedID != "m1" {
		t.Fatalf("j opens the first mail, got %q", app.selectedID)
	}
	press(ui.Shift, ui.KeyS)
	if app.selectedID != "m2" {
		t.Fatalf("⇧S must open the next mail, open=%q", app.selectedID)
	}
	if !loop.waitUntil(t, 3*time.Second, func() bool { w, _ := st.rpc.snapshot(); return len(w) >= 1 }) {
		t.Fatal("⇧S must star the mail")
	}
	_, params := st.rpc.snapshot()
	if params[0]["id"] != "m1" || params[0]["flagged"] != true {
		t.Fatalf("⇧S must star m1: %+v", params[0])
	}

	app.selectedID = "m3" // already starred: no write, stays on the last mail
	before, _ := st.rpc.snapshot()
	app.starNextKey(context.Background())
	loop.drain()
	if after, _ := st.rpc.snapshot(); len(after) != len(before) || app.selectedID != "m3" {
		t.Fatalf("⇧S on a starred last mail must neither write nor move: writes=%v open=%q", after, app.selectedID)
	}

	hints := hintKeys(app.shortcutList())
	if !strings.Contains(hints, formatShortcuts("shift+s")) || !strings.Contains(hints, formatShortcuts("shift+a")) {
		t.Fatalf("the shortcuts dialog must list ⇧S and ⇧A: %q", hints)
	}
}

func moveFixture(app *App) {
	app.folders = []backend.Folder{
		{ID: "f1", AccountID: "acc1", Name: "INBOX", Path: "INBOX", Type: "inbox"},
		{ID: "f2", AccountID: "acc1", Name: "Archiv", Path: "Archiv", Type: "archives"},
		{ID: "f3", AccountID: "acc1", Name: "2026", Path: "Archiv/2026"},
		{ID: "f4", AccountID: "acc1", Name: "Kunden", Path: "Kunden"},
		{ID: "g1", AccountID: "acc2", Name: "Archiv", Path: "Archiv"},
	}
	for i := range app.messages {
		app.messages[i].FolderID = "f1"
	}
}

func TestArchiveKeyOpensNeighbour(t *testing.T) {
	app, loop, st := keymapApp(t)
	app.selectedID = "m1"
	app.archiveKey(context.Background())
	if !loop.waitUntil(t, 3*time.Second, func() bool { return app.selectedID == "m2" }) {
		t.Fatalf("after e the next mail must open, open=%q", app.selectedID)
	}
	_, params := st.rpc.snapshot()
	if len(params) != 1 || params[0]["id"] != "m1" || params[0]["archive"] != true || params[0]["trash"] != nil || params[0]["expectedMessageId"] != "m1@x" {
		t.Fatalf("archive request = %+v", params)
	}
}

func TestMovePickerStaysInOneAccount(t *testing.T) {
	app, loop, st := keymapApp(t)
	moveFixture(app)

	// A selection across accounts is refused.
	app.messages[2].AccountID = "acc2"
	app.SetMailChecked(1, true, false)
	app.SetMailChecked(2, true, false)
	app.OpenMovePicker()
	if app.moveOpen || len(app.toasts) == 0 || !strings.Contains(app.toasts[len(app.toasts)-1].msg, "eines Kontos") {
		t.Fatalf("cross-account selection must not open the picker: open=%v toasts=%+v", app.moveOpen, app.toasts)
	}
	app.ClearMailSelection()
	app.messages[2].AccountID = "acc1"

	app.selectedID = "m1"
	app.OpenMovePicker()
	if !app.moveOpen || app.moveAccount != "acc1" {
		t.Fatalf("picker must open for acc1, open=%v acc=%q", app.moveOpen, app.moveAccount)
	}
	if got := rowSummary(app.moveFolderRows()); got != "INBOX Archiv+ .2026 Kunden" {
		t.Fatalf("picker rows = %q (only acc1, as a tree)", got)
	}
	if app.moveSourceFolderID() != "f1" {
		t.Fatalf("source folder = %q", app.moveSourceFolderID())
	}
	app.moveFilter = "arch"
	rows := app.moveFolderRows()
	if got := rowSummary(rows); got != "Archiv+ 2026" {
		t.Fatalf("filtered rows = %q", got)
	}
	app.MoveTo(context.Background(), rows[1].Folder)
	if !loop.waitUntil(t, 3*time.Second, func() bool { w, _ := st.rpc.snapshot(); return len(w) == 1 }) {
		t.Fatal("move did not run")
	}
	_, params := st.rpc.snapshot()
	if params[0]["id"] != "m1" || params[0]["moveToFolderId"] != "f3" {
		t.Fatalf("move request = %+v", params[0])
	}
	if app.moveOpen {
		t.Fatal("picker must close after the move")
	}
	if !loop.waitUntil(t, 3*time.Second, func() bool { return app.selectedID == "m2" }) {
		t.Fatalf("after a move the next mail must open, open=%q", app.selectedID)
	}

	app.readOnly = true
	app.OpenMovePicker()
	if app.moveOpen {
		t.Fatal("read-only must not open the picker")
	}
}

// TestMovePickerKeyboardHeadless drives the picker with keys only: v opens it with the filter
// focused, typing filters, Down moves the cursor and Enter moves the mail.
func TestMovePickerKeyboardHeadless(t *testing.T) {
	app, loop, st := keymapApp(t)
	moveFixture(app)
	tt := ui.NewTester(app.RenderMain, 1380, 860)
	tt.Frame()
	press := func(mods ui.Modifiers, k ui.Key) {
		t.Helper()
		tt.Key(mods, k)
		loop.drain()
		tt.Frame()
	}
	press(0, ui.KeyJ) // open m1
	press(0, ui.KeyV)
	if !app.moveOpen || !tt.HasText("Verschieben nach…") {
		t.Fatalf("v must open the picker, open=%v", app.moveOpen)
	}
	for _, r := range "arch" {
		tt.Key(0, ui.KeyA+ui.Key(r-'a'))
		tt.Type(string(r))
	}
	loop.drain()
	tt.Frame()
	if app.moveFilter != "arch" {
		t.Fatalf("typing must go into the filter, got %q", app.moveFilter)
	}
	press(0, ui.KeyDown)
	if app.moveCursor != 1 {
		t.Fatalf("Down must move the cursor, got %d", app.moveCursor)
	}
	press(0, ui.KeyEnter)
	if !loop.waitUntil(t, 3*time.Second, func() bool { w, _ := st.rpc.snapshot(); return len(w) == 1 }) {
		t.Fatalf("Enter must move the mail, open=%v", app.moveOpen)
	}
	_, params := st.rpc.snapshot()
	if params[0]["moveToFolderId"] != "f3" || params[0]["id"] != "m1" {
		t.Fatalf("move request = %+v", params[0])
	}
}

func TestAppMenuTogglesSidebarHeadless(t *testing.T) {
	app, loop, _ := keymapApp(t)
	tt := ui.NewTester(app.RenderMain, 1380, 860)
	tt.Frame()
	if err := tt.Click("Menü & Einstellungen"); err != nil {
		t.Fatalf("menu button: %v", err)
	}
	loop.drain()
	tt.Frame()
	for _, item := range []string{"Seitenleiste", "Sprache", "Design", "Tastenkürzel…", "Hilfe…"} {
		if !tt.HasText(item) {
			t.Fatalf("menu item %q missing, texts=%v", item, tt.Texts())
		}
	}
	if err := tt.Click("Seitenleiste"); err != nil {
		t.Fatal(err)
	}
	loop.drain()
	tt.Frame()
	if !app.hideSidebar || tt.HasText("Arbeitsbereich") {
		t.Fatalf("choosing Seitenleiste must hide the sidebar, hidden=%v", app.hideSidebar)
	}

	// Language moved from the toolbar into a submenu.
	for _, step := range []string{"Menü & Einstellungen", "Sprache", "English"} {
		if err := tt.Click(step); err != nil {
			t.Fatalf("click %q: %v (texts=%v)", step, err, tt.Texts())
		}
		loop.drain()
		tt.Frame()
	}
	if app.uiLang() != "en" || !tt.HasText("Compose") {
		t.Fatalf("choosing English must switch the UI, lang=%q", app.uiLang())
	}
}

func TestSelectAllShortcutHeaderCheckboxAndSpamFolder(t *testing.T) {
	app, loop, _ := keymapApp(t)
	tt := ui.NewTester(app.RenderMain, 1380, 860)
	tt.Frame()

	// Cmd+A selects all visible emails and shows the 2-row bulk bar with "3 / 3 markiert" and "Keine".
	tt.Key(ui.Cmd, ui.KeyA)
	loop.drain()
	tt.Frame()
	if !app.AllVisibleMailsChecked() || len(app.CheckedMessageIDs()) != 3 {
		t.Fatalf("Cmd+A must select all 3 visible mails, got %v", app.CheckedMessageIDs())
	}
	if !tt.HasText("3 / 3 markiert") || !tt.HasText("Keine") {
		t.Fatalf("expected 3 / 3 markiert and Keine button in bulk bar, texts=%v", tt.Texts())
	}

	// Clicking "Keine" clears the selection.
	if err := tt.Click("Keine"); err != nil {
		t.Fatalf("click Keine: %v", err)
	}
	loop.drain()
	tt.Frame()
	if len(app.CheckedMessageIDs()) != 0 {
		t.Fatalf("clicking Keine must clear selection, got %v", app.CheckedMessageIDs())
	}

	// Clicking the header Select-All checkbox selects all visible mails again.
	if err := tt.Click(formatShortcuts("Alle sichtbaren Mails auswählen (⌘A)")); err != nil {
		t.Fatalf("click header select-all checkbox: %v", err)
	}
	loop.drain()
	tt.Frame()
	if !app.AllVisibleMailsChecked() {
		t.Fatalf("header select-all checkbox must select all visible mails")
	}

	// Pressing Cmd+A again toggles back to none selected.
	tt.Key(ui.Cmd, ui.KeyA)
	loop.drain()
	tt.Frame()
	if len(app.CheckedMessageIDs()) != 0 {
		t.Fatalf("second Cmd+A must clear selection, got %v", app.CheckedMessageIDs())
	}

	// Verify Spam folder detection for Empty Spam action.
	app.folders = []backend.Folder{
		{ID: "f-inbox", AccountID: "acc1", Name: "INBOX", Path: "INBOX", Type: "inbox"},
		{ID: "f-spam", AccountID: "acc1", Name: "Spam", Path: "Spam", Type: "junk"},
		{ID: "f-trash", AccountID: "acc1", Name: "Papierkorb", Path: "Trash", Type: "trash"},
	}
	app.navID = "folder:f-inbox"
	if got := app.currentSpamAccountID(); got != "" {
		t.Fatalf("INBOX must not match spam folder, got %q", got)
	}
	app.navID = "folder:f-spam"
	if got := app.currentSpamAccountID(); got != "acc1" {
		t.Fatalf("Spam folder must resolve account acc1, got %q", got)
	}
}

func TestSearchFieldUnmountsSingleKeyShortcutsWhileFocused(t *testing.T) {
	app, loop, _ := keymapApp(t)
	var mainCtx *ui.Context
	tt := ui.NewTester(func() {
		mainCtx = ui.Current()
		app.RenderMain()
	}, 1380, 860)
	tt.Frame()

	if mainCtx == nil {
		t.Fatal("mainCtx not captured")
	}
	if app.textFocusedSig(mainCtx).Peek() {
		t.Fatal("textFocused must start false before focusing search")
	}

	// Focus the search bar via "/" shortcut.
	tt.Key(0, ui.KeySlash)
	loop.drain()
	tt.Frame()
	if !app.textFocusedSig(mainCtx).Peek() {
		t.Fatal("focusing search field must set textFocused=true so single-key shortcuts unmount")
	}

	// Type every single-key shortcut letter (a,c,d,e,f,h,j,k,n,q,r,s,u,v,x) plus regular letters.
	word := "acdefhjknqrsuvxg"
	for _, r := range word {
		tt.Type(string(r))
	}
	loop.drain()
	tt.Frame()
	if app.searchQuery != word {
		t.Fatalf("searchQuery = %q, want %q", app.searchQuery, word)
	}
	if app.composeOpen || app.helpOpen || app.selectedID != "" || len(app.CheckedMessageIDs()) != 0 {
		t.Fatalf("typing shortcut letters in search triggered side effects: compose=%v help=%v sel=%q checked=%v",
			app.composeOpen, app.helpOpen, app.selectedID, app.CheckedMessageIDs())
	}

	// Escape once clears search text; Escape again blurs search and restores single-key shortcuts.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.searchQuery != "" {
		t.Fatalf("first Escape must clear searchQuery, got %q", app.searchQuery)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.textFocusedSig(mainCtx).Peek() {
		t.Fatal("second Escape must blur search and set textFocused=false")
	}

	// Single-key shortcuts work again immediately after blurring search.
	tt.Key(0, ui.KeyJ)
	loop.drain()
	tt.Frame()
	if app.selectedID != "m1" {
		t.Fatalf("j after blurring search must select m1, got %q", app.selectedID)
	}
}
