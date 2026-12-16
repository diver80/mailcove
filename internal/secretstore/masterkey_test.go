package secretstore

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type fakeSecretTool struct {
	mu          sync.Mutex
	entries     map[string]string // service + "\x00" + account -> value
	locked      bool
	lockErr     error
	storeErr    error
	storeCalls  int
	lookupCalls int
}

func (f *fakeSecretTool) key(service, account string) string {
	return service + "\x00" + account
}

func (f *fakeSecretTool) Lookup(service, account string) (string, secretToolLookupResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookupCalls++
	if f.locked {
		err := f.lockErr
		if err == nil {
			err = errors.New("collection is locked")
		}
		return "", secretToolUnavailable, err
	}
	v, ok := f.entries[f.key(service, account)]
	if !ok {
		return "", secretToolNotFound, nil
	}
	return v, secretToolFound, nil
}

func (f *fakeSecretTool) Store(_, service, account, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.storeCalls++
	if f.storeErr != nil {
		return f.storeErr
	}
	if f.entries == nil {
		f.entries = map[string]string{}
	}
	f.entries[f.key(service, account)] = value
	return nil
}

func TestLinuxSecretStoreLockedKeyringDoesNotOverwriteOrLoseKeys(t *testing.T) {
	dir := t.TempDir()
	sealedPath := filepath.Join(dir, "secrets.seal")
	machineKey := bytes.Repeat([]byte{0x42}, 32)
	runner := &fakeSecretTool{entries: map[string]string{}}

	// 1. Fresh install creates and stores a keyring master key and seals a secret.
	s1 := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, runner, func() [][]byte {
		return [][]byte{machineKey}
	})
	if err := s1.Set("imap:acc1", "super-secret-token"); err != nil {
		t.Fatalf("initial Set failed: %v", err)
	}
	if runner.storeCalls != 1 {
		t.Fatalf("storeCalls = %d, want 1", runner.storeCalls)
	}
	origKey := runner.entries[runner.key("mailcove-master", "master-key")]
	if origKey == "" {
		t.Fatal("expected master-key stored in fake keyring")
	}

	// 2. Restart with keyring locked: Get must fail with ErrKeyringUnavailable and NEVER call Store.
	runner.locked = true
	s2 := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, runner, func() [][]byte {
		return [][]byte{machineKey}
	})
	if _, err := s2.Get("imap:acc1"); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("locked Get error = %v, want ErrKeyringUnavailable", err)
	}
	if runner.storeCalls != 1 {
		t.Fatalf("locked keyring triggered Store (%d calls), would clobber master key!", runner.storeCalls)
	}
	if runner.entries[runner.key("mailcove-master", "master-key")] != origKey {
		t.Fatal("master key in keyring was modified while locked")
	}

	// 3. Unlock keyring: same store instance retries (error was NOT cached) and decrypts!
	runner.locked = false
	got, err := s2.Get("imap:acc1")
	if err != nil || got != "super-secret-token" {
		t.Fatalf("unlocked retry Get = %q, %v; want super-secret-token", got, err)
	}
}

func TestLinuxSecretStoreNotFoundWithExistingSealedFileRefusesNewKey(t *testing.T) {
	dir := t.TempDir()
	sealedPath := filepath.Join(dir, "secrets.seal")
	machineKey := bytes.Repeat([]byte{0x11}, 32)
	runner := &fakeSecretTool{entries: map[string]string{}}

	s1 := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, runner, func() [][]byte {
		return [][]byte{machineKey}
	})
	if err := s1.Set("imap:acc1", "pw1"); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	// Simulate a keyring that reports empty/not-found while locked (no entry visible).
	hiddenRunner := &fakeSecretTool{entries: map[string]string{}}
	s2 := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, hiddenRunner, func() [][]byte {
		return [][]byte{machineKey}
	})
	if _, err := s2.Get("imap:acc1"); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("Get with hidden keyring = %v, want ErrKeyringUnavailable", err)
	}
	if hiddenRunner.storeCalls != 0 {
		t.Fatalf("must not create a replacement key when existing secrets.seal cannot be opened by fallback (storeCalls=%d)", hiddenRunner.storeCalls)
	}
}

