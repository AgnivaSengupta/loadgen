// Package engine turns a scenario into HTTP load.
//
// Two load models:
//
//   - closed: a fixed pool of virtual users (goroutines). Each VU picks an item
//     from the weighted mix, runs it to completion, optionally sleeps
//     (think_time) and repeats. Concurrency is bounded by the number of VUs.
//   - open: a dispatcher starts iterations at the target arrival rate whether or
//     not earlier ones have finished. Latency is measured from the *intended*
//     start time, so a slow server cannot hide its queueing delay
//     (avoids "coordinated omission").
//
// An iteration is either a single request or a flow. A flow's steps run in
// order (sequential); a "parallel" step fans out several requests at once.
package engine

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/agniv/loadgen/internal/scenario"
	"github.com/agniv/loadgen/internal/stats"
	"github.com/agniv/loadgen/internal/tmpl"
)

const maxExtractBody = 10 << 20

type header struct {
	key string
	val *tmpl.Template
}

type compiledReq struct {
	name    string
	method  string
	url     *tmpl.Template
	headers []header
	body    *tmpl.Template
	expect  map[int]bool
}

func (r *compiledReq) accepts(code int) bool {
	if len(r.expect) == 0 {
		return code >= 200 && code < 400
	}
	return r.expect[code]
}

type extractor struct {
	name string
	path tmpl.Path
}

type compiledStep struct {
	req      int // -1 for a parallel step
	parallel []int
	extract  []extractor
	think    time.Duration
}

type compiledFlow struct {
	name  string
	steps []compiledStep
}

type mixItem struct {
	flow bool
	idx  int
}

type dataset struct {
	rows   []map[string]string
	random bool
	next   atomic.Uint64
}

func (d *dataset) pick(r *rand.Rand) map[string]string {
	if d.random {
		return d.rows[r.IntN(len(d.rows))]
	}
	return d.rows[(d.next.Add(1)-1)%uint64(len(d.rows))]
}

type Engine struct {
	sc     *scenario.Scenario
	client *http.Client
	reqs   []compiledReq
	flows  []compiledFlow
	mix    []mixItem
	cum    []float64
	data   *dataset
	col    *stats.Collector
	seed   uint64

	seq        atomic.Uint64
	vuID       atomic.Uint64
	iterations atomic.Int64
	dropped    atomic.Int64
	inflight   atomic.Int64
	busy       atomic.Int64
	target     atomic.Uint64 // float64 bits: clients (closed) or req/s (open)
	manual     atomic.Bool   // target set interactively; stages no longer apply
	paused     atomic.Bool
	start      time.Time

	// run state used to spawn closed-model workers on demand
	wmu     sync.Mutex
	wg      sync.WaitGroup
	workers int
	stopped bool
	runCtx  context.Context
	reqCtx  context.Context
	stopRun context.CancelFunc
}

// maxWorkers guards against runaway interactive increases.
const maxWorkers = 100000

