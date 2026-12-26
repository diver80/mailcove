package nativeui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/command"
)

func (a *App) ensureCmdPalette() *command.State {
	if a.cmdPalette.Open == nil {
		a.cmdPalette = *command.NewState()
	}
	return &a.cmdPalette
}

func (a *App) cmdPaletteOpen() bool {
	return a.cmdPalette.Open != nil && a.cmdPalette.Open.Peek()
}

// OpenCommandPalette opens the searchable Cmd/Ctrl+K command palette (UI thread).
func (a *App) OpenCommandPalette() {
	a.ensureCmdPalette().Open.Set(true)
	a.notifyUI()
}

// ToggleCommandPalette toggles the Cmd/Ctrl+K command palette (UI thread).
func (a *App) ToggleCommandPalette() {
	st := a.ensureCmdPalette()
	st.Open.Set(!st.Open.Peek())
	a.notifyUI()
}

// buildCommandPaletteItems constructs the live, context-aware list of commands, views,
// accounts, folders, and appearance switches for mygo's ui/command.Palette.
func (a *App) buildCommandPaletteItems() []command.Item {
	items := make([]command.Item, 0, 48+len(a.folders)+len(a.accounts))
	seen := make(map[string]bool, 64)
	add := func(it command.Item) {
		if it.ID == "" || seen[it.ID] {
			return
		}
		seen[it.ID] = true
		items = append(items, it)
	}
	roDetail := ""
	if a.readOnly {
		roDetail = a.tr("Read-Only aktiv", "Read-only active")
	}

	// --- Core & Compose ---
	add(command.Item{
		ID:       "act:compose",
		Title:    a.tr("Neue E-Mail verfassen", "Compose new email"),
		Detail:   roDetail,
		Keywords: "new mail write compose schreiben verfassen",
		Shortcut: a.paletteKey("app.compose"),
		Disabled: a.readOnly,
	})
	add(command.Item{
		ID:       "act:search",
		Title:    a.tr("E-Mails durchsuchen", "Search emails"),
		Keywords: "find filter search suchen finden",
		Shortcut: a.paletteKey("app.search"),
	})
	add(command.Item{
		ID:       "act:copilot",
		Title:    a.tr("KI-Assistent ein-/ausblenden", "Toggle AI Assistant"),
		Keywords: "ai copilot chat assistant ki assistent",
		Shortcut: a.paletteKey("app.assistant"),
	})
	add(command.Item{
		ID:       "act:briefing",
		Title:    a.tr("Tages-Briefing (KI)", "Daily Briefing (AI)"),
		Keywords: "briefing today summary day tagesbriefing ki",
	})
	add(command.Item{
		ID:       "act:refresh",
		Title:    a.tr("Postfächer & Kalender aktualisieren", "Refresh mailboxes & calendar"),
		Keywords: "sync reload refresh aktualisieren",
		Shortcut: a.paletteKey("app.refresh"),
	})
	add(command.Item{
		ID:       "act:triage-review",
		Title:    a.tr("KI-Triage: Vorschläge prüfen", "AI triage: review suggestions"),
		Keywords: "triage vorschläge suggestions agent ki review aufräumen",
	})
	if a.cfg.Features.Triage {
		counts := a.triageViewCounts()
		for _, act := range suggestionOrder {
			if n := counts[act]; n > 0 {
				add(command.Item{
					ID:       "nav:" + triageNavPrefix + act,
					Title:    a.triageViewTitle(act),
					Detail:   fmt.Sprintf("%d", n),
					Keywords: "triage vorschläge suggestions ki ordner folder " + act + " " + strings.ToLower(a.suggestionLabel(act)),
				})
			}
		}
	}
	if a.cfg.Features.Triage || len(a.cfg.Mailbox.TriageJobs) > 0 {
		add(command.Item{
			ID:       "act:triage-run",
			Title:    a.tr("KI-Triage jetzt ausführen", "Run AI triage now"),
			Keywords: "triage agent ki jetzt run job scan sort",
		})
	}
	add(command.Item{
		ID:       "act:new-event",
		Title:    a.tr("Neuen Termin erstellen", "Create new calendar event"),
		Detail:   roDetail,
		Keywords: "calendar event meeting termin kalender",
		Disabled: a.readOnly,
	})
	if u := a.visibleUndo(); u != nil {
		add(command.Item{
			ID:       "act:undo",
			Title:    a.tr("Letzte Aktion rückgängig machen", "Undo last action"),
			Detail:   u.Label,
			Keywords: "undo revert rückgängig",
			Shortcut: a.paletteKey("app.undo"),
		})
	}

	// --- Context actions for checked emails ---
	if checkedCount := len(a.CheckedMessageIDs()); checkedCount > 0 {
		add(command.Item{
			ID:       "checked:summarize",
			Title:    a.trf("%d markierte Mails mit KI zusammenfassen", "Summarize %d marked emails with AI", checkedCount),
			Keywords: "checked selected marked summarize ai ki markierte zusammenfassen",
		})
		add(command.Item{
			ID:       "checked:clear",
			Title:    a.trf("Auswahl (%d Mails) aufheben", "Clear selection (%d emails)", checkedCount),
			Keywords: "uncheck deselect clear auswahl aufheben",
		})
		// The same keys as in the list: they act on the checked mails.
		add(command.Item{ID: "mail:archive", Title: a.trf("%d markierte Mails archivieren", "Archive %d checked emails", checkedCount), Detail: roDetail,
			Keywords: "archive archivieren checked markierte", Shortcut: a.paletteKey("mail.archive"), Disabled: a.readOnly})
		add(command.Item{ID: "mail:trash", Title: a.trf("%d markierte Mails in den Papierkorb", "Move %d checked emails to Trash", checkedCount), Detail: roDetail,
			Keywords: "delete trash löschen papierkorb checked markierte", Shortcut: a.paletteKey("mail.trash"), Disabled: a.readOnly})
		add(command.Item{ID: "mail:toggle-read", Title: a.trf("%d markierte Mails gelesen/ungelesen", "Mark %d checked emails read/unread", checkedCount), Detail: roDetail,
			Keywords: "read unread gelesen ungelesen checked markierte", Shortcut: a.paletteKey("mail.toggle-read"), Disabled: a.readOnly})
		add(command.Item{ID: "mail:toggle-star", Title: a.trf("%d markierte Mails: Stern setzen/entfernen", "Star / unstar %d checked emails", checkedCount), Detail: roDetail,
			Keywords: "star flag stern checked markierte", Shortcut: a.paletteKey("mail.star"), Disabled: a.readOnly})
		add(command.Item{ID: "mail:move", Title: a.trf("%d markierte Mails verschieben…", "Move %d checked emails…", checkedCount), Detail: roDetail,
			Keywords: "move folder verschieben ordner checked markierte", Shortcut: a.paletteKey("mail.move"), Disabled: a.readOnly})
	}

	// --- Snooze (b) for the checked or the open mail ---
	if ids, anySnoozed := a.snoozeTargets(); len(ids) > 0 {
		for i, p := range nextSnoozePresets(clockNow(), a.uiLang()) {
			it := command.Item{
				ID:       "snooze:" + p.ID,
				Title:    a.tr("Zurückstellen: ", "Snooze: ") + p.Label,
				Detail:   roDetail,
				Keywords: "snooze later remind zurückstellen später erinnern",
				Disabled: a.readOnly,
			}
			if i == 0 {
				it.Shortcut = a.paletteKey("mail.snooze")
			}
			add(it)
		}
		add(command.Item{ID: "snooze:__pick__", Title: a.tr("Zurückstellen: anderer Zeitpunkt…", "Snooze: another time…"), Detail: roDetail,
			Keywords: "snooze date time zurückstellen datum uhrzeit", Disabled: a.readOnly})
		if anySnoozed {
			add(command.Item{ID: "snooze:__clear__", Title: a.tr("Zurückstellen: aufheben", "Snooze: clear"), Detail: roDetail,
				Keywords: "unsnooze wake snooze zurückstellen aufheben", Disabled: a.readOnly})
		}
	}

	// --- Context actions for currently open email ---
	if msg := a.selectedMsg; msg != nil {
		add(command.Item{
			ID:       "mail:reply",
			Title:    a.tr("Auf Mail antworten", "Reply to email"),
			Detail:   roDetail,
			Keywords: "reply answer antworten",
			Shortcut: a.paletteKey("mail.reply"),
			Disabled: a.readOnly,
		})
		add(command.Item{
			ID:       "mail:reply-all",
			Title:    a.tr("Allen antworten", "Reply all"),
			Detail:   roDetail,
			Keywords: "reply all allen antworten",
			Shortcut: a.paletteKey("mail.reply-all"),
			Disabled: a.readOnly,
		})
		add(command.Item{
			ID:       "mail:forward",
			Title:    a.tr("Mail weiterleiten", "Forward email"),
			Detail:   roDetail,
			Keywords: "forward weiterleiten",
			Shortcut: a.paletteKey("mail.forward"),
			Disabled: a.readOnly,
		})
		add(command.Item{
			ID:       "mail:archive",
			Title:    a.tr("Mail archivieren (öffnet die nächste)", "Archive email (opens the next one)"),
			Detail:   roDetail,
			Keywords: "archive archivieren",
			Shortcut: a.paletteKey("mail.archive"),
			Disabled: a.readOnly,
		})
		add(command.Item{
			ID:       "mail:trash",
			Title:    a.tr("In Papierkorb verschieben", "Move to Trash"),
			Detail:   roDetail,
			Keywords: "delete trash löschen papierkorb",
			Shortcut: a.paletteKey("mail.trash"),
			Disabled: a.readOnly,
		})
		readTitle := a.tr("Als ungelesen markieren", "Mark as unread")
		if msg.Unread {
			readTitle = a.tr("Als gelesen markieren", "Mark as read")
		}
		add(command.Item{
			ID:       "mail:toggle-read",
			Title:    readTitle,
			Detail:   roDetail,
			Keywords: "read unread gelesen ungelesen",
			Shortcut: a.paletteKey("mail.toggle-read"),
			Disabled: a.readOnly,
		})
		starTitle := a.tr("Mit Stern markieren", "Add star")
		if msg.Flagged {
			starTitle = a.tr("Stern entfernen", "Remove star")
		}
		add(command.Item{
			ID:       "mail:toggle-star",
			Title:    starTitle,
			Detail:   roDetail,
			Keywords: "star flag favorite stern markieren",
			Shortcut: a.paletteKey("mail.star"),
			Disabled: a.readOnly,
		})
		add(command.Item{
			ID:       "mail:move",
			Title:    a.tr("In Ordner verschieben…", "Move to folder…"),
			Detail:   roDetail,
			Keywords: "move folder verschieben ordner",
			Shortcut: a.paletteKey("mail.move"),
			Disabled: a.readOnly,
		})
		add(command.Item{
			ID:       "mail:mute",
			Title:    a.muteLabel(msg.Muted),
			Detail:   roDetail,
			Keywords: "mute ignore silence stumm ignorieren",
			Shortcut: a.paletteKey("mail.mute"),
			Disabled: a.readOnly,
		})
		if a.canBlockSender(msg) {
			add(command.Item{
				ID:       "mail:block",
				Title:    a.blockLabel(msg),
				Keywords: "block sender ban absender sperren blockieren",
			})
		}
		if isMailNav(a.navID) {
			add(command.Item{
				ID:       "mail:find",
				Title:    a.tr("In dieser Mail suchen", "Find in this email"),
				Keywords: "find search text suchen finden",
				Shortcut: a.paletteKey("app.find"),
			})
		}
		add(command.Item{
			ID:       "mail:copy-rich",
			Title:    a.tr("Mail inkl. Bildern kopieren", "Copy email with images"),
			Keywords: "copy paste html wiki confluence image kopieren bilder",
		})
		add(command.Item{
			ID:       "mail:print",
			Title:    a.tr("Mail drucken", "Print email"),
			Keywords: "print pdf drucken",
			Shortcut: a.paletteKey("app.print"),
		})
		if strings.TrimSpace(msg.BodyHtml) != "" && msg.Security.Readable() && a.readerHTMLAvailable() {
			htmlTitle := a.tr("Ansicht: HTML (Original-Layout)", "View: HTML (Original layout)")
			if a.readerHTML {
				htmlTitle = a.tr("Ansicht: Formatiert (Markdown)", "View: Formatted (Markdown)")
			}
			add(command.Item{
				ID:       "mail:toggle-html-view",
				Title:    htmlTitle,
				Keywords: "html original layout webview ansicht view markdown formatiert",
			})
		}
		if a.isDirectMode() {
			add(command.Item{
				ID:       "mail:save-eml",
				Title:    a.tr("Als .eml speichern", "Save as .eml"),
				Keywords: "export eml save speichern",
			})
		}
		add(command.Item{
			ID:       "mail:web-preview",
			Title:    a.tr("Web-Vorschau ein-/ausblenden", "Toggle Web Preview"),
			Keywords: "preview browser web link vorschau",
		})
		add(command.Item{
			ID:       "mail:quick-rule",
			Title:    a.tr("Filterregel aus dieser Mail erstellen…", "Create filter rule from this email…"),
			Keywords: "rule filter regel",
			Shortcut: a.paletteKey("mail.quick-rule"),
		})
		add(command.Item{
			ID:       "mail:ai-summarize",
			Title:    a.tr("KI: Diese Mail zusammenfassen", "AI: Summarize this email"),
			Keywords: "ai summarize tldr zusammenfassen ki",
		})
		add(command.Item{
			ID:       "mail:ai-translate",
			Title:    a.tr("KI: Diese Mail übersetzen", "AI: Translate this email"),
			Keywords: "ai translate übersetzen ki",
		})
		add(command.Item{
			ID:       "mail:ai-reply",
			Title:    a.tr("KI: Antwort entwerfen", "AI: Draft reply"),
			Keywords: "ai draft reply antwort entwerfen ki",
		})
		add(command.Item{
			ID:       "mail:ai-events",
			Title:    a.tr("KI: Termin erkennen", "AI: Extract calendar event"),
			Keywords: "ai event calendar termin erkennen ki",
		})
		add(command.Item{
			ID:       "mail:ai-contacts",
			Title:    a.tr("KI: Kontakte extrahieren", "AI: Extract contacts"),
			Keywords: "ai contact address kontakt extrahieren ki",
		})
	}

	// --- Workspaces & Views ---
	navItem := func(nav, title, keywords string) {
		add(command.Item{ID: "nav:" + nav, Title: title, Keywords: keywords, Shortcut: a.paletteKey("view." + nav)})
	}
	navItem("focus", a.tr("Ansicht: Fokus (Ungelesen & ★)", "View: Focus (Unread & ★)"), "inbox focus unread fokus posteingang")
	navItem("recent", a.tr("Ansicht: Aktuelle Mails", "View: Recent Mail"), "recent all mail aktuelle")
	navItem("action", a.tr("Ansicht: Action / Warten", "View: Action / Waiting"), "action waiting followup warten")
	navItem("snoozed", a.tr("Ansicht: Zurückgestellt", "View: Snoozed"), "snooze later zurückgestellt")
	navItem("calendar", a.tr("Kalender öffnen", "Open Calendar"), "calendar schedule events kalender termine")
	navItem("contacts", a.tr("Kontakte öffnen", "Open Contacts"), "contacts addressbook kontakte adressbuch")
	navItem("activity", a.tr("Aktivität & Verlauf öffnen", "Open Activity log"), "activity history log aktivität verlauf")

	// --- Search scope (⇧⌘F cycles) ---
	add(command.Item{ID: "scope:" + fmt.Sprint(searchEverywhere), Title: a.tr("Suchen in: Überall", "Search in: Everywhere"),
		Keywords: "search scope everywhere suche bereich überall", Shortcut: a.paletteKey("app.search-scope")})
	if a.searchAccountID() != "" {
		add(command.Item{ID: "scope:" + fmt.Sprint(searchAccount), Title: a.tr("Suchen in: ", "Search in: ") + a.searchScopeName(searchAccount),
			Keywords: "search scope account suche bereich konto"})
	}
	if a.searchFolderID() != "" {
		add(command.Item{ID: "scope:" + fmt.Sprint(searchFolder), Title: a.tr("Suchen in: ", "Search in: ") + a.searchScopeName(searchFolder),
			Keywords: "search scope folder suche bereich ordner"})
	}

	// --- Calendar navigation (j/k, t, d/w/m in the calendar) ---
	if a.navID == "calendar" {
		add(command.Item{ID: "cal:today", Title: a.tr("Kalender: Heute", "Calendar: Today"), Keywords: "calendar today kalender heute", Shortcut: a.paletteKey("calendar.today")})
		add(command.Item{ID: "cal:next", Title: a.tr("Kalender: Weiter", "Calendar: Next"), Keywords: "calendar next kalender weiter", Shortcut: a.paletteKey("calendar.next")})
		add(command.Item{ID: "cal:prev", Title: a.tr("Kalender: Zurück", "Calendar: Previous"), Keywords: "calendar previous kalender zurück", Shortcut: a.paletteKey("calendar.previous")})
		add(command.Item{ID: "cal:mode:2", Title: a.tr("Kalender: Tag", "Calendar: Day"), Keywords: "calendar day kalender tag", Shortcut: a.paletteKey("calendar.day")})
		add(command.Item{ID: "cal:mode:1", Title: a.tr("Kalender: Woche", "Calendar: Week"), Keywords: "calendar week kalender woche", Shortcut: a.paletteKey("calendar.week")})
		add(command.Item{ID: "cal:mode:0", Title: a.tr("Kalender: Monat", "Calendar: Month"), Keywords: "calendar month kalender monat", Shortcut: a.paletteKey("calendar.month")})
		add(command.Item{ID: "cal:mode:3", Title: a.tr("Kalender: Agenda", "Calendar: Agenda"), Keywords: "calendar agenda list kalender liste"})
	}
	add(command.Item{ID: "act:subscriptions", Title: a.tr("Abos & Newsletter aufräumen", "Clean up subscriptions & newsletters"), Keywords: "subscriptions newsletter unsubscribe abos abmelden"})
	if a.isDirectMode() {
		add(command.Item{ID: "act:outbox", Title: a.tr("Postausgang öffnen", "Open Outbox"), Keywords: "outbox queued scheduled postausgang"})
	}
	add(command.Item{
		ID:       "act:settings",
		Title:    a.tr("Einstellungen öffnen", "Open Settings"),
		Keywords: "settings preferences config einstellungen",
		Shortcut: a.paletteKey("app.settings"),
	})
	add(command.Item{
		ID:       "act:help",
		Title:    a.tr("Tastenkürzel & Hilfe anzeigen", "Show keyboard shortcuts & help"),
		Keywords: "help shortcuts keys hilfe tastenkürzel",
		Shortcut: a.paletteKey("app.help"),
	})

	// --- Accounts ---
	if len(a.accounts) > 1 {
		add(command.Item{
			ID:       "acc:__all__",
			Title:    a.tr("Konto: Alle Konten", "Account: All Accounts"),
			Keywords: "account all alle konten",
		})
		for _, acc := range a.accounts {
			lbl := strings.TrimSpace(acc.Name)
			if lbl == "" {
				lbl = acc.ID
			}
			add(command.Item{
				ID:       "acc:" + acc.ID,
				Title:    a.tr("Konto: ", "Account: ") + lbl,
				Detail:   acc.Type,
				Keywords: "account konto " + lbl + " " + acc.ID,
			})
		}
	}

	// --- Folders (quick jump to any mailbox folder) ---
	for _, f := range a.folders {
		if f.ID == "" {
			continue
		}
		accName := a.accountDisplayName(f.AccountID)
		name := f.Path
		if name == "" {
			name = f.Name
		}
		add(command.Item{
			ID:       "folder:" + f.ID,
			Title:    a.tr("Ordner: ", "Folder: ") + name,
			Detail:   accName,
			Keywords: "folder mailbox ordner " + f.Name + " " + f.Path + " " + accName,
		})
	}

	// --- Appearance & Language ---
	add(command.Item{
		ID:       "pref:lang-toggle",
		Title:    a.tr("Sprache auf Englisch (EN) umstellen", "Switch language to German (DE)"),
		Keywords: "language deutsch english sprache",
	})
	for _, ch := range a.themeChoices {
		add(command.Item{
			ID:       "theme:" + ch.Label,
			Title:    a.tr("Design: ", "Theme: ") + ch.Label,
			Keywords: "theme color dark light appearance design farbe " + ch.Label,
		})
	}

	return items
}

