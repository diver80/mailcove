package nativeui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/mailengine"
)

func (a *App) discoverThunderbirdProfiles() {
	d := &a.direct
	d.tbProfiles = mailengine.DiscoverThunderbirdProfiles()
	if len(d.tbProfiles) > 0 && strings.TrimSpace(d.tbProfilePath) == "" {
		chosen := d.tbProfiles[0]
		for _, p := range d.tbProfiles {
			if p.IsDefault {
				chosen = p
				break
			}
		}
		d.tbProfilePath = chosen.Path
		d.tbSelectedLabel = tbProfileLabel(chosen, a.uiLang())
		a.inspectThunderbirdProfile(chosen.Path)
	}
}

func tbProfileLabel(p mailengine.TBProfileInfo, lang string) string {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = filepath.Base(p.Path)
	}
	if p.IsDefault {
		return name + " " + trLang(lang, "(Standard)", "(default)")
	}
	return name
}

func (a *App) inspectThunderbirdProfile(path string) {
	d := &a.direct
	path = strings.TrimSpace(path)
	d.tbProfilePath = path
	d.tbInspectErr = ""
	d.tbResult = nil
	d.tbResultErr = ""
	if path == "" {
		d.tbPreview = nil
		return
	}
	prev, err := mailengine.InspectThunderbirdProfile(path)
	if err != nil {
		d.tbPreview = nil
		d.tbInspectErr = a.errText(err)
		return
	}
	d.tbPreview = &prev
}

