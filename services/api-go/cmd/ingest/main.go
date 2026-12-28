// ingest applies a licensed end-of-day dataset delivery (manifest + vendor
// files) to the local MarketPulse bar store.
//
// Usage:
//
//	go run ./cmd/ingest -manifest path/to/manifest.json [-dry-run]
//
// Files referenced by the manifest are read relative to the manifest's
// directory. The ingestion report is printed to stdout as JSON; bars land in
// $DATA_DIR/bars, receipts in $DATA_DIR/ingestions and audit events in
// $AUDIT_FILE (the same DATA_DIR / AUDIT_FILE the API uses). -dry-run validates
// and reports inserted/updated/unchanged counts without writing bars or a
// receipt. Validation is all-or-nothing: exit code 1 on any manifest, file or
// row error, exit code 2 on usage errors.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/ingest"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/quality"
)

func main() {
	cfg := config.Load()
	manifestPath := flag.String("manifest", "", "path to the delivery manifest.json (required)")
	dryRun := flag.Bool("dry-run", false, "validate and report without writing bars or a receipt")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: ingest -manifest manifest.json [-dry-run]")
		fmt.Fprintln(os.Stderr, "environment: DATA_DIR (default data), AUDIT_FILE (default audit.jsonl)")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *manifestPath == "" {
		fmt.Fprintln(os.Stderr, "ingest: -manifest is required")
		flag.Usage()
		os.Exit(2)
	}

	raw, err := os.ReadFile(*manifestPath)
	if err != nil {
		fail(err)
	}
	m, err := ingest.ParseManifest(raw)
	if err != nil {
		fail(err)
	}
	dir := filepath.Dir(*manifestPath)
	files := make(map[string][]byte, len(m.Files))
	for _, f := range m.Files {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f.Path)))
		if err != nil {
			fail(fmt.Errorf("file %q: %w", f.Path, err))
		}
		files[f.Path] = b
	}

	holidays, err := quality.LoadHolidays(filepath.Join(cfg.DataDir, "holidays.txt"))
	if err != nil {
		fail(err)
	}
	var aud *audit.Logger
	if cfg.AuditFile != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.AuditFile), 0o755); err != nil {
			fail(fmt.Errorf("create audit dir: %w", err))
		}
		af, err := os.OpenFile(cfg.AuditFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			fail(fmt.Errorf("open audit file: %w", err))
		}
		defer af.Close()
		aud = audit.New(af)
	}

	svc := ingest.New(bars.New(filepath.Join(cfg.DataDir, "bars")), marketcal.New(holidays), aud, cfg.DataDir)
	svc.Actor = "cli"
	rep, err := svc.Run(ingest.Request{Manifest: raw, Files: files, DryRun: *dryRun})
	if err != nil {
		fail(err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "ingest: %v\n", err)
	os.Exit(1)
}
