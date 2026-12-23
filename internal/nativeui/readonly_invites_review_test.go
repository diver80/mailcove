package nativeui

import (
	"testing"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/egoist/mygo/ui"
)

// Review fix round 2026-12-23 (stream C): read-only mode in the invite banner and the Settings
// checkbox (02-security F4, 03-engine H1, 01-ux H2).

func inviteBannerTester(app *parityApp, msg *backend.MessageDetail) *ui.Tester {
	return ui.NewTester(func() {
		ui.DynamicOn(func() uint64 { return app.revSignal().Get() }, func(_ uint64) {
			app.renderICSBanner(msg)
		})
	}, 900, 600)
}

// TestInviteRSVPHiddenInReadOnly: in read-only mode the invite shows a hint instead of
// Accept/Tentative/Decline/Import, which would send an iTIP reply or write a calendar.
func TestInviteRSVPHiddenInReadOnly(t *testing.T) {
	app := newParityApp(t, &directFake{}, func(cfg *config.Config) {
		cfg.Direct.Mode = config.EngineDirect
		cfg.Mailbox.ReadOnly = true
	})
	app.readOnly = true
	msg := &backend.MessageDetail{
		MessageHeader: backend.MessageHeader{ID: "m-ics", Subject: "Kickoff", From: "Max <max@beispiel.de>"},
		HasICS:        true,
		ICSInvite:     &backend.CalendarEvent{Title: "Kickoff Meeting", Start: "2030-01-02T14:00:00Z", Organizer: "max@beispiel.de"},
	}
	tt := inviteBannerTester(app, msg)
	tt.Frame()
	for _, label := range []string{"Zusagen", "Vielleicht", "Absagen", "Nur übernehmen"} {
		if _, ok := tt.Find(label); ok {
			t.Fatalf("read-only: %q must not be offered; texts=%v", label, tt.Texts())
		}
	}
	if !hasTextContaining(tt, "Read-Only-Modus: Zusagen, Absagen und Übernehmen sind gesperrt") {
		t.Fatalf("read-only hint missing; texts=%v", tt.Texts())
	}

	// Writable again: the RSVP row is back.
	app.readOnly = false
	app.NotifyUI()
	tt.Frame()
	for _, label := range []string{"Zusagen", "Vielleicht", "Absagen", "Nur übernehmen"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("writable: %q missing; texts=%v", label, tt.Texts())
		}
	}
	if hasTextContaining(tt, "Read-Only-Modus: Zusagen") {
		t.Fatal("writable: read-only hint must be gone")
	}
}

// TestSettingsReadOnlyCheckboxFollowsRealState: when read-only changes underneath an open
// Settings dialog (e.g. the first account was added in its accounts tab), the untouched checkbox
// shows the real state, does not count as an unsaved edit, and Save does not undo the change.
func TestSettingsReadOnlyCheckboxFollowsRealState(t *testing.T) {
	app := newParityApp(t, nil, func(cfg *config.Config) { cfg.Mailbox.ReadOnly = true })
	app.readOnly = true
	app.OpenSettings()
	if !app.settings.readOnlyOn {
		t.Fatal("checkbox must start checked")
	}
	// The flag goes off underneath (config reload → applyConfig).
	cfg, _ := app.box.load()
	cfg.Mailbox.ReadOnly = false
	_ = app.box.save(cfg)
	app.applyConfig(cfg)
	app.syncSettingsReadOnly()
	if app.settings.readOnlyOn {
		t.Fatal("checkbox still shows read-only on although it is off")
	}
	if app.settingsDirty() {
		t.Fatal("following the real state must not count as an unsaved edit")
	}

	// A user toggle wins over a later outside change and is saved.
	app.settings.readOnlyOn = true
	cfg.Mailbox.ReadOnly = false
	app.applyConfig(cfg)
	app.syncSettingsReadOnly()
	if !app.settings.readOnlyOn {
		t.Fatal("the user's own toggle must be kept")
	}
	if !app.SaveSettings() {
		t.Fatalf("save failed: %s", app.settings.err)
	}
	if got, _ := app.box.load(); !got.Mailbox.ReadOnly {
		t.Fatal("the user's read-only choice was not saved")
	}
}
