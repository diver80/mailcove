package mcp

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/diver80/mailcove/internal/mailengine"
)

const (
	maxAttachmentTextRunes   = 12000
	maxAttachmentSaveBytes   = 16 << 20 // 16 MiB
	maxPDFStreams            = 256
	maxPDFStreamDecodedBytes = 4 << 20 // 4 MiB per stream
	maxPDFTotalDecodedBytes  = 8 << 20 // 8 MiB total decompressed PDF streams
	maxPDFCMapEntries        = 65536
	maxPDFCMapValueBytes     = 64
	maxPDFExtractedBytes     = maxAttachmentTextRunes * 4
)

// safeMCPAttachmentExts is the strict allowlist of passive document, text, data, image, and
// media extensions that save_attachment may write to disk. Executables, scripts, installers,
// disk images, archives, shortcuts, macro-enabled office files, and active HTML/SVG are blocked.
var safeMCPAttachmentExts = map[string]bool{
	// Documents & passive text/data
	".pdf": true,
	".txt": true, ".csv": true, ".tsv": true, ".md": true, ".rtf": true,
	".json": true, ".xml": true, ".yaml": true, ".yml": true, ".log": true,
	// Calendar, contacts, email
	".ics": true, ".vcf": true, ".eml": true,
	// Macro-free office formats
	".docx": true, ".xlsx": true, ".pptx": true,
	".odt": true, ".ods": true, ".odp": true,
	// Raster images (SVG intentionally excluded)
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true,
	".webp": true, ".bmp": true, ".tif": true, ".tiff": true,
	".heic": true, ".avif": true,
	// Audio & video
	".mp3": true, ".m4a": true, ".wav": true, ".ogg": true,
	".mp4": true, ".mov": true, ".webm": true,
}

func normalizeMediaType(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if mt, _, err := mime.ParseMediaType(raw); err == nil && mt != "" {
		return strings.ToLower(strings.TrimSpace(mt))
	}
	base, _, _ := strings.Cut(raw, ";")
	return strings.ToLower(strings.TrimSpace(base))
}

func isDangerousMIME(ct string) bool {
	ct = normalizeMediaType(ct)
	if ct == "" {
		return false
	}
	switch ct {
	case "text/html", "application/xhtml+xml", "image/svg+xml",
		"application/javascript", "text/javascript", "application/ecmascript",
		"application/x-sh", "application/x-shellscript", "text/x-shellscript", "text/x-sh",
		"application/x-executable", "application/x-mach-binary", "application/x-elf",
		"application/x-dosexec", "application/x-msdownload", "application/x-msdos-program",
		"application/x-msi", "application/x-apple-diskimage", "application/x-dmg",
		"application/java-archive", "application/x-httpd-php", "text/x-php",
		"text/x-python", "application/x-python-code", "application/hta",
		"application/vnd.microsoft.portable-executable",
		"application/x-bat", "application/x-csh", "application/x-perl", "application/x-ruby":
		return true
	}
	for _, needle := range []string{"macroenabled", "executable", "script", "dosexec", "msdownload", "diskimage", "svg", "html"} {
		if strings.Contains(ct, needle) {
			return true
		}
	}
	return false
}

// isSafeMCPAttachmentToSave enforces a strict passive-file allowlist and rejects dangerous
// filenames, trailing dot/space spoofing, and active/executable MIME types.
func isSafeMCPAttachmentToSave(rawName, safeName, contentType string) (bool, string) {
	if rawName == "" || strings.TrimSpace(rawName) == "" {
		return false, "attachment has no filename"
	}
	// Reject trailing dots/spaces BEFORE trimming (Windows silently strips them, bypassing extension checks).
	if strings.HasSuffix(rawName, ".") || strings.HasSuffix(rawName, " ") {
		return false, fmt.Sprintf("dangerous filename %q blocked (trailing dot/space)", rawName)
	}
	rawTrim := strings.TrimSpace(rawName)
	if strings.HasSuffix(rawTrim, ".") {
		return false, fmt.Sprintf("dangerous filename %q blocked (trailing dot/space)", rawName)
	}
	rawBase := filepath.Base(strings.ReplaceAll(rawTrim, "\\", "/"))
	if rawBase == "" || rawBase == "." || rawBase == ".." || strings.HasSuffix(rawBase, ".") || strings.HasSuffix(rawBase, " ") {
		return false, fmt.Sprintf("dangerous filename %q blocked", rawName)
	}
	if safeName == "" || safeName == "." || safeName == ".." {
		return false, "invalid sanitized filename"
	}
	rawExt := strings.ToLower(filepath.Ext(rawBase))
	safeExt := strings.ToLower(filepath.Ext(safeName))
	if safeExt == "" || !safeMCPAttachmentExts[safeExt] {
		return false, fmt.Sprintf("file type %q is blocked for safety (only passive documents, text, images, and media may be saved over MCP)", safeExt)
	}
	if rawExt != "" && rawExt != safeExt && !safeMCPAttachmentExts[rawExt] {
		return false, fmt.Sprintf("file type %q is blocked for safety", rawExt)
	}
	if isDangerousMIME(contentType) {
		return false, fmt.Sprintf("content type %q is blocked for safety", normalizeMediaType(contentType))
	}
	return true, ""
}

