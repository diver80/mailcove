//go:build integration

package integration

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Server endpoints. Everything is optional: a test that needs a server that is not configured
// skips with a message naming the variable. scripts/integration-test.sh --print-env prints the
// values for testdata/integration/compose.yml.
const (
	// GreenMail: IMAP + SMTP in one container; SMTP delivers into the same mailboxes.
	envGreenMailIMAP  = "MAILCOVE_IT_GREENMAIL_IMAP"  // plain IMAP, e.g. 127.0.0.1:3143
	envGreenMailIMAPS = "MAILCOVE_IT_GREENMAIL_IMAPS" // implicit TLS (self-signed), e.g. 127.0.0.1:3993
	envGreenMailSMTP  = "MAILCOVE_IT_GREENMAIL_SMTP"  // plain SMTP with AUTH, e.g. 127.0.0.1:3025
	// Dovecot 2.4: a production IMAP server (IDLE, MOVE, CONDSTORE/QRESYNC, SPECIAL-USE,
	// IMAP4rev2). IMAP only: mails are seeded with APPEND.
	envDovecotIMAP     = "MAILCOVE_IT_DOVECOT_IMAP"     // plain IMAP, e.g. 127.0.0.1:31143
	envDovecotIMAPS    = "MAILCOVE_IT_DOVECOT_IMAPS"    // implicit TLS (self-signed), e.g. 127.0.0.1:31993
	envDovecotPassword = "MAILCOVE_IT_DOVECOT_PASSWORD" // the container's USER_PASSWORD (throwaway)
	// Radicale: CalDAV + CardDAV.
	envRadicaleURL      = "MAILCOVE_IT_RADICALE_URL"      // e.g. http://127.0.0.1:5232
	envRadicaleUser     = "MAILCOVE_IT_RADICALE_USER"     // throwaway user from testdata/integration/radicale/users
	envRadicalePassword = "MAILCOVE_IT_RADICALE_PASSWORD" // its password
)

const itDomain = "example.test"

// mailServer is one IMAP (and maybe SMTP) server under test.
type mailServer struct {
	Name  string
	IMAP  string // host:port, plain IMAP on loopback
	IMAPS string // host:port, implicit TLS with a self-signed certificate ("" = not tested)
	SMTP  string // host:port, plain SMTP with AUTH on loopback ("" = no SMTP: seed with APPEND)
	// password is accepted for every user: GreenMail runs with authentication disabled (it
	// creates a user on first login), Dovecot's static passdb takes one password for all users.
	password string
}

func (s mailServer) hasSMTP() bool { return s.SMTP != "" }

// newUser returns a fresh address on this server, so tests never see each other's mail.
func (s mailServer) newUser(t testing.TB, label string) string {
	t.Helper()
	return fmt.Sprintf("it-%s-%s@%s", label, randHex(4), itDomain)
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func envAddr(name string) string {
	return strings.TrimSpace(os.Getenv(name))
}

// mailServers lists the configured mail servers.
func mailServers() []mailServer {
	var out []mailServer
	if a := envAddr(envGreenMailIMAP); a != "" {
		out = append(out, mailServer{
			Name:     "greenmail",
			IMAP:     a,
			IMAPS:    envAddr(envGreenMailIMAPS),
			SMTP:     envAddr(envGreenMailSMTP),
			password: "greenmail-it",
		})
	}
	if a := envAddr(envDovecotIMAP); a != "" {
		pw := os.Getenv(envDovecotPassword)
		if pw == "" {
			pw = "mailcove-it"
		}
		out = append(out, mailServer{
			Name:     "dovecot",
			IMAP:     a,
			IMAPS:    envAddr(envDovecotIMAPS),
			password: pw,
		})
	}
	return out
}

const skipHint = "run scripts/integration-test.sh (needs Docker) or set the MAILCOVE_IT_* variables, see internal/integration/doc.go"

// forEachServer runs fn as a subtest for every configured mail server; needSMTP limits it to
// servers that can deliver mail sent over SMTP.
func forEachServer(t *testing.T, needSMTP bool, fn func(t *testing.T, srv mailServer)) {
	t.Helper()
	servers := mailServers()
	if len(servers) == 0 {
		t.Skipf("no mail server configured (%s or %s): %s", envGreenMailIMAP, envDovecotIMAP, skipHint)
	}
	ran := false
	for _, srv := range servers {
		if needSMTP && !srv.hasSMTP() {
			continue
		}
		ran = true
		t.Run(srv.Name, func(t *testing.T) {
			t.Parallel()
			fn(t, srv)
		})
	}
	if !ran {
		t.Skipf("no mail server with SMTP configured (%s): %s", envGreenMailSMTP, skipHint)
	}
}

// smtpServer returns the first server that can deliver SMTP mail, or skips.
func smtpServer(t *testing.T) mailServer {
	t.Helper()
	for _, s := range mailServers() {
		if s.hasSMTP() {
			return s
		}
	}
	t.Skipf("no mail server with SMTP configured (%s): %s", envGreenMailSMTP, skipHint)
	return mailServer{}
}

type davServer struct {
	URL      string // base URL, e.g. http://127.0.0.1:5232
	User     string
	Password string
}

func radicale(t *testing.T) davServer {
	t.Helper()
	u := strings.TrimRight(envAddr(envRadicaleURL), "/")
	if u == "" {
		t.Skipf("no CalDAV/CardDAV server configured (%s): %s", envRadicaleURL, skipHint)
	}
	s := davServer{URL: u, User: os.Getenv(envRadicaleUser), Password: os.Getenv(envRadicalePassword)}
	if s.User == "" || s.Password == "" {
		t.Fatalf("%s is set but %s / %s are not", envRadicaleURL, envRadicaleUser, envRadicalePassword)
	}
	return s
}

func splitHostPort(t testing.TB, addr string) (string, int) {
	t.Helper()
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("bad address %q: %v", addr, err)
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		t.Fatalf("bad port in %q: %v", addr, err)
	}
	return h, port
}

// waitFor polls cond until it reports true or timeout passes; the last detail goes into the
// failure message.
func waitFor(t testing.TB, timeout time.Duration, what string, cond func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	delay := 50 * time.Millisecond
	var detail string
	for {
		ok, d := cond()
		if ok {
			return
		}
		detail = d
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s: %s", timeout, what, detail)
		}
		time.Sleep(delay)
		if delay < 500*time.Millisecond {
			delay *= 2
		}
	}
}
