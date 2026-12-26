package mailengine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

// The action queue: read, star, move, archive and trash change the local mail at once and wait in
// pending_actions until the server has them, so they work offline and never wait for the network.
//
// A mail has at most one entry. It names where the mail is on the server (src_folder, src_uid) and
// what it should become; another action on the mail changes that wish, and moving it back takes the
// move out again. A moved mail is shown in its new folder right away, under a UID of our own
// (from localUIDs on) until the server gave it one. A sync leaves mails with an entry alone.

// localUIDs is the first UID of moved mails whose real one is not known yet.
const localUIDs = 4_000_000_000

const actionMaxTries = 8 // for refusals that may pass; without a network it tries forever

type pendingAction struct {
	ID          string // of the local mail
	AccountID   string
	MessageID   string
	SrcFolder   string
	SrcUID      uint32
	SrcValidity uint32
	Target      string // the folder it should be in; SrcFolder when it stays
	Read        *bool
	Flagged     *bool
	Version     int64 // changes with every action on the mail
	Attempts    int
}

func (a pendingAction) moves() bool { return a.Target != a.SrcFolder }
func (a pendingAction) empty() bool { return !a.moves() && a.Read == nil && a.Flagged == nil }

func (s *Store) ensureActionQueue() error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS pending_actions (
			id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL,
			message_id TEXT NOT NULL DEFAULT '',
			src_folder TEXT NOT NULL,
			src_uid INTEGER NOT NULL,
			src_validity INTEGER NOT NULL DEFAULT 0,
			target TEXT NOT NULL,
			read INTEGER,
			flagged INTEGER,
			version INTEGER NOT NULL DEFAULT 1,
			attempts INTEGER NOT NULL DEFAULT 0,
			next_try INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_pending_src ON pending_actions(account_id, src_folder)`,
	} {
		if _, err := s.db.Exec(ddl); err != nil {
			return err
		}
	}
	return nil
}

const pendingColumns = `id, account_id, message_id, src_folder, src_uid, src_validity, target, read, flagged, version, attempts`

func scanPending(row interface{ Scan(...any) error }) (pendingAction, error) {
	var a pendingAction
	var read, flagged sql.NullBool
	err := row.Scan(&a.ID, &a.AccountID, &a.MessageID, &a.SrcFolder, &a.SrcUID, &a.SrcValidity, &a.Target, &read, &flagged, &a.Version, &a.Attempts)
	if read.Valid {
		a.Read = &read.Bool
	}
	if flagged.Valid {
		a.Flagged = &flagged.Bool
	}
	return a, err
}

func (s *Store) pendingActionOf(ctx context.Context, id string) (pendingAction, bool) {
	a, err := scanPending(s.db.QueryRowContext(ctx, `SELECT `+pendingColumns+` FROM pending_actions WHERE id=?`, id))
	return a, err == nil
}

// pendingActions lists the entries to send, oldest first; all includes those whose next try is later.
func (s *Store) pendingActions(ctx context.Context, accountID string, all bool) ([]pendingAction, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+pendingColumns+` FROM pending_actions
		WHERE (?1='' OR account_id=?1) AND (?2 OR next_try<=?3) ORDER BY created_at, rowid`, accountID, all, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []pendingAction
	for rows.Next() {
		a, err := scanPending(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// heldUIDs returns the UIDs of a folder on the server that have an entry: a sync must not touch
// them, as the server does not know yet what the user did.
func (s *Store) heldUIDs(ctx context.Context, accountID, folderPath string) (map[uint32]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT src_uid FROM pending_actions WHERE account_id=? AND src_folder=?`, accountID, folderPath)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32]bool{}
	for rows.Next() {
		var uid uint32
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		out[uid] = true
	}
	return out, rows.Err()
}

