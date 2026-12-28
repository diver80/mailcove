package nativeui

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

// DownloadAndOpenAttachment extracts an attachment into ~/Downloads and opens allowlisted safe
// file types with the OS default handler. All other types are saved to ~/Downloads and revealed in
// the file manager without auto-launching them.
// On phones the engine's copy lies in the app's private cache: safe types open from there, non-allowlisted
// ones (and those no app opens) go where the user picks in the system's save dialog.
func (a *App) DownloadAndOpenAttachment(ctx context.Context, msgID, partName, filename string) {
	dc := a.opts.Direct
	if dc == nil || msgID == "" {
		return
	}
	a.toast(a.trf("Lade Anhang „%s“…", "Downloading attachment “%s”…", filename), "info")
	saveCopy := a.onSaveCopy
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		savedPath, err := dc.SaveAttachmentToDownloads(c, msgID, partName, filename)
		risky := false
		var openErr error
		var revealErr error
		if err == nil {
			// Decide risk strictly on the final sanitized filename written to disk.
			risky = isRiskyAttachmentExt(savedPath)
			if !risky {
				openErr = openLocalFileFn(savedPath)
			} else if saveCopy == nil && !isMobileOS() {
				revealErr = revealLocalFileFn(savedPath)
			}
		}
		if err == nil && saveCopy != nil && (risky || openErr != nil) {
			dest, serr := saveCopy(savedPath, savedName(filename, savedPath))
			a.emitUpdate(func() { a.toastSavedCopy(filepath.Base(savedPath), dest, serr, risky) })
			return
		}
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("Anhang-Fehler: ", "Attachment error: ")+a.errText(err), "error")
				return
			}
			if risky {
				if revealErr == nil {
					a.toast(a.trf("In Downloads gespeichert & angezeigt (nicht automatisch geöffnet): %s", "Saved & revealed in Downloads (not auto-opened for safety): %s", filepath.Base(savedPath)), "warning")
				} else {
					a.toast(a.trf("Nur in Downloads gespeichert (nicht automatisch geöffnet): %s", "Saved to Downloads only (not auto-opened for safety): %s", filepath.Base(savedPath)), "warning")
				}
				return
			}
			if openErr != nil {
				a.toast(a.trf("In Downloads gespeichert (Öffnen fehlgeschlagen): %s", "Saved to Downloads (could not open): %s", filepath.Base(savedPath)), "warning")
				return
			}
			if saveCopy != nil {
				a.toast(a.trf("Geöffnet: %s", "Opened: %s", filepath.Base(savedPath)), "success")
				return
			}
			a.toast(a.trf("Gespeichert & geöffnet: %s", "Saved & opened: %s", filepath.Base(savedPath)), "success")
		})
	}()
}

// SaveAttachmentCopy lets the user pick where an attachment goes (phones; UI thread). Desktops
// save into ~/Downloads and open safe types (or reveal others), as DownloadAndOpenAttachment does.
func (a *App) SaveAttachmentCopy(ctx context.Context, msgID, partName, filename string) {
	dc := a.opts.Direct
	saveCopy := a.onSaveCopy
	if saveCopy == nil {
		a.DownloadAndOpenAttachment(ctx, msgID, partName, filename)
		return
	}
	if dc == nil || msgID == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		savedPath, err := dc.SaveAttachmentToDownloads(c, msgID, partName, filename)
		if err != nil {
			a.emitUpdate(func() { a.toast(a.tr("Anhang-Fehler: ", "Attachment error: ")+a.errText(err), "error") })
			return
		}
		dest, serr := saveCopy(savedPath, savedName(filename, savedPath))
		a.emitUpdate(func() { a.toastSavedCopy(filepath.Base(savedPath), dest, serr, isRiskyAttachmentExt(savedPath)) })
	}()
}

// savedName is the sanitized file name the save dialog suggests.
func savedName(filename, savedPath string) string {
	if n := filepath.Base(strings.TrimSpace(savedPath)); n != "" && n != "." && n != string(filepath.Separator) {
		return n
	}
	if n := filepath.Base(strings.TrimSpace(filename)); n != "" && n != "." && n != string(filepath.Separator) {
		return n
	}
	return "attachment.bin"
}

