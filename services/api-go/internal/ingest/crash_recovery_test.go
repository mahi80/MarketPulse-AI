package ingest

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
)

const seedReliance = "ts,open,high,low,close,volume\n1714262400,100,101,99,100.5,1000\n"
const seedTCS = "ts,open,high,low,close,volume\n1714262400,200,201,199,200.5,2000\n"

// TestIngestProcessHelper is executed in a child test-binary process by the
// crash-recovery tests below. It exits abruptly to model SIGKILL/crash.
func TestIngestProcessHelper(t *testing.T) {
	mode := os.Getenv("MP_INGEST_HELPER_MODE")
	if mode == "" {
		return
	}
	dir := os.Getenv("MP_INGEST_HELPER_DIR")
	store := bars.New(filepath.Join(dir, "bars"))
	svc := New(store, marketcal.New(nil), nil, dir)
	switch mode {
	case "apply-crash":
		svc.afterSymbolApplyHook = func(symbol string) {
			if symbol == "RELIANCE" {
				os.Exit(17)
			}
		}
		req, _ := acceptedRequest()
		_, _ = svc.Run(req)
		os.Exit(0)
	case "meta-crash":
		const txID = "tx-20260428T130001Z-deadbeef"
		const receiptID = "ing-20260428T130001Z-deadbeef"
		snaps, err := store.SnapshotSymbols([]string{"RELIANCE"})
		if err != nil {
			os.Exit(2)
		}
		j := &Journal{
			TxID: txID, State: JournalApplying, Actor: "helper",
			UpdatedAt: time.Date(2026, 4, 28, 13, 0, 0, 0, time.UTC),
			Symbols:   snaps, ReceiptID: receiptID,
		}
		if err := svc.writeJournal(j); err != nil {
			os.Exit(3)
		}
		// CSV is replaced and metadata publication is interrupted mid-file.
		if err := os.WriteFile(filepath.Join(dir, "bars", "RELIANCE.csv"),
			[]byte("ts,open,high,low,close,volume\n999,1,2,0,1,10\n"), 0o644); err != nil {
			os.Exit(4)
		}
		if err := os.WriteFile(filepath.Join(dir, "bars", "RELIANCE.meta.json"),
			[]byte(`{"symbol":"RELIANCE","source":"torn`), 0o644); err != nil {
			os.Exit(5)
		}
		if err := os.MkdirAll(svc.receiptDir(), 0o755); err != nil {
			os.Exit(6)
		}
		if err := os.WriteFile(filepath.Join(svc.receiptDir(), receiptID+".json"),
			[]byte(`{"partial":true}`), 0o644); err != nil {
			os.Exit(7)
		}
		os.Exit(18)
	default:
		os.Exit(2)
	}
}

func runCrashHelper(t *testing.T, mode, dir string, wantCode int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestIngestProcessHelper$")
	cmd.Env = append(os.Environ(), "MP_INGEST_HELPER_MODE="+mode, "MP_INGEST_HELPER_DIR="+dir)
	err := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != wantCode {
		t.Fatalf("helper %s err=%v exit=%v, want exit code %d", mode, err, exitErr, wantCode)
	}
}

func seedOriginalBars(t *testing.T, dir string, symbols map[string]string) {
	t.Helper()
	store := bars.New(filepath.Join(dir, "bars"))
	for sym, csv := range symbols {
		if _, err := store.ImportCSVWithMeta(sym, strings.NewReader(csv), bars.MetaInput{Source: "seed"}); err != nil {
			t.Fatalf("seed %s: %v", sym, err)
		}
	}
}

