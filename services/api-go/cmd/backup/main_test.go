package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/backup"
)

func captureOutput(t *testing.T, fn func() int) (int, string) {
	t.Helper()
	old := os.Stdout
	oldErr := os.Stderr
	rOut, wOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	rErr, wErr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = wOut, wErr
	code := fn()
	_ = wOut.Close()
	_ = wErr.Close()
	os.Stdout, os.Stderr = old, oldErr
	var out, errBuf bytes.Buffer
	_, _ = out.ReadFrom(rOut)
	_, _ = errBuf.ReadFrom(rErr)
	_ = rOut.Close()
	_ = rErr.Close()
	return code, out.String() + errBuf.String()
}

func TestCLIIncludePostgresFailsClosedWithoutDatabaseURL(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "backup.tar.gz")
	t.Setenv("TEST_EMPTY_DB_URL", "")
	code, output := captureOutput(t, func() int {
		return runCreate([]string{"-data", dataDir, "-out", out, "-include-postgres", "-pg-url-env", "TEST_EMPTY_DB_URL"})
	})
	if code == 0 {
		t.Fatal("expected failure when database URL env is empty")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("output archive should not exist on failure: %v", err)
	}
	if !bytes.Contains([]byte(output), []byte("missing database backup")) {
		t.Fatalf("unexpected output: %s", output)
	}
}

func TestCLIEncryptedArchiveWrongKeyAndRestore(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "state.json"), []byte(`{"ok":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	key, err := backup.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := backup.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "key")
	wrongPath := filepath.Join(dir, "wrong-key")
	if err := os.WriteFile(keyPath, key, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wrongPath, wrong, 0o600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "backup.tar.gz")
	if code, output := captureOutput(t, func() int {
		return runCreate([]string{"-data", dataDir, "-out", archive, "-key-file", keyPath})
	}); code != 0 {
		t.Fatalf("create failed: %s", output)
	}
	if code, _ := captureOutput(t, func() int {
		return runVerify([]string{"-in", archive, "-key-file", keyPath})
	}); code != 0 {
		t.Fatal("verify with correct key failed")
	}
	if code, output := captureOutput(t, func() int {
		return runVerify([]string{"-in", archive, "-key-file", wrongPath})
	}); code == 0 || !bytes.Contains([]byte(output), []byte("decrypt failed")) {
		t.Fatalf("verify with wrong key: code=%d output=%s", code, output)
	}
	dest := filepath.Join(dir, "restored-wrong")
	if code, _ := captureOutput(t, func() int {
		return runRestore([]string{"-in", archive, "-dest", dest, "-key-file", wrongPath})
	}); code == 0 {
		t.Fatal("restore with wrong key should fail")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("restore destination should not exist after wrong key: %v", err)
	}
	destOK := filepath.Join(dir, "restored")
	if code, output := captureOutput(t, func() int {
		return runRestore([]string{"-in", archive, "-dest", destOK, "-key-file", keyPath})
	}); code != 0 {
		t.Fatalf("restore failed: %s", output)
	}
	if got, err := os.ReadFile(filepath.Join(destOK, "data", "state.json")); err != nil || string(got) != `{"ok":true}` {
		t.Fatalf("restored state = %q, %v", got, err)
	}
}

func TestCLIRestorePostgresRequiresDump(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "backup.tar.gz")
	if code, output := captureOutput(t, func() int {
		return runCreate([]string{"-data", dataDir, "-out", archive})
	}); code != 0 {
		t.Fatalf("create failed: %s", output)
	}
	t.Setenv("TEST_TARGET_DB_URL", "postgres://u:p@localhost:5432/mp")
	dest := filepath.Join(dir, "restored")
	code, output := captureOutput(t, func() int {
		return runRestore([]string{"-in", archive, "-dest", dest, "-restore-postgres", "-pg-url-env", "TEST_TARGET_DB_URL"})
	})
	if code == 0 {
		t.Fatal("restore with -restore-postgres should fail when archive has no postgres.dump")
	}
	if !bytes.Contains([]byte(output), []byte("missing database backup")) {
		t.Fatalf("unexpected output: %s", output)
	}
}
