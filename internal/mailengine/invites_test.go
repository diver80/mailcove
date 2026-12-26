package mailengine

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

func TestEventICSParticipantsRoundTrip(t *testing.T) {
	ev := StoredEvent{
		ID: "local::evt-1", CalendarID: LocalCalendarID, UID: "evt-1@mailcove.local", Title: "Planung",
		StartISO: "2026-12-01T10:00:00Z", EndISO: "2026-12-01T11:00:00Z",
		StartUnix: 1796112000, EndUnix: 1796115600,
		Organizer: "Ich <ich@example.org>",
		Attendees: []backend.EventAttendee{
			{Email: "anna@example.org", Name: "Anna Muster", Status: "accepted"},
			{Email: "ben@example.org", Status: "needsAction"},
		},
		Sequence: 2,
	}
	stored := ExportEventsICS("Persönlich", []StoredEvent{ev})
	if !strings.Contains(stored, "SCHEDULE-AGENT=CLIENT") || strings.Contains(stored, "METHOD:") {
		t.Fatalf("calendar copy must keep the server from scheduling and carry no method:\n%s", stored)
	}
	back, err := ParseICS(LocalCalendarID, "Persönlich", false, strings.NewReader(stored))
	if err != nil || len(back) != 1 {
		t.Fatalf("parse back: %v %d", err, len(back))
	}
	got := back[0]
	if got.Organizer != ev.Organizer || got.Sequence != 2 || len(got.Attendees) != 2 ||
		got.Attendees[0] != ev.Attendees[0] || got.Attendees[1] != ev.Attendees[1] {
		t.Fatalf("participants lost in the round trip: %+v", got)
	}

	req := buildEventsICS("", []StoredEvent{ev}, "REQUEST")
	if !strings.Contains(req, "METHOD:REQUEST") || strings.Contains(req, "BEGIN:VALARM") || strings.Contains(req, "SCHEDULE-AGENT") || !strings.Contains(req, "RSVP=TRUE") {
		t.Fatalf("unexpected invitation payload:\n%s", req)
	}
	cancel := buildEventsICS("", []StoredEvent{occurrenceOf(ev, "2026-12-08T10:00:00Z")}, "CANCEL")
	if !strings.Contains(cancel, "METHOD:CANCEL") || !strings.Contains(cancel, "STATUS:CANCELLED") || !strings.Contains(cancel, "RECURRENCE-ID:20261208T100000Z") {
		t.Fatalf("unexpected cancellation payload:\n%s", cancel)
	}
}

func TestAttendeeListHelpers(t *testing.T) {
	in := []backend.EventAttendee{
		{Email: "Anna <anna@example.org>"}, {Email: "anna@example.org"}, {Email: "nope"},
		{Email: "ich@example.org"}, {Email: "ben@example.org", Name: "ben@example.org"},
	}
	clean := cleanAttendees(in, "ICH@example.org")
	if len(clean) != 2 || clean[0].Email != "anna@example.org" || clean[1].Name != "" {
		t.Fatalf("cleanAttendees: %+v", clean)
	}
	old := []backend.EventAttendee{{Email: "anna@example.org", Status: "accepted"}, {Email: "carl@example.org", Status: "declined"}}
	upd := keepAttendeeAnswers(old, []backend.EventAttendee{{Email: "ANNA@example.org"}, {Email: "dora@example.org"}})
	if upd[0].Status != "accepted" || upd[1].Status != "needsAction" {
		t.Fatalf("keepAttendeeAnswers: %+v", upd)
	}
	if rm := removedAttendees(old, upd); len(rm) != 1 || rm[0].Email != "carl@example.org" {
		t.Fatalf("removedAttendees: %+v", rm)
	}
}

// fakeSMTP is a plain SMTP server on loopback that keeps what it receives.
type fakeSMTP struct {
	addr string
	mu   sync.Mutex
	got  []fakeMail
	// onMail (nil: accept) runs when a mail has arrived; false drops the connection without an answer.
	onMail func() bool
}

