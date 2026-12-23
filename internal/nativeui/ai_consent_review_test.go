package nativeui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

// "Refine with AI" in the quick-rule dialog sends the marked mails to exactly the backend the
// consent gate checked (the session's assistant backend), not to the saved ai.agent.
func TestQuickRuleRefineUsesGatedSessionBackend(t *testing.T) {
	var savedHits, sessionHits atomic.Int32
	saved := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		savedHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer saved.Close()
	session := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sessionHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer session.Close()

	app := newParityApp(t, nil, func(c *config.Config) {
		c.Features.Assistant = true
		c.AI.Agent = config.ProviderConfig{Backend: "openaicompat", Model: "saved-model", Endpoint: saved.URL + "/v1"}
		c.AI.Classifier = config.ProviderConfig{Backend: "openaicompat", Model: "saved-model", Endpoint: saved.URL + "/v1"}
		c.AI.Default = config.ProviderConfig{}
		c.AI.Endpoints = map[string]string{"ollama": session.URL}
	})
	if cfg, err := app.box.load(); err == nil {
		app.applyConfig(cfg)
	}
	// The user switched the assistant panel to a local Ollama for this session.
	app.agentBackend, app.agentModel = "ollama", "llama3"
	app.quickRuleOpen = true
	app.quickRuleMarked = []backend.MessageHeader{{ID: "m1", Subject: "Invoice", From: "billing@example.org"}}

	app.RefineQuickRuleWithAI(context.Background())
	if app.direct.ux.consentOpen {
		t.Fatal("a local session backend must not need consent")
	}
	if !app.quickRuleAILoading {
		t.Fatal("expected the AI request to start")
	}
	app.waitFor(t, "AI request", func() bool { return !app.quickRuleAILoading })
	if savedHits.Load() != 0 {
		t.Fatalf("mail data went to the saved agent (%d requests) although the gate checked the session backend", savedHits.Load())
	}
	if sessionHits.Load() == 0 {
		t.Fatal("the request never reached the session backend the gate checked")
	}
}
