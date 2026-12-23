package jobs

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

// starTB reports some mails as starred when the job asks for their current state.
type starTB struct {
	*jobTB
	starred map[string]bool
}

func (f *starTB) CallHost(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if method == "host.triage.present" {
		out := map[string]Presence{}
		for id := range f.starred {
			out[id] = Presence{InInbox: true, Flagged: true}
		}
		return json.Marshal(map[string]any{"present": out})
	}
	return f.jobTB.CallHost(ctx, method, params)
}

// A mail the owner starred while the run waited for the model is not archived/trashed by the
// job on its own; its suggestion stays for review, marked protected.
func TestJobSkipsAutoActionForMailStarredDuringRun(t *testing.T) {
	cfg := jobConfig()
	cfg.Mailbox.TriageJobs[0].AutoActions = []string{config.TriageActRead, config.TriageActTrash}
	r, tb, _, store, _ := jobRunner(t, cfg)
	r.rpc = &starTB{jobTB: tb, starred: map[string]bool{"p2": true}} // "Rabatt nur heute" -> trash 0.99
	if _, err := r.RunJob(context.Background(), cfg.Mailbox.TriageJobs[0], "run-1", "manual"); err != nil {
		t.Fatal(err)
	}
	for _, id := range tb.appliedIDs() {
		if id == "p2:trash" {
			t.Fatalf("starred mail was trashed: %v", tb.appliedIDs())
		}
	}
	found := false
	for _, it := range tb.applied {
		if it.ID == "p1" {
			found = true
			if !it.Auto {
				t.Fatalf("auto item not marked auto: %+v", it)
			}
		}
	}
	if !found {
		t.Fatalf("unstarred mail p1 should still be applied: %v", tb.appliedIDs())
	}
	st, _ := store.Load()
	if sg := st.Classifications["p2"].Suggestion; sg == nil || sg.Decision != triage.DecisionPending || sg.Protected != "flagged" {
		t.Fatalf("p2 suggestion = %+v, want pending and protected by the star", sg)
	}
}
