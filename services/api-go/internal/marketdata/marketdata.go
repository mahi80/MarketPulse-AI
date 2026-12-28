package marketdata

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

// Query describes one historical bar request against a provider.
type Query struct {
	Interval Interval
	// From and To are inclusive IST dates at 00:00 IST.
	From time.Time
	To   time.Time

	// DhanHQ v2 instrument coordinates.
	ExchangeSegment string
	Instrument      string
	SecurityID      string
	ExpiryCode      int
	OI              bool

	// Angel One SmartAPI instrument coordinates.
	Exchange    string
	SymbolToken string
}

// Provider is a read-only historical bar source.
type Provider interface {
	// Name is the short provider id used in reports and default datasets.
	Name() string
	// Source is the provenance source label written to bar metadata.
	Source() string
	// Fetch returns bars for q in ascending timestamp order, de-duplicated.
	Fetch(ctx context.Context, q Query) ([]engine.Bar, error)
}

// ImportOptions controls how fetched bars are recorded in the bar store.
// Licence and Entitlement are mandatory: MarketPulse never stores bars with
// undeclared terms of use.
type ImportOptions struct {
	Symbol      string
	Dataset     string
	Licence     string
	Entitlement string
	AsOf        string
	DryRun      bool
}

// ImportReport summarises one provider fetch and bar-store merge.
type ImportReport struct {
	Provider  string    `json:"provider"`
	Source    string    `json:"source"`
	Symbol    string    `json:"symbol"`
	Interval  string    `json:"interval"`
	DryRun    bool      `json:"dry_run"`
	Fetched   int       `json:"fetched"`
	Rows      int       `json:"rows"`
	Inserted  int       `json:"inserted"`
	Updated   int       `json:"updated"`
	Unchanged int       `json:"unchanged"`
	Total     int       `json:"total"`
	FirstTs   int64     `json:"first_ts"`
	LastTs    int64     `json:"last_ts"`
	Meta      bars.Meta `json:"meta"`
}

// Importer fetches bars from a Provider and merges them into a bars.Store.
type Importer struct {
	Store *bars.Store
	Now   func() time.Time
}