type fakeMail struct {
	rcpts []string
	data  string
}

func startFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{addr: ln.Addr().String()}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return f
}

func (f *fakeSMTP) serve(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	say := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
	say("220 fake")
	var cur fakeMail
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			say("250-fake")
			say("250 AUTH PLAIN")
		case strings.HasPrefix(cmd, "AUTH"):
			say("235 ok")
		case strings.HasPrefix(cmd, "MAIL FROM"):
			cur = fakeMail{}
			say("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO"):
			addr := strings.TrimSpace(line[len("RCPT TO:"):])
			addr = strings.Trim(strings.Fields(addr)[0], "<>")
			cur.rcpts = append(cur.rcpts, addr)
			say("250 ok")
		case cmd == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			cur.data = b.String()
			f.mu.Lock()
			f.got = append(f.got, cur)
			f.mu.Unlock()
			if f.onMail != nil && !f.onMail() {
				return
			}
			say("250 queued")
		case cmd == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (f *fakeSMTP) mails() []fakeMail {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeMail(nil), f.got...)
}

// calendarPart is the decoded text/calendar part of a mail built by BuildCalendarMIME.
func calendarPart(t *testing.T, data string) string {
	t.Helper()
	i := strings.Index(data, "Content-Type: text/calendar")
	if i < 0 {
		t.Fatalf("no calendar part:\n%s", data)
	}
	rest := data[i:]
	body := rest[strings.Index(rest, "\r\n\r\n")+4:]
	if j := strings.Index(body, "\r\n--"); j >= 0 {
		body = body[:j]
	}
	dec, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(body, "\r\n", ""))
	if err != nil {
		t.Fatalf("decode calendar part: %v", err)
	}
	return string(dec)
}

func newInviteTestEngine(t *testing.T, smtpAddr string) *Engine {
	t.Helper()
	host, port, _ := net.SplitHostPort(smtpAddr)
	var p int
	for _, c := range port {
		p = p*10 + int(c-'0')
	}
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	cfg.Direct.Accounts = []config.DirectAccount{{
		ID: "acc-1", Name: "Ich", DisplayName: "Ich Selbst", Email: "ich@example.org", Enabled: true,
		IMAPHost: "127.0.0.1", IMAPPort: 1, IMAPTLS: "tls",
		SMTPHost: host, SMTPPort: p, SMTPTLS: "plain",
	}}
	// Like the file: background syncs read and write it, and every load is a copy of its own.
	var mu sync.Mutex
	stored, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	secrets := secretstore.NewMemoryStore()
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "mailcove.db"),
		Secrets:      secrets,
		ConfigLoader: func() (config.Config, error) {
			mu.Lock()
			defer mu.Unlock()
			var c config.Config
			return c, json.Unmarshal(stored, &c)
		},
		ConfigSaver: func(next config.Config) error {
			b, err := json.Marshal(next)
			mu.Lock()
			defer mu.Unlock()
			stored = b
			return err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if err := secrets.Set(eng.accountSecretKey("acc-1"), "pw"); err != nil {
		t.Fatal(err)
	}
	return eng
}

