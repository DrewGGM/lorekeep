package memory_test

import (
	"database/sql"
	"math"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"lorekeep/internal/memory"
)

const (
	now        = 6000
	retrieveK  = 8
	memoTokens = 700
)

var equalWeights = memory.Weights{Recency: 1, Importance: 1, Relevance: 1}

func scores(s []memory.Scored) []float64 {
	out := make([]float64, len(s))
	for i, m := range s {
		out[i] = m.Score
	}
	return out
}

func idsOf(s []memory.Scored) []int64 {
	out := make([]int64, len(s))
	for i, m := range s {
		out[i] = m.ID
	}
	return out
}

func near(a, b []float64) bool {
	return slices.EqualFunc(a, b, func(x, y float64) bool { return math.Abs(x-y) < 1e-9 })
}

// The memory touched an hour ago normalizes just under halfway between the
// one touched now and the one touched two hours ago, because 0.995 applies
// per game hour; per minute it would sit near 0.43.
func TestScoreRecencyDecaysPerGameHour(t *testing.T) {
	q := []float32{1, 0}
	cands := []memory.Memory{
		{ID: 1, Importance: 5, LastAccessMinute: now - 120, Embedding: q},
		{ID: 2, Importance: 5, LastAccessMinute: now, Embedding: q},
		{ID: 3, Importance: 5, LastAccessMinute: now - 60, Embedding: q},
	}
	mid := (0.995 - 0.995*0.995) / (1 - 0.995*0.995)
	got := memory.Score(cands, q, now, memory.Weights{Recency: 1})
	if !slices.Equal(idsOf(got), []int64{2, 3, 1}) || !near(scores(got), []float64{1, mid, 0}) {
		t.Errorf("Score = %v %v, want [2 3 1] [1 %v 0]", idsOf(got), scores(got), mid)
	}
}

func TestScoreNormalizesOverTheCandidates(t *testing.T) {
	q := []float32{1, 0}
	cands := []memory.Memory{
		{ID: 1, Importance: 2, LastAccessMinute: now, Embedding: q},
		{ID: 2, Importance: 8, LastAccessMinute: now, Embedding: q},
		{ID: 3, Importance: 5, LastAccessMinute: now, Embedding: q},
	}
	got := memory.Score(cands, q, now, memory.Weights{Importance: 1})
	if !slices.Equal(idsOf(got), []int64{2, 3, 1}) || !near(scores(got), []float64{1, 0.5, 0}) {
		t.Errorf("Score = %v %v, want [2 3 1] [1 0.5 0]", idsOf(got), scores(got))
	}
	rel := memory.Score([]memory.Memory{
		{ID: 1, Importance: 5, Embedding: []float32{0, 1}},
		{ID: 2, Importance: 5, Embedding: []float32{1, 0}},
		{ID: 3, Importance: 5, Embedding: []float32{-1, 0}},
	}, q, now, memory.Weights{Relevance: 1})
	if !slices.Equal(idsOf(rel), []int64{2, 1, 3}) || !near(scores(rel), []float64{1, 0.5, 0}) {
		t.Errorf("relevance Score = %v %v, want [2 1 3] [1 0.5 0]", idsOf(rel), scores(rel))
	}
}

// One candidate, or several alike, has no range to divide by: every factor
// sits in the middle, and alike candidates keep the order of the stream.
func TestScoreWithoutARange(t *testing.T) {
	q := []float32{1, 0}
	alike := memory.Memory{Importance: 5, LastAccessMinute: now, Embedding: q}
	for _, n := range []int{0, 1, 30} {
		cands := make([]memory.Memory, n)
		for i := range cands {
			cands[i] = alike
			cands[i].ID = int64(i + 1)
		}
		got := memory.Score(cands, q, now, equalWeights)
		want := slices.Repeat([]float64{1.5}, n)
		if !near(scores(got), want) || !slices.IsSorted(idsOf(got)) {
			t.Errorf("Score of %d alike = %v %v, want %v in stream order", n, idsOf(got), scores(got), want)
		}
	}
}

func drawMemories(t *rapid.T) ([]memory.Memory, []float32) {
	elem := rapid.SampledFrom([]float32{-1, -0.5, 0, 0.5, 1})
	q := rapid.SliceOfN(elem, 3, 3).Draw(t, "q")
	n := rapid.IntRange(1, 10).Draw(t, "n")
	cands := make([]memory.Memory, n)
	for i := range cands {
		cands[i] = memory.Memory{
			ID:               int64(i + 1),
			Importance:       rapid.IntRange(1, 10).Draw(t, "importance"),
			LastAccessMinute: rapid.IntRange(0, now).Draw(t, "access"),
			Embedding:        rapid.SliceOfN(elem, 3, 3).Draw(t, "vec"),
		}
	}
	return cands, q
}

