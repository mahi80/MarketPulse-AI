package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheckHealth(t *testing.T) {
	if err := New("", time.Second).CheckHealth(); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("empty bin err = %v", err)
	}
	missing := New(filepath.Join(t.TempDir(), "no-such-engine"), time.Second)
	if err := missing.CheckHealth(); err == nil || !strings.Contains(err.Error(), "not executable") {
		t.Fatalf("missing bin err = %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("executable: %v", err)
	}
	if err := New(self, time.Second).CheckHealth(); err != nil {
		t.Fatalf("existing executable rejected: %v", err)
	}
}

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

func TestWalkForwardHappyPath(t *testing.T) {
	var gotStdin []byte
	c := &Client{
		Bin:     "fake-engine",
		Timeout: time.Second,
		run: func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
			gotStdin = stdin
			return []byte(`{"ok":true,"report":{"version":"walkforward-v2","windows":[{"index":0,"train_start_ts":100,"train_end_ts":390,"test_start_ts":400,"test_end_ts":690,"train_bars":2,"test_bars":2,"fast":3,"slow":8,"train":{"trades":1,"final_equity":100500,"total_return_pct":0.5,"max_drawdown_pct":0.1,"total_costs":12,"win_rate":1,"profit_factor":null},"test":{"trades":1,"final_equity":101000,"total_return_pct":0.4975,"max_drawdown_pct":0.2,"total_costs":11,"win_rate":1,"profit_factor":null}}],"oos":{"trades":1,"final_equity":101000,"total_return_pct":1.0,"max_drawdown_pct":0.2,"total_costs":11,"win_rate":1,"profit_factor":2.5},"oos_equity_curve":[[400,100500],[690,101000]],"benchmark":{"trades":1,"final_equity":102000,"total_return_pct":2.0,"max_drawdown_pct":0.0,"total_costs":10,"win_rate":1,"profit_factor":null},"oos_bars":2,"total_bars":4,"candidates_per_window":1}}`), nil
		},
	}
	qty := 5.0
	rep, err := c.WalkForward(context.Background(), WalkForwardRequest{
		Symbol: "SHOULD-NOT-REACH-ENGINE",
		Bars: []Bar{
			{Ts: 100, Open: 10, High: 11, Low: 9, Close: 10, Volume: 1},
			{Ts: 200, Open: 10, High: 11, Low: 9, Close: 10, Volume: 1},
		},
		Config:      ConfigSpec{Qty: &qty},
		WalkForward: &WalkForwardSpec{TrainBars: 30, TestBars: 10, FastGrid: []int{3}, SlowGrid: []int{8}},
	})
	if err != nil {
		t.Fatalf("WalkForward: %v", err)
	}
	if rep.Version != "walkforward-v2" || len(rep.Windows) != 1 || rep.Windows[0].Fast != 3 || rep.Windows[0].Slow != 8 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if rep.OOS.FinalEquity != 101000 || rep.OOS.WinRate == nil || *rep.OOS.WinRate != 1 || rep.OOS.ProfitFactor == nil || *rep.OOS.ProfitFactor != 2.5 {
		t.Fatalf("unexpected oos metrics: %+v", rep.OOS)
	}
	if rep.Benchmark.FinalEquity != 102000 || rep.Benchmark.ProfitFactor != nil {
		t.Fatalf("unexpected benchmark: %+v", rep.Benchmark)
	}
	if len(rep.OOSEquityCurve) != 2 || rep.OOSBars != 2 || rep.TotalBars != 4 || rep.CandidatesPerWindow != 1 {
		t.Fatalf("unexpected aggregate fields: %+v", rep)
	}
	if rep.Windows[0].Train.WinRate == nil || *rep.Windows[0].Train.WinRate != 1 {
		t.Fatalf("unexpected train metrics: %+v", rep.Windows[0].Train)
	}

	var sent map[string]any
	if err := json.Unmarshal(gotStdin, &sent); err != nil {
		t.Fatalf("stdin not JSON: %v", err)
	}
	if sent["action"] != "walkforward" {
		t.Fatalf("action = %v", sent["action"])
	}
	if _, ok := sent["symbol"]; ok {
		t.Fatalf("symbol must be stripped before reaching the sidecar: %v", sent["symbol"])
	}
	wf, _ := sent["walkforward"].(map[string]any)
	if wf["train_bars"] != float64(30) || wf["test_bars"] != float64(10) {
		t.Fatalf("walkforward spec not forwarded: %v", sent["walkforward"])
	}
	cfg, _ := sent["config"].(map[string]any)
	if cfg["qty"] != float64(5) {
		t.Fatalf("config not forwarded: %v", sent["config"])
	}
}

func TestWalkForwardRejected(t *testing.T) {
	c := &Client{
		Bin:     "fake",
		Timeout: time.Second,
		run: func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
			return []byte(`{"ok":false,"error":"walkforward: need at least train_bars + test_bars = 40 bars (have 20)"}`), errors.New("exit status 1")
		},
	}
	_, err := c.WalkForward(context.Background(), WalkForwardRequest{})
	if !errors.Is(err, ErrRejected) || !strings.Contains(err.Error(), "train_bars") {
		t.Fatalf("want ErrRejected with message, got %v", err)
	}
}

