package mailengine

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/config"
)

// A server (or the network) that drops the connection before the SMTP greeting must count as a
// transient failure, so a send goes to the outbox retry queue. go-smtp's Extension() used to
// hide the failed greeting and the engine reported "server does not support AUTH" instead.
// Found by the Docker integration tests (internal/integration, scenario 6).
func TestSMTPDroppedGreetingIsTransient(t *testing.T) {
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
			_ = c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(port)
	acc := config.DirectAccount{Email: "me@example.org", SMTPHost: "127.0.0.1", SMTPPort: p, SMTPTLS: "plain"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = SendSMTP(ctx, acc, "pw", "me@example.org", []string{"you@example.org"}, []byte("Subject: x\r\n\r\nx\r\n"))
	if err == nil {
		t.Fatal("send over a dropped connection succeeded")
	}
	if strings.Contains(err.Error(), "AUTH") {
		t.Fatalf("dropped greeting reported as missing AUTH: %v", err)
	}
	if !isTransientNetworkError(err) {
		t.Fatalf("dropped greeting is not transient (no outbox retry): %v", err)
	}
}
