package nativeui

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

// The activity view lists what was done to mails in MailCove on this device, newest first,
// grouped by day: read, flagged, moved, deleted, sent, answered invitations – and by whom (the
// user, a filter rule, an automation, an agent over MCP). An entry opens its mail wherever it
// is now; a move can be undone from here.

const activityPageSize = 200

// activityFilter is one chip: the kinds of entries it shows.
type activityFilter struct {
	key   string
	de    string
	en    string
	kinds []string
}

var activityFilters = []activityFilter{
	{"trash", "Gelöscht", "Deleted", []string{mailengine.ActivityTrash, mailengine.ActivityDelete}},
	{"move", "Verschoben", "Moved", []string{mailengine.ActivityMove, mailengine.ActivityArchive, mailengine.ActivitySpam, mailengine.ActivityRestore}},
	{"send", "Gesendet", "Sent", []string{mailengine.ActivitySend, mailengine.ActivitySchedule, mailengine.ActivityDraft}},
	{"flag", "Stern", "Starred", []string{mailengine.ActivityFlag, mailengine.ActivityUnflag}},
	{"rsvp", "Termine", "Invitations", []string{mailengine.ActivityRSVP}},
	{"read", "Gelesen", "Read", []string{mailengine.ActivityRead, mailengine.ActivityUnread, mailengine.ActivityReadAll, mailengine.ActivityMCPRead}},
}

type activityUI struct {
	loaded    bool
	loading   bool
	seq       int
	list      []mailengine.ActivityEntry
	more      bool
	err       string
	off       map[string]bool // chips switched off; "read" starts off as it is the busiest
	search    string
	lastQuery string
	expanded  map[string]bool // batches shown entry by entry
	// triageOnly shows only what scheduled AI triage did (and the suggestions accepted from it).
	triageOnly bool
	// mcpOnly shows only reads, attachment accesses, drafts and writes performed by MCP agents.
	mcpOnly   bool
	busyID    int64
	undoneIDs map[int64]bool
}

func (a *App) activityKinds() []string {
	ac := &a.activity
	if ac.off == nil {
		ac.off = map[string]bool{"read": true}
	}
	var kinds []string
	for _, f := range activityFilters {
		if !ac.off[f.key] {
			kinds = append(kinds, f.kinds...)
		}
	}
	return kinds
}

// LoadActivity reloads the log from the newest entry; more appends the next page.
func (a *App) LoadActivity(ctx context.Context, more bool) {
	dc := a.opts.Direct
	ac := &a.activity
	if dc == nil {
		return
	}
	kinds := a.activityKinds()
	if len(kinds) == 0 {
		ac.seq++
		ac.loading = false
		ac.lastQuery = strings.TrimSpace(ac.search)
		ac.list, ac.more, ac.loaded = nil, false, true
		return
	}
	q := mailengine.ActivityQuery{Kinds: kinds, Search: strings.TrimSpace(ac.search), Limit: activityPageSize}
	switch {
	case ac.mcpOnly:
		q.Source = mailengine.ActivityByMCP
	case ac.triageOnly:
		q.Source = mailengine.ActivityByTriage
	}
	if more && len(ac.list) > 0 {
		q.Before = ac.list[len(ac.list)-1].ID
	}
	ac.lastQuery = q.Search
	ac.loading = true
	ac.seq++
	seq := ac.seq
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		list, err := dc.ListActivity(c, q)
		a.emitUpdate(func() {
			ac := &a.activity
			if seq != ac.seq {
				return
			}
			ac.loading, ac.loaded = false, true
			if err != nil {
				ac.err = err.Error()
				return
			}
			ac.err = ""
			if more {
				ac.list = append(ac.list, list...)
			} else {
				ac.list = list
			}
			ac.more = len(list) == activityPageSize
		})
	}()
}

