package nativeui

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/jobs"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/triage"
)

type designDirectStub struct {
	DirectController
}

func (designDirectStub) AccountsStatus(context.Context) []mailengine.AccountSyncStatus {
	return nil
}

func (designDirectStub) AndroidPIMStatus(context.Context) mailengine.AndroidPIMStatus {
	return mailengine.AndroidPIMStatus{}
}

func (designDirectStub) GoogleCalStatus(context.Context) mailengine.GoogleCalStatus {
	return mailengine.GoogleCalStatus{}
}

func (designDirectStub) ListContacts(context.Context, string) ([]backend.ContactRecord, error) {
	return nil, nil
}

func (designDirectStub) AllContacts(context.Context) ([]backend.ContactRecord, error) {
	return nil, nil
}

func (designDirectStub) ListActivity(context.Context, mailengine.ActivityQuery) ([]mailengine.ActivityEntry, error) {
	return nil, nil
}

func (designDirectStub) SuggestRecipients(context.Context, string, int) []mailengine.RecipientSuggestion {
	return nil
}

func (designDirectStub) AccountDiagLog() (string, string) {
	return "", ""
}

// TestCaptureDesignReviewScreenshots renders deterministic Retina PNG screenshots of MailCove's
// main views into MAILCOVE_DESIGN_SHOTS for visual review (skipped unless env var is set).
func TestCaptureDesignReviewScreenshots(t *testing.T) {
	dir := os.Getenv("MAILCOVE_DESIGN_SHOTS")
	if dir == "" {
		t.Skip("MAILCOVE_DESIGN_SHOTS not set")
	}
	pinDocClock(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Isolate completely from host config/keychain/DBs.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")

	savePNG := func(name string, tt *ui.Tester) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		img := tt.Image()
		if img == nil {
			t.Fatalf("nil image for %s", name)
		}
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Mail Cockpit Dark
	app := designReviewApp(t, "diver")
	app.showCopilot = true
	ttMainDark := ui.NewTester(app.RenderMain, 1440, 860)
	ttMainDark.SetScale(1.5)
	savePNG("01_mail_cockpit_dark.png", ttMainDark)

	// 2. Mail Cockpit Light
	appLight := designReviewApp(t, "diver-light")
	appLight.showCopilot = true
	ttMainLight := ui.NewTester(appLight.RenderMain, 1440, 860)
	ttMainLight.SetScale(1.5)
	savePNG("02_mail_cockpit_light.png", ttMainLight)

	// 3. Mail Checked + Empty Reading Pane (Dark)
	appEmpty := designReviewApp(t, "diver")
	appEmpty.showCopilot = false
	appEmpty.checkedIDs = map[string]bool{"m1": true, "m2": true}
	appEmpty.selectedID = ""
	appEmpty.selectedMsg = nil
	appEmpty.mailList.selected = -1
	ttCheckedEmpty := ui.NewTester(appEmpty.RenderMain, 1360, 800)
	ttCheckedEmpty.SetScale(1.5)
	savePNG("03_mail_checked_empty_dark.png", ttCheckedEmpty)

	// 4. Compose Window + AI Assist (Dark)
	appCompose := designReviewApp(t, "diver")
	srcMsg := appCompose.selectedMsg
	appCompose.OpenComposeReply(srcMsg, "")
	appCompose.composeEditor = nil
	appCompose.composeBody = "Hallo Alice,\n\nvielen Dank für die finale Kalkulation — passt für 14:00 Uhr!\n\nViele Grüße\nAlex\n\nAm 05.12.2026 09:15 schrieb Alice Meyer <alice@acme.example>:\n> Können wir heute um 14:00 Uhr kurz abstimmen?"
	appCompose.composeAttachments = []string{"/tmp/Roadmap-Q4.pdf"}
	appCompose.composeAIOpen = true
	ttCompose := ui.NewTester(appCompose.RenderComposeWindow, 1040, 680)
	ttCompose.SetScale(1.5)
	savePNG("04_compose_ai_dark.png", ttCompose)

	// 5. Contacts Workspace (Dark)
	appContacts := designReviewApp(t, "diver")
	appContacts.showCopilot = false
	appContacts.setNav("contacts")
	ttContacts := ui.NewTester(appContacts.RenderMain, 1280, 780)
	ttContacts.SetScale(1.5)
	savePNG("05_contacts_dark.png", ttContacts)

	// 6. Settings Modal (Dark)
	appSettings := designReviewApp(t, "diver")
	appSettings.showCopilot = false
	appSettings.OpenSettings()
	appSettings.settings.tab = settingsTabGeneral
	ttSettings := ui.NewTester(appSettings.RenderMain, 1280, 780)
	ttSettings.SetScale(1.5)
	savePNG("06_settings_dark.png", ttSettings)

	// 7. Calendar Week View (Dark)
	appCal := designReviewApp(t, "diver")
	appCal.showCopilot = false
	appCal.setNav("calendar")
	appCal.calViewMode = 1 // Week Grid
	appCal.calDayScrolledKey = ""
	ttCal := ui.NewTester(appCal.RenderMain, 1360, 800)
	ttCal.SetScale(1.5)
	savePNG("07_calendar_dark.png", ttCal)

	// 8. Phone Mail List (Dark)
	appPhone := designReviewApp(t, "diver")
	appPhone.showCopilot = false
	appPhone.phoneRouter().Push(phoneRouteList)
	ttPhone := ui.NewTester(appPhone.RenderMain, 390, 844)
	ttPhone.SetScale(1.5)
	savePNG("08_phone_mail_dark.png", ttPhone)

	// 9. AI Assistant with an empty chat (suggestions + mail context chip), Light
	appSugg := designReviewApp(t, "diver-light")
	appSugg.showCopilot = true
	appSugg.chatEntries = nil
	ttSugg := ui.NewTester(appSugg.RenderMain, 1440, 860)
	ttSugg.SetScale(1.5)
	savePNG("09_copilot_suggestions_light.png", ttSugg)

	// 10–12. Phone: mailboxes, an open mail, the AI Assistant (Dark)
	phoneShot := func(name string, setup func(app *App)) {
		app := designReviewApp(t, "diver")
		app.showCopilot = false
		setup(app)
		tt := ui.NewTester(app.RenderMain, 390, 844)
		tt.SetScale(1.5)
		savePNG(name, tt)
	}
	phoneShot("10_phone_mailboxes_dark.png", func(app *App) { app.phone.drawer = true })
	phoneShot("11_phone_open_mail_dark.png", func(app *App) {
		app.phoneRouter().Push(phoneRouteList)
		app.phoneRouter().Push(phoneRouteMail)
	})
	phoneShot("12_phone_assistant_dark.png", func(app *App) {
		app.chatEntries = nil
		app.phoneRouter().Push(phoneRouteList)
		app.phoneRouter().Push(phoneRouteMail)
		app.phoneRouter().Push(phoneRouteAssistant)
	})

	// 13. Scheduled AI triage: the review dialog over the mail list (Dark)
	appTri := designReviewApp(t, "diver")
	appTri.showCopilot = false
	appTri.cfg.Features.Triage = true
	// Public docs screenshot: demo account names only.
	for i := range appTri.folders {
		appTri.folders[i].AccountName = map[string]string{"acc1": "work@example.com", "acc2": "privat@example.org"}[appTri.folders[i].AccountID]
	}
	appTri.accounts = []backend.Account{{ID: "acc1", Name: "work@example.com", Type: "imap"}, {ID: "acc2", Name: "privat@example.org", Type: "imap"}}
	appTri.cfg.Mailbox.TriageJobs = []config.TriageJob{config.DefaultTriageJob()}
	sug := func(id, from, subj, action, reason, protected string, conf float64) triage.Classification {
		return triage.Classification{MessageID: id, ThreadID: id + "@demo", AccountID: "acc1", From: from, Subject: subj, Date: clockNow().Format(time.RFC3339),
			Suggestion: &triage.Suggestion{Action: action, Confidence: conf, Reason: reason, Protected: protected, Decision: triage.DecisionPending}}
	}
	demo := []triage.Classification{
		sug("d1", "Mega Deals <deals@shop.example>", "Nur heute: 50 % auf alles", config.TriageActTrash, "Werbung, abgelaufenes Angebot", "", 0.98),
		sug("d2", "Reisen GmbH <news@travel.example>", "Last-Minute-Angebote im Januar", config.TriageActTrash, "Newsletter-Werbung", "", 0.93),
		sug("d3", "CI <builds@ci.example>", "Build #4711 erfolgreich", config.TriageActRead, "Automatische Erfolgsmeldung", "", 0.96),
		sug("d4", "Jira <jira@tracker.example>", "[OPS-311] Status: Erledigt", config.TriageActArchive, "Ticket abgeschlossen", "", 0.91),
		sug("d5", "Alice Meyer <alice.meyer@acme.example>", "Budget-Freigabe Q1", config.TriageActStar, "Entscheidung nötig", "contact", 0.88),
		sug("d6", "Buchhaltung <billing@vendor.example>", "Rechnung 2026-1204", config.TriageActTodo, "Zahlung bis 15.01.", "", 0.86),
	}
	appTri.triageState = triage.State{Classifications: map[string]triage.Classification{}}
	present := map[string]jobs.Presence{}
	for _, c := range demo {
		appTri.triageState.Classifications[c.MessageID] = c
		present[c.MessageID] = jobs.Presence{InInbox: true, Unread: true}
	}
	appTri.triageRev = triageReviewUI{open: true, present: present, expanded: map[string]bool{config.TriageActTrash: true}, unchecked: map[string]bool{},
		runs: []triage.Run{{ID: "r1", Reason: "scheduled", StartedAt: clockNow().Add(-2 * time.Hour).Format(time.RFC3339), Scanned: 84, Suggested: 31, AICalls: 3, Applied: 22, Model: "ollama:qwen3"}}}
	ttTri := ui.NewTester(appTri.RenderMain, 1360, 860)
	ttTri.SetScale(1.5)
	savePNG("13_triage_review_dark.png", ttTri)
}

func designReviewApp(t *testing.T, preset string) *App {
	t.Helper()
	store := triage.NewStoreAt(t.TempDir())
	cfg := config.Default()
	cfg.Language = "de"
	cfg.Mailbox.ReadOnly = false
	cfg.Theme.Mode = "preset"
	cfg.Theme.Preset = preset

	app := NewApp(Options{
		Version:      "0.9.3",
		Direct:       designDirectStub{},
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(next config.Config) error { cfg = next; return nil },
		Store:        store,
	})
	app.SetHooks(func(fn func()) {
		if fn != nil {
			fn()
		}
	}, nil, nil, nil, nil)

	now := clockNow()
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	tomorrow := now.AddDate(0, 0, 1).Format("2006-01-02")

	app.engineReady = true
	app.accountsLoaded = true
	app.readOnly = false
	app.providerLabel = "agy (cli)"
	app.agentBackend = "agy"
	app.agentModel = "gemini-3-8-flash"
	app.accounts = []backend.Account{
		{ID: "acc1", Name: "alex@example.org", Type: "imap"},
		{ID: "acc2", Name: "privat@example.org", Type: "imap"},
	}
	app.lastSync = now.Add(-1 * time.Minute)
	app.accountLabels = []string{"Alle Konten", "alex@example.org", "privat@example.org"}
	app.accountIDByLabel = map[string]string{
		"Alle Konten":        "",
		"alex@example.org":   "acc1",
		"privat@example.org": "acc2",
	}
	app.folders = []backend.Folder{
		{ID: "f1", AccountID: "acc1", AccountName: "alex@example.org", Name: "INBOX", Path: "INBOX", Type: "inbox", UnreadCount: 12},
		{ID: "f2", AccountID: "acc1", AccountName: "alex@example.org", Name: "Partner", Path: "INBOX/Partner", UnreadCount: 4},
		{ID: "f3", AccountID: "acc1", AccountName: "alex@example.org", Name: "Jira", Path: "INBOX/Jira"},
		{ID: "f4", AccountID: "acc1", AccountName: "alex@example.org", Name: "Gesendet", Path: "Sent", Type: "sent"},
		{ID: "f5", AccountID: "acc1", AccountName: "alex@example.org", Name: "Archiv", Path: "Archives", Type: "archives"},
		{ID: "p1", AccountID: "acc2", AccountName: "privat@example.org", Name: "INBOX", Path: "INBOX", Type: "inbox", UnreadCount: 2},
	}

	app.messages = []backend.MessageHeader{
		{
			ID: "m1", AccountID: "acc1", FolderID: "f1", Folder: "INBOX", InInbox: true,
			From: "Alice Meyer <alice.meyer@acme.example>", To: []string{"alex@example.org"},
			Subject: "Q4 Rollout & Budget-Freigabe bis Freitag",
			Date:    today + "T09:15:00+01:00",
			Unread:  true, Flagged: true, HasAttachments: true, ThreadCount: 4,
			Snippet: "Hallo Alex, die finale Kalkulation für Lizenzen & Migration liegt vor.",
		},
		{
			ID: "m2", AccountID: "acc1", FolderID: "f2", Folder: "INBOX/Partner", InInbox: false,
			From: "Berg, Jonas <jonas.berg@partner.example>", To: []string{"alex@example.org"},
			Subject: "Berg, Jonas \"Migration Q1 Sandbox & Workshop\" hat Sie eingeladen",
			Date:    today + "T08:40:00+01:00",
			Unread:  true, ThreadCount: 3,
			Snippet: "Können wir die Termine für die Migration kommende Woche festzurren?",
		},
		{
			ID: "m3", AccountID: "acc1", FolderID: "f3", Folder: "INBOX/Jira", InInbox: false,
			From: "Kaya Deniz <deniz.kaya@travel.example>", To: []string{"alex@example.org"},
			Subject: "Zugriff Confluence / Assets Space CPAXA eingerichtet",
			Date:    yesterday + "T16:03:00+01:00",
			Unread:  false, Read: true, Flagged: true, HasAttachments: true,
			SnoozedUntil: now.Add(26 * time.Hour).Unix(),
			Snippet:      "Wie versprochen habe ich dir Lese- und Bearbeitungszugriff gegeben.",
		},
		{
			ID: "m4", AccountID: "acc2", FolderID: "p1", Folder: "INBOX", InInbox: true,
			From: "Sarah Müller <sarah@studio.example>", To: []string{"privat@example.org"},
			Subject: "Design Review: Typografie, Abstände & Dark/Light Kontraste",
			Date:    yesterday + "T11:20:00+01:00",
			Unread:  true,
			Snippet: "Hier meine Notizen zum letzten Stand — besonders die Sidebar wirkt schon sehr ruhig.",
		},
		{
			ID: "m5", AccountID: "acc1", FolderID: "f1", Folder: "INBOX", InInbox: true,
			From: "Cloud Billing <billing@cloud.example>", To: []string{"alex@example.org"},
			Subject: "Rechnung #2026-12-4821 für November",
			Date:    now.AddDate(0, 0, -2).Format("2006-01-02") + "T07:20:00+01:00",
			Unread:  false, Read: true, HasAttachments: true,
			Snippet: "Ihre monatliche Abrechnung liegt als PDF im Anhang.",
		},
		{
			ID: "m6", AccountID: "acc1", FolderID: "f1", Folder: "INBOX", InInbox: true,
			From: "Markus Jonas <markus@signroom.example>", To: []string{"alex@example.org"},
			Subject: "Jira-Projekt Signing Room — Rückfrage zu den Feldern",
			Date:    now.AddDate(0, 0, -3).Format("2006-01-02") + "T14:10:00+01:00",
			Unread:  false, Read: true,
			Snippet: "Wie eben besprochen noch die Feldtypen für den Workflow.",
		},
	}
	app.totalMessages = len(app.messages)
	app.focusUnread = 3
	app.snoozedCount = 1
	app.waitingReplyIDs = map[string]bool{"m2": true}
	app.waitingReplies = []backend.MessageHeader{app.messages[1]}
	app.triageState.Classifications = map[string]triage.Classification{
		"m1": {MessageID: "m1", KanbanColumn: "action", NeedsAttention: true},
	}
	app.selectedID = "m1"
	app.mailList.selected = 0
	app.selectedMsg = &backend.MessageDetail{
		MessageHeader: app.messages[0],
		BodyText:      "Hallo Alex,\n\ndie finale Kalkulation für das Q4-Rollout liegt vor:\n- Lizenzen & Infrastruktur: 14.200 EUR\n- Migration & Workshop: 3.600 EUR\n\nKönnen wir heute um 14:00 Uhr kurz abstimmen?\n\n-- \nAlice Meyer · Head of Engineering\nacme.example · +49 711 123456",
		BodyHtml:      `<p>Hallo Alex,</p><p>die finale Kalkulation f&uuml;r das Q4-Rollout liegt vor:</p><ul><li>Lizenzen &amp; Infrastruktur: <b>14.200 EUR</b></li><li>Migration &amp; Workshop: <b>3.600 EUR</b></li></ul><p>K&ouml;nnen wir heute um <b>14:00 Uhr</b> kurz abstimmen? Alle Unterlagen findest du auf <a href="https://acme.example/q4-plan">acme.example/q4-plan</a>.</p><div data-mdv-sig="1"><p><b>Alice Meyer</b> · Head of Engineering<br>acme.example · +49 711 123456</p></div><img src="https://track.example.com/pixel.gif" width="1" height="1" alt=""><img src="https://cdn.acme.example/banner.png" width="600" height="200" alt="Banner">`,
		Attachments: []backend.Attachment{
			{Name: "Q4-Kalkulation.pdf", Size: 248000, ContentType: "application/pdf", PartName: "2"},
			{Name: "Architektur.png", Size: 842000, ContentType: "image/png", PartName: "3"},
		},
		Security: backend.MessageSecurity{
			Signed:         true,
			SMIME:          true,
			SignatureValid: true,
			SignerEmail:    "alice.meyer@acme.example",
		},
	}

	app.calendars = []backend.Calendar{
		{ID: "c1", Name: "Arbeit", Type: "google", Color: "#3b82f6"},
		{ID: "c2", Name: "Privat", Type: "local", Color: "#10b981"},
		{ID: "c3", Name: "Feiertage DE", Type: "ical", Color: "#f59e0b"},
	}
	app.calLoadedStart = now.AddDate(0, 0, -7)
	app.calLoadedEnd = now.AddDate(0, 0, 14)
	app.calCursor = now
	app.calMiniCursor = time.Date(now.Year(), now.Month(), 1, 12, 0, 0, 0, time.Local)
	app.events = []backend.CalendarEvent{
		{ID: "e0", CalendarID: "c1", Calendar: "Arbeit", Title: "Q4 Architecture Review", Start: now.Add(5 * time.Minute).Format(time.RFC3339), End: now.Add(35 * time.Minute).Format(time.RFC3339), Location: "https://zoom.us/j/123456"},
		{ID: "e1", CalendarID: "c1", Calendar: "Arbeit", Title: "Klärung Versand & Zeitpläne", Start: today + "T09:30:00+01:00", End: today + "T10:15:00+01:00", Location: "Meet"},
		{ID: "e2", CalendarID: "c1", Calendar: "Arbeit", Title: "Q4 Rollout Abstimmung", Start: today + "T14:00:00+01:00", End: today + "T14:45:00+01:00", Location: "Zoom"},
		{ID: "e3", CalendarID: "c2", Calendar: "Privat", Title: "Sport & Laufen", Start: today + "T17:30:00+01:00", End: today + "T18:30:00+01:00", Location: "Stadtpark"},
		{ID: "e4", CalendarID: "c1", Calendar: "Arbeit", Title: "Partner Review", Start: tomorrow + "T11:00:00+01:00", End: tomorrow + "T12:00:00+01:00", Location: "Teams"},
	}
	wd := (int(now.Weekday()) + 6) % 7
	weekMon := now.AddDate(0, 0, -wd)
	for _, we := range []struct {
		id, calID, cal, title, loc, sh, eh string
		offset                             int
	}{
		{"vw1", "c1", "Arbeit", "Sprint Planning", "Meet", "09:00:00", "10:00:00", 0},
		{"vw2", "c1", "Arbeit", "Confluence Cleanup", "Teams", "11:00:00", "12:00:00", 1},
		{"vw3", "c1", "Arbeit", "Design Critique", "Figma", "13:30:00", "14:30:00", 2},
		{"vw4", "c2", "Privat", "Abendessen Team", "Bistro", "19:00:00", "20:15:00", 2},
		{"vw5", "c1", "Arbeit", "Release Check", "Zoom", "15:00:00", "16:00:00", 4},
	} {
		dayStr := weekMon.AddDate(0, 0, we.offset).Format("2006-01-02")
		if dayStr == today || dayStr == tomorrow {
			continue
		}
		app.events = append(app.events, backend.CalendarEvent{
			ID: we.id, CalendarID: we.calID, Calendar: we.cal, Title: we.title, Location: we.loc,
			Start: dayStr + "T" + we.sh + "+01:00", End: dayStr + "T" + we.eh + "+01:00",
		})
	}

	app.chatEntries = []ChatEntry{
		{ID: "u1", Role: "user", Content: "Was steht heute Wichtiges an?"},
		{
			ID:   "a1",
			Role: "assistant",
			Tools: []ToolTrace{
				{ID: "t1", Name: "search_messages", Summary: "6 Mails", Done: true},
				{ID: "t2", Name: "list_calendar_events", Summary: "4 Termine", Done: true},
			},
			Content: "- **Budget-Freigabe:** Alice wartet bis Freitag (**17.800 EUR**)\n- **Nächstes Meeting:** Q4 Architecture Review in 5 Min.",
		},
	}

	app.contacts.loaded = true
	app.contacts.list = []backend.ContactRecord{
		{
			ID: "ct1", AddressBookID: mailengine.GoogleAddressBookID,
			DisplayName: "Alice Meyer", FirstName: "Alice", LastName: "Meyer",
			Email: "alice.meyer@acme.example", Phone: "+49 711 123456", Mobile: "+49 170 987654",
			Company: "ACME Systems AG", JobTitle: "Head of Engineering",
			Website: "https://acme.example", Address: "Königstraße 12, 70173 Stuttgart",
			Notes: "Ansprechpartnerin für Q4-Rollout und Infrastruktur-Lizenzen.",
		},
		{
			ID: "ct2", AddressBookID: mailengine.LocalAddressBookID,
			DisplayName: "Deniz Kaya", FirstName: "Deniz", LastName: "Kaya",
			Email: "deniz.kaya@travel.example", Company: "Travel Partner AG", JobTitle: "Jira Admin",
		},
		{
			ID: "ct3", AddressBookID: mailengine.GoogleAddressBookID,
			DisplayName: "Jonas Berg", FirstName: "Jonas", LastName: "Berg",
			Email: "jonas.berg@partner.example", Company: "Partner Systems", JobTitle: "Solution Architect",
		},
		{
			ID: "ct4", AddressBookID: mailengine.LocalAddressBookID,
			DisplayName: "Sarah Müller", FirstName: "Sarah", LastName: "Müller",
			Email: "sarah@studio.example", Company: "Design Studio", JobTitle: "Lead Product Designer",
		},
	}
	app.selectContact(app.contacts.list[0])
	app.applyThemeChoice(themeLabelForPreset(preset))
	return app
}

func themeLabelForPreset(preset string) string {
	for _, ch := range buildThemeChoices() {
		if ch.Mode == "preset" && ch.Name == preset {
			return ch.Label
		}
	}
	return "Diver (diver)"
}

func (designDirectStub) MicrosoftCalStatus(context.Context) mailengine.MicrosoftCalStatus {
	return mailengine.MicrosoftCalStatus{}
}

func (designDirectStub) StartMicrosoftCalAuth(context.Context, string, string) (string, error) {
	return "", nil
}

func (designDirectStub) DisconnectMicrosoftCal(context.Context) error { return nil }
