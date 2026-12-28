package mailengine

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// --- Calendars & Events ---

func (s *Store) UpsertCalendar(ctx context.Context, c StoredCalendar) error {
	if c.Color == "" {
		c.Color = "#7aa2f7"
	}
	if c.Source == "ical" || c.Source == "android" {
		c.ReadOnly = true
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO calendars(id, name, source, read_only, color, sync_token, etag, external_id, last_sync)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name,
			source=excluded.source,
			read_only=excluded.read_only,
			color=excluded.color,
			sync_token=CASE WHEN excluded.sync_token != '' THEN excluded.sync_token ELSE calendars.sync_token END,
			etag=CASE WHEN excluded.etag != '' THEN excluded.etag ELSE calendars.etag END,
			external_id=CASE WHEN excluded.external_id != '' THEN excluded.external_id ELSE calendars.external_id END,
			last_sync=CASE WHEN excluded.last_sync != '' THEN excluded.last_sync ELSE calendars.last_sync END`,
		c.ID, c.Name, c.Source, boolInt(c.ReadOnly), c.Color, c.SyncToken, c.ETag, c.ExternalID, c.LastSync,
	)
	return err
}

func (s *Store) SetCalendarSyncToken(ctx context.Context, calID, token string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE calendars SET sync_token=?, last_sync=? WHERE id=?`,
		token, time.Now().UTC().Format(time.RFC3339), calID)
	return err
}

