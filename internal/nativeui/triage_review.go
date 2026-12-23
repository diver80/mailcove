package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/jobs"
	"github.com/diver80/mailcove/internal/triage"
)

// Scheduled triage jobs (internal/jobs) leave a suggested action on inbox mails. This file shows
// them: a tag on the mail row, a banner above the list, the AI triage views under Focus
// (triage_views.go), and the review dialog that groups the suggestions by action for accepting or
// dismissing them in bulk and lists the recent runs, each of which can be undone as a whole.
// Desktop and phone share all of it.

// triageReviewUI is the state of the review dialog.
type triageReviewUI struct {
	open    bool
	loading bool
	seq     int
	// present: the suggested mails still in an inbox (nil until loaded).
	present     map[string]jobs.Presence
	runs        []triage.Run
	expanded    map[string]bool // action groups shown mail by mail
	unchecked   map[string]bool // mails left out of "accept"
	busy        bool
	acceptQueue []string // queued message IDs when applying rapidly (e.g. o, o, o)
	running     bool     // a job run is under way
	// presenceSeq guards refreshTriagePresence (the counts of the AI triage views).
	presenceSeq int
	progress    triageJobProgress
	err         string
}

// triageJobProgress is the last "triage.job.progress" of the running job; zero while it reads the
// inboxes.
type triageJobProgress struct {
	Scanned int  `json:"scanned"`
	Done    int  `json:"done"`
	Total   int  `json:"total"`
	Known   bool `json:"-"`
}

// triageProgressText says what the running job is doing.
func (a *App) triageProgressText() string {
	p := a.triageRev.progress
	switch {
	case !p.Known:
		return a.tr("Liest die Posteingänge…", "Reading the inboxes…")
	case p.Total == 0 || p.Done >= p.Total:
		return a.trf("%d Mails gelesen · werte aus…", "%d emails read · wrapping up…", p.Scanned)
	}
	return a.trf("%d Mails gelesen · KI prüft %d von %d…", "%d emails read · AI checking %d of %d…", p.Scanned, p.Done, p.Total)
}

// suggestionOrder is the order of the dialog's groups: what clears the inbox first.
var suggestionOrder = []string{config.TriageActTrash, config.TriageActArchive, config.TriageActRead, config.TriageActSnooze, config.TriageActStar, config.TriageActTodo}

func (a *App) suggestionLabel(action string) string {
	switch action {
	case config.TriageActTrash:
		return a.tr("Papierkorb", "Trash")
	case config.TriageActArchive:
		return a.tr("Archivieren", "Archive")
	case config.TriageActRead:
		return a.tr("Als gelesen markieren", "Mark as read")
	case config.TriageActSnooze:
		return a.tr("Zurückstellen", "Snooze")
	case config.TriageActStar:
		return a.tr("Wichtig (Stern)", "Important (star)")
	case config.TriageActTodo:
		return a.tr("ToDo", "To-do")
	}
	return action
}

func (a *App) suggestionShortLabel(action string) string {
	switch action {
	case config.TriageActRead:
		return a.tr("Gelesen", "Read")
	case config.TriageActStar:
		return a.tr("Wichtig", "Important")
	}
	return a.suggestionLabel(action)
}

func suggestionIcon(action string) *ui.SVG {
	switch action {
	case config.TriageActTrash:
		return iconTrash
	case config.TriageActArchive:
		return iconArchive
	case config.TriageActRead:
		return iconMailOpen
	case config.TriageActSnooze:
		return iconClock
	case config.TriageActStar:
		return iconStarFilled
	case config.TriageActTodo:
		return iconBolt
	}
	return iconSparkles
}

func suggestionColor(action string) style.Color {
	switch action {
	case config.TriageActTrash:
		return style.Palette.Danger
	case config.TriageActStar, config.TriageActTodo:
		return style.Palette.Warning
	case config.TriageActRead, config.TriageActArchive:
		return style.Palette.TextMuted
	}
	return style.Palette.Accent
}

