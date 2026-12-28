package fills

import (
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
	if !reflect.DeepEqual(got.Fills, first.Fills) || got.ImportedAt != first.ImportedAt {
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
