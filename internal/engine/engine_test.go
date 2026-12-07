package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agniv/loadgen/internal/scenario"
)

func load(t *testing.T, js string) *scenario.Scenario {
	t.Helper()
	var sc scenario.Scenario
	if err := json.Unmarshal([]byte(js), &sc); err != nil {
		t.Fatal(err)
	}
	if err := sc.Normalize(); err != nil {
		t.Fatal(err)
	}
	return &sc
}

func TestFlowExtractsAndRunsParallelSteps(t *testing.T) {
	var authed, unauthed atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			w.Write([]byte(`{"token":"secret","user":{"id":9}}`))
		default:
			if r.Header.Get("Authorization") == "Bearer secret" && strings.HasSuffix(r.URL.Path, "/9") {
				authed.Add(1)
			} else {
				unauthed.Add(1)
			}
		}
	}))
	defer srv.Close()

	sc := load(t, `{
		"base_url": "`+srv.URL+`", "clients": 4, "max_iterations": 50,
		"requests": [
			{"name": "login", "method": "POST", "path": "/login"},
			{"name": "a", "path": "/a/{{var.uid}}", "headers": {"Authorization": "Bearer {{var.tok}}"}},
			{"name": "b", "path": "/b/{{var.uid}}", "headers": {"Authorization": "Bearer {{var.tok}}"}}
		],
		"flows": [{"name": "f", "steps": [
			{"request": "login", "extract": {"tok": "$.token", "uid": "$.user.id"}},
			{"parallel": ["a", "b"]}
		]}]
	}`)
	e, err := New(sc)
	if err != nil {
		t.Fatal(err)
	}
	rep := e.Run(context.Background())
	if rep.Iterations != 50 || rep.Requests != 150 || rep.Failed != 0 {
		t.Fatalf("iterations=%d requests=%d failed=%d", rep.Iterations, rep.Requests, rep.Failed)
	}
	if authed.Load() != 100 || unauthed.Load() != 0 {
		t.Fatalf("authed=%d unauthed=%d", authed.Load(), unauthed.Load())
	}
	if len(rep.Flows) != 1 || rep.Flows[0].Count != 50 {
		t.Fatalf("flows: %+v", rep.Flows)
	}
}

func TestOpenModelHoldsRate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond) // slower than the arrival interval: open model must not wait
	}))
	defer srv.Close()
	sc := load(t, `{"base_url": "`+srv.URL+`", "rate": 200, "duration": "1s", "requests": [{"path": "/"}]}`)
	e, err := New(sc)
	if err != nil {
		t.Fatal(err)
	}
	rep := e.Run(context.Background())
	if rep.Requests < 190 || rep.Requests > 210 {
		t.Fatalf("expected ~200 requests at 200/s for 1s, got %d", rep.Requests)
	}
	if rep.Latency.P50 < 20 {
		t.Fatalf("p50 %.2fms should include the 20ms server time", rep.Latency.P50)
	}
}

func TestWeightedMix(t *testing.T) {
	var a, b atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a" {
			a.Add(1)
		} else {
			b.Add(1)
		}
	}))
	defer srv.Close()
	sc := load(t, `{"base_url": "`+srv.URL+`", "clients": 8, "max_iterations": 4000,
		"requests": [{"path": "/a", "weight": 80}, {"path": "/b", "weight": 20}]}`)
	e, _ := New(sc)
	e.Run(context.Background())
	share := float64(a.Load()) / 4000
	if share < 0.77 || share > 0.83 {
		t.Fatalf("/a share %.3f, want ~0.80", share)
	}
}

func TestUnexpectedStatusIsAFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	sc := load(t, `{"base_url": "`+srv.URL+`", "clients": 2, "max_iterations": 10,
		"requests": [{"path": "/", "expect_status": [200]}]}`)
	e, _ := New(sc)
	rep := e.Run(context.Background())
	if rep.Failed != 10 || rep.Errors["unexpected_status"] != 10 || rep.StatusCodes["201"] != 10 {
		t.Fatalf("failed=%d errors=%v codes=%v", rep.Failed, rep.Errors, rep.StatusCodes)
	}
}

func TestLiveControls(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(5 * time.Millisecond)
	}))
	defer srv.Close()
	sc := load(t, `{"base_url": "`+srv.URL+`", "clients": 2, "duration": "2s", "requests": [{"path": "/"}]}`)
	e, _ := New(sc)
	done := make(chan struct{})
	go func() { e.Run(context.Background()); close(done) }()

	time.Sleep(300 * time.Millisecond)
	e.SetTarget(8) // spawn more workers mid-run
	time.Sleep(300 * time.Millisecond)
	if got := e.Status().Active; got != 8 {
		t.Fatalf("active clients after raising target: %v", got)
	}
	e.SetPaused(true)
	time.Sleep(200 * time.Millisecond) // let in-flight requests finish
	before := hits.Load()
	time.Sleep(300 * time.Millisecond)
	if hits.Load() != before {
		t.Fatal("requests continued while paused")
	}
	e.SetPaused(false)
	e.SetTarget(1)
	time.Sleep(200 * time.Millisecond)
	if got := e.Status().Active; got != 1 {
		t.Fatalf("active clients after lowering target: %v", got)
	}
	<-done
}
