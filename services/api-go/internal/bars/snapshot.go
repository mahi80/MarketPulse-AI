package bars

import (
	"fmt"
	"os"
	"path/filepath"
)

// Snapshot holds the raw CSV and metadata bytes of one symbol captured before a
// multi-symbol write, so callers can roll back a partially applied delivery.
type Snapshot struct {
	Symbol  string `json:"symbol"`
	CSV     []byte `json:"csv,omitempty"`
	Meta    []byte `json:"meta,omitempty"`
	HasCSV  bool   `json:"has_csv"`
	HasMeta bool   `json:"has_meta"`
}

// SnapshotSymbols reads the current raw CSV and metadata files for each symbol.
// Missing files are recorded as absent; any other read failure aborts.
func (s *Store) SnapshotSymbols(symbols []string) ([]Snapshot, error) {
	var out []Snapshot
	err := s.WithTransaction(func(tx *Tx) error {
		var err error
		out, err = tx.SnapshotSymbols(symbols)
		return err
	})
	return out, err
}

// SnapshotSymbols is SnapshotSymbols within a transaction.
func (tx *Tx) SnapshotSymbols(symbols []string) ([]Snapshot, error) {
	snaps := make([]Snapshot, 0, len(symbols))
	for _, sym := range symbols {
		if !ValidSymbol(sym) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidSymbol, sym)
		}
		sn := Snapshot{Symbol: sym}
		if b, err := os.ReadFile(tx.s.path(sym)); err == nil {
			sn.CSV, sn.HasCSV = b, true
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("bars: snapshot %s: %w", sym, err)
		}
		if b, err := os.ReadFile(tx.s.metaPath(sym)); err == nil {
			sn.Meta, sn.HasMeta = b, true
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("bars: snapshot metadata %s: %w", sym, err)
		}
		snaps = append(snaps, sn)
	}
	return snaps, nil
}

// RestoreSnapshots puts snapshotted files back atomically, removing files that
// did not exist before. It continues past individual failures and returns the
// first error encountered.
func (s *Store) RestoreSnapshots(snaps []Snapshot) error {
	return s.WithTransaction(func(tx *Tx) error { return tx.RestoreSnapshots(snaps) })
}

// RestoreSnapshots is RestoreSnapshots within a transaction.
func (tx *Tx) RestoreSnapshots(snaps []Snapshot) error {
	var firstErr error
	note := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, sn := range snaps {
		note(tx.restoreFileUnlocked(tx.s.path(sn.Symbol), sn.CSV, sn.HasCSV))
		note(tx.restoreFileUnlocked(tx.s.metaPath(sn.Symbol), sn.Meta, sn.HasMeta))
	}
	if firstErr != nil {
		return fmt.Errorf("bars: restore snapshot: %w", firstErr)
	}
	return nil
}

func (tx *Tx) restoreFileUnlocked(target string, data []byte, existed bool) error {
	if !existed {
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(tx.s.dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(tx.s.dir, filepath.Base(target)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() {
		if name != "" {
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tx.s.syncFile(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := tx.s.renameFile(name, target); err != nil {
		return err
	}
	name = ""
	return nil
}
