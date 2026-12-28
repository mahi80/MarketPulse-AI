package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSealStreamRoundTripTamperAndWrongKey(t *testing.T) {
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	sizes := []int{0, 1, 1023, chunkSize - 1, chunkSize, chunkSize + 1, 2*chunkSize + 7}
	for _, n := range sizes {
		plain := make([]byte, n)
		if _, err := rand.Read(plain); err != nil {
			t.Fatal(err)
		}
		var enc bytes.Buffer
		if err := SealStream(&enc, bytes.NewReader(plain), key); err != nil {
			t.Fatalf("size %d: seal: %v", n, err)
		}
		var dec bytes.Buffer
		if err := DecryptStream(&dec, bytes.NewReader(enc.Bytes()), key); err != nil {
			t.Fatalf("size %d: decrypt: %v", n, err)
		}
		if !bytes.Equal(dec.Bytes(), plain) {
			t.Fatalf("size %d: round trip mismatch", n)
		}
		var bad bytes.Buffer
		if err := DecryptStream(&bad, bytes.NewReader(enc.Bytes()), wrong); !errors.Is(err, ErrDecrypt) {
			t.Fatalf("size %d: wrong key err = %v, want ErrDecrypt", n, err)
		}
		if n == 0 {
			// Tampering any byte (including the final chunk tag) must fail.
			tampered := append([]byte(nil), enc.Bytes()...)
			tampered[len(tampered)-1] ^= 0x01
			if err := DecryptStream(&bad, bytes.NewReader(tampered), key); !errors.Is(err, ErrDecrypt) {
				t.Fatalf("tampered err = %v, want ErrDecrypt", err)
			}
			// Truncation must fail rather than return partial plaintext.
			if err := DecryptStream(&bad, bytes.NewReader(enc.Bytes()[:len(enc.Bytes())-1]), key); !errors.Is(err, ErrDecrypt) {
				t.Fatalf("truncated err = %v, want ErrDecrypt", err)
			}
			// Appending trailing bytes must fail.
			appended := append(append([]byte(nil), enc.Bytes()...), 0x00)
			if err := DecryptStream(&bad, bytes.NewReader(appended), key); !errors.Is(err, ErrDecrypt) {
				t.Fatalf("appended err = %v, want ErrDecrypt", err)
			}
		}
	}
}

func TestSealStreamRejectsWrongKeyLength(t *testing.T) {
	var out bytes.Buffer
	if err := SealStream(&out, strings.NewReader("x"), make([]byte, 16)); err == nil {
		t.Fatal("expected error for short key")
	}
}