func isWindowsReservedName(name string) bool {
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

// validateSubfolder validates an optional single-segment subfolder name under ~/Downloads/MailCove.
func validateSubfolder(raw string) (string, error) {
	sub := strings.TrimSpace(raw)
	if sub == "" {
		return "", nil
	}
	if len(sub) > 80 {
		return "", fmt.Errorf("subfolder name too long (max 80 characters)")
	}
	if filepath.IsAbs(sub) || strings.Contains(sub, "..") || strings.ContainsAny(sub, `/\:<>"|?*`) {
		return "", fmt.Errorf("invalid subfolder %q: must be a single safe folder name without path separators or '..'", raw)
	}
	if sub == "." || sub == ".." || strings.HasPrefix(sub, ".") || strings.HasSuffix(sub, ".") {
		return "", fmt.Errorf("invalid subfolder %q: leading/trailing dots are not allowed", raw)
	}
	for _, r := range sub {
		if r == 0 || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", fmt.Errorf("invalid subfolder %q: control characters are not allowed", raw)
		}
	}
	if filepath.Base(sub) != sub {
		return "", fmt.Errorf("invalid subfolder %q: must be a single folder name", raw)
	}
	if isWindowsReservedName(sub) {
		return "", fmt.Errorf("invalid subfolder %q: reserved system name", raw)
	}
	return sub, nil
}

func defaultAttachmentSaveDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("cannot determine user home directory")
	}
	return filepath.Join(home, "Downloads", "MailCove"), nil
}

func ensureNotSymlinkDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to save into symlink directory %q", path)
	}
	if !fi.IsDir() {
		return fmt.Errorf("target path %q exists and is not a directory", path)
	}
	return nil
}

func isWithinRoot(rootReal, targetReal string) bool {
	rel, err := filepath.Rel(rootReal, targetReal)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

// createUniqueMCPFile atomically creates a new file using O_CREATE|O_EXCL so existing files are
// never overwritten and pre-existing symlinks are never followed. Collisions get -1, -2, ... suffixes.
func createUniqueMCPFile(dir, name string) (string, *os.File, error) {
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
		cand := filepath.Join(dir, fmt.Sprintf("%s-%d%s", base, i, ext))
		if f, err := tryOpen(cand); err == nil {
			return cand, f, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", nil, err
		}
	}
	return "", nil, fmt.Errorf("could not allocate unique filename for %q", name)
}

