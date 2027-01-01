#!/usr/bin/env bash
# Writes the winget manifests for a released version to packaging/winget/ from
# dist/SHA256SUMS.txt. They are submitted by hand as a pull request to microsoft/winget-pkgs,
# below manifests/m/MailCove/MailCove/<version>/ (see packaging/winget/README.md).
set -euo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

VERSION="${1:-$(cat VERSION)}"
OUT_DIR="$ROOT_DIR/packaging/winget"
SUMS_FILE="${SUMS_FILE:-$ROOT_DIR/dist/SHA256SUMS.txt}"
ID="MailCove.MailCove"
SCHEMA="1.28.0"

if [[ ! -f "$SUMS_FILE" ]]; then
  echo "Missing $SUMS_FILE – run ./release.sh first." >&2
  exit 1
fi
sum_of() { awk -v f="$1" '$2 == f {print toupper($1)}' "$SUMS_FILE"; }
SHA_X64="$(sum_of "mailcove-setup-$VERSION-amd64.exe")"
SHA_ARM64="$(sum_of "mailcove-setup-$VERSION-arm64.exe")"
if [[ -z "$SHA_X64" || -z "$SHA_ARM64" ]]; then
  echo "No Windows installers for $VERSION in $SUMS_FILE (./build.sh --windows-setup)." >&2
  exit 1
fi

header() { # manifest type
  echo "# yaml-language-server: \$schema=https://aka.ms/winget-manifest.$1.$SCHEMA.schema.json"
  echo
  echo "PackageIdentifier: $ID"
  echo "PackageVersion: $VERSION"
}
footer() {
  echo "ManifestType: $1"
  echo "ManifestVersion: $SCHEMA"
}
BASE="https://github.com/diver80/mailcove/releases/download/v$VERSION"

mkdir -p "$OUT_DIR"
{
  header version
  echo "DefaultLocale: en-US"
  footer version
} > "$OUT_DIR/$ID.yaml"

{
  header installer
  cat <<EOF
InstallerType: nullsoft
Scope: user
InstallModes:
- interactive
- silent
UpgradeBehavior: install
Protocols:
- mailcove-pair
ProductCode: dev.mailcove.app
Installers:
- Architecture: x64
  InstallerUrl: $BASE/mailcove-setup-$VERSION-amd64.exe
  InstallerSha256: $SHA_X64
- Architecture: arm64
  InstallerUrl: $BASE/mailcove-setup-$VERSION-arm64.exe
  InstallerSha256: $SHA_ARM64
EOF
  footer installer
} > "$OUT_DIR/$ID.installer.yaml"

{
  header defaultLocale
  cat <<EOF
PackageLocale: en-US
Publisher: MailCove
PublisherUrl: https://github.com/diver80
PublisherSupportUrl: https://github.com/diver80/mailcove/issues
PackageName: MailCove
PackageUrl: https://diver80.github.io/mailcove/
License: MIT
LicenseUrl: https://github.com/diver80/mailcove/blob/v$VERSION/LICENSE
ShortDescription: Native email client with calendar and contacts, optional local or cloud AI, S/MIME and OpenPGP.
Moniker: mailcove
Tags:
- calendar
- contacts
- email
- imap
- mail
- openpgp
- smime
ReleaseNotesUrl: https://github.com/diver80/mailcove/releases/tag/v$VERSION
EOF
  footer defaultLocale
} > "$OUT_DIR/$ID.locale.en-US.yaml"

echo "Updated $OUT_DIR for v$VERSION"
