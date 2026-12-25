package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

// Host methods of scheduled triage jobs (internal/jobs): which suggested mails are still in an
// inbox, applying suggested actions and undoing a run. They only ever touch inbox mails of
// accounts included in triage, never delete for good and honour read-only mode.

// triagePresence is the state of a mail a suggestion was made for.
type triagePresence struct {
	InInbox bool `json:"inInbox"`
	Unread  bool `json:"unread"`
	Flagged bool `json:"flagged"`
	Snoozed bool `json:"snoozed"`
}

func (e *Engine) triageInboxMessage(ctx context.Context, id string) (StoredMessage, bool) {
	m, err := e.store.GetMessageHeader(ctx, id)
	if err != nil {
		return StoredMessage{}, false
	}
	inbox, ok := e.store.FindFolderByType(ctx, m.AccountID, "inbox")
	if !ok || inbox.ID != m.FolderID {
		return m, false
	}
	return m, true
}

func (e *Engine) rpcHostTriagePresent(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		IDs []string `json:"ids"`
	}
	_ = decodeParams(params, &p)
	out := make(map[string]triagePresence, len(p.IDs))
	if len(p.IDs) == 0 {
		return marshalJSON(map[string]any{"present": out})
	}
	inboxIDs := map[string]bool{}
	if folders, err := e.store.ListFolders(ctx, ""); err == nil {
		for _, f := range folders {
			if f.Type == "inbox" {
				inboxIDs[f.ID] = true
			}
		}
	}
	if len(inboxIDs) == 0 {
		return marshalJSON(map[string]any{"present": out})
	}
	now := time.Now().Unix()
	for start := 0; start < len(p.IDs); start += 400 {
		chunk := p.IDs[start:min(start+400, len(p.IDs))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := e.store.readDB().QueryContext(ctx, `SELECT id, folder_id, read, flagged, snoozed_until FROM messages WHERE id IN (?`+strings.Repeat(`,?`, len(chunk)-1)+`)`, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id, folderID string
			var read, flagged int
			var snoozedUntil int64
			if rows.Scan(&id, &folderID, &read, &flagged, &snoozedUntil) == nil && inboxIDs[folderID] {
				out[id] = triagePresence{InInbox: true, Unread: read == 0, Flagged: flagged != 0, Snoozed: snoozedUntil > now}
			}
		}
		rows.Close()
	}
	return marshalJSON(map[string]any{"present": out})
}

// TriageApplyItem is one suggested action to apply.
type TriageApplyItem struct {
	ID                string `json:"id"`
	ExpectedMessageID string `json:"expectedMessageId,omitempty"`
	Action            string `json:"action"`
	SnoozeUntil       int64  `json:"snoozeUntil,omitempty"` // unix seconds
}

// TriageApplyResult is the outcome of one item, with what undoing it needs.
type TriageApplyResult struct {
	ID         string `json:"id"`
	Action     string `json:"action"`
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
	AccountID  string `json:"accountId,omitempty"`
	MessageID  string `json:"messageId,omitempty"`
	Subject    string `json:"subject,omitempty"`
	From       string `json:"from,omitempty"`
	FromFolder string `json:"fromFolder,omitempty"`
	ToFolder   string `json:"toFolder,omitempty"`
	WasUnread  bool   `json:"wasUnread,omitempty"`
	WasFlagged bool   `json:"wasFlagged,omitempty"`
}