// OpenMCPActivity jumps straight to the Activity view pre-filtered to MCP agent activity.
// If Settings has unsaved edits, it prompts via requestCloseSettings instead of discarding them.
func (a *App) OpenMCPActivity(ctx context.Context) {
	if a.settings.open && a.settingsDirty() {
		a.requestCloseSettings()
		a.notifyUI()
		return
	}
	ac := &a.activity
	a.activityKinds() // ensures ac.off is initialized
	ac.mcpOnly = true
	ac.triageOnly = false
	ac.off["read"] = false // show MCP reads, attachment reads/saves, and mark-read actions
	a.stopLANQRSession()
	a.settings.open = false
	a.direct.ux.settingsConfirmOpen = false
	if a.isPhone() {
		a.phoneOpenView("activity")
	} else {
		a.setNav("activity")
		a.LoadActivity(ctx, false)
	}
	a.notifyUI()
}

// openActivityMail shows the mail of an entry in its current folder.
func (a *App) openActivityMail(ctx context.Context, e mailengine.ActivityEntry) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		m, ok := dc.LocateActivityMessage(c, e)
		a.emitUpdate(func() {
			if !ok {
				a.toast(a.tr("Die Mail ist nicht mehr vorhanden (endgültig gelöscht oder noch nicht synchronisiert).", "The mail is no longer there (deleted for good or not synced yet)."), "info")
				return
			}
			a.clearSearch()
			a.phone.search = false
			if a.selectedAccount != "" && m.AccountID != "" && a.selectedAccount != m.AccountID {
				a.selectedAccount = ""
			}
			a.setNav("folder:" + m.FolderID)
			a.startMessageLoad(context.Background())
			a.SelectMessage(context.Background(), m.ID)
			if a.isPhone() {
				a.phoneShowRoutes(phoneRouteList, phoneRouteMail)
			}
		})
	}()
}

// activityUndoable reports whether the move of e can be undone: the mail went from one folder
// to another and is known by its Message-ID.
func activityUndoable(e mailengine.ActivityEntry) bool {
	switch e.Kind {
	case mailengine.ActivityMove, mailengine.ActivityArchive, mailengine.ActivityTrash, mailengine.ActivitySpam:
		return e.MessageID != "" && e.Folder != "" && e.Target != "" && !strings.EqualFold(e.Folder, e.Target)
	}
	return false
}

func (a *App) undoActivity(ctx context.Context, e mailengine.ActivityEntry) {
	bc, err := a.client()
	if err != nil || a.activity.busyID != 0 {
		return
	}
	a.activity.busyID = e.ID
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		res, err := bc.UndoMove(c, backend.UndoMoveRequest{Items: []backend.UndoMoveItem{{
			AccountID: e.AccountID, MessageID: e.MessageID, FromFolderPath: e.Folder, ToFolderPath: e.Target,
		}}})
		a.emitUpdate(func() {
			a.activity.busyID = 0
			switch {
			case err != nil:
				a.toast(a.tr("Rückgängig fehlgeschlagen: ", "Undo failed: ")+a.errText(err), "error")
			case res.Restored == 0:
				a.toast(a.trf("Die Mail liegt nicht mehr in „%s“.", "The mail is no longer in “%s”.", e.Target), "info")
			default:
				if a.activity.undoneIDs == nil {
					a.activity.undoneIDs = map[int64]bool{}
				}
				a.activity.undoneIDs[e.ID] = true
				a.toast(a.trf("Zurück nach „%s“ verschoben", "Moved back to “%s”", e.Folder), "success")
			}
			a.LoadActivity(context.Background(), false)
		})
	}()
}

