package mailengine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

// How the Microsoft calendars sync: Graph's calendar view lists every event and occurrence of a
// window of time with its change key. What is new or has another key is fetched in full, what is no
// longer listed goes. A series is kept as its rule, like everywhere in the app; the occurrences
// Graph lists are the truth, so the rule's surplus ones become exceptions, and a series whose rule
// does not give the listed occurrences is kept as single events instead.

const (
	graphListFields  = "id,changeKey,type,seriesMasterId,start,end,isAllDay,originalStart,originalStartTimeZone,lastModifiedDateTime"
	graphEventFields = "id,changeKey,iCalUId,type,seriesMasterId,subject,body,location,start,end,isAllDay,originalStart,originalStartTimeZone,originalEndTimeZone,recurrence,isOrganizer,organizer,attendees,responseStatus,onlineMeeting"
	graphMaxSingles  = 30 // more changed events than this are fetched as pages
)

// graphWindow is the time that syncs. It moves once a month, so its edges do not look like changes
// every day.
func graphWindow(now time.Time) (from, to time.Time) {
	from = time.Date(now.Year(), now.Month()-2, 1, 0, 0, 0, 0, time.UTC)
	return from, from.AddDate(0, 15, 0)
}

type graphTime struct {
	DateTime string `json:"dateTime"`
	TimeZone string `json:"timeZone,omitempty"`
}

// utc parses a time as Graph sends it: UTC, without an offset.
func (t graphTime) utc() (time.Time, bool) {
	for _, layout := range []string{"2006-01-02T15:04:05.9999999", time.RFC3339Nano} {
		if v, err := time.Parse(layout, t.DateTime); err == nil {
			return v.UTC().Truncate(time.Second), true
		}
	}
	return time.Time{}, false
}

type graphAddress struct {
	EmailAddress struct {
		Name    string `json:"name,omitempty"`
		Address string `json:"address"`
	} `json:"emailAddress"`
	Type   string `json:"type,omitempty"`
	Status struct {
		Response string `json:"response,omitempty"`
	} `json:"status"`
}

type graphEvent struct {
	ID                    string    `json:"id"`
	ChangeKey             string    `json:"changeKey"`
	LastModified          string    `json:"lastModifiedDateTime"`
	ICalUID               string    `json:"iCalUId"`
	Type                  string    `json:"type"` // singleInstance, occurrence, exception, seriesMaster
	SeriesMasterID        string    `json:"seriesMasterId"`
	Subject               string    `json:"subject"`
	Start                 graphTime `json:"start"`
	End                   graphTime `json:"end"`
	IsAllDay              bool      `json:"isAllDay"`
	OriginalStart         string    `json:"originalStart"`
	OriginalStartTimeZone string    `json:"originalStartTimeZone"`
	OriginalEndTimeZone   string    `json:"originalEndTimeZone"`
	Body                  struct {
		Content string `json:"content"`
	} `json:"body"`
	Location struct {
		DisplayName string `json:"displayName"`
	} `json:"location"`
	Recurrence     *graphRecurrence `json:"recurrence"`
	IsOrganizer    bool             `json:"isOrganizer"`
	Organizer      *graphAddress    `json:"organizer"`
	Attendees      []graphAddress   `json:"attendees"`
	ResponseStatus struct {
		Response string `json:"response"`
	} `json:"responseStatus"`
	OnlineMeeting *struct {
		JoinURL string `json:"joinUrl"`
	} `json:"onlineMeeting"`
}

func graphResponse(s string) string {
	switch strings.ToLower(s) {
	case "accepted":
		return "accepted"
	case "tentativelyaccepted":
		return "tentative"
	case "declined":
		return "declined"
	case "notresponded":
		return "needsAction"
	}
	return "" // none, organizer
}

// graphDay is the day an all-day event's midnight t stands for. Graph gives it as midnight in UTC,
// or as the UTC time of midnight in the zone it was made in.
func graphDay(t time.Time, zone string) string {
	midnight := func(t time.Time) bool { return t.Hour() == 0 && t.Minute() == 0 }
	if !midnight(t) {
		if loc, err := loadTimezone(zone); err == nil && midnight(t.In(loc)) {
			t = t.In(loc)
		} else {
			t = t.Add(12 * time.Hour) // the nearest midnight
		}
	}
	return t.Format("2006-01-02")
}

// recurrenceID names the occurrence it, by when the series has it.
func (it *graphEvent) recurrenceID() string {
	t, ok := graphTime{DateTime: it.OriginalStart}.utc()
	if !ok || it.Type == "occurrence" {
		if t, ok = it.Start.utc(); !ok {
			return ""
		}
	}
	if it.IsAllDay {
		return graphDay(t, it.OriginalStartTimeZone)
	}
	return t.Format(time.RFC3339)
}

