package mailengine

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/androidpim"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/events"
)

type fakeAndroidPIM struct {
	supported bool
	perm      androidpim.PermissionStatus
	grantOnRq androidpim.PermissionStatus
	reqCalls  int
	snap      androidpim.CalendarSnapshot
	contacts  []androidpim.Contact
	listErr   error // the lists fail with it although the permission stands
}

func (f *fakeAndroidPIM) Supported() bool { return f.supported }

func (f *fakeAndroidPIM) Status(context.Context) (androidpim.PermissionStatus, error) {
	return f.perm, nil
}

func (f *fakeAndroidPIM) RequestPermissions(_ context.Context, contacts, calendars bool) (androidpim.PermissionStatus, error) {
	f.reqCalls++
	if contacts && f.grantOnRq.Contacts {
		f.perm.Contacts = true
	}
	if calendars && f.grantOnRq.Calendars {
		f.perm.Calendars = true
	}
	return f.perm, nil
}

func (f *fakeAndroidPIM) ListCalendarsAndEvents(context.Context, time.Time, time.Time) (androidpim.CalendarSnapshot, error) {
	if !f.perm.Calendars {
		return androidpim.CalendarSnapshot{}, androidpim.ErrPermissionDenied
	}
	if f.listErr != nil {
		return androidpim.CalendarSnapshot{}, f.listErr
	}
	return f.snap, nil
}

func (f *fakeAndroidPIM) ListContacts(context.Context) ([]androidpim.Contact, error) {
	if !f.perm.Contacts {
		return nil, androidpim.ErrPermissionDenied
	}
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.contacts, nil
}

func (f *fakeAndroidPIM) OpenSettings(context.Context) error { return nil }

func newAndroidPIMTestEngine(t *testing.T) (*Engine, *config.Config) {
	t.Helper()
	cfg := config.Default()
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "mailcove.db"),
		Events:       events.NewHub(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(c config.Config) error { cfg = c; return nil },
	})
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng, &cfg
}

