package mailengine

import (
	"context"
	"fmt"
	"strings"

	"github.com/diver80/mailcove/internal/config"
)

func (e *Engine) resolveTargetFolderPath(ctx context.Context, accountID, target string) string {
	t := strings.TrimSpace(strings.TrimPrefix(target, "/"))
	low := strings.ToLower(t)
	if low == "trash" || low == "papierkorb" {
		if f, ok := e.store.FindFolderByType(ctx, accountID, "trash"); ok {
			return f.Path
		}
		return "Trash"
	}
	if low == "archive" || low == "archiv" {
		if f, ok := e.store.FindFolderByType(ctx, accountID, "archive"); ok {
			return f.Path
		}
		return "Archive"
	}
	if low == "junk" || low == "spam" {
		if f, ok := e.store.FindFolderByType(ctx, accountID, "junk"); ok {
			return f.Path
		}
		return "Junk"
	}
	if f, ok := e.store.FindFolderByIDOrPath(ctx, accountID, t); ok {
		return f.Path
	}
	return t
}

// folderOpAccount resolves the account of a folder operation (create/rename/delete/empty) and
// applies the read-only gate. Unlike sending, folder operations never fall back to another account:
// a stale or unknown ID (e.g. the account was removed while a confirm dialog was open) must not
// hit whichever account happens to be listed first.
func (e *Engine) folderOpAccount(accountID string) (config.DirectAccount, error) {
	if err := e.requireWritable(); err != nil {
		return config.DirectAccount{}, err
	}
	acc, ok := e.findAccount(strings.TrimSpace(accountID))
	if !ok || accountID == "" {
		return config.DirectAccount{}, fmt.Errorf("not_found: Konto %q", accountID)
	}
	return acc, nil
}

// CreateFolder creates a new IMAP folder on the server and refreshes the account's folder list.
func (e *Engine) CreateFolder(ctx context.Context, accountID, name string) error {
	name = strings.TrimSpace(strings.Trim(name, "/"))
	if name == "" {
		return fmt.Errorf("Ordnername erforderlich")
	}
	acc, err := e.folderOpAccount(accountID)
	if err != nil {
		return err
	}
	if err := e.createFolderIMAP(ctx, acc, name); err != nil {
		return err
	}
	_, err = e.SyncAccount(ctx, acc.ID, false)
	return err
}

func isProtectedSpecialFolder(f StoredFolder) bool {
	switch strings.ToLower(strings.TrimSpace(f.Type)) {
	case "inbox", "sent", "drafts", "trash", "junk", "archive":
		return true
	}
	for _, su := range f.SpecialUse {
		switch strings.ToLower(strings.TrimSpace(su)) {
		case "inbox", "sent", "drafts", "trash", "junk", "archive", "all":
			return true
		}
	}
	return strings.EqualFold(strings.TrimSpace(f.Path), "INBOX")
}

// RenameFolder renames an IMAP folder (blocking system Special-Use folders) and syncs the folder tree.
func (e *Engine) RenameFolder(ctx context.Context, accountID, folderID, newName string) error {
	newName = strings.TrimSpace(strings.Trim(newName, "/."))
	if newName == "" {
		return fmt.Errorf("Neuer Ordnername erforderlich")
	}
	acc, err := e.folderOpAccount(accountID)
	if err != nil {
		return err
	}
	f, ok := e.store.FindFolderByIDOrPath(ctx, acc.ID, folderID)
	if !ok {
		return fmt.Errorf("not_found: Ordner %q nicht gefunden", folderID)
	}
	if isProtectedSpecialFolder(f) {
		return fmt.Errorf("Systemordner %q kann nicht umbenannt werden", f.Name)
	}
	delim := f.Delimiter
	if delim == "" {
		delim = "/"
	}
	// Preserve parent prefix when caller provides only the leaf name without delimiter.
	targetPath := newName
	if !strings.Contains(newName, delim) && !strings.Contains(newName, "/") {
		if idx := strings.LastIndex(f.Path, delim); idx >= 0 {
			targetPath = f.Path[:idx+len(delim)] + newName
		}
	} else if delim != "/" {
		targetPath = strings.ReplaceAll(newName, "/", delim)
	}
	if err := e.settleActions(ctx, acc.ID); err != nil {
		return err
	}
	if err := e.renameFolderIMAP(ctx, acc, f.Path, targetPath); err != nil {
		return err
	}
	_, err = e.SyncAccount(ctx, acc.ID, false)
	return err
}