func saveAttachmentSafe(baseDir, subfolder, rawName, contentType string, data []byte) (savedPath, relPath string, err error) {
	if len(data) > maxAttachmentSaveBytes {
		return "", "", fmt.Errorf("attachment exceeds maximum save size (%d MiB)", maxAttachmentSaveBytes>>20)
	}
	safeName := mailengine.SanitizeDownloadFilename(rawName)
	if ok, reason := isSafeMCPAttachmentToSave(rawName, safeName, contentType); !ok {
		return "", "", errors.New(reason)
	}
	cleanSub, err := validateSubfolder(subfolder)
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(baseDir) == "" {
		baseDir, err = defaultAttachmentSaveDir()
		if err != nil {
			return "", "", err
		}
	}
	if err := ensureNotSymlinkDir(baseDir); err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return "", "", fmt.Errorf("create save root: %w", err)
	}
	rootReal, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		return "", "", fmt.Errorf("resolve save root: %w", err)
	}
	targetDir := baseDir
	if cleanSub != "" {
		targetDir = filepath.Join(baseDir, cleanSub)
		if err := ensureNotSymlinkDir(targetDir); err != nil {
			return "", "", err
		}
		if err := os.Mkdir(targetDir, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return "", "", fmt.Errorf("create subfolder: %w", err)
		}
	}
	targetReal, err := filepath.EvalSymlinks(targetDir)
	if err != nil {
		return "", "", fmt.Errorf("resolve save directory: %w", err)
	}
	if !isWithinRoot(rootReal, targetReal) {
		return "", "", fmt.Errorf("refusing to write outside %q", baseDir)
	}

	target, f, err := createUniqueMCPFile(targetReal, safeName)
	if err != nil {
		return "", "", fmt.Errorf("create file: %w", err)
	}
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		_ = os.Remove(target)
		return "", "", fmt.Errorf("write file: %w", werr)
	}
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(target)
		return "", "", fmt.Errorf("close file: %w", cerr)
	}
	_ = mailengine.MarkFileQuarantined(target)
	rel, err := filepath.Rel(rootReal, target)
	if err != nil {
		rel = filepath.Base(target)
	}
	return target, filepath.ToSlash(rel), nil
}

// classifyTextAttachment returns ("text"|"html"|"pdf", true) for attachments whose text can be
// safely extracted and returned to an MCP client.
func classifyTextAttachment(contentType, filename string, data []byte) (string, bool) {
	ct := normalizeMediaType(contentType)
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	switch ct {
	case "text/plain", "text/markdown", "text/x-markdown", "text/csv", "application/csv",
		"application/json", "text/json", "application/xml", "text/xml",
		"text/calendar", "text/vcard", "text/x-vcard":
		return "text", true
	case "text/html", "application/xhtml+xml":
		return "html", true
	case "application/pdf":
		return "pdf", true
	}
	if ct == "" || ct == "application/octet-stream" {
		switch ext {
		case ".pdf":
			return "pdf", true
		case ".html", ".htm", ".xhtml":
			return "html", true
		case ".txt", ".md", ".markdown", ".csv", ".tsv", ".json", ".xml", ".ics", ".vcf", ".yaml", ".yml", ".toml", ".log", ".ini":
			if !bytes.ContainsRune(data, 0) && utf8.Valid(data) {
				return "text", true
			}
		}
	}
	return "", false
}

// stripHTMLToText extracts readable text from HTML while discarding active/script/foreign subtrees.
func stripHTMLToText(src string) string {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return strings.TrimSpace(src)
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch strings.ToLower(n.Data) {
			case "script", "style", "head", "noscript", "svg", "math", "iframe", "object", "embed":
				return
			case "br", "p", "div", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre", "hr":
				b.WriteByte('\n')
			}
		}
		if n.Type == html.TextNode {
			txt := strings.TrimSpace(n.Data)
			if txt != "" {
				if b.Len() > 0 {
					last := b.String()[b.Len()-1]
					if last != '\n' && last != ' ' {
						b.WriteByte(' ')
					}
				}
				b.WriteString(txt)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	lines := strings.Split(b.String(), "\n")
	var clean []string
	blankRun := 0
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			blankRun++
			if blankRun <= 1 && len(clean) > 0 {
				clean = append(clean, "")
			}
			continue
		}
		blankRun = 0
		clean = append(clean, t)
	}
	return strings.TrimSpace(strings.Join(clean, "\n"))
}

// --- Pure-Go best-effort PDF text extractor (uncompressed + FlateDecode streams + ToUnicode CMap) ---

func extractPDFText(data []byte) (text string, encrypted bool, ok bool) {
	if len(data) < 8 || !bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF-")) {
		return "", false, false
	}
	if bytes.Contains(data, []byte("/Encrypt")) {
		return "", true, false
	}

	streams := decodePDFStreams(data)
	cmap := parsePDFToUnicodeCMaps(streams)

	var out strings.Builder
	for _, st := range streams {
		if out.Len() >= maxPDFExtractedBytes {
			break
		}
		if !bytes.Contains(st, []byte("BT")) || !bytes.Contains(st, []byte("ET")) {
			continue
		}
		rem := maxPDFExtractedBytes - out.Len()
		chunk := extractPDFContentStreamText(st, cmap, rem)
		if chunk != "" {
			if out.Len() > 0 {
				out.WriteString("\n\n")
			}
			out.WriteString(chunk)
		}
	}
	cleaned := cleanExtractedPDFText(out.String())
	if cleaned == "" {
		return "", false, false
	}
	return cleaned, false, true
}

