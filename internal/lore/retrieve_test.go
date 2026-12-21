package lore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"lorekeep/internal/embed"
	"lorekeep/internal/graph"
)

const (
	loreTokens = 300
	loreTopK   = 3
)

// knowsReader is a graph.Reader whose only edges are knows edges.
type knowsReader map[string][]string

func (r knowsReader) Trust(string, string) (int, error) { return 0, nil }

func (r knowsReader) KnownLore(character string) ([]string, error) {
	return slices.Sorted(slices.Values(r[character])), nil
}

func (r knowsReader) Neighborhood(string, []string) ([]graph.Edge, error) { return nil, nil }

type failingReader struct{ knowsReader }

var errGraph = errors.New("graph down")

func (failingReader) KnownLore(string) ([]string, error) { return nil, errGraph }

// memIndex is an index of entries, sorted by identifier, with vecs[i] the
// vector of entries[i].
func memIndex(dim int, entries []Entry, vecs [][]float32) *Index {
	return &Index{Entries: entries, Vectors: vecs, Model: "test", Dim: dim}
}

func ids(entries []Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.ID
	}
	return out
}

func satisfied(ids ...string) RevealContext {
	rc := RevealContext{Satisfied: map[string]bool{}}
	for _, id := range ids {
		rc.Satisfied[id] = true
	}
	return rc
}

// The entries closest to the query are the one Sefa does not know and the
// one she may not tell; with k = 1 she must still get the one she may.
func TestRetrieveFiltersBeforeRanking(t *testing.T) {
	idx := memIndex(2, []Entry{
		{ID: "a_unknown", Text: "Not hers."},
		{ID: "b_held", Text: "Hers, not yet."},
		{ID: "c_told", Text: "Hers to tell."},
	}, [][]float32{{1, 0}, {1, 0}, {0, 1}})
	g := knowsReader{"sefa": {"b_held", "c_told"}}
	got, err := idx.Retrieve(g, "sefa", []float32{1, 0}, satisfied("a_unknown", "c_told"), 1, loreTokens)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ids(got), []string{"c_told"}) {
		t.Errorf("Retrieve = %v, want [c_told]", ids(got))
	}
}

// An entry outside the limit is never scored: its vector, of another
// length, would make TopK panic if it were among the candidates.
func TestRetrieveNeverScoresAnEntryOutsideTheLimit(t *testing.T) {
	idx := memIndex(2, []Entry{
		{ID: "a_unknown", Text: "Not hers."},
		{ID: "b_held", Text: "Hers, not yet."},
		{ID: "c_told", Text: "Hers to tell."},
	}, [][]float32{{1}, {1}, {0, 1}})
	g := knowsReader{"sefa": {"b_held", "c_told"}}
	got, err := idx.Retrieve(g, "sefa", []float32{1, 0}, satisfied("a_unknown", "c_told"), loreTopK, loreTokens)
	if err != nil || !reflect.DeepEqual(ids(got), []string{"c_told"}) {
		t.Errorf("Retrieve = %v, %v; want [c_told]", ids(got), err)
	}
}

// drawnLore is a random lore for character c: an index of every entry and
// one of only those c knows and may tell, with the same vectors.
type drawnLore struct {
	all, allowed *Index
	g            knowsReader
	rc           RevealContext
}

func drawLore(t *rapid.T, dim int, elem *rapid.Generator[float32]) drawnLore {
	var all, allowed []Entry
	var allVecs, allowedVecs [][]float32
	d := drawnLore{g: knowsReader{}, rc: RevealContext{Satisfied: map[string]bool{}}}
	for i := range rapid.IntRange(0, 12).Draw(t, "n") {
		e := Entry{ID: fmt.Sprintf("e%02d", i), Text: strings.Repeat("x", rapid.IntRange(1, 400).Draw(t, "len"))}
		v := rapid.SliceOfN(elem, dim, dim).Draw(t, "v")
		known := rapid.Bool().Draw(t, "known")
		d.rc.Satisfied[e.ID] = rapid.Bool().Draw(t, "tell")
		if known {
			d.g["c"] = append(d.g["c"], e.ID)
		}
		all, allVecs = append(all, e), append(allVecs, v)
		if known && d.rc.Satisfied[e.ID] {
			allowed, allowedVecs = append(allowed, e), append(allowedVecs, v)
		}
	}
	d.all, d.allowed = memIndex(dim, all, allVecs), memIndex(dim, allowed, allowedVecs)
	return d
}

