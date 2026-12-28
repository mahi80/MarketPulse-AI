// seed-demo populates a local MarketPulse bar store with a deterministic,
// clearly-labelled synthetic end-of-day dataset (see internal/synthdata).
//
// Usage:
//
//	go run ./cmd/seed-demo -data ./data -sessions 250 -end 2026-12-24
//
// The command prints a JSON summary; each seeded symbol carries provenance
// metadata (source synthetic-generator, licence CC0-1.0) in its sidecar file.
// With -tenant the bars are written under <data>/tenants/<tenant_id>/bars;
// when DATABASE_URL is set, -tenant is required so demo bars never land in the
// legacy unscoped root that account-backed deployments do not serve.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/synthdata"
)

func main() {
	dataDir := flag.String("data", defaultDataDir(), "data root containing the bars/ store (defaults to $DATA_DIR or ./data)")
	tenantFlag := flag.String("tenant", "", "workspace tenant ID (ten-YYYYMMDDTHHMMSSZ-xxxxxxxx) to target <data>/tenants/<id>/bars")
	sessions := flag.Int("sessions", synthdata.DefaultSessions, "number of EOD sessions per symbol")
	endRaw := flag.String("end", synthdata.DefaultEnd, "last session date on or before, YYYY-MM-DD in IST")
	csvDir := flag.String("csv", "", "optional directory to also write the generated input CSVs")
	flag.Parse()

	tenantID := strings.TrimSpace(*tenantFlag)
	if tenantID != "" && !accounts.ValidTenantID(tenantID) {
		fmt.Fprintln(os.Stderr, "seed-demo: -tenant must be a canonical workspace ID such as ten-20260101T000000Z-0123abcd")
		os.Exit(2)
	}
	if tenantID == "" && strings.TrimSpace(os.Getenv("DATABASE_URL")) != "" {
		fmt.Fprintln(os.Stderr, "seed-demo: -tenant is required when DATABASE_URL is configured (account-backed stores live under DATA_DIR/tenants/<tenant_id>)")
		os.Exit(2)
	}

	end, err := marketcal.ParseDate(*endRaw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "seed-demo: %v\n", err)
		os.Exit(2)
	}
	if *sessions < 1 || *sessions > synthdata.MaxSessions {
		fmt.Fprintf(os.Stderr, "seed-demo: -sessions must be between 1 and %d\n", synthdata.MaxSessions)
		os.Exit(2)
	}

	// Optionally export the exact CSVs that will be imported.
	var csvPaths map[string]string
	if *csvDir != "" {
		if err := os.MkdirAll(*csvDir, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "seed-demo: create csv dir: %v\n", err)
			os.Exit(1)
		}
		csvPaths = make(map[string]string)
		for _, spec := range synthdata.Specs() {
			bs, err := synthdata.Generate(spec, end, *sessions)
			if err != nil {
				fmt.Fprintf(os.Stderr, "seed-demo: %v\n", err)
				os.Exit(1)
			}
			p := filepath.Join(*csvDir, spec.Symbol+".csv")
			if err := os.WriteFile(p, synthdata.CSV(bs), 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "seed-demo: write %s: %v\n", p, err)
				os.Exit(1)
			}
			csvPaths[spec.Symbol] = p
		}
	}

	storeRoot := *dataDir
	if tenantID != "" {
		storeRoot = filepath.Join(*dataDir, "tenants", tenantID)
	}
	store := bars.New(filepath.Join(storeRoot, "bars"))
	sum, err := synthdata.Seed(store, end, *sessions)
	if err != nil {
		fmt.Fprintf(os.Stderr, "seed-demo: %v\n", err)
		os.Exit(1)
	}
	for i := range sum.Symbols {
		sum.Symbols[i].CSV = csvPaths[sum.Symbols[i].Symbol]
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(sum); err != nil {
		fmt.Fprintf(os.Stderr, "seed-demo: encode summary: %v\n", err)
		os.Exit(1)
	}
}

func defaultDataDir() string {
	if v := os.Getenv("DATA_DIR"); v != "" {
		return v
	}
	return "data"
}
