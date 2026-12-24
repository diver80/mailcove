package updatecheck

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseAndIsNewer(t *testing.T) {
	cases := []struct {
		latest, running string
		want            bool
	}{
		{"0.10.32", "0.10.31", true},
		{"v0.10.32", "0.10.31", true},
		{"0.10.32", "v0.10.31", true},
		{"0.10.31", "0.10.31", false},
		{"v0.10.31", "0.10.31-dev", false}, // a -dev build counts as its base version
		{"0.10.32", "0.10.31-dev", true},
		{"0.10.30", "0.10.31", false},
		{"0.11.0", "0.10.99", true},
		{"1.0.0", "0.99.99", true},
		{"0.10.10", "0.10.9", true}, // numeric, not lexical
		{"0.10.32-rc1", "0.10.31", false},
		{"garbage", "0.10.31", false},
		{"0.10.32", "dev", false},
		{"0.10.32", "", false},
		{"0.11", "0.10.31", true},
	}
	for _, c := range cases {
		if got := IsNewer(c.latest, c.running); got != c.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", c.latest, c.running, got, c.want)
		}
	}
	if v, ok := Parse("v1.2.3-dev+abc"); !ok || v.String() != "1.2.3-dev" {
		t.Fatalf("Parse = %v %v", v, ok)
	}
	for _, bad := range []string{"", "1", "1..2", "1.2.3.4", "1.2.x", "1.2.3-", "-1.2.3"} {
		if _, ok := Parse(bad); ok {
			t.Errorf("Parse(%q) should fail", bad)
		}
	}
}

func TestShouldNotifySkipsSkippedVersion(t *testing.T) {
	rel := &Release{Version: "0.10.32"}
	if !ShouldNotify(rel, "0.10.31", "") {
		t.Fatal("newer release must notify")
	}
	if ShouldNotify(rel, "0.10.31", "0.10.32") || ShouldNotify(rel, "0.10.31", "v0.10.32") {
		t.Fatal("skipped version must not notify")
	}
	if !ShouldNotify(&Release{Version: "0.10.33"}, "0.10.31", "0.10.32") {
		t.Fatal("a release newer than the skipped one must notify again")
	}
	if ShouldNotify(nil, "0.10.31", "") || ShouldNotify(rel, "0.10.32", "") {
		t.Fatal("nil or not newer must not notify")
	}
}

func TestDueThrottles24h(t *testing.T) {
	now := time.Date(2026, 12, 24, 8, 0, 0, 0, time.Local)
	if !Due(time.Time{}, now) {
		t.Fatal("never checked: due")
	}
	if Due(now.Add(-23*time.Hour), now) {
		t.Fatal("23 h ago: not due")
	}
	if !Due(now.Add(-24*time.Hour), now) {
		t.Fatal("24 h ago: due")
	}
	if !Due(now.Add(48*time.Hour), now) {
		t.Fatal("future timestamp (clock change): due")
	}
}

func TestLatestRequestAndParsing(t *testing.T) {
	var gotUA, gotAccept, gotCookie, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA, gotAccept, gotCookie, gotPath = r.UserAgent(), r.Header.Get("Accept"), r.Header.Get("Cookie"), r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v0.10.32","html_url":"https://github.com/diver80/mailcove/releases/tag/v0.10.32","body":"## Fixed\n- things","draft":false,"prerelease":false}`))
	}))
	defer srv.Close()
	c := &Checker{BaseURL: srv.URL, Version: "0.10.31"}
	rel, err := c.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "0.10.32" || rel.Tag != "v0.10.32" || !strings.HasSuffix(rel.URL, "/v0.10.32") || !strings.Contains(rel.Notes, "Fixed") {
		t.Fatalf("release = %+v", rel)
	}
	if gotUA != "MailCove/0.10.31" || gotAccept != "application/vnd.github+json" || gotCookie != "" {
		t.Fatalf("headers UA=%q Accept=%q Cookie=%q", gotUA, gotAccept, gotCookie)
	}
	if gotPath != "/repos/diver80/mailcove/releases/latest" {
		t.Fatalf("path = %q", gotPath)
	}
}

func TestLatestIgnoresPrereleaseAndDraft(t *testing.T) {
	for _, body := range []string{
		`{"tag_name":"v0.11.0","prerelease":true}`,
		`{"tag_name":"v0.11.0","draft":true}`,
		`{"tag_name":"v0.11.0-beta.1"}`,
		`{"tag_name":"nightly"}`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		_, err := (&Checker{BaseURL: srv.URL}).Latest(context.Background())
		srv.Close()
		if !errors.Is(err, ErrNoRelease) {
			t.Errorf("%s: err = %v, want ErrNoRelease", body, err)
		}
	}
}

func TestLatestRateLimitAndOffline(t *testing.T) {
	for _, code := range []int{http.StatusForbidden, http.StatusTooManyRequests} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
		_, err := (&Checker{BaseURL: srv.URL}).Latest(context.Background())
		srv.Close()
		if !errors.Is(err, ErrRateLimited) || ErrorClass(err) != "rate_limited" {
			t.Errorf("HTTP %d: err = %v", code, err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close() // nothing listens any more
	_, err := (&Checker{BaseURL: url}).Latest(context.Background())
	if err == nil || ErrorClass(err) != "offline" {
		t.Fatalf("offline: err = %v class = %q", err, ErrorClass(err))
	}
	var hits atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-r.Context().Done()
	}))
	defer slow.Close()
	_, err = (&Checker{BaseURL: slow.URL, Client: &http.Client{Timeout: 50 * time.Millisecond}}).Latest(context.Background())
	if err == nil || ErrorClass(err) != "offline" {
		t.Fatalf("timeout: err = %v class = %q", err, ErrorClass(err))
	}
}

func TestDetectInstall(t *testing.T) {
	none := func(string) bool { return false }
	cask := func(p string) bool { return p == "/opt/homebrew/Caskroom/mailcove" }
	cases := []struct {
		goos, exe string
		exists    func(string) bool
		want      InstallKind
	}{
		{"darwin", "/opt/homebrew/Cellar/mailcove/0.10.31/bin/mailcove", none, InstallHomebrew},
		{"darwin", "/usr/local/Cellar/mailcove/0.10.31/bin/mailcove", none, InstallHomebrew},
		{"darwin", "/Applications/MailCove.app/Contents/MacOS/MailCove", none, InstallDirect},
		{"darwin", "/Applications/MailCove.app/Contents/MacOS/MailCove", cask, InstallHomebrew},
		{"linux", "/home/linuxbrew/.linuxbrew/Cellar/mailcove/0.10.31/bin/mailcove", none, InstallHomebrew},
		{"linux", "/usr/bin/mailcove", none, InstallPackageManager},
		{"linux", "/nix/store/abc-mailcove/bin/mailcove", none, InstallPackageManager},
		{"linux", "/home/u/.local/bin/mailcove", none, InstallDirect},
		{"windows", `C:\Users\u\AppData\Local\MailCove\mailcove.exe`, none, InstallDirect},
		{"android", "/data/app/x/lib/arm64/libmain.so", none, InstallAndroid},
		{"darwin", "", none, InstallDirect},
	}
	for _, c := range cases {
		if got := DetectInstall(c.goos, c.exe, c.exists); got != c.want {
			t.Errorf("DetectInstall(%s, %q) = %v, want %v", c.goos, c.exe, got, c.want)
		}
	}
}
