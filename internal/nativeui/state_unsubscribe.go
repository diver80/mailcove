package nativeui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

// parseUnsubscribeTargets extracts https:// and mailto: URIs from RFC 2369 List-Unsubscribe
// and checks RFC 8058 List-Unsubscribe-Post one-click support.
func parseUnsubscribeTargets(msg *backend.MessageDetail) (httpsURL, mailtoURI string, oneClick bool) {
	if msg == nil {
		return "", "", false
	}
	return mailengine.ParseUnsubscribeHeaders(msg.Headers)
}

// PerformUnsubscribe triggers RFC 8058 one-click HTTPS POST, opens the https unsubscribe URL in
// the system browser, or opens a prefilled mailto unsubscribe compose draft.
func (a *App) PerformUnsubscribe(ctx context.Context, msg *backend.MessageDetail) {
	if msg == nil {
		return
	}
	httpsURL, mailtoURI, oneClick := parseUnsubscribeTargets(msg)
	a.executeUnsubscribeTarget(ctx, msg.AccountID, httpsURL, mailtoURI, oneClick)
}

var (
	errBlockedUnsubscribeTarget = errors.New("blocked unsafe unsubscribe target")
	reservedUnsubscribePrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("fec0::/10"),
		netip.MustParsePrefix("2001:db8::/32"),
	}
)

func isPublicNonLocalIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	for _, pfx := range reservedUnsubscribePrefixes {
		if pfx.Contains(addr) {
			return false
		}
	}
	return true
}

func isSafePublicHTTPSURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	rawHost := strings.TrimSpace(u.Hostname())
	if strings.Contains(rawHost, "%") {
		return false
	}
	host := strings.ToLower(strings.TrimRight(rawHost, "."))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return false
	}
	if addr, perr := netip.ParseAddr(host); perr == nil {
		return isPublicNonLocalIP(addr.AsSlice())
	}
	// Reject integer, octal, or hex IPv4 tricks (e.g. 2130706433, 0177.0.0.1, 0x7f.1) that netip refuses.
	if !strings.ContainsAny(host, "ghijklmnopqrstuvwxyz") && !strings.Contains(host, ":") {
		if _, nerr := strconv.ParseUint(host, 0, 64); nerr == nil {
			return false
		}
		allNumericLabels := true
		for _, seg := range strings.Split(host, ".") {
			if seg == "" {
				continue
			}
			if _, serr := strconv.ParseUint(seg, 0, 64); serr != nil {
				allNumericLabels = false
				break
			}
		}
		if allNumericLabels {
			return false
		}
	}
	return true
}

func safePublicHTTPClient() (*http.Client, func()) {
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("lookup %s failed", host)
			}
			sawPublic := false
			var lastErr error
			for _, ipAddr := range ips {
				if !isPublicNonLocalIP(ipAddr.IP) {
					continue
				}
				sawPublic = true
				conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
				if derr == nil {
					return conn, nil
				}
				lastErr = derr
			}
			if !sawPublic {
				return nil, fmt.Errorf("%w: %s", errBlockedUnsubscribeTarget, host)
			}
			return nil, lastErr
		},
	}
	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || !isSafePublicHTTPSURL(req.URL.String()) {
				return fmt.Errorf("%w: unsafe redirect", errBlockedUnsubscribeTarget)
			}
			return nil
		},
	}
	return client, tr.CloseIdleConnections
}

func (a *App) executeUnsubscribeTarget(ctx context.Context, accountID, httpsURL, mailtoURI string, oneClick bool) {
	if httpsURL != "" {
		if !isSafePublicHTTPSURL(httpsURL) {
			a.toast(a.tr("Unsichere Abmelde-URL blockiert", "Blocked unsafe unsubscribe URL"), "error")
			return
		}
		if oneClick {
			go func(u string) {
				c, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				req, err := http.NewRequestWithContext(c, http.MethodPost, u, strings.NewReader("List-Unsubscribe=One-Click"))
				if err == nil {
					req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					cl, closeIdle := safePublicHTTPClient()
					resp, rerr := cl.Do(req)
					closeIdle()
					if rerr == nil {
						_ = resp.Body.Close()
						if resp.StatusCode >= 200 && resp.StatusCode < 300 {
							a.emitUpdate(func() {
								a.toast(a.tr("Newsletter-Abmeldung gesendet", "Unsubscribe request sent"), "success")
							})
							return
						}
					} else if errors.Is(rerr, errBlockedUnsubscribeTarget) {
						a.emitUpdate(func() {
							a.toast(a.tr("Unsichere Abmelde-URL blockiert", "Blocked unsafe unsubscribe URL"), "error")
						})
						return
					}
				}
				_ = openExternalURLFn(u)
			}(httpsURL)
			return
		}
		_ = openExternalURLFn(httpsURL)
		return
	}
	if mailtoURI != "" {
		u, err := url.Parse(mailtoURI)
		if err != nil {
			return
		}
		a.guardComposeOpen(func() {
			a.initComposeCommon(accountID)
			a.composeTo = u.Opaque
			if subj := strings.TrimSpace(u.Query().Get("subject")); subj != "" {
				a.composeSubject = subj
			} else {
				a.composeSubject = "Unsubscribe"
			}
			body := strings.TrimSpace(u.Query().Get("body"))
			a.composeBody = body
			a.composeBodyHTML = buildComposeEditorInitialHTML(body, "", "", "", nil, "")
			a.composeEditorGen++
			a.composeBaseline = a.composeSnapshot()
		})
	}
}
