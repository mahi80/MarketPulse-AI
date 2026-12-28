package atomicfile

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWriteExclusivePublishesOnceAndRemovesTemp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "entry.json")
	ok, err := WriteExclusive(path, []byte("first"))
	if err != nil || !ok {
		t.Fatalf("first write ok=%v err=%v", ok, err)
	}
	ok, err = WriteExclusive(path, []byte("second"))
	if err != nil || ok {
		t.Fatalf("second write ok=%v err=%v", ok, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "first" {
		t.Fatalf("content=%q err=%v", got, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "entry.json" {
		t.Fatalf("temp files leaked: %v", entries)
	}
}

func TestWriteExclusiveConcurrentSingleWinner(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "entry.json")
	var wg sync.WaitGroup
	results := make(chan bool, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ok, err := WriteExclusive(path, []byte(strings.Repeat("x", 1024)+string(rune('a'+i%26))))
			if err != nil {
				t.Errorf("concurrent write: %v", err)
				return
			}
			results <- ok
		}(i)
	}
	wg.Wait()
	close(results)
	wins := 0
	for ok := range results {
		if ok {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("winners=%d, want 1", wins)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temp files leaked after concurrent writes: %v", entries)
	}
	got, err := os.ReadFile(path)
	if err != nil || len(got) != 1025 {
		t.Fatalf("published content len=%d err=%v", len(got), err)
	}
}

func TestWriteExclusiveMissingDirectoryFailsWithoutPartialFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	if ok, err := WriteExclusive(filepath.Join(dir, "entry.json"), []byte("x")); err == nil || ok {
		t.Fatalf("expected failure, ok=%v err=%v", ok, err)
	}
}

func TestCleanupStaleTempsAgeOwnershipAndRegularOnly(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	old := time.Now().Add(-48 * time.Hour)
	stale := filepath.Join(dir, ".entry.json.123456.tmp")
	fresh := filepath.Join(dir, ".entry.json.999999.tmp")
	normal := filepath.Join(dir, "entry.json")
	for _, p := range []string{stale, fresh, normal} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	// Symlink with a stale-looking name must be left untouched when the
	// platform allows creating symlinks.
	link := filepath.Join(dir, ".entry.json.777777.tmp")
	linkCreated := false
	if err := os.Symlink(normal, link); err != nil {
		t.Logf("symlink unavailable: %v", err)
	} else {
		linkCreated = true
	}
	removed, err := CleanupStaleTemps(dir, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed=%d, want 1", removed)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale temp still exists: %v", err)
	}
	for _, p := range []string{fresh, normal} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s removed unexpectedly: %v", p, err)
		}
	}
	if linkCreated {
		if _, err := os.Lstat(link); err != nil {
			t.Fatalf("symlink was removed or missing: %v", err)
		}
	}
}

func TestCleanupStaleTempsMissingDirectoryIsNoop(t *testing.T) {
	n, err := CleanupStaleTemps(filepath.Join(t.TempDir(), "absent"), time.Hour, time.Now())
	if err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}

func TestIsTempNameCoversStoreTempPatterns(t *testing.T) {
	temps := []string{
		".entry.json.123456.tmp",
		"RELIANCE.123456.tmp",
		"RELIANCE.meta.654321.tmp",
		"RELIANCE.csv.777.tmp",
		"RELIANCE.meta.json.888.tmp",
		".tx-20261229T120000Z-deadbeef.json.999.tmp",
	}
	for _, name := range temps {
		if !IsTempName(name) {
			t.Errorf("IsTempName(%q) = false, want true", name)
		}
	}
	notTemps := []string{
		"", "entry.json", "RELIANCE.csv", "RELIANCE.meta.json",
		"foo.tmp", "foo.bar.tmp", "foo.12a.tmp", "dir/foo.123.tmp",
		".write.lock", ".write.lock.marker", "foo.123.tmp.bak",
	}
	for _, name := range notTemps {
		if IsTempName(name) {
			t.Errorf("IsTempName(%q) = true, want false", name)
		}
	}
}

func TestCleanupStaleTempsRemovesLegacyStoreTemps(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	old := time.Now().Add(-48 * time.Hour)
	stale := []string{
		filepath.Join(dir, "RELIANCE.111111.tmp"),
		filepath.Join(dir, "RELIANCE.meta.222222.tmp"),
		filepath.Join(dir, "RELIANCE.meta.json.333333.tmp"),
		filepath.Join(dir, ".receipts.444444.tmp"),
	}
	fresh := filepath.Join(dir, "RELIANCE.555555.tmp")
	normal := []string{
		filepath.Join(dir, "RELIANCE.csv"),
		filepath.Join(dir, "RELIANCE.meta.json"),
		filepath.Join(dir, "foo.tmp"),
		filepath.Join(dir, ".hidden"),
	}
	for _, p := range append(append([]string{}, stale...), append([]string{fresh}, normal...)...) {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range stale {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := CleanupStaleTemps(dir, 24*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	if removed != len(stale) {
		t.Fatalf("removed=%d, want %d", removed, len(stale))
	}
	for _, p := range stale {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("stale temp %s still exists: %v", filepath.Base(p), err)
		}
	}
	for _, p := range append([]string{fresh}, normal...) {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s removed unexpectedly: %v", filepath.Base(p), err)
		}
	}
}

func TestWriteExclusiveDataUnchanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "entry.json")
	data := bytes.Repeat([]byte("payload"), 100)
	if ok, err := WriteExclusive(path, data); err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("content mismatch err=%v", err)
	}
}
