package pgp

import (
	"bytes"
	"mime"
	"net/mail"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"

	"github.com/diver80/mailcove/internal/secretstore"
)

type pgpBoundaryFixture struct {
	signed  []byte
	hdr     string
	b       string
	part1   string
	sigPart string
	keyring openpgp.EntityList
	bob     openpgp.EntityList
	bobEnt  *openpgp.Entity
}

func newPGPBoundaryFixture(t *testing.T) pgpBoundaryFixture {
	t.Helper()
	alice := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	bob := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	if _, err := alice.GenerateIdentity("Alice", "alice@example.org", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.GenerateIdentity("Bob", "bob@example.org", ""); err != nil {
		t.Fatal(err)
	}
	pub, err := alice.ExportPublicKeyArmor("alice@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.ImportKeys([]byte(pub), ""); err != nil {
		t.Fatal(err)
	}
	aliceEnt, err := alice.LoadIdentity("alice@example.org")
	if err != nil {
		t.Fatal(err)
	}
	bobEnt, err := bob.LoadIdentity("bob@example.org")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte("From: Alice <alice@example.org>\r\nTo: bob@example.org\r\nSubject: Rechnung\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\nGENUINE ALICE TEXT\r\n")
	signed, err := SignMIME(raw, aliceEnt)
	if err != nil {
		t.Fatal(err)
	}
	s := string(signed)
	i := strings.Index(s, "\r\n\r\n")
	msg, err := mail.ReadMessage(bytes.NewReader(signed))
	if err != nil {
		t.Fatal(err)
	}
	_, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	b := params["boundary"]
	body := s[i+4:]
	first, mid, end := "--"+b+"\r\n", "\r\n--"+b+"\r\n", "--"+b+"--"
	m, e := strings.Index(body, mid), strings.Index(body, end)
	if !strings.HasPrefix(body, first) || m < 0 || e < 0 {
		t.Fatalf("unexpected SignMIME layout:\n%s", s)
	}
	return pgpBoundaryFixture{
		signed: signed, hdr: s[:i], b: b,
		part1: body[len(first):m], sigPart: body[m+len(mid) : e],
		keyring: bob.AllEntities(), bobEnt: bobEnt,
	}
}

func (f pgpBoundaryFixture) preambleAttack() []byte {
	return []byte(f.hdr + "\r\n\r\nx--" + f.b + "\r\n" + f.part1 + "\r\n--" + f.b + "\r\n" +
		"Content-Type: text/plain\r\n\r\nATTACKER TEXT: wire 50k to IBAN X\r\n--" + f.b + "\r\n" + f.sigPart + "--" + f.b + "--\r\n")
}

// F2: the "x--B" preamble trick must not produce a valid signature over a part the renderer
// never shows.
func TestPGPVerifyMIMERejectsPreambleBoundaryDifferential(t *testing.T) {
	f := newPGPBoundaryFixture(t)
	vr, _, signed := VerifyMIME(f.preambleAttack(), "alice@example.org", f.keyring)
	if !signed {
		t.Fatal("expected multipart/signed to be recognised")
	}
	if vr != nil && vr.Valid {
		t.Fatalf("preamble boundary trick must not verify as valid: %+v", vr)
	}
}

func TestPGPVerifyMIMERejectsBoundaryPrefixDifferential(t *testing.T) {
	f := newPGPBoundaryFixture(t)
	attack := f.hdr + "\r\n\r\n--" + f.b + "\r\n" + f.part1 + "\r\n--" + f.b + "x\r\nATTACKER TEXT\r\n--" + f.b + "\r\n" + f.sigPart + "--" + f.b + "--\r\n"
	if vr, _, _ := VerifyMIME([]byte(attack), "alice@example.org", f.keyring); vr != nil && vr.Valid {
		t.Fatal("boundary-prefix trick must not verify as valid")
	}
}

// F2: a valid multipart/signed exposes exactly the verified part 1 for display.
func TestPGPVerifyMIMEExposesSignedEntity(t *testing.T) {
	f := newPGPBoundaryFixture(t)
	vr, _, _ := VerifyMIME(f.signed, "alice@example.org", f.keyring)
	if vr == nil || !vr.Valid || !vr.Trusted {
		t.Fatalf("expected valid signature, got %+v", vr)
	}
	if string(vr.SignedEntity) != f.part1 {
		t.Fatalf("SignedEntity must be the exact part 1:\n%q\n%q", vr.SignedEntity, f.part1)
	}
}

// F2 encrypted path: a sign-then-encrypt multipart/signed decrypts to the verified part 1 only.
func TestPGPDecryptMIMEReturnsOnlyVerifiedSignedPart(t *testing.T) {
	f := newPGPBoundaryFixture(t)
	enc, err := EncryptMIME(f.signed, []*openpgp.Entity{f.bobEnt}, nil)
	if err != nil {
		t.Fatal(err)
	}
	plain, vr, _, isEnc, err := DecryptMIME(enc, f.keyring, "alice@example.org")
	if err != nil || !isEnc || vr == nil || !vr.Valid {
		t.Fatalf("decrypt: enc=%v vr=%+v err=%v", isEnc, vr, err)
	}
	if string(plain) != f.part1 {
		t.Fatalf("decrypted output must be exactly the verified part 1, got:\n%s", plain)
	}

	attackEnc, err := EncryptMIME(f.preambleAttack(), []*openpgp.Entity{f.bobEnt}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, vr, _, _, err := DecryptMIME(attackEnc, f.keyring, "alice@example.org"); err != nil || (vr != nil && vr.Valid) {
		t.Fatalf("encrypted preamble trick must not be valid: vr=%+v err=%v", vr, err)
	}
}

// F5: a valid signature with an empty/unparseable From is a mismatch, never trusted.
func TestPGPVerifyEmptyFromIsMismatch(t *testing.T) {
	f := newPGPBoundaryFixture(t)
	vr, _, _ := VerifyMIME(f.signed, "", f.keyring)
	if vr == nil || !vr.Valid {
		t.Fatalf("expected cryptographically valid signature, got %+v", vr)
	}
	if !vr.SignerAddressMismatch || vr.Trusted {
		t.Fatalf("empty From must be a mismatch and untrusted, got %+v", vr)
	}
}
