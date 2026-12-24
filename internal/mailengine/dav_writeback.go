package mailengine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/uniqueid"
)

// discoverDAVCollectionURL resolves a base server URL or /.well-known/{caldav,carddav} endpoint
// into a concrete calendar/addressbook collection URL via PROPFIND when possible, falling back
// cleanly to rawURL when the server already points directly at a collection or refuses discovery.
func discoverDAVCollectionURL(ctx context.Context, hc *http.Client, rawURL, kind, username, password string, allowLoopback bool) string {
	clean, err := validateDAVURL(rawURL, allowLoopback)
	if err != nil {
		return rawURL
	}
	parsed, err := url.Parse(clean)
	if err != nil {
		return clean
	}
	if hc == nil {
		hc = newSafeDAVHTTPClient(15*time.Second, clean, allowLoopback)
	}

	// Probe whether the supplied URL already represents a concrete collection or principal/home.
	probeURL := clean
	if rt, _, homeHref := propfindResource(ctx, hc, probeURL, kind, username, password); rt == kind+"-collection" {
		return probeURL
	} else if homeHref != "" {
		if resolved := resolveDAVHref(probeURL, homeHref); resolved != "" {
			if col := findFirstChildCollection(ctx, hc, resolved, kind, username, password); col != "" {
				return col
			}
			return resolved
		}
	}

	// Try RFC 6764 /.well-known/{caldav,carddav} when user passed bare domain or short path.
	if strings.Trim(parsed.Path, "/") == "" || (!strings.Contains(strings.ToLower(parsed.Path), kind) && !strings.Contains(strings.ToLower(parsed.Path), "calendars") && !strings.Contains(strings.ToLower(parsed.Path), "addressbooks")) {
		wk := fmt.Sprintf("%s://%s/.well-known/%s", parsed.Scheme, parsed.Host, kind)
		if wkURL, verr := validateDAVURL(wk, allowLoopback); verr == nil {
			if _, principalHref, homeHref := propfindResource(ctx, hc, wkURL, kind, username, password); homeHref != "" {
				if resolved := resolveDAVHref(wkURL, homeHref); resolved != "" {
					if col := findFirstChildCollection(ctx, hc, resolved, kind, username, password); col != "" {
						return col
					}
					return resolved
				}
			} else if principalHref != "" {
				pURL := resolveDAVHref(wkURL, principalHref)
				if _, _, h2 := propfindResource(ctx, hc, pURL, kind, username, password); h2 != "" {
					resolved := resolveDAVHref(pURL, h2)
					if col := findFirstChildCollection(ctx, hc, resolved, kind, username, password); col != "" {
						return col
					}
					if resolved != "" {
						return resolved
					}
				}
			}
		}
	}
	return clean
}

func resolveDAVHref(baseRaw, href string) string {
	href = strings.TrimSpace(href)
	if href == "" {
		return ""
	}
	base, err := url.Parse(baseRaw)
	if err != nil {
		return ""
	}
	ref, err := url.Parse(href)
	if err != nil {
		return ""
	}
	resolved := base.ResolveReference(ref).String()
	// Refuse any href that escapes the configured server's scheme or host(:port),
	// so server/ICS-supplied hrefs can never steal HTTP Basic Auth credentials.
	if !isSameDAVOrigin(baseRaw, resolved) {
		return ""
	}
	return resolved
}

