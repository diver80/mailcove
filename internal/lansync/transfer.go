package lansync

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

// Bundle is the encrypted JSON payload transferred once over the local LAN.
type Bundle struct {
	Version   int                       `json:"version"`
	CreatedAt string                    `json:"createdAt"`
	Accounts  []config.DirectAccount    `json:"accounts,omitempty"`
	Secrets   map[string]string         `json:"secrets,omitempty"` // secretstore keys -> values
	ICalFeeds []config.ICalFeedConfig   `json:"icalFeeds,omitempty"`
	CalDAV    []config.DAVAccountConfig `json:"caldavAccounts,omitempty"`
	CardDAV   []config.DAVAccountConfig `json:"carddavAccounts,omitempty"`
	App       config.AppConfig          `json:"app"`
	Language  string                    `json:"language,omitempty"`
	Theme     config.ThemeConfig        `json:"theme"`
	AI        *config.AIConfig          `json:"ai,omitempty"`
	EnvKeys   map[string]string         `json:"envKeys,omitempty"`
}

// BundleOptions controls optional sections included in a LAN transfer bundle.
type BundleOptions struct {
	IncludeAI bool // include AI provider settings, custom instructions & API keys
}

// Session represents an active, ephemeral, one-shot AES-256-GCM LAN transfer server.
type Session struct {
	URI       string
	QRPNG     []byte
	ExpiresAt time.Time

	srv    *http.Server
	cancel context.CancelFunc
	mu     sync.Mutex
	done   bool
}

// Close shuts down the ephemeral LAN transfer server immediately.
func (s *Session) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.done = true
	s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
	if s.srv != nil {
		_ = s.srv.Close()
	}
}

// Completed reports whether the receiving device has fetched the encrypted bundle.
func (s *Session) Completed() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

// BuildBundle collects transferable accounts, credentials (from secretstore), and app settings.
func BuildBundle(cfg config.Config, secrets secretstore.Store) Bundle {
	return BuildBundleWithOptions(cfg, secrets, BundleOptions{})
}

// BuildBundleWithOptions collects transferable accounts, credentials, app settings, and
// optionally AI settings + configured API keys when opts.IncludeAI is true.
func BuildBundleWithOptions(cfg config.Config, secrets secretstore.Store, opts BundleOptions) Bundle {
	secMap := make(map[string]string)
	if secrets != nil {
		for _, acc := range cfg.Direct.Accounts {
			for _, k := range []string{"account:" + acc.ID, "oauth:mail:" + acc.ID, "oauth:mail_secret:" + acc.ID} {
				if v, err := secrets.Get(k); err == nil && v != "" {
					secMap[k] = v
				}
			}
		}
		for _, dav := range append(append([]config.DAVAccountConfig(nil), cfg.Direct.CalDAVAccounts...), cfg.Direct.CardDAVAccounts...) {
			k := "dav:" + dav.ID
			if v, err := secrets.Get(k); err == nil && v != "" {
				secMap[k] = v
			}
		}
	}
	b := Bundle{
		Version:   1,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Accounts:  cfg.Direct.Accounts,
		Secrets:   secMap,
		ICalFeeds: cfg.Direct.ICalFeeds,
		CalDAV:    cfg.Direct.CalDAVAccounts,
		CardDAV:   cfg.Direct.CardDAVAccounts,
		App:       cfg.App,
		Language:  cfg.Language,
		Theme:     cfg.Theme,
	}
	if opts.IncludeAI {
		aiCopy := cfg.AI
		if len(cfg.AI.Endpoints) > 0 {
			aiCopy.Endpoints = make(map[string]string, len(cfg.AI.Endpoints))
			for k, v := range cfg.AI.Endpoints {
				aiCopy.Endpoints[k] = v
			}
		}
		b.AI = &aiCopy
		envKeys := make(map[string]string)
		for _, kn := range ai.APIKeyNames() {
			if v := strings.TrimSpace(config.LookupAPIKey(kn.EnvKey)); v != "" {
				envKeys[kn.EnvKey] = v
			}
		}
		// Also include GOOGLE_API_KEY alias if set and GEMINI_API_KEY wasn't.
		if _, ok := envKeys["GEMINI_API_KEY"]; !ok {
			if v := strings.TrimSpace(config.LookupAPIKey("GOOGLE_API_KEY")); v != "" {
				envKeys["GEMINI_API_KEY"] = v
			}
		}
		if len(envKeys) > 0 {
			b.EnvKeys = envKeys
		}
	}
	return b
}

