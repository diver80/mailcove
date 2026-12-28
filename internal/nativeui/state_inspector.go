package nativeui

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/triage"
)

func (a *App) RunInspectorAI(ctx context.Context, mode string) {
	msg := a.selectedMsg
	if msg == nil || a.inspectorLoading {
		return
	}
	if !a.isPhone() {
		a.showCopilot = true
	}
	if detailIsEncrypted(*msg) {
		a.inspectorSeq++
		a.inspectorMode = mode
		a.inspectorLoading = false
		a.inspectorResult = ""
		a.inspectorDraft = ""
		a.inspectorMove, a.inspectorMoveMsgID = nil, ""
		a.inspectorEvent = nil
		a.inspectorContacts = nil
		a.inspectorError = a.tr(
			"Verschlüsselte Mails werden aus Datenschutzgründen nicht an die KI gesendet.",
			"Encrypted emails are not sent to AI for privacy.",
		)
		return
	}
	if !a.aiGate(a.agentBackend, func() { a.RunInspectorAI(ctx, mode) }) {
		return
	}
	lang := a.uiLang()
	aiBackend, model := a.agentBackend, a.agentModel
	selectedBook := a.selectedContactBook
	a.inspectorSeq++
	seq := a.inspectorSeq
	a.inspectorMode = mode
	a.inspectorLoading = true
	a.inspectorResult = ""
	a.inspectorDraft = ""
	a.inspectorMove, a.inspectorMoveMsgID = nil, ""
	a.inspectorEvent = nil
	a.inspectorContacts = nil
	a.inspectorError = ""
	req := ai.AnalyzeRequest{
		AccountID: msg.AccountID,
		Backend:   aiBackend,
		Model:     model,
		Mode:      mode,
		Language:  lang,
		PrimaryMessage: triage.MessageInput{
			ID:       msg.ID,
			Subject:  msg.Subject,
			From:     msg.From,
			To:       msg.To,
			Date:     msg.Date,
			BodyText: msg.BodyText,
		},
	}
	bc, _ := a.client()
	// Summaries and replies see the whole conversation (reading order), not just the open mail.
	convSize := 0
	if mode == "summarize" || mode == "draft_reply" {
		convSize = a.conversationSize(msg.ID)
	}
	var hiddenCals map[string]bool
	cachedCalHint, hasCachedCal := "", false
	if mode == "draft_reply" {
		hiddenCals = a.hiddenCalendarsCopy()
		cachedCalHint, hasCachedCal = a.snapshotCalendarHint(clockNow())
	}
	go func() {
		calHint := cachedCalHint
		var preWG sync.WaitGroup
		preWG.Add(1)
		go func() {
			defer preWG.Done()
			req.ThreadMessages = threadForAI(ctx, bc, msg.ID, convSize)
		}()
		if mode == "draft_reply" && !hasCachedCal {
			preWG.Add(1)
			go func() {
				defer preWG.Done()
				calHint = calendarHintForAI(ctx, bc, hiddenCals, clockNow())
			}()
		}
		preWG.Wait()
		if mode == "draft_reply" {
			req.CalendarHint = calHint
		}
		c, cancel := context.WithTimeout(ctx, backend.AIRequestTimeout)
		defer cancel()
		var res ai.AnalyzeResponse
		var err error
		if bc != nil {
			res, err = bc.AIAnalyze(c, req)
		} else {
			cfg, cerr := a.opts.ConfigLoader()
			if cerr != nil {
				cfg = config.Default()
			}
			cfg.AI = cfg.AIForAccount(req.AccountID)
			prov := ai.ProviderForBackend(cfg.AI, aiBackend)
			if model != "" {
				prov.Model = model
			}
			cfg.AI.Agent = prov
			res, err = ai.Analyze(c, cfg.AI, req)
		}
		if err != nil {
			a.emitUpdate(func() {
				if seq != a.inspectorSeq {
					return
				}
				a.inspectorLoading = false
				a.inspectorError = a.errText(err)
			})
			return
		}

		var contactProps []ContactProposal
		var books []backend.AddressBook
		var bookLabels []string
		bookMap := make(map[string]string)
		contactsSupported := true
		if mode == "extract_contacts" {
			var existing []backend.ContactRecord
			if bc != nil {
				if sr, sErr := bc.ContactsSearch(c, ""); sErr == nil {
					contactsSupported = sr.Supported
					books = sr.AddressBooks
					existing = sr.Contacts
					for _, b := range books {
						if b.ReadOnly {
							continue
						}
						lbl := b.Name
						if lbl == "" {
							lbl = b.ID
						}
						bookLabels = append(bookLabels, lbl)
						bookMap[lbl] = b.ID
					}
					if selectedBook == "" && len(bookLabels) > 0 {
						selectedBook = bookLabels[0]
					}
				}
			}
			contactProps = buildContactProposalsLang(res.Contacts, existing, lang)
		}

		a.emitUpdate(func() {
			if seq != a.inspectorSeq {
				return
			}
			a.inspectorLoading = false
			a.inspectorResult = res.Answer
			if mode == "draft_reply" {
				if p, ok := res.DraftProposal(); ok {
					a.inspectorDraft = p.Body
				} else {
					a.inspectorDraft = res.Answer
				}
			}
			// A proposed move becomes a chip; it moves only on the user's click.
			if p, ok := res.MoveProposal(); ok {
				if f, found := a.findAccountFolder(msg.AccountID, p.FolderPath); found && f.ID != msg.FolderID {
					a.inspectorMove, a.inspectorMoveMsgID = &f, msg.ID
				}
			}
			if mode == "extract_events" {
				if len(res.Events) > 0 {
					ev := res.Events[0]
					a.inspectorEvent = &ExtractedEvent{
						HasEvent:    true,
						Title:       ev.Title,
						Start:       ev.Start,
						End:         ev.End,
						AllDay:      ev.AllDay,
						Location:    ev.Location,
						Description: ev.Description,
					}
				} else if parsed := parseExtractedEvent(res.Answer); parsed != nil {
					a.inspectorEvent = parsed
				}
			}
			if mode == "extract_contacts" {
				a.contactsSupported = contactsSupported
				if len(books) > 0 {
					a.addressBooks = books
					a.contactsBookLabels = bookLabels
					a.contactsBookByLabel = bookMap
					a.selectedContactBook = selectedBook
				}
				a.inspectorContacts = contactProps
				if strings.TrimSpace(a.inspectorResult) == "" {
					if len(contactProps) == 0 {
						a.inspectorResult = a.tr("Keine Kontaktdaten im E-Mail-Footer gefunden.", "No contact details found in email footer.")
					} else {
						a.inspectorResult = a.trf(
							"%d Kontakt(e) im E-Mail-Footer erkannt und lokal mit deinem Adressbuch abgeglichen.",
							"%d contact(s) detected in the email footer and matched locally against your address book.",
							len(contactProps),
						)
					}
				}
			}
		})
	}()
}

