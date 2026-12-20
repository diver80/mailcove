package mailengine

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

// CardDAVContact holds a parsed vCard contact along with its CardDAV resource identity.
type CardDAVContact struct {
	Contact  backend.ContactRecord
	UID      string
	Href     string
	ETag     string
	RawVCard string
}

func davPropStatOK(status string) bool {
	s := strings.TrimSpace(status)
	return s == "" || strings.Contains(s, " 200") || strings.HasPrefix(s, "200")
}

type davMultistatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href      string        `xml:"href"`
	PropStats []davPropStat `xml:"propstat"`
}

type davPropStat struct {
	Status string  `xml:"status"`
	Prop   davProp `xml:"prop"`
}

type davProp struct {
	ETag         string `xml:"getetag"`
	CalendarData string `xml:"calendar-data"`
	AddressData  string `xml:"address-data"`
}

func validateDAVURL(rawURL string, allowLoopback bool) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", fmt.Errorf("ungültige DAV-URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && !(scheme == "http" && allowLoopback && isLoopbackHost(u.Hostname())) {
		return "", fmt.Errorf("DAV-URL muss https:// verwenden")
	}
	if u.Hostname() == "" {
		return "", fmt.Errorf("DAV-URL ohne Hostname")
	}
	return u.String(), nil
}

// isSameDAVOrigin reports whether targetRaw has the exact same scheme and host(:port) as baseRaw.
// Used to prevent CalDAV/CardDAV discovery, href resolution, or HTTP redirects from sending
// HTTP Basic Auth credentials to a different host or over downgraded HTTP.
func isSameDAVOrigin(baseRaw, targetRaw string) bool {
	bu, err := url.Parse(strings.TrimSpace(baseRaw))
	if err != nil || bu.Scheme == "" || bu.Host == "" {
		return false
	}
	tu, err := url.Parse(strings.TrimSpace(targetRaw))
	if err != nil || tu.Scheme == "" || tu.Host == "" {
		return false
	}
	return strings.EqualFold(bu.Scheme, tu.Scheme) && strings.EqualFold(bu.Host, tu.Host)
}

func isBlockedDAVIP(ip net.IP, allowLoopback bool) bool {
	if ip == nil {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLoopback() {
		return !allowLoopback
	}
	// Block cloud metadata / link-local / multicast / unspecified / CGNAT ranges;
	// keep RFC1918 private LAN addresses allowed so self-hosted HTTPS Nextcloud/Radicale
	// servers on a home or office network continue to work.
	if addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	for _, pfx := range blockedFeedPrefixes {
		if pfx.Contains(addr) {
			return true
		}
	}
	return false
}

func newSafeDAVHTTPClient(timeout time.Duration, baseURL string, allowLoopback bool) *http.Client {
	if timeout <= 0 {
		timeout = 25 * time.Second
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ipa := range ips {
				if isBlockedDAVIP(ipa.IP, allowLoopback) {
					return nil, fmt.Errorf("DAV-Ziel blockiert (nicht erlaubte IP %s)", ipa.IP.String())
				}
			}
			for _, ipa := range ips {
				conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ipa.IP.String(), port))
				if derr == nil {
					return conn, nil
				}
				err = derr
			}
			return nil, err
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("zu viele Weiterleitungen beim DAV-Server")
			}
			if !isSameDAVOrigin(baseURL, req.URL.String()) {
				return fmt.Errorf("DAV-Weiterleitung zu anderem Host oder unsicherem Schema blockiert")
			}
			if _, err := validateDAVURL(req.URL.String(), allowLoopback); err != nil {
				return err
			}
			return nil
		},
	}
}

func davPasswordKey(id string) string {
	return "dav:" + strings.TrimSpace(id)
}

