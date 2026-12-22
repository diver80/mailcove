package nativeui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/jobs"
)

// The "Scheduled AI triage" section of Settings → AI & Sync edits the first triage job
// (config mailbox.triageJobs): when it runs, with which provider, and which actions it may
// apply on its own.

// triageJobSettings is the section's form state.
type triageJobSettings struct {
	id, name     string
	on           bool
	schedPreset  string // label of triageSchedulePresets, or the custom label
	schedCustom  string
	backend      string // "" = the standard AI
	origBackend  string // preserved model/endpoint when the job's own backend stays unchanged
	origModel    string
	origEndpoint string
	level        string // label of the autonomy presets (derived from the switches)
	autoStar     bool
	autoTodo     bool
	autoRead     bool
	autoArchive  bool
	autoSnooze   bool
	autoTrash    bool
	confidence   string // label
	awayUntil    string
	maxActions   string
}

type schedulePreset struct {
	de, en, cron string
}

var triageSchedulePresets = []schedulePreset{
	{"3× täglich (7, 12, 17 Uhr)", "3× a day (7am, 12pm, 5pm)", config.DefaultTriageSchedule},
	{"Stündlich, 8–20 Uhr", "Hourly, 8am–8pm", "0 8-20 * * *"},
	{"Werktags 7:30", "Weekdays 7:30am", "30 7 * * 1-5"},
	{"Täglich 7:00", "Daily 7:00am", "0 7 * * *"},
}

func (a *App) customScheduleLabel() string {
	return a.tr("Eigener Cron-Ausdruck", "Custom cron expression")
}

func (a *App) schedulePresetLabels() []string {
	out := make([]string, 0, len(triageSchedulePresets)+1)
	for _, p := range triageSchedulePresets {
		out = append(out, a.tr(p.de, p.en))
	}
	return append(out, a.customScheduleLabel())
}

// autonomy presets: the actions each level applies on its own.
var triageLevels = [][]string{
	nil,
	{config.TriageActStar, config.TriageActTodo, config.TriageActRead},
	{config.TriageActStar, config.TriageActTodo, config.TriageActRead, config.TriageActArchive, config.TriageActSnooze},
}

func (a *App) triageLevelLabels() []string {
	return []string{
		a.tr("Nur vorschlagen", "Suggest only"),
		a.tr("Kennzeichnen & gelesen markieren", "Label & mark as read"),
		a.tr("Selbstständig (ohne Papierkorb)", "Autonomous (no trash)"),
		a.tr("Eigene Auswahl", "Custom"),
	}
}

var triageConfidences = []float64{0.8, 0.9, 0.95}

func confidenceLabel(v float64) string { return fmt.Sprintf("%d %%", int(v*100+0.5)) }

func (j *triageJobSettings) autoList() []string {
	var out []string
	for _, x := range []struct {
		on  bool
		act string
	}{{j.autoStar, config.TriageActStar}, {j.autoTodo, config.TriageActTodo}, {j.autoRead, config.TriageActRead},
		{j.autoArchive, config.TriageActArchive}, {j.autoSnooze, config.TriageActSnooze}, {j.autoTrash, config.TriageActTrash}} {
		if x.on {
			out = append(out, x.act)
		}
	}
	return out
}

func (j *triageJobSettings) setAuto(list []string) {
	j.autoStar = slices.Contains(list, config.TriageActStar)
	j.autoTodo = slices.Contains(list, config.TriageActTodo)
	j.autoRead = slices.Contains(list, config.TriageActRead)
	j.autoArchive = slices.Contains(list, config.TriageActArchive)
	j.autoSnooze = slices.Contains(list, config.TriageActSnooze)
	j.autoTrash = slices.Contains(list, config.TriageActTrash)
}

// levelLabel is the preset the switches match, else "custom".
func (a *App) levelLabel(j *triageJobSettings) string {
	labels := a.triageLevelLabels()
	cur := j.autoList()
	for i, l := range triageLevels {
		if slices.Equal(cur, l) {
			return labels[i]
		}
	}
	return labels[len(labels)-1]
}

func (a *App) loadTriageJobSettings(cfg config.Config) triageJobSettings {
	job := config.DefaultTriageJob()
	if len(cfg.Mailbox.TriageJobs) > 0 {
		job = cfg.Mailbox.TriageJobs[0]
	}
	j := triageJobSettings{
		id: job.ID, name: job.Name, on: job.Enabled, backend: ai.CanonicalBackend(job.Provider.Backend),
		origBackend: ai.CanonicalBackend(job.Provider.Backend), origModel: job.Provider.Model, origEndpoint: job.Provider.Endpoint,
		awayUntil: job.AwayUntil, maxActions: strconv.Itoa(job.MaxActions), confidence: confidenceLabel(job.MinConfidence),
	}
	j.schedPreset = a.customScheduleLabel()
	for _, p := range triageSchedulePresets {
		if p.cron == job.Schedule {
			j.schedPreset = a.tr(p.de, p.en)
		}
	}
	j.schedCustom = job.Schedule
	j.setAuto(job.AutoActions)
	j.level = a.levelLabel(&j)
	return j
}

