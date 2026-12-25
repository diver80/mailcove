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

// ImportFilters adds the rules of a backup file after the account's own and returns how many are
// new. A rule that is there stays as it is, also when it was renamed or changed since.
func (e *Engine) ImportFilters(ctx context.Context, filters []backend.BackupFilter) (int, error) {
	e.store.blockMu.Lock()
	defer e.store.blockMu.Unlock()
	existing, err := e.store.ListFilters(ctx, "")
	if err != nil {
		return 0, err
	}
	ids, names, last := map[string]bool{}, map[string]bool{}, map[string]int{}
	key := func(account, name string) string { return account + "\x00" + strings.ToLower(name) }
	for _, f := range existing {
		ids[f.ID], names[key(f.AccountID, f.Name)] = true, true
		last[f.AccountID] = max(last[f.AccountID], f.Position)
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
		last[f.AccountID]++
		if _, err := tx.ExecContext(ctx, `INSERT INTO filters(id, account_id, name, enabled, match_all, conditions_json, actions_json, position) VALUES(?,?,?,?,?,?,?,?)`,
			f.ID, f.AccountID, name, boolInt(f.Enabled), boolInt(f.MatchAll), string(cj), string(aj), last[f.AccountID]); err != nil {
			return 0, err
		}
		ids[f.ID], names[key(f.AccountID, name)] = true, true
		added++
	}
	return added, tx.Commit()
}
