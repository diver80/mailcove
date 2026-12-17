package nativeui

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

var (
	calHTMLBreakRE = regexp.MustCompile(`(?i)<br\s*/?>|</p>|</div>|</li>|</tr>`)
	// Only real tags (<p>, </a>, <br/>…) — NOT plain-text autolinks like
	// <https://teams.microsoft.com/…> used by Outlook/Teams invitations.
	calHTMLTagRE = regexp.MustCompile(`</?[a-zA-Z][a-zA-Z0-9]*(\s[^>]*)?/?>`)
	// Separator rules (Teams: "________________…").
	calRuleRE = regexp.MustCompile(`[_=─━]{4,}|-{5,}`)
)

func cleanEventPreviewText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = calHTMLBreakRE.ReplaceAllString(s, " ")
	s = calHTMLTagRE.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = calRuleRE.ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(s), " ")
}

func (a *App) isCalendarHidden(calID string) bool {
	if calID == "" || len(a.hiddenCalendars) == 0 {
		return false
	}
	return a.hiddenCalendars[calID]
}

func (a *App) setCalendarVisible(calID string, visible bool) {
	if calID == "" {
		return
	}
	if visible {
		delete(a.hiddenCalendars, calID)
	} else {
		if a.hiddenCalendars == nil {
			a.hiddenCalendars = make(map[string]bool)
		}
		a.hiddenCalendars[calID] = true
	}
	a.persistHiddenCalendars()
}

func (a *App) setAllCalendarsVisible(visible bool) {
	if visible {
		a.hiddenCalendars = nil
	} else {
		if a.hiddenCalendars == nil {
			a.hiddenCalendars = make(map[string]bool, len(a.calendars))
		}
		for _, cal := range a.calendars {
			a.hiddenCalendars[cal.ID] = true
		}
	}
	a.persistHiddenCalendars()
}

func calendarViewModeFromName(name string) int {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "month":
		return 0
	case "week":
		return 1
	case "day":
		return 2
	case "agenda":
		return 3
	default:
		return 2 // Day view with live current-time line as default
	}
}

func calendarViewNameFromMode(mode int) string {
	switch mode {
	case 0:
		return "month"
	case 1:
		return "week"
	case 3:
		return "agenda"
	default:
		return "day"
	}
}

func (a *App) persistCalendarView() {
	view := calendarViewNameFromMode(a.calViewMode)
	a.cfg.App.CalendarView = view
	if a.opts.ConfigSaver == nil {
		return
	}
	if cfg, err := a.updateConfig(func(c *config.Config) error {
		c.App.CalendarView = view
		return nil
	}); err == nil {
		a.cfg = cfg
	}
}

func (a *App) persistHiddenCalendars() {
	var hidden []string
	for id, off := range a.hiddenCalendars {
		if off && id != "" {
			hidden = append(hidden, id)
		}
	}
	sort.Strings(hidden)
	a.cfg.App.HiddenCalendars = hidden
	if a.opts.ConfigSaver == nil {
		return
	}
	if cfg, err := a.updateConfig(func(c *config.Config) error {
		c.App.HiddenCalendars = hidden
		return nil
	}); err == nil {
		a.cfg = cfg
	}
}

func (a *App) visibleCalendarCount() (visible, total int) {
	total = len(a.calendars)
	for _, cal := range a.calendars {
		if !a.isCalendarHidden(cal.ID) {
			visible++
		}
	}
	return visible, total
}

func (a *App) calendarFilterButtonLabel() string {
	vis, total := a.visibleCalendarCount()
	if total == 0 || vis == total {
		return a.tr("Alle Kalender", "All Calendars")
	}
	if vis == 0 {
		return a.tr("Keine Kalender", "No Calendars")
	}
	if vis == 1 {
		for _, cal := range a.calendars {
			if !a.isCalendarHidden(cal.ID) {
				return truncateText(cal.Name, 18)
			}
		}
	}
	return a.trf("%d / %d Kalender", "%d / %d Calendars", vis, total)
}

func (a *App) renderCalendarFilterButton() {
	vis, total := a.visibleCalendarCount()
	filtered := total > 0 && vis < total

	btn := ui.ButtonBase().Key("tb-cal-filter").Style(style.Width(175), style.Padding(5, 10), style.Radius(7), style.Background(style.Palette.
		Background), style.BorderWidth(1), style.BorderColor(style.Palette.
		Border)).Label(a.calendarFilterButtonLabel())
	if filtered {
		btn.Style(style.BorderWidth(1), style.BorderColor(style.Palette.Accent))
	}
	btn.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Icon(iconCal).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
			ui.Text(a.calendarFilterButtonLabel()).Style(style.FontSize(12), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			ui.Icon(iconChevronDn).Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
		})
	})
	calFltSig := a.watchedBoolSig(&a.calFilterOpen, true)
	btn.OnClick(func() {
		next := !calFltSig.Peek()
		a.calFilterOpen = next
		calFltSig.Set(next)
	})

	ui.Popover(btn, calFltSig, func(panel ui.Element) {
		ui.Column().Style(style.Width(280), style.MaxHeight(360), style.Padding(10), style.Gap(8)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Text(a.tr("Kalender auswählen", "Select Calendars")).Style(style.FontSize(12), style.FontWeight(style.Bold), style.Grow(1))
				ui.Button(a.tr("Alle", "All")).Key("cal-flt-all").Style(style.Padding(2, 7)).OnClick(func() {
					a.setAllCalendarsVisible(true)
					a.notifyUI()
				})
				ui.Button(a.tr("Keine", "None")).Key("cal-flt-none").Style(style.Padding(2, 7)).OnClick(func() {
					a.setAllCalendarsVisible(false)
					a.notifyUI()
				})
			})
			ui.Divider()
			ui.ScrollView().Key("cal-flt-scroll").TrackScroll(a.scrollState("cal-flt-scroll")).Style(style.MaxHeight(280), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
					for _, cal := range a.calendars {
						calCopy := cal
						chkSig := ui.NewSignal(!a.isCalendarHidden(calCopy.ID))
						clr := style.Palette.Accent
						if parsed, ok := parseHexColorUI(calCopy.Color); ok {
							clr = parsed
						}
						ui.Row().Key("cal-flt-row-"+calCopy.ID).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Padding(2, 4)).Children(func() {
							ui.Box().Style(style.Width(9), style.Height(9), style.Radius(5), style.Background(clr), style.NoShrink(true))
							ui.Checkbox(chkSig, calCopy.Name).Key("cal-flt-chk-" + calCopy.ID).OnChange(func() {
								a.setCalendarVisible(calCopy.ID, chkSig.Peek())
								a.notifyUI()
							})
						})
					}
				})
			})
		})
	})

}

// filteredCalendarEvents applies both the multi-select calendar filter and calSearchQuery
// so Month, Week, Agenda, and Search always stay in sync.
func (a *App) filteredCalendarEvents() []backend.CalendarEvent {
	q := strings.ToLower(strings.TrimSpace(a.calSearchQuery))
	terms := strings.Fields(q)
	out := make([]backend.CalendarEvent, 0, len(a.events))
	for _, ev := range a.events {
		if a.isCalendarHidden(ev.CalendarID) {
			continue
		}
		if len(terms) > 0 {
			hay := strings.ToLower(ev.Title + " " + ev.Location + " " + cleanEventPreviewText(ev.Description) + " " + ev.Calendar)
			matched := true
			for _, term := range terms {
				if !strings.Contains(hay, term) {
					matched = false
					break
				}
			}
			if !matched {
				continue
			}
		}
		out = append(out, ev)
	}
	return out
}

var monthNamesDE = [...]string{
	"", "Januar", "Februar", "März", "April", "Mai", "Juni",
	"Juli", "August", "September", "Oktober", "November", "Dezember",
}

var monthNamesEN = [...]string{
	"", "January", "February", "March", "April", "May", "June",
	"July", "August", "September", "October", "November", "December",
}

var weekdayShortDE = [...]string{"Mo", "Di", "Mi", "Do", "Fr", "Sa", "So"}
var weekdayShortEN = [...]string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
var weekdayLongDE = [...]string{"Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag", "Sonntag"}
var weekdayLongEN = [...]string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

func (a *App) calColorForEvent(ev backend.CalendarEvent, fallback style.Color) style.Color {
	for _, cal := range a.calendars {
		if cal.ID == ev.CalendarID && strings.HasPrefix(cal.Color, "#") {
			if c, ok := parseHexColorUI(cal.Color); ok {
				return c
			}
		}
	}
	return fallback
}

func parseHexColorUI(hex string) (style.Color, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) != 6 {
		return style.Color{}, false
	}
	r, err1 := strconv.ParseUint(s[0:2], 16, 8)
	g, err2 := strconv.ParseUint(s[2:4], 16, 8)
	b, err3 := strconv.ParseUint(s[4:6], 16, 8)
	if err1 != nil || err2 != nil || err3 != nil {
		return style.Color{}, false
	}
	return style.RGB(uint8(r), uint8(g), uint8(b)), true
}

func (a *App) ensureCalCursor() time.Time {
	if a.calCursor.IsZero() {
		a.calCursor = clockNow()
	}
	return a.calCursor
}

