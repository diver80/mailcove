package mailengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

// What the sync keeps of an old mail: the rule the daily run has in SQL.
func TestSyncKeepsOriginalsThatCannotBeReplaced(t *testing.T) {
	old := time.Now().AddDate(0, 0, -200).Unix()
	policy := originalsPolicy{cutoff: time.Now().AddDate(0, 0, -90).Unix()}
	signed := "Content-Type: multipart/signed; protocol=\"application/pkcs7-signature\"; boundary=b\r\n\r\n--b\r\n\r\nx\r\n--b--\r\n"
	encrypted := "Content-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\"; boundary=b\r\n\r\n--b\r\n\r\nx\r\n--b--\r\n"
	inline := "Content-Type: text/plain\r\n\r\n-----BEGIN PGP MESSAGE-----\r\n\r\nabc\r\n-----END PGP MESSAGE-----\r\n"
	for name, tc := range map[string]struct {
		m    StoredMessage
		want bool
	}{
		"old and plain":  {StoredMessage{DateUnix: old, RawEML: []byte(plainRaw)}, false},
		"recent":         {StoredMessage{DateUnix: time.Now().Unix(), RawEML: []byte(plainRaw)}, true},
		"starred":        {StoredMessage{DateUnix: old, Flagged: true, RawEML: []byte(plainRaw)}, true},
		"signed":         {StoredMessage{DateUnix: old, RawEML: []byte(signed)}, true},
		"encrypted":      {StoredMessage{DateUnix: old, RawEML: []byte(encrypted)}, true},
		"inline OpenPGP": {StoredMessage{DateUnix: old, RawEML: []byte(inline)}, true},
		"without a date": {StoredMessage{RawEML: []byte(plainRaw)}, true},
	} {
		if got := policy.keeps(tc.m); got != tc.want {
			t.Errorf("%s: keeps = %v, want %v", name, got, tc.want)
		}
	}
	if !(originalsPolicy{}).keeps(StoredMessage{DateUnix: old, RawEML: []byte(plainRaw)}) {
		t.Error("no limit must keep every original")
	}
}

// A mail that lost its original, got another one and loses that, too: the first one's
// authentication result must not vouch for the second.
func TestTrimForgetsTheAuthResultsOfAnEarlierOriginal(t *testing.T) {
	ctx := context.Background()
	s, err := OpenStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putInbox(t, s, time.Now())
	id := putOriginal(t, s, 1, 200*24*time.Hour, nil)
	verdict := "mx.example.org; dkim=pass header.d=example.org"
	policy := originalsPolicy{cutoff: time.Now().Unix(), authResults: func(string, []byte) string { return verdict }}
	if n, err := s.trimOriginals(ctx, "a", policy, time.Time{}); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	m, err := s.GetMessage(ctx, id)
	if err != nil || m.AuthResults != verdict {
		t.Fatalf("%q %v", m.AuthResults, err)
	}
	m.RawEML = []byte(plainRaw) // fetched again
	if err := s.UpsertMessage(ctx, m); err != nil {
		t.Fatal(err)
	}
	verdict = "" // this time the server did not vouch for it
	if n, err := s.trimOriginals(ctx, "a", policy, time.Time{}); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if m, err = s.GetMessage(ctx, id); err != nil || len(m.RawEML) != 0 || m.AuthResults != "" {
		t.Fatalf("raw=%d authResults=%q %v", len(m.RawEML), m.AuthResults, err)
	}
}

// A mail replaced under its ID while its original was looked at keeps what it has.
func TestDropOriginalsLeavesAMailThatChangedMeanwhile(t *testing.T) {
	ctx := context.Background()
	s, err := OpenStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	putInbox(t, s, time.Now())
	id := putOriginal(t, s, 1, 200*24*time.Hour, nil)
	policy := originalsPolicy{cutoff: time.Now().Unix(), authResults: func(string, []byte) string {
		// Runs between the look and the write.
		if _, err := s.db.Exec(`UPDATE messages SET raw_eml=? WHERE id=?`, []byte(plainRaw+"another mail\r\n"), id); err != nil {
			t.Error(err)
		}
		return ""
	}}
	if n, err := s.dropOriginals(ctx, "a", []string{id}, policy); err != nil || n != 0 {
		t.Fatalf("dropped %d, %v", n, err)
	}
	if !hasOriginal(t, s, id) {
		t.Fatal("the other mail lost its original")
	}
}

