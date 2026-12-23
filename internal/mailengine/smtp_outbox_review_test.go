package mailengine

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

// L1: a connection that drops while the body is uploaded (before the terminating ".") cannot
// have delivered the mail, so the error must be retryable, not "outcome unknown".
func TestSMTPBodyUploadDropIsRetryable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = c.Write([]byte("220 drop ESMTP\r\n"))
				buf := make([]byte, 32*1024)
				inData, got := false, 0
				for {
					n, err := c.Read(buf)
					if err != nil {
						return
					}
					if inData {
						got += n
						if got > 64*1024 {
							// Drop mid-body (reset, like a lost Wi-Fi), never seeing the final dot.
							if tc, ok := c.(*net.TCPConn); ok {
								_ = tc.SetLinger(0)
							}
							return
						}
						continue
					}
					for _, line := range strings.Split(strings.TrimSpace(string(buf[:n])), "\r\n") {
						u := strings.ToUpper(line)
						switch {
						case strings.HasPrefix(u, "EHLO"), strings.HasPrefix(u, "HELO"):
							_, _ = c.Write([]byte("250-drop\r\n250 AUTH PLAIN\r\n"))
						case strings.HasPrefix(u, "AUTH"):
							_, _ = c.Write([]byte("235 ok\r\n"))
						case strings.HasPrefix(u, "DATA"):
							inData = true
							_, _ = c.Write([]byte("354 go\r\n"))
						default:
							_, _ = c.Write([]byte("250 OK\r\n"))
						}
					}
				}
			}(c)
		}
	}()

	host, portS, _ := net.SplitHostPort(ln.Addr().String())
	var port int
	_, _ = fmt.Sscanf(portS, "%d", &port)
	acc := config.DirectAccount{ID: "acc-drop", Email: "me@example.org", SMTPHost: host, SMTPPort: port, SMTPTLS: "plain"}
	body := bytes.Repeat([]byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ\r\n"), 16<<20/64)
	raw := append([]byte("From: me@example.org\r\nTo: bob@example.org\r\nSubject: big\r\n\r\n"), body...)
	err = SendSMTP(context.Background(), acc, "pw", "me@example.org", []string{"bob@example.org"}, raw)
	if err == nil {
		t.Fatal("expected an error for a dropped upload")
	}
	if IsSMTPOutcomeUnknown(err) {
		t.Fatalf("body upload drop classified as outcome unknown: %v", err)
	}
	if !isTransientNetworkError(err) {
		t.Fatalf("body upload drop must be retryable (transient): %v", err)
	}
}

// L5: the outbox list (read every 30 s by the flush loop) carries no message blobs; one entry
// is loaded with its message on demand.
func TestOutboxListIsMetadataOnly(t *testing.T) {
	eng, err := New(Options{DBPath: filepath.Join(t.TempDir(), "ob.db"), Secrets: secretstore.NewMemoryStore()})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	ctx := context.Background()
	big := append([]byte("Subject: Big\r\n\r\n"), bytes.Repeat([]byte("x"), 1<<20)...)
	for i := 0; i < 3; i++ {
		if err := eng.store.EnqueueOutbox(ctx, OutboxItem{ID: fmt.Sprintf("ob-%d", i), AccountID: "acc", FromEmail: "me@example.org",
			Recipients: []string{"bob@example.org"}, Subject: "Big", RawEML: big}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := eng.store.ListOutbox(ctx)
	if err != nil || len(items) != 3 {
		t.Fatalf("list: %d %v", len(items), err)
	}
	for _, it := range items {
		if it.RawEML != nil {
			t.Fatalf("list loaded the message of %s (%d bytes)", it.ID, len(it.RawEML))
		}
		if it.Subject != "Big" || len(it.Recipients) != 1 || it.Status != OutboxStatusQueued {
			t.Fatalf("metadata lost: %+v", it)
		}
	}
	if n, err := eng.store.CountOutbox(ctx); err != nil || n != 3 {
		t.Fatalf("count: %d %v", n, err)
	}
	it, err := eng.store.GetOutbox(ctx, "ob-1")
	if err != nil || !bytes.Equal(it.RawEML, big) || it.Subject != "Big" {
		t.Fatalf("get: %d bytes, %v", len(it.RawEML), err)
	}
	if _, err := eng.store.GetOutbox(ctx, "nope"); err == nil || !strings.HasPrefix(err.Error(), "not_found") {
		t.Fatalf("missing entry: %v", err)
	}
}
