package mailengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/pgp"
	"github.com/diver80/mailcove/internal/smime"
)

// AttachmentPreviewData carries decoded attachment bytes for in-app preview.
type AttachmentPreviewData struct {
	Name        string
	ContentType string
	Data        []byte
	ParsedEML   *ParsedMessage
}

func (e *Engine) getOrFetchStoredMessage(ctx context.Context, msgID string) (StoredMessage, error) {
	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return StoredMessage{}, fmt.Errorf("not_found: Nachricht %q", msgID)
	}
	if len(m.RawEML) == 0 {
		acc, ok := e.findAccount(m.AccountID)
		if !ok {
			return StoredMessage{}, fmt.Errorf("Konto nicht gefunden")
		}
		fetched, ferr := e.fetchMessageBodyIMAP(ctx, acc, m)
		if ferr != nil {
			return StoredMessage{}, ferr
		}
		m = fetched
	}
	return m, nil
}

const (
	attachmentCacheMaxAge      = time.Hour
	decryptedAttachmentsSubdir = "decrypted"
)

func isMobileAttachmentPlatform() bool {
	return runtime.GOOS == "android" || runtime.GOOS == "ios"
}

func mobileAttachmentsCacheDir() string {
	if cache, err := os.UserCacheDir(); err == nil && cache != "" {
		return filepath.Join(cache, "mailcove-attachments")
	}
	return filepath.Join(os.TempDir(), "mailcove-attachments")
}

// cleanupAttachmentCacheDir removes files older than maxAge from cacheDir (and its decrypted
// subfolder). When wipeDecrypted is true (e.g. at engine start), the entire decrypted subfolder
// is removed immediately so decrypted S/MIME/PGP attachments never persist across app sessions.
func cleanupAttachmentCacheDir(cacheDir string, maxAge time.Duration, wipeDecrypted bool) {
	if cacheDir == "" {
		return
	}
	decDir := filepath.Join(cacheDir, decryptedAttachmentsSubdir)
	if wipeDecrypted {
		_ = os.RemoveAll(decDir)
	}
	pruneDir := func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		cutoff := time.Now().Add(-maxAge)
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			if info, err := ent.Info(); err == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(dir, ent.Name()))
			}
		}
	}
	pruneDir(cacheDir)
	if !wipeDecrypted {
		pruneDir(decDir)
	}
}

func cleanupMobileAttachmentCache(wipeDecrypted bool) {
	cleanupAttachmentCacheDir(mobileAttachmentsCacheDir(), attachmentCacheMaxAge, wipeDecrypted)
}

func writableDownloadsDirFor(decrypted bool) (string, error) {
	var downloadsDir string
	if isMobileAttachmentPlatform() {
		base := mobileAttachmentsCacheDir()
		cleanupAttachmentCacheDir(base, attachmentCacheMaxAge, false)
		downloadsDir = base
		if decrypted {
			downloadsDir = filepath.Join(base, decryptedAttachmentsSubdir)
		}
		if err := os.MkdirAll(downloadsDir, 0o700); err != nil {
			return "", err
		}
		return downloadsDir, nil
	}
	downloadsDir = os.TempDir()
	if home, err := os.UserHomeDir(); err == nil {
		downloadsDir = filepath.Join(home, "Downloads")
	}
	if err := os.MkdirAll(downloadsDir, 0o755); err != nil {
		fallback, ferr := os.MkdirTemp("", "mailcove-attachments-*")
		if ferr != nil {
			return "", err
		}
		downloadsDir = fallback
	}
	return downloadsDir, nil
}

func writeBytesToDownloads(safeName string, data []byte) (string, error) {
	return writeBytesToDownloadsWithOptions(safeName, data, false)
}

func writeBytesToDownloadsWithOptions(safeName string, data []byte, decrypted bool) (string, error) {
	dir, err := writableDownloadsDirFor(decrypted)
	if err != nil {
		return "", err
	}
	return writeBytesToDir(dir, safeName, data)
}

