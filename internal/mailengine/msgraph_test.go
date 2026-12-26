package mailengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

// fakeGraph is a small Microsoft Graph: calendars and events as Graph sends them. Occurrences of
// series are given by the test, as Exchange expands them.
type fakeGraph struct {
	*httptest.Server
	mu     sync.Mutex
	events map[string]map[string]any // by ID, masters included
	calls  []string                  // "PATCH e1 {…}"
	fail   map[string]int            // "POST …/accept": status
	during func()                    // runs once, while the events are listed
	raw    bool                      // answers to writes come in the sender's zone and as HTML
	gone   bool                      // a declined event leaves the calendar
}

func newFakeGraph(t *testing.T) (*fakeGraph, *Engine) {
	t.Helper()
	f := &fakeGraph{events: map[string]map[string]any{}, fail: map[string]int{}}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	eng := newInviteTestEngine(t, "127.0.0.1:1")
	eng.graphBase = f.URL + "/v1.0"
	eng.msCalEndpoint = oauth2.Endpoint{AuthURL: f.URL + "/authorize", TokenURL: f.URL + "/token"}
	cfg := eng.loadConfig()
	cfg.Direct.MicrosoftCalendar = config.MicrosoftCalendarConfig{Enabled: true, ClientID: "cid"}
	if err := eng.saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := eng.saveMSCalToken(&oauth2.Token{AccessToken: "secret", RefreshToken: "r", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	return f, eng
}

func graphAt(t time.Time) map[string]any {
	return map[string]any{"dateTime": t.UTC().Format("2006-01-02T15:04:05.0000000"), "timeZone": "UTC"}
}

// put adds an event; more overrides its fields.
func (f *fakeGraph) put(id, kind, subject string, start, end time.Time, more map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ev := map[string]any{"id": id, "changeKey": "k1-" + id, "type": kind, "subject": subject, "start": graphAt(start), "end": graphAt(end), "iCalUId": "uid-" + id,
		"originalStartTimeZone": "W. Europe Standard Time", "originalEndTimeZone": "W. Europe Standard Time", "isOrganizer": true,
		"body": map[string]any{"contentType": "text", "content": "Notes of " + id + "\r\n"}, "responseStatus": map[string]any{"response": "organizer"}}
	for k, v := range more {
		ev[k] = v
	}
	f.events[id] = ev
}

func (f *fakeGraph) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	path := strings.TrimPrefix(r.URL.Path, "/v1.0")
	f.mu.Lock()
	defer f.mu.Unlock()
	answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if r.URL.Path == "/token" {
		w.Header().Set("Content-Type", "application/json")
		answer(map[string]any{"access_token": "secret", "refresh_token": "r2", "token_type": "Bearer", "expires_in": 3600})
		return
	}
	if r.Header.Get("Authorization") != "Bearer secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet {
		f.calls = append(f.calls, r.Method+" "+strings.TrimPrefix(path, "/me/calendars/c1/events")+" "+string(body))
	}
	for k, status := range f.fail {
		m, suffix, _ := strings.Cut(k, " ")
		if m == r.Method && strings.HasSuffix(path, suffix) {
			delete(f.fail, k)
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(status)
			answer(map[string]any{"error": map[string]any{"code": "nope", "message": "No."}})
			return
		}
	}
	// Two pages, to follow the next link.
	list := func(vals []map[string]any) {
		if len(vals) > 1 && r.URL.Query().Get("page") == "" {
			q := r.URL.Query()
			q.Set("page", "2")
			answer(map[string]any{"value": vals[:1], "@odata.nextLink": f.URL + r.URL.Path + "?" + q.Encode()})
			return
		}
		if len(vals) > 1 {
			vals = vals[1:]
		}
		answer(map[string]any{"value": vals})
	}
	between := func(master string) []map[string]any {
		from, _ := time.Parse(time.RFC3339, r.URL.Query().Get("startDateTime"))
		to, _ := time.Parse(time.RFC3339, r.URL.Query().Get("endDateTime"))
		out := []map[string]any{}
		for _, id := range sortedKeys(f.events) {
			ev := f.events[id]
			at, _ := time.Parse("2006-01-02T15:04:05.0000000", ev["start"].(map[string]any)["dateTime"].(string))
			if ev["type"] != "seriesMaster" && at.After(from) && at.Before(to) && (master == "" || ev["seriesMasterId"] == master) {
				out = append(out, ev)
			}
		}
		return out
	}
	rest, isEvent := strings.CutPrefix(path, "/me/calendars/c1/events")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	switch {
	case path == "/me/calendars":
		answer(map[string]any{"value": []map[string]any{{"id": "c1", "name": "Kalender", "hexColor": "", "canEdit": true, "isDefaultCalendar": true, "owner": map[string]any{"address": "ich@firma.example"}}}})
	case path == "/me/calendars/c1/calendarView":
		vals := between("")
		if fn := f.during; fn != nil && r.URL.Query().Get("page") == "" {
			f.during = nil
			f.mu.Unlock()
			fn()
			f.mu.Lock()
		}
		list(vals)
	case !isEvent:
		http.NotFound(w, r)
	case r.Method == http.MethodPost && parts[0] == "":
		var ev map[string]any
		_ = json.Unmarshal(body, &ev)
		id := fmt.Sprintf("new%d", len(f.events)+1)
		loc, err := loadTimezone(ev["start"].(map[string]any)["timeZone"].(string))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for _, k := range []string{"start", "end"} {
			at, _ := time.ParseInLocation("2006-01-02T15:04:05", ev[k].(map[string]any)["dateTime"].(string), loc)
			ev[k] = graphAt(at)
			if ev["isAllDay"] == true {
				ev[k] = map[string]any{"dateTime": at.Format("2006-01-02T15:04:05.0000000"), "timeZone": "UTC"}
			}
		}
		ev["id"], ev["changeKey"], ev["type"], ev["isOrganizer"], ev["originalStartTimeZone"], ev["iCalUId"] = id, "k1", "singleInstance", true, loc.String(), "uid-"+id
		if ev["recurrence"] != nil {
			ev["type"] = "seriesMaster"
		}
		f.events[id] = ev
		w.WriteHeader(http.StatusCreated)
		if f.raw {
			sent := map[string]any{}
			_ = json.Unmarshal(body, &sent)
			for k, v := range ev {
				if k != "start" && k != "end" {
					sent[k] = v
				}
			}
			sent["body"] = map[string]any{"contentType": "html", "content": "<html><body>x</body></html>"}
			answer(sent)
			return
		}
		answer(ev)
	case parts[0] == "": // single events and series
		if r.URL.Query().Has("$filter") || strings.Contains(r.URL.RawQuery, "lastModifiedDateTime") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		out := []map[string]any{}
		for _, id := range sortedKeys(f.events) {
			if k := f.events[id]["type"]; k == "seriesMaster" || k == "singleInstance" {
				out = append(out, f.events[id])
			}
		}
		list(out)
	case f.events[parts[0]] == nil:
		w.WriteHeader(http.StatusNotFound)
	case len(parts) == 2 && parts[1] == "instances":
		list(between(parts[0]))
	case len(parts) == 2:
		if f.gone && parts[1] == "decline" {
			delete(f.events, parts[0])
		}
		w.WriteHeader(http.StatusAccepted)
	case r.Method == http.MethodGet:
		answer(f.events[parts[0]])
	case r.Method == http.MethodPatch:
		ev := f.events[parts[0]]
		var p map[string]any
		_ = json.Unmarshal(body, &p)
		for k, v := range p {
			if k != "start" && k != "end" {
				ev[k] = v
			}
		}
		ev["changeKey"] = ev["changeKey"].(string) + "+"
		answer(ev)
	case r.Method == http.MethodDelete:
		delete(f.events, parts[0])
		w.WriteHeader(http.StatusNoContent)
	}
}