func decodePDFStreams(data []byte) [][]byte {
	var out [][]byte
	totalDecoded := 0
	pos := 0
	for len(out) < maxPDFStreams && pos < len(data) {
		idx := bytes.Index(data[pos:], []byte("stream"))
		if idx < 0 {
			break
		}
		sPos := pos + idx
		// Ensure "stream" is a standalone keyword followed by \r\n or \n.
		after := sPos + len("stream")
		if after >= len(data) {
			break
		}
		if sPos > 0 && isPDFAlpha(data[sPos-1]) {
			pos = after
			continue
		}
		var bodyStart int
		switch {
		case data[after] == '\r' && after+1 < len(data) && data[after+1] == '\n':
			bodyStart = after + 2
		case data[after] == '\n':
			bodyStart = after + 1
		default:
			pos = after
			continue
		}
		endIdx := bytes.Index(data[bodyStart:], []byte("endstream"))
		if endIdx < 0 {
			break
		}
		rawStream := data[bodyStart : bodyStart+endIdx]
		rawStream = bytes.TrimRight(rawStream, "\r\n")
		pos = bodyStart + endIdx + len("endstream")

		dictStart := max(0, sPos-512)
		dictBytes := data[dictStart:sPos]
		// Skip image XObjects (/Subtype /Image).
		if bytes.Contains(dictBytes, []byte("/Image")) {
			continue
		}

		isFlate := bytes.Contains(dictBytes, []byte("/FlateDecode"))
		hasOtherFilter := bytes.Contains(dictBytes, []byte("/DCTDecode")) ||
			bytes.Contains(dictBytes, []byte("/JPXDecode")) ||
			bytes.Contains(dictBytes, []byte("/CCITTFaxDecode")) ||
			bytes.Contains(dictBytes, []byte("/JBIG2Decode")) ||
			bytes.Contains(dictBytes, []byte("/LZWDecode")) ||
			bytes.Contains(dictBytes, []byte("/ASCII85Decode"))
		if hasOtherFilter && !isFlate {
			continue
		}

		var decoded []byte
		if isFlate {
			zr, err := zlib.NewReader(bytes.NewReader(rawStream))
			if err != nil {
				continue
			}
			rem := min(maxPDFStreamDecodedBytes, maxPDFTotalDecodedBytes-totalDecoded)
			if rem <= 0 {
				_ = zr.Close()
				break
			}
			buf, err := io.ReadAll(io.LimitReader(zr, int64(rem)))
			_ = zr.Close()
			if err != nil && len(buf) == 0 {
				continue
			}
			decoded = buf
		} else {
			if len(rawStream) > maxPDFStreamDecodedBytes || totalDecoded+len(rawStream) > maxPDFTotalDecodedBytes {
				continue
			}
			decoded = rawStream
		}
		totalDecoded += len(decoded)
		out = append(out, decoded)
		if totalDecoded >= maxPDFTotalDecodedBytes {
			break
		}
	}
	return out
}

func isPDFAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func parsePDFToUnicodeCMaps(streams [][]byte) map[uint32]string {
	cmap := map[uint32]string{}
	addEntry := func(code uint32, dst string) bool {
		if len(cmap) >= maxPDFCMapEntries {
			return false
		}
		if dst == "" || len(dst) > maxPDFCMapValueBytes {
			return true
		}
		cmap[code] = dst
		return len(cmap) < maxPDFCMapEntries
	}
	for _, st := range streams {
		if len(cmap) >= maxPDFCMapEntries {
			break
		}
		if !bytes.Contains(st, []byte("beginbfchar")) && !bytes.Contains(st, []byte("beginbfrange")) {
			continue
		}
		text := string(st)
		// Parse beginbfchar ... endbfchar
		for cur := text; len(cmap) < maxPDFCMapEntries; {
			s := strings.Index(cur, "beginbfchar")
			if s < 0 {
				break
			}
			cur = cur[s+len("beginbfchar"):]
			e := strings.Index(cur, "endbfchar")
			if e < 0 {
				break
			}
			block := cur[:e]
			cur = cur[e+len("endbfchar"):]
			for _, line := range strings.Split(block, "\n") {
				if len(cmap) >= maxPDFCMapEntries {
					break
				}
				hexes := extractAngleHexTokens(line)
				if len(hexes) >= 2 && len(hexes[1]) <= maxPDFCMapValueBytes*4 {
					if code, err := strconv.ParseUint(hexes[0], 16, 32); err == nil {
						if dst := decodeUTF16BEHex(hexes[1]); dst != "" {
							if !addEntry(uint32(code), dst) {
								break
							}
						}
					}
				}
			}
		}
		// Parse beginbfrange ... endbfrange
		for cur := text; len(cmap) < maxPDFCMapEntries; {
			s := strings.Index(cur, "beginbfrange")
			if s < 0 {
				break
			}
			cur = cur[s+len("beginbfrange"):]
			e := strings.Index(cur, "endbfrange")
			if e < 0 {
				break
			}
			block := cur[:e]
			cur = cur[e+len("endbfrange"):]
			for _, line := range strings.Split(block, "\n") {
				if len(cmap) >= maxPDFCMapEntries {
					break
				}
				hexes := extractAngleHexTokens(line)
				if len(hexes) < 3 {
					continue
				}
				lo, err1 := strconv.ParseUint(hexes[0], 16, 32)
				hi, err2 := strconv.ParseUint(hexes[1], 16, 32)
				if err1 != nil || err2 != nil || hi < lo || hi-lo > 1024 {
					continue
				}
				if strings.Contains(line, "[") {
					for i := uint64(0); i <= hi-lo && int(2+i) < len(hexes); i++ {
						if len(hexes[2+i]) > maxPDFCMapValueBytes*4 {
							continue
						}
						if dst := decodeUTF16BEHex(hexes[2+i]); dst != "" {
							if !addEntry(uint32(lo+i), dst) {
								break
							}
						}
					}
				} else if base, err3 := strconv.ParseUint(hexes[2], 16, 32); err3 == nil {
					for i := uint64(0); i <= hi-lo; i++ {
						r := rune(base + i)
						if utf8.ValidRune(r) {
							if !addEntry(uint32(lo+i), string(r)) {
								break
							}
						}
					}
				}
			}
		}
	}
	return cmap
}

func extractAngleHexTokens(line string) []string {
	var out []string
	for i := 0; i < len(line); i++ {
		if line[i] != '<' {
			continue
		}
		end := strings.IndexByte(line[i+1:], '>')
		if end < 0 {
			break
		}
		tok := strings.TrimSpace(line[i+1 : i+1+end])
		if tok != "" {
			out = append(out, tok)
		}
		i += end + 1
	}
	return out
}

func decodeUTF16BEHex(hexStr string) string {
	b := decodePDFHexBytes(hexStr)
	if len(b) == 0 {
		return ""
	}
	if len(b)%2 == 0 {
		u16 := make([]uint16, len(b)/2)
		for i := 0; i < len(b); i += 2 {
			u16[i/2] = uint16(b[i])<<8 | uint16(b[i+1])
		}
		return string(utf16.Decode(u16))
	}
	return decodePDFBytes(b, nil)
}

func decodePDFHexBytes(hexStr string) []byte {
	var clean []byte
	for i := 0; i < len(hexStr); i++ {
		c := hexStr[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			clean = append(clean, c)
		}
	}
	if len(clean)%2 == 1 {
		clean = append(clean, '0')
	}
	out := make([]byte, len(clean)/2)
	for i := 0; i < len(clean); i += 2 {
		v, err := strconv.ParseUint(string(clean[i:i+2]), 16, 8)
		if err != nil {
			continue
		}
		out[i/2] = byte(v)
	}
	return out
}

func decodePDFBytes(b []byte, cmap map[uint32]string) string {
	return decodePDFBytesBounded(b, cmap, maxPDFExtractedBytes)
}

