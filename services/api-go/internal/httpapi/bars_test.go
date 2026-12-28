package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
