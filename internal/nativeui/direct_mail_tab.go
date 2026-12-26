package nativeui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
)

func (a *App) renderDirectMailTab() {
	d := &a.direct

	// Existing configured accounts
	ui.Text(a.tr("Verbundene Konten", "Connected Accounts")).Style(style.FontSize(13), style.FontWeight(style.Bold))
	if len(d.accounts) == 0 {
		ui.Text(a.tr("Noch kein E-Mail-Konto eingerichtet. Unten ein Konto hinzufügen:", "No email account configured yet. Add an account below:")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	} else {
		for _, acc := range d.accounts {
			accCopy := acc
			stateClr := style.Palette.Success
			stateLbl := a.tr("Aktuell", "Up to date")
			switch {
			case accCopy.NeedsPassword:
				stateClr = style.Palette.Warning
				stateLbl = a.tr("Passwort erforderlich", "Password needed")
			case accCopy.State == "syncing":
				stateClr = style.Palette.Accent
				stateLbl = a.tr("Synchronisiert…", "Syncing…")
			case accCopy.State == "error":
				stateClr = style.Palette.Danger
				stateLbl = a.tr("Fehler", "Error")
			case accCopy.State == "stopped":
				stateClr = style.Palette.TextMuted
				stateLbl = a.tr("Pausiert", "Paused")
			}
			dragging := ui.NewSignal(false)
			dragOver := ui.NewSignal(false)
			card := ui.Column().Key("dir-acc-"+accCopy.AccountID).Style(
				style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Gap(6),
				style.Dynamic(func() style.Attr {
					if dragOver.Get() {
						return style.Of(
							style.BorderWidth(2, 1, 1, 1),
							style.BorderColor(style.Palette.Accent),
							style.Background(withAlpha(style.Palette.Accent, 0.08)),
						)
					}
					attrs := []style.Attr{
						style.Background(style.Palette.Background),
						style.BorderWidth(1),
						style.BorderColor(style.Palette.Border),
					}
					if dragging.Get() {
						attrs = append(attrs, style.Opacity(0.45))
					}
					return style.Of(attrs...)
				}),
			).Tooltip(a.tr("Ziehen zum Ändern der Konto-Reihenfolge", "Drag to reorder accounts")).
				Drag(draggedAccount(accCopy.AccountID)).
				OnDragging(func(v bool) { dragging.Set(v) }).
				OnDragOver(func(src draggedAccount, over bool) {
					dragOver.Set(over && string(src) != accCopy.AccountID)
				}).
				OnDrop(func(src draggedAccount, _ ui.Point) {
					dragOver.Set(false)
					if string(src) != accCopy.AccountID {
						a.ReorderAccounts(string(src), accCopy.AccountID)
						a.notifyUI()
					}
				})
			card.Children(func() {
				nameLines := func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
							statusDot(a.accountColor(accCopy.AccountID), 9)
							ui.Text(accCopy.Name).Style(style.FontSize(13), style.FontWeight(style.Bold), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
							if a.isQuietAccount(accCopy.AccountID) {
								ui.Row().Key("dir-quiet-badge-"+accCopy.AccountID).Style(
									style.Padding(1, 6), style.Radius(999),
									style.Background(withAlpha(style.Palette.TextMuted, 0.14)),
									style.Gap(4), style.Align(style.Center), style.NoShrink(true),
								).Tooltip(a.tr("Leises Postfach (keine Benachrichtigungen & kein Zähler)", "Quiet inbox (no notifications or unread badge)")).Children(func() {
									ui.Icon(iconBellOff).Style(style.Width(11), style.Height(11), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
									ui.Text(a.tr("Leise", "Quiet")).Style(style.FontSize(10.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
								})
							}
						})
						ui.Textf("%s · %d %s", accCopy.Email, accCopy.MessageCount, a.tr("Mails lokal", "emails cached")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
				}
				controls := func() {
					pillBadge(stateLbl, withAlpha(stateClr, 0.18), stateClr)
					if a.isPhone() {
						ui.Spacer()
					}
					iconBtn("dir-sync-"+accCopy.AccountID, iconRefresh, a.tr("Jetzt synchronisieren", "Sync now"), style.Color{}, false).OnClick(func() {
						defer a.notifyUI()
						a.syncDirectAccountNow(context.Background(), accCopy.AccountID)
					})
					ui.Button(a.tr("Bearbeiten", "Edit")).Key("dir-edit-" + accCopy.AccountID).OnClick(func() {
						a.editDirectAccount(accCopy.AccountID)
						a.notifyUI()
					})
					delArmed := d.delAccArmID == accCopy.AccountID && time.Since(d.delAccArmAt) < 15*time.Second
					if !delArmed {
						iconBtn("dir-del-"+accCopy.AccountID, iconTrash, a.tr("Konto entfernen", "Remove account"), style.Palette.Danger, false).OnClick(func() {
							d.delAccArmID = accCopy.AccountID
							d.delAccArmAt = clockNow()
							a.notifyUI()
						})
					}
				}
				if a.isPhone() {
					// Two lines on a phone: name and address get the full width, the state and the
					// buttons the line below.
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(nameLines)
					ui.Row().Key("dir-acc-ctl-"+accCopy.AccountID).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(controls)
				} else {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
						if len(d.accounts) > 1 {
							ui.Text("⋮⋮").Style(style.FontSize(12), style.TextColor(withAlpha(style.Palette.TextMuted, 0.7)), style.NoShrink(true))
						}
						nameLines()
						controls()
					})
				}
				if d.delAccArmID == accCopy.AccountID && time.Since(d.delAccArmAt) < 15*time.Second {
					ui.Column().Key("dir-del-box-"+accCopy.AccountID).Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(6), style.Gap(6),
						style.Background(withAlpha(style.Palette.Danger, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Danger, 0.45))).Children(func() {
						ui.Text(a.trf(
							"Konto „%s“ aus MailCove entfernen? Deine E-Mails auf dem Server bleiben unberührt. Von diesem Gerät gelöscht werden: die Kontoeinstellungen, das gespeicherte Passwort bzw. die Gmail-/Microsoft-Anmeldung, die heruntergeladenen Kopien der Mails und eigene S/MIME-/PGP-Schlüssel dieser Adresse (vorher exportieren, falls du sie noch brauchst).",
							"Remove account “%s” from MailCove? Your emails on the server stay untouched. Removed from this device: the account settings, its saved password or Gmail/Microsoft sign-in, the downloaded copies of its emails and your own S/MIME/PGP keys for this address (export them first if you still need them).",
							accCopy.Name,
						)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Text))
						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Justify(style.End)).Children(func() {
							ui.Button(a.tr("Abbrechen", "Cancel")).Key("dir-del-cancel-" + accCopy.AccountID).OnClick(func() {
								d.delAccArmID = ""
								a.notifyUI()
							})
							ui.Button(a.tr("Aus MailCove entfernen", "Remove from MailCove")).Key("dir-del-confirm-"+accCopy.AccountID).
								Style(style.Padding(4, 10), style.Background(withAlpha(style.Palette.Danger, 0.2)), style.TextColor(style.Palette.Danger), style.BorderWidth(1), style.BorderColor(style.Palette.Danger)).OnClick(func() {
								d.delAccArmID = ""
								a.deleteDirectAccount(context.Background(), accCopy.AccountID)
								a.notifyUI()
							})
						})
					})
				}
				if accCopy.NeedsPassword {
					if d.inlinePasswords == nil {
						d.inlinePasswords = make(map[string]string)
					}
					if d.inlinePasswordShow == nil {
						d.inlinePasswordShow = make(map[string]bool)
					}
					pwVal := d.inlinePasswords[accCopy.AccountID]
					pwShow := d.inlinePasswordShow[accCopy.AccountID]
					ui.Column().Key("dir-needpw-"+accCopy.AccountID).Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(6), style.Gap(6),
						style.Background(withAlpha(style.Palette.Warning, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Warning, 0.45))).Children(func() {
						ui.Text(a.tr(
							"Importiertes Konto — Passwort einmalig eingeben, um E-Mails abzurufen:",
							"Imported account — enter your password once to start syncing emails:",
						)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Text))
						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(a.isPhone())).Children(func() {
							pwSig := ui.NewSignal(pwVal)
							inp := ui.TextInput(pwSig).Placeholder(a.tr("Passwort / App-Passwort", "Password / App password")).Password(!pwShow)
							inp.Key("dir-quick-pw-"+accCopy.AccountID).Style(style.Grow(1), style.MinWidth(160))
							inp.OnChange(func() {
								if d.inlinePasswords == nil {
									d.inlinePasswords = make(map[string]string)
								}
								d.inlinePasswords[accCopy.AccountID] = pwSig.Peek()
							})
							inp.OnSubmit(func() {
								a.quickConnectAccount(context.Background(), accCopy.AccountID)
								a.notifyUI()
							})
							eyeIcon, eyeTip := iconEye, a.tr("Passwort anzeigen", "Show password")
							if pwShow {
								eyeIcon, eyeTip = iconEyeOff, a.tr("Passwort verbergen", "Hide password")
							}
							iconBtn("dir-quick-eye-"+accCopy.AccountID, eyeIcon, eyeTip, style.Palette.TextMuted, pwShow).OnClick(func() {
								if d.inlinePasswordShow == nil {
									d.inlinePasswordShow = make(map[string]bool)
								}
								d.inlinePasswordShow[accCopy.AccountID] = !d.inlinePasswordShow[accCopy.AccountID]
								a.notifyUI()
							})
							connLbl := a.tr("Verbinden", "Connect")
							if d.inlineBusyID == accCopy.AccountID {
								connLbl = a.tr("Verbinde…", "Connecting…")
							}
							btn := ui.PrimaryButton(connLbl).Key("dir-quick-conn-" + accCopy.AccountID)
							if d.inlineBusyID != "" {
								btn.Disabled(true)
							}
							btn.OnClick(func() {
								a.quickConnectAccount(context.Background(), accCopy.AccountID)
								a.notifyUI()
							})
						})
						if errMsg := d.inlineErr[accCopy.AccountID]; errMsg != "" {
							ui.Text(errMsg).Style(style.FontSize(11.5), style.TextColor(style.Palette.Danger))
						}
					})
				}
				if accCopy.LastError != "" {
					ui.Text(a.errString(accCopy.LastError)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Danger))
				}
			})
		}
	}

	ui.Divider()

	// Add / Edit account form
	formTitle := a.tr("Neues E-Mail-Konto hinzufügen", "Add New Email Account")
	if d.editingID != "" {
		formTitle = a.tr("Konto bearbeiten", "Edit Account")
	}
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
		ui.Text(formTitle).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
		if d.editingID != "" {
			ui.Button(a.tr("Neu", "New")).Key("dir-new").OnClick(func() {
				a.resetDirectAccountForm()
				a.notifyUI()
			})
		}
	})

	formFieldRow := func(label string, body func()) {
		if a.isPhone() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				if label != "" {
					ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				}
				body()
			})
			return
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(label).Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted))
			body()
		})
	}
	fieldGrow := func(el ui.Element) {
		if a.isPhone() {
			el.Style(style.Width(style.Fill))
		} else {
			el.Style(style.Grow(1))
		}
	}

	formFieldRow(a.tr("E-Mail-Adresse", "Email Address"), func() {
		emailIn := a.textInput(&d.accEmail, func(v string) {
			a.onDirectEmailChanged(v)
		}).Placeholder(a.tr("name@beispiel.de", "name@example.com"))
		fieldGrow(emailIn.Key("dir-email"))
	})
	if d.autodiscoverBusy || d.autodiscoverNote != "" {
		formFieldRow("", func() {
			ui.Row().Key("dir-autodisc-note").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				if d.autodiscoverBusy {
					ui.Spinner()
				}
				clr := style.Palette.TextMuted
				if !d.autodiscoverBusy && d.imapHost != "" {
					clr = style.Palette.Success
				}
				ui.Text(d.autodiscoverNote).Style(style.FontSize(11.5), style.TextColor(clr), style.Grow(1))
			})
		})
	}

	presets := config.MailProviderPresets()
	lang := a.uiLang()
	presetLabels := make([]string, len(presets))
	curPresetLbl := presets[0].LocalizedLabel(lang)
	for i, p := range presets {
		lbl := p.LocalizedLabel(lang)
		presetLabels[i] = lbl
		if d.presetID != "" && p.ID == d.presetID {
			curPresetLbl = lbl
		}
	}
	d.presetLabel = curPresetLbl
	formFieldRow(a.tr("Anbieter", "Provider"), func() {
		sel := a.selectValue(curPresetLbl, presetLabels, func(v string) {
			for _, p := range presets {
				if p.LocalizedLabel(lang) == v {
					d.presetUserOverridden = (p.ID != "auto")
					d.autodiscoverSeq++
					d.autodiscoverBusy = false
					d.autodiscoverNote = ""
					a.applyDirectPreset(p)
					if p.ID == "auto" && strings.TrimSpace(d.accEmail) != "" {
						d.autodiscoverDomain = ""
						a.onDirectEmailChanged(d.accEmail)
					}
					break
				}
			}
		}).Key("dir-preset")
		fieldGrow(sel)
	})

	formFieldRow(a.tr("Dein Name", "Your Name"), func() {
		fieldGrow(a.textInput(&d.accSender).Placeholder(a.tr("optional, erscheint als Absender", "optional, shown as sender")).Key("dir-sender"))
	})
	pwHint := a.tr("Passwort / App-Passwort", "Password / App password")
	if d.editingID != "" {
		pwHint = a.tr("leer lassen, um gespeichertes Passwort zu behalten", "leave empty to keep stored password")
	}
	if d.authType == "" {
		d.authType = "password"
	}
	if d.authType == "xoauth2" {
		if d.oauthProvider == "microsoft" {
			formFieldRow("", func() {
				ui.Column().Key("dir-ms-tip").Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(6), style.Gap(4),
					style.Background(withAlpha(style.Palette.Warning, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Warning, 0.45))).Children(func() {
					ui.Text(a.tr(
						"Outlook.com, Hotmail und Microsoft 365 erlauben kein normales Passwort für E-Mail-Programme.",
						"Outlook.com, Hotmail and Microsoft 365 do not accept your regular password in other mail apps.",
					)).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Warning))
					ui.Text(a.tr(
						"MailCove kann solche Konten nur über eine Browser-Anmeldung mit einer eigenen App-Registrierung (Client-ID) in Microsoft Entra ID verbinden — ohne diese ist Outlook-Mail derzeit leider nicht nutzbar. In Firmen richtet das meist die IT ein. Outlook-Kalender gehen auch ohne App-ID als Kalender-Abo (Tab „Kalender“).",
						"MailCove can only connect these accounts through a browser sign-in with your own app registration (Client ID) in Microsoft Entra ID — without one, Outlook mail is unfortunately not supported yet. In companies, IT usually sets this up. Outlook calendars also work without an app ID as a calendar subscription (“Calendar” tab).",
					)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				})
			})
		} else {
			gmailAppLbl := "Gmail (App Password)"
			if p, ok := config.PresetByID("gmail"); ok {
				gmailAppLbl = p.LocalizedLabel(lang)
			}
			formFieldRow("", func() {
				ui.Text(a.trf(
					"Erfordert eine eigene Desktop-App Client-ID (Google Cloud Console). Schneller für Gmail: Anbieter „%s“ wählen.",
					"Requires your own Desktop app Client ID (Google Cloud Console). Faster for Gmail: choose provider “%s”.",
					gmailAppLbl,
				)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			})
		}
		formFieldRow(a.tr("App-ID (Client-ID)", "App ID (Client ID)"), func() {
			fieldGrow(a.textInput(&d.oauthClientID).Placeholder("Client-ID (Google Cloud / Entra ID)").Key("dir-oauth-cid"))
		})
		if d.oauthProvider == "microsoft" {
			formFieldRow(a.tr("Organisation (Tenant)", "Organization (tenant)"), func() {
				fieldGrow(a.textInput(&d.oauthTenant).Placeholder("common").Key("dir-oauth-ten"))
			})
		} else {
			formFieldRow(a.tr("App-Geheimnis (optional)", "App secret (optional)"), func() {
				fieldGrow(a.textInput(&d.oauthClientSecret).Password(true).Placeholder(a.tr("optional (Google Desktop Client)", "optional (Google Desktop Client)")).Key("dir-oauth-sec"))
			})
		}
		formFieldRow("", func() {
			ui.Button(a.tr("Im Browser anmelden…", "Sign in via browser…")).Key("dir-oauth-go").OnClick(func() {
				if d.accBusy {
					return
				}
				acc, _, berr := a.buildDirectAccountFromForm()
				if berr != nil {
					d.accStatusMsg = a.errText(berr)
					d.accStatusErr = true
					a.notifyUI()
				} else if strings.TrimSpace(acc.OAuthClientID) == "" {
					d.accStatusMsg = a.tr("Bitte OAuth Client-ID angeben.", "Please enter OAuth Client ID.")
					d.accStatusErr = true
					a.notifyUI()
				} else {
					sec := strings.TrimSpace(d.oauthClientSecret)
					d.accBusy = true
					d.accStatusMsg = a.tr("Browser wird zur Anmeldung geöffnet…", "Opening browser to sign in…")
					d.accStatusErr = false
					a.notifyUI()
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
						defer cancel()
						saved, serr := a.opts.Direct.SaveAccount(ctx, acc, "")
						if serr != nil {
							a.emitUpdate(func() {
								a.direct.accBusy = false
								a.direct.accStatusMsg = a.errText(serr)
								a.direct.accStatusErr = true
							})
							return
						}
						_, oerr := a.opts.Direct.StartMailOAuth2(ctx, saved, sec)
						a.emitUpdate(func() {
							a.direct.accBusy = false
							a.direct.editingID = saved.ID
							a.direct.oauthClientSecret = ""
							if oerr != nil {
								a.direct.accStatusMsg = a.errText(oerr)
								a.direct.accStatusErr = true
							} else {
								a.direct.accStatusMsg = a.tr("Browser geöffnet — Anmeldung dort abschließen, danach startet der Sync automatisch.", "Browser opened — complete sign-in there, sync will start automatically.")
								a.direct.accStatusErr = false
							}
							a.reloadDirectState(context.Background())
						})
					}()
				}
			})
		})
	} else {
		formFieldRow(a.tr("Passwort", "Password"), func() {
			a.renderPasswordInput("dir-pw", &d.accPassword, &d.accPasswordShow, &d.accPasswordPaste, pwHint, a.isPhone())
		})
		if d.accPassword != "" && strings.TrimSpace(d.accPassword) != d.accPassword {
			formFieldRow("", func() {
				ui.Text(a.tr("Hinweis: Das Passwort beginnt oder endet mit einem Leerzeichen.", "Note: Password starts or ends with a space.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.Warning))
			})
		}
		a.renderDirectProviderTip(formFieldRow)
	}

	// Account Color swatch picker & Quiet Inbox toggle
	formFieldRow(a.tr("Kontofarbe", "Account Color"), func() {
		ui.Row().Key("dir-acc-color-row").Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
			autoSelected := config.NormalizeHexColor(d.accColor) == ""
			autoAttrs := []style.Attr{style.Radius(6), style.Align(style.Center), style.Justify(style.Center)}
			if a.isPhone() {
				autoAttrs = append(autoAttrs, style.MinHeight(44), style.Padding(8, 12))
			} else {
				autoAttrs = append(autoAttrs, style.Padding(3, 9))
			}
			if autoSelected {
				autoAttrs = append(autoAttrs, style.Background(withAlpha(style.Palette.Accent, 0.18)), style.BorderWidth(1), style.BorderColor(style.Palette.Accent), style.TextColor(style.Palette.Accent))
			}
			ui.Button(a.tr("Auto", "Auto")).Key("dir-acc-color-auto").Style(autoAttrs...).Tooltip(a.tr("Automatische Farbe aus der Palette", "Automatic color from palette")).OnClick(func() {
				d.accColor = ""
				a.notifyUI()
			})
			swSize := float32(20)
			if a.isPhone() {
				swSize = 26
			}
			for _, hex := range config.AccountColorPalette {
				pick := hex
				clr := hexColor(pick, style.Palette.Accent)
				selected := strings.EqualFold(config.NormalizeHexColor(d.accColor), pick)
				tapAttrs := []style.Attr{style.Align(style.Center), style.Justify(style.Center), style.Radius(999), style.NoShrink(true)}
				if a.isPhone() {
					tapAttrs = append(tapAttrs, style.MinWidth(44), style.MinHeight(44))
				} else {
					tapAttrs = append(tapAttrs, style.Padding(2))
				}
				swBtn := ui.ButtonBase().Key("dir-acc-color-"+pick).Style(tapAttrs...).Label(pick).Tooltip(pick)
				swBtn.Children(func() {
					dotAttrs := []style.Attr{style.Width(swSize), style.Height(swSize), style.Radius(swSize / 2), style.Background(clr)}
					if selected {
						dotAttrs = append(dotAttrs, style.BorderWidth(2.5), style.BorderColor(style.Palette.Text))
					}
					ui.Box().Style(dotAttrs...)
				})
				swBtn.OnClick(func() {
					d.accColor = pick
					a.notifyUI()
				})
			}
		})
	})

	formFieldRow("", func() {
		if a.isPhone() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				a.checkbox(&d.accQuiet, a.tr("Leises Postfach", "Quiet inbox")).Key("dir-acc-quiet").Style(style.MinHeight(44))
				ui.Text(a.tr("Keine Benachrichtigungen & kein Ungelesen-Zähler", "No notifications or unread badge count")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			})
		} else {
			a.checkbox(&d.accQuiet, a.tr("Leises Postfach (keine Benachrichtigungen & kein Zähler)", "Quiet inbox (no notifications or unread badge)")).Key("dir-acc-quiet")
		}
	})

	// Collapsible advanced settings (server/ports, username, aliases, auth method, signatures, sync limit).
	advOpen := d.accShowAdvanced || (d.presetID == "custom" && strings.TrimSpace(d.imapHost) == "")
	advLabel := a.tr("▸ Erweiterte Einstellungen (Server, Signatur, Aliase…)", "▸ Advanced settings (servers, signature, aliases…)")
	if advOpen {
		advLabel = a.tr("▾ Erweiterte Einstellungen ausblenden", "▾ Hide advanced settings")
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Padding(4, 0, 2, 0)).Children(func() {
		// MinWidth(0)/Shrink let the label end in "…" instead of overflowing a narrow (phone)
		// window when the platform font is wider than the macOS one.
		ui.Button(advLabel).Key("dir-adv-toggle").Style(style.Padding(4, 10), style.MinWidth(0), style.Shrink(1)).OnClick(func() {
			d.accShowAdvanced = !advOpen
			a.notifyUI()
		})
		if !advOpen && strings.TrimSpace(d.imapHost) != "" {
			summary := fmt.Sprintf("%s:%s · %s:%s", strings.TrimSpace(d.imapHost), strings.TrimSpace(d.imapPort), strings.TrimSpace(d.smtpHost), strings.TrimSpace(d.smtpPort))
			ui.Text(summary).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1))
		}
	})

	if advOpen {
		formFieldRow(a.tr("Kontoname", "Account Name"), func() {
			fieldGrow(a.textInput(&d.accName).Placeholder(a.tr("optional, z. B. Privat", "optional, e.g. Work")).Key("dir-name"))
		})
		formFieldRow(a.tr("Benutzername", "Username"), func() {
			fieldGrow(a.textInput(&d.accUser).Placeholder(a.tr("leer = E-Mail-Adresse", "empty = email address")).Key("dir-user"))
		})
		a.renderDirectAliasRows(formFieldRow)
		pwAuthLbl := a.tr("Passwort", "Password")
		oauthAuthLbl := a.tr("Browser-Anmeldung (OAuth2)", "Browser sign-in (OAuth2)")
		authLabels := []string{pwAuthLbl, oauthAuthLbl}
		curAuthLbl := pwAuthLbl
		if d.authType == "xoauth2" {
			curAuthLbl = oauthAuthLbl
		}
		formFieldRow(a.tr("Anmeldung", "Sign-in method"), func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				a.selectValue(curAuthLbl, authLabels, func(v string) {
					if v == oauthAuthLbl {
						d.authType = "xoauth2"
					} else {
						d.authType = "password"
					}
				}).Key("dir-auth").Style(style.Width(200))
				if d.authType == "xoauth2" {
					provLabels := []string{"Google", "Microsoft"}
					curProv := "Google"
					if strings.EqualFold(d.oauthProvider, "microsoft") {
						curProv = "Microsoft"
					} else if d.oauthProvider == "" {
						d.oauthProvider = "google"
					}
					a.selectValue(curProv, provLabels, func(v string) {
						d.oauthProvider = strings.ToLower(v)
					}).Key("dir-oauth-prov").Style(style.Width(130))
				}
			})
		})

		tlsLabels := []string{"SSL/TLS", "STARTTLS"}
		tlsDisplay := func(raw string) string {
			if strings.EqualFold(raw, "starttls") {
				return "STARTTLS"
			}
			return "SSL/TLS"
		}
		tlsFromDisplay := func(lbl string) string {
			if lbl == "STARTTLS" {
				return "starttls"
			}
			return "tls"
		}
		formFieldRow(a.tr("Posteingang (IMAP)", "Incoming (IMAP)"), func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				a.textInput(&d.imapHost).Placeholder("imap.example.com").Key("dir-imap-h").Style(style.Grow(1), style.MinWidth(140))
				a.textInput(&d.imapPort).Placeholder("993").Key("dir-imap-p").Style(style.Width(68))
				a.selectValue(tlsDisplay(d.imapTLS), tlsLabels, func(v string) {
					d.imapTLS = tlsFromDisplay(v)
				}).Key("dir-imap-t").Style(style.Width(110))
			})
		})
		formFieldRow(a.tr("Postausgang (SMTP)", "Outgoing (SMTP)"), func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				a.textInput(&d.smtpHost).Placeholder("smtp.example.com").Key("dir-smtp-h").Style(style.Grow(1), style.MinWidth(140))
				a.textInput(&d.smtpPort).Placeholder("465").Key("dir-smtp-p").Style(style.Width(68))
				a.selectValue(tlsDisplay(d.smtpTLS), tlsLabels, func(v string) {
					d.smtpTLS = tlsFromDisplay(v)
				}).Key("dir-smtp-t").Style(style.Width(110))
			})
		})
		if a.isPhone() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				ui.Text(a.tr("Signatur (Text)", "Signature (plain text)")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				a.textArea(&d.accSignature).Placeholder(a.tr("optional, wird automatisch an neue Mails angehängt…", "optional, automatically appended to new emails…")).Key("dir-sig").Style(style.Width(style.Fill), style.Height(64))
				ui.Text(a.tr("HTML-Signatur (optional)", "HTML signature (optional)")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				a.textArea(&d.accSignatureHTML).Placeholder(a.tr("leer = automatisch aus Text-Signatur formatiert; sonst eigenes HTML…", "empty = auto-styled from plain signature; else custom HTML…")).Key("dir-sig-html").Style(style.Width(style.Fill), style.Height(64))
				ui.Text(a.tr("Signatur-Position bei Antworten", "Signature position in replies")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				a.segmented(&d.accSigPos, a.tr("Über Zitat", "Above quote"), a.tr("Unter Zitat", "Below quote")).Key("dir-sig-pos")
			})
		} else {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
				ui.Text(a.tr("Signatur (Text)", "Signature (plain)")).Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted), style.Padding(6, 0, 0, 0))
				a.textArea(&d.accSignature).Placeholder(a.tr("optional, wird automatisch an neue Mails angehängt…", "optional, automatically appended to new emails…")).Key("dir-sig").Style(style.Grow(1), style.Height(64))
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
				ui.Column().Style(style.Width(135), style.Gap(4), style.Padding(4, 0, 0, 0)).Children(func() {
					ui.Text(a.tr("HTML-Signatur", "HTML signature")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					if strings.TrimSpace(d.accSignature) != "" {
						ui.Button(a.tr("Aus Text erzeugen", "Generate from text")).Key("dir-sig-gen").Style(style.Padding(2, 6)).OnClick(func() {
							d.accSignatureHTML = composeSignatureBlockHTML(stripSignatureDelim(d.accSignature))
							a.notifyUI()
						})
					}
				})
				a.textArea(&d.accSignatureHTML).Placeholder(a.tr("optional (leer = wird automatisch aus Text-Signatur hübsch formatiert; oder eigenes HTML z. B. <p><b>Name</b></p>)", "optional (empty = auto-styled from plain signature; or custom HTML e.g. <p><b>Name</b></p>)")).Key("dir-sig-html").Style(style.Grow(1), style.Height(64))
			})
			formFieldRow(a.tr("Signatur-Position", "Signature position"), func() {
				a.segmented(&d.accSigPos, a.tr("Über Zitat (Standard)", "Above quote (default)"), a.tr("Unter Zitat (ganz unten)", "Below quote (bottom)")).Key("dir-sig-pos")
			})
		}

		formFieldRow(a.tr("Immer BCC an", "Always BCC to"), func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				a.textInput(&d.accAlwaysBCC).Placeholder(a.tr("optional, z. B. archiv@firma.de", "optional, e.g. archive@company.com")).Key("dir-always-bcc").Style(style.Width(style.Fill))
				ui.Text(a.tr("Steht bei jeder neuen Mail dieses Kontos im BCC-Feld und lässt sich dort entfernen.", "Fills the BCC field of every new email from this account; you can remove it there.")).
					Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			})
		})
		if a.cfg.Features.Assistant {
			formFieldRow(a.tr("KI-Anweisungen", "AI instructions"), func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					a.textArea(&d.accAIInstructions).Placeholder(a.tr("z. B. Sieze immer, kurze Sätze, Gruß „Viele Grüße, Kim“", "e.g. Keep it formal, short sentences, sign off with “Best, Kim”")).Key("dir-ai-instr").Style(style.Width(style.Fill), style.Height(64))
					ui.Text(a.tr("Gelten für dieses Konto statt der allgemeinen KI-Anweisungen (leer = allgemeine).", "Used for this account instead of the general AI instructions (empty = general ones).")).
						Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				})
			})
		}

		formFieldRow(a.tr("Mails pro Ordner synchronisieren", "Emails synced per folder"), func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				a.textInput(&d.accSyncLimit).Placeholder(strconv.Itoa(config.DefaultSyncLimit)).Key("dir-sync-limit").Style(style.Width(90))
				ui.Text(a.tr(
					fmt.Sprintf("Neueste Mails, die jeder Abgleich prüft (%d–%d, leer = %d). Gilt für den Posteingang; andere Ordner höchstens 200. Ältere Mails werden nach und nach nachgeladen.", config.MinSyncLimit, config.MaxSyncLimit, config.DefaultSyncLimit),
					fmt.Sprintf("Newest emails every sync checks (%d–%d, empty = %d). Applies to the inbox; other folders at most 200. Older emails are loaded gradually.", config.MinSyncLimit, config.MaxSyncLimit, config.DefaultSyncLimit))).
					Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			})
		})
		if len(d.trustedCertFPs) > 0 {
			formFieldRow(a.tr("Vertraute TLS-Zertifikate", "Trusted TLS certificates"), func() {
				ui.Column().Key("dir-trusted-certs").Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					for _, fp := range d.trustedCertFPs {
						fpCopy := fp
						formatted := config.FormatCertFingerprint(fpCopy)
						shortKey := fpCopy
						if len(shortKey) > 12 {
							shortKey = shortKey[:12]
						}
						ui.Row().Key("dir-cert-row-"+shortKey).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Padding(4, 8), style.Radius(6), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(func() {
							ui.Text("SHA-256: "+formatted).Style(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0))
							rmBtn := ui.Button(a.tr("Entfernen", "Remove")).Key("dir-cert-rm-" + shortKey)
							if a.isPhone() {
								rmBtn.Style(style.MinHeight(44), style.Padding(8, 12))
							} else {
								rmBtn.Style(style.Padding(2, 8))
							}
							rmBtn.OnClick(func() {
								next := make([]string, 0, len(d.trustedCertFPs))
								for _, existing := range d.trustedCertFPs {
									if existing != fpCopy {
										next = append(next, existing)
									}
								}
								d.trustedCertFPs = next
								a.notifyUI()
							})
						})
					}
				})
			})
		}
		if d.editingID != "" {
			formFieldRow("", func() {
				a.checkbox(&d.accEnabled, a.tr("Dieses Konto synchronisieren", "Sync this account")).Key("dir-acc-enabled")
			})
			if !d.accEnabled {
				formFieldRow("", func() {
					ui.Text(a.tr("Pausiert: keine Abrufe mehr, bereits geladene Mails bleiben sichtbar.", "Paused: no more fetching, emails already loaded stay visible.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				})
			}
		}
	}

	if d.accStatusMsg != "" {
		clr := style.Palette.Success
		if d.accStatusErr {
			clr = style.Palette.Danger
		}
		ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(withAlpha(clr, 0.14)), style.BorderWidth(1), style.BorderColor(withAlpha(clr, 0.4))).Children(func() {
			ui.Text(d.accStatusMsg).Style(style.FontSize(12), style.TextColor(clr))
		})
	}

	if len(d.pendingUntrustedCerts) > 0 && d.pendingCertTarget != "" && d.pendingCertTarget != d.certTargetKey() {
		d.clearPendingCerts()
	}
	if len(d.pendingUntrustedCerts) > 0 {
		ui.Column().Key("dir-cert-trust-card").Style(
			style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Gap(6),
			style.Background(withAlpha(style.Palette.Warning, 0.12)),
			style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Warning, 0.5)),
		).Children(func() {
			ui.Text(a.tr(
				"Nicht vertrauenswürdiges TLS-Zertifikat erkannt",
				"Untrusted TLS certificate detected",
			)).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Warning))
			ui.Text(a.tr(
				"Der Server verwendet ein selbstsigniertes oder unbekanntes Zertifikat (z. B. Proton Mail Bridge oder ein eigener Mailserver). Prüfe den Fingerabdruck, bevor du diesem Zertifikat für dieses Konto dauerhaft vertraust:",
				"This server uses a self-signed or unrecognized certificate (e.g. Proton Mail Bridge or a self-hosted mail server). Verify the fingerprint before trusting this certificate for this account:",
			)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			for idx, cert := range d.pendingUntrustedCerts {
				endpoint := cert.Host
				if cert.Port > 0 {
					endpoint = fmt.Sprintf("%s:%d", cert.Host, cert.Port)
				}
				header := fmt.Sprintf("%s · %s", cert.Service, endpoint)
				if cert.SelfSigned {
					header += a.tr(" (selbstsigniert)", " (self-signed)")
				}
				meta := ""
				if cert.Subject != "" {
					meta = a.tr("Inhaber: ", "Subject: ") + cert.Subject
				}
				if cert.Issuer != "" && cert.Issuer != cert.Subject {
					if meta != "" {
						meta += " · "
					}
					meta += a.tr("Aussteller: ", "Issuer: ") + cert.Issuer
				}
				if !cert.NotAfter.IsZero() {
					if meta != "" {
						meta += " · "
					}
					meta += a.trf("Gültig bis %s", "Valid until %s", cert.NotAfter.Local().Format("2006-01-02"))
					if time.Now().After(cert.NotAfter) {
						meta += a.tr(" (abgelaufen!)", " (expired!)")
					}
				}
				ui.Column().Key(fmt.Sprintf("dir-cert-info-%d", idx)).Style(
					style.Width(style.Fill), style.Padding(6, 8), style.Radius(6), style.Gap(2),
					style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border),
				).Children(func() {
					ui.Text(header).Style(style.FontSize(11.5), style.FontWeight(style.Bold))
					if meta != "" {
						ui.Text(meta).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
					}
					ui.Text("SHA-256: "+config.FormatCertFingerprint(cert.Fingerprint)).Style(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted))
				})
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				var trustLbl string
				if d.pendingCertFromSave {
					if len(d.pendingUntrustedCerts) > 1 {
						trustLbl = a.tr("Zertifikate vertrauen & speichern", "Trust certificates & save")
					} else {
						trustLbl = a.tr("Zertifikat vertrauen & speichern", "Trust certificate & save")
					}
				} else {
					if len(d.pendingUntrustedCerts) > 1 {
						trustLbl = a.tr("Zertifikate vertrauen & erneut testen", "Trust certificates & re-test")
					} else {
						trustLbl = a.tr("Zertifikat vertrauen & erneut testen", "Trust certificate & re-test")
					}
				}
				trustBtn := ui.PrimaryButton(trustLbl).Key("dir-cert-trust-btn")
				if a.isPhone() {
					trustBtn.Style(style.MinHeight(44))
				}
				if d.accBusy || d.accTesting {
					trustBtn.Disabled(true)
				}
				trustBtn.OnClick(func() {
					defer a.notifyUI()
					a.trustPendingCerts(context.Background())
				})

				dismissBtn := ui.Button(a.tr("Abbrechen", "Dismiss")).Key("dir-cert-dismiss-btn")
				if a.isPhone() {
					dismissBtn.Style(style.MinHeight(44))
				}
				dismissBtn.OnClick(func() {
					d.pendingUntrustedCerts = nil
					d.pendingCertFromSave = false
					a.notifyUI()
				})
			})
		})
	}

	// On a phone the buttons wrap onto a second line instead of running past the window edge.
	phone := a.isPhone()
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Justify(style.End), style.Wrap(phone)).Children(func() {
		if !phone {
			ui.Spacer()
		}
		testLbl := a.tr("Verbindung testen", "Test Connection")
		if d.accTesting {
			testLbl = a.tr("Teste…", "Testing…")
		}
		testBtn := ui.Button(testLbl).Key("dir-test")
		if d.accTesting || d.accBusy {
			testBtn.Disabled(true)
		}
		testBtn.OnClick(func() {
			defer a.notifyUI()
			if !d.accTesting && !d.accBusy {
				a.testDirectAccountForm(context.Background())
			}
		})

		if d.accSaveAnywayReady && !d.accBusy && !d.accTesting {
			ui.Button(a.tr("Trotzdem speichern", "Save anyway")).Key("dir-save-anyway").OnClick(func() {
				defer a.notifyUI()
				a.saveDirectAccountForm(context.Background(), true)
			})
		}

		saveLbl := a.tr("Speichern & synchronisieren", "Save & Sync")
		if d.accBusy {
			saveLbl = a.tr("Speichere…", "Saving…")
		}
		saveBtn := ui.PrimaryButton(saveLbl).Key("dir-save")
		if d.accBusy || d.accTesting {
			saveBtn.Disabled(true)
		}
		saveBtn.OnClick(func() {
			defer a.notifyUI()
			if !d.accBusy && !d.accTesting {
				a.saveDirectAccountForm(context.Background(), false)
			}
		})
	})
}