func (a *App) stepCalendar(ctx context.Context, delta int) {
	cur := a.ensureCalCursor()
	switch a.calViewMode {
	case 0: // Month
		a.calCursor = time.Date(cur.Year(), cur.Month()+time.Month(delta), 1, 12, 0, 0, 0, cur.Location())
	case 1: // Week
		a.calCursor = cur.AddDate(0, 0, delta*7)
	case 2: // Day
		a.calCursor = cur.AddDate(0, 0, delta)
		a.calDayScrolledKey = ""
	default:
		a.calCursor = cur.AddDate(0, 0, delta*max(a.calDays, 7))
	}
	a.calMiniCursor = time.Date(a.calCursor.Year(), a.calCursor.Month(), 1, 12, 0, 0, 0, a.calCursor.Location())
	a.RefreshAll(ctx)
}

func (a *App) calendarPeriodLabel() string {
	cur := a.ensureCalCursor()
	if a.calViewMode == 0 {
		m := monthNamesDE[cur.Month()]
		if a.uiLang() == "en" {
			m = monthNamesEN[cur.Month()]
		}
		return fmt.Sprintf("%s %d", m, cur.Year())
	}
	if a.calViewMode == 1 {
		offset := (int(cur.Weekday()) + 6) % 7
		mon := time.Date(cur.Year(), cur.Month(), cur.Day()-offset, 0, 0, 0, 0, cur.Location())
		sun := mon.AddDate(0, 0, 6)
		_, kw := mon.ISOWeek()
		prefix := "KW"
		if a.uiLang() == "en" {
			prefix = "W"
		}
		return fmt.Sprintf("%s %d · %02d.%02d. – %02d.%02d.%d", prefix, kw, mon.Day(), int(mon.Month()), sun.Day(), int(sun.Month()), sun.Year())
	}
	if a.calViewMode == 2 {
		wdIdx := (int(cur.Weekday()) + 6) % 7
		kwLbl := a.calendarWeekLabel(cur)
		if a.uiLang() == "en" {
			if a.isPhone() {
				return fmt.Sprintf("%s, %s %d · %s", weekdayShortEN[wdIdx], monthNamesEN[cur.Month()][:3], cur.Day(), kwLbl)
			}
			return fmt.Sprintf("%s, %s %d, %d · %s", weekdayLongEN[wdIdx], monthNamesEN[cur.Month()], cur.Day(), cur.Year(), kwLbl)
		}
		if a.isPhone() {
			return fmt.Sprintf("%s, %02d.%02d.%d · %s", weekdayShortDE[wdIdx], cur.Day(), int(cur.Month()), cur.Year(), kwLbl)
		}
		return fmt.Sprintf("%s, %d. %s %d · %s", weekdayLongDE[wdIdx], cur.Day(), monthNamesDE[cur.Month()], cur.Year(), kwLbl)
	}
	return a.tr("Kalender & Termine", "Calendar & Events")
}

func (a *App) calendarWeekLabel(day time.Time) string {
	_, kw := day.ISOWeek()
	if a.uiLang() == "en" {
		return fmt.Sprintf("W%d", kw)
	}
	return fmt.Sprintf("KW %d", kw)
}

func (a *App) recurrenceBadgeText(ev backend.CalendarEvent) string {
	recIdx, _, _ := parseEventRRule(ev.RecurrenceRule)
	switch recIdx {
	case 1:
		return a.tr("Täglich", "Daily")
	case 2:
		return a.tr("Wöchentlich", "Weekly")
	case 3:
		return a.tr("Monatlich", "Monthly")
	case 4:
		return a.tr("Jährlich", "Yearly")
	default:
		return a.tr("Serie", "Recurring")
	}
}

func (a *App) renderCalendarWorkspace() {
	a.ensureCalCursor()

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
		// Top toolbar: title + view switcher + navigation + actions
		ui.Row().Style(style.Width(style.Fill), style.Padding(10, 16), style.Gap(8), style.Align(style.Center), style.Wrap(true), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Text(a.calendarPeriodLabel()).Style(style.FontSize(15), style.FontWeight(style.Bold), style.MinWidth(160))

			// Navigation buttons (Month / Week / Day)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.calViewMode == 0 || a.calViewMode == 1 || a.calViewMode == 2 {
				ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
					iconBtn("", iconChevronLt, a.tr("Zurück", "Previous"), style.Color{}, false).Style(style.Padding(5, 7)).OnClick(func() {
						a.stepCalendar(context.Background(), -1)
					})
					// TODO(mygo 1.0): this handler changes a.calCursor, a.calMiniCursor, a.calDayScrolledKey, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(a.tr("Heute", "Today")).Key("cal-today").Style(style.Padding(4, 10)).OnClick(func() {
						a.calCursor = clockNow()
						a.calMiniCursor = time.Date(a.calCursor.Year(), a.calCursor.Month(), 1, 12, 0, 0, 0, a.calCursor.Location())
						a.calDayScrolledKey = ""
						a.RefreshAll(context.Background())
					})
					// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
					iconBtn("", iconChevronRt, a.tr("Weiter", "Next"), style.Color{}, false).Style(style.Padding(5, 7)).OnClick(func() {
						a.stepCalendar(context.Background(), 1)
					})
				})
			} else {
				winIdx := 1
				switch a.calDays {
				case 7:
					winIdx = 0
				case 30:
					winIdx = 2
				}
				winSig := ui.NewSignal(winIdx)
				ui.Segmented(winSig, a.tr("7 Tage", "7 Days"), a.tr("14 Tage", "14 Days"), a.tr("30 Tage", "30 Days")).Key("cal-days").OnChange(func() {
					switch winSig.Peek() {
					case 0:
						a.calDays = 7
					case 2:
						a.calDays = 30
					default:
						a.calDays = 14
					}
					a.RefreshAll(context.Background())
					a.notifyUI()
				})
			}

			ui.Spacer()

			// Mode switcher: Month | Week | Day | Agenda
			a.pillTabs("cal-mode", &a.calViewMode, []string{a.tr("Monat", "Month"), a.tr("Woche", "Week"), a.tr("Tag", "Day"), a.tr("Agenda", "Agenda")}, false, false, func(mode int) {
				if mode == 2 {
					a.calDayScrolledKey = ""
				}
				a.persistCalendarView()
				a.RefreshAll(context.Background())
			})

			if a.isDirectMode() {
				iconBtn("cal-sync", iconRefresh, a.tr("Kalender synchronisieren", "Sync calendars"), style.Color{}, false).OnClick(func() {
					defer a.notifyUI()
					a.syncDirectCalendarsNow(context.Background())
				})
				iconLabelBtn("cal-direct", iconCal, a.tr("Google / .ics", "Google / .ics"), false, a.tr("Google Kalender & iCal-Abos verwalten", "Manage Google Calendar & iCal feeds")).OnClick(func() {
					a.OpenDirectModal(1)
					a.notifyUI()
				})
			}
			if !a.readOnly || a.isDirectMode() {
				iconLabelBtn("cal-new", iconCalPlus, a.tr("Neuer Termin", "New Event"), true, a.tr("Neuen Kalendereintrag anlegen", "Create new calendar event")).OnClick(func() {
					a.OpenNewEventModal(nil)
					a.notifyUI()
				})
			}
		})

		if !a.engineReady {
			a.renderOfflineBanner()
			return
		}

		if a.isPhone() {
			ui.Row().Key("ph-cal-tools").Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8), style.Align(style.Center), style.Background(style.Palette.Surface), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				sf := a.searchField(&a.calSearchQuery, func(q string) {
					curQ := strings.TrimSpace(q)
					if (curQ != "" && a.lastCalSearch == "") || (curQ == "" && a.lastCalSearch != "") {
						a.lastCalSearch = curQ
						a.RefreshAll(context.Background())
					}
					a.notifyUI()
				}).Placeholder(a.tr("Termine durchsuchen", "Search calendar"))
				sf.OnSubmit(func() {
					a.lastCalSearch = strings.TrimSpace(a.calSearchQuery)
					a.RefreshAll(context.Background())
				})
				sf.Key("ph-cal-search").Style(style.Grow(1))
				if len(a.calendars) > 0 {
					a.renderCalendarFilterButton()
				}
			})
		}

		filteredEvents := a.filteredCalendarEvents()
		q := strings.TrimSpace(a.calSearchQuery)
		visCal, totalCal := a.visibleCalendarCount()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if q != "" || (totalCal > 0 && visCal < totalCal) {
			ui.Row().Key("cal-filter-bar").Style(style.Width(style.Fill), style.Padding(6, 16), style.Gap(8), style.Align(style.Center), style.Background(style.Palette.Surface), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				var parts []string
				if q != "" {
					parts = append(parts, a.trf("Suche „%s“: %d Treffer", "Search “%s”: %d matches", q, len(filteredEvents)))
				}
				if totalCal > 0 && visCal < totalCal {
					parts = append(parts, a.trf("%d / %d Kalender aktiv", "%d / %d calendars shown", visCal, totalCal))
				}
				ui.Text(strings.Join(parts, " · ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
				if q != "" {
					// TODO(mygo 1.0): this handler changes a.calSearchQuery, a.lastCalSearch, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(a.tr("Suche leeren", "Clear Search")).Key("cal-clr-q").Style(style.Padding(2, 8)).OnClick(func() {
						a.calSearchQuery = ""
						a.lastCalSearch = ""
						a.RefreshAll(context.Background())
					})
				}
				if totalCal > 0 && visCal < totalCal {
					ui.Button(a.tr("Alle Kalender", "All Calendars")).Key("cal-clr-cals").Style(style.Padding(2, 8)).OnClick(func() {
						defer a.notifyUI()
						a.setAllCalendarsVisible(true)
					})
				}
			})
		}

		// Group filtered events by every local day YYYY-MM-DD they overlap.
		byDay := make(map[string][]backend.CalendarEvent)
		for _, ev := range filteredEvents {
			for _, dk := range eventDayKeys(ev) {
				byDay[dk] = append(byDay[dk], ev)
			}
		}
		for dk := range byDay {
			evs := byDay[dk]
			sort.SliceStable(evs, func(i, j int) bool {
				if evs[i].AllDay != evs[j].AllDay {
					return evs[i].AllDay
				}
				return evs[i].Start < evs[j].Start
			})
			byDay[dk] = evs
		}

		switch a.calViewMode {
		case 0:
			a.renderCalendarMonthGrid(byDay)
		case 1:
			a.renderCalendarWeekGrid(byDay)
		case 2:
			a.renderCalendarDayView(byDay)
		default:
			a.renderCalendarAgendaList(byDay)
		}
	})
}

