// Package report checks thresholds and renders the final report.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/agniv/loadgen/internal/scenario"
	"github.com/agniv/loadgen/internal/stats"
)

// Check evaluates thresholds and sets rep.Thresholds and rep.Passed.
func Check(rep *stats.Report, t scenario.Thresholds) {
	rep.Passed = true
	add := func(metric, limit, actual string, ok bool) {
		rep.Thresholds = append(rep.Thresholds, stats.ThresholdResult{Metric: metric, Limit: limit, Actual: actual, Passed: ok})
		rep.Passed = rep.Passed && ok
	}
	dur := []struct {
		name   string
		limit  time.Duration
		actual float64
	}{
		{"p50", t.P50.Duration, rep.Latency.P50},
		{"p90", t.P90.Duration, rep.Latency.P90},
		{"p95", t.P95.Duration, rep.Latency.P95},
		{"p99", t.P99.Duration, rep.Latency.P99},
		{"max", t.Max.Duration, rep.Latency.Max},
		{"mean", t.Mean.Duration, rep.Latency.Mean},
	}
	for _, d := range dur {
		if d.limit > 0 {
			limitMs := float64(d.limit) / float64(time.Millisecond)
			add(d.name, "< "+Ms(limitMs), Ms(d.actual), d.actual < limitMs)
		}
	}
	if t.ErrorRate != nil {
		add("error_rate", fmt.Sprintf("<= %s", Pct(*t.ErrorRate)), Pct(rep.ErrorRate), rep.ErrorRate <= *t.ErrorRate)
	}
	if t.MinRPS > 0 {
		add("rps", fmt.Sprintf(">= %s", Num(t.MinRPS)), Num(rep.RPS), rep.RPS >= t.MinRPS)
	}
}

