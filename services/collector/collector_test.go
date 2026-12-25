package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func fakeBinance(t *testing.T, hits *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		if r.URL.Path != "/klines" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("symbol") != "BTCUSDT" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			[1700000000000,"42000.0","42500.0","41800.0","42300.0","100.5","1700000059999","0","10","0","0","0"],
			[1700000060000,"42300.0","42600.0","42100.0","42400.0","80.0","1700000119999","0","8","0","0","0"]
		]`))
	}))
}

func newTestServer(t *testing.T, base string, store Store) *server {
	t.Helper()
	return &server{
		binance: NewBinanceClient(base),
		cache:   NewMemoryCache(30 * time.Second),
		store:   store,
		symbols: map[string]bool{"BTCUSDT": true},
	}
}

func TestHealth(t *testing.T) {
	srv := newTestServer(t, "http://127.0.0.1:1", noopStore{})
	rec := httptest.NewRecorder()
	newMux(srv).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["status"] != "ok" || body["cache"] != "memory" || body["store"] != "off" {
		t.Fatalf("unexpected body: %v", body)
	}
}

func TestCandlesFetchThenCache(t *testing.T) {
	hits := 0
	upstream := fakeBinance(t, &hits)
	defer upstream.Close()
	srv := newTestServer(t, upstream.URL, noopStore{})
	mux := newMux(srv)

	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/candles?symbol=btcusdt&interval=1h&limit=10", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Source  string   `json:"source"`
			Candles []Candle `json:"candles"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Candles) != 2 {
			t.Fatalf("want 2 candles, got %d", len(body.Candles))
		}
		if i == 0 && body.Source != "binance" {
			t.Fatalf("first call source = %s", body.Source)
		}
		if i == 1 && body.Source != "cache" {
			t.Fatalf("second call source = %s", body.Source)
		}
		if body.Candles[0].C != 42300 {
			t.Fatalf("close = %v", body.Candles[0].C)
		}
	}
	if hits != 1 {
		t.Fatalf("upstream hits = %d, want 1", hits)
	}
}

func TestCandlesValidation(t *testing.T) {
	srv := newTestServer(t, "http://127.0.0.1:1", noopStore{})
	mux := newMux(srv)
	cases := []string{
		"/candles?symbol=DOGEUSDT&interval=1h",
		"/candles?symbol=BTCUSDT&interval=2h",
		"/candles?symbol=BTCUSDT&interval=1h&limit=abc",
		"/candles?symbol=BTCUSDT&interval=1h&limit=0",
	}
	for _, path := range cases {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400", path, rec.Code)
		}
	}
}

func TestUpstreamFailureGives502(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer upstream.Close()
	srv := newTestServer(t, upstream.URL, noopStore{})
	rec := httptest.NewRecorder()
	newMux(srv).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/candles?symbol=BTCUSDT&interval=1h", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", rec.Code)
	}
}

type recordingStore struct{ saved int }

func (r *recordingStore) SaveCandles(_ context.Context, _, _ string, candles []Candle) error {
	r.saved += len(candles)
	return nil
}

func TestCandlesAreStored(t *testing.T) {
	hits := 0
	upstream := fakeBinance(t, &hits)
	defer upstream.Close()
	store := &recordingStore{}
	srv := newTestServer(t, upstream.URL, store)
	rec := httptest.NewRecorder()
	newMux(srv).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/candles?symbol=BTCUSDT&interval=4h", nil))
	if rec.Code != http.StatusOK || store.saved != 2 {
		t.Fatalf("status %d, saved %d", rec.Code, store.saved)
	}
}
