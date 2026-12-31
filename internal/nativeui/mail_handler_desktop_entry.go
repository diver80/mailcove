package nativeui

import (
	"os"
	"path/filepath"
	"strings"
)

// isMailCoveDesktopEntry reports whether a Linux desktop entry is MailCove's: the one of a package
// (mailcove.desktop) or the one written for the default mail app.
func isMailCoveDesktopEntry(entry string) bool {
	base := strings.ToLower(strings.TrimSuffix(entry, ".desktop"))
	base = strings.TrimSuffix(base, ".url-handler")
	return base == "mailcove" || base == mailHandlerID
}

// desktopEntryName returns the name an app's desktop entry shows, else the entry's own name.
func desktopEntryName(dataDirs []string, entry string) string {
	if entry == "" || strings.ContainsAny(entry, `/\`) {
		return ""
	}
	for _, dir := range dataDirs {
		data, err := os.ReadFile(filepath.Join(dir, "applications", entry))
		if err != nil {
			continue
		}
		group := ""
		for line := range strings.SplitSeq(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") {
				group = line
			}
			if name, ok := strings.CutPrefix(line, "Name="); ok && group == "[Desktop Entry]" && name != "" {
				return name
			}
		}
	}
	return strings.TrimSuffix(entry, ".desktop")
}
