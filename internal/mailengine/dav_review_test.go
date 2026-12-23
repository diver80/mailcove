package mailengine

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

// fakeDAVServer is a minimal CalDAV (/cal/) + CardDAV (/card/) server that honours
// If-Match / If-None-Match and can be switched "down" (503 for every request).
type fakeDAVServer struct {
	mu         sync.Mutex
	res        map[string]string // path -> body
	etags      map[string]string // path -> etag
	seq        int
	down       bool
	putStatus  int // when non-zero, every PUT is answered with this status
	puts       []fakeDAVPut
	reportHook func(snapshot map[string]string) // called (unlocked) with the REPORT snapshot
	srv        *httptest.Server
}

type fakeDAVPut struct {
	path, ifMatch, ifNoneMatch, auth string
	status                           int
}

func newFakeDAVServer(t *testing.T) *fakeDAVServer {
	f := &fakeDAVServer{res: map[string]string{}, etags: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeDAVServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	if f.down {
		f.mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	switch r.Method {
	case "PROPFIND":
		f.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
	case "REPORT":
		snap := map[string]string{}
		for p, b := range f.res {
			if strings.HasPrefix(p, r.URL.Path) {
				snap[p] = b
			}
		}
		etags := map[string]string{}
		for p := range snap {
			etags[p] = f.etags[p]
		}
		hook := f.reportHook
		f.reportHook = nil
		f.mu.Unlock()
		if hook != nil {
			hook(snap)
		}
		dataTag := "c:calendar-data"
		if strings.HasPrefix(r.URL.Path, "/card/") {
			dataTag = "card:address-data"
		}
		var b strings.Builder
		b.WriteString(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:card="urn:ietf:params:xml:ns:carddav">`)
		for p, body := range snap {
			fmt.Fprintf(&b, `<d:response><d:href>%s</d:href><d:propstat><d:prop><d:getetag>%s</d:getetag><%s>%s</%s></d:prop></d:propstat></d:response>`, p, etags[p], dataTag, body, dataTag)
		}
		b.WriteString(`</d:multistatus>`)
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(b.String()))
	case http.MethodPut:
		defer f.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		rec := fakeDAVPut{path: r.URL.Path, ifMatch: r.Header.Get("If-Match"), ifNoneMatch: r.Header.Get("If-None-Match"), auth: r.Header.Get("Authorization")}
		_, exists := f.res[r.URL.Path]
		switch {
		case f.putStatus != 0:
			rec.status = f.putStatus
		case rec.ifNoneMatch == "*" && exists:
			rec.status = http.StatusPreconditionFailed
		case rec.ifMatch != "" && (!exists || rec.ifMatch != f.etags[r.URL.Path]):
			rec.status = http.StatusPreconditionFailed
		default:
			f.seq++
			f.res[r.URL.Path] = strings.TrimSpace(string(body))
			f.etags[r.URL.Path] = fmt.Sprintf(`"e%d"`, f.seq)
			w.Header().Set("ETag", f.etags[r.URL.Path])
			rec.status = http.StatusCreated
		}
		f.puts = append(f.puts, rec)
		w.WriteHeader(rec.status)
	case http.MethodGet, http.MethodHead:
		defer f.mu.Unlock()
		body, ok := f.res[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("ETag", f.etags[r.URL.Path])
		_, _ = w.Write([]byte(body))
	default:
		f.mu.Unlock()
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *fakeDAVServer) setDown(v bool) {
	f.mu.Lock()
	f.down = v
	f.mu.Unlock()
}

func (f *fakeDAVServer) putsCopy() []fakeDAVPut {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeDAVPut(nil), f.puts...)
}

func newDAVReviewEngine(t *testing.T) (*Engine, *config.Config) {
	t.Helper()
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "dav_review.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(n config.Config) error { cfg = n; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { eng.Close() })
	eng.allowLoopbackICal = true
	return eng, &cfg
}

func TestDAVReviewURLUnderCollection(t *testing.T) {
	col := "https://cloud.example.org/dav/calendars/alice/personal/"
	cases := []struct {
		target string
		strict bool
		want   bool
	}{
		{"https://cloud.example.org/dav/calendars/alice/personal/ev.ics", true, true},
		{"https://cloud.example.org:443/dav/calendars/alice/personal/ev.ics", true, true},
		{"https://CLOUD.example.org/dav/calendars/alice/personal/ev.ics", true, true},
		{"https://cloud.example.org/dav/calendars/alice/personal/", true, false},
		{"https://cloud.example.org/dav/calendars/alice/personal", false, true},
		{"https://cloud.example.org/dav/calendars/alice/other/ev.ics", true, false},
		{"https://cloud.example.org/dav/calendars/alice/personalX/ev.ics", true, false},
		{"https://cloud.example.org/dav/calendars/alice/personal/../other/ev.ics", true, false},
		{"https://cloud.example.org/dav/calendars/alice/personal/%2e%2e/other/ev.ics", true, false},
		{"https://cloud.example.org/dav/calendars/alice/personal//ev.ics", true, false},
		{"http://cloud.example.org/dav/calendars/alice/personal/ev.ics", true, false},
		{"https://cloud.example.org:8443/dav/calendars/alice/personal/ev.ics", true, false},
		{"https://attacker.evil/dav/calendars/alice/personal/ev.ics", true, false},
	}
	for _, c := range cases {
		if got := davURLUnder(col, c.target, c.strict); got != c.want {
			t.Errorf("davURLUnder(%q, strict=%v) = %v, want %v", c.target, c.strict, got, c.want)
		}
	}
}

func TestDAVReviewUIDNeverSteersTargetURL(t *testing.T) {
	col := "https://cloud.example.org/dav/calendars/alice/personal"
	for _, uid := range []string{
		"https://attacker.evil/steal",
		"http://attacker.evil/steal",
		"//attacker.evil/steal",
		"../other-calendar/x.ics",
		"/dav/calendars/alice/other/x.ics",
		"..",
		".hidden",
		"a/b\\c?d#e",
		strings.Repeat("x", 300),
	} {
		for _, ev := range []StoredEvent{
			{UID: uid, ExternalID: uid},                                   // parsed import
			{UID: uid, ExternalID: uid, Href: uid, ETag: `"e1"`},          // hostile server row
			{UID: "ok", ExternalID: "https://attacker.evil/x", ETag: "1"}, // hostile legacy ExternalID
		} {
			target := calDAVTargetURL(col, ev)
			if !davURLUnder(col, target, true) {
				t.Fatalf("calDAVTargetURL(UID=%q, Href=%q) = %q escapes the collection", ev.UID, ev.Href, target)
			}
		}
		if got := davResourceURL(col, uid, ".vcf"); !davURLUnder(col, got, true) || strings.Count(strings.TrimPrefix(got, col+"/"), "/") != 0 {
			t.Fatalf("davResourceURL(%q) = %q, want a single file name inside the collection", uid, got)
		}
		if got := cardDAVTargetURL(col, uid, uid); !davURLUnder(col, got, true) {
			t.Fatalf("cardDAVTargetURL(%q) = %q escapes the collection", uid, got)
		}
	}
	// Plain safe UIDs keep their readable file name; distinct unsafe UIDs never collide.
	if got := davResourceURL(col, "abc-123@example.org", ".ics"); got != col+"/abc-123@example.org.ics" {
		t.Fatalf("safe UID changed: %q", got)
	}
	if davResourceURL(col, "a/b", ".ics") == davResourceURL(col, "a?b", ".ics") {
		t.Fatalf("distinct unsafe UIDs must not map to the same resource")
	}
}

// F1: an invite whose UID is an absolute URL (or a ../ path) must never send the CalDAV
// credentials anywhere else, and a create must not overwrite an existing resource.
func TestDAVReviewImportedInviteUIDCannotLeakCredentials(t *testing.T) {
	var attackerHits atomic.Int32
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attackerHits.Add(1)
		w.WriteHeader(http.StatusCreated)
	}))
	defer attacker.Close()

	dav := newFakeDAVServer(t)
	eng, cfg := newDAVReviewEngine(t)
	ctx := context.Background()
	if _, err := eng.AddCalDAVAccount(ctx, "Work", dav.srv.URL+"/cal/", "alice", "s3cret"); err != nil {
		t.Fatal(err)
	}
	calID := cfg.Direct.CalDAVAccounts[0].ID

	// A resource in another collection of the same user must stay untouched.
	dav.mu.Lock()
	dav.res["/other/x.ics"] = "victim"
	dav.etags["/other/x.ics"] = `"v1"`
	dav.mu.Unlock()

	for i, uid := range []string{attacker.URL + "/steal", "../other/x.ics", "/other/x.ics"} {
		ics := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:" + uid + "\r\n" +
			fmt.Sprintf("DTSTART:202701%02dT100000Z\r\nDTEND:202701%02dT110000Z\r\n", i+5, i+5) +
			"SUMMARY:Invite\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
		if _, err := eng.ImportICSBytes(ctx, calID, []byte(ics)); err != nil {
			t.Fatalf("import UID %q: %v", uid, err)
		}
	}
	if n := attackerHits.Load(); n != 0 {
		t.Fatalf("attacker host received %d request(s) carrying the CalDAV account", n)
	}
	puts := dav.putsCopy()
	if len(puts) != 3 {
		t.Fatalf("expected 3 PUTs to the DAV server, got %+v", puts)
	}
	for _, p := range puts {
		if !strings.HasPrefix(p.path, "/cal/") || strings.Contains(p.path, "..") || strings.Count(p.path, "/") != 2 {
			t.Fatalf("PUT escaped the collection: %q", p.path)
		}
		if p.ifNoneMatch != "*" {
			t.Fatalf("create PUT %q without If-None-Match: *", p.path)
		}
	}
	dav.mu.Lock()
	defer dav.mu.Unlock()
	if dav.res["/other/x.ics"] != "victim" {
		t.Fatalf("resource of another collection was overwritten")
	}
}

// F1 (discovery): a child collection href outside the home set is ignored.
func TestDAVReviewDiscoveryChildMustStayUnderHome(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">` +
			`<d:response><d:href>/home/bob/cal/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/><c:calendar/></d:resourcetype></d:prop></d:propstat></d:response>` +
			`<d:response><d:href>/home/alice/../bob/x/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/><c:calendar/></d:resourcetype></d:prop></d:propstat></d:response>` +
			`</d:multistatus>`))
	}))
	defer srv.Close()
	hc := newSafeDAVHTTPClient(5*time.Second, srv.URL, true)
	if got := findFirstChildCollection(context.Background(), hc, srv.URL+"/home/alice/", "caldav", "u", "p"); got != "" {
		t.Fatalf("child collection outside home accepted: %q", got)
	}
}

