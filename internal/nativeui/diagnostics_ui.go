package nativeui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/diagnostics"
	"github.com/diver80/mailcove/internal/mailengine"
)

// diagUI is the "Copy diagnostics" / "Report a problem" preview and the one-time hint after an
// unexpected exit (UI thread only).
type diagUI struct {
	open    bool
	report  bool // opened via "Report a problem …": the dialog leads with opening GitHub
	loading bool
	text    string // the exact text that is copied
	seq     uint64

	crashHint     bool   // show "MailCove quit unexpectedly" banner
	crashChecked  bool   // CheckPreviousCrash ran
	crashHintName string // file name of the crash log the hint is about
}

// Replaceable in tests.
var (
	writeClipboardText = func(s string) { mygo.Clipboard.WriteText(s) }
	userHomeDir        = os.UserHomeDir
)

// diagSnapshot is what the report needs from App state, copied on the UI thread.
type diagSnapshot struct {
	in       diagnostics.Input
	crashDir string
	current  string
	direct   DirectController
}

// snapshotDiagnostics collects the report's facts from App state (UI thread). Per account only
// the masked host, auth kind and sync state/error class are kept; addresses, user names and
// hosts go into the scrubber as literals so they vanish from the log sections too.
func (a *App) snapshotDiagnostics() diagSnapshot {
	cfg := a.cfg
	platform := "desktop"
	if isMobileOS() {
		platform = "phone"
	} else if a.isPhone() {
		platform = "desktop (phone layout)"
	}
	aiType := ""
	if cfg.Features.Assistant {
		p := cfg.AI.Default
		if strings.TrimSpace(p.Backend) == "" {
			p = cfg.AI.Agent
		}
		aiType = ai.CanonicalBackend(p.Backend)
	} else {
		aiType = "off"
	}
	status := map[string]mailengine.AccountSyncStatus{}
	for _, st := range a.direct.accounts {
		status[st.AccountID] = st
	}
	home, _ := userHomeDir()
	sc := diagnostics.Scrubber{Home: home}
	var accounts []diagnostics.Account
	for _, acc := range cfg.Direct.Accounts {
		st, hasSt := status[acc.ID]
		state := "ok"
		if hasSt && st.State != "" {
			state = st.State
		}
		errMsg := a.syncErrors[acc.ID]
		if errMsg == "" && hasSt {
			errMsg = st.LastError
		}
		errClass := ""
		if errMsg != "" {
			if !hasSt || st.State == "" {
				state = "error"
			}
			if code, _ := classifyErrorMessage(errMsg); code != "" {
				errClass = code
			} else {
				errClass = "other"
			}
		}
		accounts = append(accounts, diagnostics.Account{
			Host:          acc.IMAPHost,
			AuthType:      acc.AuthType,
			OAuthProvider: acc.OAuthProvider,
			Enabled:       acc.Enabled,
			NeedsPassword: acc.NeedsPassword,
			State:         state,
			ErrorClass:    errClass,
		})
		sc.Literals = append(sc.Literals, diagnostics.AccountLiterals(acc.Email, acc.Username, acc.Name, acc.DisplayName, acc.IMAPHost, acc.SMTPHost)...)
		sc.Literals = append(sc.Literals, diagnostics.Literal{Value: acc.ID, Repl: "<account-id>"})
		for _, al := range acc.Aliases {
			sc.Literals = append(sc.Literals, diagnostics.AccountLiterals(al.Email, "", "", al.DisplayName)...)
		}
	}
	return diagSnapshot{
		in: diagnostics.Input{
			Version:   a.appVersion,
			GOOS:      runtime.GOOS,
			GOARCH:    runtime.GOARCH,
			Platform:  platform,
			ReadOnly:  a.readOnly,
			AIBackend: aiType,
			Accounts:  accounts,
			Scrubber:  sc,
		},
		crashDir: a.opts.CrashDir,
		current:  a.opts.CrashLogPath,
		direct:   a.opts.Direct,
	}
}

