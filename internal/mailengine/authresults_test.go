package mailengine

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

func TestAuthResultsOnlyFromTheUsersServer(t *testing.T) {
	const own = "Authentication-Results: mx.example.net;\r\n dmarc=pass header.from=example.org\r\n"
	const google = "Authentication-Results: mx.google.com; dmarc=pass header.from=example.org\r\n"
	const received = "Received: from a by b; Fri, 25 Dec 2026 10:00:00 +0100\r\n"
	const rest = "From: a@example.org\r\nSubject: x\r\n\r\nbody"
	for _, tc := range []struct {
		name, raw string
		gmail, ok bool
	}{
		{"above Received", own + received + rest, false, true},
		{"after Return-Path", "Return-Path: <a@example.org>\r\n" + own + received + rest, false, true},
		{"forged below Received", received + own + rest, false, false},
		{"gmail", received + google + rest, true, true},
		{"google's name on another server", received + google + rest, false, false},
		{"another name at gmail", received + own + rest, true, false},
		{"forged google below another", received + own + google + rest, true, false},
		{"none", received + rest, true, false},
	} {
		if got := authResultsOf([]byte(tc.raw), tc.gmail); (got != "") != tc.ok {
			t.Errorf("%s: %q, want one: %v", tc.name, got, tc.ok)
		}
	}
}

// The header reaches readers of messages.get, from the raw mail and only when it is the server's.
func TestMessagesGetCarriesTrustedAuthResults(t *testing.T) {
	cfg := config.Default()
	eng, err := New(Options{DBPath: filepath.Join(t.TempDir(), "mailcove.db"), Secrets: secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil }, ConfigSaver: func(config.Config) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	const auth = "Authentication-Results: mx.example.net; dmarc=pass header.from=example.org\r\n"
	const received = "Received: from a by b; Fri, 25 Dec 2026 10:00:00 +0100\r\n"
	for id, raw := range map[string]string{"own": auth + received, "forged": received + auth} {
		m := StoredMessage{ID: id, UID: uint32(len(id)), AccountID: "acc", FolderID: "f", FolderPath: "INBOX", BodyFetched: true, RawEML: []byte(raw + "From: a@example.org\r\n\r\nx")}
		if err := eng.store.UpsertMessage(context.Background(), m); err != nil {
			t.Fatal(err)
		}
		out, err := eng.Call(context.Background(), "messages.get", map[string]any{"id": id})
		if err != nil {
			t.Fatal(err)
		}
		var d backend.MessageDetail
		if err := json.Unmarshal(out, &d); err != nil {
			t.Fatal(err)
		}
		if got := d.Headers["authentication-results"]; (got != "") != (id == "own") {
			t.Errorf("%s: %q", id, got)
		}
	}
}

// Servers that check DKIM and DMARC with separate programs write a header for each.
func TestAuthResultsOfSeveralHeaders(t *testing.T) {
	raw := "Authentication-Results: mx.b; dkim=pass header.d=a.example\r\nAuthentication-Results: mx.b; dmarc=fail header.from=a.example\r\n" +
		"Received: from x by mx.b; date\r\nAuthentication-Results: mx.b; dmarc=pass header.from=a.example\r\n\r\n"
	if got := authResultsOf([]byte(raw), false); got != "mx.b; dkim=pass header.d=a.example; dmarc=fail header.from=a.example" {
		t.Errorf("%q", got)
	}
}
