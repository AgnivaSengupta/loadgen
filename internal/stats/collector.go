package stats

import (
	"sort"
	"strconv"
	"sync"
	"time"
)

type Kind uint8

const (
	KindRequest Kind = iota
	KindFlow
)

type ErrKind uint8

const (
	ErrNone ErrKind = iota
	ErrTimeout
	ErrConnRefused
	ErrConnReset
	ErrDNS
	ErrPorts
	ErrFiles
	ErrStatus
	ErrExtract
	ErrFlowAborted
	ErrOther
)

var errNames = [...]string{
	"", "timeout", "connection_refused", "connection_reset", "dns",
	"ephemeral_ports_exhausted", "too_many_open_files", "unexpected_status",
	"extract_failed", "flow_step_failed", "other",
}

func (e ErrKind) String() string { return errNames[e] }

// Result is one finished request or flow, sent from workers to the collector.
type Result struct {
	Kind    Kind
	Index   int32
	Status  int32
	Err     ErrKind
	Latency time.Duration
	Bytes   int64
}

type series struct {
	name   string
	hist   *Histogram
	count  int64
	failed int64
	bytes  int64
	winN   int64
}

func newSeries(name string) *series { return &series{name: name, hist: NewHistogram()} }

func (s *series) add(r *Result) {
	s.count++
	s.winN++
	if r.Err != ErrNone {
		s.failed++
	}
	s.bytes += r.Bytes
	s.hist.Record(r.Latency.Microseconds())
}

// Point is one second of the run timeline.
type Point struct {
	T         float64 `json:"t"`
	RPS       float64 `json:"rps"`
	ErrorRate float64 `json:"error_rate"`
	P50       float64 `json:"p50_ms"`
	P95       float64 `json:"p95_ms"`
	P99       float64 `json:"p99_ms"`
	Active    float64 `json:"active"`
}

// SeriesLive is the live view of one request or flow.
type SeriesLive struct {
	Name    string
	Count   int64
	Failed  int64
	RPS     float64 // last second
	Latency Latency // cumulative
}

// Live is a snapshot rebuilt once per second for progress displays.
type Live struct {
	Total    int64
	Failed   int64
	Last     Point
	Has      bool
	Latency  Latency // cumulative, all requests
	Timeline []Point // most recent points (capped)
	Requests []SeriesLive
	Flows    []SeriesLive
	Status   map[string]int64
	Errors   map[string]int64
}

const liveTimelineCap = 900

// Collector is the single owner of all statistics. Workers send Results over a
// buffered channel, so the hot path never takes a lock.
type Collector struct {
	ch       chan Result
	done     chan struct{}
	activeFn func() float64

	reqs   []*series
	flows  []*series
	all    *series
	window *Histogram
	winN   int64
	winErr int64

	status map[int32]int64
	errs   map[ErrKind]int64

	start    time.Time
	lastTick time.Time
	timeline []Point

	mu   sync.Mutex
	live Live
}

func NewCollector(reqNames, flowNames []string, activeFn func() float64) *Collector {
	c := &Collector{
		ch:       make(chan Result, 1<<16),
		done:     make(chan struct{}),
		activeFn: activeFn,
		all:      newSeries("all"),
		window:   NewHistogram(),
		status:   map[int32]int64{},
		errs:     map[ErrKind]int64{},
	}
	for _, n := range reqNames {
		c.reqs = append(c.reqs, newSeries(n))
	}
	for _, n := range flowNames {
		c.flows = append(c.flows, newSeries(n))
	}
	return c
}

func (c *Collector) Start() {
	c.start = time.Now()
	c.lastTick = c.start
	go c.loop()
}

func (c *Collector) Record(r Result) { c.ch <- r }

// Stop must be called after every producer has finished.
func (c *Collector) Stop() {
	close(c.ch)
	<-c.done
}

func (c *Collector) Live() Live {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.live
}

func (c *Collector) loop() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case r, ok := <-c.ch:
			if !ok {
				if time.Since(c.lastTick) > 200*time.Millisecond {
					c.flush()
				}
				close(c.done)
				return
			}
			c.add(&r)
		case <-tick.C:
			c.flush()
		}
	}
}