func (a *App) protectedLabel(code string) string {
	switch code {
	case "contact":
		return a.tr("Kontakt", "Contact")
	case "own_thread":
		return a.tr("Eigener Verlauf", "Your thread")
	case "invite":
		return a.tr("Einladung", "Invitation")
	case "encrypted":
		return a.tr("Verschlüsselt", "Encrypted")
	}
	return code
}

// openSuggestion is the suggestion waiting on mail id (nil if none, "keep", or already handled
// according to the latest inbox presence check).
func (a *App) openSuggestion(id string) *triage.Suggestion {
	c, ok := a.triageState.Classifications[id]
	if !ok || !c.Suggestion.Open() || c.Suggestion.Action == config.TriageActKeep || c.Suggestion.Action == "" {
		return nil
	}
	if a.triageRev.present != nil {
		p, ok := a.triageRev.present[id]
		if !ok || !suggestionStillNeeded(c.Suggestion.Action, p.Unread, p.Flagged, p.Snoozed) {
			return nil
		}
	}
	return c.Suggestion
}

// renderSuggestionTag is the row tag of a mail with a waiting suggestion.
func (a *App) renderSuggestionTag(id string) {
	sg := a.openSuggestion(id)
	if sg == nil {
		return
	}
	clr := suggestionColor(sg.Action)
	miniTag("✦ "+a.suggestionShortLabel(sg.Action), clr, withAlpha(clr, 0.14))
}

// pendingSuggestions are the mails whose suggestion waits, newest first.
func (a *App) pendingSuggestions() []triage.Classification {
	var out []triage.Classification
	for _, c := range a.triageState.Classifications {
		if a.openSuggestion(c.MessageID) != nil {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date > out[j].Date })
	return out
}

// renderTriageBanner shows above the mail list how many suggestions wait (desktop and phone).
func (a *App) renderTriageBanner(phone bool) {
	if !a.cfg.Features.Triage {
		return
	}
	if act, ok := triageNavAction(a.navID); ok && !a.searchActive() {
		a.renderTriageViewBar(phone, act)
		return
	}
	n := 0
	for _, cnt := range a.triageViewCounts() {
		n += cnt
	}
	if n == 0 {
		return
	}
	msg := a.tr("KI-Triage: 1 Vorschlag wartet", "AI triage: 1 suggestion waiting")
	if n > 1 {
		msg = a.trf("KI-Triage: %d Vorschläge warten", "AI triage: %d suggestions waiting", n)
	}
	fs := float32(12.5)
	if phone {
		fs = 14
	}
	b := ui.ButtonBase().Key("banner-triage").Style(style.Width(style.Fill), style.Padding(8, 14), style.Gap(8), style.Align(style.Center),
		style.Background(withAlpha(style.Palette.Accent, 0.10))).Label(msg)
	b.Children(func() {
		ui.Icon(iconSparkles).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.Accent), style.NoShrink(true))
		ui.Text(msg).Style(style.FontSize(fs), style.FontWeight(style.Bold), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0))
		ui.Text(a.tr("Prüfen →", "Review →")).Style(style.FontSize(fs-0.5), style.TextColor(style.Palette.Accent), style.NoShrink(true))
	})
	b.OnClick(func() {
		a.OpenTriageReview(context.Background())
		a.notifyUI()
	})
}

// OpenTriageReview opens the review dialog and loads which suggested mails are still there (UI thread).
func (a *App) OpenTriageReview(ctx context.Context) {
	tr := &a.triageRev
	tr.open = true
	tr.err = ""
	if tr.expanded == nil {
		tr.expanded = map[string]bool{}
	}
	tr.unchecked = map[string]bool{}
	a.loadTriageReview(ctx)
}

