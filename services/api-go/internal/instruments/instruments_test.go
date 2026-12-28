package instruments

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSeedRegistryIsValid(t *testing.T) {
	all := Builtins()
	if len(all) != 30 {
		t.Fatalf("seed count = %d, want 30", len(all))
	}
	seen := map[string]bool{}
	for _, in := range all {
		if seen[in.Symbol] {
			t.Fatalf("duplicate seed symbol %s", in.Symbol)
		}
		seen[in.Symbol] = true
		if in.Builtin != true || in.Source != SourceSeed {
			t.Fatalf("%s: builtin/source = %v/%q", in.Symbol, in.Builtin, in.Source)
		}
		if in.Currency != CurrencyINR || in.Status != StatusActive {
			t.Fatalf("%s: currency/status = %q/%q", in.Symbol, in.Currency, in.Status)
		}
		if in.Exchange != ExchangeNSE && in.Exchange != ExchangeBSE && in.Exchange != ExchangeMCX {
			t.Fatalf("%s: exchange %q", in.Symbol, in.Exchange)
		}
		if in.LotSize <= 0 || in.TickSize <= 0 {
			t.Fatalf("%s: lot=%d tick=%v", in.Symbol, in.LotSize, in.TickSize)
		}
		seg, ok := segmentFor(in.Type)
		if !ok || in.Segment != seg {
			t.Fatalf("%s: type=%q segment=%q", in.Symbol, in.Type, in.Segment)
		}
		if in.Type == TypeEquity {
			if !isinRe.MatchString(in.ISIN) {
				t.Fatalf("%s: bad ISIN %q", in.Symbol, in.ISIN)
			}
			if in.LotSize != 1 || in.TickSize != defaultEquityTick {
				t.Fatalf("%s: equity lot/tick = %d/%v", in.Symbol, in.LotSize, in.TickSize)
			}
		}
		if in.Type == TypeIndex && in.ISIN != "" {
			t.Fatalf("%s: index must not carry an ISIN", in.Symbol)
		}
		if in.Type == TypeCommodity {
			if in.Exchange != ExchangeMCX || in.Segment != SegmentCommodity || in.ISIN != "" {
				t.Fatalf("%s: commodity exchange/segment/isin = %q/%q/%q", in.Symbol, in.Exchange, in.Segment, in.ISIN)
			}
		}
	}
	// Spot-check published index lot sizes.
	wantLots := map[string]int{
		"NIFTY": 65, "BANKNIFTY": 30, "FINNIFTY": 60, "MIDCPNIFTY": 120, "NIFTYNXT50": 25,
		"SENSEX": 20, "BANKEX": 30, "SENSEX50": 75,
	}
	for sym, lot := range wantLots {
		b, ok := builtinBySymbol[sym]
		if !ok {
			t.Fatalf("missing seed index %s", sym)
		}
		if b.LotSize != lot || b.TickSize != defaultDerivTick || b.Segment != SegmentIndex {
			t.Fatalf("%s: lot=%d tick=%v segment=%q", sym, b.LotSize, b.TickSize, b.Segment)
		}
	}
	// Spot-check seeded MCX commodity contracts (lot size in price-quote units).
	wantCommodities := map[string]struct {
		lot  int
		tick float64
	}{
		"CRUDEOIL":   {100, 1},
		"CRUDEOILM":  {10, 1},
		"GOLD":       {100, 1},
		"GOLDM":      {10, 1},
		"SILVER":     {30, 1},
		"SILVERM":    {5, 1},
		"NATURALGAS": {1250, 0.1},
		"NATGASMINI": {250, 0.1},
		"COPPER":     {2500, defaultDerivTick},
		"ZINC":       {5000, defaultDerivTick},
	}
	for sym, want := range wantCommodities {
		b, ok := builtinBySymbol[sym]
		if !ok {
			t.Fatalf("missing seed commodity %s", sym)
		}
		if b.Exchange != ExchangeMCX || b.Type != TypeCommodity || b.Segment != SegmentCommodity {
			t.Fatalf("%s: exchange/type/segment = %q/%q/%q", sym, b.Exchange, b.Type, b.Segment)
		}
		if b.LotSize != want.lot || b.TickSize != want.tick {
			t.Fatalf("%s: lot=%d tick=%v (want %d/%v)", sym, b.LotSize, b.TickSize, want.lot, want.tick)
		}
	}
}