// buildDiagnostics reads the crash and account logs and renders the report (any goroutine).
func buildDiagnostics(snap diagSnapshot) string {
	in := snap.in
	in.CrashLog = diagnostics.NewestCrashLog(snap.crashDir, snap.current)
	if snap.direct != nil {
		_, in.DiagLog = snap.direct.AccountDiagLog()
	} else {
		_, in.DiagLog = mailengine.ReadAccountDiagLog()
	}
	return diagnostics.Build(in)
}

// openDiagnostics opens the preview and builds the text in the background (UI thread): the log
// files are read off the UI thread.
func (a *App) openDiagnostics(report bool) {
	d := &a.diag
	d.seq++
	seq := d.seq
	d.open, d.report, d.loading, d.text = true, report, true, ""
	snap := a.snapshotDiagnostics()
	a.goSafe("diagnostics.build", func() {
		text := buildDiagnostics(snap)
		a.emitUpdate(func() {
			if seq != a.diag.seq {
				return
			}
			a.diag.loading = false
			a.diag.text = text
		})
	})
}

func (a *App) copyDiagnostics() bool {
	if a.diag.loading || a.diag.text == "" {
		return false
	}
	writeClipboardText(a.diag.text)
	return true
}

// reportProblem copies the report and opens GitHub's bug form; the text is never put into the
// URL, the user pastes it.
func (a *App) reportProblem() {
	if !a.copyDiagnostics() {
		return
	}
	if err := openExternalURLFn(diagnostics.IssueURL); err != nil {
		a.toast(a.tr("Browser konnte nicht geöffnet werden.", "Could not open the browser."), "error")
		return
	}
	a.toast(a.tr("Diagnose kopiert – bitte im Formular unter „Diagnostics“ einfügen.", "Diagnostics copied – paste them into the form's “Diagnostics” field."), "success")
}

// CheckPreviousCrash looks for a crash log of an earlier run and, once per crash, offers the
// diagnostics on start (UI thread; the directory scan runs in the background).
func (a *App) CheckPreviousCrash() {
	if a.diag.crashChecked || a.opts.CrashDir == "" {
		return
	}
	a.diag.crashChecked = true
	dir, cur := a.opts.CrashDir, a.opts.CrashLogPath
	a.goSafe("diagnostics.crashcheck", func() {
		p := diagnostics.NewestCrashLog(dir, cur)
		if p == "" {
			return
		}
		name := filepath.Base(p)
		a.emitUpdate(func() {
			if a.cfg.App.CrashHintSeen == name {
				return
			}
			a.diag.crashHint = true
			a.diag.crashHintName = name
			// Shown once: remembered right away, so the next start stays quiet even if the
			// hint is ignored.
			a.cfg.App.CrashHintSeen = name
			a.updateConfigAsync(func(c *config.Config) error {
				c.App.CrashHintSeen = name
				return nil
			})
		})
	})
}

// renderCrashHintBanner is the gentle hint after an unexpected exit (desktop and phone).
func (a *App) renderCrashHintBanner(phone bool) {
	if !a.diag.crashHint {
		return
	}
	padV, padH := float32(6), float32(14)
	fs := float32(12.5)
	if phone {
		padV, padH = 9, 16
		fs = 14
	}
	ui.Row().Key("crash-hint").Style(style.Width(style.Fill), style.Padding(padV, padH), style.Gap(8), style.Align(style.Center), style.Wrap(phone),
		style.Background(withAlpha(style.Palette.Warning, 0.12))).Children(func() {
		statusDot(style.Palette.Warning, 8)
		ui.Text(a.tr("MailCove wurde unerwartet beendet – Diagnose kopieren?", "MailCove quit unexpectedly – copy diagnostics?")).
			Style(style.FontSize(fs), style.FontWeight(style.Bold), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0))
		ui.Button(a.tr("Diagnose ansehen", "View diagnostics")).Key("crash-hint-view").OnClick(func() {
			a.diag.crashHint = false
			a.openDiagnostics(false)
			a.notifyUI()
		})
		ui.Button(a.tr("Fehler melden …", "Report a problem …")).Key("crash-hint-report").OnClick(func() {
			a.diag.crashHint = false
			a.openDiagnostics(true)
			a.notifyUI()
		})
		iconBtn("crash-hint-dismiss", iconX, a.tr("Ausblenden", "Hide"), style.Color{}, false).OnClick(func() {
			a.diag.crashHint = false
			a.notifyUI()
		})
	})
}

