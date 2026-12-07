package tui

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/NimbleMarkets/ntcharts/canvas"
	tslc "github.com/NimbleMarkets/ntcharts/linechart/timeserieslinechart"
	"github.com/agniv/loadgen/internal/report"
	"github.com/agniv/loadgen/internal/scenario"
	"github.com/agniv/loadgen/internal/stats"
	"github.com/agniv/loadgen/internal/term"
	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/lipgloss"
)

type dashRow struct {
	name   string
	flow   bool
	count  int64
	failed int64
	rps    float64
	lat    stats.Latency
}

// dash is the data behind both the live dashboard and the results view.
type dash struct {
	running, paused, manual, stopping bool
	elapsed, total                    time.Duration
	iter, maxIter, dropped            int64
	model                             string
	active, target                    float64
	rps, p50, p95, p99, errRate, max  float64
	requests, failed                  int64
	timeline                          []stats.Point
	rows                              []dashRow
	status, errors                    map[string]int64
	thresholds                        []stats.ThresholdResult
	passed                            bool
}

func (a *App) dashData() dash {
	rs := a.run
	sc := rs.sc
	d := dash{model: sc.Model, total: sc.Duration.Duration, maxIter: sc.MaxIterations}
	if rs.rep == nil {
		s := rs.eng.Status()
		l := rs.eng.Live()
		d.running, d.paused, d.manual, d.stopping = true, rs.eng.Paused(), rs.eng.Manual(), rs.stopping
		d.elapsed, d.iter, d.dropped = s.Elapsed, s.Iterations, s.Dropped
		d.active, d.target = s.Active, rs.eng.Target()
		d.rps, d.p50, d.p95, d.p99 = l.Last.RPS, l.Last.P50, l.Last.P95, l.Last.P99
		d.max = l.Latency.Max
		d.requests, d.failed = l.Total, l.Failed
		if l.Total > 0 {
			d.errRate = float64(l.Failed) / float64(l.Total)
		}
		d.timeline, d.status, d.errors = l.Timeline, l.Status, l.Errors
		for _, r := range l.Requests {
			d.rows = append(d.rows, dashRow{name: r.Name, count: r.Count, failed: r.Failed, rps: r.RPS, lat: r.Latency})
		}
		for _, r := range l.Flows {
			if r.Count > 0 {
				d.rows = append(d.rows, dashRow{name: r.Name, flow: true, count: r.Count, failed: r.Failed, rps: r.RPS, lat: r.Latency})
			}
		}
		return d
	}
	r := rs.rep
	d.elapsed = time.Duration(r.DurationS * float64(time.Second))
	d.iter, d.dropped = r.Iterations, r.Dropped
	d.rps, d.p50, d.p95, d.p99, d.max = r.RPS, r.Latency.P50, r.Latency.P95, r.Latency.P99, r.Latency.Max
	d.requests, d.failed, d.errRate = r.Requests, r.Failed, r.ErrorRate
	d.timeline, d.status, d.errors = r.Timeline, r.StatusCodes, r.Errors
	d.thresholds, d.passed = r.Thresholds, r.Passed
	if len(r.Timeline) > 0 {
		d.active = r.Timeline[len(r.Timeline)-1].Active
	}
	for _, s := range r.PerRequest {
		d.rows = append(d.rows, dashRow{name: s.Name, count: s.Count, failed: s.Failed, rps: s.RPS, lat: s.Latency})
	}
	for _, s := range r.Flows {
		d.rows = append(d.rows, dashRow{name: s.Name, flow: true, count: s.Count, failed: s.Failed, rps: s.RPS, lat: s.Latency})
	}
	return d
}

func pts(tl []stats.Point, f func(stats.Point) float64) []float64 {
	out := make([]float64, len(tl))
	for i, p := range tl {
		out[i] = f(p)
	}
	return out
}