func TestLocalEventInvitationsUpdatesAndCancellation(t *testing.T) {
	smtp := startFakeSMTP(t)
	eng := newInviteTestEngine(t, smtp.addr)
	ctx := context.Background()

	raw, err := eng.Call(ctx, "calendar.create", backend.CreateCalendarEventRequest{
		Title: "Planung", Start: "2026-12-01T10:00:00Z", End: "2026-12-01T11:00:00Z",
		Attendees: []backend.EventAttendee{
			{Email: "anna@example.org", Name: "Anna"}, {Email: "ben@example.org"}, {Email: "ich@example.org"},
		},
		SendInvites: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var res struct{ Event backend.CalendarEvent }
	_ = json.Unmarshal(raw, &res)
	ev := res.Event
	if ev.InviteError != "" || !ev.CanNotify || ev.Organizer != "Ich Selbst <ich@example.org>" || len(ev.Attendees) != 2 {
		t.Fatalf("unexpected created event: %+v", ev)
	}
	mails := smtp.mails()
	if len(mails) != 1 || strings.Join(mails[0].rcpts, ",") != "anna@example.org,ben@example.org" {
		t.Fatalf("expected one invitation to both attendees, got %+v", mails)
	}
	ics := calendarPart(t, mails[0].data)
	if !strings.Contains(mails[0].data, "method=REQUEST") || !strings.Contains(ics, "METHOD:REQUEST") ||
		!strings.Contains(ics, "ORGANIZER;CN=Ich Selbst:mailto:ich@example.org") || !strings.Contains(mails[0].data, "Subject: Einladung: Planung") {
		t.Fatalf("unexpected invitation:\n%s\n%s", mails[0].data, ics)
	}

	// Ben is taken off, Carl added: the remaining get the new version, Ben a cancellation.
	raw, err = eng.Call(ctx, "calendar.update", map[string]any{
		"calendarId": LocalCalendarID, "id": ev.ID, "title": "Planung (neu)", "notify": true,
		"attendees": []map[string]any{{"email": "anna@example.org", "name": "Anna"}, {"email": "carl@example.org"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &res)
	if res.Event.InviteError != "" || len(res.Event.Attendees) != 2 {
		t.Fatalf("unexpected updated event: %+v", res.Event)
	}
	mails = smtp.mails()
	if len(mails) != 3 {
		t.Fatalf("expected update and cancellation mails, got %d", len(mails))
	}
	upd, canc := calendarPart(t, mails[1].data), calendarPart(t, mails[2].data)
	if strings.Join(mails[1].rcpts, ",") != "anna@example.org,carl@example.org" || !strings.Contains(upd, "SEQUENCE:1") || !strings.Contains(upd, "SUMMARY:Planung (neu)") {
		t.Fatalf("unexpected update %v:\n%s", mails[1].rcpts, upd)
	}
	if strings.Join(mails[2].rcpts, ",") != "ben@example.org" || !strings.Contains(canc, "METHOD:CANCEL") || !strings.Contains(canc, "ben@example.org") || strings.Contains(canc, "anna@example.org") {
		t.Fatalf("unexpected cancellation %v:\n%s", mails[2].rcpts, canc)
	}

	// Anna accepts; an older answer opened later does not undo that.
	reply := func(stamp, partstat string) string {
		return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//EN\r\nMETHOD:REPLY\r\nBEGIN:VEVENT\r\nUID:" + ev.ID[len(LocalCalendarID)+2:] +
			"\r\nDTSTAMP:" + stamp + "\r\nDTSTART:20261201T100000Z\r\nSUMMARY:Planung (neu)\r\nATTENDEE;CN=Anna;PARTSTAT=" + partstat +
			":mailto:anna@example.org\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	}
	annaMail := backend.MessageDetail{MessageHeader: backend.MessageHeader{From: "Anna <anna@example.org>"}}
	inv := eng.icsInviteOf(ctx, annaMail, reply("20261126T120000Z", "ACCEPTED"))
	if inv == nil || inv.Method != "REPLY" || inv.ResponseStatus != "accepted" || inv.Attendees[0].Email != "anna@example.org" {
		t.Fatalf("unexpected reply card: %+v", inv)
	}
	_ = eng.icsInviteOf(ctx, annaMail, reply("20261126T080000Z", "DECLINED"))
	// A forged reply from another sender must never change Anna's status.
	eveMail := backend.MessageDetail{MessageHeader: backend.MessageHeader{From: "Eve <eve@evil.org>"}}
	_ = eng.icsInviteOf(ctx, eveMail, reply("20991231T235959Z", "DECLINED"))
	stored, err := eng.store.GetEvent(ctx, LocalCalendarID, ev.ID)
	if err != nil || stored.Attendees[0].Status != "accepted" || stored.Attendees[1].Status != "needsAction" {
		t.Fatalf("answer not recorded or overwritten by an older/spoofed one: %+v err=%v", stored.Attendees, err)
	}

	// Deleting with notify tells everybody still invited.
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": LocalCalendarID, "id": ev.ID, "notify": true}); err != nil {
		t.Fatal(err)
	}
	mails = smtp.mails()
	if len(mails) != 4 || strings.Join(mails[3].rcpts, ",") != "anna@example.org,carl@example.org" || !strings.Contains(calendarPart(t, mails[3].data), "STATUS:CANCELLED") {
		t.Fatalf("expected a cancellation to the remaining attendees, got %d mails", len(mails))
	}
	if acts, _ := eng.ListActivity(ctx, ActivityQuery{Kinds: []string{ActivitySend}}); len(acts) != 4 {
		t.Fatalf("each invitation mail should be in the activity log, got %d", len(acts))
	}
}

func TestInviteCardFallsBackToRecipients(t *testing.T) {
	eng := newInviteTestEngine(t, "127.0.0.1:1")
	invite := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//EN\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:x-1\r\nDTSTAMP:20261126T120000Z\r\nDTSTART:20261201T100000Z\r\nDTEND:20261201T110000Z\r\nSUMMARY:Review\r\nORGANIZER;CN=Olga:mailto:olga@example.org\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	detail := backend.MessageDetail{MessageHeader: backend.MessageHeader{
		ID: "m-1", From: "Olga <olga@example.org>", To: []string{"Ich <ich@example.org>", "Anna <anna@example.org>"}, CC: []string{"olga@example.org"},
	}}
	inv := eng.icsInviteOf(context.Background(), detail, invite)
	if inv == nil || !inv.AttendeesFromMail || len(inv.Attendees) != 2 || inv.Attendees[1].Email != "anna@example.org" || inv.Method != "REQUEST" {
		t.Fatalf("expected the mail's recipients without the organizer: %+v", inv)
	}
}

func TestDeleteInvitationDeclinesToOrganizer(t *testing.T) {
	smtp := startFakeSMTP(t)
	eng := newInviteTestEngine(t, smtp.addr)
	ctx := context.Background()
	inv := StoredEvent{
		ID: LocalCalendarID + "::inv-1", CalendarID: LocalCalendarID, UID: "inv-1@acme", ExternalID: "inv-1@acme", Title: "Refinement",
		StartISO: "2026-12-01T08:30:00Z", EndISO: "2026-12-01T09:30:00Z", StartUnix: 1796113800, EndUnix: 1796117400,
		RRule: "FREQ=WEEKLY", IsRecurring: true, Status: "confirmed",
		Organizer: "Olga <olga@example.org>",
		Attendees: []backend.EventAttendee{{Email: "ich@example.org", Name: "Ich", Status: "accepted"}, {Email: "anna@example.org"}},
	}
	if err := eng.store.UpsertEvent(ctx, inv); err != nil {
		t.Fatal(err)
	}
	raw, _ := eng.Call(ctx, "calendar.events", map[string]any{"start": "2026-11-30T00:00:00Z", "end": "2026-12-02T00:00:00Z"})
	var evs backend.CalendarEventsResponse
	_ = json.Unmarshal(raw, &evs)
	if len(evs.Events) != 1 || !evs.Events[0].CanDecline || evs.Events[0].CanNotify {
		t.Fatalf("an invitation from someone else can be declined, not notified: %+v", evs.Events)
	}

	// One occurrence, declined: a REPLY for that occurrence goes to the organizer.
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": LocalCalendarID, "id": inv.ID, "recurrenceId": "2026-12-01T08:30:00Z", "scope": "occurrence", "notify": true}); err != nil {
		t.Fatal(err)
	}
	mails := smtp.mails()
	if len(mails) != 1 || strings.Join(mails[0].rcpts, ",") != "olga@example.org" {
		t.Fatalf("expected a decline to the organizer, got %+v", mails)
	}
	ics := calendarPart(t, mails[0].data)
	if !strings.Contains(ics, "METHOD:REPLY") || !strings.Contains(ics, "PARTSTAT=DECLINED") || !strings.Contains(ics, "RECURRENCE-ID:20261201T083000Z") ||
		!strings.Contains(ics, "mailto:ich@example.org") || strings.Contains(ics, "anna@example.org") {
		t.Fatalf("unexpected decline:\n%s", ics)
	}

	// The whole series without an answer: nothing is sent.
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": LocalCalendarID, "id": inv.ID, "scope": "series"}); err != nil {
		t.Fatal(err)
	}
	if n := len(smtp.mails()); n != 1 {
		t.Fatalf("deleting without notify must not mail, got %d mails", n)
	}
	if _, err := eng.store.GetEvent(ctx, LocalCalendarID, inv.ID); err == nil {
		t.Fatal("series should be deleted")
	}
}

func TestDeclineGoogleInvitationPatchesOnlyAttendees(t *testing.T) {
	var mu sync.Mutex
	var patched map[string]any
	var patchQuery, deleteQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPatch:
			_ = json.NewDecoder(r.Body).Decode(&patched)
			patchQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{}`))
		case http.MethodDelete:
			deleteQuery = r.URL.RawQuery
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	eng := newInviteTestEngine(t, "127.0.0.1:1")
	ctx := context.Background()
	cfg := eng.loadConfig()
	cfg.Direct.GoogleCalendar = config.GoogleCalendarConfig{Enabled: true, ClientID: "cid", AccountEmail: "ich@gmail.example"}
	_ = eng.saveConfig(cfg)
	eng.gcalAPIBase = srv.URL
	tok, _ := json.Marshal(map[string]any{"access_token": "a", "token_type": "Bearer", "expiry": time.Now().Add(time.Hour)})
	_ = eng.secrets.Set(secretGCalToken, string(tok))
	cal := StoredCalendar{ID: "gcal:primary", Name: "Google", Source: "google", ExternalID: "primary"}
	if err := eng.store.UpsertCalendar(ctx, cal); err != nil {
		t.Fatal(err)
	}
	ev := StoredEvent{
		ID: "gcal:primary::g1", CalendarID: cal.ID, ExternalID: "g1", UID: "g1@google", Title: "Planung",
		StartISO: "2026-12-01T10:00:00Z", EndISO: "2026-12-01T11:00:00Z", StartUnix: 1796119200, EndUnix: 1796122800,
		Organizer: "olga@example.org",
		Attendees: []backend.EventAttendee{{Email: "ich@gmail.example", Status: "accepted"}, {Email: "anna@example.org", Status: "accepted"}},
	}
	_ = eng.store.UpsertEvent(ctx, ev)
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": cal.ID, "id": ev.ID, "notify": true}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	atts, _ := patched["attendees"].([]any)
	if len(patched) != 1 || len(atts) != 2 || !strings.Contains(patchQuery, "sendUpdates=all") {
		t.Fatalf("decline should patch only the attendees with notification: %v ?%s", patched, patchQuery)
	}
	if me, _ := atts[0].(map[string]any); me["responseStatus"] != "declined" {
		t.Fatalf("own answer not declined: %v", atts[0])
	}
	if other, _ := atts[1].(map[string]any); other["responseStatus"] != "accepted" {
		t.Fatalf("other answers must stay: %v", atts[1])
	}
	if !strings.Contains(deleteQuery, "sendUpdates=none") {
		t.Fatalf("removing the declined event must not notify again: ?%s", deleteQuery)
	}
}

func TestCommaDisplayNameAndEXDATEAndFTSQuery(t *testing.T) {
	// RFC-5322 quoting for display names containing commas, unquoted for plain names.
	if got := formatDisplayAttendee("Ich Selbst", "ich@example.org"); got != "Ich Selbst <ich@example.org>" {
		t.Fatalf("plain formatDisplayAttendee = %q", got)
	}
	got := formatDisplayAttendee("Doe, Jane", "jane@example.org")
	if got != `"Doe, Jane" <jane@example.org>` {
		t.Fatalf("comma formatDisplayAttendee = %q", got)
	}
	if att := parseAttendeeAddress(got); att.Email != "jane@example.org" || att.Name != "Doe, Jane" {
		t.Fatalf("parseAttendeeAddress(%q) = %+v", got, att)
	}
	// Legacy unquoted comma name still parses cleanly.
	if att := parseAttendeeAddress("Doe, Jane <jane@example.org>"); att.Email != "jane@example.org" || att.Name != "Doe, Jane" {
		t.Fatalf("legacy unquoted parseAttendeeAddress = %+v", att)
	}

	// EXDATE survives ICS export -> parse round-trip.
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	exICS := ExportEventsICS("Team", []StoredEvent{{
		UID: "ex-1@example.org", Title: "Daily",
		StartISO: start.Format(time.RFC3339), EndISO: start.Add(time.Hour).Format(time.RFC3339),
		StartUnix: start.Unix(), EndUnix: start.Add(time.Hour).Unix(),
		RRule:   "FREQ=DAILY;COUNT=5",
		ExDates: []string{"2026-12-02T09:00:00Z"},
	}})
	if !strings.Contains(exICS, "EXDATE:20261202T090000Z") {
		t.Fatalf("EXDATE missing from exported ICS:\n%s", exICS)
	}
	parsed, err := ParseICS("cal", "Team", false, strings.NewReader(exICS))
	if err != nil || len(parsed) != 1 || len(parsed[0].ExDates) != 1 || parsed[0].ExDates[0] != "2026-12-02T09:00:00Z" {
		t.Fatalf("EXDATE round-trip failed: %+v err=%v", parsed, err)
	}

	// FTS query splits punctuation like slashes and maps field prefixes.
	if q := buildFTSQuery("from:alice@acme.de 123/456 subject:Rechnung"); q != `from_addr:"alice@acme.de"* "123"* "456"* subject:"Rechnung"*` {
		t.Fatalf("buildFTSQuery = %q", q)
	}
}

func TestForwardInlineICSInvitationEndToEnd(t *testing.T) {
	smtp := startFakeSMTP(t)
	eng := newInviteTestEngine(t, smtp.addr)
	ctx := context.Background()

	// Exchange/Teams-style invitation: text/calendar; method=REQUEST inside multipart/alternative
	// with NO Content-Disposition: attachment and NO filename.
	ics := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//Microsoft Corporation//Outlook 16.0//EN",
		"METHOD:REQUEST",
		"BEGIN:VEVENT",
		"UID:teams-fwd-1@example.org",
		"DTSTART:20261127T120000Z",
		"DTEND:20261127T123000Z",
		"SUMMARY:RGMH integration",
		"LOCATION:Microsoft Teams-Besprechung",
		"ORGANIZER;CN=Dominik:mailto:dominik@example.org",
		"ATTENDEE;CN=Ich;PARTSTAT=NEEDS-ACTION:mailto:ich@example.org",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n") + "\r\n"

	origRaw := "From: Dominik <dominik@example.org>\r\n" +
		"To: ich@example.org\r\n" +
		"Subject: RGMH integration\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=\"alt-orig\"\r\n\r\n" +
		"--alt-orig\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"Microsoft Teams-Besprechung\r\n" +
		"--alt-orig\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n\r\n" +
		"<p>Microsoft Teams-Besprechung</p>\r\n" +
		"--alt-orig\r\n" +
		"Content-Type: text/calendar; charset=utf-8; method=REQUEST\r\n\r\n" +
		ics +
		"--alt-orig--\r\n"

	parsedOrig, err := ParseRawMessage([]byte(origRaw))
	if err != nil {
		t.Fatal(err)
	}
	if len(parsedOrig.Attachments) != 0 {
		t.Fatalf("expected inline text/calendar to have 0 regular attachments, got %+v", parsedOrig.Attachments)
	}
	if strings.TrimSpace(parsedOrig.ICSBody) == "" {
		t.Fatal("expected parsedOrig.ICSBody to be populated")
	}

	// Store the source message in SQLite, then forward it with virtual PartName="ics".
	if err := eng.store.UpsertMessage(ctx, StoredMessage{
		ID:          "m-fwd-ics",
		AccountID:   "acc-1",
		FolderID:    "acc-1:INBOX",
		FolderPath:  "INBOX",
		MessageID:   "m-fwd-ics@example.org",
		Subject:     "RGMH integration",
		From:        "Dominik <dominik@example.org>",
		To:          []string{"ich@example.org"},
		DateISO:     "2026-11-27T11:31:00Z",
		DateUnix:    1795692660,
		BodyText:    parsedOrig.BodyText,
		BodyHTML:    parsedOrig.BodyHTML,
		BodyFetched: true,
		HasICS:      true,
		ICSBody:     parsedOrig.ICSBody,
		RawEML:      []byte(origRaw),
	}); err != nil {
		t.Fatal(err)
	}

	_, err = eng.Call(ctx, "compose.send", backend.ComposeRequest{
		AccountID:        "acc-1",
		To:               []string{"kollege@example.org"},
		Subject:          "Fwd: RGMH integration",
		Body:             "Bitte teilnehmen.\n\nMicrosoft Teams-Besprechung",
		BodyHTML:         "<p>Bitte teilnehmen.</p><p>Microsoft Teams-Besprechung</p>",
		ReplyToMessageID: "m-fwd-ics",
		ReplyType:        "forward",
		SourceAttachments: []backend.SourceAttachment{
			{MessageID: "m-fwd-ics", PartName: "ics", Name: "invite.ics"},
		},
	})
	if err != nil {
		t.Fatalf("compose.send forward failed: %v", err)
	}
	mails := smtp.mails()
	if len(mails) != 1 {
		t.Fatalf("expected 1 forwarded mail, got %d", len(mails))
	}
	sentRaw := mails[0].data
	// Must include inline iTIP part (for Outlook/Exchange/Gmail) AND invite.ics attachment.
	if !strings.Contains(sentRaw, "Content-Type: text/calendar; charset=utf-8; method=REQUEST\r\n") {
		t.Fatalf("expected inline iTIP text/calendar alternative in forwarded MIME:\n%s", sentRaw)
	}
	if !strings.Contains(sentRaw, `filename=invite.ics`) && !strings.Contains(sentRaw, `filename="invite.ics"`) {
		t.Fatalf("expected invite.ics attachment in forwarded MIME:\n%s", sentRaw)
	}

	// Re-parse the forwarded email and verify the recipient gets both text and full invitation.
	reParsed, err := ParseRawMessage([]byte(sentRaw))
	if err != nil {
		t.Fatalf("ParseRawMessage on forwarded mail failed: %v", err)
	}
	if !strings.Contains(reParsed.BodyText, "Microsoft Teams-Besprechung") {
		t.Fatalf("forwarded plain text missing: %q", reParsed.BodyText)
	}
	if !strings.Contains(reParsed.ICSBody, "UID:teams-fwd-1@example.org") || ICSMethod(reParsed.ICSBody) != "REQUEST" {
		t.Fatalf("forwarded ICSBody missing or invalid: %q", reParsed.ICSBody)
	}
	evs, err := ParseICS(LocalCalendarID, "Persönlich", false, strings.NewReader(reParsed.ICSBody))
	if err != nil || len(evs) != 1 || evs[0].Title != "RGMH integration" || evs[0].EndUnix-evs[0].StartUnix != 1800 {
		t.Fatalf("forwarded ICS event did not round-trip cleanly: %+v err=%v", evs, err)
	}
	if len(reParsed.Attachments) != 1 || reParsed.Attachments[0].Name != "invite.ics" {
		t.Fatalf("expected 1 invite.ics attachment in forwarded mail, got %+v", reParsed.Attachments)
	}
}
