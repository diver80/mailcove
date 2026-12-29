package nativeui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/pgp"
	"github.com/diver80/mailcove/internal/smime"
)

func (a *App) reloadSMIMECerts() {
	if a.opts.Direct == nil {
		return
	}
	a.direct.smimeLoaded = true
	a.direct.smimeIdentities = a.opts.Direct.ListSMIMEIdentities()
	a.direct.smimeContacts = a.opts.Direct.ListSMIMEContacts()
}

func (a *App) reloadPGPKeys() {
	if a.opts.Direct == nil {
		return
	}
	a.direct.pgpLoaded = true
	a.direct.pgpIdentities = a.opts.Direct.ListPGPIdentities()
	a.direct.pgpContacts = a.opts.Direct.ListPGPContacts()
	if a.direct.pgpGenEmail == "" && len(a.cfg.Direct.Accounts) > 0 {
		a.direct.pgpGenEmail = a.cfg.Direct.Accounts[0].Email
		a.direct.pgpGenName = a.cfg.Direct.Accounts[0].DisplayName
	}
}

// renderOwnSMIMECert is the row of an own certificate, with its deletion that asks first.
func (a *App) renderOwnSMIMECert(id smime.CertInfo) {
	key := id.Email + "/" + id.Fingerprint
	ui.Row().Key("sm-id-"+key).Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(6), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8), s.Align(s.Center)).Children(func() {
		clr := s.Palette.Success
		if id.Previous {
			clr = s.Palette.TextMuted
		}
		ui.Icon(iconLock).Style(s.Width(14), s.Height(14), s.TextColor(clr), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(id.Email+" · "+id.Subject).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.SingleLine(true))
			ui.Text(a.trf("Aussteller: %s · Gültig bis: %s", "Issuer: %s · Valid until: %s", id.Issuer, truncateText(id.NotAfter, 10))).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			if id.Previous {
				ui.Text(a.smimeSpareText(id, time.Now())).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			}
		})
		iconBtn("sm-id-del-"+key, iconTrash, a.tr("Zertifikat entfernen", "Remove certificate"), s.Palette.Danger, false).OnClick(func() {
			a.armDestructive("smime-id", key)
			a.notifyUI()
		})
	})
	if !a.destructiveArmed("smime-id", key) {
		return
	}
	text := a.trf(
		"Eigenes S/MIME-Zertifikat für %s samt privatem Schlüssel von diesem Gerät löschen? Danach kann MailCove E-Mails, die für dieses Zertifikat verschlüsselt wurden, hier nicht mehr lesen und nicht mehr damit signieren. MailCove kann private Schlüssel nicht exportieren: Bewahre die ursprüngliche .p12/.pfx-Datei auf, wenn du das Zertifikat noch brauchst.",
		"Delete your own S/MIME certificate for %s, including its private key, from this device? MailCove will then no longer be able to read emails encrypted for this certificate here, or sign with it. MailCove cannot export private keys: keep the original .p12/.pfx file if you still need the certificate.",
		id.Email,
	)
	a.renderDestructiveConfirm("sm-id-confirm-"+key, text, a.tr("Zertifikat und privaten Schlüssel löschen", "Delete certificate and private key"), func() {
		a.deleteSMIMEIdentity(id.Email, id.Fingerprint)
	})
}

// smimeSpareText says what an own certificate is for that its address does not sign with now.
func (a *App) smimeSpareText(id smime.CertInfo, now time.Time) string {
	if from, err := time.Parse(time.RFC3339, id.NotBefore); err == nil && now.Before(from) {
		return a.trf("Gilt erst ab %s und wird ab dann verwendet", "Valid from %s and used from then on", from.Local().Format("2006-01-02"))
	}
	if id.Encrypts {
		return a.tr("Zum Verschlüsseln, signiert wird mit dem anderen Zertifikat", "For encryption; the other certificate signs")
	}
	return a.tr("Früheres Zertifikat: nur noch zum Lesen älterer Mails", "Earlier certificate: only for reading older mail")
}

