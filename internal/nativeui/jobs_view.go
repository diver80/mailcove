package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/archive"
	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/jobs"
)

// Triage scans and archive runs run in the host (internal/jobs); the app starts them through the
// bridge and follows them through events.

// archiveUI is the state of the "Archive & cleanup" dialog.
type archiveUI struct {
	open           bool
	account        string // label in accountLabels
	accountLabels  []string
	accountByLabel map[string]string
	scope          int    // 0: inbox, 1: one folder (folder), 2: all folders
	folder         string // folder path for scope 1
	includeSub     bool
	maxMessages    string
	olderThanDays  string
	onlyRead       bool
	excludeStarred bool
	mode           int    // index into archiveModes, derived from modeLabel
	modeLabel      string // the Select's value
	skipTrash      bool
	confirm        bool

	stats       *archive.ArchiveStats
	preview     *jobs.ArchivePreview
	previewBusy bool
	running     bool
	runID       string
	done, total int
	report      *jobs.ArchiveReport
	err         string
}

// archiveModes are the dialog's choices, in the order of archiveModeLabels.
var archiveModes = []string{jobs.ModeSimulate, jobs.ModeExportOnly, jobs.ModeExportAndDelete}

func (a *App) archiveModeLabels() []string {
	return []string{
		a.tr("Simulieren", "Simulate"),
		a.tr("Nur Backup (.eml)", "Backup only (.eml)"),
		a.tr("Backup + beim Anbieter löschen", "Backup + delete at provider"),
	}
}

func (a *App) selectedArchiveMode() string {
	if a.arch.modeLabel != "" {
		for i, lbl := range a.archiveModeLabels() {
			if lbl == a.arch.modeLabel && i < len(archiveModes) {
				a.arch.mode = i
				return archiveModes[i]
			}
		}
	}
	return archiveModes[min(max(a.arch.mode, 0), len(archiveModes)-1)]
}

// StartTriageScan starts a scan of all triage inboxes in the host (UI thread).
func (a *App) StartTriageScan(ctx context.Context) {
	bc, err := a.client()
	if err != nil {
		a.toast(a.tr("Mail-Dienst ist nicht verbunden", "Mail engine is not connected"), "error")
		return
	}
	a.scanRunning = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, err := bc.StartScan(c, "")
		a.emitUpdate(func() {
			if err != nil {
				a.scanRunning = false
				a.toast(a.tr("Scan nicht gestartet: ", "Scan not started: ")+a.errText(err), "error")
				return
			}
			a.toast(a.tr("Triage-Scan läuft…", "Triage scan running…"), "success")
		})
	}()
}

// scanReportText summarizes a finished scan for a toast.
func (a *App) scanReportText(rep jobs.ScanReport) string {
	msg := a.trf("Triage-Scan fertig: %d Mails eingeordnet", "Triage scan done: %d emails sorted", rep.Classified)
	if rep.Encrypted > 0 {
		msg += a.trf(" (%d verschlüsselt, nur nach Absender und Betreff)", " (%d encrypted, by sender and subject only)", rep.Encrypted)
	}
	if rep.ClassifyErrors > 0 && rep.ClassifyError != "" {
		msg += a.tr(" – KI-Fehler: ", " – AI error: ") + rep.ClassifyError
	}
	return msg
}

// handleJobEvent reacts to scan and archive events; reports whether name was one. Any goroutine.
func (a *App) handleJobEvent(ctx context.Context, name string, payload json.RawMessage) bool {
	switch name {
	case "triage.scan.started":
		a.emitUpdate(func() { a.scanRunning = true })
	case "triage.scan.finished":
		var rep jobs.ScanReport
		_ = json.Unmarshal(payload, &rep)
		a.emitUpdate(func() {
			a.scanRunning = false
			// Scans on new mail run quietly; a manual scan reports.
			if rep.Reason != "new_mail" {
				a.toast(a.scanReportText(rep), "success")
			}
			a.startRefresh(ctx)
		})
	case "triage.scan.failed":
		var f struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(payload, &f)
		a.emitUpdate(func() {
			a.scanRunning = false
			a.toast(a.tr("Triage-Scan fehlgeschlagen: ", "Triage scan failed: ")+a.errText(fmt.Errorf("%s", f.Error)), "error")
		})
	case "archive.progress":
		var p struct {
			RunID string `json:"runId"`
			Done  int    `json:"done"`
			Total int    `json:"total"`
		}
		_ = json.Unmarshal(payload, &p)
		a.emitUpdate(func() {
			if p.RunID == a.arch.runID {
				a.arch.done, a.arch.total = p.Done, p.Total
			}
		})
	case "archive.finished":
		var rep jobs.ArchiveReport
		_ = json.Unmarshal(payload, &rep)
		a.emitUpdate(func() {
			if rep.RunID != a.arch.runID {
				return
			}
			a.arch.running = false
			a.arch.report = &rep
			a.toast(a.archiveReportText(rep), "success")
			a.loadArchiveStats(ctx)
			if rep.Deleted > 0 {
				a.msgReload.trigger(func() { a.LoadMessages(ctx) })
			}
		})
	case "archive.failed":
		var f struct {
			RunID string `json:"runId"`
			Error string `json:"error"`
		}
		_ = json.Unmarshal(payload, &f)
		a.emitUpdate(func() {
			if f.RunID != a.arch.runID {
				return
			}
			a.arch.running = false
			a.arch.err = a.errText(fmt.Errorf("%s", f.Error))
		})
	default:
		return a.handleTriageJobEvent(ctx, name, payload)
	}
	return true
}

