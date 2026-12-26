// Package whenparse reads dates and times as people type them, in German and English at once:
// "Coffee with Ali tomorrow at 3", "Standup jeden Montag 9:30", "fri 3pm", "morgen 8:30". It works
// on this device alone, from fixed rules: the same text always gives the same time.
//
// It rather understands nothing than half of something: a phrase counts only when every word of it
// is understood, and an event only when nothing left in its title looks like a time as well.
package whenparse

import (
	"regexp"
	"slices"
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
	HasDay     bool // a day was given; otherwise it is the one passed in
	HasTime    bool // a time was given; otherwise Start and End are noon of the (last) day
	Repeat     Repeat
}

// MorningHour is the hour meant when only a day is given to be reminded or to send.
const MorningHour = 8

const (
	maxText  = 300 // longer text is no title and no time; it is read on every key press
	maxWords = 12  // of one phrase
)

// ParseEvent reads the date, time, length and repetition out of text; ok is false when it holds
// none, or something that is only partly understood. day is the day meant when text names none
// (zero: today, or tomorrow when the time has passed). A date without a year is the next one.
func ParseEvent(text string, now, day time.Time) (Event, bool) {
	if len(text) > maxText {
		return Event{}, false
	}
	words := wordsOf(text)
	var phrases []string
	var spans [][2]int // of words
	tries := 0
	for i := 0; i < len(words); {
		n := 0
		for n < maxWords && i+n < len(words) && isTimeWord(words[i+n].s) {
			n++
		}
		for ; n > 0; n-- {
			if tries++; tries > 60 {
				return Event{}, false // a heap of time words is no title
			}
			phrase := text[words[i].a:words[i+n-1].b]
			if end := phrase[len(phrase)-1]; i+n < len(words) && end >= '0' && end <= '9' && slices.Contains(clockAfter, words[i+n].s) {
				continue // "Jan 3 Uhr"
			}
			p, ok := parse(phrase, now, i+n == len(words), false)
			if ok && p.repeat != Once && n == 1 && i > 0 && i+1 < len(words) {
				ok = false // "The Daily Show"
			}
			if ok && p.hasDay() || ok && (p.clock != nil && (!p.weak || i+n == len(words)) || !p.exact.IsZero() || p.repeat != Once) {
				phrases, spans = append(phrases, phrase), append(spans, [2]int{i, i + n})
				break
			}
		}
		i += max(n, 1)
	}
	if len(phrases) == 0 {
		return Event{}, false
	}
	p, ok := parse(strings.Join(phrases, " "), now, true, false)
	if !ok {
		return Event{}, false // "Monday … Friday"
	}
	title, at := "", 0
	for _, s := range spans {
		if s[0] > 0 && slices.Contains(partBefore, words[s[0]-1].s) || s[1] < len(words) && slices.Contains(partAfter, words[s[1]].s) {
			return Event{}, false // "vom 3. bis 10. August"
		}
		if s[0] > 0 && slices.Contains(numbered, words[s[0]-1].s) && isDigit(words[s[0]].s[0]) {
			return Event{}, false // "Raum 2.10 um 10 Uhr"
		}
		if s[1] < len(words) && yearLike.MatchString(words[s[1]].s) {
			return Event{}, false // "5.10. 2000 Leute"
		}
		if p.week >= 0 && (s[0] > 0 && otherDay(words[s[0]-1].s, words[s[0]].s) || s[1] < len(words) && otherDay(words[s[1]].s, words[s[0]].s)) {
			return Event{}, false // "Mo, Mi, Fr 18 Uhr"
		}
		title += text[at:words[s[0]].a] + " "
		at = words[s[1]-1].b
		for at < len(text) && strings.ContainsRune(",;.", rune(text[at])) {
			at++
		}
	}
	title = strings.Trim(spaces.ReplaceAllString(emptyBrackets.ReplaceAllString(title+text[at:], " "), " "), " ,;:–-")
	if looksLikeTime.MatchString(" " + strings.ToLower(title) + " ") {
		return Event{}, false
	}
	if !p.hasDay() && slashDate.MatchString(title) {
		return Event{}, false // "Dentist 10/3 at 2pm"
	}
	if !day.IsZero() {
		p.base = noonOf(day.In(now.Location()))
	}
	start, timed := p.start()
	ev := Event{Title: title, Start: start, End: start, HasDay: p.hasDay(), HasTime: timed, Repeat: p.repeat}
	if timed {
		ev.End = p.end(start)
	}
	return ev, true
}

