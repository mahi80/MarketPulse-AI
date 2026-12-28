package ingest

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
)

const (
	// MaxFileBytes caps one dataset file, MaxTotalBytes caps the summed size
	// of a delivery and MaxFiles caps the number of files in a manifest.
	MaxFileBytes  = 32 << 20
	MaxTotalBytes = 64 << 20
	MaxFiles      = 64
)

var (
	// ErrInvalidManifest reports a malformed manifest or manifest rule violation.
	ErrInvalidManifest = errors.New("ingest: invalid manifest")
	// ErrRequest reports a transport-level input problem (missing or oversized files).
	ErrRequest = errors.New("ingest: invalid request")
	// ErrValidation reports dataset rows that failed validation.
	ErrValidation = errors.New("ingest: dataset failed validation")
	// ErrStore reports a persistence failure after validation passed.
	ErrStore = errors.New("ingest: store failure")
	// ErrNotFound reports an unknown receipt id.
	ErrNotFound = errors.New("ingest: not found")
)

// Service runs dataset deliveries against a bar store. Run is serialized by an
// internal mutex so concurrent requests cannot interleave partial writes or
// rollbacks; use one Service per data directory.
type Service struct {
	store   *bars.Store
	cal     *marketcal.Calendar
	audit   *audit.Logger
	dataDir string
	now     func() time.Time
	mu      sync.Mutex

	// journalWriteHook is a test seam for failure injection into journal writes.
	journalWriteHook func(Journal) error
	// afterSymbolApplyHook is a test seam invoked after each symbol is applied
	// (and before the receipt is written); subprocess crash tests terminate here.
	afterSymbolApplyHook func(symbol string)

	// Actor is recorded on audit events and receipts ("api" or "cli").
	Actor string
}

// New builds an ingestion service over store and calendar. aud may be nil
// (no audit events); dataDir is the root used for receipt files under
// <dataDir>/ingestions (empty disables receipts).
func New(store *bars.Store, cal *marketcal.Calendar, aud *audit.Logger, dataDir string) *Service {
	if cal == nil {
		cal = marketcal.New(nil)
	}
	return &Service{store: store, cal: cal, audit: aud, dataDir: dataDir, now: time.Now, Actor: "api"}
}

// Request is one dataset delivery: the raw manifest JSON plus the referenced
// files keyed by upload name (exact manifest path or, as a fallback, basename).
type Request struct {
	Manifest []byte
	Files    map[string][]byte
	DryRun   bool
	// Actor overrides Service.Actor for the audit event and stored receipt when
	// non-empty (for example the authenticated API-key actor).
	Actor string
	// TenantID is the server-derived workspace identifier supplied by the HTTP
	// edge. It is never accepted from request bodies and may be empty for
	// static-key/CLI deliveries with no workspace binding.
	TenantID string
}

// SymbolReport is the per-symbol outcome of a delivery.
type SymbolReport struct {
	Symbol    string     `json:"symbol"`
	Rows      int        `json:"rows"`      // accepted delivery rows for this symbol
	Inserted  int        `json:"inserted"`  // new timestamps
	Updated   int        `json:"updated"`   // corrections: same timestamp, different OHLCV
	Unchanged int        `json:"unchanged"` // already stored with identical OHLCV
	Total     int        `json:"total"`     // bars stored for the symbol after merge
	FirstTs   int64      `json:"first_ts"`
	LastTs    int64      `json:"last_ts"`
	Meta      *bars.Meta `json:"meta,omitempty"` // set on apply only
}

