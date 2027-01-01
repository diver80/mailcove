#!/usr/bin/env bash
# Publishes the version in ./VERSION: builds and tests, tags, pushes, creates the GitHub release
# with the binaries and app packages, and prints the url/sha256 for the Homebrew formula
# (diver80/homebrew-tap: Formula/mailcove.rb takes the binaries, Casks/mailcove.rb the .dmg).
set -euo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT_DIR"
VERSION="$(cat VERSION)"
TAG="v$VERSION"
REPO="diver80/mailcove"

if [[ -n "$(git status --porcelain)" ]]; then
  echo "Working tree not clean – commit first." >&2
  exit 1
fi
if [[ "$(git rev-parse --abbrev-ref HEAD)" != "main" ]]; then
  echo "Releases are cut from main." >&2
  exit 1
fi
# The release needs the version in all six files (AGENTS.md §6).
VERSION_FILES_OK=true
check_version() { # file, fixed-string pattern
  if ! grep -qF -- "$2" "$1"; then
    echo "$1 does not contain $2" >&2
    VERSION_FILES_OK=false
  fi
}
check_version mygo.json "\"version\": \"$VERSION\""
check_version manifest.json "\"version\": \"$VERSION\""
check_version cmd/mailcove/main.go "var version = \"$VERSION-dev\""
check_version CHANGELOG.md "## $VERSION "
check_version docs/HISTORY.md "$VERSION"
if [[ "$VERSION_FILES_OK" != "true" ]]; then
  echo "Bump the version in all 6 files: VERSION, mygo.json, manifest.json, cmd/mailcove/main.go, CHANGELOG.md, docs/HISTORY.md." >&2
  exit 1
fi

# A re-run after a failed upload is allowed: the tag may exist if it points at HEAD
# and no GitHub release has been published for it yet.
TAG_EXISTS=false
if git rev-parse -q --verify "refs/tags/$TAG" >/dev/null; then
  if [[ "$(git rev-parse "$TAG^{commit}")" != "$(git rev-parse HEAD)" ]]; then
    echo "Tag $TAG exists already on another commit – bump the version in all 6 files (VERSION, mygo.json, manifest.json, cmd/mailcove/main.go, CHANGELOG.md, docs/HISTORY.md)." >&2
    exit 1
  fi
  TAG_EXISTS=true
fi

# Fail before anything is built or pushed when the GitHub CLI cannot publish.
if ! gh auth status >/dev/null 2>&1; then
  echo "gh is not logged in – run 'gh auth login' first." >&2
  exit 1
fi
if gh release view "$TAG" --repo "$REPO" >/dev/null 2>&1; then
  echo "GitHub release $TAG exists already – bump the version for a new release." >&2
  exit 1
fi

# The Android app comes along when the NDK is there (build.sh finds it in the SDK).
# --universal: the macOS app for Intel and Apple silicon, with the .dmg the Homebrew cask takes.
# --windows-setup: the installers the winget manifest points at.
BUILD_FLAGS=(--universal --windows-setup)
if [[ -n "${ANDROID_NDK_HOME:-}" || -d "${ANDROID_HOME:-$HOME/Library/Android/sdk}/ndk" || -d "$HOME/Android/Sdk/ndk" ]]; then
  BUILD_FLAGS+=(--android)
fi
VERSION="$VERSION" ./build.sh ${BUILD_FLAGS[@]+"${BUILD_FLAGS[@]}"}

if [[ "$TAG_EXISTS" != "true" ]]; then
  git tag -a "$TAG" -m "MailCove $VERSION"
fi
# Pushing again is a no-op on a re-run; the release below is the only step that can be
# missing then (re-running this script finishes it).
git push origin main "$TAG"

# Upload files only: dist/ also holds the unpacked MailCove.app directory used by install.sh.
shopt -s nullglob
ASSETS=(dist/mailcove-* dist/MailCove-*.zip dist/android/*.apk dist/android/*.aab dist/android/*/*.apk dist/android/*/*.aab dist/packages/*/* dist/SHA256SUMS.txt)
shopt -u nullglob
if ! gh release create "$TAG" "${ASSETS[@]}" --repo "$REPO" --title "MailCove $VERSION" --generate-notes --verify-tag; then
  echo "GitHub release failed; tag $TAG is pushed. Fix the cause (and delete a half-created release with 'gh release delete $TAG --repo $REPO' if one exists), then re-run ./release.sh." >&2
  exit 1
fi

URL="https://github.com/$REPO/archive/refs/tags/$TAG.tar.gz"
SHA="$(curl -fsSL "$URL" | shasum -a 256 | cut -d' ' -f1)"
echo
echo "Homebrew formula values:"
echo "  url \"$URL\""
echo "  sha256 \"$SHA\""
echo
echo "AUR update:"
echo "  ./scripts/update-aur.sh $VERSION"
echo
echo "winget update:"
echo "  ./scripts/update-winget.sh $VERSION"
