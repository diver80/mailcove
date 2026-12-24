package diagnostics

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// CrashLogHasCrash reports whether a per-run crash log (cmd/mailcove/crashlog.go) holds more
// than its one-line header, i.e. the runtime wrote a fatal panic into it.
func CrashLogHasCrash(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	_, rest, _ := bytes.Cut(b, []byte("\n"))
	return len(bytes.TrimSpace(rest)) > 0
}

// NewestCrashLog returns the newest crash-*.log in dir that holds a crash, skipping exclude
// (the current run's own log). Names start with a sortable timestamp.
func NewestCrashLog(dir, exclude string) string {
	if dir == "" {
		return ""
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "crash-*.log"))
	sort.Strings(matches)
	for i := len(matches) - 1; i >= 0; i-- {
		p := matches[i]
		if exclude != "" && filepath.Clean(p) == filepath.Clean(exclude) {
			continue
		}
		if CrashLogHasCrash(p) {
			return p
		}
	}
	return ""
}

// readHead returns at most max bytes from the start of path (the panic message and the
// crashing goroutine come first) and the file's full size.
func readHead(path string, max int) (string, int64) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0
	}
	defer f.Close()
	var size int64
	if st, err := f.Stat(); err == nil {
		size = st.Size()
	}
	buf := make([]byte, max)
	n, _ := io.ReadFull(f, buf)
	return string(buf[:n]), size
}
