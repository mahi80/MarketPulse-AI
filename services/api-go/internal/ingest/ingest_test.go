package ingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
)

const udiffHeader = "TradDt,TckrSymb,SctySrs,OpnPric,HghPric,LwPric,ClsPric,TtlTradgVol,FinInstrmNm\n"

func newFixture(t *testing.T, holidays map[string]bool) (*Service, *bars.Store, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	store := bars.New(filepath.Join(dir, "bars"))
	buf := &bytes.Buffer{}
	svc := New(store, marketcal.New(holidays), audit.New(buf), dir)
	now := time.Date(2026, 4, 28, 13, 0, 0, 0, time.UTC)
	svc.now = func() time.Time {
		now = now.Add(time.Second)
		return now
	}
	return svc, store, buf
}

func baseUDiffManifest() Manifest {
	return Manifest{
		ManifestVersion: ManifestVersion,
		Source:          "nse-bhavcopy-fixture",
		Dataset:         "eod-cash",
		Licence:         "test-only-not-a-licence",
		Entitlement:     "delayed-eod",
		AsOf:            "2026-04-28 18:00",
		Exchange:        "NSE",
		Format:          FormatNSEUDiff,
		Filters:         []Filter{{Column: "SctySrs", Values: []string{"EQ"}}},
		Files:           []File{{Path: "bhavcopy_20260428.csv"}},
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

func TestParseManifestValidation(t *testing.T) {
	if _, err := ParseManifest(mustJSON(t, baseUDiffManifest())); err != nil {
		t.Fatalf("baseline manifest should parse: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(m *Manifest)
		needle string
	}{
		{"manifest_version", func(m *Manifest) { m.ManifestVersion = 2 }, "manifest_version must be 1"},
		{"missing source", func(m *Manifest) { m.Source = "  " }, "source is required"},
		{"missing licence", func(m *Manifest) { m.Licence = "" }, "licence is required"},
		{"missing entitlement", func(m *Manifest) { m.Entitlement = "" }, "entitlement is required"},
		{"missing as_of", func(m *Manifest) { m.AsOf = "" }, "as_of is required"},
		{"bad as_of", func(m *Manifest) { m.AsOf = "yesterday" }, "as_of must be"},
		{"bad exchange", func(m *Manifest) { m.Exchange = "NYSE" }, `exchange must be NSE, BSE or MCX, got "NYSE"`},
		{"class on nse", func(m *Manifest) { m.CommodityClass = "agri" }, `commodity_class "agri" is only valid with exchange MCX`},
		{"unknown class", func(m *Manifest) { m.Exchange = "MCX"; m.CommodityClass = "energy" }, `unknown commodity_class "energy" (want non_agri or agri)`},
		{"bad format", func(m *Manifest) { m.Format = "pdf" }, `format must be nse-udiff-eod, column-map or bar-csv, got "pdf"`},
		{"udiff on mcx", func(m *Manifest) { m.Exchange = "MCX" }, "does not cover MCX"},
		{"columns on udiff", func(m *Manifest) { m.Columns = &Columns{Symbol: "S"} }, "columns is only valid for format column-map"},
		{"column-map without columns", func(m *Manifest) { m.Format = FormatColumnMap }, "columns is required for format column-map"},
		{"column-map missing close", func(m *Manifest) {
			m.Format = FormatColumnMap
			m.Columns = &Columns{Symbol: "S", Date: "D", Open: "O", High: "H", Low: "L"}
		}, "columns.close is required"},
		{"filters on bar-csv", func(m *Manifest) { m.Format = FormatBarCSV }, "filters is only valid for format nse-udiff-eod and column-map"},
		{"filter empty values", func(m *Manifest) { m.Filters = []Filter{{Column: "SctySrs"}} }, "filters[0].values must not be empty"},
		{"remap invalid target", func(m *Manifest) { m.Remap = map[string]string{"M&M": "M M"} }, `remap["M&M"]: target symbol "M M" is invalid`},
		{"remap on bar-csv", func(m *Manifest) {
			m.Format = FormatBarCSV
			m.Filters = nil
			m.Remap = map[string]string{"A": "B"}
		}, "remap is only valid for format nse-udiff-eod and column-map"},
		{"parent path", func(m *Manifest) { m.Files = []File{{Path: "../secret.csv"}} }, "must be a relative path inside the manifest directory"},
		{"absolute path", func(m *Manifest) { m.Files = []File{{Path: "/etc/passwd"}} }, "must be a relative path inside the manifest directory"},
		{"duplicate files", func(m *Manifest) { m.Files = []File{{Path: "a.csv"}, {Path: "a.csv"}} }, `duplicate path "a.csv"`},
		{"no files", func(m *Manifest) { m.Files = nil }, "files must contain at least one entry"},
		{"symbol on udiff", func(m *Manifest) { m.Files = []File{{Path: "a.csv", Symbol: "X"}} }, "files[0].symbol is only valid for format bar-csv"},
		{"bar-csv bad symbol", func(m *Manifest) {
			m.Format = FormatBarCSV
			m.Filters = nil
			m.Files = []File{{Path: "bad sym.csv"}}
		}, `files[0].symbol "BAD SYM" is invalid`},
	}
	for _, tc := range cases {
		m := baseUDiffManifest()
		tc.mutate(&m)
		_, err := ParseManifest(mustJSON(t, m))
		if !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), tc.needle) {
			t.Errorf("%s: err = %v, want ErrInvalidManifest containing %q", tc.name, err, tc.needle)
		}
	}

	for _, tc := range []struct {
		name, raw, needle string
	}{
		{"empty", "  ", "manifest is empty"},
		{"not json", "{", "invalid manifest"},
		{"unknown field", `{"manifest_version":1,"bogus":true}`, `unknown field "bogus"`},
		{"trailing object", `{"manifest_version":1}{}`, "single JSON object"},
	} {
		_, err := ParseManifest([]byte(tc.raw))
		if !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), tc.needle) {
			t.Errorf("%s: err = %v, want ErrInvalidManifest containing %q", tc.name, err, tc.needle)
		}
	}

	// Normalization: exchange/format trimmed and case-folded, as_of to UTC,
	// remap upper-cased, Windows separators normalised, path cleaned.
	m := baseUDiffManifest()
	m.Exchange = " nse "
	m.Format = " NSE-UDiff-EOD "
	m.AsOf = "2026-04-28 18:00"
	m.Remap = map[string]string{"m&m": "mnm"}
	m.Files = []File{{Path: `sub\bhavcopy.csv`}}
	got, err := ParseManifest(mustJSON(t, m))
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if got.Exchange != "NSE" || got.Format != FormatNSEUDiff || got.AsOf != "2026-04-28T12:30:00Z" ||
		got.Remap["M&M"] != "MNM" || got.Files[0].Path != "sub/bhavcopy.csv" || got.CommodityClass != "" {
		t.Fatalf("unexpected normalized manifest: %+v", got)
	}

	// bar-csv derives symbols from file basenames, upper-cased without extension.
	m2 := Manifest{
		ManifestVersion: ManifestVersion, Source: "s", Licence: "l", Entitlement: "e", AsOf: "2026-04-28",
		Exchange: "NSE", Format: FormatBarCSV,
		Files: []File{{Path: "data/reliance.csv"}, {Path: "TCS.csv"}},
	}
	got2, err := ParseManifest(mustJSON(t, m2))
	if err != nil {
		t.Fatalf("bar-csv manifest: %v", err)
	}
	if got2.Files[0].Symbol != "RELIANCE" || got2.Files[1].Symbol != "TCS" {
		t.Fatalf("derived symbols: %+v", got2.Files)
	}
}

