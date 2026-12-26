package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/signin"
)

const (
	reloadDebounce = 500 * time.Millisecond
	reloadMaxDelay = 2 * time.Second
)

// client returns the in-process backend (mail engine, AI layer, jobs).
func (a *App) client() (*backend.Client, error) {
	if a.opts.Backend == nil {
		return nil, backend.ErrOffline
	}
	return a.opts.Backend, nil
}

// liveClient returns the backend or nil (for the copilot runner).
func (a *App) liveClient() *backend.Client {
	return a.opts.Backend
}

// runEventStream follows the engine's events until ctx ends.
func (a *App) runEventStream(ctx context.Context) {
	bc, err := a.client()
	if err != nil {
		return
	}
	id, ch := bc.Subscribe()
	if ch == nil {
		return
	}
	defer bc.Unsubscribe(id)
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			a.handleEngineEvent(ctx, ev.Event, ev.Data)
		}
	}
}

// handleEngineEvent reacts to one engine event. Safe from any goroutine.
func (a *App) handleEngineEvent(ctx context.Context, name string, payload json.RawMessage) {
	switch name {
	case "mail.new":
		a.handleNewMail(ctx, payload)
	case "mail.sync":
		var p struct {
			AccountID string `json:"accountId"`
		}
		_ = json.Unmarshal(payload, &p)
		a.emitUpdate(func() { delete(a.syncErrors, p.AccountID) })
		a.msgReload.trigger(func() { a.RefreshAll(ctx) })
	case "mail.sync.error":
		var p struct {
			AccountID string `json:"accountId"`
			Error     string `json:"error"`
		}
		if json.Unmarshal(payload, &p) == nil && p.AccountID != "" {
			a.emitUpdate(func() { a.syncErrors[p.AccountID] = p.Error })
		}
	case "mail.updated":
		a.msgReload.trigger(func() { a.LoadMessages(ctx) })
	case "calendar.changed":
		a.calReload.trigger(func() { a.RefreshAll(ctx) })
	case "mail.actions.failed":
		var p backend.ActionsFailed
		if json.Unmarshal(payload, &p) == nil && p.Count > 0 {
			a.emitUpdate(func() {
				a.toast(a.trf("Der Mailserver hat eine Änderung an %d Mail(s) abgelehnt, sie wurde zurückgenommen: %s", "The mail server refused a change to %d email(s), so it was taken back: %s", p.Count, a.errText(errors.New(p.Error))), "error")
			})
		}
	case "outbox.result":
		a.emitUpdate(func() { a.handleOutboxResult(ctx, payload) })
	case "outbox.changed":
		a.LoadOutbox(ctx)
	default:
		a.handleJobEvent(ctx, name, payload)
	}
}

type newMailPayload struct {
	AccountID string                  `json:"accountId"`
	FolderID  string                  `json:"folderId"`
	Folder    string                  `json:"folder"`
	Count     int                     `json:"count"`
	Messages  []backend.MessageHeader `json:"messages"`
}

// handleNewMail takes a mail.new payload. Safe from any goroutine.
func (a *App) handleNewMail(ctx context.Context, payload json.RawMessage) {
	var p newMailPayload
	_ = json.Unmarshal(payload, &p)
	if len(p.Messages) > 0 {
		for i := range p.Messages {
			if p.Messages[i].AccountID == "" {
				p.Messages[i].AccountID = p.AccountID
			}
		}
		a.emitUpdate(func() { a.notifyNewMail(p.Messages) })
	}
	a.msgReload.trigger(func() { a.LoadMessages(ctx) })
}

// notifyNewMail raises desktop alerts for unseen mails (UI thread).
func (a *App) notifyNewMail(msgs []backend.MessageHeader) {
	var fresh, incoming []backend.MessageHeader
	for _, m := range msgs {
		if m.ID != "" && !a.seenMails[m.ID] {
			a.seenMails[m.ID] = true
			if m.Muted || a.isQuietAccount(m.AccountID) {
				continue
			}
			incoming = append(incoming, m)
			if !a.holdQuietMail(m) {
				fresh = append(fresh, m)
			}
		}
	}
	looks := 0
	for _, m := range incoming {
		if looks == signInMaxLooks || !signin.SubjectRe.MatchString(m.Subject) {
			continue
		}
		looks++
		if a.notifyEnabled && len(fresh) == 1 && fresh[0].ID == m.ID {
			// One alert, once it is known whether a click can copy a code.
			a.lookForSignIn(m, func(f signInFind) {
				if a.notifyEnabled { // may have been switched off meanwhile
					a.pushMailAlert(m, f.Code != "")
				}
			})
			fresh = nil
			continue
		}
		a.lookForSignIn(m, nil)
	}
	if a.notifyEnabled {
		a.announceMails(fresh)
	}
}

// pushMailAlert announces one new mail (UI thread).
func (a *App) pushMailAlert(m backend.MessageHeader, hasCode bool) {
	al := AlertItem{
		ID:        alertMailPrefix + m.ID,
		Kind:      "mail",
		Title:     shortSender(m.From),
		Subtitle:  a.tr("Neue E-Mail", "New Email"),
		Body:      m.Subject,
		MessageID: m.ID,
		CreatedAt: clockNow(),
	}
	if hasCode {
		al.ID, al.Subtitle, al.Body = alertCodePrefix+m.ID, a.tr("Anmeldecode", "Sign-in code"), a.signInAlertText()
	}
	a.pushAlert(al)
}

// debouncer coalesces bursts of engine events into one reload (trailing edge, max delay bound).
type debouncer struct {
	delay, maxDelay time.Duration

	mu    sync.Mutex
	timer *time.Timer
	first time.Time
}

func (d *debouncer) trigger(fn func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := clockNow()
	if d.timer != nil {
		if now.Sub(d.first) >= d.maxDelay {
			return // keep the already scheduled run so bursts cannot starve the reload
		}
		d.timer.Stop()
	} else {
		d.first = now
	}
	d.timer = time.AfterFunc(d.delay, func() {
		d.mu.Lock()
		d.timer = nil
		d.mu.Unlock()
		fn()
	})
}

func (d *debouncer) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
}
