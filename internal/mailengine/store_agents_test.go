package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/signin"
)

// An agent must neither see a code in a list nor find it out by searching for its digits.
func TestAgentListsAndSearchHideSignInMails(t *testing.T) {
	eng := newActivityTestEngine(t, "")
	ctx := context.Background()
	put := func(id, subject, text, html, snippet string, age int) {
		t.Helper()
		at := time.Now().Add(-time.Duration(age) * time.Minute)
		if err := eng.store.UpsertMessage(ctx, StoredMessage{ID: id, AccountID: "a", FolderID: "a:INBOX", FolderPath: "INBOX", UID: uint32(age + 1), MessageID: "<" + id + "@x>", ThreadID: id,
			Subject: subject, From: "no-reply@example.org", DateISO: at.Format(time.RFC3339), DateUnix: at.Unix(), BodyText: text, BodyHTML: html, BodyFetched: true, Snippet: snippet}); err != nil {
			t.Fatal(err)
		}
	}
	put("own-line", "Bitte bestätigen", "Gib den folgenden 6-stelligen Code ein, um dich anzumelden\n\n482913", "", "Gib den folgenden 6-stelligen Code ein, um dich anzumelden 482913", 0)
	put("html", "Verify your identity", "Please view as HTML. 482913", "<p>Your verification code is</p><h1>482913</h1>", "Please view", 1)
	for i := range 4 {
		put(fmt.Sprintf("room%d", i), "Lunch", "Room 482913", "", "Room 482913", 2+i)
	}
	list := func(params map[string]any) backend.MessagesPage {
		t.Helper()
		raw, err := eng.rpcMessagesList(ctx, params)
		if err != nil {
			t.Fatal(err)
		}
		var page backend.MessagesPage
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	if p := list(map[string]any{"q": "4829"}); p.Total != 6 {
		t.Fatalf("the user finds %d mails, want 6", p.Total)
	}
	for _, limit := range []int{1, 2, 4, 50} {
		p := list(map[string]any{"q": "4829", "limit": limit, "forAgents": true})
		if len(p.Messages) != min(limit, 4) || p.Total != min(limit+1, 4) {
			t.Errorf("limit %d: %d mails, total %d", limit, len(p.Messages), p.Total)
		}
		for _, m := range p.Messages {
			if !strings.HasPrefix(m.ID, "room") {
				t.Errorf("search found %s", m.ID)
			}
		}
	}
	if p := list(map[string]any{"q": "4829", "limit": 2, "cursor": "2", "forAgents": true}); len(p.Messages) != 2 || p.Messages[0].ID != "room2" {
		t.Errorf("second page: %+v", p)
	}
	p := list(map[string]any{"forAgents": true})
	if len(p.Messages) != 6 {
		t.Fatalf("%d mails listed", len(p.Messages))
	}
	for _, m := range p.Messages[:2] {
		if m.Subject != signin.Hidden || m.Snippet != "" {
			t.Errorf("%s: %q %q", m.ID, m.Subject, m.Snippet)
		}
	}
	if p.Messages[2].Snippet != "Room 482913" {
		t.Errorf("an ordinary mail: %+v", p.Messages[2])
	}
}
