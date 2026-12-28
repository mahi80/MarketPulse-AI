package journal

import (
	"errors"
	"math"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestNormalizeValidation(t *testing.T) {
	base := func() Entry {
		return Entry{Symbol: "NIFTY", Side: "long", Thesis: "Breakout above VWAP"}
	}
	cases := []struct {
		name   string
		mutate func(*Entry)
		want   string
	}{
		{"missing symbol", func(e *Entry) { e.Symbol = "  " }, "symbol is required"},
		{"bad side", func(e *Entry) { e.Side = "sideways" }, "side must be long or short"},
		{"bad status", func(e *Entry) { e.Status = "archived" }, "status must be planned, open or closed"},
		{"bad segment", func(e *Entry) { e.Segment = "crypto" }, "segment must be options, futures or equity"},
		{"missing thesis", func(e *Entry) { e.Thesis = "   " }, "thesis is required (why this trade)"},
		{"confidence low", func(e *Entry) { e.Confidence = ptr(0) }, "confidence must be within 1..=5"},
		{"confidence high", func(e *Entry) { e.Confidence = ptr(6) }, "confidence must be within 1..=5"},
		{"entry price zero", func(e *Entry) { e.EntryPrice = ptr(0.0) }, "entry_price must be a positive number"},
		{"qty negative", func(e *Entry) { e.Qty = ptr(-1.0) }, "qty must be a positive number"},
		{"planned risk negative", func(e *Entry) { e.PlannedRisk = ptr(-5.0) }, "planned_risk must be >= 0"},
		{"long stop above entry", func(e *Entry) {
			e.EntryPrice = ptr(100.0)
			e.StopLoss = ptr(101.0)
		}, "stop_loss must be below entry_price for a long entry"},
		{"long target below entry", func(e *Entry) {
			e.EntryPrice = ptr(100.0)
			e.Target = ptr(95.0)
		}, "target must be above entry_price for a long entry"},
		{"short stop below entry", func(e *Entry) {
			e.Side = "short"
			e.EntryPrice = ptr(100.0)
			e.StopLoss = ptr(99.0)
		}, "stop_loss must be above entry_price for a short entry"},
		{"short target above entry", func(e *Entry) {
			e.Side = "short"
			e.EntryPrice = ptr(100.0)
			e.Target = ptr(105.0)
		}, "target must be below entry_price for a short entry"},
		{"closed without exit", func(e *Entry) {
			e.Status = "closed"
			e.EntryPrice = ptr(100.0)
		}, "exit_price is required when status is closed"},
		{"exit on open", func(e *Entry) {
			e.Status = "open"
			e.ExitPrice = ptr(105.0)
		}, "exit_price requires status closed"},
		{"exit reason on planned", func(e *Entry) { e.ExitReason = "target hit" }, "exit_reason requires status closed"},
		{"too many tags", func(e *Entry) {
			e.Tags = []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}
		}, "tags: at most 10 tags"},
		{"long tag", func(e *Entry) {
			e.Tags = []string{"this-tag-is-longer-than-forty-characters-for-sure!!"}
		}, "tags must be at most 40 characters each"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := base()
			tc.mutate(&e)
			err := Normalize(&e)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("got err %v, want %q", err, tc.want)
			}
		})
	}
}

