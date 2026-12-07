// Command loadgen is a local HTTP load generator.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/agniv/loadgen/internal/engine"
	"github.com/agniv/loadgen/internal/report"
	"github.com/agniv/loadgen/internal/scenario"
	"github.com/agniv/loadgen/internal/testserver"
	"github.com/agniv/loadgen/internal/tmpl"
	"github.com/agniv/loadgen/internal/tui"
)

var version = "0.1.0"

const usage = `loadgen: local HTTP load generator

Usage:
  loadgen [scenario.json]               open the interactive TUI (same as "loadgen tui")
  loadgen --demo                        TUI + built-in test server: try it in one terminal
  loadgen tui [scenario.json] [--run]   interactive editor + live dashboard
  loadgen run [scenario.json] [flags]   run a scenario file, or a quick test with -u
  loadgen validate scenario.json        check a scenario and show its request mix
  loadgen init [file]                   write an example scenario (default scenario.json)
  loadgen serve [flags]                 start a local test server to aim at
  loadgen version

Quick examples:
  loadgen run -u http://localhost:8080/health -c 50 -d 15s
  loadgen run -u http://localhost:8080/orders -X POST -b '{"qty":{{randInt 1 5}}}' -r 500 -d 30s
  loadgen run scenario.json --clients 200 --out report.json

Run "loadgen run -h" for all flags.
`