func (e *Engine) rpcHostTriageApply(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		RunID   string            `json:"runId"`
		JobName string            `json:"jobName"`
		Items   []TriageApplyItem `json:"items"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	cfg := e.loadConfig()
	if cfg.Mailbox.ReadOnly {
		return nil, fmt.Errorf("read_only: mailbox is read-only")
	}
	name := strings.TrimSpace(p.JobName)
	if name == "" {
		name = "Triage"
	}
	ctx = WithActivitySource(ctx, ActivityByTriage, name)

	results := make([]TriageApplyResult, 0, len(p.Items))
	groups := map[string][]int{} // action -> indexes into results
	var order []string
	for _, it := range p.Items {
		r := TriageApplyResult{ID: it.ID, Action: it.Action}
		m, inInbox := e.triageInboxMessage(ctx, it.ID)
		switch {
		case m.ID == "":
			r.Error = "not_found"
		case it.ExpectedMessageID != "" && m.MessageID != "" && strings.Trim(it.ExpectedMessageID, "<> ") != strings.Trim(m.MessageID, "<> "):
			r.Error = "message_changed"
		case !inInbox:
			r.Error = "not_in_inbox"
		case !cfg.Mailbox.TriageIncludes(m.AccountID) || !cfg.Mailbox.AccountEnabled(m.AccountID):
			r.Error = "account_not_enabled"
		}
		if m.ID != "" {
			r.AccountID, r.MessageID, r.Subject, r.From = m.AccountID, m.MessageID, m.Subject, m.From
			r.FromFolder, r.WasUnread, r.WasFlagged = m.FolderPath, !m.Read, m.Flagged
		}
		if r.Error == "" {
			switch it.Action {
			case config.TriageActRead, config.TriageActStar, config.TriageActArchive, config.TriageActTrash:
				if _, ok := groups[it.Action]; !ok {
					order = append(order, it.Action)
				}
				groups[it.Action] = append(groups[it.Action], len(results))
			case config.TriageActSnooze:
				if it.SnoozeUntil <= time.Now().Unix() {
					r.Error = "invalid_snooze"
				} else if err := e.SnoozeMessage(ctx, m.ID, it.SnoozeUntil); err != nil {
					r.Error = err.Error()
				} else {
					r.OK = true
				}
			case config.TriageActTodo:
				r.OK = true // the to-do list is the triage board (local); nothing changes in the mailbox
			default:
				r.Error = "unsupported_action"
			}
		}
		results = append(results, r)
	}

	yes := true
	for _, action := range order {
		idx := groups[action]
		req := backend.BatchActionsRequest{Batch: p.RunID}
		switch action {
		case config.TriageActRead:
			req.Action.Read = &yes
		case config.TriageActStar:
			req.Action.Flagged = &yes
		case config.TriageActArchive:
			req.Action.Archive = true
		case config.TriageActTrash:
			// Only inbox mails get here, so this always moves to the trash, never deletes for good.
			req.Action.Trash = true
		}
		for _, i := range idx {
			req.Items = append(req.Items, backend.BatchActionItem{ID: results[i].ID, ExpectedMessageID: results[i].MessageID})
		}
		raw, err := e.rpcMessagesBatchActions(ctx, req)
		var resp backend.BatchActionsResponse
		if err == nil {
			err = json.Unmarshal(raw, &resp)
		}
		okIDs := map[string]bool{}
		for _, id := range resp.OKIDs {
			okIDs[id] = true
		}
		for _, i := range idx {
			r := &results[i]
			if err == nil && okIDs[r.ID] {
				r.OK = true
				r.ToFolder = resp.MovedTargetPath[r.ID]
				continue
			}
			switch {
			case err != nil:
				r.Error = err.Error()
			case resp.FirstError != "":
				r.Error = resp.FirstError
			default:
				r.Error = "failed"
			}
		}
	}
	return marshalJSON(map[string]any{"results": results})
}

// TriageUndoItem is one applied action to take back (from a run's items).
type TriageUndoItem struct {
	LocalID    string `json:"localId"`
	MessageID  string `json:"messageId"`
	AccountID  string `json:"accountId"`
	Action     string `json:"action"`
	FromFolder string `json:"fromFolder"`
	ToFolder   string `json:"toFolder"`
	WasUnread  bool   `json:"wasUnread"`
	WasFlagged bool   `json:"wasFlagged"`
}

func (e *Engine) rpcHostTriageUndo(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		Items []TriageUndoItem `json:"items"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if e.loadConfig().Mailbox.ReadOnly {
		return nil, fmt.Errorf("read_only: mailbox is read-only")
	}
	undone := map[int]bool{}
	var moves []backend.UndoMoveItem
	var moveIdx []int
	no := false
	for i, it := range p.Items {
		switch it.Action {
		case config.TriageActArchive, config.TriageActTrash:
			if it.ToFolder == "" || it.FromFolder == "" || it.MessageID == "" {
				continue
			}
			moves = append(moves, backend.UndoMoveItem{AccountID: it.AccountID, MessageID: strings.Trim(it.MessageID, "<> "),
				FromFolderPath: it.FromFolder, ToFolderPath: it.ToFolder, RestoreUnread: it.WasUnread})
			moveIdx = append(moveIdx, i)
		case config.TriageActRead, config.TriageActStar:
			if (it.Action == config.TriageActRead && !it.WasUnread) || (it.Action == config.TriageActStar && it.WasFlagged) {
				undone[i] = true // nothing changed then
				continue
			}
			m, err := e.store.GetMessageHeader(ctx, it.LocalID)
			if err != nil || (it.MessageID != "" && strings.Trim(m.MessageID, "<> ") != strings.Trim(it.MessageID, "<> ")) {
				continue // gone, or the ID belongs to another mail now
			}
			req := backend.BatchActionsRequest{Items: []backend.BatchActionItem{{ID: m.ID, ExpectedMessageID: m.MessageID}}}
			if it.Action == config.TriageActRead {
				req.Action.Read = &no
			} else {
				req.Action.Flagged = &no
			}
			raw, err := e.rpcMessagesBatchActions(ctx, req)
			var resp backend.BatchActionsResponse
			if err == nil && json.Unmarshal(raw, &resp) == nil && len(resp.OKIDs) == 1 {
				undone[i] = true
			}
		case config.TriageActSnooze:
			m, err := e.store.GetMessageHeader(ctx, it.LocalID)
			if err != nil || (it.MessageID != "" && strings.Trim(m.MessageID, "<> ") != strings.Trim(it.MessageID, "<> ")) {
				continue
			}
			if e.SnoozeMessage(ctx, it.LocalID, 0) == nil {
				undone[i] = true
			}
		case config.TriageActTodo:
			undone[i] = true // the jobs runner takes it off the board
		}
	}
	if len(moves) > 0 {
		raw, err := e.rpcMessagesUndoMove(ctx, backend.UndoMoveRequest{Items: moves})
		var resp backend.UndoMoveResponse
		if err == nil && json.Unmarshal(raw, &resp) == nil && resp.Restored > 0 {
			if len(resp.RestoredIDs) > 0 {
				restoredSet := make(map[string]bool, len(resp.RestoredIDs))
				for _, mid := range resp.RestoredIDs {
					restoredSet[cleanMsgID(mid)] = true
				}
				for k, i := range moveIdx {
					if restoredSet[cleanMsgID(moves[k].MessageID)] {
						undone[i] = true
					}
				}
			} else if resp.Restored >= len(moves) {
				for _, i := range moveIdx {
					undone[i] = true
				}
			}
		}
	}
	out := make([]bool, len(p.Items))
	for i := range p.Items {
		out[i] = undone[i]
	}
	return marshalJSON(map[string]any{"undone": out})
}

