package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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

// server is the same on the server.
func (q queueEngine) server(m StoredMessage) string {
	q.t.Helper()
	out := ""
	q.raw(func(c *imapclient.Client) {
		for _, folder := range []string{"Archive", "INBOX", "Trash"} {
			sel, err := c.Select(folder, nil).Wait()
			if err != nil {
				q.t.Fatal(err)
			}
			if sel.NumMessages == 0 {
				continue
			}
			var all imap.SeqSet
			all.AddRange(1, 0)
			got, err := c.Fetch(all, &imap.FetchOptions{Envelope: true, Flags: true}).Collect()
			if err != nil {
				q.t.Fatal(err)
			}
			for _, s := range got {
				if cleanMsgID(s.Envelope.MessageID) == cleanMsgID(m.MessageID) && s.Envelope.Subject == m.Subject {
					r, f := parseIMAPFlags(s.Flags)
					out += fmt.Sprintf("%s %d %d;", folder, boolInt(r), boolInt(f))
				}
			}
		}
	})
	return out
}

// raw talks to the server without the engine.
func (q queueEngine) raw(do func(*imapclient.Client)) {
	q.t.Helper()
	mode := q.mode.Swap(proxyPass)
	defer q.mode.Store(mode)
	acc, _ := q.findAccount(q.accID)
	c, err := dialIMAP(context.Background(), acc, "pw", nil)
	if err != nil {
		q.t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	do(c)
}

func (q queueEngine) append(folder, messageID, subject string) {
	q.t.Helper()
	q.raw(func(c *imapclient.Client) {
		mail := fmt.Sprintf("From: a@b.de\r\nTo: me@example.org\r\nSubject: %s\r\nMessage-ID: <%s>\r\n\r\nText\r\n", subject, messageID)
		cmd := c.Append(folder, int64(len(mail)), nil)
		_, _ = cmd.Write([]byte(mail))
		_ = cmd.Close()
		if _, err := cmd.Wait(); err != nil {
			q.t.Fatal(err)
		}
	})
}

// bySubject is the local mail with that subject.
func (q queueEngine) bySubject(subject string) StoredMessage {
	q.t.Helper()
	var id string
	if err := q.store.db.QueryRow(`SELECT id FROM messages WHERE subject=?`, subject).Scan(&id); err != nil {
		q.t.Fatalf("%s: %v", subject, err)
	}
	return mustMessage(q.t, q.Engine, id)
}

func (q queueEngine) undo(ms ...StoredMessage) {
	q.t.Helper()
	req := backend.UndoMoveRequest{Queue: true}
	for _, m := range ms {
		req.Items = append(req.Items, backend.UndoMoveItem{AccountID: q.accID, MessageID: m.MessageID, FromFolderPath: "INBOX", ToFolderPath: "Archive"})
	}
	raw, err := q.rpcMessagesUndoMove(context.Background(), req)
	var res backend.UndoMoveResponse
	if _ = json.Unmarshal(raw, &res); err != nil || res.Restored != len(ms) {
		q.t.Fatalf("%s %v", raw, err)
	}
}

// tryFlush sends the queue once, which may fail.
func (q queueEngine) tryFlush() {
	q.wg.Wait()
	_ = q.FlushActions(context.Background(), "", true)
	q.wg.Wait()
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

// shows wants the mail among the local ones. Until the queue has found out what became of a move
// without an answer, a sync may show the server's copy as well.
func (q queueEngine) shows(what string, m StoredMessage, want string) {
	q.t.Helper()
	if got := q.local(m); !strings.Contains(got, want) {
		q.t.Errorf("%s: shows %q, want %q in it", what, got, want)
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
		acc, _ := q.findAccount(q.accID)
		c, err := q.borrowIMAP(ctx, acc, "pw")
		if err != nil {
			t.Fatal(err)
		}
		st, err := c.Status("Archive", &imap.StatusOptions{UIDNext: true, UIDValidity: true}).Wait()
		if err != nil {
			t.Fatal(err)
		}
		waiting, _ := q.store.pendingActionOf(ctx, m.ID)
		sent, err := q.store.claimActions(ctx, []pendingAction{waiting}, "Archive", uint32(st.UIDNext), st.UIDValidity)
		if err != nil || len(sent) != 1 {
			t.Fatal(sent, err)
		}
		if _, err := c.Select("INBOX", nil).Wait(); err != nil {
			t.Fatal(err)
		}
		uids, validity, err := moveMessagesUID(c, imap.UIDSetNum(actionUIDs(sent)...), "Archive")
		if err != nil {
			t.Fatal(err)
		}
		q.act(m, map[string]any{"moveToPath": "INBOX", "flagged": true})
		if !known {
			uids = nil
		}
		s := actionSender{e: q.Engine, ctx: ctx, accountID: q.accID, c: c}
		if err := s.book(sent, uids, validity); err != nil {
			t.Fatal(err)
		}
		q.store.releaseActions(ctx)
		q.returnIMAP(ctx, c)
		q.check("in between", m, "INBOX 0 1;", "Archive 0 0;")
		q.sync() // the old place is empty, which must not take the mail away
		q.shows("after a sync", m, "INBOX 0 1;")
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

// "Delete" twice is not "delete for good": that needs the user's word.
func TestTrashingTwiceKeepsTheMail(t *testing.T) {
	for name, caps := range serverKinds {
		t.Run(name, func(t *testing.T) {
			q := newQueueEngine(t, caps...)
			ctx := context.Background()
			m := q.msgs[0]
			for range 2 {
				q.act(m, map[string]any{"trash": true, "expectedMessageId": m.MessageID})
			}
			q.flush()
			q.act(m, map[string]any{"trash": true})
			req := backend.BatchActionsRequest{Items: []backend.BatchActionItem{{ID: m.ID}}, Action: backend.MessageActionsRequest{Trash: true, Queue: true}}
			if _, err := q.rpcMessagesBatchActions(ctx, req); err != nil {
				t.Fatal(err)
			}
			q.flush()
			q.check("trashed again and again", m, "Trash 1 0;", "Trash 1 0;")

			// For good, several at once that were only just trashed; the answer has the caller's IDs.
			req.Items = nil
			q.SetWorkersPaused(true)
			for _, m := range q.msgs[1:4] {
				q.act(m, map[string]any{"trash": true})
				req.Items = append(req.Items, backend.BatchActionItem{ID: m.ID})
			}
			req.Action.Permanent = true
			raw, err := q.rpcMessagesBatchActions(ctx, req)
			var res backend.BatchActionsResponse
			if _ = json.Unmarshal(raw, &res); err != nil || len(res.OKIDs) != 3 || res.OKIDs[0] != q.msgs[1].ID {
				t.Fatalf("%s %v", raw, err)
			}
			for _, m := range q.msgs[1:4] {
				if got := q.local(m) + q.server(m); got != "" {
					t.Errorf("deleted for good, but still there: %s", got)
				}
			}
			q.check("the other one", m, "Trash 1 0;", "Trash 1 0;")
		})
	}
}

// The folder was made anew on the server: its UID 1 is another mail now, which nothing may touch.
func TestFolderMadeAnewWhileWaiting(t *testing.T) {
	for _, syncFirst := range []bool{false, true} {
		q := newQueueEngine(t, imap.CapMove, imap.CapUIDPlus)
		q.raw(func(c *imapclient.Client) {
			if err := c.Create("F", nil).Wait(); err != nil {
				t.Fatal(err)
			}
		})
		q.append("F", "old@x", "Old mail")
		q.sync()
		old := q.bySubject("Old mail")
		q.SetWorkersPaused(true)
		q.act(old, map[string]any{"archive": true})
		q.raw(func(c *imapclient.Client) {
			if err := c.Delete("F").Wait(); err != nil {
				t.Fatal(err)
			}
			if err := c.Create("F", nil).Wait(); err != nil {
				t.Fatal(err)
			}
		})
		q.append("F", "important@x", "Important")
		if !syncFirst {
			q.tryFlush()
		}
		q.sync()
		q.tryFlush()
		q.sync()
		if n := q.waiting(); n != 0 {
			t.Errorf("%d still wait", n)
		}
		important := q.bySubject("Important")
		q.check("the new mail", important, "F 0 0;", "")
		q.check("the old mail", old, "", "")
		q.raw(func(c *imapclient.Client) {
			if sel, err := c.Select("F", nil).Wait(); err != nil || sel.NumMessages != 1 {
				t.Errorf("%+v %v", sel, err)
			}
		})
	}
}

// Another mail with the same Message-ID in the target is not our copy, whatever failed before.
func TestSameMessageIDInTheTarget(t *testing.T) {
	for name, caps := range serverKinds {
		for _, mode := range []int32{proxyGone, proxyNoDel, proxyMoved} {
			t.Run(fmt.Sprint(name, mode), func(t *testing.T) {
				q := newQueueEngine(t, caps...)
				q.append("Archive", "same@x", "January")
				q.append("INBOX", "same@x", "February")
				q.sync()
				feb := q.bySubject("February")
				q.imapPool.drop("")
				q.mode.Store(mode)
				q.act(feb, map[string]any{"archive": true})
				q.tryFlush()
				q.offline(false)
				q.flush()
				q.sync()
				q.check("February", feb, "Archive 0 0;Archive 0 0;", "Archive 0 0;") // locally by Message-ID, so both
				q.check("January", q.bySubject("January"), "Archive 0 0;Archive 0 0;", "Archive 0 0;")
			})
		}
	}
}

// The answer to a move is lost, and the user acts before the next try.
func TestActingAfterALostAnswer(t *testing.T) {
	for name, caps := range serverKinds {
		mode := int32(proxyNoDel)
		if caps != nil {
			mode = proxyMoved
		}
		for _, undo := range []bool{false, true} {
			for _, syncFirst := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s undo=%v sync=%v", name, undo, syncFirst), func(t *testing.T) {
					q := newQueueEngine(t, caps...)
					ms := q.msgs[:3]
					q.SetWorkersPaused(true)
					for _, m := range ms {
						q.act(m, map[string]any{"archive": true})
					}
					q.mode.Store(mode)
					q.tryFlush()
					if n := q.waiting(); n != 3 {
						t.Fatalf("%d wait", n)
					}
					q.offline(true)
					want := "Archive 0 1;"
					if undo {
						want = "INBOX 0 0;"
						q.undo(ms...)
					} else {
						for _, m := range ms {
							q.act(m, map[string]any{"flagged": true})
						}
					}
					q.offline(false)
					if syncFirst {
						q.sync()
						for _, m := range ms {
							q.shows("after a sync", m, want)
						}
					}
					q.flush()
					for range 2 {
						for _, m := range ms {
							q.check("in the end", m, want, want)
						}
						q.sync()
					}
				})
			}
		}
	}
}

// Whatever acts on the server directly must not take a mail for done that the server has elsewhere.
func TestBatchReportsMailsWithoutAPlace(t *testing.T) {
	q := newQueueEngine(t)
	acc, _ := q.findAccount(q.accID)
	m := q.msgs[0]
	m.UID = localUIDs
	res := q.applyBatchActionsIMAP(context.Background(), acc, []folderBatchOp{{FolderPath: "INBOX", Messages: []StoredMessage{m}, PermanentDelete: true}})
	if len(res) != 1 || res[0].Err == nil || len(res[0].SucceededUIDs) != 0 {
		t.Fatalf("%+v", res)
	}
}

// The app and its MCP server share the database: what one is sending, the other leaves alone.
func TestTwoProcessesShareTheQueue(t *testing.T) {
	q := newQueueEngine(t)
	ctx := context.Background()
	q.SetWorkersPaused(true)
	q.act(q.msgs[0], map[string]any{"archive": true})
	as, err := q.store.pendingActions(ctx, "", true)
	if err != nil || len(as) != 1 {
		t.Fatal(as, err)
	}
	other := &Store{db: q.store.db, leaseID: "other"}
	if got, err := other.claimActions(ctx, as, "", 0, 0); err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	q.tryFlush()
	q.check("being sent by the other", q.msgs[0], "Archive 0 0;", "INBOX 0 0;")
	if q.waiting() != 1 {
		t.Fatal("the entry is gone")
	}
	other.releaseActions(ctx)
	q.flush()
	q.check("released", q.msgs[0], "Archive 0 0;", "Archive 0 0;")
}

// The answer to a move is lost, and then the server is too busy to say what is in the target.
func TestBusyServerAfterALostAnswer(t *testing.T) {
	for name, caps := range serverKinds {
		for _, undo := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s undo=%v", name, undo), func(t *testing.T) {
				q := newQueueEngine(t, caps...)
				m, want := q.msgs[0], "Archive 0 0;"
				q.SetWorkersPaused(true)
				q.act(m, map[string]any{"archive": true})
				if q.mode.Store(proxyNoDel); caps != nil {
					q.mode.Store(proxyMoved)
				}
				q.tryFlush()
				if undo {
					want = "INBOX 0 0;"
					q.undo(m)
				}
				q.mode.Store(proxyBusy)
				for range 4 {
					q.tryFlush()
				}
				if q.waiting() != 1 {
					t.Fatal("it did not wait")
				}
				q.offline(false)
				q.flush()
				q.sync()
				q.check("in the end", m, want, want)
			})
		}
	}
}

