package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

const maxPayoffLegs = 8

// PayoffEngine is the engine capability behind POST /api/v1/payoff.
// *engine.Client implements it; tests substitute a fake.
type PayoffEngine interface {
	Payoff(ctx context.Context, req engine.PayoffRequest) (*engine.PayoffReport, error)
}

// handlePayoff evaluates an options strategy: expiry payoff curve, breakevens,
// max profit/loss (with unboundedness), and — when days_to_expiry and every
// leg's iv are given — BSM Greeks and a spot × IV scenario matrix.
func (s *Server) handlePayoff(w http.ResponseWriter, r *http.Request) {
	if s.payoff == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "payoff engine not configured"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBacktestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var spec engine.PayoffSpec
	if err := dec.Decode(&spec); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body: " + err.Error()})
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "request body must contain a single JSON object"})
		return
	}
	if err := validatePayoffSpec(&spec); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	rep, err := s.payoff.Payoff(r.Context(), engine.PayoffRequest{Payoff: &spec})
	if err != nil {
		switch {
		case errors.Is(err, engine.ErrRejected):
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
		case errors.Is(err, context.DeadlineExceeded):
			writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "engine timeout"})
		default:
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "engine failure"})
		}
		s.log.Error("payoff_failed", "err", err)
		return
	}

	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "payoff_evaluated",
		Subject: "options",
		Detail: fmt.Sprintf("spot=%.2f legs=%d net_premium=%.2f max_profit=%s max_loss=%s breakevens=%d greeks=%t scenarios=%t",
			spec.Spot, len(spec.Legs), rep.NetPremium, payoffExtreme(rep.MaxProfit, "unbounded"),
			payoffExtreme(rep.MaxLoss, "unbounded"), len(rep.Breakevens), rep.Greeks != nil, rep.Scenarios != nil),
	}) {

		return

	}
	writeJSON(w, http.StatusOK, map[string]any{"report": rep})
}

func payoffExtreme(v *float64, unbounded string) string {
	if v == nil {
		return unbounded
	}
	return fmt.Sprintf("%.2f", *v)
}

// validatePayoffSpec enforces input invariants and normalises leg aliases
// ("long"/"short" → buy/sell, "ce"/"pe" → call/put, any case) so the sidecar
// receives canonical lowercase values.
func validatePayoffSpec(spec *engine.PayoffSpec) error {
	if !(spec.Spot > 0) {
		return fmt.Errorf("spot must be > 0")
	}
	if len(spec.Legs) == 0 {
		return fmt.Errorf("legs: at least 1 leg is required")
	}
	if len(spec.Legs) > maxPayoffLegs {
		return fmt.Errorf("legs: at most %d legs", maxPayoffLegs)
	}
	for i := range spec.Legs {
		leg := &spec.Legs[i]
		action, ok := normaliseAction(leg.Action)
		if !ok {
			return fmt.Errorf("legs[%d].action must be buy or sell (got %q)", i, leg.Action)
		}
		optType, ok := normaliseOptionType(leg.Type)
		if !ok {
			return fmt.Errorf("legs[%d].type must be call/ce or put/pe (got %q)", i, leg.Type)
		}
		leg.Action, leg.Type = action, optType
		if !(leg.Strike > 0) {
			return fmt.Errorf("legs[%d].strike must be > 0", i)
		}
		if leg.Premium < 0 {
			return fmt.Errorf("legs[%d].premium must be >= 0", i)
		}
		if !(leg.Qty > 0) {
			return fmt.Errorf("legs[%d].qty must be > 0", i)
		}
		if leg.IV != nil && (*leg.IV < 0.0001 || *leg.IV > 5) {
			return fmt.Errorf("legs[%d].iv must be within 0.0001..=5", i)
		}
	}
	if spec.PriceRangePct != nil && (*spec.PriceRangePct < 0.5 || *spec.PriceRangePct > 50) {
		return fmt.Errorf("price_range_pct must be within 0.5..=50")
	}
	if spec.PriceSteps != nil && (*spec.PriceSteps < 3 || *spec.PriceSteps > 101) {
		return fmt.Errorf("price_steps must be within 3..=101")
	}
	if spec.DaysToExpiry != nil {
		if !(*spec.DaysToExpiry > 0 && *spec.DaysToExpiry <= 3650) {
			return fmt.Errorf("days_to_expiry must be within 0..=3650")
		}
		passed := 0.0
		if spec.DaysPassed != nil {
			passed = *spec.DaysPassed
		}
		if passed < 0 || passed > *spec.DaysToExpiry {
			return fmt.Errorf("days_passed must be within 0..=days_to_expiry")
		}
		withIV, withoutIV := 0, 0
		for _, leg := range spec.Legs {
			if leg.IV != nil {
				withIV++
			} else {
				withoutIV++
			}
		}
		if withIV > 0 && withoutIV > 0 {
			return fmt.Errorf("legs: either every leg or no leg must carry an iv for Greeks/scenarios")
		}
	} else if spec.DaysPassed != nil && *spec.DaysPassed != 0 {
		return fmt.Errorf("days_passed requires days_to_expiry")
	}
	if spec.IVShiftPct != nil && (*spec.IVShiftPct < 0 || *spec.IVShiftPct > 100) {
		return fmt.Errorf("iv_shift_pct must be within 0..=100")
	}
	if spec.Rate != nil && (*spec.Rate < 0 || *spec.Rate > 0.25) {
		return fmt.Errorf("rate must be within 0..=0.25")
	}
	if spec.DividendYield != nil && (*spec.DividendYield < 0 || *spec.DividendYield > 0.25) {
		return fmt.Errorf("dividend_yield must be within 0..=0.25")
	}
	return nil
}

func normaliseAction(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "buy", "long":
		return "buy", true
	case "sell", "short":
		return "sell", true
	}
	return "", false
}

func normaliseOptionType(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "call", "ce", "c":
		return "call", true
	case "put", "pe", "p":
		return "put", true
	}
	return "", false
}
