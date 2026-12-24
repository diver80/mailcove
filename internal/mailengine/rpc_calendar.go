package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/uniqueid"
)

// --- Calendar RPCs ---

func (e *Engine) rpcCalendarList(ctx context.Context) (json.RawMessage, error) {
	stored, err := e.store.ListCalendars(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]backend.Calendar, 0, len(stored))
	for _, c := range stored {
		out = append(out, backend.Calendar{
			ID:       c.ID,
			Name:     c.Name,
			Type:     c.Source,
			ReadOnly: c.ReadOnly,
			Color:    c.Color,
		})
	}
	return marshalJSON(map[string]any{"supported": true, "calendars": out})
}

func (e *Engine) rpcCalendarEvents(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		Start       string   `json:"start"`
		End         string   `json:"end"`
		CalendarIDs []string `json:"calendarIds"`
		Limit       int      `json:"limit"`
	}
	_ = decodeParams(params, &p)
	var startT, endT time.Time
	if p.Start != "" {
		startT = parseFlexibleEventTime(p.Start, 0)
	}
	if p.End != "" {
		endT = parseFlexibleEventTime(p.End, 0)
	}
	rawEvents, err := e.store.ListEventsForWindow(ctx, p.CalendarIDs, startT, endT)
	if err != nil {
		return nil, err
	}
	expanded := ExpandEventsInWindow(rawEvents, startT, endT, p.Limit)
	if expanded == nil {
		expanded = []backend.CalendarEvent{}
	}
	e.markNotifiable(expanded)
	e.fillOwnResponseStatus(expanded)
	return marshalJSON(backend.CalendarEventsResponse{
		Supported: true,
		Events:    expanded,
	})
}

func (e *Engine) rpcCalendarCreate(ctx context.Context, params any) (json.RawMessage, error) {
	var req backend.CreateCalendarEventRequest
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Start) == "" {
		return nil, fmt.Errorf("invalid_argument: Titel und Startzeit sind erforderlich")
	}
	calID := req.CalendarID
	if calID == "" {
		calID = LocalCalendarID
	}
	cal, err := e.store.GetCalendar(ctx, calID)
	if err != nil {
		return nil, fmt.Errorf("not_found: calendar %q", calID)
	}
	if cal.ReadOnly {
		return nil, fmt.Errorf("read_only: Kalender %q ist schreibgeschützt", cal.Name)
	}

	var se StoredEvent
	inviteErr := ""
	if cal.Source == "google" {
		req.Attendees = cleanAttendees(req.Attendees, "")
		se, err = e.createGoogleEvent(ctx, cal, req)
		if err != nil {
			return nil, err
		}
	} else {
		st := parseFlexibleEventTime(req.Start, time.Now().Unix())
		en := parseFlexibleEventTime(req.End, st.Add(time.Hour).Unix())
		if !en.After(st) {
			if req.AllDay {
				en = st.AddDate(0, 0, 1)
			} else {
				en = st.Add(time.Hour)
			}
		}
		startISO, endISO := st.Format(time.RFC3339), en.Format(time.RFC3339)
		if req.AllDay {
			startISO, endISO = st.Format("2006-01-02"), en.Format("2006-01-02")
		}
		rruleStr := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(req.RecurrenceRule), "RRULE:"))
		uid := uniqueid.New("evt-") + "@mailcove.local"
		se = StoredEvent{
			ID:           cal.ID + "::" + uid,
			CalendarID:   cal.ID,
			CalendarName: cal.Name,
			ExternalID:   uid,
			UID:          uid,
			Title:        strings.TrimSpace(req.Title),
			StartISO:     startISO,
			EndISO:       endISO,
			StartUnix:    st.Unix(),
			EndUnix:      en.Unix(),
			AllDay:       req.AllDay,
			Location:     strings.TrimSpace(req.Location),
			Description:  strings.TrimSpace(req.Description),
			RRule:        rruleStr,
			IsRecurring:  rruleStr != "",
			Status:       "confirmed",
			ReminderMin:  cleanReminderMinutes(req.ReminderMinutes),
		}
		if len(req.Attendees) > 0 {
			// Without an account to send from, the attendees are only noted (no invitation).
			org, oerr := e.organizerFor(req.AccountID)
			if oerr != nil && req.SendInvites {
				return nil, oerr
			}
			se.Organizer = org
			se.Attendees = cleanAttendees(req.Attendees, parseAttendeeAddress(org).Email)
			for i := range se.Attendees {
				se.Attendees[i].Status = "needsAction"
			}
		}
		if cal.Source == "caldav" {
			se, err = e.pushCalDAVEvent(ctx, cal, se)
			if err != nil {
				return nil, err
			}
		} else if err := e.store.UpsertEvent(ctx, se); err != nil {
			return nil, err
		}
		if req.SendInvites {
			if err := e.mailEventToAttendees(ctx, se, "REQUEST", se.Attendees, false); err != nil {
				inviteErr = err.Error()
			}
		}
	}
	e.emitCalendarChanged()
	out := storedEventToBridge(se)
	evs := []backend.CalendarEvent{out}
	e.markNotifiable(evs)
	evs[0].InviteError = inviteErr
	return marshalJSON(map[string]any{"event": evs[0]})
}

