#!/usr/bin/env bash
# Runs the Docker-based integration tests of the mail engine (internal/integration) against
# throwaway GreenMail (IMAP+SMTP), Dovecot (IMAP) and Radicale (CalDAV/CardDAV) containers from
# testdata/integration/compose.yml. Needs Docker with the compose plugin and Go.
#
#   scripts/integration-test.sh                 # up, wait, test, down
#   scripts/integration-test.sh -run TestCalDAV # extra arguments go to `go test`
#   scripts/integration-test.sh --keep          # leave the containers running afterwards
#   scripts/integration-test.sh --print-env     # print the MAILCOVE_IT_* variables only
#
# Nothing here touches MailCove's real config, database or keychain: the tests use fresh temp
# directories and in-memory secrets, and the containers only know test users.
set -euo pipefail

cd "$(dirname "$0")/.."
COMPOSE=(docker compose -f testdata/integration/compose.yml)

print_env() {
	cat <<'EOF'
export MAILCOVE_IT_GREENMAIL_IMAP=127.0.0.1:3143
export MAILCOVE_IT_GREENMAIL_IMAPS=127.0.0.1:3993
export MAILCOVE_IT_GREENMAIL_SMTP=127.0.0.1:3025
export MAILCOVE_IT_DOVECOT_IMAP=127.0.0.1:31143
export MAILCOVE_IT_DOVECOT_IMAPS=127.0.0.1:31993
export MAILCOVE_IT_DOVECOT_PASSWORD=mailcove-it
export MAILCOVE_IT_RADICALE_URL=http://127.0.0.1:5232
export MAILCOVE_IT_RADICALE_USER=mailcove-it
export MAILCOVE_IT_RADICALE_PASSWORD=mailcove-it-dav
EOF
}

keep=0
args=()
for a in "$@"; do
	case "$a" in
	--print-env)
		print_env
		exit 0
		;;
	--keep) keep=1 ;;
	*) args+=("$a") ;;
	esac
done

# wait_banner HOST PORT PREFIX: until the server greets with PREFIX (e.g. "* OK", "220").
wait_banner() {
	local host=$1 port=$2 prefix=$3 line=""
	for _ in $(seq 1 120); do
		if exec 3<>"/dev/tcp/$host/$port" 2>/dev/null; then
			IFS= read -r -t 3 line <&3 || true
			exec 3<&- 3>&-
			if [[ "$line" == "$prefix"* ]]; then
				echo "  $host:$port ready"
				return 0
			fi
		fi
		sleep 1
	done
	echo "  $host:$port did not become ready (last greeting: ${line:-none})" >&2
	return 1
}

wait_http() {
	local url=$1
	for _ in $(seq 1 120); do
		# Any HTTP answer (401 without credentials) means Radicale is up.
		if curl -s -o /dev/null -w '%{http_code}' "$url" | grep -qE '^[1-5][0-9][0-9]$'; then
			echo "  $url ready"
			return 0
		fi
		sleep 1
	done
	echo "  $url did not become ready" >&2
	return 1
}

cleanup() {
	local code=$?
	if [[ $code -ne 0 ]]; then
		echo "--- container logs (last 150 lines each) ---" >&2
		"${COMPOSE[@]}" logs --no-color --tail 150 >&2 || true
	fi
	if [[ $keep -eq 0 ]]; then
		"${COMPOSE[@]}" down -v --remove-orphans >/dev/null 2>&1 || true
	fi
	exit $code
}
trap cleanup EXIT

echo "Starting test servers ..."
"${COMPOSE[@]}" up -d --quiet-pull
wait_banner 127.0.0.1 3143 "* OK"
wait_banner 127.0.0.1 3025 "220"
wait_banner 127.0.0.1 31143 "* OK"
wait_http http://127.0.0.1:5232/

eval "$(print_env)"
echo "Running integration tests ..."
go test -tags integration -race -count=1 -timeout 15m ./internal/integration/... ${args[@]+"${args[@]}"}
