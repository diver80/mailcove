package nativeui

import (
	"context"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// StartEventLoop starts the bridge event stream (live refresh + notifications), the meeting
// reminder ticker and the live theme watcher. Safe from any goroutine.
func (a *App) StartEventLoop(ctx context.Context) {
	go a.runThemeWatcher(ctx, 4*time.Second)
	go func() {
		reminderTicker := time.NewTicker(60 * time.Second)
		defer reminderTicker.Stop()
		// The last minute fingerprint; only read and written on the UI thread (postUI hops).
		var minuteKey string
		for {
			select {
			case <-ctx.Done():
				a.msgReload.stop()
				a.calReload.stop()
				return
			case <-reminderTicker.C:
				a.tickMeetingReminders(ctx, &minuteKey)
				a.wakeExpiredSnoozedTicker(ctx)
				a.archiveCopiedCodesTicker(ctx)
			}
		}
	}()
	go a.runEventStream(ctx)
}

// eventReminders is the engine's record of the events reminded of, shared with the phone's
// background task (mailengine/background.go), so an event never reminds twice.
type eventReminders interface {
	RemindedEvents(ctx context.Context) (map[string]bool, error)
	MarkEventsReminded(ctx context.Context, evs []backend.CalendarEvent) error
}

// wakeExpiredSnoozedTicker only reads state on the UI thread (postUI, no rebuild); the result
// hop below rebuilds when mails actually came back.
func (a *App) wakeExpiredSnoozedTicker(ctx context.Context) {
	a.postUI(func() {
		if a.readOnly || !a.engineReady {
			return
		}
		bc, err := a.client()
		if err != nil {
			return
		}
		accID := a.selectedAccount
		go func() {
			c, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			woken, werr := bc.WakeExpiredSnoozed(c)
			if werr != nil || len(woken) == 0 {
				return
			}
			cnt, cerr := bc.CountSnoozed(c, accID)
			a.emitUpdate(func() {
				if cerr == nil && a.selectedAccount == accID {
					a.snoozedCount = cnt
				}
				a.toast(a.trf("%d zurückgestellte Mail(s) wieder im Fokus", "%d snoozed email(s) back in Focus", len(woken)), "info")
				a.startMessageLoad(context.Background())
			})
		}()
	})
}

// tickMeetingReminders reads what the engine reminded of already (off the UI thread), then
// checks the loaded events on the UI thread. lastKey is the previous minuteViewKey; it is only
// touched on the UI thread.
func (a *App) tickMeetingReminders(ctx context.Context, lastKey *string) {
	var done map[string]bool
	if er, ok := a.opts.Direct.(eventReminders); ok {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		done, _ = er.RemindedEvents(c)
		cancel()
	}
	a.postUI(func() {
		for k := range done {
			a.notifiedEvents[k] = true
		}
		a.releaseHeldMails()
		reminded := a.checkUpcomingMeetingReminders()
		// A full rebuild interrupts typing (compose, quick reply), so the minute tick only asks
		// for one when an alert was raised or a time-derived label on screen changed.
		key := a.minuteViewKey(clockNow())
		if reminded > 0 || key != *lastKey {
			*lastKey = key
			a.notifyUI()
		}
	})
}

// minuteViewKey fingerprints what the visible UI derives from the clock: the day (Today /
// Yesterday labels, mail times), the live-meeting pill and its countdown, and the minute itself
// on screens that show it (calendar now-line, settings' "checked N min ago").
func (a *App) minuteViewKey(now time.Time) string {
	key := now.Format("2006-01-02")
	if ev, status, _, _, running, ok := a.liveMeetingWithRunning(now); ok {
		key += "|live:" + ev.ID + "|" + ev.Start + "|" + status
		if running {
			key += "|running"
		}
	}
	if a.navID == "calendar" || a.settings.open {
		key += "|" + now.Format("15:04")
	}
	return key
}

// defaultEventReminder is the reminder a new event starts with: the settings' default, or none.
func (a *App) defaultEventReminder() int {
	if m := a.cfg.App.EffectiveEventReminderMinutes(); m > 0 {
		return m
	}
	return backend.ReminderNone
}

// eventReminderKey names one occurrence (as mailengine.EventReminderKey).
func eventReminderKey(ev backend.CalendarEvent) string {
	return ev.ID + "|" + ev.RecurrenceID + "|" + ev.Start
}

// checkUpcomingMeetingReminders raises alerts for meetings whose reminder (per event, else the
// settings' default, 15 minutes unless changed) is due (UI thread). It returns how many
// alerts it raised.
func (a *App) checkUpcomingMeetingReminders() int {
	if !a.notifyEnabled || len(a.events) == 0 {
		return 0
	}
	now := clockNow()
	var reminded []backend.CalendarEvent
	for _, ev := range a.events {
		if ev.AllDay || ev.ID == "" || a.isCalendarHidden(ev.CalendarID) {
			continue
		}
		lead, on := ev.ReminderLead(a.cfg.App.EffectiveEventReminderMinutes())
		if !on {
			continue
		}
		start, err := parseEventTime(ev.Start)
		if err != nil {
			continue
		}
		diff := start.Sub(now)
		key := eventReminderKey(ev)
		// A minute of slack: the ticker runs once a minute.
		if diff > 0 && diff <= lead+time.Minute && !a.notifiedEvents[key] {
			a.notifiedEvents[key] = true
			reminded = append(reminded, ev)
			a.pushAlert(AlertItem{
				ID:        alertCalPrefix + ev.ID,
				Kind:      "calendar",
				Title:     ev.Title,
				Subtitle:  a.eventReminderSubtitle(ev, start, now),
				Body:      ev.Calendar,
				CreatedAt: now,
			})
		}
	}
	if er, ok := a.opts.Direct.(eventReminders); ok && len(reminded) > 0 {
		go func() {
			c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = er.MarkEventsReminded(c, reminded)
		}()
	}
	return len(reminded)
}

// eventReminderSubtitle says when (and where) a reminded event starts: "In 10 Min (14:00) · Ort",
// "In 2 Std (…)" or the day for reminders a day ahead.
func (a *App) eventReminderSubtitle(ev backend.CalendarEvent, start, now time.Time) string {
	diff := start.Sub(now)
	var sub string
	switch {
	case diff >= 24*time.Hour:
		sub = a.trf("Am %s um %s", "On %s at %s", start.Local().Format("02.01."), start.Local().Format("15:04"))
	case diff >= 90*time.Minute:
		sub = a.trf("In %d Std (%s)", "In %d h (%s)", int(diff.Round(time.Hour).Hours()), start.Local().Format("15:04"))
	default:
		sub = a.trf("In %d Min (%s)", "In %d min (%s)", int(diff.Minutes())+1, start.Local().Format("15:04"))
	}
	if ev.Location != "" {
		sub += " · " + ev.Location
	}
	return sub
}

// pushAlert records an alert and forwards it to the native notification hook (UI thread).
func (a *App) pushAlert(item AlertItem) {
	a.recentAlerts = append([]AlertItem{item}, a.recentAlerts...)
	if len(a.recentAlerts) > 12 {
		a.recentAlerts = a.recentAlerts[:12]
	}
	if a.onNotify != nil {
		a.onNotify(item)
	}
}