// OpenArchiveDialog opens "Archive & cleanup" with safe defaults: simulate, read and unflagged
// mails older than a year (UI thread).
func (a *App) OpenArchiveDialog(ctx context.Context) {
	a.arch = archiveUI{open: true, olderThanDays: "365", onlyRead: true, excludeStarred: true, accountByLabel: map[string]string{},
		includeSub: true, maxMessages: strconv.Itoa(defaultArchiveMax),
		modeLabel: a.archiveModeLabels()[0]}
	for _, acc := range a.accounts {
		if !a.cfg.Mailbox.TriageIncludes(acc.ID) {
			continue
		}
		label := acc.Name
		if label == "" {
			label = acc.ID
		}
		a.arch.accountLabels = append(a.arch.accountLabels, label)
		a.arch.accountByLabel[label] = acc.ID
	}
	if len(a.arch.accountLabels) > 0 {
		a.arch.account = a.arch.accountLabels[0]
		for _, l := range a.arch.accountLabels {
			if a.arch.accountByLabel[l] == a.selectedAccount {
				a.arch.account = l
			}
		}
	}
	a.loadArchiveStats(ctx)
}

func (a *App) loadArchiveStats(ctx context.Context) {
	bc, err := a.client()
	if err != nil {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		st, err := bc.ArchiveStats(c)
		if err != nil {
			return
		}
		a.emitUpdate(func() { a.arch.stats = &st })
	}()
}

// archiveRequest builds the request from the dialog (UI thread).
func (a *App) archiveRequest() jobs.ArchiveRequest {
	days, err := strconv.Atoi(strings.TrimSpace(a.arch.olderThanDays))
	if err != nil || days < 0 {
		days = 365
	}
	maxMsgs, ok := parseBounded(a.arch.maxMessages, 1, 1000)
	if !ok {
		maxMsgs = defaultArchiveMax
	}
	onlyRead, excludeStarred := a.arch.onlyRead, a.arch.excludeStarred
	mode := a.selectedArchiveMode()
	req := jobs.ArchiveRequest{
		AccountID:      a.arch.accountByLabel[a.arch.account],
		Scope:          "inbox",
		OlderThanDays:  &days,
		OnlyRead:       &onlyRead,
		ExcludeStarred: &excludeStarred,
		MaxMessages:    maxMsgs,
		Mode:           mode,
		SkipTrash:      a.arch.skipTrash && mode == jobs.ModeExportAndDelete,
	}
	switch a.arch.scope {
	case 1:
		incSub := a.arch.includeSub
		req.Scope = "folder"
		req.FolderPath = a.arch.folder
		req.IncludeSubfolders = &incSub
	case 2:
		req.Scope = "all"
	}
	return req
}

// defaultArchiveMax matches the engine's default number of mails per archive run.
const defaultArchiveMax = 200

// archiveFolderChoices lists the folder paths of the dialog's account that an archive run can
// cover (the engine skips trash, junk and drafts anyway).
func (a *App) archiveFolderChoices() []string {
	accID := a.arch.accountByLabel[a.arch.account]
	var out []string
	for _, f := range a.folders {
		if f.AccountID != accID || f.Type == "trash" || f.Type == "junk" || f.Type == "drafts" {
			continue
		}
		out = append(out, strings.Trim(f.Path, "/"))
	}
	return out
}