func graphToStored(cal StoredCalendar, it *graphEvent) StoredEvent {
	ev := StoredEvent{
		ID: cal.ID + "::" + it.ID, CalendarID: cal.ID, CalendarName: cal.Name, ExternalID: it.ID, UID: it.ICalUID,
		Title: it.Subject, AllDay: it.IsAllDay, Location: it.Location.DisplayName, ReadOnly: cal.ReadOnly,
		Description: strings.TrimSpace(strings.ReplaceAll(it.Body.Content, "\r\n", "\n")),
		StartTZ:     strings.TrimSpace(it.OriginalStartTimeZone), EndTZ: strings.TrimSpace(it.OriginalEndTimeZone),
		ETag: it.ChangeKey, Status: "confirmed", SelfResponse: graphResponse(it.ResponseStatus.Response),
	}
	if it.OnlineMeeting != nil && it.OnlineMeeting.JoinURL != "" && !strings.Contains(ev.Description+" "+ev.Location, it.OnlineMeeting.JoinURL) {
		ev.Description = strings.TrimSpace(it.OnlineMeeting.JoinURL + "\n\n" + ev.Description)
	}
	loc, err := loadTimezone(ev.StartTZ)
	if err != nil {
		// An unknown zone: the one of this device, if the rule fits it (checked in syncSeries).
		loc, ev.StartTZ, ev.EndTZ = time.Local, localIANATimezone(), ""
	}
	start, _ := it.Start.utc()
	end, _ := it.End.utc()
	if it.IsAllDay {
		ev.StartISO, ev.EndISO = graphDay(start, it.OriginalStartTimeZone), graphDay(end, it.OriginalStartTimeZone)
		start, end = parseFlexibleEventTime(ev.StartISO, 0), parseFlexibleEventTime(ev.EndISO, 0)
	} else {
		ev.StartISO, ev.EndISO = start.In(loc).Format(time.RFC3339), end.In(loc).Format(time.RFC3339)
	}
	ev.StartUnix, ev.EndUnix = start.Unix(), end.Unix()
	if it.Recurrence != nil {
		ev.RRule, ev.IsRecurring = graphToRRule(*it.Recurrence, it.IsAllDay, loc), true
	}
	if it.Type == "exception" || it.Type == "occurrence" {
		ev.RecurringEventID, ev.RecurrenceID, ev.IsRecurring = it.SeriesMasterID, it.recurrenceID(), true
	}
	for _, a := range it.Attendees {
		if a.EmailAddress.Address == "" || a.Type == "resource" {
			continue
		}
		ev.Attendees = append(ev.Attendees, backend.EventAttendee{Email: a.EmailAddress.Address, Name: strings.TrimSpace(a.EmailAddress.Name), Status: graphResponse(a.Status.Response)})
	}
	if it.Organizer != nil && it.Organizer.EmailAddress.Address != "" && (len(ev.Attendees) > 0 || !it.IsOrganizer) {
		ev.Organizer = formatDisplayAttendee(it.Organizer.EmailAddress.Name, it.Organizer.EmailAddress.Address)
	}
	return ev
}

// SyncMicrosoftCalendar brings the Microsoft calendars up to date.
func (e *Engine) SyncMicrosoftCalendar(ctx context.Context) error {
	e.msSyncMu.Lock()
	defer e.msSyncMu.Unlock()
	err := e.syncMicrosoftCalendars(ctx)
	if err != nil && !errors.Is(err, context.Canceled) {
		e.setMSCalErr(err.Error())
	} else if err == nil {
		e.setMSCalErr("")
	}
	e.emitCalendarChanged()
	return err
}

