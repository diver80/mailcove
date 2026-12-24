package diagnostics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScrubRemovesSecretsAndPersonalData(t *testing.T) {
	sc := Scrubber{
		Home:     "/Users/alice",
		Literals: AccountLiterals("alice@firma.example", "alice.login", "Firma Postfach", "Alice Example", "mail.firma.example", "smtp.firma.example"),
	}
	in := strings.Join([]string{
		`2026-12-24T06:31:00+01:00 [IMAP] dial host=mail.firma.example:993 tls=tls user=alice.login auth=password pw=(len=12 bytes=12)`,
		`auth_err host=imap.gmail.com:993 user=bob@gmail.com mech=XOAUTH2 err=AUTHENTICATE XOAUTH2 dXNlcj1ib2JAZ21haWwuY29tAWF1dGg9QmVhcmVyIHlhMjk`,
		`Authorization: Bearer ya29.a0AfH6SMBx3kL9qQzR7tY2uVwXyZ0123456789abcdef`,
		`{"password":"hunter2-secret","access_token":"abc","apiKey":"sk-ant-api03-ABCDEFGHIJKLMNOPQRSTUVWXYZ012345"}`,
		`refresh_token=1//0gLongRefreshTokenValue123456789 client_secret=GOCSPX-abcdef`,
		`token: ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZabcdef0123`,
		`jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U`,
		`random 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08 end`,
		`open /Users/alice/Library/Caches/mailcove/crashes/x.log and /home/bob/.config/mailcove and C:\Users\carol\AppData`,
		`dial tcp 192.168.1.20:993: connect: connection refused; [2001:db8::1]:993; fe80::1%en0; 127.0.0.1:1143 ok`,
		`lookup mail.firma.example: no such host; Firma Postfach; signed by Alice Example; cc carol.b@example.org`,
		`goroutine 1 [running]: github.com/diver80/mailcove/internal/nativeui.(*App).renderSettingsBody(0x14000123abc) at 06:31:00`,
	}, "\n")
	out := sc.Scrub(in)
	for _, leak := range []string{
		"alice@firma.example", "bob@gmail.com", "alice.login", "firma.example", "hunter2", "sk-ant-api03",
		"ya29.", "dXNlcj1i", "1//0gLong", "GOCSPX", "ghp_", "eyJhbGci", "9f86d081884c7d659a2feaa0c55ad015",
		"/Users/alice", "/home/bob", `C:\Users\carol`, "alice", "carol", "192.168.1.20", "2001:db8", "fe80::1",
		"Firma Postfach", "Alice Example", "carol.b@",
	} {
		if strings.Contains(out, leak) {
			t.Errorf("scrubbed text still contains %q:\n%s", leak, out)
		}
	}
	for _, keep := range []string{
		"[IMAP] dial host=custom host:993", "auth=password", "pw=(len=12 bytes=12)", "host=gmail.com:993",
		"~/Library/Caches/mailcove/crashes/x.log", "127.0.0.1:1143", "connection refused",
		"(*App).renderSettingsBody(0x14000123abc)", "06:31:00", "2026-12-24T06:31:00+01:00", "<ip>", "<email>",
	} {
		if !strings.Contains(out, keep) {
			t.Errorf("scrubbed text lost %q:\n%s", keep, out)
		}
	}
}

func TestMaskHost(t *testing.T) {
	cases := map[string]string{
		"imap.gmail.com":         "gmail.com",
		"IMAP.GMAIL.COM:993":     "gmail.com",
		"outlook.office365.com":  "office365.com",
		"imap.mail.me.com":       "me.com",
		"mail.firma.example":     "custom host",
		"notgmail.com":           "custom host",
		"127.0.0.1":              "localhost",
		"[::1]:1143":             "localhost",
		"localhost":              "localhost",
		"10.0.0.5":               "<ip>",
		"":                       "none",
		"w0123.kasserver.com":    "kasserver.com",
		"secure.emailsrvr.local": "custom host",
	}
	for in, want := range cases {
		if got := MaskHost(in); got != want {
			t.Errorf("MaskHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildReportContentAndMasking(t *testing.T) {
	dir := t.TempDir()
	crash := filepath.Join(dir, "crash-20261224-063100-42.log")
	body := "mailcove 0.10.31 darwin/arm64 go1.25 started 2026-12-24T06:31:00+01:00\npanic: boom for alice@firma.example\n\ngoroutine 1 [running]:\nmain.main()\n\t/Users/alice/src/mailcove/main.go:10\n" + strings.Repeat("x", CrashLogMaxBytes)
	if err := os.WriteFile(crash, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	out := Build(Input{
		Version:   "0.10.31",
		Platform:  "phone",
		Mygo:      "v1.0.0-beta.15",
		ReadOnly:  true,
		AIBackend: "https://secret.example/v1?key=abc", // not a type: dropped
		Accounts: []Account{
			{Host: "imap.gmail.com", AuthType: "xoauth2", OAuthProvider: "google", Enabled: true, State: "idle"},
			{Host: "mail.firma.example", AuthType: "password", Enabled: false, State: "error", ErrorClass: "auth_failed", NeedsPassword: true},
		},
		CrashLog: crash,
		DiagLog:  "# header\n2026 [IMAP] auth_err host=mail.firma.example:993 user=alice.login mech=PLAIN err=535 auth failed\n",
		Scrubber: Scrubber{Home: "/Users/alice", Literals: AccountLiterals("alice@firma.example", "alice.login", "", "", "mail.firma.example")},
	})
	for _, want := range []string{
		"Version: 0.10.31", "Platform: phone", "mygo: v1.0.0-beta.15", "Read-only: on", "AI backend: none", "Accounts: 2",
		"1. gmail.com · auth: oauth2 (google) · state: idle",
		"2. custom host · auth: password · state: error (auth_failed) · disabled · needs password",
		"Last crash (crash-20261224-063100-42.log", "panic: boom for <email>", "~/src/mailcove/main.go:10", "… (truncated)",
		"Recent account log (last 1 lines):", "host=custom host:993 user=<redacted>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report misses %q:\n%s", want, out)
		}
	}
	for _, leak := range []string{"firma", "alice", "secret.example", "key=abc", "# header"} {
		if strings.Contains(out, leak) {
			t.Errorf("report leaks %q:\n%s", leak, out)
		}
	}
	if strings.Count(out, "x") > CrashLogMaxBytes {
		t.Error("crash log not truncated")
	}
}

func TestNewestCrashLogSkipsCleanAndCurrent(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	old := write("crash-20261201-100000-1.log", "header\npanic: old\n")
	write("crash-20261202-100000-2.log", "header only\n")
	cur := write("crash-20261224-100000-3.log", "header\npanic: current run\n")
	if got := NewestCrashLog(dir, cur); got != old {
		t.Fatalf("NewestCrashLog = %q, want %q", got, old)
	}
	if got := NewestCrashLog(dir, ""); got != cur {
		t.Fatalf("NewestCrashLog without exclude = %q", got)
	}
	if NewestCrashLog("", "") != "" || NewestCrashLog(filepath.Join(dir, "missing"), "") != "" {
		t.Fatal("missing dir must yield none")
	}
}
