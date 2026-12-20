package mailengine

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"math/big"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

func generateTestSelfSignedCert(t *testing.T, cn string, ips []net.IP) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatalf("rand serial: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn, Organization: []string{"Proton AG"}},
		NotBefore:             time.Now().Add(-1 * time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	cert := tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
	}
	return cert, certSHA256Hex(der)
}

func startSelfSignedIMAPServer(t *testing.T, user, pass string, cert tls.Certificate, starttls bool) (host string, port int, cleanup func()) {
	t.Helper()
	memSrv := imapmemserver.New()
	u := imapmemserver.NewUser(user, pass)
	if err := u.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	memSrv.AddUser(u)

	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}

	var ln net.Listener
	var err error
	var srvOpts *imapserver.Options
	if starttls {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srvOpts = &imapserver.Options{
			NewSession: func(conn *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
				return memSrv.NewSession(), nil, nil
			},
			TLSConfig: tlsCfg,
		}
	} else {
		ln, err = tls.Listen("tcp", "127.0.0.1:0", tlsCfg)
		if err != nil {
			t.Fatal(err)
		}
		srvOpts = &imapserver.Options{
			NewSession: func(conn *imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
				return memSrv.NewSession(), nil, nil
			},
			InsecureAuth: true,
		}
	}

	srv := imapserver.New(srvOpts)
	go func() { _ = srv.Serve(ln) }()

	h, pStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(pStr)
	if err != nil {
		t.Fatal(err)
	}
	return h, p, func() {
		_ = srv.Close()
		_ = ln.Close()
	}
}

func startSelfSignedSMTPServer(t *testing.T, wantUser, wantPass string, cert tls.Certificate, starttls bool) (host string, port int, cleanup func()) {
	t.Helper()
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}
	var ln net.Listener
	var err error
	if starttls {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	} else {
		ln, err = tls.Listen("tcp", "127.0.0.1:0", tlsCfg)
	}
	if err != nil {
		t.Fatal(err)
	}

	wantPlain := base64.StdEncoding.EncodeToString([]byte("\x00" + wantUser + "\x00" + wantPass))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				writeLine := func(s string) { _, _ = fmt.Fprintf(c, "%s\r\n", s) }
				writeLine("220 127.0.0.1 ESMTP TestBridge")
				r := bufio.NewReader(c)
				inTLS := !starttls
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					line = strings.TrimRight(line, "\r\n")
					upper := strings.ToUpper(line)
					switch {
					case strings.HasPrefix(upper, "EHLO") || strings.HasPrefix(upper, "HELO"):
						writeLine("250-127.0.0.1")
						if !inTLS {
							writeLine("250-STARTTLS")
						}
						writeLine("250 AUTH PLAIN LOGIN")
					case upper == "STARTTLS" && !inTLS:
						writeLine("220 Ready to start TLS")
						tc := tls.Server(c, tlsCfg)
						if err := tc.Handshake(); err != nil {
							return
						}
						c = tc
						r = bufio.NewReader(c)
						inTLS = true
					case strings.HasPrefix(upper, "AUTH PLAIN "):
						arg := strings.TrimSpace(line[len("AUTH PLAIN "):])
						if arg == wantPlain {
							writeLine("235 Authentication succeeded")
						} else {
							writeLine("535 Authentication credentials invalid")
						}
					case upper == "QUIT":
						writeLine("221 Bye")
						return
					default:
						writeLine("250 OK")
					}
				}
			}(conn)
		}
	}()

	h, pStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(pStr)
	if err != nil {
		t.Fatal(err)
	}
	return h, p, func() {
		_ = ln.Close()
		<-done
	}
}

