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

func TestRegimeHappyPath(t *testing.T) {
	var gotStdin []byte
	c := &Client{
		Bin:     "fake-engine",
		Timeout: time.Second,
		run: func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
			gotStdin = stdin
			return []byte(`{"ok":true,"report":{"version":"regime-v1","as_of_ts":400,"bars":4,"snapshot":{"version":"regime-v1","as_of_ts":400,"bar_index":3,"dimensions":[{"name":"trend","state":"trend-up","confidence":0.8,"evidence":["gap=+0.20%"]},{"name":"volatility","state":"normal","confidence":0.9,"evidence":["percentile=0.50"]}]},"timeline":[{"ts":100,"trend":"uncertain","volatility":"uncertain","participation":"uncertain","event":"normal"},{"ts":400,"trend":"trend-up","volatility":"normal","participation":"normal","event":"normal"}]}}`), nil
		},
	}
	dwell := 4
	thr := 0.6
	rep, err := c.Regime(context.Background(), RegimeRequest{
		Symbol: "SHOULD-NOT-REACH-ENGINE",
		Bars:   []Bar{{Ts: 100, Open: 100, High: 101, Low: 99, Close: 100.5, Volume: 10}},
		Regime: &RegimeConfig{MinDwellBars: &dwell, ConfidenceThreshold: &thr, Exchange: "bse"},
	})
	if err != nil {
		t.Fatalf("Regime: %v", err)
	}
	if rep.Version != "regime-v1" || rep.AsOfTs != 400 || rep.Bars != 4 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if len(rep.Snapshot.Dimensions) != 2 || rep.Snapshot.Dimensions[0].State != "trend-up" {
		t.Fatalf("unexpected snapshot: %+v", rep.Snapshot)
	}
	if len(rep.Timeline) != 2 || rep.Timeline[1].Event != "normal" {
		t.Fatalf("unexpected timeline: %+v", rep.Timeline)
	}
	var sent map[string]any
	if err := json.Unmarshal(gotStdin, &sent); err != nil {
		t.Fatalf("stdin not JSON: %v", err)
	}
	if sent["action"] != "regime" {
		t.Fatalf("action = %v", sent["action"])
	}
	if _, ok := sent["symbol"]; ok {
		t.Fatalf("symbol must be stripped before reaching the sidecar: %v", sent["symbol"])
	}
	regime, _ := sent["regime"].(map[string]any)
	if regime["exchange"] != "bse" || regime["min_dwell_bars"] != float64(4) {
		t.Fatalf("regime config not forwarded: %v", sent["regime"])
	}
}

func TestRegimeRejectedAndGarbage(t *testing.T) {
	c := &Client{
		Bin:     "fake",
		Timeout: time.Second,
		run: func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
			return []byte(`{"ok":false,"error":"regime.exchange: unknown exchange \"nyse\""}`), errors.New("exit status 1")
		},
	}
	_, err := c.Regime(context.Background(), RegimeRequest{})
	if !errors.Is(err, ErrRejected) || !strings.Contains(err.Error(), "exchange") {
		t.Fatalf("want ErrRejected with message, got %v", err)
	}

	c.run = func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
		return []byte(`{"ok":true,"report":null}`), nil
	}
	if _, err := c.Regime(context.Background(), RegimeRequest{}); !errors.Is(err, ErrRejected) {
		t.Fatalf("want ErrRejected for null report, got %v", err)
	}
}