// smimeImportedText says what an imported own certificate is used for, and that the one before it
// is still there. The lists must be loaded again already.
func (a *App) smimeImportedText(info smime.CertInfo) string {
	if from, err := time.Parse(time.RFC3339, info.NotBefore); info.Previous && err == nil && time.Now().Before(from) {
		return a.trf("S/MIME-Zertifikat für %s importiert. Es gilt ab %s, bis dahin signiert MailCove mit dem aktuellen.",
			"Imported S/MIME certificate for %s. It is valid from %s; until then MailCove signs with the current one.", info.Email, from.Local().Format("2006-01-02"))
	}
	if info.Encrypts {
		return a.trf("S/MIME-Zertifikat zum Verschlüsseln für %s importiert. Signiert wird weiter mit dem anderen.",
			"Imported S/MIME certificate for encryption for %s. The other one keeps signing.", info.Email)
	}
	if info.Previous {
		return a.trf("Früheres S/MIME-Zertifikat für %s importiert. MailCove liest damit ältere Mails und signiert weiter mit dem aktuellen.",
			"Imported an earlier S/MIME certificate for %s. MailCove reads older mail with it and keeps signing with the current one.", info.Email)
	}
	msg := a.trf("S/MIME-Identität für %s importiert", "Imported S/MIME identity for %s", info.Email)
	for _, id := range a.direct.smimeIdentities {
		from, _ := time.Parse(time.RFC3339, id.NotBefore)
		if id.Previous && !id.Encrypts && !time.Now().Before(from) && strings.EqualFold(id.Email, info.Email) {
			return msg + a.tr(". Das bisherige Zertifikat bleibt zum Lesen älterer Mails erhalten.", ". The previous certificate stays for reading older mail.")
		}
	}
	return msg
}

func (a *App) renderDirectSMIMETab() {
	d := &a.direct
	if !d.smimeLoaded && a.opts.Direct != nil {
		a.reloadSMIMECerts()
	}
	if !d.pgpLoaded && a.opts.Direct != nil {
		a.reloadPGPKeys()
	}

	a.pillTabs("sec-subtab", &d.secSubTab, []string{
		a.tr("S/MIME (Zertifikate)", "S/MIME (Certificates)"),
		a.tr("OpenPGP (PGP/MIME)", "OpenPGP (PGP/MIME)"),
	}, false, true)

	if d.secSubTab == 1 {
		a.renderDirectPGPTab()
		return
	}
	a.renderDirectSMIMESection()
}

