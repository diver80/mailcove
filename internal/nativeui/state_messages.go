package nativeui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// messageLoad is one message-list request, captured on the UI thread.
type messageLoad struct {
	seq    uint64
	navID  string
	key    string // the view, see App.listKey
	filter backend.MessagesFilter
	// triageAction is the suggested action of an AI triage view ("triage:<action>").
	triageAction string
	// listFilter is the list chip the load was made with (see App.mailListFilter).
	listFilter int
}

// messagePage is how many mails one list request loads; scrolling near the end loads the next.
const messagePage = 100

// maxListReload caps how many mails a reload of the list on screen asks for at once: an action
// reloads the range already scrolled through, not only the first page (the engine allows 5000).
const maxListReload = 5000

// newMessageLoad snapshots the current view into a new load request (UI thread). Every call
// supersedes all earlier ones: their responses are dropped. Reloading the view on screen keeps
// as many mails as are loaded, so new mail does not cut the list back to its first page.
func (a *App) newMessageLoad() messageLoad {
	a.msgLoadSeq++
	return a.viewLoad()
}

// viewLoad describes a load of the view on screen under the current load number (UI thread).
func (a *App) viewLoad() messageLoad {
	query := strings.TrimSpace(a.searchQuery)
	key := a.navID + "\x00" + a.selectedAccount + "\x00" + query + fmt.Sprintf("\x00f%d", a.mailListFilter)
	if query != "" {
		key += fmt.Sprintf("\x00%d", a.effectiveSearchScope())
	}
	limit := messagePage
	if key == a.listKey {
		limit = min(max(limit, len(a.messages)), maxListReload)
	}
	req := messageLoad{
		seq:   a.msgLoadSeq,
		navID: a.navID,
		key:   key,
		filter: backend.MessagesFilter{
			AccountID: a.selectedAccount,
			Query:     query,
			Limit:     limit,
		},
	}
	// The Unread / ★ / Attachments chips filter in the engine (all mails of the view, also while
	// searching), not just the rows loaded so far.
	yes := true
	switch a.mailListFilter {
	case 1:
		req.filter.Unread = &yes
	case 2:
		req.filter.Flagged = &yes
	case 3:
		req.filter.HasAttachments = true
	}
	req.listFilter = a.mailListFilter
	if query != "" {
		// A search looks where the scope bar says, not only in the view on screen.
		req.filter.AccountID, req.filter.FolderID = a.searchScopeIDs()
		req.filter.NoTotal = true // the badges count their view, not the search
		return req
	}
	switch {
	case strings.HasPrefix(req.navID, "folder:"):
		req.filter.FolderID = strings.TrimPrefix(req.navID, "folder:")
		req.filter.NoTotal = true // not shown
	case req.navID == "recent" && query == "":
		// "Recent mail" across all folders; searches and folders reach back to the first mail.
		req.filter.Days = 30
	case req.navID == "focus":
		req.filter.UnreadOrFlagged = true
		req.filter.ExcludeSnoozed = true
		req.filter.ExcludeMuted = true
		req.filter.Days = 14
	case req.navID == "snoozed":
		req.filter.SnoozedOnly = true
	case req.navID == "action":
		// The engine filters, so paging and the count cover all action/waiting cards.
		req.filter.ByIDs, req.filter.OrFlagged = true, true
		for id, rec := range a.triageState.Classifications {
			if rec.KanbanColumn == "action" || rec.KanbanColumn == "waiting" {
				req.filter.IDs = append(req.filter.IDs, id)
			}
		}
		sort.Strings(req.filter.IDs)
	default:
		if act, ok := triageNavAction(req.navID); ok {
			req.triageAction = act
			req.filter.ByIDs = true
			req.filter.IDs = a.pendingSuggestionIDs(act)
			// A view holds at most the stored suggestions: load them in one page, which keep()
			// can then trim to the mails still in an inbox and still needing the action.
			req.filter.Limit = maxListReload
		}
	}
	return req
}

// LoadMessages reloads the message list of the current view. Safe from any goroutine.
func (a *App) LoadMessages(ctx context.Context) {
	a.emitUpdate(func() { a.startMessageLoad(ctx) })
}

// startMessageLoad starts a message-list load (UI thread).
func (a *App) startMessageLoad(ctx context.Context) {
	if !a.engineReady {
		return
	}
	bc, err := a.client()
	if err != nil {
		return
	}
	req := a.newMessageLoad()
	go a.loadMessagesBackground(ctx, bc, req)
}

