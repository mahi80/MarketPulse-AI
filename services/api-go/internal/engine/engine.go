// Package engine talks to the Rust compute sidecar (`mp-engine`).
//
// Interim transport: one JSON request on the child's stdin, one JSON response
// line on stdout (see services/engine-rs/src/main.rs). The gRPC contract planned
// in architecture/TECHNICAL_BLUEPRINT.md will replace the transport behind the
// same Client methods.
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// ErrRejected wraps errors where the engine understood the request and refused it
// (validation failure, invalid strategy, ...). Transport failures are not wrapped.
var ErrRejected = errors.New("engine rejected request")

type Bar struct {
	Ts     int64   `json:"ts"`
	Open   float64 `json:"open"`
	High   float64 `json:"high"`
	Low    float64 `json:"low"`
	Close  float64 `json:"close"`
	Volume float64 `json:"volume"`
}

type StrategySpec struct {
	Type string  `json:"type"`
	Fast int     `json:"fast,omitempty"`
	Slow int     `json:"slow,omitempty"`
	Qty  float64 `json:"qty,omitempty"`
}

// CostOverrides replaces individual rates of the selected cost schedule for one
// run. Nil fields keep the schedule's value. Rates are fractions (0.0005 = 0.05%);
// brokerage_per_order is a flat currency amount per executed fill.
type CostOverrides struct {
	BrokeragePerOrder   *float64 `json:"brokerage_per_order,omitempty"`
	STTOptionsSell      *float64 `json:"stt_options_sell,omitempty"`
	STTFuturesSell      *float64 `json:"stt_futures_sell,omitempty"`
	ExchangeTxnOptions  *float64 `json:"exchange_txn_options,omitempty"`
	ExchangeTxnFutures  *float64 `json:"exchange_txn_futures,omitempty"`
	StampDutyOptionsBuy *float64 `json:"stamp_duty_options_buy,omitempty"`
	StampDutyFuturesBuy *float64 `json:"stamp_duty_futures_buy,omitempty"`
	SEBIFee             *float64 `json:"sebi_fee,omitempty"`
	GST                 *float64 `json:"gst,omitempty"`
}

// LotChangeSpec is a lot-size revision effective from an IST date (From,
// YYYY-MM-DD, 00:00 IST) or an explicit epoch timestamp (FromTs). Exactly one of
// From / FromTs must be set; the HTTP layer normalises From to FromTs and clears
// From before the request reaches the sidecar.
type LotChangeSpec struct {
	From    string  `json:"from,omitempty"`
	FromTs  int64   `json:"from_ts,omitempty"`
	LotSize float64 `json:"lot_size"`
}

// ContractSpec describes one derivative contract lifecycle (no rolling to the
// next expiry). Expiry is an IST date (settled at 15:30 IST); ExpiryTs is the
// equivalent epoch timestamp. Exactly one must be set; the HTTP layer normalises
// Expiry to ExpiryTs and clears Expiry. Entries are sized lots × lot_size, with
// lot changes applied by bar timestamp.
type ContractSpec struct {
	Expiry     string          `json:"expiry,omitempty"`
	ExpiryTs   int64           `json:"expiry_ts,omitempty"`
	Lots       int             `json:"lots,omitempty"`
	LotSize    float64         `json:"lot_size,omitempty"`
	LotChanges []LotChangeSpec `json:"lot_changes,omitempty"`
}

type ConfigSpec struct {
	InitialEquity       *float64       `json:"initial_equity,omitempty"`
	Qty                 *float64       `json:"qty,omitempty"`
	SlippageBps         *float64       `json:"slippage_bps,omitempty"`
	Segment             string         `json:"segment,omitempty"`
	Exchange            string         `json:"exchange,omitempty"`
	CommodityClass      string         `json:"commodity_class,omitempty"`
	CloseAtEnd          *bool          `json:"close_at_end,omitempty"`
	CostSchedule        string         `json:"cost_schedule,omitempty"`
	CostOverrides       *CostOverrides `json:"cost_overrides,omitempty"`
	MaxParticipationPct *float64       `json:"max_participation_pct,omitempty"`
	Contract            *ContractSpec  `json:"contract,omitempty"`
}

type BacktestRequest struct {
	Action string `json:"action"`
	// Symbol references bars stored in the API's bar store. Resolved by the HTTP
	// layer before the request reaches the engine; never sent to the sidecar.
	Symbol   string       `json:"symbol,omitempty"`
	Bars     []Bar        `json:"bars"`
	Strategy StrategySpec `json:"strategy"`
	Config   ConfigSpec   `json:"config"`
}

