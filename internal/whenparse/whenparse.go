// Package whenparse reads dates and times as people type them, in German and English at once:
// "Coffee with Ali tomorrow at 3", "Standup jeden Montag 9:30", "fri 3pm", "morgen 8:30". It works
// on this device alone, from fixed rules: the same text always gives the same time.
package whenparse

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Repeat is how often an event comes again.
type Repeat int

const (
	Once Repeat = iota
	Daily
	Weekly
	Monthly
	Yearly
)

// Event is what a line of text says about an event.
type Event struct {
	Title      string // the text without the date and time
	Start, End time.Time
	AllDay     bool // no time was given; End is the last day
	Repeat     Repeat
}

// MorningHour is the hour meant when only a day is given to be reminded or to send.
const MorningHour = 8

// ParseEvent reads the date, time, length and repetition out of text; ok is false when it names
// neither a day nor a time. A time that has passed today means tomorrow, a date the next year.
func ParseEvent(text string, now time.Time) (Event, bool) {
	p := parse(text, now, false)
	start, timed, ok := p.start()
	if !ok {
		return Event{}, false
	}
	ev := Event{Title: p.rest(), Start: start, End: start, AllDay: !timed, Repeat: p.repeat}
	if !timed {
		return ev, true
	}
	switch {
	case p.until != nil:
		end := func(day, hour int) time.Time {
			return time.Date(start.Year(), start.Month(), start.Day()+day, hour, p.until.m, 0, 0, start.Location())
		}
		// "9 to 5" ends in the afternoon, "22 bis 2" the next day.
		ev.End = end(0, p.until.h)
		if !ev.End.After(start) && !p.until.exact && p.until.h < 12 {
			ev.End = end(0, p.until.h+12)
		}
		if !ev.End.After(start) {
			ev.End = end(1, p.until.h)
		}
	case p.length > 0:
		ev.End = start.Add(p.length)
	default:
		ev.End = start.Add(time.Hour)
	}
	return ev, true
}

// ParseWhen reads text that is nothing but a point in time, "fri 3pm" or "morgen": a day alone
// means its morning. ok is false when anything else is in it. The time can lie in the past
// ("today 8:00" in the evening).
func ParseWhen(text string, now time.Time) (time.Time, bool) {
	p := parse(text, now, true)
	start, timed, ok := p.start()
	if !ok || p.rest() != "" || p.until != nil || p.length > 0 || p.repeat != Once {
		return time.Time{}, false
	}
	if !timed {
		start = time.Date(start.Year(), start.Month(), start.Day(), MorningHour, 0, 0, 0, start.Location())
	}
	return start, true
}

// part is a part of the day.
type part int

const (
	noPart part = iota
	morning
	forenoon
	noon
	afternoon
	evening
	night
)

func (p part) hour() int { return [...]int{0, MorningHour, 10, 12, 15, 19, 22}[p] }

// clock is a time as typed.
type clock struct {
	h, m  int
	exact bool // 24-hour, am or pm: nothing to guess
	late  int  // up to this hour a bare "at 3" means the afternoon
}

func (c clock) at(p part) (int, int) {
	switch {
	case c.exact || c.h == 0 || c.h > 12:
		return c.h, c.m
	case p == morning || p == forenoon:
		return c.h % 12, c.m
	case p == night:
		if c.h >= 6 && c.h < 12 {
			return c.h + 12, c.m
		}
		return c.h % 12, c.m
	case (p == afternoon || p == evening) && c.h < 12:
		return c.h + 12, c.m
	case p == noPart && c.h <= c.late:
		return c.h + 12, c.m
	}
	return c.h, c.m
}

type parser struct {
	text     string // what was understood is overwritten with mark
	now      time.Time
	loose    bool // the text is a time and nothing else: short forms count
	day      time.Time
	hasDay   bool
	exact    time.Time // "in 2 hours"
	clock    *clock
	until    *clock
	part     part
	length   time.Duration
	repeat   Repeat
	nextWeek bool
	weekday  int // -1: none
}

