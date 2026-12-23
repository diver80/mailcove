package jobs

import (
	"context"
	"testing"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

// A scan must not send mails to a classifier on another machine just because the chat agent
// uses a local model of the same backend.
func TestScanAsksConsentForRemoteClassifierEndpoint(t *testing.T) {
	tb := &fakeTB{messages: []triage.MessageInput{
		{ID: "1", ThreadID: "a@x", AccountID: "acc1", Subject: "Projektupdate", From: "colleague@firma.de", BodyText: "Kurzes Update", Unread: true, HeaderMessageID: "h1"},
	}}
	cfg := triageConfig()
	cfg.AI.CloudConsentProviders = nil
	cfg.AI.Agent = config.ProviderConfig{Backend: "ollama"}
	cfg.AI.Classifier = config.ProviderConfig{Backend: "ollama", Endpoint: "http://gpu-box.example.net:11434"}
	r, _, store := testRunner(t, cfg, tb)
	called := 0
	r.classify = func(_ context.Context, _ config.AIConfig, _ triage.MessageInput, base triage.Classification) (triage.Classification, error) {
		called++
		return base, nil
	}
	if _, err := r.Scan(context.Background(), "scan-remote", "", "manual"); err != nil {
		t.Fatal(err)
	}
	if called != 0 {
		t.Fatalf("remote classifier called %d times without consent", called)
	}
	st, _ := store.Load()
	if got := st.Classifications["1"]; got.SummaryKey != "sum_ai_consent" {
		t.Fatalf("expected sum_ai_consent, got %+v", got)
	}
}

// The same for a triage job whose own provider endpoint is remote.
func TestJobAsksConsentForRemoteProviderEndpoint(t *testing.T) {
	cfg := jobConfig()
	cfg.AI.CloudConsentProviders = nil
	cfg.AI.Agent = config.ProviderConfig{Backend: "ollama"}
	cfg.Mailbox.TriageJobs[0].Provider = config.ProviderConfig{Backend: "ollama", Endpoint: "https://llm.example.com"}
	r, _, model, _, _ := jobRunner(t, cfg)
	run, err := r.RunJob(context.Background(), cfg.Mailbox.TriageJobs[0], "run-1", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if model.calls != 0 || run.Error != "ai_consent_missing" {
		t.Fatalf("model calls = %d, error = %q; want no call and ai_consent_missing", model.calls, run.Error)
	}
}
