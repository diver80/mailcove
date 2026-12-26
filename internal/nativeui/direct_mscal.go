package nativeui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
)

// msCalUI is the Microsoft 365 part of the calendar settings.
type msCalUI struct {
	status           mailengine.MicrosoftCalStatus
	clientID, tenant string
	busy, isErr      bool
	msg              string
	seq              int // a newer sign-in or a disconnect ends the wait for an older one
}

// load takes over the stored state. The app registration of a Microsoft mail account is offered
// for the calendars too.
func (m *msCalUI) load(st mailengine.MicrosoftCalStatus, cfg config.Config) {
	m.status = st
	if m.clientID != "" {
		return
	}
	m.clientID, m.tenant = st.ClientID, st.Tenant
	for _, acc := range cfg.Direct.Accounts {
		if m.clientID == "" && acc.OAuthProvider == "microsoft" && acc.OAuthClientID != "" {
			m.clientID, m.tenant = acc.OAuthClientID, acc.OAuthTenant
		}
	}
}

func (a *App) startMicrosoftCalendarConnect(ctx context.Context) {
	dc, m := a.opts.Direct, &a.direct.mscal
	if dc == nil || m.busy {
		return
	}
	cid, tenant := strings.TrimSpace(m.clientID), strings.TrimSpace(m.tenant)
	if cid == "" {
		m.msg, m.isErr = a.tr("Bitte die Client-ID der App-Registrierung eintragen.", "Please enter the client ID of the app registration."), true
		return
	}
	m.seq++
	seq := m.seq
	m.busy, m.isErr = true, false
	m.msg = a.tr("Browser wird geöffnet…", "Opening browser…")
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err := dc.StartMicrosoftCalAuth(c, cid, tenant)
		cancel()
		a.emitUpdate(func() {
			if m.seq != seq {
				return
			}
			m.busy = false
			if err != nil {
				m.msg, m.isErr = a.errText(err), true
				return
			}
			m.msg = a.tr("Browser geöffnet: Bitte die Anmeldung bei Microsoft bestätigen. MailCove verbindet sich danach von selbst.",
				"Browser opened: please complete the Microsoft sign-in. MailCove then connects by itself.")
		})
		if err != nil {
			return
		}
		deadline := clockNow().Add(9 * time.Minute) // 5 to sign in, 3 for the first sync
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		for clockNow().Before(deadline) {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			st := dc.MicrosoftCalStatus(c)
			cancel()
			// Signing in again starts connected, and with the error that made it necessary.
			if st.SigningIn || st.Error == "" && !(st.Connected && st.CalendarNum > 0) {
				continue
			}
			a.emitUpdate(func() {
				if m.seq != seq {
					return
				}
				m.status = st
				if st.Error != "" {
					m.msg, m.isErr = a.errString(st.Error), true
					return
				}
				who := st.AccountEmail
				if who == "" {
					who = "Microsoft 365"
				}
				m.msg, m.isErr = a.trf("Verbunden mit %s", "Connected to %s", who), false
				a.toast(m.msg, "success")
				a.reloadDirectState(context.Background())
				a.RefreshAll(context.Background())
			})
			return
		}
	}()
}

