package mailengine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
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
// move out again. Before a move goes out, the entry notes where to and the target's UIDNEXT
// (sent_*): when the answer is lost, the mail is looked for there instead of moving it twice.
//
// A moved mail is shown in its new folder right away, under a UID of our own (from localUIDs on)
// until the server gave it one. A sync leaves mails with an entry alone.

// localUIDs is the first UID of moved mails whose real one is not known yet.
const localUIDs = 4_000_000_000

// How often the server may refuse an action; without a network it tries forever.
const (
	actionMaxRefusals        = 8 // for what the server says may pass
	actionMaxUnclearRefusals = 3
	actionMaxReconnects      = 3 // in one go
)

// actionLease is how long a process may work on an entry: the app and its MCP server share the database.
const actionLease = 5 * time.Minute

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
	Attempts    int   // failed tries, for the time to wait
	Refusals    int   // … of these, how often the server said no

	// A move whose outcome is not known yet, "" if there is none.
	SentTo       string
	SentNext     uint32 // UIDNEXT of SentTo before the move: our mail has at least this UID there
	SentValidity uint32
}

func (a pendingAction) moves() bool { return a.Target != a.SrcFolder }
func (a pendingAction) empty() bool {
	return !a.moves() && a.Read == nil && a.Flagged == nil && a.SentTo == ""
}

func (s *Store) ensureActionQueue() error {
	s.leaseID = randomHex(8)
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
			refusals INTEGER NOT NULL DEFAULT 0,
			sent_to TEXT NOT NULL DEFAULT '',
			sent_next INTEGER NOT NULL DEFAULT 0,
			sent_validity INTEGER NOT NULL DEFAULT 0,
			lease_by TEXT NOT NULL DEFAULT '',
			lease_until INTEGER NOT NULL DEFAULT 0,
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

const pendingColumns = `id, account_id, message_id, src_folder, src_uid, src_validity, target, read, flagged, version, attempts, refusals, sent_to, sent_next, sent_validity`

func scanPending(row interface{ Scan(...any) error }) (pendingAction, error) {
	var a pendingAction
	var read, flagged sql.NullBool
	err := row.Scan(&a.ID, &a.AccountID, &a.MessageID, &a.SrcFolder, &a.SrcUID, &a.SrcValidity, &a.Target, &read, &flagged, &a.Version, &a.Attempts,
		&a.Refusals, &a.SentTo, &a.SentNext, &a.SentValidity)
	if read.Valid {
		a.Read = &read.Bool
	}
	if flagged.Valid {
		a.Flagged = &flagged.Bool
	}
	return a, err
}

// actionTx starts a transaction that holds the write lock from the start: another process may write
// between a read and a write otherwise, which SQLite answers with an error.
func (s *Store) actionTx(ctx context.Context) (*sql.Tx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE pending_actions SET version=version WHERE 0`); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// claimActions reserves entries for this process and returns them as they are now, without those
// another process works on or the user changed meanwhile. sentTo notes a move about to go out.
func (s *Store) claimActions(ctx context.Context, as []pendingAction, sentTo string, next, validity uint32) ([]pendingAction, error) {
	tx, err := s.actionTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now()
	var out []pendingAction
	for _, a := range as {
		res, err := tx.ExecContext(ctx, `UPDATE pending_actions SET lease_by=?1, lease_until=?2 WHERE id=?3 AND version=?4 AND (lease_until<=?5 OR lease_by=?1)`,
			s.leaseID, now.Add(actionLease).Unix(), a.ID, a.Version, now.Unix())
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		if sentTo != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE pending_actions SET sent_to=?, sent_next=?, sent_validity=? WHERE id=?`, sentTo, next, validity, a.ID); err != nil {
				return nil, err
			}
		}
		if a, err = scanPending(tx.QueryRowContext(ctx, `SELECT `+pendingColumns+` FROM pending_actions WHERE id=?`, a.ID)); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, tx.Commit()
}

