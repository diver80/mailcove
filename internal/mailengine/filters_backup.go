package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/uniqueid"
)

// ExportFilters returns all filter rules for a backup file, in their order.
func (e *Engine) ExportFilters(ctx context.Context) ([]backend.BackupFilter, error) {
	filters, err := e.store.ListFilters(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make([]backend.BackupFilter, 0, len(filters))
	for _, f := range filters {
		out = append(out, backend.BackupFilter{ID: f.ID, AccountID: f.AccountID, Name: f.Name, Enabled: f.Enabled, MatchAll: f.MatchAll, Conditions: f.Conditions, Actions: f.Actions})
	}
	return out, nil
}

// ImportFilters adds the rules of a backup file after the account's own (blocked senders before
// them) and returns how many are new. A rule that is there – the same rule, also renamed or changed
// since, or another one that does the same – stays as it is.
func (e *Engine) ImportFilters(ctx context.Context, filters []backend.BackupFilter) (int, error) {
	e.store.blockMu.Lock()
	defer e.store.blockMu.Unlock()
	existing, err := e.store.ListFilters(ctx, "")
	if err != nil {
		return 0, err
	}
	ids, names, last, first := map[string]bool{}, map[string]bool{}, map[string]int{}, map[string]int{}
	key := func(account, name string) string { return account + "\x00" + strings.ToLower(name) }
	for _, f := range existing {
		ids[f.ID], names[key(f.AccountID, f.Name)] = true, true
		last[f.AccountID] = max(last[f.AccountID], f.Position)
		first[f.AccountID] = min(first[f.AccountID], f.Position)
	}
	tx, err := e.store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	added := 0
next:
	for _, f := range filters {
		if _, ok := e.findAccount(f.AccountID); !ok || strings.TrimSpace(f.Name) == "" || ids[f.ID] {
			continue
		}
		for _, o := range existing {
			if o.AccountID == f.AccountID && o.MatchAll == f.MatchAll && reflect.DeepEqual(o.Conditions, f.Conditions) && reflect.DeepEqual(o.Actions, f.Actions) {
				continue next
			}
		}
		if !strings.HasPrefix(f.ID, "flt-") {
			f.ID = uniqueid.New("flt-")
		}
		name := f.Name
		for i := 2; names[key(f.AccountID, name)]; i++ {
			name = fmt.Sprintf("%s (%d)", f.Name, i)
		}
		cj, err := json.Marshal(f.Conditions)
		if err != nil {
			return 0, err
		}
		aj, err := json.Marshal(f.Actions)
		if err != nil {
			return 0, err
		}
		var pos int
		if strings.HasPrefix(f.ID, blockedFilterID) {
			// No other rule files the mail elsewhere before.
			first[f.AccountID]--
			pos = first[f.AccountID]
		} else {
			last[f.AccountID]++
			pos = last[f.AccountID]
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO filters(id, account_id, name, enabled, match_all, conditions_json, actions_json, position) VALUES(?,?,?,?,?,?,?,?)`,
			f.ID, f.AccountID, name, boolInt(f.Enabled), boolInt(f.MatchAll), string(cj), string(aj), pos); err != nil {
			return 0, err
		}
		ids[f.ID], names[key(f.AccountID, name)] = true, true
		added++
	}
	return added, tx.Commit()
}