func (a *App) renderDirectSMIMESection() {
	d := &a.direct

	ui.Text(a.tr(
		"S/MIME-Zertifikate für digitales Signieren, Prüfen, Ver- und Entschlüsseln. Private Schlüssel werden sicher im System-Schlüsselbund gespeichert.",
		"S/MIME certificates for digital signing, verification, encryption & decryption. Private keys are stored securely in your OS keychain.",
	)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))

	if d.smimeMsg != "" {
		clr := s.Palette.Success
		if d.smimeErr {
			clr = s.Palette.Danger
		}
		ui.Text(d.smimeMsg).Style(s.FontSize(12), s.TextColor(clr))
	}

	// Section 1: Personal .p12/.pfx identity certificates
	ui.Column().Key("smime-id-sec").Style(s.Width(s.Fill), s.Padding(12), s.Radius(8), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8)).Children(func() {
		ui.Text(a.tr("Eigene Zertifikate (.p12 / .pfx)", "Personal Certificates (.p12 / .pfx)")).Style(s.FontSize(13), s.FontWeight(s.Bold))
		if len(d.smimeIdentities) == 0 {
			ui.Text(a.tr("Noch kein eigenes S/MIME-Zertifikat importiert.", "No personal S/MIME certificate imported yet.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		} else {
			for _, id := range d.smimeIdentities {
				a.renderOwnSMIMECert(id)
			}
		}

		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
			ui.Button(a.tr(".p12/.pfx wählen…", "Choose .p12/.pfx…")).Key("sm-p12-pick").OnClick(func() {
				defer a.notifyUI()
				a.pickFile(FilePickRequest{
					Mode:  "open",
					Title: a.tr("S/MIME-Zertifikat (.p12/.pfx) auswählen", "Select S/MIME Certificate (.p12/.pfx)"),
				}, func(paths []string) {
					if len(paths) > 0 {
						a.direct.smimeP12Path = paths[0]
					}
				})
			})
			a.textInput(&d.smimeP12Path).Placeholder("~/cert.p12").Key("sm-p12-path").Style(s.Grow(1))
			a.textInput(&d.smimeP12Pass).Password(true).Placeholder(a.tr("Passwort", "Password")).Key("sm-p12-pass").Style(s.Width(135))
			impBtn := ui.PrimaryButton(a.tr("Importieren", "Import")).Key("sm-p12-imp")
			if d.smimeBusy {
				impBtn.Disabled(true)
			}
			impBtn.OnClick(func() {
				if d.smimeBusy || strings.TrimSpace(d.smimeP12Path) == "" {
					return
				}
				path, pass := strings.TrimSpace(d.smimeP12Path), d.smimeP12Pass
				d.smimeBusy = true
				a.notifyUI()
				go func() {
					info, err := a.opts.Direct.ImportSMIMEP12File(path, pass)
					a.emitUpdate(func() {
						d.smimeBusy = false
						if err != nil {
							a.reloadSMIMECerts() // of several addresses some may have it
							d.smimeMsg = err.Error()
							d.smimeErr = true
							return
						}
						d.smimeP12Path = ""
						d.smimeP12Pass = ""
						a.reloadSMIMECerts()
						d.smimeMsg = a.smimeImportedText(info)
						d.smimeErr = false
					})
				}()
			})
		})
	})

	// Section 2: Contact public certificates (.cer/.crt/.pem/.p7b/.zip — single or bulk import)
	ui.Column().Key("smime-ct-sec").Style(s.Width(s.Fill), s.Padding(12), s.Radius(8), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			hdr := a.trf("Empfänger-Zertifikate (%d)", "Recipient Certificates (%d)", len(d.smimeContacts))
			ui.Text(hdr).Style(s.FontSize(13), s.FontWeight(s.Bold), s.Grow(1))
			ui.Text(".cer / .crt / .pem / .p7b / .zip").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		})
		ui.Text(a.tr(
			"Zertifikate aus gültig signierten eingehenden Mails werden automatisch ergänzt. Für ganze Teams können mehrere Dateien, ein Ordner, ein .p7b/.pem-Bundle oder ein .zip-Archiv auf einmal importiert werden.",
			"Certificates from verified signed incoming emails are collected automatically. For teams, you can bulk-import multiple files, an entire folder, a .p7b/.pem bundle, or a .zip archive at once.",
		)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))

		runBulkImport := func(paths []string) {
			if d.smimeBusy || len(paths) == 0 {
				return
			}
			d.smimeBusy = true
			go func() {
				res, err := a.opts.Direct.ImportSMIMECertPaths(paths)
				a.emitUpdate(func() {
					d.smimeBusy = false
					if err != nil {
						d.smimeMsg = err.Error()
						d.smimeErr = true
						return
					}
					d.smimeCertPath = ""
					var parts []string
					if res.Imported > 0 {
						parts = append(parts, a.trf("%d neu importiert", "%d imported", res.Imported))
					}
					if res.Updated > 0 {
						parts = append(parts, a.trf("%d aktualisiert", "%d updated", res.Updated))
					}
					if res.Skipped > 0 {
						parts = append(parts, a.trf("%d übersprungen", "%d skipped", res.Skipped))
					}
					if res.Failed > 0 {
						parts = append(parts, a.trf("%d fehlerhaft", "%d failed", res.Failed))
					}
					d.smimeMsg = a.tr("Empfänger-Zertifikate: ", "Recipient certificates: ") + strings.Join(parts, " · ")
					d.smimeErr = false
					a.reloadSMIMECerts()
				})
			}()
		}

		if len(d.smimeContacts) > 4 {
			a.searchField(&d.smimeCertFilter, func(string) { a.notifyUI() }).Placeholder(a.tr("Empfänger-Zertifikate filtern (Name, E-Mail, Aussteller)…", "Filter recipient certificates (name, email, issuer)…")).Key("sm-ct-filter").Style(s.Width(s.Fill))
		}

		flt := strings.ToLower(strings.TrimSpace(d.smimeCertFilter))
		filtered := d.smimeContacts
		if flt != "" {
			filtered = nil
			for _, ct := range d.smimeContacts {
				hay := strings.ToLower(ct.Email + " " + ct.Subject + " " + ct.Issuer)
				if strings.Contains(hay, flt) {
					filtered = append(filtered, ct)
				}
			}
		}

		if len(d.smimeContacts) == 0 {
			ui.Text(a.tr("Noch keine Empfänger-Zertifikate gespeichert.", "No recipient certificates stored yet.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		} else if len(filtered) == 0 {
			ui.Text(a.tr("Keine passenden Empfänger-Zertifikate gefunden.", "No matching recipient certificates.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		} else {
			renderContactRows := func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					for i, ct := range filtered {
						ctCopy := ct
						ui.Row().Key(fmt.Sprintf("sm-ct-%d-%s", i, ctCopy.Email)).Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(6), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Icon(iconSignature).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Accent))
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Text(ctCopy.Email+" · "+ctCopy.Subject).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.SingleLine(true))
								ui.Text(a.trf("Aussteller: %s · Gültig bis: %s", "Issuer: %s · Valid until: %s", ctCopy.Issuer, truncateText(ctCopy.NotAfter, 10))).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
							})
							iconBtn(fmt.Sprintf("sm-ct-del-%d", i), iconTrash, a.tr("Zertifikat entfernen", "Remove certificate"), s.Palette.Danger, false).OnClick(func() {
								a.deleteSMIMEContact(ctCopy.Email)
							})
						})
					}
				})
			}
			if len(filtered) > 5 {
				ui.ScrollView().Key("sm-ct-scroll").TrackScroll(a.scrollState("sm-ct-scroll")).Style(s.Width(s.Fill), s.MaxHeight(240)).Children(renderContactRows)
			} else {
				renderContactRows()
			}
		}

		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
			pickFilesBtn := ui.Button(a.tr("Dateien wählen…", "Choose files…")).Key("sm-ct-pick")
			if d.smimeBusy {
				pickFilesBtn.Disabled(true)
			}
			pickFilesBtn.OnClick(func() {
				defer a.notifyUI()
				if d.smimeBusy {
					return
				}
				a.pickFile(FilePickRequest{
					Mode:  "open-multi",
					Title: a.tr("Empfänger-Zertifikate auswählen (.cer/.crt/.pem/.p7b/.zip)", "Select Recipient Certificates (.cer/.crt/.pem/.p7b/.zip)"),
				}, func(paths []string) {
					if len(paths) == 1 {
						a.direct.smimeCertPath = paths[0]
					}
					if len(paths) > 0 {
						runBulkImport(paths)
					}
				})
			})
			pickDirBtn := ui.Button(a.tr("Ordner wählen…", "Choose folder…")).Key("sm-ct-pick-dir")
			if d.smimeBusy {
				pickDirBtn.Disabled(true)
			}
			pickDirBtn.OnClick(func() {
				defer a.notifyUI()
				if d.smimeBusy {
					return
				}
				a.pickFile(FilePickRequest{
					Mode:  "dir",
					Title: a.tr("Zertifikats-Ordner für Bulk-Import auswählen", "Select Certificate Folder for Bulk Import"),
				}, func(paths []string) {
					if len(paths) > 0 {
						runBulkImport(paths)
					}
				})
			})
			a.textInput(&d.smimeCertPath).Placeholder(a.tr("~/certs/ oder ~/mitarbeiter.p7b / .zip", "~/certs/ or ~/team.p7b / .zip")).Key("sm-ct-path").Style(s.Grow(1))
			ctImpBtn := ui.Button(a.tr("Importieren", "Import")).Key("sm-ct-imp")
			if d.smimeBusy {
				ctImpBtn.Disabled(true)
			}
			ctImpBtn.OnClick(func() {
				if !d.smimeBusy && strings.TrimSpace(d.smimeCertPath) != "" {
					runBulkImport([]string{strings.TrimSpace(d.smimeCertPath)})
					a.notifyUI()
				}
			})
		})
	})
}

