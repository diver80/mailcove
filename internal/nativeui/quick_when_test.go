package nativeui

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

func shot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if dir := os.Getenv("SHOT"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		_ = png.Encode(f, tt.Image())
	}
}

func TestSnoozeUntilATypedTime(t *testing.T) {
	for _, w := range []float32{1380, 380} {
		app, loop, st := keymapApp(t)
		app.winW = w
		after := false
		app.openSnoozeDialog([]string{"m1", "m2"}, func() { after = true })
		tt := ui.NewTester(func() { app.renderWhenModal() }, w, 800)
		tt.Frame()
		r, ok := tt.Find("Wann? z. B. „fr 15 Uhr“")
		if !ok {
			t.Fatalf("%v: no field in %v", w, tt.Texts())
		}
		tt.ClickAt(pt(r.X+r.W/2, r.Y+r.H/2))
		tt.Type("irgendwann")
		tt.Frame()
		if !tt.HasText("Nicht verstanden. Beispiele: „fr 15 Uhr“, „morgen 8:30“, „in 2 Stunden“, „24.12. 18 Uhr“.") {
			t.Fatalf("%v: %v", w, tt.Texts())
		}
		app.confirmWhen()
		if !app.when.open || after {
			t.Fatal("snoozed until a time nobody meant")
		}
		assertNoClipping(t, tt, w, "snooze dialog")
		shot(t, tt, "when-"+map[bool]string{true: "phone", false: "desktop"}[w < 500])
		app.when.text = ""
		app.NotifyUI()
		tt.Frame()
		r, _ = tt.Find("Wann? z. B. „fr 15 Uhr“")
		tt.ClickAt(pt(r.X+r.W/2, r.Y+r.H/2))
		tt.Type("übermorgen 15 Uhr")
		tt.Frame()
		now := time.Now()
		if want := time.Date(now.Year(), now.Month(), now.Day()+2, 15, 0, 0, 0, time.Local); !app.when.at.Equal(want) {
			t.Fatalf("%v: %v, want %v", w, app.when.at, want)
		}
		app.confirmWhen()
		if app.when.open || !after {
			t.Fatal("the dialog must close and tell its caller")
		}
		if !loop.waitUntil(t, 5*time.Second, func() bool { return st.rpc.lastParams("messages.snooze") != nil }) {
			t.Fatal("not snoozed")
		}
	}
}

func TestTypedTimeSetsTheDialog(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.openSnoozeDialog([]string{"m1"}, nil)
	tt := ui.NewTester(func() { app.renderWhenModal() }, 1380, 800)
	tt.Frame()
	r, _ := tt.Find("Wann? z. B. „fr 15 Uhr“")
	tt.ClickAt(pt(r.X+r.W/2, r.Y+r.H/2))
	tt.Type("in 3 Tagen um 17:45")
	tt.Frame()
	now := time.Now()
	if want := time.Date(now.Year(), now.Month(), now.Day()+3, 17, 45, 0, 0, time.Local); !app.when.at.Equal(want) || app.whenProblem() != "" {
		t.Fatalf("at %v, want %v (%s)", app.when.at, want, app.whenProblem())
	}
}

func TestSnoozeDialogEverywhere(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.selectedID = "m1"
	app.selectedMsg = &backend.MessageDetail{ID: "m1"}
	app.dispatchCommandPalette(context.Background(), "snooze:__pick__")
	if !app.when.open || len(app.when.ids) != 1 {
		t.Fatalf("palette: %+v", app.when)
	}
	app.when = whenUI{}
	app.readOnly = true
	app.openSnoozeDialog([]string{"m1"}, nil)
	if app.when.open {
		t.Fatal("read-only")
	}
}

