package whenparse

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The words. Longer forms come first: Go takes the first alternative that fits.
const (
	dayDE = `sonntag|montag|dienstag|mittwoch|donnerstag|freitag|samstag|sonnabend`
	dayEN = `sunday|monday|tuesday|wednesday|thursday|friday|saturday|thurs|tues|thu|fri`
	// Short names that are words of their own as well: "do", "so", "tue", "sat".
	shortDE    = `mo|di|mi|do|fr|sa|so`
	shortEN    = `mon|tue|wed|sat|sun`
	monthNames = `januar|jänner|january|jan|februar|february|feb|märz|maerz|march|mär|mar|april|apr|mai|may|juni|june|jun|juli|july|jul|august|aug|september|sept|sep|oktober|october|okt|oct|november|nov|dezember|december|dez|dec`
	partDE     = `früh|vormittag|mittag|nachmittag|abend|nacht`
	partEN     = `morning|noon|afternoon|evening|night`
	clockForm  = `(\d{1,2})(?:[:.](\d{2}))?`
	suffix     = `uhr|a\.m\.|p\.m\.|am|pm`
	atWord     = `um|gegen|ab|at|around|@`
	countWord  = `\d{1,3}(?:[.,]\d)?|einer|einem|eine|ein|an|a|zwei|drei|vier|fünf|sechs|sieben|acht|neun|zehn|elf|zwölf|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve`
	hourWord   = `stunden|stunde|std|hours|hour|hrs|hr|h`
	minuteWord = `minuten|minute|minutes|mins|min`
	next       = `nächste[nrs]?|kommende[nrs]?|next`
)

// timeWords are the words a phrase can be made of.
var timeWords = func() map[string]bool {
	m := map[string]bool{}
	for _, s := range []string{dayDE, dayEN, shortDE, shortEN, monthNames, partDE, partEN, atWord, hourWord, minuteWord, countWord,
		`uhr|a.m|p.m|am|pm|jeden|jede|jedes|every|each|tag|woche|monat|jahr|day|week|month|year|tagen|days|wochen|weeks|monaten|months`,
		`täglich|daily|wöchentlich|weekly|monatlich|monthly|jährlich|yearly|annually|in|half|halben|halbe|den|on|the|of|der|im`,
		`-|–|bis|to|until|till|von|from|halb|viertel|quarter|past|vor|nach|mitternacht|midnight`,
		`heute|today|tonight|morgen|übermorgen|uebermorgen|tomorrow|tmrw|after|this|dieses|diesen|wochenende|weekend`,
		`nächste|nächsten|nächster|nächstes|kommende|kommenden|kommender|kommendes|next|übernächste|übernächster|übernächsten|für|for`} {
		for _, w := range strings.Split(s, "|") {
			m[w] = true
		}
	}
	for _, d := range strings.Split(dayDE, "|") {
		m[d+"s"], m[d+"morgen"] = true, true
		for _, p := range strings.Split(partDE, "|") {
			m[d+p] = true
		}
	}
	for _, d := range []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"} {
		m[d+"s"] = true
	}
	for _, p := range strings.Split("morgen|"+partDE, "|") {
		m[p+"s"] = true
	}
	return m
}()

