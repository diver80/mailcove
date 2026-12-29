package mailengine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/safe"
	"github.com/diver80/mailcove/internal/secretstore"
)

func (e *Engine) accountSecretKey(accountID string) string {
	return "account:" + accountID
}

func (e *Engine) accountPassword(accountID string) (string, error) {
	return e.accountPasswordCtx(e.rootContext(), accountID)
}

func (e *Engine) accountPasswordCtx(ctx context.Context, accountID string) (string, error) {
	if acc, ok := e.findAccount(accountID); ok && strings.EqualFold(strings.TrimSpace(acc.AuthType), "xoauth2") {
		if ctx == nil {
			ctx = e.rootContext()
		}
		tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return e.resolveAccountSecret(tctx, acc)
	}
	pass, err := e.secrets.Get(e.accountSecretKey(accountID))
	if err != nil && errors.Is(err, secretstore.ErrKeyringUnavailable) {
		return "", keyringLockedError{err}
	}
	return pass, err
}

// keyringLockedError is a password that cannot be read because the system keyring is locked or
// unreachable (not a missing one): the account list shows it, in both languages, as the engine
// knows none.
type keyringLockedError struct{ err error }

func (e keyringLockedError) Error() string {
	return "Schlüsselbund gesperrt oder nicht erreichbar – bitte entsperren / System keyring locked or unavailable – please unlock it"
}

func (e keyringLockedError) Unwrap() error { return e.err }

// resumeAccount switches a paused account on, as when an account imported from Thunderbird gets
// its first credentials through an OAuth sign-in.
func (e *Engine) resumeAccount(accountID string) {
	changed := false
	_, err := e.updateConfig(func(cfg *config.Config) error {
		for i := range cfg.Direct.Accounts {
			if cfg.Direct.Accounts[i].ID == accountID && !cfg.Direct.Accounts[i].Enabled {
				cfg.Direct.Accounts[i].Enabled = true
				changed = true
			}
		}
		if !changed {
			return errConfigNoChange
		}
		return nil
	})
	if changed && err == nil {
		e.reconcileAccountWorkers()
		e.emitMailSync(accountID)
	}
}

var errConfigNoChange = errors.New("config unchanged")

func (e *Engine) findAccount(accountID string) (config.DirectAccount, bool) {
	cfg := e.loadConfig()
	for _, a := range cfg.Direct.Accounts {
		if a.ID == accountID {
			return a, true
		}
	}
	return config.DirectAccount{}, false
}

func (e *Engine) accountSyncLock(accountID string) *sync.Mutex {
	e.mu.Lock()
	defer e.mu.Unlock()
	if lk, ok := e.syncLocks[accountID]; ok {
		return lk
	}
	lk := &sync.Mutex{}
	e.syncLocks[accountID] = lk
	return lk
}

func (e *Engine) setAccountState(accountID, state, lastErr string) {
	e.mu.Lock()
	e.accState[accountID] = state
	if lastErr != "" || state == "idle" {
		e.accLastErr[accountID] = lastErr
	}
	if state == "idle" {
		e.accLastSync[accountID] = time.Now()
	}
	e.mu.Unlock()
}

// ReloadAccounts starts syncing accounts that came into the configuration from elsewhere (a
// transfer from another device) and stops those that left it.
func (e *Engine) ReloadAccounts() {
	e.reconcileAccountWorkers()
	e.emitMailSync("")
}

func (e *Engine) reconcileAccountWorkers() {
	cfg := e.loadConfig()
	e.mu.Lock()
	if !e.started || e.closed || e.rootCtx == nil {
		e.mu.Unlock()
		return
	}
	want := map[string]config.DirectAccount{}
	for _, acc := range cfg.Direct.Accounts {
		if acc.Enabled && acc.ID != "" && acc.IMAPHost != "" {
			want[acc.ID] = acc
		}
	}
	for id, cancel := range e.workers {
		if _, ok := want[id]; !ok || e.workersPaused {
			cancel()
			delete(e.workers, id)
			if !e.workersPaused {
				e.accState[id] = "stopped"
			}
		}
	}
	if e.workersPaused {
		e.mu.Unlock()
		return
	}
	for id, acc := range want {
		if _, running := e.workers[id]; !running {
			wctx, cancel := context.WithCancel(e.rootCtx)
			e.workers[id] = cancel
			aCopy := acc
			e.wg.Add(1)
			go func() {
				defer e.wg.Done()
				defer safe.Recover("imap.idle:" + aCopy.ID)
				e.runIMAPIdleLoop(wctx, aCopy)
			}()
		}
	}
	e.mu.Unlock()
}

