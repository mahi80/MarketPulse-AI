package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/runs"
)

const (
	maxBacktestBodyBytes = 8 << 20
	maxBacktestBars      = 100_000
	// Mirrors the engine's MAX_CONTRACT_LOTS bound.
	maxContractLots = 100_000
)

// costScheduleMarket maps each schedule id accepted by config.cost_schedule
// (besides "auto") to the cost market it applies to. The engine re-validates
// against its compiled schedule table.
var costScheduleMarket = map[string]string{
	"nse-fno-2023-04":      "equity_fno",
	"nse-fno-2024-10":      "equity_fno",
	"nse-fno-2026-03":      "equity_fno",
	"nse-fno-2026-04":      "equity_fno",
	"mcx-com-2026-04":      "mcx_non_agri",
	"mcx-com-agri-2026-04": "mcx_agri",
}

const (
	marketEquityFno  = "equity_fno"
	marketMcxNonAgri = "mcx_non_agri"
	marketMcxAgri    = "mcx_agri"
)

const knownScheduleList = "auto, nse-fno-2023-04, nse-fno-2024-10, nse-fno-2026-03, nse-fno-2026-04, mcx-com-2026-04 or mcx-com-agri-2026-04"

// resolveMarket validates config.exchange / config.commodity_class, writes the
// normalised values back to cfg and returns the cost market the engine will
// resolve. An empty exchange means the NSE/BSE equity+F&O market.
func resolveMarket(cfg *engine.ConfigSpec) (string, error) {
	exchange := strings.ToUpper(strings.TrimSpace(cfg.Exchange))
	class := strings.ToLower(strings.TrimSpace(cfg.CommodityClass))
	if exchange == "" {
		exchange = marketcal.ExchangeNSE
	}
	switch exchange {
	case marketcal.ExchangeNSE, marketcal.ExchangeBSE:
		if class != "" {
			return "", fmt.Errorf("config.commodity_class: %q is only valid with config.exchange MCX", cfg.CommodityClass)
		}
	case marketcal.ExchangeMCX:
		switch class {
		case "":
			class = "non_agri"
		case "non_agri", "agri":
		default:
			return "", fmt.Errorf("config.commodity_class: unknown class %q (want non_agri or agri)", cfg.CommodityClass)
		}
	default:
		return "", fmt.Errorf("config.exchange: unknown %q (want NSE, BSE or MCX)", cfg.Exchange)
	}

	if cfg.Exchange != "" {
		cfg.Exchange = exchange
	}
	if class != "" {
		cfg.CommodityClass = class
	}
	if exchange != marketcal.ExchangeMCX {
		return marketEquityFno, nil
	}
	if class == "agri" {
		return marketMcxAgri, nil
	}
	return marketMcxNonAgri, nil
}

// categoryForMarket maps a resolved cost market to its session calendar
// category (used for contract expiry settlement clocks).
func categoryForMarket(market string) marketcal.Category {
	switch market {
	case marketMcxNonAgri:
		return marketcal.CategoryMcxNonAgri
	case marketMcxAgri:
		return marketcal.CategoryMcxAgri
	default:
		return marketcal.CategoryEquity
	}
}

// handleBacktestRun accepts either inline `bars` or a `symbol` referencing the
// bar store, runs the engine, persists the run and returns {"run_id", "report"}.
func (s *Server) handleBacktestRun(w http.ResponseWriter, r *http.Request) {
	if s.bt == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "backtest engine not configured"})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBacktestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req engine.BacktestRequest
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

	if err := validateBacktestRequest(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	rep, err := s.bt.Backtest(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, engine.ErrRejected):
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error()})
		case errors.Is(err, context.DeadlineExceeded):
			writeJSON(w, http.StatusGatewayTimeout, map[string]any{"error": "engine timeout"})
		default:
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "engine failure"})
		}
		s.log.Error("backtest_failed", "err", err)
		return
	}

	run := &runs.Run{
		Symbol:           req.Symbol,
		Bars:             len(req.Bars),
		Strategy:         req.Strategy,
		Config:           req.Config,
		InputFingerprint: fingerprintInputs(req),
		Report:           rep,
	}
	if err := s.runsFor(r).Save(run); err != nil {
		s.log.Error("run_persist_failed", "err", err)
		run.ID = ""
	}
	if !s.appendAuditEvent(w, r, audit.Event{
		Actor:   actorFor(r),
		Action:  "backtest_run",
		Subject: req.Strategy.Type,
		Detail:  fmt.Sprintf("run=%s symbol=%s bars=%d trades=%d version=%s", run.ID, req.Symbol, len(req.Bars), len(rep.Trades), rep.Version),
	}) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":             run.ID,
		"report":             rep,
		"inputs_fingerprint": run.InputFingerprint,
	})
}

