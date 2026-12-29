package pgp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/diver80/mailcove/internal/secretstore"
	"github.com/diver80/mailcove/internal/statefile"
)

const (
	maxPGPImportBytes      = 4 * 1024 * 1024
	maxPGPOnlineFetchBytes = 512 * 1024
)

// KeyInfo is non-secret metadata for a personal OpenPGP secret key or contact public key.
type KeyInfo struct {
	Email         string   `json:"email"`
	Emails        []string `json:"emails,omitempty"`
	UserID        string   `json:"userId"`
	Fingerprint   string   `json:"fingerprint"`
	KeyID         string   `json:"keyId"`
	Algorithm     string   `json:"algorithm"`
	CreatedAt     string   `json:"createdAt"`
	HasPrivateKey bool     `json:"hasPrivateKey"`
	AddedAt       string   `json:"addedAt"`
	// Previous marks an own key that its address does not sign with (now), because it has a better
	// one: it reads the mail encrypted to it. Worked out for each list, never stored.
	Previous bool `json:"previous,omitempty"`
}

type storedKeyRecord struct {
	Info        KeyInfo `json:"info"`
	PublicArmor string  `json:"publicArmor"`
	// SecretParts are the fingerprints of the primary key and subkeys whose secret is there: an
	// export of the subkeys only lacks the primary one. Empty for keys stored before 0.11.4.
	SecretParts []string `json:"secretParts,omitempty"`
}

type pgpDiskState struct {
	// Identities are own keys stored before 0.11.4, one per address, with the secret key under
	// secretKeyForIdentity. Nothing is written there any more: a second key replaced the first.
	Identities map[string]storedKeyRecord `json:"identities"`
	// OwnKeys are the own keys by ownKeyID; each has its secret under a name of its own. They have
	// their own file, own-keys.json: older versions drop what they do not know when they save
	// pgp-keys.json.
	OwnKeys  map[string]storedKeyRecord `json:"-"`
	Contacts map[string]storedKeyRecord `json:"contacts"`
}

// Manager stores OpenPGP secret identities in OS keychain / secretstore and contact public keys on disk.
type Manager struct {
	ownMu   sync.Mutex   // one import or deletion of own keys at a time; taken before mu
	mu      sync.RWMutex // guards state; not held while the keychain is asked, which can take seconds
	dir     string
	secrets secretstore.Store
	state   pgpDiskState
	loadErr error // a file is there but could not be read: it must not be written over
}

// NewManager creates an OpenPGP keyring manager backed by dir and secretstore.
func NewManager(dir string, secrets secretstore.Store) *Manager {
	if secrets == nil {
		secrets = secretstore.NewMemoryStore()
	}
	m := &Manager{
		dir:     dir,
		secrets: secrets,
		state: pgpDiskState{
			Identities: make(map[string]storedKeyRecord),
			OwnKeys:    make(map[string]storedKeyRecord),
			Contacts:   make(map[string]storedKeyRecord),
		},
	}
	m.loadDisk()
	return m
}

func (m *Manager) diskPath() string {
	if m.dir == "" {
		return ""
	}
	return filepath.Join(m.dir, "pgp-keys.json")
}

func (m *Manager) ownPath() string {
	if m.dir == "" {
		return ""
	}
	return filepath.Join(m.dir, "own-keys.json")
}

// loadDisk takes over what the files say. What is missing or damaged there stays as it is.
func (m *Manager) loadDisk() {
	m.loadErr = nil
	if m.dir == "" {
		return
	}
	orEmpty := func(recs map[string]storedKeyRecord) map[string]storedKeyRecord {
		if recs == nil {
			return make(map[string]storedKeyRecord)
		}
		return recs
	}
	var st pgpDiskState
	ok, err := statefile.Read(m.diskPath(), &st)
	if ok {
		m.state.Identities, m.state.Contacts = orEmpty(st.Identities), orEmpty(st.Contacts)
	}
	var own map[string]storedKeyRecord
	ok, ownErr := statefile.ReadBackup(m.ownPath(), &own)
	if ok {
		m.state.OwnKeys = orEmpty(own)
	}
	m.loadErr = errors.Join(err, ownErr)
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
	return statefile.Locked(m.diskPath(), func() error {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.loadDisk()
		if m.loadErr != nil {
			return fmt.Errorf("Schlüsselliste ist nicht lesbar: %w", m.loadErr)
		}
		before := pgpDiskState{
			Identities: maps.Clone(m.state.Identities),
			OwnKeys:    maps.Clone(m.state.OwnKeys),
			Contacts:   maps.Clone(m.state.Contacts),
		}
		change()
		err := statefile.Write(statefile.File{Path: m.ownPath(), Value: m.state.OwnKeys, Backup: true}, statefile.File{Path: m.diskPath(), Value: m.state})
		if err != nil {
			m.state = before
		}
		return err
	})
}

func secretKeyForIdentity(email string) string {
	return "pgp:id:" + strings.ToLower(strings.TrimSpace(email))
}

func secretPassForIdentity(email string) string {
	return "pgp:pass:" + strings.ToLower(strings.TrimSpace(email))
}

// secretParts returns the fingerprints of the primary key and subkeys whose secret is there.
func secretParts(ent *openpgp.Entity) []string {
	var parts []string
	add := func(pub *packet.PublicKey, priv *packet.PrivateKey) {
		if priv != nil && !priv.Dummy() {
			parts = append(parts, hex.EncodeToString(pub.Fingerprint))
		}
	}
	add(ent.PrimaryKey, ent.PrivateKey)
	for _, sub := range ent.Subkeys {
		add(sub.PublicKey, sub.PrivateKey)
	}
	sort.Strings(parts)
	return parts
}

