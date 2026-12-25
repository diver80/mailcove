package nativeui

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/safe"
)

// Undo send: a mail sent with a countdown goes into the engine's outbox at once, which sends it
// when the countdown ends – also when the app was quit or killed in between. What is here is the
// bar that shows the countdown, and the compose window's content for taking the mail back.

type pendingComposeSend struct {
	Subject  string
	Nonce    string
	Restore  composeDraftBackup
	OutboxID string // "" until the engine has the mail
	Deadline time.Time
	HeldAt   time.Time // the countdown stands still since then (zero: it runs)
	Busy     bool      // being taken back, or sent before its time
	undo     bool      // take it back as soon as the engine has it
	sendNow  bool      // send it as soon as the engine has it
	security *backend.ComposeSecurity
	stop     chan struct{}
	stopOnce sync.Once
}

// undoSendGrace is how long after its countdown a mail may still wait for its turn before the bar
// gives it to the outbox view.
const undoSendGrace = 5 * time.Second

func (ps *pendingComposeSend) stopTicker() {
	ps.stopOnce.Do(func() {
		if ps.stop != nil {
			close(ps.stop)
		}
	})
}

// secondsLeft is what the bar counts down, 0 when the mail is due.
func (ps *pendingComposeSend) secondsLeft(now time.Time) int {
	if !ps.HeldAt.IsZero() {
		now = ps.HeldAt
	}
	left := ps.Deadline.Sub(now)
	if left <= 0 {
		return 0
	}
	return int((left + time.Second - 1) / time.Second)
}

// enqueuePendingSend hands req to the engine with an undo countdown (UI thread).
func (a *App) enqueuePendingSend(req backend.ComposeRequest, nonce string, backup composeDraftBackup, delaySec int) {
	if nonce == "" {
		nonce = backend.NewIdempotencyKey()
	}
	req.UndoSeconds = delaySec
	ps := &pendingComposeSend{
		Subject:  strings.TrimSpace(req.Subject),
		Nonce:    nonce,
		Restore:  backup,
		Deadline: clockNow().Add(time.Duration(delaySec) * time.Second),
		stop:     make(chan struct{}),
	}
	a.pendingSends = append(a.pendingSends, ps)
	a.sendPreparedCompose(context.Background(), req, nonce, backup.ForwardMsgID, backup.ForwardHTML, backup.KeepHTML,
		backup.ForwardFrom, backup.ForwardDate, backup.ForwardSubj, backup.ForwardSep, 0, &backup, ps)
	a.startUndoSendTicker(ps)
}

func (a *App) startUndoSendTicker(ps *pendingComposeSend) {
	go func() {
		defer safe.Recover("ui.undoSendTicker")
		var done atomic.Bool
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for n := 1; !done.Load(); n++ {
			select {
			case <-ps.stop:
				return
			case <-ticker.C:
			}
			look := n%10 == 0
			// Ticks only redraw the bar's label (signal), not the whole view.
			a.postUI(func() {
				if a.findPendingSend(ps.Nonce) != ps {
					done.Store(true)
					return
				}
				a.undoSendTick++
				a.intSig(&a.undoSendTick).Set(a.undoSendTick)
				if look && ps.OutboxID != "" && ps.secondsLeft(clockNow()) == 0 {
					a.LoadOutbox(context.Background()) // no word about it: see what became of it
				}
			})
		}
	}()
}

// pendingSendQueued takes the engine's answer that ps waits in the outbox (UI thread).
func (a *App) pendingSendQueued(ps *pendingComposeSend, res backend.ComposeResult) {
	ps.OutboxID, ps.Deadline, ps.security = res.OutboxID, time.Unix(res.ScheduledAt, 0), res.Security
	// The outbox view may have loaded it before this answer came.
	a.outboxItems = slices.DeleteFunc(slices.Clone(a.outboxItems), func(it backend.OutboxEntry) bool { return it.ID == ps.OutboxID })
	switch {
	case ps.undo:
		ps.undo = false
		a.cancelPendingSend(ps.Nonce)
	case ps.sendNow:
		ps.sendNow = false
		a.commitPendingSend(context.Background(), ps.Nonce)
	case a.sendsHeld && !a.sendQuitWait:
		a.setSendsHeld(true) // it came after the others were stopped
	}
}