type Trade struct {
	EntryTs    int64   `json:"entry_ts"`
	EntryPrice float64 `json:"entry_price"`
	ExitTs     int64   `json:"exit_ts"`
	ExitPrice  float64 `json:"exit_price"`
	Qty        float64 `json:"qty"`
	GrossPnl   float64 `json:"gross_pnl"`
	Costs      float64 `json:"costs"`
	EntryCost  float64 `json:"entry_cost"`
	ExitCost   float64 `json:"exit_cost"`
	// Fills counts executed partial fills (entry + exit) that built and closed the trade.
	Fills  int     `json:"fills"`
	NetPnl float64 `json:"net_pnl"`
}

// CostBreakdown itemises statutory and brokerage charges summed over every
// executed fill. Total equals the sum of the six components.
type CostBreakdown struct {
	Brokerage   float64 `json:"brokerage"`
	STT         float64 `json:"stt"`
	ExchangeTxn float64 `json:"exchange_txn"`
	StampDuty   float64 `json:"stamp_duty"`
	SEBIFee     float64 `json:"sebi_fee"`
	GST         float64 `json:"gst"`
}

// ExecutionSummary records the resolved execution settings of a backtest-v2 run.
type ExecutionSummary struct {
	Bars                int           `json:"bars"`
	FirstTs             int64         `json:"first_ts"`
	LastTs              int64         `json:"last_ts"`
	Segment             string        `json:"segment"`
	Market              string        `json:"market"`
	SlippageBps         float64       `json:"slippage_bps"`
	CloseAtEnd          bool          `json:"close_at_end"`
	MaxParticipationPct *float64      `json:"max_participation_pct"`
	CostSchedule        string        `json:"cost_schedule"`
	CostSchedulesUsed   []string      `json:"cost_schedules_used"`
	CostOverrides       CostOverrides `json:"cost_overrides"`
	Fills               int           `json:"fills"`
}

// LotChangeReport echoes a lot-size revision applied during a run.
type LotChangeReport struct {
	FromTs  int64   `json:"from_ts"`
	LotSize float64 `json:"lot_size"`
}

// ContractReport echoes the contract lifecycle of a run.
type ContractReport struct {
	ExpiryTs          int64             `json:"expiry_ts"`
	Lots              int               `json:"lots"`
	LotSize           float64           `json:"lot_size"`
	LotChanges        []LotChangeReport `json:"lot_changes"`
	ExpiredInPosition bool              `json:"expired_in_position"`
}

type Report struct {
	Version        string           `json:"version"`
	EngineVersion  string           `json:"engine_version"`
	Trades         []Trade          `json:"trades"`
	FinalEquity    float64          `json:"final_equity"`
	TotalReturnPct float64          `json:"total_return_pct"`
	MaxDrawdownPct float64          `json:"max_drawdown_pct"`
	TotalCosts     float64          `json:"total_costs"`
	CostBreakdown  CostBreakdown    `json:"cost_breakdown"`
	SlippageCost   float64          `json:"slippage_cost"`
	TotalFriction  float64          `json:"total_friction"`
	EquityCurve    [][2]float64     `json:"equity_curve"`
	Warnings       []string         `json:"warnings"`
	Assumptions    []string         `json:"assumptions"`
	Execution      ExecutionSummary `json:"execution"`
	Contract       *ContractReport  `json:"contract"`
}

// Runner executes the engine binary with `stdin` and returns stdout.
// On a non-zero exit, implementations should return stdout alongside the error
// so structured rejection payloads can still be decoded.
type Runner func(ctx context.Context, bin string, stdin []byte) ([]byte, error)

type Client struct {
	Bin     string
	Timeout time.Duration
	run     Runner
}

// New returns a Client that executes the engine binary at bin with a per-call timeout.
func New(bin string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Client{Bin: bin, Timeout: timeout, run: execRunner}
}

// CheckHealth reports whether the configured sidecar binary resolves to an
// executable path. It does not start a process.
func (c *Client) CheckHealth() error {
	if strings.TrimSpace(c.Bin) == "" {
		return errors.New("engine binary not configured")
	}
	if _, err := exec.LookPath(c.Bin); err != nil {
		return fmt.Errorf("engine binary %q is not executable: %w", c.Bin, err)
	}
	return nil
}

