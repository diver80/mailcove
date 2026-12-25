package backup

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

const pass = "vier zufällige Wörter hier"

func filled() (config.Config, secretstore.Store, []backend.BackupFilter) {
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	cfg.Language = "de"
	cfg.Direct.Accounts = []config.DirectAccount{
		{ID: "acc-1", Name: "Work", Email: "work@example.org", IMAPHost: "imap.example.org", SMTPHost: "smtp.example.org", Signature: "Gruß", Enabled: true},
		{ID: "acc-2", Name: "Home", Email: "home@example.org", IMAPHost: "imap.example.org", SMTPHost: "smtp.example.org", Enabled: true},
	}
	cfg.Direct.CalDAVAccounts = []config.DAVAccountConfig{{ID: "dav-1", URL: "https://dav.example.org/", Username: "me"}}
	undo := 20
	cfg.App.UndoSendSeconds = &undo
	cfg.App.SidebarSplit = 33
	cfg.App.ComposeTemplates = []config.ComposeTemplate{{ID: "tpl-1", Name: "Danke", Body: "Vielen Dank"}}
	cfg.App.AllowedImageSenders = []string{"news@example.org"}
	cfg.App.PinnedFolders = map[string][]string{"acc-1": {"Projekte"}}
	cfg.App.CollapsedAccounts = []string{"acc-2"}
	cfg = config.Normalize(cfg)
	sec := secretstore.NewMemoryStore()
	_ = sec.Set("account:acc-1", "geheim-1")
	_ = sec.Set("account:acc-2", "geheim-2")
	_ = sec.Set("dav:dav-1", "geheim-3")
	return cfg, sec, []backend.BackupFilter{{ID: "flt-1", AccountID: "acc-1", Name: "Alt", Enabled: true}}
}

