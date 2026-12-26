package nativeui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// eventSnapshot returns the editable state of the event dialog to detect unsaved edits.
func (a *App) eventSnapshot() string {
	return strings.Join([]string{
		a.eventCalendar,
		a.eventTitle,
		a.eventStart,
		a.eventEnd,
		strconv.FormatBool(a.eventAllDay),
		a.eventLocation,
		a.eventDesc,
		strconv.Itoa(a.eventRecurrence),
		a.eventRecCount,
		a.eventRecUntil,
		strconv.Itoa(a.eventReminder),
		a.eventAttendees,
		strconv.FormatBool(a.eventSendInvites),
		strconv.FormatBool(a.eventAddMeet),
	}, "\x01")
}

// eventIsDirty reports whether the open event window holds unsaved user edits.
func (a *App) eventIsDirty() bool {
	if !a.eventOpen {
		return false
	}
	if a.eventBaseline == "" {
		return false
	}
	return a.eventSnapshot() != a.eventBaseline
}

// discardEventDialog closes the open event dialog and runs any deferred opener waiting behind it.
func (a *App) discardEventDialog() {
	pending := a.eventPendingOpen
	a.eventPendingOpen = nil
	a.eventOpen = false
	a.eventCloseAsk = false
	a.eventBaseline = ""
	a.syncAuxWindows()
	if pending != nil {
		pending()
	}
}

// guardEventOpen prevents silently overwriting a dirty event dialog when opening a new or other
// event: it brings the open dialog to front with the Save/Discard/Keep choice and runs openFn
// only after Save or Discard. Untouched open dialogs are replaced directly.
func (a *App) guardEventOpen(openFn func()) bool {
	if a.eventIsDirty() {
		a.eventPendingOpen = openFn
		a.eventCloseAsk = true
		a.eventWindowSeq++
		a.syncAuxWindows()
		return false
	}
	a.eventPendingOpen = nil
	openFn()
	return true
}

func (a *App) CreateCalendarEvent(ctx context.Context, req backend.CreateCalendarEventRequest) {
	if a.eventBusy {
		return
	}
	bc, err := a.client()
	if err != nil || a.readOnly {
		a.toast(a.tr("Read-Only oder Offline: Termin nicht angelegt", "Read-only or offline: event not created"), "error")
		return
	}
	a.eventBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		ev, err := bc.CreateCalendarEvent(c, req)
		a.emitUpdate(func() {
			a.eventBusy = false
			if err != nil {
				a.toast(a.tr("Termin-Fehler: ", "Event error: ")+a.errText(err), "error")
				return
			}
			pending := a.eventPendingOpen
			a.eventPendingOpen = nil
			a.eventOpen = false
			a.eventCloseAsk = false
			a.eventBaseline = ""
			a.syncAuxWindows()
			if pending != nil {
				pending()
			}
			if ev.InviteError != "" {
				a.toast(a.trf("Termin „%s“ angelegt, Einladung nicht gesendet: %s", "Created event \"%s\", invitation not sent: %s", ev.Title, ev.InviteError), "error")
			} else if req.SendInvites && len(ev.Attendees) > 0 {
				a.toast(a.trf("Termin „%s“ angelegt, %d Teilnehmer eingeladen", "Created event \"%s\", invited %d attendees", ev.Title, len(ev.Attendees)), "success")
			} else {
				a.toast(a.trf("Termin „%s“ angelegt", "Created event \"%s\"", ev.Title), "success")
			}
			a.startRefresh(ctx)
		})
	}()
}

// UpdateCalendarEvent updates an existing calendar event via calendar.update.
func (a *App) UpdateCalendarEvent(ctx context.Context, calendarID, eventID string, patch map[string]any) {
	if a.eventBusy || strings.TrimSpace(eventID) == "" {
		return
	}
	bc, err := a.client()
	if err != nil || a.readOnly {
		a.toast(a.tr("Read-Only oder Offline: Termin nicht aktualisiert", "Read-only or offline: event not updated"), "error")
		return
	}
	a.eventBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		ev, err := bc.UpdateCalendarEvent(c, calendarID, eventID, patch)
		a.emitUpdate(func() {
			a.eventBusy = false
			if err != nil {
				a.toast(a.tr("Termin-Fehler: ", "Event error: ")+a.errText(err), "error")
				return
			}
			pending := a.eventPendingOpen
			a.eventPendingOpen = nil
			a.eventOpen = false
			a.eventCloseAsk = false
			a.eventBaseline = ""
			a.eventEditingID = ""
			a.syncAuxWindows()
			if pending != nil {
				pending()
			}
			if ev.InviteError != "" {
				a.toast(a.trf("Termin „%s“ aktualisiert, Teilnehmer nicht informiert: %s", "Updated event \"%s\", attendees not told: %s", ev.Title, ev.InviteError), "error")
			} else {
				a.toast(a.trf("Termin „%s“ aktualisiert", "Updated event \"%s\"", ev.Title), "success")
			}
			a.startRefresh(ctx)
		})
	}()
}

