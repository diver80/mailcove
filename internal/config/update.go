package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// ErrConfigCorrupt indicates that config.json exists on disk but cannot be read or parsed.
// Callers must never overwrite a corrupt config file with default values.
var ErrConfigCorrupt = errors.New("config file is unreadable or corrupt")

// CorruptConfigError describes an unreadable or invalid config.json along with the path
// of its quarantined backup copy (config.json.broken-<timestamp>).
type CorruptConfigError struct {
	Path           string
	QuarantinePath string
	Err            error
}

func (e *CorruptConfigError) Error() string {
	if e == nil {
		return ErrConfigCorrupt.Error()
	}
	if e.QuarantinePath != "" {
		return fmt.Sprintf("config %q is corrupt (backup saved to %q): %v", e.Path, e.QuarantinePath, e.Err)
	}
	return fmt.Sprintf("config %q is corrupt: %v", e.Path, e.Err)
}

func (e *CorruptConfigError) Unwrap() error { return e.Err }

func (e *CorruptConfigError) Is(target error) bool {
	return target == ErrConfigCorrupt
}

var configOpMu sync.Mutex

// withConfigLock serializes config read-modify-write operations both across goroutines in this
// process (via configOpMu) and across separate processes such as MailCove + MCP (via OS flock /
// LockFileEx on <path>.lock).
func withConfigLock(path string, fn func() error) error {
	configOpMu.Lock()
	defer configOpMu.Unlock()
	return WithFileLock(path, fn)
}

// WithFileLock runs fn while no other process holds the lock of path (<path>.lock). MailCove and
// its MCP server share the files of the data directory.
func WithFileLock(path string, fn func() error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lockPath := path + ".lock"
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lf.Close()

	if err := lockConfigFile(lf); err != nil {
		return fmt.Errorf("lock %q: %w", lockPath, err)
	}
	defer unlockConfigFile(lf)

	return fn()
}

// quarantineBrokenConfig preserves raw bytes of a broken config file under
// <path>.broken-<timestamp>, avoiding duplicate copies when an identical quarantine
// file already exists.
func quarantineBrokenConfig(path string, raw []byte) string {
	if path == "" || len(raw) == 0 {
		return ""
	}
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	pattern := filepath.Join(dir, base+".broken-*")
	if matches, err := filepath.Glob(pattern); err == nil && len(matches) > 0 {
		sort.Strings(matches)
		for i := len(matches) - 1; i >= 0; i-- {
			if existing, rerr := os.ReadFile(matches[i]); rerr == nil && bytes.Equal(existing, raw) {
				return matches[i]
			}
		}
	}
	ts := time.Now().Format("20060102-150405")
	qPath := filepath.Join(dir, fmt.Sprintf("%s.broken-%s", base, ts))
	if _, err := os.Stat(qPath); err == nil {
		qPath = filepath.Join(dir, fmt.Sprintf("%s.broken-%s-%d", base, ts, time.Now().UnixNano()))
	}
	if err := os.WriteFile(qPath, raw, 0o600); err != nil {
		return ""
	}
	return qPath
}

func loadAtUnlocked(path string, allowLegacy bool) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if allowLegacy {
				for _, legacyDir := range LegacyConfigDirs() {
					legacyPath := filepath.Join(legacyDir, "config.json")
					if ldata, rerr := os.ReadFile(legacyPath); rerr == nil {
						// Reset slice defaults before Unmarshal so encoding/json allocates fresh elements
						// instead of mutating DefaultLinkPreviewRules() entries in-place.
						cfg.App.LinkPreview.Rules = nil
						clearDefaultsForMigration(&cfg)
						if uerr := json.Unmarshal(ldata, &cfg); uerr != nil {
							qPath := quarantineBrokenConfig(legacyPath, ldata)
							return Default(), &CorruptConfigError{Path: legacyPath, QuarantinePath: qPath, Err: uerr}
						}
						return Normalize(cfg), nil
					}
				}
			}
			return cfg, nil
		}
		return cfg, &CorruptConfigError{Path: path, Err: err}
	}
	cfg.App.LinkPreview.Rules = nil
	clearDefaultsForMigration(&cfg)
	if err := json.Unmarshal(data, &cfg); err != nil {
		qPath := quarantineBrokenConfig(path, data)
		return Default(), &CorruptConfigError{Path: path, QuarantinePath: qPath, Err: err}
	}
	return Normalize(cfg), nil
}

// clearDefaultsForMigration empties defaults whose absence in a stored config.json Normalize must
// see to migrate it. ai.default (the standard AI, 0.10.24) is prefilled by Default(); left in
// place, a config written before it never took the assistant's provider as the standard AI, and
// triage jobs without a provider of their own silently switched from the classifier's provider to
// the OS default backend.
func clearDefaultsForMigration(cfg *Config) {
	cfg.AI.Default = ProviderConfig{}
}

func checkExistingConfigValid(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return &CorruptConfigError{Path: path, Err: err}
	}
	var probe Config
	if uerr := json.Unmarshal(data, &probe); uerr != nil {
		qPath := quarantineBrokenConfig(path, data)
		return &CorruptConfigError{Path: path, QuarantinePath: qPath, Err: uerr}
	}
	return nil
}

func saveAtUnlocked(path string, cfg Config) error {
	if err := checkExistingConfigValid(path); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// LoadAt reads and normalizes the configuration from an explicit path.
// If the file exists but cannot be parsed, a quarantine copy is created and a *CorruptConfigError is returned.
func LoadAt(path string) (Config, error) {
	return loadAtUnlocked(path, false)
}

// SaveAt atomically writes cfg to path under the process + cross-process config lock.
// If path currently holds a corrupt/unreadable config file, SaveAt refuses to overwrite it.
func SaveAt(path string, cfg Config) error {
	return withConfigLock(path, func() error {
		return saveAtUnlocked(path, cfg)
	})
}

// Update atomically loads the default config.json, applies mutate, normalizes, and saves under
// both an in-process mutex and a cross-process file lock. If loading fails (e.g. corrupt JSON),
// Update aborts without writing and preserves the broken file plus a quarantine copy.
func Update(mutate func(*Config) error) (Config, error) {
	path, err := ConfigPath()
	if err != nil {
		return Config{}, err
	}
	return updateAt(path, true, mutate)
}

// UpdateAt atomically loads path, applies mutate, normalizes, and saves under lock.
// Aborts on any load error without overwriting path.
func UpdateAt(path string, mutate func(*Config) error) (Config, error) {
	return updateAt(path, false, mutate)
}

func updateAt(path string, allowLegacy bool, mutate func(*Config) error) (Config, error) {
	var updated Config
	err := withConfigLock(path, func() error {
		cfg, err := loadAtUnlocked(path, allowLegacy)
		if err != nil {
			return err
		}
		if mutate != nil {
			if err := mutate(&cfg); err != nil {
				return err
			}
		}
		cfg = Normalize(cfg)
		if err := saveAtUnlocked(path, cfg); err != nil {
			return err
		}
		updated = cfg
		return nil
	})
	if err != nil {
		return Config{}, err
	}
	return updated, nil
}
