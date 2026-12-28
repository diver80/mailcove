package nativeui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/mailengine"
)

func (a *App) startGoogleCalendarConnect(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil || a.direct.gcalBusy {
		return
	}
	cid := strings.TrimSpace(a.direct.gcalClientID)
	sec := strings.TrimSpace(a.direct.gcalSecret)
	if cid == "" {
		a.direct.gcalMsg = a.tr("Bitte Google OAuth Client-ID eintragen.", "Please enter a Google OAuth Client ID.")
		a.direct.gcalErr = true
		return
	}
	a.direct.gcalBusy = true
	a.direct.gcalMsg = a.tr("Browser wird geöffnet — bitte Anmeldung bei Google bestätigen…", "Opening browser — please approve Google sign-in…")
	a.direct.gcalErr = false

	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err := dc.StartGoogleCalAuth(c, cid, sec)
		cancel()
		if err != nil {
			a.emitUpdate(func() {
				a.direct.gcalBusy = false
				a.direct.gcalMsg = a.errText(err)
				a.direct.gcalErr = true
			})
			return
		}
		a.emitUpdate(func() {
			a.direct.gcalBusy = false
			a.direct.gcalSecret = ""
			a.direct.gcalMsg = a.tr(
				"Browser geöffnet — bitte Anmeldung bei Google bestätigen. MailCove verbindet sich danach automatisch.",
				"Browser opened — please complete Google sign-in. MailCove will connect automatically.",
			)
			a.direct.gcalErr = false
		})
		// Poll gently until the browser OAuth callback completes (or fails / times out).
		deadline := clockNow().Add(5 * time.Minute)
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		for clockNow().Before(deadline) {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sCtx, sCancel := context.WithTimeout(context.Background(), 5*time.Second)
				st := dc.GoogleCalStatus(sCtx)
				sCancel()
				if st.Error != "" {
					a.emitUpdate(func() {
						a.direct.gcalStatus = st
						a.direct.gcalMsg = a.errString(st.Error)
						a.direct.gcalErr = true
					})
					return
				}
				if st.Connected && (st.CalendarNum > 0 || st.AccountEmail != "") {
					a.emitUpdate(func() {
						a.direct.gcalStatus = st
						who := st.AccountEmail
						if who == "" {
							who = "Google"
						}
						a.direct.gcalMsg = a.trf("Verbunden mit %s & synchronisiert!", "Connected to %s & synced!", who)
						a.direct.gcalErr = false
						a.toast(a.direct.gcalMsg, "success")
						a.reloadDirectState(context.Background())
						a.RefreshAll(context.Background())
					})
					return
				}
			}
		}
	}()
}

