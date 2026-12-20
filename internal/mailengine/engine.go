package mailengine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/oauth2"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/events"
	"github.com/diver80/mailcove/internal/pgp"
	"github.com/diver80/mailcove/internal/safe"
	"github.com/diver80/mailcove/internal/secretstore"
	"github.com/diver80/mailcove/internal/smime"
)

// Options configures a standalone direct mail/calendar Engine.
type Options struct {
	DBPath       string
	Secrets      secretstore.Store
	Events       *events.Hub
	ConfigLoader func() (config.Config, error)
	ConfigSaver  func(config.Config) error
	// ActivitySource is who the activity log names for actions without one of their own:
	// ActivityByMCP for the MCP server, else the user.
	ActivitySource string
}

// AccountSyncStatus reports live sync state for one configured IMAP/SMTP account.
type AccountSyncStatus struct {
	AccountID     string
	Name          string
	Email         string
	Enabled       bool
	NeedsPassword bool
	State         string // "idle", "syncing", "error", "stopped"
	LastSync      time.Time
	LastError     string
	MessageCount  int
}

// AccountTestResult holds independent IMAP & SMTP connection test results.
type AccountTestResult struct {
	IMAPOK        bool
	IMAPFolders   int
	IMAPError     string
	IMAPUntrusted *UntrustedCertInfo
	SMTPOK        bool
	SMTPError     string
	SMTPUntrusted *UntrustedCertInfo
}

// Engine is the standalone Go IMAP/SMTP + SQLite + iCal + Google Calendar/Contacts backend.
// It implements bridge.RPCClient directly so the entire MailCove native UI, AI
// assistant, triage, archive, and Quick-Rule stack runs in-process.
type Engine struct {
	store         *Store
	secrets       secretstore.Store
	smime         *smime.Manager
	pgp           *pgp.Manager
	events        *events.Hub
	loadCfg       func() (config.Config, error)
	saveCfg       func(config.Config) error
	useDefaultCfg bool

	// activitySource is who the activity log names by default (Options.ActivitySource).
	activitySource string

	// Test hooks for Google Calendar/Contacts/iCal httptest mocking.
	gcalAPIBase        string
	gcalPeopleBase     string
	gcalEndpoint       oauth2.Endpoint
	disableBrowserOpen bool
	allowLoopbackICal  bool

	cfgMu           sync.Mutex
	outboxMu        sync.Mutex // one outbox flush at a time
	mu              sync.RWMutex
	wg              sync.WaitGroup
	rootCtx         context.Context
	rootCancel      context.CancelFunc
	workers         map[string]context.CancelFunc
	accState        map[string]string
	accLastSync     map[string]time.Time
	accLastErr      map[string]string
	syncLocks       map[string]*sync.Mutex
	configErr       error
	gcalLastErr     string
	gcalOAuthCancel context.CancelFunc
	started         bool
	closed          bool
	workersPaused   bool
}

// New creates an Engine and opens its local SQLite database.
func New(opts Options) (*Engine, error) {
	dbPath := opts.DBPath
	if dbPath == "" {
		p, err := config.DirectDBPath()
		if err != nil {
			return nil, err
		}
		for _, legacyPath := range config.LegacyDirectDBPaths() {
			if legacyPath != "" && legacyPath != p {
				migrateDBIfNeeded(legacyPath, p)
			}
		}
		dbPath = p
	}
	st, err := OpenStore(dbPath)
	if err != nil {
		return nil, err
	}
	secrets := opts.Secrets
	if secrets == nil {
		secrets = secretstore.Default()
	}
	ev := opts.Events
	if ev == nil {
		ev = events.NewHub()
	}
	loadCfg := opts.ConfigLoader
	if loadCfg == nil {
		loadCfg = config.Load
	}
	saveCfg := opts.ConfigSaver
	if saveCfg == nil {
		saveCfg = config.Save
	}
	useDefaultCfg := funcPtrEqual(loadCfg, config.Load) && funcPtrEqual(saveCfg, config.Save)
	if opts.ActivitySource != ActivityByMCP {
		// Any outbox row still marked 'sending' belonged to an earlier process that exited
		// mid-SMTP; transition it to 'outcome_unknown' so it is never automatically resent.
		_, _ = st.RecoverInterruptedOutbox(context.Background())
	}
	rootCtx, rootCancel := context.WithCancel(context.Background())
	smimeDir := filepath.Join(filepath.Dir(dbPath), "smime")
	pgpDir := filepath.Join(filepath.Dir(dbPath), "pgp")
	return &Engine{
		store:         st,
		secrets:       secrets,
		smime:         smime.NewManager(smimeDir, secrets),
		pgp:           pgp.NewManager(pgpDir, secrets),
		events:        ev,
		loadCfg:       loadCfg,
		saveCfg:       saveCfg,
		useDefaultCfg: useDefaultCfg,
		rootCtx:       rootCtx,
		rootCancel:    rootCancel,
		workers:       map[string]context.CancelFunc{},
		accState:      map[string]string{},
		accLastSync:   map[string]time.Time{},
		accLastErr:    map[string]string{},
		syncLocks:     map[string]*sync.Mutex{},

		activitySource: opts.ActivitySource,
	}, nil
}

func funcPtrEqual(a, b any) bool {
	if a == nil || b == nil {
		return false
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Kind() != reflect.Func || vb.Kind() != reflect.Func {
		return false
	}
	return va.Pointer() == vb.Pointer()
}

// Store returns the underlying SQLite Store.
func (e *Engine) Store() *Store { return e.store }

// Events returns the hub publishing live engine events to the app.
func (e *Engine) Events() *events.Hub { return e.events }

// ImportSMIMEP12File imports a personal .p12/.pfx certificate bundle from disk into the OS Keychain.
func (e *Engine) ImportSMIMEP12File(path, password string) (smime.CertInfo, error) {
	if e.smime == nil {
		return smime.CertInfo{}, fmt.Errorf("S/MIME nicht initialisiert")
	}
	raw, err := readBoundedRegularFile(expandHomePath(path), 5*1024*1024)
	if err != nil {
		return smime.CertInfo{}, err
	}
	return e.smime.ImportPKCS12(raw, password)
}

// ImportSMIMECertFile imports a contact's public .cer/.crt/.pem certificate from disk.
func (e *Engine) ImportSMIMECertFile(path string) (smime.CertInfo, error) {
	if e.smime == nil {
		return smime.CertInfo{}, fmt.Errorf("S/MIME nicht initialisiert")
	}
	raw, err := readBoundedRegularFile(expandHomePath(path), 2*1024*1024)
	if err != nil {
		return smime.CertInfo{}, err
	}
	return e.smime.ImportPublicCert(raw)
}

func (e *Engine) ListSMIMEIdentities() []smime.CertInfo {
	if e.smime == nil {
		return nil
	}
	return e.smime.ListIdentities()
}

func (e *Engine) ListSMIMEContacts() []smime.CertInfo {
	if e.smime == nil {
		return nil
	}
	return e.smime.ListContactCerts()
}

func (e *Engine) DeleteSMIMEIdentity(email string) error {
	if e.smime == nil {
		return nil
	}
	return e.smime.DeleteIdentity(email)
}

func (e *Engine) DeleteSMIMEContact(email string) error {
	if e.smime == nil {
		return nil
	}
	return e.smime.DeleteContactCert(email)
}

func (e *Engine) ImportPGPKeyFile(path, passphrase string) ([]pgp.KeyInfo, error) {
	if e.pgp == nil {
		return nil, fmt.Errorf("OpenPGP nicht initialisiert")
	}
	raw, err := readBoundedRegularFile(expandHomePath(path), 4*1024*1024)
	if err != nil {
		return nil, err
	}
	return e.pgp.ImportKeys(raw, passphrase)
}

func (e *Engine) ImportPGPArmor(armored, passphrase string) ([]pgp.KeyInfo, error) {
	if e.pgp == nil {
		return nil, fmt.Errorf("OpenPGP nicht initialisiert")
	}
	return e.pgp.ImportKeys([]byte(armored), passphrase)
}

func (e *Engine) GeneratePGPKey(name, email, passphrase string) (pgp.KeyInfo, error) {
	if e.pgp == nil {
		return pgp.KeyInfo{}, fmt.Errorf("OpenPGP nicht initialisiert")
	}
	return e.pgp.GenerateIdentity(name, email, passphrase)
}

func (e *Engine) ExportPGPPublicKey(email string) (string, error) {
	if e.pgp == nil {
		return "", fmt.Errorf("OpenPGP nicht initialisiert")
	}
	return e.pgp.ExportPublicKeyArmor(email)
}

func (e *Engine) FetchPGPKeyOnline(ctx context.Context, email string) ([]pgp.KeyInfo, error) {
	if e.pgp == nil {
		return nil, fmt.Errorf("OpenPGP nicht initialisiert")
	}
	return e.pgp.FetchOnlinePublicKey(ctx, email)
}

func (e *Engine) ListPGPIdentities() []pgp.KeyInfo {
	if e.pgp == nil {
		return nil
	}
	return e.pgp.ListIdentities()
}

func (e *Engine) ListPGPContacts() []pgp.KeyInfo {
	if e.pgp == nil {
		return nil
	}
	return e.pgp.ListContacts()
}

func (e *Engine) DeletePGPIdentity(email string) error {
	if e.pgp == nil {
		return nil
	}
	return e.pgp.DeleteIdentity(email)
}

func (e *Engine) DeletePGPContact(email string) error {
	if e.pgp == nil {
		return nil
	}
	return e.pgp.DeleteContact(email)
}

// Connected implements bridge.RPCClient; direct engine is always connected locally.
func (e *Engine) Connected() bool { return e != nil && e.store != nil }

func (e *Engine) rootContext() context.Context {
	e.mu.RLock()
	ctx := e.rootCtx
	e.mu.RUnlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// spawn runs fn in a goroutine tracked by e.wg and cancelled on Close().
func (e *Engine) spawn(fn func(ctx context.Context)) {
	e.mu.RLock()
	if e.closed || e.rootCtx == nil {
		e.mu.RUnlock()
		return
	}
	ctx := e.rootCtx
	e.wg.Add(1)
	e.mu.RUnlock()
	go func() {
		defer e.wg.Done()
		defer safe.Recover("engine.spawn")
		fn(ctx)
	}()
}

// Start begins background IMAP IDLE workers and periodic calendar sync.
func (e *Engine) Start(ctx context.Context) {
	e.mu.Lock()
	if e.started || e.closed {
		e.mu.Unlock()
		return
	}
	e.started = true
	rootCancel := e.rootCancel
	e.mu.Unlock()

	if isMobileAttachmentPlatform() {
		cleanupMobileAttachmentCache(true)
	}

	if ctx != nil && ctx.Done() != nil {
		e.spawn(func(rctx context.Context) {
			select {
			case <-ctx.Done():
				rootCancel()
			case <-rctx.Done():
			}
		})
	}

	e.reconcileAccountWorkers()

	e.spawn(func(rctx context.Context) {
		_, _ = e.store.PruneIdempotencyKeys(rctx, idempotencyRetention)
	})
	e.spawn(func(rctx context.Context) {
		e.runCalendarSyncLoop(rctx)
	})
	e.spawn(func(rctx context.Context) {
		e.runOutboxLoop(rctx)
	})
}

func (e *Engine) runOutboxLoop(ctx context.Context) {
	// Also what sends "send later" mails while the app is open, so they go out within this tick.
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	lastPrune := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if e.IsWorkersPaused() {
				continue
			}
			_ = safe.Run("engine.outbox.flush", func() {
				_, _ = e.FlushOutbox(ctx)
			})
			if time.Since(lastPrune) >= 24*time.Hour {
				lastPrune = time.Now()
				_ = safe.Run("engine.idempotency.prune", func() {
					_, _ = e.store.PruneIdempotencyKeys(ctx, idempotencyRetention)
				})
			}
		}
	}
}

