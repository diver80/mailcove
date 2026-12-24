//go:build integration

package integration

import (
	"bytes"
	"fmt"
	"mime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-smtp"
)

// This file talks to the servers directly, without MailCove: it seeds mailboxes and reads back
// what is really stored on the server, so the tests never trust the engine's own view.

// standardFolders are created for every new user, as a provider would. With Dovecot they get
// their SPECIAL-USE attributes from the server's mailbox defaults; GreenMail has none, so the
// engine falls back to the names.
var standardFolders = []string{"Sent", "Drafts", "Trash", "Junk", "Archive"}

func dialRaw(t testing.TB, srv mailServer, user string) *imapclient.Client {
	t.Helper()
	c, err := imapclient.DialInsecure(srv.IMAP, nil)
	if err != nil {
		t.Fatalf("raw IMAP dial %s: %v", srv.Name, err)
	}
	if err := c.Login(user, srv.password).Wait(); err != nil {
		_ = c.Close()
		t.Fatalf("raw IMAP login %s: %v", srv.Name, err)
	}
	return c
}

func closeRaw(c *imapclient.Client) {
	_ = c.Logout().Wait()
	_ = c.Close()
}

// provisionUser creates the user's mailbox on the server (first login) with the standard
// folders plus extra ones.
func provisionUser(t testing.TB, srv mailServer, user string, extra ...string) {
	t.Helper()
	c := dialRaw(t, srv, user)
	defer closeRaw(c)
	existing := map[string]bool{}
	if list, err := c.List("", "*", nil).Collect(); err == nil {
		for _, m := range list {
			existing[strings.ToLower(m.Mailbox)] = true
		}
	}
	for _, name := range append(append([]string{}, standardFolders...), extra...) {
		if existing[strings.ToLower(name)] {
			continue
		}
		if err := c.Create(name, nil).Wait(); err != nil {
			t.Fatalf("create %s on %s: %v", name, srv.Name, err)
		}
	}
}

// testMail is a small RFC 5322 mail.
type testMail struct {
	From, To, Subject, MessageID, Body string
	Date                               time.Time
	ExtraHeaders                       string
	// RawUTF8Subject writes a non-ASCII subject as raw UTF-8 (RFC 6532) instead of an RFC 2047
	// encoded word. GreenMail's ENVELOPE turns such headers into Latin-1, so only use it with
	// servers that keep them (Dovecot).
	RawUTF8Subject bool
}

