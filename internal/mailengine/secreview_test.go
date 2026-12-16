package mailengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSecReviewDownloadFilenameSanitization(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantExt string
	}{
		{"evil.exe.", "evil.exe", ".exe"},
		{"evil.exe. ", "evil.exe", ".exe"},
		{"evil.exe . .", "evil.exe", ".exe"},
		{"../../evil.exe", "evil.exe", ".exe"},
		{`..\..\evil.exe.`, "evil.exe", ".exe"},
		{"evil.exe::$DATA", "evil.exe$DATA", ".exe$DATA"},
		{"CON", "_CON", ""},
		{"con.txt", "_con.txt", ".txt"},
		{"NUL.pdf", "_NUL.pdf", ".pdf"},
		{"COM1", "_COM1", ""},
		{"lpt9.docx", "_lpt9.docx", ".docx"},
		{"evil.exe\u200b", "evil.exe", ".exe"},
		{"evil\u202egpj.exe", "evilgpj.exe", ".exe"},
		{"... . . ", "attachment.bin", ".bin"},
		{"invoice.pdf", "invoice.pdf", ".pdf"},
	}
	for _, tc := range cases {
		got := sanitizeDownloadFilename(tc.in)
		if got != tc.want {
			t.Errorf("sanitizeDownloadFilename(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if ext := filepath.Ext(got); ext != tc.wantExt {
			t.Errorf("filepath.Ext(sanitizeDownloadFilename(%q)) = %q, want %q", tc.in, ext, tc.wantExt)
		}
		if strings.HasSuffix(got, ".") || strings.HasSuffix(got, " ") {
			t.Errorf("sanitizeDownloadFilename(%q) left trailing dot/space: %q", tc.in, got)
		}
		if strings.ContainsAny(got, ":/\\<>\"|?*") {
			t.Errorf("sanitizeDownloadFilename(%q) left forbidden char: %q", tc.in, got)
		}
	}
}

func TestSecReviewMobileAttachmentCacheCleanupAndDecryptedWipe(t *testing.T) {
	cacheDir := t.TempDir()
	decDir := filepath.Join(cacheDir, decryptedAttachmentsSubdir)
	if err := os.MkdirAll(decDir, 0o700); err != nil {
		t.Fatal(err)
	}

	freshReg := filepath.Join(cacheDir, "fresh.pdf")
	staleReg := filepath.Join(cacheDir, "stale.pdf")
	freshDec := filepath.Join(decDir, "secret-fresh.pdf")
	staleDec := filepath.Join(decDir, "secret-stale.pdf")
	for _, p := range []string{freshReg, staleReg, freshDec, staleDec} {
		if err := os.WriteFile(p, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	for _, p := range []string{staleReg, staleDec} {
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}

	// Pre-write cleanup: deletes stale files (>1h) in both dirs, keeps fresh files.
	cleanupAttachmentCacheDir(cacheDir, attachmentCacheMaxAge, false)
	if _, err := os.Stat(staleReg); !os.IsNotExist(err) {
		t.Fatal("stale regular attachment must be removed")
	}
	if _, err := os.Stat(staleDec); !os.IsNotExist(err) {
		t.Fatal("stale decrypted attachment must be removed")
	}
	if _, err := os.Stat(freshReg); err != nil {
		t.Fatalf("fresh regular attachment should remain: %v", err)
	}
	if _, err := os.Stat(freshDec); err != nil {
		t.Fatalf("fresh decrypted attachment should remain until engine start wipe: %v", err)
	}

	// Engine-start cleanup: wipes the entire decrypted subfolder immediately.
	cleanupAttachmentCacheDir(cacheDir, attachmentCacheMaxAge, true)
	if _, err := os.Stat(decDir); !os.IsNotExist(err) {
		t.Fatal("decrypted subfolder must be wiped completely on engine start")
	}
	if _, err := os.Stat(freshReg); err != nil {
		t.Fatalf("fresh regular attachment should still remain: %v", err)
	}
}