func propfindResource(ctx context.Context, hc *http.Client, targetURL, kind, username, password string) (resType, principalHref, homeHref string) {
	homeTag := "C:calendar-home-set"
	homeNS := `xmlns:C="urn:ietf:params:xml:ns:caldav"`
	if kind == "carddav" {
		homeTag = "C:addressbook-home-set"
		homeNS = `xmlns:C="urn:ietf:params:xml:ns:carddav"`
	}
	body := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:" %s>
  <D:prop>
    <D:resourcetype/>
    <D:current-user-principal/>
    <%s/>
  </D:prop>
</D:propfind>`, homeNS, homeTag)
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", targetURL, strings.NewReader(body))
	if err != nil {
		return "", "", ""
	}
	req.Header.Set("Depth", "0")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	if username != "" {
		req.SetBasicAuth(username, password)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", "", ""
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", "", ""
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	return parseDiscoveryPropXML(raw, kind)
}

func parseDiscoveryPropXML(raw []byte, kind string) (resType, principalHref, homeHref string) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var stack []string
	var inHome, inPrincipal, hasCollection, hasDAVKind bool
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			stack = append(stack, name)
			switch name {
			case "collection":
				for _, s := range stack {
					if s == "resourcetype" {
						hasCollection = true
					}
				}
			case "calendar":
				if kind == "caldav" {
					for _, s := range stack {
						if s == "resourcetype" {
							hasDAVKind = true
						}
					}
				}
			case "addressbook":
				if kind == "carddav" {
					for _, s := range stack {
						if s == "resourcetype" {
							hasDAVKind = true
						}
					}
				}
			case "calendar-home-set", "addressbook-home-set":
				inHome = true
			case "current-user-principal":
				inPrincipal = true
			}
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			if name == "calendar-home-set" || name == "addressbook-home-set" {
				inHome = false
			}
			if name == "current-user-principal" {
				inPrincipal = false
			}
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 && stack[len(stack)-1] == "href" {
				val := strings.TrimSpace(string(t))
				if val != "" {
					if inHome && homeHref == "" {
						homeHref = val
					} else if inPrincipal && principalHref == "" {
						principalHref = val
					}
				}
			}
		}
	}
	if hasCollection && hasDAVKind {
		resType = kind + "-collection"
	}
	return resType, principalHref, homeHref
}

func findFirstChildCollection(ctx context.Context, hc *http.Client, homeURL, kind, username, password string) string {
	body := `<?xml version="1.0" encoding="utf-8"?>
<D:propfind xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:CR="urn:ietf:params:xml:ns:carddav">
  <D:prop><D:resourcetype/></D:prop>
</D:propfind>`
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", homeURL, strings.NewReader(body))
	if err != nil {
		return ""
	}
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	if username != "" {
		req.SetBasicAuth(username, password)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return ""
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var href string
	var isKind bool
	var stack []string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			stack = append(stack, name)
			if name == "response" {
				href, isKind = "", false
			}
			if (kind == "caldav" && name == "calendar") || (kind == "carddav" && name == "addressbook") {
				for _, s := range stack {
					if s == "resourcetype" {
						isKind = true
					}
				}
			}
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			if name == "response" && isKind && href != "" {
				// Only accept a child collection below the home set; any other href
				// (other host, other path, dot segments) is skipped.
				if child := resolveDAVHref(homeURL, href); child != "" && davURLUnder(homeURL, child, true) {
					return child
				}
			}
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) >= 2 && stack[len(stack)-1] == "href" && stack[len(stack)-2] == "response" && href == "" {
				href = strings.TrimSpace(string(t))
			}
		}
	}
	return ""
}

func (e *Engine) findCalDAVForCalendar(cal StoredCalendar) (config.DAVAccountConfig, string, bool) {
	cfg := e.loadConfig()
	id := strings.TrimPrefix(cal.ID, "caldav-")
	for _, cd := range cfg.Direct.CalDAVAccounts {
		if cd.ID == cal.ID || cd.ID == id || cal.ExternalID == cd.URL {
			pass, _ := e.secrets.Get(davPasswordKey(cd.ID))
			return cd, pass, true
		}
	}
	return config.DAVAccountConfig{}, "", false
}

func (e *Engine) findCardDAVForBook(bookID string) (config.DAVAccountConfig, string, bool) {
	cfg := e.loadConfig()
	id := strings.TrimPrefix(bookID, "carddav:")
	for _, cd := range cfg.Direct.CardDAVAccounts {
		if cd.ID == bookID || cd.ID == id {
			pass, _ := e.secrets.Get(davPasswordKey(cd.ID))
			return cd, pass, true
		}
	}
	return config.DAVAccountConfig{}, "", false
}

// davResourceURL builds the URL of a new resource inside collectionURL from an item ID (UID).
// The ID is only ever used as a single file name: absolute URLs, rooted paths, "/" and ".."
// can never steer the request elsewhere. IDs that are not already a plain safe file name are
// replaced by a sanitized prefix plus a hash of the full ID, so distinct UIDs never collide.
func davResourceURL(collectionURL, itemID, ext string) string {
	base := strings.TrimRight(strings.TrimSpace(collectionURL), "/")
	raw := strings.ReplaceAll(strings.TrimSpace(itemID), "::", "-")
	name := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == '@' {
			return r
		}
		return '_'
	}, raw)
	switch {
	case raw == "":
		name = uniqueid.New("item-")
	case name != raw || strings.HasPrefix(name, ".") || len(name) > 120:
		sum := sha256.Sum256([]byte(raw))
		prefix := strings.Trim(name, "._")
		if len(prefix) > 40 {
			prefix = strings.Trim(prefix[:40], "._")
		}
		if prefix == "" {
			prefix = "item"
		}
		name = prefix + "-" + hex.EncodeToString(sum[:8])
	}
	if !strings.HasSuffix(strings.ToLower(name), ext) {
		name += ext
	}
	return base + "/" + name
}

// davItemTarget returns targetURL when it is a resource strictly inside the collection cleanCol
// (same scheme, host and port; path below the collection path), or an error otherwise. Every
// request that carries the account's credentials to an item URL is checked with it.
func davItemTarget(cleanCol, targetURL string) (string, error) {
	if targetURL == "" || !davURLUnder(cleanCol, targetURL, true) {
		return "", fmt.Errorf("DAV-Ziel außerhalb der konfigurierten Sammlung blockiert")
	}
	return targetURL, nil
}

func formatIfMatchETag(etag string) string {
	et := strings.TrimSpace(etag)
	if et == "" {
		return ""
	}
	if et == "*" {
		return "*"
	}
	if strings.HasPrefix(et, `W/"`) && strings.HasSuffix(et, `"`) {
		return et
	}
	if strings.HasPrefix(et, `"`) && strings.HasSuffix(et, `"`) && len(et) >= 2 {
		return et
	}
	return `"` + strings.Trim(et, `"`) + `"`
}