func sortedKeys(m map[string]map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	for i := range out {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func (f *fakeGraph) takeCalls() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := strings.Join(f.calls, "\n")
	f.calls = nil
	return out
}

const msCal = "mscal:c1"

func msShown(t *testing.T, eng *Engine) string {
	t.Helper()
	evs, err := eng.store.ListRawEvents(context.Background(), []string{msCal})
	if err != nil {
		t.Fatal(err)
	}
	from, to := graphWindow(time.Now())
	var out []string
	for _, ev := range ExpandEventsInWindow(evs, from, to, 0) {
		at, _ := parseStrictEventTime(ev.Start)
		s := at.UTC().Format("01-02 15:04")
		if ev.AllDay {
			s = ev.Start[5:] + "/" + ev.End[5:]
		}
		out = append(out, s+" "+ev.Title)
	}
	return strings.Join(out, "\n")
}

func berlin(t *testing.T, now time.Time, days, hour int) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	return time.Date(now.Year(), now.Month(), now.Day()+days, hour, 0, 0, 0, loc)
}

func weeklySeries(t *testing.T, f *fakeGraph, first time.Time, n int) {
	rec := map[string]any{"pattern": map[string]any{"type": "weekly", "interval": 1, "daysOfWeek": []string{strings.ToLower(first.Weekday().String())}, "firstDayOfWeek": "monday"},
		"range": map[string]any{"type": "numbered", "startDate": first.Format("2006-01-02"), "numberOfOccurrences": n}}
	f.put("m1", "seriesMaster", "Jour fixe", first, first.Add(time.Hour), map[string]any{"recurrence": rec})
	for i := range n {
		at := first.AddDate(0, 0, 7*i)
		f.put(fmt.Sprintf("o%02d", i), "occurrence", "Jour fixe", at, at.Add(time.Hour), map[string]any{"seriesMasterId": "m1"})
	}
}

