package nativeui

import (
	"context"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/whenparse"
)

// Times as people type them ("fri 3pm", "morgen 8:30"), read on this device by whenparse: in the
// dialog that picks a time for snoozing and sending later, and in the title of a new event.

// whenUI is the dialog that picks a point in time.
type whenUI struct {
	open  bool
	at    time.Time
	text  string   // the time as typed
	ids   []string // the mails to snooze; nil: send the open compose window's mail
	after func()   // once the mails are snoozed
}

// openSnoozeDialog asks for the time until which the mails ids are snoozed (UI thread).
func (a *App) openSnoozeDialog(ids []string, after func()) {
	if len(ids) == 0 || a.blockedReadOnly() {
		return
	}
	now := clockNow()
	tomorrow := time.Date(now.Year(), now.Month(), now.Day()+1, whenparse.MorningHour, 0, 0, 0, now.Location())
	a.when = whenUI{open: true, at: tomorrow, ids: ids, after: after}
	a.notifyUI()
}

// whenProblem says why the dialog's time cannot be used, "" when it can.
func (a *App) whenProblem() string {
	if strings.TrimSpace(a.when.text) != "" {
		if _, ok := whenparse.ParseWhen(a.when.text, clockNow()); !ok {
			return a.tr("Nicht verstanden. Beispiele: „fr 15 Uhr“, „morgen 8:30“, „in 2 Stunden“, „24.12. 18 Uhr“.",
				"Not understood. Examples: “fri 3pm”, “tomorrow 8:30”, “in 2 hours”, “Dec 24 6pm”.")
		}
	}
	if !sendLaterValid(a.when.at, clockNow()) {
		return a.tr("Der Zeitpunkt muss in der Zukunft liegen.", "The time must be in the future.")
	}
	return ""
}

func (a *App) confirmWhen() {
	if !a.when.open {
		return
	}
	if a.whenProblem() != "" { // the time may have passed while the dialog was open
		a.notifyUI()
		return
	}
	w := a.when
	a.when = whenUI{}
	if w.ids == nil {
		a.ScheduleComposeSend(context.Background(), w.at)
	} else {
		a.snoozeMailsBatch(context.Background(), w.ids, w.at)
		if w.after != nil {
			w.after()
		}
	}
	a.notifyUI()
}

// renderWhenModal is that dialog: a field for the time as text, and date and time inputs that show
// what was understood.
//
// With Compose in a window of its own the time to send is asked there (renderComposeWhen).
func (a *App) renderWhenModal() {
	snooze := a.when.ids != nil
	if a.when.open && a.detachedAuxWindows && !snooze {
		a.untrackDialog(&a.when.open)
		return
	}
	a.trackDialog(&a.when.open)
	if !a.when.open {
		return
	}
	if !snooze && !a.composeOpen {
		a.when.open = false
		return
	}
	a.modal(&a.when.open, func() { a.renderWhenCard(snooze, a.modalW(380)) })
}

// renderComposeWhen asks for the time to send inside the compose window: above the fields, as the
// editor may be a web view, which no dialog can cover.
func (a *App) renderComposeWhen() {
	if a.when.open && a.when.ids == nil {
		a.renderWhenCard(false, 0)
	}
}

// renderWhenCard is the content of the dialog, as wide as there is room when w is 0.
func (a *App) renderWhenCard(snooze bool, w float32) {
	width := s.Width(s.Fill)
	if w > 0 {
		width = s.Width(w)
	}
	ui.Column().Key("sl-card").Style(width, s.Padding(16), s.Radius(12), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(12)).Children(func() {
		title, ok := a.tr("Später senden", "Send later"), a.tr("Planen", "Schedule")
		hint := a.tr("Die Mail wartet bis dahin im Postausgang; dort lässt sie sich sofort senden oder zurück in die Entwürfe legen.",
			"The email waits in the Outbox until then; there it can be sent at once or moved back to Drafts.")
		if snooze {
			title, ok = a.tr("Zurückstellen", "Snooze"), a.tr("Zurückstellen", "Snooze")
			hint = a.tr("Bis dahin ist die Mail aus dem Fokus, dann erscheint sie wieder.", "Until then the email is out of Focus, then it comes back.")
		}
		ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Bold))
		label := a.tr("Wann? z. B. „fr 15 Uhr“", "When? e.g. “fri 3pm”")
		a.textInput(&a.when.text, func(v string) {
			if at, ok := whenparse.ParseWhen(v, clockNow()); ok && !at.Equal(a.when.at) {
				a.when.at = at
				a.notifyUI()
			}
		}).Placeholder(label).OnSubmit(a.confirmWhen).Label(label).Key("sl-text").Style(append(phoneTapHeight(), s.Width(s.Fill))...)
		picked := func(time.Time) { a.when.text = "" } // the inputs count now
		ui.Row().Key("sl-when").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			a.dateInput(&a.when.at, picked).Key("sl-date").Label(a.tr("Datum", "Date")).Style(s.Grow(1), s.MinWidth(0))
			a.timeInput(&a.when.at, picked).Key("sl-time").Label(a.tr("Uhrzeit", "Time")).Style(s.NoShrink(true))
		})
		ui.DynamicOn(a.strSig(&a.when.text).Get, func(string) {
			problem := a.whenProblem()
			ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
				if problem != "" {
					ui.Text(problem).Style(s.FontSize(12), s.TextColor(s.Palette.Danger)).Role(ui.RoleAlert)
				} else {
					ui.Text(a.formatSendAt(a.when.at)).Style(s.FontSize(12), s.FontWeight(s.Bold))
				}
				ui.Text(hint).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Justify(s.End)).Children(func() {
					ui.Button(a.tr("Abbrechen", "Cancel")).Key("sl-cancel").OnClick(func() {
						a.when = whenUI{}
						a.notifyUI()
					})
					ui.PrimaryButton(ok).Key("sl-ok").Disabled(problem != "").OnClick(a.confirmWhen)
				})
			})
		})
	})
}