// ownKeyID names an own key in the state and, with its prefix, in the secret store: its fingerprint
// and which secret parts it has. The same key with other parts, such as an export of the subkeys
// only or one without an old encryption subkey, does not replace it.
func ownKeyID(ent *openpgp.Entity) string {
	sum := sha256.Sum256([]byte(strings.Join(secretParts(ent), ",")))
	return strings.ToUpper(hex.EncodeToString(ent.PrimaryKey.Fingerprint)) + "-" + hex.EncodeToString(sum[:8])
}

// lastSigned returns when the owner changed the key last: extended it, added a subkey, revoked it.
func lastSigned(ent *openpgp.Entity) time.Time {
	var last time.Time
	if ent == nil {
		return last
	}
	add := func(sigs ...*packet.Signature) {
		for _, s := range sigs {
			if s != nil && s.CreationTime.After(last) {
				last = s.CreationTime
			}
		}
	}
	add(ent.SelfSignature)
	add(ent.Revocations...)
	for _, id := range ent.Identities {
		add(id.SelfSignature)
		add(id.Revocations...)
	}
	for _, sub := range ent.Subkeys {
		add(sub.Sig)
		add(sub.Revocations...)
	}
	return last
}

// changedAfter reports whether a says more recently than b until when the key is valid. A later
// subkey does not count: it may have been added to a copy that was not extended.
func changedAfter(a, b *openpgp.Entity) bool {
	at := func(e *openpgp.Entity) time.Time {
		if sig, _ := e.PrimarySelfSignature(); sig != nil {
			return sig.CreationTime
		}
		return time.Time{}
	}
	if ta, tb := at(a), at(b); !ta.Equal(tb) {
		return ta.After(tb)
	}
	return lastSigned(a).After(lastSigned(b))
}

// unrevokes reports whether the record is of a revoked key and ent is a copy from before that.
func (rec storedKeyRecord) unrevokes(ent *openpgp.Entity) bool {
	now := time.Now()
	before := publicEntity(rec.PublicArmor)
	return before != nil && before.Revoked(now) && !ent.Revoked(now)
}

func secretKeyForOwnKey(id string) string {
	return "pgp:key:" + id
}

// ownKeySecret is a secret key with the passphrase that protects it, stored as one entry so that
// they always belong together.
type ownKeySecret struct {
	Armor      string `json:"armor"`
	Passphrase string `json:"passphrase,omitempty"`
}

func normEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// ownKey is an own key of an address and where its secret is.
type ownKey struct {
	storedKeyRecord
	id     string // ownKeyID, or empty for one stored before 0.11.4 under its address
	ent    *openpgp.Entity
	signed time.Time // lastSigned
	bad    string    // why the address cannot sign with it now, or empty
}

// has reports whether the secret of a part of the key is there.
func (k ownKey) has(part *packet.PublicKey) bool {
	return len(k.SecretParts) == 0 || slices.Contains(k.SecretParts, hex.EncodeToString(part.Fingerprint))
}

// keyProblem says why a key must not be used any more, or nothing. There can be several copies of
// it, own ones and one among the contacts: a revocation in any of them counts, and the copy changed
// last says when it expires.
func (m *Manager) keyProblemLocked(fingerprint string, now time.Time) string {
	var newest *openpgp.Entity
	problem := ""
	for _, recs := range []map[string]storedKeyRecord{m.state.OwnKeys, m.state.Identities, m.state.Contacts} {
		for _, rec := range recs {
			if rec.Info.Fingerprint != fingerprint {
				continue
			}
			ent := publicEntity(rec.PublicArmor)
			if ent == nil {
				continue
			}
			if ent.Revoked(now) {
				_, problem = isEntityRevokedOrExpired(ent, now)
			}
			if newest == nil || changedAfter(ent, newest) {
				newest = ent
			}
		}
	}
	if problem == "" {
		_, problem = isEntityRevokedOrExpired(newest, now)
	}
	return problem
}

// ownCopiesLocked returns the keys of an own address, the one it signs with first. The same key
// can be there more than once, with other secret parts.
func (m *Manager) ownCopiesLocked(email string) []ownKey {
	em := normEmail(email)
	now := time.Now()
	problems := map[string]string{}
	var out []ownKey
	add := func(rec storedKeyRecord, id string) {
		rec.Info.Email = em
		k := ownKey{storedKeyRecord: rec, id: id, ent: publicEntity(rec.PublicArmor)}
		k.signed = lastSigned(k.ent)
		problem, known := problems[rec.Info.Fingerprint]
		if !known {
			problem = m.keyProblemLocked(rec.Info.Fingerprint, now)
			problems[rec.Info.Fingerprint] = problem
		}
		if problem == "" {
			_, problem = isEntityRevokedOrExpired(k.ent, now)
		}
		if problem == "" {
			if sk, ok := k.ent.SigningKey(now); !ok || !k.has(sk.PublicKey) {
				problem = "OpenPGP-Schlüssel kann nicht signieren"
			}
		}
		k.bad = problem
		out = append(out, k)
	}
	for id, rec := range m.state.OwnKeys {
		if slices.Contains(ownEmails(rec.Info), em) {
			add(rec, id)
		}
	}
	if rec, ok := m.state.Identities[em]; ok {
		add(rec, "")
	}
	sort.Slice(out, func(i, j int) bool { return out[i].signsRather(out[j]) })
	return out
}

