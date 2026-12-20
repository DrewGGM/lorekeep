package memory

import (
	"database/sql"
	"fmt"
	"math"
	"slices"
	"unicode/utf8"
)

const (
	// recencyDecay is how much of its recency a memory keeps per game hour
	// since it was last retrieved (architecture section 8).
	recencyDecay   = 0.995
	minutesPerHour = 60
	// maxImportance is the top of the importance scale, which the schema
	// bounds to 1..10.
	maxImportance = 10
	// flatFactor is the normalized value of a factor with no range.
	flatFactor = 0.5
	// charsPerToken is the conservative estimate of architecture section 6,
	// until M1 measures each model's own ratio.
	charsPerToken = 3.2
)

// Weights are how much recency, importance and relevance count in a
// memory's score; architecture section 8 gives each a weight of 1.
type Weights struct {
	Recency, Importance, Relevance float64
}

// Scored is a memory with its retrieval score.
type Scored struct {
	Memory
	Score float64
}

// Score ranks cands for the query vector q at game minute now, best first;
// equal scores keep the order of cands. Each factor is normalized min-max
// over cands, so with weights of 0 or more a score lies in
// [0, Recency + Importance + Relevance]. A factor that is the same for
// every candidate, as with only one, counts as the middle of its range for
// all. Every candidate needs a vector of len(q) elements.
func Score(cands []Memory, q []float32, now int, w Weights) []Scored {
	rec := make([]float64, len(cands))
	imp := make([]float64, len(cands))
	rel := make([]float64, len(cands))
	for i, m := range cands {
		rec[i] = math.Pow(recencyDecay, float64(now-m.LastAccessMinute)/minutesPerHour)
		imp[i] = float64(m.Importance) / maxImportance
		rel[i] = cosine(m.Embedding, q)
	}
	normalize(rec)
	normalize(imp)
	normalize(rel)
	out := make([]Scored, len(cands))
	for i, m := range cands {
		out[i] = Scored{Memory: m, Score: w.Recency*rec[i] + w.Importance*imp[i] + w.Relevance*rel[i]}
	}
	slices.SortStableFunc(out, func(a, b Scored) int {
		switch {
		case a.Score > b.Score:
			return -1
		case a.Score < b.Score:
			return 1
		}
		return 0
	})
	return out
}

// normalize maps v onto [0, 1] by min-max, or onto flatFactor when every
// value is the same.
func normalize(v []float64) {
	if len(v) == 0 {
		return
	}
	lo, hi := slices.Min(v), slices.Max(v)
	for i := range v {
		if hi == lo {
			v[i] = flatFactor
		} else {
			v[i] = (v[i] - lo) / (hi - lo)
		}
	}
}

// cosine is the cosine of a and b, 0 when either is a zero vector.
func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

// Retrieve returns up to k memories of owner for the query vector q at game
// minute now, best first, whose texts fit in tokenCap together, and marks
// them retrieved at now (architecture section 8). A memory with no vector
// yet, or one of another length than q, from another embedding model, is
// not a candidate: the dialogue window carries the newest. A memory that
// does not fit what is left of the cap is passed over for the next.
func Retrieve(tx *sql.Tx, owner string, q []float32, now int, w Weights, k, tokenCap int) ([]Scored, error) {
	if len(q) == 0 {
		// Every memory with no vector would match its length.
		return nil, fmt.Errorf("memory: retrieve for %s: no query vector", owner)
	}
	all, err := Load(tx, owner)
	if err != nil {
		return nil, err
	}
	cands := slices.DeleteFunc(all, func(m Memory) bool { return len(m.Embedding) != len(q) })
	var out []Scored
	used := 0
	for _, s := range Score(cands, q, now, w) {
		if len(out) >= k {
			break
		}
		if cost := estimateTokens(s.Text); used+cost <= tokenCap {
			out = append(out, s)
			used += cost
		}
	}
	for i := range out {
		if _, err := tx.Exec(`UPDATE memory SET last_access_minute = ? WHERE id = ?`, now, out[i].ID); err != nil {
			return nil, fmt.Errorf("memory: retrieve for %s: %w", owner, err)
		}
		out[i].LastAccessMinute = now
	}
	return out, nil
}

// estimateTokens is how many tokens text takes by the estimate of
// architecture section 6, rounded up.
func estimateTokens(text string) int {
	return int(math.Ceil(float64(utf8.RuneCountInString(text)) / charsPerToken))
}
