#!/usr/bin/env bash
# Runs govulncheck and fails only on reachable (called) vulnerabilities that are
# not on the reviewed allow-list (.github/govulncheck-allowlist.txt).
#
# Allow-list entries are "<OSV-ID> <module>" pairs: an ID is only accepted for the
# module it was reviewed for, so a new advisory (or the same ID in another module)
# still fails the check.
#
# Usage: scripts/ci-govulncheck.sh [packages...]   (default: ./...)
# Requires: jq; govulncheck on PATH or GOVULNCHECK=<cmd>.
set -euo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
ALLOWLIST="${GOVULNCHECK_ALLOWLIST:-$ROOT_DIR/.github/govulncheck-allowlist.txt}"
GOVULNCHECK="${GOVULNCHECK:-govulncheck}"
if [[ $# -eq 0 ]]; then
  set -- ./...
fi

report="$(mktemp)"
trap 'rm -f "$report"' EXIT

# JSON mode exits 0 even with findings; real errors (build failures) exit non-zero.
(cd "$ROOT_DIR" && $GOVULNCHECK -format json "$@") >"$report"

# Reachable findings: the first trace frame names a function.
called="$(jq -r 'select(.finding) | .finding | select(.trace[0].function)
  | "\(.osv) \(.trace[0].module) \(.fixed_version // "none")"' "$report" | sort -u)"

allowed=""
if [[ -f "$ALLOWLIST" ]]; then
  allowed="$(sed -e 's/#.*//' -e '/^[[:space:]]*$/d' "$ALLOWLIST" | awk '{print $1" "$2}' | sort -u)"
fi

blocking=()
accepted=()
while IFS= read -r line; do
  [[ -z "$line" ]] && continue
  id_mod="${line% *}"
  if [[ -n "$allowed" ]] && grep -qxF "$id_mod" <<<"$allowed"; then
    accepted+=("$line")
  else
    blocking+=("$line")
  fi
done <<<"$called"

summary() { if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then echo "$*" >>"$GITHUB_STEP_SUMMARY"; fi; }

summary "### govulncheck"
echo "Reachable vulnerabilities accepted via allow-list: ${#accepted[@]}"
for l in ${accepted[@]+"${accepted[@]}"}; do echo "  accepted: $l (id module fixed-in)"; done
summary "Accepted via allow-list: ${#accepted[@]}"

if [[ ${#blocking[@]} -gt 0 ]]; then
  echo "Reachable vulnerabilities NOT on the allow-list: ${#blocking[@]}" >&2
  summary "**Not on the allow-list: ${#blocking[@]}**"
  summary ""
  summary "| OSV | module | fixed in |"
  summary "|---|---|---|"
  for l in "${blocking[@]}"; do
    read -r id mod fixed <<<"$l"
    echo "  $id  $mod  fixed in: $fixed  https://pkg.go.dev/vuln/$id" >&2
    if [[ -n "${GITHUB_ACTIONS:-}" ]]; then
      echo "::warning title=govulncheck $id::$mod is affected by $id (fixed in: $fixed) https://pkg.go.dev/vuln/$id"
    fi
    summary "| [$id](https://pkg.go.dev/vuln/$id) | $mod | $fixed |"
  done
  exit 1
fi
echo "No reachable vulnerabilities outside the allow-list."
summary "No reachable vulnerabilities outside the allow-list."