// toastSavedCopy reports the result of the system's save dialog (UI thread).
func (a *App) toastSavedCopy(name, dest string, err error, risky bool) {
	switch {
	case err != nil:
		a.toast(a.tr("Speichern fehlgeschlagen: ", "Saving failed: ")+err.Error(), "error")
	case dest == "":
		a.toast(a.trf("Nicht gespeichert: %s", "Not saved: %s", name), "info")
	case risky:
		a.toast(a.trf("Gespeichert (aus Sicherheitsgründen nicht geöffnet): %s", "Saved (not opened for safety): %s", name), "warning")
	default:
		a.toast(a.trf("Gespeichert: %s", "Saved: %s", name), "success")
	}
}

// SaveSelectedMessageEML exports the currently selected message as an .eml file to ~/Downloads
// (phones: where the user picks in the system's save dialog).
func (a *App) SaveSelectedMessageEML(ctx context.Context) {
	dc := a.opts.Direct
	msg := a.selectedMsg
	if dc == nil || msg == nil || msg.ID == "" {
		return
	}
	msgID := msg.ID
	saveCopy := a.onSaveCopy
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		savedPath, err := dc.SaveMessageEMLToDownloads(c, msgID)
		if err == nil && saveCopy != nil {
			dest, serr := saveCopy(savedPath, filepath.Base(savedPath))
			a.emitUpdate(func() { a.toastSavedCopy(filepath.Base(savedPath), dest, serr, false) })
			return
		}
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("EML-Export fehlgeschlagen: ", "EML export failed: ")+a.errText(err), "error")
				return
			}
			a.toast(a.trf("Als .eml gespeichert: %s", "Saved as .eml: %s", filepath.Base(savedPath)), "success")
		})
	}()
}

// safeAutoOpenAttachmentExts is the strict allowlist of passive document, image, text, and
// media extensions that may be auto-opened with the OS default handler upon download.
// Every other file type (executables, scripts, installers, disk images, archives, shortcuts,
// macro-enabled office files, active HTML/SVG, etc.) is saved and revealed in the file manager only.
var safeAutoOpenAttachmentExts = map[string]bool{
	// Documents & plain text
	".pdf": true,
	".txt": true, ".csv": true, ".md": true, ".rtf": true,
	// Calendar, contacts, email
	".ics": true, ".vcf": true, ".eml": true,
	// Macro-free office formats
	".docx": true, ".xlsx": true, ".pptx": true,
	".odt": true, ".ods": true, ".odp": true,
	// Common raster images (SVG intentionally excluded)
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true,
	".webp": true, ".bmp": true, ".tif": true, ".tiff": true,
	".heic": true, ".avif": true,
	// Common audio & video
	".mp3": true, ".m4a": true, ".wav": true, ".ogg": true,
	".mp4": true, ".mov": true, ".webm": true,
}

// isRiskyAttachmentExt returns true for any attachment not on the strict safe-to-auto-open allowlist.
func isRiskyAttachmentExt(path string) bool {
	if path == "" {
		return true
	}
	// Reject trailing dots or spaces (Windows silently strips them on open/execute).
	if strings.HasSuffix(path, ".") || strings.HasSuffix(path, " ") {
		return true
	}
	base := filepath.Base(strings.ReplaceAll(path, "\\", "/"))
	if base == "" || base == "." || base == ".." || strings.HasSuffix(base, ".") || strings.HasSuffix(base, " ") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(base))
	return !safeAutoOpenAttachmentExts[ext]
}

// ImportMailICS imports an .ics calendar invitation embedded in a message into calendarID
// (defaults to LocalCalendarID if empty).
func (a *App) ImportMailICS(ctx context.Context, msgID, calendarID string) {
	dc := a.opts.Direct
	if dc == nil || msgID == "" {
		return
	}
	if strings.TrimSpace(calendarID) == "" {
		calendarID = mailengine.LocalCalendarID
	}
	calName := ""
	for _, cal := range a.calendars {
		if cal.ID == calendarID {
			calName = cal.Name
			break
		}
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		n, err := dc.ImportMessageICS(c, msgID, calendarID)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("Einladung-Fehler: ", "Invite error: ")+err.Error(), "error")
				return
			}
			if calName != "" {
				a.toast(a.trf("%d Termin(e) in %s übernommen", "Added %d event(s) to %s", n, calName), "success")
			} else {
				a.toast(a.trf("%d Termin(e) in den Kalender übernommen", "Added %d event(s) to calendar", n), "success")
			}
			if a.selectedMsg != nil && a.selectedMsg.ID == msgID {
				a.reloadMessage(context.Background(), msgID)
			}
			a.RefreshAll(context.Background())
		})
	}()
}

