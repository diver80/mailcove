package mailengine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

func (e *Engine) rpcMessagesActions(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		ID                string `json:"id"`
		ExpectedMessageID string `json:"expectedMessageId"`
		Read              *bool  `json:"read"`
		Flagged           *bool  `json:"flagged"`
		MoveToFolderID    string `json:"moveToFolderId"`
		MoveToPath        string `json:"moveToPath"`
		Trash             bool   `json:"trash"`
		Archive           bool   `json:"archive"`
		Queue             bool   `json:"queue"`
		Permanent         bool   `json:"permanent"`
	}
	_ = decodeParams(params, &p)
	m, err := e.store.GetMessageHeader(ctx, p.ID)
	if err != nil {
		return nil, fmt.Errorf("not_found: message %q", p.ID)
	}
	if p.ExpectedMessageID != "" && m.MessageID != "" && p.ExpectedMessageID != m.MessageID {
		return nil, fmt.Errorf("message_changed: message-id mismatch")
	}
	queue := p.Queue && e.canQueue() && m.UID > 0
	if !queue {
		if m, err = e.settled(ctx, m, nil); err != nil {
			return nil, err
		}
	}

	var moveTarget string
	permanentDelete := false
	switch {
	case p.Trash:
		if f, ok := e.store.FindFolderByType(ctx, m.AccountID, "trash"); ok {
			if strings.EqualFold(f.Path, m.FolderPath) {
				// Only for who says so: a second press of the key must not delete for good.
				permanentDelete = p.Permanent
			} else {
				moveTarget = f.Path
				// Mark trashed emails as read so Trash doesn't accumulate unread badges.
				if p.Read == nil {
					readTrue := true
					p.Read = &readTrue
				}
			}
		} else {
			// Never delete for good just because no trash folder is known.
			return nil, fmt.Errorf("not_found: kein Papierkorb-Ordner gefunden – bitte in den Kontoeinstellungen prüfen")
		}
	case p.Archive:
		if f, ok := e.store.FindFolderByType(ctx, m.AccountID, "archive"); ok {
			moveTarget = f.Path
		} else if f, ok := e.store.FindFolderByIDOrPath(ctx, m.AccountID, "Archive"); ok {
			moveTarget = f.Path
		} else {
			// First archive on a server without an archive folder: create it (the next sync lists
			// it; a full sync here would wait for a running one).
			acc, ok := e.findAccount(m.AccountID)
			if !ok {
				return nil, fmt.Errorf("not_found: account %q", m.AccountID)
			}
			if err := e.createFolderIMAP(ctx, acc, "Archive"); err != nil {
				return nil, fmt.Errorf("Archiv-Ordner anlegen fehlgeschlagen: %w", err)
			}
			_ = e.store.UpsertFolder(ctx, StoredFolder{
				ID:         FolderID(acc.ID, "Archive"),
				AccountID:  acc.ID,
				Name:       "Archive",
				Path:       "Archive",
				Type:       "archive",
				SpecialUse: []string{"archive"},
			})
			moveTarget = "Archive"
		}
	case p.MoveToFolderID != "":
		if f, ok := e.store.FindFolderByIDOrPath(ctx, m.AccountID, p.MoveToFolderID); ok {
			moveTarget = f.Path
		} else {
			return nil, fmt.Errorf("not_found: folder %q", p.MoveToFolderID)
		}
	case p.MoveToPath != "":
		moveTarget = e.resolveTargetFolderPath(ctx, m.AccountID, p.MoveToPath)
	}

	if queue && permanentDelete { // never without the server's word
		queue = false
		if m, err = e.settled(ctx, m, nil); err != nil {
			return nil, err
		}
	}
	moved := moveTarget != "" && !strings.EqualFold(moveTarget, m.FolderPath)
	if queue {
		if p.Read != nil || p.Flagged != nil || moved {
			if err := e.store.queueAction(ctx, localAction{m: m, read: p.Read, flagged: p.Flagged, target: moveTarget}); err != nil {
				return nil, err
			}
			e.kickActions()
		}
		return e.actionResult(ctx, m, p.Read, p.Flagged, p.Trash, p.Archive, moved, false, moveTarget)
	}
	inPlaceFlags := !moved && !permanentDelete && (p.Read != nil || p.Flagged != nil)
	prevRead, prevFlagged := m.Read, m.Flagged
	if inPlaceFlags {
		// Persist flag/read updates to SQLite before the IMAP round-trip so concurrent
		// list/folder queries never overwrite the UI back to stale unread/unflagged state.
		_ = e.store.UpdateMessageLocal(ctx, m.ID, p.Read, p.Flagged)
	}

	if acc, ok := e.findAccount(m.AccountID); ok {
		if p.Read != nil || p.Flagged != nil || moveTarget != "" || permanentDelete {
			if err := e.applyMessageActionIMAP(ctx, acc, m, p.Read, p.Flagged, moveTarget, permanentDelete); err != nil {
				if inPlaceFlags {
					_ = e.store.UpdateMessageLocal(ctx, m.ID, &prevRead, &prevFlagged)
				}
				return nil, err
			}
		}
	}

	if moved || permanentDelete {
		_ = e.store.DeleteMessage(ctx, m.ID)
	} else if !inPlaceFlags {
		_ = e.store.UpdateMessageLocal(ctx, m.ID, p.Read, p.Flagged)
	}
	return e.actionResult(ctx, m, p.Read, p.Flagged, p.Trash, p.Archive, moved, permanentDelete, moveTarget)
}