func (a *App) renderCalendarMonthGrid(byDay map[string][]backend.CalendarEvent) {
	cur := a.ensureCalCursor()
	loc := cur.Location()
	firstOfMonth := time.Date(cur.Year(), cur.Month(), 1, 0, 0, 0, 0, loc)
	offset := (int(firstOfMonth.Weekday()) + 6) % 7 // Monday = 0
	gridStart := firstOfMonth.AddDate(0, 0, -offset)
	todayKey := clockNow().Format("2006-01-02")

	// Determine 5 or 6 week rows needed
	daysInMonth := firstOfMonth.AddDate(0, 1, -1).Day()
	numWeeks := 5
	if offset+daysInMonth > 35 {
		numWeeks = 6
	}

	weekdays := weekdayShortDE
	if a.uiLang() == "en" {
		weekdays = weekdayShortEN
	}

	nowISOYear, nowISOWK := clockNow().ISOWeek()

	monthGrid := func() {
		col := ui.Column().Style(style.Gap(6), style.Grow(1), style.MinHeight(0))
		if a.isPhone() {
			col.Style(style.MinWidth(748))
		} else {
			col.Style(style.Width(style.Fill))
		}
		col.Children(func() {
			// KW gutter + 7-column weekday header
			ui.Row().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				ui.Box().Key("cal-wd-kw").Style(style.Width(48), style.NoShrink(true), style.Padding(2, 4), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text(a.tr("KW", "Wk")).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(withAlpha(style.Palette.TextMuted, 0.75)), style.SingleLine(true))
				})
				for i, wd := range weekdays {
					clr := style.Palette.TextMuted
					if i >= 5 {
						clr = withAlpha(style.Palette.TextMuted, 0.75)
					}
					ui.Box().Key("cal-wd-"+wd).Style(style.Grow(1), style.MinWidth(0), style.Padding(2, 6)).Children(func() {
						ui.Text(wd).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(clr))
					})
				}
			})

			// Scrollable week rows
			ui.ScrollView().Key("cal-month-scroll").TrackScroll(ensureScroll(&a.widgets.calScroll)).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					for w := 0; w < numWeeks; w++ {
						weekIdx := w
						weekStart := gridStart.AddDate(0, 0, weekIdx*7)
						isoYear, kw := weekStart.ISOWeek()
						isCurrentWeek := isoYear == nowISOYear && kw == nowISOWK
						kwLbl := a.calendarWeekLabel(weekStart)
						ui.Row().Key(fmt.Sprintf("cal-wk-%d", weekIdx)).Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
							ui.Column().Key(fmt.Sprintf("cal-kw-col-%d", weekIdx)).Style(style.Width(48), style.NoShrink(true), style.Padding(4, 0, 0, 0), style.Align(style.Center)).Children(func() {
								kwBg := withAlpha(style.Palette.Surface, 0.65)
								kwBorder := style.Palette.Border
								kwFg := style.Palette.TextMuted
								if isCurrentWeek {
									kwBg = withAlpha(style.Palette.Accent, 0.18)
									kwBorder = withAlpha(style.Palette.Accent, 0.5)
									kwFg = style.Palette.Accent
								}
								kwBtn := ui.ButtonBase().Key(fmt.Sprintf("cal-kw-%d", weekIdx)).Style(style.Width(style.Fill), style.Padding(4, 3), style.Radius(6), style.Background(kwBg), style.BorderWidth(1), style.BorderColor(kwBorder), style.Align(style.Center), style.Justify(style.Center)).
									Label(kwLbl).Tooltip(a.trf("Woche %d öffnen", "Open week %d", kw))
								kwBtn.Children(func() {
									txt := ui.Text(kwLbl).Style(style.FontSize(10.5), style.TextColor(kwFg), style.SingleLine(true))
									if isCurrentWeek {
										txt.Style(style.FontWeight(style.Bold))
									}
								})
								kwBtn.OnClick(func() {
									a.calCursor = weekStart
									a.calMiniCursor = time.Date(weekStart.Year(), weekStart.Month(), 1, 12, 0, 0, 0, loc)
									a.calViewMode = 1
									a.persistCalendarView()
									a.RefreshAll(context.Background())
									a.notifyUI()
								})
							})
							for d := 0; d < 7; d++ {
								day := gridStart.AddDate(0, 0, weekIdx*7+d)
								dk := day.Format("2006-01-02")
								inMonth := day.Month() == cur.Month()
								isToday := dk == todayKey
								dayEvents := byDay[dk]

								cellBg := style.Palette.Surface
								if !inMonth {
									cellBg = withAlpha(style.Palette.Surface, 0.45)
								}
								cellBorder := style.Palette.Border
								if isToday {
									cellBorder = style.Palette.Accent
								}

								ui.Column().Key("cal-cell-"+dk).Style(style.Grow(1), style.MinWidth(0), style.MinHeight(106), style.Padding(6), style.Radius(8), style.Background(cellBg), style.BorderWidth(1), style.BorderColor(cellBorder), style.Gap(4)).Children(func() {
									// Day header row: day number + quick "+" button
									ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
										numText := fmt.Sprintf("%d", day.Day())
										if isToday {
											ui.Box().Style(style.Padding(1, 7), style.Radius(10), style.Background(style.Palette.Accent)).Children(func() {
												ui.Text(numText).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.RGB(255, 255, 255)))
											})
										} else {
											numClr := style.Palette.Text
											if !inMonth {
												numClr = style.Palette.TextMuted
											}
											ui.Text(numText).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(numClr))
										}
										ui.Spacer()
										if !a.readOnly || a.isDirectMode() {
											dayCopy := day
											ui.Button("+").Key("cal-add-"+dk).Style(style.Padding(0, 5), style.Background(style.Transparent), style.BorderWidth(0), style.BorderColor(style.Transparent), style.TextColor(style.Palette.TextMuted)).OnClick(func() {
												a.OpenNewEventOnDate(dayCopy)
											})
										}
									})

									// Up to 3 event chips per cell
									const maxChips = 3
									for idx, ev := range dayEvents {
										if idx >= maxChips {
											extra := len(dayEvents) - maxChips
											// TODO(mygo 1.0): this handler changes a.calDayScrolledKey, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
											ui.Button(a.trf("+%d weitere", "+%d more", extra)).Key("cal-more-"+dk).Style(style.Padding(1, 4), style.Background(style.Transparent), style.BorderWidth(0), style.BorderColor(style.Transparent), style.TextColor(style.Palette.Accent)).OnClick(func() {
												a.calCursor = day
												a.calMiniCursor = time.Date(day.Year(), day.Month(), 1, 12, 0, 0, 0, loc)
												a.calViewMode = 2 // Jump straight to Day view for this day
												a.calDayScrolledKey = ""
												a.persistCalendarView()
												a.RefreshAll(context.Background())
											})
											break
										}
										evCopy := ev
										evClr := a.calColorForEvent(evCopy, style.Palette.Accent)
										lbl := evCopy.Title
										if !evCopy.AllDay {
											if st, err := parseEventTime(evCopy.Start); err == nil {
												lbl = st.Local().Format("15:04") + " " + lbl
											}
										}
										if evCopy.IsRecurring || evCopy.RecurrenceRule != "" {
											lbl = "↻ " + lbl
										}
										// TODO(mygo 1.0): .Background(withAlpha(evClr, 0.16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										// TODO(mygo 1.0): .Border(withAlpha(evClr, 0.45)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										chip := ui.Button(truncateText(lbl, 30)).Key(fmt.Sprintf("cal-chip-%s-%d", dk, idx)).
											Style(style.Width(style.Fill), style.Padding(2, 5), style.Radius(4), style.Background(withAlpha(evClr, 0.16)), style.BorderWidth(1), style.BorderColor(withAlpha(evClr, 0.45)), style.TextColor(style.Palette.
												Text))
										chip.OnClick(func() {
											a.OpenEventDetails(evCopy)
										})
									}
								})
							}
						})
					}
				})
			})
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.isPhone() {
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(8, 10)).Key("cal-month-hscroll").TrackScroll(a.scrollState("cal-month-hscroll")).Children(monthGrid)
		return
	}
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(10, 14)).Children(monthGrid)
}

