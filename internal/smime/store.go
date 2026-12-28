package smime

import (
	"bytes"
	"crypto"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/smallstep/pkcs7"
	pkcs12 "software.sslmate.com/src/go-pkcs12"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

// CertInfo is non-secret metadata for an S/MIME personal identity or contact public certificate.
type CertInfo struct {
	Email         string   `json:"email"`
	Emails        []string `json:"emails,omitempty"`
	Subject       string   `json:"subject"`
	Issuer        string   `json:"issuer"`
	Serial        string   `json:"serial"`
	Fingerprint   string   `json:"fingerprint"`
	NotBefore     string   `json:"notBefore"`
	NotAfter      string   `json:"notAfter"`
	HasPrivateKey bool     `json:"hasPrivateKey"`
	AddedAt       string   `json:"addedAt"`
	// Previous marks an own certificate that its address does not sign with (now), because it has a
	// better one: it reads the mail encrypted for it. Worked out for each list, never stored.
	Previous bool `json:"previous,omitempty"`
	// Encrypts marks a Previous one that is current for encryption: some authorities issue one
	// certificate for signing and another one for encryption. Worked out like Previous.
	Encrypts bool `json:"encrypts,omitempty"`
}

// Identity holds a loaded personal S/MIME certificate, CA chain, and private key.
type Identity struct {
	Cert  *x509.Certificate
	Chain []*x509.Certificate
	Key   crypto.PrivateKey
	Info  CertInfo
}

type storedCertRecord struct {
	Info    CertInfo `json:"info"`
	CertPEM string   `json:"certPem"`
}

type certsDiskState struct {
	// Identities are own certificates imported before 0.11.4, one per address, with the key under
	// secretKeyForIdentity. Nothing is written there any more: a second import replaced the key.
	Identities map[string]storedCertRecord `json:"identities"`
	// OwnCerts are the own certificates by ownCertID; each has its key under a name of its own.
	// They have their own file, own-certs.json: older versions drop what they do not know when they
	// save certs.json.
	OwnCerts map[string]storedCertRecord `json:"-"`
	Contacts map[string]storedCertRecord `json:"contacts"`
}

type secretIdentityBundle struct {
	KeyPEM   string   `json:"keyPem"`
	CertPEM  string   `json:"certPem"`
	ChainPEM []string `json:"chainPem,omitempty"`
}

// Manager stores S/MIME personal identities (private keys in OS Keychain / secretstore)
// and contact public certificates (on disk in certs.json).
type Manager struct {
	ownMu   sync.Mutex   // one import or deletion of own certificates at a time; taken before mu
	mu      sync.RWMutex // guards state; not held while the keychain is asked, which can take seconds
	dir     string
	secrets secretstore.Store
	state   certsDiskState
	loadErr error // a file is there but could not be read: it must not be written over
}

// NewManager creates an S/MIME certificate manager backed by dir and secretstore.
func NewManager(dir string, secrets secretstore.Store) *Manager {
	if secrets == nil {
		secrets = secretstore.NewMemoryStore()
	}
	m := &Manager{
		dir:     dir,
		secrets: secrets,
		state: certsDiskState{
			Identities: make(map[string]storedCertRecord),
			OwnCerts:   make(map[string]storedCertRecord),
			Contacts:   make(map[string]storedCertRecord),
		},
	}
	m.loadDisk()
	return m
}

func (m *Manager) diskPath() string {
	if m.dir == "" {
		return ""
	}
	return filepath.Join(m.dir, "certs.json")
}

func (m *Manager) ownPath() string {
	if m.dir == "" {
		return ""
	}
	return filepath.Join(m.dir, "own-certs.json")
}

// loadDisk takes over what the files say. What is missing or damaged there stays as it is.
func (m *Manager) loadDisk() {
	m.loadErr = nil
	orEmpty := func(recs map[string]storedCertRecord) map[string]storedCertRecord {
		if recs == nil {
			return make(map[string]storedCertRecord)
		}
		return recs
	}
	var st certsDiskState
	if m.readFile(m.diskPath(), &st) {
		m.state.Identities, m.state.Contacts = orEmpty(st.Identities), orEmpty(st.Contacts)
	}
	var own map[string]storedCertRecord
	if m.readFile(m.ownPath(), &own) {
		m.state.OwnCerts = orEmpty(own)
	}
}

func (m *Manager) readFile(p string, v any) bool {
	if p == "" {
		return false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			m.loadErr = err
		}
		return false
	}
	if json.Unmarshal(raw, v) != nil {
		// Keep the damaged file: the next save would write over it.
		if err := os.Rename(p, p+".damaged-"+time.Now().UTC().Format("20060102T150405")); err != nil {
			m.loadErr = err
		}
		return false
	}
	return true
}