// loadTriageReview reloads the board, the presence of the suggested mails and the runs (UI thread).
func (a *App) loadTriageReview(ctx context.Context) {
	tr := &a.triageRev
	bc, err := a.client()
	if err != nil {
		tr.err = a.errText(err)
		return
	}
	tr.seq++
	seq := tr.seq
	tr.loading = true
	store := a.store
	var fallbackIDs []string
	if store == nil {
		for id, c := range a.triageState.Classifications {
			if c.Suggestion.Open() && c.Suggestion.Action != config.TriageActKeep {
				fallbackIDs = append(fallbackIDs, id)
			}
		}
	}
	go func() {
		var st triage.State
		stOK := false
		if store != nil {
			if s, err := store.Load(); err == nil {
				st, stOK = s, true
			}
		}
		ids := fallbackIDs
		if stOK {
			ids = nil
			for id, c := range st.Classifications {
				if c.Suggestion.Open() && c.Suggestion.Action != config.TriageActKeep {
					ids = append(ids, id)
				}
			}
		}
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		present, perr := bc.SuggestionPresence(c, ids)
		runs, _ := bc.TriageRuns(c)
		cancel()
		a.emitUpdate(func() {
			if seq != tr.seq {
				return
			}
			tr.loading = false
			if stOK {
				a.triageState = st
				a.barSummary = triage.ComputeBarSummary(st)
			}
			if perr != nil {
				tr.err = a.errText(perr)
			} else {
				tr.present = present
			}
			tr.runs = runs
			if stOK {
				a.onTriageStateChanged(ctx)
			}
		})
	}()
}

// reviewGroups are the dialog's groups: suggestions whose mail is still in an inbox and still
// needs the action (a mail read meanwhile no longer needs "read").
func (a *App) reviewGroups() map[string][]triage.Classification {
	groups := map[string][]triage.Classification{}
	for _, c := range a.pendingSuggestions() {
		if a.selectedAccount != "" && c.AccountID != "" && c.AccountID != a.selectedAccount {
			continue
		}
		groups[c.Suggestion.Action] = append(groups[c.Suggestion.Action], c)
	}
	return groups
}

// acceptSuggestions applies the suggestions of ids (UI thread). If a batch is already running,
// new IDs are queued and flushed automatically right after so rapid keyboard triage works.
func (a *App) acceptSuggestions(ctx context.Context, ids []string) {
	tr := &a.triageRev
	if len(ids) == 0 {
		return
	}
	if tr.busy {
		for _, id := range ids {
			if !slices.Contains(tr.acceptQueue, id) {
				tr.acceptQueue = append(tr.acceptQueue, id)
			}
		}
		return
	}
	bc, err := a.client()
	if err != nil {
		a.toast(a.errText(err), "error")
		return
	}
	batch := append([]string(nil), ids...)
	tr.busy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 6*time.Minute)
		run, err := bc.AcceptSuggestions(c, batch)
		cancel()
		a.emitUpdate(func() {
			tr.busy = false
			if err != nil {
				a.toast(a.tr("Nicht übernommen: ", "Not applied: ")+a.errText(err), "error")
			} else if run.Applied > 0 || run.Failed > 0 {
				msg := a.trf("%d Vorschläge übernommen", "%d suggestions applied", run.Applied)
				if run.Failed > 0 {
					msg += a.trf(" · %d fehlgeschlagen", " · %d failed", run.Failed)
				}
				a.toast(msg, "success")
			}
			if len(tr.acceptQueue) > 0 {
				next := tr.acceptQueue
				tr.acceptQueue = nil
				a.acceptSuggestions(ctx, next)
				return
			}
			a.loadTriageReview(ctx)
			if err != nil || run.Applied == 0 {
				a.startRefresh(ctx)
			}
		})
	}()
}

// dismissSuggestions rejects the suggestions of ids (UI thread).
func (a *App) dismissSuggestions(ctx context.Context, ids []string) {
	if len(ids) == 0 {
		return
	}
	bc, err := a.client()
	if err != nil {
		a.toast(a.errText(err), "error")
		return
	}
	go func() {
		err := bc.DismissSuggestions(ctx, ids)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.errText(err), "error")
			}
			a.loadTriageReview(ctx)
		})
	}()
}

