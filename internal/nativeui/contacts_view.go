package nativeui

import (
	"context"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/androidpim"
	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

type contactsUI struct {
	loaded     bool
	loading    bool
	searchSeq  int
	query      string
	lastQuery  string
	list       []backend.ContactRecord
	split      float32
	selectedID string

	// Editor form fields
	editingNew  bool
	editBookID  string
	editDisplay string
	editFirst   string
	editLast    string
	editEmail   string
	editEmail2  string
	editPhone   string
	editMobile  string
	editCompany string
	editTitle   string
	editWebsite string
	editAddress string
	editNotes   string
	busy        bool

	// Unsaved-changes guard (like compose/events): baseline is the form as opened; leaving a
	// changed form (other contact, new contact, phone back) asks Save / Discard / Keep editing
	// and runs pendingLeave only after Save succeeded or Discard.
	baseline       string
	leaveAsk       bool
	leaveAfterSave bool
	pendingLeave   func()

	// vCard (.vcf) bar & Google Contacts sync
	vcfOpen   bool
	vcfPath   string
	syncBusy  bool
	statusMsg string
	statusErr bool
	delArmID  string
	delArmAt  time.Time

	// AI completion from mail signatures: the fields it filled are marked until saved.
	aiBusyID string
	aiSeq    uint64
	aiFilled map[string]bool

	// Merging contacts with the same name.
	dupOpen    bool
	dupLoading bool
	dupGroups  [][]backend.ContactRecord
	dupIdx     int
	dupMerge   *contactMerge
}

// contactHeroKey is what the contact detail header shows of the fields being edited.
type contactHeroKey struct {
	display, first, last, email, email2, company string
}

// LoadContacts fetches contacts matching the current search query (UI thread).
func (a *App) LoadContacts(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	q := strings.TrimSpace(a.contacts.query)
	a.contacts.lastQuery = q
	a.contacts.loading = true
	a.contacts.searchSeq++
	if androidpim.Default().Supported() && !a.direct.androidPIM.Supported {
		a.readAndroidPIMStatus(ctx)
	}
	seq := a.contacts.searchSeq
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		recs, err := dc.ListContacts(c, q)
		a.emitUpdate(func() {
			if seq != a.contacts.searchSeq {
				return
			}
			a.contacts.loading = false
			a.contacts.loaded = true
			if err != nil {
				a.contacts.statusMsg = a.tr("Kontakte konnten nicht geladen werden: ", "Could not load contacts: ") + a.errText(err)
				a.contacts.statusErr = true
				return
			}
			a.contacts.list = recs
			// Keep currently edited contact synced unless creating a new one.
			if !a.contacts.editingNew && a.contacts.selectedID != "" {
				found := false
				for _, r := range recs {
					if r.ID == a.contacts.selectedID {
						found = true
						break
					}
				}
				if !found {
					a.contacts.selectedID = ""
				}
			}
		})
	}()
}

func (a *App) selectContact(rec backend.ContactRecord) {
	ct := &a.contacts
	ct.editingNew = false
	ct.dupOpen = false
	ct.aiFilled = nil
	ct.selectedID = rec.ID
	ct.editBookID = rec.AddressBookID
	ct.editDisplay = rec.DisplayName
	ct.editFirst = rec.FirstName
	ct.editLast = rec.LastName
	ct.editEmail = rec.Email
	ct.editEmail2 = rec.SecondEmail
	ct.editPhone = rec.Phone
	ct.editMobile = rec.Mobile
	ct.editCompany = rec.Company
	ct.editTitle = rec.JobTitle
	ct.editWebsite = rec.Website
	ct.editAddress = rec.Address
	ct.editNotes = rec.Notes
	ct.statusMsg = ""
	ct.statusErr = false
	a.resetContactBaseline()
	a.notifyUI()
}

func (a *App) startNewContact() {
	ct := &a.contacts
	ct.editingNew = true
	ct.dupOpen = false
	ct.aiFilled = nil
	ct.selectedID = ""
	ct.editBookID = mailengine.LocalAddressBookID
	ct.editDisplay = ""
	ct.editFirst = ""
	ct.editLast = ""
	ct.editEmail = ""
	ct.editEmail2 = ""
	ct.editPhone = ""
	ct.editMobile = ""
	ct.editCompany = ""
	ct.editTitle = ""
	ct.editWebsite = ""
	ct.editAddress = ""
	ct.editNotes = ""
	ct.statusMsg = ""
	ct.statusErr = false
	a.resetContactBaseline()
	a.notifyUI()
}

// contactSnapshot fingerprints the contact form (all edited fields and the address book).
func (a *App) contactSnapshot() string {
	ct := &a.contacts
	return strings.Join([]string{ct.editBookID, ct.editDisplay, ct.editFirst, ct.editLast, ct.editEmail, ct.editEmail2,
		ct.editPhone, ct.editMobile, ct.editCompany, ct.editTitle, ct.editWebsite, ct.editAddress, ct.editNotes}, "\x01")
}

