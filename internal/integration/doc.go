// Package integration holds end-to-end tests of the mail engine against real mail, CalDAV and
// CardDAV servers running in containers (testdata/integration/compose.yml).
//
// The tests only build with the "integration" tag, so `go test ./...` and the regular CI never
// run them. They start nothing themselves: they read the server endpoints from MAILCOVE_IT_*
// environment variables and skip with a clear message when a server is not configured.
// scripts/integration-test.sh brings the containers up, runs the tests and tears them down:
//
//	scripts/integration-test.sh
//
// or by hand:
//
//	docker compose -f testdata/integration/compose.yml up -d --wait
//	eval "$(scripts/integration-test.sh --print-env)"
//	go test -tags integration -race -count=1 ./internal/integration/...
//
// Every test uses throwaway users that exist only inside the containers, its own temporary
// database and an in-memory secret store; config.json, the real database and the OS keychain
// are never touched.
package integration