func WriteJSON(path string, rep *stats.Report) error {
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if path == "-" {
		_, err = os.Stdout.Write(append(b, '\n'))
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

type Style struct{ Color bool }

func (s Style) wrap(code, txt string) string {
	if !s.Color {
		return txt
	}
	return "\x1b[" + code + "m" + txt + "\x1b[0m"
}
func (s Style) Bold(t string) string   { return s.wrap("1", t) }
func (s Style) Dim(t string) string    { return s.wrap("2", t) }
func (s Style) Green(t string) string  { return s.wrap("32", t) }
func (s Style) Red(t string) string    { return s.wrap("31", t) }
func (s Style) Yellow(t string) string { return s.wrap("33", t) }

// Print renders a human-readable report.
func Print(w io.Writer, rep *stats.Report, st Style) {
	fmt.Fprintf(w, "\n%s %s\n\n", st.Bold("loadgen report:"), rep.Scenario)

	success := 1 - rep.ErrorRate
	succTxt := Pct(success)
	switch {
	case rep.Requests == 0:
		succTxt = "-"
	case rep.ErrorRate == 0:
		succTxt = st.Green(succTxt)
	case rep.ErrorRate < 0.01:
		succTxt = st.Yellow(succTxt)
	default:
		succTxt = st.Red(succTxt)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "  Model\t%s\n", rep.Model)
	fmt.Fprintf(tw, "  Duration\t%.2fs\n", rep.DurationS)
	fmt.Fprintf(tw, "  Requests\t%s\t%s req/s\n", Int(rep.Requests), Num(rep.RPS))
	fmt.Fprintf(tw, "  Success\t%s\t%s failed\n", succTxt, Int(rep.Failed))
	fmt.Fprintf(tw, "  Iterations\t%s\n", Int(rep.Iterations))
	if rep.Dropped > 0 {
		fmt.Fprintf(tw, "  Dropped\t%s\t%s\n", st.Red(Int(rep.Dropped)), "max_in_flight reached: generator or server saturated")
	}
	fmt.Fprintf(tw, "  Received\t%s\n", Bytes(rep.BytesReceived))
	tw.Flush()

	fmt.Fprintf(w, "\n%s\n", st.Bold("Latency"))
	tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "  \tmin\tmean\tp50\tp90\tp95\tp99\tp99.9\tmax\t")
	l := rep.Latency
	fmt.Fprintf(tw, "  all requests\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t\n",
		Ms(l.Min), Ms(l.Mean), Ms(l.P50), Ms(l.P90), Ms(l.P95), Ms(l.P99), Ms(l.P999), Ms(l.Max))
	tw.Flush()

	section := func(title string, rows []stats.SeriesReport) {
		if len(rows) == 0 {
			return
		}
		fmt.Fprintf(w, "\n%s\n", st.Bold(title))
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
		nw := len("name")
		for _, r := range rows {
			nw = max(nw, len(r.Name))
		}
		fmt.Fprintf(tw, "  %-*s\tcount\treq/s\terrors\tp50\tp95\tp99\tmax\t\n", nw, "name")
		for _, r := range rows {
			errTxt := Pct(r.ErrorRate)
			if r.Failed > 0 {
				errTxt = st.Red(errTxt)
			}
			fmt.Fprintf(tw, "  %-*s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t\n", nw, r.Name, Int(r.Count), Num(r.RPS), errTxt,
				Ms(r.Latency.P50), Ms(r.Latency.P95), Ms(r.Latency.P99), Ms(r.Latency.Max))
		}
		tw.Flush()
	}
	section("Per request", rep.PerRequest)
	section("Flows (end-to-end, includes think time)", rep.Flows)

	if len(rep.StatusCodes) > 0 {
		fmt.Fprintf(w, "\n%s  %s\n", st.Bold("Status codes"), counts(rep.StatusCodes, func(k string) string {
			if strings.HasPrefix(k, "2") || strings.HasPrefix(k, "3") {
				return st.Green(k)
			}
			return st.Red(k)
		}))
	}
	if len(rep.Errors) > 0 {
		fmt.Fprintf(w, "%s        %s\n", st.Bold("Errors"), counts(rep.Errors, st.Red))
		if rep.Errors["connection_refused"] > 0 {
			fmt.Fprintln(w, st.Dim("  hint: connection refused: is the server running and listening on that port?"))
		}
		if rep.Errors["too_many_open_files"] > 0 || rep.Errors["ephemeral_ports_exhausted"] > 0 {
			fmt.Fprintln(w, st.Dim("  hint: raise `ulimit -n`, reduce clients, or keep keep-alive enabled"))
		}
	}

	if len(rep.Thresholds) > 0 {
		fmt.Fprintf(w, "\n%s\n", st.Bold("Thresholds"))
		for _, t := range rep.Thresholds {
			mark := st.Green("PASS")
			if !t.Passed {
				mark = st.Red("FAIL")
			}
			fmt.Fprintf(w, "  %s  %-10s %-12s actual %s\n", mark, t.Metric, t.Limit, t.Actual)
		}
	}
	fmt.Fprintln(w)
}

func counts(m map[string]int64, color func(string) string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]] > m[keys[j]] })
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = color(k) + " " + Int(m[k])
	}
	return strings.Join(parts, "   ")
}

// Ms formats milliseconds compactly.
func Ms(ms float64) string {
	switch {
	case ms <= 0:
		return "0"
	case ms < 1:
		return fmt.Sprintf("%.0fµs", ms*1000)
	case ms < 100:
		return fmt.Sprintf("%.2fms", ms)
	case ms < 1000:
		return fmt.Sprintf("%.0fms", ms)
	default:
		return fmt.Sprintf("%.2fs", ms/1000)
	}
}

func Pct(f float64) string {
	if f == 0 || f == 1 {
		return fmt.Sprintf("%.0f%%", f*100)
	}
	return fmt.Sprintf("%.2f%%", f*100)
}

func Int(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func Num(f float64) string {
	if f >= 100 {
		return Int(int64(f + 0.5))
	}
	return strconv.FormatFloat(f, 'f', 1, 64)
}

func Bytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
