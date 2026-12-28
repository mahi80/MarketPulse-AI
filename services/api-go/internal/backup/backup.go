// Package backup creates, verifies and restores self-contained archives of the
// API's local persistence (DATA_DIR) plus the append-only audit log.
//
// An archive is a gzip-compressed tar file whose first entry is
// backup-manifest.json listing every payload file with its size and SHA-256.
// Payload entries are the regular files under DATA_DIR stored as data/<rel>
// and, when present, the audit log stored as audit.jsonl. Restoring into a
// destination directory yields <dest>/data/... and <dest>/audit.jsonl, so a
// restored deployment runs with DATA_DIR=<dest>/data and
// AUDIT_FILE=<dest>/audit.jsonl.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/atomicfile"
)

const (
	// FormatVersion is the archive manifest format written by Create.
	FormatVersion = 1
	// ManifestName is the reserved archive entry holding the manifest.
	ManifestName = "backup-manifest.json"
	// DataPrefix prefixes every archived file from DATA_DIR.
	DataPrefix = "data/"
	// AuditName is the archive entry for the audit log when present.
	AuditName = "audit.jsonl"
	// PostgresDumpName is the archive entry for a coordinated pg_dump file.
	PostgresDumpName = "postgres.dump"

	maxManifestBytes = 64 << 20
	maxArchiveFiles  = 200000
)

// ErrInvalidArchive marks archives that fail structural, path or checksum
// validation (corrupt data, tampering, missing or unexpected entries).
var ErrInvalidArchive = errors.New("invalid backup archive")

// Options tunes archive creation.
type Options struct {
	// AppVersion is recorded in the manifest (optional).
	AppVersion string
	// Now overrides the manifest timestamp (defaults to time.Now UTC).
	Now time.Time
	// PostgresDump optionally points to a pg_dump custom-format file captured
	// at the same quiesced point as the file store (API stopped / single-writer
	// lock free). It is stored as postgres.dump in the archive.
	PostgresDump string
}

// FileEntry is one payload file recorded in the manifest.
type FileEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest describes the contents of one backup archive.
type Manifest struct {
	FormatVersion int         `json:"format_version"`
	CreatedAt     time.Time   `json:"created_at"`
	AppVersion    string      `json:"app_version,omitempty"`
	FileCount     int         `json:"file_count"`
	TotalBytes    int64       `json:"total_bytes"`
	Files         []FileEntry `json:"files"`
	// PostgresDump records the coordinated database dump entry when present.
	PostgresDump *FileEntry `json:"postgres_dump,omitempty"`
}

type sourceFile struct {
	path  string // filesystem path to read
	entry FileEntry
}

