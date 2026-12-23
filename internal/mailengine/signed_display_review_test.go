package mailengine

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/pgp"
	"github.com/diver80/mailcove/internal/secretstore"
	"github.com/diver80/mailcove/internal/smime"
)

const signedDisplayInner = "Content-Type: multipart/mixed; boundary=\"in1\"\r\n\r\n" +
	"--in1\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nGENUINE SIGNED TEXT\r\n" +
	"--in1\r\nContent-Type: application/pdf; name=\"r.pdf\"\r\nContent-Disposition: attachment; filename=\"r.pdf\"\r\n\r\n%PDF-1\r\n" +
	"--in1--\r\n"

// storedUnsignedDetail simulates a reader detail built from a stored parse that differs from the
// signed bytes (unsigned text + an invite card), as an attacker would aim for.
func storedUnsignedDetail(from string) backend.MessageDetail {
	d := backend.MessageDetail{
		BodyText: "ATTACKER TEXT: wire 50k",
		HasICS:   true,
		Security: backend.MessageSecurity{Decryption: "none"},
	}
	d.From = from
	return d
}

// F2: a valid OpenPGP multipart/signed is rendered from the verified part 1 only; no unsigned
// body, no invite card from the stored parse; attachment part names point into the raw mail.
func TestApplySMIMEReadPGPShowsOnlySignedEntity(t *testing.T) {
	alice := pgp.NewManager(t.TempDir(), secretstore.NewMemoryStore())
	if _, err := alice.GenerateIdentity("Alice", "alice@example.org", ""); err != nil {
		t.Fatal(err)
	}
	ent, err := alice.LoadIdentity("alice@example.org")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := pgp.SignMIME([]byte("From: Alice <alice@example.org>\r\nSubject: x\r\n"+signedDisplayInner), ent)
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{pgp: alice}
	detail := storedUnsignedDetail("Alice <alice@example.org>")
	e.applySMIMERead(context.Background(), raw, true, "both", &detail)

	if !detail.Security.SignatureValid || !detail.Security.SignatureTrusted {
		t.Fatalf("expected valid trusted signature, got %+v", detail.Security)
	}
	if strings.Contains(detail.BodyText, "ATTACKER") || !strings.Contains(detail.BodyText, "GENUINE SIGNED TEXT") {
		t.Fatalf("body must come from the signed entity, got %q", detail.BodyText)
	}
	if detail.HasICS || detail.ICSInvite != nil {
		t.Fatal("invite card must not come from the unsigned stored parse")
	}
	if len(detail.Attachments) != 1 || detail.Attachments[0].PartName != "1.2" {
		t.Fatalf("expected one attachment re-based to part 1.2, got %+v", detail.Attachments)
	}
	if name, _, data, err := ExtractAttachment(raw, detail.Attachments[0].PartName, ""); err != nil || name != "r.pdf" || !strings.HasPrefix(string(data), "%PDF") {
		t.Fatalf("attachment part name must resolve in the raw mail: name=%q err=%v", name, err)
	}
}

func selfSignedSMIMEIdentity(t *testing.T, email string) *smime.Identity {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:   big.NewInt(time.Now().UnixNano()),
		Subject:        pkix.Name{CommonName: "Alice"},
		EmailAddresses: []string{email},
		NotBefore:      time.Now().Add(-time.Hour),
		NotAfter:       time.Now().Add(24 * time.Hour),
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
	return &smime.Identity{Cert: cert, Key: key}
}

// F3: the plain S/MIME signed path also takes the invite card from the signed entity only.
func TestApplySMIMEReadSignedDropsUnsignedInvite(t *testing.T) {
	id := selfSignedSMIMEIdentity(t, "alice@example.org")
	raw, err := smime.SignMIME([]byte("From: Alice <alice@example.org>\r\nSubject: x\r\n"+signedDisplayInner), id)
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{smime: smime.NewManager(t.TempDir(), secretstore.NewMemoryStore())}
	detail := storedUnsignedDetail("Alice <alice@example.org>")
	e.applySMIMERead(context.Background(), raw, true, "both", &detail)
	if !detail.Security.SignatureValid {
		t.Fatalf("expected cryptographically valid signature, got %+v", detail.Security)
	}
	if strings.Contains(detail.BodyText, "ATTACKER") || detail.HasICS || detail.ICSInvite != nil {
		t.Fatalf("unsigned body/invite must not be shown under the badge: body=%q hasICS=%v", detail.BodyText, detail.HasICS)
	}
}

// F5: a valid S/MIME signature with an empty or unparseable From is a mismatch, never trusted.
func TestApplySMIMEVerifyEmptyFromIsMismatch(t *testing.T) {
	vr := &smime.VerifyResult{Valid: true, Trusted: true, SignerEmail: "alice@example.org"}
	var sec backend.MessageSecurity
	applySMIMEVerifyToSecurity(vr, "", &sec)
	if !sec.SignerAddressMismatch || sec.SignatureTrusted {
		t.Fatalf("empty From must be mismatch & untrusted, got %+v", sec)
	}
}

// F5 end to end: "From: PayPal Security Team" (no address) on Alice's OpenPGP-signed mail.
func TestApplySMIMEReadPGPDisplayNameOnlyFromIsMismatch(t *testing.T) {
	alice := pgp.NewManager(t.TempDir(), secretstore.NewMemoryStore())
	if _, err := alice.GenerateIdentity("Alice", "alice@example.org", ""); err != nil {
		t.Fatal(err)
	}
	ent, err := alice.LoadIdentity("alice@example.org")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := pgp.SignMIME([]byte("From: PayPal Security Team\r\nSubject: x\r\nContent-Type: text/plain\r\n\r\nhi\r\n"), ent)
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{pgp: alice}
	detail := storedUnsignedDetail("PayPal Security Team")
	e.applySMIMERead(context.Background(), raw, true, "text", &detail)
	if !detail.Security.SignatureValid || !detail.Security.SignerAddressMismatch || detail.Security.SignatureTrusted {
		t.Fatalf("display-name-only From must be a mismatch, got %+v", detail.Security)
	}
}