func TestNormalizeValidCasesAndDefaults(t *testing.T) {
	in := Instrument{
		Symbol: " nifty-fut ", Name: "  Nifty   Futures ", Exchange: "nse", Type: "Future",
		Underlying: "nifty", LotSize: 65, Aliases: []string{"nifty fut", "NIFTY FUT", "", "NIFTY-FUT", "Nifty 50"},
	}
	if err := Normalize(&in); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if in.Symbol != "NIFTY-FUT" || in.Name != "Nifty Futures" || in.Exchange != "NSE" || in.Type != "future" {
		t.Fatalf("canonical basics: %+v", in)
	}
	if in.Segment != SegmentFutures || in.Underlying != "NIFTY" || in.Currency != CurrencyINR || in.Status != StatusActive {
		t.Fatalf("derived fields: %+v", in)
	}
	if in.TickSize != defaultDerivTick || in.Source != SourceUser || in.Builtin {
		t.Fatalf("defaults: tick=%v source=%q builtin=%v", in.TickSize, in.Source, in.Builtin)
	}
	if len(in.Aliases) != 2 || in.Aliases[0] != "NIFTY FUT" || in.Aliases[1] != "NIFTY 50" {
		t.Fatalf("aliases = %v", in.Aliases)
	}

	eq := Instrument{Symbol: "xyz", Name: "Xyz Ltd", Exchange: "bse", Type: "equity"}
	if err := Normalize(&eq); err != nil {
		t.Fatalf("equity: %v", err)
	}
	if eq.Symbol != "XYZ" || eq.Segment != SegmentEquity || eq.LotSize != 1 || eq.TickSize != defaultEquityTick {
		t.Fatalf("equity defaults: %+v", eq)
	}

	opt := Instrument{
		Symbol: "NIFTY-20261231-24000-CE", Name: "Nifty 24000 CE Dec 2026", Exchange: "NSE", Type: "option",
		Underlying: "NIFTY", LotSize: 65, Expiry: "2026-12-31", Strike: 24000, OptionType: "ce",
	}
	if err := Normalize(&opt); err != nil {
		t.Fatalf("option: %v", err)
	}
	if opt.OptionType != "CE" || opt.Segment != SegmentOptions {
		t.Fatalf("option normalized: %+v", opt)
	}

	com := Instrument{Symbol: "crudeoil-fut", Name: "Crude Oil Futures", Exchange: "mcx", Type: "commodity", LotSize: 100, TickSize: 1}
	if err := Normalize(&com); err != nil {
		t.Fatalf("commodity: %v", err)
	}
	if com.Symbol != "CRUDEOIL-FUT" || com.Exchange != "MCX" || com.Segment != SegmentCommodity || com.TickSize != 1 {
		t.Fatalf("commodity normalized: %+v", com)
	}
}

