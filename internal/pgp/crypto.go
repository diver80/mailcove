package pgp

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	"github.com/emersion/go-message"

	"github.com/diver80/mailcove/internal/mimesigned"
)

const (
	maxPGPPayloadBytes   = 50 * 1024 * 1024
	maxPGPSignatureBytes = 1024 * 1024
)

// VerifyResult describes the outcome of verifying an OpenPGP signature.
type VerifyResult struct {
	Valid                 bool
	Trusted               bool
	SignerEmail           string
	SignerUserID          string
	SignerFingerprint     string
	SignerKeyID           string
	SignerAddressMismatch bool
	Error                 string
	// SignedEntity holds, for a valid RFC 3156 multipart/signed message, the exact MIME entity
	// (part 1) the signature covers, located with the renderer's own delimiter rules. Callers
	// must display this entity (not a parse of the whole raw message) under a valid badge.
	SignedEntity []byte `json:"-"`
}

func splitRawMIME(raw []byte) (outerHeaders []byte, mimeEntity []byte) {
	norm := bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	norm = bytes.ReplaceAll(norm, []byte("\n"), []byte("\r\n"))

	sep := []byte("\r\n\r\n")
	idx := bytes.Index(norm, sep)
	if idx < 0 {
		return nil, norm
	}
	hdrBlock := norm[:idx]
	bodyBlock := norm[idx+len(sep):]

	lines := bytes.Split(hdrBlock, []byte("\r\n"))
	var outer, inner [][]byte
	inInner := false
	for _, ln := range lines {
		if len(ln) > 0 && (ln[0] == ' ' || ln[0] == '\t') {
			if inInner {
				inner = append(inner, ln)
			} else {
				outer = append(outer, ln)
			}
			continue
		}
		low := strings.ToLower(string(ln))
		if strings.HasPrefix(low, "content-type:") ||
			strings.HasPrefix(low, "content-transfer-encoding:") ||
			strings.HasPrefix(low, "content-disposition:") ||
			strings.HasPrefix(low, "content-id:") ||
			strings.HasPrefix(low, "content-description:") {
			inInner = true
			inner = append(inner, ln)
		} else {
			inInner = false
			outer = append(outer, ln)
		}
	}
	if len(inner) == 0 {
		inner = [][]byte{[]byte("Content-Type: text/plain; charset=utf-8")}
	}
	var outBuf, entBuf bytes.Buffer
	for _, ln := range outer {
		outBuf.Write(ln)
		outBuf.WriteString("\r\n")
	}
	for _, ln := range inner {
		entBuf.Write(ln)
		entBuf.WriteString("\r\n")
	}
	entBuf.WriteString("\r\n")
	entBuf.Write(bodyBlock)
	return outBuf.Bytes(), entBuf.Bytes()
}

// SignMIME produces an RFC 3156 multipart/signed OpenPGP SHA-256 detached signature over rawMIME.
func SignMIME(rawMIME []byte, signer *openpgp.Entity) ([]byte, error) {
	if signer == nil || signer.PrivateKey == nil {
		return nil, fmt.Errorf("kein OpenPGP-Privatschlüssel zum Signieren")
	}
	outer, entity := splitRawMIME(rawMIME)
	var sigBuf bytes.Buffer
	cfg := &packet.Config{DefaultHash: crypto.SHA256}
	if err := openpgp.ArmoredDetachSignText(&sigBuf, signer, bytes.NewReader(entity), cfg); err != nil {
		return nil, fmt.Errorf("OpenPGP Signatur fehlgeschlagen: %w", err)
	}

	var rnd [12]byte
	_, _ = rand.Read(rnd[:])
	boundary := "mdv-pgp-" + hex.EncodeToString(rnd[:])

	var out bytes.Buffer
	out.Write(outer)
	fmt.Fprintf(&out, "Content-Type: multipart/signed; micalg=\"pgp-sha256\"; protocol=\"application/pgp-signature\"; boundary=%q\r\n", boundary)
	out.WriteString("\r\n")
	fmt.Fprintf(&out, "--%s\r\n", boundary)
	out.Write(entity)
	out.WriteString("\r\n")
	fmt.Fprintf(&out, "--%s\r\n", boundary)
	out.WriteString("Content-Type: application/pgp-signature; name=\"OpenPGPSignature.asc\"\r\n")
	out.WriteString("Content-Disposition: attachment; filename=\"OpenPGPSignature.asc\"\r\n\r\n")
	out.Write(sigBuf.Bytes())
	if !bytes.HasSuffix(sigBuf.Bytes(), []byte("\n")) {
		out.WriteString("\r\n")
	}
	fmt.Fprintf(&out, "--%s--\r\n", boundary)
	return out.Bytes(), nil
}

