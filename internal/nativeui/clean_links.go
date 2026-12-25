package nativeui

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/signin"
)

// Links in newsletters carry campaign and click IDs that tell the site which mail and which
// reader a click came from. They are left out when a link of a mail is opened or copied; the rest
// of the address stays as it is, byte for byte.

// trackingParams are well-known parameters that only identify a campaign, a click or a reader.
// Marketo's mkt_tok is not among them: its web view and subscription pages need it.
var trackingParams = map[string]bool{
	"fbclid": true, "gclid": true, "gclsrc": true, "dclid": true, "gbraid": true, "wbraid": true, "srsltid": true,
	"msclkid": true, "yclid": true, "twclid": true, "ttclid": true, "li_fat_id": true, "igshid": true, "rb_clickid": true,
	"mc_cid": true, "mc_eid": true, "_hsenc": true, "_hsmi": true, "hsctatracking": true,
	"vero_id": true, "vero_conv": true, "oly_anon_id": true, "oly_enc_id": true, "_openstat": true, "wickedid": true,
	"ml_subscriber": true, "ml_subscriber_hash": true, "ck_subscriber_id": true, "_kx": true, "dm_i": true,
}

var trackingPrefixes = []string{"utm_", "mtm_", "pk_campaign", "pk_kwd", "pk_source", "pk_medium", "pk_content"}

var (
	// oneTimeLinkRe names links that a server may check as a whole: signing in, confirming,
	// resetting, inviting, unsubscribing. "designing" is not signing in.
	oneTimeLinkRe = regexp.MustCompile(`(?i)log-?in|(?:^|[^e])sign-?(?:in|up|on)|\bsso\b|\bauth\b|oauth|authoriz|verif|confirm|bestaetig|bestätig|activat|aktivier|reset|passw|recover|magic|subscri|unsub|opt-?out|abmeld|anmeld|registr|validat|kennwort|zur(?:ü|ue)cksetz|freischalt|abbestell|austrag|invit|einlad|accept|token|preference|einstellungen`)
	// signedParamRe names parameters that sign an address or belong to a one-time link.
	signedParamRe = regexp.MustCompile(`(?i)^(?:x-amz-.*|x-goog-.*|(?:.*[^e])?sign|.*(?:sig|signature|hmac|token|ticket|nonce|otp|jwt|checksum)|(?:access|auth|api)?_?key|key-pair-id|_?hash|h|md5|usg|st|hdne[a-z]|hdnts|_?expir(?:es?|y|ation)|exp|code|state|policy|mac|se|sp|sv)$`)
)

func isTrackingParam(name string) bool {
	if n, err := url.QueryUnescape(name); err == nil {
		name = n
	}
	name = strings.ToLower(name)
	if trackingParams[name] {
		return true
	}
	for _, p := range trackingPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// decoded returns s without percent encoding, or s itself when that is broken.
func decoded(s string) string {
	if d, err := url.PathUnescape(s); err == nil {
		return d
	}
	return s
}

// cleanLink returns raw without tracking parameters. Signed and one-time links stay untouched, and
// so do queries with a semicolon: some servers separate parameters with it.
func cleanLink(raw string) string {
	rest, frag := raw, ""
	if i := strings.IndexByte(rest, '#'); i >= 0 {
		rest, frag = rest[:i], rest[i:]
	}
	base, query, ok := strings.Cut(rest, "?")
	if !ok || strings.Contains(query, ";") || oneTimeLinkRe.MatchString(decoded(base)) || oneTimeLinkRe.MatchString(decoded(frag)) {
		return raw
	}
	parts := strings.Split(query, "&")
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		name, value, _ := strings.Cut(p, "=")
		if isTrackingParam(name) {
			continue
		}
		if n, err := url.QueryUnescape(name); err != nil || signedParamRe.MatchString(n) || oneTimeLinkRe.MatchString(n) || oneTimeLinkRe.MatchString(decoded(value)) {
			return raw
		}
		kept = append(kept, p)
	}
	if len(kept) == len(parts) {
		return raw
	}
	if len(kept) == 0 {
		return base + frag
	}
	return base + "?" + strings.Join(kept, "&") + frag
}

// mailLinkTarget is the address to open or copy for a link of msg or of a mail unfolded in its
// conversation (UI thread). It stays as it is when one of them is a sign-in mail.
func (a *App) mailLinkTarget(msg *backend.MessageDetail, raw string) string {
	if !a.cfg.App.EffectiveCleanLinks() {
		return raw
	}
	link := cleanLink(raw)
	if link == raw || letsSignIn(msg) {
		return raw
	}
	for _, it := range a.conversation.open {
		if it != nil && letsSignIn(it.detail) {
			return raw
		}
	}
	return link
}

func letsSignIn(msg *backend.MessageDetail) bool {
	return msg != nil && signin.Secret(msg.Subject, msg.BodyText+"\n"+signin.HTMLText(msg.BodyHtml))
}
