package mailengine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Series rules: RFC 5545 RRULE to and from Graph's patternedRecurrence.

type graphRecurrence struct {
	Pattern graphPattern `json:"pattern"`
	Range   graphRange   `json:"range"`
}

type graphPattern struct {
	Type           string   `json:"type"`
	Interval       int      `json:"interval"`
	Month          int      `json:"month,omitempty"`
	DayOfMonth     int      `json:"dayOfMonth,omitempty"`
	DaysOfWeek     []string `json:"daysOfWeek,omitempty"`
	FirstDayOfWeek string   `json:"firstDayOfWeek,omitempty"`
	Index          string   `json:"index,omitempty"`
}

type graphRange struct {
	Type                string `json:"type"`
	StartDate           string `json:"startDate"`
	EndDate             string `json:"endDate,omitempty"`
	RecurrenceTimeZone  string `json:"recurrenceTimeZone,omitempty"`
	NumberOfOccurrences int    `json:"numberOfOccurrences,omitempty"`
}

var (
	icalDays     = []string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}
	graphDays    = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}
	graphIndexes = []string{"first", "second", "third", "fourth", "last"}
	graphIndexNo = []int{1, 2, 3, 4, -1}
)

// graphToRRule is the rule of rec, "" when it cannot be said as an RRULE. loc is the zone of the
// series.
func graphToRRule(rec graphRecurrence, allDay bool, loc *time.Location) string {
	p := rec.Pattern
	var days []string
	for _, d := range p.DaysOfWeek {
		i := slices.Index(graphDays, strings.ToLower(d))
		if i < 0 {
			return ""
		}
		days = append(days, icalDays[i])
	}
	var parts []string
	add := func(k, v string) { parts = append(parts, k+"="+v) }
	kind := strings.ToLower(p.Type)
	switch kind {
	case "daily":
		add("FREQ", "DAILY")
	case "weekly":
		add("FREQ", "WEEKLY")
	case "absolutemonthly", "relativemonthly":
		add("FREQ", "MONTHLY")
	case "absoluteyearly", "relativeyearly":
		add("FREQ", "YEARLY")
	default:
		return ""
	}
	if p.Interval > 1 {
		add("INTERVAL", strconv.Itoa(p.Interval))
	}
	if strings.HasSuffix(kind, "yearly") {
		if p.Month < 1 || p.Month > 12 {
			return ""
		}
		add("BYMONTH", strconv.Itoa(p.Month))
	}
	switch {
	case kind == "weekly":
		if len(days) == 0 {
			return ""
		}
		add("BYDAY", strings.Join(days, ","))
		if i := slices.Index(graphDays, strings.ToLower(p.FirstDayOfWeek)); i >= 0 && i != 1 {
			add("WKST", icalDays[i])
		}
	case strings.HasPrefix(kind, "absolute"):
		if p.DayOfMonth < 1 || p.DayOfMonth > 31 {
			return ""
		}
		if p.DayOfMonth <= 28 {
			add("BYMONTHDAY", strconv.Itoa(p.DayOfMonth))
			break
		}
		// Outlook takes the last day of a shorter month, where an RRULE would skip it.
		var list []string
		for d := 28; d <= p.DayOfMonth; d++ {
			list = append(list, strconv.Itoa(d))
		}
		add("BYMONTHDAY", strings.Join(list, ","))
		add("BYSETPOS", "-1")
	case strings.HasPrefix(kind, "relative"):
		i := 0
		if p.Index != "" {
			i = slices.Index(graphIndexes, strings.ToLower(p.Index))
		}
		if i < 0 || len(days) == 0 {
			return ""
		}
		if len(days) == 1 {
			add("BYDAY", strconv.Itoa(graphIndexNo[i])+days[0])
		} else {
			add("BYDAY", strings.Join(days, ","))
			add("BYSETPOS", strconv.Itoa(graphIndexNo[i]))
		}
	}
	switch strings.ToLower(rec.Range.Type) {
	case "noend":
	case "numbered":
		if rec.Range.NumberOfOccurrences < 1 {
			return ""
		}
		add("COUNT", strconv.Itoa(rec.Range.NumberOfOccurrences))
	case "enddate":
		end, err := time.ParseInLocation("2006-01-02", rec.Range.EndDate, loc)
		if err != nil {
			return ""
		}
		if allDay {
			add("UNTIL", end.Format("20060102"))
		} else {
			add("UNTIL", end.AddDate(0, 0, 1).Add(-time.Second).UTC().Format("20060102T150405Z"))
		}
	default:
		return ""
	}
	return strings.Join(parts, ";")
}

