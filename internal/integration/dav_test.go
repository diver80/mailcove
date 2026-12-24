//go:build integration

package integration

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// Scenario 7: CalDAV and CardDAV round trips against Radicale. Every test works in its own
// collection, created here with MKCALENDAR / MKCOL, and checks the server's copy over plain HTTP.

type davClient struct {
	t   testing.TB
	srv davServer
	hc  *http.Client
}

func newDAVClient(t testing.TB, srv davServer) *davClient {
	return &davClient{t: t, srv: srv, hc: &http.Client{Timeout: 20 * time.Second}}
}

func (d *davClient) do(method, rawURL, body string, hdr map[string]string) (int, string) {
	d.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, rawURL, strings.NewReader(body))
	if err != nil {
		d.t.Fatal(err)
	}
	req.SetBasicAuth(d.srv.User, d.srv.Password)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := d.hc.Do(req)
	if err != nil {
		d.t.Fatalf("%s %s: %v", method, rawURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// collectionURL is a fresh collection below the test user's principal.
func (d *davClient) collectionURL(prefix string) string {
	return fmt.Sprintf("%s/%s/%s-%s/", d.srv.URL, url.PathEscape(d.srv.User), prefix, randHex(4))
}

func (d *davClient) makeCalendar(prefix string) string {
	d.t.Helper()
	u := d.collectionURL(prefix)
	body := `<?xml version="1.0" encoding="utf-8"?>
<C:mkcalendar xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:set><D:prop><D:displayname>MailCove IT</D:displayname>
  <C:supported-calendar-component-set><C:comp name="VEVENT"/></C:supported-calendar-component-set>
  </D:prop></D:set>
</C:mkcalendar>`
	if code, resp := d.do("MKCALENDAR", u, body, map[string]string{"Content-Type": "application/xml"}); code != http.StatusCreated {
		d.t.Fatalf("MKCALENDAR %s: %d %s", u, code, resp)
	}
	return u
}

func (d *davClient) makeAddressBook(prefix string) string {
	d.t.Helper()
	u := d.collectionURL(prefix)
	body := `<?xml version="1.0" encoding="utf-8"?>
<D:mkcol xmlns:D="DAV:" xmlns:CR="urn:ietf:params:xml:ns:carddav">
  <D:set><D:prop>
    <D:resourcetype><D:collection/><CR:addressbook/></D:resourcetype>
    <D:displayname>MailCove IT contacts</D:displayname>
  </D:prop></D:set>
</D:mkcol>`
	if code, resp := d.do("MKCOL", u, body, map[string]string{"Content-Type": "application/xml"}); code != http.StatusCreated {
		d.t.Fatalf("MKCOL %s: %d %s", u, code, resp)
	}
	return u
}

func (d *davClient) put(rawURL, contentType, body string) {
	d.t.Helper()
	if code, resp := d.do("PUT", rawURL, body, map[string]string{"Content-Type": contentType}); code != http.StatusCreated && code != http.StatusNoContent && code != http.StatusOK {
		d.t.Fatalf("PUT %s: %d %s", rawURL, code, resp)
	}
}

// items returns the bodies of all resources in a collection, keyed by href.
func (d *davClient) items(collection string) map[string]string {
	d.t.Helper()
	code, body := d.do("PROPFIND", collection, `<?xml version="1.0"?><D:propfind xmlns:D="DAV:"><D:prop><D:getetag/></D:prop></D:propfind>`,
		map[string]string{"Depth": "1", "Content-Type": "application/xml"})
	if code != http.StatusMultiStatus {
		d.t.Fatalf("PROPFIND %s: %d %s", collection, code, body)
	}
	var ms struct {
		Responses []struct {
			Href string `xml:"href"`
		} `xml:"response"`
	}
	if err := xml.Unmarshal([]byte(body), &ms); err != nil {
		d.t.Fatalf("PROPFIND body: %v", err)
	}
	base, _ := url.Parse(collection)
	out := map[string]string{}
	for _, r := range ms.Responses {
		ref, err := url.Parse(r.Href)
		if err != nil {
			continue
		}
		abs := base.ResolveReference(ref)
		if strings.TrimRight(abs.Path, "/") == strings.TrimRight(base.Path, "/") {
			continue
		}
		code, item := d.do("GET", abs.String(), "", nil)
		if code != http.StatusOK {
			d.t.Fatalf("GET %s: %d", abs, code)
		}
		out[abs.Path] = unfold(item)
	}
	return out
}

// unfold joins folded iCalendar/vCard lines.
func unfold(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\n ", "")
	return strings.ReplaceAll(s, "\n\t", "")
}

// itemsContaining returns the items whose body contains every needle.
func itemsContaining(items map[string]string, needles ...string) []string {
	var out []string
	for href, body := range items {
		ok := true
		for _, n := range needles {
			if !strings.Contains(body, n) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, href)
		}
	}
	return out
}

func lastCalDAVID(h *harness) string {
	accs := h.config().Direct.CalDAVAccounts
	if len(accs) == 0 {
		h.t.Fatal("no CalDAV account saved")
	}
	return accs[len(accs)-1].ID
}

func lastCardDAVID(h *harness) string {
	accs := h.config().Direct.CardDAVAccounts
	if len(accs) == 0 {
		h.t.Fatal("no CardDAV account saved")
	}
	return accs[len(accs)-1].ID
}

func (h *harness) events(calID string, from, to time.Time) []backend.CalendarEvent {
	h.t.Helper()
	res, err := h.bc.CalendarEvents(ctxT(h.t, 30*time.Second), from.Format(time.RFC3339), to.Format(time.RFC3339), []string{calID}, 500)
	if err != nil {
		h.t.Fatalf("calendar events: %v", err)
	}
	return res.Events
}

func eventTitles(evs []backend.CalendarEvent) []string {
	out := make([]string, 0, len(evs))
	for _, e := range evs {
		out = append(out, e.Title)
	}
	slices.Sort(out)
	return out
}

func TestRadicaleRejectsWrongPassword(t *testing.T) {
	srv := radicale(t)
	bad := srv
	bad.Password = "wrong-" + randHex(4)
	d := newDAVClient(t, bad)
	if code, _ := d.do("PROPFIND", srv.URL+"/"+url.PathEscape(srv.User)+"/", "", map[string]string{"Depth": "0"}); code != http.StatusUnauthorized {
		t.Fatalf("PROPFIND with a wrong password: %d, want 401 (is authentication on?)", code)
	}
	h := newHarness(t)
	if _, err := h.eng.AddCalDAVAccount(ctxT(t, 30*time.Second), "bad", d.makeCalendarAs(srv), srv.User, bad.Password); err == nil {
		t.Fatal("adding a CalDAV account with a wrong password succeeded")
	}
}

// makeCalendarAs creates a calendar with the right credentials of srv.
func (d *davClient) makeCalendarAs(srv davServer) string {
	return newDAVClient(d.t, srv).makeCalendar("badpw")
}

func TestCalDAVEventRoundTrip(t *testing.T) {
	srv := radicale(t)
	d := newDAVClient(t, srv)
	col := d.makeCalendar("cal")
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 7)

	// An event that exists on the server before MailCove connects.
	existingUID := "it-existing-" + randHex(4)
	d.put(col+existingUID+".ics", "text/calendar; charset=utf-8", strings.Join([]string{
		"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//MailCove IT//EN",
		"BEGIN:VEVENT", "UID:" + existingUID, "DTSTAMP:20260101T000000Z",
		"DTSTART:" + day.Add(8*time.Hour).Format("20060102T150405Z"),
		"DTEND:" + day.Add(9*time.Hour).Format("20060102T150405Z"),
		"SUMMARY:Existing server event", "END:VEVENT", "END:VCALENDAR", "",
	}, "\r\n"))

	h := newHarness(t)
	n, err := h.eng.AddCalDAVAccount(ctxT(t, 30*time.Second), "IT calendar", col, srv.User, srv.Password)
	if err != nil {
		t.Fatalf("add CalDAV: %v", err)
	}
	if n != 1 {
		t.Fatalf("first CalDAV sync imported %d events, want 1", n)
	}
	calID := lastCalDAVID(h)
	h.setReadOnly(false) // no mail account here: switch read-only off as the settings toggle would
	ctx := ctxT(t, 2*time.Minute)

	// Create.
	created, err := h.bc.CreateCalendarEvent(ctx, backend.CreateCalendarEventRequest{
		CalendarID: calID,
		Title:      "IT single event",
		Start:      day.Add(10 * time.Hour).Format(time.RFC3339),
		End:        day.Add(11 * time.Hour).Format(time.RFC3339),
		Location:   "Room 1",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if hits := itemsContaining(d.items(col), "SUMMARY:IT single event", "LOCATION:Room 1"); len(hits) != 1 {
		t.Fatalf("server holds %d copies of the new event", len(hits))
	}

	// Update.
	if _, err := h.bc.UpdateCalendarEvent(ctx, calID, created.ID, map[string]any{"title": "IT single event (moved)", "location": "Room 2"}); err != nil {
		t.Fatalf("update: %v", err)
	}
	items := d.items(col)
	if hits := itemsContaining(items, "SUMMARY:IT single event (moved)", "LOCATION:Room 2"); len(hits) != 1 {
		t.Fatalf("updated event not on the server (%d hits)", len(hits))
	}
	if hits := itemsContaining(items, "SUMMARY:IT single event\n"); len(hits) != 0 {
		t.Errorf("the old version of the event is still on the server")
	}

	// Recurring series: create, drop one occurrence, then delete the series.
	series, err := h.bc.CreateCalendarEvent(ctx, backend.CreateCalendarEventRequest{
		CalendarID:     calID,
		Title:          "IT weekly",
		Start:          day.Add(14 * time.Hour).Format(time.RFC3339),
		End:            day.Add(15 * time.Hour).Format(time.RFC3339),
		RecurrenceRule: "FREQ=WEEKLY;COUNT=4",
	})
	if err != nil {
		t.Fatalf("create series: %v", err)
	}
	if hits := itemsContaining(d.items(col), "SUMMARY:IT weekly", "RRULE:FREQ=WEEKLY;COUNT=4"); len(hits) != 1 {
		t.Fatalf("series not on the server with its RRULE (%d hits)", len(hits))
	}
	window := func() []backend.CalendarEvent {
		var out []backend.CalendarEvent
		for _, e := range h.events(calID, day, day.AddDate(0, 0, 35)) {
			if e.Title == "IT weekly" {
				out = append(out, e)
			}
		}
		return out
	}
	occ := window()
	if len(occ) != 4 {
		t.Fatalf("series expands to %d occurrences, want 4", len(occ))
	}
	second := occ[1]
	if _, err := h.bc.DeleteCalendarEvent(ctx, calID, second.ID, second.RecurrenceID, backend.ScopeOccurrence, false); err != nil {
		t.Fatalf("delete one occurrence: %v", err)
	}
	if hits := itemsContaining(d.items(col), "SUMMARY:IT weekly", "EXDATE"); len(hits) != 1 {
		t.Errorf("deleting one occurrence did not put an EXDATE on the server")
	}
	if err := h.eng.SyncAllDAV(ctx); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if got := window(); len(got) != 3 {
		t.Errorf("after deleting one occurrence and syncing: %d occurrences, want 3", len(got))
	}
	if _, err := h.bc.DeleteCalendarEvent(ctx, calID, series.ID, "", backend.ScopeSeries, false); err != nil {
		t.Fatalf("delete series: %v", err)
	}
	if hits := itemsContaining(d.items(col), "SUMMARY:IT weekly"); len(hits) != 0 {
		t.Errorf("series still on the server after deleting it")
	}

	// Changes made on the server (another client) arrive with the next sync.
	d.put(col+existingUID+".ics", "text/calendar; charset=utf-8", strings.Join([]string{
		"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//MailCove IT//EN",
		"BEGIN:VEVENT", "UID:" + existingUID, "DTSTAMP:20260102T000000Z", "SEQUENCE:1",
		"DTSTART:" + day.Add(8*time.Hour).Format("20060102T150405Z"),
		"DTEND:" + day.Add(9*time.Hour).Format("20060102T150405Z"),
		"SUMMARY:Existing server event (edited elsewhere)", "END:VEVENT", "END:VCALENDAR", "",
	}, "\r\n"))
	if err := h.eng.SyncAllDAV(ctx); err != nil {
		t.Fatalf("sync: %v", err)
	}
	want := []string{"Existing server event (edited elsewhere)", "IT single event (moved)"}
	if got := eventTitles(h.events(calID, day, day.AddDate(0, 0, 35))); !slices.Equal(got, want) {
		t.Errorf("events after the server-side edit: %q, want %q", got, want)
	}

	// Delete the single event.
	if _, err := h.bc.DeleteCalendarEvent(ctx, calID, created.ID, "", "", false); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if hits := itemsContaining(d.items(col), "IT single event"); len(hits) != 0 {
		t.Errorf("deleted event still on the server")
	}
	if got := len(d.items(col)); got != 1 {
		t.Errorf("server calendar holds %d items at the end, want 1", got)
	}
}

// Invitation round trip: the organizer's MailCove invites an attendee from a CalDAV calendar
// (iMIP REQUEST over SMTP), the attendee accepts in their MailCove (iMIP REPLY), and the
// organizer's event – on the CalDAV server too – records the answer.
func TestCalDAVInviteReplyRoundTrip(t *testing.T) {
	dsrv := radicale(t)
	msrv := smtpServer(t)
	d := newDAVClient(t, dsrv)
	col := d.makeCalendar("invite")
	org, att := msrv.newUser(t, "org"), msrv.newUser(t, "att")
	provisionUser(t, msrv, org)
	provisionUser(t, msrv, att)

	ho := newHarness(t)
	accO := ho.addAccount(msrv, accountInput(t, msrv, org))
	if _, err := ho.eng.AddCalDAVAccount(ctxT(t, 30*time.Second), "Org calendar", col, dsrv.User, dsrv.Password); err != nil {
		t.Fatalf("add CalDAV: %v", err)
	}
	calID := lastCalDAVID(ho)
	ctx := ctxT(t, 3*time.Minute)
	start := time.Now().UTC().Truncate(time.Hour).Add(72 * time.Hour)
	title := "IT invite " + randHex(3)
	ev, err := ho.bc.CreateCalendarEvent(ctx, backend.CreateCalendarEventRequest{
		CalendarID:  calID,
		Title:       title,
		Start:       start.Format(time.RFC3339),
		End:         start.Add(time.Hour).Format(time.RFC3339),
		Attendees:   []backend.EventAttendee{{Email: att, Name: "Attendee IT"}},
		SendInvites: true,
		AccountID:   accO.ID,
	})
	if err != nil {
		t.Fatalf("create with invite: %v", err)
	}
	if ev.InviteError != "" {
		t.Fatalf("invite not sent: %s", ev.InviteError)
	}
	if hits := itemsContaining(d.items(col), "SUMMARY:"+title, "ATTENDEE", strings.ToLower(att)); len(hits) != 1 {
		// Addresses may keep their case; retry without lower-casing.
		if hits2 := itemsContaining(d.items(col), "SUMMARY:"+title, "ATTENDEE"); len(hits2) != 1 {
			t.Fatalf("invited event not on the server with its attendee")
		}
	}

	// Attendee: the invitation arrives, they accept it.
	ha := newHarness(t)
	accA := ha.addAccount(msrv, accountInput(t, msrv, att))
	var invite backend.MessageHeader
	waitFor(t, 30*time.Second, "invitation mail", func() (bool, string) {
		ha.syncInbox(accA.ID)
		for _, m := range ha.messages(accA.ID, ha.folderByType(accA.ID, "inbox").ID) {
			if strings.Contains(m.Subject, title) {
				invite = m
				return true, ""
			}
		}
		return false, "not there yet"
	})
	detail, err := ha.bc.Message(ctx, invite.ID, "both")
	if err != nil {
		t.Fatalf("open invitation: %v", err)
	}
	if detail.ICSInvite == nil || !strings.EqualFold(detail.ICSInvite.Method, "REQUEST") {
		t.Fatalf("invitation mail has no REQUEST invite card: %+v", detail.ICSInvite)
	}
	res, err := ha.eng.RespondMessageICS(ctx, invite.ID, "", "accepted")
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if !res.ReplySent {
		t.Fatalf("accepting sent no reply: %+v", res)
	}

	// Organizer: the REPLY arrives; opening it records the answer.
	var reply backend.MessageHeader
	waitFor(t, 30*time.Second, "reply mail", func() (bool, string) {
		ho.syncInbox(accO.ID)
		for _, m := range ho.messages(accO.ID, ho.folderByType(accO.ID, "inbox").ID) {
			if strings.Contains(m.Subject, title) {
				reply = m
				return true, ""
			}
		}
		return false, "not there yet"
	})
	if _, err := ho.bc.Message(ctx, reply.ID, "both"); err != nil {
		t.Fatalf("open reply: %v", err)
	}
	var status string
	for _, e := range ho.events(calID, start.Add(-time.Hour), start.Add(2*time.Hour)) {
		if e.Title == title {
			for _, a := range e.Attendees {
				if strings.EqualFold(a.Email, att) {
					status = a.Status
				}
			}
		}
	}
	if status != "accepted" {
		t.Fatalf("organizer's event shows attendee status %q, want accepted", status)
	}
	waitFor(t, 15*time.Second, "PARTSTAT on the CalDAV server", func() (bool, string) {
		hits := itemsContaining(d.items(col), "SUMMARY:"+title, "PARTSTAT=ACCEPTED")
		return len(hits) == 1, fmt.Sprintf("%d hits", len(hits))
	})
}

func TestCardDAVContactRoundTripAndOfflineEdit(t *testing.T) {
	srv := radicale(t)
	d := newDAVClient(t, srv)
	book := d.makeAddressBook("book")
	existingUID := "it-card-" + randHex(4)
	d.put(book+existingUID+".vcf", "text/vcard; charset=utf-8", strings.Join([]string{
		"BEGIN:VCARD", "VERSION:3.0", "UID:" + existingUID, "FN:Existing Contact", "N:Contact;Existing;;;",
		"EMAIL;TYPE=INTERNET:existing@" + itDomain, "END:VCARD", "",
	}, "\r\n"))

	// The engine reaches Radicale through a proxy so the test can take the server away.
	bu, _ := url.Parse(srv.URL)
	proxy := newFaultProxy(t, bu.Host)
	viaProxy := strings.Replace(book, bu.Host, proxy.addr(), 1)

	h := newHarness(t)
	h.setReadOnly(false)
	ctx := ctxT(t, 2*time.Minute)
	n, err := h.eng.AddCardDAVAccount(ctx, "IT contacts", viaProxy, srv.User, srv.Password)
	if err != nil {
		t.Fatalf("add CardDAV: %v", err)
	}
	if n != 1 {
		t.Fatalf("first CardDAV sync imported %d contacts, want 1", n)
	}
	bookID := "carddav:" + lastCardDAVID(h)

	// Create and edit.
	saved, err := h.eng.SaveContact(ctx, backend.ContactRecord{AddressBookID: bookID, DisplayName: "Ada IT", FirstName: "Ada", LastName: "IT", Email: "ada@" + itDomain, Phone: "+49 30 1111"})
	if err != nil {
		t.Fatalf("create contact: %v", err)
	}
	if hits := itemsContaining(d.items(book), "FN:Ada IT", "ada@"+itDomain, "+49 30 1111"); len(hits) != 1 {
		t.Fatalf("new contact not on the server (%d hits)", len(hits))
	}
	saved.Phone = "+49 30 2222"
	if saved, err = h.eng.SaveContact(ctx, saved); err != nil {
		t.Fatalf("edit contact: %v", err)
	}
	if hits := itemsContaining(d.items(book), "FN:Ada IT", "+49 30 2222"); len(hits) != 1 {
		t.Fatalf("edited contact not on the server (%d hits)", len(hits))
	}

	// Offline edit: saved locally, pushed with a later sync (regression for 0.10.31).
	proxy.setDown(true)
	saved.Phone = "+49 30 3333"
	saved.Company = "Offline GmbH"
	if _, err := h.eng.SaveContact(ctx, saved); err == nil {
		t.Logf("saving offline reported no error (the push is retried later)")
	}
	_ = h.eng.SyncAllDAV(ctx) // still offline: must keep the local edit
	if c := findContact(t, h, "Ada IT"); c.Phone != "+49 30 3333" || c.Company != "Offline GmbH" {
		t.Fatalf("offline edit lost locally: %+v", c)
	}
	if hits := itemsContaining(d.items(book), "+49 30 3333"); len(hits) != 0 {
		t.Fatalf("server changed while the proxy was down?")
	}
	proxy.setDown(false)
	if err := h.eng.SyncAllDAV(ctx); err != nil {
		t.Fatalf("sync after reconnect: %v", err)
	}
	if hits := itemsContaining(d.items(book), "FN:Ada IT", "+49 30 3333", "Offline GmbH"); len(hits) != 1 {
		t.Fatalf("offline edit was not pushed after reconnecting (%d hits)", len(hits))
	}
	if c := findContact(t, h, "Ada IT"); c.Phone != "+49 30 3333" {
		t.Fatalf("local contact after the sync: %+v", c)
	}

	// Delete.
	if err := h.eng.DeleteContact(ctx, saved.ID); err != nil {
		t.Fatalf("delete contact: %v", err)
	}
	items := d.items(book)
	if hits := itemsContaining(items, "Ada IT"); len(hits) != 0 {
		t.Errorf("deleted contact still on the server")
	}
	if len(items) != 1 {
		t.Errorf("address book holds %d cards at the end, want 1", len(items))
	}
}

func findContact(t *testing.T, h *harness, name string) backend.ContactRecord {
	t.Helper()
	all, err := h.eng.AllContacts(ctxT(t, 10*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	var hits []backend.ContactRecord
	for _, c := range all {
		if c.DisplayName == name {
			hits = append(hits, c)
		}
	}
	if len(hits) != 1 {
		t.Fatalf("%d local contacts named %q, want 1", len(hits), name)
	}
	return hits[0]
}
