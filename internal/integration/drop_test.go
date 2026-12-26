//go:build integration

package integration

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// Scenario 6: the connection breaks in the middle of a sync, an upload (APPEND) or a send. The
// next attempt must finish the job without losing or duplicating mail.

func TestConnectionDropDuringSync(t *testing.T) {
	forEachServer(t, false, func(t *testing.T, srv mailServer) {
		user := srv.newUser(t, "dropsync")
		provisionUser(t, srv, user)
		const n = 150
		seeded := make([]testMail, n)
		for i := range seeded {
			seeded[i] = newMail(user, fmt.Sprintf("Drop sync %03d", i))
			seeded[i].Body = strings.Repeat(fmt.Sprintf("line %d of a mail that makes the fetch long enough\n", i), 5)
		}
		appendRaw(t, srv, user, "INBOX", nil, seeded...)

		proxy := newFaultProxy(t, srv.IMAP)
		h := newHarness(t)
		in := accountInput(t, srv, user)
		in.IMAPPort = proxy.port()
		acc := h.addAccount(srv, in)

		// Cut the first sync's connection once the server has sent ~60 KB: in the middle of
		// fetching the envelopes (150 mails are several chunks of 50).
		proxy.arm(connPlan{downBytes: 60_000})
		_, err := h.eng.SyncAccount(ctxT(t, time.Minute), acc.ID, false)
		if proxy.cut.Load() == 0 {
			t.Fatalf("the proxy never cut the connection (sync err %v)", err)
		}
		if err == nil {
			t.Logf("%s: first sync reported no error despite the cut", srv.Name)
		} else {
			t.Logf("%s: first sync failed as expected: %v", srv.Name, err)
		}
		inbox := h.folderByType(acc.ID, "inbox")
		partial := len(h.messages(acc.ID, inbox.ID))
		t.Logf("%s: %d of %d mails stored before the cut", srv.Name, partial, n)

		h.sync(acc.ID)
		h.sync(acc.ID)
		local := h.messages(acc.ID, inbox.ID)
		seen := map[string]int{}
		for _, m := range local {
			seen[normMsgID(m.MessageID)]++
		}
		for _, s := range seeded {
			if seen[s.MessageID] != 1 {
				t.Errorf("%q stored %d times, want 1", s.Subject, seen[s.MessageID])
			}
		}
		if len(local) != n {
			t.Errorf("INBOX holds %d mails after recovery, want %d", len(local), n)
		}
		if st := mailboxState(t, srv, user, "INBOX"); len(st) != n {
			t.Errorf("server INBOX changed: %d mails", len(st))
		}
	})
}

func TestConnectionDropDuringDraftUpload(t *testing.T) {
	forEachServer(t, false, func(t *testing.T, srv mailServer) {
		user := srv.newUser(t, "dropappend")
		provisionUser(t, srv, user)
		proxy := newFaultProxy(t, srv.IMAP)
		h := newHarness(t)
		in := accountInput(t, srv, user)
		in.IMAPPort = proxy.port()
		acc := h.addAccount(srv, in)
		h.sync(acc.ID)

		subject := "Draft upload " + randHex(3)
		req := backend.ComposeRequest{
			AccountID:      acc.ID,
			To:             []string{"someone@" + itDomain},
			Subject:        subject,
			Body:           strings.Repeat("A long draft line that has to be uploaded with APPEND.\n", 6000), // ~330 KB
			IdempotencyKey: backend.NewIdempotencyKey(),
		}
		// Cut after ~100 KB from the client: in the middle of the APPEND literal.
		proxy.arm(connPlan{upBytes: 100_000})
		_, err := h.bc.ComposeDraft(ctxT(t, time.Minute), req)
		if proxy.cut.Load() == 0 {
			t.Fatalf("the proxy never cut the upload (draft err %v)", err)
		}
		if err != nil {
			t.Logf("%s: draft upload failed as expected: %v", srv.Name, err)
			if _, n := findBySubject(mailboxState(t, srv, user, "Drafts"), subject); n != 0 {
				t.Fatalf("a broken upload left %d drafts on the server", n)
			}
		} else {
			t.Logf("%s: the engine recovered from the cut by itself", srv.Name)
		}

		// The app retries with the same idempotency key (a no-op when the first call succeeded).
		if _, err := h.bc.ComposeDraft(ctxT(t, time.Minute), req); err != nil {
			t.Fatalf("retry: %v", err)
		}
		if _, n := findBySubject(mailboxState(t, srv, user, "Drafts"), subject); n != 1 {
			t.Fatalf("after the retry the server holds %d drafts, want 1", n)
		}
		raw := fetchRaw(t, srv, user, "Drafts", subject)
		if !strings.Contains(string(raw), "uploaded with APPEND") || len(raw) < 300_000 {
			t.Errorf("stored draft is incomplete (%d bytes)", len(raw))
		}
	})
}

