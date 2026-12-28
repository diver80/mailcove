package mailengine

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

const plainRaw = "Subject: x\r\nContent-Type: text/plain\r\n\r\nhello\r\n"

func putOriginal(t *testing.T, s *Store, uid uint32, age time.Duration, mutate func(*StoredMessage)) string {
	t.Helper()
	m := StoredMessage{
		ID: MessageStoreID("a", "INBOX", uid), AccountID: "a", FolderID: "a::INBOX", FolderPath: "INBOX", UID: uid,
		MessageID: fmt.Sprintf("m%d@example.org", uid), Subject: "x", DateUnix: time.Now().Add(-age).Unix(),
		BodyText: fmt.Sprintf("needle%d", uid), BodyHTML: "<p>hello</p>", BodyFetched: true, RawEML: []byte(plainRaw),
	}
	if mutate != nil {
		mutate(&m)
	}
	if err := s.UpsertMessage(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func putInbox(t *testing.T, s *Store, synced time.Time) {
	t.Helper()
	if err := s.UpsertFolder(context.Background(), StoredFolder{ID: "a::INBOX", AccountID: "a", Name: "INBOX", Path: "INBOX", Type: "inbox",
		LastSync: synced.UTC().Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
}

func hasOriginal(t *testing.T, s *Store, id string) bool {
	t.Helper()
	m, err := s.GetMessage(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if !m.BodyFetched || m.BodyText == "" {
		t.Fatalf("%s lost its text", id)
	}
	return len(m.RawEML) > 0
}

func TestTrimOriginals(t *testing.T) {
	defer func(n int) { originalsBatch = n }(originalsBatch)
	originalsBatch = 2 // across batches, with equal dates
	ctx := context.Background()
	s, err := OpenStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putInbox(t, s, time.Now())

	const day = 24 * time.Hour
	raw := func(v string) func(*StoredMessage) { return func(m *StoredMessage) { m.RawEML = []byte(v) } }
	kept := map[string]string{
		"recent":  putOriginal(t, s, 1, 10*day, nil),
		"starred": putOriginal(t, s, 2, 200*day, func(m *StoredMessage) { m.Flagged = true }),
		"signed":  putOriginal(t, s, 3, 200*day, raw("Content-Type: Multipart/Signed; boundary=b\r\n\r\n")),
		"signed by its header": putOriginal(t, s, 4, 200*day, func(m *StoredMessage) {
			m.Headers = map[string]string{"content-type": "multipart/signed; boundary=b"}
		}),
		"encrypted": putOriginal(t, s, 5, 200*day, raw("Content-Type: application/octet-stream; name=\"smime.p7m\"\r\n\r\n")),
		"inline PGP in base64": putOriginal(t, s, 6, 200*day, raw("Content-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\n"+
			base64.StdEncoding.EncodeToString([]byte("-----BEGIN PGP MESSAGE-----\nabc\n-----END PGP MESSAGE-----\n")))),
		"no date":                  putOriginal(t, s, 7, 200*day, func(m *StoredMessage) { m.DateUnix = 0 }),
		"moved, UID not known yet": putOriginal(t, s, localUIDs+1, 200*day, nil),
	}
	var dropped []string
	at := time.Now().Add(-300 * day).Unix()
	for uid := uint32(20); uid < 27; uid++ {
		dropped = append(dropped, putOriginal(t, s, uid, 0, func(m *StoredMessage) { m.DateUnix = at }))
	}
	policy := originalsPolicy{cutoff: time.Now().Add(-90 * day).Unix()}

	putInbox(t, s, time.Now().Add(-30*day))
	if n, err := s.trimOriginals(ctx, "a", policy, time.Now().Add(-originalsSyncedWithin)); err != nil || n != 0 {
		t.Fatalf("a folder that no longer syncs was trimmed: %d %v", n, err)
	}
	putInbox(t, s, time.Now())
	if n, err := s.trimOriginals(ctx, "a", originalsPolicy{}, time.Time{}); err != nil || n != 0 {
		t.Fatalf("trimmed although everything is kept: %d %v", n, err)
	}
	n, err := s.trimOriginals(ctx, "a", policy, time.Now().Add(-originalsSyncedWithin))
	if err != nil || n != len(dropped) {
		t.Fatalf("dropped %d, want %d (%v)", n, len(dropped), err)
	}
	for why, id := range kept {
		if !hasOriginal(t, s, id) {
			t.Errorf("%s: original is gone", why)
		}
	}
	for _, id := range dropped {
		if hasOriginal(t, s, id) {
			t.Errorf("%s keeps its original", id)
		}
	}
}

func TestTrimOriginalsWaitsForPendingActions(t *testing.T) {
	ctx := context.Background()
	s, err := OpenStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putInbox(t, s, time.Now())
	id := putOriginal(t, s, 1, 200*24*time.Hour, nil)
	if _, err := s.db.Exec(`INSERT INTO pending_actions(id, account_id, src_folder, src_uid, target, created_at) VALUES(?, 'a', 'INBOX', 1, 'Trash', 0)`, id); err != nil {
		t.Fatal(err)
	}
	if n, err := s.trimOriginals(ctx, "a", originalsPolicy{cutoff: time.Now().Unix()}, time.Time{}); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
}

func TestShrinkKeepsMailsAndSearch(t *testing.T) {
	defer func(n int64) { shrinkMinFree = n }(shrinkMinFree)
	defer func(f func(string) (uint64, error)) { diskFreeOf = f }(diskFreeOf)
	shrinkMinFree = 1 << 20
	ctx := context.Background()
	s, err := OpenStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putInbox(t, s, time.Now())
	big := []byte(plainRaw + strings.Repeat("0123456789abcde\n", 6000))
	for uid := uint32(1); uid <= 60; uid++ {
		putOriginal(t, s, uid, 200*24*time.Hour, func(m *StoredMessage) { m.RawEML = big })
	}
	if _, err := s.db.Exec(`DELETE FROM messages WHERE uid % 7 = 0`); err != nil { // gaps in the rowids
		t.Fatal(err)
	}
	if s.worthShrinking(ctx) {
		t.Fatal("nothing to gain yet")
	}
	if _, err := s.trimOriginals(ctx, "a", originalsPolicy{cutoff: time.Now().Unix()}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if !s.worthShrinking(ctx) {
		t.Fatal("most of the database is empty")
	}
	before, _, _ := s.pageStats(ctx)

	diskFreeOf = func(string) (uint64, error) { return 1 << 20, nil }
	if err := s.shrink(ctx); err == nil {
		t.Fatal("shrinks without enough free space")
	}
	diskFreeOf = func(string) (uint64, error) { return 1 << 40, nil }
	if err := s.shrink(ctx); err != nil {
		t.Fatal(err)
	}
	if after, _, _ := s.pageStats(ctx); after > before/4 {
		t.Fatalf("%d of %d bytes left", after, before)
	}
	checkSearch := func() {
		t.Helper()
		var wrong int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM messages m WHERE (SELECT f.rowid FROM messages_fts f WHERE messages_fts MATCH 'needle' || m.uid) IS NOT m.rowid`).Scan(&wrong); err != nil || wrong != 0 {
			t.Fatalf("%d mails are not found by the search (%v)", wrong, err)
		}
		var flag string
		if err := s.db.QueryRow(`SELECT v FROM kv_meta WHERE k='fts_rowid_v1'`).Scan(&flag); err != nil || flag != "1" {
			t.Fatalf("the index still counts as outdated: %q %v", flag, err)
		}
	}
	checkSearch()

	// Rowids that did not survive: the index is rebuilt.
	if _, err := s.db.Exec(`UPDATE messages SET rowid = rowid + 1000; UPDATE kv_meta SET v='0' WHERE k='fts_rowid_v1'`); err != nil {
		t.Fatal(err)
	}
	if err := s.recheckFTS(); err != nil {
		t.Fatal(err)
	}
	checkSearch()

	// A quit in the middle.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.shrink(cancelled); err == nil {
		t.Fatal("not cancelled")
	}
	checkSearch()
}

func TestTrimIsDueOnceADayAndAfterAChange(t *testing.T) {
	ctx := context.Background()
	cfg := config.Default()
	cfg.Direct.Accounts = []config.DirectAccount{{ID: "a", Email: "a@example.org"}}
	e, err := New(Options{DBPath: filepath.Join(t.TempDir(), "m.db"), Secrets: secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil }, ConfigSaver: func(config.Config) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	putInbox(t, e.store, time.Now())
	now := time.Now()
	run := func(at time.Time) {
		t.Helper()
		if err := e.trimOriginalsIfDue(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	const day = 24 * time.Hour
	first := putOriginal(t, e.store, 1, 100*day, nil)
	run(now)
	if hasOriginal(t, e.store, first) {
		t.Fatal("90 days are the default")
	}
	second, younger := putOriginal(t, e.store, 2, 100*day, nil), putOriginal(t, e.store, 3, 60*day, nil)
	run(now.Add(time.Hour))
	if !hasOriginal(t, e.store, second) {
		t.Fatal("ran twice within a day")
	}
	run(now.Add(25 * time.Hour))
	if hasOriginal(t, e.store, second) || !hasOriginal(t, e.store, younger) {
		t.Fatal("the next day")
	}
	cfg.Mailbox.KeepOriginalsDays = 30
	run(now.Add(26 * time.Hour))
	if hasOriginal(t, e.store, younger) {
		t.Fatal("a new setting does not wait for the next day")
	}
	cfg.Mailbox.KeepOriginalsDays = -1
	third := putOriginal(t, e.store, 4, 1000*day, nil)
	run(now.Add(100 * time.Hour))
	if !hasOriginal(t, e.store, third) {
		t.Fatal("dropped although everything is kept")
	}
}

// An old mail is fetched for the search without its original, which comes back when it is needed.
func TestOldMailFetchesItsOriginalAgain(t *testing.T) {
	ctx := context.Background()
	addr, user, stop := startTestIMAPServer(t, "me@example.org", "pw")
	defer stop()
	host, port, _ := net.SplitHostPort(addr)
	mail := func(id string, date time.Time, word string) string {
		return "From: Ada <ada@example.org>\nTo: me@example.org\nSubject: Report " + id + "\nMessage-ID: <" + id + "@example.org>\n" +
			"Date: " + date.UTC().Format(time.RFC1123Z) + "\nMIME-Version: 1.0\nContent-Type: multipart/mixed; boundary=b\n\n" +
			"--b\nContent-Type: text/plain\n\n" + word + "\n--b\nContent-Type: text/csv; name=r.csv\nContent-Disposition: attachment; filename=r.csv\n\n1;2;3\n--b--\n"
	}
	appendMemMsg(t, user, "INBOX", mail("old", time.Now().AddDate(0, 0, -200), "zephyrquartz"))
	appendMemMsg(t, user, "INBOX", mail("new", time.Now(), "marmaladeorbit"))

	cfg := config.Default()
	e, err := New(Options{DBPath: filepath.Join(t.TempDir(), "m.db"), Secrets: secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil }, ConfigSaver: func(c config.Config) error { cfg = c; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	var portNo int
	_, _ = fmt.Sscan(port, &portNo)
	acc, err := e.SaveAccount(ctx, config.DirectAccount{Name: "Work", Email: "me@example.org", IMAPHost: host, IMAPPort: portNo, IMAPTLS: "plain"}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.SyncAccount(ctx, acc.ID, false); err != nil {
		t.Fatal(err)
	}
	find := func(word string) string {
		t.Helper()
		var id string
		if err := e.store.db.QueryRow(`SELECT id FROM messages_fts WHERE messages_fts MATCH ?`, word).Scan(&id); err != nil {
			t.Fatalf("search for %s: %v", word, err)
		}
		return id
	}
	old, recent := find("zephyrquartz"), find("marmaladeorbit")
	if hasOriginal(t, e.store, old) || !hasOriginal(t, e.store, recent) {
		t.Fatal("only the recent mail should have its original")
	}
	if m, _ := e.store.GetMessage(ctx, old); len(m.Attachments) != 1 {
		t.Fatalf("the attachment is not listed: %+v", m.Attachments)
	}
	att, err := e.ReadAttachmentNoDecrypt(ctx, old, "", "r.csv")
	if err != nil || !strings.Contains(string(att.Data), "1;2;3") {
		t.Fatalf("attachment: %q %v", att.Data, err)
	}
	if !hasOriginal(t, e.store, old) {
		t.Fatal("the fetched original is not kept until the next run")
	}
}
