// Package updatecheck asks GitHub whether a newer MailCove release exists. It never downloads or
// installs anything and sends no identifiers: one anonymous GET of the public "latest release"
// endpoint with a User-Agent naming the running version, no cookies, a short timeout.
package updatecheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the GitHub REST API root; tests inject an httptest server instead.
const DefaultBaseURL = "https://api.github.com"

// Repo is the GitHub repository whose releases are checked.
const Repo = "diver80/mailcove"

// Interval is the minimum time between two automatic checks.
const Interval = 24 * time.Hour

// DefaultTimeout bounds one check (connect + response).
const DefaultTimeout = 10 * time.Second

// maxBody caps the release JSON read (release notes can be long, but not megabytes).
const maxBody = 1 << 20

var (
	// ErrRateLimited is returned for HTTP 403/429 (GitHub's anonymous rate limit).
	ErrRateLimited = errors.New("updatecheck: rate limited")
	// ErrNoRelease is returned when the latest release is a draft/prerelease or has no usable tag.
	ErrNoRelease = errors.New("updatecheck: no stable release")
)

// Release is the newest stable release.
type Release struct {
	Version string // normalized, without "v" (e.g. "0.10.32")
	Tag     string // as published (e.g. "v0.10.32")
	URL     string // release page (html_url)
	Notes   string // release notes (markdown)
}

// Checker fetches the latest release.
type Checker struct {
	BaseURL string       // default DefaultBaseURL
	Client  *http.Client // default: a client with DefaultTimeout and no cookie jar
	Version string       // running version, used for the User-Agent only
}

type ghRelease struct {
	TagName    string `json:"tag_name"`
	HTMLURL    string `json:"html_url"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// Latest returns the newest stable release. Drafts and prereleases yield ErrNoRelease.
func (c *Checker) Latest(ctx context.Context) (*Release, error) {
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: DefaultTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/repos/"+Repo+"/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	ua := "MailCove"
	if v := strings.TrimSpace(c.Version); v != "" {
		ua += "/" + v
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		return nil, ErrRateLimited
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNoRelease
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("updatecheck: HTTP %d", resp.StatusCode)
	}
	var gr ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&gr); err != nil {
		return nil, fmt.Errorf("updatecheck: decode: %w", err)
	}
	if gr.Draft || gr.Prerelease {
		return nil, ErrNoRelease
	}
	v, ok := Parse(gr.TagName)
	if !ok || v.Pre != "" {
		return nil, ErrNoRelease
	}
	return &Release{Version: v.String(), Tag: strings.TrimSpace(gr.TagName), URL: strings.TrimSpace(gr.HTMLURL), Notes: gr.Body}, nil
}

// Version is a parsed semantic version (major.minor.patch[-pre]); build metadata is dropped.
type Version struct {
	Major, Minor, Patch int
	Pre                 string
}

func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Pre != "" {
		s += "-" + v.Pre
	}
	return s
}

// Parse reads "1.2.3", "v1.2.3", "1.2.3-dev", "1.2" (patch 0). It reports false for anything else.
func Parse(s string) (Version, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var v Version
	if i := strings.IndexByte(s, '-'); i >= 0 {
		v.Pre = s[i+1:]
		s = s[:i]
		if v.Pre == "" {
			return Version{}, false
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return Version{}, false
	}
	nums := [3]int{}
	for i, p := range parts {
		if p == "" {
			return Version{}, false
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return Version{}, false
		}
		nums[i] = n
	}
	v.Major, v.Minor, v.Patch = nums[0], nums[1], nums[2]
	return v, true
}

// compareCore compares major.minor.patch only.
func compareCore(a, b Version) int {
	for _, d := range [3][2]int{{a.Major, b.Major}, {a.Minor, b.Minor}, {a.Patch, b.Patch}} {
		if d[0] != d[1] {
			if d[0] < d[1] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// IsNewer reports whether latest is a newer release than the running version. The running
// version's pre-release suffix is ignored: the source tree carries "X.Y.Z-dev" between releases
// for the version that was released last, so a "0.10.31-dev" build counts as 0.10.31 and is only
// told about 0.10.32 and later (strict semver would nag it about 0.10.31 itself). Unparseable
// versions (e.g. "dev", "") never report an update.
func IsNewer(latest, running string) bool {
	l, ok1 := Parse(latest)
	r, ok2 := Parse(running)
	if !ok1 || !ok2 || l.Pre != "" {
		return false
	}
	return compareCore(l, r) > 0
}

// ShouldNotify reports whether rel deserves a hint: newer than running and not the version the
// user chose to skip.
func ShouldNotify(rel *Release, running, skipped string) bool {
	if rel == nil || !IsNewer(rel.Version, running) {
		return false
	}
	if s, ok := Parse(skipped); ok {
		if l, ok := Parse(rel.Version); ok && compareCore(l, s) == 0 {
			return false
		}
	}
	return true
}

// Due reports whether an automatic check may run: never checked, last check at least Interval
// ago, or a last-check time in the future (clock changed).
func Due(last, now time.Time) bool {
	if last.IsZero() || last.After(now) {
		return true
	}
	return now.Sub(last) >= Interval
}

// ErrorClass names a failed check for a one-line log without any URL, header or body:
// "rate_limited", "no_release", "offline" (network/timeout) or "error".
func ErrorClass(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrRateLimited):
		return "rate_limited"
	case errors.Is(err, ErrNoRelease):
		return "no_release"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "offline"
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return "offline"
	}
	return "error"
}