func (a *App) renderDirectPGPTab() {
	d := &a.direct

	ui.Text(a.tr(
		"Natives OpenPGP (PGP/MIME & Inline PGP) ohne externes gpg. Private Schlüssel werden im System-Schlüsselbund gespeichert.",
		"Native OpenPGP (PGP/MIME & Inline PGP) with zero external gpg binary. Secret keys are stored securely in your OS keychain.",
	)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))

	if d.pgpMsg != "" {
		clr := s.Palette.Success
		if d.pgpErr {
			clr = s.Palette.Danger
		}
		ui.Text(d.pgpMsg).Style(s.FontSize(12), s.TextColor(clr))
	}

	// Section 1: Personal Secret Keys
	ui.Column().Key("pgp-id-sec").Style(s.Width(s.Fill), s.Padding(12), s.Radius(8), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8)).Children(func() {
		ui.Text(a.tr("Eigene OpenPGP-Schlüssel (Signieren & Entschlüsseln)", "Personal OpenPGP Keys (Sign & Decrypt)")).Style(s.FontSize(13), s.FontWeight(s.Bold))
		if len(d.pgpIdentities) == 0 {
			ui.Text(a.tr("Noch kein eigener OpenPGP-Privatschlüssel vorhanden.", "No personal OpenPGP secret key yet.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		} else {
			for _, id := range d.pgpIdentities {
				idCopy := id
				key := id.Email + "/" + id.Fingerprint
				clr := s.Palette.Success
				if id.Previous {
					clr = s.Palette.TextMuted
				}
				ui.Row().Key("pgp-id-"+key).Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(6), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Icon(iconLock).Style(s.Width(14), s.Height(14), s.TextColor(clr))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(idCopy.Email+" · "+idCopy.UserID).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.SingleLine(true))
						ui.Textf("%s · KeyID %s · %s", idCopy.Algorithm, idCopy.KeyID, truncateText(idCopy.Fingerprint, 20)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						if idCopy.Previous {
							ui.Text(a.tr("Früherer Schlüssel: nur noch zum Lesen älterer Mails", "Earlier key: only for reading older mail")).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
						}
					})
					if !idCopy.Previous { // others are to use the current one
						ui.Button(a.tr("Public Key kopieren", "Copy Public Key")).Key("pgp-id-pub-" + key).Style(s.Padding(3, 8)).OnClick(func() {
							defer a.notifyUI()
							if arm, err := a.opts.Direct.ExportPGPPublicKey(idCopy.Email); err == nil {
								mygo.Clipboard.WriteText(arm)
								a.toast(a.tr("OpenPGP Public Key in Zwischenablage kopiert", "OpenPGP Public Key copied to clipboard"), "success")
							}
						})
					}
					iconBtn("pgp-id-del-"+key, iconTrash, a.tr("Schlüssel entfernen", "Remove key"), s.Palette.Danger, false).OnClick(func() {
						a.armDestructive("pgp-id", key)
						a.notifyUI()
					})
				})
				if a.destructiveArmed("pgp-id", key) {
					a.renderDestructiveConfirm("pgp-id-confirm-"+key, a.pgpIdentityDeleteWarning(idCopy), a.tr("Geheimen Schlüssel löschen", "Delete secret key"), func() {
						a.deletePGPIdentity(idCopy.Email, idCopy.Fingerprint)
					})
				}
			}
		}

		ui.Divider()
		ui.Text(a.tr("Neuen OpenPGP-Schlüssel erzeugen (RSA-3072):", "Generate new OpenPGP keypair (RSA-3072):")).Style(s.FontSize(11.5), s.FontWeight(s.Bold))
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
			a.textInput(&d.pgpGenName).Placeholder(a.tr("Name", "Name")).Key("pgp-gen-name").Style(s.Width(150))
			a.textInput(&d.pgpGenEmail).Placeholder("mail@domain.de").Key("pgp-gen-email").Style(s.Grow(1))
			a.textInput(&d.pgpGenPass).Password(true).Placeholder(a.tr("Passwort (optional)", "Passphrase (optional)")).Key("pgp-gen-pass").Style(s.Width(150))
			btn := ui.PrimaryButton(a.tr("Schlüssel erzeugen", "Generate Key")).Key("pgp-gen-go")
			if d.pgpBusy {
				btn.Disabled(true)
			}
			btn.OnClick(func() {
				if d.pgpBusy {
					return
				}
				d.pgpBusy = true
				d.pgpMsg = a.tr("Erzeuge OpenPGP-Schlüsselpaar…", "Generating OpenPGP keypair…")
				d.pgpErr = false
				a.notifyUI()
				name, email, pass := d.pgpGenName, d.pgpGenEmail, d.pgpGenPass
				go func() {
					info, err := a.opts.Direct.GeneratePGPKey(name, email, pass)
					a.emitUpdate(func() {
						d.pgpBusy = false
						if err != nil {
							d.pgpMsg = err.Error()
							d.pgpErr = true
							return
						}
						d.pgpGenPass = ""
						a.reloadPGPKeys()
						d.pgpMsg = a.trf("Schlüssel für %s erzeugt (KeyID %s)", "Generated key for %s (KeyID %s)", info.Email, info.KeyID) + a.pgpKeptText(info)
						d.pgpErr = false
					})
				}()
			})
		})
	})

	// Section 2: Import .asc/.gpg file or paste ASCII Armor
	ui.Column().Key("pgp-imp-sec").Style(s.Width(s.Fill), s.Padding(12), s.Radius(8), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8)).Children(func() {
		ui.Text(a.tr("Schlüssel importieren (.asc / .gpg — Privat oder Öffentlich)", "Import Keys (.asc / .gpg — Secret or Public)")).Style(s.FontSize(13), s.FontWeight(s.Bold))
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
			ui.Button(a.tr("Datei wählen…", "Choose file…")).Key("pgp-imp-pick").OnClick(func() {
				defer a.notifyUI()
				a.pickFile(FilePickRequest{
					Mode:  "open",
					Title: a.tr("OpenPGP-Schlüssel (.asc / .gpg) auswählen", "Select OpenPGP Key (.asc / .gpg)"),
				}, func(paths []string) {
					if len(paths) > 0 {
						a.direct.pgpImpPath = paths[0]
					}
				})
			})
			a.textInput(&d.pgpImpPath).Placeholder("~/key.asc").Key("pgp-imp-path").Style(s.Grow(1))
			a.textInput(&d.pgpImpPass).Password(true).Placeholder(a.tr("Passwort (falls geschützt)", "Passphrase (optional)")).Key("pgp-imp-pass").Style(s.Width(155))
			impFileBtn := ui.PrimaryButton(a.tr("Importieren", "Import")).Key("pgp-imp-file")
			if d.pgpBusy {
				impFileBtn.Disabled(true)
			}
			impFileBtn.OnClick(func() {
				if d.pgpBusy || strings.TrimSpace(d.pgpImpPath) == "" {
					return
				}
				path, pass := strings.TrimSpace(d.pgpImpPath), d.pgpImpPass
				d.pgpBusy = true
				a.notifyUI()
				go func() {
					infos, err := a.opts.Direct.ImportPGPKeyFile(path, pass)
					a.emitUpdate(func() {
						d.pgpBusy = false
						if err != nil {
							a.reloadPGPKeys() // of several keys some may be there
							d.pgpMsg = err.Error()
							d.pgpErr = true
							return
						}
						d.pgpImpPath = ""
						d.pgpImpPass = ""
						a.reloadPGPKeys()
						d.pgpMsg = a.trf("%d OpenPGP-Schlüssel importiert", "Imported %d OpenPGP key(s)", len(infos)) + a.pgpKeptText(infos...)
						d.pgpErr = false
					})
				}()
			})
		})
		a.textArea(&d.pgpPasteArmor).Placeholder(a.tr("Oder -----BEGIN PGP PUBLIC/PRIVATE KEY BLOCK----- direkt hier einfügen…", "Or paste -----BEGIN PGP PUBLIC/PRIVATE KEY BLOCK----- here…")).Key("pgp-paste-arm").Style(s.Width(s.Fill), s.Height(64))
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			impArmBtn := ui.Button(a.tr("Textblock importieren", "Import Armored Block")).Key("pgp-imp-arm")
			if d.pgpBusy {
				impArmBtn.Disabled(true)
			}
			impArmBtn.OnClick(func() {
				if d.pgpBusy || strings.TrimSpace(d.pgpPasteArmor) == "" {
					return
				}
				arm, pass := d.pgpPasteArmor, d.pgpImpPass
				d.pgpBusy = true
				a.notifyUI()
				go func() {
					infos, err := a.opts.Direct.ImportPGPArmor(arm, pass)
					a.emitUpdate(func() {
						d.pgpBusy = false
						if err != nil {
							a.reloadPGPKeys() // of several keys some may be there
							d.pgpMsg = err.Error()
							d.pgpErr = true
							return
						}
						d.pgpPasteArmor = ""
						d.pgpImpPass = ""
						a.reloadPGPKeys()
						d.pgpMsg = a.trf("%d OpenPGP-Schlüssel importiert", "Imported %d OpenPGP key(s)", len(infos)) + a.pgpKeptText(infos...)
						d.pgpErr = false
					})
				}()
			})
		})
	})

	// Section 3: Contact Public Keys + WKD/keys.openpgp.org lookup
	ui.Column().Key("pgp-ct-sec").Style(s.Width(s.Fill), s.Padding(12), s.Radius(8), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8)).Children(func() {
		ui.Text(a.tr("Empfänger Public Keys (Verschlüsseln & Prüfen)", "Recipient Public Keys (Encrypt & Verify)")).Style(s.FontSize(13), s.FontWeight(s.Bold))
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			a.textInput(&d.pgpFetchEmail).Placeholder(a.tr("E-Mail über WKD / keys.openpgp.org suchen…", "Lookup email via WKD / keys.openpgp.org…")).Key("pgp-fetch-em").Style(s.Grow(1))
			btn := ui.Button(a.tr("Online suchen", "Fetch Key")).Key("pgp-fetch-go")
			if d.pgpBusy {
				btn.Disabled(true)
			}
			btn.OnClick(func() {
				if d.pgpBusy || strings.TrimSpace(d.pgpFetchEmail) == "" {
					return
				}
				em := strings.TrimSpace(d.pgpFetchEmail)
				d.pgpBusy = true
				a.notifyUI()
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
					defer cancel()
					infos, err := a.opts.Direct.FetchPGPKeyOnline(ctx, em)
					a.emitUpdate(func() {
						d.pgpBusy = false
						if err != nil {
							d.pgpMsg = err.Error()
							d.pgpErr = true
							return
						}
						d.pgpFetchEmail = ""
						d.pgpMsg = a.trf("%d Public Key(s) für %s geladen", "Fetched %d public key(s) for %s", len(infos), em)
						d.pgpErr = false
						a.reloadPGPKeys()
					})
				}()
			})
		})

		if len(d.pgpContacts) == 0 {
			ui.Text(a.tr("Noch keine Empfänger-Public-Keys gespeichert.", "No recipient public keys stored yet.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
		} else {
			for i, ct := range d.pgpContacts {
				ctCopy := ct
				ui.Row().Key(fmt.Sprintf("pgp-ct-%d", i)).Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(6), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Icon(iconSignature).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Accent))
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(ctCopy.Email+" · "+ctCopy.UserID).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.SingleLine(true))
						ui.Textf("%s · KeyID %s · %s", ctCopy.Algorithm, ctCopy.KeyID, truncateText(ctCopy.Fingerprint, 20)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					})
					iconBtn("pgp-ct-del-"+ctCopy.Email, iconTrash, a.tr("Schlüssel entfernen", "Remove key"), s.Palette.Danger, false).OnClick(func() {
						a.deletePGPContact(ctCopy.Email)
					})
				})
			}
		}
	})
}