func (s *Server) handleBacktestList(w http.ResponseWriter, r *http.Request) {
	list, err := s.runsFor(r).List()
	if err != nil {
		s.log.Error("runs_list_failed", "err", err)
		body := map[string]any{"error": "failed to list runs"}
		if errors.Is(err, runs.ErrCorrupt) {
			body["code"] = "store_corrupt"
		}
		writeJSON(w, http.StatusInternalServerError, body)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": list})
}

func (s *Server) handleBacktestGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	run, err := s.runsFor(r).Get(id)
	if err != nil {
		switch {
		case errors.Is(err, runs.ErrInvalidID):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, runs.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("run %q not found", id)})
		case errors.Is(err, runs.ErrCorrupt):
			s.log.Error("run_get_corrupt", "id", id, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "stored run is corrupt", "code": "store_corrupt"})
		default:
			s.log.Error("run_get_failed", "id", id, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load run"})
		}
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// validateBars enforces OHLCV invariants shared by backtest and walk-forward
// requests. The engine re-validates independently.
func validateBars(bars []engine.Bar) error {
	if len(bars) < 2 {
		return fmt.Errorf("bars: at least 2 bars required")
	}
	if len(bars) > maxBacktestBars {
		return fmt.Errorf("bars: at most %d bars per request", maxBacktestBars)
	}
	for i, b := range bars {
		if b.Open <= 0 || b.High <= 0 || b.Low <= 0 || b.Close <= 0 {
			return fmt.Errorf("bars[%d]: prices must be positive", i)
		}
		if b.High < b.Low || b.High < b.Open || b.High < b.Close || b.Low > b.Open || b.Low > b.Close {
			return fmt.Errorf("bars[%d]: inconsistent high/low", i)
		}
		if b.Volume < 0 {
			return fmt.Errorf("bars[%d]: volume must be >= 0", i)
		}
		if i > 0 && b.Ts <= bars[i-1].Ts {
			return fmt.Errorf("bars[%d]: ts must be strictly increasing", i)
		}
	}
	return nil
}

func checkRate(name string, v *float64, max float64) error {
	if v == nil {
		return nil
	}
	if *v < 0 || *v > max {
		return fmt.Errorf("config.cost_overrides.%s must be within 0..=%g", name, max)
	}
	return nil
}

// validateCostOverrides bounds the per-run rate overrides. Rates are fractions
// (0..=1); brokerage_per_order is a flat per-fill currency amount.
func validateCostOverrides(o *engine.CostOverrides) error {
	checks := []struct {
		name string
		v    *float64
		max  float64
	}{
		{"brokerage_per_order", o.BrokeragePerOrder, 1_000_000},
		{"stt_options_sell", o.STTOptionsSell, 1},
		{"stt_futures_sell", o.STTFuturesSell, 1},
		{"exchange_txn_options", o.ExchangeTxnOptions, 1},
		{"exchange_txn_futures", o.ExchangeTxnFutures, 1},
		{"stamp_duty_options_buy", o.StampDutyOptionsBuy, 1},
		{"stamp_duty_futures_buy", o.StampDutyFuturesBuy, 1},
		{"sebi_fee", o.SEBIFee, 1},
		{"gst", o.GST, 1},
	}
	for _, c := range checks {
		if err := checkRate(c.name, c.v, c.max); err != nil {
			return err
		}
	}
	return nil
}

// normalizeContract validates the contract lifecycle block in place: it
// resolves date-based expiry and lot-change dates to IST epoch timestamps,
// clears the date strings, and enforces lot/lot-size/revision invariants.
// A date-based expiry settles at the session close of category cat (15:30 IST
// for NSE/BSE equity+F&O, 23:30 IST for MCX non-agri, 17:00 IST for MCX agri).
func normalizeContract(c *engine.ContractSpec, cat marketcal.Category) error {
	if (c.Expiry == "") == (c.ExpiryTs == 0) {
		return fmt.Errorf("config.contract: provide exactly one of expiry (YYYY-MM-DD) or expiry_ts")
	}
	if c.Expiry != "" {
		day, err := marketcal.ParseDate(c.Expiry)
		if err != nil {
			return fmt.Errorf("config.contract.expiry: %v", err)
		}
		// Expiry settles at the exchange session close on that date.
		c.ExpiryTs = marketcal.SessionClose(cat, day).Unix()
		c.Expiry = ""
	} else if c.ExpiryTs <= 0 {
		return fmt.Errorf("config.contract.expiry_ts must be > 0")
	}
	if c.Lots < 1 || c.Lots > maxContractLots {
		return fmt.Errorf("config.contract.lots must be within 1..=%d", maxContractLots)
	}
	if c.LotSize <= 0 {
		return fmt.Errorf("config.contract.lot_size must be > 0")
	}
	var prevTs int64
	for i := range c.LotChanges {
		lc := &c.LotChanges[i]
		if (lc.From == "") == (lc.FromTs == 0) {
			return fmt.Errorf("config.contract.lot_changes[%d]: provide exactly one of from (YYYY-MM-DD) or from_ts", i)
		}
		if lc.From != "" {
			day, err := marketcal.ParseDate(lc.From)
			if err != nil {
				return fmt.Errorf("config.contract.lot_changes[%d].from: %v", i, err)
			}
			lc.FromTs = day.Unix() // ParseDate yields 00:00 IST on that date
			lc.From = ""
		} else if lc.FromTs < 0 {
			return fmt.Errorf("config.contract.lot_changes[%d].from_ts must be >= 0", i)
		}
		if lc.LotSize <= 0 {
			return fmt.Errorf("config.contract.lot_changes[%d].lot_size must be > 0", i)
		}
		if i > 0 && lc.FromTs <= prevTs {
			return fmt.Errorf("config.contract.lot_changes[%d].from/from_ts must be strictly increasing", i)
		}
		if lc.FromTs > c.ExpiryTs {
			return fmt.Errorf("config.contract.lot_changes[%d] must not be after contract expiry", i)
		}
		prevTs = lc.FromTs
	}
	return nil
}

