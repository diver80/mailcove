// Package diagnostics builds the "Copy diagnostics" / "Report a problem" text: app and platform
// facts, a coarse per-account summary, the newest crash log and recent account log lines, all
// passed through a scrubber. It never reads mail content, and the report is shown to the user
// before anything leaves the app (nothing is sent automatically).
package diagnostics

import (
	"net"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/diver80/mailcove/internal/mailengine"
)

// Literal is an exact value (an account's address, user name, host, …) replaced wherever it
// appears, before the pattern-based masking runs.
type Literal struct {
	Value, Repl string
}

// Scrubber removes secrets and personal data from free text.
type Scrubber struct {
	Home     string    // the user's home directory, replaced with "~"
	Literals []Literal // exact values to replace (longest first)
}

var (
	// extraSecretRe catches key/token fields the diag log pattern does not (JSON keys with
	// other names, "key: value", api keys); PasswordMeta's "pw=(len=…)" stays readable.
	extraSecretRe = regexp.MustCompile(`(?i)\b(api[_-]?key|apikey|x-api-key|access[_-]?token|refresh[_-]?token|id[_-]?token|token|password|passwd|passphrase|secret|client[_-]?secret|authorization|cookie|set-cookie)\b("?\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s,;&)(][^\s,;&)]*)`)
	// knownTokenRe matches well-known credential shapes: JWTs, OpenAI/Anthropic, GitHub, Slack,
	// Google API keys and OAuth access tokens.
	knownTokenRe = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*|\b(?:sk|pk|rk)-[A-Za-z0-9_-]{16,}|\bgh[pousr]_[A-Za-z0-9]{20,}|\bxox[abprs]-[A-Za-z0-9-]{10,}|\bAIza[0-9A-Za-z_-]{30,}|\bya29\.[0-9A-Za-z_-]{20,}`)
	// longTokenRe: any long run of token characters; masked only when it mixes letters and
	// digits (identifiers in stack traces are words, addresses are short hex). "/" is left out so
	// module paths in stack traces stay intact.
	longTokenRe = regexp.MustCompile(`[A-Za-z0-9+_=-]{32,}`)
	// identityRe masks user-identifying key=value fields of the account diagnostic log.
	identityRe = regexp.MustCompile(`(?i)\b(email|user|username|login|account|from|to|name|display_name)=("[^"]*"|[^\s,;&]+)`)
	emailRe    = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)*\.[A-Za-z]{2,}`)
	hostKVRe   = regexp.MustCompile(`(?i)\b(host|server|addr)=\[?([A-Za-z0-9.\-:]+?)\]?(:\d{1,5})?(\s|$|,|;)`)
	homeDirRe  = regexp.MustCompile(`(?:/Users|/home)/[^/\s:"']+|(?i:[A-Z]:\\Users\\[^\\\s:"']+)`)
	ipv4Re     = regexp.MustCompile(`\b(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(?:\.(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}\b`)
	ipv6Re     = regexp.MustCompile(`(?i)\b(?:[0-9a-f]{1,4}:){5,7}[0-9a-f]{1,4}\b|\b(?:[0-9a-f]{1,4}:)+:(?:[0-9a-f]{1,4}(?::[0-9a-f]{1,4})*)?(?:%[a-z0-9]+)?|::[0-9a-f]{1,4}(?::[0-9a-f]{1,4})*`)
)