func (a *App) findPendingSend(nonce string) *pendingComposeSend {
	for _, ps := range a.pendingSends {
		if ps != nil && (nonce == "" || ps.Nonce == nonce) {
			return ps
		}
	}
	return nil
}

func (a *App) popPendingSend(nonce string) *pendingComposeSend {
	for i, ps := range a.pendingSends {
		if ps != nil && ps.Nonce == nonce {
			a.pendingSends = append(a.pendingSends[:i:i], a.pendingSends[i+1:]...)
			ps.stopTicker()
			return ps
		}
	}
	return nil
}

// cancelPendingSend takes a mail (the oldest without a nonce) back out of the outbox and into the
// compose window. The engine decides whether it is still there to take.
func (a *App) cancelPendingSend(nonces ...string) {
	nonce := ""
	if len(nonces) > 0 {
		nonce = nonces[0]
	}
	ps := a.findPendingSend(nonce)
	if ps == nil || ps.Busy {
		return
	}
	if ps.OutboxID == "" {
		ps.undo = true
		return
	}
	bc, err := a.client()
	if err != nil {
		return
	}
	ps.Busy = true
	go func() {
		defer safe.Recover("ui.undoSend")
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ok, err := bc.OutboxReclaim(c, ps.OutboxID)
		a.emitUpdate(func() {
			ps.Busy = false
			if err != nil {
				a.finishQuitAfterSends(false)
				a.toast(a.tr("Senden nicht abgebrochen: ", "Send not cancelled: ")+a.errText(err), "error")
				return
			}
			if !ok {
				a.toast(a.tr("Zu spät – die E-Mail wird schon gesendet", "Too late – the email is already being sent"), "warning")
				return
			}
			a.popPendingSend(ps.Nonce)
			a.finishQuitAfterSends(false)
			// A compose with unsaved edits is never wiped: it asks first, and the undone mail waits.
			a.guardComposeOpenSticky(func() { a.restoreComposeFromBackup(ps.Restore) })
			a.toast(a.tr("Senden abgebrochen — E-Mail wieder im Editor", "Send cancelled — email restored in compose"), "info")
		})
	}()
}

// undoNewestPendingSend cancels the most recently queued send that is not on its way yet (⌘Z
// takes it before any mail action) and reports whether there was one.
func (a *App) undoNewestPendingSend() bool {
	for i := len(a.pendingSends) - 1; i >= 0; i-- {
		if ps := a.pendingSends[i]; ps != nil && !ps.Busy && !ps.undo {
			a.cancelPendingSend(ps.Nonce)
			return true
		}
	}
	return false
}

// commitPendingSend sends a mail before its countdown ends. How it went arrives as outbox.result.
func (a *App) commitPendingSend(ctx context.Context, nonce string) {
	ps := a.findPendingSend(nonce)
	if ps == nil || ps.Busy || ps.undo {
		return
	}
	bc, err := a.client()
	if err != nil || a.readOnly {
		a.finishQuitAfterSends(false)
		a.toast(a.tr("Senden nicht erlaubt (Read-Only oder Offline)", "Sending not allowed (read-only or offline)"), "error")
		return
	}
	if ps.OutboxID == "" {
		ps.sendNow = true
		return
	}
	ps.Busy = true
	ps.Deadline, ps.HeldAt = clockNow(), time.Time{}
	go func() {
		defer safe.Recover("ui.sendNow")
		c, cancel := context.WithTimeout(ctx, backend.ComposeSendTimeout)
		defer cancel()
		a.sendsHoldMu.Lock() // a "stop" still on its way must not stop it again
		a.sendsHoldMu.Unlock()
		_ = bc.OutboxEndCountdown(c, ps.OutboxID)
		a.emitUpdate(func() {
			ps.Busy = false
			a.LoadOutbox(context.Background())
		})
	}()
}