// update changes the state and saves it, or changes nothing. The MCP server is another process
// with the same files, so the change is made to what they say now, not to what was read at start.
func (m *Manager) update(change func()) error {
	if m.dir == "" {
		m.mu.Lock()
		defer m.mu.Unlock()
		change()
		return nil
	}
	return config.WithFileLock(m.diskPath(), func() error {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.loadDisk()
		if m.loadErr != nil {
			return fmt.Errorf("Zertifikatsliste ist nicht lesbar: %w", m.loadErr)
		}
		before := certsDiskState{
			Identities: maps.Clone(m.state.Identities),
			OwnCerts:   maps.Clone(m.state.OwnCerts),
			Contacts:   maps.Clone(m.state.Contacts),
		}
		change()
		// Both are written out before one of them counts, or a full disk could leave half a change.
		own, err := stageFile(m.ownPath(), m.state.OwnCerts)
		var rest func() error
		if err == nil {
			rest, err = stageFile(m.diskPath(), m.state)
		}
		if err == nil {
			err = own()
		}
		if err == nil {
			err = rest()
		}
		if err != nil {
			m.state = before
		}
		return err
	})
}

// stageFile writes v next to the file p; commit puts it in place. A file that says v already is
// left alone.
func stageFile(p string, v any) (commit func() error, err error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, raw) {
		return func() error { return nil }, nil
	}
	tmp := p + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync() // or a power loss leaves an empty file under the final name
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	return func() error { return os.Rename(tmp, p) }, nil
}

func secretKeyForIdentity(email string) string {
	return "smime:id:" + strings.ToLower(strings.TrimSpace(email))
}

// ownCertID names an own certificate of an address in the state and, with its prefix, in the
// secret store.
func ownCertID(email, fingerprint string) string {
	return normEmail(email) + ":" + strings.ReplaceAll(fingerprint, ":", "")
}

func secretKeyForOwnCert(id string) string {
	return "smime:cert:" + id
}

func normEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// ownCert is an own certificate and the name its key is stored under.
type ownCert struct {
	storedCertRecord
	secret          string
	signs, encrypts bool // what the certificate may be used for
}

func newOwn(rec storedCertRecord, secret string) ownCert {
	c := ownCert{storedCertRecord: rec, secret: secret, signs: true, encrypts: true}
	if b, _ := pem.Decode([]byte(rec.CertPEM)); b != nil {
		if cert, err := x509.ParseCertificate(b.Bytes); err == nil && cert.KeyUsage != 0 {
			c.signs = cert.KeyUsage&(x509.KeyUsageDigitalSignature|x509.KeyUsageContentCommitment) != 0
			c.encrypts = cert.KeyUsage&(x509.KeyUsageKeyEncipherment|x509.KeyUsageKeyAgreement) != 0
		}
	}
	return c
}

// encryptionOrder returns the certificates the address can be encrypted to, the best one first.
func encryptionOrder(own []ownCert, now time.Time) []ownCert {
	out := slices.DeleteFunc(slices.Clone(own), func(c ownCert) bool { return !c.encrypts })
	sort.Slice(out, func(i, j int) bool { return signsRather(out[i].Info, out[j].Info, now) })
	return out
}

// ownCertsLocked returns the certificates of an own address, the one it signs with first.
func (m *Manager) ownCertsLocked(email string) []ownCert {
	em := normEmail(email)
	var out []ownCert
	for id, rec := range m.state.OwnCerts {
		if rec.Info.Email == em {
			out = append(out, newOwn(rec, secretKeyForOwnCert(id)))
		}
	}
	if rec, ok := m.state.Identities[em]; ok {
		if _, again := m.state.OwnCerts[ownCertID(em, rec.Info.Fingerprint)]; !again {
			rec.Info.Email = em
			out = append(out, newOwn(rec, secretKeyForIdentity(em)))
		}
	}
	now := time.Now()
	sort.Slice(out, func(i, j int) bool {
		if out[i].signs != out[j].signs {
			return out[i].signs
		}
		return signsRather(out[i].Info, out[j].Info, now)
	})
	enc := ""
	if order := encryptionOrder(out, now); len(order) > 0 && firstValidCert([]string{order[0].CertPEM}, now) != nil {
		enc = order[0].secret
	}
	for i := range out {
		out[i].Info.Previous = i > 0
		out[i].Info.Encrypts = i > 0 && enc != "" && enc == out[i].secret
	}
	return out
}