func TestMicrosoftSync(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	now := time.Now()
	day := func(d, h int) time.Time { return berlin(t, now, d, h) }
	f.put("e1", "singleInstance", "Zahnarzt", day(1, 9), day(1, 10), map[string]any{"location": map[string]any{"displayName": "Praxis"}})
	f.put("e2", "singleInstance", "Urlaub", time.Time{}, time.Time{}, map[string]any{"isAllDay": true,
		"start": map[string]any{"dateTime": day(3, 0).Format("2006-01-02") + "T00:00:00.0000000", "timeZone": "UTC"}, "end": map[string]any{"dateTime": day(5, 0).Format("2006-01-02") + "T00:00:00.0000000", "timeZone": "UTC"}})
	f.put("e3", "singleInstance", "Teams", day(2, 14), day(2, 15), map[string]any{"isOrganizer": false, "responseStatus": map[string]any{"response": "tentativelyAccepted"},
		"onlineMeeting": map[string]any{"joinUrl": "https://teams.example/join"}, "organizer": map[string]any{"emailAddress": map[string]any{"name": "Olga", "address": "olga@example.org"}},
		"attendees": []any{map[string]any{"type": "required", "emailAddress": map[string]any{"name": "Ich", "address": "ich@firma.example"}, "status": map[string]any{"response": "tentativelyAccepted"}},
			map[string]any{"type": "resource", "emailAddress": map[string]any{"name": "Raum 4", "address": "raum4@firma.example"}}}})
	// Across the clock change, with one occurrence cancelled and one moved.
	weeklySeries(t, f, day(-20, 10), 30)
	delete(f.events, "o04")
	f.events["o05"]["type"], f.events["o05"]["subject"], f.events["o05"]["originalStart"] = "exception", "Jour fixe (verlegt)", day(15, 10).UTC().Format(time.RFC3339)
	f.events["o05"]["start"], f.events["o05"]["end"] = graphAt(day(16, 11)), graphAt(day(16, 12))
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	shown := msShown(t, eng)
	for _, want := range []string{day(1, 9).UTC().Format("01-02 15:04") + " Zahnarzt", day(3, 0).Format("01-02") + "/" + day(5, 0).Format("01-02") + " Urlaub", day(16, 11).UTC().Format("01-02 15:04") + " Jour fixe (verlegt)"} {
		if !strings.Contains(shown, want) {
			t.Errorf("missing %q in\n%s", want, shown)
		}
	}
	if n := strings.Count(shown+"\n", " Jour fixe\n") + strings.Count(shown, " Jour fixe (verlegt)"); n != 29 {
		t.Errorf("%d occurrences, want 29:\n%s", n, shown)
	}
	for i := range 30 {
		at := day(-20+7*i, 10).UTC().Format("01-02 15:04") + " Jour fixe\n"
		if got := strings.Contains(shown+"\n", at); got != (i != 4 && i != 5) {
			t.Errorf("occurrence %d shown: %v", i, got)
		}
	}
	teams, err := eng.store.GetEvent(ctx, msCal, "e3")
	if err != nil {
		if teams, err = eng.store.GetEvent(ctx, msCal, msCal+"::e3"); err != nil {
			t.Fatal(err)
		}
	}
	if teams.SelfResponse != "tentative" || !strings.HasPrefix(teams.Description, "https://teams.example/join") || teams.Organizer != "Olga <olga@example.org>" || len(teams.Attendees) != 1 {
		t.Errorf("%+v", teams)
	}
	st := eng.MicrosoftCalStatus(ctx)
	if !st.Connected || st.CalendarNum != 1 || st.AccountEmail != "ich@firma.example" || st.Error != "" || st.LastSync == "" {
		t.Errorf("status %+v", st)
	}

	// Nothing changed: nothing is fetched but the lists. Then one of each kind changes.
	save, drop, err := func() ([]StoredEvent, []string, error) {
		g, err := eng.loadGraphClient(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cal, _ := eng.store.GetCalendar(ctx, msCal)
		return eng.graphChanges(ctx, g, cal, g.own)
	}()
	if err != nil || len(save) != 0 || len(drop) != 0 {
		t.Fatalf("unchanged, but saves %d and drops %d (%v)", len(save), len(drop), err)
	}
	f.mu.Lock()
	delete(f.events, "e1")
	delete(f.events, "o06")
	f.events["e2"]["subject"], f.events["e2"]["changeKey"] = "Ferien", "k2"
	f.mu.Unlock()
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	shown = msShown(t, eng)
	if strings.Contains(shown, "Zahnarzt") || strings.Contains(shown, "Urlaub") || !strings.Contains(shown, "Ferien") || strings.Contains(shown, day(22, 10).UTC().Format("01-02 15:04")) {
		t.Errorf("changes missing:\n%s", shown)
	}
	// The series is gone.
	f.mu.Lock()
	for id := range f.events {
		if id[0] == 'o' || id[0] == 'm' {
			delete(f.events, id)
		}
	}
	f.mu.Unlock()
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	if shown = msShown(t, eng); strings.Contains(shown, "Jour fixe") {
		t.Errorf("series left:\n%s", shown)
	}
}

// A rule that does not give what Graph lists is not trusted.
func TestMicrosoftSeriesWithoutAFittingRule(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	first := berlin(t, time.Now(), 1, 10)
	weeklySeries(t, f, first, 5)
	f.mu.Lock()
	f.events["o03"]["start"], f.events["o03"]["end"] = graphAt(first.AddDate(0, 0, 22)), graphAt(first.AddDate(0, 0, 22).Add(time.Hour))
	f.mu.Unlock()
	for range 2 { // and it stays so
		if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
			t.Fatal(err)
		}
		shown := msShown(t, eng)
		if strings.Count(shown, "Jour fixe") != 5 || !strings.Contains(shown, first.AddDate(0, 0, 22).UTC().Format("01-02 15:04")) {
			t.Fatalf("got\n%s", shown)
		}
	}
	// Deleting one event of it, and then all.
	_ = f.takeCalls()
	del := func(id, scope string) {
		t.Helper()
		if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": msCal, "id": msCal + "::" + id, "scope": scope, "recurrenceId": ""}); err != nil {
			t.Fatal(err)
		}
	}
	del("o01", "")
	del("o02", backend.ScopeSeries)
	if calls := f.takeCalls(); calls != "DELETE /o01 \nDELETE /m1 " {
		t.Fatalf("%s", calls)
	}
}