func resolveDAVCollectionHref(collectionURL, href string) string {
	href = strings.TrimSpace(href)
	if href == "" {
		return ""
	}
	base := strings.TrimSpace(collectionURL)
	if !strings.HasPrefix(href, "http://") && !strings.HasPrefix(href, "https://") && !strings.HasPrefix(href, "/") && !strings.HasSuffix(base, "/") {
		base += "/"
	}
	return resolveDAVHref(base, href)
}

func davHrefPath(targetURL string) string {
	if u, err := url.Parse(targetURL); err == nil && u.EscapedPath() != "" {
		return u.EscapedPath()
	}
	return targetURL
}

func fetchDAVResourceETag(ctx context.Context, hc *http.Client, targetURL, username, password string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, targetURL, nil)
	if err != nil {
		return ""
	}
	if username != "" || password != "" {
		req.SetBasicAuth(username, password)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return strings.TrimSpace(resp.Header.Get("ETag"))
	}
	return ""
}

func (e *Engine) refetchCalDAVResource(ctx context.Context, hc *http.Client, cal StoredCalendar, cd config.DAVAccountConfig, pass, targetURL, href, uid string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return
	}
	if cd.Username != "" || pass != "" {
		req.SetBasicAuth(cd.Username, pass)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		_ = e.store.DeleteCalendarResourceEvents(ctx, cal.ID, href, uid, "")
		e.emitCalendarChanged()
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return
	}
	ics := strings.TrimSpace(string(raw))
	if ics == "" {
		return
	}
	evs, err := ParseICS(cal.ID, cal.Name, false, strings.NewReader(ics))
	if err != nil {
		return
	}
	newETag := strings.TrimSpace(resp.Header.Get("ETag"))
	resHref := href
	if resHref == "" {
		resHref = davHrefPath(targetURL)
	}
	for i := range evs {
		evs[i].ETag = newETag
		evs[i].Href = resHref
		evs[i].RawICS = ics
		if evs[i].ExternalID == "" {
			evs[i].ExternalID = resHref
		}
	}
	_ = e.store.ReplaceCalendarResourceEvents(ctx, cal.ID, resHref, uid, evs)
	e.emitCalendarChanged()
}

