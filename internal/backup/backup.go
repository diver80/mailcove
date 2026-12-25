// Package backup reads and writes MailCove's backup file: accounts, settings, filter rules,
// templates and, when asked for, credentials, in one file encrypted with a passphrase. Mails, the
// cache and S/MIME or OpenPGP keys are not in it.
package backup

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/lansync"
	"github.com/diver80/mailcove/internal/secretstore"
)

const (
	// Extension of a backup file, without the dot.
	Extension = "mcbackup"
	// MaxFileSize bounds what is read from a file that claims to be a backup.
	MaxFileSize = 32 << 20

	magic   = "MAILCOVE-BACKUP\n"
	version = 1

	// MinPassphrase is the length a passphrase needs, in characters.
	MinPassphrase      = 12
	minDifferentLetter = 6
)

var (
	ErrWeakPassphrase = errors.New("the passphrase is too weak")
	ErrNotABackup     = errors.New("not a MailCove backup file")
	ErrNewerVersion   = errors.New("the backup was made by a newer MailCove")
	ErrPassphrase     = errors.New("wrong passphrase or damaged file")
)

// Contents is what a backup file holds.
type Contents struct {
	lansync.Bundle
	ReadOnly bool                   `json:"readOnly"`
	Filters  []backend.BackupFilter `json:"filters,omitempty"`
}

// header stands in front of the ciphertext, readable, and is authenticated with it.
type header struct {
	Version int    `json:"version"`
	KDF     string `json:"kdf"`
	Time    uint32 `json:"time"`
	Memory  uint32 `json:"memoryKiB"`
	Threads uint8  `json:"threads"`
	Salt    []byte `json:"salt"`
	Nonce   []byte `json:"nonce"`
}

// CheckPassphrase reports whether p is good enough for a file that may hold passwords: somebody who
// has the file can try passphrases for as long as they like.
func CheckPassphrase(p string) error {
	letters := map[rune]bool{}
	for _, r := range p {
		letters[r] = true
	}
	if utf8.RuneCountInString(strings.TrimSpace(p)) < MinPassphrase || len(letters) < minDifferentLetter {
		return ErrWeakPassphrase
	}
	return nil
}

// Build collects what goes into a backup of cfg. Without credentials, accounts ask for their
// password after the import.
func Build(cfg config.Config, secrets secretstore.Store, filters []backend.BackupFilter, credentials bool) Contents {
	if !credentials {
		secrets = nil
	}
	b := lansync.BuildBundleWithOptions(cfg, secrets, lansync.BundleOptions{IncludeAI: true})
	if !credentials {
		b.EnvKeys = nil
	}
	b.App = portable(b.App)
	return Contents{Bundle: b, ReadOnly: cfg.Mailbox.ReadOnly, Filters: filters}
}

// portable leaves out what belongs to one device: window layout, zoom, update and crash hints.
func portable(app config.AppConfig) config.AppConfig {
	app.HideSidebar, app.ShowCopilot = nil, nil
	app.SidebarSplit, app.MailSplit, app.CopilotSplit, app.ComposeMarkdownSplit, app.TextScale = 0, 0, 0, 0, 0
	app.UpdateLastCheck, app.UpdateSkipVersion, app.CrashHintSeen = 0, "", ""
	return app
}

