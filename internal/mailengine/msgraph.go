package mailengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/oauth2"

	"github.com/diver80/mailcove/internal/config"
)

// Microsoft 365 / Outlook.com calendars over Microsoft Graph: sign-in and requests. Syncing is in
// msgraph_sync.go, writing in msgraph_write.go, series rules in msgraph_recurrence.go.

const (
	graphDefaultBase  = "https://graph.microsoft.com/v1.0"
	graphScope        = "https://graph.microsoft.com/Calendars.ReadWrite"
	secretMSCalToken  = "mscal:token"
	sourceMicrosoft   = "microsoft"
	msCalendarColor   = "#4f8fd9"
	graphMaxRetryWait = 30 * time.Second
)

// errMSCalReauth: the Microsoft sign-in must be renewed.
var errMSCalReauth = errors.New("mscal_reauth")

// errMSCalNotifies: Microsoft mails the attendees about this change whatever the app asks for, and
// the user did not agree to that.
var errMSCalNotifies = errors.New("mscal_notifies")

// errMSCalTeamsBody: the notes of a Teams meeting hold its join information.
var errMSCalTeamsBody = errors.New("mscal_teams_notes")

// serverInvites reports whether calendars of source mail invitations and changes themselves.
func serverInvites(source string) bool { return source == "google" || source == sourceMicrosoft }

// MicrosoftCalStatus is the connection state of the Microsoft calendars for the settings.
type MicrosoftCalStatus struct {
	Connected    bool
	ClientID     string
	Tenant       string
	AccountEmail string
	CalendarNum  int
	LastSync     string
	// SigningIn: the browser is open for the sign-in, or its first sync runs.
	SigningIn bool
	Error     string
}

var tenantRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

func (e *Engine) msCalOAuthConfig(clientID, tenant, redirectURL string) (*oauth2.Config, error) {
	tenant = strings.TrimSpace(tenant)
	if tenant == "" {
		tenant = "common"
	}
	if !tenantRe.MatchString(tenant) {
		return nil, fmt.Errorf("ungültiger Microsoft-Mandant %q", tenant)
	}
	ep := oauth2.Endpoint{
		AuthURL:   "https://login.microsoftonline.com/" + tenant + "/oauth2/v2.0/authorize",
		TokenURL:  "https://login.microsoftonline.com/" + tenant + "/oauth2/v2.0/token",
		AuthStyle: oauth2.AuthStyleInParams,
	}
	if e.msCalEndpoint.TokenURL != "" {
		ep = e.msCalEndpoint
	}
	return &oauth2.Config{ClientID: strings.TrimSpace(clientID), Endpoint: ep, RedirectURL: redirectURL, Scopes: []string{graphScope, "offline_access"}}, nil
}

func (e *Engine) MicrosoftCalStatus(ctx context.Context) MicrosoftCalStatus {
	mc := e.loadConfig().Direct.MicrosoftCalendar
	_, tokErr := e.secrets.Get(secretMSCalToken)
	st := MicrosoftCalStatus{Connected: tokErr == nil && mc.ClientID != "", ClientID: mc.ClientID, Tenant: mc.Tenant, AccountEmail: mc.AccountEmail}
	cals, _ := e.store.ListCalendars(ctx)
	for _, c := range cals {
		if c.Source == sourceMicrosoft {
			st.CalendarNum++
			st.LastSync = max(st.LastSync, c.LastSync)
		}
	}
	e.mu.RLock()
	st.Error, st.SigningIn = e.msCalLastErr, e.msCalSigningIn
	e.mu.RUnlock()
	return st
}

func (e *Engine) setMSCalErr(msg string) {
	e.mu.Lock()
	e.msCalLastErr = msg
	e.mu.Unlock()
}