func decodePDFBytesBounded(b []byte, cmap map[uint32]string, maxBytes int) string {
	if len(b) == 0 || maxBytes <= 0 {
		return ""
	}
	if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF && len(b)%2 == 0 {
		limit := min(len(b), 2+maxBytes*2)
		if (limit-2)%2 != 0 {
			limit--
		}
		u16 := make([]uint16, (limit-2)/2)
		for i := 2; i < limit; i += 2 {
			u16[(i-2)/2] = uint16(b[i])<<8 | uint16(b[i+1])
		}
		return string(utf16.Decode(u16))
	}
	if len(cmap) > 0 && len(b)%2 == 0 {
		var sb strings.Builder
		matched := 0
		checked := 0
		for i := 0; i < len(b); i += 2 {
			code := uint32(b[i])<<8 | uint32(b[i+1])
			if s, ok := cmap[code]; ok {
				if sb.Len()+len(s) > maxBytes {
					break
				}
				sb.WriteString(s)
				matched++
			}
			checked++
		}
		if matched > 0 && (checked == 0 || matched*2 >= checked) {
			return sb.String()
		}
	}
	if len(cmap) > 0 {
		var sb strings.Builder
		matched := 0
		for _, ch := range b {
			if s, ok := cmap[uint32(ch)]; ok {
				if sb.Len()+len(s) > maxBytes {
					break
				}
				sb.WriteString(s)
				matched++
			} else if ch >= 0x20 && ch < 0x7F {
				if sb.Len()+1 > maxBytes {
					break
				}
				sb.WriteByte(ch)
			}
		}
		if matched > 0 {
			return sb.String()
		}
	}
	// WinAnsi / Latin-1 fallback
	var sb strings.Builder
	for _, ch := range b {
		if sb.Len() >= maxBytes {
			break
		}
		switch {
		case ch == '\t' || ch == '\n' || ch == '\r' || (ch >= 0x20 && ch < 0x7F):
			sb.WriteByte(ch)
		case ch >= 0xA0:
			sb.WriteRune(rune(ch))
		}
	}
	return sb.String()
}

type pdfToken struct {
	kind string // "str", "hex", "num", "op", "arr_start", "arr_end"
	raw  []byte
	val  string
	num  float64
}

