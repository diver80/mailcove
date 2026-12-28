package mailengine

import (
	"context"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/safe"
)

// AddICSFeed saves a new iCal subscription feed and immediately syncs it.
func (e *Engine) AddICSFeed(ctx context.Context, name, rawURL string) (int, error) {
	name = strings.TrimSpace(name)
	rawURL = strings.TrimSpace(rawURL)
	if name == "" || rawURL == "" {
		return 0, fmt.Errorf("Name und URL/Pfad sind erforderlich")
	}
	feed := config.ICalFeedConfig{
		ID:       "feed-" + randomHex(6),
		Name:     name,
		URL:      rawURL,
		Color:    "#73daca",
		ReadOnly: true,
		Enabled:  true,
	}
	n, err := e.SyncICalFeed(ctx, feed)
	if err != nil {
		return 0, err
	}
	_, saveErr := e.updateConfig(func(cfg *config.Config) error {
		cfg.Direct.ICalFeeds = append(cfg.Direct.ICalFeeds, feed)
		return nil
	})
	if saveErr != nil {
		return n, saveErr
	}
	return n, nil
}

// DeleteICSFeed removes a subscribed iCal feed and its cached calendar/events.
func (e *Engine) DeleteICSFeed(ctx context.Context, feedID string) error {
	_ = e.store.DeleteCalendar(ctx, "ical-"+feedID)
	_, saveErr := e.updateConfig(func(cfg *config.Config) error {
		out := cfg.Direct.ICalFeeds[:0]
		for _, f := range cfg.Direct.ICalFeeds {
			if f.ID != feedID {
				out = append(out, f)
			}
		}
		cfg.Direct.ICalFeeds = out
		return nil
	})
	if saveErr != nil {
		return saveErr
	}
	e.emitCalendarChanged()
	return nil
}

