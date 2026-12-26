package nativeui

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/lansync"
	"github.com/diver80/mailcove/internal/qrphoto"
	"github.com/diver80/mailcove/internal/qrscan"
	"github.com/diver80/mailcove/internal/secretstore"
)

// LiveQRScannerHost bridges mygo/plugins/camera live QR code scanning on mobile devices
// (Android CameraX + ZXing, iOS AVFoundation) into the native UI.
type LiveQRScannerHost interface {
	Start(onCode func(text string)) error
	Widget() ui.NativeWebView
	Stop()
}

func (a *App) stopLANQRSession() {
	a.StopLiveQRScan()
	if !a.settings.backup.busy {
		a.settings.backup = backupUI{} // no passphrase stays behind in closed settings
	}
	if a.settings.lanSession != nil {
		a.settings.lanSession.Close()
		a.settings.lanSession = nil
		a.settings.lanQRImg = nil
	}
}

// StartLiveQRScan opens the live in-app camera QR scanner (mygo/plugins/camera on Android/iOS).
// If unavailable or permission is denied, it falls back seamlessly to ScanPairingQR (photo/screenshot).
func (a *App) StartLiveQRScan(ctx context.Context) {
	if a.settings.lanBusy {
		return
	}
	if a.liveQRHost == nil {
		a.ScanPairingQR(ctx)
		return
	}
	a.StopLiveQRScan()
	var handled bool
	err := a.liveQRHost.Start(func(code string) {
		a.emitUpdate(func() {
			if handled || !a.settings.lanLiveScanOpen {
				return
			}
			uri := strings.TrimSpace(code)
			if !strings.HasPrefix(uri, "mailcove-pair://") {
				a.settings.lanMsg = a.tr("Erkannter QR-Code ist kein MailCove-Übertragungscode.", "Scanned QR code is not a MailCove transfer code.")
				a.settings.lanErr = true
				return
			}
			handled = true
			a.StopLiveQRScan()
			a.settings.lanImportURI = uri
			a.importLANPairingURI(ctx)
		})
	})
	if err != nil {
		// Camera permission denied or unsupported: fall back cleanly to photo/screenshot picker.
		a.toast(a.tr("Live-Kamera nicht verfügbar — wechsle auf Foto/Screenshot-Scan.", "Live camera unavailable — falling back to photo/screenshot scan."), "info")
		a.ScanPairingQR(ctx)
		return
	}
	a.settings.lanLiveScanOpen = true
	a.settings.lanMsg = a.tr("Halte die Kamera auf den MailCove-QR-Code am Desktop…", "Point your camera at the MailCove QR code on your desktop…")
	a.settings.lanErr = false
}

// StopLiveQRScan stops the live camera preview and releases the camera hardware immediately.
func (a *App) StopLiveQRScan() {
	a.settings.lanLiveScanOpen = false
	if a.liveQRHost != nil {
		a.liveQRHost.Stop()
	}
}

func (a *App) startLANQRSession() {
	a.stopLANQRSession()
	cfg, err := a.opts.ConfigLoader()
	if err != nil {
		cfg = a.cfg
	}
	bundle := lansync.BuildBundleWithOptions(cfg, secretstore.Default(), lansync.BundleOptions{
		IncludeAI: a.settings.lanIncludeAI,
	})
	sess, err := lansync.StartSession(context.Background(), bundle, "", 3*time.Minute)
	if err != nil {
		a.settings.lanMsg = err.Error()
		a.settings.lanErr = true
		return
	}
	a.settings.lanSession = sess
	a.settings.lanQRImg, _ = ui.DecodeImage(sess.QRPNG)
	a.settings.lanMsg = a.tr("Einmaliger LAN-Transfer aktiv (3 Min., AES-256-GCM verschlüsselt). Scanne den QR-Code auf dem Zielgerät im selben WLAN.",
		"One-shot LAN transfer active (3 min, AES-256-GCM encrypted). Scan QR code on target device in the same Wi-Fi.")
	a.settings.lanErr = false
	a.lanQRTick(sess)
	a.watchLANQRSession(sess)
}

// watchLANQRSession ticks once a second while sess is the active transfer: the countdown
// follows its signal, and the section is rebuilt once when the other device fetched the
// bundle or the session expired (neither bumps the revision by itself).
func (a *App) watchLANQRSession(sess *lansync.Session) {
	a.goSafe("lanQRTick", func() {
		var done atomic.Bool
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if done.Load() || clockNow().After(sess.ExpiresAt.Add(10*time.Second)) {
				return
			}
			a.postUI(func() {
				if !a.lanQRTick(sess) {
					done.Store(true)
				}
			})
		}
	})
}

