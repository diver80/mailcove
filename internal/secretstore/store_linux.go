//go:build linux && !android

package secretstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"
)

// newPlatformSecretStore stores secrets encrypted with AES-256-GCM on Linux. When the desktop
// session provides libsecret (secret-tool), a random 32-byte master key is kept in GNOME Keyring /
// KWallet; otherwise a machine+user-bound AES-256 key wraps the secrets file so plaintext JSON
// never sits unencrypted on disk.
func newPlatformSecretStore(appName, sealedPath, plainPath string) Store {
	_, err := exec.LookPath("secret-tool")
	hasSecretTool := err == nil
	return newLinuxSecretStoreWithRunner(
		appName,
		sealedPath,
		plainPath,
		hasSecretTool,
		execSecretToolRunner{},
		func() [][]byte { return linuxCandidateMachineKeys(appName, sealedPath) },
	)
}

type execSecretToolRunner struct{}

// secretToolTimeout bounds a secret-tool call: long enough to type the keyring's password into
// an unlock prompt, short enough that a hung Secret Service does not block secrets forever.
const secretToolTimeout = 2 * time.Minute

func (execSecretToolRunner) Lookup(service, account string) (string, secretToolLookupResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), secretToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "secret-tool", "lookup", "service", service, "account", account)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", secretToolUnavailable, fmt.Errorf("secret-tool lookup: %w", ctx.Err())
	}
	if err == nil {
		val := strings.TrimSpace(stdout.String())
		if val == "" {
			return "", secretToolNotFound, nil
		}
		return val, secretToolFound, nil
	}
	errMsg := strings.TrimSpace(stderr.String())
	var exitErr *exec.ExitError
	// secret-tool exits with code 1 and empty stderr when the requested item simply does not exist.
	// Any stderr output (e.g. D-Bus unavailable, locked collection, dismissed prompt) or other exit
	// code indicates an unavailable keyring and MUST NOT be treated as "not found".
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && errMsg == "" && strings.TrimSpace(stdout.String()) == "" {
		return "", secretToolNotFound, nil
	}
	if errMsg != "" {
		return "", secretToolUnavailable, fmt.Errorf("secret-tool lookup: %s", errMsg)
	}
	return "", secretToolUnavailable, fmt.Errorf("secret-tool lookup: %w", err)
}

func (execSecretToolRunner) Store(label, service, account, value string) error {
	ctx, cancel := context.WithTimeout(context.Background(), secretToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "secret-tool", "store", "--label="+label, "service", service, "account", account)
	cmd.Stdin = strings.NewReader(value)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("secret-tool store: %s", msg)
		}
		return fmt.Errorf("secret-tool store: %w", err)
	}
	return nil
}

func linuxCandidateMachineKeys(appName, sealedPath string) [][]byte {
	names := []string{appName, "MailCove", "PostDive", "MailDiver"}
	var keys [][]byte
	seen := map[string]bool{}
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			continue
		}
		k := deriveLinuxMachineKey(name, sealedPath)
		ks := string(k)
		if !seen[ks] {
			seen[ks] = true
			keys = append(keys, k)
		}
	}
	return keys
}

func deriveLinuxMachineKey(appName, sealedPath string) []byte {
	mid, _ := os.ReadFile("/etc/machine-id")
	if len(mid) == 0 {
		mid, _ = os.ReadFile("/var/lib/dbus/machine-id")
	}
	uid := fmt.Sprintf("%d", os.Getuid())
	uname := ""
	if u, err := user.Current(); err == nil {
		uname = u.Username
	}
	prefix := "mailcove-linux-seal|"
	switch strings.ToLower(strings.TrimSpace(appName)) {
	case "postdive":
		prefix = "postdive-linux-seal|"
	case "maildiver":
		prefix = "maildiver-linux-seal|"
	}
	sum := sha256.Sum256([]byte(prefix + appName + "|" + string(mid) + "|" + uid + "|" + uname + "|" + filepath.Dir(sealedPath)))
	return sum[:]
}
