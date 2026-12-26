package nativeui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

type fakeInspectDirect struct {
	DirectController
	mu    sync.Mutex // the app calls from goroutines
	in    mailengine.MessageInspection
	fail  bool // once
	saved []string
}

func (f *fakeInspectDirect) InspectMessage(_ context.Context, id string) (mailengine.MessageInspection, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		f.fail = false
		return mailengine.MessageInspection{}, errors.New("offline")
	}
	f.in.MessageID = id
	return f.in, nil
}

func (f *fakeInspectDirect) ReadMessageSource(_ context.Context, id string) (mailengine.MessageSource, error) {
	return mailengine.MessageSource{MessageID: id, RawSource: "Subject: x\n\nraw body"}, nil
}

func (f *fakeInspectDirect) ReadMessagePart(_ context.Context, _, path string) (mailengine.AttachmentPreviewData, error) {
	return mailengine.AttachmentPreviewData{Name: "report.pdf", ContentType: "text/html", Data: []byte("<p>part " + path + "</p>")}, nil
}

func (f *fakeInspectDirect) SaveMessagePart(_ context.Context, _, path string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saved = append(f.saved, path)
	return "/x/part-" + path + ".html", nil
}

func (f *fakeInspectDirect) savedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.saved)
}

func TestMessageInspectorTabs(t *testing.T) {
	origOpen, origReveal := openLocalFileFn, revealLocalFileFn
	defer func() { openLocalFileFn, revealLocalFileFn = origOpen, origReveal }()
	openLocalFileFn = func(p string) error { t.Errorf("opened %s", p); return nil }
	revealLocalFileFn = func(string) error { return nil }

	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.Local)
	dc := &fakeInspectDirect{fail: true, in: mailengine.MessageInspection{
		HasRaw: true,
		Parts: []mailengine.MailPart{
			{ContentType: "multipart/mixed", Container: true},
			{Path: "1", Depth: 1, ContentType: "text/html", Encoding: "quoted-printable", Size: 2048},
			{Path: "2", Depth: 1, ContentType: "application/x-msdownload", Name: "setup.exe", Size: 9},
		},
		Hops: []mailengine.MailHop{
			{Name: "laptop", IP: "192.0.2.7", By: "mail.a.example", Time: at},
			{Name: "bank.example", Host: "mail.a.example", IP: "192.0.2.1", By: "mx.b.example", Time: at.Add(90 * time.Minute), Delay: 90 * time.Minute, HasDelay: true, Verified: true},
		},
		AuthResults: "mx.b.example; spf=softfail smtp.mailfrom=x@a.example; dkim=pass header.d=a.example; dmarc=pass header.from=a.example",
	}}
	app := newParityApp(t, dc, nil)
	t.Cleanup(app.msgReload.stop)
	app.rpc.detail = map[string]any{"subject": "Hi", "from": "Ann <ann@a.example>", "bodyText": "Hello"}
	app.HandleNotificationClick(alertMailPrefix + "m1")
	app.waitFor(t, "the mail", func() bool { return app.selectedMsg != nil })
	tt := app.phoneTester()
	app.setReaderMode(context.Background(), app.selectedMsg, 2)
	app.notifyUI()
	app.waitFor(t, "the source", func() bool { tt.Frame(); return hasTextContaining(tt, "raw body") })

	show := func(tab string, wants ...string) {
		t.Helper()
		mustClick(t, tt, tab)
		app.waitFor(t, tab, func() bool { tt.Frame(); return !app.inspector.busy && hasTextContaining(tt, wants[0]) })
		for _, w := range wants {
			if !hasTextContaining(tt, w) {
				t.Errorf("%s: %q is missing in %q", tab, w, tt.Texts())
			}
		}
		assertNoClipping(t, tt, 380, tab)
	}
	show("Zustellweg", "offline")
	mustClick(t, tt, "Erneut versuchen")
	app.waitFor(t, "the second try", func() bool { tt.Frame(); return hasTextContaining(tt, "mx.b.example") })
	show("Zustellweg", "Nicht belegt", "von 192.0.2.7, nennt sich laptop", "von mail.a.example (192.0.2.1), nennt sich bank.example",
		"nach 1 h 30 min (laut nicht belegter Uhrzeit)", "Insgesamt unterwegs: 1 h 30 min (laut")
	show("Echtheit", "Der Absender a.example ist bestätigt.", "softfail", "darf nicht für a.example senden", "Die Signatur von a.example ist gültig")
	show("Teile", "1 · text/html", "setup.exe", "2.0 KB", "quoted-printable")

	mustClick(t, tt, "Ansehen") // only the text part has it
	app.waitFor(t, "the preview", func() bool { tt.Frame(); return app.attPreview.open && !app.attPreview.loading })
	for _, s := range tt.Texts() {
		if strings.Contains(s, "Öffnen") {
			t.Errorf("the preview of a part offers %q", s)
		}
	}
	app.attPreview.open = false
	app.saveMailPart(context.Background(), "m1", "1")
	app.waitFor(t, "the toast", func() bool { return dc.savedCount() == 1 && len(app.toasts) > 0 })
}

