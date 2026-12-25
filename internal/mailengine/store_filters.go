package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/uniqueid"
)

// --- Filters ---

func (s *Store) ListFilters(ctx context.Context, accountID string) ([]StoredFilter, error) {
	q := `SELECT id, account_id, name, enabled, match_all, conditions_json, actions_json, position FROM filters`
	var args []any
	if accountID != "" {
		q += ` WHERE account_id = ?`
		args = append(args, accountID)
	}
	q += ` ORDER BY position ASC, lower(name) ASC`
	rows, err := s.readDB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredFilter
	for rows.Next() {
		var f StoredFilter
		var en, ma int
		var cj, aj string
		if err := rows.Scan(&f.ID, &f.AccountID, &f.Name, &en, &ma, &cj, &aj, &f.Position); err != nil {
			return nil, err
		}
		f.Enabled = en != 0
		f.MatchAll = ma != 0
		_ = json.Unmarshal([]byte(cj), &f.Conditions)
		_ = json.Unmarshal([]byte(aj), &f.Actions)
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) UpsertFilter(ctx context.Context, req backend.FilterUpsertRequest) (StoredFilter, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return StoredFilter{}, err
	}
	defer func() { _ = tx.Rollback() }()

	listInTx := func() ([]StoredFilter, error) {
		rows, qerr := tx.QueryContext(ctx, `
			SELECT id, account_id, name, enabled, match_all, conditions_json, actions_json, position
			FROM filters WHERE account_id=? ORDER BY position ASC, name ASC`, req.AccountID)
		if qerr != nil {
			return nil, qerr
		}
		defer rows.Close()
		var out []StoredFilter
		for rows.Next() {
			var f StoredFilter
			var en, ma int
			var cj, aj string
			if serr := rows.Scan(&f.ID, &f.AccountID, &f.Name, &en, &ma, &cj, &aj, &f.Position); serr != nil {
				return nil, serr
			}
			f.Enabled = en != 0
			f.MatchAll = ma != 0
			_ = json.Unmarshal([]byte(cj), &f.Conditions)
			_ = json.Unmarshal([]byte(aj), &f.Actions)
			out = append(out, f)
		}
		return out, rows.Err()
	}

	existing, err := listInTx()
	if err != nil {
		return StoredFilter{}, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "MailCove Filter"
	}
	switch req.Mode {
	case "toggle":
		target := strings.TrimSpace(req.ExistingName)
		if target == "" {
			target = name
		}
		for _, f := range existing {
			if strings.EqualFold(f.Name, target) {
				f.Enabled = req.Enabled
				if _, err := tx.ExecContext(ctx, `UPDATE filters SET enabled=? WHERE id=?`, boolInt(f.Enabled), f.ID); err != nil {
					return StoredFilter{}, err
				}
				return f, tx.Commit()
			}
		}
		return StoredFilter{}, fmt.Errorf("not_found: filter %q", target)
	case "replace", "update":
		target := strings.TrimSpace(req.ExistingName)
		if target == "" {
			target = name
		}
		for _, f := range existing {
			if strings.EqualFold(f.Name, target) {
				// Prevent colliding with another filter's name on rename.
				if !strings.EqualFold(f.Name, name) {
					for _, other := range existing {
						if other.ID != f.ID && strings.EqualFold(other.Name, name) {
							return StoredFilter{}, fmt.Errorf("eine Filterregel mit dem Namen %q existiert bereits in diesem Konto", name)
						}
					}
				}
				f.Name = name
				f.Enabled = req.Enabled
				f.MatchAll = req.MatchAll
				f.Conditions = req.Conditions
				f.Actions = req.Actions
				cj, _ := json.Marshal(f.Conditions)
				aj, _ := json.Marshal(f.Actions)
				if _, err := tx.ExecContext(ctx, `UPDATE filters SET name=?, enabled=?, match_all=?, conditions_json=?, actions_json=? WHERE id=?`,
					f.Name, boolInt(f.Enabled), boolInt(f.MatchAll), string(cj), string(aj), f.ID); err != nil {
					return StoredFilter{}, err
				}
				return f, tx.Commit()
			}
		}
	case "append_conditions":
		target := strings.TrimSpace(req.ExistingName)
		if target == "" {
			target = name
		}
		for _, f := range existing {
			if strings.EqualFold(f.Name, target) {
				for _, c := range req.Conditions {
					if !slices.Contains(f.Conditions, c) {
						f.Conditions = append(f.Conditions, c)
					}
				}
				cj, _ := json.Marshal(f.Conditions)
				if _, err := tx.ExecContext(ctx, `UPDATE filters SET conditions_json=? WHERE id=?`, string(cj), f.ID); err != nil {
					return StoredFilter{}, err
				}
				return f, tx.Commit()
			}
		}
	}

	// Default "create": ensure unique name per account.
	used := map[string]bool{}
	maxPos := 0
	for _, f := range existing {
		used[strings.ToLower(f.Name)] = true
		if f.Position >= maxPos {
			maxPos = f.Position + 1
		}
	}
	base := name
	for i := 2; used[strings.ToLower(name)]; i++ {
		name = fmt.Sprintf("%s (%d)", base, i)
	}
	f := StoredFilter{
		ID:         uniqueid.New("flt-"),
		AccountID:  req.AccountID,
		Name:       name,
		Enabled:    req.Enabled,
		MatchAll:   req.MatchAll,
		Conditions: req.Conditions,
		Actions:    req.Actions,
		Position:   maxPos,
	}
	cj, _ := json.Marshal(f.Conditions)
	aj, _ := json.Marshal(f.Actions)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO filters(id, account_id, name, enabled, match_all, conditions_json, actions_json, position)
		VALUES(?,?,?,?,?,?,?,?)`,
		f.ID, f.AccountID, f.Name, boolInt(f.Enabled), boolInt(f.MatchAll), string(cj), string(aj), f.Position,
	); err != nil {
		return StoredFilter{}, err
	}
	return f, tx.Commit()
}

func (s *Store) DeleteFilter(ctx context.Context, accountID, name string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM filters WHERE account_id=? AND lower(name)=lower(?)`, accountID, name)
	return err
}

// ReorderFilter moves the named rule one step earlier (delta < 0) or later (delta > 0) for its account.
func (s *Store) ReorderFilter(ctx context.Context, accountID, name string, delta int) error {
	if delta == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `
		SELECT id, name FROM filters WHERE account_id=? ORDER BY position ASC, name ASC`, accountID)
	if err != nil {
		return err
	}
	type item struct{ id, name string }
	var list []item
	for rows.Next() {
		var it item
		if serr := rows.Scan(&it.id, &it.name); serr != nil {
			_ = rows.Close()
			return serr
		}
		list = append(list, it)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	idx := -1
	for i, f := range list {
		if strings.EqualFold(f.name, name) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("not_found: filter %q", name)
	}
	target := idx - 1
	if delta > 0 {
		target = idx + 1
	}
	if target < 0 || target >= len(list) {
		return nil
	}
	list[idx], list[target] = list[target], list[idx]
	for pos, f := range list {
		if _, uerr := tx.ExecContext(ctx, `UPDATE filters SET position=? WHERE id=?`, pos, f.id); uerr != nil {
			return uerr
		}
	}
	return tx.Commit()
}
