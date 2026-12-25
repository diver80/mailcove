package signin

import (
	"strings"
	"testing"
	"time"
)

func TestCode(t *testing.T) {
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
		if got := Code(tc.subject, tc.text); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A mail made to be slow must not hold up the reader. The limit is generous: CI runs with -race.
func TestCodeIsQuickOnHostileText(t *testing.T) {
	for name, text := range map[string]string{
		"never": strings.Repeat("nicht ", 10000) + strings.Repeat("code ", 40) + strings.Repeat("\n1234", 400),
		"codes": strings.Repeat("your verification code 1234 ", 4000),
		"bytes": strings.Repeat("\xff1234\xe2 code ", 5000),
	} {
		start := time.Now()
		Code("Your code", text)
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("%s: %v", name, d)
		} else {
			t.Logf("%s: %v", name, d)
		}
	}
}

func TestSecret(t *testing.T) {
	const link = " https://example.com/x"
	for _, tc := range []struct{ subject, text string }{
		{"444412 is your verification code", ""},
		{"Verify your identity", "Enter this code:\n\nX7K2QP\n"},
		{"Your one-time passcode", "Your passcode is 482913"},
		{"Fwd: Your sign-in code", "> Your verification code is\n> 482913\n"},
		{"Bitte bestätigen", "Gib den folgenden 6-stelligen Code ein, um dich anzumelden\n\n482913"},
		{"Sign in to Example", "Use the magic link below."},
		{"Sign in to Example", "Click the button below.\nSign in"},
		{"Verify your email address", "Click the button to verify your email" + link},
		{"Bitte bestätige deine E-Mail-Adresse", "Klicke auf den Link, um deine E-Mail-Adresse zu bestätigen."},
		{"Reset your password", "Click here."},
		{"Passwort zurücksetzen", ""},
		{"Setze dein Passwort zurück", ""},
		{"Setzen Sie Ihr Passwort zurück", ""},
		{"Kennwort zurücksetzen", ""},
		{"Passwort-Reset", ""},
		{"Passwort vergessen?", ""},
		{"Forgot your password?", ""},
		{"Password assistance", ""},
		{"Recover your account", ""},
		{"Account recovery", ""},
		{"Your account", "Reset your password using this link" + link},
		{"Hallo Alex", "Du hast angefordert, dein Passwort zurückzusetzen. Klicke auf den Link"},
		{"Willkommen bei Example", "Lege hier dein Passwort fest:" + link},
		{"Activate your account", "Click the link to set your password"},
		{"Aktiviere dein Konto", "Hier klicken"},
		{"Reset password", ""},
		{"Dein Zugang", "Neu: Haustürkamera. Dein Zugangscode lautet: 482913"},
		{"Sign in", "Neu: Haustürkamera. Your PIN is 482913"},
		{"Passwort ändern", ""},
		{"Zurücksetzen Ihres Kennworts", ""},
		{"Anfrage zum Zurücksetzen des Passworts", ""},
		{"Reset your Booking.com password", ""},
		{"You requested a password change", "Follow this link" + link},
		{"Melde dich bei Slack an", "Klicke auf den Button, um dich bei Slack anzumelden"},
		{"Sign in to Eventbrite", "Click the link to sign in"},
		{"Einladung zu Example", "Klicke auf den Link und lege ein Passwort fest" + link},
		{"Your recovery codes", "X7K2QP"},
		{"Your temporary password", ""},
		{"Anmeldung", "4829 ist deine PIN“"},
	} {
		if !Secret(tc.subject, tc.text) {
			t.Errorf("not hidden: %q / %q", tc.subject, tc.text)
		}
	}
	for _, tc := range []struct{ subject, text string }{
		{"Lunch on Friday?", "See you at 12:30, room 4471."},
		{"Invoice 445566", "Total: 1299 EUR"},
		{"OPS-4103: login page is slow", "The login code path needs work."},
		{"Terminbestätigung Zahnarzt", "Bitte klicken Sie auf den Link, um den Termin zu bestätigen." + link},
		{"Anmeldung zum Webinar", "Ihre Anmeldung zum Webinar wurde bestätigt. Über den Link nehmen Sie teil." + link},
		{"Anmeldebestätigung Yogakurs", "Ihre Anmeldung ist bestätigt."},
		{"Anmeldung Kita-Sommerfest", "Klicken Sie auf den Link, um die Teilnahme zu bestätigen." + link},
		{"Buchungsbestätigung Hotel", "Ihre Buchung 482913 ist bestätigt." + link},
		{"Auftragsbestätigung 4711", "Vielen Dank für Ihren Auftrag."},
		{"Please confirm your appointment", "Click the link to confirm your appointment" + link},
		{"Re: Login problem in Produktion", "Wir schauen uns das an."},
		{"Re: Change of password policy", "Agreed."},
		{"Neues Passwort für WLAN im Büro", "Es hängt am Empfang."},
		{"Code review for PR 4711", "login code: 4711 lines changed"},
		{"Weekly sync", "Join Zoom Meeting" + link + "\nMeeting ID: 812 3456 7890\nPasscode: 482913\nLog in to change your settings."},
		{"Rechnung Dezember", "Ihre Rechnung finden Sie in Ihrem Konto. Haben Sie Ihr Passwort vergessen? Klicken Sie hier."},
		{"Anmeldung zur Weihnachtsfeier", "Bitte bestätigt per E-Mail, ob ihr kommt."},
		{"Anmeldung für die Schulung", "Diese E-Mail bestätigt Ihren Platz."},
		{"Verifizierung Lieferant", "Bitte Kontonummer per E-Mail bestätigen"},
		{"Google Calendar invitation: Sync", "Use access code 482913 to join by phone"},
		{"Wohnung", "Der Code für die Haustür ist 4829, Zugang ab 15 Uhr"},
		{"Your order has shipped", "Track it here. My account | Reset password | Unsubscribe" + link},
		{"Anmeldung Ferienlager", "Wir möchten Ihre Anmeldung hiermit bestätigen."},
		{"IT newsletter", "Store backup codes for your account in a safe." + link},
		{"Passwort ändern alle 90 Tage: neue Richtlinie", "Siehe Anhang."},
		{"Password change policy", "The policy is attached."},
		{"Winter sale", strings.Repeat("Warm coats and boots. ", 90) + "Forgot your password? Reset your password here" + link},
	} {
		if Secret(tc.subject, tc.text) {
			t.Errorf("hidden: %q / %q", tc.subject, tc.text)
		}
	}
}
