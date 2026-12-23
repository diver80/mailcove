package smime

import (
	"bytes"
	"crypto/x509"
	"mime"
	"net/mail"
	"strings"
	"testing"
)

// signedPieces splits a SignMIME result into header block, boundary, exact part 1 and part 2
// (signature part headers + body, up to the closing delimiter).
func signedPieces(t *testing.T, signed []byte) (hdr, boundary, part1, sigPart string) {
	t.Helper()
	s := string(signed)
	i := strings.Index(s, "\r\n\r\n")
	if i < 0 {
		t.Fatal("no header separator")
	}
	hdr, body := s[:i], s[i+4:]
	msg, err := mail.ReadMessage(bytes.NewReader(signed))
	if err != nil {
		t.Fatal(err)
	}
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	boundary = params["boundary"]
	first := "--" + boundary + "\r\n"
	mid := "\r\n--" + boundary + "\r\n"
	end := "--" + boundary + "--"
	if !strings.HasPrefix(body, first) {
		t.Fatalf("unexpected body start: %q", body[:40])
	}
	m := strings.Index(body, mid)
	e := strings.Index(body, end)
	if m < 0 || e < 0 {
		t.Fatal("delimiters not found")
	}
	return hdr, boundary, body[len(first):m], body[m+len(mid) : e]
}

func signedFixture(t *testing.T) (signed []byte, roots *x509.CertPool, bob *Identity) {
	t.Helper()
	caCert, caKey := generateTestCert(t, "", "Boundary CA", nil, nil)
	aliceCert, aliceKey := generateTestCert(t, "alice@example.com", "Alice", caCert, caKey)
	bobCert, bobKey := generateTestCert(t, "bob@example.com", "Bob", caCert, caKey)
	roots = x509.NewCertPool()
	roots.AddCert(caCert)
	raw := []byte("From: Alice <alice@example.com>\r\nTo: Bob <bob@example.com>\r\nSubject: Rechnung\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nGENUINE ALICE TEXT\r\n")
	signed, err := SignMIME(raw, &Identity{Cert: aliceCert, Key: aliceKey, Chain: []*x509.Certificate{caCert}})
	if err != nil {
		t.Fatal(err)
	}
	return signed, roots, &Identity{Cert: bobCert, Key: bobKey}
}

// F3: "x--B" in the preamble must not be taken as the first delimiter. The renderer sees the
// attacker's part as part 1, so the signature must not validate over Alice's hidden part.
func TestVerifyMIMERejectsPreambleBoundaryDifferential(t *testing.T) {
	signed, roots, _ := signedFixture(t)
	hdr, b, part1, sig := signedPieces(t, signed)
	attack := hdr + "\r\n\r\nx--" + b + "\r\n" + part1 + "\r\n--" + b + "\r\n" +
		"Content-Type: text/plain\r\n\r\nATTACKER TEXT: wire 50k to IBAN X\r\n--" + b + "\r\n" + sig + "--" + b + "--\r\n"
	vr, inner, _ := VerifyMIME([]byte(attack), roots)
	if vr != nil && vr.Valid {
		t.Fatalf("preamble boundary trick must not verify as valid (inner=%q)", inner)
	}
}

// A "--Bx" line is no delimiter for the renderer; part 1 must not end there either.
func TestVerifyMIMERejectsBoundaryPrefixDifferential(t *testing.T) {
	signed, roots, _ := signedFixture(t)
	hdr, b, part1, sig := signedPieces(t, signed)
	attack := hdr + "\r\n\r\n--" + b + "\r\n" + part1 + "\r\n--" + b + "x\r\nATTACKER TEXT\r\n--" + b + "\r\n" + sig + "--" + b + "--\r\n"
	if vr, _, _ := VerifyMIME([]byte(attack), roots); vr != nil && vr.Valid {
		t.Fatal("boundary-prefix trick must not verify as valid")
	}
}

// A legitimate preamble (ignored by every MIME parser) keeps verifying, and the verified inner
// entity is exactly part 1.
func TestVerifyMIMEAcceptsRealPreamble(t *testing.T) {
	signed, roots, _ := signedFixture(t)
	hdr, b, part1, sig := signedPieces(t, signed)
	withPreamble := hdr + "\r\n\r\nThis is an S/MIME signed message\r\n--" + b + "\r\n" + part1 + "\r\n--" + b + "\r\n" + sig + "--" + b + "--\r\n"
	vr, inner, err := VerifyMIME([]byte(withPreamble), roots)
	if err != nil || vr == nil || !vr.Valid || !vr.Trusted {
		t.Fatalf("legit preamble must verify: vr=%+v err=%v", vr, err)
	}
	if string(inner) != part1 {
		t.Fatalf("verified inner differs from part 1:\n%q\n%q", inner, part1)
	}
}

// F3 encrypted path: sign-then-encrypt with a valid inner multipart/signed returns only the
// verified part 1 (no signature part, nothing outside the signed bytes).
func TestDecryptMIMEReturnsOnlyVerifiedSignedPart(t *testing.T) {
	signed, roots, bob := signedFixture(t)
	_, _, part1, _ := signedPieces(t, signed)
	enc, err := EncryptMIME(signed, []*x509.Certificate{bob.Cert})
	if err != nil {
		t.Fatal(err)
	}
	dec, vr, err := DecryptMIME(enc, []*Identity{bob}, roots)
	if err != nil || vr == nil || !vr.Valid {
		t.Fatalf("decrypt: vr=%+v err=%v", vr, err)
	}
	if !bytes.HasSuffix(dec, []byte(part1)) || strings.Contains(string(dec), "pkcs7-signature") {
		t.Fatalf("decrypted output must be outer headers + verified part 1 only:\n%s", dec)
	}
	if !strings.Contains(string(dec), "Subject: Rechnung") {
		t.Fatalf("outer headers lost:\n%s", dec)
	}
}

// F3 encrypted attack: the preamble trick inside an encrypted mail must not yield a valid badge.
func TestDecryptMIMEPreambleTrickIsNotValid(t *testing.T) {
	signed, roots, bob := signedFixture(t)
	hdr, b, part1, sig := signedPieces(t, signed)
	attack := hdr + "\r\n\r\nx--" + b + "\r\n" + part1 + "\r\n--" + b + "\r\n" +
		"Content-Type: text/plain\r\n\r\nATTACKER TEXT\r\n--" + b + "\r\n" + sig + "--" + b + "--\r\n"
	enc, err := EncryptMIME([]byte(attack), []*x509.Certificate{bob.Cert})
	if err != nil {
		t.Fatal(err)
	}
	_, vr, err := DecryptMIME(enc, []*Identity{bob}, roots)
	if err != nil {
		t.Fatal(err)
	}
	if vr != nil && vr.Valid {
		t.Fatal("encrypted preamble trick must not report a valid inner signature")
	}
}