// RequestDeleteCalendarEvent opens the delete confirmation for ev (UI thread).
func (a *App) RequestDeleteCalendarEvent(ev backend.CalendarEvent) {
	if a.readOnly || ev.ReadOnly || a.calDelBusy {
		return
	}
	a.calDelEvent = ev
	a.calDelError = ""
	a.calDelNotify = ev.CanNotify || ev.CanDecline
	a.calDelOpen = true
	a.notifyUI()
}

// ConfirmDeleteCalendarEvent deletes the event pending confirmation (UI thread). scope is
// backend.ScopeOccurrence or ScopeSeries; for non-recurring events it is ignored.
func (a *App) ConfirmDeleteCalendarEvent(ctx context.Context, scope string) {
	if !a.calDelOpen || a.calDelBusy {
		return
	}
	ev := a.calDelEvent
	bc, err := a.client()
	if err != nil || a.readOnly {
		a.calDelError = a.tr("Read-Only oder Offline: Termin nicht gelöscht", "Read-only or offline: event not deleted")
		a.notifyUI()
		return
	}
	recurrenceID := ""
	if ev.IsRecurring || ev.RecurrenceID != "" {
		if scope == backend.ScopeOccurrence {
			recurrenceID = ev.RecurrenceID
		}
	} else {
		scope = ""
	}
	notify := a.calDelNotify && (ev.CanNotify || ev.CanDecline)
	a.calDelBusy = true
	a.calDelError = ""
	a.notifyUI()
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		inviteErr, err := bc.DeleteCalendarEvent(c, ev.CalendarID, ev.ID, recurrenceID, scope, notify)
		a.emitUpdate(func() {
			a.calDelBusy = false
			if err != nil {
				a.calDelError = a.tr("Löschen fehlgeschlagen: ", "Delete failed: ") + a.errText(err)
				return
			}
			a.calDelOpen = false
			switch {
			case inviteErr != "":
				a.toast(a.trf("Termin „%s“ gelöscht, Absage nicht gesendet: %s", "Deleted event \"%s\", cancellation not sent: %s", ev.Title, inviteErr), "error")
			case notify && ev.CanDecline:
				a.toast(a.trf("Termin „%s“ gelöscht, Absage an den Organisator gesendet", "Deleted event \"%s\", declined to the organizer", ev.Title), "success")
			case notify:
				a.toast(a.trf("Termin „%s“ gelöscht, Teilnehmer informiert", "Deleted event \"%s\", attendees told", ev.Title), "success")
			default:
				a.toast(a.trf("Termin „%s“ gelöscht", "Deleted event \"%s\"", ev.Title), "success")
			}
			a.startRefresh(ctx)
		})
	}()
}

func (a *App) OpenNewEventModal(prefill *ExtractedEvent) {
	var pCopy *ExtractedEvent
	if prefill != nil {
		cp := *prefill
		pCopy = &cp
	}
	a.guardEventOpen(func() {
		a.openNewEventModalImpl(pCopy)
	})
}

func (a *App) openNewEventModalImpl(prefill *ExtractedEvent) {
	now := clockNow().Add(time.Hour).Truncate(time.Hour)
	a.eventEditingID = ""
	a.eventEditCalID = ""
	a.eventEditingEv = backend.CalendarEvent{}
	a.eventTitle = ""
	a.eventStart = now.Format("2006-01-02T15:04")
	a.eventEnd = now.Add(time.Hour).Format("2006-01-02T15:04")
	a.eventAllDay = false
	a.eventLocation = ""
	a.eventDesc = ""
	a.eventRecurrence = 0
	a.eventRecCount = ""
	a.eventRecUntil = ""
	a.eventReminder = a.defaultEventReminder()
	a.resetEventAttendees(nil)
	if prefill != nil {
		a.eventTitle = prefill.Title
		if prefill.Start != "" {
			a.eventStart = strings.TrimSuffix(prefill.Start, "Z")
			if len(a.eventStart) > 16 {
				a.eventStart = a.eventStart[:16]
			}
		}
		if prefill.End != "" {
			a.eventEnd = strings.TrimSuffix(prefill.End, "Z")
			if len(a.eventEnd) > 16 {
				a.eventEnd = a.eventEnd[:16]
			}
		}
		a.eventAllDay = prefill.AllDay
		a.eventLocation = prefill.Location
		a.eventDesc = prefill.Description
	}
	if a.eventCalendar == "" && len(a.eventCalLabels) > 0 {
		a.eventCalendar = a.eventCalLabels[0]
	}
	a.eventCloseAsk = false
	a.eventOpen = true
	a.eventBaseline = a.eventSnapshot()
	a.eventWindowSeq++
	a.syncAuxWindows()
}