// lanQRTick updates the countdown of sess (UI thread) and reports whether it should keep
// ticking. A completed session swaps the section back to the start button; an expired one
// (its server is closed by then) is stopped.
func (a *App) lanQRTick(sess *lansync.Session) bool {
	if sess == nil || a.settings.lanSession != sess {
		return false
	}
	if sess.Completed() {
		a.notifyUI()
		return false
	}
	rem := int(sess.ExpiresAt.Sub(clockNow()).Seconds())
	if rem <= 0 {
		a.stopLANQRSession()
		a.notifyUI()
		return false
	}
	a.settings.lanRemain = rem
	a.intSig(&a.settings.lanRemain).Set(rem)
	return true
}

// importLANPairingURI fetches the accounts and settings a desktop offers under the pairing link
// in the settings field (UI thread; the transfer runs in the background).
func (a *App) importLANPairingURI(ctx context.Context) {
	uri := strings.TrimSpace(a.settings.lanImportURI)
	if uri == "" || a.settings.lanBusy {
		return
	}
	if a.configLoadErr != "" {
		a.settings.lanMsg, a.settings.lanErr = a.configLoadErr, true
		a.toast(a.tr("Übertragung abgebrochen: Konfigurationsdatei beschädigt", "Transfer aborted: configuration file corrupted"), "error")
		return
	}
	curCfg, err := a.opts.ConfigLoader()
	if err != nil {
		a.setConfigLoadError(err)
		a.settings.lanMsg, a.settings.lanErr = err.Error(), true
		a.toast(a.tr("Übertragung fehlgeschlagen: ", "Transfer failed: ")+err.Error(), "error")
		return
	}
	useDefault := a.usesDefaultConfigStore()
	saveFn := a.opts.ConfigSaver
	a.settings.lanBusy = true
	a.settings.lanMsg, a.settings.lanErr = a.tr("Übertrage…", "Transferring…"), false
	a.goSafe("lanImport", func() {
		c, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		merged, added, err := lansync.ImportFromPairingURI(c, uri, curCfg, secretstore.Default())
		if err == nil && saveFn != nil {
			if useDefault {
				merged, err = config.Update(func(dst *config.Config) error {
					*dst = merged
					return nil
				})
			} else {
				a.cfgMu.Lock()
				err = saveFn(merged)
				a.cfgMu.Unlock()
			}
		}
		a.emitUpdate(func() {
			a.settings.lanBusy = false
			if err != nil {
				a.settings.lanMsg, a.settings.lanErr = err.Error(), true
				a.toast(a.tr("Übertragung fehlgeschlagen: ", "Transfer failed: ")+err.Error(), "error")
				return
			}
			a.applyConfig(merged)
			if r, ok := a.opts.Direct.(interface{ ReloadAccounts() }); ok {
				r.ReloadAccounts() // sync the new accounts now
			}
			a.settings.lanImportURI = ""
			a.settings.lanMsg = a.trf("Import erfolgreich: %d Konto/Konten & Einstellungen übernommen.", "Import succeeded: %d account(s) & settings transferred.", added)
			a.settings.lanErr = false
			a.toast(a.settings.lanMsg, "success")
			if a.opts.Direct != nil {
				a.reloadDirectState(context.Background())
			}
			a.RefreshAll(context.Background())
		})
	})
}

// ScanPairingQR takes a photo of the desktop's transfer QR code with the system's camera screen
// (no camera permission needed), reads the pairing link from it and imports what it offers
// (UI thread). Phones only.
func (a *App) ScanPairingQR(ctx context.Context) {
	if a.settings.lanBusy {
		return
	}
	a.settings.lanBusy = true
	go func() {
		path, err := qrphoto.Capture(ctx)
		if err != nil {
			// No camera app answered: a photo or screenshot of the code from the library.
			a.emitUpdate(func() {
				a.toast(a.tr("Kamera nicht verfügbar – wähle ein Foto oder einen Screenshot des Codes.", "Camera not available – choose a photo or screenshot of the code."), "warning")
			})
			path, err = qrphoto.PickPhoto(ctx)
		}
		uri := ""
		if err == nil && path != "" {
			uri, err = qrscan.DecodeFile(path)
			_ = os.Remove(path)
			if err == nil && !strings.HasPrefix(uri, "mailcove-pair://") {
				err = errors.New(a.tr("Das ist kein MailCove-Übertragungscode.", "This is not a MailCove transfer code."))
			}
		}
		a.emitUpdate(func() {
			a.settings.lanBusy = false
			switch {
			case errors.Is(err, qrscan.ErrNoCode):
				a.toast(a.tr("Kein QR-Code erkannt – Code bildfüllend und scharf fotografieren.", "No QR code found – photograph it sharp and large."), "warning")
			case err != nil:
				a.toast(err.Error(), "error")
			case uri != "":
				a.settings.lanImportURI = uri
				a.importLANPairingURI(ctx)
			}
		})
	}()
}

