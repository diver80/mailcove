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
	"golang.org/x/text/unicode/norm"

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
	minSurprise        = 8
)

var (
	ErrWeakPassphrase = errors.New("the passphrase is too weak")
	ErrNotABackup     = errors.New("not a MailCove backup file")
	ErrNewerVersion   = errors.New("the backup was made by a newer MailCove")
	ErrPassphrase     = errors.New("wrong passphrase or damaged file")
	ErrSecrets        = errors.New("the stored credentials cannot be read")
)

// Contents is what a backup file holds.
type Contents struct {
	lansync.Bundle
	ReadOnly bool                   `json:"readOnly"`
	Filters  []backend.BackupFilter `json:"filters,omitempty"`
	// What limits agents and triage to some of the accounts.
	MCP            config.MCPConfig `json:"mcp,omitzero"`
	TriageExcluded []string         `json:"triageExcluded,omitempty"`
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
	if utf8.RuneCountInString(strings.TrimSpace(p)) < MinPassphrase || len(letters) < minDifferentLetter || surprise(p) < minSurprise {
		return ErrWeakPassphrase
	}
	return nil
}

// surprise counts the characters of p that are not part of a well-known word or of a run on the
// keyboard or in the alphabet; each of those counts as one.
func surprise(p string) int {
	p = strings.ToLower(p)
	for _, w := range []string{"passwort", "password", "passw0rd", "kennwort", "mailcove", "willkommen", "welcome", "geheim", "secret", "letmein", "iloveyou", "admin", "hallo"} {
		p = strings.ReplaceAll(p, w, "\x00")
	}
	rs := []rune(p)
	n := 0
	for i := 0; i < len(rs); {
		run := 1
		for _, row := range []string{"01234567890", "qwertzuiopü", "qwertyuiop", "asdfghjklöä", "yxcvbnm", "zxcvbnm", "abcdefghijklmnopqrstuvwxyz"} {
			for _, line := range []string{row, reversed(row)} {
				at := strings.IndexRune(line, rs[i])
				if at < 0 {
					continue
				}
				k := 0
				for _, r := range line[at:] {
					if i+k >= len(rs) || rs[i+k] != r {
						break
					}
					k++
				}
				run = max(run, k)
			}
		}
		same := 1
		for i+same < len(rs) && rs[i+same] == rs[i] {
			same++
		}
		if run = max(run, same); run < 4 { // shorter ones are in ordinary words
			run = 1
		}
		n++
		i += run
	}
	return n
}

func reversed(s string) string {
	rs := []rune(s)
	slices.Reverse(rs)
	return string(rs)
}

func accountKeys(id string) []string {
	return []string{"account:" + id, "oauth:mail:" + id, "oauth:mail_secret:" + id}
}

func davKeys(id string) []string { return []string{"dav:" + id} }

// usable reports whether one of keys can sign in; an OAuth client secret alone cannot.
func usable(keys []string, in map[string]string) bool {
	return slices.ContainsFunc(keys, func(k string) bool { return in[k] != "" && !strings.HasPrefix(k, "oauth:mail_secret:") })
}

// read returns the credentials there are for keys. Only "not found" means there is none: a locked
// keyring must neither look like an account without a password nor get one written over it.
func read(secrets secretstore.Store, keys []string) (map[string]string, error) {
	out := map[string]string{}
	for _, k := range keys {
		v, err := secrets.Get(k)
		if err != nil && !errors.Is(err, secretstore.ErrNotFound) {
			return nil, fmt.Errorf("%w: %w", ErrSecrets, err)
		}
		if err == nil && v != "" {
			out[k] = v
		}
	}
	return out, nil
}