func TestNSEUDiffDeliveryLifecycle(t *testing.T) {
	svc, store, auditBuf := newFixture(t, nil)
	csv := udiffHeader +
		"2026-04-27,RELIANCE,EQ,2850.00,2900.00,2840.00,2890.50,5000000,Reliance Industries\n" +
		"2026-04-27,TCS,EQ,3800,3850,3790,3820,200000,Tata Consultancy Services\n" +
		"2026-04-27,SOMESTK,BE,10,11,9.5,10.5,1000,Bond Series\n" +
		"2026-04-27,NOTRD,EQ,-,-,-,-,-,No Trade Ltd\n" +
		"2026-04-28,RELIANCE,EQ,2900,2950,2880,2940.25,1500000,Reliance Industries\n"
	man := baseUDiffManifest()
	raw := mustJSON(t, man)
	files := map[string][]byte{man.Files[0].Path: []byte(csv)}

	// Dry run: validates and plans, writes nothing.
	dry, err := svc.Run(Request{Manifest: raw, Files: files, DryRun: true})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !dry.DryRun || dry.ReceiptID != "" || dry.SessionCloseIST != "15:30" || dry.Files != 1 ||
		dry.RowsRead != 5 || dry.RowsFiltered != 1 || dry.RowsSkipped != 1 || dry.RowsAccepted != 3 ||
		dry.RowsDuplicate != 0 || dry.Inserted != 3 || dry.Updated != 0 || dry.Unchanged != 0 || len(dry.Symbols) != 2 {
		t.Fatalf("dry report: %+v", dry)
	}
	rel := dry.Symbols[0]
	if rel.Symbol != "RELIANCE" || rel.Rows != 2 || rel.Inserted != 2 || rel.Total != 2 ||
		rel.FirstTs != 1777284000 || rel.LastTs != 1777370400 || rel.Meta != nil {
		t.Fatalf("dry RELIANCE: %+v", rel)
	}
	if dry.Symbols[1].Symbol != "TCS" || dry.Symbols[1].Rows != 1 {
		t.Fatalf("dry TCS: %+v", dry.Symbols[1])
	}
	if _, err := store.Load("RELIANCE"); !errors.Is(err, bars.ErrNotFound) {
		t.Fatalf("dry run must not write bars, got err=%v", err)
	}
	if receipts, err := svc.Receipts(); err != nil || len(receipts) != 0 {
		t.Fatalf("dry run must not write receipts: %v %v", receipts, err)
	}
	if !strings.Contains(auditBuf.String(), `"action":"dataset_ingest_planned"`) {
		t.Fatalf("audit missing planned event: %s", auditBuf.String())
	}

	// Apply: writes bars with provenance, a receipt and an audit event.
	rep, err := svc.Run(Request{Manifest: raw, Files: files})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if rep.DryRun || !receiptIDRe.MatchString(rep.ReceiptID) ||
		rep.Inserted != 3 || rep.Updated != 0 || rep.Unchanged != 0 {
		t.Fatalf("apply report: %+v", rep)
	}
	stored, err := store.Load("RELIANCE")
	if err != nil {
		t.Fatalf("load RELIANCE: %v", err)
	}
	want := []struct {
		ts                             int64
		open, high, low, close, volume float64
	}{
		{1777284000, 2850, 2900, 2840, 2890.5, 5000000},
		{1777370400, 2900, 2950, 2880, 2940.25, 1500000},
	}
	if len(stored) != len(want) {
		t.Fatalf("stored bars = %d, want %d", len(stored), len(want))
	}
	for i, w := range want {
		b := stored[i]
		if b.Ts != w.ts || b.Open != w.open || b.High != w.high || b.Low != w.low || b.Close != w.close || b.Volume != w.volume {
			t.Fatalf("stored[%d] = %+v, want %+v", i, b, w)
		}
	}
	meta := rep.Symbols[0].Meta
	if meta == nil || meta.Source != "nse-bhavcopy-fixture" || meta.Dataset != "eod-cash" ||
		meta.Licence != "test-only-not-a-licence" || meta.Entitlement != "delayed-eod" ||
		meta.AsOf != "2026-04-28T12:30:00Z" || meta.Bars != 2 || len(meta.Fingerprint) != 64 || meta.ImportedAt == "" {
		t.Fatalf("meta: %+v", meta)
	}
	if !strings.Contains(auditBuf.String(), `"action":"dataset_ingested"`) || !strings.Contains(auditBuf.String(), "source=nse-bhavcopy-fixture") {
		t.Fatalf("audit missing ingested event: %s", auditBuf.String())
	}

	// Receipt persists on disk and round-trips through the service.
	rec, err := svc.Receipt(rep.ReceiptID)
	if err != nil {
		t.Fatalf("receipt: %v", err)
	}
	if rec.ReceiptID != rep.ReceiptID || rec.Report.ReceiptID != rep.ReceiptID || rec.Actor != "api" || rec.Manifest.Source != "nse-bhavcopy-fixture" ||
		rec.Report.Inserted != 3 || len(rec.Report.Symbols) != 2 || rec.IngestedAt == "" {
		t.Fatalf("receipt content: %+v", rec)
	}
	if _, err := os.Stat(filepath.Join(svc.dataDir, "ingestions", rep.ReceiptID+".json")); err != nil {
		t.Fatalf("receipt file missing: %v", err)
	}
	receipts, err := svc.Receipts()
	if err != nil || len(receipts) != 1 {
		t.Fatalf("receipts: %v %v", receipts, err)
	}
	if receipts[0].ReceiptID != rep.ReceiptID || receipts[0].Source != "nse-bhavcopy-fixture" ||
		receipts[0].Symbols != 2 || receipts[0].Inserted != 3 || receipts[0].Format != FormatNSEUDiff {
		t.Fatalf("receipt summary: %+v", receipts[0])
	}

	// Idempotent re-run: everything unchanged, new receipt.
	rep2, err := svc.Run(Request{Manifest: raw, Files: files})
	if err != nil {
		t.Fatalf("re-run: %v", err)
	}
	if rep2.Inserted != 0 || rep2.Updated != 0 || rep2.Unchanged != 3 || rep2.ReceiptID == rep.ReceiptID {
		t.Fatalf("re-run report: %+v", rep2)
	}
	if receipts, err := svc.Receipts(); err != nil || len(receipts) != 2 || receipts[0].ReceiptID != rep2.ReceiptID {
		t.Fatalf("receipts after re-run: %v %v", receipts, err)
	}

	// Correction: same timestamp, different OHLCV → updated, not inserted.
	csv2 := strings.Replace(csv, "2026-04-28,RELIANCE,EQ,2900,2950,2880,2940.25,1500000",
		"2026-04-28,RELIANCE,EQ,2900,2960,2880,2945.00,1500000", 1)
	files2 := map[string][]byte{man.Files[0].Path: []byte(csv2)}
	plan, err := svc.Run(Request{Manifest: raw, Files: files2, DryRun: true})
	if err != nil {
		t.Fatalf("correction plan: %v", err)
	}
	if plan.Inserted != 0 || plan.Updated != 1 || plan.Unchanged != 2 {
		t.Fatalf("correction plan report: %+v", plan)
	}
	rep3, err := svc.Run(Request{Manifest: raw, Files: files2})
	if err != nil {
		t.Fatalf("correction apply: %v", err)
	}
	if rep3.Inserted != 0 || rep3.Updated != 1 || rep3.Unchanged != 2 {
		t.Fatalf("correction report: %+v", rep3)
	}
	stored, err = store.Load("RELIANCE")
	if err != nil || len(stored) != 2 || stored[1].Close != 2945 || stored[1].High != 2960 {
		t.Fatalf("corrected RELIANCE: %+v err=%v", stored, err)
	}

	// Receipt lookups: bad ids are request errors, unknown ids are not found.
	if _, err := svc.Receipt("../../secret"); !errors.Is(err, ErrRequest) {
		t.Fatalf("bad receipt id err = %v", err)
	}
	if _, err := svc.Receipt("ing-20260101T000000Z-deadbeef"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown receipt err = %v", err)
	}
}

