package nativeui

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
)

// Quiet hours: no new-mail notifications at night or on weekends. Mails that arrive meanwhile are
// kept here (desktop) and announced together afterwards. Phones need no list: with the app open
// the user sees the mails, and the background task leaves its watermark where it is until the
// quiet time is over (mailengine.TakeNewInboxMail). The desktop list is lost when the app is
// closed meanwhile; the mails still count as unread.

// maxHeldMails bounds the mails kept for the summary.
const maxHeldMails = 500

// unreadChecker tells which mails are still there and unread.
type unreadChecker interface {
	StillUnread(ctx context.Context, ids []string) (map[string]bool, error)
}

var _ unreadChecker = (*mailengine.Engine)(nil)

// holdQuietMail reports whether m's notification has to wait, and remembers m (UI thread).
func (a *App) holdQuietMail(m backend.MessageHeader) bool {
	if !a.cfg.App.QuietHours.ActiveFor(m.AccountID, clockNow()) {
		return false
	}
	if a.notifyEnabled && !isMobileOS() && len(a.heldMails) < maxHeldMails {
		a.heldMails = append(a.heldMails, m)
	}
	return true
}

// releaseHeldMails announces the mails of a quiet time that is over (UI thread, every minute).
// Those read or removed meanwhile are left out.
func (a *App) releaseHeldMails() {
	if len(a.heldMails) == 0 {
		return
	}
	now := clockNow()
	var due, held []backend.MessageHeader
	for _, m := range a.heldMails {
		if a.cfg.App.QuietHours.ActiveFor(m.AccountID, now) {
			held = append(held, m)
		} else if !a.isQuietAccount(m.AccountID) {
			due = append(due, m)
		}
	}
	a.heldMails = held
	if len(due) == 0 || !a.notifyEnabled {
		return
	}
	uc, ok := a.opts.Direct.(unreadChecker)
	if !ok {
		a.announceMails(due)
		return
	}
	ids := make([]string, len(due))
	for i, m := range due {
		ids[i] = m.ID
	}
	a.goSafe("ui.quietHoursSummary", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		unread, err := uc.StillUnread(ctx, ids)
		a.emitUpdate(func() {
			if err == nil {
				due = slices.DeleteFunc(due, func(m backend.MessageHeader) bool { return !unread[m.ID] })
			}
			if a.notifyEnabled {
				a.announceMails(due)
			}
		})
	})
}

// announceMails raises one alert for msgs, which are not empty mails of quiet accounts (UI thread).
func (a *App) announceMails(msgs []backend.MessageHeader) {
	switch len(msgs) {
	case 0:
	case 1:
		a.pushMailAlert(msgs[0], false)
	default:
		newest := slices.MaxFunc(msgs, func(x, y backend.MessageHeader) int { return mailTime(x).Compare(mailTime(y)) })
		a.pushAlert(AlertItem{
			ID:        fmt.Sprintf("%s%d", alertMailBatchPrefix, clockNow().UnixNano()),
			Kind:      "mail",
			Title:     a.trf("%d neue E-Mails", "%d new emails", len(msgs)),
			Subtitle:  shortSender(newest.From),
			Body:      newest.Subject,
			CreatedAt: clockNow(),
		})
	}
}

func mailTime(m backend.MessageHeader) time.Time {
	t, _ := time.Parse(time.RFC3339, m.Date)
	return t
}

// changeQuietHours saves a change of the quiet hours at once, like the other notification
// settings (UI thread).
func (a *App) changeQuietHours(mutate func(*config.QuietHours)) {
	if cfg, err := a.updateConfig(func(c *config.Config) error {
		// The lists may be shared with a.cfg.
		c.App.QuietHours.Days = slices.Clone(c.App.QuietHours.Days)
		c.App.QuietHours.SkipAccounts = slices.Clone(c.App.QuietHours.SkipAccounts)
		mutate(&c.App.QuietHours)
		return nil
	}); err == nil {
		a.applyConfig(cfg)
	}
	a.notifyUI()
}

// halfHours are the times offered for a quiet time, and cur when it is another one.
func halfHours(cur string) []string {
	out := make([]string, 0, 49)
	for m := 0; m < 24*60; m += 30 {
		out = append(out, fmt.Sprintf("%02d:%02d", m/60, m%60))
	}
	if !slices.Contains(out, cur) {
		out = append(out, cur)
		slices.Sort(out)
	}
	return out
}

