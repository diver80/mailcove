#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
DIST_DIR="$ROOT_DIR/dist"
VERSION="${VERSION:-$(cat "$ROOT_DIR/VERSION")}"
MYGO_VERSION="${MYGO_VERSION:-$(awk '/github\.com\/egoist\/mygo / {print $2; exit}' "$ROOT_DIR/go.mod")}"
MYGO_VERSION="${MYGO_VERSION:-v1.0.0-beta.9}"

# UPDATE_CHECK=off builds MailCove without its daily GitHub release check (main.updateCheck):
# for package-manager builds (distro packages, Homebrew from source, …) that deliver updates
# themselves. The "Check for updates" setting then disappears from Settings. Default: on.
UPDATE_CHECK="${UPDATE_CHECK:-on}"
case "$UPDATE_CHECK" in
  on|off) ;;
  *) echo "ERROR: UPDATE_CHECK must be 'on' or 'off' (got '$UPDATE_CHECK')" >&2; exit 1 ;;
esac
GO_X_FLAGS="-X main.version=${VERSION} -X main.updateCheck=${UPDATE_CHECK}"

BUILD_PACKAGES=false
BUILD_UNIVERSAL=false
BUILD_ANDROID=false
BUILD_ANDROID_CI=false
BUILD_WINDOWS_SETUP=false
SKIP_TESTS=false

usage() {
  cat <<EOF
MailCove Multi-Platform Build Script (mygo ${MYGO_VERSION})

Usage: ./build.sh [options]
  --packages     Build platform installers/packages via mygo build
                 (macOS .dmg, Linux .tar.gz/.deb/.rpm/PKGBUILD, Windows .exe)
  --universal    Build macOS Universal binary (darwin/universal .app + .dmg)
  --android      Build Android APK/AAB (android/arm64) via mygo build (requires Android NDK)
  --android-ci   CI check only: build just the Android APK/AAB, signed with the Android
                 debug key, into dist/android-ci. Never reads or needs the release
                 keystore; skips the tests; not combinable with other build options.
  --windows-setup  Build the Windows installers (mailcove-setup-<version>-<arch>.exe;
                 needs NSIS: brew install makensis)
  --skip-tests   Skip 'go vet ./... && go test -race -count=1 ./...'
  -h, --help     Show this help

Environment:
  UPDATE_CHECK=off  Build without the daily GitHub release check (package-manager builds)
EOF
}

for arg in "$@"; do
  case "$arg" in
    --packages)   BUILD_PACKAGES=true ;;
    --universal)  BUILD_UNIVERSAL=true ;;
    --android)    BUILD_ANDROID=true ;;
    --android-ci) BUILD_ANDROID_CI=true ;;
    --windows-setup) BUILD_WINDOWS_SETUP=true ;;
    --skip-tests) SKIP_TESTS=true ;;
    -h|--help)    usage; exit 0 ;;
    *)
      echo "Unknown option: $arg" >&2
      usage >&2
      exit 1
      ;;
  esac
done

if [[ "$BUILD_ANDROID_CI" == "true" ]] && \
   [[ "$BUILD_ANDROID" == "true" || "$BUILD_PACKAGES" == "true" || "$BUILD_UNIVERSAL" == "true" || "$BUILD_WINDOWS_SETUP" == "true" ]]; then
  echo "ERROR: --android-ci builds only the debug-signed Android app; drop --android/--packages/--universal/--windows-setup." >&2
  exit 1
fi

# mygo skips the installer without NSIS; stop before the long build instead.
if [[ "$BUILD_WINDOWS_SETUP" == "true" ]] && ! command -v makensis >/dev/null 2>&1; then
  echo "ERROR: --windows-setup needs NSIS (brew install makensis / apt install nsis)." >&2
  exit 1
fi