// A mail the server hangs up on does not keep the others waiting, and is given up some time.
func TestOneMailCannotBlockTheQueue(t *testing.T) {
	q := newQueueEngine(t)
	q.SetWorkersPaused(true)
	q.mode.Store(proxyNoDel)
	q.act(q.msgs[0], map[string]any{"archive": true})
	q.act(q.msgs[1], map[string]any{"flagged": true})
	q.tryFlush()
	q.check("behind it", q.msgs[1], "INBOX 0 1;", "INBOX 0 1;")
	if q.waiting() != 1 {
		t.Fatalf("%d wait", q.waiting())
	}
	for range actionMaxRefusals {
		q.tryFlush()
	}
	if q.waiting() != 0 {
		t.Fatal("it is tried forever")
	}
	q.check("given up", q.msgs[0], "Archive 0 0;INBOX 0 0;", "Archive 0 0;INBOX 0 0;") // rather two than none
	// Without a network nothing is ever given up.
	q.offline(true)
	q.act(q.msgs[2], map[string]any{"archive": true})
	for range 2 * actionMaxRefusals {
		q.tryFlush()
	}
	q.check("offline", q.msgs[2], "Archive 0 0;", "INBOX 0 0;")
	if q.waiting() != 1 {
		t.Fatal("given up")
	}
}

