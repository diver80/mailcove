package nativeui

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

type langChoiceItem struct {
	Code  string // "auto", "de", "en"
	Label string
}

var uiLangChoices = []langChoiceItem{
	{Code: "auto", Label: "Auto"},
	{Code: "de", Label: "Deutsch"},
	{Code: "en", Label: "English"},
}

var (
	sysLangOnce   sync.Once
	cachedSysLang string

	// preferredLanguagesFn returns the system's languages, most preferred first, where no
	// environment variable tells them: Android and Windows (mygo). Tests replace it.
	preferredLanguagesFn = func() (langs []string) {
		if runtime.GOOS != "android" && runtime.GOOS != "windows" {
			return nil
		}
		defer func() {
			if recover() != nil {
				langs = nil
			}
		}()
		return mygo.App.PreferredLanguages()
	}
)

func matchSupportedLang(tag string) string {
	v := strings.ToLower(strings.TrimSpace(tag))
	if v == "" || v == "c" || strings.HasPrefix(v, "c.") || v == "posix" {
		return ""
	}
	if v == "de" || strings.HasPrefix(v, "de-") || strings.HasPrefix(v, "de_") {
		return "de"
	}
	if v == "en" || strings.HasPrefix(v, "en-") || strings.HasPrefix(v, "en_") {
		return "en"
	}
	return ""
}

func macAppleLanguages() []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	out, err := exec.Command("defaults", "read", "-g", "AppleLanguages").Output()
	if err != nil {
		return nil
	}
	var langs []string
	for _, line := range strings.Split(string(out), "\n") {
		trimmed := strings.Trim(strings.TrimSpace(line), `(", `)
		if trimmed == "" || trimmed == ")" {
			continue
		}
		langs = append(langs, trimmed)
	}
	return langs
}

// detectSystemLangFrom picks the UI language: the first of the environment variables that names
// German or English, else the first of them among the system's preferred languages (Android,
// Windows: preferred; macOS: macDefaults), else English.
func detectSystemLangFrom(getenv func(string) string, preferred func() []string, macDefaults func() []string) string {
	for _, env := range []string{"MAILCOVE_LANG", "MAILDIVER_LANG", "OMATHUNDER_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if lang := matchSupportedLang(getenv(env)); lang != "" {
			return lang
		}
	}
	if raw := strings.TrimSpace(getenv("LANGUAGE")); raw != "" {
		for _, part := range strings.Split(raw, ":") {
			if lang := matchSupportedLang(part); lang != "" {
				return lang
			}
		}
	}
	for _, list := range []func() []string{preferred, macDefaults} {
		if list == nil {
			continue
		}
		if tags := list(); len(tags) > 0 {
			// As the systems pick an app's language: the first preferred one it has (a French
			// system listing German second shows German), else English.
			for _, tag := range tags {
				if lang := matchSupportedLang(tag); lang != "" {
					return lang
				}
			}
			return "en"
		}
	}
	return "en"
}

// detectSystemLang returns the system's UI language, worked out once. Run calls it on the main
// goroutine before the app runs, as mygo answers PreferredLanguages on the main thread then.
func detectSystemLang() string {
	sysLangOnce.Do(func() {
		cachedSysLang = detectSystemLangFrom(os.Getenv, preferredLanguagesFn, macAppleLanguages)
	})
	return cachedSysLang
}

func normalizeLangPref(pref string) string {
	switch strings.ToLower(strings.TrimSpace(pref)) {
	case "de":
		return "de"
	case "en":
		return "en"
	default:
		return "auto"
	}
}

func resolveUILang(pref string) string {
	switch normalizeLangPref(pref) {
	case "de":
		return "de"
	case "en":
		return "en"
	default:
		return detectSystemLang()
	}
}

func langChoiceLabels() []string {
	out := make([]string, len(uiLangChoices))
	for i, ch := range uiLangChoices {
		out[i] = ch.Label
	}
	return out
}

func langLabelForPref(pref string) string {
	norm := normalizeLangPref(pref)
	for _, ch := range uiLangChoices {
		if ch.Code == norm {
			return ch.Label
		}
	}
	return uiLangChoices[0].Label
}

func langPrefForLabel(label string) string {
	for _, ch := range uiLangChoices {
		if ch.Label == label {
			return ch.Code
		}
	}
	return "auto"
}

