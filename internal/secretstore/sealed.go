package secretstore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
)

// defaultOverride replaces what Default returns (SetDefault).
var defaultOverride atomic.Pointer[Store]

// SetDefault makes Default return s: the app sets it where the platform keeps secrets its own
// way, as on Android.
func SetDefault(s Store) { defaultOverride.Store(&s) }

// sealedMagic starts a sealed file, so a plain one is told apart.
const sealedMagic = "MDSEAL1\n"

// ErrKeyringUnavailable is returned when the OS keyring / master key cannot be accessed
// (e.g. locked GNOME Keyring/KWallet, Secret Service not running, or Windows DPAPI failure).
// Callers may retry once the user unlocks their session keyring; MailCove must never silently
// generate a replacement key when this occurs.
var ErrKeyringUnavailable = errors.New("system keyring or master key unavailable")

// NewSealedFileStore keeps the secrets in a file at path encrypted with AES-256-GCM. The 32-byte
// key comes from key, called once when first needed – on Android a key kept by the system's
// keystore, so that the file alone (a backup, a copy) reveals nothing. A plain secrets file at
// plainPath, as earlier versions wrote, is taken over and removed.
func NewSealedFileStore(path string, key func() ([]byte, error), plainPath string) Store {
	return NewSealedFileStoreWithFallbacks(path, key, nil, plainPath)
}

func aeadFromKey(k []byte) (cipher.AEAD, error) {
	if len(k) != 32 {
		return nil, errors.New("secret key: need 32 bytes")
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func openSealedBody(g cipher.AEAD, body []byte) ([]byte, error) {
	if len(body) < g.NonceSize() {
		return nil, errors.New("secrets file is damaged")
	}
	return g.Open(nil, body[:g.NonceSize()], body[g.NonceSize():], []byte(sealedMagic))
}

// NewSealedFileStoreWithFallbacks works like NewSealedFileStore, additionally trying fallbackKeys
// when primaryKey cannot decrypt an existing sealed file (for example when migrating a Linux
// machine-key sealed store to libsecret, or reading legacy app-name keys). Once a fallback key
// decrypts the store and primaryKey is available, the file is atomically re-sealed under primaryKey.
// Transient errors from primaryKey are NOT cached so callers can retry after unlocking the keyring.
func NewSealedFileStoreWithFallbacks(path string, primaryKey func() ([]byte, error), fallbackKeys func() [][]byte, plainPath string) Store {
	var (
		keyMu       sync.Mutex
		primaryAEAD cipher.AEAD
	)
	getPrimaryAEAD := func() (cipher.AEAD, error) {
		keyMu.Lock()
		defer keyMu.Unlock()
		if primaryAEAD != nil {
			return primaryAEAD, nil
		}
		if primaryKey == nil {
			return nil, errors.New("secret key: provider not configured")
		}
		k, err := primaryKey()
		if err != nil {
			return nil, fmt.Errorf("secret key: %w", err)
		}
		g, err := aeadFromKey(k)
		if err != nil {
			return nil, err
		}
		primaryAEAD = g
		return primaryAEAD, nil
	}
	fs := &FileStore{path: path}
	fs.seal = func(plain []byte) ([]byte, error) {
		g, err := getPrimaryAEAD()
		if err != nil {
			return nil, err
		}
		nonce := make([]byte, g.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			return nil, err
		}
		out := append([]byte(sealedMagic), nonce...)
		return g.Seal(out, nonce, plain, []byte(sealedMagic)), nil
	}
	fs.unseal = func(data []byte) ([]byte, error) {
		if len(data) < len(sealedMagic) || string(data[:len(sealedMagic)]) != sealedMagic {
			return nil, errors.New("secrets file is not sealed")
		}
		body := data[len(sealedMagic):]
		g, primaryErr := getPrimaryAEAD()
		if primaryErr == nil {
			if len(body) < g.NonceSize() {
				return nil, errors.New("secrets file is damaged")
			}
			if plain, err := openSealedBody(g, body); err == nil {
				return plain, nil
			}
		}
		if fallbackKeys != nil {
			for _, fk := range fallbackKeys() {
				fg, err := aeadFromKey(fk)
				if err != nil {
					continue
				}
				if plain, err := openSealedBody(fg, body); err == nil {
					if g != nil {
						// Primary key is healthy: re-seal under the primary key after JSON verification.
						fs.needsReseal = true
					}
					return plain, nil
				}
			}
		}
		if primaryErr != nil {
			return nil, primaryErr
		}
		return nil, errors.New("secrets file cannot be decrypted (key lost or file damaged)")
	}
	if plainPath != "" && plainPath != path {
		migratePlain(fs, plainPath)
	}
	return fs
}

// migratePlain copies the secrets of a plain file into the sealed store and removes the plain
// file once they are stored.
func migratePlain(sealed *FileStore, plainPath string) {
	if _, err := os.Stat(plainPath); err != nil {
		return
	}
	plain := NewFileStore(plainPath)
	plain.mu.Lock()
	m, err := plain.loadLocked()
	plain.mu.Unlock()
	if err != nil || len(m) == 0 {
		return
	}
	sealed.mu.Lock()
	cur, err := sealed.loadLocked()
	if err == nil {
		for k, v := range m {
			if _, ok := cur[k]; !ok {
				cur[k] = v
			}
		}
		err = sealed.saveLocked(cur)
	}
	sealed.mu.Unlock()
	if err == nil {
		_ = os.Remove(plainPath)
	}
}