const (
	mark = "\x01"
	stop = "\x02" // keeps words apart that only look like they belong together
)

// germanAm is "am" after a number that is not a.m.: "5 am Tag", "um 8 am Freitag".
var germanAm = re(`(\d)\s+(am\s+(?:tag|abend|morgen|nachmittag|vormittag|mittag|wochenende|\d{1,2}\.|(?:son|mon|diens|donners|frei|sams)tag|mittwoch|sonnabend))`)

func (p *parser) today() time.Time { return p.date(p.now.Year(), p.now.Month(), p.now.Day()) }
func (p *parser) date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, p.now.Location())
}
func (p *parser) setDay(d time.Time) bool {
	if p.hasDay || p.weekday >= 0 || !p.exact.IsZero() {
		return false
	}
	p.day, p.hasDay = d, true
	return true
}

func (p *parser) start() (t time.Time, timed, ok bool) {
	if !p.exact.IsZero() {
		return p.exact, true, true
	}
	timed = p.clock != nil || p.part != noPart
	if !timed && !p.hasDay && p.weekday < 0 && !p.nextWeek && p.repeat == Once {
		return time.Time{}, false, false
	}
	h, m := p.part.hour(), 0
	if p.clock != nil {
		h, m = p.clock.at(p.part)
	}
	day, step := p.day, 0
	switch {
	case p.hasDay:
	case p.weekday >= 0:
		day = p.today().AddDate(0, 0, (p.weekday-int(p.now.Weekday())+7)%7)
		step = 7
		if p.nextWeek {
			monday := p.today().AddDate(0, 0, 7-(int(p.now.Weekday())+6)%7)
			day, step = monday.AddDate(0, 0, (p.weekday+6)%7), 0
		} else if !timed && day.Equal(p.today()) && p.repeat == Once {
			day = day.AddDate(0, 0, 7)
		}
	case p.nextWeek:
		day = p.today().AddDate(0, 0, 7-(int(p.now.Weekday())+6)%7)
	default:
		day, step = p.today(), 1
	}
	at := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, day.Location())
	if timed && step > 0 && !at.After(p.now) {
		at = time.Date(day.Year(), day.Month(), day.Day()+step, h, m, 0, 0, day.Location())
	}
	return at, timed, true
}

var (
	spaces    = regexp.MustCompile(`\s+`)
	markRuns  = regexp.MustCompile(`[\s,;–-]*` + mark + `[\s,;–` + mark + `-]*`)
	fillerEnd = regexp.MustCompile(`^[\s,;:–-]+|[\s,;:–-]+$`)
)

func (p *parser) rest() string {
	t := markRuns.ReplaceAllString(strings.ReplaceAll(p.text, stop, ""), " ")
	return fillerEnd.ReplaceAllString(strings.TrimSpace(spaces.ReplaceAllString(t, " ")), "")
}

// Words. Longer forms come first: Go takes the first alternative that fits.
const (
	dayNames = `sonntag|montag|dienstag|mittwoch|donnerstag|freitag|samstag|sonnabend|sunday|monday|tuesday|wednesday|thursday|friday|saturday|thurs|tues|thu|tue|fri`
	// dayShort are words of their own as well ("do", "so", "sat").
	dayShort   = `mon|wed|sat|sun|mo|di|mi|do|fr|sa|so`
	monthNames = `januar|jänner|january|jan|februar|february|feb|märz|maerz|march|mär|mar|april|apr|mai|may|juni|june|jun|juli|july|jul|august|aug|september|sept|sep|oktober|october|okt|oct|november|nov|dezember|december|dez|dec`
	partNames  = `morgen|früh|vormittag|mittag|nachmittag|abend|nacht|morning|noon|afternoon|evening|night`
	clockForm  = `(\d{1,2})(?:[:.](\d{2}))?`
	suffix     = `uhr|a\.m\.|p\.m\.|am|pm|h`
	atWord     = `um|gegen|ab|at|around|@`
	countWord  = `\d{1,3}|einer|einem|eine|ein|an|a|zwei|drei|vier|two|three|four`
)