// withoutTwinsOnTheirWay sets those aside that look like a mail whose move has no known outcome
// yet: both in the target folder, nobody could tell which of them arrived.
func (s *Store) withoutTwinsOnTheirWay(ctx context.Context, as []pendingAction) (free, alike []pendingAction, err error) {
	for _, a := range as {
		var n int
		if a.moves() {
			if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pending_actions WHERE account_id=? AND sent_to=? AND message_id=? AND id<>?`,
				a.AccountID, a.Target, a.MessageID, a.ID).Scan(&n); err != nil {
				return nil, nil, err
			}
		}
		if n > 0 {
			alike = append(alike, a)
		} else {
			free = append(free, a)
		}
	}
	return free, alike, nil
}

func (s *Store) releaseActions(ctx context.Context) {
	_, _ = s.db.ExecContext(ctx, `UPDATE pending_actions SET lease_until=0 WHERE lease_by=? AND lease_until>0`, s.leaseID)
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
func (s *Store) heldUIDs(ctx context.Context, accountID, folderPath string, validity uint32) (map[uint32]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT src_uid FROM pending_actions WHERE account_id=? AND src_folder=? AND src_validity IN (0, ?)`, accountID, folderPath, validity)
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

// dropRenumbered forgets the entries of a folder whose UIDs the server gave out anew, and their
// mails: the sync brings them back wherever they are now.
func (s *Store) dropRenumbered(ctx context.Context, accountID, folderPath string, validity uint32) (dropped []pendingAction, err error) {
	all, err := s.pendingActions(ctx, accountID, true)
	if err != nil || validity == 0 {
		return nil, err
	}
	for _, a := range all {
		if strings.EqualFold(a.SrcFolder, folderPath) && a.SrcValidity != 0 && a.SrcValidity != validity {
			ok, err := s.dropAction(ctx, a, false, true)
			if err != nil {
				return dropped, err
			}
			if ok {
				dropped = append(dropped, a)
			}
		}
	}
	return dropped, nil
}

type localAction struct {
	m             StoredMessage
	asked         string // the ID the caller used, if it wants to know
	read, flagged *bool
	target        string // "" keeps the folder
}

// queueAction is queueActions for one.
func (s *Store) queueAction(ctx context.Context, l localAction) error {
	errs, err := s.queueActions(ctx, []localAction{l})
	return cmpErr(err, errs[0])
}

// queueActions applies actions to the local mails and notes them for the server. errs has what is
// wrong with an action, the others are done; err means none is.
func (s *Store) queueActions(ctx context.Context, actions []localAction) (errs []error, err error) {
	errs = make([]error, len(actions))
	tx, err := s.actionTx(ctx)
	if err != nil {
		return errs, err
	}
	defer tx.Rollback()
	for i, l := range actions {
		a, err := scanPending(tx.QueryRowContext(ctx, `SELECT `+pendingColumns+` FROM pending_actions WHERE id=?`, l.m.ID))
		if errors.Is(err, sql.ErrNoRows) {
			// Read the place here: the mail may have moved since the caller looked at it.
			a = pendingAction{ID: l.m.ID, MessageID: cleanMsgID(l.m.MessageID)}
			err := tx.QueryRowContext(ctx, `SELECT m.account_id, m.folder_path, m.uid, COALESCE(f.uid_validity, 0) FROM messages m
				LEFT JOIN folders f ON f.id=m.folder_id WHERE m.id=?`, a.ID).Scan(&a.AccountID, &a.SrcFolder, &a.SrcUID, &a.SrcValidity)
			if errors.Is(err, sql.ErrNoRows) {
				errs[i] = fmt.Errorf("not_found: message %q", a.ID)
				continue
			}
			if err != nil {
				return errs, err
			}
			if a.SrcUID == 0 || a.SrcUID >= localUIDs {
				errs[i] = errActionPending
				continue
			}
			a.Target = a.SrcFolder
		} else if err != nil {
			return errs, err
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
				version=version+1, attempts=0, refusals=0, next_try=0, last_error=''`,
			a.ID, a.AccountID, a.MessageID, a.SrcFolder, a.SrcUID, a.SrcValidity, a.Target, nullBoolInt(a.Read), nullBoolInt(a.Flagged), time.Now().Unix()); err != nil {
			return errs, err
		}
		if _, err := tx.ExecContext(ctx, updateMessageFlagsSQL, nullBoolInt(l.read), nullBoolInt(l.flagged), a.ID); err != nil {
			return errs, err
		}
		if l.target != "" {
			if _, err := placeLocally(ctx, tx, a); err != nil {
				return errs, err
			}
		}
	}
	return errs, tx.Commit()
}

// placeLocally puts the local mail of a into its target folder. false: there is no such mail.
func placeLocally(ctx context.Context, tx *sql.Tx, a pendingAction) (bool, error) {
	uid := int64(a.SrcUID)
	folderID := FolderID(a.AccountID, a.Target)
	if a.moves() || a.SentTo != "" { // with a move on its way, the old UID may be gone any moment
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(uid)+1, ?1) FROM messages WHERE account_id=?2 AND folder_id=?3 AND uid>=?1`,
			int64(localUIDs), a.AccountID, folderID).Scan(&uid); err != nil {
			return false, err
		}
	}
	return moveRow(ctx, tx, a.ID, a.ID, a.AccountID, a.Target, uid)
}

// moveRow gives a local mail a new place, and maybe ID. If the mail is there already (a sync was
// faster), only that one stays. false: neither is there.
func moveRow(ctx context.Context, tx *sql.Tx, id, newID, accountID, folder string, uid int64) (bool, error) {
	folderID := FolderID(accountID, folder)
	var other int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE id<>? AND (id=? OR account_id=? AND folder_id=? AND uid=?)`,
		id, newID, accountID, folderID, uid).Scan(&other); err != nil {
		return false, err
	}
	if other > 0 {
		return true, deleteRow(ctx, tx, id)
	}
	if newID != id {
		if _, err := tx.ExecContext(ctx, `UPDATE messages_fts SET id=? WHERE rowid=(SELECT rowid FROM messages WHERE id=?)`, newID, id); err != nil {
			return false, err
		}
	}
	res, err := tx.ExecContext(ctx, `UPDATE messages SET id=?, folder_id=?, folder_path=?, uid=? WHERE id=?`, newID, folderID, folder, uid, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func deleteRow(ctx context.Context, tx *sql.Tx, id string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages_fts WHERE rowid=(SELECT rowid FROM messages WHERE id=?)`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE id=?`, id)
	return err
}

// actionDone notes that the server did a: what a wants (moved false), or its move to a.SentTo,
// where the mail now has newUID (0: unknown). If the user wants something else by now, or keep is
// set, the entry stays, from the mail's new place. present is false when the local mail is missing.
func (s *Store) actionDone(ctx context.Context, a pendingAction, moved, keep bool, newUID, validity uint32) (present bool, err error) {
	tx, err := s.actionTx(ctx)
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
	keep = keep || now.Version != a.Version
	if moved && newUID == 0 {
		if keep {
			return true, nil // sent_* stays: the next round looks for the mail
		}
		// The sync of the target replaces the local mail by the real one.
		_, err := tx.ExecContext(ctx, `DELETE FROM pending_actions WHERE id=?`, a.ID)
		return true, cmpErr(err, tx.Commit())
	}
	if moved {
		now.SrcFolder, now.SrcUID, now.SrcValidity = now.SentTo, newUID, validity
		if strings.EqualFold(now.Target, now.SrcFolder) {
			now.Target = now.SrcFolder
		}
	}
	now.SentTo, now.SentNext, now.SentValidity = "", 0, 0
	if keep {
		if _, err := tx.ExecContext(ctx, `UPDATE pending_actions SET src_folder=?, src_uid=?, src_validity=?, target=?, sent_to='', sent_next=0, sent_validity=0, next_try=0 WHERE id=?`,
			now.SrcFolder, now.SrcUID, now.SrcValidity, now.Target, a.ID); err != nil {
			return false, err
		}
		// A sync may have found the mail at its new place already: ours is the one the user changed.
		var twin string
		err := tx.QueryRowContext(ctx, `SELECT id FROM messages WHERE id<>? AND account_id=? AND folder_id=? AND uid=?`,
			a.ID, a.AccountID, FolderID(a.AccountID, now.SrcFolder), now.SrcUID).Scan(&twin)
		if err == nil {
			err = deleteRow(ctx, tx, twin)
		} else if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		if err != nil {
			return false, err
		}
		if present, err = placeLocally(ctx, tx, now); err != nil {
			return false, err
		}
		return present, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM pending_actions WHERE id=?`, a.ID); err != nil {
		return false, err
	}
	newID := MessageStoreID(a.AccountID, now.SrcFolder, now.SrcUID)
	if present, err = moveRow(ctx, tx, a.ID, newID, a.AccountID, now.SrcFolder, int64(now.SrcUID)); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if newID != a.ID {
		s.renamed.Delete(newID) // from an earlier life of that ID; this keeps the chain free of loops
		s.renamed.Store(a.ID, newID)
	}
	return present, nil
}

// dropAction forgets a, which cannot be done. restore puts the mail back where the server has it,
// if that still means the same place; otherwise the local mail goes, for a sync to bring it. Unless
// always is set, an entry the user changed meanwhile stays (false).
func (s *Store) dropAction(ctx context.Context, a pendingAction, restore, always bool) (bool, error) {
	tx, err := s.actionTx(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM pending_actions WHERE id=? AND (version=? OR ?)`, a.ID, a.Version, always)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	if restore && a.SrcValidity != 0 {
		var now uint32
		if err := tx.QueryRowContext(ctx, `SELECT uid_validity FROM folders WHERE id=?`, FolderID(a.AccountID, a.SrcFolder)).Scan(&now); err != nil || now != a.SrcValidity {
			restore = false
		}
	}
	if restore {
		_, err = moveRow(ctx, tx, a.ID, a.ID, a.AccountID, a.SrcFolder, int64(a.SrcUID))
	} else {
		err = deleteRow(ctx, tx, a.ID)
	}
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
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
	// Closing the app ends a flush whoever asked for it, and nobody waits for one longer than wanted.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(e.rootCtx, cancel)()
	select {
	case e.actionSem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	resync, err := func() (map[string][]string, error) {
		defer func() { <-e.actionSem }()
		return e.flushActionsLocked(ctx, accountID, force)
	}()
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
	defer e.store.releaseActions(context.WithoutCancel(ctx))
	// Again while the user changes what is on its way, but not forever.
	for round := 0; round < 5; round++ {
		due, err := e.store.pendingActions(ctx, accountID, force && round == 0)
		if err == nil {
			due, err = e.store.claimActions(ctx, due, "", 0, 0)
		}
		if err != nil {
			return resync, cmpErr(firstErr, err)
		}
		byAccount := map[string][]pendingAction{}
		var order []string
		for _, a := range due {
			if a.empty() { // taken back before it was sent
				present, err := e.store.actionDone(ctx, a, false, false, 0, 0)
				if err != nil {
					return resync, cmpErr(firstErr, err)
				}
				if !present && !slices.Contains(resync[a.AccountID], a.SrcFolder) {
					resync[a.AccountID] = append(resync[a.AccountID], a.SrcFolder)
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
			s := actionSender{e: e, ctx: ctx, accountID: id}
			err := s.send(byAccount[id])
			e.actionsFailed(id, s.failed, s.failure)
			for _, f := range s.resync {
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

// actionSender does an account's queued actions over one connection.
type actionSender struct {
	e         *Engine
	ctx       context.Context
	accountID string
	c         *imapclient.Client

	resync  []string // folders to sync afterwards
	failed  int      // actions given up
	failure error
}

func (s *actionSender) syncLater(folder string) {
	if !slices.Contains(s.resync, folder) {
		s.resync = append(s.resync, folder)
	}
}

// send returns the first error that keeps an action waiting.
func (s *actionSender) send(actions []pendingAction) error {
	e, ctx := s.e, s.ctx
	acc, ok := e.findAccount(s.accountID)
	if !ok {
		return fmt.Errorf("not_found: account %q", s.accountID)
	}
	pass, err := e.accountPasswordCtx(ctx, acc.ID)
	if err != nil {
		return s.later(actions, err, false)
	}
	if s.c, err = e.borrowIMAP(ctx, acc, pass); err != nil {
		return s.later(actions, err, false) // a refused sign-in says nothing about the actions
	}
	stopWatch := watchIMAPCtx(ctx, s.c)
	defer func() {
		stopWatch()
		if s.c != nil {
			e.returnIMAP(ctx, s.c)
		}
	}()

	// The same thing for several mails of a folder is one command. Mails that look alike never
	// share one, so that each can be told by the UIDNEXT before its move.
	key := func(a pendingAction) string {
		flag := func(b *bool) string {
			if b == nil {
				return "-"
			}
			return fmt.Sprint(*b)
		}
		return fmt.Sprintf("%q %d %q %s %s", a.SrcFolder, a.SrcValidity, a.Target, flag(a.Read), flag(a.Flagged))
	}
	groups := map[string][]pendingAction{}
	alike := map[string]int{}
	var order []string
	for _, a := range actions {
		k := fmt.Sprintf("%q", a.ID)
		if a.SentTo == "" && a.Refusals == 0 { // refused ones alone, to find the one at fault
			k = key(a) + " " + a.MessageID
			alike[k]++
			k = fmt.Sprintf("%s %d", key(a), alike[k])
		}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], a)
	}
	// What may have been moved already comes first.
	slices.SortStableFunc(order, func(a, b string) int {
		return boolInt(groups[a][0].SentTo == "") - boolInt(groups[b][0].SentTo == "")
	})
	var waits error
	reconnects := 0
	reconnect := func() bool { // else s.c is nil
		stopWatch()
		e.returnIMAP(ctx, s.c)
		s.c, stopWatch = nil, func() {}
		if reconnects == actionMaxReconnects || ctx.Err() != nil {
			return false
		}
		reconnects++
		c, err := e.borrowIMAP(ctx, acc, pass)
		if err != nil {
			return false
		}
		s.c, stopWatch = c, watchIMAPCtx(ctx, c)
		return true
	}
	for i, k := range order {
		for chunk := range slices.Chunk(groups[k], imapUIDChunkSize) {
			if e.loadConfig().Mailbox.ReadOnly {
				return errMailboxReadOnly
			}
			if !aliveIMAP(s.c) && !reconnect() { // ended after its last answer: nobody's fault
				for _, rest := range order[i:] {
					_ = s.later(groups[rest], errHungUp, false)
				}
				return cmpErr(waits, errHungUp)
			}
			if chunk, err = e.store.claimActions(ctx, chunk, "", 0, 0); err != nil {
				return err
			}
			if len(chunk) == 0 {
				continue // changed meanwhile: the next round
			}
			if chunk[0].SentTo == "" {
				free, alike, err := e.store.withoutTwinsOnTheirWay(ctx, chunk)
				if err != nil {
					return err
				}
				if len(alike) > 0 {
					waits = cmpErr(waits, s.later(alike, errActionPending, false))
				}
				if chunk = free; len(chunk) == 0 {
					continue
				}
			}
			if chunk[0].SentTo != "" {
				err = s.lookAfter(chunk[0])
			} else {
				err = s.sendGroup(chunk)
			}
			if err == nil {
				continue
			}
			if !s.hungUp(err) {
				waits = cmpErr(waits, s.settleFailure(chunk, err))
				continue
			}
			// If the server takes a new connection, the network is fine and these mails may be at
			// fault: they must not keep the others waiting.
			if reconnect() {
				err = fmt.Errorf("%w: %w", errHungUp, err)
			}
			waits = cmpErr(waits, s.settleFailure(chunk, err))
			if s.c == nil {
				for _, rest := range order[i+1:] {
					_ = s.later(groups[rest], err, false)
				}
				return waits
			}
		}
	}
	return waits
}

// errHungUp: the server ended the connection over an action, but takes new ones.
var errHungUp = errors.New("der Mailserver hat die Verbindung beendet")

// hungUp reports whether err means that the connection is gone.
func (s *actionSender) hungUp(err error) bool {
	var no *imap.Error
	if errors.As(err, &no) || errors.Is(err, errUIDValidity) {
		return false // it answered
	}
	select {
	case <-s.c.Closed():
		return true
	case <-time.After(100 * time.Millisecond): // a command fails a moment before
		return !aliveIMAP(s.c)
	}
}

// later has actions wait for the next try. tried: why is what came of the actions themselves, so it
// counts towards giving them up if the server refused them.
func (s *actionSender) later(as []pendingAction, why error, tried bool) error {
	if s.ctx.Err() == nil { // else the app closes or the caller gave up: no fault of the server
		_ = s.e.store.postponeActions(s.ctx, as, why, tried)
	}
	return why
}

// settleFailure gives up what the server refused for good and has the rest wait. It returns the
// error if something waits.
func (s *actionSender) settleFailure(as []pendingAction, err error) error {
	// The MCP server has nobody to tell; the app finds out for itself.
	if s.ctx.Err() != nil || !refusedForGood(err, as[0].Refusals, as[0].SentTo != "") || s.e.activitySource == ActivityByMCP {
		return s.later(as, err, true)
	}
	log.Printf("mailengine: %d queued mail actions refused: %v", len(as), err)
	return s.giveUp(as, err, !errors.Is(err, errUIDValidity))
}

// giveUp takes actions back. A move that was copied but never deleted leaves both mails, which is
// better than deleting the wrong one; the sync shows them.
func (s *actionSender) giveUp(as []pendingAction, why error, restore bool) error {
	for _, a := range as {
		dropped, err := s.e.store.dropAction(s.ctx, a, restore, false)
		if err != nil {
			return err
		}
		if !dropped {
			continue // the user wants something else by now
		}
		s.failed++
		s.failure = why
		s.syncLater(a.SrcFolder)
		if a.moves() {
			s.syncLater(a.Target) // a refused move may have moved some
		}
		if a.SentTo != "" {
			s.syncLater(a.SentTo)
		}
	}
	return nil
}

// sendGroup does the same action for mails of one folder.
func (s *actionSender) sendGroup(as []pendingAction) error {
	first := as[0]
	if _, err := applyFlagsAndMoveOnClient(s.c, first.SrcFolder, first.SrcValidity, actionUIDs(as), first.Read, first.Flagged, "", false); err != nil {
		return err
	}
	if !first.moves() {
		return s.book(as, nil, 0)
	}
	st, err := s.c.Status(first.Target, &imap.StatusOptions{UIDNext: true, UIDValidity: true}).Wait()
	if err != nil {
		return fmt.Errorf("IMAP STATUS %q: %w", first.Target, err)
	}
	next := uint32(st.UIDNext)
	if next == 0 {
		next = math.MaxUint32 // a server that does not tell: then nothing is ever taken for our copy
	}
	if as, err = s.e.store.claimActions(s.ctx, as, first.Target, next, st.UIDValidity); err != nil || len(as) == 0 {
		return err
	}
	newUIDs, validity, err := moveMessagesUID(s.c, imap.UIDSetNum(actionUIDs(as)...), first.Target)
	if err != nil {
		return err
	}
	return s.book(as, newUIDs, validity)
}

func actionUIDs(as []pendingAction) []imap.UID {
	uids := make([]imap.UID, 0, len(as))
	for _, a := range as {
		uids = append(uids, imap.UID(a.SrcUID))
	}
	return uids
}

// book notes what the server did. newUIDs has the new UIDs by the old ones, as far as it told.
func (s *actionSender) book(as []pendingAction, newUIDs map[uint32]uint32, validity uint32) error {
	target := as[0].Target
	if f, ok := s.e.store.FindFolderByIDOrPath(s.ctx, s.accountID, target); ok && f.UIDValidity > 0 && f.UIDValidity != validity {
		newUIDs = nil // the folder was made anew; its sync sorts that out
	}
	for _, a := range as {
		uid := newUIDs[a.SrcUID]
		present, err := s.e.store.actionDone(s.ctx, a, a.moves(), false, uid, validity)
		if err != nil {
			return err
		}
		if !present || a.moves() && uid == 0 {
			s.syncLater(target)
		}
	}
	return nil
}

var errMailGone = errors.New("message_changed: die Mail ist auf dem Mailserver nicht mehr da")

// lookAfter finds out what became of a move whose answer never came, and finishes it where the
// server copies and deletes. The entry then goes on from where the mail is.
func (s *actionSender) lookAfter(a pendingAction) error {
	here, err := s.source(a)
	if err != nil {
		return err
	}
	size := int64(0)
	if here != nil {
		size = here.RFC822Size
	} else if m, err := s.e.store.GetMessageHeader(s.ctx, a.ID); err == nil {
		size = m.Size
	}
	there, err := s.arrived(a, here, size)
	if err != nil {
		return err
	}
	switch {
	case there > 0:
		if here != nil { // copied, not deleted
			if _, err := applyFlagsAndMoveOnClient(s.c, a.SrcFolder, a.SrcValidity, []imap.UID{imap.UID(a.SrcUID)}, nil, nil, "", true); err != nil {
				return err
			}
		}
		present, err := s.e.store.actionDone(s.ctx, a, true, true, there, a.SentValidity)
		if !present {
			s.syncLater(a.Target)
		}
		return err
	case here != nil: // it never happened
		_, err := s.e.store.actionDone(s.ctx, a, false, true, 0, 0)
		return err
	case strings.EqualFold(a.Target, a.SentTo): // moved, and not recognized; the sync shows it
		s.syncLater(a.SentTo)
		_, err := s.e.store.actionDone(s.ctx, a, true, false, 0, 0)
		return err
	default:
		return s.giveUp([]pendingAction{a}, errMailGone, false)
	}
}

// source returns the mail of a at its old place, nil if it is gone.
func (s *actionSender) source(a pendingAction) (*imapclient.FetchMessageBuffer, error) {
	sel, err := s.c.Select(a.SrcFolder, nil).Wait()
	if err != nil {
		return nil, fmt.Errorf("IMAP SELECT %q: %w", a.SrcFolder, err)
	}
	if a.SrcValidity > 0 && sel.UIDValidity > 0 && sel.UIDValidity != a.SrcValidity {
		return nil, nil
	}
	got, err := s.c.Fetch(imap.UIDSetNum(imap.UID(a.SrcUID)), &imap.FetchOptions{UID: true, Envelope: true, RFC822Size: true}).Collect()
	if err != nil {
		return nil, fmt.Errorf("IMAP FETCH %q: %w", a.SrcFolder, err)
	}
	for _, m := range got {
		if uint32(m.UID) == a.SrcUID {
			return m, nil
		}
	}
	return nil, nil
}

// arrived returns the UID of a's mail in the folder it was sent to, 0 if it is not there. Only what
// came after the move went out counts: the folder may hold another mail with the same Message-ID.
func (s *actionSender) arrived(a pendingAction, here *imapclient.FetchMessageBuffer, size int64) (uint32, error) {
	sel, err := s.c.Select(a.SentTo, &imap.SelectOptions{ReadOnly: true}).Wait()
	var no *imap.Error
	if errors.As(err, &no) {
		if gone, lerr := s.folderGone(a.SentTo); lerr != nil || gone {
			return 0, lerr
		}
	}
	if err != nil {
		return 0, fmt.Errorf("IMAP SELECT %q: %w", a.SentTo, err)
	}
	if a.SentNext == math.MaxUint32 || sel.UIDValidity != a.SentValidity {
		return 0, nil
	}
	var since imap.UIDSet
	since.AddRange(imap.UID(a.SentNext), 0)
	by := &imap.SearchCriteria{UID: []imap.UIDSet{since}}
	if a.MessageID != "" {
		by.Header = []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: a.MessageID}}
	}
	data, err := s.c.UIDSearch(by, nil).Wait()
	if err != nil {
		return 0, fmt.Errorf("IMAP UID SEARCH %q: %w", a.SentTo, err)
	}
	uids := data.AllUIDs()
	if len(uids) == 0 {
		return 0, nil
	}
	got, err := s.c.Fetch(imap.UIDSetNum(uids...), &imap.FetchOptions{UID: true, Envelope: true, RFC822Size: true}).Collect()
	if err != nil {
		return 0, fmt.Errorf("IMAP FETCH %q: %w", a.SentTo, err)
	}
	found := uint32(0)
	for _, m := range got {
		uid := uint32(m.UID)
		if uid < a.SentNext || m.Envelope == nil || cleanMsgID(m.Envelope.MessageID) != a.MessageID || size > 0 && m.RFC822Size != size {
			continue
		}
		if here != nil && here.Envelope != nil && here.Envelope.Subject != m.Envelope.Subject {
			continue
		}
		if found == 0 || uid < found {
			found = uid
		}
	}
	return found, nil
}

// folderGone asks the server, as a refused SELECT may have other reasons.
func (s *actionSender) folderGone(path string) (bool, error) {
	list, err := s.c.List("", path, nil).Collect()
	if err != nil {
		return false, fmt.Errorf("IMAP LIST %q: %w", path, err)
	}
	return !slices.ContainsFunc(list, func(f *imap.ListData) bool {
		return strings.EqualFold(f.Mailbox, path) && !slices.Contains(f.Attrs, imap.MailboxAttrNonExistent)
	}), nil
}

// refusedForGood reports whether trying again is pointless: the server answered and said no.
// halfDone: a move may have happened, so giving up early could leave two copies.
func refusedForGood(err error, refusals int, halfDone bool) bool {
	if errors.Is(err, errUIDValidity) {
		return true
	}
	if errors.Is(err, errHungUp) {
		return refusals+1 >= actionMaxRefusals
	}
	var no *imap.Error
	if !errors.As(err, &no) {
		return false
	}
	if errors.Is(err, errCopyNotDeleted) {
		return refusals+1 >= actionMaxRefusals
	}
	switch no.Code {
	case imap.ResponseCodeNonExistent, imap.ResponseCodeTryCreate, imap.ResponseCodeNoPerm, imap.ResponseCodeCannot, imap.ResponseCodeOverQuota:
		return true
	case imap.ResponseCodeUnavailable, imap.ResponseCodeInUse, imap.ResponseCodeLimit, imap.ResponseCodeServerBug:
		return refusals+1 >= actionMaxRefusals
	}
	if halfDone {
		return refusals+1 >= actionMaxRefusals
	}
	return refusals+1 >= actionMaxUnclearRefusals
}

func (s *Store) postponeActions(ctx context.Context, as []pendingAction, why error, tried bool) error {
	tx, err := s.actionTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var no *imap.Error
	refused := tried && (errors.As(why, &no) || errors.Is(why, errHungUp))
	for _, a := range as {
		wait := min(10*time.Second<<min(a.Attempts, 6), 10*time.Minute)
		if _, err := tx.ExecContext(ctx, `UPDATE pending_actions SET attempts=attempts+1, refusals=refusals+?, next_try=?, last_error=? WHERE id=? AND version=?`,
			boolInt(refused), time.Now().Add(wait).Unix(), SanitizeDiagErr(why), a.ID, a.Version); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// actionsFailed tells the app that the server refused actions, whose mails are back as they were.
func (e *Engine) actionsFailed(accountID string, count int, why error) {
	if e.events != nil && count > 0 {
		e.events.Publish("mail.actions.failed", backend.ActionsFailed{AccountID: accountID, Count: count, Error: why.Error()})
	}
}

// actionsAfterSync: the server just answered, so there is a network; what waits need not wait on.
func (e *Engine) actionsAfterSync(ctx context.Context, accountID string) {
	_, _ = e.store.db.ExecContext(ctx, `UPDATE pending_actions SET next_try=0 WHERE account_id=? AND refusals=0`, accountID) // the server wants the others to wait
	if due, err := e.store.pendingActions(ctx, accountID, false); err == nil && len(due) > 0 {
		e.kickActions()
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
	return m, e.store.queueAction(ctx, l) == nil
}
