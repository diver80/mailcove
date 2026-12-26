package copilot

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/events"
	"github.com/diver80/mailcove/internal/triage"
)

// encryptedRPC serves one encrypted mail: its text only when the call asks for decryption.
type encryptedRPC struct {
	mu       sync.Mutex
	decrypts []bool
}

func (*encryptedRPC) Connected() bool { return true }
func (e *encryptedRPC) Call(_ context.Context, method string, params any) (json.RawMessage, error) {
	if method != "messages.get" {
		return json.RawMessage(`{}`), nil
	}
	p, _ := params.(map[string]any)
	decrypt := p["decrypt"] == true
	e.mu.Lock()
	e.decrypts = append(e.decrypts, decrypt)
	e.mu.Unlock()
	if decrypt {
		return json.RawMessage(`{"id":"7","subject":"Vertrag","bodyText":"GEHEIMER INHALT","security":{"encrypted":true,"decryption":"success"}}`), nil
	}
	return json.RawMessage(`{"id":"7","subject":"Vertrag","bodyText":"","security":{"encrypted":true,"decryption":"skipped"}}`), nil
}

// Neither the model's get_message tool nor the context snapshot decrypts encrypted emails.
func TestCopilotDecryptsOnlyTheOpenMail(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Default()
	rpc := &encryptedRPC{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bc := backend.New(backend.Options{
		Engine:     rpc,
		Events:     events.NewHub(),
		Store:      triage.NewStoreAt(tmp),
		LoadConfig: func() (config.Config, error) { return cfg, nil },
	})
	r := &Runner{ConfigLoader: func() (config.Config, error) { return cfg, nil }, Backend: bc}

	out := r.executeTool(ctx, &runState{bc: bc, cfg: cfg, lang: "de"}, "get_message", `{"id":"7"}`)
	if strings.Contains(out.content, "GEHEIMER INHALT") || !strings.Contains(out.content, "encrypted email: content not available") {
		t.Fatalf("get_message must not decrypt: %s", out.content)
	}

	snap := r.collectContextSnapshot(ctx, bc, nil, "de", "", "7")
	if strings.Contains(snap, "GEHEIMER INHALT") || !strings.Contains(snap, "encrypted email: content not available") {
		t.Fatalf("context snapshot must not leak decrypted content: %s", snap)
	}
	rpc.mu.Lock()
	defer rpc.mu.Unlock()
	if len(rpc.decrypts) != 2 || rpc.decrypts[0] || rpc.decrypts[1] {
		t.Fatalf("decrypt flags = %v, want [false false]", rpc.decrypts)
	}
}