// MarkMailSpam moves a message to the account's Spam/Junk folder and selects the next message.
func (a *App) MarkMailSpam(ctx context.Context, msgID string) {
	if msgID == "" {
		return
	}
	a.MarkMailsSpam(ctx, []string{msgID})
}

// spamUndoItem snapshots where a mail is before it goes to its account's junk folder, for Undo
// (AccountID "" when the mail is unknown).
func (a *App) spamUndoItem(msgID string) backend.UndoMoveItem {
	var it backend.UndoMoveItem
	for _, m := range a.messages {
		if m.ID == msgID {
			it = backend.UndoMoveItem{AccountID: m.AccountID, MessageID: m.MessageID, FromFolderPath: m.Folder, RestoreUnread: m.Unread}
			break
		}
	}
	if it.AccountID == "" && a.selectedMsg != nil && a.selectedMsg.ID == msgID {
		it = backend.UndoMoveItem{
			AccountID:      a.selectedMsg.AccountID,
			MessageID:      a.selectedMsg.MessageID,
			FromFolderPath: a.selectedMsg.Folder,
			RestoreUnread:  a.selectedMsg.Unread,
		}
	}
	if it.AccountID != "" {
		for _, f := range a.folders {
			if f.AccountID == it.AccountID && strings.EqualFold(f.Type, "junk") {
				it.ToFolderPath = f.Path
				break
			}
		}
		if it.ToFolderPath == "" {
			it.ToFolderPath = "Junk"
		}
	}
	return it
}

// MarkMailsSpam moves mails to their accounts' Spam/Junk folders – one mail per engine call, as
// the single "Spam" does – with one Undo for all of them. An open mail among them makes way for
// its neighbour.
func (a *App) MarkMailsSpam(ctx context.Context, ids []string) {
	dc := a.opts.Direct
	if dc == nil || len(ids) == 0 {
		return
	}
	if a.readOnly {
		a.toast(a.tr("Read-Only-Modus aktiv — Änderung blockiert", "Read-only mode active — change blocked"), "error")
		return
	}
	undoMeta := make(map[string]backend.UndoMoveItem, len(ids))
	for _, id := range ids {
		undoMeta[id] = a.spamUndoItem(id)
	}
	nextID := ""
	if slices.Contains(ids, a.selectedID) {
		nextID = a.neighborOutside(a.selectedID, ids)
	}
	go func() {
		var okIDs []string
		var firstErr error
		for _, id := range ids {
			c, cancel := context.WithTimeout(ctx, 20*time.Second)
			err := dc.MarkSpam(c, id)
			cancel()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			okIDs = append(okIDs, id)
		}
		a.emitUpdate(func() {
			if len(okIDs) == 0 {
				a.toast(a.tr("Spam-Fehler: ", "Spam error: ")+a.errText(firstErr), "error")
				return
			}
			var undoItems []backend.UndoMoveItem
			for _, id := range okIDs {
				delete(a.checkedIDs, id)
				if u := undoMeta[id]; u.AccountID != "" && u.MessageID != "" && u.FromFolderPath != "" && u.ToFolderPath != "" {
					undoItems = append(undoItems, u)
				}
			}
			if slices.Contains(okIDs, a.selectedID) {
				a.selectedID = ""
				a.selectedMsg = nil
				a.afterOpenMailRemoved(context.Background(), nextID)
			}
			label := a.tr("Als Spam markiert", "Marked as Spam")
			if len(ids) > 1 {
				label = fmt.Sprintf("%s (%d)", label, len(okIDs))
			}
			if len(undoItems) > 0 {
				a.undo = &undoAction{Kind: "move", Label: label, CreatedAt: clockNow(), MoveItems: undoItems}
			}
			if firstErr != nil {
				a.toast(a.trf("%d von %d als Spam markiert, Fehler: %s", "%d of %d marked as spam, error: %s", len(okIDs), len(ids), a.errText(firstErr)), "warning")
			} else {
				a.toast(label, "success")
			}
			a.startMessageLoad(context.Background())
			a.refreshFoldersBackground(context.Background())
		})
	}()
}

