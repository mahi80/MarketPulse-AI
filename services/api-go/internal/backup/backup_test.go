package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var fixedNow = time.Date(2026, 12, 28, 11, 0, 0, 0, time.UTC)

func writeFile(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func sampleTree(t *testing.T) (dataDir, auditFile string) {
	t.Helper()
	root := t.TempDir()
	dataDir = filepath.Join(root, "data")
	auditFile = filepath.Join(root, "audit.jsonl")
	writeFile(t, filepath.Join(dataDir, "bars", "NIFTY.csv"), "ts,open,high,low,close,volume\n1,2,3,4,5,6\n")
	writeFile(t, filepath.Join(dataDir, "bars", "NIFTY.meta.json"), `{"source":"test"}`)
	writeFile(t, filepath.Join(dataDir, "runs", "run-1.json"), `{"id":"run-1"}`)
	writeFile(t, filepath.Join(dataDir, "reviews", "rv-1.json"), `{"id":"rv-1","revision":2}`)
	writeFile(t, auditFile, `{"action":"server_started"}`+"\n"+`{"action":"backtest_run"}`+"\n")
	return dataDir, auditFile
}

func sha(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

type rawEntry struct {
	name string
	body []byte
	typ  byte
}

func buildArchive(t *testing.T, manifestJSON []byte, entries []rawEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if manifestJSON != nil {
		if err := tw.WriteHeader(&tar.Header{Name: ManifestName, Mode: 0o644, Size: int64(len(manifestJSON)), ModTime: fixedNow, Typeflag: tar.TypeReg}); err != nil {
			t.Fatalf("manifest header: %v", err)
		}
		if _, err := tw.Write(manifestJSON); err != nil {
			t.Fatalf("manifest body: %v", err)
		}
	}
	for _, e := range entries {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), ModTime: fixedNow, Typeflag: typ}); err != nil {
			t.Fatalf("header %s: %v", e.name, err)
		}
		if len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatalf("body %s: %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func manifestFor(files map[string][]byte) *Manifest {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sortStrings(paths)
	m := &Manifest{FormatVersion: FormatVersion, CreatedAt: fixedNow, AppVersion: "9.9.9-test", FileCount: len(paths), Files: make([]FileEntry, 0, len(paths))}
	for _, p := range paths {
		m.Files = append(m.Files, FileEntry{Path: p, Size: int64(len(files[p])), SHA256: sha(files[p])})
		m.TotalBytes += int64(len(files[p]))
	}
	return m
}

func sortStrings(ss []string) {
	for i := 1; i < len(ss); i++ {
		for j := i; j > 0 && ss[j] < ss[j-1]; j-- {
			ss[j], ss[j-1] = ss[j-1], ss[j]
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func TestCreateVerifyRestoreRoundTrip(t *testing.T) {
	dataDir, auditFile := sampleTree(t)
	var buf bytes.Buffer
	man, err := Create(&buf, dataDir, auditFile, Options{AppVersion: " 1.2.3 ", Now: fixedNow})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if man.FormatVersion != FormatVersion || man.AppVersion != "1.2.3" || !man.CreatedAt.Equal(fixedNow) {
		t.Fatalf("manifest header: %+v", man)
	}
	wantPaths := []string{"audit.jsonl", "data/bars/NIFTY.csv", "data/bars/NIFTY.meta.json", "data/reviews/rv-1.json", "data/runs/run-1.json"}
	gotPaths := make([]string, len(man.Files))
	var total int64
	for i, f := range man.Files {
		gotPaths[i] = f.Path
		total += f.Size
		if len(f.SHA256) != 64 || f.SHA256 != strings.ToLower(f.SHA256) {
			t.Fatalf("bad sha for %s: %q", f.Path, f.SHA256)
		}
	}
	if !reflect.DeepEqual(gotPaths, wantPaths) || man.FileCount != len(wantPaths) || man.TotalBytes != total {
		t.Fatalf("files = %v count=%d total=%d", gotPaths, man.FileCount, man.TotalBytes)
	}
	auditBody, _ := os.ReadFile(auditFile)
	if man.Files[0].SHA256 != sha(auditBody) || man.Files[0].Size != int64(len(auditBody)) {
		t.Fatalf("audit entry mismatch: %+v", man.Files[0])
	}
	archive := buf.Bytes()

	verified, err := Verify(bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !reflect.DeepEqual(verified, man) {
		t.Fatalf("verified manifest differs:\n got %+v\nwant %+v", verified, man)
	}

	parent := t.TempDir()
	dest := filepath.Join(parent, "restored")
	restoredMan, err := Restore(bytes.NewReader(archive), dest)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !reflect.DeepEqual(restoredMan, man) {
		t.Fatalf("restored manifest differs")
	}
	gotAudit, err := os.ReadFile(filepath.Join(dest, "audit.jsonl"))
	if err != nil || !bytes.Equal(gotAudit, auditBody) {
		t.Fatalf("restored audit = %q err=%v", gotAudit, err)
	}
	for _, name := range []string{"bars/NIFTY.csv", "bars/NIFTY.meta.json", "reviews/rv-1.json", "runs/run-1.json"} {
		want, _ := os.ReadFile(filepath.Join(dataDir, filepath.FromSlash(name)))
		got, err := os.ReadFile(filepath.Join(dest, "data", filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("restored data/%s mismatch: %v", name, err)
		}
	}
	// No staging directories remain next to the restored tree.
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 1 || entries[0].Name() != "restored" {
		t.Fatalf("parent entries = %v err=%v", entries, err)
	}

	// Restoring over an existing destination is refused and leaves it untouched.
	if _, err := Restore(bytes.NewReader(archive), dest); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("restore over existing: %v", err)
	}
	sentinel := filepath.Join(dest, "keep.txt")
	writeFile(t, sentinel, "keep")
	if _, err := Restore(bytes.NewReader(archive), dest); err == nil {
		t.Fatal("second restore over existing succeeded")
	}
	if b, err := os.ReadFile(sentinel); err != nil || string(b) != "keep" {
		t.Fatalf("sentinel changed: %q %v", b, err)
	}
}

func TestCreateEmptyDataAndMissingAudit(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	auditFile := filepath.Join(root, "missing-audit.jsonl")
	var buf bytes.Buffer
	man, err := Create(&buf, dataDir, auditFile, Options{Now: fixedNow})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if man.FileCount != 0 || man.TotalBytes != 0 || man.Files == nil || len(man.Files) != 0 {
		t.Fatalf("empty manifest: %+v", man)
	}
	if _, err := Verify(bytes.NewReader(buf.Bytes())); err != nil {
		t.Fatalf("verify empty: %v", err)
	}
	dest := filepath.Join(root, "empty-restore")
	if _, err := Restore(bytes.NewReader(buf.Bytes()), dest); err != nil {
		t.Fatalf("restore empty: %v", err)
	}
	if fi, err := os.Stat(dest); err != nil || !fi.IsDir() {
		t.Fatalf("empty restore dest: %v %v", fi, err)
	}
}

func TestCreateValidation(t *testing.T) {
	root := t.TempDir()
	fileAsDir := filepath.Join(root, "not-a-dir")
	writeFile(t, fileAsDir, "x")
	auditDir := filepath.Join(root, "audit-dir")
	if err := os.MkdirAll(auditDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name      string
		dataDir   string
		auditFile string
		needle    string
	}{
		{"empty data dir", "", "", "data dir is required"},
		{"missing data dir", filepath.Join(root, "nope"), "", "data dir"},
		{"data dir is a file", fileAsDir, "", "is not a directory"},
		{"audit path is a dir", root, auditDir, "not a regular file"},
	}
	for _, tc := range cases {
		var buf bytes.Buffer
		_, err := Create(&buf, tc.dataDir, tc.auditFile, Options{})
		if err == nil || !strings.Contains(err.Error(), tc.needle) {
			t.Fatalf("%s: err = %v, want %q", tc.name, err, tc.needle)
		}
	}
}

func TestCreateRejectsSymlinks(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	writeFile(t, filepath.Join(dataDir, "real.json"), "{}")
	link := filepath.Join(dataDir, "link.json")
	if err := os.Symlink(filepath.Join(dataDir, "real.json"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	var buf bytes.Buffer
	if _, err := Create(&buf, dataDir, "", Options{}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("symlink create err = %v", err)
	}
}

func TestVerifyRejectsTamperedAndMalformedArchives(t *testing.T) {
	files := map[string][]byte{
		"data/bars/NIFTY.csv": []byte("ts,close\n1,100\n"),
		"audit.jsonl":         []byte(`{"action":"a"}` + "\n"),
	}
	man := manifestFor(files)
	manJSON := mustJSON(t, man)

	validEntries := []rawEntry{
		{name: "data/bars/NIFTY.csv", body: files["data/bars/NIFTY.csv"]},
		{name: "audit.jsonl", body: files["audit.jsonl"]},
	}
	if _, err := Verify(bytes.NewReader(buildArchive(t, manJSON, validEntries))); err != nil {
		t.Fatalf("baseline archive invalid: %v", err)
	}

	cloneMan := func(mut func(m *Manifest)) []byte {
		m := *man
		m.Files = append([]FileEntry(nil), man.Files...)
		mut(&m)
		return mustJSON(t, &m)
	}

	cases := []struct {
		name    string
		archive []byte
		needle  string
	}{
		{
			name:    "tampered payload content",
			archive: buildArchive(t, manJSON, []rawEntry{{name: "data/bars/NIFTY.csv", body: []byte("ts,close\n1,101\n")}, validEntries[1]}),
			needle:  "checksum mismatch",
		},
		{
			name:    "payload size differs",
			archive: buildArchive(t, manJSON, []rawEntry{{name: "data/bars/NIFTY.csv", body: []byte("short")}, validEntries[1]}),
			needle:  "size",
		},
		{
			name:    "missing listed file",
			archive: buildArchive(t, manJSON, validEntries[:1]),
			needle:  "missing 1 listed",
		},
		{
			name:    "unexpected extra entry",
			archive: buildArchive(t, manJSON, append(append([]rawEntry(nil), validEntries...), rawEntry{name: "data/extra.json", body: []byte("{}")})),
			needle:  "unexpected entry",
		},
		{
			name:    "duplicate entry",
			archive: buildArchive(t, manJSON, append(append([]rawEntry(nil), validEntries...), validEntries[0])),
			needle:  "duplicate entry",
		},
		{
			name:    "manifest not first",
			archive: buildArchive(t, nil, append(append([]rawEntry(nil), validEntries...), rawEntry{name: ManifestName, body: manJSON})),
			needle:  "first entry must be",
		},
		{
			name:    "not gzip",
			archive: []byte("not an archive at all"),
			needle:  "gzip",
		},
		{
			name:    "truncated gzip",
			archive: buildArchive(t, manJSON, validEntries)[:20],
			needle:  "",
		},
		{
			name:    "manifest bad json",
			archive: buildArchive(t, []byte("{not json"), nil),
			needle:  "decode manifest",
		},
		{
			name:    "unsupported format version",
			archive: buildArchive(t, cloneMan(func(m *Manifest) { m.FormatVersion = 2 }), validEntries),
			needle:  "unsupported format_version",
		},
		{
			name:    "file count mismatch",
			archive: buildArchive(t, cloneMan(func(m *Manifest) { m.FileCount = 5 }), validEntries),
			needle:  "file_count",
		},
		{
			name:    "total bytes mismatch",
			archive: buildArchive(t, cloneMan(func(m *Manifest) { m.TotalBytes++ }), validEntries),
			needle:  "total_bytes",
		},
		{
			name:    "duplicate manifest path",
			archive: buildArchive(t, cloneMan(func(m *Manifest) { m.Files[1].Path = m.Files[0].Path }), validEntries),
			needle:  "duplicate manifest path",
		},
		{
			name:    "non-regular entry",
			archive: buildArchive(t, manJSON, []rawEntry{{name: "data/bars/NIFTY.csv", typ: tar.TypeDir}, validEntries[1]}),
			needle:  "not a regular file",
		},
	}
	for _, tc := range cases {
		if _, err := Verify(bytes.NewReader(tc.archive)); err == nil {
			t.Fatalf("%s: verify succeeded, want error containing %q", tc.name, tc.needle)
		} else if !errors.Is(err, ErrInvalidArchive) {
			t.Fatalf("%s: error %v does not wrap ErrInvalidArchive", tc.name, err)
		} else if tc.needle != "" && !strings.Contains(err.Error(), tc.needle) {
			t.Fatalf("%s: err = %v, want %q", tc.name, err, tc.needle)
		}
	}
}

func TestVerifyRejectsUnsafePaths(t *testing.T) {
	body := []byte("evil")
	badPaths := []string{
		"../evil.json",
		"data/../../evil.json",
		"data/../evil.json",
		"/etc/evil",
		"data\\evil.json",
		"other/evil.json",
		"data/",
		"data//evil.json",
		"data/./evil.json",
		ManifestName,
		"",
	}
	for _, p := range badPaths {
		m := &Manifest{FormatVersion: FormatVersion, CreatedAt: fixedNow, FileCount: 1, TotalBytes: int64(len(body)), Files: []FileEntry{{Path: p, Size: int64(len(body)), SHA256: sha(body)}}}
		var entries []rawEntry
		// tar headers cannot encode empty or trailing-slash names; those cases
		// are still rejected while validating the manifest itself.
		if p != "" && !strings.HasSuffix(p, "/") {
			entries = append(entries, rawEntry{name: p, body: body})
		}
		archive := buildArchive(t, mustJSON(t, m), entries)
		if _, err := Verify(bytes.NewReader(archive)); err == nil || !strings.Contains(err.Error(), "invalid entry path") && !strings.Contains(err.Error(), "unexpected") {
			t.Fatalf("path %q: verify err = %v", p, err)
		}
		parent := t.TempDir()
		dest := filepath.Join(parent, "dest")
		if _, err := Restore(bytes.NewReader(archive), dest); err == nil {
			t.Fatalf("path %q: restore succeeded", p)
		}
		// Nothing may be written outside dest and no staging dirs may remain.
		if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("path %q: dest exists after failed restore (err=%v)", p, err)
		}
		if entries, _ := os.ReadDir(parent); len(entries) != 0 {
			t.Fatalf("path %q: leftover parent entries %v", p, entries)
		}
	}
}

func TestRestoreAtomicAndInputValidation(t *testing.T) {
	files := map[string][]byte{"data/a.json": []byte(`{"a":1}`)}
	man := manifestFor(files)
	manJSON := mustJSON(t, man)
	tampered := buildArchive(t, manJSON, []rawEntry{{name: "data/a.json", body: []byte(`{"a":2}`)}})
	parent := t.TempDir()
	dest := filepath.Join(parent, "dest")
	if _, err := Restore(bytes.NewReader(tampered), dest); err == nil || !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("tampered restore err = %v", err)
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dest exists after failed restore: %v", err)
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatalf("leftover staging dirs: %v %v", entries, err)
	}
	if _, err := Restore(bytes.NewReader(tampered), ""); err == nil || !strings.Contains(err.Error(), "destination is required") {
		t.Fatalf("empty dest err = %v", err)
	}
	if _, err := Restore(bytes.NewReader(tampered), dest+"-ok"); err == nil {
		t.Fatal("tampered restore to fresh dest succeeded")
	}
}

func TestValidateArchivePathRejectsUppercaseOrTraversal(t *testing.T) {
	good := []string{"audit.jsonl", "data/bars/NIFTY.csv", "data/reviews/rv-1.json", "data/a"}
	for _, p := range good {
		if err := validateArchivePath(p); err != nil {
			t.Fatalf("path %q rejected: %v", p, err)
		}
	}
	bad := []string{"data/", "data", "audit.jsonl/", "./audit.jsonl", "data/..", "data/a/../../b", "backup-manifest.json"}
	for _, p := range bad {
		if err := validateArchivePath(p); err == nil {
			t.Fatalf("path %q accepted", p)
		}
	}
}

func TestCreateAuditInsideDataDirArchivedOnce(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	auditFile := filepath.Join(dataDir, "audit.jsonl")
	writeFile(t, filepath.Join(dataDir, "bars", "NIFTY.csv"), "ts,open,high,low,close,volume\n1,2,3,4,5,6\n")
	writeFile(t, auditFile, `{"action":"server_started"}`+"\n")

	var buf bytes.Buffer
	man, err := Create(&buf, dataDir, auditFile, Options{Now: fixedNow})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	gotPaths := make([]string, len(man.Files))
	for i, f := range man.Files {
		gotPaths[i] = f.Path
	}
	wantPaths := []string{"audit.jsonl", "data/bars/NIFTY.csv"}
	if !reflect.DeepEqual(gotPaths, wantPaths) || man.FileCount != 2 {
		t.Fatalf("paths = %v count=%d, want %v (audit must not be duplicated as data/audit.jsonl)", gotPaths, man.FileCount, wantPaths)
	}
	if _, err := Verify(bytes.NewReader(buf.Bytes())); err != nil {
		t.Fatalf("verify: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "restored")
	if _, err := Restore(bytes.NewReader(buf.Bytes()), dest); err != nil {
		t.Fatalf("restore: %v", err)
	}
	gotAudit, err := os.ReadFile(filepath.Join(dest, AuditName))
	if err != nil || string(gotAudit) != `{"action":"server_started"}`+"\n" {
		t.Fatalf("restored audit = %q err=%v", gotAudit, err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "data", "audit.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restored data/audit.jsonl should not exist: %v", err)
	}
}

func TestRestoreCleansStagingOnTruncatedArchive(t *testing.T) {
	dataDir, auditFile := sampleTree(t)
	var buf bytes.Buffer
	if _, err := Create(&buf, dataDir, auditFile, Options{Now: fixedNow}); err != nil {
		t.Fatalf("create: %v", err)
	}
	archive := buf.Bytes()
	if len(archive) < 16 {
		t.Fatal("archive unexpectedly small")
	}
	truncated := archive[:len(archive)-12]
	parent := t.TempDir()
	dest := filepath.Join(parent, "dest")
	if _, err := Restore(bytes.NewReader(truncated), dest); err == nil {
		t.Fatal("truncated restore succeeded")
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dest exists after truncated restore: %v", err)
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatalf("staging dir left behind after truncated restore: %v %v", entries, err)
	}
}
