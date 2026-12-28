package config

import (
	"path/filepath"
	"slices"
	"strings"
)

// EngineDirect is the only engine mode: IMAP/SMTP + SQLite + Google Calendar / iCal.
const EngineDirect = "direct"

// AccountAlias is an additional sender identity (alias) for a DirectAccount.
type AccountAlias struct {
	Email         string `json:"email"`
	DisplayName   string `json:"displayName,omitempty"`
	Signature     string `json:"signature,omitempty"`
	SignatureHTML string `json:"signatureHtml,omitempty"`
}

// DirectAccount configures a standalone IMAP/SMTP mailbox. Passwords are NEVER
// stored in config.json; they live in secretstore under key "account:<ID>".
type DirectAccount struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Email       string         `json:"email"`
	DisplayName string         `json:"displayName,omitempty"`
	Username    string         `json:"username,omitempty"` // empty = Email
	Aliases     []AccountAlias `json:"aliases,omitempty"`

	IMAPHost string `json:"imapHost"`
	IMAPPort int    `json:"imapPort"`
	IMAPTLS  string `json:"imapTls"` // "tls" (implicit, 993) | "starttls" (143)

	SMTPHost string `json:"smtpHost"`
	SMTPPort int    `json:"smtpPort"`
	SMTPTLS  string `json:"smtpTls"` // "tls" (implicit, 465) | "starttls" (587)

	// TrustedCertFingerprints holds lowercase 64-char SHA-256 hex fingerprints of server
	// TLS certificates explicitly trusted by the user for this account (e.g. Proton Mail
	// Bridge or self-signed mail servers). Standard system CA verification always runs
	// first; only an exact leaf fingerprint match is accepted as an exception.
	TrustedCertFingerprints []string `json:"trustedCertFingerprints,omitempty"`

	// AuthType: "" / "password" (default SASL PLAIN/LOGIN) or "xoauth2" (Gmail / Microsoft 365 OAuth2).
	AuthType      string `json:"authType,omitempty"`
	OAuthProvider string `json:"oauthProvider,omitempty"` // "google" | "microsoft"
	OAuthClientID string `json:"oauthClientId,omitempty"`
	OAuthTenant   string `json:"oauthTenant,omitempty"` // Microsoft tenant (default "common")

	// SyncLimit is how many of the newest mails each sync compares: INBOX uses it as-is
	// (default 500, max 2000), other folders at most 200; older mails are backfilled.
	SyncLimit         int    `json:"syncLimit,omitempty"`
	Signature         string `json:"signature,omitempty"`         // optional plain-text signature appended when composing
	SignatureHTML     string `json:"signatureHtml,omitempty"`     // optional HTML signature for desktop WYSIWYG compose
	SignaturePosition string `json:"signaturePosition,omitempty"` // "" / "above" (above reply quote) or "below" (after quote)
	Enabled           bool   `json:"enabled"`
	// NeedsPassword marks imported accounts (e.g. from Thunderbird) whose password has not yet been entered.
	NeedsPassword bool `json:"needsPassword,omitempty"`
	// Color is an optional "#rrggbb" accent color used to distinguish this account in unified views.
	// Empty means automatic deterministic color from AccountColorPalette.
	Color string `json:"color,omitempty"`
	// Quiet suppresses new-mail notifications and excludes this account's unread mails from the
	// global tray/dock unread badge count while continuing normal sync.
	Quiet bool `json:"quiet,omitempty"`
	// AIInstructions replaces ai.customInstructions for AI work on this account (its style, language
	// and signature habits). Empty = the global instructions.
	AIInstructions string `json:"aiInstructions,omitempty"`
	// AlwaysBCC holds comma-separated addresses that get a blind copy of every mail written from
	// this account.
	AlwaysBCC string `json:"alwaysBcc,omitempty"`
}

// AccountColorPalette is the curated Diver-harmonious palette for per-account colors.
var AccountColorPalette = []string{
	"#7aa2f7", // Ocean Blue
	"#73daca", // Teal
	"#e0af68", // Amber Gold
	"#bb9af7", // Lavender
	"#9ece6a", // Sage Green
	"#ff9e64", // Warm Coral
	"#f7768e", // Rose
	"#9d1140", // Diver Crimson
}