func TestMicrosoftWrites(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	create := func(more map[string]any) (backend.CalendarEvent, error) {
		p := map[string]any{"calendarId": msCal, "title": "Neu", "start": "2027-03-01T09:00", "end": "2027-03-01T10:00", "description": "Hallo"}
		for k, v := range more {
			p[k] = v
		}
		raw, err := eng.Call(ctx, "calendar.create", p)
		var out struct{ Event backend.CalendarEvent }
		_ = json.Unmarshal(raw, &out)
		return out.Event, err
	}
	ev, err := create(nil)
	if err != nil || ev.Title != "Neu" {
		t.Fatalf("%+v %v", ev, err)
	}
	_ = f.takeCalls()

	// Only what changed is sent.
	update := func(p map[string]any) error {
		p["calendarId"], p["eventId"] = msCal, ev.ID
		_, err := eng.Call(ctx, "calendar.update", p)
		return err
	}
	if err := update(map[string]any{"title": "Neuer", "description": "Hallo", "start": "2027-03-01T09:00", "end": "2027-03-01T10:00", "allDay": false, "rrule": ""}); err != nil {
		t.Fatal(err)
	}
	if calls := f.takeCalls(); !strings.HasSuffix(calls, ` {"subject":"Neuer"}`) {
		t.Fatalf("%s", calls)
	}
	if err := update(map[string]any{"title": "Neuer"}); err != nil || f.takeCalls() != "" {
		t.Fatalf("no change must send nothing (%v)", err)
	}

	// Microsoft would mail the attendees: only with consent.
	anna := []map[string]any{{"email": "anna@example.org"}}
	if _, err := create(map[string]any{"attendees": anna}); !errors.Is(err, errMSCalNotifies) || f.takeCalls() != "" {
		t.Fatalf("invited without consent: %v", err)
	}
	ev, err = create(map[string]any{"attendees": anna, "sendInvites": true, "addMeet": true, "rrule": "FREQ=WEEKLY"})
	if err != nil {
		t.Fatal(err)
	}
	if calls := f.takeCalls(); !strings.Contains(calls, `"onlineMeetingProvider":"teamsForBusiness"`) || !strings.Contains(calls, `"anna@example.org"`) || !strings.Contains(calls, `"daysOfWeek":["monday"]`) {
		t.Fatalf("%s", calls)
	}
	if err := update(map[string]any{"title": "X"}); !errors.Is(err, errMSCalNotifies) {
		t.Fatalf("%v", err)
	}
	if err := update(map[string]any{"description": "X", "notify": true}); !errors.Is(err, errMSCalTeamsBody) {
		t.Fatalf("%v", err)
	}
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": msCal, "id": ev.ID}); !errors.Is(err, errMSCalNotifies) {
		t.Fatalf("%v", err)
	}
	if calls := f.takeCalls(); calls != "" {
		t.Fatalf("something was sent: %s", calls)
	}
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": msCal, "id": ev.ID, "notify": true}); err != nil {
		t.Fatal(err)
	}
	if calls := f.takeCalls(); !strings.HasPrefix(calls, "DELETE ") {
		t.Fatalf("%s", calls)
	}
}

