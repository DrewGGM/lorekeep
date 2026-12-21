// Package graph reads the typed edges of a session: trust, kin, role and
// knows (architecture section 10). It never writes them; the engine changes
// trust and knowledge through world.Apply, and mind persists the result.
package graph

import (
	"database/sql"
	"errors"
	"fmt"
)

// Edge types as the session schema names them.
const (
	TypeTrust = "trust"
	TypeKin   = "kin"
	TypeRole  = "role"
	TypeKnows = "knows"
)

// Edge is one relation from Src to Dst. Weight is the trust value; Label is
// what Src calls Dst on a kin or role edge, such as brother-in-law.
type Edge struct {
	Type, Src, Dst, Label string
	Weight                int
}

// Reader answers questions about the edges of one session.
type Reader interface {
	// Trust is how much src trusts dst, 0 when no edge says otherwise.
	Trust(src, dst string) (int, error)
	// KnownLore lists the lore entries character knows, in identifier order.
	KnownLore(character string) ([]string, error)
	// Neighborhood is character's trust towards each of entities and its kin
	// and role edges to them, in the order of entities and then of type.
	Neighborhood(character string, entities []string) ([]Edge, error)
}

// NewReader returns a Reader over the edges as tx sees them.
func NewReader(tx *sql.Tx) Reader {
	return reader{tx: tx}
}

type reader struct {
	tx *sql.Tx
}

func (r reader) Trust(src, dst string) (int, error) {
	var w int
	err := r.tx.QueryRow(`SELECT weight FROM edge WHERE src = ? AND dst = ? AND type = ?`, src, dst, TypeTrust).Scan(&w)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("graph: trust %s -> %s: %w", src, dst, err)
	}
	return w, nil
}

func (r reader) KnownLore(character string) ([]string, error) {
	rows, err := r.tx.Query(`SELECT dst FROM edge WHERE src = ? AND type = ? ORDER BY dst`, character, TypeKnows)
	if err != nil {
		return nil, fmt.Errorf("graph: lore known by %s: %w", character, err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("graph: lore known by %s: %w", character, err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (r reader) Neighborhood(character string, entities []string) ([]Edge, error) {
	byDst, err := r.outgoing(character)
	if err != nil {
		return nil, fmt.Errorf("graph: neighborhood of %s: %w", character, err)
	}
	var out []Edge
	seen := map[string]bool{}
	for _, id := range entities {
		if !seen[id] {
			seen[id] = true
			out = append(out, byDst[id]...)
		}
	}
	return out, nil
}

// outgoing is character's trust, kin and role edges by destination, each
// list in that order of type.
func (r reader) outgoing(character string) (map[string][]Edge, error) {
	rows, err := r.tx.Query(`SELECT type, dst, label, weight FROM edge WHERE src = ? AND type IN (?, ?, ?)
		ORDER BY CASE type WHEN ? THEN 0 WHEN ? THEN 1 ELSE 2 END`,
		character, TypeTrust, TypeKin, TypeRole, TypeTrust, TypeKin)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	byDst := map[string][]Edge{}
	for rows.Next() {
		e := Edge{Src: character}
		if err := rows.Scan(&e.Type, &e.Dst, &e.Label, &e.Weight); err != nil {
			return nil, err
		}
		byDst[e.Dst] = append(byDst[e.Dst], e)
	}
	return byDst, rows.Err()
}

// Render writes each trust, kin or role edge as the line a prompt quotes,
// from the point of view of its Src: "You trust the traveller little (12)",
// "Tobren is your brother-in-law". names gives how the prompt calls each
// identifier; one without a name is written as it is. A role's destination
// is a place in every world file, hence "at".
func Render(edges []Edge, names map[string]string) []string {
	name := func(id string) string {
		if n, ok := names[id]; ok {
			return n
		}
		return id
	}
	out := make([]string, 0, len(edges))
	for _, e := range edges {
		switch e.Type {
		case TypeTrust:
			verb, adverb := trustWords(e.Weight)
			out = append(out, fmt.Sprintf("You %s %s%s (%d)", verb, name(e.Dst), adverb, e.Weight))
		case TypeKin:
			out = append(out, fmt.Sprintf("%s is your %s", name(e.Dst), e.Label))
		case TypeRole:
			out = append(out, fmt.Sprintf("You are the %s at %s", e.Label, name(e.Dst)))
		}
	}
	return out
}

// trustBands put trust into words, from the lowest band up; each band runs
// from its value to the next one's, and the two sides of 0 mirror each
// other in bands of 25.
var trustBands = []struct {
	from         int
	verb, adverb string
}{
	{-100, "distrust", " deeply"}, {-74, "distrust", ""}, {-49, "distrust", " somewhat"}, {-24, "distrust", " a little"},
	{0, "trust", " little"}, {25, "trust", " somewhat"}, {50, "trust", ""}, {75, "trust", " deeply"},
}

// trustWords puts a trust value from -100 to 100 into a verb and the adverb
// that follows the name, with its leading space.
func trustWords(w int) (verb, adverb string) {
	b := trustBands[0]
	for _, next := range trustBands[1:] {
		if w < next.from {
			break
		}
		b = next
	}
	return b.verb, b.adverb
}
