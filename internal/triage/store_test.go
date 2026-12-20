package triage

import (
	"testing"

	"github.com/diver80/mailcove/internal/config"
)

func TestSaveScanBatchPreservesUserDecisionAgainstStalePendingRun(t *testing.T) {
	store := NewStoreAt(t.TempDir())

	// Initial scan posts a pending suggestion from run-1.
	initial := Classification{
		MessageID:    "m1",
		AccountID:    "acc1",
		Subject:      "Weekly Digest",
		Bucket:       BucketNewsletter,
		KanbanColumn: "done",
		Suggestion: &Suggestion{
			RunID:     "run-1",
			Action:    config.TriageActArchive,
			Decision:  DecisionPending,
			CreatedAt: "2026-12-20T05:00:00Z",
		},
	}
	if _, err := store.SaveScanBatch([]Classification{initial}, nil); err != nil {
		t.Fatalf("initial SaveScanBatch: %v", err)
	}

	// User accepts the suggestion at 05:01:00Z.
	accepted := initial
	accepted.Suggestion = &Suggestion{
		RunID:     "run-1",
		Action:    config.TriageActArchive,
		Decision:  DecisionAccepted,
		CreatedAt: "2026-12-20T05:00:00Z",
		DecidedAt: "2026-12-20T05:01:00Z",
	}
	if _, err := store.SaveScanBatch([]Classification{accepted}, nil); err != nil {
		t.Fatalf("accept SaveScanBatch: %v", err)
	}

	// Case 1: Slow run with the SAME RunID flushes a stale pending snapshot.
	staleSameRun := initial
	staleSameRun.Suggestion = &Suggestion{
		RunID:     "run-1",
		Action:    config.TriageActArchive,
		Decision:  DecisionPending,
		CreatedAt: "2026-12-20T05:00:00Z",
	}
	st, err := store.SaveScanBatch([]Classification{staleSameRun}, nil)
	if err != nil {
		t.Fatalf("stale same-run SaveScanBatch: %v", err)
	}
	if got := st.Classifications["m1"].Suggestion; got == nil || got.Decision != DecisionAccepted {
		t.Fatalf("expected DecisionAccepted preserved against same-run stale snapshot, got %+v", got)
	}

	// Case 2: Slow concurrent run started before DecidedAt flushes a stale pending snapshot.
	staleEarlierRun := initial
	staleEarlierRun.Suggestion = &Suggestion{
		RunID:     "run-0",
		Action:    config.TriageActTrash,
		Decision:  DecisionPending,
		CreatedAt: "2026-12-20T04:59:30Z",
	}
	st, err = store.SaveScanBatch([]Classification{staleEarlierRun}, nil)
	if err != nil {
		t.Fatalf("stale earlier-run SaveScanBatch: %v", err)
	}
	if got := st.Classifications["m1"].Suggestion; got == nil || got.Decision != DecisionAccepted {
		t.Fatalf("expected DecisionAccepted preserved against earlier-run stale snapshot, got %+v", got)
	}

	// Case 3: A genuinely newer run created AFTER DecidedAt may supersede with a new suggestion.
	newerRun := initial
	newerRun.Suggestion = &Suggestion{
		RunID:     "run-2",
		Action:    config.TriageActSnooze,
		Decision:  DecisionPending,
		CreatedAt: "2026-12-20T05:05:00Z",
	}
	st, err = store.SaveScanBatch([]Classification{newerRun}, nil)
	if err != nil {
		t.Fatalf("newer-run SaveScanBatch: %v", err)
	}
	if got := st.Classifications["m1"].Suggestion; got == nil || got.RunID != "run-2" || got.Decision != DecisionPending {
		t.Fatalf("expected newer run-2 suggestion to apply, got %+v", got)
	}
}