func re(s string) *regexp.Regexp { return regexp.MustCompile(`(?i)` + s) }

var weekdays = map[string]int{
	"sonntag": 0, "sunday": 0, "sun": 0, "so": 0, "montag": 1, "monday": 1, "mon": 1, "mo": 1,
	"dienstag": 2, "tuesday": 2, "tues": 2, "tue": 2, "di": 2, "mittwoch": 3, "wednesday": 3, "wed": 3, "mi": 3,
	"donnerstag": 4, "thursday": 4, "thurs": 4, "thu": 4, "do": 4, "freitag": 5, "friday": 5, "fri": 5, "fr": 5,
	"samstag": 6, "sonnabend": 6, "saturday": 6, "sat": 6, "sa": 6,
}

func month(s string) time.Month {
	s = strings.ToLower(s)
	for i, names := range []string{"jan jän", "feb", "mär mae mar", "apr", "mai may", "jun", "jul", "aug", "sep", "okt oct", "nov", "dez dec"} {
		for _, n := range strings.Fields(names) {
			if strings.HasPrefix(s, n) {
				return time.Month(i + 1)
			}
		}
	}
	return 0
}

func count(s string) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	switch strings.ToLower(s) {
	case "zwei", "two":
		return 2
	case "drei", "three":
		return 3
	case "vier", "four":
		return 4
	}
	return 1
}

func partOf(s string) part {
	switch s = strings.TrimSuffix(strings.ToLower(s), "s"); s {
	case "morgen", "früh", "morning":
		return morning
	case "vormittag":
		return forenoon
	case "mittag", "noon":
		return noon
	case "nachmittag", "afternoon":
		return afternoon
	case "abend", "evening":
		return evening
	}
	return night
}

// rule understands one way to say something; do gets the matched groups and says whether they
// make sense.
type rule struct {
	re *regexp.Regexp
	do func(p *parser, g []string) bool
}

