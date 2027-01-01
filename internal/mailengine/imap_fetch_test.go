package mailengine

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// fetchServer answers one FETCH with reply ("%s" is the command's tag), then hangs up if cut.
func fetchServer(t *testing.T, reply string, cut bool) *imapclient.Client {
	t.Helper()
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		r := bufio.NewReader(server)
		_, _ = io.WriteString(server, "* PREAUTH [CAPABILITY IMAP4rev1] ready\r\n")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			tag, cmd, _ := strings.Cut(line, " ")
			if !strings.Contains(strings.ToUpper(cmd), "FETCH") {
				_, _ = fmt.Fprintf(server, "%s OK done\r\n", tag)
				continue
			}
			_, _ = io.WriteString(server, strings.ReplaceAll(reply, "%s", tag))
			if cut {
				return
			}
		}
	}()
	c := imapclient.New(client, nil)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestCollectFetch(t *testing.T) {
	sec := &imap.FetchItemBodySection{Peek: true}
	opts := &imap.FetchOptions{UID: true, Flags: true, BodySection: []*imap.FetchItemBodySection{sec}}
	const whole = "* 1 FETCH (UID 7 FLAGS (\\Seen) BODY[] {5}\r\nhello)\r\n"

	c := fetchServer(t, whole+"* 2 FETCH (UID 8 BODY[] {0}\r\n)\r\n%s OK done\r\n", false)
	got, err := collectFetch(c, imap.UIDSetNum(7, 8), opts)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %d messages, err %v", len(got), err)
	}
	if got[0].UID != 7 || len(got[0].Flags) != 1 || string(got[0].FindBodySection(sec)) != "hello" || got[1].UID != 8 {
		t.Fatalf("unexpected messages %+v, %+v", got[0], got[1])
	}

	// Run with -race: the connection breaks inside the second message's content.
	for range 20 {
		c := fetchServer(t, whole+"* 2 FETCH (UID 8 BODY[] {5000}\r\n"+strings.Repeat("x", 3000), true)
		got, err := collectFetch(c, imap.UIDSetNum(7, 8), opts)
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("err = %v, want unexpected EOF", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d whole messages, want 1", len(got))
		}
		select {
		case <-c.Closed():
		case <-time.After(5 * time.Second):
			t.Fatal("the broken connection stayed open")
		}
	}
}
