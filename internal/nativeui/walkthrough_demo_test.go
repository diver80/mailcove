package nativeui

import (
	"context"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/jobs"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/triage"
)

// wtDirect answers what the slides load in the background with nothing.
type wtDirect struct{ designDirectStub }

func (wtDirect) ReadMessageSource(context.Context, string) (mailengine.MessageSource, error) {
	return mailengine.MessageSource{}, nil
}

// walkthroughApp is a demo app for TestRenderWalkthroughs: made-up people, addresses under
// .example and texts in lang.
func walkthroughApp(t *testing.T, lang, preset string) *App {
	t.Helper()
	l := func(en, de string) string { return loc{en, de}.in(lang) }
	cfg := config.Default()
	cfg.Language = lang
	cfg.Mailbox.ReadOnly = false
	cfg.Theme.Mode, cfg.Theme.Preset = "preset", preset
	app := NewApp(Options{
		Version:      videoReleaseVersion(),
		Direct:       wtDirect{},
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(next config.Config) error { cfg = next; return nil },
		Store:        triage.NewStoreAt(t.TempDir()),
	})
	app.SetHooks(func(func()) {}, nil, nil, nil, nil)

	now := clockNow()
	at := func(days int, clock string) string {
		d, err := time.ParseInLocation("2006-01-02 15:04", now.AddDate(0, 0, days).Format("2006-01-02")+" "+clock, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return d.Format(time.RFC3339)
	}
	work, private := "alex@acme.example", l("private@example.org", "privat@example.org")

	app.engineReady, app.accountsLoaded, app.readOnly = true, true, false
	app.providerLabel, app.agentBackend, app.agentModel = "ollama", "ollama", "qwen3"
	app.lastSync = now.Add(-time.Minute)
	app.accounts = []backend.Account{{ID: "acc1", Name: work, Type: "imap"}, {ID: "acc2", Name: private, Type: "imap"}}
	all := l("All Accounts", "Alle Konten")
	app.accountLabels = []string{all, work, private}
	app.accountIDByLabel = map[string]string{all: "", work: "acc1", private: "acc2"}
	inbox := l("Inbox", "Posteingang")
	app.folders = []backend.Folder{
		{ID: "f1", AccountID: "acc1", AccountName: work, Name: inbox, Path: "INBOX", Type: "inbox", UnreadCount: 3},
		{ID: "f2", AccountID: "acc1", AccountName: work, Name: "Partner", Path: "Partner", UnreadCount: 1},
		{ID: "f3", AccountID: "acc1", AccountName: work, Name: l("Invoices", "Rechnungen"), Path: "Invoices"},
		{ID: "f4", AccountID: "acc1", AccountName: work, Name: l("Sent", "Gesendet"), Path: "Sent", Type: "sent"},
		{ID: "f5", AccountID: "acc1", AccountName: work, Name: l("Archive", "Archiv"), Path: "Archives", Type: "archives"},
		{ID: "p1", AccountID: "acc2", AccountName: private, Name: inbox, Path: "INBOX", Type: "inbox", UnreadCount: 1},
		{ID: "p2", AccountID: "acc2", AccountName: private, Name: l("Travel", "Reisen"), Path: "Travel"},
	}
	app.messages = []backend.MessageHeader{
		{ID: "m1", AccountID: "acc1", FolderID: "f1", Folder: "INBOX", InInbox: true, From: "Alice Meyer <alice@acme.example>", To: []string{work},
			Subject: l("Q4 rollout: budget approval by Friday", "Q4-Rollout: Budget-Freigabe bis Freitag"), Date: at(0, "09:15"), Unread: true, Flagged: true, HasAttachments: true,
			Snippet: l("The final numbers for licenses and migration are in.", "Die finale Kalkulation für Lizenzen und Migration liegt vor.")},
		{ID: "m2", AccountID: "acc1", FolderID: "f2", Folder: "Partner", From: "Jonas Berg <jonas@partner.example>", To: []string{work},
			Subject: l("Dates for the migration workshop", "Termine für den Migrations-Workshop"), Date: at(0, "08:40"), Unread: true,
			Snippet: l("Would Tuesday or Thursday next week suit you?", "Passt dir nächste Woche Dienstag oder Donnerstag?")},
		{ID: "m3", AccountID: "acc2", FolderID: "p1", Folder: "INBOX", InInbox: true, From: "Sarah Keller <sarah@studio.example>", To: []string{private},
			Subject: l("Weekend in the mountains?", "Wochenende in den Bergen?"), Date: at(0, "07:55"), Unread: true,
			Snippet: l("The hut still has two beds from Friday to Sunday.", "Die Hütte hat von Freitag bis Sonntag noch zwei Betten.")},
		{ID: "m4", AccountID: "acc1", FolderID: "f3", Folder: l("Invoices", "Rechnungen"), From: "Cloud Billing <billing@cloud.example>", To: []string{work},
			Subject: l("Invoice 2026-4821 for November", "Rechnung 2026-4821 für November"), Date: at(0, "07:20"), Unread: true, HasAttachments: true,
			Snippet: l("Your monthly invoice is attached as a PDF.", "Ihre monatliche Rechnung liegt als PDF bei.")},
		{ID: "m5", AccountID: "acc1", FolderID: "f1", Folder: "INBOX", InInbox: true, From: "Deniz Kaya <deniz@travel.example>", To: []string{work},
			Subject: l("Access to the project space is ready", "Zugriff auf den Projektbereich ist eingerichtet"), Date: at(-1, "16:05"), Flagged: true, Read: true,
			Snippet: l("You can read and edit everything there now.", "Du kannst dort jetzt alles lesen und bearbeiten.")},
	}
	app.totalMessages, app.focusUnread, app.focusTotal, app.snoozedCount = len(app.messages), 4, 5, 1
	app.waitingReplyIDs = map[string]bool{"m2": true}
	app.waitingReplies = []backend.MessageHeader{app.messages[1]}
	app.selectedID, app.mailList.selected = "m1", 0
	app.selectedMsg = &backend.MessageDetail{
		MessageHeader: app.messages[0],
		BodyText: l("Hi Alex,\n\nthe final numbers for the Q4 rollout are in. Can we talk at 2 pm today?\n\nBest regards\nAlice",
			"Hallo Alex,\n\ndie finale Kalkulation für das Q4-Rollout liegt vor. Können wir heute um 14:00 Uhr sprechen?\n\nViele Grüße\nAlice"),
		BodyHtml: l(`<p>Hi Alex,</p><p>the final numbers for the Q4 rollout are in:</p><ul><li>Licenses and infrastructure: <b>14,200 EUR</b></li><li>Migration and workshop: <b>3,600 EUR</b></li></ul><p>Can we talk at <b>2 pm</b> today, so that you can approve the budget?</p><p>Best regards<br>Alice</p>`,
			`<p>Hallo Alex,</p><p>die finale Kalkulation für das Q4-Rollout liegt vor:</p><ul><li>Lizenzen und Infrastruktur: <b>14.200 EUR</b></li><li>Migration und Workshop: <b>3.600 EUR</b></li></ul><p>Können wir heute um <b>14:00 Uhr</b> sprechen, damit du das Budget freigeben kannst?</p><p>Viele Grüße<br>Alice</p>`) +
			`<img src="https://track.example.com/open.gif" width="1" height="1" alt="">`,
		Attachments: []backend.Attachment{{Name: l("Q4-budget.pdf", "Q4-Kalkulation.pdf"), Size: 248000, ContentType: "application/pdf", PartName: "2"}},
	}
	app.readerBody = buildReaderBody(app.selectedMsg)

	workCal, privCal := l("Work", "Arbeit"), l("Private", "Privat")
	app.calendars = []backend.Calendar{
		{ID: "c1", Name: workCal, Type: "google", Color: "#3b82f6"},
		{ID: "c2", Name: privCal, Type: "local", Color: "#10b981"},
		{ID: "c3", Name: l("Holidays", "Feiertage"), Type: "ical", Color: "#f59e0b"},
	}
	app.calLoadedStart, app.calLoadedEnd = now.AddDate(0, 0, -8), now.AddDate(0, 0, 14)
	app.calCursor = now
	app.calMiniCursor = time.Date(now.Year(), now.Month(), 1, 12, 0, 0, 0, time.Local)
	event := func(id, cal, title, loc, start, end string) {
		name := workCal
		if cal == "c2" {
			name = privCal
		}
		app.events = append(app.events, backend.CalendarEvent{ID: id, CalendarID: cal, Calendar: name, Title: title, Location: loc, Start: start, End: end})
	}
	event("e0", "c1", "Q4 Architecture Review", "https://zoom.us/j/123456", now.Add(4*time.Minute).Format(time.RFC3339), now.Add(40*time.Minute).Format(time.RFC3339))
	event("e1", "c1", l("Q4 budget call", "Q4-Budget besprechen"), "Zoom", at(0, "14:00"), at(0, "14:45"))
	event("e2", "c2", l("Dentist", "Zahnarzt"), l("City center", "Innenstadt"), at(0, "17:15"), at(0, "18:00"))
	monday := -((int(now.Weekday()) + 6) % 7)
	for i, e := range []struct {
		day                    int
		cal, title, start, end string
	}{
		{0, "c1", "Sprint Planning", "09:30", "10:30"}, {0, "c1", l("Product review", "Produkt-Review"), "14:00", "15:00"},
		{1, "c1", l("1:1 with Sarah", "1:1 mit Sarah"), "10:00", "10:45"}, {1, "c2", l("Running", "Laufen"), "17:00", "18:00"},
		{2, "c1", "Design Critique", "11:00", "12:00"}, {3, "c1", "Roadmap Q1", "13:30", "14:30"},
		{4, "c1", l("Release check", "Release-Check"), "15:30", "16:30"}, {5, "c2", l("Market", "Wochenmarkt"), "10:00", "11:30"},
	} {
		if d := monday + e.day; d != 0 {
			event("w"+string(rune('a'+i)), e.cal, e.title, "", at(d, e.start), at(d, e.end))
		}
	}
	app.applyThemeChoice(themeLabelForPreset(preset))
	return app
}

func wtQuickRule(a *App, l func(en, de string) string) {
	var bot []backend.MessageHeader
	for i, s := range []string{"[Daily Digest] Nightly build OK #412", "[Daily Digest] Staging sync OK #411", "[Daily Digest] Backup report OK #410"} {
		bot = append(bot, backend.MessageHeader{ID: "b" + string(rune('1'+i)), AccountID: "acc1", FolderID: "f1", Folder: "INBOX", InInbox: true,
			From: "Monitoring <alerts@status.example>", Subject: s, Date: clockNow().Add(-time.Duration(i+1) * time.Hour).Format(time.RFC3339), Unread: i < 2})
	}
	a.messages = append(bot, a.messages...)
	a.SetMailChecked(0, true, false)
	a.SetMailChecked(1, true, false)
	a.OpenQuickRuleWizard()
}

func wtTriageReview(a *App, l func(en, de string) string) {
	a.cfg.Features.Triage = true
	a.cfg.Mailbox.TriageJobs = []config.TriageJob{config.DefaultTriageJob()}
	a.triageState = triage.State{Classifications: map[string]triage.Classification{}}
	present := map[string]jobs.Presence{}
	for _, s := range []struct {
		id, from, subject, action, reason, protected string
		conf                                         float64
	}{
		{"d1", "Mega Deals <deals@shop.example>", l("Today only: 50 % off everything", "Nur heute: 50 % auf alles"), config.TriageActTrash, l("Advertising, offer has expired", "Werbung, Angebot abgelaufen"), "", 0.98},
		{"d2", "Travel News <news@travel.example>", l("Last-minute offers for January", "Last-Minute-Angebote im Januar"), config.TriageActTrash, l("Newsletter", "Newsletter"), "", 0.93},
		{"d3", "CI <builds@ci.example>", l("Build 4711 passed", "Build 4711 erfolgreich"), config.TriageActRead, l("Automatic status mail", "Automatische Statusmail"), "", 0.96},
		{"d4", "Tracker <bot@tracker.example>", l("[OPS-311] Status: Done", "[OPS-311] Status: Erledigt"), config.TriageActArchive, l("Ticket is closed", "Ticket abgeschlossen"), "", 0.91},
		{"d5", "Alice Meyer <alice@acme.example>", l("Budget for Q1", "Budget für Q1"), config.TriageActStar, l("Needs a decision", "Entscheidung nötig"), "contact", 0.88},
	} {
		a.triageState.Classifications[s.id] = triage.Classification{MessageID: s.id, ThreadID: s.id, AccountID: "acc1", From: s.from, Subject: s.subject, Date: clockNow().Format(time.RFC3339),
			Suggestion: &triage.Suggestion{Action: s.action, Confidence: s.conf, Reason: s.reason, Protected: s.protected, Decision: triage.DecisionPending}}
		present[s.id] = jobs.Presence{InInbox: true, Unread: true}
	}
	a.triageRev = triageReviewUI{open: true, present: present, expanded: map[string]bool{config.TriageActTrash: true}, unchecked: map[string]bool{},
		runs: []triage.Run{{ID: "r1", Reason: "scheduled", StartedAt: clockNow().Add(-2 * time.Hour).Format(time.RFC3339), Scanned: 84, Suggested: 31, AICalls: 3, Applied: 22, Model: "ollama:qwen3"}}}
}

// wtIntegrations opens Settings → Devices & MCP with made-up MCP clients.
func wtIntegrations(a *App) {
	a.OpenSettings()
	s := &a.settings
	s.tab = settingsTabIntegrations
	s.mcpProbed = true
	s.mcpCmd = "/Applications/MailCove.app/Contents/MacOS/MailCove"
	s.mcpTargets = []mcpClientTarget{{ID: "claude-code", Name: "Claude Code"}, {ID: "claude-desktop", Name: "Claude Desktop"}, {ID: "cursor", Name: "Cursor"}}
	s.mcpInstalled = map[string]bool{"claude-code": true}
}

func wtMCP(a *App, l func(en, de string) string) {
	wtIntegrations(a)
	a.settings.mcpRestrictAccounts = true
	a.settings.mcpAccounts = []mcpAccountRow{{id: "acc1", label: "alex@acme.example", allowed: true}, {id: "acc2", label: l("private@example.org", "privat@example.org")}}
}

func wtInspector(a *App, _ func(en, de string) string) {
	a.setReaderMode(context.Background(), a.selectedMsg, 2)
	a.inspector = messageInspector{tab: 2, msgID: "m1", data: mailengine.MessageInspection{MessageID: "m1", HasRaw: true,
		AuthResults: "mx.acme.example; spf=pass smtp.mailfrom=acme.example; dkim=pass header.d=acme.example; dmarc=pass header.from=acme.example"}}
}
