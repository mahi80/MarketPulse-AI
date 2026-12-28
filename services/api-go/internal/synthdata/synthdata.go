// Package synthdata generates a deterministic, clearly labelled synthetic
// end-of-day OHLCV dataset for prototype and demo use.
//
// Real exchange data is licensed and must not be redistributed with the repo,
// so the prototype ships with simulated series instead. Every generated symbol
// is imported with explicit provenance (source "synthetic-generator", licence
// "CC0-1.0", entitlement "synthetic-simulation") so it can never be mistaken
// for vendor or exchange data. Output depends only on the symbol and the
// requested end date / session count: the same inputs always produce the same
// bars and therefore the same stored CSV fingerprint.
package synthdata

import (
	"bytes"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
)

const (
	// Version identifies the generator algorithm. Bump it whenever the price
	// path changes so re-seeded data is recognisably different.
	Version = "eod-synth-v1"

	// Provenance labels written to every seeded symbol's sidecar metadata.
	Source      = "synthetic-generator"
	Dataset     = "eod-daily-sim"
	Licence     = "CC0-1.0"
	Entitlement = "synthetic-simulation"

	// DefaultEnd is the last session date (inclusive, IST) used when no end
	// date is supplied. It is fixed so seeding is reproducible over time.
	DefaultEnd = "2026-12-24"

	// DefaultSessions is roughly one trading year of daily bars.
	DefaultSessions = 250
	// MaxSessions bounds a single generation run.
	MaxSessions = 2000

	sessionsPerYear = 252.0
	priceDecimals   = 2
	priceFloor      = 0.01
)

// Spec describes one simulated instrument. Prices are in rupees, volumes in
// shares/units per session.
type Spec struct {
	Symbol      string  `json:"symbol"`
	Name        string  `json:"name"`
	StartPrice  float64 `json:"start_price"`
	AnnualDrift float64 `json:"annual_drift"`
	AnnualVol   float64 `json:"annual_vol"`
	BaseVolume  float64 `json:"base_volume"`
}

func (s Spec) validate() error {
	if !bars.ValidSymbol(s.Symbol) {
		return fmt.Errorf("synthdata: invalid symbol %q", s.Symbol)
	}
	if !isFinite(s.StartPrice) || s.StartPrice <= 0 {
		return fmt.Errorf("synthdata: %s: start_price must be a positive finite number", s.Symbol)
	}
	if !isFinite(s.AnnualDrift) || math.Abs(s.AnnualDrift) > 1 {
		return fmt.Errorf("synthdata: %s: annual_drift must be finite and within [-1, 1]", s.Symbol)
	}
	if !isFinite(s.AnnualVol) || s.AnnualVol <= 0 || s.AnnualVol > 2 {
		return fmt.Errorf("synthdata: %s: annual_vol must be finite and within (0, 2]", s.Symbol)
	}
	if !isFinite(s.BaseVolume) || s.BaseVolume <= 0 {
		return fmt.Errorf("synthdata: %s: base_volume must be a positive finite number", s.Symbol)
	}
	return nil
}

// Specs returns the built-in simulated instruments: one index-like series and
// one equity-like series. Both are entirely fictional.
func Specs() []Spec {
	return []Spec{
		{
			Symbol:      "SIMNIFTY",
			Name:        "Simulated broad-market index",
			StartPrice:  23000,
			AnnualDrift: 0.09,
			AnnualVol:   0.15,
			BaseVolume:  150000,
		},
		{
			Symbol:      "SIMSTOCK",
			Name:        "Simulated single stock",
			StartPrice:  1450,
			AnnualDrift: 0.18,
			AnnualVol:   0.28,
			BaseVolume:  800000,
		},
	}
}

// SymbolSummary is the seed outcome for one simulated instrument.
type SymbolSummary struct {
	Symbol      string `json:"symbol"`
	Name        string `json:"name"`
	Bars        int    `json:"bars"`
	Inserted    int    `json:"inserted"`
	Updated     int    `json:"updated"`
	Total       int    `json:"total"`
	FirstTs     int64  `json:"first_ts"`
	LastTs      int64  `json:"last_ts"`
	Fingerprint string `json:"fingerprint"`
	AsOf        string `json:"as_of"`
	CSV         string `json:"csv,omitempty"`
}

