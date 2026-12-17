package nativeui

import (
	"context"
	"runtime"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sysNotifyStatus is how the system shows MailCove's notifications (macOS UNUserNotificationCenter
// and Android POST_NOTIFICATIONS / NotificationManager); elsewhere it stays unknown.
type sysNotifyStatus int

const (
	sysNotifyUnknown  sysNotifyStatus = iota
	sysNotifyNotAsked                 // macOS asks with the first notification; Android 13+ needs explicit POST_NOTIFICATIONS grant before WorkManager background alerts
	sysNotifyDenied                   // switched off in System / Android Settings
	sysNotifyNoAlerts                 // macOS: allowed, but with the style "None": no banner
	sysNotifyBanners                  // macOS: banners, gone after a few seconds
	sysNotifyAlerts                   // macOS: alerts, stay until dismissed
	sysNotifyGranted                  // Android: notifications permitted
)

// Swappable in unit tests so Android notification permission flows can be tested headlessly.
var (
	sysNotifyRequestFn = requestAndroidNotifyPermission
	sysNotifyIsAndroid = func() bool { return runtime.GOOS == "android" }
)

// classifyMacNotifySettings maps UNNotificationSettings' authorizationStatus and alertStyle.
func classifyMacNotifySettings(authorization, alertStyle int) sysNotifyStatus {
	switch authorization {
	case 0: // notDetermined
		return sysNotifyNotAsked
	case 1: // denied
		return sysNotifyDenied
	}
	switch alertStyle { // authorized, provisional or ephemeral
	case 0:
		return sysNotifyNoAlerts
	case 1:
		return sysNotifyBanners
	case 2:
		return sysNotifyAlerts
	}
	return sysNotifyUnknown
}

// SetSystemNotifyProbe lets the settings tell how the system shows MailCove's notifications:
// probe asks the system (off the UI thread), openSettings opens its notification settings, or
// the Focus settings (macOS).
func (a *App) SetSystemNotifyProbe(probe func() sysNotifyStatus, openSettings func(focus bool)) {
	a.sysNotifyProbe = probe
	a.sysNotifyOpen = openSettings
}

// refreshSystemNotifyStatus asks the system again, at most every few seconds, so the settings
// catch up after a change in System Settings (UI thread).
func (a *App) refreshSystemNotifyStatus() {
	if a.sysNotifyProbe == nil || a.sysNotifyBusy || time.Since(a.sysNotifyAt) < 3*time.Second {
		return
	}
	a.sysNotifyBusy, a.sysNotifyAt = true, clockNow()
	probe := a.sysNotifyProbe
	go func() {
		st := probe()
		a.emitUpdate(func() {
			a.sysNotifyBusy = false
			a.sysNotify = st
		})
	}()
}

// requestSystemNotifyPermission shows Android's prompt for notifications (POST_NOTIFICATIONS,
// Android 13+) off the UI thread and takes its answer (UI thread).
func (a *App) requestSystemNotifyPermission() {
	if a.sysNotifyAsking || sysNotifyRequestFn == nil {
		return
	}
	a.sysNotifyAsking = true
	req := sysNotifyRequestFn
	a.notifyUI()
	go func() {
		// The user may take a while to answer the prompt.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		st := req(ctx)
		a.emitUpdate(func() {
			a.sysNotifyAsking = false
			a.sysNotifyAt = clockNow()
			if st != sysNotifyUnknown {
				a.sysNotify = st
			}
		})
	}()
}

// askSystemNotifyPermissionAtStart asks Android once for notifications when MailCove's are on and
// Android has never asked: without the permission it drops the notifications of the background
// sync silently, and it would ask only with the first notification in the foreground (UI thread).
func (a *App) askSystemNotifyPermissionAtStart() {
	if !sysNotifyIsAndroid() || !a.notifyEnabled || a.sysNotifyProbe == nil || sysNotifyRequestFn == nil || a.sysNotifyAsking {
		return
	}
	probe := a.sysNotifyProbe
	a.sysNotifyAt = clockNow()
	go func() {
		st := probe()
		a.emitUpdate(func() {
			a.sysNotify = st
			if st == sysNotifyNotAsked && a.notifyEnabled {
				a.requestSystemNotifyPermission()
			}
		})
	}()
}

// renderSystemNotifyHint warns in Settings → Notifications when macOS or Android blocks or
// suppresses MailCove's notifications (and offers an explicit Android POST_NOTIFICATIONS request
// button so background WorkManager alerts are not silently dropped).
func (a *App) renderSystemNotifyHint() {
	if !a.notifyEnabled || a.sysNotifyProbe == nil {
		return
	}
	a.refreshSystemNotifyStatus()

	if sysNotifyIsAndroid() {
		a.renderAndroidNotifyHint()
		return
	}

	var text string
	color := s.Palette.TextMuted
	switch a.sysNotify {
	case sysNotifyDenied:
		text = a.tr("macOS blockiert Mitteilungen von MailCove: Termin-Erinnerungen und neue Mails erscheinen nicht.",
			"macOS blocks MailCove's notifications: event reminders and new mail do not show.")
		color = s.Palette.Danger
	case sysNotifyNoAlerts:
		text = a.tr("macOS zeigt Mitteilungen von MailCove ohne Banner an (Stil „Ohne“): Termin-Erinnerungen gehen so unter. Stil „Hinweise“ wählen.",
			"macOS shows MailCove's notifications without a banner (style “None”): event reminders go unnoticed. Choose the style “Alerts”.")
		color = s.Palette.Warning
	case sysNotifyBanners:
		text = a.tr("Stil „Banner“: Mitteilungen verschwinden nach wenigen Sekunden. „Hinweise“ bleiben stehen, bis sie weggeklickt werden.",
			"Style “Banners”: notifications disappear after a few seconds. “Alerts” stay until dismissed.")
	}
	ui.Column().Key("set-sysnotify").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		if text != "" {
			ui.Text(text).Style(s.FontSize(11.5), s.TextColor(color))
		}
		ui.Text(a.tr("Bei aktivem Fokus zeigt macOS nur Mitteilungen von Apps, die der Fokus erlaubt.",
			"While a Focus is on, macOS only shows notifications of the apps it allows.")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
			ui.Button(a.tr("Mitteilungseinstellungen öffnen", "Open notification settings")).Key("set-sysnotify-open").OnClick(func() {
				if a.sysNotifyOpen != nil {
					a.sysNotifyOpen(false)
				}
			})
			ui.Button(a.tr("Fokus-Einstellungen öffnen", "Open Focus settings")).Key("set-sysnotify-focus").OnClick(func() {
				if a.sysNotifyOpen != nil {
					a.sysNotifyOpen(true)
				}
			})
		})
	})
}

