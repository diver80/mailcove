#!/usr/bin/env bash
# make-db-fixture.sh <git-tag> — build a database UPGRADE fixture from an old MailCove release.
#
# Why: an update must never lose data or crash-loop on start. TestUpgradeFromFixtures
# (internal/mailengine/upgrade_fixtures_test.go) opens databases written by OLD releases with the
# CURRENT code and checks that nothing was lost. Every schema change therefore needs a fixture of
# the last release before it (see AGENTS.md, release section).
#
# How:
#   1. checks out <git-tag> into a temporary git worktree under /tmp (removed afterwards),
#   2. copies internal/mailengine/testdata/fixturegen/fixturegen_test.go and the shared helpers
#      internal/mailengine/upgrade_fixture_helpers_test.go into that checkout's
#      internal/mailengine package (rewriting the module path for pre-0.8.6 tags),
#   3. runs it there with `go test -tags fixturegen`, so the DB is created by THAT release's
#      OpenStore and filled through THAT release's store APIs,
#   4. writes internal/mailengine/testdata/dbfixtures/<tag>.db.gz (gzip -9) and <tag>.json.
#
# What each fixture contains (all synthetic, deterministic, no real user data):
#   - 2 accounts (acc-work, acc-home), 9 folders incl. a nested one, Sent, Archive and Trash
#   - 200 messages with fetched text bodies (some HTML, CC, attachments metadata), grouped into
#     threads via Message-ID/In-Reply-To/References, a read/unread/flagged mix (partly set via
#     UpdateMessageLocal), 6 messages snoozed until 2100, newsletters with List-Unsubscribe from
#     3 senders, known search words (zephyrquartz, marmaladeorbit, überweisungsbeleg,
#     kaleidoscopia, obsidianfjord) planted in subjects/bodies/senders/trash
#   - 3 calendars (local default, a second local one, a read-only iCal subscription) with single,
#     all-day, multi-day and recurring events: RRULE COUNT and UNTIL, EXDATE, a RECURRENCE-ID
#     override and a yearly all-day series
#   - 25 contacts, 6 filter rules, 4 outbox items (2 queued, 1 failed with error, 1 scheduled),
#     2 ICS RSVP entries in kv_meta
# The manifest (<tag>.json) holds the expected counts, search hits, thread groups, recurrence
# expansion counts, outbox checksums and digests over message content and flags.
#
# Oldest supported tag: v0.8.0 (first release with snooze; the generator only uses store APIs that
# exist there). v0.9.x and v0.10.0 have a byte-identical store layer, so one fixture covers them.
#
# The script never touches your real MailCove data: HOME and XDG dirs point into the temp dir
# while the old code runs.
set -euo pipefail

tag="${1:-}"
if [[ -z "$tag" ]]; then
	echo "usage: $0 <git-tag>   (e.g. v0.10.31)" >&2
	exit 2
fi

repo="$(git rev-parse --show-toplevel)"
cd "$repo"
git rev-parse -q --verify "refs/tags/$tag" >/dev/null || { echo "unknown tag: $tag" >&2; exit 2; }

gen="$repo/internal/mailengine/testdata/fixturegen/fixturegen_test.go"
helpers="$repo/internal/mailengine/upgrade_fixture_helpers_test.go"
outdir="$repo/internal/mailengine/testdata/dbfixtures"
mkdir -p "$outdir"

tmp="$(mktemp -d /tmp/mailcove-fixture.XXXXXX)"
src="$tmp/src"
cleanup() {
	git -C "$repo" worktree remove --force "$src" >/dev/null 2>&1 || true
	rm -rf "$tmp"
}
trap cleanup EXIT

git worktree add --detach "$src" "$tag" >/dev/null

module="$(awk '/^module /{print $2; exit}' "$src/go.mod")"
sed "s#github.com/diver80/mailcove/#${module}/#g" "$gen" >"$src/internal/mailengine/zz_fixturegen_test.go"
# A tag that already has the helpers gets today's in their place: twice would not compile.
helpers_dst="$src/internal/mailengine/zz_fixture_helpers_test.go"
if [[ -f "$src/internal/mailengine/upgrade_fixture_helpers_test.go" ]]; then
	helpers_dst="$src/internal/mailengine/upgrade_fixture_helpers_test.go"
fi
sed "s#github.com/diver80/mailcove/#${module}/#g" "$helpers" >"$helpers_dst"

# Keep the Go caches, sandbox everything else the old code could look at.
gomodcache="$(go env GOMODCACHE)"
gocache="$(go env GOCACHE)"
gopath="$(go env GOPATH)"
mkdir -p "$tmp/home" "$tmp/xdg-config" "$tmp/xdg-data" "$tmp/out"

db="$tmp/out/$tag.db"
(
	cd "$src"
	env HOME="$tmp/home" XDG_CONFIG_HOME="$tmp/xdg-config" XDG_DATA_HOME="$tmp/xdg-data" \
		GOMODCACHE="$gomodcache" GOCACHE="$gocache" GOPATH="$gopath" GOFLAGS=-mod=mod \
		FIXTURE_OUT="$db" FIXTURE_TAG="$tag" \
		go test -tags fixturegen -run '^TestGenerateUpgradeFixture$' -count=1 -v ./internal/mailengine
)

[[ -s "$db" ]] || { echo "generator did not write $db" >&2; exit 1; }
gzip -9 -n -c "$db" >"$outdir/$tag.db.gz"
cp "$tmp/out/$tag.json" "$outdir/$tag.json"
echo "wrote $outdir/$tag.db.gz ($(wc -c <"$outdir/$tag.db.gz" | tr -d ' ') bytes) and $outdir/$tag.json"