// New compiles a normalized scenario. All template and path errors surface here,
// before any load is generated.
func New(sc *scenario.Scenario) (*Engine, error) {
	e := &Engine{sc: sc, client: newClient(sc), seed: rand.Uint64()}

	for _, r := range sc.Requests {
		raw := r.Path
		if !scenario.IsAbsoluteURL(raw) {
			if !strings.HasPrefix(raw, "/") {
				raw = "/" + raw
			}
			raw = sc.BaseURL + raw
		}
		u, err := tmpl.Compile(raw)
		if err != nil {
			return nil, fmt.Errorf("request %q url: %w", r.Name, err)
		}
		cr := compiledReq{name: r.Name, method: r.Method, url: u}
		merged := map[string]string{}
		for k, v := range sc.Headers {
			merged[http.CanonicalHeaderKey(k)] = v
		}
		for k, v := range r.Headers {
			merged[http.CanonicalHeaderKey(k)] = v
		}
		keys := make([]string, 0, len(merged))
		for k := range merged {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			t, err := tmpl.Compile(merged[k])
			if err != nil {
				return nil, fmt.Errorf("request %q header %s: %w", r.Name, k, err)
			}
			cr.headers = append(cr.headers, header{k, t})
		}
		if r.Body != "" {
			if cr.body, err = tmpl.Compile(r.Body); err != nil {
				return nil, fmt.Errorf("request %q body: %w", r.Name, err)
			}
		}
		if len(r.ExpectStatus) > 0 {
			cr.expect = map[int]bool{}
			for _, c := range r.ExpectStatus {
				cr.expect[c] = true
			}
		}
		e.reqs = append(e.reqs, cr)
	}

	for _, f := range sc.Flows {
		cf := compiledFlow{name: f.Name}
		for _, st := range f.Steps {
			cs := compiledStep{req: -1, think: st.ThinkTime.Duration}
			if st.Request != "" {
				cs.req = sc.RequestIndex(st.Request)
			}
			for _, n := range st.Parallel {
				cs.parallel = append(cs.parallel, sc.RequestIndex(n))
			}
			names := make([]string, 0, len(st.Extract))
			for k := range st.Extract {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				p, err := tmpl.ParsePath(st.Extract[k])
				if err != nil {
					return nil, fmt.Errorf("flow %q: %w", f.Name, err)
				}
				cs.extract = append(cs.extract, extractor{k, p})
			}
			cf.steps = append(cf.steps, cs)
		}
		e.flows = append(e.flows, cf)
	}

	total := 0.0
	for i, r := range sc.Requests {
		if r.Weight > 0 {
			total += r.Weight
			e.mix = append(e.mix, mixItem{idx: i})
			e.cum = append(e.cum, total)
		}
	}
	for i, f := range sc.Flows {
		if f.Weight > 0 {
			total += f.Weight
			e.mix = append(e.mix, mixItem{flow: true, idx: i})
			e.cum = append(e.cum, total)
		}
	}
	if len(e.mix) == 0 {
		return nil, errors.New("nothing to run: every request and flow has weight 0")
	}

	if sc.Data != nil {
		d, err := loadCSV(sc.Data.File, sc.Data.Mode == "random")
		if err != nil {
			return nil, err
		}
		e.data = d
	}

	reqNames := make([]string, len(e.reqs))
	for i, r := range e.reqs {
		reqNames[i] = r.name
	}
	flowNames := make([]string, len(e.flows))
	for i, f := range e.flows {
		flowNames[i] = f.name
	}
	e.col = stats.NewCollector(reqNames, flowNames, e.activeNow)
	return e, nil
}

func loadCSV(path string, random bool) (*dataset, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("data file: %w", err)
	}
	defer f.Close()
	recs, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	if len(recs) < 2 {
		return nil, fmt.Errorf("data file %s: needs a header row and at least one data row", path)
	}
	d := &dataset{random: random}
	head := recs[0]
	for _, rec := range recs[1:] {
		row := make(map[string]string, len(head))
		for i, h := range head {
			if i < len(rec) {
				row[strings.TrimSpace(h)] = rec[i]
			}
		}
		d.rows = append(d.rows, row)
	}
	return d, nil
}

func newClient(sc *scenario.Scenario) *http.Client {
	idle := sc.Clients
	if sc.Model == scenario.ModelOpen {
		idle = sc.MaxInFlight
	}
	if idle < 100 {
		idle = 100
	}
	dialer := &net.Dialer{Timeout: sc.Timeout.Duration, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		Proxy:               nil, // never route load through an env proxy
		DialContext:         dialer.DialContext,
		MaxIdleConns:        idle,
		MaxIdleConnsPerHost: idle,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: sc.Timeout.Duration,
		DisableCompression:  true,
		DisableKeepAlives:   sc.HTTP.DisableKeepAlive,
		ForceAttemptHTTP2:   sc.HTTP.HTTP2,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: sc.HTTP.InsecureTLS}, //nolint:gosec // opt-in
	}
	return &http.Client{Transport: tr, Timeout: sc.Timeout.Duration}
}

// Status is a snapshot for progress output.
type Status struct {
	Elapsed    time.Duration
	Total      int64
	Failed     int64
	Iterations int64
	Dropped    int64
	Active     float64
	Target     float64
	Last       stats.Point
	HasPoint   bool
}

func (e *Engine) Status() Status {
	l := e.col.Live()
	return Status{
		Elapsed:    time.Since(e.start),
		Total:      l.Total,
		Failed:     l.Failed,
		Iterations: e.iterations.Load(),
		Dropped:    e.dropped.Load(),
		Active:     e.activeNow(),
		Target:     e.effTarget(),
		Last:       l.Last,
		HasPoint:   l.Has,
	}
}

