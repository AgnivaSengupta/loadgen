package scenario

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func parse(t *testing.T, js string) *Scenario {
	t.Helper()
	var s Scenario
	if err := json.Unmarshal([]byte(js), &s); err != nil {
		t.Fatal(err)
	}
	return &s
}

func TestDefaults(t *testing.T) {
	s := parse(t, `{"base_url":"http://localhost:1/","requests":[{"path":"/a"},{"path":"/b","body":"x"}]}`)
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	if s.Model != ModelClosed || s.Clients != 10 || s.Duration.Duration != 10*time.Second {
		t.Fatalf("defaults: %+v", s)
	}
	if s.Requests[0].Method != "GET" || s.Requests[1].Method != "POST" || s.Requests[0].Weight != 1 {
		t.Fatalf("request defaults: %+v", s.Requests)
	}
	if s.BaseURL != "http://localhost:1" {
		t.Fatalf("trailing slash not trimmed: %s", s.BaseURL)
	}
}

func TestRateImpliesOpenModel(t *testing.T) {
	s := parse(t, `{"base_url":"http://x","rate":50,"requests":[{"path":"/"}]}`)
	if err := s.Normalize(); err != nil || s.Model != ModelOpen {
		t.Fatalf("model=%s err=%v", s.Model, err)
	}
}

func TestStagesSetDurationAndClients(t *testing.T) {
	s := parse(t, `{"base_url":"http://x","stages":[{"duration":"5s","target":10},{"duration":3,"target":40}],"requests":[{"path":"/"}]}`)
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	if s.Duration.Duration != 8*time.Second || s.Clients != 40 {
		t.Fatalf("duration=%v clients=%d", s.Duration.Duration, s.Clients)
	}
}

func TestValidationCollectsAllErrors(t *testing.T) {
	s := parse(t, `{"model":"weird","requests":[{"name":"a","path":"/rel"},{"name":"a","path":"http://h/"}],
		"flows":[{"name":"f","steps":[{"request":"nope"},{"request":"a","parallel":["a"]}]}]}`)
	err := s.Normalize()
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{`model must be`, `relative but base_url`, `duplicate name "a"`, `unknown request "nope"`, `not both`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
}

func TestFlowsGetDefaultWeightWhenNothingWeighted(t *testing.T) {
	s := parse(t, `{"base_url":"http://x","requests":[{"name":"a","path":"/"}],"flows":[{"steps":[{"request":"a"}]}]}`)
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	if s.Flows[0].Weight != 1 || s.Requests[0].Weight != 0 {
		t.Fatal("flows should be the workload; requests only used as steps")
	}
}
