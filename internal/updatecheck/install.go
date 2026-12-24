package updatecheck

import (
	"os"
	"path/filepath"
	"strings"
)

// InstallKind says how this copy of MailCove was installed, which decides how an update is
// offered: a download link, or a hint to update through the package manager.
type InstallKind int

const (
	// InstallDirect: downloaded from the GitHub release (app bundle, .exe, tarball, …).
	InstallDirect InstallKind = iota
	// InstallHomebrew: Homebrew formula (Cellar) or cask (Caskroom/mailcove present).
	InstallHomebrew
	// InstallPackageManager: a system package (AUR, .deb/.rpm, Nix, Snap, Flatpak).
	InstallPackageManager
	// InstallAndroid: the Android app; updates come from the release page / store.
	InstallAndroid
)

// homebrewPrefixes are the standard Homebrew installation roots.
var homebrewPrefixes = []string{"/opt/homebrew/", "/usr/local/Cellar/", "/usr/local/Caskroom/", "/home/linuxbrew/.linuxbrew/"}

// caskDirs hold the Homebrew cask's receipt when MailCove was installed with
// `brew install --cask`: the app itself is copied to /Applications, so its path alone does not
// tell.
var caskDirs = []string{"/opt/homebrew/Caskroom/mailcove", "/usr/local/Caskroom/mailcove"}

// systemPackageDirs are where distribution packages put the binary (never a user download).
var systemPackageDirs = []string{"/usr/bin/", "/usr/sbin/", "/usr/lib/", "/usr/share/", "/nix/store/", "/snap/", "/var/lib/flatpak/", "/app/"}

// DetectInstall classifies the executable at exe (resolved symlinks preferred) for goos.
// exists reports whether a path exists (nil: os.Stat); it is only used for the cask receipt.
func DetectInstall(goos, exe string, exists func(string) bool) InstallKind {
	if goos == "android" || goos == "ios" {
		return InstallAndroid
	}
	if exists == nil {
		exists = func(p string) bool { _, err := os.Stat(p); return err == nil }
	}
	p := filepath.ToSlash(strings.TrimSpace(exe))
	if p == "" {
		return InstallDirect
	}
	low := strings.ToLower(p)
	if strings.Contains(low, "/cellar/") || strings.Contains(low, "/caskroom/") || strings.Contains(low, "/linuxbrew/") {
		return InstallHomebrew
	}
	for _, pre := range homebrewPrefixes {
		if strings.HasPrefix(p, pre) {
			return InstallHomebrew
		}
	}
	switch goos {
	case "darwin":
		if strings.Contains(p, "/Applications/MailCove.app/") {
			for _, d := range caskDirs {
				if exists(d) {
					return InstallHomebrew
				}
			}
		}
	case "linux", "freebsd", "openbsd", "netbsd":
		for _, d := range systemPackageDirs {
			if strings.HasPrefix(p, d) {
				return InstallPackageManager
			}
		}
	}
	return InstallDirect
}

// CurrentInstall classifies the running executable.
func CurrentInstall(goos string) InstallKind {
	exe, err := os.Executable()
	if err != nil {
		return InstallDirect
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return DetectInstall(goos, exe, nil)
}
