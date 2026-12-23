package triage

import "testing"

// Every mail of a conversation keeps its own card: the newest mail of a thread must not replace
// (or be replaced by) the card of an older mail, and a decision on one card sticks.
func TestSaveScanBatchKeepsOneCardPerMailInAThread(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	sug := func(run string) *Suggestion {
		return &Suggestion{Action: "archive", Confidence: 0.9, Decision: DecisionPending, RunID: run}
	}
	a := Classification{MessageID: "A", HeaderMessageID: "<a@x>", ThreadID: "root@x", AccountID: "acc1", Bucket: BucketFYI, Suggestion: sug("r1")}
	b := Classification{MessageID: "B", HeaderMessageID: "<b@x>", ThreadID: "root@x", AccountID: "acc1", Bucket: BucketFYI, Suggestion: sug("r1")}
	st, err := s.SaveScanBatch([]Classification{b, a}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Classifications) != 2 {
		t.Fatalf("want one card per mail, got %d: %v", len(st.Classifications), keys(st))
	}
	if _, err := s.SetDecision([]string{"A"}, DecisionDismissed, ""); err != nil {
		t.Fatal(err)
	}
	// Run 2 brings a fresh pending snapshot for B only; A's dismissal must survive.
	b.Suggestion = sug("r2")
	st, err = s.SaveScanBatch([]Classification{b}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Classifications["A"].Suggestion; got == nil || got.Decision != DecisionDismissed {
		t.Fatalf("A's dismissal was lost: %+v (cards %v)", got, keys(st))
	}
	if _, ok := st.Classifications["B"]; !ok {
		t.Fatalf("B's card missing: %v", keys(st))
	}

	// A resync that gives A a new local number keeps A's card (found by RFC Message-ID).
	a2 := a
	a2.MessageID, a2.Suggestion = "A2", nil
	st, err = s.SaveScanBatch([]Classification{a2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, old := st.Classifications["A"]; old || st.Classifications["A2"].Suggestion == nil || st.Classifications["A2"].Suggestion.Decision != DecisionDismissed {
		t.Fatalf("resynced mail lost its card or decision: %v", keys(st))
	}
}

func keys(st State) []string {
	var out []string
	for k := range st.Classifications {
		out = append(out, k)
	}
	return out
}