func execRunner(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return stdout.Bytes(), ctxErr
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return stdout.Bytes(), fmt.Errorf("%w: %s", err, msg)
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

type envelope struct {
	OK     bool            `json:"ok"`
	Error  string          `json:"error"`
	Report json.RawMessage `json:"report"`
}

// invoke runs one sidecar request and returns the raw `report` payload,
// translating structured rejections, timeouts and transport failures.
func (c *Client) invoke(ctx context.Context, payload []byte) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	out, runErr := c.run(ctx, c.Bin, payload)

	var env envelope
	decodeErr := json.Unmarshal(out, &env)
	if env.Error != "" {
		return nil, fmt.Errorf("%w: %s", ErrRejected, env.Error)
	}
	if runErr != nil {
		if errors.Is(runErr, context.DeadlineExceeded) {
			return nil, fmt.Errorf("engine: %w", context.DeadlineExceeded)
		}
		return nil, fmt.Errorf("engine: run: %w", runErr)
	}
	if decodeErr != nil {
		return nil, fmt.Errorf("engine: decode response: %w", decodeErr)
	}
	if !env.OK || len(env.Report) == 0 || string(env.Report) == "null" {
		return nil, fmt.Errorf("%w: empty report", ErrRejected)
	}
	return env.Report, nil
}

// Backtest runs a backtest in the engine and returns its report.
func (c *Client) Backtest(ctx context.Context, req BacktestRequest) (*Report, error) {
	req.Action = "backtest"
	req.Symbol = "" // resolved upstream; the sidecar only understands bars
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("engine: encode request: %w", err)
	}
	raw, err := c.invoke(ctx, payload)
	if err != nil {
		return nil, err
	}
	var rep Report
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("engine: decode report: %w", err)
	}
	return &rep, nil
}

// RegimeConfig mirrors the sidecar's `regime` tuning overrides. Nil fields use
// the engine defaults (min_dwell_bars=3, confidence_threshold=0.55, exchange=nse).
type RegimeConfig struct {
	MinDwellBars        *int     `json:"min_dwell_bars,omitempty"`
	ConfidenceThreshold *float64 `json:"confidence_threshold,omitempty"`
	Exchange            string   `json:"exchange,omitempty"`
}

type RegimeRequest struct {
	Action string `json:"action"`
	// Symbol is resolved by the HTTP layer; never sent to the sidecar.
	Symbol string        `json:"symbol,omitempty"`
	Bars   []Bar         `json:"bars"`
	Regime *RegimeConfig `json:"regime,omitempty"`
}

type RegimeDimension struct {
	Name       string   `json:"name"`
	State      string   `json:"state"`
	Confidence float64  `json:"confidence"`
	Evidence   []string `json:"evidence"`
}

type RegimeSnapshot struct {
	Version    string            `json:"version"`
	AsOfTs     int64             `json:"as_of_ts"`
	BarIndex   int               `json:"bar_index"`
	Dimensions []RegimeDimension `json:"dimensions"`
}

type RegimeTimelinePoint struct {
	Ts            int64  `json:"ts"`
	Trend         string `json:"trend"`
	Volatility    string `json:"volatility"`
	Participation string `json:"participation"`
	Event         string `json:"event"`
}

type RegimeReport struct {
	Version  string                `json:"version"`
	AsOfTs   int64                 `json:"as_of_ts"`
	Bars     int                   `json:"bars"`
	Snapshot RegimeSnapshot        `json:"snapshot"`
	Timeline []RegimeTimelinePoint `json:"timeline"`
}

// Regime classifies the market regime vector (Adaptive Regime Engine Phase 1).
func (c *Client) Regime(ctx context.Context, req RegimeRequest) (*RegimeReport, error) {
	req.Action = "regime"
	req.Symbol = ""
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("engine: encode request: %w", err)
	}
	raw, err := c.invoke(ctx, payload)
	if err != nil {
		return nil, err
	}
	var rep RegimeReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("engine: decode regime report: %w", err)
	}
	return &rep, nil
}

// WalkForwardSpec configures the rolling walk-forward harness. Omitted grids
// fall back to the engine defaults (fast [3,5,8,13], slow [13,21,34]).
type WalkForwardSpec struct {
	TrainBars int   `json:"train_bars"`
	TestBars  int   `json:"test_bars"`
	FastGrid  []int `json:"fast_grid,omitempty"`
	SlowGrid  []int `json:"slow_grid,omitempty"`
}

