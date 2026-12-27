package nativeui

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/events"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/triage"
	"github.com/egoist/mygo"
)

func TestNotificationActionsForKinds(t *testing.T) {
	app := newAuditApp(t, nil)

	mailActs := app.notificationActions(alertMailPrefix + "m1")
	if len(mailActs) != 3 {
		t.Fatalf("mail actions = %+v, want 3", mailActs)
	}
	if mailActs[0].ID != notifyActionRead || mailActs[1].ID != notifyActionArchive || mailActs[2].ID != notifyActionTrash {
		t.Fatalf("mail action IDs = %+v", mailActs)
	}
	if !mailActs[2].Destructive || mailActs[0].Foreground || mailActs[1].Foreground || mailActs[2].Foreground {
		t.Fatalf("mail action flags = %+v", mailActs)
	}

	codeActs := app.notificationActions(alertCodePrefix + "m1")
	if len(codeActs) != 3 {
		t.Fatalf("code actions = %+v, want 3", codeActs)
	}
	if codeActs[0].ID != notifyActionCopyCode || codeActs[1].ID != notifyActionRead || codeActs[2].ID != notifyActionTrash {
		t.Fatalf("code action IDs = %+v", codeActs)
	}
	if !codeActs[2].Destructive || codeActs[0].Foreground {
		t.Fatalf("code action flags = %+v", codeActs)
	}

	if got := app.notificationActions(alertMailBatchPrefix + "123"); len(got) != 0 {
		t.Fatalf("batch actions = %+v, want none", got)
	}
	if got := app.notificationActions(alertCalPrefix + "e1"); len(got) != 0 {
		t.Fatalf("calendar actions = %+v, want none", got)
	}
	if got := app.notificationActions(alertMailPrefix); len(got) != 0 {
		t.Fatalf("empty mail suffix actions = %+v, want none", got)
	}
	if got := app.notificationActions(alertCodePrefix); len(got) != 0 {
		t.Fatalf("empty code suffix actions = %+v, want none", got)
	}
}

func TestBackgroundMailNotificationIncludesActions(t *testing.T) {
	app, _ := signInApp(t)

	codeOpts, ok := app.backgroundMailNotification(context.Background(), []mailengine.StoredMessage{
		{ID: "m1", From: "Example <no-reply@example.org>", Subject: "482913 is your sign-in code"},
	})
	if !ok || len(codeOpts.Actions) != 3 || codeOpts.Actions[0].ID != notifyActionCopyCode {
		t.Fatalf("code notification actions = %+v", codeOpts.Actions)
	}

	mailOpts, ok := app.backgroundMailNotification(context.Background(), []mailengine.StoredMessage{
		{ID: "m2", From: "Max", Subject: "Lunch"},
	})
	if !ok || len(mailOpts.Actions) != 3 || mailOpts.Actions[0].ID != notifyActionRead || mailOpts.Actions[1].ID != notifyActionArchive || mailOpts.Actions[2].ID != notifyActionTrash {
		t.Fatalf("mail notification actions = %+v", mailOpts.Actions)
	}

	batchOpts, ok := app.backgroundMailNotification(context.Background(), []mailengine.StoredMessage{
		{ID: "m2", From: "Max", Subject: "Lunch"},
		{ID: "m3", From: "Lea", Subject: "Dinner"},
	})
	if !ok || len(batchOpts.Actions) != 0 {
		t.Fatalf("batch notification actions = %+v, want none", batchOpts.Actions)
	}
}

type actionCaptureRPC struct {
	mu      sync.Mutex
	patches []struct {
		id    string
		patch backend.MessageActionsRequest
	}
}

func (*actionCaptureRPC) Connected() bool { return true }

func (r *actionCaptureRPC) Call(_ context.Context, method string, params any) (json.RawMessage, error) {
	if method == "messages.actions" {
		raw, _ := json.Marshal(params)
		var req struct {
			ID string `json:"id"`
			backend.MessageActionsRequest
		}
		_ = json.Unmarshal(raw, &req)
		r.mu.Lock()
		r.patches = append(r.patches, struct {
			id    string
			patch backend.MessageActionsRequest
		}{id: req.ID, patch: req.MessageActionsRequest})
		r.mu.Unlock()
		return json.RawMessage(`{"ok":true}`), nil
	}
	return json.RawMessage(`{}`), nil
}

func (r *actionCaptureRPC) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.patches)
}

