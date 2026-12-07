// Package stats records latencies and outcomes. The histogram is a log-linear
// (HDR-style) bucket array: constant memory, O(1) record, <1% value error.
package stats

import (
	"math"
	"math/bits"
)

const (
	subBits    = 7
	subCount   = 1 << subBits // values below this are exact
	halfSub    = subCount / 2
	maxExp     = 40
	numBuckets = subCount + maxExp*halfSub
)

// Histogram stores values in microseconds. Not safe for concurrent use; the
// collector goroutine owns every histogram.
type Histogram struct {
	counts [numBuckets]uint64
	total  uint64
	min    int64
	max    int64
	sum    float64
}

func NewHistogram() *Histogram { return &Histogram{min: math.MaxInt64} }

func bucketOf(v int64) int {
	if v < 0 {
		v = 0
	}
	if v < subCount {
		return int(v)
	}
	exp := bits.Len64(uint64(v)) - subBits
	idx := subCount + (exp-1)*halfSub + int(uint64(v)>>uint(exp)) - halfSub
	if idx >= numBuckets {
		idx = numBuckets - 1
	}
	return idx
}

// bucketValue returns the midpoint of a bucket.
func bucketValue(idx int) int64 {
	if idx < subCount {
		return int64(idx)
	}
	exp := (idx-subCount)/halfSub + 1
	m := int64((idx-subCount)%halfSub + halfSub)
	return m<<uint(exp) + (int64(1)<<uint(exp))/2
}

func (h *Histogram) Record(v int64) {
	h.counts[bucketOf(v)]++
	h.total++
	h.sum += float64(v)
	if v < h.min {
		h.min = v
	}
	if v > h.max {
		h.max = v
	}
}

func (h *Histogram) Count() uint64 { return h.total }

func (h *Histogram) Reset() {
	h.counts = [numBuckets]uint64{}
	h.total, h.sum, h.min, h.max = 0, 0, math.MaxInt64, 0
}

func (h *Histogram) Min() int64 {
	if h.total == 0 {
		return 0
	}
	return h.min
}
func (h *Histogram) Max() int64 { return h.max }

func (h *Histogram) Mean() float64 {
	if h.total == 0 {
		return 0
	}
	return h.sum / float64(h.total)
}

// Quantile returns the value at q (0..1), e.g. 0.99 for p99.
func (h *Histogram) Quantile(q float64) int64 {
	if h.total == 0 {
		return 0
	}
	target := uint64(math.Ceil(q * float64(h.total)))
	if target < 1 {
		target = 1
	}
	var cum uint64
	for i, c := range h.counts {
		cum += c
		if cum >= target {
			v := bucketValue(i)
			if v > h.max {
				v = h.max
			}
			if v < h.min {
				v = h.min
			}
			return v
		}
	}
	return h.max
}
