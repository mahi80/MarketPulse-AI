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

func TestDhanFetchDailyRequestAndParse(t *testing.T) {
	from, to, err := ParseDateRange("2026-11-09", "2026-11-12", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var gotPath, gotToken string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotToken = r.Header.Get("access-token")
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("content-type = %q", ct)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		_, _ = w.Write([]byte(`{"open":[100.5,101],"high":[103,102],"low":[99,100],"close":[102,101],"volume":[1000,2000],"timestamp":[1794249000,1794335400]}`))
	}))
	defer srv.Close()

	d, err := NewDhan(DhanConfig{AccessToken: "dhan-secret-token", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.Fetch(context.Background(), Query{
		Interval: IntervalDaily, From: from, To: to,
		SecurityID: "2885", ExchangeSegment: "nse_eq", Instrument: "equity", ExpiryCode: 0, OI: false,
	})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if gotPath != "/v2/charts/historical" {
		t.Errorf("path = %q", gotPath)
	}
	if gotToken != "dhan-secret-token" {
		t.Errorf("access-token header = %q", gotToken)
	}
	if gotBody["securityId"] != "2885" || gotBody["exchangeSegment"] != "NSE_EQ" || gotBody["instrument"] != "EQUITY" {
		t.Errorf("body = %#v", gotBody)
	}
	if gotBody["fromDate"] != "2026-11-09" || gotBody["toDate"] != "2026-11-13" {
		t.Errorf("date range = %v..%v, want 2026-11-09..2026-11-13 (toDate non-inclusive)", gotBody["fromDate"], gotBody["toDate"])
	}
	if gotBody["oi"] != "false" {
		t.Errorf("oi = %v, want false string", gotBody["oi"])
	}
	if _, ok := gotBody["interval"]; ok {
		t.Errorf("daily request should not include interval: %#v", gotBody)
	}
	if len(got) != 2 || got[0].Ts != 1794249000 || got[0].Close != 102 || got[1].Volume != 2000 {
		t.Fatalf("bars = %+v", got)
	}
}

func TestDhanIntradayChunks90Days(t *testing.T) {
	from, to, err := ParseDateRange("2026-01-01", "2026-04-15", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var ranges [][2]string
	var intervals []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/charts/intraday" {
			t.Errorf("path = %q", r.URL.Path)
		}
		var body struct {
			Interval string `json:"interval"`
			FromDate string `json:"fromDate"`
			ToDate   string `json:"toDate"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode: %v", err)
		}
		mu.Lock()
		ranges = append(ranges, [2]string{body.FromDate, body.ToDate})
		intervals = append(intervals, body.Interval)
		n := len(ranges)
		mu.Unlock()
		ts := int64(1000 + n)
		_, _ = w.Write([]byte(`{"open":[10],"high":[11],"low":[9],"close":[10.5],"volume":[100],"timestamp":[` + jsonInt(ts) + `]}`))
	}))
	defer srv.Close()

	d, err := NewDhan(DhanConfig{AccessToken: "tok", BaseURL: srv.URL, RequestPause: time.Nanosecond})
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.Fetch(context.Background(), Query{
		Interval: Interval5m, From: from, To: to,
		SecurityID: "13", ExchangeSegment: "IDX_I", Instrument: "INDEX",
	})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if len(ranges) != 2 {
		t.Fatalf("requests = %d (%v), want 2", len(ranges), ranges)
	}
	if ranges[0] != [2]string{"2026-01-01", "2026-04-01"} || ranges[1] != [2]string{"2026-04-01", "2026-04-16"} {
		t.Fatalf("ranges = %v", ranges)
	}
	if intervals[0] != "5" || intervals[1] != "5" {
		t.Fatalf("intervals = %v", intervals)
	}
	if len(got) != 2 || got[0].Ts != 1001 || got[1].Ts != 1002 {
		t.Fatalf("bars = %+v", got)
	}
}

func TestDhanErrorResponseDoesNotLeakToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"errorType":"InvalidToken","errorCode":807,"errorMessage":"Invalid Access Token"}`))
	}))
	defer srv.Close()
	d, err := NewDhan(DhanConfig{AccessToken: "super-secret-dhan-token", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	from, to, _ := ParseDateRange("2026-11-09", "2026-11-10", time.Now())
	_, err = d.Fetch(context.Background(), Query{
		Interval: IntervalDaily, From: from, To: to,
		SecurityID: "2885", ExchangeSegment: "NSE_EQ", Instrument: "EQUITY",
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "807") || !strings.Contains(err.Error(), "Invalid Access Token") || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(err.Error(), "super-secret-dhan-token") {
		t.Fatalf("error leaked token: %v", err)
	}
}

func TestDhanValidationAndMalformedResponse(t *testing.T) {
	if _, err := NewDhan(DhanConfig{}); err == nil {
		t.Fatal("expected error without access token")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"open":[1,2],"high":[1],"low":[1],"close":[1],"volume":[1],"timestamp":[1,2]}`))
	}))
	defer srv.Close()
	d, err := NewDhan(DhanConfig{AccessToken: "tok", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	from, to, _ := ParseDateRange("2026-11-09", "2026-11-10", time.Now())
	base := Query{Interval: IntervalDaily, From: from, To: to, SecurityID: "2885", ExchangeSegment: "NSE_EQ", Instrument: "EQUITY"}

	if _, err := d.Fetch(context.Background(), base); err == nil || !strings.Contains(err.Error(), "malformed candle arrays") {
		t.Fatalf("malformed response error = %v", err)
	}
	badInterval := base
	badInterval.Interval = Interval3m
	if _, err := d.Fetch(context.Background(), badInterval); err == nil || !strings.Contains(err.Error(), "do not support interval") {
		t.Fatalf("3m interval error = %v", err)
	}
	badSegment := base
	badSegment.ExchangeSegment = "NSE_XYZ"
	if _, err := d.Fetch(context.Background(), badSegment); err == nil {
		t.Fatal("expected invalid segment error")
	}
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
