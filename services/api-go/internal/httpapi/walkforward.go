package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

const (
	// Mirrors the engine's MAX_CANDIDATES bound.
	maxWalkForwardCandidates = 2500
	// Upper bound on windows × valid candidates × window bars so a single request
	// cannot pin the sidecar for minutes. ~50M bar-steps is well under a second in
	// a release build.
	maxWalkForwardWorkload = 50_000_000
)

var (
	defaultFastGrid = []int{3, 5, 8, 13}
	defaultSlowGrid = []int{13, 21, 34}
)

// WalkForwardEngine is the engine capability behind POST /api/v1/walkforward.
// *engine.Client implements it; tests substitute a fake.
type WalkForwardEngine interface {
	WalkForward(ctx context.Context, req engine.WalkForwardRequest) (*engine.WalkForwardReport, error)
}

type walkForwardHTTPRequest struct {
	Symbol      string                  `json:"symbol"`
	Bars        []engine.Bar            `json:"bars"`
	Config      engine.ConfigSpec       `json:"config"`
	WalkForward *engine.WalkForwardSpec `json:"walkforward"`
}

// handleWalkForward runs rolling out-of-sample validation for the ema_cross
// strategy: parameters are chosen on each training slice and evaluated once on
// the following untouched test slice. Accepts inline `bars` or a stored `symbol`.
func (s *Server) handleWalkForward(w http.ResponseWriter, r *http.Request) {
	if s.walkforward == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "walkforward engine not configured"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBacktestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req walkForwardHTTPRequest
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body: " + err.Error()})
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "request body must contain a single JSON object"})
		return
	}

	if req.Symbol != "" && len(req.Bars) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "provide either bars or symbol, not both"})
		return
	}
	if len(req.Bars) == 0 && req.Symbol != "" {
		stored, err := s.barsFor(r).Load(req.Symbol)
		if err != nil {
			switch {
			case errors.Is(err, bars.ErrInvalidSymbol):
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			case errors.Is(err, bars.ErrNotFound):
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("symbol %q not found in bar store (import bars first)", req.Symbol)})
			default:
				s.log.Error("bars_load_failed", "symbol", req.Symbol, "err", err)
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load stored bars"})
			}
			return
		}
		req.Bars = stored
	}

	engReq := engine.WalkForwardRequest{
		Symbol:      req.Symbol,
		Bars:        req.Bars,
		Config:      req.Config,
		WalkForward: req.WalkForward,
	}
	if err := validateWalkForwardRequest(&engReq); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	rep, err := s.walkforward.WalkForward(r.Context(), engReq)
	if err != nil {
		switch {
		case errors.Is(err, engine.ErrRejected):
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
		case errors.Is(err, context.DeadlineExceeded):
			writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "engine timeout"})
		default:
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "engine failure"})
		}
		s.log.Error("walkforward_failed", "err", err)
		return
	}

	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "walkforward_run",
		Subject: "ema_cross",
		Detail: fmt.Sprintf("symbol=%s bars=%d windows=%d candidates=%d oos_trades=%d oos_return=%.2f%%",
			engReq.Symbol, len(engReq.Bars), len(rep.Windows), rep.CandidatesPerWindow, rep.OOS.Trades, rep.OOS.TotalReturnPct),
	}) {

		return

	}
	writeJSON(w, http.StatusOK, map[string]any{"symbol": engReq.Symbol, "report": rep})
}

// validateWalkForwardRequest enforces input invariants and fills the engine's
// default grids when omitted, so the sidecar always receives explicit grids.
func validateWalkForwardRequest(req *engine.WalkForwardRequest) error {
	if err := validateBars(req.Bars); err != nil {
		return err
	}
	if err := validateConfig(&req.Config); err != nil {
		return err
	}
	if req.Config.Contract != nil {
		return fmt.Errorf("config.contract is not supported in walk-forward")
	}
	if req.Config.Qty == nil || *req.Config.Qty <= 0 {
		return fmt.Errorf("config.qty must be > 0")
	}
	wf := req.WalkForward
	if wf == nil {
		return fmt.Errorf("walkforward: train_bars and test_bars are required")
	}
	if wf.TrainBars < 2 {
		return fmt.Errorf("walkforward.train_bars must be >= 2")
	}
	if wf.TestBars < 2 {
		return fmt.Errorf("walkforward.test_bars must be >= 2")
	}
	needed := wf.TrainBars + wf.TestBars
	if needed > len(req.Bars) {
		return fmt.Errorf("walkforward: need at least train_bars + test_bars = %d bars (have %d)", needed, len(req.Bars))
	}

	fast := wf.FastGrid
	if len(fast) == 0 {
		fast = defaultFastGrid
	}
	for _, f := range fast {
		if f < 1 {
			return fmt.Errorf("walkforward.fast_grid entries must be >= 1")
		}
	}
	slow := wf.SlowGrid
	if len(slow) == 0 {
		slow = defaultSlowGrid
	}
	for _, s := range slow {
		if s < 1 {
			return fmt.Errorf("walkforward.slow_grid entries must be >= 1")
		}
	}
	if len(fast)*len(slow) > maxWalkForwardCandidates {
		return fmt.Errorf("walkforward: at most %d candidate combinations per window", maxWalkForwardCandidates)
	}
	valid := 0
	for _, f := range fast {
		for _, s := range slow {
			if s > f && s <= wf.TrainBars {
				valid++
			}
		}
	}
	if valid == 0 {
		return fmt.Errorf("walkforward: no candidate (fast < slow <= %d) fits train_bars", wf.TrainBars)
	}

	windows := int64((len(req.Bars)-needed)/wf.TestBars + 1)
	work := windows * int64(valid) * int64(needed)
	if work > maxWalkForwardWorkload {
		return fmt.Errorf("walkforward: workload too large (%d windows × %d candidates × %d bars = %d, max %d) — use fewer bars, shorter windows or a smaller grid",
			windows, valid, needed, work, maxWalkForwardWorkload)
	}

	wf.FastGrid = append([]int(nil), fast...)
	wf.SlowGrid = append([]int(nil), slow...)
	return nil
}
