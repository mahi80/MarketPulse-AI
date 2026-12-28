// Package marketdata connects MarketPulse to paid broker data APIs for
// historical OHLCV bars (DhanHQ v2 and Angel One SmartAPI) and imports the
// result into the local bar store with explicit provenance.
//
// It is read-only: no provider adapter places orders, and no API credentials
// are ever written to the store, audit log or error messages. Credentials are
// supplied by the caller from the environment.
package marketdata

import (
	"fmt"
	"strings"
	"time"
)

// Interval is a supported bar interval.
type Interval string

const (
	IntervalDaily Interval = "daily"
	Interval1m    Interval = "1m"
	Interval3m    Interval = "3m"
	Interval5m    Interval = "5m"
	Interval10m   Interval = "10m"
	Interval15m   Interval = "15m"
	Interval25m   Interval = "25m"
	Interval30m   Interval = "30m"
	Interval60m   Interval = "60m"
)

// ParseInterval parses a user-facing interval label.
func ParseInterval(raw string) (Interval, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "", "1d", "day", "d", "daily":
		return IntervalDaily, nil
	case "1m", "1min", "one_minute":
		return Interval1m, nil
	case "3m", "3min", "three_minute":
		return Interval3m, nil
	case "5m", "5min", "five_minute":
		return Interval5m, nil
	case "10m", "10min", "ten_minute":
		return Interval10m, nil
	case "15m", "15min", "fifteen_minute":
		return Interval15m, nil
	case "25m", "25min", "twentyfive_minute":
		return Interval25m, nil
	case "30m", "30min", "thirty_minute":
		return Interval30m, nil
	case "60m", "60min", "1h", "hour", "one_hour":
		return Interval60m, nil
	}
	return "", fmt.Errorf("marketdata: unsupported interval %q (want daily, 1m, 3m, 5m, 10m, 15m, 25m, 30m, 60m)", raw)
}

// Intraday reports whether the interval is a minute-bar interval.
func (i Interval) Intraday() bool { return i != IntervalDaily }

// DhanMinutes maps the interval to DhanHQ's intraday chart interval string.
// Dhan only supports 1, 5, 15, 25 and 60 minute intraday candles.
func (i Interval) DhanMinutes() (string, error) {
	switch i {
	case Interval1m:
		return "1", nil
	case Interval5m:
		return "5", nil
	case Interval15m:
		return "15", nil
	case Interval25m:
		return "25", nil
	case Interval60m:
		return "60", nil
	case IntervalDaily:
		return "", nil
	}
	return "", fmt.Errorf("marketdata: Dhan intraday charts do not support interval %q (use 1m, 5m, 15m, 25m or 60m)", i)
}

// AngelInterval maps the interval to Angel One SmartAPI's interval label.
func (i Interval) AngelInterval() (string, error) {
	switch i {
	case IntervalDaily:
		return "ONE_DAY", nil
	case Interval1m:
		return "ONE_MINUTE", nil
	case Interval3m:
		return "THREE_MINUTE", nil
	case Interval5m:
		return "FIVE_MINUTE", nil
	case Interval10m:
		return "TEN_MINUTE", nil
	case Interval15m:
		return "FIFTEEN_MINUTE", nil
	case Interval30m:
		return "THIRTY_MINUTE", nil
	case Interval60m:
		return "ONE_HOUR", nil
	}
	return "", fmt.Errorf("marketdata: Angel One does not support interval %q", i)
}

const dateLayout = "2006-01-02"

// ParseDateRange parses inclusive IST dates (YYYY-MM-DD). An empty toRaw means
// the current IST date derived from now. Both returned times are IST midnight.
func ParseDateRange(fromRaw, toRaw string, now time.Time) (time.Time, time.Time, error) {
	ist := time.FixedZone("IST", 5*3600+30*60)
	from, err := time.ParseInLocation(dateLayout, strings.TrimSpace(fromRaw), ist)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("marketdata: invalid -from date %q (want YYYY-MM-DD)", fromRaw)
	}
	var to time.Time
	if strings.TrimSpace(toRaw) == "" {
		local := now.In(ist)
		to = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, ist)
	} else {
		to, err = time.ParseInLocation(dateLayout, strings.TrimSpace(toRaw), ist)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("marketdata: invalid -to date %q (want YYYY-MM-DD)", toRaw)
		}
	}
	if to.Before(from) {
		return time.Time{}, time.Time{}, fmt.Errorf("marketdata: -to %s is before -from %s", to.Format(dateLayout), from.Format(dateLayout))
	}
	return from, to, nil
}
