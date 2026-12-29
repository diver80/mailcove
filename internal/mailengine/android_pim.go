package mailengine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/androidpim"
	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

const (
	androidCalendarSource  = "android"
	androidCalendarPrefix  = "android-cal-"
	androidEventPrefix     = "android-ev-"
	androidContactIDPrefix = "android-contact-"

	// AndroidAddressBookID is the read-only book of the device's contacts.
	AndroidAddressBookID = "android-device"

	androidSyncTimeout = time.Minute
)

// errAndroidContactReadOnly: device contacts are changed in the phone's own contacts app.
var errAndroidContactReadOnly = errors.New("device_contact_read_only: contacts of the Android device are read-only")

func isAndroidContact(id, bookID string) bool {
	return bookID == AndroidAddressBookID || strings.HasPrefix(id, androidContactIDPrefix)
}

// AndroidPIMStatus describes the Android device calendar/contacts sync state.
type AndroidPIMStatus struct {
	Supported          bool
	CalendarsEnabled   bool
	ContactsEnabled    bool
	CalendarPermission bool
	ContactsPermission bool
	CalendarCount      int
	ContactCount       int
}

func (e *Engine) androidPIM() androidpim.Provider {
	e.androidPIMMu.RLock()
	p := e.androidPIMProv
	e.androidPIMMu.RUnlock()
	if p != nil {
		return p
	}
	return androidpim.Default()
}

// SetAndroidPIMProvider overrides the Android PIM provider (for tests).
func (e *Engine) SetAndroidPIMProvider(p androidpim.Provider) {
	e.androidPIMMu.Lock()
	e.androidPIMProv = p
	e.androidPIMMu.Unlock()
}

// AndroidPIMStatus returns current enablement, permission and cached item counts for Android PIM.
func (e *Engine) AndroidPIMStatus(ctx context.Context) AndroidPIMStatus {
	p := e.androidPIM()
	cfg := e.loadConfig()
	st := AndroidPIMStatus{
		Supported:        p.Supported(),
		CalendarsEnabled: cfg.Direct.AndroidCalendarsEnabled,
		ContactsEnabled:  cfg.Direct.AndroidContactsEnabled,
	}
	if !st.Supported {
		return st
	}
	if perm, err := p.Status(ctx); err == nil {
		st.CalendarPermission = perm.Calendars
		st.ContactsPermission = perm.Contacts
	}
	if cals, err := e.store.ListCalendars(ctx); err == nil {
		for _, c := range cals {
			if c.Source == androidCalendarSource {
				st.CalendarCount++
			}
		}
	}
	if all, err := e.store.ListAllContacts(ctx); err == nil {
		for _, c := range all {
			if c.AddressBookID == AndroidAddressBookID {
				st.ContactCount++
			}
		}
	}
	return st
}

// OpenAndroidAppSettings shows MailCove's page in Android's settings, where a denied permission is given.
func (e *Engine) OpenAndroidAppSettings(ctx context.Context) error {
	return e.androidPIM().OpenSettings(ctx)
}

// SetAndroidCalendarsEnabled enables or disables read-only sync of Android device calendars.
func (e *Engine) SetAndroidCalendarsEnabled(ctx context.Context, enabled bool) (int, error) {
	p := e.androidPIM()
	if !p.Supported() {
		return 0, androidpim.ErrUnsupported
	}
	if !enabled {
		if _, err := e.updateConfig(func(cfg *config.Config) error {
			cfg.Direct.AndroidCalendarsEnabled = false
			return nil
		}); err != nil {
			return 0, err
		}
		// After a sync that is still running: it must not bring the calendars back.
		e.androidSyncMu.Lock()
		defer e.androidSyncMu.Unlock()
		if err := e.store.DeleteCalendarsBySource(ctx, androidCalendarSource); err != nil {
			return 0, err
		}
		e.emitCalendarChanged()
		return 0, nil
	}

	perm, err := p.Status(ctx)
	if err != nil {
		return 0, err
	}
	if !perm.Calendars {
		perm, err = p.RequestPermissions(ctx, false, true)
		if err != nil {
			return 0, err
		}
		if !perm.Calendars {
			return 0, androidpim.ErrPermissionDenied
		}
	}
	if _, err := e.updateConfig(func(cfg *config.Config) error {
		cfg.Direct.AndroidCalendarsEnabled = true
		return nil
	}); err != nil {
		return 0, err
	}
	return e.SyncAndroidCalendars(ctx)
}

