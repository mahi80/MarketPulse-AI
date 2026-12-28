package marketdata

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testAngelSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

func TestAngelOneLoginAndDailyCandles(t *testing.T) {
	from, to, err := ParseDateRange("2026-01-01", "2026-01-02", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fixedNow := time.Unix(1700000000, 0)
	wantTOTP := GenerateTOTP([]byte("12345678901234567890"), fixedNow)
	var loginHits, candleHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/auth/angelbroking/user/v1/loginByPassword":
			loginHits++
			if r.Header.Get("X-PrivateKey") != "angel-api-key" || r.Header.Get("X-UserType") != "USER" || r.Header.Get("X-SourceID") != "WEB" {
				t.Errorf("login headers: %v", r.Header)
			}
			var body struct {
				ClientCode string `json:"clientcode"`
				Password   string `json:"password"`
				TOTP       string `json:"totp"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode login: %v", err)
			}
			if body.ClientCode != "AB1234" || body.Password != "4321" || body.TOTP != wantTOTP {
				t.Errorf("login body = %+v, want totp %s", body, wantTOTP)
			}
			_, _ = w.Write([]byte(`{"status":true,"message":"SUCCESS","data":{"jwtToken":"jwt-token-abc","refreshToken":"r"}}`))
		case "/rest/secure/angelbroking/historical/v1/getCandleData":
			candleHits++
			if r.Header.Get("Authorization") != "Bearer jwt-token-abc" {
				t.Errorf("authorization = %q", r.Header.Get("Authorization"))
			}
			if r.Header.Get("X-PrivateKey") != "angel-api-key" {
				t.Errorf("X-PrivateKey missing on candles")
			}
			var body struct {
				Exchange    string `json:"exchange"`
				SymbolToken string `json:"symboltoken"`
				Interval    string `json:"interval"`
				FromDate    string `json:"fromdate"`
				ToDate      string `json:"todate"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode candle request: %v", err)
			}
			if body.Exchange != "NSE" || body.SymbolToken != "3045" || body.Interval != "ONE_DAY" {
				t.Errorf("candle request = %+v", body)
			}
			if body.FromDate != "2026-01-01 00:00" || body.ToDate != "2026-01-02 23:59" {
				t.Errorf("candle dates = %q..%q", body.FromDate, body.ToDate)
			}
			_, _ = w.Write([]byte(`{"status":true,"message":"SUCCESS","data":[["2026-01-02T00:00:00+05:30",101,105,100,104,"2500"],["2026-01-01T00:00:00+05:30",100,103,99,101,1000]]}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	a, err := NewAngelOne(AngelConfig{
		APIKey: "angel-api-key", ClientCode: "AB1234", PIN: "4321", TOTPSecret: testAngelSecret,
		BaseURL: srv.URL, Now: func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.Fetch(context.Background(), Query{
		Interval: IntervalDaily, From: from, To: to, Exchange: "NSE", SymbolToken: "3045",
	})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if loginHits != 1 || candleHits != 1 {
		t.Fatalf("hits login=%d candles=%d", loginHits, candleHits)
	}
	if len(got) != 2 {
		t.Fatalf("bars = %+v", got)
	}
	wantFirst := time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("IST", 5*3600+30*60)).Unix()
	if got[0].Ts != wantFirst || got[0].Open != 100 || got[1].Close != 104 || got[1].Volume != 2500 {
		t.Fatalf("bars = %+v", got)
	}
}

func TestAngelOneIntradayChunks30DaysAndBypassToken(t *testing.T) {
	from, to, err := ParseDateRange("2026-01-01", "2026-01-31", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var reqs [][2]string
	var intervals []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/secure/angelbroking/historical/v1/getCandleData" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer preexisting-jwt" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		var body struct {
			Interval string `json:"interval"`
			FromDate string `json:"fromdate"`
			ToDate   string `json:"todate"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		reqs = append(reqs, [2]string{body.FromDate, body.ToDate})
		intervals = append(intervals, body.Interval)
		n := len(reqs)
		mu.Unlock()
		ts := "2026-01-0" + string(rune('0'+n)) + "T09:15:00+05:30"
		_, _ = w.Write([]byte(`{"status":true,"data":[["` + ts + `",10,11,9,10.5,100]]}`))
	}))
	defer srv.Close()

	a, err := NewAngelOne(AngelConfig{
		APIKey: "k", ClientCode: "C", JWTToken: "preexisting-jwt",
		BaseURL: srv.URL, RequestPause: time.Nanosecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.Fetch(context.Background(), Query{
		Interval: Interval5m, From: from, To: to, Exchange: "NSE", SymbolToken: "3045",
	})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if len(reqs) != 2 {
		t.Fatalf("requests = %d (%v), want 2", len(reqs), reqs)
	}
	if reqs[0] != [2]string{"2026-01-01 00:00", "2026-01-30 23:59"} || reqs[1] != [2]string{"2026-01-31 00:00", "2026-01-31 23:59"} {
		t.Fatalf("ranges = %v", reqs)
	}
	if intervals[0] != "FIVE_MINUTE" || intervals[1] != "FIVE_MINUTE" {
		t.Fatalf("intervals = %v", intervals)
	}
	if len(got) != 2 {
		t.Fatalf("bars = %+v", got)
	}
}

func TestAngelOneErrorsAndConfig(t *testing.T) {
	if _, err := NewAngelOne(AngelConfig{}); err == nil {
		t.Fatal("expected API key error")
	}
	if _, err := NewAngelOne(AngelConfig{APIKey: "k", ClientCode: "c"}); err == nil {
		t.Fatal("expected PIN/TOTP error")
	}
	if _, err := NewAngelOne(AngelConfig{APIKey: "k", ClientCode: "c", PIN: "1", TOTPSecret: "!!!"}); err == nil {
		t.Fatal("expected invalid TOTP secret error")
	}

	cases := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"status false", http.StatusOK, `{"status":false,"message":"Invalid Token","errorcode":"AG8001","data":null}`, "AG8001"},
		{"http error", http.StatusUnauthorized, `{"status":false,"message":"Invalid API key","errorcode":"AB1000"}`, "HTTP 401"},
		{"bad row", http.StatusOK, `{"status":true,"data":[["not-a-date",1,2,3,4,5]]}`, "candle row 1"},
		{"short row", http.StatusOK, `{"status":true,"data":[["2026-01-01T09:15:00+05:30",1,2,3]]}`, "want >= 6"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			a, err := NewAngelOne(AngelConfig{APIKey: "k", ClientCode: "C", JWTToken: "secret-jwt-value", BaseURL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			from, to, _ := ParseDateRange("2026-01-01", "2026-01-02", time.Now())
			_, err = a.Fetch(context.Background(), Query{Interval: IntervalDaily, From: from, To: to, Exchange: "NSE", SymbolToken: "3045"})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
			if strings.Contains(err.Error(), "secret-jwt-value") {
				t.Fatalf("error leaked token: %v", err)
			}
		})
	}
}