func TestMessageInspectorWithoutProof(t *testing.T) {
	app := newParityApp(t, &fakeInspectDirect{}, nil)
	app.selectedMsg = &backend.MessageDetail{MessageHeader: backend.MessageHeader{ID: "m1", From: "Bank <a@bank.example>"}}
	for _, c := range []struct {
		in   mailengine.MessageInspection
		want string
	}{
		{mailengine.MessageInspection{UntrustedAuth: true}, "nicht sicher"},
		{mailengine.MessageInspection{}, "kein Prüfergebnis"},
		{mailengine.MessageInspection{AuthResults: "mx; none"}, "kein lesbares Ergebnis"},
		{mailengine.MessageInspection{AuthResults: "mx; dmarc/1 = fail header.from=bank.example; dkim=pass header.d=bank.example"}, "ist nicht bestätigt."},
		{mailengine.MessageInspection{AuthResults: "mx; dkim=timeout header.d=bank.example"}, "Kein klares Ergebnis"},
		{mailengine.MessageInspection{AuthResults: "mx; dmarc=fail header.from=bank.example"}, "Der Absender bank.example ist nicht bestätigt."},
		{mailengine.MessageInspection{AuthResults: "mx; dmarc=pass header.from=evil.example"}, "Der Absender bank.example ist nicht bestätigt."},
	} {
		tt := ui.NewTester(func() { app.renderMailAuth(app.selectedMsg, c.in) }, 380, 700)
		tt.Frame()
		if !hasTextContaining(tt, c.want) {
			t.Errorf("%+v: %q is missing in %q", c.in, c.want, tt.Texts())
		}
	}
}

func TestAuthChecks(t *testing.T) {
	got := authChecks(`mx.b.example 1; spf = none (x; dkim=pass) smtp.mailfrom="a;dmarc=pass"@a.example; dkim/1=fail reason="bad" header.i=@S.a.example; arc=pass; dmarc=bestguesspass`)
	want := []authCheck{{"spf", "none", "a.example"}, {"dkim", "fail", "s.a.example"}, {"dmarc", "bestguesspass", ""}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if c := authChecks("mx; spf=pass smtp.mailfrom= smtp.helo=x.example"); len(c) != 1 || c[0].domain != "" {
		t.Errorf("empty property: %+v", c)
	}
	for _, bad := range []string{"", "mx", `mx; dmarc=pass "`, "mx; dmarc=pass ("} {
		if c := authChecks(bad); c != nil {
			t.Errorf("%q: %+v", bad, c)
		}
	}
	if n := len(authChecks("mx" + strings.Repeat("; dkim=pass header.d=a.example", 5000))); n != 20 {
		t.Errorf("%d checks", n)
	}
}