// resetContactBaseline marks the form as unchanged and closes a pending leave question.
func (a *App) resetContactBaseline() {
	ct := &a.contacts
	ct.baseline = a.contactSnapshot()
	ct.leaveAsk, ct.leaveAfterSave, ct.pendingLeave = false, false, nil
}

// contactIsDirty reports whether the open contact form holds unsaved edits (typed or filled
// by "Complete with AI").
func (a *App) contactIsDirty() bool {
	ct := &a.contacts
	if !ct.editingNew && ct.selectedID == "" {
		return false
	}
	return a.contactSnapshot() != ct.baseline
}

// guardContactLeave runs leave at once when the form is unchanged; otherwise it keeps the form
// and asks Save / Discard / Keep editing, running leave only after Save or Discard. It
// reports whether leave ran.
func (a *App) guardContactLeave(leave func()) bool {
	if !a.contactIsDirty() {
		leave()
		return true
	}
	ct := &a.contacts
	ct.leaveAsk, ct.leaveAfterSave, ct.pendingLeave = true, false, leave
	return false
}

// discardContactEdits drops the unsaved edits and runs the waiting leave action.
func (a *App) discardContactEdits() {
	ct := &a.contacts
	pending := ct.pendingLeave
	ct.baseline = a.contactSnapshot()
	ct.leaveAsk, ct.leaveAfterSave, ct.pendingLeave = false, false, nil
	ct.aiFilled = nil
	if pending != nil {
		pending()
	}
}

// keepEditingContact closes the leave question and stays in the form.
func (a *App) keepEditingContact() {
	ct := &a.contacts
	ct.leaveAsk, ct.leaveAfterSave, ct.pendingLeave = false, false, nil
}

// closeContactDetail leaves the open contact (phone back), guarded against unsaved edits.
func (a *App) closeContactDetail() {
	ct := &a.contacts
	ct.dupOpen = false
	a.guardContactLeave(func() {
		ct.selectedID = ""
		ct.editingNew = false
		ct.aiFilled = nil
	})
}

// renderContactLeaveAsk is the Save / Discard / Keep editing row shown above a changed contact
// form when the user tries to leave it.
func (a *App) renderContactLeaveAsk() {
	ct := &a.contacts
	phone := phoneTouchTargets()
	ui.Column().Key("ct-leave-ask").Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(8), s.Background(withAlpha(s.Palette.Warning, 0.16)),
		s.BorderColor(withAlpha(s.Palette.Warning, 0.5)), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Text(a.tr("Ungespeicherte Änderungen an diesem Kontakt — speichern oder verwerfen?",
			"Unsaved changes to this contact — save or discard them?")).Style(s.FontSize(12.5), s.FontWeight(s.Bold))
		buttons := func() {
			saveLbl := a.tr("Speichern", "Save")
			if ct.busy {
				saveLbl = a.tr("Speichere…", "Saving…")
			}
			save := ui.PrimaryButton(saveLbl).Key("ct-ask-save").Style(tapStyle(s.Padding(5, 12))...)
			if ct.busy {
				save.Disabled(true)
			}
			save.OnClick(func() {
				defer a.notifyUI()
				if !ct.busy {
					ct.leaveAfterSave = true
					a.saveContactForm(context.Background())
				}
			})
			ui.Button(a.tr("Verwerfen", "Discard")).Key("ct-ask-discard").Style(tapStyle(s.Padding(5, 12))...).OnClick(func() {
				defer a.notifyUI()
				a.discardContactEdits()
			})
			ui.Button(a.tr("Weiter bearbeiten", "Keep editing")).Key("ct-ask-keep").Style(tapStyle(s.Padding(5, 12))...).OnClick(func() {
				defer a.notifyUI()
				a.keepEditingContact()
			})
		}
		if phone {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(buttons)
		} else {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(buttons)
		}
	})
}

func (a *App) saveContactForm(ctx context.Context) {
	dc := a.opts.Direct
	ct := &a.contacts
	if dc == nil || ct.busy {
		return
	}
	rec := backend.ContactRecord{
		ID:            ct.selectedID,
		AddressBookID: ct.editBookID,
		DisplayName:   strings.TrimSpace(ct.editDisplay),
		FirstName:     strings.TrimSpace(ct.editFirst),
		LastName:      strings.TrimSpace(ct.editLast),
		Email:         strings.TrimSpace(ct.editEmail),
		SecondEmail:   strings.TrimSpace(ct.editEmail2),
		Phone:         strings.TrimSpace(ct.editPhone),
		Mobile:        strings.TrimSpace(ct.editMobile),
		Company:       strings.TrimSpace(ct.editCompany),
		JobTitle:      strings.TrimSpace(ct.editTitle),
		Website:       strings.TrimSpace(ct.editWebsite),
		Address:       strings.TrimSpace(ct.editAddress),
		Notes:         strings.TrimSpace(ct.editNotes),
	}
	if rec.DisplayName == "" && rec.FirstName == "" && rec.LastName == "" && rec.Email == "" {
		ct.statusMsg = a.tr("Bitte mindestens Name oder E-Mail-Adresse eingeben.", "Please enter at least a name or email address.")
		ct.statusErr = true
		return
	}
	ct.busy = true
	ct.statusMsg = ""
	ct.statusErr = false
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		saved, err := dc.SaveContact(c, rec)
		a.emitUpdate(func() {
			a.contacts.busy = false
			if err != nil {
				a.contacts.statusMsg = a.tr("Kontakt nicht gespeichert: ", "Contact not saved: ") + a.errText(err)
				a.contacts.statusErr = true
				a.contacts.leaveAfterSave = false
				if code, _ := errorCode(err); code == "conflict" {
					a.LoadContacts(context.Background())
				}
				return
			}
			leave, pending := a.contacts.leaveAfterSave, a.contacts.pendingLeave
			a.selectContact(saved)
			a.toast(a.trf("Kontakt „%s“ gespeichert", "Saved contact “%s”", saved.DisplayName), "success")
			if leave && pending != nil {
				pending()
			}
			a.LoadContacts(context.Background())
		})
	}()
}