type WalkForwardRequest struct {
	Action string `json:"action"`
	// Symbol is resolved by the HTTP layer; never sent to the sidecar.
	Symbol      string           `json:"symbol,omitempty"`
	Bars        []Bar            `json:"bars"`
	Config      ConfigSpec       `json:"config"`
	WalkForward *WalkForwardSpec `json:"walkforward,omitempty"`
}

// Metrics summarises one backtest slice (training, test, aggregate OOS or benchmark).
type Metrics struct {
	Trades         int      `json:"trades"`
	FinalEquity    float64  `json:"final_equity"`
	TotalReturnPct float64  `json:"total_return_pct"`
	MaxDrawdownPct float64  `json:"max_drawdown_pct"`
	TotalCosts     float64  `json:"total_costs"`
	WinRate        *float64 `json:"win_rate"`
	ProfitFactor   *float64 `json:"profit_factor"`
}

type WalkForwardWindow struct {
	Index        int     `json:"index"`
	TrainStartTs int64   `json:"train_start_ts"`
	TrainEndTs   int64   `json:"train_end_ts"`
	TestStartTs  int64   `json:"test_start_ts"`
	TestEndTs    int64   `json:"test_end_ts"`
	TrainBars    int     `json:"train_bars"`
	TestBars     int     `json:"test_bars"`
	Fast         int     `json:"fast"`
	Slow         int     `json:"slow"`
	Train        Metrics `json:"train"`
	Test         Metrics `json:"test"`
}

type WalkForwardReport struct {
	Version             string              `json:"version"`
	Windows             []WalkForwardWindow `json:"windows"`
	OOS                 Metrics             `json:"oos"`
	OOSEquityCurve      [][2]float64        `json:"oos_equity_curve"`
	Benchmark           Metrics             `json:"benchmark"`
	OOSBars             int                 `json:"oos_bars"`
	TotalBars           int                 `json:"total_bars"`
	CandidatesPerWindow int                 `json:"candidates_per_window"`
}

// WalkForward runs rolling out-of-sample validation in the engine (slow-loop foundation).
func (c *Client) WalkForward(ctx context.Context, req WalkForwardRequest) (*WalkForwardReport, error) {
	req.Action = "walkforward"
	req.Symbol = ""
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("engine: encode request: %w", err)
	}
	raw, err := c.invoke(ctx, payload)
	if err != nil {
		return nil, err
	}
	var rep WalkForwardReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("engine: decode walkforward report: %w", err)
	}
	return &rep, nil
}

// PayoffLeg is one option leg sent to the payoff analyzer. Action is "buy" or
// "sell"; Type is "call" or "put". Qty is in units, Premium is per unit.
type PayoffLeg struct {
	Action  string   `json:"action"`
	Type    string   `json:"type"`
	Strike  float64  `json:"strike"`
	Premium float64  `json:"premium"`
	Qty     float64  `json:"qty"`
	IV      *float64 `json:"iv,omitempty"`
}

// PayoffSpec is the strategy definition and scenario grid for payoff-v1.
// Nil optional fields fall back to the engine defaults (range 10%, 21 steps,
// 10% IV shock, rate 0.065, zero dividend yield, expiry-only unless
// DaysToExpiry is set).
type PayoffSpec struct {
	Spot          float64     `json:"spot"`
	Legs          []PayoffLeg `json:"legs"`
	PriceRangePct *float64    `json:"price_range_pct,omitempty"`
	PriceSteps    *int        `json:"price_steps,omitempty"`
	DaysToExpiry  *float64    `json:"days_to_expiry,omitempty"`
	DaysPassed    *float64    `json:"days_passed,omitempty"`
	IVShiftPct    *float64    `json:"iv_shift_pct,omitempty"`
	Rate          *float64    `json:"rate,omitempty"`
	DividendYield *float64    `json:"dividend_yield,omitempty"`
}

type PayoffRequest struct {
	Action string      `json:"action"`
	Payoff *PayoffSpec `json:"payoff,omitempty"`
}

type PayoffPoint struct {
	Spot   float64 `json:"spot"`
	Payoff float64 `json:"payoff"`
	Pnl    float64 `json:"pnl"`
}

// LegGreeks is the per-unit BSM model output for one leg at the current spot.
type LegGreeks struct {
	Action string  `json:"action"`
	Type   string  `json:"type"`
	Strike float64 `json:"strike"`
	Qty    float64 `json:"qty"`
	IV     float64 `json:"iv"`
	Price  float64 `json:"price"`
	Delta  float64 `json:"delta"`
	Gamma  float64 `json:"gamma"`
	Vega   float64 `json:"vega"`
	Theta  float64 `json:"theta"`
	Rho    float64 `json:"rho"`
}

