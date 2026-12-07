package nativeui

import (
	"context"
	"fmt"
	"net/mail"
	"strings"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// attendeesCollapsed is how many attendees a list shows before "+N more".
const attendeesCollapsed = 6

// ownAddressSet holds the own accounts' addresses and identities, lower case.
func (a *App) ownAddressSet() map[string]bool {
	own := map[string]bool{}
	for _, acc := range a.accounts {
		for _, id := range acc.Identities {
			if em := strings.ToLower(strings.TrimSpace(id.Email)); em != "" {
				own[em] = true
			}
		}
	}
	return own
}

// parseAttendeeList reads the attendee field: addresses separated by commas or semicolons,
// with or without names. Invalid entries are dropped, repeated ones kept once.
func parseAttendeeList(raw string) []backend.EventAttendee {
	var out []backend.EventAttendee
	seen := map[string]bool{}
	for _, item := range splitAttendeeField(raw) {
		addr, err := mail.ParseAddress(item)
		if err != nil || addr.Address == "" || seen[strings.ToLower(addr.Address)] {
			continue
		}
		seen[strings.ToLower(addr.Address)] = true
		out = append(out, backend.EventAttendee{Email: addr.Address, Name: strings.TrimSpace(addr.Name)})
	}
	return out
}

// splitAttendeeField splits the attendee field at commas and semicolons outside quotes and <>.
func splitAttendeeField(raw string) []string {
	var out []string
	var cur strings.Builder
	inQuotes, inAngle := false, false
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		switch {
		case ch == '\\' && inQuotes && i+1 < len(raw):
			cur.WriteByte(ch)
			i++
			ch = raw[i]
		case ch == '"':
			inQuotes = !inQuotes
		case ch == '<' && !inQuotes:
			inAngle = true
		case ch == '>' && !inQuotes:
			inAngle = false
		case (ch == ',' || ch == ';') && !inQuotes && !inAngle:
			flush()
			continue
		}
		cur.WriteByte(ch)
	}
	flush()
	return out
}

// invalidAttendees are the entries of the attendee field that are no address.
func invalidAttendees(raw string) []string {
	var bad []string
	for _, item := range splitAttendeeField(raw) {
		if _, err := mail.ParseAddress(item); err != nil {
			bad = append(bad, item)
		}
	}
	return bad
}

// formatAttendeeList is the attendee field's text for atts.
func formatAttendeeList(atts []backend.EventAttendee) string {
	parts := make([]string, 0, len(atts))
	for _, at := range atts {
		parts = append(parts, formatEmailAddress(at.Name, at.Email))
	}
	return strings.Join(parts, ", ")
}

// mailParticipants are the people of a mail – sender, To and Cc – without the own addresses,
// as attendees of an event taken from it.
func (a *App) mailParticipants(msg *backend.MessageDetail) []backend.EventAttendee {
	if msg == nil {
		return nil
	}
	own := a.ownAddressSet()
	var out []backend.EventAttendee
	seen := map[string]bool{}
	for _, raw := range append(append([]string{msg.From}, msg.To...), msg.CC...) {
		addr, err := mail.ParseAddress(strings.TrimSpace(raw))
		if err != nil || addr.Address == "" {
			continue
		}
		key := strings.ToLower(addr.Address)
		if own[key] || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, backend.EventAttendee{Email: addr.Address, Name: strings.Trim(strings.TrimSpace(addr.Name), `"'`)})
	}
	return out
}

// attendeeStatusLook is the icon, color and label of an attendee's answer.
func (a *App) attendeeStatusLook(t *ui.Theme, status string) (*ui.SVG, style.Color, string) {
	switch status {
	case "accepted":
		return iconCheck, t.Success, a.tr("zugesagt", "accepted")
	case "tentative":
		return iconHelp, t.Warning, a.tr("vielleicht", "tentative")
	case "declined":
		return iconX, t.Danger, a.tr("abgesagt", "declined")
	}
	return iconClock, t.TextMuted, a.tr("keine Antwort", "no answer")
}

