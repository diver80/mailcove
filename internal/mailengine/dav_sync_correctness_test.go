package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

const testCalDAVSeriesICS = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//Other//EN
BEGIN:VTIMEZONE
TZID:Europe/Berlin
BEGIN:STANDARD
DTSTART:19701025T030000
RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU
TZOFFSETFROM:+0200
TZOFFSETTO:+0100
END:STANDARD
BEGIN:DAYLIGHT
DTSTART:19700329T020000
RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU
TZOFFSETFROM:+0100
TZOFFSETTO:+0200
END:DAYLIGHT
END:VTIMEZONE
BEGIN:VEVENT
UID:series-1
DTSTAMP:20260101T000000Z
DTSTART;TZID=Europe/Berlin:20270104T100000
DTEND;TZID=Europe/Berlin:20270104T110000
RRULE:FREQ=WEEKLY;COUNT=30
SUMMARY:Weekly sync
CATEGORIES:Work
BEGIN:VALARM
ACTION:DISPLAY
TRIGGER:-PT15M
END:VALARM
END:VEVENT
BEGIN:VEVENT
UID:series-1
DTSTAMP:20260101T000000Z
RECURRENCE-ID;TZID=Europe/Berlin:20270111T100000
DTSTART;TZID=Europe/Berlin:20270111T140000
DTEND;TZID=Europe/Berlin:20270111T150000
SUMMARY:Weekly sync (moved)
END:VEVENT
END:VCALENDAR`

func TestCalDAVSeriesPatchPreservesOverridesTZIDCategoriesAndIfMatch(t *testing.T) {
	var mu sync.Mutex
	type putRecord struct {
		path    string
		ifMatch string
		body    string
	}
	var puts []putRecord
	etagSeq := 1

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "PROPFIND":
			w.WriteHeader(http.StatusNotFound)
		case "REPORT":
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/cal/series-1.ics</d:href><d:propstat><d:prop><d:getetag>"e1"</d:getetag><c:calendar-data>` + testCalDAVSeriesICS + `</c:calendar-data></d:prop></d:propstat></d:response></d:multistatus>`))
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			puts = append(puts, putRecord{path: r.URL.Path, ifMatch: r.Header.Get("If-Match"), body: string(b)})
			etagSeq++
			w.Header().Set("ETag", fmt.Sprintf(`"e%d"`, etagSeq))
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "caldav_series.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(n config.Config) error { cfg = n; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	eng.allowLoopbackICal = true
	ctx := context.Background()

	if _, err := eng.AddCalDAVAccount(ctx, "Work", srv.URL+"/cal/", "u", "p"); err != nil {
		t.Fatal(err)
	}
	calID := cfg.Direct.CalDAVAccounts[0].ID
	evs, err := eng.store.ListRawEvents(ctx, []string{calID})
	if err != nil {
		t.Fatal(err)
	}
	var masterID, exID string
	for _, ev := range evs {
		if ev.RecurrenceID == "" {
			masterID = ev.ID
		} else {
			exID = ev.ID
		}
	}
	if masterID == "" || exID == "" {
		t.Fatalf("expected master and override rows, got %+v", evs)
	}

	// 1. Rename master series.
	if _, err := eng.Call(ctx, "calendar.update", map[string]any{"calendarId": calID, "id": masterID, "title": "Weekly sync (renamed)"}); err != nil {
		t.Fatalf("update master: %v", err)
	}
	// 2. Edit the moved occurrence (override).
	if _, err := eng.Call(ctx, "calendar.update", map[string]any{"calendarId": calID, "id": exID, "location": "Room 2"}); err != nil {
		t.Fatalf("update override: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(puts) != 2 {
		t.Fatalf("expected 2 PUTs, got %d", len(puts))
	}

	p1 := puts[0]
	if p1.path != "/cal/series-1.ics" {
		t.Fatalf("PUT #1 wrong path: %q", p1.path)
	}
	if p1.ifMatch != `"e1"` {
		t.Fatalf("PUT #1 missing/wrong If-Match: %q", p1.ifMatch)
	}
	if strings.Count(p1.body, "BEGIN:VEVENT") != 2 {
		t.Fatalf("PUT #1 dropped override VEVENT:\n%s", p1.body)
	}
	for _, want := range []string{
		"BEGIN:VTIMEZONE",
		"DTSTART;TZID=Europe/Berlin:20270104T100000",
		"DTEND;TZID=Europe/Berlin:20270104T110000",
		"RRULE:FREQ=WEEKLY;COUNT=30",
		"CATEGORIES:Work",
		"BEGIN:VALARM",
		"SUMMARY:Weekly sync (renamed)",
		"RECURRENCE-ID;TZID=Europe/Berlin:20270111T100000",
		"SUMMARY:Weekly sync (moved)",
	} {
		if !strings.Contains(p1.body, want) {
			t.Fatalf("PUT #1 missing %q:\n%s", want, p1.body)
		}
	}

	p2 := puts[1]
	if p2.path != "/cal/series-1.ics" {
		t.Fatalf("PUT #2 wrong path: %q", p2.path)
	}
	if p2.ifMatch != `"e2"` {
		t.Fatalf("PUT #2 expected chained If-Match \"e2\", got %q", p2.ifMatch)
	}
	if strings.Count(p2.body, "BEGIN:VEVENT") != 2 {
		t.Fatalf("PUT #2 dropped master VEVENT:\n%s", p2.body)
	}
	for _, want := range []string{
		"BEGIN:VTIMEZONE",
		"SUMMARY:Weekly sync (renamed)",
		"RRULE:FREQ=WEEKLY;COUNT=30",
		"CATEGORIES:Work",
		"BEGIN:VALARM",
		"RECURRENCE-ID;TZID=Europe/Berlin:20270111T100000",
		"LOCATION:Room 2",
	} {
		if !strings.Contains(p2.body, want) {
			t.Fatalf("PUT #2 missing %q:\n%s", want, p2.body)
		}
	}
}

