// Package fills ingests broker tradebook CSV exports as a normalized execution
// ledger and reconciles the actual round-trip trades against a saved backtest
// run.
//
// A tradebook is a CSV with a header row. Column names are matched against
// common Indian broker exports (for example Zerodha's symbol, trade_type,
// quantity, price, trade_id, order_id, order_execution_time), so the same file
// can be uploaded without editing. Required columns: symbol, side, quantity,
// price and execution timestamp. Optional columns: trade id, order id and
// exchange.
//
// Optional charge columns carry actual broker charges per fill (brokerage,
// STT/CTT, exchange transaction, stamp duty, SEBI fee, GST and total charges).
// When a total charges column is present it is authoritative; otherwise the
// total is the sum of the component columns. An import with any charge values
// records charges_included and total_charges.
//
// Parsing is all-or-nothing: any invalid row rejects the whole file with its
// 1-based line number. Rows sharing a trade id are de-duplicated when
// identical and rejected when they conflict; rows without a trade id are never
// de-duplicated. Accepted fills are stored as an immutable JSON import under
// <DATA_DIR>/tradebooks/<import_id>.json.
package fills

import (
	"bufio"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/atomicfile"
)

var (
	ErrInvalid   = errors.New("fills: invalid tradebook")
	ErrNotFound  = errors.New("fills: not found")
	ErrStore     = errors.New("fills: store failure")
	ErrInvalidID = errors.New("fills: invalid import id")
)

var (
	importIDRe = regexp.MustCompile(`^tb-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}(?:-([2-9]|[1-9][0-9]+))?$`)
	// fillSymbolRe is looser than the bars symbol rule so real broker symbols
	// such as M&M-L are accepted, but still safe to appear in JSON and logs.
	fillSymbolRe = regexp.MustCompile(`^[A-Z0-9][A-Z0-9._&-]{0,47}$`)
)

var ist = time.FixedZone("IST", 5*3600+30*60)

// ChargeBreakdown is the actual broker/exchange charge detail for one fill.
// Components mirror the backtester's cost model so they can be compared line
// by line. Total is the broker's total charges figure when the export has one,
// otherwise the sum of the six components.
type ChargeBreakdown struct {
	Brokerage   float64 `json:"brokerage"`
	STT         float64 `json:"stt"`
	ExchangeTxn float64 `json:"exchange_txn"`
	StampDuty   float64 `json:"stamp_duty"`
	SEBIFee     float64 `json:"sebi_fee"`
	GST         float64 `json:"gst"`
	Total       float64 `json:"total"`
}

// Fill is one normalized executed trade from a broker tradebook.
type Fill struct {
	Ts       int64            `json:"ts"`
	Symbol   string           `json:"symbol"`
	Side     string           `json:"side"` // buy | sell
	Qty      float64          `json:"qty"`
	Price    float64          `json:"price"`
	OrderID  string           `json:"order_id,omitempty"`
	TradeID  string           `json:"trade_id,omitempty"`
	Exchange string           `json:"exchange,omitempty"`
	Charges  *ChargeBreakdown `json:"charges,omitempty"`
}

// Import is one stored tradebook import with its normalized fills.
type Import struct {
	ImportID        string   `json:"import_id"`
	ImportedAt      string   `json:"imported_at"`
	Actor           string   `json:"actor,omitempty"`
	Source          string   `json:"source,omitempty"`
	FileName        string   `json:"file_name,omitempty"`
	Rows            int      `json:"rows"`
	Accepted        int      `json:"accepted"`
	Duplicates      int      `json:"duplicates"`
	FirstTs         int64    `json:"first_ts"`
	LastTs          int64    `json:"last_ts"`
	Symbols         []string `json:"symbols"`
	ChargesIncluded bool     `json:"charges_included"`
	TotalCharges    float64  `json:"total_charges"`
	Fills           []Fill   `json:"fills"`
}

