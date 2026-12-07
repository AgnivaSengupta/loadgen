package tui

// Compact one-line formats so complex fields can be edited in a single input:
//
//	stages      10s:100, 30s:100, 5s:0
//	thresholds  p95<200ms p99<500ms errors<1% rps>100
//	headers     Content-Type: application/json | Authorization: Bearer {{var.token}}
//	expect      200, 201
//	flow steps  login{token=$.access_token} > [cart, recs] ~200ms > checkout

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agniv/loadgen/internal/scenario"
)

func fmtDur(d time.Duration) string { return scenario.FormatDuration(d) }

// parseDur accepts Go durations and bare numbers (seconds).
func parseDur(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return time.Duration(f * float64(time.Second)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a duration (try 500ms, 30s, 2m)", s)
	}
	return d, nil
}

func formatStages(ss []scenario.Stage) string {
	parts := make([]string, len(ss))
	for i, s := range ss {
		parts[i] = fmtDur(s.Duration.Duration) + ":" + strconv.FormatFloat(s.Target, 'f', -1, 64)
	}
	return strings.Join(parts, ", ")
}

func parseStages(s string) ([]scenario.Stage, error) {
	var out []scenario.Stage
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		d, t, ok := strings.Cut(p, ":")
		if !ok {
			return nil, fmt.Errorf("stage %q: use DURATION:TARGET, e.g. 30s:100", p)
		}
		dur, err := parseDur(d)
		if err != nil || dur <= 0 {
			return nil, fmt.Errorf("stage %q: bad duration", p)
		}
		tv, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil || tv < 0 {
			return nil, fmt.Errorf("stage %q: bad target", p)
		}
		out = append(out, scenario.Stage{Duration: scenario.Duration{Duration: dur}, Target: tv})
	}
	return out, nil
}

func formatThresholds(t scenario.Thresholds) string {
	var parts []string
	add := func(n string, d scenario.Duration) {
		if d.Duration > 0 {
			parts = append(parts, n+"<"+fmtDur(d.Duration))
		}
	}
	add("p50", t.P50)
	add("p90", t.P90)
	add("p95", t.P95)
	add("p99", t.P99)
	add("max", t.Max)
	add("mean", t.Mean)
	if t.ErrorRate != nil {
		parts = append(parts, "errors<"+strconv.FormatFloat(*t.ErrorRate*100, 'f', -1, 64)+"%")
	}
	if t.MinRPS > 0 {
		parts = append(parts, "rps>"+strconv.FormatFloat(t.MinRPS, 'f', -1, 64))
	}
	return strings.Join(parts, " ")
}

func parseThresholds(s string) (scenario.Thresholds, error) {
	var t scenario.Thresholds
	for _, tok := range strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == ',' }) {
		i := strings.IndexAny(tok, "<>=")
		if i <= 0 {
			return t, fmt.Errorf("threshold %q: use e.g. p99<500ms, errors<1%%, rps>100", tok)
		}
		name := strings.ToLower(tok[:i])
		val := strings.TrimLeft(tok[i:], "<>=")
		durField := map[string]*scenario.Duration{"p50": &t.P50, "p90": &t.P90, "p95": &t.P95, "p99": &t.P99, "max": &t.Max, "mean": &t.Mean}
		switch {
		case durField[name] != nil:
			d, err := parseDur(val)
			if err != nil || d <= 0 {
				return t, fmt.Errorf("threshold %q: bad duration", tok)
			}
			durField[name].Duration = d
		case name == "errors" || name == "error_rate" || name == "err":
			pct := strings.HasSuffix(val, "%")
			f, err := strconv.ParseFloat(strings.TrimSuffix(val, "%"), 64)
			if err != nil {
				return t, fmt.Errorf("threshold %q: bad number", tok)
			}
			if pct || f > 1 {
				f /= 100
			}
			t.ErrorRate = &f
		case name == "rps":
			f, err := strconv.ParseFloat(val, 64)
			if err != nil {
				return t, fmt.Errorf("threshold %q: bad number", tok)
			}
			t.MinRPS = f
		default:
			return t, fmt.Errorf("unknown threshold %q (p50 p90 p95 p99 max mean errors rps)", name)
		}
	}
	return t, nil
}