// arrivedLocally lists the mails of a folder that were moved there, whose move is done and whose
// UID the server did not tell: the next sync of the folder brings the real ones.
func (s *Store) arrivedLocally(ctx context.Context, folderID string) []string {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM messages WHERE folder_id=? AND uid>=? AND id NOT IN (SELECT id FROM pending_actions)`, folderID, int64(localUIDs))
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

type localAction struct {
	m             StoredMessage
	asked         string // the ID the caller used, if it wants to know
	read, flagged *bool
	target        string // "" keeps the folder
}

// queueActions applies actions to the local mails and notes them for the server, all or none.
func (s *Store) queueActions(ctx context.Context, actions []localAction) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, l := range actions {
		a, err := scanPending(tx.QueryRowContext(ctx, `SELECT `+pendingColumns+` FROM pending_actions WHERE id=?`, l.m.ID))
		if errors.Is(err, sql.ErrNoRows) {
			// Read the place here: the mail may have moved since the caller looked at it.
			a = pendingAction{ID: l.m.ID, MessageID: cleanMsgID(l.m.MessageID)}
			if err := tx.QueryRowContext(ctx, `SELECT m.account_id, m.folder_path, m.uid, COALESCE(f.uid_validity, 0) FROM messages m
				LEFT JOIN folders f ON f.id=m.folder_id WHERE m.id=?`, a.ID).Scan(&a.AccountID, &a.SrcFolder, &a.SrcUID, &a.SrcValidity); err != nil {
				return fmt.Errorf("not_found: message %q", a.ID)
			}
			if a.SrcUID == 0 || a.SrcUID >= localUIDs {
				return errActionPending
			}
			a.Target = a.SrcFolder
		} else if err != nil {
			return err
		}
		if l.read != nil {
			a.Read = l.read
		}
		if l.flagged != nil {
			a.Flagged = l.flagged
		}
		if l.target != "" {
			a.Target = l.target
			if strings.EqualFold(a.Target, a.SrcFolder) {
				a.Target = a.SrcFolder
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pending_actions(id, account_id, message_id, src_folder, src_uid, src_validity, target, read, flagged, created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET target=excluded.target, read=excluded.read, flagged=excluded.flagged,
				version=version+1, attempts=0, next_try=0, last_error=''`,
			a.ID, a.AccountID, a.MessageID, a.SrcFolder, a.SrcUID, a.SrcValidity, a.Target, nullBoolInt(a.Read), nullBoolInt(a.Flagged), time.Now().Unix()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, updateMessageFlagsSQL, nullBoolInt(l.read), nullBoolInt(l.flagged), a.ID); err != nil {
			return err
		}
		if l.target != "" {
			if err := placeLocally(ctx, tx, a); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// placeLocally puts the local mail of a into its target folder.
func placeLocally(ctx context.Context, tx *sql.Tx, a pendingAction) error {
	uid := int64(a.SrcUID)
	folderID := FolderID(a.AccountID, a.Target)
	if a.moves() {
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(uid)+1, ?1) FROM messages WHERE account_id=?2 AND folder_id=?3 AND uid>=?1`,
			int64(localUIDs), a.AccountID, folderID).Scan(&uid); err != nil {
			return err
		}
	}
	return moveRow(ctx, tx, a.ID, a.ID, a.AccountID, a.Target, uid)
}

// moveRow gives a local mail a new place, and maybe ID. If the mail is there already (a sync was
// faster), only that one stays.
func moveRow(ctx context.Context, tx *sql.Tx, id, newID, accountID, folder string, uid int64) error {
	folderID := FolderID(accountID, folder)
	var other int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE id<>? AND (id=? OR account_id=? AND folder_id=? AND uid=?)`,
		id, newID, accountID, folderID, uid).Scan(&other); err != nil {
		return err
	}
	if other > 0 {
		return deleteRow(ctx, tx, id)
	}
	if newID != id {
		if _, err := tx.ExecContext(ctx, `UPDATE messages_fts SET id=? WHERE rowid=(SELECT rowid FROM messages WHERE id=?)`, newID, id); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE messages SET id=?, folder_id=?, folder_path=?, uid=? WHERE id=?`, newID, folderID, folder, uid, id)
	return err
}

func deleteRow(ctx context.Context, tx *sql.Tx, id string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages_fts WHERE rowid=(SELECT rowid FROM messages WHERE id=?)`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE id=?`, id)
	return err
}

// actionDone notes that the server did a. newUID is the mail's UID in the target folder, 0 when
// unknown. When the user did something else with the mail meanwhile, the entry stays for that,
// from the new place; false means it needs newUID for it.
func (s *Store) actionDone(ctx context.Context, a pendingAction, newUID, validity uint32) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	now, err := scanPending(tx.QueryRowContext(ctx, `SELECT `+pendingColumns+` FROM pending_actions WHERE id=?`, a.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil // the account is gone
	}
	if err != nil {
		return false, err
	}
	changed := now.Version != a.Version
	newID := a.ID
	switch {
	case a.moves() && newUID == 0:
		if changed {
			return false, nil
		}
	case a.moves():
		now.SrcFolder, now.SrcUID, now.SrcValidity = a.Target, newUID, validity
		newID = MessageStoreID(a.AccountID, a.Target, newUID)
	default:
		newID = MessageStoreID(a.AccountID, a.SrcFolder, a.SrcUID) // it went there and back
	}
	if changed {
		if _, err := tx.ExecContext(ctx, `UPDATE pending_actions SET src_folder=?, src_uid=?, src_validity=? WHERE id=?`,
			now.SrcFolder, now.SrcUID, now.SrcValidity, a.ID); err != nil {
			return false, err
		}
		if a.moves() && !now.moves() { // back where the server now has it
			if err := moveRow(ctx, tx, a.ID, a.ID, a.AccountID, now.SrcFolder, int64(now.SrcUID)); err != nil {
				return false, err
			}
		}
		return true, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM pending_actions WHERE id=?`, a.ID); err != nil {
		return false, err
	}
	if newID != a.ID {
		if err := moveRow(ctx, tx, a.ID, newID, a.AccountID, now.SrcFolder, int64(now.SrcUID)); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if newID != a.ID {
		s.renamed.Store(a.ID, newID)
	}
	return true, nil
}

// dropAction forgets a, which cannot be done, and puts the mail back where the server has it.
func (s *Store) dropAction(ctx context.Context, a pendingAction, restore bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM pending_actions WHERE id=?`, a.ID); err != nil {
		return err
	}
	if restore {
		err = moveRow(ctx, tx, a.ID, a.ID, a.AccountID, a.SrcFolder, int64(a.SrcUID))
	} else {
		err = deleteRow(ctx, tx, a.ID)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// renamedID returns the ID a mail got when the server gave it a UID in its new folder: whoever has
// it open still asks for the old one.
func (s *Store) renamedID(id string) (string, bool) {
	v, ok := s.renamed.Load(id)
	if !ok {
		return "", false
	}
	return v.(string), true
}

// errActionPending: the mail server does not know yet where the mail is now.
var errActionPending = errors.New("message_changed: der Mailserver hat die letzte Änderung an dieser Mail noch nicht")

// canQueue reports whether actions may wait: somebody must be there to send them later.
func (e *Engine) canQueue() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.rootCtx != nil && !e.closed
}

// kickActions sends the queued actions in the background.
func (e *Engine) kickActions() {
	if e.IsWorkersPaused() {
		return // offline or in the background; resuming sends them
	}
	e.spawn(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		_ = e.FlushActions(ctx, "", false)
	})
}

// FlushActions sends the queued actions of an account ("": of all) to the server. force ignores how
// long a failed one should wait. The error is the first that keeps an action waiting.
func (e *Engine) FlushActions(ctx context.Context, accountID string, force bool) error {
	e.actionMu.Lock()
	resync, err := e.flushActionsLocked(ctx, accountID, force)
	e.actionMu.Unlock()
	for id, folders := range resync {
		if acc, ok := e.findAccount(id); ok {
			if serr := e.syncSpecificFoldersIMAP(ctx, acc, folders); serr != nil && err == nil {
				err = serr
			}
		}
	}
	return err
}

// settleActions sends an account's queued actions now, for what needs the server to be up to date.
func (e *Engine) settleActions(ctx context.Context, accountID string) error {
	if waiting, err := e.store.pendingActions(ctx, accountID, true); err != nil || len(waiting) == 0 {
		return err
	}
	if err := e.FlushActions(ctx, accountID, true); err != nil {
		return err
	}
	if waiting, err := e.store.pendingActions(ctx, accountID, true); err != nil || len(waiting) > 0 {
		return cmpErr(err, errActionPending)
	}
	return nil
}

func cmpErr(err, other error) error {
	if err != nil {
		return err
	}
	return other
}

func (e *Engine) flushActionsLocked(ctx context.Context, accountID string, force bool) (resync map[string][]string, firstErr error) {
	resync = map[string][]string{}
	if e.loadConfig().Mailbox.ReadOnly {
		return nil, errMailboxReadOnly
	}
	// Again while the user changes what is on its way, but not forever.
	for round := 0; round < 5; round++ {
		due, err := e.store.pendingActions(ctx, accountID, force && round == 0)
		if err != nil {
			return resync, cmpErr(firstErr, err)
		}
		byAccount := map[string][]pendingAction{}
		var order []string
		for _, a := range due {
			if a.empty() { // taken back before it was sent
				if _, err := e.store.actionDone(ctx, a, 0, 0); err != nil {
					return resync, cmpErr(firstErr, err)
				}
				continue
			}
			if _, ok := byAccount[a.AccountID]; !ok {
				order = append(order, a.AccountID)
			}
			byAccount[a.AccountID] = append(byAccount[a.AccountID], a)
		}
		if len(order) == 0 {
			return resync, firstErr
		}
		for _, id := range order {
			folders, err := e.sendActions(ctx, id, byAccount[id])
			for _, f := range folders {
				if !slices.Contains(resync[id], f) {
					resync[id] = append(resync[id], f)
				}
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
			e.emitMailSync(id)
		}
	}
	return resync, firstErr
}

// sendActions does an account's actions on the server. It returns the folders to sync afterwards
// and what keeps an action waiting.
func (e *Engine) sendActions(ctx context.Context, accountID string, actions []pendingAction) (resync []string, err error) {
	acc, ok := e.findAccount(accountID)
	if !ok {
		return nil, fmt.Errorf("not_found: account %q", accountID)
	}
	later := func(as []pendingAction, why error) {
		if ctx.Err() != nil { // the app closes or the caller gave up: no fault of the server
			return
		}
		_ = e.store.postponeActions(ctx, as, why)
	}
	pass, err := e.accountPasswordCtx(ctx, acc.ID)
	if err != nil {
		later(actions, err)
		return nil, err
	}
	c, err := e.borrowIMAP(ctx, acc, pass)
	if err != nil {
		later(actions, err)
		return nil, err
	}
	stopWatch := watchIMAPCtx(ctx, c)
	defer func() {
		stopWatch()
		e.returnIMAP(ctx, c)
	}()

	// The same thing for several mails of a folder is one command.
	key := func(a pendingAction) string {
		flag := func(b *bool) string {
			if b == nil {
				return "-"
			}
			return fmt.Sprint(*b)
		}
		return fmt.Sprintf("%q %d %q %s %s %t", a.SrcFolder, a.SrcValidity, a.Target, flag(a.Read), flag(a.Flagged), a.Attempts > 0)
	}
	groups := map[string][]pendingAction{}
	var order []string
	for _, a := range actions {
		k := key(a)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], a)
	}
	var failed []pendingAction
	var failure, waits error
	for i, k := range order {
		for chunk := range slices.Chunk(groups[k], imapUIDChunkSize) {
			newUID, validity, err := sendActionGroup(c, chunk)
			if err == nil {
				folders, err := e.actionsDone(ctx, c, chunk, newUID, validity)
				resync = append(resync, folders...)
				if err != nil {
					return resync, err
				}
				continue
			}
			if ctx.Err() == nil && refusedForGood(err, chunk[0].Attempts) {
				log.Printf("mailengine: %d queued mail actions refused: %v", len(chunk), err)
				for _, a := range chunk {
					if derr := e.store.dropAction(ctx, a, true); derr != nil {
						return resync, derr
					}
				}
				resync = append(resync, chunk[0].SrcFolder)
				failed, failure = append(failed, chunk...), err
				continue
			}
			later(chunk, err)
			waits = cmpErr(waits, err)
			select {
			case <-c.Closed(): // nothing more goes over this connection
				for _, rest := range order[i+1:] {
					later(groups[rest], err)
				}
				e.actionsFailed(acc.ID, failed, failure)
				return resync, waits
			default:
			}
		}
	}
	e.actionsFailed(acc.ID, failed, failure)
	return resync, waits
}

// actionsDone books what the server did and returns the folders to sync for it.
func (e *Engine) actionsDone(ctx context.Context, c *imapclient.Client, done []pendingAction, newUID, validity uint32) (resync []string, err error) {
	target := done[0].Target
	if newUID > 0 && validity > 0 {
		if f, ok := e.store.FindFolderByIDOrPath(ctx, done[0].AccountID, target); ok && f.UIDValidity > 0 && f.UIDValidity != validity {
			newUID = 0 // the folder was made anew; its sync sorts that out
		}
	}
	for _, a := range done {
		booked, err := e.store.actionDone(ctx, a, newUID, validity)
		if err != nil {
			return resync, err
		}
		if !booked { // the user wants something else by now: find the mail
			uid, v := findMovedMail(c, target, a.MessageID)
			if uid > 0 {
				_, err = e.store.actionDone(ctx, a, uid, v)
			} else {
				err = e.store.dropAction(ctx, a, false)
				resync = append(resync, a.SrcFolder)
			}
			if err != nil {
				return resync, err
			}
		}
		if a.moves() && newUID == 0 && !slices.Contains(resync, target) {
			resync = append(resync, target)
		}
	}
	return resync, nil
}

// sendActionGroup does the same action for mails of one folder. For a single moved mail it returns
// the new UID if the server tells.
func sendActionGroup(c *imapclient.Client, as []pendingAction) (newUID, validity uint32, err error) {
	first := as[0]
	uids := make([]imap.UID, 0, len(as))
	for _, a := range as {
		uids = append(uids, imap.UID(a.SrcUID))
	}
	if _, err := applyFlagsAndMoveOnClient(c, first.SrcFolder, first.SrcValidity, uids, first.Read, first.Flagged, "", false); err != nil {
		return 0, 0, err
	}
	if !first.moves() {
		return 0, 0, nil
	}
	caps := c.Caps()
	if first.Attempts > 0 && !caps.Has(imap.CapMove) && !caps.Has(imap.CapIMAP4rev2) {
		// This server copies and deletes. The copy may be there from the try before.
		var copied, missing []imap.UID
		for _, a := range as {
			if uid, _ := findMovedMail(c, first.Target, a.MessageID); uid > 0 {
				copied = append(copied, imap.UID(a.SrcUID))
			} else {
				missing = append(missing, imap.UID(a.SrcUID))
			}
		}
		if _, err := c.Select(first.SrcFolder, nil).Wait(); err != nil {
			return 0, 0, err
		}
		if len(copied) > 0 {
			set := imap.UIDSetNum(copied...)
			if err := c.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
				return 0, 0, err
			}
			if err := uidExpungeIMAP(c, set); err != nil {
				return 0, 0, err
			}
		}
		if len(missing) == 0 {
			return 0, 0, nil
		}
		uids = missing
	}
	newUID, validity, err = moveMessagesUID(c, imap.UIDSetNum(uids...), first.Target)
	if len(as) != 1 {
		newUID = 0
	}
	return newUID, validity, err
}

// findMovedMail returns the newest mail with the Message-ID in a folder, 0 if there is none.
func findMovedMail(c *imapclient.Client, folder, messageID string) (uid, validity uint32) {
	if messageID == "" {
		return 0, 0
	}
	sel, err := c.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return 0, 0
	}
	data, err := c.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: "<" + messageID + ">"}}}, nil).Wait()
	if err != nil {
		return 0, 0
	}
	for _, u := range data.AllUIDs() {
		uid = max(uid, uint32(u))
	}
	return uid, sel.UIDValidity
}

// refusedForGood reports whether trying again is pointless: the server answered and said no.
func refusedForGood(err error, attempts int) bool {
	if errors.Is(err, errUIDValidity) {
		return true
	}
	var no *imap.Error
	if !errors.As(err, &no) {
		return false
	}
	switch no.Code {
	case imap.ResponseCodeUnavailable, imap.ResponseCodeInUse, imap.ResponseCodeLimit, imap.ResponseCodeServerBug:
		return attempts >= actionMaxTries
	}
	return true
}

func (s *Store) postponeActions(ctx context.Context, as []pendingAction, why error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, a := range as {
		wait := min(10*time.Second<<min(a.Attempts, 6), 10*time.Minute)
		if _, err := tx.ExecContext(ctx, `UPDATE pending_actions SET attempts=attempts+1, next_try=?, last_error=? WHERE id=? AND version=?`,
			time.Now().Add(wait).Unix(), SanitizeDiagErr(why), a.ID, a.Version); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// actionsFailed tells the app that the server refused actions, whose mails are back as they were.
func (e *Engine) actionsFailed(accountID string, as []pendingAction, why error) {
	if e.events != nil && len(as) > 0 {
		e.events.Publish("mail.actions.failed", backend.ActionsFailed{AccountID: accountID, Count: len(as), Error: why.Error()})
	}
}

// actionsAfterSync: the server just answered, so there is a network; what waits need not wait on.
func (e *Engine) actionsAfterSync(ctx context.Context, accountID string) {
	if res, err := e.store.db.ExecContext(ctx, `UPDATE pending_actions SET next_try=0 WHERE account_id=?`, accountID); err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			e.kickActions()
		}
	}
}

// undoQueuedMove moves a mail back locally if the local store knows where it is. It reports whether
// it did; otherwise the server has to be asked.
func (e *Engine) undoQueuedMove(ctx context.Context, acc config.DirectAccount, it backend.UndoMoveItem) (StoredMessage, bool) {
	mid := cleanMsgID(it.MessageID)
	to, from := strings.TrimSpace(it.ToFolderPath), strings.TrimSpace(it.FromFolderPath)
	if mid == "" || to == "" || from == "" || strings.EqualFold(to, from) {
		return StoredMessage{}, false
	}
	var id string
	if err := e.store.db.QueryRowContext(ctx, `SELECT id FROM messages WHERE message_id IN (?, ?) AND account_id=? AND folder_id=? ORDER BY uid DESC LIMIT 1`,
		mid, "<"+mid+">", acc.ID, FolderID(acc.ID, to)).Scan(&id); err != nil {
		return StoredMessage{}, false
	}
	m, err := e.store.GetMessageHeader(ctx, id)
	if err != nil {
		return StoredMessage{}, false
	}
	l := localAction{m: m, target: from}
	if it.RestoreUnread {
		unread := false
		l.read = &unread
	}
	return m, e.store.queueActions(ctx, []localAction{l}) == nil
}
