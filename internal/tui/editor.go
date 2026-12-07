package tui

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"

	"github.com/agniv/loadgen/internal/scenario"
	"github.com/agniv/loadgen/internal/term"
	"github.com/agniv/loadgen/internal/tmpl"
)

const (
	panelSettings = iota
	panelRequests
	panelFlows
)

type editor struct {
	focus  int
	sel    [3]int
	off    [3]int
	inline *inlineEdit
	form   *form
}

type inlineEdit struct {
	idx int
	in  *input
}

// ---- settings ---------------------------------------------------------------

type setting struct {
	label  string
	value  string
	edit   string             // initial text when editing
	set    func(string) error // text setting
	toggle func()             // toggle setting
	hint   string
}

func (a *App) settings() []setting {
	sc := a.draft
	durVal := func(d scenario.Duration, zero string) string {
		if d.Duration <= 0 {
			return dim(zero)
		}
		return fmtDur(d.Duration)
	}
	var out []setting
	out = append(out,
		setting{label: "Name", value: sc.Name, edit: sc.Name, set: func(s string) error { sc.Name = s; return nil }},
		setting{label: "Base URL", value: orDim(sc.BaseURL, "none: use full URLs"), edit: sc.BaseURL,
			hint: "e.g. http://localhost:8080", set: func(s string) error { sc.BaseURL = strings.TrimSpace(s); return nil }},
		setting{label: "Model", value: modelLabel(sc), toggle: func() {
			if effModel(sc) == scenario.ModelOpen {
				sc.Model = scenario.ModelClosed
				if sc.Clients == 0 {
					sc.Clients = 10
				}
			} else {
				sc.Model = scenario.ModelOpen
				if sc.Rate == 0 {
					sc.Rate = 100
				}
			}
		}},
	)
	if effModel(sc) == scenario.ModelOpen {
		rv := num(sc.Rate) + dim(" iterations/s")
		if len(sc.Stages) > 0 {
			rv = dim("set by stages")
		}
		out = append(out, setting{label: "Rate", value: rv, edit: num(sc.Rate),
			hint: "iterations started per second", set: func(s string) error {
				f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
				if err != nil || f <= 0 {
					return fmt.Errorf("rate must be a number > 0")
				}
				sc.Rate = f
				return nil
			}})
	} else {
		cv := strconv.Itoa(sc.Clients) + dim(" virtual users")
		if len(sc.Stages) > 0 {
			cv = dim("set by stages")
		}
		out = append(out, setting{label: "Clients", value: cv, edit: strconv.Itoa(sc.Clients),
			hint: "concurrent virtual users", set: func(s string) error {
				n, err := strconv.Atoi(strings.TrimSpace(s))
				if err != nil || n <= 0 {
					return fmt.Errorf("clients must be a whole number > 0")
				}
				sc.Clients = n
				return nil
			}})
	}
	durZero := "10s (default)"
	if sc.MaxIterations > 0 {
		durZero = "until max iterations"
	}
	if len(sc.Stages) > 0 {
		durZero = "set by stages"
	}
	out = append(out,
		setting{label: "Duration", value: durVal(sc.Duration, durZero), edit: fmtDurOrEmpty(sc.Duration),
			hint: "e.g. 30s, 2m", set: func(s string) error { return setDur(&sc.Duration, s) }},
		setting{label: "Max iterations", value: orDim(int64Str(sc.MaxIterations), "unlimited"), edit: int64Str(sc.MaxIterations),
			hint: "stop after N iterations (empty = unlimited)", set: func(s string) error {
				s = strings.TrimSpace(s)
				if s == "" {
					sc.MaxIterations = 0
					return nil
				}
				n, err := strconv.ParseInt(s, 10, 64)
				if err != nil || n < 0 {
					return fmt.Errorf("max iterations must be a whole number")
				}
				sc.MaxIterations = n
				return nil
			}},
		setting{label: "Stages", value: orDim(formatStages(sc.Stages), "none"), edit: formatStages(sc.Stages),
			hint: "ramp: DURATION:TARGET, …  e.g. 10s:50, 30s:50, 5s:0", set: func(s string) error {
				st, err := parseStages(s)
				if err != nil {
					return err
				}
				sc.Stages = st
				return nil
			}},
	)
	if effModel(sc) == scenario.ModelClosed {
		out = append(out, setting{label: "Think time", value: durVal(sc.ThinkTime, "none"), edit: fmtDurOrEmpty(sc.ThinkTime),
			hint: "pause between a client's iterations", set: func(s string) error { return setDur(&sc.ThinkTime, s) }})
	}
	out = append(out,
		setting{label: "Timeout", value: durVal(sc.Timeout, "10s (default)"), edit: fmtDurOrEmpty(sc.Timeout),
			hint: "per request", set: func(s string) error { return setDur(&sc.Timeout, s) }},
		setting{label: "Headers", value: orDim(formatHeaders(sc.Headers), "none"), edit: formatHeaders(sc.Headers),
			hint: "sent with every request: Key: Value | Key: Value", set: func(s string) error {
				h, err := parseHeaders(s)
				if err == nil {
					sc.Headers = h
				}
				return err
			}},
		setting{label: "Data file", value: orDim(dataFile(sc), "none"), edit: dataFile(sc),
			hint: "CSV with a header row → {{data.column}}", set: func(s string) error {
				s = strings.TrimSpace(s)
				if s == "" {
					sc.Data = nil
				} else {
					sc.Data = &scenario.DataSource{File: s}
				}
				return nil
			}},
		setting{label: "Thresholds", value: orDim(formatThresholds(sc.Thresholds), "none"), edit: formatThresholds(sc.Thresholds),
			hint: "e.g. p95<200ms p99<500ms errors<1% rps>100", set: func(s string) error {
				t, err := parseThresholds(s)
				if err == nil {
					sc.Thresholds = t
				}
				return err
			}},
		setting{label: "HTTP/2", value: onOff(sc.HTTP.HTTP2), toggle: func() { sc.HTTP.HTTP2 = !sc.HTTP.HTTP2 }},
		setting{label: "Keep-alive", value: onOff(!sc.HTTP.DisableKeepAlive), toggle: func() { sc.HTTP.DisableKeepAlive = !sc.HTTP.DisableKeepAlive }},
		setting{label: "Verify TLS", value: onOff(!sc.HTTP.InsecureTLS), toggle: func() { sc.HTTP.InsecureTLS = !sc.HTTP.InsecureTLS }},
	)
	return out
}