func (a *App) loadMessagesBackground(ctx context.Context, bc *backend.Client, req messageLoad) {
	c, cancel := context.WithTimeout(ctx, 12*time.Second)
	page, err := bc.Messages(c, req.filter)
	var waiting []backend.MessageHeader
	var hasWaiting bool
	if req.navID == "action" {
		if wList, werr := bc.ListWaitingReplyMessages(c, req.filter.AccountID); werr == nil {
			waiting = wList
			hasWaiting = true
		}
	}
	cancel()
	if err != nil {
		a.emitUpdate(func() {
			if req.seq == a.msgLoadSeq {
				a.lastError = a.errText(err)
			}
		})
		return
	}
	msgs := req.keep(page.Messages)
	total, next := page.Total, page.NextCursor
	total -= len(page.Messages) - len(msgs)
	if req.navID == "action" && len(waiting) > 0 {
		seen := make(map[string]bool, len(msgs))
		for _, m := range msgs {
			seen[m.ID] = true
		}
		for _, w := range waiting {
			if !seen[w.ID] {
				seen[w.ID] = true
				msgs = append(msgs, w)
			}
		}
		sort.SliceStable(msgs, func(i, j int) bool {
			return msgs[i].Date > msgs[j].Date
		})
		total = max(total, len(msgs))
	}
	a.emitUpdate(func() {
		if hasWaiting && req.seq == a.msgLoadSeq {
			a.waitingReplies = waiting
			wm := make(map[string]bool, len(waiting))
			for _, w := range waiting {
				wm[w.ID] = true
			}
			a.waitingReplyIDs = wm
		}
		if req.navID == "snoozed" && req.filter.Query == "" && req.seq == a.msgLoadSeq {
			a.snoozedCount = total
		}
		if a.applyMessageLoad(req, msgs, total) {
			a.nextCursor, a.listKey, a.loadingMore = next, req.key, false
		}
	})
}

// keep trims a page of an AI triage view to the mails the review dialog lists too: still in an
// inbox and still needing the action (see suggestionStillNeeded).
func (req messageLoad) keep(msgs []backend.MessageHeader) []backend.MessageHeader {
	if req.triageAction == "" {
		return msgs
	}
	filtered := make([]backend.MessageHeader, 0, len(msgs))
	for _, m := range msgs {
		if m.InInbox && suggestionStillNeeded(req.triageAction, m.Unread, m.Flagged, m.SnoozedUntil > clockNow().Unix()) {
			filtered = append(filtered, m)
		}
	}
	return filtered
}

// loadMoreMessages appends the next page of the list on screen (UI thread). A newer load of the
// list drops the page.
func (a *App) loadMoreMessages(ctx context.Context) {
	if a.nextCursor == "" || a.loadingMore || !a.engineReady {
		return
	}
	bc, err := a.client()
	if err != nil {
		return
	}
	req := a.viewLoad()
	if req.key != a.listKey {
		return
	}
	req.filter.Cursor, req.filter.Limit = a.nextCursor, messagePage
	a.loadingMore = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 12*time.Second)
		page, err := bc.Messages(c, req.filter)
		cancel()
		msgs := req.keep(page.Messages)
		a.emitUpdate(func() {
			if req.seq != a.msgLoadSeq {
				return
			}
			a.loadingMore = false
			if err != nil {
				a.toast(a.errText(err), "error")
				return
			}
			seen := make(map[string]bool, len(a.messages))
			for _, m := range a.messages {
				seen[m.ID] = true
			}
			for _, m := range msgs {
				if !seen[m.ID] {
					a.messages = append(a.messages, m)
				}
			}
			a.nextCursor, a.totalMessages = page.NextCursor, page.Total
		})
	}()
}

// applyMessageLoad installs a load result unless a newer load was started (UI thread).
func (a *App) applyMessageLoad(req messageLoad, msgs []backend.MessageHeader, total int) bool {
	if req.seq != a.msgLoadSeq {
		return false
	}
	// Seed seenMails on the first non-empty fetch so startup doesn't spam notifications.
	if len(a.seenMails) == 0 {
		for _, m := range msgs {
			a.seenMails[m.ID] = true
		}
	}
	var totalDelta int
	msgs, totalDelta = a.applyPendingReads(req.navID, msgs)
	if req.navID == "focus" {
		total = max(total+totalDelta, 0)
		msgs = a.keepOpenMail(msgs)
	} else if req.listFilter == 1 || req.triageAction != "" {
		// "Unread" and the AI triage views keep the open mail listed after it was read (or no
		// longer needs the action), as Focus does.
		msgs = a.keepOpenMail(msgs)
	}
	a.setMessages(msgs)
	a.totalMessages = total
	a.listSearched = req.filter.Query != ""
	if a.focusListed() {
		unread, active := 0, 0
		for _, m := range msgs {
			if m.Unread && !a.isQuietAccount(m.AccountID) {
				unread++
			}
			if m.Unread || m.Flagged {
				active++
			}
		}
		a.focusUnread = unread
		a.focusTotal = max(total, active)
	}
	a.notifyTray()
	return true
}

