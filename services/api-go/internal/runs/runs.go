// Package runs persists backtest runs as JSON files, one per run, under a store
// directory. This is the MVP persistence layer; it will move to Postgres when
// multi-user accounts land.
package runs

import (
	"crypto/rand"
	"encoding/hex"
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

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

var (
	idRe         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	ErrNotFound  = errors.New("runs: not found")
	ErrInvalidID = errors.New("runs: invalid run id")
	ErrCorrupt   = errors.New("runs: corrupt run")
)

// Run is one persisted backtest execution.
type Run struct {
	ID        string              `json:"id"`
	CreatedAt time.Time           `json:"created_at"`
	Symbol    string              `json:"symbol,omitempty"`
	Bars      int                 `json:"bars"`
	Strategy  engine.StrategySpec `json:"strategy"`
	Config    engine.ConfigSpec   `json:"config"`
	// InputFingerprint is a SHA-256 over the resolved request inputs
	// (symbol, bars, strategy, config) so a run can be reproduced and audited.
	InputFingerprint string         `json:"inputs_fingerprint,omitempty"`
	Report           *engine.Report `json:"report"`
}

// Summary is the list-view projection of a Run (no equity curve / trade list).
type Summary struct {
	ID             string    `json:"id"`
	CreatedAt      time.Time `json:"created_at"`
	Symbol         string    `json:"symbol,omitempty"`
	Strategy       string    `json:"strategy"`
	Bars           int       `json:"bars"`
	Trades         int       `json:"trades"`
	FinalEquity    float64   `json:"final_equity"`
	TotalReturnPct float64   `json:"total_return_pct"`
	MaxDrawdownPct float64   `json:"max_drawdown_pct"`
	TotalCosts     float64   `json:"total_costs"`
}

type Store struct {
	dir string
	mu  sync.Mutex
	now func() time.Time
}

func New(dir string) *Store {
	return &Store{dir: dir, now: time.Now}
}

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".json") }

// NewID returns a sortable, collision-resistant run id.
func NewID(t time.Time) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return t.UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b[:])
}

// Save writes run to disk, assigning ID and CreatedAt when empty. On success
// run.ID and run.CreatedAt are populated.
func (s *Store) Save(run *Run) error {
	if run == nil || run.Report == nil {
		return fmt.Errorf("runs: run and report are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if run.CreatedAt.IsZero() {
		run.CreatedAt = s.now().UTC()
	}
	if run.ID == "" {
		run.ID = NewID(run.CreatedAt)
	}
	if !idRe.MatchString(run.ID) {
		return fmt.Errorf("%w: %q", ErrInvalidID, run.ID)
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("runs: create store dir: %w", err)
	}
	data, err := json.Marshal(run)
	if err != nil {
		return fmt.Errorf("runs: encode: %w", err)
	}
	tmp, err := os.CreateTemp(s.dir, run.ID+".*.tmp")
	if err != nil {
		return fmt.Errorf("runs: temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("runs: write: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("runs: sync: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("runs: close: %w", err)
	}
	if err := os.Rename(tmpName, s.path(run.ID)); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("runs: install: %w", err)
	}
	return nil
}

// Get loads one run by id.
func (s *Store) Get(id string) (*Run, error) {
	if !idRe.MatchString(id) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fi, lerr := os.Lstat(s.path(id))
	if lerr != nil {
		if os.IsNotExist(lerr) {
			return nil, fmt.Errorf("%w: %q", ErrNotFound, id)
		}
		return nil, fmt.Errorf("runs: inspect %s: %w", id, lerr)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrCorrupt, id)
	}
	data, err := os.ReadFile(s.path(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %q", ErrNotFound, id)
		}
		return nil, fmt.Errorf("runs: read %s: %w", id, err)
	}
	var run Run
	if err := json.Unmarshal(data, &run); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrCorrupt, id, err)
	}
	if run.ID != id {
		return nil, fmt.Errorf("%w: %s: embedded id %q does not match filename", ErrCorrupt, id, run.ID)
	}
	return &run, nil
}

// List returns summaries of all stored runs, newest first.
func (s *Store) List() ([]Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []Summary{}, nil
		}
		return nil, fmt.Errorf("runs: list store: %w", err)
	}
	out := make([]Summary, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		if !idRe.MatchString(id) {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: %s is a symlink", ErrCorrupt, e.Name())
		}
		data, err := os.ReadFile(filepath.Join(s.dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("runs: read %s: %w", id, err)
		}
		var run Run
		if err := json.Unmarshal(data, &run); err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrCorrupt, id, err)
		}
		if run.ID != id {
			return nil, fmt.Errorf("%w: %s: embedded id %q does not match filename", ErrCorrupt, id, run.ID)
		}
		out = append(out, summarize(&run))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

func summarize(r *Run) Summary {
	sum := Summary{
		ID:        r.ID,
		CreatedAt: r.CreatedAt,
		Symbol:    r.Symbol,
		Strategy:  r.Strategy.Type,
		Bars:      r.Bars,
	}
	if sum.Strategy == "" {
		sum.Strategy = "ema_cross"
	}
	if r.Report != nil {
		sum.Trades = len(r.Report.Trades)
		sum.FinalEquity = r.Report.FinalEquity
		sum.TotalReturnPct = r.Report.TotalReturnPct
		sum.MaxDrawdownPct = r.Report.MaxDrawdownPct
		sum.TotalCosts = r.Report.TotalCosts
	}
	return sum
}