var (
	// partBefore and partAfter next to a phrase say that it is only a part of what is meant.
	partBefore = strings.Fields("bis until till von vom from zwischen between und and oder or & + - – nach after vor before by seit since alle every each jede jeden jeder jedes other zweiten letzten letzte letzter last gestern übernächsten übernächste")
	partAfter  = strings.Fields("bis to until till und and oder or & + - – / through thru")
	// numbered things have numbers that are no dates.
	numbered   = strings.Fields("raum room zimmer version v release kapitel chapter gleis haus gate platz seite page punkt § nr no")
	partNext   = regexp.MustCompile(`^(?:morgens|vormittags|mittags|nachmittags|abends|nachts)\b`)
	yearLike   = regexp.MustCompile(`^(?:19|20)\d\d$`)
	slashDate  = regexp.MustCompile(`(?:^|[\s(])\d{1,2}/\d{1,2}(?:/\d{2,4})?(?:$|[\s,;)])`)
	english    = regexp.MustCompile(`\b(?:` + dayEN + `|` + shortEN + `|today|tonight|tomorrow|tmrw|next|this|on|at|every|each|daily|weekly)\b`)
	clockAfter = strings.Fields("uhr am pm a.m p.m")
	// looksLikeTime finds in a title what was not understood.
	looksLikeTime = regexp.MustCompile(`[\s(](?:` +
		`(?:` + dayDE + `)(?:s|morgen|` + partDE + `)?|sunday|monday|tuesday|wednesday|thursday|friday|saturday|heute|morgen|übermorgen|today|tomorrow|tonight|` +
		`oster(?:sonntag|montag)|pfingst(?:sonntag|montag)|gestern|yesterday|werktags|wochentags|weekdays|weekends|bi-?weekly|(?:alle|every)\s+(?:\d|zwei|drei|two|three)[^\s]*|außer|except|` +
		`utc|gmt|cet|cest|mez|mesz|est|edt|cst|cdt|pst|pdt|(?:anfang|mitte|ende|mid|early|late)\s+(?:` + monthNames + `)|` +
		`(?:` + dayDE + `)(?:` + partDE + `)s|` +
		`jeden|every|täglich|wöchentlich|monatlich|jährlich|\d{1,2}[:.]\d{2}\s*(?:uhr|am|pm)?|\d{1,2}\s*(?:uhr|pm)|\d{1,2}\.\d{1,2}\.(?:\s*[-–]\s*[\d.]+)?|` +
		`(?:` + dayDE + `|` + dayEN + `|` + shortDE + `|` + shortEN + `)\.?\s*[-–/&+]\s*(?:` + dayDE + `|` + dayEN + `|` + shortDE + `|` + shortEN + `)\.?|` +
		`\d{1,2}\.\s*(?:` + monthNames + `)` +
		`)[\s,;)]`)
)

var weekdays = map[string]int{
	"sonntag": 0, "sunday": 0, "sun": 0, "so": 0, "montag": 1, "monday": 1, "mon": 1, "mo": 1,
	"dienstag": 2, "tuesday": 2, "tues": 2, "tue": 2, "di": 2, "mittwoch": 3, "wednesday": 3, "wed": 3, "mi": 3,
	"donnerstag": 4, "thursday": 4, "thurs": 4, "thu": 4, "do": 4, "freitag": 5, "friday": 5, "fri": 5, "fr": 5,
	"samstag": 6, "sonnabend": 6, "saturday": 6, "sat": 6, "sa": 6,
}

func month(s string) time.Month {
	for i, names := range []string{"jan jän", "feb", "mär mae mar", "apr", "mai may", "jun", "jul", "aug", "sep", "okt oct", "nov", "dez dec"} {
		for _, n := range strings.Fields(names) {
			if strings.HasPrefix(s, n) {
				return time.Month(i + 1)
			}
		}
	}
	return 0
}

func count(s string) float64 {
	if n, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64); err == nil {
		return n
	}
	for i, names := range []string{"zwei two", "drei three", "vier four", "fünf five", "sechs six", "sieben seven", "acht eight", "neun nine", "zehn ten", "elf eleven", "zwölf twelve"} {
		for _, n := range strings.Fields(names) {
			if s == n {
				return float64(i + 2)
			}
		}
	}
	return 1
}

// whole is count for days, weeks and months, -1 when it is not a whole number.
func whole(s string) int {
	if n := count(s); n == float64(int(n)) {
		return int(n)
	}
	return -1
}

