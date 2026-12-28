package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

// PerformMessageAction applies one mail action (UI thread). The current Message-ID is sent as
// expectedMessageId so a stale list can't hit a different mail.
func (a *App) PerformMessageAction(ctx context.Context, id string, patch backend.MessageActionsRequest, toastMsg string) {
	a.performMessageAction(ctx, id, patch, toastMsg, "")
}

// performMessageAction is PerformMessageAction; openNext, when set, is opened after the mail
// left the list (trash/move) while it was still the open one, so triage continues with its
// neighbour.
func (a *App) performMessageAction(ctx context.Context, id string, patch backend.MessageActionsRequest, toastMsg, openNext string) {
	a.performMessageActionDone(ctx, id, patch, toastMsg, openNext, nil)
}

func (a *App) performMessageActionDone(ctx context.Context, id string, patch backend.MessageActionsRequest, toastMsg, openNext string, onDone func()) {
	finish := func() {
		if onDone != nil {
			onDone()
		}
	}
	if id == "" {
		finish()
		return
	}
	if a.readOnly {
		a.toast(a.tr("Read-Only-Modus aktiv — Änderung blockiert", "Read-only mode active — change blocked"), "error")
		finish()
		return
	}
	bc, err := a.client()
	if err != nil {
		a.toast(a.tr("Aktion fehlgeschlagen: ", "Action failed: ")+a.errText(err), "error")
		finish()
		return
	}
	if patch.ExpectedMessageID == "" {
		patch.ExpectedMessageID = a.messageIDFor(id)
	}
	// Capture metadata for Undo before mutation.
	var prevAccountID, prevFolderPath, prevHeaderMsgID string
	var prevUnread, prevFlagged, prevKnown bool
	for _, m := range a.messages {
		if m.ID == id {
			prevAccountID, prevFolderPath, prevHeaderMsgID, prevUnread, prevFlagged = m.AccountID, m.Folder, m.MessageID, m.Unread, m.Flagged
			prevKnown = true
			break
		}
	}
	if prevAccountID == "" && a.selectedMsg != nil && a.selectedMsg.ID == id {
		prevAccountID, prevFolderPath, prevHeaderMsgID, prevUnread, prevFlagged = a.selectedMsg.AccountID, a.selectedMsg.Folder, a.selectedMsg.MessageID, a.selectedMsg.Unread, a.selectedMsg.Flagged
		prevKnown = true
	}
	marker := a.beginUndoable(toastMsg)
	var readOpSeq uint64
	if !patch.RemovesFromFolder() && patch.Read != nil {
		readOpSeq = a.beginPendingRead(id, *patch.Read)
		a.setLocalRead(id, *patch.Read)
	}
	go func() {
		posted := false
		defer func() {
			if !posted {
				finish()
			}
		}()
		c, cancel := context.WithTimeout(ctx, 12*time.Second)
		raw, err := bc.MessageActions(c, id, patch)
		cancel()
		var movedTarget string
		if err == nil && len(raw) > 0 {
			var res struct {
				MovedTargetPath string `json:"movedTargetPath"`
			}
			_ = json.Unmarshal(raw, &res)
			movedTarget = res.MovedTargetPath
		}
		posted = true
		a.emitUpdate(func() {
			defer finish()
			stillCurrent := true
			if readOpSeq != 0 {
				stillCurrent = a.endPendingRead(id, readOpSeq)
			}
			if err != nil {
				a.finishUndoable(marker, nil)
				if readOpSeq != 0 && stillCurrent {
					a.setLocalRead(id, !*patch.Read)
				}
				a.toast(a.tr("Aktion fehlgeschlagen: ", "Action failed: ")+a.errText(err), "error")
				return
			}
			removed := patch.RemovesFromFolder()
			// Apply flag/read mutations immediately in memory so list icons, reading pane, and
			// Focus keepOpenMail never display stale state while reload is in flight.
			isUnread := false
			for i := range a.messages {
				if a.messages[i].ID == id {
					if patch.Read != nil && stillCurrent {
						a.setLocalRead(id, *patch.Read)
					}
					if patch.Flagged != nil {
						a.messages[i].Flagged = *patch.Flagged
					}
					isUnread = a.messages[i].Unread
					break
				}
			}
			if a.selectedMsg != nil && a.selectedMsg.ID == id {
				if patch.Read != nil && stillCurrent {
					a.selectedMsg.Read = *patch.Read
					a.selectedMsg.Unread = !*patch.Read
				}
				if patch.Flagged != nil {
					a.selectedMsg.Flagged = *patch.Flagged
				}
				isUnread = a.selectedMsg.Unread
			}
			// If a non-open mail in Focus was explicitly marked read and has no star, prune it immediately.
			if a.navID == "focus" && patch.Read != nil && *patch.Read && id != a.selectedID {
				a.pruneFocusGhost(id)
			}
			// In Focus (Unread & ★), explicitly unstarring an already-read mail removes it from Focus.
			leftFocus := a.navID == "focus" && patch.Flagged != nil && !*patch.Flagged && !isUnread
			if removed || leftFocus {
				a.removeListedMessages(id)
			}
			if (removed || leftFocus) && a.selectedID == id {
				a.selectedID = ""
				a.selectedMsg = nil
				a.afterOpenMailRemoved(ctx, openNext)
			}
			// Record reversible Undo action (never for permanent deletes, nor for a read or star
			// change that changed nothing).
			var done *undoAction
			switch {
			case removed && movedTarget != "" && prevAccountID != "" && prevFolderPath != "" && prevHeaderMsgID != "":
				done = &undoAction{
					Kind:      "move",
					Label:     toastMsg,
					CreatedAt: clockNow(),
					MoveItems: []backend.UndoMoveItem{{
						AccountID:      prevAccountID,
						MessageID:      prevHeaderMsgID,
						FromFolderPath: prevFolderPath,
						ToFolderPath:   movedTarget,
						RestoreUnread:  prevUnread && (patch.Trash || a.isTrashOrJunkPath(prevAccountID, movedTarget)),
					}},
				}
			case !removed && patch.Read != nil && !(prevKnown && prevUnread != *patch.Read):
				done = &undoAction{
					Kind:        "read",
					Label:       toastMsg,
					CreatedAt:   clockNow(),
					ToggleItems: []backend.BatchActionItem{{ID: id, ExpectedMessageID: prevHeaderMsgID}},
					PrevValue:   !*patch.Read,
				}
			case !removed && patch.Flagged != nil && !(prevKnown && prevFlagged == *patch.Flagged):
				done = &undoAction{
					Kind:        "flag",
					Label:       toastMsg,
					CreatedAt:   clockNow(),
					ToggleItems: []backend.BatchActionItem{{ID: id, ExpectedMessageID: prevHeaderMsgID}},
					PrevValue:   !*patch.Flagged,
				}
			}
			a.finishUndoable(marker, done)
			a.toast(toastMsg, "success")
			a.refreshAfterAction(ctx)
			if !removed && !leftFocus && a.selectedID == id {
				a.reloadMessage(ctx, id)
			}
		})
	}()
}