// ownKeysLocked is ownCopiesLocked with each key once.
func (m *Manager) ownKeysLocked(email string) []ownKey {
	seen := map[string]bool{}
	out := slices.DeleteFunc(m.ownCopiesLocked(email), func(k ownKey) bool {
		again := seen[k.Info.Fingerprint]
		seen[k.Info.Fingerprint] = true
		return again
	})
	for i := range out {
		out[i].Info.Previous = i > 0
	}
	return out
}

// signsRather reports whether an address signs with key a rather than b: one that can, then the one
// created later; of two copies the one changed last, then the one with more secret parts.
func (a ownKey) signsRather(b ownKey) bool {
	switch {
	case (a.bad == "") != (b.bad == ""):
		return a.bad == ""
	case a.Info.CreatedAt != b.Info.CreatedAt: // RFC 3339 in UTC: sorts by time
		return a.Info.CreatedAt > b.Info.CreatedAt
	case a.Info.Fingerprint != b.Info.Fingerprint:
		return a.Info.Fingerprint < b.Info.Fingerprint
	case !a.signed.Equal(b.signed):
		return a.signed.After(b.signed)
	case len(a.SecretParts) != len(b.SecretParts):
		return len(a.SecretParts) > len(b.SecretParts)
	}
	return a.id > b.id
}

// ownEmails returns the addresses of a key, or its key ID if it has none.
func ownEmails(info KeyInfo) []string {
	if len(info.Emails) == 0 {
		return []string{normEmail(info.Email)}
	}
	return info.Emails
}