// SetAndroidContactsEnabled enables or disables read-only sync of Android device contacts.
func (e *Engine) SetAndroidContactsEnabled(ctx context.Context, enabled bool) (int, error) {
	p := e.androidPIM()
	if !p.Supported() {
		return 0, androidpim.ErrUnsupported
	}
	if !enabled {
		if _, err := e.updateConfig(func(cfg *config.Config) error {
			cfg.Direct.AndroidContactsEnabled = false
			return nil
		}); err != nil {
			return 0, err
		}
		e.androidSyncMu.Lock()
		defer e.androidSyncMu.Unlock()
		if err := e.store.DeleteContactsByAddressBook(ctx, AndroidAddressBookID); err != nil {
			return 0, err
		}
		return 0, nil
	}

	perm, err := p.Status(ctx)
	if err != nil {
		return 0, err
	}
	if !perm.Contacts {
		perm, err = p.RequestPermissions(ctx, true, false)
		if err != nil {
			return 0, err
		}
		if !perm.Contacts {
			return 0, androidpim.ErrPermissionDenied
		}
	}
	if _, err := e.updateConfig(func(cfg *config.Config) error {
		cfg.Direct.AndroidContactsEnabled = true
		return nil
	}); err != nil {
		return 0, err
	}
	return e.SyncAndroidContacts(ctx)
}

// SyncAndroidCalendars pulls visible Android calendars and expanded event instances of
// the last month and the next year into MailCove's local read-only calendar cache. It does nothing
// while they are switched off.
func (e *Engine) SyncAndroidCalendars(ctx context.Context) (int, error) {
	p := e.androidPIM()
	if !p.Supported() {
		return 0, androidpim.ErrUnsupported
	}
	e.androidSyncMu.Lock()
	defer e.androidSyncMu.Unlock()
	if !e.loadConfig().Direct.AndroidCalendarsEnabled {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, androidSyncTimeout)
	defer cancel()
	now := time.Now()
	start := now.AddDate(0, -1, 0)
	end := now.AddDate(1, 0, 0)
	snap, err := p.ListCalendarsAndEvents(ctx, start, end)
	if err != nil {
		// Taken back in Android's settings: what was copied goes, as with the switch. Only when
		// Android itself says so, not on a provider that merely failed.
		if errors.Is(err, androidpim.ErrPermissionDenied) {
			if perm, serr := p.Status(ctx); serr == nil && !perm.Calendars {
				if derr := e.store.DeleteCalendarsBySource(ctx, androidCalendarSource); derr == nil {
					e.emitCalendarChanged()
				}
			}
		}
		return 0, err
	}

	nowISO := now.UTC().Format(time.RFC3339)
	keepCals := make(map[string]bool, len(snap.Calendars))
	for _, cal := range snap.Calendars {
		if strings.TrimSpace(cal.ID) == "" {
			continue
		}
		calID := androidCalendarPrefix + cal.ID
		keepCals[calID] = true
		name := strings.TrimSpace(cal.Name)
		if name == "" {
			name = strings.TrimSpace(cal.AccountName)
		}
		if name == "" {
			name = "Android"
		}
		color := strings.TrimSpace(cal.Color)
		if !validHexColor(color) {
			color = "#7aa2f7"
		}
		if err := e.store.UpsertCalendar(ctx, StoredCalendar{
			ID:         calID,
			Name:       name,
			Source:     androidCalendarSource,
			ReadOnly:   true,
			Color:      color,
			ExternalID: cal.ID,
			LastSync:   nowISO,
		}); err != nil {
			return 0, err
		}
	}

	byCal := make(map[string][]StoredEvent, len(keepCals))
	totalEvents := 0
	for _, ev := range snap.Events {
		calID := androidCalendarPrefix + ev.CalendarID
		if !keepCals[calID] {
			continue
		}
		byCal[calID] = append(byCal[calID], androidEventToStored(calID, ev))
		totalEvents++
	}
	for calID := range keepCals {
		if err := e.store.ReplaceCalendarEvents(ctx, calID, byCal[calID]); err != nil {
			return totalEvents, err
		}
	}

	// Remove calendars that are no longer visible/present on Android.
	if existing, err := e.store.ListCalendars(ctx); err == nil {
		for _, c := range existing {
			if c.Source == androidCalendarSource && !keepCals[c.ID] {
				_ = e.store.DeleteCalendar(ctx, c.ID)
			}
		}
	}
	e.emitCalendarChanged()
	return totalEvents, nil
}

