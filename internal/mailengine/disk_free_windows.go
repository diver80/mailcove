package mailengine

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// diskFree returns the bytes this user can still write to the volume of dir.
func diskFree(dir string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &free, nil, nil); err != nil {
		return 0, err
	}
	return free, nil
}

// sameVolume reports whether two directories are on one volume, so that what is written to both
// comes out of the same free space.
func sameVolume(a, b string) bool {
	va, vb := filepath.VolumeName(a), filepath.VolumeName(b)
	return va != "" && strings.EqualFold(va, vb)
}