// quickEvent reads a day or time out of the title of a new event.
func (a *App) quickEvent(title string) (whenparse.Event, bool) {
	if a.eventEditingID != "" {
		return whenparse.Event{}, false
	}
	day, _ := parseEventInput(a.eventStart)
	return whenparse.ParseEvent(title, clockNow(), day)
}

// applyQuickEvent moves the parts the title names: a repetition alone keeps day and time.
//
// It moves what the title says about day, time and repetition into the form
// (UI thread).
func (a *App) applyQuickEvent() {
	ev, ok := a.quickEvent(a.eventTitle)
	if !ok {
		return
	}
	a.eventTitle = ev.Title
	if ev.HasDay || ev.HasTime {
		a.eventStart, a.eventEnd = ev.Start.Format(eventInputLayout), ev.End.Format(eventInputLayout)
		a.eventAllDay = !ev.HasTime
		if a.eventAllDay { // the hour that shows when all-day is unticked
			a.eventEnd = ev.End.Add(time.Hour).Format(eventInputLayout)
		}
	}
	if ev.Repeat != whenparse.Once {
		a.eventRecurrence = int(ev.Repeat) // the form's choices have the same order
	}
	a.notifyUI()
}

// quickEventLabel is "Fr 18.09. 15:00–16:00 · wöchentlich".
func (a *App) quickEventLabel(ev whenparse.Event) string {
	var parts []string
	when := a.formatSendAt(ev.Start)
	switch {
	case ev.HasTime:
		end := "–" + ev.End.Format("15:04")
		if ev.End.YearDay() != ev.Start.YearDay() {
			end = " – " + a.formatSendAt(ev.End) // it goes on into another day
		}
		parts = append(parts, when+end)
	case ev.HasDay:
		parts = append(parts, strings.TrimSuffix(when, ev.Start.Format(" 15:04")), a.tr("ganztägig", "all day"))
	}
	if ev.Repeat != whenparse.Once {
		parts = append(parts, []string{"", a.tr("täglich", "daily"), a.tr("wöchentlich", "weekly"), a.tr("monatlich", "monthly"), a.tr("jährlich", "yearly")}[ev.Repeat])
	}
	return strings.Join(parts, " · ")
}

// renderEventTitleField is the title of the event form. For a new event it offers the day and time
// typed into it.
func (a *App) renderEventTitleField() {
	hint := a.tr("Titel…", "Title…")
	if a.eventEditingID == "" {
		hint = a.tr("Titel, gern mit Zeit: Kaffee mit Ali morgen 15 Uhr", "Title, with a time if you like: Coffee with Ali tomorrow 3pm")
	}
	a.textInput(&a.eventTitle).Placeholder(hint).OnSubmit(a.applyQuickEvent).Key("ev-title").Style(s.Width(s.Fill))
	ui.DynamicOn(a.strSig(&a.eventTitle).Get, func(title string) {
		ev, ok := a.quickEvent(title)
		if !ok {
			return
		}
		iconLabelBtn("ev-quick", iconCal, a.trf("Übernehmen: %s", "Use: %s", a.quickEventLabel(ev)), false,
			a.tr("Tag und Zeit aus dem Titel in den Termin übernehmen (Enter)", "Move the day and time from the title into the event (Enter)")).
			Style(append(phoneTapHeight(), s.Width(s.Fill))...).OnClick(a.applyQuickEvent)
	})
}