func TestAndroidPIMCalendarsSyncAndDisable(t *testing.T) {
	eng, cfg := newAndroidPIMTestEngine(t)
	now := time.Now().UTC().Truncate(time.Hour)
	allDayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	fake := &fakeAndroidPIM{
		supported: true,
		grantOnRq: androidpim.PermissionStatus{Calendars: true},
		snap: androidpim.CalendarSnapshot{
			Calendars: []androidpim.Calendar{
				{ID: "1", Name: "Work", AccountName: "work@example.org", Color: "#00aa88"},
				{ID: "2", Name: "Birthdays", Color: "invalid"},
			},
			Events: []androidpim.Event{
				{
					EventID:      "ev1",
					CalendarID:   "1",
					Title:        "Standup",
					StartMs:      now.Add(2 * time.Hour).UnixMilli(),
					EndMs:        now.Add(3 * time.Hour).UnixMilli(),
					Location:     "Room 4",
					Status:       "confirmed",
					SelfResponse: "accepted",
					Recurring:    true,
				},
				{
					EventID:    "ev2",
					CalendarID: "2",
					Title:      "Alex Birthday",
					StartMs:    allDayStart.UnixMilli(),
					EndMs:      allDayStart.AddDate(0, 0, 1).UnixMilli(),
					AllDay:     true,
				},
			},
		},
	}
	eng.SetAndroidPIMProvider(fake)

	ctx := context.Background()
	n, err := eng.SetAndroidCalendarsEnabled(ctx, true)
	if err != nil {
		t.Fatalf("enable calendars: %v", err)
	}
	if n != 2 || fake.reqCalls != 1 || !cfg.Direct.AndroidCalendarsEnabled {
		t.Fatalf("n=%d reqCalls=%d enabled=%v", n, fake.reqCalls, cfg.Direct.AndroidCalendarsEnabled)
	}

	st := eng.AndroidPIMStatus(ctx)
	if !st.Supported || !st.CalendarsEnabled || !st.CalendarPermission || st.CalendarCount != 2 {
		t.Fatalf("status = %+v", st)
	}

	cals, err := eng.store.ListCalendars(ctx)
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	var androidCals []StoredCalendar
	for _, c := range cals {
		if c.Source == androidCalendarSource {
			androidCals = append(androidCals, c)
			if !c.ReadOnly {
				t.Fatalf("android calendar %q must be read-only", c.ID)
			}
		}
	}
	if len(androidCals) != 2 {
		t.Fatalf("got %d android calendars, want 2", len(androidCals))
	}

	// Remove calendar 2 on Android and re-sync: stale calendar must be pruned.
	fake.snap.Calendars = fake.snap.Calendars[:1]
	fake.snap.Events = fake.snap.Events[:1]
	if n, err := eng.SyncAndroidCalendars(ctx); err != nil || n != 1 {
		t.Fatalf("re-sync: n=%d err=%v", n, err)
	}
	if st := eng.AndroidPIMStatus(ctx); st.CalendarCount != 1 {
		t.Fatalf("stale calendar not pruned: %+v", st)
	}

	// A provider that fails with "denied" while Android still grants the permission loses nothing.
	fake.listErr = androidpim.ErrPermissionDenied
	if _, err := eng.SyncAndroidCalendars(ctx); !errors.Is(err, androidpim.ErrPermissionDenied) {
		t.Fatalf("want the provider's error, got %v", err)
	}
	if st := eng.AndroidPIMStatus(ctx); st.CalendarCount != 1 {
		t.Fatalf("calendars dropped although the permission stands: %+v", st)
	}
	fake.listErr = nil

	// Disabling removes all Android calendars and events.
	if _, err := eng.SetAndroidCalendarsEnabled(ctx, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if st := eng.AndroidPIMStatus(ctx); st.CalendarsEnabled || st.CalendarCount != 0 {
		t.Fatalf("after disable: %+v", st)
	}
}

func TestAndroidPIMContactsSyncReadOnlyAndPermissionDenied(t *testing.T) {
	eng, cfg := newAndroidPIMTestEngine(t)
	fake := &fakeAndroidPIM{
		supported: true,
		grantOnRq: androidpim.PermissionStatus{Contacts: false},
	}
	eng.SetAndroidPIMProvider(fake)

	ctx := context.Background()
	if _, err := eng.SetAndroidContactsEnabled(ctx, true); !errors.Is(err, androidpim.ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied, got %v", err)
	}
	if cfg.Direct.AndroidContactsEnabled {
		t.Fatal("must not enable contacts when permission is denied")
	}

	// Now grant permission and sync two contacts.
	fake.grantOnRq.Contacts = true
	fake.contacts = []androidpim.Contact{
		{ID: "10", DisplayName: "Ada Lovelace", FirstName: "Ada", LastName: "Lovelace", Email: "ada@example.org", Mobile: "+491234"},
		{ID: "11", DisplayName: "Grace Hopper", Email: "grace@example.org", Company: "Navy"},
	}
	n, err := eng.SetAndroidContactsEnabled(ctx, true)
	if err != nil || n != 2 {
		t.Fatalf("enable contacts: n=%d err=%v", n, err)
	}
	list, err := eng.ListContacts(ctx, "Ada")
	if err != nil || len(list) != 1 || list[0].Email != "ada@example.org" {
		t.Fatalf("ListContacts(Ada) = %+v, err=%v", list, err)
	}

	// Android device contacts are strictly read-only.
	if _, err := eng.SaveContact(ctx, list[0]); err == nil {
		t.Fatal("expected SaveContact to reject read-only Android contact")
	}
	if err := eng.DeleteContact(ctx, list[0].ID); err == nil {
		t.Fatal("expected DeleteContact to reject read-only Android contact")
	}

	// Removing Grace on Android prunes her on re-sync.
	fake.contacts = fake.contacts[:1]
	if n, err := eng.SyncAndroidContacts(ctx); err != nil || n != 1 {
		t.Fatalf("re-sync contacts: n=%d err=%v", n, err)
	}
	if st := eng.AndroidPIMStatus(ctx); st.ContactCount != 1 {
		t.Fatalf("expected 1 contact after prune, got %+v", st)
	}

	// A provider that fails with "denied" while Android still grants the permission loses nothing.
	fake.listErr = androidpim.ErrPermissionDenied
	if _, err := eng.SyncAndroidContacts(ctx); !errors.Is(err, androidpim.ErrPermissionDenied) {
		t.Fatalf("want the provider's error, got %v", err)
	}
	if st := eng.AndroidPIMStatus(ctx); st.ContactCount != 1 {
		t.Fatalf("contacts dropped although the permission stands: %+v", st)
	}
	fake.listErr = nil

	// Disabling wipes all cached Android contacts.
	if _, err := eng.SetAndroidContactsEnabled(ctx, false); err != nil {
		t.Fatalf("disable contacts: %v", err)
	}
	if st := eng.AndroidPIMStatus(ctx); st.ContactsEnabled || st.ContactCount != 0 {
		t.Fatalf("after disable: %+v", st)
	}
}

// blockingPIM holds a contact read until release is closed.
type blockingPIM struct {
	*fakeAndroidPIM
	reading, release chan struct{}
}

func (b *blockingPIM) ListContacts(ctx context.Context) ([]androidpim.Contact, error) {
	close(b.reading)
	<-b.release
	return b.fakeAndroidPIM.ListContacts(ctx)
}

// Switching the contacts off while a sync runs must not leave them behind, and no later sync may
// bring them back.
func TestAndroidContactsStayGoneWhenDisabledDuringSync(t *testing.T) {
	eng, cfg := newAndroidPIMTestEngine(t)
	fake := &fakeAndroidPIM{supported: true, perm: androidpim.PermissionStatus{Contacts: true},
		contacts: []androidpim.Contact{{ID: "10", DisplayName: "Ada Lovelace"}}}
	b := &blockingPIM{fake, make(chan struct{}), make(chan struct{})}
	eng.SetAndroidPIMProvider(b)
	cfg.Direct.AndroidContactsEnabled = true
	ctx := context.Background()

	synced := make(chan error, 1)
	go func() { _, err := eng.SyncAndroidContacts(ctx); synced <- err }()
	<-b.reading
	disabled := make(chan error, 1)
	go func() { _, err := eng.SetAndroidContactsEnabled(ctx, false); disabled <- err }()
	select {
	case <-disabled:
		t.Fatal("switched off before the running sync ended")
	case <-time.After(50 * time.Millisecond):
	}
	close(b.release)
	if err := <-synced; err != nil {
		t.Fatal(err)
	}
	if err := <-disabled; err != nil {
		t.Fatal(err)
	}
	eng.SetAndroidPIMProvider(fake)
	if n, err := eng.SyncAndroidContacts(ctx); n != 0 || err != nil {
		t.Fatalf("sync while off: n=%d err=%v", n, err)
	}
	if st := eng.AndroidPIMStatus(ctx); st.ContactCount != 0 {
		t.Fatalf("contacts are back: %+v", st)
	}
}

func TestAndroidContactsRejectUpsertAndKeepPhoneOnly(t *testing.T) {
	eng, cfg := newAndroidPIMTestEngine(t)
	fake := &fakeAndroidPIM{supported: true, perm: androidpim.PermissionStatus{Contacts: true},
		contacts: []androidpim.Contact{{ID: "7", Mobile: "+491234"}, {ID: "8", DisplayName: "Ada Lovelace", Email: "ada@example.org"}}}
	eng.SetAndroidPIMProvider(fake)
	cfg.Direct.AndroidContactsEnabled = true
	ctx := context.Background()
	if n, err := eng.SyncAndroidContacts(ctx); n != 2 || err != nil {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if _, err := eng.Call(ctx, "contacts.upsert", map[string]any{"contactId": androidContactIDPrefix + "8", "mode": "enrich",
		"contact": map[string]any{"phone": "+4999"}}); !errors.Is(err, errAndroidContactReadOnly) {
		t.Fatalf("upsert into a device contact: %v", err)
	}
	if c, err := eng.store.GetContact(ctx, androidContactIDPrefix+"8"); err != nil || c.Phone != "" {
		t.Fatalf("device contact changed: %+v %v", c, err)
	}
}

func TestAndroidEventsHaveNoOwnReminder(t *testing.T) {
	if ev := androidEventToStored("android-cal-1", androidpim.Event{EventID: "1", StartMs: 1000}); ev.ReminderMin != ReminderNone {
		t.Fatalf("reminder %d: the phone reminds already", ev.ReminderMin)
	}
}

// The permission is taken back in Android's settings: what was copied does not stay behind.
func TestAndroidDataGoesWhenThePermissionIsRevoked(t *testing.T) {
	eng, _ := newAndroidPIMTestEngine(t)
	fake := &fakeAndroidPIM{
		supported: true,
		grantOnRq: androidpim.PermissionStatus{Calendars: true, Contacts: true},
		snap:      androidpim.CalendarSnapshot{Calendars: []androidpim.Calendar{{ID: "1", Name: "Work"}}},
		contacts:  []androidpim.Contact{{ID: "1", DisplayName: "Ada Lovelace", Email: "ada@example.org"}},
	}
	eng.SetAndroidPIMProvider(fake)
	ctx := context.Background()
	if _, err := eng.SetAndroidCalendarsEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.SetAndroidContactsEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if st := eng.AndroidPIMStatus(ctx); st.CalendarCount != 1 || st.ContactCount != 1 {
		t.Fatalf("before: %+v", st)
	}
	fake.perm = androidpim.PermissionStatus{}
	if _, err := eng.SyncAndroidCalendars(ctx); !errors.Is(err, androidpim.ErrPermissionDenied) {
		t.Fatalf("calendars: %v", err)
	}
	if _, err := eng.SyncAndroidContacts(ctx); !errors.Is(err, androidpim.ErrPermissionDenied) {
		t.Fatalf("contacts: %v", err)
	}
	if st := eng.AndroidPIMStatus(ctx); st.CalendarCount != 0 || st.ContactCount != 0 {
		t.Fatalf("copies stayed after the permission was gone: %+v", st)
	}
}