// M1 scenario 1: a contact saved while the CardDAV server is unreachable survives the next sync
// and is uploaded (with If-None-Match: *) as soon as the server is back.
func TestDAVReviewOfflineCardDAVContactIsRetriedNotDeleted(t *testing.T) {
	dav := newFakeDAVServer(t)
	eng, cfg := newDAVReviewEngine(t)
	ctx := context.Background()
	if _, err := eng.AddCardDAVAccount(ctx, "Book", dav.srv.URL+"/card/", "alice", "s3cret"); err != nil {
		t.Fatal(err)
	}
	bookID := "carddav:" + cfg.Direct.CardDAVAccounts[0].ID

	dav.setDown(true)
	saved, err := eng.SaveContact(ctx, backend.ContactRecord{AddressBookID: bookID, DisplayName: "Train Contact", Email: "train@example.org"})
	if err == nil {
		t.Fatalf("expected the PUT to fail while the server is down")
	}
	if meta, _ := eng.store.GetContactDAVMeta(ctx, saved.ID); !meta.LocalDirty {
		t.Fatalf("contact saved offline must be marked dirty")
	}

	dav.setDown(false)

	// Back online: the retry uploads the contact and the sync keeps it.
	if err := eng.SyncAllDAV(ctx); err != nil {
		t.Fatalf("SyncAllDAV: %v", err)
	}
	all, _ := eng.store.ListAllContacts(ctx)
	var found []backend.ContactRecord
	for _, c := range all {
		if c.AddressBookID == bookID {
			found = append(found, c)
		}
	}
	if len(found) != 1 || found[0].Email != "train@example.org" {
		t.Fatalf("offline contact lost or duplicated after sync: %+v", found)
	}
	meta, _ := eng.store.GetContactDAVMeta(ctx, found[0].ID)
	if meta.LocalDirty || meta.Href == "" || meta.ETag == "" {
		t.Fatalf("contact not uploaded by the retry: %+v", meta)
	}
	var created bool
	for _, p := range dav.putsCopy() {
		if p.status == http.StatusCreated && p.ifNoneMatch == "*" && strings.HasPrefix(p.path, "/card/") {
			created = true
		}
	}
	if !created {
		t.Fatalf("retry did not create the vCard with If-None-Match: *: %+v", dav.putsCopy())
	}
}