func (a *App) renderCalendarWeekGrid(byDay map[string][]backend.CalendarEvent) {
	cur := a.ensureCalCursor()
	loc := cur.Location()
	offset := (int(cur.Weekday()) + 6) % 7
	weekStart := time.Date(cur.Year(), cur.Month(), cur.Day()-offset, 0, 0, 0, 0, loc)
	todayKey := clockNow().Format("2006-01-02")

	weekdays := weekdayShortDE
	if a.uiLang() == "en" {
		weekdays = weekdayShortEN
	}

	// Precompute days, all-day events and the timed events laid out like the day view.
	days := make([]time.Time, 7)
	dayKeys := make([]string, 7)
	allDay := make([][]backend.CalendarEvent, 7)
	blocks := make([][]dayEventBlock, 7)
	firstMin := float32(-1)
	for d := 0; d < 7; d++ {
		days[d] = weekStart.AddDate(0, 0, d)
		dayKeys[d] = days[d].Format("2006-01-02")
		for _, ev := range byDay[dayKeys[d]] {
			if ev.AllDay {
				allDay[d] = append(allDay[d], ev)
			}
		}
		blocks[d] = layoutDayEvents(byDay[dayKeys[d]], days[d])
		if len(blocks[d]) > 0 && (firstMin < 0 || blocks[d][0].startMin < firstMin) {
			firstMin = blocks[d][0].startMin
		}
	}

	const gutterW float32 = 52
	const hourHeight float32 = 48
	const minuteH = hourHeight / 60
	const totalHeight = 24*hourHeight + 12
	now := clockNow().In(loc)
	nowY := (float32(now.Hour()*60+now.Minute()) + float32(now.Second())/60) * minuteH
	todayIdx := -1
	for d := range dayKeys {
		if dayKeys[d] == todayKey {
			todayIdx = d
		}
	}

	// Scroll once per week to the start of the working day (07:00), or earlier when an event of
	// the week starts earlier: a week is read from the morning on, unlike a single day.
	if wk := "wk:" + dayKeys[0]; a.calDayScrolledKey != wk {
		a.calDayScrolledKey = wk
		targetY := 7*hourHeight - hourHeight/4
		if firstMin >= 0 && firstMin*minuteH-hourHeight/4 < targetY {
			targetY = firstMin*minuteH - hourHeight/4
		}
		ensureScroll(&a.widgets.calWeekScroll).ScrollTo(0, max(0, min(targetY, totalHeight-360)))
	}

	colWeight := func(d int) float32 {
		wd := days[d].Weekday()
		if (wd == time.Saturday || wd == time.Sunday) && len(blocks[d]) == 0 && len(allDay[d]) == 0 {
			return 0.65
		}
		return 1
	}

	weekGrid := func() {
		col := ui.Column().Style(style.Gap(0), style.Grow(1), style.MinHeight(0))
		if a.isPhone() {
			col.Style(style.MinWidth(740))
		} else {
			col.Style(style.Width(style.Fill))
		}
		col.Children(func() {
			// Open frameless day headers (Cron / Notion Calendar aesthetic): KW in gutter,
			// weekday + day number with an accent pill for today.
			ui.Row().Style(style.Width(style.Fill), style.Gap(0), style.Align(style.Center), style.Padding(4, 0, 6, 0), style.BorderColor(withAlpha(style.Palette.
				Border, 0.7)), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Box().Key("cal-wk-kw").Style(style.Width(gutterW), style.NoShrink(true), style.Padding(2, 4), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text(a.calendarWeekLabel(days[0])).Style(style.FontSize(10.5), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				})
				for d := 0; d < 7; d++ {
					dayCopy := days[d]
					isToday := dayKeys[d] == todayKey
					ui.Row().Key("cal-wkhdr-"+dayKeys[d]).Style(style.Grow(colWeight(d)), style.Basis(0), style.MinWidth(0), style.Padding(2, 6), style.BorderColor(withAlpha(style.Palette.
						Border, 0.35)), style.Align(style.Center), style.BorderWidth(0, 0, 0, 1)).Children(func() {
						dayBtn := ui.ButtonBase().Key("cal-wkday-"+dayKeys[d]).Style(
							style.Gap(5), style.Padding(2, 4), style.Radius(6), style.Align(style.Center),
							style.Hover(style.Background(style.Palette.SurfaceHover)),
						).Label(fmt.Sprintf("%s %02d.%02d.", weekdays[d], dayCopy.Day(), int(dayCopy.Month()))).
							Tooltip(a.tr("Zur Tagesansicht wechseln", "Open day view"))
						dayBtn.Children(func() {
							wdClr := style.Palette.TextMuted
							if isToday {
								wdClr = style.Palette.Accent
							}
							ui.Text(weekdays[d]).Style(style.FontSize(11), style.TextColor(wdClr), style.SingleLine(true))
							if isToday {
								ui.Box().Style(style.Padding(1, 6), style.Radius(999), style.Background(style.Palette.Accent), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
									ui.Textf("%d", dayCopy.Day()).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.TextColor(style.Palette.AccentText), style.SingleLine(true))
								})
							} else {
								ui.Textf("%d", dayCopy.Day()).Style(style.FontSize(12), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.TextColor(style.Palette.Text), style.SingleLine(true))
							}
						})
						// TODO(mygo 1.0): this handler changes a.calCursor, a.calMiniCursor, a.calViewMode, a.calDayScrolledKey, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						dayBtn.OnClick(func() {
							a.calCursor = dayCopy
							a.calMiniCursor = time.Date(dayCopy.Year(), dayCopy.Month(), 1, 12, 0, 0, 0, loc)
							a.calViewMode = 2
							a.calDayScrolledKey = ""
							a.persistCalendarView()
							a.RefreshAll(context.Background())
						})
						ui.Spacer()
						if !a.readOnly || a.isDirectMode() {
							ui.Button("+").Key("cal-wkadd-"+dayKeys[d]).Style(style.Padding(0, 4), style.Background(style.Transparent), style.BorderWidth(0), style.BorderColor(style.Transparent), style.TextColor(withAlpha(style.Palette.TextMuted, 0.7))).OnClick(func() {
								a.OpenNewEventOnDate(dayCopy)
							})
						}
					})
				}
			})

			// All-day strip (shown if any all-day event exists in this week)
			hasAllDay := false
			for d := 0; d < 7; d++ {
				if len(allDay[d]) > 0 {
					hasAllDay = true
					break
				}
			}
			if hasAllDay {
				ui.Row().Style(style.Width(style.Fill), style.Gap(0), style.Padding(4, 0), style.Align(style.Start), style.BorderColor(withAlpha(style.Palette.
					Border, 0.65)), style.BorderWidth(0, 0, 1, 0)).Children(func() {
					ui.Box().Style(style.Width(gutterW), style.NoShrink(true), style.Padding(2, 6, 2, 2)).Children(func() {
						ui.Text(a.tr("Ganztag", "All-day")).Style(style.FontSize(10), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
					for d := 0; d < 7; d++ {
						// TODO(mygo 1.0): .Grow(colWeight(d)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Grow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Column().Key(fmt.Sprintf("cal-wkad-%d", d)).Style(style.Grow(colWeight(d)), style.Basis(0), style.MinWidth(0), style.Padding(0, 3), style.Gap(3), style.BorderColor(withAlpha(style.Palette.
							Border, 0.35)), style.BorderWidth(0, 0, 0, 1)).Children(func() {
							for idx, ev := range allDay[d] {
								evCopy := ev
								evClr := a.calColorForEvent(evCopy, style.Palette.Accent)
								// TODO(mygo 1.0): .Background(withAlpha(evClr, 0.18)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								chip := ui.ButtonBase().Key(fmt.Sprintf("cal-wkad-ev-%d-%d", d, idx)).
									Style(style.Width(style.Fill), style.Radius(4), style.Background(withAlpha(evClr, 0.18)), style.Overflow(style.Clip)).Label(evCopy.Title)
								chip.Children(func() {
									ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
										// TODO(mygo 1.0): .Background(evClr) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Box().Style(style.Width(3), style.Height(20), style.Background(evClr), style.NoShrink(true))
										ui.Text(truncateText(evCopy.Title, 22)).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.Text), style.Padding(2, 5), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
									})
								})
								chip.OnClick(func() {
									a.OpenEventDetails(evCopy)
								})
							}
						})
					}
				})
			}

			// Seamless 24-hour timeline: flush hairline columns, muted off-hours, borderless
			// tinted event cards with 3px accent bar, and crisp current-time indicator.
			nowClr := style.Palette.Danger
			ui.ScrollView().Key("cal-week-scroll").TrackScroll(ensureScroll(&a.widgets.calWeekScroll)).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
				ui.Row().Key("cal-week-grid-"+dayKeys[0]).Style(style.Width(style.Fill), style.Height(totalHeight), style.Gap(0), style.Align(style.Start)).Children(func() {
					ui.Box().Key("cal-wk-gutter").Style(style.Width(gutterW), style.Height(totalHeight), style.NoShrink(true)).Children(func() {
						for h := 0; h < 24; h++ {
							y := float32(h) * hourHeight
							if todayIdx >= 0 && y-nowY > -12 && y-nowY < 12 {
								continue
							}
							// TODO(mygo 1.0): .Top(max(1, y-7)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Textf("%02d:00", h).Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(withAlpha(style.Palette.TextMuted, 0.78)), style.Position(style.Absolute), style.Top(max(1, y-7)), style.Right(7))
						}
						if todayIdx >= 0 {
							// TODO(mygo 1.0): .Top(max(0, min(nowY-9, totalHeight-18))) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Box().Key("cal-wk-now-badge").
								Style(style.Position(style.Absolute), style.Top(max(0, min(nowY-9, totalHeight-18))), style.Left(4), style.Right(4), style.ZIndex(30), style.Padding(1, 4), style.Radius(4), style.Background(nowClr), style.Align(style.Center), style.Justify(style.Center)).
								Children(func() {
									ui.Text(now.Format("15:04")).Style(style.FontSize(10), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.TextColor(style.RGB(255, 255, 255)), style.SingleLine(true))
								})
						}
					})
					for d := 0; d < 7; d++ {
						a.renderCalendarWeekColumn(days[d], dayKeys[d], blocks[d], d == todayIdx, colWeight(d), nowY, hourHeight, totalHeight)
					}
				})
			})
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.isPhone() {
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(4, 6)).Key("cal-week-hscroll").TrackScroll(a.scrollState("cal-week-hscroll")).Children(weekGrid)
		return
	}
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(4, 8, 0, 4)).Children(weekGrid)
}