func (m *Manager) ownAddressesLocked() []string {
	var out []string
	for em := range m.state.Identities {
		out = append(out, em)
	}
	for _, rec := range m.state.OwnKeys {
		out = append(out, ownEmails(rec.Info)...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func publicEntity(armored string) *openpgp.Entity {
	el, err := openpgp.ReadArmoredKeyRing(strings.NewReader(armored))
	if err != nil || len(el) == 0 {
		return nil
	}
	return el[0]
}

// storeOwn saves a key with its secret parts next to all others.
func (m *Manager) storeOwn(ent *openpgp.Entity, passphrase string) (KeyInfo, error) {
	pubArmor, err := serializeEntityPublicArmor(ent)
	if err != nil {
		return KeyInfo{}, fmt.Errorf("Public Key serialisieren: %w", err)
	}
	info := buildKeyInfo(ent, true)
	id := ownKeyID(ent)
	parts := secretParts(ent)
	signed := lastSigned(ent)
	privArmor, err := serializeEntityPrivateArmor(ent, passphrase)
	if err != nil {
		return KeyInfo{}, fmt.Errorf("Privatschlüssel serialisieren: %w", err)
	}
	secret, err := json.Marshal(ownKeySecret{Armor: privArmor, Passphrase: passphrase})
	if err != nil {
		return KeyInfo{}, err
	}

	m.ownMu.Lock()
	defer m.ownMu.Unlock()
	m.mu.RLock()
	before, known := m.state.OwnKeys[id]
	m.mu.RUnlock()
	if known && (before.unrevokes(ent) || lastSigned(publicEntity(before.PublicArmor)).After(signed)) {
		// An old backup must not undo an extension or a revocation.
		if s, err := m.secretOf(ownKey{storedKeyRecord: before, id: id}); err == nil && s.Armor != "" {
			return m.withPrevious(before.Info), nil
		}
	}
	lost := map[string]storedKeyRecord{}
	for _, em := range ownEmails(info) {
		if rec, ok := m.lostIdentity(em); ok {
			lost[em] = rec
		}
	}
	if err := m.secrets.Set(secretKeyForOwnKey(id), string(secret)); err != nil {
		return KeyInfo{}, fmt.Errorf("Keychain speichern: %w", err)
	}
	ran, had := false, false
	err = m.update(func() {
		ran = true
		for em, rec := range lost {
			if _, known := m.state.Identities[em]; !known {
				m.state.Identities[em] = rec
			}
		}
		var there storedKeyRecord
		there, had = m.state.OwnKeys[id]
		if had && there.unrevokes(ent) {
			return // the secret is back, the revocation stays
		}
		m.state.OwnKeys[id] = storedKeyRecord{Info: info, PublicArmor: pubArmor, SecretParts: parts}
	})
	if err != nil {
		if ran && !had && !m.listedOnDisk(id) {
			_ = m.secrets.Delete(secretKeyForOwnKey(id)) // nothing would ever find it again
		}
		return KeyInfo{}, err
	}
	return m.withPrevious(info), nil
}

// withPrevious says whether the first address of the key signs with another one.
func (m *Manager) withPrevious(info KeyInfo) KeyInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, k := range m.ownKeysLocked(ownEmails(info)[0]) {
		if k.Info.Fingerprint == info.Fingerprint {
			info.Previous = k.Info.Previous
		}
	}
	return info
}

// listedOnDisk reports whether an own key is in the file, or may be.
func (m *Manager) listedOnDisk(id string) bool {
	if m.dir == "" {
		return false
	}
	var own map[string]storedKeyRecord
	_, err := statefile.ReadBackup(m.ownPath(), &own)
	_, listed := own[id]
	return listed || err != nil
}

// lostIdentity finds a key stored before 0.11.4 whose metadata got lost with pgp-keys.json.
func (m *Manager) lostIdentity(em string) (rec storedKeyRecord, found bool) {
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
	ent := publicEntity(raw) // the public parts can be read without the passphrase
	if ent == nil || ent.PrivateKey == nil {
		return rec, false
	}
	pubArmor, err := serializeEntityPublicArmor(ent)
	if err != nil {
		return rec, false
	}
	info := buildKeyInfo(ent, true)
	info.Email = em
	return storedKeyRecord{Info: info, PublicArmor: pubArmor}, true
}

func isEntityExpired(ent *openpgp.Entity, now time.Time) bool {
	if ent == nil || ent.PrimaryKey == nil {
		return true
	}
	sig, _ := ent.PrimarySelfSignature()
	if sig != nil && sig.KeyLifetimeSecs != nil && *sig.KeyLifetimeSecs > 0 {
		exp := ent.PrimaryKey.CreationTime.Add(time.Duration(*sig.KeyLifetimeSecs) * time.Second)
		if now.After(exp) {
			return true
		}
	}
	return false
}

func isEntityRevokedOrExpired(ent *openpgp.Entity, now time.Time) (bool, string) {
	if ent == nil || ent.PrimaryKey == nil {
		return true, "ungültiger OpenPGP-Schlüssel"
	}
	if ent.Revoked(now) {
		return true, "OpenPGP-Schlüssel wurde widerrufen (revoked)"
	}
	if isEntityExpired(ent, now) {
		return true, "OpenPGP-Schlüssel ist abgelaufen (expired)"
	}
	return false, ""
}

func entityEmails(ent *openpgp.Entity) (primaryEmail string, emails []string, userID string) {
	if ent == nil {
		return "", nil, ""
	}
	// Deterministic ordering: primary identity first, then sorted by identity name.
	var ordered []*openpgp.Identity
	prim := ent.PrimaryIdentity()
	if prim != nil {
		ordered = append(ordered, prim)
	}
	names := make([]string, 0, len(ent.Identities))
	for name := range ent.Identities {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		id := ent.Identities[name]
		if id == nil || id == prim {
			continue
		}
		ordered = append(ordered, id)
	}

	seen := map[string]bool{}
	for _, id := range ordered {
		if id == nil {
			continue
		}
		if len(id.Revocations) > 0 {
			continue
		}
		if userID == "" && id.Name != "" {
			userID = id.Name
		}
		if id.UserId == nil {
			continue
		}
		em := strings.ToLower(strings.TrimSpace(id.UserId.Email))
		if em == "" {
			if addr, err := mail.ParseAddress(id.Name); err == nil {
				em = strings.ToLower(strings.TrimSpace(addr.Address))
			}
		}
		if em != "" && !seen[em] {
			seen[em] = true
			if primaryEmail == "" {
				primaryEmail = em
			}
			emails = append(emails, em)
		}
	}
	return primaryEmail, emails, userID
}

func algoName(pk *packet.PublicKey) string {
	if pk == nil {
		return "OpenPGP"
	}
	switch pk.PubKeyAlgo {
	case packet.PubKeyAlgoRSA, packet.PubKeyAlgoRSASignOnly, packet.PubKeyAlgoRSAEncryptOnly:
		if bits, err := pk.BitLength(); err == nil && bits > 0 {
			return fmt.Sprintf("RSA-%d", bits)
		}
		return "RSA"
	case packet.PubKeyAlgoEdDSA:
		return "EdDSA"
	case packet.PubKeyAlgoECDSA:
		return "ECDSA"
	case packet.PubKeyAlgoECDH:
		return "ECDH"
	default:
		return "OpenPGP"
	}
}

func buildKeyInfo(ent *openpgp.Entity, hasPriv bool) KeyInfo {
	primaryEmail, emails, uid := entityEmails(ent)
	fp := strings.ToUpper(hex.EncodeToString(ent.PrimaryKey.Fingerprint[:]))
	keyID := strings.ToUpper(ent.PrimaryKey.KeyIdShortString())
	if primaryEmail == "" {
		primaryEmail = keyID
	}
	return KeyInfo{
		Email:         primaryEmail,
		Emails:        emails,
		UserID:        uid,
		Fingerprint:   fp,
		KeyID:         keyID,
		Algorithm:     algoName(ent.PrimaryKey),
		CreatedAt:     ent.PrimaryKey.CreationTime.UTC().Format(time.RFC3339),
		HasPrivateKey: hasPriv,
		AddedAt:       time.Now().UTC().Format(time.RFC3339),
	}
}

func serializeEntityPublicArmor(ent *openpgp.Entity) (string, error) {
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, openpgp.PublicKeyType, nil)
	if err != nil {
		return "", err
	}
	if err := ent.Serialize(w); err != nil {
		_ = w.Close()
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func serializeEntityPrivateArmor(ent *openpgp.Entity, passphrase string) (string, error) {
	if passphrase != "" {
		if err := ent.EncryptPrivateKeys([]byte(passphrase), nil); err != nil {
			return "", fmt.Errorf("Privatschlüssel verschlüsseln: %w", err)
		}
	}
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, openpgp.PrivateKeyType, nil)
	if err != nil {
		return "", err
	}
	// Signing again is not needed, and not possible for an export without the primary secret key.
	serr := ent.SerializePrivateWithoutSigning(w, nil)
	if serr != nil {
		_ = w.Close()
		return "", serr
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func decryptEntityPrivateKeys(ent *openpgp.Entity, passphrase string) error {
	needsDecrypt := ent.PrivateKey != nil && ent.PrivateKey.Encrypted
	if !needsDecrypt {
		for _, sub := range ent.Subkeys {
			if sub.PrivateKey != nil && sub.PrivateKey.Encrypted {
				needsDecrypt = true
				break
			}
		}
	}
	if !needsDecrypt {
		return nil
	}
	if passphrase == "" {
		return fmt.Errorf("Passwort für OpenPGP-Privatschlüssel erforderlich")
	}
	if err := ent.DecryptPrivateKeys([]byte(passphrase)); err != nil {
		return fmt.Errorf("falsches Passwort für OpenPGP-Privatschlüssel: %w", err)
	}
	return nil
}

func parseKeyRingAny(raw []byte) (openpgp.EntityList, error) {
	if len(raw) > maxPGPImportBytes {
		return nil, fmt.Errorf("OpenPGP-Schlüsseldaten überschreiten Limit von %d MB", maxPGPImportBytes/(1024*1024))
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("leerer OpenPGP-Schlüssel")
	}
	if bytes.Contains(trimmed, []byte("-----BEGIN PGP")) {
		el, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(trimmed))
		if err != nil {
			return nil, fmt.Errorf("ungültiger ASCII-Armored-PGP-Schlüssel: %w", err)
		}
		return el, nil
	}
	el, err := openpgp.ReadKeyRing(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("ungültiger binärer PGP-Schlüssel: %w", err)
	}
	return el, nil
}

// ImportKeys imports one or more ASCII-armored or binary OpenPGP public or private keys.
// Private keys are validated with passphrase (if encrypted) and saved into secretstore next to the
// ones there are: an address signs with the best one and reads with all of them.
func (m *Manager) ImportKeys(raw []byte, passphrase string) ([]KeyInfo, error) {
	entities, err := parseKeyRingAny(raw)
	if err != nil {
		return nil, err
	}
	if len(entities) == 0 {
		return nil, fmt.Errorf("keine OpenPGP-Schlüssel gefunden")
	}
	var imported []KeyInfo
	for _, ent := range entities {
		if ent.PrivateKey != nil {
			if err := decryptEntityPrivateKeys(ent, passphrase); err != nil {
				return nil, err
			}
			info, err := m.storeOwn(ent, passphrase)
			if err != nil {
				return nil, err
			}
			imported = append(imported, info)
			continue
		}

		pubArmor, err := serializeEntityPublicArmor(ent)
		if err != nil {
			return nil, fmt.Errorf("Public Key serialisieren: %w", err)
		}
		info := buildKeyInfo(ent, false)
		err = m.update(func() {
			if ent.Revoked(time.Now()) { // the own key must know it even without this contact
				for _, own := range []map[string]storedKeyRecord{m.state.OwnKeys, m.state.Identities} {
					for k, rec := range own {
						if rec.Info.Fingerprint == info.Fingerprint {
							rec.PublicArmor = pubArmor
							own[k] = rec
						}
					}
				}
			}
			for _, em := range info.Emails {
				rec := info
				rec.Email = em
				m.state.Contacts[em] = storedKeyRecord{Info: rec, PublicArmor: pubArmor}
			}
			if len(info.Emails) == 0 {
				m.state.Contacts[strings.ToLower(info.KeyID)] = storedKeyRecord{Info: info, PublicArmor: pubArmor}
			}
		})
		if err != nil {
			return nil, err
		}
		imported = append(imported, info)
	}
	return imported, nil
}

// GenerateIdentity creates a new 3072-bit RSA OpenPGP keypair for name/email and stores it in secretstore.
// Earlier keys of the address stay.
func (m *Manager) GenerateIdentity(name, email, passphrase string) (KeyInfo, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	name = strings.TrimSpace(name)
	if email == "" || !strings.Contains(email, "@") {
		return KeyInfo{}, fmt.Errorf("gültige E-Mail-Adresse für OpenPGP-Schlüssel erforderlich")
	}
	if name == "" {
		name = email
	}
	for _, bad := range []string{"(", ")", "<", ">", "\x00"} {
		name = strings.ReplaceAll(name, bad, "")
		email = strings.ReplaceAll(email, bad, "")
	}
	cfg := &packet.Config{
		DefaultHash:   crypto.SHA256,
		DefaultCipher: packet.CipherAES256,
		RSABits:       3072,
	}
	ent, err := openpgp.NewEntity(name, "", email, cfg)
	if err != nil {
		return KeyInfo{}, fmt.Errorf("OpenPGP-Schlüssel erzeugen: %w", err)
	}
	return m.storeOwn(ent, passphrase)
}

// ExportPublicKeyArmor returns the ASCII-armored public key block for a stored identity or contact email.
func (m *Manager) ExportPublicKeyArmor(email string) (string, error) {
	em := strings.ToLower(strings.TrimSpace(email))
	m.mu.RLock()
	defer m.mu.RUnlock()
	if own := m.ownCopiesLocked(em); len(own) > 0 && own[0].PublicArmor != "" {
		return own[0].PublicArmor, nil
	}
	if rec, ok := m.state.Contacts[em]; ok && rec.PublicArmor != "" {
		return rec.PublicArmor, nil
	}
	return "", fmt.Errorf("kein OpenPGP Public Key für %s vorhanden", em)
}

// ListIdentities returns the own keys sorted by email: for each address the one it signs with, then
// the others (Previous).
func (m *Manager) ListIdentities() []KeyInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []KeyInfo
	for _, em := range m.ownAddressesLocked() {
		for _, k := range m.ownKeysLocked(em) {
			out = append(out, k.Info)
		}
	}
	return out
}

func (m *Manager) ListContacts() []KeyInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]KeyInfo, 0, len(m.state.Contacts))
	for _, rec := range m.state.Contacts {
		out = append(out, rec.Info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Email < out[j].Email })
	return out
}

