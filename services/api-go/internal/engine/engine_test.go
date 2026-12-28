package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBacktestHappyPath(t *testing.T) {
	var gotStdin []byte
	c := &Client{
		Bin:     "fake-engine",
		Timeout: time.Second,
		run: func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
			gotStdin = stdin
			if bin != "fake-engine" {
				t.Fatalf("bin = %q", bin)
			}
			return []byte(`{"ok":true,"report":{"trades":[{"entry_ts":1,"exit_ts":2,"qty":10,"net_pnl":5}],"final_equity":100005,"total_return_pct":0.005,"max_drawdown_pct":0.1,"total_costs":12.5,"equity_curve":[[1,100000],[2,100005]]}}`), nil
		},
	}

	rep, err := c.Backtest(context.Background(), BacktestRequest{
		Bars:     []Bar{{Ts: 1, Open: 100, High: 101, Low: 99, Close: 100.5, Volume: 10}, {Ts: 2, Open: 100.5, High: 102, Low: 100, Close: 101, Volume: 12}},
		Strategy: StrategySpec{Type: "ema_cross", Fast: 2, Slow: 3, Qty: 10},
	})
	if err != nil {
		t.Fatalf("Backtest: %v", err)
	}
	if rep.FinalEquity != 100005 || len(rep.Trades) != 1 || rep.TotalCosts != 12.5 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if len(rep.EquityCurve) != 2 || rep.EquityCurve[1][1] != 100005 {
		t.Fatalf("unexpected equity curve: %+v", rep.EquityCurve)
	}

	// Request must have action forced to "backtest" and carry bars/strategy through.
	var sent map[string]any
	if err := json.Unmarshal(gotStdin, &sent); err != nil {
		t.Fatalf("stdin not JSON: %v", err)
	}
	if sent["action"] != "backtest" {
		t.Fatalf("action = %v", sent["action"])
	}
	if bars, _ := sent["bars"].([]any); len(bars) != 2 {
		t.Fatalf("bars not forwarded: %v", sent["bars"])
	}
}

func TestBacktestRejectedEvenWithNonZeroExit(t *testing.T) {
	c := &Client{
		Bin:     "fake",
		Timeout: time.Second,
		run: func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
			return []byte(`{"ok":false,"error":"strategy.slow must be > strategy.fast"}`), errors.New("exit status 1")
		},
	}
	_, err := c.Backtest(context.Background(), BacktestRequest{})
	if !errors.Is(err, ErrRejected) {
		t.Fatalf("want ErrRejected, got %v", err)
	}
	if !strings.Contains(err.Error(), "slow") {
		t.Fatalf("error should preserve engine message: %v", err)
	}
}

func TestBacktestTimeout(t *testing.T) {
	c := &Client{
		Bin:     "fake",
		Timeout: 5 * time.Millisecond,
		run: func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	_, err := c.Backtest(context.Background(), BacktestRequest{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want DeadlineExceeded, got %v", err)
	}
}

func TestBacktestGarbageOutput(t *testing.T) {
	c := &Client{
		Bin:     "fake",
		Timeout: time.Second,
		run: func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
			return []byte("not json at all"), nil
		},
	}
	if _, err := c.Backtest(context.Background(), BacktestRequest{}); err == nil {
		t.Fatal("want error for non-JSON engine output")
	}
}

func TestBacktestTransportError(t *testing.T) {
	c := &Client{
		Bin:     "fake",
		Timeout: time.Second,
		run: func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
			return nil, errors.New("exec: not found")
		},
	}
	_, err := c.Backtest(context.Background(), BacktestRequest{})
	if err == nil || errors.Is(err, ErrRejected) {
		t.Fatalf("want transport error (not ErrRejected), got %v", err)
	}
}