// UpdateCalendarSource switches syncing of an iCal feed ("ical"), CalDAV calendar ("caldav") or
// CardDAV address book ("carddav") on or off and sets its color (empty keeps the old one).
// A paused source keeps its cached events/contacts; it is just no longer refreshed.
func (e *Engine) UpdateCalendarSource(ctx context.Context, kind, id string, enabled bool, color string) error {
	color = strings.TrimSpace(color)
	if color != "" && !validHexColor(color) {
		return fmt.Errorf("invalid_argument: color %q", color)
	}
	calID := ""
	_, err := e.updateConfig(func(cfg *config.Config) error {
		found := false
		switch kind {
		case "ical":
			for i := range cfg.Direct.ICalFeeds {
				if f := &cfg.Direct.ICalFeeds[i]; f.ID == id {
					f.Enabled, found, calID = enabled, true, "ical-"+id
					if color != "" {
						f.Color = color
					}
				}
			}
		case "caldav", "carddav":
			list := cfg.Direct.CalDAVAccounts
			if kind == "carddav" {
				list = cfg.Direct.CardDAVAccounts
			}
			for i := range list {
				if list[i].ID == id {
					list[i].Enabled, found = enabled, true
					if color != "" {
						list[i].Color = color
					}
					if kind == "caldav" {
						calID = id
					}
				}
			}
		}
		if !found {
			return fmt.Errorf("not_found: %s %q", kind, id)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if calID != "" && color != "" {
		if err := e.store.SetCalendarColor(ctx, calID, color); err != nil {
			return err
		}
		e.emitCalendarChanged()
	}
	return nil
}

func validHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, r := range s[1:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// SyncCalendarsNow refreshes the Google and Microsoft calendars (if connected) and all enabled iCal feeds.
func (e *Engine) SyncCalendarsNow(ctx context.Context) error {
	cfg := e.loadConfig()
	var firstErr error
	if cfg.Direct.GoogleCalendar.Enabled && cfg.Direct.GoogleCalendar.ClientID != "" {
		if _, err := e.secrets.Get(secretGCalToken); err == nil {
			if err := e.SyncGoogleCalendar(ctx); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	if e.msCalConnected() {
		if err := e.SyncMicrosoftCalendar(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, f := range cfg.Direct.ICalFeeds {
		if !f.Enabled {
			continue
		}
		if _, err := e.SyncICalFeed(ctx, f); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := e.SyncAllDAV(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	if e.androidPIM().Supported() {
		if _, err := e.SyncAndroidCalendars(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
		if _, err := e.SyncAndroidContacts(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (e *Engine) runCalendarSyncLoop(ctx context.Context) {
	// Initial calendar sync shortly after startup.
	select {
	case <-ctx.Done():
		return
	case <-time.After(1500 * time.Millisecond):
		if !e.IsWorkersPaused() {
			_ = safe.Run("engine.calendar.sync", func() {
				_ = e.SyncCalendarsNow(ctx)
			})
		}
	}
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if e.IsWorkersPaused() {
				continue
			}
			_ = safe.Run("engine.calendar.sync", func() {
				_ = e.SyncCalendarsNow(ctx)
			})
		}
	}
}

func (e *Engine) resolveMessageICSBody(ctx context.Context, m StoredMessage) (StoredMessage, string) {
	if strings.TrimSpace(m.ICSBody) != "" {
		return m, m.ICSBody
	}
	if !m.BodyFetched || len(m.RawEML) == 0 {
		if acc, ok := e.findAccount(m.AccountID); ok {
			if fetched, ferr := e.fetchMessageBodyIMAP(ctx, acc, m); ferr == nil {
				m = fetched
			}
		}
	}
	if strings.TrimSpace(m.ICSBody) != "" {
		return m, m.ICSBody
	}
	if raw := e.decryptedMessageRaw(m); len(raw) > 0 {
		if dp, err := ParseRawMessage(raw); err == nil && strings.TrimSpace(dp.ICSBody) != "" {
			return m, dp.ICSBody
		}
	}
	return m, ""
}

// ImportMessageICS imports the text/calendar (.ics) invite embedded in a message into calendarID
// (defaults to LocalCalendarID), decrypting S/MIME or OpenPGP envelopes in memory when needed.
func (e *Engine) ImportMessageICS(ctx context.Context, msgID, calendarID string) (int, error) {
	if err := e.requireWritable(); err != nil {
		return 0, err
	}
	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return 0, fmt.Errorf("not_found: Nachricht %q", msgID)
	}
	_, icsBody := e.resolveMessageICSBody(ctx, m)
	if strings.TrimSpace(icsBody) == "" {
		return 0, fmt.Errorf("Diese E-Mail enthält keine .ics-Termineinladung")
	}
	if calendarID == "" {
		calendarID = LocalCalendarID
	}
	return e.ImportICSBytes(ctx, calendarID, []byte(icsBody))
}

// ICSRespondResult summarizes the outcome of an RSVP response to an .ics invitation.
type ICSRespondResult struct {
	Status            string
	ImportedCount     int
	CalendarName      string
	AlreadyInCalendar string
	ReplySent         bool
	OrganizerEmail    string
	ReplyError        string
	// CalendarError: the chosen calendar could not take the event (it went to the local
	// calendar instead when that worked). The answer to the organizer is sent regardless.
	CalendarError string
}

func (e *Engine) ownEmails() []string {
	cfg := e.loadConfig()
	seen := make(map[string]struct{}, len(cfg.Direct.Accounts)+2)
	var out []string
	add := func(raw string) {
		em := strings.ToLower(strings.TrimSpace(raw))
		if em == "" {
			return
		}
		if _, ok := seen[em]; ok {
			return
		}
		seen[em] = struct{}{}
		out = append(out, em)
	}
	for _, acc := range cfg.Direct.Accounts {
		add(acc.Email)
		for _, al := range acc.Aliases {
			add(al.Email)
		}
	}
	add(cfg.Direct.GoogleCalendar.AccountEmail)
	add(cfg.Direct.MicrosoftCalendar.AccountEmail)
	return out
}

// resolveICSInviteStatus determines the current RSVP/calendar state of an email's .ics invitation
// from synced calendars (Google Calendar / CalDAV / local), MailCove's recorded RSVPs, and the
// .ics payload itself. Returns (status, calendarName).
func (e *Engine) resolveICSInviteStatus(ctx context.Context, msgID, rawICS string, ev StoredEvent) (string, string) {
	own := e.ownEmails()
	matches, _ := e.store.FindEventsByUIDOrMatch(ctx, ev.UID, ev.Title, ev.StartUnix)

	bestPriority := -1
	var bestMatch StoredEvent
	bestResp := ""
	hasMatch := false

	for _, me := range matches {
		resp := strings.TrimSpace(me.SelfResponse)
		if resp == "" && strings.TrimSpace(me.RawICS) != "" {
			resp = ParseICSSelfPartStat(me.RawICS, own)
		}
		isExternal := me.CalendarID != LocalCalendarID
		explicit := resp == "accepted" || resp == "tentative" || resp == "declined"
		prio := 0
		if isExternal {
			prio += 10
		}
		if explicit {
			prio += 4
		} else if resp == "needsAction" {
			prio += 2
		}
		if prio > bestPriority {
			bestPriority = prio
			bestMatch = me
			bestResp = resp
			hasMatch = true
		}
	}

	calName := ""
	if hasMatch {
		calName = strings.TrimSpace(bestMatch.CalendarName)
	}

	// 1. Authoritative explicit status from a non-local synced calendar (e.g. Google Calendar / CalDAV).
	if hasMatch && bestMatch.CalendarID != LocalCalendarID && (bestResp == "accepted" || bestResp == "tentative" || bestResp == "declined") {
		return bestResp, calName
	}

	// 2. RSVP explicitly recorded in MailCove.
	if rec := e.store.GetICSRSVP(ctx, ev.UID, msgID); rec == "accepted" || rec == "tentative" || rec == "declined" {
		return rec, calName
	}

	// 3. Local calendar event with an explicit SelfResponse.
	if hasMatch && (bestResp == "accepted" || bestResp == "tentative" || bestResp == "declined") {
		return bestResp, calName
	}

	// 4. Incoming .ics itself already lists our email with an explicit PARTSTAT.
	if rawResp := ParseICSSelfPartStat(rawICS, own); rawResp == "accepted" || rawResp == "tentative" || rawResp == "declined" {
		return rawResp, calName
	}

	// 5. Event exists in a calendar awaiting action, or already imported.
	if hasMatch {
		if bestResp == "needsAction" {
			return "needsAction", calName
		}
		return "imported", calName
	}

	return "", ""
}

// RespondMessageICS responds to a message's .ics invitation ("accepted", "tentative", or "declined"):
//   - Records the RSVP choice locally so the invitation banner immediately reflects the status.
//   - For accepted/tentative: imports the event into calendarID (defaults to LocalCalendarID),
//     skipping local import when a synced external calendar (e.g. Google Calendar) already holds the event.
//   - For declined: removes any local duplicate in LocalCalendarID and marks cached matches declined.
//   - If an ORGANIZER is present and an outgoing SMTP account is available: sends an RFC 5546
//     METHOD:REPLY email via SMTP so the organizer's calendar updates automatically.
func (e *Engine) RespondMessageICS(ctx context.Context, msgID, calendarID, status string) (ICSRespondResult, error) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "accept", "accepted":
		status = "accepted"
	case "maybe", "tentative":
		status = "tentative"
	case "decline", "declined":
		status = "declined"
	default:
		return ICSRespondResult{}, fmt.Errorf("invalid_argument: unbekannter RSVP-Status %q", status)
	}
	// Read-only: an RSVP writes calendars (local delete on decline, Google/CalDAV import) and sends
	// or queues an iTIP REPLY. Refuse before recording anything.
	if err := e.requireWritable(); err != nil {
		return ICSRespondResult{}, err
	}

	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return ICSRespondResult{}, fmt.Errorf("not_found: Nachricht %q", msgID)
	}
	rsvp := activityFor(ActivityRSVP, m)
	rsvp.Target = status
	e.logActivity(ctx, rsvp)
	var icsBody string
	m, icsBody = e.resolveMessageICSBody(ctx, m)
	if strings.TrimSpace(icsBody) == "" {
		return ICSRespondResult{}, fmt.Errorf("Diese E-Mail enthält keine .ics-Termineinladung")
	}
	if calendarID == "" {
		calendarID = LocalCalendarID
	}

	parsedEvs, _ := ParseICS(calendarID, "Persönlich", false, strings.NewReader(icsBody))
	var inviteUID, inviteTitle string
	var inviteStart int64
	if len(parsedEvs) > 0 {
		inviteUID = parsedEvs[0].UID
		inviteTitle = parsedEvs[0].Title
		inviteStart = parsedEvs[0].StartUnix
	}
	targetCal, _ := e.store.GetCalendar(ctx, calendarID)
	e.syncForInvitation(ctx, m.AccountID, targetCal)
	matches, _ := e.store.FindEventsByUIDOrMatch(ctx, inviteUID, inviteTitle, inviteStart)
	var externalCalName string
	var targetMatchName string
	for _, me := range matches {
		calName := strings.TrimSpace(me.CalendarName)
		if calName == "" {
			calName = me.CalendarID
		}
		if me.CalendarID == calendarID && targetMatchName == "" {
			targetMatchName = calName
		}
		if me.CalendarID != LocalCalendarID && externalCalName == "" {
			externalCalName = calName
		}
	}

	e.store.SetICSRSVP(ctx, inviteUID, msgID, status)

	res := ICSRespondResult{Status: status}
	if status == "accepted" || status == "tentative" {
		if targetMatchName != "" {
			// Event already exists in the chosen target calendar: update cached RSVP status without duplicating.
			res.AlreadyInCalendar = targetMatchName
			res.CalendarName = targetMatchName
			for _, me := range matches {
				if me.CalendarID == calendarID {
					e.store.SetEventSelfResponse(ctx, me.ID, status)
				}
			}
		} else if calendarID == LocalCalendarID && externalCalName != "" {
			// Avoid duplicating into LocalCalendarID when a synced external calendar already holds the event.
			res.AlreadyInCalendar = externalCalName
			res.CalendarName = externalCalName
			for _, me := range matches {
				e.store.SetEventSelfResponse(ctx, me.ID, status)
			}
		} else {
			// A calendar that cannot be written (Google not set up, CalDAV unreachable) must not
			// cost the answer: the organizer still gets it, and the event goes to the local
			// calendar so it is not lost.
			n, err := e.ImportICSBytes(ctx, calendarID, []byte(icsBody))
			if err != nil && calendarID != LocalCalendarID {
				res.CalendarError = err.Error()
				calendarID = LocalCalendarID
				targetCal, _ = e.store.GetCalendar(ctx, calendarID)
				n, err = e.ImportICSBytes(ctx, calendarID, []byte(icsBody))
			}
			if err != nil {
				if res.CalendarError == "" {
					res.CalendarError = err.Error()
				}
			} else {
				res.ImportedCount = n
				res.CalendarName = strings.TrimSpace(targetCal.Name)
				if res.CalendarName == "" && calendarID == LocalCalendarID {
					res.CalendarName = "Persönlich"
				}
			}
			// Mark self_response on the stored row(s) in calendarID (handles Google/CalDAV/local IDs alike).
			afterMatches, _ := e.store.FindEventsByUIDOrMatch(ctx, inviteUID, inviteTitle, inviteStart)
			for _, am := range afterMatches {
				if am.CalendarID == calendarID {
					e.store.SetEventSelfResponse(ctx, am.ID, status)
				}
			}
		}
	} else if status == "declined" {
		deletedLocal := false
		for _, me := range matches {
			if me.CalendarID == LocalCalendarID {
				if derr := e.store.DeleteEvent(ctx, LocalCalendarID, me.ID); derr == nil {
					deletedLocal = true
				}
			} else {
				e.store.SetEventSelfResponse(ctx, me.ID, "declined")
			}
		}
		if deletedLocal {
			e.emitCalendarChanged()
		}
	}

	if len(parsedEvs) > 0 {
		if org, ok := e.answerInvitationInMicrosoft(ctx, matches, parsedEvs[0], status); ok {
			res.OrganizerEmail, res.ReplySent = org, org != ""
			return res, nil
		}
	}

	acc, ok := e.findAccount(m.AccountID)
	if !ok {
		acc, _ = e.pickOutgoingAccount("")
	}
	attendeeEmail := strings.TrimSpace(acc.Email)
	attendeeName := strings.TrimSpace(acc.DisplayName)
	if attendeeName == "" {
		attendeeName = strings.TrimSpace(acc.Name)
	}
	if attendeeEmail == "" {
		return res, nil
	}

	replyICS, orgEmail, summary, err := BuildICSRSVP(icsBody, attendeeEmail, attendeeName, status)
	if err != nil {
		res.ReplyError = err.Error()
		return res, nil
	}
	if orgEmail == "" {
		// Fall back to the email sender if ORGANIZER was omitted in the .ics.
		if addrs := ExtractAddresses([]string{m.From}); len(addrs) > 0 {
			orgEmail = addrs[0]
		}
	}
	res.OrganizerEmail = orgEmail
	if orgEmail == "" || strings.EqualFold(orgEmail, attendeeEmail) {
		return res, nil
	}

	if summary == "" {
		summary = m.Subject
	}
	var prefix, line string
	switch status {
	case "accepted":
		prefix = "Zugesagt: "
		line = fmt.Sprintf("Ich habe die Einladung „%s“ angenommen.", summary)
	case "tentative":
		prefix = "Vorläufig: "
		line = fmt.Sprintf("Ich habe die Einladung „%s“ unter Vorbehalt angenommen.", summary)
	default:
		prefix = "Abgesagt: "
		line = fmt.Sprintf("Ich habe die Einladung „%s“ abgelehnt.", summary)
	}

	fromHdr := (&mail.Address{Name: attendeeName, Address: attendeeEmail}).String()
	_, raw := BuildCalendarReplyMIME(fromHdr, orgEmail, prefix+summary, line, replyICS, m.MessageID)
	pass, perr := e.accountPassword(acc.ID)
	if perr != nil || strings.TrimSpace(pass) == "" {
		res.ReplyError = "Kein SMTP-Passwort hinterlegt (Termin lokal verarbeitet)"
		return res, nil
	}
	release, herr := e.holdForSend(ctx)
	if herr != nil {
		res.ReplyError = herr.Error()
		return res, nil
	}
	defer release()
	if err := SendSMTP(ctx, acc, pass, attendeeEmail, []string{orgEmail}, raw); err != nil {
		if isTransientNetworkError(err) {
			obID := "ob-rsvp-" + randomHex(6)
			if qerr := e.store.EnqueueOutbox(ctx, OutboxItem{
				ID:         obID,
				AccountID:  acc.ID,
				FromEmail:  attendeeEmail,
				Recipients: []string{orgEmail},
				Subject:    prefix + summary,
				Status:     "queued",
				RawEML:     raw,
				LastError:  err.Error(),
			}); qerr == nil {
				e.emitOutboxChanged()
				res.ReplyError = "Offline – Antwort in Postausgang eingereiht"
				return res, nil
			}
		}
		res.ReplyError = err.Error()
		return res, nil
	}
	res.ReplySent = true
	return res, nil
}

// syncForInvitation fetches the Microsoft calendars before an invitation is answered that Exchange
// puts there itself, so it is found and not added a second time.
func (e *Engine) syncForInvitation(ctx context.Context, accountID string, target StoredCalendar) {
	mc := e.loadConfig().Direct.MicrosoftCalendar
	acc, _ := e.findAccount(accountID)
	if target.Source != sourceMicrosoft && (mc.AccountEmail == "" || !strings.EqualFold(acc.Email, mc.AccountEmail)) || !e.msCalConnected() {
		return
	}
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_ = e.SyncMicrosoftCalendar(c)
}

// answerInvitationInMicrosoft answers invite where Microsoft holds it, so Outlook shows the answer
// and Microsoft tells the organizer. ok is false when it is not there or that failed: then the
// answer goes out as a mail. organizer is "" when they wanted no answer.
func (e *Engine) answerInvitationInMicrosoft(ctx context.Context, matches []StoredEvent, invite StoredEvent, status string) (organizer string, ok bool) {
	own := e.ownEmailSet()
	org := parseAttendeeAddress(invite.Organizer).Email
	for _, ev := range matches {
		cal, err := e.store.GetCalendar(ctx, ev.CalendarID)
		if err != nil || cal.Source != sourceMicrosoft || cal.ReadOnly || org == "" || e.isOwnOrganizer(ev.Organizer, own) ||
			!strings.EqualFold(parseAttendeeAddress(ev.Organizer).Email, org) || ev.RecurrenceID != invite.RecurrenceID {
			continue
		}
		if told, err := e.answerMicrosoft(ctx, cal, ev, "", status); err == nil {
			e.store.SetEventSelfResponse(ctx, ev.ID, status)
			e.emitCalendarChanged()
			if !told {
				org = ""
			}
			return org, true
		}
	}
	return "", false
}
