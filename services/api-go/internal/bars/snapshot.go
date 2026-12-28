package bars

import (
	"fmt"
	"os"
	"path/filepath"
)

// Snapshot holds the raw CSV and metadata bytes of one symbol captured before a
// multi-symbol write, so callers can roll back a partially applied delivery.
type Snapshot struct {
	symbol  string
	csv     []byte
	meta    []byte
	hasCSV  bool
	hasMeta bool
}

// SnapshotSymbols reads the current raw CSV and metadata files for each symbol.
// Missing files are recorded as absent; any other read failure aborts.
func (s *Store) SnapshotSymbols(symbols []string) ([]Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snaps := make([]Snapshot, 0, len(symbols))
	for _, sym := range symbols {
		if !ValidSymbol(sym) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidSymbol, sym)
		}
		sn := Snapshot{symbol: sym}
		if b, err := os.ReadFile(s.path(sym)); err == nil {
			sn.csv, sn.hasCSV = b, true
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("bars: snapshot %s: %w", sym, err)
		}
		if b, err := os.ReadFile(s.metaPath(sym)); err == nil {
			sn.meta, sn.hasMeta = b, true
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
	s.mu.Lock()
	defer s.mu.Unlock()
	var firstErr error
	note := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, sn := range snaps {
		note(s.restoreFileUnlocked(s.path(sn.symbol), sn.csv, sn.hasCSV))
		note(s.restoreFileUnlocked(s.metaPath(sn.symbol), sn.meta, sn.hasMeta))
	}
	if firstErr != nil {
		return fmt.Errorf("bars: restore snapshot: %w", firstErr)
	}
	return nil
}

func (s *Store) restoreFileUnlocked(target string, data []byte, existed bool) error {
	if !existed {
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, filepath.Base(target)+".*.tmp")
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
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, target); err != nil {
		return err
	}
	name = ""
	return nil
}
