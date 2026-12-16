package nativeui

import (
	"crypto/rand"
	"errors"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

// secretsKeyName is the entry in the system's credential store holding the key of the sealed
// secrets file on phones.
const secretsKeyName = "mailcove-secrets-key"

// SetupPlatformSecrets chooses where passwords and tokens go on platforms without a usable
// keychain command. On Android they go to a file in the app's storage, encrypted with a key that
// the Android keystore protects (mygo.Secrets); a plain secrets.json of earlier builds is taken
// over. Call it before the mail engine starts.
//
// It is the first thing the app does before it opens the database and starts the engine, so on
// the desktops it takes the single-instance lock first (EnsureSingleInstance): a second launch
// hands its mailto:/pairing link to the running instance and exits here.
func SetupPlatformSecrets() {
	EnsureSingleInstance()
	if runtime.GOOS != "android" {
		return
	}
	dir, err := config.ConfigDir()
	if err != nil {
		return
	}
	secretstore.SetDefault(secretstore.NewSealedFileStore(
		filepath.Join(dir, "secrets.sealed"), keystoreSecretsKey, filepath.Join(dir, "secrets.json")))
}

// keystoreSecretsKey returns the 32-byte key kept in the system's credential store, making one
// the first time. A key that cannot be read for another reason is an error rather than a new
// key: a new one would make the stored secrets unreadable.
func keystoreSecretsKey() ([]byte, error) {
	k, err := mygo.Secrets.Get(secretsKeyName)
	if err == nil && len(k) == 32 {
		return k, nil
	}
	if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, err
	}
	k = make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := mygo.Secrets.Set(secretsKeyName, k); err != nil {
		return nil, err
	}
	return k, nil
}

// RepairTransferredAccounts fixes configurations that a transfer from the desktop wrote before
// it enabled the accounts it added: on phones, accounts outside the mailbox policy were never
// enabled on purpose (there is no switch for it there), so they are enabled and read-only goes.
func RepairTransferredAccounts(load func() (config.Config, error), save func(config.Config) error) {
	if runtime.GOOS != "android" || load == nil || save == nil {
		return
	}
	mutate := func(cfg *config.Config) bool {
		changed := false
		for _, acc := range cfg.Direct.Accounts {
			if acc.ID != "" && !cfg.Mailbox.AccountEnabled(acc.ID) {
				cfg.Mailbox.TriageAccountIDs = append(cfg.Mailbox.TriageAccountIDs, acc.ID)
				changed = true
			}
		}
		if changed || (cfg.Mailbox.ReadOnly && len(cfg.Direct.Accounts) > 0) {
			cfg.Mailbox.ReadOnly = false
			return true
		}
		return false
	}
	if funcPtrEqual(load, config.Load) && funcPtrEqual(save, config.Save) {
		_, _ = config.Update(func(cfg *config.Config) error {
			if !mutate(cfg) {
				return errConfigUnchanged
			}
			return nil
		})
		return
	}
	cfg, err := load()
	if err != nil {
		return
	}
	if mutate(&cfg) {
		_ = save(cfg)
	}
}

var errConfigUnchanged = errors.New("config unchanged")