// activityVerb is what an entry says was done.
func (a *App) activityVerb(e mailengine.ActivityEntry) (string, *ui.SVG) {
	switch e.Kind {
	case mailengine.ActivityRead:
		return a.tr("Gelesen", "Read"), iconMailOpen
	case mailengine.ActivityUnread:
		return a.tr("Als ungelesen markiert", "Marked unread"), iconMailUnread
	case mailengine.ActivityReadAll:
		return a.trf("%d als gelesen markiert", "%d marked read", e.Count), iconMailOpen
	case mailengine.ActivityFlag:
		return a.tr("Stern gesetzt", "Starred"), iconStarFilled
	case mailengine.ActivityUnflag:
		return a.tr("Stern entfernt", "Unstarred"), iconStar
	case mailengine.ActivityMove:
		return a.tr("Verschoben", "Moved"), iconFolderInput
	case mailengine.ActivityArchive:
		return a.tr("Archiviert", "Archived"), iconArchive
	case mailengine.ActivityTrash:
		return a.tr("In den Papierkorb", "Moved to trash"), iconTrash
	case mailengine.ActivityDelete:
		return a.tr("Endgültig gelöscht", "Deleted for good"), iconTrash
	case mailengine.ActivitySpam:
		return a.tr("Als Spam markiert", "Marked as spam"), iconSpam
	case mailengine.ActivityRestore:
		return a.tr("Zurückgeholt", "Restored"), iconUndo
	case mailengine.ActivitySend:
		if e.Target == "outbox" {
			return a.tr("Gesendet (Postausgang)", "Sent (outbox)"), iconSend
		}
		return a.tr("Gesendet", "Sent"), iconSend
	case mailengine.ActivitySchedule:
		return a.tr("Senden geplant", "Send scheduled"), iconSend
	case mailengine.ActivityDraft:
		return a.tr("Entwurf erstellt", "Draft created"), iconPen
	case mailengine.ActivityMCPRead:
		switch e.SourceName {
		case "get_thread":
			if e.Count > 1 {
				return a.trf("Thread gelesen (%d Mails)", "Read thread (%d emails)", e.Count), iconMailOpen
			}
			return a.tr("Thread gelesen", "Read thread"), iconMailOpen
		case "get_attachment":
			return a.tr("Anhang gelesen", "Read attachment"), iconPaperclip
		case "save_attachment":
			return a.tr("Anhang gespeichert", "Saved attachment"), iconDownload
		default:
			return a.tr("Mail gelesen", "Read email"), iconMailOpen
		}
	case mailengine.ActivityRSVP:
		switch e.Target {
		case "accepted":
			return a.tr("Termin zugesagt", "Invitation accepted"), iconCal
		case "declined":
			return a.tr("Termin abgesagt", "Invitation declined"), iconCal
		}
		return a.tr("Termin vorläufig zugesagt", "Invitation tentatively accepted"), iconCal
	}
	return e.Kind, iconMail
}

func (a *App) activitySourceLabel(e mailengine.ActivityEntry) string {
	switch e.Source {
	case mailengine.ActivityByRule:
		if e.SourceName != "" {
			return a.tr("Regel: ", "Rule: ") + e.SourceName
		}
		return a.tr("Regel", "Rule")
	case mailengine.ActivityByMCP:
		return a.tr("Agent (MCP)", "Agent (MCP)")
	case mailengine.ActivityByAuto:
		return a.tr("Automatik", "Automation")
	case mailengine.ActivityByTriage:
		if e.SourceName != "" {
			return a.tr("KI-Triage: ", "AI triage: ") + e.SourceName
		}
		return a.tr("KI-Triage", "AI triage")
	}
	return ""
}

func (a *App) activityDayLabel(t time.Time) string {
	y, m, d := t.Date()
	sameDay := func(o time.Time) bool { oy, om, od := o.Date(); return oy == y && om == m && od == d }
	switch now := clockNow(); {
	case sameDay(now):
		return a.tr("Heute", "Today")
	case sameDay(now.AddDate(0, 0, -1)):
		return a.tr("Gestern", "Yesterday")
	}
	wd := weekdayShortDE
	if a.uiLang() == "en" {
		wd = weekdayShortEN
	}
	return fmt.Sprintf("%s %02d.%02d.%d", wd[(int(t.Weekday())+6)%7], d, int(m), y)
}

