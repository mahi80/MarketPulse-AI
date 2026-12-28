package bars

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func readAllFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = string(raw)
	}
	return out
}

func TestImportDiskFullDuringMetadataSyncRollsBackCSV(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	initial := "ts,open,high,low,close,volume\n100,10,11,9,10,100\n"
	if _, err := s.ImportCSVWithMeta("RELIANCE", strings.NewReader(initial), MetaInput{Source: "initial"}); err != nil {
		t.Fatal(err)
	}
	before := readAllFiles(t, dir)

	injected := false
	s.syncFileHook = func(f *os.File) error {
		if !injected && strings.Contains(filepath.Base(f.Name()), ".meta.") {
			injected = true
			return syscall.ENOSPC
		}
		return f.Sync()
	}
	_, err := s.ImportCSVWithMeta("RELIANCE",
		strings.NewReader("ts,open,high,low,close,volume\n200,20,22,18,21,200\n"), MetaInput{Source: "update"})
	if err == nil || !strings.Contains(err.Error(), "metadata") || !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("disk-full import err = %v, want wrapped ENOSPC metadata failure", err)
	}
	after := readAllFiles(t, dir)
	if len(after) != len(before) {
		t.Fatalf("files after failed import = %v, want %v", after, before)
	}
	for name, want := range before {
		if after[name] != want {
			t.Fatalf("%s changed on disk-full failure:\n got %q\nwant %q", name, after[name], want)
		}
	}
}

func TestImportMetadataPublicationFailureRestoresPreImage(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	initial := "ts,open,high,low,close,volume\n100,10,11,9,10,100\n"
	if _, err := s.ImportCSVWithMeta("RELIANCE", strings.NewReader(initial), MetaInput{Source: "initial"}); err != nil {
		t.Fatal(err)
	}
	before := readAllFiles(t, dir)

	injected := false
	s.renameFileHook = func(oldpath, newpath string) error {
		if !injected && strings.HasSuffix(newpath, ".meta.json") {
			injected = true
			return syscall.EACCES
		}
		return os.Rename(oldpath, newpath)
	}
	_, err := s.ImportCSVWithMeta("RELIANCE",
		strings.NewReader("ts,open,high,low,close,volume\n200,20,22,18,21,200\n"), MetaInput{Source: "update"})
	if err == nil || !strings.Contains(err.Error(), "install metadata") || !errors.Is(err, syscall.EACCES) {
		t.Fatalf("metadata publish err = %v, want wrapped EACCES install metadata failure", err)
	}
	after := readAllFiles(t, dir)
	if len(after) != len(before) {
		t.Fatalf("files after failed publish = %v, want %v", after, before)
	}
	for name, want := range before {
		if after[name] != want {
			t.Fatalf("%s changed after metadata publish failure:\n got %q\nwant %q", name, after[name], want)
		}
	}
}

func TestImportRollbackFailureReportsAndPreservesOperatorVisibleState(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	initial := "ts,open,high,low,close,volume\n100,10,11,9,10,100\n"
	if _, err := s.ImportCSVWithMeta("RELIANCE", strings.NewReader(initial), MetaInput{Source: "initial"}); err != nil {
		t.Fatal(err)
	}
	before := readAllFiles(t, dir)

	failedMeta := false
	s.renameFileHook = func(oldpath, newpath string) error {
		if strings.HasSuffix(newpath, ".meta.json") {
			failedMeta = true
			return syscall.EIO
		}
		if failedMeta && strings.HasSuffix(newpath, ".csv") {
			return syscall.EIO
		}
		return os.Rename(oldpath, newpath)
	}
	_, err := s.ImportCSVWithMeta("RELIANCE",
		strings.NewReader("ts,open,high,low,close,volume\n200,20,22,18,21,200\n"), MetaInput{Source: "update"})
	if err == nil || !strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("rollback failure err = %v, want explicit rollback failure", err)
	}
	after := readAllFiles(t, dir)
	for name := range after {
		if strings.HasSuffix(name, ".tmp") {
			t.Fatalf("temp file left after rollback failure: %s", name)
		}
	}
	// A rollback failure cannot be hidden: the new CSV remains installed while
	// the old metadata file remains, and the caller receives an explicit error.
	if !strings.Contains(after["RELIANCE.csv"], "\n200,") {
		t.Fatalf("expected new CSV to remain visible after rollback failure: %q", after["RELIANCE.csv"])
	}
	if after["RELIANCE.meta.json"] != before["RELIANCE.meta.json"] {
		t.Fatalf("metadata changed unexpectedly: %q", after["RELIANCE.meta.json"])
	}
}
