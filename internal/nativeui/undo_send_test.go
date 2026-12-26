package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// undoSendApp is an app whose engine answers with the outbox entry id for every send.
func undoSendApp(t *testing.T) (*App, *testStack, func(what string, done func() bool)) {
	t.Helper()
	app, loop, st := keymapApp(t)
	delay := 5
	app.cfg.App.UndoSendSeconds = &delay
	run := func(what string, done func() bool) {
		t.Helper()
		if !loop.waitUntil(t, 5*time.Second, done) {
			t.Fatal(what)
		}
	}
	return app, st, run
}

func (st *testStack) answer(method, result string) {
	st.rpc.mu.Lock()
	defer st.rpc.mu.Unlock()
	if st.rpc.answers == nil {
		st.rpc.answers = map[string]string{}
	}
	st.rpc.answers[method] = result
}

func undoAnswer(id string, at time.Time) string {
	return fmt.Sprintf(`{"ok":true,"scheduled":true,"undo":true,"outboxId":%q,"scheduledAt":%d}`, id, at.Unix())
}

func writeAndSend(app *App, to, subject string) {
	app.OpenComposeNew()
	app.composeTo, app.composeSubject, app.composeBody = to, subject, "Hallo!"
	app.requestComposeSend(context.Background(), app.buildComposeReq(false))
}

func sendResult(app *App, r backend.OutboxResult) {
	raw, _ := json.Marshal(r)
	app.handleOutboxResult(context.Background(), raw)
}

func TestUndoSendTakesBackFromTheOutbox(t *testing.T) {
	app, st, run := undoSendApp(t)
	at := time.Now().Add(20 * time.Second)
	st.answer("compose.send", undoAnswer("ob-1", at))
	st.answer("outbox.reclaim", `{"reclaimed":true}`)
	writeAndSend(app, "bob@example.com", "Projekt-Update")
	if len(app.pendingSends) != 1 || app.composeOpen {
		t.Fatalf("pending %d, compose open %v", len(app.pendingSends), app.composeOpen)
	}
	// Taken back before the engine has the mail: done as soon as it has.
	app.cancelPendingSend()
	run("not taken back", func() bool { return app.composeOpen })
	if st.rpc.lastParams("compose.send")["undoSeconds"] != float64(5) || st.rpc.lastParams("outbox.reclaim")["id"] != "ob-1" {
		t.Fatalf("send %v, reclaim %v", st.rpc.lastParams("compose.send"), st.rpc.lastParams("outbox.reclaim"))
	}
	if len(app.pendingSends) != 0 || app.composeSubject != "Projekt-Update" || app.composeTo != "bob@example.com" || app.composeBaseline == app.composeSnapshot() {
		t.Fatalf("restored: %q to %q", app.composeSubject, app.composeTo)
	}

	// Two at once; the engine says one of them is on its way already.
	app.composeMissingAttAck = true
	app.requestComposeSend(context.Background(), app.buildComposeReq(false))
	run("first not queued", func() bool { return app.pendingSends[0].OutboxID == "ob-1" })
	st.answer("compose.send", undoAnswer("ob-2", at))
	writeAndSend(app, "carol@example.com", "Zweite Mail")
	run("second not queued", func() bool { return len(app.pendingSends) == 2 && app.pendingSends[1].OutboxID == "ob-2" })
	st.answer("outbox.reclaim", `{"reclaimed":false}`)
	app.cancelPendingSend(app.pendingSends[1].Nonce)
	run("no word about being late", func() bool { return hasToast(app, "Zu spät") })
	if app.composeOpen || len(app.pendingSends) != 2 {
		t.Fatal("a mail on its way must not come back as a second copy")
	}
	sendResult(app, backend.OutboxResult{ID: "ob-2", Status: "sent"})
	if len(app.pendingSends) != 1 || app.pendingSends[0].OutboxID != "ob-1" || !hasToast(app, "E-Mail gesendet") {
		t.Fatalf("after sending: %d left", len(app.pendingSends))
	}

	// Rejected by the server: back in the editor.
	st.answer("outbox.reclaim", `{"reclaimed":true}`)
	sendResult(app, backend.OutboxResult{ID: "ob-1", Status: "failed", Error: "550 no such user"})
	run("a rejected mail must come back", func() bool { return app.composeOpen && app.composeTo == "bob@example.com" })
	if len(app.pendingSends) != 0 {
		t.Fatal("bar still there")
	}
}