// EncryptMIME wraps rawMIME into an RFC 3156 multipart/encrypted message (optionally signed inside).
func EncryptMIME(rawMIME []byte, recipients []*openpgp.Entity, signer *openpgp.Entity) ([]byte, error) {
	if len(recipients) == 0 {
		return nil, fmt.Errorf("keine OpenPGP-Empfängerschlüssel zum Verschlüsseln")
	}
	outer, entity := splitRawMIME(rawMIME)

	var cipherArmored bytes.Buffer
	aw, err := armor.Encode(&cipherArmored, "PGP MESSAGE", nil)
	if err != nil {
		return nil, err
	}
	cfg := &packet.Config{
		DefaultHash:   crypto.SHA256,
		DefaultCipher: packet.CipherAES256,
	}
	ptWriter, err := openpgp.Encrypt(aw, recipients, signer, &openpgp.FileHints{IsBinary: false}, cfg)
	if err != nil {
		_ = aw.Close()
		return nil, fmt.Errorf("OpenPGP Verschlüsselung: %w", err)
	}
	if _, err := ptWriter.Write(entity); err != nil {
		_ = ptWriter.Close()
		_ = aw.Close()
		return nil, fmt.Errorf("OpenPGP Klartext schreiben: %w", err)
	}
	if err := ptWriter.Close(); err != nil {
		_ = aw.Close()
		return nil, fmt.Errorf("OpenPGP Encrypt abschließen: %w", err)
	}
	if err := aw.Close(); err != nil {
		return nil, err
	}

	var rnd [12]byte
	_, _ = rand.Read(rnd[:])
	boundary := "mdv-pgpenc-" + hex.EncodeToString(rnd[:])

	var out bytes.Buffer
	out.Write(outer)
	fmt.Fprintf(&out, "Content-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\"; boundary=%q\r\n", boundary)
	out.WriteString("\r\n")
	fmt.Fprintf(&out, "--%s\r\n", boundary)
	out.WriteString("Content-Type: application/pgp-encrypted\r\n")
	out.WriteString("Content-Description: PGP/MIME version identification\r\n\r\n")
	out.WriteString("Version: 1\r\n")
	fmt.Fprintf(&out, "--%s\r\n", boundary)
	out.WriteString("Content-Type: application/octet-stream; name=\"encrypted.asc\"\r\n")
	out.WriteString("Content-Description: OpenPGP encrypted message\r\n")
	out.WriteString("Content-Disposition: inline; filename=\"encrypted.asc\"\r\n\r\n")
	out.Write(cipherArmored.Bytes())
	if !bytes.HasSuffix(cipherArmored.Bytes(), []byte("\n")) {
		out.WriteString("\r\n")
	}
	fmt.Fprintf(&out, "--%s--\r\n", boundary)
	return out.Bytes(), nil
}