// cleanReminderMinutes keeps a reminder to none, the default or up to a week before the start.
func cleanReminderMinutes(m int) int {
	switch {
	case m < 0:
		return ReminderNone
	case m > 7*24*60:
		return 7 * 24 * 60
	}
	return m
}

func (e *Engine) rpcCalendarUpdate(ctx context.Context, params any) (json.RawMessage, error) {
	var p map[string]any
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	calID, _ := p["calendarId"].(string)
	eventID, _ := p["eventId"].(string)
	if eventID == "" {
		eventID, _ = p["id"].(string)
	}
	cal, err := e.store.GetCalendar(ctx, calID)
	if err != nil {
		return nil, fmt.Errorf("not_found: calendar %q", calID)
	}
	if cal.ReadOnly {
		return nil, fmt.Errorf("read_only: calendar %q", cal.Name)
	}
	ev, err := e.store.GetEvent(ctx, calID, eventID)
	if err != nil {
		return nil, fmt.Errorf("not_found: event %q", eventID)
	}
	if v, ok := p["title"].(string); ok {
		ev.Title = strings.TrimSpace(v)
	}
	if v, ok := p["location"].(string); ok {
		ev.Location = strings.TrimSpace(v)
	}
	if v, ok := p["description"].(string); ok {
		ev.Description = strings.TrimSpace(v)
	}
	if v, ok := p["allDay"].(bool); ok {
		ev.AllDay = v
	}
	if v, ok := p["rrule"].(string); ok {
		rr := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "RRULE:"))
		ev.RRule = rr
		ev.IsRecurring = rr != ""
	} else if v, ok := p["recurrenceRule"].(string); ok {
		rr := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "RRULE:"))
		ev.RRule = rr
		ev.IsRecurring = rr != ""
	}
	if v, ok := p["reminderMinutes"].(float64); ok {
		ev.ReminderMin = cleanReminderMinutes(int(v))
	}
	notify, _ := p["notify"].(bool)
	accountID, _ := p["accountId"].(string)
	oldAttendees := ev.Attendees
	newAttendees, attendeesSet := attendeesFromParam(p["attendees"])
	canNotify := e.isOwnOrganizer(ev.Organizer, e.ownEmailSet())
	if v, ok := p["start"].(string); ok && v != "" {
		st := parseFlexibleEventTime(v, ev.StartUnix)
		ev.StartUnix = st.Unix()
		if ev.AllDay {
			ev.StartISO = st.Format("2006-01-02")
		} else {
			ev.StartISO = st.Format(time.RFC3339)
		}
	}
	if v, ok := p["end"].(string); ok && v != "" {
		en := parseFlexibleEventTime(v, ev.EndUnix)
		ev.EndUnix = en.Unix()
		if ev.AllDay {
			ev.EndISO = en.Format("2006-01-02")
		} else {
			ev.EndISO = en.Format(time.RFC3339)
		}
	}

	var removed []backend.EventAttendee
	if cal.Source != "google" {
		if attendeesSet && canNotify {
			if ev.Organizer == "" && len(newAttendees) > 0 {
				org, oerr := e.organizerFor(accountID)
				if oerr != nil && notify {
					return nil, oerr
				}
				ev.Organizer = org
			}
			ev.Attendees = keepAttendeeAnswers(oldAttendees, cleanAttendees(newAttendees, parseAttendeeAddress(ev.Organizer).Email))
			removed = removedAttendees(oldAttendees, ev.Attendees)
			if len(ev.Attendees) == 0 && len(removed) == 0 {
				ev.Organizer = ""
			}
		}
		notify = notify && canNotify && (len(ev.Attendees) > 0 || len(removed) > 0)
		if notify {
			ev.Sequence++
		}
	}

	inviteErr := ""
	switch cal.Source {
	case "google":
		var atts *[]backend.EventAttendee
		if attendeesSet {
			clean := keepAttendeeAnswers(oldAttendees, cleanAttendees(newAttendees, ""))
			atts = &clean
		}
		ev, err = e.updateGoogleEvent(ctx, cal, ev, atts, notify)
		if err != nil {
			return nil, err
		}
	case "caldav":
		ev, err = e.pushCalDAVEvent(ctx, cal, ev)
		if err != nil {
			return nil, err
		}
	default:
		if err := e.store.UpsertEvent(ctx, ev); err != nil {
			return nil, err
		}
	}
	if notify && cal.Source != "google" {
		// Everybody still invited gets the new version; whoever was taken off a cancellation.
		var errs []string
		if len(ev.Attendees) > 0 {
			if err := e.mailEventToAttendees(ctx, ev, "REQUEST", ev.Attendees, true); err != nil {
				errs = append(errs, err.Error())
			}
		}
		if len(removed) > 0 {
			if err := e.mailEventToAttendees(ctx, ev, "CANCEL", removed, false); err != nil {
				errs = append(errs, err.Error())
			}
		}
		inviteErr = strings.Join(errs, "; ")
	}
	e.emitCalendarChanged()
	evs := []backend.CalendarEvent{storedEventToBridge(ev)}
	e.markNotifiable(evs)
	evs[0].InviteError = inviteErr
	return marshalJSON(map[string]any{"event": evs[0]})
}

