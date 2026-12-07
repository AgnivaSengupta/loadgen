package tui

import (
	"testing"
	"time"
)

func TestStepsRoundTrip(t *testing.T) {
	src := "login{token=$.data.items[0].tok, uid=$.user.id} > [cart, recs] ~200ms > checkout"
	steps, err := parseSteps(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 3 || steps[0].Extract["token"] != "$.data.items[0].tok" || len(steps[1].Parallel) != 2 ||
		steps[1].ThinkTime.Duration != 200*time.Millisecond || steps[2].Request != "checkout" {
		t.Fatalf("%+v", steps)
	}
	back, _ := parseSteps(formatSteps(steps))
	if formatSteps(back) != formatSteps(steps) {
		t.Fatalf("round trip: %q vs %q", formatSteps(back), formatSteps(steps))
	}
	for _, bad := range []string{"", "[a, b", "login{token}", "two words"} {
		if _, err := parseSteps(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func TestThresholdsAndStages(t *testing.T) {
	th, err := parseThresholds("p95<200ms p99<1s errors<1% rps>150")
	if err != nil {
		t.Fatal(err)
	}
	if th.P95.Duration != 200*time.Millisecond || *th.ErrorRate != 0.01 || th.MinRPS != 150 {
		t.Fatalf("%+v", th)
	}
	if got := formatThresholds(th); got != "p95<200ms p99<1s errors<1% rps>150" {
		t.Fatalf("format: %q", got)
	}
	st, err := parseStages("10s:100, 1m:100, 5:0")
	if err != nil || len(st) != 3 || st[1].Duration.Duration != time.Minute || st[2].Duration.Duration != 5*time.Second {
		t.Fatalf("%v %+v", err, st)
	}
	if formatStages(st) != "10s:100, 1m:100, 5s:0" {
		t.Fatal(formatStages(st))
	}
	h, err := parseHeaders("Content-Type: application/json | Authorization: Bearer x:y")
	if err != nil || h["Authorization"] != "Bearer x:y" || formatHeaders(h) != "Authorization: Bearer x:y | Content-Type: application/json" {
		t.Fatalf("%v %v", err, h)
	}
}