func buildContactProposals(extracted []ai.ExtractedContact, existing []backend.ContactRecord) []ContactProposal {
	return buildContactProposalsLang(extracted, existing, "de")
}

func buildContactProposalsLang(extracted []ai.ExtractedContact, existing []backend.ContactRecord, lang string) []ContactProposal {
	// Contacts of the Android device are read-only: any other entry of the person comes first, even
	// if only the name matches.
	var own, device []backend.ContactRecord
	for _, c := range existing {
		if c.AddressBookID == mailengine.AndroidAddressBookID {
			device = append(device, c)
		} else {
			own = append(own, c)
		}
	}
	findOwn, findDevice := contactFinder(own), contactFinder(device)

	out := make([]ContactProposal, 0, len(extracted))
	for _, ex := range extracted {
		prop := ContactProposal{Extracted: ex, Status: "new"}
		match := findOwn(ex)
		if match == nil {
			match = findDevice(ex)
		}
		if match != nil {
			prop.Existing = match
			keys, labels := missingContactFieldPairs(ex, *match, lang)
			prop.MissingFieldKeys = keys
			prop.MissingFields = labels
			if len(keys) > 0 {
				prop.Status = "enrich"
			} else {
				prop.Status = "complete"
			}
			if prop.Status == "enrich" && match.AddressBookID == mailengine.AndroidAddressBookID {
				prop = ContactProposal{Extracted: ex, Status: "new"} // as a contact of its own
			}
		}
		out = append(out, prop)
	}
	return out
}

// contactFinder looks a person up in list: by email address, else by display name.
func contactFinder(list []backend.ContactRecord) func(ai.ExtractedContact) *backend.ContactRecord {
	norm := func(v string) string { return strings.ToLower(strings.TrimSpace(v)) }
	byEmail := make(map[string]backend.ContactRecord, len(list)*2)
	byName := make(map[string]backend.ContactRecord, len(list))
	for _, c := range list {
		for _, em := range []string{norm(c.Email), norm(c.SecondEmail)} {
			if em != "" {
				byEmail[em] = c
			}
		}
		if dn := norm(c.DisplayName); dn != "" {
			byName[dn] = c
		}
	}
	return func(ex ai.ExtractedContact) *backend.ContactRecord {
		if c, ok := byEmail[norm(ex.Email)]; ok {
			return &c
		}
		if c, ok := byName[norm(ex.DisplayName)]; ok {
			return &c
		}
		return nil
	}
}