func TestMicrosoftAnswers(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	first := berlin(t, time.Now(), 1, 10)
	weeklySeries(t, f, first, 5)
	olga := map[string]any{"emailAddress": map[string]any{"address": "olga@example.org"}}
	me := []any{map[string]any{"type": "required", "emailAddress": map[string]any{"address": "ich@firma.example"}}}
	f.mu.Lock()
	f.events["m1"]["isOrganizer"], f.events["m1"]["organizer"], f.events["m1"]["attendees"] = false, olga, me
	f.mu.Unlock()
	f.put("e1", "singleInstance", "Treffen", first, first.Add(time.Hour), map[string]any{"isOrganizer": false, "organizer": olga, "attendees": me, "iCalUId": "abc@example.org"})
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	// Declining one day of a series leaves the others alone.
	day := first.AddDate(0, 0, 7).UTC().Format(time.RFC3339)
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": msCal, "id": msCal + "::m1", "recurrenceId": day, "scope": backend.ScopeOccurrence, "notify": true}); err != nil {
		t.Fatal(err)
	}
	if calls := f.takeCalls(); calls != "POST /o01/decline {\"sendResponse\":true}\nDELETE /o01 " {
		t.Fatalf("%s", calls)
	}
	// Also when Exchange takes the declined day out by itself.
	f.gone = true
	day = first.AddDate(0, 0, 14).UTC().Format(time.RFC3339)
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": msCal, "id": msCal + "::m1", "recurrenceId": day, "scope": backend.ScopeOccurrence, "notify": true}); err != nil {
		t.Fatal(err)
	}
	if calls, shown := f.takeCalls(), msShown(t, eng); calls != "POST /o02/decline {\"sendResponse\":true}" || strings.Count(shown, "Jour fixe") != 3 {
		t.Fatalf("%s\n%s", calls, shown)
	}
	// An invitation in a mail that Exchange has put into the calendar: answered there, once.
	invite := StoredEvent{UID: "abc@example.org", Organizer: "Olga <olga@example.org>"}
	matches, _ := eng.store.FindEventsByUIDOrMatch(ctx, invite.UID, "", 0)
	f.fail["POST /e1/accept"] = http.StatusBadRequest // the organizer wants no answers
	if org, ok := eng.answerInvitationInMicrosoft(ctx, matches, invite, "accepted"); !ok || org != "" /* nobody was told */ {
		t.Fatalf("%q %v", org, ok)
	}
	if calls := f.takeCalls(); calls != "POST /e1/accept {\"sendResponse\":true}\nPOST /e1/accept {\"sendResponse\":false}" {
		t.Fatalf("%s", calls)
	}
	// Someone else's event of the same name is not answered.
	invite.Organizer = "mallory@example.org"
	if _, ok := eng.answerInvitationInMicrosoft(ctx, matches, invite, "accepted"); ok || f.takeCalls() != "" {
		t.Fatal("answered another organizer's event")
	}
}