// renderCalendarWeekColumn is one flush day column of the seamless Cron-style week grid.
func (a *App) renderCalendarWeekColumn(day time.Time, dayKey string, blocks []dayEventBlock, isToday bool, weight, nowY, hourHeight, totalHeight float32) {
	c := ui.Current()
	t := currentTheme(c)
	minuteH := hourHeight / 60
	nowClr := style.Palette.Danger
	colBg := style.Palette.Background
	if isToday {
		colBg = withAlpha(style.Palette.Accent, 0.03)
	}
	ui.Box().Key("cal-wk-col-"+dayKey).Style(style.Grow(weight), style.Basis(0), style.MinWidth(0), style.Height(totalHeight), style.BorderColor(withAlpha(style.Palette.
		Border, 0.45)), style.Background(colBg), style.Overflow(style.Clip), style.BorderWidth(0, 0, 0, 1)).Children(func() {
		for h := 0; h < 24; h++ {
			hour := h
			rowBg := style.Color{}
			if hour < 7 || hour >= 20 {
				rowBg = withAlpha(style.Palette.Surface, 0.30)
			}
			slot := ui.Box().Key(fmt.Sprintf("cal-wk-h-%s-%02d", dayKey, hour)).
				Style(style.Position(style.Absolute), style.Top(float32(hour)*hourHeight), style.Left(0), style.Right(0), style.Height(hourHeight), style.Background(rowBg))
			if hour > 0 {
				slot.Style(style.BorderWidth(1, 0, 0, 0), style.BorderColor(withAlpha(style.Palette.Border, 0.40)))
			}
			if !a.readOnly || a.isDirectMode() {
				slot.OnClick(func() {
					a.OpenNewEventOnDateHour(day, hour)
				})
			}
			slot.Children(func() {
				ui.Box().Style(style.Position(style.Absolute), style.Top(hourHeight/2), style.Left(0), style.Right(0), style.Height(1), style.Background(withAlpha(style.Palette.
					Border, 0.16))).PassThrough(true)
			})
		}

		for idx, blk := range blocks {
			evCopy := blk.ev
			evClr := a.calColorForEvent(evCopy, style.Palette.Accent)
			cardH := max((blk.endMin-blk.startMin)*minuteH-2, 20)
			colW := float32(100) / float32(blk.numCols)
			title := evCopy.Title
			if evCopy.IsRecurring || evCopy.RecurrenceRule != "" {
				title = "↻ " + title
			}
			startText := ""
			if st, err := parseEventTime(evCopy.Start); err == nil {
				startText = st.Local().Format("15:04")
			}
			cardBg := withAlpha(evClr, 0.16)
			if !t.Dark {
				cardBg = withAlpha(evClr, 0.13)
			}
			// TODO(mygo 1.0): .Top(blk.startMin*minuteH + 1) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Height(cardH) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .LeftPercent(float32(blk.col) * colW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.LeftPercent(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .WidthPercent(colW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.WidthPercent(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Key(fmt.Sprintf("cal-wk-evwrap-%s-%d", dayKey, idx)).
				Style(style.Position(style.Absolute), style.Top(blk.startMin*minuteH+1), style.Height(cardH), style.Left(style.Percent(float32(blk.col)*colW)), style.Width(style.Percent(colW)), style.Padding(0, 2), style.ZIndex(10)).
				Children(func() {
					// TODO(mygo 1.0): .Background(cardBg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					card := ui.Row().Key(fmt.Sprintf("cal-wk-ev-%s-%d", dayKey, idx)).
						Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(5), style.Background(cardBg), style.Overflow(style.Clip), style.Align(style.Start)).
						Tooltip(title + " · " + formatEventRangeLang(false, evCopy.Start, evCopy.End, a.uiLang()))
					card.OnClick(func() {
						a.OpenEventDetails(evCopy)
					})
					card.Children(func() {
						// TODO(mygo 1.0): .Background(evClr) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(style.Width(3), style.Height(style.Fill), style.Background(evClr), style.NoShrink(true))
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(2, 5), style.Gap(1)).Children(func() {
							if cardH < 34 {
								ui.Text(strings.TrimSpace(startText+" "+title)).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.Text), style.SingleLine(true))
								return
							}
							ui.Text(title).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Text), style.SingleLine(true))
							ui.Text(startText).Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
							if cardH >= 58 && evCopy.Location != "" {
								ui.Text(evCopy.Location).Style(style.FontSize(10), style.TextColor(withAlpha(style.Palette.TextMuted, 0.85)), style.SingleLine(true))
							}
						})
					})
				})
		}

		if isToday {
			ui.Box().Key("cal-wk-now-dot").Style(style.Position(style.Absolute), style.Top(nowY-4), style.Left(0), style.Width(8), style.Height(8), style.Radius(4), style.Background(nowClr), style.ZIndex(31)).
				PassThrough(true)
			ui.Box().Key("cal-wk-now-line").Style(style.Position(style.Absolute), style.Top(nowY-1), style.Left(0), style.Right(0), style.Height(1.5), style.Background(nowClr), style.ZIndex(30)).PassThrough(true)
		}
	})
}

type dayEventBlock struct {
	ev       backend.CalendarEvent
	startMin float32
	endMin   float32
	visEnd   float32 // endMin clamped to at least startMin+28 so short cards don't overlap visually
	col      int
	numCols  int
}

// eventDayKeys returns every local YYYY-MM-DD day overlapped by ev (including multi-day
// all-day and overnight timed events). All-day End is exclusive per RFC 5545.
func eventDayKeys(ev backend.CalendarEvent) []string {
	st, err := parseEventTime(ev.Start)
	if err != nil {
		if dk := eventDayKey(ev.Start); dk != "" {
			return []string{dk}
		}
		return nil
	}
	startLoc := st.Local()
	firstDay := time.Date(startLoc.Year(), startLoc.Month(), startLoc.Day(), 0, 0, 0, 0, time.Local)
	lastDay := firstDay
	if strings.TrimSpace(ev.End) != "" {
		if et, err := parseEventTime(ev.End); err == nil {
			endLoc := et.Local()
			if ev.AllDay {
				endDay := time.Date(endLoc.Year(), endLoc.Month(), endLoc.Day(), 0, 0, 0, 0, time.Local)
				if endDay.After(firstDay) {
					lastDay = endDay.AddDate(0, 0, -1)
				}
			} else if endLoc.After(startLoc) {
				inc := endLoc.Add(-time.Nanosecond)
				endDay := time.Date(inc.Year(), inc.Month(), inc.Day(), 0, 0, 0, 0, time.Local)
				if endDay.After(firstDay) {
					lastDay = endDay
				}
			}
		}
	}
	const maxSpanDays = 62
	var keys []string
	for d, n := firstDay, 0; !d.After(lastDay) && n < maxSpanDays; d, n = d.AddDate(0, 0, 1), n+1 {
		keys = append(keys, d.Format("2006-01-02"))
	}
	return keys
}

// layoutDayEvents converts timed events for a single day into minute-positioned blocks
// and assigns side-by-side columns within each overlapping cluster.
func layoutDayEvents(evs []backend.CalendarEvent, day time.Time) []dayEventBlock {
	loc := day.Location()
	dayStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	dayEnd := dayStart.AddDate(0, 0, 1)
	var blocks []dayEventBlock
	for _, ev := range evs {
		if ev.AllDay {
			continue
		}
		startMin := float32(9 * 60)
		var st time.Time
		hasStart := false
		if parsed, err := parseEventTime(ev.Start); err == nil {
			st = parsed.In(loc)
			hasStart = true
			if st.Before(dayStart) {
				startMin = 0
			} else if !st.Before(dayEnd) {
				continue
			} else {
				// Use wall-clock hour/minute so DST transition days stay aligned with the 00..24 grid.
				startMin = float32(st.Hour()*60+st.Minute()) + float32(st.Second())/60
			}
		}
		if startMin < 0 {
			startMin = 0
		}
		if startMin > 24*60-1 {
			startMin = 24*60 - 1
		}
		endMin := startMin + 60
		if hasStart && strings.TrimSpace(ev.End) != "" {
			if parsedEnd, err := parseEventTime(ev.End); err == nil {
				et := parsedEnd.In(loc)
				if et.After(st) {
					if !et.Before(dayEnd) {
						endMin = 24 * 60
					} else if et.After(dayStart) {
						endMin = float32(et.Hour()*60+et.Minute()) + float32(et.Second())/60
					}
				}
			}
		}
		if endMin > 24*60 {
			endMin = 24 * 60
		}
		if endMin < startMin+15 {
			endMin = min(startMin+15, float32(24*60))
		}
		visEnd := endMin
		if visEnd < startMin+28 {
			visEnd = startMin + 28
		}
		if visEnd > 24*60 {
			visEnd = 24 * 60
		}
		blocks = append(blocks, dayEventBlock{
			ev:       ev,
			startMin: startMin,
			endMin:   endMin,
			visEnd:   visEnd,
			numCols:  1,
		})
	}
	sort.SliceStable(blocks, func(i, j int) bool {
		if blocks[i].startMin != blocks[j].startMin {
			return blocks[i].startMin < blocks[j].startMin
		}
		return blocks[i].endMin > blocks[j].endMin
	})

	// Partition into connected overlapping clusters and assign columns greedily.
	i := 0
	for i < len(blocks) {
		clusterEnd := blocks[i].visEnd
		j := i + 1
		for j < len(blocks) && blocks[j].startMin < clusterEnd {
			if blocks[j].visEnd > clusterEnd {
				clusterEnd = blocks[j].visEnd
			}
			j++
		}
		var colEnds []float32
		for k := i; k < j; k++ {
			placed := -1
			for cIdx, end := range colEnds {
				if end <= blocks[k].startMin {
					placed = cIdx
					colEnds[cIdx] = blocks[k].visEnd
					break
				}
			}
			if placed < 0 {
				placed = len(colEnds)
				colEnds = append(colEnds, blocks[k].visEnd)
			}
			blocks[k].col = placed
		}
		nCols := len(colEnds)
		if nCols < 1 {
			nCols = 1
		}
		for k := i; k < j; k++ {
			blocks[k].numCols = nCols
		}
		i = j
	}
	return blocks
}

