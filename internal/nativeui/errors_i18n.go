package nativeui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/secretstore"
)

// errorCode classifies err into a contract error code (§2) or a client-side diagnostic code.
func errorCode(err error) (code, detail string) {
	if err == nil {
		return "", ""
	}
	if errors.Is(err, backend.ErrOffline) {
		return "engine_offline", ""
	}
	// Before the causes below: what matters to the user is that the mail's original is missing.
	if c, d := backend.ParseErrorCode(err.Error()); c == backend.ErrCodeOriginalUnavailable {
		return c, d
	}
	var apiErr *backend.APIError
	if errors.As(err, &apiErr) && apiErr.Code != "" {
		return apiErr.Code, apiErr.Detail
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout", ""
	}
	if errors.Is(err, context.Canceled) {
		return "canceled", ""
	}
	msg := strings.TrimSpace(err.Error())
	if c, d := backend.ParseErrorCode(msg); c != "" {
		return c, d
	}
	return classifyErrorMessage(msg)
}

func classifyErrorMessage(msg string) (code, detail string) {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return "", ""
	}
	switch {
	case strings.Contains(low, "engine_offline") || strings.Contains(low, "thunderbird_disconnected") || strings.Contains(low, "engine unavailable"):
		return "engine_offline", ""
	case low == "wird schon gesendet":
		return "already_sending", ""
	case low == "nicht gesendet":
		return "not_sent", ""
	case strings.Contains(low, "nicht im path") || strings.Contains(low, "not found in path") ||
		strings.Contains(low, "executable file not found"):
		return "ai_cli_missing", ""
	case strings.Contains(low, "no_ai_backend") || strings.Contains(low, "ai_endpoint_required"):
		return "ai_not_configured", ""
	case strings.Contains(low, "api_key") || strings.Contains(low, "api key") || strings.Contains(low, "api-schlüssel") || strings.Contains(low, "incorrect api key") || strings.Contains(low, "invalid x-api-key"):
		return "ai_key_missing", ""
	case strings.Contains(low, "config.json") && (strings.Contains(low, "invalid") || strings.Contains(low, "corrupt") || strings.Contains(low, "unmarshal") || strings.Contains(low, "parse") || strings.Contains(low, "beschädigt") || strings.Contains(low, "nicht lesbar")):
		return "corrupt_config", ""
	case strings.Contains(low, "application-specific password") ||
		strings.Contains(low, "app-specific password") ||
		strings.Contains(low, "web login required") ||
		strings.Contains(low, "please log in via your web browser") ||
		strings.Contains(low, "534-5.7.9") ||
		strings.Contains(low, "534 5.7.9"):
		return "app_password_required", ""
	case strings.Contains(low, "imap access is disabled") ||
		strings.Contains(low, "imap is disabled") ||
		strings.Contains(low, "not enabled for imap") ||
		strings.Contains(low, "pop3/imap") ||
		strings.Contains(low, "imap nicht aktiviert"):
		return "imap_disabled", ""
	case strings.Contains(low, "kein passwort gespeichert") || strings.Contains(low, "no password stored") || strings.Contains(low, "password missing"):
		return "missing_password", ""
	case strings.Contains(low, "invalid_grant") ||
		strings.Contains(low, "token-aktualisierung fehlgeschlagen") ||
		strings.Contains(low, "token beschädigt") ||
		strings.Contains(low, "token expired") ||
		strings.Contains(low, "token revoked"):
		return "oauth_expired", ""
	case strings.Contains(low, "authentication failed") ||
		strings.Contains(low, "invalid credentials") ||
		strings.Contains(low, "login failed") ||
		strings.Contains(low, "auth failed") ||
		strings.Contains(low, "anmeldung fehlgeschlagen") ||
		strings.Contains(low, "535 ") ||
		strings.Contains(low, "535-") ||
		strings.Contains(low, "wrong password") ||
		strings.Contains(low, "bad username") ||
		strings.Contains(low, "authenticationfailure") ||
		strings.Contains(low, "http 401") ||
		strings.Contains(low, "401 unauthorized"):
		return "auth_failed", ""
	case strings.Contains(low, "x509:") ||
		strings.Contains(low, "tls:") ||
		strings.Contains(low, "unknown authority") ||
		strings.Contains(low, "handshake failure") ||
		strings.Contains(low, "first record does not look like a tls") ||
		strings.Contains(low, "oversized record"):
		return "tls_error", ""
	case strings.Contains(low, "no such host") ||
		strings.Contains(low, "nodename nor servname") ||
		strings.Contains(low, "server misbehaving") ||
		strings.Contains(low, "temporary failure in name resolution"):
		return "host_not_found", ""
	case strings.Contains(low, "deadline exceeded") || strings.Contains(low, "i/o timeout") || strings.Contains(low, "timed out") || strings.Contains(low, "timeout"):
		return "timeout", ""
	case strings.Contains(low, "connection refused") ||
		strings.Contains(low, "connection reset") ||
		strings.Contains(low, "no route to host") ||
		strings.Contains(low, "network is unreachable") ||
		strings.Contains(low, "verbindung zu ") && strings.Contains(low, "fehlgeschlagen") ||
		strings.Contains(low, "verbindung fehlgeschlagen"):
		return "conn_refused", ""
	case strings.Contains(low, "overquota") ||
		strings.Contains(low, "quota") ||
		strings.Contains(low, "mailbox full") ||
		strings.Contains(low, "552 ") ||
		strings.Contains(low, "größenlimit") ||
		strings.Contains(low, "exceeds maximum"):
		return "quota_exceeded", ""
	case strings.Contains(low, "smtp-host ist nicht konfiguriert"):
		return "smtp_not_configured", ""
	case strings.Contains(low, "unterstützt kein auth"):
		return "smtp_no_auth", ""
	case strings.Contains(low, "systemordner") && strings.Contains(low, "nicht gelöscht"):
		return "protected_folder", ""
	case strings.Contains(low, "passwort speichern fehlgeschlagen") || strings.Contains(low, "keychain") || strings.Contains(low, "secret service"):
		return "keychain_error", ""
	case strings.Contains(low, "oauth2 client-id fehlt"):
		return "oauth_client_missing", ""
	case strings.Contains(low, "uidvalidity"):
		return "uidvalidity_changed", ""
	case strings.Contains(low, "dav-url muss https"):
		return "dav_https_required", ""
	case strings.Contains(low, "ungültige dav-url"):
		return "dav_invalid_url", ""
	case strings.Contains(low, "prefs.js nicht gefunden") || strings.Contains(low, "kein thunderbird-profilordner"):
		return "tb_profile_invalid", ""
	case strings.Contains(low, "keine gültige e-mail-adresse") || strings.Contains(low, "ungültige e-mail-adresse"):
		detail := ""
		if i := strings.LastIndex(msg, "-Adresse:"); i >= 0 {
			detail = strings.Trim(strings.TrimSpace(msg[i+len("-Adresse:"):]), `"`)
		}
		return "invalid_recipient", detail
	case strings.Contains(low, "mindestens einen empfänger"):
		return "missing_recipient", ""
	case strings.Contains(low, "kein papierkorb-ordner"):
		return "missing_trash", ""
	case strings.Contains(low, "network offline") || strings.Contains(low, "no internet"):
		return "offline", ""
	}
	return "", msg
}

