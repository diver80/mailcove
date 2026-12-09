package nativeui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// ensureCalMiniCursor returns the displayed month in the calendar sidebar's mini-month.
func (a *App) ensureCalMiniCursor() time.Time {
	if a.calMiniCursor.IsZero() {
		cur := a.ensureCalCursor()
		a.calMiniCursor = time.Date(cur.Year(), cur.Month(), 1, 12, 0, 0, 0, cur.Location())
	}
	return a.calMiniCursor
}

func (a *App) calendarGroupLabel(calType string) string {
	switch strings.ToLower(strings.TrimSpace(calType)) {
	case "local":
		return a.tr("Lokal", "Local")
	case "google":
		return a.tr("Google Kalender", "Google Calendar")
	case "caldav":
		return "CalDAV"
	case "ical":
		return a.tr("iCal-Abos", "iCal Feeds")
	default:
		return a.tr("Kalender", "Calendars")
	}
}

func calendarGroupRank(calType string) int {
	switch strings.ToLower(strings.TrimSpace(calType)) {
	case "local":
		return 0
	case "google":
		return 1
	case "caldav":
		return 2
	case "ical":
		return 3
	default:
		return 4
	}
}

// renderCalendarSidebar renders the calm Cron-style left calendar panel on Desktop:
// an interactive mini-month picker on top and grouped calendar toggles with color chips below.
func (a *App) renderCalendarSidebar() {
	cur := a.ensureCalCursor()
	mini := a.ensureCalMiniCursor()
	loc := cur.Location()
	today := time.Now().In(loc)
	todayKey := today.Format("2006-01-02")
	selectedKey := cur.Format("2006-01-02")

	// Index days with visible events so the mini-month can show subtle activity dots.
	hasEventDay := make(map[string]bool)
	for _, ev := range a.events {
		if a.isCalendarHidden(ev.CalendarID) {
			continue
		}
		for _, dk := range eventDayKeys(ev) {
			hasEventDay[dk] = true
		}
	}

	// TODO(mygo 1.0): .Width(a.sidebarWidth()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("cal-sidebar").Style(s.Width(a.sidebarWidth()), s.Height(s.Fill), s.Background(s.Palette.Surface), s.NoShrink(true)).Children(func() {
		// Mini-month calendar
		ui.Column().Key("cal-mini").Style(s.Width(s.Fill), s.Padding(12, 12, 10, 12), s.Gap(6)).Children(func() {
			monthName := monthNamesDE[mini.Month()]
			weekdays := weekdayShortDE
			if a.uiLang() == "en" {
				monthName = monthNamesEN[mini.Month()]
				weekdays = weekdayShortEN
			}
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(2)).Children(func() {
				ui.Textf("%s %d", monthName, mini.Year()).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.Grow(1), s.SingleLine(true))
				prevBtn := ui.ButtonBase().Key("cal-mini-prev").Style(s.Padding(4), s.Radius(5), s.Hover(s.Background(s.Palette.SurfaceHover))).Label(a.tr("Vorheriger Monat", "Previous month"))
				prevBtn.Children(func() { ui.Icon(iconChevronLt).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted)) })
				prevBtn.OnClick(func() {
					a.calMiniCursor = time.Date(mini.Year(), mini.Month()-1, 1, 12, 0, 0, 0, loc)
					a.RefreshAll(context.Background())
					a.notifyUI()
				})
				nextBtn := ui.ButtonBase().Key("cal-mini-next").Style(s.Padding(4), s.Radius(5), s.Hover(s.Background(s.Palette.SurfaceHover))).Label(a.tr("Nächster Monat", "Next month"))
				nextBtn.Children(func() { ui.Icon(iconChevronRt).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted)) })
				nextBtn.OnClick(func() {
					a.calMiniCursor = time.Date(mini.Year(), mini.Month()+1, 1, 12, 0, 0, 0, loc)
					a.RefreshAll(context.Background())
					a.notifyUI()
				})
			})

			ui.Row().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, wd := range weekdays {
					ui.Box().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text(wd).Style(s.FontSize(10), s.TextColor(withAlpha(s.Palette.TextMuted, 0.78)), s.SingleLine(true))
					})
				}
			})

			firstOfMonth := time.Date(mini.Year(), mini.Month(), 1, 12, 0, 0, 0, loc)
			offset := (int(firstOfMonth.Weekday()) + 6) % 7
			gridStart := firstOfMonth.AddDate(0, 0, -offset)

			for week := 0; week < 6; week++ {
				ui.Row().Key(fmt.Sprintf("cal-mini-w-%d", week)).Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					for d := 0; d < 7; d++ {
						day := gridStart.AddDate(0, 0, week*7+d)
						dk := day.Format("2006-01-02")
						inMonth := day.Month() == mini.Month()
						isToday := dk == todayKey
						isSelected := dk == selectedKey

						btnAttrs := []s.Attr{s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(26), s.Radius(6), s.Align(s.Center), s.Justify(s.Center)}
						fg := s.Palette.Text
						if !inMonth {
							fg = withAlpha(s.Palette.TextMuted, 0.42)
						}
						switch {
						case isToday:
							btnAttrs = append(btnAttrs, s.Background(s.Palette.Accent))
							fg = s.Palette.AccentText
						case isSelected:
							btnAttrs = append(btnAttrs, s.Background(withAlpha(s.Palette.Accent, 0.20)))
							fg = s.Palette.Accent
						default:
							btnAttrs = append(btnAttrs, s.Hover(s.Background(s.Palette.SurfaceHover)))
						}
						btn := ui.ButtonBase().Key("cal-mini-d-" + dk).Style(btnAttrs...).Label(dk)
						btn.Children(func() {
							ui.Column().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(1)).Children(func() {
								txtAttrs := []s.Attr{s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(fg), s.SingleLine(true)}
								if isToday || isSelected {
									txtAttrs = append(txtAttrs, s.FontWeight(s.Bold))
								}
								ui.Textf("%d", day.Day()).Style(txtAttrs...)
								if hasEventDay[dk] {
									dotClr := s.Palette.Accent
									if isToday {
										dotClr = withAlpha(s.Palette.AccentText, 0.85)
									}
									ui.Box().Style(s.Width(3), s.Height(3), s.Radius(2), s.Background(dotClr))
								}
							})
						})
						// TODO(mygo 1.0): this handler changes a.calCursor, a.calDayScrolledKey, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						btn.OnClick(func() {
							a.calCursor = day
							a.calMiniCursor = time.Date(day.Year(), day.Month(), 1, 12, 0, 0, 0, loc)
							a.calDayScrolledKey = ""
							a.RefreshAll(context.Background())
						})
					}
				})
			}
		})

		ui.Divider()

		// Grouped calendar toggles
		ui.ScrollView().Key("cal-sb-scroll").TrackScroll(ensureScroll(&a.widgets.calSidebarScroll)).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(10)).Children(func() {
				vis, total := a.visibleCalendarCount()
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
					ui.Text(a.tr("Kalender", "Calendars")).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Grow(1))
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if total > 1 {
						if vis < total {
							ui.Button(a.tr("Alle", "All")).Key("cal-sb-all").Style(s.Padding(1, 6), s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent), s.TextColor(s.Palette.Accent)).OnClick(func() {
								defer a.notifyUI()
								a.setAllCalendarsVisible(true)
							})
						} else {
							ui.Button(a.tr("Keine", "None")).Key("cal-sb-none").Style(s.Padding(1, 6), s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent), s.TextColor(s.Palette.TextMuted)).OnClick(func() {
								defer a.notifyUI()
								a.setAllCalendarsVisible(false)
							})
						}
					}
				})

				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(a.calendars) == 0 {
					ui.Text(a.tr("Keine Kalender geladen.", "No calendars loaded.")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				} else {
					type calGroup struct {
						key   string
						rank  int
						label string
						items []backend.Calendar
					}
					byKey := map[string]*calGroup{}
					var groups []*calGroup
					for _, cal := range a.calendars {
						gk := strings.ToLower(strings.TrimSpace(cal.Type))
						if gk == "" {
							gk = "other"
						}
						g, ok := byKey[gk]
						if !ok {
							g = &calGroup{key: gk, rank: calendarGroupRank(gk), label: a.calendarGroupLabel(gk)}
							byKey[gk] = g
							groups = append(groups, g)
						}
						g.items = append(g.items, cal)
					}
					sort.Slice(groups, func(i, j int) bool {
						if groups[i].rank != groups[j].rank {
							return groups[i].rank < groups[j].rank
						}
						return groups[i].label < groups[j].label
					})
					showGroupHeaders := len(groups) > 1
					for _, g := range groups {
						ui.Column().Key("cal-sb-grp-"+g.key).Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
							if showGroupHeaders {
								ui.Text(g.label).Style(s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(withAlpha(s.Palette.TextMuted, 0.85)), s.Padding(2, 2, 0, 2), s.SingleLine(true))
							}
							for _, cal := range g.items {
								calCopy := cal
								checked := !a.isCalendarHidden(calCopy.ID)
								clr := s.Palette.Accent
								if parsed, ok := parseHexColorUI(calCopy.Color); ok {
									clr = parsed
								}
								row := ui.ButtonBase().Key("cal-sb-item-"+calCopy.ID).Style(s.Width(s.Fill), s.Padding(4, 6), s.Radius(6), s.Gap(8), s.Align(s.Center), s.Hover(s.Background(s.Palette.SurfaceHover))).Label(calCopy.Name)
								row.Children(func() {
									boxAttrs := []s.Attr{s.Width(14), s.Height(14), s.Radius(4), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)}
									if checked {
										boxAttrs = append(boxAttrs, s.Background(clr))
									} else {
										boxAttrs = append(boxAttrs, s.BorderWidth(1.4), s.BorderColor(withAlpha(clr, 0.75)))
									}
									box := ui.Box().Style(boxAttrs...)
									if checked {
										box.Children(func() {
											ui.Icon(iconCheck).Style(s.Width(10), s.Height(10), s.TextColor(s.RGB(255, 255, 255)))
										})
									}
									lblClr := s.Palette.Text
									if !checked {
										lblClr = s.Palette.TextMuted
									}
									ui.Text(calCopy.Name).Style(s.FontSize(12), s.TextColor(lblClr), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
								})
								row.OnClick(func() {
									a.setCalendarVisible(calCopy.ID, !checked)
									a.notifyUI()
								})
							}
						})
					}
				}
			})
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.isDirectMode() {
			ui.Divider()
			ui.Row().Style(s.Width(s.Fill), s.Padding(8, 12)).Children(func() {
				// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
				iconLabelBtn("", iconCalPlus, a.tr("Kalender verwalten", "Manage Calendars"), false, a.tr("Google Kalender, CalDAV & iCal-Abos verwalten", "Manage Google Calendar, CalDAV & iCal feeds")).Style(s.Width(s.Fill)).OnClick(func() {
					defer a.notifyUI()
					a.OpenDirectModal(1)
				})
			})
		}
	})
}

