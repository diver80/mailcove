//go:build windows

package mailengine

import "os"

// markFileQuarantined writes the Windows Mark-of-the-Web (Zone.Identifier ADS, ZoneId=3 = Internet)
// so Windows SmartScreen and Office Protected View treat downloaded attachments as untrusted.
func markFileQuarantined(path string) error {
	return os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o600)
}
