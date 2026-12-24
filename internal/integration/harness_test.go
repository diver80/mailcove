//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/events"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/secretstore"
	"github.com/diver80/mailcove/internal/triage"
)

func TestMain(m *testing.M) {
	// Belt and braces on top of config's testing sandbox: point every per-user directory at a
	// throwaway folder, so nothing in this process can reach the real config.json, database or
	// state. Secrets go to an in-memory store (see newHarness), never the OS keychain.
	root, err := os.MkdirTemp("", "mailcove-it-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "integration: temp dir:", err)
		os.Exit(2)
	}
	for _, v := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		_ = os.Setenv(v, filepath.Join(root, strings.ToLower(v)))
	}
	code := m.Run()
	_ = os.RemoveAll(root)
	os.Exit(code)
}

// harness is one MailCove instance: an engine with its own database, an in-memory config and
// secret store, and the app's backend client on top (which carries the read-only gate for mail
// actions, as in the app).
type harness struct {
	t   *testing.T
	dir string

	mu  sync.Mutex
	cfg config.Config

	eng *mailengine.Engine
	bc  *backend.Client
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, dir: t.TempDir(), cfg: config.Default()}
	if !h.cfg.Mailbox.ReadOnly {
		t.Fatal("config.Default() must start read-only")
	}
	eng, err := mailengine.New(mailengine.Options{
		DBPath:       filepath.Join(h.dir, "mailcove.db"),
		Secrets:      secretstore.NewMemoryStore(),
		Events:       events.NewHub(),
		ConfigLoader: h.loadConfig,
		ConfigSaver:  h.saveConfig,
	})
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	eng.AllowLoopbackDAVForIntegrationTests()
	h.eng = eng
	t.Cleanup(func() { _ = eng.Close() })
	h.bc = backend.New(backend.Options{
		Engine:     eng,
		Events:     eng.Events(),
		Store:      triage.NewStoreAt(h.dir),
		LoadConfig: h.loadConfig,
	})
	return h
}

// loadConfig hands out a deep copy, like config.Load reading config.json does: the engine
// normalizes what it loads in place, so sharing slices between goroutines would race.
func (h *harness) loadConfig() (config.Config, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return cloneConfig(h.t, h.cfg), nil
}

func (h *harness) saveConfig(c config.Config) error {
	c = cloneConfig(h.t, c)
	h.mu.Lock()
	h.cfg = c
	h.mu.Unlock()
	return nil
}

func cloneConfig(t testing.TB, c config.Config) config.Config {
	b, err := json.Marshal(c)
	if err != nil {
		t.Errorf("config marshal: %v", err)
		return c
	}
	var out config.Config
	if err := json.Unmarshal(b, &out); err != nil {
		t.Errorf("config unmarshal: %v", err)
		return c
	}
	return out
}

func (h *harness) config() config.Config {
	c, _ := h.loadConfig()
	return c
}

func (h *harness) setReadOnly(on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg.Mailbox.ReadOnly = on
}

