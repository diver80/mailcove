package nativeui

// Power-user keyboard paths: switching views, snooze, calendar navigation, the search scope and
// the typed-character keys "/" and "?". Like the single keys in keymap.go they are window
// shortcuts, mounted only while no text field has the focus (except the ⌘ chords).

import (
	"context"
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
)

// viewShortcuts are the views ⌘1…⌘7 open, in sidebar order. Digits sit on the same keys on
// QWERTZ and QWERTY, and with ⌘ they never type.
var viewShortcuts = []struct {
	key ui.Key
	nav string
}{
	{ui.Key1, "focus"},
	{ui.Key2, "recent"},
	{ui.Key3, "action"},
	{ui.Key4, "snoozed"},
	{ui.Key5, "calendar"},
	{ui.Key6, "contacts"},
	{ui.Key7, "activity"},
}

// viewShortcutKey is the ⌘ digit of view nav (0 when it has none).
func viewShortcutKey(nav string) ui.Key {
	for _, v := range viewShortcuts {
		if v.nav == nav {
			return v.key
		}
	}
	return 0
}

// handleViewShortcuts registers ⌘1…⌘7 (views) and ⇧⌘F (search scope).
func (a *App) handleViewShortcuts(ctx context.Context) {
	for _, v := range viewShortcuts {
		nav := v.nav
		ui.Shortcut(ui.Cmd, v.key, func() {
			if a.modalOpen() {
				return
			}
			a.jumpToNav(ctx, nav)
			a.notifyUI()
		})
	}
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyF, func() {
		if a.modalOpen() {
			return
		}
		a.cycleSearchScope()
		a.focusSearch = true
		a.notifyUI()
	})
}

// handleTypedCharKeys binds "/" (search) and "?" (help) by the character typed where MyGo can
// tell it: "/" is the slash key on QWERTY and ⇧7 on QWERTZ, which macOS and Linux both report as
// the slash key (with Shift on QWERTZ). Windows reports keys by position, so there ⇧/ is "?" on
// QWERTY and ⇧7 is "/" on QWERTZ. Elsewhere "?" types no key MyGo names: h and ⌘/ open help.
func (a *App) handleTypedCharKeys(singleKey func(ui.Modifiers, ui.Key, func())) {
	search := func() {
		a.focusSearch = true
		a.notifyUI()
	}
	help := func() {
		a.toggleShortcuts()
		a.notifyUI()
	}
	singleKey(0, ui.KeySlash, search)
	if runtime.GOOS == "windows" {
		singleKey(ui.Shift, ui.KeySlash, help)
		singleKey(ui.Shift, ui.Key7, search)
		return
	}
	singleKey(ui.Shift, ui.KeySlash, search)
}

// helpKeysLabel names the keys that open the shortcuts overview on this platform.
func helpKeysLabel() string {
	if runtime.GOOS == "windows" {
		return "? · h"
	}
	return "h"
}

// handleCalendarKeys: j/k next/previous period, t today, d/w/m day/week/month view.
func (a *App) handleCalendarKeys(ctx context.Context, singleKey func(ui.Modifiers, ui.Key, func())) {
	singleKey(0, ui.KeyJ, func() {
		a.stepCalendar(ctx, 1)
		a.notifyUI()
	})
	singleKey(0, ui.KeyK, func() {
		a.stepCalendar(ctx, -1)
		a.notifyUI()
	})
	singleKey(0, ui.KeyT, func() {
		a.calendarToday(ctx)
		a.notifyUI()
	})
	for key, mode := range map[ui.Key]int{ui.KeyM: 0, ui.KeyW: 1, ui.KeyD: 2} {
		singleKey(0, key, func() {
			a.setCalendarMode(ctx, mode)
			a.notifyUI()
		})
	}
}

// calendarToday jumps the calendar to today, as its Today button.
func (a *App) calendarToday(ctx context.Context) {
	a.calCursor = time.Now()
	a.calMiniCursor = time.Date(a.calCursor.Year(), a.calCursor.Month(), 1, 12, 0, 0, 0, a.calCursor.Location())
	a.calDayScrolledKey = ""
	a.RefreshAll(ctx)
}

// setCalendarMode switches the calendar between month (0), week (1), day (2) and agenda (3).
func (a *App) setCalendarMode(ctx context.Context, mode int) {
	if mode == a.calViewMode {
		return
	}
	a.calViewMode = mode
	if mode == 2 {
		a.calDayScrolledKey = ""
	}
	a.persistCalendarView()
	a.RefreshAll(ctx)
}