// localizeError turns bridge/RPC, mail, network, and AI errors into clear DE/EN user messages with next steps.
func localizeError(err error, lang string) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, secretstore.ErrKeyringUnavailable) {
		return trLang(lang,
			"Schlüsselbund gesperrt oder nicht erreichbar – Passwörter können nicht gelesen werden. Bitte entsperren (unter Linux: libsecret/secret-tool und GNOME Keyring oder KWallet).",
			"System keyring locked or unavailable – passwords cannot be read. Please unlock it (on Linux: libsecret/secret-tool and GNOME Keyring or KWallet).")
	}
	if errors.Is(err, errPicturesMissing) {
		return trLang(lang,
			"Die Bilder der weitergeleiteten E-Mail fehlen in diesem Entwurf. Bitte die Weiterleitung neu öffnen und den Text dorthin übernehmen.",
			"The pictures of the forwarded email are missing in this draft. Please open the forward again and move your text there.")
	}
	code, detail := errorCode(err)
	// Even when a structured code like invalid_argument carries a German mailengine detail,
	// re-classify known detail strings so English users never see raw German text.
	if code == "invalid_argument" || code == "not_found" {
		if subCode, subDetail := classifyErrorMessage(detail); subCode != "" {
			code, detail = subCode, ""
			if subCode == "invalid_recipient" {
				detail = subDetail
			}
		}
	}
	if code == "feature_disabled" && strings.Contains(strings.ToLower(detail), "assistant") {
		code, detail = "ai_disabled", ""
	}
	var base string
	switch code {
	case "read_only":
		base = trLang(lang, "Read-Only-Modus aktiv — Schreibzugriff blockiert", "Read-only mode active — write access blocked")
	case "device_contact_read_only":
		base, detail = trLang(lang, "Kontakte des Android-Geräts lassen sich nur in der Kontakte-App des Handys ändern", "Contacts of the Android device can only be changed in the phone's contacts app"), ""
	case "account_not_enabled":
		base = trLang(lang, "Konto ist nicht für Änderungen freigegeben", "Account is not enabled for changes")
	case "feature_disabled":
		base = trLang(lang, "Funktion deaktiviert", "Feature disabled")
	case "cross_account_move":
		base = trLang(lang, "Verschieben zwischen verschiedenen Konten ist nicht erlaubt", "Moving between different accounts is not allowed")
	case "not_found":
		base = trLang(lang, "Nicht gefunden (evtl. bereits verschoben oder gelöscht)", "Not found (maybe already moved or deleted)")
	case "invalid_argument":
		base = trLang(lang, "Ungültige Eingabe", "Invalid input")
	case "ambiguous":
		base = trLang(lang, "Mehrdeutig: Die Mail liegt in mehreren Ordnern", "Ambiguous: the email exists in several folders")
	case "message_changed":
		base = trLang(lang, "Die Mail hat sich inzwischen geändert — bitte Liste aktualisieren", "The email changed in the meantime — please refresh")
	case "conflict":
		base = trLang(lang, "Konflikt — bitte erneut versuchen", "Conflict — please try again")
	case "outcome_unknown":
		base = trLang(lang, "Zeitüberschreitung — Ergebnis unbekannt, bitte im Postfach prüfen", "Timed out — outcome unknown, please check your mailbox")
		detail = ""
	case "mscal_reauth":
		base = trLang(lang,
			"Microsoft-Anmeldung abgelaufen oder widerrufen — bitte unter Einstellungen → Konten → Kalender „Mit Microsoft verbinden“ erneut ausführen",
			"Microsoft sign-in expired or was revoked — reconnect under Settings → Accounts → Calendar (“Connect Microsoft 365”)")
		detail = ""
	case "mscal_notifies":
		base = trLang(lang,
			"Nicht geändert: Microsoft 365 informiert die Teilnehmer bei jeder Änderung selbst. Bitte zustimmen, sie zu informieren, oder den Termin in Outlook ändern.",
			"Not changed: Microsoft 365 tells the attendees about every change itself. Agree to telling them, or change the event in Outlook.")
		detail = ""
	case "mscal_teams_notes":
		base = trLang(lang,
			"Nicht geändert: In den Notizen eines Teams-Termins stehen seine Einwahldaten. Bitte die Notizen in Outlook oder Teams ändern.",
			"Not changed: the notes of a Teams meeting hold its join information. Please change the notes in Outlook or Teams.")
		detail = ""
	case "mscal_signin_unfinished":
		base = trLang(lang, "Die Microsoft-Anmeldung wurde nicht abgeschlossen — bitte erneut verbinden", "The Microsoft sign-in was not completed — please connect again")
		detail = ""
	case "mscal_import_partial":
		count, cause, _ := strings.Cut(detail, ":")
		base = fmt.Sprintf(trLang(lang, "%s Termine übernommen, erneutes Importieren holt den Rest. Grund: %s", "%s events imported, importing again adds the rest. Reason: %s"),
			strings.TrimSpace(count), localizeError(errors.New(strings.TrimSpace(cause)), lang))
		detail = ""
	case "gcal_reauth":
		base = trLang(lang,
			"Google-Anmeldung abgelaufen oder widerrufen — bitte unter Einstellungen → Konten → Kalender „Mit Google verbinden“ erneut ausführen",
			"Google sign-in expired or was revoked — reconnect under Settings → Accounts → Calendar (“Connect Google Calendar”)")
		detail = ""
	case backend.ErrCodeOriginalUnavailable:
		base = trLang(lang,
			"Anhänge und Bilder dieser älteren Mail liegen nur noch auf dem Mailserver und ließen sich gerade nicht laden",
			"The attachments and pictures of this older email are on the mail server only and could not be loaded just now")
		if detail != "" {
			detail = localizeError(errors.New(detail), lang)
		}
	case "engine_offline":
		base = trLang(lang, "Mail-Engine ist nicht verbunden", "Mail engine is not connected")
		detail = ""
	case "offline":
		base = trLang(lang, "Keine Internetverbindung — bitte Netzwerk prüfen und erneut versuchen", "No internet connection — check your network and try again")
		detail = ""
	case "timeout":
		base = trLang(lang, "Zeitüberschreitung — Server antwortet nicht. Bitte kurz warten und erneut versuchen.", "Timed out — server did not respond. Please try again shortly.")
		detail = ""
	case "already_sending":
		base = trLang(lang, "Die E-Mail wird schon gesendet", "The email is already being sent")
		detail = ""
	case "not_sent":
		base = trLang(lang, "Nicht gesendet", "Not sent")
		detail = ""
	case "canceled":
		base = trLang(lang, "Abgebrochen", "Canceled")
		detail = ""
	case "app_password_required":
		base = trLang(lang,
			"Anmeldung abgelehnt — dieser Anbieter verlangt ein App-Passwort (nicht das normale Kontopasswort) → Konto bearbeiten",
			"Sign-in rejected — this provider requires an App Password (not your regular password) → Edit account")
		detail = ""
	case "imap_disabled":
		base = trLang(lang,
			"IMAP-Zugriff ist deaktiviert — bitte im Webmail aktivieren (z. B. bei GMX/WEB.DE unter Einstellungen → POP3/IMAP)",
			"IMAP access is disabled — enable it in your webmail settings (e.g. GMX/WEB.DE under Settings → POP3/IMAP)")
		detail = ""
	case "missing_password":
		base = trLang(lang,
			"Kein Passwort gespeichert — bitte Konto bearbeiten und Passwort eingeben",
			"No password stored — edit the account and enter your password")
		detail = ""
	case "oauth_expired":
		base = trLang(lang,
			"Browser-Anmeldung abgelaufen oder widerrufen — bitte unter Konto bearbeiten erneut anmelden",
			"Browser sign-in expired or was revoked — please sign in again under Edit account")
		detail = ""
	case "auth_failed":
		base = trLang(lang,
			"Passwort oder Benutzername abgelehnt — bei Gmail, iCloud oder Yahoo ein App-Passwort verwenden → Konto bearbeiten",
			"Password or username rejected — for Gmail, iCloud, or Yahoo use an App Password → Edit account")
		detail = ""
	case "tls_error":
		base = trLang(lang,
			"Sichere Verbindung (TLS/Zertifikat) fehlgeschlagen — Servername, Port und SSL/TLS vs. STARTTLS prüfen → Konto bearbeiten",
			"Secure connection (TLS/certificate) failed — check server host, port, and SSL/TLS vs. STARTTLS → Edit account")
		detail = ""
	case "host_not_found":
		base = trLang(lang,
			"Server nicht gefunden — Internetverbindung und Servernamen prüfen → Konto bearbeiten",
			"Server not found — check your internet connection and server hostname → Edit account")
		detail = ""
	case "conn_refused":
		base = trLang(lang,
			"Verbindung zum Server fehlgeschlagen — Server oder Port nicht erreichbar. Bitte Verbindung und Kontoeinstellungen prüfen.",
			"Could not connect to server — host or port unreachable. Check your internet connection and account settings.")
		detail = ""
	case "quota_exceeded":
		base = trLang(lang,
			"Speicherlimit oder maximale Nachrichtengröße überschritten — Postfach aufräumen oder Anhänge verkleinern",
			"Storage quota or maximum message size exceeded — free up mailbox space or reduce attachment size")
		detail = ""
	case "ai_cli_missing":
		base = trLang(lang,
			"KI-Programm (CLI) nicht gefunden — installiere das CLI oder wähle unter Einstellungen → KI einen API-Anbieter (z. B. Gemini, Claude, OpenAI) oder lokales Ollama.",
			"AI CLI tool not found — install the CLI or choose an API provider (e.g. Gemini, Claude, OpenAI) or local Ollama under Settings → AI.")
		detail = ""
	case "ai_not_configured":
		base = trLang(lang,
			"Kein KI-Anbieter eingerichtet — wähle einen Anbieter unter Einstellungen → KI",
			"No AI provider configured — choose a provider under Settings → AI")
		detail = ""
	case "ai_key_missing":
		base = trLang(lang,
			"API-Schlüssel fehlt oder ist ungültig — bitte unter Einstellungen → KI prüfen",
			"API key missing or invalid — please check it under Settings → AI")
		detail = ""
	case "corrupt_config":
		base = trLang(lang,
			"Konfigurationsdatei (config.json) beschädigt — bitte Datei prüfen oder aus Sicherung wiederherstellen",
			"Configuration file (config.json) is corrupted — please check or restore it from backup")
		detail = ""
	case "uidvalidity_changed":
		base = trLang(lang,
			"Ordner wurde auf dem Server neu nummeriert — bitte einmal synchronisieren",
			"Folder changed on the server — please sync once")
		detail = ""
	case "dav_https_required":
		base = trLang(lang,
			"Server-Adresse muss mit https:// beginnen",
			"Server address must start with https://")
		detail = ""
	case "dav_invalid_url":
		base = trLang(lang,
			"Ungültige Server-Adresse — bitte vollständige https://-URL prüfen",
			"Invalid server address — please check the full https:// URL")
		detail = ""
	case "tb_profile_invalid":
		base = trLang(lang,
			"Kein gültiger Thunderbird-Profilordner (prefs.js nicht gefunden) — bitte den Profilordner auswählen",
			"Not a valid Thunderbird profile folder (prefs.js not found) — please select the profile folder")
		detail = ""
	case "invalid_recipient":
		base = trLang(lang,
			"Ungültige E-Mail-Adresse — bitte Schreibweise prüfen",
			"Invalid email address — please check the spelling")
	case "ai_disabled":
		base = trLang(lang,
			"Der KI-Assistent ist ausgeschaltet — einschalten unter Einstellungen → KI",
			"The AI assistant is switched off — turn it on under Settings → AI")
		detail = ""
	case "smtp_not_configured":
		base = trLang(lang,
			"Kein Postausgangsserver (SMTP) eingetragen — bitte unter Konto bearbeiten → Erweiterte Einstellungen ergänzen",
			"No outgoing mail server (SMTP) set — add it under Edit account → Advanced settings")
		detail = ""
	case "smtp_no_auth":
		base = trLang(lang,
			"Der Postausgangsserver erlaubt keine Anmeldung — Port und SSL/TLS vs. STARTTLS prüfen → Konto bearbeiten",
			"The outgoing mail server does not offer sign-in — check port and SSL/TLS vs. STARTTLS → Edit account")
		detail = ""
	case "protected_folder":
		base = trLang(lang,
			"Systemordner (Posteingang, Gesendet, Papierkorb …) können nicht gelöscht werden",
			"System folders (Inbox, Sent, Trash …) cannot be deleted")
		detail = ""
	case "keychain_error":
		base = trLang(lang,
			"Der System-Schlüsselbund ist nicht erreichbar — bitte entsperren und erneut versuchen",
			"The system keychain is not available — unlock it and try again")
		detail = ""
	case "oauth_client_missing":
		base = trLang(lang,
			"Für die Browser-Anmeldung fehlt die Client-ID — bitte im Konto-Formular eintragen",
			"Browser sign-in needs a Client ID — enter it in the account form")
		detail = ""
	case "missing_recipient":
		base = trLang(lang,
			"Bitte mindestens einen Empfänger angeben",
			"Please enter at least one recipient")
		detail = ""
	case "missing_trash":
		base = trLang(lang,
			"Kein Papierkorb-Ordner gefunden — bitte in den Kontoeinstellungen prüfen",
			"No Trash folder found — please check your account settings")
		detail = ""
	default:
		return detail
	}
	if detail != "" {
		return base + ": " + detail
	}
	return base
}

// localizeErrorString classifies a raw error string (e.g. from AccountSyncStatus.LastError or syncErrors).
func localizeErrorString(msg, lang string) string {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return ""
	}
	return localizeError(errors.New(msg), lang)
}

func (a *App) errText(err error) string {
	return localizeError(err, a.uiLang())
}

func (a *App) errString(msg string) string {
	return localizeErrorString(msg, a.uiLang())
}
