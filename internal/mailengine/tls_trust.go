package mailengine

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/config"
)

// UntrustedCertInfo describes a server TLS certificate that failed standard system-CA
// verification during an account connection test, allowing the user to inspect its
// SHA-256 fingerprint and explicitly pin it for this account (e.g. Proton Mail Bridge
// or self-signed mail servers).
type UntrustedCertInfo struct {
	Service     string    // "IMAP" or "SMTP"
	Host        string
	Port        int
	Subject     string
	Issuer      string
	Fingerprint string    // lowercase 64-char SHA-256 hex digest of leaf DER bytes
	NotBefore   time.Time
	NotAfter    time.Time
	SelfSigned  bool
	Reason      string
}

func certSHA256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func certDisplayName(cert *x509.Certificate, issuer bool) string {
	if cert == nil {
		return ""
	}
	name := cert.Subject
	if issuer {
		name = cert.Issuer
	}
	if cn := strings.TrimSpace(name.CommonName); cn != "" {
		return cn
	}
	if len(name.Organization) > 0 && strings.TrimSpace(name.Organization[0]) != "" {
		return strings.TrimSpace(name.Organization[0])
	}
	return strings.TrimSpace(name.String())
}

// buildAccountTLSConfig constructs a TLS 1.2+ config for an IMAP or SMTP connection.
//
// When trustedFingerprints is empty and capture is nil, standard Go system-CA
// verification is used unchanged.
//
// When trustedFingerprints is non-empty or capture is non-nil, VerifyConnection always
// attempts full x509 system-CA + hostname verification first. Only if that fails does
// it check whether the leaf certificate's SHA-256 fingerprint matches an explicitly
// trusted fingerprint for this account. If not trusted, capture (when non-nil) is
// populated with the rejected certificate details and the original verification error
// is returned so the handshake fails cleanly.
func buildAccountTLSConfig(host string, port int, service string, trustedFingerprints []string, capture *UntrustedCertInfo) *tls.Config {
	host = strings.TrimSpace(host)
	normalized := config.NormalizeCertFingerprints(trustedFingerprints)
	if len(normalized) == 0 && capture == nil {
		return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	}

	trustedSet := make(map[string]bool, len(normalized))
	for _, fp := range normalized {
		trustedSet[fp] = true
	}

	return &tls.Config{
		ServerName:         host,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // Verified strictly inside VerifyConnection below.
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return fmt.Errorf("TLS server %s presented no certificate", host)
			}
			leaf := cs.PeerCertificates[0]
			intermediates := x509.NewCertPool()
			for _, cert := range cs.PeerCertificates[1:] {
				intermediates.AddCert(cert)
			}
			opts := x509.VerifyOptions{
				DNSName:       host,
				Intermediates: intermediates,
				KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			}
			if _, err := leaf.Verify(opts); err == nil {
				return nil
			} else {
				fp := certSHA256Hex(leaf.Raw)
				if trustedSet[fp] {
					return nil
				}
				if capture != nil {
					*capture = UntrustedCertInfo{
						Service:     service,
						Host:        host,
						Port:        port,
						Subject:     certDisplayName(leaf, false),
						Issuer:      certDisplayName(leaf, true),
						Fingerprint: fp,
						NotBefore:   leaf.NotBefore,
						NotAfter:    leaf.NotAfter,
						SelfSigned:  bytes.Equal(leaf.RawIssuer, leaf.RawSubject),
						Reason:      err.Error(),
					}
				}
				return err
			}
		},
	}
}
