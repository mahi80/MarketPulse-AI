package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/watchlists"
)

const (
	tenantAToken   = "tenant-a-session-token"
	tenantBToken   = "tenant-b-session-token"
	tenantBadToken = "tenant-bad-session-token"
)

func tenantTestContexts() (accounts.AuthContext, accounts.AuthContext) {
	a := testAccountContext(accounts.RoleOwner)
	b := testAccountContext(accounts.RoleOwner)
	b.User.ID = "usr-20261228T100000Z-cccccccc"
	b.User.Email = "beta@example.com"
	b.User.Name = "Beta"
	b.Tenant = accounts.Tenant{
		ID:        "ten-20261228T100000Z-cccccccc",
		Name:      "Beta",
		CreatedAt: a.Tenant.CreatedAt,
	}
	b.Role = accounts.RoleOwner
	b.Memberships = []accounts.Membership{{
		TenantID:   b.Tenant.ID,
		TenantName: b.Tenant.Name,
		Role:       accounts.RoleOwner,
		JoinedAt:   a.Tenant.CreatedAt,
	}}
	return a, b
}

func newTenantIsolationServer(t *testing.T) (*Server, http.Handler, accounts.AuthContext, accounts.AuthContext) {
	t.Helper()
	a, b := tenantTestContexts()
	ist := time.FixedZone("IST", 19800)
	entryTs := time.Date(2026, 4, 27, 9, 20, 5, 0, ist).Unix()
	exitTs := time.Date(2026, 4, 27, 15, 20, 5, 0, ist).Unix()
	bt := &fakeBacktester{report: &engine.Report{
		FinalEquity: 201234.5,
		Trades: []engine.Trade{{
			EntryTs: entryTs, EntryPrice: 101, ExitTs: exitTs, ExitPrice: 105.5,
			Qty: 10, GrossPnl: 45, Costs: 24.72, NetPnl: 20.28,
		}},
		TotalCosts: 24.72,
		CostBreakdown: engine.CostBreakdown{
			Brokerage: 12, STT: 2, ExchangeTxn: 4, StampDuty: 1, SEBIFee: 0.2, GST: 2.52,
		},
		EquityCurve: [][2]float64{{100, 200000}, {200, 200100}},
	}}
	cfg := config.Config{
		Env:              "test",
		Version:          "test",
		DataDir:          t.TempDir(),
		AllowMultiTenant: true,
	}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	s, err := New(cfg, log, audit.New(io.Discard), bt)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	bad := a
	bad.Tenant = accounts.Tenant{ID: "../escape", Name: "Invalid", CreatedAt: a.Tenant.CreatedAt}
	bad.Memberships = []accounts.Membership{{
		TenantID: bad.Tenant.ID, TenantName: bad.Tenant.Name, Role: accounts.RoleOwner, JoinedAt: a.Tenant.CreatedAt,
	}}
	store := &fakeAccountStore{
		countTenantsFn: func(context.Context) (int, error) { return 2, nil },
		soleTenantFn:   func(context.Context) (string, error) { return a.Tenant.ID, nil },
		sessionFn: func(_ context.Context, token string) (accounts.AuthContext, error) {
			switch token {
			case tenantAToken:
				return a, nil
			case tenantBToken:
				return b, nil
			case tenantBadToken:
				return bad, nil
			}
			return accounts.AuthContext{}, accounts.ErrUnauthenticated
		},
	}
	s.accounts = store
	return s, s.Handler(), a, b
}

func tenantJSONReq(t *testing.T, h http.Handler, method, path, token string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var raw string
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encode body: %v", err)
		}
		raw = string(b)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(raw))
	if raw != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func tenantRawReq(t *testing.T, h http.Handler, method, path, token, contentType string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func tenantPostMultipart(t *testing.T, h http.Handler, path, token string, manifest any, files map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode manifest: %v", err)
	}
	if err := mw.WriteField("manifest", string(raw)); err != nil {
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
	return tenantRawReq(t, h, http.MethodPost, path, token, mw.FormDataContentType(), &buf, nil)
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, want int, label string) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("%s: status = %d, want %d, body = %s", label, rec.Code, want, rec.Body.String())
	}
}

func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.Type().IsRegular() {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return files
}

