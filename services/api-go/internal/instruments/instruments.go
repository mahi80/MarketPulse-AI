// Package instruments is the canonical instrument master. It serves a built-in
// seed registry of NSE/BSE indices, liquid cash equities and MCX commodity
// contracts (read-only) plus user-defined contract records stored as JSON files
// under the data directory.
//
// The seed data is indicative reference metadata (symbol, exchange, ISIN, lot
// and tick size) pinned to SeedVersion — it is not a live exchange contract
// master; verify lot sizes and contract terms against the exchange before use.
package instruments

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
)

const (
	// SeedVersion identifies the built-in reference data revision.
	SeedVersion = "instruments-2026.12-v2"

	ExchangeNSE = "NSE"
	ExchangeBSE = "BSE"
	ExchangeMCX = "MCX"

	TypeIndex     = "index"
	TypeEquity    = "equity"
	TypeFuture    = "future"
	TypeOption    = "option"
	TypeCommodity = "commodity"

	SegmentIndex     = "INDEX"
	SegmentEquity    = "EQUITY"
	SegmentFutures   = "FUTURES"
	SegmentOptions   = "OPTIONS"
	SegmentCommodity = "COMMODITY"

	StatusActive   = "active"
	StatusInactive = "inactive"

	CurrencyINR = "INR"

	SourceUser = "user"
	SourceSeed = "seed:" + SeedVersion

	defaultEquityTick = 0.01
	defaultDerivTick  = 0.05
	maxLotSize        = 1_000_000
	maxAliases        = 10
	maxAliasLen       = 40
	maxNameLen        = 120
)

var (
	ErrInvalidSymbol = errors.New("instruments: invalid symbol")
	ErrNotFound      = errors.New("instruments: not found")
	ErrBuiltin       = errors.New("instruments: built-in instrument is read-only")
	ErrInvalid       = errors.New("instruments: invalid instrument")

	isinRe = regexp.MustCompile(`^[A-Z]{2}[A-Z0-9]{9}[0-9]$`)
)

// Instrument is one canonical instrument-master record. Segment is derived from
// Type; Source/Builtin/CreatedAt/UpdatedAt are managed by the store.
type Instrument struct {
	Symbol     string   `json:"symbol"`
	Name       string   `json:"name"`
	Exchange   string   `json:"exchange"`
	Segment    string   `json:"segment"`
	Type       string   `json:"type"`
	Underlying string   `json:"underlying,omitempty"`
	ISIN       string   `json:"isin,omitempty"`
	LotSize    int      `json:"lot_size,omitempty"`
	TickSize   float64  `json:"tick_size,omitempty"`
	Expiry     string   `json:"expiry,omitempty"`
	Strike     float64  `json:"strike,omitempty"`
	OptionType string   `json:"option_type,omitempty"`
	Currency   string   `json:"currency"`
	Status     string   `json:"status"`
	Aliases    []string `json:"aliases,omitempty"`
	Source     string   `json:"source"`
	Builtin    bool     `json:"builtin"`
	CreatedAt  string   `json:"created_at,omitempty"`
	UpdatedAt  string   `json:"updated_at,omitempty"`
}

func segmentFor(typ string) (string, bool) {
	switch typ {
	case TypeIndex:
		return SegmentIndex, true
	case TypeEquity:
		return SegmentEquity, true
	case TypeFuture:
		return SegmentFutures, true
	case TypeOption:
		return SegmentOptions, true
	case TypeCommodity:
		return SegmentCommodity, true
	default:
		return "", false
	}
}