// The bar's mails are not in the outbox view, and follow their entry: held, due and overdue.
func TestUndoSendBarFollowsTheOutbox(t *testing.T) {
	app, _, _ := undoSendApp(t)
	now := time.Now()
	app.pendingSends = []*pendingComposeSend{{Subject: "Eins", Nonce: "n1", OutboxID: "ob-1", Deadline: now.Add(5 * time.Second)}}
	entry := backend.OutboxEntry{ID: "ob-1", Status: "queued", Undo: true, ScheduledAt: now.Add(9 * time.Second).Unix()}
	other := backend.OutboxEntry{ID: "ob-9", Status: "queued"}
	app.setOutboxItems([]backend.OutboxEntry{entry, other})
	ps := app.pendingSends[0]
	if len(app.outboxItems) != 1 || app.outboxItems[0].ID != "ob-9" || ps.Deadline.Unix() != entry.ScheduledAt {
		t.Fatalf("outbox %+v, deadline %v", app.outboxItems, ps.Deadline)
	}
	entry.HeldAt = entry.ScheduledAt - 4
	app.setOutboxItems([]backend.OutboxEntry{entry})
	if left := ps.secondsLeft(now.Add(time.Hour)); left != 4 {
		t.Fatalf("held with %d s left, want 4", left)
	}
	entry.HeldAt, entry.ScheduledAt, entry.Status = 0, now.Add(-time.Minute).Unix(), "sending"
	app.setOutboxItems([]backend.OutboxEntry{entry})
	if len(app.pendingSends) != 1 {
		t.Fatal("the bar must stay while the mail is being sent")
	}
	entry.Status = "queued"
	app.setOutboxItems([]backend.OutboxEntry{entry})
	if len(app.pendingSends) != 0 || len(app.outboxItems) != 1 || !hasToast(app, "wartet im Postausgang") {
		t.Fatal("an overdue mail belongs to the outbox view")
	}
}

func TestQuitAsksWhileACountdownRuns(t *testing.T) {
	app, st, run := undoSendApp(t)
	quits := 0
	app.onConfirmQuit = func() { quits++ }
	if app.AskQuitWithPendingSends() {
		t.Fatal("nothing to ask")
	}
	st.answer("compose.send", undoAnswer("ob-1", time.Now().Add(20*time.Second)))
	writeAndSend(app, "bob@example.com", "Vor dem Beenden")
	run("not queued", func() bool { return len(app.pendingSends) == 1 && app.pendingSends[0].OutboxID != "" })
	if !app.AskQuitWithPendingSends() {
		t.Fatal("quitting must ask")
	}
	run("countdown not stopped", func() bool { return st.rpc.lastParams("outbox.hold")["hold"] == true })
	for _, w := range []float32{1380, 400} {
		tt := ui.NewTester(app.renderQuitPendingSendsModal, w, 800)
		tt.Frame()
		tt.Frame()
		if !strings.Contains(strings.Join(tt.Texts(), " "), "noch nicht gesendet") {
			t.Fatalf("%v: no question in %v", w, tt.Texts())
		}
		if w == 1380 {
			continue
		}
		r, ok := tt.Find("Jetzt senden & beenden")
		if !ok {
			t.Fatal("no button")
		}
		tt.ClickAt(pt(r.X+r.W/2, r.Y+r.H/2))
	}
	run("not sent", func() bool { return st.rpc.lastParams("outbox.sendNow")["id"] == "ob-1" })
	if quits != 0 {
		t.Fatal("quit before the mail went out")
	}
	sendResult(app, backend.OutboxResult{ID: "ob-1", Status: "sent"})
	if quits != 1 || app.AskQuitWithPendingSends() {
		t.Fatalf("quits %d", quits)
	}
}

// quitApp has one mail in its countdown (queued: the engine has it) and counts quits.
func quitApp(t *testing.T) (*App, *testStack, func(string, func() bool), *int) {
	t.Helper()
	app, st, run := undoSendApp(t)
	quits := 0
	app.onConfirmQuit = func() { quits++ }
	st.answer("compose.send", undoAnswer("ob-1", time.Now().Add(20*time.Second)))
	writeAndSend(app, "bob@example.com", "Vor dem Beenden")
	return app, st, run, &quits
}