func compact(v float64) string {
	switch {
	case v >= 1e6:
		return strconv.FormatFloat(v/1e6, 'f', 1, 64) + "M"
	case v >= 1e4:
		return strconv.FormatFloat(v/1e3, 'f', 0, 64) + "k"
	case v >= 1e3:
		return strconv.FormatFloat(v/1e3, 'f', 1, 64) + "k"
	case v >= 100 || v == math.Trunc(v):
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

func latColor(ms float64) string {
	switch {
	case ms <= 0:
		return cDim
	case ms < 100:
		return cGreen
	case ms < 500:
		return cYellow
	}
	return cRed
}

func errColor(r float64) string {
	switch {
	case r == 0:
		return cGreen
	case r < 0.01:
		return cYellow
	}
	return cRed
}

func card(title, value, color string, spark []float64, sparkColor string, w int, relative ...bool) []string {
	return box(title, "", []string{
		" " + st("1;"+color, value),
		" " + sparkline(spark, w-4, sparkColor, relative...),
	}, w, 4, false)
}

func (a *App) dashView() []string {
	d := a.dashData()
	w, h := a.w, a.h
	rs := a.run

	// header badge
	var badge string
	switch {
	case d.running && d.stopping:
		badge = st("1;30;48;5;221", " STOPPING ")
	case d.running && d.paused:
		badge = st("1;30;48;5;221", " PAUSED ")
	case d.running:
		badge = st("1;30;48;5;114", " ● RUNNING ")
	case len(d.thresholds) > 0 && d.passed:
		badge = st("1;30;48;5;114", " ✔ PASSED ")
	case len(d.thresholds) > 0:
		badge = st("1;30;48;5;203", " ✖ FAILED ")
	default:
		badge = st("1;30;48;5;81", " FINISHED ")
	}
	out := []string{a.header(badge)}

	// progress line
	frac := 0.0
	var clock string
	if d.total > 0 {
		frac = d.elapsed.Seconds() / d.total.Seconds()
		clock = fmt.Sprintf("%s / %s", fmtClock(d.elapsed), fmtClock(d.total))
	} else if d.maxIter > 0 {
		frac = float64(d.iter) / float64(d.maxIter)
		clock = fmt.Sprintf("%s / %s iterations", report.Int(d.iter), report.Int(d.maxIter))
	}
	if !d.running {
		frac = 1
	}
	load := ""
	if d.model == scenario.ModelOpen {
		load = st(cMagenta, "open") + dim(fmt.Sprintf(" · target %s/s · in flight %.0f", compact(d.target), d.active))
	} else {
		load = st(cBlue, "closed") + dim(fmt.Sprintf(" · clients %.0f/%.0f", d.active, d.target))
	}
	if !d.running {
		load = st(cBlue, d.model) + dim(fmt.Sprintf(" · %s iterations", report.Int(d.iter)))
	}
	if d.manual && d.running {
		load += st(cOrange, " · manual")
	}
	if d.dropped > 0 {
		load += st(cRed, " · dropped "+report.Int(d.dropped))
	}
	right := " " + st(cText, clock) + "  " + load + " "
	barW := max(10, w-term.Width(right)-2)
	bar := progress.New(progress.WithGradient("#5fafd7", "#87d787"), progress.WithoutPercentage(), progress.WithWidth(barW))
	out = append(out, " "+bar.ViewAs(frac)+right)

	// stat cards
	tl := d.timeline
	cards := []func(int) []string{
		func(cw int) []string {
			t := "req/s"
			if !d.running {
				t = "avg req/s"
			}
			return card(t, compact(d.rps), cAccent, pts(tl, func(p stats.Point) float64 { return p.RPS }), cAccent, cw)
		},
		func(cw int) []string {
			return card("p50", report.Ms(d.p50), latColor(d.p50), pts(tl, func(p stats.Point) float64 { return p.P50 }), cBlue, cw, true)
		},
		func(cw int) []string {
			return card("p95", report.Ms(d.p95), latColor(d.p95), pts(tl, func(p stats.Point) float64 { return p.P95 }), cBlue, cw, true)
		},
		func(cw int) []string {
			return card("p99", report.Ms(d.p99), latColor(d.p99), pts(tl, func(p stats.Point) float64 { return p.P99 }), cMagenta, cw, true)
		},
		func(cw int) []string {
			return card("errors", report.Pct(d.errRate), errColor(d.errRate), pts(tl, func(p stats.Point) float64 { return p.ErrorRate }), cRed, cw)
		},
		func(cw int) []string {
			return card("requests", report.Int(d.requests), cText, pts(tl, func(p stats.Point) float64 { return p.RPS }), cFaint, cw)
		},
		func(cw int) []string {
			t, v := "clients", fmt.Sprintf("%.0f", d.active)
			if d.model == scenario.ModelOpen {
				t = "in flight"
			}
			if !d.running {
				t, v = "max latency", report.Ms(d.max)
			}
			return card(t, v, cText, pts(tl, func(p stats.Point) float64 { return p.Active }), cFaint, cw)
		},
	}
	nc := min(len(cards), max(3, w/17))
	cw := split(w, nc, 1)
	var cblocks [][]string
	for i := 0; i < nc; i++ {
		cblocks = append(cblocks, cards[i](cw[i]))
	}
	out = append(out, hstack(1, cblocks...)...)

	// space planning
	footerH := 2
	rest := h - len(out) - footerH
	bottomH := 4
	if n := len(d.thresholds); n > 0 {
		bottomH = max(bottomH, min(n+2, 8))
	}
	rowsN := len(d.rows)
	tableH := min(rowsN+3, max(5, rest/3))
	chartH := rest - tableH - bottomH
	if chartH < 7 {
		chartH = 0
		tableH = rest - bottomH
	}
	if tableH < 4 {
		bottomH, tableH = 0, rest
	}

	if chartH > 0 {
		rpsS := []line{
			{"req/s", pts(tl, func(p stats.Point) float64 { return p.RPS }), cAccent},
			{"errors", pts(tl, func(p stats.Point) float64 { return p.RPS * p.ErrorRate }), cRed},
		}
		latS := []line{
			{"p50", pts(tl, func(p stats.Point) float64 { return p.P50 }), cBlue},
			{"p95", pts(tl, func(p stats.Point) float64 { return p.P95 }), cAccent},
			{"p99", pts(tl, func(p stats.Point) float64 { return p.P99 }), cMagenta},
		}
		rpsHint := st(cAccent, "━") + dim(" req/s ") + st(cRed, "━") + dim(" errors")
		latHint := st(cBlue, "━") + dim(" p50 ") + st(cAccent, "━") + dim(" p95 ") + st(cMagenta, "━") + dim(" p99")
		if w >= 100 {
			cws := split(w, 2, 1)
			left := box("Throughput", rpsHint, lineChart(tl, rpsS, cws[0]-2, chartH-2, compact), cws[0], chartH, false)
			right := box("Latency", latHint, lineChart(tl, latS, cws[1]-2, chartH-2, axisMs), cws[1], chartH, false)
			out = append(out, hstack(1, left, right)...)
		} else {
			h1 := chartH / 2
			out = append(out, box("Throughput", rpsHint, lineChart(tl, rpsS, w-2, h1-2, compact), w, h1, false)...)
			out = append(out, box("Latency", latHint, lineChart(tl, latS, w-2, chartH-h1-2, axisMs), w, chartH-h1, false)...)
		}
	}

	out = append(out, a.dashTable(d, w, tableH)...)

	if bottomH > 0 {
		out = append(out, dashBottom(d, w, bottomH)...)
	}

	var hints string
	if d.running {
		unit := "±1 client"
		if d.model == scenario.ModelOpen {
			unit = "±10 req/s"
		}
		hints = keyHint("↑↓", unit, "+/-", "±10%", "p", "pause", "j/k", "scroll", "q", "stop", "?", "shortcuts")
	} else {
		hints = keyHint("s", "save report", "r", "run again", "e", "edit scenario", "j/k", "scroll", "?", "shortcuts")
	}
	for len(out) < h-footerH {
		out = append(out, "")
	}
	_ = rs
	return append(out[:h-footerH], a.footer(hints)...)
}

type line struct {
	name  string
	vals  []float64
	color string // SGR code like cAccent
}

// lineChart plots per-second timeline series as braille lines with time and value axes.
func lineChart(tl []stats.Point, ls []line, w, h int, fmtY func(float64) string) []string {
	if w < 16 || h < 4 {
		return blank(w, h)
	}
	mx := 0.0
	for _, l := range ls {
		for _, v := range l.vals {
			mx = math.Max(mx, v)
		}
	}
	// ntcharts labels every yStep rows at range*i/graphHeight, so splitting the
	// plot into k equal bands of a nice step puts every label on a round value.
	k := 4
	if h-2 < 8 {
		k = 2
	}
	band := (h - 2) / k
	step := niceMax(mx / float64(k))
	at := func(s float64) time.Time { return time.Unix(int64(math.Round(s)), 0) }
	start, end := 0.0, 1.0
	if n := len(tl); n > 0 {
		start, end = tl[0].T, math.Max(tl[n-1].T, tl[0].T+1)
	}
	fg := func(c string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(c)) }
	c := tslc.New(w, band*k+2,
		tslc.WithTimeRange(at(start), at(end)),
		tslc.WithYRange(0, step*float64(k)),
		tslc.WithXYSteps(max(1, w/14), band),
		tslc.WithXLabelFormatter(func(_ int, v float64) string { return fmtClock(time.Duration(v) * time.Second) }),
		tslc.WithYLabelFormatter(func(_ int, v float64) string { return fmtY(v) }),
		tslc.WithAxesStyles(fg("238"), fg("243")),
	)
	names := make([]string, len(ls))
	for i, l := range ls {
		names[i] = l.name
		c.SetDataSetStyle(l.name, fg(strings.TrimPrefix(l.color, "38;5;")))
		for j, p := range tl {
			c.PushDataSet(l.name, tslc.TimePoint{Time: at(p.T), Value: l.vals[j]})
		}
	}
	c.DrawBrailleDataSets(names)
	// dashed gridlines and axis ticks on each labelled row, behind the data
	o := c.Origin()
	for i := band; i <= band*k; i += band {
		y := o.Y - i
		c.Canvas.SetRuneWithStyle(canvas.Point{X: o.X, Y: y}, '┤', fg("238"))
		for x := o.X + 1; x < w; x++ {
			p := canvas.Point{X: x, Y: y}
			if r := c.Canvas.Cell(p).Rune; r == 0 || r == ' ' || r == '⠀' {
				c.Canvas.SetRuneWithStyle(p, '┄', fg("236"))
			}
		}
	}
	return append(blank(w, h-(band*k+2)), strings.Split(c.View(), "\n")...)
}

// axisMs is a short latency label for chart axes (max 6 cells).
func axisMs(ms float64) string {
	switch {
	case ms <= 0:
		return "0"
	case ms < 1:
		return compact(ms*1000) + "µs"
	case ms < 1000:
		return compact(ms) + "ms"
	}
	return compact(ms/1000) + "s"
}

func fmtClock(d time.Duration) string {
	s := int(d.Round(time.Second).Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func (a *App) dashTable(d dash, w, h int) []string {
	if h < 3 {
		return nil
	}
	inner := w - 2
	numW := 9
	cols := []string{"count", "req/s", "errors", "p50", "p95", "p99", "max"}
	nameW := max(12, inner-numW*len(cols)-14)
	head := " " + term.Fit("name", nameW)
	for _, c := range cols {
		head += term.FitRight(c, numW)
	}
	head += "  share"
	body := []string{st(cFaint, head)}
	var totalReq int64
	for _, r := range d.rows {
		if !r.flow {
			totalReq += r.count
		}
	}
	visible := h - 3
	n := len(d.rows)
	a.run.tbl = max(0, min(a.run.tbl, n-visible))
	for i := a.run.tbl; i < n && len(body) <= visible; i++ {
		r := d.rows[i]
		er := 0.0
		if r.count > 0 {
			er = float64(r.failed) / float64(r.count)
		}
		name := st(cText, r.name)
		if r.flow {
			name = st(cMagenta, "⟳ ") + st(cText, r.name)
		}
		errTxt := st(cDim, "0%")
		if r.failed > 0 {
			errTxt = st(errColor(er), report.Pct(er))
		}
		line := " " + term.Fit(name, nameW) +
			term.FitRight(report.Int(r.count), numW) +
			term.FitRight(compact(r.rps), numW) +
			term.FitRight(errTxt, numW) +
			term.FitRight(st(latColor(r.lat.P50), report.Ms(r.lat.P50)), numW) +
			term.FitRight(st(latColor(r.lat.P95), report.Ms(r.lat.P95)), numW) +
			term.FitRight(st(latColor(r.lat.P99), report.Ms(r.lat.P99)), numW) +
			term.FitRight(dim(report.Ms(r.lat.Max)), numW) + "  "
		if !r.flow && totalReq > 0 {
			line += bar(float64(r.count)/float64(totalReq), 10, cAccent)
		} else if r.flow {
			line += dim("end-to-end")
		}
		body = append(body, line)
	}
	hint := fmt.Sprintf("%d endpoints", n)
	if n == 1 {
		hint = "1 endpoint"
	}
	if n > visible && visible > 0 {
		hint = fmt.Sprintf("%d–%d of %d", a.run.tbl+1, min(a.run.tbl+visible, n), n)
	}
	return box("Requests", hint, body, w, h, false)
}

func sortedCounts(m map[string]int64) ([]string, int64) {
	keys := make([]string, 0, len(m))
	var total int64
	for k, v := range m {
		keys = append(keys, k)
		total += v
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]] > m[keys[j]] || m[keys[i]] == m[keys[j]] && keys[i] < keys[j] })
	return keys, total
}