func TestColumnMapMCXDelivery(t *testing.T) {
	// Agri delivery: 17:00 IST close, date as DD-MM-YYYY, thousands comma in volume.
	svc, store, _ := newFixture(t, nil)
	csv := "DATE,SYMBOL,OPEN,HIGH,LOW,CLOSE,VOLUME,NOTES\n" +
		"28-04-2026,CRUDEOIL,6000,6100,5950,6050,\"1,25,000\",crude\n" +
		"2026-04-28,GOLD,72000,72500,71800,72250,500,gold\n"
	man := Manifest{
		ManifestVersion: ManifestVersion,
		Source:          "mcx-vendor-fixture",
		Dataset:         "eod-agri",
		Licence:         "test-only-not-a-licence",
		Entitlement:     "delayed-eod",
		AsOf:            "2026-04-28",
		Exchange:        "MCX",
		CommodityClass:  "agri",
		Format:          FormatColumnMap,
		Columns:         &Columns{Symbol: "SYMBOL", Date: "DATE", Open: "OPEN", High: "HIGH", Low: "LOW", Close: "CLOSE", Volume: "VOLUME"},
		Files:           []File{{Path: "mcx_20260428.csv"}},
	}
	rep, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{"mcx_20260428.csv": []byte(csv)}})
	if err != nil {
		t.Fatalf("agri run: %v", err)
	}
	if rep.Exchange != "MCX" || rep.CommodityClass != "agri" || rep.SessionCloseIST != "17:00" ||
		rep.RowsAccepted != 2 || rep.Inserted != 2 || len(rep.Symbols) != 2 {
		t.Fatalf("agri report: %+v", rep)
	}
	if rep.Symbols[0].Symbol != "CRUDEOIL" || rep.Symbols[0].LastTs != 1777375800 || rep.Symbols[1].Symbol != "GOLD" {
		t.Fatalf("agri symbols: %+v", rep.Symbols)
	}
	crude, err := store.Load("CRUDEOIL")
	if err != nil || len(crude) != 1 || crude[0].Volume != 125000 || crude[0].Open != 6000 || crude[0].Close != 6050 {
		t.Fatalf("CRUDEOIL bars: %+v err=%v", crude, err)
	}

	// Non-agri is the MCX default: 23:30 IST close, optional volume column omitted,
	// remap redirects a vendor ticker to a valid store symbol.
	svc2, store2, _ := newFixture(t, nil)
	csv2 := "DATE,SYMBOL,OPEN,HIGH,LOW,CLOSE\n2026-04-28,GOLDM,10000,10100,9900,10050\n"
	man2 := Manifest{
		ManifestVersion: ManifestVersion,
		Source:          "mcx-vendor-fixture",
		Licence:         "test-only-not-a-licence",
		Entitlement:     "delayed-eod",
		AsOf:            "2026-04-28",
		Exchange:        "MCX",
		Format:          FormatColumnMap,
		Columns:         &Columns{Symbol: "SYMBOL", Date: "DATE", Open: "OPEN", High: "HIGH", Low: "LOW", Close: "CLOSE"},
		Remap:           map[string]string{"GOLDM": "GOLD"},
		Files:           []File{{Path: "mcx2.csv"}},
	}
	rep2, err := svc2.Run(Request{Manifest: mustJSON(t, man2), Files: map[string][]byte{"mcx2.csv": []byte(csv2)}})
	if err != nil {
		t.Fatalf("non-agri run: %v", err)
	}
	if rep2.CommodityClass != "non_agri" || rep2.SessionCloseIST != "23:30" ||
		len(rep2.Symbols) != 1 || rep2.Symbols[0].Symbol != "GOLD" || rep2.Symbols[0].LastTs != 1777399200 {
		t.Fatalf("non-agri report: %+v", rep2)
	}
	gold, err := store2.Load("GOLD")
	if err != nil || len(gold) != 1 || gold[0].Volume != 0 || gold[0].Close != 10050 {
		t.Fatalf("GOLD bars: %+v err=%v", gold, err)
	}
}