func (a *App) renderCalendarDayView(byDay map[string][]backend.CalendarEvent) {
	c := ui.Current()
	t := currentTheme(c)
	cur := a.ensureCalCursor()
	loc := cur.Location()
	day := time.Date(cur.Year(), cur.Month(), cur.Day(), 0, 0, 0, 0, loc)
	dayKey := day.Format("2006-01-02")
	now := clockNow().In(loc)
	todayKey := now.Format("2006-01-02")
	isToday := dayKey == todayKey

	var allDay []backend.CalendarEvent
	for _, ev := range byDay[dayKey] {
		if ev.AllDay {
			allDay = append(allDay, ev)
		}
	}
	blocks := layoutDayEvents(byDay[dayKey], day)

	const hourHeight float32 = 60 // 1px = 1 minute
	const totalHeight float32 = 24*hourHeight + 16
	nowClr := style.Palette.Danger
	nowY := float32(now.Hour()*60+now.Minute()) + float32(now.Second())/60.0

	// Auto-scroll to current time (today) or first timed event / 07:30 once per day switch.
	if a.calDayScrolledKey != dayKey {
		a.calDayScrolledKey = dayKey
		targetY := float32(7*60 + 30)
		if isToday {
			targetY = nowY - 120
		} else if len(blocks) > 0 {
			targetY = blocks[0].startMin - 60
		}
		if targetY < 0 {
			targetY = 0
		}
		if targetY > totalHeight-360 {
			targetY = totalHeight - 360
		}
		ensureScroll(&a.widgets.calDayScroll).ScrollTo(0, targetY)
	}

	padH := float32(14)
	if a.isPhone() {
		padH = 8
	}

	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(8, padH), style.Gap(8)).Children(func() {
		// All-day strip (when all-day events exist on this day)
		if len(allDay) > 0 {
			ui.Row().Key("cal-day-allday").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Padding(6, 10), style.Radius(8), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(func() {
				ui.Text(a.tr("Ganztag", "All-day")).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.Width(50), style.NoShrink(true))
				ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
					for idx, ev := range allDay {
						evCopy := ev
						evClr := a.calColorForEvent(evCopy, style.Palette.Accent)
						// TODO(mygo 1.0): .Background(withAlpha(evClr, 0.22)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .Border(withAlpha(evClr, 0.55)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Button(evCopy.Title).Key(fmt.Sprintf("cal-day-ad-%d", idx)).
							Style(style.Padding(3, 8), style.Radius(5), style.Background(withAlpha(evClr, 0.22)), style.BorderWidth(1), style.BorderColor(withAlpha(evClr, 0.55)), style.TextColor(style.Palette.Text)).OnClick(func() {
							a.OpenEventDetails(evCopy)
						})
					}
				})
			})
		}

		// 24-hour visual timeline with proportional event blocks and live red current-time line
		ui.ScrollView().Key("cal-day-scroll").TrackScroll(ensureScroll(&a.widgets.calDayScroll)).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			ui.Row().Key("cal-day-grid-"+dayKey).Style(style.Width(style.Fill), style.Height(totalHeight), style.Align(style.Start)).Children(func() {
				// Left hour-label gutter
				ui.Box().Key("cal-day-gutter").Style(style.Width(58), style.Height(totalHeight), style.NoShrink(true)).Children(func() {
					for h := 0; h < 24; h++ {
						y := float32(h) * hourHeight
						// Avoid colliding with the red current-time pill when viewing today.
						if isToday && (y-nowY > -14 && y-nowY < 14) {
							continue
						}
						lblTop := y - 7
						if lblTop < 0 {
							lblTop = 1
						}
						// TODO(mygo 1.0): .Top(lblTop) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Textf("%02d:00", h).
							Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(withAlpha(style.Palette.TextMuted, 0.78)), style.Position(style.Absolute), style.Top(lblTop), style.Right(8))
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if isToday {
						pillTop := nowY - 9
						if pillTop < 0 {
							pillTop = 0
						}
						if pillTop > totalHeight-18 {
							pillTop = totalHeight - 18
						}
						// TODO(mygo 1.0): .Top(pillTop) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Key("cal-day-now-badge").
							Style(style.Position(style.Absolute), style.Top(pillTop), style.Left(4), style.Right(6), style.ZIndex(30), style.Padding(1, 5), style.Radius(4), style.Background(nowClr), style.Align(style.Center), style.Justify(style.Center)).
							Children(func() {
								ui.Text(now.Format("15:04")).Style(style.FontSize(10), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.TextColor(style.RGB(255, 255, 255)), style.SingleLine(true))
							})
					}
				})

				// Right 24h timeline canvas (calm seamless Cron style)
				ui.Box().Key("cal-day-canvas").Style(style.Grow(1), style.MinWidth(0), style.Height(totalHeight), style.BorderColor(withAlpha(style.Palette.
					Border, 0.45)), style.Background(style.Palette.
					Background), style.BorderWidth(0, 0, 0, 1)).Children(func() {
					// Hour rows (00:00..23:00), subtle off-hours shading, half-hour hairlines & click-to-create
					for h := 0; h < 24; h++ {
						hour := h
						rowBg := style.Palette.Background
						if hour < 7 || hour >= 20 {
							rowBg = withAlpha(style.Palette.Surface, 0.30)
						}
						slot := ui.Box().Key(fmt.Sprintf("cal-day-h-%02d", hour)).
							Style(style.Position(style.Absolute), style.Top(float32(hour)*hourHeight), style.Left(0), style.Right(0), style.Height(hourHeight), style.Background(rowBg))
						if hour > 0 {
							slot.Style(style.BorderWidth(1, 0, 0, 0), style.BorderColor(withAlpha(style.Palette.Border, 0.40)))
						}
						if !a.readOnly || a.isDirectMode() {
							slot.OnClick(func() {
								a.OpenNewEventOnDateHour(day, hour)
							})
						}
						slot.Children(func() {
							ui.Box().Style(style.Position(style.Absolute), style.Top(hourHeight/2), style.Left(0), style.Right(0), style.Height(1), style.Background(withAlpha(style.Palette.
								Border, 0.16))).PassThrough(true)
						})
					}

					// Positioned, overlap-aware event blocks
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for idx, blk := range blocks {
						evCopy := blk.ev
						evClr := a.calColorForEvent(evCopy, style.Palette.Accent)
						cardH := blk.endMin - blk.startMin - 2
						if cardH < 26 {
							cardH = 26
						}
						colW := float32(100) / float32(blk.numCols)
						colL := float32(blk.col) * colW
						timeText := formatEventRangeLang(false, evCopy.Start, evCopy.End, a.uiLang())
						joinURL, joinLabel := a.eventJoinLink(evCopy)
						cardBg := withAlpha(evClr, 0.16)
						if !t.Dark {
							cardBg = withAlpha(evClr, 0.13)
						}

						// TODO(mygo 1.0): .Top(blk.startMin + 1) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .Height(cardH) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .LeftPercent(colL) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.LeftPercent(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .WidthPercent(colW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.WidthPercent(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Key(fmt.Sprintf("cal-day-evwrap-%d", idx)).
							Style(style.Position(style.Absolute), style.Top(blk.startMin+1), style.Height(cardH), style.Left(style.Percent(colL)), style.Width(style.Percent(colW)), style.Padding(0, 4), style.ZIndex(10)).
							Children(func() {
								// TODO(mygo 1.0): .Background(cardBg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								card := ui.Row().Key(fmt.Sprintf("cal-day-ev-%d", idx)).
									Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(5), style.Background(cardBg), style.Overflow(style.Clip), style.Align(style.Start))
								card.Children(func() {
									// TODO(mygo 1.0): .Background(evClr) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Box().Style(style.Width(3), style.Height(style.Fill), style.Background(evClr), style.NoShrink(true))
									info := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Padding(4, 8), style.Gap(2))
									info.OnClick(func() {
										a.OpenEventDetails(evCopy)
									})
									info.Children(func() {
										titleText := evCopy.Title
										if evCopy.IsRecurring || evCopy.RecurrenceRule != "" {
											titleText = "↻ " + titleText
										}
										if cardH < 42 {
											// Compact 1-line layout for 15–30 min meetings
											ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
												ui.Text(titleText).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
												ui.Text(timeText).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
											})
										} else {
											ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
												ui.Text(titleText).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
												// TODO(mygo 1.0): .TextColor(evClr) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
												ui.Text(timeText).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(evClr), style.SingleLine(true), style.NoShrink(true))
											})
											var meta []string
											if evCopy.Calendar != "" {
												meta = append(meta, evCopy.Calendar)
											}
											if evCopy.Location != "" {
												meta = append(meta, evCopy.Location)
											}
											if len(meta) > 0 {
												ui.Text(strings.Join(meta, " · ")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
											}
											if cardH >= 72 {
												if desc := cleanEventPreviewText(evCopy.Description); desc != "" {
													ui.Text(truncateText(desc, 160)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.MaxLines(2))
												}
											}
										}
									})
									if joinURL != "" && !a.isPhone() && cardH >= 38 && blk.numCols == 1 {
										ui.Box().Style(style.Padding(4, 6), style.NoShrink(true)).Children(func() {
											// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
											iconLabelBtn("", iconLink, joinLabel, true, a.tr("Online-Besprechung im Browser öffnen", "Open online meeting in browser")).OnClick(func() {
												_ = openExternalURL(joinURL)
											})
										})
									}
								})
							})
					}

					// Live red current-time indicator line + dot (PassThrough so clicks reach events underneath)
					if isToday {
						ui.Box().Key("cal-day-now-dot").
							Style(style.Position(style.Absolute), style.Top(nowY-5), style.Left(-5), style.Width(10), style.Height(10), style.Radius(5), style.Background(nowClr), style.ZIndex(31)).
							PassThrough(true)
						ui.Box().Key("cal-day-now-line").
							Style(style.Position(style.Absolute), style.Top(nowY-1), style.Left(0), style.Right(0), style.Height(2), style.Background(nowClr), style.ZIndex(30)).PassThrough(true)
					}
				})
			})
		})
	})
}

