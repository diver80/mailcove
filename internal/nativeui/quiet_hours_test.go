package nativeui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
)

type unreadDirect struct {
	DirectController
	unread map[string]bool
}

func (u *unreadDirect) StillUnread(context.Context, []string) (map[string]bool, error) {
	return u.unread, nil
}

func setClock(t *testing.T, hour int) {
	t.Helper()
	clockNow = func() time.Time { return time.Date(2026, 12, 25, hour, 0, 0, 0, time.Local) }
	t.Cleanup(func() { clockNow = time.Now })
}

func TestQuietHoursHoldMailsForOneSummary(t *testing.T) {
	direct := &unreadDirect{unread: map[string]bool{"m1": true, "m3": true}}
	app := newAuditApp(t, direct)
	app.cfg.App.QuietHours = config.QuietHours{Enabled: true, Start: "22:00", End: "07:00", SkipAccounts: []string{"work"}}
	mail := func(id, acc string) backend.MessageHeader {
		return backend.MessageHeader{ID: id, AccountID: acc, From: "Erika <e@example.org>", Subject: "Mail " + id, Date: "2026-12-25T2" + id[1:] + ":00:00Z"}
	}

	setClock(t, 23)
	app.notifyNewMail([]backend.MessageHeader{mail("m1", "home"), mail("m2", "home")})
	app.notifyNewMail([]backend.MessageHeader{mail("m3", "home")})
	app.releaseHeldMails()
	if len(app.recentAlerts) != 0 {
		t.Fatalf("alert in quiet hours: %+v", app.recentAlerts)
	}
	app.notifyNewMail([]backend.MessageHeader{mail("w1", "work"), mail("m4", "home")})
	if len(app.recentAlerts) != 1 || app.recentAlerts[0].MessageID != "w1" {
		t.Fatalf("an excluded account notifies: %+v", app.recentAlerts)
	}

	setClock(t, 7)
	app.releaseHeldMails()
	app.waitFor(t, "summary", func() bool { return len(app.recentAlerts) == 2 })
	if al := app.recentAlerts[0]; al.Title != "2 neue E-Mails" || al.Body != "Mail m3" {
		t.Errorf("only what is still unread: %+v", al)
	}
	app.releaseHeldMails()
	app.drain()
	if len(app.recentAlerts) != 2 || len(app.heldMails) != 0 {
		t.Error("one summary only")
	}

	// Switched off meanwhile: no summary.
	setClock(t, 23)
	app.notifyNewMail([]backend.MessageHeader{mail("m5", "home")})
	app.notifyEnabled = false
	setClock(t, 8)
	app.releaseHeldMails()
	if len(app.recentAlerts) != 2 || len(app.heldMails) != 0 {
		t.Error("notifications are off")
	}
}

func TestQuietHoursSettings(t *testing.T) {
	for _, w := range []int{360, 900} {
		app := newAuditApp(t, nil)
		app.cfg.Direct.Accounts = []config.DirectAccount{{ID: "home", Name: "Zuhause"}, {ID: "work", Name: "Arbeit"}}
		cfg, _ := app.box.load()
		cfg.Direct.Accounts = app.cfg.Direct.Accounts
		if err := app.box.save(cfg); err != nil {
			t.Fatal(err)
		}
		app.OpenSettings()
		tt := ui.NewTester(app.reactiveTestView(func() {
			app.winW, app.winH = float32(w), 740
			app.renderSettingsBody()
		}), float32(w), 2400)
		tt.Frame()
		if strings.Contains(strings.Join(tt.Texts(), "|"), "Beginnt am") {
			t.Error("details are shown while quiet hours are off")
		}
		for _, label := range []string{"Neue Mails zu festen Zeiten nicht melden", "Mi", "Arbeit"} {
			if r, ok := tt.Find(label); !ok || r.X+r.W > float32(w) {
				t.Errorf("%d: %q is cut off: %+v", w, label, r)
			}
			if err := tt.Click(label); err != nil {
				t.Fatalf("%d: %v (%v)", w, err, tt.Texts())
			}
			app.drain()
			tt.Frame()
		}
		saved, _ := app.box.load()
		q := saved.App.QuietHours
		if !q.Enabled || q.OnDay(time.Wednesday) || !q.OnDay(time.Thursday) || len(q.SkipAccounts) != 1 || q.SkipAccounts[0] != "work" {
			t.Errorf("%d: saved %+v", w, q)
		}
	}
}

func TestToggleQuietDayKeepsOne(t *testing.T) {
	q := config.QuietHours{Days: []int{6}}
	if toggleQuietDay(&q, 6); len(q.Days) != 1 {
		t.Error("no day would mean every day")
	}
	if toggleQuietDay(&q, 0); len(q.Days) != 2 {
		t.Errorf("%v", q.Days)
	}
}

func TestBackgroundSummaryOfFullList(t *testing.T) {
	app := newAuditApp(t, nil)
	opts, ok := app.backgroundMailNotification(context.Background(), make([]mailengine.StoredMessage, mailengine.MaxNewInboxMail))
	if !ok || opts.Title != "50+ neue E-Mails" {
		t.Errorf("%+v", opts)
	}
}