// PerformUndo reverses the last reversible mail action (Archive, Move, Trash, Read, Star). UI thread.
func (a *App) PerformUndo(ctx context.Context) {
	if a.undo == nil || a.undoBusy {
		return
	}
	if a.undo.Pending {
		// The last action is still on its way: undoing the one before it would be wrong.
		a.toast(a.tr("Aktion läuft noch — gleich nochmal versuchen", "Action still running — try again in a moment"), "info")
		return
	}
	if time.Since(a.undo.CreatedAt) > undoExpiry {
		a.undo = nil
		a.toast(a.tr("Rückgängig ist abgelaufen", "Undo expired"), "info")
		return
	}
	if a.readOnly {
		return
	}
	bc, err := a.client()
	if err != nil {
		return
	}
	u := *a.undo
	a.undo = nil
	a.undoBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		var uerr error
		var restoredCount int
		var failedCount int
		switch u.Kind {
		case "move":
			res, err := bc.UndoMove(c, backend.UndoMoveRequest{Items: u.MoveItems})
			uerr = err
			restoredCount = res.Restored
		case "read":
			v := u.PrevValue
			res, err := bc.BatchMessageActions(c, backend.BatchActionsRequest{
				Items:  u.ToggleItems,
				Action: backend.MessageActionsRequest{Read: &v},
			})
			uerr = err
			restoredCount = len(res.OKIDs)
			failedCount = res.Failed
			if uerr == nil && failedCount > 0 && res.FirstError != "" {
				uerr = fmt.Errorf("%s", res.FirstError)
			}
		case "flag":
			v := u.PrevValue
			res, err := bc.BatchMessageActions(c, backend.BatchActionsRequest{
				Items:  u.ToggleItems,
				Action: backend.MessageActionsRequest{Flagged: &v},
			})
			uerr = err
			restoredCount = len(res.OKIDs)
			failedCount = res.Failed
			if uerr == nil && failedCount > 0 && res.FirstError != "" {
				uerr = fmt.Errorf("%s", res.FirstError)
			}
		case "call":
			restoredCount, uerr = u.revert(c, bc)
		case "snooze":
			for _, it := range u.SnoozeItems {
				until := time.Time{}
				if it.PrevUntil > clockNow().Unix() {
					until = time.Unix(it.PrevUntil, 0)
				}
				if err := bc.SnoozeMessage(c, it.ID, until); err != nil {
					if uerr == nil {
						uerr = err
					}
					continue
				}
				restoredCount++
			}
			if restoredCount > 0 {
				uerr = nil
			}
		}
		a.emitUpdate(func() {
			a.undoBusy = false
			if uerr != nil {
				a.toast(a.tr("Rückgängig fehlgeschlagen: ", "Undo failed: ")+a.errText(uerr), "error")
				return
			}
			if restoredCount == 0 {
				a.toast(a.tr("Nachricht zum Rückgängigmachen nicht mehr gefunden", "Message to undo was no longer found"), "info")
				return
			}
			a.toast(a.tr("Rückgängig gemacht", "Undone"), "success")
			if u.Kind == "snooze" {
				prev := make(map[string]int64, len(u.SnoozeItems))
				for _, it := range u.SnoozeItems {
					prev[it.ID] = it.PrevUntil
				}
				for i := range a.messages {
					if p, ok := prev[a.messages[i].ID]; ok {
						a.messages[i].SnoozedUntil = p
					}
				}
				if a.selectedMsg != nil {
					if p, ok := prev[a.selectedMsg.ID]; ok {
						a.selectedMsg.SnoozedUntil = p
					}
				}
			}
			if u.Kind == "flag" || u.Kind == "read" {
				affected := make(map[string]bool, len(u.ToggleItems))
				for _, it := range u.ToggleItems {
					affected[it.ID] = true
				}
				for i := range a.messages {
					if !affected[a.messages[i].ID] {
						continue
					}
					if u.Kind == "flag" {
						a.messages[i].Flagged = u.PrevValue
					} else {
						a.setLocalRead(a.messages[i].ID, u.PrevValue)
					}
				}
				if a.selectedMsg != nil && affected[a.selectedMsg.ID] {
					if u.Kind == "flag" {
						a.selectedMsg.Flagged = u.PrevValue
					} else {
						a.selectedMsg.Unread = !u.PrevValue
					}
					a.reloadMessage(ctx, a.selectedID)
				}
			}
			a.refreshAfterAction(ctx)
		})
	}()
}

