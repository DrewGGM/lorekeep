package embed

import (
	"cmp"
	"fmt"
	"math"
	"runtime"
	"slices"
	"sync"
)

// Hit is one of the vectors TopK found: its index in the slice it was given
// and its cosine with the query.
type Hit struct {
	Index int
	Score float32
}

// TopK returns the k vectors of vecs most similar to q by cosine, best first;
// equal scores keep the order of vecs. It is meant for a small k, a few
// dozen at most. Every vector must have len(q) elements; a zero vector
// scores 0. The search is exact: it scores every vector, split across the
// processors once there are enough to share (FF-5).
func TopK(q []float32, vecs [][]float32, k int) []Hit {
	for i, v := range vecs {
		if len(v) != len(q) {
			// Here rather than inside a goroutine of the split, where a
			// panic would end the process.
			panic(fmt.Sprintf("embed: vector %d has %d elements, the query %d", i, len(v), len(q)))
		}
	}
	return topK(q, vecs, k, min(runtime.GOMAXPROCS(0), (len(vecs)+minPart-1)/minPart))
}

// topK is TopK split into at most parts goroutines.
func topK(q []float32, vecs [][]float32, k, parts int) []Hit {
	k = min(k, len(vecs))
	if k <= 0 {
		return nil
	}
	qNorm := norm(q)
	if parts <= 1 {
		return topIn(q, qNorm, vecs, 0, k)
	}
	size := (len(vecs) + parts - 1) / parts
	parts = (len(vecs) + size - 1) / size // so that no part is empty
	found := make([][]Hit, parts)
	var wg sync.WaitGroup
	for p := range parts {
		lo := p * size
		hi := min(lo+size, len(vecs))
		wg.Go(func() { found[p] = topIn(q, qNorm, vecs[lo:hi], lo, k) })
	}
	wg.Wait()
	hits := slices.Concat(found...)
	slices.SortFunc(hits, compareHits)
	return hits[:k]
}

// minPart is the fewest vectors worth a goroutine of their own.
const minPart = 4096

// topIn is TopK over vecs, whose first vector is number offset of the whole.
func topIn(q []float32, qNorm float32, vecs [][]float32, offset, k int) []Hit {
	k = min(k, len(vecs))
	hits := make([]Hit, 0, k)
	for i, v := range vecs {
		h := Hit{Index: offset + i, Score: cosine(q, v, qNorm)}
		if len(hits) == k {
			if compareHits(h, hits[k-1]) > 0 {
				continue
			}
			hits = hits[:k-1]
		}
		at, _ := slices.BinarySearchFunc(hits, h, compareHits)
		hits = slices.Insert(hits, at, h)
	}
	return hits
}

// compareHits orders hits best first: higher score, then lower index.
func compareHits(a, b Hit) int {
	switch {
	case a.Score > b.Score:
		return -1
	case a.Score < b.Score:
		return 1
	}
	return cmp.Compare(a.Index, b.Index)
}

// cosine is the cosine of q and v given q's norm. Separate accumulators for
// each of the lanes let the loop run without waiting on the previous
// addition.
func cosine(q, v []float32, qNorm float32) float32 {
	var dots, norms [lanes]float32
	i := 0
	for ; i+lanes <= len(q); i += lanes {
		a, b := q[i:i+lanes:i+lanes], v[i:i+lanes:i+lanes]
		for j := range lanes {
			dots[j] += a[j] * b[j]
			norms[j] += b[j] * b[j]
		}
	}
	for ; i < len(q); i++ {
		dots[0] += q[i] * v[i]
		norms[0] += v[i] * v[i]
	}
	den := qNorm * float32(math.Sqrt(float64(sum(norms))))
	if den == 0 {
		return 0
	}
	c := sum(dots) / den
	if math.IsNaN(float64(c)) {
		// NaN, from a vector of corrupt bytes: ranked last, so the order
		// stays total.
		return -math.MaxFloat32
	}
	return c
}

// lanes is how many products cosine adds up side by side.
const lanes = 4

func sum(xs [lanes]float32) float32 {
	var s float32
	for _, x := range xs {
		s += x
	}
	return s
}

func norm(v []float32) float32 {
	var sum float32
	for _, x := range v {
		sum += x * x
	}
	return float32(math.Sqrt(float64(sum)))
}