// StartMicrosoftCalAuth opens the Microsoft sign-in in the browser and waits on a loopback port for
// its answer (PKCE, no client secret); then the calendars sync.
func (e *Engine) StartMicrosoftCalAuth(ctx context.Context, clientID, tenant string) (string, error) {
	clientID, tenant = strings.TrimSpace(clientID), strings.TrimSpace(tenant)
	if clientID == "" {
		return "", fmt.Errorf("Microsoft Client-ID erforderlich")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("OAuth Loopback-Port öffnen: %w", err)
	}
	// Microsoft accepts any port for a registered "http://localhost".
	ocfg, err := e.msCalOAuthConfig(clientID, tenant, fmt.Sprintf("http://localhost:%d", ln.Addr().(*net.TCPAddr).Port))
	if err != nil {
		_ = ln.Close()
		return "", err
	}
	state, verifier := randomHex(16), oauth2.GenerateVerifier()
	authURL := ocfg.AuthCodeURL(state, oauth2.SetAuthURLParam("prompt", "select_account"), oauth2.S256ChallengeOption(verifier))

	authCtx, cancel := context.WithTimeout(e.rootContext(), 5*time.Minute)
	e.mu.Lock()
	if e.msCalOAuthCancel != nil {
		e.msCalOAuthCancel()
	}
	e.msCalOAuthCancel = cancel
	e.msCalLastErr = ""
	e.msCalSignIn++
	e.msCalSigningIn = true
	attempt := e.msCalSignIn
	e.mu.Unlock()
	// done ends this sign-in with msg ("" = fine), unless a newer one has begun.
	done := func(msg string) {
		e.mu.Lock()
		if e.msCalSignIn == attempt && e.msCalSigningIn {
			e.msCalSigningIn = false
			if msg != "" {
				e.msCalLastErr = msg
			}
		}
		e.mu.Unlock()
	}
	var answered atomic.Bool

	page := func(w http.ResponseWriter, title, text string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, "<!doctype html><html><body style='font-family:system-ui;padding:32px'><h2>%s</h2><p>%s</p></body></html>", html.EscapeString(title), html.EscapeString(text))
	}
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		q := r.URL.Query()
		// Anything without our state is not Microsoft's answer (a favicon, another program).
		if r.Method != http.MethodGet || r.URL.Path != "/" || q.Get("state") != state {
			http.NotFound(w, r)
			return
		}
		answered.Store(true)
		defer time.AfterFunc(time.Second, cancel)
		fail := func(msg string) {
			done(msg)
			e.emitCalendarChanged()
			page(w, "Microsoft-Anmeldung fehlgeschlagen / Microsoft sign-in failed", msg)
		}
		if code := q.Get("error"); code != "" {
			fail(strings.TrimSpace("Microsoft: " + code + " " + firstLine(q.Get("error_description"))))
			return
		}
		exCtx := context.WithValue(r.Context(), oauth2.HTTPClient, &http.Client{Timeout: 20 * time.Second})
		tok, err := ocfg.Exchange(exCtx, q.Get("code"), oauth2.VerifierOption(verifier))
		if err != nil {
			fail("Token-Austausch fehlgeschlagen: " + firstLine(err.Error()))
			return
		}
		e.msTokenMu.Lock()
		e.mu.Lock()
		stale := e.msCalSignIn != attempt // disconnected, or signing in again, meanwhile
		e.mu.Unlock()
		if stale {
			e.msTokenMu.Unlock()
			page(w, "Microsoft-Anmeldung abgebrochen / Microsoft sign-in cancelled", "")
			return
		}
		// Another account may have signed in: its calendars replace the former ones.
		// The app registration is saved with its token, never before: they only work together.
		err = e.saveMSCalToken(tok)
		if err == nil {
			_, err = e.updateConfig(func(cfg *config.Config) error {
				mc := &cfg.Direct.MicrosoftCalendar
				mc.ClientID, mc.Tenant, mc.Enabled = clientID, tenant, true
				return nil
			})
		}
		e.msTokenMu.Unlock()
		if err != nil {
			fail("Anmeldung speichern: " + err.Error())
			return
		}
		e.setMSCalErr("")
		page(w, "MailCove × Microsoft 365", "Verbunden. Du kannst dieses Fenster schließen. / Connected. You can close this window.")
		e.spawn(func(rootCtx context.Context) {
			syncCtx, cancelSync := context.WithTimeout(rootCtx, 3*time.Minute)
			defer cancelSync()
			_ = e.SyncMicrosoftCalendar(syncCtx) // the status keeps the error
			done("")
		})
	})
	go func() { _ = srv.Serve(ln) }()
	go func() {
		<-authCtx.Done()
		_ = srv.Close()
		if !answered.Load() {
			done("mscal_signin_unfinished")
		}
	}()
	if !e.disableBrowserOpen {
		_ = openURLInBrowser(authURL)
	}
	return authURL, nil
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(s)
}

// DisconnectMicrosoftCal forgets the sign-in and the cached Microsoft calendars.
func (e *Engine) DisconnectMicrosoftCal(ctx context.Context) error {
	e.mu.Lock()
	if e.msCalOAuthCancel != nil {
		e.msCalOAuthCancel()
	}
	e.msCalSignIn++
	e.msCalSigningIn = false
	e.mu.Unlock()
	e.msTokenMu.Lock()
	_, err := e.updateConfig(func(cfg *config.Config) error {
		cfg.Direct.MicrosoftCalendar.Enabled = false
		cfg.Direct.MicrosoftCalendar.AccountEmail = ""
		return nil
	})
	if err == nil {
		_ = e.secrets.Delete(secretMSCalToken)
	}
	e.msTokenMu.Unlock()
	if err != nil {
		return err
	}
	// A sync under way must not bring them back. Once the sign-in is gone, the calendars go too,
	// whatever is left of the caller's time.
	e.mu.Lock()
	if e.msSyncCancel != nil {
		e.msSyncCancel()
	}
	e.mu.Unlock()
	e.msSyncMu.Lock()
	defer e.msSyncMu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := e.store.DeleteCalendarsBySource(ctx, sourceMicrosoft); err != nil {
		return err
	}
	e.setMSCalErr("")
	e.emitCalendarChanged()
	return nil
}

