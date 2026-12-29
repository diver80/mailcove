package secretstore

import (
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// A part that cannot be deleted keeps the entry that leads to it, so that a second attempt removes
// the rest of a private key instead of reporting success. No real keychain is asked.
func TestKeychainDeleteCanBeRepeated(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh for an exit code")
	}
	missing := exec.Command("sh", "-c", "exit 44").Run()
	if !keychainMissing(missing) {
		t.Fatalf("exit code 44: %v", missing)
	}
	refused := errors.New("signal: killed")
	items := map[string]string{
		"k": keychainChunkPrefix + "3:" + strings.Repeat("a", 64), "k#0": "b64p:x", "k#1": "b64p:y", "k#2": "b64p:z",
	}
	var stuck string
	locked := false
	run, find := runSecurityCmd, findKeychainRaw
	t.Cleanup(func() { runSecurityCmd, findKeychainRaw = run, find })
	findKeychainRaw = func(_, key string) (string, error) {
		if locked {
			return "", refused
		}
		if v, ok := items[key]; ok {
			return v, nil
		}
		return "", missing
	}
	runSecurityCmd = func(_ string, args ...string) ([]byte, error) {
		key := args[len(args)-1]
		if key == stuck {
			return nil, refused
		}
		if _, ok := items[key]; !ok {
			return nil, missing
		}
		delete(items, key)
		return nil, nil
	}

	k := &keychainStore{service: "test"}
	locked = true
	if err := k.Delete("k"); err == nil || len(items) != 4 {
		t.Fatalf("locked: %v, left %v", err, items)
	}
	locked, stuck = false, "k#1"
	if err := k.Delete("k"); err == nil {
		t.Fatal("reported as deleted although a part is still there")
	}
	stuck = ""
	if err := k.Delete("k"); err != nil || len(items) != 0 {
		t.Fatalf("second attempt: %v, left %v", err, items)
	}
	if err := k.Delete("k"); err != nil {
		t.Fatalf("nothing there: %v", err)
	}
}