func TestMicrosoftImport(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	n, err := eng.ImportICSBytes(ctx, msCal, []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:u1\r\nDTSTAMP:20270101T000000Z\r\nSUMMARY:Lauf\r\nDTSTART:20270301T090000Z\r\nDTEND:20270301T100000Z\r\nORGANIZER:mailto:olga@example.org\r\nATTENDEE:mailto:anna@example.org\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
	if err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if calls := f.takeCalls(); strings.Contains(calls, "anna") || strings.Contains(calls, "olga") || !strings.Contains(calls, `"subject":"Lauf"`) {
		t.Fatalf("%s", calls)
	}
	cfg := eng.loadConfig()
	cfg.Mailbox.ReadOnly = true
	_ = eng.saveConfig(cfg)
	if _, err := eng.ImportICSBytes(ctx, msCal, []byte("BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n")); err == nil {
		t.Fatal("read-only")
	}
}

// An event made while a sync has already listed the calendar must not be dropped by it.
func TestMicrosoftSyncDoesNotUndoAChange(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	at := berlin(t, time.Now(), 2, 9)
	f.during = func() {
		if _, err := eng.Call(ctx, "calendar.create", map[string]any{"calendarId": msCal, "title": "Dazwischen", "start": at.Format(time.RFC3339), "end": at.Add(time.Hour).Format(time.RFC3339)}); err != nil {
			t.Error(err)
		}
	}
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	if shown := msShown(t, eng); !strings.Contains(shown, "Dazwischen") {
		t.Fatalf("dropped: %q", shown)
	}
}

func TestMicrosoftRequests(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	f.fail["GET /me/calendars"] = http.StatusTooManyRequests
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatalf("throttled: %v", err)
	}
	// The token goes to Graph alone.
	g, err := eng.loadGraphClient(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.do(ctx, http.MethodGet, "https://evil.example/v1.0/me", nil, nil); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("%v", err)
	}
	if err := eng.saveMSCalToken(&oauth2.Token{AccessToken: "wrong", RefreshToken: "r", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := eng.SyncMicrosoftCalendar(ctx); !errors.Is(err, errMSCalReauth) || eng.MicrosoftCalStatus(ctx).Error != "mscal_reauth" {
		t.Fatalf("%v", err)
	}
	if err := eng.DisconnectMicrosoftCal(ctx); err != nil {
		t.Fatal(err)
	}
	if st := eng.MicrosoftCalStatus(ctx); st.Connected || st.CalendarNum != 0 || st.Error != "" {
		t.Fatalf("%+v", st)
	}
}

func TestMicrosoftSignIn(t *testing.T) {
	_, eng := newFakeGraph(t)
	eng.disableBrowserOpen = true
	ctx := context.Background()
	_ = eng.DisconnectMicrosoftCal(ctx)
	if _, err := eng.StartMicrosoftCalAuth(ctx, "cid", "evil.example/x"); err == nil {
		t.Fatal("a tenant is a name, not a path")
	}
	auth, err := eng.StartMicrosoftCalAuth(ctx, "cid", "firma.example")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(auth)
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || !strings.Contains(q.Get("scope"), "Calendars.ReadWrite") || !strings.HasPrefix(q.Get("redirect_uri"), "http://localhost:") {
		t.Fatalf("%s", auth)
	}
	back := strings.Replace(q.Get("redirect_uri"), "localhost", "127.0.0.1", 1)
	get := func(query string) int {
		resp, err := http.Get(back + "/?" + query)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if get("code=x&state=wrong") != http.StatusNotFound || eng.MicrosoftCalStatus(ctx).Connected {
		t.Fatal("a foreign answer was taken")
	}
	if !eng.MicrosoftCalStatus(ctx).SigningIn {
		t.Fatal("the sign-in is open")
	}
	if get("code=x&state="+q.Get("state")) != http.StatusOK || !eng.MicrosoftCalStatus(ctx).Connected {
		t.Fatalf("not connected: %+v", eng.MicrosoftCalStatus(ctx))
	}
	for i := 0; eng.MicrosoftCalStatus(ctx).SigningIn; i++ {
		if i > 200 {
			t.Fatal("still signing in")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if st := eng.MicrosoftCalStatus(ctx); st.CalendarNum != 1 || st.Error != "" || st.Tenant != "firma.example" {
		t.Fatalf("%+v", st)
	}
	// Another registration that is never signed in to leaves the working one alone.
	if _, err := eng.StartMicrosoftCalAuth(ctx, "other", ""); err != nil {
		t.Fatal(err)
	}
	if st := eng.MicrosoftCalStatus(ctx); st.ClientID != "cid" || !st.Connected {
		t.Fatalf("%+v", st)
	}
}

func TestGraphRecurrence(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	start := time.Date(2027, 3, 2, 9, 0, 0, 0, loc) // a Tuesday, the first of its month
	for rule, back := range map[string]string{
		"FREQ=DAILY": "FREQ=DAILY", "FREQ=DAILY;INTERVAL=3;COUNT=4": "FREQ=DAILY;INTERVAL=3;COUNT=4", "FREQ=DAILY;BYDAY=MO,TU,WE,TH,FR": "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR",
		"FREQ=WEEKLY": "FREQ=WEEKLY;BYDAY=TU", "FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,TH;WKST=SU": "FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,TH;WKST=SU",
		"FREQ=MONTHLY": "FREQ=MONTHLY;BYMONTHDAY=2", "FREQ=MONTHLY;BYDAY=1TU": "FREQ=MONTHLY;BYDAY=1TU", "FREQ=MONTHLY;BYDAY=TU;BYSETPOS=-1": "FREQ=MONTHLY;BYDAY=-1TU",
		"FREQ=MONTHLY;BYMONTHDAY=-1": "FREQ=MONTHLY;BYMONTHDAY=28,29,30,31;BYSETPOS=-1", "FREQ=MONTHLY;BYMONTHDAY=28,29,30;BYSETPOS=-1": "FREQ=MONTHLY;BYMONTHDAY=28,29,30;BYSETPOS=-1",
		"FREQ=YEARLY": "FREQ=YEARLY;BYMONTH=3;BYMONTHDAY=2", "RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU": "FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU",
		"FREQ=WEEKLY;UNTIL=20270330T070000Z": "FREQ=WEEKLY;BYDAY=TU;UNTIL=20270330T215959Z", "FREQ=WEEKLY;UNTIL=20270330": "FREQ=WEEKLY;BYDAY=TU;UNTIL=20270330T215959Z",
	} {
		rec, err := rruleToGraph(rule, start, "Europe/Berlin")
		if err != nil {
			t.Errorf("%s: %v", rule, err)
			continue
		}
		if got := graphToRRule(*rec, false, loc); got != back {
			t.Errorf("%s came back as %s, want %s", rule, got, back)
		}
	}
	for _, rule := range []string{"FREQ=HOURLY", "FREQ=MONTHLY;BYMONTHDAY=1,15", "FREQ=WEEKLY;BYHOUR=9", "FREQ=MONTHLY;BYDAY=1MO,3MO", "FREQ=YEARLY;BYMONTH=1,7", "FREQ=MONTHLY;BYDAY=TU", "", "FREQ=DAILY;INTERVAL=0"} {
		if rec, err := rruleToGraph(rule, start, "Europe/Berlin"); err == nil {
			t.Errorf("%q must be refused, not changed: %+v", rule, rec)
		}
	}
}

func TestZoneLike(t *testing.T) {
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	for _, name := range []string{"Europe/Berlin", "Europe/London", "America/New_York", "Asia/Kolkata", "Australia/Sydney", "UTC"} {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Skip(err)
		}
		n, ok := zoneLike(loc, now)
		like, err := time.LoadLocation(n)
		if !ok {
			t.Errorf("nothing like %s", name)
		}
		if err != nil {
			t.Fatal(err)
		}
		for m := range 23 {
			at := now.AddDate(0, m, 3)
			_, a := at.In(loc).Zone()
			if _, b := at.In(like).Zone(); a != b {
				t.Errorf("%s is not like %s in %s", like, name, at)
			}
		}
	}
	if got, ok := zoneLike(time.FixedZone("odd", 1234), now); ok || got != "UTC" {
		t.Errorf("%s", got)
	}
}

// Deleted days stay deleted after a write, before the next sync has looked at the series.
func TestMicrosoftDeletedDaysStayAway(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	first := berlin(t, time.Now(), 1, 10)
	weeklySeries(t, f, first, 5)
	delete(f.events, "o01")
	f.events["o02"]["type"], f.events["o02"]["subject"], f.events["o02"]["originalStart"] = "exception", "Verlegt", first.AddDate(0, 0, 14).UTC().Format(time.RFC3339)
	f.events["o02"]["start"], f.events["o02"]["end"] = graphAt(first.AddDate(0, 0, 15)), graphAt(first.AddDate(0, 0, 15).Add(time.Hour))
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	eng.msSyncMu.Lock() // no sync comes to help
	defer eng.msSyncMu.Unlock()
	if _, err := eng.Call(ctx, "calendar.update", map[string]any{"calendarId": msCal, "id": msCal + "::m1", "title": "Runde"}); err != nil {
		t.Fatal(err)
	}
	if shown := msShown(t, eng); strings.Count(shown, "Runde") != 3 || strings.Count(shown, "Verlegt") != 1 {
		t.Fatalf("after the new title:\n%s", shown)
	}
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": msCal, "id": msCal + "::o02"}); err != nil {
		t.Fatal(err)
	}
	if shown := msShown(t, eng); strings.Count(shown, "Runde") != 3 || strings.Contains(shown, "Verlegt") {
		t.Fatalf("after deleting the moved day:\n%s", shown)
	}
}

// A new title of the series changes only the series' own key.
func TestMicrosoftSeriesTitleArrives(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	weeklySeries(t, f, berlin(t, time.Now(), 1, 10), 3)
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.events["m1"]["subject"], f.events["m1"]["changeKey"] = "Neuer Name", "k2"
	f.mu.Unlock()
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	if shown := msShown(t, eng); strings.Count(shown, "Neuer Name") != 3 {
		t.Fatalf("%s", shown)
	}
}

// The answer to a write may ignore the zone and body format asked for.
func TestMicrosoftWriteAnswerInAnotherZone(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	f.raw = true
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	at := berlin(t, time.Now(), 2, 9)
	if _, err := eng.Call(ctx, "calendar.create", map[string]any{"calendarId": msCal, "title": "Lauf", "description": "Notiz", "start": at.Format(time.RFC3339), "end": at.Add(time.Hour).Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
	evs, _ := eng.store.ListRawEvents(ctx, []string{msCal})
	if len(evs) != 1 || evs[0].StartUnix != at.Unix() || evs[0].Description != "Notiz" {
		t.Fatalf("%+v", evs)
	}
	if got, ok := (graphTime{DateTime: "2027-07-01T09:00:00.0000000", TimeZone: "W. Europe Standard Time"}).utc(); !ok || got.Hour() != 7 {
		t.Fatalf("%v", got)
	}
}

// Only a room is invited, or the meeting was sent from an alias: both are the user's own.
func TestMicrosoftOwnMeetings(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	at := berlin(t, time.Now(), 1, 9)
	room := map[string]any{"type": "resource", "emailAddress": map[string]any{"address": "raum4@firma.example"}}
	alias := map[string]any{"emailAddress": map[string]any{"name": "Ich", "address": "alias@firma.example"}}
	f.put("e1", "singleInstance", "Raum", at, at.Add(time.Hour), map[string]any{"attendees": []any{room}})
	f.put("e2", "singleInstance", "Alias", at, at.Add(time.Hour), map[string]any{"organizer": alias, "attendees": []any{map[string]any{"type": "required", "emailAddress": map[string]any{"address": "anna@example.org"}}}})
	f.put("e3", "singleInstance", "Aus", at, at.Add(time.Hour), map[string]any{"isCancelled": true})
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": msCal, "id": msCal + "::e1"}); err != nil {
		t.Fatal(err)
	}
	ev, err := eng.store.GetEvent(ctx, msCal, msCal+"::e2")
	if err != nil || !eng.isOwnOrganizer(ev.Organizer, eng.ownEmailSet()) {
		t.Fatalf("organizer %q (%v)", ev.Organizer, err)
	}
	if shown := msShown(t, eng); !strings.Contains(shown, "Abgesagt / Cancelled: Aus") {
		t.Fatalf("%s", shown)
	}
}

func TestMicrosoftImportGoesOnAfterAFailure(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	ics := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\n"
	for _, n := range []string{"1", "2", "3"} {
		ics += "BEGIN:VEVENT\r\nUID:u" + n + "\r\nDTSTAMP:20270101T000000Z\r\nSUMMARY:Lauf " + n + "\r\nDTSTART:2027030" + n + "T090000Z\r\nDTEND:2027030" + n + "T100000Z\r\nEND:VEVENT\r\n"
	}
	cal, _ := eng.store.GetCalendar(ctx, msCal)
	events, err := ParseICS(cal.ID, cal.Name, false, strings.NewReader(ics+"END:VCALENDAR\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	bad := append([]StoredEvent(nil), events...)
	bad[2].RRule = "FREQ=HOURLY" // refused
	if n, err := eng.importMicrosoftEvents(ctx, cal, bad); n != 2 || err == nil || !strings.Contains(err.Error(), "mscal_import_partial: 2/3") {
		t.Fatalf("%d %v", n, err)
	}
	if n, err := eng.importMicrosoftEvents(ctx, cal, events); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if got := strings.Count(f.takeCalls(), "POST"); got != 3 {
		t.Fatalf("%d events made", got)
	}
}

func TestGraphZone(t *testing.T) {
	for tz, want := range map[string]string{"Europe/Berlin": "W. Europe Standard Time", "Europe/Vienna": "W. Europe Standard Time", "UTC": "UTC", "America/New_York": "Eastern Standard Time",
		"Australia/Sydney": "AUS Eastern Standard Time", "Pacific Standard Time (Mexico)": "Pacific Standard Time (Mexico)", "turks and caicos standard time": "Turks and Caicos Standard Time"} {
		loc, err := loadTimezone(tz)
		if err != nil {
			t.Fatal(err)
		}
		if got := graphZone(tz, loc); got != want {
			t.Errorf("%s: %q, want %q", tz, got, want)
		}
	}
}

// Whatever zone an event is in: the clock and the zone sent name the instant it is at.
func TestGraphTimesKeepTheInstant(t *testing.T) {
	was := time.Local
	defer func() { time.Local = was }()
	for _, tz := range []string{"Europe/Berlin", "America/Vancouver", "America/Winnipeg", "America/Edmonton", "Canada/Pacific", "America/Toronto", "Antarctica/Troll", "Asia/Tel_Aviv",
		"Asia/Gaza", "Asia/Kathmandu", "Australia/Lord_Howe", "Africa/Casablanca", "America/St_Johns", "Pacific/Chatham", "Pacific Standard Time", "UTC-03:30", "", "UTC"} {
		if l, err := time.LoadLocation(tz); err == nil {
			time.Local = l // events without a zone are in this one
		}
		for m := range 5 {
			at := time.Date(2026, time.Month(1+6*m), 3, 16, 0, 0, 0, time.UTC)
			for _, rule := range []string{"", "FREQ=DAILY;COUNT=3"} {
				p, err := graphTimes(StoredEvent{StartUnix: at.Unix(), EndUnix: at.Unix() + 3600, StartISO: at.Format(time.RFC3339), EndISO: at.Add(time.Hour).Format(time.RFC3339), StartTZ: tz, RRule: rule})
				if err != nil {
					t.Fatal(err)
				}
				for k, want := range map[string]time.Time{"start": at, "end": at.Add(time.Hour)} {
					sent := p[k].(graphTime)
					if got, ok := sent.utc(); !ok || !got.Equal(want) {
						t.Errorf("%q %s %q: sent %v = %s, want %s", tz, k, rule, sent, got, want)
					}
				}
			}
		}
	}
}

// Halfway through a series: the next try goes on with it, and changes its day instead of adding one.
func TestMicrosoftImportGoesOnWithinASeries(t *testing.T) {
	f, eng := newFakeGraph(t)
	ctx := context.Background()
	if err := eng.SyncMicrosoftCalendar(ctx); err != nil {
		t.Fatal(err)
	}
	cal, _ := eng.store.GetCalendar(ctx, msCal)
	at := time.Date(2027, 3, 1, 9, 0, 0, 0, time.UTC)
	ev := StoredEvent{UID: "u1", Title: "Serie", RRule: "FREQ=WEEKLY;COUNT=3", StartTZ: "UTC", StartISO: at.Format(time.RFC3339), EndISO: at.Add(time.Hour).Format(time.RFC3339), StartUnix: at.Unix(), EndUnix: at.Unix() + 3600}
	day := ev
	day.Title, day.RRule, day.RecurrenceID = "Anders", "", at.AddDate(0, 0, 7).Format(time.RFC3339)
	f.takeCalls()
	bad := day
	bad.RecurrenceID = "?" // stops the first try after the series
	if n, err := eng.importMicrosoftEvents(ctx, cal, []StoredEvent{ev, bad}); n != 1 || err == nil {
		t.Fatalf("%d %v", n, err)
	}
	_, err := eng.importMicrosoftEvents(ctx, cal, []StoredEvent{ev, day})
	if calls := f.takeCalls(); strings.Count(calls, "POST") != 1 {
		t.Fatalf("%v\n%s", err, calls)
	}
}