func TestSubprocessTerminationDuringMultiSymbolIngestionRecovers(t *testing.T) {
	dir := t.TempDir()
	seedOriginalBars(t, dir, map[string]string{"RELIANCE": seedReliance, "TCS": seedTCS})
	origRELIANCE, err := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.csv"))
	if err != nil {
		t.Fatal(err)
	}
	origTCS, err := os.ReadFile(filepath.Join(dir, "bars", "TCS.csv"))
	if err != nil {
		t.Fatal(err)
	}
	origMeta, err := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.meta.json"))
	if err != nil {
		t.Fatal(err)
	}

	runCrashHelper(t, "apply-crash", dir, 17)

	// Persistent post-crash state: first symbol was rewritten, journal is APPLYING.
	partial, err := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if string(partial) == string(origRELIANCE) {
		t.Fatal("helper did not apply the first symbol before crashing")
	}
	files := journalFiles(t, New(bars.New(filepath.Join(dir, "bars")), marketcal.New(nil), nil, dir))
	if len(files) != 1 {
		t.Fatalf("journal files after crash = %v", files)
	}
	j := loadJournal(t, files[0])
	if j.State != JournalApplying || len(j.Symbols) != 2 {
		t.Fatalf("journal after crash = %+v", j)
	}
	if _, err := os.Stat(New(bars.New(filepath.Join(dir, "bars")), nil, nil, dir).receiptDir()); !os.IsNotExist(err) {
		entries, _ := os.ReadDir(New(bars.New(filepath.Join(dir, "bars")), nil, nil, dir).receiptDir())
		if len(entries) != 0 {
			t.Fatalf("receipts after mid-apply crash = %v", entries)
		}
	}

	// A fresh service process recovers the exact pre-images.
	restarted := New(bars.New(filepath.Join(dir, "bars")), marketcal.New(nil), nil, dir)
	if err := restarted.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	gotRELIANCE, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.csv"))
	gotTCS, _ := os.ReadFile(filepath.Join(dir, "bars", "TCS.csv"))
	gotMeta, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.meta.json"))
	if string(gotRELIANCE) != string(origRELIANCE) || string(gotTCS) != string(origTCS) || string(gotMeta) != string(origMeta) {
		t.Fatalf("recovery did not restore exact pre-images\nRELIANCE=%q\nTCS=%q\nmeta=%q", gotRELIANCE, gotTCS, gotMeta)
	}
	if jr := loadJournal(t, files[0]); jr.State != JournalRolledBack {
		t.Fatalf("journal state = %s, want ROLLED_BACK", jr.State)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "bars"))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temp file left after recovery: %s", e.Name())
		}
	}
}

func TestSubprocessTerminationDuringMetadataPublicationRecovers(t *testing.T) {
	dir := t.TempDir()
	seedOriginalBars(t, dir, map[string]string{"RELIANCE": seedReliance})
	origCSV, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.csv"))
	origMeta, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.meta.json"))

	runCrashHelper(t, "meta-crash", dir, 18)

	// Persistent post-crash state: torn metadata, replaced CSV and partial receipt.
	torn, err := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.meta.json"))
	if err != nil || string(torn) == string(origMeta) {
		t.Fatalf("expected torn metadata after crash, got %q err=%v", torn, err)
	}
	restarted := New(bars.New(filepath.Join(dir, "bars")), marketcal.New(nil), nil, dir)
	if err := restarted.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	gotCSV, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.csv"))
	gotMeta, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.meta.json"))
	if string(gotCSV) != string(origCSV) || string(gotMeta) != string(origMeta) {
		t.Fatalf("metadata recovery mismatch\nCSV=%q\nmeta=%q", gotCSV, gotMeta)
	}
	receiptEntries, _ := os.ReadDir(restarted.receiptDir())
	if len(receiptEntries) != 0 {
		t.Fatalf("partial receipt left after recovery: %v", receiptEntries)
	}
	j := loadJournal(t, filepath.Join(restarted.journalDir(), "tx-20260428T130001Z-deadbeef.json"))
	if j.State != JournalRolledBack {
		t.Fatalf("journal state = %s, want ROLLED_BACK", j.State)
	}
}