// Create streams a verified backup archive of dataDir and (when non-empty and
// existing) auditFile to w. Files are recorded with their SHA-256 and re-hashed
// while being written; a file that changes during the backup fails the call.
// Symbolic links and other non-regular files inside dataDir are rejected. When
// auditFile lives inside dataDir (the container default is /data/audit.jsonl)
// it is archived once as audit.jsonl and skipped in the data/ tree instead of
// being duplicated under two names.
func Create(w io.Writer, dataDir, auditFile string, opts Options) (*Manifest, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("backup: data dir is required")
	}
	info, err := os.Stat(dataDir)
	if err != nil {
		return nil, fmt.Errorf("backup: data dir: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("backup: data dir %q is not a directory", dataDir)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	auditClean := ""
	if strings.TrimSpace(auditFile) != "" {
		abs, err := filepath.Abs(auditFile)
		if err != nil {
			return nil, fmt.Errorf("backup: audit file: %w", err)
		}
		auditClean = filepath.Clean(abs)
	}
	pgDumpClean := ""
	if strings.TrimSpace(opts.PostgresDump) != "" {
		abs, err := filepath.Abs(opts.PostgresDump)
		if err != nil {
			return nil, fmt.Errorf("backup: postgres dump: %w", err)
		}
		pgDumpClean = filepath.Clean(abs)
	}

	sources := make([]sourceFile, 0, 16)
	addSource := func(fsPath, archivePath string) error {
		fi, err := os.Lstat(fsPath)
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("backup: %s is not a regular file", fsPath)
		}
		sum, err := hashFile(fsPath)
		if err != nil {
			return err
		}
		sources = append(sources, sourceFile{
			path: fsPath,
			entry: FileEntry{
				Path:   archivePath,
				Size:   fi.Size(),
				SHA256: sum,
			},
		})
		return nil
	}

	err = filepath.WalkDir(dataDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("backup: %s is not a regular file", p)
		}
		if abs, err := filepath.Abs(p); err == nil {
			clean := filepath.Clean(abs)
			if auditClean != "" && clean == auditClean {
				return nil // archived once below as audit.jsonl
			}
			if pgDumpClean != "" && clean == pgDumpClean {
				return nil // archived once below as postgres.dump
			}
		}
		rel, err := filepath.Rel(dataDir, p)
		if isTransientFile(p, rel) {
			return nil
		}
		if err != nil {
			return err
		}
		return addSource(p, DataPrefix+filepath.ToSlash(rel))
	})
	if err != nil {
		return nil, fmt.Errorf("backup: scan data dir: %w", err)
	}

	if auditFile != "" {
		fi, err := os.Lstat(auditFile)
		switch {
		case err == nil:
			if !fi.Mode().IsRegular() {
				return nil, fmt.Errorf("backup: audit file %q is not a regular file", auditFile)
			}
			if err := addSource(auditFile, AuditName); err != nil {
				return nil, fmt.Errorf("backup: audit file: %w", err)
			}
		case errors.Is(err, os.ErrNotExist):
			// No audit events yet: archive data only.
		default:
			return nil, fmt.Errorf("backup: audit file: %w", err)
		}
	}

	pgEntry := (*FileEntry)(nil)
	if pgDumpClean != "" {
		if err := addSource(pgDumpClean, PostgresDumpName); err != nil {
			return nil, fmt.Errorf("backup: postgres dump: %w", err)
		}
		if len(sources) == 0 || sources[len(sources)-1].entry.Path != PostgresDumpName {
			return nil, errors.New("backup: postgres dump was not registered")
		}
		e := sources[len(sources)-1].entry
		pgEntry = &e
	}

	sort.Slice(sources, func(i, j int) bool { return sources[i].entry.Path < sources[j].entry.Path })
	if len(sources) > maxArchiveFiles {
		return nil, fmt.Errorf("backup: too many files (%d, max %d)", len(sources), maxArchiveFiles)
	}

	man := &Manifest{
		FormatVersion: FormatVersion,
		CreatedAt:     now.UTC().Truncate(time.Second),
		AppVersion:    strings.TrimSpace(opts.AppVersion),
		FileCount:     len(sources),
		Files:         make([]FileEntry, len(sources)),
		PostgresDump:  pgEntry,
	}
	for i, s := range sources {
		man.Files[i] = s.entry
		man.TotalBytes += s.entry.Size
	}
	manRaw, err := json.Marshal(man)
	if err != nil {
		return nil, fmt.Errorf("backup: encode manifest: %w", err)
	}
	if len(manRaw) > maxManifestBytes {
		return nil, fmt.Errorf("backup: manifest too large (%d bytes)", len(manRaw))
	}

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	modTime := man.CreatedAt
	if err := tw.WriteHeader(&tar.Header{
		Name:     ManifestName,
		Mode:     0o644,
		Size:     int64(len(manRaw)),
		ModTime:  modTime,
		Typeflag: tar.TypeReg,
	}); err != nil {
		return nil, fmt.Errorf("backup: write manifest header: %w", err)
	}
	if _, err := tw.Write(manRaw); err != nil {
		return nil, fmt.Errorf("backup: write manifest: %w", err)
	}

	for _, s := range sources {
		if err := writeFileEntry(tw, s.path, s.entry, modTime); err != nil {
			return nil, fmt.Errorf("backup: archive %s: %w", s.entry.Path, err)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("backup: close tar: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, fmt.Errorf("backup: close gzip: %w", err)
	}
	return man, nil
}

// isTransientFile excludes atomic-write temp files (both ".<name>.<rand>.tmp"
// and store temp names such as "<symbol>.<rand>.tmp") and the single-writer
// lock marker from backups; they are runtime artifacts, not durable data.
func isTransientFile(fsPath, rel string) bool {
	base := filepath.Base(fsPath)
	if base == ".write.lock" || base == ".write.lock.marker" {
		return true
	}
	if atomicfile.IsTempName(base) {
		return true
	}
	slashRel := filepath.ToSlash(rel)
	return slashRel == ".write.lock" || slashRel == ".write.lock.marker"
}

func writeFileEntry(tw *tar.Writer, fsPath string, entry FileEntry, modTime time.Time) error {
	f, err := os.Open(fsPath)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() != entry.Size {
		return errors.New("file changed during backup")
	}
	if err := tw.WriteHeader(&tar.Header{
		Name:     entry.Path,
		Mode:     0o644,
		Size:     entry.Size,
		ModTime:  modTime,
		Typeflag: tar.TypeReg,
	}); err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tw, h), f)
	if err != nil {
		return err
	}
	if n != entry.Size {
		return errors.New("file changed during backup")
	}
	// The entry was hashed while planning the manifest; re-hashing the streamed
	// bytes guards against a file modified between hashing and archiving.
	if got := hex.EncodeToString(h.Sum(nil)); got != entry.SHA256 {
		return errors.New("file changed during backup")
	}
	return nil
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Verify checks an archive end to end without extracting it: the manifest must
// come first and match every payload entry's path, size and SHA-256, with no
// missing, extra or duplicate entries.
func Verify(r io.Reader) (*Manifest, error) {
	return walkArchive(r, "")
}

