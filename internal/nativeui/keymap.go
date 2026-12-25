package nativeui

// Keyboard model
// --------------
// Single-key shortcuts follow the usual mail-client conventions (Gmail, Omamail): j/k move, x
// checks, s stars, u toggles read, d trashes, r replies, esc goes back. They are window
// shortcuts, so mygo only delivers them when nothing else takes the key: a focused text field
// types letters instead (search, compose, Copilot), and window shortcuts are off while a modal
// is open. Letters are matched by the character the keyboard layout produces, so they work on
// QWERTZ as well. '#' and '?' have no key code in mygo, which is why trash is "d" and help "h";
// "/" is Shift+7 on German layouts and registered with and without Shift.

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

func (a *App) modalOpen() bool {
	if !a.detachedAuxWindows && (a.composeOpen || a.eventOpen) {
		return true
	}
	return a.evDetailOpen || a.quickRuleOpen || a.calDelOpen || a.pairLinkOpen || a.helpOpen || a.moveOpen ||
		a.arch.open || a.settings.open || a.direct.open || a.subs.open || a.outboxOpen ||
		a.attPreview.open || a.sendLater.open || a.shortcutsOpen || a.cmdPaletteOpen() ||
		a.triageRev.open || a.direct.ux.consentOpen || a.direct.ux.aiSetupOpen ||
		a.direct.ux.delFolderOpen || a.direct.ux.emptyOpen || a.direct.ux.settingsConfirmOpen ||
		a.composeQuitAsk || a.selSum.open || a.phone.folderRename || a.upd.notesOpen || a.diag.open || a.linkWarn.open
}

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