func (e *Engine) activeNow() float64 {
	if e.sc.Model == scenario.ModelOpen {
		return float64(e.inflight.Load())
	}
	return float64(e.busy.Load())
}

func (e *Engine) getTarget() float64  { return math.Float64frombits(e.target.Load()) }
func (e *Engine) setTarget(v float64) { e.target.Store(math.Float64bits(v)) }

// effTarget is the target workers obey (0 while paused).
func (e *Engine) effTarget() float64 {
	if e.paused.Load() {
		return 0
	}
	return e.getTarget()
}

// Live returns the latest per-second statistics snapshot.
func (e *Engine) Live() stats.Live { return e.col.Live() }

// Target is the configured clients (closed) or req/s (open).
func (e *Engine) Target() float64 { return e.getTarget() }

// SetTarget changes clients (closed) or req/s (open) during a run. From then on
// stages no longer drive the target.
func (e *Engine) SetTarget(v float64) {
	if v < 0 {
		v = 0
	}
	if e.sc.Model == scenario.ModelClosed {
		v = math.Min(math.Round(v), maxWorkers)
	}
	e.manual.Store(true)
	e.setTarget(v)
	e.ensureWorkers()
}

func (e *Engine) Manual() bool     { return e.manual.Load() }
func (e *Engine) Paused() bool     { return e.paused.Load() }
func (e *Engine) SetPaused(p bool) { e.paused.Store(p) }
func (e *Engine) Elapsed() time.Duration {
	if e.start.IsZero() {
		return 0
	}
	return time.Since(e.start)
}

func (e *Engine) targetAt(el time.Duration) float64 {
	if len(e.sc.Stages) == 0 {
		if e.sc.Model == scenario.ModelOpen {
			return e.sc.Rate
		}
		return float64(e.sc.Clients)
	}
	prev := 0.0
	var acc time.Duration
	for _, st := range e.sc.Stages {
		d := st.Duration.Duration
		if el < acc+d {
			frac := float64(el-acc) / float64(d)
			return prev + (st.Target-prev)*frac
		}
		acc += d
		prev = st.Target
	}
	return prev
}

// Run generates load until the duration elapses, max_iterations is reached or
// ctx is cancelled, then waits (up to the request timeout) for in-flight
// requests and returns the report.
func (e *Engine) Run(ctx context.Context) *stats.Report {
	e.start = time.Now()
	e.setTarget(e.targetAt(0))
	e.col.Start()

	runCtx, cancelRun := context.WithCancel(ctx)
	if d := e.sc.Duration.Duration; d > 0 {
		runCtx, cancelRun = context.WithTimeout(ctx, d)
	}
	defer cancelRun()
	reqCtx, cancelReq := context.WithCancel(context.Background())
	defer cancelReq()

	if len(e.sc.Stages) > 0 {
		go func() {
			t := time.NewTicker(50 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-runCtx.Done():
					return
				case <-t.C:
					if !e.manual.Load() {
						e.setTarget(e.targetAt(time.Since(e.start)))
						e.ensureWorkers()
					}
				}
			}
		}()
	}

	e.wmu.Lock()
	e.runCtx, e.reqCtx, e.stopRun = runCtx, reqCtx, cancelRun
	e.wmu.Unlock()
	if e.sc.Model == scenario.ModelOpen {
		e.runOpen(runCtx, reqCtx, cancelRun, &e.wg)
	} else {
		e.ensureWorkers()
		<-runCtx.Done()
	}
	measured := time.Since(e.start)
	e.wmu.Lock()
	e.stopped = true
	e.wmu.Unlock()

	drained := make(chan struct{})
	go func() { e.wg.Wait(); close(drained) }()
	select {
	case <-drained:
	case <-time.After(e.drainGrace()):
		cancelReq()
		<-drained
	}

	e.col.Stop()
	rep := e.col.Report(measured)
	rep.Scenario = e.sc.Name
	rep.Model = e.sc.Model
	rep.Iterations = e.iterations.Load()
	rep.Dropped = e.dropped.Load()
	return rep
}

// drainGrace bounds how long Run waits for in-flight iterations after load
// stops: enough for the longest flow's think time plus one request timeout.
func (e *Engine) drainGrace() time.Duration {
	g := e.sc.Timeout.Duration + 500*time.Millisecond
	for _, f := range e.flows {
		var think time.Duration
		for _, st := range f.steps {
			think += st.think
		}
		g = max(g, think+e.sc.Timeout.Duration)
	}
	return g
}