// renderAndroidNotifyHint shows in Settings → Notifications whether Android lets MailCove
// notify, with a button that asks (or opens Android's settings once declined).
func (a *App) renderAndroidNotifyHint() {
	var text string
	color := s.Palette.TextMuted
	switch a.sysNotify {
	case sysNotifyNotAsked:
		text = a.tr("Android muss Benachrichtigungen erlauben – sonst fallen die Benachrichtigungen im Hintergrund stillschweigend weg.",
			"Android has to allow notifications – otherwise those of the background sync are silently dropped.")
		color = s.Palette.Warning
	case sysNotifyDenied:
		text = a.tr("Android blockiert Benachrichtigungen von MailCove: Neue Mails und Termin-Erinnerungen erscheinen nicht.",
			"Android blocks MailCove's notifications: new mail and event reminders will not show.")
		color = s.Palette.Danger
	case sysNotifyGranted:
		text = a.tr("Android erlaubt MailCoves Benachrichtigungen.", "Android allows MailCove's notifications.")
	default:
		return
	}
	ui.Column().Key("set-sysnotify").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Text(text).Style(s.FontSize(11.5), s.TextColor(color))
		if a.sysNotify != sysNotifyNotAsked && a.sysNotify != sysNotifyDenied {
			return
		}
		ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
			if a.sysNotify == sysNotifyNotAsked {
				b := ui.PrimaryButton(a.tr("Benachrichtigungen erlauben", "Allow notifications")).Key("set-sysnotify-request")
				if a.sysNotifyAsking {
					b.Disabled(true)
				}
				b.OnClick(a.requestSystemNotifyPermission)
			}
			if a.sysNotifyOpen != nil {
				ui.Button(a.tr("Android-Einstellungen öffnen", "Open Android settings")).Key("set-sysnotify-open").OnClick(func() {
					a.sysNotifyOpen(false)
				})
			}
		})
	})
}