// isPairingLink reports whether raw is a MailCove transfer link (mailcove-pair://…).
func isPairingLink(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && strings.EqualFold(u.Scheme, "mailcove-pair")
}

// pairingLinkHost returns the address of the computer a transfer link fetches from, "" when
// the link names none.
func pairingLinkHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	fu, err := url.Parse(u.Query().Get("url"))
	if err != nil {
		return ""
	}
	return fu.Hostname()
}

// OfferPairingLink asks whether to import what the transfer link opened from outside the app
// offers (UI thread). A link can come from anywhere, so nothing is fetched before the user
// confirms.
func (a *App) OfferPairingLink(raw string) {
	if !isPairingLink(raw) {
		return
	}
	a.pairLinkURI = strings.TrimSpace(raw)
	a.pairLinkOpen = true
	a.notifyUI()
}

// ConfirmPairingLink imports from the link OfferPairingLink showed (UI thread).
func (a *App) ConfirmPairingLink(ctx context.Context) {
	uri := a.pairLinkURI
	a.pairLinkOpen, a.pairLinkURI = false, ""
	if uri == "" || a.settings.lanBusy {
		a.notifyUI()
		return
	}
	a.settings.lanImportURI = uri
	a.importLANPairingURI(ctx)
	a.notifyUI()
}

// renderPairLinkModal asks before a tapped transfer link imports accounts.
func (a *App) renderPairLinkModal() {
	a.modal(&a.pairLinkOpen, func() {
		host := pairingLinkHost(a.pairLinkURI)
		ui.Column().Style(style.Width(a.modalW(420)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Icon(iconMail).Style(style.Width(16), style.Height(16), style.TextColor(style.Palette.Accent))
				ui.Text(a.tr("Konten vom Computer übernehmen?", "Transfer accounts from computer?")).Style(style.FontSize(15), style.FontWeight(style.Bold), style.Grow(1))
			})
			ui.Text(a.tr(
				"Dieser Link fügt neue Konten, Zugangsdaten und Einstellungen verschlüsselt von einem Computer im selben WLAN hinzu. Bestehende Konten, Passwörter, S/MIME-/PGP-Schlüssel und lokale KI-Konfigurationen werden nicht überschrieben. Bestätige nur, wenn du die Übertragung gerade selbst gestartet hast.",
				"This link adds new accounts, credentials, and settings, encrypted, from a computer on the same Wi-Fi. Existing accounts, passwords, S/MIME/PGP keys, and local AI configurations are never overwritten. Only confirm if you just started the transfer yourself.",
			)).Style(style.FontSize(12.5))
			if host != "" {
				ui.Text(a.tr("Computer: ", "Computer: ")+host).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Spacer()
				ui.Button(a.tr("Abbrechen", "Cancel")).Key("pair-link-cancel").OnClick(func() {
					a.pairLinkOpen, a.pairLinkURI = false, ""
					a.notifyUI()
				})
				ui.PrimaryButton(a.tr("Übernehmen", "Transfer")).Key("pair-link-ok").OnClick(func() {
					a.ConfirmPairingLink(context.Background())
				})
			})
		})
	}, func() { a.pairLinkURI = "" })
}