// Normalize canonicalises fields in place and enforces type-specific rules.
// It clears store-managed fields.
func Normalize(in *Instrument) error {
	in.Source = SourceUser
	in.Builtin = false
	in.CreatedAt = ""
	in.UpdatedAt = ""

	in.Symbol = strings.ToUpper(strings.TrimSpace(in.Symbol))
	if !bars.ValidSymbol(in.Symbol) {
		return fmt.Errorf("%w: %q", ErrInvalidSymbol, in.Symbol)
	}
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	if in.Name == "" {
		return fmt.Errorf("%w: name is required", ErrInvalid)
	}
	if len([]rune(in.Name)) > maxNameLen {
		return fmt.Errorf("%w: name is too long (max %d characters)", ErrInvalid, maxNameLen)
	}

	in.Exchange = strings.ToUpper(strings.TrimSpace(in.Exchange))
	if in.Exchange != ExchangeNSE && in.Exchange != ExchangeBSE && in.Exchange != ExchangeMCX {
		return fmt.Errorf("%w: exchange must be NSE, BSE or MCX, got %q", ErrInvalid, in.Exchange)
	}

	in.Type = strings.ToLower(strings.TrimSpace(in.Type))
	seg, ok := segmentFor(in.Type)
	if !ok {
		return fmt.Errorf("%w: type must be index, equity, future, option or commodity, got %q", ErrInvalid, in.Type)
	}
	in.Segment = seg
	if in.Type == TypeCommodity && in.Exchange != ExchangeMCX {
		return fmt.Errorf("%w: commodity instruments must be listed on MCX, got %q", ErrInvalid, in.Exchange)
	}
	if (in.Type == TypeIndex || in.Type == TypeEquity) && in.Exchange == ExchangeMCX {
		return fmt.Errorf("%w: %s instruments must be listed on NSE or BSE, got %q", ErrInvalid, in.Type, in.Exchange)
	}

	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	if in.Currency == "" {
		in.Currency = CurrencyINR
	}
	if in.Currency != CurrencyINR {
		return fmt.Errorf("%w: currency must be INR, got %q", ErrInvalid, in.Currency)
	}

	in.Status = strings.ToLower(strings.TrimSpace(in.Status))
	if in.Status == "" {
		in.Status = StatusActive
	}
	if in.Status != StatusActive && in.Status != StatusInactive {
		return fmt.Errorf("%w: status must be active or inactive, got %q", ErrInvalid, in.Status)
	}

	in.Underlying = strings.ToUpper(strings.TrimSpace(in.Underlying))
	in.ISIN = strings.ToUpper(strings.TrimSpace(in.ISIN))
	in.OptionType = strings.ToUpper(strings.TrimSpace(in.OptionType))
	in.Expiry = strings.TrimSpace(in.Expiry)

	switch in.Type {
	case TypeIndex, TypeEquity:
		if in.Underlying != "" {
			return fmt.Errorf("%w: underlying is only valid for future and option instruments", ErrInvalid)
		}
		if in.Expiry != "" || in.Strike != 0 || in.OptionType != "" {
			return fmt.Errorf("%w: expiry, strike and option_type are only valid for derivative instruments", ErrInvalid)
		}
		if in.Type == TypeIndex && in.ISIN != "" {
			return fmt.Errorf("%w: indices do not carry an ISIN", ErrInvalid)
		}
		if in.ISIN != "" && !isinRe.MatchString(in.ISIN) {
			return fmt.Errorf("%w: isin %q is not a valid 12-character ISIN", ErrInvalid, in.ISIN)
		}
		if in.LotSize < 0 {
			return fmt.Errorf("%w: lot_size must be > 0", ErrInvalid)
		}
		if in.Type == TypeEquity && in.LotSize == 0 {
			in.LotSize = 1
		}
		if in.Type == TypeIndex && in.LotSize == 0 {
			return fmt.Errorf("%w: lot_size is required for index derivatives", ErrInvalid)
		}
	case TypeFuture:
		if in.Underlying == "" {
			return fmt.Errorf("%w: underlying is required for futures", ErrInvalid)
		}
		if !bars.ValidSymbol(in.Underlying) {
			return fmt.Errorf("%w: invalid underlying %q", ErrInvalid, in.Underlying)
		}
		if in.ISIN != "" {
			return fmt.Errorf("%w: isin is only valid for equities", ErrInvalid)
		}
		if in.Strike != 0 || in.OptionType != "" {
			return fmt.Errorf("%w: strike and option_type are only valid for options", ErrInvalid)
		}
		if in.Expiry != "" {
			if _, err := time.Parse("2006-01-02", in.Expiry); err != nil {
				return fmt.Errorf("%w: expiry %q must be YYYY-MM-DD", ErrInvalid, in.Expiry)
			}
		}
		if in.LotSize <= 0 {
			return fmt.Errorf("%w: lot_size must be > 0 for futures", ErrInvalid)
		}
	case TypeOption:
		if in.Underlying == "" {
			return fmt.Errorf("%w: underlying is required for options", ErrInvalid)
		}
		if !bars.ValidSymbol(in.Underlying) {
			return fmt.Errorf("%w: invalid underlying %q", ErrInvalid, in.Underlying)
		}
		if in.ISIN != "" {
			return fmt.Errorf("%w: isin is only valid for equities", ErrInvalid)
		}
		if in.Expiry == "" {
			return fmt.Errorf("%w: expiry is required for options", ErrInvalid)
		}
		if _, err := time.Parse("2006-01-02", in.Expiry); err != nil {
			return fmt.Errorf("%w: expiry %q must be YYYY-MM-DD", ErrInvalid, in.Expiry)
		}
		if in.OptionType != "CE" && in.OptionType != "PE" {
			return fmt.Errorf("%w: option_type must be CE or PE, got %q", ErrInvalid, in.OptionType)
		}
		if in.Strike <= 0 {
			return fmt.Errorf("%w: strike must be > 0 for options", ErrInvalid)
		}
		if in.LotSize <= 0 {
			return fmt.Errorf("%w: lot_size must be > 0 for options", ErrInvalid)
		}
	case TypeCommodity:
		if in.Underlying != "" {
			return fmt.Errorf("%w: underlying is only valid for future and option instruments", ErrInvalid)
		}
		if in.ISIN != "" {
			return fmt.Errorf("%w: isin is only valid for equities", ErrInvalid)
		}
		if in.Expiry != "" || in.Strike != 0 || in.OptionType != "" {
			return fmt.Errorf("%w: expiry, strike and option_type are only valid for derivative instruments", ErrInvalid)
		}
		if in.LotSize <= 0 {
			return fmt.Errorf("%w: lot_size must be > 0 for commodity contracts", ErrInvalid)
		}
	}
	if in.LotSize > maxLotSize {
		return fmt.Errorf("%w: lot_size is unreasonably large (max %d)", ErrInvalid, maxLotSize)
	}

	if in.TickSize == 0 {
		if in.Type == TypeEquity {
			in.TickSize = defaultEquityTick
		} else {
			in.TickSize = defaultDerivTick
		}
	}
	if in.TickSize < 0 || in.TickSize > 1000 {
		return fmt.Errorf("%w: tick_size must be in (0, 1000]", ErrInvalid)
	}

	// Aliases: trimmed, upper-cased, deduplicated, excluding the symbol itself.
	aliases := make([]string, 0, len(in.Aliases))
	seen := map[string]bool{in.Symbol: true}
	for _, raw := range in.Aliases {
		a := strings.ToUpper(strings.Join(strings.Fields(raw), " "))
		if a == "" || seen[a] {
			continue
		}
		if len([]rune(a)) > maxAliasLen {
			return fmt.Errorf("%w: alias %q is too long (max %d characters)", ErrInvalid, a, maxAliasLen)
		}
		if len(aliases) >= maxAliases {
			return fmt.Errorf("%w: too many aliases (max %d)", ErrInvalid, maxAliases)
		}
		seen[a] = true
		aliases = append(aliases, a)
	}
	if len(aliases) == 0 {
		aliases = nil
	}
	in.Aliases = aliases
	return nil
}