func TestBarCSVDelivery(t *testing.T) {
	svc, store, _ := newFixture(t, nil)
	rel := "time,open,high,low,close,volume\n" +
		"1777261500,100,101,99,100.5,10\n" +
		"1777262400,100.5,102,100,101.5,12\n"
	tcs := "1777261500,50,51,49,50.5,100\n1777262400,50.5,52,50,51,51\n"
	man := Manifest{
		ManifestVersion: ManifestVersion,
		Source:          "vendor-bars-fixture",
		Licence:         "test-only-not-a-licence",
		Entitlement:     "intraday-delayed",
		AsOf:            "2026-04-27",
		Exchange:        "NSE",
		Format:          FormatBarCSV,
		Files:           []File{{Path: "drop/reliance.csv"}, {Path: "TCS.csv"}},
	}
	// "drop/reliance.csv" is supplied by basename only (browser upload style).
	files := map[string][]byte{"reliance.csv": []byte(rel), "TCS.csv": []byte(tcs)}
	rep, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: files})
	if err != nil {
		t.Fatalf("bar-csv run: %v", err)
	}
	if rep.SessionCloseIST != "" || rep.RowsRead != 4 || rep.RowsAccepted != 4 || rep.Inserted != 4 || len(rep.Symbols) != 2 {
		t.Fatalf("bar-csv report: %+v", rep)
	}
	if rep.Symbols[0].Symbol != "RELIANCE" || rep.Symbols[0].Rows != 2 || rep.Symbols[0].Total != 2 ||
		rep.Symbols[1].Symbol != "TCS" || rep.Symbols[1].Rows != 2 {
		t.Fatalf("bar-csv symbols: %+v", rep.Symbols)
	}
	stored, err := store.Load("RELIANCE")
	if err != nil || len(stored) != 2 || stored[0].Ts != 1777261500 || stored[0].Close != 100.5 || stored[1].Volume != 12 {
		t.Fatalf("RELIANCE bars: %+v err=%v", stored, err)
	}
	meta, err := store.Meta("RELIANCE")
	if err != nil || meta.Source != "vendor-bars-fixture" || meta.AsOf != "2026-04-26T18:30:00Z" {
		t.Fatalf("RELIANCE meta: %+v err=%v", meta, err)
	}
}