func (m *Manager) ownEmailsLocked() []string {
	var out []string
	for em := range m.state.Identities {
		out = append(out, em)
	}
	for _, rec := range m.state.OwnCerts {
		out = append(out, rec.Info.Email)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// signsRather reports whether an address signs with certificate a rather than b: a valid one
// before an expired one before one that is not valid yet, then the one issued later.
func signsRather(a, b CertInfo, now time.Time) bool {
	rank := func(c CertInfo) int {
		from, _ := time.Parse(time.RFC3339, c.NotBefore)
		to, _ := time.Parse(time.RFC3339, c.NotAfter)
		switch {
		case now.Before(from):
			return 0
		case now.After(to):
			return 1
		}
		return 2
	}
	switch ra, rb := rank(a), rank(b); {
	case ra != rb:
		return ra > rb
	case a.NotBefore != b.NotBefore: // RFC 3339 in UTC: sorts by time
		return a.NotBefore > b.NotBefore
	case a.AddedAt != b.AddedAt:
		return a.AddedAt > b.AddedAt
	}
	return a.Fingerprint < b.Fingerprint
}

// lostIdentity finds a key imported before 0.11.4 whose metadata got lost with certs.json.
func (m *Manager) lostIdentity(em string) (rec storedCertRecord, found bool) {
	m.mu.RLock()
	_, known := m.state.Identities[em]
	m.mu.RUnlock()
	if known {
		return rec, false
	}
	raw, err := m.secrets.Get(secretKeyForIdentity(em))
	if err != nil {
		return rec, false
	}
	var b secretIdentityBundle
	if json.Unmarshal([]byte(raw), &b) != nil {
		return rec, false
	}
	block, _ := pem.Decode([]byte(b.CertPEM))
	if block == nil {
		return rec, false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return rec, false
	}
	info := buildCertInfo(cert, true)
	info.Email = em
	return storedCertRecord{Info: info, CertPEM: b.CertPEM}, true
}

func certEmails(cert *x509.Certificate) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || !strings.Contains(s, "@") || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, em := range cert.EmailAddresses {
		add(em)
	}
	if strings.Contains(cert.Subject.CommonName, "@") {
		add(cert.Subject.CommonName)
	}
	return out
}

// CertFingerprint returns the SHA-256 fingerprint of cert as uppercase hex pairs.
func CertFingerprint(cert *x509.Certificate) string {
	if cert == nil {
		return ""
	}
	sum := sha256.Sum256(cert.Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

func buildCertInfo(cert *x509.Certificate, hasKey bool) CertInfo {
	emails := certEmails(cert)
	primary := ""
	if len(emails) > 0 {
		primary = emails[0]
	}
	subj := strings.TrimSpace(cert.Subject.CommonName)
	if subj == "" {
		subj = cert.Subject.String()
	}
	iss := strings.TrimSpace(cert.Issuer.CommonName)
	if iss == "" {
		iss = cert.Issuer.String()
	}
	return CertInfo{
		Email:         primary,
		Emails:        emails,
		Subject:       subj,
		Issuer:        iss,
		Serial:        cert.SerialNumber.Text(16),
		Fingerprint:   CertFingerprint(cert),
		NotBefore:     cert.NotBefore.UTC().Format(time.RFC3339),
		NotAfter:      cert.NotAfter.UTC().Format(time.RFC3339),
		HasPrivateKey: hasKey,
		AddedAt:       time.Now().UTC().Format(time.RFC3339),
	}
}

func encodeCertPEM(cert *x509.Certificate) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}))
}