// Close stops all background IMAP IDLE / calendar workers, waits for them to exit, and closes SQLite.
func (e *Engine) Close() error {
	e.mu.Lock()
	e.closed = true
	e.started = false
	if e.rootCancel != nil {
		e.rootCancel()
	}
	for id, cancel := range e.workers {
		cancel()
		delete(e.workers, id)
	}
	e.mu.Unlock()

	e.wg.Wait()
	return e.store.Close()
}

// ConfigError returns the most recent config load error (e.g. corrupt config.json), if any.
func (e *Engine) ConfigError() error {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.configErr
}

func (e *Engine) setConfigErr(err error) {
	e.mu.Lock()
	e.configErr = err
	e.mu.Unlock()
}

func (e *Engine) loadConfigStrict() (config.Config, error) {
	cfg, err := e.loadCfg()
	if err != nil {
		e.setConfigErr(err)
		return config.Default(), err
	}
	e.setConfigErr(nil)
	return config.Normalize(cfg), nil
}

func (e *Engine) loadConfig() config.Config {
	cfg, _ := e.loadConfigStrict()
	return cfg
}

func (e *Engine) saveConfig(cfg config.Config) error {
	if _, err := e.loadCfg(); err != nil {
		e.setConfigErr(err)
		return err
	}
	err := e.saveCfg(config.Normalize(cfg))
	if err == nil {
		e.setConfigErr(nil)
	}
	return err
}

// updateConfig atomically loads the latest configuration, applies mutate, normalizes, and saves.
// It aborts on any load error so a corrupt config.json is never overwritten with defaults.
func (e *Engine) updateConfig(mutate func(*config.Config) error) (config.Config, error) {
	e.cfgMu.Lock()
	defer e.cfgMu.Unlock()
	if e.useDefaultCfg {
		cfg, err := config.Update(mutate)
		if err != nil {
			if errors.Is(err, config.ErrConfigCorrupt) {
				e.setConfigErr(err)
			}
			return config.Config{}, err
		}
		e.setConfigErr(nil)
		return cfg, nil
	}
	cfg, err := e.loadCfg()
	if err != nil {
		e.setConfigErr(err)
		return config.Config{}, err
	}
	if mutate != nil {
		if err := mutate(&cfg); err != nil {
			return config.Config{}, err
		}
	}
	cfg = config.Normalize(cfg)
	if err := e.saveCfg(cfg); err != nil {
		return config.Config{}, err
	}
	e.setConfigErr(nil)
	return cfg, nil
}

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

// IsWorkersPaused reports whether background IMAP IDLE / periodic loops are currently paused
// (e.g. while an Android/iOS app is backgrounded or the device is offline).
func (e *Engine) IsWorkersPaused() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.workersPaused
}

// SetWorkersPaused pauses or resumes background IMAP IDLE and periodic sync workers.
// Pausing cancels active worker loops cleanly without marking accounts as errored (crucial on
// Android where background apps have network/DNS blocked by netd). Resuming clears stale
// transient network errors and restarts IMAP IDLE workers immediately without backoff.
func (e *Engine) SetWorkersPaused(paused bool) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	wasPaused := e.workersPaused
	e.workersPaused = paused
	if paused {
		for id, cancel := range e.workers {
			cancel()
			delete(e.workers, id)
			if e.accState[id] == "syncing" {
				e.accState[id] = "idle"
			}
		}
		e.mu.Unlock()
		return
	}
	for id, lastErr := range e.accLastErr {
		if IsTransientNetworkErrorMsg(lastErr) {
			delete(e.accLastErr, id)
			if e.accState[id] == "error" {
				e.accState[id] = "idle"
			}
		}
	}
	started := e.started
	e.mu.Unlock()

	if started && wasPaused {
		e.reconcileAccountWorkers()
	}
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
		// In standalone Direct Mode, user-added IMAP/SMTP accounts are writable and send-capable.
		cfg.Mailbox.ReadOnly = false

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

	// Serialize with any in-flight SyncAccount so it cannot resurrect rows after deletion.
	lk := e.accountSyncLock(accountID)
	lk.Lock()
	_ = e.secrets.Delete(e.accountSecretKey(accountID))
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
				_ = e.pgp.DeleteIdentity(em)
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

// SyncAccount runs a serialized IMAP sync for one account and emits live SSE events.
func (e *Engine) SyncAccount(ctx context.Context, accountID string, inboxOnly bool) (SyncResult, error) {
	acc, ok := e.findAccount(accountID)
	if !ok {
		return SyncResult{}, fmt.Errorf("not_found: account %q", accountID)
	}
	lk := e.accountSyncLock(accountID)
	lk.Lock()
	defer lk.Unlock()

	// Re-check account existence after acquiring lock in case DeleteAccount ran concurrently.
	acc, ok = e.findAccount(accountID)
	if !ok {
		return SyncResult{}, fmt.Errorf("not_found: account %q", accountID)
	}

	e.mu.RLock()
	prevState := e.accState[accountID]
	e.mu.RUnlock()
	e.setAccountState(accountID, "syncing", "")
	res, err := e.syncAccountIMAP(ctx, acc, inboxOnly)
	if err != nil {
		if len(res.NewMessages) > 0 {
			e.emitMailSync(accountID)
		}
		if ctx.Err() != nil {
			// The caller stopped waiting (its timeout, the system ending a background task): not
			// a fault of the account, whose worker syncs on.
			e.mu.Lock()
			e.accState[accountID] = prevState
			e.mu.Unlock()
			return res, err
		}
		if e.IsWorkersPaused() && IsTransientNetworkError(err) {
			// App just went offline or into Android background/Doze while this sync ran:
			// do not poison the UI with a scary "no such host" account error.
			e.mu.Lock()
			e.accState[accountID] = prevState
			e.mu.Unlock()
			return res, err
		}
		e.setAccountState(accountID, "error", err.Error())
		if e.events != nil && ctx.Err() == nil {
			e.events.Publish("mail.sync.error", map[string]any{"accountId": accountID, "error": err.Error()})
		}
		return res, err
	}
	e.setAccountState(accountID, "idle", "")
	// New INBOX messages are already filtered and published via "mail.new" per saved chunk in
	// syncSingleFolderIMAP so a mid-sync failure never skips notifications for saved chunks.
	e.emitMailSync(accountID)
	return res, nil
}

