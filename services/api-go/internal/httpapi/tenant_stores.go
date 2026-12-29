package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/atomicfile"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/fills"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/ingest"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/instruments"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/journal"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/reviews"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/runs"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/watchlists"
)

const tenantsSubdir = "tenants"

var storeSubdirs = []string{
	"bars", "tradebooks", "ingestions", "ingest-journal", "instruments",
	"journal", "reviews", "watchlists", "runs",
}

// tenantStoreSet groups every file-backed research store rooted at one
// workspace directory (DATA_DIR/tenants/<tenant_id>) or, for the legacy
// single-user mode with no account database, at DATA_DIR itself.
type tenantStoreSet struct {
	tenantID    string
	root        string
	bars        *bars.Store
	ingest      *ingest.Service
	fills       *fills.Service
	runs        *runs.Store
	journal     *journal.Store
	reviews     *reviews.Store
	watchlists  *watchlists.Store
	instruments *instruments.Store
}

func buildStoreSet(root string, cal *marketcal.Calendar, aud *audit.Logger) *tenantStoreSet {
	barStore := bars.New(filepath.Join(root, "bars"))
	return &tenantStoreSet{
		root:        root,
		bars:        barStore,
		ingest:      ingest.New(barStore, cal, aud, root),
		fills:       fills.New(filepath.Join(root, "tradebooks"), "api"),
		runs:        runs.New(filepath.Join(root, "runs")),
		journal:     journal.New(filepath.Join(root, "journal")),
		reviews:     reviews.New(filepath.Join(root, "reviews"), "api"),
		watchlists:  watchlists.New(filepath.Join(root, "watchlists"), "api"),
		instruments: instruments.New(filepath.Join(root, "instruments")),
	}
}

func newTenantStoreSet(dataDir, tenantID string, cal *marketcal.Calendar, aud *audit.Logger) (*tenantStoreSet, error) {
	if !accounts.ValidTenantID(tenantID) {
		return nil, fmt.Errorf("invalid tenant identifier")
	}
	root := filepath.Join(dataDir, tenantsSubdir, tenantID)
	if info, err := os.Lstat(root); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil, fmt.Errorf("tenant data path is not a regular directory")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	set := buildStoreSet(root, cal, aud)
	set.tenantID = tenantID
	if err := set.ingest.Recover(); err != nil {
		return nil, err
	}
	return set, nil
}

func cleanupStoreTemps(root string, now time.Time, log *slog.Logger) {
	for _, sub := range storeSubdirs {
		if _, err := atomicfile.CleanupStaleTemps(filepath.Join(root, sub), 24*time.Hour, now); err != nil && log != nil {
			log.Warn("stale_temp_cleanup_failed", "dir", filepath.Join(root, sub), "err", err)
		}
	}
}

func cleanupTenantStoreTemps(dataDir string, now time.Time, log *slog.Logger) {
	dir := filepath.Join(dataDir, tenantsSubdir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) && log != nil {
			log.Warn("tenant_temp_cleanup_scan_failed", "dir", dir, "err", err)
		}
		return
	}
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 || !e.IsDir() || !accounts.ValidTenantID(e.Name()) {
			continue
		}
		cleanupStoreTemps(filepath.Join(dir, e.Name()), now, log)
	}
}

type tenantStoreContextKey struct{}
type resolvedTenantContextKey struct{}

func attachTenantScope(r *http.Request, tenantID string, set *tenantStoreSet) *http.Request {
	ctx := context.WithValue(r.Context(), tenantStoreContextKey{}, set)
	if tenantID != "" {
		ctx = context.WithValue(ctx, resolvedTenantContextKey{}, tenantID)
	}
	return r.WithContext(ctx)
}

func resolvedTenantIDFrom(r *http.Request) string {
	if r == nil {
		return ""
	}
	id, _ := r.Context().Value(resolvedTenantContextKey{}).(string)
	return id
}

func storeSetFrom(r *http.Request) *tenantStoreSet {
	if r == nil {
		return nil
	}
	set, _ := r.Context().Value(tenantStoreContextKey{}).(*tenantStoreSet)
	return set
}

// tenantStoreSet returns the cached per-tenant store bundle, creating it and
// running ingestion recovery on first use. Tenant IDs must come from a
// server-verified session, managed API key, or sole-workspace inventory row.
func (s *Server) tenantStoreSet(tenantID string) (*tenantStoreSet, error) {
	if !accounts.ValidTenantID(tenantID) {
		return nil, fmt.Errorf("invalid tenant identifier")
	}
	s.tenantScopesMu.Lock()
	defer s.tenantScopesMu.Unlock()
	if s.tenantScopes == nil {
		s.tenantScopes = map[string]*tenantStoreSet{}
	}
	if set, ok := s.tenantScopes[tenantID]; ok {
		return set, nil
	}
	set, err := newTenantStoreSet(s.dataDir, tenantID, s.calendar, s.audit)
	if err != nil {
		return nil, err
	}
	s.tenantScopes[tenantID] = set
	return set, nil
}

func (s *Server) recoverTenantStoreSets() error {
	dir := filepath.Join(s.dataDir, tenantsSubdir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 || !e.IsDir() || !accounts.ValidTenantID(e.Name()) {
			continue
		}
		if _, err := s.tenantStoreSet(e.Name()); err != nil {
			return fmt.Errorf("tenant %s: %w", e.Name(), err)
		}
	}
	return nil
}

func (s *Server) storeSetFor(r *http.Request) *tenantStoreSet {
	if set := storeSetFrom(r); set != nil {
		return set
	}
	return s.rootStores
}

func (s *Server) barsFor(r *http.Request) *bars.Store { return s.storeSetFor(r).bars }
func (s *Server) ingestFor(r *http.Request) *ingest.Service {
	return s.storeSetFor(r).ingest
}
func (s *Server) fillsFor(r *http.Request) *fills.Service {
	return s.storeSetFor(r).fills
}
func (s *Server) runsFor(r *http.Request) *runs.Store { return s.storeSetFor(r).runs }
func (s *Server) journalFor(r *http.Request) *journal.Store {
	return s.storeSetFor(r).journal
}
func (s *Server) reviewsFor(r *http.Request) *reviews.Store {
	return s.storeSetFor(r).reviews
}
func (s *Server) watchlistsFor(r *http.Request) *watchlists.Store {
	return s.storeSetFor(r).watchlists
}
func (s *Server) instrumentsFor(r *http.Request) *instruments.Store {
	return s.storeSetFor(r).instruments
}