func TestNormalizeRejectsInvalid(t *testing.T) {
	future := func() Instrument {
		return Instrument{Symbol: "NIFTY-FUT", Name: "Nifty Futures", Exchange: "NSE", Type: "future", Underlying: "NIFTY", LotSize: 65}
	}
	option := func() Instrument {
		return Instrument{Symbol: "NIFTY-24000-CE", Name: "Nifty CE", Exchange: "NSE", Type: "option", Underlying: "NIFTY", LotSize: 65, Expiry: "2026-12-31", Strike: 24000, OptionType: "CE"}
	}
	index := func() Instrument {
		return Instrument{Symbol: "NIFTY", Name: "Nifty 50", Exchange: "NSE", Type: "index", LotSize: 65}
	}
	equity := func() Instrument {
		return Instrument{Symbol: "XYZ", Name: "Xyz Ltd", Exchange: "NSE", Type: "equity", ISIN: "INE002A01018"}
	}
	commodity := func() Instrument {
		return Instrument{Symbol: "CRUDEOIL-FUT", Name: "Crude Oil Futures", Exchange: "MCX", Type: "commodity", LotSize: 100}
	}
	cases := []struct {
		name   string
		mutate func(*Instrument)
		want   string
	}{
		{"empty symbol", func(i *Instrument) { i.Symbol = " " }, "invalid symbol"},
		{"bad symbol", func(i *Instrument) { i.Symbol = "../evil" }, "invalid symbol"},
		{"empty name", func(i *Instrument) { i.Name = "  " }, "name is required"},
		{"long name", func(i *Instrument) { i.Name = strings.Repeat("x", 121) }, "name is too long"},
		{"bad exchange", func(i *Instrument) { i.Exchange = "NYSE" }, "exchange must be NSE, BSE or MCX"},
		{"bad type", func(i *Instrument) { i.Type = "etf" }, "type must be index, equity, future, option or commodity"},
		{"bad currency", func(i *Instrument) { i.Currency = "USD" }, "currency must be INR"},
		{"bad status", func(i *Instrument) { i.Status = "paused" }, "status must be active or inactive"},
		{"future no underlying", func(i *Instrument) { i.Underlying = "" }, "underlying is required for futures"},
		{"future bad underlying", func(i *Instrument) { i.Underlying = "../x" }, "invalid underlying"},
		{"future no lot", func(i *Instrument) { i.LotSize = 0 }, "lot_size must be > 0 for futures"},
		{"future bad expiry", func(i *Instrument) { i.Expiry = "31-12-2026" }, "must be YYYY-MM-DD"},
		{"future strike", func(i *Instrument) { i.Strike = 100 }, "strike and option_type are only valid for options"},
		{"future isin", func(i *Instrument) { i.ISIN = "INE002A01018" }, "isin is only valid for equities"},
		{"negative tick", func(i *Instrument) { i.TickSize = -0.05 }, "tick_size must be"},
		{"huge lot", func(i *Instrument) { i.LotSize = maxLotSize + 1 }, "unreasonably large"},
		{"too many aliases", func(i *Instrument) {
			i.Aliases = []string{"A1", "A2", "A3", "A4", "A5", "A6", "A7", "A8", "A9", "A10", "A11"}
		}, "too many aliases"},
		{"long alias", func(i *Instrument) { i.Aliases = []string{strings.Repeat("A", 41)} }, "alias"},
	}
	for _, tc := range cases {
		in := future()
		tc.mutate(&in)
		err := Normalize(&in)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !(errors.Is(err, ErrInvalid) || errors.Is(err, ErrInvalidSymbol)) {
			t.Errorf("%s: err = %v, want ErrInvalid/ErrInvalidSymbol containing %q", tc.name, err, tc.want)
		}
	}

	// Type-specific rules on index / equity / option bases.
	typeCheck := []struct {
		name   string
		base   func() Instrument
		mutate func(*Instrument)
		want   string
	}{
		{"index underlying", index, func(i *Instrument) { i.Underlying = "NIFTY" }, "only valid for future and option"},
		{"index no lot", index, func(i *Instrument) { i.LotSize = 0 }, "lot_size is required for index"},
		{"index isin", index, func(i *Instrument) { i.ISIN = "INE002A01018" }, "do not carry an ISIN"},
		{"index expiry", index, func(i *Instrument) { i.Expiry = "2026-12-31" }, "only valid for derivative"},
		{"equity underlying", equity, func(i *Instrument) { i.Underlying = "XYZ" }, "only valid for future and option"},
		{"equity strike", equity, func(i *Instrument) { i.Strike = 10 }, "only valid for derivative"},
		{"equity bad isin", equity, func(i *Instrument) { i.ISIN = "INE123" }, "not a valid 12-character ISIN"},
		{"option no expiry", option, func(i *Instrument) { i.Expiry = "" }, "expiry is required for options"},
		{"option bad expiry", option, func(i *Instrument) { i.Expiry = "2026-02-30" }, "must be YYYY-MM-DD"},
		{"option bad type", option, func(i *Instrument) { i.OptionType = "XX" }, "option_type must be CE or PE"},
		{"option no strike", option, func(i *Instrument) { i.Strike = 0 }, "strike must be > 0"},
		{"option no lot", option, func(i *Instrument) { i.LotSize = 0 }, "lot_size must be > 0 for options"},
		{"option no underlying", option, func(i *Instrument) { i.Underlying = "" }, "underlying is required for options"},
		{"option isin", option, func(i *Instrument) { i.ISIN = "INE002A01018" }, "isin is only valid for equities"},
		{"commodity on nse", commodity, func(i *Instrument) { i.Exchange = "NSE" }, "commodity instruments must be listed on MCX"},
		{"commodity on bse", commodity, func(i *Instrument) { i.Exchange = "BSE" }, "commodity instruments must be listed on MCX"},
		{"index on mcx", index, func(i *Instrument) { i.Exchange = "MCX" }, "must be listed on NSE or BSE"},
		{"equity on mcx", equity, func(i *Instrument) { i.Exchange = "MCX" }, "must be listed on NSE or BSE"},
		{"commodity underlying", commodity, func(i *Instrument) { i.Underlying = "CRUDEOIL" }, "only valid for future and option"},
		{"commodity isin", commodity, func(i *Instrument) { i.ISIN = "INE002A01018" }, "isin is only valid for equities"},
		{"commodity expiry", commodity, func(i *Instrument) { i.Expiry = "2026-12-31" }, "only valid for derivative"},
		{"commodity strike", commodity, func(i *Instrument) { i.Strike = 100 }, "only valid for derivative"},
		{"commodity no lot", commodity, func(i *Instrument) { i.LotSize = 0 }, "lot_size must be > 0 for commodity"},
	}
	for _, tc := range typeCheck {
		in := tc.base()
		tc.mutate(&in)
		err := Normalize(&in)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !(errors.Is(err, ErrInvalid) || errors.Is(err, ErrInvalidSymbol)) {
			t.Errorf("%s: err = %v, want ErrInvalid/ErrInvalidSymbol containing %q", tc.name, err, tc.want)
		}
	}
}