// handleOutboxResult takes outbox.result: the mail left the countdown (UI thread).
func (a *App) handleOutboxResult(ctx context.Context, payload json.RawMessage) {
	var r backend.OutboxResult
	if json.Unmarshal(payload, &r) != nil || r.ID == "" {
		return
	}
	var ps *pendingComposeSend
	for _, p := range a.pendingSends {
		if p != nil && p.OutboxID == r.ID {
			ps = a.popPendingSend(p.Nonce)
			break
		}
	}
	defer a.finishQuitAfterSends(r.Status == "sent")
	a.LoadOutbox(ctx)
	switch r.Status {
	case "sent":
		if ps != nil && ps.Restore.DraftID != "" && a.selectedID == ps.Restore.DraftID {
			a.selectedID = ""
			a.selectedMsg = nil
			a.syncPreviewForMessage(nil)
		}
		a.startMessageLoad(ctx)
		a.refreshFoldersBackground(ctx)
		if r.SentCopyFailed {
			a.toast(a.tr("E-Mail gesendet – aber nicht in „Gesendet“ abgelegt", "Email sent – but not stored in Sent"), "warning")
			return
		}
		suffix := ""
		if ps != nil {
			suffix = a.composeSecuritySuffix(ps.security)
		}
		a.toast(a.tr("E-Mail gesendet", "Email sent")+suffix, "success")
	case mailengine.OutboxStatusQueued:
		a.toast(a.tr("Offline – in Postausgang eingereiht", "Offline – queued in Outbox"), "warning")
	case mailengine.OutboxStatusFailed:
		errText := a.errString(r.Error)
		inOutbox := func() {
			a.toast(a.tr("Senden fehlgeschlagen — E-Mail liegt im Postausgang: ", "Send failed — email is in the Outbox: ")+errText, "error")
		}
		bc, err := a.client()
		if ps == nil || a.composeOpen || a.readOnly || err != nil {
			inOutbox()
			return
		}
		go func() {
			defer safe.Recover("ui.sendFailed")
			c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			ok, _ := bc.OutboxReclaim(c, r.ID)
			a.emitUpdate(func() {
				if !ok {
					inOutbox()
					return
				}
				a.guardComposeOpenSticky(func() { a.restoreComposeFromBackup(ps.Restore) })
				a.toast(a.tr("Senden fehlgeschlagen — E-Mail wieder im Editor: ", "Send failed — email restored in compose: ")+errText, "error")
			})
		}()
	default:
		a.toast(a.tr("Unklar, ob die E-Mail ankam — bitte „Gesendet“ prüfen, dann den Postausgang", "Unclear whether the email arrived — please check Sent, then the Outbox"), "error")
	}
}

// setOutboxItems takes the outbox's content. Mails whose countdown the bar shows are not in the
// outbox view; the countdown follows their entry (UI thread).
func (a *App) setOutboxItems(items []backend.OutboxEntry) {
	now := clockNow()
	byID := map[string]backend.OutboxEntry{}
	sending := false
	for _, it := range items {
		byID[it.ID] = it
		sending = sending || it.Status == mailengine.OutboxStatusSending
	}
	shown := map[string]bool{}
	for _, ps := range append([]*pendingComposeSend(nil), a.pendingSends...) {
		if ps == nil || ps.OutboxID == "" {
			continue
		}
		it, there := byID[ps.OutboxID]
		if there && !ps.Busy {
			ps.Deadline, ps.HeldAt = time.Unix(it.ScheduledAt, 0), time.Time{}
			if it.HeldAt > 0 {
				ps.HeldAt = time.Unix(it.HeldAt, 0)
			}
		}
		// While one is being sent, the others wait for their turn.
		waits := there && sending && (it.Status == mailengine.OutboxStatusSending || (it.Status == mailengine.OutboxStatusQueued && it.Attempts == 0))
		if ps.Busy || waits || !ps.HeldAt.IsZero() || now.Before(ps.Deadline.Add(undoSendGrace)) {
			shown[ps.OutboxID] = true
			continue
		}
		a.popPendingSend(ps.Nonce)
		if there {
			a.toast(a.tr("Noch nicht gesendet – die E-Mail wartet im Postausgang", "Not sent yet – the email waits in the Outbox"), "warning")
		}
		a.finishQuitAfterSends(!there) // gone: it was sent, and the word about it got lost
	}
	a.outboxItems = items
	if len(shown) > 0 {
		a.outboxItems = nil
		for _, it := range items {
			if !shown[it.ID] {
				a.outboxItems = append(a.outboxItems, it)
			}
		}
	}
}

