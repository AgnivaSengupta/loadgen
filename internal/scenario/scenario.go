// Package scenario defines the load test description: what to call, how often,
// and how requests are composed into sequential flows and parallel groups.
package scenario

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// ModelClosed: N virtual users loop; each waits for its response before the next request.
	ModelClosed = "closed"
	// ModelOpen: iterations start at a fixed arrival rate, regardless of how slow the server is.
	ModelOpen = "open"
)

// Duration accepts "500ms", "30s", "2m" or a number of seconds in JSON.
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		if s == "" {
			d.Duration = 0
			return nil
		}
		v, err := time.ParseDuration(s)
		if err != nil {
			return fmt.Errorf("invalid duration %q (use e.g. \"500ms\", \"30s\", \"2m\")", s)
		}
		d.Duration = v
		return nil
	}
	var secs float64
	if err := json.Unmarshal(b, &secs); err != nil {
		return fmt.Errorf("invalid duration %s", b)
	}
	d.Duration = time.Duration(secs * float64(time.Second))
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(FormatDuration(d.Duration)) }

// FormatDuration prints "1m" instead of "1m0s" and "2h" instead of "2h0m0s".
func FormatDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2]
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2]
	}
	return s
}

type Scenario struct {
	Name          string            `json:"name,omitempty"`
	BaseURL       string            `json:"base_url,omitempty"`
	Model         string            `json:"model,omitempty"`
	Clients       int               `json:"clients,omitempty"`
	Rate          float64           `json:"rate,omitempty"`
	Duration      Duration          `json:"duration,omitzero"`
	MaxIterations int64             `json:"max_iterations,omitempty"`
	Timeout       Duration          `json:"timeout,omitzero"`
	ThinkTime     Duration          `json:"think_time,omitzero"`
	MaxInFlight   int               `json:"max_in_flight,omitempty"`
	Stages        []Stage           `json:"stages,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	HTTP          HTTPOptions       `json:"http,omitzero"`
	Data          *DataSource       `json:"data,omitempty"`
	Requests      []Request         `json:"requests"`
	Flows         []Flow            `json:"flows,omitempty"`
	Thresholds    Thresholds        `json:"thresholds,omitzero"`

	dir string
}

type HTTPOptions struct {
	HTTP2            bool `json:"http2,omitempty"`
	DisableKeepAlive bool `json:"disable_keepalive,omitempty"`
	InsecureTLS      bool `json:"insecure_tls,omitempty"`
}

// Stage linearly ramps the target (clients for closed, req/s for open) from the
// previous stage's target (0 for the first stage) to Target over Duration.
type Stage struct {
	Duration Duration `json:"duration"`
	Target   float64  `json:"target"`
}

type Request struct {
	Name         string            `json:"name"`
	Method       string            `json:"method,omitempty"`
	Path         string            `json:"path"`
	Headers      map[string]string `json:"headers,omitempty"`
	Body         string            `json:"body,omitempty"`
	BodyFile     string            `json:"body_file,omitempty"`
	Weight       float64           `json:"weight,omitempty"`
	ExpectStatus []int             `json:"expect_status,omitempty"`
}

// Flow is an ordered list of steps executed by one virtual user. A step is either
// one request (sequential) or a group of requests fired concurrently (parallel).
type Flow struct {
	Name   string  `json:"name"`
	Weight float64 `json:"weight,omitempty"`
	Steps  []Step  `json:"steps"`
}

type Step struct {
	Request   string            `json:"request,omitempty"`
	Parallel  []string          `json:"parallel,omitempty"`
	Extract   map[string]string `json:"extract,omitempty"`
	ThinkTime Duration          `json:"think_time,omitzero"`
}

type DataSource struct {
	File string `json:"file"`
	Mode string `json:"mode,omitempty"` // sequential | random
}

type Thresholds struct {
	P50       Duration `json:"p50,omitzero"`
	P90       Duration `json:"p90,omitzero"`
	P95       Duration `json:"p95,omitzero"`
	P99       Duration `json:"p99,omitzero"`
	Max       Duration `json:"max,omitzero"`
	Mean      Duration `json:"mean,omitzero"`
	ErrorRate *float64 `json:"error_rate,omitempty"`
	MinRPS    float64  `json:"min_rps,omitempty"`
}

func (t Thresholds) Any() bool {
	return t.P50.Duration > 0 || t.P90.Duration > 0 || t.P95.Duration > 0 || t.P99.Duration > 0 ||
		t.Max.Duration > 0 || t.Mean.Duration > 0 || t.ErrorRate != nil || t.MinRPS > 0
}

// Load reads a JSON scenario file. Call Normalize before use.
func Load(path string) (*Scenario, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var s Scenario
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, describeJSONErr(raw, err))
	}
	s.dir = filepath.Dir(path)
	if s.Name == "" {
		s.Name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	return &s, nil
}

// Quick builds a single-request scenario from command-line flags.
func Quick(target, method, body string, headers map[string]string) *Scenario {
	name := strings.ToUpper(method)
	if name == "" {
		name = "GET"
		if body != "" {
			name = "POST"
		}
	}
	if u, err := url.Parse(stripTemplates(target)); err == nil && u.Path != "" {
		name += " " + u.Path
	} else {
		name += " /"
	}
	return &Scenario{
		Name:     "quick",
		Requests: []Request{{Name: name, Method: method, Path: target, Body: body, Headers: headers, Weight: 1}},
	}
}

// New returns a starter scenario for the editor.
func New() *Scenario {
	return &Scenario{
		Name:     "new-scenario",
		BaseURL:  "http://localhost:8080",
		Clients:  10,
		Duration: Duration{10 * time.Second},
		Requests: []Request{{Name: "home", Method: "GET", Path: "/", Weight: 1}},
	}
}

// Clone deep-copies the scenario (Normalize mutates, so runs work on a clone).
func (s *Scenario) Clone() *Scenario {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	var c Scenario
	if err := json.Unmarshal(b, &c); err != nil {
		panic(err)
	}
	c.dir = s.dir
	return &c
}

// SetFile records where the scenario lives, for resolving relative paths.
func (s *Scenario) SetFile(path string) { s.dir = filepath.Dir(path) }

// Save writes the scenario as indented JSON.
func (s *Scenario) Save(path string) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		return err
	}
	s.SetFile(path)
	return nil
}

// ResolvePath resolves p relative to the scenario file's directory.
func (s *Scenario) ResolvePath(p string) string {
	if p == "" || filepath.IsAbs(p) || s.dir == "" {
		return p
	}
	return filepath.Join(s.dir, p)
}

func IsAbsoluteURL(p string) bool {
	return strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://")
}

// Normalize fills defaults and validates the scenario, returning every problem at once.
func (s *Scenario) Normalize() error {
	var errs []string
	add := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }

	s.Model = strings.ToLower(strings.TrimSpace(s.Model))
	if s.Model == "" {
		if s.Rate > 0 {
			s.Model = ModelOpen
		} else {
			s.Model = ModelClosed
		}
	}
	if s.Model != ModelClosed && s.Model != ModelOpen {
		add(`model must be "closed" or "open", got %q`, s.Model)
	}
	if s.Timeout.Duration <= 0 {
		s.Timeout.Duration = 10 * time.Second
	}
	if s.Clients < 0 || s.Rate < 0 || s.MaxIterations < 0 {
		add("clients, rate and max_iterations must not be negative")
	}

	if len(s.Stages) > 0 {
		var total time.Duration
		maxTarget := 0.0
		for i, st := range s.Stages {
			if st.Duration.Duration <= 0 {
				add("stages[%d]: duration must be > 0", i)
			}
			if st.Target < 0 {
				add("stages[%d]: target must be >= 0", i)
			}
			total += st.Duration.Duration
			maxTarget = math.Max(maxTarget, st.Target)
		}
		s.Duration.Duration = total
		if s.Model == ModelClosed {
			s.Clients = int(math.Ceil(maxTarget))
			if s.Clients == 0 {
				add("stages: closed model needs at least one stage with target > 0 (target = clients)")
			}
		} else if maxTarget == 0 {
			add("stages: open model needs at least one stage with target > 0 (target = req/s)")
		}
	} else {
		if s.Duration.Duration <= 0 && s.MaxIterations <= 0 {
			s.Duration.Duration = 10 * time.Second
		}
		if s.Model == ModelClosed && s.Clients == 0 {
			s.Clients = 10
		}
		if s.Model == ModelOpen && s.Rate <= 0 {
			add("open model needs \"rate\" (iterations per second) or \"stages\"")
		}
	}
	if s.Model == ModelOpen && s.MaxInFlight <= 0 {
		s.MaxInFlight = 10000
	}

	if s.BaseURL != "" {
		s.BaseURL = strings.TrimRight(s.BaseURL, "/")
		if u, err := url.Parse(stripTemplates(s.BaseURL)); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			add("base_url %q must look like http://host:port", s.BaseURL)
		}
	}

	if len(s.Requests) == 0 {
		add("at least one entry in \"requests\" is required")
	}
	reqIdx := map[string]int{}
	for i := range s.Requests {
		r := &s.Requests[i]
		if r.Name == "" {
			r.Name = fmt.Sprintf("req%d", i+1)
		}
		if _, dup := reqIdx[r.Name]; dup {
			add("requests: duplicate name %q", r.Name)
		}
		reqIdx[r.Name] = i
		if r.BodyFile != "" {
			if r.Body != "" {
				add("request %q: set either body or body_file, not both", r.Name)
			}
			b, err := os.ReadFile(s.ResolvePath(r.BodyFile))
			if err != nil {
				add("request %q: body_file: %v", r.Name, err)
			}
			r.Body = string(b)
			r.BodyFile = ""
		}
		r.Method = strings.ToUpper(strings.TrimSpace(r.Method))
		if r.Method == "" {
			r.Method = "GET"
			if r.Body != "" {
				r.Method = "POST"
			}
		}
		if r.Path == "" {
			r.Path = "/"
		}
		if IsAbsoluteURL(r.Path) {
			if u, err := url.Parse(stripTemplates(r.Path)); err != nil || u.Host == "" {
				add("request %q: invalid url %q", r.Name, r.Path)
			}
		} else if s.BaseURL == "" {
			add("request %q: path %q is relative but base_url is not set", r.Name, r.Path)
		}
		if r.Weight < 0 {
			add("request %q: weight must be >= 0", r.Name)
		}
		for _, c := range r.ExpectStatus {
			if c < 100 || c > 599 {
				add("request %q: expect_status %d is not an HTTP status", r.Name, c)
			}
		}
	}

	flowNames := map[string]bool{}
	for i := range s.Flows {
		f := &s.Flows[i]
		if f.Name == "" {
			f.Name = fmt.Sprintf("flow%d", i+1)
		}
		if flowNames[f.Name] {
			add("flows: duplicate name %q", f.Name)
		}
		flowNames[f.Name] = true
		if f.Weight < 0 {
			add("flow %q: weight must be >= 0", f.Name)
		}
		if len(f.Steps) == 0 {
			add("flow %q: needs at least one step", f.Name)
		}
		for j, st := range f.Steps {
			where := fmt.Sprintf("flow %q step %d", f.Name, j+1)
			switch {
			case st.Request != "" && len(st.Parallel) > 0:
				add("%s: set either \"request\" or \"parallel\", not both", where)
			case st.Request == "" && len(st.Parallel) == 0:
				add("%s: needs \"request\" or \"parallel\"", where)
			case st.Request != "":
				if _, ok := reqIdx[st.Request]; !ok {
					add("%s: unknown request %q", where, st.Request)
				}
			default:
				if len(st.Extract) > 0 {
					add("%s: extract is only supported on single-request steps", where)
				}
				for _, n := range st.Parallel {
					if _, ok := reqIdx[n]; !ok {
						add("%s: unknown request %q", where, n)
					}
				}
			}
			for k, v := range st.Extract {
				if k == "" || v == "" {
					add("%s: extract entries need a variable name and a JSON path", where)
				}
			}
		}
	}

	total := 0.0
	for _, r := range s.Requests {
		total += r.Weight
	}
	for _, f := range s.Flows {
		total += f.Weight
	}
	if total == 0 {
		// Nothing weighted: flows are the workload if there are any, otherwise every request equally.
		if len(s.Flows) > 0 {
			for i := range s.Flows {
				s.Flows[i].Weight = 1
			}
		} else {
			for i := range s.Requests {
				s.Requests[i].Weight = 1
			}
		}
	}

	if s.Data != nil {
		if s.Data.File == "" {
			add("data.file is required")
		}
		s.Data.File = s.ResolvePath(s.Data.File)
		s.Data.Mode = strings.ToLower(s.Data.Mode)
		if s.Data.Mode == "" {
			s.Data.Mode = "sequential"
		}
		if s.Data.Mode != "sequential" && s.Data.Mode != "random" {
			add(`data.mode must be "sequential" or "random"`)
		}
	}
	if er := s.Thresholds.ErrorRate; er != nil && (*er < 0 || *er > 1) {
		add("thresholds.error_rate is a fraction between 0 and 1 (e.g. 0.01 for 1%%)")
	}

	if len(errs) > 0 {
		return errors.New("invalid scenario:\n  - " + strings.Join(errs, "\n  - "))
	}
	return nil
}

// RequestIndex returns the index of the named request, or -1.
func (s *Scenario) RequestIndex(name string) int {
	for i, r := range s.Requests {
		if r.Name == name {
			return i
		}
	}
	return -1
}

// TargetHosts lists the distinct hostnames the scenario will hit.
func (s *Scenario) TargetHosts() []string {
	seen := map[string]bool{}
	var out []string
	addURL := func(raw string) {
		u, err := url.Parse(stripTemplates(raw))
		if err != nil || u.Host == "" {
			return
		}
		h := u.Hostname()
		if !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	if s.BaseURL != "" {
		addURL(s.BaseURL)
	}
	for _, r := range s.Requests {
		if IsAbsoluteURL(r.Path) {
			addURL(r.Path)
		}
	}
	return out
}

var templateRe = regexp.MustCompile(`\{\{[^}]*\}\}`)

func stripTemplates(s string) string { return templateRe.ReplaceAllString(s, "x") }

func describeJSONErr(raw []byte, err error) error {
	var se *json.SyntaxError
	var te *json.UnmarshalTypeError
	off := int64(-1)
	if errors.As(err, &se) {
		off = se.Offset
	} else if errors.As(err, &te) {
		off = te.Offset
	}
	if off < 0 {
		return err
	}
	line, col := 1, 1
	for i := int64(0); i < off && i < int64(len(raw)); i++ {
		if raw[i] == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return fmt.Errorf("line %d, column %d: %w", line, col, err)
}