// activityRows groups entries of one batch action into one row, unless it is expanded.
func activityRows(list []mailengine.ActivityEntry, expanded map[string]bool) [][]mailengine.ActivityEntry {
	var rows [][]mailengine.ActivityEntry
	for _, e := range list {
		if n := len(rows); n > 0 && e.Batch != "" && !expanded[e.Batch] {
			last := rows[n-1]
			if last[0].Batch == e.Batch && last[0].Kind == e.Kind {
				rows[n-1] = append(last, e)
				continue
			}
		}
		rows = append(rows, []mailengine.ActivityEntry{e})
	}
	return rows
}

func (a *App) renderActivityWorkspace() {
	ac := &a.activity
	if !ac.loaded && !ac.loading {
		a.LoadActivity(context.Background(), false)
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(10, 14), s.Gap(8), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Wrap(true), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Width(28), s.Height(28), s.Radius(8), s.Background(withAlpha(s.Palette.Accent, 0.14)), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					ui.Icon(iconActivity).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Accent))
				})
				ui.Text(a.tr("Aktivität", "Activity")).Style(s.FontSize(15), s.FontWeight(s.Bold), s.Grow(1))
				sf := a.searchField(&ac.search, func(v string) {
					if strings.TrimSpace(v) != ac.lastQuery {
						a.LoadActivity(context.Background(), false)
					}
				}).Placeholder(a.tr("Betreff, Absender, Regel…", "Subject, sender, rule…"))
				sf.Key("act-search").Style(s.Width(260))
				sf.OnSubmit(func() {
					a.LoadActivity(context.Background(), false)
				})
				iconBtn("act-refresh", iconRefresh, a.tr("Aktualisieren", "Refresh"), s.Color{}, false).OnClick(func() {
					a.LoadActivity(context.Background(), false)
				})
			})
			// What the log covers, so nobody looks here for what happened elsewhere.
			ui.Row().Key("act-scope").Style(s.Width(s.Fill), s.Gap(8), s.Padding(6, 10), s.Radius(6), s.Align(s.Center), s.Background(s.Palette.
				Surface), s.BorderWidth(1), s.BorderColor(s.Palette.
				Border)).Children(func() {
				ui.Icon(iconHelp).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
				ui.Text(a.tr(
					"Zeigt nur die Mail-Aktivitäten in MailCove auf diesem Gerät. Was in anderen Mail-Programmen, im Webmail oder auf anderen Geräten passiert, erscheint hier nicht. Einträge werden nach 90 Tagen gelöscht.",
					"Shows only the mail activity in MailCove on this device. What happens in other mail apps, webmail or on other devices does not appear here. Entries are deleted after 90 days.",
				)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
				a.activityKinds() // makes sure the defaults are set
				for _, f := range activityFilters {
					on := !ac.off[f.key]
					bg, fg, border := s.Palette.Surface, s.Palette.TextMuted, s.Palette.Border
					if on {
						bg, fg, border = withAlpha(s.Palette.Accent, 0.16), s.Palette.Accent, withAlpha(s.Palette.Accent, 0.5)
					}
					lbl := a.tr(f.de, f.en)
					if on {
						lbl = "✓ " + lbl
					}
					chip := ui.Button(lbl).Key("act-chip-"+f.key).Style(s.Radius(999), s.Background(bg), s.BorderWidth(1), s.BorderColor(border), s.TextColor(fg)).Style(tapStyle(s.Padding(3, 10))...)
					chip.OnClick(func() {
						defer a.notifyUI() // the chip flips now, not only once the reload returns
						ac.off[f.key] = on
						a.LoadActivity(context.Background(), false)
					})
				}
				// Only what the AI triage did: to check its work.
				bg, fg, border := s.Palette.Surface, s.Palette.TextMuted, s.Palette.Border
				lbl := a.tr("Nur KI-Triage", "AI triage only")
				if ac.triageOnly {
					bg, fg, border = withAlpha(s.Palette.Warning, 0.16), s.Palette.Warning, withAlpha(s.Palette.Warning, 0.5)
					lbl = "✓ " + lbl
				}
				tchip := ui.Button(lbl).Key("act-chip-triage").Style(s.Radius(999), s.Background(bg), s.BorderWidth(1), s.BorderColor(border), s.TextColor(fg)).Style(tapStyle(s.Padding(3, 10))...)
				tchip.OnClick(func() {
					defer a.notifyUI()
					ac.triageOnly = !ac.triageOnly
					if ac.triageOnly {
						ac.mcpOnly = false
						if ac.off != nil {
							ac.off["read"] = false // the job mostly marks mails read
						}
					}
					a.LoadActivity(context.Background(), false)
				})
				// Only what MCP agents read or changed: audit & undo in one place.
				mbg, mfg, mborder := s.Palette.Surface, s.Palette.TextMuted, s.Palette.Border
				mlbl := a.tr("Nur MCP-Agenten", "MCP agents only")
				if ac.mcpOnly {
					mbg, mfg, mborder = withAlpha(s.Palette.Accent, 0.16), s.Palette.Accent, withAlpha(s.Palette.Accent, 0.5)
					mlbl = "✓ " + mlbl
				}
				mchip := ui.Button(mlbl).Key("act-chip-mcp").Style(s.Radius(999), s.Background(mbg), s.BorderWidth(1), s.BorderColor(mborder), s.TextColor(mfg)).Style(tapStyle(s.Padding(3, 10))...)
				mchip.OnClick(func() {
					defer a.notifyUI()
					ac.mcpOnly = !ac.mcpOnly
					if ac.mcpOnly {
						ac.triageOnly = false
						if ac.off != nil {
							ac.off["read"] = false // include MCP read/attachment events & mark-read actions
						}
					}
					a.LoadActivity(context.Background(), false)
				})
			})
		})

		if ac.err != "" {
			ui.Text(ac.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.Padding(10, 14))
		}
		if ac.loaded && len(ac.list) == 0 {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(28), s.Gap(8)).Children(func() {
				ui.Icon(iconActivity).Style(s.Width(28), s.Height(28), s.TextColor(s.Palette.TextMuted))
				ui.Text(a.tr("Noch keine Aktivität", "No activity yet")).Style(s.FontSize(14), s.FontWeight(s.Bold))
				ui.Text(a.tr("Sobald du hier Mails liest, verschiebst, löschst oder sendest, erscheint es in dieser Liste.", "Once you read, move, delete or send mails here, it shows up in this list.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			return
		}

		ui.ScrollView().Key("act-scroll").TrackScroll(ensureScroll(&a.widgets.activityScroll)).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(4, 14, 14, 14)).Children(func() {
				day := ""
				for i, row := range activityRows(ac.list, ac.expanded) {
					e := row[0]
					if d := a.activityDayLabel(e.At); d != day {
						day = d
						ui.Text(d).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Padding(12, 0, 4, 0))
					}
					a.renderActivityRow(i, row)
				}
				if ac.more {
					ui.Row().Style(s.Width(s.Fill), s.Padding(10, 0)).Children(func() {
						ui.Spacer()
						ui.Button(a.tr("Ältere laden", "Load older")).Key("act-more").OnClick(func() {
							if !ac.loading {
								a.LoadActivity(context.Background(), true)
							}
						})
						ui.Spacer()
					})
				}
			})
		})
	})
}