// Report is the deterministic outcome of a delivery (also embedded in the
// receipt written on apply).
type Report struct {
	DryRun          bool           `json:"dry_run"`
	ReceiptID       string         `json:"receipt_id,omitempty"`
	Source          string         `json:"source"`
	Dataset         string         `json:"dataset,omitempty"`
	Licence         string         `json:"licence"`
	Entitlement     string         `json:"entitlement"`
	AsOf            string         `json:"as_of"`
	Exchange        string         `json:"exchange"`
	CommodityClass  string         `json:"commodity_class,omitempty"`
	Format          string         `json:"format"`
	SessionCloseIST string         `json:"session_close_ist,omitempty"` // EOD formats only
	Files           int            `json:"files"`
	RowsRead        int            `json:"rows_read"`
	RowsAccepted    int            `json:"rows_accepted"`
	RowsFiltered    int            `json:"rows_filtered"`
	RowsSkipped     int            `json:"rows_skipped"` // EOD rows without trade prices (blank or all zero)
	RowsDuplicate   int            `json:"rows_duplicate"`
	Inserted        int            `json:"inserted"`
	Updated         int            `json:"updated"`
	Unchanged       int            `json:"unchanged"`
	Symbols         []SymbolReport `json:"symbols"`
	Warnings        []string       `json:"warnings"`
}