// ParseWhen reads text that is nothing but a point in time, "fri 3pm" or "morgen": a day alone
// means its morning. ok is false when anything else is in it. The time can lie in the past
// ("today 8:00" in the evening).
func ParseWhen(text string, now time.Time) (time.Time, bool) {
	if len(text) > maxText || len(strings.Fields(text)) > maxWords {
		return time.Time{}, false
	}
	p, ok := parse(text, now, true, true)
	if !ok || p.until != nil || p.length > 0 || p.repeat != Once {
		return time.Time{}, false
	}
	start, timed := p.start()
	if !timed {
		start = time.Date(start.Year(), start.Month(), start.Day(), MorningHour, 0, 0, 0, start.Location())
	}
	return start, true
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// otherDay reports whether w, next to a phrase that starts with first, is a short weekday. "do"
// and "so" are only next to another one ("Do, Fr"), not in "things to do friday".
func otherDay(w, first string) bool {
	if _, ok := weekdays[w]; !ok {
		return false
	}
	_, day := weekdays[first]
	return w != "do" && w != "so" || day && len(first) <= len("thurs")
}

type word struct {
	s    string // lower case, without punctuation around it
	a, b int
}

func wordsOf(text string) []word {
	var out []word
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		if unicode.IsSpace(r) {
			i += n
			continue
		}
		a := i
		for i < len(text) {
			if r, n = utf8.DecodeRuneInString(text[i:]); unicode.IsSpace(r) {
				break
			}
			i += n
		}
		b := i
		for a < b && strings.IndexByte(`([{"`, text[a]) >= 0 {
			a++
		}
		for a < b && strings.IndexByte(`)]}",;!?`, text[b-1]) >= 0 {
			b--
		}
		out = append(out, word{strings.ToLower(strings.TrimRight(text[a:b], ".")), a, b})
	}
	return out
}

func isTimeWord(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsDigit(r) || timeWords[s] || strings.HasPrefix(s, "@") && len(s) > 1 && unicode.IsDigit(rune(s[1]))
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
	exact bool // 24-hour, am or pm: a part of the day changes nothing
	guess bool // "at 3": the afternoon, unless a part of the day says otherwise
	colon bool // "3:30", which is a guess in English and the small hours in German
}

// at is the time of day meant in part p, and 1 when it falls on the day after ("Saturday night
// at 1", "Freitag 24 Uhr").
func (c clock) at(p part) (h, m, days int) {
	h, m = c.h, c.m
	late := p == evening || p == night
	switch {
	case h == 24:
		return 0, 0, 1
	case c.exact || h == 0 || h > 12:
		if late && h < 6 {
			days = 1
		}
	case late && h == 12:
		h, days = 0, 1
	case p == night && h < 6, p == evening && h < 4:
		days = 1
	case late, p == afternoon && h < 12, p == noon && h < 6, p == noPart && c.guess && h < 7:
		h += 12
	}
	return h % 24, m, days
}

type phrase struct {
	now    time.Time
	alone  bool   // the text is a time and nothing else: short forms count
	last   bool   // nothing follows the phrase
	after  string // what follows the rule being tried
	base   time.Time
	day    time.Time // noon of the day given
	exact  time.Time // "in 2 hours"
	clock  *clock
	until  *clock
	weak   bool // the clock may be just a number: "at 3", "um 20"
	part   part
	length time.Duration
	repeat Repeat
	weeks  int  // 1: next week
	week   int  // the weekday, -1: none
	here   bool // "today", "tonight"
	adverb bool // "nachts": which 3 o'clock is meant, not another night
	en     bool // the phrase is English
}

func (p *phrase) hasDay() bool {
	return !p.day.IsZero() || p.week >= 0 || p.weeks > 0 || !p.exact.IsZero()
}

// Days are kept as their noon: midnight does not exist everywhere on every day.
func noonOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, t.Location())
}
func (p *phrase) today() time.Time { return noonOf(p.now) }
func (p *phrase) date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 12, 0, 0, 0, p.now.Location())
}

