package mailengine

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
)

// vtzObservance is one STANDARD or DAYLIGHT rule inside an RFC 5545 VTIMEZONE.
type vtzObservance struct {
	name       string // "STANDARD" or "DAYLIGHT"
	dtstart    time.Time
	offsetFrom int // seconds east of UTC
	offsetTo   int // seconds east of UTC
	rrule      string
	rdates     []time.Time
}

// vtzDef holds the parsed STANDARD/DAYLIGHT observances of a single VTIMEZONE component.
type vtzDef struct {
	tzid        string
	observances []vtzObservance
}

// vtimezoneMap indexes VTIMEZONE definitions from a VCALENDAR by normalized TZID.
type vtimezoneMap map[string]*vtzDef

func extractVTimezones(cal *ical.Calendar) vtimezoneMap {
	if cal == nil || cal.Component == nil {
		return nil
	}
	var out vtimezoneMap
	for _, child := range cal.Children {
		if child.Name != ical.CompTimezone {
			continue
		}
		tzid, _ := child.Props.Text(ical.PropTimezoneID)
		tzid = normalizeTZID(tzid)
		if tzid == "" {
			continue
		}
		def := &vtzDef{tzid: tzid}
		for _, sub := range child.Children {
			if sub.Name != ical.CompTimezoneStandard && sub.Name != ical.CompTimezoneDaylight {
				continue
			}
			obs, ok := parseVTZObservance(sub)
			if ok {
				def.observances = append(def.observances, obs)
			}
		}
		if len(def.observances) > 0 {
			if out == nil {
				out = make(vtimezoneMap)
			}
			out[strings.ToLower(tzid)] = def
		}
	}
	return out
}

func parseVTZObservance(comp *ical.Component) (vtzObservance, bool) {
	toProp := comp.Props.Get(ical.PropTimezoneOffsetTo)
	if toProp == nil {
		return vtzObservance{}, false
	}
	offTo, ok := parseUTCOffsetSeconds(toProp.Value)
	if !ok {
		return vtzObservance{}, false
	}
	offFrom := offTo
	if fromProp := comp.Props.Get(ical.PropTimezoneOffsetFrom); fromProp != nil {
		if v, ok := parseUTCOffsetSeconds(fromProp.Value); ok {
			offFrom = v
		}
	}
	var dtstart time.Time
	if ds := comp.Props.Get(ical.PropDateTimeStart); ds != nil {
		dtstart, _ = parseWallDateTime(ds.Value)
	}
	rruleVal := ""
	if rr := comp.Props.Get(ical.PropRecurrenceRule); rr != nil {
		rruleVal = strings.TrimSpace(rr.Value)
	}
	var rdates []time.Time
	for _, rp := range comp.Props.Values("RDATE") {
		for _, raw := range strings.Split(rp.Value, ",") {
			if t, ok := parseWallDateTime(raw); ok {
				rdates = append(rdates, t)
			}
		}
	}
	return vtzObservance{
		name:       comp.Name,
		dtstart:    dtstart,
		offsetFrom: offFrom,
		offsetTo:   offTo,
		rrule:      rruleVal,
		rdates:     rdates,
	}, true
}

