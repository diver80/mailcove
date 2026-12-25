package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

func (e *Engine) rpcMessagesSnooze(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		ID        string `json:"id"`
		UntilUnix int64  `json:"untilUnix"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if err := e.SnoozeMessage(ctx, p.ID, p.UntilUnix); err != nil {
		return nil, err
	}
	return marshalJSON(map[string]any{"ok": true})
}

func (e *Engine) rpcMessagesWakeSnoozed(ctx context.Context) (json.RawMessage, error) {
	msgs, err := e.WakeExpiredSnoozed(ctx)
	if err != nil {
		return nil, err
	}
	return marshalJSON(map[string]any{"messages": msgs})
}

func (e *Engine) rpcMessagesSnoozedCount(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	return marshalJSON(map[string]any{"count": e.CountSnoozed(ctx, p.AccountID)})
}

func (e *Engine) rpcMessagesWaitingReply(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
	}
	_ = decodeParams(params, &p)
	msgs, err := e.ListWaitingReplyMessages(ctx, p.AccountID)
	if err != nil {
		return nil, err
	}
	return marshalJSON(map[string]any{"messages": msgs})
}

func (e *Engine) rpcMessagesSubscriptions(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
	}
	_ = decodeParams(params, &p)
	subs, err := e.ListSubscriptions(ctx, p.AccountID)
	if err != nil {
		return nil, err
	}
	return marshalJSON(map[string]any{"subscriptions": subs})
}

func (e *Engine) ownEmailAddresses(accountID string) []string {
	cfg := e.loadConfig()
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		addr := strings.ToLower(strings.TrimSpace(raw))
		if addr != "" && !seen[addr] {
			seen[addr] = true
			out = append(out, addr)
		}
	}
	for _, acc := range cfg.Direct.Accounts {
		if accountID != "" && acc.ID != accountID {
			continue
		}
		add(acc.Email)
		for _, al := range acc.Aliases {
			add(al.Email)
		}
	}
	return out
}

// SnoozeMessage sets or clears (untilUnix <= 0) a snooze timestamp on msgID and notifies listeners.
func (e *Engine) SnoozeMessage(ctx context.Context, msgID string, untilUnix int64) error {
	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return fmt.Errorf("not_found: message %q", msgID)
	}
	if untilUnix < 0 {
		untilUnix = 0
	}
	if untilUnix > 0 { // it has to be there when the time is up
		if err := e.forgetCodeCopied(ctx, m.ID); err != nil {
			return err
		}
	}
	if err := e.store.SetMessageSnooze(ctx, m.ID, untilUnix); err != nil {
		return err
	}
	e.emitMailSync(m.AccountID)
	return nil
}

// CountSnoozed returns the number of actively snoozed messages for accountID (or all accounts).
func (e *Engine) CountSnoozed(ctx context.Context, accountID string) int {
	return e.store.CountSnoozed(ctx, accountID, time.Now().Unix())
}

// WakeExpiredSnoozed resets expired snooze timers, marks those mails unread so they return to Focus,
// clears \Seen on writable IMAP folders in the background, and emits sync events.
func (e *Engine) WakeExpiredSnoozed(ctx context.Context) ([]backend.MessageHeader, error) {
	woke, wasRead, err := e.store.wakeExpiredSnoozed(ctx, time.Now().Unix())
	if err != nil || len(woke) == 0 {
		return nil, err
	}
	e.clearSeenAfterWakeAsync(woke, wasRead)
	accounts := map[string]bool{}
	out := make([]backend.MessageHeader, 0, len(woke))
	for _, m := range woke {
		accounts[m.AccountID] = true
		out = append(out, storedToHeader(m, strings.EqualFold(m.FolderPath, "INBOX")))
	}
	for accID := range accounts {
		e.emitMailSync(accID)
	}
	return out, nil
}

func (e *Engine) clearSeenAfterWakeAsync(woke []StoredMessage, wasRead map[string]bool) {
	if len(wasRead) == 0 {
		return
	}
	cfg := e.loadConfig()
	if cfg.Mailbox.ReadOnly {
		return
	}
	unreadFalse := false
	byAccFolder := map[string]map[string][]StoredMessage{}
	var accOrder []string
	for _, m := range woke {
		if !wasRead[m.ID] || m.UID == 0 || m.FolderPath == "" || !cfg.Mailbox.CanWrite(m.AccountID) {
			continue
		}
		acc, ok := e.findAccount(m.AccountID)
		if !ok || strings.TrimSpace(acc.IMAPHost) == "" {
			continue
		}
		folders, exists := byAccFolder[m.AccountID]
		if !exists {
			folders = map[string][]StoredMessage{}
			byAccFolder[m.AccountID] = folders
			accOrder = append(accOrder, m.AccountID)
		}
		folders[m.FolderPath] = append(folders[m.FolderPath], m)
	}
	if len(accOrder) == 0 {
		return
	}
	e.mu.RLock()
	closed := e.closed
	if !closed {
		e.wg.Add(1)
	}
	e.mu.RUnlock()
	if closed {
		return
	}
	go func() {
		defer e.wg.Done()
		for _, accID := range accOrder {
			acc, ok := e.findAccount(accID)
			if !ok {
				continue
			}
			var ops []folderBatchOp
			for folderPath, msgs := range byAccFolder[accID] {
				ops = append(ops, folderBatchOp{
					FolderPath: folderPath,
					Read:       &unreadFalse,
					Messages:   msgs,
				})
			}
			c, cancel := context.WithTimeout(e.rootCtx, 15*time.Second)
			_ = e.applyBatchActionsIMAP(c, acc, ops)
			cancel()
		}
	}()
}

// ListWaitingReplyMessages returns recent outgoing messages (2–30 days old) with no reply yet.
func (e *Engine) ListWaitingReplyMessages(ctx context.Context, accountID string) ([]backend.MessageHeader, error) {
	own := e.ownEmailAddresses(accountID)
	list, err := e.store.ListWaitingReplyMessages(ctx, accountID, own, 48*time.Hour, 30*24*time.Hour)
	if err != nil {
		return nil, err
	}
	out := make([]backend.MessageHeader, 0, len(list))
	for _, m := range list {
		out = append(out, storedToHeader(m, false))
	}
	return out, nil
}

// ListSubscriptions aggregates recurring non-archived/non-trash newsletters with List-Unsubscribe metadata.
func (e *Engine) ListSubscriptions(ctx context.Context, accountID string) ([]SubscriptionSummary, error) {
	return e.store.ListSubscriptions(ctx, accountID)
}