// renderSettingsDiagnostics is the "Report a problem" part of Settings → General.
func (a *App) renderSettingsDiagnostics(field func(string, string, func()), note func(string, style.Color)) {
	field("set-diag", a.tr("Problem melden", "Report a problem"), func() {
		ui.Button(a.tr("Diagnose kopieren", "Copy diagnostics")).Key("set-diag-preview").OnClick(func() {
			a.openDiagnostics(false)
			a.notifyUI()
		})
		ui.Button(a.tr("Fehler melden …", "Report a problem …")).Key("set-diag-report").OnClick(func() {
			a.openDiagnostics(true)
			a.notifyUI()
		})
	})
	note(a.tr("Du siehst den Text vorher. Er enthält keine Passwörter, Tokens, Mail-Inhalte oder Adressen und wird nie automatisch gesendet.",
		"You see the text first. It contains no passwords, tokens, mail content or addresses and is never sent automatically."), style.Palette.TextMuted)
}

// renderDiagnosticsDialog previews the exact diagnostics text before it is copied.
func (a *App) renderDiagnosticsDialog() {
	d := &a.diag
	maxH := float32(420)
	if a.winH > 0 {
		maxH = min(420, max(180, a.winH-260))
	}
	a.modal(&d.open, func() {
		ui.Column().Key("diag-dlg").Style(style.Width(a.modalW(680)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.Gap(10)).Children(func() {
			title := a.tr("Diagnose", "Diagnostics")
			if d.report {
				title = a.tr("Fehler melden", "Report a problem")
			}
			a.modalHeader("diag-x", iconHelp, title, "", nil, func() { d.open = false })
			intro := a.tr("Das ist der genaue Text, der kopiert wird. Prüfe ihn vor dem Teilen.", "This is the exact text that gets copied. Check it before sharing.")
			if d.report {
				intro = a.tr("„Kopieren & GitHub öffnen“ kopiert diesen Text und öffnet das Fehlerformular. Füge ihn dort unter „Diagnostics“ ein – er wird nicht automatisch übertragen.",
					"“Copy & open GitHub” copies this text and opens the bug form. Paste it into the “Diagnostics” field – it is not sent automatically.")
			}
			ui.Text(intro).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
			ui.ScrollView().Key("diag-scroll").Style(style.Width(style.Fill), style.MaxHeight(maxH), style.Radius(8),
				style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(10)).Children(func() {
					if d.loading {
						ui.Text(a.tr("Wird erstellt …", "Building …")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						return
					}
					ui.Text(d.text).Key("diag-text").Style(style.FontSize(11.5), style.TextColor(style.Palette.Text)).Selectable()
				})
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Spacer()
				ui.Button(a.tr("Schließen", "Close")).Key("diag-close").OnClick(func() {
					d.open = false
					a.notifyUI()
				})
				// The button matching how the dialog was opened is the primary one.
				btn := func(primary bool, label string) ui.Element {
					if primary {
						return ui.PrimaryButton(label)
					}
					return ui.Button(label)
				}
				copyBtn := btn(!d.report, a.tr("Kopieren", "Copy")).Key("diag-copy")
				report := btn(d.report, a.tr("Kopieren & GitHub öffnen", "Copy & open GitHub")).Key("diag-report")
				if d.loading {
					copyBtn.Disabled(true)
					report.Disabled(true)
				}
				copyBtn.OnClick(func() {
					if a.copyDiagnostics() {
						a.toast(a.tr("Diagnose in die Zwischenablage kopiert", "Diagnostics copied to the clipboard"), "success")
					}
					a.notifyUI()
				})
				report.OnClick(func() {
					a.reportProblem()
					a.notifyUI()
				})
			})
		})
	})
}