func (a *App) renderCalendarAgendaList(byDay map[string][]backend.CalendarEvent) {
	now := clockNow()
	loc := now.Location()
	startKey := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).Format("2006-01-02")
	endKey := time.Date(now.Year(), now.Month(), now.Day()+max(a.calDays, 7), 0, 0, 0, 0, loc).Format("2006-01-02")

	searching := strings.TrimSpace(a.calSearchQuery) != ""
	var keys []string
	for dk := range byDay {
		if searching || (dk >= startKey && dk <= endKey) {
			keys = append(keys, dk)
		}
	}
	sort.Strings(keys)

	ui.ScrollView().Key("cal-scroll").TrackScroll(ensureScroll(&a.widgets.calScroll)).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(16), style.Gap(14)).Children(func() {
			if len(keys) == 0 {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if searching {
					ui.Text(a.trf("Keine Termine für „%s“ in den ausgewählten Kalendern gefunden.", "No events matching “%s” in selected calendars.", strings.TrimSpace(a.calSearchQuery))).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
				} else {
					ui.Text(a.trf("Keine Termine in den nächsten %d Tagen.", "No events in the next %d days.", a.calDays)).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
				}
				return
			}

			for _, dk := range keys {
				ui.Column().Key("calday-"+dk).Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					ui.Text(dayHeadingLang(dk, a.uiLang())).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent))
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for _, ev := range byDay[dk] {
						evCopy := ev
						evClr := a.calColorForEvent(evCopy, style.Palette.Accent)
						evKey := calEventKey(evCopy)
						expanded := a.calExpanded[evKey]
						joinURL, joinLabel := a.eventJoinLink(evCopy)
						ui.Column().Key("cal-ev-"+evKey).Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10)).Children(func() {
							timeText := formatEventRangeLang(evCopy.AllDay, evCopy.Start, evCopy.End, a.uiLang())
							infoCol := func() {
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
									if a.isPhone() {
										ui.Text(timeText).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent))
									}
									ui.Row().Style(style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
										ui.Text(evCopy.Title).Style(style.FontSize(13), style.FontWeight(style.Bold))
										if evCopy.IsRecurring || evCopy.RecurrenceID != "" || evCopy.RecurrenceRule != "" {
											pillBadge(a.recurrenceBadgeText(evCopy), style.Palette.Background, style.Palette.TextMuted)
										}
									})
									var meta []string
									if evCopy.Calendar != "" {
										meta = append(meta, evCopy.Calendar)
									}
									if evCopy.Location != "" {
										meta = append(meta, evCopy.Location)
									}
									if len(meta) > 0 {
										ui.Text(strings.Join(meta, " · ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
									}
									if !expanded {
										if desc := cleanEventPreviewText(evCopy.Description); desc != "" {
											ui.Text(truncateText(desc, 280)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.MaxLines(2))
										}
									}
								}).OnClick(func() { a.toggleCalEventExpanded(evKey) })
							}
							actionsRow := func() {
								if joinURL != "" {
									// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
									iconLabelBtn("", iconLink, joinLabel, true, a.tr("Online-Besprechung im Browser öffnen", "Open online meeting in browser")).OnClick(func() {
										_ = openExternalURL(joinURL)
									})
								}
								if a.eventHasDetails(evCopy) {
									lbl := a.tr("Details", "Details")
									if expanded {
										lbl = a.tr("Weniger", "Less")
									}
									ui.Button(lbl).Key("ev-more-" + evKey).Style(style.Padding(3, 8)).OnClick(func() {
										a.toggleCalEventExpanded(evKey)
									})
								}
								if (!a.readOnly || a.isDirectMode()) && !evCopy.ReadOnly {
									// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
									iconBtn("", iconPen, a.tr("Termin bearbeiten", "Edit event"), style.Color{}, false).OnClick(func() {
										a.OpenEditEventModal(evCopy)
									})
									// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
									iconBtn("", iconTrash, a.tr("Termin löschen…", "Delete event…"), style.Palette.Danger, false).OnClick(func() {
										a.RequestDeleteCalendarEvent(evCopy)
									})
								}
							}
							if a.isPhone() {
								ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Start)).Children(func() {
									// TODO(mygo 1.0): .Background(evClr) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Box().Style(style.Width(4), style.Height(38), style.Radius(2), style.Background(evClr), style.NoShrink(true))
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(8)).Children(func() {
										infoCol()
										ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(actionsRow)
									})
								})
							} else {
								ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
									// TODO(mygo 1.0): .Background(evClr) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Box().Style(style.Width(4), style.Height(34), style.Radius(2), style.Background(evClr), style.NoShrink(true))
									ui.Text(timeText).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent), style.Width(110), style.NoShrink(true))
									infoCol()
									actionsRow()
								})
							}
							if expanded {
								indent := float32(138)
								if a.isPhone() {
									indent = 14
								}
								ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, 0, indent), style.Gap(8)).Children(func() {
									a.renderEventDetails(evCopy, "agenda-"+evKey, false)
								})
							}
						})
					}
				})
			}
		})
	})
}

// RenderEventWindow renders the detached native Calendar Event create/edit window on desktop.
func (a *App) RenderEventWindow() {
	c := ui.Current()
	a.trackWindowContext(c)
	c.Root().Style(style.Background(style.Palette.Surface))

	type evRenderKey struct {
		rev uint64
		sz  ui.Size
	}
	ui.DynamicOn(func() evRenderKey {
		return evRenderKey{
			rev: a.revSignal().Get(),
			sz:  c.Size().Get(),
		}
	}, func(k evRenderKey) {
		if a.uiTheme != nil && a.uiTheme.theme != nil {
			c.SetTheme(a.uiTheme.theme)
		}
		ui.Shortcut(0, ui.KeyEscape, func() {
			a.CloseEventDialog()
			a.notifyUI()
		})
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16), style.Background(style.Palette.Surface), style.Gap(10)).Children(func() {
			a.renderEventFormContent(true)
		})
	})
}

func (a *App) renderEventModal() {
	if a.detachedAuxWindows {
		return
	}

	a.modal(&a.eventOpen, func() {
		ui.Column().Style(style.Width(a.modalW(520)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10)).Children(func() {
			a.renderEventFormContent(false)
		})
	})
}

