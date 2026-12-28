// Package watchlists persists named lists of research symbols. A watchlist has
// a name, optional description and an ordered, de-duplicated set of symbols.
// MVP storage: one JSON file per watchlist under a store directory; moves to
// Postgres with user accounts later.
package watchlists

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

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
)

var (
	idRe         = regexp.MustCompile(`^wl-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)
	ErrNotFound  = errors.New("watchlists: not found")
	ErrInvalidID = errors.New("watchlists: invalid watchlist id")
	ErrInvalid   = errors.New("watchlists: invalid")
	ErrStore     = errors.New("watchlists: store failure")
)

const (
	maxNameLen        = 80
	maxDescriptionLen = 500
	maxSymbols        = 100
)

// Watchlist is one named symbol list. Revision starts at 1 and increments on
// every update; Actor records which server identity created it.
type Watchlist struct {
	ID          string    `json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Revision    int       `json:"revision"`
	Actor       string    `json:"actor,omitempty"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Symbols     []string  `json:"symbols"`
}

// CreateInput holds the client-supplied fields of a new watchlist. Actor is
// set by the caller (resolved from the request identity), never from client
// JSON.
type CreateInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Symbols     []string `json:"symbols"`
	Actor       string   `json:"-"`
}

// UpdateParams holds the editable fields of an existing watchlist. An empty
// Name keeps the current name; nil Symbols keeps the current symbols, while an
// empty slice clears them.
type UpdateParams struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Symbols     []string `json:"symbols"`
}

func normalizeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: name is required", ErrInvalid)
	}
	if len(name) > maxNameLen {
		return "", fmt.Errorf("%w: name must be at most %d characters", ErrInvalid, maxNameLen)
	}
	return name, nil
}

func normalizeDescription(desc string) (string, error) {
	desc = strings.TrimSpace(desc)
	if len(desc) > maxDescriptionLen {
		return "", fmt.Errorf("%w: description must be at most %d characters", ErrInvalid, maxDescriptionLen)
	}
	return desc, nil
}

func normalizeSymbols(symbols []string) ([]string, error) {
	if len(symbols) > maxSymbols*2 {
		return nil, fmt.Errorf("%w: symbols: too many entries", ErrInvalid)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(symbols))
	for _, sym := range symbols {
		sym = strings.ToUpper(strings.TrimSpace(sym))
		if sym == "" {
			continue
		}
		if !bars.ValidSymbol(sym) {
			return nil, fmt.Errorf("%w: invalid symbol %q", ErrInvalid, sym)
		}
		if seen[sym] {
			continue
		}
		seen[sym] = true
		out = append(out, sym)
	}
	if len(out) > maxSymbols {
		return nil, fmt.Errorf("%w: symbols: at most %d symbols", ErrInvalid, maxSymbols)
	}
	if len(out) == 0 {
		out = nil
	}
	return out, nil
}

type Store struct {
	dir   string
	actor string
	mu    sync.Mutex
	now   func() time.Time
}

func New(dir, actor string) *Store {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "api"
	}
	return &Store{dir: dir, actor: actor, now: time.Now}
}

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".json") }

// NewID returns a sortable, collision-resistant watchlist id.
func NewID(t time.Time) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "wl-" + t.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:])
}

// Create validates and persists a new watchlist.
func (s *Store) Create(in CreateInput) (*Watchlist, error) {
	name, err := normalizeName(in.Name)
	if err != nil {
		return nil, err
	}
	desc, err := normalizeDescription(in.Description)
	if err != nil {
		return nil, err
	}
	symbols, err := normalizeSymbols(in.Symbols)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	actor := strings.TrimSpace(in.Actor)
	if actor == "" {
		actor = s.actor
	}
	now := s.now().UTC()
	wl := &Watchlist{
		ID:          NewID(now),
		CreatedAt:   now,
		UpdatedAt:   now,
		Revision:    1,
		Actor:       actor,
		Name:        name,
		Description: desc,
		Symbols:     symbols,
	}
	if err := s.write(wl); err != nil {
		return nil, err
	}
	return wl, nil
}

// Update replaces the editable fields of a watchlist and bumps the revision.
func (s *Store) Update(id string, in UpdateParams) (*Watchlist, error) {
	if !idRe.MatchString(id) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	wl, err := s.read(id)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) != "" {
		name, err := normalizeName(in.Name)
		if err != nil {
			return nil, err
		}
		wl.Name = name
	}
	desc, err := normalizeDescription(in.Description)
	if err != nil {
		return nil, err
	}
	wl.Description = desc
	if in.Symbols != nil {
		symbols, err := normalizeSymbols(in.Symbols)
		if err != nil {
			return nil, err
		}
		wl.Symbols = symbols
	}
	now := s.now().UTC()
	if now.Before(wl.UpdatedAt) {
		now = wl.UpdatedAt
	}
	wl.Revision++
	wl.UpdatedAt = now
	if err := s.write(wl); err != nil {
		return nil, err
	}
	return wl, nil
}

// Get returns a watchlist by id.
func (s *Store) Get(id string) (*Watchlist, error) {
	if !idRe.MatchString(id) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(id)
}

// List returns all watchlists ordered by name (case-insensitive), then id.
func (s *Store) List() ([]Watchlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []Watchlist{}, nil
		}
		return nil, fmt.Errorf("%w: list store: %v", ErrStore, err)
	}
	out := make([]Watchlist, 0, len(entries))
	for _, de := range entries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(de.Name(), ".json")
		if !idRe.MatchString(id) {
			continue
		}
		wl, err := s.read(id)
		if err != nil {
			return nil, err
		}
		out = append(out, *wl)
	}
	sort.Slice(out, func(i, j int) bool {
		ni, nj := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if ni != nj {
			return ni < nj
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Delete removes a watchlist by id.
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
		return fmt.Errorf("%w: delete %s: %v", ErrStore, id, err)
	}
	return nil
}

func (s *Store) read(id string) (*Watchlist, error) {
	data, err := os.ReadFile(s.path(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %q", ErrNotFound, id)
		}
		return nil, fmt.Errorf("%w: read %s: %v", ErrStore, id, err)
	}
	var wl Watchlist
	if err := json.Unmarshal(data, &wl); err != nil {
		return nil, fmt.Errorf("%w: corrupt watchlist %s: %v", ErrStore, id, err)
	}
	return &wl, nil
}

func (s *Store) write(wl *Watchlist) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("%w: create store dir: %v", ErrStore, err)
	}
	data, err := json.MarshalIndent(wl, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: encode: %v", ErrStore, err)
	}
	tmp, err := os.CreateTemp(s.dir, wl.ID+".*.tmp")
	if err != nil {
		return fmt.Errorf("%w: temp file: %v", ErrStore, err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("%w: write: %v", ErrStore, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("%w: sync: %v", ErrStore, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("%w: close: %v", ErrStore, err)
	}
	if err := os.Rename(tmpName, s.path(wl.ID)); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("%w: install: %v", ErrStore, err)
	}
	return nil
}