func (e *Engine) syncMicrosoftCalendars(ctx context.Context) error {
	g, err := e.loadGraphClient(ctx)
	if err != nil {
		return err
	}
	type graphCalendar struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		HexColor  string `json:"hexColor"`
		CanEdit   bool   `json:"canEdit"`
		IsDefault bool   `json:"isDefaultCalendar"`
		Owner     struct {
			Address string `json:"address"`
		} `json:"owner"`
	}
	list, err := graphList[graphCalendar](ctx, g, "/me/calendars?$top=100")
	if err != nil {
		return err
	}
	known, err := e.store.ListCalendars(ctx)
	if err != nil {
		return err
	}
	var firstErr error
	listed := map[string]bool{}
	for _, c := range list {
		cal := StoredCalendar{ID: "mscal:" + c.ID, Name: c.Name, Source: sourceMicrosoft, ReadOnly: !c.CanEdit, Color: c.HexColor, ExternalID: c.ID}
		if !validHexColor(cal.Color) {
			cal.Color = msCalendarColor
		}
		listed[cal.ID] = true
		if c.IsDefault && c.Owner.Address != "" {
			_, _ = e.updateConfig(func(cfg *config.Config) error {
				if cfg.Direct.MicrosoftCalendar.AccountEmail == c.Owner.Address {
					return errConfigNoChange
				}
				cfg.Direct.MicrosoftCalendar.AccountEmail = c.Owner.Address
				return nil
			})
		}
		if err := e.store.UpsertCalendar(ctx, cal); err != nil {
			return err
		}
		if err := e.syncGraphCalendar(ctx, g, cal); err != nil {
			if ctx.Err() != nil || errors.Is(err, errMSCalReauth) {
				return err
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", cal.Name, err)
			}
		}
	}
	for _, c := range known {
		if c.Source == sourceMicrosoft && !listed[c.ID] {
			if err := e.store.DeleteCalendar(ctx, c.ID); err != nil {
				return err
			}
		}
	}
	return firstErr
}

func (e *Engine) syncGraphCalendar(ctx context.Context, g *graphClient, cal StoredCalendar) error {
	for range 3 {
		writes := e.msWrites.Load()
		save, drop, err := e.graphChanges(ctx, g, cal)
		if err != nil {
			return err
		}
		if e.msWrites.Load() != writes {
			continue // the app changed something meanwhile, so the listing may be older than that
		}
		for _, ev := range save {
			if err := e.store.UpsertEvent(ctx, ev); err != nil {
				return err
			}
		}
		for _, id := range drop {
			if err := e.store.DeleteEvent(ctx, cal.ID, id); err != nil {
				return err
			}
		}
		return e.store.SetCalendarSyncToken(ctx, cal.ID, "") // the time of the sync
	}
	return nil // next time
}

// graphChanges compares the calendar with what is stored: the events to save and the IDs to drop.
func (e *Engine) graphChanges(ctx context.Context, g *graphClient, cal StoredCalendar) (save []StoredEvent, drop []string, err error) {
	from, to := graphWindow(time.Now())
	view := graphCalPath(cal.ExternalID) + "/calendarView?startDateTime=" + from.Format("2006-01-02T15:04:05Z") + "&endDateTime=" + to.Format("2006-01-02T15:04:05Z")
	list, err := graphList[graphEvent](ctx, g, view+"&$top=1000&$select="+graphListFields)
	if err != nil {
		return nil, nil, err
	}
	stored, err := e.store.ListRawEvents(ctx, []string{cal.ID})
	if err != nil {
		return nil, nil, err
	}
	have := make(map[string]StoredEvent, len(stored))
	bySeries := map[string][]StoredEvent{}
	for _, ev := range stored {
		have[ev.ExternalID] = ev
		if ev.RecurringEventID != "" {
			bySeries[ev.RecurringEventID] = append(bySeries[ev.RecurringEventID], ev)
		}
	}

	keep := map[string]bool{}
	changed := map[string]bool{}
	series := map[string][]graphEvent{}
	var order []string
	for _, it := range list {
		if it.SeriesMasterID != "" {
			if series[it.SeriesMasterID] == nil {
				order = append(order, it.SeriesMasterID)
			}
			series[it.SeriesMasterID] = append(series[it.SeriesMasterID], it)
		}
		if it.Type == "occurrence" {
			continue
		}
		keep[it.ID] = true
		if old, ok := have[it.ID]; !ok || old.ETag != it.ChangeKey {
			changed[it.ID] = true
		}
	}
	full, err := graphEvents(ctx, g, cal, view, changed)
	if err != nil {
		return nil, nil, err
	}
	for id := range changed {
		if it := full[id]; it != nil {
			save = append(save, graphToStored(cal, it))
		}
	}

	for _, id := range order {
		mark := seriesMark(series[id])
		if have[id].ETag == mark {
			keep[id] = true
			continue
		}
		unchanged := false
		for _, ev := range bySeries[id] {
			if ev.ETag == mark { // kept as single events
				keep[ev.ExternalID], unchanged = true, true
			}
		}
		if unchanged {
			continue
		}
		var master graphEvent
		err := g.do(ctx, http.MethodGet, graphEventPath(cal.ExternalID, id)+"?$select="+graphEventFields, nil, &master)
		if graphStatus(err) == http.StatusNotFound {
			continue // deleted since the listing
		}
		if err != nil {
			return nil, nil, err
		}
		for _, ev := range graphSeries(cal, &master, series[id], from, to) {
			ev.ETag = mark
			keep[ev.ExternalID] = true
			save = append(save, ev)
		}
	}
	for id, ev := range have {
		if !keep[id] {
			drop = append(drop, ev.ID)
		}
	}
	return save, drop, nil
}

