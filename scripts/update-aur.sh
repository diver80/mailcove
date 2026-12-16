#!/usr/bin/env bash
# Regenerates packaging/aur/mailcove-bin/{PKGBUILD,.SRCINFO} from VERSION and dist/SHA256SUMS.txt.
set -euo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

VERSION="${1:-$(cat VERSION)}"
AUR_DIR="$ROOT_DIR/packaging/aur/mailcove-bin"
SUMS_FILE="$ROOT_DIR/dist/SHA256SUMS.txt"

if [[ ! -f "$SUMS_FILE" ]]; then
  echo "Missing $SUMS_FILE – run ./build.sh or ./release.sh first." >&2
  exit 1
fi

sha_of() { shasum -a 256 "$1" | awk '{print $1}'; }
dist_sha() { awk -v f="$1" '$2 == f {print $1}' "$SUMS_FILE"; }

SHA_AMD64="$(dist_sha mailcove-linux-amd64)"
SHA_ARM64="$(dist_sha mailcove-linux-arm64)"
SHA_DESKTOP="$(sha_of "$AUR_DIR/mailcove.desktop")"
SHA_ICON="$(sha_of "$ROOT_DIR/resources/icon.png")"
SHA_LICENSE="$(sha_of "$ROOT_DIR/LICENSE")"
SHA_WIDGET="$(sha_of "$ROOT_DIR/omarchy/BarWidget.qml")"

if [[ -z "$SHA_AMD64" || -z "$SHA_ARM64" ]]; then
  echo "Could not find Linux binary checksums in $SUMS_FILE" >&2
  exit 1
fi

cat > "$AUR_DIR/PKGBUILD" <<EOF
# Maintainer: Frank Hess <https://github.com/diver80>
pkgname=mailcove-bin
pkgver=${VERSION}
pkgrel=1
pkgdesc="Native Go + MyGo IMAP/SMTP email, calendar & contacts client with optional local/cloud AI and live Omarchy theme sync"
arch=('x86_64' 'aarch64')
url="https://diver80.github.io/mailcove/"
license=('MIT')
provides=('mailcove')
conflicts=('mailcove' 'mailcove-git')
depends=('gtk4' 'libsecret' 'libnotify')
optdepends=(
  'webkitgtk-6.0: rich HTML compose editor and inline split-panel browser preview'
  'gnome-keyring: Secret Service that keeps the master key of the stored passwords (or KWallet, KeePassXC)'
  'ollama: local private AI assistant'
)
options=('!strip' '!debug')

source=(
  "mailcove.desktop"
  "mailcove-icon-\${pkgver}.png::https://raw.githubusercontent.com/diver80/mailcove/v\${pkgver}/resources/icon.png"
  "mailcove-LICENSE-\${pkgver}::https://raw.githubusercontent.com/diver80/mailcove/v\${pkgver}/LICENSE"
  "mailcove-BarWidget-\${pkgver}.qml::https://raw.githubusercontent.com/diver80/mailcove/v\${pkgver}/omarchy/BarWidget.qml"
)
source_x86_64=(
  "mailcove-\${pkgver}-x86_64::https://github.com/diver80/mailcove/releases/download/v\${pkgver}/mailcove-linux-amd64"
)
source_aarch64=(
  "mailcove-\${pkgver}-aarch64::https://github.com/diver80/mailcove/releases/download/v\${pkgver}/mailcove-linux-arm64"
)

sha256sums=(
  '${SHA_DESKTOP}'
  '${SHA_ICON}'
  '${SHA_LICENSE}'
  '${SHA_WIDGET}'
)
sha256sums_x86_64=(
  '${SHA_AMD64}'
)
sha256sums_aarch64=(
  '${SHA_ARM64}'
)

package() {
  install -Dm755 "\${srcdir}/mailcove-\${pkgver}-\${CARCH}" "\${pkgdir}/usr/bin/mailcove"
  install -Dm644 "\${srcdir}/mailcove.desktop" "\${pkgdir}/usr/share/applications/mailcove.desktop"
  install -Dm644 "\${srcdir}/mailcove-icon-\${pkgver}.png" "\${pkgdir}/usr/share/icons/hicolor/256x256/apps/mailcove.png"
  install -Dm644 "\${srcdir}/mailcove-BarWidget-\${pkgver}.qml" "\${pkgdir}/usr/share/mailcove/omarchy/BarWidget.qml"
  install -Dm644 "\${srcdir}/mailcove-LICENSE-\${pkgver}" "\${pkgdir}/usr/share/licenses/\${pkgname}/LICENSE"
}
EOF

cat > "$AUR_DIR/.SRCINFO" <<EOF
pkgbase = mailcove-bin
	pkgdesc = Native Go + MyGo IMAP/SMTP email, calendar & contacts client with optional local/cloud AI and live Omarchy theme sync
	pkgver = ${VERSION}
	pkgrel = 1
	url = https://diver80.github.io/mailcove/
	arch = x86_64
	arch = aarch64
	license = MIT
	depends = gtk4
	depends = libsecret
	depends = libnotify
	optdepends = webkitgtk-6.0: rich HTML compose editor and inline split-panel browser preview
	optdepends = gnome-keyring: Secret Service that keeps the master key of the stored passwords (or KWallet, KeePassXC)
	optdepends = ollama: local private AI assistant
	provides = mailcove
	conflicts = mailcove
	conflicts = mailcove-git
	options = !strip
	options = !debug
	source = mailcove.desktop
	source = mailcove-icon-${VERSION}.png::https://raw.githubusercontent.com/diver80/mailcove/v${VERSION}/resources/icon.png
	source = mailcove-LICENSE-${VERSION}::https://raw.githubusercontent.com/diver80/mailcove/v${VERSION}/LICENSE
	source = mailcove-BarWidget-${VERSION}.qml::https://raw.githubusercontent.com/diver80/mailcove/v${VERSION}/omarchy/BarWidget.qml
	sha256sums = ${SHA_DESKTOP}
	sha256sums = ${SHA_ICON}
	sha256sums = ${SHA_LICENSE}
	sha256sums = ${SHA_WIDGET}
	source_x86_64 = mailcove-${VERSION}-x86_64::https://github.com/diver80/mailcove/releases/download/v${VERSION}/mailcove-linux-amd64
	sha256sums_x86_64 = ${SHA_AMD64}
	source_aarch64 = mailcove-${VERSION}-aarch64::https://github.com/diver80/mailcove/releases/download/v${VERSION}/mailcove-linux-arm64
	sha256sums_aarch64 = ${SHA_ARM64}

pkgname = mailcove-bin
EOF

echo "Updated $AUR_DIR/PKGBUILD and .SRCINFO for v${VERSION}"
