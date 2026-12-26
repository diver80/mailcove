package mailengine

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// Writing to the Microsoft calendars. Microsoft mails the attendees of a meeting about every change
// its organizer makes, and Graph has no switch for that. So such a change is refused unless the
// user agreed to it.

// msWrite runs one change, so that a sync under way does not undo it from an older listing.
func (e *Engine) msWrite(ctx context.Context, fn func(g *graphClient) error) error {
	g, err := e.loadGraphClient(ctx)
	if err != nil {
		return err
	}
	e.msWrites.Add(1)
	defer e.msWrites.Add(1)
	return fn(g)
}

func graphAttendees(atts []backend.EventAttendee) []map[string]any {
	out := make([]map[string]any, 0, len(atts))
	for _, a := range atts {
		if a.Email != "" {
			out = append(out, map[string]any{"emailAddress": map[string]string{"address": a.Email, "name": a.Name}, "type": "required"})
		}
	}
	return out
}

// graphTimes are start, end and, for a series, the recurrence of ev.
func graphTimes(ev StoredEvent) (map[string]any, error) {
	tz := strings.TrimSpace(ev.StartTZ)
	loc, err := loadTimezone(tz)
	if err != nil {
		tz = localIANATimezone()
		if loc, err = loadTimezone(tz); err != nil {
			tz, loc = "UTC", time.UTC
		}
	}
	start := parseFlexibleEventTime(ev.StartISO, ev.StartUnix)
	end := parseFlexibleEventTime(ev.EndISO, ev.EndUnix)
	const layout = "2006-01-02T15:04:05"
	if ev.AllDay {
		start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
		end = time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)
		if !end.After(start) {
			end = start.AddDate(0, 0, 1)
		}
	} else {
		start, end = start.In(loc), end.In(loc)
		if !end.After(start) {
			end = start.Add(time.Hour)
		}
	}
	p := map[string]any{
		"isAllDay": ev.AllDay,
		"start":    graphTime{start.Format(layout), tz},
		"end":      graphTime{end.Format(layout), tz},
	}
	if ev.RRule != "" {
		rec, err := rruleToGraph(ev.RRule, start, tz)
		if err != nil {
			return nil, err
		}
		p["recurrence"] = rec
	}
	return p, nil
}

func graphText(s string) map[string]string {
	return map[string]string{"contentType": "text", "content": s}
}

func (e *Engine) createMicrosoftEvent(ctx context.Context, cal StoredCalendar, req backend.CreateCalendarEventRequest) (StoredEvent, error) {
	if len(req.Attendees) > 0 && !req.SendInvites {
		return StoredEvent{}, errMSCalNotifies
	}
	start := parseFlexibleEventTime(req.Start, time.Now().Unix())
	end := parseFlexibleEventTime(req.End, start.Add(time.Hour).Unix())
	ev := StoredEvent{Title: strings.TrimSpace(req.Title), Location: strings.TrimSpace(req.Location), Description: strings.TrimSpace(req.Description),
		StartUnix: start.Unix(), EndUnix: end.Unix(), AllDay: req.AllDay, RRule: strings.TrimPrefix(strings.TrimSpace(req.RecurrenceRule), "RRULE:")}
	ev.StartISO, ev.EndISO = start.Format(time.RFC3339), end.Format(time.RFC3339)
	extra := map[string]any{}
	if len(req.Attendees) > 0 {
		extra["attendees"] = graphAttendees(req.Attendees)
	}
	if req.AddMeet {
		extra["isOnlineMeeting"], extra["onlineMeetingProvider"] = true, "teamsForBusiness"
	}
	var out StoredEvent
	err := e.msWrite(ctx, func(g *graphClient) (err error) {
		out, err = e.postGraphEvent(ctx, g, cal, ev, extra)
		return err
	})
	return out, err
}

// postGraphEvent creates ev and stores what Graph made of it.
func (e *Engine) postGraphEvent(ctx context.Context, g *graphClient, cal StoredCalendar, ev StoredEvent, extra map[string]any) (StoredEvent, error) {
	p, err := graphTimes(ev)
	if err != nil {
		return StoredEvent{}, err
	}
	p["subject"], p["body"], p["location"] = ev.Title, graphText(ev.Description), map[string]string{"displayName": ev.Location}
	p["transactionId"] = randomHex(16) // a repeated request makes no second event
	for k, v := range extra {
		p[k] = v
	}
	var created graphEvent
	if err := g.do(ctx, http.MethodPost, graphCalPath(cal.ExternalID)+"/events", p, &created); err != nil {
		return StoredEvent{}, err
	}
	return e.storeGraphEvent(ctx, cal, &created)
}

