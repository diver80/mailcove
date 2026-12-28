package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/triage"
)

// --- Contacts RPCs ---

func (e *Engine) rpcContactsSearch(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		Query string `json:"q"`
	}
	_ = decodeParams(params, &p)
	contacts, err := e.store.SearchContacts(ctx, p.Query)
	if err != nil {
		return nil, err
	}
	if contacts == nil {
		contacts = []backend.ContactRecord{}
	}
	books := []backend.AddressBook{{
		ID:       LocalAddressBookID,
		Name:     LocalAddressBookName,
		ReadOnly: false,
		Type:     "local",
	}}
	cfg := e.loadConfig()
	for _, cd := range cfg.Direct.CardDAVAccounts {
		if !cd.Enabled {
			continue
		}
		books = append(books, backend.AddressBook{
			ID:       "carddav:" + cd.ID,
			Name:     cd.Name,
			ReadOnly: false,
			Type:     "carddav",
		})
	}
	return marshalJSON(backend.ContactsSearchResponse{
		Supported:    true,
		AddressBooks: books,
		Contacts:     contacts,
	})
}

func (e *Engine) rpcContactsUpsert(ctx context.Context, params any) (json.RawMessage, error) {
	var req backend.ContactUpsertRequest
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	if isAndroidContact(req.ContactID, req.AddressBookID) || isAndroidContact(req.Contact.ID, req.Contact.AddressBookID) {
		return nil, errAndroidContactReadOnly
	}
	rec, action, err := e.store.UpsertContact(ctx, req)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(rec.AddressBookID, "carddav:") {
		if derr := e.pushCardDAVContact(ctx, rec); derr != nil {
			return nil, derr
		}
	}
	return marshalJSON(backend.ContactUpsertResponse{
		OK:      true,
		Action:  action,
		Contact: rec,
	})
}

// --- Filter RPCs ---

func (e *Engine) rpcFiltersList(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
	}
	_ = decodeParams(params, &p)
	stored, err := e.store.ListFilters(ctx, p.AccountID)
	if err != nil {
		return nil, err
	}
	out := make([]triage.NativeFilter, 0, len(stored))
	for _, f := range stored {
		out = append(out, storedFilterToNative(f))
	}
	return marshalJSON(backend.FilterListResponse{
		Supported: true,
		Filters:   out,
	})
}

func (e *Engine) rpcFiltersUpsert(ctx context.Context, params any) (json.RawMessage, error) {
	var req backend.FilterUpsertRequest
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	saved, err := e.store.UpsertFilter(ctx, req)
	if err != nil {
		return nil, err
	}
	return marshalJSON(backend.FilterUpsertResponse{
		OK:     true,
		Filter: storedFilterToNative(saved),
	})
}