func (e *Engine) newVU() *vu {
	r := rand.New(rand.NewPCG(e.seed, e.vuID.Add(1)))
	return &vu{rng: r, ctx: tmpl.Ctx{Rand: r, Vars: map[string]string{}}}
}

type vu struct {
	rng *rand.Rand
	ctx tmpl.Ctx
}

// claim reserves one iteration; false once max_iterations is reached.
func (e *Engine) claim() bool {
	n := e.iterations.Add(1)
	if max := e.sc.MaxIterations; max > 0 && n > max {
		e.iterations.Add(-1)
		return false
	}
	return true
}

// ensureWorkers spawns closed-model virtual users up to the current target.
// Workers above the target idle, so lowering the target never kills goroutines.
func (e *Engine) ensureWorkers() {
	if e.sc.Model != scenario.ModelClosed {
		return
	}
	e.wmu.Lock()
	defer e.wmu.Unlock()
	if e.stopped || e.runCtx == nil {
		return
	}
	need := int(math.Ceil(e.getTarget()))
	for e.workers < need && e.workers < maxWorkers {
		id := e.workers
		e.workers++
		e.wg.Add(1)
		go e.closedWorker(id)
	}
}

func (e *Engine) closedWorker(id int) {
	defer e.wg.Done()
	runCtx := e.runCtx
	v := e.newVU()
	active := false
	defer func() {
		if active {
			e.busy.Add(-1)
		}
	}()
	for runCtx.Err() == nil {
		// During ramps, pauses or manual decreases only the first `target` VUs work.
		if float64(id) >= e.effTarget() {
			if active {
				e.busy.Add(-1)
				active = false
			}
			sleepCtx(runCtx, 25*time.Millisecond)
			continue
		}
		if !active {
			e.busy.Add(1)
			active = true
		}
		if !e.claim() {
			e.stopRun()
			return
		}
		e.iteration(e.reqCtx, v, time.Time{})
		if e.sc.ThinkTime.Duration > 0 {
			sleepCtx(runCtx, e.sc.ThinkTime.Duration)
		}
	}
}

func (e *Engine) runOpen(runCtx, reqCtx context.Context, stop context.CancelFunc, wg *sync.WaitGroup) {
	pool := sync.Pool{New: func() any { return e.newVU() }}
	next := time.Now()
	for runCtx.Err() == nil {
		rate := e.effTarget()
		if rate <= 0 {
			sleepCtx(runCtx, 10*time.Millisecond)
			next = time.Now()
			continue
		}
		next = next.Add(time.Duration(float64(time.Second) / rate))
		if d := time.Until(next); d > 0 {
			if !sleepCtx(runCtx, d) {
				return
			}
		}
		if e.inflight.Load() >= int64(e.sc.MaxInFlight) {
			e.dropped.Add(1) // generator (or server) saturated: report instead of silently slowing down
			continue
		}
		if !e.claim() {
			stop()
			return
		}
		e.inflight.Add(1)
		wg.Add(1)
		intended := next
		go func() {
			defer wg.Done()
			defer e.inflight.Add(-1)
			v := pool.Get().(*vu)
			e.iteration(reqCtx, v, intended)
			pool.Put(v)
		}()
	}
}

func (e *Engine) pick(r *rand.Rand) mixItem {
	if len(e.mix) == 1 {
		return e.mix[0]
	}
	x := r.Float64() * e.cum[len(e.cum)-1]
	i := sort.SearchFloat64s(e.cum, x)
	if i >= len(e.mix) {
		i = len(e.mix) - 1
	}
	return e.mix[i]
}

func (e *Engine) iteration(reqCtx context.Context, v *vu, intended time.Time) {
	item := e.pick(v.rng)
	v.ctx.Seq = e.seq.Add(1)
	clear(v.ctx.Vars)
	if e.data != nil {
		v.ctx.Data = e.data.pick(v.rng)
	}
	if !item.flow {
		e.doRequest(reqCtx, v, item.idx, false, intended)
		return
	}
	e.runFlow(reqCtx, v, item.idx, intended)
}