func ctxT(t testing.TB, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

// accountInput is the account form for user on srv, as the account dialog fills it for a
// local server: plain IMAP/SMTP, which the engine only allows towards loopback.
func accountInput(t testing.TB, srv mailServer, user string) config.DirectAccount {
	t.Helper()
	host, port := splitHostPort(t, srv.IMAP)
	acc := config.DirectAccount{
		Name:        "IT " + srv.Name,
		Email:       user,
		DisplayName: "Integration Test",
		IMAPHost:    host,
		IMAPPort:    port,
		IMAPTLS:     "plain",
	}
	if srv.hasSMTP() {
		sh, sp := splitHostPort(t, srv.SMTP)
		acc.SMTPHost, acc.SMTPPort, acc.SMTPTLS = sh, sp, "plain"
	} else {
		// No SMTP under test: a closed loopback port, so an accidental send fails loudly.
		acc.SMTPHost, acc.SMTPPort, acc.SMTPTLS = "127.0.0.1", 9, "plain"
	}
	return acc
}

// addAccount runs the account dialog's connection test and saves the account (the first one
// switches read-only off, as onboarding does).
func (h *harness) addAccount(srv mailServer, acc config.DirectAccount) config.DirectAccount {
	h.t.Helper()
	ctx := ctxT(h.t, 60*time.Second)
	res := h.eng.TestAccount(ctx, acc, srv.password)
	if !res.IMAPOK {
		h.t.Fatalf("IMAP connection test failed: %s", res.IMAPError)
	}
	if srv.hasSMTP() && !res.SMTPOK {
		h.t.Fatalf("SMTP connection test failed: %s", res.SMTPError)
	}
	saved, err := h.eng.SaveAccount(ctx, acc, srv.password)
	if err != nil {
		h.t.Fatalf("save account: %v", err)
	}
	return saved
}

func (h *harness) sync(accountID string) mailengine.SyncResult {
	h.t.Helper()
	res, err := h.eng.SyncAccount(ctxT(h.t, 2*time.Minute), accountID, false)
	if err != nil {
		h.t.Fatalf("sync: %v", err)
	}
	return res
}

func (h *harness) syncInbox(accountID string) mailengine.SyncResult {
	h.t.Helper()
	res, err := h.eng.SyncAccount(ctxT(h.t, 2*time.Minute), accountID, true)
	if err != nil {
		h.t.Fatalf("inbox sync: %v", err)
	}
	return res
}

// folderByType returns the account's folder of a type ("inbox", "sent", "trash", ...).
func (h *harness) folderByType(accountID, typ string) backend.Folder {
	h.t.Helper()
	fs, err := h.bc.Folders(ctxT(h.t, 30*time.Second), accountID)
	if err != nil {
		h.t.Fatalf("folders: %v", err)
	}
	for _, f := range fs {
		if f.Type == typ {
			return f
		}
	}
	h.t.Fatalf("no %s folder among %s", typ, folderSummary(fs))
	return backend.Folder{}
}

func (h *harness) folderByPath(accountID, path string) backend.Folder {
	h.t.Helper()
	fs, err := h.bc.Folders(ctxT(h.t, 30*time.Second), accountID)
	if err != nil {
		h.t.Fatalf("folders: %v", err)
	}
	for _, f := range fs {
		if folderPath(f) == path {
			return f
		}
	}
	h.t.Fatalf("no folder %q among %s", path, folderSummary(fs))
	return backend.Folder{}
}

// folderPath is the server path of a folder (the backend lists paths with a leading "/").
func folderPath(f backend.Folder) string { return strings.TrimPrefix(f.Path, "/") }

func folderSummary(fs []backend.Folder) string {
	parts := make([]string, 0, len(fs))
	for _, f := range fs {
		parts = append(parts, fmt.Sprintf("%s(%s)", f.Path, f.Type))
	}
	return strings.Join(parts, ", ")
}

// messages lists every stored mail of a folder.
func (h *harness) messages(accountID, folderID string) []backend.MessageHeader {
	h.t.Helper()
	page, err := h.bc.Messages(ctxT(h.t, 30*time.Second), backend.MessagesFilter{AccountID: accountID, FolderID: folderID, Limit: 1000})
	if err != nil {
		h.t.Fatalf("messages: %v", err)
	}
	return page.Messages
}

func (h *harness) messageBySubject(accountID, folderID, subject string) backend.MessageHeader {
	h.t.Helper()
	for _, m := range h.messages(accountID, folderID) {
		if m.Subject == subject {
			return m
		}
	}
	h.t.Fatalf("no mail %q in folder %s (have %q)", subject, folderID, headerSubjects(h.messages(accountID, folderID)))
	return backend.MessageHeader{}
}

// subscribe collects engine events until the test ends.
type eventLog struct {
	mu  sync.Mutex
	evs []events.Event
}

func (h *harness) subscribe() *eventLog {
	id, ch := h.eng.Events().Subscribe()
	l := &eventLog{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range ch {
			l.mu.Lock()
			l.evs = append(l.evs, ev)
			l.mu.Unlock()
		}
	}()
	h.t.Cleanup(func() {
		h.eng.Events().Unsubscribe(id)
		<-done
	})
	return l
}

// newMailSubjects returns the subjects of all "mail.new" events so far.
func (l *eventLog) newMailSubjects() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, ev := range l.evs {
		if ev.Event != "mail.new" {
			continue
		}
		var p struct {
			Messages []struct {
				Subject string `json:"subject"`
			} `json:"messages"`
		}
		if json.Unmarshal(ev.Data, &p) == nil {
			for _, m := range p.Messages {
				out = append(out, m.Subject)
			}
		}
	}
	return out
}

func isReadOnlyErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "read_only")
}

func ptr[T any](v T) *T { return &v }