// Properties of testing-strategy section 2: with weights of 1 a score lies
// in [0, 3], and raising one memory's importance never moves it down.
func TestScoreProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cands, q := drawMemories(t)
		got := memory.Score(cands, q, now, equalWeights)
		for _, s := range got {
			if !(s.Score >= 0 && s.Score <= 3) {
				t.Fatalf("score %v outside [0, 3]", s.Score)
			}
		}
		i := rapid.IntRange(0, len(cands)-1).Draw(t, "raised")
		before := position(got, cands[i].ID)
		raised := slices.Clone(cands)
		raised[i].Importance = rapid.IntRange(cands[i].Importance, 10).Draw(t, "to")
		if after := position(memory.Score(raised, q, now, equalWeights), cands[i].ID); after > before {
			t.Fatalf("raising memory %d's importance moved it from %d to %d", cands[i].ID, before, after)
		}
	})
}

func position(s []memory.Scored, id int64) int {
	return slices.IndexFunc(s, func(m memory.Scored) bool { return m.ID == id })
}

// add appends an observation of maren, never accessed, and returns its
// identifier.
func add(t *testing.T, tx *sql.Tx, text string, importance int, vec []float32) int64 {
	t.Helper()
	id, err := memory.Append(tx, memory.Memory{Owner: "maren", Kind: memory.KindObservation, Text: text,
		Importance: importance, Embedding: vec})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	return id
}

func retrieve(t *testing.T, tx *sql.Tx, q []float32) []memory.Scored {
	t.Helper()
	got, err := memory.Retrieve(tx, "maren", q, now, equalWeights, retrieveK, memoTokens)
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	return got
}

// Of ten that fit, Retrieve takes the best 8, best first, leaving out the
// two least important and the one too long for the cap.
func TestRetrieveTakesTheBest8(t *testing.T) {
	openTx(t, func(tx *sql.Tx) {
		q := []float32{1, 0}
		tooLong := add(t, tx, strings.Repeat("x", 2241), 10, q) // 701 tokens
		var least []int64
		for i := range 10 {
			if id := add(t, tx, "A line heard.", 1+i%8, q); i%8 == 0 {
				least = append(least, id)
			}
		}
		got := retrieve(t, tx, q)
		if len(got) != retrieveK || slices.Contains(idsOf(got), tooLong) ||
			slices.Contains(idsOf(got), least[0]) || slices.Contains(idsOf(got), least[1]) {
			t.Errorf("Retrieve = %v, want 8 without %d (too long) or %v (least important)", idsOf(got), tooLong, least)
		}
		if !slices.IsSortedFunc(got, func(a, b memory.Scored) int { return -cmpFloat(a.Score, b.Score) }) {
			t.Errorf("scores %v are not best first", scores(got))
		}
		checkAccessed(t, tx, idsOf(got))
	})
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// The cap is on the running total: of nine memories of 100 tokens, 7 fit
// in 700, the most important ones.
func TestRetrieveStopsAtTheTokenCap(t *testing.T) {
	openTx(t, func(tx *sql.Tx) {
		q := []float32{1, 0}
		// 320 characters of two bytes each: counted by characters, 100 tokens.
		text := strings.Repeat("ñ", 320)
		var ids []int64
		for i := range 9 {
			ids = append(ids, add(t, tx, text, 1+i, q))
		}
		got := retrieve(t, tx, q)
		if want := reversed(slices.Clone(ids[2:])); !slices.Equal(idsOf(got), want) {
			t.Errorf("Retrieve = %v, want %v", idsOf(got), want)
		}
	})
}

func reversed(s []int64) []int64 {
	slices.Reverse(s)
	return s
}

// checkAccessed fails unless exactly the memories of maren in returned
// were last accessed now, and the rest never.
func checkAccessed(t *testing.T, tx *sql.Tx, returned []int64) {
	t.Helper()
	all, err := memory.Load(tx, "maren")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, m := range all {
		want := 0
		if slices.Contains(returned, m.ID) {
			want = now
		}
		if m.LastAccessMinute != want {
			t.Errorf("memory %d last accessed at %d, want %d", m.ID, m.LastAccessMinute, want)
		}
	}
}

// A memory with no vector yet, or one from another embedding model, is not
// a candidate, however few the others are; a query with no vector finds
// nothing.
func TestRetrieveLeavesOutMemoriesWithoutAUsableVector(t *testing.T) {
	openTx(t, func(tx *sql.Tx) {
		q := []float32{1, 0}
		add(t, tx, "No vector yet.", 5, nil)
		add(t, tx, "Another model.", 5, []float32{1, 0, 0})
		usable := add(t, tx, "Something seen.", 5, q)
		if got := retrieve(t, tx, q); !slices.Equal(idsOf(got), []int64{usable}) {
			t.Errorf("Retrieve = %v, want only %d", idsOf(got), usable)
		}
		if _, err := memory.Retrieve(tx, "maren", nil, now, equalWeights, retrieveK, memoTokens); err == nil {
			t.Error("Retrieve with no query vector: no error")
		}
	})
}
