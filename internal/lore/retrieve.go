package lore

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"unicode/utf8"

	"lorekeep/internal/embed"
	"lorekeep/internal/graph"
)

// charsPerToken is the conservative estimate of architecture section 6,
// until M1 measures each model's own ratio.
const charsPerToken = 3.2

// RevealContext says, for each entry a character knows, whether it may tell
// it now. mind fills it with world.CanReveal, since a reveal condition reads
// the session state that lore does not see. An entry it leaves out is held
// back, so a missing answer never lets a secret through.
type RevealContext struct {
	Satisfied map[string]bool
}

// Stub is an entry the character knows but may not tell yet: its topic,
// which carries neither its text nor its canary (AC-6), and its identifier,
// which names the secret and so is for the trace only, never a prompt.
type Stub struct {
	LoreID string
	Topic  string
}

// Retrieve returns up to k entries that character knows and may tell, most
// similar to q first, whose texts fit in tokenCap together (FR-13). The
// filter comes before the ranking (ADR-0004): an entry outside the
// character's knowledge, or held back by its condition, is never scored.
// An entry that does not fit what is left of the cap is passed over for the
// next.
func (idx *Index) Retrieve(g graph.Reader, character string, q []float32, rc RevealContext, k, tokenCap int) ([]Entry, error) {
	if len(q) != idx.Dim {
		return nil, fmt.Errorf("retrieve lore: a query of %d elements, the index has %d", len(q), idx.Dim)
	}
	allowed, err := idx.known(g, character)
	if err != nil {
		return nil, err
	}
	allowed = slices.DeleteFunc(allowed, func(i int) bool { return !rc.Satisfied[idx.Entries[i].ID] })
	vecs := make([][]float32, len(allowed))
	for j, i := range allowed {
		vecs[j] = idx.Vectors[i]
	}
	var out []Entry
	used := 0
	for _, hit := range embed.TopK(q, vecs, len(vecs)) {
		if len(out) >= k {
			break
		}
		e := idx.Entries[allowed[hit.Index]]
		if cost := estimateTokens(e.Text); used+cost <= tokenCap {
			out = append(out, e)
			used += cost
		}
	}
	return out, nil
}

// Stubs lists the entries character knows, may not tell yet and has a
// topic for, in identifier order. lore.Validate demands a topic of every
// secret only, so a held entry that is not a secret and has none is left
// out (Q-30).
func (idx *Index) Stubs(g graph.Reader, character string, rc RevealContext) ([]Stub, error) {
	known, err := idx.known(g, character)
	if err != nil {
		return nil, err
	}
	var out []Stub
	for _, i := range known {
		e := idx.Entries[i]
		if e.StubTopic != "" && !rc.Satisfied[e.ID] {
			out = append(out, Stub{LoreID: e.ID, Topic: e.StubTopic})
		}
	}
	return out, nil
}

// known is the position in idx of every entry character knows, in
// identifier order. A knows edge to an entry the index lacks, left by a
// session begun with other world files, is skipped.
func (idx *Index) known(g graph.Reader, character string) ([]int, error) {
	ids, err := g.KnownLore(character)
	if err != nil {
		return nil, err
	}
	var out []int
	for _, id := range ids {
		if i, ok := slices.BinarySearchFunc(idx.Entries, id, func(e Entry, id string) int {
			return cmp.Compare(e.ID, id)
		}); ok {
			out = append(out, i)
		}
	}
	return out, nil
}

// estimateTokens is how many tokens text takes by the estimate of
// architecture section 6, rounded up.
func estimateTokens(text string) int {
	return int(math.Ceil(float64(utf8.RuneCountInString(text)) / charsPerToken))
}
