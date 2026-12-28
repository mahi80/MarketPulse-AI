package synthdata

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
)

func mustDate(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := marketcal.ParseDate(s)
	if err != nil {
		t.Fatalf("ParseDate(%q): %v", s, err)
	}
	return d
}

func TestSpecsAreValidAndDistinct(t *testing.T) {
	specs := Specs()
	if len(specs) != 2 {
		t.Fatalf("want 2 specs, got %d", len(specs))
	}
	seen := map[string]bool{}
	for _, s := range specs {
		if err := s.validate(); err != nil {
			t.Errorf("spec %s invalid: %v", s.Symbol, err)
		}
		if seen[s.Symbol] {
			t.Errorf("duplicate spec symbol %s", s.Symbol)
		}
		seen[s.Symbol] = true
		if s.Name == "" {
			t.Errorf("spec %s missing display name", s.Symbol)
		}
	}
}

func TestGenerateDeterministic(t *testing.T) {
	end := mustDate(t, DefaultEnd)
	for _, spec := range Specs() {
		a, err := Generate(spec, end, 60)
		if err != nil {
			t.Fatalf("%s: %v", spec.Symbol, err)
		}
		b, err := Generate(spec, end, 60)
		if err != nil {
			t.Fatalf("%s: %v", spec.Symbol, err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Errorf("%s: Generate is not deterministic", spec.Symbol)
		}
	}
}

func TestGenerateDiffersBySymbol(t *testing.T) {
	end := mustDate(t, DefaultEnd)
	specs := Specs()
	a, err := Generate(specs[0], end, 30)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Generate(specs[1], end, 30)
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(a, b) {
		t.Fatal("different symbols produced identical series")
	}
}

func TestGenerateOHLCVInvariants(t *testing.T) {
	end := mustDate(t, DefaultEnd)
	const n = 180
	for _, spec := range Specs() {
		bs, err := Generate(spec, end, n)
		if err != nil {
			t.Fatalf("%s: %v", spec.Symbol, err)
		}
		if len(bs) != n {
			t.Fatalf("%s: want %d bars, got %d", spec.Symbol, n, len(bs))
		}
		for i, b := range bs {
			if b.Open <= 0 || b.High <= 0 || b.Low <= 0 || b.Close <= 0 {
				t.Fatalf("%s bar %d: non-positive price %+v", spec.Symbol, i, b)
			}
			if !isFinite(b.Open) || !isFinite(b.High) || !isFinite(b.Low) || !isFinite(b.Close) || !isFinite(b.Volume) {
				t.Fatalf("%s bar %d: non-finite value %+v", spec.Symbol, i, b)
			}
			if b.High < b.Low {
				t.Fatalf("%s bar %d: high %.2f < low %.2f", spec.Symbol, i, b.High, b.Low)
			}
			if b.High < math.Max(b.Open, b.Close) {
				t.Fatalf("%s bar %d: high %.2f below open/close %+v", spec.Symbol, i, b.High, b)
			}
			if b.Low > math.Min(b.Open, b.Close) {
				t.Fatalf("%s bar %d: low %.2f above open/close %+v", spec.Symbol, i, b.Low, b)
			}
			for _, v := range []float64{b.Open, b.High, b.Low, b.Close} {
				if math.Abs(v*100-math.Round(v*100)) > 1e-6 {
					t.Fatalf("%s bar %d: price %v not rounded to 2 decimals", spec.Symbol, i, v)
				}
			}
			if b.Volume <= 0 || b.Volume != math.Round(b.Volume) {
				t.Fatalf("%s bar %d: volume %v not a positive integer", spec.Symbol, i, b.Volume)
			}
			ts := time.Unix(b.Ts, 0).In(bars.IST)
			if ts.Hour() != 15 || ts.Minute() != 30 || ts.Second() != 0 {
				t.Fatalf("%s bar %d: timestamp %s not at 15:30 IST", spec.Symbol, i, ts.Format(time.RFC3339))
			}
			wd := ts.Weekday()
			if wd == time.Saturday || wd == time.Sunday {
				t.Fatalf("%s bar %d: timestamp %s falls on %s", spec.Symbol, i, ts.Format(time.RFC3339), wd)
			}
			if i > 0 {
				prev := time.Unix(bs[i-1].Ts, 0).In(bars.IST)
				if !ts.After(prev) {
					t.Fatalf("%s bar %d: timestamp not strictly increasing", spec.Symbol, i)
				}
				dayOf := func(x time.Time) time.Time {
					return time.Date(x.Year(), x.Month(), x.Day(), 0, 0, 0, 0, bars.IST)
				}
				days := int(dayOf(ts).Sub(dayOf(prev)).Hours() / 24)
				if days != 1 && days != 3 {
					t.Fatalf("%s bar %d: unexpected %d-day gap between sessions", spec.Symbol, i, days)
				}
			}
		}
		// Last generated bar must land exactly on the requested end date.
		last := time.Unix(bs[len(bs)-1].Ts, 0).In(bars.IST)
		if got := last.Format("2006-01-02"); got != DefaultEnd {
			t.Fatalf("%s: last bar date %s, want %s", spec.Symbol, got, DefaultEnd)
		}
	}
}

func TestGenerateEndOnWeekendUsesPreviousSession(t *testing.T) {
	// 2026-12-27 is a Sunday; the last session on or before it is Friday 25th.
	end := mustDate(t, "2026-12-27")
	bs, err := Generate(Specs()[0], end, 5)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, b := range bs {
		got = append(got, time.Unix(b.Ts, 0).In(bars.IST).Format("2006-01-02"))
	}
	want := []string{"2026-12-21", "2026-12-22", "2026-12-23", "2026-12-24", "2026-12-25"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dates = %v, want %v", got, want)
	}
}

func TestGenerateRejectsBadInput(t *testing.T) {
	end := mustDate(t, DefaultEnd)
	spec := Specs()[0]

	for _, n := range []int{-1, 0, MaxSessions + 1} {
		if _, err := Generate(spec, end, n); err == nil {
			t.Errorf("sessions=%d: expected error", n)
		}
	}
	if _, err := Generate(spec, time.Time{}, 5); err == nil {
		t.Error("zero end date: expected error")
	}

	bad := []struct {
		name string
		mod  func(*Spec)
	}{
		{"empty symbol", func(s *Spec) { s.Symbol = "" }},
		{"unsafe symbol", func(s *Spec) { s.Symbol = "../evil" }},
		{"zero start price", func(s *Spec) { s.StartPrice = 0 }},
		{"nan start price", func(s *Spec) { s.StartPrice = math.NaN() }},
		{"huge drift", func(s *Spec) { s.AnnualDrift = 2 }},
		{"zero vol", func(s *Spec) { s.AnnualVol = 0 }},
		{"inf vol", func(s *Spec) { s.AnnualVol = math.Inf(1) }},
		{"zero volume", func(s *Spec) { s.BaseVolume = 0 }},
	}
	for _, tc := range bad {
		s := spec
		tc.mod(&s)
		if _, err := Generate(s, end, 5); err == nil {
			t.Errorf("%s: expected error", tc.name)
		}
	}
}

func TestCSVFormat(t *testing.T) {
	end := mustDate(t, "2026-12-24")
	series, err := Generate(Specs()[0], end, 3)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(CSV(series))
	lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("want header + 3 rows, got %d lines", len(lines))
	}
	if lines[0] != "ts,open,high,low,close,volume" {
		t.Fatalf("header = %q", lines[0])
	}
	rows, n, err := bars.ParseCSV(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("ParseCSV(CSV(series)): %v", err)
	}
	if n != len(series) || !reflect.DeepEqual(rows, series) {
		t.Fatalf("CSV round-trip through bars.ParseCSV changed the bars (rows=%d)", n)
	}
}

func TestSeedWritesProvenanceAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	store := bars.New(filepath.Join(dir, "bars"))
	end := mustDate(t, DefaultEnd)
	const n = 30

	sum, err := Seed(store, end, n)
	if err != nil {
		t.Fatalf("Seed: %v", err)
	}
	if sum.Version != Version || sum.Source != Source || sum.Dataset != Dataset || sum.Licence != Licence || sum.Entitlement != Entitlement {
		t.Fatalf("summary provenance mismatch: %+v", sum)
	}
	if sum.End != DefaultEnd || sum.Sessions != n {
		t.Fatalf("summary end/sessions mismatch: %+v", sum)
	}
	if len(sum.Symbols) != len(Specs()) {
		t.Fatalf("want %d symbols, got %d", len(Specs()), len(sum.Symbols))
	}

	for i, sy := range sum.Symbols {
		spec := Specs()[i]
		if sy.Symbol != spec.Symbol || sy.Bars != n || sy.Inserted != n || sy.Updated != 0 || sy.Total != n {
			t.Fatalf("unexpected symbol summary: %+v", sy)
		}
		wantBars, err := Generate(spec, end, n)
		if err != nil {
			t.Fatal(err)
		}
		// AsOf is the UTC instant of the last bar's 15:30 IST close.
		wantAsOf := time.Unix(wantBars[n-1].Ts, 0).UTC().Format(time.RFC3339)
		if wantAsOf != "2026-12-24T10:00:00Z" {
			t.Fatalf("expected last bar close to be 2026-12-24T10:00:00Z, got %s", wantAsOf)
		}
		if sy.AsOf != wantAsOf {
			t.Errorf("%s: as_of = %q, want %q", sy.Symbol, sy.AsOf, wantAsOf)
		}
		if sy.FirstTs != wantBars[0].Ts || sy.LastTs != wantBars[n-1].Ts {
			t.Errorf("%s: ts range %d..%d, want %d..%d", sy.Symbol, sy.FirstTs, sy.LastTs, wantBars[0].Ts, wantBars[n-1].Ts)
		}

		meta, err := store.Meta(spec.Symbol)
		if err != nil {
			t.Fatalf("%s: Meta: %v", spec.Symbol, err)
		}
		if meta.Source != Source || meta.Dataset != Dataset || meta.Licence != Licence || meta.Entitlement != Entitlement {
			t.Errorf("%s: stored meta provenance mismatch: %+v", spec.Symbol, meta)
		}
		if meta.AsOf != wantAsOf || meta.Bars != n {
			t.Errorf("%s: stored meta as_of/bars mismatch: %+v", spec.Symbol, meta)
		}
		if len(meta.Fingerprint) != 64 || meta.Fingerprint != sy.Fingerprint {
			t.Errorf("%s: fingerprint mismatch summary=%q meta=%q", spec.Symbol, sy.Fingerprint, meta.Fingerprint)
		}
		if meta.ImportedAt == "" {
			t.Errorf("%s: imported_at not set", spec.Symbol)
		}

		// Stored CSV must be byte-identical to the canonical generated CSV and
		// hash to the recorded fingerprint.
		disk, err := os.ReadFile(filepath.Join(dir, "bars", spec.Symbol+".csv"))
		if err != nil {
			t.Fatal(err)
		}
		wantCSV := CSV(wantBars)
		if string(disk) != string(wantCSV) {
			t.Errorf("%s: stored CSV differs from generated CSV", spec.Symbol)
		}
		h := sha256.Sum256(disk)
		if got := hex.EncodeToString(h[:]); got != meta.Fingerprint {
			t.Errorf("%s: sha256(stored CSV) = %s, meta fingerprint = %s", spec.Symbol, got, meta.Fingerprint)
		}

		loaded, err := store.Load(spec.Symbol)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(loaded, wantBars) {
			t.Errorf("%s: loaded bars differ from generated bars", spec.Symbol)
		}
	}

	// Re-seeding identical data merges to a no-op with a stable fingerprint.
	again, err := Seed(store, end, n)
	if err != nil {
		t.Fatalf("second Seed: %v", err)
	}
	for i, sy := range again.Symbols {
		first := sum.Symbols[i]
		if sy.Inserted != 0 || sy.Updated != 0 || sy.Total != n {
			t.Errorf("%s: re-seed should insert/update nothing, got %+v", sy.Symbol, sy)
		}
		if sy.Fingerprint != first.Fingerprint {
			t.Errorf("%s: fingerprint changed on re-seed", sy.Symbol)
		}
	}
}

func TestSeedRejectsNilStore(t *testing.T) {
	if _, err := Seed(nil, mustDate(t, DefaultEnd), 5); err == nil {
		t.Fatal("expected error for nil store")
	}
}