// ImportSummary is the list-view projection of an Import (no fills).
type ImportSummary struct {
	ImportID        string   `json:"import_id"`
	ImportedAt      string   `json:"imported_at"`
	Actor           string   `json:"actor,omitempty"`
	Source          string   `json:"source,omitempty"`
	FileName        string   `json:"file_name,omitempty"`
	Rows            int      `json:"rows"`
	Accepted        int      `json:"accepted"`
	Duplicates      int      `json:"duplicates"`
	FirstTs         int64    `json:"first_ts"`
	LastTs          int64    `json:"last_ts"`
	Symbols         []string `json:"symbols"`
	ChargesIncluded bool     `json:"charges_included"`
	TotalCharges    float64  `json:"total_charges"`
}

func (imp Import) summary() ImportSummary {
	return ImportSummary{
		ImportID:        imp.ImportID,
		ImportedAt:      imp.ImportedAt,
		Actor:           imp.Actor,
		Source:          imp.Source,
		FileName:        imp.FileName,
		Rows:            imp.Rows,
		Accepted:        imp.Accepted,
		Duplicates:      imp.Duplicates,
		FirstTs:         imp.FirstTs,
		LastTs:          imp.LastTs,
		Symbols:         imp.Symbols,
		ChargesIncluded: imp.ChargesIncluded,
		TotalCharges:    imp.TotalCharges,
	}
}

// Column categories and their header aliases.
const (
	colSymbol = iota
	colSide
	colQty
	colPrice
	colTime
	colOrderID
	colTradeID
	colExchange
	colBrokerage
	colSTT
	colExchTxn
	colStamp
	colSEBI
	colGST
	colTotalCharges
	numCols
)

const maxTradebookRows = 200_000

var colNames = [numCols]string{
	"symbol", "side", "quantity", "price", "timestamp", "order_id", "trade_id", "exchange",
	"brokerage", "stt", "exchange_txn", "stamp_duty", "sebi_fee", "gst", "total_charges",
}

var columnAliases = [numCols][]string{
	colSymbol:       {"symbol", "tradingsymbol", "trading_symbol", "instrument", "scrip", "scripsymbol", "scrip_symbol"},
	colSide:         {"side", "trade_type", "transaction_type", "type", "buy_sell", "buy/sell", "direction"},
	colQty:          {"qty", "quantity", "trade_qty", "filled_quantity", "fill_qty", "order_qty", "size"},
	colPrice:        {"price", "trade_price", "fill_price", "avg_price", "average_price", "executed_price", "execution_price"},
	colTime:         {"timestamp", "executed_at", "execution_time", "order_execution_time", "trade_time", "fill_time", "datetime", "date_time", "trade_date", "date", "time"},
	colOrderID:      {"order_id", "orderid", "order_no", "order_ref", "order_reference"},
	colTradeID:      {"trade_id", "tradeid", "exchange_trade_id", "fill_id", "execution_id"},
	colExchange:     {"exchange", "exch"},
	colBrokerage:    {"brokerage", "brok", "brokerage_charge", "brokerage_charges", "brokerage_amount"},
	colSTT:          {"stt", "ctt", "stt_ctt", "stt_charge", "stt_charges", "stt_ctt_charge", "stt_ctt_charges", "stt/ctt", "stt/ctt_charges"},
	colExchTxn:      {"exchange_txn", "exchange_txn_charges", "exchange_charge", "exchange_charges", "exchange_transaction_charge", "exchange_transaction_charges", "txn_charges", "transaction_charges", "exch_txn_charges", "exch_charges"},
	colStamp:        {"stamp", "stamp_duty", "stamp_charges", "stamp_duty_charge", "stamp_duty_charges"},
	colSEBI:         {"sebi", "sebi_fee", "sebi_fees", "sebi_charge", "sebi_charges", "sebi_turnover_charge", "sebi_turnover_charges", "sebi_turnover_fees"},
	colGST:          {"gst", "igst", "gst_charge", "gst_charges", "gst_tax"},
	colTotalCharges: {"total_charges", "total_charge", "charges", "total_taxes_and_charges", "taxes_and_charges", "total_charges_and_taxes", "total_charge_and_taxes", "total_cost", "total_costs"},
}

func normHeader(raw string) string {
	s := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff")))
	s = strings.ReplaceAll(s, " ", "_")
	s = strings.ReplaceAll(s, "-", "_")
	return s
}

func aliasCategory(name string) int {
	for c := 0; c < numCols; c++ {
		for _, a := range columnAliases[c] {
			if name == a {
				return c
			}
		}
	}
	return -1
}