func (h header) cipher(passphrase string) (cipher.AEAD, error) {
	block, err := aes.NewCipher(argon2.IDKey([]byte(passphrase), h.Salt, h.Time, h.Memory, h.Threads, 32))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Seal encrypts c with a key made from passphrase (Argon2id, AES-256-GCM).
func Seal(c Contents, passphrase string) ([]byte, error) {
	if err := CheckPassphrase(passphrase); err != nil {
		return nil, err
	}
	plain, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	// 64 MiB: a phone can still open what a computer wrote.
	h := header{Version: version, KDF: "argon2id", Time: 3, Memory: 64 << 10, Threads: 4, Salt: make([]byte, 16), Nonce: make([]byte, 12)}
	if _, err := rand.Read(h.Salt); err != nil {
		return nil, err
	}
	if _, err := rand.Read(h.Nonce); err != nil {
		return nil, err
	}
	gcm, err := h.cipher(passphrase)
	if err != nil {
		return nil, err
	}
	hj, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	out := append([]byte(magic), hj...)
	out = append(out, '\n')
	return gcm.Seal(out, h.Nonce, plain, slices.Clone(out)), nil
}

// Open decrypts a backup file.
func Open(data []byte, passphrase string) (Contents, error) {
	rest, ok := bytes.CutPrefix(data, []byte(magic))
	if !ok {
		return Contents{}, ErrNotABackup
	}
	hj, sealed, ok := bytes.Cut(rest, []byte("\n"))
	var h header
	if !ok || json.Unmarshal(hj, &h) != nil {
		return Contents{}, ErrNotABackup
	}
	if h.Version > version {
		return Contents{}, ErrNewerVersion
	}
	// The header is not proven yet: bounded, so that a made-up file cannot eat all memory.
	if h.Version < 1 || h.KDF != "argon2id" || h.Time < 1 || h.Time > 10 || h.Memory < 8<<10 || h.Memory > 256<<10 ||
		h.Threads < 1 || h.Threads > 16 || len(h.Salt) < 16 || len(h.Salt) > 64 || len(h.Nonce) != 12 {
		return Contents{}, ErrNotABackup
	}
	gcm, err := h.cipher(passphrase)
	if err != nil {
		return Contents{}, err
	}
	plain, err := gcm.Open(nil, h.Nonce, sealed, data[:len(data)-len(sealed)])
	if err != nil {
		return Contents{}, ErrPassphrase
	}
	var c Contents
	if err := json.Unmarshal(plain, &c); err != nil {
		return Contents{}, fmt.Errorf("%w: %w", ErrNotABackup, err)
	}
	return c, nil
}

// Result says what an import added.
type Result struct {
	Accounts, Calendars, Templates, Settings, Filters int
	// NeedPassword is how many of the accounts came without credentials.
	NeedPassword int
}

// Nothing reports whether everything was there already.
func (r Result) Nothing() bool {
	return r.Accounts+r.Calendars+r.Templates+r.Settings+r.Filters == 0
}

// Merge adds to cfg and secrets what c has and they lack. What is there stays as it is, so merging
// the same file again changes nothing. The filters are returned for the accounts of this device:
// the engine keeps them.
func Merge(c Contents, cfg config.Config, secrets secretstore.Store) (config.Config, Result, []backend.BackupFilter, error) {
	var res Result
	fresh := len(cfg.Direct.Accounts) == 0
	calendars := func(d config.DirectConfig) int {
		return len(d.CalDAVAccounts) + len(d.CardDAVAccounts) + len(d.ICalFeeds)
	}
	cfg = config.Normalize(cfg)
	had, hadApp, hadLang := calendars(cfg.Direct), cfg.App, cfg.Language
	known := map[string]bool{}
	for _, a := range cfg.Direct.Accounts {
		known[a.ID] = true
	}
	hadAI := cfg.AI
	var newKeys []string
	for k, v := range c.EnvKeys {
		if strings.TrimSpace(v) != "" && strings.TrimSpace(config.LookupAPIKey(k)) == "" {
			newKeys = append(newKeys, k)
		}
	}
	merged, added, err := lansync.MergeBundle(c.Bundle, cfg, secrets, true)
	if err != nil {
		return cfg, res, nil, err
	}
	if !reflect.DeepEqual(hadAI, config.Normalize(config.Default()).AI) {
		merged.AI = hadAI // set up here already
	} else if !reflect.DeepEqual(merged.AI, hadAI) {
		res.Settings++
	}
	if slices.ContainsFunc(newKeys, func(k string) bool { return strings.TrimSpace(config.LookupAPIKey(k)) != "" }) {
		res.Settings++
	}
	res.Accounts, res.Calendars = added, calendars(merged.Direct)-had
	if fresh && added > 0 {
		merged.Mailbox.ReadOnly = c.ReadOnly
	}

	hasSecret := func(key string) bool {
		v, err := secrets.Get(key)
		return err == nil && v != ""
	}
	ids := map[string]string{} // account in the file -> here
	for _, theirs := range c.Accounts {
		i := slices.IndexFunc(merged.Direct.Accounts, func(a config.DirectAccount) bool {
			return strings.EqualFold(strings.TrimSpace(a.Email), strings.TrimSpace(theirs.Email))
		})
		if i < 0 {
			continue
		}
		ours := &merged.Direct.Accounts[i]
		ids[theirs.ID] = ours.ID
		if secrets == nil || ours.ID != theirs.ID || ours.IMAPHost != theirs.IMAPHost || ours.SMTPHost != theirs.SMTPHost {
			continue
		}
		// An account that still waits for its password gets it, e.g. from a second file.
		if keys := []string{"account:" + ours.ID, "oauth:mail:" + ours.ID, "oauth:mail_secret:" + ours.ID}; !slices.ContainsFunc(keys, hasSecret) {
			for _, k := range keys {
				if v := c.Secrets[k]; v != "" {
					if err := secrets.Set(k, v); err != nil {
						return cfg, res, nil, err
					}
				}
			}
			if slices.ContainsFunc(keys, hasSecret) {
				if known[ours.ID] {
					res.Settings++
				}
				ours.NeedsPassword = false
			} else if !known[ours.ID] {
				ours.NeedsPassword = ours.AuthType != "xoauth2"
				res.NeedPassword++
			}
		}
	}

	merged.App = hadApp
	res.Templates = addTemplates(&merged.App, c.App.ComposeTemplates)
	res.Settings += addSenders(&merged.App, c.App.AllowedImageSenders)
	res.Settings += addSettings(&merged.App, portable(forAccounts(c.App, ids)))
	if def := config.Normalize(config.Default()); merged.Theme == def.Theme && c.Theme != def.Theme && c.Theme != (config.ThemeConfig{}) {
		merged.Theme = c.Theme
		res.Settings++
	}
	if (hadLang == "" || hadLang == "auto") && c.Language != "" && c.Language != "auto" {
		merged.Language = c.Language
		res.Settings++
	}

	var filters []backend.BackupFilter
	for _, f := range c.Filters {
		if id := ids[f.AccountID]; id != "" {
			f.AccountID = id
			filters = append(filters, f)
		}
	}
	return config.Normalize(merged), res, filters, nil
}

func addTemplates(app *config.AppConfig, theirs []config.ComposeTemplate) (added int) {
	have := slices.Clone(app.ComposeTemplates)
	for _, t := range theirs {
		if !slices.ContainsFunc(have, func(o config.ComposeTemplate) bool {
			return o.ID == t.ID || (o.Name == t.Name && o.Subject == t.Subject && o.Body == t.Body)
		}) {
			have = append(have, t)
			added++
		}
	}
	app.ComposeTemplates = have
	return added
}

func addSenders(app *config.AppConfig, theirs []string) (changed int) {
	have := slices.Clone(app.AllowedImageSenders)
	for _, s := range theirs {
		s = strings.ToLower(strings.TrimSpace(s))
		if s != "" && !slices.ContainsFunc(have, func(o string) bool { return strings.EqualFold(strings.TrimSpace(o), s) }) {
			have = append(have, s)
			changed = 1
		}
	}
	app.AllowedImageSenders = have
	return changed
}

// addSettings takes each setting of theirs that still has its default here.
func addSettings(ours *config.AppConfig, theirs config.AppConfig) (changed int) {
	def := reflect.ValueOf(config.Normalize(config.Default()).App)
	o, t := reflect.ValueOf(ours).Elem(), reflect.ValueOf(theirs)
	for i := range o.NumField() {
		switch o.Type().Field(i).Name {
		case "ComposeTemplates", "AllowedImageSenders":
			continue // added one by one
		}
		same := func(a, b reflect.Value) bool { return reflect.DeepEqual(a.Interface(), b.Interface()) }
		cur, set := o.Field(i), t.Field(i)
		if (empty(cur) || same(cur, def.Field(i))) && !empty(set) && !same(set, def.Field(i)) && !same(set, cur) {
			cur.Set(set)
			changed++
		}
	}
	return changed
}

func empty(v reflect.Value) bool {
	if k := v.Kind(); k == reflect.Map || k == reflect.Slice {
		return v.Len() == 0
	}
	return v.IsZero()
}

// forAccounts names the accounts in app's settings as this device does, and drops those it lacks.
func forAccounts(app config.AppConfig, ids map[string]string) config.AppConfig {
	list := func(in []string) (out []string) {
		for _, id := range in {
			if ids[id] != "" {
				out = append(out, ids[id])
			}
		}
		return out
	}
	folders := func(in map[string][]string) map[string][]string {
		out := map[string][]string{}
		for id, paths := range maps.All(in) {
			if ids[id] != "" {
				out[ids[id]] = paths
			}
		}
		return out
	}
	app.ExpandedFolders, app.PinnedFolders = folders(app.ExpandedFolders), folders(app.PinnedFolders)
	app.CollapsedAccounts = list(app.CollapsedAccounts)
	app.QuietHours.SkipAccounts = list(app.QuietHours.SkipAccounts)
	return app
}

// FileName is the name suggested for a new backup.
func FileName(now time.Time) string {
	return "MailCove-" + now.Format("2006-01-02") + "." + Extension
}
