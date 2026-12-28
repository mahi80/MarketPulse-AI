package bars

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// Default provenance labels stamped when an import does not declare them.
const (
	SourceUnspecified      = "unspecified"
	LicenceUnspecified     = "unspecified"
	EntitlementUnspecified = "unspecified"
)

var (
	// ErrInvalidMeta reports malformed dataset provenance supplied on import.
	ErrInvalidMeta = errors.New("bars: invalid dataset metadata")
	// ErrStore reports an internal persistence failure (wrapped for 5xx mapping).
	ErrStore = errors.New("bars: store failure")
)

const (
	maxSourceLen      = 80
	maxDatasetLen     = 40
	maxLicenceLen     = 200
	maxEntitlementLen = 80
)

// MetaInput is the provenance a client may declare when importing bars.
// Empty fields keep the previously stored value (or the unspecified default).
type MetaInput struct {
	Source      string
	Dataset     string
	Licence     string
	Entitlement string
	AsOf        string
}

// Meta records where a stored bar series came from, under what terms, and when
// it was last imported. It lives next to the CSV as <symbol>.meta.json.
type Meta struct {
	Symbol      string `json:"symbol"`
	Source      string `json:"source"`
	Dataset     string `json:"dataset,omitempty"`
	Licence     string `json:"licence"`
	Entitlement string `json:"entitlement"`
	AsOf        string `json:"as_of,omitempty"`
	ImportedAt  string `json:"imported_at,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Bars        int    `json:"bars"`
	FirstTs     int64  `json:"first_ts"`
	LastTs      int64  `json:"last_ts"`
}

func defaultMeta(symbol string) Meta {
	return Meta{
		Symbol:      symbol,
		Source:      SourceUnspecified,
		Licence:     LicenceUnspecified,
		Entitlement: EntitlementUnspecified,
	}
}

// NormalizeMeta trims, length-checks and canonicalizes provenance fields. AsOf
// is accepted as RFC3339 or naive IST "YYYY-MM-DD[ HH:MM[:SS]]" and rewritten
// as UTC RFC3339.
func NormalizeMeta(in *MetaInput) error {
	fields := []struct {
		name string
		val  *string
		max  int
	}{
		{"source", &in.Source, maxSourceLen},
		{"dataset", &in.Dataset, maxDatasetLen},
		{"licence", &in.Licence, maxLicenceLen},
		{"entitlement", &in.Entitlement, maxEntitlementLen},
	}
	for _, f := range fields {
		v := strings.TrimSpace(*f.val)
		if err := checkMetaText(f.name, v, f.max); err != nil {
			return err
		}
		*f.val = v
	}
	asOf, err := normalizeAsOf(in.AsOf)
	if err != nil {
		return err
	}
	in.AsOf = asOf
	return nil
}

func checkMetaText(name, v string, max int) error {
	if len([]rune(v)) > max {
		return fmt.Errorf("%w: %s must be at most %d characters", ErrInvalidMeta, name, max)
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: %s must not contain control characters", ErrInvalidMeta, name)
		}
	}
	return nil
}

func normalizeAsOf(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, IST); err == nil {
			return t.UTC().Format(time.RFC3339), nil
		}
	}
	return "", fmt.Errorf("%w: as_of must be RFC3339 or YYYY-MM-DD[ HH:MM] (IST), got %q", ErrInvalidMeta, raw)
}

func (s *Store) metaPath(symbol string) string {
	return filepath.Join(s.dir, symbol+".meta.json")
}

func (s *Store) nowTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// readMetaUnlocked loads <symbol>.meta.json. A missing file returns ErrNotFound.
func (s *Store) readMetaUnlocked(symbol string) (*Meta, error) {
	raw, err := os.ReadFile(s.metaPath(symbol))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: metadata for %q", ErrNotFound, symbol)
		}
		return nil, fmt.Errorf("%w: read metadata for %s: %v", ErrStore, symbol, err)
	}
	var m Meta
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%w: corrupt metadata file for %s: %w", ErrStore, symbol, err)
	}
	if m.Symbol == "" {
		m.Symbol = symbol
	}
	if m.Source == "" {
		m.Source = SourceUnspecified
	}
	if m.Licence == "" {
		m.Licence = LicenceUnspecified
	}
	if m.Entitlement == "" {
		m.Entitlement = EntitlementUnspecified
	}
	return &m, nil
}

// metaOrDefaultUnlocked returns stored metadata, or defaults when the series
// predates metadata tracking.
func (s *Store) metaOrDefaultUnlocked(symbol string) (Meta, error) {
	m, err := s.readMetaUnlocked(symbol)
	if err == nil {
		return *m, nil
	}
	if errors.Is(err, ErrNotFound) {
		return defaultMeta(symbol), nil
	}
	return Meta{}, err
}

func (s *Store) writeMetaUnlocked(symbol string, m Meta) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("%w: create store dir: %v", ErrStore, err)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: encode metadata for %s: %v", ErrStore, symbol, err)
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(s.dir, symbol+".meta.*.tmp")
	if err != nil {
		return fmt.Errorf("%w: metadata temp file: %v", ErrStore, err)
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("%w: write metadata for %s: %v", ErrStore, symbol, err)
	}
	if err := s.syncFile(tmp); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("%w: sync metadata for %s: %w", ErrStore, symbol, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("%w: close metadata temp file: %v", ErrStore, err)
	}
	if err := s.renameFile(tmpName, s.metaPath(symbol)); err != nil {
		return fmt.Errorf("%w: install metadata file: %w", ErrStore, err)
	}
	tmpName = ""
	return nil
}

// Meta returns the stored provenance for symbol with defaults filled in. It
// returns ErrNotFound when the symbol has no stored bars.
func (s *Store) Meta(symbol string) (Meta, error) {
	var out Meta
	err := s.WithTransaction(func(tx *Tx) error {
		var err error
		out, err = tx.Meta(symbol)
		return err
	})
	return out, err
}

// Meta is Meta within a transaction.
func (tx *Tx) Meta(symbol string) (Meta, error) {
	if !ValidSymbol(symbol) {
		return Meta{}, fmt.Errorf("%w: %q", ErrInvalidSymbol, symbol)
	}
	if _, err := tx.s.readUnlocked(symbol); err != nil {
		return Meta{}, err
	}
	return tx.s.metaOrDefaultUnlocked(symbol)
}