func (a *App) applyThunderbirdImport(ctx context.Context) {
	dc := a.opts.Direct
	d := &a.direct
	if dc == nil || d.tbBusy || strings.TrimSpace(d.tbProfilePath) == "" {
		return
	}
	path := strings.TrimSpace(d.tbProfilePath)
	opts := mailengine.TBImportOptions{
		ImportAccounts:    d.tbOptAccounts,
		ImportICalFeeds:   d.tbOptICal,
		ImportLocalEvents: d.tbOptLocalEv,
		ImportContacts:    d.tbOptContacts,
		ImportFilters:     d.tbOptFilters,
	}
	d.tbBusy = true
	d.tbResult = nil
	d.tbResultErr = ""
	go func() {
		c, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		res, err := dc.ApplyThunderbirdImport(c, path, opts)
		a.emitUpdate(func() {
			a.direct.tbBusy = false
			if err != nil {
				a.direct.tbResultErr = a.errText(err)
				a.toast(a.tr("Thunderbird-Import fehlgeschlagen: ", "Thunderbird import failed: ")+a.errText(err), "error")
				return
			}
			a.direct.tbResult = &res
			a.toast(a.trf(
				"Thunderbird-Import abgeschlossen: %d Konto/en, %d Kontakte, %d Termine, %d Regeln",
				"Thunderbird import finished: %d account(s), %d contacts, %d events, %d rules",
				res.AccountsAdded, res.ContactsAdded, res.EventsAdded, res.FiltersAdded,
			), "success")
			a.reloadDirectState(context.Background())
			a.LoadContacts(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) renderDirectTBImportTab() {
	d := &a.direct

	// Read-only safety notice
	ui.Row().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(withAlpha(style.Palette.Accent, 0.10)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.35)), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Icon(iconLock).Style(style.Width(16), style.Height(16), style.TextColor(style.Palette.Accent), style.NoShrink(true))
		ui.Text(a.tr(
			"Nur-Lese-Import ohne Thunderbird-Add-on: Dein bestehendes Thunderbird-Profil wird niemals verändert. Passwörter werden aus Sicherheitsgründen nicht entschlüsselt und nach dem Import einmalig im E-Mail-Tab eingetragen.",
			"Read-only import without any Thunderbird add-on: your existing Thunderbird profile is never modified. Passwords are not decrypted for security and can be entered once in the Email tab afterwards.",
		)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Text), style.Grow(1))
	})

	// Profile discovery & folder selection
	ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(a.tr("Thunderbird-Profil auswählen", "Select Thunderbird Profile")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
			ui.Button(a.tr("Neu suchen", "Rescan")).Key("tb-rescan").OnClick(func() {
				d.tbProfilePath = ""
				a.discoverThunderbirdProfiles()
				a.notifyUI()
			})
		})

		if len(d.tbProfiles) > 0 {
			labels := make([]string, 0, len(d.tbProfiles))
			byLabel := make(map[string]string, len(d.tbProfiles))
			for _, p := range d.tbProfiles {
				lbl := tbProfileLabel(p, a.uiLang())
				labels = append(labels, lbl)
				byLabel[lbl] = p.Path
			}
			if d.tbSelectedLabel == "" && len(labels) > 0 {
				d.tbSelectedLabel = labels[0]
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(a.tr("Gefundene Profile", "Detected Profiles")).Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted))
				a.selectBox(&d.tbSelectedLabel, labels, func(v string) {
					if path := byLabel[v]; path != "" {
						a.inspectThunderbirdProfile(path)
					}
				}).Key("tb-prof-sel").Style(style.Grow(1))
			})
		} else {
			ui.Text(a.tr(
				"Kein Standard-Thunderbird-Profil automatisch gefunden — wähle unten den Profilordner manuell aus.",
				"No default Thunderbird profile auto-detected — select your profile folder manually below.",
			)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
		}

		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(a.tr("Profilordner", "Profile Folder")).Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted))
			ui.Button(a.tr("Ordner wählen…", "Browse…")).Key("tb-browse").OnClick(func() {
				defer a.notifyUI()
				a.pickFile(FilePickRequest{
					Mode:       "dir",
					Title:      a.tr("Thunderbird-Profilordner auswählen", "Select Thunderbird Profile Folder"),
					ShowHidden: true,
				}, func(paths []string) {
					if len(paths) > 0 {
						a.inspectThunderbirdProfile(paths[0])
						a.notifyUI()
					}
				})
			})
			inspectPath := func() {
				a.inspectThunderbirdProfile(d.tbProfilePath)
				a.notifyUI()
			}
			pathIn := a.textInput(&d.tbProfilePath).Placeholder("~/Library/Thunderbird/Profiles/xxxx.default-release")
			pathIn.OnSubmit(inspectPath)
			pathIn.Key("tb-path").Style(style.Grow(1))
			ui.Button(a.tr("Prüfen", "Inspect")).Key("tb-inspect").OnClick(inspectPath)
		})

		if d.tbInspectErr != "" {
			ui.Text(d.tbInspectErr).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
		}
	})

	// Live preview & selective import options
	if d.tbPreview != nil {
		prev := d.tbPreview
		ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
			ui.Text(a.tr("Gefundene Daten (Vorschau)", "Detected Data (Preview)")).Style(style.FontSize(13), style.FontWeight(style.Bold))

			a.checkbox(&d.tbOptAccounts, a.trf(
				"E-Mail-Konten inkl. Signaturen (%d Konten, davon %d mit Signatur)",
				"Email accounts incl. signatures (%d accounts, %d with signature)",
				len(prev.Accounts), prev.SignatureCnt,
			)).Key("tb-opt-acc")

			if len(prev.Accounts) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, 0, 22), style.Gap(3)).Children(func() {
					for i, acc := range prev.Accounts {
						ui.Row().Key(fmt.Sprintf("tb-acc-%d", i)).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Textf("%s <%s> (%s / %s)", acc.Name, acc.Email, acc.IMAPHost, acc.SMTPHost).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
							if strings.TrimSpace(acc.Signature) != "" {
								pillBadge(a.tr("✓ Signatur", "✓ Signature"), withAlpha(style.Palette.Success, 0.16), style.Palette.Success)
							}
						})
					}
				})
			}

			a.checkbox(&d.tbOptICal, a.trf("iCal-Kalender-Abos (%d)", "iCal calendar feeds (%d)", len(prev.ICalFeeds))).Key("tb-opt-ical")
			a.checkbox(&d.tbOptLocalEv, a.trf("Lokale Kalendertermine (%d Termine)", "Local calendar events (%d events)", len(prev.LocalEvents))).Key("tb-opt-lev")
			a.checkbox(&d.tbOptContacts, a.trf("Adressbuch-Kontakte (%d Kontakte)", "Address book contacts (%d contacts)", len(prev.Contacts))).Key("tb-opt-ct")
			a.checkbox(&d.tbOptFilters, a.trf("Filterregeln (%d Regeln)", "Filter rules (%d rules)", len(prev.Filters))).Key("tb-opt-flt")

			// Inform user about Google / CalDAV calendars that need OAuth sign-in
			var cloudCals []string
			for _, dc := range prev.OtherCals {
				if dc.Type == "gdata" || dc.Type == "caldav" || dc.IsGoogle {
					cloudCals = append(cloudCals, fmt.Sprintf("%s (%s)", dc.Name, dc.Type))
				}
			}
			if len(cloudCals) > 0 {
				ui.Text(a.trf(
					"Hinweis: %d Cloud-Kalender erkannt (%s). Bitte verbinde Google Kalender zusätzlich im Tab „Kalender“.",
					"Note: %d cloud calendar(s) detected (%s). Please connect Google Calendar in the “Calendar” tab.",
					len(cloudCals), strings.Join(cloudCals, ", "),
				)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Warning))
			}

			if len(prev.Warnings) > 0 {
				for _, w := range prev.Warnings {
					ui.Text("• "+w).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				}
			}

			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Spacer()
				lbl := a.tr("Ausgewählte Daten importieren", "Import Selected Data")
				if d.tbBusy {
					lbl = a.tr("Importiere…", "Importing…")
				}
				btn := ui.PrimaryButton(lbl).Key("tb-run")
				if d.tbBusy {
					btn.Disabled(true)
				}
				btn.OnClick(func() {
					if !d.tbBusy {
						a.applyThunderbirdImport(context.Background())
						a.notifyUI()
					}
				})
			})
		})
	}

	if d.tbResultErr != "" {
		ui.Text(d.tbResultErr).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
	}
	if d.tbResult != nil {
		r := d.tbResult
		ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(withAlpha(style.Palette.Success, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Success, 0.4)), style.Gap(4)).Children(func() {
			ui.Text(a.tr("Import abgeschlossen", "Import Complete")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(style.Palette.Success))
			ui.Text(a.trf(
				"Konten: %d neu (%d übersprungen, %d Signaturen) · iCal-Abos: %d neu · Lokale Termine: %d · Kontakte: %d neu (%d übersprungen) · Filterregeln: %d neu (%d übersprungen)",
				"Accounts: %d new (%d skipped, %d signatures) · iCal feeds: %d new · Local events: %d · Contacts: %d new (%d skipped) · Filter rules: %d new (%d skipped)",
				r.AccountsAdded, r.AccountsSkipped, r.SignaturesLoaded, r.FeedsAdded, r.EventsAdded, r.ContactsAdded, r.ContactsSkipped, r.FiltersAdded, r.FiltersSkipped,
			)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Text))
			if r.AccountsAdded > 0 {
				ui.Text(a.tr(
					"Nächster Schritt: Wechsle in den Tab „E-Mail“ und gib bei jedem Konto mit „Passwort erforderlich“ einmalig das Passwort ein — danach startet der Abruf (Signatur & Serverdaten sind schon ausgefüllt).",
					"Next step: switch to the “Email” tab and enter the password once on each account marked “Password needed” — syncing starts right after (signature & server settings are already filled in).",
				)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			}
		})
	}
}