func (e *Engine) rpcFiltersRun(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID   string   `json:"accountId"`
		FilterNames []string `json:"filterNames"`
	}
	_ = decodeParams(params, &p)
	acc, ok := e.findAccount(p.AccountID)
	if !ok {
		return nil, fmt.Errorf("not_found: account %q", p.AccountID)
	}
	if err := e.settleActions(ctx, acc.ID); err != nil {
		return nil, err
	}
	allFolders, err := e.store.listFoldersMeta(ctx, acc.ID)
	if err != nil {
		return nil, err
	}
	var sourceFolders []StoredFolder
	for _, f := range allFolders {
		if isFilterSourceFolder(f) {
			sourceFolders = append(sourceFolders, f)
		}
	}
	if len(sourceFolders) == 0 {
		return marshalJSON(backend.FilterRunResponse{OK: true, Executed: 0})
	}
	filters, err := e.store.ListFilters(ctx, acc.ID)
	if err != nil {
		return nil, err
	}
	nameSet := map[string]bool{}
	for _, n := range p.FilterNames {
		nameSet[strings.ToLower(strings.TrimSpace(n))] = true
	}
	type fltKey struct {
		folderPath  string
		read        bool
		flagged     bool
		copyTargets string
		moveTarget  string
		permDel     bool
	}
	var ops []folderBatchOp
	opIdx := map[fltKey]int{}
	ruleOf := map[string]string{} // the first rule that matched each mail, for the activity log
	junkFolderPath := ""
	if jf, ok := e.store.FindFolderByType(ctx, acc.ID, "junk"); ok {
		junkFolderPath = jf.Path
	} else {
		junkFolderPath = e.resolveTargetFolderPath(ctx, acc.ID, "Junk")
	}

	const filterRunPageSize = 500
	const filterRunMaxPerFolder = 10000
	for _, sf := range sourceFolders {
		for offset := 0; offset < filterRunMaxPerFolder; offset += filterRunPageSize {
			msgs, _, merr := e.store.ListMessages(ctx, MessageQuery{
				AccountID: acc.ID,
				FolderID:  sf.ID,
				Limit:     filterRunPageSize,
				Offset:    offset,
				NoTotal:   true,
			})
			if merr != nil {
				return nil, merr
			}
			if len(msgs) == 0 {
				break
			}
			for _, m := range msgs {
				var readSet, flagSet bool
				var copyTargets []string
				copySeen := map[string]bool{}
				var moveTarget string
				var permDel bool
				matchedAny := false
				for _, flt := range filters {
					if !flt.Enabled {
						continue
					}
					if len(nameSet) > 0 && !nameSet[strings.ToLower(flt.Name)] {
						continue
					}
					if !matchFilterAgainstMessage(flt, m) {
						continue
					}
					if ruleOf[m.ID] == "" {
						ruleOf[m.ID] = flt.Name
					}
					stop := false
					for _, act := range flt.Actions {
						switch act.Type {
						case "markRead":
							readSet = true
							matchedAny = true
						case "addStar":
							flagSet = true
							matchedAny = true
						case "copyToFolder":
							ct := e.resolveTargetFolderPath(ctx, acc.ID, act.TargetFolderPath)
							if ct != "" && !strings.EqualFold(ct, m.FolderPath) {
								low := strings.ToLower(ct)
								if !copySeen[low] {
									copySeen[low] = true
									copyTargets = append(copyTargets, ct)
								}
								matchedAny = true
							}
						case "junk":
							if junkFolderPath != "" {
								moveTarget = junkFolderPath
								readSet = true
								matchedAny = true
								stop = true
							}
						case "moveToFolder":
							moveTarget = e.resolveTargetFolderPath(ctx, acc.ID, act.TargetFolderPath)
							if tf, ok := e.store.FindFolderByType(ctx, acc.ID, "trash"); ok && strings.EqualFold(moveTarget, tf.Path) {
								readSet = true
							}
							matchedAny = true
							stop = true
						case "delete":
							permDel = true
							matchedAny = true
							stop = true
						case "stopExecution":
							stop = true
						}
						if stop {
							break
						}
					}
					if stop {
						break
					}
				}
				copied := len(copyTargets) > 0
				moved := moveTarget != "" && !strings.EqualFold(moveTarget, m.FolderPath)
				if !matchedAny || (!readSet && !flagSet && !copied && !moved && !permDel) {
					continue
				}
				// Skip no-op read/flag updates when message is not moving/copying/deleting and already has those flags.
				if !copied && !moved && !permDel && (!readSet || m.Read) && (!flagSet || m.Flagged) {
					continue
				}
				k := fltKey{
					folderPath:  m.FolderPath,
					read:        readSet,
					flagged:     flagSet,
					copyTargets: strings.Join(copyTargets, "\x00"),
					moveTarget:  moveTarget,
					permDel:     permDel,
				}
				idx, ok := opIdx[k]
				if !ok {
					idx = len(ops)
					opIdx[k] = idx
					var rPtr, fPtr *bool
					if readSet {
						t := true
						rPtr = &t
					}
					if flagSet {
						t := true
						fPtr = &t
					}
					ops = append(ops, folderBatchOp{
						FolderPath:      m.FolderPath,
						Read:            rPtr,
						Flagged:         fPtr,
						CopyTargetPaths: copyTargets,
						MoveTargetPath:  moveTarget,
						PermanentDelete: permDel,
					})
				}
				ops[idx].Messages = append(ops[idx].Messages, m)
			}
			if len(msgs) < filterRunPageSize {
				break
			}
		}
	}

	executed := 0
	var firstErr error
	var ruleActs []ActivityEntry
	defer func() { e.logActivity(ctx, ruleActs...) }()
	if len(ops) > 0 {
		results := e.applyBatchActionsIMAP(ctx, acc, ops)
		for i, op := range ops {
			res := results[i]
			if res.Err != nil && firstErr == nil {
				firstErr = res.Err
			}
			moved := op.MoveTargetPath != "" && !strings.EqualFold(op.MoveTargetPath, op.FolderPath)
			for _, m := range op.Messages {
				if res.Err != nil && (m.UID == 0 || !res.SucceededUIDs[m.UID]) {
					continue
				}
				if moved || op.PermanentDelete {
					_ = e.store.DeleteMessage(ctx, m.ID)
				} else {
					_ = e.store.UpdateMessageLocal(ctx, m.ID, op.Read, op.Flagged)
				}
				for _, a := range actionActivities(m, op.Read, op.Flagged, false, false, moved, op.PermanentDelete, op.MoveTargetPath, "") {
					if moved && strings.EqualFold(op.MoveTargetPath, junkFolderPath) {
						a.Kind = ActivitySpam
					}
					a.Source, a.SourceName = ActivityByRule, ruleOf[m.ID]
					ruleActs = append(ruleActs, a)
				}
				executed++
			}
		}
	}
	if executed > 0 {
		e.emitMailSync(acc.ID)
	}
	if executed == 0 && firstErr != nil {
		return nil, firstErr
	}
	return marshalJSON(backend.FilterRunResponse{OK: true, Executed: executed})
}

func storedFilterToNative(f StoredFilter) triage.NativeFilter {
	nf := triage.NativeFilter{
		Name:       f.Name,
		AccountID:  f.AccountID,
		Index:      f.Position,
		Enabled:    f.Enabled,
		MatchAll:   f.MatchAll,
		Conditions: f.Conditions,
		Actions:    make([]triage.NativeAction, 0, len(f.Actions)),
	}
	for _, a := range f.Actions {
		nf.Actions = append(nf.Actions, triage.NativeAction{
			Type:             a.Type,
			TargetFolderPath: a.TargetFolderPath,
			TargetFolderURI:  a.TargetFolderURI,
		})
	}
	return nf
}

// DeleteFilter removes a local OmaThunder rule by account and name.
func (e *Engine) DeleteFilter(ctx context.Context, accountID, name string) error {
	return e.store.DeleteFilter(ctx, accountID, name)
}

// ToggleFilter enables or disables a local MailCove rule.
func (e *Engine) ToggleFilter(ctx context.Context, accountID, name string, enabled bool) error {
	_, err := e.store.UpsertFilter(ctx, backend.FilterUpsertRequest{
		Mode:         "toggle",
		AccountID:    accountID,
		Name:         name,
		ExistingName: name,
		Enabled:      enabled,
	})
	return err
}

// MoveFilter shifts a rule's evaluation priority earlier (delta < 0) or later (delta > 0).
func (e *Engine) MoveFilter(ctx context.Context, accountID, name string, delta int) error {
	return e.store.ReorderFilter(ctx, accountID, name, delta)
}