func (a *App) deleteSelectedContact(ctx context.Context) {
	dc := a.opts.Direct
	ct := &a.contacts
	if dc == nil || ct.busy || ct.selectedID == "" {
		return
	}
	id := ct.selectedID
	ct.busy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err := dc.DeleteContact(c, id)
		a.emitUpdate(func() {
			a.contacts.busy = false
			if err != nil {
				a.contacts.statusMsg = a.tr("Kontakt nicht gelöscht: ", "Contact not deleted: ") + a.errText(err)
				a.contacts.statusErr = true
				if code, _ := errorCode(err); code == "conflict" {
					a.LoadContacts(context.Background())
				}
				return
			}
			a.contacts.selectedID = ""
			a.contacts.editingNew = false
			a.toast(a.tr("Kontakt gelöscht", "Contact deleted"), "info")
			a.LoadContacts(context.Background())
		})
	}()
}

func (a *App) importContactsVCF(ctx context.Context) {
	dc := a.opts.Direct
	ct := &a.contacts
	if dc == nil || ct.syncBusy {
		return
	}
	p := strings.TrimSpace(ct.vcfPath)
	if p == "" {
		ct.statusMsg = a.tr("Bitte Pfad zu einer .vcf-Datei angeben (z. B. ~/Downloads/kontakte.vcf).", "Please enter path to a .vcf file (e.g. ~/Downloads/contacts.vcf).")
		ct.statusErr = true
		return
	}
	ct.syncBusy = true
	ct.statusMsg = ""
	ct.statusErr = false
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		n, err := dc.ImportVCFFile(c, p)
		a.emitUpdate(func() {
			a.contacts.syncBusy = false
			if err != nil {
				a.contacts.statusMsg = a.tr("vCard-Import fehlgeschlagen: ", "vCard import failed: ") + a.errText(err)
				a.contacts.statusErr = true
				return
			}
			a.contacts.vcfPath = ""
			a.contacts.statusMsg = a.trf("%d Kontakt(e) aus vCard importiert.", "Imported %d contact(s) from vCard.", n)
			a.contacts.statusErr = false
			a.toast(a.contacts.statusMsg, "success")
			a.LoadContacts(context.Background())
		})
	}()
}

func (a *App) exportContactsVCF(ctx context.Context) {
	dc := a.opts.Direct
	ct := &a.contacts
	if dc == nil || ct.syncBusy {
		return
	}
	p := strings.TrimSpace(ct.vcfPath)
	if p == "" {
		p = "~/Downloads/mailcove-kontakte.vcf"
	}
	ct.syncBusy = true
	ct.statusMsg = ""
	ct.statusErr = false
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		n, err := dc.ExportVCFFile(c, p)
		a.emitUpdate(func() {
			a.contacts.syncBusy = false
			if err != nil {
				a.contacts.statusMsg = a.tr("vCard-Export fehlgeschlagen: ", "vCard export failed: ") + a.errText(err)
				a.contacts.statusErr = true
				return
			}
			a.contacts.statusMsg = a.trf("%d Kontakt(e) nach %s exportiert.", "Exported %d contact(s) to %s.", n, p)
			a.contacts.statusErr = false
			a.toast(a.contacts.statusMsg, "success")
		})
	}()
}

func (a *App) syncGoogleContactsNow(ctx context.Context) {
	dc := a.opts.Direct
	ct := &a.contacts
	if dc == nil || ct.syncBusy {
		return
	}
	ct.syncBusy = true
	ct.statusMsg = a.tr("Synchronisiere Google Kontakte…", "Syncing Google Contacts…")
	ct.statusErr = false
	go func() {
		c, cancel := context.WithTimeout(ctx, 40*time.Second)
		defer cancel()
		n, err := dc.SyncGoogleContacts(c)
		a.emitUpdate(func() {
			a.contacts.syncBusy = false
			if err != nil {
				a.contacts.statusMsg = a.tr("Google-Kontakte: ", "Google Contacts: ") + a.errText(err)
				a.contacts.statusErr = true
				a.toast(a.contacts.statusMsg, "error")
				return
			}
			a.contacts.statusMsg = a.trf("%d Google-Kontakt(e) synchronisiert.", "Synced %d Google contact(s).", n)
			a.contacts.statusErr = false
			a.toast(a.contacts.statusMsg, "success")
			a.LoadContacts(context.Background())
		})
	}()
}

