package runs

import (
	"errors"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

func sampleRun() *Run {
	return &Run{
		Symbol:   "NIFTY-FUT",
		Bars:     60,
		Strategy: engine.StrategySpec{Type: "ema_cross", Fast: 9, Slow: 21, Qty: 75},
		Config:   engine.ConfigSpec{Segment: "futures"},
		Report: &engine.Report{
			Trades:         []engine.Trade{{EntryTs: 1, ExitTs: 2, Qty: 75, NetPnl: 10}},
			FinalEquity:    200010,
			TotalReturnPct: 0.005,
			MaxDrawdownPct: 1.2,
			TotalCosts:     500,
			EquityCurve:    [][2]float64{{1, 200000}, {2, 200010}},
		},
	}
}

func TestSaveGetRoundTrip(t *testing.T) {
	s := New(t.TempDir())
	run := sampleRun()
	if err := s.Save(run); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if run.ID == "" || !idRe.MatchString(run.ID) || run.CreatedAt.IsZero() {
		t.Fatalf("Save did not assign id/created_at: %+v", run)
	}
	got, err := s.Get(run.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != run.ID || got.Symbol != "NIFTY-FUT" || got.Report.FinalEquity != 200010 || len(got.Report.Trades) != 1 {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	if got.Report.EquityCurve[1][1] != 200010 {
		t.Fatalf("equity curve lost: %+v", got.Report.EquityCurve)
	}
}

func TestListNewestFirst(t *testing.T) {
	s := New(t.TempDir())
	base := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	r1 := sampleRun()
	r1.CreatedAt = base
	if err := s.Save(r1); err != nil {
		t.Fatal(err)
	}
	r2 := sampleRun()
	r2.CreatedAt = base.Add(time.Minute)
	if err := s.Save(r2); err != nil {
		t.Fatal(err)
	}
	list, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 || list[0].ID != r2.ID || list[1].ID != r1.ID {
		t.Fatalf("unexpected order: %+v", list)
	}
	if list[0].Trades != 1 || list[0].Strategy != "ema_cross" || list[0].Symbol != "NIFTY-FUT" {
		t.Fatalf("unexpected summary: %+v", list[0])
	}
}

func TestGetMissingAndInvalid(t *testing.T) {
	s := New(t.TempDir())
	if _, err := s.Get("does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if _, err := s.Get("../../etc/passwd"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("want ErrInvalidID, got %v", err)
	}
	if err := s.Save(&Run{ID: "bad id!", Report: &engine.Report{}}); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("want ErrInvalidID on save, got %v", err)
	}
	if err := s.Save(&Run{ID: "no-report"}); err == nil {
		t.Fatal("expected error for run without report")
	}
}

func TestListEmptyWhenDirMissing(t *testing.T) {
	s := New(t.TempDir() + "/nonexistent")
	list, err := s.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("want empty list, got %v %v", list, err)
	}
}
