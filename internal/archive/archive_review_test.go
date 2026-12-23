package archive

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func reviewReq(root string, i int, folder string) ExportRequest {
	raw := fmt.Sprintf("From: a@b.de\r\nMessage-ID: <m%d@b.de>\r\nSubject: Nr %d\r\n\r\nbody %d\r\n", i, i, i)
	return ExportRequest{
		ArchiveDir: root, AccountID: "acc1", AccountName: "user@example.org", FolderPath: folder,
		DateISO: "2024-05-06T07:08:09Z", Subject: fmt.Sprintf("Nr %d", i), MessageID: fmt.Sprint(i),
		HeaderMessageID: fmt.Sprintf("<m%d@b.de>", i), RawEMLBase64: base64.StdEncoding.EncodeToString([]byte(raw)),
	}
}

func readIndex(t *testing.T, root string) map[string]indexEntry {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, indexFileName))
	if err != nil {
		t.Fatal(err)
	}
	var idx map[string]indexEntry
	if err := json.Unmarshal(data, &idx); err != nil {
		t.Fatal(err)
	}
	return idx
}

// L4: a run reads the index once and writes it in batches (not once per mail), dedups against
// entries not written yet, and leaves every entry in the index after Close.
func TestSessionWritesIndexInBatches(t *testing.T) {
	root := t.TempDir()
	defer func(n int) { indexFlushEvery = n }(indexFlushEvery)
	indexFlushEvery = 50

	s, err := OpenSession(root)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 49; i++ {
		if _, err := s.Export(reviewReq(root, i, "INBOX")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, indexFileName)); !os.IsNotExist(err) {
		t.Fatalf("index written before the batch was full: %v", err)
	}
	// The same mail from another folder is found through the pending entry.
	dup, err := s.Export(reviewReq(root, 3, "Archiv/2024"))
	if err != nil || !dup.SkippedDuplicate || !strings.Contains(dup.RelativePath, "Incoming") {
		t.Fatalf("pending dedup: %+v %v", dup, err)
	}
	for i := 49; i < 120; i++ {
		if _, err := s.Export(reviewReq(root, i, "INBOX")); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(readIndex(t, root)); n != 100 {
		t.Fatalf("index after two batches has %d entries, want 100", n)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if n := len(readIndex(t, root)); n != 120 {
		t.Fatalf("index after Close has %d entries, want 120", n)
	}

	// A second session merges its entries into what is on disk.
	s2, _ := OpenSession(root)
	if _, err := s2.Export(reviewReq(root, 500, "INBOX")); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Export(reviewReq(t.TempDir(), 501, "INBOX")); err == nil {
		t.Fatal("a session must refuse another archive dir")
	}
	if err := s2.Close(); err != nil {
		t.Fatal(err)
	}
	if n := len(readIndex(t, root)); n != 121 {
		t.Fatalf("index after second session has %d entries, want 121", n)
	}
}

// L4: a damaged index is moved aside (kept for the user), never silently replaced; an index
// that cannot be read stops the export instead of being overwritten.
func TestDamagedIndexIsKeptAside(t *testing.T) {
	root := t.TempDir()
	indexPath := filepath.Join(root, indexFileName)
	garbage := []byte(`{"abc": {"relativePath": "x.eml"` /* torn write */)
	if err := os.WriteFile(indexPath, garbage, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Export(reviewReq(root, 1, "INBOX")); err != nil {
		t.Fatal(err)
	}
	aside, _ := filepath.Glob(indexPath + ".corrupt-*")
	if len(aside) != 1 {
		t.Fatalf("damaged index not kept aside: %v", aside)
	}
	if kept, _ := os.ReadFile(aside[0]); string(kept) != string(garbage) {
		t.Fatalf("kept index differs: %q", kept)
	}
	if n := len(readIndex(t, root)); n != 1 {
		t.Fatalf("new index has %d entries", n)
	}

	unreadable := t.TempDir()
	if err := os.Mkdir(filepath.Join(unreadable, indexFileName), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Export(reviewReq(unreadable, 2, "INBOX")); err == nil {
		t.Fatal("an unreadable index must stop the export")
	}
}