func effModel(sc *scenario.Scenario) string {
	m := strings.ToLower(sc.Model)
	if m == "" {
		if sc.Rate > 0 {
			return scenario.ModelOpen
		}
		return scenario.ModelClosed
	}
	return m
}

func modelLabel(sc *scenario.Scenario) string {
	if effModel(sc) == scenario.ModelOpen {
		return st(cMagenta, "open") + dim("  fixed arrival rate")
	}
	return st(cBlue, "closed") + dim("  N users in a loop")
}

func onOff(b bool) string {
	if b {
		return st(cGreen, "on")
	}
	return st(cDim, "off")
}

func orDim(s, zero string) string {
	if s == "" {
		return dim(zero)
	}
	return s
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func int64Str(n int64) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

func fmtDurOrEmpty(d scenario.Duration) string {
	if d.Duration <= 0 {
		return ""
	}
	return fmtDur(d.Duration)
}

func setDur(d *scenario.Duration, s string) error {
	v, err := parseDur(s)
	if err != nil {
		return err
	}
	if v < 0 {
		return fmt.Errorf("duration must not be negative")
	}
	d.Duration = v
	return nil
}

func dataFile(sc *scenario.Scenario) string {
	if sc.Data == nil {
		return ""
	}
	return sc.Data.File
}

// shares returns each request's and flow's share of iterations, mirroring
// scenario.Normalize's default weights.
func shares(sc *scenario.Scenario) (req, flow []float64) {
	req = make([]float64, len(sc.Requests))
	flow = make([]float64, len(sc.Flows))
	total := 0.0
	for _, r := range sc.Requests {
		total += r.Weight
	}
	for _, f := range sc.Flows {
		total += f.Weight
	}
	wr := func(i int) float64 { return sc.Requests[i].Weight }
	wf := func(i int) float64 { return sc.Flows[i].Weight }
	if total == 0 {
		if len(sc.Flows) > 0 {
			wf = func(int) float64 { return 1 }
			wr = func(int) float64 { return 0 }
			total = float64(len(sc.Flows))
		} else {
			wr = func(int) float64 { return 1 }
			total = float64(len(sc.Requests))
		}
	}
	if total == 0 {
		return
	}
	for i := range req {
		req[i] = wr(i) / total
	}
	for i := range flow {
		flow[i] = wf(i) / total
	}
	return
}

// ---- view -------------------------------------------------------------------

func (a *App) editorView() []string {
	w, h := a.w, a.h
	out := []string{a.header(st(cFaint, "editor"))}
	bodyH := h - 3
	ed := &a.ed

	var hints string
	switch {
	case ed.form != nil:
		hints = keyHint("↑↓", "field", "←→", "choice", "enter", "save", "esc", "cancel")
	case ed.inline != nil:
		hints = keyHint("enter", "apply", "esc", "cancel", "ctrl+u", "clear")
	case ed.focus == panelSettings:
		hints = keyHint("enter", "edit", "tab", "panel", "r", "run", "s", "save", "a", "add request", "?", "shortcuts")
	default:
		hints = keyHint("enter", "edit", "a", "request", "f", "flow", "c", "copy", "d", "delete", "+/-", "weight", "r", "run", "s", "save")
	}

	var body []string
	if w >= 110 {
		lw := min(56, w*2/5)
		rw := w - lw - 1
		left := a.settingsBox(lw, bodyH)
		reqH := bodyH * 3 / 5
		if len(a.draft.Flows) == 0 && ed.focus != panelFlows {
			reqH = bodyH - 6
		}
		right := append(a.requestsBox(rw, reqH), a.flowsBox(rw, bodyH-reqH)...)
		body = hstack(1, left, right)
	} else {
		sh := min(len(a.settings())+2, bodyH/2)
		rh := (bodyH - sh) * 3 / 5
		body = append(a.settingsBox(w, sh), a.requestsBox(w, rh)...)
		body = append(body, a.flowsBox(w, bodyH-sh-rh)...)
	}
	out = append(out, body...)
	out = append(out, a.footer(hints)...)
	if ed.form != nil {
		return overlay(out, ed.form.view(a), w, h)
	}
	return out
}

func (a *App) settingsBox(w, h int) []string {
	ed := &a.ed
	items := a.settings()
	ed.sel[panelSettings] = min(ed.sel[panelSettings], len(items)-1)
	focused := ed.focus == panelSettings && ed.form == nil
	visible := h - 2
	hintLine := ""
	if focused && ed.inline == nil {
		if it := items[ed.sel[panelSettings]]; it.hint != "" {
			visible--
			hintLine = " " + st(cFaint, "↳ ") + dim(it.hint)
		}
	}
	if ed.inline != nil {
		visible--
		hintLine = " " + st(cFaint, "↳ ") + dim(items[ed.inline.idx].hint)
	}
	ed.off[panelSettings] = scrollWindow(ed.sel[panelSettings], ed.off[panelSettings], visible, len(items))
	labelW := 16
	var body []string
	for i := ed.off[panelSettings]; i < len(items) && len(body) < visible; i++ {
		it := items[i]
		sel := focused && i == ed.sel[panelSettings]
		var line string
		if ed.inline != nil && ed.inline.idx == i {
			line = " " + st(cAccent, "› ") + term.Fit(st("1;"+cText, it.label), labelW) + ed.inline.in.view(w-labelW-6, true)
		} else {
			marker := "  "
			if sel {
				marker = st(cAccent, "› ")
			}
			val := it.value
			if it.toggle != nil {
				val += dim("  ⇄")
			}
			line = " " + marker + term.Fit(st(cDim, it.label), labelW) + val
			if sel {
				line = withBG(term.Fit(line, w-2), bgSel)
			}
		}
		body = append(body, line)
	}
	if hintLine != "" {
		for len(body) < visible {
			body = append(body, "")
		}
		body = append(body, hintLine)
	}
	return box("Run settings", "", body, w, h, focused || ed.inline != nil)
}

func (a *App) requestsBox(w, h int) []string {
	ed := &a.ed
	sc := a.draft
	focused := ed.focus == panelRequests && ed.form == nil
	reqShare, _ := shares(sc)
	n := len(sc.Requests)
	ed.sel[panelRequests] = max(0, min(ed.sel[panelRequests], n-1))
	visible := h - 3
	ed.off[panelRequests] = scrollWindow(ed.sel[panelRequests], ed.off[panelRequests], visible, n)

	inner := w - 2
	nameW, methW, wW, shareW := 18, 7, 6, 16
	pathW := max(inner-nameW-methW-wW-shareW-6, 8)
	head := " " + term.Fit("name", nameW) + " " + term.Fit("method", methW) + " " + term.Fit("path / url", pathW) +
		" " + term.FitRight("weight", wW) + "  " + term.Fit("share", shareW)
	body := []string{st(cFaint, head)}
	used := usedInFlows(sc)
	for i := ed.off[panelRequests]; i < n && len(body) <= visible; i++ {
		r := sc.Requests[i]
		m := r.Method
		if m == "" {
			m = "GET"
			if r.Body != "" || r.BodyFile != "" {
				m = "POST"
			}
		}
		share := ""
		if reqShare[i] > 0 {
			share = bar(reqShare[i], 10, cAccent) + " " + term.FitRight(fmt.Sprintf("%.0f%%", reqShare[i]*100), 4)
		} else if used[r.Name] {
			share = dim("flow step")
		} else {
			share = st(cYellow, "unused")
		}
		weight := num(r.Weight)
		if r.Weight == 0 {
			weight = dim("–")
		}
		line := " " + term.Fit(st("1;"+cText, r.Name), nameW) + " " + term.Fit(st(methodColor(m), m), methW) + " " +
			term.Fit(r.Path, pathW) + " " + term.FitRight(weight, wW) + "  " + share
		if focused && i == ed.sel[panelRequests] {
			line = withBG(term.Fit(line, inner), bgSel)
		}
		body = append(body, line)
	}
	if n == 0 {
		body = append(body, dim(" no requests yet: press a to add one"))
	}
	return box("Requests", fmt.Sprintf("%d", n), body, w, h, focused)
}

func usedInFlows(sc *scenario.Scenario) map[string]bool {
	m := map[string]bool{}
	for _, f := range sc.Flows {
		for _, s := range f.Steps {
			if s.Request != "" {
				m[s.Request] = true
			}
			for _, p := range s.Parallel {
				m[p] = true
			}
		}
	}
	return m
}

func methodColor(m string) string {
	switch m {
	case "GET", "HEAD":
		return cGreen
	case "POST":
		return cYellow
	case "PUT", "PATCH":
		return cBlue
	case "DELETE":
		return cRed
	}
	return cDim
}

func stepsPretty(steps []scenario.Step) string {
	parts := make([]string, len(steps))
	for i, s := range steps {
		if s.Request != "" {
			parts[i] = s.Request
		} else {
			parts[i] = st(cMagenta, "[") + strings.Join(s.Parallel, st(cMagenta, " ∥ ")) + st(cMagenta, "]")
		}
		if len(s.Extract) > 0 {
			parts[i] += st(cOrange, "⇢")
		}
		if s.ThinkTime.Duration > 0 {
			parts[i] += dim(" ~" + fmtDur(s.ThinkTime.Duration))
		}
	}
	return strings.Join(parts, st(cFaint, " → "))
}

func (a *App) flowsBox(w, h int) []string {
	ed := &a.ed
	sc := a.draft
	focused := ed.focus == panelFlows && ed.form == nil
	_, flowShare := shares(sc)
	n := len(sc.Flows)
	ed.sel[panelFlows] = max(0, min(ed.sel[panelFlows], n-1))
	visible := h - 3
	ed.off[panelFlows] = scrollWindow(ed.sel[panelFlows], ed.off[panelFlows], visible, n)
	inner := w - 2
	nameW, wW, shareW := 18, 6, 16
	stepsW := max(inner-nameW-wW-shareW-5, 8)
	body := []string{st(cFaint, " "+term.Fit("name", nameW)+" "+term.Fit("steps   → in order · [∥] parallel · ⇢ extract", stepsW)+
		" "+term.FitRight("weight", wW)+"  share")}
	for i := ed.off[panelFlows]; i < n && len(body) <= visible; i++ {
		f := sc.Flows[i]
		share := bar(flowShare[i], 10, cMagenta) + " " + term.FitRight(fmt.Sprintf("%.0f%%", flowShare[i]*100), 4)
		weight := num(f.Weight)
		if f.Weight == 0 {
			weight = dim("–")
		}
		line := " " + term.Fit(st("1;"+cText, f.Name), nameW) + " " + term.Fit(stepsPretty(f.Steps), stepsW) + " " +
			term.FitRight(weight, wW) + "  " + share
		if focused && i == ed.sel[panelFlows] {
			line = withBG(term.Fit(line, inner), bgSel)
		}
		body = append(body, line)
	}
	if n == 0 {
		body = append(body, dim(" no flows: press f to chain requests (e.g. login → [cart ∥ recs] → checkout)"))
	}
	return box("Flows", fmt.Sprintf("%d", n), body, w, h, focused)
}

// ---- keys -------------------------------------------------------------------

func (a *App) editorKey(k term.Key) {
	ed := &a.ed
	if ed.form != nil {
		ed.form.key(a, k)
		return
	}
	if ed.inline != nil {
		switch {
		case k.Code == term.KEnter:
			items := a.settings()
			if err := items[ed.inline.idx].set(ed.inline.in.String()); err != nil {
				a.setStatus(true, "%v", err)
				return
			}
			a.dirty = true
			ed.inline = nil
		case k.Code == term.KEsc:
			ed.inline = nil
		default:
			ed.inline.in.key(k)
		}
		return
	}

	sc := a.draft
	count := []int{len(a.settings()), len(sc.Requests), len(sc.Flows)}
	sel := &ed.sel[ed.focus]
	move := func(d int) { *sel = max(0, min(*sel+d, count[ed.focus]-1)) }

	switch {
	case k.IsCtrl('c') || k.Is('q'):
		a.requestQuit()
	case k.Code == term.KTab:
		ed.focus = (ed.focus + 1) % 3
	case k.Code == term.KBackTab:
		ed.focus = (ed.focus + 2) % 3
	case k.Code == term.KUp || k.Is('k'):
		move(-1)
	case k.Code == term.KDown || k.Is('j'):
		move(1)
	case k.Code == term.KPgUp:
		move(-10)
	case k.Code == term.KPgDn:
		move(10)
	case k.Code == term.KHome || k.Is('g'):
		*sel = 0
	case k.Code == term.KEnd || k.Is('G'):
		*sel = max(0, count[ed.focus]-1)
	case k.Is('?'):
		a.modal = a.helpModal()
	case k.Is('r') || k.IsCtrl('r'):
		a.startRun()
	case k.Is('s') || k.IsCtrl('s'):
		if a.path == "" {
			a.promptSave(nil)
		} else if err := a.saveScenario(a.path); err != nil {
			a.setStatus(true, "%v", err)
		}
	case k.Is('S'):
		a.promptSave(nil)
	case k.Is('v'):
		c := a.draft.Clone()
		if err := c.Normalize(); err != nil {
			a.modal = &messageModal{title: "Scenario has problems", lines: strings.Split(err.Error(), "\n"), isErr: true}
		} else {
			a.setStatus(false, "scenario is valid")
		}
	case k.Is('a'):
		ed.focus = panelRequests
		a.openRequestForm(-1)
	case k.Is('f'):
		ed.focus = panelFlows
		a.openFlowForm(-1)
	case k.Code == term.KEnter || k.Is(' ') || k.Is('e'):
		a.editSelected(k.Is(' '))
	case k.Code == term.KLeft || k.Code == term.KRight:
		if ed.focus == panelSettings {
			if it := a.settings()[*sel]; it.toggle != nil {
				it.toggle()
				a.dirty = true
			}
		}
	case k.Is('+') || k.Is('='):
		a.bumpWeight(5)
	case k.Is('-') || k.Is('_'):
		a.bumpWeight(-5)
	case k.Is('c'):
		a.duplicate()
	case k.Is('d') || k.Code == term.KDelete:
		a.deleteSelected()
	}
}

func (a *App) editSelected(spaceOnly bool) {
	ed := &a.ed
	switch ed.focus {
	case panelSettings:
		items := a.settings()
		it := items[ed.sel[panelSettings]]
		if it.toggle != nil {
			it.toggle()
			a.dirty = true
		} else if !spaceOnly {
			ed.inline = &inlineEdit{idx: ed.sel[panelSettings], in: newInput(it.edit)}
		}
	case panelRequests:
		if len(a.draft.Requests) > 0 && !spaceOnly {
			a.openRequestForm(ed.sel[panelRequests])
		}
	case panelFlows:
		if len(a.draft.Flows) > 0 && !spaceOnly {
			a.openFlowForm(ed.sel[panelFlows])
		}
	}
}

func (a *App) bumpWeight(d float64) {
	ed := &a.ed
	sc := a.draft
	var w *float64
	switch {
	case ed.focus == panelRequests && len(sc.Requests) > 0:
		w = &sc.Requests[ed.sel[panelRequests]].Weight
	case ed.focus == panelFlows && len(sc.Flows) > 0:
		w = &sc.Flows[ed.sel[panelFlows]].Weight
	default:
		return
	}
	*w = max(0, *w+d)
	a.dirty = true
}

func uniqueName(base string, exists func(string) bool) string {
	if !exists(base) {
		return base
	}
	for i := 2; ; i++ {
		n := fmt.Sprintf("%s-%d", base, i)
		if !exists(n) {
			return n
		}
	}
}

func (a *App) duplicate() {
	ed := &a.ed
	sc := a.draft
	switch {
	case ed.focus == panelRequests && len(sc.Requests) > 0:
		i := ed.sel[panelRequests]
		c := sc.Clone().Requests[i]
		c.Name = uniqueName(c.Name+"-copy", func(n string) bool { return sc.RequestIndex(n) >= 0 })
		sc.Requests = append(sc.Requests[:i+1], append([]scenario.Request{c}, sc.Requests[i+1:]...)...)
		ed.sel[panelRequests] = i + 1
	case ed.focus == panelFlows && len(sc.Flows) > 0:
		i := ed.sel[panelFlows]
		c := sc.Clone().Flows[i]
		c.Name = uniqueName(c.Name+"-copy", func(n string) bool { return flowIndex(sc, n) >= 0 })
		sc.Flows = append(sc.Flows[:i+1], append([]scenario.Flow{c}, sc.Flows[i+1:]...)...)
		ed.sel[panelFlows] = i + 1
	default:
		return
	}
	a.dirty = true
}

func flowIndex(sc *scenario.Scenario, name string) int {
	for i, f := range sc.Flows {
		if f.Name == name {
			return i
		}
	}
	return -1
}

func (a *App) deleteSelected() {
	ed := &a.ed
	sc := a.draft
	switch {
	case ed.focus == panelRequests && len(sc.Requests) > 0:
		i := ed.sel[panelRequests]
		name := sc.Requests[i].Name
		msg := []string{"Delete request " + bold(name) + "?"}
		if usedInFlows(sc)[name] {
			msg = append(msg, st(cYellow, "It is used as a flow step; those flows will fail validation."))
		}
		a.modal = &confirmModal{title: "Delete request", lines: msg, yes: "delete", onYes: func() {
			sc.Requests = append(sc.Requests[:i], sc.Requests[i+1:]...)
			a.dirty = true
		}}
	case ed.focus == panelFlows && len(sc.Flows) > 0:
		i := ed.sel[panelFlows]
		a.modal = &confirmModal{title: "Delete flow", lines: []string{"Delete flow " + bold(sc.Flows[i].Name) + "?"}, yes: "delete", onYes: func() {
			sc.Flows = append(sc.Flows[:i], sc.Flows[i+1:]...)
			a.dirty = true
		}}
	}
}

// ---- forms ------------------------------------------------------------------

type field struct {
	label   string
	in      *input
	choices []string
	choice  int
	hint    string
}

type form struct {
	title   string
	fields  []*field
	sel     int
	err     string
	save    func(f *form) error
	preview func(f *form) []string
}

func (f *form) val(i int) string {
	if f.fields[i].choices != nil {
		return f.fields[i].choices[f.fields[i].choice]
	}
	return strings.TrimSpace(f.fields[i].in.String())
}

func (f *form) view(a *App) []string {
	w := min(a.w-4, 110)
	labelW := 14
	inW := w - labelW - 7
	body := []string{""}
	for i, fl := range f.fields {
		focused := i == f.sel
		marker := "  "
		label := st(cDim, fl.label)
		if focused {
			marker = st(cAccent, "› ")
			label = st("1;"+cText, fl.label)
		}
		var val string
		if fl.choices != nil {
			var opts []string
			for j, c := range fl.choices {
				if j == fl.choice {
					opts = append(opts, st("1;7;"+methodColor(c), " "+c+" "))
				} else if focused {
					opts = append(opts, dim(c))
				}
			}
			val = strings.Join(opts, " ")
			if focused {
				val = dim("◀ ") + val + dim(" ▶")
			}
		} else {
			val = fl.in.view(inW, focused)
			if !focused && fl.in.String() == "" {
				val = st(cFaint, "–")
			}
		}
		body = append(body, " "+marker+term.Fit(label, labelW)+val)
	}
	body = append(body, "")
	hint := f.fields[f.sel].hint
	if hint != "" {
		body = append(body, " "+st(cFaint, "↳ ")+dim(hint))
	} else {
		body = append(body, "")
	}
	if f.preview != nil {
		body = append(body, "")
		for _, l := range f.preview(f) {
			body = append(body, " "+l)
		}
	}
	if f.err != "" {
		body = append(body, "", " "+st(cRed, "✖ "+f.err))
	}
	body = append(body, "", " "+keyHint("enter", "save", "esc", "cancel", "tab/↑↓", "field", "←→", "choice"))
	return modalBox(f.title, body, w, min(len(body)+2, a.h))
}

func (f *form) key(a *App, k term.Key) {
	fl := f.fields[f.sel]
	switch {
	case k.Code == term.KEsc || k.IsCtrl('c'):
		a.ed.form = nil
	case k.Code == term.KEnter || k.IsCtrl('s'):
		if err := f.save(f); err != nil {
			f.err = err.Error()
			return
		}
		a.ed.form = nil
		a.dirty = true
	case k.Code == term.KTab || k.Code == term.KDown:
		f.sel = (f.sel + 1) % len(f.fields)
	case k.Code == term.KBackTab || k.Code == term.KUp:
		f.sel = (f.sel + len(f.fields) - 1) % len(f.fields)
	case fl.choices != nil && (k.Code == term.KRight || k.Is(' ') || k.Is('l')):
		fl.choice = (fl.choice + 1) % len(fl.choices)
	case fl.choices != nil && (k.Code == term.KLeft || k.Is('h')):
		fl.choice = (fl.choice + len(fl.choices) - 1) % len(fl.choices)
	case fl.choices != nil && k.Code == term.KRune:
		for j, c := range fl.choices { // type a letter to jump: g → GET, p → POST/PUT/PATCH…
			jj := (fl.choice + 1 + j) % len(fl.choices)
			if strings.HasPrefix(strings.ToLower(fl.choices[jj]), strings.ToLower(string(k.Rune))) {
				fl.choice = jj
				break
			}
			_ = c
		}
	case fl.in != nil:
		fl.in.key(k)
		f.err = ""
	}
}

var methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}