func TestTenantScopedFileStoresIsolateWorkspaces(t *testing.T) {
	s, h, tenantA, tenantB := newTenantIsolationServer(t)
	dataDir := s.cfg.DataDir

	// Seed an unscoped legacy root watchlist. It must stay invisible to every
	// workspace and must never be silently assigned to a tenant.
	legacyRoot, err := s.rootStores.watchlists.Create(watchlists.CreateInput{
		Name: "Legacy Root", Symbols: []string{"RELIANCE"},
	})
	if err != nil {
		t.Fatalf("seed legacy root watchlist: %v", err)
	}

	// --- Bars (bulk CSV import) -------------------------------------------
	barsCSV := "time,open,high,low,close,volume\n" +
		"2026-12-28 09:15,100,101,99,100.5,10\n" +
		"2026-12-28 09:20,100.5,102,100,101.5,12\n" +
		"2026-12-28 09:25,101.5,103,101,102.5,11\n" +
		"2026-12-28 09:30,102.5,104,102,103.5,15\n"
	rec := tenantRawReq(t, h, http.MethodPost, "/api/v1/bars/import?symbol=RELIANCE", tenantAToken, "text/csv", strings.NewReader(barsCSV), nil)
	wantStatus(t, rec, http.StatusOK, "tenant A bars import")
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/bars/RELIANCE", tenantAToken, nil, nil), http.StatusOK, "tenant A bars get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/bars/RELIANCE", tenantBToken, nil, nil), http.StatusNotFound, "tenant B bars get")
	var barsListB struct {
		Symbols []json.RawMessage `json:"symbols"`
	}
	rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/bars", tenantBToken, nil, nil)
	wantStatus(t, rec, http.StatusOK, "tenant B bars list")
	if err := json.Unmarshal(rec.Body.Bytes(), &barsListB); err != nil || len(barsListB.Symbols) != 0 {
		t.Fatalf("tenant B bars list leaked: err=%v body=%s", err, rec.Body.String())
	}

	// --- Ingestion (multipart manifest + bhavcopy) ------------------------
	ingestCSV := ingestUDiffHeader +
		"2026-04-27,RELIANCE,EQ,2850,2900,2840,2890.50,5000000,Reliance Industries\n" +
		"2026-04-27,TCS,EQ,3800,3850,3790,3820,200000,Tata Consultancy Services\n"
	rec = tenantPostMultipart(t, h, "/api/v1/ingestions", tenantAToken, ingestManifest(), map[string]string{
		"bhavcopy_20260427.csv": ingestCSV,
	})
	wantStatus(t, rec, http.StatusOK, "tenant A ingestion apply")
	var ingestReport struct {
		ReceiptID string `json:"receipt_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ingestReport); err != nil || ingestReport.ReceiptID == "" {
		t.Fatalf("decode ingestion report: err=%v body=%s", err, rec.Body.String())
	}
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/ingestions/"+ingestReport.ReceiptID, tenantAToken, nil, nil), http.StatusOK, "tenant A receipt get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/ingestions/"+ingestReport.ReceiptID, tenantBToken, nil, nil), http.StatusNotFound, "tenant B receipt get")
	var ingestListB struct {
		Ingestions []json.RawMessage `json:"ingestions"`
	}
	rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/ingestions", tenantBToken, nil, nil)
	wantStatus(t, rec, http.StatusOK, "tenant B receipt list")
	if err := json.Unmarshal(rec.Body.Bytes(), &ingestListB); err != nil || len(ingestListB.Ingestions) != 0 {
		t.Fatalf("tenant B ingestion list leaked: err=%v body=%s", err, rec.Body.String())
	}

	// --- Watchlists -------------------------------------------------------
	rec = tenantJSONReq(t, h, http.MethodPost, "/api/v1/watchlists", tenantAToken, map[string]any{
		"name": "Alpha Focus", "symbols": []string{"NIFTY", "RELIANCE"},
	}, nil)
	wantStatus(t, rec, http.StatusCreated, "tenant A watchlist create")
	wlA := decodeWatchlist(t, rec)
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/watchlists/"+wlA.ID, tenantAToken, nil, nil), http.StatusOK, "tenant A watchlist get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/watchlists/"+wlA.ID, tenantBToken, nil, nil), http.StatusNotFound, "tenant B watchlist get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodPut, "/api/v1/watchlists/"+wlA.ID, tenantBToken, map[string]any{
		"name": "Hijacked", "symbols": []string{"INFY"},
	}, nil), http.StatusNotFound, "tenant B watchlist update")
	wantStatus(t, tenantJSONReq(t, h, http.MethodDelete, "/api/v1/watchlists/"+wlA.ID, tenantBToken, nil, nil), http.StatusNotFound, "tenant B watchlist delete")

	var wlListB struct {
		Watchlists []watchlists.Watchlist `json:"watchlists"`
		Count      int                    `json:"count"`
	}
	rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/watchlists", tenantBToken, nil, nil)
	wantStatus(t, rec, http.StatusOK, "tenant B watchlist list")
	if err := json.Unmarshal(rec.Body.Bytes(), &wlListB); err != nil {
		t.Fatalf("decode tenant B watchlists: %v", err)
	}
	if wlListB.Count != 0 || len(wlListB.Watchlists) != 0 {
		t.Fatalf("tenant B saw watchlists it does not own: %+v", wlListB)
	}

	var wlListA struct {
		Watchlists []watchlists.Watchlist `json:"watchlists"`
		Count      int                    `json:"count"`
	}
	rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/watchlists", tenantAToken, nil, nil)
	wantStatus(t, rec, http.StatusOK, "tenant A watchlist list")
	if err := json.Unmarshal(rec.Body.Bytes(), &wlListA); err != nil {
		t.Fatalf("decode tenant A watchlists: %v", err)
	}
	if wlListA.Count != 1 || len(wlListA.Watchlists) != 1 || wlListA.Watchlists[0].ID != wlA.ID || wlListA.Watchlists[0].ID == legacyRoot.ID {
		t.Fatalf("tenant A watchlist list = %+v, legacy root id = %s", wlListA, legacyRoot.ID)
	}

	// --- Journal ----------------------------------------------------------
	rec = tenantJSONReq(t, h, http.MethodPost, "/api/v1/journal", tenantAToken, plannedEntryBody(), nil)
	wantStatus(t, rec, http.StatusCreated, "tenant A journal create")
	entryA := journalEntryEnvelope(t, rec)
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/journal/"+entryA.ID, tenantAToken, nil, nil), http.StatusOK, "tenant A journal get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/journal/"+entryA.ID, tenantBToken, nil, nil), http.StatusNotFound, "tenant B journal get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodPut, "/api/v1/journal/"+entryA.ID, tenantBToken, plannedEntryBody(), nil), http.StatusNotFound, "tenant B journal update")
	wantStatus(t, tenantJSONReq(t, h, http.MethodDelete, "/api/v1/journal/"+entryA.ID, tenantBToken, nil, nil), http.StatusNotFound, "tenant B journal delete")
	var journalListB struct {
		Entries []json.RawMessage `json:"entries"`
	}
	rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/journal", tenantBToken, nil, nil)
	wantStatus(t, rec, http.StatusOK, "tenant B journal list")
	if err := json.Unmarshal(rec.Body.Bytes(), &journalListB); err != nil || len(journalListB.Entries) != 0 {
		t.Fatalf("tenant B journal list leaked: err=%v body=%s", err, rec.Body.String())
	}

	// --- Custom instruments ----------------------------------------------
	rec = tenantJSONReq(t, h, http.MethodPost, "/api/v1/instruments", tenantAToken, map[string]any{
		"symbol": "alpha-fut", "name": "Alpha Index Futures", "exchange": "NSE",
		"type": "future", "underlying": "NIFTY", "lot_size": 25,
	}, nil)
	wantStatus(t, rec, http.StatusCreated, "tenant A instrument create")
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/instruments/ALPHA-FUT", tenantAToken, nil, nil), http.StatusOK, "tenant A instrument get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/instruments/ALPHA-FUT", tenantBToken, nil, nil), http.StatusNotFound, "tenant B instrument get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodDelete, "/api/v1/instruments/ALPHA-FUT", tenantBToken, nil, nil), http.StatusNotFound, "tenant B instrument delete")

	// --- Tradebooks -------------------------------------------------------
	rec = tenantRawReq(t, h, http.MethodPost, "/api/v1/tradebooks?source=zerodha&file_name=charges.csv", tenantAToken, "text/csv", strings.NewReader(chargedTradebookCSV), nil)
	wantStatus(t, rec, http.StatusOK, "tenant A tradebook import")
	var impA struct {
		ImportID string `json:"import_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &impA); err != nil || impA.ImportID == "" {
		t.Fatalf("decode tradebook import: err=%v body=%s", err, rec.Body.String())
	}
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/tradebooks/"+impA.ImportID, tenantAToken, nil, nil), http.StatusOK, "tenant A tradebook get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/tradebooks/"+impA.ImportID, tenantBToken, nil, nil), http.StatusNotFound, "tenant B tradebook get")
	var tbListB struct {
		Imports []json.RawMessage `json:"imports"`
	}
	rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/tradebooks", tenantBToken, nil, nil)
	wantStatus(t, rec, http.StatusOK, "tenant B tradebook list")
	if err := json.Unmarshal(rec.Body.Bytes(), &tbListB); err != nil || len(tbListB.Imports) != 0 {
		t.Fatalf("tenant B tradebook list leaked: err=%v body=%s", err, rec.Body.String())
	}

	// --- Backtest runs ----------------------------------------------------
	rec = tenantJSONReq(t, h, http.MethodPost, "/api/v1/backtests", tenantAToken, map[string]any{
		"symbol":   "RELIANCE",
		"strategy": map[string]any{"type": "ema_cross", "fast": 1, "slow": 2, "qty": 75.0},
		"config":   map[string]any{"initial_equity": 200000.0, "slippage_bps": 1.0, "segment": "futures"},
	}, nil)
	wantStatus(t, rec, http.StatusOK, "tenant A backtest run")
	var btResp backtestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &btResp); err != nil || btResp.RunID == "" {
		t.Fatalf("decode backtest response: err=%v body=%s", err, rec.Body.String())
	}
	runA := btResp.RunID
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/backtests/"+runA, tenantAToken, nil, nil), http.StatusOK, "tenant A run get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/backtests/"+runA, tenantBToken, nil, nil), http.StatusNotFound, "tenant B run get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/backtests/"+runA+"/export", tenantBToken, nil, nil), http.StatusNotFound, "tenant B run export")
	var runsListB struct {
		Runs []json.RawMessage `json:"runs"`
	}
	rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/backtests", tenantBToken, nil, nil)
	wantStatus(t, rec, http.StatusOK, "tenant B run list")
	if err := json.Unmarshal(rec.Body.Bytes(), &runsListB); err != nil || len(runsListB.Runs) != 0 {
		t.Fatalf("tenant B run list leaked: err=%v body=%s", err, rec.Body.String())
	}
	// Tenant B cannot run against tenant A's stored bars.
	rec = tenantJSONReq(t, h, http.MethodPost, "/api/v1/backtests", tenantBToken, map[string]any{
		"symbol":   "RELIANCE",
		"strategy": map[string]any{"type": "ema_cross", "fast": 1, "slow": 2, "qty": 75.0},
		"config":   map[string]any{"initial_equity": 200000.0, "slippage_bps": 1.0, "segment": "futures"},
	}, nil)
	wantStatus(t, rec, http.StatusBadRequest, "tenant B backtest missing bars")

	// --- Reviews ----------------------------------------------------------
	rec = tenantJSONReq(t, h, http.MethodPost, "/api/v1/reviews", tenantAToken, map[string]any{
		"run_id": runA, "import_id": impA.ImportID, "title": "Alpha review",
		"hypothesis": "tenant scoped hypothesis", "lesson": "tenant scoped lesson", "tags": []string{"alpha"},
	}, nil)
	wantStatus(t, rec, http.StatusCreated, "tenant A review create")
	revA := decodeReview(t, rec)
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/reviews/"+revA.ID, tenantAToken, nil, nil), http.StatusOK, "tenant A review get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/reviews/"+revA.ID, tenantBToken, nil, nil), http.StatusNotFound, "tenant B review get")
	wantStatus(t, tenantJSONReq(t, h, http.MethodPut, "/api/v1/reviews/"+revA.ID, tenantBToken, map[string]any{
		"title": "Hijacked", "lesson": "stolen",
	}, nil), http.StatusNotFound, "tenant B review update")
	wantStatus(t, tenantJSONReq(t, h, http.MethodDelete, "/api/v1/reviews/"+revA.ID, tenantBToken, nil, nil), http.StatusNotFound, "tenant B review delete")
	var reviewsListB struct {
		Reviews []json.RawMessage `json:"reviews"`
	}
	rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/reviews", tenantBToken, nil, nil)
	wantStatus(t, rec, http.StatusOK, "tenant B review list")
	if err := json.Unmarshal(rec.Body.Bytes(), &reviewsListB); err != nil || len(reviewsListB.Reviews) != 0 {
		t.Fatalf("tenant B review list leaked: err=%v body=%s", err, rec.Body.String())
	}
	// Creating a review from another workspace's run/import IDs fails closed.
	rec = tenantJSONReq(t, h, http.MethodPost, "/api/v1/reviews", tenantBToken, map[string]any{
		"run_id": runA, "import_id": impA.ImportID, "lesson": "cross-tenant link",
	}, nil)
	wantStatus(t, rec, http.StatusNotFound, "tenant B review cross-tenant link")

	// Tenant A records remain intact after tenant B's attempts.
	rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/watchlists/"+wlA.ID, tenantAToken, nil, nil)
	wantStatus(t, rec, http.StatusOK, "tenant A watchlist after tenant B attempts")
	if got := decodeWatchlist(t, rec); got.Revision != 1 || got.Name != "Alpha Focus" {
		t.Fatalf("tenant A watchlist was modified: %+v", got)
	}
	rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/reviews/"+revA.ID, tenantAToken, nil, nil)
	wantStatus(t, rec, http.StatusOK, "tenant A review after tenant B attempts")
	if got := decodeReview(t, rec); got.Revision != 1 || got.Title != "Alpha review" {
		t.Fatalf("tenant A review was modified: %+v", got)
	}

	// --- Client-supplied tenant identifiers are ignored -------------------
	spoofPath := "/api/v1/watchlists?tenant_id=" + tenantB.Tenant.ID
	rec = tenantJSONReq(t, h, http.MethodPost, spoofPath, tenantAToken, map[string]any{
		"name": "Header Spoof", "symbols": []string{"TCS"},
	}, map[string]string{"X-Tenant-ID": tenantB.Tenant.ID, "X-Tenant-Id": tenantB.Tenant.ID})
	wantStatus(t, rec, http.StatusCreated, "tenant A spoofed-header create")
	spoofWL := decodeWatchlist(t, rec)
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/watchlists/"+spoofWL.ID, tenantAToken, nil, nil), http.StatusOK, "spoofed watchlist stored in tenant A")
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/watchlists/"+spoofWL.ID, tenantBToken, nil, map[string]string{"X-Tenant-ID": tenantA.Tenant.ID}), http.StatusNotFound, "tenant B spoofed-header read")

	// --- Invalid server-side tenant IDs fail closed -----------------------
	rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/watchlists", tenantBadToken, nil, nil)
	wantStatus(t, rec, http.StatusForbidden, "invalid tenant id")
	if code, _ := decodeBodyMap(t, rec)["code"].(string); code != "tenant_invalid" {
		t.Fatalf("invalid tenant code = %q, body = %s", code, rec.Body.String())
	}
	escaped := filepath.Join(dataDir, "escape")
	if _, err := os.Lstat(escaped); !os.IsNotExist(err) {
		t.Fatalf("invalid tenant escaped storage root: %s err=%v", escaped, err)
	}
	tenantEntries, err := os.ReadDir(filepath.Join(dataDir, "tenants"))
	if err != nil {
		t.Fatalf("read tenants dir: %v", err)
	}
	for _, e := range tenantEntries {
		if !accounts.ValidTenantID(e.Name()) {
			t.Fatalf("unexpected invalid tenant directory created: %s", e.Name())
		}
	}

	// --- Storage layout assertions ----------------------------------------
	tenantARoot := filepath.Join(dataDir, "tenants", tenantA.Tenant.ID)
	for _, sub := range []string{"bars", "ingestions", "ingest-journal", "instruments", "journal", "reviews", "watchlists", "tradebooks", "runs"} {
		if files := filesUnder(t, filepath.Join(tenantARoot, sub)); len(files) == 0 {
			t.Fatalf("tenant A %s store has no persisted files under %s", sub, tenantARoot)
		}
	}
	if files := filesUnder(t, filepath.Join(dataDir, "tenants", tenantB.Tenant.ID)); len(files) != 0 {
		t.Fatalf("tenant B wrote files under its tenant directory: %v", files)
	}
	for _, sub := range storeSubdirs {
		files := filesUnder(t, filepath.Join(dataDir, sub))
		if sub == "watchlists" {
			if len(files) != 1 || !strings.HasSuffix(files[0], legacyRoot.ID+".json") {
				t.Fatalf("root watchlists changed beyond seeded legacy record: %v", files)
			}
			continue
		}
		if len(files) != 0 {
			t.Fatalf("tenant request wrote to legacy root %s store: %v", sub, files)
		}
	}
}