func (e *Engine) refetchCardDAVContact(ctx context.Context, hc *http.Client, bookID, contactID string, cd config.DAVAccountConfig, pass, targetURL, href string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return
	}
	if cd.Username != "" || pass != "" {
		req.SetBasicAuth(cd.Username, pass)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		_ = e.store.DeleteContact(ctx, contactID)
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return
	}
	addrData := strings.TrimSpace(string(raw))
	if addrData == "" {
		return
	}
	parsed, err := ParseVCFWithMeta(strings.NewReader(addrData))
	if err != nil || len(parsed) == 0 {
		return
	}
	resHref := href
	if resHref == "" {
		resHref = davHrefPath(targetURL)
	}
	remote := CardDAVContact{
		Contact:  parsed[0].Contact,
		UID:      parsed[0].UID,
		Href:     resHref,
		ETag:     strings.TrimSpace(resp.Header.Get("ETag")),
		RawVCard: addrData,
	}
	_, _ = e.store.UpdateContactFromRemote(ctx, contactID, bookID, remote)
}

// calDAVTargetURL returns the resource URL for ev inside the collection cleanCol. A server-known
// href is used only when it resolves strictly inside the collection; a path-like ExternalID only
// for rows that came from the server (ETag known). Parsed imports (invites, .ics files) never
// steer the URL: their UID is reduced to a sanitized file name inside the collection.
func calDAVTargetURL(cleanCol string, ev StoredEvent) string {
	if ev.Href != "" {
		if resolved := resolveDAVCollectionHref(cleanCol, ev.Href); resolved != "" && davURLUnder(cleanCol, resolved, true) {
			return resolved
		}
	}
	if ev.ETag != "" && ev.ExternalID != "" && (strings.HasPrefix(ev.ExternalID, "http://") || strings.HasPrefix(ev.ExternalID, "https://") || strings.HasPrefix(ev.ExternalID, "/")) {
		if resolved := resolveDAVCollectionHref(cleanCol, ev.ExternalID); resolved != "" && davURLUnder(cleanCol, resolved, true) {
			return resolved
		}
	}
	return davResourceURL(cleanCol, ev.UID, ".ics")
}

// adoptKnownCalDAVResource fills Href/ETag of an event that carries no server identity (e.g. a
// re-imported invite) from an already synced row with the same UID in the same calendar, so the
// write becomes a conditional update of that resource instead of a blind create.
func (e *Engine) adoptKnownCalDAVResource(ctx context.Context, cal StoredCalendar, ev StoredEvent) StoredEvent {
	if ev.Href != "" || ev.ETag != "" || strings.TrimSpace(ev.UID) == "" {
		return ev
	}
	matches, _ := e.store.FindEventsByUIDOrMatch(ctx, ev.UID, "", 0)
	for _, m := range matches {
		if m.CalendarID == cal.ID && strings.EqualFold(m.UID, ev.UID) && m.Href != "" {
			ev.Href = m.Href
			ev.ETag = m.ETag
			if strings.TrimSpace(ev.RawICS) == "" {
				ev.RawICS = m.RawICS
			}
			return ev
		}
	}
	return ev
}

