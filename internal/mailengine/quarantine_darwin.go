//go:build darwin && !ios

package mailengine

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// markFileQuarantined attaches the standard macOS com.apple.quarantine extended attribute
// so Gatekeeper and LaunchServices treat downloaded mail attachments as untrusted internet files.
func markFileQuarantined(path string) error {
	// 0081 = kLSQuarantineFlagsDownload (quarantined + downloaded from internet).
	val := fmt.Sprintf("0081;%x;MailCove;", time.Now().Unix())
	return unix.Setxattr(path, "com.apple.quarantine", []byte(val), 0)
}
