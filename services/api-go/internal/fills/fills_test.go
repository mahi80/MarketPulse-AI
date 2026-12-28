package fills

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func istTs(y int, mo time.Month, d, h, mi, s int) int64 {
	return time.Date(y, mo, d, h, mi, s, 0, ist).Unix()
}

const zerodhaCSV = `symbol,trade_type,quantity,price,trade_id,order_id,order_execution_time,exchange
RELIANCE,buy,10,2890.5,T1,O1,2026-04-27 09:20:05,NSE
RELIANCE,sell,10,2900.25,T2,O2,2026-04-27T15:25:00+05:30,NSE
RELIANCE,buy,10,2890.5,T1,O1,2026-04-27 09:20:05,NSE
CRUDEOIL,buy,5,6050,T3,O3,27-04-2026 23:25:00,MCX
`

func TestParseZerodhaStyleTradebook(t *testing.T) {
	got, rows, dupes, err := parseTradebook(strings.NewReader(zerodhaCSV))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if rows != 4 || dupes != 1 {
		t.Fatalf("rows=%d dupes=%d, want 4/1", rows, dupes)
	}
	if len(got) != 3 {
		t.Fatalf("fills=%d, want 3", len(got))
	}
	want := []Fill{
		{Ts: istTs(2026, 4, 27, 9, 20, 5), Symbol: "RELIANCE", Side: "buy", Qty: 10, Price: 2890.5, OrderID: "O1", TradeID: "T1", Exchange: "NSE"},
		{Ts: istTs(2026, 4, 27, 15, 25, 0), Symbol: "RELIANCE", Side: "sell", Qty: 10, Price: 2900.25, OrderID: "O2", TradeID: "T2", Exchange: "NSE"},
		{Ts: istTs(2026, 4, 27, 23, 25, 0), Symbol: "CRUDEOIL", Side: "buy", Qty: 5, Price: 6050, OrderID: "O3", TradeID: "T3", Exchange: "MCX"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fills mismatch\n got: %+v\nwant: %+v", got, want)
	}
}

func TestParseAliasHeadersAndSideForms(t *testing.T) {
	csv := "Trading Symbol,Transaction Type,Qty,Avg Price,Timestamp\n" +
		"m&m-l,b,3,1234.5,1777261500\n" +
		"nifty,s,2,24000,2026-04-27 09:15\n"
	got, _, _, err := parseTradebook(strings.NewReader(csv))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("fills=%d, want 2", len(got))
	}
	if got[0].Symbol != "M&M-L" || got[0].Side != "buy" || got[0].Ts != 1777261500 || got[0].TradeID != "" || got[0].OrderID != "" {
		t.Fatalf("first fill = %+v", got[0])
	}
	if got[1].Symbol != "NIFTY" || got[1].Side != "sell" || got[1].Ts != istTs(2026, 4, 27, 9, 15, 0) {
		t.Fatalf("second fill = %+v", got[1])
	}
}

func TestParseRejectsInvalidTradebooks(t *testing.T) {
	cases := []struct {
		name string
		csv  string
		want string
	}{
		{"empty", "", "empty"},
		{"missing column", "symbol,side,qty,price\nX,buy,1,10\n", "missing required column"},
		{"header only", "symbol,side,qty,price,time\n", "no fills"},
		{"bad side", "symbol,side,qty,price,time\nX,HOLD,1,10,2026-04-27 09:15\n", "row 2: invalid side"},
		{"bad qty", "symbol,side,qty,price,time\nX,buy,0,10,2026-04-27 09:15\n", "row 2: invalid quantity"},
		{"bad price", "symbol,side,qty,price,time\nX,buy,1,abc,2026-04-27 09:15\n", "row 2: invalid price"},
		{"bad time", "symbol,side,qty,price,time\nX,buy,1,10,not-a-date\n", "row 2: unparseable timestamp"},
		{"bad symbol", "symbol,side,qty,price,time\nX Y,buy,1,10,2026-04-27 09:15\n", "row 2: invalid symbol"},
		{"multiple time columns", "symbol,side,qty,price,date,time\nX,buy,1,10,2026-04-27,09:15:00\n", "multiple timestamp columns"},
		{"short row", "symbol,side,qty,price,time\nX,buy,1\n", "row 2: missing column"},
		{"conflicting trade id", "symbol,side,qty,price,time,trade_id\nX,buy,1,10,2026-04-27 09:15,T1\nX,buy,2,10,2026-04-27 09:15,T1\n", "conflicting values"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, _, err := parseTradebook(strings.NewReader(tc.csv))
			if err == nil {
				t.Fatalf("expected error, got fills %+v", got)
			}
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("error %v does not wrap ErrInvalid", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q, want substring %q", err.Error(), tc.want)
			}
			if got != nil {
				t.Fatalf("fills returned on error: %+v", got)
			}
		})
	}
}