// cycleSearchScope moves the search scope on: everywhere → account → folder (where the view
// offers them) → everywhere.
func (a *App) cycleSearchScope() {
	scopes := []int{searchEverywhere}
	if a.searchAccountID() != "" {
		scopes = append(scopes, searchAccount)
	}
	if a.searchFolderID() != "" {
		scopes = append(scopes, searchFolder)
	}
	cur := a.effectiveSearchScope()
	next := scopes[0]
	for i, sc := range scopes {
		if sc == cur {
			next = scopes[(i+1)%len(scopes)]
		}
	}
	a.setSearchScope(next)
	a.toast(a.tr("Suchen in: ", "Search in: ")+a.searchScopeName(next), "info")
}

// openCommandPaletteWith opens the palette with query typed in (b: snooze, g: go to folder).
func (a *App) openCommandPaletteWith(query string) {
	st := a.ensureCmdPalette()
	st.Query.Set(query)
	st.Open.Set(true)
}

// snoozeTargets are the mails snooze acts on: the checked ones, else the open one.
func (a *App) snoozeTargets() (ids []string, anySnoozed bool) {
	now := time.Now().Unix()
	if checked := a.CheckedMessages(); len(checked) > 0 {
		for _, m := range checked {
			ids = append(ids, m.ID)
			anySnoozed = anySnoozed || m.SnoozedUntil > now
		}
		return ids, anySnoozed
	}
	if h := a.currentHeader(); h != nil {
		return []string{h.ID}, h.SnoozedUntil > now
	}
	return nil, false
}

// snoozeKey (b) offers the snooze times in the command palette for the checked or open mails.
func (a *App) snoozeKey() {
	if a.blockedReadOnly() {
		return
	}
	if ids, _ := a.snoozeTargets(); len(ids) == 0 {
		return
	}
	a.openCommandPaletteWith(a.tr("Zurückstellen", "Snooze"))
}

// replyKey replies to, replies all to or forwards the open mail (r, a / ⇧R, f). While the mail
// is still loading the request waits for it instead of getting lost.
func (a *App) replyKey(kind string) {
	if a.selectedID == "" {
		return
	}
	if a.selectedMsg == nil || a.selectedMsg.ID != a.selectedID {
		a.rowCompose = rowComposeReq{id: a.selectedID, kind: kind}
		return
	}
	switch kind {
	case "replyAll":
		a.OpenComposeReplyAll(a.selectedMsg, a.inspectorDraft)
	case "forward":
		a.OpenComposeForward(a.selectedMsg)
	default:
		a.OpenComposeReply(a.selectedMsg, a.inspectorDraft)
	}
}

// composeNewKey is c / ⌘N: a new mail, unless the mailbox is read-only (as in the palette).
func (a *App) composeNewKey() {
	if a.blockedReadOnly() {
		return
	}
	a.OpenComposeNew()
}

// paletteTrash trashes the checked or open mails from the palette: choosing the command is the
// confirmation for moving several to the trash; deleting for good still asks twice.
func (a *App) paletteTrash(ctx context.Context) {
	ids := a.CheckedMessageIDs()
	if len(ids) == 0 {
		if a.selectedID == "" {
			return
		}
		ids = []string{a.selectedID}
	}
	permanent := false
	for _, id := range ids {
		if a.isTrashFolder(a.listedFolderID(id)) {
			permanent = true
		}
	}
	if !permanent && len(ids) > 1 {
		a.confirmKey("trash", ids) // arm: the palette choice was deliberate
	}
	a.trashKey(ctx)
}

// snoozeFromPalette snoozes (or, with a zero time, wakes) the checked or open mails.
func (a *App) snoozeFromPalette(ctx context.Context, until time.Time) {
	if ids, _ := a.snoozeTargets(); len(ids) > 0 {
		a.snoozeMailsBatch(ctx, ids, until)
	}
}

// snoozePresetByID returns the current snooze preset id (ok=false when gone).
func (a *App) snoozePresetByID(id string) (snoozePreset, bool) {
	for _, p := range nextSnoozePresets(time.Now(), a.uiLang()) {
		if p.ID == id {
			return p, true
		}
	}
	return snoozePreset{}, false
}
