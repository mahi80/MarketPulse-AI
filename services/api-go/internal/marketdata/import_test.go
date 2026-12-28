package marketdata

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

type fakeProvider struct {
	name    string
	source  string
	bars    []engine.Bar
	fetches int
	err     error
}

func (f *fakeProvider) Name() string   { return f.name }
func (f *fakeProvider) Source() string { return f.source }
func (f *fakeProvider) Fetch(ctx context.Context, q Query) ([]engine.Bar, error) {
	f.fetches++
	if f.err != nil {
		return nil, f.err
	}
	return f.bars, nil
}

func TestImportApplyDryRunAndMerge(t *testing.T) {
	store := bars.New(t.TempDir())
	fixedNow := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	imp := &Importer{Store: store, Now: func() time.Time { return fixedNow }}
	p := &fakeProvider{name: "fake", source: "fake-vendor-api", bars: []engine.Bar{
		{Ts: 200, Open: 11, High: 12, Low: 10, Close: 11.5, Volume: 200},
		{Ts: 100, Open: 10, High: 11, Low: 9, Close: 10.5, Volume: 100},
	}}
	from, to, _ := ParseDateRange("2026-01-01", "2026-01-02", fixedNow)
	q := Query{Interval: IntervalDaily, From: from, To: to}
	opts := ImportOptions{Symbol: "TEST", Licence: "vendor-subscription", Entitlement: "personal-research"}

	// Dry run fetches but writes nothing.
	dry, err := imp.Import(context.Background(), p, q, ImportOptions{
		Symbol: "TEST", Licence: opts.Licence, Entitlement: opts.Entitlement, DryRun: true,
	})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !dry.DryRun || dry.Inserted != 2 || dry.Updated != 0 || dry.Unchanged != 0 || dry.Total != 2 {
		t.Fatalf("dry report = %+v", dry)
	}
	if list, _ := store.List(); len(list) != 0 {
		t.Fatalf("dry run wrote bars: %+v", list)
	}
	if p.fetches != 1 {
		t.Fatalf("dry run fetches = %d", p.fetches)
	}

	// Apply writes bars with provenance.
	rep, err := imp.Import(context.Background(), p, q, opts)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if rep.Inserted != 2 || rep.Total != 2 || rep.FirstTs != 100 || rep.LastTs != 200 {
		t.Fatalf("report = %+v", rep)
	}
	if rep.Meta.Source != "fake-vendor-api" || rep.Meta.Dataset != "fake-daily" || rep.Meta.Licence != "vendor-subscription" || rep.Meta.Entitlement != "personal-research" {
		t.Fatalf("meta = %+v", rep.Meta)
	}
	if rep.Meta.AsOf != "2026-12-28T10:00:00Z" || rep.Meta.Fingerprint == "" {
		t.Fatalf("meta as_of/fingerprint = %q/%q", rep.Meta.AsOf, rep.Meta.Fingerprint)
	}
	loaded, err := store.Load("TEST")
	if err != nil || len(loaded) != 2 || loaded[0].Ts != 100 || loaded[1].Ts != 200 {
		t.Fatalf("loaded = %+v, err = %v", loaded, err)
	}

	// Identical re-import is idempotent.
	again, err := imp.Import(context.Background(), p, q, opts)
	if err != nil {
		t.Fatalf("re-import: %v", err)
	}
	if again.Inserted != 0 || again.Updated != 0 || again.Unchanged != 2 || again.Total != 2 {
		t.Fatalf("re-import report = %+v", again)
	}

	// Changed bar counts as updated; new bar counts as inserted.
	p.bars = []engine.Bar{
		{Ts: 100, Open: 10, High: 11, Low: 9, Close: 10.75, Volume: 100},
		{Ts: 300, Open: 12, High: 13, Low: 11, Close: 12.5, Volume: 300},
	}
	updated, err := imp.Import(context.Background(), p, q, opts)
	if err != nil {
		t.Fatalf("update import: %v", err)
	}
	if updated.Inserted != 1 || updated.Updated != 1 || updated.Unchanged != 0 || updated.Total != 3 {
		t.Fatalf("update report = %+v", updated)
	}
}

func TestImportRequiresProvenanceBeforeFetch(t *testing.T) {
	store := bars.New(t.TempDir())
	imp := &Importer{Store: store}
	p := &fakeProvider{name: "fake", source: "fake-api", bars: []engine.Bar{{Ts: 1, Open: 1, High: 1, Low: 1, Close: 1, Volume: 1}}}
	from, to, _ := ParseDateRange("2026-01-01", "2026-01-02", time.Now())
	q := Query{Interval: IntervalDaily, From: from, To: to}

	for _, tc := range []ImportOptions{
		{Symbol: "TEST", Entitlement: "personal"},
		{Symbol: "TEST", Licence: "vendor"},
		{Symbol: "TEST", Licence: "  ", Entitlement: "personal"},
		{Symbol: "bad symbol!", Licence: "vendor", Entitlement: "personal"},
		{Symbol: "TEST", Licence: "vendor", Entitlement: "personal", AsOf: "not-a-date"},
	} {
		if _, err := imp.Import(context.Background(), p, q, tc); err == nil {
			t.Fatalf("expected error for opts %+v", tc)
		}
	}
	if p.fetches != 0 {
		t.Fatalf("provider fetched %d times despite invalid options", p.fetches)
	}
}