// AccountsStatus returns live sync status for all configured DirectAccounts.
func (e *Engine) AccountsStatus(ctx context.Context) []AccountSyncStatus {
	cfg := e.loadConfig()
	out := make([]AccountSyncStatus, 0, len(cfg.Direct.Accounts))
	e.mu.RLock()
	for _, a := range cfg.Direct.Accounts {
		st := e.accState[a.ID]
		if !a.Enabled {
			st = "stopped" // paused by the user; a stale state from the last run must not show
		} else if st == "" {
			st = "idle"
		}
		out = append(out, AccountSyncStatus{
			AccountID:     a.ID,
			Name:          a.Name,
			Email:         a.Email,
			Color:         a.Color,
			Quiet:         a.Quiet,
			Enabled:       a.Enabled,
			NeedsPassword: a.NeedsPassword,
			State:         st,
			LastSync:      e.accLastSync[a.ID],
			LastError:     e.accLastErr[a.ID],
		})
	}
	e.mu.RUnlock()
	for i := range out {
		out[i].MessageCount = e.store.CountAccountMessages(ctx, out[i].AccountID)
		// A paused password account without a stored password (e.g. imported before the
		// NeedsPassword flag existed) needs one before it can sync.
		if !out[i].NeedsPassword && !out[i].Enabled && e.secrets != nil && i < len(cfg.Direct.Accounts) &&
			!strings.EqualFold(cfg.Direct.Accounts[i].AuthType, "xoauth2") {
			if pw, err := e.secrets.Get(e.accountSecretKey(out[i].AccountID)); err != nil || strings.TrimSpace(pw) == "" {
				out[i].NeedsPassword = true
			}
		}
	}
	return out
}

// TestAccount tests both IMAP and SMTP credentials/TLS before saving.
func (e *Engine) TestAccount(ctx context.Context, acc config.DirectAccount, password string) AccountTestResult {
	var res AccountTestResult
	pwSource := "form"
	if password == "" {
		if acc.ID != "" {
			var err error
			password, err = e.accountPassword(acc.ID)
			if err != nil {
				pwSource = "keychain_err:" + SanitizeDiagErr(err)
			} else if password != "" {
				pwSource = "keychain"
			} else {
				pwSource = "empty"
			}
		} else {
			pwSource = "empty"
		}
	}
	logAccountDiag("TEST", "start email=%s user=%s imap=%s:%d/%s smtp=%s:%d/%s auth=%s pw_source=%s pw=(%s)",
		acc.Email, acc.EffectiveUsername(), acc.IMAPHost, acc.IMAPPort, acc.IMAPTLS, acc.SMTPHost, acc.SMTPPort, acc.SMTPTLS, acc.AuthType, pwSource, PasswordMeta(password))

	n, imapUntrusted, err := testIMAPConnectionInspect(ctx, acc, password)
	if err != nil {
		res.IMAPError = err.Error()
		res.IMAPUntrusted = imapUntrusted
	} else {
		res.IMAPOK = true
		res.IMAPFolders = n
	}
	if strings.TrimSpace(acc.SMTPHost) != "" {
		if smtpUntrusted, err := testSMTPConnectionInspect(ctx, acc, password); err != nil {
			res.SMTPError = err.Error()
			res.SMTPUntrusted = smtpUntrusted
		} else {
			res.SMTPOK = true
		}
	} else {
		res.SMTPOK = true
	}
	logAccountDiag("TEST", "done email=%s imap_ok=%v folders=%d smtp_ok=%v", acc.Email, res.IMAPOK, res.IMAPFolders, res.SMTPOK)
	return res
}

