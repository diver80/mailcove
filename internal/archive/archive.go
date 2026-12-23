package archive

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/diver80/mailcove/internal/config"
)

const (
	indexFileName       = ".mailcove-index.json"
	legacyIndexFileName = ".omathunder-index.json"
)

var legacyIndexFileNames = []string{".postdive-index.json", ".maildiver-index.json", legacyIndexFileName}

type ExportRequest struct {
	ArchiveDir      string `json:"archiveDir,omitempty"`
	AccountID       string `json:"accountId"`
	AccountName     string `json:"accountName,omitempty"`
	FolderPath      string `json:"folderPath"`
	DateISO         string `json:"date"`
	Subject         string `json:"subject"`
	MessageID       string `json:"messageId"`
	HeaderMessageID string `json:"headerMessageId,omitempty"`
	RawEMLBase64    string `json:"rawEmlBase64,omitempty"`
	DryRun          bool   `json:"dryRun"`
}

type ExportResult struct {
	TargetPath       string `json:"targetPath"`
	RelativePath     string `json:"relativePath"`
	BytesWritten     int64  `json:"bytesWritten"`
	SHA256           string `json:"sha256"`
	Verified         bool   `json:"verified"`
	SkippedDuplicate bool   `json:"skippedDuplicate"`
	DryRun           bool   `json:"dryRun"`
}

type ArchiveStats struct {
	ArchiveDir string `json:"archiveDir"`
	Exists     bool   `json:"exists"`
	FileCount  int    `json:"fileCount"`
	TotalBytes int64  `json:"totalBytes"`
}

type indexEntry struct {
	RelativePath    string `json:"relativePath"`
	Bytes           int64  `json:"bytes"`
	HeaderMessageID string `json:"headerMessageId,omitempty"`
	ExportedAt      string `json:"exportedAt"`
}

var indexMu sync.Mutex

// ResolveRoot expands ~ prefixes, normalizes the archive root and returns its absolute path.
func ResolveRoot(dir string) (string, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		trimmed = config.DefaultArchiveDir()
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", fmt.Errorf("cannot resolve home directory: %w", err)
		}
		if trimmed == "~" {
			trimmed = home
		} else {
			trimmed = filepath.Join(home, trimmed[2:])
		}
	}
	abs, err := filepath.Abs(filepath.Clean(trimmed))
	if err != nil {
		return "", err
	}
	return abs, nil
}

// SanitizeSegment turns a folder, account or subject string into a safe single path component.
func SanitizeSegment(raw string, maxRunes int) string {
	cleaned := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '_'
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		if unicode.IsControl(r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(raw))

	cleaned = strings.Trim(cleaned, ". ")
	for strings.Contains(cleaned, "  ") {
		cleaned = strings.ReplaceAll(cleaned, "  ", " ")
	}
	for strings.Contains(cleaned, "__") {
		cleaned = strings.ReplaceAll(cleaned, "__", "_")
	}
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return ""
	}
	if maxRunes > 0 {
		runes := []rune(cleaned)
		if len(runes) > maxRunes {
			cleaned = strings.TrimRight(string(runes[:maxRunes]), ". ")
		}
	}
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return ""
	}
	return cleaned
}

func parseDate(raw string) time.Time {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Now().UTC()
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
		time.RFC1123Z,
		time.RFC1123,
	}
	for _, layout := range layouts {
		if tm, err := time.Parse(layout, trimmed); err == nil {
			return tm
		}
	}
	return time.Now().UTC()
}

func folderSegments(folderPath string) []string {
	normalized := strings.ReplaceAll(folderPath, "\\", "/")
	parts := strings.Split(normalized, "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || p == "." || p == ".." {
			continue
		}
		seg := SanitizeSegment(p, 64)
		if seg == "" {
			continue
		}
		if len(out) == 0 && strings.EqualFold(seg, "INBOX") {
			seg = "Incoming"
		}
		out = append(out, seg)
	}
	if len(out) == 0 {
		return []string{"Incoming"}
	}
	return out
}