// SyncAndroidContacts pulls Android device contacts into MailCove's local read-only address book. It
// does nothing while they are switched off.
func (e *Engine) SyncAndroidContacts(ctx context.Context) (int, error) {
	p := e.androidPIM()
	if !p.Supported() {
		return 0, androidpim.ErrUnsupported
	}
	e.androidSyncMu.Lock()
	defer e.androidSyncMu.Unlock()
	if !e.loadConfig().Direct.AndroidContactsEnabled {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, androidSyncTimeout)
	defer cancel()
	contacts, err := p.ListContacts(ctx)
	if err != nil {
		// As for the calendars: gone only when Android itself says the permission is.
		if errors.Is(err, androidpim.ErrPermissionDenied) {
			if perm, serr := p.Status(ctx); serr == nil && !perm.Contacts {
				_ = e.store.DeleteContactsByAddressBook(ctx, AndroidAddressBookID)
			}
		}
		return 0, err
	}
	keepIDs := make(map[string]bool, len(contacts))
	synced := 0
	for _, c := range contacts {
		if strings.TrimSpace(c.ID) == "" {
			continue
		}
		rec := backend.ContactRecord{
			ID:            androidContactIDPrefix + c.ID,
			AddressBookID: AndroidAddressBookID,
			DisplayName:   strings.TrimSpace(c.DisplayName),
			FirstName:     strings.TrimSpace(c.FirstName),
			LastName:      strings.TrimSpace(c.LastName),
			Email:         strings.TrimSpace(c.Email),
			SecondEmail:   strings.TrimSpace(c.SecondEmail),
			Phone:         strings.TrimSpace(c.Phone),
			Mobile:        strings.TrimSpace(c.Mobile),
			Company:       strings.TrimSpace(c.Company),
			JobTitle:      strings.TrimSpace(c.JobTitle),
			Website:       strings.TrimSpace(c.Website),
			Address:       strings.TrimSpace(c.Address),
			Notes:         strings.TrimSpace(c.Notes),
		}
		if rec.DisplayName == "" && rec.Email == "" && rec.Phone == "" && rec.Mobile == "" {
			continue
		}
		if rec.DisplayName == "" && rec.Email == "" {
			rec.DisplayName = rec.Mobile // the store wants a name or an address
			if rec.DisplayName == "" {
				rec.DisplayName = rec.Phone
			}
		}
		if _, err := e.store.SaveContactFull(ctx, rec); err != nil {
			return synced, err
		}
		keepIDs[rec.ID] = true
		synced++
	}
	if err := e.store.DeleteMissingAddressBookContacts(ctx, AndroidAddressBookID, keepIDs); err != nil {
		return synced, err
	}
	return synced, nil
}

func androidEventToStored(calID string, ev androidpim.Event) StoredEvent {
	startT := time.UnixMilli(ev.StartMs)
	endMs := ev.EndMs
	if endMs < ev.StartMs {
		endMs = ev.StartMs
	}
	endT := time.UnixMilli(endMs)

	var startISO, endISO string
	var startUnix, endUnix int64
	if ev.AllDay {
		// Android CalendarContract stores all-day instance bounds at UTC midnight.
		startUTC := startT.UTC()
		endUTC := endT.UTC()
		startISO = startUTC.Format("2006-01-02")
		endISO = endUTC.Format("2006-01-02")
		startUnix = startUTC.Unix()
		endUnix = endUTC.Unix()
	} else {
		startLocal := startT.Local()
		endLocal := endT.Local()
		startISO = startLocal.Format(time.RFC3339)
		endISO = endLocal.Format(time.RFC3339)
		startUnix = startLocal.Unix()
		endUnix = endLocal.Unix()
	}

	title := strings.TrimSpace(ev.Title)
	if title == "" {
		title = "—"
	}
	status := strings.TrimSpace(ev.Status)
	if status == "" {
		status = "confirmed"
	}

	return StoredEvent{
		ID:           fmt.Sprintf("%s%s-%d", androidEventPrefix, ev.EventID, ev.StartMs),
		CalendarID:   calID,
		ExternalID:   ev.EventID,
		UID:          fmt.Sprintf("android:%s:%d", ev.EventID, ev.StartMs),
		Title:        title,
		StartISO:     startISO,
		EndISO:       endISO,
		StartUnix:    startUnix,
		EndUnix:      endUnix,
		AllDay:       ev.AllDay,
		Location:     strings.TrimSpace(ev.Location),
		Description:  strings.TrimSpace(ev.Description),
		IsRecurring:  ev.Recurring,
		ReadOnly:     true,
		ReminderMin:  ReminderNone, // the phone's own calendar app reminds
		Status:       status,
		SelfResponse: strings.TrimSpace(ev.SelfResponse),
		Organizer:    strings.TrimSpace(ev.Organizer),
		StartTZ:      strings.TrimSpace(ev.Timezone),
		EndTZ:        strings.TrimSpace(ev.Timezone),
	}
}