// OpenNewEventOnDate opens the new-event modal pre-filled for a specific calendar day (09:00–10:00).
func (a *App) OpenNewEventOnDate(day time.Time) {
	a.OpenNewEventOnDateHour(day, 9)
}

// OpenNewEventOnDateHour opens the new-event modal pre-filled for a specific calendar day and hour.
func (a *App) OpenNewEventOnDateHour(day time.Time, hour int) {
	if hour < 0 {
		hour = 0
	}
	if hour > 23 {
		hour = 23
	}
	a.guardEventOpen(func() {
		a.openNewEventModalImpl(nil)
		start := time.Date(day.Year(), day.Month(), day.Day(), hour, 0, 0, 0, day.Location())
		a.eventStart = start.Format("2006-01-02T15:04")
		a.eventEnd = start.Add(time.Hour).Format("2006-01-02T15:04")
		a.eventBaseline = a.eventSnapshot()
	})
}

// OpenEditEventModal opens the event modal to edit an existing writable calendar event.
func (a *App) OpenEditEventModal(ev backend.CalendarEvent) {
	if ev.ReadOnly {
		a.toast(a.tr("Dieser Kalender ist schreibgeschützt (Abo).", "This calendar is read-only (subscription)."), "info")
		return
	}
	a.guardEventOpen(func() {
		a.eventEditingID = ev.ID
		a.eventEditCalID = ev.CalendarID
		a.eventEditingEv = ev
		a.eventTitle = ev.Title
		a.eventStart = formatDateTimeInput(ev.Start)
		a.eventEnd = formatDateTimeInput(ev.End)
		a.eventAllDay = ev.AllDay
		a.eventLocation = ev.Location
		a.eventDesc = ev.Description
		a.eventRecurrence, a.eventRecCount, a.eventRecUntil = parseEventRRule(ev.RecurrenceRule)
		a.eventReminder = ev.ReminderMinutes
		if a.eventReminder == 0 {
			a.eventReminder = a.defaultEventReminder()
		}
		a.resetEventAttendees(ev.Attendees)
		// Match calendar label
		for lbl, id := range a.eventCalByLabel {
			if id == ev.CalendarID {
				a.eventCalendar = lbl
				break
			}
		}
		a.eventCloseAsk = false
		a.eventOpen = true
		a.eventBaseline = a.eventSnapshot()
		a.eventWindowSeq++
		a.syncAuxWindows()
	})
}

func formatDateTimeInput(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if t, err := parseEventTime(raw); err == nil {
		return t.Local().Format("2006-01-02T15:04")
	}
	raw = strings.TrimSuffix(raw, "Z")
	if len(raw) > 16 {
		return raw[:16]
	}
	return raw
}

// eventZone is where the user is; a variable, as tests cannot change time.Local while timers read it.
var eventZone = func() *time.Location { return time.Local }

func buildEventRRule(allDay bool, recIdx int, countStr, untilStr string) string {
	var freq string
	switch recIdx {
	case 1:
		freq = "DAILY"
	case 2:
		freq = "WEEKLY"
	case 3:
		freq = "MONTHLY"
	case 4:
		freq = "YEARLY"
	default:
		return ""
	}
	parts := []string{"FREQ=" + freq}
	if n, err := strconv.Atoi(strings.TrimSpace(countStr)); err == nil && n > 0 {
		parts = append(parts, fmt.Sprintf("COUNT=%d", n))
	} else if u := strings.TrimSpace(untilStr); u != "" {
		if day, err := time.ParseInLocation("2006-01-02", u, eventZone()); err == nil {
			until := day.Format("20060102")
			if !allDay { // the end of the day the user sees, not of the one in UTC
				until = time.Date(day.Year(), day.Month(), day.Day(), 23, 59, 59, 0, eventZone()).UTC().Format("20060102T150405Z")
			}
			parts = append(parts, "UNTIL="+until)
		}
	}
	return strings.Join(parts, ";")
}

