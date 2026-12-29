package pgp

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/diver80/mailcove/internal/secretstore"
)

const me = "me@example.org"

// newOwnKey is a key created days ago (and expiring after that many days, 0 for never), as a file.
func newOwnKey(t *testing.T, email string, daysAgo, lifetime int) (string, *openpgp.Entity) {
	t.Helper()
	created := time.Now().AddDate(0, 0, -daysAgo)
	ent, err := openpgp.NewEntity("Me", "", email, &packet.Config{
		Algorithm: packet.PubKeyAlgoEdDSA, Time: func() time.Time { return created }, KeyLifetimeSecs: uint32(lifetime * 86400),
	})
	if err != nil {
		t.Fatal(err)
	}
	armored, err := serializeEntityPrivateArmor(ent, "")
	if err != nil {
		t.Fatal(err)
	}
	return armored, ent
}

func mustImport(t *testing.T, m *Manager, armored, pass string) KeyInfo {
	t.Helper()
	infos, err := m.ImportKeys([]byte(armored), pass)
	if err != nil || len(infos) != 1 {
		t.Fatalf("import: %v %+v", err, infos)
	}
	return infos[0]
}

func fingerprint(ent *openpgp.Entity) string { return buildKeyInfo(ent, false).Fingerprint }

// signsWith checks the key the address signs with and how many it has in all.
func signsWith(t *testing.T, m *Manager, want *openpgp.Entity, total int) {
	t.Helper()
	ent, err := m.LoadIdentity(me)
	if err != nil {
		t.Fatal(err)
	}
	if fingerprint(ent) != fingerprint(want) {
		t.Fatalf("signs with the key of %s", ent.PrimaryKey.CreationTime)
	}
	list := m.ListIdentities()
	if len(list) != total || list[0].Previous || list[0].Fingerprint != fingerprint(want) {
		t.Fatalf("want %d keys, the current one first: %+v", total, list)
	}
	for _, k := range list[1:] {
		if !k.Previous {
			t.Fatalf("two current keys: %+v", list)
		}
	}
}