// renderDirectProviderTip displays inline, provider-specific bilingual setup hints (e.g. App Passwords
// for Gmail/iCloud/Yahoo/Fastmail, IMAP activation in GMX/WEB.DE webmail, T-Online email password).
func (a *App) renderDirectProviderTip(formFieldRow func(string, func())) {
	d := &a.direct
	host := strings.ToLower(strings.TrimSpace(d.imapHost))
	id := d.presetID
	var tip, btnLabel, btnURL string
	switch {
	case id == "gmail" || strings.Contains(host, "gmail.com"):
		tip = a.tr(
			"Google verlangt ein 16-stelliges App-Passwort (Bestätigung in zwei Schritten nötig, nicht das normale Login-Passwort).",
			"Google requires a 16-character App Password (2-Step Verification needed, not your regular login password).",
		)
		btnLabel = a.tr("App-Passwort erstellen ↗", "Create App Password ↗")
		btnURL = "https://myaccount.google.com/apppasswords"
	case id == "icloud" || strings.Contains(host, "mail.me.com"):
		tip = a.tr(
			"iCloud verlangt ein anwendungsspezifisches Passwort aus deinem Apple Account (Anmeldung & Sicherheit → Anwendungsspezifische Passwörter).",
			"iCloud requires an app-specific password from your Apple Account (Sign-In and Security → App-Specific Passwords).",
		)
		btnLabel = a.tr("Apple Account öffnen ↗", "Open Apple Account ↗")
		btnURL = "https://account.apple.com/"
	case id == "gmx" || strings.Contains(host, "gmx.net"):
		tip = a.tr(
			"Tipp für GMX: Aktiviere im GMX-Webmail einmalig „Einstellungen → POP3/IMAP Abruf → Zugriff erlauben“, sonst lehnt der Server die Anmeldung ab.",
			"Tip for GMX: enable IMAP once in GMX webmail under “Settings → POP3/IMAP → Allow access”, otherwise sign-in is rejected.",
		)
	case id == "webde" || strings.Contains(host, "web.de"):
		tip = a.tr(
			"Tipp für WEB.DE: Aktiviere im WEB.DE-Webmail einmalig „Einstellungen → POP3/IMAP Abruf → Zugriff erlauben“, sonst lehnt der Server die Anmeldung ab.",
			"Tip for WEB.DE: enable IMAP once in WEB.DE webmail under “Settings → POP3/IMAP → Allow access”, otherwise sign-in is rejected.",
		)
	case id == "tonline" || strings.Contains(host, "t-online.de"):
		tip = a.tr(
			"Tipp für T-Online: Verwende das separate „Passwort für E-Mail-Programme“ aus dem Telekom-E-Mail-Center (nicht das Telekom-Login-Passwort).",
			"Tip for T-Online: use your dedicated email-app password from the Telekom Mail Center (different from your Telekom login password).",
		)
	case id == "yahoo" || strings.Contains(host, "mail.yahoo.com"):
		tip = a.tr(
			"Yahoo verlangt ein App-Passwort (Yahoo-Kontosicherheit → App-Passwort generieren).",
			"Yahoo requires an App Password (Yahoo Account Security → Generate app password).",
		)
	case id == "fastmail" || strings.Contains(host, "fastmail.com"):
		tip = a.tr(
			"Fastmail verlangt ein App-Passwort (Fastmail Einstellungen → Datenschutz & Sicherheit → Integrationen).",
			"Fastmail requires an App Password (Fastmail Settings → Privacy & Security → Integrations).",
		)
	case id == "proton-bridge" || (host == "127.0.0.1" && strings.TrimSpace(d.imapPort) == "1143"):
		tip = a.tr(
			"Proton Mail Bridge muss lokal laufen. Verwende das Bridge-Passwort aus der Proton Mail Bridge App (nicht dein Proton-Login-Passwort). Das selbstsignierte Bridge-Zertifikat kannst du beim Verbindungstest direkt hier vertrauen.",
			"Proton Mail Bridge must be running locally. Use the Bridge password from the Proton Mail Bridge app (not your Proton login password). You can trust the self-signed Bridge certificate directly when testing the connection.",
		)
		btnLabel = a.tr("Proton Bridge öffnen ↗", "Get Proton Bridge ↗")
		btnURL = "https://proton.me/mail/bridge"
	}
	if tip == "" {
		return
	}
	formFieldRow("", func() {
		ui.Row().Key("dir-provider-tip").Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
			ui.Text(tip).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1))
			if btnLabel != "" && btnURL != "" {
				ui.Button(btnLabel).Key("dir-provider-tip-btn").Style(style.Padding(3, 8)).OnClick(func() {
					_ = openExternalURL(btnURL)
				})
			}
		})
	})
}