func main() {
	if len(os.Args) < 2 {
		os.Exit(cmdTUI(nil))
	}
	var code int
	switch os.Args[1] {
	case "run":
		code = cmdRun(os.Args[2:])
	case "tui", "ui":
		code = cmdTUI(os.Args[2:])
	case "validate":
		code = cmdValidate(os.Args[2:])
	case "init":
		code = cmdInit(os.Args[2:])
	case "serve":
		code = cmdServe(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Println("loadgen", version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		if a := os.Args[1]; strings.HasPrefix(a, "-") || strings.HasSuffix(a, ".json") {
			code = cmdTUI(os.Args[1:]) // bare flags or a scenario file open the TUI
			break
		}
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		code = 1
	}
	os.Exit(code)
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ", ") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// parseInterleaved lets positional args appear before, between or after flags.
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func cmdRun(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	var (
		target, method, body, bodyFile, model, out string
		clients, maxInFlight                       int
		rate                                       float64
		iterations                                 int64
		dur, timeout, think                        time.Duration
		http2, insecure, noKeepAlive, yes, quiet   bool
		jsonOut, noColor, useTUI                   bool
		headers                                    multiFlag
	)
	str := func(p *string, short, long, def, help string) {
		fs.StringVar(p, short, def, help)
		fs.StringVar(p, long, def, help+" (alias of -"+short+")")
	}
	str(&target, "u", "url", "", "target URL for a quick single-endpoint test")
	str(&method, "X", "method", "", "HTTP method (default GET, or POST when a body is given)")
	str(&body, "b", "body", "", "request body; supports {{templates}}")
	fs.StringVar(&bodyFile, "body-file", "", "read request body from a file")
	fs.Var(&headers, "H", `header "Key: Value" (repeatable)`)
	fs.IntVar(&clients, "c", 0, "virtual users / concurrent clients (closed model)")
	fs.IntVar(&clients, "clients", 0, "alias of -c")
	fs.Float64Var(&rate, "r", 0, "arrival rate in iterations/sec (switches to the open model)")
	fs.Float64Var(&rate, "rate", 0, "alias of -r")
	fs.DurationVar(&dur, "d", 0, "test duration, e.g. 30s (default 10s)")
	fs.DurationVar(&dur, "duration", 0, "alias of -d")
	fs.Int64Var(&iterations, "n", 0, "stop after N iterations")
	fs.Int64Var(&iterations, "iterations", 0, "alias of -n")
	fs.DurationVar(&timeout, "timeout", 0, "per-request timeout (default 10s)")
	fs.DurationVar(&think, "think", 0, "pause between iterations per client (closed model)")
	fs.StringVar(&model, "model", "", `"closed" or "open"`)
	fs.IntVar(&maxInFlight, "max-in-flight", 0, "open model: cap on concurrent iterations (default 10000)")
	fs.BoolVar(&http2, "http2", false, "attempt HTTP/2")
	fs.BoolVar(&insecure, "insecure", false, "skip TLS certificate verification")
	fs.BoolVar(&noKeepAlive, "no-keepalive", false, "open a new connection per request")
	fs.StringVar(&out, "out", "", "write the JSON report to this file (- for stdout)")
	fs.BoolVar(&jsonOut, "json", false, "print the JSON report instead of the text report")
	fs.BoolVar(&quiet, "q", false, "no live progress line")
	fs.BoolVar(&noColor, "no-color", false, "disable colors")
	fs.BoolVar(&yes, "yes", false, "don't ask before targeting non-local hosts")
	fs.BoolVar(&useTUI, "tui", false, "show the interactive dashboard instead of plain progress")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: loadgen run [scenario.json] [flags]\n\nFlags:")
		fs.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nTemplates: %s\n", strings.Join(tmpl.Funcs, " "))
	}

	pos, err := parseInterleaved(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	isSet := func(names ...string) bool {
		for _, n := range names {
			if set[n] {
				return true
			}
		}
		return false
	}

	hdrs := map[string]string{}
	for _, h := range headers {
		k, v, ok := strings.Cut(h, ":")
		if !ok {
			return fail("invalid header %q, expected \"Key: Value\"", h)
		}
		hdrs[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}

	var sc *scenario.Scenario
	switch {
	case len(pos) > 1:
		return fail("only one scenario file can be given")
	case len(pos) == 1 && target != "":
		return fail("use either a scenario file or -u, not both")
	case len(pos) == 1:
		if sc, err = scenario.Load(pos[0]); err != nil {
			return fail("%v", err)
		}
		for k, v := range hdrs {
			if sc.Headers == nil {
				sc.Headers = map[string]string{}
			}
			sc.Headers[k] = v
		}
	case target != "":
		if !scenario.IsAbsoluteURL(target) {
			target = "http://" + target
		}
		if bodyFile != "" {
			b, err := os.ReadFile(bodyFile)
			if err != nil {
				return fail("%v", err)
			}
			body = string(b)
		}
		sc = scenario.Quick(target, method, body, hdrs)
	default:
		fs.Usage()
		return 1
	}

	// Command-line flags override the scenario file.
	if isSet("c", "clients") {
		sc.Clients = clients
		if !isSet("r", "rate") && !isSet("model") {
			sc.Model = scenario.ModelClosed
		}
	}
	if isSet("r", "rate") {
		sc.Rate = rate
		if !isSet("model") {
			sc.Model = scenario.ModelOpen
		}
	}
	if isSet("d", "duration") {
		sc.Duration.Duration = dur
		sc.Stages = nil
	}
	if isSet("n", "iterations") {
		sc.MaxIterations = iterations
		if !isSet("d", "duration") {
			sc.Duration.Duration = 0
		}
	}
	if isSet("timeout") {
		sc.Timeout.Duration = timeout
	}
	if isSet("think") {
		sc.ThinkTime.Duration = think
	}
	if isSet("model") {
		sc.Model = model
	}
	if isSet("max-in-flight") {
		sc.MaxInFlight = maxInFlight
	}
	sc.HTTP.HTTP2 = sc.HTTP.HTTP2 || http2
	sc.HTTP.InsecureTLS = sc.HTTP.InsecureTLS || insecure
	sc.HTTP.DisableKeepAlive = sc.HTTP.DisableKeepAlive || noKeepAlive

	if useTUI {
		raiseFileLimit()
		path := ""
		if len(pos) == 1 {
			path = pos[0]
		}
		if err := tui.Run(path, sc, true); err != nil {
			return fail("%v", err)
		}
		return 0
	}
	if err := sc.Normalize(); err != nil {
		return fail("%v", err)
	}
	if !yes && !confirmTargets(sc) {
		return 1
	}
	fdLimit := raiseFileLimit()
	eng, err := engine.New(sc)
	if err != nil {
		return fail("%v", err)
	}

	ttyErr := isTTY(os.Stderr)
	style := report.Style{Color: !noColor && isTTY(os.Stdout) && os.Getenv("NO_COLOR") == ""}
	fmt.Fprintf(os.Stderr, "%s %s\n", style.Bold("loadgen"), describeRun(sc))
	if fdLimit > 0 && sc.Model == scenario.ModelClosed && uint64(sc.Clients)+64 > fdLimit {
		fmt.Fprintf(os.Stderr, "warning: open-file limit is %d, which is below %d clients; raise `ulimit -n`\n", fdLimit, sc.Clients)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		stop() // a second Ctrl+C kills immediately
	}()

	progDone := make(chan struct{})
	progStop := make(chan struct{})
	go func() {
		defer close(progDone)
		if !quiet {
			progress(eng, sc, ttyErr, progStop)
		}
	}()
	rep := eng.Run(ctx)
	close(progStop)
	<-progDone
	if ctx.Err() != nil {
		fmt.Fprintln(os.Stderr, "interrupted: reporting partial results")
	}

	report.Check(rep, sc.Thresholds)
	if jsonOut {
		if err := report.WriteJSON("-", rep); err != nil {
			return fail("%v", err)
		}
	} else {
		report.Print(os.Stdout, rep, style)
	}
	if out != "" && !(jsonOut && out == "-") {
		if err := report.WriteJSON(out, rep); err != nil {
			return fail("writing report: %v", err)
		}
		if out != "-" {
			fmt.Fprintf(os.Stderr, "JSON report written to %s\n", out)
		}
	}
	switch {
	case !rep.Passed:
		return 2
	case rep.Requests > 0 && rep.Failed == rep.Requests:
		return 1 // nothing succeeded: almost certainly a setup problem
	}
	return 0
}

func progress(eng *engine.Engine, sc *scenario.Scenario, tty bool, stop <-chan struct{}) {
	every := time.Second
	if !tty {
		every = 5 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			if tty {
				fmt.Fprint(os.Stderr, "\r\x1b[K")
			}
			return
		case <-t.C:
		}
		s := eng.Status()
		var head string
		if d := sc.Duration.Duration; d > 0 {
			frac := float64(s.Elapsed) / float64(d)
			if frac > 1 {
				frac = 1
			}
			const w = 20
			n := int(frac * w)
			head = fmt.Sprintf("[%s%s] %3.0fs/%.0fs", strings.Repeat("=", n), strings.Repeat(" ", w-n), s.Elapsed.Seconds(), d.Seconds())
		} else {
			head = fmt.Sprintf("%s/%s iterations", report.Int(s.Iterations), report.Int(sc.MaxIterations))
		}
		load := fmt.Sprintf("clients %.0f/%.0f", s.Active, s.Target)
		if sc.Model == scenario.ModelOpen {
			load = fmt.Sprintf("target %s/s  in-flight %.0f", report.Num(s.Target), s.Active)
		}
		errRate := 0.0
		if s.Total > 0 {
			errRate = float64(s.Failed) / float64(s.Total)
		}
		line := fmt.Sprintf("%s  %s  rps %s  p50 %s  p99 %s  errors %s  total %s",
			head, load, report.Num(s.Last.RPS), report.Ms(s.Last.P50), report.Ms(s.Last.P99), report.Pct(errRate), report.Int(s.Total))
		if s.Dropped > 0 {
			line += "  dropped " + report.Int(s.Dropped)
		}
		if tty {
			fmt.Fprint(os.Stderr, "\r\x1b[K"+line)
		} else {
			fmt.Fprintln(os.Stderr, line)
		}
	}
}

func describeRun(sc *scenario.Scenario) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q: %s model", sc.Name, sc.Model)
	switch {
	case len(sc.Stages) > 0:
		unit := "clients"
		if sc.Model == scenario.ModelOpen {
			unit = "req/s"
		}
		parts := make([]string, len(sc.Stages))
		for i, s := range sc.Stages {
			parts[i] = fmt.Sprintf("%g %s over %s", s.Target, unit, s.Duration.Duration)
		}
		fmt.Fprintf(&b, ", stages: %s", strings.Join(parts, " -> "))
	case sc.Model == scenario.ModelOpen:
		fmt.Fprintf(&b, ", %g iterations/s", sc.Rate)
	default:
		fmt.Fprintf(&b, ", %d clients", sc.Clients)
	}
	if sc.Duration.Duration > 0 && len(sc.Stages) == 0 {
		fmt.Fprintf(&b, ", %s", sc.Duration.Duration)
	}
	if sc.MaxIterations > 0 {
		fmt.Fprintf(&b, ", max %d iterations", sc.MaxIterations)
	}
	if hosts := sc.TargetHosts(); len(hosts) > 0 {
		fmt.Fprintf(&b, " -> %s", strings.Join(hosts, ", "))
	}
	return b.String()
}

func describeMix(sc *scenario.Scenario) string {
	total := 0.0
	for _, r := range sc.Requests {
		total += r.Weight
	}
	for _, f := range sc.Flows {
		total += f.Weight
	}
	var b strings.Builder
	for _, r := range sc.Requests {
		if r.Weight > 0 {
			fmt.Fprintf(&b, "  %5.1f%%  %-20s %s %s\n", r.Weight/total*100, r.Name, r.Method, r.Path)
		}
	}
	for _, f := range sc.Flows {
		if f.Weight == 0 {
			continue
		}
		steps := make([]string, len(f.Steps))
		for i, s := range f.Steps {
			if s.Request != "" {
				steps[i] = s.Request
			} else {
				steps[i] = "[" + strings.Join(s.Parallel, " | ") + "]"
			}
		}
		fmt.Fprintf(&b, "  %5.1f%%  %-20s flow: %s\n", f.Weight/total*100, f.Name, strings.Join(steps, " -> "))
	}
	return b.String()
}

func isLocalHost(h string) bool {
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

func confirmTargets(sc *scenario.Scenario) bool {
	var remote []string
	for _, h := range sc.TargetHosts() {
		if !isLocalHost(h) {
			remote = append(remote, h)
		}
	}
	if len(remote) == 0 {
		return true
	}
	fmt.Fprintf(os.Stderr, "Target %s is not local. Only load-test systems you own or are allowed to test.\n", strings.Join(remote, ", "))
	if !isTTY(os.Stdin) {
		fmt.Fprintln(os.Stderr, "Re-run with --yes to confirm.")
		return false
	}
	fmt.Fprint(os.Stderr, "Continue? [y/N] ")
	ans, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	ans = strings.ToLower(strings.TrimSpace(ans))
	return ans == "y" || ans == "yes"
}

func cmdTUI(args []string) int {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	runNow := fs.Bool("run", false, "start the scenario immediately")
	demo := fs.Bool("demo", false, "start a built-in test server and open an example scenario aimed at it")
	pos, err := parseInterleaved(fs, args)
	if err != nil || len(pos) > 1 || *demo && len(pos) > 0 {
		fmt.Fprintln(os.Stderr, "usage: loadgen [tui] [scenario.json] [--run]   or   loadgen --demo")
		return 1
	}
	sc := scenario.New()
	path := ""
	if *demo {
		if sc, err = demoScenario(); err != nil {
			return fail("%v", err)
		}
	} else if len(pos) == 1 {
		path = pos[0]
		if _, statErr := os.Stat(path); statErr == nil {
			if sc, err = scenario.Load(path); err != nil {
				return fail("%v", err)
			}
		} else {
			sc.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			sc.SetFile(path) // new file: created on first save
		}
	}
	raiseFileLimit()
	if err := tui.Run(path, sc, *runNow); err != nil {
		return fail("%v", err)
	}
	return 0
}

// demoScenario serves the test server in-process on a free port, so the demo
// needs no second terminal, and returns the example scenario aimed at it.
func demoScenario() (*scenario.Scenario, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("starting demo server: %w", err)
	}
	go http.Serve(ln, testserver.Handler(testserver.Config{Latency: 2 * time.Millisecond, Jitter: 3 * time.Millisecond}))
	sc := scenario.New()
	if err := json.Unmarshal([]byte(exampleScenario), sc); err != nil {
		return nil, err
	}
	sc.BaseURL = "http://" + ln.Addr().String()
	return sc, nil
}

func cmdValidate(args []string) int {
	if len(args) != 1 {
		return fail("usage: loadgen validate scenario.json")
	}
	sc, err := scenario.Load(args[0])
	if err != nil {
		return fail("%v", err)
	}
	if err := sc.Normalize(); err != nil {
		return fail("%v", err)
	}
	if _, err := engine.New(sc); err != nil {
		return fail("%v", err)
	}
	fmt.Printf("OK  %s\n\nRequest mix (share of iterations):\n%s", describeRun(sc), describeMix(sc))
	return 0
}

func cmdInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	force := fs.Bool("force", false, "overwrite an existing file")
	pos, err := parseInterleaved(fs, args)
	if err != nil {
		return 1
	}
	path := "scenario.json"
	if len(pos) > 0 {
		path = pos[0]
	}
	if _, err := os.Stat(path); err == nil && !*force {
		return fail("%s already exists (use --force to overwrite)", path)
	}
	if err := os.WriteFile(path, []byte(exampleScenario), 0o644); err != nil {
		return fail("%v", err)
	}
	fmt.Printf("wrote %s\ntry it:  loadgen serve &   then   loadgen run %s\n", path, path)
	return 0
}

func cmdServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address")
	lat := fs.Duration("latency", 2*time.Millisecond, "base response latency")
	jit := fs.Duration("jitter", 3*time.Millisecond, "random extra latency up to this value")
	er := fs.Float64("error-rate", 0, "fraction of requests answered with 500 (0..1)")
	if _, err := parseInterleaved(fs, args); err != nil {
		return 1
	}
	if err := testserver.Serve(*addr, testserver.Config{Latency: *lat, Jitter: *jit, ErrorRate: *er}); err != nil {
		return fail("%v", err)
	}
	return 0
}

func fail(f string, a ...any) int {
	fmt.Fprintf(os.Stderr, "error: "+f+"\n", a...)
	return 1
}

func isTTY(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

const exampleScenario = `{
  "name": "shop-mix",
  "base_url": "http://localhost:8080",
  "model": "closed",
  "clients": 50,
  "duration": "30s",
  "timeout": "5s",
  "headers": { "User-Agent": "loadgen" },

  "requests": [
    { "name": "get_product", "method": "GET", "path": "/products/{{randInt 1 10000}}", "weight": 60 },
    { "name": "search", "method": "GET", "path": "/search?q={{randChoice shoes shirt bag}}", "weight": 20 },
    { "name": "login", "method": "POST", "path": "/login",
      "headers": { "Content-Type": "application/json" },
      "body": "{\"email\":\"user{{randInt 1 500}}@example.com\",\"password\":\"secret\"}" },
    { "name": "cart", "path": "/cart", "headers": { "Authorization": "Bearer {{var.token}}" } },
    { "name": "recommendations", "path": "/recommendations", "headers": { "Authorization": "Bearer {{var.token}}" } },
    { "name": "checkout", "method": "POST", "path": "/orders",
      "headers": { "Content-Type": "application/json", "Authorization": "Bearer {{var.token}}" },
      "body": "{\"order_id\":\"{{uuid}}\",\"qty\":{{randInt 1 3}}}",
      "expect_status": [200, 201] }
  ],

  "flows": [
    {
      "name": "buy",
      "weight": 20,
      "steps": [
        { "request": "login", "extract": { "token": "$.access_token" } },
        { "parallel": ["cart", "recommendations"], "think_time": "200ms" },
        { "request": "checkout" }
      ]
    }
  ],

  "thresholds": { "p99": "500ms", "error_rate": 0.01 }
}
`
