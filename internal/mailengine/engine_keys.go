package mailengine

import (
	"context"
	"fmt"

	"github.com/diver80/mailcove/internal/pgp"
	"github.com/diver80/mailcove/internal/smime"
)

// ImportSMIMEP12File imports a personal .p12/.pfx certificate bundle from disk into the OS Keychain.
func (e *Engine) ImportSMIMEP12File(path, password string) (smime.CertInfo, error) {
	if e.smime == nil {
		return smime.CertInfo{}, fmt.Errorf("S/MIME nicht initialisiert")
	}
	raw, err := readBoundedRegularFile(expandHomePath(path), 5*1024*1024)
	if err != nil {
		return smime.CertInfo{}, err
	}
	return e.smime.ImportPKCS12(raw, password)
}

// ImportSMIMECertFile imports a contact's public .cer/.crt/.pem certificate from disk.
func (e *Engine) ImportSMIMECertFile(path string) (smime.CertInfo, error) {
	if e.smime == nil {
		return smime.CertInfo{}, fmt.Errorf("S/MIME nicht initialisiert")
	}
	raw, err := readBoundedRegularFile(expandHomePath(path), 2*1024*1024)
	if err != nil {
		return smime.CertInfo{}, err
	}
	return e.smime.ImportPublicCert(raw)
}

func (e *Engine) ListSMIMEIdentities() []smime.CertInfo {
	if e.smime == nil {
		return nil
	}
	return e.smime.ListIdentities()
}

func (e *Engine) ListSMIMEContacts() []smime.CertInfo {
	if e.smime == nil {
		return nil
	}
	return e.smime.ListContactCerts()
}

// DeleteSMIMEIdentity removes one own certificate of email with its private key.
func (e *Engine) DeleteSMIMEIdentity(email, fingerprint string) error {
	if e.smime == nil {
		return nil
	}
	return e.smime.DeleteIdentityCert(email, fingerprint)
}

func (e *Engine) DeleteSMIMEContact(email string) error {
	if e.smime == nil {
		return nil
	}
	return e.smime.DeleteContactCert(email)
}

func (e *Engine) ImportPGPKeyFile(path, passphrase string) ([]pgp.KeyInfo, error) {
	if e.pgp == nil {
		return nil, fmt.Errorf("OpenPGP nicht initialisiert")
	}
	raw, err := readBoundedRegularFile(expandHomePath(path), 4*1024*1024)
	if err != nil {
		return nil, err
	}
	return e.pgp.ImportKeys(raw, passphrase)
}

func (e *Engine) ImportPGPArmor(armored, passphrase string) ([]pgp.KeyInfo, error) {
	if e.pgp == nil {
		return nil, fmt.Errorf("OpenPGP nicht initialisiert")
	}
	return e.pgp.ImportKeys([]byte(armored), passphrase)
}

func (e *Engine) GeneratePGPKey(name, email, passphrase string) (pgp.KeyInfo, error) {
	if e.pgp == nil {
		return pgp.KeyInfo{}, fmt.Errorf("OpenPGP nicht initialisiert")
	}
	return e.pgp.GenerateIdentity(name, email, passphrase)
}

func (e *Engine) ExportPGPPublicKey(email string) (string, error) {
	if e.pgp == nil {
		return "", fmt.Errorf("OpenPGP nicht initialisiert")
	}
	return e.pgp.ExportPublicKeyArmor(email)
}

func (e *Engine) FetchPGPKeyOnline(ctx context.Context, email string) ([]pgp.KeyInfo, error) {
	if e.pgp == nil {
		return nil, fmt.Errorf("OpenPGP nicht initialisiert")
	}
	return e.pgp.FetchOnlinePublicKey(ctx, email)
}

func (e *Engine) ListPGPIdentities() []pgp.KeyInfo {
	if e.pgp == nil {
		return nil
	}
	return e.pgp.ListIdentities()
}

func (e *Engine) ListPGPContacts() []pgp.KeyInfo {
	if e.pgp == nil {
		return nil
	}
	return e.pgp.ListContacts()
}

// DeletePGPIdentity removes one own key of email with its secret parts.
func (e *Engine) DeletePGPIdentity(email, fingerprint string) error {
	if e.pgp == nil {
		return nil
	}
	return e.pgp.DeleteIdentityKey(email, fingerprint)
}

func (e *Engine) DeletePGPContact(email string) error {
	if e.pgp == nil {
		return nil
	}
	return e.pgp.DeleteContact(email)
}