func (a *App) renderSettingsLANQRSection() {
	s := &a.settings

	a.settingsSection(a.tr("Geräte-Übertragung im WLAN (QR-Code)", "Device Transfer over LAN (QR Code)"))
	ui.Text(a.tr(
		"Überträgt Konten, Passwörter und Einstellungen Ende-zu-Ende AES-256-GCM-verschlüsselt an ein anderes Gerät oder Handy (Android) im selben Netzwerk. Einmalig gültig, max. 3 Minuten.",
		"Transfers accounts, credentials and settings end-to-end AES-256-GCM encrypted to another device or Android phone on the same Wi-Fi. One-shot, expires in 3 minutes.",
	)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))

	ui.Column().Key("set-lan-qr").Style(style.Width(style.Fill), style.Padding(10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		if s.lanSession == nil || s.lanSession.Completed() {
			a.checkbox(&s.lanIncludeAI, a.tr("KI-Einstellungen & API-Schlüssel mit übertragen", "Include AI settings & API keys")).Key("lan-qr-ai")
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			if s.lanSession == nil || s.lanSession.Completed() {
				ui.PrimaryButton(a.tr("QR-Code zum Übertragen erzeugen", "Generate Transfer QR Code")).Key("lan-qr-start").OnClick(func() {
					defer a.notifyUI()
					a.startLANQRSession()
				})
			} else {
				ui.Textf("%s (%ds)", a.tr("Transfer aktiv", "Transfer active"), a.intSig(&s.lanRemain)).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.Success), style.Grow(1))
				ui.Button(a.tr("Beenden", "Stop")).Key("lan-qr-stop").OnClick(func() {
					defer a.notifyUI()
					a.stopLANQRSession()
				})
			}
		})

		if s.lanSession != nil && !s.lanSession.Completed() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
				if s.lanQRImg != nil {
					qrImg := s.lanQRImg
					ui.Image(func() ui.ImageSource { return qrImg }).Style(style.Width(160), style.Height(160), style.Radius(8))
				}
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Text(a.tr("Pairing-Code (alternativ kopierbar):", "Pairing code (copyable fallback):")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
					ui.Text(s.lanSession.URI).Style(style.FontSize(10.5), style.TextColor(style.Palette.Text)).Selectable()
				})
			})
		}

		ui.Divider()
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			uriIn := a.textInput(&s.lanImportURI).Placeholder("mailcove-pair://v1?…")
			uriIn.Key("lan-imp-uri").Style(style.Grow(1))
			ui.Button(a.tr("Empfangen", "Import")).Key("lan-imp-btn").Disabled(s.lanBusy).OnClick(func() {
				defer a.notifyUI()
				if !s.lanBusy && strings.TrimSpace(s.lanImportURI) != "" {
					a.importLANPairingURI(context.Background())
				}
			})
		})
		if isMobileOS() {
			if s.lanLiveScanOpen && a.liveQRHost != nil {
				if wv := a.liveQRHost.Widget(); wv != nil {
					ui.Column().Key("lan-live-cam").Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						ui.WebView(wv).Key("lan-cam-wv").Style(style.Width(style.Fill), style.Height(260), style.Radius(8))
						ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
							ui.Button(a.tr("Kamera schließen", "Close camera")).Key("lan-cam-stop").Style(style.Grow(1)).OnClick(func() {
								a.StopLiveQRScan()
								a.notifyUI()
							})
							ui.Button(a.tr("Foto/Screenshot…", "Photo/Screenshot…")).Key("lan-cam-photo").Style(style.Grow(1)).OnClick(func() {
								a.StopLiveQRScan()
								a.ScanPairingQR(context.Background())
								a.notifyUI()
							})
						})
					})
				}
			} else {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					if a.liveQRHost != nil {
						iconLabelBtn("lan-scan-live", iconCamera, a.tr("QR-Code live scannen", "Scan QR code live"), true, "").Disabled(s.lanBusy).Style(style.Grow(1)).OnClick(func() {
							a.StartLiveQRScan(context.Background())
							a.notifyUI()
						})
						ui.Button(a.tr("Foto…", "Photo…")).Key("lan-scan-photo").Disabled(s.lanBusy).OnClick(func() {
							a.ScanPairingQR(context.Background())
							a.notifyUI()
						})
					} else {
						iconLabelBtn("lan-scan-cam", iconCamera, a.tr("QR-Code mit Kamera scannen", "Scan QR code with camera"), true, "").Disabled(s.lanBusy).Style(style.Width(style.Fill)).OnClick(func() {
							a.ScanPairingQR(context.Background())
							a.notifyUI()
						})
					}
				})
			}
		}

		if s.lanMsg != "" {
			clr := style.Palette.Success
			if s.lanErr {
				clr = style.Palette.Danger
			}
			ui.Text(s.lanMsg).Style(style.FontSize(11.5), style.TextColor(clr))
		}
	})
}

// Keep config referenced for build clarity.
var _ config.Config