func TestLinuxSecretStoreMigratesFromMachineKeyToLibsecret(t *testing.T) {
	dir := t.TempDir()
	sealedPath := filepath.Join(dir, "secrets.seal")
	machineKey := bytes.Repeat([]byte{0x22}, 32)

	// 1. User originally ran without secret-tool (sealed with machine-id key).
	sNoTool := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", false, nil, func() [][]byte {
		return [][]byte{machineKey}
	})
	if err := sNoTool.Set("smtp:acc1", "legacy-pass"); err != nil {
		t.Fatalf("Set without secret-tool failed: %v", err)
	}

	// 2. Later secret-tool / libsecret is installed: creates keyring key, decrypts with machineKey
	// fallback, and atomically re-seals under the new keyring key.
	runner := &fakeSecretTool{entries: map[string]string{}}
	sWithTool := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, runner, func() [][]byte {
		return [][]byte{machineKey}
	})
	got, err := sWithTool.Get("smtp:acc1")
	if err != nil || got != "legacy-pass" {
		t.Fatalf("migrated Get = %q, %v; want legacy-pass", got, err)
	}
	if runner.storeCalls != 1 {
		t.Fatalf("expected 1 keyring Store during migration, got %d", runner.storeCalls)
	}

	// 3. Verify the file on disk is now sealed with the keyring key alone (no machine-key fallback).
	keyringHex := runner.entries[runner.key("mailcove-master", "master-key")]
	keyringRaw, err := hex.DecodeString(keyringHex)
	if err != nil || len(keyringRaw) != 32 {
		t.Fatalf("stored keyring key invalid: len=%d err=%v", len(keyringRaw), err)
	}
	verifyStore := NewSealedFileStore(sealedPath, func() ([]byte, error) { return keyringRaw, nil }, "")
	got2, err := verifyStore.Get("smtp:acc1")
	if err != nil || got2 != "legacy-pass" {
		t.Fatalf("re-sealed store could not be opened by keyring key alone: %q, %v", got2, err)
	}
}

func TestLinuxSecretStoreLegacyServiceKeyAndCorruptEntry(t *testing.T) {
	dir := t.TempDir()
	sealedPath := filepath.Join(dir, "secrets.seal")
	legacyKey := bytes.Repeat([]byte{0x55}, 32)
	runner := &fakeSecretTool{entries: map[string]string{
		"postdive-master\x00master-key": hex.EncodeToString(legacyKey),
	}}
	s := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, runner, nil)
	if err := s.Set("imap:a", "ok"); err != nil {
		t.Fatalf("Set with legacy postdive-master key failed: %v", err)
	}
	if runner.storeCalls != 0 {
		t.Fatalf("should reuse legacy postdive-master key without storing a new one, storeCalls=%d", runner.storeCalls)
	}

	// Corrupt keyring entry must never be overwritten.
	corruptRunner := &fakeSecretTool{entries: map[string]string{
		"mailcove-master\x00master-key": "not-valid-hex",
	}}
	sc := newLinuxSecretStoreWithRunner("MailCove", filepath.Join(dir, "other.seal"), "", true, corruptRunner, nil)
	if err := sc.Set("imap:a", "x"); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("corrupt keyring Set = %v, want ErrKeyringUnavailable", err)
	}
	if corruptRunner.storeCalls != 0 {
		t.Fatalf("corrupt keyring entry must not be overwritten (storeCalls=%d)", corruptRunner.storeCalls)
	}
}

