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
		{"atlassian subject", "444412 is your verification code", "Hi Alex,\n\nWe noticed a login to your Atlassian account. Use this code to continue.\n\nAtlassian, Level 6, 341 George Street, Sydney NSW 2000", "444412"},
		{"mixed line", "Verify your identity", "Enter this code:\n\nX7K2QP\n", "X7K2QP"},
		{"mixed inline", "Verify", "Your verification code is XK4-P9Q.", "XK4-P9Q"},
		{"mixed de", "Anmeldung", "Dein Anmeldecode lautet: 7QZ2KD", "7QZ2KD"},

		{"next line starts like a unit", "Verify", "Your verification code is\n482913\nSecurity tip: do not share it", "482913"},
		{"next line minimum", "Verify", "Your verification code is\n482913\nMinimum version 3", "482913"},
		{"for your account", "Verify", "Verification code for your account: 482913", "482913"},
		{"de konto", "Anmeldung", "Verifizierungscode für dein Konto: 482913", "482913"},
		{"like a year", "Verify", "Your verification code is 2048.\nExample Inc., CA 94107", "2048"},
		{"mixed before a zip", "Verify your identity", "Your verification code is X7K2QP.\n\nExample Inc., San Francisco, CA 94107", "X7K2QP"},
		{"pin de", "Anmeldung", "Ihre PIN lautet 4829", "4829"},
		{"pin en", "Log in", "Your PIN is 4829", "4829"},
		{"tan", "Anmeldung", "Ihre TAN lautet 482913", "482913"},
		{"verb de", "Anmeldung", "Gib den Code 482913 ein.", "482913"},
		{"verb en", "Log in to Example", "Enter code 482913 to log in.", "482913"},
		{"spaced digits", "Verify", "Your verification code is\n4 8 2 9 1 3\n", "482913"},
		{"do not share", "Verify", "Do not share this code: 482913", "482913"},

		{"nbsp", "Verify", "Your verification code is\u00a0482913", "482913"},
		{"zero width", "Verify", "Your verification code\n\n\u200b482913\u200b\n", "482913"},
		{"expiry between", "Verify", "Your verification code (expires in 10 min):\n482913", "482913"},
		{"which expires", "Verify", "Your one-time code, which expires in 10 minutes, is 482913", "482913"},
		{"de gültig bis", "Anmeldung", "Ihr Einmalcode (gültig bis 14:30 Uhr) lautet: 482913", "482913"},
		{"de kundenkonto", "Anmeldung", "Bestätigungscode für Ihr Kundenkonto: 482913", "482913"},
		{"customer account", "Verify", "Your verification code to access your customer account is 482913", "482913"},
		{"brand", "Your ChatGPT code is 482913", "", "482913"},
		{"brand de", "Instagram", "Dein Instagram-Code lautet 482913", "482913"},
		{"brackets", "[482913] Verification code", "", "482913"},
		{"use to verify", "Example", "Use 482913 to verify your account.", "482913"},
		{"mtan", "Freigabe", "Ihre mTAN: 482913", "482913"},

		{"miles", "Login", "Your access code stays. Use 4829133 miles to book.", ""},
		{"use a year", "Login", "Use 2026 as the year. Your access code stays.", ""},
		{"date alone", "Zugang", "Ihr Zugangscode wurde geändert.\n\n26122025\n", ""},
		{"zoom", "Meeting", "Join Zoom Meeting\nPasscode: 482913", ""},
		{"exit code", "Login job failed", "Process ended, exit code: 1234", ""},
		{"booking", "Your reservation", "Your confirmation code: HM4829X", ""},

		{"zip en", "New sign-in to your account", "We never ask for your verification code.\nExample Inc., Mountain View, CA 94043", ""},
		{"zip de", "Neue Anmeldung bei Musterbank", "Wir fragen nie nach Ihrem Sicherheitscode.\nMusterbank AG, 60311 Frankfurt", ""},
		{"never, number alone", "New sign-in", "We never ask for your verification code.\n94043\n", ""},
		{"sale", "Sale", "Your code: SUMMER24", ""},
		{"checkout", "Hello", "Use the code: SAVE20 at checkout. Log in now.", ""},
		{"euro", "Zugang", "Ihr Zugangscode bleibt gleich. Rechnungsbetrag 4999 Euro", ""},
		{"customer number", "Login", "Your access code was sent. Customer number is 482913", ""},
		{"expiry", "Login", "Your login code expires in: 1800 seconds", ""},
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

// A mail made to be slow must not hold up the reader. The limit is generous: CI runs with -race.
func TestSignInCodeIsQuickOnHostileText(t *testing.T) {
	for name, text := range map[string]string{
		"never": strings.Repeat("nicht ", 10000) + strings.Repeat("code ", 40) + strings.Repeat("\n1234", 400),
		"codes": strings.Repeat("your verification code 1234 ", 4000),
		"bytes": strings.Repeat("\xff1234\xe2 code ", 5000),
	} {
		start := time.Now()
		signInCode("Your code", text)
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("%s: %v", name, d)
		} else {
			t.Logf("%s: %v", name, d)
		}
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
