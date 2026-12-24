//go:build integration

package integration

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"software.sslmate.com/src/go-pkcs12"

	"github.com/diver80/mailcove/internal/backend"
)

// Scenario 8: signed and signed+encrypted mail (OpenPGP and S/MIME) travels through a real SMTP
// and IMAP server and still verifies and decrypts after the recipient's sync – the servers must
// not have touched the MIME structure. All keys are generated here and live only in the tests'
// in-memory secret stores.

type cryptoPair struct {
	srv        mailServer
	alice, bob string
	ha, hb     *harness
	accA, accB string
}

func newCryptoPair(t *testing.T) *cryptoPair {
	t.Helper()
	srv := smtpServer(t)
	p := &cryptoPair{srv: srv, alice: srv.newUser(t, "calice"), bob: srv.newUser(t, "cbob")}
	provisionUser(t, srv, p.alice)
	provisionUser(t, srv, p.bob)
	p.ha, p.hb = newHarness(t), newHarness(t)
	p.accA = p.ha.addAccount(srv, accountInput(t, srv, p.alice)).ID
	p.accB = p.hb.addAccount(srv, accountInput(t, srv, p.bob)).ID
	p.ha.sync(p.accA)
	p.hb.sync(p.accB)
	return p
}

// sendAndOpen sends from alice to bob and returns bob's view of the mail plus the raw source on
// the server.
func (p *cryptoPair) sendAndOpen(t *testing.T, req backend.ComposeRequest) (backend.MessageDetail, string) {
	t.Helper()
	req.AccountID, req.To = p.accA, []string{p.bob}
	raw, err := p.ha.bc.ComposeSend(ctxT(t, 2*time.Minute), req)
	if err != nil {
		t.Fatalf("send %q: %v", req.Subject, err)
	}
	if res := parseCompose(t, raw); !res.Sent {
		t.Fatalf("send %q: %+v", req.Subject, res)
	}
	waitInbox(t, p.hb, p.accB, req.Subject)
	m := p.hb.messageBySubject(p.accB, p.hb.folderByType(p.accB, "inbox").ID, req.Subject)
	// The app decrypts when the user opens the mail (lists and scans never do).
	detail, err := p.hb.bc.MessageWithOptions(ctxT(t, 30*time.Second), m.ID, backend.MessageOptions{Format: "both", Decrypt: true})
	if err != nil {
		t.Fatalf("open %q: %v", req.Subject, err)
	}
	return detail, string(fetchRaw(t, p.srv, p.bob, "INBOX", req.Subject))
}

func TestOpenPGPSignedAndEncryptedThroughServer(t *testing.T) {
	p := newCryptoPair(t)
	if _, err := p.ha.eng.GeneratePGPKey("Alice IT", p.alice, "alice-it-pass"); err != nil {
		t.Fatalf("alice key: %v", err)
	}
	if _, err := p.hb.eng.GeneratePGPKey("Bob IT", p.bob, "bob-it-pass"); err != nil {
		t.Fatalf("bob key: %v", err)
	}
	alicePub, err := p.ha.eng.ExportPGPPublicKey(p.alice)
	if err != nil {
		t.Fatal(err)
	}
	bobPub, err := p.hb.eng.ExportPGPPublicKey(p.bob)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.hb.eng.ImportPGPArmor(alicePub, ""); err != nil {
		t.Fatalf("bob imports alice: %v", err)
	}
	if _, err := p.ha.eng.ImportPGPArmor(bobPub, ""); err != nil {
		t.Fatalf("alice imports bob: %v", err)
	}

	t.Run("signed", func(t *testing.T) {
		subject := "PGP signed " + randHex(3)
		d, raw := p.sendAndOpen(t, backend.ComposeRequest{Subject: subject, Body: "Signed text – Grüße ✓", Sign: "on", CryptoTech: "pgp"})
		if !strings.Contains(raw, "multipart/signed") || !strings.Contains(raw, "application/pgp-signature") {
			t.Fatalf("server copy is not PGP/MIME signed")
		}
		s := d.Security
		if !s.Signed || !s.PGP || !s.SignatureValid || s.SignerAddressMismatch {
			t.Fatalf("signature after the round trip: %+v", s)
		}
		if !strings.Contains(d.BodyText, "Signed text – Grüße ✓") {
			t.Errorf("body: %q", d.BodyText)
		}
	})
	t.Run("signed and encrypted", func(t *testing.T) {
		subject := "PGP encrypted " + randHex(3)
		secret := "Top secret " + randHex(6)
		d, raw := p.sendAndOpen(t, backend.ComposeRequest{Subject: subject, Body: secret, Sign: "on", Encrypt: true, CryptoTech: "pgp"})
		if !strings.Contains(raw, "multipart/encrypted") || strings.Contains(raw, secret) {
			t.Fatalf("server copy is not encrypted (or leaks the text)")
		}
		s := d.Security
		if !s.Encrypted || s.Decryption != "success" || !s.PGP {
			t.Fatalf("decryption after the round trip: %+v", s)
		}
		if !s.Signed || !s.SignatureValid {
			t.Errorf("inner signature after the round trip: %+v", s)
		}
		if !strings.Contains(d.BodyText, secret) {
			t.Errorf("decrypted body: %q", d.BodyText)
		}
	})
}