func writeBytesToDir(dir, safeName string, data []byte) (string, error) {
	target, f, err := createUniqueFile(dir, safeName)
	if err != nil {
		return "", fmt.Errorf("Datei speichern: %w", err)
	}
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		_ = os.Remove(target)
		return "", fmt.Errorf("Datei speichern: %w", werr)
	}
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(target)
		return "", fmt.Errorf("Datei speichern: %w", cerr)
	}
	// Best-effort OS download quarantine (macOS com.apple.quarantine, Windows Zone.Identifier).
	_ = markFileQuarantined(target)
	return target, nil
}

// decryptedMessageRaw returns the in-memory decrypted (or opaque-signature-unwrapped) RFC 5322
// MIME bytes for an S/MIME or OpenPGP message, without ever persisting plaintext to SQLite.
func (e *Engine) decryptedMessageRaw(m StoredMessage) []byte {
	raw, _ := e.decryptedMessageRawFlag(m)
	return raw
}

// decryptedMessageRawFlag returns the in-memory decrypted (or opaque-signature-unwrapped) RFC 5322
// MIME bytes along with whether S/MIME or OpenPGP decryption occurred.
func (e *Engine) decryptedMessageRawFlag(m StoredMessage) ([]byte, bool) {
	if len(m.RawEML) == 0 {
		return nil, false
	}
	parsed, _ := ParseRawMessage(m.RawEML)
	fromAddr := ""
	if addrs := ExtractAddresses([]string{m.From}); len(addrs) > 0 {
		fromAddr = strings.ToLower(strings.TrimSpace(addrs[0]))
	}
	hasInlinePGPEnc, _ := pgp.HasInlinePGP(m.RawEML)
	if (parsed.IsPGP || hasInlinePGPEnc) && (parsed.Encrypted || hasInlinePGPEnc) && e.pgp != nil {
		if dec, _, _, isEnc, err := pgp.DecryptMIME(m.RawEML, e.pgp.AllEntities(), fromAddr); err == nil && isEnc && len(dec) > 0 {
			return dec, true
		}
	}
	if parsed.Encrypted && e.smime != nil {
		if ids, err := e.smime.AllIdentitiesWithErr(); err == nil && len(ids) > 0 {
			if dec, _, derr := smime.DecryptMIME(m.RawEML, ids, nil); derr == nil && len(dec) > 0 {
				return dec, true
			}
		}
	}
	if parsed.Signed && e.smime != nil {
		if _, inner, _ := smime.VerifyMIME(m.RawEML, nil); len(inner) > 0 {
			return inner, false
		}
	}
	return m.RawEML, false
}

func (e *Engine) extractMessageAttachment(m StoredMessage, partName, filename string) (string, string, []byte, error) {
	name, ct, data, _, err := e.extractMessageAttachmentWithFlag(m, partName, filename)
	return name, ct, data, err
}

func (e *Engine) extractMessageAttachmentWithFlag(m StoredMessage, partName, filename string) (string, string, []byte, bool, error) {
	decRaw, wasDecrypted := e.decryptedMessageRawFlag(m)
	if len(decRaw) > 0 {
		if name, ct, data, err := ExtractAttachment(decRaw, partName, filename); err == nil {
			return name, ct, data, wasDecrypted, nil
		}
	}
	name, ct, data, err := ExtractAttachment(m.RawEML, partName, filename)
	return name, ct, data, false, err
}

// SaveAttachmentToDownloads extracts an attachment from a message (fetching raw EML over IMAP
// if not yet cached, and decrypting S/MIME/PGP in memory when needed) and saves it to ~/Downloads
// without overwriting existing files.
func (e *Engine) SaveAttachmentToDownloads(ctx context.Context, msgID, partName, filename string) (string, error) {
	m, err := e.getOrFetchStoredMessage(ctx, msgID)
	if err != nil {
		return "", err
	}
	name, _, data, wasDecrypted, err := e.extractMessageAttachmentWithFlag(m, partName, filename)
	if err != nil {
		return "", err
	}
	return writeBytesToDownloadsWithOptions(sanitizeDownloadFilename(name), data, wasDecrypted)
}