func TestReadKeyFileEncodingsAndErrors(t *testing.T) {
	dir := t.TempDir()
	key := bytes.Repeat([]byte{0xAB}, 32)
	cases := map[string][]byte{
		"raw.key":    key,
		"hex.key":    []byte(hex.EncodeToString(key) + "\n"),
		"b64.key":    []byte(base64.StdEncoding.EncodeToString(key) + "\n"),
		"b64raw.key": []byte(base64.RawStdEncoding.EncodeToString(key)),
	}
	for name, body := range cases {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := ReadKeyFile(p)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Equal(got, key) {
			t.Fatalf("%s: key mismatch", name)
		}
	}
	bad := filepath.Join(dir, "short.key")
	if err := os.WriteFile(bad, []byte("short-secret-value"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadKeyFile(bad); err == nil || strings.Contains(err.Error(), "short-secret") {
		t.Fatalf("short key err = %v", err)
	}
	if _, err := ReadKeyFile(filepath.Join(dir, "missing.key")); err == nil {
		t.Fatal("expected missing key error")
	}
}

func TestBackupIncludesPostgresDumpExcludesTransientAndEncrypts(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	auditFile := filepath.Join(dir, "audit.jsonl")
	if err := os.MkdirAll(filepath.Join(dataDir, "receipts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "receipts", "rcpt-1.json"), []byte(`{"id":"rcpt-1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, ".receipts.123.tmp"), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "bars"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"RELIANCE.123456.tmp",
		"RELIANCE.meta.654321.tmp",
		"RELIANCE.csv.777777.tmp",
		"RELIANCE.meta.json.888888.tmp",
		".RELIANCE.csv.999999.tmp",
	} {
		if err := os.WriteFile(filepath.Join(dataDir, "bars", name), []byte("partial-bar"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dataDir, "bars", "RELIANCE.csv"), []byte("ts,open,high,low,close,volume\n1,10,11,9,10,5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, ".write.lock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(auditFile, []byte(`{"action":"test"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pgDump := filepath.Join(dir, "pg.dump")
	if err := os.WriteFile(pgDump, []byte("PGDMP-fake-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	var archive bytes.Buffer
	man, err := Create(&archive, dataDir, auditFile, Options{PostgresDump: pgDump})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if man.PostgresDump == nil || man.PostgresDump.Path != PostgresDumpName {
		t.Fatalf("postgres dump manifest = %+v", man.PostgresDump)
	}
	for _, f := range man.Files {
		if strings.Contains(f.Path, ".tmp") || strings.Contains(f.Path, ".write.lock") {
			t.Fatalf("transient file archived: %s", f.Path)
		}
	}

	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	var encrypted bytes.Buffer
	if err := SealStream(&encrypted, bytes.NewReader(archive.Bytes()), key); err != nil {
		t.Fatal(err)
	}
	wrong, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	var wrongOut bytes.Buffer
	if err := DecryptStream(&wrongOut, bytes.NewReader(encrypted.Bytes()), wrong); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong key restore err = %v, want ErrDecrypt", err)
	}
	var decrypted bytes.Buffer
	if err := DecryptStream(&decrypted, bytes.NewReader(encrypted.Bytes()), key); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	restored := filepath.Join(dir, "restored")
	rm, err := Restore(&decrypted, restored)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if rm.PostgresDump == nil {
		t.Fatal("restored manifest missing postgres dump")
	}
	got, err := os.ReadFile(filepath.Join(restored, PostgresDumpName))
	if err != nil {
		t.Fatalf("restored dump: %v", err)
	}
	if string(got) != "PGDMP-fake-bytes" {
		t.Fatalf("restored dump = %q", got)
	}
	if _, err := os.Stat(filepath.Join(restored, "data", ".receipts.123.tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp file restored: %v", err)
	}
	for _, name := range []string{
		"RELIANCE.123456.tmp",
		"RELIANCE.meta.654321.tmp",
		"RELIANCE.csv.777777.tmp",
		"RELIANCE.meta.json.888888.tmp",
		".RELIANCE.csv.999999.tmp",
	} {
		if _, err := os.Stat(filepath.Join(restored, "data", "bars", name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("bar temp %s restored: %v", name, err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(restored, "data", "bars", "RELIANCE.csv")); err != nil || !strings.Contains(string(got), "ts,open") {
		t.Fatalf("restored bar csv = %q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(restored, "data", "receipts", "rcpt-1.json")); err != nil {
		t.Fatalf("data file missing after restore: %v", err)
	}
}

type mutatingWriter struct {
	buf  bytes.Buffer
	path string
	done bool
}

func (m *mutatingWriter) Write(p []byte) (int, error) {
	if !m.done {
		m.done = true
		if err := os.WriteFile(m.path, []byte("modified-during-backup"), 0o644); err != nil {
			return 0, err
		}
	}
	return m.buf.Write(p)
}

func TestBackupDetectsConcurrentModificationAndLeavesPartialOutputInvalid(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "bars"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dataDir, "bars", "RELIANCE.csv")
	if err := os.WriteFile(target, []byte("ts,open,high,low,close,volume\n1,10,11,9,10,5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := &mutatingWriter{path: target}
	_, err := Create(w, dataDir, "", Options{})
	if err == nil || !strings.Contains(err.Error(), "file changed during backup") {
		t.Fatalf("err = %v, want file changed during backup", err)
	}
	got, rerr := os.ReadFile(target)
	if rerr != nil || string(got) != "modified-during-backup" {
		t.Fatalf("persistent modified file = %q err=%v", got, rerr)
	}
	if _, verr := Verify(bytes.NewReader(w.buf.Bytes())); verr == nil {
		t.Fatal("incomplete archive verified successfully; partial backup must not be valid")
	}
	entries, _ := os.ReadDir(dataDir)
	if len(entries) != 1 || entries[0].Name() != "bars" {
		t.Fatalf("backup left artifacts in data dir: %v", entries)
	}
}

func TestBackupMissingPostgresDumpFailsClosed(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, err := Create(&out, dataDir, "", Options{PostgresDump: filepath.Join(dir, "missing.dump")})
	if err == nil {
		t.Fatal("expected error for missing postgres dump")
	}
	if out.Len() != 0 {
		t.Fatalf("expected no partial archive writes, got %d bytes", out.Len())
	}
}

func writeFakeTool(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fake-pg-tool.sh")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDumpAndRestorePostgresNoSecretsInArgs(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("requires POSIX shell")
	}
	dir := t.TempDir()
	logPrefix := filepath.Join(dir, "fake")
	t.Setenv("FAKE_LOG", logPrefix)
	fake := writeFakeTool(t, `#!/bin/sh
printf '%s\n' "$@" > "$FAKE_LOG.args"
printf '%s' "$PGPASSWORD" > "$FAKE_LOG.pass"
printf '%s' "$PGUSER" > "$FAKE_LOG.user"
printf '%s' "$PGDATABASE" > "$FAKE_LOG.db"
printf '%s' "$PGSSLMODE" > "$FAKE_LOG.sslmode"
for a in "$@"; do
  case "$a" in
    --file=*) printf 'PGDUMPDATA' > "${a#--file=}" ;;
  esac
done
`)
	dbURL := "postgres://mpuser:sup3r-s3cret@localhost:5433/mpdb?sslmode=disable"
	outPath := filepath.Join(dir, "postgres.dump")
	if err := DumpPostgres(context.Background(), dbURL, outPath, fake); err != nil {
		t.Fatalf("dump: %v", err)
	}
	args, _ := os.ReadFile(logPrefix + ".args")
	if strings.Contains(string(args), "sup3r-s3cret") || strings.Contains(string(args), dbURL) {
		t.Fatalf("secret appears in pg_dump argv: %s", args)
	}
	if !strings.Contains(string(args), "--format=custom") {
		t.Fatalf("pg_dump args = %s", args)
	}
	pass, _ := os.ReadFile(logPrefix + ".pass")
	if string(pass) != "sup3r-s3cret" {
		t.Fatalf("PGPASSWORD not passed via env")
	}
	user, _ := os.ReadFile(logPrefix + ".user")
	db, _ := os.ReadFile(logPrefix + ".db")
	ssl, _ := os.ReadFile(logPrefix + ".sslmode")
	if string(user) != "mpuser" || string(db) != "mpdb" || string(ssl) != "disable" {
		t.Fatalf("env mapping user=%q db=%q ssl=%q", user, db, ssl)
	}
	if got, err := os.ReadFile(outPath); err != nil || string(got) != "PGDUMPDATA" {
		t.Fatalf("dump output = %q, %v", got, err)
	}

	if err := RestorePostgres(context.Background(), "postgresql://mpuser:sup3r-s3cret@localhost:5433/targetdb", outPath, fake); err != nil {
		t.Fatalf("restore: %v", err)
	}
	args, _ = os.ReadFile(logPrefix + ".args")
	if strings.Contains(string(args), "sup3r-s3cret") || !strings.Contains(string(args), "--clean") || !strings.Contains(string(args), "--dbname=targetdb") {
		t.Fatalf("pg_restore args = %s", args)
	}
	db, _ = os.ReadFile(logPrefix + ".db")
	if string(db) != "targetdb" {
		t.Fatalf("restore PGDATABASE = %q", db)
	}
}

func TestPostgresToolFailureRedactsSecrets(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("requires POSIX shell")
	}
	secret := "very-s3cret-password"
	fake := writeFakeTool(t, `#!/bin/sh
echo "connection failed for postgres://u:very-s3cret-password@h/db password=very-s3cret-password" >&2
exit 1
`)
	dbURL := "postgres://u:" + secret + "@localhost:5432/mpdb"
	err := DumpPostgres(context.Background(), dbURL, filepath.Join(t.TempDir(), "out.dump"), fake)
	if err == nil {
		t.Fatal("expected dump failure")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), dbURL) {
		t.Fatalf("secret leaked in error: %v", err)
	}
	if !strings.Contains(err.Error(), "redacted") {
		t.Fatalf("error should include redacted stderr context: %v", err)
	}
	err = DumpPostgres(context.Background(), "postgres://u:"+secret+"@localhost:5432/mpdb", filepath.Join(t.TempDir(), "a.dump"), filepath.Join(t.TempDir(), "missing-pg-dump"))
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("missing binary err = %v", err)
	}
	err = RestorePostgres(context.Background(), "postgres://u:"+secret+"@localhost:5432/mpdb", filepath.Join(t.TempDir(), "a.dump"), filepath.Join(t.TempDir(), "missing-pg-restore"))
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("missing pg_restore err = %v", err)
	}
	if _, perr := ParseDatabaseURL("postgres://u:" + secret + "@[bad"); perr == nil || strings.Contains(perr.Error(), secret) {
		t.Fatalf("parse err = %v", perr)
	}
	if _, perr := ParseDatabaseURL(""); perr == nil {
		t.Fatal("expected empty url error")
	}
}

func TestRestorePostgresFailureRedactsSecretsAndPreservesDump(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("requires POSIX shell")
	}
	secret := "restore-s3cret-password"
	fake := writeFakeTool(t, `#!/bin/sh
echo "restore failed for postgres://u:restore-s3cret-password@h/db password=restore-s3cret-password" >&2
exit 1
`)
	dir := t.TempDir()
	dumpPath := filepath.Join(dir, "postgres.dump")
	original := []byte("PGDMP-original-dump-bytes")
	if err := os.WriteFile(dumpPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	dbURL := "postgres://u:" + secret + "@localhost:5432/mpdb"
	err := RestorePostgres(context.Background(), dbURL, dumpPath, fake)
	if err == nil {
		t.Fatal("expected restore failure")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), dbURL) {
		t.Fatalf("secret leaked in restore error: %v", err)
	}
	if !strings.Contains(err.Error(), "redacted") {
		t.Fatalf("restore error should include redacted stderr context: %v", err)
	}
	got, rerr := os.ReadFile(dumpPath)
	if rerr != nil || !bytes.Equal(got, original) {
		t.Fatalf("dump mutated after failed restore: %q err=%v", got, rerr)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "postgres.dump" {
		t.Fatalf("failed restore left artifacts: %v", entries)
	}
}

func splitEncryptedFrames(t *testing.T, encrypted []byte) (header []byte, frames [][]byte) {
	t.Helper()
	headerLen := len(EncryptedMagic) + archiveIDSize
	if len(encrypted) < headerLen {
		t.Fatalf("encrypted stream too short: %d", len(encrypted))
	}
	header = append([]byte(nil), encrypted[:headerLen]...)
	rest := encrypted[headerLen:]
	for len(rest) > 0 {
		if len(rest) < 4 {
			t.Fatalf("truncated frame header")
		}
		n := int(binary.BigEndian.Uint32(rest[:4]))
		if n <= 0 || 4+n > len(rest) {
			t.Fatalf("invalid frame length %d remaining=%d", n, len(rest))
		}
		frames = append(frames, append([]byte(nil), rest[:4+n]...))
		rest = rest[4+n:]
	}
	return header, frames
}

func TestSealStreamGivesUniqueArchiveIDsAndBindsChunksToArchive(t *testing.T) {
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	plainA := bytes.Repeat([]byte("A"), chunkSize+123)
	plainB := bytes.Repeat([]byte("B"), chunkSize+123)

	var encA, encB bytes.Buffer
	if err := SealStream(&encA, bytes.NewReader(plainA), key); err != nil {
		t.Fatal(err)
	}
	if err := SealStream(&encB, bytes.NewReader(plainB), key); err != nil {
		t.Fatal(err)
	}
	headerA, framesA := splitEncryptedFrames(t, encA.Bytes())
	headerB, framesB := splitEncryptedFrames(t, encB.Bytes())
	if bytes.Equal(headerA, headerB) {
		t.Fatal("two encrypted archives reused the same archive ID header")
	}
	if len(framesA) != 2 || len(framesB) != 2 {
		t.Fatalf("expected 2 chunks per archive, got %d and %d", len(framesA), len(framesB))
	}
	if len(framesA[0]) != len(framesB[0]) {
		t.Fatalf("test fixture frame lengths differ: %d vs %d", len(framesA[0]), len(framesB[0]))
	}

	// Splice a valid chunk from archive B into archive A at the same index.
	// Even with the same key, index and final marker, AAD archive binding must
	// reject it.
	spliced := make([]byte, 0, len(encA.Bytes()))
	spliced = append(spliced, headerA...)
	spliced = append(spliced, framesB[0]...)
	spliced = append(spliced, framesA[1]...)

	var out bytes.Buffer
	if err := DecryptStream(&out, bytes.NewReader(spliced), key); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("cross-archive chunk swap err = %v, want ErrDecrypt", err)
	}
	if out.Len() != 0 {
		t.Fatalf("cross-archive swap wrote %d plaintext bytes before failing", out.Len())
	}
}
