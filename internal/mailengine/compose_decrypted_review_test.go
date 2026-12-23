package mailengine

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pkcs12 "software.sslmate.com/src/go-pkcs12"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
	"github.com/diver80/mailcove/internal/smime"
)

// The engine itself must refuse to put an attachment of a decrypted S/MIME mail into a draft
// or an unencrypted send, whatever the caller (UI flag, copilot, future paths) believes.
func TestReviewComposeRefusesDecryptedAttachmentInPlaintext(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	eng, err := New(Options{
		DBPath:       filepath.Join(dir, "mailcove.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(next config.Config) error { cfg = next; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:   big.NewInt(4242),
		Subject:        pkix.Name{CommonName: "Alex Muster"},
		EmailAddresses: []string{"alex@acme.example"},
		NotBefore:      time.Now().Add(-time.Hour),
		NotAfter:       time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:       x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:    []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	p12, err := pkcs12.Modern.Encode(key, cert, nil, "pw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.smime.ImportPKCS12(p12, "pw"); err != nil {
		t.Fatal(err)
	}

	inner := "From: Axel <axel@acme.example>\r\nTo: Alex <alex@acme.example>\r\nSubject: Vertraulich\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=\"b1\"\r\n\r\n" +
		"--b1\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSiehe Anhang.\r\n" +
		"--b1\r\nContent-Type: text/plain; name=\"geheim.txt\"\r\nContent-Disposition: attachment; filename=\"geheim.txt\"\r\n\r\n" +
		"TOP SECRET PAYLOAD\r\n--b1--\r\n"
	encEML, err := smime.EncryptMIME([]byte(inner), []*x509.Certificate{cert})
	if err != nil {
		t.Fatalf("EncryptMIME: %v", err)
	}
	plainEML := strings.ReplaceAll(inner, "TOP SECRET PAYLOAD", "PUBLIC PAYLOAD")

	ctx := context.Background()
	for i, src := range []struct {
		id  string
		raw []byte
	}{{"m-enc", encEML}, {"m-plain", []byte(plainEML)}} {
		if err := eng.store.UpsertMessage(ctx, StoredMessage{
			ID: src.id, AccountID: "acc-1", FolderID: "f-inbox", FolderPath: "INBOX", UID: uint32(i + 1),
			Subject: "Vertraulich", From: "Axel <axel@acme.example>",
			DateISO: time.Now().UTC().Format(time.RFC3339), DateUnix: time.Now().Unix(),
			BodyFetched: true, RawEML: src.raw,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// The part name the reader reports for the attachment of the decrypted mail.
	_, _, data, err := ExtractAttachment(eng.decryptedMessageRaw(StoredMessage{RawEML: encEML}), "", "geheim.txt")
	if err != nil || !strings.Contains(string(data), "TOP SECRET") {
		t.Fatalf("test setup: decrypted attachment not extractable: %v %q", err, data)
	}

	acc := config.DirectAccount{ID: "acc-1", Email: "alex@acme.example", Name: "Alex"}
	req := func(src string, encrypt bool) backend.ComposeRequest {
		return backend.ComposeRequest{
			AccountID: "acc-1", To: []string{"alex@acme.example"}, Subject: "Fwd: Vertraulich", Body: "fyi",
			Encrypt:           encrypt,
			SourceAttachments: []backend.SourceAttachment{{MessageID: src, Name: "geheim.txt"}},
		}
	}

	// Draft (never encrypted) and unencrypted send of the decrypted attachment: refused.
	for _, c := range []struct {
		name    string
		r       backend.ComposeRequest
		isDraft bool
	}{
		{"draft", req("m-enc", false), true},
		{"draft even with Encrypt", req("m-enc", true), true},
		{"plain send", req("m-enc", false), false},
	} {
		_, _, raw, _, err := eng.buildComposeRaw(ctx, acc, c.r, c.isDraft)
		if err == nil || !strings.HasPrefix(err.Error(), "encryption_required:") {
			t.Fatalf("%s: expected encryption_required, got err=%v", c.name, err)
		}
		if strings.Contains(string(raw), "TOP SECRET") {
			t.Fatalf("%s: decrypted payload leaked into output", c.name)
		}
	}

	// An attachment of a plain mail still goes into drafts and unencrypted sends.
	if _, _, raw, _, err := eng.buildComposeRaw(ctx, acc, req("m-plain", false), true); err != nil || !strings.Contains(string(raw), "geheim.txt") {
		t.Fatalf("plain source attachment in draft: err=%v", err)
	}

	// An encrypted send may carry it: the output is ciphertext.
	_, _, raw, sec, err := eng.buildComposeRaw(ctx, acc, req("m-enc", true), false)
	if err != nil {
		t.Fatalf("encrypted send with decrypted attachment: %v", err)
	}
	if sec == nil || !sec.Encrypted || strings.Contains(string(raw), "TOP SECRET") {
		t.Fatalf("encrypted send must be ciphertext: sec=%+v", sec)
	}
}