func (e *Engine) publishNewMailEvent(accountID string, msgs []StoredMessage) {
	if e.events == nil || len(msgs) == 0 {
		return
	}
	payloadMsgs := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		payloadMsgs = append(payloadMsgs, map[string]any{
			"id":        m.ID,
			"accountId": m.AccountID,
			"folder":    m.FolderPath,
			"subject":   m.Subject,
			"from":      m.From,
			"date":      m.DateISO,
		})
	}
	e.events.Publish("mail.new", map[string]any{
		"accountId": accountID,
		"count":     len(payloadMsgs),
		"messages":  payloadMsgs,
	})
}

// SyncNow syncs accountID (or every enabled account if empty) now. ctx bounds only how long the
// caller waits: the sync itself runs to its end in the background, as a first sync of a large
// mailbox takes minutes and an aborted one leaves its work to the next. When ctx ends first,
// SyncNow returns ctx's error.
func (e *Engine) SyncNow(ctx context.Context, accountID string) error {
	done := make(chan error, 1)
	e.spawn(func(root context.Context) { done <- e.syncNow(root, accountID) })
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-e.rootContext().Done():
		return context.Canceled
	}
}

func (e *Engine) syncNow(ctx context.Context, accountID string) error {
	if accountID != "" {
		_, err := e.SyncAccount(ctx, accountID, false)
		return err
	}
	cfg := e.loadConfig()
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	for _, a := range cfg.Direct.Accounts {
		if !a.Enabled {
			continue
		}
		accID := a.ID
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer safe.Recover("sync.account:" + accID)
			if _, err := e.SyncAccount(ctx, accID, false); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return firstErr
}

// SyncQuick performs a fast foreground refresh (INBOXes in parallel, or the currently viewed
// folder + INBOX) so pull-to-refresh and ↻ respond in ~1-2 seconds, then triggers a full
// multi-folder sync asynchronously in the background.
func (e *Engine) SyncQuick(ctx context.Context, accountID, folderPath string) error {
	done := make(chan error, 1)
	e.spawn(func(root context.Context) {
		var err error
		if accountID != "" && strings.TrimSpace(folderPath) != "" {
			if acc, ok := e.findAccount(accountID); ok {
				paths := []string{strings.TrimSpace(folderPath)}
				if inbox, ok := e.store.FindFolderByType(root, acc.ID, "inbox"); ok && !strings.EqualFold(inbox.Path, paths[0]) {
					paths = append(paths, inbox.Path)
				}
				err = e.syncSpecificFoldersIMAP(ctx, acc, paths)
				if err == nil && e.events != nil {
					e.events.Publish("mail.updated", map[string]any{"accountId": acc.ID})
				}
			} else {
				err = fmt.Errorf("not_found: account %q", accountID)
			}
		} else if accountID != "" {
			_, err = e.SyncAccount(ctx, accountID, true)
		} else {
			err = e.SyncInboxes(ctx)
		}
		done <- err
		// Follow up with full multi-folder sync in the background so secondary folders stay fresh
		// without blocking the pull-to-refresh spinner.
		if err == nil && root.Err() == nil && !e.IsWorkersPaused() {
			e.spawn(func(bg context.Context) {
				_ = e.syncNow(bg, accountID)
			})
		}
	})
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-e.rootContext().Done():
		return context.Canceled
	}
}

// AddICSFeed saves a new iCal subscription feed and immediately syncs it.
func (e *Engine) AddICSFeed(ctx context.Context, name, rawURL string) (int, error) {
	name = strings.TrimSpace(name)
	rawURL = strings.TrimSpace(rawURL)
	if name == "" || rawURL == "" {
		return 0, fmt.Errorf("Name und URL/Pfad sind erforderlich")
	}
	feed := config.ICalFeedConfig{
		ID:       "feed-" + randomHex(6),
		Name:     name,
		URL:      rawURL,
		Color:    "#73daca",
		ReadOnly: true,
		Enabled:  true,
	}
	n, err := e.SyncICalFeed(ctx, feed)
	if err != nil {
		return 0, err
	}
	_, saveErr := e.updateConfig(func(cfg *config.Config) error {
		cfg.Direct.ICalFeeds = append(cfg.Direct.ICalFeeds, feed)
		return nil
	})
	if saveErr != nil {
		return n, saveErr
	}
	return n, nil
}

// DeleteICSFeed removes a subscribed iCal feed and its cached calendar/events.
func (e *Engine) DeleteICSFeed(ctx context.Context, feedID string) error {
	_ = e.store.DeleteCalendar(ctx, "ical-"+feedID)
	_, saveErr := e.updateConfig(func(cfg *config.Config) error {
		out := cfg.Direct.ICalFeeds[:0]
		for _, f := range cfg.Direct.ICalFeeds {
			if f.ID != feedID {
				out = append(out, f)
			}
		}
		cfg.Direct.ICalFeeds = out
		return nil
	})
	if saveErr != nil {
		return saveErr
	}
	e.emitCalendarChanged()
	return nil
}

