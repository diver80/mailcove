package jobs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

// swappedRawHost answers host.archive.raw for one store ID with a different mail, as after a
// UIDVALIDITY reset + resync that reused account::folder::uid.
type swappedRawHost struct {
	*fakeTB
	swapID string
}

func (h swappedRawHost) CallHost(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if method == "host.archive.raw" {
		raw, _ := json.Marshal(params)
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		if p["messageId"] == h.swapID {
			eml := "From: x@y.de\r\nSubject: Anderer Inhalt\r\nMessage-ID:\r\n <other@x>\r\n\r\nNie exportiert\r\n"
			return json.Marshal(rawMessage{MessageID: h.swapID, Base64: base64.StdEncoding.EncodeToString([]byte(eml)), ByteLength: int64(len(eml))})
		}
	}
	return h.fakeTB.CallHost(ctx, method, params)
}

// L3: export & delete backs up and deletes only the mail that was found: a store ID that now
// holds another mail (different Message-ID) is neither exported nor deleted.
func TestArchiveSkipsMailWhoseMessageIDChanged(t *testing.T) {
	cfg := triageConfig()
	cfg.Mailbox.ReadOnly = false
	cfg.Mailbox.ArchiveDir = filepath.Join(t.TempDir(), "Archiv")
	tb := &fakeTB{cands: []ArchiveCandidate{
		{MessageID: "11", HeaderMessageID: "<old1@x>", AccountID: "acc1", AccountName: "Work", FolderPath: "INBOX", Subject: "Alte Rechnung", Date: "2024-02-03T10:00:00Z", Size: 120},
		{MessageID: "12", HeaderMessageID: "old2@x", AccountID: "acc1", AccountName: "Work", FolderPath: "INBOX", Subject: "Altes Angebot", Date: "2024-03-04T10:00:00Z", Size: 80},
	}}
	host := swappedRawHost{fakeTB: tb, swapID: "12"}
	r := New(context.Background(), host, &events{}, triage.NewStoreAt(t.TempDir()), func() (config.Config, error) { return cfg, nil })
	rep, err := r.RunArchive(context.Background(), "run-swap", ArchiveRequest{AccountID: "acc1", Mode: ModeExportAndDelete})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Exported != 1 || rep.Deleted != 1 || len(rep.Failed) != 1 || !strings.Contains(rep.Failed[0].Error, "message_changed") {
		t.Fatalf("report = %+v", rep)
	}
	if n := tb.called("host.archive.finish"); n != 1 {
		t.Fatalf("finish calls = %d, want 1 (only the unchanged mail)", n)
	}
	for _, p := range tb.params {
		if p["messageId"] == "12" && p["action"] == "delete" {
			t.Fatal("the changed mail was deleted")
		}
	}
	var emls int
	_ = filepath.Walk(cfg.Mailbox.ArchiveDir, func(path string, info os.FileInfo, err error) error {
		if err == nil && strings.HasSuffix(path, ".eml") {
			emls++
			if b, _ := os.ReadFile(path); strings.Contains(string(b), "Nie exportiert") {
				t.Errorf("the changed mail was backed up: %s", path)
			}
		}
		return nil
	})
	if emls != 1 {
		t.Fatalf("%d backups, want 1", emls)
	}
}

func TestCheckRawMessageID(t *testing.T) {
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	if err := checkRawMessageID(enc("Message-ID: <a@b>\r\n\r\nx"), "a@b"); err != nil {
		t.Fatal(err)
	}
	if err := checkRawMessageID(enc("Message-Id:\r\n <a@b>\r\nSubject: s\r\n\r\nx"), "<a@b>"); err != nil {
		t.Fatalf("folded header: %v", err)
	}
	if err := checkRawMessageID(enc("Subject: none\r\n\r\nx"), "a@b"); err == nil || !strings.HasPrefix(err.Error(), "message_changed") {
		t.Fatalf("missing header: %v", err)
	}
	if err := checkRawMessageID(enc("Subject: none\r\n\r\nx"), ""); err != nil {
		t.Fatalf("no expected ID: %v", err)
	}
}
