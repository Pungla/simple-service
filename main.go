// simple-service — приём потоковых метрик от устройств, сглаживание
// скользящим средним и поиск аномалий по z-score.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	_ "net/http/pprof" // /debug/pprof на отдельном порту
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"simple-service/internal/analytics"
	"simple-service/internal/api"
	"simple-service/internal/pipeline"
	"simple-service/internal/store"
)

func main() {
	cfg := analytics.Config{
		WindowSize: envInt("WINDOW_SIZE", 50),
		Threshold:  envFloat("Z_THRESHOLD", 2),
		MinSamples: envInt("MIN_SAMPLES", 10),
	}
	workers := envInt("WORKERS", 8)
	queue := envInt("QUEUE_SIZE", 10000)
	cacheTTL := envDuration("CACHE_TTL", time.Second)
	if os.Getenv("CACHE_ENABLED") == "false" {
		cacheTTL = 0
	}

	var st store.Store
	if addr := os.Getenv("REDIS_ADDR"); addr != "" {
		rs := store.NewRedisStore(addr, os.Getenv("REDIS_PASSWORD"), cfg.WindowSize,
			envDuration("KEY_TTL", time.Hour), envInt("REDIS_POOL_SIZE", 50))
		defer rs.Close()
		st = rs
		log.Printf("store: redis %s", addr)
	} else {
		st = store.NewMemoryStore(cfg.WindowSize)
		log.Printf("store: in-memory (REDIS_ADDR is not set)")
	}

	proc := pipeline.New(cfg, st, workers, queue)
	srv := &http.Server{
		Addr:              ":" + env("PORT", "8080"),
		Handler:           api.NewServer(cfg, st, proc, cacheTTL).Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	// pprof слушает отдельный порт, который не публикуется через Service/Ingress
	if addr := env("PPROF_ADDR", ":6060"); addr != "off" {
		go func() {
			log.Printf("pprof on %s", addr)
			if err := http.ListenAndServe(addr, http.DefaultServeMux); err != nil {
				log.Printf("pprof: %v", err)
			}
		}()
	}

	go func() {
		log.Printf("listening on %s (window=%d, threshold=%.1f, workers=%d, cache_ttl=%s)",
			srv.Addr, cfg.WindowSize, cfg.Threshold, workers, cacheTTL)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Println("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	proc.Close() // дообработать то, что уже в очередях
	log.Println("stopped")
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil && v > 0 {
		return v
	}
	return def
}

func envFloat(k string, def float64) float64 {
	if v, err := strconv.ParseFloat(os.Getenv(k), 64); err == nil && v > 0 {
		return v
	}
	return def
}

func envDuration(k string, def time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return v
	}
	return def
}