// settled returns m once the server knows where it is, for actions that need the server. done
// remembers for several mails which accounts were settled.
func (e *Engine) settled(ctx context.Context, m StoredMessage, done map[string]error) (StoredMessage, error) {
	if _, ok := e.store.pendingActionOf(ctx, m.ID); !ok && m.UID < localUIDs {
		return m, nil
	}
	err, ok := done[m.AccountID]
	if !ok {
		err = e.settleActions(ctx, m.AccountID)
		if done != nil {
			done[m.AccountID] = err
		}
	}
	if err != nil {
		return m, err
	}
	now, err := e.store.GetMessageHeader(ctx, m.ID)
	if errors.Is(err, sql.ErrNoRows) && m.MessageID != "" { // the sync brought it anew
		var id string
		if err = e.store.db.QueryRowContext(ctx, `SELECT id FROM messages WHERE message_id=? AND folder_id=? ORDER BY uid DESC LIMIT 1`, m.MessageID, m.FolderID).Scan(&id); err == nil {
			now, err = e.store.GetMessageHeader(ctx, id)
		}
	}
	if err != nil || now.UID >= localUIDs {
		return m, errActionPending
	}
	return now, nil
}

func (e *Engine) actionResult(ctx context.Context, m StoredMessage, read, flagged *bool, trash, archive, moved, permanentDelete bool, moveTarget string) (json.RawMessage, error) {
	e.logActivity(ctx, actionActivities(m, read, flagged, trash, archive, moved, permanentDelete, moveTarget, "")...)
	e.emitMailSync(m.AccountID)
	resp := map[string]any{"ok": true}
	if moved {
		resp["movedTargetPath"] = moveTarget
	}
	return marshalJSON(resp)
}