func TestConnectionDropDuringSend(t *testing.T) {
	srv := smtpServer(t)
	alice, bob := srv.newUser(t, "dropsend"), srv.newUser(t, "droprcpt")
	provisionUser(t, srv, alice)
	provisionUser(t, srv, bob)
	proxy := newFaultProxy(t, srv.SMTP)
	h := newHarness(t)
	in := accountInput(t, srv, alice)
	in.SMTPPort = proxy.port()
	acc := h.addAccount(srv, in)
	h.sync(acc.ID)
	ctx := ctxT(t, 3*time.Minute)

	countAtBob := func(subject string) int {
		_, n := findBySubject(mailboxState(t, srv, bob, "INBOX"), subject)
		return n
	}

	t.Run("undo countdown", func(t *testing.T) {
		send := func(subject string, seconds int) backend.ComposeResult {
			t.Helper()
			raw, err := h.bc.ComposeSend(ctx, backend.ComposeRequest{AccountID: acc.ID, To: []string{bob}, Subject: subject, Body: "undo", UndoSeconds: seconds})
			if err != nil {
				t.Fatal(err)
			}
			return backend.ParseComposeResult(raw)
		}
		back, stays := "Undone "+randHex(3), "Not undone "+randHex(3)
		if ok, err := h.bc.OutboxReclaim(ctx, send(back, 30).OutboxID); err != nil || !ok {
			t.Fatalf("take back: %v, %v", ok, err)
		}
		res := send(stays, 1)
		waitFor(t, 30*time.Second, "delivery after the countdown", func() (bool, string) {
			h.eng.FlushOutbox(ctx)
			n := countAtBob(stays)
			return n == 1, fmt.Sprintf("%d copies", n)
		})
		if ok, _ := h.bc.OutboxReclaim(ctx, res.OutboxID); ok {
			t.Error("a delivered mail was taken back")
		}
		if n := countAtBob(back); n != 0 {
			t.Errorf("%d copies of the mail taken back", n)
		}
	})

	t.Run("server unreachable, then outbox", func(t *testing.T) {
		subject := "Send offline " + randHex(3)
		proxy.setDown(true)
		raw, err := h.bc.ComposeSend(ctx, backend.ComposeRequest{AccountID: acc.ID, To: []string{bob}, Subject: subject, Body: "queued while offline"})
		if err != nil {
			t.Fatalf("send while offline: %v (want it queued)", err)
		}
		if res := parseCompose(t, raw); !res.Queued || res.OutboxID == "" {
			t.Fatalf("send while offline: %+v, want queued in the outbox", res)
		}
		if n := countAtBob(subject); n != 0 {
			t.Fatalf("%d copies arrived although the server was unreachable", n)
		}
		proxy.setDown(false)
		sent, remaining := h.eng.FlushOutboxNow(ctx)
		if sent != 1 || remaining != 0 {
			t.Fatalf("flush: sent %d, remaining %d", sent, remaining)
		}
		waitFor(t, 30*time.Second, "delivery after flush", func() (bool, string) {
			n := countAtBob(subject)
			return n == 1, fmt.Sprintf("%d copies", n)
		})
		// Flushing again sends nothing twice.
		if s, _ := h.eng.FlushOutboxNow(ctx); s != 0 {
			t.Errorf("second flush sent %d mails", s)
		}
		if n := countAtBob(subject); n != 1 {
			t.Errorf("%d copies after the second flush, want 1", n)
		}
		if _, n := findBySubject(mailboxState(t, srv, alice, "Sent"), subject); n != 1 {
			t.Errorf("%d Sent copies, want 1", n)
		}
	})

	t.Run("cut during DATA", func(t *testing.T) {
		subject := "Send cut " + randHex(3)
		body := strings.Repeat("A long line of a mail whose upload breaks off.\n", 8000) // ~380 KB
		proxy.arm(connPlan{upBytes: 120_000})
		raw, err := h.bc.ComposeSend(ctx, backend.ComposeRequest{AccountID: acc.ID, To: []string{bob}, Subject: subject, Body: body})
		if proxy.cut.Load() == 0 {
			t.Fatalf("the proxy never cut the SMTP upload")
		}
		queued := false
		switch {
		case err != nil:
			// The engine could not tell whether the server took the mail (outcome unknown): it
			// must not resend on its own.
			t.Logf("send after cut: error %v", err)
		default:
			res := parseCompose(t, raw)
			if !res.Queued {
				t.Fatalf("send reported %+v although the upload broke off", res)
			}
			queued = true
			t.Logf("send after cut: queued in the outbox")
		}
		// A body that broke off before the final dot is never delivered.
		if n := countAtBob(subject); n != 0 {
			t.Fatalf("%d (truncated) copies delivered after a cut before the final dot", n)
		}
		sent, _ := h.eng.FlushOutboxNow(ctx)
		if queued {
			if sent != 1 {
				t.Fatalf("flush sent %d mails, want the queued one", sent)
			}
			waitFor(t, 30*time.Second, "delivery after flush", func() (bool, string) {
				n := countAtBob(subject)
				return n == 1, fmt.Sprintf("%d copies", n)
			})
			got := fetchRaw(t, srv, bob, "INBOX", subject)
			if !strings.Contains(string(got), "upload breaks off") || len(got) < 370_000 {
				t.Errorf("delivered mail is incomplete (%d bytes)", len(got))
			}
		} else if sent != 0 {
			t.Fatalf("an outcome-unknown mail was resent automatically (%d)", sent)
		}
		if n := countAtBob(subject); n > 1 {
			t.Fatalf("%d copies delivered, want at most 1", n)
		}
	})
}