// markTriageProtections fills the fields a scheduled job reads before it acts on its own: the
// sender is a contact or someone the owner wrote to, or the owner wrote in the thread.
func (e *Engine) markTriageProtections(ctx context.Context, msgs []triage.MessageInput) {
	if len(msgs) == 0 {
		return
	}
	own := map[string]bool{}
	for _, a := range e.ownEmailAddresses("") {
		own[a] = true
	}
	known := e.knownCorrespondents(ctx)
	threads := map[string]bool{}
	for _, m := range msgs {
		if m.ThreadID != "" {
			threads[m.ThreadID] = true
		}
	}
	ownThreads := e.threadsWithSender(ctx, threads, own)
	for i := range msgs {
		addr := bareAddress(msgs[i].From)
		msgs[i].KnownSender = addr != "" && known[addr] && !own[addr]
		msgs[i].OwnThread = msgs[i].ThreadID != "" && ownThreads[msgs[i].ThreadID]
	}
}

func bareAddress(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if a, err := mail.ParseAddress(raw); err == nil {
		return strings.ToLower(a.Address)
	}
	if i, j := strings.LastIndex(raw, "<"), strings.LastIndex(raw, ">"); i >= 0 && j > i {
		raw = raw[i+1 : j]
	}
	raw = strings.ToLower(strings.TrimSpace(raw))
	if !strings.Contains(raw, "@") {
		return ""
	}
	return raw
}

// knownCorrespondents are the addresses in the contacts and those the owner sent mail to.
func (e *Engine) knownCorrespondents(ctx context.Context) map[string]bool {
	known := map[string]bool{}
	if cs, err := e.store.ListAllContacts(ctx); err == nil {
		for _, c := range cs {
			for _, a := range []string{c.Email, c.SecondEmail} {
				if a = bareAddress(a); a != "" {
					known[a] = true
				}
			}
		}
	}
	rows, err := e.store.readDB().QueryContext(ctx, `SELECT m.to_json, m.cc_json FROM messages m LEFT JOIN folders f ON f.id = m.folder_id
		WHERE f.type = 'sent' OR lower(m.folder_path) IN ('sent', 'gesendet', 'sent items', 'sent messages', 'sent mail', 'gesendete', 'gesendete objekte', 'gesendete elemente')
		ORDER BY m.date_unix DESC LIMIT 3000`)
	if err != nil {
		return known
	}
	defer rows.Close()
	for rows.Next() {
		var toJSON, ccJSON string
		if rows.Scan(&toJSON, &ccJSON) != nil {
			continue
		}
		for _, raw := range []string{toJSON, ccJSON} {
			var list []string
			if json.Unmarshal([]byte(raw), &list) != nil {
				continue
			}
			for _, a := range list {
				if a = bareAddress(a); a != "" {
					known[a] = true
				}
			}
		}
	}
	return known
}

// threadsWithSender returns the threads of ids in which one of senders wrote.
func (e *Engine) threadsWithSender(ctx context.Context, ids map[string]bool, senders map[string]bool) map[string]bool {
	out := map[string]bool{}
	if len(ids) == 0 || len(senders) == 0 {
		return out
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	for start := 0; start < len(list); start += 400 {
		chunk := list[start:min(start+400, len(list))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := e.store.readDB().QueryContext(ctx, `SELECT thread_id, from_addr FROM messages WHERE thread_id IN (?`+strings.Repeat(`,?`, len(chunk)-1)+`)`, args...)
		if err != nil {
			continue
		}
		for rows.Next() {
			var tid, from string
			if rows.Scan(&tid, &from) == nil && senders[bareAddress(from)] {
				out[tid] = true
			}
		}
		rows.Close()
	}
	return out
}
