package smime

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestVerifyPKCS7RejectsWebTLSCertWithoutEmailProtectionEKU(t *testing.T) {
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(100),
		Subject:               pkix.Name{CommonName: "Test Web CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)

	// Leaf cert has ONLY ServerAuth EKU (like a Let's Encrypt web TLS cert), NOT EmailProtection.
	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(101),
		Subject:      pkix.Name{CommonName: "attacker.example"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leafCert, _ := x509.ParseCertificate(leafDER)

	raw := []byte("From: ceo@company.example\r\nTo: victim@company.example\r\nSubject: Wire\r\nContent-Type: text/plain\r\n\r\nHello\r\n")
	signed, err := SignMIME(raw, &Identity{Cert: leafCert, Key: leafKey})
	if err != nil {
		t.Fatalf("SignMIME: %v", err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(caCert)
	vr, _, err := VerifyMIME(signed, roots)
	if err != nil || vr == nil {
		t.Fatalf("VerifyMIME returned err=%v vr=%+v", err, vr)
	}
	if vr.Trusted {
		t.Fatalf("expected ServerAuth-only web certificate to be UNTRUSTED for S/MIME email signing")
	}
}

func TestVerifyMIMERejectsMultipartSignedWithExtraUnsignedPart(t *testing.T) {
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(200),
		Subject:               pkix.Name{CommonName: "Test Email CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, _ := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	caCert, _ := x509.ParseCertificate(caDER)

	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leafTmpl := &x509.Certificate{
		SerialNumber:   big.NewInt(201),
		Subject:        pkix.Name{CommonName: "Alice"},
		EmailAddresses: []string{"alice@example.org"},
		NotBefore:      time.Now().Add(-time.Hour),
		NotAfter:       time.Now().Add(24 * time.Hour),
		KeyUsage:       x509.KeyUsageDigitalSignature,
		ExtKeyUsage:    []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection},
	}
	leafDER, _ := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	leafCert, _ := x509.ParseCertificate(leafDER)

	raw := []byte("From: alice@example.org\r\nTo: bob@example.org\r\nSubject: Hi\r\nContent-Type: text/plain\r\n\r\nSigned body.\r\n")
	signed, err := SignMIME(raw, &Identity{Cert: leafCert, Key: leafKey})
	if err != nil {
		t.Fatalf("SignMIME: %v", err)
	}

	// Find the closing boundary "--mdv-smime-...--" and inject an unsigned 3rd MIME part before it.
	idx := bytes.LastIndex(signed, []byte("--\r\n"))
	if idx < 0 {
		t.Fatalf("closing boundary not found")
	}
	lineStart := bytes.LastIndex(signed[:idx], []byte("\n")) + 1
	closingLine := string(signed[lineStart:])
	boundary := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(closingLine), "--"), "--")

	tampered := append([]byte(nil), signed[:lineStart]...)
	tampered = append(tampered, []byte("--"+boundary+"\r\nContent-Type: text/plain\r\n\r\nINJECTED UNSIGNED CONTENT\r\n--"+boundary+"--\r\n")...)

	roots := x509.NewCertPool()
	roots.AddCert(caCert)
	vr, _, _ := VerifyMIME(tampered, roots)
	if vr != nil && vr.Valid {
		t.Fatalf("expected multipart/signed with extra unsigned 3rd part to fail verification")
	}
}
