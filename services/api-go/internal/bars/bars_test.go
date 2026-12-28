package bars

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportCSVWithHeaderAndLoad(t *testing.T) {
	s := New(t.TempDir())
	csv := `ts,open,high,low,close,volume
1700000000,100,102,99,101,1000
1700000300,101,103,100,102.5,1500
1700000600,102.5,104,102,103,900
`
	res, err := s.ImportCSV("NIFTY-FUT", strings.NewReader(csv))
	if err != nil {
		t.Fatalf("ImportCSV: %v", err)
	}
	if res.Rows != 3 || res.Total != 3 || res.FirstTs != 1700000000 || res.LastTs != 1700000600 {
		t.Fatalf("unexpected result: %+v", res)
	}
	got, err := s.Load("NIFTY-FUT")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got) != 3 || got[1].Close != 102.5 || got[2].Volume != 900 {
		t.Fatalf("unexpected bars: %+v", got)
	}

	// Persisted across store instances.
	got2, err := New(s.dir).Load("NIFTY-FUT")
	if err != nil || len(got2) != 3 {
		t.Fatalf("reload from disk: %v (%d bars)", err, len(got2))
	}
}

func TestImportHeaderlessAndColumnOrder(t *testing.T) {
	s := New(t.TempDir())
	// Headerless 5-column rows (volume defaulted to 0).
	if _, err := s.ImportCSV("A", strings.NewReader("100,10,12,9,11\n200,11,13,10,12\n")); err != nil {
		t.Fatalf("headerless: %v", err)
	}
	bars, _ := s.Load("A")
	if len(bars) != 2 || bars[0].Volume != 0 || bars[1].Close != 12 {
		t.Fatalf("unexpected: %+v", bars)
	}

	// Header in different order with extra columns and a vol alias.
	csv := "date,close,volume,open,high,low,symbol\n" +
		"2026-12-28 09:15,105,500,100,106,99,NIFTY\n" +
		"2026-12-28 09:20,106,600,105,107,104,NIFTY\n"
	res, err := s.ImportCSV("B", strings.NewReader(csv))
	if err != nil {
		t.Fatalf("reordered header: %v", err)
	}
	bars, _ = s.Load("B")
	if len(bars) != 2 || bars[0].Close != 105 || bars[0].Open != 100 || bars[0].Volume != 500 {
		t.Fatalf("unexpected B: %+v", bars)
	}
	// 2026-12-28 09:15 IST == 2026-12-28 03:45 UTC == 1798429500.
	if res.FirstTs != 1798429500 || bars[1].Ts != bars[0].Ts+300 {
		t.Fatalf("IST timestamps unexpected: first=%d bars=%+v", res.FirstTs, bars)
	}
}

