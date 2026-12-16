//go:build darwin && !ios

package mailengine

import (
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSecReviewDarwinQuarantineXattr(t *testing.T) {
	dir := t.TempDir()
	path, err := writeBytesToDir(dir, "invoice.pdf", []byte("%PDF-1.4"))
	if err != nil {
		t.Fatalf("writeBytesToDir: %v", err)
	}
	buf := make([]byte, 256)
	n, err := unix.Getxattr(path, "com.apple.quarantine", buf)
	if err != nil {
		t.Fatalf("expected com.apple.quarantine xattr on downloaded file: %v", err)
	}
	val := string(buf[:n])
	if !strings.HasPrefix(val, "0081;") || !strings.Contains(val, ";MailCove;") {
		t.Fatalf("unexpected com.apple.quarantine value: %q", val)
	}
}