func (a *App) openRequestForm(idx int) {
	sc := a.draft
	var r scenario.Request
	title := "New request"
	if idx >= 0 {
		r = sc.Clone().Requests[idx]
		title = "Edit request: " + r.Name
	} else {
		r = scenario.Request{Name: uniqueName("request", func(n string) bool { return sc.RequestIndex(n) >= 0 }), Method: "GET", Path: "/", Weight: 10}
	}
	mi := 0
	for i, m := range methods {
		if strings.EqualFold(m, r.Method) {
			mi = i
		}
	}
	if r.Method == "" && r.Body != "" {
		mi = 1
	}
	f := &form{title: title, fields: []*field{
		{label: "Name", in: newInput(r.Name), hint: "unique; used in reports and flow steps"},
		{label: "Method", choices: methods, choice: mi, hint: "← → or type a letter"},
		{label: "Path / URL", in: newInput(r.Path), hint: "relative to base URL, or a full URL. Templates: {{randInt 1 100}} {{uuid}} {{var.x}} {{data.col}}"},
		{label: "Weight", in: newInput(num(r.Weight)), hint: "share of iterations vs other weighted items; 0 = only used inside flows"},
		{label: "Headers", in: newInput(formatHeaders(r.Headers)), hint: "Key: Value | Key: Value"},
		{label: "Body", in: newInput(r.Body), hint: `request body (templates allowed), e.g. {"id":"{{uuid}}","qty":{{randInt 1 5}}}`},
		{label: "Body file", in: newInput(r.BodyFile), hint: "or read the body from a file (relative to the scenario)"},
		{label: "Expect status", in: newInput(formatInts(r.ExpectStatus)), hint: "e.g. 200, 201  (empty = any 2xx/3xx counts as success)"},
	}}
	build := func(f *form) (scenario.Request, error) {
		nr := scenario.Request{Name: f.val(0), Method: f.val(1), Path: f.val(2), Body: f.fields[5].in.String(), BodyFile: f.val(6)}
		if nr.Name == "" {
			return nr, fmt.Errorf("name is required")
		}
		if j := sc.RequestIndex(nr.Name); j >= 0 && j != idx {
			return nr, fmt.Errorf("a request named %q already exists", nr.Name)
		}
		if strings.ContainsAny(nr.Name, " []{}>~,") {
			return nr, fmt.Errorf("name can't contain spaces or []{}>~,")
		}
		if s := f.val(3); s != "" {
			w, err := strconv.ParseFloat(s, 64)
			if err != nil || w < 0 {
				return nr, fmt.Errorf("weight must be a number ≥ 0")
			}
			nr.Weight = w
		}
		var err error
		if nr.Headers, err = parseHeaders(f.val(4)); err != nil {
			return nr, err
		}
		if nr.ExpectStatus, err = parseInts(f.val(7)); err != nil {
			return nr, err
		}
		for _, s := range []string{nr.Path, nr.Body, f.val(4)} {
			if _, err := tmpl.Compile(s); err != nil {
				return nr, err
			}
		}
		return nr, nil
	}
	f.save = func(f *form) error {
		nr, err := build(f)
		if err != nil {
			return err
		}
		if idx >= 0 {
			old := sc.Requests[idx].Name
			sc.Requests[idx] = nr
			if old != nr.Name {
				renameInFlows(sc, old, nr.Name)
			}
		} else {
			sc.Requests = append(sc.Requests, nr)
			a.ed.sel[panelRequests] = len(sc.Requests) - 1
		}
		return nil
	}
	f.preview = func(f *form) []string {
		path := f.val(2)
		if !scenario.IsAbsoluteURL(path) {
			if !strings.HasPrefix(path, "/") {
				path = "/" + path
			}
			path = strings.TrimRight(sc.BaseURL, "/") + path
		}
		ctx := &tmpl.Ctx{Rand: rand.New(rand.NewPCG(7, 7)), Seq: 1,
			Vars: map[string]string{}, Data: map[string]string{}}
		render := func(s string) (string, error) {
			t, err := tmpl.Compile(s)
			if err != nil {
				return "", err
			}
			return t.Render(ctx), nil
		}
		u, err := render(path)
		if err != nil {
			return []string{st(cRed, "✖ "+err.Error())}
		}
		out := []string{dim("example  ") + st("1;"+methodColor(f.val(1)), f.val(1)) + " " + st(cText, u)}
		if b := f.fields[5].in.String(); b != "" {
			rb, err := render(b)
			if err != nil {
				return append(out, st(cRed, "✖ "+err.Error()))
			}
			out = append(out, dim("         ")+st(cDim, term.Truncate(rb, a.w-20)))
		}
		return out
	}
	a.ed.form = f
}