func (a *App) renderEventFormContent(inWindow bool) {
	isEdit := a.eventEditingID != ""
	if !inWindow {
		a.modalHeader("ev-x", iconCal, a.EventWindowTitle(), "", nil, func() {
			a.CloseEventDialog()
			a.notifyUI()
		})
	}
	if a.eventCloseAsk {
		a.renderEventCloseAsk()
	}
	if len(a.eventCalLabels) > 0 && !isEdit {
		a.selectBox(&a.eventCalendar, a.eventCalLabels).Key("ev-cal").Style(style.Width(style.Fill))
	} else if isEdit && a.eventCalendar != "" {
		ui.Text(a.tr("Kalender: ", "Calendar: ")+a.eventCalendar).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	}
	a.textInput(&a.eventTitle).Placeholder(a.tr("Titel…", "Title…")).Key("ev-title").Style(style.Width(style.Fill))
	a.renderEventTimeFields()
	a.checkbox(&a.eventAllDay, a.tr("Ganztägiger Termin", "All-day event")).Key("ev-allday")

	// Recurrence selector (Serientermin / RRULE)
	ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
		ui.Text(a.tr("Wiederholung (Serientermin)", "Recurrence (Repeating Event)")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
		recLabels := []string{
			a.tr("Keine", "None"),
			a.tr("Täglich", "Daily"),
			a.tr("Wöchentlich", "Weekly"),
			a.tr("Monatlich", "Monthly"),
			a.tr("Jährlich", "Yearly"),
		}
		if a.isPhone() {
			// Five segments do not fit a phone's width ("Jährlich" was cut off): a drop-down.
			sel := recLabels[min(max(a.eventRecurrence, 0), len(recLabels)-1)]
			a.selectValue(sel, recLabels, func(v string) {
				for i, l := range recLabels {
					if l == v {
						a.eventRecurrence = i
					}
				}
			}).Key("ev-rec-sel").Style(style.Width(style.Fill))
		} else {
			a.segmented(&a.eventRecurrence, recLabels...).Key("ev-rec")
		}
		if a.eventRecurrence > 0 {
			cnt := func() ui.Element {
				return a.textInput(&a.eventRecCount).Placeholder(a.tr("Anzahl (optional, z. B. 10)", "Count (optional, e.g. 10)")).Key("ev-rec-cnt")
			}
			until := func() ui.Element {
				return a.textInput(&a.eventRecUntil).Placeholder(a.tr("Bis (JJJJ-MM-TT, optional)", "Until (YYYY-MM-DD, optional)")).Key("ev-rec-until")
			}
			if a.isPhone() {
				cnt().Style(style.Width(style.Fill))
				until().Style(style.Width(style.Fill))
			} else {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					cnt().Style(style.Grow(1))
					until().Style(style.Grow(1))
				})
			}
		}
	})
	if a.eventReminderSupported() && !a.eventAllDay {
		ui.Row().Key("ev-rem-row").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(a.tr("Erinnerung", "Reminder")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
			labels, values := a.eventReminderOptions()
			sel := labels[3] // 15 minutes, the default unless the settings say otherwise
			for i, v := range values {
				if v == a.eventReminder {
					sel = labels[i]
				}
			}
			a.selectValue(sel, labels, func(v string) {
				for i, l := range labels {
					if l == v {
						a.eventReminder = values[i]
					}
				}
			}).Key("ev-rem").Style(style.Grow(1), style.MinWidth(0))
		})
	}

	a.textInput(&a.eventLocation).Placeholder(a.tr("Ort / Meeting-Link…", "Location / Meeting link…")).Key("ev-loc").Style(style.Width(style.Fill))
	a.renderEventAttendeeFields()
	a.renderEventTeamsRow()
	descArea := a.textArea(&a.eventDesc).Placeholder(a.tr("Notizen…", "Notes…"))
	descArea.Key("ev-desc").Style(style.Width(style.Fill))
	if inWindow {
		descArea.Style(style.Grow(1), style.MinHeight(120))
	} else {
		descArea.Style(style.Height(86))
	}

	ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		if isEdit && !a.eventEditingEv.ReadOnly {
			iconLabelBtn("ev-del", iconTrash, a.tr("Löschen", "Delete"), false, a.tr("Termin löschen…", "Delete event…")).OnClick(func() {
				ev := a.eventEditingEv
				a.CloseEventDialog()
				a.RequestDeleteCalendarEvent(ev)
				a.notifyUI()
			})
		}
		ui.Spacer()
		ui.Button(a.tr("Abbrechen", "Cancel")).Key("ev-cancel").OnClick(func() {
			a.CloseEventDialog()
			a.notifyUI()
		})
		saveLbl := a.tr("Termin speichern", "Save Event")
		if isEdit {
			saveLbl = a.tr("Änderungen speichern", "Save Changes")
		}
		if a.eventBusy {
			saveLbl = a.tr("Speichere…", "Saving…")
		}
		ui.PrimaryButton(saveLbl).Key("ev-save").OnClick(func() {
			defer a.notifyUI()
			if !a.eventBusy {
				a.SaveCalendarEvent(context.Background())
			}
		})
	})
}

// renderEventCloseAsk is the banner shown when another event should open while this one holds
// unsaved edits: save it, discard it (then the other one opens) or keep editing.
func (a *App) renderEventCloseAsk() {
	ui.Row().Key("ev-close-ask").Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Wrap(true), style.Radius(8),
		style.Background(withAlpha(style.Palette.Warning, 0.16)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Warning, 0.5))).Children(func() {
		ui.Text(a.tr("Termin nicht gespeichert.", "Event not saved.")).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		if !a.readOnly {
			ui.PrimaryButton(a.tr("Speichern", "Save")).Key("ev-ask-save").OnClick(func() {
				defer a.notifyUI()
				if !a.eventBusy {
					a.SaveCalendarEvent(context.Background())
				}
			})
		}
		ui.Button(a.tr("Verwerfen", "Discard")).Key("ev-ask-discard").OnClick(func() {
			a.discardEventDialog()
			a.notifyUI()
		})
		ui.Button(a.tr("Weiter bearbeiten", "Keep editing")).Key("ev-ask-keep").OnClick(func() {
			a.eventCloseAsk = false
			a.eventPendingOpen = nil
			a.notifyUI()
		})
	})
}

// eventInputLayout is the format of the form's start and end fields (local time).
const eventInputLayout = "2006-01-02T15:04"

// parseEventInput reads a start or end field: "2006-01-02T15:04", a date alone or RFC 3339.
func parseEventInput(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{eventInputLayout, "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return t, true
		}
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.Local(), true
	}
	return time.Time{}, false
}

// eventTimeError says what is wrong with the start and end ("" when nothing): the end must come
// after the start (on or after its day for all-day events).
func (a *App) eventTimeError() string {
	start, okS := parseEventInput(a.eventStart)
	end, okE := parseEventInput(a.eventEnd)
	switch {
	case !okS:
		return a.tr("Ungültiger Beginn.", "Invalid start.")
	case strings.TrimSpace(a.eventEnd) == "":
		return ""
	case !okE:
		return a.tr("Ungültiges Ende.", "Invalid end.")
	case a.eventAllDay:
		sd := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.Local)
		ed := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.Local)
		if ed.Before(sd) {
			return a.tr("Das Ende darf nicht vor dem Beginn liegen.", "The end must not be before the start.")
		}
	case !end.After(start):
		return a.tr("Das Ende muss nach dem Beginn liegen.", "The end must be after the start.")
	}
	return ""
}

// renderEventTimeFields shows the start and end as a date and a time picker each (the time
// hidden for all-day events) – no typing of "YYYY-MM-DDTHH:MM" – and what is wrong with them.
func (a *App) renderEventTimeFields() {
	start, okS := parseEventInput(a.eventStart)
	if !okS {
		start = clockNow().Add(time.Hour).Truncate(time.Hour)
	}
	end, okE := parseEventInput(a.eventEnd)
	if !okE {
		end = start.Add(time.Hour)
	}
	startSig := ui.NewSignal(start)
	endSig := ui.NewSignal(end)
	was := start
	field := func(key, label string, sig *ui.Signal[time.Time], onChange func(time.Time)) {
		ui.Row().Key(key).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Width(52), style.NoShrink(true))
			ui.DateInput(sig).Key(key+"-date").Label(label).Style(style.Grow(1), style.MinWidth(0)).OnChange(func() {
				onChange(sig.Peek())
			})
			if !a.eventAllDay {
				ui.TimeInput(sig).Key(key + "-time").Label(label).Style(style.NoShrink(true)).OnChange(func() {
					onChange(sig.Peek())
				})
			}
		})
	}
	field("ev-start", a.tr("Beginn", "Start"), startSig, func(next time.Time) {
		curEnd := endSig.Peek()
		// The end moves with the start, keeping the event's length.
		if okE {
			curEnd = curEnd.Add(next.Sub(was))
		}
		a.eventStart, a.eventEnd = next.Format(eventInputLayout), curEnd.Format(eventInputLayout)
		a.notifyUI()
	})
	field("ev-end", a.tr("Ende", "End"), endSig, func(next time.Time) {
		curStart := startSig.Peek()
		a.eventStart, a.eventEnd = curStart.Format(eventInputLayout), next.Format(eventInputLayout)
		a.notifyUI()
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if msg := a.eventTimeError(); msg != "" {
		ui.Text(msg).Style(style.FontSize(12), style.TextColor(style.Palette.Danger)).Role(ui.RoleAlert)
	}
}

// eventReminderOptions are the reminder choices and their minutes.
func (a *App) eventReminderOptions() ([]string, []int) {
	return []string{
			a.tr("Keine", "None"),
			a.tr("5 Minuten vorher", "5 minutes before"),
			a.tr("10 Minuten vorher", "10 minutes before"),
			a.tr("15 Minuten vorher", "15 minutes before"),
			a.tr("30 Minuten vorher", "30 minutes before"),
			a.tr("1 Stunde vorher", "1 hour before"),
			a.tr("1 Tag vorher", "1 day before"),
		},
		[]int{backend.ReminderNone, 5, 10, 15, 30, 60, 24 * 60}
}

// eventReminderSupported reports whether the form's calendar keeps a reminder per event: local
// calendars and CalDAV (as VALARM). Google's sync would drop it, so its events and those of the
// bridge use the default.
func (a *App) eventReminderSupported() bool {
	if !a.isDirectMode() {
		return false
	}
	id := a.eventEditCalID
	if id == "" {
		id = a.eventCalByLabel[a.eventCalendar]
	}
	if id == "" {
		return true // the engine's local calendar
	}
	for _, cal := range a.calendars {
		if cal.ID == id {
			return cal.Type == "local" || cal.Type == "caldav"
		}
	}
	return false
}
