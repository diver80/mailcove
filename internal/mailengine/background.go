package mailengine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// Mail while the app is not open (phones): the system wakes the app now and then, it syncs the
// inboxes and reports what arrived since the user last had the app open. "Arrived" is tracked
// per inbox by IMAP UID (a watermark in kv_meta): UIDs grow with every mail the server takes in,
// so older mails fetched later (backfill) never count as new, while mails moved into the inbox
// do.

// SyncInboxes syncs the INBOX of every enabled account in parallel.
func (e *Engine) SyncInboxes(ctx context.Context) error {
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	for _, a := range e.loadConfig().Direct.Accounts {
		if !a.Enabled {
			continue
		}
		accID := a.ID
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.SyncAccount(ctx, accID, true); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return firstErr
}

// SyncBackgroundExtras flushes any queued Outbox emails and refreshes calendars during WorkManager wakes.
func (e *Engine) SyncBackgroundExtras(ctx context.Context) {
	_, _ = e.FlushOutbox(ctx)
	_ = e.FlushActions(ctx, "", false)
	_ = e.SyncCalendarsNow(ctx)
}

// MaxNewInboxMail bounds the mails one wake-up reports.
const MaxNewInboxMail = 50

// TakeNewInboxMail returns the unread INBOX mails stored since the last call or MarkInboxSeen,
// newest first, and moves the watermark past them. An inbox without a watermark gets one and
// reports nothing, so a first run does not announce the whole mailbox.
// Accounts marked Quiet still advance their inbox watermark cleanly (so un-quieting later never
// floods old notifications) but their mails are omitted from the returned slice.
// In their quiet hours, accounts keep their watermark instead: the first call afterwards returns
// what arrived meanwhile and is still unread.
func (e *Engine) TakeNewInboxMail(ctx context.Context) ([]StoredMessage, error) {
	hours, now := e.loadConfig().App.QuietHours, time.Now()
	return e.store.takeNewInboxMailExcluding(ctx, true, e.quietAccountIDs(), func(accountID string) bool {
		return hours.ActiveFor(accountID, now)
	})
}

// MarkInboxSeen moves every inbox's watermark past what is stored: the user has the app open
// and saw new mail there.
func (e *Engine) MarkInboxSeen(ctx context.Context) error {
	_, err := e.store.takeNewInboxMailExcluding(ctx, false, nil, nil)
	return err
}

// StillUnread returns which of the mails exist and are unread.
func (e *Engine) StillUnread(ctx context.Context, ids []string) (map[string]bool, error) {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		m, err := e.store.GetMessageHeader(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if f, ok := e.store.FindFolderByIDOrPath(ctx, m.AccountID, m.FolderPath); ok && f.Type != "inbox" && (m.ID != id || m.UID >= localUIDs) {
			continue // archived meanwhile
		}
		if !m.Read {
			out[id] = true
		}
	}
	return out, nil
}

func (e *Engine) quietAccountIDs() map[string]bool {
	cfg := e.loadConfig()
	var quiet map[string]bool
	for _, a := range cfg.Direct.Accounts {
		if a.Quiet && a.ID != "" {
			if quiet == nil {
				quiet = make(map[string]bool)
			}
			quiet[a.ID] = true
		}
	}
	return quiet
}

func (s *Store) takeNewInboxMail(ctx context.Context, collect bool) ([]StoredMessage, error) {
	return s.takeNewInboxMailExcluding(ctx, collect, nil, nil)
}

// hold (may be nil) names accounts whose watermark stays where it is for now.
func (s *Store) takeNewInboxMailExcluding(ctx context.Context, collect bool, quietAccounts map[string]bool, hold func(accountID string) bool) ([]StoredMessage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.id, f.account_id, f.uid_validity, COALESCE(MAX(m.uid), 0) FROM folders f
		LEFT JOIN messages m ON m.folder_id = f.id AND m.uid < ? WHERE f.type = 'inbox' GROUP BY f.id`, int64(localUIDs))
	if err != nil {
		return nil, err
	}
	type inbox struct {
		id          string
		accountID   string
		uidValidity int64
		maxUID      int64
	}
	var inboxes []inbox
	for rows.Next() {
		var in inbox
		if err := rows.Scan(&in.id, &in.accountID, &in.uidValidity, &in.maxUID); err != nil {
			_ = rows.Close()
			return nil, err
		}
		inboxes = append(inboxes, in)
	}
	_ = rows.Close()

	var out []StoredMessage
	for _, in := range inboxes {
		key := "notified_uid:" + in.id
		var raw string
		err := s.db.QueryRowContext(ctx, `SELECT v FROM kv_meta WHERE k=?`, key).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		validity, mark := parseInboxWatermark(raw)
		if raw != "" && ((validity != 0 && in.uidValidity != 0 && validity != in.uidValidity) || in.maxUID < mark) {
			// UIDVALIDITY changed (the server renumbered the mailbox, its UIDs start small
			// again) or the newest mails are gone: the old mark would hide new mail for good.
			// Restart from what is stored now, like a first run.
			raw = ""
		}
		if raw != "" && hold != nil && !quietAccounts[in.accountID] && hold(in.accountID) {
			continue
		}
		if collect && !quietAccounts[in.accountID] && raw != "" && in.maxUID > mark && len(out) < MaxNewInboxMail {
			msgRows, err := s.db.QueryContext(ctx, `
				SELECT id, account_id, folder_id, folder_path, uid, message_id, thread_id, in_reply_to, references_hdr,
				       subject, from_addr, to_json, cc_json, date_iso, date_unix, read, flagged, size,
				       '', '', body_fetched, '[]', '{}', NULL, has_ics, '', snippet, snoozed_until
				FROM messages m WHERE folder_id=? AND uid>? AND uid<? AND read=0 AND NOT `+inMutedThread+` ORDER BY uid DESC LIMIT ?`,
				in.id, mark, int64(localUIDs), MaxNewInboxMail-len(out))
			if err != nil {
				return nil, err
			}
			for msgRows.Next() {
				m, err := scanStoredMessage(msgRows)
				if err != nil {
					_ = msgRows.Close()
					return nil, err
				}
				out = append(out, m)
			}
			_ = msgRows.Close()
		}
		// Here maxUID >= mark (or raw is ""): move the mark up and keep the validity with it.
		v := in.uidValidity
		if v == 0 && raw != "" {
			v = validity
		}
		if next := formatInboxWatermark(v, in.maxUID); next != raw {
			if _, err := s.db.ExecContext(ctx, `INSERT INTO kv_meta(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`,
				key, next); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// The new-mail watermark is "<uidvalidity>:<uid>"; a bare "<uid>" (older builds) has an unknown
// validity (0).
func formatInboxWatermark(uidValidity, uid int64) string {
	return strconv.FormatInt(uidValidity, 10) + ":" + strconv.FormatInt(uid, 10)
}

func parseInboxWatermark(raw string) (uidValidity, uid int64) {
	if v, u, ok := strings.Cut(raw, ":"); ok {
		uidValidity, _ = strconv.ParseInt(v, 10, 64)
		uid, _ = strconv.ParseInt(u, 10, 64)
		return uidValidity, uid
	}
	uid, _ = strconv.ParseInt(raw, 10, 64)
	return 0, uid
}

// Calendar reminders while the app is not open: the same wake-up reports the events about to
// start. Which occurrences were reminded of – by the wake-up or by the open app – is kept in
// kv_meta, so neither reminds of one twice.

const remindedEventsKey = "reminded_events"

// reminderHorizon is how far ahead events are expanded for reminders: the longest reminder
// (cleanReminderMinutes) and a day.
const reminderHorizon = 8 * 24 * time.Hour

// EventReminderKey names one occurrence of an event in the reminded set.
func EventReminderKey(ev backend.CalendarEvent) string {
	return ev.ID + "|" + ev.RecurrenceID + "|" + ev.Start
}

// RemindedEvents returns the keys (EventReminderKey) of the occurrences reminded of already.
func (e *Engine) RemindedEvents(ctx context.Context) (map[string]bool, error) {
	e.store.remindMu.Lock()
	defer e.store.remindMu.Unlock()
	set, err := e.store.remindedEvents(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(set))
	for k := range set {
		out[k] = true
	}
	return out, nil
}

// MarkEventsReminded records occurrences the open app reminded of.
func (e *Engine) MarkEventsReminded(ctx context.Context, evs []backend.CalendarEvent) error {
	if len(evs) == 0 {
		return nil
	}
	e.store.remindMu.Lock()
	defer e.store.remindMu.Unlock()
	set, err := e.store.remindedEvents(ctx)
	if err != nil {
		return err
	}
	for _, ev := range evs {
		set[EventReminderKey(ev)] = parseFlexibleEventTime(ev.Start, 0).Unix()
	}
	return e.store.saveRemindedEvents(ctx, set, time.Now())
}

// TakeDueEventReminders returns the timed events starting after now whose reminder is due by
// now+within – within being the time to the next wake-up, so a reminder never falls between two
// – that were not reminded of yet, and records them. Events with the reminder off, declined and
// all-day events and those of skipCalendars are left out; events without a reminder of their
// own use the default of the settings.
func (e *Engine) TakeDueEventReminders(ctx context.Context, now time.Time, within time.Duration, skipCalendars []string) ([]backend.CalendarEvent, error) {
	raw, err := e.store.ListEventsForWindow(ctx, nil, now, now.Add(reminderHorizon))
	if err != nil {
		return nil, err
	}
	skip := make(map[string]bool, len(skipCalendars))
	for _, id := range skipCalendars {
		skip[id] = true
	}
	e.store.remindMu.Lock()
	defer e.store.remindMu.Unlock()
	set, err := e.store.remindedEvents(ctx)
	if err != nil {
		return nil, err
	}
	defaultMin := e.loadConfig().App.EffectiveEventReminderMinutes()
	var due []backend.CalendarEvent
	expanded := ExpandEventsInWindow(raw, now, now.Add(reminderHorizon), 0)
	e.fillOwnResponseStatus(expanded)
	for _, ev := range expanded {
		if ev.AllDay || ev.ID == "" || skip[ev.CalendarID] {
			continue
		}
		lead, ok := ev.ReminderLead(defaultMin)
		if !ok {
			continue
		}
		start := parseFlexibleEventTime(ev.Start, 0)
		until := start.Sub(now)
		key := EventReminderKey(ev)
		if until <= 0 || until > lead+within || set[key] != 0 {
			continue
		}
		set[key] = start.Unix()
		due = append(due, ev)
	}
	if len(due) == 0 {
		return nil, nil
	}
	if err := e.store.saveRemindedEvents(ctx, set, now); err != nil {
		return nil, err
	}
	return due, nil
}

// remindedEvents reads the reminded set: key → start (unix), for dropping past ones.
func (s *Store) remindedEvents(ctx context.Context) (map[string]int64, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT v FROM kv_meta WHERE k=?`, remindedEventsKey).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	set := map[string]int64{}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &set)
	}
	return set, nil
}