// googleCloudSetupLinks are the Google Cloud Console pages needed to create the
// Desktop-App OAuth client for Google Calendar (+ contacts) sync.
func googleCloudSetupLinks(a *App) []ExtractedLink {
	return []ExtractedLink{
		{URL: "https://console.cloud.google.com/", Label: a.tr("Google Cloud Console ↗", "Google Cloud Console ↗")},
		{URL: "https://console.cloud.google.com/apis/library/calendar-json.googleapis.com", Label: a.tr("1. Calendar API aktivieren ↗", "1. Enable Calendar API ↗")},
		{URL: "https://console.cloud.google.com/apis/library/people.googleapis.com", Label: a.tr("2. People API (Kontakte) ↗", "2. People API (contacts) ↗")},
		{URL: "https://console.cloud.google.com/auth/clients", Label: a.tr("3. OAuth-Client (Desktop-App) ↗", "3. OAuth client (Desktop app) ↗")},
	}
}

// renderDirectAliasRows edits the sender aliases of the account form: name, address and an
// optional per-alias signature (compose uses it instead of the account signature).
func (a *App) renderDirectAliasRows(formFieldRow func(string, func())) {
	d := &a.direct
	formFieldRow(a.tr("Aliase", "Aliases"), func() {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.Gap(6)).Children(func() {
			for i := range d.accAliasRows {
				idx := i
				row := &d.accAliasRows[idx]
				key := fmt.Sprintf("dir-alias-%d", idx)
				ui.Column().Key(key).Style(style.Width(style.Fill), style.Padding(8, 8), style.Radius(6), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
						name := a.textInput(&row.name).Placeholder(a.tr("Name (optional)", "Name (optional)"))
						name.Key(key + "-name")
						email := a.textInput(&row.email).Placeholder(a.tr("alias@beispiel.de", "alias@example.com"))
						email.Key(key + "-email")
						if a.isPhone() {
							name.Style(style.Width(style.Fill))
							email.Style(style.Grow(1), style.MinWidth(0))
						} else {
							name.Style(style.Width(150))
							email.Style(style.Grow(1), style.MinWidth(140))
						}
						iconBtn(key+"-rm", iconTrash, a.tr("Alias entfernen", "Remove alias"), style.Palette.Danger, false).OnClick(func() {
							if idx < len(d.accAliasRows) {
								d.accAliasRows = append(d.accAliasRows[:idx], d.accAliasRows[idx+1:]...)
								a.notifyUI()
							}
						})
					})
					a.textArea(&row.signature).
						Placeholder(a.tr("Signatur für diesen Alias (leer = Konto-Signatur)", "Signature for this alias (empty = account signature)")).Key(key+"-sig").
						Style(style.Width(style.Fill), style.Height(48))
				})
			}
			ui.Button(a.tr("+ Alias hinzufügen", "+ Add alias")).Key("dir-alias-add").Style(style.Padding(3, 8)).OnClick(func() {
				d.accAliasRows = append(d.accAliasRows, aliasRow{})
				a.notifyUI()
			})
		})
	})
}