func TestShrinkWaitsForAMailBeingSent(t *testing.T) {
	defer func(n int64) { shrinkMinFree = n }(shrinkMinFree)
	shrinkMinFree = 1
	s, err := OpenStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := &Engine{store: s}
	e.sendMu.RLock() // a send
	if ran, err := e.shrinkBetweenSends(context.Background()); ran || err != nil {
		t.Fatalf("shrank during a send: %v %v", ran, err)
	}
	e.sendMu.RUnlock()
	if ran, err := e.shrinkBetweenSends(context.Background()); !ran || err != nil {
		t.Fatalf("did not shrink afterwards: %v %v", ran, err)
	}
	if !e.sendMu.TryRLock() {
		t.Fatal("sending stays blocked after shrinking")
	}
	e.sendMu.RUnlock()
}

func TestShrinkSpaceCountsAVolumeOnce(t *testing.T) {
	defer func(f func(string) (uint64, error)) { diskFreeOf = f }(diskFreeOf)
	defer func(f func(a, b string) bool) { sameVolumeOf = f }(sameVolumeOf)
	t.Setenv("TMPDIR", t.TempDir())
	s := &Store{path: filepath.Join(t.TempDir(), "m.db")}
	const live, gb = 4 << 30, 1 << 30
	diskFreeOf = func(dir string) (uint64, error) {
		if dir == filepath.Dir(s.path) {
			return 20 * gb, nil
		}
		return 6 * gb, nil // the temporary directory
	}
	sameVolumeOf = func(a, b string) bool { return true }
	if need, _, _, err := s.shrinkSpace(live); err != nil || need != 2*live+gb {
		t.Fatalf("one volume: need %d GB, %v", need>>30, err)
	}
	sameVolumeOf = func(a, b string) bool { return false }
	need, free, dir, err := s.shrinkSpace(live)
	if err != nil || need != live+gb || free != 6*gb || dir != sqliteTempDir() {
		t.Fatalf("two volumes: need %d GB, free %d GB in %s, %v", need>>30, free>>30, dir, err)
	}
	diskFreeOf = func(string) (uint64, error) { return 4 * gb, nil }
	if need, free, _, _ := s.shrinkSpace(live); free >= need {
		t.Fatalf("4 GB free must not be enough for %d GB in use", live>>30)
	}
}

func TestStorageStatusSaysWhyTheFileDoesNotShrink(t *testing.T) {
	defer func(n int64) { shrinkMinFree = n }(shrinkMinFree)
	defer func(f func(string) (uint64, error)) { diskFreeOf = f }(diskFreeOf)
	shrinkMinFree = 1 << 20
	ctx := context.Background()
	s, err := OpenStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := &Engine{store: s}
	if st := e.StorageStatus(ctx); st.Bytes <= 0 || st.Shrinks || st.NeedFree != 0 {
		t.Fatalf("fresh database: %+v", st)
	}
	putInbox(t, s, time.Now())
	big := []byte(plainRaw + strings.Repeat("0123456789abcde\n", 6000))
	for uid := uint32(1); uid <= 40; uid++ {
		putOriginal(t, s, uid, 200*24*time.Hour, func(m *StoredMessage) { m.RawEML = big })
	}
	if n, err := s.trimOriginals(ctx, "a", originalsPolicy{cutoff: time.Now().Unix()}, time.Time{}); err != nil || n != 40 {
		t.Fatalf("%d %v", n, err)
	}
	diskFreeOf = func(string) (uint64, error) { return 1 << 40, nil }
	if st := e.StorageStatus(ctx); !st.Shrinks || st.Unused < 1<<20 || st.NeedFree != 0 {
		t.Fatalf("with room: %+v", st)
	}
	diskFreeOf = func(string) (uint64, error) { return 5 << 20, nil }
	if st := e.StorageStatus(ctx); st.Shrinks || st.NeedFree <= st.Free || st.Free != 5<<20 {
		t.Fatalf("without room: %+v", st)
	}
}

