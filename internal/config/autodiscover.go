package config

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultAutodiscoverTimeout = 4 * time.Second
	maxAutodiscoverBodyBytes   = 256 * 1024
)

// AutodiscoverResult describes discovered IMAP/SMTP server settings for an email address.
type AutodiscoverResult struct {
	ProviderID    string
	DisplayName   string
	IMAPHost      string
	IMAPPort      int
	IMAPTLS       string // "tls" | "starttls"
	SMTPHost      string
	SMTPPort      int
	SMTPTLS       string // "tls" | "starttls"
	AuthType      string // "" | "xoauth2"
	OAuthProvider string // "" | "google" | "microsoft"
	Source        string // "builtin" | "domain-autoconfig" | "ispdb"
}

// AutodiscoverOptions configures network lookup endpoints and HTTP client (injectable for tests).
type AutodiscoverOptions struct {
	// DomainURL builds the domain autoconfig URL. Default: https://autoconfig.<domain>/mail/config-v1.1.xml
	DomainURL func(domain string) string
	// ISPDBURL builds the Mozilla ISPDB URL. Default: https://autoconfig.thunderbird.net/v1.1/<domain>
	ISPDBURL func(domain string) string
	// HTTPClient optionally overrides the HTTP client (e.g. httptest.NewTLSServer().Client()).
	HTTPClient *http.Client
	// Timeout caps each individual HTTPS lookup (default 4s).
	Timeout time.Duration
	// SkipBuiltin skips the local preset table (useful for testing remote XML parsing directly).
	SkipBuiltin bool
}

// DefaultAutodiscoverOptions returns production HTTPS-only autodiscovery endpoints.
func DefaultAutodiscoverOptions() AutodiscoverOptions {
	return AutodiscoverOptions{
		DomainURL: func(domain string) string {
			return "https://autoconfig." + domain + "/mail/config-v1.1.xml"
		},
		ISPDBURL: func(domain string) string {
			return "https://autoconfig.thunderbird.net/v1.1/" + url.PathEscape(domain)
		},
		Timeout: defaultAutodiscoverTimeout,
	}
}