func TestDeliveryValidationErrors(t *testing.T) {
	cases := []struct {
		name     string
		csv      string
		needle   string
		holidays map[string]bool
	}{
		{"weekend", udiffHeader + "2026-04-26,RELIANCE,EQ,100,101,99,100,10,x\n", "2026-04-26 is not a trading session (weekend)", nil},
		{"holiday", udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n", "2026-04-27 is not a trading session (holiday)", map[string]bool{"2026-04-27": true}},
		{"invalid symbol", udiffHeader + "2026-04-27,M&M,EQ,100,101,99,100,10,x\n", `invalid symbol "M&M" (add a manifest.remap entry)`, nil},
		{"missing column", "TradDt,TckrSymb,SctySrs,OpnPric,HghPric,LwPric,TtlTradgVol\n2026-04-27,RELIANCE,EQ,100,101,99,10\n", `header is missing required column "ClsPric"`, nil},
		{"missing filter column", "TradDt,TckrSymb,OpnPric,HghPric,LwPric,ClsPric,TtlTradgVol\n2026-04-27,RELIANCE,100,101,99,100,10\n", `filter column "SctySrs" is not in the header`, nil},
		{"bad date", udiffHeader + "27/13/2026,RELIANCE,EQ,100,101,99,100,10,x\n", "invalid date", nil},
		{"partial prices", udiffHeader + "2026-04-27,RELIANCE,EQ,100,,99,100,10,x\n", "RELIANCE: high is missing", nil},
		{"zero price", udiffHeader + "2026-04-27,RELIANCE,EQ,0,101,99,100,10,x\n", "prices must be positive", nil},
		{"inconsistent ohlc", udiffHeader + "2026-04-27,RELIANCE,EQ,100,98,99,100,10,x\n", "inconsistent high/low", nil},
		{"negative volume", udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,-5,x\n", "volume must be >= 0", nil},
		{"bad number", udiffHeader + "2026-04-27,RELIANCE,EQ,100,abc,99,100,10,x\n", `high: invalid number "abc"`, nil},
		{"no data rows", udiffHeader, "no data rows found", nil},
		{"empty file", "", "file is empty", nil},
		{"no usable rows", udiffHeader + "2026-04-27,NOTRD,EQ,-,-,-,-,-,x\n", "delivery produced no bars", nil},
	}
	for _, tc := range cases {
		svc, store, _ := newFixture(t, tc.holidays)
		man := baseUDiffManifest()
		man.Files = []File{{Path: "b.csv"}}
		_, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{"b.csv": []byte(tc.csv)}})
		if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), tc.needle) {
			t.Errorf("%s: err = %v, want ErrValidation containing %q", tc.name, err, tc.needle)
		}
		if list, lerr := store.List(); lerr != nil || len(list) != 0 {
			t.Errorf("%s: store must stay empty after a rejected delivery: %v %v", tc.name, list, lerr)
		}
	}
}

func TestDuplicateDeliveryRows(t *testing.T) {
	row := "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n"

	// Identical duplicate across two files is accepted once.
	svc, store, _ := newFixture(t, nil)
	man := baseUDiffManifest()
	man.Files = []File{{Path: "a.csv"}, {Path: "b.csv"}}
	rep, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{
		"a.csv": []byte(udiffHeader + row),
		"b.csv": []byte(udiffHeader + row),
	}})
	if err != nil {
		t.Fatalf("identical duplicates: %v", err)
	}
	if rep.RowsRead != 2 || rep.RowsAccepted != 1 || rep.RowsDuplicate != 1 || rep.Inserted != 1 {
		t.Fatalf("identical duplicate report: %+v", rep)
	}
	if stored, err := store.Load("RELIANCE"); err != nil || len(stored) != 1 {
		t.Fatalf("RELIANCE bars: %+v err=%v", stored, err)
	}

	// Differing duplicate is rejected and nothing is written.
	svc2, store2, _ := newFixture(t, nil)
	row2 := "2026-04-27,RELIANCE,EQ,100,101,99,100.5,10,x\n"
	_, err = svc2.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{
		"a.csv": []byte(udiffHeader + row),
		"b.csv": []byte(udiffHeader + row2),
	}})
	if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), "duplicate bar for RELIANCE") {
		t.Fatalf("differing duplicate err = %v", err)
	}
	if list, lerr := store2.List(); lerr != nil || len(list) != 0 {
		t.Fatalf("store must stay empty: %v %v", list, lerr)
	}
}

func TestDeliveryIsAllOrNothing(t *testing.T) {
	svc, store, _ := newFixture(t, nil)
	man := baseUDiffManifest()
	man.Files = []File{{Path: "a.csv"}, {Path: "b.csv"}}
	good := udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n"
	bad := udiffHeader + "2026-04-27,TCS,EQ,100,101,99,100,notanumber,x\n"
	_, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{
		"a.csv": []byte(good),
		"b.csv": []byte(bad),
	}})
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
	if _, err := store.Load("RELIANCE"); !errors.Is(err, bars.ErrNotFound) {
		t.Fatalf("first symbol must not be written: %v", err)
	}
	if receipts, err := svc.Receipts(); err != nil || len(receipts) != 0 {
		t.Fatalf("no receipt may be written: %v %v", receipts, err)
	}
}

func TestReceiptIDSuffixOnCollision(t *testing.T) {
	svc, _, _ := newFixture(t, nil)
	fixed := time.Date(2026, 4, 28, 13, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return fixed }
	man := baseUDiffManifest()
	files := map[string][]byte{
		man.Files[0].Path: []byte(udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n"),
	}
	r1, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: files})
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	r2, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: files})
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if r2.ReceiptID != r1.ReceiptID+"-2" {
		t.Fatalf("receipt ids: first=%q second=%q", r1.ReceiptID, r2.ReceiptID)
	}
	receipts, err := svc.Receipts()
	if err != nil || len(receipts) != 2 || receipts[0].ReceiptID != r2.ReceiptID {
		t.Fatalf("receipts: %v %v", receipts, err)
	}
	rec1, err := svc.Receipt(r1.ReceiptID)
	if err != nil || rec1.Report.Inserted != 1 {
		t.Fatalf("first receipt overwritten: %+v err=%v", rec1, err)
	}
	rec2, err := svc.Receipt(r2.ReceiptID)
	if err != nil || rec2.Report.Unchanged != 1 {
		t.Fatalf("second receipt: %+v err=%v", rec2, err)
	}
}