func partOf(s string) part {
	switch strings.TrimSuffix(s, "s") {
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

// rule understands one way to say something at the start of what is left; do gets the matched
// groups and says whether they make sense here.
type rule struct {
	re *regexp.Regexp
	do func(p *phrase, g []string) bool
}

func on(s string, do func(p *phrase, g []string) bool) rule {
	return rule{regexp.MustCompile(`^(?:` + s + `)`), do}
}

var (
	digitNext = regexp.MustCompile(`^\d`)
	// notAM follows "8 am" when that "am" is the German word: "8 am Freitag".
	notAM     = regexp.MustCompile(`^(?:` + dayDE + `|` + shortDE + `|\d{1,2}\.|morgen|` + partDE + `|wochenende)`)
	timeNext  = regexp.MustCompile(`^(?:(?:` + atWord + `)\s*)?\d`)
	clockNext = regexp.MustCompile(`^(?:uhr|am|pm|a\.m|p\.m|:\d)`)
)

var rules = []rule{
	// --- Repetition ---
	on(`(?:jeden)\s+(`+dayDE+`|`+shortDE+`)\.?`, func(p *phrase, g []string) bool { return p.every(Weekly, g[1]) }),
	on(`(?:every|each)\s+(`+dayEN+`|`+shortEN+`)\.?`, func(p *phrase, g []string) bool { return p.every(Weekly, g[1]) }),
	on(`(`+dayDE+`|sunday|monday|tuesday|wednesday|thursday|friday|saturday)s`, func(p *phrase, g []string) bool { return p.every(Weekly, g[1]) }),
	on(`täglich|jeden\s+tag|daily|every\s+day`, func(p *phrase, _ []string) bool { return p.every(Daily, "") }),
	on(`wöchentlich|jede\s+woche|weekly|every\s+week`, func(p *phrase, _ []string) bool { return p.every(Weekly, "") }),
	on(`monatlich|jeden\s+monat|monthly|every\s+month`, func(p *phrase, _ []string) bool { return p.every(Monthly, "") }),
	on(`jährlich|jedes\s+jahr|yearly|annually|every\s+year`, func(p *phrase, _ []string) bool { return p.every(Yearly, "") }),

	// --- From now ---
	on(`in\s+(?:einer\s+halben\s+stunde|half\s+an\s+hour)`, func(p *phrase, _ []string) bool { return p.fromNow(0.5, time.Hour) }),
	on(`in\s+(`+countWord+`)\s*(?:`+minuteWord+`)`, func(p *phrase, g []string) bool { return p.fromNow(count(g[1]), time.Minute) }),
	on(`in\s+(`+countWord+`)\s*(?:`+hourWord+`)`, func(p *phrase, g []string) bool { return p.fromNow(count(g[1]), time.Hour) }),
	on(`in\s+(`+countWord+`)\s+(?:tagen|tag|days|day)`, func(p *phrase, g []string) bool {
		return whole(g[1]) >= 0 && p.setDay(p.today().AddDate(0, 0, whole(g[1])))
	}),
	on(`in\s+(`+countWord+`)\s+(?:wochen|woche|weeks|week)`, func(p *phrase, g []string) bool {
		return whole(g[1]) >= 0 && p.setDay(p.today().AddDate(0, 0, 7*whole(g[1])))
	}),
	on(`in\s+(`+countWord+`)\s+(?:monaten|monat|months|month)`, func(p *phrase, g []string) bool {
		return whole(g[1]) >= 0 && p.setDay(p.monthsOn(whole(g[1])))
	}),

	// --- Dates ---
	on(`(?:(?:am|on)\s+)?(\d{4})-(\d{2})-(\d{2})`, func(p *phrase, g []string) bool { return p.ymd(g[1], g[2], g[3]) }),
	on(`(?:(?:am|on|den|ab)\s+)?(\d{1,2})\.\s?(\d{1,2})\.(\s?)(\d{4}|\d{2})`, func(p *phrase, g []string) bool {
		if g[3] != "" && !p.alone { // "5.10. 2000 Leute"
			return false
		}
		return !clockNext.MatchString(p.after) && p.ymd(g[4], g[2], g[1])
	}),
	on(`(?:(?:am|on|den|ab)\s+)?(\d{1,2})\.\s?(\d{1,2})\.`, func(p *phrase, g []string) bool { return p.ymd("", g[2], g[1]) }),
	on(`(?:(?:am|on|den|the)\s+){0,2}(\d{1,2})(?:\.|st|nd|rd|th)?\s*(?:of\s+)?(`+monthNames+`)\.?(?:,?\s+(\d{4}))?`, func(p *phrase, g []string) bool {
		return p.ymd(g[3], strconv.Itoa(int(month(g[2]))), g[1])
	}),
	on(`(?:on\s+)?(`+monthNames+`)\.?\s+(?:the\s+)?(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?`, func(p *phrase, g []string) bool {
		// "August 15 Uhr"
		return !clockNext.MatchString(p.after) && p.ymd(g[3], strconv.Itoa(int(month(g[1]))), g[2])
	}),
	on(`(on\s+)?(\d{1,2})/(\d{1,2})(?:/(\d{4}|\d{2}))?`, func(p *phrase, g []string) bool {
		a, _ := strconv.Atoi(g[2])
		b, _ := strconv.Atoi(g[3])
		switch {
		case g[1] == "" && g[4] == "" && !p.alone && !timeNext.MatchString(p.after): // "24/7", "1/2"
		case a > 12 && b <= 12:
			return p.ymd(g[4], g[3], g[2])
		case b > 12 || a == b:
			return p.ymd(g[4], g[2], g[3])
		}
		return false // 10/3 is in March or in October
	}),

	// --- Times ---
	on(`(?:(von|from|`+atWord+`)\s*)?`+clockForm+`(?:\s*(`+suffix+`))?\s*(?:-|–|bis|to|until|till)\s*`+clockForm+`(?:\s*(`+suffix+`))?`, (*phrase).span),
	on(`(?:(?:um|gegen|ab)\s+)?halb\s+(\d{1,2})(?:\s+uhr)?`, func(p *phrase, g []string) bool { return p.quarter(g[1], -30) }),
	on(`(?:(?:um|gegen|ab|at)\s+)?(?:viertel\s+vor|(?:a\s+)?quarter\s+to)\s+(\d{1,2})(?:\s+uhr)?`, func(p *phrase, g []string) bool { return p.quarter(g[1], -15) }),
	on(`(?:(?:um|gegen|ab|at)\s+)?(?:viertel\s+nach|(?:a\s+)?quarter\s+past)\s+(\d{1,2})(?:\s+uhr)?`, func(p *phrase, g []string) bool { return p.quarter(g[1], 15) }),
	on(`(?:at\s+)?half\s+past\s+(\d{1,2})`, func(p *phrase, g []string) bool { return p.quarter(g[1], 30) }),
	on(`(?:(`+atWord+`)\s*)?(\d{1,2})\s+uhr\s+(\d{2})`, func(p *phrase, g []string) bool { return p.setClock(g[1], g[2], g[3], "uhr") }),
	on(`(?:(`+atWord+`)\s*)?`+clockForm+`(\s*)(`+suffix+`)`, func(p *phrase, g []string) bool {
		if g[5] == "am" && g[4] != "" && (g[1] == "um" || g[1] == "gegen" || g[1] == "ab") {
			p.after, p.weak = "am "+p.after, true // "um 5 am Bahnhof"
			return p.setClock("um", g[2], g[3], "")
		}
		if g[5] == "am" && g[4] != "" {
			// "8 am Freitag" and "Gleis 5 am Bahnhof" are German.
			if notAM.MatchString(p.after) {
				p.after = "am " + p.after
				return (p.alone || g[1] != "") && p.setClock("um", g[2], g[3], "")
			}
			if g[1] == "" && !p.last {
				return false
			}
		}
		return p.setClock(g[1], g[2], g[3], g[5])
	}),
	on(`(?:(`+atWord+`)\s*)?(\d{1,2}):(\d{2})`, func(p *phrase, g []string) bool { return p.setClock(g[1], g[2], g[3], "") }),
	on(`(`+atWord+`)\s*`+clockForm, func(p *phrase, g []string) bool {
		p.weak = g[3] == ""
		return p.setClock(g[1], g[2], g[3], "")
	}),
	// "24.12 18 Uhr" is a date, "morgen 8.30" a time, "3.5" neither.
	on(`(?:(am|den)\s+)?(\d{1,2})\.(\d{2})`, func(p *phrase, g []string) bool {
		if g[1] != "" || p.clock == nil && timeNext.MatchString(p.after) {
			return p.ymd("", g[3], g[2])
		}
		return p.hasDay() && p.setClock("", g[2], g[3], "")
	}),
	on(`(?:(?:um|at)\s+)?(?:mitternacht|midnight)`, func(p *phrase, _ []string) bool { return p.setClockTo(clock{h: 24}) }),

	// --- Days by name ---
	on(`(?:am\s+)?(`+dayDE+`)(morgen|`+partDE+`)`, func(p *phrase, g []string) bool { return p.setPart(g[2]) && p.named(g[1]) }),
	on(`tonight`, func(p *phrase, _ []string) bool { return p.setPart("abend") && p.setToday() }),
	on(`this\s+(`+partEN+`)`, func(p *phrase, g []string) bool { return p.setPart(g[1]) && p.setToday() }),
	on(`übermorgen|uebermorgen|(?:the\s+)?day\s+after\s+tomorrow`, func(p *phrase, _ []string) bool { return p.setDay(p.today().AddDate(0, 0, 2)) }),
	on(`heute|today`, func(p *phrase, _ []string) bool { return p.setToday() }),
	on(`morgen`, func(p *phrase, _ []string) bool {
		if p.hasDay() { // "Freitag Morgen"
			return p.setPart("morgen")
		}
		return p.setDay(p.today().AddDate(0, 0, 1))
	}),
	on(`tomorrow|tmrw`, func(p *phrase, _ []string) bool { return p.setDay(p.today().AddDate(0, 0, 1)) }),
	on(`(?:in\s+der\s+|in\s+)?(über)?(?:`+next+`)\s+(?:woche|week)`, func(p *phrase, g []string) bool {
		if !p.day.IsZero() || p.weeks > 0 || !p.exact.IsZero() {
			return false
		}
		p.weeks = 1
		if g[1] != "" {
			p.weeks = 2
		}
		return true
	}),
	on(`(?:im\s+)?(?:`+next+`)\s+(?:monat|month)`, func(p *phrase, _ []string) bool {
		return p.setDay(p.date(p.now.Year(), p.now.Month()+1, 1))
	}),
	on(`(?:am\s+|dieses\s+|this\s+|on\s+the\s+|at\s+the\s+)?(?:wochenende|weekend)`, func(p *phrase, _ []string) bool {
		return p.alone && p.named("samstag") // in a title: which day?
	}),
	on(`(?:(?:am|on|this|diesen|`+next+`)\s+){0,2}(`+dayDE+`|`+dayEN+`)\.?`, func(p *phrase, g []string) bool { return p.named(g[1]) }),
	on(`(?:am|on|this|diesen|`+next+`)\s+(`+shortDE+`|`+shortEN+`)\.?`, func(p *phrase, g []string) bool { return p.named(g[1]) }),
	on(`(`+shortDE+`|`+shortEN+`)(\.?)`, func(p *phrase, g []string) bool {
		// "So 15 Uhr", but not "so gegen 15 Uhr" or "things to do at 3".
		if g[2] == "" && !digitNext.MatchString(p.after) && !(p.alone && (g[1] != "so" || p.after == "")) {
			return false
		}
		return p.named(g[1])
	}),
	on(`(?:am|den)\s+(\d{1,2})\.`, func(p *phrase, g []string) bool { return p.dayOfMonth(g[1]) }),
	on(`(?:on\s+)?(?:the\s+)?(\d{1,2})(?:st|nd|rd|th)`, func(p *phrase, g []string) bool { return p.dayOfMonth(g[1]) }),

	// --- Parts of the day ---
	on(`(?:am\s+|in\s+the\s+|at\s+)(morgen|`+partDE+`|`+partEN+`)`, func(p *phrase, g []string) bool { return p.setPart(g[1]) }),
	on(`morgens|vormittags|mittags|nachmittags|abends|nachts`, func(p *phrase, g []string) bool {
		p.adverb = true
		return p.setPart(g[0])
	}),
	on(partDE+`|`+partEN, func(p *phrase, g []string) bool { return (p.alone || p.hasDay()) && p.setPart(g[0]) }),

	// --- A bare hour with a day: "fri 3", "morgen 8" ---
	on(`\d{1,2}`, func(p *phrase, g []string) bool {
		if p.after == "" && p.last && p.hasDay() || p.alone && p.after != "" && !p.hasDay() {
			p.weak = true
			return p.setClock("um", g[0], "", "")
		}
		return false
	}),

	// --- Length ---
	on(`(?:für|for)\s+(?:eine\s+halbe\s+stunde|half\s+an\s+hour)`, func(p *phrase, _ []string) bool { return p.setLength(0.5, time.Hour) }),
	on(`(?:(?:für|for)\s+)?(`+countWord+`)\s*(?:(`+minuteWord+`)|`+hourWord+`)`, func(p *phrase, g []string) bool {
		if g[2] != "" {
			return p.setLength(count(g[1]), time.Minute)
		}
		return p.setLength(count(g[1]), time.Hour)
	}),
}

func (p *phrase) setDay(d time.Time) bool {
	if p.hasDay() {
		return false
	}
	p.day = d
	return true
}

func (p *phrase) setToday() bool {
	p.here = true
	return p.setDay(p.today())
}

func (p *phrase) every(r Repeat, weekday string) bool {
	if p.repeat != Once || !p.exact.IsZero() || weekday != "" && !p.named(weekday) {
		return false
	}
	p.repeat = r
	return true
}

func (p *phrase) named(s string) bool {
	d, ok := weekdays[s]
	if !ok || p.week >= 0 || !p.exact.IsZero() {
		return false
	}
	// "24.12. Donnerstag": the date counts, the weekday only goes with it.
	if !p.day.IsZero() {
		return int(p.day.Weekday()) == d
	}
	p.week = d
	return true
}

func (p *phrase) fromNow(n float64, unit time.Duration) bool {
	d := time.Duration(n * float64(unit))
	if d <= 0 || p.repeat != Once || p.hasDay() || p.clock != nil || p.part != noPart {
		return false
	}
	p.exact = p.now.Add(d).Truncate(time.Minute)
	if d < 5*time.Minute { // the minute that is running does not count
		p.exact = p.exact.Add(time.Minute)
	}
	return true
}

func (p *phrase) monthsOn(n int) time.Time {
	first := p.date(p.now.Year(), p.now.Month()+time.Month(n), 1)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(p.now.Day(), last)-1)
}

// dayOfMonth is the next such day: "am 5.", "on the 5th".
func (p *phrase) dayOfMonth(s string) bool {
	d, _ := strconv.Atoi(s)
	for i := range 3 {
		if t := p.date(p.now.Year(), p.now.Month()+time.Month(i), d); d > 0 && t.Day() == d && !t.Before(p.today()) {
			return p.setDay(t)
		}
	}
	return false
}

func (p *phrase) ymd(year, mon, day string) bool {
	m, _ := strconv.Atoi(mon)
	d, _ := strconv.Atoi(day)
	valid := func(t time.Time) bool { return m >= 1 && m <= 12 && t.Month() == time.Month(m) && t.Day() == d }
	y, err := strconv.Atoi(year)
	if err == nil {
		if y < 100 {
			y += 2000
		}
		t := p.date(y, time.Month(m), d)
		if !valid(t) || !p.alone && t.Before(p.today()) { // "Release 2.10.24"
			return false
		}
		return p.onDate(t)
	}
	// Without a year: the next one, also for the 29th of February.
	for y = p.now.Year(); y < p.now.Year()+9; y++ {
		if t := p.date(y, time.Month(m), d); valid(t) && !t.Before(p.today()) {
			return p.onDate(t)
		}
	}
	return false
}

// onDate sets a date that a weekday before it ("Freitag, 18.9.") must agree with.
func (p *phrase) onDate(t time.Time) bool {
	if p.week >= 0 && p.weeks == 0 && p.day.IsZero() && p.repeat == Once && int(t.Weekday()) == p.week {
		p.week = -1
	}
	return p.setDay(t)
}

func newClock(at, hour, minute, suf string) (clock, bool) {
	h, err := strconv.Atoi(hour)
	m, _ := strconv.Atoi(minute)
	if err != nil || h > 24 || m > 59 || h == 24 && m > 0 {
		return clock{}, false
	}
	c := clock{h: h, m: m, exact: h > 12 || strings.HasPrefix(hour, "0")}
	switch suf = strings.ReplaceAll(suf, ".", ""); suf {
	case "am", "pm":
		if h < 1 || h > 12 {
			return clock{}, false
		}
		c.h, c.exact = h%12, true
		if suf == "pm" {
			c.h += 12
		}
	case "uhr": // the 24-hour form
	default:
		c.guess, c.colon = minute == "" || at == "at", minute != "" && !c.exact && c.h < 6 // 6:30 is as often the morning
	}
	return c, true
}

func (p *phrase) setClock(at, hour, minute, suf string) bool {
	c, ok := newClock(at, hour, minute, suf)
	return ok && p.setClockTo(c)
}

func (p *phrase) setClockTo(c clock) bool {
	if p.clock != nil || !p.exact.IsZero() {
		return false
	}
	p.clock = &c
	return true
}

func (p *phrase) quarter(hour string, minutes int) bool {
	c, ok := newClock("at", hour, "", "")
	if !ok || c.h == 0 || c.h > 12 {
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
func (p *phrase) span(g []string) bool {
	at, suf1, suf2 := g[1], g[4], g[7]
	if at == "" && suf1 == "" && suf2 == "" && (g[3] == "" || g[6] == "") && !p.alone && !(p.last && p.after == "" && p.hasDay()) && !partNext.MatchString(p.after) {
		return false // "2-3 people"
	}
	if (suf1 == "am" || suf2 == "am") && notAM.MatchString(p.after) {
		return false
	}
	if suf1 == "" && suf2 == "uhr" {
		suf1 = suf2
	}
	from, ok1 := newClock(at, g[2], g[3], suf1)
	to, ok2 := newClock(at, g[5], g[6], suf2)
	if !ok1 || !ok2 {
		return false
	}
	if suf1 == "" && suf2 == "" && to.h >= 12 {
		from.guess, from.colon = false, false // "von 6 bis 14" is the 24-hour clock, "abends 8-12" is not
	}
	if suf1 == "" && strings.HasPrefix(suf2, "p") && !from.exact {
		// "3-4pm" is the afternoon, "11-1pm" starts before noon.
		from.exact = true
		if from.h < 12 && from.h+12 < to.h {
			from.h += 12
		}
	} else if suf1 == "" && strings.HasPrefix(suf2, "a") {
		from.exact = true
	}
	if !p.setClockTo(from) {
		return false
	}
	p.until = &to
	return true
}

func (p *phrase) setPart(s string) bool {
	if p.part != noPart || !p.exact.IsZero() {
		return false
	}
	p.part = partOf(s)
	return true
}

func (p *phrase) setLength(n float64, unit time.Duration) bool {
	d := time.Duration(n * float64(unit))
	if p.length > 0 || p.until != nil || d <= 0 || p.clock == nil && p.part == noPart && p.exact.IsZero() {
		return false
	}
	p.length = d
	return true
}