// M1: while the server keeps rejecting the PUT, a dirty contact is never deleted by sync.
func TestDAVReviewDirtyContactSurvivesSyncWhilePutFails(t *testing.T) {
	dav := newFakeDAVServer(t)
	rejectPut := func(v bool) {
		dav.mu.Lock()
		defer dav.mu.Unlock()
		dav.putStatus = 0
		if v {
			dav.putStatus = http.StatusInternalServerError
		}
	}
	eng, cfg := newDAVReviewEngine(t)
	ctx := context.Background()
	if _, err := eng.AddCardDAVAccount(ctx, "Book", dav.srv.URL+"/card/", "alice", "s3cret"); err != nil {
		t.Fatal(err)
	}
	bookID := "carddav:" + cfg.Direct.CardDAVAccounts[0].ID
	rejectPut(true)
	saved, _ := eng.SaveContact(ctx, backend.ContactRecord{AddressBookID: bookID, DisplayName: "Kept", Email: "kept@example.org"})
	for i := 0; i < 2; i++ {
		if err := eng.SyncAllDAV(ctx); err != nil {
			t.Fatalf("SyncAllDAV: %v", err)
		}
	}
	if _, err := eng.store.GetContact(ctx, saved.ID); err != nil {
		t.Fatalf("dirty contact deleted by sync: %v", err)
	}
	if meta, _ := eng.store.GetContactDAVMeta(ctx, saved.ID); !meta.LocalDirty {
		t.Fatalf("contact must stay dirty until a PUT succeeds")
	}
	// Read-only mode: no retry PUT at all, row still kept.
	cfg.Mailbox.ReadOnly = true
	before := len(dav.putsCopy())
	rejectPut(false)
	if err := eng.SyncAllDAV(ctx); err != nil {
		t.Fatalf("SyncAllDAV read-only: %v", err)
	}
	if after := len(dav.putsCopy()); after != before {
		t.Fatalf("read-only sync must not upload dirty contacts (%d -> %d PUTs)", before, after)
	}
	if _, err := eng.store.GetContact(ctx, saved.ID); err != nil {
		t.Fatalf("dirty contact deleted by read-only sync: %v", err)
	}
}

