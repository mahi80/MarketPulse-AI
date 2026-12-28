package fills

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConcurrentTradebookImportsPersistDistinctRecords(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tradebooks")
	now := time.Date(2026, 4, 27, 16, 0, 0, 0, time.UTC)
	svcs := []*Service{New(dir, "api"), New(dir, "api")}
	for _, svc := range svcs {
		svc.now = fixedClock(now)
	}

	start := make(chan struct{})
	results := make([]Import, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range svcs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = svcs[i].ImportCSVWithActor(strings.NewReader(zerodhaCSV), "zerodha", "tradebook.csv", "desk")
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: %v", i, err)
		}
	}
	if results[0].ImportID == results[1].ImportID {
		t.Fatalf("concurrent writers collided on import id %q", results[0].ImportID)
	}
	for _, res := range results {
		reloaded, err := svcs[0].Import(res.ImportID)
		if err != nil {
			t.Fatalf("reload %s: %v", res.ImportID, err)
		}
		if reloaded.ImportID != res.ImportID || len(reloaded.Fills) != 3 || reloaded.Actor != "desk" {
			t.Fatalf("persisted import %s = %+v", res.ImportID, reloaded)
		}
	}
	list, err := svcs[0].Imports()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("imports = %+v, want 2 persisted records", list)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("tradebook dir entries = %v, want 2 records with no temp leftovers", entries)
	}
}