// runFlow runs every step of a started flow, even if the run's duration ends
// mid-way (in-flight work is drained). Only a hard stop (reqCtx) abandons it.
func (e *Engine) runFlow(reqCtx context.Context, v *vu, fi int, intended time.Time) {
	f := &e.flows[fi]
	start := time.Now()
	if !intended.IsZero() && intended.Before(start) {
		start = intended
	}
	fail := stats.ErrNone
	for si := range f.steps {
		if reqCtx.Err() != nil {
			return // hard stop: don't count a partial flow
		}
		st := &f.steps[si]
		stepIntended := time.Time{}
		if si == 0 {
			stepIntended = intended
		}
		if st.req >= 0 {
			ok, body := e.doRequest(reqCtx, v, st.req, len(st.extract) > 0, stepIntended)
			if !ok {
				fail = stats.ErrFlowAborted
				break
			}
			if len(st.extract) > 0 && !e.extract(v, st, body) {
				fail = stats.ErrExtract
				break
			}
		} else {
			var wg sync.WaitGroup
			var failed atomic.Bool
			for _, ri := range st.parallel {
				sub := &vu{rng: rand.New(rand.NewPCG(v.rng.Uint64(), v.rng.Uint64()))}
				sub.ctx = tmpl.Ctx{Rand: sub.rng, Seq: v.ctx.Seq, Vars: v.ctx.Vars, Data: v.ctx.Data}
				wg.Add(1)
				go func(ri int) {
					defer wg.Done()
					if ok, _ := e.doRequest(reqCtx, sub, ri, false, stepIntended); !ok {
						failed.Store(true)
					}
				}(ri)
			}
			wg.Wait()
			if failed.Load() {
				fail = stats.ErrFlowAborted
				break
			}
		}
		if st.think > 0 && !sleepCtx(reqCtx, st.think) {
			return
		}
	}
	if reqCtx.Err() != nil {
		return
	}
	e.col.Record(stats.Result{Kind: stats.KindFlow, Index: int32(fi), Err: fail, Latency: time.Since(start)})
}

func (e *Engine) extract(v *vu, st *compiledStep, body []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return false
	}
	for _, ex := range st.extract {
		val, err := ex.path.Lookup(doc)
		if err != nil {
			return false
		}
		v.ctx.Vars[ex.name] = val
	}
	return true
}

func (e *Engine) doRequest(ctx context.Context, v *vu, ri int, wantBody bool, intended time.Time) (bool, []byte) {
	r := &e.reqs[ri]
	res := stats.Result{Kind: stats.KindRequest, Index: int32(ri)}

	var body io.Reader
	if r.body != nil {
		body = strings.NewReader(r.body.Render(&v.ctx))
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.url.Render(&v.ctx), body)
	if err != nil {
		res.Err = stats.ErrOther
		e.col.Record(res)
		return false, nil
	}
	for _, h := range r.headers {
		val := h.val.Render(&v.ctx)
		if h.key == "Host" {
			req.Host = val
		} else {
			req.Header.Set(h.key, val)
		}
	}

	start := time.Now()
	if !intended.IsZero() && intended.Before(start) {
		start = intended
	}
	resp, err := e.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return false, nil // hard stop, not a server failure
		}
		res.Err = classify(err)
		res.Latency = time.Since(start)
		e.col.Record(res)
		return false, nil
	}

	var data []byte
	if wantBody {
		data, err = io.ReadAll(io.LimitReader(resp.Body, maxExtractBody))
		res.Bytes = int64(len(data))
	} else {
		res.Bytes, err = io.Copy(io.Discard, resp.Body)
	}
	resp.Body.Close()
	res.Latency = time.Since(start)
	res.Status = int32(resp.StatusCode)

	ok := r.accepts(resp.StatusCode)
	switch {
	case !ok:
		res.Err = stats.ErrStatus
	case err != nil:
		if ctx.Err() != nil {
			return false, nil
		}
		res.Err = classify(err)
		ok = false
	}
	e.col.Record(res)
	return ok, data
}

func classify(err error) stats.ErrKind {
	var ne net.Error
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr):
		return stats.ErrDNS
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return stats.ErrTimeout
	case errors.Is(err, syscall.ECONNREFUSED):
		return stats.ErrConnRefused
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE),
		errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return stats.ErrConnReset
	case errors.Is(err, syscall.EADDRNOTAVAIL):
		return stats.ErrPorts
	case errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENFILE):
		return stats.ErrFiles
	}
	return stats.ErrOther
}

// sleepCtx sleeps for d; returns false if ctx ended first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