const (
	maxExportEMLBytes            = 50 << 20
	maxMessageSourceDisplayBytes = 128 << 10
)

// ReadMessageSource returns all RFC 5322 headers and the raw plaintext source for a message
// (fetching from IMAP if not cached locally). Very large bodies (e.g. base64 attachments) are
// truncated after 128 KiB while always keeping the complete header section intact.
func (e *Engine) ReadMessageSource(ctx context.Context, msgID string) (MessageSource, error) {
	m, err := e.getOrFetchStoredMessage(ctx, msgID)
	if err != nil {
		return MessageSource{}, err
	}
	if len(m.RawEML) > 0 {
		hdrs := ExtractRawHeaderLines(m.RawEML)
		norm := strings.ReplaceAll(string(m.RawEML), "\r\n", "\n")
		total := len(m.RawEML)
		truncated := false
		if len(norm) > maxMessageSourceDisplayBytes {
			hdrPart, _ := splitRawHeaderAndBody(m.RawEML)
			hdrNormLen := len(strings.ReplaceAll(string(hdrPart), "\r\n", "\n"))
			cut := maxMessageSourceDisplayBytes
			if hdrNormLen+4096 > cut {
				cut = hdrNormLen + 4096
			}
			if cut < len(norm) {
				// Avoid splitting in the middle of a UTF-8 rune.
				for cut > 0 && cut < len(norm) && (norm[cut]&0xC0) == 0x80 {
					cut--
				}
				norm = norm[:cut]
				truncated = true
			}
		}
		return MessageSource{
			MessageID:  m.ID,
			Headers:    hdrs,
			RawSource:  norm,
			TotalBytes: total,
			Truncated:  truncated,
		}, nil
	}

	// Fallback when RawEML is absent (e.g. synthetic or offline-only stored message).
	var hdrs []MessageHeaderLine
	addHdr := func(name, val string) {
		val = strings.TrimSpace(val)
		if val != "" {
			hdrs = append(hdrs, MessageHeaderLine{Name: name, Value: val})
		}
	}
	addHdr("From", m.From)
	if len(m.To) > 0 {
		addHdr("To", strings.Join(m.To, ", "))
	}
	if len(m.CC) > 0 {
		addHdr("Cc", strings.Join(m.CC, ", "))
	}
	addHdr("Date", m.DateISO)
	addHdr("Subject", m.Subject)
	if m.MessageID != "" {
		addHdr("Message-ID", "<"+m.MessageID+">")
	}
	addHdr("In-Reply-To", m.InReplyTo)
	addHdr("References", m.References)
	keys := make([]string, 0, len(m.Headers))
	for k := range m.Headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		addHdr(k, m.Headers[k])
	}
	var sb strings.Builder
	for _, h := range hdrs {
		sb.WriteString(h.Name)
		sb.WriteString(": ")
		sb.WriteString(h.Value)
		sb.WriteByte('\n')
	}
	sb.WriteByte('\n')
	body := m.BodyText
	if strings.TrimSpace(body) == "" {
		body = m.BodyHTML
	}
	sb.WriteString(body)
	raw := sb.String()
	return MessageSource{
		MessageID:  m.ID,
		Headers:    hdrs,
		RawSource:  raw,
		TotalBytes: len(raw),
	}, nil
}

// SaveMessageEMLToDownloads exports the raw RFC 5322 message as an .eml file into ~/Downloads.
func (e *Engine) SaveMessageEMLToDownloads(ctx context.Context, msgID string) (string, error) {
	m, err := e.getOrFetchStoredMessage(ctx, msgID)
	if err != nil {
		return "", err
	}
	if len(m.RawEML) == 0 {
		return "", fmt.Errorf("keine Rohdaten (.eml) für diese Nachricht verfügbar")
	}
	if len(m.RawEML) > maxExportEMLBytes {
		return "", fmt.Errorf("Nachricht überschreitet das Export-Limit von %d MB", maxExportEMLBytes>>20)
	}
	base := strings.TrimSpace(m.Subject)
	if base == "" {
		base = "email"
	}
	if !strings.EqualFold(filepath.Ext(base), ".eml") {
		base += ".eml"
	}
	return writeBytesToDownloads(sanitizeDownloadFilename(base), m.RawEML)
}

