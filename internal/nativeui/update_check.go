package nativeui

import (
	"context"
	"log"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/safe"
	"github.com/diver80/mailcove/internal/updatecheck"
)

// updateUI is the state of the daily release check (UI thread only).
type updateUI struct {
	latest    *updatecheck.Release // newest stable release when it is newer than this build
	checking  bool
	seq       uint64 // guards against a stale result after a newer check started
	manual    bool   // the running check was started with "Check now"
	result    string // outcome of the last manual check, shown in Settings
	resultErr bool
	notesOpen bool
	md        markdown.Options
	dismissed bool // banner closed for this session ("Skip this version" persists instead)
	started   bool
	loggedErr bool // one log line per session for a failed check
	install   updatecheck.InstallKind
	installOK bool
}

// Replaceable in tests.
var (
	updateCheckBaseURL  = updatecheck.DefaultBaseURL
	updateFirstDelay    = 90 * time.Second
	updateCheckInterval = time.Hour // how often the scheduler asks whether a check is due
	currentInstallKind  = func() updatecheck.InstallKind { return updatecheck.CurrentInstall(runtime.GOOS) }
)

// releasesPageURL is opened when a release carries no usable link.
const releasesPageURL = "https://github.com/diver80/mailcove/releases/latest"

// updateCheckAvailable reports whether this build may check for updates at all: not switched
// off at build time and a real release version (a "dev" or empty version never checks).
func (a *App) updateCheckAvailable() bool {
	if a.opts.UpdateCheckDisabled {
		return false
	}
	_, ok := updatecheck.Parse(a.appVersion)
	return ok
}

// updateCheckEnabled: available and the "Check for updates" setting is on.
func (a *App) updateCheckEnabled() bool {
	return a.updateCheckAvailable() && a.cfg.App.EffectiveUpdateCheck()
}

func (a *App) installKind() updatecheck.InstallKind {
	if !a.upd.installOK {
		a.upd.install = currentInstallKind()
		a.upd.installOK = true
	}
	return a.upd.install
}

// StartUpdateCheck schedules the automatic check: the first a little after start, then the
// scheduler asks every updateCheckInterval whether 24 h have passed since the last one. The
// check itself runs off the UI thread; nothing runs when the build or the setting turns it off.
func (a *App) StartUpdateCheck(ctx context.Context) {
	if a.upd.started || !a.updateCheckAvailable() {
		return
	}
	a.upd.started = true
	safe.Go("ui.updatecheck.scheduler", func() {
		wait := updateFirstDelay
		for {
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
			a.postUI(a.maybeAutoUpdateCheck)
			wait = updateCheckInterval
		}
	})
}

// maybeAutoUpdateCheck starts a check when the setting is on and the last one is a day old (UI thread).
func (a *App) maybeAutoUpdateCheck() {
	if !a.updateCheckEnabled() || a.upd.checking {
		return
	}
	var last time.Time
	if a.cfg.App.UpdateLastCheck > 0 {
		last = time.Unix(a.cfg.App.UpdateLastCheck, 0)
	}
	if !updatecheck.Due(last, clockNow()) {
		return
	}
	a.runUpdateCheck(false)
}

// runUpdateCheck asks GitHub in the background (UI thread). manual is the "Check now" button,
// which reports its outcome in Settings; automatic checks fail silently.
func (a *App) runUpdateCheck(manual bool) {
	if !a.updateCheckAvailable() || a.upd.checking {
		return
	}
	a.upd.seq++
	seq := a.upd.seq
	a.upd.checking = true
	a.upd.manual = manual
	if manual {
		a.upd.result, a.upd.resultErr = "", false
	}
	checker := &updatecheck.Checker{BaseURL: updateCheckBaseURL, Version: a.appVersion}
	a.goSafe("updatecheck", func() {
		ctx, cancel := context.WithTimeout(context.Background(), updatecheck.DefaultTimeout)
		defer cancel()
		rel, err := checker.Latest(ctx)
		a.emitUpdate(func() { a.applyUpdateResult(seq, rel, err) })
	})
}