// UpdateCalendarSource switches syncing of an iCal feed ("ical"), CalDAV calendar ("caldav") or
// CardDAV address book ("carddav") on or off and sets its color (empty keeps the old one).
// A paused source keeps its cached events/contacts; it is just no longer refreshed.
func (e *Engine) UpdateCalendarSource(ctx context.Context, kind, id string, enabled bool, color string) error {
	color = strings.TrimSpace(color)
	if color != "" && !validHexColor(color) {
		return fmt.Errorf("invalid_argument: color %q", color)
	}
	calID := ""
	_, err := e.updateConfig(func(cfg *config.Config) error {
		found := false
		switch kind {
		case "ical":
			for i := range cfg.Direct.ICalFeeds {
				if f := &cfg.Direct.ICalFeeds[i]; f.ID == id {
					f.Enabled, found, calID = enabled, true, "ical-"+id
					if color != "" {
						f.Color = color
					}
				}
			}
		case "caldav", "carddav":
			list := cfg.Direct.CalDAVAccounts
			if kind == "carddav" {
				list = cfg.Direct.CardDAVAccounts
			}
			for i := range list {
				if list[i].ID == id {
					list[i].Enabled, found = enabled, true
					if color != "" {
						list[i].Color = color
					}
					if kind == "caldav" {
						calID = id
					}
				}
			}
		}
		if !found {
			return fmt.Errorf("not_found: %s %q", kind, id)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if calID != "" && color != "" {
		if err := e.store.SetCalendarColor(ctx, calID, color); err != nil {
			return err
		}
		e.emitCalendarChanged()
	}
	return nil
}

func validHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, r := range s[1:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// SyncCalendarsNow refreshes Google Calendar (if connected) and all enabled iCal feeds.
func (e *Engine) SyncCalendarsNow(ctx context.Context) error {
	cfg := e.loadConfig()
	var firstErr error
	if cfg.Direct.GoogleCalendar.Enabled && cfg.Direct.GoogleCalendar.ClientID != "" {
		if _, err := e.secrets.Get(secretGCalToken); err == nil {
			if err := e.SyncGoogleCalendar(ctx); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	for _, f := range cfg.Direct.ICalFeeds {
		if !f.Enabled {
			continue
		}
		if _, err := e.SyncICalFeed(ctx, f); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := e.SyncAllDAV(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func (e *Engine) runCalendarSyncLoop(ctx context.Context) {
	// Initial calendar sync shortly after startup.
	select {
	case <-ctx.Done():
		return
	case <-time.After(1500 * time.Millisecond):
		if !e.IsWorkersPaused() {
			_ = safe.Run("engine.calendar.sync", func() {
				_ = e.SyncCalendarsNow(ctx)
			})
		}
	}
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if e.IsWorkersPaused() {
				continue
			}
			_ = safe.Run("engine.calendar.sync", func() {
				_ = e.SyncCalendarsNow(ctx)
			})
		}
	}
}

func (e *Engine) emitMailSync(accountID string) {
	if e.events == nil {
		return
	}
	e.events.Publish("mail.sync", map[string]any{
		"accountId": accountID,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	})
}

func (e *Engine) emitCalendarChanged() {
	if e.events == nil {
		return
	}
	e.events.Publish("calendar.changed", map[string]any{
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	})
}

func (e *Engine) emitOutboxChanged() {
	if e.events == nil {
		return
	}
	count := 0
	if items, err := e.store.ListOutbox(context.Background()); err == nil {
		count = len(items)
	}
	e.events.Publish("outbox.changed", map[string]any{
		"count":     count,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	})
}

func (e *Engine) resolveTargetFolderPath(ctx context.Context, accountID, target string) string {
	t := strings.TrimSpace(strings.TrimPrefix(target, "/"))
	low := strings.ToLower(t)
	if low == "trash" || low == "papierkorb" {
		if f, ok := e.store.FindFolderByType(ctx, accountID, "trash"); ok {
			return f.Path
		}
		return "Trash"
	}
	if low == "archive" || low == "archiv" {
		if f, ok := e.store.FindFolderByType(ctx, accountID, "archive"); ok {
			return f.Path
		}
		return "Archive"
	}
	if low == "junk" || low == "spam" {
		if f, ok := e.store.FindFolderByType(ctx, accountID, "junk"); ok {
			return f.Path
		}
		return "Junk"
	}
	if f, ok := e.store.FindFolderByIDOrPath(ctx, accountID, t); ok {
		return f.Path
	}
	return t
}

// AttachmentPreviewData carries decoded attachment bytes for in-app preview.
type AttachmentPreviewData struct {
	Name        string
	ContentType string
	Data        []byte
	ParsedEML   *ParsedMessage
}

func (e *Engine) getOrFetchStoredMessage(ctx context.Context, msgID string) (StoredMessage, error) {
	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return StoredMessage{}, fmt.Errorf("not_found: Nachricht %q", msgID)
	}
	if len(m.RawEML) == 0 {
		acc, ok := e.findAccount(m.AccountID)
		if !ok {
			return StoredMessage{}, fmt.Errorf("Konto nicht gefunden")
		}
		fetched, ferr := e.fetchMessageBodyIMAP(ctx, acc, m)
		if ferr != nil {
			return StoredMessage{}, ferr
		}
		m = fetched
	}
	return m, nil
}

const (
	attachmentCacheMaxAge      = time.Hour
	decryptedAttachmentsSubdir = "decrypted"
)

func isMobileAttachmentPlatform() bool {
	return runtime.GOOS == "android" || runtime.GOOS == "ios"
}

func mobileAttachmentsCacheDir() string {
	if cache, err := os.UserCacheDir(); err == nil && cache != "" {
		return filepath.Join(cache, "mailcove-attachments")
	}
	return filepath.Join(os.TempDir(), "mailcove-attachments")
}

// cleanupAttachmentCacheDir removes files older than maxAge from cacheDir (and its decrypted
// subfolder). When wipeDecrypted is true (e.g. at engine start), the entire decrypted subfolder
// is removed immediately so decrypted S/MIME/PGP attachments never persist across app sessions.
func cleanupAttachmentCacheDir(cacheDir string, maxAge time.Duration, wipeDecrypted bool) {
	if cacheDir == "" {
		return
	}
	decDir := filepath.Join(cacheDir, decryptedAttachmentsSubdir)
	if wipeDecrypted {
		_ = os.RemoveAll(decDir)
	}
	pruneDir := func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		cutoff := time.Now().Add(-maxAge)
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			if info, err := ent.Info(); err == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(dir, ent.Name()))
			}
		}
	}
	pruneDir(cacheDir)
	if !wipeDecrypted {
		pruneDir(decDir)
	}
}

func cleanupMobileAttachmentCache(wipeDecrypted bool) {
	cleanupAttachmentCacheDir(mobileAttachmentsCacheDir(), attachmentCacheMaxAge, wipeDecrypted)
}

func writableDownloadsDir() (string, error) {
	return writableDownloadsDirFor(false)
}

func writableDownloadsDirFor(decrypted bool) (string, error) {
	var downloadsDir string
	if isMobileAttachmentPlatform() {
		base := mobileAttachmentsCacheDir()
		cleanupAttachmentCacheDir(base, attachmentCacheMaxAge, false)
		downloadsDir = base
		if decrypted {
			downloadsDir = filepath.Join(base, decryptedAttachmentsSubdir)
		}
		if err := os.MkdirAll(downloadsDir, 0o700); err != nil {
			return "", err
		}
		return downloadsDir, nil
	}
	downloadsDir = os.TempDir()
	if home, err := os.UserHomeDir(); err == nil {
		downloadsDir = filepath.Join(home, "Downloads")
	}
	if err := os.MkdirAll(downloadsDir, 0o755); err != nil {
		fallback, ferr := os.MkdirTemp("", "mailcove-attachments-*")
		if ferr != nil {
			return "", err
		}
		downloadsDir = fallback
	}
	return downloadsDir, nil
}

func writeBytesToDownloads(safeName string, data []byte) (string, error) {
	return writeBytesToDownloadsWithOptions(safeName, data, false)
}

func writeBytesToDownloadsWithOptions(safeName string, data []byte, decrypted bool) (string, error) {
	dir, err := writableDownloadsDirFor(decrypted)
	if err != nil {
		return "", err
	}
	return writeBytesToDir(dir, safeName, data)
}

func writeBytesToDir(dir, safeName string, data []byte) (string, error) {
	target, f, err := createUniqueFile(dir, safeName)
	if err != nil {
		return "", fmt.Errorf("Datei speichern: %w", err)
	}
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		_ = os.Remove(target)
		return "", fmt.Errorf("Datei speichern: %w", werr)
	}
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(target)
		return "", fmt.Errorf("Datei speichern: %w", cerr)
	}
	// Best-effort OS download quarantine (macOS com.apple.quarantine, Windows Zone.Identifier).
	_ = markFileQuarantined(target)
	return target, nil
}

// decryptedMessageRaw returns the in-memory decrypted (or opaque-signature-unwrapped) RFC 5322
// MIME bytes for an S/MIME or OpenPGP message, without ever persisting plaintext to SQLite.
func (e *Engine) decryptedMessageRaw(m StoredMessage) []byte {
	raw, _ := e.decryptedMessageRawFlag(m)
	return raw
}

// decryptedMessageRawFlag returns the in-memory decrypted (or opaque-signature-unwrapped) RFC 5322
// MIME bytes along with whether S/MIME or OpenPGP decryption occurred.
func (e *Engine) decryptedMessageRawFlag(m StoredMessage) ([]byte, bool) {
	if len(m.RawEML) == 0 {
		return nil, false
	}
	parsed, _ := ParseRawMessage(m.RawEML)
	fromAddr := ""
	if addrs := ExtractAddresses([]string{m.From}); len(addrs) > 0 {
		fromAddr = strings.ToLower(strings.TrimSpace(addrs[0]))
	}
	hasInlinePGPEnc, _ := pgp.HasInlinePGP(m.RawEML)
	if (parsed.IsPGP || hasInlinePGPEnc) && (parsed.Encrypted || hasInlinePGPEnc) && e.pgp != nil {
		if dec, _, _, isEnc, err := pgp.DecryptMIME(m.RawEML, e.pgp.AllEntities(), fromAddr); err == nil && isEnc && len(dec) > 0 {
			return dec, true
		}
	}
	if parsed.Encrypted && e.smime != nil {
		if ids, err := e.smime.AllIdentitiesWithErr(); err == nil && len(ids) > 0 {
			if dec, _, derr := smime.DecryptMIME(m.RawEML, ids, nil); derr == nil && len(dec) > 0 {
				return dec, true
			}
		}
	}
	if parsed.Signed && e.smime != nil {
		if _, inner, _ := smime.VerifyMIME(m.RawEML, nil); len(inner) > 0 {
			return inner, false
		}
	}
	return m.RawEML, false
}

func (e *Engine) extractMessageAttachment(m StoredMessage, partName, filename string) (string, string, []byte, error) {
	name, ct, data, _, err := e.extractMessageAttachmentWithFlag(m, partName, filename)
	return name, ct, data, err
}

func (e *Engine) extractMessageAttachmentWithFlag(m StoredMessage, partName, filename string) (string, string, []byte, bool, error) {
	decRaw, wasDecrypted := e.decryptedMessageRawFlag(m)
	if len(decRaw) > 0 {
		if name, ct, data, err := ExtractAttachment(decRaw, partName, filename); err == nil {
			return name, ct, data, wasDecrypted, nil
		}
	}
	name, ct, data, err := ExtractAttachment(m.RawEML, partName, filename)
	return name, ct, data, false, err
}