// liveMeeting finds a visible, non-declined timed event that is either running right now
// or starting within the next 15 minutes (preferring currently running events and events with a join link).
func (a *App) liveMeeting(now time.Time) (ev backend.CalendarEvent, statusLabel, joinURL, joinLabel string, ok bool) {
	ev, statusLabel, joinURL, joinLabel, _, ok = a.liveMeetingWithRunning(now)
	return
}

func (a *App) liveMeetingWithRunning(now time.Time) (ev backend.CalendarEvent, statusLabel, joinURL, joinLabel string, isRunning, ok bool) {
	const lookahead = 15 * time.Minute
	var best backend.CalendarEvent
	var bestStart time.Time
	var bestRunning bool
	var bestJoinURL, bestJoinLabel string
	found := false

	for _, cand := range a.events {
		if cand.AllDay || a.isCalendarHidden(cand.CalendarID) || strings.EqualFold(cand.ResponseStatus, "declined") {
			continue
		}
		st, err := parseEventTime(cand.Start)
		if err != nil {
			continue
		}
		et := st.Add(time.Hour)
		if strings.TrimSpace(cand.End) != "" {
			if parsedEnd, eerr := parseEventTime(cand.End); eerr == nil && parsedEnd.After(st) {
				et = parsedEnd
			}
		}
		running := !now.Before(st) && now.Before(et)
		upcoming := st.After(now) && st.Sub(now) <= lookahead
		if !running && !upcoming {
			continue
		}
		jURL, jLbl := a.eventJoinLink(cand)
		if !found ||
			(running && !bestRunning) ||
			(running == bestRunning && jURL != "" && bestJoinURL == "") ||
			(running == bestRunning && (jURL != "") == (bestJoinURL != "") && st.Before(bestStart)) {
			best = cand
			bestStart = st
			bestRunning = running
			bestJoinURL = jURL
			bestJoinLabel = jLbl
			found = true
		}
	}
	if !found {
		return backend.CalendarEvent{}, "", "", "", false, false
	}
	if bestRunning {
		statusLabel = a.tr("jetzt", "now")
	} else {
		mins := int((bestStart.Sub(now) + 30*time.Second) / time.Minute)
		if mins < 1 {
			statusLabel = a.tr("gleich", "soon")
		} else {
			statusLabel = a.trf("in %d Min.", "in %dm", mins)
		}
	}
	return best, statusLabel, bestJoinURL, bestJoinLabel, bestRunning, true
}