// formatShortcutsForOS adapts macOS ⌘ shortcut labels to Ctrl+ on Linux/Windows.
func formatShortcutsForOS(s, goos string) string {
	if goos == "darwin" || !strings.Contains(s, "⌘") {
		return s
	}
	r := strings.NewReplacer(
		"⌘⇧", "Ctrl+Shift+",
		"⌘↩", "Ctrl+Enter",
		"⌘/shift", "Ctrl/Shift",
		"⌘-", "Ctrl-",
		"⌘", "Ctrl+",
	)
	return r.Replace(s)
}

func formatShortcuts(s string) string {
	return formatShortcutsForOS(s, runtime.GOOS)
}

func trLang(lang, de, en string) string {
	if lang == "en" {
		return formatShortcuts(en)
	}
	return formatShortcuts(de)
}

func (a *App) uiLang() string {
	if a == nil {
		return "de"
	}
	if p := a.langAtomic.Load(); p != nil && (*p == "de" || *p == "en") {
		return *p
	}
	if a.lang == "de" || a.lang == "en" {
		return a.lang
	}
	return "de"
}

func (a *App) storeLang(lang string) {
	if lang != "de" && lang != "en" {
		lang = "de"
	}
	a.lang = lang
	v := lang
	a.langAtomic.Store(&v)
}

func (a *App) tr(de, en string) string {
	return trLang(a.uiLang(), de, en)
}

func (a *App) trf(deFmt, enFmt string, args ...any) string {
	return fmt.Sprintf(a.tr(deFmt, enFmt), args...)
}

func allAccountsLabelLang(lang string) string {
	return trLang(lang, "Alle Konten", "All Accounts")
}

func formatRelTimeLang(raw, lang string) string {
	t, err := parseEventTime(raw)
	if err != nil {
		return raw
	}
	lt := t.Local()
	now := clockNow()
	ny, nm, nd := now.Date()
	ly, lm, ld := lt.Date()
	if ny == ly && nm == lm && nd == ld {
		return lt.Format("15:04")
	}
	yest := now.AddDate(0, 0, -1)
	yy, ym, yd := yest.Date()
	if yy == ly && ym == lm && yd == ld {
		return trLang(lang, "Gestern", "Yesterday")
	}
	if lt.Year() == now.Year() {
		if lang == "en" {
			return lt.Format("Jan 2")
		}
		return lt.Format("02.01.")
	}
	if lang == "en" {
		return lt.Format("2006-01-02")
	}
	return lt.Format("02.01.06")
}

func formatDateTimeLang(raw, lang string) string {
	t, err := parseEventTime(raw)
	if err != nil {
		return raw
	}
	if lang == "en" {
		return t.Local().Format("2006-01-02 15:04")
	}
	return t.Local().Format("02.01.2006 15:04")
}

func formatEventRangeLang(evAllDay bool, startRaw, endRaw, lang string) string {
	if evAllDay {
		return trLang(lang, "Ganztägig", "All day")
	}
	s, err := parseEventTime(startRaw)
	if err != nil {
		return startRaw
	}
	sl := s.Local().Format("15:04")
	if endRaw == "" {
		return sl
	}
	e, err := parseEventTime(endRaw)
	if err != nil {
		return sl
	}
	return sl + " – " + e.Local().Format("15:04")
}

func formatDurationLang(d time.Duration, lang string) string {
	totalMin := int((d + 30*time.Second) / time.Minute)
	if totalMin < 1 {
		return trLang(lang, "< 1 Min.", "< 1 min")
	}
	if totalMin >= 24*60 && totalMin%(24*60) == 0 {
		days := totalMin / (24 * 60)
		if days == 1 {
			return trLang(lang, "1 Tag", "1 day")
		}
		return fmt.Sprintf("%d %s", days, trLang(lang, "Tage", "days"))
	}
	hours := totalMin / 60
	mins := totalMin % 60
	if hours == 0 {
		return fmt.Sprintf("%d %s", mins, trLang(lang, "Min.", "min"))
	}
	if mins == 0 {
		return fmt.Sprintf("%d %s", hours, trLang(lang, "Std.", "h"))
	}
	return fmt.Sprintf("%d %s %d %s", hours, trLang(lang, "Std.", "h"), mins, trLang(lang, "Min.", "min"))
}