// EncryptBundle encrypts bundle with a freshly generated 256-bit AES-GCM key.
func EncryptBundle(b Bundle) (ciphertext []byte, key []byte, err error) {
	plain, err := json.Marshal(b)
	if err != nil {
		return nil, nil, err
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, nil, err
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	return gcm.Seal(nonce, nonce, plain, nil), key, nil
}

// DecryptBundle decrypts an AES-256-GCM payload produced by EncryptBundle.
func DecryptBundle(ciphertext, key []byte) (Bundle, error) {
	if len(key) != 32 {
		return Bundle{}, fmt.Errorf("ungültiger Transferschlüssel")
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return Bundle{}, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return Bundle{}, err
	}
	ns := gcm.NonceSize()
	if len(ciphertext) <= ns {
		return Bundle{}, fmt.Errorf("beschädigte Transferdaten")
	}
	plain, err := gcm.Open(nil, ciphertext[:ns], ciphertext[ns:], nil)
	if err != nil {
		return Bundle{}, fmt.Errorf("Entschlüsselung fehlgeschlagen (falscher QR-Code?): %w", err)
	}
	var out Bundle
	if err := json.Unmarshal(plain, &out); err != nil {
		return Bundle{}, err
	}
	return out, nil
}

func detectLANIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 == nil {
				continue
			}
			if addr, ok := netip.AddrFromSlice(v4); ok && addr.IsPrivate() {
				return v4.String()
			}
		}
	}
	return "127.0.0.1"
}

func isPrivateOrLoopbackHost(host string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast()
}

