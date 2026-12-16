//go:build !unix

package ai

import (
	"fmt"
	"os"
)

// ensurePrivateSandboxDir creates dir (if missing) and verifies it is a real directory (not a symlink).
func ensurePrivateSandboxDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("sandbox directory %q is not a real directory", dir)
	}
	return nil
}
