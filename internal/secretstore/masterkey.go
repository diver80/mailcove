package secretstore

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// machineKeyFallback is set while the Linux store seals secrets with the machine+user key
// (no secret-tool, unreadable keyring, or the keyring refused to store a key).
var machineKeyFallback atomic.Bool

// MachineKeyFallbackActive reports whether the secrets file is sealed with the Linux
// machine+user key instead of a random key kept in the system keyring. That key is derived from
// inputs readable on the machine (/etc/machine-id, uid, user name, path), so it only obfuscates:
// anyone with a copy of the home directory and the machine ID can open the secrets. The UI should
// warn while it is true; the next start with a working keyring re-seals under a keyring key.
// It reflects the last time the store chose its sealing key (first secret access).
func MachineKeyFallbackActive() bool { return machineKeyFallback.Load() }

type secretToolLookupResult int

const (
	secretToolFound secretToolLookupResult = iota
	secretToolNotFound
	secretToolUnavailable
)

// secretToolRunner abstracts Linux `secret-tool` operations so keyring resilience can be
// tested deterministically on all platforms without touching a real desktop keyring.
type secretToolRunner interface {
	Lookup(service, account string) (value string, res secretToolLookupResult, err error)
	Store(label, service, account, value string) error
}

// dpapiOps abstracts Windows DPAPI CryptProtectData / CryptUnprotectData for unit tests.
type dpapiOps struct {
	Protect   func(plain []byte) ([]byte, error)
	Unprotect func(cipher []byte) ([]byte, error)
}

func sealedFileExistsNonEmpty(path string) bool {
	if path == "" {
		return false
	}
	raw, err := os.ReadFile(path)
	return err == nil && len(bytes.TrimSpace(raw)) > 0
}

func canDecryptSealedFile(path string, keys [][]byte) bool {
	if path == "" || len(keys) == 0 {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) < len(sealedMagic) || string(raw[:len(sealedMagic)]) != sealedMagic {
		return false
	}
	body := raw[len(sealedMagic):]
	for _, k := range keys {
		g, err := aeadFromKey(k)
		if err != nil {
			continue
		}
		if _, err := openSealedBody(g, body); err == nil {
			return true
		}
	}
	return false
}

func linuxKeyringServices(appName string) []string {
	service := "mailcove-master"
	if s := strings.ToLower(strings.TrimSpace(appName)); s != "" {
		service = s + "-master"
	}
	candidates := []string{service, "postdive-master", "maildiver-master"}
	out := make([]string, 0, len(candidates))
	seen := map[string]bool{}
	for _, svc := range candidates {
		if !seen[svc] {
			seen[svc] = true
			out = append(out, svc)
		}
	}
	return out
}

// newLinuxSecretStoreWithRunner builds the Linux sealed secret store: a random master key kept in
// the desktop keyring through libsecret's secret-tool, with the machine+user key (machineKeys,
// current name first, then legacy app names) as the fallback. "Cannot read" is never "not
// found":
//   - A keyring that cannot be read (locked, no Secret Service, D-Bus error, dismissed prompt)
//     never leads to a new keyring key. Its error is not cached, so the next access retries.
//     Meanwhile the machine key seals only where it hides nothing: no secrets yet, or a secrets
//     file the machine key itself opens.
//   - "Not found" never creates a key while a secrets file exists that no machine key opens
//     (keyrings may answer "not found" while locked).
//   - An invalid keyring entry is never overwritten.
//   - A secrets file one of the machine keys opens is re-sealed under the keyring key, once
//     that key is there.
func newLinuxSecretStoreWithRunner(appName, sealedPath, plainPath string, hasSecretTool bool, runner secretToolRunner, machineKeys func() [][]byte) Store {
	machine := func() [][]byte {
		if machineKeys == nil {
			return nil
		}
		var out [][]byte
		for _, k := range machineKeys() {
			if len(k) == 32 {
				out = append(out, k)
			}
		}
		return out
	}
	fallbacks := func() [][]byte { return machine() }
	// machineSeal returns the machine key when it may seal: no secrets yet, or a secrets file a
	// machine key opens (re-sealed under the current one).
	machineSeal := func(why error) ([]byte, error) {
		keys := machine()
		if len(keys) > 0 && (!sealedFileExistsNonEmpty(sealedPath) || canDecryptSealedFile(sealedPath, keys)) {
			machineKeyFallback.Store(true)
			return keys[0], nil
		}
		return nil, why
	}

	if !hasSecretTool || runner == nil {
		// Without secret-tool only the machine key is there; a secrets file it does not open was
		// sealed with a keyring key, which needs libsecret's secret-tool again.
		return NewSealedFileStoreWithFallbacks(sealedPath, func() ([]byte, error) {
			return machineSeal(fmt.Errorf("%w: secret-tool (libsecret) is not installed, and the secrets were sealed with a keyring key", ErrKeyringUnavailable))
		}, fallbacks, plainPath)
	}

	services := linuxKeyringServices(appName)
	primaryService := services[0]
	return NewSealedFileStoreWithFallbacks(sealedPath, func() ([]byte, error) {
		for _, svc := range services {
			val, res, err := runner.Lookup(svc, "master-key")
			switch res {
			case secretToolFound:
				raw, derr := hex.DecodeString(strings.TrimSpace(val))
				if derr != nil || len(raw) != 32 {
					return nil, fmt.Errorf("%w: system keyring entry %s is invalid (left untouched)", ErrKeyringUnavailable, svc)
				}
				machineKeyFallback.Store(false)
				return raw, nil
			case secretToolNotFound:
				continue
			default:
				return machineSeal(fmt.Errorf("%w: system keyring cannot be read (%v)", ErrKeyringUnavailable, err))
			}
		}

		// No keyring entry under any name. A secrets file that no machine key opens was sealed
		// with a keyring key the keyring does not show now (locked, other collection): never
		// replace that key.
		if sealedFileExistsNonEmpty(sealedPath) && !canDecryptSealedFile(sealedPath, machine()) {
			return nil, fmt.Errorf("%w: master key not found in the system keyring while sealed secrets exist (unlock the keyring and retry)", ErrKeyringUnavailable)
		}
		key := make([]byte, 32)
		if _, rerr := rand.Read(key); rerr != nil {
			return nil, rerr
		}
		if serr := runner.Store("MailCove Master Key", primaryService, "master-key", hex.EncodeToString(key)); serr != nil {
			// As before libsecret was required: the machine key seals until the keyring works.
			return machineSeal(fmt.Errorf("%w: could not store the master key in the system keyring (%v)", ErrKeyringUnavailable, serr))
		}
		machineKeyFallback.Store(false)
		return key, nil
	}, fallbacks, plainPath)
}

