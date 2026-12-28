package marketdata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/engine"
)

const (
	angelDefaultBaseURL = "https://apiconnect.angelone.in"
	angelDailyChunkDays = 2000
	angelIntraChunkDays = 30
	angelMinPause       = 250 * time.Millisecond
)

// AngelConfig configures the Angel One SmartAPI historical data adapter.
type AngelConfig struct {
	// APIKey is the SmartAPI app key (env: ANGEL_ONE_API_KEY).
	APIKey string
	// ClientCode is the Angel One client code (env: ANGEL_ONE_CLIENT_CODE).
	ClientCode string
	// PIN is the Angel One 4-digit PIN (env: ANGEL_ONE_PIN).
	PIN string
	// TOTPSecret is the base32 TOTP secret for the client (env: ANGEL_ONE_TOTP_SECRET).
	TOTPSecret string
	// JWTToken skips TOTP login when set (env: ANGEL_ONE_JWT_TOKEN).
	JWTToken string
	// BaseURL overrides https://apiconnect.angelone.in (env: ANGEL_ONE_BASE_URL).
	BaseURL string
	// HTTPClient overrides the default 30s-timeout client.
	HTTPClient *http.Client
	// Now overrides time.Now for TOTP generation (tests).
	Now func() time.Time
	// RequestPause is the delay between chunked requests (default 250ms).
	RequestPause time.Duration
}

// AngelOne fetches historical OHLCV bars from Angel One SmartAPI.
type AngelOne struct {
	apiKey     string
	clientCode string
	pin        string
	totpKey    []byte
	jwtToken   string
	baseURL    string
	client     *http.Client
	now        func() time.Time
	pause      time.Duration
}

// NewAngelOne builds an Angel One adapter. It needs APIKey and ClientCode plus
// either JWTToken or PIN and TOTPSecret.
func NewAngelOne(cfg AngelConfig) (*AngelOne, error) {
	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		return nil, fmt.Errorf("angelone: ANGEL_ONE_API_KEY is required")
	}
	clientCode := strings.TrimSpace(cfg.ClientCode)
	if clientCode == "" {
		return nil, fmt.Errorf("angelone: ANGEL_ONE_CLIENT_CODE is required")
	}
	jwt := strings.TrimSpace(cfg.JWTToken)
	var totpKey []byte
	pin := strings.TrimSpace(cfg.PIN)
	if jwt == "" {
		if pin == "" {
			return nil, fmt.Errorf("angelone: ANGEL_ONE_PIN is required when ANGEL_ONE_JWT_TOKEN is not set")
		}
		if strings.TrimSpace(cfg.TOTPSecret) == "" {
			return nil, fmt.Errorf("angelone: ANGEL_ONE_TOTP_SECRET is required when ANGEL_ONE_JWT_TOKEN is not set")
		}
		key, err := DecodeTOTPSecret(cfg.TOTPSecret)
		if err != nil {
			return nil, err
		}
		totpKey = key
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = angelDefaultBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	pause := cfg.RequestPause
	if pause <= 0 {
		pause = angelMinPause
	}
	return &AngelOne{
		apiKey: apiKey, clientCode: clientCode, pin: pin, totpKey: totpKey,
		jwtToken: jwt, baseURL: base, client: client, now: now, pause: pause,
	}, nil
}

func (a *AngelOne) Name() string   { return "angelone" }
func (a *AngelOne) Source() string { return "angelone-smartapi-historical" }

var angelExchanges = map[string]bool{
	"NSE": true, "NFO": true, "BSE": true, "BFO": true, "CDS": true, "MCX": true,
}

func validateAngelQuery(q Query) error {
	if _, err := q.Interval.AngelInterval(); err != nil {
		return err
	}
	if !angelExchanges[strings.ToUpper(strings.TrimSpace(q.Exchange))] {
		return fmt.Errorf("angelone: invalid -exchange %q (want NSE, NFO, BSE, BFO, CDS or MCX)", q.Exchange)
	}
	if strings.TrimSpace(q.SymbolToken) == "" {
		return fmt.Errorf("angelone: -symbol-token is required")
	}
	if q.From.IsZero() || q.To.IsZero() || q.To.Before(q.From) {
		return fmt.Errorf("angelone: invalid date range")
	}
	return nil
}

