package nativeui

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/diver80/mailcove/internal/backend"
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
		Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyN},
		Disabled: a.readOnly,
	})
	add(command.Item{
		ID:       "act:search",
		Title:    a.tr("E-Mails durchsuchen", "Search emails"),
		Keywords: "find filter search suchen finden",
		Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyF},
	})
	add(command.Item{
		ID:       "act:copilot",
		Title:    a.tr("KI-Assistent ein-/ausblenden", "Toggle AI Assistant"),
		Keywords: "ai copilot chat assistant ki assistent",
		Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyJ},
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
		Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyR},
	})
	add(command.Item{
		ID:       "act:triage",
		Title:    a.tr("Triage-Scan starten", "Run triage scan"),
		Keywords: "scan triage sort classify ki sortierung",
	})
	add(command.Item{
		ID:       "act:new-event",
		Title:    a.tr("Neuen Termin erstellen", "Create new calendar event"),
		Detail:   roDetail,
		Keywords: "calendar event meeting termin kalender",
		Disabled: a.readOnly,
	})
	if a.undo != nil {
		add(command.Item{
			ID:       "act:undo",
			Title:    a.tr("Letzte Aktion rückgängig machen", "Undo last action"),
			Detail:   a.undo.Label,
			Keywords: "undo revert rückgängig",
			Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyZ},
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
	}

	// --- Context actions for currently open email ---
	if msg := a.selectedMsg; msg != nil {
		add(command.Item{
			ID:       "mail:reply",
			Title:    a.tr("Auf Mail antworten", "Reply to email"),
			Detail:   roDetail,
			Keywords: "reply answer antworten",
			Shortcut: command.Shortcut{Key: ui.KeyR},
			Disabled: a.readOnly,
		})
		add(command.Item{
			ID:       "mail:reply-all",
			Title:    a.tr("Allen antworten", "Reply all"),
			Detail:   roDetail,
			Keywords: "reply all allen antworten",
			Shortcut: command.Shortcut{Key: ui.KeyA},
			Disabled: a.readOnly,
		})
		add(command.Item{
			ID:       "mail:forward",
			Title:    a.tr("Mail weiterleiten", "Forward email"),
			Detail:   roDetail,
			Keywords: "forward weiterleiten",
			Shortcut: command.Shortcut{Key: ui.KeyF},
			Disabled: a.readOnly,
		})
		add(command.Item{
			ID:       "mail:archive",
			Title:    a.tr("Mail archivieren", "Archive email"),
			Detail:   roDetail,
			Keywords: "archive archivieren",
			Shortcut: command.Shortcut{Key: ui.KeyE},
			Disabled: a.readOnly,
		})
		add(command.Item{
			ID:       "mail:trash",
			Title:    a.tr("In Papierkorb verschieben", "Move to Trash"),
			Detail:   roDetail,
			Keywords: "delete trash löschen papierkorb",
			Shortcut: command.Shortcut{Key: ui.KeyD},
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
			Shortcut: command.Shortcut{Key: ui.KeyU},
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
			Shortcut: command.Shortcut{Key: ui.KeyS},
			Disabled: a.readOnly,
		})
		add(command.Item{
			ID:       "mail:move",
			Title:    a.tr("In Ordner verschieben…", "Move to folder…"),
			Detail:   roDetail,
			Keywords: "move folder verschieben ordner",
			Shortcut: command.Shortcut{Key: ui.KeyV},
			Disabled: a.readOnly,
		})
		add(command.Item{
			ID:       "mail:copy-rich",
			Title:    a.tr("Mail inkl. Bildern kopieren", "Copy email with images"),
			Keywords: "copy paste html wiki confluence image kopieren bilder",
		})
		add(command.Item{
			ID:       "mail:print",
			Title:    a.tr("Mail drucken", "Print email"),
			Keywords: "print pdf drucken",
			Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyP},
		})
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
			Shortcut: command.Shortcut{Key: ui.KeyQ},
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
	add(command.Item{ID: "nav:focus", Title: a.tr("Ansicht: Fokus (Ungelesen & ★)", "View: Focus (Unread & ★)"), Keywords: "inbox focus unread fokus posteingang"})
	add(command.Item{ID: "nav:recent", Title: a.tr("Ansicht: Aktuelle Mails", "View: Recent Mail"), Keywords: "recent all mail aktuelle"})
	add(command.Item{ID: "nav:action", Title: a.tr("Ansicht: Action / Warten", "View: Action / Waiting"), Keywords: "action waiting followup warten"})
	add(command.Item{ID: "nav:snoozed", Title: a.tr("Ansicht: Zurückgestellt", "View: Snoozed"), Keywords: "snooze later zurückgestellt"})
	add(command.Item{ID: "nav:calendar", Title: a.tr("Kalender öffnen", "Open Calendar"), Keywords: "calendar schedule events kalender termine"})
	add(command.Item{ID: "nav:contacts", Title: a.tr("Kontakte öffnen", "Open Contacts"), Keywords: "contacts addressbook kontakte adressbuch"})
	add(command.Item{ID: "nav:activity", Title: a.tr("Aktivität & Verlauf öffnen", "Open Activity log"), Keywords: "activity history log aktivität verlauf"})
	add(command.Item{ID: "act:subscriptions", Title: a.tr("Abos & Newsletter aufräumen", "Clean up subscriptions & newsletters"), Keywords: "subscriptions newsletter unsubscribe abos abmelden"})
	if a.isDirectMode() {
		add(command.Item{ID: "act:outbox", Title: a.tr("Postausgang öffnen", "Open Outbox"), Keywords: "outbox queued scheduled postausgang"})
	}
	add(command.Item{
		ID:       "act:settings",
		Title:    a.tr("Einstellungen öffnen", "Open Settings"),
		Keywords: "settings preferences config einstellungen",
		Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeyComma},
	})
	add(command.Item{
		ID:       "act:help",
		Title:    a.tr("Tastenkürzel & Hilfe anzeigen", "Show keyboard shortcuts & help"),
		Keywords: "help shortcuts keys hilfe tastenkürzel",
		Shortcut: command.Shortcut{Mods: ui.Cmd, Key: ui.KeySlash},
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
		a.OpenComposeNew()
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
		if a.selectedMsg != nil {
			a.OpenComposeReply(a.selectedMsg, "")
		}
	case id == "mail:reply-all":
		if a.selectedMsg != nil {
			a.OpenComposeReplyAll(a.selectedMsg, "")
		}
	case id == "mail:forward":
		if a.selectedMsg != nil {
			a.OpenComposeForward(a.selectedMsg)
		}
	case id == "mail:archive":
		if a.selectedMsg != nil && !a.readOnly {
			a.PerformMessageAction(ctx, a.selectedMsg.ID, backend.MessageActionsRequest{Archive: true}, a.tr("Archiviert", "Archived"))
		}
	case id == "mail:trash":
		if a.selectedMsg != nil && !a.readOnly {
			a.trashMails(ctx, nil, a.selectedMsg.ID)
		}
	case id == "mail:toggle-read":
		if a.selectedMsg != nil && !a.readOnly {
			next := a.selectedMsg.Unread
			a.PerformMessageAction(ctx, a.selectedMsg.ID, backend.MessageActionsRequest{Read: &next}, a.tr("Lesestatus aktualisiert", "Read status updated"))
		}
	case id == "mail:toggle-star":
		if a.selectedMsg != nil && !a.readOnly {
			next := !a.selectedMsg.Flagged
			a.PerformMessageAction(ctx, a.selectedMsg.ID, backend.MessageActionsRequest{Flagged: &next}, a.tr("Markierung aktualisiert", "Star updated"))
		}
	case id == "mail:move":
		if !a.readOnly {
			a.OpenMovePicker()
		}
	case id == "mail:copy-rich":
		a.CopySelectedMessageWithImages(ctx)
	case id == "mail:print":
		a.PrintSelectedMessage(ctx)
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