// NormalizeHexColor validates and normalizes a CSS hex color ("#RGB" or "#RRGGBB", with or
// without leading '#') into canonical lowercase "#rrggbb". Returns "" for empty or invalid input.
func NormalizeHexColor(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.TrimPrefix(s, "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return ""
	}
	var out [7]byte
	out[0] = '#'
	for i := 0; i < 6; i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			out[i+1] = c
		case c >= 'a' && c <= 'f':
			out[i+1] = c
		case c >= 'A' && c <= 'F':
			out[i+1] = c + ('a' - 'A')
		default:
			return ""
		}
	}
	return string(out[:])
}

// Bounds for DirectAccount.SyncLimit.
const (
	DefaultSyncLimit = 500
	MinSyncLimit     = 50
	MaxSyncLimit     = 2000
)

// EffectiveUsername returns Username if set, otherwise Email.
func (a DirectAccount) EffectiveUsername() string {
	if u := strings.TrimSpace(a.Username); u != "" {
		return u
	}
	return strings.TrimSpace(a.Email)
}

// GoogleCalendarConfig configures bidirectional Google Calendar API v3 sync.
// ClientSecret and OAuth tokens are stored in secretstore ("gcal:client_secret", "gcal:token").
type GoogleCalendarConfig struct {
	Enabled      bool   `json:"enabled"`
	ClientID     string `json:"clientId,omitempty"`
	AccountEmail string `json:"accountEmail,omitempty"`
}

// MicrosoftCalendarConfig configures the Microsoft 365 / Outlook.com calendars (Microsoft Graph).
// The OAuth token is stored in secretstore ("mscal:token").
type MicrosoftCalendarConfig struct {
	Enabled      bool   `json:"enabled"`
	ClientID     string `json:"clientId,omitempty"`
	Tenant       string `json:"tenant,omitempty"` // empty: any account ("common")
	AccountEmail string `json:"accountEmail,omitempty"`
}

// ICalFeedConfig configures an imported/subscribed .ics calendar (HTTP/webcal URL or local file).
type ICalFeedConfig struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Color    string `json:"color,omitempty"`
	ReadOnly bool   `json:"readOnly"`
	Enabled  bool   `json:"enabled"`
}

// DAVAccountConfig configures a CalDAV calendar or CardDAV address book server.
// Passwords live in secretstore under key "dav:<ID>", never in config.json.
type DAVAccountConfig struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Username string `json:"username"`
	Color    string `json:"color,omitempty"`
	Enabled  bool   `json:"enabled"`
}

// DirectConfig configures the Go mail/calendar engine.
type DirectConfig struct {
	// Mode is always "direct" (older files may say "thunderbird"; normalizing fixes that).
	Mode                    string                  `json:"mode,omitempty"`
	Accounts                []DirectAccount         `json:"accounts,omitempty"`
	GoogleCalendar          GoogleCalendarConfig    `json:"googleCalendar,omitempty"`
	MicrosoftCalendar       MicrosoftCalendarConfig `json:"microsoftCalendar,omitempty"`
	ICalFeeds               []ICalFeedConfig        `json:"icalFeeds,omitempty"`
	CalDAVAccounts          []DAVAccountConfig      `json:"caldavAccounts,omitempty"`
	CardDAVAccounts         []DAVAccountConfig      `json:"carddavAccounts,omitempty"`
	AndroidCalendarsEnabled bool                    `json:"androidCalendarsEnabled,omitempty"`
	AndroidContactsEnabled  bool                    `json:"androidContactsEnabled,omitempty"`
}

// MailProviderPreset describes well-known IMAP/SMTP defaults for 1-click setup.
type MailProviderPreset struct {
	ID            string
	Label         string
	LabelDE       string
	LabelEN       string
	Domains       []string
	IMAPHost      string
	IMAPPort      int
	IMAPTLS       string
	SMTPHost      string
	SMTPPort      int
	SMTPTLS       string
	AuthType      string
	OAuthProvider string
}