func TestWindowsDPAPISecretStoreNeverOverwritesExistingMasterKey(t *testing.T) {
	dir := t.TempDir()
	sealedPath := filepath.Join(dir, "secrets.seal")
	keyPath := filepath.Join(dir, "master.dpapi")

	failUnprotect := false
	ops := dpapiOps{
		Protect: func(plain []byte) ([]byte, error) {
			return append([]byte("DPAPI:"), plain...), nil
		},
		Unprotect: func(cipher []byte) ([]byte, error) {
			if failUnprotect {
				return nil, errors.New("NTE_BAD_KEY_STATE")
			}
			if !bytes.HasPrefix(cipher, []byte("DPAPI:")) {
				return nil, errors.New("corrupt dpapi blob")
			}
			return bytes.TrimPrefix(cipher, []byte("DPAPI:")), nil
		},
	}

	// 1. Fresh install creates master.dpapi and seals secrets.
	s1 := newWindowsSecretStoreWithDPAPI(keyPath, sealedPath, "", ops)
	if err := s1.Set("imap:win", "win-secret"); err != nil {
		t.Fatalf("initial Windows Set failed: %v", err)
	}
	origKeyBlob, err := os.ReadFile(keyPath)
	if err != nil || len(origKeyBlob) == 0 {
		t.Fatalf("master.dpapi missing: %v", err)
	}

	// 2. DPAPI transiently fails: must return ErrKeyringUnavailable and NEVER overwrite master.dpapi!
	failUnprotect = true
	s2 := newWindowsSecretStoreWithDPAPI(keyPath, sealedPath, "", ops)
	if _, err := s2.Get("imap:win"); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("Get during DPAPI failure = %v, want ErrKeyringUnavailable", err)
	}
	afterBlob, err := os.ReadFile(keyPath)
	if err != nil || !bytes.Equal(origKeyBlob, afterBlob) {
		t.Fatal("master.dpapi was overwritten or altered during DPAPI failure!")
	}

	// 3. DPAPI recovers: retry on the same store succeeds without data loss.
	failUnprotect = false
	got, err := s2.Get("imap:win")
	if err != nil || got != "win-secret" {
		t.Fatalf("retry after DPAPI recovery = %q, %v; want win-secret", got, err)
	}

	// 4. Missing master.dpapi while secrets.seal exists must NOT silently generate a new key.
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	s3 := newWindowsSecretStoreWithDPAPI(keyPath, sealedPath, "", ops)
	if _, err := s3.Get("imap:win"); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("missing master.dpapi with existing secrets.seal = %v, want ErrKeyringUnavailable", err)
	}
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatal("must not create a replacement master.dpapi when secrets.seal already exists")
	}

	// 5. An empty or undecryptable master.dpapi with NO secrets.seal is kept aside as a backup
	// and a new key is made.
	for name, content := range map[string][]byte{"empty": nil, "undecryptable": []byte("garbage")} {
		dir2 := t.TempDir()
		keyPath2 := filepath.Join(dir2, "master.dpapi")
		sealedPath2 := filepath.Join(dir2, "secrets.seal")
		if err := os.WriteFile(keyPath2, content, 0o600); err != nil {
			t.Fatal(err)
		}
		s4 := newWindowsSecretStoreWithDPAPI(keyPath2, sealedPath2, "", ops)
		if err := s4.Set("imap:fresh", "ok"); err != nil {
			t.Fatalf("%s: fresh install with an unusable master.dpapi failed: %v", name, err)
		}
		baks, _ := filepath.Glob(keyPath2 + ".*.bak")
		if len(baks) != 1 {
			t.Fatalf("%s: expected the old key kept aside, got %v", name, baks)
		}
		if old, _ := os.ReadFile(baks[0]); !bytes.Equal(old, content) {
			t.Fatalf("%s: backup holds %q", name, old)
		}
		if got, err := newWindowsSecretStoreWithDPAPI(keyPath2, sealedPath2, "", ops).Get("imap:fresh"); err != nil || got != "ok" {
			t.Fatalf("%s: reopened store = %q, %v", name, got, err)
		}
	}

	// 6. An undecryptable master.dpapi WITH sealed secrets is an error and stays as it is.
	if err := os.WriteFile(keyPath, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newWindowsSecretStoreWithDPAPI(keyPath, sealedPath, "", ops).Get("imap:win"); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("garbage master.dpapi with secrets = %v, want ErrKeyringUnavailable", err)
	}
	if b, _ := os.ReadFile(keyPath); string(b) != "garbage" {
		t.Fatalf("master.dpapi changed to %q", b)
	}
}

func TestWriteKeyFileNewNeverReplaces(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "master.dpapi")
	if err := writeKeyFileNew(keyPath, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := writeKeyFileNew(keyPath, []byte("second")); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("second write = %v, want ErrKeyringUnavailable", err)
	}
	if b, _ := os.ReadFile(keyPath); string(b) != "first" {
		t.Fatalf("key file = %q, want first", b)
	}
	if tmps, _ := filepath.Glob(filepath.Join(filepath.Dir(keyPath), ".master-key-*.tmp")); len(tmps) != 0 {
		t.Fatalf("temporary files left: %v", tmps)
	}
}