// DeleteIdentity removes the own keys of an address, except those that are also for an address in
// keep.
func (m *Manager) DeleteIdentity(email string, keep map[string]bool) error {
	return m.deleteOwn(email, "", keep)
}

// DeleteIdentityKey removes one own key, also for the other addresses it is for.
func (m *Manager) DeleteIdentityKey(email, fingerprint string) error {
	if fingerprint == "" {
		return nil
	}
	return m.deleteOwn(email, fingerprint, nil)
}

// deleteOwn removes the key with the fingerprint, or all of the address without one.
func (m *Manager) deleteOwn(email, fingerprint string, keep map[string]bool) error {
	em := normEmail(email)
	if em == "" {
		return nil
	}
	m.ownMu.Lock()
	defer m.ownMu.Unlock()

	m.mu.RLock()
	fps := map[string]bool{}
	if fingerprint != "" {
		fps[fingerprint] = true
	} else {
		for _, k := range m.ownKeysLocked(em) {
			fps[k.Info.Fingerprint] = true
		}
	}
	var ids, addresses, others []string
	kept := func(rec storedKeyRecord) bool {
		return slices.ContainsFunc(ownEmails(rec.Info), func(a string) bool { return keep[a] })
	}
	for _, recs := range []map[string]storedKeyRecord{m.state.OwnKeys, m.state.Identities} {
		for _, rec := range recs {
			if kept(rec) {
				delete(fps, rec.Info.Fingerprint)
			}
		}
	}
	for id, rec := range m.state.OwnKeys {
		if fps[rec.Info.Fingerprint] {
			ids = append(ids, id)
			others = append(others, ownEmails(rec.Info)...)
		}
	}
	for addr, rec := range m.state.Identities {
		if fps[rec.Info.Fingerprint] {
			addresses = append(addresses, addr)
		}
	}
	_, hasMeta := m.state.Identities[em]
	m.mu.RUnlock()
	// Secrets of older versions whose metadata got lost.
	for _, addr := range slices.Compact(slices.Sorted(slices.Values(append(others, em)))) {
		rec, ok := m.lostIdentity(addr)
		all := fingerprint == "" && addr == em && !hasMeta && !(ok && kept(rec)) // whatever is there
		if all || ok && fps[rec.Info.Fingerprint] {
			addresses = append(addresses, addr)
		}
	}

	// What the keychain does not let go stays listed, so that it can be tried again.
	var firstErr error
	gone := func(names ...string) bool {
		for _, name := range names {
			if err := m.secrets.Delete(name); err != nil && !errors.Is(err, secretstore.ErrNotFound) {
				if firstErr == nil {
					firstErr = fmt.Errorf("Schlüsselbund-Fehler: %w", err)
				}
				return false
			}
		}
		return true
	}
	ids = slices.DeleteFunc(ids, func(id string) bool { return !gone(secretKeyForOwnKey(id)) })
	addresses = slices.DeleteFunc(addresses, func(a string) bool {
		return !gone(secretKeyForIdentity(a), secretPassForIdentity(a))
	})
	err := m.update(func() {
		for _, id := range ids {
			delete(m.state.OwnKeys, id)
		}
		for _, a := range addresses {
			delete(m.state.Identities, a)
		}
	})
	if firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func (m *Manager) DeleteContact(email string) error {
	return m.update(func() { delete(m.state.Contacts, normEmail(email)) })
}

// HasIdentity reports whether there is an own key for email whose secret can be read.
func (m *Manager) HasIdentity(email string) bool {
	m.mu.RLock()
	own := m.ownCopiesLocked(email)
	m.mu.RUnlock()
	return slices.ContainsFunc(own, func(k ownKey) bool {
		secret, err := m.secretOf(k)
		return err == nil && strings.TrimSpace(secret.Armor) != ""
	})
}

func (m *Manager) secretOf(k ownKey) (ownKeySecret, error) {
	if k.id != "" {
		var s ownKeySecret
		raw, err := m.secrets.Get(secretKeyForOwnKey(k.id))
		if err == nil {
			err = json.Unmarshal([]byte(raw), &s)
		}
		return s, err
	}
	armored, err := m.secrets.Get(secretKeyForIdentity(k.Info.Email))
	pass, _ := m.secrets.Get(secretPassForIdentity(k.Info.Email))
	return ownKeySecret{Armor: armored, Passphrase: pass}, err
}

// LoadIdentity loads the key that email signs with.
func (m *Manager) LoadIdentity(email string) (*openpgp.Entity, error) {
	em := normEmail(email)
	m.mu.RLock()
	own := m.ownCopiesLocked(em)
	m.mu.RUnlock()
	if len(own) == 0 {
		return nil, fmt.Errorf("kein OpenPGP-Privatschlüssel für %s gespeichert", em)
	}
	var firstErr error
	for _, k := range own {
		err := fmt.Errorf("OpenPGP-Identität %s ungültig: %s", em, k.bad)
		if k.bad == "" {
			var ent *openpgp.Entity
			if ent, err = m.loadOwn(k); err == nil {
				// Keys of older versions do not say which secret parts they lack.
				if sk, ok := ent.SigningKey(time.Now()); ok && sk.PrivateKey != nil && !sk.PrivateKey.Dummy() {
					return ent, nil
				}
				err = fmt.Errorf("OpenPGP-Identität %s ungültig: OpenPGP-Schlüssel kann nicht signieren", em)
			}
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return nil, firstErr
}

func (m *Manager) loadOwn(k ownKey) (*openpgp.Entity, error) {
	em := k.Info.Email
	secret, err := m.secretOf(k)
	if err != nil || strings.TrimSpace(secret.Armor) == "" {
		return nil, fmt.Errorf("kein OpenPGP-Privatschlüssel für %s gespeichert", em)
	}
	el, err := openpgp.ReadArmoredKeyRing(strings.NewReader(secret.Armor))
	if err != nil {
		return nil, fmt.Errorf("OpenPGP-Identität %s nicht lesbar: %w", em, err)
	}
	if len(el) == 0 || el[0].PrivateKey == nil {
		return nil, fmt.Errorf("OpenPGP-Schlüssel für %s enthält keinen Privatschlüssel", em)
	}
	if err := decryptEntityPrivateKeys(el[0], secret.Passphrase); err != nil {
		return nil, err
	}
	return el[0], nil
}

// AllIdentities returns all own keys from secretstore for reading mail, expired and revoked ones
// too: what was encrypted to them must stay readable.
func (m *Manager) AllIdentities() []*openpgp.Entity {
	m.mu.RLock()
	var keys []ownKey
	for id, rec := range m.state.OwnKeys {
		keys = append(keys, ownKey{storedKeyRecord: rec, id: id})
	}
	for em, rec := range m.state.Identities {
		rec.Info.Email = em
		keys = append(keys, ownKey{storedKeyRecord: rec})
	}
	m.mu.RUnlock()

	seen := map[string]bool{}
	var out []*openpgp.Entity
	for _, k := range keys {
		ent, err := m.loadOwn(k)
		if err != nil {
			continue
		}
		// Copies that differ in when they expire are both needed, see AllEntities.
		if id := ownKeyID(ent) + lastSigned(ent).String(); !seen[id] {
			seen[id] = true
			out = append(out, ent)
		}
	}
	return out
}

// AllEntities returns every personal secret entity plus every known contact public key for verification & decryption.
// A signature is checked with the first copy of a key that fits it, so a revoked one comes first,
// then the one changed last: an older one would say that the key is expired.
func (m *Manager) AllEntities() openpgp.EntityList {
	all := openpgp.EntityList(m.AllIdentities())
	m.mu.RLock()
	armors := make([]string, 0, len(m.state.Contacts))
	for _, rec := range m.state.Contacts {
		if rec.PublicArmor != "" {
			armors = append(armors, rec.PublicArmor)
		}
	}
	m.mu.RUnlock()
	slices.Sort(armors)
	for _, arm := range slices.Compact(armors) { // a key with several addresses is there for each
		if el, err := openpgp.ReadArmoredKeyRing(strings.NewReader(arm)); err == nil {
			all = append(all, el...)
		}
	}
	now := time.Now()
	sort.SliceStable(all, func(i, j int) bool {
		if a, b := all[i].Revoked(now), all[j].Revoked(now); a != b {
			return a
		}
		return changedAfter(all[i], all[j])
	})
	return all
}

// LookupRecipientKeys finds valid, non-expired, non-revoked encryption-capable public OpenPGP entities
// for all recipient emails and lists missing or unusable ones. An own address uses its own current
// key: a collected public key may be of one that was replaced or deleted since.
func (m *Manager) LookupRecipientKeys(emails []string) (keys []*openpgp.Entity, missing []string) {
	seenFP := map[string]bool{}
	now := time.Now()
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, rawEm := range emails {
		em := strings.ToLower(strings.TrimSpace(rawEm))
		if em == "" {
			continue
		}
		var ent *openpgp.Entity
		usable := func(e *openpgp.Entity, has func(*packet.PublicKey) bool) bool {
			if bad, _ := isEntityRevokedOrExpired(e, now); bad {
				return false
			}
			ek, canEnc := e.EncryptionKey(now)
			return canEnc && (has == nil || has(ek.PublicKey))
		}
		for _, k := range m.ownCopiesLocked(em) {
			if m.keyProblemLocked(k.Info.Fingerprint, now) == "" && usable(k.ent, k.has) {
				ent = k.ent
				break
			}
		}
		if rec, ok := m.state.Contacts[em]; ok && ent == nil && m.keyProblemLocked(rec.Info.Fingerprint, now) == "" {
			if e := publicEntity(rec.PublicArmor); usable(e, nil) {
				ent = e
			}
		}
		if ent == nil {
			missing = append(missing, em)
			continue
		}
		fp := hex.EncodeToString(ent.PrimaryKey.Fingerprint[:])
		if !seenFP[fp] {
			seenFP[fp] = true
			keys = append(keys, ent)
		}
	}
	return keys, missing
}

var blockedOnlinePrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func isBlockedOnlineIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	for _, pfx := range blockedOnlinePrefixes {
		if pfx.Contains(addr) {
			return true
		}
	}
	return false
}

func isSafePublicDomain(dom string) bool {
	dom = strings.ToLower(strings.TrimSpace(dom))
	if dom == "" || len(dom) > 253 || strings.ContainsAny(dom, ":/\\ \t\r\n?#@[]") {
		return false
	}
	if net.ParseIP(dom) != nil {
		return false
	}
	if dom == "localhost" || strings.HasSuffix(dom, ".localhost") || strings.HasSuffix(dom, ".local") || strings.HasSuffix(dom, ".internal") {
		return false
	}
	labels := strings.Split(dom, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if len(l) == 0 || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for i := 0; i < len(l); i++ {
			ch := l[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
				return false
			}
		}
	}
	return true
}

func newSafePGPHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ipa := range ips {
				if isBlockedOnlineIP(ipa.IP) {
					return nil, fmt.Errorf("Keyserver-Ziel blockiert (private/lokale IP %s)", ipa.IP.String())
				}
			}
			for _, ipa := range ips {
				conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ipa.IP.String(), port))
				if derr == nil {
					return conn, nil
				}
				err = derr
			}
			return nil, err
		},
	}
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("zu viele Weiterleitungen beim Keyserver-Abruf")
			}
			if !strings.EqualFold(req.URL.Scheme, "https") {
				return fmt.Errorf("unsichere Weiterleitung auf %s blockiert (nur HTTPS erlaubt)", req.URL.Scheme)
			}
			return nil
		},
	}
}

