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
var trackingParams = map[string]bool{
	"fbclid": true, "gclid": true, "gclsrc": true, "dclid": true, "gbraid": true, "wbraid": true, "srsltid": true,
	"msclkid": true, "yclid": true, "twclid": true, "ttclid": true, "li_fat_id": true, "igshid": true, "rb_clickid": true,
	"mc_cid": true, "mc_eid": true, "_hsenc": true, "_hsmi": true, "hsctatracking": true, "mkt_tok": true,
	"vero_id": true, "vero_conv": true, "oly_anon_id": true, "oly_enc_id": true, "_openstat": true, "wickedid": true,
	"ml_subscriber": true, "ml_subscriber_hash": true, "ck_subscriber_id": true, "_kx": true, "dm_i": true,
}

var trackingPrefixes = []string{"utm_", "mtm_", "pk_campaign", "pk_kwd", "pk_source", "pk_medium", "pk_content"}

var (
	// oneTimeLinkRe names links that a server may check as a whole: signing in, confirming,
	// resetting, inviting, unsubscribing.
	oneTimeLinkRe = regexp.MustCompile(`(?i)log-?in|sign-?(?:in|up|on)|\bsso\b|\bauth\b|oauth|authoriz|verif|confirm|bestaetig|bestätig|activat|aktivier|reset|passw|recover|magic|unsub|opt-?out|abmeld|abbestell|austrag|invit|einlad|accept|token|preferences|einstellungen`)
	// signedParamRe names parameters that sign an address or belong to a one-time link.
	signedParamRe = regexp.MustCompile(`(?i)^(?:x-amz-.*|x-goog-.*|.*(?:sig|sign|signature|hmac|token|ticket|nonce|otp|jwt|checksum)|(?:access|auth|api)?_?key|hash|expires?|exp|code|state|policy|mac|se|sp|sv)$`)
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

// cleanLink returns raw without tracking parameters. Signed and one-time links stay untouched.
func cleanLink(raw string) string {
	rest, frag := raw, ""
	if i := strings.IndexByte(rest, '#'); i >= 0 {
		rest, frag = rest[:i], rest[i:]
	}
	base, query, ok := strings.Cut(rest, "?")
	if !ok || oneTimeLinkRe.MatchString(base) {
		return raw
	}
	parts := strings.Split(query, "&")
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		name, value, _ := strings.Cut(p, "=")
		if isTrackingParam(name) {
			continue
		}
		if n, err := url.QueryUnescape(name); err != nil || signedParamRe.MatchString(n) || oneTimeLinkRe.MatchString(n) || oneTimeLinkRe.MatchString(value) {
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

// mailLinkTarget is the address to open or copy for a link of msg (UI thread).
func (a *App) mailLinkTarget(msg *backend.MessageDetail, raw string) string {
	if !a.cfg.App.EffectiveCleanLinks() || msg != nil && signin.Secret(msg.Subject, msg.BodyText) {
		return raw
	}
	return cleanLink(raw)
}