// ImportPKCS12 decodes a .p12/.pfx bundle, stores the private key + certificate chain in
// secretstore (OS Keychain), and persists public metadata in certs.json. It never replaces another
// certificate: an address keeps all it ever had, signs with the best one and reads with all of
// them. Previous in the result says that the address signs with another one.
func (m *Manager) ImportPKCS12(p12Data []byte, password string) (CertInfo, error) {
	if len(p12Data) == 0 {
		return CertInfo{}, fmt.Errorf("leere PKCS#12-Datei")
	}
	privKey, cert, caCerts, err := pkcs12.DecodeChain(p12Data, password)
	if err != nil {
		return CertInfo{}, fmt.Errorf("PKCS#12 konnte nicht entschlüsselt werden (Passwort prüfen): %w", err)
	}
	if cert == nil || privKey == nil {
		return CertInfo{}, fmt.Errorf("PKCS#12 enthält kein vollständiges Zertifikat mit privatem Schlüssel")
	}
	emails := certEmails(cert)
	if len(emails) == 0 {
		return CertInfo{}, fmt.Errorf("Zertifikat enthält keine E-Mail-Adresse (SAN/CN)")
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(privKey)
	if err != nil {
		return CertInfo{}, fmt.Errorf("privater Schlüssel konnte nicht serialisiert werden: %w", err)
	}
	bundle := secretIdentityBundle{
		KeyPEM:  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})),
		CertPEM: encodeCertPEM(cert),
	}
	for _, ca := range signingChain(cert, caCerts) {
		bundle.ChainPEM = append(bundle.ChainPEM, encodeCertPEM(ca))
	}
	bundleRaw, err := json.Marshal(bundle)
	if err != nil {
		return CertInfo{}, err
	}
	info := buildCertInfo(cert, true)

	m.ownMu.Lock()
	defer m.ownMu.Unlock()
	for i, em := range emails {
		em = normEmail(em)
		lost, found := m.lostIdentity(em)
		id := ownCertID(em, info.Fingerprint)
		if err := m.secrets.Set(secretKeyForOwnCert(id), string(bundleRaw)); err != nil {
			return CertInfo{}, fmt.Errorf("Schlüsselbund-Fehler: %w", err)
		}
		rec := storedCertRecord{Info: info, CertPEM: bundle.CertPEM}
		rec.Info.Email, rec.Info.Previous, rec.Info.Encrypts = em, false, false
		had := false
		err := m.update(func() {
			if _, known := m.state.Identities[em]; found && !known {
				m.state.Identities[em] = lost
			}
			_, had = m.state.OwnCerts[id]
			m.state.OwnCerts[id] = rec
		})
		if err != nil {
			m.mu.RLock()
			_, listed := m.state.OwnCerts[id]
			m.mu.RUnlock()
			if !had && !listed {
				_ = m.secrets.Delete(secretKeyForOwnCert(id)) // nothing would ever find it again
			}
			return CertInfo{}, err
		}
		if i == 0 {
			m.mu.RLock()
			for _, c := range m.ownCertsLocked(em) {
				if c.Info.Fingerprint == info.Fingerprint {
					info.Previous, info.Encrypts = c.Info.Previous, c.Info.Encrypts
				}
			}
			m.mu.RUnlock()
		}
	}
	return info, nil
}

// ImportPublicCert imports a contact's public X.509 certificate (PEM, DER, or PKCS#7) for encrypting emails to them.
func (m *Manager) ImportPublicCert(data []byte) (CertInfo, error) {
	infos, err := m.ImportPublicCerts(data)
	if err != nil {
		return CertInfo{}, err
	}
	return infos[0], nil
}