func TestNormalizeDerivesLongPlanAndSkipsDerivationShort(t *testing.T) {
	e := Entry{
		Symbol:     " nifty ",
		Side:       "LONG",
		Thesis:     "  Pullback to 20 EMA  ",
		EntryPrice: ptr(23500.0),
		StopLoss:   ptr(23460.0),
		Target:     ptr(23620.0),
		Qty:        ptr(75.0),
		Tags:       []string{" ORB ", "orb", "VWAP", ""},
	}
	if err := Normalize(&e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if e.Symbol != "nifty" || e.Side != "long" || e.Status != StatusPlanned {
		t.Fatalf("normalisation wrong: %+v", e)
	}
	if e.Thesis != "Pullback to 20 EMA" {
		t.Fatalf("thesis not trimmed: %q", e.Thesis)
	}
	if e.PlannedRisk == nil || !approx(*e.PlannedRisk, 3000) {
		t.Fatalf("planned risk = %v, want 3000", e.PlannedRisk)
	}
	if len(e.Tags) != 2 || e.Tags[0] != "ORB" || e.Tags[1] != "VWAP" {
		t.Fatalf("tags not normalised: %v", e.Tags)
	}
	if e.RealizedPnl != nil || e.RMultiple != nil {
		t.Fatalf("planned entry must not carry realized fields: %+v", e)
	}
}

func TestNormalizeClosedLongComputesRealizedAndR(t *testing.T) {
	e := Entry{
		Symbol:     "NIFTY",
		Side:       "long",
		Status:     "closed",
		Thesis:     "ORB long",
		EntryPrice: ptr(23500.0),
		StopLoss:   ptr(23460.0),
		Qty:        ptr(75.0),
		ExitPrice:  ptr(23600.0),
		ExitReason: "target hit",
	}
	if err := Normalize(&e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if e.PlannedRisk == nil || !approx(*e.PlannedRisk, 3000) {
		t.Fatalf("planned risk = %v, want 3000", e.PlannedRisk)
	}
	if e.RealizedPnl == nil || !approx(*e.RealizedPnl, 7500) {
		t.Fatalf("realized pnl = %v, want 7500", e.RealizedPnl)
	}
	if e.RMultiple == nil || !approx(*e.RMultiple, 2.5) {
		t.Fatalf("r multiple = %v, want 2.5", e.RMultiple)
	}
}

func TestNormalizeClosedShortComputesRealizedAndR(t *testing.T) {
	e := Entry{
		Symbol:     "BANKNIFTY",
		Side:       "short",
		Status:     "closed",
		Thesis:     "Failed breakout short",
		EntryPrice: ptr(48000.0),
		StopLoss:   ptr(48080.0),
		Qty:        ptr(30.0),
		ExitPrice:  ptr(47920.0),
	}
	if err := Normalize(&e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !approx(*e.PlannedRisk, 2400) {
		t.Fatalf("planned risk = %v, want 2400", *e.PlannedRisk)
	}
	if !approx(*e.RealizedPnl, 2400) {
		t.Fatalf("realized pnl = %v, want 2400", *e.RealizedPnl)
	}
	if !approx(*e.RMultiple, 1.0) {
		t.Fatalf("r multiple = %v, want 1.0", *e.RMultiple)
	}
}

func TestNormalizeClosedShortLossIsNegative(t *testing.T) {
	e := Entry{
		Symbol:     "BANKNIFTY",
		Side:       "short",
		Status:     "closed",
		Thesis:     "Failed breakout short",
		EntryPrice: ptr(48000.0),
		StopLoss:   ptr(48080.0),
		Qty:        ptr(30.0),
		ExitPrice:  ptr(48040.0),
	}
	if err := Normalize(&e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !approx(*e.RealizedPnl, -1200) {
		t.Fatalf("realized pnl = %v, want -1200", *e.RealizedPnl)
	}
	if !approx(*e.RMultiple, -0.5) {
		t.Fatalf("r multiple = %v, want -0.5", *e.RMultiple)
	}
}

func TestNormalizeClosedWithoutRiskHasNoR(t *testing.T) {
	e := Entry{
		Symbol:     "NIFTY",
		Side:       "long",
		Status:     "closed",
		Thesis:     "Manual exit",
		EntryPrice: ptr(100.0),
		Qty:        ptr(10.0),
		ExitPrice:  ptr(110.0),
	}
	if err := Normalize(&e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !approx(*e.RealizedPnl, 100) {
		t.Fatalf("realized pnl = %v, want 100", *e.RealizedPnl)
	}
	if e.RMultiple != nil {
		t.Fatalf("r multiple should be nil without planned risk, got %v", *e.RMultiple)
	}
}

func TestNormalizeExplicitValuesWin(t *testing.T) {
	e := Entry{
		Symbol:      "NIFTY",
		Side:        "long",
		Status:      "closed",
		Thesis:      "Manual overrides",
		EntryPrice:  ptr(100.0),
		StopLoss:    ptr(95.0),
		Qty:         ptr(10.0),
		PlannedRisk: ptr(80.0),
		ExitPrice:   ptr(110.0),
		RealizedPnl: ptr(60.0),
	}
	if err := Normalize(&e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !approx(*e.PlannedRisk, 80) || !approx(*e.RealizedPnl, 60) || !approx(*e.RMultiple, 0.75) {
		t.Fatalf("explicit values not respected: %+v", e)
	}
}

func TestNormalizeNonClosedClearsRealized(t *testing.T) {
	e := Entry{
		Symbol:      "NIFTY",
		Side:        "long",
		Status:      "open",
		Thesis:      "Still running",
		RealizedPnl: ptr(100.0),
	}
	// RealizedPnl is a server-managed field; Normalize drops it unless closed.
	if err := Normalize(&e); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if e.RealizedPnl != nil || e.RMultiple != nil {
		t.Fatalf("non-closed entry kept realized fields: %+v", e)
	}
}

func newTestStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 28, 9, 15, 0, 0, time.UTC)
	s := New(t.TempDir())
	s.now = func() time.Time { return now }
	return s, &now
}

func TestStoreCRUDAndListOrder(t *testing.T) {
	s, now := newTestStore(t)

	e1 := &Entry{Symbol: "NIFTY", Side: "long", Thesis: "first"}
	if err := s.Create(e1); err != nil {
		t.Fatalf("create e1: %v", err)
	}
	if e1.ID == "" || e1.CreatedAt.IsZero() || e1.UpdatedAt.IsZero() {
		t.Fatalf("create did not assign metadata: %+v", e1)
	}

	*now = now.Add(time.Minute)
	e2 := &Entry{Symbol: "BANKNIFTY", Side: "short", Thesis: "second", Status: "open"}
	if err := s.Create(e2); err != nil {
		t.Fatalf("create e2: %v", err)
	}

	got, err := s.Get(e1.ID)
	if err != nil || got.Thesis != "first" {
		t.Fatalf("get e1: %v %+v", err, got)
	}

	list, err := s.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 || list[0].ID != e2.ID || list[1].ID != e1.ID {
		t.Fatalf("list order wrong: %+v", list)
	}

	// Update preserves id/created_at and bumps updated_at.
	*now = now.Add(2 * time.Minute)
	upd := &Entry{
		Symbol:     "NIFTY",
		Side:       "long",
		Status:     "closed",
		Thesis:     "first, updated",
		EntryPrice: ptr(100.0),
		StopLoss:   ptr(98.0),
		Qty:        ptr(10.0),
		ExitPrice:  ptr(104.0),
	}
	if err := s.Update(e1.ID, upd); err != nil {
		t.Fatalf("update: %v", err)
	}
	if upd.ID != e1.ID || !upd.CreatedAt.Equal(e1.CreatedAt) {
		t.Fatalf("update changed identity: %+v", upd)
	}
	if !upd.UpdatedAt.After(e1.CreatedAt) {
		t.Fatalf("updated_at not bumped: %v <= %v", upd.UpdatedAt, e1.CreatedAt)
	}
	if upd.RealizedPnl == nil || !approx(*upd.RealizedPnl, 40) || !approx(*upd.RMultiple, 2.0) {
		t.Fatalf("update did not derive realized/R: %+v", upd)
	}

	if err := s.Delete(e1.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := s.Get(e1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}
	if err := s.Delete(e1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestStoreInvalidIDsAndValidation(t *testing.T) {
	s, _ := newTestStore(t)
	for _, id := range []string{"", "../etc", "-bad", "a b", "x/y"} {
		if _, err := s.Get(id); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("Get(%q) err = %v, want ErrInvalidID", id, err)
		}
		if err := s.Update(id, &Entry{Symbol: "X", Side: "long", Thesis: "t"}); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("Update(%q) err = %v, want ErrInvalidID", id, err)
		}
		if err := s.Delete(id); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("Delete(%q) err = %v, want ErrInvalidID", id, err)
		}
	}
	if err := s.Create(&Entry{Symbol: "X", Side: "long"}); err == nil || err.Error() != "thesis is required (why this trade)" {
		t.Fatalf("Create without thesis err = %v", err)
	}
	if err := s.Update("abc", &Entry{Symbol: "X", Side: "long", Thesis: "t"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update missing err = %v, want ErrNotFound", err)
	}
	if list, err := s.List(); err != nil || len(list) != 0 {
		t.Fatalf("empty list: %v %v", err, list)
	}
}