func (e *Engine) rpcCalendarDelete(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		CalendarID   string `json:"calendarId"`
		EventID      string `json:"eventId"`
		ID           string `json:"id"`
		RecurrenceID string `json:"recurrenceId"`
		Scope        string `json:"scope"`
		Notify       bool   `json:"notify"`
	}
	_ = decodeParams(params, &p)
	if p.EventID == "" {
		p.EventID = p.ID
	}
	cal, err := e.store.GetCalendar(ctx, p.CalendarID)
	if err != nil {
		return nil, fmt.Errorf("not_found: calendar %q", p.CalendarID)
	}
	if cal.ReadOnly {
		return nil, fmt.Errorf("read_only: calendar %q", cal.Name)
	}
	ev, err := e.store.GetEvent(ctx, p.CalendarID, p.EventID)
	if err != nil {
		return nil, fmt.Errorf("not_found: event %q", p.EventID)
	}

	ownOrganizer := e.isOwnOrganizer(ev.Organizer, e.ownEmailSet())
	notify := p.Notify && len(ev.Attendees) > 0 && ownOrganizer
	// An invitation from someone else: notify declines it towards the organizer first, so a
	// failed answer leaves the event in place.
	decline := p.Notify && !ownOrganizer && ev.Organizer != ""
	if decline {
		what := ev
		if ev.RRule != "" && p.RecurrenceID != "" && p.Scope != backend.ScopeSeries {
			what = occurrenceOf(ev, p.RecurrenceID)
		}
		if err := e.declineEvent(ctx, cal, what); err != nil {
			return nil, fmt.Errorf("Absage an den Organisator fehlgeschlagen: %w", err)
		}
	}
	// cancel mails the attendees of a local or CalDAV event that it is off (Google does it).
	cancel := func(what StoredEvent) map[string]any {
		res := map[string]any{"ok": true}
		if !notify || cal.Source == "google" {
			return res
		}
		what.Sequence++
		if err := e.mailEventToAttendees(ctx, what, "CANCEL", what.Attendees, false); err != nil {
			res["inviteError"] = err.Error()
		}
		return res
	}

	// Deleting a single occurrence of a recurring event never deletes the whole series.
	if ev.RRule != "" && p.RecurrenceID != "" && p.Scope != backend.ScopeSeries {
		if cal.Source == "google" {
			if err := e.deleteGoogleEventOccurrence(ctx, cal, ev, p.RecurrenceID, notify); err != nil {
				return nil, err
			}
			e.emitCalendarChanged()
			return marshalJSON(map[string]any{"ok": true})
		}
		if !slices.Contains(ev.ExDates, p.RecurrenceID) {
			ev.ExDates = append(ev.ExDates, p.RecurrenceID)
		}
		if cal.Source == "caldav" {
			if _, err := e.pushCalDAVEvent(ctx, cal, ev); err != nil {
				return nil, err
			}
		} else if err := e.store.UpsertEvent(ctx, ev); err != nil {
			return nil, err
		}
		e.emitCalendarChanged()
		return marshalJSON(cancel(occurrenceOf(ev, p.RecurrenceID)))
	}

	switch cal.Source {
	case "google":
		if err := e.deleteGoogleEvent(ctx, cal, ev, notify); err != nil {
			return nil, err
		}
	case "caldav":
		if err := e.deleteCalDAVEvent(ctx, cal, ev); err != nil {
			return nil, err
		}
	default:
		if err := e.store.DeleteEvent(ctx, p.CalendarID, ev.ID); err != nil {
			return nil, err
		}
	}
	e.emitCalendarChanged()
	return marshalJSON(cancel(ev))
}