// newWindowsSecretStoreWithDPAPI builds the Windows store: a random master key, protected by
// DPAPI for the Windows user in keyPath (master.dpapi), seals the secrets file. An existing key
// file is never overwritten: one DPAPI cannot open, or that holds no valid key, is an error while
// sealed secrets exist (it may be the only way to them); without sealed secrets it is moved aside
// (kept as a backup) before a new key is made. A missing key file with sealed secrets present is
// an error, too, never a new key.
func newWindowsSecretStoreWithDPAPI(keyPath, sealedPath, plainPath string, ops dpapiOps) Store {
	return NewSealedFileStoreWithFallbacks(sealedPath, func() ([]byte, error) {
		name := filepath.Base(keyPath)
		raw, err := os.ReadFile(keyPath)
		switch {
		case err == nil:
			var problem error
			if len(bytes.TrimSpace(raw)) == 0 {
				problem = fmt.Errorf("%s is empty", name)
			} else if plain, derr := ops.Unprotect(raw); derr != nil {
				problem = fmt.Errorf("Windows DPAPI could not decrypt %s (%v)", name, derr)
			} else if k, herr := hex.DecodeString(strings.TrimSpace(string(plain))); herr != nil || len(k) != 32 {
				problem = fmt.Errorf("%s holds no valid master key", name)
			} else {
				return k, nil
			}
			if sealedFileExistsNonEmpty(sealedPath) {
				return nil, fmt.Errorf("%w: %v (left untouched)", ErrKeyringUnavailable, problem)
			}
			// Nothing is sealed with it: keep it aside and make a new key.
			if merr := moveAside(keyPath); merr != nil {
				return nil, fmt.Errorf("%w: %v; could not move it aside (%v)", ErrKeyringUnavailable, problem, merr)
			}
		case !os.IsNotExist(err):
			return nil, fmt.Errorf("%w: could not read %s (%v)", ErrKeyringUnavailable, name, err)
		case sealedFileExistsNonEmpty(sealedPath):
			return nil, fmt.Errorf("%w: %s is missing while sealed secrets exist (no new key is made)", ErrKeyringUnavailable, name)
		}

		key := make([]byte, 32)
		if _, rerr := rand.Read(key); rerr != nil {
			return nil, rerr
		}
		enc, perr := ops.Protect([]byte(hex.EncodeToString(key)))
		if perr != nil {
			return nil, fmt.Errorf("%w: Windows DPAPI could not protect a new master key (%v)", ErrKeyringUnavailable, perr)
		}
		if werr := writeKeyFileNew(keyPath, enc); werr != nil {
			return nil, werr
		}
		return key, nil
	}, nil, plainPath)
}

// moveAside renames path to a backup name next to it that does not exist yet.
func moveAside(path string) error {
	for i := 0; i < 100; i++ {
		bak := fmt.Sprintf("%s.%s.bak", path, time.Now().Format("20060102-150405"))
		if i > 0 {
			bak = fmt.Sprintf("%s.%s-%d.bak", path, time.Now().Format("20060102-150405"), i)
		}
		if _, err := os.Lstat(bak); os.IsNotExist(err) {
			return os.Rename(path, bak)
		}
	}
	return errors.New("no free backup name")
}

// writeKeyFileNew writes data to keyPath, which must not exist: it is written to a temporary file
// first and then linked into place, which fails rather than replace a key file that appeared
// meanwhile (another instance), so a key never overwrites another.
func writeKeyFileNew(keyPath string, data []byte) error {
	dir := filepath.Dir(keyPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".master-key-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmpPath, keyPath); err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("%w: %s was created meanwhile (left untouched, retry)", ErrKeyringUnavailable, filepath.Base(keyPath))
		}
		// File systems without hard links: rename, still only onto a missing file.
		if _, serr := os.Lstat(keyPath); !os.IsNotExist(serr) {
			return fmt.Errorf("%w: %s exists (left untouched)", ErrKeyringUnavailable, filepath.Base(keyPath))
		}
		return os.Rename(tmpPath, keyPath)
	}
	return nil
}
