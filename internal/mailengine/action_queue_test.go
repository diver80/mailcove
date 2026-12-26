package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/diver80/mailcove/internal/backend"
)

// queueEngine is poolEngine with its server going away and coming back.
type queueEngine struct {
	*Engine
	t       *testing.T
	accID   string
	msgs    []StoredMessage
	offline func(bool)
	mode    *atomic.Int32
}

func newQueueEngine(t *testing.T, caps ...imap.Cap) queueEngine {
	eng, acc, mode, _, msgs := poolEngine(t, caps...)
	q := queueEngine{Engine: eng, mode: mode, t: t, accID: acc.ID, msgs: msgs}
	q.offline = func(off bool) {
		if off {
			mode.Store(proxyGone)
		} else {
			mode.Store(proxyPass)
		}
		eng.imapPool.drop("")
	}
	if !eng.canQueue() {
		t.Fatal("the engine cannot queue")
	}
	return q
}

func (q queueEngine) act(m StoredMessage, action map[string]any) {
	q.t.Helper()
	action["id"], action["queue"] = m.ID, true
	start := time.Now()
	if _, err := q.rpcMessagesActions(context.Background(), action); err != nil {
		q.t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		q.t.Fatalf("took %s", d)
	}
}

// flush sends the queue now, whatever the background does.
func (q queueEngine) flush() {
	q.t.Helper()
	q.wg.Wait()
	if err := q.settleActions(context.Background(), q.accID); err != nil {
		q.t.Fatal(err)
	}
	q.wg.Wait()
}

func (q queueEngine) sync() {
	q.t.Helper()
	if _, err := q.SyncAccount(context.Background(), q.accID, false); err != nil {
		q.t.Fatal(err)
	}
	q.wg.Wait()
}

// local is what the app shows of a mail: "folder read flagged", one per copy.
func (q queueEngine) local(m StoredMessage) string {
	q.t.Helper()
	return q.rows(`SELECT folder_path, read, flagged FROM messages WHERE message_id=? ORDER BY folder_path`, m.MessageID)
}

func (q queueEngine) rows(query string, args ...any) string {
	rows, err := q.store.db.Query(query, args...)
	if err != nil {
		q.t.Fatal(err)
	}
	defer rows.Close()
	out := ""
	for rows.Next() {
		var f string
		var r, s int
		_ = rows.Scan(&f, &r, &s)
		out += fmt.Sprintf("%s %d %d;", f, r, s)
	}
	return out
}