// rruleToGraph is rule for a series that starts at start (in its own zone, named tz).
func rruleToGraph(rule string, start time.Time, tz string) (*graphRecurrence, error) {
	unsupported := fmt.Errorf("Microsoft 365 kennt diese Wiederholung nicht (%s)", rule)
	kv := map[string]string{}
	for _, part := range strings.Split(strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(rule)), "RRULE:"), ";") {
		if k, v, ok := strings.Cut(strings.TrimSpace(part), "="); ok {
			kv[k] = v
		}
	}
	for k := range kv {
		if !slices.Contains([]string{"FREQ", "INTERVAL", "COUNT", "UNTIL", "BYDAY", "BYMONTHDAY", "BYMONTH", "BYSETPOS", "WKST"}, k) {
			return nil, unsupported
		}
	}
	rec := &graphRecurrence{Pattern: graphPattern{Interval: 1}, Range: graphRange{Type: "noEnd", StartDate: start.Format("2006-01-02"), RecurrenceTimeZone: tz}}
	p := &rec.Pattern
	if v := kv["INTERVAL"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, unsupported
		}
		p.Interval = n
	}
	// The weekdays, with the ordinal they share ("2TU"), if any.
	ordinal := 0
	if v := kv["BYDAY"]; v != "" {
		for i, d := range strings.Split(v, ",") {
			if len(d) < 2 {
				return nil, unsupported
			}
			n, wd := 0, slices.Index(icalDays, d[len(d)-2:])
			if num := d[:len(d)-2]; num != "" {
				var err error
				if n, err = strconv.Atoi(num); err != nil {
					return nil, unsupported
				}
			}
			if wd < 0 || (i > 0 && n != ordinal) || (i > 0 && n != 0) {
				return nil, unsupported
			}
			ordinal = n
			p.DaysOfWeek = append(p.DaysOfWeek, graphDays[wd])
		}
	}
	setpos := 0
	if v := kv["BYSETPOS"]; v != "" {
		var err error
		if setpos, err = strconv.Atoi(v); err != nil || (ordinal != 0 && setpos != 0) {
			return nil, unsupported
		}
	}
	// monthDay fills in the day of a month: a number, or the nth weekday.
	monthDay := func(period string) error {
		if len(p.DaysOfWeek) > 0 {
			if kv["BYMONTHDAY"] != "" {
				return unsupported
			}
			i := slices.Index(graphIndexNo, ordinal+setpos)
			if i < 0 {
				return unsupported
			}
			p.Type, p.Index = "relative"+period, graphIndexes[i]
			return nil
		}
		p.Type, p.DayOfMonth = "absolute"+period, start.Day()
		if v := kv["BYMONTHDAY"]; v != "" {
			list := strings.Split(v, ",")
			last := 0
			for i, s := range list {
				n, err := strconv.Atoi(s)
				if err != nil || (len(list) > 1 && n != 28+i) {
					return unsupported
				}
				last = n
			}
			if last == -1 && setpos == 0 {
				last = 31 // Outlook takes the last day of a shorter month
			}
			if last < 1 || last > 31 || (len(list) > 1) != (setpos == -1) {
				return unsupported
			}
			p.DayOfMonth = last
		} else if setpos != 0 {
			return unsupported
		}
		return nil
	}
	switch kv["FREQ"] {
	case "DAILY", "WEEKLY":
		if kv["BYMONTHDAY"] != "" || kv["BYMONTH"] != "" || setpos != 0 || ordinal != 0 {
			return nil, unsupported
		}
		if kv["FREQ"] == "DAILY" && len(p.DaysOfWeek) == 0 {
			p.Type = "daily"
			break
		}
		if kv["FREQ"] == "DAILY" && p.Interval != 1 {
			return nil, unsupported
		}
		p.Type = "weekly"
		if len(p.DaysOfWeek) == 0 {
			p.DaysOfWeek = []string{graphDays[start.Weekday()]}
		}
		p.FirstDayOfWeek = "monday"
		if i := slices.Index(icalDays, kv["WKST"]); i >= 0 {
			p.FirstDayOfWeek = graphDays[i]
		}
	case "MONTHLY":
		if kv["BYMONTH"] != "" {
			return nil, unsupported
		}
		if err := monthDay("Monthly"); err != nil {
			return nil, err
		}
	case "YEARLY":
		p.Month = int(start.Month())
		if v := kv["BYMONTH"]; v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 12 {
				return nil, unsupported
			}
			p.Month = n
		}
		if err := monthDay("Yearly"); err != nil {
			return nil, err
		}
	default:
		return nil, unsupported
	}
	if v := kv["COUNT"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, unsupported
		}
		rec.Range.Type, rec.Range.NumberOfOccurrences = "numbered", n
	} else if v := kv["UNTIL"]; v != "" {
		until, err := time.Parse("20060102T150405Z", v)
		if err != nil {
			if len(v) < 8 {
				return nil, unsupported
			}
			if until, err = time.Parse("20060102", v[:8]); err != nil {
				return nil, unsupported
			}
		} else {
			until = until.In(start.Location())
			if until.Format("150405") < start.Format("150405") {
				until = until.AddDate(0, 0, -1) // too early for one on that day
			}
		}
		rec.Range.Type, rec.Range.EndDate = "endDate", until.Format("2006-01-02")
	}
	return rec, nil
}
