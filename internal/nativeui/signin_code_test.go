package nativeui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

func signInMail(from, subject, html, auth string) *backend.MessageDetail {
	m := &backend.MessageDetail{BodyHtml: html, Headers: map[string]string{"authentication-results": auth}}
	m.ID, m.From, m.Subject, m.Date = "s1", from, subject, time.Now().Format(time.RFC3339)
	return m
}

func TestSignInLinkNeedsAnAuthenticatedSender(t *testing.T) {
	const from, subject = "Example <no-reply@mail.example.org>", "Sign in to Example"
	const pass = "mx.test; dmarc=pass header.from=mail.example.org"
	body := func(href string) string {
		return `<p>Use the sign-in link below.</p><p><a href="` + href + `">Sign in</a></p><p><a href="https://example.org/help">Help</a></p>`
	}
	const good = "https://login.example.org/magic?t=abc"
	if f := findSignIn(signInMail(from, subject, body(good), pass)); f.LinkURL != good || f.LinkHost != "login.example.org" {
		t.Fatalf("authenticated sender: %+v", f)
	}
	for name, m := range map[string]*backend.MessageDetail{
		"no result":      signInMail(from, subject, body(good), ""),
		"dmarc fail":     signInMail(from, subject, body(good), "mx.test; dmarc=fail header.from=mail.example.org"),
		"foreign dkim":   signInMail(from, subject, body(good), "mx.test; dkim=pass header.d=evil.example"),
		"foreign link":   signInMail(from, subject, body("https://evil.example/login"), pass),
		"lookalike":      signInMail(from, subject, body("https://example.org.evil.example/login"), pass),
		"plain http":     signInMail(from, subject, body("http://login.example.org/magic"), pass),
		"user info":      signInMail(from, subject, body("https://example.org@login.example.org/magic"), pass),
		"two links":      signInMail(from, subject, body(good)+body(good+"2"), pass),
		"not a sign-in":  signInMail(from, "Our newsletter", body(good), pass),
		"shared suffix":  signInMail("X <a@one.github.io>", subject, body("https://two.github.io/login"), "mx.test; dmarc=pass header.from=one.github.io"),
		"no such phrase": signInMail(from, subject, `<a href="`+good+`">Shop now</a>`, pass),
	} {
		if f := findSignIn(m); f.LinkURL != "" {
			t.Errorf("%s: offers %q", name, f.LinkURL)
		}
	}
}

func TestSignInNeverFromEncryptedOrOldMail(t *testing.T) {
	const html = "<p>Your verification code is <b>482913</b></p>"
	m := signInMail("a@example.org", "Code", html, "")
	if f := findSignIn(m); f.Code != "482913" {
		t.Fatalf("plain mail: %+v", f)
	}
	m.Security.Encrypted, m.Security.Decryption = true, "success"
	if f := findSignIn(m); !f.empty() {
		t.Fatalf("decrypted mail: %+v", f)
	}
	m = signInMail("a@example.org", "Code", html, "")
	m.Date = time.Now().Add(-48 * time.Hour).Format(time.RFC3339)
	if f := findSignIn(m); !f.empty() {
		t.Fatalf("old mail: %+v", f)
	}
}

func signInApp(t *testing.T) (*parityApp, *[]string) {
	app := newParityApp(t, nil, nil)
	app.engineReady, app.notifyEnabled = true, true
	t.Cleanup(app.msgReload.stop)
	app.rpc.detail = map[string]any{"subject": "Your sign-in code", "from": "Example <no-reply@example.org>", "bodyText": "Your sign-in code is 482913."}
	var copied []string
	orig := clipboardWriteSecretFn
	clipboardWriteSecretFn = func(s string) error { copied = append(copied, s); return nil }
	t.Cleanup(func() { clipboardWriteSecretFn = orig })
	return app, &copied
}

func TestNewSignInMailOffersItsCode(t *testing.T) {
	app, copied := signInApp(t)
	payload, _ := json.Marshal(newMailPayload{AccountID: "acc1", Messages: []backend.MessageHeader{{ID: "m1", From: "Example <no-reply@example.org>", Subject: "482913 is your sign-in code"}}})
	app.handleNewMail(context.Background(), payload)
	app.waitFor(t, "the alert", func() bool { return len(app.ai) == 1 })
	if al := app.ai[0]; al.ID != alertCodePrefix+"m1" || strings.Contains(al.Title+al.Subtitle+al.Body, "482913") {
		t.Fatalf("alert %+v: want a code alert that does not show the code", al)
	}
	tt := app.phoneTester()
	tt.Frame()
	if _, ok := tt.Find("Anmeldecode 482913"); !ok {
		t.Fatal("no banner")
	}
	mustClick(t, tt, "Code kopieren")
	if len(*copied) != 1 || (*copied)[0] != "482913" || app.signIn != nil {
		t.Fatalf("copied %v, banner %v", *copied, app.signIn)
	}
}