func verifyResultFromEntity(ent *openpgp.Entity, valid bool, fromEmail string, errMsg string) *VerifyResult {
	vr := &VerifyResult{
		Valid: valid,
		Error: errMsg,
	}
	if ent == nil {
		return vr
	}
	primaryEm, emails, uid := entityEmails(ent)
	vr.SignerEmail = primaryEm
	vr.SignerUserID = uid
	vr.SignerFingerprint = strings.ToUpper(hex.EncodeToString(ent.PrimaryKey.Fingerprint[:]))
	vr.SignerKeyID = strings.ToUpper(ent.PrimaryKey.KeyIdShortString())
	if valid {
		if bad, reason := isEntityRevokedOrExpired(ent, time.Now()); bad {
			vr.Valid = false
			vr.Trusted = false
			vr.Error = reason
			return vr
		}
		// Fail closed: an empty or unparseable From ("PayPal Security <>", display name only)
		// can never be bound to the signer, so it is a mismatch, not a pass.
		matched := false
		if fromEmail != "" {
			for _, em := range emails {
				if strings.EqualFold(em, fromEmail) {
					matched = true
					break
				}
			}
		}
		vr.SignerAddressMismatch = !matched
		vr.Trusted = matched
	}
	return vr
}

func readBoundedPGP(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("OpenPGP-Nutzlast überschreitet Limit von %d MB", limit/(1024*1024))
	}
	return b, nil
}

// extractDecodedTextParts decodes MIME transfer-encodings (quoted-printable/base64) for all text/plain parts.
func extractDecodedTextParts(raw []byte) [][]byte {
	entity, err := message.Read(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) {
		return nil
	}
	var out [][]byte
	var walk func(e *message.Entity, depth int)
	walk = func(e *message.Entity, depth int) {
		if e == nil || depth > 8 {
			return
		}
		ct, _, _ := e.Header.ContentType()
		ct = strings.ToLower(strings.TrimSpace(ct))
		if strings.HasPrefix(ct, "multipart/") {
			mr := e.MultipartReader()
			if mr == nil {
				return
			}
			for {
				p, perr := mr.NextPart()
				if perr != nil {
					break
				}
				walk(p, depth+1)
			}
			return
		}
		if ct == "" || ct == "text/plain" {
			if b, rerr := readBoundedPGP(e.Body, maxPGPPayloadBytes); rerr == nil && len(b) > 0 {
				out = append(out, b)
			}
		}
	}
	walk(entity, 0)
	return out
}

// HasInlinePGP reports whether raw (or its MIME-decoded text/plain parts) contains an inline PGP block.
func HasInlinePGP(raw []byte) (hasEncrypted bool, hasClearsigned bool) {
	scan := func(b []byte) {
		if bytes.Contains(b, []byte("-----BEGIN PGP MESSAGE-----")) {
			hasEncrypted = true
		}
		if bytes.Contains(b, []byte("-----BEGIN PGP SIGNED MESSAGE-----")) {
			hasClearsigned = true
		}
	}
	for _, part := range extractDecodedTextParts(raw) {
		scan(part)
	}
	if !hasEncrypted && !hasClearsigned {
		scan(raw)
	}
	return hasEncrypted, hasClearsigned
}

// extractMultipartSignedRawParts returns, for an RFC 3156 multipart/signed message, the exact
// bytes of part 1 and the decoded armored signature. Part 1 is located with the renderer's MIME
// delimiter rules (internal/mimesigned), so the verified bytes are the displayed bytes.
// isPGPSigned is false when raw is not PGP multipart/signed; err is set for malformed or
// ambiguous structures (including a third, unsigned part).
func extractMultipartSignedRawParts(raw []byte) (part1 []byte, sigAsc []byte, isPGPSigned bool, err error) {
	params, ok := mimesigned.Params(raw)
	if !ok || !strings.Contains(strings.ToLower(params["protocol"]), "pgp-signature") {
		return nil, nil, false, nil
	}
	sp, err := mimesigned.Split(raw, maxPGPSignatureBytes)
	if err != nil {
		return nil, nil, true, err
	}
	sig, err := mimesigned.TransferDecode(sp.SigHeader, sp.SigBody)
	if err != nil {
		return nil, nil, true, err
	}
	return sp.Signed, sig, true, nil
}