func TestEventTimeFromTheTitle(t *testing.T) {
	app, _, _ := keymapApp(t)
	for _, w := range []float32{900, 380} {
		app.winW = w
		app.OpenNewEventModal(nil)
		app.eventTitle = "Standup jeden Montag 9:30"
		app.strSig(&app.eventTitle).Set(app.eventTitle)
		tt := ui.NewTester(func() { ui.Column().Children(app.renderEventTitleField) }, w, 200)
		tt.Frame()
		var label string
		for _, s := range tt.Texts() {
			if strings.HasPrefix(s, "Übernehmen: Mo ") && strings.HasSuffix(s, "09:30–10:30 · wöchentlich") {
				label = s
			}
		}
		if label == "" {
			t.Fatalf("no offer in %v", tt.Texts())
		}
		assertNoClipping(t, tt, w, "event title")
		shot(t, tt, "event-"+map[bool]string{true: "phone", false: "desktop"}[w < 500])
		r, _ := tt.Find(label)
		tt.ClickAt(pt(r.X+r.W/2, r.Y+r.H/2))
		start, _ := parseEventInput(app.eventStart)
		end, _ := parseEventInput(app.eventEnd)
		if app.eventTitle != "Standup" || start.Weekday() != time.Monday || start.Hour() != 9 || end.Sub(start) != time.Hour || app.eventRecurrence != 2 || app.eventAllDay {
			t.Fatalf("form: %q %s–%s rec %d", app.eventTitle, app.eventStart, app.eventEnd, app.eventRecurrence)
		}
		app.discardEventDialog()
	}
	// An all-day one is valid as it is; an existing event's title is only a title.
	app.OpenNewEventModal(nil)
	app.eventTitle = "Urlaub 24.12."
	app.applyQuickEvent()
	if !app.eventAllDay || app.eventTimeError() != "" {
		t.Fatalf("all day %v, %q", app.eventAllDay, app.eventTimeError())
	}
	app.eventAllDay = false // unticked again: still a valid event
	if app.eventTimeError() != "" {
		t.Fatal(app.eventTimeError())
	}
	app.eventEditingID, app.eventTitle = "ev-1", "Treffen morgen"
	app.applyQuickEvent()
	if app.eventTitle != "Treffen morgen" {
		t.Fatal("changed an existing event")
	}
}

// The form was opened on a day in the calendar: the title changes only what it names.
func TestEventTitleKeepsTheDayOfTheForm(t *testing.T) {
	app, _, _ := keymapApp(t)
	day := time.Now().AddDate(0, 0, 40)
	app.OpenNewEventOnDateHour(day, 14)
	app.eventTitle = "Meeting 15 Uhr"
	app.applyQuickEvent()
	if want := day.Format("2006-01-02") + "T15:00"; app.eventStart != want || app.eventTitle != "Meeting" {
		t.Fatalf("%q at %s, want %s", app.eventTitle, app.eventStart, want)
	}
	app.eventTitle = "Zahnarzt jährlich"
	app.applyQuickEvent()
	if want := day.Format("2006-01-02") + "T15:00"; app.eventStart != want || app.eventAllDay || app.eventRecurrence != 4 {
		t.Fatalf("a repetition alone must keep day and time: %s, all day %v, rec %d", app.eventStart, app.eventAllDay, app.eventRecurrence)
	}
}

func TestSendLaterIsAskedInTheComposeWindow(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.detachedAuxWindows = true
	app.composeOpen = true
	app.when = whenUI{open: true, at: time.Now().Add(24 * time.Hour)}
	main := ui.NewTester(func() { app.renderWhenModal() }, 1380, 800)
	main.Frame()
	if main.HasText("Später senden") {
		t.Fatal("asked in the main window")
	}
	win := ui.NewTester(func() { app.renderComposeContent(true) }, 760, 700)
	win.Frame()
	if !win.HasText("Planen") {
		t.Fatalf("not asked in the compose window: %v", win.Texts())
	}
	shot(t, win, "compose-when")
	// Escape closes the question, not the window.
	real := ui.NewTester(func() { app.RenderComposeWindow() }, 760, 700)
	real.Frame()
	real.Key(0, ui.KeyEscape)
	if app.when.open || !app.composeOpen {
		t.Fatalf("Escape: question %v, compose %v", app.when.open, app.composeOpen)
	}
	app.when = whenUI{open: true, at: time.Now().Add(24 * time.Hour)}
	app.closeCompose()
	if app.when.open {
		t.Fatal("the question outlived the mail")
	}
}

// Every menu that snoozes offers a time of one's own.
func TestSnoozeMenusOfferAnotherTime(t *testing.T) {
	app, _, _ := keymapApp(t)
	tt := ui.NewTester(func() { app.renderSnoozeMenuForIDs([]string{"m1"}, false, nil) }, 400, 500)
	tt.Frame()
	r, ok := tt.Find("Anderer Zeitpunkt…")
	if !ok {
		t.Fatalf("%v", tt.Texts())
	}
	tt.ClickAt(pt(r.X+r.W/2, r.Y+r.H/2))
	if !app.when.open || len(app.when.ids) != 1 {
		t.Fatalf("%+v", app.when)
	}
}