// handleShortcuts registers the window's keyboard shortcuts for the active key context.
func (a *App) handleShortcuts() {
	c := ui.Current()
	ctx := context.Background()

	ui.Shortcut(ui.Cmd, ui.KeyK, func() {
		if !a.modalOpen() || a.cmdPaletteOpen() {
			a.ToggleCommandPalette()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyF, func() {
		if !a.modalOpen() {
			a.focusSearch = true
			a.notifyUI()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyJ, func() {
		if !a.modalOpen() {
			a.showCopilot = !a.showCopilot
			if a.showCopilot {
				a.focusChat = true
			}
			a.notifyUI()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyR, func() {
		if !a.modalOpen() {
			a.RefreshAll(ctx)
			a.notifyUI()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyN, func() {
		if !a.modalOpen() {
			a.composeNewKey()
			a.notifyUI()
		}
	})
	a.handleViewShortcuts(ctx)
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() {
		if !a.modalOpen() {
			a.OpenSettings()
			a.notifyUI()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyZ, func() {
		if !a.modalOpen() {
			a.undoKey(ctx)
			a.notifyUI()
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyP, func() {
		if !a.modalOpen() && a.selectedMsg != nil {
			a.PrintSelectedMessage(ctx)
		}
	})
	// "/" needs Shift on German layouts.
	ui.Shortcut(ui.Cmd, ui.KeySlash, func() {
		a.toggleHelp("all")
		a.notifyUI()
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeySlash, func() {
		a.toggleHelp("all")
		a.notifyUI()
	})

	// Single-key shortcuts MUST be unmounted while any text input has focus (or a modal is open).
	// In MyGo 1.0, a registered ui.Shortcut claims KeyPressed (returning ev.Handled=true) even if
	// its callback returns early, which suppresses macOS IME TextInput for every shortcut letter
	// (a, c, d, e, f, h, j, k, n, q, r, s, u, v, x, /).
	textFocused := a.textFocusedSig(c)
	ui.Show(func() bool { return !textFocused.Get() && !a.modalOpen() }, func() {
		singleKey := func(mods ui.Modifiers, key ui.Key, fn func()) {
			ui.Shortcut(mods, key, func() {
				if c.FocusTakesText() || a.modalOpen() {
					return
				}
				fn()
			})
		}

		a.handleTypedCharKeys(singleKey)
		singleKey(0, ui.KeyC, func() {
			a.composeNewKey()
			a.notifyUI()
		})
		singleKey(0, ui.KeyH, func() {
			a.toggleShortcuts()
			a.notifyUI()
		})

		switch a.currentKeyContext() {
		case keyCtxCalendar:
			singleKey(0, ui.KeyN, func() {
				if !a.readOnly {
					a.OpenNewEventModal(nil)
					a.notifyUI()
				}
			})
			a.handleCalendarKeys(ctx, singleKey)
			return
		case keyCtxContacts:
			singleKey(0, ui.KeyN, func() {
				if a.isDirectMode() {
					a.guardContactLeave(a.startNewContact)
					a.notifyUI()
				}
			})
			return
		case keyCtxList, keyCtxMessage, keyCtxSelection:
		default:
			return
		}

		singleKey(0, ui.KeyJ, func() {
			a.moveSelection(ctx, 1)
			a.notifyUI()
		})
		singleKey(0, ui.KeyK, func() {
			a.moveSelection(ctx, -1)
			a.notifyUI()
		})
		singleKey(ui.Shift, ui.KeyJ, func() {
			a.scrollReader(1)
		})
		singleKey(ui.Shift, ui.KeyK, func() {
			a.scrollReader(-1)
		})
		singleKey(0, ui.KeyX, func() {
			a.toggleCheckCurrent(false)
			a.notifyUI()
		})
		singleKey(ui.Shift, ui.KeyX, func() {
			a.toggleCheckCurrent(true)
			a.notifyUI()
		})
		ui.Shortcut(ui.Cmd, ui.KeyA, func() {
			if !c.FocusTakesText() && !a.modalOpen() && len(a.messages) > 0 {
				a.ToggleSelectAllVisibleMails()
				a.notifyUI()
			}
		})
		singleKey(0, ui.KeyS, func() {
			a.starKey(ctx)
			a.notifyUI()
		})
		// ⇧S stars the open mail and opens the next one: with j (read) and d (trash) one key per
		// decision while going through Focus.
		singleKey(ui.Shift, ui.KeyS, func() {
			a.starNextKey(ctx)
			a.notifyUI()
		})
		// ⇧A summarizes the open mail with AI (the card above the mail); the AI actions live in
		// the reading toolbar's ⋯ menu.
		singleKey(ui.Shift, ui.KeyA, func() {
			if a.selectedMsg != nil && isMailNav(a.navID) {
				a.RunInspectorAI(ctx, "summarize")
				a.notifyUI()
			}
		})
		singleKey(0, ui.KeyU, func() {
			a.readKey(ctx)
			a.notifyUI()
		})
		// Delete and Backspace (the Mac's "delete" key) trash like "d". Ignore auto-repeat so a
		// held key cannot confirm "press again" by itself.
		trashOnKey := func() {
			if !c.ShortcutRepeated() {
				a.trashKey(ctx)
				a.notifyUI()
			}
		}
		singleKey(0, ui.KeyD, trashOnKey)
		singleKey(0, ui.KeyDelete, trashOnKey)
		singleKey(0, ui.KeyBackspace, trashOnKey)
		singleKey(0, ui.KeyE, func() {
			a.archiveKey(ctx)
			a.notifyUI()
		})
		singleKey(0, ui.KeyV, func() {
			a.OpenMovePicker()
			a.notifyUI()
		})
		singleKey(0, ui.KeyR, func() {
			a.replyKey("reply")
			a.notifyUI()
		})
		replyAllOnKey := func() {
			a.replyKey("replyAll")
			a.notifyUI()
		}
		singleKey(0, ui.KeyA, replyAllOnKey)
		singleKey(ui.Shift, ui.KeyR, replyAllOnKey)
		singleKey(0, ui.KeyF, func() {
			a.replyKey("forward")
			a.notifyUI()
		})
		singleKey(0, ui.KeyB, func() {
			a.snoozeKey()
			a.notifyUI()
		})
		singleKey(0, ui.KeyG, func() {
			a.openCommandPaletteWith(a.tr("Ordner: ", "Folder: "))
			a.notifyUI()
		})
		singleKey(ui.Shift, ui.KeyG, func() {
			a.openCommandPaletteWith(a.tr("Konto: ", "Account: "))
			a.notifyUI()
		})
		// o / ⇧O accept / dismiss the AI triage suggestion of the checked or open mails.
		singleKey(0, ui.KeyO, func() {
			a.suggestionKey(ctx, true)
			a.notifyUI()
		})
		singleKey(ui.Shift, ui.KeyO, func() {
			a.suggestionKey(ctx, false)
			a.notifyUI()
		})
		singleKey(0, ui.KeyQ, func() {
			if len(a.CheckedMessageIDs()) > 0 || a.selectedID != "" {
				a.OpenQuickRuleWizard()
				a.notifyUI()
			}
		})
		// Escape is only claimed while there is something to go back from, so it still reaches the
		// window (e.g. leaving full screen) otherwise.
		if len(a.CheckedMessageIDs()) > 0 || a.selectedID != "" {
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

// readKey marks all checked mails read, or toggles read/unread on the open mail.
func (a *App) readKey(ctx context.Context) {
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
	trash := backend.MessageActionsRequest{Trash: true}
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

// shortcutHelpRows is the full keyboard reference shown in the help modal.
func (a *App) shortcutHelpRows() []keyHint {
	h := func(keys, de, en string) keyHint { return keyHint{Keys: formatShortcuts(keys), Label: a.tr(de, en)} }
	return []keyHint{
		h("j / k", "Nächste / vorige Mail öffnen (mit markierten Mails: ohne sie als gelesen zu markieren)", "Open next / previous email (with checked emails: without marking it read)"),
		h("shift+j / k", "Lesebereich scrollen", "Scroll the reading pane"),
		h("x / shift+x", "Mail markieren / Bereich markieren", "Check email / check range"),
		h("⌘A", "Alle sichtbaren Mails auswählen / abwählen", "Select / deselect all visible emails"),
		h("s", "Stern setzen/entfernen (markierte: alle mit Stern, oder alle ohne, wenn schon alle einen haben)", "Toggle star (checked: star all, or unstar all when all are starred)"),
		h("shift+s", "Stern setzen, öffnet die nächste Mail", "Star and open the next email"),
		h("u", "Gelesen/ungelesen (markierte: alle gelesen, oder alle ungelesen, wenn schon alle gelesen sind)", "Read/unread (checked: mark all read, or all unread when all are read)"),
		h("d  ·  ⌫  ·  entf", "In den Papierkorb, öffnet die nächste Mail · mehrere markierte: zweimal drücken", "Move to Trash and open the next email · several checked: press twice"),
		h("e", "Archivieren, öffnet die nächste Mail", "Archive and open the next email"),
		h("v", "Verschieben nach… (Ordner desselben Kontos)", "Move to… (folders of the same account)"),
		h("b", "Zurückstellen (Zeit in der Befehlspalette wählen)", "Snooze (pick the time in the Command Palette)"),
		h("r", "Antworten", "Reply"),
		h("a  ·  shift+r", "Allen antworten", "Reply All"),
		h("f", "Weiterleiten", "Forward"),
		h("q", "Quick-Regel aus Auswahl", "Quick rule from selection"),
		h("o / shift+o", "KI-Triage-Vorschlag übernehmen / verwerfen (markierte oder geöffnete Mail)", "Apply / dismiss the AI triage suggestion (checked or open email)"),
		h("shift+a", "Geöffnete Mail mit KI zusammenfassen", "Summarize the open email with AI"),
		h("esc", "Auswahl aufheben / Mail schließen (aus einem Eingabefeld: erst nur das Feld verlassen)", "Clear selection / close email (in a text field: only leaves the field first)"),
		h("⌘K", "Befehlspalette", "Command Palette"),
		h("g  ·  shift+g", "Gehe zu Ordner / Konto (Befehlspalette)", "Go to folder / account (Command Palette)"),
		h("⌘1 … ⌘7", "Fokus, Aktuell, Action, Zurückgestellt, Kalender, Kontakte, Aktivität", "Focus, Recent, Action, Snoozed, Calendar, Contacts, Activity"),
		h("/  ·  ⌘F", "Suche (↩ sucht und verlässt das Feld)", "Search (↩ searches and leaves the field)"),
		h("⌘⇧F", "Suchbereich wechseln: überall / Konto / Ordner", "Cycle search scope: everywhere / account / folder"),
		h("c  ·  ⌘N", "Neue E-Mail", "New email"),
		h("n", "Neuer Termin (Kalender) / Kontakt (Kontakte)", "New event (Calendar) / contact (Contacts)"),
		h("j / k  ·  t", "Kalender: weiter / zurück · heute", "Calendar: next / previous · today"),
		h("d / w / m", "Kalender: Tag / Woche / Monat", "Calendar: day / week / month"),
		h("↑ / ↓  ·  ↩", "Empfänger-Vorschläge wählen / übernehmen", "Choose / accept recipient suggestions"),
		h("⌘R", "Aktualisieren", "Refresh"),
		h("⌘Z", "Rückgängig: erst ein noch wartendes Senden, sonst die letzte Mail-Aktion", "Undo: a send still waiting first, else the last mail action"),
		h("⌘S", "Entwurf speichern (Schreiben)", "Save draft (Compose)"),
		h("⌘P", "Geöffnete Mail drucken", "Print open email"),
		h("⌘,", "Einstellungen", "Settings"),
		h("⌘J", "KI-Assistent ein/aus", "Toggle AI Assistant"),
		h("⌘↩", "E-Mail senden (zweimal innerhalb von 4 s) / Schnellantwort / Chat · KI-Text generieren", "Send email (twice within 4 s) / quick reply / chat · generate AI draft"),
		h(helpKeysLabel()+"  ·  ⌘/", "Kürzel-Übersicht / Hilfe", "Shortcuts overview / help"),
		h("⌘/shift-Klick", "Mehrfachauswahl in der Liste", "Multi-select in the list"),
	}
}

func (a *App) renderShortcutHelp() {
	ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(8), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(6)).Children(func() {
		ui.Text(a.tr("6. Tastenkürzel", "6. Keyboard Shortcuts")).Style(s.FontSize(12.5), s.FontWeight(s.Bold))
		ui.Text(a.tr(
			"Einzeltasten wirken nur, wenn kein Eingabefeld aktiv ist. Die wichtigsten zeigt „? Kürzel“ in der Fußleiste (h).",
			"Single keys only act while no text field has focus. The footer's “? Shortcuts” button (h) lists the most used ones.",
		)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		for _, row := range a.shortcutHelpRows() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Width(110), s.NoShrink(true)).Children(func() {
					ui.Text(row.Keys).Style(s.Font("monospace"), s.FontSize(11), s.FontWeight(s.Bold), s.SingleLine(true), s.Padding(1, 6), s.Radius(4), s.Background(s.Palette.
						Surface), s.BorderWidth(1), s.BorderColor(s.Palette.
						Border))
				})
				ui.Text(row.Label).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1))
			})
		}
	})
}