// Store persists user-defined instruments as one JSON file per symbol.
type Store struct {
	dir string
	mu  sync.Mutex
	now func() time.Time
}

func New(dir string) *Store { return &Store{dir: dir, now: time.Now} }

func (s *Store) path(symbol string) string { return filepath.Join(s.dir, symbol+".json") }

// List returns built-in and custom instruments sorted by symbol.
func (s *Store) List() ([]Instrument, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	custom, err := s.readAllUnlocked()
	if err != nil {
		return nil, err
	}
	out := make([]Instrument, 0, len(builtinList)+len(custom))
	for _, b := range builtinList {
		out = append(out, b)
	}
	for _, c := range custom {
		if _, isBuiltin := builtinBySymbol[c.Symbol]; isBuiltin {
			continue // defensive: never shadow a built-in
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Symbol < out[j].Symbol })
	return out, nil
}

// Get returns one instrument by symbol (case-insensitive).
func (s *Store) Get(symbol string) (Instrument, error) {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	if !bars.ValidSymbol(sym) {
		return Instrument{}, fmt.Errorf("%w: %q", ErrInvalidSymbol, symbol)
	}
	if b, ok := builtinBySymbol[sym]; ok {
		return b, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readUnlocked(sym)
}

// Upsert creates or replaces a custom instrument. Built-in symbols cannot be
// modified (ErrBuiltin). It returns the stored record and whether it was new.
func (s *Store) Upsert(in Instrument) (Instrument, bool, error) {
	if err := Normalize(&in); err != nil {
		return Instrument{}, false, err
	}
	if _, isBuiltin := builtinBySymbol[in.Symbol]; isBuiltin {
		return Instrument{}, false, fmt.Errorf("%w: %s", ErrBuiltin, in.Symbol)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	created := true
	if prev, err := s.readUnlocked(in.Symbol); err == nil {
		created = false
		in.CreatedAt = prev.CreatedAt
	} else if !errors.Is(err, ErrNotFound) {
		return Instrument{}, false, err
	}
	now := s.now().UTC().Format(time.RFC3339)
	if in.CreatedAt == "" {
		in.CreatedAt = now
	}
	in.UpdatedAt = now
	if err := s.writeUnlocked(in); err != nil {
		return Instrument{}, false, err
	}
	return in, created, nil
}

// Delete removes a custom instrument. Built-ins cannot be deleted (ErrBuiltin).
func (s *Store) Delete(symbol string) error {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	if !bars.ValidSymbol(sym) {
		return fmt.Errorf("%w: %q", ErrInvalidSymbol, symbol)
	}
	if _, isBuiltin := builtinBySymbol[sym]; isBuiltin {
		return fmt.Errorf("%w: %s", ErrBuiltin, sym)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.path(sym)); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %q", ErrNotFound, sym)
		}
		return fmt.Errorf("instruments: delete %s: %w", sym, err)
	}
	return nil
}