func (a *App) disconnectGoogleCalendar(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil || a.direct.gcalBusy {
		return
	}
	a.direct.gcalBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		err := dc.DisconnectGoogleCal(c)
		a.emitUpdate(func() {
			a.direct.gcalBusy = false
			if err != nil {
				a.direct.gcalMsg = a.errText(err)
				a.direct.gcalErr = true
				return
			}
			a.direct.gcalMsg = a.tr("Google Kalender getrennt.", "Google Calendar disconnected.")
			a.direct.gcalErr = false
			a.toast(a.direct.gcalMsg, "info")
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) syncDirectCalendarsNow(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	a.direct.icsBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		err := dc.SyncCalendarsNow(c)
		a.emitUpdate(func() {
			a.direct.icsBusy = false
			if err != nil {
				a.toast(a.tr("Kalender-Sync-Fehler: ", "Calendar sync error: ")+a.errText(err), "error")
			} else {
				a.toast(a.tr("Kalender synchronisiert", "Calendars synced"), "success")
			}
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) importICSFileFromForm(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil || a.direct.icsBusy {
		return
	}
	path := strings.TrimSpace(a.direct.icsFilePath)
	if path == "" {
		a.direct.icsMsg = a.tr("Bitte Pfad zu einer .ics-Datei angeben (z. B. ~/Downloads/termine.ics).", "Please enter path to an .ics file (e.g. ~/Downloads/events.ics).")
		a.direct.icsErr = true
		return
	}
	a.direct.icsBusy = true
	a.direct.icsMsg = ""
	a.direct.icsErr = false
	go func() {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		n, err := dc.ImportICSFile(c, mailengine.LocalCalendarID, path)
		a.emitUpdate(func() {
			a.direct.icsBusy = false
			if err != nil {
				a.direct.icsMsg = a.errText(err)
				a.direct.icsErr = true
				return
			}
			a.direct.icsFilePath = ""
			a.direct.icsMsg = a.trf("%d Termin(e) in „Persönlich“ importiert.", "Imported %d event(s) into “Persönlich”.", n)
			a.direct.icsErr = false
			a.toast(a.direct.icsMsg, "success")
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) addICSFeedFromForm(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil || a.direct.icsBusy {
		return
	}
	name := strings.TrimSpace(a.direct.icsFeedName)
	rawURL := strings.TrimSpace(a.direct.icsFeedURL)
	if name == "" || rawURL == "" {
		a.direct.icsMsg = a.tr("Name und .ics-/webcal-URL sind erforderlich.", "Name and .ics/webcal URL are required.")
		a.direct.icsErr = true
		return
	}
	a.direct.icsBusy = true
	a.direct.icsMsg = ""
	a.direct.icsErr = false
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		n, err := dc.AddICSFeed(c, name, rawURL)
		a.emitUpdate(func() {
			a.direct.icsBusy = false
			if err != nil {
				a.direct.icsMsg = a.errText(err)
				a.direct.icsErr = true
				return
			}
			a.direct.icsFeedName = ""
			a.direct.icsFeedURL = ""
			a.direct.icsMsg = a.trf("Kalender-Abo „%s“ hinzugefügt (%d Termine).", "Subscribed to “%s” (%d events).", name, n)
			a.direct.icsErr = false
			a.toast(a.direct.icsMsg, "success")
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) deleteICSFeed(ctx context.Context, feedID string) {
	dc := a.opts.Direct
	if dc == nil || feedID == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err := dc.DeleteICSFeed(c, feedID)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.errText(err), "error")
				return
			}
			a.toast(a.tr("Kalender-Abo entfernt", "Calendar feed removed"), "info")
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

// deleteDAVAccount removes a CalDAV (card=false) or CardDAV (card=true) source off the UI thread
// and reports a failure instead of reloading as if it had worked.
func (a *App) deleteDAVAccount(ctx context.Context, card bool, id, name string) {
	dc := a.opts.Direct
	if dc == nil || id == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		var err error
		if card {
			err = dc.DeleteCardDAVAccount(c, id)
		} else {
			err = dc.DeleteCalDAVAccount(c, id)
		}
		a.emitUpdate(func() {
			if err != nil {
				a.direct.davMsg = a.trf("„%s“ konnte nicht entfernt werden: %s", "Could not remove “%s”: %s", name, a.errText(err))
				a.direct.davErr = true
				a.toast(a.direct.davMsg, "error")
				a.reloadDirectState(context.Background())
				return
			}
			a.direct.davMsg = a.trf("„%s“ entfernt", "Removed “%s”", name)
			a.direct.davErr = false
			a.reloadDirectState(context.Background())
			if !card {
				a.RefreshAll(context.Background())
			}
		})
	}()
}

func (a *App) renderDirectCalendarTab() {
	d := &a.direct

	// Section 0 (Android only): Device calendars & contacts (read-only)
	a.renderAndroidPIMCard()

	// Section 1: Google Calendar bidirectional OAuth2 PKCE
	ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(a.tr("Google Kalender (Bidirektional)", "Google Calendar (Bidirectional)")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
			if d.gcalStatus.Connected {
				pillBadge(a.tr("Verbunden", "Connected"), withAlpha(style.Palette.Success, 0.18), style.Palette.Success)
			} else {
				pillBadge(a.tr("Nicht verbunden", "Not Connected"), style.Palette.Surface, style.Palette.TextMuted)
			}
		})

		if d.gcalStatus.Connected {
			info := d.gcalStatus.AccountEmail
			if d.gcalStatus.CalendarNum > 0 {
				info += fmt.Sprintf(" · %d %s", d.gcalStatus.CalendarNum, a.tr("Kalender", "calendars"))
			}
			if d.gcalStatus.LastSync != "" {
				info += " · Sync " + formatDateTimeLang(d.gcalStatus.LastSync, a.uiLang())
			}
			ui.Text(info).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		} else {
			ui.Text(a.tr(
				"Erstelle in der Google Cloud Console unter „OAuth-Client-IDs“ eine Desktop-App (Calendar API aktivieren). Die Anmeldung öffnet sich sicher in deinem Browser.",
				"Create a Desktop App OAuth Client ID in Google Cloud Console (enable Calendar API). Sign-in opens securely in your browser.",
			)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			ui.Row().Key("dir-gc-links").Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
				for i, lk := range googleCloudSetupLinks(a) {
					ui.Button(lk.Label).Key(fmt.Sprintf("dir-gc-link-%d", i)).Style(style.Padding(3, 8)).OnClick(func() {
						_ = openExternalURL(lk.URL)
					})
				}
			})
		}

		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(a.tr("App-ID (Client-ID)", "App ID (Client ID)")).Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted))
			a.textInput(&d.gcalClientID).Placeholder("123456-abc.apps.googleusercontent.com").Key("dir-gc-id").Style(style.Grow(1))
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text("Client-Secret").Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted))
			a.textInput(&d.gcalSecret).Password(true).Placeholder(a.tr("optional / bei Desktop-Clients empfohlen", "optional / recommended for Desktop clients")).Key("dir-gc-sec").Style(style.Grow(1))
		})

		if d.gcalMsg != "" || d.gcalStatus.Error != "" {
			msg := d.gcalMsg
			isErr := d.gcalErr
			if msg == "" {
				msg = a.errString(d.gcalStatus.Error)
				isErr = true
			}
			clr := style.Palette.Success
			if isErr {
				clr = style.Palette.Danger
			}
			ui.Text(msg).Style(style.FontSize(11.5), style.TextColor(clr))
		}

		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Spacer()
			if d.gcalStatus.Connected {
				ui.Button(a.tr("Trennen", "Disconnect")).Key("dir-gc-disc").OnClick(func() {
					defer a.notifyUI()
					if !d.gcalBusy {
						a.disconnectGoogleCalendar(context.Background())
					}
				})
				ui.Button(a.tr("Jetzt synchronisieren", "Sync Now")).Key("dir-gc-sync").OnClick(func() {
					defer a.notifyUI()
					if !d.icsBusy {
						a.syncDirectCalendarsNow(context.Background())
					}
				})
			}
			connLbl := a.tr("Mit Google verbinden", "Connect Google Calendar")
			if d.gcalBusy {
				connLbl = a.tr("Warte auf Browser…", "Waiting for browser…")
			}
			btn := ui.PrimaryButton(connLbl).Key("dir-gc-conn")
			if d.gcalBusy {
				btn.Disabled(true)
			}
			btn.OnClick(func() {
				defer a.notifyUI()
				if !d.gcalBusy {
					a.startGoogleCalendarConnect(context.Background())
				}
			})
		})
	})

	a.renderMicrosoftCalendarSection()

	// iCal (.ics) File Import & URL Subscriptions
	ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			ui.Text(a.tr("iCal (.ics) Import & Kalender-Abos", "iCal (.ics) Import & Subscriptions")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
			ui.Button(a.tr("Alle aktualisieren", "Refresh All")).Key("dir-ics-sync").OnClick(func() {
				defer a.notifyUI()
				if !d.icsBusy {
					a.syncDirectCalendarsNow(context.Background())
				}
			})
		})

		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
			ui.Text(a.tr(".ics-Datei", ".ics File")).Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted))
			ui.Button(a.tr("Öffnen…", "Browse…")).Key("dir-ics-browse").OnClick(func() {
				defer a.notifyUI()
				if d.icsBusy {
					return
				}
				a.pickFile(FilePickRequest{
					Mode:       "open",
					Title:      a.tr("iCal-Datei (.ics) auswählen", "Select iCal (.ics) File"),
					FilterName: "iCalendar (.ics)",
					Extensions: []string{"ics"},
				}, func(paths []string) {
					if len(paths) > 0 {
						d.icsFilePath = paths[0]
						a.importICSFileFromForm(context.Background())
					}
				})
			})
			a.textInput(&d.icsFilePath).Placeholder("~/Downloads/termine.ics").Key("dir-ics-file").Style(style.Grow(1))
			impBtn := ui.Button(a.tr("Importieren", "Import")).Key("dir-ics-imp")
			if d.icsBusy {
				impBtn.Disabled(true)
			}
			impBtn.OnClick(func() {
				defer a.notifyUI()
				if !d.icsBusy {
					a.importICSFileFromForm(context.Background())
				}
			})
		})

		ui.Divider()
		ui.Text(a.tr("Kalender-Abo hinzufügen (https:// oder webcal://)", "Add Calendar Subscription (https:// or webcal://)")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
			a.textInput(&d.icsFeedName).Placeholder(a.tr("Name (z. B. Feiertage)", "Name (e.g. Holidays)")).Key("dir-feed-name").Style(style.Width(170))
			a.textInput(&d.icsFeedURL).Placeholder("https://…/calendar.ics").Key("dir-feed-url").Style(style.Grow(1))
			addBtn := ui.PrimaryButton(a.tr("Abonnieren", "Subscribe")).Key("dir-feed-add")
			if d.icsBusy {
				addBtn.Disabled(true)
			}
			addBtn.OnClick(func() {
				defer a.notifyUI()
				if !d.icsBusy {
					a.addICSFeedFromForm(context.Background())
				}
			})
		})

		if d.icsMsg != "" {
			clr := style.Palette.Success
			if d.icsErr {
				clr = style.Palette.Danger
			}
			ui.Text(d.icsMsg).Style(style.FontSize(11.5), style.TextColor(clr))
		}

		if len(d.icsFeeds) > 0 {
			for _, f := range d.icsFeeds {
				fCopy := f
				ui.Column().Key("dir-feed-"+fCopy.ID).Style(style.Width(style.Fill), style.Padding(6, 8), style.Radius(6), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
							ui.Text(fCopy.Name).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.SingleLine(true))
							ui.Text(fCopy.URL).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						})
						iconBtn("dir-feed-del-"+fCopy.ID, iconTrash, a.tr("Abo entfernen", "Remove feed"), style.Palette.Danger, false).OnClick(func() {
							a.armDestructive("ical", fCopy.ID)
							a.notifyUI()
						})
					})
					if a.destructiveArmed("ical", fCopy.ID) {
						a.renderDestructiveConfirm("dir-feed-del-box-"+fCopy.ID, a.trf(
							"Kalender-Abo „%s“ entfernen? Seine Termine verschwinden aus MailCove. Der Kalender im Web bleibt unberührt; du kannst ihn später über die Adresse erneut abonnieren.",
							"Remove calendar feed “%s”? Its events disappear from MailCove. The calendar on the web stays untouched; you can subscribe to its address again later.",
							fCopy.Name,
						), a.tr("Abo endgültig entfernen", "Remove feed for good"), func() {
							a.deleteICSFeed(context.Background(), fCopy.ID)
						})
					}
					a.renderCalendarSourceControls("ical", fCopy.ID, fCopy.Enabled, fCopy.Color, true)
				})
			}
		}
	})

	// Section 3: CalDAV (Calendars) & CardDAV (Contacts) — Nextcloud, iCloud, Fastmail, Radicale, Baïkal
	ui.Column().Key("dir-dav-sec").Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(a.tr("CalDAV & CardDAV (Nextcloud, Fastmail, Radicale…)", "CalDAV & CardDAV (Nextcloud, Fastmail, Radicale…)")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
			a.segmented(&d.davKind, "CalDAV", "CardDAV").Key("dir-dav-kind")
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			a.textInput(&d.davName).Placeholder(a.tr("Name (z. B. Nextcloud)", "Name (e.g. Nextcloud)")).Key("dir-dav-name").Style(style.Width(160))
			a.textInput(&d.davURL).Placeholder("https://cloud.example.org/remote.php/dav/…").Key("dir-dav-url").Style(style.Grow(1))
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			a.textInput(&d.davUser).Placeholder(a.tr("Benutzername", "Username")).Key("dir-dav-user").Style(style.Grow(1))
			a.renderPasswordInput("dir-dav-pass", &d.davPass, &d.davPassShow, &d.davPassPaste, a.tr("Passwort / App-Passwort", "Password / App password"), false)
			davBtn := ui.PrimaryButton(a.tr("Verbinden", "Connect")).Key("dir-dav-add")
			if d.davBusy {
				davBtn.Disabled(true)
			}
			davBtn.OnClick(func() {
				if d.davBusy || strings.TrimSpace(d.davURL) == "" {
					return
				}
				kind, name, rawURL, user, pass := d.davKind, strings.TrimSpace(d.davName), strings.TrimSpace(d.davURL), strings.TrimSpace(d.davUser), stripPasswordLineBreaks(d.davPass)
				d.davBusy = true
				d.davMsg = ""
				a.notifyUI()
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
					defer cancel()
					var n int
					var err error
					if kind == 0 {
						n, err = a.opts.Direct.AddCalDAVAccount(ctx, name, rawURL, user, pass)
					} else {
						n, err = a.opts.Direct.AddCardDAVAccount(ctx, name, rawURL, user, pass)
					}
					a.emitUpdate(func() {
						a.direct.davBusy = false
						if err != nil {
							a.direct.davMsg = a.errText(err)
							a.direct.davErr = true
							return
						}
						a.direct.davName, a.direct.davURL, a.direct.davUser, a.direct.davPass = "", "", "", ""
						a.direct.davPassShow = false
						a.direct.davPassPaste = ""
						a.direct.davErr = false
						if kind == 0 {
							a.direct.davMsg = a.trf("CalDAV verbunden (%d Termine geladen)", "CalDAV connected (%d events synced)", n)
						} else {
							a.direct.davMsg = a.trf("CardDAV verbunden (%d Kontakte importiert)", "CardDAV connected (%d contacts imported)", n)
						}
						a.RefreshAll(context.Background())
					})
				}()
			})
		})
		if d.davMsg != "" {
			clr := style.Palette.Success
			if d.davErr {
				clr = style.Palette.Danger
			}
			ui.Text(d.davMsg).Style(style.FontSize(11.5), style.TextColor(clr))
		}
		for _, dv := range d.caldavList {
			dvCopy := dv
			ui.Column().Key("dir-caldav-"+dvCopy.ID).Style(style.Width(style.Fill), style.Padding(6, 8), style.Radius(6), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					pillBadge("CalDAV", withAlpha(style.Palette.Accent, 0.16), style.Palette.Accent)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
						ui.Text(dvCopy.Name).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true))
						ui.Text(dvCopy.URL).Style(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
					iconBtn("dir-caldav-del-"+dvCopy.ID, iconTrash, a.tr("CalDAV entfernen", "Remove CalDAV"), style.Palette.Danger, false).OnClick(func() {
						a.armDestructive("caldav", dvCopy.ID)
						a.notifyUI()
					})
				})
				if a.destructiveArmed("caldav", dvCopy.ID) {
					a.renderDestructiveConfirm("dir-caldav-del-box-"+dvCopy.ID, a.trf(
						"CalDAV-Konto „%s“ aus MailCove entfernen? Die Termine auf dem Server bleiben unberührt. Von diesem Gerät gelöscht werden: das gespeicherte Passwort und die lokale Kopie der Kalender, auch Änderungen, die noch nicht zum Server übertragen wurden.",
						"Remove CalDAV account “%s” from MailCove? The events on the server stay untouched. Removed from this device: its saved password and the local copy of its calendars, including changes not yet sent to the server.",
						dvCopy.Name,
					), a.tr("Kalenderkonto entfernen", "Remove calendar account"), func() {
						a.deleteDAVAccount(context.Background(), false, dvCopy.ID, dvCopy.Name)
					})
				}
				a.renderCalendarSourceControls("caldav", dvCopy.ID, dvCopy.Enabled, dvCopy.Color, true)
			})
		}
		for _, dv := range d.carddavList {
			dvCopy := dv
			ui.Column().Key("dir-carddav-"+dvCopy.ID).Style(style.Width(style.Fill), style.Padding(6, 8), style.Radius(6), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					pillBadge("CardDAV", withAlpha(style.Palette.Success, 0.16), style.Palette.Success)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
						ui.Text(dvCopy.Name).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true))
						ui.Text(dvCopy.URL).Style(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
					iconBtn("dir-carddav-del-"+dvCopy.ID, iconTrash, a.tr("CardDAV entfernen", "Remove CardDAV"), style.Palette.Danger, false).OnClick(func() {
						a.armDestructive("carddav", dvCopy.ID)
						a.notifyUI()
					})
				})
				if a.destructiveArmed("carddav", dvCopy.ID) {
					a.renderDestructiveConfirm("dir-carddav-del-box-"+dvCopy.ID, a.trf(
						"CardDAV-Adressbuch „%s“ aus MailCove entfernen? Die Kontakte auf dem Server bleiben unberührt. Von diesem Gerät gelöscht werden: das gespeicherte Passwort und alle Kontakte dieses Adressbuchs, auch Änderungen, die noch nicht zum Server übertragen wurden.",
						"Remove CardDAV address book “%s” from MailCove? The contacts on the server stay untouched. Removed from this device: its saved password and all contacts of this address book, including changes not yet sent to the server.",
						dvCopy.Name,
					), a.tr("Adressbuch entfernen", "Remove address book"), func() {
						a.deleteDAVAccount(context.Background(), true, dvCopy.ID, dvCopy.Name)
					})
				}
				a.renderCalendarSourceControls("carddav", dvCopy.ID, dvCopy.Enabled, dvCopy.Color, false)
			})
		}
	})
}