// renderLiveMeetingPill shows a compact Cron-style live meeting pill in the desktop top toolbar
// with a direct Join button whenever a meeting is live or about to start.
func (a *App) renderLiveMeetingPill() {
	ev, status, joinURL, joinLabel, running, ok := a.liveMeetingWithRunning(time.Now())
	if !ok {
		return
	}

	dotClr := s.Palette.Accent
	if running {
		dotClr = s.Palette.Success
	}
	ui.Row().Key("tb-live-meeting").Style(s.Padding(3, 6, 3, 8), s.Gap(6), s.Radius(8), s.Background(withAlpha(s.Palette.
		Accent, 0.12)), s.BorderWidth(1), s.BorderColor(withAlpha(s.Palette.
		Accent, 0.35)), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		info := ui.ButtonBase().Key("tb-live-info").Style(s.Gap(6), s.Padding(1, 2), s.Align(s.Center)).Label(ev.Title).
			Tooltip(ev.Title + " · " + formatEventRangeLang(false, ev.Start, ev.End, a.uiLang()))
		info.Children(func() {
			titleMax := 22
			if a.winW > 0 && a.winW < 1380 {
				titleMax = 16
			}
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dotClr), s.NoShrink(true))
			ui.Text(truncateText(ev.Title, titleMax)).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text), s.SingleLine(true))
			ui.Text(status).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
		info.OnClick(func() {
			a.OpenEventDetails(ev)
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if joinURL != "" {
			btnLbl := a.tr("Beitreten", "Join")
			ui.Button(btnLbl).Key("tb-live-join").Style(s.Padding(2, 8), s.Radius(6), s.Background(s.Palette.
				Accent), s.BorderWidth(0), s.BorderColor(s.Transparent), s.TextColor(s.Palette.
				AccentText)).Tooltip(joinLabel).OnClick(func() {
				_ = openExternalURLFn(joinURL)
			})
		}
	})
}