// applyUpdateResult takes a finished check's outcome (UI thread).
func (a *App) applyUpdateResult(seq uint64, rel *updatecheck.Release, err error) {
	if seq != a.upd.seq {
		return
	}
	manual := a.upd.manual
	a.upd.checking, a.upd.manual = false, false
	class := updatecheck.ErrorClass(err)
	if class != "offline" {
		// Offline checks retry at the next scheduler tick; every other outcome (incl. the rate
		// limit) counts as the day's check.
		now := clockNow().Unix()
		a.cfg.App.UpdateLastCheck = now
		a.updateConfigAsync(func(c *config.Config) error {
			c.App.UpdateLastCheck = now
			return nil
		})
	}
	if err != nil && class != "no_release" {
		if !a.upd.loggedErr {
			a.upd.loggedErr = true
			log.Printf("mailcove: update check skipped (%s)", class)
		}
		if manual {
			a.upd.result = a.tr("Prüfen nicht möglich (offline oder GitHub-Limit erreicht). Später erneut versuchen.",
				"Could not check (offline or GitHub limit reached). Try again later.")
			a.upd.resultErr = true
		}
		return
	}
	if rel != nil && updatecheck.IsNewer(rel.Version, a.appVersion) {
		a.upd.latest = rel
	} else {
		a.upd.latest = nil
	}
	if manual {
		if a.upd.latest != nil {
			a.upd.result = a.trf("MailCove %s ist verfügbar.", "MailCove %s is available.", a.upd.latest.Version)
		} else {
			a.upd.result = a.trf("MailCove ist aktuell (%s).", "MailCove is up to date (%s).", a.versionTag())
		}
	}
}

// updateBannerVisible: a newer, not skipped release and the banner not closed this session.
func (a *App) updateBannerVisible() bool {
	return a.upd.latest != nil && !a.upd.dismissed && a.updateCheckEnabled() &&
		updatecheck.ShouldNotify(a.upd.latest, a.appVersion, a.cfg.App.UpdateSkipVersion)
}

// skipUpdateVersion hides the hint for the current release until a newer one appears (UI thread).
func (a *App) skipUpdateVersion() {
	if a.upd.latest == nil {
		return
	}
	v := a.upd.latest.Version
	a.cfg.App.UpdateSkipVersion = v
	a.updateConfigAsync(func(c *config.Config) error {
		c.App.UpdateSkipVersion = v
		return nil
	})
	a.toast(a.trf("Version %s wird übersprungen.", "Skipping version %s.", v), "info")
}

// updateDownloadURL is the release page, only when it is this repository's page on GitHub.
func updateDownloadURL(rel *updatecheck.Release) string {
	if rel != nil {
		u := strings.TrimSpace(rel.URL)
		if isSafeWebURL(u) && strings.HasPrefix(u, "https://github.com/"+updatecheck.Repo+"/") {
			return u
		}
	}
	return releasesPageURL
}

func (a *App) openUpdateDownload() {
	if err := openExternalURLFn(updateDownloadURL(a.upd.latest)); err != nil {
		a.toast(a.tr("Browser konnte nicht geöffnet werden.", "Could not open the browser."), "error")
	}
}

// updateManagedHint is the text shown instead of a download link for Homebrew and system
// package installs ("" for direct downloads and Android).
func (a *App) updateManagedHint() string {
	switch a.installKind() {
	case updatecheck.InstallHomebrew:
		return a.tr("Update über Homebrew: brew upgrade", "Update via Homebrew: brew upgrade")
	case updatecheck.InstallPackageManager:
		return a.tr("Update über deinen Paketmanager", "Update via your package manager")
	}
	return ""
}

// renderUpdateActions draws "What's new", "Download" (or the package-manager hint) and "Skip
// this version" for a.upd.latest (banner and Settings).
func (a *App) renderUpdateActions(prefix string, phone bool) {
	fs := float32(12)
	if phone {
		fs = 13.5
	}
	ui.Button(a.tr("Was ist neu", "What's new")).Key(prefix + "-notes").OnClick(func() {
		a.upd.notesOpen = true
		a.notifyUI()
	})
	if hint := a.updateManagedHint(); hint != "" {
		ui.Text(hint).Key(prefix+"-managed").Style(style.FontSize(fs), style.TextColor(style.Palette.TextMuted), style.MinWidth(0))
	} else {
		lbl := a.tr("Download", "Download")
		if isMobileOS() {
			lbl = a.tr("Release-Seite öffnen", "Open release page")
		}
		ui.PrimaryButton(lbl).Key(prefix + "-download").OnClick(func() {
			a.openUpdateDownload()
			a.notifyUI()
		})
	}
	ui.Button(a.tr("Diese Version überspringen", "Skip this version")).Key(prefix + "-skip").OnClick(func() {
		a.skipUpdateVersion()
		a.notifyUI()
	})
}