// PreviewArchive lists what the dialog's settings would cover (UI thread).
func (a *App) PreviewArchive(ctx context.Context) {
	bc, err := a.client()
	if err != nil || a.arch.previewBusy {
		return
	}
	req := a.archiveRequest()
	a.arch.previewBusy = true
	a.arch.err = ""
	go func() {
		c, cancel := context.WithTimeout(ctx, backend.ArchivePreviewTimeout)
		defer cancel()
		p, err := bc.ArchivePreview(c, req)
		a.emitUpdate(func() {
			a.arch.previewBusy = false
			if err != nil {
				a.arch.err = a.errText(err)
				return
			}
			a.arch.preview = &p
		})
	}()
}

// StartArchiveRun starts the run; deleting at the provider needs a second click (UI thread).
func (a *App) StartArchiveRun(ctx context.Context) {
	bc, err := a.client()
	if err != nil || a.arch.running {
		return
	}
	req := a.archiveRequest()
	if req.Mode == jobs.ModeExportAndDelete && !a.arch.confirm {
		a.arch.confirm = true
		a.notifyUI()
		return
	}
	a.arch.confirm = false
	a.arch.running = true
	a.arch.report = nil
	a.arch.err = ""
	a.arch.done, a.arch.total = 0, 0
	a.notifyUI()
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		id, err := bc.StartArchive(c, req)
		a.emitUpdate(func() {
			if err != nil {
				a.arch.running = false
				a.arch.err = a.errText(err)
				return
			}
			a.arch.runID = id
		})
	}()
}