var rules = []rule{
	// --- Repetition ---
	{re(`(?:jeden|every|each)\s+(` + dayNames + `|` + dayShort + `)\.?`), func(p *parser, g []string) bool { return p.every(Weekly, g[1]) }},
	{re(`(sonntag|montag|dienstag|mittwoch|donnerstag|freitag|samstag|sonnabend)s`), func(p *parser, g []string) bool { return p.every(Weekly, g[1]) }},
	{re(`mondays|tuesdays|wednesdays|thursdays|fridays|saturdays|sundays`), func(p *parser, g []string) bool { return p.every(Weekly, strings.TrimSuffix(g[0], "s")) }},
	{re(`täglich|jeden\s+tag|daily|every\s+day`), func(p *parser, _ []string) bool { return p.every(Daily, "") }},
	{re(`wöchentlich|jede\s+woche|weekly|every\s+week`), func(p *parser, _ []string) bool { return p.every(Weekly, "") }},
	{re(`monatlich|jeden\s+monat|monthly|every\s+month`), func(p *parser, _ []string) bool { return p.every(Monthly, "") }},
	{re(`jährlich|jedes\s+jahr|yearly|annually|every\s+year`), func(p *parser, _ []string) bool { return p.every(Yearly, "") }},

	// --- From now ---
	{re(`in\s+(?:einer\s+halben\s+stunde|half\s+an\s+hour)`), func(p *parser, _ []string) bool { return p.fromNow(30 * time.Minute) }},
	{re(`in\s+(` + countWord + `)\s*(?:minuten|minute|minutes|mins|min)`), func(p *parser, g []string) bool { return p.fromNow(time.Duration(count(g[1])) * time.Minute) }},
	{re(`in\s+(` + countWord + `)\s*(?:stunden|stunde|std|hours|hour|hrs|hr|h)`), func(p *parser, g []string) bool { return p.fromNow(time.Duration(count(g[1])) * time.Hour) }},
	{re(`in\s+(` + countWord + `)\s+(?:tagen|tag|days|day)`), func(p *parser, g []string) bool { return p.setDay(p.today().AddDate(0, 0, count(g[1]))) }},
	{re(`in\s+(` + countWord + `)\s+(?:wochen|woche|weeks|week)`), func(p *parser, g []string) bool { return p.setDay(p.today().AddDate(0, 0, 7*count(g[1]))) }},
	{re(`in\s+(` + countWord + `)\s+(?:monaten|monat|months|month)`), func(p *parser, g []string) bool { return p.setDay(p.monthsOn(count(g[1]))) }},

	// --- Dates ---
	{re(`(?:am\s+|on\s+)?(\d{4})-(\d{2})-(\d{2})`), func(p *parser, g []string) bool { return p.ymd(g[1], g[2], g[3]) }},
	{re(`(?:(?:am|on|den)\s+)?(\d{1,2})\.\s?(\d{1,2})\.(?:\s?(\d{4})|(\d{2}))`), func(p *parser, g []string) bool { return p.ymd(g[3]+g[4], g[2], g[1]) }},
	{re(`(?:(?:am|on|den)\s+)?(\d{1,2})\.(\d{1,2})\.`), func(p *parser, g []string) bool { return p.ymd("", g[2], g[1]) }},
	{re(`(?:am|den)\s+(\d{1,2})\.(\d{1,2})`), func(p *parser, g []string) bool { return p.ymd("", g[2], g[1]) }},
	{re(`(?:(?:am|on|den|the)\s+)*(\d{1,2})(?:\.|st|nd|rd|th)?\s*(?:of\s+)?(` + monthNames + `)\.?(?:,?\s+(\d{4}))?`), func(p *parser, g []string) bool {
		return p.ymd(g[3], strconv.Itoa(int(month(g[2]))), g[1])
	}},
	{re(`(?:on\s+)?(` + monthNames + `)\.?\s+(?:the\s+)?(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?`), func(p *parser, g []string) bool {
		return p.ymd(g[3], strconv.Itoa(int(month(g[1]))), g[2])
	}},
	{re(`(on\s+)?(\d{1,2})/(\d{1,2})(?:/(\d{4}|\d{2}))?`), func(p *parser, g []string) bool {
		if g[1] == "" && g[4] == "" && !p.loose { // "24/7", "1/2"
			return false
		}
		if n, _ := strconv.Atoi(g[2]); n > 12 {
			return p.ymd(g[4], g[3], g[2])
		}
		return p.ymd(g[4], g[2], g[3])
	}},

	// --- Times ---
	{re(`(?:(von|from|` + atWord + `)\s*)?` + clockForm + `(?:\s*(` + suffix + `))?\s*(?:-|–|bis|to|until|till)\s*` + clockForm + `(?:\s*(` + suffix + `))?`), (*parser).span},
	{re(`(?:um\s+|gegen\s+)?halb\s+(\d{1,2})(?:\s+uhr)?`), func(p *parser, g []string) bool { return p.quarter(g[1], -30) }},
	{re(`(?:(?:um|gegen|at)\s+)?(?:viertel\s+vor|(?:a\s+)?quarter\s+to)\s+(\d{1,2})(?:\s+uhr)?`), func(p *parser, g []string) bool { return p.quarter(g[1], -15) }},
	{re(`(?:(?:um|gegen|at)\s+)?(?:viertel\s+nach|(?:a\s+)?quarter\s+past)\s+(\d{1,2})(?:\s+uhr)?`), func(p *parser, g []string) bool { return p.quarter(g[1], 15) }},
	{re(`(?:at\s+)?half\s+past\s+(\d{1,2})`), func(p *parser, g []string) bool { return p.quarter(g[1], 30) }},
	{re(`(?:(` + atWord + `)\s*)?(\d{1,2})\s+uhr\s+(\d{2})`), func(p *parser, g []string) bool { return p.setClock(g[1], g[2], g[3], "uhr") }},
	{re(`(?:(` + atWord + `)\s*)?` + clockForm + `\s*(` + suffix + `)`), func(p *parser, g []string) bool {
		if g[4] == "h" && g[1] == "" && !p.loose { // "2h" is a length
			return false
		}
		return p.setClock(g[1], g[2], g[3], g[4])
	}},
	{re(`(?:(` + atWord + `)\s*)?(\d{1,2}):(\d{2})`), func(p *parser, g []string) bool { return p.setClock(g[1], g[2], g[3], "") }},
	{re(`(` + atWord + `)\s*` + clockForm), func(p *parser, g []string) bool { return p.setClock(g[1], g[2], g[3], "") }},
	{re(`(?:um\s+|at\s+)?(?:mitternacht|midnight)`), func(p *parser, _ []string) bool { return p.setClockTo(clock{h: 0, exact: true}) }},

	// --- Days by name ---
	{re(`(heute|gestern|today|` + dayNames + `|` + dayShort + `)\s+morgen`), func(p *parser, g []string) bool {
		if p.part != noPart || !p.named(g[1]) {
			return false
		}
		p.part = morning
		return true
	}},
	{re(`(?:tonight|heute\s+(?:abend|nacht))`), func(p *parser, _ []string) bool {
		if p.part != noPart || !p.setDay(p.today()) {
			return false
		}
		p.part = evening
		return true
	}},
	{re(`übermorgen|uebermorgen|(?:the\s+)?day\s+after\s+tomorrow`), func(p *parser, _ []string) bool { return p.setDay(p.today().AddDate(0, 0, 2)) }},
	{re(`heute|today`), func(p *parser, _ []string) bool { return p.setDay(p.today()) }},
	{re(`morgen|tomorrow|tmrw`), func(p *parser, _ []string) bool { return p.setDay(p.today().AddDate(0, 0, 1)) }},
	{re(`(?:in\s+der\s+|in\s+)?(?:nächste[rn]?|kommende[rn]?|next)\s+(?:woche|week)`), func(p *parser, _ []string) bool {
		if p.hasDay || p.nextWeek || !p.exact.IsZero() {
			return false
		}
		p.nextWeek = true
		return true
	}},
	{re(`(?:im\s+)?(?:nächsten|kommenden|next)\s+(?:monat|month)`), func(p *parser, _ []string) bool {
		return p.setDay(p.date(p.now.Year(), p.now.Month()+1, 1))
	}},
	{re(`(?:am\s+|dieses\s+|this\s+|on\s+the\s+|at\s+the\s+)?(?:wochenende|weekend)`), func(p *parser, _ []string) bool {
		if !p.loose {
			return false // which day?
		}
		return p.named("samstag")
	}},
	{re(`(?:(?:am|on|this|diesen|next|nächsten|kommenden)\s+)*(` + dayNames + `)\.?`), func(p *parser, g []string) bool { return p.named(g[1]) }},
	{re(`(?:am|on|this|diesen|next|nächsten|kommenden)\s+(` + dayShort + `)\.?`), func(p *parser, g []string) bool { return p.named(g[1]) }},
	{re(`(` + dayShort + `)\.?,?\s*` + mark), func(p *parser, g []string) bool { return p.named(g[1]) }},
	{re(`(` + dayShort + `)\.?`), func(p *parser, g []string) bool { return p.loose && p.named(g[1]) }},

	// --- Parts of the day ---
	{re(`(?:am\s+|in\s+the\s+|at\s+)(` + partNames + `)`), func(p *parser, g []string) bool { return p.setPart(g[1]) }},
	{re(mark + `[\s,]*(` + partNames + `)`), func(p *parser, g []string) bool { return p.setPart(g[1]) }},
	{re(`morgens|vormittags|mittags|nachmittags|abends|nachts`), func(p *parser, g []string) bool { return p.setPart(g[0]) }},
	{re(partNames), func(p *parser, g []string) bool { return p.loose && p.setPart(g[0]) }},

	// --- A bare hour after a day, at the end: "fri 3", "morgen 8" ---
	{re(mark + `[\s,]*(\d{1,2})\s*$`), func(p *parser, g []string) bool {
		return (p.hasDay || p.weekday >= 0) && p.setClock("um", g[1], "", "")
	}},
	{re(`^\s*(\d{1,2})[\s,` + stop + `]*` + mark), func(p *parser, g []string) bool { return p.loose && p.setClock("um", g[1], "", "") }},

	// --- Length ---
	{re(`(?:für|for)\s+(?:eine\s+halbe\s+stunde|half\s+an\s+hour)`), func(p *parser, _ []string) bool { return p.setLength(0.5, time.Hour) }},
	{re(`(?:für|for|` + mark + `)[\s,]*(\d{1,3}(?:[.,]\d)?|eine|an|a)\s*(stunden|stunde|std|hours|hour|hrs|hr|h|minuten|minutes|minute|mins|min)`), func(p *parser, g []string) bool {
		n, err := strconv.ParseFloat(strings.Replace(g[1], ",", ".", 1), 64)
		if err != nil {
			n = 1
		}
		unit := time.Hour
		if strings.HasPrefix(strings.ToLower(g[2]), "m") {
			unit = time.Minute
		}
		return p.setLength(n, unit)
	}},
}

