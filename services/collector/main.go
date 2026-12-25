// Collector caches Binance candles in Redis, stores them in PostgreSQL
// (TimescaleDB friendly), and serves them as JSON for the web app.
//
//	GET /healthz
//	GET /candles?symbol=BTCUSDT&interval=1h&limit=200
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
)

type server struct {
	binance *BinanceClient
	cache   Cache
	store   Store
	symbols map[string]bool
	ttl     time.Duration
}

var allowedIntervals = map[string]bool{"15m": true, "1h": true, "4h": true, "1d": true}

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"service":  "ttt-collector",
		"cache":    cacheName(s.cache),
		"store":    storeName(s.store),
		"symbols":  sortedKeys(s.symbols),
	})
}

func (s *server) handleCandles(w http.ResponseWriter, r *http.Request) {
	symbol := strings.ToUpper(r.URL.Query().Get("symbol"))
	interval := r.URL.Query().Get("interval")
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "limit must be a positive number")
			return
		}
		if n > 1000 {
			n = 1000
		}
		limit = n
	}
	if !s.symbols[symbol] {
		writeError(w, http.StatusBadRequest, "unsupported symbol")
		return
	}
	if !allowedIntervals[interval] {
		writeError(w, http.StatusBadRequest, "unsupported interval (use 15m, 1h, 4h, or 1d)")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	key := symbol + ":" + interval + ":" + strconv.Itoa(limit)

	if candles, ok := s.cache.Get(ctx, key); ok {
		writeJSON(w, http.StatusOK, map[string]any{"symbol": symbol, "interval": interval, "source": "cache", "candles": candles})
		return
	}

	candles, err := s.binance.Candles(ctx, symbol, interval, limit)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.cache.Set(ctx, key, candles)
	if s.store != nil {
		if err := s.store.SaveCandles(ctx, symbol, interval, candles); err != nil {
			log.Printf("store candles: %v", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"symbol": symbol, "interval": interval, "source": "binance", "candles": candles})
}

func cacheName(c Cache) string {
	switch c.(type) {
	case *RedisCache:
		return "redis"
	default:
		return "memory"
	}
}

func storeName(s Store) string {
	if s == nil {
		return "off"
	}
	if _, ok := s.(noopStore); ok {
		return "off"
	}
	return "postgres"
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func newMux(s *server) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/candles", s.handleCandles)
	return mux
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var cache Cache = NewMemoryCache(30 * time.Second)
	if redisURL := os.Getenv("REDIS_URL"); redisURL != "" {
		opts, err := redis.ParseURL(redisURL)
		if err != nil {
			log.Fatalf("bad REDIS_URL: %v", err)
		}
		client := redis.NewClient(opts)
		if err := client.Ping(ctx).Err(); err != nil {
			log.Printf("redis unavailable (%v); using memory cache", err)
		} else {
			log.Println("cache: redis")
			cache = NewRedisCache(client, 30*time.Second)
		}
	}

	var store Store = noopStore{}
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		pg, err := OpenPostgres(ctx, dsn)
		if err != nil {
			log.Printf("postgres unavailable (%v); storing is off", err)
		} else {
			store = pg
		}
	}

	symbols := map[string]bool{}
	for _, s := range strings.Split(env("SYMBOLS", "BTCUSDT,ETHUSDT,SOLUSDT,BNBUSDT"), ",") {
		if s = strings.ToUpper(strings.TrimSpace(s)); s != "" {
			symbols[s] = true
		}
	}
	srv := &server{
		binance: NewBinanceClient(env("BINANCE_BASE", "https://data-api.binance.vision/api/v3")),
		cache:   cache,
		store:   store,
		symbols: symbols,
		ttl:     30 * time.Second,
	}

	port := env("PORT", "8080")
	httpServer := &http.Server{Addr: ":" + port, Handler: newMux(srv), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		log.Printf("collector listening on :%s", port)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server: %v", err)
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdown)
}