// Actions while the server is away show at once and reach it later, each mail exactly once.
func TestActionsWhileOffline(t *testing.T) {
	forEachServer(t, false, func(t *testing.T, srv mailServer) {
		user := srv.newUser(t, "offline")
		provisionUser(t, srv, user, "Projects")
		moved, starred, undone := newMail(user, "Offline move"), newMail(user, "Offline star"), newMail(user, "Offline undo")
		appendRaw(t, srv, user, "INBOX", nil, moved, starred, undone)

		proxy := newFaultProxy(t, srv.IMAP)
		h := newHarness(t)
		in := accountInput(t, srv, user)
		in.IMAPPort = proxy.port()
		acc := h.addAccount(srv, in)
		h.sync(acc.ID)
		inbox := h.folderByType(acc.ID, "inbox")
		projects := h.folderByPath(acc.ID, "Projects")
		ctx := ctxT(t, 3*time.Minute)

		proxy.setDown(true)
		act := func(subject string, req backend.MessageActionsRequest) {
			t.Helper()
			if _, err := h.bc.MessageActions(ctx, h.messageBySubject(acc.ID, inbox.ID, subject).ID, req); err != nil {
				t.Fatalf("offline action on %q: %v", subject, err)
			}
		}
		act(moved.Subject, backend.MessageActionsRequest{MoveToPath: "Projects"})
		act(starred.Subject, backend.MessageActionsRequest{Flagged: ptr(true), Read: ptr(true)})
		act(undone.Subject, backend.MessageActionsRequest{MoveToPath: "Projects"})
		if _, err := h.bc.UndoMove(ctx, backend.UndoMoveRequest{Items: []backend.UndoMoveItem{{
			AccountID: acc.ID, MessageID: undone.MessageID, FromFolderPath: "INBOX", ToFolderPath: "Projects",
		}}}); err != nil {
			t.Fatalf("offline undo: %v", err)
		}
		local := func(when string) {
			t.Helper()
			if in, pr := h.messages(acc.ID, inbox.ID), h.messages(acc.ID, projects.ID); len(in) != 2 || len(pr) != 1 || pr[0].Subject != moved.Subject {
				t.Errorf("%s: %d mails in INBOX, %d in Projects, want 2 and 1", when, len(in), len(pr))
			}
		}
		local("offline")

		proxy.setDown(false)
		h.sync(acc.ID)
		if err := h.eng.FlushActions(ctx, acc.ID, true); err != nil {
			t.Fatalf("sending the waiting actions: %v", err)
		}
		h.sync(acc.ID)
		local("online again")
		serverInbox := mailboxState(t, srv, user, "INBOX")
		if s, n := findBySubject(serverInbox, starred.Subject); n != 1 || !s.Flagged || !s.Seen || len(serverInbox) != 2 {
			t.Errorf("server INBOX: %v", serverInbox)
		}
		if pr := mailboxState(t, srv, user, "Projects"); len(pr) != 1 || pr[0].Subject != moved.Subject {
			t.Errorf("server Projects: %v", pr)
		}
	})
}