func (a *App) disconnectMicrosoftCalendar(ctx context.Context) {
	dc, m := a.opts.Direct, &a.direct.mscal
	if dc == nil || m.busy {
		return
	}
	m.seq++
	m.busy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		err := dc.DisconnectMicrosoftCal(c)
		a.emitUpdate(func() {
			m.busy = false
			if err != nil {
				m.msg, m.isErr = a.errText(err), true
				return
			}
			m.msg, m.isErr = a.tr("Microsoft-Kalender getrennt.", "Microsoft calendars disconnected."), false
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) renderMicrosoftCalendarSection() {
	m := &a.direct.mscal
	muted := style.TextColor(style.Palette.TextMuted)
	ui.Column().Key("dir-ms").Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(a.tr("Microsoft 365 / Outlook.com (Bidirektional)", "Microsoft 365 / Outlook.com (Bidirectional)")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0))
			if m.status.Connected {
				pillBadge(a.tr("Verbunden", "Connected"), withAlpha(style.Palette.Success, 0.18), style.Palette.Success)
			} else {
				pillBadge(a.tr("Nicht verbunden", "Not Connected"), style.Palette.Surface, style.Palette.TextMuted)
			}
		})
		if m.status.Connected {
			var info []string
			if m.status.AccountEmail != "" {
				info = append(info, m.status.AccountEmail)
			}
			if m.status.CalendarNum > 0 {
				info = append(info, fmt.Sprintf("%d %s", m.status.CalendarNum, a.tr("Kalender", "calendars")))
			}
			if m.status.LastSync != "" {
				info = append(info, "Sync "+formatDateTimeLang(m.status.LastSync, a.uiLang()))
			}
			ui.Text(strings.Join(info, " · ")).Style(style.FontSize(12), muted)
		} else {
			ui.Text(a.tr(
				"Braucht eine App-Registrierung in Microsoft Entra ID: Plattform „Mobilgerät- und Desktopanwendungen“ mit der Umleitungs-URI http://localhost und der delegierten Berechtigung Calendars.ReadWrite. In Firmen macht das meist die IT.",
				"Needs an app registration in Microsoft Entra ID: platform “Mobile and desktop applications” with the redirect URI http://localhost and the delegated permission Calendars.ReadWrite. In companies this is usually up to IT.",
			)).Style(style.FontSize(11.5), muted)
			ui.Button(a.tr("App-Registrierungen öffnen ↗", "Open app registrations ↗")).Key("dir-ms-link").Style(append(phoneTapHeight(), style.Padding(3, 8))...).OnClick(func() {
				_ = openExternalURL("https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade")
			})
		}
		field := func(key, label, placeholder string, value *string) {
			ui.Row().Key(key+"-row").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(label).Style(style.FontSize(12), style.Width(135), muted)
				a.textInput(value).Placeholder(placeholder).Label(label).Key(key).Style(append(phoneTapHeight(), style.Grow(1), style.MinWidth(0))...)
			})
		}
		field("dir-ms-id", a.tr("App-ID (Client-ID)", "App ID (Client ID)"), "00000000-0000-0000-0000-000000000000", &m.clientID)
		field("dir-ms-tenant", a.tr("Mandant (Tenant)", "Tenant"), a.tr("leer = jedes Konto", "empty = any account"), &m.tenant)

		msg, isErr := m.msg, m.isErr
		if msg == "" && m.status.Error != "" {
			msg, isErr = a.errString(m.status.Error), true
		}
		if msg != "" {
			clr := style.Palette.Success
			if isErr {
				clr = style.Palette.Danger
			}
			ui.Text(msg).Style(style.FontSize(11.5), style.TextColor(clr))
		}
		ui.Row().Key("dir-ms-actions").Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Align(style.Center)).Children(func() {
			if m.status.Connected {
				ui.Button(a.tr("Trennen", "Disconnect")).Key("dir-ms-disc").Style(phoneTapHeight()...).OnClick(func() {
					defer a.notifyUI()
					a.disconnectMicrosoftCalendar(context.Background())
				})
				ui.Button(a.tr("Jetzt synchronisieren", "Sync Now")).Key("dir-ms-sync").Style(phoneTapHeight()...).OnClick(func() {
					defer a.notifyUI()
					if !a.direct.icsBusy {
						a.syncDirectCalendarsNow(context.Background())
					}
				})
			}
			label := a.tr("Mit Microsoft verbinden", "Connect Microsoft 365")
			if m.busy {
				label = a.tr("Bitte warten…", "Please wait…")
			}
			ui.PrimaryButton(label).Key("dir-ms-conn").Style(phoneTapHeight()...).Disabled(m.busy).OnClick(func() {
				defer a.notifyUI()
				a.startMicrosoftCalendarConnect(context.Background())
			})
		})
	})
}

// microsoftTellsAttendees is the note under an unticked "tell the attendees" of a Microsoft
// calendar, which does not change a meeting without telling them.
func (a *App) microsoftTellsAttendees() {
	ui.Text(a.tr("Microsoft 365 informiert die Teilnehmer immer selbst. Ohne Häkchen wird nichts geändert.",
		"Microsoft 365 always tells the attendees itself. Without the tick nothing is changed.")).Key("ms-tells").Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
}