func (e *Engine) rpcMessagesBatchActions(ctx context.Context, params any) (json.RawMessage, error) {
	var req backend.BatchActionsRequest
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	resp := backend.BatchActionsResponse{
		OK:              true,
		MovedTargetPath: map[string]string{},
	}
	if len(req.Items) == 0 {
		return marshalJSON(resp)
	}

	type batchKey struct {
		accountID  string
		folderPath string
		moveTarget string
		permDel    bool
		markRead   bool
	}
	type accGroup struct {
		acc    config.DirectAccount
		hasAcc bool
		ops    []folderBatchOp
		keys   map[batchKey]int
	}
	groups := map[string]*accGroup{}
	var accOrder []string

	recordErr := func(err error) {
		resp.Failed++
		if resp.FirstError == "" && err != nil {
			resp.FirstError = err.Error()
		}
	}

	p := req.Action
	archiveCreated := map[string]bool{}
	var acts []ActivityEntry
	batch := req.Batch
	if batch == "" && len(req.Items) > 1 {
		batch = randomHex(6)
	}
	defer func() { e.logActivity(ctx, acts...) }()

	// All mails first: settling the queue for one gives others a new ID.
	mails, mailErrs := make([]StoredMessage, len(req.Items)), make([]error, len(req.Items))
	for i, item := range req.Items {
		mails[i], mailErrs[i] = e.store.GetMessageHeader(ctx, item.ID)
	}
	settled := map[string]error{}
	asked := map[string]string{} // the caller's ID by ours
	var queued []localAction
	for i, item := range req.Items {
		m, err := mails[i], mailErrs[i]
		if err != nil {
			recordErr(fmt.Errorf("not_found: message %q", item.ID))
			continue
		}
		if item.ExpectedMessageID != "" && m.MessageID != "" && item.ExpectedMessageID != m.MessageID {
			recordErr(fmt.Errorf("message_changed: message-id mismatch"))
			continue
		}
		queue := p.Queue && e.canQueue() && m.UID > 0
		if !queue {
			if m, err = e.settled(ctx, m, settled); err != nil {
				recordErr(err)
				continue
			}
		}

		var moveTarget string
		permanentDelete := false
		opRead := p.Read
		switch {
		case p.Trash:
			if f, ok := e.store.FindFolderByType(ctx, m.AccountID, "trash"); ok {
				if strings.EqualFold(f.Path, m.FolderPath) {
					permanentDelete = p.Permanent
				} else {
					moveTarget = f.Path
					// Mark trashed emails as read so Trash doesn't accumulate unread badges.
					if opRead == nil {
						readTrue := true
						opRead = &readTrue
					}
				}
			} else {
				recordErr(fmt.Errorf("not_found: kein Papierkorb-Ordner gefunden – bitte in den Kontoeinstellungen prüfen"))
				continue
			}
		case p.Archive:
			if f, ok := e.store.FindFolderByType(ctx, m.AccountID, "archive"); ok {
				moveTarget = f.Path
			} else if f, ok := e.store.FindFolderByIDOrPath(ctx, m.AccountID, "Archive"); ok {
				moveTarget = f.Path
			} else {
				if !archiveCreated[m.AccountID] {
					acc, ok := e.findAccount(m.AccountID)
					if !ok {
						recordErr(fmt.Errorf("not_found: account %q", m.AccountID))
						continue
					}
					if err := e.createFolderIMAP(ctx, acc, "Archive"); err != nil {
						recordErr(fmt.Errorf("Archiv-Ordner anlegen fehlgeschlagen: %w", err))
						continue
					}
					_ = e.store.UpsertFolder(ctx, StoredFolder{
						ID:         FolderID(acc.ID, "Archive"),
						AccountID:  acc.ID,
						Name:       "Archive",
						Path:       "Archive",
						Type:       "archive",
						SpecialUse: []string{"archive"},
					})
					archiveCreated[m.AccountID] = true
				}
				moveTarget = "Archive"
			}
		case p.MoveToFolderID != "":
			if f, ok := e.store.FindFolderByIDOrPath(ctx, m.AccountID, p.MoveToFolderID); ok {
				moveTarget = f.Path
			} else {
				recordErr(fmt.Errorf("not_found: folder %q", p.MoveToFolderID))
				continue
			}
		case p.MoveToPath != "":
			moveTarget = e.resolveTargetFolderPath(ctx, m.AccountID, p.MoveToPath)
		}

		if queue && permanentDelete {
			queue = false
			if m, err = e.settled(ctx, m, settled); err != nil {
				recordErr(err)
				continue
			}
		}
		asked[m.ID] = item.ID
		if queue && opRead == nil && p.Flagged == nil && (moveTarget == "" || strings.EqualFold(moveTarget, m.FolderPath)) {
			resp.OKIDs = append(resp.OKIDs, item.ID) // it is there already
			continue
		}
		if queue {
			queued = append(queued, localAction{m: m, asked: item.ID, read: opRead, flagged: p.Flagged, target: moveTarget})
			continue
		}

		g, ok := groups[m.AccountID]
		if !ok {
			acc, hasAcc := e.findAccount(m.AccountID)
			g = &accGroup{acc: acc, hasAcc: hasAcc, keys: map[batchKey]int{}}
			groups[m.AccountID] = g
			accOrder = append(accOrder, m.AccountID)
		}
		k := batchKey{
			accountID:  m.AccountID,
			folderPath: m.FolderPath,
			moveTarget: moveTarget,
			permDel:    permanentDelete,
			markRead:   opRead != nil && *opRead,
		}
		idx, exists := g.keys[k]
		if !exists {
			idx = len(g.ops)
			g.keys[k] = idx
			g.ops = append(g.ops, folderBatchOp{
				FolderPath:      m.FolderPath,
				Read:            opRead,
				Flagged:         p.Flagged,
				MoveTargetPath:  moveTarget,
				PermanentDelete: permanentDelete,
			})
		}
		g.ops[idx].Messages = append(g.ops[idx].Messages, m)
	}

	if len(queued) > 0 {
		errs, err := e.store.queueActions(ctx, queued)
		synced := map[string]bool{}
		for i, l := range queued {
			if err := cmpErr(err, errs[i]); err != nil {
				recordErr(err)
				continue
			}
			moved := l.target != "" && !strings.EqualFold(l.target, l.m.FolderPath)
			if moved {
				resp.MovedTargetPath[l.asked] = l.target
			}
			resp.OKIDs = append(resp.OKIDs, l.asked)
			acts = append(acts, actionActivities(l.m, p.Read, p.Flagged, p.Trash, p.Archive, moved, false, l.target, batch)...)
			if !synced[l.m.AccountID] {
				synced[l.m.AccountID] = true
				e.emitMailSync(l.m.AccountID)
			}
		}
		e.kickActions()
	}

	for _, accID := range accOrder {
		g := groups[accID]
		// For in-place read/flag batches, update SQLite up front so concurrent UI refreshes
		// don't see stale flags during the IMAP round-trip, rolling back any failed items.
		for _, op := range g.ops {
			moved := op.MoveTargetPath != "" && !strings.EqualFold(op.MoveTargetPath, op.FolderPath)
			if !moved && !op.PermanentDelete && (p.Read != nil || p.Flagged != nil) {
				for _, m := range op.Messages {
					_ = e.store.UpdateMessageLocal(ctx, m.ID, p.Read, p.Flagged)
				}
			}
		}
		var results []batchOpResult
		if g.hasAcc && (p.Read != nil || p.Flagged != nil || p.RemovesFromFolder()) {
			results = e.applyBatchActionsIMAP(ctx, g.acc, g.ops)
		} else {
			results = make([]batchOpResult, len(g.ops))
		}
		anyOK := false
		for i, op := range g.ops {
			res := results[i]
			moved := op.MoveTargetPath != "" && !strings.EqualFold(op.MoveTargetPath, op.FolderPath)
			inPlaceFlags := !moved && !op.PermanentDelete && (p.Read != nil || p.Flagged != nil)
			for _, m := range op.Messages {
				if res.Err != nil && (m.UID == 0 || !res.SucceededUIDs[m.UID]) {
					if inPlaceFlags {
						prevRead, prevFlagged := m.Read, m.Flagged
						_ = e.store.UpdateMessageLocal(ctx, m.ID, &prevRead, &prevFlagged)
					}
					recordErr(res.Err)
					continue
				}
				if moved || op.PermanentDelete {
					_ = e.store.DeleteMessage(ctx, m.ID)
					if moved {
						resp.MovedTargetPath[asked[m.ID]] = op.MoveTargetPath
					}
				} else if !inPlaceFlags {
					_ = e.store.UpdateMessageLocal(ctx, m.ID, p.Read, p.Flagged)
				}
				resp.OKIDs = append(resp.OKIDs, asked[m.ID])
				acts = append(acts, actionActivities(m, p.Read, p.Flagged, p.Trash, p.Archive, moved, op.PermanentDelete, op.MoveTargetPath, batch)...)
				anyOK = true
			}
		}
		if anyOK {
			e.emitMailSync(accID)
		}
	}
	if len(resp.MovedTargetPath) == 0 {
		resp.MovedTargetPath = nil
	}
	return marshalJSON(resp)
}

