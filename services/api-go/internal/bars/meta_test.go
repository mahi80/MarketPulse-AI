package bars

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const metaTestCSV = `ts,open,high,low,close,volume
1700000000,100,102,99,101,1000
1700000300,101,103,100,102.5,1500
`

func TestImportDefaultsAndProvenanceFields(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	clock := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }

	// Plain ImportCSV → unspecified defaults, metadata file still created.
	res, err := s.ImportCSV("PLAIN", strings.NewReader(metaTestCSV))
	if err != nil {
		t.Fatalf("ImportCSV: %v", err)
	}
	m := res.Meta
	if m.Symbol != "PLAIN" || m.Source != SourceUnspecified || m.Licence != LicenceUnspecified ||
		m.Entitlement != EntitlementUnspecified || m.Dataset != "" || m.AsOf != "" {
		t.Fatalf("default meta wrong: %+v", m)
	}
	if m.ImportedAt != "2026-12-28T10:00:00Z" || m.Bars != 2 || m.FirstTs != 1700000000 || m.LastTs != 1700000300 {
		t.Fatalf("default meta stamps wrong: %+v", m)
	}
	if len(m.Fingerprint) != 64 {
		t.Fatalf("fingerprint = %q, want 64 hex chars", m.Fingerprint)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "PLAIN.csv"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if m.Fingerprint != hex.EncodeToString(sum[:]) {
		t.Fatalf("fingerprint %s does not match sha256 of stored CSV %x", m.Fingerprint, sum)
	}
	if _, err := os.Stat(filepath.Join(dir, "PLAIN.meta.json")); err != nil {
		t.Fatalf("meta file not written: %v", err)
	}
	stored, err := s.Meta("PLAIN")
	if err != nil || stored != m {
		t.Fatalf("Meta() = %+v, %v; want %+v", stored, err, m)
	}

	// Full provenance; naive IST date normalized to UTC RFC3339.
	full := MetaInput{
		Source:      "nse-bhavcopy-eod",
		Dataset:     "EOD",
		Licence:     "personal-research-only",
		Entitlement: "delayed-eod",
		AsOf:        "2026-12-27",
	}
	res2, err := s.ImportCSVWithMeta("NIFTY-EOD", strings.NewReader(metaTestCSV), full)
	if err != nil {
		t.Fatalf("ImportCSVWithMeta: %v", err)
	}
	m2 := res2.Meta
	if m2.Source != "nse-bhavcopy-eod" || m2.Dataset != "EOD" || m2.Licence != "personal-research-only" ||
		m2.Entitlement != "delayed-eod" || m2.AsOf != "2026-12-26T18:30:00Z" {
		t.Fatalf("full meta wrong: %+v", m2)
	}
	// Reload through a fresh store instance: metadata is persisted.
	again, err := New(dir).Meta("NIFTY-EOD")
	if err != nil || again != m2 {
		t.Fatalf("persisted Meta() = %+v, %v; want %+v", again, err, m2)
	}
}