func parse(text string, now time.Time, loose bool) *parser {
	text = strings.NewReplacer(mark, " ", stop, " ").Replace(text)
	p := &parser{text: germanAm.ReplaceAllString(text, "$1 "+stop+"$2"), now: now, loose: loose, weekday: -1}
	for _, r := range rules {
		for from := 0; from < len(p.text); {
			loc := r.re.FindStringSubmatchIndex(p.text[from:])
			if loc == nil {
				break
			}
			g := make([]string, len(loc)/2)
			for i := range g {
				if loc[2*i] >= 0 {
					g[i] = p.text[from+loc[2*i] : from+loc[2*i+1]]
				}
			}
			a, b := from+loc[0], from+loc[1]
			if a < b && p.standsAlone(a, b) && r.do(p, g) {
				p.text = p.text[:a] + mark + p.text[b:]
				break
			}
			_, n := utf8.DecodeRuneInString(p.text[a:])
			from = a + max(n, 1)
		}
	}
	return p
}

// standsAlone reports whether text[a:b] is not a piece of a longer word, number or address.
func (p *parser) standsAlone(a, b int) bool {
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	before, _ := utf8.DecodeLastRuneInString(p.text[:a])
	first, _ := utf8.DecodeRuneInString(p.text[a:])
	if a > 0 && first != '\x01' && (word(before) || strings.ContainsRune("/._:-#@+$€", before)) {
		return false
	}
	after, n := utf8.DecodeRuneInString(p.text[b:])
	last, _ := utf8.DecodeLastRuneInString(p.text[:b])
	if b == len(p.text) || last == '\x01' {
		return true
	}
	if word(after) || strings.ContainsRune("/_%€$@", after) {
		return false
	}
	next, _ := utf8.DecodeRuneInString(p.text[b+n:])
	return !(strings.ContainsRune(".:-,'’", after) && word(next))
}

