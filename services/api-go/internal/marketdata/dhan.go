package marketdata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

const (
	dhanDefaultBaseURL = "https://api.dhan.co"
	dhanDailyChunkDays = 3650
	dhanIntraChunkDays = 90 // DhanHQ intraday charts allow at most 90 days per request
	dhanMinPause       = 250 * time.Millisecond
)

// DhanConfig configures the DhanHQ v2 historical charts adapter.
type DhanConfig struct {
	// AccessToken is the DhanHQ access token (env: DHAN_ACCESS_TOKEN).
	AccessToken string
	// BaseURL overrides https://api.dhan.co (env: DHAN_BASE_URL, useful for mocks).
	BaseURL string
	// HTTPClient overrides the default 30s-timeout client.
	HTTPClient *http.Client
	// RequestPause is the delay between chunked requests to stay under the
	// DhanHQ Data API rate limit (default 250ms; tests may shorten it).
	RequestPause time.Duration
}

// Dhan fetches historical OHLCV bars from DhanHQ v2 charts APIs.
type Dhan struct {
	token   string
	baseURL string
	client  *http.Client
	pause   time.Duration
}

// NewDhan builds a DhanHQ adapter. AccessToken is required.
func NewDhan(cfg DhanConfig) (*Dhan, error) {
	token := strings.TrimSpace(cfg.AccessToken)
	if token == "" {
		return nil, fmt.Errorf("dhan: DHAN_ACCESS_TOKEN is required")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = dhanDefaultBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	pause := cfg.RequestPause
	if pause <= 0 {
		pause = dhanMinPause
	}
	return &Dhan{token: token, baseURL: base, client: client, pause: pause}, nil
}

func (d *Dhan) Name() string   { return "dhan" }
func (d *Dhan) Source() string { return "dhanhq-v2-charts" }

var dhanSegments = map[string]bool{
	"NSE_EQ": true, "NSE_FNO": true, "NSE_COMM": true,
	"BSE_EQ": true, "BSE_FNO": true, "MCX_COMM": true, "IDX_I": true,
}

func validateDhanQuery(q Query) error {
	if q.Interval != IntervalDaily {
		if _, err := q.Interval.DhanMinutes(); err != nil {
			return err
		}
	}
	if !dhanSegments[strings.ToUpper(strings.TrimSpace(q.ExchangeSegment))] {
		return fmt.Errorf("dhan: invalid -exchange-segment %q", q.ExchangeSegment)
	}
	if strings.TrimSpace(q.Instrument) == "" {
		return fmt.Errorf("dhan: -instrument is required (e.g. EQUITY, FUTIDX, OPTSTK, INDEX)")
	}
	if strings.TrimSpace(q.SecurityID) == "" {
		return fmt.Errorf("dhan: -security-id is required")
	}
	if q.ExpiryCode < 0 {
		return fmt.Errorf("dhan: -expiry-code must be >= 0")
	}
	if q.From.IsZero() || q.To.IsZero() || q.To.Before(q.From) {
		return fmt.Errorf("dhan: invalid date range")
	}
	return nil
}

type dhanDailyRequest struct {
	SecurityID      string `json:"securityId"`
	ExchangeSegment string `json:"exchangeSegment"`
	Instrument      string `json:"instrument"`
	ExpiryCode      int    `json:"expiryCode"`
	OI              string `json:"oi"`
	FromDate        string `json:"fromDate"`
	ToDate          string `json:"toDate"`
}

type dhanIntradayRequest struct {
	SecurityID      string `json:"securityId"`
	ExchangeSegment string `json:"exchangeSegment"`
	Instrument      string `json:"instrument"`
	Interval        string `json:"interval"`
	OI              string `json:"oi"`
	FromDate        string `json:"fromDate"`
	ToDate          string `json:"toDate"`
}

type dhanResponse struct {
	Open      []float64 `json:"open"`
	High      []float64 `json:"high"`
	Low       []float64 `json:"low"`
	Close     []float64 `json:"close"`
	Volume    []float64 `json:"volume"`
	Timestamp []int64   `json:"timestamp"`

	ErrorType    string          `json:"errorType"`
	ErrorCode    json.RawMessage `json:"errorCode"`
	ErrorMessage string          `json:"errorMessage"`
}

func (d *Dhan) Fetch(ctx context.Context, q Query) ([]engine.Bar, error) {
	if err := validateDhanQuery(q); err != nil {
		return nil, err
	}
	segment := strings.ToUpper(strings.TrimSpace(q.ExchangeSegment))
	instrument := strings.ToUpper(strings.TrimSpace(q.Instrument))
	securityID := strings.TrimSpace(q.SecurityID)
	oi := "false"
	if q.OI {
		oi = "true"
	}
	endExclusive := q.To.AddDate(0, 0, 1)
	chunkDays := dhanDailyChunkDays
	path := "/v2/charts/historical"
	interval := ""
	if q.Interval.Intraday() {
		chunkDays = dhanIntraChunkDays
		path = "/v2/charts/intraday"
		mins, err := q.Interval.DhanMinutes()
		if err != nil {
			return nil, err
		}
		interval = mins
	}

	var all []engine.Bar
	cursor := q.From
	for cursor.Before(endExclusive) {
		chunkEnd := cursor.AddDate(0, 0, chunkDays)
		if chunkEnd.After(endExclusive) {
			chunkEnd = endExclusive
		}
		var body any
		if q.Interval.Intraday() {
			body = dhanIntradayRequest{
				SecurityID: securityID, ExchangeSegment: segment, Instrument: instrument,
				Interval: interval, OI: oi,
				FromDate: cursor.Format(dateLayout), ToDate: chunkEnd.Format(dateLayout),
			}
		} else {
			body = dhanDailyRequest{
				SecurityID: securityID, ExchangeSegment: segment, Instrument: instrument,
				ExpiryCode: q.ExpiryCode, OI: oi,
				FromDate: cursor.Format(dateLayout), ToDate: chunkEnd.Format(dateLayout),
			}
		}
		headers := map[string]string{
			"access-token": d.token,
			"Content-Type": "application/json",
			"Accept":       "application/json",
		}
		status, raw, err := doPost(ctx, d.client, d.baseURL+path, headers, body)
		if err != nil {
			return nil, fmt.Errorf("dhan: %w", err)
		}
		candles, err := parseDhanResponse(status, raw)
		if err != nil {
			return nil, err
		}
		all = append(all, candles...)
		cursor = chunkEnd
		if cursor.Before(endExclusive) && d.pause > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(d.pause):
			}
		}
	}
	if len(all) == 0 {
		return nil, nil
	}
	return normalizeBars(all)
}

