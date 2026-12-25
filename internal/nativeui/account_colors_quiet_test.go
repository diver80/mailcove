package nativeui

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
)

func TestAccountColorDeterminismAndCustomOverride(t *testing.T) {
	app := NewApp(Options{})
	app.accounts = []backend.Account{
		{ID: "acc-work", Name: "Work"},
		{ID: "acc-priv", Name: "Private"},
		{ID: "acc-news", Name: "Newsletters"},
	}
	app.cfg.Direct.Accounts = []config.DirectAccount{
		{ID: "acc-work", Name: "Work"},
		{ID: "acc-priv", Name: "Private", Color: "#F7768E"},
		{ID: "acc-news", Name: "Newsletters"},
	}

	// Deterministic palette colors by account index for accounts without explicit hex.
	if got := app.accountColorHex("acc-work"); got != config.AccountColorPalette[0] {
		t.Fatalf("acc-work color = %q, want %q", got, config.AccountColorPalette[0])
	}
	if got := app.accountColorHex("acc-news"); got != config.AccountColorPalette[2] {
		t.Fatalf("acc-news color = %q, want %q", got, config.AccountColorPalette[2])
	}
	// Custom hex override is normalized and applied.
	if got := app.accountColorHex("acc-priv"); got != "#f7768e" {
		t.Fatalf("acc-priv color = %q, want #f7768e", got)
	}
	// Calling accountColor returns matching RGBA.
	c := app.accountColor("acc-priv")
	if c.R != 0xf7 || c.G != 0x76 || c.B != 0x8e {
		t.Fatalf("acc-priv RGB = (%d,%d,%d), want (247,118,142)", c.R, c.G, c.B)
	}
	// Resetting custom color to "" ("Auto") restores deterministic palette color.
	app.cfg.Direct.Accounts[1].Color = ""
	if got := app.accountColorHex("acc-priv"); got != config.AccountColorPalette[1] {
		t.Fatalf("acc-priv auto color = %q, want %q", got, config.AccountColorPalette[1])
	}
	// Unknown account ID still resolves deterministically.
	c1 := app.accountColorHex("acc-unknown-xyz")
	c2 := app.accountColorHex("acc-unknown-xyz")
	if c1 == "" || c1 != c2 {
		t.Fatalf("unknown account color not deterministic: %q vs %q", c1, c2)
	}
}

func TestQuietAccountSuppressesForegroundAndBackgroundNotifications(t *testing.T) {
	app := newParityApp(t, nil, func(cfg *config.Config) {
		cfg.Direct.Accounts = []config.DirectAccount{
			{ID: "acc-work", Name: "Work", Email: "work@example.org", IMAPHost: "imap.example.org", Enabled: true, Quiet: false},
			{ID: "acc-news", Name: "Newsletters", Email: "news@example.org", IMAPHost: "imap.example.org", Enabled: true, Quiet: true},
		}
	})
	app.notifyEnabled = true
	defer app.msgReload.stop()
	ctx := context.Background()

	// 1. Foreground mail.new for quiet account: suppressed, but still tracked in seenMails.
	quietPayload, _ := json.Marshal(newMailPayload{
		AccountID: "acc-news",
		Count:     1,
		Messages: []backend.MessageHeader{
			{ID: "m-q1", AccountID: "acc-news", From: "Shop <promo@example.org>", Subject: "Sale!"},
		},
	})
	app.handleNewMail(ctx, quietPayload)
	app.drainUI()
	if len(app.ai) != 0 {
		t.Fatalf("quiet account must not push foreground alert, got %+v", app.ai)
	}
	if !app.seenMails["m-q1"] {
		t.Fatal("quiet account message must still be marked seen")
	}

	// 2. Payload omitting AccountID on MessageHeader inherits payload AccountID.
	quietPayload2, _ := json.Marshal(newMailPayload{
		AccountID: "acc-news",
		Count:     1,
		Messages: []backend.MessageHeader{
			{ID: "m-q2", From: "Shop <promo@example.org>", Subject: "Sale 2!"},
		},
	})
	app.handleNewMail(ctx, quietPayload2)
	app.drainUI()
	if len(app.ai) != 0 {
		t.Fatalf("quiet account (inherited accountId) must not push alert, got %+v", app.ai)
	}

	// 3. Mixed batch (quiet + normal): only normal mail raises alert.
	mixedPayload, _ := json.Marshal(newMailPayload{
		Count: 2,
		Messages: []backend.MessageHeader{
			{ID: "m-q3", AccountID: "acc-news", From: "Shop <promo@example.org>", Subject: "Sale 3"},
			{ID: "m-w1", AccountID: "acc-work", From: "Boss <boss@example.org>", Subject: "Quarterly review"},
		},
	})
	app.handleNewMail(ctx, mixedPayload)
	app.drainUI()
	if len(app.ai) != 1 || app.ai[0].MessageID != "m-w1" || app.ai[0].Body != "Quarterly review" {
		t.Fatalf("expected single alert for normal account, got %+v", app.ai)
	}

	// 4. Background notification path: quiet-only messages produce no notification.
	quietMsgs := []mailengine.StoredMessage{
		{ID: "bg-q1", AccountID: "acc-news", From: "Shop <promo@example.org>", Subject: "Quiet BG"},
	}
	if opts, ok := app.backgroundMailNotification(context.Background(), quietMsgs); ok {
		t.Fatalf("quiet-only background messages must not notify, got %+v", opts)
	}

	// 5. Background notification path: mixed batch notifies only for non-quiet mail.
	mixedBG := []mailengine.StoredMessage{
		{ID: "bg-q2", AccountID: "acc-news", From: "Shop <promo@example.org>", Subject: "Quiet BG"},
		{ID: "bg-w1", AccountID: "acc-work", From: "Boss <boss@example.org>", Subject: "Important BG"},
	}
	opts, ok := app.backgroundMailNotification(context.Background(), mixedBG)
	if !ok || opts.ID != alertMailPrefix+"bg-w1" || opts.Body != "Important BG" {
		t.Fatalf("expected single background notification for normal mail, got %+v ok=%v", opts, ok)
	}
}