func (a *AngelOne) baseHeaders() map[string]string {
	return map[string]string{
		"Content-Type":     "application/json",
		"Accept":           "application/json",
		"X-UserType":       "USER",
		"X-SourceID":       "WEB",
		"X-ClientLocalIP":  "127.0.0.1",
		"X-ClientPublicIP": "127.0.0.1",
		"X-MACAddress":     "00:00:00:00:00:00",
		"X-PrivateKey":     a.apiKey,
	}
}

type angelEnvelope struct {
	Status    bool            `json:"status"`
	Message   string          `json:"message"`
	ErrorCode string          `json:"errorcode"`
	ErrorAlt  string          `json:"errorCode"`
	Data      json.RawMessage `json:"data"`
}

func (e angelEnvelope) code() string {
	if strings.TrimSpace(e.ErrorCode) != "" {
		return strings.TrimSpace(e.ErrorCode)
	}
	return strings.TrimSpace(e.ErrorAlt)
}

type angelLoginRequest struct {
	ClientCode string `json:"clientcode"`
	Password   string `json:"password"`
	TOTP       string `json:"totp"`
}

func (a *AngelOne) login(ctx context.Context) (string, error) {
	code := GenerateTOTP(a.totpKey, a.now())
	body := angelLoginRequest{ClientCode: a.clientCode, Password: a.pin, TOTP: code}
	status, raw, err := doPost(ctx, a.client, a.baseURL+"/rest/auth/angelbroking/user/v1/loginByPassword", a.baseHeaders(), body)
	if err != nil {
		return "", fmt.Errorf("angelone login: %w", err)
	}
	var env angelEnvelope
	decodeErr := json.Unmarshal(raw, &env)
	if decodeErr != nil {
		if status < 200 || status >= 300 {
			return "", fmt.Errorf("angelone login: HTTP %d (unparseable error response)", status)
		}
		return "", fmt.Errorf("angelone login: decode response: %w", decodeErr)
	}
	if status < 200 || status >= 300 || !env.Status {
		return "", formatAngelError("login", status, env.Message, env.code())
	}
	var data struct {
		JWTToken string `json:"jwtToken"`
	}
	if len(env.Data) > 0 && string(env.Data) != "null" {
		if err := json.Unmarshal(env.Data, &data); err != nil {
			return "", fmt.Errorf("angelone login: decode data: %w", err)
		}
	}
	token := strings.TrimSpace(data.JWTToken)
	if token == "" {
		return "", fmt.Errorf("angelone login: response did not include jwtToken")
	}
	return token, nil
}

type angelCandleRequest struct {
	Exchange    string `json:"exchange"`
	SymbolToken string `json:"symboltoken"`
	Interval    string `json:"interval"`
	FromDate    string `json:"fromdate"`
	ToDate      string `json:"todate"`
}

const angelDateTimeLayout = "2006-01-02 15:04"

