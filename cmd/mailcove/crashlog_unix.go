//go:build !windows

package main

import "syscall"

// sameUserProcessAlive reports whether a non-init process owned by the current user is alive.
func sameUserProcessAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}