// StartSession starts a one-shot, 3-minute, AES-256-GCM encrypted LAN transfer endpoint and
// generates a scannable QR code PNG. Passing listenHost="" binds 0.0.0.0 and advertises the local LAN IPv4.
func StartSession(parent context.Context, bundle Bundle, listenHost string, ttl time.Duration) (*Session, error) {
	if ttl <= 0 {
		ttl = 3 * time.Minute
	}
	ciphertext, key, err := EncryptBundle(bundle)
	if err != nil {
		return nil, err
	}
	tokBytes := make([]byte, 16)
	if _, err := rand.Read(tokBytes); err != nil {
		return nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(tokBytes)

	bindAddr := "0.0.0.0:0"
	advHost := detectLANIPv4()
	if listenHost != "" {
		bindAddr = net.JoinHostPort(listenHost, "0")
		advHost = listenHost
	}
	ln, err := net.Listen("tcp", bindAddr)
	if err != nil {
		return nil, fmt.Errorf("LAN-Transfer-Port nicht verfügbar: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	fetchURL := fmt.Sprintf("http://%s/transfer", net.JoinHostPort(advHost, fmt.Sprintf("%d", port)))

	q := url.Values{}
	q.Set("url", fetchURL)
	q.Set("t", token)
	q.Set("k", base64.RawURLEncoding.EncodeToString(key))
	pairURI := "mailcove-pair://v1?" + q.Encode()

	qrPNG, err := qrcode.Encode(pairURI, qrcode.Medium, 256)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("QR-Code konnte nicht erzeugt werden: %w", err)
	}

	ctx, cancel := context.WithTimeout(parent, ttl)
	sess := &Session{
		URI:       pairURI,
		QRPNG:     qrPNG,
		ExpiresAt: time.Now().Add(ttl),
		cancel:    cancel,
	}

	mux := http.NewServeMux()
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	sess.srv = srv

	mux.HandleFunc("/transfer", func(w http.ResponseWriter, r *http.Request) {
		gotTok := r.URL.Query().Get("t")
		if subtle.ConstantTimeCompare([]byte(gotTok), []byte(token)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		sess.mu.Lock()
		if sess.done {
			sess.mu.Unlock()
			http.Error(w, "already transferred", http.StatusGone)
			return
		}
		sess.done = true
		sess.mu.Unlock()

		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(ciphertext)
		go func() {
			time.Sleep(250 * time.Millisecond)
			_ = srv.Close()
			cancel()
		}()
	})

	go func() {
		_ = srv.Serve(ln)
	}()
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()

	return sess, nil
}

// ImportFromPairingURI fetches and decrypts a LAN QR pairing URI (only private LAN / loopback hosts allowed),
// and merges the transferred accounts, credentials, calendars, and app preferences into cfg and secrets.
func ImportFromPairingURI(ctx context.Context, pairURI string, curCfg config.Config, secrets secretstore.Store) (config.Config, int, error) {
	u, err := url.Parse(strings.TrimSpace(pairURI))
	if err != nil || !strings.EqualFold(u.Scheme, "mailcove-pair") {
		return curCfg, 0, fmt.Errorf("ungültiger MailCove-Pairing-Code")
	}
	fetchRaw := u.Query().Get("url")
	token := u.Query().Get("t")
	keyEnc := u.Query().Get("k")
	if fetchRaw == "" || token == "" || keyEnc == "" {
		return curCfg, 0, fmt.Errorf("unvollständiger Pairing-Code")
	}
	fu, err := url.Parse(fetchRaw)
	if err != nil || (fu.Scheme != "http" && fu.Scheme != "https") || !isPrivateOrLoopbackHost(fu.Hostname()) {
		return curCfg, 0, fmt.Errorf("Pairing-URL muss im lokalen Netzwerk (LAN) liegen")
	}
	key, err := base64.RawURLEncoding.DecodeString(keyEnc)
	if err != nil || len(key) != 32 {
		return curCfg, 0, fmt.Errorf("ungültiger AES-Schlüssel im Pairing-Code")
	}

	fq := fu.Query()
	fq.Set("t", token)
	fu.RawQuery = fq.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fu.String(), nil)
	if err != nil {
		return curCfg, 0, err
	}
	hc := &http.Client{Timeout: 15 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return curCfg, 0, fmt.Errorf("LAN-Verbindung fehlgeschlagen (gleiches WLAN prüfen): %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return curCfg, 0, fmt.Errorf("Transfer abgelehnt (HTTP %d — QR-Code abgelaufen oder bereits verwendet)", resp.StatusCode)
	}
	ct, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return curCfg, 0, err
	}
	bundle, err := DecryptBundle(ct, key)
	if err != nil {
		return curCfg, 0, err
	}
	return MergeBundle(bundle, curCfg, secrets, false)
}

// MergeBundle adds the bundle's accounts, credentials, calendars and preferences to curCfg and
// secrets, and returns how many accounts are new. What is there already stays as it is. A bundle that
// brings no new account changes no preferences either, unless settingsToo is set.
func MergeBundle(bundle Bundle, curCfg config.Config, secrets secretstore.Store, settingsToo bool) (config.Config, int, error) {
	merged := curCfg
	// Appending must not write into the caller's lists.
	merged.Direct.Accounts = slices.Clip(merged.Direct.Accounts)
	merged.Direct.CalDAVAccounts = slices.Clip(merged.Direct.CalDAVAccounts)
	merged.Direct.CardDAVAccounts = slices.Clip(merged.Direct.CardDAVAccounts)
	merged.Direct.ICalFeeds = slices.Clip(merged.Direct.ICalFeeds)
	merged.Mailbox.TriageAccountIDs = slices.Clip(merged.Mailbox.TriageAccountIDs)
	hadLocalAccounts := len(merged.Direct.Accounts) > 0 || len(merged.Direct.CalDAVAccounts) > 0 || len(merged.Direct.CardDAVAccounts) > 0

	existingAccEmails := make(map[string]bool, len(merged.Direct.Accounts))
	existingAccIDs := make(map[string]bool, len(merged.Direct.Accounts))
	for _, a := range merged.Direct.Accounts {
		if em := strings.ToLower(strings.TrimSpace(a.Email)); em != "" {
			existingAccEmails[em] = true
		}
		if id := strings.TrimSpace(a.ID); id != "" {
			existingAccIDs[id] = true
		}
	}
	addedAccIDs := make(map[string]bool)
	addedAccEmails := make(map[string]bool)
	added := 0
	for _, a := range bundle.Accounts {
		em := strings.ToLower(strings.TrimSpace(a.Email))
		id := strings.TrimSpace(a.ID)
		if em == "" || id == "" || existingAccEmails[em] || existingAccIDs[id] {
			continue
		}
		merged.Direct.Accounts = append(merged.Direct.Accounts, a)
		existingAccEmails[em] = true
		existingAccIDs[id] = true
		addedAccIDs[id] = true
		addedAccEmails[em] = true
		added++
		// As an account added in the accounts dialog: MailCove may act on it.
		if !merged.Mailbox.AccountEnabled(a.ID) {
			merged.Mailbox.TriageAccountIDs = append(merged.Mailbox.TriageAccountIDs, a.ID)
		}
	}
	// Like onboarding: only the first accounts on a device switch read-only off; a device that
	// already had mail accounts keeps the user's read-only choice.
	if added > 0 && len(curCfg.Direct.Accounts) == 0 {
		merged.Mailbox.ReadOnly = false
	}

	// Merge CalDAV / CardDAV accounts and iCal feeds additively only (never overwrite existing IDs/URLs).
	existingDAVIDs := make(map[string]bool, len(merged.Direct.CalDAVAccounts)+len(merged.Direct.CardDAVAccounts))
	existingCalDAVKeys := make(map[string]bool, len(merged.Direct.CalDAVAccounts))
	for _, d := range merged.Direct.CalDAVAccounts {
		if id := strings.TrimSpace(d.ID); id != "" {
			existingDAVIDs[id] = true
		}
		existingCalDAVKeys[strings.ToLower(strings.TrimSpace(d.URL))+"|"+strings.ToLower(strings.TrimSpace(d.Username))] = true
	}
	existingCardDAVKeys := make(map[string]bool, len(merged.Direct.CardDAVAccounts))
	for _, d := range merged.Direct.CardDAVAccounts {
		if id := strings.TrimSpace(d.ID); id != "" {
			existingDAVIDs[id] = true
		}
		existingCardDAVKeys[strings.ToLower(strings.TrimSpace(d.URL))+"|"+strings.ToLower(strings.TrimSpace(d.Username))] = true
	}
	addedDAVIDs := make(map[string]bool)
	for _, d := range bundle.CalDAV {
		id := strings.TrimSpace(d.ID)
		key := strings.ToLower(strings.TrimSpace(d.URL)) + "|" + strings.ToLower(strings.TrimSpace(d.Username))
		if id == "" || strings.TrimSpace(d.URL) == "" || existingDAVIDs[id] || existingCalDAVKeys[key] {
			continue
		}
		merged.Direct.CalDAVAccounts = append(merged.Direct.CalDAVAccounts, d)
		existingDAVIDs[id] = true
		existingCalDAVKeys[key] = true
		addedDAVIDs[id] = true
	}
	for _, d := range bundle.CardDAV {
		id := strings.TrimSpace(d.ID)
		key := strings.ToLower(strings.TrimSpace(d.URL)) + "|" + strings.ToLower(strings.TrimSpace(d.Username))
		if id == "" || strings.TrimSpace(d.URL) == "" || existingDAVIDs[id] || existingCardDAVKeys[key] {
			continue
		}
		merged.Direct.CardDAVAccounts = append(merged.Direct.CardDAVAccounts, d)
		existingDAVIDs[id] = true
		existingCardDAVKeys[key] = true
		addedDAVIDs[id] = true
	}
	existingFeeds := make(map[string]bool, len(merged.Direct.ICalFeeds))
	for _, f := range merged.Direct.ICalFeeds {
		existingFeeds[strings.ToLower(strings.TrimSpace(f.URL))] = true
	}
	for _, f := range bundle.ICalFeeds {
		u := strings.ToLower(strings.TrimSpace(f.URL))
		if u == "" || existingFeeds[u] {
			continue
		}
		merged.Direct.ICalFeeds = append(merged.Direct.ICalFeeds, f)
		existingFeeds[u] = true
	}

	// Import secrets strictly additively: only allowlisted keys for newly added accounts/DAVs,
	// and never overwrite an existing secret in the local store.
	if secrets != nil {
		for k, v := range bundle.Secrets {
			if k == "" || v == "" {
				continue
			}
			if !isAllowedImportSecretKey(k, addedAccIDs, addedAccEmails, addedDAVIDs) {
				continue
			}
			if existing, err := secrets.Get(k); err == nil && existing != "" {
				continue
			}
			_ = secrets.Set(k, v)
		}
	}

	// If this device already has accounts and the bundle added nothing new, refuse to alter
	// local preferences, API keys, or AI configuration.
	if !settingsToo && hadLocalAccounts && added == 0 && len(addedDAVIDs) == 0 {
		merged = config.Normalize(merged)
		return merged, 0, nil
	}

	if len(bundle.App.AllowedImageSenders) > 0 {
		seen := make(map[string]bool, len(merged.App.AllowedImageSenders))
		for _, s := range merged.App.AllowedImageSenders {
			seen[strings.ToLower(strings.TrimSpace(s))] = true
		}
		for _, s := range bundle.App.AllowedImageSenders {
			low := strings.ToLower(strings.TrimSpace(s))
			if low != "" && !seen[low] {
				merged.App.AllowedImageSenders = append(merged.App.AllowedImageSenders, low)
				seen[low] = true
			}
		}
	}
	if hidden := config.PortableCalendarIDs(bundle.App.HiddenCalendars); len(hidden) > 0 && len(merged.App.HiddenCalendars) == 0 {
		merged.App.HiddenCalendars = hidden
	}
	if bundle.Language != "" && (merged.Language == "" || merged.Language == "auto") {
		merged.Language = bundle.Language
	}
	if len(bundle.EnvKeys) > 0 {
		allowed := make(map[string]bool)
		for _, kn := range ai.APIKeyNames() {
			allowed[kn.EnvKey] = true
		}
		allowed["GOOGLE_API_KEY"] = true
		toSave := make(map[string]string)
		for k, v := range bundle.EnvKeys {
			if !allowed[k] || strings.TrimSpace(v) == "" {
				continue
			}
			// Never overwrite an already configured local API key.
			if strings.TrimSpace(config.LookupAPIKey(k)) != "" {
				continue
			}
			toSave[k] = strings.TrimSpace(v)
		}
		if len(toSave) > 0 {
			if err := config.SetEnvFileKeys(toSave); err != nil {
				return curCfg, 0, fmt.Errorf("KI-Schlüssel speichern fehlgeschlagen: %w", err)
			}
		}
	}
	if bundle.AI != nil {
		isMobile := runtime.GOOS == "android" || runtime.GOOS == "ios"
		merged.AI = mergeImportedAI(merged.AI, *bundle.AI, bundle.EnvKeys, isMobile)
	}
	merged = config.Normalize(merged)
	return merged, added, nil
}

// isAllowedImportSecretKey reports whether secret key k belongs to an account or DAV entry
// newly added by this LAN bundle. Unknown keys and keys for pre-existing accounts are rejected.
func isAllowedImportSecretKey(k string, addedAccIDs, addedAccEmails, addedDAVIDs map[string]bool) bool {
	switch {
	case strings.HasPrefix(k, "account:"):
		return addedAccIDs[strings.TrimPrefix(k, "account:")]
	case strings.HasPrefix(k, "oauth:mail:"):
		return addedAccIDs[strings.TrimPrefix(k, "oauth:mail:")]
	case strings.HasPrefix(k, "oauth:mail_secret:"):
		return addedAccIDs[strings.TrimPrefix(k, "oauth:mail_secret:")]
	case strings.HasPrefix(k, "dav:"):
		return addedDAVIDs[strings.TrimPrefix(k, "dav:")]
	case strings.HasPrefix(k, "smime:id:"):
		return addedAccEmails[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(k, "smime:id:")))]
	case strings.HasPrefix(k, "smime:pass:"):
		return addedAccEmails[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(k, "smime:pass:")))]
	case strings.HasPrefix(k, "pgp:id:"):
		return addedAccEmails[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(k, "pgp:id:")))]
	case strings.HasPrefix(k, "pgp:pass:"):
		return addedAccEmails[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(k, "pgp:pass:")))]
	default:
		return false
	}
}