// server is the same on the server, asked with a fresh local store.
func (q queueEngine) server(m StoredMessage) string {
	q.t.Helper()
	ctx := context.Background()
	acc, _ := q.findAccount(q.accID)
	c, err := dialIMAP(ctx, acc, "pw", nil)
	if err != nil {
		q.t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	out := ""
	for _, folder := range []string{"Archive", "INBOX", "Trash"} {
		if uid, _ := findMovedMail(c, folder, cleanMsgID(m.MessageID)); uid > 0 {
			got, err := flagsOf(c, uid)
			if err != nil {
				q.t.Fatal(err)
			}
			r, f := parseIMAPFlags(got)
			out += fmt.Sprintf("%s %d %d;", folder, boolInt(r), boolInt(f))
		}
	}
	return out
}

// flagsOf reads the flags in the folder that is selected.
func flagsOf(c *imapclient.Client, uid uint32) ([]imap.Flag, error) {
	got, err := c.Fetch(imap.UIDSetNum(imap.UID(uid)), &imap.FetchOptions{UID: true, Flags: true}).Collect()
	if err != nil || len(got) == 0 {
		return nil, err
	}
	return got[0].Flags, nil
}

func (q queueEngine) check(what string, m StoredMessage, wantLocal, wantServer string) {
	q.t.Helper()
	if got := q.local(m); got != wantLocal {
		q.t.Errorf("%s: shows %q, want %q", what, got, wantLocal)
	}
	if wantServer != "" {
		if got := q.server(m); got != wantServer {
			q.t.Errorf("%s: the server has %q, want %q", what, got, wantServer)
		}
	}
}

func (q queueEngine) waiting() int {
	as, err := q.store.pendingActions(context.Background(), "", true)
	if err != nil {
		q.t.Fatal(err)
	}
	return len(as)
}

func TestActionsWorkOffline(t *testing.T) {
	for name, caps := range serverKinds {
		t.Run(name, func(t *testing.T) { testActionsWorkOffline(t, newQueueEngine(t, caps...)) })
	}
}

func testActionsWorkOffline(t *testing.T, q queueEngine) {
	ctx := context.Background()
	q.offline(true)
	archived, starred, read, back, twice := q.msgs[0], q.msgs[1], q.msgs[2], q.msgs[3], q.msgs[4]
	q.act(archived, map[string]any{"archive": true})
	q.act(starred, map[string]any{"flagged": true})
	q.act(read, map[string]any{"read": true})
	q.act(back, map[string]any{"archive": true})
	q.act(back, map[string]any{"moveToPath": "INBOX"})
	q.act(twice, map[string]any{"archive": true})
	q.act(twice, map[string]any{"flagged": true})
	q.check("archived", archived, "Archive 0 0;", "")
	q.check("starred", starred, "INBOX 0 1;", "")
	q.check("read", read, "INBOX 1 0;", "")
	q.check("back again", back, "INBOX 0 0;", "")
	q.check("archived and starred", twice, "Archive 0 1;", "")
	if m, err := q.store.GetMessage(ctx, archived.ID); err != nil || m.FolderPath != "Archive" {
		t.Fatalf("the open mail is gone: %v", err)
	}
	q.wg.Wait()
	if q.waiting() == 0 {
		t.Fatal("nothing waits although the server is away")
	}
	// It survives a restart, as it is in the database; then the network returns.
	q.offline(false)
	q.sync() // finds the actions waiting and sends them
	q.flush()
	for range 2 { // and no later sync takes anything back
		q.check("archived", archived, "Archive 0 0;", "Archive 0 0;")
		q.check("starred", starred, "INBOX 0 1;", "INBOX 0 1;")
		q.check("read", read, "INBOX 1 0;", "INBOX 1 0;")
		q.check("back again", back, "INBOX 0 0;", "INBOX 0 0;")
		q.check("archived and starred", twice, "Archive 0 1;", "Archive 0 1;")
		q.sync()
	}
	if n := q.waiting(); n != 0 {
		t.Fatalf("%d still wait", n)
	}
	// Moved mails have a real place again: opening and moving on works.
	m, err := q.store.GetMessageHeader(ctx, archived.ID)
	if err != nil || m.UID >= localUIDs {
		t.Fatalf("%+v %v", m, err)
	}
	acc, _ := q.findAccount(q.accID)
	if full, err := q.fetchMessageBodyIMAP(ctx, acc, m); err != nil || full.BodyText == "" {
		t.Fatalf("body: %v", err)
	}
}

// A sync that runs while actions wait sees the old state on the server and must not bring it back.
func TestSyncKeepsWaitingActions(t *testing.T) {
	q := newQueueEngine(t)
	ctx := context.Background()
	q.SetWorkersPaused(true) // nothing is sent in the background
	q.act(q.msgs[0], map[string]any{"archive": true})
	q.act(q.msgs[1], map[string]any{"flagged": true, "read": true})
	acc, _ := q.findAccount(q.accID)
	if full, err := q.fetchMessageBodyIMAP(ctx, acc, mustMessage(t, q.Engine, q.msgs[0].ID)); err != nil || full.BodyText == "" {
		t.Fatalf("a moved mail cannot be read: %v", err)
	}
	q.sync()
	q.check("archived", q.msgs[0], "Archive 0 0;", "INBOX 0 0;")
	q.check("starred", q.msgs[1], "INBOX 1 1;", "INBOX 0 0;")
	q.SetWorkersPaused(false)
	q.flush()
	q.check("archived", q.msgs[0], "Archive 0 0;", "Archive 0 0;")
	q.check("starred", q.msgs[1], "INBOX 1 1;", "INBOX 1 1;")
}

func mustMessage(t *testing.T, e *Engine, id string) StoredMessage {
	t.Helper()
	m, err := e.store.GetMessageHeader(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestBatchAndUndo(t *testing.T) {
	for name, caps := range serverKinds {
		t.Run(name, func(t *testing.T) { testBatchAndUndo(t, newQueueEngine(t, caps...)) })
	}
}

func testBatchAndUndo(t *testing.T, q queueEngine) {
	ctx := context.Background()
	batch := func(offline bool) {
		t.Helper()
		q.offline(offline)
		var items []backend.BatchActionItem
		var undo []backend.UndoMoveItem
		for _, m := range q.msgs[:3] {
			var id string
			if err := q.store.db.QueryRow(`SELECT id FROM messages WHERE message_id=?`, m.MessageID).Scan(&id); err != nil {
				t.Fatal(err)
			}
			items = append(items, backend.BatchActionItem{ID: id})
			undo = append(undo, backend.UndoMoveItem{AccountID: q.accID, MessageID: m.MessageID, FromFolderPath: "INBOX", ToFolderPath: "Archive"})
		}
		raw, err := q.rpcMessagesBatchActions(ctx, backend.BatchActionsRequest{Items: items, Action: backend.MessageActionsRequest{Archive: true, Queue: true}})
		var res backend.BatchActionsResponse
		if _ = json.Unmarshal(raw, &res); err != nil || len(res.OKIDs) != 3 || len(res.MovedTargetPath) != 3 {
			t.Fatalf("%s %v", raw, err)
		}
		if !offline {
			q.flush()
			for _, m := range q.msgs[:3] {
				q.check("batch", m, "Archive 0 0;", "Archive 0 0;")
			}
		}
		raw, err = q.rpcMessagesUndoMove(ctx, backend.UndoMoveRequest{Items: undo, Queue: true})
		var back backend.UndoMoveResponse
		if _ = json.Unmarshal(raw, &back); err != nil || back.Restored != 3 {
			t.Fatalf("%s %v", raw, err)
		}
		for _, m := range q.msgs[:3] {
			q.check("undone", m, "INBOX 0 0;", "")
		}
		q.offline(false)
		q.flush()
		q.sync()
		for _, m := range q.msgs[:3] {
			q.check("undone", m, "INBOX 0 0;", "INBOX 0 0;")
		}
	}
	batch(false)
	batch(true)
}

// The user changes their mind while the server is moving the mail.
func TestChangedWhileOnItsWay(t *testing.T) {
	for name, caps := range serverKinds {
		t.Run(name, func(t *testing.T) { testChangedWhileOnItsWay(t, newQueueEngine(t, caps...)) })
	}
}

func testChangedWhileOnItsWay(t *testing.T, q queueEngine) {
	ctx := context.Background()
	q.SetWorkersPaused(true)
	for i, known := range []bool{true, false} { // the server tells the new UID, or not
		m := q.msgs[i]
		q.act(m, map[string]any{"archive": true})
		sent, _ := q.store.pendingActionOf(ctx, m.ID)
		q.act(m, map[string]any{"moveToPath": "INBOX", "flagged": true})
		acc, _ := q.findAccount(q.accID)
		c, err := q.borrowIMAP(ctx, acc, "pw")
		if err != nil {
			t.Fatal(err)
		}
		uid, validity, err := sendActionGroup(c, []pendingAction{sent})
		if err != nil {
			t.Fatal(err)
		}
		if !known {
			uid = 0
		}
		if _, err := q.actionsDone(ctx, c, []pendingAction{sent}, uid, validity); err != nil {
			t.Fatal(err)
		}
		q.returnIMAP(ctx, c)
		q.check("in between", m, "INBOX 0 1;", "Archive 0 0;")
		q.flush()
		q.sync()
		q.check("in the end", m, "INBOX 0 1;", "INBOX 0 1;")
	}
}

// What the server refuses is taken back and reported.
func TestRefusedActionIsTakenBack(t *testing.T) {
	q := newQueueEngine(t)
	sub, events := q.Events().Subscribe()
	defer q.Events().Unsubscribe(sub)
	q.act(q.msgs[0], map[string]any{"moveToPath": "Nowhere", "read": true})
	q.wg.Wait()
	_ = q.FlushActions(context.Background(), "", true)
	q.wg.Wait()
	q.check("refused", q.msgs[0], "INBOX 1 0;", "INBOX 1 0;") // reading was not refused
	if q.waiting() != 0 {
		t.Fatal("it waits forever")
	}
	for {
		select {
		case ev := <-events:
			if ev.Event == "mail.actions.failed" {
				return
			}
		case <-time.After(2 * time.Second):
			t.Fatal("nobody was told")
		}
	}
}

// Who needs the server (agents, emptying the trash) gets its answer, after what waits.
func TestServerFirstAfterQueue(t *testing.T) {
	q := newQueueEngine(t)
	ctx := context.Background()
	q.SetWorkersPaused(true)
	q.act(q.msgs[0], map[string]any{"archive": true})
	if _, err := q.rpcMessagesActions(ctx, map[string]any{"id": q.msgs[0].ID, "moveToPath": "INBOX"}); err != nil {
		t.Fatal(err)
	}
	q.sync()
	q.check("moved by an agent", q.msgs[0], "INBOX 0 0;", "INBOX 0 0;")
	q.offline(true)
	q.act(q.msgs[1], map[string]any{"archive": true})
	if _, err := q.rpcMessagesActions(ctx, map[string]any{"id": q.msgs[1].ID, "flagged": true}); err == nil {
		t.Fatal("claims to have reached the server")
	}
	// Read-only: nothing is sent.
	q.offline(false)
	cfg := q.loadConfig()
	cfg.Mailbox.ReadOnly = true
	if err := q.saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := q.FlushActions(ctx, "", true); err == nil || q.waiting() != 1 {
		t.Fatalf("%v, %d waiting", err, q.waiting())
	}
}

var serverKinds = map[string][]imap.Cap{"copies": nil, "moves": {imap.CapMove, imap.CapUIDPlus}}

// A server without MOVE copies the mail, then the connection breaks: the next try makes no second copy.
func TestRetryMakesNoSecondCopy(t *testing.T) {
	q := newQueueEngine(t)
	q.mode.Store(proxyNoDel)
	q.act(q.msgs[0], map[string]any{"archive": true})
	q.wg.Wait()
	if q.waiting() != 1 {
		t.Fatal("nothing waits")
	}
	q.offline(false)
	q.flush()
	q.sync()
	q.check("archived", q.msgs[0], "Archive 0 0;", "Archive 0 0;")
}

// The mail that is open keeps its ID for the app when the server gives it a new place.
func TestMovedMailKeepsAnswering(t *testing.T) {
	q := newQueueEngine(t, imap.CapMove, imap.CapUIDPlus)
	ctx := context.Background()
	q.act(q.msgs[0], map[string]any{"archive": true})
	q.flush()
	m := mustMessage(t, q.Engine, q.msgs[0].ID)
	if m.ID == q.msgs[0].ID || m.FolderPath != "Archive" || m.UID >= localUIDs {
		t.Fatalf("%+v", m)
	}
	raw, err := q.rpcMessagesBatchActions(ctx, backend.BatchActionsRequest{Items: []backend.BatchActionItem{{ID: q.msgs[0].ID}}, Action: backend.MessageActionsRequest{Trash: true, Queue: true}})
	var res backend.BatchActionsResponse
	if _ = json.Unmarshal(raw, &res); err != nil || len(res.OKIDs) != 1 || res.OKIDs[0] != q.msgs[0].ID {
		t.Fatalf("%s %v", raw, err)
	}
	q.flush()
	q.check("trashed", q.msgs[0], "Trash 1 0;", "Trash 1 0;")
}