// MarkMailNotSpam moves a message from Junk/Spam back to the account's INBOX.
func (a *App) MarkMailNotSpam(ctx context.Context, msgID string) {
	if msgID == "" {
		return
	}
	nextID := a.neighborAfterRemoval(msgID)
	a.performMessageAction(ctx, msgID, backend.MessageActionsRequest{MoveToPath: "INBOX"}, a.tr("Kein Spam — in Posteingang verschoben", "Not Spam — moved to Inbox"), nextID)
}

// CreateIMAPFolder creates a new IMAP folder for accountID.
func (a *App) CreateIMAPFolder(ctx context.Context, accountID, name string) {
	dc := a.opts.Direct
	name = strings.TrimSpace(name)
	if dc == nil || name == "" || a.direct.newFolderBusy {
		return
	}
	a.direct.newFolderBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		err := dc.CreateFolder(c, accountID, name)
		a.emitUpdate(func() {
			a.direct.newFolderBusy = false
			if err != nil {
				a.toast(a.tr("Ordner-Fehler: ", "Folder error: ")+a.errText(err), "error")
				return
			}
			a.direct.newFolderAccountID = ""
			a.direct.newFolderName = ""
			a.toast(a.trf("Ordner „%s“ erstellt", "Created folder “%s”", name), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

// RenameIMAPFolder renames an IMAP folder and refreshes the folder list.
func (a *App) RenameIMAPFolder(ctx context.Context, accountID, folderID, newName string) {
	dc := a.opts.Direct
	newName = strings.TrimSpace(newName)
	if dc == nil || folderID == "" || newName == "" || a.direct.newFolderBusy {
		return
	}
	a.direct.newFolderBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		err := dc.RenameFolder(c, accountID, folderID, newName)
		a.emitUpdate(func() {
			a.direct.newFolderBusy = false
			if err != nil {
				a.toast(a.tr("Ordner umbenennen fehlgeschlagen: ", "Rename folder failed: ")+a.errText(err), "error")
				return
			}
			a.direct.renameFolderID = ""
			a.direct.renameFolderAccID = ""
			a.direct.renameFolderName = ""
			a.toast(a.trf("Ordner umbenannt in „%s“", "Folder renamed to “%s”", newName), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

// DeleteIMAPFolder deletes a user IMAP folder and refreshes the folder list.
func (a *App) DeleteIMAPFolder(ctx context.Context, accountID, folderID string) {
	dc := a.opts.Direct
	if dc == nil || folderID == "" || a.direct.newFolderBusy {
		return
	}
	a.direct.newFolderBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		err := dc.DeleteFolder(c, accountID, folderID)
		a.emitUpdate(func() {
			a.direct.newFolderBusy = false
			if err != nil {
				a.toast(a.tr("Ordner löschen fehlgeschlagen: ", "Delete folder failed: ")+a.errText(err), "error")
				return
			}
			if a.navID == "folder:"+folderID {
				a.setNav("recent")
			}
			a.toast(a.tr("Ordner gelöscht", "Folder deleted"), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

// EmptyAccountTrash permanently empties the Trash folder of accountID.
func (a *App) EmptyAccountTrash(ctx context.Context, accountID string) {
	dc := a.opts.Direct
	if dc == nil || accountID == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		n, err := dc.EmptyTrash(c, accountID)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("Papierkorb-Fehler: ", "Empty trash error: ")+a.errText(err), "error")
				return
			}
			a.selectedID = ""
			a.selectedMsg = nil
			a.syncPreviewForMessage(nil)
			a.ClearMailSelection()
			a.toast(a.trf("Papierkorb geleert (%d Mails entfernt)", "Trash emptied (%d emails deleted)", n), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

// EmptyAccountSpam permanently empties the Spam/Junk folder of accountID.
func (a *App) EmptyAccountSpam(ctx context.Context, accountID string) {
	dc := a.opts.Direct
	if dc == nil || accountID == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		n, err := dc.EmptySpam(c, accountID)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("Spam-Fehler: ", "Empty spam error: ")+a.errText(err), "error")
				return
			}
			a.selectedID = ""
			a.selectedMsg = nil
			a.syncPreviewForMessage(nil)
			a.ClearMailSelection()
			a.toast(a.trf("Spam geleert (%d Mails entfernt)", "Spam emptied (%d emails deleted)", n), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

// openLocalFileFn and revealLocalFileFn are replaceable in tests to assert OS file actions
// without spawning Finder/Explorer/xdg-open.
var (
	openLocalFileFn   = openLocalFile
	revealLocalFileFn = revealLocalFile
)

func openLocalFile(path string) error {
	if isMobileOS() {
		return mygo.Shell.OpenPath(path)
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", path)
	case "windows":
		cmd = exec.Command("rundll32", "shell32.dll,ShellExec_RunDLL", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// revealLocalFile shows path in the system file manager without executing or opening it.
func revealLocalFile(path string) error {
	if isMobileOS() {
		return nil
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", "-R", path)
	case "windows":
		cmd = exec.Command("explorer.exe", "/select,"+path)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// RespondMailICS accepts, tentatively accepts, or declines an .ics invitation email,
// importing the event into calendarID on Accept/Tentative and sending an RFC 5546 iTIP REPLY via SMTP.
func (a *App) RespondMailICS(ctx context.Context, msgID, calendarID, status string) {
	dc := a.opts.Direct
	if dc == nil || msgID == "" {
		return
	}
	if strings.TrimSpace(calendarID) == "" {
		calendarID = mailengine.LocalCalendarID
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		res, err := dc.RespondMessageICS(c, msgID, calendarID, status)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("Einladung-Fehler: ", "Invite error: ")+err.Error(), "error")
				return
			}
			var verb string
			switch res.Status {
			case "accepted":
				verb = a.tr("Zugesagt", "Accepted")
			case "tentative":
				verb = a.tr("Vorläufig zugesagt", "Marked tentative")
			default:
				verb = a.tr("Abgesagt", "Declined")
			}
			var detail string
			if res.ReplySent && res.OrganizerEmail != "" {
				detail = a.trf(" · Antwort an %s gesendet", " · RSVP sent to %s", res.OrganizerEmail)
			} else if res.ReplyError != "" {
				detail = a.trf(" · Antwort nicht gesendet: %s", " · Reply not sent: %s", res.ReplyError)
			}
			if res.ImportedCount > 0 {
				if res.CalendarName != "" {
					detail = a.trf(" · in %s gespeichert", " · saved to %s", res.CalendarName) + detail
				} else {
					detail = a.tr(" · im Kalender gespeichert", " · saved to calendar") + detail
				}
			} else if res.AlreadyInCalendar != "" {
				detail = a.trf(" · bereits in %s", " · already in %s", res.AlreadyInCalendar) + detail
			}
			kind := "success"
			if res.CalendarError != "" {
				kind = "warning"
				detail += a.trf(" · Zielkalender nicht beschreibbar: %s", " · Target calendar not writable: %s", res.CalendarError)
			}
			if a.selectedMsg != nil && a.selectedMsg.ID == msgID {
				if a.selectedMsg.ICSInvite != nil {
					a.selectedMsg.ICSInvite.ResponseStatus = res.Status
					if res.CalendarName != "" {
						a.selectedMsg.ICSInvite.InCalendarName = res.CalendarName
					} else if res.AlreadyInCalendar != "" && a.selectedMsg.ICSInvite.InCalendarName == "" {
						a.selectedMsg.ICSInvite.InCalendarName = res.AlreadyInCalendar
					}
				}
				a.reloadMessage(context.Background(), msgID)
			}
			a.toast(verb+detail, kind)
			a.RefreshAll(context.Background())
		})
	}()
}

// --- Read-Only Thunderbird Profile Importer ---
