package mailengine

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

func FuzzParseAndExpandICS(f *testing.F) {
	f.Add("BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART:00000101\n000000000000:0\nRRULE:FREQ=WEEKLY;COUNT=0\nEND:VEVENT\nEND:VCALENDAR")
	f.Add("BEGIN:VCALENDAR\nVERSION:2.0\nBEGIN:VEVENT\nUID:u1\nDTSTART;TZID=Europe/Berlin:20270104T100000\nDTEND;TZID=Europe/Berlin:20270104T110000\nRRULE:FREQ=WEEKLY;COUNT=5\nSUMMARY:Weekly\nEND:VEVENT\nEND:VCALENDAR")
	f.Add("BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART:20270104T100000Z\nRRULE:FREQ=DAILY;INTERVAL=0;COUNT=-1\nEND:VEVENT\nEND:VCALENDAR")
	f.Add("BEGIN:VCALENDAR\nBEGIN:VTIMEZONE\nTZID:Bad\nBEGIN:STANDARD\nDTSTART:00000101T000000\nTZOFFSETFROM:+0100\nTZOFFSETTO:+0100\nRRULE:FREQ=WEEKLY;COUNT=0\nEND:STANDARD\nEND:VTIMEZONE\nBEGIN:VEVENT\nDTSTART;TZID=Bad:20270101T100000\nEND:VEVENT\nEND:VCALENDAR")

	f.Fuzz(func(t *testing.T, raw string) {
		evs, _ := ParseICS("fuzz-cal", "Fuzz", false, strings.NewReader(raw))
		winStart := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
		winEnd := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
		_ = ExpandEventsInWindow(evs, winStart, winEnd, 50)
		for _, ev := range evs {
			ev.RawICS = raw
			_ = patchEventInICS(raw, "Fuzz", ev)
		}
	})
}

func TestMalformedRRuleAndYear0000NeverCrash(t *testing.T) {
	crashICS := "BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART:00000101\n000000000000:0\nRRULE:FREQ=WEEKLY;COUNT=0\nEND:VEVENT\nEND:VCALENDAR"
	evs, err := ParseICS("cal-1", "Cal", false, strings.NewReader(crashICS))
	if err != nil {
		t.Fatalf("ParseICS unexpected error: %v", err)
	}
	if len(evs) != 0 {
		t.Fatalf("expected year-0000 DTSTART event to be rejected, got %+v", evs)
	}

	// Valid DTSTART with invalid COUNT=0 must strip the invalid RRULE instead of crashing expansion.
	countZeroICS := "BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:bad-count\nDTSTART:20270104T100000Z\nDTEND:20270104T110000Z\nRRULE:FREQ=WEEKLY;COUNT=0\nSUMMARY:Bad Count\nEND:VEVENT\nEND:VCALENDAR"
	evs2, err := ParseICS("cal-1", "Cal", false, strings.NewReader(countZeroICS))
	if err != nil {
		t.Fatalf("ParseICS count=0: %v", err)
	}
	if len(evs2) != 1 || evs2[0].RRule != "" {
		t.Fatalf("expected invalid COUNT=0 RRULE to be stripped, got %+v", evs2)
	}

	// Even if a corrupted row already exists in SQLite (e.g. upgraded DB), ExpandEventsInWindow
	// and TakeDueEventReminders must never panic and must still process valid sibling events.
	cfg := config.Default()
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "corrupt_rrule.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(n config.Config) error { cfg = n; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	ctx := context.Background()

	now := time.Now().Truncate(time.Minute)
	badEv := StoredEvent{
		ID:          LocalCalendarID + "::bad-year-0",
		CalendarID:  LocalCalendarID,
		ExternalID:  "bad-year-0",
		UID:         "bad-year-0",
		Title:       "Corrupted Legacy Event",
		StartISO:    "0000-01-01",
		EndISO:      "0000-01-02",
		AllDay:      true,
		RRule:       "FREQ=WEEKLY;COUNT=0",
		IsRecurring: true,
		Status:      "confirmed",
	}
	goodStart := now.Add(10 * time.Minute)
	goodEv := StoredEvent{
		ID:          LocalCalendarID + "::good-1",
		CalendarID:  LocalCalendarID,
		ExternalID:  "good-1",
		UID:         "good-1",
		Title:       "Valid Reminder Event",
		StartISO:    goodStart.Format(time.RFC3339),
		EndISO:      goodStart.Add(time.Hour).Format(time.RFC3339),
		StartUnix:   goodStart.Unix(),
		EndUnix:     goodStart.Add(time.Hour).Unix(),
		ReminderMin: 15,
		Status:      "confirmed",
	}
	if err := eng.store.UpsertEvent(ctx, badEv); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.UpsertEvent(ctx, goodEv); err != nil {
		t.Fatal(err)
	}

	raw, err := eng.store.ListRawEvents(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	expanded := ExpandEventsInWindow(raw, now.Add(-time.Hour), now.Add(24*time.Hour), 50)
	if len(expanded) != 1 || expanded[0].Title != "Valid Reminder Event" {
		t.Fatalf("expected valid sibling event to survive bad RRULE row, got %+v", expanded)
	}

	due, err := eng.TakeDueEventReminders(ctx, now, 5*time.Minute, nil)
	if err != nil {
		t.Fatalf("TakeDueEventReminders: %v", err)
	}
	if len(due) != 1 || due[0].Title != "Valid Reminder Event" {
		t.Fatalf("expected valid reminder despite bad legacy event, got %+v", due)
	}
}
