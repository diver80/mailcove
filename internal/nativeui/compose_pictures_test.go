package nativeui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

type picturesController struct {
	DirectController
	err error
}

func (p *picturesController) ReadAllInlineImages(context.Context, string) (map[string]mailengine.InlineImage, error) {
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
		time.Sleep(20 * time.Millisecond)
		loop.drain()
		if app.composeOpen {
			t.Fatalf("%s: opened without the pictures", name)
		}
		dc.err = nil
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
	app.opts.Direct = &picturesController{}
	m := &backend.MessageDetail{BodyHtml: `<img src="cid:a@b">`, OriginalMissing: true}
	m.ID, m.Subject = "m1", "Old"
	app.OpenComposeForward(m)
	app.OpenComposeNew()
	time.Sleep(20 * time.Millisecond)
	loop.drain()
	if !app.composeOpen || app.composeReplyType == "forward" {
		t.Fatalf("replaced by the forward: %q", app.composeReplyType)
	}
}