// currentViewUnreadCount is the number of unread mails "Mark all read" would touch in the
// current Focus or folder view: the loaded unread rows, or the folder's server-side unread
// count when that is larger (the folder action marks mails that are not loaded, too).
func (a *App) currentViewUnreadCount() int {
	n := 0
	for _, m := range a.messages {
		if m.Unread {
			n++
		}
	}
	if fid, ok := strings.CutPrefix(a.navID, "folder:"); ok {
		for _, f := range a.folders {
			if f.ID == fid && f.UnreadCount > n {
				n = f.UnreadCount
				break
			}
		}
	}
	return n
}

// MarkCurrentViewAllRead marks unread messages in the active folder (or only the visible unread
// messages in Focus view, never silently wiping other folders across all time) as read.
func (a *App) MarkCurrentViewAllRead(ctx context.Context) {
	if a.readOnly {
		a.toast(a.tr("Read-Only-Modus aktiv — Änderung blockiert", "Read-only mode active — change blocked"), "error")
		return
	}
	if !strings.HasPrefix(a.navID, "folder:") {
		// In Focus / cross-folder views, only mark the messages currently shown in this view
		// so we never unexpectedly wipe unread flags in unrelated folders or older archives.
		var ids []string
		for _, m := range a.messages {
			if m.Unread {
				ids = append(ids, m.ID)
			}
		}
		if len(ids) == 0 {
			a.toast(a.tr("Keine ungelesenen Mails in dieser Ansicht", "No unread emails in this view"), "info")
			return
		}
		readTrue := true
		a.PerformBatchAction(ctx, ids, backend.MessageActionsRequest{Read: &readTrue}, a.tr("Als gelesen markiert", "Marked as read"))
		return
	}
	folderID := strings.TrimPrefix(a.navID, "folder:")
	accID := a.selectedAccount
	unread := a.currentViewUnreadCount()
	if unread == 0 {
		a.toast(a.tr("Keine ungelesenen Mails in diesem Ordner", "No unread emails in this folder"), "info")
		return
	}
	// The server marks the whole folder (also mails not loaded in the list) and there is no undo:
	// more than one mail needs a second press within batchKeyConfirmWindow.
	if unread > 1 && !a.confirmKey("mark-all-read", []string{accID, folderID}) {
		a.toast(a.trf("Nochmal klicken/tippen, um %d Mails in „%s“ als gelesen zu markieren (nicht rückgängig zu machen)",
			"Click/tap again to mark %d emails in “%s” as read (cannot be undone)", unread, a.currentViewTitle()), "warning")
		return
	}
	bc, err := a.client()
	if err != nil {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		n, err := bc.MarkAllRead(c, accID, folderID)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("Fehler: ", "Error: ")+a.errText(err), "error")
				return
			}
			a.toast(a.trf("%d Mail(s) als gelesen markiert", "Marked %d email(s) as read", n), "success")
			a.startMessageLoad(ctx)
			a.refreshFoldersBackground(ctx)
		})
	}()
}

