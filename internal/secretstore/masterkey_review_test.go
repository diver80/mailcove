package secretstore

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
)

// The UI can only warn about the obfuscation-only Linux machine key if the store says when it
// seals with it; a working keyring clears the signal again (after re-sealing).
func TestReviewMachineKeyFallbackSignal(t *testing.T) {
	t.Cleanup(func() { machineKeyFallback.Store(false) })
	dir := t.TempDir()
	sealedPath := filepath.Join(dir, "secrets.seal")
	machineKey := bytes.Repeat([]byte{0x77}, 32)
	machine := func() [][]byte { return [][]byte{machineKey} }

	machineKeyFallback.Store(false)
	if err := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", false, nil, machine).Set("imap:a", "v"); err != nil {
		t.Fatal(err)
	}
	if !MachineKeyFallbackActive() {
		t.Fatal("sealing without secret-tool must report the machine-key fallback")
	}

	runner := &fakeSecretTool{locked: true, lockErr: errors.New("locked")}
	s := newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, runner, machine)
	if got, err := s.Get("imap:a"); err != nil || got != "v" {
		t.Fatalf("Get with locked keyring = %q, %v", got, err)
	}
	if !MachineKeyFallbackActive() {
		t.Fatal("unreadable keyring keeps the machine-key fallback active")
	}

	runner.locked = false
	s = newLinuxSecretStoreWithRunner("MailCove", sealedPath, "", true, runner, machine)
	if got, err := s.Get("imap:a"); err != nil || got != "v" {
		t.Fatalf("Get after the keyring works = %q, %v", got, err)
	}
	if MachineKeyFallbackActive() {
		t.Fatal("a keyring key must clear the machine-key fallback signal")
	}
	if canDecryptSealedFile(sealedPath, [][]byte{machineKey}) {
		t.Fatal("secrets must be re-sealed under the keyring key")
	}
}