// undoTriageRun takes back a run (UI thread).
func (a *App) undoTriageRun(ctx context.Context, runID string) {
	tr := &a.triageRev
	if tr.busy {
		return
	}
	bc, err := a.client()
	if err != nil {
		a.toast(a.errText(err), "error")
		return
	}
	tr.busy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 6*time.Minute)
		n, err := bc.UndoTriageRun(c, runID)
		cancel()
		a.emitUpdate(func() {
			tr.busy = false
			if err != nil {
				a.toast(a.tr("Rückgängig fehlgeschlagen: ", "Undo failed: ")+a.errText(err), "error")
			} else {
				a.toast(a.trf("%d Aktionen rückgängig gemacht", "%d actions undone", n), "success")
			}
			a.loadTriageReview(ctx)
			a.startRefresh(ctx)
		})
	}()
}

// StartTriageJobNow runs the first triage job now (UI thread).
func (a *App) StartTriageJobNow(ctx context.Context) {
	if len(a.cfg.Mailbox.TriageJobs) == 0 {
		a.toast(a.tr("Noch keine KI-Triage eingerichtet (Einstellungen → KI).", "No AI triage set up yet (Settings → AI)."), "error")
		return
	}
	job := a.cfg.Mailbox.TriageJobs[0]
	provCfg := ai.SuggestProvider(a.cfg.AI, job.Provider)
	prov := provCfg.Backend
	if !a.aiGatePersist(prov, func() { a.StartTriageJobNow(ctx) }) {
		return
	}
	if !ai.ConsentGivenFor(a.cfg.AI, provCfg) {
		// The backend name looks local (e.g. the chat's Ollama), but the job's own endpoint is on
		// another machine: ask for lasting consent for that provider before the run sends mail there.
		ux := &a.direct.ux
		ux.consentOpen, ux.consentBackend = true, ai.CanonicalBackend(prov)
		ux.consentRetry = func() { a.StartTriageJobNow(ctx) }
		ux.consentPersist = true
		return
	}
	bc, err := a.client()
	if err != nil {
		a.toast(a.errText(err), "error")
		return
	}
	a.triageRev.running, a.triageRev.progress = true, triageJobProgress{}
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err := bc.StartTriageJob(c, job.ID)
		cancel()
		a.emitUpdate(func() {
			if err != nil {
				a.triageRev.running = false
				a.toast(a.tr("KI-Triage nicht gestartet: ", "AI triage not started: ")+a.errText(err), "error")
				return
			}
			a.toast(a.tr("KI-Triage läuft…", "AI triage running…"), "success")
		})
	}()
}

// handleTriageJobEvent reacts to the job events; reports whether name was one. Any goroutine.
func (a *App) handleTriageJobEvent(ctx context.Context, name string, payload json.RawMessage) bool {
	switch name {
	case "triage.job.started":
		a.emitUpdate(func() { a.triageRev.running, a.triageRev.progress = true, triageJobProgress{} })
	case "triage.job.progress":
		var p triageJobProgress
		_ = json.Unmarshal(payload, &p)
		p.Known = true
		a.emitUpdate(func() {
			if a.triageRev.running {
				a.triageRev.progress = p
			}
		})
	case "triage.job.finished":
		var run triage.Run
		_ = json.Unmarshal(payload, &run)
		a.emitUpdate(func() {
			a.triageRev.running = false
			if run.Reason != "scheduled" || run.Suggested > 0 || run.Applied > 0 || run.Error != "" {
				a.toast(a.triageRunSummary(run), map[bool]string{true: "error", false: "success"}[run.Error != "" && run.Suggested == 0])
			}
			a.startRefresh(ctx)
			if a.triageRev.open {
				a.loadTriageReview(ctx)
			}
		})
	case "triage.job.failed":
		var f struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(payload, &f)
		a.emitUpdate(func() {
			a.triageRev.running = false
			a.toast(a.tr("KI-Triage fehlgeschlagen: ", "AI triage failed: ")+a.errText(fmt.Errorf("%s", f.Error)), "error")
		})
	case "triage.job.applied", "triage.job.undone":
		a.emitUpdate(func() { a.startRefresh(ctx) })
	default:
		return false
	}
	return true
}