// SearchMessagesOnServer executes an IMAP server-side TEXT search (searching bodies on the server
// that haven't been downloaded locally yet) and merges hits into the active message list.
func (a *App) SearchMessagesOnServer(ctx context.Context) {
	q := strings.TrimSpace(a.searchQuery)
	if q == "" || a.serverSearchBusy || !a.engineReady {
		return
	}
	bc, err := a.client()
	if err != nil {
		return
	}
	a.lastSearchQuery = q
	accID, folderID := a.searchScopeIDs()
	scopeKey := a.serverSearchScopeKey(q)
	a.serverSearchSeq++
	seq := a.serverSearchSeq
	a.serverSearchBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		page, err := bc.SearchServerMessages(c, backend.MessagesFilter{
			AccountID: accID,
			FolderID:  folderID,
			Query:     q,
			Limit:     100,
		})
		a.emitUpdate(func() {
			if seq != a.serverSearchSeq {
				return
			}
			a.serverSearchBusy = false
			if a.serverSearchScopeKey(a.searchQuery) != scopeKey {
				return
			}
			if err != nil {
				a.toast(a.tr("Server-Suche fehlgeschlagen: ", "Server search failed: ")+a.errText(err), "error")
				return
			}
			seen := make(map[string]bool, len(a.messages))
			merged := make([]backend.MessageHeader, 0, len(a.messages)+len(page.Messages))
			for _, m := range a.messages {
				seen[m.ID] = true
				merged = append(merged, m)
			}
			added := 0
			for _, m := range page.Messages {
				if !seen[m.ID] {
					seen[m.ID] = true
					merged = append(merged, m)
					added++
				}
			}
			if added > 0 {
				sort.SliceStable(merged, func(i, j int) bool {
					return parseMailDateUnix(merged[i].Date) > parseMailDateUnix(merged[j].Date)
				})
				a.setMessages(merged)
				a.totalMessages = len(merged)
				a.listSearched = true
			}
			a.serverSearchDoneQuery = q
			a.serverSearchDoneKey = scopeKey
			a.serverSearchCount = len(page.Messages)
			a.toast(a.trf("Server-Suche: %d Treffer (%d neu)", "Server search: %d matches (%d new)", len(page.Messages), added), "info")
		})
	}()
}

func parseMailDateUnix(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	for _, layout := range []string{time.RFC3339, time.RFC3339Nano, time.RFC1123Z, time.RFC1123} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.Unix()
		}
	}
	return 0
}

// PrintSelectedMessage builds a clean print-ready HTML document for the currently open email
// and invokes the desktop print hook (or falls back to opening the print page in the browser).
func (a *App) PrintSelectedMessage(ctx context.Context) {
	msg := a.selectedMsg
	if msg == nil {
		a.toast(a.tr("Keine Mail ausgewählt zum Drucken", "No email selected to print"), "info")
		return
	}
	msgCopy := *msg
	lang := a.uiLang()
	allowRemote := a.readerRemoteImagesAllowed(msg.ID)
	dc := a.opts.Direct
	onPrint := a.onPrint
	if needsPictures(msg) {
		a.toast(a.tr("Lade die Bilder der E-Mail zum Drucken…", "Loading the pictures of the email for printing…"), "info")
	}
	go func() {
		var inlineImgs map[string]mailengine.InlineImage
		var imgErr error
		if dc != nil && msgCopy.ID != "" && hasEmbeddedPictures(msgCopy.BodyHtml) {
			c, cancel := context.WithTimeout(ctx, inlineImageLoadTimeout)
			inlineImgs, imgErr = dc.ReadAllInlineImages(c, msgCopy.ID)
			cancel()
		}
		doc := BuildPrintHTML(&msgCopy, lang, inlineImgs, allowRemote, onPrint == nil)
		title := msgCopy.Subject
		if strings.TrimSpace(title) == "" {
			title = "MailCove"
		}
		a.emitUpdate(func() {
			if imgErr != nil {
				a.toast(a.tr("Druck ohne Bilder, sie ließen sich nicht laden: ", "Printing without images, they could not be loaded: ")+a.errText(imgErr), "error")
			}
			if a.onPrint != nil {
				a.onPrint(title, doc)
				return
			}
			if err := openPrintHTMLFallback(doc); err != nil {
				a.toast(a.tr("Drucken fehlgeschlagen: ", "Print failed: ")+err.Error(), "error")
			}
		})
	}()
}