func TestRequestFileErrors(t *testing.T) {
	svc, _, _ := newFixture(t, nil)
	raw := mustJSON(t, baseUDiffManifest())
	_, err := svc.Run(Request{Manifest: raw, Files: map[string][]byte{}})
	if !errors.Is(err, ErrRequest) || !strings.Contains(err.Error(), `file "bhavcopy_20260428.csv" was not provided`) {
		t.Fatalf("missing file err = %v", err)
	}
}

func TestRollbackOnStoreFailure(t *testing.T) {
	dir := t.TempDir()
	store := bars.New(filepath.Join(dir, "bars"))
	auditBuf := &bytes.Buffer{}
	svc := New(store, marketcal.New(nil), audit.New(auditBuf), dir)

	// TCS already has bars with a corrupt metadata sidecar: snapshot succeeds,
	// RELIANCE (sorted first) applies, then TCS fails before it is written.
	if err := os.MkdirAll(filepath.Join(dir, "bars"), 0o755); err != nil {
		t.Fatal(err)
	}
	tcsCSV := "ts,open,high,low,close,volume\n1777284000,10,11,9,10,5\n"
	if err := os.WriteFile(filepath.Join(dir, "bars", "TCS.csv"), []byte(tcsCSV), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bars", "TCS.meta.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	man := baseUDiffManifest()
	man.Files = []File{{Path: "a.csv"}}
	body := udiffHeader +
		"2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n" +
		"2026-04-27,TCS,EQ,10,11,9,10,5,x\n"
	_, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{"a.csv": []byte(body)}})
	if !errors.Is(err, ErrStore) {
		t.Fatalf("err = %v, want ErrStore", err)
	}
	if _, err := store.Load("RELIANCE"); !errors.Is(err, bars.ErrNotFound) {
		t.Fatalf("RELIANCE bars must be rolled back: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bars", "RELIANCE.meta.json")); !os.IsNotExist(err) {
		t.Fatalf("RELIANCE meta must be rolled back: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "bars", "TCS.csv")); err != nil || string(got) != tcsCSV {
		t.Fatalf("TCS csv must be untouched: %q err=%v", got, err)
	}
	if receipts, err := svc.Receipts(); err != nil || len(receipts) != 0 {
		t.Fatalf("no receipt may be written: %v %v", receipts, err)
	}
	if strings.Contains(auditBuf.String(), "dataset_ingested") {
		t.Fatalf("no dataset_ingested audit event on failure: %s", auditBuf.String())
	}
}

func TestRollbackWhenReceiptCannotBeWritten(t *testing.T) {
	dir := t.TempDir()
	store := bars.New(filepath.Join(dir, "bars"))
	svc := New(store, marketcal.New(nil), audit.New(&bytes.Buffer{}), dir)

	// A regular file where the receipts directory should be blocks writeReceipt.
	if err := os.WriteFile(filepath.Join(dir, "ingestions"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	man := baseUDiffManifest()
	body := udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n"
	_, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{man.Files[0].Path: []byte(body)}})
	if !errors.Is(err, ErrStore) {
		t.Fatalf("err = %v, want ErrStore", err)
	}
	if list, err := store.List(); err != nil || len(list) != 0 {
		t.Fatalf("bars must be rolled back when the receipt cannot be written: %v %v", list, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bars", "RELIANCE.meta.json")); !os.IsNotExist(err) {
		t.Fatalf("RELIANCE meta must be rolled back: %v", err)
	}
}

func TestDryRunMatchesApplyOnCorruptMeta(t *testing.T) {
	dir := t.TempDir()
	store := bars.New(filepath.Join(dir, "bars"))
	svc := New(store, marketcal.New(nil), audit.New(&bytes.Buffer{}), dir)
	man := baseUDiffManifest()
	path := man.Files[0].Path
	body := udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n"
	if _, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{path: []byte(body)}}); err != nil {
		t.Fatalf("seed delivery: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bars", "RELIANCE.meta.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	body2 := udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100.5,10,x\n"
	_, dryErr := svc.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{path: []byte(body2)}, DryRun: true})
	_, applyErr := svc.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{path: []byte(body2)}})
	if !errors.Is(dryErr, ErrStore) || !errors.Is(applyErr, ErrStore) {
		t.Fatalf("dry=%v apply=%v, want both ErrStore", dryErr, applyErr)
	}
}

func TestConcurrentIdenticalDeliveriesKeepEveryReceipt(t *testing.T) {
	svc, store, _ := newFixture(t, nil)
	fixed := time.Date(2026, 4, 28, 13, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return fixed }
	man := baseUDiffManifest()
	raw := mustJSON(t, man)
	body := []byte(udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n")

	const n = 8
	ids := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			rep, err := svc.Run(Request{Manifest: raw, Files: map[string][]byte{man.Files[0].Path: body}})
			if err == nil {
				ids[i] = rep.ReceiptID
			}
			errs[i] = err
		}(i)
	}
	close(start)
	wg.Wait()

	seen := make(map[string]bool, n)
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("run %d: %v", i, errs[i])
		}
		if seen[ids[i]] {
			t.Fatalf("duplicate receipt id %q", ids[i])
		}
		seen[ids[i]] = true
	}
	receipts, err := svc.Receipts()
	if err != nil || len(receipts) != n {
		t.Fatalf("receipts = %d err=%v, want %d", len(receipts), err, n)
	}
	stored, err := store.Load("RELIANCE")
	if err != nil || len(stored) != 1 {
		t.Fatalf("stored bars: %v err=%v", stored, err)
	}
}