func (a *App) renderContactsWorkspace() {
	c := ui.Current()
	t := currentTheme(c)
	ct := &a.contacts
	if !ct.loaded && !ct.loading && a.isDirectMode() {
		a.LoadContacts(context.Background())
	}
	if ct.split <= 0 {
		ct.split = 320
	}

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		// Top header bar
		ui.Row().Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(10), s.Wrap(true), s.Align(s.Center), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Box().Style(s.Width(28), s.Height(28), s.Radius(8), s.Background(withAlpha(s.Palette.Accent, 0.14)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				ui.Icon(iconUsers).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Accent))
			})
			ui.Text(a.tr("Kontakte", "Contacts")).Style(s.FontSize(15), s.FontWeight(s.Bold), s.Grow(1))
			ui.Text(a.trf("%d Einträge", "%d entries", len(ct.list))).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
			iconLabelBtn("ct-new", iconUserPlus, a.tr("Neuer Kontakt", "New Contact"), true, a.tr("Neuen Kontakt anlegen", "Create new contact")).Style(tapStyle()...).OnClick(func() {
				defer a.notifyUI()
				a.guardContactLeave(a.startNewContact)
			})
			iconLabelBtn("ct-dup-open", iconUsers, a.tr("Duplikate", "Duplicates"), false, a.tr("Kontakte mit gleichem Namen vergleichen und zusammenführen", "Compare and merge contacts with the same name")).Style(tapStyle()...).OnClick(func() {
				defer a.notifyUI() // the panel opens with its loading hint, not only once the contacts are read
				a.openContactDuplicates(context.Background())
			})
			ui.Button(a.tr(".vcf Import/Export", ".vcf Import/Export")).Key("ct-vcf-tog").Style(tapStyle()...).OnClick(func() {
				ct.vcfOpen = !ct.vcfOpen
				a.notifyUI()
			})
			gSyncLbl := a.tr("Google Sync", "Google Sync")
			if ct.syncBusy {
				gSyncLbl = a.tr("Sync…", "Syncing…")
			}
			gBtn := iconLabelBtn("ct-gsync", iconRefresh, gSyncLbl, false, a.tr("Google Kontakte über Google-Konto synchronisieren", "Sync Google Contacts using your Google connection")).Style(tapStyle()...)
			if ct.syncBusy {
				gBtn.Disabled(true)
			}
			gBtn.OnClick(func() {
				if !ct.syncBusy {
					a.syncGoogleContactsNow(context.Background())
				}
			})
			if a.androidContactsNeedSetup() {
				iconLabelBtn("ct-asetup", iconUsers, a.tr("Android-Kontakte", "Android contacts"), false, a.tr("Kontakte dieses Geräts anzeigen (nur Lesen)", "Show the contacts of this device (read-only)")).Style(tapStyle()...).OnClick(func() {
					defer a.notifyUI()
					a.openAndroidContactsSetup()
				})
			} else if a.androidContactsOn() {
				aSyncLbl := a.tr("Android Sync", "Android Sync")
				if ct.syncBusy {
					aSyncLbl = a.tr("Sync…", "Syncing…")
				}
				aBtn := iconLabelBtn("ct-async", iconRefresh, aSyncLbl, false, a.tr("Android-Gerätekontakte aktualisieren (nur Lesen)", "Refresh Android device contacts (read-only)")).Style(tapStyle()...)
				if ct.syncBusy {
					aBtn.Disabled(true)
				}
				aBtn.OnClick(func() {
					if !ct.syncBusy {
						a.syncAndroidContactsNow(context.Background())
					}
				})
			}
		})

		// Optional collapsible vCard (.vcf) bar
		if ct.vcfOpen {
			ui.Row().Key("ct-vcf-bar").Style(s.Width(s.Fill), s.Padding(8, 14), s.Gap(8), s.Wrap(true), s.Align(s.Center), s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Text("vCard (.vcf):").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
				ui.Button(a.tr("Öffnen…", "Browse…")).Key("ct-vcf-browse").Style(tapStyle()...).OnClick(func() {
					defer a.notifyUI()
					if ct.syncBusy {
						return
					}
					a.pickFile(FilePickRequest{
						Mode:       "open",
						Title:      a.tr("vCard-Datei (.vcf) importieren", "Import vCard (.vcf) File"),
						FilterName: "vCard (.vcf)",
						Extensions: []string{"vcf"},
					}, func(paths []string) {
						if len(paths) > 0 {
							ct.vcfPath = paths[0]
							a.importContactsVCF(context.Background())
						}
					})
				})
				a.textInput(&ct.vcfPath).Placeholder("~/Downloads/kontakte.vcf").Key("ct-vcf-path").Style(s.Grow(1))
				impBtn := ui.Button(a.tr("Importieren", "Import")).Key("ct-vcf-imp").Style(tapStyle()...)
				expBtn := ui.Button(a.tr("Exportieren…", "Export…")).Key("ct-vcf-exp").Style(tapStyle()...)
				if ct.syncBusy {
					impBtn.Disabled(true)
					expBtn.Disabled(true)
				}
				impBtn.OnClick(func() {
					if !ct.syncBusy {
						a.importContactsVCF(context.Background())
					}
				})
				expBtn.OnClick(func() {
					defer a.notifyUI()
					if ct.syncBusy {
						return
					}
					if strings.TrimSpace(ct.vcfPath) != "" || a.onPickFile == nil {
						a.exportContactsVCF(context.Background())
					} else {
						a.pickFile(FilePickRequest{
							Mode:        "save",
							Title:       a.tr("Kontakte als vCard (.vcf) exportieren", "Export Contacts as vCard (.vcf)"),
							DefaultPath: "mailcove-kontakte.vcf",
							FilterName:  "vCard (.vcf)",
							Extensions:  []string{"vcf"},
						}, func(paths []string) {
							if len(paths) > 0 {
								ct.vcfPath = paths[0]
								a.exportContactsVCF(context.Background())
							}
						})
					}
				})
			})
		}

		if ct.statusMsg != "" {
			clr := s.Palette.Success
			if ct.statusErr {
				clr = s.Palette.Danger
			}
			ui.Row().Style(s.Width(s.Fill), s.Padding(6, 14), s.Gap(8), s.Align(s.Center), s.Background(withAlpha(clr, 0.12)), s.BorderColor(withAlpha(clr, 0.35)), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Text(ct.statusMsg).Style(s.FontSize(12), s.TextColor(clr), s.Grow(1))
				iconBtn("ct-status-x", iconX, a.tr("Schließen", "Close"), clr, false).Style(s.Padding(3, 5)).OnClick(func() {
					ct.statusMsg = ""
					a.notifyUI()
				})
			})
		}

		renderList := func() {
			// Left column: search & contact list
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(6), s.Align(s.Center), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
					sf := a.searchField(&ct.query, func(q string) {
						if strings.TrimSpace(q) != ct.lastQuery {
							a.LoadContacts(context.Background())
						}
					}).Placeholder(a.tr("Kontakte suchen…", "Search contacts…"))
					sf.OnSubmit(func() {
						defer a.notifyUI()
						a.LoadContacts(context.Background())
					})
					sf.Key("ct-search").Style(s.Grow(1))
				})

				if len(ct.list) == 0 {
					var extra func()
					if a.androidContactsNeedSetup() && strings.TrimSpace(ct.query) == "" {
						extra = func() {
							ui.Button(a.tr("Kontakte dieses Geräts anzeigen", "Show this device's contacts")).Key("ct-empty-asetup").Style(tapStyle()...).OnClick(func() {
								defer a.notifyUI()
								a.openAndroidContactsSetup()
							})
						}
					}
					emptyStateView(iconUsers,
						a.tr("Keine Kontakte gefunden", "No contacts found"),
						a.tr("Lege einen Kontakt an, importiere eine .vcf-Datei oder synchronisiere Google Kontakte.", "Create a contact, import a .vcf file, or sync Google Contacts."),
						extra,
					)
					return
				}

				// A virtual list: only the visible rows are built, so thousands of contacts stay fast.
				selAlpha := float32(0.15)
				if !t.Dark {
					selAlpha = 0.11
				}
				ctList := ui.List(ct.list, func(r backend.ContactRecord) string { return r.ID }, func(r backend.ContactRecord, lr ui.ListRow) {
					sel := !ct.editingNew && r.ID == ct.selectedID
					title := r.DisplayName
					if title == "" {
						title = r.Email
					}
					seed := r.Email
					if title != "" && r.Email != "" && title != r.Email {
						seed = title + " <" + r.Email + ">"
					} else if seed == "" {
						seed = title
					}
					row := ui.Row().Key("ct-row-"+r.ID).Style(s.Width(s.Fill), s.Padding(8, 8), s.Gap(10), s.Radius(7), s.Align(s.Center))
					if sel {
						row.Style(s.Background(withAlpha(s.Palette.Accent, selAlpha)))
					} else {
						row.Style(s.Hover(s.Background(s.Palette.SurfaceHover)))
					}
					row.Children(func() {
						barColor := s.Color{}
						if sel {
							barColor = s.Palette.Accent
						}
						ui.Box().Style(s.Width(3), s.Height(32), s.Radius(2), s.Background(barColor), s.NoShrink(true))
						a.renderSenderAvatar(seed, 32)
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
								txt := ui.Text(title).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
								if sel {
									txt.Style(s.FontWeight(s.Bold))
								} else {
									txt.Style(s.FontWeight(500))
								}
								if r.AddressBookID == mailengine.GoogleAddressBookID {
									miniTag("Google", s.Palette.Accent, withAlpha(s.Palette.Accent, 0.14))
								}
								if r.AddressBookID == mailengine.AndroidAddressBookID {
									miniTag("Android", s.Palette.TextMuted, withAlpha(s.Palette.TextMuted, 0.14))
								}
							})
							sub := r.Email
							if r.Company != "" {
								if sub != "" {
									sub += " · " + r.Company
								} else {
									sub = r.Company
								}
							}
							if sub != "" {
								ui.Text(sub).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
							}
						})
					})
					row.OnClick(func() {
						defer a.notifyUI()
						if r.ID == ct.selectedID && !ct.editingNew && !ct.dupOpen {
							return // already open: keep what is being typed
						}
						a.guardContactLeave(func() { a.selectContact(r) })
					})
				}).SelectionColor(withAlpha(s.Palette.Accent, selAlpha)).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(4, 6))
				ctIDs := make([]string, len(ct.list))
				for i, r := range ct.list {
					ctIDs[i] = r.ID
				}
				ctList.Key("ct-list")
				a.widgets.contactsListAnchor.bind(&a.widgets.contactsListScroll, ctList.Element, ctList.Valid, ctList.Visible, ctList.ScrollTo, ctIDs)
			})
		}

		if a.isPhone() {
			if ct.editingNew || ct.selectedID != "" || ct.dupOpen {
				ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Padding(6, 12), s.Gap(8), s.Align(s.Center), s.Background(s.Palette.Surface), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
						ui.Button("← " + a.tr("Alle Kontakte", "All Contacts")).Key("ct-ph-back").Style(tapStyle(s.Padding(4, 10))...).OnClick(func() {
							defer a.notifyUI()
							a.closeContactDetail()
						})
					})
					ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
						a.renderContactDetail()
					})
				})
			} else {
				ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(renderList)
			}
			return
		}

		ui.Split(a.splitSig(&ct.split), renderList, func() {
			// Right column: detail & editor
			a.renderContactDetail()
		}).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	})
}