// Restore verifies an archive and extracts it into dest, which must not exist
// yet. Extraction happens in a temporary sibling directory and is renamed into
// place only after every entry passed its path, size and checksum checks.
func Restore(r io.Reader, dest string) (*Manifest, error) {
	if strings.TrimSpace(dest) == "" {
		return nil, errors.New("backup: restore destination is required")
	}
	if _, err := os.Lstat(dest); err == nil {
		return nil, fmt.Errorf("backup: restore destination %q already exists", dest)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("backup: inspect restore destination: %w", err)
	}
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, fmt.Errorf("backup: create destination parent: %w", err)
	}
	tmp, err := os.MkdirTemp(parent, ".mp-restore-*")
	if err != nil {
		return nil, fmt.Errorf("backup: create staging dir: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(tmp)
		}
	}()
	man, err := walkArchive(r, tmp)
	if err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return nil, fmt.Errorf("backup: finalize restore: %w", err)
	}
	if d, derr := os.Open(parent); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	ok = true
	return man, nil
}

// walkArchive validates an archive stream. When extractRoot is non-empty every
// payload entry is also written beneath it.
func walkArchive(r io.Reader, extractRoot string) (*Manifest, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("%w: gzip: %v", ErrInvalidArchive, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	hdr, err := tr.Next()
	if err != nil {
		return nil, fmt.Errorf("%w: read manifest: %v", ErrInvalidArchive, err)
	}
	if hdr.Name != ManifestName || hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
		return nil, fmt.Errorf("%w: first entry must be %s", ErrInvalidArchive, ManifestName)
	}
	if hdr.Size < 0 || hdr.Size > maxManifestBytes {
		return nil, fmt.Errorf("%w: manifest size %d out of range", ErrInvalidArchive, hdr.Size)
	}
	raw, err := io.ReadAll(io.LimitReader(tr, maxManifestBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read manifest body: %v", ErrInvalidArchive, err)
	}
	if int64(len(raw)) > maxManifestBytes {
		return nil, fmt.Errorf("%w: manifest too large", ErrInvalidArchive)
	}
	var man Manifest
	if err := json.Unmarshal(raw, &man); err != nil {
		return nil, fmt.Errorf("%w: decode manifest: %v", ErrInvalidArchive, err)
	}
	if err := validateManifest(&man); err != nil {
		return nil, err
	}

	listed := make(map[string]FileEntry, len(man.Files))
	for _, f := range man.Files {
		listed[f.Path] = f
	}
	seen := make(map[string]bool, len(man.Files))

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: read archive: %v", ErrInvalidArchive, err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return nil, fmt.Errorf("%w: entry %q is not a regular file", ErrInvalidArchive, hdr.Name)
		}
		want, ok := listed[hdr.Name]
		if !ok {
			return nil, fmt.Errorf("%w: unexpected entry %q", ErrInvalidArchive, hdr.Name)
		}
		if seen[hdr.Name] {
			return nil, fmt.Errorf("%w: duplicate entry %q", ErrInvalidArchive, hdr.Name)
		}
		if hdr.Size != want.Size {
			return nil, fmt.Errorf("%w: entry %q size %d, manifest says %d", ErrInvalidArchive, hdr.Name, hdr.Size, want.Size)
		}
		var dst io.Writer = io.Discard
		var out *os.File
		if extractRoot != "" {
			target := filepath.Join(extractRoot, filepath.FromSlash(hdr.Name))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return nil, fmt.Errorf("backup: create dir for %q: %w", hdr.Name, err)
			}
			out, err = os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if err != nil {
				return nil, fmt.Errorf("backup: create %q: %w", hdr.Name, err)
			}
			dst = out
		}
		h := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(dst, h), tr)
		var closeErr error
		if out != nil {
			if serr := out.Sync(); serr != nil {
				closeErr = serr
			}
			if cerr := out.Close(); closeErr == nil {
				closeErr = cerr
			}
		}
		if copyErr != nil {
			return nil, fmt.Errorf("%w: read entry %q: %v", ErrInvalidArchive, hdr.Name, copyErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("backup: write %q: %w", hdr.Name, closeErr)
		}
		if n != want.Size {
			return nil, fmt.Errorf("%w: entry %q decoded %d bytes, manifest says %d", ErrInvalidArchive, hdr.Name, n, want.Size)
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != want.SHA256 {
			return nil, fmt.Errorf("%w: entry %q checksum mismatch", ErrInvalidArchive, hdr.Name)
		}
		seen[hdr.Name] = true
	}
	// Drain the gzip stream so its CRC/size trailer is verified; without this a
	// truncated archive ending after the tar EOF blocks would pass verification.
	// Tar archives end with zero padding after the EOF marker, so any non-zero
	// decompressed tail is unexpected data.
	tail := make([]byte, 32*1024)
	for {
		n, err := gz.Read(tail)
		for _, b := range tail[:n] {
			if b != 0 {
				return nil, fmt.Errorf("%w: unexpected trailing data after tar end", ErrInvalidArchive)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: gzip: %v", ErrInvalidArchive, err)
		}
	}
	if len(seen) != len(man.Files) {
		missing := make([]string, 0)
		for _, f := range man.Files {
			if !seen[f.Path] {
				missing = append(missing, f.Path)
			}
		}
		return nil, fmt.Errorf("%w: missing %d listed file(s), first %q", ErrInvalidArchive, len(missing), missing[0])
	}
	return &man, nil
}

func validateManifest(m *Manifest) error {
	if m.FormatVersion != FormatVersion {
		return fmt.Errorf("%w: unsupported format_version %d (want %d)", ErrInvalidArchive, m.FormatVersion, FormatVersion)
	}
	if m.CreatedAt.IsZero() {
		return fmt.Errorf("%w: manifest created_at is missing", ErrInvalidArchive)
	}
	if m.FileCount != len(m.Files) {
		return fmt.Errorf("%w: manifest file_count %d != %d entries", ErrInvalidArchive, m.FileCount, len(m.Files))
	}
	if len(m.Files) > maxArchiveFiles {
		return fmt.Errorf("%w: too many files (%d, max %d)", ErrInvalidArchive, len(m.Files), maxArchiveFiles)
	}
	seen := make(map[string]bool, len(m.Files))
	var total int64
	for _, f := range m.Files {
		if err := validateArchivePath(f.Path); err != nil {
			return err
		}
		if seen[f.Path] {
			return fmt.Errorf("%w: duplicate manifest path %q", ErrInvalidArchive, f.Path)
		}
		seen[f.Path] = true
		if f.Size < 0 {
			return fmt.Errorf("%w: negative size for %q", ErrInvalidArchive, f.Path)
		}
		if len(f.SHA256) != 64 {
			return fmt.Errorf("%w: bad checksum for %q", ErrInvalidArchive, f.Path)
		}
		if _, err := hex.DecodeString(f.SHA256); err != nil || f.SHA256 != strings.ToLower(f.SHA256) {
			return fmt.Errorf("%w: bad checksum for %q", ErrInvalidArchive, f.Path)
		}
		total += f.Size
	}
	if total != m.TotalBytes {
		return fmt.Errorf("%w: manifest total_bytes %d != %d", ErrInvalidArchive, m.TotalBytes, total)
	}
	if m.PostgresDump != nil {
		if m.PostgresDump.Path != PostgresDumpName {
			return fmt.Errorf("%w: manifest postgres_dump path %q is invalid", ErrInvalidArchive, m.PostgresDump.Path)
		}
		var matched bool
		for _, f := range m.Files {
			if f.Path == PostgresDumpName {
				matched = f.Size == m.PostgresDump.Size && f.SHA256 == m.PostgresDump.SHA256
				break
			}
		}
		if !matched {
			return fmt.Errorf("%w: manifest postgres_dump does not match a listed file", ErrInvalidArchive)
		}
	}
	return nil
}

// validateArchivePath only allows audit.jsonl and clean data/<rel> paths with
// forward slashes; anything that could escape an extraction root is rejected.
func validateArchivePath(p string) error {
	if p == "" || p == ManifestName {
		return fmt.Errorf("%w: invalid entry path %q", ErrInvalidArchive, p)
	}
	if strings.ContainsAny(p, "\\\x00") || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return fmt.Errorf("%w: invalid entry path %q", ErrInvalidArchive, p)
	}
	if path.Clean(p) != p {
		return fmt.Errorf("%w: invalid entry path %q", ErrInvalidArchive, p)
	}
	if p == AuditName || p == PostgresDumpName {
		return nil
	}
	if !strings.HasPrefix(p, DataPrefix) || len(p) == len(DataPrefix) {
		return fmt.Errorf("%w: invalid entry path %q", ErrInvalidArchive, p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%w: invalid entry path %q", ErrInvalidArchive, p)
		}
	}
	return nil
}