func (e *Engine) storeGraphEvent(ctx context.Context, cal StoredCalendar, it *graphEvent) (StoredEvent, error) {
	se := graphToStored(cal, it)
	if it.Type == "seriesMaster" {
		se.ETag = "" // the next sync compares it with its occurrences
	}
	return se, e.store.UpsertEvent(ctx, se)
}

// graphMeeting is what decides whether a change goes to other people.
type graphMeeting struct {
	IsOrganizer     bool             `json:"isOrganizer"`
	IsOnlineMeeting bool             `json:"isOnlineMeeting"`
	Attendees       []map[string]any `json:"attendees"`
}

func (g *graphClient) meeting(ctx context.Context, cal StoredCalendar, id string) (graphMeeting, error) {
	var m graphMeeting
	err := g.do(ctx, http.MethodGet, graphEventPath(cal.ExternalID, id)+"?$select=isOrganizer,isOnlineMeeting,attendees", nil, &m)
	return m, err
}

// updateMicrosoftEvent writes what differs between old and ev. attendees replaces the attendee list
// when not nil.
func (e *Engine) updateMicrosoftEvent(ctx context.Context, cal StoredCalendar, old, ev StoredEvent, attendees *[]backend.EventAttendee, notify bool) (StoredEvent, error) {
	p := map[string]any{}
	if ev.Title != old.Title {
		p["subject"] = ev.Title
	}
	if ev.Location != old.Location {
		p["location"] = map[string]string{"displayName": ev.Location}
	}
	if ev.StartUnix != old.StartUnix || ev.EndUnix != old.EndUnix || ev.AllDay != old.AllDay || ev.RRule != old.RRule {
		times, err := graphTimes(ev)
		if err != nil {
			return StoredEvent{}, err
		}
		for k, v := range times {
			p[k] = v
		}
		if ev.RRule == "" && old.RRule != "" {
			p["recurrence"] = nil
		}
	}
	body := strings.TrimSpace(ev.Description) != strings.TrimSpace(old.Description)
	if attendees != nil && sameAttendees(old.Attendees, *attendees) {
		attendees = nil
	}
	if len(p) == 0 && !body && attendees == nil {
		return old, nil
	}
	var out StoredEvent
	err := e.msWrite(ctx, func(g *graphClient) error {
		now, err := g.meeting(ctx, cal, old.ExternalID)
		if err != nil {
			return err
		}
		if now.IsOrganizer && !notify && (len(now.Attendees) > 0 || attendees != nil && len(*attendees) > 0) {
			return errMSCalNotifies
		}
		if body {
			if now.IsOnlineMeeting {
				return errMSCalTeamsBody // writing them would take the join information out
			}
			p["body"] = graphText(ev.Description)
		}
		if attendees != nil {
			p["attendees"] = mergeGraphAttendees(now.Attendees, *attendees)
		}
		var updated graphEvent
		if err := g.do(ctx, http.MethodPatch, graphEventPath(cal.ExternalID, old.ExternalID), p, &updated); err != nil {
			return err
		}
		out, err = e.storeGraphEvent(ctx, cal, &updated)
		return err
	})
	return out, err
}

func sameAttendees(a, b []backend.EventAttendee) bool {
	if len(a) != len(b) {
		return false
	}
	in := map[string]bool{}
	for _, x := range a {
		in[strings.ToLower(x.Email)] = true
	}
	for _, x := range b {
		if !in[strings.ToLower(x.Email)] {
			return false
		}
	}
	return true
}

// mergeGraphAttendees is the list want with everything Graph knows about those already invited;
// rooms, which the app does not show, stay.
func mergeGraphAttendees(now []map[string]any, want []backend.EventAttendee) []map[string]any {
	known := map[string]map[string]any{}
	out := []map[string]any{}
	for _, a := range now {
		if a["type"] == "resource" {
			out = append(out, a)
			continue
		}
		if ea, ok := a["emailAddress"].(map[string]any); ok {
			addr, _ := ea["address"].(string)
			known[strings.ToLower(addr)] = a
		}
	}
	for _, a := range graphAttendees(want) {
		if old := known[strings.ToLower(a["emailAddress"].(map[string]string)["address"])]; old != nil {
			a = old
		}
		out = append(out, a)
	}
	return out
}