func TestSelfSignedStartTLS_ProtonBridgeFlow(t *testing.T) {
	ctx := context.Background()
	cert1, fp1 := generateTestSelfSignedCert(t, "127.0.0.1", []net.IP{net.ParseIP("127.0.0.1")})

	imapHost, imapPort, stopIMAP := startSelfSignedIMAPServer(t, "alice@proton.me", "bridge-secret", cert1, true)
	defer stopIMAP()
	smtpHost, smtpPort, stopSMTP := startSelfSignedSMTPServer(t, "alice@proton.me", "bridge-secret", cert1, true)
	defer stopSMTP()

	dir := t.TempDir()
	cfg := config.Default()
	loadCfg := func() (config.Config, error) { return cfg, nil }
	saveCfg := func(next config.Config) error { cfg = next; return nil }
	eng, err := New(Options{
		DBPath:       filepath.Join(dir, "mailcove.db"),
		Secrets:      secretstore.NewMemoryStore(),
		ConfigLoader: loadCfg,
		ConfigSaver:  saveCfg,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = eng.Close() }()

	acc := config.DirectAccount{
		Name:     "Proton",
		Email:    "alice@proton.me",
		IMAPHost: imapHost,
		IMAPPort: imapPort,
		IMAPTLS:  "starttls",
		SMTPHost: smtpHost,
		SMTPPort: smtpPort,
		SMTPTLS:  "starttls",
	}

	// 1. Without a pinned fingerprint, both IMAP & SMTP must fail and report the untrusted cert.
	res := eng.TestAccount(ctx, acc, "bridge-secret")
	if res.IMAPOK || res.SMTPOK {
		t.Fatalf("expected unpinned self-signed connection to fail, got %+v", res)
	}
	if res.IMAPUntrusted == nil || res.IMAPUntrusted.Fingerprint != fp1 || !res.IMAPUntrusted.SelfSigned || res.IMAPUntrusted.Service != "IMAP" {
		t.Fatalf("unexpected IMAPUntrusted: %+v (want fp=%s)", res.IMAPUntrusted, fp1)
	}
	if res.SMTPUntrusted == nil || res.SMTPUntrusted.Fingerprint != fp1 || !res.SMTPUntrusted.SelfSigned || res.SMTPUntrusted.Service != "SMTP" {
		t.Fatalf("unexpected SMTPUntrusted: %+v (want fp=%s)", res.SMTPUntrusted, fp1)
	}

	// 2. Pin the SHA-256 fingerprint (formatted with prefix/colons to verify normalization).
	acc.TrustedCertFingerprints = []string{"sha256:" + config.FormatCertFingerprint(fp1)}
	res2 := eng.TestAccount(ctx, acc, "bridge-secret")
	if !res2.IMAPOK || !res2.SMTPOK {
		t.Fatalf("expected pinned self-signed connection to succeed, got %+v", res2)
	}
	if res2.IMAPUntrusted != nil || res2.SMTPUntrusted != nil {
		t.Fatalf("expected no untrusted cert info after pinning, got %+v", res2)
	}

	// 3. SaveAccount normalizes and persists the pinned fingerprint, and SyncNow succeeds.
	saved, err := eng.SaveAccount(ctx, acc, "bridge-secret")
	if err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}
	if len(saved.TrustedCertFingerprints) != 1 || saved.TrustedCertFingerprints[0] != fp1 {
		t.Fatalf("expected normalized fingerprint %q, got %v", fp1, saved.TrustedCertFingerprints)
	}
	if err := eng.SyncNow(ctx, saved.ID); err != nil {
		t.Fatalf("SyncNow with pinned cert failed: %v", err)
	}

	// 4. If the server swaps to a DIFFERENT self-signed certificate, the old pin must NOT accept it.
	cert2, fp2 := generateTestSelfSignedCert(t, "127.0.0.1", []net.IP{net.ParseIP("127.0.0.1")})
	imapHost2, imapPort2, stopIMAP2 := startSelfSignedIMAPServer(t, "alice@proton.me", "bridge-secret", cert2, true)
	defer stopIMAP2()
	rotated := saved
	rotated.IMAPHost = imapHost2
	rotated.IMAPPort = imapPort2
	res3 := eng.TestAccount(ctx, rotated, "bridge-secret")
	if res3.IMAPOK {
		t.Fatalf("expected rotated untrusted cert to be rejected when only cert1 is pinned")
	}
	if res3.IMAPUntrusted == nil || res3.IMAPUntrusted.Fingerprint != fp2 {
		t.Fatalf("expected rotated cert fingerprint %s to be reported, got %+v", fp2, res3.IMAPUntrusted)
	}
}

