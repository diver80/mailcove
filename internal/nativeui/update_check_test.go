package nativeui

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/updatecheck"
)

// releaseServer answers GitHub's latest-release endpoint with body (or status) and counts hits.
func releaseServer(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/repos/diver80/mailcove/releases/latest" {
			http.NotFound(w, r)
			return
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	orig := updateCheckBaseURL
	updateCheckBaseURL = srv.URL
	t.Cleanup(func() { updateCheckBaseURL = orig })
	origKind := currentInstallKind
	currentInstallKind = func() updatecheck.InstallKind { return updatecheck.InstallDirect }
	t.Cleanup(func() { currentInstallKind = origKind })
	return srv, &hits
}

const releaseJSON = `{"tag_name":"v0.10.32","html_url":"https://github.com/diver80/mailcove/releases/tag/v0.10.32","body":"## Fixed\n- Faster sync\n- [Details](https://github.com/diver80/mailcove/pull/1)","draft":false,"prerelease":false}`

func updateTestApp(t *testing.T) (*App, *uiLoop, *testStack) {
	t.Helper()
	app, loop, st := keymapApp(t)
	app.appVersion = "0.10.31"
	return app, loop, st
}

// The automatic check finds a newer release: the hint shows on the desktop above the list and
// on the phone's home screen, "What's new" renders the notes, and the check time is persisted.
func TestUpdateHintAppearsAfterCheck(t *testing.T) {
	_, hits := releaseServer(t, http.StatusOK, releaseJSON)
	app, loop, st := updateTestApp(t)

	app.maybeAutoUpdateCheck()
	if !loop.waitUntil(t, 3*time.Second, func() bool { return app.upd.latest != nil }) {
		t.Fatalf("no release found; hits=%d checking=%v", hits.Load(), app.upd.checking)
	}
	if !app.updateBannerVisible() {
		t.Fatal("banner should be visible")
	}
	if app.upd.result != "" {
		t.Fatalf("automatic check must not set a result line: %q", app.upd.result)
	}
	if !loop.waitUntil(t, 3*time.Second, func() bool { c, _ := st.box.load(); return c.App.UpdateLastCheck > 0 }) {
		t.Fatal("last check time not persisted")
	}

	tt := ui.NewTester(app.RenderMain, 1380, 900)
	tt.Frame()
	if !tt.HasText("MailCove 0.10.32 ist verfügbar") || !tt.HasText("Was ist neu") || !tt.HasText("Download") || !tt.HasText("Diese Version überspringen") {
		t.Fatalf("desktop banner missing: %v", tt.Texts())
	}
	app.upd.notesOpen = true
	app.NotifyUI()
	tt.Frame()
	if !tt.HasText("Neu in MailCove 0.10.32") || !tt.HasText("Faster sync") {
		t.Fatalf("release notes missing: %v", tt.Texts())
	}
	app.upd.notesOpen = false
	app.NotifyUI()

	ph := ui.NewTester(app.RenderMain, 390, 844)
	ph.Frame()
	ph.Frame()
	if !app.isPhone() || !ph.HasText("MailCove 0.10.32 ist verfügbar") {
		t.Fatalf("phone banner missing (phone=%v): %v", app.isPhone(), ph.Texts())
	}

	// Skipping hides it for good and is saved; a newer release would show again.
	app.skipUpdateVersion()
	if app.updateBannerVisible() {
		t.Fatal("skipped version must hide the banner")
	}
	if !loop.waitUntil(t, 3*time.Second, func() bool { c, _ := st.box.load(); return c.App.UpdateSkipVersion == "0.10.32" }) {
		t.Fatal("skip not persisted")
	}
	app.upd.latest = &updatecheck.Release{Version: "0.10.33"}
	if !app.updateBannerVisible() {
		t.Fatal("a newer release than the skipped one must show")
	}
}