// pushCalDAVEvent writes or updates ev via HTTP PUT to the CalDAV server and persists it locally.
// For existing resources it patches only the edited VEVENT inside RawICS, sends If-Match when an
// ETag is known, and refetches on 412 Precondition Failed instead of overwriting remote edits.
func (e *Engine) pushCalDAVEvent(ctx context.Context, cal StoredCalendar, ev StoredEvent) (StoredEvent, error) {
	cd, pass, ok := e.findCalDAVForCalendar(cal)
	if !ok {
		return StoredEvent{}, fmt.Errorf("CalDAV-Konto für %q nicht gefunden", cal.Name)
	}
	cleanCol, err := validateDAVURL(cd.URL, e.allowLoopbackICal)
	if err != nil {
		return StoredEvent{}, err
	}
	guard := e.calDAVGuard(cd.ID)
	guard.begin()
	defer guard.end()
	ev = e.adoptKnownCalDAVResource(ctx, cal, ev)
	targetURL, err := davItemTarget(cleanCol, calDAVTargetURL(cleanCol, ev))
	if err != nil {
		return StoredEvent{}, err
	}
	creating := ev.Href == "" && ev.ETag == ""
	payload := patchEventInICS(ev.RawICS, cal.Name, ev)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, strings.NewReader(payload))
	if err != nil {
		return StoredEvent{}, err
	}
	req.Header.Set("Content-Type", "text/calendar; charset=utf-8")
	if ifMatch := formatIfMatchETag(ev.ETag); ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	} else if creating {
		// A new resource must never overwrite an existing one of the same name.
		req.Header.Set("If-None-Match", "*")
	}
	if cd.Username != "" || pass != "" {
		req.SetBasicAuth(cd.Username, pass)
	}
	hc := newSafeDAVHTTPClient(20*time.Second, cleanCol, e.allowLoopbackICal)
	resp, err := hc.Do(req)
	if err != nil {
		return StoredEvent{}, fmt.Errorf("CalDAV PUT fehlgeschlagen: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPreconditionFailed {
		e.refetchCalDAVResource(ctx, hc, cal, cd, pass, targetURL, ev.Href, ev.UID)
		return StoredEvent{}, fmt.Errorf("conflict: event %q was modified on the server; reloaded latest version", ev.Title)
	}
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return StoredEvent{}, fmt.Errorf("CalDAV HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if et := strings.TrimSpace(resp.Header.Get("ETag")); et != "" {
		ev.ETag = et
	} else if headET := fetchDAVResourceETag(ctx, hc, targetURL, cd.Username, pass); headET != "" {
		ev.ETag = headET
	}
	ev.RawICS = payload
	if ev.Href == "" {
		ev.Href = davHrefPath(targetURL)
	}
	if ev.ExternalID == "" {
		if ev.UID != "" {
			ev.ExternalID = ev.UID
		} else {
			ev.ExternalID = ev.Href
		}
	}
	if err := e.store.UpsertEvent(ctx, ev); err != nil {
		return StoredEvent{}, err
	}
	_ = e.store.UpdateCalendarResourceMeta(ctx, cal.ID, ev.Href, ev.UID, ev.ETag, ev.RawICS)
	return ev, nil
}

