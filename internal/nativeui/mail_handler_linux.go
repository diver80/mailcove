//go:build linux && !android

package nativeui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

func systemMailHandler() mailHandler {
	return mailHandler{state: linuxMailHandlerState, use: linuxUseAsMailHandler}
}

// linuxUseAsMailHandler writes a desktop entry for this program and makes it the user's default
// (mimeapps.list), as `xdg-mime default` does.
func linuxUseAsMailHandler() error { return mygo.App.RegisterURLScheme("mailto") }

func linuxMailHandlerState() mailHandlerState {
	st := mailHandlerState{Supported: true}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "xdg-mime", "query", "default", "x-scheme-handler/mailto").Output()
	if err != nil { // no xdg-utils: what the user's own list says
		st.Default = mygo.App.IsURLSchemeRegistered("mailto")
		return st
	}
	entry, _, _ := strings.Cut(strings.TrimSpace(string(out)), ";")
	st.Default = isMailCoveDesktopEntry(entry)
	st.Current = desktopEntryName(linuxDataDirs(), entry)
	return st
}

func linuxDataDirs() []string {
	home := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(home) {
		h, _ := os.UserHomeDir()
		home = filepath.Join(h, ".local", "share")
	}
	sys := os.Getenv("XDG_DATA_DIRS")
	if sys == "" {
		sys = "/usr/local/share:/usr/share"
	}
	return append([]string{home}, filepath.SplitList(sys)...)
}