func TestHandleNotificationActionDispatchesInBackground(t *testing.T) {
	rpc := &actionCaptureRPC{}
	cfg := config.Default()
	cfg.Language = "de"
	cfg.Mailbox.ReadOnly = false
	box := newCfgBox(cfg)
	bc := backend.New(backend.Options{
		Engine:     rpc,
		Events:     events.NewHub(),
		Store:      triage.NewStoreAt(t.TempDir()),
		LoadConfig: box.load,
		Version:    "test",
	})
	app := NewApp(Options{
		ConfigLoader: box.load,
		ConfigSaver:  box.save,
		Backend:      bc,
		Store:        triage.NewStoreAt(t.TempDir()),
	})
	t.Cleanup(app.msgReload.stop)
	uiCh := make(chan func(), 256)
	app.SetHooks(func(fn func()) { uiCh <- fn }, nil, nil, nil, nil)
	drainUI := func() {
		for {
			select {
			case fn := <-uiCh:
				fn()
			default:
				return
			}
		}
	}
	shown := false
	app.onShowMain = func() { shown = true }
	app.messages = []backend.MessageHeader{{ID: "m1", Unread: true, Folder: "INBOX"}}
	app.recentAlerts = []AlertItem{
		{ID: alertMailPrefix + "m1", Kind: "mail", MessageID: "m1"},
		{ID: alertMailPrefix + "m2", Kind: "mail", MessageID: "m2"},
	}

	released := make(chan struct{}, 3)
	release := func() { released <- struct{}{} }
	waitRelease := func() {
		t.Helper()
		for {
			select {
			case <-released:
				drainUI()
				return
			case fn := <-uiCh:
				fn()
			}
		}
	}

	// Mark read
	app.handleNotificationAction(alertMailPrefix+"m1", notifyActionRead, release)
	waitRelease()
	if shown {
		t.Fatal("background notification action must not show main window")
	}
	if len(app.recentAlerts) != 1 || app.recentAlerts[0].ID != alertMailPrefix+"m2" {
		t.Fatalf("alert not dismissed: %+v", app.recentAlerts)
	}

	// Archive
	app.handleNotificationAction(alertMailPrefix+"m2", notifyActionArchive, release)
	waitRelease()

	// Trash
	app.handleNotificationAction(alertMailPrefix+"m3", notifyActionTrash, release)
	waitRelease()

	if rpc.count() != 3 {
		t.Fatalf("got %d action calls, want 3", rpc.count())
	}
	rpc.mu.Lock()
	defer rpc.mu.Unlock()
	if rpc.patches[0].id != "m1" || rpc.patches[0].patch.Read == nil || !*rpc.patches[0].patch.Read {
		t.Fatalf("patch[0] = %+v, want m1 read=true", rpc.patches[0])
	}
	if rpc.patches[1].id != "m2" || !rpc.patches[1].patch.Archive {
		t.Fatalf("patch[1] = %+v, want m2 archive=true", rpc.patches[1])
	}
	if rpc.patches[2].id != "m3" || !rpc.patches[2].patch.Trash {
		t.Fatalf("patch[2] = %+v, want m3 trash=true", rpc.patches[2])
	}
	if shown {
		t.Fatal("background notification actions must never show main window")
	}
}

func TestHandleNotificationActionCopyCodeAndRelease(t *testing.T) {
	app, copied := signInApp(t)
	shown := false
	app.onShowMain = func() { shown = true }

	released := false
	app.handleNotificationAction(alertCodePrefix+"m1", notifyActionCopyCode, func() { released = true })
	app.waitFor(t, "release after clipboard copy", func() bool { return released })
	if len(*copied) != 1 || (*copied)[0] != "482913" {
		t.Fatalf("copied = %v at release time, want [482913] before KeepRunning releases", *copied)
	}
	if shown {
		t.Fatal("copy-code action must not open main window")
	}

	// Unknown action, non-mail ID, and read-only mode still release KeepRunning synchronously.
	app.recentAlerts = []AlertItem{{ID: alertMailPrefix + "m1", Kind: "mail", MessageID: "m1"}}
	var releases int
	app.handleNotificationAction(alertCalPrefix+"e1", notifyActionRead, func() { releases++ })
	app.handleNotificationAction(alertMailPrefix+"m1", "unknown", func() { releases++ })
	app.readOnly = true
	app.handleNotificationAction(alertMailPrefix+"m1", notifyActionTrash, func() { releases++ })
	if releases != 3 {
		t.Fatalf("releases = %d, want 3", releases)
	}
	if len(app.recentAlerts) != 1 {
		t.Fatalf("read-only mode should not dismiss alert, got %+v", app.recentAlerts)
	}
	// Keep mygo import referenced explicitly for NotificationAction type checks.
	var _ []mygo.NotificationAction = app.notificationActions(alertMailPrefix + "m1")
}