// BuildRelativePath produces <Account>/<Incoming|FolderPath>/<YYYY>/<MM>/<YYYY-MM-DD>_<Subject>_<shortHash>.eml.
func BuildRelativePath(req ExportRequest, hashHex string) string {
	accountLabel := SanitizeSegment(req.AccountName, 64)
	if accountLabel == "" {
		accountLabel = SanitizeSegment(req.AccountID, 64)
	}
	if accountLabel == "" {
		accountLabel = "account"
	}

	folders := folderSegments(req.FolderPath)
	tm := parseDate(req.DateISO)
	year := tm.Format("2006")
	month := tm.Format("01")
	day := tm.Format("2006-01-02")

	subj := SanitizeSegment(req.Subject, 60)
	if subj == "" {
		subj = "mail"
	}
	short := hashHex
	if len(short) > 8 {
		short = short[:8]
	}
	if short == "" {
		short = "00000000"
	}

	parts := make([]string, 0, 4+len(folders))
	parts = append(parts, accountLabel)
	parts = append(parts, folders...)
	parts = append(parts, year, month, fmt.Sprintf("%s_%s_%s.eml", day, subj, short))
	return filepath.Join(parts...)
}

func decodeBase64(raw string) ([]byte, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return nil, errors.New("empty raw eml")
	}
	if b, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return b, nil
	}
	stripped := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, cleaned)
	if b, err := base64.StdEncoding.DecodeString(stripped); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(stripped, "="))
}

func ensureWithinRoot(root, target string) error {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return err
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("archive target escapes archive root")
	}
	return nil
}

func verifyFileSHA256(path string, expected [32]byte) (int64, bool) {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return 0, false
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil || n == 0 {
		return 0, false
	}
	var got [32]byte
	copy(got[:], h.Sum(nil))
	return n, got == expected
}

// loadIndex reads the dedup index (falling back to the legacy file names of earlier builds).
// A missing index is empty. An index that exists but cannot be parsed is moved aside to
// "<name>.corrupt-<time>" (kept for the user, never overwritten) and an empty one is used; any
// other read error is returned, so a passing I/O problem can never get the index replaced by
// a nearly empty one.
func loadIndex(indexPath string) (map[string]indexEntry, error) {
	out := map[string]indexEntry{}
	path := indexPath
	data, err := os.ReadFile(indexPath)
	if errors.Is(err, os.ErrNotExist) {
		found := false
		for _, name := range legacyIndexFileNames {
			legacyPath := filepath.Join(filepath.Dir(indexPath), name)
			if data, err = os.ReadFile(legacyPath); err == nil {
				path, found = legacyPath, true
				break
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("read archive index: %w", err)
			}
		}
		if !found {
			return out, nil
		}
	} else if err != nil {
		return nil, fmt.Errorf("read archive index: %w", err)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		aside := fmt.Sprintf("%s.corrupt-%s", path, time.Now().UTC().Format("20060102T150405Z"))
		if rerr := os.Rename(path, aside); rerr != nil {
			return nil, fmt.Errorf("archive index %s is damaged and could not be moved aside: %w", path, rerr)
		}
		log.Printf("archive: damaged index moved to %s (%v); starting a new one", aside, err)
		return map[string]indexEntry{}, nil
	}
	if out == nil {
		return map[string]indexEntry{}, nil
	}
	return out, nil
}

// saveIndex writes the index atomically: a synced temp file renamed over the old one, then the
// directory synced (best effort), so a crash leaves the old or the new index, never a torn one.
func saveIndex(indexPath string, idx map[string]indexEntry) error {
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	tmp := indexPath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, indexPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if d, err := os.Open(filepath.Dir(indexPath)); err == nil {
		_ = d.Sync() // not supported everywhere (Windows); the rename is what matters
		_ = d.Close()
	}
	return nil
}

// indexFlushEvery is how many new index entries a Session collects before writing the index.
// Entries lost to a crash only cost dedup across folders: the .eml files are on disk and
// verified, and the same mail exported to the same place is found by its path.
var indexFlushEvery = 50