func dashBottom(d dash, w, h int) []string {
	n := 2
	if len(d.thresholds) > 0 {
		n = 3
	}
	ws := split(w, n, 1)
	if n == 3 {
		tw := min(max(46, w/3), w-40) // thresholds need room for limit + actual
		rest := split(w-tw-1, 2, 1)
		ws = []int{rest[0], rest[1], tw}
	}
	inner := h - 2

	codes, total := sortedCounts(d.status)
	var sb []string
	for _, c := range codes {
		col := cGreen
		if !strings.HasPrefix(c, "2") && !strings.HasPrefix(c, "3") {
			col = cRed
		}
		frac := float64(d.status[c]) / float64(max(total, 1))
		sb = append(sb, " "+st("1;"+col, c)+" "+bar(frac, max(4, ws[0]-26), col)+" "+term.FitRight(report.Int(d.status[c]), 9)+dim(fmt.Sprintf(" %5.1f%%", frac*100)))
	}
	if len(sb) == 0 {
		sb = []string{dim(" waiting for responses…")}
	}
	blocks := [][]string{box("Status codes", "", trim(sb, inner), ws[0], h, false)}

	errs, _ := sortedCounts(d.errors)
	var eb []string
	for _, e := range errs {
		eb = append(eb, " "+st(cRed, "✖ ")+term.Fit(st(cText, e), ws[1]-16)+term.FitRight(report.Int(d.errors[e]), 10))
	}
	if len(eb) == 0 {
		eb = []string{st(cGreen, " ✔ ") + dim("no errors")}
	} else if d.errors["connection_refused"] > 0 {
		eb = append(eb, dim(" is the server running on that port?"))
	}
	blocks = append(blocks, box("Errors", "", trim(eb, inner), ws[1], h, false))

	if n == 3 {
		var tb []string
		for _, t := range d.thresholds {
			mark := st("1;"+cGreen, "PASS")
			if !t.Passed {
				mark = st("1;"+cRed, "FAIL")
			}
			col := cGreen
			if !t.Passed {
				col = cRed
			}
			tb = append(tb, " "+mark+" "+term.Fit(st(cText, t.Metric), 11)+term.Fit(dim(t.Limit), 11)+dim("got ")+st(col, t.Actual))
		}
		blocks = append(blocks, box("Thresholds", "", trim(tb, inner), ws[2], h, false))
	}
	return hstack(1, blocks...)
}