// triageRunSummary is one line about a run.
func (a *App) triageRunSummary(run triage.Run) string {
	var parts []string
	if run.Reason == "accept" {
		parts = append(parts, a.trf("%d übernommen", "%d applied", run.Applied))
	} else {
		parts = append(parts, a.trf("%d Mails geprüft", "%d emails checked", run.Scanned), a.trf("%d Vorschläge", "%d suggestions", run.Suggested))
		if run.Applied > 0 {
			parts = append(parts, a.trf("%d selbst erledigt", "%d done automatically", run.Applied))
		}
		if run.AICalls > 0 {
			parts = append(parts, a.trf("%d KI-Aufrufe", "%d AI calls", run.AICalls))
		}
	}
	if run.Failed > 0 {
		parts = append(parts, a.trf("%d fehlgeschlagen", "%d failed", run.Failed))
	}
	s := a.tr("KI-Triage: ", "AI triage: ") + strings.Join(parts, " · ")
	if run.Error != "" {
		s += " – " + a.triageRunError(run.Error)
	}
	return s
}

func (a *App) triageRunError(code string) string {
	switch {
	case code == "ai_consent_missing":
		return a.tr("Zustimmung für den KI-Anbieter fehlt (Einstellungen → KI)", "consent for the AI provider is missing (Settings → AI)")
	case code == "no_ai_provider":
		return a.tr("kein KI-Anbieter eingerichtet", "no AI provider set up")
	case strings.HasPrefix(code, "ai_not_ready:"):
		return a.aiSetupHint(strings.TrimPrefix(code, "ai_not_ready:"), "")
	case strings.HasPrefix(code, "ai_error: "):
		return a.tr("KI-Fehler: ", "AI error: ") + strings.TrimPrefix(code, "ai_error: ")
	}
	return code
}

// renderTriageReviewDialog is the review dialog.
func (a *App) renderTriageReviewDialog() {
	tr := &a.triageRev
	a.modal(&tr.open, func() {
		ui.Column().Key("triage-review").Style(style.Width(a.modalW(640)), style.MaxHeight(a.modalH(720)), style.Padding(16), style.Radius(12),
			style.Background(style.Palette.Surface), style.Gap(10)).Children(func() {
			groups := a.reviewGroups()
			total := 0
			for _, g := range groups {
				total += len(g)
			}
			sub := a.tr("Keine offenen Vorschläge", "No open suggestions")
			if total > 0 {
				sub = a.trf("%d offene Vorschläge", "%d open suggestions", total)
			}
			if tr.running {
				sub = a.triageProgressText()
			}
			a.modalHeader("triage-review-x", iconSparkles, a.tr("KI-Triage", "AI triage"), sub, func() {
				if tr.running || tr.loading || tr.busy {
					ui.Spinner()
				}
				if len(a.cfg.Mailbox.TriageJobs) > 0 {
					label := a.tr("Jetzt prüfen", "Check now")
					if tr.running {
						label = a.tr("Läuft…", "Running…")
					}
					b := iconLabelBtn("triage-run-now", iconRefresh, label, false, a.tr("Posteingänge jetzt durchgehen", "Go through the inboxes now"))
					if a.isPhone() {
						b.Style(style.MinHeight(44), style.Padding(8, 12))
					}
					if tr.running {
						b.Disabled(true)
					}
					b.OnClick(func() {
						if !tr.running {
							a.StartTriageJobNow(context.Background())
						}
						a.notifyUI()
					})
				}
			}, func() { tr.open = false })
			if tr.err != "" {
				ui.Text(tr.err).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
			}
			if a.readOnly {
				ui.Text(a.tr("Nur-Lesen-Modus: Vorschläge können nicht übernommen werden.", "Read-only mode: suggestions cannot be applied.")).
					Style(style.FontSize(12), style.TextColor(style.Palette.Warning))
			}
			ui.ScrollView().Key("triage-review-scroll").TrackScroll(a.scrollState("triage-review-scroll")).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					if total == 0 && !tr.loading {
						msg := a.tr("Alles erledigt – neue Vorschläge erscheinen nach dem nächsten Lauf.", "All done – new suggestions appear after the next run.")
						if tr.running {
							msg = a.tr("Die KI-Triage läuft. Die Vorschläge erscheinen hier, sobald sie fertig ist – je nach Anzahl der Mails und KI kann das ein paar Minuten dauern. Du kannst den Dialog solange schließen.",
								"AI triage is running. Suggestions appear here once it is done – depending on the number of emails and the AI this can take a few minutes. You can close this dialog meanwhile.")
						}
						if len(a.cfg.Mailbox.TriageJobs) == 0 {
							msg = a.tr("Richte die KI-Triage unter Einstellungen → KI ein.", "Set up AI triage under Settings → AI.")
						}
						ui.Text(msg).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted), style.Padding(8, 0))
					}
					for _, act := range suggestionOrder {
						if list := groups[act]; len(list) > 0 {
							a.renderSuggestionGroup(act, list)
						}
					}
					a.renderTriageRuns()
				})
			})
		})
	}, func() { tr.seq++ })
}