func TestSingleTenantAccountModeWritesOnlyToSoleWorkspace(t *testing.T) {
	cfg := config.Config{
		Env:              "test",
		Version:          "test",
		DataDir:          t.TempDir(),
		AllowMultiTenant: false,
	}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	s, err := New(cfg, log, audit.New(io.Discard), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	owner, other := tenantTestContexts()
	store := &fakeAccountStore{
		sessionFn: func(_ context.Context, token string) (accounts.AuthContext, error) {
			switch token {
			case tenantAToken:
				return owner, nil
			case tenantBToken:
				return other, nil
			}
			return accounts.AuthContext{}, accounts.ErrUnauthenticated
		},
	}
	s.accounts = store
	h := s.Handler()

	rec := tenantJSONReq(t, h, http.MethodPost, "/api/v1/watchlists", tenantAToken, map[string]any{
		"name": "Sole Workspace", "symbols": []string{"NIFTY"},
	}, nil)
	wantStatus(t, rec, http.StatusCreated, "sole workspace create")
	wl := decodeWatchlist(t, rec)

	soleFiles := filesUnder(t, filepath.Join(cfg.DataDir, "tenants", owner.Tenant.ID, "watchlists"))
	if len(soleFiles) != 1 || !strings.HasSuffix(soleFiles[0], wl.ID+".json") {
		t.Fatalf("sole workspace watchlists files = %v", soleFiles)
	}
	if rootFiles := filesUnder(t, filepath.Join(cfg.DataDir, "watchlists")); len(rootFiles) != 0 {
		t.Fatalf("single-tenant account mode wrote legacy root files: %v", rootFiles)
	}
	wantStatus(t, tenantJSONReq(t, h, http.MethodGet, "/api/v1/watchlists/"+wl.ID, tenantAToken, nil, nil), http.StatusOK, "sole workspace get")

	// Unauthenticated callers (and invalid session cookies) must not be bound to
	// the sole workspace even though API_KEYS is unset outside production.
	for _, token := range []string{"", "not-a-valid-session"} {
		rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/watchlists", token, nil, nil)
		wantStatus(t, rec, http.StatusUnauthorized, "single-tenant unauthenticated read")
		if code, _ := decodeBodyMap(t, rec)["code"].(string); code != "authentication_required" {
			t.Fatalf("unauthenticated read code = %q, body = %s", code, rec.Body.String())
		}
		rec = tenantJSONReq(t, h, http.MethodPost, "/api/v1/watchlists", token, map[string]any{
			"name": "Anonymous", "symbols": []string{"TCS"},
		}, nil)
		wantStatus(t, rec, http.StatusUnauthorized, "single-tenant unauthenticated write")
	}
	if got := filesUnder(t, filepath.Join(cfg.DataDir, "tenants", owner.Tenant.ID, "watchlists")); len(got) != 1 || !strings.HasSuffix(got[0], wl.ID+".json") {
		t.Fatalf("unauthenticated requests changed sole workspace watchlists: %v", got)
	}
	if got := filesUnder(t, filepath.Join(cfg.DataDir, "watchlists")); len(got) != 0 {
		t.Fatalf("unauthenticated requests wrote legacy root files: %v", got)
	}

	// A session bound to a different workspace fails closed and writes nothing.
	rec = tenantJSONReq(t, h, http.MethodGet, "/api/v1/watchlists", tenantBToken, nil, nil)
	wantStatus(t, rec, http.StatusForbidden, "single-tenant mismatch")
	if code, _ := decodeBodyMap(t, rec)["code"].(string); code != "tenant_mismatch" {
		t.Fatalf("mismatch code = %q, body = %s", code, rec.Body.String())
	}
	if files := filesUnder(t, filepath.Join(cfg.DataDir, "tenants", other.Tenant.ID)); len(files) != 0 {
		t.Fatalf("mismatched workspace wrote files: %v", files)
	}
}
