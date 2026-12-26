package mailengine

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

const (
	proxyPass   = iota
	proxyRefuse // answers NO when flags are fetched
	proxyCut    // closes the connection then
	proxySilent // accepts connections and never answers
	proxyFull   // refuses to store mails
	proxyGone   // hangs up at once
	proxyNoDel  // closes the connection when a mail is marked deleted
	proxyMoved  // lets the server move mails, and closes the connection instead of passing on its answer
	proxyBusy   // answers NO [UNAVAILABLE] when a folder is opened to look at
	proxyNoAuth // refuses to sign in
)

// faultyIMAPProxy forwards to target and misbehaves as mode says. It counts connections in dials.
func faultyIMAPProxy(t *testing.T, target string, mode, dials *atomic.Int32) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	serve := func(c net.Conn) {
		defer func() { _ = c.Close() }()
		s, err := net.Dial("tcp", target)
		if err != nil {
			return
		}
		defer func() { _ = s.Close() }()
		var out sync.Mutex    // the proxy's own answers go between the server's
		var lost atomic.Value // the tag of the command whose answer is lost
		go func() {
			defer func() { _ = c.Close() }()
			b := make([]byte, 4096)
			for {
				n, err := s.Read(b)
				if tag, _ := lost.Load().(string); tag != "" && err == nil {
					if strings.Contains(string(b[:n]), tag+" OK") {
						return
					}
					continue
				}
				out.Lock()
				_, _ = c.Write(b[:n])
				out.Unlock()
				if err != nil {
					return
				}
			}
		}()
		r := bufio.NewReader(c)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if m := mode.Load(); strings.Contains(line, "UID FETCH") && m == proxyCut || strings.Contains(line, `\Deleted`) && m == proxyNoDel {
				return
			} else if strings.Contains(line, "UID MOVE") && m == proxyMoved {
				lost.Store(strings.Fields(line)[0])
			} else if strings.Contains(line, "UID FETCH") && m == proxyRefuse {
				out.Lock()
				_, _ = fmt.Fprintf(c, "%s NO try later\r\n", strings.Fields(line)[0])
				out.Unlock()
				continue
			} else if (strings.Contains(line, " LOGIN ") || strings.Contains(line, " AUTHENTICATE ")) && m == proxyNoAuth {
				out.Lock()
				_, _ = fmt.Fprintf(c, "%s NO [UNAVAILABLE] later\r\n", strings.Fields(line)[0])
				out.Unlock()
				continue
			} else if strings.Contains(line, " EXAMINE ") && m == proxyBusy {
				out.Lock()
				_, _ = fmt.Fprintf(c, "%s NO [UNAVAILABLE] later\r\n", strings.Fields(line)[0])
				out.Unlock()
				continue
			} else if strings.Contains(line, " APPEND ") && m == proxyFull {
				out.Lock()
				_, _ = fmt.Fprintf(c, "%s NO [OVERQUOTA] full\r\n", strings.Fields(line)[0])
				out.Unlock()
				continue
			}
			_, _ = s.Write([]byte(line))
		}
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			dials.Add(1)
			if mode.Load() == proxyGone {
				_ = c.Close()
				continue
			}
			if mode.Load() == proxySilent {
				t.Cleanup(func() { _ = c.Close() })
				continue
			}
			go serve(c)
		}
	}()
	return l.Addr().String()
}