// A mail alike one whose move has no known outcome waits for that first.
func TestTwinWaitsForALostAnswer(t *testing.T) {
	q := newQueueEngine(t)
	ctx := context.Background()
	for range 2 {
		q.append("INBOX", "twin@x", "Twin")
	}
	q.sync()
	q.SetWorkersPaused(true)
	rows, err := q.store.db.Query(`SELECT id FROM messages WHERE subject='Twin' ORDER BY uid`)
	if err != nil {
		t.Fatal(err)
	}
	var twins []StoredMessage
	var ids []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	_ = rows.Close()
	for _, id := range ids {
		twins = append(twins, mustMessage(t, q.Engine, id))
	}
	q.act(twins[0], map[string]any{"archive": true})
	q.mode.Store(proxyNoDel)
	q.tryFlush()
	q.mode.Store(proxyPass)
	q.act(twins[1], map[string]any{"archive": true})
	if err := q.FlushActions(ctx, "", false); err == nil { // the first waits for its time
		t.Error("the second did not wait")
	}
	q.flush()
	q.sync()
	q.check("both", twins[0], "Archive 0 0;Archive 0 0;", "Archive 0 0;Archive 0 0;")
}

// A sync whose view of the folder is older than a finished move leaves the moved mail alone.
func TestSyncKeepsMailsThatCameLater(t *testing.T) {
	q := newQueueEngine(t)
	for _, folder := range []string{"Archive", "INBOX"} { // an empty one, and one with mails
		m := q.msgs[0]
		m.FolderPath, m.FolderID, m.UID, m.MessageID = folder, FolderID(q.accID, folder), 77, "<later-"+folder+"@x>"
		m.ID = MessageStoreID(q.accID, folder, 77)
		if err := q.store.UpsertMessage(context.Background(), m); err != nil {
			t.Fatal(err)
		}
		q.sync()
		q.check("moved meanwhile", m, folder+" 0 0;", "")
	}
}