// validateConfig enforces engine config overrides shared by backtest and
// walk-forward requests. It normalises date-based contract fields in place.
func validateConfig(cfg *engine.ConfigSpec) error {
	if cfg.InitialEquity != nil && *cfg.InitialEquity <= 0 {
		return fmt.Errorf("config.initial_equity must be > 0")
	}
	if cfg.SlippageBps != nil && (*cfg.SlippageBps < 0 || *cfg.SlippageBps > 1000) {
		return fmt.Errorf("config.slippage_bps must be within 0..=1000")
	}
	if cfg.Segment != "" && cfg.Segment != "options" && cfg.Segment != "futures" {
		return fmt.Errorf("config.segment: unknown %q (want options or futures)", cfg.Segment)
	}
	market, err := resolveMarket(cfg)
	if err != nil {
		return err
	}
	if cfg.CostSchedule != "" {
		s := strings.ToLower(strings.TrimSpace(cfg.CostSchedule))
		if s != "auto" {
			sm, ok := costScheduleMarket[s]
			if !ok {
				return fmt.Errorf("config.cost_schedule: unknown %q (want %s)", cfg.CostSchedule, knownScheduleList)
			}
			if sm != market {
				return fmt.Errorf("config.cost_schedule: schedule %q applies to market %s but config resolves to %s", s, sm, market)
			}
		}
		cfg.CostSchedule = s
	}
	if cfg.CostOverrides != nil {
		if err := validateCostOverrides(cfg.CostOverrides); err != nil {
			return err
		}
	}
	if cfg.MaxParticipationPct != nil {
		if p := *cfg.MaxParticipationPct; !(p > 0 && p <= 100) {
			return fmt.Errorf("config.max_participation_pct must be within (0, 100]")
		}
	}
	if cfg.Contract != nil {
		if cfg.Qty != nil {
			return fmt.Errorf("config.qty must be omitted when config.contract is set")
		}
		if err := normalizeContract(cfg.Contract, categoryForMarket(market)); err != nil {
			return err
		}
	}
	return nil
}

// validateBacktestRequest enforces input invariants before the request reaches
// the engine. The engine re-validates independently.
func validateBacktestRequest(req *engine.BacktestRequest) error {
	if err := validateBars(req.Bars); err != nil {
		return err
	}

	if req.Strategy.Type == "" {
		req.Strategy.Type = "ema_cross"
	}
	switch req.Strategy.Type {
	case "ema_cross":
		if req.Strategy.Fast < 1 {
			return fmt.Errorf("strategy.fast must be >= 1")
		}
		if req.Strategy.Slow <= req.Strategy.Fast {
			return fmt.Errorf("strategy.slow must be > strategy.fast")
		}
		if req.Strategy.Slow > len(req.Bars) {
			return fmt.Errorf("strategy.slow must be <= number of bars")
		}
	case "buy_and_hold":
		// no extra params beyond qty
	default:
		return fmt.Errorf("strategy.type: unknown %q (want ema_cross or buy_and_hold)", req.Strategy.Type)
	}

	if err := validateConfig(&req.Config); err != nil {
		return err
	}
	if req.Config.Contract != nil {
		// With a contract, entries are sized lots × lot_size by the engine.
		if req.Strategy.Qty != 0 {
			return fmt.Errorf("strategy.qty must be omitted when config.contract is set")
		}
		if last := req.Bars[len(req.Bars)-1].Ts; last > req.Config.Contract.ExpiryTs {
			return fmt.Errorf("bars extend beyond contract expiry (last bar ts %d > expiry_ts %d)", last, req.Config.Contract.ExpiryTs)
		}
		return nil
	}
	if req.Strategy.Qty <= 0 {
		return fmt.Errorf("strategy.qty must be > 0")
	}
	return nil
}

// runInputs is the canonical input set hashed into a run's fingerprint.
type runInputs struct {
	Symbol   string              `json:"symbol"`
	Bars     []engine.Bar        `json:"bars"`
	Strategy engine.StrategySpec `json:"strategy"`
	Config   engine.ConfigSpec   `json:"config"`
}

// fingerprintInputs returns a deterministic SHA-256 over the resolved request
// inputs (stored bars, defaulted strategy, normalised config) so a persisted
// run can be reproduced and audited.
func fingerprintInputs(req engine.BacktestRequest) string {
	data, err := json.Marshal(runInputs{
		Symbol:   req.Symbol,
		Bars:     req.Bars,
		Strategy: req.Strategy,
		Config:   req.Config,
	})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}
