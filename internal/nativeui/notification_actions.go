package nativeui

import (
	"context"
	"strings"
	"sync"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/egoist/mygo"
)

const (
	notifyActionRead     = "read"
	notifyActionArchive  = "archive"
	notifyActionTrash    = "trash"
	notifyActionCopyCode = "copy-code"
)

// notificationActions returns the action buttons for a native notification with the given ID.
// Safe off the UI thread (used by both foreground and background notifications).
// At most 3 actions are returned (Android's limit).
func (a *App) notificationActions(id string) []mygo.NotificationAction {
	switch {
	case strings.HasPrefix(id, alertMailBatchPrefix):
		return nil
	case strings.HasPrefix(id, alertCodePrefix) && strings.TrimPrefix(id, alertCodePrefix) != "":
		return []mygo.NotificationAction{
			{ID: notifyActionCopyCode, Title: a.tr("Code kopieren", "Copy code")},
			{ID: notifyActionRead, Title: a.tr("Gelesen", "Mark as read")},
			{ID: notifyActionTrash, Title: a.tr("Löschen", "Delete"), Destructive: true},
		}
	case strings.HasPrefix(id, alertMailPrefix) && strings.TrimPrefix(id, alertMailPrefix) != "":
		return []mygo.NotificationAction{
			{ID: notifyActionRead, Title: a.tr("Gelesen", "Mark as read")},
			{ID: notifyActionArchive, Title: a.tr("Archivieren", "Archive")},
			{ID: notifyActionTrash, Title: a.tr("Löschen", "Delete"), Destructive: true},
		}
	default:
		return nil
	}
}

// HandleNotificationAction runs a tapped notification action button without opening the main
// window (UI thread).
func (a *App) HandleNotificationAction(id, action string) {
	a.handleNotificationAction(id, action, nil)
}

func (a *App) handleNotificationAction(id, action string, release func()) {
	var once sync.Once
	done := func() {
		if release != nil {
			once.Do(release)
		}
	}

	var msgID string
	switch {
	case strings.HasPrefix(id, alertMailBatchPrefix):
		done()
		return
	case strings.HasPrefix(id, alertCodePrefix):
		msgID = strings.TrimPrefix(id, alertCodePrefix)
	case strings.HasPrefix(id, alertMailPrefix):
		msgID = strings.TrimPrefix(id, alertMailPrefix)
	default:
		done()
		return
	}
	if msgID == "" {
		done()
		return
	}

	ctx := context.Background()
	switch action {
	case notifyActionCopyCode:
		a.dismissAlertByID(id)
		a.copySignInCodeOfDone(ctx, msgID, done)
	case notifyActionRead:
		if !a.readOnly {
			a.dismissAlertByID(id)
		}
		read := true
		a.performMessageActionDone(ctx, msgID, backend.MessageActionsRequest{Read: &read}, a.tr("Als gelesen markiert", "Marked as read"), "", done)
	case notifyActionArchive:
		if !a.readOnly {
			a.dismissAlertByID(id)
		}
		a.performMessageActionDone(ctx, msgID, backend.MessageActionsRequest{Archive: true}, a.tr("Archiviert", "Archived"), "", done)
	case notifyActionTrash:
		if !a.readOnly {
			a.dismissAlertByID(id)
		}
		a.performMessageActionDone(ctx, msgID, backend.MessageActionsRequest{Trash: true}, a.tr("In Papierkorb verschoben", "Moved to Trash"), "", done)
	default:
		done()
	}
}

// dismissAlertByID removes a handled notification from the recent alerts list (UI thread).
func (a *App) dismissAlertByID(id string) {
	if len(a.recentAlerts) == 0 || id == "" {
		return
	}
	out := a.recentAlerts[:0]
	for _, al := range a.recentAlerts {
		if al.ID != id {
			out = append(out, al)
		}
	}
	a.recentAlerts = out
}