func (a *AngelOne) Fetch(ctx context.Context, q Query) ([]engine.Bar, error) {
	if err := validateAngelQuery(q); err != nil {
		return nil, err
	}
	interval, err := q.Interval.AngelInterval()
	if err != nil {
		return nil, err
	}
	token := a.jwtToken
	if token == "" {
		token, err = a.login(ctx)
		if err != nil {
			return nil, err
		}
	}
	exchange := strings.ToUpper(strings.TrimSpace(q.Exchange))
	symbolToken := strings.TrimSpace(q.SymbolToken)
	chunkDays := angelDailyChunkDays
	if q.Interval.Intraday() {
		chunkDays = angelIntraChunkDays
	}
	headers := a.baseHeaders()
	headers["Authorization"] = "Bearer " + token

	var all []engine.Bar
	cursor := q.From
	for !cursor.After(q.To) {
		chunkEnd := cursor.AddDate(0, 0, chunkDays-1)
		if chunkEnd.After(q.To) {
			chunkEnd = q.To
		}
		body := angelCandleRequest{
			Exchange: exchange, SymbolToken: symbolToken, Interval: interval,
			FromDate: cursor.Format(angelDateTimeLayout),
			ToDate:   chunkEnd.Format(dateLayout) + " 23:59",
		}
		status, raw, err := doPost(ctx, a.client, a.baseURL+"/rest/secure/angelbroking/historical/v1/getCandleData", headers, body)
		if err != nil {
			return nil, fmt.Errorf("angelone: %w", err)
		}
		candles, err := parseAngelCandles(status, raw)
		if err != nil {
			return nil, err
		}
		all = append(all, candles...)
		cursor = chunkEnd.AddDate(0, 0, 1)
		if !cursor.After(q.To) && a.pause > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(a.pause):
			}
		}
	}
	if len(all) == 0 {
		return nil, nil
	}
	return normalizeBars(all)
}

func parseAngelCandles(status int, raw []byte) ([]engine.Bar, error) {
	var env angelEnvelope
	decodeErr := json.Unmarshal(raw, &env)
	if decodeErr != nil {
		if status < 200 || status >= 300 {
			return nil, fmt.Errorf("angelone: HTTP %d (unparseable error response)", status)
		}
		return nil, fmt.Errorf("angelone: decode response: %w", decodeErr)
	}
	if status < 200 || status >= 300 || !env.Status {
		return nil, formatAngelError("candles", status, env.Message, env.code())
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return nil, nil
	}
	var rows [][]json.RawMessage
	if err := json.Unmarshal(env.Data, &rows); err != nil {
		return nil, fmt.Errorf("angelone: decode candles: %w", err)
	}
	out := make([]engine.Bar, 0, len(rows))
	for i, row := range rows {
		if len(row) < 6 {
			return nil, fmt.Errorf("angelone: candle row %d has %d fields (want >= 6)", i+1, len(row))
		}
		var tsRaw string
		if err := json.Unmarshal(row[0], &tsRaw); err != nil {
			return nil, fmt.Errorf("angelone: candle row %d timestamp: %w", i+1, err)
		}
		ts, err := parseAngelTimestamp(tsRaw)
		if err != nil {
			return nil, fmt.Errorf("angelone: candle row %d: %w", i+1, err)
		}
		var vals [5]float64
		for j := 0; j < 5; j++ {
			v, err := parseRawNumber(row[j+1])
			if err != nil {
				return nil, fmt.Errorf("angelone: candle row %d field %d: %w", i+1, j+2, err)
			}
			vals[j] = v
		}
		out = append(out, engine.Bar{
			Ts: ts, Open: vals[0], High: vals[1], Low: vals[2], Close: vals[3], Volume: vals[4],
		})
	}
	return out, nil
}

func formatAngelError(op string, status int, msg, code string) error {
	parts := make([]string, 0, 3)
	if code != "" {
		parts = append(parts, "code "+code)
	}
	if m := strings.TrimSpace(msg); m != "" {
		parts = append(parts, m)
	}
	detail := strings.Join(parts, ": ")
	if status < 200 || status >= 300 {
		if detail == "" {
			return fmt.Errorf("angelone %s: HTTP %d", op, status)
		}
		return fmt.Errorf("angelone %s: HTTP %d: %s", op, status, detail)
	}
	if detail == "" {
		return fmt.Errorf("angelone %s: rejected by provider", op)
	}
	return fmt.Errorf("angelone %s: %s", op, detail)
}

func parseRawNumber(raw json.RawMessage) (float64, error) {
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil {
		return f, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err == nil {
			return v, nil
		}
	}
	return 0, fmt.Errorf("not a number: %s", strings.TrimSpace(string(raw)))
}

func parseAngelTimestamp(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty timestamp")
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix(), nil
		}
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, bars.IST); err == nil {
			return t.Unix(), nil
		}
	}
	return 0, fmt.Errorf("unrecognized timestamp %q", raw)
}