func missingContactFieldPairs(ex ai.ExtractedContact, cur backend.ContactRecord, lang string) (keys, labels []string) {
	check := func(newVal, curVal, key string) {
		if strings.TrimSpace(newVal) != "" && strings.TrimSpace(curVal) == "" {
			keys = append(keys, key)
			labels = append(labels, contactFieldLabelLang(key, lang))
		}
	}
	check(ex.FirstName, cur.FirstName, "firstName")
	check(ex.LastName, cur.LastName, "lastName")
	check(ex.Phone, cur.Phone, "phone")
	check(ex.Mobile, cur.Mobile, "mobile")
	check(ex.Company, cur.Company, "company")
	check(ex.JobTitle, cur.JobTitle, "jobTitle")
	check(ex.Website, cur.Website, "website")
	check(ex.Address, cur.Address, "address")
	return keys, labels
}

func (a *App) ApplyContactProposal(ctx context.Context, idx int) {
	if idx < 0 || idx >= len(a.inspectorContacts) || a.contactsBusy {
		return
	}
	prop := a.inspectorContacts[idx]
	if prop.Applied || prop.Status == "complete" {
		return
	}
	bc, err := a.client()
	if err != nil || a.readOnly {
		a.toast(a.tr("Read-Only oder Offline: Kontakt nicht gespeichert", "Read-only or offline: contact not saved"), "error")
		return
	}
	bookID := a.contactsBookByLabel[a.selectedContactBook]
	req := backend.ContactUpsertRequest{
		AddressBookID: bookID,
		Mode:          "create",
		Contact: backend.ContactRecord{
			DisplayName: prop.Extracted.DisplayName,
			FirstName:   prop.Extracted.FirstName,
			LastName:    prop.Extracted.LastName,
			Email:       prop.Extracted.Email,
			Phone:       prop.Extracted.Phone,
			Mobile:      prop.Extracted.Mobile,
			Company:     prop.Extracted.Company,
			JobTitle:    prop.Extracted.JobTitle,
			Website:     prop.Extracted.Website,
			Address:     prop.Extracted.Address,
			Notes:       prop.Extracted.Notes,
		},
	}
	if prop.Existing != nil && prop.Existing.ID != "" {
		req.ContactID = prop.Existing.ID
		req.Mode = "enrich"
	}
	seq := a.inspectorSeq
	a.contactsBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		res, err := bc.ContactUpsert(c, req)
		a.emitUpdate(func() {
			a.contactsBusy = false
			if err != nil {
				a.toast(a.tr("Kontakt-Fehler: ", "Contact error: ")+a.errText(err), "error")
				return
			}
			if seq == a.inspectorSeq && idx < len(a.inspectorContacts) {
				a.inspectorContacts[idx].Applied = true
				a.inspectorContacts[idx].AppliedAction = res.Action
				if a.inspectorContacts[idx].AppliedAction == "" {
					if req.Mode == "enrich" {
						a.inspectorContacts[idx].AppliedAction = "enriched"
					} else {
						a.inspectorContacts[idx].AppliedAction = "imported"
					}
				}
			}
			a.contacts.loaded = false
			if req.Mode == "enrich" {
				a.toast(a.tr("Kontaktdaten im Adressbuch vervollständigt", "Contact details updated in address book"), "success")
			} else {
				a.toast(a.tr("Kontakt im Adressbuch gespeichert", "Contact saved to address book"), "success")
			}
		})
	}()
}

func (a *App) DismissContactProposal(idx int) {
	if idx < 0 || idx >= len(a.inspectorContacts) {
		return
	}
	a.inspectorContacts[idx].Ignored = true
}

func parseExtractedEvent(raw string) *ExtractedEvent {
	s := strings.TrimSpace(raw)
	if idx := strings.Index(s, "{"); idx >= 0 {
		if end := strings.LastIndex(s, "}"); end > idx {
			s = s[idx : end+1]
		}
	}
	var ev ExtractedEvent
	if err := json.Unmarshal([]byte(s), &ev); err != nil {
		return nil
	}
	if !ev.HasEvent || ev.Title == "" || ev.Start == "" {
		return nil
	}
	return &ev
}

// ApplyInspectorMove moves the inspected mail to the folder the AI proposed (UI thread).
func (a *App) ApplyInspectorMove(ctx context.Context) {
	f, id := a.inspectorMove, a.inspectorMoveMsgID
	if f == nil || id == "" || a.blockedReadOnly() {
		return
	}
	a.inspectorMove, a.inspectorMoveMsgID = nil, ""
	name := f.Name
	if name == "" {
		name = cleanFolderPath(f.Path)
	}
	a.performMessageAction(ctx, id, backend.MessageActionsRequest{MoveToFolderID: f.ID}, a.tr("Verschoben nach ", "Moved to ")+name, a.neighborAfterRemoval(id))
}