// A click on the notification copies the code, also when the app was started by it.
func TestSignInNotificationClickCopies(t *testing.T) {
	app, copied := signInApp(t)
	app.HandleNotificationClick(alertCodePrefix + "m1")
	app.waitFor(t, "the copy", func() bool { return len(*copied) == 1 && app.selectedMsg != nil })
	if (*copied)[0] != "482913" || app.selectedID != "m1" {
		t.Fatalf("copied %v, opened %q", *copied, app.selectedID)
	}
	// The card follows in an update of its own.
	app.waitFor(t, "the card", func() bool { return app.readerSignIn.msgID == "m1" })
	tt := app.phoneTester()
	tt.Frame()
	if _, ok := tt.Find("Anmeldecode 482913"); !ok {
		t.Fatal("the open mail does not offer its code")
	}
	assertNoClipping(t, tt, 380, "sign-in card")
}

func TestBackgroundSignInNotification(t *testing.T) {
	app, _ := signInApp(t)
	opts, ok := app.backgroundMailNotification(context.Background(), []mailengine.StoredMessage{{ID: "m1", From: "Example <no-reply@example.org>", Subject: "482913 is your sign-in code"}})
	if !ok || opts.ID != alertCodePrefix+"m1" || strings.Contains(opts.Title+opts.Subtitle+opts.Body, "482913") {
		t.Fatalf("%+v", opts)
	}
	opts, _ = app.backgroundMailNotification(context.Background(), []mailengine.StoredMessage{{ID: "m1", From: "Max", Subject: "Lunch"}})
	if opts.ID != alertMailPrefix+"m1" {
		t.Fatalf("ordinary mail: %+v", opts)
	}
}

func TestSignInCodeFromHTMLBehindAPlaceholder(t *testing.T) {
	m := signInMail("a@example.org", "Verify", "<p>Your verification code is</p><h1><span>4</span><span>8</span><span>2</span><span>9</span><span>1</span><span>3</span></h1>", "")
	m.BodyText = "Please view this email in an HTML client."
	if f := findSignIn(m); f.Code != "482913" {
		t.Fatalf("%+v", f)
	}
}

func TestOlderSignInDoesNotReplaceANewerOne(t *testing.T) {
	app, _ := signInApp(t)
	now := time.Now()
	mail := func(id string, at time.Time) backend.MessageHeader {
		return backend.MessageHeader{ID: id, From: "Pay <a@example.org>", Date: at.Format(time.RFC3339)}
	}
	app.offerSignIn(mail("new", now), signInFind{Code: "222222"})
	app.offerSignIn(mail("old", now.Add(-time.Minute)), signInFind{Code: "111111"})
	if app.signIn.Code != "222222" || app.signIn.From != "a@example.org" {
		t.Fatalf("offers %+v", app.signIn)
	}
}

func TestAuthResultsQuotedTextCannotVouch(t *testing.T) {
	for name, tc := range map[string]struct {
		header string
		want   bool
	}{
		"plain":            {`mx.example.net; dkim=pass (2048-bit key) header.d=bank.example; dmarc=pass (p=REJECT) header.from=bank.example`, true},
		"quoted domain":    {`mx.example.net; dkim=pass header.d="bank.example"`, true},
		"quoted local":     {`mx.example.net; spf=pass smtp.mailfrom="a b"@bank.example; dmarc=pass header.from=bank.example`, true},
		"result in quotes": {`mx.example.net; spf=pass smtp.mailfrom="a; dmarc=pass header.from=bank.example x"@evil.example; dmarc=none header.from=bank.example`, false},
		"escaped quote":    {`mx.example.net; spf=pass smtp.mailfrom="a\"; dmarc=pass header.from=bank.example x"@evil.example`, false},
		"parens in quotes": {`mx.example.net; spf=pass smtp.mailfrom="a(b"@evil.example; dkim=none; x="c); dmarc=pass header.from=bank.example ("`, false},
		"quote in comment": {`mx.google.com; spf=pass (google.com: domain of "a); dmarc=pass header.from=bank.example (" designates) smtp.mailfrom=x`, false},
		"open quote":       {`mx.example.net; dmarc=pass header.from=bank.example; x="`, false},
		"pass and fail":    {`mx.example.net; dkim=pass header.d=bank.example; dmarc=fail header.from=bank.example`, false},
	} {
		if got := authResultsVouchForDomain(tc.header, "bank.example"); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}
