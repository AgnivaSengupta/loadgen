// Package testserver is a tiny target for trying loadgen locally:
//
//	POST /login   -> {"access_token": "...", "user": {"id": N}}
//	GET  /health  -> ok
//	*             -> JSON echo of the request
//
// Latency, jitter and an error rate can be injected to see how reports react.
package testserver

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"sync/atomic"
	"time"
)

type Config struct {
	Latency   time.Duration
	Jitter    time.Duration
	ErrorRate float64
}

func Handler(cfg Config) http.Handler {
	var users atomic.Int64
	delay := func() {
		d := cfg.Latency
		if cfg.Jitter > 0 {
			d += time.Duration(rand.Int64N(int64(cfg.Jitter)))
		}
		if d > 0 {
			time.Sleep(d)
		}
	}
	writeJSON := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	maybeFail := func(w http.ResponseWriter) bool {
		if cfg.ErrorRate > 0 && rand.Float64() < cfg.ErrorRate {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "injected failure"})
			return true
		}
		return false
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		delay()
		if maybeFail(w) {
			return
		}
		id := users.Add(1)
		writeJSON(w, http.StatusOK, map[string]any{
			"access_token": fmt.Sprintf("tok-%d-%d", id, rand.Uint32()),
			"user":         map[string]any{"id": id},
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		delay()
		if maybeFail(w) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"method":     r.Method,
			"path":       r.URL.Path,
			"query":      r.URL.RawQuery,
			"body_bytes": n,
			"authorized": r.Header.Get("Authorization") != "",
		})
	})
	return mux
}

func Serve(addr string, cfg Config) error {
	srv := &http.Server{Addr: addr, Handler: Handler(cfg), ReadHeaderTimeout: 10 * time.Second}
	log.Printf("test server on http://%s (latency %v, jitter %v, error rate %.2f%%)",
		displayAddr(addr), cfg.Latency, cfg.Jitter, cfg.ErrorRate*100)
	return srv.ListenAndServe()
}

func displayAddr(a string) string {
	if len(a) > 0 && a[0] == ':' {
		return "localhost" + a
	}
	return a
}