func (p *parser) every(r Repeat, weekday string) bool {
	if p.repeat != Once || (weekday != "" && !p.named(weekday)) {
		return false
	}
	p.repeat = r
	return true
}

func (p *parser) named(s string) bool {
	switch s = strings.ToLower(s); s {
	case "heute", "today":
		return p.setDay(p.today())
	}
	d, ok := weekdays[s]
	if !ok || p.weekday >= 0 || !p.exact.IsZero() {
		return false
	}
	// "Friday 24.12.": the date counts, the weekday only goes with it.
	if p.hasDay {
		return int(p.day.Weekday()) == d
	}
	p.weekday = d
	return true
}

func (p *parser) fromNow(d time.Duration) bool {
	if d <= 0 || p.repeat != Once {
		return false
	}
	p.exact = p.now.Add(d).Truncate(time.Minute)
	return true
}

func (p *parser) monthsOn(n int) time.Time {
	first := p.date(p.now.Year(), p.now.Month()+time.Month(n), 1)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(p.now.Day(), last)-1)
}

func (p *parser) ymd(year, mon, day string) bool {
	m, _ := strconv.Atoi(mon)
	d, _ := strconv.Atoi(day)
	y, err := strconv.Atoi(year)
	if err != nil {
		y = p.now.Year()
	} else if y < 100 {
		y += 2000
	}
	valid := func(t time.Time) bool { return m >= 1 && m <= 12 && t.Month() == time.Month(m) && t.Day() == d }
	t := p.date(y, time.Month(m), d)
	if err != nil {
		// Without a year: the next one, also for the 29th of February.
		for i := 0; i < 8 && (!valid(t) || t.Before(p.today())); i++ {
			y++
			t = p.date(y, time.Month(m), d)
		}
	}
	return valid(t) && p.setDay(t)
}

