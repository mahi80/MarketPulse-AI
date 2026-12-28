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

type response struct {
	OK     bool    `json:"ok"`
	Error  string  `json:"error"`
	Report *Report `json:"report"`
}

// Backtest runs a backtest in the engine and returns its report.
func (c *Client) Backtest(ctx context.Context, req BacktestRequest) (*Report, error) {
	req.Action = "backtest"
	req.Symbol = "" // resolved upstream; the sidecar only understands bars
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("engine: encode request: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	out, runErr := c.run(ctx, c.Bin, payload)

	var resp response
	decodeErr := json.Unmarshal(out, &resp)
	if resp.Error != "" {
		return nil, fmt.Errorf("%w: %s", ErrRejected, resp.Error)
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
	if !resp.OK || resp.Report == nil {
		return nil, fmt.Errorf("%w: empty report", ErrRejected)
	}
	return resp.Report, nil
}
