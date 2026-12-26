//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

func normMsgID(s string) string {
	return strings.Trim(strings.TrimSpace(s), "<>")
}

// Scenario 1: add an account, run the first sync, and compare folders and mails (incl. flags)
// with what the server holds.
func TestFirstSyncMatchesServer(t *testing.T) {
	forEachServer(t, false, func(t *testing.T, srv mailServer) {
		user := srv.newUser(t, "sync")
		provisionUser(t, srv, user, "Projects")
		plain := []testMail{newMail(user, "First sync: plain"), newMail(user, "Grüße – UTF-8 Ümlauts ✓")}
		plain[1].Body = "Hallo,\nÄÖÜ äöü ß € — ok\n"
		starred := newMail(user, "First sync: read and starred")
		project := newMail(user, "First sync: in Projects")
		appendRaw(t, srv, user, "INBOX", nil, plain...)
		appendRaw(t, srv, user, "INBOX", []imap.Flag{imap.FlagSeen, imap.FlagFlagged}, starred)
		appendRaw(t, srv, user, "Projects", nil, project)
		want := append(append([]testMail{}, plain...), starred)
		if srv.Name == "dovecot" {
			raw8 := newMail(user, "Raw UTF-8 header: Grüße ✓")
			raw8.RawUTF8Subject = true
			appendRaw(t, srv, user, "INBOX", nil, raw8)
			want = append(want, raw8)
		}
		if srv.hasSMTP() {
			viaSMTP := newMail(user, "First sync: delivered over SMTP")
			deliverSMTP(t, srv, user, viaSMTP)
			want = append(want, viaSMTP)
			waitFor(t, 30*time.Second, "SMTP delivery", func() (bool, string) {
				st := mailboxState(t, srv, user, "INBOX")
				return len(st) == len(want), fmt.Sprintf("%d mails in INBOX", len(st))
			})
		}

		h := newHarness(t)
		acc := h.addAccount(srv, accountInput(t, srv, user))
		if h.config().Mailbox.ReadOnly {
			t.Fatal("adding the first account must switch read-only off (onboarding)")
		}
		h.sync(acc.ID)

		// Folders: everything the server lists, with the right roles.
		for typ, path := range map[string]string{"inbox": "INBOX", "sent": "Sent", "drafts": "Drafts", "trash": "Trash", "junk": "Junk", "archive": "Archive"} {
			f := h.folderByType(acc.ID, typ)
			if folderPath(f) != path {
				t.Errorf("%s folder: path %q, want %q", typ, f.Path, path)
			}
			if srv.Name == "dovecot" && typ != "inbox" && typ != "archive" && !slices.Contains(f.SpecialUse, typ) {
				// Dovecot announces SPECIAL-USE (its default set has no \Archive), so these roles
				// must come from the server, not from the names.
				t.Errorf("%s folder: special-use %v does not carry the server's \\%s attribute", typ, f.SpecialUse, typ)
			}
		}
		h.folderByPath(acc.ID, "Projects")

		check := func(round string) {
			t.Helper()
			inbox := h.folderByType(acc.ID, "inbox")
			local := h.messages(acc.ID, inbox.ID)
			server := mailboxState(t, srv, user, "INBOX")
			if len(local) != len(server) || len(local) != len(want) {
				t.Fatalf("%s: INBOX has %d local / %d server mails, want %d", round, len(local), len(server), len(want))
			}
			byID := map[string]serverMsg{}
			for _, m := range server {
				byID[normMsgID(m.MessageID)] = m
			}
			seen := map[string]bool{}
			subjectOf := map[string]string{}
			for _, m := range local {
				id := normMsgID(m.MessageID)
				if seen[id] {
					t.Errorf("%s: duplicate local mail %s", round, id)
				}
				seen[id] = true
				subjectOf[id] = m.Subject
				sm, ok := byID[id]
				if !ok {
					t.Errorf("%s: local mail %q (%s) is not on the server", round, m.Subject, id)
					continue
				}
				if m.Read != sm.Seen || m.Flagged != sm.Flagged {
					t.Errorf("%s: %q read/starred = %v/%v, server %v/%v", round, m.Subject, m.Read, m.Flagged, sm.Seen, sm.Flagged)
				}
			}
			for _, w := range want {
				if !seen[w.MessageID] {
					t.Errorf("%s: seeded mail %q missing locally", round, w.Subject)
				} else if subjectOf[w.MessageID] != w.Subject {
					t.Errorf("%s: subject %q stored as %q", round, w.Subject, subjectOf[w.MessageID])
				}
			}
			projects := h.messages(acc.ID, h.folderByPath(acc.ID, "Projects").ID)
			if len(projects) != 1 || projects[0].Subject != project.Subject {
				t.Errorf("%s: Projects = %+v, want only %q", round, projects, project.Subject)
			}
		}
		check("first sync")
		utf := h.messageBySubject(acc.ID, h.folderByType(acc.ID, "inbox").ID, plain[1].Subject)
		detail, err := h.bc.Message(ctxT(t, 30*time.Second), utf.ID, "text")
		if err != nil {
			t.Fatalf("open mail: %v", err)
		}
		if !strings.Contains(detail.BodyText, "ÄÖÜ äöü ß €") {
			t.Errorf("UTF-8 body garbled: %q", detail.BodyText)
		}

		// A second sync changes nothing and adds no duplicates.
		h.sync(acc.ID)
		check("second sync")
	})
}