// ImportPublicCerts extracts and stores one or more public recipient X.509 certificates from
// a single PEM/DER cert, a multi-certificate PEM bundle, or a PKCS#7 (.p7b/.p7c) bundle.
// Pure CA certificates without email addresses in bundles are silently skipped.
func (m *Manager) ImportPublicCerts(data []byte) ([]CertInfo, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("leere Zertifikatsdatei")
	}
	var parsed []*x509.Certificate
	rest := data
	foundPEM := false
	for {
		block, next := pem.Decode(rest)
		if block == nil {
			break
		}
		foundPEM = true
		rest = next
		switch strings.ToUpper(strings.TrimSpace(block.Type)) {
		case "CERTIFICATE", "X509 CERTIFICATE", "TRUSTED CERTIFICATE":
			if c, err := x509.ParseCertificate(block.Bytes); err == nil {
				parsed = append(parsed, c)
			}
		case "PKCS7", "CMS":
			if p7, err := pkcs7.Parse(block.Bytes); err == nil {
				parsed = append(parsed, p7.Certificates...)
			}
		}
	}
	if !foundPEM {
		if c, err := x509.ParseCertificate(data); err == nil {
			parsed = append(parsed, c)
		} else if p7, perr := pkcs7.Parse(data); perr == nil && len(p7.Certificates) > 0 {
			parsed = append(parsed, p7.Certificates...)
		} else {
			return nil, fmt.Errorf("ungültiges X.509-/PKCS#7-Zertifikat: %w", err)
		}
	}
	if len(parsed) == 0 {
		return nil, fmt.Errorf("keine gültigen Zertifikate in Datei gefunden")
	}

	found := make(map[string]storedCertRecord)
	var imported []CertInfo
	for _, cert := range parsed {
		if cert == nil {
			continue
		}
		emails := certEmails(cert)
		if len(emails) == 0 {
			// Skip CA/intermediate certificates bundled alongside end-entity certificates.
			continue
		}
		info := buildCertInfo(cert, false)
		certPEM := encodeCertPEM(cert)
		for _, em := range emails {
			recInfo := info
			recInfo.Email = em
			found[em] = storedCertRecord{
				Info:    recInfo,
				CertPEM: certPEM,
			}
			imported = append(imported, recInfo)
		}
	}
	if len(imported) == 0 {
		return nil, fmt.Errorf("Zertifikat enthält keine E-Mail-Adresse (SAN/CN)")
	}
	if err := m.update(func() { maps.Copy(m.state.Contacts, found) }); err != nil {
		return nil, err
	}
	return imported, nil
}

// CacheContactCert stores a verified sender's non-expired public certificate automatically,
// without overwriting an already-stored certificate that has a different fingerprint.
func (m *Manager) CacheContactCert(cert *x509.Certificate) {
	m.CacheContactCertFor(cert, "")
}

// CacheContactCertFor stores a verified, trusted sender's non-expired public certificate for
// fromAddr (or all matching cert emails when fromAddr is empty). It refuses to silently
// overwrite an existing stored contact certificate whose fingerprint differs, preventing
// certificate-replacement attacks on contact entries.
func (m *Manager) CacheContactCertFor(cert *x509.Certificate, fromAddr string) {
	if m == nil || cert == nil {
		return
	}
	now := time.Now()
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		return
	}
	emails := certEmails(cert)
	if len(emails) == 0 {
		return
	}
	var targets []string
	if want := strings.ToLower(strings.TrimSpace(fromAddr)); want != "" {
		for _, em := range emails {
			if em == want {
				targets = append(targets, em)
				break
			}
		}
		if len(targets) == 0 {
			return
		}
	} else {
		targets = emails
	}
	info := buildCertInfo(cert, false)
	certPEM := encodeCertPEM(cert)

	// Never silently replace an existing contact cert with a different key, and leave the file alone
	// for one that is known: this runs for each signed mail that is opened.
	unknown := func(em string) bool {
		existing, ok := m.state.Contacts[em]
		return !ok || existing.Info.Fingerprint == ""
	}
	m.mu.RLock()
	targets = slices.DeleteFunc(targets, func(em string) bool { return !unknown(em) })
	m.mu.RUnlock()
	if len(targets) == 0 {
		return
	}
	_ = m.update(func() {
		for _, em := range targets {
			if unknown(em) {
				recInfo := info
				recInfo.Email = em
				m.state.Contacts[em] = storedCertRecord{Info: recInfo, CertPEM: certPEM}
			}
		}
	})
}

// ListIdentities returns all imported personal S/MIME identities sorted by email: for each address
// the one it signs with, then the others (Previous).
func (m *Manager) ListIdentities() []CertInfo {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []CertInfo
	for _, em := range m.ownEmailsLocked() {
		for _, c := range m.ownCertsLocked(em) {
			out = append(out, c.Info)
		}
	}
	return out
}

// ListContactCerts returns all stored contact public certificates sorted by email.
func (m *Manager) ListContactCerts() []CertInfo {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]CertInfo, 0, len(m.state.Contacts))
	for _, rec := range m.state.Contacts {
		out = append(out, rec.Info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Email < out[j].Email })
	return out
}

// DeleteIdentity removes the S/MIME certificates of an own address with their keys.
func (m *Manager) DeleteIdentity(email string) error {
	return m.deleteOwn(email, "")
}

// DeleteIdentityCert removes one certificate of an own address with its key.
func (m *Manager) DeleteIdentityCert(email, fingerprint string) error {
	if fingerprint == "" {
		return nil
	}
	return m.deleteOwn(email, fingerprint)
}