# find_android_ndk sets ANDROID_SDK and NDK_DIR, or exits with a hint.
find_android_ndk() {
  local default_sdk="$HOME/Android/Sdk"
  if [[ "$(uname -s)" == "Darwin" ]]; then
    default_sdk="$HOME/Library/Android/sdk"
  fi
  ANDROID_SDK="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-$default_sdk}}"
  NDK_DIR="${ANDROID_NDK_HOME:-${ANDROID_NDK_ROOT:-}}"
  if [[ -z "$NDK_DIR" && -d "$ANDROID_SDK/ndk" ]]; then
    NDK_DIR="$(ls -1d "$ANDROID_SDK"/ndk/* 2>/dev/null | sort -V | tail -n 1 || true)"
  fi
  if [[ -z "$NDK_DIR" || ! -d "$NDK_DIR" ]]; then
    echo "ERROR: Android NDK not found (SDK: ${ANDROID_SDK})." >&2
    echo "Install it via Android Studio -> SDK Manager -> SDK Tools -> NDK (Side by side)," >&2
    echo "or via: sdkmanager 'ndk;27.2.12479018' and export ANDROID_NDK_HOME." >&2
    exit 1
  fi
}

rm -rf "$DIST_DIR"
mkdir -p "$DIST_DIR"

if [[ "$BUILD_ANDROID_CI" == "true" ]]; then
  # CI build check: same mygo release build as --android, but signed with the Android
  # debug key (Gradle's ~/.android/debug.keystore). It runs in a staging copy of the
  # source without .signing/ and with android.keystore/keyAlias removed from mygo.json,
  # and without any keystore password in the environment, so the release key can be
  # neither read nor required. The result is for build verification only: a
  # debug-signed APK cannot update an installed release build. release.sh does not use
  # this mode and still requires the release keystore.
  find_android_ndk
  command -v rsync >/dev/null 2>&1 || { echo "ERROR: --android-ci needs rsync." >&2; exit 1; }
  command -v python3 >/dev/null 2>&1 || { echo "ERROR: --android-ci needs python3." >&2; exit 1; }
  STAGE_DIR="$(mktemp -d "${TMPDIR:-/tmp}/mailcove-android-ci.XXXXXX")"
  trap 'rm -rf "$STAGE_DIR"' EXIT
  rsync -a --exclude='/.git' --exclude='/.signing' --exclude='/dist' --exclude='/.mygo' \
    --exclude='/tmp' --exclude='/build' "$ROOT_DIR/" "$STAGE_DIR/"
  python3 -I - "$STAGE_DIR/mygo.json" <<'PY'
import json, sys
path = sys.argv[1]
with open(path, encoding="utf-8") as f:
    cfg = json.load(f)
android = cfg.get("android", {})
android.pop("keystore", None)
android.pop("keyAlias", None)
with open(path, "w", encoding="utf-8") as f:
    json.dump(cfg, f, indent=2)
    f.write("\n")
PY
  if grep -q '"keystore"' "$STAGE_DIR/mygo.json" || [[ -e "$STAGE_DIR/.signing" ]]; then
    echo "ERROR: staging copy still references a release keystore; refusing to build." >&2
    exit 1
  fi
  echo "==> Building Android (${ANDROID_PLATFORMS:-android/arm64}, debug key, CI) via mygo@${MYGO_VERSION}..."
  (cd "$STAGE_DIR" && env -u MYGO_ANDROID_KEYSTORE_PASSWORD -u MYGO_ANDROID_KEY_PASSWORD \
    ANDROID_NDK_HOME="$NDK_DIR" MYGO_LDFLAGS="${GO_X_FLAGS}" \
    go run "github.com/egoist/mygo/cmd/mygo@${MYGO_VERSION}" build \
      -platform "${ANDROID_PLATFORMS:-android/arm64}" -o "$DIST_DIR/android-ci")
  echo "==> Android CI build complete (debug-signed, not for distribution):"
  find "$DIST_DIR/android-ci" -type f \( -name '*.apk' -o -name '*.aab' \) -exec ls -lh {} +
  exit 0
fi

