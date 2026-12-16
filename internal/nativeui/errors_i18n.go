package nativeui

import (
	"context"
	"errors"
	"strings"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/secretstore"
)

// errorCode classifies err into a contract error code (§2) or a client-side code.
func errorCode(err error) (code, detail string) {
	if err == nil {
		return "", ""
	}
	if errors.Is(err, backend.ErrOffline) {
		return "engine_offline", ""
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
	msg := err.Error()
	if c, d := backend.ParseErrorCode(msg); c != "" {
		return c, d
	}
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "engine_offline") || strings.Contains(low, "thunderbird_disconnected") || strings.Contains(low, "engine unavailable"):
		return "engine_offline", ""
	case strings.Contains(low, "deadline exceeded") || strings.Contains(low, "timeout"):
		return "timeout", ""
	}
	return "", msg
}

// localizeError turns bridge/RPC error codes into a DE/EN user message.
func localizeError(err error, lang string) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, secretstore.ErrKeyringUnavailable) {
		return trLang(lang,
			"Schlüsselbund gesperrt oder nicht erreichbar – Passwörter können nicht gelesen werden. Bitte entsperren (unter Linux: libsecret/secret-tool und GNOME Keyring oder KWallet).",
			"System keyring locked or unavailable – passwords cannot be read. Please unlock it (on Linux: libsecret/secret-tool and GNOME Keyring or KWallet).")
	}
	code, detail := errorCode(err)
	var base string
	switch code {
	case "read_only":
		base = trLang(lang, "Read-Only-Modus aktiv — Schreibzugriff blockiert", "Read-only mode active — write access blocked")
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
	case "gcal_reauth":
		base = trLang(lang,
			"Google-Anmeldung abgelaufen oder widerrufen — bitte unter Einstellungen → Konten → Kalender „Mit Google verbinden“ erneut ausführen",
			"Google sign-in expired or was revoked — reconnect under Settings → Accounts → Calendar (“Connect Google Calendar”)")
		detail = ""
	case "engine_offline":
		base = trLang(lang, "Mail-Engine ist nicht verbunden", "Mail engine is not connected")
		detail = ""
	case "timeout":
		base = trLang(lang, "Zeitüberschreitung", "Timed out")
		detail = ""
	case "canceled":
		base = trLang(lang, "Abgebrochen", "Canceled")
		detail = ""
	default:
		return detail
	}
	if detail != "" {
		return base + ": " + detail
	}
	return base
}

func (a *App) errText(err error) string {
	return localizeError(err, a.uiLang())
}