// A keyring that cannot be read on a fresh install (no Secret Service, locked) never gets a new
// key: the machine key seals meanwhile, and the secrets move to a keyring key once it works.
func TestLinuxSecretStoreUnreadableKeyringUsesMachineKeyThenMigrates(t *testing.T) {
	dir := t.TempDir()
	sealedPath := filepath.Join(dir, "secrets.seal")
	machineKey := bytes.Repeat([]byte{0x33}, 32)
	machine := func() [][]byte { return [][]byte{machineKey} }
	runner := &fakeSecretTool{locked: true, lockErr: errors.New("Cannot autolaunch D-Bus without X11 $DISPLAY")}

	s1 := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, runner, machine)
	if err := s1.Set("imap:acc1", "pw"); err != nil {
		t.Fatalf("Set with an unreadable keyring and no secrets yet: %v", err)
	}
	if runner.storeCalls != 0 {
		t.Fatalf("unreadable keyring got a Store call (%d)", runner.storeCalls)
	}
	if !canDecryptSealedFile(sealedPath, [][]byte{machineKey}) {
		t.Fatal("secrets should be sealed with the machine key meanwhile")
	}

	runner.locked = false
	s2 := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, runner, machine)
	if got, err := s2.Get("imap:acc1"); err != nil || got != "pw" {
		t.Fatalf("Get after the keyring works = %q, %v", got, err)
	}
	if runner.storeCalls != 1 {
		t.Fatalf("storeCalls = %d, want 1 (keyring key made once readable)", runner.storeCalls)
	}
	if canDecryptSealedFile(sealedPath, [][]byte{machineKey}) {
		t.Fatal("secrets should be re-sealed under the keyring key")
	}

	// The keyring locked again: its secrets cannot be read, and the machine key must not take over.
	runner.locked = true
	s3 := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, runner, machine)
	before, _ := os.ReadFile(sealedPath)
	if err := s3.Set("imap:acc2", "x"); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("Set with locked keyring and keyring-sealed secrets = %v, want ErrKeyringUnavailable", err)
	}
	if after, _ := os.ReadFile(sealedPath); !bytes.Equal(before, after) {
		t.Fatal("secrets file changed while the keyring was locked")
	}
}

// A keyring that refuses to store falls back to the machine key only where nothing is hidden.
func TestLinuxSecretStoreStoreFailureFallsBackToMachineKey(t *testing.T) {
	dir := t.TempDir()
	sealedPath := filepath.Join(dir, "secrets.seal")
	machineKey := bytes.Repeat([]byte{0x44}, 32)
	runner := &fakeSecretTool{storeErr: errors.New("prompt dismissed")}
	s := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, runner, func() [][]byte { return [][]byte{machineKey} })
	if err := s.Set("imap:a", "v"); err != nil {
		t.Fatalf("Set = %v", err)
	}
	if got, err := s.Get("imap:a"); err != nil || got != "v" {
		t.Fatalf("Get = %q, %v", got, err)
	}
}

// Without secret-tool, secrets sealed with a keyring key are reported, never overwritten.
func TestLinuxSecretStoreWithoutSecretToolKeepsKeyringSealedSecrets(t *testing.T) {
	dir := t.TempDir()
	sealedPath := filepath.Join(dir, "secrets.seal")
	machineKey := bytes.Repeat([]byte{0x66}, 32)
	machine := func() [][]byte { return [][]byte{machineKey} }
	runner := &fakeSecretTool{entries: map[string]string{}}
	if err := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, runner, machine).Set("imap:a", "v"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(sealedPath)
	noTool := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", false, nil, machine)
	if _, err := noTool.Get("imap:a"); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("Get without secret-tool = %v, want ErrKeyringUnavailable", err)
	}
	if err := noTool.Set("imap:b", "w"); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("Set without secret-tool = %v, want ErrKeyringUnavailable", err)
	}
	if after, _ := os.ReadFile(sealedPath); !bytes.Equal(before, after) {
		t.Fatal("keyring-sealed secrets changed without secret-tool")
	}
}

func TestFallbackStorePropagatesKeyringError(t *testing.T) {
	primary := &errStore{err: ErrKeyringUnavailable}
	legacy := NewMemoryStore()
	fb := &fallbackStore{primary: primary, legacies: []Store{legacy}}
	if _, err := fb.Get("missing"); !errors.Is(err, ErrKeyringUnavailable) {
		t.Fatalf("fallbackStore.Get error = %v, want ErrKeyringUnavailable", err)
	}
	_ = legacy.Set("found-in-legacy", "val")
	if v, err := fb.Get("found-in-legacy"); err != nil || v != "val" {
		t.Fatalf("fallbackStore.Get legacy = %q, %v", v, err)
	}
}

type errStore struct{ err error }

func (e *errStore) Get(string) (string, error) { return "", e.err }
func (e *errStore) Set(string, string) error   { return e.err }
func (e *errStore) Delete(string) error        { return e.err }