// Homebrew installs get a hint instead of the download button.
func TestUpdateHintHomebrewHasNoDownload(t *testing.T) {
	releaseServer(t, http.StatusOK, releaseJSON)
	currentInstallKind = func() updatecheck.InstallKind { return updatecheck.InstallHomebrew }
	app, _, _ := updateTestApp(t)
	app.upd.latest = &updatecheck.Release{Version: "0.10.32", URL: "https://github.com/diver80/mailcove/releases/tag/v0.10.32"}
	tt := ui.NewTester(app.RenderMain, 1380, 900)
	tt.Frame()
	if !tt.HasText("Update über Homebrew: brew upgrade") || tt.HasText("Download") {
		t.Fatalf("homebrew hint expected instead of download: %v", tt.Texts())
	}
}

// The setting off: the scheduler makes no request at all. The 24 h throttle: no request either.
func TestUpdateCheckDisabledOrThrottledMakesNoRequest(t *testing.T) {
	_, hits := releaseServer(t, http.StatusOK, releaseJSON)
	app, loop, _ := updateTestApp(t)

	off := false
	app.cfg.App.UpdateCheck = &off
	app.maybeAutoUpdateCheck()
	loop.waitUntil(t, 100*time.Millisecond, func() bool { return false })
	if hits.Load() != 0 || app.upd.checking {
		t.Fatalf("disabled setting made %d requests", hits.Load())
	}

	app.cfg.App.UpdateCheck = nil
	app.cfg.App.UpdateLastCheck = time.Now().Add(-2 * time.Hour).Unix()
	app.maybeAutoUpdateCheck()
	loop.waitUntil(t, 100*time.Millisecond, func() bool { return false })
	if hits.Load() != 0 {
		t.Fatalf("checked again within 24 h (%d requests)", hits.Load())
	}

	// Build-time switch: nothing runs, the setting is hidden.
	app.cfg.App.UpdateLastCheck = 0
	app.opts.UpdateCheckDisabled = true
	app.maybeAutoUpdateCheck()
	app.runUpdateCheck(true)
	app.StartUpdateCheck(t.Context())
	loop.waitUntil(t, 100*time.Millisecond, func() bool { return false })
	if hits.Load() != 0 || app.upd.started {
		t.Fatalf("build-disabled check ran (%d requests)", hits.Load())
	}
	app.OpenSettings()
	tt := ui.NewTester(app.RenderMain, 1380, 1400)
	tt.Frame()
	if tt.HasText("Nach Updates suchen") || !tt.HasText("Die Update-Prüfung ist in diesem Build abgeschaltet – Updates kommen über deinen Paketmanager.") {
		t.Fatalf("build-disabled settings wrong: %v", tt.Texts())
	}

	// A "dev" version never checks.
	app.opts.UpdateCheckDisabled = false
	app.appVersion = "dev"
	app.maybeAutoUpdateCheck()
	loop.waitUntil(t, 100*time.Millisecond, func() bool { return false })
	if hits.Load() != 0 {
		t.Fatal("dev build checked")
	}
}

