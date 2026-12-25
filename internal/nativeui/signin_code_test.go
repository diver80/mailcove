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

func TestSignInCode(t *testing.T) {
	for _, tc := range []struct{ name, subject, text, want string }{
		{"en subject", "123456 is your verification code", "", "123456"},
		{"en body", "Sign in to Example", "Your verification code is:\n\n482 913\n\nIt expires in 10 minutes.", "482913"},
		{"en your code", "Your sign-in code", "Hi Alex,\nenter 8841 to continue. This code expires at 14:30.", "8841"},
		{"google", "Google Verification Code", "Your Google verification code is G-448812.", "448812"},
		{"en otp", "Login", "Use OTP 73920184 to log in to your account.", "73920184"},
		{"dash", "Slack confirmation code", "Your confirmation code: 512-774", "512774"},
		{"de", "Dein Anmeldecode", "Hallo Alex,\n\ndein Anmeldecode lautet 550123.\n\nEr ist 10 Minuten gültig.", "550123"},
		{"de sicherheit", "Ihr Sicherheitscode", "Ihr Sicherheitscode: 4471\nTelefon: 0301234567", "4471"},
		{"de einmal", "Anmeldung", "Einmalpasswort: 90211877", "90211877"},
		{"de before", "Anmeldung", "334455 ist dein Bestätigungscode.", "334455"},
		{"code beside an order number", "Verification code", "Order number: 778899\nYour code: 112233", "112233"},
		{"atlassian", "Verify your identity", "To log in to your Atlassian account, enter this code:\n\n482913\n\nThis code expires in 30 minutes.", "482913"},
		{"mixed line", "Verify your identity", "Enter this code:\n\nX7K2QP\n", "X7K2QP"},
		{"mixed inline", "Verify", "Your verification code is XK4-P9Q.", "XK4-P9Q"},
		{"mixed de", "Anmeldung", "Dein Anmeldecode lautet: 7QZ2KD", "7QZ2KD"},

		{"issue key", "Access code", "The access code change is tracked in OPS-4103.", ""},
		{"product", "Security code", "Your security code works on the HX200B too.", ""},
		{"order", "Your order 445566", "Order number 445566 has shipped. Total: 1299 EUR", ""},
		{"de order", "Bestellung 889900", "Ihre Bestellnummer: 889900, Betrag 4999 €", ""},
		{"voucher", "Your voucher code", "Your voucher code: 445566. Sign in to use it.", ""},
		{"rabatt", "20 % für dich", "Dein Rabattcode: 202612", ""},
		{"year", "Security code changes", "Our access code policy for 2026 is here.", ""},
		{"amount", "Verify", "Your security code was used to pay 1500 EUR.", ""},
		{"phone", "Your sign-in code", "Questions? Call +49 170 123456.", ""},
		{"date", "Access code", "Your access code was changed on 2026-12-25.", ""},
		{"url", "Your verification code", "Open https://example.org/v/123456 to continue.", ""},
		{"long number", "Verification code", "Your verification code request 123456789012 failed.", ""},
		{"ticket", "Login problem", "Ticket #445566: your login code does not arrive.", ""},
		{"card", "New login", "We sent an access code to the phone ending in 4471.", ""},
		{"source code", "Review", "The source code has 123456 lines.", ""},
		{"zip", "Address", "Your zip code: 10115", ""},
	} {
		if got := signInCode(tc.subject, tc.text); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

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
	orig := clipboardWriteTextFn
	clipboardWriteTextFn = func(s string) { copied = append(copied, s) }
	t.Cleanup(func() { clipboardWriteTextFn = orig })
	return app, &copied
}

func TestNewSignInMailOffersItsCode(t *testing.T) {
	app, copied := signInApp(t)
	payload, _ := json.Marshal(newMailPayload{AccountID: "acc1", Messages: []backend.MessageHeader{{ID: "m1", From: "Example <no-reply@example.org>", Subject: "Your sign-in code"}}})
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
	tt := app.phoneTester()
	tt.Frame()
	if _, ok := tt.Find("Anmeldecode 482913"); !ok {
		t.Fatal("the open mail does not offer its code")
	}
	assertNoClipping(t, tt, 380, "sign-in card")
}

func TestBackgroundSignInNotification(t *testing.T) {
	app, _ := signInApp(t)
	opts, ok := app.backgroundMailNotification([]mailengine.StoredMessage{{ID: "m1", From: "Example <no-reply@example.org>", Subject: "Your sign-in code"}})
	if !ok || opts.ID != alertCodePrefix+"m1" || strings.Contains(opts.Title+opts.Subtitle+opts.Body, "482913") {
		t.Fatalf("%+v", opts)
	}
	opts, _ = app.backgroundMailNotification([]mailengine.StoredMessage{{ID: "m1", From: "Max", Subject: "Lunch"}})
	if opts.ID != alertMailPrefix+"m1" {
		t.Fatalf("ordinary mail: %+v", opts)
	}
}
