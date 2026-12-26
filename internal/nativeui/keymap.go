package nativeui

// Keyboard model
// --------------
// The keys come from the table in keymap_table.go and Settings → Keyboard. By default they follow
// the usual mail-client conventions (Gmail, Omamail): j/k move, x
// checks, s stars, u toggles read, d trashes, r replies, esc goes back. Single keys are window
// shortcuts, so mygo only delivers them when nothing else takes the key: a focused text field
// types letters instead (search, compose, Copilot), and window shortcuts are off while a modal
// is open. Letters are matched by the character the keyboard layout produces, so they work on
// QWERTZ as well. '#' and '?' have no key code in mygo, which is why trash is "d" and help "h".

import (
	"context"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// keyHint is one entry of the footer's shortcut legend.
type keyHint struct {
	Keys  string
	Label string
}

// keyContext is the part of the UI the single-key shortcuts currently act on. The footer shows
// the hints of the active context.
type keyContext int

const (
	keyCtxList      keyContext = iota // mail list, no mail open
	keyCtxMessage                     // a mail is open in the reading pane
	keyCtxSelection                   // mails are checked in the list
	keyCtxCalendar
	keyCtxContacts
	keyCtxActivity
	keyCtxOffline
	keyCtxModal
)

// batchKeyConfirmWindow is how long a first "d" on several checked mails stays armed.
const batchKeyConfirmWindow = 4 * time.Second

// readerScrollStep is how far Shift+J/K scroll the reading pane.
const readerScrollStep = 180

func (a *App) currentKeyContext() keyContext {
	switch {
	case a.modalOpen():
		return keyCtxModal
	case !a.engineReady:
		return keyCtxOffline
	case a.navID == "calendar":
		return keyCtxCalendar
	case a.navID == "contacts":
		return keyCtxContacts
	case a.navID == "activity":
		return keyCtxActivity
	case len(a.CheckedMessageIDs()) > 0:
		return keyCtxSelection
	case a.selectedID != "":
		return keyCtxMessage
	}
	return keyCtxList
}

// handleShortcuts registers the window's keyboard shortcuts of the keymap for the active context.
func (a *App) handleShortcuts() {
	c := ui.Current()
	ctx := context.Background()
	run := func(act *keyAction) {
		act.run(a, ctx, c)
		if !act.quiet {
			a.notifyUI()
		}
	}

	// Keys with ⌘/Ctrl and function keys of the actions for every view also work while a text
	// field has the focus.
	a.keymap().bindings(func(act *keyAction, k ui.KeyShortcut) {
		if act.scope != keyScopeAll || typesText(k) {
			return
		}
		ui.Shortcut(k.Mods, k.Key, func() {
			if act.inDialogs || !a.modalOpen() {
				run(act)
			}
		})
	})

	// Single-key shortcuts MUST be unmounted while any text input has focus (or a modal is open).
	// In MyGo 1.0, a registered ui.Shortcut claims KeyPressed (returning ev.Handled=true) even if
	// its callback returns early, which suppresses macOS IME TextInput for every shortcut letter
	// (a, c, d, e, f, h, j, k, n, q, r, s, u, v, x, /).
	textFocused := a.textFocusedSig(c)
	ui.Show(func() bool { return !textFocused.Get() && !a.modalOpen() }, func() {
		scope := keyScopeAll
		switch a.currentKeyContext() {
		case keyCtxList, keyCtxMessage, keyCtxSelection:
			scope = keyScopeMail
		case keyCtxCalendar:
			scope = keyScopeCalendar
		case keyCtxContacts:
			scope = keyScopeContacts
		}
		a.keymap().bindings(func(act *keyAction, k ui.KeyShortcut) {
			if act.scope == keyScopeAll && !typesText(k) {
				return // registered above
			}
			if act.scope != keyScopeAll && act.scope != scope {
				return
			}
			ui.Shortcut(k.Mods, k.Key, func() {
				if !c.FocusTakesText() && !a.modalOpen() {
					run(act)
				}
			})
		})
		// Escape is only claimed while there is something to go back from, so it still reaches the
		// window (e.g. leaving full screen) otherwise.
		if scope == keyScopeMail && (len(a.CheckedMessageIDs()) > 0 || a.selectedID != "") {
			ui.Shortcut(0, ui.KeyEscape, func() {
				// The Escape that just let go of a text field remounted this shortcut while MyGo
				// was still dispatching the key: one Escape only blurs.
				if a.consumeEscapeBlurred(c) || a.modalOpen() {
					return
				}
				a.escapeKey()
				a.notifyUI()
			})
		}
	})
}

// undoKey is ⌘Z: a mail still waiting to be sent comes back first (its time runs out), else the
// last mail action is undone.
func (a *App) undoKey(ctx context.Context) {
	if a.undoNewestPendingSend() {
		return
	}
	if a.undo != nil {
		a.PerformUndo(ctx)
	}
}

func (a *App) toggleHelp(topic string) {
	if a.helpOpen {
		a.helpOpen = false
		return
	}
	a.helpTopic = topic
	ensureScroll(&a.widgets.helpScroll).ScrollTo(0, 0)
	a.helpOpen = true
}

// currentIndex is the visible list row index the keyboard acts on, or -1 if none.
func (a *App) currentIndex() int {
	vis := a.visibleMessageIndices()
	if a.selectedID != "" {
		for vi, origIdx := range vis {
			if a.messages[origIdx].ID == a.selectedID {
				return vi
			}
		}
	}
	if a.mailList.selected >= 0 && a.mailList.selected < len(vis) {
		return a.mailList.selected
	}
	return -1
}

// currentHeader returns the list header of the open mail (nil if it is not listed).
func (a *App) currentHeader() *backend.MessageHeader {
	if a.selectedID == "" {
		return nil
	}
	if a.selectedMsg != nil && a.selectedMsg.ID == a.selectedID {
		return &a.selectedMsg.MessageHeader
	}
	for i := range a.messages {
		if a.messages[i].ID == a.selectedID {
			return &a.messages[i]
		}
	}
	return nil
}

// moveSelection opens the next (delta>0) or previous visible mail of the list.
func (a *App) moveSelection(ctx context.Context, delta int) {
	vis := a.visibleMessageIndices()
	n := len(vis)
	if n == 0 {
		return
	}
	cur := a.currentIndex()
	next := 0
	switch {
	case cur < 0 && delta < 0:
		next = n - 1
	case cur < 0:
		next = 0
	default:
		next = min(max(cur+delta, 0), n-1)
	}
	id := a.messages[vis[next]].ID
	if next == cur && a.selectedID == id {
		return
	}
	// With mails checked, j/k walk the list to look at mails, not to read them: nothing is
	// marked read on the way.
	markRead := len(a.CheckedMessageIDs()) == 0
	a.batchUI(func() {
		a.selectMessage(ctx, id, markRead)
		targetIdx := next
		if a.mailList.selected >= 0 {
			targetIdx = a.mailList.selected
		}
		a.mailList.anchor.requestScrollTo(targetIdx, s.Center)
	})
}

func (a *App) scrollReader(dir int) {
	st := ensureScroll(&a.widgets.inspectorScroll)
	y := st.Y() + float32(dir)*readerScrollStep
	if st.MaxY() > 0 {
		y = min(y, st.MaxY())
	}
	st.ScrollTo(st.X(), max(y, 0), ui.Smooth)
}

func (a *App) toggleCheckCurrent(shiftRange bool) {
	vis := a.visibleMessageIndices()
	if vi := a.currentIndex(); vi >= 0 && vi < len(vis) {
		a.ToggleMailChecked(vis[vi], shiftRange)
	}
}

func (a *App) blockedReadOnly() bool {
	if a.readOnly {
		a.toast(a.tr("Read-Only-Modus aktiv — Änderung blockiert", "Read-only mode active — change blocked"), "error")
		return true
	}
	return false
}

// starKey stars all checked mails, or toggles the star of the open mail.
func (a *App) starKey(ctx context.Context) {
	if a.blockedReadOnly() {
		return
	}
	if ids := a.CheckedMessageIDs(); len(ids) > 0 {
		anyUnflagged := false
		for _, m := range a.CheckedMessages() {
			if !m.Flagged {
				anyUnflagged = true
				break
			}
		}
		a.PerformBatchAction(ctx, ids, backend.MessageActionsRequest{Flagged: &anyUnflagged}, a.tr("Markierung aktualisiert", "Star updated"))
		return
	}
	h := a.currentHeader()
	if h == nil {
		return
	}
	target := !h.Flagged
	a.PerformMessageAction(ctx, h.ID, backend.MessageActionsRequest{Flagged: &target}, a.tr("Markierung aktualisiert", "Star updated"))
}

// starNextKey stars the open mail (a starred one stays starred) and opens the next one. With
// checked mails it stars them, as "s" does.
func (a *App) starNextKey(ctx context.Context) {
	if a.blockedReadOnly() {
		return
	}
	if len(a.CheckedMessageIDs()) > 0 {
		a.starKey(ctx)
		return
	}
	h := a.currentHeader()
	if h == nil {
		return
	}
	if !h.Flagged {
		star := true
		a.PerformMessageAction(ctx, h.ID, backend.MessageActionsRequest{Flagged: &star}, a.tr("Stern gesetzt", "Starred"))
	}
	a.moveSelection(ctx, 1)
}

// readKey marks all checked mails read, or toggles read/unread on the open mail. With read set it marks
// them that way instead.
func (a *App) readKey(ctx context.Context, read *bool) {
	if a.blockedReadOnly() {
		return
	}
	if ids := a.CheckedMessageIDs(); len(ids) > 0 {
		anyUnread := false
		for _, m := range a.CheckedMessages() {
			if m.Unread {
				anyUnread = true
				break
			}
		}
		target := anyUnread
		if read != nil {
			target = *read
		}
		msg := a.tr("Als gelesen markiert", "Marked as read")
		if !target {
			msg = a.tr("Als ungelesen markiert", "Marked as unread")
		}
		a.PerformBatchAction(ctx, ids, backend.MessageActionsRequest{Read: &target}, msg)
		a.ClearMailSelection()
		return
	}
	h := a.currentHeader()
	if h == nil {
		return
	}
	target := h.Unread
	if read != nil {
		if *read != h.Unread {
			return // is so already
		}
		target = *read
	}
	a.PerformMessageAction(ctx, h.ID, backend.MessageActionsRequest{Read: &target}, a.tr("Lesestatus aktualisiert", "Read status updated"))
}

// trashKey moves the open mail to the trash and opens its neighbour. Several checked mails need
// a second "d" within batchKeyConfirmWindow, so one stray key never empties a whole selection.
func (a *App) trashKey(ctx context.Context) {
	if ids := a.CheckedMessageIDs(); len(ids) > 0 {
		a.trashMails(ctx, ids, "")
		return
	}
	if a.selectedID != "" {
		a.trashMails(ctx, nil, a.selectedID)
	}
}

// trashMails moves the checked mails (ids) or the open one (single) to the trash. Several mails,
// and mails already in the trash – those are deleted for good – need a second press.
func (a *App) trashMails(ctx context.Context, ids []string, single string) {
	if a.blockedReadOnly() {
		return
	}
	all := ids
	if single != "" {
		all = []string{single}
	}
	permanent := false
	for _, id := range all {
		if a.isTrashFolder(a.listedFolderID(id)) {
			permanent = true
		}
	}
	if (len(all) > 1 || permanent) && !a.confirmKey("trash", all) {
		if permanent {
			a.toast(a.trf("Nochmal drücken, um %d Mail(s) endgültig zu löschen", "Press again to delete %d email(s) for good", len(all)), "warning")
		} else {
			a.toast(a.trf("Nochmal drücken, um %d Mails in den Papierkorb zu verschieben", "Press again to move %d emails to Trash", len(all)), "warning")
		}
		return
	}
	done := a.tr("In Papierkorb verschoben", "Moved to Trash")
	if permanent {
		done = a.tr("Endgültig gelöscht", "Deleted for good")
	}
	trash := backend.MessageActionsRequest{Trash: true, Permanent: permanent}
	if single == "" {
		a.PerformBatchAction(ctx, ids, trash, done)
		return
	}
	a.performMessageAction(ctx, single, trash, done, a.neighborAfterRemoval(single))
}

// listedFolderID is the folder of a listed mail ("" if it is not listed).
func (a *App) listedFolderID(id string) string {
	for _, m := range a.messages {
		if m.ID == id {
			return m.FolderID
		}
	}
	if a.selectedMsg != nil && a.selectedMsg.ID == id {
		return a.selectedMsg.FolderID
	}
	return ""
}

func (a *App) isTrashFolder(folderID string) bool {
	if folderID == "" {
		return false
	}
	for _, f := range a.folders {
		if f.ID == folderID {
			return strings.EqualFold(f.Type, "trash")
		}
	}
	return false
}

// confirmKey implements "press again to confirm" for key actions on several mails: the first
// call arms action for exactly these ids and returns false, a second call within
// batchKeyConfirmWindow returns true and disarms.
func (a *App) confirmArmed(action string, ids []string) bool {
	return a.keyArmSig == action+":"+strings.Join(ids, ",") && time.Since(a.keyArmAt) <= batchKeyConfirmWindow
}

func (a *App) confirmKey(action string, ids []string) bool {
	sig := action + ":" + strings.Join(ids, ",")
	now := clockNow()
	if a.keyArmSig == sig && now.Sub(a.keyArmAt) <= batchKeyConfirmWindow {
		a.keyArmSig = ""
		return true
	}
	a.keyArmSig, a.keyArmAt = sig, now
	return false
}

// neighborAfterRemoval returns the visible mail to open once id leaves the list.
func (a *App) neighborAfterRemoval(id string) string {
	vis := a.visibleMessageIndices()
	for vi, origIdx := range vis {
		if a.messages[origIdx].ID != id {
			continue
		}
		if vi+1 < len(vis) {
			return a.messages[vis[vi+1]].ID
		}
		if vi > 0 {
			return a.messages[vis[vi-1]].ID
		}
		return ""
	}
	return ""
}

// neighborOutside is neighborAfterRemoval for several mails leaving at once across visible rows.
func (a *App) neighborOutside(id string, leaving []string) string {
	gone := make(map[string]bool, len(leaving))
	for _, l := range leaving {
		gone[l] = true
	}
	vis := a.visibleMessageIndices()
	at := -1
	for vi, origIdx := range vis {
		if a.messages[origIdx].ID == id {
			at = vi
			break
		}
	}
	if at < 0 {
		return ""
	}
	for vi := at + 1; vi < len(vis); vi++ {
		if cid := a.messages[vis[vi]].ID; !gone[cid] {
			return cid
		}
	}
	for vi := at - 1; vi >= 0; vi-- {
		if cid := a.messages[vis[vi]].ID; !gone[cid] {
			return cid
		}
	}
	return ""
}

// escapeKey clears the checked mails, else closes the open mail (the list cursor stays).
func (a *App) escapeKey() {
	if a.find.open && a.selectedMsg != nil {
		a.closeFind()
		return
	}
	if len(a.checkedIDs) > 0 {
		a.ClearMailSelection()
		return
	}
	if a.selectedID != "" {
		prevID := a.selectedID
		a.selectedID = ""
		a.selectedMsg = nil
		a.pruneFocusGhost(prevID)
		a.inspectorSeq++
		a.inspectorLoading = false
		a.inspectorError = ""
		a.syncPreviewForMessage(nil)
	}
}

// keyHelpSection is one group of the keyboard reference.
type keyHelpSection struct {
	title string
	rows  []keyHint
}

// shortcutHelp is the full keyboard reference shown in the help modal: every action that has keys,
// then the keys that never change.
func (a *App) shortcutHelp() []keyHelpSection {
	var out []keyHelpSection
	for _, sec := range a.keyScopes() {
		var rows []keyHint
		for i := range keyActions {
			act := &keyActions[i]
			if keys := a.keymap().keys[act.id]; act.scope == sec.scope && len(keys) > 0 {
				rows = append(rows, keyHint{Keys: a.keyTexts(keys, "  ·  "), Label: a.tr(act.de, act.en)})
			}
		}
		if len(rows) > 0 {
			out = append(out, keyHelpSection{sec.title, rows})
		}
	}
	h := func(keys, de, en string) keyHint { return keyHint{Keys: formatShortcuts(keys), Label: a.tr(de, en)} }
	return append(out, keyHelpSection{a.tr("Feste Tasten", "Fixed keys"), []keyHint{
		h("esc", "Auswahl aufheben / Mail schließen (aus einem Eingabefeld: erst nur das Feld verlassen)", "Clear selection / close email (in a text field: only leaves the field first)"),
		h("↩ / ⇧↩  ·  ⌘G / ⇧⌘G", "Nächster / voriger Treffer (Suche in der Mail)", "Next / previous match (find in the email)"),
		h("↑ / ↓  ·  ↩", "Empfänger-Vorschläge wählen / übernehmen", "Choose / accept recipient suggestions"),
		h("⌘J", "KI-Hilfe ein/aus (Schreiben)", "Toggle AI Assist (Compose)"),
		h("⌘S", "Entwurf speichern (Schreiben)", "Save draft (Compose)"),
		h("⌘↩", "E-Mail senden (zweimal innerhalb von 4 s) / Schnellantwort / Chat · KI-Text generieren", "Send email (twice within 4 s) / quick reply / chat · generate AI draft"),
		h("⌘⇧↩", "Antwort senden und die beantwortete Mail archivieren (zweimal)", "Send the reply and archive the email it answers (twice)"),
		h(";… ⇥  ·  /… ⇥", "Textbaustein einfügen · KI schreibt, was in der Zeile steht (Schreiben)", "Insert a snippet · AI writes what the line asks for (Compose)"),
		h(a.tr("⌘/shift-Klick", "⌘/shift-click"), "Mehrfachauswahl in der Liste", "Multi-select in the list"),
	}})
}

type keyScopeTitle struct {
	scope keyScope
	title string
}

// keyScopes are the scopes in the order help and settings list them.
func (a *App) keyScopes() []keyScopeTitle {
	return []keyScopeTitle{
		{keyScopeMail, a.tr("Mails", "Emails")},
		{keyScopeAll, a.tr("Überall", "Everywhere")},
		{keyScopeCalendar, a.tr("Kalender", "Calendar")},
		{keyScopeContacts, a.tr("Kontakte", "Contacts")},
	}
}

func (a *App) renderShortcutHelp() {
	ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(8), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(6)).Children(func() {
		ui.Text(a.tr("6. Tastenkürzel", "6. Keyboard Shortcuts")).Style(s.FontSize(12.5), s.FontWeight(s.Bold))
		ui.Text(a.tr(
			"Einzeltasten wirken nur, wenn kein Eingabefeld aktiv ist. Die wichtigsten zeigt „? Kürzel“ in der Fußleiste. Ändern lassen sie sich unter Einstellungen → Tastatur.",
			"Single keys only act while no text field has focus. The footer's “? Shortcuts” button lists the most used ones. Change them in Settings → Keyboard.",
		)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		for _, sec := range a.shortcutHelp() {
			ui.Text(sec.title).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.Margin(6, 0, 0, 0))
			for _, row := range sec.rows {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Row().Style(s.Width(120), s.NoShrink(true)).Children(func() {
						ui.Text(row.Keys).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Bold), s.SingleLine(true), s.Padding(1, 6), s.Radius(4),
							s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
					})
					ui.Text(row.Label).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
				})
			}
		}
	})
}