// LocalizedLabel returns the DE or EN display label for the provider preset.
func (p MailProviderPreset) LocalizedLabel(lang string) string {
	if strings.EqualFold(lang, "de") && p.LabelDE != "" {
		return p.LabelDE
	}
	if p.LabelEN != "" {
		return p.LabelEN
	}
	return p.Label
}

// MailProviderPresets returns common provider presets (Auto-detect, Gmail, iCloud, T-Online, GMX, WEB.DE, etc.).
func MailProviderPresets() []MailProviderPreset {
	return []MailProviderPreset{
		{
			ID: "auto", Label: "Auto-detect from email",
			LabelDE: "Automatisch erkennen", LabelEN: "Auto-detect from email",
			IMAPPort: 993, IMAPTLS: "tls", SMTPPort: 465, SMTPTLS: "tls",
		},
		{
			ID: "gmail", Label: "Gmail (App Password)",
			LabelDE: "Gmail (App-Passwort)", LabelEN: "Gmail (App Password)",
			Domains:  []string{"gmail.com", "googlemail.com"},
			IMAPHost: "imap.gmail.com", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "smtp.gmail.com", SMTPPort: 465, SMTPTLS: "tls",
		},
		{
			ID: "icloud", Label: "iCloud Mail",
			LabelDE: "iCloud Mail", LabelEN: "iCloud Mail",
			Domains:  []string{"icloud.com", "me.com", "mac.com"},
			IMAPHost: "imap.mail.me.com", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "smtp.mail.me.com", SMTPPort: 587, SMTPTLS: "starttls",
		},
		{
			ID: "tonline", Label: "T-Online / Magenta",
			LabelDE: "T-Online / Magenta", LabelEN: "T-Online / Magenta",
			Domains:  []string{"t-online.de", "magenta.de"},
			IMAPHost: "secureimap.t-online.de", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "securesmtp.t-online.de", SMTPPort: 465, SMTPTLS: "tls",
		},
		{
			ID: "gmx", Label: "GMX",
			LabelDE: "GMX", LabelEN: "GMX",
			Domains:  []string{"gmx.de", "gmx.net", "gmx.at", "gmx.ch", "gmx.com", "gmx.org", "gmx.eu"},
			IMAPHost: "imap.gmx.net", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "mail.gmx.net", SMTPPort: 587, SMTPTLS: "starttls",
		},
		{
			ID: "webde", Label: "WEB.DE",
			LabelDE: "WEB.DE", LabelEN: "WEB.DE",
			Domains:  []string{"web.de", "email.de"},
			IMAPHost: "imap.web.de", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "smtp.web.de", SMTPPort: 587, SMTPTLS: "starttls",
		},
		{
			ID: "yahoo", Label: "Yahoo Mail",
			LabelDE: "Yahoo Mail", LabelEN: "Yahoo Mail",
			Domains:  []string{"yahoo.com", "yahoo.de", "yahoo.co.uk", "yahoo.fr", "ymail.com", "rocketmail.com"},
			IMAPHost: "imap.mail.yahoo.com", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "smtp.mail.yahoo.com", SMTPPort: 465, SMTPTLS: "tls",
		},
		{
			ID: "posteo", Label: "Posteo",
			LabelDE: "Posteo", LabelEN: "Posteo",
			Domains:  []string{"posteo.de", "posteo.net", "posteo.org", "posteo.eu", "posteo.ch", "posteo.at", "posteo.com", "posteo.mx", "posteo.co", "posteo.info"},
			IMAPHost: "posteo.de", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "posteo.de", SMTPPort: 465, SMTPTLS: "tls",
		},
		{
			ID: "mailbox", Label: "mailbox.org",
			LabelDE: "mailbox.org", LabelEN: "mailbox.org",
			Domains:  []string{"mailbox.org"},
			IMAPHost: "imap.mailbox.org", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "smtp.mailbox.org", SMTPPort: 465, SMTPTLS: "tls",
		},
		{
			ID: "freenet", Label: "freenet.de",
			LabelDE: "freenet.de", LabelEN: "freenet.de",
			Domains:  []string{"freenet.de"},
			IMAPHost: "mx.freenet.de", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "mx.freenet.de", SMTPPort: 587, SMTPTLS: "starttls",
		},
		{
			ID: "ionos", Label: "IONOS",
			LabelDE: "IONOS", LabelEN: "IONOS",
			Domains:  []string{"ionos.de", "ionos.com"},
			IMAPHost: "imap.ionos.de", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "smtp.ionos.de", SMTPPort: 465, SMTPTLS: "tls",
		},
		{
			ID: "1und1", Label: "1&1",
			LabelDE: "1&1", LabelEN: "1&1",
			Domains:  []string{"1und1.de", "online.de", "onlinehome.de"},
			IMAPHost: "imap.1und1.de", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "smtp.1und1.de", SMTPPort: 587, SMTPTLS: "starttls",
		},
		{
			ID: "strato", Label: "STRATO",
			LabelDE: "STRATO", LabelEN: "STRATO",
			Domains:  []string{"strato.de"},
			IMAPHost: "imap.strato.de", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "smtp.strato.de", SMTPPort: 465, SMTPTLS: "tls",
		},
		{
			ID: "fastmail", Label: "Fastmail",
			LabelDE: "Fastmail", LabelEN: "Fastmail",
			Domains:  []string{"fastmail.com", "fastmail.fm", "fastmail.de", "fastmail.org", "fastmail.net", "messagingengine.com"},
			IMAPHost: "imap.fastmail.com", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "smtp.fastmail.com", SMTPPort: 465, SMTPTLS: "tls",
		},
		{
			ID: "m365-oauth", Label: "Microsoft 365 / Outlook (Browser sign-in · own Client ID)",
			LabelDE: "Microsoft 365 / Outlook (Browser-Anmeldung · eigene App-ID)", LabelEN: "Microsoft 365 / Outlook (Browser sign-in · own Client ID)",
			Domains:  []string{"outlook.com", "outlook.de", "hotmail.com", "hotmail.de", "live.com", "live.de", "msn.com"},
			IMAPHost: "outlook.office365.com", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "smtp.office365.com", SMTPPort: 587, SMTPTLS: "starttls",
			AuthType: "xoauth2", OAuthProvider: "microsoft",
		},
		{
			ID: "gmail-oauth", Label: "Gmail (Browser sign-in · own Client ID)",
			LabelDE: "Gmail (Browser-Anmeldung · eigene App-ID)", LabelEN: "Gmail (Browser sign-in · own Client ID)",
			IMAPHost: "imap.gmail.com", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "smtp.gmail.com", SMTPPort: 465, SMTPTLS: "tls",
			AuthType: "xoauth2", OAuthProvider: "google",
		},
		{
			ID: "proton-bridge", Label: "Proton Mail Bridge (local)",
			LabelDE: "Proton Mail Bridge (lokal)", LabelEN: "Proton Mail Bridge (local)",
			Domains:  []string{"proton.me", "protonmail.com", "protonmail.ch", "pm.me"},
			IMAPHost: "127.0.0.1", IMAPPort: 1143, IMAPTLS: "starttls",
			SMTPHost: "127.0.0.1", SMTPPort: 1025, SMTPTLS: "starttls",
		},
		{
			ID: "custom", Label: "Custom",
			LabelDE: "Benutzerdefiniert", LabelEN: "Custom",
			IMAPHost: "", IMAPPort: 993, IMAPTLS: "tls",
			SMTPHost: "", SMTPPort: 465, SMTPTLS: "tls",
		},
	}
}