func parseHeader(rec []string) ([numCols]int, []string, error) {
	idx := [numCols]int{}
	for c := range idx {
		idx[c] = -1
	}
	headers := make([]string, len(rec))
	for i, raw := range rec {
		headers[i] = strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
		name := normHeader(raw)
		c := aliasCategory(name)
		if c < 0 {
			continue
		}
		if idx[c] == -1 {
			idx[c] = i
			continue
		}
		if c == colTime {
			return idx, headers, fmt.Errorf("%w: header has multiple timestamp columns (%q, %q); keep one combined timestamp column", ErrInvalid, headers[idx[c]], headers[i])
		}
	}
	required := []int{colSymbol, colSide, colQty, colPrice, colTime}
	var missing []string
	for _, c := range required {
		if idx[c] == -1 {
			missing = append(missing, colNames[c])
		}
	}
	if len(missing) > 0 {
		return idx, headers, fmt.Errorf("%w: header is missing required column(s): %s", ErrInvalid, strings.Join(missing, ", "))
	}
	return idx, headers, nil
}

// parseTradebook parses a broker tradebook CSV. It returns the accepted fills
// in file order, the number of data rows read and the number of duplicate
// trade-id rows dropped.
func parseTradebook(r io.Reader) ([]Fill, int, int, error) {
	cr := csv.NewReader(bufio.NewReader(r))
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true

	var (
		idx     [numCols]int
		headers []string
		fills   []Fill
		rows    int
		dupes   int
		line    int
		byTrade = map[string]Fill{}
		haveHdr bool
	)

	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, rows, 0, fmt.Errorf("%w: csv: %v", ErrInvalid, err)
		}
		line++
		if len(rec) == 0 || (len(rec) == 1 && strings.TrimSpace(rec[0]) == "") {
			continue
		}
		if !haveHdr {
			idx, headers, err = parseHeader(rec)
			if err != nil {
				return nil, 0, 0, err
			}
			haveHdr = true
			continue
		}
		rows++
		if rows > maxTradebookRows {
			return nil, rows, 0, fmt.Errorf("%w: tradebook has more than %d rows", ErrInvalid, maxTradebookRows)
		}
		f, err := parseFillRow(rec, idx, headers)
		if err != nil {
			return nil, rows, 0, fmt.Errorf("%w: row %d: %v", ErrInvalid, line, err)
		}
		if f.TradeID != "" {
			if prev, dup := byTrade[f.TradeID]; dup {
				if !reflect.DeepEqual(prev, f) {
					return nil, rows, 0, fmt.Errorf("%w: row %d: trade_id %q repeats with conflicting values", ErrInvalid, line, f.TradeID)
				}
				dupes++
				continue
			}
			byTrade[f.TradeID] = f
		}
		fills = append(fills, f)
	}

	if !haveHdr {
		return nil, 0, 0, fmt.Errorf("%w: file is empty", ErrInvalid)
	}
	if len(fills) == 0 {
		return nil, rows, dupes, fmt.Errorf("%w: no fills found", ErrInvalid)
	}
	return fills, rows, dupes, nil
}