// setMessages replaces the list (UI thread): the Shift-click anchor is reset and checked IDs
// that are no longer listed are dropped, so range selection can never reach mails the user
// did not see.
func (a *App) setMessages(msgs []backend.MessageHeader) {
	a.messages = msgs
	a.lastCheckedIndex = -1
	if len(a.checkedIDs) > 0 {
		present := make(map[string]bool, len(msgs))
		for _, m := range msgs {
			present[m.ID] = true
		}
		for id := range a.checkedIDs {
			if !present[id] {
				delete(a.checkedIDs, id)
			}
		}
	}
	a.mailList.selected = -1
	if a.selectedID != "" {
		for vi, origIdx := range a.visibleMessageIndices() {
			if a.messages[origIdx].ID == a.selectedID {
				a.mailList.selected = vi
				break
			}
		}
	}
	a.notifyUI()
}

// removeListedMessages immediately drops ids from a.messages (UI thread) after an action that
// removes them from the current view (Trash, Archive, Move, or leaving Focus), avoiding a
// two-step visual jump while the background startMessageLoad refreshes from SQLite.
func (a *App) removeListedMessages(ids ...string) {
	if len(ids) == 0 || len(a.messages) == 0 {
		return
	}
	drop := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			drop[id] = true
		}
	}
	if len(drop) == 0 {
		return
	}
	out := make([]backend.MessageHeader, 0, len(a.messages))
	removedCount := 0
	removedUnread := 0
	for _, m := range a.messages {
		if drop[m.ID] {
			removedCount++
			if m.Unread && !a.isQuietAccount(m.AccountID) {
				removedUnread++
			}
			delete(a.checkedIDs, m.ID)
			delete(a.focusReadIDs, m.ID)
			continue
		}
		out = append(out, m)
	}
	if removedCount == 0 {
		return
	}
	a.messages = out
	a.lastCheckedIndex = -1
	if a.totalMessages >= removedCount {
		a.totalMessages -= removedCount
	} else {
		a.totalMessages = len(a.messages)
	}
	if a.focusListed() {
		a.focusTotal = max(a.focusTotal-removedCount, 0)
		a.focusUnread = max(a.focusUnread-removedUnread, 0)
	}
	a.mailList.selected = -1
	if a.selectedID != "" {
		for vi, origIdx := range a.visibleMessageIndices() {
			if a.messages[origIdx].ID == a.selectedID {
				a.mailList.selected = vi
				break
			}
		}
	}
}

// setNav switches the view (UI thread) and resets the multi-select anchor.
func (a *App) setNav(nav string) {
	if isMailNav(nav) && nav != "" {
		a.lastMailNavID = nav
	}
	if a.navID != nav {
		a.navID = nav
		a.mailListFilter = 0
		a.focusReadIDs = nil
		a.serverSearchDoneKey = ""
		a.serverSearchDoneQuery = ""
		a.mailList.anchor.reset(&a.mailList.scroll)
		a.widgets.phoneListAnchor.reset(&a.widgets.phoneListScroll)
	}
	a.lastCheckedIndex = -1
	a.notifyUI()
}

func (a *App) serverSearchScopeKey(q string) string {
	accID, folderID := a.searchScopeIDs()
	return accID + "|" + folderID + "|" + strings.TrimSpace(q)
}