// PresetByID looks up a built-in provider preset by ID.
func PresetByID(id string) (MailProviderPreset, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, p := range MailProviderPresets() {
		if p.ID == id {
			return p, true
		}
	}
	return MailProviderPreset{}, false
}

// EmailDomain extracts and validates the lowercase domain part of an email address.
// Returns "" if the address does not contain a well-formed public-style domain.
func EmailDomain(email string) string {
	email = strings.TrimSpace(email)
	at := strings.LastIndexByte(email, '@')
	if at <= 0 || at >= len(email)-1 {
		return ""
	}
	dom := strings.ToLower(strings.TrimSpace(email[at+1:]))
	if dom == "" || !strings.Contains(dom, ".") {
		return ""
	}
	if strings.HasPrefix(dom, ".") || strings.HasSuffix(dom, ".") || strings.Contains(dom, "..") {
		return ""
	}
	for i := 0; i < len(dom); i++ {
		c := dom[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '-'
		if !ok {
			return ""
		}
	}
	parts := strings.Split(dom, ".")
	if len(parts) < 2 || len(parts[len(parts)-1]) < 2 {
		return ""
	}
	for _, p := range parts {
		if p == "" || strings.HasPrefix(p, "-") || strings.HasSuffix(p, "-") {
			return ""
		}
	}
	return dom
}

// PresetForEmail matches an email address's domain against the built-in provider preset table.
func PresetForEmail(email string) (MailProviderPreset, bool) {
	dom := EmailDomain(email)
	if dom == "" {
		return MailProviderPreset{}, false
	}
	for _, p := range MailProviderPresets() {
		for _, d := range p.Domains {
			if strings.EqualFold(d, dom) {
				return p, true
			}
		}
	}
	return MailProviderPreset{}, false
}

// DirectDBPath returns the default local SQLite database path for the MailCove engine.
// Stored in DataDir() (~/Library/Application Support/mailcove on macOS, ~/.local/share/mailcove on Linux)
// so local calendars, contacts, and filter rules are never wiped by cache-cleaning tools.
func DirectDBPath() (string, error) {
	dir, err := DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mailcove.db"), nil
}

// LegacyDirectDBPath returns the pre-0.5 database path under StateDir() (formerly ~/Library/Caches/mailcove on macOS)
// used for automatic one-time migration into DataDir().
func LegacyDirectDBPath() (string, error) {
	dir, err := StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mailcove.db"), nil
}

// LegacyDirectDBPaths returns candidate legacy SQLite DB paths (from PostDive, MailDiver, and pre-0.5 StateDir)
// in priority order for automatic one-time migration into DirectDBPath().
func LegacyDirectDBPaths() []string {
	var out []string
	add := func(p string) {
		if p != "" {
			out = append(out, p)
		}
	}
	if dir, err := DataDir(); err == nil {
		add(filepath.Join(dir, "postdive.db"))
		add(filepath.Join(dir, "maildiver.db"))
	}
	if dir, err := dataDirFor("postdive"); err == nil {
		add(filepath.Join(dir, "postdive.db"))
		add(filepath.Join(dir, "maildiver.db"))
	}
	if dir, err := dataDirFor("maildiver"); err == nil {
		add(filepath.Join(dir, "maildiver.db"))
	}
	if dir, err := StateDir(); err == nil {
		add(filepath.Join(dir, "mailcove.db"))
		add(filepath.Join(dir, "postdive.db"))
		add(filepath.Join(dir, "maildiver.db"))
	}
	if dir, err := stateDirFor("postdive"); err == nil {
		add(filepath.Join(dir, "postdive.db"))
	}
	if dir, err := stateDirFor("maildiver"); err == nil {
		add(filepath.Join(dir, "maildiver.db"))
	}
	return out
}

func normalizeDirect(d DirectConfig) DirectConfig {
	d.Mode = EngineDirect
	// The lists belong to the caller, whose other goroutines may be reading them.
	d.Accounts, d.ICalFeeds = slices.Clone(d.Accounts), slices.Clone(d.ICalFeeds)
	for i := range d.Accounts {
		a := &d.Accounts[i]
		a.ID = strings.TrimSpace(a.ID)
		a.Name = strings.TrimSpace(a.Name)
		a.Email = strings.TrimSpace(a.Email)
		a.DisplayName = strings.TrimSpace(a.DisplayName)
		a.Username = strings.TrimSpace(a.Username)
		a.IMAPHost = strings.TrimSpace(a.IMAPHost)
		a.SMTPHost = strings.TrimSpace(a.SMTPHost)
		if len(a.Aliases) > 0 {
			seen := map[string]bool{}
			if a.Email != "" {
				seen[strings.ToLower(a.Email)] = true
			}
			cleanAliases := make([]AccountAlias, 0, len(a.Aliases))
			for _, al := range a.Aliases {
				al.Email = strings.TrimSpace(al.Email)
				al.DisplayName = strings.TrimSpace(al.DisplayName)
				al.Signature = strings.TrimRight(al.Signature, " \t\r\n")
				if al.Email == "" || !strings.Contains(al.Email, "@") {
					continue
				}
				low := strings.ToLower(al.Email)
				if seen[low] {
					continue
				}
				seen[low] = true
				cleanAliases = append(cleanAliases, al)
			}
			a.Aliases = cleanAliases
		}
		if a.IMAPPort <= 0 || a.IMAPPort > 65535 {
			a.IMAPPort = 993
		}
		if a.SMTPPort <= 0 || a.SMTPPort > 65535 {
			a.SMTPPort = 465
		}
		if a.IMAPTLS != "starttls" && !(a.IMAPTLS == "plain" && isLoopback(a.IMAPHost)) {
			a.IMAPTLS = "tls"
		}
		if a.SMTPTLS != "starttls" && !(a.SMTPTLS == "plain" && isLoopback(a.SMTPHost)) {
			a.SMTPTLS = "tls"
		}
		a.TrustedCertFingerprints = NormalizeCertFingerprints(a.TrustedCertFingerprints)
		a.Color = NormalizeHexColor(a.Color)
		if a.SyncLimit <= 0 || a.SyncLimit > MaxSyncLimit {
			a.SyncLimit = DefaultSyncLimit
		}
		if a.Name == "" {
			a.Name = a.Email
		}
	}
	for i := range d.ICalFeeds {
		f := &d.ICalFeeds[i]
		f.ID = strings.TrimSpace(f.ID)
		f.Name = strings.TrimSpace(f.Name)
		f.URL = strings.TrimSpace(f.URL)
		if f.Color == "" {
			f.Color = "#7aa2f7"
		}
	}
	return d
}

func isLoopback(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// NormalizeCertFingerprint strips optional "sha256:" prefixes, colons, and spaces,
// lowercases the result, and returns it only if it is a valid 64-character SHA-256 hex digest.
func NormalizeCertFingerprint(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 7 && strings.EqualFold(s[:7], "sha256:") {
		s = s[7:]
	}
	var b strings.Builder
	b.Grow(64)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ':' || c == ' ' || c == '\t' || c == '-' {
			continue
		}
		if c >= 'A' && c <= 'F' {
			c += 'a' - 'A'
		}
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			b.WriteByte(c)
			continue
		}
		return ""
	}
	out := b.String()
	if len(out) != 64 {
		return ""
	}
	return out
}