func TestQuietAccountExcludedFromUnreadCountAndTrayBadge(t *testing.T) {
	app := NewApp(Options{})
	app.engineReady = true
	app.cfg.Direct.Accounts = []config.DirectAccount{
		{ID: "acc-work", Name: "Work", Quiet: false},
		{ID: "acc-news", Name: "Newsletters", Quiet: true},
	}
	app.accounts = []backend.Account{
		{ID: "acc-work", Name: "Work", Quiet: false},
		{ID: "acc-news", Name: "Newsletters", Quiet: true},
	}
	app.navID = "focus"
	app.messages = []backend.MessageHeader{
		{ID: "m1", AccountID: "acc-work", Unread: true, Subject: "Work 1"},
		{ID: "m2", AccountID: "acc-news", Unread: true, Subject: "Newsletter 1"},
		{ID: "m3", AccountID: "acc-news", Unread: true, Subject: "Newsletter 2"},
		{ID: "m4", AccountID: "acc-work", Unread: false, Flagged: true, Subject: "Starred"},
	}
	app.totalMessages = 4

	// Focus list shows all 4 items, but global unreadCount / TrayTitle excludes the 2 quiet unread mails.
	if got := app.focusCount(); got != 4 {
		t.Fatalf("focusCount() = %d, want 4", got)
	}
	if got := app.unreadCount(); got != 1 {
		t.Fatalf("unreadCount() = %d, want 1 (excluding quiet account)", got)
	}
	if title := app.TrayTitle(); title != "● 1" {
		t.Fatalf("TrayTitle() = %q, want %q", title, "● 1")
	}

	// applyMessageLoad in Focus also sets focusUnread excluding quiet accounts.
	app.msgLoadSeq = 1
	app.applyMessageLoad(messageLoad{seq: 1, navID: "focus"}, app.messages, 4)
	if app.focusUnread != 1 || app.focusTotal != 4 {
		t.Fatalf("after applyMessageLoad: focusUnread=%d focusTotal=%d, want 1 and 4", app.focusUnread, app.focusTotal)
	}

	// Marking a quiet-account mail read must NOT decrement focusUnread below 1.
	app.setLocalRead("m2", true)
	if app.focusUnread != 1 {
		t.Fatalf("marking quiet mail read changed focusUnread to %d, want 1", app.focusUnread)
	}

	// Removing a quiet-account mail must NOT decrement focusUnread.
	app.removeListedMessages("m3")
	if app.focusUnread != 1 {
		t.Fatalf("removing quiet mail changed focusUnread to %d, want 1", app.focusUnread)
	}

	// Marking the normal account mail read decrements focusUnread to 0.
	app.setLocalRead("m1", true)
	if app.focusUnread != 0 || app.unreadCount() != 0 {
		t.Fatalf("after reading normal mail: focusUnread=%d unreadCount=%d, want 0", app.focusUnread, app.unreadCount())
	}
	if title := app.TrayTitle(); title != "●" {
		t.Fatalf("TrayTitle() = %q, want %q", title, "●")
	}
}