// deleteOwn removes the certificate with the fingerprint, or all of the address without one.
func (m *Manager) deleteOwn(email, fingerprint string) error {
	em := normEmail(email)
	if em == "" {
		return nil
	}
	m.ownMu.Lock()
	defer m.ownMu.Unlock()
	matches := func(rec storedCertRecord) bool { return fingerprint == "" || rec.Info.Fingerprint == fingerprint }

	m.mu.RLock()
	var ids []string
	for id, rec := range m.state.OwnCerts {
		if rec.Info.Email == em && matches(rec) {
			ids = append(ids, id)
		}
	}
	old, hasOld := m.state.Identities[em]
	m.mu.RUnlock()
	hasOld = hasOld && matches(old)

	// What the keychain does not let go stays listed, so that it can be tried again.
	var firstErr error
	gone := func(name string) bool {
		err := m.secrets.Delete(name)
		if err != nil && !errors.Is(err, secretstore.ErrNotFound) {
			if firstErr == nil {
				firstErr = fmt.Errorf("Schlüsselbund-Fehler: %w", err)
			}
			return false
		}
		return true
	}
	ids = slices.DeleteFunc(ids, func(id string) bool { return !gone(secretKeyForOwnCert(id)) })
	if hasOld || fingerprint == "" {
		hasOld = gone(secretKeyForIdentity(em))
	}

	err := m.update(func() {
		for _, id := range ids {
			delete(m.state.OwnCerts, id)
		}
		if hasOld {
			delete(m.state.Identities, em)
		}
	})
	if err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// DeleteContactCert removes a contact's public certificate.
func (m *Manager) DeleteContactCert(email string) error {
	em := strings.ToLower(strings.TrimSpace(email))
	if em == "" {
		return nil
	}
	return m.update(func() { delete(m.state.Contacts, em) })
}

// HasIdentity reports whether a personal S/MIME identity exists for email.
func (m *Manager) HasIdentity(email string) bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.ownCertsLocked(email)) > 0
}

// HasContactCert reports whether a public X.509 certificate exists for email (contact or own identity).
func (m *Manager) HasContactCert(email string) bool {
	if m == nil {
		return false
	}
	em := strings.ToLower(strings.TrimSpace(email))
	m.mu.RLock()
	defer m.mu.RUnlock()
	if _, ok := m.state.Contacts[em]; ok {
		return true
	}
	return len(m.ownCertsLocked(em)) > 0
}

// LoadIdentity loads what email signs with from secretstore: private key, leaf cert and chain.
func (m *Manager) LoadIdentity(email string) (*Identity, error) {
	if m == nil {
		return nil, fmt.Errorf("S/MIME nicht initialisiert")
	}
	m.mu.RLock()
	certs := m.ownCertsLocked(email)
	m.mu.RUnlock()
	if len(certs) == 0 {
		return nil, fmt.Errorf("kein S/MIME-Zertifikat für %s installiert", normEmail(email))
	}
	return m.loadOwn(certs[0])
}

func (m *Manager) loadOwn(rec ownCert) (*Identity, error) {
	em := rec.Info.Email
	raw, err := m.secrets.Get(rec.secret)
	if err != nil {
		return nil, fmt.Errorf("S/MIME-Schlüssel für %s nicht im Schlüsselbund gefunden: %w", em, err)
	}
	var bundle secretIdentityBundle
	if err := json.Unmarshal([]byte(raw), &bundle); err != nil {
		return nil, fmt.Errorf("S/MIME-Schlüsselpaket beschädigt: %w", err)
	}
	keyBlock, _ := pem.Decode([]byte(bundle.KeyPEM))
	if keyBlock == nil {
		return nil, fmt.Errorf("ungültiger privater Schlüssel")
	}
	privKey, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("privater Schlüssel nicht lesbar: %w", err)
	}
	certBlock, _ := pem.Decode([]byte(bundle.CertPEM))
	if certBlock == nil {
		return nil, fmt.Errorf("ungültiges Zertifikat")
	}
	leaf, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("Zertifikat nicht lesbar: %w", err)
	}
	var chain []*x509.Certificate
	for _, cp := range bundle.ChainPEM {
		if b, _ := pem.Decode([]byte(cp)); b != nil {
			if ca, cerr := x509.ParseCertificate(b.Bytes); cerr == nil {
				chain = append(chain, ca)
			}
		}
	}
	return &Identity{
		Cert:  leaf,
		Chain: signingChain(leaf, chain),
		Key:   privKey,
		Info:  rec.Info,
	}, nil
}