// triageJobSchedule is the cron expression the form stands for.
func (a *App) triageJobSchedule(j *triageJobSettings) string {
	for _, p := range triageSchedulePresets {
		if a.tr(p.de, p.en) == j.schedPreset {
			return p.cron
		}
	}
	return strings.Join(strings.Fields(j.schedCustom), " ")
}

// triageJobFromSettings validates the form into a job.
func (a *App) triageJobFromSettings(j *triageJobSettings) (config.TriageJob, error) {
	prov := config.ProviderConfig{Backend: j.backend}
	if j.backend != "" && j.backend == j.origBackend {
		prov.Model, prov.Endpoint = j.origModel, j.origEndpoint
	}
	job := config.TriageJob{ID: j.id, Name: j.name, Enabled: j.on, Schedule: a.triageJobSchedule(j),
		Provider: prov, AutoActions: j.autoList(), AwayUntil: strings.TrimSpace(j.awayUntil)}
	if job.ID == "" {
		job.ID = config.DefaultTriageJob().ID
	}
	if _, err := jobs.ParseSchedule(job.Schedule); err != nil {
		return job, fmt.Errorf("%s", a.tr("Zeitplan ungültig (Cron mit 5 Feldern, z. B. „0 7,12,17 * * *“).", "Invalid schedule (5-field cron, e.g. “0 7,12,17 * * *”)."))
	}
	if config.ValidateTriageAwayUntil(job.AwayUntil) != nil {
		return job, fmt.Errorf("%s", a.tr("Datum „Selbstständig bis“ bitte als JJJJ-MM-TT.", "Please enter “Autonomous until” as YYYY-MM-DD."))
	}
	n, ok := parseBounded(j.maxActions, 1, 1000)
	if !ok {
		return job, fmt.Errorf("%s", a.tr("Höchstens 1–1000 Aktionen pro Lauf.", "At most 1–1000 actions per run."))
	}
	job.MaxActions = n
	job.MinConfidence = config.DefaultTriageMinConfidence
	for _, c := range triageConfidences {
		if confidenceLabel(c) == j.confidence {
			job.MinConfidence = c
		}
	}
	return job, nil
}

func (j *triageJobSettings) fingerprint() string {
	return fmt.Sprintf("%v|%s|%s|%s|%v|%s|%s|%s", j.on, j.schedPreset, strings.TrimSpace(j.schedCustom), j.backend, j.autoList(), j.confidence, strings.TrimSpace(j.awayUntil), strings.TrimSpace(j.maxActions))
}