func formatHeaders(h map[string]string) string {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + ": " + h[k]
	}
	return strings.Join(parts, " | ")
}

func parseHeaders(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, p := range strings.Split(s, "|") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		k, v, ok := strings.Cut(p, ":")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("header %q: use Key: Value (separate several with |)", p)
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func formatInts(v []int) string {
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ", ")
}

func parseInts(s string) ([]int, error) {
	var out []int
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, fmt.Errorf("%q is not a status code", p)
		}
		out = append(out, n)
	}
	return out, nil
}

func formatSteps(steps []scenario.Step) string {
	parts := make([]string, len(steps))
	for i, s := range steps {
		var b strings.Builder
		if s.Request != "" {
			b.WriteString(s.Request)
		} else {
			b.WriteString("[" + strings.Join(s.Parallel, ", ") + "]")
		}
		if len(s.Extract) > 0 {
			keys := make([]string, 0, len(s.Extract))
			for k := range s.Extract {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			ex := make([]string, len(keys))
			for j, k := range keys {
				ex[j] = k + "=" + s.Extract[k]
			}
			b.WriteString("{" + strings.Join(ex, ", ") + "}")
		}
		if s.ThinkTime.Duration > 0 {
			b.WriteString(" ~" + fmtDur(s.ThinkTime.Duration))
		}
		parts[i] = b.String()
	}
	return strings.Join(parts, " > ")
}

// splitTop splits s on sep outside of [] and {}.
func splitTop(s string, sep rune) []string {
	var out []string
	depth, start := 0, 0
	for i, r := range s {
		switch r {
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		case sep:
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

func parseSteps(s string) ([]scenario.Step, error) {
	var steps []scenario.Step
	for _, raw := range splitTop(s, '>') {
		seg := strings.TrimSpace(raw)
		if seg == "" {
			continue
		}
		var step scenario.Step
		// think time: trailing "~dur" outside brackets
		if i := strings.LastIndex(seg, "~"); i >= 0 && !strings.ContainsAny(seg[i:], "]}") {
			d, err := parseDur(seg[i+1:])
			if err != nil {
				return nil, fmt.Errorf("step %q: %v", seg, err)
			}
			step.ThinkTime.Duration = d
			seg = strings.TrimSpace(seg[:i])
		}
		if i := strings.Index(seg, "{"); i >= 0 {
			if !strings.HasSuffix(seg, "}") {
				return nil, fmt.Errorf("step %q: extract must look like {var=$.path}", seg)
			}
			step.Extract = map[string]string{}
			for _, kv := range strings.Split(seg[i+1:len(seg)-1], ",") {
				k, v, ok := strings.Cut(kv, "=")
				if !ok || strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
					return nil, fmt.Errorf("step %q: extract entries look like token=$.access_token", seg)
				}
				step.Extract[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
			seg = strings.TrimSpace(seg[:i])
		}
		if strings.HasPrefix(seg, "[") {
			if !strings.HasSuffix(seg, "]") {
				return nil, fmt.Errorf("step %q: missing ]", seg)
			}
			for _, n := range strings.Split(seg[1:len(seg)-1], ",") {
				if n = strings.TrimSpace(n); n != "" {
					step.Parallel = append(step.Parallel, n)
				}
			}
			if len(step.Parallel) == 0 {
				return nil, fmt.Errorf("empty parallel group")
			}
		} else {
			if seg == "" || strings.ContainsAny(seg, " []{}") {
				return nil, fmt.Errorf("step %q: expected a request name", seg)
			}
			step.Request = seg
		}
		steps = append(steps, step)
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("a flow needs at least one step")
	}
	return steps, nil
}