func parseDhanResponse(status int, raw []byte) ([]engine.Bar, error) {
	var resp dhanResponse
	decodeErr := json.Unmarshal(raw, &resp)
	if decodeErr != nil {
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("dhan: HTTP %d (unparseable error response)", status)
		}
		return nil, fmt.Errorf("dhan: decode response: %w", decodeErr)
	}
	errCode := strings.Trim(strings.TrimSpace(string(resp.ErrorCode)), `"`)
	if errCode != "" || strings.TrimSpace(resp.ErrorMessage) != "" || strings.TrimSpace(resp.ErrorType) != "" {
		return nil, formatDhanError(status, resp.ErrorType, errCode, resp.ErrorMessage)
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("dhan: HTTP %d", status)
	}
	n := len(resp.Timestamp)
	if len(resp.Open) != n || len(resp.High) != n || len(resp.Low) != n || len(resp.Close) != n || len(resp.Volume) != n {
		return nil, fmt.Errorf("dhan: malformed candle arrays (timestamp=%d open=%d high=%d low=%d close=%d volume=%d)",
			n, len(resp.Open), len(resp.High), len(resp.Low), len(resp.Close), len(resp.Volume))
	}
	out := make([]engine.Bar, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, engine.Bar{
			Ts:     resp.Timestamp[i],
			Open:   resp.Open[i],
			High:   resp.High[i],
			Low:    resp.Low[i],
			Close:  resp.Close[i],
			Volume: resp.Volume[i],
		})
	}
	return out, nil
}

func formatDhanError(status int, errType, errCode, errMsg string) error {
	parts := make([]string, 0, 3)
	if errCode != "" {
		parts = append(parts, "code "+errCode)
	}
	if errType != "" {
		parts = append(parts, errType)
	}
	msg := strings.TrimSpace(errMsg)
	if msg != "" {
		parts = append(parts, msg)
	}
	detail := strings.Join(parts, ": ")
	if status < 200 || status >= 300 {
		if detail == "" {
			return fmt.Errorf("dhan: HTTP %d", status)
		}
		return fmt.Errorf("dhan: HTTP %d: %s", status, detail)
	}
	if detail == "" {
		return fmt.Errorf("dhan: provider error")
	}
	return fmt.Errorf("dhan: %s", detail)
}