func (a *App) renderActivityRow(i int, row []mailengine.ActivityEntry) {
	ac := &a.activity
	e := row[0]
	verb, icon := a.activityVerb(e)
	clr := s.Palette.TextMuted
	switch e.Kind {
	case mailengine.ActivityTrash, mailengine.ActivityDelete, mailengine.ActivitySpam:
		clr = s.Palette.Danger
	case mailengine.ActivitySend, mailengine.ActivitySchedule:
		clr = s.Palette.Success
	case mailengine.ActivityFlag:
		clr = s.Palette.Warning
	case mailengine.ActivityMove, mailengine.ActivityArchive, mailengine.ActivityRestore, mailengine.ActivityDraft, mailengine.ActivityMCPRead:
		clr = s.Palette.Accent
	}
	subject := strings.TrimSpace(e.Subject)
	if subject == "" && e.Kind != mailengine.ActivityReadAll {
		subject = a.tr("(ohne Betreff)", "(no subject)")
	}
	if len(row) > 1 {
		verb = a.trf("%s · %d Mails", "%s · %d mails", verb, len(row))
		subject = a.trf("%s und %d weitere", "%s and %d more", subject, len(row)-1)
	}
	ui.Row().Key(fmt.Sprintf("act-row-%d", e.ID)).Style(s.Width(s.Fill), s.Gap(10), s.Padding(7, 8), s.Align(s.Center), s.BorderColor(withAlpha(s.Palette.
		Border, 0.6)), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Text(e.At.Format("15:04")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Width(40), s.NoShrink(true))
		ui.Icon(icon).Style(s.Width(15), s.Height(15), s.TextColor(clr), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(verb).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(clr), s.SingleLine(true), s.NoShrink(true))
				if subject != "" {
					ui.Text(subject).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				} else {
					ui.Spacer()
				}
				if src := a.activitySourceLabel(e); src != "" {
					miniTag(src, s.Palette.Accent, withAlpha(s.Palette.Accent, 0.14))
				}
			})
			var meta []string
			if p := strings.TrimSpace(e.Peer); p != "" && len(row) == 1 {
				if e.Kind == mailengine.ActivitySend || e.Kind == mailengine.ActivitySchedule || e.Kind == mailengine.ActivityDraft {
					p = a.tr("an ", "to ") + p
				}
				meta = append(meta, p)
			}
			switch {
			case e.Kind == mailengine.ActivitySchedule && e.Target != "":
				if when, err := time.Parse(time.RFC3339, e.Target); err == nil {
					meta = append(meta, a.tr("für ", "for ")+when.Local().Format("02.01. 15:04"))
				}
			case e.Kind == mailengine.ActivityMCPRead && e.Target != "":
				if e.Folder != "" {
					meta = append(meta, cleanFolderPath(e.Folder))
				}
				meta = append(meta, e.Target)
			case e.Folder != "" && e.Target != "" && e.Kind != mailengine.ActivityRSVP && e.Kind != mailengine.ActivitySend && e.Kind != mailengine.ActivityDraft:
				meta = append(meta, cleanFolderPath(e.Folder)+" → "+cleanFolderPath(e.Target))
			case e.Folder != "":
				meta = append(meta, cleanFolderPath(e.Folder))
			}
			if acc := a.accountDisplayName(e.AccountID); acc != "" && len(a.accounts) > 1 {
				meta = append(meta, acc)
			}
			if len(meta) > 0 {
				ui.Text(strings.Join(meta, " · ")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			}
		})
		if len(row) > 1 {
			ui.Button(a.tr("Einzeln zeigen", "Show each")).Key(fmt.Sprintf("act-exp-%d", e.ID)).Style(s.Padding(2, 8)).OnClick(func() {
				if ac.expanded == nil {
					ac.expanded = map[string]bool{}
				}
				ac.expanded[e.Batch] = true
				a.notifyUI()
			})
			return
		}
		if activityUndoable(e) && !a.readOnly {
			undone := ac.undoneIDs[e.ID]
			b := iconLabelBtn(fmt.Sprintf("act-undo-%d", e.ID), iconUndo, a.tr("Rückgängig", "Undo"), false,
				a.trf("Zurück nach „%s“ verschieben", "Move back to “%s”", cleanFolderPath(e.Folder)))
			if ac.busyID != 0 || undone {
				b.Disabled(true)
			}
			b.OnClick(func() {
				defer a.notifyUI()
				if ac.busyID == 0 && !undone {
					a.undoActivity(context.Background(), e)
				}
			})
		}
		if e.MessageID != "" || e.LocalID != "" {
			iconLabelBtn(fmt.Sprintf("act-open-%d", e.ID), iconExternal, a.tr("Öffnen", "Open"), false, a.tr("Mail dort öffnen, wo sie jetzt liegt", "Open the mail where it is now")).OnClick(func() {
				a.openActivityMail(context.Background(), e)
			})
		}
	})
}