func TestSMIMESignedAndEncryptedThroughServer(t *testing.T) {
	p := newCryptoPair(t)
	dir := t.TempDir()
	ca, caKey := smimeCert(t, "", "MailCove IT CA", nil, nil)
	aliceCert, aliceKey := smimeCert(t, p.alice, "Alice IT", ca, caKey)
	bobCert, bobKey := smimeCert(t, p.bob, "Bob IT", ca, caKey)
	writeP12 := func(name string, key *rsa.PrivateKey, cert *x509.Certificate) string {
		b, err := pkcs12.Modern.Encode(key, cert, []*x509.Certificate{ca}, "it-p12")
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name+".p12")
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	writePEM := func(name string, cert *x509.Certificate) string {
		path := filepath.Join(dir, name+".pem")
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if _, err := p.ha.eng.ImportSMIMEP12File(writeP12("alice", aliceKey, aliceCert), "it-p12"); err != nil {
		t.Fatalf("alice identity: %v", err)
	}
	if _, err := p.hb.eng.ImportSMIMEP12File(writeP12("bob", bobKey, bobCert), "it-p12"); err != nil {
		t.Fatalf("bob identity: %v", err)
	}
	if _, err := p.ha.eng.ImportSMIMECertFile(writePEM("bob", bobCert)); err != nil {
		t.Fatalf("alice imports bob's certificate: %v", err)
	}

	t.Run("signed", func(t *testing.T) {
		subject := "S/MIME signed " + randHex(3)
		d, raw := p.sendAndOpen(t, backend.ComposeRequest{Subject: subject, Body: "Signed text – Grüße ✓", Sign: "on", CryptoTech: "smime"})
		if !strings.Contains(raw, "pkcs7-signature") {
			t.Fatalf("server copy is not S/MIME signed")
		}
		s := d.Security
		// The test CA is not a system root: valid, but not trusted.
		if !s.Signed || !s.SMIME || !s.SignatureValid || s.SignerAddressMismatch {
			t.Fatalf("signature after the round trip: %+v", s)
		}
		if !strings.Contains(d.BodyText, "Signed text – Grüße ✓") {
			t.Errorf("body: %q", d.BodyText)
		}
	})
	t.Run("signed and encrypted", func(t *testing.T) {
		subject := "S/MIME encrypted " + randHex(3)
		secret := "Top secret " + randHex(6)
		d, raw := p.sendAndOpen(t, backend.ComposeRequest{Subject: subject, Body: secret, Sign: "on", Encrypt: true, CryptoTech: "smime"})
		if !strings.Contains(raw, "pkcs7-mime") || strings.Contains(raw, secret) {
			t.Fatalf("server copy is not encrypted (or leaks the text)")
		}
		s := d.Security
		if !s.Encrypted || s.Decryption != "success" || !s.SMIME {
			t.Fatalf("decryption after the round trip: %+v", s)
		}
		if !s.Signed || !s.SignatureValid {
			t.Errorf("inner signature after the round trip: %+v", s)
		}
		if !strings.Contains(d.BodyText, secret) {
			t.Errorf("decrypted body: %q", d.BodyText)
		}
	})
}

// smimeCert makes a throwaway CA (ca == nil) or an e-mail certificate signed by it.
func smimeCert(t *testing.T, email, name string, ca *x509.Certificate, caKey *rsa.PrivateKey) (*x509.Certificate, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection},
		BasicConstraintsValid: true,
	}
	if email != "" {
		tmpl.EmailAddresses = []string{email}
	}
	parent, signer := tmpl, key
	if ca != nil {
		parent, signer = ca, caKey
	} else {
		tmpl.IsCA = true
		tmpl.KeyUsage |= x509.KeyUsageCertSign
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}
