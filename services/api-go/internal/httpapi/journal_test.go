package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/journal"
)

func journalEntryEnvelope(t *testing.T, rec *httptest.ResponseRecorder) journal.Entry {
	t.Helper()
	var env struct {
		Entry journal.Entry `json:"entry"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode entry: %v (body %s)", err, rec.Body.String())
	}
	return env.Entry
}

func sendJSON(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		t.Fatalf("encode body: %v", err)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func plannedEntryBody() map[string]any {
	return map[string]any{
		"symbol":      "NIFTY",
		"side":        "long",
		"strategy":    "ORB breakout",
		"thesis":      "Opening range breakout with volume above VWAP",
		"risk_plan":   "Risk 3000 = 1R, trail after 1R",
		"entry_price": 23500.0,
		"stop_loss":   23460.0,
		"target":      23620.0,
		"qty":         75.0,
		"confidence":  4,
		"tags":        []string{"ORB", "orb", " momentum "},
	}
}

func TestJournalCreateListUpdateDeleteLifecycle(t *testing.T) {
	s, auditBuf := serverWithBacktester(t, nil)
	h := s.Handler()

	// Spoofed server-managed fields are ignored on create.
	body := plannedEntryBody()
	body["id"] = "hacked"
	body["realized_pnl"] = 999999.0
	rec := sendJSON(t, h, http.MethodPost, "/api/v1/journal", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status = %d body = %s", rec.Code, rec.Body.String())
	}
	created := journalEntryEnvelope(t, rec)
	if created.ID == "" || created.ID == "hacked" {
		t.Fatalf("id not server-assigned: %q", created.ID)
	}
	if created.Status != journal.StatusPlanned {
		t.Fatalf("status = %q, want planned", created.Status)
	}
	if created.PlannedRisk == nil || *created.PlannedRisk != 3000 {
		t.Fatalf("planned_risk not derived: %v", created.PlannedRisk)
	}
	if created.RealizedPnl != nil {
		t.Fatalf("spoofed realized_pnl accepted: %v", *created.RealizedPnl)
	}
	if len(created.Tags) != 2 || created.Tags[0] != "ORB" || created.Tags[1] != "momentum" {
		t.Fatalf("tags = %v", created.Tags)
	}
	if created.CreatedAt.IsZero() || !created.UpdatedAt.Equal(created.CreatedAt) {
		t.Fatalf("timestamps wrong: %+v", created)
	}
	if !strings.Contains(auditBuf.String(), `"action":"journal_entry_created"`) {
		t.Fatalf("audit missing create event: %s", auditBuf.String())
	}

	// Second entry appears first in the list.
	time.Sleep(2 * time.Millisecond)
	rec2 := sendJSON(t, h, http.MethodPost, "/api/v1/journal", map[string]any{
		"symbol": "BANKNIFTY", "side": "short", "status": "open",
		"thesis": "Failed breakout short",
	})
	if rec2.Code != http.StatusCreated {
		t.Fatalf("create 2: %d %s", rec2.Code, rec2.Body.String())
	}
	second := journalEntryEnvelope(t, rec2)

	listRec := do(t, h, http.MethodGet, "/api/v1/journal")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", listRec.Code, listRec.Body.String())
	}
	var listEnv struct {
		Entries []journal.Entry `json:"entries"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listEnv); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listEnv.Entries) != 2 || listEnv.Entries[0].ID != second.ID || listEnv.Entries[1].ID != created.ID {
		t.Fatalf("list order wrong: %+v", listEnv.Entries)
	}

	getRec := do(t, h, http.MethodGet, "/api/v1/journal/"+created.ID)
	if getRec.Code != http.StatusOK || journalEntryEnvelope(t, getRec).ID != created.ID {
		t.Fatalf("get: %d %s", getRec.Code, getRec.Body.String())
	}

	// Close the trade: realized P&L and R derive from exit price.
	closed := plannedEntryBody()
	closed["status"] = "closed"
	closed["exit_price"] = 23600.0
	closed["exit_reason"] = "target hit"
	closed["review"] = "Followed plan, exited at target"
	closed["realized_pnl"] = 1.0 // spoof attempt: ignored, derived instead
	updRec := sendJSON(t, h, http.MethodPut, "/api/v1/journal/"+created.ID, closed)
	if updRec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", updRec.Code, updRec.Body.String())
	}
	updated := journalEntryEnvelope(t, updRec)
	if updated.ID != created.ID || !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("update changed identity: %+v", updated)
	}
	if updated.RealizedPnl == nil || *updated.RealizedPnl != 7500 {
		t.Fatalf("realized_pnl = %v, want 7500", updated.RealizedPnl)
	}
	if updated.RMultiple == nil || *updated.RMultiple != 2.5 {
		t.Fatalf("r_multiple = %v, want 2.5", updated.RMultiple)
	}
	if !strings.Contains(auditBuf.String(), `"action":"journal_entry_updated"`) ||
		!strings.Contains(auditBuf.String(), "realized=7500.00 r=2.50") {
		t.Fatalf("audit missing update event: %s", auditBuf.String())
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/journal/"+created.ID, nil)
	delRec := httptest.NewRecorder()
	h.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK || !strings.Contains(delRec.Body.String(), created.ID) {
		t.Fatalf("delete: %d %s", delRec.Code, delRec.Body.String())
	}
	if !strings.Contains(auditBuf.String(), `"action":"journal_entry_deleted"`) {
		t.Fatalf("audit missing delete event: %s", auditBuf.String())
	}
	if rec := do(t, h, http.MethodGet, "/api/v1/journal/"+created.ID); rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d", rec.Code)
	}
	delReq2 := httptest.NewRequest(http.MethodDelete, "/api/v1/journal/"+created.ID, nil)
	delRec2 := httptest.NewRecorder()
	h.ServeHTTP(delRec2, delReq2)
	if delRec2.Code != http.StatusNotFound {
		t.Fatalf("second delete: %d", delRec2.Code)
	}
}