// Summary describes one Seed run.
type Summary struct {
	Version     string          `json:"version"`
	Source      string          `json:"source"`
	Dataset     string          `json:"dataset"`
	Licence     string          `json:"licence"`
	Entitlement string          `json:"entitlement"`
	End         string          `json:"end"`
	Sessions    int             `json:"sessions"`
	Symbols     []SymbolSummary `json:"symbols"`
}

// Generate returns sessions daily bars for spec, ending on or before the last
// calendar session at end (IST date; weekends and no holidays). Each bar is
// stamped at the 15:30 IST close, prices are rounded to two decimals with
// OHLC invariants enforced, and volume is an integer. The path is derived
// from a lognormal random walk seeded only by spec.Symbol and Version.
func Generate(spec Spec, end time.Time, sessions int) ([]engine.Bar, error) {
	if err := spec.validate(); err != nil {
		return nil, err
	}
	if sessions < 1 || sessions > MaxSessions {
		return nil, fmt.Errorf("synthdata: sessions must be between 1 and %d, got %d", MaxSessions, sessions)
	}
	days, err := sessionDates(end, sessions)
	if err != nil {
		return nil, err
	}

	r := newRNG(spec.Symbol)
	dt := 1.0 / sessionsPerYear
	sigmaD := spec.AnnualVol * math.Sqrt(dt)
	muD := spec.AnnualDrift * dt

	prevClose := spec.StartPrice
	out := make([]engine.Bar, 0, len(days))
	for _, d := range days {
		z := r.normal()
		growth := math.Exp(muD - 0.5*sigmaD*sigmaD + sigmaD*z)
		cl := roundPrice(prevClose * growth)

		// Overnight gap, then intraday wicks drawn independently of close.
		gap := 0.3 * sigmaD * r.normal()
		op := roundPrice(prevClose * math.Exp(gap))
		hiTail := math.Abs(r.normal()) * 0.5 * sigmaD
		loTail := math.Abs(r.normal()) * 0.5 * sigmaD

		op = floorPrice(op)
		cl = floorPrice(cl)
		hi := roundPrice(math.Max(op, cl) * math.Exp(hiTail))
		lo := roundPrice(math.Min(op, cl) * math.Exp(-loTail))
		hi = math.Max(hi, math.Max(op, cl))
		lo = floorPrice(math.Min(lo, math.Min(op, cl)))

		volScale := 1 + 0.35*math.Abs(z) + 0.2*(r.uniform()-0.5)
		if volScale < 0.25 {
			volScale = 0.25
		}
		vol := math.Round(spec.BaseVolume * volScale)

		ts := time.Date(d.Year(), d.Month(), d.Day(), 15, 30, 0, 0, bars.IST).Unix()
		out = append(out, engine.Bar{
			Ts:     ts,
			Open:   op,
			High:   hi,
			Low:    lo,
			Close:  cl,
			Volume: vol,
		})
		prevClose = cl
	}
	return out, nil
}