func TestCalDAVFilenameDiffersFromUIDAndSingleOccurrenceDelete(t *testing.T) {
	var mu sync.Mutex
	var putPaths, delPaths []string
	var lastPutBody string
	currentICS := strings.ReplaceAll(testCalDAVSeriesICS, "UID:series-1", "UID:completely-different-uid@example.org")
	currentETag := `"v1"`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "PROPFIND":
			w.WriteHeader(http.StatusNotFound)
		case "REPORT":
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/cal/opaque-file-42.ics</d:href><d:propstat><d:prop><d:getetag>` + currentETag + `</d:getetag><c:calendar-data>` + currentICS + `</c:calendar-data></d:prop></d:propstat></d:response></d:multistatus>`))
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			putPaths = append(putPaths, r.URL.Path)
			lastPutBody = string(b)
			currentICS = lastPutBody
			currentETag = `"v2"`
			w.Header().Set("ETag", currentETag)
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			delPaths = append(delPaths, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "caldav_href.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(n config.Config) error { cfg = n; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	eng.allowLoopbackICal = true
	ctx := context.Background()

	if _, err := eng.AddCalDAVAccount(ctx, "Work", srv.URL+"/cal/", "u", "p"); err != nil {
		t.Fatal(err)
	}
	calID := cfg.Direct.CalDAVAccounts[0].ID
	evs, _ := eng.store.ListRawEvents(ctx, []string{calID})
	var masterID, exID string
	for _, ev := range evs {
		if ev.RecurrenceID == "" {
			masterID = ev.ID
		} else {
			exID = ev.ID
		}
	}

	// Deleting the moved override must PUT (remove override VEVENT + add EXDATE), NOT DELETE the series.
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": calID, "id": exID}); err != nil {
		t.Fatalf("delete override: %v", err)
	}
	mu.Lock()
	if len(delPaths) != 0 || len(putPaths) != 1 || putPaths[0] != "/cal/opaque-file-42.ics" {
		mu.Unlock()
		t.Fatalf("expected PUT to /cal/opaque-file-42.ics and 0 DELETEs, got puts=%v dels=%v", putPaths, delPaths)
	}
	if strings.Count(lastPutBody, "BEGIN:VEVENT") != 1 || !strings.Contains(lastPutBody, "EXDATE;TZID=Europe/Berlin:20270111T100000") || !strings.Contains(lastPutBody, "CATEGORIES:Work") {
		mu.Unlock()
		t.Fatalf("override delete produced unexpected ICS:\n%s", lastPutBody)
	}
	mu.Unlock()

	// Deleting the whole series must DELETE /cal/opaque-file-42.ics (NOT UID-based path).
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": calID, "id": masterID, "scope": backend.ScopeSeries}); err != nil {
		t.Fatalf("delete series: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(delPaths) != 1 || delPaths[0] != "/cal/opaque-file-42.ics" {
		t.Fatalf("expected DELETE /cal/opaque-file-42.ics, got %v", delPaths)
	}
}

func TestCalDAVConflict412RefetchesWithoutOverwrite(t *testing.T) {
	var mu sync.Mutex
	serverETag := `"e2"`
	serverICS := strings.Replace(testCalDAVSeriesICS, "SUMMARY:Weekly sync\n", "SUMMARY:Phone Edited Title\n", 1)
	overwritten := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "PROPFIND":
			w.WriteHeader(http.StatusNotFound)
		case "REPORT":
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/cal/series-1.ics</d:href><d:propstat><d:prop><d:getetag>"e1"</d:getetag><c:calendar-data>` + testCalDAVSeriesICS + `</c:calendar-data></d:prop></d:propstat></d:response></d:multistatus>`))
		case http.MethodPut, http.MethodDelete:
			if r.Header.Get("If-Match") != serverETag {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			overwritten = true
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
			w.Header().Set("ETag", serverETag)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(serverICS))
		}
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "caldav_412.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(n config.Config) error { cfg = n; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	eng.allowLoopbackICal = true
	ctx := context.Background()

	if _, err := eng.AddCalDAVAccount(ctx, "Work", srv.URL+"/cal/", "u", "p"); err != nil {
		t.Fatal(err)
	}
	calID := cfg.Direct.CalDAVAccounts[0].ID
	evs, _ := eng.store.ListRawEvents(ctx, []string{calID})
	var masterID string
	for _, ev := range evs {
		if ev.RecurrenceID == "" {
			masterID = ev.ID
		}
	}

	// Editing with stale ETag "e1" must get 412, report conflict, NOT overwrite, and refetch "Phone Edited Title".
	_, err = eng.Call(ctx, "calendar.update", map[string]any{"calendarId": calID, "id": masterID, "title": "Stale Desktop Edit"})
	if err == nil || !strings.HasPrefix(err.Error(), "conflict:") {
		t.Fatalf("expected conflict error on 412, got %v", err)
	}
	if overwritten {
		t.Fatalf("server resource was overwritten despite 412")
	}
	refreshed, err := eng.store.GetEvent(ctx, calID, masterID)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Title != "Phone Edited Title" || refreshed.ETag != `"e2"` {
		t.Fatalf("expected refetched server title & ETag, got title=%q etag=%q", refreshed.Title, refreshed.ETag)
	}
}