func TestRunUsesRequestActor(t *testing.T) {
	svc, _, auditBuf := newFixture(t, nil)
	man := baseUDiffManifest()
	raw := mustJSON(t, man)
	csv := udiffHeader + "2026-04-27,RELIANCE,EQ,2850.00,2900.00,2840.00,2890.50,5000000,Reliance Industries\n"
	files := map[string][]byte{man.Files[0].Path: []byte(csv)}

	rep, err := svc.Run(Request{Manifest: raw, Files: files, Actor: " trader "})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	rec, err := svc.Receipt(rep.ReceiptID)
	if err != nil {
		t.Fatalf("receipt: %v", err)
	}
	if rec.Actor != "trader" {
		t.Fatalf("receipt actor = %q, want trader", rec.Actor)
	}
	if !strings.Contains(auditBuf.String(), `"actor":"trader"`) || !strings.Contains(auditBuf.String(), `"action":"dataset_ingested"`) {
		t.Fatalf("audit missing request actor: %s", auditBuf.String())
	}

	auditBuf.Reset()
	repDry, err := svc.Run(Request{Manifest: raw, Files: files, DryRun: true, Actor: "reader"})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if repDry.ReceiptID != "" {
		t.Fatalf("dry run wrote receipt %q", repDry.ReceiptID)
	}
	if !strings.Contains(auditBuf.String(), `"actor":"reader"`) || !strings.Contains(auditBuf.String(), `"action":"dataset_ingest_planned"`) {
		t.Fatalf("dry-run audit missing request actor: %s", auditBuf.String())
	}
}

func TestReceiptRejectsEmbeddedIDMismatch(t *testing.T) {
	svc, _, _ := newFixture(t, nil)
	man := baseUDiffManifest()
	body := udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n"
	rep, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{man.Files[0].Path: []byte(body)}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	path := filepath.Join(svc.dataDir, "ingestions", rep.ReceiptID+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rec Receipt
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}

	badOuter := rec
	badOuter.ReceiptID = "ing-19990101T000000Z-deadbeef"
	out, _ := json.Marshal(badOuter)
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Receipt(rep.ReceiptID); !errors.Is(err, ErrStore) || !strings.Contains(err.Error(), "receipt_id") {
		t.Fatalf("outer id mismatch err = %v", err)
	}

	badReport := rec
	badReport.Report.ReceiptID = "ing-19990101T000000Z-deadbeef"
	out, _ = json.Marshal(badReport)
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Receipt(rep.ReceiptID); !errors.Is(err, ErrStore) || !strings.Contains(err.Error(), "report.receipt_id") {
		t.Fatalf("report id mismatch err = %v", err)
	}
}

func TestReceiptSuffixesSortNumerically(t *testing.T) {
	svc, _, _ := newFixture(t, nil)
	fixed := time.Date(2026, 4, 28, 13, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return fixed }
	man := baseUDiffManifest()
	files := map[string][]byte{
		man.Files[0].Path: []byte(udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n"),
	}
	var firstID string
	for i := 1; i <= 11; i++ {
		rep, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: files})
		if err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		if i == 1 {
			firstID = rep.ReceiptID
		}
	}
	receipts, err := svc.Receipts()
	if err != nil || len(receipts) != 11 {
		t.Fatalf("receipts = %d err=%v, want 11", len(receipts), err)
	}
	wantFirst := firstID + "-11"
	wantSecond := firstID + "-10"
	if receipts[0].ReceiptID != wantFirst || receipts[1].ReceiptID != wantSecond || receipts[len(receipts)-1].ReceiptID != firstID {
		t.Fatalf("receipt order = %q, %q, ..., %q", receipts[0].ReceiptID, receipts[1].ReceiptID, receipts[len(receipts)-1].ReceiptID)
	}
	// Atomic exclusive writes must not leave temp files in the receipt dir.
	entries, err := os.ReadDir(filepath.Join(svc.dataDir, "ingestions"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			t.Fatalf("unexpected leftover file %q", e.Name())
		}
	}
}

func TestDryRunApplyParityForUpdateAndInsert(t *testing.T) {
	svc, store, _ := newFixture(t, nil)
	man := baseUDiffManifest()
	path := man.Files[0].Path
	seed := udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n"
	if _, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{path: []byte(seed)}}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before, err := store.Load("RELIANCE")
	if err != nil {
		t.Fatal(err)
	}

	// One update (same timestamp, changed close) and one new timestamp.
	next := udiffHeader +
		"2026-04-27,RELIANCE,EQ,100,104,99,103.5,15,x\n" +
		"2026-04-28,RELIANCE,EQ,104,106,103,105,20,x\n"
	raw := mustJSON(t, man)
	dry, err := svc.Run(Request{Manifest: raw, Files: map[string][]byte{path: []byte(next)}, DryRun: true})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	afterDry, err := store.Load("RELIANCE")
	if err != nil || len(afterDry) != len(before) {
		t.Fatalf("dry run changed store: before=%d after=%d err=%v", len(before), len(afterDry), err)
	}
	if receipts, err := svc.Receipts(); err != nil || len(receipts) != 1 {
		t.Fatalf("dry run wrote a receipt: %v %v", receipts, err)
	}

	apply, err := svc.Run(Request{Manifest: raw, Files: map[string][]byte{path: []byte(next)}})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if dry.ReceiptID != "" || apply.ReceiptID == "" {
		t.Fatalf("receipt ids dry=%q apply=%q", dry.ReceiptID, apply.ReceiptID)
	}
	if dry.DryRun != true || apply.DryRun != false || dry.Inserted != 1 || apply.Inserted != 1 ||
		dry.Updated != 1 || apply.Updated != 1 || dry.Unchanged != 0 || apply.Unchanged != 0 ||
		dry.RowsAccepted != apply.RowsAccepted || len(dry.Symbols) != 1 || len(apply.Symbols) != 1 {
		t.Fatalf("dry/apply report mismatch: dry=%+v apply=%+v", dry, apply)
	}
	ds, as := dry.Symbols[0], apply.Symbols[0]
	if ds.Symbol != as.Symbol || ds.Rows != as.Rows || ds.Inserted != as.Inserted || ds.Updated != as.Updated ||
		ds.Unchanged != as.Unchanged || ds.Total != as.Total || ds.FirstTs != as.FirstTs || ds.LastTs != as.LastTs || ds.Total != 2 {
		t.Fatalf("dry/apply symbol mismatch: dry=%+v apply=%+v", ds, as)
	}
	if ds.Meta != nil || as.Meta == nil {
		t.Fatalf("meta presence dry=%v apply=%v", ds.Meta != nil, as.Meta != nil)
	}

	// Re-running the same delivery is idempotent and predicts the same parity.
	dry2, err := svc.Run(Request{Manifest: raw, Files: map[string][]byte{path: []byte(next)}, DryRun: true})
	if err != nil {
		t.Fatalf("dry rerun: %v", err)
	}
	apply2, err := svc.Run(Request{Manifest: raw, Files: map[string][]byte{path: []byte(next)}})
	if err != nil {
		t.Fatalf("apply rerun: %v", err)
	}
	if dry2.Unchanged != 2 || apply2.Unchanged != 2 || dry2.Inserted != 0 || apply2.Inserted != 0 || dry2.Updated != 0 || apply2.Updated != 0 {
		t.Fatalf("rerun parity: dry=%+v apply=%+v", dry2, apply2)
	}
}