// Import runs one fetch and merge. Missing licence or entitlement fails before
// any network call. With DryRun the report is computed without writing.
func (im *Importer) Import(ctx context.Context, p Provider, q Query, opts ImportOptions) (*ImportReport, error) {
	if p == nil {
		return nil, fmt.Errorf("marketdata: provider is required")
	}
	if im == nil || im.Store == nil {
		return nil, fmt.Errorf("marketdata: store is required")
	}
	if !bars.ValidSymbol(opts.Symbol) {
		return nil, fmt.Errorf("%w: %q", bars.ErrInvalidSymbol, opts.Symbol)
	}
	licence := strings.TrimSpace(opts.Licence)
	entitlement := strings.TrimSpace(opts.Entitlement)
	if licence == "" || entitlement == "" {
		return nil, fmt.Errorf("marketdata: -licence and -entitlement are required (they record your data-use terms)")
	}
	dataset := strings.TrimSpace(opts.Dataset)
	if dataset == "" {
		dataset = p.Name() + "-" + string(q.Interval)
	}
	asOf := strings.TrimSpace(opts.AsOf)
	if asOf == "" {
		now := time.Now
		if im.Now != nil {
			now = im.Now
		}
		asOf = now().UTC().Format(time.RFC3339)
	}
	metaIn := bars.MetaInput{
		Source:      p.Source(),
		Dataset:     dataset,
		Licence:     licence,
		Entitlement: entitlement,
		AsOf:        asOf,
	}
	if err := bars.NormalizeMeta(&metaIn); err != nil {
		return nil, err
	}

	fetched, err := p.Fetch(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(fetched) == 0 {
		return nil, fmt.Errorf("marketdata: %s returned no bars for %s..%s", p.Name(), q.From.Format(dateLayout), q.To.Format(dateLayout))
	}
	clean, err := normalizeBars(fetched)
	if err != nil {
		return nil, fmt.Errorf("marketdata: %s: %w", p.Name(), err)
	}

	rep := &ImportReport{
		Provider: p.Name(),
		Source:   p.Source(),
		Symbol:   opts.Symbol,
		Interval: string(q.Interval),
		DryRun:   opts.DryRun,
		Fetched:  len(fetched),
		Rows:     len(clean),
		FirstTs:  clean[0].Ts,
		LastTs:   clean[len(clean)-1].Ts,
	}
	if opts.DryRun {
		counts, err := planMerge(im.Store, opts.Symbol, clean)
		if err != nil {
			return nil, err
		}
		rep.Inserted = counts.inserted
		rep.Updated = counts.updated
		rep.Unchanged = len(clean) - counts.inserted - counts.updated
		rep.Total = counts.total
		rep.FirstTs = counts.firstTs
		rep.LastTs = counts.lastTs
		rep.Meta = bars.Meta{
			Symbol:      opts.Symbol,
			Source:      metaIn.Source,
			Dataset:     metaIn.Dataset,
			Licence:     metaIn.Licence,
			Entitlement: metaIn.Entitlement,
			AsOf:        metaIn.AsOf,
			Bars:        counts.total,
			FirstTs:     counts.firstTs,
			LastTs:      counts.lastTs,
		}
		return rep, nil
	}

	res, err := im.Store.ImportCSVWithMeta(opts.Symbol, strings.NewReader(canonicalCSV(clean)), metaIn)
	if err != nil {
		return nil, err
	}
	rep.Inserted = res.Inserted
	rep.Updated = res.Updated
	rep.Unchanged = rep.Rows - res.Inserted - res.Updated
	rep.Total = res.Total
	rep.FirstTs = res.FirstTs
	rep.LastTs = res.LastTs
	rep.Meta = res.Meta
	return rep, nil
}

type mergeCounts struct {
	inserted int
	updated  int
	total    int
	firstTs  int64
	lastTs   int64
}

// planMerge mirrors bars.Store.ImportCSVWithMeta counting without writing.
func planMerge(store *bars.Store, symbol string, barsIn []engine.Bar) (mergeCounts, error) {
	merged := make(map[int64]engine.Bar, len(barsIn))
	if existing, err := store.Load(symbol); err == nil {
		for _, b := range existing {
			merged[b.Ts] = b
		}
	} else if !isNotFound(err) {
		return mergeCounts{}, err
	}
	if _, err := store.Meta(symbol); err != nil && !isNotFound(err) {
		return mergeCounts{}, err
	}
	var c mergeCounts
	for _, b := range barsIn {
		if prev, ok := merged[b.Ts]; ok {
			if prev != b {
				c.updated++
			}
		} else {
			c.inserted++
		}
		merged[b.Ts] = b
	}
	c.total = len(merged)
	for ts := range merged {
		if c.firstTs == 0 || ts < c.firstTs {
			c.firstTs = ts
		}
		if ts > c.lastTs {
			c.lastTs = ts
		}
	}
	return c, nil
}

// normalizeBars validates OHLCV invariants, sorts by timestamp and removes
// exact duplicate timestamps. Conflicting duplicates and invalid rows are
// rejected.
func normalizeBars(in []engine.Bar) ([]engine.Bar, error) {
	byTs := make(map[int64]engine.Bar, len(in))
	for _, b := range in {
		if err := validateBar(b); err != nil {
			return nil, err
		}
		if prev, ok := byTs[b.Ts]; ok {
			if prev != b {
				return nil, fmt.Errorf("conflicting bars at timestamp %d", b.Ts)
			}
			continue
		}
		byTs[b.Ts] = b
	}
	out := make([]engine.Bar, 0, len(byTs))
	for _, b := range byTs {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ts < out[j].Ts })
	return out, nil
}

func validateBar(b engine.Bar) error {
	if b.Ts <= 0 {
		return fmt.Errorf("bar has non-positive timestamp %d", b.Ts)
	}
	if !positive(b.Open) || !positive(b.High) || !positive(b.Low) || !positive(b.Close) {
		return fmt.Errorf("bar at %d has non-positive or non-finite price", b.Ts)
	}
	if b.Volume < 0 || math.IsNaN(b.Volume) || math.IsInf(b.Volume, 0) {
		return fmt.Errorf("bar at %d has invalid volume", b.Ts)
	}
	if b.High < b.Low || b.Open > b.High || b.Open < b.Low || b.Close > b.High || b.Close < b.Low {
		return fmt.Errorf("bar at %d has inconsistent OHLC", b.Ts)
	}
	return nil
}

func positive(v float64) bool { return v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) }

func isNotFound(err error) bool { return errors.Is(err, bars.ErrNotFound) }

func canonicalCSV(in []engine.Bar) string {
	var sb strings.Builder
	sb.WriteString("ts,open,high,low,close,volume\n")
	for _, b := range in {
		fmt.Fprintf(&sb, "%d,%s,%s,%s,%s,%s\n", b.Ts, f64(b.Open), f64(b.High), f64(b.Low), f64(b.Close), f64(b.Volume))
	}
	return sb.String()
}

func f64(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