// pgpIdentityDeleteWarning names what deleting an own OpenPGP identity loses: the secret key is
// stored once per fingerprint, so every address sharing it goes too.
func (a *App) pgpIdentityDeleteWarning(id pgp.KeyInfo) string {
	var others []string
	for _, o := range a.direct.pgpIdentities {
		if o.Email != id.Email && o.Fingerprint != "" && o.Fingerprint == id.Fingerprint {
			others = append(others, o.Email)
		}
	}
	msg := a.trf(
		"Eigenen geheimen OpenPGP-Schlüssel für %s (KeyID %s) von diesem Gerät löschen? Danach kann MailCove an diesen Schlüssel verschlüsselte E-Mails hier nicht mehr entschlüsseln und nicht mehr damit signieren. MailCove kann geheime Schlüssel nicht exportieren: Wurde der Schlüssel in MailCove erzeugt, gibt es keine weitere Kopie.",
		"Delete your own OpenPGP secret key for %s (KeyID %s) from this device? MailCove will then no longer be able to decrypt emails encrypted to this key here, or sign with it. MailCove cannot export secret keys: if the key was generated in MailCove, there is no other copy.",
		id.Email, id.KeyID,
	)
	if len(others) > 0 {
		msg += " " + a.trf("Derselbe Schlüssel wird auch für %s gelöscht.", "The same key is also removed for %s.", strings.Join(others, ", "))
	}
	return msg
}