// shortWeekdayLang returns the localized abbreviated weekday name matching time.Weekday.
func shortWeekdayLang(wd time.Weekday, lang string) string {
	if lang == "en" {
		names := [...]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
		if int(wd) >= 0 && int(wd) < len(names) {
			return names[wd]
		}
		return ""
	}
	names := [...]string{"So", "Mo", "Di", "Mi", "Do", "Fr", "Sa"}
	if int(wd) >= 0 && int(wd) < len(names) {
		return names[wd]
	}
	return ""
}

// formatInviteWhenLang formats an invitation's date, time range, and duration in local time.
func formatInviteWhenLang(evAllDay bool, startRaw, endRaw, lang string) string {
	if startRaw == "" {
		return ""
	}
	st, err := parseEventTime(startRaw)
	if err != nil {
		return startRaw
	}
	st = st.Local()
	dateFmt := "02.01.2006"
	if lang == "en" {
		dateFmt = "2006-01-02"
	}
	fmtDate := func(t time.Time) string {
		if wd := shortWeekdayLang(t.Weekday(), lang); wd != "" {
			return wd + ", " + t.Format(dateFmt)
		}
		return t.Format(dateFmt)
	}
	if evAllDay {
		sd := time.Date(st.Year(), st.Month(), st.Day(), 0, 0, 0, 0, time.Local)
		if endRaw != "" {
			if et, err := parseEventTime(endRaw); err == nil {
				et = et.Local()
				sdUTC := time.Date(st.Year(), st.Month(), st.Day(), 0, 0, 0, 0, time.UTC)
				edUTC := time.Date(et.Year(), et.Month(), et.Day(), 0, 0, 0, 0, time.UTC)
				if days := int(edUTC.Sub(sdUTC) / (24 * time.Hour)); days > 1 {
					lastDay := sd.AddDate(0, 0, days-1)
					return fmt.Sprintf("%s – %s (%d %s)", fmtDate(sd), fmtDate(lastDay), days, trLang(lang, "Tage", "days"))
				}
			}
		}
		return fmtDate(sd) + " · " + trLang(lang, "Ganztägig", "All day")
	}
	startStr := fmtDate(st) + " " + st.Format("15:04")
	if endRaw == "" {
		return startStr
	}
	et, err := parseEventTime(endRaw)
	if err != nil {
		return startStr
	}
	et = et.Local()
	dur := et.Sub(st)
	if dur <= 0 {
		return startStr
	}
	durStr := formatDurationLang(dur, lang)
	if st.Year() == et.Year() && st.Month() == et.Month() && st.Day() == et.Day() {
		return fmt.Sprintf("%s–%s (%s)", startStr, et.Format("15:04"), durStr)
	}
	return fmt.Sprintf("%s – %s %s (%s)", startStr, fmtDate(et), et.Format("15:04"), durStr)
}

func dayHeadingLang(dayKey, lang string) string {
	t, err := time.Parse("2006-01-02", dayKey)
	if err != nil {
		return dayKey
	}
	now := clockNow()
	todayKey := now.Format("2006-01-02")
	tomKey := now.AddDate(0, 0, 1).Format("2006-01-02")
	dateFmt := "02.01.2006"
	if lang == "en" {
		dateFmt = "Jan 2, 2006"
	}
	if dayKey == todayKey {
		return trLang(lang, "Heute · ", "Today · ") + t.Format(dateFmt)
	}
	if dayKey == tomKey {
		return trLang(lang, "Morgen · ", "Tomorrow · ") + t.Format(dateFmt)
	}
	weekdays := [...]string{"So", "Mo", "Di", "Mi", "Do", "Fr", "Sa"}
	if lang == "en" {
		weekdays = [...]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	}
	return fmt.Sprintf("%s, %s", weekdays[t.Weekday()], t.Format(dateFmt))
}

func contactFieldLabelLang(key, lang string) string {
	switch key {
	case "displayName":
		return trLang(lang, "Anzeigename", "Display name")
	case "firstName":
		return trLang(lang, "Vorname", "First name")
	case "lastName":
		return trLang(lang, "Nachname", "Last name")
	case "phone":
		return trLang(lang, "Telefon", "Phone")
	case "mobile":
		return trLang(lang, "Mobil", "Mobile")
	case "company":
		return trLang(lang, "Firma", "Company")
	case "jobTitle":
		return trLang(lang, "Position", "Job title")
	case "website":
		return "Website"
	case "address":
		return trLang(lang, "Adresse", "Address")
	default:
		return key
	}
}