func newClock(at, hour, minute, suf string) (clock, bool) {
	h, err := strconv.Atoi(hour)
	m, _ := strconv.Atoi(minute)
	if err != nil || h > 24 || m > 59 || (h == 24 && m > 0) {
		return clock{}, false
	}
	at, suf = strings.ToLower(at), strings.ReplaceAll(strings.ToLower(suf), ".", "")
	c := clock{h: h % 24, m: m, exact: h > 12 || strings.HasPrefix(hour, "0")}
	switch suf {
	case "am", "pm":
		if h < 1 || h > 12 {
			return clock{}, false
		}
		c.h, c.exact = h%12, true
		if suf == "pm" {
			c.h += 12
		}
	case "uhr", "h":
		if minute == "" {
			c.late = 5
		}
	default:
		if minute == "" || at == "at" {
			c.late = 6
		}
	}
	return c, true
}

func (p *parser) setClock(at, hour, minute, suf string) bool {
	c, ok := newClock(at, hour, minute, suf)
	return ok && p.setClockTo(c)
}

func (p *parser) setClockTo(c clock) bool {
	if p.clock != nil || !p.exact.IsZero() {
		return false
	}
	p.clock = &c
	return true
}

func (p *parser) quarter(hour string, minutes int) bool {
	c, ok := newClock("at", hour, "", "")
	if !ok || c.h == 0 {
		return false
	}
	if minutes < 0 {
		if c.h--; c.h == 0 {
			c.h = 12
		}
		minutes += 60
	}
	c.m = minutes
	return p.setClockTo(c)
}

// span is "15-16 Uhr", "3-4pm", "from 9 to 5", "10:00–11:30".
func (p *parser) span(g []string) bool {
	at, suf1, suf2 := g[1], g[4], g[7]
	if at == "" && suf1 == "" && suf2 == "" && (g[3] == "" || g[6] == "") && !p.loose {
		return false // "2-3 people"
	}
	if suf1 == "" && !strings.HasPrefix(strings.ToLower(suf2), "p") && !strings.HasPrefix(strings.ToLower(suf2), "a") {
		suf1 = suf2
	}
	from, ok1 := newClock(at, g[2], g[3], suf1)
	to, ok2 := newClock(at, g[5], g[6], suf2)
	if !ok1 || !ok2 || p.clock != nil {
		return false
	}
	if s := strings.ToLower(suf2); suf1 == "" && !from.exact && strings.HasPrefix(s, "p") {
		// "3-4pm" is the afternoon, "11-1pm" starts before noon.
		from.exact = true
		if from.h < 12 && from.h+12 < to.h {
			from.h += 12
		}
	} else if suf1 == "" && strings.HasPrefix(s, "a") {
		from.exact = true
	}
	if !p.setClockTo(from) {
		return false
	}
	p.until = &to
	return true
}

func (p *parser) setPart(s string) bool {
	if p.part != noPart || !p.exact.IsZero() {
		return false
	}
	p.part = partOf(s)
	return true
}

func (p *parser) setLength(n float64, unit time.Duration) bool {
	d := time.Duration(n * float64(unit))
	if p.length > 0 || p.until != nil || d <= 0 || (p.clock == nil && p.part == noPart && p.exact.IsZero()) {
		return false
	}
	p.length = d
	return true
}