func TestImportRejectsBadProviderData(t *testing.T) {
	store := bars.New(t.TempDir())
	imp := &Importer{Store: store}
	from, to, _ := ParseDateRange("2026-01-01", "2026-01-02", time.Now())
	q := Query{Interval: IntervalDaily, From: from, To: to}
	opts := ImportOptions{Symbol: "TEST", Licence: "vendor", Entitlement: "personal"}

	cases := []struct {
		name string
		bars []engine.Bar
		err  error
		want string
	}{
		{"no bars", nil, nil, "returned no bars"},
		{"provider error", nil, fmt.Errorf("boom"), "boom"},
		{"invalid ohlc", []engine.Bar{{Ts: 1, Open: 10, High: 9, Low: 8, Close: 10, Volume: 1}}, nil, "inconsistent OHLC"},
		{"non-positive", []engine.Bar{{Ts: 1, Open: 0, High: 1, Low: 0, Close: 1, Volume: 1}}, nil, "non-positive"},
		{"negative volume", []engine.Bar{{Ts: 1, Open: 1, High: 2, Low: 1, Close: 1, Volume: -1}}, nil, "invalid volume"},
		{"conflicting duplicate", []engine.Bar{
			{Ts: 1, Open: 1, High: 2, Low: 1, Close: 1.5, Volume: 1},
			{Ts: 1, Open: 1, High: 2, Low: 1, Close: 1.6, Volume: 1},
		}, nil, "conflicting bars"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakeProvider{name: "fake", source: "fake-api", bars: tc.bars, err: tc.err}
			_, err := imp.Import(context.Background(), p, q, opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestImportCustomDatasetAndInterval(t *testing.T) {
	store := bars.New(t.TempDir())
	imp := &Importer{Store: store}
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	imp.Now = func() time.Time { return now }
	p := &fakeProvider{name: "fake", source: "fake-api", bars: []engine.Bar{{Ts: 1, Open: 1, High: 2, Low: 1, Close: 1.5, Volume: 1}}}
	from, to, _ := ParseDateRange("2026-01-01", "2026-01-02", now)
	rep, err := imp.Import(context.Background(), p, Query{Interval: Interval5m, From: from, To: to}, ImportOptions{
		Symbol: "TEST", Dataset: "custom-dataset", Licence: "vendor", Entitlement: "personal",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Meta.Dataset != "custom-dataset" || rep.Interval != "5m" {
		t.Fatalf("report = %+v", rep)
	}
	if rep.Meta.AsOf != "2026-12-28T00:00:00Z" {
		t.Fatalf("as_of = %q", rep.Meta.AsOf)
	}

	rep2, err := imp.Import(context.Background(), p, Query{Interval: Interval5m, From: from, To: to}, ImportOptions{
		Symbol: "TEST2", Licence: "vendor", Entitlement: "personal",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Meta.Dataset != "fake-5m" {
		t.Fatalf("default dataset = %q", rep2.Meta.Dataset)
	}
}

func TestParseDateRange(t *testing.T) {
	now := time.Date(2026, 12, 28, 20, 0, 0, 0, time.UTC) // 2026-12-29 01:30 IST
	from, to, err := ParseDateRange("2026-12-01", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if from.Format(dateLayout) != "2026-12-01" || to.Format(dateLayout) != "2026-12-29" {
		t.Fatalf("range = %s..%s", from.Format(dateLayout), to.Format(dateLayout))
	}
	if _, _, err := ParseDateRange("2026-12-10", "2026-12-01", now); err == nil {
		t.Fatal("expected error when to < from")
	}
	if _, _, err := ParseDateRange("bad", "", now); err == nil {
		t.Fatal("expected bad from error")
	}
	if iv, err := ParseInterval("1d"); err != nil || iv != IntervalDaily {
		t.Fatalf("ParseInterval(1d) = %v, %v", iv, err)
	}
	if iv, err := ParseInterval("1h"); err != nil || iv != Interval60m {
		t.Fatalf("ParseInterval(1h) = %v, %v", iv, err)
	}
	if _, err := ParseInterval("2m"); err == nil {
		t.Fatal("expected unsupported interval error")
	}
	mins, err := Interval60m.DhanMinutes()
	if err != nil || mins != "60" {
		t.Fatalf("DhanMinutes(60m) = %q, %v", mins, err)
	}
	if _, err := Interval30m.DhanMinutes(); err == nil {
		t.Fatal("expected Dhan 30m unsupported")
	}
	if s, err := IntervalDaily.AngelInterval(); err != nil || s != "ONE_DAY" {
		t.Fatalf("AngelInterval(daily) = %q, %v", s, err)
	}
}
