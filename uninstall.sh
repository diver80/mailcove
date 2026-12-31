#!/usr/bin/env bash
set -euo pipefail

# Sauberes Entfernen von MailCove (sowie eventueller alter OmaThunder-Reste).
# Standardmäßig bleiben Benutzerdaten (config.json, mailcove.db, Kalender, Kontakte, Regeln) erhalten.
# Mit --purge werden auch Konfiguration und lokale Datenbank gelöscht.

PURGE=false
for arg in "$@"; do
  case "$arg" in
    --purge) PURGE=true ;;
    -h|--help)
      echo "Usage: ./uninstall.sh [--purge]"
      echo "  (default)  Removes MailCove.app and CLI binaries, keeping user data & config."
      echo "  --purge    Also deletes config.json, mailcove.db and local caches."
      exit 0
      ;;
    *)
      echo "Unknown option: $arg" >&2
      exit 1
      ;;
  esac
done

PREFIX="${MAILCOVE_PREFIX:-$HOME/.local/bin}"
APP_DIR="${MAILCOVE_APP_DIR:-$HOME/Applications}"

echo "==> Entferne MailCove-Programme..."
rm -f "$PREFIX/mailcove" "$PREFIX/postdive" "$PREFIX/maildiver" "$PREFIX/omathunder" "$PREFIX/omathunder-ui"
rm -rf "$APP_DIR/MailCove.app" "$APP_DIR/PostDive.app" "$APP_DIR/MailDiver.app" "$APP_DIR/OmaThunder.app"

# Linux: the entry that made MailCove the default mail app; the system falls back to the next one.
rm -f "${XDG_DATA_HOME:-$HOME/.local/share}/applications/"{MailCove,dev.mailcove.app}.url-handler.desktop

if [[ "$PURGE" == "true" ]]; then
  echo "==> Entferne Konfiguration & lokale Datenbank (--purge)..."
  rm -rf \
    "$HOME/Library/Application Support/mailcove" \
    "$HOME/Library/Caches/mailcove" \
    "$HOME/.config/mailcove" \
    "$HOME/.local/share/mailcove" \
    "$HOME/.local/state/mailcove"
else
  echo "Hinweis: Benutzerdaten (config.json, mailcove.db) wurden behalten."
  echo "Zum vollständigen Löschen: ./uninstall.sh --purge"
fi

# Eventuelle alte Thunderbird NativeMessaging-Reste mit aufräumen
rm -f \
  "$HOME/Library/Mozilla/NativeMessagingHosts/dev.omathunder.host.json" \
  "$HOME/Library/Application Support/Mozilla/NativeMessagingHosts/dev.omathunder.host.json" \
  "$HOME/Library/Thunderbird/NativeMessagingHosts/dev.omathunder.host.json" \
  "$HOME/.mozilla/native-messaging-hosts/dev.omathunder.host.json" \
  "$HOME/.thunderbird/native-messaging-hosts/dev.omathunder.host.json"

echo "MailCove wurde entfernt."