// calendarPalette is the small color choice for iCal feeds and CalDAV calendars.
var calendarPalette = []string{"#7aa2f7", "#73daca", "#9ece6a", "#e0af68", "#ff9e64", "#f7768e", "#bb9af7", "#9d1140"}

// renderCalendarSourceControls shows the sync switch and (for calendars) the color palette of an
// iCal feed or CalDAV/CardDAV source. Address books have no color, so withColor is false there.
func (a *App) renderCalendarSourceControls(kind, id string, enabled bool, color string, withColor bool) {
	key := "dir-src-" + kind + "-" + id
	ui.Row().Key(key).Style(style.Width(style.Fill), style.Gap(10), style.Wrap(true), style.Align(style.Center)).Children(func() {
		onSig := ui.NewSignal(enabled)
		ui.Checkbox(onSig, a.tr("Synchronisieren", "Sync")).Key(key + "-en").OnChange(func() {
			a.updateCalendarSource(kind, id, onSig.Peek(), "")
		})
		if !withColor {
			return
		}
		ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
			for _, hex := range calendarPalette {
				clr, _ := parseHexColorUI(hex)
				sw := ui.Box().Key(key+"-c-"+hex).Style(style.Width(18), style.Height(18), style.Radius(9), style.Background(clr), style.NoShrink(true)).Tooltip(hex)
				if strings.EqualFold(hex, color) {
					sw.Style(style.BorderWidth(2), style.BorderColor(style.Palette.Text))
				}
				pick := hex
				sw.OnClick(func() { a.updateCalendarSource(kind, id, enabled, pick) })
			}
		})
	})
}

// updateCalendarSource saves a feed/DAV switch or color in the background and reloads the lists.
func (a *App) updateCalendarSource(kind, id string, enabled bool, color string) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := dc.UpdateCalendarSource(ctx, kind, id, enabled, color)
		a.emitUpdate(func() {
			if err != nil {
				a.direct.icsMsg, a.direct.icsErr = a.errText(err), true
			}
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}