func fixedClock(t time.Time) func() time.Time { return func() time.Time { return t } }

func TestImportPersistenceListAndGet(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tradebooks")
	svc := New(dir, "api")
	now := time.Date(2026, 4, 27, 16, 0, 0, 0, time.UTC)
	svc.now = fixedClock(now)

	first, err := svc.ImportCSV(strings.NewReader(zerodhaCSV), " zerodha ", " tradebook.csv ")
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	if !importIDRe.MatchString(first.ImportID) {
		t.Fatalf("import id = %q", first.ImportID)
	}
	if first.Rows != 4 || first.Accepted != 3 || first.Duplicates != 1 || first.Actor != "api" {
		t.Fatalf("import counts = %+v", first)
	}
	if first.Source != "zerodha" || first.FileName != "tradebook.csv" {
		t.Fatalf("provenance = source %q file %q", first.Source, first.FileName)
	}
	if !reflect.DeepEqual(first.Symbols, []string{"CRUDEOIL", "RELIANCE"}) {
		t.Fatalf("symbols = %v", first.Symbols)
	}
	if first.FirstTs != istTs(2026, 4, 27, 9, 20, 5) || first.LastTs != istTs(2026, 4, 27, 23, 25, 0) {
		t.Fatalf("range = %d..%d", first.FirstTs, first.LastTs)
	}
	if _, err := os.Stat(filepath.Join(dir, first.ImportID+".json")); err != nil {
		t.Fatalf("stored file: %v", err)
	}

	// Same content in the same second gets a unique suffixed id.
	second, err := svc.ImportCSV(strings.NewReader(zerodhaCSV), "zerodha", "tradebook.csv")
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if second.ImportID != first.ImportID+"-2" {
		t.Fatalf("second id = %q, want %q", second.ImportID, first.ImportID+"-2")
	}

	list, err := svc.Imports()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list len = %d", len(list))
	}
	if list[0].ImportID != second.ImportID || list[1].ImportID != first.ImportID {
		t.Fatalf("list order = %q, %q", list[0].ImportID, list[1].ImportID)
	}

	got, err := svc.Import(first.ImportID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ImportID != first.ImportID || !reflect.DeepEqual(got.Fills, first.Fills) || got.ImportedAt != first.ImportedAt {
		t.Fatalf("stored import mismatch: %+v", got)
	}

	if _, err := svc.Import("not-an-id"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("invalid id error = %v", err)
	}
	if _, err := svc.Import("tb-20260427T160000Z-00000000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing id error = %v", err)
	}
}

func TestImportCorruptFileIsStoreError(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tradebooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "tb-20260427T160000Z-deadbeef"
	if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(dir, "api")
	if _, err := svc.Imports(); !errors.Is(err, ErrStore) {
		t.Fatalf("list corrupt error = %v", err)
	}
	if _, err := svc.Import(id); !errors.Is(err, ErrStore) {
		t.Fatalf("get corrupt error = %v", err)
	}
}

