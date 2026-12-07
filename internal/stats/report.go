package stats

import (
	"math"
	"time"
)

type Latency struct {
	Min  float64 `json:"min_ms"`
	Mean float64 `json:"mean_ms"`
	P50  float64 `json:"p50_ms"`
	P90  float64 `json:"p90_ms"`
	P95  float64 `json:"p95_ms"`
	P99  float64 `json:"p99_ms"`
	P999 float64 `json:"p99_9_ms"`
	Max  float64 `json:"max_ms"`
}

type SeriesReport struct {
	Name      string  `json:"name"`
	Count     int64   `json:"count"`
	Failed    int64   `json:"failed"`
	ErrorRate float64 `json:"error_rate"`
	RPS       float64 `json:"rps"`
	Bytes     int64   `json:"bytes_received,omitempty"`
	Latency   Latency `json:"latency"`
}

type ThresholdResult struct {
	Metric string `json:"metric"`
	Limit  string `json:"limit"`
	Actual string `json:"actual"`
	Passed bool   `json:"passed"`
}

type Report struct {
	Scenario      string            `json:"scenario"`
	Model         string            `json:"model"`
	StartedAt     time.Time         `json:"started_at"`
	DurationS     float64           `json:"duration_s"`
	Iterations    int64             `json:"iterations"`
	Dropped       int64             `json:"dropped,omitempty"`
	Requests      int64             `json:"requests"`
	Failed        int64             `json:"failed"`
	ErrorRate     float64           `json:"error_rate"`
	RPS           float64           `json:"rps"`
	BytesReceived int64             `json:"bytes_received"`
	Latency       Latency           `json:"latency"`
	StatusCodes   map[string]int64  `json:"status_codes"`
	Errors        map[string]int64  `json:"errors"`
	PerRequest    []SeriesReport    `json:"per_request"`
	Flows         []SeriesReport    `json:"flows,omitempty"`
	Thresholds    []ThresholdResult `json:"thresholds,omitempty"`
	Passed        bool              `json:"passed"`
	Timeline      []Point           `json:"timeline"`
}

func latencyOf(h *Histogram) Latency {
	return Latency{
		Min:  us2ms(h.Min()),
		Mean: round(h.Mean()/1000, 3),
		P50:  us2ms(h.Quantile(0.50)),
		P90:  us2ms(h.Quantile(0.90)),
		P95:  us2ms(h.Quantile(0.95)),
		P99:  us2ms(h.Quantile(0.99)),
		P999: us2ms(h.Quantile(0.999)),
		Max:  us2ms(h.Max()),
	}
}

func us2ms(us int64) float64 { return round(float64(us)/1000, 3) }

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}
