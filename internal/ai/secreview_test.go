package ai

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSecReviewCLISandboxPermissionsAndSymlinkRejection(t *testing.T) {
	dir := cliWorkDir()
	if dir == "" {
		t.Fatal("cliWorkDir returned empty path")
	}
	if dir == "/tmp" || dir == "/tmp/mailcove-cli-sandbox" {
		t.Fatalf("cliWorkDir must never trust shared /tmp path: %q", dir)
	}
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("cliWorkDir %q is not a real directory: %v", dir, err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700 {
		t.Fatalf("cliWorkDir %q mode = %o, want 0700", dir, fi.Mode().Perm())
	}

	// ensurePrivateSandboxDir must reject a symlink.
	if runtime.GOOS != "windows" {
		tmp := t.TempDir()
		realDir := filepath.Join(tmp, "real")
		if err := os.MkdirAll(realDir, 0o700); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(tmp, "link")
		if err := os.Symlink(realDir, link); err != nil {
			t.Fatal(err)
		}
		if err := ensurePrivateSandboxDir(link); err == nil {
			t.Fatal("ensurePrivateSandboxDir must reject symlink")
		}
	}
}

func TestSecReviewSanitizedCLIEnvPrependsPathsForNodeShebang(t *testing.T) {
	// launchd's minimal PATH; joined with the OS list separator (";" on Windows).
	t.Setenv("PATH", strings.Join([]string{"/usr/bin", "/bin"}, string(os.PathListSeparator)))
	customDir := filepath.Join(t.TempDir(), "nvm-bin")
	bin := filepath.Join(customDir, "claude")

	env := sanitizedCLIEnvFor(bin)
	var gotPath string
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && isPathEnvKey(k) {
			gotPath = v
			break
		}
	}
	if gotPath == "" {
		t.Fatal("expected PATH in sanitizedCLIEnvFor")
	}
	parts := filepath.SplitList(gotPath)
	if len(parts) < 2 || parts[0] != customDir {
		t.Fatalf("expected CLI binary dir %q prepended first in PATH, got %v", customDir, parts)
	}
	if runtime.GOOS != "windows" {
		foundHomebrew := false
		foundUsrLocal := false
		for _, p := range parts {
			if p == "/opt/homebrew/bin" {
				foundHomebrew = true
			}
			if p == "/usr/local/bin" {
				foundUsrLocal = true
			}
		}
		if !foundHomebrew || !foundUsrLocal {
			t.Fatalf("expected Homebrew and /usr/local/bin in PATH, got %v", parts)
		}
	}
	// Verify launchd PATH entries are preserved after prepended dirs.
	if parts[len(parts)-1] != "/bin" {
		t.Fatalf("expected existing PATH entries preserved at tail, got %v", parts)
	}

	// End-to-end on Unix: a CLI using `#!/usr/bin/env fake-node` in customDir succeeds even
	// when the parent process only has launchd's minimal PATH=/usr/bin:/bin.
	if runtime.GOOS != "windows" {
		if err := os.MkdirAll(customDir, 0o755); err != nil {
			t.Fatal(err)
		}
		fakeNode := filepath.Join(customDir, "fake-node")
		if err := os.WriteFile(fakeNode, []byte("#!/bin/sh\necho 'node-ok'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		fakeCLI := filepath.Join(customDir, "fake-cli")
		if err := os.WriteFile(fakeCLI, []byte("#!/usr/bin/env fake-node\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		c := NewCLICompleter("fake", fakeCLI, "", func(prompt, _ string) []string { return nil })
		out, err := c.Complete(context.Background(), "sys", "hello", false)
		if err != nil {
			t.Fatalf("CLICompleter with #!/usr/bin/env script failed: %v", err)
		}
		if out != "node-ok" {
			t.Fatalf("unexpected CLI output: %q", out)
		}
	}
}