// deleteSMIMEContact removes a recipient's certificate off the UI thread: the file may be locked by
// the MCP server.
func (a *App) deleteSMIMEContact(email string) {
	dc := a.opts.Direct
	if dc == nil || email == "" {
		return
	}
	go func() {
		err := dc.DeleteSMIMEContact(email)
		a.emitUpdate(func() {
			a.reloadSMIMECerts()
			if err != nil {
				a.direct.smimeMsg = a.trf("Zertifikat für %s konnte nicht entfernt werden: %s", "Could not remove the certificate for %s: %s", email, a.errText(err))
				a.direct.smimeErr = true
			}
		})
	}()
}

// deleteSMIMEIdentity removes an own S/MIME identity off the UI thread (the keychain may block)
// and reports the real outcome.
func (a *App) deleteSMIMEIdentity(email, fingerprint string) {
	dc := a.opts.Direct
	if dc == nil || email == "" {
		return
	}
	go func() {
		err := dc.DeleteSMIMEIdentity(email, fingerprint)
		a.emitUpdate(func() {
			d := &a.direct
			a.reloadSMIMECerts()
			if err != nil {
				d.smimeMsg = a.trf("Zertifikat für %s konnte nicht entfernt werden: %s", "Could not remove the certificate for %s: %s", email, a.errText(err))
				d.smimeErr = true
				return
			}
			d.smimeMsg = a.trf("Zertifikat für %s entfernt", "Removed certificate for %s", email)
			d.smimeErr = false
		})
	}()
}

