package copilot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/events"
	"github.com/diver80/mailcove/internal/triage"
)

type multiMsgRPC struct {
	mu       sync.Mutex
	calls    map[string]int
	decrypts []bool
}

func (*multiMsgRPC) Connected() bool { return true }

func (m *multiMsgRPC) Call(_ context.Context, method string, params any) (json.RawMessage, error) {
	if method != "messages.get" {
		return json.RawMessage(`{}`), nil
	}
	p, _ := params.(map[string]any)
	id, _ := p["id"].(string)
	decrypt := p["decrypt"] == true
	m.mu.Lock()
	if m.calls == nil {
		m.calls = make(map[string]int)
	}
	m.calls[id]++
	m.decrypts = append(m.decrypts, decrypt)
	m.mu.Unlock()

	if id == "enc" {
		if decrypt {
			return json.RawMessage(`{"id":"enc","subject":"Secret","bodyText":"TOP SECRET BODY","security":{"encrypted":true,"decryption":"success"}}`), nil
		}
		return json.RawMessage(`{"id":"enc","subject":"Secret","bodyText":"","security":{"encrypted":true,"decryption":"skipped"}}`), nil
	}
	return json.RawMessage(fmt.Sprintf(`{"id":%q,"subject":"Subject %s","from":"sender%s@example.com","bodyText":"Body content for %s"}`, id, id, id, id)), nil
}

func TestCollectContextSnapshotIncludesCheckedMessagesWithoutDecrypting(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Default()
	rpc := &multiMsgRPC{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bc := backend.New(backend.Options{
		Engine:     rpc,
		Events:     events.NewHub(),
		Store:      triage.NewStoreAt(tmp),
		LoadConfig: func() (config.Config, error) { return cfg, nil },
	})
	r := &Runner{ConfigLoader: func() (config.Config, error) { return cfg, nil }, Backend: bc}

	// Selected mail "m2" is also in checkedIDs alongside "m1" and encrypted "enc".
	snap := r.collectContextSnapshot(ctx, bc, nil, "de", "", "m2", "m1", "m2", "enc", "m1")
	if !strings.Contains(snap, "Markierte Mails (3 ausgewählt):") {
		t.Fatalf("expected German checked mails header, got:\n%s", snap)
	}
	if !strings.Contains(snap, "Body content for m1") || !strings.Contains(snap, "Body content for m2") {
		t.Fatalf("expected both checked mails in snapshot, got:\n%s", snap)
	}
	if strings.Contains(snap, "TOP SECRET BODY") || !strings.Contains(snap, triage.EncryptedPlaceholder) {
		t.Fatalf("encrypted checked mail must never be decrypted in snapshot:\n%s", snap)
	}
	if strings.Contains(snap, "Ausgewählte Mail:") {
		t.Fatalf("selected mail already in checked list should not be duplicated as separate block:\n%s", snap)
	}

	rpc.mu.Lock()
	m2Calls := rpc.calls["m2"]
	for _, dec := range rpc.decrypts {
		if dec {
			rpc.mu.Unlock()
			t.Fatalf("decrypt=true must never be passed from collectContextSnapshot")
		}
	}
	rpc.mu.Unlock()
	if m2Calls != 1 {
		t.Fatalf("expected selected+checked m2 to be fetched once, got %d", m2Calls)
	}

	// When selected mail is NOT in checkedIDs, both blocks appear.
	snap2 := r.collectContextSnapshot(ctx, bc, nil, "en", "", "m9", "m1", "m2")
	if !strings.Contains(snap2, "Selected email:") || !strings.Contains(snap2, "Body content for m9") {
		t.Fatalf("expected separate selected email block when not in checkedIDs:\n%s", snap2)
	}
	if !strings.Contains(snap2, "Marked emails (2 selected):") || !strings.Contains(snap2, "Body content for m1") {
		t.Fatalf("expected English checked emails block:\n%s", snap2)
	}
}

func TestBuildSystemPromptCheckedIDsAndCap(t *testing.T) {
	cfg := config.Default()
	ids := make([]string, 12)
	for i := range ids {
		ids[i] = fmt.Sprintf("m%d", i+1)
	}

	de := BuildSystemPrompt("de", cfg, true, "", "m1", ids...)
	if !strings.Contains(de, "Markierte Mail-IDs (10 von 12):") || !strings.Contains(de, "m10") || strings.Contains(de, "m11") {
		t.Fatalf("unexpected German system prompt for capped checked IDs:\n%s", de)
	}

	en := BuildSystemPrompt("en", cfg, true, "", "m1", "a", "b", "a")
	if !strings.Contains(en, "Checked/marked message IDs (2): a, b") {
		t.Fatalf("unexpected English system prompt for checked IDs:\n%s", en)
	}
}
