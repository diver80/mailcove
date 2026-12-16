package mailengine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/events"
	"github.com/diver80/mailcove/internal/secretstore"
	"github.com/diver80/mailcove/internal/triage"
)

// Finding 1: An unparseable config.json must be quarantined and never overwritten by Engine saves.
func TestCorruptConfigNotOverwrittenByEngine(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)

	cfg := config.Default()
	cfg.Direct.Accounts = []config.DirectAccount{{
		ID:       "acc-1",
		Name:     "Work",
		Email:    "me@example.org",
		IMAPHost: "imap.example.org",
		Enabled:  true,
	}}
	cfg.Mailbox.ReadOnly = false
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	p, err := config.ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// Hand edit with trailing comma.
	broken := strings.Replace(string(raw), `"readOnly": false`, `"readOnly": true,`, 1)
	if err := os.WriteFile(p, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}

	eng, err := New(Options{
		DBPath:       filepath.Join(dir, "c.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: config.Load,
		ConfigSaver:  config.Save,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	if err := eng.DisconnectGoogleCal(context.Background()); !errors.Is(err, config.ErrConfigCorrupt) {
		t.Fatalf("DisconnectGoogleCal err = %v, want ErrConfigCorrupt", err)
	}
	if _, err := eng.SaveAccount(context.Background(), config.DirectAccount{
		Name: "Other", Email: "other@example.org", IMAPHost: "imap.other.org",
	}, "pw"); !errors.Is(err, config.ErrConfigCorrupt) {
		t.Fatalf("SaveAccount err = %v, want ErrConfigCorrupt", err)
	}

	// Broken file must still be intact on disk (not replaced with Default()), and quarantined.
	if _, err := config.Load(); !errors.Is(err, config.ErrConfigCorrupt) {
		t.Fatalf("config.Load after engine calls = %v, want ErrConfigCorrupt", err)
	}
	still, _ := os.ReadFile(p)
	if string(still) != broken {
		t.Fatalf("broken config.json was overwritten!")
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(p), "config.json.broken-*"))
	if len(matches) == 0 {
		t.Fatal("expected quarantine copy config.json.broken-*")
	}
}

// Finding 3: Context cancellation right as SMTP accepts the message must not leave the outbox
// row queued and cause a second delivery on the next flush.
func TestOutboxNoResendAfterCancelRightAt250OK(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var dataCount int
	var mu sync.Mutex
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = c.Write([]byte("220 x ESMTP\r\n"))
				buf := make([]byte, 64*1024)
				in := false
				var sb strings.Builder
				for {
					n, err := c.Read(buf)
					if err != nil {
						return
					}
					s := string(buf[:n])
					if in {
						sb.WriteString(s)
						if strings.Contains(sb.String(), "\r\n.\r\n") {
							in = false
							mu.Lock()
							dataCount++
							mu.Unlock()
							cancel() // app quits right as server accepts the mail
							_, _ = c.Write([]byte("250 OK\r\n"))
						}
						continue
					}
					for _, line := range strings.Split(strings.TrimSpace(s), "\r\n") {
						u := strings.ToUpper(line)
						switch {
						case strings.HasPrefix(u, "EHLO"), strings.HasPrefix(u, "HELO"):
							_, _ = c.Write([]byte("250-x\r\n250 AUTH PLAIN\r\n"))
						case strings.HasPrefix(u, "AUTH"):
							_, _ = c.Write([]byte("235 ok\r\n"))
						case strings.HasPrefix(u, "DATA"):
							in = true
							_, _ = c.Write([]byte("354 go\r\n"))
						case strings.HasPrefix(u, "QUIT"):
							_, _ = c.Write([]byte("221 bye\r\n"))
							return
						default:
							_, _ = c.Write([]byte("250 OK\r\n"))
						}
					}
				}
			}(c)
		}
	}()

	host, portS, _ := net.SplitHostPort(ln.Addr().String())
	var port int
	_, _ = fmt.Sscanf(portS, "%d", &port)
	imapAddr, _, stopIMAP := startTestIMAPServer(t, "me@example.org", "pw")
	defer stopIMAP()
	ih, ipS, _ := net.SplitHostPort(imapAddr)
	var ip int
	_, _ = fmt.Sscanf(ipS, "%d", &ip)

	cfg := config.Default()
	var cmu sync.Mutex
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "o.db"),
		Secrets:      secretstore.NewMemoryStore(),
		Events:       events.NewHub(),
		ConfigLoader: func() (config.Config, error) { cmu.Lock(); defer cmu.Unlock(); return cfg, nil },
		ConfigSaver:  func(c config.Config) error { cmu.Lock(); cfg = c; cmu.Unlock(); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	acc, err := eng.SaveAccount(context.Background(), config.DirectAccount{
		Name: "T", Email: "me@example.org",
		IMAPHost: ih, IMAPPort: ip, IMAPTLS: "plain",
		SMTPHost: host, SMTPPort: port, SMTPTLS: "plain",
	}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte("From: me@example.org\r\nTo: bob@example.org\r\nSubject: hi\r\nMessage-ID: <x1@example.org>\r\n\r\nbody\r\n")
	if err := eng.store.EnqueueOutbox(context.Background(), OutboxItem{
		ID: "ob-1", AccountID: acc.ID, FromEmail: "me@example.org",
		Recipients: []string{"bob@example.org"}, Subject: "hi", RawEML: raw,
	}); err != nil {
		t.Fatal(err)
	}

	sent, _ := eng.FlushOutboxNow(ctx)
	if sent != 1 {
		t.Fatalf("first flush sent=%d, want 1", sent)
	}
	items, _ := eng.ListOutbox(context.Background())
	if len(items) != 0 {
		t.Fatalf("outbox entries left=%d, want 0 (detached post-send delete failed)", len(items))
	}
	eng.FlushOutboxNow(context.Background())
	mu.Lock()
	gotCount := dataCount
	mu.Unlock()
	if gotCount != 1 {
		t.Fatalf("SMTP DATA transactions = %d, want exactly 1 (no duplicate send)", gotCount)
	}
}

// Finding 3: Atomic claim allows only one winner, and rows left in 'sending' after restart
// become 'outcome_unknown' and are never auto-resent.
func TestOutboxAtomicClaimAndRestartRecovery(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "claim.db")
	cfg := config.Default()
	eng, err := New(Options{
		DBPath:       dbPath,
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(c config.Config) error { cfg = c; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if err := eng.store.EnqueueOutbox(ctx, OutboxItem{
		ID: "ob-claim", AccountID: "acc-1", FromEmail: "a@example.org",
		Recipients: []string{"b@example.org"}, Subject: "Claim", RawEML: []byte("Subject: Claim\r\n\r\nhi"),
		Status: OutboxStatusQueued,
	}); err != nil {
		t.Fatal(err)
	}
	won1, err := eng.store.ClaimOutboxItem(ctx, "ob-claim", OutboxStatusQueued)
	if err != nil || !won1 {
		t.Fatalf("first claim = %v, %v; want true, nil", won1, err)
	}
	won2, err := eng.store.ClaimOutboxItem(ctx, "ob-claim", OutboxStatusQueued)
	if err != nil || won2 {
		t.Fatalf("second claim = %v, %v; want false, nil", won2, err)
	}
	// Close while 'ob-claim' is still 'sending' (simulating crash mid-SMTP).
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen Engine: startup recovery must transition 'sending' -> 'outcome_unknown'.
	eng2, err := New(Options{
		DBPath:       dbPath,
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(c config.Config) error { cfg = c; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng2.Close()

	it, err := eng2.store.GetOutbox(ctx, "ob-claim")
	if err != nil {
		t.Fatal(err)
	}
	if it.Status != OutboxStatusOutcomeUnknown {
		t.Fatalf("recovered status = %q, want %q", it.Status, OutboxStatusOutcomeUnknown)
	}
	// Neither periodic flush nor bulk FlushOutboxNow may auto-resend outcome_unknown.
	if sent, rem := eng2.FlushOutbox(ctx); sent != 0 || rem != 1 {
		t.Fatalf("FlushOutbox on outcome_unknown got sent=%d rem=%d, want 0/1", sent, rem)
	}
	if sent, rem := eng2.FlushOutboxNow(ctx); sent != 0 || rem != 1 {
		t.Fatalf("FlushOutboxNow on outcome_unknown got sent=%d rem=%d, want 0/1", sent, rem)
	}
}

// Finding 4: SMTP DATA timeout scales with size, and timeout after DATA is classified as outcome_unknown.
func TestSMTPDataTimeoutScalingAndPostDataOutcomeUnknown(t *testing.T) {
	small := smtpDataTimeout(1024)
	large := smtpDataTimeout(10 << 20) // 10 MB
	huge := smtpDataTimeout(200 << 20) // 200 MB
	if small < smtpDataMinTimeout {
		t.Fatalf("small timeout = %v, want >= %v", small, smtpDataMinTimeout)
	}
	if large <= small {
		t.Fatalf("expected large timeout (%v) > small timeout (%v)", large, small)
	}
	if huge > smtpDataMaxTimeout {
		t.Fatalf("huge timeout = %v, want <= %v", huge, smtpDataMaxTimeout)
	}

	// Fake SMTP server that accepts DATA and message body, then hangs without replying 250 OK.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = c.Write([]byte("220 hang ESMTP\r\n"))
				buf := make([]byte, 32*1024)
				inData := false
				var sb strings.Builder
				for {
					n, err := c.Read(buf)
					if err != nil {
						return
					}
					s := string(buf[:n])
					if inData {
						sb.WriteString(s)
						if strings.Contains(sb.String(), "\r\n.\r\n") {
							// Hang after receiving final dot without sending 250 OK.
							time.Sleep(5 * time.Second)
							return
						}
						continue
					}
					for _, line := range strings.Split(strings.TrimSpace(s), "\r\n") {
						u := strings.ToUpper(line)
						switch {
						case strings.HasPrefix(u, "EHLO"), strings.HasPrefix(u, "HELO"):
							_, _ = c.Write([]byte("250-hang\r\n250 AUTH PLAIN\r\n"))
						case strings.HasPrefix(u, "AUTH"):
							_, _ = c.Write([]byte("235 ok\r\n"))
						case strings.HasPrefix(u, "DATA"):
							inData = true
							_, _ = c.Write([]byte("354 go\r\n"))
						default:
							_, _ = c.Write([]byte("250 OK\r\n"))
						}
					}
				}
			}(c)
		}
	}()

	origSub := smtpSubmissionTimeout
	smtpSubmissionTimeout = 150 * time.Millisecond
	defer func() { smtpSubmissionTimeout = origSub }()

	host, portS, _ := net.SplitHostPort(ln.Addr().String())
	var port int
	_, _ = fmt.Sscanf(portS, "%d", &port)
	acc := config.DirectAccount{
		ID: "acc-hang", Email: "me@example.org",
		SMTPHost: host, SMTPPort: port, SMTPTLS: "plain",
	}
	raw := []byte("From: me@example.org\r\nTo: bob@example.org\r\nSubject: test\r\n\r\nhello\r\n")
	err = SendSMTP(context.Background(), acc, "pw", "me@example.org", []string{"bob@example.org"}, raw)
	if !IsSMTPOutcomeUnknown(err) {
		t.Fatalf("expected SMTPOutcomeUnknownError, got %v", err)
	}
	if !backend.IsOutcomeUnknown(err) {
		t.Fatalf("expected backend.IsOutcomeUnknown(err) == true for %v", err)
	}
	if isTransientNetworkError(err) {
		t.Fatalf("DATA-phase outcome_unknown error must NOT be treated as auto-retryable transient error")
	}
}

// Finding 5: QueueComposeOutbox persists plain and encrypted messages into the local outbox
// even when the caller context is already cancelled (app quit / suspend).
func TestQueueComposeOutboxWithCancelledContextAndPGPEncryption(t *testing.T) {
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "q.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(c config.Config) error { cfg = c; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	acc, err := eng.SaveAccount(context.Background(), config.DirectAccount{
		Name: "Me", Email: "me@example.org",
		IMAPHost: "imap.example.org", SMTPHost: "smtp.example.org",
	}, "pw")
	if err != nil {
		t.Fatal(err)
	}

	// Generate PGP key for recipient & sender so encryption succeeds locally.
	if _, err := eng.GeneratePGPKey("Me", "me@example.org", ""); err != nil {
		t.Fatalf("GeneratePGPKey sender: %v", err)
	}
	if _, err := eng.GeneratePGPKey("Bob", "bob@example.org", ""); err != nil {
		t.Fatalf("GeneratePGPKey rcpt: %v", err)
	}
	pubArmor, err := eng.ExportPGPPublicKey("bob@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ImportPGPArmor(pubArmor, ""); err != nil {
		t.Fatal(err)
	}

	// Already-cancelled context simulating quit/SIGTERM.
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	obID, err := eng.QueueComposeOutbox(cancelledCtx, backend.ComposeRequest{
		AccountID:      acc.ID,
		To:             []string{"bob@example.org"},
		Subject:        "Top Secret",
		Body:           "CONFIDENTIAL_PLAINTEXT_MARKER",
		Encrypt:        true,
		CryptoTech:     "pgp",
		IdempotencyKey: "quit-enc-1",
	})
	if err != nil || obID == "" {
		t.Fatalf("QueueComposeOutbox failed: id=%q err=%v", obID, err)
	}
	it, err := eng.store.GetOutbox(context.Background(), obID)
	if err != nil {
		t.Fatal(err)
	}
	rawStr := string(it.RawEML)
	if strings.Contains(rawStr, "CONFIDENTIAL_PLAINTEXT_MARKER") {
		t.Fatal("encrypted mail stored in outbox contains plaintext!")
	}
	if !strings.Contains(rawStr, "BEGIN PGP MESSAGE") {
		t.Fatalf("expected PGP encrypted payload in outbox, got:\n%s", rawStr)
	}
}

// Finding 8: Filters and mail.new notifications run per saved chunk so a failure on chunk 2
// never skips filtering/notifying chunk 1.
func TestIMAPSyncFiltersAndNotifiesPerSavedChunk(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	// Serve 60 messages (UIDs 101..160). First UID FETCH (chunk 1: 50 msgs) succeeds;
	// second UID FETCH (chunk 2: 10 msgs) fails with NO error.
	var fetchHeaderCalls int
	var storeStarCalls int
	var mu sync.Mutex
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = c.Write([]byte("* OK [CAPABILITY IMAP4rev1 AUTH=PLAIN] mock ready\r\n"))
				r := bufio.NewReader(c)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					line = strings.TrimSpace(line)
					parts := strings.SplitN(line, " ", 3)
					if len(parts) < 2 {
						continue
					}
					tag, cmd := parts[0], strings.ToUpper(parts[1])
					rest := ""
					if len(parts) > 2 {
						rest = parts[2]
					}
					switch cmd {
					case "AUTHENTICATE":
						_, _ = c.Write([]byte("+ \r\n"))
						_, _ = r.ReadString('\n')
						_, _ = c.Write([]byte(tag + " OK AUTH\r\n"))
					case "LOGIN":
						_, _ = c.Write([]byte(tag + " OK LOGIN\r\n"))
					case "LIST":
						_, _ = c.Write([]byte("* LIST (\\HasNoChildren) \"/\" \"INBOX\"\r\n"))
						_, _ = c.Write([]byte(tag + " OK LIST\r\n"))
					case "SELECT":
						_, _ = c.Write([]byte("* 60 EXISTS\r\n* OK [UIDVALIDITY 1] ok\r\n* OK [UIDNEXT 161] ok\r\n"))
						_, _ = c.Write([]byte(tag + " OK [READ-WRITE] SELECT\r\n"))
					case "FETCH":
						// Step 1 scan: UID + FLAGS for seq 1:60
						for i := 1; i <= 60; i++ {
							fmt.Fprintf(c, "* %d FETCH (UID %d FLAGS ())\r\n", i, 100+i)
						}
						_, _ = c.Write([]byte(tag + " OK FETCH\r\n"))
					case "UID":
						upperRest := strings.ToUpper(rest)
						if strings.HasPrefix(upperRest, "STORE") {
							mu.Lock()
							storeStarCalls++
							mu.Unlock()
							_, _ = c.Write([]byte(tag + " OK STORE\r\n"))
							continue
						}
						if strings.HasPrefix(upperRest, "FETCH") {
							mu.Lock()
							fetchHeaderCalls++
							call := fetchHeaderCalls
							mu.Unlock()
							if call >= 2 {
								_, _ = c.Write([]byte(tag + " NO temporary server failure on chunk 2\r\n"))
								continue
							}
							// Chunk 1: UIDs 160 down to 111 (50 messages).
							for uid := 160; uid >= 111; uid-- {
								seq := uid - 100
								fmt.Fprintf(c, "* %d FETCH (UID %d FLAGS () RFC822.SIZE 120 INTERNALDATE \"01-Jan-2026 12:00:00 +0000\" ENVELOPE (\"Thu, 01 Jan 2026 12:00:00 +0000\" \"Urgent %d\" ((\"Alice\" NIL \"alice\" \"example.org\")) NIL NIL ((\"Me\" NIL \"me\" \"example.org\")) NIL NIL NIL \"<m%d@example.org>\"))\r\n",
									seq, uid, uid, uid)
							}
							_, _ = c.Write([]byte(tag + " OK UID FETCH\r\n"))
							continue
						}
						_, _ = c.Write([]byte(tag + " OK UID\r\n"))
					case "LOGOUT":
						_, _ = c.Write([]byte("* BYE\r\n" + tag + " OK LOGOUT\r\n"))
						return
					default:
						_, _ = c.Write([]byte(tag + " OK\r\n"))
					}
				}
			}(c)
		}
	}()

	host, portS, _ := net.SplitHostPort(ln.Addr().String())
	var port int
	_, _ = fmt.Sscanf(portS, "%d", &port)

	hub := events.NewHub()
	subID, subCh := hub.Subscribe()
	defer hub.Unsubscribe(subID)

	cfg := config.Default()
	eng, err := New(Options{
		DBPath:       filepath.Join(t.TempDir(), "chunk.db"),
		Secrets:      secretstore.NewMemoryStore(),
		Events:       hub,
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(c config.Config) error { cfg = c; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	acc, err := eng.SaveAccount(context.Background(), config.DirectAccount{
		Name: "C", Email: "me@example.org", IMAPHost: host, IMAPPort: port, IMAPTLS: "plain",
	}, "pw")
	if err != nil {
		t.Fatal(err)
	}
	// Seed INBOX with a prior sync state (UIDNext=101) so UIDs 101..160 count as newly arrived.
	ctx := context.Background()
	inboxID := FolderID(acc.ID, "INBOX")
	if err := eng.store.UpsertFolder(ctx, StoredFolder{
		ID: inboxID, AccountID: acc.ID, Name: "INBOX", Path: "INBOX", Type: "inbox",
		UIDValidity: 1, UIDNext: 101, LastSync: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	// Create an enabled local filter that stars messages from alice@example.org.
	if _, err := eng.store.UpsertFilter(ctx, backend.FilterUpsertRequest{
		AccountID: acc.ID, Name: "Star Alice", Enabled: true, MatchAll: true,
		Conditions: []triage.NativeCondition{{Field: "from", Op: "contains", Value: "alice@example.org"}},
		Actions:    []backend.FilterActionSpec{{Type: "addStar"}},
	}); err != nil {
		t.Fatal(err)
	}

	res, err := eng.SyncAccount(ctx, acc.ID, true)
	if err == nil {
		t.Fatal("expected SyncAccount to return chunk-2 error")
	}
	if len(res.NewMessages) != 50 {
		t.Fatalf("expected 50 chunk-1 new messages despite chunk-2 failure, got %d", len(res.NewMessages))
	}
	mu.Lock()
	stars := storeStarCalls
	mu.Unlock()
	if stars != 50 {
		t.Fatalf("expected local filter addStar to run on all 50 chunk-1 messages, got %d", stars)
	}

	// Verify mail.new event was emitted for chunk 1.
	gotMailNew := false
	deadline := time.After(500 * time.Millisecond)
	for !gotMailNew {
		select {
		case ev := <-subCh:
			if ev.Event == "mail.new" {
				gotMailNew = true
			}
		case <-deadline:
			t.Fatal("expected mail.new event for saved chunk 1")
		}
	}
}

// Finding 9: Header-only message lookup, 50 MB prefetch cap, and idempotency key pruning.
func TestMemoryAndDBGrowthFixes(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "mem.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	// 1. GetMessageHeader must omit BodyText, BodyHTML, RawEML while preserving header fields.
	msg := StoredMessage{
		ID:          "acc1::INBOX::1",
		AccountID:   "acc1",
		FolderID:    "acc1::INBOX",
		FolderPath:  "INBOX",
		UID:         1,
		MessageID:   "m1@example.org",
		Subject:     "Large mail",
		From:        "alice@example.org",
		DateUnix:    time.Now().Unix(),
		Read:        true,
		Flagged:     true,
		Size:        123456,
		BodyText:    strings.Repeat("text ", 1000),
		BodyHTML:    "<p>" + strings.Repeat("html ", 1000) + "</p>",
		RawEML:      []byte(strings.Repeat("R", 50000)),
		BodyFetched: true,
	}
	if err := st.UpsertMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}
	hdr, err := st.GetMessageHeader(ctx, msg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if hdr.ID != msg.ID || hdr.UID != 1 || hdr.MessageID != msg.MessageID || !hdr.Read || !hdr.Flagged || hdr.Size != 123456 {
		t.Fatalf("GetMessageHeader metadata mismatch: %+v", hdr)
	}
	if hdr.BodyText != "" || hdr.BodyHTML != "" || len(hdr.RawEML) != 0 {
		t.Fatalf("GetMessageHeader loaded bodies/raw: text=%d html=%d raw=%d", len(hdr.BodyText), len(hdr.BodyHTML), len(hdr.RawEML))
	}

	// 2. UnfetchedRecentUIDs enforces the 50 MB cap.
	small := StoredMessage{ID: "acc1::INBOX::2", AccountID: "acc1", FolderID: "acc1::INBOX", FolderPath: "INBOX", UID: 2, DateUnix: 200, Size: 10 << 10}
	huge := StoredMessage{ID: "acc1::INBOX::3", AccountID: "acc1", FolderID: "acc1::INBOX", FolderPath: "INBOX", UID: 3, DateUnix: 300, Size: maxFetchRawEMLBytes + 1}
	_ = st.UpsertMessage(ctx, small)
	_ = st.UpsertMessage(ctx, huge)
	uids, err := st.UnfetchedRecentUIDs(ctx, "acc1::INBOX", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(uids) != 1 || uids[0] != 2 {
		t.Fatalf("UnfetchedRecentUIDs = %v, want [2] (skipping >50MB UID 3)", uids)
	}

	// 3. PruneIdempotencyKeys removes keys older than 30 days and keeps recent ones.
	oldTime := time.Now().Add(-40 * 24 * time.Hour).Unix()
	_, err = st.db.ExecContext(ctx, `INSERT INTO idempotency_keys(key, result_json, created_at) VALUES(?,?,?)`, "old-key", `{"ok":true}`, oldTime)
	if err != nil {
		t.Fatal(err)
	}
	st.PutIdempotency(ctx, "fresh-key", []byte(`{"ok":true}`))
	pruned, err := st.PruneIdempotencyKeys(ctx, 30*24*time.Hour)
	if err != nil || pruned != 1 {
		t.Fatalf("PruneIdempotencyKeys = %d, %v; want 1, nil", pruned, err)
	}
	if _, ok := st.GetIdempotency(ctx, "old-key"); ok {
		t.Fatal("old-key should have been pruned")
	}
	if _, ok := st.GetIdempotency(ctx, "fresh-key"); !ok {
		t.Fatal("fresh-key must be preserved")
	}
}

// Finding 11: IMAP connections enforce idle-aware per-command read deadlines so a stalled
// server cannot hang a command indefinitely even when ctx has no deadline.
func TestIMAPCommandReadDeadlineTimesOutStalledServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = c.Write([]byte("* OK [CAPABILITY IMAP4rev1 AUTH=PLAIN] stall ready\r\n"))
				r := bufio.NewReader(c)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					parts := strings.SplitN(strings.TrimSpace(line), " ", 3)
					if len(parts) < 2 {
						continue
					}
					tag, cmd := parts[0], strings.ToUpper(parts[1])
					switch cmd {
					case "AUTHENTICATE":
						_, _ = c.Write([]byte("+ \r\n"))
						_, _ = r.ReadString('\n')
						_, _ = c.Write([]byte(tag + " OK AUTH\r\n"))
					case "SELECT":
						// Stall silently without sending a single byte of response.
						time.Sleep(5 * time.Second)
						return
					default:
						_, _ = c.Write([]byte(tag + " OK\r\n"))
					}
				}
			}(c)
		}
	}()

	orig := imapCommandReadTimeout
	imapCommandReadTimeout = 150 * time.Millisecond
	defer func() { imapCommandReadTimeout = orig }()

	host, portS, _ := net.SplitHostPort(ln.Addr().String())
	var port int
	_, _ = fmt.Sscanf(portS, "%d", &port)
	acc := config.DirectAccount{
		ID: "acc-stall", Email: "me@example.org",
		IMAPHost: host, IMAPPort: port, IMAPTLS: "plain",
	}
	c, dc, err := dialIMAPConn(context.Background(), acc, "pw", nil)
	if err != nil {
		t.Fatalf("dialIMAPConn: %v", err)
	}
	defer c.Close()

	// Verify idle toggle flips state cleanly.
	dc.setIdle(true)
	if !dc.idle.Load() {
		t.Fatal("expected idle=true")
	}
	dc.setIdle(false)
	if dc.idle.Load() {
		t.Fatal("expected idle=false")
	}

	start := time.Now()
	_, err = c.Select("INBOX", &imap.SelectOptions{}).Wait()
	if err == nil {
		t.Fatal("expected timeout error from stalled IMAP SELECT")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("stalled IMAP command took %v, expected fast per-command deadline timeout", elapsed)
	}
}