// encryptedFor is a mail encrypted to the key at a time when it was valid.
func encryptedFor(t *testing.T, ent *openpgp.Entity) []byte {
	t.Helper()
	at := ent.PrimaryKey.CreationTime.Add(time.Hour)
	var sb strings.Builder
	w, err := openpgp.Encrypt(nopCloser{&sb}, []*openpgp.Entity{ent}, nil, nil, &packet.Config{Time: func() time.Time { return at }})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("Content-Type: text/plain\r\n\r\nsecret"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return []byte(sb.String())
}

type nopCloser struct{ *strings.Builder }

func (nopCloser) Close() error { return nil }

func readable(t *testing.T, m *Manager, ent *openpgp.Entity) bool {
	t.Helper()
	md, err := openpgp.ReadMessage(strings.NewReader(string(encryptedFor(t, ent))), m.AllEntities(), nil, nil)
	return err == nil && md.DecryptedWith.Entity != nil
}

// asBefore0114 puts a key where MailCove kept the only one of an address until 0.11.3.
func asBefore0114(t *testing.T, m *Manager, armored string, ent *openpgp.Entity) {
	t.Helper()
	pub, err := serializeEntityPublicArmor(ent)
	if err != nil {
		t.Fatal(err)
	}
	_ = m.secrets.Set(secretKeyForIdentity(me), armored)
	if err := m.update(func() {
		m.state.Identities[me] = storedKeyRecord{Info: buildKeyInfo(ent, true), PublicArmor: pub}
	}); err != nil {
		t.Fatal(err)
	}
}

// A new key must not take the one away that opens all earlier mail, whether imported or generated.
// An expired one still reads.
func TestNewKeyKeepsTheOldOne(t *testing.T) {
	dir, secrets := t.TempDir(), secretstore.NewMemoryStore()
	m := NewManager(dir, secrets)
	oldFile, old := newOwnKey(t, me, 400, 365)
	newFile, renewed := newOwnKey(t, me, 10, 0)
	mustImport(t, m, oldFile, "")
	if info := mustImport(t, m, newFile, ""); info.Previous {
		t.Fatal("the new key is taken for an earlier one")
	}
	m = NewManager(dir, secrets) // after a restart
	signsWith(t, m, renewed, 2)
	if !readable(t, m, old) || !readable(t, m, renewed) {
		t.Fatal("a key is lost")
	}

	// The old file again changes nothing.
	if info := mustImport(t, m, oldFile, ""); !info.Previous {
		t.Fatal("the expired key would sign")
	}
	signsWith(t, m, renewed, 2)

	info, err := m.GenerateIdentity("Me", me, "pass")
	if err != nil {
		t.Fatal(err)
	}
	if l := m.ListIdentities(); len(l) != 3 || l[0].Fingerprint != info.Fingerprint {
		t.Fatalf("the generated key signs: %+v", l)
	}
	if !readable(t, m, old) || !readable(t, m, renewed) {
		t.Fatal("generating a key lost another one")
	}

	// Deleting one leaves the others.
	if err := m.DeleteIdentityKey(me, info.Fingerprint); err != nil {
		t.Fatal(err)
	}
	signsWith(t, m, renewed, 2)
	if err := m.DeleteIdentityKey(me, fingerprint(old)); err != nil {
		t.Fatal(err)
	}
	signsWith(t, m, renewed, 1)
	if readable(t, m, old) {
		t.Fatal("the deleted key still reads")
	}
	if err := m.DeleteIdentity(me, nil); err != nil {
		t.Fatal(err)
	}
	if m.HasIdentity(me) || readable(t, m, renewed) {
		t.Fatal("a key is left after removing the address")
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

// The key of an update from 0.11.3 stays, whatever the keychain says meanwhile, also when the list
// of keys got damaged.
func TestNewKeyKeepsTheKeyOfAnOlderVersion(t *testing.T) {
	for _, tc := range []struct{ locked, damaged bool }{{}, {locked: true}, {damaged: true}} {
		dir, store := t.TempDir(), &lockedStore{Store: secretstore.NewMemoryStore()}
		m := NewManager(dir, store)
		oldFile, old := newOwnKey(t, me, 400, 365)
		newFile, renewed := newOwnKey(t, me, 10, 0)
		asBefore0114(t, m, oldFile, old)
		if tc.damaged {
			if err := os.WriteFile(m.diskPath(), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		m = NewManager(dir, store)
		store.locked = tc.locked
		mustImport(t, m, newFile, "")
		store.locked = false
		m = NewManager(dir, store)
		signsWith(t, m, renewed, 2)
		if !readable(t, m, old) {
			t.Fatalf("%+v: the old key is lost", tc)
		}
		if err := m.DeleteIdentityKey(me, fingerprint(old)); err != nil {
			t.Fatal(err)
		}
		signsWith(t, m, renewed, 1)
		if readable(t, m, old) {
			t.Fatalf("%+v: the old key is still there after deleting it", tc)
		}
	}
}

// An export of the same key without one of its subkeys does not replace the complete one.
func TestPartialExportDoesNotReplaceTheKey(t *testing.T) {
	m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	file, ent := newOwnKey(t, me, 10, 0)
	mustImport(t, m, file, "")
	stripped := *ent
	stripped.Subkeys = nil
	part, err := serializeEntityPrivateArmor(&stripped, "")
	if err != nil {
		t.Fatal(err)
	}
	mustImport(t, m, part, "")
	if !readable(t, m, ent) {
		t.Fatal("the encryption subkey is lost")
	}
	if l := m.ListIdentities(); len(l) != 1 {
		t.Fatalf("the same key is listed twice: %+v", l)
	}
	if err := m.DeleteIdentityKey(me, fingerprint(ent)); err != nil {
		t.Fatal(err)
	}
	if len(m.AllIdentities()) != 0 {
		t.Fatal("a part of the deleted key is left")
	}
}

// The MCP server has read the files long before: what it saves must not undo an import, and an
// older version does not know own-keys.json.
func TestAnotherProcessKeepsTheKeys(t *testing.T) {
	dir, secrets := t.TempDir(), secretstore.NewMemoryStore()
	other := NewManager(dir, secrets)
	app := NewManager(dir, secrets)
	file, ent := newOwnKey(t, me, 10, 0)
	mustImport(t, app, file, "")
	_, friend := newOwnKey(t, "friend@example.org", 10, 0)
	pub, err := serializeEntityPublicArmor(friend)
	if err != nil {
		t.Fatal(err)
	}
	mustImport(t, other, pub, "")
	app = NewManager(dir, secrets)
	signsWith(t, app, ent, 1)
	if len(app.ListContacts()) != 1 {
		t.Fatal("the contact is missing")
	}
	if err := os.WriteFile(app.diskPath(), []byte(`{"identities":{},"contacts":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	signsWith(t, NewManager(dir, secrets), ent, 1)
}

// The copy for oneself uses the current key, not one collected before.
func TestEncryptingToOneselfUsesTheCurrentKey(t *testing.T) {
	m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	_, old := newOwnKey(t, me, 100, 0)
	pub, err := serializeEntityPublicArmor(old)
	if err != nil {
		t.Fatal(err)
	}
	mustImport(t, m, pub, "")
	file, current := newOwnKey(t, me, 10, 0)
	mustImport(t, m, file, "")
	keys, missing := m.LookupRecipientKeys([]string{"Me@example.org"})
	if len(missing) != 0 || len(keys) != 1 || fingerprint(keys[0]) != fingerprint(current) {
		t.Fatalf("missing %v, keys %d", missing, len(keys))
	}
}

// An import that cannot be listed leaves neither a secret nor half an entry behind.
func TestFailedImportLeavesNoSecret(t *testing.T) {
	file, ent := newOwnKey(t, me, 10, 0)
	id := ownKeyID(ent)
	for _, name := range []string{"own-keys.json", "pgp-keys.json"} {
		dir, secrets := t.TempDir(), secretstore.NewMemoryStore()
		m := NewManager(dir, secrets)
		if err := os.MkdirAll(filepath.Join(dir, name+".tmp"), 0o700); err != nil { // cannot be written
			t.Fatal(err)
		}
		if _, err := m.ImportKeys([]byte(file), ""); err == nil {
			t.Fatalf("%s: the import succeeded", name)
		}
		if len(m.ListIdentities()) != 0 || len(NewManager(dir, secrets).ListIdentities()) != 0 {
			t.Fatalf("%s: listed without a secret", name)
		}
		if _, err := secrets.Get(secretKeyForOwnKey(id)); err == nil {
			t.Fatalf("%s: the secret stays where nothing finds it", name)
		}
	}
}

func privateArmor(t *testing.T, ent *openpgp.Entity, resign bool) string {
	t.Helper()
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, openpgp.PrivateKeyType, nil)
	if err == nil && resign {
		err = ent.SerializePrivate(w, nil)
	} else if err == nil {
		err = ent.SerializePrivateWithoutSigning(w, nil)
	}
	if err != nil || w.Close() != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// extended is the same key without an end, changed an hour ago, on demand with another subkey.
func extended(t *testing.T, file string, subkey bool) (string, *openpgp.Entity) {
	t.Helper()
	ent := publicEntity(file)
	never := uint32(0)
	for _, id := range ent.Identities {
		id.SelfSignature.KeyLifetimeSecs, id.SelfSignature.CreationTime = &never, time.Now().Add(-time.Hour)
	}
	if ent.SelfSignature != nil {
		ent.SelfSignature.KeyLifetimeSecs = &never
	}
	for i := range ent.Subkeys {
		ent.Subkeys[i].Sig.KeyLifetimeSecs = &never
	}
	if subkey {
		if err := ent.AddEncryptionSubkey(&packet.Config{Algorithm: packet.PubKeyAlgoEdDSA}); err != nil {
			t.Fatal(err)
		}
	}
	out := privateArmor(t, ent, true)
	return out, publicEntity(out)
}

func signatureValid(t *testing.T, m *Manager, signer *openpgp.Entity) {
	t.Helper()
	raw, err := SignMIME([]byte("From: me@example.org\r\nContent-Type: text/plain\r\n\r\nhi\r\n"), signer)
	if err != nil {
		t.Fatal(err)
	}
	for range 20 { // maps have no order
		if vr, _, _ := VerifyMIME(raw, me, m.AllEntities()); vr == nil || !vr.Valid {
			t.Fatalf("a valid signature is refused: %+v", vr)
		}
	}
}

// An extended key, with or without a new subkey, signs and verifies although the expired copy is
// still there, and an old backup does not make it expire again.
func TestExtendedKeyCounts(t *testing.T) {
	for _, subkey := range []bool{false, true} {
		m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
		oldFile, old := newOwnKey(t, me, 400, 365)
		mustImport(t, m, oldFile, "")
		if _, err := m.LoadIdentity(me); err == nil {
			t.Fatal("signs with an expired key")
		}
		file, ent := extended(t, oldFile, subkey)
		mustImport(t, m, file, "")
		mustImport(t, m, oldFile, "")
		signsWith(t, m, ent, 1)
		signer, err := m.LoadIdentity(me)
		if err != nil {
			t.Fatal(err)
		}
		signatureValid(t, m, signer)
		if keys, _ := m.LookupRecipientKeys([]string{me}); len(keys) != 1 {
			t.Fatal("cannot encrypt to the extended key")
		}
		if !readable(t, m, old) {
			t.Fatal("the old mail cannot be read")
		}
	}
}

// The expired own copy does not hide the extended public key among the contacts.
func TestExtendedContactCopyVerifies(t *testing.T) {
	m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	oldFile, _ := newOwnKey(t, me, 400, 365)
	_, ent := extended(t, oldFile, false)
	pub, err := serializeEntityPublicArmor(ent)
	if err != nil {
		t.Fatal(err)
	}
	mustImport(t, m, pub, "")
	mustImport(t, m, oldFile, "")
	signatureValid(t, m, ent)
}

// A revoked key is not used any more, whichever copies there are, but it still reads.
func TestRevocationCountsForAllCopies(t *testing.T) {
	for _, where := range []string{"0.11.3", "same parts", "other parts", "contact"} {
		m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
		file, ent := newOwnKey(t, me, 10, 0)
		if where == "0.11.3" {
			asBefore0114(t, m, file, ent)
		} else {
			mustImport(t, m, file, "")
		}
		revoked := publicEntity(file)
		if where == "other parts" {
			if err := revoked.AddEncryptionSubkey(&packet.Config{Algorithm: packet.PubKeyAlgoEdDSA}); err != nil {
				t.Fatal(err)
			}
		}
		if err := revoked.RevokeKey(packet.KeyCompromised, "", nil); err != nil {
			t.Fatal(err)
		}
		if where == "contact" {
			pub, err := serializeEntityPublicArmor(revoked)
			if err != nil {
				t.Fatal(err)
			}
			mustImport(t, m, pub, "")
		} else {
			mustImport(t, m, privateArmor(t, revoked, false), "")
		}
		mustImport(t, m, file, "") // the backup from before
		if _, err := m.LoadIdentity(me); err == nil {
			t.Fatalf("%s: signs with a revoked key", where)
		}
		if keys, _ := m.LookupRecipientKeys([]string{me}); len(keys) != 0 {
			t.Fatalf("%s: encrypts to a revoked key", where)
		}
		if !readable(t, m, ent) {
			t.Fatalf("%s: the old mail cannot be read", where)
		}
	}
}

// A newer key that cannot sign, or whose secret is missing, leaves signing to the older one.
func TestKeyThatCannotSignLeavesItToAnother(t *testing.T) {
	m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	file, ent := newOwnKey(t, me, 100, 0)
	mustImport(t, m, file, "")
	other, _ := newOwnKey(t, me, 10, 0)
	noSign := publicEntity(other)
	for _, id := range noSign.Identities {
		id.SelfSignature.FlagSign = false
	}
	if noSign.SelfSignature != nil {
		noSign.SelfSignature.FlagSign = false
	}
	mustImport(t, m, privateArmor(t, noSign, true), "")
	signsWith(t, m, ent, 2)

	third, lostEnt := newOwnKey(t, me, 5, 0)
	mustImport(t, m, third, "")
	_ = m.secrets.Delete(secretKeyForOwnKey(ownKeyID(lostEnt)))
	signer, err := m.LoadIdentity(me)
	if err != nil || fingerprint(signer) != fingerprint(ent) || !m.HasIdentity(me) {
		t.Fatalf("no other key steps in: %v", err)
	}
}

// Removing an account keeps the keys that another one still uses.
func TestSharedKeyStaysForTheOtherAddress(t *testing.T) {
	m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	file, _ := newOwnKey(t, me, 10, 0)
	ent := publicEntity(file)
	if err := ent.AddUserId("Me", "", "work@example.org", nil); err != nil {
		t.Fatal(err)
	}
	mustImport(t, m, privateArmor(t, ent, false), "")
	if err := m.DeleteIdentity("work@example.org", map[string]bool{me: true}); err != nil {
		t.Fatal(err)
	}
	if !m.HasIdentity(me) {
		t.Fatal("the key is gone for the other address")
	}
	if err := m.DeleteIdentity(me, nil); err != nil {
		t.Fatal(err)
	}
	if len(m.AllIdentities()) != 0 {
		t.Fatal("the key is still there")
	}
}

// The list of keys is damaged: its copy steps in. If it cannot be read, an import fails without
// touching the secret that is there.
func TestDamagedOrUnreadableListKeepsTheKeys(t *testing.T) {
	dir, secrets := t.TempDir(), secretstore.NewMemoryStore()
	m := NewManager(dir, secrets)
	file, ent := newOwnKey(t, me, 10, 0)
	mustImport(t, m, file, "")
	if err := os.WriteFile(m.ownPath(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	signsWith(t, NewManager(dir, secrets), ent, 1)

	// A folder in its place cannot be read as a file, on any system.
	mustImport(t, NewManager(dir, secrets), file, "")
	aside := m.ownPath() + ".aside"
	if err := os.Rename(m.ownPath(), aside); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(m.ownPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := NewManager(dir, secrets).ImportKeys([]byte(file), ""); err == nil {
		t.Fatal("the import succeeded")
	}
	if err := os.Remove(m.ownPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(aside, m.ownPath()); err != nil {
		t.Fatal(err)
	}
	m = NewManager(dir, secrets)
	signsWith(t, m, ent, 1)
}

// dummyPrimary is the stand-in GnuPG exports for a primary secret key that is kept elsewhere.
func dummyPrimary(t *testing.T, ent *openpgp.Entity) *packet.PrivateKey {
	t.Helper()
	var pub bytes.Buffer
	if err := ent.PrimaryKey.Serialize(&pub); err != nil {
		t.Fatal(err)
	}
	body := append(bytes.Clone(pub.Bytes()[2:]), 254, 7, 101, 8, 'G', 'N', 'U', 1)
	p, err := packet.NewReader(bytes.NewReader(append([]byte{0xC0 | 5, byte(len(body))}, body...))).Next()
	if err != nil {
		t.Fatal(err)
	}
	return p.(*packet.PrivateKey)
}

// "gpg --export-secret-subkeys" reads mail; the complete key takes over later.
func TestSubkeyExportReadsAndDoesNotSign(t *testing.T) {
	m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	file, ent := newOwnKey(t, me, 10, 0)
	part := publicEntity(file)
	part.PrivateKey = dummyPrimary(t, part)
	mustImport(t, m, privateArmor(t, part, false), "")
	if !readable(t, m, ent) {
		t.Fatal("the subkey does not read")
	}
	if _, err := m.LoadIdentity(me); err == nil {
		t.Fatal("signs without the primary secret key")
	}
	mustImport(t, m, file, "")
	signsWith(t, m, ent, 1)
}

// An unlisted secret of an older version goes with the key it belongs to.
func TestDeletingFindsTheUnlistedOldSecret(t *testing.T) {
	dir, store := t.TempDir(), &lockedStore{Store: secretstore.NewMemoryStore()}
	m := NewManager(dir, store)
	file, ent := newOwnKey(t, me, 10, 0)
	asBefore0114(t, m, file, ent)
	if err := os.WriteFile(m.diskPath(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m = NewManager(dir, store)
	store.locked = true
	mustImport(t, m, file, "")
	store.locked = false
	if err := m.DeleteIdentityKey(me, fingerprint(ent)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(secretKeyForIdentity(me)); err == nil {
		t.Fatal("a copy of the deleted key is left")
	}
}

// A revocation stays, however old it is: GnuPG makes the certificate for it together with the key.
func TestOldBackupDoesNotUndoARevocation(t *testing.T) {
	for _, tc := range []struct{ locked, changedLater bool }{{}, {locked: true}, {changedLater: true}} {
		store := &lockedStore{Store: secretstore.NewMemoryStore()}
		m := NewManager(t.TempDir(), store)
		file, ent := newOwnKey(t, me, 10, 0)
		revoked := publicEntity(file)
		created := ent.PrimaryKey.CreationTime
		if err := revoked.RevokeKey(packet.KeyCompromised, "", &packet.Config{Time: func() time.Time { return created }}); err != nil {
			t.Fatal(err)
		}
		mustImport(t, m, privateArmor(t, revoked, false), "")
		if tc.changedLater {
			file, _ = extended(t, file, false)
		}
		store.locked = tc.locked
		mustImport(t, m, file, "")
		store.locked = false
		if _, err := m.LoadIdentity(me); err == nil {
			t.Fatalf("%+v: signs with a revoked key", tc)
		}
		if keys, _ := m.LookupRecipientKeys([]string{me}); len(keys) != 0 {
			t.Fatalf("%+v: encrypts to a revoked key", tc)
		}
		if !readable(t, m, ent) {
			t.Fatalf("%+v: the old mail cannot be read", tc)
		}
	}
}

// A revocation learned from the public key stays when that contact goes.
func TestRevocationOutlivesTheContact(t *testing.T) {
	m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	file, _ := newOwnKey(t, me, 10, 0)
	mustImport(t, m, file, "")
	revoked := publicEntity(file)
	if err := revoked.RevokeKey(packet.KeyCompromised, "", nil); err != nil {
		t.Fatal(err)
	}
	pub, err := serializeEntityPublicArmor(revoked)
	if err != nil {
		t.Fatal(err)
	}
	mustImport(t, m, pub, "")
	if err := m.DeleteContact(me); err != nil {
		t.Fatal(err)
	}
	if _, err := m.LoadIdentity(me); err == nil {
		t.Fatal("signs with a revoked key")
	}
}

// A subkey added later to a copy that was not extended does not end the extended key.
func TestLaterSubkeyDoesNotEndTheExtendedKey(t *testing.T) {
	m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	oldFile, _ := newOwnKey(t, me, 400, 365)
	file, ent := extended(t, oldFile, false)
	mustImport(t, m, file, "")
	other := publicEntity(oldFile)
	if err := other.AddEncryptionSubkey(&packet.Config{Algorithm: packet.PubKeyAlgoEdDSA}); err != nil {
		t.Fatal(err)
	}
	mustImport(t, m, privateArmor(t, other, false), "")
	signsWith(t, m, ent, 1)
	signatureValid(t, m, publicEntity(file))
}

// A subkey export stored by an older version does not say so; the complete older key signs.
func TestOldSubkeyExportLeavesSigningToAnother(t *testing.T) {
	m := NewManager(t.TempDir(), secretstore.NewMemoryStore())
	file, ent := newOwnKey(t, me, 100, 0)
	newer, newerEnt := newOwnKey(t, me, 10, 0)
	part := publicEntity(newer)
	part.PrivateKey = dummyPrimary(t, part)
	asBefore0114(t, m, privateArmor(t, part, false), newerEnt)
	mustImport(t, m, file, "")
	signer, err := m.LoadIdentity(me)
	if err != nil || fingerprint(signer) != fingerprint(ent) {
		t.Fatalf("the complete key does not sign: %v", err)
	}
}