func clickQuitQuestion(t *testing.T, app *App, label string) {
	t.Helper()
	tt := ui.NewTester(app.renderQuitPendingSendsModal, 1380, 800)
	tt.Frame()
	tt.Frame()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no %q in %v", label, tt.Texts())
	}
	tt.ClickAt(pt(r.X+r.W/2, r.Y+r.H/2))
}

func TestStayingForgetsTheAnswersOnTheWayToQuit(t *testing.T) {
	app, st, run, _ := quitApp(t)
	run("not queued", func() bool { return app.pendingSends[0].OutboxID != "" })
	app.composeQuitConfirmed = true // "Discard & Quit" for an encrypted draft
	if !app.AskBeforeQuit() || !app.sendQuitAsk {
		t.Fatal("the second question is missing")
	}
	run("not held", func() bool { return st.rpc.lastParams("outbox.hold")["hold"] == true })
	clickQuitQuestion(t, app, "Nicht beenden")
	run("the countdown must go on", func() bool { return st.rpc.lastParams("outbox.hold")["hold"] == false })
	if app.composeQuitConfirmed || app.sendQuitAsk || app.sendsHeld {
		t.Fatal("the next quit must ask about the encrypted draft again")
	}
}

func TestSendNowAndQuitBeforeTheEngineHasTheMail(t *testing.T) {
	app, st, run, quits := quitApp(t)
	if app.pendingSends[0].OutboxID != "" || !app.AskBeforeQuit() { // its answer waits for the UI thread
		t.Fatal("must ask for a mail still being handed over")
	}
	clickQuitQuestion(t, app, "Jetzt senden & beenden")
	run("not sent once handed over", func() bool { return st.rpc.lastParams("outbox.sendNow")["id"] == "ob-1" })
	if st.rpc.lastParams("outbox.sendNow")["firstTry"] != true {
		t.Fatal("must not repeat a mail that may have arrived")
	}
	sendResult(app, backend.OutboxResult{ID: "ob-1", Status: "sent"})
	if *quits != 1 {
		t.Fatalf("quits %d", *quits)
	}
}

func TestNoQuitStaysArmed(t *testing.T) {
	for name, end := range map[string]func(app *App, st *testStack, run func(string, func() bool)){
		"rejected while asking": func(app *App, _ *testStack, _ func(string, func() bool)) {
			sendResult(app, backend.OutboxResult{ID: "ob-1", Status: "failed", Error: "550 no"})
		},
		"read-only": func(app *App, _ *testStack, _ func(string, func() bool)) {
			app.readOnly = true
			clickQuitQuestion(t, app, "Jetzt senden & beenden")
			app.readOnly = false
		},
		"taken back": func(app *App, st *testStack, run func(string, func() bool)) {
			st.answer("outbox.reclaim", `{"reclaimed":true}`)
			app.cancelPendingSend("")
			run("not taken back", func() bool { return len(app.pendingSends) == 0 })
		},
	} {
		t.Run(name, func(t *testing.T) {
			app, st, run, quits := quitApp(t)
			run("not queued", func() bool { return app.pendingSends[0].OutboxID != "" })
			app.AskBeforeQuit()
			end(app, st, run)
			if app.sendQuitAsk || app.sendQuitWait || app.sendsHeld {
				t.Fatalf("ask %v, wait %v, held %v", app.sendQuitAsk, app.sendQuitWait, app.sendsHeld)
			}
			app.pendingSends = nil
			sendResult(app, backend.OutboxResult{ID: "ob-2", Status: "sent"})
			if *quits != 0 {
				t.Fatal("a later mail quit the app")
			}
		})
	}
}