// AggregateGreeks is signed and qty-scaled across all legs.
type AggregateGreeks struct {
	Delta float64 `json:"delta"`
	Gamma float64 `json:"gamma"`
	Vega  float64 `json:"vega"`
	Theta float64 `json:"theta"`
	Rho   float64 `json:"rho"`
}

type GreeksBlock struct {
	Net  AggregateGreeks `json:"net"`
	Legs []LegGreeks     `json:"legs"`
}

// ScenarioMatrix is indexed [spotIdx][shiftIdx]; Pnl = Value − net premium.
type ScenarioMatrix struct {
	DaysPassed        float64     `json:"days_passed"`
	TimeToExpiryYears float64     `json:"time_to_expiry_years"`
	Spots             []float64   `json:"spots"`
	IVShiftsPct       []float64   `json:"iv_shifts_pct"`
	Pnl               [][]float64 `json:"pnl"`
	Value             [][]float64 `json:"value"`
}

type PayoffReport struct {
	Version         string          `json:"version"`
	Spot            float64         `json:"spot"`
	NetPremium      float64         `json:"net_premium"`
	Expiry          []PayoffPoint   `json:"expiry"`
	MaxProfit       *float64        `json:"max_profit"`
	MaxLoss         *float64        `json:"max_loss"`
	UnboundedProfit bool            `json:"unbounded_profit"`
	UnboundedLoss   bool            `json:"unbounded_loss"`
	Breakevens      []float64       `json:"breakevens"`
	Assumptions     []string        `json:"assumptions"`
	Greeks          *GreeksBlock    `json:"greeks"`
	Scenarios       *ScenarioMatrix `json:"scenarios"`
}

// Payoff evaluates expiry payoff, breakevens, extrema, optional BSM Greeks and
// a spot × IV scenario matrix.
func (c *Client) Payoff(ctx context.Context, req PayoffRequest) (*PayoffReport, error) {
	req.Action = "payoff"
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("engine: encode request: %w", err)
	}
	raw, err := c.invoke(ctx, payload)
	if err != nil {
		return nil, err
	}
	var rep PayoffReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("engine: decode payoff report: %w", err)
	}
	return &rep, nil
}

// IndicatorSpec selects one indicator computation (indicators-v1). Single-period
// indicators (sma, ema, rsi, atr, bollinger) read Period; macd reads Fast/Slow/
// Signal; vwap takes no parameters. Bollinger's StdDev defaults to 2.0 when nil.
type IndicatorSpec struct {
	Type   string   `json:"type"`
	Period int      `json:"period,omitempty"`
	StdDev *float64 `json:"stddev,omitempty"`
	Fast   int      `json:"fast,omitempty"`
	Slow   int      `json:"slow,omitempty"`
	Signal int      `json:"signal,omitempty"`
}

type IndicatorsRequest struct {
	Action string `json:"action"`
	// Symbol is resolved by the HTTP layer; never sent to the sidecar.
	Symbol     string          `json:"symbol,omitempty"`
	Bars       []Bar           `json:"bars"`
	Indicators []IndicatorSpec `json:"indicators"`
}

// IndicatorLine is one named series aligned 1:1 with the request bars;
// positions where the indicator is not yet defined are null.
type IndicatorLine struct {
	Name   string     `json:"name"`
	Values []*float64 `json:"values"`
	Latest *float64   `json:"latest"`
}

type IndicatorSeries struct {
	Type   string          `json:"type"`
	Params map[string]any  `json:"params"`
	Lines  []IndicatorLine `json:"lines"`
}

type IndicatorsReport struct {
	Version string            `json:"version"`
	Bars    int               `json:"bars"`
	Series  []IndicatorSeries `json:"series"`
}

// Indicators evaluates one or more indicator specs over the given bars.
func (c *Client) Indicators(ctx context.Context, req IndicatorsRequest) (*IndicatorsReport, error) {
	req.Action = "indicators"
	req.Symbol = "" // resolved upstream; the sidecar only understands bars
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("engine: encode request: %w", err)
	}
	raw, err := c.invoke(ctx, payload)
	if err != nil {
		return nil, err
	}
	var rep IndicatorsReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("engine: decode indicators report: %w", err)
	}
	return &rep, nil
}
