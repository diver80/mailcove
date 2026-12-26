package mailengine

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

// poolEngine is an engine with one account behind a proxy that counts the connections.
func poolEngine(t *testing.T, caps ...imap.Cap) (*Engine, config.DirectAccount, *atomic.Int32, *atomic.Int32, []StoredMessage) {
	t.Helper()
	ctx := context.Background()
	addr, u, stop := startTestIMAPServerCaps(t, "me@example.org", "pw", caps...)
	t.Cleanup(stop)
	for i := 1; i <= 6; i++ {
		appendMemMsg(t, u, "INBOX", fmt.Sprintf("From: a@b.de\nTo: me@example.org\nSubject: Mail %d\nMessage-ID: <p%d@x>\n\nText %d\n", i, i, i))
	}
	if err := u.Create("Archive", nil); err != nil {
		t.Fatal(err)
	}
	var mode, dials atomic.Int32
	host, port, _ := net.SplitHostPort(faultyIMAPProxy(t, addr, &mode, &dials))
	p, _ := strconv.Atoi(port)
	var mu sync.Mutex
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	eng, err := New(Options{
		DBPath: filepath.Join(t.TempDir(), "mailcove.db"), Secrets: secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { mu.Lock(); defer mu.Unlock(); return cfg, nil },
		ConfigSaver:  func(c config.Config) error { mu.Lock(); defer mu.Unlock(); cfg = c; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	acc, err := eng.SaveAccount(ctx, config.DirectAccount{Name: "Test", Email: "me@example.org", IMAPHost: host, IMAPPort: p, IMAPTLS: "plain"}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SyncAccount(ctx, acc.ID, false); err != nil {
		t.Fatal(err)
	}
	inbox, _ := eng.store.FindFolderByType(ctx, acc.ID, "inbox")
	rows, err := eng.store.db.Query(`SELECT id FROM messages WHERE folder_id=? ORDER BY uid`, inbox.ID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	_ = rows.Close()
	var msgs []StoredMessage
	for _, id := range ids {
		m, err := eng.store.GetMessage(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		msgs = append(msgs, m)
	}
	if len(msgs) != 6 {
		t.Fatalf("%d mails", len(msgs))
	}
	return eng, acc, &mode, &dials, msgs
}

func (p *imapPool) idleCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.idle)
}

func TestActionsShareAConnection(t *testing.T) {
	ctx := context.Background()
	eng, acc, _, dials, msgs := poolEngine(t)
	before := dials.Load()
	for i, m := range msgs[:4] {
		action := map[string]any{"id": m.ID, "archive": true}
		if i%2 == 1 {
			action = map[string]any{"id": m.ID, "read": true}
		}
		if _, err := eng.rpcMessagesActions(ctx, action); err != nil {
			t.Fatal(err)
		}
		if _, err := eng.fetchMessageBodyIMAP(ctx, acc, msgs[5]); err != nil {
			t.Fatal(err)
		}
	}
	if n := dials.Load() - before; n != 0 {
		t.Fatalf("%d new connections although the sync left one open", n)
	}
	// Several at a time use a connection each, but not all stay open.
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if _, err := eng.fetchMessageBodyIMAP(ctx, acc, msgs[5]); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := eng.imapPool.idleCount(); n < 1 || n > imapPoolPerAccount {
		t.Fatalf("%d idle connections", n)
	}
	// A cancelled command leaves nothing half done for the next one.
	cancelled, cancel := context.WithCancel(ctx)
	c, err := eng.borrowIMAP(cancelled, acc, "pw")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	eng.returnIMAP(cancelled, c)
	select {
	case <-c.Closed():
	case <-time.After(5 * time.Second):
		t.Fatal("still open")
	}
}

// A kept connection the network dropped, or that belongs to an old password, is not used.
func TestStaleConnectionsAreReplaced(t *testing.T) {
	ctx := context.Background()
	eng, acc, _, dials, msgs := poolEngine(t)
	fetch := func() {
		t.Helper()
		if _, err := eng.fetchMessageBodyIMAP(ctx, acc, msgs[0]); err != nil {
			t.Fatal(err)
		}
	}
	age := func(d time.Duration) {
		eng.imapPool.mu.Lock()
		defer eng.imapPool.mu.Unlock()
		for i := range eng.imapPool.idle {
			eng.imapPool.idle[i].since = time.Now().Round(0).Add(-d)
		}
	}
	fetch()
	before := dials.Load()
	age(10 * time.Second) // asks the server first
	if fetch(); dials.Load() != before {
		t.Fatal("a working connection was thrown away")
	}
	age(time.Hour) // the computer slept
	if fetch(); dials.Load() != before+1 {
		t.Fatalf("%d", dials.Load()-before)
	}
	eng.imapPool.mu.Lock()
	kept := eng.imapPool.idle[len(eng.imapPool.idle)-1].c
	eng.imapPool.mu.Unlock()
	_ = kept.Close() // the server hung up
	if fetch(); dials.Load() != before+2 {
		t.Fatalf("%d", dials.Load()-before)
	}
	if _, err := eng.borrowIMAP(ctx, acc, "wrong"); err == nil {
		t.Fatal("signed in with a wrong password")
	}
	if _, err := eng.SaveAccount(ctx, acc, ""); err != nil {
		t.Fatal(err)
	}
	if n := eng.imapPool.idleCount(); n != 0 {
		t.Fatalf("%d connections with the old settings", n)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	if n := eng.imapPool.idleCount(); n != 0 {
		t.Fatalf("%d connections after closing", n)
	}
}

func TestUnusedConnectionsClose(t *testing.T) {
	old := imapPoolIdle
	imapPoolIdle = 300 * time.Millisecond
	t.Cleanup(func() { imapPoolIdle = old }) // after the engine closed
	eng, _, _, _, _ := poolEngine(t)
	for end := time.Now().Add(5 * time.Second); eng.imapPool.idleCount() > 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("still open")
		}
	}
}

// The server refuses a mail before its text was sent (mailbox full). The connection must not come
// back for others in that state.
func TestRefusedAppendLeavesNoStuckConnection(t *testing.T) {
	eng, acc, mode, _, _ := poolEngine(t)
	mode.Store(proxyFull)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := eng.appendMessageIMAP(ctx, acc, "INBOX", []byte("Subject: x\r\n\r\n"+strings.Repeat("text\r\n", 1500)), nil, ""); err == nil {
		t.Fatal("not refused")
	}
	done := make(chan error, 1)
	go func() { _, err := eng.syncAccountIMAP(ctx, acc, false); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the next operation hangs")
	}
}

func TestPausedKeepsNoConnection(t *testing.T) {
	ctx := context.Background()
	eng, acc, _, _, msgs := poolEngine(t)
	for _, paused := range []bool{true, false} {
		eng.SetWorkersPaused(paused)
		if _, err := eng.fetchMessageBodyIMAP(ctx, acc, msgs[0]); err != nil {
			t.Fatal(err)
		}
		if n := eng.imapPool.idleCount(); (n == 0) != paused {
			t.Fatalf("paused=%v: %d connections", paused, n)
		}
	}
}