// AskBeforeQuit asks about an encrypted draft that would be lost, then about mails still in their
// countdown, and reports whether it asked (UI thread).
func (a *App) AskBeforeQuit() bool {
	if !a.composeQuitConfirmed && a.HasDirtyEncryptedCompose() {
		a.composeQuitAsk = true
		a.HoldPendingSends()
		return true
	}
	return !isMobileOS() && a.AskQuitWithPendingSends()
}

// forgetDraftQuitQuestion closes the question about an encrypted draft that is no longer open: it
// was sent or closed in its own window meanwhile. The app stays, so the countdowns go on.
func (a *App) forgetDraftQuitQuestion() {
	asked := a.composeQuitAsk
	a.composeQuitAsk, a.composeQuitConfirmed = false, false
	if asked && a.sendsHeld && !a.sendQuitAsk && !a.sendQuitWait {
		a.setSendsHeld(false)
	}
}

// AskQuitWithPendingSends asks before quitting while a countdown runs, and reports whether it
// does. The countdowns stand still until the answer, unless the mails are being sent for a quit
// already: then the question only offers not to wait for them.
func (a *App) AskQuitWithPendingSends() bool {
	if len(a.pendingSends) == 0 || a.sendQuitConfirmed || a.readOnly {
		return false
	}
	a.sendQuitAsk = true
	if !a.sendQuitWait {
		a.setSendsHeld(true)
	}
	return true
}

// HoldPendingSends stops the countdowns while a question about quitting is open.
func (a *App) HoldPendingSends() {
	if len(a.pendingSends) > 0 && !a.sendQuitWait {
		a.setSendsHeld(true)
	}
}

func (a *App) setSendsHeld(hold bool) {
	bc, err := a.client()
	if err != nil {
		return
	}
	a.sendsHeld = hold
	a.sendsHoldSeq++
	seq := a.sendsHoldSeq
	a.goSafe("holdSends", func() {
		// In order: a late "stop" must not follow the "go on".
		a.sendsHoldMu.Lock()
		defer a.sendsHoldMu.Unlock()
		if seq < a.sendsHoldDone {
			return
		}
		a.sendsHoldDone = seq
		for try := 1; ; try++ {
			c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err := bc.OutboxHold(c, hold)
			cancel()
			if err == nil {
				return
			}
			if try == 3 {
				if !hold {
					a.emitUpdate(func() {
						a.toast(a.tr("E-Mails warten noch im Postausgang – sie gehen beim nächsten Start raus: ", "Emails still wait in the Outbox – they go out at the next start: ")+a.errText(err), "warning")
					})
				}
				return
			}
			time.Sleep(time.Duration(try) * 500 * time.Millisecond)
		}
	})
}

// StayOpen is "Don't quit", however the question was closed: the app forgets the answers given on
// the way to it, and the countdowns go on (UI thread).
func (a *App) StayOpen() {
	a.composeQuitAsk, a.composeQuitConfirmed = false, false
	a.sendQuitAsk, a.sendQuitWait, a.sendQuitConfirmed = false, false, false
	if a.sendsHeld {
		a.setSendsHeld(false)
	}
	a.notifyUI()
}

