// Package reviews persists evidence-linked execution reviews. A review binds a
// saved backtest run to a stored broker tradebook import, freezes the server
// reconciliation report computed at creation time as immutable evidence, and
// keeps user-editable notes (title, hypothesis, lesson, tags) with a revision
// counter. MVP storage: one JSON file per review under a store directory;
// moves to Postgres with accounts later.
package reviews

import (
	"crypto/rand"
	"crypto/sha256"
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

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/fills"
)

var (
	idRe         = regexp.MustCompile(`^rv-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)
	ErrNotFound  = errors.New("reviews: not found")
	ErrInvalidID = errors.New("reviews: invalid review id")
	ErrInvalid   = errors.New("reviews: invalid")
	ErrStore     = errors.New("reviews: store failure")
)

const (
	maxTitleLen = 120
	maxTextLen  = 4000
	maxTags     = 10
	maxTagLen   = 40

	defaultTitleSuffix = " execution review"
)

// RunMeta is the backtest provenance frozen into review evidence.
type RunMeta struct {
	CreatedAt        time.Time `json:"created_at"`
	Strategy         string    `json:"strategy"`
	InputFingerprint string    `json:"inputs_fingerprint,omitempty"`
}

// ImportMeta is the tradebook provenance frozen into review evidence.
type ImportMeta struct {
	ImportedAt      string  `json:"imported_at"`
	Source          string  `json:"source,omitempty"`
	FileName        string  `json:"file_name,omitempty"`
	Rows            int     `json:"rows"`
	Accepted        int     `json:"accepted"`
	Duplicates      int     `json:"duplicates"`
	ChargesIncluded bool    `json:"charges_included"`
	TotalCharges    float64 `json:"total_charges"`
}

// Evidence is the immutable snapshot frozen when a review is created: the
// symbol reconciled, the provenance of the run and import it compared, the
// full reconciliation report, and a SHA-256 digest of that report.
type Evidence struct {
	Symbol          string       `json:"symbol"`
	Run             RunMeta      `json:"run"`
	Import          ImportMeta   `json:"import"`
	Reconcile       fills.Report `json:"reconcile"`
	ReconcileDigest string       `json:"reconcile_digest"`
}

// Review is one evidence-linked execution review: frozen evidence plus
// user-editable notes. Revision starts at 1 and increments on every notes
// update; Actor records which server identity created/updated it.
type Review struct {
	ID         string    `json:"id"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	Revision   int       `json:"revision"`
	Actor      string    `json:"actor,omitempty"`
	RunID      string    `json:"run_id"`
	ImportID   string    `json:"import_id"`
	Symbol     string    `json:"symbol"`
	Title      string    `json:"title"`
	Hypothesis string    `json:"hypothesis,omitempty"`
	Lesson     string    `json:"lesson,omitempty"`
	Tags       []string  `json:"tags,omitempty"`
	Evidence   Evidence  `json:"evidence"`
}

// Summary is the list-view projection of a Review (no evidence snapshot).
type Summary struct {
	ID                string    `json:"id"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
	Revision          int       `json:"revision"`
	Actor             string    `json:"actor,omitempty"`
	RunID             string    `json:"run_id"`
	ImportID          string    `json:"import_id"`
	Symbol            string    `json:"symbol"`
	Title             string    `json:"title"`
	Tags              []string  `json:"tags,omitempty"`
	ReconcileVersion  string    `json:"reconcile_version"`
	Matched           int       `json:"matched"`
	UnmatchedExpected int       `json:"unmatched_expected"`
	UnmatchedActual   int       `json:"unmatched_actual"`
	TotalGrossDiff    float64   `json:"total_gross_diff"`
	ChargesIncluded   bool      `json:"charges_included"`
	TotalNetDiff      float64   `json:"total_net_diff"`
	HasLesson         bool      `json:"has_lesson"`
}

func (r *Review) summary() Summary {
	s := Summary{
		ID:                r.ID,
		CreatedAt:         r.CreatedAt,
		UpdatedAt:         r.UpdatedAt,
		Revision:          r.Revision,
		Actor:             r.Actor,
		RunID:             r.RunID,
		ImportID:          r.ImportID,
		Symbol:            r.Symbol,
		Title:             r.Title,
		Tags:              r.Tags,
		ReconcileVersion:  r.Evidence.Reconcile.Version,
		Matched:           r.Evidence.Reconcile.Matched,
		UnmatchedExpected: r.Evidence.Reconcile.UnmatchedExpected,
		UnmatchedActual:   r.Evidence.Reconcile.UnmatchedActual,
		TotalGrossDiff:    r.Evidence.Reconcile.TotalGrossDiff,
		ChargesIncluded:   r.Evidence.Reconcile.ChargesIncluded,
		TotalNetDiff:      r.Evidence.Reconcile.TotalNetDiff,
		HasLesson:         r.Lesson != "",
	}
	return s
}

// CreateInput holds the client-supplied fields of a new review. Run/import
// existence and reconciliation are resolved by the caller before Create.
type CreateInput struct {
	RunID      string   `json:"run_id"`
	ImportID   string   `json:"import_id"`
	Title      string   `json:"title"`
	Hypothesis string   `json:"hypothesis"`
	Lesson     string   `json:"lesson"`
	Tags       []string `json:"tags"`
	// Actor overrides the store default actor when non-empty (for example the
	// authenticated API-key actor). It is never read from client JSON.
	Actor string `json:"-"`
}

// UpdateParams holds the editable fields of an existing review. Evidence,
// run, import and symbol are immutable after creation.
type UpdateParams struct {
	Title      string   `json:"title"`
	Hypothesis string   `json:"hypothesis"`
	Lesson     string   `json:"lesson"`
	Tags       []string `json:"tags"`
}

// Digest returns the SHA-256 hex of the canonical JSON encoding of a
// reconciliation report, used to detect later tampering with frozen evidence.
func Digest(rep fills.Report) string {
	data, err := json.Marshal(rep)
	if err != nil {
		// fills.Report has no unmarshalable fields; treat failure as an
		// impossible state and return a sentinel that never matches a digest.
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// VerifyEvidence reports whether the frozen reconciliation evidence still
// matches its recorded digest.
func VerifyEvidence(rev *Review) bool {
	if rev == nil {
		return false
	}
	return rev.Evidence.ReconcileDigest != "" &&
		rev.Evidence.ReconcileDigest == Digest(rev.Evidence.Reconcile)
}

func normalizeNotes(symbol, title, hypothesis, lesson string, tags []string) (string, string, string, []string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		title = symbol + defaultTitleSuffix
	}
	if len(title) > maxTitleLen {
		return "", "", "", nil, fmt.Errorf("%w: title must be at most %d characters", ErrInvalid, maxTitleLen)
	}
	hypothesis = strings.TrimSpace(hypothesis)
	if len(hypothesis) > maxTextLen {
		return "", "", "", nil, fmt.Errorf("%w: hypothesis must be at most %d characters", ErrInvalid, maxTextLen)
	}
	lesson = strings.TrimSpace(lesson)
	if len(lesson) > maxTextLen {
		return "", "", "", nil, fmt.Errorf("%w: lesson must be at most %d characters", ErrInvalid, maxTextLen)
	}
	if len(tags) > 32 {
		return "", "", "", nil, fmt.Errorf("%w: tags: too many entries", ErrInvalid)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if len(t) > maxTagLen {
			return "", "", "", nil, fmt.Errorf("%w: tags must be at most %d characters each", ErrInvalid, maxTagLen)
		}
		key := strings.ToLower(t)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, t)
	}
	if len(out) > maxTags {
		return "", "", "", nil, fmt.Errorf("%w: tags: at most %d tags", ErrInvalid, maxTags)
	}
	if len(out) == 0 {
		out = nil
	}
	return title, hypothesis, lesson, out, nil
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

// NewID returns a sortable, collision-resistant review id.
func NewID(t time.Time) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "rv-" + t.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:])
}

// Create validates and persists a new review with frozen evidence. The
// evidence digest is always computed server-side from the supplied report.
func (s *Store) Create(in CreateInput, ev Evidence) (*Review, error) {
	in.RunID = strings.TrimSpace(in.RunID)
	in.ImportID = strings.TrimSpace(in.ImportID)
	if in.RunID == "" || in.ImportID == "" {
		return nil, fmt.Errorf("%w: run_id and import_id are required", ErrInvalid)
	}
	ev.Symbol = strings.ToUpper(strings.TrimSpace(ev.Symbol))
	if ev.Symbol == "" {
		return nil, fmt.Errorf("%w: evidence symbol is required", ErrInvalid)
	}
	if strings.TrimSpace(ev.Reconcile.Version) == "" {
		return nil, fmt.Errorf("%w: evidence has no reconciliation version", ErrInvalid)
	}
	if ev.Reconcile.RunID != in.RunID || ev.Reconcile.ImportID != in.ImportID {
		return nil, fmt.Errorf("%w: evidence does not match run_id/import_id", ErrInvalid)
	}
	title, hypothesis, lesson, tags, err := normalizeNotes(ev.Symbol, in.Title, in.Hypothesis, in.Lesson, in.Tags)
	if err != nil {
		return nil, err
	}
	ev.Run.Strategy = strings.TrimSpace(ev.Run.Strategy)
	ev.Import.Source = strings.TrimSpace(ev.Import.Source)
	ev.Import.FileName = strings.TrimSpace(ev.Import.FileName)
	ev.ReconcileDigest = Digest(ev.Reconcile)
	if ev.ReconcileDigest == "" {
		return nil, fmt.Errorf("%w: failed to digest reconciliation evidence", ErrInvalid)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	actor := strings.TrimSpace(in.Actor)
	if actor == "" {
		actor = s.actor
	}
	now := s.now().UTC()
	rev := &Review{
		ID:         NewID(now),
		CreatedAt:  now,
		UpdatedAt:  now,
		Revision:   1,
		Actor:      actor,
		RunID:      in.RunID,
		ImportID:   in.ImportID,
		Symbol:     ev.Symbol,
		Title:      title,
		Hypothesis: hypothesis,
		Lesson:     lesson,
		Tags:       tags,
		Evidence:   ev,
	}
	if err := s.write(rev); err != nil {
		return nil, err
	}
	return rev, nil
}

// Update replaces the editable notes of a review, bumps the revision, and
// leaves the frozen evidence untouched. An empty title falls back to the
// default "<SYMBOL> execution review".
func (s *Store) Update(id string, in UpdateParams) (*Review, error) {
	if !idRe.MatchString(id) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rev, err := s.read(id)
	if err != nil {
		return nil, err
	}
	title, hypothesis, lesson, tags, err := normalizeNotes(rev.Symbol, in.Title, in.Hypothesis, in.Lesson, in.Tags)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	if now.Before(rev.UpdatedAt) {
		now = rev.UpdatedAt
	}
	rev.Title = title
	rev.Hypothesis = hypothesis
	rev.Lesson = lesson
	rev.Tags = tags
	rev.Revision++
	rev.UpdatedAt = now
	if err := s.write(rev); err != nil {
		return nil, err
	}
	return rev, nil
}

// Get returns a review by id after verifying the frozen evidence still matches
// its digest.
func (s *Store) Get(id string) (*Review, error) {
	if !idRe.MatchString(id) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rev, err := s.read(id)
	if err != nil {
		return nil, err
	}
	if !VerifyEvidence(rev) {
		return nil, fmt.Errorf("%w: review %s evidence failed its digest check", ErrStore, id)
	}
	return rev, nil
}

// List returns summaries of all reviews, newest first (CreatedAt desc, then
// ID desc).
func (s *Store) List() ([]Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dirEntries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []Summary{}, nil
		}
		return nil, fmt.Errorf("%w: list store: %v", ErrStore, err)
	}
	out := make([]Summary, 0, len(dirEntries))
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
			return nil, fmt.Errorf("%w: read %s: %v", ErrStore, id, err)
		}
		var rev Review
		if err := json.Unmarshal(data, &rev); err != nil {
			return nil, fmt.Errorf("%w: corrupt review %s: %v", ErrStore, id, err)
		}
		out = append(out, rev.summary())
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// Delete removes a review by id.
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

func (s *Store) read(id string) (*Review, error) {
	data, err := os.ReadFile(s.path(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %q", ErrNotFound, id)
		}
		return nil, fmt.Errorf("%w: read %s: %v", ErrStore, id, err)
	}
	var rev Review
	if err := json.Unmarshal(data, &rev); err != nil {
		return nil, fmt.Errorf("%w: corrupt review %s: %v", ErrStore, id, err)
	}
	return &rev, nil
}

func (s *Store) write(rev *Review) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("%w: create store dir: %v", ErrStore, err)
	}
	data, err := json.MarshalIndent(rev, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: encode: %v", ErrStore, err)
	}
	tmp, err := os.CreateTemp(s.dir, rev.ID+".*.tmp")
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
	if err := os.Rename(tmpName, s.path(rev.ID)); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("%w: install: %v", ErrStore, err)
	}
	return nil
}