// pgpKeptText says after a new own key that the one before it is still there. The lists must be
// loaded again already.
func (a *App) pgpKeptText(infos ...pgp.KeyInfo) string {
	for _, info := range infos {
		for _, id := range a.direct.pgpIdentities {
			if info.HasPrivateKey && !info.Previous && id.Previous && id.Email == info.Email {
				return a.tr(". Der bisherige Schlüssel bleibt zum Lesen älterer Mails erhalten.", ". The previous key stays for reading older mail.")
			}
		}
	}
	return ""
}

// deletePGPContact removes a recipient's key off the UI thread: the file may be locked by the MCP
// server.
func (a *App) deletePGPContact(email string) {
	dc := a.opts.Direct
	if dc == nil || email == "" {
		return
	}
	go func() {
		err := dc.DeletePGPContact(email)
		a.emitUpdate(func() {
			a.reloadPGPKeys()
			if err != nil {
				a.direct.pgpMsg = a.trf("Schlüssel für %s konnte nicht entfernt werden: %s", "Could not remove the key for %s: %s", email, a.errText(err))
				a.direct.pgpErr = true
			}
		})
	}()
}

// deletePGPIdentity removes an own OpenPGP identity off the UI thread and reports the real outcome.
func (a *App) deletePGPIdentity(email, fingerprint string) {
	dc := a.opts.Direct
	if dc == nil || email == "" {
		return
	}
	go func() {
		err := dc.DeletePGPIdentity(email, fingerprint)
		a.emitUpdate(func() {
			d := &a.direct
			a.reloadPGPKeys()
			if err != nil {
				d.pgpMsg = a.trf("OpenPGP-Identität %s konnte nicht entfernt werden: %s", "Could not remove OpenPGP identity %s: %s", email, a.errText(err))
				d.pgpErr = true
				return
			}
			d.pgpMsg = a.trf("OpenPGP-Identität %s entfernt", "Removed OpenPGP identity %s", email)
			d.pgpErr = false
		})
	}()
}