func TestDirectAccountFormColorAndQuietRoundTrip(t *testing.T) {
	app := newParityApp(t, struct{ DirectController }{}, func(cfg *config.Config) {
		cfg.Language = "en"
		cfg.Direct.Accounts = []config.DirectAccount{
			{
				ID:       "acc-1",
				Name:     "Newsletters",
				Email:    "news@example.org",
				IMAPHost: "imap.example.org",
				IMAPPort: 993,
				IMAPTLS:  "tls",
				SMTPHost: "smtp.example.org",
				SMTPPort: 465,
				SMTPTLS:  "tls",
				Color:    "#bb9af7",
				Quiet:    true,
				Enabled:  true,
			},
		}
	})

	// 1. Editing an existing account loads Color and Quiet into the form.
	app.editDirectAccount("acc-1")
	if app.direct.accColor != "#bb9af7" || !app.direct.accQuiet {
		t.Fatalf("editDirectAccount loaded color=%q quiet=%v, want #bb9af7 and true", app.direct.accColor, app.direct.accQuiet)
	}
	acc, _, err := app.buildDirectAccountFromForm()
	if err != nil {
		t.Fatalf("buildDirectAccountFromForm: %v", err)
	}
	if acc.Color != "#bb9af7" || !acc.Quiet {
		t.Fatalf("built account mismatch: color=%q quiet=%v", acc.Color, acc.Quiet)
	}

	// 2. Clicking a color swatch, Auto reset, and Quiet toggle on Desktop & Phone.
	app.direct.accounts = []mailengine.AccountSyncStatus{
		{AccountID: "acc-1", Name: "Newsletters", Email: "news@example.org", Color: "#bb9af7", Quiet: true, Enabled: true, State: "idle", MessageCount: 42},
	}

	// Desktop render
	ttDesk := ui.NewTester(app.reactiveTestView(func() {
		app.winW, app.winH = 900, 800
		app.renderDirectMailTab()
	}), 900, 1200)
	ttDesk.Frame()
	if !ttDesk.HasText("Quiet") || !ttDesk.HasText("Account Color") || !ttDesk.HasText("Quiet inbox (no notifications or unread badge)") {
		t.Fatalf("desktop account tab missing color/quiet UI: %v", ttDesk.Texts())
	}
	mustClick(t, ttDesk, "Auto")
	if app.direct.accColor != "" {
		t.Fatalf("clicking Auto should reset accColor, got %q", app.direct.accColor)
	}
	mustClick(t, ttDesk, "#73daca")
	if app.direct.accColor != "#73daca" {
		t.Fatalf("clicking swatch should set accColor to #73daca, got %q", app.direct.accColor)
	}

	// Phone render (380pt width) — must fit with zero clipping and ≥44pt targets.
	ttPhone := ui.NewTester(app.reactiveTestView(func() {
		app.winW, app.winH = 380, 800
		app.renderDirectMailTab()
	}), 380, 1400)
	ttPhone.Frame()
	if !ttPhone.HasText("Quiet") || !ttPhone.HasText("Account Color") || !ttPhone.HasText("Quiet inbox") {
		t.Fatalf("phone account tab missing color/quiet UI: %v", ttPhone.Texts())
	}
	assertNoClipping(t, ttPhone, 380, "phone direct mail tab with color & quiet")
	if swRect, ok := ttPhone.Find("#73daca"); !ok || swRect.W < 43.5 || swRect.H < 43.5 {
		t.Fatalf("phone color swatch touch target < 44pt: ok=%v rect=%+v", ok, swRect)
	}

	// Resetting form clears color and quiet.
	app.resetDirectAccountForm()
	if app.direct.accColor != "" || app.direct.accQuiet {
		t.Fatalf("resetDirectAccountForm left color=%q quiet=%v", app.direct.accColor, app.direct.accQuiet)
	}
}