// CSV renders bars as the canonical import CSV (header plus one row per bar),
// matching the bar store's on-disk format.
func CSV(bs []engine.Bar) []byte {
	var b bytes.Buffer
	b.WriteString("ts,open,high,low,close,volume\n")
	for _, bar := range bs {
		b.WriteString(strconv.FormatInt(bar.Ts, 10))
		b.WriteByte(',')
		b.WriteString(f64(bar.Open))
		b.WriteByte(',')
		b.WriteString(f64(bar.High))
		b.WriteByte(',')
		b.WriteString(f64(bar.Low))
		b.WriteByte(',')
		b.WriteString(f64(bar.Close))
		b.WriteByte(',')
		b.WriteString(f64(bar.Volume))
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// Seed generates every built-in spec and imports it into store with synthetic
// provenance. Re-running Seed with the same end date and session count is a
// no-op merge (inserted 0, updated 0, identical fingerprint) apart from the
// refreshed imported_at timestamp.
func Seed(store *bars.Store, end time.Time, sessions int) (Summary, error) {
	if store == nil {
		return Summary{}, errors.New("synthdata: nil bar store")
	}
	e := end.In(bars.IST)
	sum := Summary{
		Version:     Version,
		Source:      Source,
		Dataset:     Dataset,
		Licence:     Licence,
		Entitlement: Entitlement,
		End:         e.Format("2006-01-02"),
		Sessions:    sessions,
	}
	for _, spec := range Specs() {
		bs, err := Generate(spec, end, sessions)
		if err != nil {
			return Summary{}, err
		}
		lastTs := bs[len(bs)-1].Ts
		asOf := time.Unix(lastTs, 0).UTC().Format(time.RFC3339)
		res, err := store.ImportCSVWithMeta(spec.Symbol, bytes.NewReader(CSV(bs)), bars.MetaInput{
			Source:      Source,
			Dataset:     Dataset,
			Licence:     Licence,
			Entitlement: Entitlement,
			AsOf:        asOf,
		})
		if err != nil {
			return Summary{}, fmt.Errorf("synthdata: seed %s: %w", spec.Symbol, err)
		}
		sum.Symbols = append(sum.Symbols, SymbolSummary{
			Symbol:      spec.Symbol,
			Name:        spec.Name,
			Bars:        len(bs),
			Inserted:    res.Inserted,
			Updated:     res.Updated,
			Total:       res.Total,
			FirstTs:     res.FirstTs,
			LastTs:      res.LastTs,
			Fingerprint: res.Meta.Fingerprint,
			AsOf:        res.Meta.AsOf,
		})
	}
	return sum, nil
}

// sessionDates returns n market session dates (IST midnight) ending on or
// before end's IST date, in ascending order. Weekends are skipped; the
// generator intentionally ignores holiday files so output is reproducible on
// any machine.
func sessionDates(end time.Time, n int) ([]time.Time, error) {
	if end.IsZero() {
		return nil, errors.New("synthdata: end date is required")
	}
	cal := marketcal.New(nil)
	e := end.In(bars.IST)
	d := time.Date(e.Year(), e.Month(), e.Day(), 0, 0, 0, 0, bars.IST)
	days := make([]time.Time, 0, n)
	limit := n*4 + 32
	for i := 0; i < limit && len(days) < n; i++ {
		if cal.IsSession(d) {
			days = append(days, d)
		}
		d = d.AddDate(0, 0, -1)
	}
	if len(days) < n {
		return nil, fmt.Errorf("synthdata: could not find %d sessions on or before %s", n, e.Format("2006-01-02"))
	}
	for i, j := 0, len(days)-1; i < j; i, j = i+1, j-1 {
		days[i], days[j] = days[j], days[i]
	}
	return days, nil
}

// rng is splitmix64, seeded from FNV-1a of Version and the symbol. Keeping the
// PRNG in-package avoids external dependencies and guarantees cross-platform
// reproducibility.
type rng struct {
	state uint64
}

func newRNG(symbol string) *rng {
	h := fnv.New64a()
	_, _ = h.Write([]byte(Version + ":" + strings.ToUpper(symbol)))
	state := h.Sum64()
	if state == 0 {
		state = 0x9e3779b97f4a7c15
	}
	return &rng{state: state}
}

func (r *rng) next() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// uniform returns a float64 in [0, 1).
func (r *rng) uniform() float64 {
	return float64(r.next()>>11) / float64(uint64(1)<<53)
}

// normal returns a standard normal variate via the Box-Muller transform.
func (r *rng) normal() float64 {
	for {
		u1 := r.uniform()
		if u1 > 0 {
			u2 := r.uniform()
			return math.Sqrt(-2*math.Log(u1)) * math.Cos(2*math.Pi*u2)
		}
	}
}

func roundPrice(v float64) float64 {
	p := math.Pow10(priceDecimals)
	return math.Round(v*p) / p
}

func floorPrice(v float64) float64 {
	if v < priceFloor {
		return priceFloor
	}
	return v
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func f64(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