func renameInFlows(sc *scenario.Scenario, old, nw string) {
	for i := range sc.Flows {
		for j := range sc.Flows[i].Steps {
			s := &sc.Flows[i].Steps[j]
			if s.Request == old {
				s.Request = nw
			}
			for k := range s.Parallel {
				if s.Parallel[k] == old {
					s.Parallel[k] = nw
				}
			}
		}
	}
}

func (a *App) openFlowForm(idx int) {
	sc := a.draft
	var fl scenario.Flow
	title := "New flow"
	if idx >= 0 {
		fl = sc.Clone().Flows[idx]
		title = "Edit flow: " + fl.Name
	} else {
		fl = scenario.Flow{Name: uniqueName("flow", func(n string) bool { return flowIndex(sc, n) >= 0 }), Weight: 10}
		if len(sc.Requests) > 0 {
			fl.Steps = []scenario.Step{{Request: sc.Requests[0].Name}}
		}
	}
	names := make([]string, len(sc.Requests))
	for i, r := range sc.Requests {
		names[i] = r.Name
	}
	f := &form{title: title, fields: []*field{
		{label: "Name", in: newInput(fl.Name)},
		{label: "Weight", in: newInput(num(fl.Weight)), hint: "share of iterations vs other weighted items"},
		{label: "Steps", in: newInput(formatSteps(fl.Steps)),
			hint: "a > b runs in order · [a, b] runs in parallel · a{tok=$.access_token} extracts · ~200ms waits"},
	}}
	parse := func(f *form) (scenario.Flow, error) {
		nf := scenario.Flow{Name: f.val(0)}
		if nf.Name == "" {
			return nf, fmt.Errorf("name is required")
		}
		if j := flowIndex(sc, nf.Name); j >= 0 && j != idx {
			return nf, fmt.Errorf("a flow named %q already exists", nf.Name)
		}
		w, err := strconv.ParseFloat(f.val(1), 64)
		if err != nil || w < 0 {
			return nf, fmt.Errorf("weight must be a number ≥ 0")
		}
		nf.Weight = w
		if nf.Steps, err = parseSteps(f.val(2)); err != nil {
			return nf, err
		}
		for _, s := range nf.Steps {
			for _, n := range append([]string{s.Request}, s.Parallel...) {
				if n != "" && sc.RequestIndex(n) < 0 {
					return nf, fmt.Errorf("unknown request %q (requests: %s)", n, strings.Join(names, ", "))
				}
			}
		}
		return nf, nil
	}
	f.save = func(f *form) error {
		nf, err := parse(f)
		if err != nil {
			return err
		}
		if idx >= 0 {
			sc.Flows[idx] = nf
		} else {
			sc.Flows = append(sc.Flows, nf)
			a.ed.sel[panelFlows] = len(sc.Flows) - 1
		}
		return nil
	}
	f.preview = func(f *form) []string {
		steps, err := parseSteps(f.val(2))
		if err != nil {
			return []string{st(cRed, "✖ "+err.Error())}
		}
		out := []string{dim("each virtual user runs:")}
		for i, s := range steps {
			var line string
			if s.Request != "" {
				line = st(cText, s.Request)
				if sc.RequestIndex(s.Request) < 0 {
					line = st(cRed, s.Request+" (unknown)")
				}
			} else {
				parts := make([]string, len(s.Parallel))
				for j, p := range s.Parallel {
					parts[j] = p
					if sc.RequestIndex(p) < 0 {
						parts[j] = st(cRed, p+" (unknown)")
					}
				}
				line = st(cMagenta, "in parallel: ") + strings.Join(parts, ", ")
			}
			if len(s.Extract) > 0 {
				var ex []string
				for k, v := range s.Extract {
					ex = append(ex, k+"="+v)
				}
				line += st(cOrange, "  ⇢ save "+strings.Join(ex, ", "))
			}
			if s.ThinkTime.Duration > 0 {
				line += dim("  then wait " + fmtDur(s.ThinkTime.Duration))
			}
			out = append(out, fmt.Sprintf("  %s %s", st(cFaint, fmt.Sprintf("%d.", i+1)), line))
		}
		out = append(out, dim("requests: ")+st(cFaint, strings.Join(names, " · ")))
		return out
	}
	a.ed.form = f
}