func (e *Engine) resolveMessageICSBody(ctx context.Context, m StoredMessage) (StoredMessage, string) {
	if strings.TrimSpace(m.ICSBody) != "" {
		return m, m.ICSBody
	}
	if !m.BodyFetched || len(m.RawEML) == 0 {
		if acc, ok := e.findAccount(m.AccountID); ok {
			if fetched, ferr := e.fetchMessageBodyIMAP(ctx, acc, m); ferr == nil {
				m = fetched
			}
		}
	}
	if strings.TrimSpace(m.ICSBody) != "" {
		return m, m.ICSBody
	}
	if raw := e.decryptedMessageRaw(m); len(raw) > 0 {
		if dp, err := ParseRawMessage(raw); err == nil && strings.TrimSpace(dp.ICSBody) != "" {
			return m, dp.ICSBody
		}
	}
	return m, ""
}

// SaveAttachmentToDownloads extracts an attachment from a message (fetching raw EML over IMAP
// if not yet cached, and decrypting S/MIME/PGP in memory when needed) and saves it to ~/Downloads
// without overwriting existing files.
func (e *Engine) SaveAttachmentToDownloads(ctx context.Context, msgID, partName, filename string) (string, error) {
	m, err := e.getOrFetchStoredMessage(ctx, msgID)
	if err != nil {
		return "", err
	}
	name, _, data, wasDecrypted, err := e.extractMessageAttachmentWithFlag(m, partName, filename)
	if err != nil {
		return "", err
	}
	return writeBytesToDownloadsWithOptions(sanitizeDownloadFilename(name), data, wasDecrypted)
}

const (
	maxExportEMLBytes            = 50 << 20
	maxMessageSourceDisplayBytes = 128 << 10
)

// ReadMessageSource returns all RFC 5322 headers and the raw plaintext source for a message
// (fetching from IMAP if not cached locally). Very large bodies (e.g. base64 attachments) are
// truncated after 128 KiB while always keeping the complete header section intact.
func (e *Engine) ReadMessageSource(ctx context.Context, msgID string) (MessageSource, error) {
	m, err := e.getOrFetchStoredMessage(ctx, msgID)
	if err != nil {
		return MessageSource{}, err
	}
	if len(m.RawEML) > 0 {
		hdrs := ExtractRawHeaderLines(m.RawEML)
		norm := strings.ReplaceAll(string(m.RawEML), "\r\n", "\n")
		total := len(m.RawEML)
		truncated := false
		if len(norm) > maxMessageSourceDisplayBytes {
			hdrPart, _ := splitRawHeaderAndBody(m.RawEML)
			hdrNormLen := len(strings.ReplaceAll(string(hdrPart), "\r\n", "\n"))
			cut := maxMessageSourceDisplayBytes
			if hdrNormLen+4096 > cut {
				cut = hdrNormLen + 4096
			}
			if cut < len(norm) {
				// Avoid splitting in the middle of a UTF-8 rune.
				for cut > 0 && cut < len(norm) && (norm[cut]&0xC0) == 0x80 {
					cut--
				}
				norm = norm[:cut]
				truncated = true
			}
		}
		return MessageSource{
			MessageID:  m.ID,
			Headers:    hdrs,
			RawSource:  norm,
			TotalBytes: total,
			Truncated:  truncated,
		}, nil
	}

	// Fallback when RawEML is absent (e.g. synthetic or offline-only stored message).
	var hdrs []MessageHeaderLine
	addHdr := func(name, val string) {
		val = strings.TrimSpace(val)
		if val != "" {
			hdrs = append(hdrs, MessageHeaderLine{Name: name, Value: val})
		}
	}
	addHdr("From", m.From)
	if len(m.To) > 0 {
		addHdr("To", strings.Join(m.To, ", "))
	}
	if len(m.CC) > 0 {
		addHdr("Cc", strings.Join(m.CC, ", "))
	}
	addHdr("Date", m.DateISO)
	addHdr("Subject", m.Subject)
	if m.MessageID != "" {
		addHdr("Message-ID", "<"+m.MessageID+">")
	}
	addHdr("In-Reply-To", m.InReplyTo)
	addHdr("References", m.References)
	keys := make([]string, 0, len(m.Headers))
	for k := range m.Headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		addHdr(k, m.Headers[k])
	}
	var sb strings.Builder
	for _, h := range hdrs {
		sb.WriteString(h.Name)
		sb.WriteString(": ")
		sb.WriteString(h.Value)
		sb.WriteByte('\n')
	}
	sb.WriteByte('\n')
	body := m.BodyText
	if strings.TrimSpace(body) == "" {
		body = m.BodyHTML
	}
	sb.WriteString(body)
	raw := sb.String()
	return MessageSource{
		MessageID:  m.ID,
		Headers:    hdrs,
		RawSource:  raw,
		TotalBytes: len(raw),
	}, nil
}

// SaveMessageEMLToDownloads exports the raw RFC 5322 message as an .eml file into ~/Downloads.
func (e *Engine) SaveMessageEMLToDownloads(ctx context.Context, msgID string) (string, error) {
	m, err := e.getOrFetchStoredMessage(ctx, msgID)
	if err != nil {
		return "", err
	}
	if len(m.RawEML) == 0 {
		return "", fmt.Errorf("keine Rohdaten (.eml) für diese Nachricht verfügbar")
	}
	if len(m.RawEML) > maxExportEMLBytes {
		return "", fmt.Errorf("Nachricht überschreitet das Export-Limit von %d MB", maxExportEMLBytes>>20)
	}
	base := strings.TrimSpace(m.Subject)
	if base == "" {
		base = "email"
	}
	if !strings.EqualFold(filepath.Ext(base), ".eml") {
		base += ".eml"
	}
	return writeBytesToDownloads(sanitizeDownloadFilename(base), m.RawEML)
}

// ReadAttachmentPreview loads attachment bytes in memory (capped at 16 MiB) for in-app preview.
func (e *Engine) ReadAttachmentPreview(ctx context.Context, msgID, partName, filename string) (AttachmentPreviewData, error) {
	m, err := e.getOrFetchStoredMessage(ctx, msgID)
	if err != nil {
		return AttachmentPreviewData{}, err
	}
	name, ct, data, err := e.extractMessageAttachment(m, partName, filename)
	if err != nil {
		return AttachmentPreviewData{}, err
	}
	const maxPreviewBytes = 16 << 20
	if len(data) > maxPreviewBytes {
		return AttachmentPreviewData{}, fmt.Errorf("Anhang zu groß für direkte Vorschau (%d MB) — bitte in Downloads speichern", len(data)>>20)
	}
	out := AttachmentPreviewData{
		Name:        name,
		ContentType: ct,
		Data:        data,
	}
	if strings.EqualFold(filepath.Ext(name), ".eml") || strings.EqualFold(ct, "message/rfc822") {
		if parsed, perr := ParseRawMessage(data); perr == nil {
			out.ParsedEML = &parsed
		}
	}
	return out, nil
}

func isWindowsReservedFilename(name string) bool {
	stem := name
	if idx := strings.IndexByte(stem, '.'); idx >= 0 {
		stem = stem[:idx]
	}
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	}
	return false
}

