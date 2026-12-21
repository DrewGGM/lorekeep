//go:build perf

package embed

import (
	"math"
	"runtime"
	"slices"
	"testing"
	"time"
)

// TestTopKLatencyBudget is FF-5: an exact top-k over 50,000 vectors of 1,024
// dimensions, more than the memories of one long session, stays within
// 30 ms at the 95th percentile.
func TestTopKLatencyBudget(t *testing.T) {
	const (
		count, dim, k, queries = 50_000, 1024, 8, 60
		budget                 = 30 * time.Millisecond
	)
	// A fixed xorshift sequence: the same vectors on every run.
	state := uint32(2463534242)
	vector := func() []float32 {
		v := make([]float32, dim)
		for i := range v {
			state ^= state << 13
			state ^= state >> 17
			state ^= state << 5
			v[i] = float32(state)/math.MaxUint32*2 - 1
		}
		return v
	}
	vecs := make([][]float32, count)
	for i := range vecs {
		vecs[i] = vector()
	}
	took := make([]time.Duration, queries)
	for i := range took {
		q := vector()
		start := time.Now()
		hits := TopK(q, vecs, k)
		took[i] = time.Since(start)
		if len(hits) != k {
			t.Fatalf("TopK returned %d hits, want %d", len(hits), k)
		}
	}
	slices.Sort(took)
	p95 := took[len(took)*95/100]
	t.Logf("TopK over %d x %d with GOMAXPROCS %d: p50 %v, p95 %v, max %v",
		count, dim, runtime.GOMAXPROCS(0), took[len(took)/2], p95, took[len(took)-1])
	if p95 > budget {
		t.Errorf("p95 = %v, want at most %v", p95, budget)
	}
}