// Rate limit and offline stay silent in the automatic check; "Check now" says so in Settings.
func TestUpdateCheckRateLimitIsSilent(t *testing.T) {
	_, hits := releaseServer(t, http.StatusForbidden, "")
	app, loop, st := updateTestApp(t)

	app.maybeAutoUpdateCheck()
	if !loop.waitUntil(t, 3*time.Second, func() bool { return hits.Load() == 1 && !app.upd.checking }) {
		t.Fatal("check did not finish")
	}
	if app.upd.latest != nil || app.upd.result != "" || app.upd.resultErr || app.updateBannerVisible() {
		t.Fatalf("rate limit surfaced in the UI: latest=%v result=%q", app.upd.latest, app.upd.result)
	}
	// The rate limit counts as the day's check (no hammering).
	if !loop.waitUntil(t, 3*time.Second, func() bool { c, _ := st.box.load(); return c.App.UpdateLastCheck > 0 }) {
		t.Fatal("rate-limited check not recorded")
	}

	app.OpenSettings()
	tt := ui.NewTester(app.RenderMain, 1380, 1400)
	tt.Frame()
	if !tt.HasText("Nach Updates suchen") || !tt.HasText("Jetzt prüfen") {
		t.Fatalf("update setting missing: %v", tt.Texts())
	}
	app.runUpdateCheck(true)
	if !loop.waitUntil(t, 3*time.Second, func() bool { return !app.upd.checking && app.upd.result != "" }) {
		t.Fatal("manual check did not finish")
	}
	app.NotifyUI()
	tt.Frame()
	if !app.upd.resultErr || !tt.HasText("Prüfen nicht möglich (offline oder GitHub-Limit erreicht). Später erneut versuchen.") {
		t.Fatalf("manual result missing: %v", tt.Texts())
	}

	// Offline: not recorded, so the next scheduler tick retries.
	updateCheckBaseURL = "http://127.0.0.1:1" // nothing listens (restored by releaseServer's cleanup)
	app.cfg.App.UpdateLastCheck = 0
	app.upd.result = ""
	app.maybeAutoUpdateCheck()
	if !loop.waitUntil(t, 5*time.Second, func() bool { return !app.upd.checking }) {
		t.Fatal("offline check did not finish")
	}
	if app.cfg.App.UpdateLastCheck != 0 || app.upd.result != "" {
		t.Fatalf("offline check recorded or surfaced: last=%d result=%q", app.cfg.App.UpdateLastCheck, app.upd.result)
	}
}

// "Check now" with a current version reports up to date; a prerelease is ignored.
func TestUpdateCheckManualUpToDateAndPrerelease(t *testing.T) {
	releaseServer(t, http.StatusOK, `{"tag_name":"v0.11.0-rc1","prerelease":true,"html_url":"https://github.com/diver80/mailcove/releases/tag/v0.11.0-rc1"}`)
	app, loop, _ := updateTestApp(t)
	app.runUpdateCheck(true)
	if !loop.waitUntil(t, 3*time.Second, func() bool { return !app.upd.checking && app.upd.result != "" }) {
		t.Fatal("manual check did not finish")
	}
	if app.upd.latest != nil || app.upd.resultErr || app.upd.result != "MailCove ist aktuell (v0.10.31)." {
		t.Fatalf("prerelease should count as up to date: latest=%v result=%q", app.upd.latest, app.upd.result)
	}
}

func TestUpdateDownloadURLOnlyThisRepo(t *testing.T) {
	if got := updateDownloadURL(&updatecheck.Release{URL: "https://evil.example/x"}); got != releasesPageURL {
		t.Fatalf("foreign URL accepted: %s", got)
	}
	ok := "https://github.com/diver80/mailcove/releases/tag/v0.10.32"
	if got := updateDownloadURL(&updatecheck.Release{URL: ok}); got != ok {
		t.Fatalf("release URL rejected: %s", got)
	}
}

// Phone parity: the update part of Settings → About renders on the phone too, in both languages.
func TestSettingsUpdatesOnPhone(t *testing.T) {
	releaseServer(t, http.StatusOK, releaseJSON)
	app, _, _ := updateTestApp(t)
	app.upd.latest = &updatecheck.Release{Version: "0.10.32", URL: "https://github.com/diver80/mailcove/releases/tag/v0.10.32"}
	app.OpenSettings()
	ph := ui.NewTester(app.RenderMain, 390, 4000)
	ph.Frame()
	ph.Frame()
	if !app.isPhone() {
		t.Fatal("phone layout expected")
	}
	for _, want := range []string{"Über MailCove", "MailCove v0.10.31", "Nach Updates suchen", "Jetzt prüfen", "Was ist neu", "Diese Version überspringen"} {
		if !ph.HasText(want) {
			t.Fatalf("phone settings miss %q: %v", want, ph.Texts())
		}
	}
	app.SetLanguage("en")
	app.NotifyUI()
	ph.Frame()
	for _, want := range []string{"About MailCove", "Check for updates", "Check now"} {
		if !ph.HasText(want) {
			t.Fatalf("english settings miss %q: %v", want, ph.Texts())
		}
	}
}