// toCRLF canonicalises line endings as RFC 3156 §5 requires before hashing part 1.
func toCRLF(b []byte) []byte {
	n := bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	return bytes.ReplaceAll(n, []byte("\n"), []byte("\r\n"))
}

func findMultipartEncryptedArmor(raw []byte) ([]byte, bool, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil, false, nil
	}
	ct := msg.Header.Get("Content-Type")
	mt, params, err := mime.ParseMediaType(ct)
	if err != nil {
		return nil, false, nil
	}
	if !strings.EqualFold(mt, "multipart/encrypted") || !strings.Contains(strings.ToLower(params["protocol"]), "pgp-encrypted") {
		return nil, false, nil
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, false, nil
	}
	mr := multipart.NewReader(msg.Body, boundary)
	for {
		p, perr := mr.NextPart()
		if perr != nil {
			break
		}
		b, rerr := readBoundedPGP(p, maxPGPPayloadBytes)
		if rerr != nil {
			return nil, true, rerr
		}
		if bytes.Contains(b, []byte("-----BEGIN PGP MESSAGE-----")) {
			return b, true, nil
		}
	}
	return nil, false, nil
}

// DecryptMIME decrypts PGP/MIME (multipart/encrypted, including nested/sign-then-encrypt) OR
// Inline PGP ("-----BEGIN PGP MESSAGE-----" in MIME-decoded text/plain parts).
func DecryptMIME(raw []byte, keyring openpgp.EntityList, fromEmail string) (plaintext []byte, vr *VerifyResult, isInline bool, isEncrypted bool, err error) {
	if armored, ok, ferr := findMultipartEncryptedArmor(raw); ok {
		if ferr != nil {
			return nil, nil, false, true, ferr
		}
		plain, vRes, derr := decryptArmoredBlock(armored, keyring, fromEmail)
		if derr != nil {
			return nil, nil, false, true, derr
		}
		// Handle nested multipart/encrypted (up to depth 3) and sign-then-encrypt (inner multipart/signed).
		for depth := 0; depth < 3; depth++ {
			if innerArm, innerOK, ierr := findMultipartEncryptedArmor(plain); innerOK {
				if ierr != nil {
					return nil, nil, false, true, ierr
				}
				innerPlain, innerVR, iderr := decryptArmoredBlock(innerArm, keyring, fromEmail)
				if iderr != nil {
					return nil, nil, false, true, iderr
				}
				plain = innerPlain
				if innerVR != nil {
					vRes = innerVR
				}
				continue
			}
			break
		}
		if vRes == nil {
			if innerVR, _, innerSigned := VerifyMIME(plain, fromEmail, keyring); innerSigned && innerVR != nil {
				vRes = innerVR
				// Sign-then-encrypt: show only the verified part 1, never other content of the
				// decrypted multipart/signed under the inner signature's badge.
				if innerVR.Valid && len(innerVR.SignedEntity) > 0 {
					plain = innerVR.SignedEntity
				}
			}
		}
		return plain, vRes, false, true, nil
	}

	// Scan MIME-decoded text/plain parts first so base64/quoted-printable inline PGP works reliably.
	for _, part := range extractDecodedTextParts(raw) {
		if idx := bytes.Index(part, []byte("-----BEGIN PGP MESSAGE-----")); idx >= 0 {
			plain, vRes, derr := decryptArmoredBlock(part[idx:], keyring, fromEmail)
			return plain, vRes, true, true, derr
		}
	}
	if idx := bytes.Index(raw, []byte("-----BEGIN PGP MESSAGE-----")); idx >= 0 {
		plain, vRes, derr := decryptArmoredBlock(raw[idx:], keyring, fromEmail)
		return plain, vRes, true, true, derr
	}
	return nil, nil, false, false, nil
}