func (m testMail) raw() []byte {
	date := m.Date
	if date.IsZero() {
		date = time.Now()
	}
	body := m.Body
	if body == "" {
		body = "Body of " + m.Subject
	}
	subject := m.Subject
	if !m.RawUTF8Subject {
		subject = mime.QEncoding.Encode("utf-8", subject)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMessage-ID: <%s>\r\nDate: %s\r\n", m.From, m.To, subject, m.MessageID, date.Format(time.RFC1123Z))
	b.WriteString(m.ExtraHeaders)
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(strings.ReplaceAll(body, "\n", "\r\n"))
	b.WriteString("\r\n")
	return []byte(b.String())
}

func newMail(to, subject string) testMail {
	return testMail{
		From:      "Sender IT <sender@" + itDomain + ">",
		To:        to,
		Subject:   subject,
		MessageID: "it-" + randHex(8) + "@" + itDomain,
	}
}

// appendRaw stores mails in a mailbox with IMAP APPEND.
func appendRaw(t testing.TB, srv mailServer, user, mailbox string, flags []imap.Flag, mails ...testMail) {
	t.Helper()
	c := dialRaw(t, srv, user)
	defer closeRaw(c)
	for i, m := range mails {
		raw := m.raw()
		when := m.Date
		if when.IsZero() {
			when = time.Now().Add(time.Duration(i-len(mails)) * time.Minute)
		}
		cmd := c.Append(mailbox, int64(len(raw)), &imap.AppendOptions{Flags: flags, Time: when})
		if _, err := cmd.Write(raw); err != nil {
			t.Fatalf("append write: %v", err)
		}
		if err := cmd.Close(); err != nil {
			t.Fatalf("append close: %v", err)
		}
		if _, err := cmd.Wait(); err != nil {
			t.Fatalf("append to %s on %s: %v", mailbox, srv.Name, err)
		}
	}
}

// deliverSMTP hands a mail to the server's SMTP port like another mail server would.
func deliverSMTP(t testing.TB, srv mailServer, rcpt string, m testMail) {
	t.Helper()
	c, err := smtp.Dial(srv.SMTP)
	if err != nil {
		t.Fatalf("smtp dial: %v", err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello("it.localhost"); err != nil {
		t.Fatalf("smtp hello: %v", err)
	}
	if err := c.SendMail("sender@"+itDomain, []string{rcpt}, bytes.NewReader(m.raw())); err != nil {
		t.Fatalf("smtp send: %v", err)
	}
	_ = c.Quit()
}

// deliver puts a mail into user's INBOX: over SMTP when the server has it, else APPEND.
func deliver(t testing.TB, srv mailServer, user string, m testMail) {
	t.Helper()
	if srv.hasSMTP() {
		deliverSMTP(t, srv, user, m)
		return
	}
	appendRaw(t, srv, user, "INBOX", nil, m)
}

// serverMsg is one mail as the server stores it.
type serverMsg struct {
	UID       imap.UID
	MessageID string
	Subject   string
	Seen      bool
	Flagged   bool
	Deleted   bool
}

func (m serverMsg) String() string {
	return fmt.Sprintf("{uid=%d %q seen=%v flagged=%v deleted=%v}", m.UID, m.Subject, m.Seen, m.Flagged, m.Deleted)
}

// mailboxState lists a mailbox read-only (EXAMINE), sorted by UID.
func mailboxState(t testing.TB, srv mailServer, user, mailbox string) []serverMsg {
	t.Helper()
	c := dialRaw(t, srv, user)
	defer closeRaw(c)
	sel, err := c.Select(mailbox, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		t.Fatalf("examine %s on %s: %v", mailbox, srv.Name, err)
	}
	if sel.NumMessages == 0 {
		return nil
	}
	var seq imap.SeqSet
	seq.AddRange(1, sel.NumMessages)
	msgs, err := c.Fetch(seq, &imap.FetchOptions{UID: true, Flags: true, Envelope: true}).Collect()
	if err != nil {
		t.Fatalf("fetch %s on %s: %v", mailbox, srv.Name, err)
	}
	out := make([]serverMsg, 0, len(msgs))
	for _, m := range msgs {
		sm := serverMsg{UID: m.UID}
		if m.Envelope != nil {
			sm.MessageID = m.Envelope.MessageID
			sm.Subject = m.Envelope.Subject
		}
		for _, f := range m.Flags {
			switch f {
			case imap.FlagSeen:
				sm.Seen = true
			case imap.FlagFlagged:
				sm.Flagged = true
			case imap.FlagDeleted:
				sm.Deleted = true
			}
		}
		out = append(out, sm)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UID < out[j].UID })
	return out
}

func findBySubject(msgs []serverMsg, subject string) (serverMsg, int) {
	n := 0
	var hit serverMsg
	for _, m := range msgs {
		if m.Subject == subject {
			hit = m
			n++
		}
	}
	return hit, n
}

func uidValidity(t testing.TB, srv mailServer, user, mailbox string) uint32 {
	t.Helper()
	c := dialRaw(t, srv, user)
	defer closeRaw(c)
	st, err := c.Status(mailbox, &imap.StatusOptions{UIDValidity: true}).Wait()
	if err != nil {
		t.Fatalf("status %s: %v", mailbox, err)
	}
	return st.UIDValidity
}

// fetchRaw returns the full source of the mail with this subject in a mailbox.
func fetchRaw(t testing.TB, srv mailServer, user, mailbox, subject string) []byte {
	t.Helper()
	c := dialRaw(t, srv, user)
	defer closeRaw(c)
	if _, err := c.Select(mailbox, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		t.Fatalf("examine %s: %v", mailbox, err)
	}
	sd, err := c.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: subject}}}, nil).Wait()
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	uids := sd.AllUIDs()
	if len(uids) != 1 {
		t.Fatalf("want exactly one mail %q in %s, got %d", subject, mailbox, len(uids))
	}
	sec := &imap.FetchItemBodySection{Peek: true}
	msgs, err := c.Fetch(imap.UIDSetNum(uids[0]), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{sec}}).Collect()
	if err != nil || len(msgs) != 1 {
		t.Fatalf("fetch body: %v (%d)", err, len(msgs))
	}
	return msgs[0].FindBodySection(sec)
}