type composeResult struct {
	OK             bool   `json:"ok"`
	Sent           bool   `json:"sent"`
	Queued         bool   `json:"queued"`
	OutboxID       string `json:"outboxId"`
	MessageID      string `json:"messageId"`
	SentCopyFailed bool   `json:"sentCopyFailed"`
}

func parseCompose(t testing.TB, raw json.RawMessage) composeResult {
	t.Helper()
	var r composeResult
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatalf("compose result %s: %v", raw, err)
	}
	return r
}

// Scenario 2: send a mail through the engine; it arrives in the recipient's INBOX intact and
// shows up once in the sender's Sent folder.
func TestSendMailArrivesAndIsInSent(t *testing.T) {
	srv := smtpServer(t)
	alice, bob := srv.newUser(t, "alice"), srv.newUser(t, "bob")
	provisionUser(t, srv, alice)
	provisionUser(t, srv, bob)

	ha := newHarness(t)
	accA := ha.addAccount(srv, accountInput(t, srv, alice))
	ha.sync(accA.ID)

	subject := "Send test " + randHex(3) + " – Grüße ✓"
	body := "Hallo Bob,\n\nÄÖÜ äöü ß € — line two.\n"
	raw, err := ha.bc.ComposeSend(ctxT(t, 2*time.Minute), backend.ComposeRequest{
		AccountID: accA.ID,
		To:        []string{bob},
		Subject:   subject,
		Body:      body,
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	res := parseCompose(t, raw)
	if !res.Sent || res.Queued || res.SentCopyFailed {
		t.Fatalf("send result %+v, want sent with a Sent copy", res)
	}

	waitFor(t, 30*time.Second, "delivery to bob", func() (bool, string) {
		_, n := findBySubject(mailboxState(t, srv, bob, "INBOX"), subject)
		return n == 1, fmt.Sprintf("%d copies in bob's INBOX", n)
	})
	sent, n := findBySubject(mailboxState(t, srv, alice, "Sent"), subject)
	if n != 1 {
		t.Fatalf("alice's Sent holds %d copies, want 1", n)
	}
	if !sent.Seen {
		t.Errorf("Sent copy should be marked read")
	}
	if normMsgID(sent.MessageID) != normMsgID(res.MessageID) {
		t.Errorf("Sent copy Message-ID %q, send result %q", sent.MessageID, res.MessageID)
	}

	// Sender's view: exactly one copy in Sent, also after a full sync.
	for _, round := range []string{"after send", "after sync"} {
		if round == "after sync" {
			ha.sync(accA.ID)
		}
		var hits int
		for _, m := range ha.messages(accA.ID, ha.folderByType(accA.ID, "sent").ID) {
			if m.Subject == subject {
				hits++
			}
		}
		if hits != 1 {
			t.Errorf("%s: %d local Sent copies, want 1", round, hits)
		}
	}

	// Recipient's view through a second MailCove.
	hb := newHarness(t)
	accB := hb.addAccount(srv, accountInput(t, srv, bob))
	hb.sync(accB.ID)
	got := hb.messageBySubject(accB.ID, hb.folderByType(accB.ID, "inbox").ID, subject)
	if !strings.Contains(got.From, alice) {
		t.Errorf("From = %q, want %s", got.From, alice)
	}
	detail, err := hb.bc.Message(ctxT(t, 30*time.Second), got.ID, "text")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if !strings.Contains(detail.BodyText, "ÄÖÜ äöü ß € — line two.") {
		t.Errorf("body garbled: %q", detail.BodyText)
	}
}

// Scenario 3: read/star flags, move, trash, permanent delete and empty trash reach the server.
func TestMailActionsReachServer(t *testing.T) {
	forEachServer(t, false, func(t *testing.T, srv mailServer) {
		user := srv.newUser(t, "actions")
		provisionUser(t, srv, user, "Projects")
		m1, m2, m3, m4 := newMail(user, "Action flags"), newMail(user, "Action move"), newMail(user, "Action delete"), newMail(user, "Action empty trash")
		appendRaw(t, srv, user, "INBOX", nil, m1, m2, m3, m4)

		h := newHarness(t)
		acc := h.addAccount(srv, accountInput(t, srv, user))
		h.sync(acc.ID)
		inbox := h.folderByType(acc.ID, "inbox")
		id := func(subject string) string { return h.messageBySubject(acc.ID, inbox.ID, subject).ID }
		ctx := ctxT(t, 3*time.Minute)
		act := func(msgID string, req backend.MessageActionsRequest) {
			t.Helper()
			if _, err := h.bc.MessageActions(ctx, msgID, req); err != nil {
				t.Fatalf("action %+v: %v", req, err)
			}
			if err := h.eng.FlushActions(ctx, acc.ID, true); err != nil { // sent in the background
				t.Fatalf("sending action %+v: %v", req, err)
			}
		}
		serverFlags := func(subject string) serverMsg {
			t.Helper()
			m, n := findBySubject(mailboxState(t, srv, user, "INBOX"), subject)
			if n != 1 {
				t.Fatalf("%q: %d copies in INBOX", subject, n)
			}
			return m
		}

		// Read + star, then undo both.
		m1ID := id(m1.Subject)
		act(m1ID, backend.MessageActionsRequest{Read: ptr(true), Flagged: ptr(true)})
		if s := serverFlags(m1.Subject); !s.Seen || !s.Flagged {
			t.Fatalf("after read+star the server has %v", s)
		}
		act(m1ID, backend.MessageActionsRequest{Read: ptr(false), Flagged: ptr(false)})
		if s := serverFlags(m1.Subject); s.Seen || s.Flagged {
			t.Fatalf("after unread+unstar the server has %v", s)
		}

		// Move to another folder.
		act(id(m2.Subject), backend.MessageActionsRequest{MoveToPath: "Projects"})
		if _, n := findBySubject(mailboxState(t, srv, user, "INBOX"), m2.Subject); n != 0 {
			t.Errorf("moved mail still in INBOX (%d)", n)
		}
		if _, n := findBySubject(mailboxState(t, srv, user, "Projects"), m2.Subject); n != 1 {
			t.Errorf("moved mail: %d copies in Projects, want 1", n)
		}

		// Trash, then delete for good from the trash.
		act(id(m3.Subject), backend.MessageActionsRequest{Trash: true})
		act(id(m4.Subject), backend.MessageActionsRequest{Trash: true})
		trash := mailboxState(t, srv, user, "Trash")
		if _, n := findBySubject(trash, m3.Subject); n != 1 {
			t.Fatalf("trashed mail: %d copies in Trash: %v", n, trash)
		}
		h.sync(acc.ID)
		trashF := h.folderByType(acc.ID, "trash")
		act(h.messageBySubject(acc.ID, trashF.ID, m3.Subject).ID, backend.MessageActionsRequest{Trash: true, Permanent: true})
		if _, n := findBySubject(mailboxState(t, srv, user, "Trash"), m3.Subject); n != 0 {
			t.Errorf("deleting from Trash left %d copies on the server", n)
		}

		// Empty trash.
		n, err := h.eng.EmptyTrash(ctx, acc.ID)
		if err != nil {
			t.Fatalf("empty trash: %v", err)
		}
		if n != 1 {
			t.Errorf("empty trash removed %d mails, want 1", n)
		}
		if left := mailboxState(t, srv, user, "Trash"); len(left) != 0 {
			t.Errorf("Trash after emptying: %v", left)
		}

		// Server and local store agree after a sync.
		h.sync(acc.ID)
		serverInbox := mailboxState(t, srv, user, "INBOX")
		localInbox := h.messages(acc.ID, inbox.ID)
		if len(serverInbox) != 1 || len(localInbox) != 1 || localInbox[0].Subject != m1.Subject {
			t.Errorf("INBOX after actions: server %v, local %d mails", serverInbox, len(localInbox))
		}
		if got := h.messages(acc.ID, h.folderByType(acc.ID, "trash").ID); len(got) != 0 {
			t.Errorf("local Trash after emptying: %d mails", len(got))
		}
		if got := h.messages(acc.ID, h.folderByPath(acc.ID, "Projects").ID); len(got) != 1 {
			t.Errorf("local Projects: %d mails, want 1", len(got))
		}
	})
}

// Scenario 3b: with mailbox.readOnly every write is refused and the server stays as it was,
// while reading and syncing keep working.
func TestReadOnlyRefusesWritesAndLeavesServerUnchanged(t *testing.T) {
	forEachServer(t, false, func(t *testing.T, srv mailServer) {
		user := srv.newUser(t, "ro")
		provisionUser(t, srv, user, "Projects")
		a, b := newMail(user, "RO first"), newMail(user, "RO second")
		appendRaw(t, srv, user, "INBOX", nil, a, b)
		appendRaw(t, srv, user, "Trash", nil, newMail(user, "RO in trash"))

		h := newHarness(t)
		acc := h.addAccount(srv, accountInput(t, srv, user))
		h.sync(acc.ID)
		folders := append([]string{"INBOX", "Projects"}, standardFolders...)
		snapshot := func() map[string][]serverMsg {
			out := map[string][]serverMsg{}
			for _, f := range folders {
				out[f] = mailboxState(t, srv, user, f)
			}
			return out
		}
		before := snapshot()

		h.setReadOnly(true)
		ctx := ctxT(t, 2*time.Minute)
		inbox := h.folderByType(acc.ID, "inbox")
		aID := h.messageBySubject(acc.ID, inbox.ID, a.Subject).ID

		attempts := map[string]func() error{
			"mark read": func() error {
				_, err := h.bc.MessageActions(ctx, aID, backend.MessageActionsRequest{Read: ptr(true)})
				return err
			},
			"star": func() error {
				_, err := h.bc.MessageActions(ctx, aID, backend.MessageActionsRequest{Flagged: ptr(true)})
				return err
			},
			"move": func() error {
				_, err := h.bc.MessageActions(ctx, aID, backend.MessageActionsRequest{MoveToPath: "Projects"})
				return err
			},
			"trash": func() error {
				_, err := h.bc.MessageActions(ctx, aID, backend.MessageActionsRequest{Trash: true})
				return err
			},
			"archive": func() error {
				_, err := h.bc.MessageActions(ctx, aID, backend.MessageActionsRequest{Archive: true})
				return err
			},
			"batch trash": func() error {
				_, err := h.bc.BatchMessageActions(ctx, backend.BatchActionsRequest{Items: []backend.BatchActionItem{{ID: aID}}, Action: backend.MessageActionsRequest{Trash: true}})
				return err
			},
			"mark all read": func() error { _, err := h.bc.MarkAllRead(ctx, acc.ID, inbox.ID); return err },
			"send": func() error {
				_, err := h.bc.ComposeSend(ctx, backend.ComposeRequest{AccountID: acc.ID, To: []string{user}, Subject: "RO must not send", Body: "x"})
				return err
			},
			"save draft": func() error {
				_, err := h.bc.ComposeDraft(ctx, backend.ComposeRequest{AccountID: acc.ID, To: []string{user}, Subject: "RO must not save", Body: "x"})
				return err
			},
			"create folder (backend)": func() error { return h.bc.CreateFolder(ctx, acc.ID, "RO-new") },
			"create folder (engine)":  func() error { return h.eng.CreateFolder(ctx, acc.ID, "RO-new") },
			"rename folder (engine)": func() error {
				return h.eng.RenameFolder(ctx, acc.ID, h.folderByPath(acc.ID, "Projects").ID, "RO-renamed")
			},
			"delete folder (engine)": func() error {
				return h.eng.DeleteFolder(ctx, acc.ID, h.folderByPath(acc.ID, "Projects").ID)
			},
			"empty trash": func() error { _, err := h.eng.EmptyTrash(ctx, acc.ID); return err },
			"empty spam":  func() error { _, err := h.eng.EmptySpam(ctx, acc.ID); return err },
			"mark spam":   func() error { return h.eng.MarkSpam(ctx, aID) },
		}
		names := make([]string, 0, len(attempts))
		for n := range attempts {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, name := range names {
			if err := attempts[name](); !isReadOnlyErr(err) {
				t.Errorf("%s in read-only mode: got %v, want a read_only error", name, err)
			}
		}

		// Reading works and must not set \Seen on the server either.
		if _, err := h.bc.Message(ctx, aID, "both"); err != nil {
			t.Fatalf("reading in read-only mode: %v", err)
		}
		deliver(t, srv, user, newMail(user, "RO arrives while read-only"))
		h.sync(acc.ID)
		h.messageBySubject(acc.ID, inbox.ID, "RO arrives while read-only")

		after := snapshot()
		after["INBOX"] = slices.DeleteFunc(after["INBOX"], func(m serverMsg) bool { return m.Subject == "RO arrives while read-only" })
		for _, f := range folders {
			if fmt.Sprint(before[f]) != fmt.Sprint(after[f]) {
				t.Errorf("read-only mode changed %s on the server:\nbefore %v\nafter  %v", f, before[f], after[f])
			}
		}
		if m := h.messageBySubject(acc.ID, inbox.ID, a.Subject); m.Read || m.Flagged {
			t.Errorf("local copy changed in read-only mode: read=%v starred=%v", m.Read, m.Flagged)
		}
	})
}

// Scenario 4: a mail that arrives while the engine watches INBOX (IDLE) is reported through the
// notification path: the "mail.new" event and TakeNewInboxMail.
func TestNewMailDuringIdleIsReported(t *testing.T) {
	forEachServer(t, false, func(t *testing.T, srv mailServer) {
		user := srv.newUser(t, "idle")
		provisionUser(t, srv, user)
		appendRaw(t, srv, user, "INBOX", nil, newMail(user, "IDLE old mail"))

		h := newHarness(t)
		acc := h.addAccount(srv, accountInput(t, srv, user))
		h.sync(acc.ID)
		if err := h.eng.MarkInboxSeen(ctxT(t, 10*time.Second)); err != nil {
			t.Fatal(err)
		}
		log := h.subscribe()
		h.eng.Start(ctxT(t, 5*time.Minute))
		// "idle" is set once the watcher has selected INBOX. Mail delivered before is caught by
		// the UIDNEXT check after SELECT; waiting here keeps the test off GreenMail's own race
		// (an EXISTS for mail stored while IDLE starts is sometimes never sent).
		waitFor(t, 30*time.Second, "the IDLE watcher", func() (bool, string) {
			st := h.eng.AccountsStatus(ctxT(t, 5*time.Second))
			return len(st) == 1 && st[0].State == "idle", fmt.Sprintf("%+v", st)
		})
		time.Sleep(300 * time.Millisecond) // the IDLE command follows the SELECT; no signal for it

		for i := 1; i <= 2; i++ {
			subject := fmt.Sprintf("IDLE ping %d %s", i, randHex(3))
			start := time.Now()
			deliver(t, srv, user, newMail(user, subject))
			// Well below the 45 s polling fallback and the 15 min full sync: only IDLE is this fast.
			waitFor(t, 25*time.Second, "mail.new event for "+subject, func() (bool, string) {
				got := log.newMailSubjects()
				if slices.Contains(got, subject) {
					return true, ""
				}
				stored := headerSubjects(h.messages(acc.ID, h.folderByType(acc.ID, "inbox").ID))
				return false, fmt.Sprintf("events so far: %q; stored locally: %q; account: %+v", got, stored, h.eng.AccountsStatus(ctxT(t, 5*time.Second)))
			})
			t.Logf("%s: new mail reported %s after delivery", srv.Name, time.Since(start).Round(time.Millisecond))
			got, err := h.eng.TakeNewInboxMail(ctxT(t, 10*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].Subject != subject {
				t.Fatalf("TakeNewInboxMail = %v, want only %q", subjects(got), subject)
			}
		}
		if again, _ := h.eng.TakeNewInboxMail(ctxT(t, 10*time.Second)); len(again) != 0 {
			t.Errorf("second TakeNewInboxMail reported %v again", subjects(again))
		}
	})
}

// Scenario 5 (regression for 0.10.31): the server replaces the mailbox – a new UIDVALIDITY and
// UIDs that start small again, as after a server migration or restore. New-mail detection must
// keep working afterwards. Simulated by pointing the account at a second mailbox that was
// created later (so it has a different UIDVALIDITY) via the account's user name.
func TestUIDValidityResetKeepsNewMailDetection(t *testing.T) {
	forEachServer(t, false, func(t *testing.T, srv mailServer) {
		userA := srv.newUser(t, "uvA")
		provisionUser(t, srv, userA)
		appendRaw(t, srv, userA, "INBOX", nil, newMail(userA, "UV A1"), newMail(userA, "UV A2"), newMail(userA, "UV A3"))

		h := newHarness(t)
		in := accountInput(t, srv, userA)
		in.Username = userA
		acc := h.addAccount(srv, in)
		h.sync(acc.ID)
		take := func() []string {
			t.Helper()
			got, err := h.eng.TakeNewInboxMail(ctxT(t, 10*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			return subjects(got)
		}
		if got := take(); len(got) != 0 {
			t.Fatalf("first run must not announce the mailbox, got %v", got)
		}
		deliver(t, srv, userA, newMail(userA, "UV A4 new"))
		waitInbox(t, h, acc.ID, "UV A4 new")
		if got := take(); !slices.Equal(got, []string{"UV A4 new"}) {
			t.Fatalf("before the reset: TakeNewInboxMail = %v", got)
		}

		// The "replaced" mailbox: created after the first one, so its UIDVALIDITY differs.
		uvA := uidValidity(t, srv, userA, "INBOX")
		waitFor(t, 5*time.Second, "a new second for a fresh UIDVALIDITY", func() (bool, string) {
			return time.Now().Unix() > int64(uvA)+1, ""
		})
		userB := srv.newUser(t, "uvB")
		provisionUser(t, srv, userB)
		appendRaw(t, srv, userB, "INBOX", nil, newMail(userB, "UV B1 old"))
		uvB := uidValidity(t, srv, userB, "INBOX")
		if uvA == uvB {
			t.Fatalf("setup: both mailboxes have UIDVALIDITY %d", uvA)
		}
		t.Logf("%s: UIDVALIDITY %d -> %d", srv.Name, uvA, uvB)

		acc.Username = userB
		if _, err := h.eng.SaveAccount(ctxT(t, 30*time.Second), acc, ""); err != nil {
			t.Fatalf("edit account: %v", err)
		}
		h.sync(acc.ID)
		inbox := h.folderByType(acc.ID, "inbox")
		if got := h.messages(acc.ID, inbox.ID); len(got) != 1 || got[0].Subject != "UV B1 old" {
			t.Fatalf("after the reset INBOX holds %d mails (%v), want only UV B1 old", len(got), headerSubjects(got))
		}
		if got := take(); len(got) != 0 {
			t.Errorf("mails of the replaced mailbox must not be announced, got %v", got)
		}

		log := h.subscribe()
		deliver(t, srv, userB, newMail(userB, "UV B2 new"))
		waitInbox(t, h, acc.ID, "UV B2 new")
		if got := take(); !slices.Equal(got, []string{"UV B2 new"}) {
			t.Fatalf("after the reset: TakeNewInboxMail = %v, want [UV B2 new]", got)
		}
		if !slices.Contains(log.newMailSubjects(), "UV B2 new") {
			t.Errorf("no mail.new event after the reset: %v", log.newMailSubjects())
		}
	})
}

// waitInbox syncs INBOX until a mail with subject is stored.
func waitInbox(t *testing.T, h *harness, accountID, subject string) {
	t.Helper()
	waitFor(t, 30*time.Second, subject+" in INBOX", func() (bool, string) {
		h.syncInbox(accountID)
		for _, m := range h.messages(accountID, h.folderByType(accountID, "inbox").ID) {
			if m.Subject == subject {
				return true, ""
			}
		}
		return false, "not synced yet"
	})
}

func subjects(ms []mailengine.StoredMessage) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.Subject)
	}
	return out
}

func headerSubjects(ms []backend.MessageHeader) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.Subject)
	}
	return out
}