func (c *Collector) add(r *Result) {
	if r.Kind == KindFlow {
		c.flows[r.Index].add(r)
		return
	}
	c.reqs[r.Index].add(r)
	c.all.add(r)
	c.window.Record(r.Latency.Microseconds())
	c.winN++
	if r.Err != ErrNone {
		c.winErr++
		c.errs[r.Err]++
	}
	if r.Status > 0 {
		c.status[r.Status]++
	}
}

func (c *Collector) flush() {
	now := time.Now()
	dt := now.Sub(c.lastTick).Seconds()
	c.lastTick = now
	p := Point{T: round(now.Sub(c.start).Seconds(), 1)}
	if dt > 0 {
		p.RPS = round(float64(c.winN)/dt, 1)
	}
	if c.winN > 0 {
		p.ErrorRate = round(float64(c.winErr)/float64(c.winN), 4)
		p.P50 = us2ms(c.window.Quantile(0.50))
		p.P95 = us2ms(c.window.Quantile(0.95))
		p.P99 = us2ms(c.window.Quantile(0.99))
	}
	if c.activeFn != nil {
		p.Active = round(c.activeFn(), 1)
	}
	c.timeline = append(c.timeline, p)
	c.window.Reset()
	c.winN, c.winErr = 0, 0

	live := Live{
		Total: c.all.count, Failed: c.all.failed, Last: p, Has: true,
		Latency: latencyOf(c.all.hist),
		Status:  make(map[string]int64, len(c.status)),
		Errors:  make(map[string]int64, len(c.errs)),
	}
	tl := c.timeline
	if len(tl) > liveTimelineCap {
		tl = tl[len(tl)-liveTimelineCap:]
	}
	live.Timeline = append([]Point(nil), tl...)
	snap := func(ss []*series) []SeriesLive {
		out := make([]SeriesLive, len(ss))
		for i, s := range ss {
			out[i] = SeriesLive{Name: s.name, Count: s.count, Failed: s.failed, Latency: latencyOf(s.hist)}
			if dt > 0 {
				out[i].RPS = round(float64(s.winN)/dt, 1)
			}
			s.winN = 0
		}
		return out
	}
	live.Requests = snap(c.reqs)
	live.Flows = snap(c.flows)
	for code, n := range c.status {
		live.Status[strconv.Itoa(int(code))] = n
	}
	for k, n := range c.errs {
		live.Errors[k.String()] = n
	}

	c.mu.Lock()
	c.live = live
	c.mu.Unlock()
}

// Report builds the final report. Call after Stop. measured is the time spent
// issuing load (used for req/s).
func (c *Collector) Report(measured time.Duration) *Report {
	secs := measured.Seconds()
	r := &Report{
		StartedAt:     c.start,
		DurationS:     round(secs, 3),
		Requests:      c.all.count,
		Failed:        c.all.failed,
		BytesReceived: c.all.bytes,
		Latency:       latencyOf(c.all.hist),
		StatusCodes:   map[string]int64{},
		Errors:        map[string]int64{},
		Timeline:      c.timeline,
	}
	if r.Requests > 0 {
		r.ErrorRate = round(float64(r.Failed)/float64(r.Requests), 5)
	}
	if secs > 0 {
		r.RPS = round(float64(r.Requests)/secs, 2)
	}
	for code, n := range c.status {
		r.StatusCodes[strconv.Itoa(int(code))] = n
	}
	for k, n := range c.errs {
		r.Errors[k.String()] = n
	}
	for _, s := range c.reqs {
		r.PerRequest = append(r.PerRequest, seriesReport(s, secs))
	}
	for _, s := range c.flows {
		if s.count > 0 {
			r.Flows = append(r.Flows, seriesReport(s, secs))
		}
	}
	sort.SliceStable(r.PerRequest, func(i, j int) bool { return r.PerRequest[i].Count > r.PerRequest[j].Count })
	return r
}

func seriesReport(s *series, secs float64) SeriesReport {
	sr := SeriesReport{Name: s.name, Count: s.count, Failed: s.failed, Bytes: s.bytes, Latency: latencyOf(s.hist)}
	if s.count > 0 {
		sr.ErrorRate = round(float64(s.failed)/float64(s.count), 5)
	}
	if secs > 0 {
		sr.RPS = round(float64(s.count)/secs, 2)
	}
	return sr
}