func TestJournalNotFoundAndInvalidID(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()

	if rec := do(t, h, http.MethodGet, "/api/v1/journal/does-not-exist"); rec.Code != http.StatusNotFound {
		t.Fatalf("get missing: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, http.MethodGet, "/api/v1/journal/-bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("get invalid id: %d %s", rec.Code, rec.Body.String())
	}
	if rec := sendJSON(t, h, http.MethodPut, "/api/v1/journal/does-not-exist", plannedEntryBody()); rec.Code != http.StatusNotFound {
		t.Fatalf("update missing: %d %s", rec.Code, rec.Body.String())
	}
	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/journal/-bad", nil)
	delRec := httptest.NewRecorder()
	h.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusBadRequest {
		t.Fatalf("delete invalid id: %d %s", delRec.Code, delRec.Body.String())
	}
}

func TestJournalValidationErrors(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	h := s.Handler()

	cases := []struct {
		name string
		mut  func(map[string]any)
		want string
	}{
		{"missing thesis", func(b map[string]any) { delete(b, "thesis") }, "thesis is required (why this trade)"},
		{"bad side", func(b map[string]any) { b["side"] = "neutral" }, "side must be long or short"},
		{"bad status", func(b map[string]any) { b["status"] = "done" }, "status must be planned, open or closed"},
		{"bad segment", func(b map[string]any) { b["segment"] = "crypto" }, "segment must be options, futures or equity"},
		{"stop above entry on long", func(b map[string]any) { b["stop_loss"] = 23510.0 }, "stop_loss must be below entry_price for a long entry"},
		{"target below entry on long", func(b map[string]any) { b["target"] = 23490.0 }, "target must be above entry_price for a long entry"},
		{"confidence out of range", func(b map[string]any) { b["confidence"] = 9 }, "confidence must be within 1..=5"},
		{"qty zero", func(b map[string]any) { b["qty"] = 0.0 }, "qty must be a positive number"},
		{"closed without exit", func(b map[string]any) { b["status"] = "closed" }, "exit_price is required when status is closed"},
		{"exit on planned", func(b map[string]any) { b["exit_price"] = 23600.0 }, "exit_price requires status closed"},
		{"too many tags", func(b map[string]any) {
			b["tags"] = []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"}
		}, "tags: at most 10 tags"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := plannedEntryBody()
			tc.mut(body)
			rec := sendJSON(t, h, http.MethodPost, "/api/v1/journal", body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("body = %s, want %q", rec.Body.String(), tc.want)
			}
		})
	}

	// Create a valid entry, then send invalid updates to it.
	rec := sendJSON(t, h, http.MethodPost, "/api/v1/journal", plannedEntryBody())
	if rec.Code != http.StatusCreated {
		t.Fatalf("seed create failed: %d %s", rec.Code, rec.Body.String())
	}
	id := journalEntryEnvelope(t, rec).ID
	bad := plannedEntryBody()
	bad["status"] = "closed" // no exit price
	upd := sendJSON(t, h, http.MethodPut, "/api/v1/journal/"+id, bad)
	if upd.Code != http.StatusBadRequest || !strings.Contains(upd.Body.String(), "exit_price is required") {
		t.Fatalf("invalid update: %d %s", upd.Code, upd.Body.String())
	}
	// The stored entry is unchanged after the rejected update.
	got := journalEntryEnvelope(t, do(t, h, http.MethodGet, "/api/v1/journal/"+id))
	if got.Status != journal.StatusPlanned {
		t.Fatalf("rejected update mutated stored entry: %+v", got)
	}

	// Malformed bodies.
	for _, raw := range []string{`{"symbol":"X"`, `{"symbol":"X","side":"long","thesis":"t","bogus":1}`, `{"symbol":"X","side":"long","thesis":"t"}{}`} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/journal", strings.NewReader(raw))
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("raw %q: status = %d body = %s", raw, rr.Code, rr.Body.String())
		}
	}
}

func TestJournalMethodNotAllowed(t *testing.T) {
	s, _ := serverWithBacktester(t, nil)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/journal", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PATCH status = %d, want 405", rec.Code)
	}
}