func TestCountdownMailIsNotInTheOutboxViewToo(t *testing.T) {
	app, _, run, quits := quitApp(t)
	at := time.Now().Add(20 * time.Second).Unix()
	entry := backend.OutboxEntry{ID: "ob-1", Status: "queued", ScheduledAt: at, Undo: true}
	app.setOutboxItems([]backend.OutboxEntry{entry, {ID: "ob-0", Status: "queued"}}) // before compose.send's answer
	run("not queued", func() bool { return app.pendingSends[0].OutboxID != "" })
	if len(app.outboxItems) != 1 || app.outboxItems[0].ID != "ob-0" {
		t.Fatalf("outbox view: %+v", app.outboxItems)
	}
	// Overdue, but another mail is being sent: it is only waiting for its turn.
	entry.ScheduledAt = time.Now().Add(-time.Minute).Unix()
	app.setOutboxItems([]backend.OutboxEntry{entry, {ID: "ob-0", Status: "sending"}})
	if len(app.pendingSends) != 1 {
		t.Fatal("the bar gave up a mail that waits for its turn")
	}
	// Gone without a word (events can get lost): a quit that waits for it goes on.
	app.sendQuitWait = true
	app.setOutboxItems(nil)
	if len(app.pendingSends) != 0 || *quits != 1 {
		t.Fatalf("%d pending, quits %d", len(app.pendingSends), *quits)
	}
}

// The question about an encrypted draft goes when the draft does, in its own window: the countdowns
// it had stopped go on.
func TestDraftGoneBehindTheQuitQuestion(t *testing.T) {
	for name, end := range map[string]func(*App){
		"closed": func(app *App) { app.closeCompose() },
		"sent":   func(app *App) { app.requestComposeSend(context.Background(), app.buildComposeReq(false)) },
	} {
		t.Run(name, func(t *testing.T) {
			app, st, run, _ := quitApp(t)
			run("not queued", func() bool { return app.pendingSends[0].OutboxID != "" })
			app.OpenComposeNew()
			app.composeTo, app.composeSubject, app.composeBody, app.composeEncrypt = "eva@example.com", "Geheim", "Hallo", true
			if !app.AskBeforeQuit() || !app.composeQuitAsk {
				t.Fatal("no question about the draft")
			}
			run("not held", func() bool { return st.rpc.lastParams("outbox.hold")["hold"] == true })
			end(app)
			run("the countdown must go on", func() bool { return st.rpc.lastParams("outbox.hold")["hold"] == false })
			if app.composeQuitAsk || app.sendsHeld {
				t.Fatal("question or hold left")
			}
		})
	}
}

func TestQuitAgainWhileSendingForTheQuit(t *testing.T) {
	app, st, run, quits := quitApp(t)
	run("not queued", func() bool { return app.pendingSends[0].OutboxID != "" })
	app.AskBeforeQuit()
	run("not held", func() bool { return st.rpc.lastParams("outbox.hold")["hold"] == true })
	clickQuitQuestion(t, app, "Jetzt senden & beenden")
	st.answer("outbox.hold", `{}`)
	held := app.sendsHoldSeq
	if !app.AskBeforeQuit() || !app.sendQuitAsk || app.sendsHoldSeq != held {
		t.Fatal("a second quit must ask without stopping the mails on their way")
	}
	sendResult(app, backend.OutboxResult{ID: "ob-1", Status: "sent"})
	if *quits != 1 || app.sendQuitAsk {
		t.Fatalf("quits %d, ask %v", *quits, app.sendQuitAsk)
	}
}

// A mail sent while the app only waits to quit keeps its countdown; the quit follows it.
func TestSendDuringTheQuitIsNotHeld(t *testing.T) {
	app, _, run, quits := quitApp(t)
	run("not queued", func() bool { return app.pendingSends[0].OutboxID != "" })
	app.AskBeforeQuit()
	clickQuitQuestion(t, app, "Jetzt senden & beenden")
	held := app.sendsHoldSeq
	late := &pendingComposeSend{Nonce: "late"}
	app.pendingSends = append(app.pendingSends, late)
	app.pendingSendQueued(late, backend.ComposeResult{OutboxID: "ob-2", ScheduledAt: time.Now().Add(time.Minute).Unix()})
	if app.sendsHoldSeq != held {
		t.Fatal("the late mail must not be stopped")
	}
	sendResult(app, backend.OutboxResult{ID: "ob-1", Status: "sent"})
	if *quits != 0 {
		t.Fatal("quit without the late mail")
	}
	sendResult(app, backend.OutboxResult{ID: "ob-2", Status: "sent"})
	if *quits != 1 {
		t.Fatalf("quits %d", *quits)
	}
}
