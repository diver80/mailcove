package jobs

import (
	"context"
	"testing"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

// Two mails of one conversation each get their own suggestion; a later run neither re-sends the
// newest one to the model nor auto-applies it again, and a dismissal sticks.
func TestJobKeepsSuggestionsPerMailInAThread(t *testing.T) {
	cfg := jobConfig()
	cfg.Mailbox.TriageJobs[0].AutoActions = []string{config.TriageActArchive}
	r, tb, model, store, _ := jobRunner(t, cfg)
	tb.messages = []triage.MessageInput{ // newest first, like host.triage.collect
		{ID: "b", ThreadID: "root@x", AccountID: "acc1", Subject: "Re: Status", From: "bot@ci.de", BodyText: "zweite", Unread: true, HeaderMessageID: "<b@x>"},
		{ID: "a", ThreadID: "root@x", AccountID: "acc1", Subject: "Status", From: "bot@ci.de", BodyText: "erste", Unread: true, HeaderMessageID: "<a@x>"},
	}
	model.answers = map[string]ai.SuggestOutput{
		"Re: Status": {Action: "archive", Confidence: 0.5, Bucket: "fyi", Urgency: "low"},
		"Status":     {Action: "archive", Confidence: 0.5, Bucket: "fyi", Urgency: "low"},
	}
	if _, err := r.RunJob(context.Background(), cfg.Mailbox.TriageJobs[0], "run-1", "manual"); err != nil {
		t.Fatal(err)
	}
	st, _ := store.Load()
	if st.Classifications["a"].Suggestion == nil || st.Classifications["b"].Suggestion == nil {
		t.Fatalf("want a card with a suggestion for each mail, got %v", st.Classifications)
	}
	if err := r.DismissSuggestions([]string{"a"}); err != nil {
		t.Fatal(err)
	}
	calls := model.calls
	if _, err := r.RunJob(context.Background(), cfg.Mailbox.TriageJobs[0], "run-2", "manual"); err != nil {
		t.Fatal(err)
	}
	if model.calls != calls {
		t.Fatalf("run 2 sent known mails to the model again (%d -> %d calls)", calls, model.calls)
	}
	st, _ = store.Load()
	if sg := st.Classifications["a"].Suggestion; sg == nil || sg.Decision != triage.DecisionDismissed {
		t.Fatalf("dismissal of a did not stick: %+v", sg)
	}
	if sg := st.Classifications["b"].Suggestion; sg == nil || sg.RunID != "run-1" {
		t.Fatalf("b's suggestion was replaced: %+v", sg)
	}
	if len(tb.appliedIDs()) != 0 {
		t.Fatalf("low-confidence suggestions applied: %v", tb.appliedIDs())
	}
}

// A new reply in a known thread goes to the model itself instead of reusing the older mail's
// classification (and never inherits its suggestion).
func TestScanClassifiesNewReplyInKnownThread(t *testing.T) {
	tb := &fakeTB{messages: []triage.MessageInput{
		{ID: "1", ThreadID: "root@x", AccountID: "acc1", Subject: "Angebot", From: "kunde@firma.de", BodyText: "zur Info", Unread: true, HeaderMessageID: "<1@x>"},
	}}
	cfg := triageConfig()
	cfg.AI.Classifier = config.ProviderConfig{Backend: "ollama"} // local: no consent needed
	r, _, store := testRunner(t, cfg, tb)
	if _, err := r.Scan(context.Background(), "s1", "", "manual"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateSuggestions(func(id string, c *triage.Classification) bool {
		c.Suggestion = &triage.Suggestion{Action: "archive", Decision: triage.DecisionPending, HeaderMessageID: "<1@x>"}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	var seen []string
	r.classify = func(_ context.Context, _ config.AIConfig, m triage.MessageInput, base triage.Classification) (triage.Classification, error) {
		seen = append(seen, m.ID)
		base.Stage, base.Summary = "stage1-llm", "model: "+m.BodyForAI()
		return base, nil
	}
	tb.messages = []triage.MessageInput{
		{ID: "2", ThreadID: "root@x", AccountID: "acc1", Subject: "Angebot", From: "kunde@firma.de", BodyText: "Bitte heute entscheiden", Unread: true, HeaderMessageID: "<2@x>"},
		tb.messages[0],
	}
	if _, err := r.Scan(context.Background(), "s2", "", "manual"); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != "2" {
		t.Fatalf("model calls in scan 2 = %v, want only the new reply", seen)
	}
	st, _ := store.Load()
	if c := st.Classifications["2"]; c.Summary != "model: Bitte heute entscheiden" || c.Suggestion != nil {
		t.Fatalf("new reply reused the older mail's result: %+v", c)
	}
	if c := st.Classifications["1"]; c.Suggestion == nil {
		t.Fatalf("older mail lost its card: %+v", st.Classifications)
	}
}