func TestCardDAVIdentityIsolationRemoteWinsHrefAndDelete(t *testing.T) {
	var mu sync.Mutex
	tel := "222"
	etag := `"c1"`
	type reqLog struct {
		method  string
		path    string
		ifMatch string
		body    string
	}
	var writes []reqLog

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "PROPFIND":
			w.WriteHeader(http.StatusNotFound)
		case "REPORT":
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			fmt.Fprintf(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:card="urn:ietf:params:xml:ns:carddav"><d:response><d:href>/card/a1.vcf</d:href><d:propstat><d:prop><d:getetag>%s</d:getetag><card:address-data>BEGIN:VCARD
VERSION:3.0
UID:server-uid-1
FN:Alice Server
EMAIL:alice@example.org
TEL:%s
BDAY:1990-05-01
END:VCARD</card:address-data></d:prop></d:propstat></d:response></d:multistatus>`, etag, tel)
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			writes = append(writes, reqLog{method: r.Method, path: r.URL.Path, ifMatch: r.Header.Get("If-Match"), body: string(b)})
			etag = `"c3"`
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			writes = append(writes, reqLog{method: r.Method, path: r.URL.Path, ifMatch: r.Header.Get("If-Match")})
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "carddav_id.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(n config.Config) error { cfg = n; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	eng.allowLoopbackICal = true
	ctx := context.Background()

	// 1. Pre-existing local contact with same email & private note.
	local, err := eng.SaveContact(ctx, backend.ContactRecord{
		DisplayName: "Alice Local",
		Email:       "alice@example.org",
		Phone:       "111",
		Notes:       "my private note",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 2. Adding CardDAV account must NOT hijack or merge the local contact.
	if _, err := eng.AddCardDAVAccount(ctx, "Book", srv.URL+"/card/", "u", "p"); err != nil {
		t.Fatal(err)
	}
	gotLocal, err := eng.store.GetContact(ctx, local.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotLocal.AddressBookID != LocalAddressBookID || gotLocal.Phone != "111" || gotLocal.Notes != "my private note" {
		t.Fatalf("local contact was corrupted by CardDAV sync: %+v", gotLocal)
	}

	all, err := eng.ListContacts(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("expected 2 separate contacts (local + carddav), got %d: %+v", len(all), all)
	}
	var davContact backend.ContactRecord
	for _, c := range all {
		if strings.HasPrefix(c.AddressBookID, "carddav:") {
			davContact = c
		}
	}
	if davContact.ID == "" || davContact.Phone != "222" {
		t.Fatalf("expected synced CardDAV contact with phone 222, got %+v", davContact)
	}

	// 3. Remote edit (TEL:333) wins on SyncAllDAV.
	mu.Lock()
	tel = "333"
	etag = `"c2"`
	mu.Unlock()
	if err := eng.SyncAllDAV(ctx); err != nil {
		t.Fatal(err)
	}
	davContact, err = eng.store.GetContact(ctx, davContact.ID)
	if err != nil {
		t.Fatal(err)
	}
	if davContact.Phone != "333" {
		t.Fatalf("expected remote TEL=333 to arrive on sync, got %q", davContact.Phone)
	}

	// 4. Editing CardDAV contact PUTs to stored href /card/a1.vcf with If-Match: "c2",
	// preserves UID & BDAY, and never leaks the local contact's private note.
	davContact.Company = "Edited in MailCove"
	if _, err := eng.SaveContact(ctx, davContact); err != nil {
		t.Fatalf("SaveContact: %v", err)
	}
	mu.Lock()
	if len(writes) != 1 || writes[0].method != http.MethodPut || writes[0].path != "/card/a1.vcf" || writes[0].ifMatch != `"c2"` {
		mu.Unlock()
		t.Fatalf("unexpected CardDAV PUT: %+v", writes)
	}
	if !strings.Contains(writes[0].body, "UID:server-uid-1") || !strings.Contains(writes[0].body, "BDAY:1990-05-01") || strings.Contains(writes[0].body, "my private note") {
		mu.Unlock()
		t.Fatalf("unexpected vCard body:\n%s", writes[0].body)
	}
	mu.Unlock()

	// 5. Removing the CardDAV account removes ONLY the CardDAV contact; local contact survives.
	if err := eng.DeleteCardDAVAccount(ctx, cfg.Direct.CardDAVAccounts[0].ID); err != nil {
		t.Fatal(err)
	}
	after, err := eng.ListContacts(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 || after[0].ID != local.ID || after[0].Notes != "my private note" {
		t.Fatalf("expected local contact to survive CardDAV account removal, got %+v", after)
	}
}

func TestCardDAVConflict412AndDeleteHref(t *testing.T) {
	var mu sync.Mutex
	serverETag := `"e2"`
	serverVCard := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:u-412\r\nFN:Bob Remote\r\nEMAIL:bob@example.org\r\nTEL:999\r\nEND:VCARD\r\n"
	var delPaths []string
	var delIfMatches []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "PROPFIND":
			w.WriteHeader(http.StatusNotFound)
		case "REPORT":
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:card="urn:ietf:params:xml:ns:carddav"><d:response><d:href>/card/custom-bob.vcf</d:href><d:propstat><d:prop><d:getetag>"e1"</d:getetag><card:address-data>BEGIN:VCARD
VERSION:3.0
UID:u-412
FN:Bob Initial
EMAIL:bob@example.org
TEL:100
END:VCARD</card:address-data></d:prop></d:propstat></d:response></d:multistatus>`))
		case http.MethodPut:
			if r.Header.Get("If-Match") != serverETag {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			w.Header().Set("ETag", `"e3"`)
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			delPaths = append(delPaths, r.URL.Path)
			delIfMatches = append(delIfMatches, r.Header.Get("If-Match"))
			if r.Header.Get("If-Match") != serverETag {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			w.Header().Set("Content-Type", "text/vcard")
			w.Header().Set("ETag", serverETag)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(serverVCard))
		}
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "carddav_412.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(n config.Config) error { cfg = n; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	eng.allowLoopbackICal = true
	ctx := context.Background()

	if _, err := eng.AddCardDAVAccount(ctx, "Book", srv.URL+"/card/", "u", "p"); err != nil {
		t.Fatal(err)
	}
	all, _ := eng.ListContacts(ctx, "")
	if len(all) != 1 {
		t.Fatalf("expected 1 contact, got %d", len(all))
	}
	bob := all[0]

	// 1. PUT with stale ETag "e1" -> 412 conflict, refetches "Bob Remote" / TEL 999 / ETag "e2".
	bob.Phone = "555"
	_, err = eng.SaveContact(ctx, bob)
	if err == nil || !strings.HasPrefix(err.Error(), "conflict:") {
		t.Fatalf("expected conflict error on 412 PUT, got %v", err)
	}
	refreshed, err := eng.store.GetContact(ctx, bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.DisplayName != "Bob Remote" || refreshed.Phone != "999" {
		t.Fatalf("expected refetched remote contact, got %+v", refreshed)
	}

	// 2. Delete now succeeds using stored href /card/custom-bob.vcf and fresh If-Match "e2".
	if err := eng.DeleteContact(ctx, bob.ID); err != nil {
		t.Fatalf("DeleteContact after refresh: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(delPaths) != 1 || delPaths[0] != "/card/custom-bob.vcf" || delIfMatches[0] != `"e2"` {
		t.Fatalf("unexpected CardDAV DELETE: paths=%v ifMatches=%v", delPaths, delIfMatches)
	}
}

func TestCardDAVDeleteConflict412KeepsContactAndPendingLocalEditBehavior(t *testing.T) {
	var mu sync.Mutex
	serverETag := `"e1"`
	serverTel := "100"
	putStatus := http.StatusInternalServerError
	delStatus := http.StatusPreconditionFailed

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "PROPFIND":
			w.WriteHeader(http.StatusNotFound)
		case "REPORT":
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			fmt.Fprintf(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:card="urn:ietf:params:xml:ns:carddav"><d:response><d:href>/card/dirty.vcf</d:href><d:propstat><d:prop><d:getetag>%s</d:getetag><card:address-data>BEGIN:VCARD
VERSION:3.0
UID:u-dirty
FN:Carol
EMAIL:carol@example.org
TEL:%s
END:VCARD</card:address-data></d:prop></d:propstat></d:response></d:multistatus>`, serverETag, serverTel)
		case http.MethodPut:
			w.WriteHeader(putStatus)
		case http.MethodDelete:
			w.WriteHeader(delStatus)
		case http.MethodGet:
			w.Header().Set("Content-Type", "text/vcard")
			w.Header().Set("ETag", serverETag)
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:u-dirty\r\nFN:Carol Server\r\nEMAIL:carol@example.org\r\nTEL:%s\r\nEND:VCARD\r\n", serverTel)
		}
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "carddav_dirty.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(n config.Config) error { cfg = n; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	eng.allowLoopbackICal = true
	ctx := context.Background()

	if _, err := eng.AddCardDAVAccount(ctx, "Book", srv.URL+"/card/", "u", "p"); err != nil {
		t.Fatal(err)
	}
	all, _ := eng.ListContacts(ctx, "")
	carol := all[0]

	// 1. Offline/500 failure on SaveContact marks local_dirty=1; syncing while server ETag is
	// unchanged ("e1") preserves the pending local edit.
	carol.Phone = "777"
	if _, err := eng.SaveContact(ctx, carol); err == nil {
		t.Fatalf("expected error on 500 PUT")
	}
	if err := eng.SyncAllDAV(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := eng.store.GetContact(ctx, carol.ID)
	if got.Phone != "777" {
		t.Fatalf("expected pending local edit to survive sync against same ETag, got %q", got.Phone)
	}

	// 2. When server ETag advances to "e2", remote wins on sync.
	mu.Lock()
	serverETag = `"e2"`
	serverTel = "888"
	mu.Unlock()
	if err := eng.SyncAllDAV(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ = eng.store.GetContact(ctx, carol.ID)
	if got.Phone != "888" {
		t.Fatalf("expected remote edit to win when ETag changed, got %q", got.Phone)
	}

	// 3. 412 on DeleteContact must NOT delete the local row and must refetch latest server copy.
	mu.Lock()
	serverETag = `"e3"`
	serverTel = "999"
	mu.Unlock()
	if err := eng.DeleteContact(ctx, carol.ID); err == nil || !strings.HasPrefix(err.Error(), "conflict:") {
		t.Fatalf("expected conflict error on 412 DELETE, got %v", err)
	}
	got, err = eng.store.GetContact(ctx, carol.ID)
	if err != nil {
		t.Fatalf("expected contact to remain after 412 DELETE, got err=%v", err)
	}
	if got.DisplayName != "Carol Server" || got.Phone != "999" {
		t.Fatalf("expected refetched contact after 412 DELETE, got %+v", got)
	}
}

func TestGoogleRecurrenceExceptionsCancelledDSTAndPatch(t *testing.T) {
	var mu sync.Mutex
	var patchBody map[string]any
	syncRound := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/users/me/calendarList"):
			_, _ = w.Write([]byte(`{"items":[{"id":"primary@example.org","summary":"Primary","primary":true,"accessRole":"owner"}]}`))
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/events"):
			syncRound++
			if syncRound == 1 {
				// Full sync: master with RRULE + EXDATE + RDATE + Europe/Berlin timezone,
				// one moved occurrence (Jan 11), one cancelled occurrence (Jan 18).
				_, _ = w.Write([]byte(`{
					"nextSyncToken": "tok-1",
					"items": [
						{
							"id": "m1",
							"iCalUID": "m1@google.com",
							"status": "confirmed",
							"summary": "Weekly",
							"recurrence": [
								"RRULE:FREQ=WEEKLY;COUNT=30",
								"EXDATE;TZID=Europe/Berlin:20270125T100000",
								"RDATE;TZID=Europe/Berlin:20270202T100000"
							],
							"start": {"dateTime": "2027-01-04T10:00:00+01:00", "timeZone": "Europe/Berlin"},
							"end": {"dateTime": "2027-01-04T11:00:00+01:00", "timeZone": "Europe/Berlin"}
						},
						{
							"id": "m1_20270111T090000Z",
							"iCalUID": "m1@google.com",
							"status": "confirmed",
							"summary": "Weekly (moved)",
							"recurringEventId": "m1",
							"originalStartTime": {"dateTime": "2027-01-11T10:00:00+01:00", "timeZone": "Europe/Berlin"},
							"start": {"dateTime": "2027-01-11T14:00:00+01:00", "timeZone": "Europe/Berlin"},
							"end": {"dateTime": "2027-01-11T15:00:00+01:00", "timeZone": "Europe/Berlin"}
						},
						{
							"id": "m1_20270118T090000Z",
							"iCalUID": "m1@google.com",
							"status": "cancelled",
							"recurringEventId": "m1",
							"originalStartTime": {"dateTime": "2027-01-18T10:00:00+01:00", "timeZone": "Europe/Berlin"},
							"start": {},
							"end": {}
						}
					]
				}`))
				return
			}
			// Incremental sync: cancel Feb 1 occurrence.
			_, _ = w.Write([]byte(`{
				"nextSyncToken": "tok-2",
				"items": [
					{
						"id": "m1_20270201T090000Z",
						"iCalUID": "m1@google.com",
						"status": "cancelled",
						"recurringEventId": "m1",
						"originalStartTime": {"dateTime": "2027-02-01T10:00:00+01:00", "timeZone": "Europe/Berlin"},
						"start": {},
						"end": {}
					}
				]
			}`))
		case r.Method == http.MethodPatch:
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &patchBody)
			_, _ = w.Write([]byte(`{
				"id": "m1",
				"iCalUID": "m1@google.com",
				"status": "confirmed",
				"summary": "Weekly Renamed",
				"recurrence": [
					"RRULE:FREQ=WEEKLY;COUNT=30",
					"EXDATE;TZID=Europe/Berlin:20270125T100000",
					"RDATE;TZID=Europe/Berlin:20270202T100000"
				],
				"start": {"dateTime": "2027-01-04T10:00:00+01:00", "timeZone": "Europe/Berlin"},
				"end": {"dateTime": "2027-01-04T11:00:00+01:00", "timeZone": "Europe/Berlin"}
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	cfg.Direct.GoogleCalendar.ClientID = "cid-test"
	cfg.Direct.GoogleCalendar.Enabled = true
	secrets := secretstore.NewMemoryStore()
	tokBytes, _ := json.Marshal(&oauth2.Token{
		AccessToken: "test-access",
		TokenType:   "Bearer",
		Expiry:      time.Now().Add(time.Hour),
	})
	_ = secrets.Set(secretGCalToken, string(tokBytes))

	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "gcal_rec.db"),
		Secrets:      secrets,
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(n config.Config) error { cfg = n; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	eng.gcalAPIBase = srv.URL
	ctx := context.Background()

	// 1. Full sync.
	if err := eng.SyncGoogleCalendar(ctx); err != nil {
		t.Fatalf("SyncGoogleCalendar full: %v", err)
	}
	calID := "gcal:primary@example.org"
	rawEvs, err := eng.store.ListRawEvents(ctx, []string{calID})
	if err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}

	janOut := ExpandEventsInWindow(rawEvs, time.Date(2027, 1, 1, 0, 0, 0, 0, loc), time.Date(2027, 1, 31, 23, 59, 0, 0, loc), 100)
	// Expected in Jan:
	// - Jan 4 10:00 Weekly
	// - Jan 11 14:00 Weekly (moved) — ONLY ONCE, no duplicate 10:00!
	// - Jan 18 ABSENT (cancelled!)
	// - Jan 25 ABSENT (EXDATE!)
	if len(janOut) != 2 {
		t.Fatalf("expected exactly 2 Jan occurrences (Jan 4 + moved Jan 11), got %d: %+v", len(janOut), janOut)
	}
	st0, _ := time.Parse(time.RFC3339, janOut[0].Start)
	st1, _ := time.Parse(time.RFC3339, janOut[1].Start)
	if st0.In(loc).Format("2006-01-02 15:04") != "2027-01-04 10:00" || janOut[0].Title != "Weekly" {
		t.Fatalf("unexpected occurrence #0: %s %q", st0.In(loc), janOut[0].Title)
	}
	if st1.In(loc).Format("2006-01-02 15:04") != "2027-01-11 14:00" || janOut[1].Title != "Weekly (moved)" {
		t.Fatalf("unexpected occurrence #1: %s %q", st1.In(loc), janOut[1].Title)
	}

	// 2. Summer DST check: June occurrence must stay at 10:00 Berlin local time (CEST +02:00), not shift to 11:00!
	junOut := ExpandEventsInWindow(rawEvs, time.Date(2027, 6, 1, 0, 0, 0, 0, loc), time.Date(2027, 6, 10, 0, 0, 0, 0, loc), 100)
	if len(junOut) != 1 {
		t.Fatalf("expected 1 June occurrence, got %d: %+v", len(junOut), junOut)
	}
	stJun, _ := time.Parse(time.RFC3339, junOut[0].Start)
	if got := stJun.In(loc).Format("2006-01-02 15:04"); got != "2027-06-07 10:00" {
		t.Fatalf("DST shift bug: expected 2027-06-07 10:00 Berlin local, got %s (raw %s)", got, junOut[0].Start)
	}

	// 3. Incremental sync cancelling Feb 1 must exclude Feb 1 while keeping Feb 8.
	if err := eng.SyncGoogleCalendar(ctx); err != nil {
		t.Fatalf("SyncGoogleCalendar incremental: %v", err)
	}
	rawEvs2, _ := eng.store.ListRawEvents(ctx, []string{calID})
	febOut := ExpandEventsInWindow(rawEvs2, time.Date(2027, 2, 1, 0, 0, 0, 0, loc), time.Date(2027, 2, 10, 0, 0, 0, 0, loc), 100)
	if len(febOut) != 1 {
		t.Fatalf("expected only Feb 8 after incremental cancel of Feb 1, got %d: %+v", len(febOut), febOut)
	}
	stFeb, _ := time.Parse(time.RFC3339, febOut[0].Start)
	if got := stFeb.In(loc).Format("2006-01-02"); got != "2027-02-08" {
		t.Fatalf("expected Feb 8, got %s", got)
	}

	// 4. PATCH on recurring master must preserve EXDATE + RDATE in recurrence and send timeZone.
	if _, err := eng.Call(ctx, "calendar.update", map[string]any{"calendarId": calID, "id": calID + "::m1", "title": "Weekly Renamed"}); err != nil {
		t.Fatalf("calendar.update google master: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if patchBody == nil {
		t.Fatalf("expected PATCH request")
	}
	startMap, _ := patchBody["start"].(map[string]any)
	endMap, _ := patchBody["end"].(map[string]any)
	if startMap["timeZone"] != "Europe/Berlin" || endMap["timeZone"] != "Europe/Berlin" {
		t.Fatalf("PATCH missing timeZone: start=%v end=%v", startMap, endMap)
	}
	recRaw, _ := patchBody["recurrence"].([]any)
	var recStrs []string
	for _, x := range recRaw {
		if s, ok := x.(string); ok {
			recStrs = append(recStrs, s)
		}
	}
	joined := strings.Join(recStrs, "\n")
	for _, want := range []string{
		"RRULE:FREQ=WEEKLY;COUNT=30",
		"EXDATE;TZID=Europe/Berlin:20270125T100000",
		"RDATE;TZID=Europe/Berlin:20270202T100000",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("PATCH dropped %q from recurrence: %v", want, recStrs)
		}
	}
}

func TestICalSubscriptionStrictlyReadOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/calendar")
		_, _ = w.Write([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:feed-ev-1\r\nDTSTART:20270301T090000Z\r\nDTEND:20270301T100000Z\r\nSUMMARY:Holiday\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "ical_ro.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(n config.Config) error { cfg = n; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	eng.allowLoopbackICal = true
	ctx := context.Background()

	n, err := eng.SyncICalFeed(ctx, config.ICalFeedConfig{
		ID:      "holidays",
		Name:    "Holidays",
		URL:     srv.URL + "/holidays.ics",
		Enabled: true,
	})
	if err != nil || n != 1 {
		t.Fatalf("SyncICalFeed: n=%d err=%v", n, err)
	}
	calID := "ical-holidays"
	cal, err := eng.store.GetCalendar(ctx, calID)
	if err != nil || !cal.ReadOnly {
		t.Fatalf("expected read-only iCal calendar, got %+v err=%v", cal, err)
	}
	if _, err := eng.Call(ctx, "calendar.create", backend.CreateCalendarEventRequest{
		CalendarID: calID, Title: "Inject", Start: "2027-03-02T10:00:00Z", End: "2027-03-02T11:00:00Z",
	}); err == nil || !strings.Contains(err.Error(), "read_only") {
		t.Fatalf("expected read_only on calendar.create, got %v", err)
	}
	if _, err := eng.Call(ctx, "calendar.update", map[string]any{"calendarId": calID, "id": calID + "::feed-ev-1", "title": "Tamper"}); err == nil || !strings.Contains(err.Error(), "read_only") {
		t.Fatalf("expected read_only on calendar.update, got %v", err)
	}
	if _, err := eng.Call(ctx, "calendar.delete", map[string]any{"calendarId": calID, "id": calID + "::feed-ev-1"}); err == nil || !strings.Contains(err.Error(), "read_only") {
		t.Fatalf("expected read_only on calendar.delete, got %v", err)
	}
	if _, err := eng.ImportICSBytes(ctx, calID, []byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:x\r\nDTSTART:20270303T100000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")); err == nil {
		t.Fatalf("expected error importing into read-only iCal subscription")
	}
}
