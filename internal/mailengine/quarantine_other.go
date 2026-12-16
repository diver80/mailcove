//go:build !(darwin && !ios) && !windows

package mailengine

// markFileQuarantined is a no-op on platforms without an OS-level download quarantine attribute.
func markFileQuarantined(string) error {
	return nil
}