func (a *App) dispatchCommandPalette(ctx context.Context, id string) {
	switch {
	case id == "act:compose":
		a.composeNewKey()
	case id == "act:search":
		a.focusSearch = true
	case id == "act:copilot":
		a.showCopilot = !a.showCopilot
		if a.showCopilot {
			a.focusChat = true
		}
		a.persistLayoutPrefs()
	case id == "act:briefing":
		a.OpenDayBriefing(ctx)
	case id == "act:refresh":
		a.RefreshAll(ctx)
	case id == "act:triage":
		a.StartTriageScan(ctx)
	case strings.HasPrefix(id, "nav:"+triageNavPrefix):
		a.openNavEntry(strings.TrimPrefix(id, "nav:"))
	case id == "act:triage-review":
		a.OpenTriageReview(ctx)
	case id == "act:triage-run":
		a.StartTriageJobNow(ctx)
	case id == "act:new-event":
		a.OpenNewEventModal(nil)
	case id == "act:undo":
		a.PerformUndo(ctx)
	case id == "act:subscriptions":
		a.OpenSubscriptionsModal(ctx)
	case id == "act:outbox":
		a.outboxOpen = true
		a.LoadOutbox(ctx)
	case id == "act:settings":
		a.OpenSettings()
	case id == "act:help":
		a.toggleHelp("shortcuts")

	case id == "checked:summarize":
		n := len(a.CheckedMessageIDs())
		if n > 0 {
			a.showCopilot = true
			a.SendCopilotPrompt(ctx, a.trf(
				"Fasse die %d markierten Mails kurz zusammen, zeige Zusammenhänge und nenne offene Aktionen.",
				"Briefly summarize the %d marked emails, highlight connections, and list open action items.",
				n,
			))
		}
	case id == "checked:clear":
		a.ClearMailSelection()

	case id == "mail:reply":
		a.replyKey("reply")
	case id == "mail:reply-all":
		a.replyKey("replyAll")
	case id == "mail:forward":
		a.replyKey("forward")
	// e/d/u/s/v from the palette act like the keys: on the checked mails, else the open one
	// (whose neighbour opens after archive and trash).
	case id == "mail:archive":
		a.archiveKey(ctx)
	case id == "mail:trash":
		a.paletteTrash(ctx)
	case id == "mail:toggle-read":
		a.readKey(ctx, nil)
	case id == "mail:toggle-star":
		a.starKey(ctx)
	case id == "mail:mute":
		a.muteKey(ctx)
	case id == "mail:block":
		if m := a.selectedMsg; m != nil {
			a.setSenderBlocked(ctx, m, !m.SenderBlocked)
		}
	case id == "mail:find":
		a.findInMail()
	case id == "mail:move":
		a.OpenMovePicker()
	case id == "snooze:__clear__":
		a.snoozeFromPalette(ctx, time.Time{})
	case id == "snooze:__pick__":
		ids, _ := a.snoozeTargets()
		a.openSnoozeDialog(ids, nil)
	case strings.HasPrefix(id, "snooze:"):
		if p, ok := a.snoozePresetByID(strings.TrimPrefix(id, "snooze:")); ok {
			a.snoozeFromPalette(ctx, p.Until)
		}
	case strings.HasPrefix(id, "scope:"):
		switch strings.TrimPrefix(id, "scope:") {
		case fmt.Sprint(searchAccount):
			a.setSearchScope(searchAccount)
		case fmt.Sprint(searchFolder):
			a.setSearchScope(searchFolder)
		default:
			a.setSearchScope(searchEverywhere)
		}
		a.focusSearch = true
	case id == "cal:today":
		a.calendarToday(ctx)
	case id == "cal:next":
		a.stepCalendar(ctx, 1)
	case id == "cal:prev":
		a.stepCalendar(ctx, -1)
	case strings.HasPrefix(id, "cal:mode:"):
		if mode, err := strconv.Atoi(strings.TrimPrefix(id, "cal:mode:")); err == nil {
			a.setCalendarMode(ctx, mode)
		}
	case id == "mail:copy-rich":
		a.CopySelectedMessageWithImages(ctx)
	case id == "mail:print":
		a.PrintSelectedMessage(ctx)
	case id == "mail:toggle-html-view":
		if a.selectedMsg != nil {
			if a.readerHTML {
				a.setReaderMode(ctx, a.selectedMsg, 0)
			} else {
				a.setReaderMode(ctx, a.selectedMsg, 3)
			}
		}
	case id == "mail:save-eml":
		a.SaveSelectedMessageEML(ctx)
	case id == "mail:web-preview":
		a.ToggleWebPreview()
	case id == "mail:quick-rule":
		a.OpenQuickRuleWizard()
	case id == "mail:ai-summarize":
		a.RunInspectorAI(ctx, "summarize")
	case id == "mail:ai-translate":
		a.RunInspectorAI(ctx, "translate")
	case id == "mail:ai-reply":
		a.RunInspectorAI(ctx, "draft_reply")
	case id == "mail:ai-events":
		a.RunInspectorAI(ctx, "extract_events")
	case id == "mail:ai-contacts":
		a.RunInspectorAI(ctx, "extract_contacts")

	case strings.HasPrefix(id, "nav:"):
		a.jumpToNav(ctx, strings.TrimPrefix(id, "nav:"))
	case strings.HasPrefix(id, "folder:"):
		a.jumpToNav(ctx, id)
	case strings.HasPrefix(id, "acc:"):
		accID := strings.TrimPrefix(id, "acc:")
		if accID == "__all__" {
			accID = ""
		}
		a.selectedAccount = accID
		if a.selectedAccount != "" && strings.HasPrefix(a.navID, "folder:") {
			fid := strings.TrimPrefix(a.navID, "folder:")
			for _, f := range a.folders {
				if f.ID == fid && f.AccountID != "" && f.AccountID != a.selectedAccount {
					a.setNav("focus")
					break
				}
			}
		}
		a.lastCheckedIndex = -1
		a.RefreshAll(ctx)
	case id == "pref:lang-toggle":
		if a.uiLang() == "de" {
			a.SetLanguage("en")
		} else {
			a.SetLanguage("de")
		}
	case strings.HasPrefix(id, "theme:"):
		lbl := strings.TrimPrefix(id, "theme:")
		a.applyThemeSelection(lbl)
	}
}

