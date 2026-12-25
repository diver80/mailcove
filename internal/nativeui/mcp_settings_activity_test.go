package nativeui

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
)

func TestMCPSettingsAllowedAccountsAndActivityFilter(t *testing.T) {
	app := newParityApp(t, nil, func(cfg *config.Config) {
		cfg.Language = "en"
		cfg.Direct.Accounts = []config.DirectAccount{
			{ID: "acc1", Name: "Work", Email: "me@work.example", Enabled: true},
			{ID: "acc2", Name: "Personal", Email: "me@home.example", Enabled: true},
		}
	})

	app.OpenSettings()
	app.settings.tab = settingsTabIntegrations
	app.winW, app.winH = 1280, 900

	tt := ui.NewTester(func() {
		app.winW, app.winH = 1280, 900
		app.renderSettingsModal()
	}, 900, 1200)
	tt.Frame()
	for _, want := range []string{"Allowed accounts", "Restrict access to selected email accounts", "View MCP activity →"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in Settings -> Devices & MCP: %v", want, tt.Texts())
		}
	}

	// Restrict to acc1 only: should mark settings dirty and persist on SaveSettings.
	app.settings.mcpRestrictAccounts = true
	for i := range app.settings.mcpAccounts {
		app.settings.mcpAccounts[i].allowed = app.settings.mcpAccounts[i].id == "acc1"
	}
	if !app.settingsDirty() {
		t.Fatal("changing MCP allowed accounts must mark settings dirty")
	}
	if !app.SaveSettings() {
		t.Fatalf("SaveSettings failed: %s", app.settings.err)
	}
	cfg, _ := app.box.load()
	if !cfg.MCP.RestrictAccounts || len(cfg.MCP.AllowedAccounts) != 1 || cfg.MCP.AllowedAccounts[0] != "acc1" {
		t.Fatalf("unexpected saved MCP config: %+v", cfg.MCP)
	}

	// Reopening Settings restores the persisted selection.
	app.OpenSettings()
	if !app.settings.mcpRestrictAccounts {
		t.Fatal("reopened Settings lost mcpRestrictAccounts")
	}
	if len(app.settings.mcpAccounts) != 2 || !app.settings.mcpAccounts[0].allowed || app.settings.mcpAccounts[1].allowed {
		t.Fatalf("reopened mcpAccounts mismatch: %+v", app.settings.mcpAccounts)
	}

	// Phone touch targets (>= 44pt) on View MCP activity button.
	app.settings.tab = settingsTabIntegrations
	phoneTT := ui.NewTester(func() {
		app.winW, app.winH = 380, 760
		app.isPhone()
		app.renderSettingsMCPSection()
	}, 380, 1400)
	phoneTT.Frame()
	if r, ok := phoneTT.Find("View MCP activity →"); !ok || r.H < 44 {
		t.Fatalf("phone View MCP activity button = %v (ok=%v), want H >= 44", r, ok)
	}

	// Jumping to MCP activity while Settings has unsaved edits must prompt instead of discarding them.
	app.winW, app.winH = 1280, 900
	app.isPhone()
	app.settings.mcpRestrictAccounts = false
	if !app.settingsDirty() {
		t.Fatal("expected settings to be dirty before OpenMCPActivity")
	}
	app.OpenMCPActivity(context.Background())
	if !app.settings.open || !app.direct.ux.settingsConfirmOpen || app.navID == "activity" {
		t.Fatalf("OpenMCPActivity discarded dirty settings: open=%v confirm=%v nav=%q", app.settings.open, app.direct.ux.settingsConfirmOpen, app.navID)
	}

	// Once Settings is clean, jumping to MCP activity sets mcpOnly and opens Activity view.
	app.discardSettings()
	app.OpenMCPActivity(context.Background())
	if app.navID != "activity" || !app.activity.mcpOnly || app.activity.triageOnly {
		t.Fatalf("OpenMCPActivity state: nav=%q mcpOnly=%v triageOnly=%v", app.navID, app.activity.mcpOnly, app.activity.triageOnly)
	}

	// Activity view renders MCP agents only chip and MCP read/attachment entries cleanly.
	app.activity.loaded = true
	app.activity.list = []mailengine.ActivityEntry{
		{
			ID: 1, At: time.Now(), Kind: mailengine.ActivityMCPRead,
			Source: mailengine.ActivityByMCP, SourceName: "get_attachment",
			AccountID: "acc1", Subject: "Invoice Q4", Peer: "billing@acme.example",
			Folder: "INBOX", Target: "invoice.pdf",
		},
	}
	actTT := ui.NewTester(func() {
		app.winW, app.winH = 1280, 900
		app.renderActivityWorkspace()
	}, 1000, 700)
	actTT.Frame()
	for _, want := range []string{"✓ MCP agents only", "Read attachment", "Invoice Q4", "Agent (MCP)"} {
		if !actTT.HasText(want) {
			t.Fatalf("Activity view missing %q: %v", want, actTT.Texts())
		}
	}
}
