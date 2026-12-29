package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/attribution"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/runs"
)

// handleBacktestAttribution attributes a saved run's trades to the market
// regime states observed before each entry. It re-evaluates the stored bar
// series through the regime engine (no look-ahead: each trade uses the latest
// stabilized timeline point strictly before its entry timestamp) and returns
// per-state sample sizes, win rates and P&L with confidence intervals.
// Explanatory only: observational context, never advice or an order.
func (s *Server) handleBacktestAttribution(w http.ResponseWriter, r *http.Request) {
	if s.regime == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "regime engine not configured"})
		return
	}
	id := r.PathValue("id")
	run, err := s.runsFor(r).Get(id)
	if err != nil {
		switch {
		case errors.Is(err, runs.ErrInvalidID):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, runs.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("run %q not found", id)})
		default:
			s.log.Error("run_get_failed", "id", id, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load run"})
		}
		return
	}
	if run.Report == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run has no report to attribute"})
		return
	}
	if strings.TrimSpace(run.Symbol) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run has no symbol to attribute"})
		return
	}

	stored, err := s.barsFor(r).Load(run.Symbol)
	if err != nil {
		switch {
		case errors.Is(err, bars.ErrInvalidSymbol):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, bars.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("no stored bars for symbol %q (import bars first)", run.Symbol)})
		default:
			s.log.Error("bars_load_failed", "symbol", run.Symbol, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load stored bars"})
		}
		return
	}
	var dataset *bars.Meta
	if meta, err := s.barsFor(r).Meta(run.Symbol); err == nil {
		dataset = &meta
	} else {
		s.log.Error("bars_meta_failed", "symbol", run.Symbol, "err", err)
	}

	rep, err := s.regime.Regime(r.Context(), engine.RegimeRequest{
		Symbol: run.Symbol,
		Bars:   stored,
	})
	if err != nil {
		switch {
		case errors.Is(err, engine.ErrRejected):
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
		case errors.Is(err, context.DeadlineExceeded):
			writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "engine timeout"})
		default:
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "engine failure"})
		}
		s.log.Error("attribution_regime_failed", "run", run.ID, "err", err)
		return
	}
	if rep == nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "engine failure"})
		s.log.Error("attribution_regime_failed", "run", run.ID, "err", "nil regime report")
		return
	}

	out, err := attribution.Compute(attribution.Input{
		RunID:             run.ID,
		RunCreatedAt:      run.CreatedAt.UTC().Format(time.RFC3339),
		Symbol:            run.Symbol,
		Strategy:          run.Strategy.Type,
		InputsFingerprint: run.InputFingerprint,
		RunBars:           run.Bars,
		Bars:              stored,
		Dataset:           dataset,
		RegimeVersion:     rep.Version,
		RegimeAsOfTs:      rep.AsOfTs,
		Timeline:          rep.Timeline,
		CurrentStates:     currentStates(rep),
		Trades:            run.Report.Trades,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "attribution_evaluated",
		Subject: run.ID,
		Detail: fmt.Sprintf("symbol=%s trades=%d attributed=%d buckets=%d regime=%s version=%s",
			out.Symbol, out.Trades, out.Attributed, countBuckets(out), out.RegimeVersion, out.Version),
	}) {

		return

	}
	writeJSON(w, http.StatusOK, out)
}

// currentStates returns the latest regime vector: the last timeline point when
// present, otherwise the snapshot dimensions.
func currentStates(rep *engine.RegimeReport) attribution.States {
	if n := len(rep.Timeline); n > 0 {
		p := rep.Timeline[n-1]
		for _, q := range rep.Timeline[:n-1] {
			if q.Ts > p.Ts {
				p = q
			}
		}
		return attribution.States{
			Trend:         p.Trend,
			Volatility:    p.Volatility,
			Participation: p.Participation,
			Event:         p.Event,
		}
	}
	var st attribution.States
	for _, d := range rep.Snapshot.Dimensions {
		switch d.Name {
		case "trend":
			st.Trend = d.State
		case "volatility":
			st.Volatility = d.State
		case "participation":
			st.Participation = d.State
		case "event":
			st.Event = d.State
		}
	}
	return st
}

func countBuckets(rep attribution.Report) int {
	n := 0
	for _, d := range rep.Dimensions {
		n += len(d.Buckets)
	}
	return n
}