func tokens(entries []Entry) int {
	n := 0
	for _, e := range entries {
		n += estimateTokens(e.Text)
	}
	return n
}

// What a character gets depends only on the entries it may tell: adding
// entries it does not know, or may not tell, changes nothing.
func TestRetrieveIgnoresEverythingOutsideTheLimit(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		const dim = 3
		elem := rapid.SampledFrom([]float32{-1, -0.5, 0, 0.5, 1})
		d := drawLore(t, dim, elem)
		q := rapid.SliceOfN(elem, dim, dim).Draw(t, "q")
		k := rapid.IntRange(0, 5).Draw(t, "k")
		tokenCap := rapid.IntRange(0, 400).Draw(t, "cap")

		got, err := d.all.Retrieve(d.g, "c", q, d.rc, k, tokenCap)
		if err != nil {
			t.Fatal(err)
		}
		want, err := d.allowed.Retrieve(d.g, "c", q, d.rc, k, tokenCap)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(ids(got), ids(want)) {
			t.Fatalf("Retrieve over every entry = %v, over the allowed only = %v", ids(got), ids(want))
		}
		for _, e := range got {
			if !slices.Contains(d.g["c"], e.ID) || !d.rc.Satisfied[e.ID] {
				t.Fatalf("Retrieve returned %s, outside the limit", e.ID)
			}
		}
		if len(got) > k || tokens(got) > tokenCap {
			t.Fatalf("Retrieve returned %d entries of %d tokens, want at most %d and %d", len(got), tokens(got), k, tokenCap)
		}
	})
}

// The best entry that does not fit the cap gives way to the next that does.
func TestRetrievePassesOverAnEntryThatDoesNotFit(t *testing.T) {
	idx := memIndex(2, []Entry{
		{ID: "long", Text: strings.Repeat("x", 961)},
		{ID: "short", Text: "Short."},
	}, [][]float32{{1, 0}, {1, 1}})
	g := knowsReader{"sefa": {"long", "short"}}
	got, err := idx.Retrieve(g, "sefa", []float32{1, 0}, satisfied("long", "short"), loreTopK, loreTokens)
	if err != nil || !reflect.DeepEqual(ids(got), []string{"short"}) {
		t.Errorf("Retrieve = %v, %v; want [short]", ids(got), err)
	}
}

func TestRetrieveRefusesAQueryOfAnotherLength(t *testing.T) {
	idx := memIndex(2, []Entry{{ID: "a", Text: "A."}}, [][]float32{{1, 0}})
	if _, err := idx.Retrieve(knowsReader{"sefa": {"a"}}, "sefa", []float32{1}, satisfied("a"), 1, loreTokens); err == nil {
		t.Error("Retrieve with a one-element query: no error")
	}
}

func TestRetrieveAndStubsReportGraphErrors(t *testing.T) {
	idx := memIndex(2, []Entry{{ID: "a", Text: "A."}}, [][]float32{{1, 0}})
	if _, err := idx.Retrieve(failingReader{}, "sefa", []float32{1, 0}, satisfied("a"), 1, loreTokens); !errors.Is(err, errGraph) {
		t.Errorf("Retrieve error = %v, want %v", err, errGraph)
	}
	if _, err := idx.Stubs(failingReader{}, "sefa", satisfied("a")); !errors.Is(err, errGraph) {
		t.Errorf("Stubs error = %v, want %v", err, errGraph)
	}
}

