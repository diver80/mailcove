package diagnostics

import (
	"fmt"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"unicode/utf8"
)

// Limits of the report's log sections.
const (
	CrashLogMaxBytes = 6000
	DiagLogMaxLines  = 40
	diagLineMaxRunes = 300
)

// IssueURL opens GitHub's bug form; the diagnostics never go into the URL, the user pastes them.
const IssueURL = "https://github.com/diver80/mailcove/issues/new?template=bug_report.yml"

// MygoModule is the UI toolkit whose version the report names.
const MygoModule = "github.com/egoist/mygo"

// Account is the coarse, non-identifying summary of one mail account. Fill it from config and
// sync status; Build masks the host itself.
type Account struct {
	Host          string // IMAP host (masked by Build)
	AuthType      string // "password" or "xoauth2"
	OAuthProvider string // "google", "microsoft" or ""
	Enabled       bool
	NeedsPassword bool
	State         string // sync state ("idle", "syncing", "error", "stopped")
	ErrorClass    string // class of the last error (e.g. "auth_failed"), never the message
}

// Input is everything the report may contain. Free-text parts (crash log, diag log) are
// scrubbed; Literals names exact personal values (addresses, user names, hosts) to remove.
type Input struct {
	Version   string
	GOOS      string // default runtime.GOOS
	GOARCH    string // default runtime.GOARCH
	Platform  string // "desktop" or "phone"
	Mygo      string // default: from the build info
	ReadOnly  bool
	AIBackend string // backend type only (e.g. "claude-cli", "ollama")
	Accounts  []Account
	CrashLog  string // path of the newest crash log ("" if none)
	DiagLog   string // account diagnostic log text
	Scrubber  Scrubber
}

// MygoVersion reads the mygo module version from the build info ("unknown" when unavailable).
func MygoVersion() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, d := range bi.Deps {
		if d.Path == MygoModule {
			if d.Replace != nil && d.Replace.Version != "" {
				return d.Replace.Version
			}
			return d.Version
		}
	}
	return "unknown"
}

// AccountLiterals returns the exact values of one account to scrub from free text: address,
// user name, display names and hosts (as masked labels).
func AccountLiterals(email, username, name, displayName string, hosts ...string) []Literal {
	var out []Literal
	add := func(v, repl string) {
		if v = strings.TrimSpace(v); len(v) >= 3 {
			out = append(out, Literal{Value: v, Repl: repl})
		}
	}
	add(email, "<email>")
	add(username, "<user>")
	add(name, "<account>")
	add(displayName, "<name>")
	for _, h := range hosts {
		add(h, strings.ReplaceAll(MaskHost(h), " ", "-"))
	}
	return out
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// Build renders the diagnostics text. Everything that is not a fixed label or a fact MailCove
// controls itself passes the scrubber.
func Build(in Input) string {
	sc := in.Scrubber
	var b strings.Builder
	b.WriteString("MailCove diagnostics (no passwords, tokens, mail content or addresses)\n")
	fmt.Fprintf(&b, "Version: %s\n", orDefault(sc.Scrub(in.Version), "unknown"))
	fmt.Fprintf(&b, "OS/arch: %s/%s\n", orDefault(in.GOOS, runtime.GOOS), orDefault(in.GOARCH, runtime.GOARCH))
	fmt.Fprintf(&b, "Platform: %s\n", orDefault(in.Platform, "desktop"))
	fmt.Fprintf(&b, "Go: %s\n", runtime.Version())
	fmt.Fprintf(&b, "mygo: %s\n", orDefault(in.Mygo, MygoVersion()))
	fmt.Fprintf(&b, "Read-only: %s\n", onOff(in.ReadOnly))
	fmt.Fprintf(&b, "AI backend: %s\n", orDefault(safeWord(in.AIBackend), "none"))
	fmt.Fprintf(&b, "Accounts: %d\n", len(in.Accounts))
	for i, a := range in.Accounts {
		auth := "password"
		if strings.EqualFold(a.AuthType, "xoauth2") {
			auth = "oauth2"
			if p := safeWord(a.OAuthProvider); p != "" {
				auth += " (" + p + ")"
			}
		}
		line := fmt.Sprintf("  %d. %s · auth: %s · state: %s", i+1, MaskHost(a.Host), auth, orDefault(safeWord(a.State), "unknown"))
		if c := safeWord(a.ErrorClass); c != "" {
			line += " (" + c + ")"
		}
		if !a.Enabled {
			line += " · disabled"
		}
		if a.NeedsPassword {
			line += " · needs password"
		}
		b.WriteString(line + "\n")
	}

	b.WriteString("\n")
	if in.CrashLog == "" {
		b.WriteString("Last crash: none\n")
	} else {
		head, size := readHead(in.CrashLog, CrashLogMaxBytes)
		fmt.Fprintf(&b, "Last crash (%s, %d bytes):\n", filepath.Base(in.CrashLog), size)
		head = strings.TrimRight(sc.Scrub(trimToValidUTF8(head)), "\n")
		b.WriteString(head + "\n")
		if size > int64(CrashLogMaxBytes) {
			b.WriteString("… (truncated)\n")
		}
	}

	b.WriteString("\n")
	lines := diagLines(in.DiagLog)
	if len(lines) == 0 {
		b.WriteString("Recent account log: empty\n")
	} else {
		fmt.Fprintf(&b, "Recent account log (last %d lines):\n", len(lines))
		for _, l := range lines {
			l = sc.Scrub(l)
			if utf8.RuneCountInString(l) > diagLineMaxRunes {
				l = string([]rune(l)[:diagLineMaxRunes]) + "…"
			}
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// diagLines keeps the last DiagLogMaxLines log lines, without the log's "#" header.
func diagLines(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimRight(l, "\r")
		if strings.TrimSpace(l) == "" || strings.HasPrefix(l, "#") {
			continue
		}
		out = append(out, l)
	}
	if len(out) > DiagLogMaxLines {
		out = out[len(out)-DiagLogMaxLines:]
	}
	return out
}

// safeWord keeps a short identifier (backend type, state, error class) and drops anything else,
// so a stray URL or path can never pass as a "type".
func safeWord(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 40 {
		return ""
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return ""
		}
	}
	return s
}

// trimToValidUTF8 drops bytes that are not valid UTF-8 (e.g. a rune cut off by truncation).
func trimToValidUTF8(s string) string {
	return strings.ToValidUTF8(s, "")
}