func trim(lines []string, n int) []string {
	if len(lines) > n && n > 0 {
		more := len(lines) - n + 1
		return append(lines[:n-1], dim(fmt.Sprintf(" +%d more", more)))
	}
	return lines
}

// ---- keys -------------------------------------------------------------------

func (a *App) runKey(k term.Key) {
	rs := a.run
	eng := rs.eng
	step := func(pct bool, sign float64) {
		cur := eng.Target()
		var delta float64
		switch {
		case pct:
			delta = math.Max(1, math.Round(cur*0.1))
		case rs.sc.Model == scenario.ModelOpen:
			delta = 10
		default:
			delta = 1
		}
		eng.SetTarget(cur + sign*delta)
		unit := "clients"
		if rs.sc.Model == scenario.ModelOpen {
			unit = "req/s"
		}
		a.setStatus(false, "target %s %s", compact(eng.Target()), unit)
	}
	switch {
	case k.Is('q') || k.Code == term.KEsc || k.IsCtrl('c'):
		a.stopRun()
	case k.Is('?'):
		a.modal = a.helpModal()
	case k.Is('p') || k.Is(' '):
		eng.SetPaused(!eng.Paused())
		if eng.Paused() {
			a.setStatus(false, "paused: no new iterations are started")
		} else {
			a.setStatus(false, "resumed")
		}
	case k.Code == term.KUp:
		step(false, 1)
	case k.Code == term.KDown:
		step(false, -1)
	case k.Is('+') || k.Is('='):
		step(true, 1)
	case k.Is('-') || k.Is('_'):
		step(true, -1)
	case k.Is('j') || k.Code == term.KPgDn:
		rs.tbl++
	case k.Is('k') || k.Code == term.KPgUp:
		rs.tbl = max(0, rs.tbl-1)
	}
}

func (a *App) resultsKey(k term.Key) {
	switch {
	case k.Is('q') || k.IsCtrl('c'):
		a.requestQuit()
	case k.Is('s') || k.IsCtrl('s'):
		a.saveReport()
	case k.Is('r'):
		a.startRun()
	case k.Is('e') || k.Code == term.KEsc:
		a.scr = scrEditor
	case k.Is('j') || k.Code == term.KDown || k.Code == term.KPgDn:
		a.run.tbl++
	case k.Is('k') || k.Code == term.KUp || k.Code == term.KPgUp:
		a.run.tbl = max(0, a.run.tbl-1)
	case k.Is('?'):
		a.modal = a.helpModal()
	}
}
