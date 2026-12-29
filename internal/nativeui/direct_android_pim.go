package nativeui

import (
	"context"
	"errors"
	"time"

	"github.com/diver80/mailcove/internal/androidpim"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// androidPermissionWait leaves time to answer Android's permission dialog.
const androidPermissionWait = 5 * time.Minute

func androidPIMStatus(ctx context.Context, dc DirectController) mailengine.AndroidPIMStatus {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return dc.AndroidPIMStatus(c)
}

func (a *App) androidPIMErrText(err error) string {
	if errors.Is(err, androidpim.ErrPermissionDenied) {
		return a.tr(
			"Android hat den Zugriff verweigert. Erlaube ihn in den Android-Einstellungen unter Apps → MailCove → Berechtigungen. MailCove macht danach von selbst weiter.",
			"Android denied access. Allow it in the Android settings under Apps → MailCove → Permissions. MailCove then continues by itself.")
	}
	return a.errText(err)
}

// androidContactsOn reports whether the device's contacts are shown, also before its status was read.
func (a *App) androidContactsOn() bool {
	if a.direct.androidPIM.Supported {
		return a.direct.androidPIM.ContactsEnabled
	}
	return androidpim.Default().Supported() && a.cfg.Direct.AndroidContactsEnabled
}

// readAndroidPIMStatus reads whether Android still allows the access. Nothing else does before the
// settings are opened, and the contacts view would not notice a permission that was taken back.
func (a *App) readAndroidPIMStatus(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil || a.direct.androidPIMBusy {
		return
	}
	go func() {
		st := androidPIMStatus(ctx, dc)
		a.emitUpdate(func() {
			if !a.direct.androidPIMBusy {
				a.direct.androidPIM = st
			}
		})
	}()
}

// androidContactsNeedSetup reports whether the device has contacts that MailCove does not show: switched
// off, or Android took the permission back.
func (a *App) androidContactsNeedSetup() bool {
	st := a.direct.androidPIM
	if !st.Supported && !androidpim.Default().Supported() {
		return false
	}
	return !a.androidContactsOn() || (st.Supported && !st.ContactsPermission)
}

// openAndroidContactsSetup shows the switch for the device's contacts, with the note on where they can go.
func (a *App) openAndroidContactsSetup() {
	a.OpenDirectModal(1)
}

// openAndroidAppSettings shows MailCove's page in Android's settings. What was denied is finished by
// androidAccessReturned.
func (a *App) openAndroidAppSettings(ctx context.Context) {
	dc, ok := a.opts.Direct.(interface {
		OpenAndroidAppSettings(context.Context) error
	})
	if !ok {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := dc.OpenAndroidAppSettings(c)
		cancel()
		if err == nil {
			return
		}
		a.emitUpdate(func() {
			a.direct.androidPIMErr = true
			a.direct.androidPIMMsg = a.androidPIMErrText(err)
		})
	}()
}

// androidAccessReturned runs when the app comes back to the front: a permission given in Android's
// settings meanwhile finishes what was denied or taken back before. UI thread only.
func (a *App) androidAccessReturned(ctx context.Context) {
	d := &a.direct
	dc := a.opts.Direct
	last := d.androidPIM
	wantCal := d.androidCalDenied || (last.CalendarsEnabled && !last.CalendarPermission)
	wantCt := d.androidCtDenied || (last.ContactsEnabled && !last.ContactsPermission)
	if dc == nil || d.androidPIMBusy || (!wantCal && !wantCt) {
		return
	}
	d.androidPIMBusy = true
	go func() {
		st := androidPIMStatus(ctx, dc)
		wantCal, wantCt := wantCal && st.CalendarPermission, wantCt && st.ContactsPermission
		var err error
		if wantCal || wantCt {
			c, cancel := context.WithTimeout(ctx, 2*time.Minute)
			if wantCal {
				_, err = dc.SetAndroidCalendarsEnabled(c, true)
			}
			if wantCt {
				if _, cerr := dc.SetAndroidContactsEnabled(c, true); err == nil {
					err = cerr
				}
			}
			cancel()
			st = androidPIMStatus(ctx, dc)
		}
		a.emitUpdate(func() {
			d.androidPIMBusy = false
			d.androidPIM = st
			if !wantCal && !wantCt {
				return
			}
			d.androidCalDenied = d.androidCalDenied && !st.CalendarPermission
			d.androidCtDenied = d.androidCtDenied && !st.ContactsPermission
			d.androidPIMErr = err != nil
			if err != nil {
				d.androidPIMMsg = a.androidPIMErrText(err) // the other one may have worked: still shown below
			} else {
				d.androidPIMMsg = a.tr("Synchronisiert.", "Synced.")
			}
			if wantCal {
				a.RefreshAll(context.Background())
			}
			if wantCt {
				a.LoadContacts(context.Background())
			}
		})
	}()
}

func (a *App) toggleAndroidCalendars(ctx context.Context, enabled bool) {
	dc := a.opts.Direct
	if dc == nil || a.direct.androidPIMBusy {
		return
	}
	a.direct.androidPIMBusy = true
	a.direct.androidPIMMsg = a.tr("Synchronisiere Android-Kalender…", "Syncing Android calendars…")
	a.direct.androidPIMErr = false
	a.notifyUI()
	go func() {
		c, cancel := context.WithTimeout(ctx, androidPermissionWait)
		n, err := dc.SetAndroidCalendarsEnabled(c, enabled)
		cancel()
		st := androidPIMStatus(ctx, dc)
		a.emitUpdate(func() {
			a.direct.androidPIMBusy = false
			a.direct.androidPIM = st
			a.direct.androidCalDenied = errors.Is(err, androidpim.ErrPermissionDenied)
			if err != nil {
				a.direct.androidPIMErr = true
				a.direct.androidPIMMsg = a.androidPIMErrText(err)
				return
			}
			a.direct.androidPIMErr = false
			if enabled {
				a.direct.androidPIMMsg = a.trf("%d Termine aus Android-Kalendern geladen (nur Lesen).", "Loaded %d events from Android calendars (read-only).", n)
			} else {
				a.direct.androidPIMMsg = a.tr("Android-Kalender getrennt.", "Android calendars disconnected.")
			}
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) toggleAndroidContacts(ctx context.Context, enabled bool) {
	dc := a.opts.Direct
	if dc == nil || a.direct.androidPIMBusy {
		return
	}
	a.direct.androidPIMBusy = true
	a.direct.androidPIMMsg = a.tr("Synchronisiere Android-Kontakte…", "Syncing Android contacts…")
	a.direct.androidPIMErr = false
	a.notifyUI()
	go func() {
		c, cancel := context.WithTimeout(ctx, androidPermissionWait)
		n, err := dc.SetAndroidContactsEnabled(c, enabled)
		cancel()
		st := androidPIMStatus(ctx, dc)
		a.emitUpdate(func() {
			a.direct.androidPIMBusy = false
			a.direct.androidPIM = st
			a.direct.androidCtDenied = errors.Is(err, androidpim.ErrPermissionDenied)
			if err != nil {
				a.direct.androidPIMErr = true
				a.direct.androidPIMMsg = a.androidPIMErrText(err)
				return
			}
			a.direct.androidPIMErr = false
			if enabled {
				a.direct.androidPIMMsg = a.trf("%d Android-Kontakte geladen (nur Lesen).", "Loaded %d Android contacts (read-only).", n)
			} else {
				a.direct.androidPIMMsg = a.tr("Android-Kontakte getrennt.", "Android contacts disconnected.")
			}
			a.LoadContacts(context.Background())
		})
	}()
}

func (a *App) syncAndroidPIMNow(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil || a.direct.androidPIMBusy {
		return
	}
	a.direct.androidPIMBusy = true
	a.direct.androidPIMMsg = a.tr("Synchronisiere Android-Kalender & -Kontakte…", "Syncing Android calendars & contacts…")
	a.direct.androidPIMErr = false
	a.notifyUI()
	go func() {
		c, cancel := context.WithTimeout(ctx, 2*time.Minute)
		_, err := dc.SyncAndroidCalendars(c)
		if _, cerr := dc.SyncAndroidContacts(c); err == nil {
			err = cerr
		}
		cancel()
		st := androidPIMStatus(ctx, dc)
		a.emitUpdate(func() {
			a.direct.androidPIMBusy = false
			a.direct.androidPIM = st
			denied := errors.Is(err, androidpim.ErrPermissionDenied)
			// One that waits for its permission keeps waiting, also when the other one synced.
			d := &a.direct
			d.androidCalDenied = !st.CalendarPermission && (d.androidCalDenied || (denied && st.CalendarsEnabled))
			d.androidCtDenied = !st.ContactsPermission && (d.androidCtDenied || (denied && st.ContactsEnabled))
			if err != nil {
				a.direct.androidPIMErr = true
				a.direct.androidPIMMsg = a.androidPIMErrText(err)
				return
			}
			a.direct.androidPIMErr = false
			a.direct.androidPIMMsg = a.tr("Synchronisiert.", "Synced.")
			a.RefreshAll(context.Background())
			a.LoadContacts(context.Background())
		})
	}()
}

func (a *App) syncAndroidContactsNow(ctx context.Context) {
	dc := a.opts.Direct
	ct := &a.contacts
	if dc == nil || ct.syncBusy {
		return
	}
	ct.syncBusy = true
	ct.statusMsg = a.tr("Synchronisiere Android-Kontakte…", "Syncing Android contacts…")
	ct.statusErr = false
	a.notifyUI()
	go func() {
		c, cancel := context.WithTimeout(ctx, time.Minute)
		n, err := dc.SyncAndroidContacts(c)
		cancel()
		st := androidPIMStatus(ctx, dc)
		a.emitUpdate(func() {
			ct.syncBusy = false
			a.direct.androidPIM = st
			a.direct.androidCtDenied = errors.Is(err, androidpim.ErrPermissionDenied)
			if err != nil {
				ct.statusErr = true
				ct.statusMsg = a.androidPIMErrText(err)
				a.toast(ct.statusMsg, "error")
				return
			}
			ct.statusErr = false
			ct.statusMsg = a.trf("%d Android-Kontakte synchronisiert.", "Synced %d Android contacts.", n)
			a.toast(ct.statusMsg, "success")
			a.LoadContacts(context.Background())
		})
	}()
}

func (a *App) renderAndroidPIMCard() {
	d := &a.direct
	st := d.androidPIM
	if !st.Supported {
		return
	}
	ui.Column().Key("dir-android-pim").Style(
		style.Width(style.Fill), style.Padding(12), style.Radius(8),
		style.Background(style.Palette.Background), style.BorderWidth(1),
		style.BorderColor(style.Palette.Border), style.Gap(8),
	).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(a.tr("Android-Kalender & -Kontakte (nur Lesen)", "Android Calendars & Contacts (Read-Only)")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
			if st.CalendarsEnabled || st.ContactsEnabled {
				pillBadge(a.tr("Aktiv", "Active"), withAlpha(style.Palette.Success, 0.18), style.Palette.Success)
			} else {
				pillBadge(a.tr("Aus", "Off"), style.Palette.Surface, style.Palette.TextMuted)
			}
		})
		ui.Text(a.tr(
			"Liest Kalender und Kontakte direkt vom Android-Gerät (inkl. Google, Exchange, DAVx⁵) ohne erneute Anmeldung. Änderungen sind schreibgeschützt.",
			"Reads calendars and contacts directly from your Android device (including Google, Exchange, DAVx⁵) without signing in again. Read-only.",
		)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
		ui.Text(a.tr(
			"Wie deine anderen Termine und Kontakte können sie an die eingestellte KI gehen, wenn du den Assistenten nutzt. Ist ein Konto auch direkt in MailCove verbunden, erscheinen seine Termine doppelt: Blende dann einen der beiden Kalender aus.",
			"Like your other events and contacts they can reach the configured AI when you use the assistant. If an account is also connected to MailCove directly, its events show twice: hide one of the two calendars then.",
		)).Key("dir-apim-ai-note").Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))

		// Android Calendars row
		ui.Row().Key("dir-apim-cal-row").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			calLabel := a.tr("Geräte-Kalender", "Device Calendars")
			if st.CalendarsEnabled {
				calLabel = a.trf("Geräte-Kalender (%d)", "Device Calendars (%d)", st.CalendarCount)
			}
			ui.Text(calLabel).Style(style.FontSize(12), style.Grow(1))
			btnText := a.tr("Einbinden", "Enable")
			if st.CalendarsEnabled {
				btnText = a.tr("Trennen", "Disable")
			}
			b := ui.Button(btnText).Key("dir-apim-cal-btn").Style(tapStyle()...)
			if d.androidPIMBusy {
				b.Disabled(true)
			}
			b.OnClick(func() {
				a.toggleAndroidCalendars(context.Background(), !st.CalendarsEnabled)
			})
		})

		// Android Contacts row
		ui.Row().Key("dir-apim-ct-row").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ctLabel := a.tr("Geräte-Kontakte", "Device Contacts")
			if st.ContactsEnabled {
				ctLabel = a.trf("Geräte-Kontakte (%d)", "Device Contacts (%d)", st.ContactCount)
			}
			ui.Text(ctLabel).Style(style.FontSize(12), style.Grow(1))
			btnText := a.tr("Einbinden", "Enable")
			if st.ContactsEnabled {
				btnText = a.tr("Trennen", "Disable")
			}
			b := ui.Button(btnText).Key("dir-apim-ct-btn").Style(tapStyle()...)
			if d.androidPIMBusy {
				b.Disabled(true)
			}
			b.OnClick(func() {
				a.toggleAndroidContacts(context.Background(), !st.ContactsEnabled)
			})
		})

		// Android takes permissions back, also by itself from apps that are rarely used.
		if noCal, noCt := st.CalendarsEnabled && !st.CalendarPermission, st.ContactsEnabled && !st.ContactsPermission; (noCal || noCt) && !d.androidPIMBusy && !d.androidCalDenied && !d.androidCtDenied {
			ui.Row().Key("dir-apim-denied").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Text(a.tr("Android erlaubt den Zugriff nicht mehr. Du siehst den letzten Stand.", "Android no longer allows access. You see the last known state.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.Warning), style.Grow(1), style.MinWidth(0))
				ui.Button(a.tr("Wieder erlauben", "Allow again")).Key("dir-apim-allow").Style(tapStyle()...).OnClick(func() {
					if noCal {
						a.toggleAndroidCalendars(context.Background(), true)
					} else {
						a.toggleAndroidContacts(context.Background(), true)
					}
				})
			})
		}

		if d.androidPIMMsg != "" {
			clr := style.Palette.Success
			if d.androidPIMErr {
				clr = style.Palette.Danger
			}
			ui.Text(d.androidPIMMsg).Style(style.FontSize(11.5), style.TextColor(clr))
		}
		if (d.androidCalDenied || d.androidCtDenied) && !d.androidPIMBusy {
			// Android asks only once or twice, after that the permission can only be given in its settings.
			ui.Button(a.tr("Android-Einstellungen öffnen", "Open Android settings")).Key("dir-apim-settings").Style(tapStyle()...).OnClick(func() {
				a.openAndroidAppSettings(context.Background())
			})
		}

		if st.CalendarsEnabled || st.ContactsEnabled {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Spacer()
				syncBtn := iconLabelBtn("dir-apim-sync", iconRefresh, a.tr("Jetzt synchronisieren", "Sync now"), false, "").Style(tapStyle()...)
				if d.androidPIMBusy {
					syncBtn.Disabled(true)
				}
				syncBtn.OnClick(func() {
					a.syncAndroidPIMNow(context.Background())
				})
			})
		}
	})
}