// In doubt a mail stays in the inbox: whatever the server answers, or does not answer.
func TestArchiveCopiedCodesInDoubt(t *testing.T) {
	ctx := context.Background()
	addr, u, stop := startTestIMAPServer(t, "me@example.org", "pw")
	defer stop()
	for i := 1; i <= 7; i++ {
		appendMemMsg(t, u, "INBOX", fmt.Sprintf("From: a@b.de\nTo: me@example.org\nSubject: Code %d\nMessage-ID: <c%d@x>\n\nYour code is 12345%d\n", i, i, i))
	}
	if err := u.Create("Archive", nil); err != nil {
		t.Fatal(err)
	}
	var mode, dials atomic.Int32
	host, port, _ := net.SplitHostPort(faultyIMAPProxy(t, addr, &mode, &dials))
	var p int
	_, _ = fmt.Sscanf(port, "%d", &p)
	var mu sync.Mutex
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	cfg.App.ArchiveCopiedCodes = true
	eng, err := New(Options{
		DBPath: filepath.Join(t.TempDir(), "mailcove.db"), Secrets: secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { mu.Lock(); defer mu.Unlock(); return cfg, nil },
		ConfigSaver:  func(c config.Config) error { mu.Lock(); defer mu.Unlock(); cfg = c; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	acc, err := eng.SaveAccount(ctx, config.DirectAccount{Name: "Test", Email: "me@example.org", IMAPHost: host, IMAPPort: p, IMAPTLS: "plain"}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SyncAccount(ctx, acc.ID, false); err != nil {
		t.Fatal(err)
	}
	id := func(n int) string {
		t.Helper()
		var id string
		if err := eng.store.db.QueryRow(`SELECT id FROM messages WHERE folder_path='INBOX' AND subject=?`, fmt.Sprintf("Code %d", n)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	start := time.Now()
	later := start.Add(CodeArchiveDelay + time.Second)
	note := func(n int) {
		t.Helper()
		if err := eng.NoteCodeCopied(ctx, id(n), start); err != nil {
			t.Fatal(err)
		}
	}
	// check runs the archiving and compares how many mails were moved and still wait.
	check := func(what string, now time.Time, archived, waiting int) {
		t.Helper()
		n, err := eng.ArchiveCopiedCodes(ctx, now, "")
		items, _ := eng.codeArchiveItems(ctx)
		if n != archived || len(items) != waiting {
			t.Fatalf("%s: archived %d, waiting %v (%v), want %d and %d", what, n, items, err, archived, waiting)
		}
	}

	note(1)
	mode.Store(proxyRefuse)
	check("flags refused", later, 0, 1)
	mode.Store(proxyCut)
	check("connection lost", later.Add(codeArchiveRetry), 0, 1)
	mode.Store(proxyPass)
	check("too early to retry", later.Add(codeArchiveRetry+time.Minute), 0, 1)
	check("server is back", later.Add(2*codeArchiveRetry), 1, 0)

	note(2)
	m, err := eng.store.GetMessageHeader(ctx, id(2))
	if err != nil {
		t.Fatal(err)
	}
	c, err := dialIMAP(ctx, acc, "pw", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	uid := imap.UIDSetNum(imap.UID(m.UID))
	if _, err := c.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	if err := c.Store(uid, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.UIDExpunge(uid).Close(); err != nil {
		t.Fatal(err)
	}
	check("gone on the server", later, 0, 0)

	validity := func(d int) {
		t.Helper()
		if _, err := eng.store.db.Exec(`UPDATE folders SET uid_validity=uid_validity+? WHERE path='INBOX'`, d); err != nil {
			t.Fatal(err)
		}
	}
	note(3)
	validity(1)
	check("folder was recreated", later, 0, 0)
	validity(-1)

	enable := func(on bool) { mu.Lock(); defer mu.Unlock(); cfg.Direct.Accounts[0].Enabled = on }
	note(4)
	enable(false)
	before := dials.Load()
	check("account paused", later, 0, 0)
	if dials.Load() != before {
		t.Fatal("a paused account was contacted")
	}
	enable(true)

	// Snoozed and back in the inbox before the archiving ran once.
	note(5)
	if err := eng.SnoozeMessage(ctx, id(5), time.Now().Add(-time.Second).Unix()); err != nil {
		t.Fatal(err)
	}
	if woke, err := eng.WakeExpiredSnoozed(ctx); err != nil || len(woke) != 1 {
		t.Fatalf("woke %d (%v)", len(woke), err)
	}
	check("snooze is over", later, 0, 0)
	if err := eng.SnoozeMessage(ctx, id(6), later.Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	note(6)
	check("copied while snoozed", later, 0, 0)

	// A server that does not answer is left alone for a while, and given up after a day.
	note(7)
	mode.Store(proxySilent)
	eng.imapPool.drop(acc.ID) // the proxy is silent on new connections only
	silent := func(what string, now time.Time, wantDials int32, waiting int) {
		t.Helper()
		short, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		before := dials.Load()
		if n, _ := eng.ArchiveCopiedCodes(short, now, ""); n != 0 {
			t.Fatalf("%s: archived %d", what, n)
		}
		if items, _ := eng.codeArchiveItems(ctx); dials.Load()-before != wantDials || len(items) != waiting {
			t.Fatalf("%s: %d connections, waiting %v", what, dials.Load()-before, items)
		}
	}
	silent("no answer", later, 1, 1)
	silent("a minute later", later.Add(time.Minute), 0, 1)
	silent("a day later", later.Add(25*time.Hour), 1, 0)
	if n := countFolder(t, eng, acc.ID, "Archive"); n > 1 {
		t.Fatalf("archived %d mails", n)
	}
}