// DeleteFolder deletes a user IMAP folder (blocking system Special-Use folders) and updates the local cache.
func (e *Engine) DeleteFolder(ctx context.Context, accountID, folderID string) error {
	acc, err := e.folderOpAccount(accountID)
	if err != nil {
		return err
	}
	f, ok := e.store.FindFolderByIDOrPath(ctx, acc.ID, folderID)
	if !ok {
		return fmt.Errorf("not_found: Ordner %q nicht gefunden", folderID)
	}
	if isProtectedSpecialFolder(f) {
		return fmt.Errorf("Systemordner %q kann nicht gelöscht werden", f.Name)
	}
	if err := e.settleActions(ctx, acc.ID); err != nil {
		return err
	}
	if err := e.deleteFolderIMAP(ctx, acc, f.Path); err != nil {
		return err
	}
	_ = e.store.ClearFolderMessages(ctx, f.ID)
	_, err = e.SyncAccount(ctx, acc.ID, false)
	return err
}

// FolderMessageCount returns how many messages of a folder are in the local cache (a lower bound
// of the server's count when the account syncs only the newest mails).
func (e *Engine) FolderMessageCount(ctx context.Context, accountID, folderID string) (int, error) {
	f, ok := e.store.FindFolderByIDOrPath(ctx, accountID, folderID)
	if !ok {
		return 0, fmt.Errorf("not_found: Ordner %q nicht gefunden", folderID)
	}
	return e.store.CountFolderMessages(ctx, f.ID), nil
}

// EmptyTrash permanently deletes all messages in the account's Trash folder on IMAP and locally.
func (e *Engine) EmptyTrash(ctx context.Context, accountID string) (int, error) {
	acc, err := e.folderOpAccount(accountID)
	if err != nil {
		return 0, err
	}
	if err := e.settleActions(ctx, acc.ID); err != nil {
		return 0, err
	}
	lk := e.accountSyncLock(acc.ID)
	lk.Lock()
	defer lk.Unlock()

	trash, ok := e.store.FindFolderByType(ctx, acc.ID, "trash")
	if !ok {
		return 0, fmt.Errorf("Kein Papierkorb-Ordner für %s gefunden", acc.Name)
	}
	n, err := e.emptyFolderIMAP(ctx, acc, trash.Path)
	if err != nil {
		return 0, err
	}
	_ = e.store.ClearFolderMessages(ctx, trash.ID)
	e.emitMailSync(acc.ID)
	return n, nil
}

// EmptySpam permanently deletes all messages in the account's Spam/Junk folder on IMAP and locally.
func (e *Engine) EmptySpam(ctx context.Context, accountID string) (int, error) {
	acc, err := e.folderOpAccount(accountID)
	if err != nil {
		return 0, err
	}
	if err := e.settleActions(ctx, acc.ID); err != nil {
		return 0, err
	}
	lk := e.accountSyncLock(acc.ID)
	lk.Lock()
	defer lk.Unlock()

	spam, ok := e.store.FindFolderByType(ctx, acc.ID, "junk")
	if !ok {
		return 0, fmt.Errorf("Kein Spam-Ordner für %s gefunden", acc.Name)
	}
	n, err := e.emptyFolderIMAP(ctx, acc, spam.Path)
	if err != nil {
		return 0, err
	}
	_ = e.store.ClearFolderMessages(ctx, spam.ID)
	e.emitMailSync(acc.ID)
	return n, nil
}

// MarkSpam moves a message into the account's Junk/Spam folder on IMAP and removes it from the current folder.
func (e *Engine) MarkSpam(ctx context.Context, msgID string) error {
	if err := e.requireWritable(); err != nil {
		return err
	}
	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return fmt.Errorf("not_found: Nachricht %q", msgID)
	}
	acc, ok := e.findAccount(m.AccountID)
	if !ok {
		return fmt.Errorf("not_found: Konto %q", m.AccountID)
	}
	target := e.resolveTargetFolderPath(ctx, acc.ID, "junk")
	if strings.EqualFold(target, m.FolderPath) {
		return nil
	}
	readTrue := true
	if e.canQueue() && m.UID > 0 {
		if err := e.store.queueActions(ctx, []localAction{{m: m, read: &readTrue, target: target}}); err != nil {
			return err
		}
		defer e.kickActions()
	} else {
		if err := e.applyMessageActionIMAP(ctx, acc, m, &readTrue, nil, target, false); err != nil {
			return err
		}
		_ = e.store.DeleteMessage(ctx, m.ID)
	}
	a := activityFor(ActivitySpam, m)
	a.Target = target
	e.logActivity(ctx, a)
	e.emitMailSync(acc.ID)
	return nil
}
