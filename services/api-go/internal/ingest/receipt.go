package ingest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var receiptIDRe = regexp.MustCompile(`^ing-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}(-[0-9]+)?$`)

// Receipt is the persisted record of one applied delivery: the normalized
// manifest, the full report and the content digest that names it. Receipts are
// immutable JSON files under <DATA_DIR>/ingestions/<receipt_id>.json.
type Receipt struct {
	ReceiptID  string   `json:"receipt_id"`
	IngestedAt string   `json:"ingested_at"`
	Actor      string   `json:"actor"`
	Manifest   Manifest `json:"manifest"`
	Report     Report   `json:"report"`
}

// ReceiptSummary is the compact listing form of a Receipt.
type ReceiptSummary struct {
	ReceiptID      string `json:"receipt_id"`
	IngestedAt     string `json:"ingested_at"`
	Actor          string `json:"actor,omitempty"`
	Source         string `json:"source"`
	Dataset        string `json:"dataset,omitempty"`
	Licence        string `json:"licence"`
	Entitlement    string `json:"entitlement"`
	AsOf           string `json:"as_of"`
	Exchange       string `json:"exchange"`
	CommodityClass string `json:"commodity_class,omitempty"`
	Format         string `json:"format"`
	Files          int    `json:"files"`
	Symbols        int    `json:"symbols"`
	RowsAccepted   int    `json:"rows_accepted"`
	Inserted       int    `json:"inserted"`
	Updated        int    `json:"updated"`
	Unchanged      int    `json:"unchanged"`
}

func (s *Service) receiptDir() string { return filepath.Join(s.dataDir, "ingestions") }

// maxReceiptSuffix bounds the -2, -3, ... suffix search for same-second
// identical deliveries (each collision is an existing receipt file).
const maxReceiptSuffix = 10000

// writeReceipt names the delivery from its normalized manifest and file bytes
// (ing-<UTC timestamp>-<8 hex digest>, with a -2, -3, ... suffix when the same
// content is applied again within the same second), stores it under
// ingestions/ and sets rep.ReceiptID. The receipt file is reserved with an
// exclusive create so concurrent writers can never overwrite each other. With
// no dataDir only the id is derived.
func (s *Service) writeReceipt(m Manifest, files map[string][]byte, rep *Report, actor string) (string, error) {
	now := s.now().UTC()
	enc, err := json.Marshal(m)
	if err != nil {
		return "", fmt.Errorf("%w: encode manifest: %v", ErrStore, err)
	}
	h := sha256.New()
	h.Write(enc)
	for _, f := range m.Files {
		h.Write([]byte{0})
		h.Write([]byte(f.Path))
		h.Write([]byte{0})
		h.Write(files[f.Path])
	}
	base := fmt.Sprintf("ing-%s-%s", now.Format("20060102T150405Z"), hex.EncodeToString(h.Sum(nil)[:4]))
	if s.dataDir == "" {
		rep.ReceiptID = base
		return base, nil
	}

	dir := s.receiptDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("%w: create receipt dir: %v", ErrStore, err)
	}
	for n := 1; n <= maxReceiptSuffix; n++ {
		id := base
		if n > 1 {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		rec := Receipt{
			ReceiptID:  id,
			IngestedAt: now.Format(time.RFC3339),
			Actor:      actor,
			Manifest:   m,
			Report:     *rep,
		}
		raw, err := json.MarshalIndent(rec, "", "  ")
		if err != nil {
			return "", fmt.Errorf("%w: encode receipt: %v", ErrStore, err)
		}
		raw = append(raw, '\n')

		target := filepath.Join(dir, id+".json")
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			if os.IsExist(err) {
				continue // another delivery holds this id; try the next suffix
			}
			return "", fmt.Errorf("%w: create receipt: %v", ErrStore, err)
		}
		if _, err := f.Write(raw); err != nil {
			_ = f.Close()
			_ = os.Remove(target)
			return "", fmt.Errorf("%w: write receipt: %v", ErrStore, err)
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(target)
			return "", fmt.Errorf("%w: close receipt: %v", ErrStore, err)
		}
		rep.ReceiptID = id
		return id, nil
	}
	return "", fmt.Errorf("%w: too many receipts for %s", ErrStore, base)
}

// Receipts lists stored receipts newest first.
func (s *Service) Receipts() ([]ReceiptSummary, error) {
	out := []ReceiptSummary{}
	if s.dataDir == "" {
		return out, nil
	}
	dir := s.receiptDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, fmt.Errorf("%w: list receipts: %v", ErrStore, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		rec, err := s.readReceipt(dir, id)
		if err != nil {
			return nil, err
		}
		out = append(out, ReceiptSummary{
			ReceiptID:      rec.ReceiptID,
			IngestedAt:     rec.IngestedAt,
			Actor:          rec.Actor,
			Source:         rec.Report.Source,
			Dataset:        rec.Report.Dataset,
			Licence:        rec.Report.Licence,
			Entitlement:    rec.Report.Entitlement,
			AsOf:           rec.Report.AsOf,
			Exchange:       rec.Report.Exchange,
			CommodityClass: rec.Report.CommodityClass,
			Format:         rec.Report.Format,
			Files:          rec.Report.Files,
			Symbols:        len(rec.Report.Symbols),
			RowsAccepted:   rec.Report.RowsAccepted,
			Inserted:       rec.Report.Inserted,
			Updated:        rec.Report.Updated,
			Unchanged:      rec.Report.Unchanged,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ReceiptID > out[j].ReceiptID })
	return out, nil
}

// Receipt returns one stored receipt by id.
func (s *Service) Receipt(id string) (Receipt, error) {
	if !receiptIDRe.MatchString(id) {
		return Receipt{}, fmt.Errorf("%w: invalid receipt id %q", ErrRequest, id)
	}
	if s.dataDir == "" {
		return Receipt{}, fmt.Errorf("%w: receipt %q", ErrNotFound, id)
	}
	return s.readReceipt(s.receiptDir(), id)
}

func (s *Service) readReceipt(dir, id string) (Receipt, error) {
	raw, err := os.ReadFile(filepath.Join(dir, id+".json"))
	if err != nil {
		if os.IsNotExist(err) {
			return Receipt{}, fmt.Errorf("%w: receipt %q", ErrNotFound, id)
		}
		return Receipt{}, fmt.Errorf("%w: read receipt %s: %v", ErrStore, id, err)
	}
	var rec Receipt
	if err := json.Unmarshal(raw, &rec); err != nil {
		return Receipt{}, fmt.Errorf("%w: corrupt receipt %s: %v", ErrStore, id, err)
	}
	if rec.ReceiptID == "" {
		rec.ReceiptID = id
	}
	return rec, nil
}
