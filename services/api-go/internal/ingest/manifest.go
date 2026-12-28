// Package ingest implements the licensed end-of-day data ingestion pipeline:
// a delivery manifest (source, licence, entitlement and as-of metadata plus a
// format profile) and its vendor files are validated, converted into canonical
// bars and merged into the local bar store with provenance. It never fetches
// data itself — callers hand over the manifest and file bytes (the CLI reads
// them from disk, the API from a multipart upload) — and it ships no licensed
// market data.
//
// Three formats are understood:
//   - nse-udiff-eod: the NSE/BSE UDiFF common EOD bhavcopy layout (header
//     names TckrSymb, TradDt, OpnPric, HghPric, LwPric, ClsPric, TtlTradgVol).
//     The column names are reference metadata for the published layout; verify
//     them against the actual vendor file before relying on them.
//   - column-map: any vendor EOD CSV whose columns are named in the manifest.
//     Use this for MCX bhavcopy-style files and other vendors.
//   - bar-csv: ready-made bar CSVs in the bar store grammar (header optional,
//     timestamps as given, one file per symbol) imported verbatim.
//
// EOD rows are stamped at the session close of the manifest exchange (and MCX
// commodity class) on the row's IST date and must fall on a trading session of
// the local calendar (weekends and DATA_DIR/holidays.txt holidays are
// rejected). Validation is all-or-nothing: any invalid row rejects the whole
// delivery before anything is written.
package ingest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
)

// Manifest and format constants.
const (
	ManifestVersion = 1

	FormatNSEUDiff  = "nse-udiff-eod"
	FormatColumnMap = "column-map"
	FormatBarCSV    = "bar-csv"

	ExchangeNSE = "NSE"
	ExchangeBSE = "BSE"
	ExchangeMCX = "MCX"

	ClassNonAgri = "non_agri"
	ClassAgri    = "agri"

	maxManifestBytes = 256 << 10
)

// Manifest describes one licensed dataset delivery. Paths in Files are relative
// to the manifest and use forward slashes.
type Manifest struct {
	ManifestVersion int               `json:"manifest_version"`
	Source          string            `json:"source"`
	Dataset         string            `json:"dataset,omitempty"`
	Licence         string            `json:"licence"`
	Entitlement     string            `json:"entitlement"`
	AsOf            string            `json:"as_of"`
	Exchange        string            `json:"exchange"`
	CommodityClass  string            `json:"commodity_class,omitempty"`
	Format          string            `json:"format"`
	Columns         *Columns          `json:"columns,omitempty"`
	Filters         []Filter          `json:"filters,omitempty"`
	Remap           map[string]string `json:"remap,omitempty"`
	Files           []File            `json:"files"`
}

// Columns names the CSV header columns of a column-map delivery. Volume is
// optional; the rest are required.
type Columns struct {
	Symbol string `json:"symbol"`
	Date   string `json:"date"`
	Open   string `json:"open"`
	High   string `json:"high"`
	Low    string `json:"low"`
	Close  string `json:"close"`
	Volume string `json:"volume,omitempty"`
}

// Filter keeps only rows whose Column value is listed in Values (exact match
// after trimming whitespace), e.g. SctySrs = EQ in a UDiFF bhavcopy.
type Filter struct {
	Column string   `json:"column"`
	Values []string `json:"values"`
}

// File is one dataset file. Symbol is only valid for bar-csv and defaults to
// the file basename without its extension.
type File struct {
	Path   string `json:"path"`
	Symbol string `json:"symbol,omitempty"`
}