// Autodiscover resolves IMAP/SMTP settings for an email address:
//  1. Built-in local provider table (instant, zero network)
//  2. Domain autoconfig: https://autoconfig.<domain>/mail/config-v1.1.xml
//  3. Mozilla ISPDB:     https://autoconfig.thunderbird.net/v1.1/<domain>
//
// Only HTTPS endpoints and encrypted IMAP/SMTP (SSL/TLS or STARTTLS) are accepted.
func Autodiscover(ctx context.Context, email string, opts AutodiscoverOptions) (AutodiscoverResult, bool, error) {
	dom := EmailDomain(email)
	if dom == "" {
		return AutodiscoverResult{}, false, nil
	}

	if !opts.SkipBuiltin {
		if p, ok := PresetForEmail(email); ok && p.IMAPHost != "" {
			return AutodiscoverResult{
				ProviderID:    p.ID,
				DisplayName:   p.Label,
				IMAPHost:      p.IMAPHost,
				IMAPPort:      p.IMAPPort,
				IMAPTLS:       p.IMAPTLS,
				SMTPHost:      p.SMTPHost,
				SMTPPort:      p.SMTPPort,
				SMTPTLS:       p.SMTPTLS,
				AuthType:      p.AuthType,
				OAuthProvider: p.OAuthProvider,
				Source:        "builtin",
			}, true, nil
		}
	}

	def := DefaultAutodiscoverOptions()
	domainURLFn := opts.DomainURL
	if domainURLFn == nil {
		domainURLFn = def.DomainURL
	}
	ispdbURLFn := opts.ISPDBURL
	if ispdbURLFn == nil {
		ispdbURLFn = def.ISPDBURL
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultAutodiscoverTimeout
	}

	client := cloneHTTPSClient(opts.HTTPClient, timeout)

	candidates := []struct {
		source string
		rawURL string
	}{
		{"domain-autoconfig", domainURLFn(dom)},
		{"ispdb", ispdbURLFn(dom)},
	}

	var firstErr error
	for _, cand := range candidates {
		if strings.TrimSpace(cand.rawURL) == "" {
			continue
		}
		res, ok, err := fetchAutoconfigXML(ctx, client, timeout, cand.rawURL, cand.source)
		if ok {
			return res, true, nil
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return AutodiscoverResult{}, false, firstErr
}

func cloneHTTPSClient(base *http.Client, timeout time.Duration) *http.Client {
	c := &http.Client{Timeout: timeout}
	if base != nil {
		cp := *base
		cp.Timeout = timeout
		c = &cp
	}
	prevRedirect := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL == nil || !strings.EqualFold(req.URL.Scheme, "https") {
			return errors.New("autodiscover: non-HTTPS redirect blocked")
		}
		if len(via) >= 3 {
			return errors.New("autodiscover: too many redirects")
		}
		if prevRedirect != nil {
			return prevRedirect(req, via)
		}
		return nil
	}
	return c
}

func fetchAutoconfigXML(ctx context.Context, client *http.Client, timeout time.Duration, rawURL, source string) (AutodiscoverResult, bool, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return AutodiscoverResult{}, false, fmt.Errorf("autodiscover: invalid URL")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return AutodiscoverResult{}, false, fmt.Errorf("autodiscover: HTTPS required")
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return AutodiscoverResult{}, false, err
	}
	req.Header.Set("User-Agent", "MailCove-Autoconfig/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return AutodiscoverResult{}, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return AutodiscoverResult{}, false, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAutodiscoverBodyBytes))
	if err != nil {
		return AutodiscoverResult{}, false, err
	}
	return ParseAutoconfigXML(body, source)
}

type autoconfigClientConfig struct {
	XMLName       xml.Name                `xml:"clientConfig"`
	EmailProvider autoconfigEmailProvider `xml:"emailProvider"`
}

type autoconfigEmailProvider struct {
	ID               string             `xml:"id,attr"`
	DisplayName      string             `xml:"displayName"`
	DisplayShortName string             `xml:"displayShortName"`
	IncomingServers  []autoconfigServer `xml:"incomingServer"`
	OutgoingServers  []autoconfigServer `xml:"outgoingServer"`
}

type autoconfigServer struct {
	Type           string   `xml:"type,attr"`
	Hostname       string   `xml:"hostname"`
	Port           string   `xml:"port"`
	SocketType     string   `xml:"socketType"`
	Authentication []string `xml:"authentication"`
}

// ParseAutoconfigXML parses a Mozilla/Thunderbird clientConfig v1.1 XML document into an
// encrypted IMAP/SMTP AutodiscoverResult. Unencrypted ("plain") servers are ignored.
func ParseAutoconfigXML(data []byte, source string) (AutodiscoverResult, bool, error) {
	var doc autoconfigClientConfig
	if err := xml.Unmarshal(data, &doc); err != nil {
		return AutodiscoverResult{}, false, err
	}
	imapSrv, hasIMAP := pickAutoconfigServer(doc.EmailProvider.IncomingServers, "imap")
	if !hasIMAP {
		return AutodiscoverResult{}, false, nil
	}
	smtpSrv, hasSMTP := pickAutoconfigServer(doc.EmailProvider.OutgoingServers, "smtp")

	name := strings.TrimSpace(doc.EmailProvider.DisplayShortName)
	if name == "" {
		name = strings.TrimSpace(doc.EmailProvider.DisplayName)
	}
	res := AutodiscoverResult{
		ProviderID:  strings.TrimSpace(doc.EmailProvider.ID),
		DisplayName: name,
		IMAPHost:    imapSrv.host,
		IMAPPort:    imapSrv.port,
		IMAPTLS:     imapSrv.tls,
		Source:      source,
	}
	if hasSMTP {
		res.SMTPHost = smtpSrv.host
		res.SMTPPort = smtpSrv.port
		res.SMTPTLS = smtpSrv.tls
	} else {
		res.SMTPPort = 465
		res.SMTPTLS = "tls"
	}
	return res, true, nil
}

type parsedAutoconfigServer struct {
	host string
	port int
	tls  string
	rank int
}

func pickAutoconfigServer(servers []autoconfigServer, wantType string) (parsedAutoconfigServer, bool) {
	var best parsedAutoconfigServer
	found := false
	for _, srv := range servers {
		if !strings.EqualFold(strings.TrimSpace(srv.Type), wantType) {
			continue
		}
		host := strings.TrimSpace(srv.Hostname)
		if !isValidAutoconfigHost(host) {
			continue
		}
		port, err := strconv.Atoi(strings.TrimSpace(srv.Port))
		if err != nil || port <= 0 || port > 65535 {
			continue
		}
		tlsMode := ""
		rank := 0
		switch strings.ToUpper(strings.TrimSpace(srv.SocketType)) {
		case "SSL", "TLS":
			tlsMode = "tls"
			rank = 2
		case "STARTTLS":
			tlsMode = "starttls"
			rank = 1
		default:
			// Never accept unencrypted "plain" servers from autoconfig.
			continue
		}
		if !found || rank > best.rank {
			best = parsedAutoconfigServer{host: host, port: port, tls: tlsMode, rank: rank}
			found = true
		}
	}
	return best, found
}

func isValidAutoconfigHost(host string) bool {
	if host == "" || len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}