// renderUpdateBanner is the unobtrusive "MailCove X.Y.Z is available" hint above the mail list
// (desktop) and on the phone's home screen.
func (a *App) renderUpdateBanner(phone bool) {
	if !a.updateBannerVisible() {
		return
	}
	rel := a.upd.latest
	padV, padH := float32(6), float32(14)
	fs := float32(12.5)
	if phone {
		padV, padH = 9, 16
		fs = 14
	}
	ui.Row().Key("upd-banner").Style(style.Width(style.Fill), style.Padding(padV, padH), style.Gap(8), style.Align(style.Center), style.Wrap(phone),
		style.Background(withAlpha(style.Palette.Accent, 0.10))).Children(func() {
		statusDot(style.Palette.Accent, 8)
		ui.Text(a.trf("MailCove %s ist verfügbar", "MailCove %s is available", rel.Version)).
			Style(style.FontSize(fs), style.FontWeight(style.Bold), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0))
		a.renderUpdateActions("upd", phone)
		iconBtn("upd-dismiss", iconX, a.tr("Ausblenden", "Hide"), style.Color{}, false).OnClick(func() {
			a.upd.dismissed = true
			a.notifyUI()
		})
	})
}

// renderReleaseNotesDialog shows the release notes as markdown with the app's link policy
// (safe web links through the app's opener, other schemes dropped).
func (a *App) renderReleaseNotesDialog() {
	a.trackDialog(&a.upd.notesOpen)
	if a.upd.latest == nil {
		a.upd.notesOpen = false
		return
	}
	rel := a.upd.latest
	maxH := float32(480)
	if a.winH > 0 {
		maxH = min(480, max(200, a.winH-220))
	}
	a.modal(&a.upd.notesOpen, func() {
		ui.Column().Key("upd-notes-dlg").Style(style.Width(a.modalW(620)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.Gap(10)).Children(func() {
			a.modalHeader("upd-notes-x", iconDownload, a.trf("Neu in MailCove %s", "New in MailCove %s", rel.Version), "", nil, func() {
				a.upd.notesOpen = false
			})
			notes := strings.TrimSpace(rel.Notes)
			if notes == "" {
				notes = a.tr("Keine Release-Notes vorhanden.", "No release notes.")
			}
			ui.ScrollView().Key("upd-notes-scroll").Style(style.Width(style.Fill), style.MaxHeight(maxH)).Children(func() {
				markdown.View(notes, a.aiAnswerMarkdownOpts(&a.upd.md))
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Spacer()
				if a.updateManagedHint() == "" {
					ui.Button(a.tr("Release-Seite öffnen", "Open release page")).Key("upd-notes-open").OnClick(func() {
						a.openUpdateDownload()
						a.notifyUI()
					})
				}
				ui.Button(a.tr("Schließen", "Close")).Key("upd-notes-close").OnClick(func() {
					a.upd.notesOpen = false
					a.notifyUI()
				})
			})
		})
	})
}

// renderSettingsUpdates is the "Updates" part of Settings → General (desktop and phone).
func (a *App) renderSettingsUpdates(field func(string, string, func()), note func(string, style.Color)) {
	if !a.updateCheckAvailable() {
		if a.opts.UpdateCheckDisabled {
			note(a.tr("Die Update-Prüfung ist in diesem Build abgeschaltet – Updates kommen über deinen Paketmanager.",
				"The update check is turned off in this build – updates come through your package manager."), style.Palette.TextMuted)
		}
		return
	}
	field("set-upd", a.tr("Updates", "Updates"), func() {
		on := a.cfg.App.EffectiveUpdateCheck()
		onSig := ui.NewSignal(on)
		ui.Checkbox(onSig, a.tr("Nach Updates suchen", "Check for updates")).Key("set-upd-c").OnChange(func() {
			v := onSig.Peek()
			a.cfg.App.UpdateCheck = &v
			if cfg, err := a.updateConfig(func(c *config.Config) error {
				vc := v
				c.App.UpdateCheck = &vc
				return nil
			}); err == nil {
				a.applyConfig(cfg)
			}
			a.notifyUI()
		})
		lbl := a.tr("Jetzt prüfen", "Check now")
		if a.upd.checking {
			lbl = a.tr("Prüfe …", "Checking …")
		}
		btn := ui.Button(lbl).Key("set-upd-now")
		if a.upd.checking {
			btn.Disabled(true)
		}
		btn.OnClick(func() {
			a.runUpdateCheck(true)
			a.notifyUI()
		})
	})
	note(a.tr("Fragt höchstens einmal am Tag bei GitHub nach der neuesten Version. Es wird nichts automatisch installiert und keine Kennung gesendet.",
		"Asks GitHub for the newest version at most once a day. Nothing is installed automatically and no identifier is sent."), style.Palette.TextMuted)
	if a.upd.result != "" {
		clr := style.Palette.Success
		if a.upd.resultErr {
			clr = style.Palette.Warning
		}
		ui.Text(a.upd.result).Key("set-upd-result").Style(style.FontSize(12), style.TextColor(clr))
	}
	if a.upd.latest != nil {
		ui.Row().Key("set-upd-avail").Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
			a.renderUpdateActions("set-upd", a.isPhone())
		})
	}
}
