package mailengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/triage"
	"github.com/diver80/mailcove/internal/uniqueid"
)

// Muted conversations and blocked senders. Muting is local only: new mails of a muted conversation
// stay in the inbox, but out of Focus and without a notification. Blocking a sender is a filter
// rule that moves later mails to the trash.

// inMutedThread is true for mails (messages m) of muted conversations.
const inMutedThread = `m.thread_id IN (SELECT thread_id FROM muted_threads)`

// SetThreadsMuted mutes or unmutes the conversations of the mails ids and returns the mails whose
// conversation changed.
func (s *Store) SetThreadsMuted(ctx context.Context, ids []string, muted bool) ([]StoredMessage, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var changed []StoredMessage
	touched := map[string]bool{}
	for _, id := range ids {
		m := StoredMessage{ID: id}
		if err := tx.QueryRowContext(ctx, `SELECT thread_id, account_id FROM messages WHERE id=?`, id).Scan(&m.ThreadID, &m.AccountID); err != nil || m.ThreadID == "" {
			continue // gone meanwhile
		}
		if !touched[m.ThreadID] {
			var n int64
			if muted {
				res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO muted_threads(thread_id, muted_at) VALUES(?, ?)`, m.ThreadID, time.Now().Unix())
				if err != nil {
					return nil, err
				}
				n, _ = res.RowsAffected()
			} else {
				res, err := tx.ExecContext(ctx, `DELETE FROM muted_threads WHERE thread_id=?`, m.ThreadID)
				if err != nil {
					return nil, err
				}
				n, _ = res.RowsAffected()
			}
			if n == 0 {
				continue
			}
			touched[m.ThreadID] = true
		}
		changed = append(changed, m)
	}
	return changed, tx.Commit()
}

// MutedMessages tells which of the mails ids belong to a muted conversation.
func (s *Store) MutedMessages(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for chunk := range slices.Chunk(ids, 500) {
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := s.readDB().QueryContext(ctx, `SELECT m.id FROM messages m WHERE m.id IN (?`+strings.Repeat(",?", len(chunk)-1)+`) AND `+inMutedThread, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (e *Engine) mutedMessages(ctx context.Context, msgs []StoredMessage) map[string]bool {
	if len(msgs) == 0 {
		return nil
	}
	ids := make([]string, len(msgs))
	for i, m := range msgs {
		ids[i] = m.ID
	}
	muted, _ := e.store.MutedMessages(ctx, ids)
	return muted
}

// rpcMessagesMute returns the mails whose conversation was changed, for Undo.
func (e *Engine) rpcMessagesMute(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		IDs   []string `json:"ids"`
		Muted bool     `json:"muted"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	changed, err := e.store.SetThreadsMuted(ctx, p.IDs, p.Muted)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(changed))
	accounts := map[string]bool{}
	for _, m := range changed {
		ids = append(ids, m.ID)
		accounts[m.AccountID] = true
	}
	for acc := range accounts {
		e.emitMailSync(acc)
	}
	return marshalJSON(map[string]any{"ids": ids})
}

// blockedFilterID starts the IDs of the rules that hold blocked senders: they are found again
// after a new name.
const blockedFilterID = "flt-blocked-"

// isBlockRule reports whether f still does nothing but move the mails of single senders to the
// trash. One the user made into something else is theirs: taking a sender out of "from X and subject
// Y" would leave a rule for everybody's mail about Y.
func isBlockRule(f StoredFilter, trashPath string) bool {
	return strings.HasPrefix(f.ID, blockedFilterID) && f.Enabled && !f.MatchAll &&
		len(f.Actions) == 1 && f.Actions[0].Type == "moveToFolder" && f.Actions[0].TargetFolderPath == trashPath &&
		!slices.ContainsFunc(f.Conditions, func(c triage.NativeCondition) bool {
			return c != triage.NativeCondition{Field: "from", Op: "is", Value: c.Value}
		})
}

func blocksSender(f StoredFilter, addr, trashPath string) bool {
	return isBlockRule(f, trashPath) && slices.ContainsFunc(f.Conditions, func(c triage.NativeCondition) bool { return isBlockCondition(c, addr) })
}

func isBlockCondition(c triage.NativeCondition, addr string) bool {
	return strings.EqualFold(strings.TrimSpace(c.Value), addr)
}

// SenderBlocked reports whether a rule of blocked senders has the address.
func (s *Store) SenderBlocked(ctx context.Context, accountID, addr string) bool {
	filters, err := s.ListFilters(ctx, accountID)
	trash := s.trashPath(ctx, accountID)
	return err == nil && addr != "" && slices.ContainsFunc(filters, func(f StoredFilter) bool { return blocksSender(f, addr, trash) })
}

func (s *Store) trashPath(ctx context.Context, accountID string) string {
	if f, ok := s.FindFolderByType(ctx, accountID, "trash"); ok {
		return f.Path
	}
	return "Trash"
}

// SetSenderBlocked adds addr to the account's rule of blocked senders, made as the first rule under
// name when there is none, or takes it out. It reports whether anything changed.
func (s *Store) SetSenderBlocked(ctx context.Context, accountID, addr, name string, blocked bool) (bool, error) {
	trashPath := s.trashPath(ctx, accountID)
	s.blockMu.Lock()
	defer s.blockMu.Unlock()
	filters, err := s.ListFilters(ctx, accountID)
	if err != nil {
		return false, err
	}
	setConditions := func(f StoredFilter, conds []triage.NativeCondition) error {
		cj, err := json.Marshal(conds)
		if err != nil {
			return err
		}
		_, err = s.db.ExecContext(ctx, `UPDATE filters SET conditions_json=? WHERE id=?`, string(cj), f.ID)
		return err
	}
	if !blocked {
		changed := false
		for _, f := range filters {
			if !blocksSender(f, addr, trashPath) {
				continue
			}
			left := slices.DeleteFunc(slices.Clone(f.Conditions), func(c triage.NativeCondition) bool { return isBlockCondition(c, addr) })
			if len(left) == 0 {
				_, err = s.db.ExecContext(ctx, `DELETE FROM filters WHERE id=?`, f.ID)
			} else {
				err = setConditions(f, left)
			}
			if err != nil {
				return changed, err
			}
			changed = true
		}
		return changed, nil
	}
	if slices.ContainsFunc(filters, func(f StoredFilter) bool { return blocksSender(f, addr, trashPath) }) {
		return false, nil
	}
	cond := triage.NativeCondition{Field: "from", Op: "is", Value: addr}
	for _, f := range filters {
		if isBlockRule(f, trashPath) {
			return true, setConditions(f, append(f.Conditions, cond))
		}
	}
	saved, err := s.UpsertFilter(ctx, backend.FilterUpsertRequest{
		Mode: "create", AccountID: accountID, Name: name, Enabled: true,
		Conditions: []triage.NativeCondition{cond},
		Actions:    []backend.FilterActionSpec{{Type: "moveToFolder", TargetFolderPath: trashPath}},
	})
	if err != nil {
		return false, err
	}
	// First, so that no other rule files the mail elsewhere before.
	first := 0
	for _, f := range filters {
		first = min(first, f.Position-1)
	}
	_, err = s.db.ExecContext(ctx, `UPDATE filters SET id=?, position=? WHERE id=?`, uniqueid.New(blockedFilterID), first, saved.ID)
	return true, err
}

func (e *Engine) rpcSendersBlock(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
		Sender    string `json:"sender"`
		RuleName  string `json:"ruleName"`
		Blocked   bool   `json:"blocked"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	acc, ok := e.findAccount(p.AccountID)
	if !ok {
		return nil, fmt.Errorf("not_found: account %q", p.AccountID)
	}
	addr := triage.SenderAddress(p.Sender)
	if addr == "" {
		return nil, errors.New("invalid_params: the email names no sender address")
	}
	if p.Blocked && slices.Contains(e.ownEmailAddresses(""), addr) {
		return nil, errors.New("invalid_params: this is one of your own addresses")
	}
	changed, err := e.store.SetSenderBlocked(ctx, acc.ID, addr, p.RuleName, p.Blocked)
	if err != nil {
		return nil, err
	}
	return marshalJSON(map[string]any{"changed": changed})
}