func parseWallDateTime(raw string) (time.Time, bool) {
	v := strings.TrimSpace(raw)
	v = strings.TrimSuffix(v, "Z")
	if t, err := time.ParseInLocation("20060102T150405", v, time.UTC); err == nil {
		return t, true
	}
	if t, err := time.ParseInLocation("20060102", v, time.UTC); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// parseUTCOffsetSeconds parses RFC 5545 TZOFFSET strings like "+0100", "-0530", "+1100", "+01:00".
func parseUTCOffsetSeconds(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	if len(s) < 5 {
		return 0, false
	}
	sign := 1
	switch s[0] {
	case '+':
		s = s[1:]
	case '-':
		sign = -1
		s = s[1:]
	default:
		return 0, false
	}
	s = strings.ReplaceAll(s, ":", "")
	if len(s) != 4 && len(s) != 6 {
		return 0, false
	}
	hh, err1 := strconv.Atoi(s[0:2])
	mm, err2 := strconv.Atoi(s[2:4])
	ss := 0
	var err3 error
	if len(s) == 6 {
		ss, err3 = strconv.Atoi(s[4:6])
	}
	if err1 != nil || err2 != nil || err3 != nil || hh > 23 || mm > 59 || ss > 59 {
		return 0, false
	}
	return sign * (hh*3600 + mm*60 + ss), true
}

// resolveLocation determines the fixed-offset location for wallTime (parsed in UTC as naive wall clock)
// from a VTIMEZONE definition by selecting the most recent STANDARD/DAYLIGHT observance transition <= wallTime.
func (m vtimezoneMap) resolveLocation(tzid string, wallTime time.Time) (*time.Location, bool) {
	if len(m) == 0 {
		return nil, false
	}
	def := m[strings.ToLower(normalizeTZID(tzid))]
	if def == nil || len(def.observances) == 0 {
		return nil, false
	}
	wallUTC := time.Date(wallTime.Year(), wallTime.Month(), wallTime.Day(), wallTime.Hour(), wallTime.Minute(), wallTime.Second(), 0, time.UTC)

	var bestTime time.Time
	bestOffset := 0
	found := false

	for _, obs := range def.observances {
		t, ok := obs.latestOnOrBefore(wallUTC)
		if !ok {
			continue
		}
		if !found || t.After(bestTime) {
			bestTime = t
			bestOffset = obs.offsetTo
			found = true
		}
	}
	if !found {
		// Fall back to the first observance's offsetTo if wallTime precedes all transitions.
		bestOffset = def.observances[0].offsetTo
	}
	return time.FixedZone(def.tzid, bestOffset), true
}

func (obs vtzObservance) latestOnOrBefore(wallUTC time.Time) (time.Time, bool) {
	var best time.Time
	found := false
	consider := func(t time.Time) {
		if !t.After(wallUTC) && (!found || t.After(best)) {
			best = t
			found = true
		}
	}
	if !obs.dtstart.IsZero() {
		consider(obs.dtstart)
	}
	for _, rd := range obs.rdates {
		consider(rd)
	}
	if obs.rrule != "" && !obs.dtstart.IsZero() {
		opt, err := rrule.StrToROptionInLocation(obs.rrule, time.UTC)
		if err == nil {
			dt := obs.dtstart
			// Exchange VTIMEZONEs commonly start in year 1601 with FREQ=YEARLY;INTERVAL=1.
			// Fast-forward to a couple of years before wallUTC so we only generate ~3 transitions.
			if opt.Freq == rrule.YEARLY && (opt.Interval == 0 || opt.Interval == 1) && opt.Count == 0 && dt.Year() < wallUTC.Year()-2 {
				dt = time.Date(wallUTC.Year()-2, dt.Month(), dt.Day(), dt.Hour(), dt.Minute(), dt.Second(), 0, time.UTC)
			}
			opt.Dtstart = dt
			if rule, err := rrule.NewRRule(*opt); err == nil {
				winStart := dt
				if wallUTC.Year()-2 > winStart.Year() && opt.Count == 0 {
					winStart = time.Date(wallUTC.Year()-2, 1, 1, 0, 0, 0, 0, time.UTC)
				}
				for _, occ := range rule.Between(winStart, wallUTC, true) {
					consider(occ)
				}
			}
		}
	}
	return best, found
}

func normalizeTZID(tzid string) string {
	s := strings.TrimSpace(tzid)
	s = strings.Trim(s, `"'`)
	s = strings.TrimSpace(s)
	// Strip Thunderbird/Mozilla/Apple/Exchange TZID prefixes like "/mozilla.org/20070129_1/Europe/Berlin"
	// or "/freeassociation.sourceforge.net/Tzfile/Europe/Berlin".
	if strings.HasPrefix(s, "/") {
		parts := strings.Split(strings.TrimPrefix(s, "/"), "/")
		if len(parts) >= 2 {
			// Try last two segments (Region/City) and last three (Region/Sub/City).
			if len(parts) >= 3 {
				cand3 := strings.Join(parts[len(parts)-3:], "/")
				if _, err := time.LoadLocation(cand3); err == nil {
					return cand3
				}
			}
			cand2 := strings.Join(parts[len(parts)-2:], "/")
			if _, err := time.LoadLocation(cand2); err == nil {
				return cand2
			}
		}
	}
	return s
}

// loadTimezone resolves an RFC 5545 TZID to a *time.Location using IANA names,
// the full CLDR Windows timezone alias table (Outlook/Exchange/Teams), and explicit UTC/GMT offsets.
func loadTimezone(tzid string) (*time.Location, error) {
	norm := normalizeTZID(tzid)
	if norm == "" {
		return time.Local, fmt.Errorf("empty tzid")
	}
	if loc, err := time.LoadLocation(norm); err == nil {
		return loc, nil
	}
	if mapped, ok := windowsTimezoneToIANA[strings.ToLower(norm)]; ok {
		if loc, err := time.LoadLocation(mapped); err == nil {
			return loc, nil
		}
	}
	// Handle explicit UTC±HH:MM / GMT±HH:MM strings (e.g. "(UTC+01:00) ..." or "UTC+10:00").
	upper := strings.ToUpper(norm)
	for _, prefix := range []string{"UTC", "GMT"} {
		if strings.HasPrefix(upper, prefix) {
			rest := strings.TrimSpace(upper[len(prefix):])
			if rest == "" {
				return time.UTC, nil
			}
			if secs, ok := parseUTCOffsetSeconds(rest); ok {
				return time.FixedZone(norm, secs), nil
			}
		}
	}
	return time.Local, fmt.Errorf("unknown tz %q", tzid)
}

// windowsTimezoneToIANA maps Microsoft Windows timezone names (CLDR windowsZones.xml, lowercased)
// used by Outlook, Exchange, and Microsoft Teams .ics invitations to canonical IANA timezones.
var windowsTimezoneToIANA = map[string]string{
	"afghanistan standard time":             "Asia/Kabul",
	"alaskan standard time":                 "America/Anchorage",
	"aleutian standard time":                "America/Adak",
	"altai standard time":                   "Asia/Barnaul",
	"arab standard time":                    "Asia/Riyadh",
	"arabian standard time":                 "Asia/Dubai",
	"arabic standard time":                  "Asia/Baghdad",
	"argentina standard time":               "America/Argentina/Buenos_Aires",
	"astrakhan standard time":               "Europe/Astrakhan",
	"atlantic standard time":                "America/Halifax",
	"aus central standard time":             "Australia/Darwin",
	"aus central w. standard time":          "Australia/Eucla",
	"aus eastern standard time":             "Australia/Sydney",
	"azerbaijan standard time":              "Asia/Baku",
	"azores standard time":                  "Atlantic/Azores",
	"bahia standard time":                   "America/Bahia",
	"bangladesh standard time":              "Asia/Dhaka",
	"belarus standard time":                 "Europe/Minsk",
	"bougainville standard time":            "Pacific/Bougainville",
	"canada central standard time":          "America/Regina",
	"cape verde standard time":              "Atlantic/Cape_Verde",
	"caucasus standard time":                "Asia/Yerevan",
	"cen. australia standard time":          "Australia/Adelaide",
	"central america standard time":         "America/Guatemala",
	"central asia standard time":            "Asia/Almaty",
	"central brazilian standard time":       "America/Cuiaba",
	"central europe standard time":          "Europe/Budapest",
	"central european standard time":        "Europe/Warsaw",
	"central pacific standard time":         "Pacific/Guadalcanal",
	"central standard time":                 "America/Chicago",
	"central standard time (mexico)":        "America/Mexico_City",
	"chatham islands standard time":         "Pacific/Chatham",
	"china standard time":                   "Asia/Shanghai",
	"cuba standard time":                    "America/Havana",
	"dateline standard time":                "Etc/GMT+12",
	"e. africa standard time":               "Africa/Nairobi",
	"e. australia standard time":            "Australia/Brisbane",
	"e. europe standard time":               "Europe/Chisinau",
	"e. south america standard time":        "America/Sao_Paulo",
	"easter island standard time":           "Pacific/Easter",
	"eastern standard time":                 "America/New_York",
	"eastern standard time (mexico)":        "America/Cancun",
	"egypt standard time":                   "Africa/Cairo",
	"ekaterinburg standard time":            "Asia/Yekaterinburg",
	"fiji standard time":                    "Pacific/Fiji",
	"fle standard time":                     "Europe/Kyiv",
	"georgian standard time":                "Asia/Tbilisi",
	"gmt standard time":                     "Europe/London",
	"greenland standard time":               "America/Nuuk",
	"greenwich standard time":               "Atlantic/Reykjavik",
	"gtb standard time":                     "Europe/Bucharest",
	"haiti standard time":                   "America/Port-au-Prince",
	"hawaiian standard time":                "Pacific/Honolulu",
	"india standard time":                   "Asia/Kolkata",
	"iran standard time":                    "Asia/Tehran",
	"israel standard time":                  "Asia/Jerusalem",
	"jordan standard time":                  "Asia/Amman",
	"kaliningrad standard time":             "Europe/Kaliningrad",
	"korea standard time":                   "Asia/Seoul",
	"libya standard time":                   "Africa/Tripoli",
	"line islands standard time":            "Pacific/Kiritimati",
	"lord howe standard time":               "Australia/Lord_Howe",
	"magadan standard time":                 "Asia/Magadan",
	"magallanes standard time":              "America/Punta_Arenas",
	"marquesas standard time":               "Pacific/Marquesas",
	"mauritius standard time":               "Indian/Mauritius",
	"middle east standard time":             "Asia/Beirut",
	"montevideo standard time":              "America/Montevideo",
	"morocco standard time":                 "Africa/Casablanca",
	"mountain standard time":                "America/Denver",
	"mountain standard time (mexico)":       "America/Mazatlan",
	"myanmar standard time":                 "Asia/Yangon",
	"n. central asia standard time":         "Asia/Novosibirsk",
	"namibia standard time":                 "Africa/Windhoek",
	"nepal standard time":                   "Asia/Kathmandu",
	"new zealand standard time":             "Pacific/Auckland",
	"newfoundland standard time":            "America/St_Johns",
	"norfolk standard time":                 "Pacific/Norfolk",
	"north asia east standard time":         "Asia/Irkutsk",
	"north asia standard time":              "Asia/Krasnoyarsk",
	"north korea standard time":             "Asia/Pyongyang",
	"omsk standard time":                    "Asia/Omsk",
	"pacific sa standard time":              "America/Santiago",
	"pacific standard time":                 "America/Los_Angeles",
	"pacific standard time (mexico)":        "America/Tijuana",
	"pakistan standard time":                "Asia/Karachi",
	"paraguay standard time":                "America/Asuncion",
	"qyzylorda standard time":               "Asia/Qyzylorda",
	"romance standard time":                 "Europe/Paris",
	"russia time zone 3":                    "Europe/Samara",
	"russia time zone 10":                   "Asia/Srednekolymsk",
	"russia time zone 11":                   "Asia/Kamchatka",
	"russian standard time":                 "Europe/Moscow",
	"sa eastern standard time":              "America/Cayenne",
	"sa pacific standard time":              "America/Bogota",
	"sa western standard time":              "America/La_Paz",
	"saint pierre standard time":            "America/Miquelon",
	"sakhalin standard time":                "Asia/Sakhalin",
	"samoa standard time":                   "Pacific/Apia",
	"sao tome standard time":                "Africa/Sao_Tome",
	"saratov standard time":                 "Europe/Saratov",
	"se asia standard time":                 "Asia/Bangkok",
	"singapore standard time":               "Asia/Singapore",
	"south africa standard time":            "Africa/Johannesburg",
	"south sudan standard time":             "Africa/Juba",
	"sri lanka standard time":               "Asia/Colombo",
	"sudan standard time":                   "Africa/Khartoum",
	"syria standard time":                   "Asia/Damascus",
	"taipei standard time":                  "Asia/Taipei",
	"tasmania standard time":                "Australia/Hobart",
	"tocantins standard time":               "America/Araguaina",
	"tokyo standard time":                   "Asia/Tokyo",
	"tomsk standard time":                   "Asia/Tomsk",
	"tonga standard time":                   "Pacific/Tongatapu",
	"transbaikal standard time":             "Asia/Chita",
	"turkey standard time":                  "Europe/Istanbul",
	"turks and caicos standard time":        "America/Grand_Turk",
	"ulaanbaatar standard time":             "Asia/Ulaanbaatar",
	"us eastern standard time":              "America/Indiana/Indianapolis",
	"us mountain standard time":             "America/Phoenix",
	"utc":                                   "UTC",
	"utc+12":                                "Etc/GMT-12",
	"utc+13":                                "Etc/GMT-13",
	"utc-02":                                "Etc/GMT+2",
	"utc-08":                                "Etc/GMT+8",
	"utc-09":                                "Etc/GMT+9",
	"utc-11":                                "Etc/GMT+11",
	"venezuela standard time":               "America/Caracas",
	"vladivostok standard time":             "Asia/Vladivostok",
	"volgograd standard time":               "Europe/Volgograd",
	"w. australia standard time":            "Australia/Perth",
	"w. central africa standard time":       "Africa/Lagos",
	"w. europe standard time":               "Europe/Berlin",
	"w. mongolia standard time":             "Asia/Hovd",
	"west asia standard time":               "Asia/Tashkent",
	"west bank standard time":               "Asia/Hebron",
	"west pacific standard time":            "Pacific/Port_Moresby",
	"yakutsk standard time":                 "Asia/Yakutsk",
	"yukon standard time":                   "America/Whitehorse",
	"coordinated universal time":            "UTC",
	"coordinated universal time-11":         "Etc/GMT+11",
	"coordinated universal time-09":         "Etc/GMT+9",
	"coordinated universal time-08":         "Etc/GMT+8",
	"coordinated universal time-02":         "Etc/GMT+2",
	"coordinated universal time+12":         "Etc/GMT-12",
	"coordinated universal time+13":         "Etc/GMT-13",
}