func TestImportMergesAndDedupesByTimestamp(t *testing.T) {
	s := New(t.TempDir())
	_, err := s.ImportCSV("X", strings.NewReader("100,10,11,9,10.5,1\n200,10.5,11.5,10,11,1\n"))
	if err != nil {
		t.Fatal(err)
	}
	// Overlap ts=200 with corrected close, add ts=300 and ts=50 earlier.
	res, err := s.ImportCSV("X", strings.NewReader("300,11,12,10.5,11.5,1\n200,10.5,11.5,10,11.25,1\n50,9,10,8.5,9.5,1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 4 || res.Rows != 3 {
		t.Fatalf("unexpected result: %+v", res)
	}
	// ts=300 and ts=50 are new; ts=200 had a corrected close → 1 updated.
	if res.Inserted != 2 || res.Updated != 1 {
		t.Fatalf("inserted/updated = %d/%d, want 2/1: %+v", res.Inserted, res.Updated, res)
	}
	// Re-importing identical rows counts neither as inserted nor updated.
	same, err := s.ImportCSV("X", strings.NewReader("200,10.5,11.5,10,11.25,1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if same.Inserted != 0 || same.Updated != 0 || same.Rows != 1 || same.Total != 4 {
		t.Fatalf("identical re-import: %+v", same)
	}
	got, _ := s.Load("X")
	if len(got) != 4 || got[0].Ts != 50 || got[1].Ts != 100 || got[2].Close != 11.25 || got[3].Ts != 300 {
		t.Fatalf("unexpected merged bars: %+v", got)
	}
}

func TestImportRejectsBadInput(t *testing.T) {
	s := New(t.TempDir())
	cases := map[string]string{
		"bad symbol":     "",
		"empty":          "ts,open,high,low,close,volume\n",
		"bad high/low":   "ts,open,high,low,close,volume\n100,10,9,11,10,1\n",
		"negative":       "ts,open,high,low,close,volume\n100,-10,11,9,-5,1\n",
		"bad number":     "ts,open,high,low,close,volume\n100,abc,11,9,10,1\n",
		"bad ts":         "ts,open,high,low,close,volume\nnotatime,10,11,9,10,1\n",
		"missing col":    "ts,open,high,low,close,volume\n100,10,11,9\n",
		"negative vol":   "ts,open,high,low,close,volume\n100,10,11,9,10,-1\n",
		"nan":            "ts,open,high,low,close,volume\n100,10,11,9,NaN,1\n",
		"header junk":    "foo,bar,baz\n1,2,3\n",
		"header missing": "ts,open,high,low\n1,2,3,4\n",
	}
	for name, csv := range cases {
		symbol := "BAD"
		if name == "bad symbol" {
			symbol = "../evil"
		}
		_, err := s.ImportCSV(symbol, strings.NewReader(csv))
		if err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	// Row-number reporting.
	_, err := s.ImportCSV("Y", strings.NewReader("ts,open,high,low,close,volume\n100,10,11,9,10,1\n200,10,11,9,-1,1\n"))
	if err == nil || !strings.Contains(err.Error(), "row 3") {
		t.Fatalf("expected row 3 error, got %v", err)
	}
	// Nothing was stored for rejected uploads.
	if _, err := s.Load("Y"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rejected import must not create store file, got %v", err)
	}
}

func TestTimestampsEpochMillisAndRFC3339(t *testing.T) {
	// epoch ms → seconds
	ts, err := parseTimestamp("1700000000123")
	if err != nil || ts != 1700000000 {
		t.Fatalf("ms: %d %v", ts, err)
	}
	// RFC3339 with zone
	ts, err = parseTimestamp("2026-12-28T09:15:00+05:30")
	if err != nil || ts != 1798429500 {
		t.Fatalf("rfc3339: %d %v", ts, err)
	}
	// naive IST == 03:45 UTC
	ts2, err := parseTimestamp("2026-12-28 09:15")
	if err != nil || ts2 != 1798429500 {
		t.Fatalf("ist: %d %v", ts2, err)
	}
}

func TestListAndStats(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if list, err := s.List(); err != nil || len(list) != 0 {
		t.Fatalf("empty list: %v %v", list, err)
	}
	_, _ = s.ImportCSV("ZZZ", strings.NewReader("100,10,11,9,10,1\n200,10,11,9,10,1\n"))
	_, _ = s.ImportCSV("AAA", strings.NewReader("300,10,11,9,10,1\n"))
	list, err := s.List()
	if err != nil || len(list) != 2 {
		t.Fatalf("List: %v %v", list, err)
	}
	if list[0].Symbol != "AAA" || list[0].Count != 1 || list[1].Symbol != "ZZZ" || list[1].Count != 2 {
		t.Fatalf("unexpected list: %+v", list)
	}
	info, err := s.Stats("ZZZ")
	if err != nil || info.Count != 2 || info.FirstTs != 100 || info.LastTs != 200 {
		t.Fatalf("Stats: %+v %v", info, err)
	}
	if _, err := s.Load("NOPE"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	// Temp files are cleaned up / not visible.
	entries, _ := os.ReadDir(filepath.Join(dir))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}
}