// AllIdentities loads all own certificates, those that sign first (used for decrypting incoming mail).
func (m *Manager) AllIdentities() []*Identity {
	ids, _ := m.AllIdentitiesWithErr()
	return ids
}

// AllIdentitiesWithErr loads all installed personal S/MIME identities and surfaces any key-loading
// error when identities are registered on disk but none could be loaded from secretstore.
func (m *Manager) AllIdentitiesWithErr() ([]*Identity, error) {
	if m == nil {
		return nil, nil
	}
	var certs, previous []ownCert
	m.mu.RLock()
	for _, em := range m.ownEmailsLocked() {
		own := m.ownCertsLocked(em)
		certs, previous = append(certs, own[0]), append(previous, own[1:]...)
	}
	m.mu.RUnlock()
	certs = append(certs, previous...)
	out := make([]*Identity, 0, len(certs))
	var lastErr error
	for _, c := range certs {
		id, err := m.loadOwn(c)
		if err == nil {
			out = append(out, id)
		} else {
			lastErr = err
		}
	}
	if len(out) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return out, nil
}

// LookupRecipientCerts resolves X.509 certificates for each recipient email and returns any emails
// missing a certificate. An own address uses its own current certificate: the one collected from an
// own mail may be of a key that was replaced or deleted since.
func (m *Manager) LookupRecipientCerts(emails []string) ([]*x509.Certificate, []string) {
	if m == nil {
		return nil, emails
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	now := time.Now()
	seen := make(map[string]bool)
	var certs []*x509.Certificate
	var missing []string
	for _, raw := range emails {
		em := normEmail(raw)
		if em == "" || seen[em] {
			continue
		}
		seen[em] = true
		var candidates []string
		own := m.ownCertsLocked(em)
		for _, c := range encryptionOrder(own, now) {
			candidates = append(candidates, c.CertPEM)
		}
		if rec, ok := m.state.Contacts[em]; ok {
			candidates = append(candidates, rec.CertPEM)
		}
		for _, c := range own {
			candidates = append(candidates, c.CertPEM)
		}
		if c := firstValidCert(candidates, now); c != nil {
			certs = append(certs, c)
		} else {
			missing = append(missing, em)
		}
	}
	return certs, missing
}

func firstValidCert(pems []string, now time.Time) *x509.Certificate {
	for _, p := range pems {
		if b, _ := pem.Decode([]byte(p)); b != nil {
			if c, err := x509.ParseCertificate(b.Bytes); err == nil && !now.Before(c.NotBefore) && !now.After(c.NotAfter) {
				return c
			}
		}
	}
	return nil
}

// signingChain puts the certificates of a .p12 in the order a signature needs them: the issuer of
// leaf first, then its issuer, up to the root. Some exports (SwissSign, for one) also list the
// leaf itself among the CA certificates; signing then fails with "parent certificate cannot sign
// this kind of certificate", so the leaf, duplicates, and non-CA certificates are dropped.
func signingChain(leaf *x509.Certificate, certs []*x509.Certificate) []*x509.Certificate {
	var pool []*x509.Certificate
	for _, c := range certs {
		if c == nil || !c.IsCA || (leaf != nil && c.Equal(leaf)) || slices.ContainsFunc(pool, c.Equal) {
			continue
		}
		pool = append(pool, c)
	}
	if leaf == nil {
		return pool
	}
	now := time.Now()
	isValidNow := func(c *x509.Certificate) bool {
		return !now.Before(c.NotBefore) && !now.After(c.NotAfter)
	}
	out := make([]*x509.Certificate, 0, len(pool))
	used := make([]bool, len(pool))
	for cur := leaf; ; {
		next := -1
		for i, c := range pool {
			if !used[i] && cur.CheckSignatureFrom(c) == nil {
				if isValidNow(c) {
					next = i
					break
				}
				if next < 0 {
					next = i
				}
			}
		}
		if next < 0 {
			break
		}
		used[next] = true
		out = append(out, pool[next])
		cur = pool[next]
		if cur.CheckSignatureFrom(cur) == nil {
			break // self-signed root
		}
	}
	for i, c := range pool {
		if !used[i] {
			out = append(out, c)
		}
	}
	return out
}
