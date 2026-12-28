package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/instruments"
)

type instrumentListResponse struct {
	Instruments []instruments.Instrument `json:"instruments"`
	Count       int                      `json:"count"`
	SeedVersion string                   `json:"seed_version"`
}

func TestInstrumentsListFilters(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()

	rec := do(t, h, http.MethodGet, "/api/v1/instruments")
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	var all instrumentListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &all); err != nil {
		t.Fatal(err)
	}
	if all.Count != len(instruments.Builtins()) || len(all.Instruments) != all.Count || all.SeedVersion != instruments.SeedVersion {
		t.Fatalf("unexpected list meta: count=%d len=%d seed=%q", all.Count, len(all.Instruments), all.SeedVersion)
	}

	// exchange filter
	rec = do(t, h, http.MethodGet, "/api/v1/instruments?exchange=bse")
	var bse instrumentListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &bse); err != nil {
		t.Fatal(err)
	}
	if bse.Count != 3 {
		t.Fatalf("bse count = %d, want 3", bse.Count)
	}
	for _, in := range bse.Instruments {
		if in.Exchange != "BSE" {
			t.Fatalf("non-BSE row: %+v", in)
		}
	}

	// type + exchange filter
	rec = do(t, h, http.MethodGet, "/api/v1/instruments?exchange=NSE&type=index")
	var nseIdx instrumentListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &nseIdx); err != nil {
		t.Fatal(err)
	}
	if nseIdx.Count != 5 {
		t.Fatalf("nse index count = %d, want 5", nseIdx.Count)
	}
	for _, in := range nseIdx.Instruments {
		if in.Exchange != "NSE" || in.Type != "index" || in.Segment != "INDEX" {
			t.Fatalf("filtered row: %+v", in)
		}
	}

	// MCX commodity filter
	rec = do(t, h, http.MethodGet, "/api/v1/instruments?exchange=mcx&type=commodity")
	var mcx instrumentListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &mcx); err != nil {
		t.Fatal(err)
	}
	if mcx.Count != 10 {
		t.Fatalf("mcx commodity count = %d, want 10", mcx.Count)
	}
	for _, in := range mcx.Instruments {
		if in.Exchange != "MCX" || in.Type != "commodity" || in.Segment != "COMMODITY" || in.LotSize <= 0 {
			t.Fatalf("mcx row: %+v", in)
		}
	}

	// free-text q matches symbol / name / aliases / isin
	rec = do(t, h, http.MethodGet, "/api/v1/instruments?q=bank")
	var bank instrumentListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &bank); err != nil {
		t.Fatal(err)
	}
	syms := map[string]bool{}
	for _, in := range bank.Instruments {
		syms[in.Symbol] = true
	}
	for _, want := range []string{"BANKNIFTY", "BANKEX", "HDFCBANK", "ICICIBANK", "AXISBANK"} {
		if !syms[want] {
			t.Fatalf("q=bank missing %s (got %v)", want, syms)
		}
	}
	if syms["NIFTY"] {
		t.Fatalf("q=bank should not include NIFTY")
	}
	rec = do(t, h, http.MethodGet, "/api/v1/instruments?q=ine002a01018")
	var isin instrumentListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &isin); err != nil {
		t.Fatal(err)
	}
	if isin.Count != 1 || isin.Instruments[0].Symbol != "RELIANCE" {
		t.Fatalf("q=isin: %+v", isin)
	}

	// underlying filter with no matches
	rec = do(t, h, http.MethodGet, "/api/v1/instruments?underlying=NIFTY")
	var none instrumentListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &none); err != nil {
		t.Fatal(err)
	}
	if none.Count != 0 || len(none.Instruments) != 0 {
		t.Fatalf("underlying filter: %+v", none)
	}

	// invalid filters
	for _, path := range []string{
		"/api/v1/instruments?exchange=NYSE",
		"/api/v1/instruments?type=etf",
		"/api/v1/instruments?status=paused",
	} {
		if rec := do(t, h, http.MethodGet, path); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", path, rec.Code)
		}
	}
}

