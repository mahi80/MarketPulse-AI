package ingest

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
)

func acceptedRequest() (Request, Manifest) {
	man := baseUDiffManifest()
	body := udiffHeader +
		"2026-04-27,RELIANCE,EQ,2850.00,2900.00,2840.00,2890.50,5000000,Reliance Industries\n" +
		"2026-04-27,TCS,EQ,3800,3850,3790,3820,200000,Tata Consultancy Services\n"
	return Request{Manifest: mustJSONForTest(man), Files: map[string][]byte{man.Files[0].Path: []byte(body)}}, man
}

func mustJSONForTest(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}

func journalFiles(t *testing.T, svc *Service) []string {
	t.Helper()
	entries, err := os.ReadDir(svc.journalDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, filepath.Join(svc.journalDir(), e.Name()))
		}
	}
	return out
}

func loadJournal(t *testing.T, path string) Journal {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var j Journal
	if err := json.Unmarshal(raw, &j); err != nil {
		t.Fatal(err)
	}
	return j
}

func TestRunWritesCommittedJournal(t *testing.T) {
	svc, _, auditBuf := newFixture(t, nil)
	req, _ := acceptedRequest()
	if _, err := svc.Run(req); err != nil {
		t.Fatalf("run: %v", err)
	}
	files := journalFiles(t, svc)
	if len(files) != 1 {
		t.Fatalf("journal files = %v", files)
	}
	j := loadJournal(t, files[0])
	if j.State != JournalCommitted || j.ReceiptID == "" || j.TxID == "" || len(j.Symbols) != 2 {
		t.Fatalf("journal = %+v", j)
	}
	if !strings.Contains(auditBuf.String(), j.TxID) {
		t.Fatalf("audit event missing tx id %s: %s", j.TxID, auditBuf.String())
	}
	if err := svc.Recover(); err != nil {
		t.Fatalf("recover committed: %v", err)
	}
	if got := loadJournal(t, files[0]); got.State != JournalCommitted {
		t.Fatalf("committed journal changed to %s", got.State)
	}
}