func (a *App) renderSuggestionGroup(action string, list []triage.Classification) {
	tr := &a.triageRev
	clr := suggestionColor(action)
	var checked []string
	for _, c := range list {
		if !tr.unchecked[c.MessageID] {
			checked = append(checked, c.MessageID)
		}
	}
	open := tr.expanded[action]
	phone := a.isPhone()
	ui.Column().Key("tg-"+action).Style(style.Width(style.Fill), style.Radius(10), style.BorderWidth(1), style.BorderColor(withAlpha(clr, 0.35)),
		style.Background(withAlpha(clr, 0.05)), style.Padding(8, 10), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			head := ui.ButtonBase().Key("tg-head-"+action).Style(style.Grow(1), style.MinWidth(160), style.Gap(8), style.Align(style.Center), style.Justify(style.Start)).Label(a.suggestionLabel(action))
			if phone {
				head.Style(style.MinHeight(44))
			}
			head.Children(func() {
				chev := iconChevronRt
				if open {
					chev = iconChevronDn
				}
				ui.Icon(chev).Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.TextMuted))
				ui.Icon(suggestionIcon(action)).Style(style.Width(15), style.Height(15), style.TextColor(clr))
				ui.Text(a.suggestionLabel(action)).Style(style.FontSize(13.5), style.FontWeight(style.Bold))
				miniTag(fmt.Sprint(len(list)), clr, withAlpha(clr, 0.16))
			})
			head.OnClick(func() {
				tr.expanded[action] = !open
				a.notifyUI()
			})
			if !a.readOnly {
				label := a.tr("Übernehmen", "Apply")
				if len(checked) != len(list) {
					label = a.trf("%d übernehmen", "Apply %d", len(checked))
				}
				ok := ui.PrimaryButton(label).Key("tg-ok-" + action)
				if phone {
					ok.Style(style.MinHeight(44), style.Padding(8, 12))
				}
				if tr.busy || len(checked) == 0 {
					ok.Disabled(true)
				}
				ok.OnClick(func() {
					if !a.confirmBulkTriageApply(action, checked) {
						a.notifyUI()
						return
					}
					a.acceptSuggestions(context.Background(), checked)
					a.notifyUI()
				})
			}
			no := ui.Button(a.tr("Verwerfen", "Dismiss")).Key("tg-no-" + action)
			if phone {
				no.Style(style.MinHeight(44), style.Padding(8, 12))
			}
			if len(checked) == 0 {
				no.Disabled(true)
			}
			no.OnClick(func() {
				a.dismissSuggestions(context.Background(), checked)
				a.notifyUI()
			})
		})
		if !open {
			return
		}
		for _, c := range list {
			a.renderSuggestionRow(c)
		}
	})
}

