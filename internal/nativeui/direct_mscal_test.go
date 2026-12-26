package nativeui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
)

type msCalDirect struct {
	calendarSourceDirect
	mu     sync.Mutex
	signIn []string
	status mailengine.MicrosoftCalStatus
}

func (f *msCalDirect) StartMicrosoftCalAuth(_ context.Context, clientID, tenant string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signIn = append(f.signIn, clientID+"/"+tenant)
	return "https://login.example/", nil
}

func (f *msCalDirect) MicrosoftCalStatus(context.Context) mailengine.MicrosoftCalStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func TestMicrosoftCalendarSettings(t *testing.T) {
	fd := &msCalDirect{}
	app := newParityApp(t, fd, nil)
	// The app registration of the mail account is offered.
	var cfg config.Config
	cfg.Direct.Accounts = []config.DirectAccount{{ID: "a", OAuthProvider: "google", OAuthClientID: "g"}, {ID: "b", OAuthProvider: "microsoft", OAuthClientID: "ms-client", OAuthTenant: "firma.example"}}
	app.direct.mscal.load(mailengine.MicrosoftCalStatus{}, cfg)
	for _, w := range []float32{900, 380} {
		tt := ui.NewTester(func() { app.winW, app.winH = w, 760; app.renderMicrosoftCalendarSection() }, w, 700)
		tt.Frame()
		assertNoClipping(t, tt, w, "microsoft calendar")
		shot(t, tt, map[bool]string{true: "ms-phone", false: "ms-desktop"}[w < 500])
	}
	app.startMicrosoftCalendarConnect(context.Background())
	app.waitFor(t, "the sign-in", func() bool { return !app.direct.mscal.busy })
	fd.mu.Lock()
	if len(fd.signIn) != 1 || fd.signIn[0] != "ms-client/firma.example" {
		t.Errorf("signed in with %v", fd.signIn)
	}
	fd.status = mailengine.MicrosoftCalStatus{Connected: true, CalendarNum: 2, LastSync: time.Now().Format(time.RFC3339), AccountEmail: "ich@firma.example"}
	fd.mu.Unlock()
	app.waitFor(t, "the connection", func() bool { return app.direct.mscal.status.Connected })
	if app.direct.mscal.msg != "Verbunden mit ich@firma.example" || app.direct.mscal.isErr {
		t.Errorf("%q", app.direct.mscal.msg)
	}
}

func TestMicrosoftEventForm(t *testing.T) {
	app, loop, st := keymapApp(t)
	app.opts.Direct = &msCalDirect{}
	app.calendars = []backend.Calendar{{ID: "mscal:1", Name: "Kalender", Type: "microsoft"}}
	app.eventCalByLabel = map[string]string{"Kalender": "mscal:1"}
	app.eventCalendar, app.eventAttendees, app.eventSendInvites = "Kalender", "anna@example.org, ", false
	show := func(f func()) string {
		tt := ui.NewTester(f, 380, 800)
		tt.Frame()
		return strings.Join(tt.Texts(), "\n")
	}
	const note = "Microsoft 365 informiert die Teilnehmer immer selbst."
	form := show(app.renderEventAttendeeFields)
	if !strings.Contains(form, note) || !strings.Contains(form, "Teams-Link hinzufügen") {
		t.Fatalf("%s", form)
	}
	app.eventSendInvites = true
	if strings.Contains(show(app.renderEventAttendeeFields), note) {
		t.Fatal("no note when they are told")
	}
	app.calDelOpen, app.calDelNotify = true, false
	app.calDelEvent = backend.CalendarEvent{ID: "e", CalendarID: "mscal:1", Title: "Runde", Start: "2027-03-01T09:00:00Z", CanNotify: true, Attendees: []backend.EventAttendee{{Email: "anna@example.org"}}}
	if !strings.Contains(show(app.renderCalDeleteModal), note) {
		t.Fatal("no note when deleting")
	}

	// A rule the form cannot show survives an edit, and the engine learns which occurrence it was.
	app.OpenEditEventModal(backend.CalendarEvent{ID: "s", CalendarID: "mscal:1", Title: "Standup", Start: "2027-03-01T09:00:00+01:00", End: "2027-03-01T09:15:00+01:00",
		IsRecurring: true, RecurrenceID: "2027-03-01T08:00:00Z", RecurrenceRule: "FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE"})
	app.eventTitle = "Daily"
	app.SaveCalendarEvent(context.Background())
	if !loop.waitUntil(t, 5*time.Second, func() bool { return st.rpc.lastParams("calendar.update") != nil }) {
		t.Fatal("not saved")
	}
	p := st.rpc.lastParams("calendar.update")
	if p["rrule"] != "FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE" || p["recurrenceId"] != "2027-03-01T08:00:00Z" {
		t.Fatalf("%v", p)
	}
}