// Closing does not wait for an action somebody else is sending to a silent server.
func TestCloseDuringASilentFlush(t *testing.T) {
	q := newQueueEngine(t)
	q.SetWorkersPaused(true)
	q.act(q.msgs[0], map[string]any{"archive": true})
	q.offline(true)
	q.mode.Store(proxySilent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = q.FlushActions(ctx, "", true)
	}()
	time.Sleep(200 * time.Millisecond)
	q.SetWorkersPaused(false)
	q.kickActions()
	start := time.Now()
	_ = q.Close()
	<-done
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("closing took %s", d)
	}
}

// Quiet hours do not report a mail that was archived, sent to the server or not; and a sync does not
// hurry what the server refused.
func TestWaitingActionsElsewhere(t *testing.T) {
	q := newQueueEngine(t)
	ctx := context.Background()
	q.SetWorkersPaused(true)
	q.act(q.msgs[0], map[string]any{"archive": true})
	if got, err := q.StillUnread(ctx, []string{q.msgs[0].ID, q.msgs[1].ID}); err != nil || got[q.msgs[0].ID] || !got[q.msgs[1].ID] {
		t.Fatal(got, err)
	}
	later := time.Now().Add(time.Hour).Unix()
	if _, err := q.store.db.Exec(`UPDATE pending_actions SET refusals=1, next_try=?`, later); err != nil {
		t.Fatal(err)
	}
	q.sync()
	if due, err := q.store.pendingActions(ctx, "", false); err != nil || len(due) != 0 {
		t.Fatal("the sync made a refused action due", err)
	}
}

// Refused sign-ins say nothing about the actions: one broken connection later must not end them.
func TestRefusedSignInsGiveNothingUp(t *testing.T) {
	q := newQueueEngine(t)
	q.SetWorkersPaused(true)
	q.act(q.msgs[0], map[string]any{"archive": true})
	q.imapPool.drop("")
	q.mode.Store(proxyNoAuth)
	for range actionMaxRefusals + 1 {
		q.tryFlush()
	}
	if a, ok := q.store.pendingActionOf(context.Background(), q.msgs[0].ID); !ok || a.Refusals != 0 || a.Attempts == 0 {
		t.Fatalf("%v %+v", ok, a)
	}
	q.mode.Store(proxyNoDel)
	q.tryFlush()
	if q.waiting() != 1 {
		t.Fatal("given up after one broken connection")
	}
	q.offline(false)
	q.flush()
	q.sync()
	q.check("in the end", q.msgs[0], "Archive 0 0;", "Archive 0 0;")
}
