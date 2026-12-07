package nativeui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sysNotifyStatus is how the system shows MailCove's notifications. Only macOS reports it;
// elsewhere it stays unknown and the settings say nothing.
type sysNotifyStatus int

const (
	sysNotifyUnknown  sysNotifyStatus = iota
	sysNotifyNotAsked                 // macOS asks with the first notification
	sysNotifyDenied                   // switched off in System Settings
	sysNotifyNoAlerts                 // allowed, but with the style "None": no banner
	sysNotifyBanners                  // banners, gone after a few seconds
	sysNotifyAlerts                   // alerts, stay until dismissed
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
// the Focus settings.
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
	a.sysNotifyBusy, a.sysNotifyAt = true, time.Now()
	probe := a.sysNotifyProbe
	go func() {
		st := probe()
		a.emitUpdate(func() {
			a.sysNotifyBusy = false
			a.sysNotify = st
		})
	}()
}

// renderSystemNotifyHint warns in the settings when macOS swallows MailCove's notifications: switched
// off, or allowed with the style "None", which shows no banner (event reminders then go unnoticed).
func (a *App) renderSystemNotifyHint() {
	if !a.notifyEnabled || a.sysNotifyProbe == nil {
		return
	}
	a.refreshSystemNotifyStatus()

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
