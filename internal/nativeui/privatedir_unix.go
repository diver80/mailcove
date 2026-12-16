//go:build unix

package nativeui

import (
	"fmt"
	"os"
	"syscall"
)

// ensurePrivateDir creates dir (if missing) and verifies it is a real directory (not a symlink),
// owned by the current user, with strict 0700 permissions.
func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("private directory %q is not a real directory", dir)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Getuid()) {
		return fmt.Errorf("private directory %q is not owned by current user", dir)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	fi2, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi2.Mode()&os.ModeSymlink != 0 || !fi2.IsDir() || fi2.Mode().Perm() != 0o700 {
		return fmt.Errorf("private directory %q permissions could not be restricted to 0700", dir)
	}
	return nil
}