func isOutboundFolderName(name string) bool {
	base := strings.ToLower(strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/"))))
	switch base {
	case "sent", "sent items", "sent messages", "gesendet", "gesendete", "gesendete objekte", "gesendete elemente",
		"drafts", "entwürfe", "entwuerfe":
		return true
	}
	return false
}

// isCurrentViewOutbound reports whether the active folder is Sent or Drafts,
// where the message list should display recipients ("An: …") instead of the user's own From address.
func (a *App) isCurrentViewOutbound() bool {
	if a.searchActive() && a.effectiveSearchScope() != searchFolder {
		return false
	}
	if !strings.HasPrefix(a.navID, "folder:") {
		return false
	}
	fid := strings.TrimPrefix(a.navID, "folder:")
	for _, f := range a.folders {
		if f.ID == fid {
			t := strings.ToLower(f.Type)
			if t == "sent" || t == "drafts" {
				return true
			}
			for _, su := range f.SpecialUse {
				if strings.EqualFold(su, "sent") || strings.EqualFold(su, "drafts") {
					return true
				}
			}
			return isOutboundFolderName(f.Path) || isOutboundFolderName(f.Name)
		}
	}
	return false
}

// isJunkMessage reports whether msg resides in a Junk/Spam folder.
func (a *App) isJunkMessage(msg *backend.MessageDetail) bool {
	if msg == nil {
		return false
	}
	for _, f := range a.folders {
		if f.ID == msg.FolderID {
			if strings.EqualFold(f.Type, "junk") || slices.Contains(f.SpecialUse, "junk") {
				return true
			}
		}
	}
	base := strings.ToLower(strings.TrimSpace(filepath.Base(strings.ReplaceAll(msg.Folder, "\\", "/"))))
	return base == "junk" || base == "spam" || base == "junk e-mail" || base == "bulk mail"
}

// messageIDFor returns the RFC Message-ID of a listed/selected mail ("" if unknown).
func (a *App) messageIDFor(id string) string {
	for _, m := range a.messages {
		if m.ID == id {
			return m.MessageID
		}
	}
	if a.selectedMsg != nil && a.selectedMsg.ID == id {
		return a.selectedMsg.MessageID
	}
	return ""
}

// SelectMessage selects a mail and loads its detail (UI thread).
// SelectMessage opens a mail because the user asked for it (click, j/k, notification): an
// unread mail gets marked read as set in the app's settings (UI thread).
func (a *App) SelectMessage(ctx context.Context, id string) {
	if a.isPhone() {
		a.closeFind() // opened from the list, also when it is the mail shown last
	}
	a.selectMessage(ctx, id, true)
}

// reloadMessage shows the open mail again after an action, without marking it read: "mark as
// unread" must stay unread.
func (a *App) reloadMessage(ctx context.Context, id string) {
	a.selectMessage(ctx, id, false)
}

func (a *App) selectMessage(ctx context.Context, id string, userOpened bool) {
	if id == "" {
		return
	}
	prevID := a.selectedID
	sameMsgReload := !userOpened && prevID == id
	if a.selectedMsg != nil && a.selectedMsg.ID != id {
		a.selectedMsg = nil
	}
	a.selectedID = id
	if prevID != "" && prevID != id {
		a.pruneFocusGhost(prevID)
	}
	if !sameMsgReload {
		a.resetReaderHTML()
		a.resetQuickReply(id)
		ensureScroll(&a.widgets.inspectorScroll).ScrollTo(0, 0)
		a.resetScroll("ph-mail-scroll")
		a.inspectorSeq++
		a.inspectorResult = ""
		a.inspectorDraft = ""
		a.inspectorMove, a.inspectorMoveMsgID = nil, ""
		a.inspectorEvent = nil
		a.inspectorContacts = nil
		a.inspectorError = ""
		a.inspectorMode = ""
		a.inspectorLoading = false
	}
	a.mailList.selected = -1
	for vi, origIdx := range a.visibleMessageIndices() {
		if a.messages[origIdx].ID == id {
			a.mailList.selected = vi
			break
		}
	}
	a.notifyUI()
	bc, err := a.client()
	if err != nil {
		a.inspectorError = a.errText(err)
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		// Opening a mail is an explicit action: encrypted mails are decrypted for the reading pane.
		detail, err := bc.MessageWithOptions(c, id, backend.MessageOptions{Format: "both", Decrypt: true})
		scan := detail // the UI thread owns detail once it is shown
		var body readerBody
		if err == nil {
			showRemote := a.readerRemoteImagesAllowed(id)
			body = buildReaderBodyWithImages(&detail, showRemote) // off the UI thread: large HTML takes a moment
		}
		a.emitUpdate(func() {
			if a.selectedID != id {
				return
			}
			if err != nil {
				a.inspectorError = a.errText(err)
				return
			}
			a.resetReaderImages(id)
			a.selectedMsg = &detail
			a.readerBody = body
			a.syncPreviewForMessage(a.selectedMsg)
			a.loadConversation(ctx, id)
			if userOpened {
				a.scheduleMarkRead(ctx, id)
			}
			a.takeRowCompose(a.selectedMsg)
		})
		if err != nil {
			return
		}
		// After the mail itself: looking for a code must not delay it.
		if find := findSignIn(&scan); !find.empty() {
			a.emitUpdate(func() { a.readerSignIn = readerSignIn{signInFind: find, msgID: id} })
		}
	}()
}
