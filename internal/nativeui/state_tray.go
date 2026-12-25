package nativeui

import (
	"fmt"
	"slices"

	"github.com/diver80/mailcove/internal/backend"
)

// actionWaitingCount combines AI Action/Waiting classifications with local Sent threads awaiting reply.
func (a *App) actionWaitingCount() int {
	n := a.barSummary.ActionCount + a.barSummary.WaitingCount
	for _, w := range a.waitingReplies {
		if rec, ok := a.triageState.Classifications[w.ID]; !ok || (rec.KanbanColumn != "action" && rec.KanbanColumn != "waiting") {
			n++
		}
	}
	return n
}

// focusCount returns the exact number of items in Focus (Unread & ★): unread mails from the
// last 14 days plus starred mails, excluding any read & unflagged mail temporarily kept open.
func (a *App) focusCount() int {
	if a.focusListed() {
		active := 0
		for _, m := range a.messages {
			if m.Unread || m.Flagged {
				active++
			}
		}
		if a.totalMessages > active {
			return a.totalMessages
		}
		return active
	}
	return a.focusTotal
}

// focusListed reports whether the list shows Focus, not a search started there.
func (a *App) focusListed() bool {
	return a.navID == "focus" && !a.listSearched
}

// unreadCount returns the unread count for Focus (last 14 days, excluding Trash/Junk and
// Quiet Inbox accounts), used for Dock/Tray unread indicators.
func (a *App) unreadCount() int {
	if a.focusListed() {
		n := 0
		for _, m := range a.messages {
			if m.Unread && !a.isQuietAccount(m.AccountID) {
				n++
			}
		}
		return n
	}
	return a.focusUnread
}

func (a *App) todayEvents() []backend.CalendarEvent {
	todayKey := clockNow().Format("2006-01-02")
	var out []backend.CalendarEvent
	for _, ev := range a.events {
		if a.isCalendarHidden(ev.CalendarID) {
			continue
		}
		if slices.Contains(eventDayKeys(ev), todayKey) {
			out = append(out, ev)
		}
	}
	return out
}

// TrayTitle returns the compact status string rendered beside the menu bar icon (UI thread).
func (a *App) TrayTitle() string {
	if !a.engineReady {
		return "○"
	}
	unread := a.unreadCount()
	action := a.barSummary.ActionCount
	if unread > 0 && action > 0 {
		return fmt.Sprintf("● %d · %d", unread, action)
	}
	if unread > 0 {
		return fmt.Sprintf("● %d", unread)
	}
	return "●"
}

// TrayTooltip returns a rich status summary tooltip for the menu bar icon (UI thread).
func (a *App) TrayTooltip() string {
	if !a.engineReady {
		return a.tr("MailCove — Mail-Dienst offline", "MailCove — Mail engine offline")
	}
	today := a.todayEvents()
	return a.trf(
		"MailCove Live · %d ungelesen · %d Action · %d Termine heute",
		"MailCove Live · %d unread · %d action · %d events today",
		a.unreadCount(), a.barSummary.ActionCount, len(today),
	)
}
