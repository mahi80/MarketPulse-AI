// Package journal persists paper trade-journal entries (thesis, planned risk,
// execution and post-trade review) as JSON files, one per entry, under a store
// directory. MVP storage; moves to Postgres with accounts later.
package journal

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	idRe         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	ErrNotFound  = errors.New("journal: not found")
	ErrInvalidID = errors.New("journal: invalid entry id")
)

const (
	StatusPlanned = "planned"
	StatusOpen    = "open"
	StatusClosed  = "closed"

	SideLong  = "long"
	SideShort = "short"

	maxTextLen = 4000
	maxTags    = 10
	maxTagLen  = 40
)

// Entry is one journal record: the trade idea, its risk plan, execution and review.
// Server-managed fields: ID, CreatedAt, UpdatedAt, RealizedPnl (computed when
// closed unless supplied), RMultiple (RealizedPnl / PlannedRisk), PlannedRisk
// (computed from entry/stop/qty when omitted).
type Entry struct {
	ID          string    `json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Symbol      string    `json:"symbol"`
	Side        string    `json:"side"`
	Segment     string    `json:"segment,omitempty"`
	Strategy    string    `json:"strategy,omitempty"`
	Status      string    `json:"status"`
	Thesis      string    `json:"thesis"`
	RiskPlan    string    `json:"risk_plan,omitempty"`
	Review      string    `json:"review,omitempty"`
	EntryPrice  *float64  `json:"entry_price,omitempty"`
	StopLoss    *float64  `json:"stop_loss,omitempty"`
	Target      *float64  `json:"target,omitempty"`
	Qty         *float64  `json:"qty,omitempty"`
	PlannedRisk *float64  `json:"planned_risk,omitempty"`
	ExitPrice   *float64  `json:"exit_price,omitempty"`
	ExitReason  string    `json:"exit_reason,omitempty"`
	RealizedPnl *float64  `json:"realized_pnl,omitempty"`
	RMultiple   *float64  `json:"r_multiple,omitempty"`
	Confidence  *int      `json:"confidence,omitempty"`
	Tags        []string  `json:"tags,omitempty"`
}

// Normalize trims and canonicalises an entry, validates invariants and derives
// planned risk, realized P&L and R-multiple. It is called on every create/update.
func Normalize(e *Entry) error {
	if e == nil {
		return fmt.Errorf("entry is required")
	}
	e.Symbol = strings.TrimSpace(e.Symbol)
	if e.Symbol == "" {
		return fmt.Errorf("symbol is required")
	}
	if len(e.Symbol) > 64 {
		return fmt.Errorf("symbol must be at most 64 characters")
	}
	e.Side = strings.ToLower(strings.TrimSpace(e.Side))
	if e.Side != SideLong && e.Side != SideShort {
		return fmt.Errorf("side must be long or short")
	}
	e.Status = strings.ToLower(strings.TrimSpace(e.Status))
	if e.Status == "" {
		e.Status = StatusPlanned
	}
	if e.Status != StatusPlanned && e.Status != StatusOpen && e.Status != StatusClosed {
		return fmt.Errorf("status must be planned, open or closed")
	}
	e.Segment = strings.ToLower(strings.TrimSpace(e.Segment))
	if e.Segment != "" && e.Segment != "options" && e.Segment != "futures" && e.Segment != "equity" {
		return fmt.Errorf("segment must be options, futures or equity")
	}
	e.Strategy = strings.TrimSpace(e.Strategy)
	if len(e.Strategy) > 120 {
		return fmt.Errorf("strategy must be at most 120 characters")
	}
	e.Thesis = strings.TrimSpace(e.Thesis)
	if e.Thesis == "" {
		return fmt.Errorf("thesis is required (why this trade)")
	}
	if len(e.Thesis) > maxTextLen {
		return fmt.Errorf("thesis must be at most %d characters", maxTextLen)
	}
	e.RiskPlan = strings.TrimSpace(e.RiskPlan)
	if len(e.RiskPlan) > maxTextLen {
		return fmt.Errorf("risk_plan must be at most %d characters", maxTextLen)
	}
	e.Review = strings.TrimSpace(e.Review)
	if len(e.Review) > maxTextLen {
		return fmt.Errorf("review must be at most %d characters", maxTextLen)
	}
	e.ExitReason = strings.TrimSpace(e.ExitReason)
	if len(e.ExitReason) > 500 {
		return fmt.Errorf("exit_reason must be at most 500 characters")
	}

	if e.Confidence != nil && (*e.Confidence < 1 || *e.Confidence > 5) {
		return fmt.Errorf("confidence must be within 1..=5")
	}

	for name, v := range map[string]*float64{
		"entry_price": e.EntryPrice,
		"stop_loss":   e.StopLoss,
		"target":      e.Target,
		"qty":         e.Qty,
		"exit_price":  e.ExitPrice,
	} {
		if v != nil && !(isFinite(*v) && *v > 0) {
			return fmt.Errorf("%s must be a positive number", name)
		}
	}
	if e.PlannedRisk != nil && !(isFinite(*e.PlannedRisk) && *e.PlannedRisk >= 0) {
		return fmt.Errorf("planned_risk must be >= 0")
	}
	if e.RealizedPnl != nil && !isFinite(*e.RealizedPnl) {
		return fmt.Errorf("realized_pnl must be a finite number")
	}

	// Directional sanity when both prices are supplied.
	if e.EntryPrice != nil && e.StopLoss != nil {
		if e.Side == SideLong && *e.StopLoss >= *e.EntryPrice {
			return fmt.Errorf("stop_loss must be below entry_price for a long entry")
		}
		if e.Side == SideShort && *e.StopLoss <= *e.EntryPrice {
			return fmt.Errorf("stop_loss must be above entry_price for a short entry")
		}
	}
	if e.EntryPrice != nil && e.Target != nil {
		if e.Side == SideLong && *e.Target <= *e.EntryPrice {
			return fmt.Errorf("target must be above entry_price for a long entry")
		}
		if e.Side == SideShort && *e.Target >= *e.EntryPrice {
			return fmt.Errorf("target must be below entry_price for a short entry")
		}
	}

	// Planned risk (₹): derived from entry/stop/qty when omitted.
	if e.PlannedRisk == nil && e.EntryPrice != nil && e.StopLoss != nil && e.Qty != nil {
		risk := math.Abs(*e.EntryPrice-*e.StopLoss) * *e.Qty
		e.PlannedRisk = &risk
	}

	// Exit fields only make sense once closed; realized P&L and R derive from them.
	if e.Status == StatusClosed {
		if e.ExitPrice == nil {
			return fmt.Errorf("exit_price is required when status is closed")
		}
		if e.RealizedPnl == nil && e.EntryPrice != nil && e.Qty != nil {
			pnl := (*e.ExitPrice - *e.EntryPrice) * *e.Qty
			if e.Side == SideShort {
				pnl = (*e.EntryPrice - *e.ExitPrice) * *e.Qty
			}
			e.RealizedPnl = &pnl
		}
		if e.PlannedRisk != nil && *e.PlannedRisk > 0 && e.RealizedPnl != nil {
			r := *e.RealizedPnl / *e.PlannedRisk
			e.RMultiple = &r
		} else {
			e.RMultiple = nil
		}
	} else {
		if e.ExitPrice != nil {
			return fmt.Errorf("exit_price requires status closed")
		}
		if e.ExitReason != "" {
			return fmt.Errorf("exit_reason requires status closed")
		}
		e.RealizedPnl = nil
		e.RMultiple = nil
	}

	// Tags: trimmed, non-empty, deduplicated, bounded.
	if len(e.Tags) > 32 {
		return fmt.Errorf("tags: too many entries")
	}
	seen := map[string]bool{}
	tags := make([]string, 0, len(e.Tags))
	for _, t := range e.Tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if len(t) > maxTagLen {
			return fmt.Errorf("tags must be at most %d characters each", maxTagLen)
		}
		key := strings.ToLower(t)
		if seen[key] {
			continue
		}
		seen[key] = true
		tags = append(tags, t)
	}
	if len(tags) > maxTags {
		return fmt.Errorf("tags: at most %d tags", maxTags)
	}
	if len(tags) == 0 {
		e.Tags = nil
	} else {
		e.Tags = tags
	}
	return nil
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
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

// NewID returns a sortable, collision-resistant entry id.
func NewID(t time.Time) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return t.UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b[:])
}

// Create validates and persists a new entry, assigning ID/CreatedAt/UpdatedAt.
func (s *Store) Create(e *Entry) error {
	if e == nil {
		return fmt.Errorf("entry is required")
	}
	if err := Normalize(e); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	e.ID = NewID(now)
	e.CreatedAt = now
	e.UpdatedAt = now
	return s.write(e)
}

// Update replaces the mutable fields of an existing entry, preserving ID and
// CreatedAt and bumping UpdatedAt.
func (s *Store) Update(id string, e *Entry) error {
	if !idRe.MatchString(id) {
		return fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	if e == nil {
		return fmt.Errorf("entry is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := s.read(id)
	if err != nil {
		return err
	}
	if err := Normalize(e); err != nil {
		return err
	}
	e.ID = old.ID
	e.CreatedAt = old.CreatedAt
	e.UpdatedAt = s.now().UTC()
	if e.UpdatedAt.Before(old.CreatedAt) {
		e.UpdatedAt = old.CreatedAt
	}
	return s.write(e)
}

func (s *Store) Get(id string) (*Entry, error) {
	if !idRe.MatchString(id) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(id)
}

// List returns all entries, newest first (CreatedAt desc, then ID desc).
func (s *Store) List() ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dirEntries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []Entry{}, nil
		}
		return nil, fmt.Errorf("journal: list store: %w", err)
	}
	out := make([]Entry, 0, len(dirEntries))
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(de.Name(), ".json")
		if !idRe.MatchString(id) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.dir, de.Name()))
		if err != nil {
			return nil, fmt.Errorf("journal: read %s: %w", id, err)
		}
		var e Entry
		if err := json.Unmarshal(data, &e); err != nil {
			return nil, fmt.Errorf("journal: corrupt entry %s: %w", id, err)
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// Delete removes an entry by id.
func (s *Store) Delete(id string) error {
	if !idRe.MatchString(id) {
		return fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.path(id)); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %q", ErrNotFound, id)
		}
		return fmt.Errorf("journal: delete %s: %w", id, err)
	}
	return nil
}

func (s *Store) read(id string) (*Entry, error) {
	data, err := os.ReadFile(s.path(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %q", ErrNotFound, id)
		}
		return nil, fmt.Errorf("journal: read %s: %w", id, err)
	}
	var e Entry
	if err := json.Unmarshal(data, &e); err != nil {
		return nil, fmt.Errorf("journal: corrupt entry %s: %w", id, err)
	}
	return &e, nil
}

func (s *Store) write(e *Entry) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("journal: create store dir: %w", err)
	}
	data, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return fmt.Errorf("journal: encode: %w", err)
	}
	tmp, err := os.CreateTemp(s.dir, e.ID+".*.tmp")
	if err != nil {
		return fmt.Errorf("journal: temp file: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("journal: write: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("journal: sync: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("journal: close: %w", err)
	}
	if err := os.Rename(tmpName, s.path(e.ID)); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("journal: install: %w", err)
	}
	return nil
}