// NormalizeCertFingerprints normalizes and deduplicates a slice of SHA-256 cert fingerprints,
// preserving order and discarding invalid entries.
func NormalizeCertFingerprints(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		fp := NormalizeCertFingerprint(raw)
		if fp == "" || seen[fp] {
			continue
		}
		seen[fp] = true
		out = append(out, fp)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// FormatCertFingerprint formats a 64-char SHA-256 hex digest as uppercase colon-separated pairs
// (e.g. "AA:BB:CC:...") for human inspection.
func FormatCertFingerprint(fp string) string {
	norm := NormalizeCertFingerprint(fp)
	if norm == "" {
		return strings.TrimSpace(fp)
	}
	upper := strings.ToUpper(norm)
	var b strings.Builder
	b.Grow(len(upper) + len(upper)/2)
	for i := 0; i < len(upper); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(upper[i : i+2])
	}
	return b.String()
}

// AIForAccount returns the AI settings for work on accountID: the global ones, with the account's
// own instructions in place of the global ones when it has any.
func (c Config) AIForAccount(accountID string) AIConfig {
	out := c.AI
	if accountID == "" {
		return out
	}
	for _, acc := range c.Direct.Accounts {
		if acc.ID == accountID {
			if own := strings.TrimSpace(acc.AIInstructions); own != "" {
				out.CustomInstructions = own
			}
			break
		}
	}
	return out
}

// PortableCalendarIDs are ids without the calendars of an Android device, whose numbers mean other
// calendars on another device.
func PortableCalendarIDs(ids []string) []string {
	var out []string
	for _, id := range ids {
		if !strings.HasPrefix(id, "android-cal-") {
			out = append(out, id)
		}
	}
	return out
}