func TestAccountColorsAndQuietRenderDesktopAndPhone(t *testing.T) {
	app := newParityApp(t, struct{ DirectController }{}, func(cfg *config.Config) {
		cfg.Language = "en"
		cfg.Direct.Accounts = []config.DirectAccount{
			{ID: "acc-work", Name: "Work", Email: "work@example.org", Color: "#7aa2f7", Quiet: false, Enabled: true},
			{ID: "acc-news", Name: "Newsletters", Email: "news@example.org", Color: "#e0af68", Quiet: true, Enabled: true},
		}
	})
	app.engineReady = true
	app.accountsLoaded = true
	nowISO := time.Now().UTC().Format(time.RFC3339)

	// Single-account mode must NOT enable multi-account color bars.
	app.accounts = []backend.Account{{ID: "acc-work", Name: "Work", Color: "#7aa2f7"}}
	app.navID = "focus"
	if app.isUnifiedMultiAccountView() {
		t.Fatal("single-account user must not see multi-account color bars")
	}

	// Multi-account mode enables unified color bars in Focus/Recent/Search-everywhere, not in folder view.
	app.accounts = []backend.Account{
		{ID: "acc-work", Name: "Work", Color: "#7aa2f7", Quiet: false, Identities: []backend.AccountIdentity{{ID: "id1", Email: "work@example.org", Name: "Work"}}},
		{ID: "acc-news", Name: "Newsletters", Color: "#e0af68", Quiet: true, Identities: []backend.AccountIdentity{{ID: "id2", Email: "news@example.org", Name: "News"}}},
	}
	app.folders = []backend.Folder{
		{ID: "f-work", AccountID: "acc-work", AccountName: "Work", Name: "INBOX", Path: "INBOX", Type: "inbox", UnreadCount: 1},
		{ID: "f-news", AccountID: "acc-news", AccountName: "Newsletters", Name: "INBOX", Path: "INBOX", Type: "inbox", UnreadCount: 2},
	}
	app.messages = []backend.MessageHeader{
		{ID: "m1", AccountID: "acc-work", FolderID: "f-work", Folder: "INBOX", Subject: "Project Update", From: "Alice <alice@example.org>", Date: nowISO, Unread: true},
		{ID: "m2", AccountID: "acc-news", FolderID: "f-news", Folder: "INBOX", Subject: "Weekly Digest", From: "Digest <digest@example.org>", Date: nowISO, Unread: true},
	}
	if !app.isUnifiedMultiAccountView() {
		t.Fatal("multi-account Focus view should enable per-account color bars")
	}
	app.navID = "folder:f-work"
	if app.isUnifiedMultiAccountView() {
		t.Fatal("single-folder view should not enable multi-account color bars")
	}
	app.navID = "focus"

	// Desktop render: mail workspace, sidebar folder sections, and compose From: selector.
	ttMail := ui.NewTester(func() {
		app.winW, app.winH = 1100, 760
		app.renderMailWorkspace()
	}, 1100, 760)
	ttMail.Frame()
	if !ttMail.HasText("Project Update") || !ttMail.HasText("Weekly Digest") {
		t.Fatalf("desktop mail workspace missing messages: %v", ttMail.Texts())
	}

	ttFolders := ui.NewTester(func() {
		app.winW, app.winH = 260, 600
		app.renderFolderSections()
	}, 260, 600)
	ttFolders.Frame()
	if !ttFolders.HasText("Work") || !ttFolders.HasText("Newsletters") {
		t.Fatalf("desktop sidebar missing accounts: %v", ttFolders.Texts())
	}

	app.OpenComposeNew()
	ttCompose := ui.NewTester(func() {
		app.winW, app.winH = 760, 680
		app.renderComposeContent(true)
	}, 760, 680)
	ttCompose.Frame()
	if !ttCompose.HasText("From:") {
		t.Fatalf("compose missing From: selector: %v", ttCompose.Texts())
	}
	app.closeCompose()

	// Phone render: mailboxes screen (account color dots + Quiet badge) & unified list (color bars).
	ttPhoneBoxes := ui.NewTester(func() {
		app.winW, app.winH = 380, 800
		app.renderPhoneMailboxes()
	}, 380, 800)
	ttPhoneBoxes.Frame()
	if !ttPhoneBoxes.HasText("Work") || !ttPhoneBoxes.HasText("Newsletters") || !ttPhoneBoxes.HasText("Quiet") {
		t.Fatalf("phone mailboxes missing account/quiet indicator: %v", ttPhoneBoxes.Texts())
	}
	assertNoClipping(t, ttPhoneBoxes, 380, "phone mailboxes with account colors & quiet badge")

	ttPhoneList := ui.NewTester(func() {
		app.winW, app.winH = 380, 800
		app.renderPhoneList()
	}, 380, 800)
	ttPhoneList.Frame()
	if !ttPhoneList.HasText("Project Update") || !ttPhoneList.HasText("Weekly Digest") {
		t.Fatalf("phone list missing messages: %v", ttPhoneList.Texts())
	}
	assertNoClipping(t, ttPhoneList, 380, "phone unified mail list with account colors")
}