func (a *App) renderContactDetail() {
	ct := &a.contacts
	if ct.dupOpen {
		a.renderContactDuplicates()
		return
	}
	if !ct.editingNew && ct.selectedID == "" {
		emptyStateView(iconUsers,
			a.tr("Kontakt auswählen oder neu anlegen", "Select or create a contact"),
			a.tr(
				"Tipp: Kontakte aus E-Mail-Signaturen lassen sich direkt beim Lesen einer Mail über „KI → Kontakte“ übernehmen. Alle gespeicherten Kontakte stehen automatisch als Autocomplete im Verfassen-Fenster bereit.",
				"Tip: Contacts from email footers can be imported right from any email via “AI → Contacts”. All saved contacts automatically appear as autocomplete suggestions when composing.",
			),
			func() {
				iconLabelBtn("ct-new-empty", iconUserPlus, a.tr("Neuer Kontakt", "New Contact"), true, "").Style(tapStyle()...).OnClick(func() {
					defer a.notifyUI()
					a.guardContactLeave(a.startNewContact)
				})
			},
		)
		return
	}

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		if ct.leaveAsk {
			a.renderContactLeaveAsk()
		}
		a.renderContactForm()
	})
}

// renderDeviceContact shows the open contact of the Android device: it is changed on the phone.
func (a *App) renderDeviceContact() {
	ct := &a.contacts
	for _, f := range [][2]string{
		{a.tr("E-Mail", "Email"), strings.Join(nonEmpty(ct.editEmail, ct.editEmail2), "\n")},
		{a.tr("Telefon / Mobil", "Phone / Mobile"), strings.Join(nonEmpty(ct.editPhone, ct.editMobile), "\n")},
		{a.tr("Firma / Position", "Company / Role"), strings.Join(nonEmpty(ct.editCompany, ct.editTitle), " · ")},
		{"Website", ct.editWebsite},
		{a.tr("Adresse", "Address"), ct.editAddress},
		{a.tr("Notizen", "Notes"), ct.editNotes},
	} {
		if strings.TrimSpace(f[1]) == "" {
			continue
		}
		ui.Column().Key("ct-dev-"+f[0]).Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			ui.Text(f[0]).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			ui.Text(f[1]).Style(s.FontSize(13)).Selectable()
		})
	}
	ui.Text(a.tr("Nur Lesen: Ändern kannst du diesen Kontakt in der Kontakte-App des Handys.", "Read-only: change this contact in the phone's contacts app.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
}

// renderContactForm is the scrollable contact editor of renderContactDetail.
func (a *App) renderContactForm() {
	ct := &a.contacts
	device := !ct.editingNew && ct.editBookID == mailengine.AndroidAddressBookID // read-only
	ui.ScrollView().Key("ct-detail-scroll").TrackScroll(ensureScroll(&a.widgets.contactsDetailScroll)).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(18), s.Gap(12)).Children(func() {
			// The header shows the name, email and company as they are typed: text fields do not bump
			// the revision, so it follows their signals (and reads the values from the key, as it may
			// re-render before a field's OnChange copied the text into ct).
			heroSigs := [...]*ui.Signal[string]{a.strSig(&ct.editDisplay), a.strSig(&ct.editFirst), a.strSig(&ct.editLast),
				a.strSig(&ct.editEmail), a.strSig(&ct.editEmail2), a.strSig(&ct.editCompany)}
			ui.DynamicOn(func() contactHeroKey {
				return contactHeroKey{display: heroSigs[0].Get(), first: heroSigs[1].Get(), last: heroSigs[2].Get(),
					email: heroSigs[3].Get(), email2: heroSigs[4].Get(), company: heroSigs[5].Get()}
			}, func(k contactHeroKey) {
				displayName := strings.TrimSpace(k.display)
				if displayName == "" {
					displayName = strings.TrimSpace(strings.TrimSpace(k.first) + " " + strings.TrimSpace(k.last))
				}
				heading := displayName
				if heading == "" {
					if ct.editingNew {
						heading = a.tr("Neuer Kontakt", "New Contact")
					} else {
						heading = strings.TrimSpace(k.email)
						if heading == "" {
							heading = a.tr("Kontakt bearbeiten", "Edit Contact")
						}
					}
				}
				var subParts []string
				if em := strings.TrimSpace(k.email); em != "" && em != heading {
					subParts = append(subParts, em)
				}
				if comp := strings.TrimSpace(k.company); comp != "" {
					subParts = append(subParts, comp)
				}
				heroSub := strings.Join(subParts, " · ")

				ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Wrap(true), s.Align(s.Center)).Children(func() {
					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(12), s.Align(s.Center)).Children(func() {
						seed := strings.TrimSpace(k.email)
						if displayName != "" && seed != "" {
							seed = displayName + " <" + seed + ">"
						} else if seed == "" {
							seed = displayName
						}
						if ct.editingNew && seed == "" {
							ui.Box().Style(s.Width(44), s.Height(44), s.Radius(22), s.Background(withAlpha(s.Palette.Accent, 0.14)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
								ui.Icon(iconUserPlus).Style(s.Width(20), s.Height(20), s.TextColor(s.Palette.Accent))
							})
						} else {
							a.renderSenderAvatar(seed, 44)
						}
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							eyebrow := a.tr("Kontakt bearbeiten", "Edit Contact")
							if ct.editingNew {
								eyebrow = a.tr("Neuer Kontakt", "New Contact")
							}
							if device {
								eyebrow = a.tr("Kontakt vom Android-Gerät", "Contact of the Android device")
							}
							if eyebrow != heading {
								ui.Text(eyebrow).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(s.Palette.Accent), s.SingleLine(true))
							}
							ui.Text(heading).Style(s.FontSize(17), s.FontWeight(s.Bold), s.SingleLine(true))
							if heroSub != "" {
								ui.Text(heroSub).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
							}
						})
					})
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						if strings.TrimSpace(k.email) != "" {
							iconLabelBtn("ct-mail", iconMail, a.tr("E-Mail schreiben", "Write Email"), false, a.tr("Neue E-Mail an diesen Kontakt verfassen", "Compose a new email to this contact")).Style(tapStyle()...).OnClick(func() {
								target := formatEmailAddress(ct.editDisplay, ct.editEmail)
								a.OpenComposeTo(target)
							})
						}
						if !device && !ct.editingNew && ct.selectedID != "" && strings.TrimSpace(k.email+k.email2) != "" {
							aiBusy := ct.aiBusyID == ct.selectedID
							lbl := a.tr("Mit KI vervollständigen", "Complete with AI")
							if aiBusy {
								lbl = a.tr("KI liest…", "AI reading…")
							}
							aiBtn := iconLabelBtn("ct-ai", iconSparkles, lbl, false, a.tr("Leere Felder aus den Signaturen der letzten Mails dieser Person ergänzen (verschlüsselte Mails werden nicht gelesen). Danach prüfen und speichern.", "Fill empty fields from the signatures of this person's latest mails (encrypted mails are not read). Then check and save.")).Style(tapStyle()...)
							if aiBusy {
								aiBtn.Disabled(true)
							}
							aiBtn.OnClick(func() {
								if !aiBusy {
									a.enrichContactWithAI(context.Background())
								}
							})
						}
						if !device && !ct.editingNew && ct.selectedID != "" {
							armed := ct.delArmID == ct.selectedID && time.Since(ct.delArmAt) < 5*time.Second
							if armed {
								btn := ui.Button(a.tr("Wirklich löschen?", "Confirm delete?")).Key("ct-del-confirm").Style(tapStyle(s.Padding(4, 9))...).Style(s.Background(withAlpha(s.Palette.
									Danger, 0.18)), s.BorderWidth(1), s.BorderColor(s.Palette.
									Danger))
								btn.OnClick(func() {
									ct.delArmID = ""
									a.deleteSelectedContact(context.Background())
									a.notifyUI()
								})
							} else {
								iconBtn("ct-del", iconTrash, a.tr("Kontakt löschen", "Delete contact"), s.Palette.Danger, false).OnClick(func() {
									ct.delArmID = ct.selectedID
									ct.delArmAt = clockNow()
									a.notifyUI()
								})
							}
						}
					})
				})
			})
			ui.Divider()
			if device {
				a.renderDeviceContact()
				return
			}

			// Fields the AI just filled carry a ✦ until the contact is saved or another one opened.
			mark := func(label string, keys ...string) string {
				for _, k := range keys {
					if ct.aiFilled[k] {
						return label + " ✦"
					}
				}
				return label
			}
			rowField := func(label string, inputs func()) {
				if a.isPhone() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						ui.Text(label).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
						ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(inputs)
					})
					return
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(label).Style(s.FontSize(12), s.Width(120), s.TextColor(s.Palette.TextMuted))
					inputs()
				})
			}
			field := func(key, label string, val *string, ph string) {
				rowField(label, func() {
					in := a.textInput(val).Placeholder(ph)
					in.Key(key)
					if a.isPhone() {
						in.Style(s.Width(s.Fill))
					} else {
						in.Style(s.Grow(1))
					}
				})
			}

			field("ct-f-disp", a.tr("Anzeigename", "Display Name"), &ct.editDisplay, a.tr("z. B. Max Mustermann", "e.g. Jane Doe"))
			rowField(mark(a.tr("Vor- / Nachname", "First / Last"), "firstName", "lastName"), func() {
				if a.isPhone() {
					a.textInput(&ct.editFirst).Placeholder(a.tr("Vorname", "First name")).Key("ct-f-first").Style(s.Width(s.Fill))
					a.textInput(&ct.editLast).Placeholder(a.tr("Nachname", "Last name")).Key("ct-f-last").Style(s.Width(s.Fill))
				} else {
					a.textInput(&ct.editFirst).Placeholder(a.tr("Vorname", "First name")).Key("ct-f-first").Style(s.Grow(1))
					a.textInput(&ct.editLast).Placeholder(a.tr("Nachname", "Last name")).Key("ct-f-last").Style(s.Grow(1))
				}
			})
			field("ct-f-em", a.tr("E-Mail", "Email"), &ct.editEmail, "name@domain.de")
			field("ct-f-em2", a.tr("2. E-Mail", "2nd Email"), &ct.editEmail2, a.tr("optional", "optional"))
			rowField(mark(a.tr("Telefon / Mobil", "Phone / Mobile"), "phone", "mobile"), func() {
				if a.isPhone() {
					a.textInput(&ct.editPhone).Placeholder(a.tr("Telefon", "Phone")).Key("ct-f-ph").Style(s.Width(s.Fill))
					a.textInput(&ct.editMobile).Placeholder(a.tr("Mobil", "Mobile")).Key("ct-f-mob").Style(s.Width(s.Fill))
				} else {
					a.textInput(&ct.editPhone).Placeholder(a.tr("Telefon", "Phone")).Key("ct-f-ph").Style(s.Grow(1))
					a.textInput(&ct.editMobile).Placeholder(a.tr("Mobil", "Mobile")).Key("ct-f-mob").Style(s.Grow(1))
				}
			})
			rowField(mark(a.tr("Firma / Position", "Company / Role"), "company", "jobTitle"), func() {
				if a.isPhone() {
					a.textInput(&ct.editCompany).Placeholder(a.tr("Firma", "Company")).Key("ct-f-comp").Style(s.Width(s.Fill))
					a.textInput(&ct.editTitle).Placeholder(a.tr("Position", "Job title")).Key("ct-f-title").Style(s.Width(s.Fill))
				} else {
					a.textInput(&ct.editCompany).Placeholder(a.tr("Firma", "Company")).Key("ct-f-comp").Style(s.Grow(1))
					a.textInput(&ct.editTitle).Placeholder(a.tr("Position", "Job title")).Key("ct-f-title").Style(s.Grow(1))
				}
			})
			field("ct-f-web", mark("Website", "website"), &ct.editWebsite, "https://…")
			field("ct-f-adr", mark(a.tr("Adresse", "Address"), "address"), &ct.editAddress, a.tr("Straße, PLZ Ort", "Street, City"))
			if a.isPhone() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					ui.Text(a.tr("Notizen", "Notes")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					a.textArea(&ct.editNotes).Placeholder(a.tr("Notizen zum Kontakt…", "Notes about this contact…")).Key("ct-f-notes").Style(s.Width(s.Fill), s.Height(84))
				})
			} else {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
					ui.Text(a.tr("Notizen", "Notes")).Style(s.FontSize(12), s.Width(120), s.TextColor(s.Palette.TextMuted), s.Padding(6, 0, 0, 0))
					a.textArea(&ct.editNotes).Placeholder(a.tr("Notizen zum Kontakt…", "Notes about this contact…")).Key("ct-f-notes").Style(s.Grow(1), s.Height(84))
				})
			}

			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Spacer()
				saveLbl := a.tr("Kontakt speichern", "Save Contact")
				if ct.busy {
					saveLbl = a.tr("Speichere…", "Saving…")
				}
				saveBtn := ui.PrimaryButton(saveLbl).Key("ct-save").Style(tapStyle()...)
				if ct.busy {
					saveBtn.Disabled(true)
				}
				saveBtn.OnClick(func() {
					if !ct.busy {
						a.saveContactForm(context.Background())
					}
				})
			})
		})
	})
}