func TestRecoverRollsBackIncompleteApplyIdempotently(t *testing.T) {
	svc, store, _ := newFixture(t, nil)
	dir := svc.dataDir
	// Seed an original bar series.
	if _, err := store.ImportCSVWithMeta("RELIANCE", strings.NewReader("ts,open,high,low,close,volume\n1714262400,100,101,99,100.5,1000\n"), bars.MetaInput{}); err != nil {
		t.Fatal(err)
	}
	snaps, err := store.SnapshotSymbols([]string{"RELIANCE", "TCS"})
	if err != nil {
		t.Fatal(err)
	}
	txID := "tx-20260428T130000Z-a1b2c3d4"
	j := &Journal{
		TxID: txID, State: JournalApplying, Actor: "api",
		UpdatedAt: time.Date(2026, 4, 28, 13, 0, 0, 0, time.UTC),
		Symbols:   snaps, ReceiptID: "ing-20260428T130000Z-deadbeef",
	}
	if err := svc.writeJournal(j); err != nil {
		t.Fatal(err)
	}
	// Simulate partial apply: modify CSV and meta directly and leave a receipt.
	orig, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.csv"))
	if err := os.WriteFile(filepath.Join(dir, "bars", "RELIANCE.csv"), []byte("corrupted partial\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bars", "TCS.csv"), []byte("partial tcs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bars", "TCS.meta.json"), []byte(`{"torn":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(svc.receiptDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	receiptPath := filepath.Join(svc.receiptDir(), j.ReceiptID+".json")
	if err := os.WriteFile(receiptPath, []byte(`{"partial":true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Simulate restart with a fresh service instance over the same data dir.
	restarted := New(bars.New(filepath.Join(dir, "bars")), marketcal.New(nil), nil, dir)
	if err := restarted.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.csv"))
	if string(got) != string(orig) {
		t.Fatalf("CSV not restored: got %q want %q", got, orig)
	}
	if _, err := os.Stat(filepath.Join(dir, "bars", "TCS.csv")); !os.IsNotExist(err) {
		t.Fatalf("TCS.csv should be removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bars", "TCS.meta.json")); !os.IsNotExist(err) {
		t.Fatalf("TCS.meta.json should be removed: %v", err)
	}
	if _, err := os.Stat(receiptPath); !os.IsNotExist(err) {
		t.Fatalf("incomplete receipt should be removed: %v", err)
	}
	if jr := loadJournal(t, svc.journalPath(txID)); jr.State != JournalRolledBack {
		t.Fatalf("journal state = %s, want ROLLED_BACK", jr.State)
	}
	// Second recovery is a safe no-op.
	if err := restarted.Recover(); err != nil {
		t.Fatalf("second recover: %v", err)
	}
	got2, _ := os.ReadFile(filepath.Join(dir, "bars", "RELIANCE.csv"))
	if string(got2) != string(orig) {
		t.Fatalf("idempotency broken: %q", got2)
	}
}

func TestRecoverCorruptAndInvalidJournalsFailClosed(t *testing.T) {
	svc, _, _ := newFixture(t, nil)
	if err := os.MkdirAll(svc.journalDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(svc.journalDir(), "tx-20260428T130000Z-aaaaaaaa.json")
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := svc.Recover(); !errors.Is(err, ErrStore) || !strings.Contains(err.Error(), "corrupt journal") {
		t.Fatalf("corrupt journal err = %v", err)
	}
	_ = os.Remove(bad)
	// Invalid snapshot symbol in an incomplete journal must leave RECOVERY_REQUIRED.
	txID := "tx-20260428T130001Z-bbbbbbbb"
	j := &Journal{TxID: txID, State: JournalPrepared, Symbols: []bars.Snapshot{{Symbol: "BAD/SYM"}}}
	if err := svc.writeJournal(j); err != nil {
		t.Fatal(err)
	}
	if err := svc.Recover(); !errors.Is(err, ErrStore) || !strings.Contains(err.Error(), "invalid snapshot symbol") {
		t.Fatalf("bad symbol recover err = %v", err)
	}
	if got := loadJournal(t, svc.journalPath(txID)); got.State != JournalRecoveryRequired {
		t.Fatalf("journal state = %s, want RECOVERY_REQUIRED", got.State)
	}
}

type alwaysFailWriter struct{}

func (alwaysFailWriter) Write([]byte) (int, error) { return 0, errors.New("audit disk full") }

func TestRunRollsBackWhenRequiredAuditFails(t *testing.T) {
	svc, store, _ := newFixture(t, nil)
	svc.audit = audit.New(alwaysFailWriter{})
	req, _ := acceptedRequest()
	if _, err := svc.Run(req); err == nil || !strings.Contains(err.Error(), "audit append") {
		t.Fatalf("run err = %v, want audit failure", err)
	}
	list, err := store.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("bars after audit rollback = %+v err=%v", list, err)
	}
	if _, err := os.Stat(svc.receiptDir()); !os.IsNotExist(err) {
		entries, _ := os.ReadDir(svc.receiptDir())
		if len(entries) != 0 {
			t.Fatalf("receipts left after rollback: %v", entries)
		}
	}
	files := journalFiles(t, svc)
	if len(files) != 1 {
		t.Fatalf("journal files = %v", files)
	}
	if j := loadJournal(t, files[0]); j.State != JournalRolledBack {
		t.Fatalf("journal state = %s, want ROLLED_BACK", j.State)
	}
}

func TestRunJournalWriteFailureAbortsBeforeBarsAndRecovers(t *testing.T) {
	svc, store, _ := newFixture(t, nil)
	svc.journalWriteHook = func(j Journal) error {
		if j.State == JournalApplying {
			return errors.New("disk full during journal")
		}
		return nil
	}
	req, _ := acceptedRequest()
	if _, err := svc.Run(req); err == nil || !strings.Contains(err.Error(), "journal applying") {
		t.Fatalf("run err = %v", err)
	}
	list, _ := store.List()
	if len(list) != 0 {
		t.Fatalf("bars written despite journal failure: %+v", list)
	}
	files := journalFiles(t, svc)
	if len(files) != 1 {
		t.Fatalf("journal files = %v", files)
	}
	if j := loadJournal(t, files[0]); j.State != JournalPrepared {
		t.Fatalf("journal state = %s, want PREPARED", j.State)
	}
	svc.journalWriteHook = nil
	if err := svc.Recover(); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if j := loadJournal(t, files[0]); j.State != JournalRolledBack {
		t.Fatalf("journal state after recovery = %s", j.State)
	}
}
