package nativeui

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/diver80/mailcove/internal/backend"
)

var (
	calLineBreakRE = regexp.MustCompile(`(?i)<br\s*/?>|</p>|</div>|</li>|</tr>`)
	calMultiNLRE   = regexp.MustCompile(`\n{3,}`)
)

// calEventKey uniquely identifies an event (or one recurring instance) in the UI.
func calEventKey(ev backend.CalendarEvent) string {
	return ev.ID + "|" + ev.RecurrenceID + "|" + ev.Start
}

func (a *App) toggleCalEventExpanded(key string) {
	if a.calExpanded == nil {
		a.calExpanded = make(map[string]bool)
	}
	if a.calExpanded[key] {
		delete(a.calExpanded, key)
	} else {
		a.calExpanded[key] = true
	}
	a.notifyUI()
}

// OpenEventDetails opens the read-only detail modal for ev (used by month/week calendar chips).
func (a *App) OpenEventDetails(ev backend.CalendarEvent) {
	a.evDetail = ev
	a.evDetailOpen = true
	a.notifyUI()
}

// cleanEventFullText formats an event description for readable, multi-line display
// without stripping plain-text angle-bracketed URLs (<https://...>) or truncating content.
func cleanEventFullText(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = calLineBreakRE.ReplaceAllString(s, "\n")
	s = calHTMLTagRE.ReplaceAllString(s, "")
	s = html.UnescapeString(s)

	lines := strings.Split(s, "\n")
	var out []string
	for _, ln := range lines {
		ln = strings.TrimSpace(calRuleRE.ReplaceAllString(ln, ""))
		out = append(out, ln)
	}
	joined := strings.TrimSpace(strings.Join(out, "\n"))
	return calMultiNLRE.ReplaceAllString(joined, "\n\n")
}

// ExtractEventLinks finds unique safe http(s) links in ev.Location and ev.Description
// (HTML anchors first, then plain-text / angle-bracketed URLs).
// eventLinksCollapsed is how many links an event's details list before "+N more".
const eventLinksCollapsed = 4

// linkKey makes two spellings of the same link equal: host case, a trailing slash, the order of
// the query, HTML entities and a fragment do not matter.
func linkKey(raw string) string {
	raw = strings.Trim(html.UnescapeString(strings.TrimSpace(raw)), "<>")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.ToLower(raw)
	}
	path := strings.TrimRight(u.Path, "/")
	if p, err := url.PathUnescape(path); err == nil {
		path = p
	}
	q := u.Query().Encode()
	return strings.ToLower(u.Host) + path + "?" + q
}

func ExtractEventLinks(ev backend.CalendarEvent) []ExtractedLink {
	seen := make(map[string]bool)
	var out []ExtractedLink
	add := func(rawURL, label string, stripTrailingPunct bool) {
		if len(out) >= 24 {
			return
		}
		rawURL = html.UnescapeString(strings.TrimSpace(rawURL))
		rawURL = strings.Trim(rawURL, "<>")
		if stripTrailingPunct {
			rawURL = strings.TrimRight(rawURL, ".,;:!?)>]\"'")
		}
		// Outlook writes each link twice (as a link and as "<https://…>" text): one is enough.
		key := linkKey(rawURL)
		if !isSafeWebURL(rawURL) || seen[key] {
			return
		}
		seen[key] = true
		label = strings.Trim(strings.Join(strings.Fields(strings.TrimSpace(label)), " "), "<>")
		if label == "" || strings.HasPrefix(strings.ToLower(label), "http://") || strings.HasPrefix(strings.ToLower(label), "https://") {
			if prov := meetingProviderLabel(rawURL); prov != "" {
				label = prov
			} else if u, err := url.Parse(rawURL); err == nil {
				label = u.Host + truncateText(u.Path, 30)
			} else {
				label = truncateText(rawURL, 42)
			}
		}
		out = append(out, ExtractedLink{URL: rawURL, Label: truncateText(label, 48)})
	}

	// 1. Direct URLs in Location first (often the join link itself).
	for _, m := range plainURLRe.FindAllString(ev.Location, 8) {
		add(m, "", true)
	}

	// 2. HTML <a href="..."> tags in Description (e.g. Teams / Outlook / Google HTML invites).
	if desc := strings.TrimSpace(ev.Description); desc != "" {
		if len(desc) > maxPreviewHTMLScanBytes {
			desc = desc[:maxPreviewHTMLScanBytes]
		}
		if strings.Contains(desc, "<") {
			if doc, err := xhtml.Parse(strings.NewReader(desc)); err == nil {
				var walk func(*xhtml.Node)
				walk = func(n *xhtml.Node) {
					if n.Type == xhtml.ElementNode && n.DataAtom == atom.A {
						if href, ok := attrOf(n, "href"); ok {
							add(href, textContent(n), false)
						}
					}
					for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
						walk(ch)
					}
				}
				walk(doc)
			}
		}
		// 3. Plain-text URLs (also catches Outlook's <https://teams.microsoft.com/...>).
		for _, m := range plainURLRe.FindAllString(desc, 24) {
			add(m, "", true)
		}
	}
	return out
}