func TestImportStoreFailureOnBlockedDirectory(t *testing.T) {
	parent := t.TempDir()
	blocker := filepath.Join(parent, "tradebooks")
	if err := os.WriteFile(blocker, []byte("file blocks directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(blocker, "api")
	if _, err := svc.ImportCSV(strings.NewReader(zerodhaCSV), "", ""); !errors.Is(err, ErrStore) {
		t.Fatalf("error = %v, want ErrStore", err)
	}
}

func TestParseChargeColumns(t *testing.T) {
	valid := "symbol,side,qty,price,time,brokerage,stt,exchange charges,stamp duty,sebi fee,gst,total charges\n" +
		"RELIANCE,buy,10,100,2026-04-27 09:15,5,0,2,1,0.1,1.26,9.36\n" +
		"RELIANCE,sell,10,105,2026-04-27 15:15,5,7,2,0,0.1,1.26,\n" +
		"TCS,buy,1,50,2026-04-27 09:15,,,,,,,\n"
	got, _, _, err := parseTradebook(strings.NewReader(valid))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("fills = %d, want 3", len(got))
	}
	want0 := &ChargeBreakdown{Brokerage: 5, ExchangeTxn: 2, StampDuty: 1, SEBIFee: 0.1, GST: 1.26, Total: 9.36}
	if got[0].Charges == nil || *got[0].Charges != *want0 {
		t.Fatalf("row 0 charges = %+v, want %+v", got[0].Charges, want0)
	}
	// Blank total falls back to the component sum.
	want1 := &ChargeBreakdown{Brokerage: 5, STT: 7, ExchangeTxn: 2, SEBIFee: 0.1, GST: 1.26, Total: 15.36}
	if got[1].Charges == nil || *got[1].Charges != *want1 {
		t.Fatalf("row 1 charges = %+v, want %+v", got[1].Charges, want1)
	}
	if got[2].Charges != nil {
		t.Fatalf("row 2 charges = %+v, want nil for blank cells", got[2].Charges)
	}

	// Total-only columns are accepted as-is, components stay zero.
	totalOnly := "symbol,side,qty,price,time,charges\nX,buy,1,10,2026-04-27 09:15,4.5\n"
	got, _, _, err = parseTradebook(strings.NewReader(totalOnly))
	if err != nil {
		t.Fatalf("parse total-only: %v", err)
	}
	if got[0].Charges == nil || got[0].Charges.Total != 4.5 || got[0].Charges.Brokerage != 0 {
		t.Fatalf("total-only charges = %+v", got[0].Charges)
	}

	// Component-only columns sum into the total.
	compOnly := "symbol,side,qty,price,time,brokerage,gst\nX,buy,1,10,2026-04-27 09:15,2,0.5\n"
	got, _, _, err = parseTradebook(strings.NewReader(compOnly))
	if err != nil {
		t.Fatalf("parse component-only: %v", err)
	}
	if got[0].Charges == nil || got[0].Charges.Total != 2.5 {
		t.Fatalf("component-only charges = %+v", got[0].Charges)
	}

	// Negative charges and junk are rejected.
	for _, bad := range []struct{ csv, want string }{
		{"symbol,side,qty,price,time,brokerage\nX,buy,1,10,2026-04-27 09:15,-1\n", "invalid brokerage"},
		{"symbol,side,qty,price,time,total_charges\nX,buy,1,10,2026-04-27 09:15,abc\n", "invalid total charges"},
	} {
		if _, _, _, err := parseTradebook(strings.NewReader(bad.csv)); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Fatalf("error = %v, want substring %q", err, bad.want)
		}
	}

	// Identical duplicate rows with equal charge values de-duplicate.
	dupCSV := "symbol,side,qty,price,time,trade_id,charges\nX,buy,1,10,2026-04-27 09:15,T1,2\nX,buy,1,10,2026-04-27 09:15,T1,2\n"
	got, _, dupes, err := parseTradebook(strings.NewReader(dupCSV))
	if err != nil {
		t.Fatalf("parse duplicate charges: %v", err)
	}
	if len(got) != 1 || dupes != 1 {
		t.Fatalf("fills=%d dupes=%d, want 1/1", len(got), dupes)
	}
}