// ParseManifest decodes and normalizes a manifest, rejecting unknown fields
// and missing provenance. Source, licence, entitlement and as_of are required:
// the pipeline refuses to ingest data whose terms are undeclared.
func ParseManifest(raw []byte) (Manifest, error) {
	var m Manifest
	if len(bytes.TrimSpace(raw)) == 0 {
		return m, fmt.Errorf("%w: manifest is empty", ErrInvalidManifest)
	}
	if len(raw) > maxManifestBytes {
		return m, fmt.Errorf("%w: manifest is too large (max %d bytes)", ErrInvalidManifest, maxManifestBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return Manifest{}, fmt.Errorf("%w: manifest must contain a single JSON object", ErrInvalidManifest)
	}
	if err := normalizeManifest(&m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func normalizeManifest(m *Manifest) error {
	if m.ManifestVersion != ManifestVersion {
		return fmt.Errorf("%w: manifest_version must be %d, got %d", ErrInvalidManifest, ManifestVersion, m.ManifestVersion)
	}

	meta := bars.MetaInput{
		Source:      m.Source,
		Dataset:     m.Dataset,
		Licence:     m.Licence,
		Entitlement: m.Entitlement,
		AsOf:        m.AsOf,
	}
	if err := bars.NormalizeMeta(&meta); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	m.Source, m.Dataset, m.Licence, m.Entitlement, m.AsOf = meta.Source, meta.Dataset, meta.Licence, meta.Entitlement, meta.AsOf
	for _, req := range []struct{ name, val string }{
		{"source", m.Source},
		{"licence", m.Licence},
		{"entitlement", m.Entitlement},
		{"as_of", m.AsOf},
	} {
		if req.val == "" {
			return fmt.Errorf("%w: %s is required", ErrInvalidManifest, req.name)
		}
	}

	m.Exchange = strings.ToUpper(strings.TrimSpace(m.Exchange))
	switch m.Exchange {
	case ExchangeNSE, ExchangeBSE, ExchangeMCX:
	default:
		return fmt.Errorf("%w: exchange must be NSE, BSE or MCX, got %q", ErrInvalidManifest, m.Exchange)
	}
	m.CommodityClass = strings.ToLower(strings.TrimSpace(m.CommodityClass))
	if m.Exchange != ExchangeMCX {
		if m.CommodityClass != "" {
			return fmt.Errorf("%w: commodity_class %q is only valid with exchange MCX", ErrInvalidManifest, m.CommodityClass)
		}
	} else {
		if m.CommodityClass == "" {
			m.CommodityClass = ClassNonAgri
		}
		if m.CommodityClass != ClassNonAgri && m.CommodityClass != ClassAgri {
			return fmt.Errorf("%w: unknown commodity_class %q (want non_agri or agri)", ErrInvalidManifest, m.CommodityClass)
		}
	}

	m.Format = strings.ToLower(strings.TrimSpace(m.Format))
	switch m.Format {
	case FormatNSEUDiff, FormatColumnMap, FormatBarCSV:
	default:
		return fmt.Errorf("%w: format must be %s, %s or %s, got %q", ErrInvalidManifest, FormatNSEUDiff, FormatColumnMap, FormatBarCSV, m.Format)
	}
	eod := m.Format != FormatBarCSV
	if m.Format == FormatNSEUDiff && m.Exchange == ExchangeMCX {
		return fmt.Errorf("%w: format %s does not cover MCX; use %s", ErrInvalidManifest, FormatNSEUDiff, FormatColumnMap)
	}

	if m.Columns != nil && m.Format != FormatColumnMap {
		return fmt.Errorf("%w: columns is only valid for format %s", ErrInvalidManifest, FormatColumnMap)
	}
	if m.Format == FormatColumnMap {
		if m.Columns == nil {
			return fmt.Errorf("%w: columns is required for format %s", ErrInvalidManifest, FormatColumnMap)
		}
		c := m.Columns
		for _, f := range []struct {
			name     string
			val      *string
			required bool
		}{
			{"symbol", &c.Symbol, true},
			{"date", &c.Date, true},
			{"open", &c.Open, true},
			{"high", &c.High, true},
			{"low", &c.Low, true},
			{"close", &c.Close, true},
			{"volume", &c.Volume, false},
		} {
			*f.val = strings.TrimSpace(*f.val)
			if f.required && *f.val == "" {
				return fmt.Errorf("%w: columns.%s is required", ErrInvalidManifest, f.name)
			}
		}
	}

	if len(m.Filters) > 0 && !eod {
		return fmt.Errorf("%w: filters is only valid for format %s and %s", ErrInvalidManifest, FormatNSEUDiff, FormatColumnMap)
	}
	for i := range m.Filters {
		f := &m.Filters[i]
		f.Column = strings.TrimSpace(f.Column)
		if f.Column == "" {
			return fmt.Errorf("%w: filters[%d].column is required", ErrInvalidManifest, i)
		}
		if len(f.Values) == 0 {
			return fmt.Errorf("%w: filters[%d].values must not be empty", ErrInvalidManifest, i)
		}
		for j := range f.Values {
			f.Values[j] = strings.TrimSpace(f.Values[j])
		}
	}

	if len(m.Remap) > 0 && !eod {
		return fmt.Errorf("%w: remap is only valid for format %s and %s", ErrInvalidManifest, FormatNSEUDiff, FormatColumnMap)
	}
	if len(m.Remap) > 0 {
		clean := make(map[string]string, len(m.Remap))
		for k, v := range m.Remap {
			key := strings.ToUpper(strings.TrimSpace(k))
			val := strings.ToUpper(strings.TrimSpace(v))
			if key == "" {
				return fmt.Errorf("%w: remap keys must not be empty", ErrInvalidManifest)
			}
			if !bars.ValidSymbol(val) {
				return fmt.Errorf("%w: remap[%q]: target symbol %q is invalid", ErrInvalidManifest, k, v)
			}
			if _, dup := clean[key]; dup {
				return fmt.Errorf("%w: remap contains duplicate key %q", ErrInvalidManifest, key)
			}
			clean[key] = val
		}
		m.Remap = clean
	}

	if len(m.Files) == 0 {
		return fmt.Errorf("%w: files must contain at least one entry", ErrInvalidManifest)
	}
	seen := make(map[string]bool, len(m.Files))
	for i := range m.Files {
		f := &m.Files[i]
		p := strings.ReplaceAll(strings.TrimSpace(f.Path), "\\", "/")
		clean := path.Clean(p)
		if p == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			return fmt.Errorf("%w: files[%d].path %q must be a relative path inside the manifest directory", ErrInvalidManifest, i, f.Path)
		}
		f.Path = clean
		if seen[clean] {
			return fmt.Errorf("%w: files contains duplicate path %q", ErrInvalidManifest, clean)
		}
		seen[clean] = true

		f.Symbol = strings.ToUpper(strings.TrimSpace(f.Symbol))
		if m.Format == FormatBarCSV {
			if f.Symbol == "" {
				base := path.Base(clean)
				f.Symbol = strings.ToUpper(strings.TrimSuffix(base, path.Ext(base)))
			}
			if !bars.ValidSymbol(f.Symbol) {
				return fmt.Errorf("%w: files[%d].symbol %q is invalid", ErrInvalidManifest, i, f.Symbol)
			}
		} else if f.Symbol != "" {
			return fmt.Errorf("%w: files[%d].symbol is only valid for format %s", ErrInvalidManifest, i, FormatBarCSV)
		}
	}
	return nil
}