func parseFillRow(rec []string, idx [numCols]int, headers []string) (Fill, error) {
	get := func(c int) (string, error) {
		i := idx[c]
		if i < 0 {
			return "", nil
		}
		if i >= len(rec) {
			return "", fmt.Errorf("missing column %q", headers[i])
		}
		return strings.TrimSpace(rec[i]), nil
	}

	symRaw, err := get(colSymbol)
	if err != nil {
		return Fill{}, err
	}
	symbol := strings.ToUpper(strings.TrimSpace(symRaw))
	if !fillSymbolRe.MatchString(symbol) {
		return Fill{}, fmt.Errorf("invalid symbol %q", symRaw)
	}

	sideRaw, err := get(colSide)
	if err != nil {
		return Fill{}, err
	}
	var side string
	switch strings.ToLower(strings.TrimSpace(sideRaw)) {
	case "buy", "b", "long":
		side = "buy"
	case "sell", "s", "short":
		side = "sell"
	default:
		return Fill{}, fmt.Errorf("invalid side %q (want buy or sell)", sideRaw)
	}

	qtyRaw, err := get(colQty)
	if err != nil {
		return Fill{}, err
	}
	qty, err := parsePositive(qtyRaw, "quantity")
	if err != nil {
		return Fill{}, err
	}

	priceRaw, err := get(colPrice)
	if err != nil {
		return Fill{}, err
	}
	price, err := parsePositive(priceRaw, "price")
	if err != nil {
		return Fill{}, err
	}

	tsRaw, err := get(colTime)
	if err != nil {
		return Fill{}, err
	}
	ts, err := parseFillTs(tsRaw)
	if err != nil {
		return Fill{}, err
	}

	orderID, err := get(colOrderID)
	if err != nil {
		return Fill{}, err
	}
	tradeID, err := get(colTradeID)
	if err != nil {
		return Fill{}, err
	}
	exch, err := get(colExchange)
	if err != nil {
		return Fill{}, err
	}
	if len(orderID) > 128 || len(tradeID) > 128 || len(exch) > 32 {
		return Fill{}, fmt.Errorf("order_id, trade_id or exchange is too long")
	}
	charges, err := parseChargesRow(rec, idx)
	if err != nil {
		return Fill{}, err
	}
	return Fill{
		Ts:       ts,
		Symbol:   symbol,
		Side:     side,
		Qty:      qty,
		Price:    price,
		OrderID:  orderID,
		TradeID:  tradeID,
		Exchange: strings.ToUpper(exch),
		Charges:  charges,
	}, nil
}

// parseChargesRow parses the optional charge columns of one row. It returns
// nil when the header has no charge columns or every charge cell in the row is
// blank. A total charges column, when present and filled, is authoritative;
// otherwise the total is the sum of the component columns.
func parseChargesRow(rec []string, idx [numCols]int) (*ChargeBreakdown, error) {
	present := false
	for _, c := range []int{colBrokerage, colSTT, colExchTxn, colStamp, colSEBI, colGST, colTotalCharges} {
		if idx[c] >= 0 {
			present = true
			break
		}
	}
	if !present {
		return nil, nil
	}

	cell := func(c int) string {
		i := idx[c]
		if i < 0 || i >= len(rec) {
			return ""
		}
		s := strings.TrimSpace(rec[i])
		switch strings.ToLower(s) {
		case "", "-", "na", "n/a":
			return ""
		}
		return s
	}

	var b ChargeBreakdown
	any := false
	components := []struct {
		col  int
		name string
		dst  *float64
	}{
		{colBrokerage, "brokerage", &b.Brokerage},
		{colSTT, "stt", &b.STT},
		{colExchTxn, "exchange txn", &b.ExchangeTxn},
		{colStamp, "stamp duty", &b.StampDuty},
		{colSEBI, "sebi fee", &b.SEBIFee},
		{colGST, "gst", &b.GST},
	}
	for _, c := range components {
		raw := cell(c.col)
		if raw == "" {
			continue
		}
		v, err := parseNonNegative(raw, c.name)
		if err != nil {
			return nil, err
		}
		*c.dst = v
		any = true
	}
	if raw := cell(colTotalCharges); raw != "" {
		v, err := parseNonNegative(raw, "total charges")
		if err != nil {
			return nil, err
		}
		b.Total = v
		any = true
	} else {
		b.Total = b.Brokerage + b.STT + b.ExchangeTxn + b.StampDuty + b.SEBIFee + b.GST
	}
	if !any {
		return nil, nil
	}
	return &b, nil
}

func parseNonNegative(raw, field string) (float64, error) {
	s := strings.TrimSpace(raw)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, fmt.Errorf("invalid %s %q (must be a non-negative number)", field, raw)
	}
	return v, nil
}

func parsePositive(raw, field string) (float64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("%s is empty", field)
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0, fmt.Errorf("invalid %s %q (must be a positive number)", field, raw)
	}
	return v, nil
}