// saveRemindedEvents stores the set without occurrences that started over two days ago.
func (s *Store) saveRemindedEvents(ctx context.Context, set map[string]int64, now time.Time) error {
	cutoff := now.Add(-48 * time.Hour).Unix()
	for k, start := range set {
		if start < cutoff {
			delete(set, k)
		}
	}
	b, err := json.Marshal(set)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO kv_meta(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, remindedEventsKey, string(b))
	return err
}

// backgroundRunKey holds the last background wake-up (phones): when it ran and how it ended.
const backgroundRunKey = "background_run"

// BackgroundRun is the last background wake-up: when it ran and its error ("" when it went fine).
type BackgroundRun struct {
	At    time.Time `json:"at"`
	Error string    `json:"error,omitempty"`
}

// RecordBackgroundRun remembers a background wake-up, so the settings can show whether the system
// still runs them.
func (e *Engine) RecordBackgroundRun(ctx context.Context, at time.Time, runErr error) error {
	run := BackgroundRun{At: at.UTC()}
	if runErr != nil {
		run.Error = runErr.Error()
	}
	b, err := json.Marshal(run)
	if err != nil {
		return err
	}
	_, err = e.store.db.ExecContext(ctx, `INSERT OR REPLACE INTO kv_meta(k, v) VALUES(?, ?)`, backgroundRunKey, string(b))
	return err
}

// LastBackgroundRun returns the last background wake-up; ok is false when there was none yet.
func (e *Engine) LastBackgroundRun(ctx context.Context) (run BackgroundRun, ok bool, err error) {
	var v string
	switch err = e.store.readDB().QueryRowContext(ctx, `SELECT v FROM kv_meta WHERE k=?`, backgroundRunKey).Scan(&v); {
	case errors.Is(err, sql.ErrNoRows):
		return run, false, nil
	case err != nil:
		return run, false, err
	}
	if err := json.Unmarshal([]byte(v), &run); err != nil {
		return run, false, err
	}
	return run, true, nil
}