// M1 scenario 2: an offline edit of an existing contact is uploaded with If-Match on the next sync.
func TestDAVReviewOfflineEditIsUploadedWithIfMatch(t *testing.T) {
	dav := newFakeDAVServer(t)
	dav.res["/card/kim.vcf"] = "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:kim-1\r\nFN:Kim\r\nEMAIL:kim@example.org\r\nEND:VCARD"
	dav.etags["/card/kim.vcf"] = `"k1"`
	eng, cfg := newDAVReviewEngine(t)
	ctx := context.Background()
	if _, err := eng.AddCardDAVAccount(ctx, "Book", dav.srv.URL+"/card/", "alice", "s3cret"); err != nil {
		t.Fatal(err)
	}
	bookID := "carddav:" + cfg.Direct.CardDAVAccounts[0].ID
	all, _ := eng.store.ListAllContacts(ctx)
	if len(all) != 1 {
		t.Fatalf("expected the server contact, got %+v", all)
	}
	c := all[0]
	c.Phone = "+49 30 1234"
	dav.setDown(true)
	if _, err := eng.SaveContact(ctx, c); err == nil {
		t.Fatalf("expected offline save to fail the PUT")
	}
	dav.setDown(false)
	if err := eng.SyncAllDAV(ctx); err != nil {
		t.Fatalf("SyncAllDAV: %v", err)
	}
	got, err := eng.store.GetContact(ctx, c.ID)
	if err != nil || got.Phone != "+49 30 1234" || got.AddressBookID != bookID {
		t.Fatalf("offline edit lost: %+v err=%v", got, err)
	}
	dav.mu.Lock()
	body := dav.res["/card/kim.vcf"]
	dav.mu.Unlock()
	if !strings.Contains(body, "1234") {
		t.Fatalf("offline edit not uploaded: %q", body)
	}
	var ok bool
	for _, p := range dav.putsCopy() {
		if p.path == "/card/kim.vcf" && p.ifMatch == `"k1"` && p.status == http.StatusCreated {
			ok = true
		}
	}
	if !ok {
		t.Fatalf("retry PUT without the expected If-Match: %+v", dav.putsCopy())
	}
}

