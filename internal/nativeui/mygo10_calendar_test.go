package nativeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// calendarTestApp is an app in the Calendar's Agenda with two of today's events.
func calendarTestApp() *App {
	app := NewApp(Options{})
	app.engineReady = true
	app.navID = "calendar"
	app.calViewMode = 3 // Agenda
	app.calendars = []backend.Calendar{{ID: "cal-work", Name: "Work", Color: "#7aa2f7"}}
	now := time.Now()
	at := func(h int) string {
		return time.Date(now.Year(), now.Month(), now.Day(), h, 0, 0, 0, time.Local).Format(time.RFC3339)
	}
	app.events = []backend.CalendarEvent{
		{ID: "e1", CalendarID: "cal-work", Calendar: "Work", Title: "MCP Server Security", Start: at(10), End: at(11)},
		{ID: "e2", CalendarID: "cal-work", Calendar: "Work", Title: "Faustball Spiel", Start: at(18), End: at(19)},
	}
	return app
}

// The desktop calendar search field copies typed text into calSearchQuery without bumping the
// view revision (to keep focus). The results and the filter bar must still follow every keystroke.
func TestMygo10CalendarSearchFollowsTypingWithoutRevBump(t *testing.T) {
	app := calendarTestApp()
	app.calSearchQuery = "e" // both titles contain an "e"
	tt := ui.NewTester(app.reactiveTestView(app.renderCalendarWorkspace), 1200, 900)
	tt.Frame()
	if !tt.HasText("MCP Server Security") || !tt.HasText("Faustball Spiel") {
		t.Fatalf("both events should match %q; texts=%v", app.calSearchQuery, tt.Texts())
	}

	// What a.searchField does on a keystroke: the signal and the field change, rev does not.
	rev := app.revSignal().Peek()
	app.calSearchQuery = "Faust"
	app.strSig(&app.calSearchQuery).Set("Faust")
	tt.Frame()
	if app.revSignal().Peek() != rev {
		t.Fatal("test setup: typing must not bump the view revision")
	}
	if tt.HasText("MCP Server Security") {
		t.Fatal("event not matching the typed query is still listed (stale until the next rev bump)")
	}
	if !tt.HasText("Faustball Spiel") {
		t.Fatalf("matching event missing; texts=%v", tt.Texts())
	}
	if !tt.HasText(app.trf("Suche „%s“: %d Treffer", "Search “%s”: %d matches", "Faust", 1)) {
		t.Fatalf("filter bar should show the typed query and count; texts=%v", tt.Texts())
	}
}

// Delete in the event detail modal closes the modal even when RequestDeleteCalendarEvent returns
// early without a view update (here: another delete is still running).
func TestMygo10EventDetailDeleteClosesModalWhenDeleteBusy(t *testing.T) {
	app := calendarTestApp()
	app.readOnly = false
	app.calDelBusy = true
	app.OpenEventDetails(app.events[0])
	tt := ui.NewTester(app.reactiveTestView(app.renderEventDetailModal), 1200, 900)
	tt.Frame()
	if !tt.HasText("MCP Server Security") {
		t.Fatalf("detail modal should be open; texts=%v", tt.Texts())
	}
	if err := tt.Click(app.tr("Löschen", "Delete")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.evDetailOpen {
		t.Fatal("evDetailOpen should be false after Delete")
	}
	if tt.HasText("MCP Server Security") {
		t.Fatal("detail modal still shown after Delete")
	}
}