func TestReceiptListingValidatesEntriesAndReportsCorruption(t *testing.T) {
	svc, _, _ := newFixture(t, nil)
	man := baseUDiffManifest()
	body := udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n"
	rep, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: map[string][]byte{man.Files[0].Path: []byte(body)}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	dir := filepath.Join(svc.dataDir, "ingestions")
	validPath := filepath.Join(dir, rep.ReceiptID+".json")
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
			if err := os.WriteFile(filepath.Join(dir, rep.ReceiptID+".json"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}, "corrupt receipt"},
		{"malformed json", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, rep.ReceiptID+".json"), []byte("{"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "corrupt receipt"},
		{"missing outer id", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, rep.ReceiptID+".json"), []byte(`{}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "missing receipt_id"},
		{"invalid suffix one", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, rep.ReceiptID+"-1.json"), []byte(`{}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "invalid receipt id"},
		{"invalid suffix leading zero", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, rep.ReceiptID+"-02.json"), []byte(`{}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "invalid receipt id"},
		{"invalid suffix zero", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, rep.ReceiptID+"-0.json"), []byte(`{}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "invalid receipt id"},
		{"suffix above writer limit", func(t *testing.T) {
			name := rep.ReceiptID + "-10001.json"
			if err := os.WriteFile(filepath.Join(dir, name), []byte(`{}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "out of range"},
		{"huge suffix overflow", func(t *testing.T) {
			name := rep.ReceiptID + "-999999999999999999999999999.json"
			if err := os.WriteFile(filepath.Join(dir, name), []byte(`{}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "out of range"},
		{"symlink entry", func(t *testing.T) {
			target := filepath.Join(dir, rep.ReceiptID+".json")
			link := filepath.Join(dir, "ing-20260428T130000Z-deadbeef.json")
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}
		}, "symlink not allowed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reset()
			tc.setup(t)
			_, err := svc.Receipts()
			if err == nil || !errors.Is(err, ErrStore) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Receipts err = %v, want ErrStore containing %q", err, tc.want)
			}
		})
	}
	if _, err := svc.Receipt(rep.ReceiptID + "-99999999999999999999"); !errors.Is(err, ErrRequest) {
		t.Fatalf("direct huge suffix err = %v", err)
	}
	reset()
	if err := os.WriteFile(filepath.Join(dir, ".stale.json.123.tmp"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := svc.Receipts()
	if err != nil || len(list) != 1 {
		t.Fatalf("list after temp = %d err=%v", len(list), err)
	}
}

func TestReceiptListingOrdersSuffixesTwoTenHundred(t *testing.T) {
	svc, _, _ := newFixture(t, nil)
	dir := filepath.Join(svc.dataDir, "ingestions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	base := "ing-20260428T130000Z-a1b2c3d4"
	for _, id := range []string{base, base + "-2", base + "-10", base + "-100"} {
		raw, _ := json.Marshal(Receipt{ReceiptID: id, Report: Report{ReceiptID: id}})
		if err := os.WriteFile(filepath.Join(dir, id+".json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	list, err := svc.Receipts()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{base + "-100", base + "-10", base + "-2", base}
	if len(list) != len(want) {
		t.Fatalf("len=%d", len(list))
	}
	for i := range want {
		if list[i].ReceiptID != want[i] {
			t.Fatalf("order[%d] = %s, want %s (all=%v)", i, list[i].ReceiptID, want[i], list)
		}
	}
}

func TestReceiptListingConcurrentWithWriters(t *testing.T) {
	svc, _, _ := newFixture(t, nil)
	fixed := time.Date(2026, 4, 28, 13, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return fixed }
	man := baseUDiffManifest()
	files := map[string][]byte{man.Files[0].Path: []byte(udiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n")}
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if _, err := svc.Run(Request{Manifest: mustJSON(t, man), Files: files}); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if _, err := svc.Receipts(); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent listing/writer error: %v", err)
	}
	list, err := svc.Receipts()
	if err != nil || len(list) != 25 {
		t.Fatalf("final list = %d err=%v", len(list), err)
	}
}