func (e *Engine) saveMSCalToken(tok *oauth2.Token) error {
	b, err := json.Marshal(tok)
	if err != nil {
		return err
	}
	return e.secrets.Set(secretMSCalToken, string(b))
}

func (e *Engine) msCalConnected() bool {
	mc := e.loadConfig().Direct.MicrosoftCalendar
	if !mc.Enabled || mc.ClientID == "" {
		return false
	}
	_, err := e.secrets.Get(secretMSCalToken)
	return err == nil
}

// graphClient talks to Microsoft Graph for the signed-in user.
type graphClient struct {
	hc    *http.Client
	base  string
	token string
	own   string // address of the signed-in account
}

func (e *Engine) loadGraphClient(ctx context.Context) (*graphClient, error) {
	e.msTokenMu.Lock()
	defer e.msTokenMu.Unlock()
	mc := e.loadConfig().Direct.MicrosoftCalendar
	if mc.ClientID == "" || !mc.Enabled {
		return nil, fmt.Errorf("Microsoft-Kalender nicht verbunden (Einstellungen → Konten → Kalender)")
	}
	raw, err := e.secrets.Get(secretMSCalToken)
	if err != nil {
		return nil, errMSCalReauth
	}
	var tok oauth2.Token
	if err := json.Unmarshal([]byte(raw), &tok); err != nil {
		return nil, fmt.Errorf("Microsoft Token beschädigt: %w", err)
	}
	ocfg, err := e.msCalOAuthConfig(mc.ClientID, mc.Tenant, "http://localhost")
	if err != nil {
		return nil, err
	}
	hc := &http.Client{Timeout: 30 * time.Second}
	fresh, err := ocfg.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, hc), &tok).Token()
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && (re.ErrorCode == "invalid_grant" || re.ErrorCode == "interaction_required") {
			return nil, errMSCalReauth
		}
		return nil, fmt.Errorf("Microsoft Token-Aktualisierung fehlgeschlagen: %w", err)
	}
	if fresh.AccessToken != tok.AccessToken {
		if err := e.saveMSCalToken(fresh); err != nil {
			return nil, err
		}
	}
	base := graphDefaultBase
	if e.graphBase != "" {
		base = strings.TrimRight(e.graphBase, "/")
	}
	return &graphClient{hc: hc, base: base, token: fresh.AccessToken, own: mc.AccountEmail}, nil
}

// graphError is an error answer of Graph.
type graphError struct {
	Status  int
	Code    string
	Message string
}

func (g *graphError) Error() string {
	return fmt.Sprintf("Microsoft Graph HTTP %d: %s %s", g.Status, g.Code, g.Message)
}

func graphStatus(err error) int {
	var ge *graphError
	if errors.As(err, &ge) {
		return ge.Status
	}
	return 0
}

// do sends one request. path is relative to the API or a next link of it. Times come in UTC and
// bodies as text. Throttled requests are repeated after the wait Graph asks for.
func (g *graphClient) do(ctx context.Context, method, path string, body, out any) error {
	target := path
	if !strings.HasPrefix(path, g.base+"/") {
		if strings.Contains(path, "://") {
			return fmt.Errorf("Microsoft Graph: unerwartete Adresse in der Antwort") // never send the token elsewhere
		}
		target = g.base + path
	}
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	for try := 0; ; try++ {
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+g.token)
		req.Header.Add("Prefer", `outlook.timezone="UTC"`)
		req.Header.Add("Prefer", `outlook.body-content-type="text"`)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := g.hc.Do(req)
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
		_ = resp.Body.Close()
		if err != nil {
			return err
		}
		if resp.StatusCode < 400 {
			if out == nil || len(bytes.TrimSpace(raw)) == 0 {
				return nil
			}
			return json.Unmarshal(raw, out)
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return errMSCalReauth
		}
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) && try < 2 {
			secs, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
			if wait := time.Duration(max(secs, 1)) * time.Second; wait <= graphMaxRetryWait {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(wait):
					continue
				}
			}
		}
		var ans struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		_ = json.Unmarshal(raw, &ans)
		return &graphError{Status: resp.StatusCode, Code: ans.Error.Code, Message: firstLine(ans.Error.Message)}
	}
}

// graphList fetches all pages of a collection.
func graphList[T any](ctx context.Context, g *graphClient, path string) ([]T, error) {
	var all []T
	for range 200 {
		var page struct {
			Value []T    `json:"value"`
			Next  string `json:"@odata.nextLink"`
		}
		if err := g.do(ctx, http.MethodGet, path, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Value...)
		if page.Next == "" {
			return all, nil
		}
		path = page.Next
	}
	return nil, fmt.Errorf("Microsoft Graph: zu viele Seiten")
}

func graphCalPath(calendarID string) string { return "/me/calendars/" + url.PathEscape(calendarID) }

func graphEventPath(calendarID, eventID string) string {
	return graphCalPath(calendarID) + "/events/" + url.PathEscape(eventID)
}