func (s *Store) readAllUnlocked() ([]Instrument, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("instruments: list store: %w", err)
	}
	out := make([]Instrument, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		sym := strings.TrimSuffix(e.Name(), ".json")
		if !bars.ValidSymbol(sym) {
			continue
		}
		inst, err := s.readUnlocked(sym)
		if err != nil {
			return nil, err
		}
		out = append(out, inst)
	}
	return out, nil
}

func (s *Store) readUnlocked(symbol string) (Instrument, error) {
	raw, err := os.ReadFile(s.path(symbol))
	if err != nil {
		if os.IsNotExist(err) {
			return Instrument{}, fmt.Errorf("%w: %q", ErrNotFound, symbol)
		}
		return Instrument{}, fmt.Errorf("instruments: read %s: %w", symbol, err)
	}
	var inst Instrument
	if err := json.Unmarshal(raw, &inst); err != nil {
		return Instrument{}, fmt.Errorf("instruments: corrupt store file for %s: %w", symbol, err)
	}
	inst.Builtin = false
	inst.Source = SourceUser
	return inst, nil
}

func (s *Store) writeUnlocked(inst Instrument) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("instruments: create store dir: %w", err)
	}
	raw, err := json.MarshalIndent(inst, "", "  ")
	if err != nil {
		return fmt.Errorf("instruments: encode %s: %w", inst.Symbol, err)
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(s.dir, inst.Symbol+".*.tmp")
	if err != nil {
		return fmt.Errorf("instruments: temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("instruments: write %s: %w", inst.Symbol, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("instruments: sync %s: %w", inst.Symbol, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("instruments: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, s.path(inst.Symbol)); err != nil {
		return fmt.Errorf("instruments: install store file: %w", err)
	}
	tmpName = ""
	return nil
}
