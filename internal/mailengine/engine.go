package mailengine

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/oauth2"

	"github.com/diver80/mailcove/internal/androidpim"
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
	Color         string
	Quiet         bool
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
	oauthTokenMu   sync.Mutex // storing a token against removing its account

	codeArchiveMu sync.Mutex // one ArchiveCopiedCodes at a time

	androidPIMMu   sync.RWMutex
	androidSyncMu  sync.Mutex // held by a device sync and while its data is removed
	androidPIMProv androidpim.Provider

	// Test hooks for Google Calendar/Contacts/iCal httptest mocking.
	gcalAPIBase        string
	gcalPeopleBase     string
	gcalEndpoint       oauth2.Endpoint
	graphBase          string
	msCalEndpoint      oauth2.Endpoint
	disableBrowserOpen bool
	allowLoopbackICal  bool

	cfgMu            sync.Mutex
	imapPool         imapPool
	actionSem        chan struct{} // one flush of the action queue at a time
	outboxMu         sync.Mutex    // one outbox flush at a time
	outboxWake       chan struct{} // a countdown started or changed, or the network is back (wakeOutbox)
	mu               sync.RWMutex
	wg               sync.WaitGroup
	rootCtx          context.Context
	rootCancel       context.CancelFunc
	workers          map[string]context.CancelFunc
	accState         map[string]string
	accLastSync      map[string]time.Time
	accLastErr       map[string]string
	syncLocks        map[string]*sync.Mutex
	configErr        error
	gcalLastErr      string
	gcalOAuthCancel  context.CancelFunc
	msCalLastErr     string
	msCalOAuthCancel context.CancelFunc
	msCalSignIn      int                    // the sign-in the browser was opened for last
	msCalSigningIn   bool                   // it is neither done nor failed yet
	msSyncCancel     context.CancelFunc     // ends the sync under way
	msImported       map[string]StoredEvent // events of an import that failed halfway (msTokenMu)
	msTokenMu        sync.Mutex             // refreshing the Microsoft sign-in
	msSyncMu         sync.Mutex             // one sync of the Microsoft calendars at a time
	msWrites         atomic.Int64           // counts the app's own changes to them
	started          bool
	closed           bool
	workersPaused    bool
	lastUse          atomic.Int64 // Unix time a mail was last opened or written; shrinking the database waits for a quiet moment
	// sendMu is held for reading while a mail is sent and its outcome written down; shrinking the
	// database, which makes every write wait, takes it for writing.
	sendMu        sync.RWMutex
	originalsMu   sync.Mutex
	originalLocks map[string]chan struct{} // mails whose original is being fetched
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
	busy := storeBusyTimeout
	if opts.ActivitySource == ActivityByMCP {
		busy = mcpBusyTimeout // the app may be shrinking the database, and writes wait for that
	}
	st, err := openStore(dbPath, busy)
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
		outboxWake:    make(chan struct{}, 1),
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

		actionSem:      make(chan struct{}, 1),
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
	e.spawn(func(rctx context.Context) {
		e.runStorageLoop(rctx)
	})
}

func (e *Engine) runOutboxLoop(ctx context.Context) {
	// Also what sends "send later" mails while the app is open, so they go out within this tick.
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	undo := time.NewTimer(0) // the end of the next undo countdown; first now, for what the last run left
	defer undo.Stop()
	lastPrune, first := time.Now(), true
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.outboxWake:
			undo.Reset(0)
		case <-undo.C:
			if !e.IsWorkersPaused() {
				_ = safe.Run("engine.outbox.undo", func() { _, _ = e.FlushOutbox(ctx) })
			}
			if first { // what the last run left
				first = false
				e.kickActions()
			}
			if at := e.store.nextUndoAt(ctx); at > 0 {
				wait := time.Until(time.Unix(at, 0))
				if wait <= 0 {
					// Its countdown ended during the flush. Paused or read-only, it waits for the ticker.
					if e.IsWorkersPaused() || e.loadConfig().Mailbox.ReadOnly {
						continue
					}
					wait = 200 * time.Millisecond
				}
				undo.Reset(wait)
			}
		case <-ticker.C:
			if e.IsWorkersPaused() {
				continue
			}
			_ = safe.Run("engine.outbox.flush", func() {
				_, _ = e.FlushOutbox(ctx)
			})
			e.kickActions()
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
	e.imapPool.close()
	return e.store.Close()
}

// errMailboxReadOnly is returned by engine write entry points while mailbox.readOnly is set.
// The "read_only:" prefix maps to the same localized message as backend.Client's gate.
var errMailboxReadOnly = errors.New("read_only: mailbox is read-only")

// requireWritable is the engine-level read-only gate. Direct-engine callers (the native UI's
// DirectController) bypass backend.Client.errReadOnly, so every mutating engine entry point that
// writes to a mail/calendar server or sends mail checks it itself (fail closed).
func (e *Engine) requireWritable() error {
	if e.loadConfig().Mailbox.ReadOnly {
		return errMailboxReadOnly
	}
	return nil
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
	e.imapPool.setPaused(paused)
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
		e.wakeOutbox() // countdowns that ended meanwhile
		e.kickActions()
		e.reconcileAccountWorkers()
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

// wakeOutbox makes the outbox loop send what is due and look at the countdowns anew.
func (e *Engine) wakeOutbox() {
	select {
	case e.outboxWake <- struct{}{}:
	default:
	}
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