func TestStoreCRUDAndBuiltinProtection(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	t1 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return t1 }

	list, err := s.List()
	if err != nil || len(list) != 30 {
		t.Fatalf("list seed: %d %v", len(list), err)
	}
	for i := 1; i < len(list); i++ {
		if list[i-1].Symbol > list[i].Symbol {
			t.Fatalf("list not sorted by symbol at %d: %s > %s", i, list[i-1].Symbol, list[i].Symbol)
		}
	}

	// Built-ins are read-only.
	if _, _, err := s.Upsert(Instrument{Symbol: "NIFTY", Name: "Hacked", Exchange: "NSE", Type: "index", LotSize: 1}); !errors.Is(err, ErrBuiltin) {
		t.Fatalf("upsert builtin: %v, want ErrBuiltin", err)
	}
	if err := s.Delete("nifty"); !errors.Is(err, ErrBuiltin) {
		t.Fatalf("delete builtin: %v, want ErrBuiltin", err)
	}
	got, err := s.Get("nifty")
	if err != nil || got.Symbol != "NIFTY" || got.LotSize != 65 || !got.Builtin {
		t.Fatalf("get builtin: %+v %v", got, err)
	}
	gold, err := s.Get("gold")
	if err != nil || gold.Exchange != ExchangeMCX || gold.Type != TypeCommodity || gold.LotSize != 100 || gold.TickSize != 1 || !gold.Builtin {
		t.Fatalf("get builtin commodity: %+v %v", gold, err)
	}
	if _, _, err := s.Upsert(Instrument{Symbol: "GOLD", Name: "Spoof", Exchange: "MCX", Type: "commodity", LotSize: 1}); !errors.Is(err, ErrBuiltin) {
		t.Fatalf("upsert builtin commodity: %v, want ErrBuiltin", err)
	}

	// Create custom future; spoofed store-managed fields are ignored.
	created, isNew, err := s.Upsert(Instrument{
		Symbol: "BANKNIFTY-FUT", Name: "Bank Nifty Futures (continuous)", Exchange: "nse", Type: "future",
		Underlying: "banknifty", LotSize: 30,
		Segment: "OPTIONS", Source: "seed:fake", Builtin: true, CreatedAt: "1999-01-01T00:00:00Z",
	})
	if err != nil || !isNew {
		t.Fatalf("upsert custom: new=%v err=%v", isNew, err)
	}
	if created.Segment != SegmentFutures || created.Source != SourceUser || created.Builtin {
		t.Fatalf("managed fields spoofed: %+v", created)
	}
	if created.CreatedAt != t1.Format(time.RFC3339) || created.UpdatedAt != created.CreatedAt {
		t.Fatalf("timestamps: %+v", created)
	}

	// Replace preserves CreatedAt and bumps UpdatedAt.
	t2 := t1.Add(2 * time.Hour)
	s.now = func() time.Time { return t2 }
	updated, isNew, err := s.Upsert(Instrument{
		Symbol: "BANKNIFTY-FUT", Name: "Bank Nifty Futures", Exchange: "nse", Type: "future",
		Underlying: "banknifty", LotSize: 30, Status: "inactive",
	})
	if err != nil || isNew {
		t.Fatalf("replace custom: new=%v err=%v", isNew, err)
	}
	if updated.CreatedAt != t1.Format(time.RFC3339) || updated.UpdatedAt != t2.Format(time.RFC3339) || updated.Status != StatusInactive {
		t.Fatalf("replace result: %+v", updated)
	}

	// Persisted across store instances.
	reloaded, err := New(dir).Get("BANKNIFTY-FUT")
	if err != nil || reloaded.Name != "Bank Nifty Futures" || reloaded.LotSize != 30 || reloaded.Builtin {
		t.Fatalf("reload: %+v %v", reloaded, err)
	}

	list, err = s.List()
	if err != nil || len(list) != 31 {
		t.Fatalf("list with custom: %d %v", len(list), err)
	}

	if err := s.Delete("banknifty-fut"); err != nil {
		t.Fatalf("delete custom: %v", err)
	}
	if _, err := s.Get("BANKNIFTY-FUT"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted: %v, want ErrNotFound", err)
	}
	if err := s.Delete("BANKNIFTY-FUT"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing: %v, want ErrNotFound", err)
	}
	if _, err := s.Get("../evil"); !errors.Is(err, ErrInvalidSymbol) {
		t.Fatalf("get invalid symbol: %v", err)
	}
	if err := s.Delete("bad symbol"); !errors.Is(err, ErrInvalidSymbol) {
		t.Fatalf("delete invalid symbol: %v", err)
	}
}

func TestStoreCorruptFileSurfacesError(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if _, _, err := s.Upsert(Instrument{Symbol: "CUSTOM1", Name: "Custom One", Exchange: "NSE", Type: "equity"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "BROKEN.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("corrupt list err = %v", err)
	}
	if _, err := s.Get("BROKEN"); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("corrupt get err = %v", err)
	}
}