func TestInstrumentsGetAndErrors(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()

	rec := do(t, h, http.MethodGet, "/api/v1/instruments/nifty")
	if rec.Code != http.StatusOK {
		t.Fatalf("get nifty: %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Instrument instruments.Instrument `json:"instrument"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Instrument.Symbol != "NIFTY" || got.Instrument.LotSize != 65 || !got.Instrument.Builtin || got.Instrument.Exchange != "NSE" {
		t.Fatalf("nifty: %+v", got.Instrument)
	}

	rec = do(t, h, http.MethodGet, "/api/v1/instruments/gold")
	if rec.Code != http.StatusOK {
		t.Fatalf("get gold: %d %s", rec.Code, rec.Body.String())
	}
	var gold struct {
		Instrument instruments.Instrument `json:"instrument"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gold); err != nil {
		t.Fatal(err)
	}
	if gold.Instrument.Symbol != "GOLD" || gold.Instrument.Exchange != "MCX" || gold.Instrument.Type != "commodity" ||
		gold.Instrument.Segment != "COMMODITY" || gold.Instrument.LotSize != 100 || gold.Instrument.TickSize != 1 || !gold.Instrument.Builtin {
		t.Fatalf("gold: %+v", gold.Instrument)
	}

	if rec := do(t, h, http.MethodGet, "/api/v1/instruments/NOPE"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, http.MethodGet, "/api/v1/instruments/-bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid symbol: %d %s", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/instruments/NIFTY", strings.NewReader("{}"))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PATCH: %d, want 405", rec.Code)
	}
}

func TestInstrumentsCreateReplaceDelete(t *testing.T) {
	s, auditBuf := serverWithBacktester(t, nil)
	h := s.Handler()

	// Create a custom future; spoofed managed fields must be ignored.
	body := `{"symbol":"banknifty-fut","name":"Bank Nifty Futures (continuous)","exchange":"nse","type":"future","underlying":"banknifty","lot_size":30,` +
		`"segment":"OPTIONS","source":"seed:fake","builtin":true,"created_at":"1999-01-01T00:00:00Z"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/instruments", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Instrument instruments.Instrument `json:"instrument"`
		Created    bool                   `json:"created"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	ci := created.Instrument
	if !created.Created || ci.Symbol != "BANKNIFTY-FUT" || ci.Segment != "FUTURES" || ci.Source != "user" || ci.Builtin {
		t.Fatalf("created instrument: %+v", created)
	}
	if ci.TickSize != 0.05 || ci.Currency != "INR" || ci.Status != "active" || ci.Underlying != "BANKNIFTY" {
		t.Fatalf("created defaults: %+v", ci)
	}
	if ci.CreatedAt == "" || ci.CreatedAt == "1999-01-01T00:00:00Z" || ci.CreatedAt != ci.UpdatedAt {
		t.Fatalf("created timestamps: %q / %q", ci.CreatedAt, ci.UpdatedAt)
	}
	if !strings.Contains(auditBuf.String(), `"action":"instrument_saved"`) || !strings.Contains(auditBuf.String(), "created=true") {
		t.Fatalf("audit missing instrument_saved create: %s", auditBuf.String())
	}

	// Replace: 200, created=false, created_at preserved.
	body2 := `{"symbol":"BANKNIFTY-FUT","name":"Bank Nifty Futures","exchange":"NSE","type":"future","underlying":"BANKNIFTY","lot_size":30}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/instruments", strings.NewReader(body2))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("replace: %d %s", rec.Code, rec.Body.String())
	}
	var replaced struct {
		Instrument instruments.Instrument `json:"instrument"`
		Created    bool                   `json:"created"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &replaced); err != nil {
		t.Fatal(err)
	}
	if replaced.Created || replaced.Instrument.Name != "Bank Nifty Futures" || replaced.Instrument.CreatedAt != ci.CreatedAt {
		t.Fatalf("replace result: %+v", replaced)
	}
	if !strings.Contains(auditBuf.String(), "created=false") {
		t.Fatalf("audit missing replace: %s", auditBuf.String())
	}

	// Filterable by underlying + type.
	rec = do(t, h, http.MethodGet, "/api/v1/instruments?underlying=BANKNIFTY&type=future")
	var filtered instrumentListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &filtered); err != nil {
		t.Fatal(err)
	}
	if filtered.Count != 1 || filtered.Instruments[0].Symbol != "BANKNIFTY-FUT" {
		t.Fatalf("filtered custom: %+v", filtered)
	}

	// Create a custom MCX commodity contract; segment is derived as COMMODITY.
	comBody := `{"symbol":"crudeoil-2027-fut","name":"Crude Oil Jan 2027 Futures","exchange":"mcx","type":"commodity","lot_size":100,"tick_size":1}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/instruments", strings.NewReader(comBody))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create commodity: %d %s", rec.Code, rec.Body.String())
	}
	var com struct {
		Instrument instruments.Instrument `json:"instrument"`
		Created    bool                   `json:"created"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &com); err != nil {
		t.Fatal(err)
	}
	if !com.Created || com.Instrument.Exchange != "MCX" || com.Instrument.Segment != "COMMODITY" || com.Instrument.LotSize != 100 || com.Instrument.TickSize != 1 {
		t.Fatalf("created commodity: %+v", com)
	}
	// Built-in commodity contracts are protected too.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/instruments", strings.NewReader(
		`{"symbol":"GOLD","name":"Spoof","exchange":"MCX","type":"commodity","lot_size":1}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("overwrite builtin commodity: %d %s, want 409", rec.Code, rec.Body.String())
	}

	// Built-in symbols are protected on save and delete.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/instruments", strings.NewReader(
		`{"symbol":"NIFTY","name":"Hacked","exchange":"NSE","type":"index","lot_size":1}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("overwrite builtin: %d %s, want 409", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, http.MethodDelete, "/api/v1/instruments/NIFTY"); rec.Code != http.StatusConflict {
		t.Fatalf("delete builtin: %d %s, want 409", rec.Code, rec.Body.String())
	}

	// Delete custom, then 404.
	rec = do(t, h, http.MethodDelete, "/api/v1/instruments/banknifty-fut")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":"BANKNIFTY-FUT"`) {
		t.Fatalf("delete custom: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(auditBuf.String(), `"action":"instrument_deleted"`) {
		t.Fatalf("audit missing instrument_deleted: %s", auditBuf.String())
	}
	if rec := do(t, h, http.MethodGet, "/api/v1/instruments/BANKNIFTY-FUT"); rec.Code != http.StatusNotFound {
		t.Fatalf("get deleted: %d, want 404", rec.Code)
	}
	if rec := do(t, h, http.MethodDelete, "/api/v1/instruments/BANKNIFTY-FUT"); rec.Code != http.StatusNotFound {
		t.Fatalf("delete again: %d, want 404", rec.Code)
	}
	if rec := do(t, h, http.MethodDelete, "/api/v1/instruments/-bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("delete invalid symbol: %d, want 400", rec.Code)
	}
}

func TestInstrumentsSaveRejectsBadBodies(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()

	cases := map[string]string{
		"malformed json":   `{`,
		"two objects":      `{}{}`,
		"unknown field":    `{"symbol":"X1","name":"X One","exchange":"NSE","type":"equity","foo":1}`,
		"bad type":         `{"symbol":"X1","name":"X One","exchange":"NSE","type":"etf"}`,
		"bad exchange":     `{"symbol":"X1","name":"X One","exchange":"NYSE","type":"equity"}`,
		"equity on mcx":    `{"symbol":"X1","name":"X One","exchange":"MCX","type":"equity"}`,
		"commodity on nse": `{"symbol":"X1","name":"X One","exchange":"NSE","type":"commodity","lot_size":100}`,
		"option no chain":  `{"symbol":"X1","name":"X One","exchange":"NSE","type":"option","underlying":"NIFTY","lot_size":65}`,
		"bad symbol":       `{"symbol":"../x","name":"Bad","exchange":"NSE","type":"equity"}`,
		"missing name":     `{"symbol":"X1","exchange":"NSE","type":"equity"}`,
	}
	for name, body := range cases {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/instruments", strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, body = %s (want 400)", name, rec.Code, rec.Body.String())
		}
	}
}