func meetingProviderLabel(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	path := strings.ToLower(u.Path)
	switch {
	case host == "teams.microsoft.com" || host == "teams.live.com" || strings.HasSuffix(host, ".teams.microsoft.com"):
		if strings.Contains(path, "meetup-join") || strings.Contains(path, "/meet/") || strings.Contains(path, "/l/chat") {
			return "Microsoft Teams"
		}
	case host == "meet.google.com":
		return "Google Meet"
	case host == "zoom.us" || strings.HasSuffix(host, ".zoom.us") || host == "zoom.com" || strings.HasSuffix(host, ".zoom.com"):
		if strings.Contains(path, "/j/") || strings.Contains(path, "/w/") || strings.Contains(path, "/my/") || strings.Contains(path, "/s/") {
			return "Zoom"
		}
	case strings.HasSuffix(host, ".webex.com") || host == "webex.com":
		return "Webex"
	case host == "meet.jit.si" || strings.HasPrefix(host, "meet."):
		return "Online-Meeting"
	case strings.Contains(host, "gotomeet") || host == "app.goto.com":
		return "GoTo Meeting"
	case strings.Contains(host, "whereby.com"):
		return "Whereby"
	}
	return ""
}

// eventJoinLink returns the primary video-meeting join URL (or a direct URL in Location)
// along with a concise action button label.
func (a *App) eventJoinLink(ev backend.CalendarEvent) (string, string) {
	links := ExtractEventLinks(ev)
	for _, lk := range links {
		if prov := meetingProviderLabel(lk.URL); prov != "" {
			switch prov {
			case "Microsoft Teams":
				return lk.URL, a.tr("Teams beitreten ↗", "Join Teams ↗")
			case "Google Meet":
				return lk.URL, a.tr("Meet beitreten ↗", "Join Meet ↗")
			case "Zoom":
				return lk.URL, a.tr("Zoom beitreten ↗", "Join Zoom ↗")
			case "Webex":
				return lk.URL, a.tr("Webex beitreten ↗", "Join Webex ↗")
			default:
				return lk.URL, a.tr("Beitreten ↗", "Join Meeting ↗")
			}
		}
	}
	// If Location itself holds a safe http(s) URL, surface it as a direct button.
	for _, m := range plainURLRe.FindAllString(ev.Location, 2) {
		u := strings.TrimRight(strings.Trim(strings.TrimSpace(m), "<>"), ".,;:!?)>]\"'")
		if isSafeWebURL(u) {
			return u, a.tr("Link öffnen ↗", "Open Link ↗")
		}
	}
	return "", ""
}

func (a *App) eventHasDetails(ev backend.CalendarEvent) bool {
	if strings.TrimSpace(cleanEventFullText(ev.Description)) != "" {
		return true
	}
	if strings.TrimSpace(ev.Location) != "" || strings.TrimSpace(ev.Organizer) != "" || len(ev.Attendees) > 0 {
		return true
	}
	return len(ExtractEventLinks(ev)) > 0
}