// FetchCalDAVEvents executes a CalDAV calendar-query REPORT against calendarURL and parses
// every returned VCALENDAR component into MailCove StoredEvents.
func FetchCalDAVEvents(ctx context.Context, hc *http.Client, calID, calName, calendarURL, username, password string, allowLoopback bool) ([]StoredEvent, error) {
	safeURL, err := validateDAVURL(calendarURL, allowLoopback)
	if err != nil {
		return nil, err
	}
	if hc == nil {
		hc = newSafeDAVHTTPClient(25*time.Second, safeURL, allowLoopback)
	}
	queryBody := `<?xml version="1.0" encoding="utf-8"?>
<c:calendar-query xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:prop>
    <d:getetag/>
    <c:calendar-data/>
  </d:prop>
  <c:filter>
    <c:comp-filter name="VCALENDAR">
      <c:comp-filter name="VEVENT"/>
    </c:comp-filter>
  </c:filter>
</c:calendar-query>`

	req, err := http.NewRequestWithContext(ctx, "REPORT", safeURL, strings.NewReader(queryBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	req.Header.Set("Depth", "1")
	if username != "" || password != "" {
		req.SetBasicAuth(username, password)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("CalDAV Verbindung fehlgeschlagen: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("CalDAV HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return nil, err
	}

	var ms davMultistatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("CalDAV XML-Antwort nicht lesbar: %w", err)
	}
	var out []StoredEvent
	for _, r := range ms.Responses {
		href := strings.TrimSpace(r.Href)
		var etag, ics string
		for _, ps := range r.PropStats {
			if !davPropStatOK(ps.Status) {
				continue
			}
			if et := strings.TrimSpace(ps.Prop.ETag); et != "" && etag == "" {
				etag = et
			}
			if cd := strings.TrimSpace(ps.Prop.CalendarData); cd != "" && ics == "" {
				ics = cd
			}
		}
		if ics == "" {
			continue
		}
		evs, perr := ParseICS(calID, calName, false, strings.NewReader(ics))
		if perr != nil {
			continue
		}
		for i := range evs {
			evs[i].ETag = etag
			evs[i].Href = href
			evs[i].RawICS = ics
			if evs[i].ExternalID == "" {
				evs[i].ExternalID = href
			}
			out = append(out, evs[i])
		}
	}
	return out, nil
}

// FetchCardDAVContacts executes a CardDAV addressbook-query REPORT against bookURL and returns
// the parsed contact records.
func FetchCardDAVContacts(ctx context.Context, hc *http.Client, bookURL, username, password string, allowLoopback bool) ([]backend.ContactRecord, error) {
	items, err := FetchCardDAVContactsWithMeta(ctx, hc, bookURL, username, password, allowLoopback)
	if err != nil {
		return nil, err
	}
	out := make([]backend.ContactRecord, len(items))
	for i, it := range items {
		out[i] = it.Contact
	}
	return out, nil
}

// FetchCardDAVContactsWithMeta executes a CardDAV addressbook-query REPORT against bookURL and
// returns parsed contacts together with each resource's href, ETag, UID, and raw vCard.
func FetchCardDAVContactsWithMeta(ctx context.Context, hc *http.Client, bookURL, username, password string, allowLoopback bool) ([]CardDAVContact, error) {
	safeURL, err := validateDAVURL(bookURL, allowLoopback)
	if err != nil {
		return nil, err
	}
	if hc == nil {
		hc = newSafeDAVHTTPClient(25*time.Second, safeURL, allowLoopback)
	}
	queryBody := `<?xml version="1.0" encoding="utf-8"?>
<card:addressbook-query xmlns:d="DAV:" xmlns:card="urn:ietf:params:xml:ns:carddav">
  <d:prop>
    <d:getetag/>
    <card:address-data/>
  </d:prop>
</card:addressbook-query>`

	req, err := http.NewRequestWithContext(ctx, "REPORT", safeURL, strings.NewReader(queryBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	req.Header.Set("Depth", "1")
	if username != "" || password != "" {
		req.SetBasicAuth(username, password)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("CardDAV Verbindung fehlgeschlagen: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("CardDAV HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return nil, err
	}
	var ms davMultistatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("CardDAV XML-Antwort nicht lesbar: %w", err)
	}
	var out []CardDAVContact
	for _, r := range ms.Responses {
		href := strings.TrimSpace(r.Href)
		var etag, addrData string
		for _, ps := range r.PropStats {
			if !davPropStatOK(ps.Status) {
				continue
			}
			if et := strings.TrimSpace(ps.Prop.ETag); et != "" && etag == "" {
				etag = et
			}
			if vd := strings.TrimSpace(ps.Prop.AddressData); vd != "" && addrData == "" {
				addrData = vd
			}
		}
		if addrData == "" {
			continue
		}
		parsed, perr := ParseVCFWithMeta(strings.NewReader(addrData))
		if perr != nil {
			continue
		}
		for _, pv := range parsed {
			rawCard := pv.RawVCard
			if len(parsed) == 1 {
				rawCard = addrData
			}
			out = append(out, CardDAVContact{
				Contact:  pv.Contact,
				UID:      pv.UID,
				Href:     href,
				ETag:     etag,
				RawVCard: rawCard,
			})
		}
	}
	return out, nil
}

// AddCalDAVAccount saves a CalDAV calendar subscription (password stored in secretstore) and syncs it immediately.
func (e *Engine) AddCalDAVAccount(ctx context.Context, name, rawURL, username, password string) (int, error) {
	safeURL, err := validateDAVURL(rawURL, e.allowLoopbackICal)
	if err != nil {
		return 0, err
	}
	discovered := discoverDAVCollectionURL(ctx, nil, safeURL, "caldav", username, password, e.allowLoopbackICal)
	if discovered != "" {
		safeURL = discovered
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "CalDAV"
	}
	id := "caldav-" + randomHex(6)
	evs, err := FetchCalDAVEvents(ctx, nil, id, name, safeURL, username, password, e.allowLoopbackICal)
	if err != nil {
		return 0, err
	}
	if password != "" {
		if serr := e.secrets.Set(davPasswordKey(id), password); serr != nil {
			return 0, serr
		}
	}
	if _, err := e.updateConfig(func(cfg *config.Config) error {
		cfg.Direct.CalDAVAccounts = append(cfg.Direct.CalDAVAccounts, config.DAVAccountConfig{
			ID:       id,
			Name:     name,
			URL:      safeURL,
			Username: strings.TrimSpace(username),
			Color:    "#9d1140",
			Enabled:  true,
		})
		return nil
	}); err != nil {
		return 0, err
	}
	_ = e.store.UpsertCalendar(ctx, StoredCalendar{
		ID:       id,
		Name:     name,
		Source:   "caldav",
		Color:    "#9d1140",
		ReadOnly: false,
	})
	if err := e.store.ReplaceCalendarEvents(ctx, id, evs); err != nil {
		return 0, err
	}
	e.emitCalendarChanged()
	return len(evs), nil
}

// AddCardDAVAccount saves a CardDAV address book (password in secretstore) and imports all contacts.
func (e *Engine) AddCardDAVAccount(ctx context.Context, name, rawURL, username, password string) (int, error) {
	safeURL, err := validateDAVURL(rawURL, e.allowLoopbackICal)
	if err != nil {
		return 0, err
	}
	discovered := discoverDAVCollectionURL(ctx, nil, safeURL, "carddav", username, password, e.allowLoopbackICal)
	if discovered != "" {
		safeURL = discovered
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "CardDAV"
	}
	id := "carddav-" + randomHex(6)
	contacts, err := FetchCardDAVContactsWithMeta(ctx, nil, safeURL, username, password, e.allowLoopbackICal)
	if err != nil {
		return 0, err
	}
	if password != "" {
		if serr := e.secrets.Set(davPasswordKey(id), password); serr != nil {
			return 0, serr
		}
	}
	if _, err := e.updateConfig(func(cfg *config.Config) error {
		cfg.Direct.CardDAVAccounts = append(cfg.Direct.CardDAVAccounts, config.DAVAccountConfig{
			ID:       id,
			Name:     name,
			URL:      safeURL,
			Username: strings.TrimSpace(username),
			Enabled:  true,
		})
		return nil
	}); err != nil {
		return 0, err
	}
	imported := 0
	bookID := "carddav:" + id
	for _, ct := range contacts {
		if _, serr := e.store.SyncCardDAVContact(ctx, bookID, ct); serr == nil {
			imported++
		}
	}
	return imported, nil
}

// DeleteCalDAVAccount removes a configured CalDAV calendar, its stored password, and cached events.
func (e *Engine) DeleteCalDAVAccount(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	if _, err := e.updateConfig(func(cfg *config.Config) error {
		kept := cfg.Direct.CalDAVAccounts[:0]
		for _, a := range cfg.Direct.CalDAVAccounts {
			if a.ID != id {
				kept = append(kept, a)
			}
		}
		cfg.Direct.CalDAVAccounts = kept
		return nil
	}); err != nil {
		return err
	}
	_ = e.secrets.Delete(davPasswordKey(id))
	_ = e.store.DeleteCalendar(ctx, id)
	e.emitCalendarChanged()
	return nil
}

// DeleteCardDAVAccount removes a configured CardDAV address book and its stored password.
func (e *Engine) DeleteCardDAVAccount(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	_ = e.store.DeleteContactsByAddressBook(ctx, "carddav:"+id)
	if _, err := e.updateConfig(func(cfg *config.Config) error {
		kept := cfg.Direct.CardDAVAccounts[:0]
		for _, a := range cfg.Direct.CardDAVAccounts {
			if a.ID != id {
				kept = append(kept, a)
			}
		}
		cfg.Direct.CardDAVAccounts = kept
		return nil
	}); err != nil {
		return err
	}
	_ = e.secrets.Delete(davPasswordKey(id))
	return nil
}

// SyncAllDAV synchronizes all configured CalDAV calendars and CardDAV address books.
func (e *Engine) SyncAllDAV(ctx context.Context) error {
	cfg := e.loadConfig()
	var firstErr error
	calChanged := false
	for _, acc := range cfg.Direct.CalDAVAccounts {
		if !acc.Enabled || acc.URL == "" {
			continue
		}
		pass, _ := e.secrets.Get(davPasswordKey(acc.ID))
		evs, ferr := FetchCalDAVEvents(ctx, nil, acc.ID, acc.Name, acc.URL, acc.Username, pass, e.allowLoopbackICal)
		if ferr != nil {
			if firstErr == nil {
				firstErr = ferr
			}
			continue
		}
		_ = e.store.ReplaceCalendarEvents(ctx, acc.ID, evs)
		calChanged = true
	}
	if calChanged {
		e.emitCalendarChanged()
	}
	for _, acc := range cfg.Direct.CardDAVAccounts {
		if !acc.Enabled || acc.URL == "" {
			continue
		}
		pass, _ := e.secrets.Get(davPasswordKey(acc.ID))
		cts, ferr := FetchCardDAVContactsWithMeta(ctx, nil, acc.URL, acc.Username, pass, e.allowLoopbackICal)
		if ferr != nil {
			if firstErr == nil {
				firstErr = ferr
			}
			continue
		}
		bookID := "carddav:" + acc.ID
		keep := make(map[string]bool, len(cts))
		for _, ct := range cts {
			if saved, serr := e.store.SyncCardDAVContact(ctx, bookID, ct); serr == nil {
				keep[saved.ID] = true
			}
		}
		_ = e.store.DeleteMissingAddressBookContacts(ctx, bookID, keep)
	}
	return firstErr
}