// Session exports several mails into one archive root. It reads the dedup index once and
// writes it every indexFlushEvery new entries and on Close, instead of reading and rewriting
// the whole index for every mail. Not safe for concurrent use; Close it when done.
type Session struct {
	root      string
	indexPath string
	idx       map[string]indexEntry // nil until first needed
	pending   map[string]indexEntry // new entries not written yet
}

// OpenSession starts a Session for archiveDir (see ResolveRoot).
func OpenSession(archiveDir string) (*Session, error) {
	root, err := ResolveRoot(archiveDir)
	if err != nil {
		return nil, err
	}
	return &Session{root: root, indexPath: filepath.Join(root, indexFileName), pending: map[string]indexEntry{}}, nil
}

func (s *Session) index() (map[string]indexEntry, error) {
	if s.idx == nil {
		indexMu.Lock()
		idx, err := loadIndex(s.indexPath)
		indexMu.Unlock()
		if err != nil {
			return nil, err
		}
		s.idx = idx
	}
	return s.idx, nil
}

// Flush writes the pending index entries, merged into the index as it is on disk now (another
// session may have added entries meanwhile).
func (s *Session) Flush() error {
	if len(s.pending) == 0 {
		return nil
	}
	indexMu.Lock()
	defer indexMu.Unlock()
	disk, err := loadIndex(s.indexPath)
	if err != nil {
		return err
	}
	for k, v := range s.pending {
		disk[k] = v
	}
	if err := saveIndex(s.indexPath, disk); err != nil {
		return err
	}
	s.idx = disk
	s.pending = map[string]indexEntry{}
	return nil
}

// Close writes what is pending.
func (s *Session) Close() error {
	return s.Flush()
}

// Export writes and SHA256-verifies an .eml backup (or computes its dry-run path without touching disk).
// For many mails use a Session.
func Export(req ExportRequest) (ExportResult, error) {
	s, err := OpenSession(req.ArchiveDir)
	if err != nil {
		return ExportResult{}, err
	}
	res, err := s.Export(req)
	if cerr := s.Close(); err == nil && cerr != nil {
		return ExportResult{}, cerr
	}
	return res, err
}