func sanitizeDownloadFilename(raw string) string {
	// Normalize both POSIX and Windows path separators before taking base name.
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	s = filepath.Base(s)
	// Strip control characters, NUL, Windows ADS/forbidden chars, and Unicode format/BiDi/zero-width spoofing runes.
	var b strings.Builder
	for _, r := range s {
		if r == 0 || r == '/' || r == '\\' || r == ':' ||
			r == '<' || r == '>' || r == '"' || r == '|' || r == '?' || r == '*' ||
			unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	// Strip leading and trailing dots/spaces (Windows silently drops trailing dots/spaces,
	// which would otherwise turn "evil.exe." or "evil.exe. " into an executable after extension checks).
	clean := strings.TrimSpace(b.String())
	clean = strings.TrimLeft(clean, ". ")
	clean = strings.TrimRight(clean, ". ")
	if clean == "" || clean == "." || clean == ".." {
		return "attachment.bin"
	}
	if len(clean) > 180 {
		ext := filepath.Ext(clean)
		if len(ext) > 20 {
			ext = ""
		}
		base := strings.TrimSuffix(clean, ext)
		maxBase := 180 - len(ext)
		if maxBase < 1 {
			maxBase = 1
		}
		if len(base) > maxBase {
			// Truncate at UTF-8 rune boundaries so multi-byte characters are never split.
			var tb strings.Builder
			for _, r := range base {
				if tb.Len()+len(string(r)) > maxBase {
					break
				}
				tb.WriteRune(r)
			}
			base = tb.String()
		}
		base = strings.TrimRight(base, ". ")
		if base == "" {
			base = "attachment"
		}
		clean = strings.TrimRight(base+ext, ". ")
	}
	if clean == "" || clean == "." || clean == ".." {
		return "attachment.bin"
	}
	if isWindowsReservedFilename(clean) {
		clean = "_" + clean
	}
	return clean
}

// createUniqueFile atomically creates a new non-existing file with O_CREATE|O_EXCL so it never
// overwrites existing files or follows pre-existing symlinks.
func createUniqueFile(dir, name string) (string, *os.File, error) {
	tryOpen := func(cand string) (*os.File, error) {
		return os.OpenFile(cand, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	}
	target := filepath.Join(dir, name)
	if f, err := tryOpen(target); err == nil {
		return target, f, nil
	} else if !errors.Is(err, os.ErrExist) {
		return "", nil, err
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		if f, err := tryOpen(cand); err == nil {
			return cand, f, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", nil, err
		}
	}
	cand := filepath.Join(dir, fmt.Sprintf("%s-%s%s", base, randomHex(4), ext))
	f, err := tryOpen(cand)
	if err != nil {
		return "", nil, err
	}
	return cand, f, nil
}

// ImportMessageICS imports the text/calendar (.ics) invite embedded in a message into calendarID
// (defaults to LocalCalendarID), decrypting S/MIME or OpenPGP envelopes in memory when needed.
func (e *Engine) ImportMessageICS(ctx context.Context, msgID, calendarID string) (int, error) {
	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return 0, fmt.Errorf("not_found: Nachricht %q", msgID)
	}
	var icsBody string
	m, icsBody = e.resolveMessageICSBody(ctx, m)
	if strings.TrimSpace(icsBody) == "" {
		return 0, fmt.Errorf("Diese E-Mail enthält keine .ics-Termineinladung")
	}
	if calendarID == "" {
		calendarID = LocalCalendarID
	}
	return e.ImportICSBytes(ctx, calendarID, []byte(icsBody))
}

// ICSRespondResult summarizes the outcome of an RSVP response to an .ics invitation.
type ICSRespondResult struct {
	Status            string
	ImportedCount     int
	CalendarName      string
	AlreadyInCalendar string
	ReplySent         bool
	OrganizerEmail    string
	ReplyError        string
	// CalendarError: the chosen calendar could not take the event (it went to the local
	// calendar instead when that worked). The answer to the organizer is sent regardless.
	CalendarError string
}

func (e *Engine) ownEmails() []string {
	cfg := e.loadConfig()
	seen := make(map[string]struct{}, len(cfg.Direct.Accounts)+2)
	var out []string
	add := func(raw string) {
		em := strings.ToLower(strings.TrimSpace(raw))
		if em == "" {
			return
		}
		if _, ok := seen[em]; ok {
			return
		}
		seen[em] = struct{}{}
		out = append(out, em)
	}
	for _, acc := range cfg.Direct.Accounts {
		add(acc.Email)
		for _, al := range acc.Aliases {
			add(al.Email)
		}
	}
	add(cfg.Direct.GoogleCalendar.AccountEmail)
	return out
}

// resolveICSInviteStatus determines the current RSVP/calendar state of an email's .ics invitation
// from synced calendars (Google Calendar / CalDAV / local), MailCove's recorded RSVPs, and the
// .ics payload itself. Returns (status, calendarName).
func (e *Engine) resolveICSInviteStatus(ctx context.Context, msgID, rawICS string, ev StoredEvent) (string, string) {
	own := e.ownEmails()
	matches, _ := e.store.FindEventsByUIDOrMatch(ctx, ev.UID, ev.Title, ev.StartUnix)

	bestPriority := -1
	var bestMatch StoredEvent
	bestResp := ""
	hasMatch := false

	for _, me := range matches {
		resp := strings.TrimSpace(me.SelfResponse)
		if resp == "" && strings.TrimSpace(me.RawICS) != "" {
			resp = ParseICSSelfPartStat(me.RawICS, own)
		}
		isExternal := me.CalendarID != LocalCalendarID
		explicit := resp == "accepted" || resp == "tentative" || resp == "declined"
		prio := 0
		if isExternal {
			prio += 10
		}
		if explicit {
			prio += 4
		} else if resp == "needsAction" {
			prio += 2
		}
		if prio > bestPriority {
			bestPriority = prio
			bestMatch = me
			bestResp = resp
			hasMatch = true
		}
	}

	calName := ""
	if hasMatch {
		calName = strings.TrimSpace(bestMatch.CalendarName)
	}

	// 1. Authoritative explicit status from a non-local synced calendar (e.g. Google Calendar / CalDAV).
	if hasMatch && bestMatch.CalendarID != LocalCalendarID && (bestResp == "accepted" || bestResp == "tentative" || bestResp == "declined") {
		return bestResp, calName
	}

	// 2. RSVP explicitly recorded in MailCove.
	if rec := e.store.GetICSRSVP(ctx, ev.UID, msgID); rec == "accepted" || rec == "tentative" || rec == "declined" {
		return rec, calName
	}

	// 3. Local calendar event with an explicit SelfResponse.
	if hasMatch && (bestResp == "accepted" || bestResp == "tentative" || bestResp == "declined") {
		return bestResp, calName
	}

	// 4. Incoming .ics itself already lists our email with an explicit PARTSTAT.
	if rawResp := ParseICSSelfPartStat(rawICS, own); rawResp == "accepted" || rawResp == "tentative" || rawResp == "declined" {
		return rawResp, calName
	}

	// 5. Event exists in a calendar awaiting action, or already imported.
	if hasMatch {
		if bestResp == "needsAction" {
			return "needsAction", calName
		}
		return "imported", calName
	}

	return "", ""
}

// RespondMessageICS responds to a message's .ics invitation ("accepted", "tentative", or "declined"):
//   - Records the RSVP choice locally so the invitation banner immediately reflects the status.
//   - For accepted/tentative: imports the event into calendarID (defaults to LocalCalendarID),
//     skipping local import when a synced external calendar (e.g. Google Calendar) already holds the event.
//   - For declined: removes any local duplicate in LocalCalendarID and marks cached matches declined.
//   - If an ORGANIZER is present and an outgoing SMTP account is available: sends an RFC 5546
//     METHOD:REPLY email via SMTP so the organizer's calendar updates automatically.
func (e *Engine) RespondMessageICS(ctx context.Context, msgID, calendarID, status string) (ICSRespondResult, error) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "accept", "accepted":
		status = "accepted"
	case "maybe", "tentative":
		status = "tentative"
	case "decline", "declined":
		status = "declined"
	default:
		return ICSRespondResult{}, fmt.Errorf("invalid_argument: unbekannter RSVP-Status %q", status)
	}

	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return ICSRespondResult{}, fmt.Errorf("not_found: Nachricht %q", msgID)
	}
	rsvp := activityFor(ActivityRSVP, m)
	rsvp.Target = status
	e.logActivity(ctx, rsvp)
	var icsBody string
	m, icsBody = e.resolveMessageICSBody(ctx, m)
	if strings.TrimSpace(icsBody) == "" {
		return ICSRespondResult{}, fmt.Errorf("Diese E-Mail enthält keine .ics-Termineinladung")
	}
	if calendarID == "" {
		calendarID = LocalCalendarID
	}

	parsedEvs, _ := ParseICS(calendarID, "Persönlich", false, strings.NewReader(icsBody))
	var inviteUID, inviteTitle string
	var inviteStart int64
	if len(parsedEvs) > 0 {
		inviteUID = parsedEvs[0].UID
		inviteTitle = parsedEvs[0].Title
		inviteStart = parsedEvs[0].StartUnix
	}
	matches, _ := e.store.FindEventsByUIDOrMatch(ctx, inviteUID, inviteTitle, inviteStart)
	var externalCalName string
	var targetMatchName string
	for _, me := range matches {
		calName := strings.TrimSpace(me.CalendarName)
		if calName == "" {
			calName = me.CalendarID
		}
		if me.CalendarID == calendarID && targetMatchName == "" {
			targetMatchName = calName
		}
		if me.CalendarID != LocalCalendarID && externalCalName == "" {
			externalCalName = calName
		}
	}

	targetCal, _ := e.store.GetCalendar(ctx, calendarID)
	e.store.SetICSRSVP(ctx, inviteUID, msgID, status)

	res := ICSRespondResult{Status: status}
	if status == "accepted" || status == "tentative" {
		if targetMatchName != "" {
			// Event already exists in the chosen target calendar: update cached RSVP status without duplicating.
			res.AlreadyInCalendar = targetMatchName
			res.CalendarName = targetMatchName
			for _, me := range matches {
				if me.CalendarID == calendarID {
					e.store.SetEventSelfResponse(ctx, me.ID, status)
				}
			}
		} else if calendarID == LocalCalendarID && externalCalName != "" {
			// Avoid duplicating into LocalCalendarID when a synced external calendar already holds the event.
			res.AlreadyInCalendar = externalCalName
			res.CalendarName = externalCalName
			for _, me := range matches {
				e.store.SetEventSelfResponse(ctx, me.ID, status)
			}
		} else {
			// A calendar that cannot be written (Google not set up, CalDAV unreachable) must not
			// cost the answer: the organizer still gets it, and the event goes to the local
			// calendar so it is not lost.
			n, err := e.ImportICSBytes(ctx, calendarID, []byte(icsBody))
			if err != nil && calendarID != LocalCalendarID {
				res.CalendarError = err.Error()
				calendarID = LocalCalendarID
				targetCal, _ = e.store.GetCalendar(ctx, calendarID)
				n, err = e.ImportICSBytes(ctx, calendarID, []byte(icsBody))
			}
			if err != nil {
				if res.CalendarError == "" {
					res.CalendarError = err.Error()
				}
			} else {
				res.ImportedCount = n
				res.CalendarName = strings.TrimSpace(targetCal.Name)
				if res.CalendarName == "" && calendarID == LocalCalendarID {
					res.CalendarName = "Persönlich"
				}
			}
			// Mark self_response on the stored row(s) in calendarID (handles Google/CalDAV/local IDs alike).
			afterMatches, _ := e.store.FindEventsByUIDOrMatch(ctx, inviteUID, inviteTitle, inviteStart)
			for _, am := range afterMatches {
				if am.CalendarID == calendarID {
					e.store.SetEventSelfResponse(ctx, am.ID, status)
				}
			}
		}
	} else if status == "declined" {
		deletedLocal := false
		for _, me := range matches {
			if me.CalendarID == LocalCalendarID {
				if derr := e.store.DeleteEvent(ctx, LocalCalendarID, me.ID); derr == nil {
					deletedLocal = true
				}
			} else {
				e.store.SetEventSelfResponse(ctx, me.ID, "declined")
			}
		}
		if deletedLocal {
			e.emitCalendarChanged()
		}
	}

	acc, ok := e.findAccount(m.AccountID)
	if !ok {
		acc, _ = e.pickOutgoingAccount("")
	}
	attendeeEmail := strings.TrimSpace(acc.Email)
	attendeeName := strings.TrimSpace(acc.DisplayName)
	if attendeeName == "" {
		attendeeName = strings.TrimSpace(acc.Name)
	}
	if attendeeEmail == "" {
		return res, nil
	}

	replyICS, orgEmail, summary, err := BuildICSRSVP(icsBody, attendeeEmail, attendeeName, status)
	if err != nil {
		res.ReplyError = err.Error()
		return res, nil
	}
	if orgEmail == "" {
		// Fall back to the email sender if ORGANIZER was omitted in the .ics.
		if addrs := ExtractAddresses([]string{m.From}); len(addrs) > 0 {
			orgEmail = addrs[0]
		}
	}
	res.OrganizerEmail = orgEmail
	if orgEmail == "" || strings.EqualFold(orgEmail, attendeeEmail) {
		return res, nil
	}

	if summary == "" {
		summary = m.Subject
	}
	var prefix, line string
	switch status {
	case "accepted":
		prefix = "Zugesagt: "
		line = fmt.Sprintf("Ich habe die Einladung „%s“ angenommen.", summary)
	case "tentative":
		prefix = "Vorläufig: "
		line = fmt.Sprintf("Ich habe die Einladung „%s“ unter Vorbehalt angenommen.", summary)
	default:
		prefix = "Abgesagt: "
		line = fmt.Sprintf("Ich habe die Einladung „%s“ abgelehnt.", summary)
	}

	fromHdr := (&mail.Address{Name: attendeeName, Address: attendeeEmail}).String()
	_, raw := BuildCalendarReplyMIME(fromHdr, orgEmail, prefix+summary, line, replyICS, m.MessageID)
	pass, perr := e.accountPassword(acc.ID)
	if perr != nil || strings.TrimSpace(pass) == "" {
		res.ReplyError = "Kein SMTP-Passwort hinterlegt (Termin lokal verarbeitet)"
		return res, nil
	}
	if err := SendSMTP(ctx, acc, pass, attendeeEmail, []string{orgEmail}, raw); err != nil {
		if isTransientNetworkError(err) {
			obID := "ob-rsvp-" + randomHex(6)
			if qerr := e.store.EnqueueOutbox(ctx, OutboxItem{
				ID:         obID,
				AccountID:  acc.ID,
				FromEmail:  attendeeEmail,
				Recipients: []string{orgEmail},
				Subject:    prefix + summary,
				Status:     "queued",
				RawEML:     raw,
				LastError:  err.Error(),
			}); qerr == nil {
				e.emitOutboxChanged()
				res.ReplyError = "Offline – Antwort in Postausgang eingereiht"
				return res, nil
			}
		}
		res.ReplyError = err.Error()
		return res, nil
	}
	res.ReplySent = true
	return res, nil
}