func (a *App) archiveReportText(rep jobs.ArchiveReport) string {
	if rep.DryRun {
		return a.trf("Simulation: %d Mails würden gesichert (%d schon im Archiv)", "Simulation: %d emails would be backed up (%d already archived)", rep.Exported, rep.SkippedDuplicates)
	}
	msg := a.trf("Archiv: %d gesichert, %d schon vorhanden", "Archive: %d backed up, %d already there", rep.Exported, rep.SkippedDuplicates)
	if rep.Deleted > 0 {
		msg += a.trf(", %d beim Anbieter gelöscht", ", %d deleted at the provider", rep.Deleted)
	}
	if len(rep.Failed) > 0 {
		msg += a.trf(", %d fehlgeschlagen", ", %d failed", len(rep.Failed))
	}
	return msg
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func (a *App) renderArchiveModal() {
	ar := &a.arch
	a.modal(&ar.open, func() {
		// TODO(mygo 1.0): .Width(a.modalW(600)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(a.modalW(600)), s.Padding(18), s.Radius(12), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(10)).Children(func() {
			a.modalHeader("ar-x", iconArchive, a.tr("Archiv & Aufräumen", "Archive & Cleanup"), "", nil, func() {
				ar.open = false
			})
			ui.Text(a.tr("Sichert alte Mails als geprüfte .eml-Dateien (SHA-256) und räumt danach auf Wunsch das Postfach auf. Verschlüsselte Mails bleiben verschlüsselt.",
				"Backs up old emails as verified .eml files (SHA-256) and then, if you want, cleans up the mailbox. Encrypted emails stay encrypted.")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
			dir := a.cfg.Mailbox.ArchiveDir
			stats := a.tr("Archiv-Ordner: ", "Archive folder: ") + dir
			if ar.stats != nil && ar.stats.Exists {
				stats += a.trf(" · %d Dateien, %s", " · %d files, %s", ar.stats.FileCount, humanBytes(ar.stats.TotalBytes))
			}
			ui.Text(stats).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(ar.accountLabels) == 0 {
				ui.Text(a.tr("Kein Konto eingerichtet. Füge zuerst unter „Einstellungen → Konten“ ein IMAP-Konto hinzu.",
					"No account configured. Add an IMAP account under “Settings → Accounts” first.")).Style(s.FontSize(12), s.TextColor(s.Palette.Warning))
				return
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
				a.selectBox(&ar.account, ar.accountLabels, func(string) {
					ar.folder = ""
				}).Key("ar-acc").Style(s.Grow(1), s.MinWidth(160))
				a.segmented(&ar.scope, a.tr("Posteingang", "Inbox"), a.tr("Ordner", "Folder"), a.tr("Alle Ordner", "All folders")).Key("ar-scope")
			})
			if ar.scope == 1 {
				folders := a.archiveFolderChoices()
				if len(folders) == 0 {
					ui.Text(a.tr("Für dieses Konto sind noch keine Ordner geladen.", "No folders loaded for this account yet.")).Style(s.FontSize(11.5), s.TextColor(s.Palette.Warning))
				} else {
					if !slices.Contains(folders, ar.folder) {
						ar.folder = folders[0]
					}
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
						a.selectBox(&ar.folder, folders).Key("ar-folder").Style(s.Grow(1), s.MinWidth(160))
						a.checkbox(&ar.includeSub, a.tr("Unterordner einbeziehen", "Include subfolders")).Key("ar-sub")
					})
				}
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
				ui.Text(a.tr("Älter als (Tage)", "Older than (days)")).Style(s.FontSize(12))
				a.textInput(&ar.olderThanDays).Key("ar-days").Style(s.Width(80))
				ui.Text(a.tr("Höchstens Mails", "At most emails")).Style(s.FontSize(12))
				a.textInput(&ar.maxMessages).Placeholder(strconv.Itoa(defaultArchiveMax)).Key("ar-max").Style(s.Width(80))
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
				a.checkbox(&ar.onlyRead, a.tr("Nur gelesene", "Read only")).Key("ar-read")
				a.checkbox(&ar.excludeStarred, a.tr("Markierte auslassen", "Skip starred")).Key("ar-star")
			})
			labels := a.archiveModeLabels()
			a.selectBox(&ar.modeLabel, labels).Key("ar-mode").Style(s.Width(s.Fill))
			ar.mode = 0
			for i, l := range labels {
				if l == ar.modeLabel {
					ar.mode = i
				}
			}
			curMode := a.selectedArchiveMode()
			if curMode != jobs.ModeExportAndDelete {
				ar.confirm = false
			}
			if curMode == jobs.ModeExportAndDelete {
				a.checkbox(&ar.skipTrash, a.tr("Endgültig löschen statt in den Papierkorb", "Delete for good instead of moving to the trash")).Key("ar-skiptrash")
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if curMode == jobs.ModeExportAndDelete && a.readOnly {
				ui.Text(a.tr("Read-Only ist aktiv: Nur Simulieren und Backup sind möglich.", "Read-only is on: only simulate and backup are possible.")).Style(s.FontSize(11.5), s.TextColor(s.Palette.Warning))
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p := ar.preview; p != nil {
				line := a.trf("%d Mails (%s) in %d Ordnern", "%d emails (%s) in %d folders", p.TotalCount, humanBytes(p.TotalBytes), p.ScannedFolders)
				if p.Truncated {
					line += a.trf(" – von %d passenden", " – of %d matching", p.TotalMatched)
				}
				ui.Text(line).Style(s.FontSize(12.5), s.FontWeight(s.Bold))
				ui.ScrollView().Key("ar-scroll").TrackScroll(a.scrollState("ar-scroll")).Style(s.Width(s.Fill), s.MaxHeight(180)).Children(func() {
					for i, cand := range p.Candidates {
						ui.Textf("%s · %s · %s", shortDate(cand.Date), truncateRunes(cand.From, 32), truncateRunes(cand.Subject, 60)).Key(fmt.Sprintf("ar-c-%d", i)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					}
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ar.running {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Spinner()
					ui.Text(a.trf("Läuft: %d von %d", "Running: %d of %d", ar.done, ar.total)).Style(s.FontSize(12))
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if rep := ar.report; rep != nil {
				ui.Text(a.archiveReportText(*rep)).Style(s.FontSize(12.5), s.TextColor(s.Palette.Success))
				for i, f := range rep.Failed {
					if i >= 5 {
						break
					}
					ui.Text(truncateRunes(f.Subject, 50)+": "+f.Error).Key(fmt.Sprintf("ar-f-%d", i)).Style(s.FontSize(11.5), s.TextColor(s.Palette.Danger))
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ar.err != "" {
				ui.Text(ar.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			}

			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Spacer()
				previewLbl := a.tr("Vorschau", "Preview")
				if ar.previewBusy {
					previewLbl = a.tr("Suche…", "Searching…")
				}
				ui.Button(previewLbl).Key("ar-preview").OnClick(func() {
					if !ar.previewBusy {
						a.PreviewArchive(context.Background())
						a.notifyUI()
					}
				})
				runLbl := a.tr("Starten", "Start")
				if ar.confirm {
					runLbl = a.tr("Wirklich löschen?", "Really delete?")
				}
				if ar.running {
					runLbl = a.tr("Läuft…", "Running…")
				}
				ui.PrimaryButton(runLbl).Key("ar-run").OnClick(func() {
					if !ar.running {
						a.StartArchiveRun(context.Background())
						a.notifyUI()
					}
				})
			})
		})
	})
}

// shortDate is "2024-03-04" of an ISO date.
func shortDate(iso string) string {
	if len(iso) >= 10 {
		return iso[:10]
	}
	return iso
}