func (a *App) jumpToNav(ctx context.Context, nav string) {
	if a.searchActive() {
		a.clearSearch()
	}
	a.selectedID = ""
	a.selectedMsg = nil
	a.syncPreviewForMessage(nil)
	a.setNav(nav)
	switch nav {
	case "calendar":
		// Calendar events are loaded via RefreshAll.
	case "contacts":
		a.LoadContacts(ctx)
	case "activity":
		a.LoadActivity(ctx, false)
	default:
		a.LoadMessages(ctx)
	}
}

func (a *App) renderCommandPalette() {
	st := a.ensureCmdPalette()
	st.Label = a.tr("Befehlspalette", "Command Palette")
	st.Placeholder = a.tr("Befehl, Ordner, Konto oder Design suchen…", "Search commands, folders, accounts or themes…")
	st.EmptyText = a.tr("Keine passenden Befehle gefunden", "No matching commands")
	command.Palette(st, func() []command.Item {
		_ = a.revSignal().Get()
		if !st.Open.Get() {
			return nil
		}
		return a.buildCommandPaletteItems()
	}, func(chosen string) {
		a.dispatchCommandPalette(context.Background(), chosen)
		a.notifyUI()
	})
}

func (a *App) applyThemeSelection(label string) {
	for _, ch := range a.themeChoices {
		if ch.Label == label {
			a.applyThemeChoice(ch.Label)
			a.toast(fmt.Sprintf("%s: %s", a.tr("Design", "Theme"), ch.Label), "info")
			return
		}
	}
}