// renderPhoneLiveMeetingBar shows a slim top banner on Android/phone when a meeting is live
// or starting within 15 minutes, giving phone users 1-tap join parity with desktop.
func (a *App) renderPhoneLiveMeetingBar() {
	ev, status, joinURL, joinLabel, running, ok := a.liveMeetingWithRunning(time.Now())
	if !ok {
		return
	}

	dotClr := s.Palette.Accent
	if running {
		dotClr = s.Palette.Success
	}
	ui.Row().Key("ph-live-meeting").Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(8), s.Background(withAlpha(s.Palette.
		Accent, 0.14)), s.BorderColor(withAlpha(s.Palette.
		Accent, 0.35)), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		info := ui.ButtonBase().Key("ph-live-info").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(40), s.Padding(4, 2), s.Gap(6), s.Align(s.Center)).Label(ev.Title)
		info.Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(dotClr), s.NoShrink(true))
			ui.Text(ev.Title).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Text(status).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true))
		})
		info.OnClick(func() {
			a.OpenEventDetails(ev)
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if joinURL != "" {
			ui.Button(a.tr("Beitreten", "Join")).Key("ph-live-join").Style(s.MinHeight(40), s.Padding(8, 14), s.Radius(8), s.Background(s.Palette.
				Accent), s.BorderWidth(0), s.BorderColor(s.Transparent), s.TextColor(s.Palette.
				AccentText)).Tooltip(joinLabel).OnClick(func() {
				_ = openExternalURLFn(joinURL)
			})
		}
	})
}