// Scrub returns text without secrets, e-mail addresses, user names, home paths, IP addresses
// and token-like strings.
func (s Scrubber) Scrub(text string) string {
	if text == "" {
		return ""
	}
	lits := append([]Literal(nil), s.Literals...)
	sort.SliceStable(lits, func(i, j int) bool { return len(lits[i].Value) > len(lits[j].Value) })
	for _, l := range lits {
		if v := strings.TrimSpace(l.Value); len(v) >= 3 {
			text = strings.ReplaceAll(text, v, l.Repl)
		}
	}
	text = mailengine.ScrubDiagSecrets(text)
	text = extraSecretRe.ReplaceAllString(text, "$1$2[REDACTED]")
	text = knownTokenRe.ReplaceAllString(text, "[TOKEN]")
	text = longTokenRe.ReplaceAllStringFunc(text, func(m string) string {
		if hasLetterAndDigit(m) {
			return "[TOKEN]"
		}
		return m
	})
	text = emailRe.ReplaceAllString(text, "<email>")
	text = identityRe.ReplaceAllString(text, "$1=<redacted>")
	text = hostKVRe.ReplaceAllStringFunc(text, func(m string) string {
		sub := hostKVRe.FindStringSubmatch(m)
		return sub[1] + "=" + MaskHost(sub[2]) + sub[3] + sub[4]
	})
	if h := strings.TrimRight(strings.TrimSpace(s.Home), `/\`); len(h) > 1 {
		text = strings.ReplaceAll(text, h, "~")
		if hs := filepath.ToSlash(h); hs != h {
			text = strings.ReplaceAll(text, hs, "~")
		}
	}
	text = homeDirRe.ReplaceAllString(text, "~")
	text = ipv6Re.ReplaceAllStringFunc(text, func(m string) string {
		if ip := net.ParseIP(strings.SplitN(m, "%", 2)[0]); ip != nil && ip.IsLoopback() {
			return m
		}
		if !strings.Contains(m, "::") && net.ParseIP(m) == nil {
			return m
		}
		return "<ip>"
	})
	text = ipv4Re.ReplaceAllStringFunc(text, func(m string) string {
		if ip := net.ParseIP(m); ip != nil && ip.IsLoopback() {
			return m
		}
		return "<ip>"
	})
	return text
}

func hasLetterAndDigit(s string) bool {
	var l, d bool
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			d = true
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			l = true
		}
		if l && d {
			return true
		}
	}
	return false
}

// knownProviders are registrable domains of public mail providers and big shared hosters: a
// host under one of them is named by that domain, any other host is a "custom host" (it would
// name the user's own domain).
var knownProviders = []string{
	"gmail.com", "googlemail.com", "google.com", "outlook.com", "office365.com", "hotmail.com", "live.com",
	"icloud.com", "me.com", "mac.com", "yahoo.com", "aol.com", "gmx.net", "gmx.de", "gmx.com", "web.de",
	"t-online.de", "posteo.de", "mailbox.org", "fastmail.com", "protonmail.ch", "proton.me", "ionos.de",
	"ionos.com", "1und1.de", "strato.de", "zoho.com", "zoho.eu", "yandex.com", "yandex.ru", "mail.ru",
	"freenet.de", "arcor.de", "vodafonemail.de", "kabelmail.de", "hosteurope.de", "kasserver.com",
	"netcup.net", "mail.de", "migadu.com", "purelymail.com", "your-server.de", "one.com", "ovh.net",
	"gandi.net", "dreamhost.com", "secureserver.net", "hostpoint.ch", "cyon.ch", "infomaniak.com",
	"bluewin.ch", "seznam.cz", "wp.pl", "o2.pl", "libero.it", "orange.fr", "free.fr", "laposte.net", "sfr.fr",
	"comcast.net", "att.net", "mail.com", "runbox.com", "riseup.net", "disroot.org",
}

// MaskHost names a mail server without revealing a private domain: hosts of known providers
// become their registrable domain ("imap.gmail.com" → "gmail.com"), loopback stays
// "localhost", IP addresses become "<ip>", everything else "custom host".
func MaskHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	h = strings.TrimSuffix(strings.Trim(h, "[]"), ".")
	if h == "" {
		return "none"
	}
	if h == "localhost" {
		return "localhost"
	}
	if ip := net.ParseIP(h); ip != nil {
		if ip.IsLoopback() {
			return "localhost"
		}
		return "<ip>"
	}
	for _, d := range knownProviders {
		if h == d || strings.HasSuffix(h, "."+d) {
			return d
		}
	}
	return "custom host"
}