// renderTriageJobSettings draws the unified AI triage section (inside the AI tab).
func (a *App) renderTriageJobSettings(field func(key, label string, body func()), note func(string, style.Color)) {
	s := &a.settings
	j := &s.job
	phone := a.isPhone()
	touchCheck := func(el ui.Element) ui.Element {
		if phone {
			el.Style(style.MinHeight(44))
		}
		return el
	}
	a.settingsSection(a.tr("KI-Triage", "AI triage"))
	note(a.tr("Prüft deine Posteingänge automatisch per KI, schlägt pro Mail eine Aktion vor (Papierkorb, Archiv, gelesen, zurückstellen, wichtig, ToDo) und erledigt nur, was du unten freigibst. Der Rest wartet unter „KI-Triage“ auf deine Bestätigung.",
		"Checks your inboxes with AI, suggests one action per email (trash, archive, read, snooze, important, to-do) and only carries out what you allow below. The rest waits under “AI triage” for you to confirm."), style.Palette.TextMuted)
	touchCheck(a.checkbox(&s.triageOn, a.tr("KI-Triage einschalten", "Turn on AI triage"), func(on bool) {
		j.on = on
	}).Key("set-tj-on"))
	if !s.triageOn && !j.on {
		note(a.tr("Aus: Keine automatische KI-Einordnung. Kostenlose lokale Filterregeln und Focus („Ungelesen & ★“) funktionieren weiter wie gewohnt.",
			"Off: no automatic AI sorting. Free local filter rules and Focus (“Unread & ★”) keep working as usual."), style.Palette.TextMuted)
		return
	}
	if len(s.triageAccounts) > 0 {
		a.settingsLabel(a.tr("Postfächer einbeziehen", "Include mailboxes"))
		ui.Row().Key("set-tri-accs").Style(style.Width(style.Fill), style.Wrap(true), style.Gap(12)).Children(func() {
			for i := range s.triageAccounts {
				row := &s.triageAccounts[i]
				touchCheck(a.checkbox(&row.include, row.label).Key("set-tri-acc-" + row.id))
			}
		})
	}
	if isMobileOS() {
		note(a.tr("Auf dem Handy läuft sie nicht nach Zeitplan; hier nur mit „Jetzt prüfen“ und ohne selbstständige Aktionen. Der Zeitplan läuft auf dem Computer.", "On phones it does not run on a schedule; here only via “Check now” and without acting on its own. The schedule runs on your computer."), style.Palette.TextMuted)
	}
	field("set-tj-sched", a.tr("Zeitplan", "Schedule"), func() {
		a.selectBox(&j.schedPreset, a.schedulePresetLabels()).Key("set-tj-sched-s").Style(style.Grow(1))
	})
	if j.schedPreset == a.customScheduleLabel() {
		field("set-tj-cron", "Cron", func() {
			a.textInput(&j.schedCustom).Placeholder("0 7,12,17 * * *").Key("set-tj-cron-i").Style(style.Grow(1))
		})
	}
	if runs, err := jobs.NextRuns(a.triageJobSchedule(j), clockNow(), 3); err != nil {
		note(a.tr("Zeitplan ungültig: Minute Stunde Tag Monat Wochentag, z. B. „0 7,12,17 * * *“.", "Invalid schedule: minute hour day month weekday, e.g. “0 7,12,17 * * *”."), style.Palette.Danger)
	} else {
		var parts []string
		for _, t := range runs {
			parts = append(parts, formatDateTimeLang(t.Format(time.RFC3339), a.uiLang()))
		}
		note(a.tr("Nächste Läufe: ", "Next runs: ")+strings.Join(parts, " · "), style.Palette.TextMuted)
	}
	a.renderTriageRunNow()
	jobOwn := j.backend != ""
	touchCheck(a.checkbox(&jobOwn, a.tr("Eigene KI für die KI-Triage", "Own AI for AI triage"), func(on bool) {
		j.backend = ""
		if on {
			j.backend = s.std.backend
		}
	}).Key("set-tj-own"))
	if j.backend != "" {
		field("set-tj-prov", a.tr("KI-Anbieter", "AI provider"), func() {
			a.selectBox(&j.backend, s.providers).Key("set-tj-prov-s").Style(style.Grow(1))
		})
		note(a.tr("Mit dem günstigen Standardmodell des Anbieters.", "With the provider's cheap default model."), style.Palette.TextMuted)
	} else {
		note(a.tr("Nutzt die Standard-KI: ", "Uses the standard AI: ")+a.providerSummary(s.std.config()), style.Palette.TextMuted)
	}
	aiCfg := a.settingsAIConfig()
	if eff := ai.SuggestProvider(aiCfg, config.ProviderConfig{Backend: j.backend}); eff.Backend != "" {
		if ai.IsLocalBackend(aiCfg, eff.Backend) {
			note("✓ "+a.tr("Läuft lokal – keine Mail verlässt den Rechner.", "Runs locally – no mail leaves the computer."), style.Palette.Success)
		} else {
			note("⚠ "+a.tr("Cloud-KI: ", "Cloud AI: ")+ai.CloudServiceName(eff.Backend)+a.tr(" (verschlüsselte Mails gehen nie mit Inhalt an die KI)", " (encrypted email content is never sent)"), style.Palette.Warning)
		}
	}
	j.level = a.levelLabel(j)
	field("set-tj-level", a.tr("Selbst erledigen", "Do on its own"), func() {
		a.selectBox(&j.level, a.triageLevelLabels(), func(v string) {
			for i, l := range a.triageLevelLabels() {
				if l == v && i < len(triageLevels) {
					trash := j.autoTrash
					j.setAuto(triageLevels[i])
					j.autoTrash = trash && i == 2
				}
			}
		}).Key("set-tj-level-s").Style(style.Grow(1))
	})
	ui.Row().Key("set-tj-acts").Style(style.Width(style.Fill), style.Wrap(true), style.Gap(12)).Children(func() {
		touchCheck(a.checkbox(&j.autoStar, a.tr("Wichtig (Stern)", "Important (star)")).Key("set-tj-a-star"))
		touchCheck(a.checkbox(&j.autoTodo, "ToDo").Key("set-tj-a-todo"))
		touchCheck(a.checkbox(&j.autoRead, a.tr("Gelesen", "Read")).Key("set-tj-a-read"))
		touchCheck(a.checkbox(&j.autoArchive, a.tr("Archivieren", "Archive")).Key("set-tj-a-arch"))
		touchCheck(a.checkbox(&j.autoSnooze, a.tr("Zurückstellen", "Snooze")).Key("set-tj-a-snooze"))
		touchCheck(a.checkbox(&j.autoTrash, a.tr("Papierkorb", "Trash")).Key("set-tj-a-trash"))
	})
	if j.autoTrash {
		note(a.tr("Papierkorb heißt verschieben – endgültig gelöscht wird nie. Jeder Lauf lässt sich als Ganzes rückgängig machen.", "Trash means move – nothing is ever deleted for good. Every run can be undone as a whole."), style.Palette.Warning)
	}
	note(a.tr("Nie selbst angefasst: markierte Mails, Mails von Kontakten oder Leuten, denen du geschrieben hast, Verläufe mit eigener Antwort, Einladungen und verschlüsselte Mails – dafür gibt es nur Vorschläge.",
		"Never touched on its own: starred mails, mails from contacts or people you wrote to, threads you replied in, invitations and encrypted mails – those only get suggestions."), style.Palette.TextMuted)

	triageAdvOpen := s.triageAdvOpen || strings.TrimSpace(j.awayUntil) != ""
	advLbl := a.tr("▸ Erweiterte Triage-Optionen (Sicherheit, Limit, Urlaubsdatum)", "▸ Advanced triage options (confidence, limit, away date)")
	if triageAdvOpen {
		advLbl = a.tr("▾ Erweiterte Triage-Optionen", "▾ Advanced triage options")
	}
	advBtn := ui.Button(advLbl).Key("set-tj-adv-toggle").Style(style.Padding(4, 10))
	if phone {
		advBtn.Style(style.MinHeight(44))
	}
	advBtn.OnClick(func() {
		s.triageAdvOpen = !triageAdvOpen
		a.notifyUI()
	})
	if triageAdvOpen {
		var confOpts []string
		for _, c := range triageConfidences {
			confOpts = append(confOpts, confidenceLabel(c))
		}
		field("set-tj-conf", a.tr("Ab Sicherheit", "From confidence"), func() {
			a.selectBox(&j.confidence, confOpts).Key("set-tj-conf-s").Style(style.Width(110))
		})
		field("set-tj-max", a.tr("Höchstens pro Lauf", "At most per run"), func() {
			a.textInput(&j.maxActions).Key("set-tj-max-i").Style(style.Width(90))
		})
		field("set-tj-away", a.tr("Selbstständig bis", "Autonomous until"), func() {
			a.textInput(&j.awayUntil).Placeholder(a.tr("JJJJ-MM-TT (optional)", "YYYY-MM-DD (optional)")).Key("set-tj-away-i").Style(style.Width(170))
		})
		note(a.tr("Danach nur noch Vorschläge. Das Datum ist auch das Ziel für „Zurückstellen bis nach dem Urlaub“.", "After that only suggestions. The date is also the target of “snooze until after the holidays”."), style.Palette.TextMuted)
	}
}