// CreateFolder creates a new IMAP folder on the server and refreshes the account's folder list.
func (e *Engine) CreateFolder(ctx context.Context, accountID, name string) error {
	name = strings.TrimSpace(strings.Trim(name, "/"))
	if name == "" {
		return fmt.Errorf("Ordnername erforderlich")
	}
	acc, ok := e.findAccount(accountID)
	if !ok {
		var err error
		acc, err = e.pickOutgoingAccount(accountID)
		if err != nil {
			return err
		}
	}
	if err := e.createFolderIMAP(ctx, acc, name); err != nil {
		return err
	}
	_, err := e.SyncAccount(ctx, acc.ID, false)
	return err
}

func isProtectedSpecialFolder(f StoredFolder) bool {
	switch strings.ToLower(strings.TrimSpace(f.Type)) {
	case "inbox", "sent", "drafts", "trash", "junk", "archive":
		return true
	}
	for _, su := range f.SpecialUse {
		switch strings.ToLower(strings.TrimSpace(su)) {
		case "inbox", "sent", "drafts", "trash", "junk", "archive", "all":
			return true
		}
	}
	return strings.EqualFold(strings.TrimSpace(f.Path), "INBOX")
}

// RenameFolder renames an IMAP folder (blocking system Special-Use folders) and syncs the folder tree.
func (e *Engine) RenameFolder(ctx context.Context, accountID, folderID, newName string) error {
	newName = strings.TrimSpace(strings.Trim(newName, "/."))
	if newName == "" {
		return fmt.Errorf("Neuer Ordnername erforderlich")
	}
	acc, ok := e.findAccount(accountID)
	if !ok {
		var err error
		acc, err = e.pickOutgoingAccount(accountID)
		if err != nil {
			return err
		}
	}
	f, ok := e.store.FindFolderByIDOrPath(ctx, acc.ID, folderID)
	if !ok {
		return fmt.Errorf("not_found: Ordner %q nicht gefunden", folderID)
	}
	if isProtectedSpecialFolder(f) {
		return fmt.Errorf("Systemordner %q kann nicht umbenannt werden", f.Name)
	}
	delim := f.Delimiter
	if delim == "" {
		delim = "/"
	}
	// Preserve parent prefix when caller provides only the leaf name without delimiter.
	targetPath := newName
	if !strings.Contains(newName, delim) && !strings.Contains(newName, "/") {
		if idx := strings.LastIndex(f.Path, delim); idx >= 0 {
			targetPath = f.Path[:idx+len(delim)] + newName
		}
	} else if delim != "/" {
		targetPath = strings.ReplaceAll(newName, "/", delim)
	}
	if err := e.renameFolderIMAP(ctx, acc, f.Path, targetPath); err != nil {
		return err
	}
	_, err := e.SyncAccount(ctx, acc.ID, false)
	return err
}

// DeleteFolder deletes a user IMAP folder (blocking system Special-Use folders) and updates the local cache.
func (e *Engine) DeleteFolder(ctx context.Context, accountID, folderID string) error {
	acc, ok := e.findAccount(accountID)
	if !ok {
		var err error
		acc, err = e.pickOutgoingAccount(accountID)
		if err != nil {
			return err
		}
	}
	f, ok := e.store.FindFolderByIDOrPath(ctx, acc.ID, folderID)
	if !ok {
		return fmt.Errorf("not_found: Ordner %q nicht gefunden", folderID)
	}
	if isProtectedSpecialFolder(f) {
		return fmt.Errorf("Systemordner %q kann nicht gelöscht werden", f.Name)
	}
	if err := e.deleteFolderIMAP(ctx, acc, f.Path); err != nil {
		return err
	}
	_ = e.store.ClearFolderMessages(ctx, f.ID)
	_, err := e.SyncAccount(ctx, acc.ID, false)
	return err
}

