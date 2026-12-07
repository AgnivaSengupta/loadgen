package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agniv/loadgen/internal/engine"
	"github.com/agniv/loadgen/internal/report"
	"github.com/agniv/loadgen/internal/scenario"
	"github.com/agniv/loadgen/internal/term"
)

var sizes = [][2]int{{20, 5}, {40, 12}, {60, 18}, {80, 24}, {100, 30}, {120, 40}, {200, 60}}

func checkFrame(t *testing.T, name string, a *App) {
	t.Helper()
	lines := a.view()
	if len(lines) != a.h {
		t.Fatalf("%s %dx%d: %d lines", name, a.w, a.h, len(lines))
	}
	for i, l := range lines {
		if got := term.Width(l); got != a.w {
			t.Fatalf("%s %dx%d: line %d is %d cells wide: %q", name, a.w, a.h, i, got, l)
		}
	}
}

func testScenario(t *testing.T, url string) *scenario.Scenario {
	var sc scenario.Scenario
	js := `{"name":"t","base_url":"` + url + `","clients":3,"max_iterations":60,
	  "requests":[{"name":"login","method":"POST","path":"/login","body":"{\"u\":\"{{uuid}}\"}"},
	    {"name":"a","path":"/a/{{randInt 1 9}}","weight":3},{"name":"b","path":"/b"}],
	  "flows":[{"name":"f","weight":1,"steps":[{"request":"login","extract":{"tok":"$.token"}},{"parallel":["a","b"],"think_time":"1ms"}]}],
	  "thresholds":{"p99":"1us","error_rate":0.5}}`
	if err := json.Unmarshal([]byte(js), &sc); err != nil {
		t.Fatal(err)
	}
	return &sc
}

func TestEveryScreenFitsEverySize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/b" {
			w.WriteHeader(503)
		}
		w.Write([]byte(`{"token":"x"}`))
	}))
	defer srv.Close()
	sc := testScenario(t, srv.URL)
	a := &App{draft: sc, path: "t.json", events: make(chan func(), 8)}

	for _, sz := range sizes {
		a.w, a.h = sz[0], sz[1]
		a.scr = scrEditor
		for focus := 0; focus < 3; focus++ {
			a.ed.focus = focus
			checkFrame(t, "editor", a)
		}
		a.ed.focus = panelSettings
		a.ed.inline = &inlineEdit{idx: 1, in: newInput("http://example.com/very/long/value/that/needs/scrolling")}
		checkFrame(t, "inline", a)
		a.ed.inline = nil
		a.openRequestForm(1)
		checkFrame(t, "request form", a)
		a.ed.form = nil
		a.openFlowForm(0)
		checkFrame(t, "flow form", a)
		a.ed.form = nil
		a.modal = a.helpModal()
		checkFrame(t, "help", a)
		a.modal = &confirmModal{title: "x", lines: []string{"delete?"}, yes: "y", onYes: func() {}}
		checkFrame(t, "confirm", a)
		a.modal = nil
	}

	// live dashboard before and during a run, then results
	run := sc.Clone()
	if err := run.Normalize(); err != nil {
		t.Fatal(err)
	}
	eng, err := engine.New(run)
	if err != nil {
		t.Fatal(err)
	}
	a.run = &runState{eng: eng, sc: run}
	a.scr = scrRun
	for _, sz := range sizes {
		a.w, a.h = sz[0], sz[1]
		checkFrame(t, "dashboard (not started)", a)
	}
	rep := eng.Run(context.Background())
	for _, sz := range sizes {
		a.w, a.h = sz[0], sz[1]
		checkFrame(t, "dashboard (finished, live view)", a)
	}
	report.Check(rep, run.Thresholds)
	a.run.rep = rep
	a.scr = scrResults
	for _, sz := range sizes {
		a.w, a.h = sz[0], sz[1]
		checkFrame(t, "results", a)
	}
	if rep.Passed || rep.Errors["unexpected_status"] == 0 {
		t.Fatalf("expected failed thresholds and 503s: %+v", rep.Errors)
	}
}
