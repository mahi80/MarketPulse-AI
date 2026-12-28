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

type ConfigSpec struct {
	InitialEquity *float64 `json:"initial_equity,omitempty"`
	Qty           *float64 `json:"qty,omitempty"`
	SlippageBps   *float64 `json:"slippage_bps,omitempty"`
	Segment       string   `json:"segment,omitempty"`
	CloseAtEnd    *bool    `json:"close_at_end,omitempty"`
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
	NetPnl     float64 `json:"net_pnl"`
}

type Report struct {
	Trades         []Trade      `json:"trades"`
	FinalEquity    float64      `json:"final_equity"`
	TotalReturnPct float64      `json:"total_return_pct"`
	MaxDrawdownPct float64      `json:"max_drawdown_pct"`
	TotalCosts     float64      `json:"total_costs"`
	EquityCurve    [][2]float64 `json:"equity_curve"`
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