// deleteCalDAVEvent removes ev via HTTP DELETE from the CalDAV server and from SQLite.
// When ev is a RECURRENCE-ID override inside a multi-VEVENT series resource, it removes only that
// override and adds an EXDATE to the master via PUT + If-Match instead of deleting the whole series.
func (e *Engine) deleteCalDAVEvent(ctx context.Context, cal StoredCalendar, ev StoredEvent) error {
	cd, pass, ok := e.findCalDAVForCalendar(cal)
	if !ok {
		return e.store.DeleteEvent(ctx, cal.ID, ev.ID)
	}
	cleanCol, err := validateDAVURL(cd.URL, e.allowLoopbackICal)
	if err != nil {
		return err
	}
	guard := e.calDAVGuard(cd.ID)
	guard.begin()
	defer guard.end()
	targetURL, err := davItemTarget(cleanCol, calDAVTargetURL(cleanCol, ev))
	if err != nil {
		return err
	}
	hc := newSafeDAVHTTPClient(20*time.Second, cleanCol, e.allowLoopbackICal)

	// Deleting a single RECURRENCE-ID override inside a recurring series resource must remove only
	// that override and add an EXDATE to the master VEVENT, never DELETE the entire .ics resource.
	if ev.RecurrenceID != "" && strings.TrimSpace(ev.RawICS) != "" {
		if patched, remaining, ok := removeOverrideInICS(ev.RawICS, ev.RecurrenceID, ev.AllDay); ok && remaining > 0 {
			req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, strings.NewReader(patched))
			if err != nil {
				return err
			}
			req.Header.Set("Content-Type", "text/calendar; charset=utf-8")
			if ifMatch := formatIfMatchETag(ev.ETag); ifMatch != "" {
				req.Header.Set("If-Match", ifMatch)
			}
			if cd.Username != "" || pass != "" {
				req.SetBasicAuth(cd.Username, pass)
			}
			resp, err := hc.Do(req)
			if err != nil {
				return fmt.Errorf("CalDAV PUT fehlgeschlagen: %w", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusPreconditionFailed {
				e.refetchCalDAVResource(ctx, hc, cal, cd, pass, targetURL, ev.Href, ev.UID)
				return fmt.Errorf("conflict: event %q was modified on the server; reloaded latest version", ev.Title)
			}
			if resp.StatusCode >= 300 {
				msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				return fmt.Errorf("CalDAV HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
			}
			newETag := strings.TrimSpace(resp.Header.Get("ETag"))
			if newETag == "" {
				if headET := fetchDAVResourceETag(ctx, hc, targetURL, cd.Username, pass); headET != "" {
					newETag = headET
				} else {
					newETag = ev.ETag
				}
			}
			if err := e.store.DeleteEvent(ctx, cal.ID, ev.ID); err != nil {
				return err
			}
			if master, merr := e.store.FindCalendarMasterEvent(ctx, cal.ID, ev.Href, ev.UID); merr == nil {
				if !slices.ContainsFunc(master.ExDates, func(ex string) bool { return recurrenceIDMatches(ex, ev.RecurrenceID) }) {
					master.ExDates = append(master.ExDates, ev.RecurrenceID)
				}
				master.ETag = newETag
				master.RawICS = patched
				_ = e.store.UpsertEvent(ctx, master)
			}
			_ = e.store.UpdateCalendarResourceMeta(ctx, cal.ID, ev.Href, ev.UID, newETag, patched)
			return nil
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, targetURL, nil)
	if err != nil {
		return err
	}
	if ifMatch := formatIfMatchETag(ev.ETag); ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	if cd.Username != "" || pass != "" {
		req.SetBasicAuth(cd.Username, pass)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("CalDAV DELETE fehlgeschlagen: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPreconditionFailed {
		e.refetchCalDAVResource(ctx, hc, cal, cd, pass, targetURL, ev.Href, ev.UID)
		return fmt.Errorf("conflict: event %q was modified on the server; reloaded latest version", ev.Title)
	}
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("CalDAV DELETE HTTP %d", resp.StatusCode)
	}
	return e.store.DeleteCalendarResourceEvents(ctx, cal.ID, ev.Href, ev.UID, ev.ID)
}

// pushCardDAVContact uploads a contact vCard via HTTP PUT when its AddressBookID is a CardDAV book.
// Uses stored href, UID, and If-Match ETag when present, and refetches on 412 Precondition Failed.
func (e *Engine) pushCardDAVContact(ctx context.Context, c backend.ContactRecord) error {
	if !strings.HasPrefix(c.AddressBookID, "carddav:") {
		return nil
	}
	// Mark the local row as pending before any network I/O: a dirty row survives the next sync
	// (DeleteMissingAddressBookContacts skips it) and is re-pushed by SyncAllDAV until a PUT
	// succeeds, so a contact saved offline (or a crash mid-push) is never silently dropped.
	_ = e.store.SetContactLocalDirty(ctx, c.ID, true)
	cd, pass, ok := e.findCardDAVForBook(c.AddressBookID)
	if !ok {
		return fmt.Errorf("CardDAV-Adressbuch %q nicht gefunden", c.AddressBookID)
	}
	cleanCol, err := validateDAVURL(cd.URL, e.allowLoopbackICal)
	if err != nil {
		return err
	}
	meta, _ := e.store.GetContactDAVMeta(ctx, c.ID)
	uid := strings.TrimSpace(meta.UID)
	if uid == "" {
		uid = strings.TrimPrefix(c.ID, cd.ID+"::")
	}
	if uid == "" {
		uid = c.Email
	}
	if uid == "" {
		uid = "ct-" + randomHex(8)
	}
	targetURL, err := davItemTarget(cleanCol, cardDAVTargetURL(cleanCol, meta.Href, uid))
	if err != nil {
		return err
	}
	creating := meta.Href == "" && meta.ETag == ""
	vcf := PatchVCard(meta.RawVCard, c, uid)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, strings.NewReader(vcf))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/vcard; charset=utf-8")
	if ifMatch := formatIfMatchETag(meta.ETag); ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	} else if creating {
		// A new vCard must never overwrite an existing resource of the same name.
		req.Header.Set("If-None-Match", "*")
	}
	if cd.Username != "" || pass != "" {
		req.SetBasicAuth(cd.Username, pass)
	}
	hc := newSafeDAVHTTPClient(20*time.Second, cleanCol, e.allowLoopbackICal)
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("CardDAV PUT fehlgeschlagen: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPreconditionFailed {
		e.refetchCardDAVContact(ctx, hc, c.AddressBookID, c.ID, cd, pass, targetURL, meta.Href)
		return fmt.Errorf("conflict: contact %q was modified on the server; reloaded latest version", c.DisplayName)
	}
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("CardDAV HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	newETag := strings.TrimSpace(resp.Header.Get("ETag"))
	if newETag == "" {
		if headET := fetchDAVResourceETag(ctx, hc, targetURL, cd.Username, pass); headET != "" {
			newETag = headET
		} else {
			newETag = meta.ETag
		}
	}
	href := meta.Href
	if href == "" {
		href = davHrefPath(targetURL)
	}
	_ = e.store.SetContactDAVMeta(ctx, c.ID, ContactDAVMeta{
		UID:        uid,
		Href:       href,
		ETag:       newETag,
		RawVCard:   vcf,
		LocalDirty: false,
	})
	return nil
}

// deleteCardDAVContact deletes a contact vCard via HTTP DELETE on the CardDAV server using its
// stored href and If-Match ETag, refetching on 412 Precondition Failed instead of deleting locally.
func (e *Engine) deleteCardDAVContact(ctx context.Context, c backend.ContactRecord) error {
	if !strings.HasPrefix(c.AddressBookID, "carddav:") {
		return nil
	}
	cd, pass, ok := e.findCardDAVForBook(c.AddressBookID)
	if !ok {
		return nil
	}
	cleanCol, err := validateDAVURL(cd.URL, e.allowLoopbackICal)
	if err != nil {
		return err
	}
	meta, _ := e.store.GetContactDAVMeta(ctx, c.ID)
	uid := strings.TrimSpace(meta.UID)
	if uid == "" {
		uid = strings.TrimPrefix(c.ID, cd.ID+"::")
	}
	targetURL, err := davItemTarget(cleanCol, cardDAVTargetURL(cleanCol, meta.Href, uid))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, targetURL, nil)
	if err != nil {
		return err
	}
	if ifMatch := formatIfMatchETag(meta.ETag); ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	if cd.Username != "" || pass != "" {
		req.SetBasicAuth(cd.Username, pass)
	}
	hc := newSafeDAVHTTPClient(20*time.Second, cleanCol, e.allowLoopbackICal)
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("CardDAV DELETE fehlgeschlagen: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPreconditionFailed {
		e.refetchCardDAVContact(ctx, hc, c.AddressBookID, c.ID, cd, pass, targetURL, meta.Href)
		return fmt.Errorf("conflict: contact %q was modified on the server; reloaded latest version", c.DisplayName)
	}
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("CardDAV DELETE HTTP %d", resp.StatusCode)
	}
	return nil
}

