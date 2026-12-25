package config

import (
	"slices"
	"strings"
	"time"
)

// QuietHours is a daily time without new-mail notifications. Times are local wall-clock times.
type QuietHours struct {
	Enabled bool   `json:"enabled,omitempty"`
	Start   string `json:"start,omitempty"` // "22:00"
	End     string `json:"end,omitempty"`   // "07:00"; not after Start: on the next day
	// Days are the weekdays on which a quiet time starts (0 = Sunday; empty: every day).
	Days []int `json:"days,omitempty"`
	// SkipAccounts are the accounts that notify all the same.
	SkipAccounts []string `json:"skipAccounts,omitempty"`
}

const (
	defaultQuietStart = "22:00"
	defaultQuietEnd   = "07:00"
)

// ClockMinutes reads "15:04" as minutes since midnight.
func ClockMinutes(s string) (int, bool) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	return t.Hour()*60 + t.Minute(), err == nil
}

// Times returns the start and end, the defaults for missing or unreadable ones.
func (q QuietHours) Times() (start, end string) {
	start, end = strings.TrimSpace(q.Start), strings.TrimSpace(q.End)
	if _, ok := ClockMinutes(start); !ok {
		start = defaultQuietStart
	}
	if _, ok := ClockMinutes(end); !ok {
		end = defaultQuietEnd
	}
	return start, end
}

// OnDay reports whether a quiet time starts on d.
func (q QuietHours) OnDay(d time.Weekday) bool {
	return len(q.Days) == 0 || slices.Contains(q.Days, int(d))
}

// Active reports whether now is in the quiet time. It compares what the clock on the wall shows,
// so a change to or from daylight saving time does not shift it.
func (q QuietHours) Active(now time.Time) bool {
	if !q.Enabled {
		return false
	}
	s, e := q.Times()
	start, _ := ClockMinutes(s)
	end, _ := ClockMinutes(e)
	m, today := now.Hour()*60+now.Minute(), now.Weekday()
	if start < end {
		return m >= start && m < end && q.OnDay(today)
	}
	return m >= start && q.OnDay(today) || m < end && q.OnDay((today+6)%7)
}

// ActiveFor is Active for the mails of one account.
func (q QuietHours) ActiveFor(accountID string, now time.Time) bool {
	return q.Active(now) && !slices.Contains(q.SkipAccounts, accountID)
}

// normalizeQuietHours drops invalid values. The lists are copied: Normalize must not write to
// the caller's.
func normalizeQuietHours(q QuietHours) QuietHours {
	if q.Start != "" || q.End != "" {
		q.Start, q.End = q.Times()
	}
	var days []int
	for _, d := range q.Days {
		if d >= 0 && d <= 6 && !slices.Contains(days, d) {
			days = append(days, d)
		}
	}
	slices.Sort(days)
	if len(days) == 7 {
		days = nil
	}
	q.Days = days
	var skip []string
	for _, id := range q.SkipAccounts {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(skip, id) {
			skip = append(skip, id)
		}
	}
	q.SkipAccounts = skip
	return q
}