func (m *Manager) importValidatedOnlinePublicKey(raw []byte, expectedEmail string) ([]KeyInfo, error) {
	entities, err := parseKeyRingAny(raw)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var imported []KeyInfo
	for _, ent := range entities {
		// Never import private keys returned by an untrusted online keyserver.
		if ent.PrivateKey != nil {
			continue
		}
		if bad, _ := isEntityRevokedOrExpired(ent, now); bad {
			continue
		}
		_, emails, _ := entityEmails(ent)
		matched := false
		for _, em := range emails {
			if strings.EqualFold(em, expectedEmail) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		pubArmor, err := serializeEntityPublicArmor(ent)
		if err != nil {
			continue
		}
		info := buildKeyInfo(ent, false)
		info.Email = expectedEmail
		info.Emails = []string{expectedEmail}
		err = m.update(func() {
			m.state.Contacts[expectedEmail] = storedKeyRecord{Info: info, PublicArmor: pubArmor}
		})
		if err != nil {
			return nil, err
		}
		imported = append(imported, info)
	}
	if len(imported) == 0 {
		return nil, fmt.Errorf("Online-Antwort enthielt keinen gültigen Public Key für %s", expectedEmail)
	}
	return imported, nil
}

// FetchOnlinePublicKey queries WKD first, then keys.openpgp.org VKS by email over HTTPS
// (only called on explicit user request) and imports the validated public key into Contacts.
func (m *Manager) FetchOnlinePublicKey(ctx context.Context, rawEmail string) ([]KeyInfo, error) {
	addr, err := mail.ParseAddress(strings.TrimSpace(rawEmail))
	if err != nil || addr == nil {
		return nil, fmt.Errorf("gültige E-Mail-Adresse erforderlich")
	}
	em := strings.ToLower(strings.TrimSpace(addr.Address))
	if strings.ContainsAny(em, " \t\r\n/\\?#") {
		return nil, fmt.Errorf("gültige E-Mail-Adresse erforderlich")
	}
	at := strings.IndexByte(em, '@')
	if at <= 0 || at == len(em)-1 {
		return nil, fmt.Errorf("gültige E-Mail-Adresse erforderlich")
	}
	local, dom := em[:at], em[at+1:]
	if !isSafePublicDomain(dom) {
		return nil, fmt.Errorf("ungültige oder nicht-öffentliche Domain %q für Online-Schlüsselsuche", dom)
	}

	client := newSafePGPHTTPClient()
	fetchBounded := func(u string) ([]byte, error) {
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if rerr != nil {
			return nil, rerr
		}
		resp, derr := client.Do(req)
		if derr != nil {
			return nil, derr
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPGPOnlineFetchBytes+1))
		if err != nil {
			return nil, err
		}
		if len(raw) > maxPGPOnlineFetchBytes {
			return nil, fmt.Errorf("Antwort vom Keyserver zu groß")
		}
		return raw, nil
	}

	// Try RFC/draft WKD direct URL first, then keys.openpgp.org VKS.
	h := sha1.Sum([]byte(local))
	zHash := zBase32Encode(h[:])
	wkdURL := fmt.Sprintf("https://%s/.well-known/openpgpkey/hu/%s?l=%s", dom, zHash, url.QueryEscape(local))
	if raw, werr := fetchBounded(wkdURL); werr == nil && len(raw) > 0 {
		if infos, ierr := m.importValidatedOnlinePublicKey(raw, em); ierr == nil && len(infos) > 0 {
			return infos, nil
		}
	}

	vksURL := "https://keys.openpgp.org/vks/v1/by-email/" + url.PathEscape(em)
	raw, verr := fetchBounded(vksURL)
	if verr != nil {
		return nil, fmt.Errorf("kein Schlüssel über WKD oder keys.openpgp.org gefunden (%v)", verr)
	}
	return m.importValidatedOnlinePublicKey(raw, em)
}

// zBase32Encode implements Phil Zimmermann's human-oriented base32 encoding used by OpenPGP WKD.
func zBase32Encode(data []byte) string {
	const alpha = "ybndrfg8ejkmcpqxot1uwisza345h769"
	var b strings.Builder
	var val, bits uint
	for _, c := range data {
		val = (val << 8) | uint(c)
		bits += 8
		for bits >= 5 {
			bits -= 5
			b.WriteByte(alpha[(val>>bits)&31])
		}
	}
	if bits > 0 {
		b.WriteByte(alpha[(val<<(5-bits))&31])
	}
	return b.String()
}
