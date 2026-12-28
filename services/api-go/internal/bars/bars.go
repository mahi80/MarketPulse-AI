// Package bars stores canonical OHLCV bar series on the local filesystem as CSV,
// one file per symbol under the store directory. It is the MVP bar store; the
// Parquet/DuckDB store planned in architecture/ADAPTIVE_REGIME_ENGINE.md will
// replace it behind the same Import/Load/List calls.
package bars

import (
	"bufio"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

var (
	symbolRe         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$`)
	ErrInvalidSymbol = errors.New("bars: invalid symbol")
	ErrNotFound      = errors.New("bars: symbol not found")
	ErrCorrupt       = errors.New("bars: corrupt store")
)

// IST is India Standard Time. India observes no DST, so a fixed +05:30 zone is exact
// and avoids depending on system tzdata.
var IST = time.FixedZone("IST", 5*3600+30*60)

// ValidSymbol reports whether symbol is safe to use as a file name component.
func ValidSymbol(symbol string) bool { return symbolRe.MatchString(symbol) }

type SymbolInfo struct {
	Symbol  string `json:"symbol"`
	Count   int    `json:"count"`
	FirstTs int64  `json:"first_ts"`
	LastTs  int64  `json:"last_ts"`
	Meta    *Meta  `json:"meta,omitempty"`
}

type ImportResult struct {
	Symbol   string `json:"symbol"`
	Rows     int    `json:"rows"`     // data rows read from the uploaded CSV
	Inserted int    `json:"inserted"` // rows that added a new timestamp
	Updated  int    `json:"updated"`  // rows that replaced an existing bar with different values
	Total    int    `json:"total"`    // bars stored for the symbol after merge
	FirstTs  int64  `json:"first_ts"`
	LastTs   int64  `json:"last_ts"`
	Meta     Meta   `json:"meta"`
}

type Store struct {
	dir string
	mu  sync.Mutex
	now func() time.Time

	// Test seams for failure injection. Nil means the real OS operation.
	syncFileHook   func(*os.File) error
	renameFileHook func(oldpath, newpath string) error
}

func New(dir string) *Store { return &Store{dir: dir, now: time.Now} }

func (s *Store) syncFile(f *os.File) error {
	if s.syncFileHook != nil {
		return s.syncFileHook(f)
	}
	return f.Sync()
}

func (s *Store) renameFile(oldpath, newpath string) error {
	if s.renameFileHook != nil {
		return s.renameFileHook(oldpath, newpath)
	}
	return os.Rename(oldpath, newpath)
}

// Tx exposes store operations while holding the store mutex for the whole
// transaction. It lets ingestion snapshot, apply across several symbols, write
// rollback state and restore atomically with respect to direct imports in the
// same process. Callers must only use tx inside WithTransaction.
type Tx struct {
	s *Store
}

// WithTransaction runs fn while holding the store mutex. Other reads, imports
// and rollbacks through this Store block until fn returns.
func (s *Store) WithTransaction(fn func(tx *Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fn(&Tx{s: s})
}

func (s *Store) path(symbol string) string { return filepath.Join(s.dir, symbol+".csv") }

// ImportCSV parses CSV bars and merges them into the symbol's stored series
// without changing previously recorded provenance metadata. Rows are keyed by
// timestamp: an incoming row replaces a stored row with the same ts, and later
// rows in the same upload win over earlier duplicates. The file is rewritten
// atomically (temp file + rename).
func (s *Store) ImportCSV(symbol string, r io.Reader) (ImportResult, error) {
	return s.ImportCSVWithMeta(symbol, r, MetaInput{})
}

// ImportCSVWithMeta is ImportCSV plus dataset provenance (source, licence,
// entitlement, as-of). Empty input fields preserve the stored value; fields
// with no stored value default to "unspecified". The canonical CSV fingerprint
// and imported_at timestamp are server-computed on every import.
func (s *Store) ImportCSVWithMeta(symbol string, r io.Reader, in MetaInput) (ImportResult, error) {
	if !ValidSymbol(symbol) {
		return ImportResult{}, fmt.Errorf("%w: %q", ErrInvalidSymbol, symbol)
	}
	if err := NormalizeMeta(&in); err != nil {
		return ImportResult{}, err
	}
	parsed, rows, err := ParseCSV(r)
	if err != nil {
		return ImportResult{}, err
	}
	var res ImportResult
	err = s.WithTransaction(func(tx *Tx) error {
		var err error
		res, err = tx.importParsed(symbol, parsed, rows, in)
		return err
	})
	return res, err
}

// ImportCSVWithMeta is the transaction-scoped form of Store.ImportCSVWithMeta.
func (tx *Tx) ImportCSVWithMeta(symbol string, r io.Reader, in MetaInput) (ImportResult, error) {
	if !ValidSymbol(symbol) {
		return ImportResult{}, fmt.Errorf("%w: %q", ErrInvalidSymbol, symbol)
	}
	if err := NormalizeMeta(&in); err != nil {
		return ImportResult{}, err
	}
	parsed, rows, err := ParseCSV(r)
	if err != nil {
		return ImportResult{}, err
	}
	return tx.importParsed(symbol, parsed, rows, in)
}

func (tx *Tx) importParsed(symbol string, parsed []engine.Bar, rows int, in MetaInput) (ImportResult, error) {
	// Load previous provenance before touching the CSV so a corrupt metadata
	// file fails the import without half-applying it.
	var prev *Meta
	if m, err := tx.s.readMetaUnlocked(symbol); err == nil {
		prev = m
	} else if !errors.Is(err, ErrNotFound) {
		return ImportResult{}, err
	}

	merged := make(map[int64]engine.Bar, len(parsed))
	if existing, err := tx.s.readUnlocked(symbol); err == nil {
		for _, b := range existing {
			merged[b.Ts] = b
		}
	} else if !errors.Is(err, ErrNotFound) {
		return ImportResult{}, err
	}
	inserted, updated := 0, 0
	for _, b := range parsed {
		if prevBar, ok := merged[b.Ts]; ok {
			if prevBar != b {
				updated++ // correction: same timestamp, different OHLCV
			}
		} else {
			inserted++
		}
		merged[b.Ts] = b
	}

	all := make([]engine.Bar, 0, len(merged))
	for _, b := range merged {
		all = append(all, b)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Ts < all[j].Ts })

	// Keep the pre-import bytes so a metadata write failure can also restore the
	// CSV that was just replaced instead of leaving the pair inconsistent.
	snap, err := tx.SnapshotSymbols([]string{symbol})
	if err != nil {
		return ImportResult{}, err
	}
	fingerprint, err := tx.s.writeUnlocked(symbol, all)
	if err != nil {
		return ImportResult{}, err
	}

	meta := defaultMeta(symbol)
	if prev != nil {
		meta = *prev
	}
	meta.Symbol = symbol
	if in.Source != "" {
		meta.Source = in.Source
	}
	if in.Dataset != "" {
		meta.Dataset = in.Dataset
	}
	if in.Licence != "" {
		meta.Licence = in.Licence
	}
	if in.Entitlement != "" {
		meta.Entitlement = in.Entitlement
	}
	if in.AsOf != "" {
		meta.AsOf = in.AsOf
	}
	meta.Fingerprint = fingerprint
	meta.Bars = len(all)
	meta.FirstTs = all[0].Ts
	meta.LastTs = all[len(all)-1].Ts
	meta.ImportedAt = tx.s.nowTime().UTC().Format(time.RFC3339)
	if err := tx.s.writeMetaUnlocked(symbol, meta); err != nil {
		if rbErr := tx.RestoreSnapshots(snap); rbErr != nil {
			return ImportResult{}, fmt.Errorf("%w (rollback failed: %v)", err, rbErr)
		}
		return ImportResult{}, err
	}

	return ImportResult{
		Symbol:   symbol,
		Rows:     rows,
		Inserted: inserted,
		Updated:  updated,
		Total:    len(all),
		FirstTs:  all[0].Ts,
		LastTs:   all[len(all)-1].Ts,
		Meta:     meta,
	}, nil
}

// Load returns the stored bars for symbol in ascending time order.
func (s *Store) Load(symbol string) ([]engine.Bar, error) {
	var out []engine.Bar
	err := s.WithTransaction(func(tx *Tx) error {
		var err error
		out, err = tx.Load(symbol)
		return err
	})
	return out, err
}

// Load is Load within a transaction.
func (tx *Tx) Load(symbol string) ([]engine.Bar, error) {
	if !ValidSymbol(symbol) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidSymbol, symbol)
	}
	return tx.s.readUnlocked(symbol)
}

// Stats returns the count and time range for one symbol.
func (s *Store) Stats(symbol string) (SymbolInfo, error) {
	var out SymbolInfo
	err := s.WithTransaction(func(tx *Tx) error {
		if !ValidSymbol(symbol) {
			return fmt.Errorf("%w: %q", ErrInvalidSymbol, symbol)
		}
		var err error
		out, err = tx.s.statsUnlocked(symbol)
		return err
	})
	return out, err
}

// List returns stats for every stored symbol, sorted by symbol name.
func (s *Store) List() ([]SymbolInfo, error) {
	var out []SymbolInfo
	err := s.WithTransaction(func(tx *Tx) error {
		entries, err := os.ReadDir(tx.s.dir)
		if err != nil {
			if os.IsNotExist(err) {
				out = []SymbolInfo{}
				return nil
			}
			return fmt.Errorf("bars: list store: %w", err)
		}
		out = make([]SymbolInfo, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".csv") {
				continue
			}
			if e.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: symlink store file %q", ErrCorrupt, e.Name())
			}
			symbol := strings.TrimSuffix(e.Name(), ".csv")
			if !ValidSymbol(symbol) {
				continue
			}
			info, err := tx.s.statsUnlocked(symbol)
			if err != nil {
				return err
			}
			out = append(out, info)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Symbol < out[j].Symbol })
		return nil
	})
	return out, err
}

func (s *Store) statsUnlocked(symbol string) (SymbolInfo, error) {
	all, err := s.readUnlocked(symbol)
	if err != nil {
		return SymbolInfo{}, err
	}
	meta, err := s.metaOrDefaultUnlocked(symbol)
	if err != nil {
		return SymbolInfo{}, err
	}
	return SymbolInfo{
		Symbol:  symbol,
		Count:   len(all),
		FirstTs: all[0].Ts,
		LastTs:  all[len(all)-1].Ts,
		Meta:    &meta,
	}, nil
}

func (s *Store) readUnlocked(symbol string) ([]engine.Bar, error) {
	f, err := os.Open(s.path(symbol))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %q", ErrNotFound, symbol)
		}
		return nil, fmt.Errorf("bars: open %s: %w", symbol, err)
	}
	defer f.Close()
	all, _, err := ParseCSV(f)
	if err != nil {
		return nil, fmt.Errorf("%w: store file for %s: %v", ErrCorrupt, symbol, err)
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("%w: empty store file for %s", ErrCorrupt, symbol)
	}
	return all, nil
}

// writeUnlocked rewrites the symbol CSV atomically and returns the SHA-256
// fingerprint (hex) of the exact canonical file contents written.
func (s *Store) writeUnlocked(symbol string, all []engine.Bar) (string, error) {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return "", fmt.Errorf("bars: create store dir: %w", err)
	}
	tmp, err := os.CreateTemp(s.dir, symbol+".*.tmp")
	if err != nil {
		return "", fmt.Errorf("bars: temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			_ = os.Remove(tmpName)
		}
	}()

	hash := sha256.New()
	bw := bufio.NewWriter(io.MultiWriter(tmp, hash))
	if _, err := bw.WriteString("ts,open,high,low,close,volume\n"); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("bars: write: %w", err)
	}
	for _, b := range all {
		if _, err := fmt.Fprintf(bw, "%d,%s,%s,%s,%s,%s\n", b.Ts,
			f64(b.Open), f64(b.High), f64(b.Low), f64(b.Close), f64(b.Volume)); err != nil {
			_ = tmp.Close()
			return "", fmt.Errorf("bars: write: %w", err)
		}
	}
	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("bars: flush: %w", err)
	}
	if err := s.syncFile(tmp); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("bars: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("bars: close temp file: %w", err)
	}
	if err := s.renameFile(tmpName, s.path(symbol)); err != nil {
		return "", fmt.Errorf("bars: install store file: %w", err)
	}
	tmpName = "" // renamed; nothing to clean up
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func f64(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// ParseCSV parses OHLCV rows. Accepted layouts:
//   - With a header naming columns (case-insensitive): ts|time|timestamp|date,
//     open, high, low, close, and optional volume. Extra columns are ignored.
//   - Without a header: positional ts,open,high,low,close[,volume].
//
// Timestamps may be epoch seconds, epoch milliseconds/microseconds, RFC3339, or
// naive "YYYY-MM-DD[ HH:MM[:SS]]" interpreted as IST. Every row is validated;
// the first invalid row fails the whole file with its 1-based line number.
func ParseCSV(r io.Reader) ([]engine.Bar, int, error) {
	cr := csv.NewReader(bufio.NewReader(r))
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true

	var (
		bars    []engine.Bar
		rows    int
		colIdx  [6]int // ts, open, high, low, close, volume; -1 when absent
		hasVol  bool
		lines   int
		sawHead bool
	)
	colIdx = [6]int{0, 1, 2, 3, 4, 5}

	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, lines, fmt.Errorf("csv: %w", err)
		}
		lines++
		if len(rec) == 0 || (len(rec) == 1 && strings.TrimSpace(rec[0]) == "") {
			continue
		}

		if !sawHead {
			sawHead = true
			first := strings.TrimSpace(strings.TrimPrefix(rec[0], "\ufeff"))
			if _, numErr := strconv.ParseFloat(first, 64); numErr != nil {
				idx, vol, err := parseHeader(rec)
				if err != nil {
					return nil, lines, fmt.Errorf("row %d: %w", lines, err)
				}
				colIdx, hasVol = idx, vol
				continue // header consumed
			}
			// No header: positional columns, 5 or 6 fields.
			if len(rec) < 5 || len(rec) > 6 {
				return nil, lines, fmt.Errorf("row %d: expected 5 or 6 columns (ts,open,high,low,close[,volume]), got %d", lines, len(rec))
			}
			colIdx = [6]int{0, 1, 2, 3, 4, 5}
			hasVol = len(rec) == 6
		}

		bar, err := parseRow(rec, colIdx, hasVol)
		if err != nil {
			return nil, lines, fmt.Errorf("row %d: %w", lines, err)
		}
		bars = append(bars, bar)
		rows++
	}

	if rows == 0 {
		return nil, lines, fmt.Errorf("csv: no data rows found")
	}
	return bars, rows, nil
}

func parseHeader(rec []string) ([6]int, bool, error) {
	idx := [6]int{-1, -1, -1, -1, -1, -1}
	names := [6][]string{
		{"ts", "time", "timestamp", "date", "datetime"},
		{"open"}, {"high"}, {"low"}, {"close"}, {"volume", "vol"},
	}
	for i, raw := range rec {
		name := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff")))
		for c, aliases := range names {
			if idx[c] != -1 {
				continue
			}
			for _, a := range aliases {
				if name == a {
					idx[c] = i
				}
			}
		}
	}
	required := []string{"timestamp (ts/time/timestamp/date)", "open", "high", "low", "close"}
	for c := 0; c < 5; c++ {
		if idx[c] == -1 {
			return idx, false, fmt.Errorf("header: missing required column %s", required[c])
		}
	}
	return idx, idx[5] != -1, nil
}

func parseRow(rec []string, idx [6]int, hasVol bool) (engine.Bar, error) {
	get := func(i int) (string, error) {
		if i < 0 || i >= len(rec) {
			return "", fmt.Errorf("missing column %d (record has %d fields)", i, len(rec))
		}
		return strings.TrimSpace(rec[i]), nil
	}
	tsRaw, err := get(idx[0])
	if err != nil {
		return engine.Bar{}, err
	}
	ts, err := parseTimestamp(tsRaw)
	if err != nil {
		return engine.Bar{}, err
	}

	var vals [5]float64 // open, high, low, close, volume
	fields := []string{"open", "high", "low", "close", "volume"}
	for k := 0; k < 5; k++ {
		if k == 4 && !hasVol {
			vals[4] = 0
			continue
		}
		raw, err := get(idx[k+1])
		if err != nil {
			return engine.Bar{}, err
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return engine.Bar{}, fmt.Errorf("%s: invalid number %q", fields[k], raw)
		}
		vals[k] = v
	}

	bar := engine.Bar{
		Ts:     ts,
		Open:   vals[0],
		High:   vals[1],
		Low:    vals[2],
		Close:  vals[3],
		Volume: vals[4],
	}
	if bar.Open <= 0 || bar.High <= 0 || bar.Low <= 0 || bar.Close <= 0 {
		return engine.Bar{}, fmt.Errorf("prices must be positive")
	}
	if bar.High < bar.Low || bar.High < bar.Open || bar.High < bar.Close || bar.Low > bar.Open || bar.Low > bar.Close {
		return engine.Bar{}, fmt.Errorf("inconsistent high/low (o=%v h=%v l=%v c=%v)", bar.Open, bar.High, bar.Low, bar.Close)
	}
	if bar.Volume < 0 {
		return engine.Bar{}, fmt.Errorf("volume must be >= 0")
	}
	return bar, nil
}

func parseTimestamp(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty timestamp")
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		switch {
		case n >= 1_000_000_000_000_000: // microseconds
			return n / 1_000_000, nil
		case n >= 100_000_000_000: // milliseconds
			return n / 1_000, nil
		default: // seconds
			return n, nil
		}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.Unix(), nil
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04",
		"2006-01-02T15:04",
		"2006-01-02",
	} {
		if t, err := time.ParseInLocation(layout, s, IST); err == nil {
			return t.Unix(), nil
		}
	}
	return 0, fmt.Errorf("unparseable timestamp %q", raw)
}