// FolderMessageCount returns how many messages of a folder are in the local cache (a lower bound
// of the server's count when the account syncs only the newest mails).
func (e *Engine) FolderMessageCount(ctx context.Context, accountID, folderID string) (int, error) {
	f, ok := e.store.FindFolderByIDOrPath(ctx, accountID, folderID)
	if !ok {
		return 0, fmt.Errorf("not_found: Ordner %q nicht gefunden", folderID)
	}
	return e.store.CountFolderMessages(ctx, f.ID), nil
}

// EmptyTrash permanently deletes all messages in the account's Trash folder on IMAP and locally.
func (e *Engine) EmptyTrash(ctx context.Context, accountID string) (int, error) {
	acc, ok := e.findAccount(accountID)
	if !ok {
		var err error
		acc, err = e.pickOutgoingAccount(accountID)
		if err != nil {
			return 0, err
		}
	}
	lk := e.accountSyncLock(acc.ID)
	lk.Lock()
	defer lk.Unlock()

	trash, ok := e.store.FindFolderByType(ctx, acc.ID, "trash")
	if !ok {
		return 0, fmt.Errorf("Kein Papierkorb-Ordner für %s gefunden", acc.Name)
	}
	n, err := e.emptyFolderIMAP(ctx, acc, trash.Path)
	if err != nil {
		return 0, err
	}
	_ = e.store.ClearFolderMessages(ctx, trash.ID)
	e.emitMailSync(acc.ID)
	return n, nil
}

// EmptySpam permanently deletes all messages in the account's Spam/Junk folder on IMAP and locally.
func (e *Engine) EmptySpam(ctx context.Context, accountID string) (int, error) {
	acc, ok := e.findAccount(accountID)
	if !ok {
		var err error
		acc, err = e.pickOutgoingAccount(accountID)
		if err != nil {
			return 0, err
		}
	}
	lk := e.accountSyncLock(acc.ID)
	lk.Lock()
	defer lk.Unlock()

	spam, ok := e.store.FindFolderByType(ctx, acc.ID, "junk")
	if !ok {
		return 0, fmt.Errorf("Kein Spam-Ordner für %s gefunden", acc.Name)
	}
	n, err := e.emptyFolderIMAP(ctx, acc, spam.Path)
	if err != nil {
		return 0, err
	}
	_ = e.store.ClearFolderMessages(ctx, spam.ID)
	e.emitMailSync(acc.ID)
	return n, nil
}

// migrateDBIfNeeded moves a legacy SQLite DB (e.g. PostDive/MailDiver or pre-0.5 StateDir)
// into targetPath (Application Support / DataDir) when targetPath does not yet exist,
// and carries over sibling S/MIME and OpenPGP disk metadata (smime/, pgp/).
// Uses WAL checkpoint + atomic rename on the same filesystem (instant even for multi-GB DBs),
// falling back to SQLite VACUUM INTO across filesystems so WAL data is never lost.
func migrateDBIfNeeded(legacyPath, targetPath string) {
	migrateSidecarDirIfNeeded(filepath.Dir(legacyPath), filepath.Dir(targetPath), "smime")
	migrateSidecarDirIfNeeded(filepath.Dir(legacyPath), filepath.Dir(targetPath), "pgp")

	if _, err := os.Stat(targetPath); err == nil {
		return // target already exists; never overwrite
	}
	info, err := os.Stat(legacyPath)
	if err != nil || info.IsDir() {
		return
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o700); err != nil {
		return
	}

	dsn := legacyPath + "?_pragma=busy_timeout(3000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return
	}
	// Flush WAL into the main DB file so the file is self-contained.
	_, _ = db.Exec(`PRAGMA wal_checkpoint(TRUNCATE);`)
	_ = db.Close()

	// Fast path: if WAL is absent/empty, atomic rename avoids duplicating multi-GB DBs.
	walInfo, walErr := os.Stat(legacyPath + "-wal")
	walClean := os.IsNotExist(walErr) || (walErr == nil && walInfo.Size() == 0)
	if walClean {
		if rerr := os.Rename(legacyPath, targetPath); rerr == nil {
			_ = os.Remove(legacyPath + "-wal")
			_ = os.Remove(legacyPath + "-shm")
			return
		}
	}

	// Cross-filesystem or non-empty WAL fallback: write a clean self-contained snapshot via VACUUM INTO.
	tmp := targetPath + ".migrate.tmp"
	_ = os.Remove(tmp)
	db2, err := sql.Open("sqlite", dsn)
	if err != nil {
		return
	}
	_, _ = db2.Exec(`PRAGMA wal_checkpoint(TRUNCATE);`)
	_, vacErr := db2.Exec(`VACUUM INTO ?`, tmp)
	_ = db2.Close()
	if vacErr != nil {
		_ = os.Remove(tmp)
		return
	}
	_ = os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, targetPath); err != nil {
		_ = os.Remove(tmp)
		return
	}
	// Only remove legacy files after the new self-contained database is atomically in place.
	_ = os.Remove(legacyPath)
	_ = os.Remove(legacyPath + "-wal")
	_ = os.Remove(legacyPath + "-shm")
}

// migrateSidecarDirIfNeeded copies non-secret metadata files (e.g. smime/certs.json, pgp/pgp-keys.json)
// from a legacy data directory into the new data directory if they do not yet exist at target.
func migrateSidecarDirIfNeeded(legacyParent, targetParent, sub string) {
	if legacyParent == "" || targetParent == "" || legacyParent == targetParent {
		return
	}
	srcDir := filepath.Join(legacyParent, sub)
	entries, err := os.ReadDir(srcDir)
	if err != nil || len(entries) == 0 {
		return
	}
	dstDir := filepath.Join(targetParent, sub)
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		dstPath := filepath.Join(dstDir, ent.Name())
		if _, err := os.Stat(dstPath); err == nil {
			continue // never overwrite existing target file
		}
		srcPath := filepath.Join(srcDir, ent.Name())
		raw, err := os.ReadFile(srcPath)
		if err != nil {
			continue
		}
		if err := os.MkdirAll(dstDir, 0o700); err != nil {
			return
		}
		tmp := dstPath + ".migrate.tmp"
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			_ = os.Remove(tmp)
			continue
		}
		if err := os.Rename(tmp, dstPath); err != nil {
			_ = os.Remove(tmp)
		}
	}
}

// ReadInlineImage returns the content type and bytes of a Content-ID inline image from msgID.
func (e *Engine) ReadInlineImage(ctx context.Context, msgID, cid string) (string, []byte, error) {
	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return "", nil, fmt.Errorf("not_found: Nachricht %q", msgID)
	}
	if len(m.RawEML) == 0 {
		acc, ok := e.findAccount(m.AccountID)
		if !ok {
			return "", nil, fmt.Errorf("Konto nicht gefunden")
		}
		fetched, ferr := e.fetchMessageBodyIMAP(ctx, acc, m)
		if ferr != nil {
			return "", nil, ferr
		}
		m = fetched
	}
	return ExtractInlineImage(e.decryptedMessageRaw(m), cid)
}

// ReadAllInlineImages returns all embedded Content-ID inline images of msgID.
func (e *Engine) ReadAllInlineImages(ctx context.Context, msgID string) (map[string]InlineImage, error) {
	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return nil, fmt.Errorf("not_found: Nachricht %q", msgID)
	}
	if len(m.RawEML) == 0 {
		acc, ok := e.findAccount(m.AccountID)
		if !ok {
			return nil, fmt.Errorf("Konto nicht gefunden")
		}
		fetched, ferr := e.fetchMessageBodyIMAP(ctx, acc, m)
		if ferr != nil {
			return nil, ferr
		}
		m = fetched
	}
	return ExtractAllInlineImages(e.decryptedMessageRaw(m)), nil
}

// MarkSpam moves a message into the account's Junk/Spam folder on IMAP and removes it from the current folder.
func (e *Engine) MarkSpam(ctx context.Context, msgID string) error {
	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return fmt.Errorf("not_found: Nachricht %q", msgID)
	}
	acc, ok := e.findAccount(m.AccountID)
	if !ok {
		return fmt.Errorf("not_found: Konto %q", m.AccountID)
	}
	target := e.resolveTargetFolderPath(ctx, acc.ID, "junk")
	if strings.EqualFold(target, m.FolderPath) {
		return nil
	}
	readTrue := true
	if err := e.applyMessageActionIMAP(ctx, acc, m, &readTrue, nil, target, false); err != nil {
		return err
	}
	_ = e.store.DeleteMessage(ctx, m.ID)
	a := activityFor(ActivitySpam, m)
	a.Target = target
	e.logActivity(ctx, a)
	e.emitMailSync(acc.ID)
	return nil
}
