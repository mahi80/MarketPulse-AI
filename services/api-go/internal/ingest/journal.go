package ingest

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
)

// JournalState is the durable lifecycle of one ingestion transaction.
type JournalState string

const (
	JournalPrepared         JournalState = "PREPARED"
	JournalApplying         JournalState = "APPLYING"
	JournalCommitted        JournalState = "COMMITTED"
	JournalRollingBack      JournalState = "ROLLING_BACK"
	JournalRolledBack       JournalState = "ROLLED_BACK"
	JournalRecoveryRequired JournalState = "RECOVERY_REQUIRED"
)

// Journal is the write-ahead record for one delivery. It stores the pre-image
// snapshots of every touched symbol so recovery can restore bars without
// replaying or guessing partial writes.
type Journal struct {
	TxID      string          `json:"tx_id"`
	State     JournalState    `json:"state"`
	Actor     string          `json:"actor"`
	TenantID  string          `json:"tenant_id,omitempty"`
	UpdatedAt time.Time       `json:"updated_at"`
	Symbols   []bars.Snapshot `json:"symbols"`
	ReceiptID string          `json:"receipt_id,omitempty"`
	Error     string          `json:"error,omitempty"`
}

var txIDRe = regexp.MustCompile(`^tx-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)

func newTxID(now time.Time) (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate tx id: %w", err)
	}
	return "tx-" + now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b), nil
}

func (s *Service) journalDir() string {
	return filepath.Join(s.dataDir, "ingest-journal")
}

func (s *Service) journalPath(txID string) string {
	return filepath.Join(s.journalDir(), txID+".json")
}

// writeJournal atomically replaces one journal record (temp+fsync+rename) so a
// crash leaves either the previous state or the next complete state.
func (s *Service) writeJournal(j *Journal) error {
	if s.dataDir == "" || j == nil {
		return nil
	}
	if s.journalWriteHook != nil {
		if err := s.journalWriteHook(*j); err != nil {
			return err
		}
	}
	if !txIDRe.MatchString(j.TxID) {
		return fmt.Errorf("invalid tx id %q", j.TxID)
	}
	dir := s.journalDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(dir, "."+j.TxID+".json.*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := writeFullFile(tmp, raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.journalPath(j.TxID)); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func writeFullFile(f *os.File, b []byte) error {
	for len(b) > 0 {
		n, err := f.Write(b)
		if n > 0 {
			b = b[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("short write")
		}
	}
	return nil
}

func snapshotsEqual(a, b []bars.Snapshot) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Symbol != b[i].Symbol || a[i].HasCSV != b[i].HasCSV || a[i].HasMeta != b[i].HasMeta ||
			!bytes.Equal(a[i].CSV, b[i].CSV) || !bytes.Equal(a[i].Meta, b[i].Meta) {
			return false
		}
	}
	return true
}

func restoreAndVerify(tx *bars.Tx, snaps []bars.Snapshot) error {
	if err := tx.RestoreSnapshots(snaps); err != nil {
		return err
	}
	syms := make([]string, len(snaps))
	for i, sn := range snaps {
		syms[i] = sn.Symbol
	}
	got, err := tx.SnapshotSymbols(syms)
	if err != nil {
		return err
	}
	if !snapshotsEqual(got, snaps) {
		return errors.New("rollback verification failed: restored state differs from pre-image")
	}
	return nil
}

// Recover scans durable ingestion journals and rolls back any transaction that
// did not reach COMMITTED. It is idempotent: a journal already in ROLLED_BACK
// or COMMITTED is left alone, and a retried rollback restores identical bytes.
// Recovery failures leave the journal in RECOVERY_REQUIRED and return an error
// so startup fails closed for operator intervention.
func (s *Service) Recover() error {
	if s.dataDir == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := s.journalDir()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: read journal dir: %v", ErrStore, err)
	}
	var firstErr error
	for _, e := range entries {
		name := e.Name()
		if e.Type()&os.ModeSymlink != 0 {
			if firstErr == nil {
				firstErr = fmt.Errorf("%w: journal entry %q is a symlink", ErrStore, name)
			}
			continue
		}
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(dir, name)
		raw, err := os.ReadFile(path)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%w: read journal %s: %v", ErrStore, name, err)
			}
			continue
		}
		var j Journal
		if err := json.Unmarshal(raw, &j); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%w: corrupt journal %s: %v", ErrStore, name, err)
			}
			continue
		}
		if !txIDRe.MatchString(j.TxID) || j.TxID+".json" != name {
			if firstErr == nil {
				firstErr = fmt.Errorf("%w: journal %s has mismatched tx_id %q", ErrStore, name, j.TxID)
			}
			continue
		}
		switch j.State {
		case JournalCommitted, JournalRolledBack:
			continue
		case JournalPrepared, JournalApplying, JournalRollingBack, JournalRecoveryRequired:
		default:
			if firstErr == nil {
				firstErr = fmt.Errorf("%w: journal %s has unknown state %q", ErrStore, name, j.State)
			}
			continue
		}
		if err := s.recoverOne(&j); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func (s *Service) recoverOne(j *Journal) error {
	for _, sn := range j.Symbols {
		if !bars.ValidSymbol(sn.Symbol) {
			j.State = JournalRecoveryRequired
			j.Error = fmt.Sprintf("invalid snapshot symbol %q", sn.Symbol)
			j.UpdatedAt = time.Now().UTC()
			_ = s.writeJournal(j)
			return fmt.Errorf("%w: journal %s: %s", ErrStore, j.TxID, j.Error)
		}
	}
	j.State = JournalRollingBack
	j.UpdatedAt = time.Now().UTC()
	_ = s.writeJournal(j)

	err := s.store.WithTransaction(func(tx *bars.Tx) error {
		return restoreAndVerify(tx, j.Symbols)
	})
	if err == nil && j.ReceiptID != "" {
		rp := filepath.Join(s.receiptDir(), j.ReceiptID+".json")
		if rmErr := os.Remove(rp); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			err = fmt.Errorf("remove incomplete receipt: %w", rmErr)
		}
	}
	if err != nil {
		j.State = JournalRecoveryRequired
		j.Error = err.Error()
		j.UpdatedAt = time.Now().UTC()
		_ = s.writeJournal(j)
		return fmt.Errorf("%w: recovery of %s failed: %v", ErrStore, j.TxID, err)
	}
	j.State = JournalRolledBack
	j.Error = ""
	j.UpdatedAt = time.Now().UTC()
	if wErr := s.writeJournal(j); wErr != nil {
		return fmt.Errorf("%w: persist rolled-back journal %s: %v", ErrStore, j.TxID, wErr)
	}
	return nil
}