func TestConcurrentDirectBarImportAndIngestionStayConsistent(t *testing.T) {
	for iteration := 0; iteration < 5; iteration++ {
		dir := t.TempDir()
		store := bars.New(filepath.Join(dir, "bars"))
		svc := New(store, marketcal.New(nil), nil, dir)
		req, _ := acceptedRequest()

		start := make(chan struct{})
		var wg sync.WaitGroup
		var ingestErr, importErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, ingestErr = svc.Run(req)
		}()
		go func() {
			defer wg.Done()
			<-start
			// Distinct timestamp so both writes must survive regardless of order.
			_, importErr = store.ImportCSVWithMeta("RELIANCE",
				strings.NewReader("ts,open,high,low,close,volume\n1714262400,100,101,99,100.5,1000\n"),
				bars.MetaInput{Source: "direct"})
		}()
		close(start)
		wg.Wait()
		if ingestErr != nil {
			t.Fatalf("iteration %d ingest: %v", iteration, ingestErr)
		}
		if importErr != nil {
			t.Fatalf("iteration %d direct import: %v", iteration, importErr)
		}
		reliance, err := store.Load("RELIANCE")
		if err != nil || len(reliance) != 2 {
			t.Fatalf("iteration %d RELIANCE bars = %+v err=%v, want both writes preserved", iteration, reliance, err)
		}
		tcs, err := store.Load("TCS")
		if err != nil || len(tcs) != 1 {
			t.Fatalf("iteration %d TCS bars = %+v err=%v", iteration, tcs, err)
		}
		receipts, err := svc.Receipts()
		if err != nil || len(receipts) != 1 {
			t.Fatalf("iteration %d receipts = %+v err=%v", iteration, receipts, err)
		}
		files := journalFiles(t, svc)
		if len(files) != 1 || loadJournal(t, files[0]).State != JournalCommitted {
			t.Fatalf("iteration %d journals = %v", iteration, files)
		}
		entries, _ := os.ReadDir(filepath.Join(dir, "bars"))
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tmp") {
				t.Fatalf("iteration %d temp file left: %s", iteration, e.Name())
			}
		}
	}
}

func TestRunRollbackFailureLeavesRecoveryRequiredJournal(t *testing.T) {
	svc, store, _ := newFixture(t, nil)
	dir := svc.dataDir
	if _, err := store.ImportCSVWithMeta("RELIANCE", strings.NewReader(seedReliance+"200,101,102,100,101.5,500\n"), bars.MetaInput{Source: "seed"}); err != nil {
		t.Fatal(err)
	}
	origCSV, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.csv"))
	origMeta, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.meta.json"))

	sabotaged := false
	svc.journalWriteHook = func(j Journal) error {
		if j.State == JournalCommitted && !sabotaged {
			sabotaged = true
			target := filepath.Join(dir, "bars", "RELIANCE.csv")
			if err := os.Remove(target); err != nil {
				return err
			}
			// A directory at the target makes snapshot restoration fail (EISDIR).
			if err := os.Mkdir(target, 0o755); err != nil {
				return err
			}
			return errors.New("disk full during journal commit")
		}
		return nil
	}
	req, _ := acceptedRequest()
	_, err := svc.Run(req)
	if err == nil || !strings.Contains(err.Error(), "rollback also failed") {
		t.Fatalf("run err = %v, want explicit rollback failure", err)
	}
	files := journalFiles(t, svc)
	if len(files) != 1 {
		t.Fatalf("journal files = %v", files)
	}
	j := loadJournal(t, files[0])
	if j.State != JournalRecoveryRequired || !strings.Contains(j.Error, "rollback failed") {
		t.Fatalf("journal = %+v, want RECOVERY_REQUIRED with rollback error", j)
	}
	receiptEntries, _ := os.ReadDir(svc.receiptDir())
	for _, e := range receiptEntries {
		t.Fatalf("receipt left after failed rollback: %s", e.Name())
	}
	if info, err := os.Stat(filepath.Join(dir, "bars", "RELIANCE.csv")); err != nil || !info.IsDir() {
		t.Fatalf("sabotaged persistent state should remain visible for operator: info=%v err=%v", info, err)
	}
	// Operator repairs the obstruction; recovery then completes and restores pre-images.
	if err := os.Remove(filepath.Join(dir, "bars", "RELIANCE.csv")); err != nil {
		t.Fatal(err)
	}
	svc.journalWriteHook = nil
	if err := svc.Recover(); err != nil {
		t.Fatalf("recover after repair: %v", err)
	}
	gotCSV, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.csv"))
	gotMeta, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.meta.json"))
	if string(gotCSV) != string(origCSV) || string(gotMeta) != string(origMeta) {
		t.Fatalf("recovery after repair mismatch\nCSV=%q\nmeta=%q", gotCSV, gotMeta)
	}
	if jr := loadJournal(t, files[0]); jr.State != JournalRolledBack {
		t.Fatalf("journal state after repaired recovery = %s", jr.State)
	}
}
