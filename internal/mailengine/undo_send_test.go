package mailengine

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// undoMail sends a mail with an undo countdown and returns its result.
func undoMail(t *testing.T, eng *Engine, accountID, subject string, seconds int) backend.ComposeResult {
	t.Helper()
	raw, err := eng.Call(context.Background(), "compose.send", backend.ComposeRequest{
		AccountID: accountID, To: []string{"alice@example.org"}, Subject: subject, Body: "Text " + subject,
		UndoSeconds: seconds, IdempotencyKey: "key-" + subject,
	})
	if err != nil {
		t.Fatalf("compose.send: %v", err)
	}
	res := backend.ParseComposeResult(raw)
	if !res.Undo || !res.Scheduled || res.OutboxID == "" {
		t.Fatalf("want an undo entry, got %s", raw)
	}
	return res
}

func outboxWait(t *testing.T, eng *Engine, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		items, err := eng.ListOutbox(context.Background())
		if err == nil && len(items) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("outbox has %+v, want %d entries", items, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestUndoSendGoesOutOnceTheCountdownEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	eng, acc, _, _, smtpBody, cleanup := setupTestEngineWithIMAPAndSMTP(t, nil)
	defer cleanup()
	sub, evs := eng.Events().Subscribe()
	defer eng.Events().Unsubscribe(sub)
	done := make(chan struct{})
	go func() { defer close(done); eng.runOutboxLoop(ctx) }()
	defer func() { cancel(); <-done }()

	before := time.Now()
	res := undoMail(t, eng, acc.ID, "Gleich", 1)
	if left := time.Unix(res.ScheduledAt, 0).Sub(before); left < time.Second || left > 3*time.Second {
		t.Fatalf("countdown of %v, want at least the second asked for", left)
	}
	// Neither flush takes it early.
	eng.FlushOutboxNow(ctx)
	if time.Now().Unix() < res.ScheduledAt {
		outboxWait(t, eng, 1)
	}
	outboxWait(t, eng, 0)
	if !strings.Contains(*smtpBody, "Text Gleich") {
		t.Fatalf("sent %q", *smtpBody)
	}
	for {
		select {
		case ev := <-evs:
			if ev.Event != "outbox.result" {
				continue
			}
			var r backend.OutboxResult
			_ = json.Unmarshal(ev.Data, &r)
			if r.ID != res.OutboxID || r.Status != outboxResultSent || r.SentCopyFailed {
				t.Fatalf("result %+v", r)
			}
			return
		case <-time.After(5 * time.Second):
			t.Fatal("no outbox.result")
		}
	}
}

func TestUndoSendTakesTheMailBackAndSendsItAgain(t *testing.T) {
	ctx := context.Background()
	eng, acc, _, _, smtpBody, cleanup := setupTestEngineWithIMAPAndSMTP(t, nil)
	defer cleanup()
	first := undoMail(t, eng, acc.ID, "Zurueck", 30)
	ok, err := eng.ReclaimOutbox(ctx, first.OutboxID)
	if err != nil || !ok {
		t.Fatalf("reclaim = %v, %v", ok, err)
	}
	if ok, _ := eng.ReclaimOutbox(ctx, first.OutboxID); ok {
		t.Fatal("a mail can be taken back only once")
	}
	eng.FlushOutboxNow(ctx)
	if *smtpBody != "" {
		t.Fatalf("a mail taken back went out: %s", *smtpBody)
	}
	// The same text again, with the same key, is a new send and not the answer of the first.
	second := undoMail(t, eng, acc.ID, "Zurueck", 30)
	if second.OutboxID == first.OutboxID {
		t.Fatal("the key of a mail taken back must be free again")
	}
	if err := eng.SendOutboxNow(ctx, second.OutboxID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(*smtpBody, "Text Zurueck") {
		t.Fatalf("sent %q", *smtpBody)
	}
	if ok, _ := eng.ReclaimOutbox(ctx, second.OutboxID); ok {
		t.Fatal("a sent mail cannot be taken back")
	}
}

func TestUndoSendHoldStopsTheCountdown(t *testing.T) {
	ctx := context.Background()
	eng, acc, _, _, smtpBody, cleanup := setupTestEngineWithIMAPAndSMTP(t, nil)
	defer cleanup()
	res := undoMail(t, eng, acc.ID, "Halt", 10)
	st := eng.store
	at := res.ScheduledAt
	if err := st.HoldOutbox(ctx, true, at-7); err != nil {
		t.Fatal(err)
	}
	// Held past its time: nobody sends it, not even a flush that listed it before.
	if _, err := st.db.Exec(`UPDATE outbox SET scheduled_at = 1, next_retry_at = 1`); err != nil {
		t.Fatal(err)
	}
	eng.FlushOutboxNow(ctx)
	if ok, _ := st.ClaimOutboxItem(ctx, res.OutboxID); ok || *smtpBody != "" {
		t.Fatal("a held mail went out")
	}
	if _, err := st.db.Exec(`UPDATE outbox SET scheduled_at = ?`, at); err != nil {
		t.Fatal(err)
	}
	if err := st.HoldOutbox(ctx, false, at+100); err != nil {
		t.Fatal(err)
	}
	it, err := st.GetOutbox(ctx, res.OutboxID)
	if err != nil || it.HeldAt != 0 || it.ScheduledAt != at+107 {
		t.Fatalf("7 s were left: %+v (%v)", it, err)
	}
	// Quit while held: the next start sends it.
	_ = st.HoldOutbox(ctx, true, at)
	if _, err := st.RecoverInterruptedOutbox(ctx); err != nil {
		t.Fatal(err)
	}
	if it, _ = st.GetOutbox(ctx, res.OutboxID); it.HeldAt != 0 || it.Status != OutboxStatusQueued {
		t.Fatalf("after a restart: %+v", it)
	}
}

// Undo and the flush race for the same row: exactly one of them gets the mail.
func TestUndoSendRaceHasOneWinner(t *testing.T) {
	ctx := context.Background()
	eng, acc, _, _, _, cleanup := setupTestEngineWithIMAPAndSMTP(t, nil)
	defer cleanup()
	for range 40 {
		res := undoMail(t, eng, acc.ID, "Rennen", 5)
		if _, err := eng.store.db.Exec(`UPDATE outbox SET scheduled_at = 1`); err != nil {
			t.Fatal(err)
		}
		var claimed, back bool
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); claimed, _ = eng.store.ClaimOutboxItem(ctx, res.OutboxID) }()
		go func() { defer wg.Done(); back, _ = eng.ReclaimOutbox(ctx, res.OutboxID) }()
		wg.Wait()
		if claimed == back {
			t.Fatalf("claimed=%v taken back=%v", claimed, back)
		}
		_ = eng.store.DeleteOutbox(ctx, res.OutboxID)
		if _, err := eng.store.db.Exec(`DELETE FROM idempotency_keys`); err != nil {
			t.Fatal(err)
		}
	}
}

// "Send now" while the entry is being sent must not queue it again: a crash would send it twice.
func TestSendNowLeavesAnEntryBeingSentAlone(t *testing.T) {
	ctx := context.Background()
	eng, acc, _, _, _, cleanup := setupTestEngineWithIMAPAndSMTP(t, nil)
	defer cleanup()
	res := undoMail(t, eng, acc.ID, "Unterwegs", 5)
	if _, err := eng.store.db.Exec(`UPDATE outbox SET status = 'sending'`); err != nil {
		t.Fatal(err)
	}
	_ = eng.store.RescheduleOutbox(ctx, res.OutboxID, time.Now().Unix())
	if it, _ := eng.store.GetOutbox(ctx, res.OutboxID); it.Status != OutboxStatusSending {
		t.Fatalf("status %q", it.Status)
	}
	if ok, _ := eng.ReclaimOutbox(ctx, res.OutboxID); ok {
		t.Fatal("taken back while being sent")
	}
}