// WaitPendingHandover waits until the engine has every mail that was sent: one still being built
// exists nowhere else. The app calls it when it quits.
func (a *App) WaitPendingHandover() {
	done := make(chan struct{})
	go func() { a.sendHandovers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
}

// finishQuitAfterSends goes on with a quit that waits for the mails, once the last one left.
func (a *App) finishQuitAfterSends(sent bool) {
	if !a.sendQuitAsk && !a.sendQuitWait {
		return
	}
	switch {
	case !sent && (a.sendQuitWait || len(a.pendingSends) == 0):
		a.StayOpen() // so that the user sees what happened
		return
	case !sent || len(a.pendingSends) > 0:
		return
	}
	a.sendQuitAsk, a.sendQuitWait = false, false
	if a.onConfirmQuit != nil {
		a.onConfirmQuit()
	}
}

// renderQuitPendingSendsModal is the question before quitting while mails wait for their countdown.
func (a *App) renderQuitPendingSendsModal() {
	a.modal(&a.sendQuitAsk, func() {
		n := len(a.pendingSends)
		ui.Column().Style(
			style.Width(a.modalW(480)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface),
			style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(12),
		).Children(func() {
			title := a.tr("E-Mail noch nicht gesendet", "Email not sent yet")
			if n > 1 {
				title = a.trf("%d E-Mails noch nicht gesendet", "%d emails not sent yet", n)
			}
			a.modalHeader("quit-send-x", iconSend, title, "", nil, a.StayOpen)
			text := a.tr(
				"Die Frist zum Rückgängigmachen läuft noch und ist angehalten. Später beendet MailCove sofort und sendet beim nächsten Start.",
				"The time to undo is not over yet and has been stopped. Later quits at once and sends when MailCove starts next.",
			)
			if a.sendQuitWait {
				text = a.tr(
					"Das Senden läuft noch, danach beendet sich MailCove. Später beendet MailCove sofort und sendet den Rest beim nächsten Start.",
					"Sending is still under way, then MailCove quits. Later quits at once and sends the rest when MailCove starts next.",
				)
			}
			ui.Text(text).Style(style.FontSize(12.5), style.TextColor(style.Palette.Text))
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End), style.Wrap(true)).Children(func() {
				ui.Button(a.tr("Nicht beenden", "Don't quit")).Key("quit-send-stay").OnClick(a.StayOpen)
				ui.Button(a.tr("Später senden & beenden", "Send later & quit")).Key("quit-send-later").OnClick(func() {
					a.sendQuitAsk, a.sendQuitConfirmed = false, true
					a.notifyUI()
					if a.onConfirmQuit != nil {
						a.onConfirmQuit()
					}
				})
				ui.PrimaryButton(a.tr("Jetzt senden & beenden", "Send now & quit")).Key("quit-send-now").OnClick(func() {
					a.sendQuitAsk, a.sendQuitWait = false, true
					for _, ps := range append([]*pendingComposeSend(nil), a.pendingSends...) {
						a.commitPendingSend(context.Background(), ps.Nonce)
						if !a.sendQuitWait {
							break // not possible now, and said so
						}
					}
					a.notifyUI()
				})
			})
		})
	}, a.StayOpen)
}

// renderUndoSendBar shows a bar with the countdown for each mail that can still be taken back.
func (a *App) renderUndoSendBar() {
	for _, ps := range a.pendingSends {
		if ps == nil {
			continue
		}
		subj := ps.Subject
		if subj == "" {
			subj = a.tr("(Kein Betreff)", "(No Subject)")
		}
		tickSig := a.intSig(&a.undoSendTick)
		ui.Row().Key("undo-send-bar-"+ps.Nonce).Style(style.Width(style.Fill), style.Padding(7, 12), style.Gap(8), style.Align(style.Center), style.Background(withAlpha(style.Palette.Accent, 0.14)),
			style.BorderColor(withAlpha(style.Palette.Accent, 0.55)), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Icon(iconSend).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.Accent), style.NoShrink(true))
			ui.Row().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.DynamicOn(tickSig.Get, func(int) {
					msg := a.trf("Sende „%s“…", "Sending “%s”…", subj)
					if left := ps.secondsLeft(clockNow()); left > 0 {
						msg = a.trf("Sende „%s“ in %d s…", "Sending “%s” in %d s…", subj, left)
					}
					ui.Text(msg).Style(style.FontSize(12), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				})
			})
			ui.Button(a.tr("Jetzt senden", "Send now")).Key("undo-send-now-" + ps.Nonce).Style(style.Padding(3, 9)).Disabled(ps.Busy || ps.undo || ps.sendNow).OnClick(func() {
				a.commitPendingSend(context.Background(), ps.Nonce)
				a.notifyUI()
			})
			ui.PrimaryButton(a.tr("Senden abbrechen", "Undo send")).Key("undo-send-cancel-" + ps.Nonce).Disabled(ps.Busy || ps.undo || ps.sendNow).OnClick(func() {
				a.cancelPendingSend(ps.Nonce)
				a.notifyUI()
			})
		})
	}
}