if [[ "$SKIP_TESTS" != "true" ]]; then
  echo "==> Running go vet and Go unit tests (-race, AGENTS.md §5)..."
  (cd "$ROOT_DIR" && go vet ./... && go test -race -count=1 ./...)
fi

TARGETS=(
  "darwin/arm64"
  "darwin/amd64"
  "linux/amd64"
  "linux/arm64"
  "windows/amd64"
  "windows/arm64"
)

echo "==> Cross-compiling MailCove ($VERSION) for Desktop platforms..."
for target in "${TARGETS[@]}"; do
  GOOS="${target%/*}"
  GOARCH="${target#*/}"
  EXE=""
  if [[ "$GOOS" == "windows" ]]; then
    EXE=".exe"
  fi
  OUT_NAME="mailcove-${GOOS}-${GOARCH}${EXE}"
  echo "  - building $OUT_NAME"
  (cd "$ROOT_DIR" && CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" \
    go build -trimpath -ldflags="-s -w ${GO_X_FLAGS}" \
    -o "$DIST_DIR/$OUT_NAME" ./cmd/mailcove)
done

if [[ "$(uname -s)" == "Darwin" ]]; then
  HOST_ARCH="$(uname -m)"
  case "$HOST_ARCH" in
    x86_64|amd64) HOST_ARCH="amd64" ;;
    arm64|aarch64) HOST_ARCH="arm64" ;;
  esac

  MAC_PLATFORM="darwin/${HOST_ARCH}"
  MAC_OUT_SUB="darwin-${HOST_ARCH}"
  DMG_FLAG="-skip-dmg"
  if [[ "$BUILD_UNIVERSAL" == "true" ]]; then
    MAC_PLATFORM="darwin/universal"
    MAC_OUT_SUB="darwin-universal"
    DMG_FLAG=""
  elif [[ "$BUILD_PACKAGES" == "true" ]]; then
    DMG_FLAG=""
  fi

  echo "==> Building macOS .app bundle (${MAC_PLATFORM}) via mygo@${MYGO_VERSION}..."
  (cd "$ROOT_DIR" && MYGO_LDFLAGS="${GO_X_FLAGS}" \
    go run "github.com/egoist/mygo/cmd/mygo@${MYGO_VERSION}" build \
      -platform "${MAC_PLATFORM}" ${DMG_FLAG} -o "$DIST_DIR")

  rm -rf "$DIST_DIR/MailCove.app"
  cp -R "$DIST_DIR/${MAC_OUT_SUB}/MailCove.app" "$DIST_DIR/MailCove.app"
  if compgen -G "$DIST_DIR/${MAC_OUT_SUB}/*.dmg" >/dev/null 2>&1; then
    mv "$DIST_DIR/${MAC_OUT_SUB}"/*.dmg "$DIST_DIR/"
  fi
  rm -rf "$DIST_DIR/${MAC_OUT_SUB}"

  APP_VERSION="$("$DIST_DIR/MailCove.app/Contents/MacOS/MailCove" --version 2>/dev/null || true)"
  if [[ "$APP_VERSION" != "mailcove ${VERSION}" ]]; then
    echo "MailCove.app reports '$APP_VERSION', expected 'mailcove ${VERSION}'" >&2
    exit 1
  fi
  # Release asset: a zipped bundle keeps symlinks, permissions and extended attributes intact.
  (cd "$DIST_DIR" && ditto -c -k --keepParent MailCove.app "MailCove-${MAC_OUT_SUB}.zip")
fi

if [[ "$BUILD_PACKAGES" == "true" ]]; then
  echo "==> Building Linux (.tar.gz/.deb/.rpm/PKGBUILD) & Windows packages via mygo@${MYGO_VERSION}..."
  (cd "$ROOT_DIR" && MYGO_LDFLAGS="${GO_X_FLAGS}" \
    go run "github.com/egoist/mygo/cmd/mygo@${MYGO_VERSION}" build \
      -platform "linux/amd64,linux/arm64,windows/amd64,windows/arm64" -skip-installer -o "$DIST_DIR/packages")
fi

if [[ "$BUILD_WINDOWS_SETUP" == "true" ]]; then
  # Per-user installers with a Start menu entry, without a console window. winget takes these.
  echo "==> Building Windows installers via mygo@${MYGO_VERSION}..."
  (cd "$ROOT_DIR" && MYGO_LDFLAGS="${GO_X_FLAGS}" \
    go run "github.com/egoist/mygo/cmd/mygo@${MYGO_VERSION}" build \
      -platform "windows/amd64,windows/arm64" -o "$DIST_DIR/windows-setup")
  for arch in amd64 arm64; do
    mv "$DIST_DIR/windows-setup/windows-$arch/mailcove-setup-$VERSION-$arch.exe" "$DIST_DIR/"
  done
  rm -rf "$DIST_DIR/windows-setup"
fi

if [[ "$BUILD_ANDROID" == "true" ]]; then
  echo "==> Checking Android toolchain (mygo@${MYGO_VERSION} doctor)..."
  find_android_ndk
  # Release signing: every APK must carry the same key, or Android refuses it as an update.
  # mygo.json points at .signing/android-release.jks (gitignored, usually a symlink to a keystore
  # kept outside the repo); its password comes from MYGO_ANDROID_KEYSTORE_PASSWORD or, on macOS,
  # the Keychain item "mailcove-android-keystore".
  KEYSTORE="$ROOT_DIR/.signing/android-release.jks"
  if [[ ! -f "$KEYSTORE" ]]; then
    echo "ERROR: Android release keystore missing: $KEYSTORE" >&2
    echo "Link or copy the MailCove release keystore there (see AGENTS.md, "Android signing")." >&2
    exit 1
  fi
  if [[ -z "${MYGO_ANDROID_KEYSTORE_PASSWORD:-}" ]] && command -v security >/dev/null 2>&1; then
    MYGO_ANDROID_KEYSTORE_PASSWORD="$(security find-generic-password -s mailcove-android-keystore -w 2>/dev/null || true)"
  fi
  if [[ -z "${MYGO_ANDROID_KEYSTORE_PASSWORD:-}" ]]; then
    echo "ERROR: set MYGO_ANDROID_KEYSTORE_PASSWORD (or the Keychain item mailcove-android-keystore)." >&2
    exit 1
  fi
  export MYGO_ANDROID_KEYSTORE_PASSWORD
  echo "==> Building Android (${ANDROID_PLATFORMS:-android/arm64}) via mygo@${MYGO_VERSION}..."
  (cd "$ROOT_DIR" && ANDROID_NDK_HOME="$NDK_DIR" MYGO_LDFLAGS="${GO_X_FLAGS}" \
    go run "github.com/egoist/mygo/cmd/mygo@${MYGO_VERSION}" build \
      -platform "${ANDROID_PLATFORMS:-android/arm64}" -o "$DIST_DIR/android")
fi

echo "==> Writing SHA256 checksums..."
shopt -s nullglob
ASSETS=()
for f in "$DIST_DIR"/mailcove-* "$DIST_DIR"/MailCove-*.zip; do
  [[ -f "$f" ]] && ASSETS+=("$(basename "$f")")
done
for sub in packages android; do
  if [[ -d "$DIST_DIR/$sub" ]]; then
    while IFS= read -r -d '' f; do
      ASSETS+=("${f#"$DIST_DIR"/}")
    done < <(find "$DIST_DIR/$sub" -type f -print0 | sort -z)
  fi
done
shopt -u nullglob
if [[ ${#ASSETS[@]} -gt 0 ]]; then
  if command -v shasum >/dev/null 2>&1; then
    (cd "$DIST_DIR" && shasum -a 256 "${ASSETS[@]}" > SHA256SUMS.txt)
  elif command -v sha256sum >/dev/null 2>&1; then
    (cd "$DIST_DIR" && sha256sum "${ASSETS[@]}" > SHA256SUMS.txt)
  fi
fi

echo "==> Build complete:"
ls -lh "$DIST_DIR"