func oldMailEngine(t *testing.T) (e *Engine, old string, stop func()) {
	t.Helper()
	ctx := context.Background()
	addr, user, stop := startTestIMAPServer(t, "me@example.org", "pw")
	host, port, _ := net.SplitHostPort(addr)
	appendMemMsg(t, user, "INBOX", "From: Ada <ada@example.org>\nTo: me@example.org\nSubject: Report\nMessage-ID: <old@example.org>\n"+
		"Date: "+time.Now().AddDate(0, 0, -200).UTC().Format(time.RFC1123Z)+"\nMIME-Version: 1.0\nContent-Type: multipart/mixed; boundary=b\n\n"+
		"--b\nContent-Type: text/plain\n\nzephyrquartz\n--b\nContent-Type: text/csv; name=r.csv\nContent-Disposition: attachment; filename=r.csv\n\n1;2;3\n--b--\n")
	cfg := config.Default()
	e, err := New(Options{DBPath: filepath.Join(t.TempDir(), "m.db"), Secrets: secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil }, ConfigSaver: func(c config.Config) error { cfg = c; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Close() })
	var portNo int
	_, _ = fmt.Sscan(port, &portNo)
	acc, err := e.SaveAccount(ctx, config.DirectAccount{Name: "Work", Email: "me@example.org", IMAPHost: host, IMAPPort: portNo, IMAPTLS: "plain"}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.SyncAccount(ctx, acc.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := e.store.db.QueryRow(`SELECT id FROM messages_fts WHERE messages_fts MATCH 'zephyrquartz'`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	if hasOriginal(t, e.store, old) {
		t.Fatal("the old mail was synced with its original")
	}
	return e, old, stop
}

// The server gave the UID to another mail without a new UIDVALIDITY (a restored mailbox).
func TestRefetchRefusesAnotherMailUnderTheSameUID(t *testing.T) {
	ctx := context.Background()
	e, old, stop := oldMailEngine(t)
	defer stop()
	if _, err := e.store.db.Exec(`UPDATE messages SET message_id='someone-else@example.org' WHERE id=?`, old); err != nil {
		t.Fatal(err)
	}
	_, err := e.ReadAttachmentNoDecrypt(ctx, old, "", "r.csv")
	if !errors.Is(err, errUIDValidity) || backend.ErrorCode(err) != backend.ErrCodeOriginalUnavailable {
		t.Fatalf("want a refusal, got %v", err)
	}
	if hasOriginal(t, e.store, old) {
		t.Fatal("the other mail's original was stored under this one")
	}
}

func TestForwardSaysWhenTheAttachmentCannotBeFetched(t *testing.T) {
	ctx := context.Background()
	e, old, stop := oldMailEngine(t)
	stop() // offline
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	acc := e.loadConfig().Direct.Accounts[0]
	_, _, _, _, err := e.buildComposeRaw(c, acc, backend.ComposeRequest{AccountID: acc.ID, To: []string{"bob@example.org"}, Subject: "Fwd: Report", Body: "see attached",
		SourceAttachments: []backend.SourceAttachment{{MessageID: old, Name: "r.csv"}}}, false)
	if err == nil || backend.ErrorCode(err) != backend.ErrCodeOriginalUnavailable {
		t.Fatalf("want %s, got %v", backend.ErrCodeOriginalUnavailable, err)
	}
	if strings.Contains(err.Error(), "Rohinhalt") {
		t.Fatalf("misleading error: %v", err)
	}
}

// The first thing a release with the limit does to a database of the one before: drop the old
// originals and shrink the file. Nothing else may change.
func TestTrimAndShrinkAfterUpgrade(t *testing.T) {
	const tag = "v0.11.1"
	ctx := context.Background()
	var m fixtureManifest
	raw, err := os.ReadFile(filepath.Join("testdata", "dbfixtures", tag+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mailcove.db")
	gunzipTo(t, filepath.Join("testdata", "dbfixtures", tag+".db.gz"), path)
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// As after a sync by that release: every mail has its original, every folder was just seen.
	if _, err := s.db.Exec(`UPDATE messages SET raw_eml=?, body_fetched=1`, []byte(plainRaw+strings.Repeat("0123456789abcde\r\n", 2000))); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE folders SET last_sync=?`, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	hits := func() int {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM messages_fts f JOIN messages m ON m.rowid=f.rowid AND m.id=f.id WHERE messages_fts MATCH 'zephyrquartz'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := hits()
	if before == 0 {
		t.Fatal("the fixture's search word is not found")
	}
	dropped := 0
	policy := originalsPolicy{cutoff: time.Now().AddDate(1, 0, 0).Unix()} // every dated mail counts as old
	for _, acc := range []string{"acc-work", "acc-home"} {
		n, err := s.trimOriginals(ctx, acc, policy, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		dropped += n
	}
	var kept, starredWithout, total int
	if err := s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(length(raw_eml)>0),0), COALESCE(SUM(flagged=1 AND raw_eml IS NULL),0) FROM messages`).Scan(&total, &kept, &starredWithout); err != nil {
		t.Fatal(err)
	}
	if dropped == 0 || kept == 0 || dropped+kept != total || starredWithout != 0 {
		t.Fatalf("dropped %d, kept %d of %d, starred without original %d", dropped, kept, total, starredWithout)
	}
	if err := s.shrink(ctx); err != nil {
		t.Fatal(err)
	}
	counts := fixtureCounts(t, s.db)
	for k, want := range m.Counts {
		if k != "threads" && counts[k] != want {
			t.Errorf("count %s = %d, want %d", k, counts[k], want)
		}
	}
	if got := fixtureDigest(t, s.db, fixtureContentQuery); got != m.ContentDigest {
		t.Errorf("message content changed (digest %s, want %s)", got, m.ContentDigest)
	}
	if got := fixtureDigest(t, s.db, fixtureFlagsQuery); got != m.FlagsDigest {
		t.Errorf("read/flagged/snooze state changed (digest %s, want %s)", got, m.FlagsDigest)
	}
	if after := hits(); after != before {
		t.Errorf("search finds %d mails, before %d", after, before)
	}
}

// Servers hand the Message-ID back in more than one shape; only a mail that names other IDs and
// not the stored one is another mail.
func TestRawHasMessageID(t *testing.T) {
	mailWith := func(headers ...string) []byte {
		return []byte(strings.Join(headers, "\r\n") + "\r\nSubject: x\r\n\r\nbody\r\n")
	}
	for name, tc := range map[string]struct {
		raw  []byte
		want string
		same bool
	}{
		"plain":            {mailWith("Message-ID: <a@b>"), "a@b", true},
		"comment":          {mailWith("Message-ID: <a@b> (added by relay)"), "a@b", true},
		"comment stored":   {mailWith("Message-ID: <a@b> (added by relay)"), "a@b> (added by relay)", true},
		"folded":           {mailWith("Message-ID:\r\n <a@b>"), "a@b", true},
		"second header":    {mailWith("Message-ID: <x@y>", "Message-ID: <a@b>"), "a@b", true},
		"none in the mail": {mailWith("From: a@b"), "a@b", true},
		"none stored":      {mailWith("Message-ID: <x@y>"), "", true},
		"another mail":     {mailWith("Message-ID: <x@y>"), "a@b", false},
		"longer id":        {mailWith("Message-ID: <xa@b>"), "a@b", false},
	} {
		if got := rawHasMessageID(tc.raw, tc.want); got != tc.same {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

// A send does not hang on a database that is being shrunk longer than its caller waits.
func TestHoldForSendGivesUpWithItsContext(t *testing.T) {
	e := &Engine{}
	e.sendMu.Lock() // the shrinker
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if _, err := e.holdForSend(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want the deadline, got %v", err)
	}
	e.sendMu.Unlock()
	outer, err := e.holdForSend(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	inner, err := e.holdForSend(context.Background()) // a send that flushes the outbox
	if err != nil {
		t.Fatal(err)
	}
	if e.sendMu.TryLock() {
		t.Fatal("shrinking started during a send")
	}
	inner()
	outer()
	if !e.sendMu.TryLock() {
		t.Fatal("still held after the send")
	}
}

// An outbox flush that gives up on a running shrink says what still waits, not "all sent".
func TestFlushOutboxReportsWhatWaitsDuringAShrink(t *testing.T) {
	eng, err := New(Options{DBPath: filepath.Join(t.TempDir(), "ob.db"), Secrets: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	if err := eng.store.EnqueueOutbox(context.Background(), OutboxItem{
		ID: "ob-1", AccountID: "acc-1", FromEmail: "me@example.org", Recipients: []string{"bob@example.org"},
		Subject: "Waiting", Status: "queued", RawEML: []byte("Subject: Waiting\r\n\r\nHi"),
	}); err != nil {
		t.Fatal(err)
	}
	eng.sendMu.Lock() // the shrinker
	defer eng.sendMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if sent, remaining := eng.flushOutbox(ctx, true, nil); sent != 0 || remaining != 1 {
		t.Fatalf("sent %d, remaining %d", sent, remaining)
	}
}