// L2: a CalDAV sync whose REPORT was taken before a concurrent create must not wipe the new event.
func TestDAVReviewSyncDoesNotOverwriteConcurrentWrite(t *testing.T) {
	dav := newFakeDAVServer(t)
	eng, cfg := newDAVReviewEngine(t)
	ctx := context.Background()
	if _, err := eng.AddCalDAVAccount(ctx, "Work", dav.srv.URL+"/cal/", "alice", "s3cret"); err != nil {
		t.Fatal(err)
	}
	calID := cfg.Direct.CalDAVAccounts[0].ID

	started := make(chan struct{})
	release := make(chan struct{})
	dav.mu.Lock()
	dav.reportHook = func(map[string]string) {
		close(started)
		<-release
	}
	dav.mu.Unlock()

	syncDone := make(chan error, 1)
	go func() { syncDone <- eng.SyncAllDAV(ctx) }()
	<-started // the stale (empty) snapshot is taken; now the user creates an event
	raw, err := eng.Call(ctx, "calendar.create", backend.CreateCalendarEventRequest{
		CalendarID: calID, Title: "Fresh", Start: "2027-02-01T10:00:00Z", End: "2027-02-01T11:00:00Z",
	})
	if err != nil {
		close(release)
		t.Fatalf("calendar.create: %v", err)
	}
	close(release)
	if err := <-syncDone; err != nil {
		t.Fatalf("SyncAllDAV: %v", err)
	}
	if !strings.Contains(string(raw), "Fresh") {
		t.Fatalf("unexpected create response: %s", raw)
	}
	evs, err := eng.store.ListRawEvents(ctx, []string{calID})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, ev := range evs {
		if ev.Title == "Fresh" && ev.ETag != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("event created during the sync was wiped by the stale snapshot: %+v", evs)
	}
}

func TestDAVReviewWriteGuard(t *testing.T) {
	var g calDAVWriteGuard
	gen := g.snapshot()
	g.begin()
	if g.runIfQuiet(gen, func() {}) {
		t.Fatal("replace must not run while a write is in flight")
	}
	g.end()
	if g.runIfQuiet(gen, func() {}) {
		t.Fatal("replace must not run after a write finished during the fetch")
	}
	if !g.runIfQuiet(g.snapshot(), func() {}) {
		t.Fatal("replace must run when no write happened")
	}
}
