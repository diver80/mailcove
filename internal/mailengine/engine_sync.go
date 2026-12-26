package mailengine

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/diver80/mailcove/internal/safe"
)

// SyncAccount runs a serialized IMAP sync for one account and emits live SSE events.
func (e *Engine) SyncAccount(ctx context.Context, accountID string, inboxOnly bool) (SyncResult, error) {
	if _, ok := e.findAccount(accountID); !ok {
		return SyncResult{}, fmt.Errorf("not_found: account %q", accountID)
	}
	lk := e.accountSyncLock(accountID)
	lk.Lock()
	defer lk.Unlock()

	// Re-check account existence after acquiring lock in case DeleteAccount ran concurrently.
	acc, ok := e.findAccount(accountID)
	if !ok {
		return SyncResult{}, fmt.Errorf("not_found: account %q", accountID)
	}

	e.mu.RLock()
	prevState := e.accState[accountID]
	e.mu.RUnlock()
	e.setAccountState(accountID, "syncing", "")
	res, err := e.syncAccountIMAP(ctx, acc, inboxOnly)
	if err != nil {
		if len(res.NewMessages) > 0 {
			e.emitMailSync(accountID)
		}
		if ctx.Err() != nil {
			// The caller stopped waiting (its timeout, the system ending a background task): not
			// a fault of the account, whose worker syncs on.
			e.mu.Lock()
			e.accState[accountID] = prevState
			e.mu.Unlock()
			return res, err
		}
		if e.IsWorkersPaused() && IsTransientNetworkError(err) {
			// App just went offline or into Android background/Doze while this sync ran:
			// do not poison the UI with a scary "no such host" account error.
			e.mu.Lock()
			e.accState[accountID] = prevState
			e.mu.Unlock()
			return res, err
		}
		e.setAccountState(accountID, "error", err.Error())
		if e.events != nil && ctx.Err() == nil {
			e.events.Publish("mail.sync.error", map[string]any{"accountId": accountID, "error": err.Error()})
		}
		return res, err
	}
	e.setAccountState(accountID, "idle", "")
	// New INBOX messages are already filtered and published via "mail.new" per saved chunk in
	// syncSingleFolderIMAP so a mid-sync failure never skips notifications for saved chunks.
	e.emitMailSync(accountID)
	e.actionsAfterSync(ctx, accountID)
	return res, nil
}

func (e *Engine) publishNewMailEvent(accountID string, msgs []StoredMessage) {
	if e.events == nil || len(msgs) == 0 {
		return
	}
	muted := e.mutedMessages(e.rootContext(), msgs)
	payloadMsgs := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		payloadMsgs = append(payloadMsgs, map[string]any{
			"id":        m.ID,
			"accountId": m.AccountID,
			"folder":    m.FolderPath,
			"subject":   m.Subject,
			"from":      m.From,
			"date":      m.DateISO,
			"muted":     muted[m.ID],
		})
	}
	e.events.Publish("mail.new", map[string]any{
		"accountId": accountID,
		"count":     len(payloadMsgs),
		"messages":  payloadMsgs,
	})
}

// SyncNow syncs accountID (or every enabled account if empty) now. ctx bounds only how long the
// caller waits: the sync itself runs to its end in the background, as a first sync of a large
// mailbox takes minutes and an aborted one leaves its work to the next. When ctx ends first,
// SyncNow returns ctx's error.
func (e *Engine) SyncNow(ctx context.Context, accountID string) error {
	done := make(chan error, 1)
	e.spawn(func(root context.Context) { done <- e.syncNow(root, accountID) })
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-e.rootContext().Done():
		return context.Canceled
	}
}

func (e *Engine) syncNow(ctx context.Context, accountID string) error {
	if accountID != "" {
		_, err := e.SyncAccount(ctx, accountID, false)
		return err
	}
	cfg := e.loadConfig()
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	for _, a := range cfg.Direct.Accounts {
		if !a.Enabled {
			continue
		}
		accID := a.ID
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer safe.Recover("sync.account:" + accID)
			if _, err := e.SyncAccount(ctx, accID, false); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return firstErr
}

// SyncQuick performs a fast foreground refresh (INBOXes in parallel, or the currently viewed
// folder + INBOX) so pull-to-refresh and ↻ respond in ~1-2 seconds, then triggers a full
// multi-folder sync asynchronously in the background.
func (e *Engine) SyncQuick(ctx context.Context, accountID, folderPath string) error {
	done := make(chan error, 1)
	e.spawn(func(root context.Context) {
		var err error
		if accountID != "" && strings.TrimSpace(folderPath) != "" {
			if acc, ok := e.findAccount(accountID); ok {
				paths := []string{strings.TrimSpace(folderPath)}
				if inbox, ok := e.store.FindFolderByType(root, acc.ID, "inbox"); ok && !strings.EqualFold(inbox.Path, paths[0]) {
					paths = append(paths, inbox.Path)
				}
				err = e.syncSpecificFoldersIMAP(ctx, acc, paths)
				if err == nil && e.events != nil {
					e.events.Publish("mail.updated", map[string]any{"accountId": acc.ID})
				}
			} else {
				err = fmt.Errorf("not_found: account %q", accountID)
			}
		} else if accountID != "" {
			_, err = e.SyncAccount(ctx, accountID, true)
		} else {
			err = e.SyncInboxes(ctx)
		}
		done <- err
		// Follow up with full multi-folder sync in the background so secondary folders stay fresh
		// without blocking the pull-to-refresh spinner.
		if err == nil && root.Err() == nil && !e.IsWorkersPaused() {
			e.spawn(func(bg context.Context) {
				_ = e.syncNow(bg, accountID)
			})
		}
	})
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-e.rootContext().Done():
		return context.Canceled
	}
}