func TestPayoffHappyPath(t *testing.T) {
	var gotStdin []byte
	c := &Client{
		Bin:     "fake-engine",
		Timeout: time.Second,
		run: func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
			gotStdin = stdin
			return []byte(`{"ok":true,"report":{"version":"payoff-v1","spot":100,"net_premium":4,"expiry":[{"spot":90,"payoff":0,"pnl":-4},{"spot":110,"payoff":5,"pnl":1}],"max_profit":1,"max_loss":-4,"unbounded_profit":false,"unbounded_loss":false,"breakevens":[104],"assumptions":["European exercise","BSM"],"greeks":{"net":{"delta":0.3,"gamma":0.01,"vega":5,"theta":-2,"rho":1},"legs":[{"action":"buy","type":"call","strike":100,"qty":1,"iv":0.15,"price":3.2,"delta":0.55,"gamma":0.02,"vega":10,"theta":-4,"rho":2}]},"scenarios":{"days_passed":0,"time_to_expiry_years":0.019178,"spots":[90,110],"iv_shifts_pct":[-10,0,10],"pnl":[[-4,-4.1,-4.2],[0.9,1,0.8]],"value":[[0,-0.1,-0.2],[4.9,5,4.8]]}}}`), nil
		},
	}
	iv := 0.15
	steps := 9
	days := 7.0
	rep, err := c.Payoff(context.Background(), PayoffRequest{
		Payoff: &PayoffSpec{
			Spot: 100,
			Legs: []PayoffLeg{
				{Action: "buy", Type: "call", Strike: 100, Premium: 6, Qty: 1, IV: &iv},
				{Action: "sell", Type: "call", Strike: 105, Premium: 2, Qty: 1, IV: &iv},
			},
			PriceSteps:   &steps,
			DaysToExpiry: &days,
		},
	})
	if err != nil {
		t.Fatalf("Payoff: %v", err)
	}
	if rep.Version != "payoff-v1" || rep.NetPremium != 4 || len(rep.Expiry) != 2 || len(rep.Breakevens) != 1 || rep.Breakevens[0] != 104 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if rep.MaxProfit == nil || *rep.MaxProfit != 1 || rep.MaxLoss == nil || *rep.MaxLoss != -4 {
		t.Fatalf("unexpected extrema: %+v", rep)
	}
	if rep.UnboundedProfit || rep.UnboundedLoss || len(rep.Assumptions) != 2 {
		t.Fatalf("unexpected flags/assumptions: %+v", rep)
	}
	if rep.Greeks == nil || rep.Greeks.Net.Delta != 0.3 || len(rep.Greeks.Legs) != 1 || rep.Greeks.Legs[0].Price != 3.2 {
		t.Fatalf("unexpected greeks: %+v", rep.Greeks)
	}
	if rep.Scenarios == nil || len(rep.Scenarios.IVShiftsPct) != 3 || len(rep.Scenarios.Pnl) != 2 || len(rep.Scenarios.Pnl[0]) != 3 || rep.Scenarios.Value[1][1] != 5 {
		t.Fatalf("unexpected scenarios: %+v", rep.Scenarios)
	}

	var sent map[string]any
	if err := json.Unmarshal(gotStdin, &sent); err != nil {
		t.Fatalf("stdin not JSON: %v", err)
	}
	if sent["action"] != "payoff" {
		t.Fatalf("action = %v", sent["action"])
	}
	po, _ := sent["payoff"].(map[string]any)
	if po["spot"] != float64(100) || po["price_steps"] != float64(9) || po["days_to_expiry"] != float64(7) {
		t.Fatalf("payoff spec not forwarded: %v", sent["payoff"])
	}
	legs, _ := po["legs"].([]any)
	if len(legs) != 2 {
		t.Fatalf("legs not forwarded: %v", po["legs"])
	}
	first, _ := legs[0].(map[string]any)
	if first["action"] != "buy" || first["type"] != "call" || first["strike"] != float64(100) || first["iv"] != 0.15 {
		t.Fatalf("leg[0] not forwarded: %v", first)
	}
}

func TestPayoffRejectedAndNullReport(t *testing.T) {
	c := &Client{
		Bin:     "fake",
		Timeout: time.Second,
		run: func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
			return []byte(`{"ok":false,"error":"payoff.spot is required"}`), errors.New("exit status 1")
		},
	}
	_, err := c.Payoff(context.Background(), PayoffRequest{})
	if !errors.Is(err, ErrRejected) || !strings.Contains(err.Error(), "spot") {
		t.Fatalf("want ErrRejected with message, got %v", err)
	}

	c.run = func(ctx context.Context, bin string, stdin []byte) ([]byte, error) {
		return []byte(`{"ok":true,"report":null}`), nil
	}
	if _, err := c.Payoff(context.Background(), PayoffRequest{}); !errors.Is(err, ErrRejected) {
		t.Fatalf("want ErrRejected for null report, got %v", err)
	}
}
