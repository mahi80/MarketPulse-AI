package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/watchlists"
)

type watchlistEnvelope struct {
	Watchlist watchlists.Watchlist `json:"watchlist"`
}

func decodeWatchlist(t *testing.T, rec *httptest.ResponseRecorder) watchlists.Watchlist {
	t.Helper()
	var env watchlistEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode watchlist: %v (body %s)", err, rec.Body.String())
	}
	return env.Watchlist
}

func TestWatchlistLifecycle(t *testing.T) {
	s, auditBuf := serverWithBacktester(t, nil)
	h := s.Handler()

	// Server-managed / unknown fields are rejected.
	rec := sendJSON(t, h, http.MethodPost, "/api/v1/watchlists", map[string]any{
		"name": "Main", "id": "wl-fake", "actor": "spoofed",
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unknown field") {
		t.Fatalf("spoofed create status = %d body %s", rec.Code, rec.Body.String())
	}

	rec = sendJSON(t, h, http.MethodPost, "/api/v1/watchlists", map[string]any{
		"name":        "  F&O Focus ",
		"description": " liquid names ",
		"symbols":     []string{" nifty ", "RELIANCE", "nifty", ""},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body %s", rec.Code, rec.Body.String())
	}
	wl := decodeWatchlist(t, rec)
	if wl.ID == "" || wl.Name != "F&O Focus" || wl.Description != "liquid names" {
		t.Fatalf("created = %+v", wl)
	}
	if len(wl.Symbols) != 2 || wl.Symbols[0] != "NIFTY" || wl.Symbols[1] != "RELIANCE" {
		t.Fatalf("symbols = %v", wl.Symbols)
	}
	if wl.Revision != 1 || wl.Actor != "api" {
		t.Fatalf("revision=%d actor=%q", wl.Revision, wl.Actor)
	}

	// List contains the new watchlist.
	rec = sendJSON(t, h, http.MethodGet, "/api/v1/watchlists", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	var listEnv struct {
		Watchlists []watchlists.Watchlist `json:"watchlists"`
		Count      int                    `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listEnv); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listEnv.Count != 1 || len(listEnv.Watchlists) != 1 || listEnv.Watchlists[0].ID != wl.ID {
		t.Fatalf("list = %+v", listEnv)
	}

	// Get single watchlist.
	rec = sendJSON(t, h, http.MethodGet, "/api/v1/watchlists/"+wl.ID, nil)
	if rec.Code != http.StatusOK || decodeWatchlist(t, rec).ID != wl.ID {
		t.Fatalf("get status = %d body %s", rec.Code, rec.Body.String())
	}

	// Update replaces symbols and bumps revision.
	rec = sendJSON(t, h, http.MethodPut, "/api/v1/watchlists/"+wl.ID, map[string]any{
		"name":        "F&O Core",
		"description": "index + liquid",
		"symbols":     []string{"banknifty", "TCS"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d body %s", rec.Code, rec.Body.String())
	}
	updated := decodeWatchlist(t, rec)
	if updated.Name != "F&O Core" || updated.Revision != 2 || len(updated.Symbols) != 2 ||
		updated.Symbols[0] != "BANKNIFTY" || updated.Symbols[1] != "TCS" {
		t.Fatalf("updated = %+v", updated)
	}

	// Invalid symbol and unknown id errors.
	rec = sendJSON(t, h, http.MethodPut, "/api/v1/watchlists/"+wl.ID, map[string]any{
		"symbols": []string{"BAD/SYM"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid symbol status = %d body %s", rec.Code, rec.Body.String())
	}
	rec = sendJSON(t, h, http.MethodGet, "/api/v1/watchlists/wl-fake", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id status = %d body %s", rec.Code, rec.Body.String())
	}
	rec = sendJSON(t, h, http.MethodGet, "/api/v1/watchlists/wl-20261228T093000Z-00000000", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing id status = %d body %s", rec.Code, rec.Body.String())
	}

	// Delete then confirm gone.
	rec = sendJSON(t, h, http.MethodDelete, "/api/v1/watchlists/"+wl.ID, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), wl.ID) {
		t.Fatalf("delete status = %d body %s", rec.Code, rec.Body.String())
	}
	rec = sendJSON(t, h, http.MethodDelete, "/api/v1/watchlists/"+wl.ID, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("delete twice status = %d body %s", rec.Code, rec.Body.String())
	}

	auditText := auditBuf.String()
	for _, want := range []string{"watchlist_created", "watchlist_updated", "watchlist_deleted", wl.ID} {
		if !strings.Contains(auditText, want) {
			t.Fatalf("audit log missing %q: %s", want, auditText)
		}
	}
}

func TestWatchlistCreateValidation(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()
	rec := sendJSON(t, h, http.MethodPost, "/api/v1/watchlists", map[string]any{"name": "   "})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("blank name status = %d body %s", rec.Code, rec.Body.String())
	}
	rec = sendJSON(t, h, http.MethodPost, "/api/v1/watchlists", map[string]any{
		"name": "Main", "symbols": []string{"bad sym"},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad symbol status = %d body %s", rec.Code, rec.Body.String())
	}
}

func TestWatchlistAuthenticatedActorAndScope(t *testing.T) {
	cfg := authConfig(t, "reader:read:read-secret-0123456789,trader:write:write-secret-0123456789")
	s, auditBuf, _ := authTestServer(t, cfg)
	h := s.Handler()
	body := `{"name":"Main","symbols":["NIFTY"]}`

	// Read-only key cannot create.
	rec := authedRequest(t, h, http.MethodPost, "/api/v1/watchlists", "Authorization", "Bearer read-secret-0123456789", body, "application/json")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("reader create status = %d body %s", rec.Code, rec.Body.String())
	}

	// Write key creates and is recorded as actor in record and audit.
	rec = authedRequest(t, h, http.MethodPost, "/api/v1/watchlists", "Authorization", "Bearer write-secret-0123456789", body, "application/json")
	if rec.Code != http.StatusCreated {
		t.Fatalf("writer create status = %d body %s", rec.Code, rec.Body.String())
	}
	wl := decodeWatchlist(t, rec)
	if wl.Actor != "trader" {
		t.Fatalf("actor = %q, want trader", wl.Actor)
	}
	if !strings.Contains(auditBuf.String(), `"actor":"trader"`) || !strings.Contains(auditBuf.String(), "watchlist_created") {
		t.Fatalf("audit missing trader attribution: %s", auditBuf.String())
	}
}