// renderAttendees lists attendees with their answers, the first few unless expanded. ownStatus
// is the own answer, shown for the own entry when the list itself has none.
func (a *App) renderAttendees(key string, atts []backend.EventAttendee, ownStatus string, showStatus bool) {
	c := ui.Current()
	if len(atts) == 0 {
		return
	}
	t := c.Theme()
	if a.attExpanded == nil {
		a.attExpanded = map[string]bool{}
	}
	own := a.ownAddressSet()
	shown := atts
	if !a.attExpanded[key] && len(atts) > attendeesCollapsed+1 {
		shown = atts[:attendeesCollapsed]
	}
	counts := map[string]int{}
	for _, at := range atts {
		st := at.Status
		if own[strings.ToLower(at.Email)] && (st == "" || st == "needsAction") {
			st = ownStatus
		}
		counts[st]++
	}
	ui.Column().Key(key).Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
		head := a.trf("Teilnehmer (%d)", "Attendees (%d)", len(atts))
		if showStatus {
			var parts []string
			if n := counts["accepted"]; n > 0 {
				parts = append(parts, a.trf("%d zugesagt", "%d accepted", n))
			}
			if n := counts["tentative"]; n > 0 {
				parts = append(parts, a.trf("%d vielleicht", "%d tentative", n))
			}
			if n := counts["declined"]; n > 0 {
				parts = append(parts, a.trf("%d abgesagt", "%d declined", n))
			}
			if len(parts) > 0 {
				head += " · " + strings.Join(parts, ", ")
			}
		}
		ui.Text(head).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
		for i, at := range shown {
			st := at.Status
			if own[strings.ToLower(at.Email)] && (st == "" || st == "needsAction") {
				st = ownStatus
			}
			ui.Row().Key(fmt.Sprintf("%s-%d", key, i)).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				if showStatus {
					icon, col, label := a.attendeeStatusLook(t, st)
					// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(icon).Style(style.Width(12), style.Height(12), style.TextColor(col), style.NoShrink(true)).Tooltip(label)
				} else {
					ui.Icon(iconUser).Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				}
				ui.Text(at.Display()).Style(style.FontSize(11.5), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0)).Selectable()
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(shown) < len(atts) {
			// TODO(mygo 1.0): this handler changes a.attExpanded[key], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(a.trf("+%d weitere", "+%d more", len(atts)-len(shown))).Key(key + "-more").Style(style.Padding(2, 8)).OnClick(func() {
				a.attExpanded[key] = true
			})
		} else if a.attExpanded[key] && len(atts) > attendeesCollapsed+1 {
			ui.Button(a.tr("Weniger", "Less")).Key(key + "-less").Style(style.Padding(2, 8)).OnClick(func() {
				a.attExpanded[key] = false
			})
		}
	})
}

// eventCalendarType is the type ("local", "caldav", "google"…) of the calendar the event form
// writes to.
func (a *App) eventCalendarType() string {
	id := a.eventEditCalID
	if id == "" {
		id = a.eventCalByLabel[a.eventCalendar]
	}
	if id == "" {
		return "local"
	}
	for _, cal := range a.calendars {
		if cal.ID == id {
			return cal.Type
		}
	}
	return ""
}

// eventAttendeesEditable: attendees can be set on new events and on own ones; an invitation
// someone else organizes keeps its list.
func (a *App) eventAttendeesEditable() bool {
	if !a.isDirectMode() {
		return false
	}
	if a.eventEditingID == "" {
		return true
	}
	ev := a.eventEditingEv
	return len(ev.Attendees) == 0 || ev.CanNotify
}

func (a *App) refreshEventAttendeeSuggestions() {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	tok := lastRecipientToken(a.eventAttendees)
	if tok == a.eventAttLastQuery {
		return
	}
	a.eventAttLastQuery = tok
	if len(tok) < 2 {
		a.eventAttSuggest = nil
		return
	}
	a.eventAttSuggest = dc.SuggestRecipients(context.Background(), tok, 5)
}