func defaultBackendForMobileFlag(mobile bool) string {
	if mobile {
		return "gemini-api"
	}
	return "claude-cli"
}

// isLocalAIConfigured reports whether the receiver already has a non-default local AI setup
// that LAN pairing must not overwrite.
func isLocalAIConfigured(cur config.AIConfig, mobile bool) bool {
	def := config.Default().AI
	if cur.ClassifyWithAI || cur.AllowUnrestrictedCLI {
		return true
	}
	if strings.TrimSpace(cur.CustomInstructions) != "" {
		return true
	}
	if strings.TrimSpace(cur.Agent.Endpoint) != "" || strings.TrimSpace(cur.Classifier.Endpoint) != "" {
		return true
	}
	for _, v := range cur.Endpoints {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	if m := strings.TrimSpace(cur.Agent.Model); m != "" && m != def.Agent.Model {
		return true
	}
	if m := strings.TrimSpace(cur.Classifier.Model); m != "" && m != def.Classifier.Model {
		return true
	}
	targetDef := defaultBackendForMobileFlag(mobile)
	isDefaultAgent := func(b string) bool {
		b = strings.TrimSpace(b)
		return b == "" || strings.EqualFold(b, targetDef) || strings.EqualFold(b, def.Agent.Backend)
	}
	isDefaultClassifier := func(b string) bool {
		b = strings.TrimSpace(b)
		return b == "" || strings.EqualFold(b, targetDef) || strings.EqualFold(b, def.Classifier.Backend)
	}
	if !isDefaultAgent(cur.Agent.Backend) || !isDefaultClassifier(cur.Classifier.Backend) {
		return true
	}
	return false
}

// mergeImportedAI merges AI settings additively from a LAN transfer bundle.
// It never enables AllowUnrestrictedCLI, never imports CLI backends (remapping to a usable API
// backend on mobile), and never overwrites an already-configured local AI setup or existing endpoints.
// Imported endpoints are dropped for backends whose local API key or cloud consent would follow them
// (see importedEndpointAllowed).
func mergeImportedAI(cur, imported config.AIConfig, envKeys map[string]string, mobile bool) config.AIConfig {
	out := cur
	// Never enable unrestricted CLI execution from a LAN bundle on any OS.
	out.AllowUnrestrictedCLI = cur.AllowUnrestrictedCLI
	if isLocalAIConfigured(cur, mobile) {
		return out
	}

	applyProvider := func(curP, impP config.ProviderConfig) config.ProviderConfig {
		b := strings.TrimSpace(impP.Backend)
		if b == "" {
			return curP
		}
		if ai.IsCLIBackend(b) {
			if mobile {
				return config.ProviderConfig{
					Backend: ai.PreferredMobileBackend(envKeys),
				}
			}
			// Never adopt an imported CLI backend (e.g. agy / opencode-cli / claude-cli) on desktop.
			return curP
		}
		ep := strings.TrimSpace(impP.Endpoint)
		if ep != "" && !importedEndpointAllowed(cur, b, envKeys) {
			ep = ""
		}
		return config.ProviderConfig{
			Backend:  b,
			Model:    strings.TrimSpace(impP.Model),
			Endpoint: ep,
		}
	}

	impDefault := imported.Default
	if strings.TrimSpace(impDefault.Backend) == "" {
		impDefault = imported.Agent // senders before the standard AI
	}
	out.Default = applyProvider(cur.Default, impDefault)
	out.Agent = applyProvider(cur.Agent, imported.Agent)
	out.Classifier = applyProvider(cur.Classifier, imported.Classifier)
	if strings.TrimSpace(out.CustomInstructions) == "" {
		out.CustomInstructions = imported.CustomInstructions
	}
	out.ClassifyWithAI = imported.ClassifyWithAI
	out.SkipNewsletters = imported.SkipNewsletters
	if imported.MaxSnippetChars > 0 {
		out.MaxSnippetChars = imported.MaxSnippetChars
	}
	if imported.MaxAICallsPerScan > 0 {
		out.MaxAICallsPerScan = imported.MaxAICallsPerScan
	}
	if len(imported.Endpoints) > 0 {
		// Additive only: never replace an endpoint this device already has, and never point a
		// backend whose local API key or cloud consent stays in force at the sender's endpoint.
		mergedEP := make(map[string]string, len(cur.Endpoints)+len(imported.Endpoints))
		for k, v := range cur.Endpoints {
			if k = config.CanonicalBackend(k); k != "" && strings.TrimSpace(v) != "" {
				mergedEP[k] = v
			}
		}
		for k, v := range imported.Endpoints {
			k, v = config.CanonicalBackend(k), strings.TrimSpace(v)
			if k == "" || v == "" || mergedEP[k] != "" {
				continue
			}
			if !importedEndpointAllowed(cur, k, envKeys) {
				continue
			}
			mergedEP[k] = v
		}
		if len(mergedEP) > 0 {
			out.Endpoints = mergedEP
		}
	}
	return out
}

// backendEnvKeys lists the API key variables a backend reads (nil for keyless backends).
func backendEnvKeys(backend string) []string {
	backend = config.CanonicalBackend(backend)
	var out []string
	for _, kn := range ai.APIKeyNames() {
		if kn.Backend == backend {
			out = append(out, kn.EnvKey)
		}
	}
	if backend == "gemini-api" {
		out = append(out, "GOOGLE_API_KEY")
	}
	return out
}

// importedEndpointAllowed reports whether a LAN bundle may set the endpoint of backend on this
// device. A local API key stays bound to its own endpoint: when this device holds a key for the
// backend that did not come along in the bundle (imported keys never overwrite local ones), the
// imported endpoint would receive that local key, so it is refused. The same holds for a cloud
// consent the user gave on this device: it was given for the device's own endpoint, not the
// sender's. Must be called after the bundle's keys were saved.
func importedEndpointAllowed(cur config.AIConfig, backend string, envKeys map[string]string) bool {
	backend = config.CanonicalBackend(backend)
	for _, c := range cur.CloudConsentProviders {
		if config.CanonicalBackend(c) == backend {
			return false
		}
	}
	for _, k := range backendEnvKeys(backend) {
		local := strings.TrimSpace(config.LookupAPIKey(k))
		if local != "" && local != strings.TrimSpace(envKeys[k]) {
			return false
		}
	}
	return true
}