// Export writes and verifies one backup like the package-level Export; req.ArchiveDir must be
// the session's archive root (or empty).
func (s *Session) Export(req ExportRequest) (ExportResult, error) {
	if strings.TrimSpace(req.AccountID) == "" && strings.TrimSpace(req.AccountName) == "" {
		return ExportResult{}, errors.New("accountId is required")
	}
	root := s.root
	if strings.TrimSpace(req.ArchiveDir) != "" {
		r, err := ResolveRoot(req.ArchiveDir)
		if err != nil {
			return ExportResult{}, err
		}
		if r != root {
			return ExportResult{}, fmt.Errorf("archive dir %s is not the session's %s", r, root)
		}
	}

	if req.DryRun {
		var sum [32]byte
		var expectedBytes int64
		if strings.TrimSpace(req.RawEMLBase64) != "" {
			rawBytes, decErr := decodeBase64(req.RawEMLBase64)
			if decErr != nil {
				return ExportResult{}, decErr
			}
			sum = sha256.Sum256(rawBytes)
			expectedBytes = int64(len(rawBytes))
		} else {
			seed := fmt.Sprintf("%s|%s|%s|%s|%s|%s", req.AccountID, req.FolderPath, req.HeaderMessageID, req.MessageID, req.Subject, req.DateISO)
			sum = sha256.Sum256([]byte(seed))
		}
		hashHex := hex.EncodeToString(sum[:])
		relPath := BuildRelativePath(req, hashHex)
		targetPath := filepath.Join(root, relPath)
		if err := ensureWithinRoot(root, targetPath); err != nil {
			return ExportResult{}, err
		}
		_, statErr := os.Stat(targetPath)
		return ExportResult{
			TargetPath:       targetPath,
			RelativePath:     relPath,
			BytesWritten:     expectedBytes,
			SHA256:           hashHex,
			Verified:         false,
			SkippedDuplicate: statErr == nil,
			DryRun:           true,
		}, nil
	}

	rawBytes, err := decodeBase64(req.RawEMLBase64)
	if err != nil {
		return ExportResult{}, err
	}
	if len(rawBytes) == 0 {
		return ExportResult{}, errors.New("empty raw eml")
	}

	expectedSum := sha256.Sum256(rawBytes)
	hashHex := hex.EncodeToString(expectedSum[:])
	relPath := BuildRelativePath(req, hashHex)
	targetPath := filepath.Join(root, relPath)
	if err := ensureWithinRoot(root, targetPath); err != nil {
		return ExportResult{}, err
	}

	if n, ok := verifyFileSHA256(targetPath, expectedSum); ok && n == int64(len(rawBytes)) {
		return ExportResult{
			TargetPath:       targetPath,
			RelativePath:     relPath,
			BytesWritten:     n,
			SHA256:           hashHex,
			Verified:         true,
			SkippedDuplicate: true,
			DryRun:           false,
		}, nil
	}

	idx, err := s.index()
	if err != nil {
		return ExportResult{}, err
	}
	prev, ok := s.pending[hashHex]
	if !ok {
		prev, ok = idx[hashHex]
	}
	if ok && prev.RelativePath != "" {
		existingAbs := filepath.Join(root, prev.RelativePath)
		if err := ensureWithinRoot(root, existingAbs); err == nil {
			if n, verified := verifyFileSHA256(existingAbs, expectedSum); verified && n == int64(len(rawBytes)) {
				return ExportResult{
					TargetPath:       existingAbs,
					RelativePath:     prev.RelativePath,
					BytesWritten:     n,
					SHA256:           hashHex,
					Verified:         true,
					SkippedDuplicate: true,
					DryRun:           false,
				}, nil
			}
		}
	}

	parentDir := filepath.Dir(targetPath)
	if err := os.MkdirAll(parentDir, 0o700); err != nil {
		return ExportResult{}, err
	}

	tmpFile, err := os.CreateTemp(parentDir, ".mailcove-*.tmp")
	if err != nil {
		return ExportResult{}, err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return ExportResult{}, err
	}
	if _, err := tmpFile.Write(rawBytes); err != nil {
		_ = tmpFile.Close()
		return ExportResult{}, err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return ExportResult{}, err
	}
	if err := tmpFile.Close(); err != nil {
		return ExportResult{}, err
	}

	writtenBytes, verified := verifyFileSHA256(tmpPath, expectedSum)
	if !verified || writtenBytes != int64(len(rawBytes)) {
		return ExportResult{}, errors.New("sha256 verification failed after writing temp file")
	}

	if err := os.Rename(tmpPath, targetPath); err != nil {
		return ExportResult{}, err
	}
	cleanupTmp = false

	info, err := os.Stat(targetPath)
	if err != nil || info.Size() != int64(len(rawBytes)) {
		return ExportResult{}, errors.New("post-rename file verification failed")
	}

	s.pending[hashHex] = indexEntry{
		RelativePath:    relPath,
		Bytes:           writtenBytes,
		HeaderMessageID: req.HeaderMessageID,
		ExportedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	if len(s.pending) >= indexFlushEvery {
		if err := s.Flush(); err != nil {
			return ExportResult{}, err
		}
	}

	return ExportResult{
		TargetPath:       targetPath,
		RelativePath:     relPath,
		BytesWritten:     writtenBytes,
		SHA256:           hashHex,
		Verified:         true,
		SkippedDuplicate: false,
		DryRun:           false,
	}, nil
}

// Stats returns the number and total byte size of .eml files under the archive root.
func Stats(archiveDir string) (ArchiveStats, error) {
	root, err := ResolveRoot(archiveDir)
	if err != nil {
		return ArchiveStats{}, err
	}
	info, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ArchiveStats{ArchiveDir: root, Exists: false}, nil
		}
		return ArchiveStats{}, err
	}
	if !info.IsDir() {
		return ArchiveStats{}, fmt.Errorf("archive path is not a directory: %s", root)
	}
	stats := ArchiveStats{ArchiveDir: root, Exists: true}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(d.Name()), ".eml") {
			fi, err := d.Info()
			if err == nil {
				stats.FileCount++
				stats.TotalBytes += fi.Size()
			}
		}
		return nil
	})
	return stats, err
}
