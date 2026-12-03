package nativeui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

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
}

// importLANPairingURI fetches the accounts and settings a desktop offers under the pairing link
// in the settings field (UI thread; the transfer runs in the background).
func (a *App) importLANPairingURI(ctx context.Context) {
	uri := strings.TrimSpace(a.settings.lanImportURI)
	if uri == "" || a.settings.lanBusy {
		return
	}
	curCfg, err := a.opts.ConfigLoader()
	if err != nil {
		curCfg = a.cfg
	}
	a.settings.lanBusy = true
	a.settings.lanMsg, a.settings.lanErr = a.tr("Übertrage…", "Transferring…"), false
	go func() {
		c, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		merged, added, err := lansync.ImportFromPairingURI(c, uri, curCfg, secretstore.Default())
		if err == nil && a.opts.ConfigSaver != nil {
			err = a.opts.ConfigSaver(merged)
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
	}()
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

func (a *App) renderSettingsLANQRSection(c *ui.Context) {
	t := c.Theme()
	s := &a.settings

	a.settingsSection(c, a.tr("Geräte-Übertragung im WLAN (QR-Code)", "Device Transfer over LAN (QR Code)"))
	ui.Text(c, a.tr(
		"Überträgt Konten, Passwörter und Einstellungen Ende-zu-Ende AES-256-GCM-verschlüsselt an ein anderes Gerät oder Handy (Android) im selben Netzwerk. Einmalig gültig, max. 3 Minuten.",
		"Transfers accounts, credentials and settings end-to-end AES-256-GCM encrypted to another device or Android phone on the same Wi-Fi. One-shot, expires in 3 minutes.",
	)).FontSize(11.5).TextColor(t.TextMuted)

	ui.Column(c.Key("set-lan-qr")).FillWidth().Padding(10).Radius(8).Background(t.Background).Border(1, t.Border).Gap(8).Children(func() {
		if s.lanSession == nil || s.lanSession.Completed() {
			ui.Checkbox(c.Key("lan-qr-ai"), &s.lanIncludeAI, a.tr("KI-Einstellungen & API-Schlüssel mit übertragen", "Include AI settings & API keys"))
		}
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			if s.lanSession == nil || s.lanSession.Completed() {
				if ui.PrimaryButton(c.Key("lan-qr-start"), a.tr("QR-Code zum Übertragen erzeugen", "Generate Transfer QR Code")).Clicked() {
					a.startLANQRSession()
				}
			} else {
				rem := int(time.Until(s.lanSession.ExpiresAt).Seconds())
				if rem < 0 {
					rem = 0
				}
				ui.Text(c, fmt.Sprintf("%s (%ds)", a.tr("Transfer aktiv", "Transfer active"), rem)).FontSize(12).Bold().TextColor(t.Success).Grow(1)
				if ui.Button(c.Key("lan-qr-stop"), a.tr("Beenden", "Stop")).Clicked() {
					a.stopLANQRSession()
				}
			}
		})

		if s.lanSession != nil && !s.lanSession.Completed() {
			ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
				if s.lanQRImg != nil {
					ui.Image(c, s.lanQRImg).Size(160, 160).Radius(8)
				}
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					ui.Text(c, a.tr("Pairing-Code (alternativ kopierbar):", "Pairing code (copyable fallback):")).FontSize(11).TextColor(t.TextMuted)
					ui.Text(c, s.lanSession.URI).FontSize(10.5).TextColor(t.Text).Selectable()
				})
			})
		}

		ui.Divider(c)
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c.Key("lan-imp-uri"), &s.lanImportURI).Placeholder("mailcove-pair://v1?…").Grow(1)
			if ui.Button(c.Key("lan-imp-btn"), a.tr("Empfangen", "Import")).Disabled(s.lanBusy).Clicked() && strings.TrimSpace(s.lanImportURI) != "" {
				a.importLANPairingURI(context.Background())
			}
		})
		if isMobileOS() {
			if s.lanLiveScanOpen && a.liveQRHost != nil {
				if wv := a.liveQRHost.Widget(); wv != nil {
					ui.Column(c.Key("lan-live-cam")).FillWidth().Gap(6).Children(func() {
						ui.WebView(c.Key("lan-cam-wv"), wv).FillWidth().Height(260).Radius(8)
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							if ui.Button(c.Key("lan-cam-stop"), a.tr("Kamera schließen", "Close camera")).Grow(1).Clicked() {
								a.StopLiveQRScan()
							}
							if ui.Button(c.Key("lan-cam-photo"), a.tr("Foto/Screenshot…", "Photo/Screenshot…")).Grow(1).Clicked() {
								a.StopLiveQRScan()
								a.ScanPairingQR(context.Background())
							}
						})
					})
				}
			} else {
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					if a.liveQRHost != nil {
						if iconLabelBtn(c.Key("lan-scan-live"), iconCamera, a.tr("QR-Code live scannen", "Scan QR code live"), true, "").Disabled(s.lanBusy).Grow(1).Clicked() {
							a.StartLiveQRScan(context.Background())
						}
						if ui.Button(c.Key("lan-scan-photo"), a.tr("Foto…", "Photo…")).Disabled(s.lanBusy).Clicked() {
							a.ScanPairingQR(context.Background())
						}
					} else if iconLabelBtn(c.Key("lan-scan"), iconCamera, a.tr("QR-Code mit Kamera scannen", "Scan QR code with camera"), true, "").Disabled(s.lanBusy).FillWidth().Clicked() {
						a.ScanPairingQR(context.Background())
					}
				})
			}
		}

		if s.lanMsg != "" {
			clr := t.Success
			if s.lanErr {
				clr = t.Danger
			}
			ui.Text(c, s.lanMsg).FontSize(11.5).TextColor(clr)
		}
	})
}

// Keep config referenced for build clarity.
var _ config.Config