// SaveAccount creates or updates a DirectAccount, stores its password in secretstore and
// enables write/send access for the user-owned direct account. New accounts start syncing at
// once; an existing account keeps the sync switch (Enabled) the form sends.
func (e *Engine) SaveAccount(ctx context.Context, acc config.DirectAccount, password string) (config.DirectAccount, error) {
	acc.Email = strings.TrimSpace(acc.Email)
	acc.IMAPHost = strings.TrimSpace(acc.IMAPHost)
	acc.SMTPHost = strings.TrimSpace(acc.SMTPHost)
	if acc.Email == "" || acc.IMAPHost == "" {
		return acc, fmt.Errorf("E-Mail-Adresse und IMAP-Server sind erforderlich")
	}
	if acc.ID == "" {
		slug := strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				return r
			}
			if r >= 'A' && r <= 'Z' {
				return r + ('a' - 'A')
			}
			return '-'
		}, acc.Email)
		acc.ID = "acc-" + strings.Trim(slug, "-") + "-" + randomHex(4)
	}
	if acc.Name == "" {
		acc.Name = acc.Email
	}
	if acc.IMAPPort <= 0 {
		acc.IMAPPort = 993
	}
	if acc.SMTPPort <= 0 {
		acc.SMTPPort = 465
	}
	if acc.IMAPTLS == "" {
		acc.IMAPTLS = "tls"
	}
	if acc.SMTPTLS == "" {
		acc.SMTPTLS = "tls"
	}
	acc.TrustedCertFingerprints = config.NormalizeCertFingerprints(acc.TrustedCertFingerprints)
	acc.Color = config.NormalizeHexColor(acc.Color)
	// Remember whether a password existed before this save: accounts imported from Thunderbird
	// start paused without one and switch on once the user supplies it.
	// Only asked when a password comes along (for an OAuth account accountPassword would
	// refresh its token over the network).
	hadPassword := false
	if password != "" {
		if pw, err := e.secrets.Get(e.accountSecretKey(acc.ID)); err == nil && pw != "" {
			hadPassword = true
		}
	}
	if password != "" {
		if err := e.secrets.Set(e.accountSecretKey(acc.ID), password); err != nil {
			logAccountDiag("SAVE", "secret_err account=%s email=%s err=%s", acc.ID, acc.Email, SanitizeDiagErr(err))
			return acc, fmt.Errorf("Passwort speichern fehlgeschlagen: %w", err)
		}
		logAccountDiag("SAVE", "secret_ok account=%s email=%s pw=(%s)", acc.ID, acc.Email, PasswordMeta(password))
	} else {
		logAccountDiag("SAVE", "account=%s email=%s user=%s imap=%s:%d/%s smtp=%s:%d/%s auth=%s secret=unchanged",
			acc.ID, acc.Email, acc.EffectiveUsername(), acc.IMAPHost, acc.IMAPPort, acc.IMAPTLS, acc.SMTPHost, acc.SMTPPort, acc.SMTPTLS, acc.AuthType)
	}

	_, saveErr := e.updateConfig(func(cfg *config.Config) error {
		cfg.Direct.Mode = config.EngineDirect
		// Onboarding only: adding the very first account switches the read-only default off so a
		// fresh install can send. Editing an account, or adding a further one, never touches the
		// flag: the Settings toggle owns it once accounts exist.
		if len(cfg.Direct.Accounts) == 0 {
			cfg.Mailbox.ReadOnly = false
		}

		updated := false
		for i := range cfg.Direct.Accounts {
			if cfg.Direct.Accounts[i].ID == acc.ID {
				prev := cfg.Direct.Accounts[i]
				if acc.SyncLimit <= 0 {
					acc.SyncLimit = prev.SyncLimit
				}
				// The form carries the sync switch; only a first password for a paused imported
				// account turns syncing on by itself. Aliases (incl. their signatures) come complete
				// from the form, so they replace the old list as-is.
				if !acc.Enabled && !prev.Enabled && !hadPassword && password != "" {
					acc.Enabled = true
				}
				// The form never carries NeedsPassword: keep the import's flag until a password
				// (or browser sign-in) arrives.
				if password != "" || strings.EqualFold(acc.AuthType, "xoauth2") {
					acc.NeedsPassword = false
				} else {
					acc.NeedsPassword = prev.NeedsPassword
				}
				cfg.Direct.Accounts[i] = acc
				updated = true
				break
			}
		}
		if !updated {
			// New accounts always start syncing.
			acc.Enabled = true
			cfg.Direct.Accounts = append(cfg.Direct.Accounts, acc)
		}
		if !cfg.Mailbox.AccountEnabled(acc.ID) {
			cfg.Mailbox.TriageAccountIDs = append(cfg.Mailbox.TriageAccountIDs, acc.ID)
		}
		return nil
	})
	if saveErr != nil {
		return acc, saveErr
	}

	// Restart worker for this account so updated settings take effect immediately.
	e.imapPool.drop(acc.ID)
	e.mu.Lock()
	if cancel, ok := e.workers[acc.ID]; ok {
		cancel()
		delete(e.workers, acc.ID)
	}
	e.mu.Unlock()
	e.reconcileAccountWorkers()

	e.emitMailSync(acc.ID)
	return acc, nil
}