// parseFillTs accepts epoch seconds/milliseconds/microseconds, RFC3339, and
// naive timestamps interpreted as IST: "YYYY-MM-DD[ HH:MM[:SS]]",
// "YYYY-MM-DDTHH:MM[:SS]" and "DD-MM-YYYY[ HH:MM[:SS]]".
func parseFillTs(raw string) (int64, error) {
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
		"02-01-2006 15:04:05",
		"02-01-2006 15:04",
		"02-01-2006",
	} {
		if t, err := time.ParseInLocation(layout, s, ist); err == nil {
			return t.Unix(), nil
		}
	}
	return 0, fmt.Errorf("unparseable timestamp %q", raw)
}

// Service stores tradebook imports under a directory.
type Service struct {
	dir   string
	Actor string
	now   func() time.Time
}

// New returns a Service rooted at dir.
func New(dir, actor string) *Service {
	return &Service{dir: dir, Actor: actor, now: time.Now}
}

// maxImportSuffix bounds the -2, -3, ... suffix search for same-second
// identical deliveries.
const maxImportSuffix = 1000

// ImportCSV parses a tradebook CSV, stores the normalized import and returns
// it. source and fileName are optional provenance labels.
func (s *Service) ImportCSV(r io.Reader, source, fileName string) (Import, error) {
	return s.importCSV(r, source, fileName, s.Actor)
}

// ImportCSVWithActor is ImportCSV with an explicit actor recorded on the
// stored import. An empty actor falls back to the service default.
func (s *Service) ImportCSVWithActor(r io.Reader, source, fileName, actor string) (Import, error) {
	return s.importCSV(r, source, fileName, actor)
}

func (s *Service) importCSV(r io.Reader, source, fileName, actor string) (Import, error) {
	fills, rows, dupes, err := parseTradebook(r)
	if err != nil {
		return Import{}, err
	}
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = s.Actor
	}
	source = strings.TrimSpace(source)
	fileName = strings.TrimSpace(fileName)
	if len(source) > 120 {
		source = source[:120]
	}
	if len(fileName) > 255 {
		fileName = fileName[:255]
	}

	symSet := map[string]bool{}
	firstTs, lastTs := fills[0].Ts, fills[0].Ts
	var totalCharges float64
	chargesIncluded := false
	for _, f := range fills {
		symSet[f.Symbol] = true
		if f.Ts < firstTs {
			firstTs = f.Ts
		}
		if f.Ts > lastTs {
			lastTs = f.Ts
		}
		if f.Charges != nil {
			chargesIncluded = true
			totalCharges += f.Charges.Total
		}
	}
	symbols := make([]string, 0, len(symSet))
	for sym := range symSet {
		symbols = append(symbols, sym)
	}
	sort.Strings(symbols)

	now := s.now().UTC()
	enc, err := json.Marshal(fills)
	if err != nil {
		return Import{}, fmt.Errorf("%w: encode fills: %v", ErrStore, err)
	}
	h := sha256.New()
	h.Write(enc)
	h.Write([]byte{0})
	h.Write([]byte(source))
	base := fmt.Sprintf("tb-%s-%s", now.Format("20060102T150405Z"), hex.EncodeToString(h.Sum(nil)[:4]))

	imp := Import{
		ImportID:        base,
		ImportedAt:      now.Format(time.RFC3339),
		Actor:           actor,
		Source:          source,
		FileName:        fileName,
		Rows:            rows,
		Accepted:        len(fills),
		Duplicates:      dupes,
		FirstTs:         firstTs,
		LastTs:          lastTs,
		Symbols:         symbols,
		ChargesIncluded: chargesIncluded,
		TotalCharges:    totalCharges,
		Fills:           fills,
	}
	if s.dir == "" {
		return imp, nil
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return Import{}, fmt.Errorf("%w: create tradebook dir: %v", ErrStore, err)
	}
	for n := 1; n <= maxImportSuffix; n++ {
		id := base
		if n > 1 {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		imp.ImportID = id
		raw, err := json.MarshalIndent(imp, "", "  ")
		if err != nil {
			return Import{}, fmt.Errorf("%w: encode import: %v", ErrStore, err)
		}
		raw = append(raw, '\n')
		target := filepath.Join(s.dir, id+".json")
		created, err := atomicfile.WriteExclusive(target, raw)
		if err != nil {
			return Import{}, fmt.Errorf("%w: write import: %v", ErrStore, err)
		}
		if !created {
			continue
		}
		return imp, nil
	}
	return Import{}, fmt.Errorf("%w: too many imports for %s", ErrStore, base)
}