// MarkFileQuarantined attaches the OS download quarantine marker (macOS com.apple.quarantine,
// Windows Zone.Identifier) to path where supported.
func MarkFileQuarantined(path string) error {
	return markFileQuarantined(path)
}

// SanitizeDownloadFilename strips path separators, control/BiDi characters, trailing dots/spaces,
// and Windows reserved device names from a raw attachment filename.
func SanitizeDownloadFilename(raw string) string {
	return sanitizeDownloadFilename(raw)
}

// ReadAttachmentNoDecrypt extracts an attachment from a message WITHOUT ever decrypting S/MIME
// or OpenPGP ciphertext. Encrypted messages are strictly refused. Payloads over 16 MiB return
// TooLarge=true with metadata only (no Data).
func (e *Engine) ReadAttachmentNoDecrypt(ctx context.Context, msgID, partName, filename string) (backend.AttachmentData, error) {
	m, err := e.getOrFetchStoredMessage(ctx, msgID)
	if err != nil {
		return backend.AttachmentData{}, err
	}
	base := backend.AttachmentData{
		AccountID: m.AccountID,
		MessageID: m.MessageID,
		Subject:   m.Subject,
		From:      m.From,
		Folder:    m.FolderPath,
		PartName:  partName,
	}
	encrypted := isMessageEncrypted(m)
	if !encrypted && len(m.RawEML) > 0 {
		parsed, _ := ParseRawMessage(m.RawEML)
		hasInlinePGPEnc, _ := pgp.HasInlinePGP(m.RawEML)
		if parsed.Encrypted || hasInlinePGPEnc {
			encrypted = true
		}
	}
	if encrypted {
		base.Encrypted = true
		return base, fmt.Errorf("encrypted: attachment access is disabled for encrypted emails")
	}
	name, ct, data, err := ExtractAttachment(m.RawEML, partName, filename)
	if err != nil {
		return base, err
	}
	base.Name = name
	base.ContentType = ct
	base.Size = int64(len(data))
	const maxAttachmentReadBytes = 16 << 20
	if len(data) > maxAttachmentReadBytes {
		base.TooLarge = true
		return base, nil
	}
	base.Data = data
	return base, nil
}

// ReadAttachmentPreview loads attachment bytes in memory (capped at 16 MiB) for in-app preview.
func (e *Engine) ReadAttachmentPreview(ctx context.Context, msgID, partName, filename string) (AttachmentPreviewData, error) {
	m, err := e.getOrFetchStoredMessage(ctx, msgID)
	if err != nil {
		return AttachmentPreviewData{}, err
	}
	name, ct, data, err := e.extractMessageAttachment(m, partName, filename)
	if err != nil {
		return AttachmentPreviewData{}, err
	}
	const maxPreviewBytes = 16 << 20
	if len(data) > maxPreviewBytes {
		return AttachmentPreviewData{}, fmt.Errorf("Anhang zu groß für direkte Vorschau (%d MB) — bitte in Downloads speichern", len(data)>>20)
	}
	out := AttachmentPreviewData{
		Name:        name,
		ContentType: ct,
		Data:        data,
	}
	if strings.EqualFold(filepath.Ext(name), ".eml") || strings.EqualFold(ct, "message/rfc822") {
		if parsed, perr := ParseRawMessage(data); perr == nil {
			out.ParsedEML = &parsed
		}
	}
	return out, nil
}

func isWindowsReservedFilename(name string) bool {
	stem := name
	if idx := strings.IndexByte(stem, '.'); idx >= 0 {
		stem = stem[:idx]
	}
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	}
	return false
}

