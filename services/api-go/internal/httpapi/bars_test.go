package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
)

func TestBarsImportListGet(t *testing.T) {
	s, auditBuf := serverWithBacktester(t, nil)
	h := s.Handler()

	csv := "time,open,high,low,close,volume\n" +
		"2026-12-28 09:15,100,101,99,100.5,10\n" +
		"2026-12-28 09:20,100.5,102,100,101.5,12\n"
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bars/import?symbol=NIFTY-FUT", strings.NewReader(csv))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var res struct {
		Symbol string `json:"symbol"`
		Rows   int    `json:"rows"`
		Total  int    `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Symbol != "NIFTY-FUT" || res.Rows != 2 || res.Total != 2 {
		t.Fatalf("unexpected import result: %+v", res)
	}
	if !strings.Contains(auditBuf.String(), `"action":"bars_imported"`) {
		t.Fatalf("audit event missing: %s", auditBuf.String())
	}

	// List
	rec = do(t, h, http.MethodGet, "/api/v1/bars")
	var list struct {
		Symbols []struct {
			Symbol string `json:"symbol"`
			Count  int    `json:"count"`
		} `json:"symbols"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || len(list.Symbols) != 1 || list.Symbols[0].Symbol != "NIFTY-FUT" || list.Symbols[0].Count != 2 {
		t.Fatalf("unexpected list: code=%d %+v %s", rec.Code, list, rec.Body.String())
	}

	// Get
	rec = do(t, h, http.MethodGet, "/api/v1/bars/NIFTY-FUT")
	var got struct {
		Symbol string `json:"symbol"`
		Count  int    `json:"count"`
		Bars   []struct {
			Close float64 `json:"close"`
		} `json:"bars"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || got.Count != 2 || got.Bars[1].Close != 101.5 {
		t.Fatalf("unexpected get: code=%d %+v", rec.Code, got)
	}

	// Missing symbol → 404
	if rec := do(t, h, http.MethodGet, "/api/v1/bars/NOPE"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing symbol: status = %d, want 404", rec.Code)
	}
}

func TestBarsImportErrors(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()

	// Missing symbol query param.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/bars/import", strings.NewReader("100,10,11,9,10,1\n"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("no symbol: status = %d, want 400", rec.Code)
	}

	// Invalid symbol (path traversal attempt).
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bars/import?symbol=..%2Fevil", strings.NewReader("100,10,11,9,10,1\n"))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad symbol: status = %d, want 400", rec.Code)
	}

	// Bad CSV row.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/bars/import?symbol=X", strings.NewReader("ts,open,high,low,close,volume\n1,10,9,11,10,1\n"))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "row 2") {
		t.Fatalf("bad csv: status = %d body = %s", rec.Code, rec.Body.String())
	}

	// Invalid symbol on GET → 400.
	if rec := do(t, h, http.MethodGet, "/api/v1/bars/bad%20symbol"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad get symbol: status = %d, want 400", rec.Code)
	}
}

func TestBarsImportProvenance(t *testing.T) {
	s, auditBuf := serverWithBacktester(t, nil)
	h := s.Handler()

	csvBody := "ts,open,high,low,close,volume\n" +
		"1700000000,100,102,99,101,1000\n" +
		"1700000300,101,103,100,102.5,1500\n"

	importCSV := func(query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bars/import?"+query, strings.NewReader(csvBody))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Import with full provenance.
	rec := importCSV("symbol=NIFTY-PROV&source=nse-bhavcopy-eod&dataset=EOD&licence=personal-research-only&entitlement=delayed-eod&as_of=2026-12-27")
	if rec.Code != http.StatusOK {
		t.Fatalf("provenance import: status = %d body = %s", rec.Code, rec.Body.String())
	}
	var res bars.ImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	m := res.Meta
	if m.Source != "nse-bhavcopy-eod" || m.Dataset != "EOD" || m.Licence != "personal-research-only" ||
		m.Entitlement != "delayed-eod" || m.AsOf != "2026-12-26T18:30:00Z" {
		t.Fatalf("import meta = %+v", m)
	}
	if len(m.Fingerprint) != 64 || m.Bars != 2 || m.FirstTs != 1700000000 || m.LastTs != 1700000300 {
		t.Fatalf("import meta computed fields = %+v", m)
	}
	if _, err := time.Parse(time.RFC3339, m.ImportedAt); err != nil {
		t.Fatalf("imported_at %q not RFC3339: %v", m.ImportedAt, err)
	}

	// GET returns bars + meta.
	rec = do(t, h, http.MethodGet, "/api/v1/bars/NIFTY-PROV")
	if rec.Code != http.StatusOK {
		t.Fatalf("get: status = %d", rec.Code)
	}
	var got struct {
		Count int       `json:"count"`
		Meta  bars.Meta `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Count != 2 || got.Meta != m {
		t.Fatalf("get meta = %+v, want %+v", got.Meta, m)
	}

	// List entries carry meta; legacy import without params gets defaults.
	rec = importCSV("symbol=NIFTY-PLAIN")
	if rec.Code != http.StatusOK {
		t.Fatalf("plain import: status = %d body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"source":"unspecified"`) {
		t.Fatalf("plain import missing default source: %s", rec.Body.String())
	}
	rec = do(t, h, http.MethodGet, "/api/v1/bars")
	var list struct {
		Symbols []bars.SymbolInfo `json:"symbols"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Symbols) != 2 {
		t.Fatalf("list = %+v", list)
	}
	for _, sym := range list.Symbols {
		if sym.Meta == nil {
			t.Fatalf("list entry %s missing meta", sym.Symbol)
		}
		switch sym.Symbol {
		case "NIFTY-PROV":
			if sym.Meta.Source != "nse-bhavcopy-eod" || sym.Meta.Licence != "personal-research-only" {
				t.Fatalf("list meta for NIFTY-PROV = %+v", sym.Meta)
			}
		case "NIFTY-PLAIN":
			if sym.Meta.Source != bars.SourceUnspecified || sym.Meta.Licence != bars.LicenceUnspecified {
				t.Fatalf("list meta for NIFTY-PLAIN = %+v", sym.Meta)
			}
		default:
			t.Fatalf("unexpected symbol %s", sym.Symbol)
		}
	}

	// Invalid provenance rejects the import.
	if rec := importCSV("symbol=BADASOF&as_of=yesterday"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "as_of") {
		t.Fatalf("bad as_of: status = %d body = %s", rec.Code, rec.Body.String())
	}
	long := strings.Repeat("s", 81)
	if rec := importCSV("symbol=BADSRC&source=" + long); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "source") {
		t.Fatalf("long source: status = %d body = %s", rec.Code, rec.Body.String())
	}
	if _, err := s.bars.Load("BADASOF"); err == nil {
		t.Fatalf("rejected import should not create bars")
	}

	// Audit records the source.
	if !strings.Contains(auditBuf.String(), "source=nse-bhavcopy-eod") {
		t.Fatalf("audit missing source: %s", auditBuf.String())
	}
}