func decryptArmoredBlock(armored []byte, keyring openpgp.EntityList, fromEmail string) ([]byte, *VerifyResult, error) {
	blk, err := armor.Decode(bytes.NewReader(armored))
	if err != nil {
		return nil, nil, fmt.Errorf("PGP-Armor ungültig: %w", err)
	}
	md, err := openpgp.ReadMessage(blk.Body, keyring, nil, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("PGP-Entschlüsselung fehlgeschlagen: %w", err)
	}
	plain, rerr := readBoundedPGP(md.UnverifiedBody, maxPGPPayloadBytes)
	if rerr != nil {
		return nil, nil, fmt.Errorf("PGP-Inhalt lesen: %w", rerr)
	}
	var vr *VerifyResult
	if md.IsSigned {
		var signerEnt *openpgp.Entity
		if md.SignedBy != nil && md.SignedBy.Entity != nil {
			signerEnt = md.SignedBy.Entity
		}
		valid := md.SignedBy != nil && md.SignatureError == nil
		errMsg := ""
		if md.SignatureError != nil {
			errMsg = md.SignatureError.Error()
		} else if md.SignedBy == nil {
			errMsg = fmt.Sprintf("Absender-Key (ID %X) nicht im Schlüsselbund", md.SignedByKeyId)
		}
		vr = verifyResultFromEntity(signerEnt, valid, fromEmail, errMsg)
	}
	return plain, vr, nil
}

// VerifyMIME checks an unencrypted RFC 3156 multipart/signed OR inline clearsigned OpenPGP message.
func VerifyMIME(raw []byte, fromEmail string, keyring openpgp.EntityList) (vr *VerifyResult, verifiedPlain []byte, isSigned bool) {
	if part1, sigAsc, isMultipart, perr := extractMultipartSignedRawParts(raw); isMultipart {
		if perr != nil {
			return verifyResultFromEntity(nil, false, fromEmail, perr.Error()), nil, true
		}
		canon := toCRLF(part1)
		var vr *VerifyResult
		ent, err := openpgp.CheckArmoredDetachedSignature(keyring, bytes.NewReader(canon), bytes.NewReader(sigAsc), nil)
		if err != nil {
			// Fallback: retry with normalized LF if remote sender signed without CRLF.
			lfPart := bytes.ReplaceAll(canon, []byte("\r\n"), []byte("\n"))
			if ent2, err2 := openpgp.CheckArmoredDetachedSignature(keyring, bytes.NewReader(lfPart), bytes.NewReader(sigAsc), nil); err2 == nil {
				vr = verifyResultFromEntity(ent2, true, fromEmail, "")
			} else {
				vr = verifyResultFromEntity(nil, false, fromEmail, err.Error())
			}
		} else {
			vr = verifyResultFromEntity(ent, true, fromEmail, "")
		}
		if vr.Valid {
			vr.SignedEntity = part1
		}
		return vr, nil, true
	}

	checkClearsign := func(src []byte) (*VerifyResult, []byte, bool) {
		idx := bytes.Index(src, []byte("-----BEGIN PGP SIGNED MESSAGE-----"))
		if idx < 0 {
			return nil, nil, false
		}
		blk, _ := clearsign.Decode(src[idx:])
		if blk == nil {
			return &VerifyResult{Valid: false, Error: "Clearsigned-PGP-Block beschädigt"}, nil, true
		}
		ent, err := blk.VerifySignature(keyring, nil)
		if err != nil {
			return verifyResultFromEntity(nil, false, fromEmail, err.Error()), blk.Plaintext, true
		}
		return verifyResultFromEntity(ent, true, fromEmail, ""), blk.Plaintext, true
	}

	for _, part := range extractDecodedTextParts(raw) {
		if res, plain, ok := checkClearsign(part); ok {
			return res, plain, true
		}
	}
	return checkClearsign(raw)
}