func sanitizeDownloadFilename(raw string) string {
	// Normalize both POSIX and Windows path separators before taking base name.
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	s = filepath.Base(s)
	// Strip control characters, NUL, Windows ADS/forbidden chars, and Unicode format/BiDi/zero-width spoofing runes.
	var b strings.Builder
	for _, r := range s {
		if r == 0 || r == '/' || r == '\\' || r == ':' ||
			r == '<' || r == '>' || r == '"' || r == '|' || r == '?' || r == '*' ||
			unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	// Strip leading and trailing dots/spaces (Windows silently drops trailing dots/spaces,
	// which would otherwise turn "evil.exe." or "evil.exe. " into an executable after extension checks).
	clean := strings.TrimSpace(b.String())
	clean = strings.TrimLeft(clean, ". ")
	clean = strings.TrimRight(clean, ". ")
	if clean == "" || clean == "." || clean == ".." {
		return "attachment.bin"
	}
	if len(clean) > 180 {
		ext := filepath.Ext(clean)
		if len(ext) > 20 {
			ext = ""
		}
		base := strings.TrimSuffix(clean, ext)
		maxBase := 180 - len(ext)
		if maxBase < 1 {
			maxBase = 1
		}
		if len(base) > maxBase {
			// Truncate at UTF-8 rune boundaries so multi-byte characters are never split.
			var tb strings.Builder
			for _, r := range base {
				if tb.Len()+len(string(r)) > maxBase {
					break
				}
				tb.WriteRune(r)
			}
			base = tb.String()
		}
		base = strings.TrimRight(base, ". ")
		if base == "" {
			base = "attachment"
		}
		clean = strings.TrimRight(base+ext, ". ")
	}
	if clean == "" || clean == "." || clean == ".." {
		return "attachment.bin"
	}
	if isWindowsReservedFilename(clean) {
		clean = "_" + clean
	}
	return clean
}

// createUniqueFile atomically creates a new non-existing file with O_CREATE|O_EXCL so it never
// overwrites existing files or follows pre-existing symlinks.
func createUniqueFile(dir, name string) (string, *os.File, error) {
	tryOpen := func(cand string) (*os.File, error) {
		return os.OpenFile(cand, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	}
	target := filepath.Join(dir, name)
	if f, err := tryOpen(target); err == nil {
		return target, f, nil
	} else if !errors.Is(err, os.ErrExist) {
		return "", nil, err
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		if f, err := tryOpen(cand); err == nil {
			return cand, f, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", nil, err
		}
	}
	cand := filepath.Join(dir, fmt.Sprintf("%s-%s%s", base, randomHex(4), ext))
	f, err := tryOpen(cand)
	if err != nil {
		return "", nil, err
	}
	return cand, f, nil
}

// ReadInlineImage returns the content type and bytes of a Content-ID inline image from msgID.
func (e *Engine) ReadInlineImage(ctx context.Context, msgID, cid string) (string, []byte, error) {
	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return "", nil, fmt.Errorf("not_found: Nachricht %q", msgID)
	}
	if len(m.RawEML) == 0 {
		acc, ok := e.findAccount(m.AccountID)
		if !ok {
			return "", nil, fmt.Errorf("Konto nicht gefunden")
		}
		fetched, ferr := e.fetchMessageBodyIMAP(ctx, acc, m)
		if ferr != nil {
			return "", nil, ferr
		}
		m = fetched
	}
	return ExtractInlineImage(e.decryptedMessageRaw(m), cid)
}

// ReadAllInlineImages returns all embedded Content-ID inline images of msgID.
func (e *Engine) ReadAllInlineImages(ctx context.Context, msgID string) (map[string]InlineImage, error) {
	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return nil, fmt.Errorf("not_found: Nachricht %q", msgID)
	}
	if len(m.RawEML) == 0 {
		acc, ok := e.findAccount(m.AccountID)
		if !ok {
			return nil, fmt.Errorf("Konto nicht gefunden")
		}
		fetched, ferr := e.fetchMessageBodyIMAP(ctx, acc, m)
		if ferr != nil {
			return nil, ferr
		}
		m = fetched
	}
	return ExtractAllInlineImages(e.decryptedMessageRaw(m)), nil
}