// DeleteAccount removes an IMAP/SMTP account, its password from Keychain/secrets, and local SQLite cache.
func (e *Engine) DeleteAccount(ctx context.Context, accountID string) error {
	e.mu.Lock()
	if cancel, ok := e.workers[accountID]; ok {
		cancel()
		delete(e.workers, accountID)
	}
	delete(e.accState, accountID)
	delete(e.accLastErr, accountID)
	delete(e.accLastSync, accountID)
	e.mu.Unlock()

	// Remove from config first so no new sync can start for this account.
	var removedEmails []string
	keptEmails := map[string]bool{}
	_, saveErr := e.updateConfig(func(cfg *config.Config) error {
		removedEmails = nil
		keptEmails = map[string]bool{}
		filtered := make([]config.DirectAccount, 0, len(cfg.Direct.Accounts))
		for _, a := range cfg.Direct.Accounts {
			if a.ID == accountID {
				if em := strings.ToLower(strings.TrimSpace(a.Email)); em != "" {
					removedEmails = append(removedEmails, em)
				}
				for _, al := range a.Aliases {
					if em := strings.ToLower(strings.TrimSpace(al.Email)); em != "" {
						removedEmails = append(removedEmails, em)
					}
				}
				continue
			}
			if em := strings.ToLower(strings.TrimSpace(a.Email)); em != "" {
				keptEmails[em] = true
			}
			for _, al := range a.Aliases {
				if em := strings.ToLower(strings.TrimSpace(al.Email)); em != "" {
					keptEmails[em] = true
				}
			}
			filtered = append(filtered, a)
		}
		cfg.Direct.Accounts = filtered
		triageIDs := cfg.Mailbox.TriageAccountIDs[:0]
		for _, id := range cfg.Mailbox.TriageAccountIDs {
			if id != accountID {
				triageIDs = append(triageIDs, id)
			}
		}
		cfg.Mailbox.TriageAccountIDs = triageIDs
		excluded := cfg.Mailbox.TriageExcludedAccountIDs[:0]
		for _, id := range cfg.Mailbox.TriageExcludedAccountIDs {
			if id != accountID {
				excluded = append(excluded, id)
			}
		}
		cfg.Mailbox.TriageExcludedAccountIDs = excluded
		return nil
	})
	if saveErr != nil {
		return saveErr
	}
	e.imapPool.drop(accountID)

	// Serialize with any in-flight SyncAccount so it cannot resurrect rows after deletion.
	lk := e.accountSyncLock(accountID)
	lk.Lock()
	_ = e.secrets.Delete(e.accountSecretKey(accountID))
	e.oauthTokenMu.Lock() // a sign-in or refresh that ends now sees that the account is gone
	_ = e.secrets.Delete(mailOAuthTokenKey(accountID))
	e.oauthTokenMu.Unlock()
	_ = e.secrets.Delete(mailOAuthSecretKey(accountID))
	_ = e.store.DeleteAccountData(ctx, accountID)
	if e.smime != nil {
		for _, em := range removedEmails {
			if !keptEmails[em] {
				_ = e.smime.DeleteIdentity(em)
			}
		}
	}
	if e.pgp != nil {
		for _, em := range removedEmails {
			if !keptEmails[em] {
				_ = e.pgp.DeleteIdentity(em, keptEmails)
			}
		}
	}
	lk.Unlock()

	e.emitMailSync(accountID)
	return nil
}

// ReorderAccounts persists a new display order for configured DirectAccounts.
// Accounts not listed in orderedIDs are preserved at the end in their existing relative order.
func (e *Engine) ReorderAccounts(_ context.Context, orderedIDs []string) error {
	if len(orderedIDs) == 0 {
		return nil
	}
	_, err := e.updateConfig(func(cfg *config.Config) error {
		byID := make(map[string]config.DirectAccount, len(cfg.Direct.Accounts))
		for _, a := range cfg.Direct.Accounts {
			byID[a.ID] = a
		}
		reordered := make([]config.DirectAccount, 0, len(cfg.Direct.Accounts))
		seen := make(map[string]bool, len(orderedIDs))
		for _, id := range orderedIDs {
			if acc, ok := byID[id]; ok && !seen[id] {
				seen[id] = true
				reordered = append(reordered, acc)
			}
		}
		for _, a := range cfg.Direct.Accounts {
			if !seen[a.ID] {
				reordered = append(reordered, a)
			}
		}
		cfg.Direct.Accounts = reordered
		return nil
	})
	if err != nil {
		return err
	}
	e.emitMailSync("")
	return nil
}