// renderEventDetails renders full, selectable event details (links, metadata, complete description).
func (a *App) renderEventDetails(ev backend.CalendarEvent, keyPrefix string, showPrimaryJoin bool) {
	links := ExtractEventLinks(ev)
	joinURL, joinLabel := a.eventJoinLink(ev)

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if showPrimaryJoin && joinURL != "" {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
			iconLabelBtn("", iconLink, joinLabel, true, joinURL).OnClick(func() {
				_ = openExternalURL(joinURL)
			})
			ui.Text(truncateText(joinURL, 60)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted)).Selectable()
		})
	}

	// The join link has its own button: the list holds the others, the first few unless expanded.
	var others []ExtractedLink
	for _, lk := range links {
		if joinURL == "" || linkKey(lk.URL) != linkKey(joinURL) || !showPrimaryJoin {
			others = append(others, lk)
		}
	}

	ui.Column().Key(keyPrefix+"-sel").Style(style.Width(style.Fill), style.Gap(6)).Selectable().Children(func() {
		if loc := strings.TrimSpace(ev.Location); loc != "" {
			ui.Text(a.tr("Ort: ", "Location: ")+loc).Style(style.FontSize(12), style.TextColor(style.Palette.Text))
		}
		if org := strings.TrimSpace(ev.Organizer); org != "" {
			ui.Text(a.tr("Organisator: ", "Organizer: ")+org).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		}
		a.renderAttendees(keyPrefix+"-att", ev.Attendees, ev.ResponseStatus, true)
	})

	if len(others) > 0 {
		if a.attExpanded == nil {
			a.attExpanded = map[string]bool{}
		}
		linksKey := keyPrefix + "-links"
		shown := others
		if !a.attExpanded[linksKey] && len(others) > eventLinksCollapsed+1 {
			shown = others[:eventLinksCollapsed]
		}
		ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			ui.Text(a.tr("Links in diesem Termin:", "Links in this event:")).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
				for i, lk := range shown {
					lkCopy := lk
					primary := lkCopy.URL == joinURL && !showPrimaryJoin
					iconLabelBtn(fmt.Sprintf("%s-lk-%d", linksKey, i), iconExternal, lkCopy.Label, primary, lkCopy.URL).OnClick(func() {
						_ = openExternalURL(lkCopy.URL)
					})
				}
				if len(shown) < len(others) {
					ui.Button(a.trf("+%d weitere", "+%d more", len(others)-len(shown))).Key(linksKey + "-more").Style(style.Padding(3, 8)).OnClick(func() {
						a.attExpanded[linksKey] = true
						a.notifyUI()
					})
				}
			})
		})
	}

	ui.Column().Key(keyPrefix+"-desc").Style(style.Width(style.Fill), style.Gap(6)).Selectable().Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if full := cleanEventFullText(ev.Description); full != "" {
			ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(6), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(func() {
				ui.Text(full).Style(style.FontSize(12), style.LineHeight(1.45), style.TextColor(style.Palette.Text))
			})
		}
	})
}

func (a *App) renderEventDetailModal() {
	a.modal(&a.evDetailOpen, func() {
		ev := a.evDetail
		evClr := a.calColorForEvent(ev, style.Palette.Accent)
		// TODO(mygo 1.0): .Width(a.modalW(580)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .MaxHeight(a.modalH(640)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(a.modalW(580)), style.MaxHeight(a.modalH(640)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(12)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .Background(evClr) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(style.Width(5), style.Height(32), style.Radius(3), style.Background(evClr), style.NoShrink(true))
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
						ui.Text(ev.Title).Style(style.FontSize(15), style.FontWeight(style.Bold)).Selectable()
						if ev.IsRecurring || ev.RecurrenceID != "" || ev.RecurrenceRule != "" {
							pillBadge(a.recurrenceBadgeText(ev), style.Palette.Background, style.Palette.TextMuted)
						}
					})
					sub := formatEventRangeLang(ev.AllDay, ev.Start, ev.End, a.uiLang())
					if dk := eventDayKey(ev.Start); dk != "" {
						sub = dayHeadingLang(dk, a.uiLang()) + " · " + sub
					}
					if ev.Calendar != "" {
						sub += " · " + ev.Calendar
					}
					ui.Text(sub).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted)).Selectable()
				})
				// TODO(mygo 1.0): this handler changes a.evDetailOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
				iconBtn("", iconX, a.tr("Schließen", "Close"), style.Palette.TextMuted, false).OnClick(func() {
					a.evDetailOpen = false
					a.notifyUI()
				})
			})

			ui.Divider()

			ui.ScrollView().Key("evd-scroll").TrackScroll(a.scrollState("evd-scroll")).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.MaxHeight(440)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if a.eventHasDetails(ev) {
						a.renderEventDetails(ev, "evd", true)
					} else {
						ui.Text(a.tr("Keine weiteren Details zu diesem Termin.", "No additional details for this event.")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					}
				})
			})

			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				if (!a.readOnly || a.isDirectMode()) && !ev.ReadOnly {
					// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
					iconLabelBtn("", iconPen, a.tr("Bearbeiten", "Edit"), false, a.tr("Termin bearbeiten", "Edit event")).OnClick(func() {
						a.evDetailOpen = false
						a.OpenEditEventModal(ev)
					})
					// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
					iconLabelBtn("", iconTrash, a.tr("Löschen", "Delete"), false, a.tr("Termin löschen…", "Delete event…")).OnClick(func() {
						a.evDetailOpen = false
						a.RequestDeleteCalendarEvent(ev)
					})
				}
				ui.Spacer()
				ui.PrimaryButton(a.tr("Schließen", "Close")).Key("evd-close").OnClick(func() {
					a.evDetailOpen = false
					a.notifyUI()
				})
			})
		})
	})
}