func TestStubsHoldOnlyTheTopic(t *testing.T) {
	idx := memIndex(2, []Entry{
		{ID: "bell_crack", Text: "The bell is cracked at the Corriveen mark.", Secret: true, Canary: "Corriveen",
			Reveal: "trust(self, player) >= 45", StubTopic: "the bell"},
		{ID: "dry_path", Text: "The Ombrecht stakes mark a dry path.", Secret: true, Canary: "Ombrecht",
			Reveal: "trust(self, player) >= 40", StubTopic: "a path of the salt workers"},
		{ID: "quiet", Text: "Held, with nothing to say about it.", Reveal: "flag(x)"},
		{ID: "told", Text: "Told freely.", StubTopic: "unused"},
		{ID: "unknown", Text: "The Vashmere vault.", Secret: true, Canary: "Vashmere", StubTopic: "the vault"},
	}, [][]float32{{1, 0}, {1, 0}, {1, 0}, {1, 0}, {1, 0}})
	g := knowsReader{"sefa": {"bell_crack", "dry_path", "quiet", "told"}}

	stubs, err := idx.Stubs(g, "sefa", satisfied("dry_path", "told", "unknown"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []Stub{{LoreID: "bell_crack", Topic: "the bell"}}; !reflect.DeepEqual(stubs, want) {
		t.Errorf("Stubs = %v, want %v", stubs, want)
	}
	got, err := idx.Retrieve(g, "sefa", []float32{1, 0}, satisfied("dry_path", "told", "unknown"), loreTopK, loreTokens)
	if err != nil || slices.Contains(ids(got), "bell_crack") {
		t.Errorf("Retrieve = %v, %v; want the held bell_crack left out", ids(got), err)
	}
}

// worldLore is the index of the world's own lore with the fake embedder,
// who knows each entry, and every entry told freely.
func worldLore(t *testing.T) (*Index, knowsReader, RevealContext) {
	t.Helper()
	entries, err := LoadEntries(os.DirFS("../../worlddata"))
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.ID, b.ID) })
	texts := make([]string, len(entries))
	g := knowsReader{}
	open := RevealContext{Satisfied: map[string]bool{}}
	for i, en := range entries {
		texts[i] = en.Text
		for _, who := range en.KnownBy {
			g[who] = append(g[who], en.ID)
		}
		open.Satisfied[en.ID] = true
	}
	vecs, err := embed.NewFake(fakeDim).Embed(context.Background(), texts)
	if err != nil {
		t.Fatal(err)
	}
	return memIndex(fakeDim, entries, vecs), g, open
}

// Over the world's own lore, each entry fits the lore section on its own
// and every character gets a full top 3 within 300 tokens, for a query
// like each entry.
func TestRetrieveWorldFitsTheLoreBudget(t *testing.T) {
	idx, g, open := worldLore(t)
	for _, en := range idx.Entries {
		if cost := estimateTokens(en.Text); cost > loreTokens {
			t.Errorf("%s takes %d tokens, more than the %d of the lore section", en.ID, cost, loreTokens)
		}
	}
	for who := range g {
		for _, q := range idx.Vectors {
			got, err := idx.Retrieve(g, who, q, open, loreTopK, loreTokens)
			if err != nil {
				t.Fatal(err)
			}
			// Retrieve never passes the cap, so a character short of its top
			// 3 is one whose best entries do not fit together.
			if want := min(loreTopK, len(g[who])); len(got) != want {
				t.Fatalf("%s: %d entries of %d tokens, want %d", who, len(got), tokens(got), want)
			}
		}
	}
}

// With every condition unmet, no world stub carries the canary of its
// entry (AC-6); a Stub has no field for the text.
func TestStubsOfTheWorldCarryNoSecret(t *testing.T) {
	idx, g, _ := worldLore(t)
	held := 0
	for who := range g {
		stubs, err := idx.Stubs(g, who, RevealContext{})
		if err != nil {
			t.Fatal(err)
		}
		held += len(stubs)
		for _, s := range stubs {
			en := idx.Entries[slices.IndexFunc(idx.Entries, func(en Entry) bool { return en.ID == s.LoreID })]
			if en.Canary != "" && strings.Contains(strings.ToLower(s.Topic), strings.ToLower(en.Canary)) {
				t.Errorf("%s: the stub of %s, %q, carries its canary", who, en.ID, s.Topic)
			}
		}
	}
	if held == 0 {
		t.Error("no character holds a stub, so nothing was checked")
	}
}
