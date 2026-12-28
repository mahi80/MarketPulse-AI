// fetch-bars pulls historical OHLCV bars from a real broker market-data API
// (DhanHQ v2 or Angel One SmartAPI) and merges them into the local
// MarketPulse bar store with explicit provenance.
//
// Usage:
//
//	go run ./cmd/fetch-bars -provider dhan -symbol RELIANCE -interval daily \
//	  -from 2026-01-01 -security-id 2885 -exchange-segment NSE_EQ -instrument EQUITY \
//	  -licence "DhanHQ Data API subscription" -entitlement "personal research"
//
// Credentials are read only from the environment (never flags or files):
//
//	DHAN_ACCESS_TOKEN
//	ANGEL_ONE_API_KEY, ANGEL_ONE_CLIENT_CODE, ANGEL_ONE_PIN, ANGEL_ONE_TOTP_SECRET
//	(optional bypass: ANGEL_ONE_JWT_TOKEN)
//
// Bars land in $DATA_DIR/bars (or $DATA_DIR/tenants/<tenant>/bars with -tenant),
// an audit event is appended to $AUDIT_FILE, and the import report is printed as
// JSON. -dry-run fetches and reports without writing. When DATABASE_URL is
// configured, -tenant is required so CLI writes never land in the legacy
// unscoped root that the API does not serve for account-backed deployments.
// Exit code 1 on failure, 2 on usage errors.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/accounts"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/config"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketdata"
)