func (e *Engine) rpcMessagesMarkAllRead(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
		FolderID  string `json:"folderId"`
	}
	_ = decodeParams(params, &p)

	var folders []StoredFolder
	if p.FolderID != "" {
		all, err := e.store.ListFolders(ctx, p.AccountID)
		if err != nil {
			return nil, err
		}
		for _, f := range all {
			if f.ID == p.FolderID || strings.EqualFold(f.Path, strings.TrimPrefix(p.FolderID, "/")) {
				folders = append(folders, f)
				break
			}
		}
		if len(folders) == 0 {
			return nil, fmt.Errorf("not_found: folder %q", p.FolderID)
		}
	} else {
		var err error
		folders, err = e.store.UnreadFolders(ctx, p.AccountID)
		if err != nil {
			return nil, err
		}
	}

	byAcc := map[string][]StoredFolder{}
	var order []string
	for _, f := range folders {
		if _, ok := byAcc[f.AccountID]; !ok {
			order = append(order, f.AccountID)
		}
		byAcc[f.AccountID] = append(byAcc[f.AccountID], f)
	}

	updated := 0
	var firstErr error
	for _, accID := range order {
		flist := byAcc[accID]
		paths := make([]string, 0, len(flist))
		byPath := make(map[string]StoredFolder, len(flist))
		for _, f := range flist {
			paths = append(paths, f.Path)
			byPath[f.Path] = f
		}
		succeededPaths := paths
		if acc, ok := e.findAccount(accID); ok {
			if err := e.settleActions(ctx, accID); err != nil { // or a mail marked unread before would become unread again
				firstErr = cmpErr(firstErr, err)
				continue
			}
			var imapErr error
			succeededPaths, _, imapErr = e.markFoldersReadIMAP(ctx, acc, paths)
			if imapErr != nil && firstErr == nil {
				firstErr = imapErr
			}
		}
		anyLocal := false
		for _, fp := range succeededPaths {
			if f, ok := byPath[fp]; ok {
				n, _ := e.store.MarkFolderReadLocal(ctx, f.ID)
				updated += n
				anyLocal = true
			}
		}
		if anyLocal {
			e.emitMailSync(accID)
		}
	}
	if updated > 0 {
		a := ActivityEntry{Kind: ActivityReadAll, AccountID: p.AccountID, Count: updated}
		if len(folders) == 1 {
			a.AccountID, a.Folder = folders[0].AccountID, folders[0].Path
		}
		e.logActivity(ctx, a)
	}
	if firstErr != nil && updated == 0 {
		return nil, firstErr
	}
	return marshalJSON(map[string]any{"ok": firstErr == nil, "updated": updated})
}