// cardDAVTargetURL returns the vCard resource URL: the stored server href when it resolves
// strictly inside the address book collection, otherwise a sanitized UID file name inside it.
func cardDAVTargetURL(cleanCol, href, uid string) string {
	if href != "" {
		if resolved := resolveDAVCollectionHref(cleanCol, href); resolved != "" && davURLUnder(cleanCol, resolved, true) {
			return resolved
		}
	}
	return davResourceURL(cleanCol, uid, ".vcf")
}

// retryDirtyCardDAVContacts re-pushes contacts of bookID that still carry local_dirty=1 (saved
// while offline or after a failed PUT). It uses the normal conditional PUT (If-Match / If-None-Match),
// so a 412 runs the existing refetch (server wins, as for online edits). It does nothing in
// read-only mode (the rows stay dirty and are preserved) and stops at the first transport error
// so an offline device does not wait for one timeout per contact.
func (e *Engine) retryDirtyCardDAVContacts(ctx context.Context, bookID string) {
	if e.requireWritable() != nil {
		return
	}
	dirty, err := e.store.ListDirtyAddressBookContacts(ctx, bookID)
	if err != nil {
		return
	}
	for _, c := range dirty {
		if ctx.Err() != nil {
			return
		}
		if perr := e.pushCardDAVContact(ctx, c); perr != nil {
			var uerr *url.Error
			if errors.As(perr, &uerr) {
				return
			}
		}
	}
}

// FormatSingleVCardWithUID returns a vCard 3.0 payload including a stable UID line for CardDAV PUT.
func FormatSingleVCardWithUID(c backend.ContactRecord, uid string) string {
	raw := FormatVCF([]backend.ContactRecord{c})
	if uid == "" {
		return raw
	}
	return strings.Replace(raw, "VERSION:3.0\r\n", "VERSION:3.0\r\nUID:"+cleanVCardSingleLine(uid)+"\r\n", 1)
}
