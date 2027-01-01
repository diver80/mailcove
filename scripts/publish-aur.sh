#!/usr/bin/env bash
# Publishes packaging/aur/mailcove-bin to the AUR. Needs an AUR account with this machine's SSH key
# (https://aur.archlinux.org/account). Shows the change and asks before it pushes.
set -euo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
SRC="$ROOT_DIR/packaging/aur/mailcove-bin"
VERSION="$(awk -F= '/^pkgver=/ {print $2}' "$SRC/PKGBUILD")"
EMAIL="$(git -C "$ROOT_DIR" config user.email || true)"
NAME="$(git -C "$ROOT_DIR" config user.name || true)"
if [[ -z "$EMAIL" || -z "$NAME" ]]; then
  echo "Set git user.name and user.email first; the AUR shows both publicly." >&2
  exit 1
fi

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
git clone -q ssh://aur@aur.archlinux.org/mailcove-bin.git "$WORK/aur"
cp "$SRC/PKGBUILD" "$SRC/.SRCINFO" "$SRC/mailcove.desktop" "$WORK/aur/"
cd "$WORK/aur"
git add PKGBUILD .SRCINFO mailcove.desktop
if git diff --cached --quiet; then
  echo "The AUR already has mailcove-bin $VERSION."
  exit 0
fi
git --no-pager diff --cached --stat
echo "The AUR shows this commit publicly as: $NAME <$EMAIL>"
read -r -p "Publish mailcove-bin $VERSION to the AUR? [y/N] " answer
[[ "$answer" == "y" || "$answer" == "Y" ]] || exit 1
git -c user.name="$NAME" -c user.email="$EMAIL" commit -q -m "mailcove-bin $VERSION"
git push origin HEAD:master
