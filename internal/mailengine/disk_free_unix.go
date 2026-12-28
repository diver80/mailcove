//go:build !windows

package mailengine

import "golang.org/x/sys/unix"

// diskFree returns the bytes this user can still write to the volume of dir.
func diskFree(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// sameVolume reports whether two directories are on one volume, so that what is written to both
// comes out of the same free space.
func sameVolume(a, b string) bool {
	var sa, sb unix.Stat_t
	return unix.Stat(a, &sa) == nil && unix.Stat(b, &sb) == nil && sa.Dev == sb.Dev
}