func (e *Engine) rpcMessagesSearchServer(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
		FolderID  string `json:"folderId"`
		Query     string `json:"q"`
		Limit     int    `json:"limit"`
	}
	_ = decodeParams(params, &p)
	q := strings.TrimSpace(p.Query)
	if q == "" {
		return marshalJSON(backend.MessagesPage{Messages: []backend.MessageHeader{}})
	}
	limit := p.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}

	cfg := e.loadConfig()
	var accs []config.DirectAccount
	for _, a := range cfg.Direct.Accounts {
		if !a.Enabled {
			continue
		}
		if p.AccountID != "" && a.ID != p.AccountID {
			continue
		}
		accs = append(accs, a)
	}

	var matched []StoredMessage
	seen := map[string]bool{}
	seenMsgID := map[string]bool{}
	var firstErr error
	for _, acc := range accs {
		if ctx.Err() != nil || len(matched) >= limit {
			break
		}
		allFolders, err := e.store.ListFolders(ctx, acc.ID)
		if err != nil {
			continue
		}
		var targetFolders []StoredFolder
		if p.FolderID != "" {
			for _, f := range allFolders {
				if f.ID == p.FolderID || strings.EqualFold(f.Path, strings.TrimPrefix(p.FolderID, "/")) {
					targetFolders = append(targetFolders, f)
					break
				}
			}
		} else {
			for _, f := range allFolders {
				if f.Type == "trash" || f.Type == "junk" ||
					slices.Contains(f.SpecialUse, "trash") ||
					slices.Contains(f.SpecialUse, "junk") ||
					slices.Contains(f.SpecialUse, "all") {
					continue
				}
				targetFolders = append(targetFolders, f)
			}
			sort.SliceStable(targetFolders, func(i, j int) bool {
				return folderSyncPriority(targetFolders[i]) < folderSyncPriority(targetFolders[j])
			})
		}
		if len(targetFolders) == 0 {
			continue
		}
		found, err := e.searchServerIMAP(ctx, acc, targetFolders, q, limit-len(matched))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, sm := range found {
			if seen[sm.ID] {
				continue
			}
			if mid := strings.Trim(sm.MessageID, "<> "); mid != "" {
				key := sm.AccountID + "\x00" + strings.ToLower(mid)
				if seenMsgID[key] {
					continue
				}
				seenMsgID[key] = true
			}
			seen[sm.ID] = true
			matched = append(matched, sm)
		}
	}
	if len(matched) == 0 && firstErr != nil {
		return nil, firstErr
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].DateUnix > matched[j].DateUnix })

	threadIDs := make([]string, 0, len(matched))
	for _, m := range matched {
		threadIDs = append(threadIDs, m.ThreadID)
	}
	sizes, _ := e.store.ThreadSizes(ctx, threadIDs)
	out := make([]backend.MessageHeader, 0, len(matched))
	for _, m := range matched {
		h := storedToHeader(m, strings.EqualFold(m.FolderPath, "INBOX"))
		h.ThreadCount = sizes[m.ThreadID]
		out = append(out, h)
	}
	return marshalJSON(backend.MessagesPage{
		Messages: out,
		Total:    len(out),
	})
}