// renderEventAttendeeFields is the attendee part of the event form: the addresses with
// suggestions from the contacts, whether to mail them, from which account, and a Meet link.
func (a *App) renderEventAttendeeFields() {
	if !a.isDirectMode() {
		return
	}

	if !a.eventAttendeesEditable() {
		a.renderAttendees("ev-att-ro", a.eventEditingEv.Attendees, a.eventEditingEv.ResponseStatus, true)
		return
	}
	isEdit := a.eventEditingID != ""
	ui.Column().Key("ev-att").Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
		in := a.textInput(&a.eventAttendees, func(string) {
			a.refreshEventAttendeeSuggestions()
			a.notifyUI()
		}).Placeholder(a.tr("Teilnehmer einladen (Name oder E-Mail, mit Komma getrennt)…", "Invite attendees (name or email, comma separated)…"))
		in.Key("ev-att-in").Style(style.Width(style.Fill))
		if len(a.eventAttSuggest) > 0 {
			ui.Row().Key("ev-att-sug").Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
				for i, s := range a.eventAttSuggest {
					sCopy := s
					lbl := formatEmailAddress(sCopy.DisplayName, sCopy.Email)
					ui.Button(lbl).Key(fmt.Sprintf("ev-att-sug-%d", i)).Style(style.Padding(3, 8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.45))).OnClick(func() {
						a.eventAttendees = replaceLastRecipient(a.eventAttendees, formatEmailAddress(sCopy.DisplayName, sCopy.Email))
						a.eventAttSuggest = nil
						a.eventAttLastQuery = ""
						a.notifyUI()
					})
				}
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if bad := invalidAttendees(a.eventAttendees); len(bad) > 0 && len(a.eventAttSuggest) == 0 && !strings.HasSuffix(strings.TrimSpace(a.eventAttendees), ",") {
			ui.Text(a.tr("Keine E-Mail-Adresse: ", "Not an email address: ")+strings.Join(bad, ", ")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		}
		atts := parseAttendeeList(a.eventAttendees)
		hadAttendees := isEdit && len(a.eventEditingEv.Attendees) > 0
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(atts) > 0 || hadAttendees {
			label := a.tr("Einladung an die Teilnehmer senden", "Send the invitation to the attendees")
			if isEdit {
				label = a.tr("Teilnehmer über die Änderung informieren", "Tell the attendees about the change")
			}
			a.checkbox(&a.eventSendInvites, label).Key("ev-att-send")
		}
		calType := a.eventCalendarType()
		if a.eventSendInvites && len(atts) > 0 && calType != "google" && !(isEdit && a.eventEditingEv.Organizer != "") && len(a.accounts) > 1 {
			labels := make([]string, 0, len(a.accounts))
			sel := ""
			for _, acc := range a.accounts {
				lbl := a.composeAccountLabelFor(acc.ID)
				labels = append(labels, lbl)
				if acc.ID == a.eventInviteAccount {
					sel = lbl
				}
			}
			if sel == "" && len(labels) > 0 {
				sel = labels[0]
			}
			ui.Row().Key("ev-att-acc-row").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(a.tr("Senden von", "Send from")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				a.selectValue(sel, labels, func(picked string) {
					for i, l := range labels {
						if l == picked {
							a.eventInviteAccount = a.accounts[i].ID
						}
					}
				}).Key("ev-att-acc").Style(style.Grow(1), style.MinWidth(0))
			})
		}
		if calType == "google" && !isEdit {
			a.checkbox(&a.eventAddMeet, a.tr("Google-Meet-Link hinzufügen", "Add a Google Meet link")).Key("ev-meet")
		}
		if isEdit && len(a.eventEditingEv.Attendees) > 0 {
			a.renderAttendees("ev-att-st", a.eventEditingEv.Attendees, a.eventEditingEv.ResponseStatus, true)
		}
	})
}

// replaceLastRecipient puts formatted in place of the address being typed at the end of cur.
func replaceLastRecipient(cur, formatted string) string {
	inQuotes := false
	lastComma := -1
	for i := 0; i < len(cur); i++ {
		switch cur[i] {
		case '"':
			inQuotes = !inQuotes
		case '\\':
			i++
		case ',':
			if !inQuotes {
				lastComma = i
			}
		}
	}
	if lastComma >= 0 {
		if prefix := strings.TrimSpace(cur[:lastComma]); prefix != "" {
			return prefix + ", " + formatted + ", "
		}
	}
	return formatted + ", "
}

// renderICSNoticeBanner shows an invitation mail that needs no answer: an attendee's answer to
// an own invitation (REPLY) or the organizer's cancellation (CANCEL).
func (a *App) renderICSNoticeBanner(inv *backend.CalendarEvent) {
	c := ui.Current()
	t := c.Theme()
	tint := style.Palette.Accent
	icon := iconCal
	title := inv.Title
	line := ""
	if inv.Method == "CANCEL" {
		tint, icon = style.Palette.Danger, iconX
		line = a.tr("Der Organisator hat diesen Termin abgesagt.", "The organizer cancelled this event.")
	} else {
		who := a.tr("Ein Teilnehmer", "An attendee")
		if len(inv.Attendees) > 0 && inv.Attendees[0].Email != "" {
			who = inv.Attendees[0].Display()
		}
		var col style.Color
		icon, col, _ = a.attendeeStatusLook(t, inv.ResponseStatus)
		tint = col
		switch inv.ResponseStatus {
		case "accepted":
			line = a.trf("%s hat zugesagt.", "%s accepted.", who)
		case "tentative":
			line = a.trf("%s hat vorläufig zugesagt.", "%s accepted tentatively.", who)
		case "declined":
			line = a.trf("%s hat abgesagt.", "%s declined.", who)
		default:
			line = a.trf("%s hat geantwortet.", "%s answered.", who)
		}
	}
	ui.Row().Key("ics-notice").Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(withAlpha(tint, 0.10)), style.BorderWidth(1), style.BorderColor(withAlpha(tint, 0.45)), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Icon(icon).Style(style.Width(18), style.Height(18), style.TextColor(tint), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if title != "" {
				ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(style.Bold)).Selectable()
			}
			meta := line
			if when := formatInviteWhenLang(inv.AllDay, inv.Start, inv.End, a.uiLang()); when != "" {
				meta += " · " + when
			}
			ui.Text(meta).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted)).Selectable()
		})
	})
}