func TestImportRecordsChargesSummary(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tradebooks")
	svc := New(dir, "api")
	svc.now = fixedClock(time.Date(2026, 4, 27, 16, 0, 0, 0, time.UTC))

	withCharges := "symbol,side,qty,price,time,trade_id,brokerage,gst,total_charges\n" +
		"RELIANCE,buy,10,100,2026-04-27 09:15,T1,5,1.26,9.36\n" +
		"RELIANCE,sell,10,105,2026-04-27 15:15,T2,5,1.26,15.36\n"
	imp, err := svc.ImportCSV(strings.NewReader(withCharges), "zerodha", "note.csv")
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if !imp.ChargesIncluded || imp.TotalCharges != 24.72 {
		t.Fatalf("charges summary = included %t total %v", imp.ChargesIncluded, imp.TotalCharges)
	}
	got, err := svc.Import(imp.ImportID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !got.ChargesIncluded || got.TotalCharges != 24.72 || got.Fills[0].Charges == nil || got.Fills[0].Charges.Total != 9.36 {
		t.Fatalf("stored charges = %+v", got)
	}
	list, err := svc.Imports()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || !list[0].ChargesIncluded || list[0].TotalCharges != 24.72 {
		t.Fatalf("list summary = %+v", list)
	}

	// Imports without charge columns stay charge-free.
	plain, err := svc.ImportCSV(strings.NewReader(zerodhaCSV), "", "")
	if err != nil {
		t.Fatalf("plain import: %v", err)
	}
	if plain.ChargesIncluded || plain.TotalCharges != 0 || plain.Fills[0].Charges != nil {
		t.Fatalf("plain charges = %+v", plain)
	}
}

func TestImportCSVWithActor(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tradebooks")
	svc := New(dir, "api")
	svc.now = fixedClock(time.Date(2026, 4, 27, 16, 0, 0, 0, time.UTC))

	imp, err := svc.ImportCSVWithActor(strings.NewReader(zerodhaCSV), "zerodha", "book.csv", " trader ")
	if err != nil {
		t.Fatalf("import with actor: %v", err)
	}
	if imp.Actor != "trader" {
		t.Fatalf("import actor = %q, want trader", imp.Actor)
	}
	stored, err := svc.Import(imp.ImportID)
	if err != nil {
		t.Fatalf("stored import: %v", err)
	}
	if stored.Actor != "trader" {
		t.Fatalf("stored actor = %q, want trader", stored.Actor)
	}

	fallback, err := svc.ImportCSVWithActor(strings.NewReader(zerodhaCSV), "zerodha", "book.csv", "  ")
	if err != nil {
		t.Fatalf("import fallback: %v", err)
	}
	if fallback.Actor != "api" {
		t.Fatalf("fallback actor = %q, want api", fallback.Actor)
	}
}

func TestImportRejectsIDMismatch(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tradebooks")
	svc := New(dir, "api")
	svc.now = fixedClock(time.Date(2026, 4, 27, 16, 0, 0, 0, time.UTC))
	imp, err := svc.ImportCSV(strings.NewReader(zerodhaCSV), "", "")
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	path := filepath.Join(dir, imp.ImportID+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var stored Import
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	stored.ImportID = "tb-19990101T000000Z-deadbeef"
	bad, _ := json.Marshal(stored)
	if err := os.WriteFile(path, bad, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Import(imp.ImportID); !errors.Is(err, ErrStore) || !strings.Contains(err.Error(), "import_id") {
		t.Fatalf("id mismatch err = %v", err)
	}
}

func TestImportSuffixesSortNumerically(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tradebooks")
	svc := New(dir, "api")
	svc.now = fixedClock(time.Date(2026, 4, 27, 16, 0, 0, 0, time.UTC))
	var firstID string
	for i := 1; i <= 11; i++ {
		imp, err := svc.ImportCSV(strings.NewReader(zerodhaCSV), "zerodha", "book.csv")
		if err != nil {
			t.Fatalf("import %d: %v", i, err)
		}
		if i == 1 {
			firstID = imp.ImportID
		}
	}
	list, err := svc.Imports()
	if err != nil || len(list) != 11 {
		t.Fatalf("imports = %d err=%v, want 11", len(list), err)
	}
	if list[0].ImportID != firstID+"-11" || list[1].ImportID != firstID+"-10" || list[len(list)-1].ImportID != firstID {
		t.Fatalf("import order = %q, %q, ..., %q", list[0].ImportID, list[1].ImportID, list[len(list)-1].ImportID)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			t.Fatalf("unexpected leftover file %q", e.Name())
		}
	}
}

func TestImportListingValidatesEntriesAndReportsCorruption(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tradebooks")
	svc := New(dir, "api")
	svc.now = fixedClock(time.Date(2026, 4, 27, 16, 0, 0, 0, time.UTC))
	imp, err := svc.ImportCSV(strings.NewReader(zerodhaCSV), "zerodha", "book.csv")
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	validPath := filepath.Join(dir, imp.ImportID+".json")
	validRaw, err := os.ReadFile(validPath)
	if err != nil {
		t.Fatal(err)
	}
	reset := func() {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
		if err := os.WriteFile(validPath, validRaw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name  string
		setup func(t *testing.T)
		want  string
	}{
		{"invalid filename", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, "not-an-id.json"), []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "not-an-id.json"},
		{"empty json", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, imp.ImportID+".json"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}, "corrupt import"},
		{"malformed json", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, imp.ImportID+".json"), []byte("{"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "corrupt import"},
		{"missing import id", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, imp.ImportID+".json"), []byte(`{}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "missing import_id"},
		{"invalid suffix one", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, imp.ImportID+"-1.json"), []byte(`{}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "invalid import id"},
		{"invalid suffix leading zero", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, imp.ImportID+"-02.json"), []byte(`{}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "invalid import id"},
		{"suffix above writer limit", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, imp.ImportID+"-1001.json"), []byte(`{}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "out of range"},
		{"huge suffix overflow", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, imp.ImportID+"-999999999999999999999999999.json"), []byte(`{}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "out of range"},
		{"symlink entry", func(t *testing.T) {
			link := filepath.Join(dir, "tb-20260427T160000Z-deadbeef.json")
			if err := os.Symlink(validPath, link); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
		}, "symlink not allowed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reset()
			tc.setup(t)
			_, err := svc.Imports()
			if err == nil || !errors.Is(err, ErrStore) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Imports err = %v, want ErrStore containing %q", err, tc.want)
			}
		})
	}
	if _, err := svc.Import(imp.ImportID + "-99999999999999999999"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("direct huge suffix err = %v", err)
	}
	reset()
	if err := os.WriteFile(filepath.Join(dir, ".stale.json.123.tmp"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := svc.Imports()
	if err != nil || len(list) != 1 {
		t.Fatalf("list after temp = %d err=%v", len(list), err)
	}
}

func TestImportListingOrdersSuffixesTwoTenHundred(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tradebooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	svc := New(dir, "api")
	base := "tb-20260427T160000Z-a1b2c3d4"
	for _, id := range []string{base, base + "-2", base + "-10", base + "-100"} {
		raw, _ := json.Marshal(Import{ImportID: id, Symbols: []string{"X"}, Fills: []Fill{}})
		if err := os.WriteFile(filepath.Join(dir, id+".json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	list, err := svc.Imports()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{base + "-100", base + "-10", base + "-2", base}
	if len(list) != len(want) {
		t.Fatalf("len=%d", len(list))
	}
	for i := range want {
		if list[i].ImportID != want[i] {
			t.Fatalf("order[%d] = %s, want %s (all=%v)", i, list[i].ImportID, want[i], list)
		}
	}
}