// Build collects what goes into a backup of cfg, and counts the accounts in use whose credentials
// were asked for but are not there. Without credentials, accounts ask for their password after the
// import.
func Build(cfg config.Config, secrets secretstore.Store, filters []backend.BackupFilter, credentials bool) (Contents, int, error) {
	b := lansync.BuildBundleWithOptions(cfg, nil, lansync.BundleOptions{IncludeAI: true})
	missing := 0
	if credentials {
		add := func(enabled bool, keys []string) error {
			have, err := read(secrets, keys)
			if err != nil {
				return err
			}
			if !usable(keys, have) && enabled {
				missing++
			}
			maps.Copy(b.Secrets, have)
			return nil
		}
		for _, a := range cfg.Direct.Accounts {
			if err := add(a.Enabled, accountKeys(a.ID)); err != nil {
				return Contents{}, 0, err
			}
		}
		for _, d := range slices.Concat(cfg.Direct.CalDAVAccounts, cfg.Direct.CardDAVAccounts) {
			if err := add(d.Enabled, davKeys(d.ID)); err != nil {
				return Contents{}, 0, err
			}
		}
	} else {
		b.EnvKeys = nil
	}
	b.App = portable(b.App)
	return Contents{Bundle: b, ReadOnly: cfg.Mailbox.ReadOnly, Filters: filters, MCP: cfg.MCP, TriageExcluded: cfg.Mailbox.TriageExcludedAccountIDs}, missing, nil
}

// portable leaves out what belongs to one device: window layout, zoom, update and crash hints.
func portable(app config.AppConfig) config.AppConfig {
	app.HideSidebar, app.ShowCopilot = nil, nil
	app.SidebarSplit, app.MailSplit, app.CopilotSplit, app.ComposeMarkdownSplit, app.TextScale = 0, 0, 0, 0, 0
	app.UpdateLastCheck, app.UpdateSkipVersion, app.CrashHintSeen = 0, "", ""
	return app
}

// cipher makes the key. The passphrase is normalized: "ü" has two spellings, and which one a
// keyboard sends depends on the system.
func (h header) cipher(passphrase string) (cipher.AEAD, error) {
	block, err := aes.NewCipher(argon2.IDKey(norm.NFC.Bytes([]byte(passphrase)), h.Salt, h.Time, h.Memory, h.Threads, 32))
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
	// NeedPassword is how many of the added accounts, calendars and contact sources came without
	// credentials, Credentials how many that were here got theirs.
	NeedPassword, Credentials int
	// Skipped is how many accounts of the file, and their rules, were left out: this device has
	// their ID or address for something else.
	Skipped int
}

// Nothing reports whether everything was there already.
func (r Result) Nothing() bool {
	return r.Accounts+r.Calendars+r.Templates+r.Settings+r.Filters+r.Credentials+r.Skipped == 0
}