func roundTrip(t *testing.T, credentials bool) Contents {
	t.Helper()
	cfg, sec, filters := filled()
	data, err := Seal(Build(cfg, sec, filters, credentials), pass)
	if err != nil {
		t.Fatal(err)
	}
	for _, plain := range []string{"geheim", "work@example.org", "Vielen Dank"} {
		if bytes.Contains(data, []byte(plain)) {
			t.Fatalf("%q is readable in the file", plain)
		}
	}
	c, err := Open(data, pass)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPassphraseAndDamage(t *testing.T) {
	for _, weak := range []string{"", "kurz", "elf Zeichen", "aaaaaaaaaaaaaaaaaaaa", "            "} {
		if _, err := Seal(Contents{}, weak); !errors.Is(err, ErrWeakPassphrase) {
			t.Errorf("%q: %v", weak, err)
		}
	}
	data, err := Seal(Contents{}, pass)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := Seal(Contents{}, pass)
	if bytes.Equal(data, again) {
		t.Fatal("salt and nonce must differ from file to file")
	}
	if _, err := Open(data, pass+"x"); !errors.Is(err, ErrPassphrase) {
		t.Errorf("wrong passphrase: %v", err)
	}
	flipped := bytes.Clone(data)
	flipped[len(flipped)-1] ^= 1
	if _, err := Open(flipped, pass); !errors.Is(err, ErrPassphrase) {
		t.Errorf("damaged: %v", err)
	}
	// The readable header is authenticated too: same meaning, other bytes.
	if _, err := Open(bytes.Replace(data, []byte(`{"version"`), []byte(`{ "version"`), 1), pass); !errors.Is(err, ErrPassphrase) {
		t.Errorf("changed header: %v", err)
	}
	for name, c := range map[string]struct {
		from, to string
		want     error
	}{
		"newer":        {`"version":1`, `"version":2`, ErrNewerVersion},
		"huge memory":  {`"memoryKiB":65536`, `"memoryKiB":4000000000`, ErrNotABackup},
		"other KDF":    {"argon2id", "none", ErrNotABackup},
		"endless time": {`"time":3`, `"time":4000000000`, ErrNotABackup},
	} {
		if _, err := Open(bytes.Replace(data, []byte(c.from), []byte(c.to), 1), pass); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, junk := range []string{"", "PK\x03\x04", magic, magic + "{}\n", magic + "null\nxx"} {
		if _, err := Open([]byte(junk), pass); !errors.Is(err, ErrNotABackup) {
			t.Errorf("%q: %v", junk, err)
		}
	}
}

func TestImportOnANewDeviceAndTwice(t *testing.T) {
	c := roundTrip(t, true)
	sec := secretstore.NewMemoryStore()
	got, res, filters, err := Merge(c, config.Default(), sec)
	if err != nil {
		t.Fatal(err)
	}
	if res.Accounts != 2 || res.Calendars != 1 || res.Templates != 1 || res.NeedPassword != 0 || len(filters) != 1 || filters[0].AccountID != "acc-1" {
		t.Fatalf("%+v, filters %+v", res, filters)
	}
	if v, _ := sec.Get("account:acc-2"); v != "geheim-2" || got.Direct.Accounts[0].Signature != "Gruß" || got.Mailbox.ReadOnly {
		t.Fatal("password, signature or read-only")
	}
	if got.App.EffectiveUndoSendSeconds() != 20 || got.App.SidebarSplit != 0 || len(got.App.PinnedFolders["acc-1"]) != 1 || got.Language != "de" {
		t.Fatalf("settings: %+v", got.App)
	}

	again, res, _, err := Merge(c, got, sec)
	if err != nil || !res.Nothing() || !reflect.DeepEqual(again, got) {
		t.Fatalf("a second import changed something: %+v (%v)", res, err)
	}
}

func TestImportKeepsWhatIsThere(t *testing.T) {
	c := roundTrip(t, true)
	cur := config.Default()
	cur.Mailbox.ReadOnly = true
	cur.Direct.Accounts = []config.DirectAccount{{ID: "mine", Name: "Mein Konto", Email: "WORK@example.org", IMAPHost: "other.example.org", Enabled: true}}
	zero := 0
	cur.App.UndoSendSeconds = &zero
	cur.App.ComposeTemplates = []config.ComposeTemplate{{ID: "tpl-1", Name: "Danke", Body: "Von mir geändert"}}
	cur.App.AllowedImageSenders = []string{"a@example.org"}
	cur.App.QuietHours.Enabled = true
	sec := secretstore.NewMemoryStore()
	_ = sec.Set("account:mine", "meins")
	got, res, filters, err := Merge(c, cur, sec)
	if err != nil {
		t.Fatal(err)
	}
	if res.Accounts != 1 || len(got.Direct.Accounts) != 2 || got.Direct.Accounts[0].Name != "Mein Konto" || !got.Mailbox.ReadOnly {
		t.Fatalf("%+v %+v", res, got.Direct.Accounts)
	}
	if v, _ := sec.Get("account:mine"); v != "meins" {
		t.Fatal("password replaced")
	}
	if v, _ := sec.Get("account:acc-1"); v != "" {
		t.Fatal("password of an account that was not added")
	}
	if got.App.EffectiveUndoSendSeconds() != 0 || got.App.ComposeTemplates[0].Body != "Von mir geändert" || len(got.App.ComposeTemplates) != 1 || len(got.App.AllowedImageSenders) != 2 {
		t.Fatalf("settings: %+v", got.App)
	}
	// What names an account follows it to the ID it has here.
	if len(filters) != 1 || filters[0].AccountID != "mine" || len(got.App.PinnedFolders["mine"]) != 1 {
		t.Fatalf("filters %+v, pinned %v", filters, got.App.PinnedFolders)
	}
}

func TestBackupWithoutCredentials(t *testing.T) {
	c := roundTrip(t, false)
	if len(c.Secrets) != 0 || len(c.EnvKeys) != 0 {
		t.Fatalf("credentials: %d, %d", len(c.Secrets), len(c.EnvKeys))
	}
	sec := secretstore.NewMemoryStore()
	got, res, _, err := Merge(c, config.Default(), sec)
	if err != nil || res.NeedPassword != 2 || !got.Direct.Accounts[0].NeedsPassword {
		t.Fatalf("%+v (%v)", res, err)
	}
	// A second file with credentials fills in the passwords, for these very accounts only.
	got, res, _, err = Merge(roundTrip(t, true), got, sec)
	if v, _ := sec.Get("account:acc-1"); err != nil || v != "geheim-1" || got.Direct.Accounts[0].NeedsPassword || res.Accounts != 0 || res.Nothing() {
		t.Fatalf("password %q, %+v (%v)", v, res, err)
	}
	elsewhere := roundTrip(t, true)
	sec = secretstore.NewMemoryStore()
	cur := got
	cur.Direct.Accounts = []config.DirectAccount{cur.Direct.Accounts[0]}
	cur.Direct.Accounts[0].IMAPHost = "evil.example.org"
	if _, _, _, err := Merge(elsewhere, cur, sec); err != nil {
		t.Fatal(err)
	}
	if v, _ := sec.Get("account:acc-1"); v != "" {
		t.Fatal("a password must not go to an account with another server")
	}
}

func TestFileName(t *testing.T) {
	if n := FileName(time.Now()); !strings.HasSuffix(n, "."+Extension) || strings.ContainsAny(n, `/\: `) {
		t.Fatal(n)
	}
}