// renderQuietHoursSettings draws the rows in Settings → General → Notifications.
func (a *App) renderQuietHoursSettings(field func(key, label string, body func()), note func(string, style.Color)) {
	q := a.cfg.App.QuietHours
	field("set-quiet", a.tr("Ruhezeiten", "Quiet hours"), func() {
		on := q.Enabled
		configCheckbox(on, a.tr("Neue Mails zu festen Zeiten nicht melden", "No new-mail notifications at certain times"), func(v bool) {
			a.changeQuietHours(func(q *config.QuietHours) { q.Enabled = v })
		}).Key("set-quiet-c")
	})
	if !q.Enabled {
		return
	}
	start, end := q.Times()
	field("set-quiet-time", a.tr("Von – bis", "From – to"), func() {
		pick := func(key, cur, name string, set func(*config.QuietHours, string)) {
			a.selectValue(cur, halfHours(cur), func(v string) {
				a.changeQuietHours(func(q *config.QuietHours) {
					q.Start, q.End = q.Times()
					set(q, v)
				})
			}).Key(key).Label(name).Style(append([]style.Attr{style.Width(110)}, phoneTapHeight()...)...)
		}
		pick("set-quiet-from", start, a.tr("Ruhezeit ab", "Quiet from"), func(q *config.QuietHours, v string) { q.Start = v })
		pick("set-quiet-to", end, a.tr("Ruhezeit bis", "Quiet until"), func(q *config.QuietHours, v string) { q.End = v })
	})
	field("set-quiet-days", a.tr("Beginnt am", "Starts on"), func() {
		ui.Row().Style(style.Wrap(true), style.Gap(4), style.Grow(1), style.MinWidth(0)).Children(func() {
			short, long := weekdayShortDE, weekdayLongDE
			if a.uiLang() == "en" {
				short, long = weekdayShortEN, weekdayLongEN
			}
			for i := range short {
				day := (i + 1) % 7 // the names start on Monday, time.Weekday on Sunday
				on := q.OnDay(time.Weekday(day))
				togglePillBtn(fmt.Sprintf("set-quiet-day-%d", day), nil, short[i], on, long[i]).OnClick(func() {
					a.changeQuietHours(func(q *config.QuietHours) { toggleQuietDay(q, day) })
				})
			}
		})
	})
	if accs := a.cfg.Direct.Accounts; len(accs) > 1 {
		field("set-quiet-accs", a.tr("Gilt für", "Applies to"), func() {
			ui.Column().Style(style.Gap(4), style.Grow(1), style.MinWidth(0)).Children(func() {
				for _, acc := range accs {
					id, name := acc.ID, acc.Name
					if name == "" {
						name = acc.Email
					}
					on := !slices.Contains(q.SkipAccounts, id)
					configCheckbox(on, name, func(v bool) {
						a.changeQuietHours(func(q *config.QuietHours) {
							q.SkipAccounts = slices.DeleteFunc(q.SkipAccounts, func(s string) bool { return s == id })
							if !v {
								q.SkipAccounts = append(q.SkipAccounts, id)
							}
						})
					}).Key("set-quiet-acc-" + id).Style(phoneTapHeight()...)
				}
			})
		})
	}
	text := a.tr("Danach meldet eine Benachrichtigung, was noch ungelesen ist. Abruf, Zähler und Termin-Erinnerungen laufen weiter.",
		"Afterwards one notification tells what is still unread. Sync, the unread badge and event reminders carry on.")
	if start == end {
		text = a.tr("Gleiche Zeiten: 24 Stunden Ruhe. ", "Same times: quiet for 24 hours. ") + text
	}
	note(text, style.Palette.TextMuted)
}

// configCheckbox is a checkbox for a value that lives in the configuration (cf. selectValue).
func configCheckbox(on bool, label string, change func(bool)) ui.Element {
	sig := ui.NewSignal(on)
	el := ui.Checkbox(sig, label)
	el.OnChange(func() { change(sig.Peek()) })
	return el
}

// toggleQuietDay switches one weekday. The last one stays: no day would mean every day.
func toggleQuietDay(q *config.QuietHours, day int) {
	if len(q.Days) == 0 {
		q.Days = []int{0, 1, 2, 3, 4, 5, 6}
	}
	if i := slices.Index(q.Days, day); i < 0 {
		q.Days = append(q.Days, day)
	} else if len(q.Days) > 1 {
		q.Days = slices.Delete(q.Days, i, i+1)
	}
}