// Merge adds to cfg and secrets what c has and they lack. What is there stays as it is, so merging
// the same file again changes nothing. The filters are returned for the accounts of this device:
// the engine keeps them.
func Merge(c Contents, cfg config.Config, secrets secretstore.Store) (config.Config, Result, []backend.BackupFilter, error) {
	var res Result
	cfg = config.Normalize(cfg)
	fresh := len(cfg.Direct.Accounts) == 0
	merged := cfg
	merged.Direct.Accounts = slices.Clone(cfg.Direct.Accounts)
	merged.Mailbox.TriageAccountIDs = slices.Clone(cfg.Mailbox.TriageAccountIDs)
	merged.Mailbox.TriageExcludedAccountIDs = slices.Clone(cfg.Mailbox.TriageExcludedAccountIDs)
	write := map[string]string{} // credentials, written once everything could be read

	// credentials takes those of an entry that has none here, and reports whether it has any now.
	credentials := func(keys, theirKeys []string, isNew bool) (bool, error) {
		have, err := read(secrets, keys)
		if err != nil || usable(keys, have) {
			return err == nil, err
		}
		found := usable(theirKeys, c.Secrets)
		for i, k := range theirKeys {
			if v := c.Secrets[k]; v != "" && have[keys[i]] == "" {
				write[keys[i]] = v
			}
		}
		switch {
		case found && !isNew:
			res.Credentials++
		case !found && isNew:
			res.NeedPassword++
		}
		return found, nil
	}

	ids := map[string]string{} // account in the file -> here
	added := map[string]bool{}
	for _, theirs := range c.Accounts {
		if strings.TrimSpace(theirs.ID) == "" || strings.TrimSpace(theirs.Email) == "" || ids[theirs.ID] != "" {
			continue
		}
		i, clash := findAccount(cfg.Direct.Accounts, c.Accounts, theirs)
		if clash {
			res.Skipped++
			continue
		}
		if i < 0 {
			i = len(merged.Direct.Accounts)
			merged.Direct.Accounts = append(merged.Direct.Accounts, theirs)
			added[theirs.ID] = true
			res.Accounts++
			// As an account added in the accounts dialog: MailCove may act on it.
			if !merged.Mailbox.AccountEnabled(theirs.ID) {
				merged.Mailbox.TriageAccountIDs = append(merged.Mailbox.TriageAccountIDs, theirs.ID)
			}
			if slices.Contains(c.TriageExcluded, theirs.ID) && !slices.Contains(merged.Mailbox.TriageExcludedAccountIDs, theirs.ID) {
				merged.Mailbox.TriageExcludedAccountIDs = append(merged.Mailbox.TriageExcludedAccountIDs, theirs.ID)
			}
		}
		ours := &merged.Direct.Accounts[i]
		ids[theirs.ID] = ours.ID
		if !added[ours.ID] && !sameSignIn(*ours, theirs) {
			continue // a password goes only to the server it is for
		}
		has, err := credentials(accountKeys(ours.ID), accountKeys(theirs.ID), added[ours.ID])
		if err != nil {
			return cfg, Result{}, nil, err
		}
		if has {
			ours.NeedsPassword = false
		} else if added[ours.ID] {
			ours.NeedsPassword = ours.AuthType != "xoauth2"
		}
	}
	if fresh && res.Accounts > 0 {
		merged.Mailbox.ReadOnly = c.ReadOnly
		if c.MCP.RestrictAccounts {
			merged.MCP.RestrictAccounts, merged.MCP.AllowedAccounts = true, mapped(c.MCP.AllowedAccounts, ids)
		}
	}

	davIDs := map[string]bool{}
	for _, d := range slices.Concat(cfg.Direct.CalDAVAccounts, cfg.Direct.CardDAVAccounts) {
		davIDs[d.ID] = true
	}
	addDAV := func(ours, theirs []config.DAVAccountConfig) ([]config.DAVAccountConfig, error) {
		out := slices.Clone(ours)
		for _, d := range theirs {
			if strings.TrimSpace(d.ID) == "" || strings.TrimSpace(d.URL) == "" {
				continue
			}
			i := slices.IndexFunc(out, func(o config.DAVAccountConfig) bool {
				return strings.EqualFold(strings.TrimSpace(o.URL), strings.TrimSpace(d.URL)) && strings.EqualFold(strings.TrimSpace(o.Username), strings.TrimSpace(d.Username))
			})
			isNew := i < 0
			if isNew {
				if davIDs[d.ID] {
					continue // the same entry, changed here
				}
				i = len(out)
				out = append(out, d)
				davIDs[d.ID] = true
				res.Calendars++
			}
			if _, err := credentials(davKeys(out[i].ID), davKeys(d.ID), isNew); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	var err error
	if merged.Direct.CalDAVAccounts, err = addDAV(cfg.Direct.CalDAVAccounts, c.CalDAV); err != nil {
		return cfg, Result{}, nil, err
	}
	if merged.Direct.CardDAVAccounts, err = addDAV(cfg.Direct.CardDAVAccounts, c.CardDAV); err != nil {
		return cfg, Result{}, nil, err
	}
	for k, v := range write {
		if err := secrets.Set(k, v); err != nil {
			return cfg, Result{}, nil, fmt.Errorf("%w: %w", ErrSecrets, err)
		}
	}

	// Calendar feeds, API keys and AI settings follow the rules of the LAN transfer.
	var newKeys []string
	for k, v := range c.EnvKeys {
		if strings.TrimSpace(v) != "" && strings.TrimSpace(config.LookupAPIKey(k)) == "" {
			newKeys = append(newKeys, k)
		}
	}
	rest, _, err := lansync.MergeBundle(lansync.Bundle{ICalFeeds: c.ICalFeeds, AI: c.AI, EnvKeys: c.EnvKeys}, merged, nil, true)
	if err != nil {
		return cfg, Result{}, nil, err
	}
	res.Calendars += len(rest.Direct.ICalFeeds) - len(merged.Direct.ICalFeeds)
	merged = rest
	if !reflect.DeepEqual(cfg.AI, config.Normalize(config.Default()).AI) {
		merged.AI = cfg.AI // set up here already
	} else if !reflect.DeepEqual(merged.AI, cfg.AI) {
		res.Settings++
	}
	if slices.ContainsFunc(newKeys, func(k string) bool { return strings.TrimSpace(config.LookupAPIKey(k)) != "" }) {
		res.Settings++
	}

	merged.App = cfg.App
	theirApp := portable(forAccounts(c.App, ids))
	res.Templates = addTemplates(&merged.App, theirApp.ComposeTemplates)
	res.Settings += addSenders(&merged.App, theirApp.AllowedImageSenders)
	res.Settings += addFolders(&merged.App.ExpandedFolders, theirApp.ExpandedFolders)
	res.Settings += addFolders(&merged.App.PinnedFolders, theirApp.PinnedFolders)
	theirApp.HiddenCalendars = config.PortableCalendarIDs(theirApp.HiddenCalendars)
	res.Settings += addSettings(&merged.App, theirApp)
	if def := config.Normalize(config.Default()); merged.Theme == def.Theme && c.Theme != def.Theme && c.Theme != (config.ThemeConfig{}) {
		merged.Theme = c.Theme
		res.Settings++
	}
	if (cfg.Language == "" || cfg.Language == "auto") && c.Language != "" && c.Language != "auto" {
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

func sameFold(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }

func username(a config.DirectAccount) string {
	if u := strings.TrimSpace(a.Username); u != "" {
		return u
	}
	return strings.TrimSpace(a.Email)
}

// sameMailbox reports whether a and b are the same mailbox: two accounts may have one address on
// different servers.
func sameMailbox(a, b config.DirectAccount) bool {
	return sameFold(a.Email, b.Email) && sameFold(a.IMAPHost, b.IMAPHost) && sameFold(username(a), username(b))
}

// sameSignIn reports whether a password or token of b is one for a, sent to the same place.
func sameSignIn(a, b config.DirectAccount) bool {
	return sameMailbox(a, b) && a.IMAPPort == b.IMAPPort && a.IMAPTLS == b.IMAPTLS && sameFold(a.SMTPHost, b.SMTPHost) && a.SMTPPort == b.SMTPPort &&
		a.SMTPTLS == b.SMTPTLS && a.AuthType == b.AuthType && a.OAuthProvider == b.OAuthProvider && a.OAuthClientID == b.OAuthClientID && a.OAuthTenant == b.OAuthTenant
}

// findAccount returns where theirs is in ours, -1 when it is new. clash: its ID belongs to another
// account here.
func findAccount(ours, all []config.DirectAccount, theirs config.DirectAccount) (at int, clash bool) {
	if i := slices.IndexFunc(ours, func(a config.DirectAccount) bool { return a.ID == theirs.ID }); i >= 0 {
		same := sameFold(ours[i].Email, theirs.Email) || sameFold(ours[i].IMAPHost, theirs.IMAPHost)
		return i, !same
	}
	if i := slices.IndexFunc(ours, func(a config.DirectAccount) bool { return sameMailbox(a, theirs) }); i >= 0 {
		return i, false
	}
	// The same address with other servers is the same account only when there is no other choice.
	byAddress := func(in []config.DirectAccount) (at, n int) {
		at = -1
		for i, a := range in {
			if sameFold(a.Email, theirs.Email) {
				at, n = i, n+1
			}
		}
		return at, n
	}
	i, here := byAddress(ours)
	if _, there := byAddress(all); here == 1 && there == 1 {
		return i, false
	}
	return -1, false
}

// addFolders adds the folder choices of accounts that have none here.
func addFolders(ours *map[string][]string, theirs map[string][]string) (changed int) {
	out := maps.Clone(*ours)
	for id, paths := range theirs {
		if _, ok := out[id]; !ok && len(paths) > 0 {
			if out == nil {
				out = map[string][]string{}
			}
			out[id] = paths
			changed = 1
		}
	}
	*ours = out
	return changed
}

func mapped(list []string, ids map[string]string) (out []string) {
	for _, id := range list {
		if ids[id] != "" {
			out = append(out, ids[id])
		}
	}
	return out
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
		case "ComposeTemplates", "AllowedImageSenders", "ExpandedFolders", "PinnedFolders":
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
	app.CollapsedAccounts = mapped(app.CollapsedAccounts, ids)
	app.QuietHours.SkipAccounts = mapped(app.QuietHours.SkipAccounts, ids)
	return app
}

// FileName is the name suggested for a new backup.
func FileName(now time.Time) string {
	return "MailCove-" + now.Format("2006-01-02") + "." + Extension
}