// parseImportID validates canonical import id syntax: base id with an
// optional collision suffix 2..maxImportSuffix (no leading zero, suffix 1 is
// not canonical, overflow and out-of-range suffixes are rejected).
func parseImportID(id string) (string, int, error) {
	if !importIDRe.MatchString(id) {
		return "", 0, fmt.Errorf("invalid import id %q", id)
	}
	parts := strings.Split(id, "-")
	base := strings.Join(parts[:3], "-")
	suffix := 1
	if len(parts) == 4 {
		raw := parts[3]
		if len(raw) > 9 {
			return "", 0, errors.New("import id suffix out of range")
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 2 || n > maxImportSuffix {
			return "", 0, errors.New("import id suffix out of range")
		}
		suffix = n
	}
	if _, err := time.Parse("20060102T150405Z", parts[1]); err != nil {
		return "", 0, errors.New("import id timestamp is invalid")
	}
	return base, suffix, nil
}

func validImportID(id string) bool {
	_, _, err := parseImportID(id)
	return err == nil
}

// Imports lists stored tradebook imports newest first. Every canonical .json
// import is validated; invalid filenames, symlinks and corrupt/partial files
// fail the listing explicitly instead of being skipped or mis-summarized.
func (s *Service) Imports() ([]ImportSummary, error) {
	out := []ImportSummary{}
	if s.dir == "" {
		return out, nil
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, fmt.Errorf("%w: list imports: %v", ErrStore, err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: corrupt import entry %q: symlink not allowed", ErrStore, name)
		}
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if _, _, err := parseImportID(id); err != nil {
			return nil, fmt.Errorf("%w: corrupt import %s: %v", ErrStore, name, err)
		}
		imp, err := s.read(id)
		if err != nil {
			return nil, err
		}
		out = append(out, imp.summary())
	}
	sort.Slice(out, func(i, j int) bool { return importNewer(out[i].ImportID, out[j].ImportID) })
	return out, nil
}

// importNewer orders ids newest first: tb-<timestamp>-<digest>[-<n>] compares
// timestamp and digest lexicographically and the collision suffix numerically.
// Invalid ids fall back to lexical ordering without being read as suffix zero.
func importNewer(a, b string) bool {
	ba, sa, ea := parseImportID(a)
	bb, sb, eb := parseImportID(b)
	if ea != nil || eb != nil {
		return a > b
	}
	if ba != bb {
		return ba > bb
	}
	return sa > sb
}

// Import returns one stored tradebook import by id.
func (s *Service) Import(id string) (Import, error) {
	if !validImportID(id) {
		return Import{}, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	if s.dir == "" {
		return Import{}, fmt.Errorf("%w: import %q", ErrNotFound, id)
	}
	return s.read(id)
}

func (s *Service) read(id string) (Import, error) {
	if !validImportID(id) {
		return Import{}, fmt.Errorf("%w: corrupt import %s: invalid id syntax", ErrStore, id)
	}
	path := filepath.Join(s.dir, id+".json")
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Import{}, fmt.Errorf("%w: import %q", ErrNotFound, id)
		}
		return Import{}, fmt.Errorf("%w: read import %s: %v", ErrStore, id, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return Import{}, fmt.Errorf("%w: corrupt import %s: not a regular file", ErrStore, id)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Import{}, fmt.Errorf("%w: import %q", ErrNotFound, id)
		}
		return Import{}, fmt.Errorf("%w: read import %s: %v", ErrStore, id, err)
	}
	var imp Import
	if err := json.Unmarshal(raw, &imp); err != nil {
		return Import{}, fmt.Errorf("%w: corrupt import %s: %v", ErrStore, id, err)
	}
	if imp.ImportID == "" {
		return Import{}, fmt.Errorf("%w: corrupt import %s: missing import_id", ErrStore, id)
	}
	if imp.ImportID != id {
		return Import{}, fmt.Errorf("%w: corrupt import %s: import_id %q does not match file name", ErrStore, id, imp.ImportID)
	}
	if imp.Symbols == nil {
		imp.Symbols = []string{}
	}
	if imp.Fills == nil {
		imp.Fills = []Fill{}
	}
	return imp, nil
}