func (e *Engine) rpcMessagesUndoMove(ctx context.Context, params any) (json.RawMessage, error) {
	var req backend.UndoMoveRequest
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	byAcc := map[string][]backend.UndoMoveItem{}
	var order []string
	for _, it := range req.Items {
		if it.AccountID == "" {
			continue
		}
		if _, ok := byAcc[it.AccountID]; !ok {
			order = append(order, it.AccountID)
		}
		byAcc[it.AccountID] = append(byAcc[it.AccountID], it)
	}
	var allRestoredIDs []string
	for _, accID := range order {
		acc, ok := e.findAccount(accID)
		if !ok {
			continue
		}
		if req.Queue && e.canQueue() {
			var rest []backend.UndoMoveItem
			for _, it := range byAcc[accID] {
				m, ok := e.undoQueuedMove(ctx, acc, it)
				if !ok {
					rest = append(rest, it)
					continue
				}
				allRestoredIDs = append(allRestoredIDs, cleanMsgID(it.MessageID))
				a := activityFor(ActivityRestore, m)
				a.Folder, a.Target = it.ToFolderPath, it.FromFolderPath
				e.logActivity(ctx, a)
			}
			if len(rest) < len(byAcc[accID]) {
				e.emitMailSync(accID)
				e.kickActions()
			}
			if byAcc[accID] = rest; len(rest) == 0 {
				continue
			}
		} else if err := e.settleActions(ctx, accID); err != nil {
			return nil, err
		}
		restoredIDs, err := e.undoMoveIMAP(ctx, acc, byAcc[accID])
		if err != nil {
			return nil, err
		}
		allRestoredIDs = append(allRestoredIDs, restoredIDs...)
		if len(restoredIDs) > 0 {
			restoredSet := make(map[string]bool, len(restoredIDs))
			for _, mid := range restoredIDs {
				restoredSet[mid] = true
			}
			// Re-sync only the affected folders so restored messages reappear immediately without a slow full-account sync.
			var affected []string
			for _, it := range byAcc[accID] {
				if !restoredSet[cleanMsgID(it.MessageID)] {
					continue
				}
				if it.FromFolderPath != "" {
					affected = append(affected, it.FromFolderPath)
				}
				if it.ToFolderPath != "" {
					affected = append(affected, it.ToFolderPath)
				}
			}
			_ = e.syncSpecificFoldersIMAP(ctx, acc, affected)
			var acts []ActivityEntry
			for _, it := range byAcc[accID] {
				mid := cleanMsgID(it.MessageID)
				if !restoredSet[mid] {
					continue
				}
				a := ActivityEntry{Kind: ActivityRestore, AccountID: accID, MessageID: it.MessageID, Folder: it.ToFolderPath, Target: it.FromFolderPath}
				_ = e.store.readDB().QueryRowContext(ctx, `SELECT id, subject, from_addr FROM messages WHERE message_id IN (?, ?) AND account_id = ? ORDER BY date_unix DESC LIMIT 1`,
					mid, "<"+mid+">", accID).Scan(&a.LocalID, &a.Subject, &a.Peer)
				acts = append(acts, a)
			}
			e.logActivity(ctx, acts...)
		}
	}
	return marshalJSON(backend.UndoMoveResponse{OK: true, Restored: len(allRestoredIDs), RestoredIDs: allRestoredIDs})
}