func TestSelfSignedImplicitTLS_IMAPAndSMTP(t *testing.T) {
	ctx := context.Background()
	// Also test a self-signed cert WITHOUT IP SAN (only CN=127.0.0.1), which Proton Bridge versions
	// sometimes generate and standard Go x509 rejects for missing SAN.
	cert, fp := generateTestSelfSignedCert(t, "127.0.0.1", nil)

	imapHost, imapPort, stopIMAP := startSelfSignedIMAPServer(t, "bob@protonmail.com", "pw", cert, false)
	defer stopIMAP()
	smtpHost, smtpPort, stopSMTP := startSelfSignedSMTPServer(t, "bob@protonmail.com", "pw", cert, false)
	defer stopSMTP()

	acc := config.DirectAccount{
		Email:    "bob@protonmail.com",
		IMAPHost: imapHost,
		IMAPPort: imapPort,
		IMAPTLS:  "tls",
		SMTPHost: smtpHost,
		SMTPPort: smtpPort,
		SMTPTLS:  "tls",
	}

	if _, untrusted, err := testIMAPConnectionInspect(ctx, acc, "pw"); err == nil || untrusted == nil || untrusted.Fingerprint != fp {
		t.Fatalf("expected implicit TLS IMAP to fail with fp=%s, got untrusted=%+v err=%v", fp, untrusted, err)
	}
	if untrusted, err := testSMTPConnectionInspect(ctx, acc, "pw"); err == nil || untrusted == nil || untrusted.Fingerprint != fp {
		t.Fatalf("expected implicit TLS SMTP to fail with fp=%s, got untrusted=%+v err=%v", fp, untrusted, err)
	}

	acc.TrustedCertFingerprints = []string{fp}
	if n, untrusted, err := testIMAPConnectionInspect(ctx, acc, "pw"); err != nil || untrusted != nil || n < 1 {
		t.Fatalf("expected pinned implicit TLS IMAP to succeed, got n=%d untrusted=%+v err=%v", n, untrusted, err)
	}
	if untrusted, err := testSMTPConnectionInspect(ctx, acc, "pw"); err != nil || untrusted != nil {
		t.Fatalf("expected pinned implicit TLS SMTP to succeed, got untrusted=%+v err=%v", untrusted, err)
	}
}

func TestProtonBridgePresetAndFingerprintHelpers(t *testing.T) {
	p, ok := config.PresetForEmail("user@proton.me")
	if !ok || p.ID != "proton-bridge" {
		t.Fatalf("expected proton-bridge preset for proton.me, got ok=%v preset=%+v", ok, p)
	}
	if p.IMAPHost != "127.0.0.1" || p.IMAPPort != 1143 || p.IMAPTLS != "starttls" ||
		p.SMTPHost != "127.0.0.1" || p.SMTPPort != 1025 || p.SMTPTLS != "starttls" {
		t.Fatalf("unexpected proton-bridge defaults: %+v", p)
	}

	raw := strings.Repeat("aB", 32)
	norm := config.NormalizeCertFingerprint("SHA256:" + config.FormatCertFingerprint(raw))
	if norm != strings.ToLower(raw) {
		t.Fatalf("NormalizeCertFingerprint round-trip failed: got %q want %q", norm, strings.ToLower(raw))
	}
	if bad := config.NormalizeCertFingerprint("not-a-sha256"); bad != "" {
		t.Fatalf("expected empty string for invalid fingerprint, got %q", bad)
	}
	list := config.NormalizeCertFingerprints([]string{"invalid", raw, "sha256:" + strings.ToUpper(raw)})
	if len(list) != 1 || list[0] != strings.ToLower(raw) {
		t.Fatalf("expected deduplicated valid fingerprint, got %v", list)
	}
}