func (p *phrase) start() (t time.Time, timed bool) {
	if !p.exact.IsZero() {
		return p.exact, true
	}
	timed = p.clock != nil || p.part != noPart
	h, m, days := p.part.hour(), 0, 0
	if p.clock != nil {
		c := *p.clock
		c.guess = c.guess || c.colon && p.en
		h, m, days = c.at(p.part)
		if p.adverb && c.h != 24 && (c.h != 12 || c.m > 0) {
			days = 0
		}
	}
	monday := p.today().AddDate(0, 0, 7*p.weeks-(int(p.now.Weekday())+6)%7)
	day, step := p.day, 0
	switch {
	case !p.day.IsZero():
		if p.here && p.adverb && days == 0 && h < 6 && h*60+m <= p.now.Hour()*60+p.now.Minute() {
			days = 1 // "heute 2 Uhr nachts" in the evening
		}
		// Between midnight and dawn "tonight" is still going on.
		if p.here && days == 1 && p.now.Hour() < 5 && h*60+m > p.now.Hour()*60+p.now.Minute() {
			days = 0
		}
	case p.week >= 0 && p.weeks > 0:
		day = monday.AddDate(0, 0, (p.week+6)%7)
	case p.week >= 0:
		from := p.today()
		if p.repeat != Once && p.base.After(from) {
			from = p.base // the series starts where the form was opened
		}
		day, step = from.AddDate(0, 0, (p.week-int(from.Weekday())+7)%7), 7
		if !timed && day.Equal(p.today()) && p.repeat == Once {
			day = day.AddDate(0, 0, 7)
		}
	case p.weeks > 0:
		day = monday
	case !p.base.IsZero() && !p.base.Equal(p.today()):
		day = p.base
	default:
		day, step = p.today(), 1
	}
	if !timed {
		return day, false
	}
	t = time.Date(day.Year(), day.Month(), day.Day()+days, h, m, 0, 0, day.Location())
	if step > 0 && !t.After(p.now) {
		t = time.Date(day.Year(), day.Month(), day.Day()+days+step, h, m, 0, 0, day.Location())
	}
	return t, true
}

func (p *phrase) end(start time.Time) time.Time {
	switch {
	case p.until != nil:
		at := func(day, hour int) time.Time {
			return time.Date(start.Year(), start.Month(), start.Day()+day, hour, p.until.m, 0, 0, start.Location())
		}
		// "9 to 5" ends in the afternoon, "22 bis 2" the next day.
		h := p.until.h % 24
		if h == 12 && !p.until.exact && start.Hour() > 12 {
			h = 0 // "tonight 8-12"
		}
		end := at(0, h)
		if !end.After(start) && !p.until.exact && h < 12 {
			end = at(0, h+12)
		}
		if !end.After(start) {
			end = at(1, h)
		}
		return end
	case p.length > 0:
		return start.Add(p.length)
	}
	return start.Add(time.Hour)
}

var (
	spaces        = regexp.MustCompile(`\s+`)
	emptyBrackets = regexp.MustCompile(`\(\s*\)|\[\s*\]|\{\s*\}|"\s*"`)
)

// parse reads text, every word of it. last: nothing follows it; alone: nothing comes before either.
func parse(text string, now time.Time, last, alone bool) (*phrase, bool) {
	p := &phrase{now: now, last: last, alone: alone, week: -1}
	rest := strings.TrimSpace(strings.ToLower(text))
	p.en = english.MatchString(rest)
	n := 0
next:
	for ; rest != ""; n++ {
		if n > maxWords {
			return nil, false
		}
		for _, r := range rules {
			g := r.re.FindStringSubmatch(rest)
			if g == nil || g[0] == "" || !endsWord(g[0], rest[len(g[0]):]) {
				continue
			}
			p.after = strings.TrimLeft(rest[len(g[0]):], " \t\u00a0,;")
			if r.do(p, g) {
				rest = p.after
				if strings.Trim(rest, ".") == "" {
					rest = ""
				}
				continue next
			}
		}
		return nil, false
	}
	return p, n > 0 && (p.hasDay() || p.clock != nil || p.part != noPart || p.repeat != Once)
}

// endsWord reports whether got is not cut out of a longer word or number by what follows.
func endsWord(got, rest string) bool {
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	after, n := utf8.DecodeRuneInString(rest)
	last, _ := utf8.DecodeLastRuneInString(got)
	if rest == "" || !word(last) && last != '.' {
		return true
	}
	if word(after) || strings.ContainsRune("/_%€$@+", after) {
		return false
	}
	next, _ := utf8.DecodeRuneInString(rest[n:])
	return !(strings.ContainsRune(".:-–,'’", after) && word(next))
}