// inviteConflicts finds visible, non-declined timed calendar events overlapping inv's time span,
// skipping the invitation itself if it is already stored in the calendar.
func (a *App) inviteConflicts(inv backend.CalendarEvent) []backend.CalendarEvent {
	if inv.AllDay || strings.TrimSpace(inv.Start) == "" || strings.TrimSpace(inv.End) == "" {
		return nil
	}
	invStart, err := parseEventTime(inv.Start)
	if err != nil {
		return nil
	}
	invEnd, err := parseEventTime(inv.End)
	if err != nil || !invEnd.After(invStart) {
		return nil
	}
	invTitleNorm := strings.ToLower(strings.TrimSpace(inv.Title))
	var conflicts []backend.CalendarEvent
	for _, ev := range a.events {
		if ev.AllDay || a.isCalendarHidden(ev.CalendarID) || strings.EqualFold(ev.ResponseStatus, "declined") {
			continue
		}
		if inv.ID != "" && ev.ID == inv.ID {
			continue
		}
		st, err := parseEventTime(ev.Start)
		if err != nil {
			continue
		}
		et := st.Add(time.Hour)
		if strings.TrimSpace(ev.End) != "" {
			if parsedEnd, eerr := parseEventTime(ev.End); eerr == nil && parsedEnd.After(st) {
				et = parsedEnd
			}
		}
		// Skip the same event already imported into a calendar (same title + exact same start & end).
		if invTitleNorm != "" && strings.ToLower(strings.TrimSpace(ev.Title)) == invTitleNorm && st.Equal(invStart) && et.Equal(invEnd) {
			continue
		}
		if st.Before(invEnd) && et.After(invStart) {
			conflicts = append(conflicts, ev)
		}
	}
	sort.SliceStable(conflicts, func(i, j int) bool {
		si, _ := parseEventTime(conflicts[i].Start)
		sj, _ := parseEventTime(conflicts[j].Start)
		return si.Before(sj)
	})
	return conflicts
}

// inviteFreeBusyBadge returns a pill badge indicating whether the user is free or has a
// calendar conflict during an invitation's time window.
func (a *App) inviteFreeBusyBadge(inv backend.CalendarEvent, t *ui.Theme) (text string, bg, fg s.Color, ok bool) {
	if inv.AllDay || strings.TrimSpace(inv.Start) == "" || strings.TrimSpace(inv.End) == "" {
		return "", s.Color{}, s.Color{}, false
	}
	st, err := parseEventTime(inv.Start)
	if err != nil {
		return "", s.Color{}, s.Color{}, false
	}
	et, err := parseEventTime(inv.End)
	if err != nil || !et.After(st) {
		return "", s.Color{}, s.Color{}, false
	}
	conflicts := a.inviteConflicts(inv)
	if len(conflicts) == 0 {
		// Never falsely claim "free" if calendar events have not finished loading (or failed) or don't cover inv.
		if (a.calLoadedStart.IsZero() && len(a.events) == 0) ||
			(!a.calLoadedStart.IsZero() && (st.Before(a.calLoadedStart) || et.After(a.calLoadedEnd))) {
			return "", s.Color{}, s.Color{}, false
		}
		return a.tr("✓ Du bist frei", "✓ You're free"), withAlpha(t.Success, 0.14), t.Success, true
	}
	first := conflicts[0]
	title := truncateText(first.Title, 24)
	if len(conflicts) == 1 {
		rng := formatEventRangeLang(false, first.Start, first.End, a.uiLang())
		return a.trf("⚠ Überschneidung: %s (%s)", "⚠ Conflict: %s (%s)", title, rng), withAlpha(t.Warning, 0.18), t.Warning, true
	}
	return a.trf("⚠ %d Überschneidungen (%s …)", "⚠ %d conflicts (%s …)", len(conflicts), title), withAlpha(t.Warning, 0.18), t.Warning, true
}