// rruleUntilDay is the last day of a rule with this UNTIL, as the user sees it.
func rruleUntilDay(until string) (time.Time, bool) {
	// Up to 0.11 the event form wrote the end of the day in UTC and meant that date.
	if !strings.HasSuffix(until, "T235959Z") {
		if t, err := time.Parse("20060102T150405Z", until); err == nil {
			return t.In(eventZone()), true
		}
	}
	if len(until) < 8 {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("20060102", until[:8], eventZone())
	return t, err == nil
}

func parseEventRRule(rrule string) (recIdx int, countStr, untilStr string) {
	raw := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(rrule)), "RRULE:")
	if raw == "" {
		return 0, "", ""
	}
	for _, part := range strings.Split(raw, ";") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "FREQ":
			switch strings.TrimSpace(v) {
			case "DAILY":
				recIdx = 1
			case "WEEKLY":
				recIdx = 2
			case "MONTHLY":
				recIdx = 3
			case "YEARLY":
				recIdx = 4
			}
		case "COUNT":
			countStr = strings.TrimSpace(v)
		case "UNTIL":
			if day, ok := rruleUntilDay(strings.TrimSpace(v)); ok {
				untilStr = day.Format("2006-01-02")
			}
		}
	}
	return recIdx, countStr, untilStr
}

// SaveCalendarEvent creates a new event or updates an existing event from the modal fields.
func (a *App) SaveCalendarEvent(ctx context.Context) {
	if a.eventBusy {
		return
	}
	title := strings.TrimSpace(a.eventTitle)
	if title == "" {
		a.toast(a.tr("Bitte einen Titel eingeben.", "Please enter a title."), "error")
		return
	}
	if msg := a.eventTimeError(); msg != "" {
		a.toast(msg, "error")
		return
	}
	attendeesEditable := a.eventAttendeesEditable()
	attendees := parseAttendeeList(a.eventAttendees)
	if bad := invalidAttendees(a.eventAttendees); attendeesEditable && len(bad) > 0 {
		a.toast(a.tr("Keine gültige E-Mail-Adresse: ", "Not a valid email address: ")+strings.Join(bad, ", "), "error")
		return
	}
	start := normalizeDateTimeInput(a.eventStart)
	end := normalizeDateTimeInput(a.eventEnd)
	rrule := buildEventRRule(a.eventAllDay, a.eventRecurrence, a.eventRecCount, a.eventRecUntil)
	reminder := 0 // the default: calendars that cannot keep a reminder of their own
	if a.eventReminderSupported() {
		reminder = a.eventReminder
	}

	calType := a.eventCalendarType()
	if a.eventEditingID != "" {
		// The form knows only the simple rules: one that was not touched there stays as it is.
		ev := a.eventEditingEv
		if i, count, until := parseEventRRule(ev.RecurrenceRule); rrule == buildEventRRule(a.eventAllDay, i, count, until) {
			rrule = strings.TrimPrefix(strings.TrimSpace(ev.RecurrenceRule), "RRULE:")
		}
		calID := a.eventEditCalID
		if calID == "" {
			calID = a.eventCalByLabel[a.eventCalendar]
		}
		patch := map[string]any{
			"title":          title,
			"start":          start,
			"end":            end,
			"allDay":         a.eventAllDay,
			"location":       strings.TrimSpace(a.eventLocation),
			"description":    strings.TrimSpace(a.eventDesc),
			"rrule":          rrule,
			"recurrenceRule": rrule,
		}
		if ev.RecurrenceID != "" { // the times are those of this occurrence, not of the series
			patch["recurrenceId"] = ev.RecurrenceID
		}
		if reminder != 0 {
			patch["reminderMinutes"] = reminder
		}
		if attendeesEditable && (len(attendees) > 0 || len(a.eventEditingEv.Attendees) > 0) {
			patch["attendees"] = attendees
			patch["notify"] = a.eventSendInvites
			if a.eventInviteAccount != "" {
				patch["accountId"] = a.eventInviteAccount
			}
		}
		a.UpdateCalendarEvent(ctx, calID, a.eventEditingID, patch)
		return
	}

	a.CreateCalendarEvent(ctx, backend.CreateCalendarEventRequest{
		CalendarID:      a.eventCalByLabel[a.eventCalendar],
		Title:           title,
		Start:           start,
		End:             end,
		AllDay:          a.eventAllDay,
		Location:        strings.TrimSpace(a.eventLocation),
		Description:     strings.TrimSpace(a.eventDesc),
		RecurrenceRule:  rrule,
		ReminderMinutes: reminder,
		Attendees:       attendees,
		SendInvites:     a.eventSendInvites && len(attendees) > 0,
		AccountID:       a.eventInviteAccount,
		AddMeet:         a.eventAddMeet && (calType == "google" || calType == "microsoft"),
	})
}

// resetEventAttendees fills the event form's attendee part for an event with atts (none for a
// new event): invitations and updates are sent unless turned off.
func (a *App) resetEventAttendees(atts []backend.EventAttendee) {
	a.eventAttendees = formatAttendeeList(atts)
	if a.eventAttendees != "" {
		a.eventAttendees += ", "
	}
	a.resetSuggestField("event")
	a.eventSendInvites = true
	a.eventAddMeet = false
	a.eventInviteAccount = a.defaultComposeAccountID("")
	a.eventTeamsSelf = true
}