func TestMetaPreservesExistingAcrossReimport(t *testing.T) {
	s := New(t.TempDir())
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return t0 }

	if _, err := s.ImportCSVWithMeta("X", strings.NewReader(metaTestCSV), MetaInput{
		Source: "vendor-a", Dataset: "5m", Licence: "vendor-terms", Entitlement: "licensed", AsOf: "2026-12-27 09:15",
	}); err != nil {
		t.Fatal(err)
	}
	first, _ := s.Meta("X")
	if first.AsOf != "2026-12-27T03:45:00Z" {
		t.Fatalf("as_of normalized = %q", first.AsOf)
	}

	// Identical data re-imported later with only source changed: other fields
	// and fingerprint stay, source and imported_at move.
	s.now = func() time.Time { return t0.Add(2 * time.Hour) }
	res, err := s.ImportCSVWithMeta("X", strings.NewReader(metaTestCSV), MetaInput{Source: "vendor-b"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Inserted != 0 || res.Updated != 0 || res.Total != 2 {
		t.Fatalf("identical re-import counts: %+v", res)
	}
	m := res.Meta
	if m.Source != "vendor-b" || m.Dataset != "5m" || m.Licence != "vendor-terms" ||
		m.Entitlement != "licensed" || m.AsOf != first.AsOf {
		t.Fatalf("re-import did not preserve fields: %+v", m)
	}
	if m.Fingerprint != first.Fingerprint {
		t.Fatalf("fingerprint changed on identical data: %s -> %s", first.Fingerprint, m.Fingerprint)
	}
	if m.ImportedAt != "2026-12-28T11:00:00Z" {
		t.Fatalf("imported_at = %q, want 2026-12-28T11:00:00Z", m.ImportedAt)
	}

	// Legacy ImportCSV on an existing series keeps every stored field.
	s.now = func() time.Time { return t0.Add(3 * time.Hour) }
	res, err = s.ImportCSV("X", strings.NewReader("1700000000,100,106,99,105,1000\n"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 1 || res.Inserted != 0 {
		t.Fatalf("correction counts: %+v", res)
	}
	m = res.Meta
	if m.Source != "vendor-b" || m.Dataset != "5m" || m.Licence != "vendor-terms" ||
		m.Entitlement != "licensed" || m.AsOf != first.AsOf {
		t.Fatalf("legacy import clobbered fields: %+v", m)
	}
	if m.Fingerprint == first.Fingerprint {
		t.Fatalf("fingerprint should change after a correction")
	}
	if m.ImportedAt != "2026-12-28T12:00:00Z" {
		t.Fatalf("imported_at = %q", m.ImportedAt)
	}
}

func TestNormalizeMetaRejectsBadInput(t *testing.T) {
	bad := []MetaInput{
		{Source: strings.Repeat("s", maxSourceLen+1)},
		{Dataset: strings.Repeat("d", maxDatasetLen+1)},
		{Licence: strings.Repeat("l", maxLicenceLen+1)},
		{Entitlement: strings.Repeat("e", maxEntitlementLen+1)},
		{Source: "bad\nsource"},
		{Licence: "line1\tline2"},
		{AsOf: "27-12-2026"},
		{AsOf: "not a date"},
	}
	for i, in := range bad {
		if err := NormalizeMeta(&in); !errors.Is(err, ErrInvalidMeta) {
			t.Fatalf("case %d (%+v): err = %v, want ErrInvalidMeta", i, in, err)
		}
	}

	// Normalization trims surrounding whitespace.
	ok := MetaInput{Source: "  vendor-a  ", Dataset: " 5m ", Licence: " terms ", Entitlement: " licensed "}
	if err := NormalizeMeta(&ok); err != nil {
		t.Fatalf("valid meta rejected: %v", err)
	}
	if ok.Source != "vendor-a" || ok.Dataset != "5m" || ok.Licence != "terms" || ok.Entitlement != "licensed" {
		t.Fatalf("trimmed meta = %+v", ok)
	}

	// as_of accepted forms.
	cases := map[string]string{
		"2026-12-27":                "2026-12-26T18:30:00Z",
		"2026-12-27 09:15":          "2026-12-27T03:45:00Z",
		"2026-12-27 09:15:30":       "2026-12-27T03:45:30Z",
		"2026-12-27T09:15:00+05:30": "2026-12-27T03:45:00Z",
		"2026-12-27T09:15:00Z":      "2026-12-27T09:15:00Z",
		"":                          "",
	}
	for raw, want := range cases {
		if err := NormalizeMeta(&MetaInput{AsOf: raw}); err != nil {
			t.Fatalf("as_of %q: %v", raw, err)
		}
		var in MetaInput
		in.AsOf = raw
		if err := NormalizeMeta(&in); err != nil || in.AsOf != want {
			t.Fatalf("as_of %q -> %q (%v), want %q", raw, in.AsOf, err, want)
		}
	}

	// Invalid metadata rejects the whole import without touching storage.
	dir := t.TempDir()
	s := New(dir)
	if _, err := s.ImportCSVWithMeta("Y", strings.NewReader(metaTestCSV), MetaInput{AsOf: "nope"}); !errors.Is(err, ErrInvalidMeta) {
		t.Fatalf("import with bad meta: err = %v", err)
	}
	if _, err := s.Load("Y"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bars should not exist after rejected import: %v", err)
	}
}

func TestMetaLegacySeriesAndErrors(t *testing.T) {
	dir := t.TempDir()
	// Legacy series: CSV present, no metadata sidecar.
	legacy := "ts,open,high,low,close,volume\n1700000000,100,102,99,101,1000\n"
	if err := os.WriteFile(filepath.Join(dir, "OLD.csv"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(dir)

	m, err := s.Meta("OLD")
	if err != nil {
		t.Fatalf("Meta legacy: %v", err)
	}
	if m.Symbol != "OLD" || m.Source != SourceUnspecified || m.Licence != LicenceUnspecified ||
		m.Entitlement != EntitlementUnspecified || m.ImportedAt != "" || m.Bars != 0 {
		t.Fatalf("legacy defaults wrong: %+v", m)
	}
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].Meta == nil || list[0].Meta.Source != SourceUnspecified {
		t.Fatalf("List legacy meta: %+v (%v)", list, err)
	}
	stats, err := s.Stats("OLD")
	if err != nil || stats.Meta == nil || stats.Meta.Licence != LicenceUnspecified {
		t.Fatalf("Stats legacy meta: %+v (%v)", stats, err)
	}

	// Unknown symbol and invalid symbol.
	if _, err := s.Meta("NOPE"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Meta missing: %v", err)
	}
	if _, err := s.Meta("bad symbol"); !errors.Is(err, ErrInvalidSymbol) {
		t.Fatalf("Meta invalid: %v", err)
	}

	// Corrupt metadata surfaces as an error rather than silently resetting.
	if err := os.WriteFile(filepath.Join(dir, "OLD.meta.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Meta("OLD"); err == nil || !strings.Contains(err.Error(), "corrupt metadata") {
		t.Fatalf("corrupt meta err = %v", err)
	}
	if _, err := s.List(); err == nil || !strings.Contains(err.Error(), "corrupt metadata") {
		t.Fatalf("List with corrupt meta err = %v", err)
	}
	if _, err := s.ImportCSV("OLD", strings.NewReader(legacy)); err == nil || !strings.Contains(err.Error(), "corrupt metadata") {
		t.Fatalf("import with corrupt meta err = %v", err)
	}
}
