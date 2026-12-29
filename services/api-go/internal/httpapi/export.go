package httpapi

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/runs"
)

// istZone is a fixed +05:30 offset. India has no DST, so this avoids any
// dependency on system tzdata being present.
var istZone = time.FixedZone("IST", 5*60*60+30*60)

func istString(epochSeconds int64) string {
	return time.Unix(epochSeconds, 0).In(istZone).Format("2006-01-02 15:04:05")
}

func csvFloat(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// handleBacktestExport downloads a persisted run as an attachment:
//
//	format=json   (default) full run: strategy, config and report
//	format=csv    trade log (IST timestamps, exact P&L/cost columns)
//	format=equity equity curve
func (s *Server) handleBacktestExport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "csv" && format != "equity" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": fmt.Sprintf("format: unknown %q (want json, csv or equity)", format),
		})
		return
	}

	run, err := s.runsFor(r).Get(id)
	if err != nil {
		switch {
		case errors.Is(err, runs.ErrInvalidID):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		case errors.Is(err, runs.ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]any{"error": fmt.Sprintf("run %q not found", id)})
		default:
			s.log.Error("run_get_failed", "id", id, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to load run"})
		}
		return
	}
	if run.Report == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "run has no report"})
		return
	}

	switch format {
	case "json":
		data, err := json.Marshal(run)
		if err != nil {
			s.log.Error("run_export_failed", "id", id, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "failed to encode run"})
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="marketpulse-run-%s.json"`, run.ID))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)

	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="marketpulse-run-%s-trades.csv"`, run.ID))
		w.WriteHeader(http.StatusOK)
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{
			"trade_no", "entry_ts", "entry_time_ist", "entry_price",
			"exit_ts", "exit_time_ist", "exit_price", "qty",
			"gross_pnl", "costs", "net_pnl",
		})
		for i, t := range run.Report.Trades {
			_ = cw.Write([]string{
				strconv.Itoa(i + 1),
				strconv.FormatInt(t.EntryTs, 10), istString(t.EntryTs), csvFloat(t.EntryPrice),
				strconv.FormatInt(t.ExitTs, 10), istString(t.ExitTs), csvFloat(t.ExitPrice),
				csvFloat(t.Qty), csvFloat(t.GrossPnl), csvFloat(t.Costs), csvFloat(t.NetPnl),
			})
		}
		cw.Flush()

	case "equity":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="marketpulse-run-%s-equity.csv"`, run.ID))
		w.WriteHeader(http.StatusOK)
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{"ts", "time_ist", "equity"})
		for _, pt := range run.Report.EquityCurve {
			ts := int64(pt[0])
			_ = cw.Write([]string{strconv.FormatInt(ts, 10), istString(ts), csvFloat(pt[1])})
		}
		cw.Flush()
	}
}