func main() {
	cfg := config.Load()
	var (
		provider        = flag.String("provider", "", "market-data provider: dhan | angelone (required)")
		symbol          = flag.String("symbol", "", "target store symbol, e.g. RELIANCE (required)")
		interval        = flag.String("interval", "daily", "bar interval: daily, 1m, 3m, 5m, 10m, 15m, 25m, 30m, 60m")
		from            = flag.String("from", "", "inclusive start date YYYY-MM-DD (IST) (required)")
		to              = flag.String("to", "", "inclusive end date YYYY-MM-DD (IST), default today IST")
		dataset         = flag.String("dataset", "", "provenance dataset label, default <provider>-<interval>")
		licence         = flag.String("licence", "", "data licence / subscription terms (required provenance)")
		entitlement     = flag.String("entitlement", "", "data entitlement / permitted use (required provenance)")
		asOf            = flag.String("as-of", "", "source cut-off (RFC3339 or IST date), default fetch time UTC")
		tenantFlag      = flag.String("tenant", "", "workspace tenant ID (ten-YYYYMMDDTHHMMSSZ-xxxxxxxx) to target DATA_DIR/tenants/<id>")
		dryRun          = flag.Bool("dry-run", false, "fetch and report without writing bars or metadata")
		securityID      = flag.String("security-id", "", "Dhan: security id from the instrument master, e.g. 2885")
		exchangeSegment = flag.String("exchange-segment", "", "Dhan: NSE_EQ, NSE_FNO, NSE_COMM, BSE_EQ, BSE_FNO, MCX_COMM, IDX_I")
		instrument      = flag.String("instrument", "", "Dhan: EQUITY, FUTIDX, OPTSTK, OPTIDX, INDEX, FUTCOM, ...")
		expiryCode      = flag.Int("expiry-code", 0, "Dhan: expiry code for derivatives (0 = not applicable / near)")
		oi              = flag.Bool("oi", false, "Dhan: include open interest (derivatives)")
		exchange        = flag.String("exchange", "", "Angel One: NSE, NFO, BSE, BFO, CDS, MCX")
		symbolToken     = flag.String("symbol-token", "", "Angel One: instrument symbol token from the symbol master")
	)
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: fetch-bars -provider dhan|angelone -symbol SYMBOL -from YYYY-MM-DD [-to YYYY-MM-DD] [-interval daily] -licence TEXT -entitlement TEXT [-tenant ten-...] [-dry-run]")
		fmt.Fprintln(os.Stderr, "Dhan: -security-id -exchange-segment -instrument [-expiry-code N] [-oi] (env DHAN_ACCESS_TOKEN)")
		fmt.Fprintln(os.Stderr, "Angel One: -exchange -symbol-token (env ANGEL_ONE_API_KEY, ANGEL_ONE_CLIENT_CODE, ANGEL_ONE_PIN, ANGEL_ONE_TOTP_SECRET)")
		fmt.Fprintln(os.Stderr, "Other env: DATA_DIR (default data), AUDIT_FILE (default audit.jsonl)")
		flag.PrintDefaults()
	}
	flag.Parse()

	tenantID := strings.TrimSpace(*tenantFlag)
	if tenantID != "" && !accounts.ValidTenantID(tenantID) {
		usage("fetch-bars: -tenant must be a canonical workspace ID such as ten-20260101T000000Z-0123abcd")
	}
	if tenantID == "" && strings.TrimSpace(cfg.DatabaseURL) != "" {
		usage("fetch-bars: -tenant is required when DATABASE_URL is configured (account-backed stores live under DATA_DIR/tenants/<tenant_id>)")
	}

	if strings.TrimSpace(*provider) == "" {
		usage("fetch-bars: -provider is required")
	}
	if strings.TrimSpace(*symbol) == "" {
		usage("fetch-bars: -symbol is required")
	}
	if strings.TrimSpace(*from) == "" {
		usage("fetch-bars: -from is required")
	}
	if strings.TrimSpace(*licence) == "" || strings.TrimSpace(*entitlement) == "" {
		usage("fetch-bars: -licence and -entitlement are required")
	}
	iv, err := marketdata.ParseInterval(*interval)
	if err != nil {
		usage("fetch-bars: " + err.Error())
	}
	fromT, toT, err := marketdata.ParseDateRange(*from, *to, time.Now())
	if err != nil {
		usage("fetch-bars: " + err.Error())
	}

	q := marketdata.Query{
		Interval:        iv,
		From:            fromT,
		To:              toT,
		ExchangeSegment: strings.TrimSpace(*exchangeSegment),
		Instrument:      strings.TrimSpace(*instrument),
		SecurityID:      strings.TrimSpace(*securityID),
		ExpiryCode:      *expiryCode,
		OI:              *oi,
		Exchange:        strings.TrimSpace(*exchange),
		SymbolToken:     strings.TrimSpace(*symbolToken),
	}

	var prov marketdata.Provider
	switch strings.ToLower(strings.TrimSpace(*provider)) {
	case "dhan", "dhanhq":
		if q.SecurityID == "" || q.ExchangeSegment == "" || q.Instrument == "" {
			usage("fetch-bars: -security-id, -exchange-segment and -instrument are required for dhan")
		}
		d, err := marketdata.NewDhan(marketdata.DhanConfig{
			AccessToken: os.Getenv("DHAN_ACCESS_TOKEN"),
			BaseURL:     os.Getenv("DHAN_BASE_URL"),
		})
		if err != nil {
			fail(err)
		}
		prov = d
	case "angelone", "angel":
		if q.Exchange == "" || q.SymbolToken == "" {
			usage("fetch-bars: -exchange and -symbol-token are required for angelone")
		}
		a, err := marketdata.NewAngelOne(marketdata.AngelConfig{
			APIKey:     os.Getenv("ANGEL_ONE_API_KEY"),
			ClientCode: os.Getenv("ANGEL_ONE_CLIENT_CODE"),
			PIN:        os.Getenv("ANGEL_ONE_PIN"),
			TOTPSecret: os.Getenv("ANGEL_ONE_TOTP_SECRET"),
			JWTToken:   os.Getenv("ANGEL_ONE_JWT_TOKEN"),
			BaseURL:    os.Getenv("ANGEL_ONE_BASE_URL"),
		})
		if err != nil {
			fail(err)
		}
		prov = a
	default:
		usage(fmt.Sprintf("fetch-bars: unknown -provider %q (want dhan or angelone)", *provider))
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

	storeRoot := cfg.DataDir
	if tenantID != "" {
		storeRoot = filepath.Join(cfg.DataDir, "tenants", tenantID)
	}
	imp := &marketdata.Importer{Store: bars.New(filepath.Join(storeRoot, "bars"))}
	rep, err := imp.Import(context.Background(), prov, q, marketdata.ImportOptions{
		Symbol:      strings.TrimSpace(*symbol),
		Dataset:     strings.TrimSpace(*dataset),
		Licence:     *licence,
		Entitlement: *entitlement,
		AsOf:        strings.TrimSpace(*asOf),
		DryRun:      *dryRun,
	})
	if err != nil {
		fail(err)
	}
	if aud != nil {
		action := "bars_fetched"
		if *dryRun {
			action = "bars_fetch_planned"
		}
		detail, _ := json.Marshal(map[string]any{
			"provider":    rep.Provider,
			"source":      rep.Source,
			"interval":    rep.Interval,
			"rows":        rep.Rows,
			"inserted":    rep.Inserted,
			"updated":     rep.Updated,
			"unchanged":   rep.Unchanged,
			"total":       rep.Total,
			"licence":     rep.Meta.Licence,
			"entitlement": rep.Meta.Entitlement,
			"dry_run":     rep.DryRun,
		})
		if err := aud.Append(audit.Event{Actor: "cli", Action: action, Subject: rep.Symbol, Detail: string(detail), TenantID: tenantID}); err != nil {
			fail(fmt.Errorf("write audit event: %w", err))
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		fail(err)
	}
}

func usage(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	flag.Usage()
	os.Exit(2)
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "fetch-bars: %v\n", err)
	os.Exit(1)
}