func tokenizePDFContent(data []byte) []pdfToken {
	var toks []pdfToken
	n := len(data)
	i := 0
	for i < n {
		c := data[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == 0 {
			i++
			continue
		}
		if c == '%' {
			for i < n && data[i] != '\n' && data[i] != '\r' {
				i++
			}
			continue
		}
		if c == '(' {
			i++
			var buf []byte
			depth := 1
			for i < n && depth > 0 {
				ch := data[i]
				if ch == '\\' && i+1 < n {
					i++
					esc := data[i]
					switch esc {
					case 'n':
						buf = append(buf, '\n')
					case 'r':
						buf = append(buf, '\r')
					case 't':
						buf = append(buf, '\t')
					case 'b':
						buf = append(buf, '\b')
					case 'f':
						buf = append(buf, '\f')
					case '(', ')', '\\':
						buf = append(buf, esc)
					case '\r':
						if i+1 < n && data[i+1] == '\n' {
							i++
						}
					case '\n':
						// line continuation
					default:
						if esc >= '0' && esc <= '7' {
							oct := int(esc - '0')
							for k := 0; k < 2 && i+1 < n && data[i+1] >= '0' && data[i+1] <= '7'; k++ {
								i++
								oct = oct*8 + int(data[i]-'0')
							}
							buf = append(buf, byte(oct&0xFF))
						} else {
							buf = append(buf, esc)
						}
					}
					i++
					continue
				}
				if ch == '(' {
					depth++
					buf = append(buf, ch)
				} else if ch == ')' {
					depth--
					if depth > 0 {
						buf = append(buf, ch)
					}
				} else {
					buf = append(buf, ch)
				}
				i++
			}
			toks = append(toks, pdfToken{kind: "str", raw: buf})
			continue
		}
		if c == '<' {
			if i+1 < n && data[i+1] == '<' {
				i += 2
				continue
			}
			i++
			start := i
			for i < n && data[i] != '>' {
				i++
			}
			hexStr := string(data[start:i])
			if i < n && data[i] == '>' {
				i++
			}
			toks = append(toks, pdfToken{kind: "hex", raw: decodePDFHexBytes(hexStr)})
			continue
		}
		if c == '>' {
			if i+1 < n && data[i+1] == '>' {
				i += 2
			} else {
				i++
			}
			continue
		}
		if c == '[' {
			toks = append(toks, pdfToken{kind: "arr_start"})
			i++
			continue
		}
		if c == ']' {
			toks = append(toks, pdfToken{kind: "arr_end"})
			i++
			continue
		}
		if c == ')' || c == '{' || c == '}' {
			i++
			continue
		}
		if c == '/' {
			i++
			for i < n && !isPDFDelim(data[i]) {
				i++
			}
			continue
		}
		start := i
		for i < n && !isPDFDelim(data[i]) {
			i++
		}
		if i == start {
			i++
			continue
		}
		word := string(data[start:i])
		if f, err := strconv.ParseFloat(word, 64); err == nil {
			toks = append(toks, pdfToken{kind: "num", val: word, num: f})
		} else {
			toks = append(toks, pdfToken{kind: "op", val: word})
		}
	}
	return toks
}

func isPDFDelim(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '\f', 0, '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func extractPDFContentStreamText(stream []byte, cmap map[uint32]string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	toks := tokenizePDFContent(stream)
	var b strings.Builder
	inText := false
	inArr := false
	var arrItems []pdfToken
	var lastStr *pdfToken
	var nums []float64

	writeNewline := func() {
		if b.Len() == 0 || b.Len() >= maxBytes {
			return
		}
		s := b.String()
		if s[len(s)-1] != '\n' {
			b.WriteByte('\n')
		}
	}

	for _, tok := range toks {
		if b.Len() >= maxBytes {
			break
		}
		if tok.kind == "op" && tok.val == "BT" {
			inText = true
			inArr = false
			arrItems = nil
			lastStr = nil
			nums = nil
			continue
		}
		if tok.kind == "op" && tok.val == "ET" {
			if inText {
				writeNewline()
			}
			inText = false
			inArr = false
			arrItems = nil
			lastStr = nil
			nums = nil
			continue
		}
		if !inText {
			continue
		}
		switch tok.kind {
		case "arr_start":
			inArr = true
			arrItems = arrItems[:0]
		case "arr_end":
			inArr = false
		case "str", "hex":
			if inArr {
				arrItems = append(arrItems, tok)
			} else {
				cp := tok
				lastStr = &cp
			}
		case "num":
			if inArr {
				arrItems = append(arrItems, tok)
			} else {
				nums = append(nums, tok.num)
			}
		case "op":
			switch tok.val {
			case "Tj":
				if lastStr != nil {
					b.WriteString(decodePDFBytesBounded(lastStr.raw, cmap, maxBytes-b.Len()))
					lastStr = nil
				}
			case "'", `"`:
				writeNewline()
				if lastStr != nil && b.Len() < maxBytes {
					b.WriteString(decodePDFBytesBounded(lastStr.raw, cmap, maxBytes-b.Len()))
					lastStr = nil
				}
			case "TJ":
				for _, it := range arrItems {
					if b.Len() >= maxBytes {
						break
					}
					switch it.kind {
					case "str", "hex":
						b.WriteString(decodePDFBytesBounded(it.raw, cmap, maxBytes-b.Len()))
					case "num":
						if it.num < -120 && b.Len() > 0 && b.Len() < maxBytes {
							s := b.String()
							if s[len(s)-1] != ' ' && s[len(s)-1] != '\n' {
								b.WriteByte(' ')
							}
						}
					}
				}
				arrItems = arrItems[:0]
			case "T*":
				writeNewline()
			case "Td", "TD":
				if len(nums) >= 2 && nums[len(nums)-1] != 0 {
					writeNewline()
				} else if len(nums) >= 2 && nums[len(nums)-2] > 0 && b.Len() > 0 && b.Len() < maxBytes {
					s := b.String()
					if s[len(s)-1] != ' ' && s[len(s)-1] != '\n' {
						b.WriteByte(' ')
					}
				}
			case "Tm":
				if len(nums) >= 6 {
					writeNewline()
				}
			}
			nums = nums[:0]
		}
	}
	return b.String()
}

func cleanExtractedPDFText(raw string) string {
	var b strings.Builder
	printable := 0
	for _, r := range raw {
		if r == '\n' || r == '\t' {
			b.WriteRune(r)
			continue
		}
		if r == '\r' {
			continue
		}
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			if !unicode.IsSpace(r) {
				printable++
			}
		}
	}
	if printable == 0 {
		return ""
	}
	lines := strings.Split(b.String(), "\n")
	var out []string
	blankRun := 0
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			blankRun++
			if blankRun <= 1 && len(out) > 0 {
				out = append(out, "")
			}
			continue
		}
		blankRun = 0
		out = append(out, t)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
