package smime

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pkcs12 "software.sslmate.com/src/go-pkcs12"

	"github.com/diver80/mailcove/internal/secretstore"
)

// newOwnCert is a certificate for the addresses, issued and expiring days from now, as a .p12.
func newOwnCert(t *testing.T, from, to int, emails ...string) ([]byte, *x509.Certificate) {
	t.Helper()
	return newOwnCertFor(t, x509.KeyUsageDigitalSignature|x509.KeyUsageKeyEncipherment, from, to, emails...)
}

func newOwnCertFor(t *testing.T, usage x509.KeyUsage, from, to int, emails ...string) ([]byte, *x509.Certificate) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	day := 24 * time.Hour
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "Me"}, EmailAddresses: emails,
		NotBefore: time.Now().Add(time.Duration(from) * day), NotAfter: time.Now().Add(time.Duration(to) * day),
		KeyUsage:    usage,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection},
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
	return p12, cert
}

func mustImport(t *testing.T, m *Manager, p12 []byte) CertInfo {
	t.Helper()
	info, err := m.ImportPKCS12(p12, "pw")
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// signsWith checks the certificate an address signs with and how many it has in all.
func signsWith(t *testing.T, m *Manager, email string, want *x509.Certificate, total int) {
	t.Helper()
	id, err := m.LoadIdentity(email)
	if err != nil {
		t.Fatal(err)
	}
	if !id.Cert.Equal(want) {
		t.Fatalf("%s signs with the certificate of %s", email, id.Cert.NotBefore)
	}
	n := 0
	for _, i := range m.ListIdentities() {
		if i.Email == email {
			n++
		}
	}
	if n != total {
		t.Fatalf("%s has %d certificates, want %d: %+v", email, n, total, m.ListIdentities())
	}
}

func readable(m *Manager, cert *x509.Certificate) bool {
	enc, err := EncryptMIME([]byte("Content-Type: text/plain\r\n\r\nsecret"), []*x509.Certificate{cert})
	if err != nil {
		return false
	}
	dec, _, err := DecryptMIME(enc, m.AllIdentities(), nil)
	return err == nil && strings.Contains(string(dec), "secret")
}

// Renewing a certificate must not take the key away that opens all earlier mail.
func TestRenewedCertificateKeepsTheOldKey(t *testing.T) {
	dir, secrets := t.TempDir(), secretstore.NewMemoryStore()
	m := NewManager(dir, secrets)
	oldP12, old := newOwnCert(t, -400, -30, "me@example.org")
	newP12, renewed := newOwnCert(t, -1, 365, "me@example.org")
	mustImport(t, m, oldP12)
	if info := mustImport(t, m, newP12); info.Previous {
		t.Fatal("the renewed certificate is taken for an earlier one")
	}

	m = NewManager(dir, secrets) // after a restart
	signsWith(t, m, "me@example.org", renewed, 2)
	if !readable(m, old) || !readable(m, renewed) {
		t.Fatalf("readable: old %v, renewed %v", readable(m, old), readable(m, renewed))
	}
	if l := m.ListIdentities(); l[0].Previous || !l[1].Previous {
		t.Fatalf("the current one comes first: %+v", l)
	}

	// Again, both ways round: nothing doubles, nothing changes places.
	mustImport(t, m, newP12)
	if info := mustImport(t, m, oldP12); !info.Previous {
		t.Fatal("the expired certificate would sign")
	}
	signsWith(t, m, "me@example.org", renewed, 2)
}

// Someone who lost the old key to the bug imports the old file after the new one.
func TestOlderCertificateDoesNotTakeOver(t *testing.T) {
	m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	oldP12, old := newOwnCert(t, -300, 65, "me@example.org") // still valid
	newP12, renewed := newOwnCert(t, -1, 365, "me@example.org")
	mustImport(t, m, newP12)
	if info := mustImport(t, m, oldP12); !info.Previous {
		t.Fatal("the older certificate would sign")
	}
	signsWith(t, m, "me@example.org", renewed, 2)
	if !readable(m, old) {
		t.Fatal("mail for the older certificate stays closed")
	}
}

func TestDeletingOneOfSeveralCertificates(t *testing.T) {
	secrets := secretstore.NewMemoryStore()
	m := NewManager(t.TempDir(), secrets)
	expiredP12, expired := newOwnCert(t, -900, -500, "me@example.org")
	validP12, valid := newOwnCert(t, -300, 65, "me@example.org")
	newP12, renewed := newOwnCert(t, -1, 365, "me@example.org")
	for _, p := range [][]byte{expiredP12, validP12, newP12} {
		mustImport(t, m, p)
	}
	signsWith(t, m, "me@example.org", renewed, 3)

	// The current one goes: the valid earlier one takes over.
	if err := m.DeleteIdentityCert("me@example.org", CertFingerprint(renewed)); err != nil {
		t.Fatal(err)
	}
	signsWith(t, m, "me@example.org", valid, 2)
	if readable(m, renewed) || !readable(m, expired) {
		t.Fatal("the wrong key was deleted")
	}
	// Now only an expired one is left: it still reads.
	if err := m.DeleteIdentityCert("me@example.org", CertFingerprint(valid)); err != nil {
		t.Fatal(err)
	}
	signsWith(t, m, "me@example.org", expired, 1)
	if !readable(m, expired) {
		t.Fatal("the wrong key was deleted")
	}
	if err := m.DeleteIdentityCert("me@example.org", CertFingerprint(expired)); err != nil {
		t.Fatal(err)
	}
	if len(m.ListIdentities()) != 0 || readable(m, expired) {
		t.Fatal("something is left")
	}
}

// Removing the account removes every key of its address, and of no other.
func TestDeleteIdentityTakesTheEarlierOnesToo(t *testing.T) {
	secrets := secretstore.NewMemoryStore()
	m := NewManager(t.TempDir(), secrets)
	oldP12, old := newOwnCert(t, -400, -30, "me@example.org", "alias@example.org")
	newP12, renewed := newOwnCert(t, -1, 365, "me@example.org", "alias@example.org")
	mustImport(t, m, oldP12)
	mustImport(t, m, newP12)
	if err := m.DeleteIdentity("me@example.org"); err != nil {
		t.Fatal(err)
	}
	if _, err := secrets.Get(secretKeyForOwnCert(ownCertID("me@example.org", CertFingerprint(old)))); !errors.Is(err, secretstore.ErrNotFound) {
		t.Fatalf("the old key is still stored: %v", err)
	}
	signsWith(t, m, "alias@example.org", renewed, 2)
	if !readable(m, old) {
		t.Fatal("the alias lost its old key")
	}
}

// asBefore0114 puts a certificate where MailCove kept the only one of an address until 0.11.3.
func asBefore0114(t *testing.T, m *Manager, email string, cert *x509.Certificate) {
	t.Helper()
	id := ownCertID(email, CertFingerprint(cert))
	raw, err := m.secrets.Get(secretKeyForOwnCert(id))
	if err != nil {
		t.Fatal(err)
	}
	_ = m.secrets.Set(secretKeyForIdentity(email), raw)
	_ = m.secrets.Delete(secretKeyForOwnCert(id))
	if err := m.update(func() {
		m.state.Identities[email] = m.state.OwnCerts[id]
		delete(m.state.OwnCerts, id)
	}); err != nil {
		t.Fatal(err)
	}
}

// lockedStore answers like a keychain that is locked: macOS reports "not found" for that as well.
type lockedStore struct {
	secretstore.Store
	locked bool
}

func (l *lockedStore) Get(k string) (string, error) {
	if l.locked {
		return "", secretstore.ErrNotFound
	}
	return l.Store.Get(k)
}

// The key of an update from 0.11.3 survives a renewal, whatever the keychain says meanwhile, and
// can be deleted.
func TestRenewalKeepsTheKeyOfAnOlderVersion(t *testing.T) {
	for _, locked := range []bool{false, true} {
		dir, store := t.TempDir(), &lockedStore{Store: secretstore.NewMemoryStore()}
		m := NewManager(dir, store)
		oldP12, old := newOwnCert(t, -400, -30, "me@example.org")
		newP12, renewed := newOwnCert(t, -1, 365, "me@example.org")
		mustImport(t, m, oldP12)
		asBefore0114(t, m, "me@example.org", old)
		m = NewManager(dir, store)
		signsWith(t, m, "me@example.org", old, 1)
		store.locked = locked
		mustImport(t, m, newP12)
		store.locked = false
		m = NewManager(dir, store)
		signsWith(t, m, "me@example.org", renewed, 2)
		if !readable(m, old) {
			t.Fatalf("locked %v: the old key is lost", locked)
		}
		mustImport(t, m, oldP12) // the same certificate again: not listed twice
		signsWith(t, m, "me@example.org", renewed, 2)
		if err := m.DeleteIdentityCert("me@example.org", CertFingerprint(old)); err != nil {
			t.Fatal(err)
		}
		signsWith(t, m, "me@example.org", renewed, 1)
		if readable(m, old) {
			t.Fatal("the old key is still there after deleting it")
		}
	}
}

// certs.json is empty after a power loss: it is kept aside, and an import finds the key of the
// address again instead of writing over it.
func TestDamagedMetadataDoesNotCostAKey(t *testing.T) {
	dir, secrets := t.TempDir(), secretstore.NewMemoryStore()
	m := NewManager(dir, secrets)
	oldP12, old := newOwnCert(t, -400, -30, "me@example.org")
	newP12, renewed := newOwnCert(t, -1, 365, "me@example.org")
	mustImport(t, m, oldP12)
	asBefore0114(t, m, "me@example.org", old)
	if err := os.WriteFile(m.diskPath(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m = NewManager(dir, secrets)
	mustImport(t, m, newP12)
	signsWith(t, m, "me@example.org", renewed, 2)
	if !readable(m, old) {
		t.Fatal("the old key is lost")
	}
	if kept, _ := filepath.Glob(m.diskPath() + ".damaged-*"); len(kept) != 1 {
		t.Fatalf("the damaged file was not kept: %v", kept)
	}
}

// A renewed certificate that starts later takes over by itself when its time has come.
func TestCertificateOfTheFutureTakesOver(t *testing.T) {
	m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	curP12, cur := newOwnCert(t, -300, 10, "me@example.org")
	nextP12, next := newOwnCert(t, 2, 400, "me@example.org")
	mustImport(t, m, curP12)
	if info := mustImport(t, m, nextP12); !info.Previous {
		t.Fatal("signs with a certificate that is not valid yet")
	}
	signsWith(t, m, "me@example.org", cur, 2)
	a, b := buildCertInfo(cur, true), buildCertInfo(next, true)
	for days, wantNext := range map[int]bool{0: false, 3: true, 20: true} {
		if got := signsRather(b, a, time.Now().AddDate(0, 0, days)); got != wantNext {
			t.Errorf("in %d days: next signs %v", days, got)
		}
	}
}

// The copy for oneself uses the current certificate, not the one collected from an own old mail.
func TestEncryptingToOneselfUsesTheCurrentCertificate(t *testing.T) {
	m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	oldP12, old := newOwnCert(t, -300, 30, "me@example.org")
	newP12, renewed := newOwnCert(t, -1, 365, "me@example.org")
	mustImport(t, m, oldP12)
	m.CacheContactCertFor(old, "me@example.org")
	mustImport(t, m, newP12)
	certs, missing := m.LookupRecipientCerts([]string{"Me@example.org"})
	if len(missing) != 0 || len(certs) != 1 || !certs[0].Equal(renewed) {
		t.Fatalf("missing %v, certificates %d", missing, len(certs))
	}
}

// brokenStore refuses to store or delete.
type brokenStore struct {
	secretstore.Store
	broken bool
}

func (b *brokenStore) Set(k, v string) error {
	if b.broken {
		return errors.New("keychain full")
	}
	return b.Store.Set(k, v)
}

func (b *brokenStore) Delete(k string) error {
	if b.broken {
		return errors.New("keychain locked")
	}
	return b.Store.Delete(k)
}

func TestKeychainErrorsChangeNothing(t *testing.T) {
	store := &brokenStore{Store: secretstore.NewMemoryStore()}
	m := NewManager(t.TempDir(), store)
	oldP12, old := newOwnCert(t, -300, 30, "me@example.org")
	newP12, _ := newOwnCert(t, -1, 365, "me@example.org")
	mustImport(t, m, oldP12)
	store.broken = true
	if _, err := m.ImportPKCS12(newP12, "pw"); err == nil {
		t.Fatal("an import without a stored key succeeded")
	}
	if err := m.DeleteIdentityCert("me@example.org", CertFingerprint(old)); err == nil {
		t.Fatal("reported as deleted although the key is still there")
	}
	signsWith(t, m, "me@example.org", old, 1)
}

// The MCP server has read the files long before the import: what it saves must not undo it.
func TestAnotherProcessKeepsTheImport(t *testing.T) {
	dir, secrets := t.TempDir(), secretstore.NewMemoryStore()
	oldP12, old := newOwnCert(t, -300, 30, "me@example.org")
	newP12, renewed := newOwnCert(t, -1, 365, "me@example.org")
	_, friend := newOwnCert(t, -1, 365, "friend@example.org")
	_, other := newOwnCert(t, -1, 365, "other@example.org")
	app := NewManager(dir, secrets)
	mustImport(t, app, oldP12)
	mcp := NewManager(dir, secrets)
	mustImport(t, app, newP12)
	app.CacheContactCertFor(other, "other@example.org")
	mcp.CacheContactCertFor(friend, "friend@example.org")

	app = NewManager(dir, secrets)
	signsWith(t, app, "me@example.org", renewed, 2)
	if !readable(app, old) || len(app.ListContactCerts()) != 2 {
		t.Fatalf("old readable %v, contacts %+v", readable(app, old), app.ListContactCerts())
	}

	// Nor may it bring back what was deleted.
	mcp = NewManager(dir, secrets)
	if err := app.DeleteIdentityCert("me@example.org", CertFingerprint(old)); err != nil {
		t.Fatal(err)
	}
	if err := app.DeleteContactCert("other@example.org"); err != nil {
		t.Fatal(err)
	}
	_, third := newOwnCert(t, -1, 365, "third@example.org")
	mcp.CacheContactCertFor(third, "third@example.org")
	app = NewManager(dir, secrets)
	signsWith(t, app, "me@example.org", renewed, 1)
	if l := app.ListContactCerts(); len(l) != 2 || l[0].Email != "friend@example.org" || l[1].Email != "third@example.org" {
		t.Fatalf("contacts %+v", l)
	}
}

// Version 0.11.3 does not know own-certs.json and saves certs.json as it understands it.
func TestOlderVersionDoesNotDropOwnCertificates(t *testing.T) {
	dir, secrets := t.TempDir(), secretstore.NewMemoryStore()
	m := NewManager(dir, secrets)
	p12, cert := newOwnCert(t, -1, 365, "me@example.org")
	mustImport(t, m, p12)
	if err := os.WriteFile(m.diskPath(), []byte(`{"identities":{},"contacts":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	signsWith(t, NewManager(dir, secrets), "me@example.org", cert, 1)
}

// Some authorities issue one certificate for signing and one for encryption.
func TestSeparateSigningAndEncryptionCertificates(t *testing.T) {
	signP12, sign := newOwnCertFor(t, x509.KeyUsageDigitalSignature, -2, 365, "me@example.org")
	encP12, enc := newOwnCertFor(t, x509.KeyUsageKeyEncipherment, -1, 365, "me@example.org")
	for _, order := range [][][]byte{{signP12, encP12}, {encP12, signP12}} {
		m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
		for _, p12 := range order {
			mustImport(t, m, p12)
		}
		if info := mustImport(t, m, encP12); !info.Previous || !info.Encrypts {
			t.Fatalf("import says %+v", info)
		}
		signsWith(t, m, "me@example.org", sign, 2)
		if l := m.ListIdentities(); l[0].Encrypts || !l[1].Encrypts {
			t.Fatalf("list %+v", l)
		}
		certs, _ := m.LookupRecipientCerts([]string{"me@example.org"})
		if len(certs) != 1 || !certs[0].Equal(enc) {
			t.Fatal("encrypts to the certificate that only signs")
		}
	}
}

// An import that cannot be listed leaves neither a private key nor half an entry behind.
func TestFailedImportLeavesNoKey(t *testing.T) {
	p12, cert := newOwnCert(t, -1, 365, "me@example.org")
	for _, name := range []string{"own-certs.json", "certs.json"} {
		dir, secrets := t.TempDir(), secretstore.NewMemoryStore()
		m := NewManager(dir, secrets)
		if err := os.MkdirAll(filepath.Join(dir, name+".tmp"), 0o700); err != nil { // cannot be written
			t.Fatal(err)
		}
		if _, err := m.ImportPKCS12(p12, "pw"); err == nil {
			t.Fatalf("%s: the import succeeded", name)
		}
		if len(m.ListIdentities()) != 0 || len(NewManager(dir, secrets).ListIdentities()) != 0 {
			t.Fatalf("%s: listed without a key", name)
		}
		if _, err := secrets.Get(secretKeyForOwnCert(ownCertID("me@example.org", CertFingerprint(cert)))); err == nil {
			t.Fatalf("%s: the key stays in the keychain, where nothing finds it", name)
		}
	}
}

// The list of own certificates is damaged: its copy steps in.
func TestDamagedOwnListIsRestored(t *testing.T) {
	dir, secrets := t.TempDir(), secretstore.NewMemoryStore()
	m := NewManager(dir, secrets)
	p12, cert := newOwnCert(t, -1, 365, "me@example.org")
	mustImport(t, m, p12)
	if err := os.WriteFile(m.ownPath(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	signsWith(t, NewManager(dir, secrets), "me@example.org", cert, 1)
}