func (a *App) renderSuggestionRow(c triage.Classification) {
	tr := &a.triageRev
	sg := c.Suggestion
	id := c.MessageID
	on := !tr.unchecked[id]
	phone := a.isPhone()
	ui.Row().Key("ts-"+id).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Padding(4, 0)).Children(func() {
		box := ui.ButtonBase().Key("ts-chk-"+id).Style(style.Padding(4), style.NoShrink(true)).Label(a.tr("Auswählen", "Select"))
		if phone {
			box.Style(style.MinWidth(44), style.MinHeight(44), style.Align(style.Center), style.Justify(style.Center))
		}
		box.Children(func() {
			if on {
				ui.Icon(iconCheck).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.Accent))
			} else {
				ui.Column().Style(style.Width(14), style.Height(14), style.Radius(3), style.BorderWidth(1), style.BorderColor(style.Palette.TextMuted))
			}
		})
		box.OnClick(func() {
			tr.unchecked[id] = on
			a.notifyUI()
		})
		body := ui.ButtonBase().Key("ts-open-"+id).Style(style.Grow(1), style.MinWidth(0), style.Gap(2), style.Justify(style.Start)).Label(c.Subject)
		if phone {
			body.Style(style.MinHeight(44))
		}
		body.Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Text(shortSender(c.From)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
					if sg.Protected != "" {
						miniTag(a.protectedLabel(sg.Protected), style.Palette.Warning, withAlpha(style.Palette.Warning, 0.14))
					}
					ui.Text(fmt.Sprintf("%d %%", int(sg.Confidence*100+0.5))).Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				})
				subj := c.Subject
				if subj == "" {
					subj = a.tr("(Kein Betreff)", "(No Subject)")
				}
				ui.Text(subj).Style(style.FontSize(13), style.SingleLine(true), style.Width(style.Fill), style.MinWidth(0))
				why := sg.Reason
				if sg.Action == config.TriageActSnooze && sg.SnoozeUntil != "" {
					if t, err := time.Parse(time.RFC3339, sg.SnoozeUntil); err == nil {
						why = strings.TrimSpace(formatSnoozeWake(t.Unix(), a.uiLang()) + " · " + why)
					}
				}
				if sg.Decision == triage.DecisionFailed && sg.Error != "" {
					why = a.tr("Fehlgeschlagen: ", "Failed: ") + sg.Error
				}
				if why != "" {
					ui.Text(why).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Width(style.Fill), style.MinWidth(0))
				}
			})
		})
		body.OnClick(func() {
			tr.open = false
			a.SelectMessage(context.Background(), id)
			a.notifyUI()
		})
	})
}

func (a *App) renderTriageRuns() {
	tr := &a.triageRev
	if len(tr.runs) == 0 {
		return
	}
	ui.Text(a.tr("Letzte Läufe", "Recent runs")).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.Padding(8, 0, 0, 0))
	for i, run := range tr.runs {
		if i >= 8 {
			break
		}
		ui.Row().Key("tr-run-"+run.ID).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Padding(2, 0)).Children(func() {
			when := formatRelTimeLang(run.StartedAt, a.uiLang())
			kind := a.tr("Lauf", "Run")
			switch run.Reason {
			case "accept":
				kind = a.tr("Übernommen", "Applied")
			case "scheduled":
				kind = a.tr("Geplant", "Scheduled")
			case "manual":
				kind = a.tr("Manuell", "Manual")
			}
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
				ui.Text(when+" · "+kind).Style(style.FontSize(12), style.SingleLine(true))
				ui.Text(strings.TrimPrefix(a.triageRunSummary(run), a.tr("KI-Triage: ", "AI triage: "))).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.MaxLines(2))
			})
			if run.Undone {
				miniTag(a.tr("Rückgängig gemacht", "Undone"), style.Palette.TextMuted, withAlpha(style.Palette.TextMuted, 0.14))
			} else if run.Applied > 0 && !a.readOnly {
				b := iconLabelBtn("tr-undo-"+run.ID, iconUndo, a.tr("Rückgängig", "Undo"), false, a.tr("Alle Aktionen dieses Laufs zurücknehmen", "Take back every action of this run"))
				if a.isPhone() {
					b.Style(style.MinHeight(44), style.Padding(8, 12))
				}
				runID := run.ID
				b.OnClick(func() {
					a.undoTriageRun(context.Background(), runID)
					a.notifyUI()
				})
			}
		})
	}
}