// SetCalendarColor recolors a cached calendar (no-op if it does not exist yet).
func (s *Store) SetCalendarColor(ctx context.Context, calID, color string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE calendars SET color=? WHERE id=?`, color, calID)
	return err
}

func (s *Store) ListCalendars(ctx context.Context) ([]StoredCalendar, error) {
	rows, err := s.readDB().QueryContext(ctx, `SELECT id, name, source, read_only, color, sync_token, etag, external_id, last_sync FROM calendars ORDER BY CASE WHEN source='local' THEN 0 WHEN source='google' THEN 1 WHEN source='microsoft' THEN 2 ELSE 3 END, lower(name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredCalendar
	for rows.Next() {
		var c StoredCalendar
		var ro int
		if err := rows.Scan(&c.ID, &c.Name, &c.Source, &ro, &c.Color, &c.SyncToken, &c.ETag, &c.ExternalID, &c.LastSync); err != nil {
			return nil, err
		}
		c.ReadOnly = ro != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetCalendar(ctx context.Context, id string) (StoredCalendar, error) {
	var c StoredCalendar
	var ro int
	err := s.readDB().QueryRowContext(ctx, `SELECT id, name, source, read_only, color, sync_token, etag, external_id, last_sync FROM calendars WHERE id=?`, id).
		Scan(&c.ID, &c.Name, &c.Source, &ro, &c.Color, &c.SyncToken, &c.ETag, &c.ExternalID, &c.LastSync)
	c.ReadOnly = ro != 0
	return c, err
}

func (s *Store) DeleteCalendar(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, _ = tx.ExecContext(ctx, `DELETE FROM calendar_events WHERE calendar_id=?`, id)
	_, err = tx.ExecContext(ctx, `DELETE FROM calendars WHERE id=?`, id)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteCalendarsBySource(ctx context.Context, source string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, _ = tx.ExecContext(ctx, `DELETE FROM calendar_events WHERE calendar_id IN (SELECT id FROM calendars WHERE source=?)`, source)
	_, err = tx.ExecContext(ctx, `DELETE FROM calendars WHERE source=?`, source)
	if err != nil {
		return err
	}
	return tx.Commit()
}

const calendarEventSelectCols = `e.id, e.calendar_id, COALESCE(c.name,''), e.external_id, e.uid, e.title,
		       e.start_iso, e.end_iso, e.start_unix, e.end_unix, e.all_day, e.location, e.description,
		       e.rrule, e.exdates_json, e.recurrence_id, e.is_recurring, e.read_only, e.etag, e.raw_ics, e.status, e.self_response, e.reminder_min, e.organizer, e.attendees_json, e.sequence,
		       e.href, e.recurring_event_id, e.start_tz, e.end_tz, e.recurrence_json`

func recurrenceListJSON(rec []string) string {
	if len(rec) == 0 {
		return ""
	}
	b, _ := json.Marshal(rec)
	return string(b)
}

func (s *Store) UpsertEvent(ctx context.Context, e StoredEvent) error {
	exJSON, _ := json.Marshal(nonNilStrings(e.ExDates))
	if e.Status == "" {
		e.Status = "confirmed"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO calendar_events(
			id, calendar_id, external_id, uid, title, start_iso, end_iso, start_unix, end_unix,
			all_day, location, description, rrule, exdates_json, recurrence_id, is_recurring,
			read_only, etag, raw_ics, status, self_response, reminder_min, organizer, attendees_json, sequence,
			href, recurring_event_id, start_tz, end_tz, recurrence_json
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			external_id=excluded.external_id,
			uid=excluded.uid,
			title=excluded.title,
			start_iso=excluded.start_iso,
			end_iso=excluded.end_iso,
			start_unix=excluded.start_unix,
			end_unix=excluded.end_unix,
			all_day=excluded.all_day,
			location=excluded.location,
			description=excluded.description,
			rrule=excluded.rrule,
			exdates_json=excluded.exdates_json,
			recurrence_id=excluded.recurrence_id,
			is_recurring=excluded.is_recurring,
			read_only=excluded.read_only,
			etag=excluded.etag,
			raw_ics=excluded.raw_ics,
			status=excluded.status,
			self_response=excluded.self_response,
			reminder_min=excluded.reminder_min,
			organizer=excluded.organizer,
			attendees_json=excluded.attendees_json,
			sequence=excluded.sequence,
			href=excluded.href,
			recurring_event_id=excluded.recurring_event_id,
			start_tz=excluded.start_tz,
			end_tz=excluded.end_tz,
			recurrence_json=excluded.recurrence_json`,
		e.ID, e.CalendarID, e.ExternalID, e.UID, e.Title, e.StartISO, e.EndISO, e.StartUnix, e.EndUnix,
		boolInt(e.AllDay), e.Location, e.Description, e.RRule, string(exJSON), e.RecurrenceID,
		boolInt(e.IsRecurring), boolInt(e.ReadOnly), e.ETag, e.RawICS, e.Status, e.SelfResponse, e.ReminderMin, e.Organizer, attendeesJSON(e.Attendees), e.Sequence,
		e.Href, e.RecurringEventID, e.StartTZ, e.EndTZ, recurrenceListJSON(e.Recurrence),
	)
	return err
}

func (s *Store) ReplaceCalendarEvents(ctx context.Context, calendarID string, events []StoredEvent) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_events WHERE calendar_id=?`, calendarID); err != nil {
		return err
	}
	for _, e := range events {
		e.CalendarID = calendarID
		exJSON, _ := json.Marshal(nonNilStrings(e.ExDates))
		if e.Status == "" {
			e.Status = "confirmed"
		}
		_, err := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO calendar_events(
				id, calendar_id, external_id, uid, title, start_iso, end_iso, start_unix, end_unix,
				all_day, location, description, rrule, exdates_json, recurrence_id, is_recurring,
				read_only, etag, raw_ics, status, self_response, reminder_min, organizer, attendees_json, sequence,
				href, recurring_event_id, start_tz, end_tz, recurrence_json
			) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			e.ID, e.CalendarID, e.ExternalID, e.UID, e.Title, e.StartISO, e.EndISO, e.StartUnix, e.EndUnix,
			boolInt(e.AllDay), e.Location, e.Description, e.RRule, string(exJSON), e.RecurrenceID,
			boolInt(e.IsRecurring), boolInt(e.ReadOnly), e.ETag, e.RawICS, e.Status, e.SelfResponse, e.ReminderMin, e.Organizer, attendeesJSON(e.Attendees), e.Sequence,
			e.Href, e.RecurringEventID, e.StartTZ, e.EndTZ, recurrenceListJSON(e.Recurrence),
		)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpdateCalendarResourceMeta propagates the latest CalDAV href, ETag, and raw_ics across all
// sibling rows (master + RECURRENCE-ID overrides) sharing the same CalDAV resource.
func (s *Store) UpdateCalendarResourceMeta(ctx context.Context, calendarID, href, uid, etag, rawICS string) error {
	if href != "" {
		_, err := s.db.ExecContext(ctx,
			`UPDATE calendar_events SET etag=?, raw_ics=?, href=? WHERE calendar_id=? AND (href=? OR (href='' AND uid=? AND uid!=''))`,
			etag, rawICS, href, calendarID, href, uid)
		return err
	}
	if uid != "" {
		_, err := s.db.ExecContext(ctx,
			`UPDATE calendar_events SET etag=?, raw_ics=? WHERE calendar_id=? AND uid=?`,
			etag, rawICS, calendarID, uid)
		return err
	}
	return nil
}

// ReplaceCalendarResourceEvents atomically replaces all cached rows for one CalDAV resource
// (identified by href or uid), e.g. after refetching on 412 Precondition Failed.
func (s *Store) ReplaceCalendarResourceEvents(ctx context.Context, calendarID, href, uid string, events []StoredEvent) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	switch {
	case href != "" && uid != "":
		if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_events WHERE calendar_id=? AND (href=? OR (href='' AND uid=?))`, calendarID, href, uid); err != nil {
			return err
		}
	case href != "":
		if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_events WHERE calendar_id=? AND href=?`, calendarID, href); err != nil {
			return err
		}
	case uid != "":
		if _, err := tx.ExecContext(ctx, `DELETE FROM calendar_events WHERE calendar_id=? AND uid=?`, calendarID, uid); err != nil {
			return err
		}
	}
	for _, e := range events {
		e.CalendarID = calendarID
		exJSON, _ := json.Marshal(nonNilStrings(e.ExDates))
		if e.Status == "" {
			e.Status = "confirmed"
		}
		_, err := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO calendar_events(
				id, calendar_id, external_id, uid, title, start_iso, end_iso, start_unix, end_unix,
				all_day, location, description, rrule, exdates_json, recurrence_id, is_recurring,
				read_only, etag, raw_ics, status, self_response, reminder_min, organizer, attendees_json, sequence,
				href, recurring_event_id, start_tz, end_tz, recurrence_json
			) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			e.ID, e.CalendarID, e.ExternalID, e.UID, e.Title, e.StartISO, e.EndISO, e.StartUnix, e.EndUnix,
			boolInt(e.AllDay), e.Location, e.Description, e.RRule, string(exJSON), e.RecurrenceID,
			boolInt(e.IsRecurring), boolInt(e.ReadOnly), e.ETag, e.RawICS, e.Status, e.SelfResponse, e.ReminderMin, e.Organizer, attendeesJSON(e.Attendees), e.Sequence,
			e.Href, e.RecurringEventID, e.StartTZ, e.EndTZ, recurrenceListJSON(e.Recurrence),
		)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteCalendarResourceEvents removes all cached rows for one CalDAV resource (master + overrides).
func (s *Store) DeleteCalendarResourceEvents(ctx context.Context, calendarID, href, uid, eventID string) error {
	switch {
	case href != "":
		_, err := s.db.ExecContext(ctx, `DELETE FROM calendar_events WHERE calendar_id=? AND (href=? OR id=?)`, calendarID, href, eventID)
		return err
	case uid != "":
		_, err := s.db.ExecContext(ctx, `DELETE FROM calendar_events WHERE calendar_id=? AND (uid=? OR id=?)`, calendarID, uid, eventID)
		return err
	default:
		return s.DeleteEvent(ctx, calendarID, eventID)
	}
}

// DeleteEventAndChildren removes an event and any recurring exception rows whose recurring_event_id
// matches externalID (e.g. when a Google Calendar recurring master series is cancelled).
func (s *Store) DeleteEventAndChildren(ctx context.Context, calendarID, eventID, externalID string) error {
	if externalID != "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM calendar_events WHERE calendar_id=? AND (id=? OR external_id=? OR recurring_event_id=?)`, calendarID, eventID, externalID, externalID)
		return err
	}
	return s.DeleteEvent(ctx, calendarID, eventID)
}

// FindCalendarMasterEvent returns the master (recurrence_id = ”) row for a CalDAV resource.
func (s *Store) FindCalendarMasterEvent(ctx context.Context, calendarID, href, uid string) (StoredEvent, error) {
	if href != "" {
		row := s.readDB().QueryRowContext(ctx, `
			SELECT `+calendarEventSelectCols+`
			FROM calendar_events e LEFT JOIN calendars c ON c.id = e.calendar_id
			WHERE e.calendar_id=? AND e.href=? AND e.recurrence_id='' LIMIT 1`, calendarID, href)
		if ev, err := scanStoredEvent(row); err == nil {
			return ev, nil
		}
	}
	if uid != "" {
		row := s.readDB().QueryRowContext(ctx, `
			SELECT `+calendarEventSelectCols+`
			FROM calendar_events e LEFT JOIN calendars c ON c.id = e.calendar_id
			WHERE e.calendar_id=? AND e.uid=? AND e.recurrence_id='' LIMIT 1`, calendarID, uid)
		return scanStoredEvent(row)
	}
	return StoredEvent{}, sql.ErrNoRows
}

func (s *Store) GetEvent(ctx context.Context, calendarID, eventID string) (StoredEvent, error) {
	row := s.readDB().QueryRowContext(ctx, `
		SELECT `+calendarEventSelectCols+`
		FROM calendar_events e LEFT JOIN calendars c ON c.id = e.calendar_id
		WHERE e.calendar_id=? AND (e.id=? OR e.external_id=?)
		ORDER BY CASE WHEN e.id=? THEN 0 WHEN e.recurrence_id='' THEN 1 ELSE 2 END LIMIT 1`, calendarID, eventID, eventID, eventID)
	return scanStoredEvent(row)
}

func (s *Store) DeleteEvent(ctx context.Context, calendarID, eventID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM calendar_events WHERE calendar_id=? AND (id=? OR external_id=?)`, calendarID, eventID, eventID)
	return err
}

func (s *Store) ListRawEvents(ctx context.Context, calendarIDs []string) ([]StoredEvent, error) {
	return s.listEvents(ctx, calendarEventSelectCols, calendarIDs, "", nil)
}

// calendarEventListCols is calendarEventSelectCols without raw_ics: showing and expanding
// events never needs the original iCalendar text, only writing one back does.
var calendarEventListCols = strings.Replace(calendarEventSelectCols, "e.raw_ics", "''", 1)

// eventWindowSlack widens the SQL pre-filter of ListEventsForWindow, so all-day and floating
// times (stored in UTC, shown in a zone) are never cut off at the window's edges; the exact
// window is applied by ExpandEventsInWindow.
const eventWindowSlack = int64(2 * 24 * 60 * 60)

// ListEventsForWindow returns what ExpandEventsInWindow needs for [start, end] (a zero bound is
// open): the single events overlapping it, every recurring master and every override (they
// bookkeep EXDATEs of their series), and events without a usable start. RawICS is left empty.
func (s *Store) ListEventsForWindow(ctx context.Context, calendarIDs []string, start, end time.Time) ([]StoredEvent, error) {
	var rng []string
	var args []any
	if !end.IsZero() {
		rng = append(rng, "e.start_unix <= ?")
		args = append(args, end.Unix()+eventWindowSlack)
	}
	if !start.IsZero() {
		// end_unix may be missing (<= start_unix): the expansion then assumes a day at most.
		rng = append(rng, "(e.end_unix >= ? OR e.start_unix >= ?)")
		args = append(args, start.Unix()-eventWindowSlack, start.Unix()-eventWindowSlack)
	}
	window := ""
	if len(rng) > 0 {
		window = ` AND ((` + strings.Join(rng, " AND ") + `) OR e.rrule != '' OR e.recurrence_id != '' OR e.start_unix <= 0)`
	}
	return s.listEvents(ctx, calendarEventListCols, calendarIDs, window, args)
}

func (s *Store) listEvents(ctx context.Context, cols string, calendarIDs []string, extraWhere string, extraArgs []any) ([]StoredEvent, error) {
	q := `
		SELECT ` + cols + `
		FROM calendar_events e LEFT JOIN calendars c ON c.id = e.calendar_id
		WHERE (e.status != 'cancelled' OR (e.recurring_event_id != '' AND e.recurrence_id != ''))` + extraWhere
	args := append([]any{}, extraArgs...)
	if len(calendarIDs) > 0 {
		ph := make([]string, len(calendarIDs))
		for i, id := range calendarIDs {
			ph[i] = "?"
			args = append(args, id)
		}
		q += ` AND e.calendar_id IN (` + strings.Join(ph, ",") + `)`
	}
	q += ` ORDER BY e.start_unix ASC`
	rows, err := s.readDB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredEvent
	for rows.Next() {
		ev, err := scanStoredEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// FindEventsByUIDOrMatch finds non-cancelled calendar events matching an invitation's iCal UID,
// or falling back to exact title + start timestamp (±2 min) when UIDs differ across providers.
func (s *Store) FindEventsByUIDOrMatch(ctx context.Context, uid, title string, startUnix int64) ([]StoredEvent, error) {
	uid = strings.TrimSpace(uid)
	if uid != "" {
		rows, err := s.readDB().QueryContext(ctx, `
			SELECT `+calendarEventSelectCols+`
			FROM calendar_events e LEFT JOIN calendars c ON c.id = e.calendar_id
			WHERE e.status != 'cancelled' AND e.uid != '' AND lower(e.uid) = lower(?)`, uid)
		if err != nil {
			return nil, err
		}
		var out []StoredEvent
		for rows.Next() {
			if ev, serr := scanStoredEvent(rows); serr == nil {
				out = append(out, ev)
			}
		}
		_ = rows.Close()
		if len(out) > 0 {
			return out, nil
		}
	}
	title = strings.TrimSpace(title)
	if title == "" || startUnix <= 0 {
		return nil, nil
	}
	rows, err := s.readDB().QueryContext(ctx, `
		SELECT `+calendarEventSelectCols+`
		FROM calendar_events e LEFT JOIN calendars c ON c.id = e.calendar_id
		WHERE e.status != 'cancelled' AND lower(trim(e.title)) = lower(trim(?)) AND abs(e.start_unix - ?) <= 120`, title, startUnix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredEvent
	for rows.Next() {
		if ev, serr := scanStoredEvent(rows); serr == nil {
			out = append(out, ev)
		}
	}
	return out, rows.Err()
}

// SetEventSelfResponse updates the cached attendee response status for a stored calendar event.
func (s *Store) SetEventSelfResponse(ctx context.Context, eventID, status string) {
	eventID = strings.TrimSpace(eventID)
	status = strings.TrimSpace(status)
	if eventID == "" {
		return
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE calendar_events SET self_response=? WHERE id=?`, status, eventID)
}

// SetICSRSVP records the user's RSVP choice ("accepted", "tentative", "declined") for an invite.
func (s *Store) SetICSRSVP(ctx context.Context, uid, msgID, status string) {
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		return
	}
	if u := strings.ToLower(strings.TrimSpace(uid)); u != "" {
		_, _ = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO kv_meta(k, v) VALUES(?, ?)`, "ics_rsvp:"+u, status)
	}
	if m := strings.TrimSpace(msgID); m != "" {
		_, _ = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO kv_meta(k, v) VALUES(?, ?)`, "ics_rsvp_msg:"+m, status)
	}
}

// GetICSRSVP returns a previously recorded RSVP status ("accepted", "tentative", "declined") or "".
func (s *Store) GetICSRSVP(ctx context.Context, uid, msgID string) string {
	var v string
	if u := strings.ToLower(strings.TrimSpace(uid)); u != "" {
		if err := s.readDB().QueryRowContext(ctx, `SELECT v FROM kv_meta WHERE k=?`, "ics_rsvp:"+u).Scan(&v); err == nil && v != "" {
			return v
		}
	}
	if m := strings.TrimSpace(msgID); m != "" {
		if err := s.readDB().QueryRowContext(ctx, `SELECT v FROM kv_meta WHERE k=?`, "ics_rsvp_msg:"+m).Scan(&v); err == nil && v != "" {
			return v
		}
	}
	return ""
}

// attendeesJSON is the attendees_json column of an event ("" for none).
func attendeesJSON(atts []backend.EventAttendee) string {
	if len(atts) == 0 {
		return ""
	}
	b, _ := json.Marshal(atts)
	return string(b)
}

func scanStoredEvent(row interface{ Scan(dest ...any) error }) (StoredEvent, error) {
	var e StoredEvent
	var exJSON, attJSON, recJSON string
	var allDay, isRec, ro int
	err := row.Scan(
		&e.ID, &e.CalendarID, &e.CalendarName, &e.ExternalID, &e.UID, &e.Title,
		&e.StartISO, &e.EndISO, &e.StartUnix, &e.EndUnix, &allDay, &e.Location, &e.Description,
		&e.RRule, &exJSON, &e.RecurrenceID, &isRec, &ro, &e.ETag, &e.RawICS, &e.Status, &e.SelfResponse, &e.ReminderMin,
		&e.Organizer, &attJSON, &e.Sequence,
		&e.Href, &e.RecurringEventID, &e.StartTZ, &e.EndTZ, &recJSON,
	)
	if err != nil {
		return StoredEvent{}, err
	}
	e.AllDay = allDay != 0
	e.IsRecurring = isRec != 0
	e.ReadOnly = ro != 0
	_ = json.Unmarshal([]byte(exJSON), &e.ExDates)
	if attJSON != "" {
		_ = json.Unmarshal([]byte(attJSON), &e.Attendees)
	}
	if recJSON != "" {
		_ = json.Unmarshal([]byte(recJSON), &e.Recurrence)
	}
	return e, nil
}