// graphEvents fetches the events ids in full: one by one, or with the whole view when there are
// many. One deleted meanwhile is missing.
func graphEvents(ctx context.Context, g *graphClient, cal StoredCalendar, view string, ids map[string]bool) (map[string]*graphEvent, error) {
	out := make(map[string]*graphEvent, len(ids))
	if len(ids) > graphMaxSingles {
		all, err := graphList[graphEvent](ctx, g, view+"&$top=100&$select="+graphEventFields)
		if err != nil {
			return nil, err
		}
		for i := range all {
			if ids[all[i].ID] {
				out[all[i].ID] = &all[i]
			}
		}
		return out, nil
	}
	for id := range ids {
		var it graphEvent
		err := g.do(ctx, http.MethodGet, graphEventPath(cal.ExternalID, id)+"?$select="+url.QueryEscape(graphEventFields), nil, &it)
		if graphStatus(err) == http.StatusNotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[id] = &it
	}
	return out, nil
}

// seriesMark changes when a series or any listed occurrence of it does.
func seriesMark(list []graphEvent) string {
	h := sha256.New()
	for _, it := range list {
		fmt.Fprintln(h, it.Type, it.recurrenceID(), it.Start.DateTime, it.End.DateTime, it.ChangeKey, it.LastModified)
	}
	return "series-" + hex.EncodeToString(h.Sum(nil)[:16])
}

// graphSeries is what is stored for a series: its master with the rule and the days that fell out,
// or each listed occurrence when no rule of ours gives them. Changed occurrences are events of
// their own (graphChanges).
func graphSeries(cal StoredCalendar, master *graphEvent, list []graphEvent, from, to time.Time) []StoredEvent {
	ev := graphToStored(cal, master)
	inWindow := func(id string) bool {
		t, ok := parseStrictEventTime(id)
		return ok && t.After(from.AddDate(0, 0, 1)) && t.Before(to.AddDate(0, 0, -1))
	}
	listed, plain := map[string]bool{}, map[string]bool{}
	for i := range list {
		id := list[i].recurrenceID()
		listed[id] = true
		if list[i].Type == "occurrence" && inWindow(id) {
			plain[id] = true
		}
	}
	if ev.RRule != "" {
		for _, occ := range ExpandEventsInWindow([]StoredEvent{ev}, from, to, 0) {
			delete(plain, occ.RecurrenceID)
			if !listed[occ.RecurrenceID] && inWindow(occ.RecurrenceID) {
				ev.ExDates = append(ev.ExDates, occ.RecurrenceID)
			}
		}
		if len(plain) == 0 {
			return []StoredEvent{ev}
		}
	}
	var out []StoredEvent
	for i := range list {
		if it := list[i]; it.Type == "occurrence" {
			one := *master
			one.ID, one.Type, one.SeriesMasterID, one.Start, one.End, one.Recurrence = it.ID, it.Type, master.ID, it.Start, it.End, nil
			out = append(out, graphToStored(cal, &one))
		}
	}
	return out
}

// graphInstanceID finds the occurrence recurrenceID of the series ev.
func graphInstanceID(ctx context.Context, g *graphClient, cal StoredCalendar, ev StoredEvent, recurrenceID string) (string, error) {
	at, ok := parseStrictEventTime(recurrenceID)
	if !ok {
		return "", fmt.Errorf("ungültige Termininstanz %q – ganze Serie wird geschützt", recurrenceID)
	}
	q := url.Values{}
	q.Set("startDateTime", at.AddDate(0, 0, -1).UTC().Format("2006-01-02T15:04:05Z"))
	q.Set("endDateTime", at.AddDate(0, 0, 2).UTC().Format("2006-01-02T15:04:05Z"))
	q.Set("$select", graphListFields)
	list, err := graphList[graphEvent](ctx, g, graphEventPath(cal.ExternalID, ev.ExternalID)+"/instances?"+q.Encode())
	if err != nil {
		return "", err
	}
	if i := slices.IndexFunc(list, func(it graphEvent) bool { return it.recurrenceID() == recurrenceID }); i >= 0 {
		return list[i].ID, nil
	}
	return "", fmt.Errorf("not_found: Termin am %s", at.Format("02.01.2006"))
}
