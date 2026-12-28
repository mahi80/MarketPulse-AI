package httpapi

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const ingestUDiffHeader = "TradDt,TckrSymb,SctySrs,OpnPric,HghPric,LwPric,ClsPric,TtlTradgVol,FinInstrmNm\n"

func ingestManifest() map[string]any {
	return map[string]any{
		"manifest_version": 1,
		"source":           "nse-bhavcopy-fixture",
		"dataset":          "eod-cash",
		"licence":          "test-only-not-a-licence",
		"entitlement":      "delayed-eod",
		"as_of":            "2026-04-27 18:00",
		"exchange":         "NSE",
		"format":           "nse-udiff-eod",
		"filters":          []map[string]any{{"column": "SctySrs", "values": []string{"EQ"}}},
		"files":            []map[string]any{{"path": "bhavcopy_20260427.csv"}},
	}
}

func postMultipart(t *testing.T, h http.Handler, path string, manifest any, manifestAsFile bool, files map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode manifest: %v", err)
	}
	if manifestAsFile {
		fw, err := mw.CreateFormFile("manifest", "manifest.json")
		if err != nil {
			t.Fatalf("manifest part: %v", err)
		}
		if _, err := fw.Write(raw); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
	} else if err := mw.WriteField("manifest", string(raw)); err != nil {
		t.Fatalf("manifest field: %v", err)
	}
	for name, content := range files {
		fw, err := mw.CreateFormFile("files", name)
		if err != nil {
			t.Fatalf("file part: %v", err)
		}
		if _, err := fw.Write([]byte(content)); err != nil {
			t.Fatalf("write file: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

type ingestReport struct {
	DryRun          bool   `json:"dry_run"`
	ReceiptID       string `json:"receipt_id"`
	SessionCloseIST string `json:"session_close_ist"`
	RowsAccepted    int    `json:"rows_accepted"`
	Inserted        int    `json:"inserted"`
	Updated         int    `json:"updated"`
	Unchanged       int    `json:"unchanged"`
	Symbols         []struct {
		Symbol string `json:"symbol"`
		Meta   *struct {
			Source      string `json:"source"`
			Fingerprint string `json:"fingerprint"`
		} `json:"meta"`
	} `json:"symbols"`
}

func decodeIngestReport(t *testing.T, rec *httptest.ResponseRecorder) ingestReport {
	t.Helper()
	var rep ingestReport
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode report: %v (body %s)", err, rec.Body.String())
	}
	return rep
}

func TestIngestionHTTPLifecycle(t *testing.T) {
	s, auditBuf := serverWithBacktester(t, nil)
	h := s.Handler()
	csv := ingestUDiffHeader +
		"2026-04-27,RELIANCE,EQ,2850,2900,2840,2890.50,5000000,Reliance Industries\n" +
		"2026-04-27,TCS,EQ,3800,3850,3790,3820,200000,Tata Consultancy Services\n"
	files := map[string]string{"bhavcopy_20260427.csv": csv}

	// Dry run validates and plans without writing.
	rec := postMultipart(t, h, "/api/v1/ingestions?dry_run=true", ingestManifest(), false, files)
	if rec.Code != http.StatusOK {
		t.Fatalf("dry run: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	dry := decodeIngestReport(t, rec)
	if !dry.DryRun || dry.ReceiptID != "" || dry.SessionCloseIST != "15:30" || dry.Inserted != 2 || len(dry.Symbols) != 2 {
		t.Fatalf("dry report: %+v", dry)
	}
	rec = do(t, h, http.MethodGet, "/api/v1/bars")
	var barsList struct {
		Symbols []any `json:"symbols"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &barsList); err != nil || len(barsList.Symbols) != 0 {
		t.Fatalf("dry run wrote bars: %s", rec.Body.String())
	}
	if !strings.Contains(auditBuf.String(), `"action":"dataset_ingest_planned"`) {
		t.Fatalf("audit missing planned event: %s", auditBuf.String())
	}

	// Apply: bars with provenance, receipt and audit event.
	rec = postMultipart(t, h, "/api/v1/ingestions", ingestManifest(), false, files)
	if rec.Code != http.StatusOK {
		t.Fatalf("apply: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rep := decodeIngestReport(t, rec)
	if rep.DryRun || rep.ReceiptID == "" || rep.Inserted != 2 || rep.Updated != 0 || rep.Unchanged != 0 ||
		len(rep.Symbols) != 2 || rep.Symbols[0].Meta == nil || rep.Symbols[0].Meta.Source != "nse-bhavcopy-fixture" ||
		len(rep.Symbols[0].Meta.Fingerprint) != 64 {
		t.Fatalf("apply report: %+v", rep)
	}

	rec = do(t, h, http.MethodGet, "/api/v1/bars/RELIANCE")
	if rec.Code != http.StatusOK {
		t.Fatalf("stored bars: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var stored struct {
		Count int `json:"count"`
		Bars  []struct {
			Ts    int64   `json:"ts"`
			Close float64 `json:"close"`
		} `json:"bars"`
		Meta struct {
			Source      string `json:"source"`
			Licence     string `json:"licence"`
			Entitlement string `json:"entitlement"`
			AsOf        string `json:"as_of"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &stored); err != nil {
		t.Fatalf("decode stored bars: %v", err)
	}
	if stored.Count != 1 || stored.Bars[0].Ts != 1777284000 || stored.Bars[0].Close != 2890.5 ||
		stored.Meta.Source != "nse-bhavcopy-fixture" || stored.Meta.Licence != "test-only-not-a-licence" ||
		stored.Meta.Entitlement != "delayed-eod" || stored.Meta.AsOf != "2026-04-27T12:30:00Z" {
		t.Fatalf("stored RELIANCE: %+v", stored)
	}

	rec = do(t, h, http.MethodGet, "/api/v1/ingestions")
	if rec.Code != http.StatusOK {
		t.Fatalf("receipts list: status = %d", rec.Code)
	}
	var list struct {
		Ingestions []struct {
			ReceiptID string `json:"receipt_id"`
			Source    string `json:"source"`
			Format    string `json:"format"`
			Symbols   int    `json:"symbols"`
			Inserted  int    `json:"inserted"`
		} `json:"ingestions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode receipts: %v", err)
	}
	if len(list.Ingestions) != 1 || list.Ingestions[0].ReceiptID != rep.ReceiptID ||
		list.Ingestions[0].Source != "nse-bhavcopy-fixture" || list.Ingestions[0].Format != "nse-udiff-eod" ||
		list.Ingestions[0].Symbols != 2 || list.Ingestions[0].Inserted != 2 {
		t.Fatalf("receipts list: %+v", list)
	}

	rec = do(t, h, http.MethodGet, "/api/v1/ingestions/"+rep.ReceiptID)
	if rec.Code != http.StatusOK {
		t.Fatalf("receipt get: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var receipt struct {
		ReceiptID string `json:"receipt_id"`
		Actor     string `json:"actor"`
		Manifest  struct {
			Source string `json:"source"`
		} `json:"manifest"`
		Report struct {
			Inserted int `json:"inserted"`
		} `json:"report"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &receipt); err != nil {
		t.Fatalf("decode receipt: %v", err)
	}
	if receipt.ReceiptID != rep.ReceiptID || receipt.Actor != "api" || receipt.Manifest.Source != "nse-bhavcopy-fixture" ||
		receipt.Report.Inserted != 2 {
		t.Fatalf("receipt: %+v", receipt)
	}
	if !strings.Contains(auditBuf.String(), `"action":"dataset_ingested"`) || !strings.Contains(auditBuf.String(), rep.ReceiptID) {
		t.Fatalf("audit missing ingested event: %s", auditBuf.String())
	}

	// Re-apply with the manifest uploaded as a file part: idempotent, new receipt.
	rec = postMultipart(t, h, "/api/v1/ingestions", ingestManifest(), true, files)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-apply: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rep2 := decodeIngestReport(t, rec)
	if rep2.Inserted != 0 || rep2.Updated != 0 || rep2.Unchanged != 2 || rep2.ReceiptID == rep.ReceiptID {
		t.Fatalf("re-apply report: %+v", rep2)
	}
}

func TestIngestionHTTPErrors(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()
	goodFiles := map[string]string{
		"bhavcopy_20260427.csv": ingestUDiffHeader + "2026-04-27,RELIANCE,EQ,100,101,99,100,10,x\n",
	}
	expect400 := func(name string, rec *httptest.ResponseRecorder, needle string) {
		t.Helper()
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (body %s)", name, rec.Code, rec.Body.String())
		}
		var body struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || !strings.Contains(body.Error, needle) {
			t.Fatalf("%s: error = %q, want containing %q", name, body.Error, needle)
		}
	}

	// Row failing validation (weekend date).
	badSunday := map[string]string{
		"bhavcopy_20260427.csv": ingestUDiffHeader + "2026-04-26,RELIANCE,EQ,100,101,99,100,10,x\n",
	}
	expect400("weekend row", postMultipart(t, h, "/api/v1/ingestions", ingestManifest(), false, badSunday),
		"2026-04-26 is not a trading session (weekend)")

	// Manifest with an unknown exchange.
	m := ingestManifest()
	m["exchange"] = "NYSE"
	expect400("bad exchange", postMultipart(t, h, "/api/v1/ingestions", m, false, goodFiles),
		"exchange must be NSE, BSE or MCX")

	// Manifest referencing a file that was not uploaded.
	expect400("missing file", postMultipart(t, h, "/api/v1/ingestions", ingestManifest(), false, nil),
		`file "bhavcopy_20260427.csv" was not provided`)

	// Bad dry_run value.
	expect400("bad dry_run", postMultipart(t, h, "/api/v1/ingestions?dry_run=maybe", ingestManifest(), false, goodFiles),
		"'dry_run' must be true or false")

	// Non-multipart body.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ingestions", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	expect400("not multipart", rec, "expected multipart/form-data")

	// Multipart body without a manifest part.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/ingestions", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	expect400("missing manifest", rec, "missing 'manifest' part")

	// Receipt lookups.
	expect400("bad receipt id", do(t, h, http.MethodGet, "/api/v1/ingestions/not-an-id"), "invalid receipt id")
	rec = do(t, h, http.MethodGet, "/api/v1/ingestions/ing-20260101T000000Z-deadbeef")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown receipt: status = %d, want 404", rec.Code)
	}
}