// Run validates the whole delivery and, unless DryRun is set, merges it into
// the bar store and writes a receipt. Validation is all-or-nothing: no symbol
// is written if any manifest, file or row is invalid. If a store write or the
// receipt write fails after validation, every symbol already written is rolled
// back to its pre-delivery state before the error is returned.
func (s *Service) Run(req Request) (*Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = s.Actor
	}
	tenantID := strings.TrimSpace(req.TenantID)

	m, err := ParseManifest(req.Manifest)
	if err != nil {
		return nil, err
	}
	files, err := resolveFiles(m, req.Files)
	if err != nil {
		return nil, err
	}

	rep := &Report{
		DryRun:         req.DryRun,
		Source:         m.Source,
		Dataset:        m.Dataset,
		Licence:        m.Licence,
		Entitlement:    m.Entitlement,
		AsOf:           m.AsOf,
		Exchange:       m.Exchange,
		CommodityClass: m.CommodityClass,
		Format:         m.Format,
		Files:          len(m.Files),
		Symbols:        []SymbolReport{},
		Warnings:       []string{},
	}

	incoming := map[string][]engine.Bar{}
	if m.Format == FormatBarCSV {
		symPath := map[string]string{}
		for _, f := range m.Files {
			if prev, dup := symPath[f.Symbol]; dup {
				return nil, fmt.Errorf("%w: files %q and %q both map to symbol %q", ErrInvalidManifest, prev, f.Path, f.Symbol)
			}
			symPath[f.Symbol] = f.Path
			bs, rows, err := bars.ParseCSV(bytes.NewReader(files[f.Path]))
			if err != nil {
				return nil, fmt.Errorf("%w: %s: %v", ErrValidation, f.Path, err)
			}
			if err := checkUniqueTs(f.Path, bs); err != nil {
				return nil, err
			}
			incoming[f.Symbol] = bs
			rep.RowsRead += rows
			rep.RowsAccepted += rows
		}
	} else {
		cat := categoryFor(m.Exchange, m.CommodityClass)
		prof := &eodProfile{cal: s.cal, cat: cat, tsByDate: map[string]int64{}}
		rep.SessionCloseIST = marketcal.ProfileFor(cat).CloseIST
		cols := udiffCols
		if m.Format == FormatColumnMap {
			c := m.Columns
			cols = colSet{symbol: c.Symbol, date: c.Date, open: c.Open, high: c.High, low: c.Low, close: c.Close, volume: c.Volume}
		}
		type seenBar struct {
			bar  engine.Bar
			file string
			row  int
		}
		seen := map[string]map[int64]seenBar{}
		for _, f := range m.Files {
			rows, stats, err := parseEODFile(f.Path, files[f.Path], cols, &m, prof)
			if err != nil {
				return nil, err
			}
			rep.RowsRead += stats.read
			rep.RowsFiltered += stats.filtered
			rep.RowsSkipped += stats.skipped
			for _, r := range rows {
				byTs := seen[r.symbol]
				if byTs == nil {
					byTs = map[int64]seenBar{}
					seen[r.symbol] = byTs
				}
				if prev, dup := byTs[r.bar.Ts]; dup {
					if prev.bar != r.bar {
						return nil, fmt.Errorf("%w: %s: row %d: %s: duplicate bar for %s at %s differs from %s row %d",
							ErrValidation, f.Path, r.row, r.symbol, r.symbol, istStamp(r.bar.Ts), prev.file, prev.row)
					}
					rep.RowsDuplicate++
					continue
				}
				byTs[r.bar.Ts] = seenBar{bar: r.bar, file: f.Path, row: r.row}
				incoming[r.symbol] = append(incoming[r.symbol], r.bar)
				rep.RowsAccepted++
			}
		}
		if rep.RowsAccepted == 0 {
			return nil, fmt.Errorf("%w: delivery produced no bars (read=%d filtered=%d skipped=%d)",
				ErrValidation, rep.RowsRead, rep.RowsFiltered, rep.RowsSkipped)
		}
	}

	symbols := make([]string, 0, len(incoming))
	for sym := range incoming {
		symbols = append(symbols, sym)
	}
	sort.Strings(symbols)

	metaIn := bars.MetaInput{
		Source:      m.Source,
		Dataset:     m.Dataset,
		Licence:     m.Licence,
		Entitlement: m.Entitlement,
		AsOf:        m.AsOf,
	}
	if req.DryRun {
		// Hold the store transaction while planning too so the plan is measured
		// against one stable snapshot and direct bar imports cannot interleave.
		if err := s.store.WithTransaction(func(tx *bars.Tx) error {
			for _, sym := range symbols {
				rows := incoming[sym]
				sort.Slice(rows, func(i, j int) bool { return rows[i].Ts < rows[j].Ts })
				sr, err := planSymbol(tx, sym, rows)
				if err != nil {
					return err
				}
				rep.Inserted += sr.Inserted
				rep.Updated += sr.Updated
				rep.Unchanged += sr.Unchanged
				rep.Symbols = append(rep.Symbols, sr)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	} else {
		// Snapshot, durable journal, apply, receipt write, audit and any
		// rollback all run inside one store transaction, so a concurrent
		// direct import cannot interleave between snapshot and rollback.
		// The journal is persisted before any bar file is touched so startup
		// recovery can roll back an interrupted delivery idempotently.
		if err := s.store.WithTransaction(func(tx *bars.Tx) error {
			snaps, err := tx.SnapshotSymbols(symbols)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrStore, err)
			}
			var jr *Journal
			txID := ""
			if s.dataDir != "" {
				id, idErr := newTxID(s.now())
				if idErr != nil {
					return fmt.Errorf("%w: %v", ErrStore, idErr)
				}
				txID = id
				jr = &Journal{
					TxID: txID, State: JournalPrepared, Actor: actor, TenantID: tenantID,
					UpdatedAt: s.now().UTC(), Symbols: snaps,
				}
				if err := s.writeJournal(jr); err != nil {
					return fmt.Errorf("%w: journal prepared: %v", ErrStore, err)
				}
				jr.State = JournalApplying
				jr.UpdatedAt = s.now().UTC()
				if err := s.writeJournal(jr); err != nil {
					return fmt.Errorf("%w: journal applying: %v", ErrStore, err)
				}
			}

			rollback := func(cause error, receiptID string) error {
				if jr != nil {
					jr.State = JournalRollingBack
					jr.ReceiptID = receiptID
					jr.Error = cause.Error()
					jr.UpdatedAt = s.now().UTC()
					_ = s.writeJournal(jr)
				}
				if receiptID != "" && s.dataDir != "" {
					_ = os.Remove(filepath.Join(s.receiptDir(), receiptID+".json"))
				}
				if rbErr := restoreAndVerify(tx, snaps); rbErr != nil {
					if jr != nil {
						jr.State = JournalRecoveryRequired
						jr.Error = fmt.Sprintf("%v; rollback failed: %v", cause, rbErr)
						jr.UpdatedAt = s.now().UTC()
						_ = s.writeJournal(jr)
					}
					return fmt.Errorf("%w (rollback also failed: %v)", cause, rbErr)
				}
				if jr != nil {
					jr.State = JournalRolledBack
					jr.UpdatedAt = s.now().UTC()
					if jErr := s.writeJournal(jr); jErr != nil {
						return fmt.Errorf("%w (journal rolled-back update failed: %v)", cause, jErr)
					}
				}
				return cause
			}

			for _, sym := range symbols {
				rows := incoming[sym]
				sort.Slice(rows, func(i, j int) bool { return rows[i].Ts < rows[j].Ts })
				sr, err := applySymbol(tx, sym, rows, metaIn)
				if err != nil {
					return rollback(err, "")
				}
				rep.Inserted += sr.Inserted
				rep.Updated += sr.Updated
				rep.Unchanged += sr.Unchanged
				rep.Symbols = append(rep.Symbols, sr)
				if s.afterSymbolApplyHook != nil {
					s.afterSymbolApplyHook(sym)
				}
			}
			id, err := s.writeReceipt(m, files, rep, actor, tenantID)
			if err != nil {
				return rollback(err, rep.ReceiptID)
			}
			rep.ReceiptID = id
			if jr != nil {
				// Persist the receipt id while still APPLYING so crash recovery
				// removes this receipt if the delivery never reaches COMMITTED.
				jr.ReceiptID = id
				jr.UpdatedAt = s.now().UTC()
				if err := s.writeJournal(jr); err != nil {
					return rollback(fmt.Errorf("%w: journal receipt recorded: %v", ErrStore, err), id)
				}
			}
			if err := s.appendRunAudit(actor, tenantID, m, rep, txID, false); err != nil {
				return rollback(err, id)
			}
			if jr != nil {
				jr.State = JournalCommitted
				jr.UpdatedAt = s.now().UTC()
				if err := s.writeJournal(jr); err != nil {
					return rollback(fmt.Errorf("%w: journal committed: %v", ErrStore, err), id)
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if req.DryRun {
		if err := s.appendRunAudit(actor, tenantID, m, rep, "", true); err != nil {
			return nil, err
		}
	}
	return rep, nil
}

// appendRunAudit persists the required audit event for a delivery. A failure is
// returned so callers never report the sensitive ingestion as fully successful.
func (s *Service) appendRunAudit(actor, tenantID string, m Manifest, rep *Report, txID string, dryRun bool) error {
	if s.audit == nil {
		return nil
	}
	action := "dataset_ingested"
	if dryRun {
		action = "dataset_ingest_planned"
	}
	subject := rep.ReceiptID
	if subject == "" {
		subject = m.Source
	}
	if err := s.audit.Append(audit.Event{
		Actor:    actor,
		Action:   action,
		Subject:  subject,
		Detail:   fmt.Sprintf("source=%s format=%s exchange=%s files=%d symbols=%d rows=%d inserted=%d updated=%d unchanged=%d dry_run=%t tx_id=%s", m.Source, m.Format, m.Exchange, rep.Files, len(rep.Symbols), rep.RowsAccepted, rep.Inserted, rep.Updated, rep.Unchanged, dryRun, txID),
		TenantID: tenantID,
		Resource: "POST /api/v1/ingestions/run",
		TxID:     txID,
	}); err != nil {
		return fmt.Errorf("%w: audit append: %v", ErrStore, err)
	}
	return nil
}

func categoryFor(exchange, class string) marketcal.Category {
	if exchange == ExchangeMCX {
		if class == ClassAgri {
			return marketcal.CategoryMcxAgri
		}
		return marketcal.CategoryMcxNonAgri
	}
	return marketcal.CategoryEquity
}

// resolveFiles matches every manifest path to supplied bytes: exact path first,
// then a unique basename match (browsers strip directory prefixes on upload).
func resolveFiles(m Manifest, supplied map[string][]byte) (map[string][]byte, error) {
	if len(m.Files) > MaxFiles {
		return nil, fmt.Errorf("%w: too many files (max %d)", ErrInvalidManifest, MaxFiles)
	}
	resolved := make(map[string][]byte, len(m.Files))
	total := 0
	for _, f := range m.Files {
		data, ok := supplied[f.Path]
		if !ok {
			base := path.Base(f.Path)
			matches := 0
			for name := range supplied {
				if path.Base(strings.ReplaceAll(name, "\\", "/")) == base {
					matches++
					data = supplied[name]
				}
			}
			switch {
			case matches == 1:
			case matches > 1:
				return nil, fmt.Errorf("%w: file %q is ambiguous (multiple uploads share basename %q)", ErrRequest, f.Path, base)
			default:
				return nil, fmt.Errorf("%w: file %q was not provided", ErrRequest, f.Path)
			}
		}
		if len(data) > MaxFileBytes {
			return nil, fmt.Errorf("%w: file %q is too large (max %d bytes)", ErrRequest, f.Path, MaxFileBytes)
		}
		total += len(data)
		if total > MaxTotalBytes {
			return nil, fmt.Errorf("%w: delivery exceeds %d bytes", ErrRequest, MaxTotalBytes)
		}
		resolved[f.Path] = data
	}
	return resolved, nil
}

func checkUniqueTs(name string, bs []engine.Bar) error {
	seen := make(map[int64]bool, len(bs))
	for _, b := range bs {
		if seen[b.Ts] {
			return fmt.Errorf("%w: %s: duplicate timestamp %d", ErrValidation, name, b.Ts)
		}
		seen[b.Ts] = true
	}
	return nil
}

// planSymbol computes what applying rows to symbol would do without writing.
func planSymbol(tx *bars.Tx, symbol string, incoming []engine.Bar) (SymbolReport, error) {
	existing, err := tx.Load(symbol)
	if err != nil && !errors.Is(err, bars.ErrNotFound) {
		return SymbolReport{}, fmt.Errorf("%w: %v", ErrStore, err)
	}
	// Apply reads the provenance sidecar before writing; dry run must surface
	// a corrupt sidecar too instead of predicting a success that apply fails.
	if _, err := tx.Meta(symbol); err != nil && !errors.Is(err, bars.ErrNotFound) {
		return SymbolReport{}, fmt.Errorf("%w: %v", ErrStore, err)
	}
	byTs := make(map[int64]engine.Bar, len(existing))
	for _, b := range existing {
		byTs[b.Ts] = b
	}
	sr := SymbolReport{Symbol: symbol, Rows: len(incoming)}
	for _, b := range incoming {
		if prev, ok := byTs[b.Ts]; ok {
			if prev == b {
				sr.Unchanged++
			} else {
				sr.Updated++
			}
		} else {
			sr.Inserted++
		}
	}
	sr.Total = len(existing) + sr.Inserted

	have := false
	if len(existing) > 0 {
		sr.FirstTs, sr.LastTs, have = existing[0].Ts, existing[len(existing)-1].Ts, true
	}
	for _, b := range incoming {
		if !have || b.Ts < sr.FirstTs {
			sr.FirstTs = b.Ts
		}
		if !have || b.Ts > sr.LastTs {
			sr.LastTs = b.Ts
		}
		have = true
	}
	return sr, nil
}

// applySymbol writes rows through the bar store (canonical CSV + provenance
// metadata + fingerprint) and reports the store's merged counts.
func applySymbol(tx *bars.Tx, symbol string, incoming []engine.Bar, metaIn bars.MetaInput) (SymbolReport, error) {
	var buf bytes.Buffer
	buf.WriteString("ts,open,high,low,close,volume\n")
	for _, b := range incoming {
		fmt.Fprintf(&buf, "%d,%s,%s,%s,%s,%s\n", b.Ts, f64(b.Open), f64(b.High), f64(b.Low), f64(b.Close), f64(b.Volume))
	}
	res, err := tx.ImportCSVWithMeta(symbol, &buf, metaIn)
	if err != nil {
		if errors.Is(err, bars.ErrInvalidMeta) || errors.Is(err, bars.ErrInvalidSymbol) {
			return SymbolReport{}, fmt.Errorf("%w: %v", ErrInvalidManifest, err)
		}
		return SymbolReport{}, fmt.Errorf("%w: %v", ErrStore, err)
	}
	meta := res.Meta
	return SymbolReport{
		Symbol:    symbol,
		Rows:      len(incoming),
		Inserted:  res.Inserted,
		Updated:   res.Updated,
		Unchanged: len(incoming) - res.Inserted - res.Updated,
		Total:     res.Total,
		FirstTs:   res.FirstTs,
		LastTs:    res.LastTs,
		Meta:      &meta,
	}, nil
}

func f64(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func istStamp(ts int64) string {
	return time.Unix(ts, 0).In(bars.IST).Format("2006-01-02 15:04") + " IST"
}

type colSet struct {
	symbol, date, open, high, low, close, volume string
}

// udiffCols is the published NSE/BSE UDiFF common EOD bhavcopy header mapping.
// Verify against the actual vendor file; anything else goes through column-map.
var udiffCols = colSet{
	symbol: "TckrSymb",
	date:   "TradDt",
	open:   "OpnPric",
	high:   "HghPric",
	low:    "LwPric",
	close:  "ClsPric",
	volume: "TtlTradgVol",
}

type eodProfile struct {
	cal      *marketcal.Calendar
	cat      marketcal.Category
	tsByDate map[string]int64
}

// sessionTs returns the IST session-close epoch for date d, rejecting
// non-session dates (weekends and configured holidays).
func (p *eodProfile) sessionTs(d time.Time) (int64, error) {
	key := d.Format("2006-01-02")
	if ts, ok := p.tsByDate[key]; ok {
		return ts, nil
	}
	day := p.cal.StatusFor(p.cat, d)
	if !day.IsSession {
		return 0, fmt.Errorf("%s is not a trading session (%s)", key, day.Reason)
	}
	ts := marketcal.SessionClose(p.cat, d).Unix()
	p.tsByDate[key] = ts
	return ts, nil
}

type eodRow struct {
	symbol string
	bar    engine.Bar
	row    int
}

type eodStats struct {
	read, filtered, skipped int
}

func parseEODFile(name string, data []byte, cols colSet, m *Manifest, p *eodProfile) ([]eodRow, eodStats, error) {
	var stats eodStats
	cr := csv.NewReader(bytes.NewReader(data))
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true

	header, err := cr.Read()
	if err == io.EOF {
		return nil, stats, fmt.Errorf("%w: %s: file is empty", ErrValidation, name)
	}
	if err != nil {
		return nil, stats, fmt.Errorf("%w: %s: header: %v", ErrValidation, name, err)
	}
	idx := make(map[string]int, len(header))
	for i, raw := range header {
		h := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff")))
		if h == "" {
			continue
		}
		if _, dup := idx[h]; !dup {
			idx[h] = i
		}
	}
	lookup := func(col string) (int, bool) {
		i, ok := idx[strings.ToLower(strings.TrimSpace(col))]
		return i, ok
	}

	type mapped struct {
		field string
		col   string
		req   bool
	}
	fields := []mapped{
		{"symbol", cols.symbol, true},
		{"date", cols.date, true},
		{"open", cols.open, true},
		{"high", cols.high, true},
		{"low", cols.low, true},
		{"close", cols.close, true},
		{"volume", cols.volume, cols.volume != ""},
	}
	pos := map[string]int{}
	for _, f := range fields {
		if f.col == "" {
			pos[f.field] = -1
			continue
		}
		i, ok := lookup(f.col)
		if !ok {
			if f.req {
				return nil, stats, fmt.Errorf("%w: %s: header is missing required column %q", ErrValidation, name, f.col)
			}
			pos[f.field] = -1
			continue
		}
		pos[f.field] = i
	}

	type filterSet struct {
		idx     int
		allowed map[string]bool
	}
	filters := make([]filterSet, 0, len(m.Filters))
	for _, f := range m.Filters {
		i, ok := lookup(f.Column)
		if !ok {
			return nil, stats, fmt.Errorf("%w: %s: filter column %q is not in the header", ErrValidation, name, f.Column)
		}
		al := make(map[string]bool, len(f.Values))
		for _, v := range f.Values {
			al[strings.TrimSpace(v)] = true
		}
		filters = append(filters, filterSet{idx: i, allowed: al})
	}

	var out []eodRow
	rowNum := 1 // header is row 1
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, stats, fmt.Errorf("%w: %s: %v", ErrValidation, name, err)
		}
		rowNum++
		if len(rec) == 0 || (len(rec) == 1 && strings.TrimSpace(rec[0]) == "") {
			continue
		}
		stats.read++
		get := func(i int) string {
			if i < 0 || i >= len(rec) {
				return ""
			}
			return strings.TrimSpace(rec[i])
		}
		filtered := false
		for _, f := range filters {
			if !f.allowed[get(f.idx)] {
				filtered = true
				break
			}
		}
		if filtered {
			stats.filtered++
			continue
		}
		fail := func(format string, args ...any) error {
			return fmt.Errorf("%w: %s: row %d: %s", ErrValidation, name, rowNum, fmt.Sprintf(format, args...))
		}

		rawSym := get(pos["symbol"])
		sym := strings.ToUpper(rawSym)
		if mapped, ok := m.Remap[sym]; ok {
			sym = mapped
		}
		if !bars.ValidSymbol(sym) {
			return nil, stats, fail("invalid symbol %q (add a manifest.remap entry)", rawSym)
		}

		d, err := parseISTDate(get(pos["date"]))
		if err != nil {
			return nil, stats, fail("%s: %v", sym, err)
		}

		type optNum struct {
			v   float64
			set bool
		}
		parsePrice := func(field string) (optNum, error) {
			raw := get(pos[field])
			if raw == "" || raw == "-" {
				return optNum{}, nil
			}
			v, err := parseNumber(raw)
			if err != nil {
				return optNum{}, fmt.Errorf("%s: invalid number %q", field, raw)
			}
			return optNum{v: v, set: true}, nil
		}
		o, err := parsePrice("open")
		if err != nil {
			return nil, stats, fail("%s: %v", sym, err)
		}
		h, err := parsePrice("high")
		if err != nil {
			return nil, stats, fail("%s: %v", sym, err)
		}
		l, err := parsePrice("low")
		if err != nil {
			return nil, stats, fail("%s: %v", sym, err)
		}
		c, err := parsePrice("close")
		if err != nil {
			return nil, stats, fail("%s: %v", sym, err)
		}
		noneSet := !o.set && !h.set && !l.set && !c.set
		allZero := o.set && h.set && l.set && c.set && o.v == 0 && h.v == 0 && l.v == 0 && c.v == 0
		if noneSet || allZero {
			stats.skipped++ // no trade on the session: no usable OHLC
			continue
		}
		for _, f := range []struct {
			name string
			n    optNum
		}{{"open", o}, {"high", h}, {"low", l}, {"close", c}} {
			if !f.n.set {
				return nil, stats, fail("%s: %s is missing", sym, f.name)
			}
		}
		if o.v <= 0 || h.v <= 0 || l.v <= 0 || c.v <= 0 {
			return nil, stats, fail("%s: prices must be positive", sym)
		}
		if h.v < l.v || h.v < o.v || h.v < c.v || l.v > o.v || l.v > c.v {
			return nil, stats, fail("%s: inconsistent high/low (o=%v h=%v l=%v c=%v)", sym, o.v, h.v, l.v, c.v)
		}
		vol := 0.0
		if rawVol := get(pos["volume"]); rawVol != "" && rawVol != "-" {
			v, err := parseNumber(rawVol)
			if err != nil {
				return nil, stats, fail("%s: volume: invalid number %q", sym, rawVol)
			}
			if v < 0 {
				return nil, stats, fail("%s: volume must be >= 0", sym)
			}
			vol = v
		}
		ts, err := p.sessionTs(d)
		if err != nil {
			return nil, stats, fail("%s: %v", sym, err)
		}
		out = append(out, eodRow{
			symbol: sym,
			bar:    engine.Bar{Ts: ts, Open: o.v, High: h.v, Low: l.v, Close: c.v, Volume: vol},
			row:    rowNum,
		})
	}
	if stats.read == 0 {
		return nil, stats, fmt.Errorf("%w: %s: no data rows found", ErrValidation, name)
	}
	return out, stats, nil
}

var dateLayouts = []string{
	"2006-01-02",
	"02-01-2006",
	"02/01/2006",
	"02-Jan-2006",
	"2-Jan-2006",
	"20060102",
}

func parseISTDate(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, errors.New("date is missing")
	}
	for _, layout := range dateLayouts {
		if t, err := time.ParseInLocation(layout, s, bars.IST); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid date %q (want YYYY-MM-DD, DD-MM-YYYY, DD/MM/YYYY or DD-MMM-YYYY)", raw)
}

func parseNumber(raw string) (float64, error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errors.New("invalid number")
	}
	return v, nil
}
