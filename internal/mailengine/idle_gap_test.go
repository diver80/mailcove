package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/events"
	"github.com/diver80/mailcove/internal/secretstore"
)

// A mail that reaches INBOX after the worker's sync but before its IDLE connection selected
// INBOX is not announced by IDLE (it only reports changes after SELECT). The watcher must notice
// the moved UIDNEXT and sync at once instead of waiting for the next full sync (15 min).
// Found by the Docker integration tests (internal/integration, scenario 4).
func TestIdleSyncsMailThatArrivedBeforeSelect(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	addr, memUser, stop := startTestIMAPServer(t, "gap@example.org", "pw")
	defer stop()
	appendMemMsg(t, memUser, "INBOX", "From: a@example.org\nTo: gap@example.org\nSubject: old\nMessage-ID: <old@x>\n\nold\n")

	host, portStr, _ := net.SplitHostPort(addr)
	var port int
	_, _ = fmt.Sscanf(portStr, "%d", &port)
	cfg := config.Default()
	var mu sync.Mutex
	eng, err := New(Options{
		DBPath:  filepath.Join(t.TempDir(), "gap.db"),
		Secrets: secretstore.NewMemoryStore(),
		Events:  events.NewHub(),
		ConfigLoader: func() (config.Config, error) {
			mu.Lock()
			defer mu.Unlock()
			return cfg, nil
		},
		ConfigSaver: func(c config.Config) error {
			mu.Lock()
			cfg = c
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	acc, err := eng.SaveAccount(ctx, config.DirectAccount{Email: "gap@example.org", IMAPHost: host, IMAPPort: port, IMAPTLS: "plain"}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SyncAccount(ctx, acc.ID, false); err != nil {
		t.Fatal(err)
	}

	// The gap: new mail after the sync, before the watcher's SELECT.
	appendMemMsg(t, memUser, "INBOX", "From: a@example.org\nTo: gap@example.org\nSubject: in the gap\nMessage-ID: <gap@x>\n\nnew\n")

	id, ch := eng.Events().Subscribe()
	defer eng.Events().Unsubscribe(id)
	idleCtx, stopIdle := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = eng.idleOnce(idleCtx, acc, false)
	}()
	defer func() {
		stopIdle()
		<-done
	}()

	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Event != "mail.new" {
				continue
			}
			var p struct {
				Messages []struct {
					Subject string `json:"subject"`
				} `json:"messages"`
			}
			_ = json.Unmarshal(ev.Data, &p)
			if len(p.Messages) == 1 && p.Messages[0].Subject == "in the gap" {
				return
			}
			t.Fatalf("unexpected mail.new %s", ev.Data)
		case <-timeout:
			t.Fatal("mail that arrived before the IDLE SELECT was not synced")
		}
	}
}