// deleteMicrosoftEvent deletes ev, or only its occurrence recurrenceID when not empty; the whole
// series when ev is one event of it and series is set.
func (e *Engine) deleteMicrosoftEvent(ctx context.Context, cal StoredCalendar, ev StoredEvent, recurrenceID string, series, notify bool) error {
	return e.msWrite(ctx, func(g *graphClient) error {
		id := ev.ExternalID
		switch {
		case ev.RRule != "" && recurrenceID != "":
			var err error
			if id, err = graphInstanceID(ctx, g, cal, ev, recurrenceID); err != nil {
				return err
			}
		case series && ev.RecurringEventID != "":
			id = ev.RecurringEventID
		}
		m, err := g.meeting(ctx, cal, id)
		if err == nil && m.IsOrganizer && len(m.Attendees) > 0 && !notify {
			return errMSCalNotifies
		}
		if err == nil {
			err = g.do(ctx, http.MethodDelete, graphEventPath(cal.ExternalID, id), nil, nil)
		}
		if err != nil && graphStatus(err) != http.StatusNotFound { // a declined meeting is gone already
			return err
		}
		if ev.RRule != "" && recurrenceID != "" {
			ev.ExDates, ev.ETag = append(ev.ExDates, recurrenceID), ""
			return e.store.UpsertEvent(ctx, ev)
		}
		return e.store.DeleteEventAndChildren(ctx, cal.ID, cal.ID+"::"+id, id)
	})
}

// answerMicrosoft answers the invitation ev, or its occurrence recurrenceID, and has Microsoft tell
// the organizer.
func (e *Engine) answerMicrosoft(ctx context.Context, cal StoredCalendar, ev StoredEvent, recurrenceID, status string) error {
	action := map[string]string{"accepted": "accept", "tentative": "tentativelyAccept", "declined": "decline"}[status]
	return e.msWrite(ctx, func(g *graphClient) error {
		id := ev.ExternalID
		if recurrenceID != "" && ev.RecurringEventID == "" { // the ID is the series'
			var err error
			if id, err = graphInstanceID(ctx, g, cal, ev, recurrenceID); err != nil {
				return err
			}
		}
		path := graphEventPath(cal.ExternalID, id) + "/" + action
		err := g.do(ctx, http.MethodPost, path, map[string]any{"sendResponse": true}, nil)
		if graphStatus(err) == http.StatusBadRequest {
			// The organizer asked for no answers: then only the own calendar notes it.
			err = g.do(ctx, http.MethodPost, path, map[string]any{"sendResponse": false}, nil)
		}
		return err
	})
}

// importMicrosoftEvents puts the events of an .ics file into cal. Attendees and organizer stay out:
// Microsoft would invite everybody again.
func (e *Engine) importMicrosoftEvents(ctx context.Context, cal StoredCalendar, events []StoredEvent) (int, error) {
	n := 0
	err := e.msWrite(ctx, func(g *graphClient) error {
		series := map[string]StoredEvent{}
		for _, ev := range events {
			if ev.RecurrenceID == "" && !strings.EqualFold(ev.Status, "cancelled") {
				made, err := e.postGraphEvent(ctx, g, cal, ev, nil)
				if err != nil {
					return err
				}
				n++
				if ev.RRule != "" {
					series[ev.UID] = made
				}
				for _, ex := range ev.ExDates {
					if id, err := graphInstanceID(ctx, g, cal, made, ex); err == nil {
						if err := g.do(ctx, http.MethodDelete, graphEventPath(cal.ExternalID, id), nil, nil); err != nil {
							return err
						}
					}
				}
			}
		}
		// Occurrences that differ from their series.
		for _, ev := range events {
			if ev.RecurrenceID == "" {
				continue
			}
			made, ok := series[ev.UID]
			cancelled := strings.EqualFold(ev.Status, "cancelled")
			if !ok {
				if !cancelled {
					if _, err := e.postGraphEvent(ctx, g, cal, ev, nil); err != nil {
						return err
					}
					n++
				}
				continue
			}
			id, err := graphInstanceID(ctx, g, cal, made, ev.RecurrenceID)
			if err != nil {
				return err
			}
			if cancelled {
				err = g.do(ctx, http.MethodDelete, graphEventPath(cal.ExternalID, id), nil, nil)
			} else {
				ev.RRule = ""
				var p map[string]any
				if p, err = graphTimes(ev); err == nil {
					p["subject"], p["body"], p["location"] = ev.Title, graphText(ev.Description), map[string]string{"displayName": ev.Location}
					err = g.do(ctx, http.MethodPatch, graphEventPath(cal.ExternalID, id), p, nil)
				}
			}
			if err != nil {
				return err
			}
			n++
		}
		return nil
	})
	if err == nil && n > 0 {
		e.spawn(func(ctx context.Context) { // exceptions as Microsoft sees them
			c, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			_ = e.SyncMicrosoftCalendar(c)
		})
	}
	return n, err
}
