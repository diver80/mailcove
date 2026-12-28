package nativeui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

type picturesController struct {
	DirectController
	mu       sync.Mutex
	err      error
	gate     chan struct{} // if set, reading waits for it
	returned atomic.Int32
}

func (p *picturesController) fail(err error) {
	p.mu.Lock()
	p.err = err
	p.mu.Unlock()
}

func (p *picturesController) ReadAllInlineImages(context.Context, string) (map[string]mailengine.InlineImage, error) {
	defer p.returned.Add(1)
	if p.gate != nil {
		<-p.gate
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return map[string]mailengine.InlineImage{"a@b": {ContentType: "image/png", Data: []byte{0x89, 'P', 'N', 'G'}}}, p.err
}

// Forwarding or editing an old mail waits for its pictures, and does not go on without them.
func TestComposeWaitsForPicturesOnTheServer(t *testing.T) {
	msg := func() *backend.MessageDetail {
		m := &backend.MessageDetail{BodyHtml: `<p>x</p><img src="cid:a@b">`, BodyText: "x", OriginalMissing: true}
		m.ID, m.Subject = "m1", "Old"
		return m
	}
	for name, open := range map[string]func(*App){
		"forward": func(a *App) { a.OpenComposeForward(msg()) },
		"draft":   func(a *App) { a.OpenComposeFromDraft(msg()) },
	} {
		app, loop, _ := keymapApp(t)
		dc := &picturesController{err: errors.New("offline")}
		app.opts.Direct = dc
		open(app)
		if app.composeOpen {
			t.Fatalf("%s: opened before the pictures were there", name)
		}
		if !loop.waitUntil(t, 2*time.Second, func() bool { return hasToast(app, "nicht laden") }) {
			t.Fatalf("%s: no word about the missing pictures", name)
		}
		if app.composeOpen {
			t.Fatalf("%s: opened without the pictures", name)
		}
		dc.fail(nil)
		open(app)
		if !loop.waitUntil(t, 2*time.Second, func() bool { return app.composeOpen }) {
			t.Fatalf("%s: did not open", name)
		}
	}
	app, _, _ := keymapApp(t)
	if _, err := app.forwardedImages(context.Background(), &picturesController{err: errors.New("offline")}, "m1", `<img src="cid:a@b">`); err == nil {
		t.Fatal("a mail would be sent without its pictures")
	}
	if _, err := app.forwardedImages(context.Background(), &picturesController{err: errors.New("offline")}, "m1", `<p>x</p>`); err != nil {
		t.Fatal(err)
	}

	// The mail is deleted elsewhere while the user writes.
	if _, err := app.forwardedImages(context.Background(), &picturesController{}, "m1", `<img src="cid:a@b">`); err != nil {
		t.Fatal(err)
	}
	imgs, err := app.forwardedImages(context.Background(), &picturesController{err: errors.New("not_found")}, "m1", `<img src="cid:a@b">`)
	if err != nil || len(imgs) != 1 {
		t.Fatalf("the pictures loaded before are lost: %v %v", imgs, err)
	}
}

// A compose window opened while the pictures load is not replaced.
func TestLateForwardLeavesANewerComposeAlone(t *testing.T) {
	app, loop, _ := keymapApp(t)
	dc := &picturesController{gate: make(chan struct{})}
	app.opts.Direct = dc
	m := &backend.MessageDetail{BodyHtml: `<img src="cid:a@b">`, OriginalMissing: true}
	m.ID, m.Subject = "m1", "Old"
	app.OpenComposeForward(m)
	app.OpenComposeNew()
	dc.settle(t, loop)
	if !app.composeOpen || app.composeReplyType == "forward" {
		t.Fatalf("replaced by the forward: %q", app.composeReplyType)
	}
}

// settle lets the pictures arrive and what follows from that run.
func (p *picturesController) settle(t *testing.T, loop *uiLoop) {
	t.Helper()
	before := loop.queued.Load()
	close(p.gate)
	// The reader hands its result to the UI thread: wait for that update, not for a while.
	if !loop.waitUntil(t, 2*time.Second, func() bool { return p.returned.Load() > 0 && loop.queued.Load() > before }) {
		t.Fatal("the pictures were never read")
	}
	loop.drain()
}

// A forward whose pictures are not in what would be sent is neither sent nor saved as a draft:
// with the editor and in Markdown mode, with the undo countdown on and off. Once they are there
// it goes out.
func TestForwardWithoutItsPicturesIsNotSent(t *testing.T) {
	for _, md := range []bool{false, true} {
		for _, undo := range []int{0, 10} {
			t.Run(fmt.Sprintf("markdown %v undo %d", md, undo), func(t *testing.T) {
				app, loop, st := keymapApp(t)
				delay := undo
				app.cfg.App.UndoSendSeconds = &delay
				app.opts.Direct = &picturesController{}
				m := &backend.MessageDetail{BodyHtml: `<p>x</p><img src="cid:a@b">`, BodyText: "x"}
				m.ID, m.Subject = "m1", "Old"
				app.OpenComposeForward(m)
				if !loop.waitUntil(t, 2*time.Second, func() bool { return app.composeOpen }) {
					t.Fatal("did not open")
				}
				app.composeEditor = &fakeComposeEditorHost{ensured: true, outHTML: "<p>x</p>", outText: "x"}
				app.composeMD = md
				app.composeTo = "bob@example.com"
				if app.composeUsingWYSIWYG() == md {
					t.Fatalf("editor in use: %v", !md)
				}
				app.composePicsMissing = "m1" // they did not make it into the editor

				before := loop.queued.Load()
				app.requestComposeSend(context.Background(), app.buildComposeReq(false))
				if app.composeBusy || !app.composeOpen || !hasToast(app, "Nicht gesendet") && !hasToast(app, "Not sent") {
					t.Fatalf("busy %v, open %v, toasts %v", app.composeBusy, app.composeOpen, app.toasts)
				}
				app.composeSubject = "Fwd: changed" // something to save
				app.autoSaveDraft(context.Background(), app.composeSnapshot())
				app.SaveDraft(context.Background(), app.buildComposeReq(false), "saved")
				// The manual save answers through the UI thread; the others stop before any goroutine.
				if !loop.waitUntil(t, 3*time.Second, func() bool { return loop.queued.Load() > before && !app.composeBusy }) {
					t.Fatal("the save never came back")
				}
				if st.rpc.lastParams("compose.send") != nil || st.rpc.lastParams("compose.draft") != nil {
					t.Fatal("sent or saved without the pictures")
				}

				app.composePicsMissing = ""
				app.requestComposeSend(context.Background(), app.buildComposeReq(false))
				if !loop.waitUntil(t, 3*time.Second, func() bool { return st.rpc.lastParams("compose.send") != nil }) {
					t.Fatal("not sent although the pictures are there")
				}
			})
		}
	}
}

// The last step before the engine holds too, should a caller ever get past the first one.
func TestSendComposeItselfRefusesWithoutThePictures(t *testing.T) {
	app, loop, st := keymapApp(t)
	app.opts.Direct = &picturesController{}
	m := &backend.MessageDetail{BodyHtml: `<p>x</p><img src="cid:a@b">`, BodyText: "x"}
	m.ID, m.Subject = "m1", "Old"
	app.OpenComposeForward(m)
	if !loop.waitUntil(t, 2*time.Second, func() bool { return app.composeOpen }) {
		t.Fatal("did not open")
	}
	app.composeEditor = &fakeComposeEditorHost{ensured: true, outHTML: "<p>x</p>", outText: "x"}
	app.composeTo = "bob@example.com"
	app.composePicsMissing = "m1"
	before := loop.queued.Load()
	app.SendCompose(context.Background(), app.buildComposeReq(false))
	if !loop.waitUntil(t, 3*time.Second, func() bool { return loop.queued.Load() > before && !app.composeBusy }) {
		t.Fatal("the send never came back")
	}
	if st.rpc.lastParams("compose.send") != nil || st.rpc.lastParams("compose.draft") != nil {
		t.Fatal("sent or kept as a draft without the pictures")
	}
}

// A draft with embedded pictures opens with them as well, and is not saved while they are missing.
func TestDraftOpensWithItsPictures(t *testing.T) {
	app, loop, st := keymapApp(t)
	dc := &picturesController{gate: make(chan struct{})}
	app.opts.Direct = dc
	m := &backend.MessageDetail{BodyHtml: `<p>x</p><img src="cid:a@b">`, BodyText: "x"}
	m.ID, m.Subject = "d1", "Draft"
	app.OpenComposeFromDraft(m)
	if app.composeOpen {
		t.Fatal("opened before the pictures were read")
	}
	dc.settle(t, loop)
	if !app.composeOpen || !strings.Contains(app.composeBodyHTML, "data:image/png") || app.composePicturesPending() {
		t.Fatalf("open %v, pending %v: %s", app.composeOpen, app.composePicturesPending(), app.composeBodyHTML)
	}
	app.composeEditor = &fakeComposeEditorHost{ensured: true, outHTML: "<p>x</p><p>typed</p>", outText: "x typed"}
	app.composePicsMissing = "d1" // they did not make it into the editor
	before := loop.queued.Load()
	app.SaveDraft(context.Background(), app.buildComposeReq(false), "saved")
	if !loop.waitUntil(t, 3*time.Second, func() bool { return loop.queued.Load() > before && !app.composeBusy }) {
		t.Fatal("the save never came back")
	}
	if st.rpc.lastParams("compose.draft") != nil {
		t.Fatal("the draft was replaced by one without its pictures")
	}
	app.OpenComposeNew()
	if app.composePicturesPending() {
		t.Fatal("a new mail inherits the missing pictures of the last one")
	}
}

// Also a mail that is complete on this device opens only with its pictures: nobody can type
// before them, and without them there is no window to send from.
func TestForwardOfALocalMailWaitsForItsPictures(t *testing.T) {
	app, loop, _ := keymapApp(t)
	dc := &picturesController{gate: make(chan struct{})}
	dc.fail(errors.New("offline"))
	app.opts.Direct = dc
	m := &backend.MessageDetail{BodyHtml: `<p>x</p><img src="cid:a@b">`, BodyText: "x"}
	m.ID, m.Subject = "m1", "Old"
	app.OpenComposeForward(m)
	if app.composeOpen {
		t.Fatal("opened before the pictures were read")
	}
	dc.settle(t, loop)
	if app.composeOpen || !hasToast(app, "nicht laden") && !hasToast(app, "cannot be loaded") {
		t.Fatalf("open %v, toasts %v", app.composeOpen, app.toasts)
	}
	dc.fail(nil)
	app.OpenComposeForward(m)
	if !loop.waitUntil(t, 2*time.Second, func() bool { return app.composeOpen }) {
		t.Fatal("did not open")
	}
	if !strings.Contains(app.composeBodyHTML, "data:image/png") || app.composePicturesPending() {
		t.Fatalf("the editor starts without the pictures: %s", app.composeBodyHTML)
	}
}

// The user went on reading another mail while the pictures of the forward load.
func TestLateForwardDoesNotPopUpOverAnotherMail(t *testing.T) {
	app, loop, _ := keymapApp(t)
	dc := &picturesController{gate: make(chan struct{})}
	app.opts.Direct = dc
	m := &backend.MessageDetail{BodyHtml: `<img src="cid:a@b">`, OriginalMissing: true}
	m.ID, m.Subject = "m1", "Old"
	app.selectedMsg = m
	app.OpenComposeForward(m)
	other := &backend.MessageDetail{}
	other.ID = "m2"
	app.selectedMsg = other
	dc.settle(t, loop)
	if app.composeOpen {
		t.Fatal("a forward of the mail left behind opened by itself")
	}
}

// The user closed the mail while the pictures of the forward load: nothing opens either.
func TestLateForwardDoesNotPopUpAfterTheMailWasClosed(t *testing.T) {
	app, loop, _ := keymapApp(t)
	dc := &picturesController{gate: make(chan struct{})}
	app.opts.Direct = dc
	m := &backend.MessageDetail{BodyHtml: `<img src="cid:a@b">`, OriginalMissing: true}
	m.ID, m.Subject = "m1", "Old"
	app.selectedMsg, app.selectedID = m, "m1"
	app.OpenComposeForward(m)
	app.selectedMsg, app.selectedID = nil, ""
	dc.settle(t, loop)
	if app.composeOpen {
		t.Fatal("a forward of the mail left behind opened by itself")
	}
}

// The pictures fetched for a forward are in the editor when it opens: nobody can type before them.
func TestForwardOpensWithThePicturesItWaitedFor(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.opts.Direct = &picturesController{}
	m := &backend.MessageDetail{BodyHtml: `<p>x</p><img src="cid:a@b">`, BodyText: "x", OriginalMissing: true}
	m.ID, m.Subject = "m1", "Old"
	app.OpenComposeForward(m)
	if !loop.waitUntil(t, 2*time.Second, func() bool { return app.composeOpen }) {
		t.Fatal("did not open")
	}
	if !strings.Contains(app.composeBodyHTML, "data:image/png") || app.composePicsMissing != "" {
		t.Fatalf("the editor starts without the pictures (missing %q): %s", app.composePicsMissing, app.composeBodyHTML)
	}
}

func TestMissingPicturesAreExplained(t *testing.T) {
	for lang, want := range map[string]string{"de": "Weiterleitung neu öffnen", "en": "open the forward again"} {
		if got := localizeError(errPicturesMissing, lang); !strings.Contains(got, want) {
			t.Errorf("%s: %q", lang, got)
		}
	}
	// Whatever the cause, the user first learns that the attachments are on the server only.
	err := fmt.Errorf("%s: %w", backend.ErrCodeOriginalUnavailable, context.DeadlineExceeded)
	if got := localizeError(err, "en"); !strings.Contains(got, "on the mail server only") || !strings.Contains(got, "Timed out") {
		t.Errorf("timeout: %q", got)
	}
	err = fmt.Errorf("%s: %w", backend.ErrCodeOriginalUnavailable, errors.New("IMAP Verbindung zu imap.example.org:993 fehlgeschlagen: dial tcp: lookup imap.example.org: no such host"))
	if got := localizeError(err, "en"); !strings.Contains(got, "on the mail server only") || !strings.Contains(got, "Server not found") || strings.Contains(got, "Verbindung") {
		t.Errorf("offline: %q", got)
	}
}
