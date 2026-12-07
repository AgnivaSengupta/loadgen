package main

import (
	"net/http"
	"testing"
)

func TestDemoScenarioServesItself(t *testing.T) {
	sc, err := demoScenario()
	if err != nil {
		t.Fatal(err)
	}
	if err := sc.Normalize(); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(sc.BaseURL + "/products/1")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
}
