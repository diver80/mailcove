package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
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
	} else if cal.Source == sourceMicrosoft {
		req.Attendees = cleanAttendees(req.Attendees, "")
		se, err = e.createMicrosoftEvent(ctx, cal, req)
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
	old := ev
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
	if v, ok := p["recurrenceId"].(string); ok && v != "" && ev.RRule != "" {
		moveSeriesTimes(p, old, v)
	}
	ruleKept := ev.RRule == old.RRule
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
	var overrides []StoredEvent
	if ruleKept && ev.RRule != "" && (ev.StartUnix != old.StartUnix || ev.AllDay != old.AllDay) {
		// Each on the clock its days are counted on: a series made all-day leaves its zone.
		from := parseFlexibleEventTime(old.StartISO, old.StartUnix).In(seriesLocation(old))
		to := time.Unix(ev.StartUnix, 0).In(seriesLocation(ev))
		ev.RRule = moveUntil(moveRuleDays(ev.RRule, from, to), from, to, old.AllDay, ev.AllDay)
		if !serverInvites(cal.Source) {
			ev.ExDates = slices.Clone(ev.ExDates)
			for i, ex := range ev.ExDates {
				ev.ExDates[i] = moveOccurrenceID(ex, ev.AllDay, from, to)
			}
		}
		if cal.Source != "caldav" && !serverInvites(cal.Source) {
			if overrides, err = e.movedOverrides(ctx, ev, from, to); err != nil {
				return nil, err
			}
		}
	}

	var removed []backend.EventAttendee
	if !serverInvites(cal.Source) {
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
	case sourceMicrosoft:
		var atts *[]backend.EventAttendee
		if attendeesSet && canNotify {
			clean := cleanAttendees(newAttendees, "")
			atts = &clean
		}
		ev, err = e.updateMicrosoftEvent(ctx, cal, old, ev, atts, notify)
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
		for _, o := range overrides {
			if err := e.store.UpsertEvent(ctx, o); err != nil {
				return nil, err
			}
		}
	}
	if notify && !serverInvites(cal.Source) {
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

// moveSeriesTimes turns the start and end in p, which are those of the occurrence recurrenceID as
// the form showed it, into those of the series ev: it still begins on its own first day.
func moveSeriesTimes(p map[string]any, ev StoredEvent, recurrenceID string) {
	occ, ok := parseStrictEventTime(recurrenceID)
	startText, _ := p["start"].(string)
	start, okStart := parseStrictEventTime(startText)
	if !ok || !okStart {
		return
	}
	if v, ok := p["allDay"].(bool); ok {
		ev.AllDay = ev.AllDay || v // then the days are those the user sees
	}
	loc := seriesLocation(ev)
	first := parseFlexibleEventTime(ev.StartISO, ev.StartUnix).In(loc)
	occ = occ.In(loc)
	start = start.In(loc)
	days := daysBetween(occ, start)
	moved := time.Date(first.Year(), first.Month(), first.Day()+days, start.Hour(), start.Minute(), start.Second(), 0, loc)
	p["start"] = moved.Format(time.RFC3339)
	endText, _ := p["end"].(string)
	if end, ok := parseStrictEventTime(endText); ok {
		// Over the wall clock, as the length must not change with the clocks.
		end = end.In(loc)
		span := daysBetween(start, end)
		p["end"] = time.Date(moved.Year(), moved.Month(), moved.Day()+span, end.Hour(), end.Minute(), end.Second(), 0, loc).Format(time.RFC3339)
	}
}

// seriesLocation is the zone whose wall clock a series keeps.
func seriesLocation(ev StoredEvent) *time.Location {
	if tz, err := loadTimezone(ev.StartTZ); err == nil && !ev.AllDay && ev.StartTZ != "" {
		return tz
	}
	return time.Local
}

// daysBetween counts the calendar days from a to b, both in one zone.
func daysBetween(a, b time.Time) int {
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	return int(day(b).Sub(day(a)).Hours() / 24)
}

// moveRuleDays lets the days a rule names follow a series whose first day moves: a Tuesday series
// moved to Wednesday repeats on Wednesdays. What it cannot tell stays.
func moveRuleDays(rule string, from, to time.Time) string {
	days := daysBetween(from, to)
	if days == 0 {
		return rule
	}
	names := []string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}
	parts := strings.Split(rule, ";")
	weekly := false
	for _, p := range parts {
		weekly = weekly || strings.EqualFold(p, "FREQ=WEEKLY")
	}
	monthEnd := slices.ContainsFunc(parts, func(p string) bool { return strings.EqualFold(p, "BYSETPOS=-1") })
	for i, p := range parts {
		k, v, _ := strings.Cut(strings.ToUpper(p), "=")
		switch {
		case k == "BYMONTHDAY" && monthEnd && from.Day() > 28 && v == monthEndDays(from.Day()):
			// The 31st, or the last day of a shorter month (graphToRRule).
			if to.Day() > 28 {
				parts[i] = "BYMONTHDAY=" + monthEndDays(to.Day())
				break
			}
			parts[i] = "BYMONTHDAY=" + strconv.Itoa(to.Day())
			parts = slices.DeleteFunc(slices.Clone(parts), func(p string) bool { return strings.EqualFold(p, "BYSETPOS=-1") })
			return moveRuleDays(strings.Join(parts, ";"), from, to) // its month
		case k == "BYDAY" && weekly:
			list := strings.Split(v, ",")
			for j, d := range list {
				if at := slices.Index(names, strings.TrimSpace(d)); at >= 0 {
					list[j] = names[((at+days)%7+7)%7]
				}
			}
			parts[i] = "BYDAY=" + strings.Join(list, ",")
		case k == "BYDAY" && len(v) >= 3 && strings.HasSuffix(v, names[from.Weekday()]) && !strings.Contains(v, ","):
			nth := strconv.Itoa((to.Day() + 6) / 7) // "the second Tuesday"
			if strings.HasPrefix(v, "-1") && to.AddDate(0, 0, 7).Month() != to.Month() || nth == "5" {
				nth = "-1"
			}
			parts[i] = "BYDAY=" + nth + names[to.Weekday()]
		case k == "BYMONTHDAY" && v == strconv.Itoa(from.Day()):
			parts[i] = "BYMONTHDAY=" + strconv.Itoa(to.Day())
		case k == "BYMONTH" && v == strconv.Itoa(int(from.Month())):
			parts[i] = "BYMONTH=" + strconv.Itoa(int(to.Month()))
		}
	}
	return strings.Join(parts, ";")
}

// monthEndDays is "28,29,30,31" for 31.
func monthEndDays(last int) string {
	var days []string
	for d := 28; d <= last; d++ {
		days = append(days, strconv.Itoa(d))
	}
	return strings.Join(days, ",")
}

// moveUntil lets the end of a rule follow the series' start, so that it keeps its last occurrence.
func moveUntil(rule string, from, to time.Time, wasAllDay, allDay bool) string {
	days := daysBetween(from, to)
	clock := func(t time.Time) int { return t.Hour()*3600 + t.Minute()*60 + t.Second() }
	parts := strings.Split(rule, ";")
	for i, p := range parts {
		k, v, _ := strings.Cut(p, "=")
		if !strings.EqualFold(k, "UNTIL") || len(v) < 8 {
			continue
		}
		until, err := time.Parse("20060102T150405Z", v)
		if err != nil {
			d, derr := time.Parse("20060102", v)
			if derr != nil {
				continue
			}
			if !wasAllDay || allDay {
				parts[i] = "UNTIL=" + d.AddDate(0, 0, days).Format("20060102")
				continue
			}
			// The day itself counts: a time from now on.
			until = time.Date(d.Year(), d.Month(), d.Day(), from.Hour(), from.Minute(), from.Second(), 0, from.Location())
		}
		until = until.In(from.Location())
		secs := clock(until)
		before := secs < clock(from) // then the day before has the last occurrence
		if allDay && !wasAllDay {
			if before {
				days--
			}
			parts[i] = "UNTIL=" + until.AddDate(0, 0, days).Format("20060102")
			continue
		}
		if before != (secs < clock(to)) {
			if secs = clock(to); before {
				days--
			}
		}
		until = time.Date(until.Year(), until.Month(), until.Day()+days, 0, 0, secs, 0, to.Location())
		parts[i] = "UNTIL=" + until.UTC().Format("20060102T150405Z")
	}
	return strings.Join(parts, ";")
}

// moveOccurrenceID names an occurrence of a series after the series moved from one start to the
// other: deleted and changed occurrences stay so.
func moveOccurrenceID(id string, allDay bool, from, to time.Time) string {
	at, ok := parseStrictEventTime(id)
	if !ok {
		return id
	}
	at = at.In(from.Location())
	days := daysBetween(from, to)
	if allDay {
		return at.AddDate(0, 0, days).Format("2006-01-02")
	}
	return time.Date(at.Year(), at.Month(), at.Day()+days, to.Hour(), to.Minute(), to.Second(), 0, to.Location()).UTC().Format(time.RFC3339)
}

// movedOverrides are the changed occurrences of the local series ev, which moved, under their new
// names.
func (e *Engine) movedOverrides(ctx context.Context, ev StoredEvent, from, to time.Time) ([]StoredEvent, error) {
	all, err := e.store.ListRawEvents(ctx, []string{ev.CalendarID})
	if err != nil {
		return nil, err
	}
	var out []StoredEvent
	for _, o := range all {
		mine := o.RecurringEventID != "" && o.RecurringEventID == ev.ExternalID || ev.UID != "" && o.UID == ev.UID
		if o.RecurrenceID != "" && o.ID != ev.ID && mine {
			o.RecurrenceID = moveOccurrenceID(o.RecurrenceID, ev.AllDay, from, to)
			out = append(out, o)
		}
	}
	return out, nil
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
		if !notify || serverInvites(cal.Source) {
			return res
		}
		what.Sequence++
		if err := e.mailEventToAttendees(ctx, what, "CANCEL", what.Attendees, false); err != nil {
			res["inviteError"] = err.Error()
		}
		return res
	}

	if cal.Source == sourceMicrosoft {
		occurrence := p.RecurrenceID
		if p.Scope == backend.ScopeSeries {
			occurrence = ""
		}
		if err := e.deleteMicrosoftEvent(ctx, cal, ev, occurrence, p.Scope == backend.ScopeSeries, p.Notify, decline); err != nil {
			return nil, err
		}
		e.emitCalendarChanged()
		return marshalJSON(map[string]any{"ok": true})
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