// renderTriageRunNow is the "check now" button of the settings section: it starts one run right
// away, independent of the schedule. Unsaved edits are saved first, so the run uses what the
// form shows.
func (a *App) renderTriageRunNow() {
	running := a.triageRev.running
	dirty := a.settingsDirty()
	label := a.tr("Jetzt prüfen", "Check now")
	if dirty {
		label = a.tr("Speichern & jetzt prüfen", "Save & check now")
	}
	ui.Row().Key("set-tj-run").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		b := iconLabelBtn("set-tj-run-b", iconRefresh, label, false, a.tr("Einen Lauf sofort starten, unabhängig vom Zeitplan", "Start one run right away, regardless of the schedule"))
		if a.isPhone() {
			b.Style(style.MinHeight(44), style.Padding(8, 12))
		}
		if running {
			b.Disabled(true)
		}
		b.OnClick(func() { a.runTriageJobFromSettings() })
		if running {
			ui.Spinner()
			ui.Text(a.triageProgressText()).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		} else {
			ui.Text(a.tr("Ergebnis unter „KI-Triage“", "Results under “AI triage”")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		}
	})
}

// runTriageJobFromSettings saves pending edits, closes Settings and starts the job with the review
// dialog open, so the run and its suggestions are visible (UI thread).
func (a *App) runTriageJobFromSettings() {
	if a.triageRev.running {
		return
	}
	if a.settingsDirty() {
		if !a.SaveSettings() {
			a.notifyUI()
			return
		}
	} else {
		a.stopLANQRSession()
		a.settings.open = false
	}
	ctx := context.Background()
	a.OpenTriageReview(ctx)
	a.StartTriageJobNow(ctx)
	a.notifyUI()
}
